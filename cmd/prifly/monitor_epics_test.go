package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	prifly "github.com/stenhigh/prifly/internal/runtime"
)

func TestMonitorEpicsRoutes(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	monitorFixture(t, root)
	catalog := newMonitorCatalog(filepath.Join(t.TempDir(), "registry"), nil)
	catalog.add(root)
	handler := monitorHost("127.0.0.1:7777")(monitorMux(catalog))
	source := monitorSourceID(root)
	for _, test := range []struct {
		path     string
		code     int
		contains string
	}{
		{"/epics", 200, "Найти эпик"},
		{"/monitor-epics.js", 200, "Артефакты Run задачи"},
		{"/monitor-epics.css", 200, ".ep-map"},
		{"/api/epic-sources", 200, source},
		{"/api/epics?source=" + source, 200, `"epics":[]`},
		{"/api/epics?source=unknown", 502, ""},
		{"/api/epic?source=" + source, 400, "id required"},
		{"/api/epic?source=" + source + "&id=run:missing", 502, ""},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7777"+test.path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != test.code || !strings.Contains(rec.Body.String(), test.contains) {
			t.Errorf("%s: status %d, expected %d containing %q", test.path, rec.Code, test.code, test.contains)
		}
	}
}

func TestMonitorEpicNamesFromFirstReadAndAfterRename(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	workspace, root := t.TempDir(), t.TempDir()
	directory := filepath.Join(workspace, ".prifly")
	queueCLICommand(t, "project", "init", "--repository", workspace, "--state-root", root, "--host", "codex-cli")
	examples := "../../examples/workflows/epic-artifacts"
	profile, err := os.ReadFile(filepath.Join(examples, "project.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	writeFixtureFile(t, directory, "project.yaml", strings.Replace(string(profile), "Epic with verified reports", "Yolo", 1))
	for _, name := range []string{"coordinator", "report"} {
		if err := os.CopyFS(filepath.Join(directory, "workflows", name), os.DirFS(filepath.Join(examples, name))); err != nil {
			t.Fatal(err)
		}
	}
	writeFixtureFile(t, workspace, "ticket.json", `{"status":"pending"}`)
	engine, err := prifly.Open(root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	ids := make([]string, 0, 2)
	for i, suffix := range []string{"688", "689"} {
		name := "Yolo Epic: " + suffix
		epicID := "default-" + suffix
		preview := queueCLICommand(t, "project", "epic", "chat-name", "--repository", workspace, "--epic-id", epicID)
		validateQueueCLI(t, "EpicChatNameV1", preview)
		var chat map[string]string
		if err := json.Unmarshal([]byte(preview), &chat); err != nil || chat["name"] != name || chat["authority_id"] != engine.Installation.ID {
			t.Fatal(preview, err)
		}
		command := "epic:" + suffix
		start := queueCLICommand(t, "project", "start", "--repository", workspace, "--launch", "coordinator", "--epic-id", epicID,
			"--input", "ticket=ticket.json", "--command-id", command+":start")
		var result projectStartResult
		if err := json.Unmarshal([]byte(start), &result); err != nil || result.RunID == "" {
			t.Fatal(start, err)
		}
		ids = append(ids, result.RunID)
		run, err := engine.MonitorView(ctx, result.RunID)
		if err != nil || run.RunName != name {
			t.Fatal(run.RunName, err)
		}
		ticket, _, err := engine.Artifact(run.Run.Inputs["ticket"])
		if err != nil || ticket.SchemaRef == nil {
			t.Fatal(ticket, err)
		}
		plan := prifly.EpicPlan{SchemaVersion: prifly.EpicPlanVersion, OrchestratorRunID: result.RunID,
			CompletionStage: "wait", ApprovedBy: "owner", Host: "codex-cli", Parallelism: 1, Answerers: []string{"owner"},
			Tasks: []prifly.EpicTaskDefinition{{ID: "default-805", Description: "Report", DependsOn: []string{}, Launches: []string{"report"},
				Result: prifly.EpicResultContract{Output: "report", Schema: *ticket.SchemaRef, Verifier: "check"}}}}
		opened, err := engine.OpenEpic(ctx, command+":open", plan)
		if err != nil || opened.Receipt.Rejection != nil {
			t.Fatal(opened, err)
		}
		if i == 0 {
			for i, action := range []string{"open-chat", "chat-created"} {
				epicCommand := prifly.EpicCommand{SchemaVersion: prifly.EpicCommandVersion, OrchestratorID: result.RunID,
					CommandID: command + ":" + action, Action: action, TaskID: "default-805",
					ExpectedVersion: int64(i + 1), OperationID: command + ":chat"}
				if action == "chat-created" {
					epicCommand.ChatID, epicCommand.ChatURL = "chat-805", "codex://threads/chat-805"
				}
				applied, err := engine.ApplyEpic(ctx, epicCommand)
				if err != nil || applied.Receipt.Rejection != nil {
					t.Fatal(applied, err)
				}
			}
		}
	}
	source := monitorSourceID(engine.Root)
	catalog := newMonitorCatalog(filepath.Join(t.TempDir(), "registry"), nil)
	catalog.add(root)
	const origin = "http://127.0.0.1:7777"
	handler := monitorHost("127.0.0.1:7777")(monitorMux(catalog))
	get := func(path string, value any) {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, origin+path, nil))
		if err := json.Unmarshal(rec.Body.Bytes(), value); rec.Code != 200 || err != nil {
			t.Fatal(path, rec.Code, rec.Body, err)
		}
	}
	assertCatalogue := func(want string) {
		t.Helper()
		var list struct{ Epics []prifly.MonitorEpicSummary }
		get("/api/epics?source="+source, &list)
		names := make(map[string]string)
		for _, item := range list.Epics {
			names[item.OrchestratorID] = item.RunName
		}
		if len(names) != 2 || names[ids[0]] != want || names[ids[1]] != "Yolo Epic: 689" {
			t.Fatal(names)
		}
	}
	assertCatalogue("Yolo Epic: 688")
	type epicDetail struct {
		prifly.EpicView
		RunName string `json:"run_name"`
	}
	epicURL := "/api/epic?source=" + source + "&id=" + url.QueryEscape(ids[0])
	var before epicDetail
	get(epicURL, &before)
	if before.RunName != "Yolo Epic: 688" || before.Status != "active" ||
		len(before.Tasks) != 1 || before.Tasks[0].State.Chat == nil {
		t.Fatal(before)
	}
	var credential struct{ Token string }
	get(monitorRunNamePath+"-token", &credential)
	const changed = "Yolo · выпуск 688"
	body, err := json.Marshal(map[string]string{"source": source, "authority": engine.Installation.ID, "run_id": ids[0], "name": changed})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, origin+monitorRunNamePath, bytes.NewReader(body))
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-PriFly-Run-Name", credential.Token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body)
	}
	assertCatalogue(changed)
	var after epicDetail
	get(epicURL, &after)
	if after.RunName != changed || after.OrchestratorID != before.OrchestratorID || after.Status != before.Status ||
		after.Version != before.Version || !reflect.DeepEqual(after.Tasks, before.Tasks) {
		t.Fatal(before, after)
	}
	var run prifly.MonitorRunView
	get("/api/run?source="+source+"&id="+url.QueryEscape(ids[0]), &run)
	if run.RunName != changed || run.Run.ID != ids[0] {
		t.Fatal(run.RunName, run.Run.ID)
	}
	catalog.refresh(ctx)
	var runs struct{ Runs []monitorRun }
	get("/api/runs?q="+url.QueryEscape(changed), &runs)
	if len(runs.Runs) != 1 || runs.Runs[0].ID != ids[0] || runs.Runs[0].RunName != changed {
		t.Fatal(runs)
	}
}
