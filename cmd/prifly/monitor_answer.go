package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"os"

	prifly "github.com/stenhigh/prifly/internal/runtime"
)

func hostRunChatURL(host string) string {
	if value := os.Getenv("PRIFLY_CHAT_URL"); value != "" {
		return value
	}
	if thread := os.Getenv("CODEX_THREAD_ID"); (host == "codex-app" || host == "codex-cli") && thread != "" {
		if link := "codex://threads/" + thread; prifly.ValidRunChatURL(link) {
			return link
		}
	}
	return ""
}

func monitorDecisionAnswer(mux *http.ServeMux, catalog *monitorCatalog, publicOrigin string) {
	token := rand.Text()
	allowedOrigin := func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		return origin == "http://"+r.Host || publicOrigin != "" && origin == publicOrigin
	}
	mux.HandleFunc("GET /api/decision-answer-token", func(w http.ResponseWriter, r *http.Request) {
		site := r.Header.Get("Sec-Fetch-Site")
		if (site != "" && site != "same-origin" && site != "none") || (r.Header.Get("Origin") != "" && !allowedOrigin(r)) {
			http.Error(w, "same-origin token request required", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"token": token})
	})
	mux.HandleFunc("/api/decision-answer", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "use POST to submit an answer", http.StatusMethodNotAllowed)
			return
		}
		if !allowedOrigin(r) || r.Header.Get("Content-Type") != "application/json" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-PriFly-Answer")), []byte(token)) != 1 {
			http.Error(w, "same-origin operator submission required", http.StatusForbidden)
			return
		}
		var input struct {
			Source    string                `json:"source"`
			Authority string                `json:"authority"`
			ChoiceID  string                `json:"choice_id,omitempty"`
			ValueJSON string                `json:"value_json,omitempty"`
			Answer    prifly.DecisionAnswer `json:"answer"`
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		d.DisallowUnknownFields()
		if d.Decode(&input) != nil || d.Decode(new(any)) != io.EOF || input.Answer.RunID == "" || input.Answer.ExpectedRunVersion < 1 || input.Authority == "" {
			http.Error(w, "invalid decision submission", http.StatusBadRequest)
			return
		}
		if input.ValueJSON != "" {
			if len(input.Answer.Value) != 0 || input.ChoiceID != "" || !json.Valid([]byte(input.ValueJSON)) {
				http.Error(w, "invalid or ambiguous decision value", http.StatusBadRequest)
				return
			}
			input.Answer.Value = json.RawMessage(input.ValueJSON)
		}
		catalog.engines.RLock()
		defer catalog.engines.RUnlock()
		catalog.mu.RLock()
		source, ok := catalog.sources[input.Source]
		catalog.mu.RUnlock()
		if !ok || source.Conflict || source.Authority != input.Authority {
			http.Error(w, "source changed; refresh the Run", http.StatusConflict)
			return
		}
		info, err := os.Stat(source.Root)
		if err != nil || monitorPhysical(info) != source.physical {
			http.Error(w, "source identity changed", http.StatusConflict)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		e, err := prifly.Open(source.Root, false)
		if err == nil {
			defer e.Close()
			if e.Installation.ID != input.Authority {
				http.Error(w, "authority identity changed", http.StatusConflict)
				return
			}
			var queued bool
			queued, err = e.SubmitMonitorAnswer(r.Context(), input.Answer, input.ChoiceID)
			if err == nil {
				if queued {
					w.WriteHeader(http.StatusAccepted)
				}
				_ = json.NewEncoder(w).Encode(map[string]bool{"queued": queued})
				return
			}
		}
		problem, _ := prifly.ProblemFor(err)
		status := http.StatusConflict
		switch problem.Code {
		case "run_retired":
			status = http.StatusGone
		case "object_access_denied":
			status = http.StatusForbidden
		case "invalid_decision_answer", "unknown_decision":
			status = http.StatusUnprocessableEntity
		case "storage_busy", "persistence_unavailable":
			status = http.StatusServiceUnavailable
		}
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(problem)
	})
}
