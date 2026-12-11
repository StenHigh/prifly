package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"syscall"

	prifly "github.com/stenhigh/prifly/internal/runtime"
)

func monitorMaintenance(mux *http.ServeMux, catalog *monitorCatalog) {
	token := rand.Text()
	mux.HandleFunc("/api/maintenance-token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"token": token})
	})
	mux.HandleFunc("/api/maintenance", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("Origin") != "http://"+r.Host || r.Header.Get("Content-Type") != "application/json" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-PriFly-Maintenance")), []byte(token)) != 1 {
			http.Error(w, "same-origin confirmation required", http.StatusForbidden)
			return
		}
		var input struct {
			Source    string `json:"source"`
			Run       string `json:"run"`
			Action    string `json:"action"`
			Digest    string `json:"digest"`
			Operation string `json:"operation"`
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		d.DisallowUnknownFields()
		if err := d.Decode(&input); err != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		var extra any
		if d.Decode(&extra) != io.EOF {
			http.Error(w, "invalid request", 400)
			return
		}
		var write bool
		switch input.Action {
		case "delete", "epic-delete", "epic-resume":
			write = true
		case "preview", "epic-list", "epic-preview", "epic-status", "epic-remainder":
		default:
			http.Error(w, "invalid action", 400)
			return
		}
		catalog.mu.RLock()
		source, ok := catalog.sources[input.Source]
		catalog.mu.RUnlock()
		if !ok {
			http.Error(w, "unknown source", 404)
			return
		}
		// A replaced root is a different deletion target, even if its path matches.
		info, err := os.Stat(source.Root)
		if err == nil && source.physical != monitorPhysical(info) {
			http.Error(w, "source changed; refresh catalog", http.StatusConflict)
			return
		}
		// The monitor's own reads finish first; only another process refuses.
		catalog.engines.Lock()
		defer catalog.engines.Unlock()
		var e *prifly.Engine
		if err == nil {
			e, err = prifly.OpenMonitorMaintenance(source.Root, !write)
		}
		w.Header().Set("Content-Type", "application/json")
		fail := func(err error) {
			problem, _ := prifly.ProblemFor(err)
			status := http.StatusConflict
			if problem.Code == "run_retired" {
				status = http.StatusGone
			}
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(problem)
		}
		if err != nil {
			fail(err)
			return
		}
		defer e.Close()
		if e.Installation.ID != source.Authority {
			http.Error(w, "authority identity changed", http.StatusConflict)
			return
		}
		var output any
		switch input.Action {
		case "preview":
			output, err = e.PreviewCleanup(r.Context(), input.Run)
		case "delete":
			output, err = e.Cleanup(r.Context(), input.Run, input.Digest)
		case "epic-list":
			var candidates []string
			var operations []prifly.EpicCleanupOperation
			candidates, err = e.EpicCleanupCandidates(r.Context())
			if err == nil {
				operations, err = e.ActiveEpicCleanups(r.Context())
			}
			output = map[string]any{"epics": candidates, "operations": operations}
		case "epic-preview":
			output, err = e.PreviewEpicCleanup(r.Context(), input.Run)
		case "epic-delete":
			output, err = e.ConfirmEpicCleanup(r.Context(), input.Run, input.Digest)
		case "epic-status":
			output, err = e.EpicCleanupStatus(r.Context(), input.Operation)
		case "epic-remainder":
			output, err = e.PreviewEpicCleanupRemainder(r.Context(), input.Operation)
		case "epic-resume":
			output, err = e.ResumeEpicCleanup(r.Context(), input.Operation, input.Digest)
		}
		if err != nil {
			fail(err)
			return
		}
		_ = json.NewEncoder(w).Encode(output)
	})
}

func monitorPhysical(info os.FileInfo) [2]uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return [2]uint64{uint64(st.Dev), uint64(st.Ino)}
	}
	return [2]uint64{}
}
