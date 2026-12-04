package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	prifly "github.com/stenhigh/prifly/internal/runtime"
)

func TestMonitorRunRenameRefreshesTerminalRunAcrossCatalogs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	authority := filepath.Join(root, "authority")
	id := monitorFixture(t, authority)
	engine, err := prifly.Open(authority, false)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	if err := engine.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	before, err := engine.Store.Read(ctx, id, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	first := newMonitorCatalog(filepath.Join(root, "registry-first"), nil)
	second := newMonitorCatalog(filepath.Join(root, "registry-second"), nil)
	for _, catalog := range []*monitorCatalog{first, second} {
		catalog.add(authority)
		catalog.refresh(ctx)
	}
	source := monitorSourceID(engine.Root)
	row := second.runs[source][id]
	if row.Status != "completed" || row.Subject == "" || row.RunName != "" {
		t.Fatal("expected a cached completed Run with a fallback name", row)
	}
	const localOrigin = "http://127.0.0.1:7783"
	const ownerOrigin = "https://monitor.example.org"
	handler := monitorHost("127.0.0.1:7783")(monitorMux(first, &personalMonitor{origin: ownerOrigin}))
	token := httptest.NewRecorder()
	handler.ServeHTTP(token, httptest.NewRequest(http.MethodGet, localOrigin+monitorRunNamePath+"-token", nil))
	var credential struct{ Token string }
	if err := json.Unmarshal(token.Body.Bytes(), &credential); err != nil || credential.Token == "" {
		t.Fatal(token.Code, err)
	}
	const name = "Координатор <архив>"
	post := func(origin, presentedToken, authorityID, runID, nextName string, want int) {
		t.Helper()
		body, err := json.Marshal(map[string]string{"source": source, "authority": authorityID, "run_id": runID, "name": nextName})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, localOrigin+monitorRunNamePath, strings.NewReader(string(body)))
		req.Header.Set("Origin", origin)
		req.Header.Set("X-PriFly-Run-Name", presentedToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("status %d, want %d: %s", rec.Code, want, rec.Body)
		}
	}
	authorityID := engine.Installation.ID
	post("https://foreign.example", credential.Token, authorityID, id, name, 403)
	post(ownerOrigin, "invalid-token", authorityID, id, name, 403)
	post(ownerOrigin, credential.Token, "authority:replaced", id, name, 409)
	post(ownerOrigin, credential.Token, authorityID, "run:absent", name, 404)
	post(ownerOrigin, credential.Token, authorityID, id, "   ", 422)
	// Conflict is derived in the catalogue read projection. A cached row
	// can predate discovering a second source with the same authority.
	duplicate := monitorSource{ID: "duplicate-source", Root: filepath.Join(root, "duplicate"), Authority: authorityID}
	first.sources[duplicate.ID] = duplicate
	post(ownerOrigin, credential.Token, authorityID, id, "Conflicting name", 409)

	// When the duplicate is removed, a previously cached conflict must
	// also stop blocking the original source.
	delete(first.sources, duplicate.ID)
	previous := first.sources[source]
	previous.Conflict = true
	first.sources[source] = previous
	post(ownerOrigin, credential.Token, authorityID, id, name, 200)

	second.refresh(ctx)
	for _, catalog := range []*monitorCatalog{first, second} {
		handler := monitorMux(catalog)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/runs?q="+url.QueryEscape(name), nil))
		var list struct{ Runs []monitorRun }
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Runs) != 1 ||
			list.Runs[0].ID != id || list.Runs[0].RunName != name || list.Runs[0].Subject != row.Subject {
			t.Fatal(rec.Code, rec.Body, err)
		}
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/run?source="+source+"&id="+url.QueryEscape(id), nil))
		var view prifly.MonitorRunView
		if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil || view.RunName != name || view.Run.ID != id {
			t.Fatal(rec.Code, view.RunName, view.Run.ID, err)
		}
	}
	after, err := engine.Store.Read(ctx, id, 0, 100)
	if err != nil || !reflect.DeepEqual(before.Snapshot, after.Snapshot) || !reflect.DeepEqual(before.Events, after.Events) {
		t.Fatal("rename changed Run state or history", err)
	}
}
