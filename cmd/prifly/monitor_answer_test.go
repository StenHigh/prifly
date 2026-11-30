package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMonitorAnswerRequiresItsOwnLocalToken(t *testing.T) {
	t.Parallel()
	const origin = "http://127.0.0.1:7781"
	handler := monitorHost("127.0.0.1:7781")(monitorMux(newMonitorCatalog(t.TempDir(), nil)))
	token := func(path string) string {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, origin+path, nil))
		var credential struct{ Token string }
		if err := json.Unmarshal(response.Body.Bytes(), &credential); err != nil || credential.Token == "" {
			t.Fatalf("missing token: %v", err)
		}
		return credential.Token
	}
	answer := token("/api/decision-answer-token")
	cleanup := token("/api/maintenance-token")
	for _, item := range []struct {
		origin, token, method string
		status                int
	}{
		{"https://other.example", answer, "POST", 403},
		{origin, cleanup, "POST", 403},
		{origin, "", "POST", 403},
		{origin, answer, "GET", 405},
		{origin, answer, "POST", 409},
	} {
		request := httptest.NewRequest(item.method, origin+"/api/decision-answer", strings.NewReader(`{"source":"missing","authority":"authority:fixture","answer":{"run_id":"run:fixture","expected_run_version":1}}`))
		request.Header.Set("Origin", item.origin)
		request.Header.Set("X-PriFly-Answer", item.token)
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != item.status {
			t.Errorf("%s %s status %d, want %d", item.method, item.origin, response.Code, item.status)
		}
	}
}

func TestMonitorAnswerPersonalOrigin(t *testing.T) {
	t.Parallel()
	const loop = "http://127.0.0.1:7782"
	const personal = "https://monitor.example.org"
	handler := monitorHost("127.0.0.1:7782")(monitorMux(newMonitorCatalog(t.TempDir(), nil), &personalMonitor{origin: personal}))
	request := func(method, path, origin, site, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, loop+path, strings.NewReader(`{"source":"missing","authority":"test","answer":{"run_id":"test","expected_run_version":1}}`))
		r.Header.Set("Origin", origin)
		r.Header.Set("Sec-Fetch-Site", site)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-PriFly-Answer", token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		return rec
	}
	const tokenPath = "/api/decision-answer-token"
	const answer = "/api/decision-answer"
	for _, test := range []struct {
		origin, site string
		code         int
	}{{"", "same-origin", 200}, {personal, "same-origin", 200}, {"", "cross-site", 403}, {"https://other.example", "", 403}} {
		if rec := request("GET", tokenPath, test.origin, test.site, ""); rec.Code != test.code {
			t.Fatalf("token origin %s site %s status %d", test.origin, test.site, rec.Code)
		}
	}
	var credential struct{ Token string }
	if err := json.Unmarshal(request("GET", tokenPath, personal, "same-origin", "").Body.Bytes(), &credential); err != nil || credential.Token == "" {
		t.Fatal("missing operation token")
	}
	for _, test := range []struct {
		origin, token string
		code          int
	}{{personal, credential.Token, 409}, {loop, credential.Token, 409}, {personal, "wrong", 403}, {"https://other.example", credential.Token, 403}, {"", credential.Token, 403}} {
		if rec := request("POST", answer, test.origin, "", test.token); rec.Code != test.code {
			t.Fatalf("answer origin %s status %d", test.origin, rec.Code)
		}
	}
}

func TestHostRunChatURL(t *testing.T) {
	t.Setenv("PRIFLY_CHAT_URL", "")
	t.Setenv("CODEX_THREAD_ID", "abc-123")
	if got := hostRunChatURL("other"); got != "" {
		t.Fatal("unrelated host inherited a Codex thread")
	}
	if got := hostRunChatURL("codex-app"); got != "codex://threads/abc-123" {
		t.Fatal(got)
	}
	t.Setenv("PRIFLY_CHAT_URL", "https://chat.example/team")
	if got := hostRunChatURL("codex-app"); got != "https://chat.example/team" {
		t.Fatal(got)
	}
}
