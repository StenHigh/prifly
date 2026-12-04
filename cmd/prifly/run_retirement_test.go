package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	prifly "github.com/stenhigh/prifly/internal/runtime"
)

func TestRetiredRunCLIAndCachedMonitorLinks(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	id := monitorFixture(t, root)
	ctx := context.Background()
	e, err := prifly.Open(root, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	dbpath := filepath.Join(root, e.Config.Configuration.StateRoot, "state.sqlite3")
	e.Close()
	db, err := sql.Open("sqlite3", dbpath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("DROP TABLE prestable_runs; PRAGMA application_id=1347569228"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}

	catalog := newMonitorCatalog(filepath.Join(t.TempDir(), "registry"), nil)
	catalog.add(root)
	light := newLightService(catalog, lightOptions{FullURL: "https://full.example/", BasePath: "/light/"})
	light.refresh(ctx)
	source := monitorSourceID(root)
	reviewQuery := url.Values{"source": {source}, "run": {id}}
	expiredCursor := lightPageMeta(&lightGeneration{ID: "expired"}, reviewQuery, 0, 10, 11, true).NextCursor
	requests := []string{
		"/light/api/light/reviews?" + reviewQuery.Encode(),
		"/light/api/light/task?" + url.Values{"source": {source}, "key": {"run:" + id}}.Encode(),
		"/light/api/light/report?" + url.Values{"source": {source}, "run": {id}, "review": {"old"}}.Encode(),
	}
	reviewQuery.Set("cursor", *expiredCursor)
	requests = append(requests, "/light/api/light/reviews?"+reviewQuery.Encode())

	code, out, stderr := runCLI(t, "--project", root, "storage", "runs", "preview")
	var review prifly.RunRetirementReview
	if code != 0 || json.Unmarshal([]byte(out), &review) != nil || review.Runs[id] == 0 {
		t.Fatal(out, stderr)
	}
	if code, _, _ := runCLI(t, "--project", root, "storage", "runs", "retire"); code == 0 {
		t.Fatal("missing confirmation accepted")
	}
	if code, _, stderr := runCLI(t, "--project", root, "storage", "runs", "retire", "--expected-review-digest", review.ReviewDigest); code != 0 {
		t.Fatal(stderr)
	}
	assertRetired := func(status int, body string, want int) {
		t.Helper()
		var p prifly.Problem
		if status != want || json.Unmarshal([]byte(body), &p) != nil || p.Code != "run_retired" {
			t.Fatalf("status %d, want %d, response %s", status, want, body)
		}
	}
	code, _, stderr = runCLI(t, "--project", root, "run", "status", id)
	assertRetired(code, stderr, 6)
	for _, path := range requests {
		response := lightGet(t, light, path)
		assertRetired(response.Code, response.Body.String(), http.StatusGone)
	}
	handler := monitorMux(catalog)
	for _, path := range []string{"/api/run", "/api/history", "/api/history-events", "/api/attachments"} {
		rec := httptest.NewRecorder()
		query := url.Values{"source": {source}, "id": {id}, "through": {"1"}}
		handler.ServeHTTP(rec, httptest.NewRequest("GET", path+"?"+query.Encode(), nil))
		assertRetired(rec.Code, rec.Body.String(), http.StatusGone)
	}
}
