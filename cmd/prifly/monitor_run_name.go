package main

import (
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"slices"

	prifly "github.com/stenhigh/prifly/internal/runtime"
)

//go:embed monitor-run-name.js
var monitorRunNameJS []byte

const monitorRunNamePath = "/api/run-name"

func monitorRunName(mux *http.ServeMux, catalog *monitorCatalog, publicOrigin string) {
	mux.HandleFunc("GET /monitor-run-name.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(monitorRunNameJS)
	})
	token := rand.Text()
	allowedOrigin := func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		return origin == "http://"+r.Host || publicOrigin != "" && origin == publicOrigin
	}
	mux.HandleFunc("GET "+monitorRunNamePath+"-token", func(w http.ResponseWriter, r *http.Request) {
		site := r.Header.Get("Sec-Fetch-Site")
		if (site != "" && site != "same-origin" && site != "none") || (r.Header.Get("Origin") != "" && !allowedOrigin(r)) {
			http.Error(w, "same-origin token request required", http.StatusForbidden)
			return
		}
		writeMonitorRunNameJSON(w, http.StatusOK, map[string]string{"token": token})
	})
	mux.HandleFunc("POST "+monitorRunNamePath, func(w http.ResponseWriter, r *http.Request) {
		if !allowedOrigin(r) || r.Header.Get("Content-Type") != "application/json" ||
			subtle.ConstantTimeCompare([]byte(r.Header.Get("X-PriFly-Run-Name")), []byte(token)) != 1 {
			http.Error(w, "same-origin operator submission required", http.StatusForbidden)
			return
		}
		var input struct {
			Source    string `json:"source"`
			Authority string `json:"authority"`
			RunID     string `json:"run_id"`
			Name      string `json:"name"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF ||
			input.Source == "" || input.Authority == "" || input.RunID == "" {
			http.Error(w, "invalid Run name request", http.StatusBadRequest)
			return
		}
		name, err := prifly.NormalizeRunName(input.Name)
		if err != nil {
			writeMonitorRunNameProblem(w, err)
			return
		}

		catalog.engines.Lock()
		defer catalog.engines.Unlock()
		sources := catalog.sourceList()
		index := slices.IndexFunc(sources, func(source monitorSource) bool { return source.ID == input.Source })
		if index < 0 || sources[index].Conflict || sources[index].Authority != input.Authority {
			writeMonitorRunNameProblem(w, &prifly.Fault{Code: "monitor_source_changed", Message: "source changed; refresh the Run"})
			return
		}
		source := sources[index]
		info, err := os.Stat(source.Root)
		if err != nil || monitorPhysical(info) != source.physical {
			writeMonitorRunNameProblem(w, &prifly.Fault{Code: "monitor_source_changed", Message: "source identity changed; refresh the Run"})
			return
		}
		engine, err := prifly.Open(source.Root, false)
		if err != nil {
			writeMonitorRunNameProblem(w, err)
			return
		}
		defer engine.Close()
		if engine.Installation.ID != input.Authority {
			writeMonitorRunNameProblem(w, &prifly.Fault{Code: "monitor_source_changed", Message: "authority identity changed; refresh the Run"})
			return
		}
		if err := engine.RenameRun(r.Context(), input.RunID, name, commandID()); err != nil {
			writeMonitorRunNameProblem(w, err)
			return
		}
		catalog.mu.Lock()
		if row, ok := catalog.runs[input.Source][input.RunID]; ok {
			row.RunName = name
			catalog.runs[input.Source][input.RunID] = row
		}
		catalog.mu.Unlock()
		writeMonitorRunNameJSON(w, http.StatusOK, map[string]string{"run_name": name})
	})
}

func writeMonitorRunNameProblem(w http.ResponseWriter, err error) {
	problem, _ := prifly.ProblemFor(err)
	status := http.StatusConflict
	switch problem.Code {
	case "run_retired":
		status = http.StatusGone
	case "not_found":
		status = http.StatusNotFound
	case "object_access_denied", "forbidden":
		status = http.StatusForbidden
	case "invalid_run_name":
		status = http.StatusUnprocessableEntity
	case "storage_busy", "persistence_unavailable":
		status = http.StatusServiceUnavailable
	}
	writeMonitorRunNameJSON(w, status, problem)
}

func writeMonitorRunNameJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
