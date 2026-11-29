package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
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
