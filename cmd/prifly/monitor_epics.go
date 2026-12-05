package main

import (
	_ "embed"
	"net/http"
	"slices"

	prifly "github.com/stenhigh/prifly/internal/runtime"
)

//go:embed monitor-epics.html
var monitorEpicsHTML []byte

//go:embed monitor-epics.js
var monitorEpicsJS []byte

//go:embed monitor-epics.css
var monitorEpicsCSS []byte

func registerMonitorEpics(mux *http.ServeMux, catalog *monitorCatalog,
	scoped func(string, func(http.ResponseWriter, *http.Request, *prifly.Engine)),
	write func(http.ResponseWriter, any, error)) {
	for path, asset := range map[string]struct {
		mime string
		body []byte
	}{
		"/epics":             {"text/html; charset=utf-8", monitorEpicsHTML},
		"/monitor-epics.js":  {"text/javascript; charset=utf-8", monitorEpicsJS},
		"/monitor-epics.css": {"text/css; charset=utf-8", monitorEpicsCSS},
	} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", asset.mime)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			_, _ = w.Write(asset.body)
		})
	}
	mux.HandleFunc("GET /api/epic-sources", func(w http.ResponseWriter, r *http.Request) {
		write(w, catalog.sourceList(), nil)
	})
	scoped("/api/epics", func(w http.ResponseWriter, r *http.Request, engine *prifly.Engine) {
		source := r.URL.Query().Get("source")
		page, next, err := engine.MonitorEpics(r.Context(), r.URL.Query().Get("after"))
		if err != nil {
			write(w, nil, err)
			return
		}
		type row struct {
			prifly.MonitorEpicSummary
			Subject string `json:"subject,omitempty"`
			Project string `json:"project,omitempty"`
		}
		rows := make([]row, 0, len(page))
		catalog.mu.RLock()
		for _, item := range page {
			run := catalog.runs[source][item.OrchestratorID]
			rows = append(rows, row{item, run.Subject, run.ProjectTitle})
		}
		catalog.mu.RUnlock()
		write(w, map[string]any{"epics": rows, "next": next}, nil)
	})
	scoped("/api/epic", func(w http.ResponseWriter, r *http.Request, engine *prifly.Engine) {
		id := r.URL.Query().Get("id")
		if id == "" {
			http.Error(w, "id required", http.StatusBadRequest)
			return
		}
		view, err := engine.EpicView(r.Context(), id)
		if err != nil {
			write(w, nil, err)
			return
		}
		runName, err := engine.MonitorEpicRunName(r.Context(), id)
		if err != nil {
			write(w, nil, err)
			return
		}
		source := r.URL.Query().Get("source")
		catalog.mu.RLock()
		runs := catalog.runs[source]
		run := runs[id]
		var candidates []string
		for _, candidate := range runs {
			if candidate.Error == "" && candidate.ForkSourceRunID != "" && awaitsMonitorAnswer(candidate) {
				candidates = append(candidates, candidate.ID)
			}
		}
		catalog.mu.RUnlock()
		slices.Sort(candidates)
		questions, err := engine.MonitorEpicContinuationQuestions(r.Context(), view, candidates)
		if err != nil {
			write(w, nil, err)
			return
		}
		project := run.ProjectTitle
		if project == "" {
			project = run.Project
		}
		type task struct {
			prifly.EpicTaskView
			ContinuationQuestions []prifly.MonitorEpicQuestion `json:"continuation_questions,omitempty"`
		}
		tasks := make([]task, 0, len(view.Tasks))
		for _, item := range view.Tasks {
			tasks = append(tasks, task{item, questions[item.Definition.ID]})
		}
		write(w, struct {
			prifly.EpicView
			Tasks   []task `json:"tasks"`
			Subject string `json:"subject,omitempty"`
			Project string `json:"project,omitempty"`
			RunName string `json:"run_name,omitempty"`
		}{view, tasks, run.Subject, project, runName}, nil)
	})
}
