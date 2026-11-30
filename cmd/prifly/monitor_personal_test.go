package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

func TestPersonalMonitorOwnerAndDevices(t *testing.T) {
	t.Parallel()
	c := newMonitorCatalog(t.TempDir(), nil)
	m, err := openPersonalMonitor(c, "127.0.0.1:7777", "https://monitor.example")
	if err != nil {
		t.Fatal(err)
	}
	a := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	b := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32))
	do := func(m *personalMonitor, device, origin, token string, input any, code int) map[string]any {
		t.Helper()
		method := "GET"
		var body []byte
		if input != nil {
			method = "POST"
			body, _ = json.Marshal(input)
		}
		req := httptest.NewRequest(method, "http://127.0.0.1:7777/api/personal", bytes.NewReader(body))
		req.Header.Set("X-PriFly-Device", device)
		req.Header.Set("X-PriFly-Settings", token)
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		monitorHost("127.0.0.1:7777")(http.HandlerFunc(m.serve)).ServeHTTP(rec, req)
		if rec.Code != code {
			t.Fatalf("%s received %d: %s", method, rec.Code, rec.Body.String())
		}
		if code != 200 {
			return nil
		}
		var v map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	first := do(m, a, "", "", nil, 200)
	pub := first["publicKey"]
	if first["views"].(map[string]any)["artifacts"] != true || first["views"].(map[string]any)["raw"] != false {
		t.Fatal(first)
	}
	edit := personalRequest{Action: "view", Block: "workflow", Value: true}
	do(m, a, "https://elsewhere.example", m.token, edit, 403)
	do(m, a, m.origin, "", edit, 403)
	do(m, a, m.origin, m.token, edit, 200)
	p := defaultPushPolicy()
	p.Detailed = true
	p.Success = "all"
	do(m, a, m.origin, m.token, personalRequest{Action: "device", Policy: &p}, 200)
	restarted, err := openPersonalMonitor(c, "127.0.0.1:7777", m.origin)
	if err != nil {
		t.Fatal(err)
	}
	other := do(restarted, b, "", "", nil, 200)
	if other["publicKey"] != pub || !other["views"].(map[string]any)["workflow"].(bool) || other["policy"].(map[string]any)["detailed"] != false {
		t.Fatal("shared owner preferences, independent devices, or stable key missing")
	}
	again := do(restarted, a, "", "", nil, 200)
	if again["policy"].(map[string]any)["success"] != "all" {
		t.Fatal("device preference lost")
	}
	data, err := os.Stat(filepath.Join(m.dir, "settings.json"))
	if err != nil || data.Mode().Perm() != 0600 {
		t.Fatal("settings are not private", err)
	}
	// An already connected phone can change its sound even when the Run catalog is unavailable.
	if err = m.state(func(s *personalState) (bool, error) {
		d := s.Devices[personalHash(a)]
		d.Policy.Enabled = true
		d.Subscription = &webpush.Subscription{}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	settingsOnly := *m
	settingsOnly.catalog = nil
	p.Enabled = true
	p.Modes["question"] = "silent"
	do(&settingsOnly, a, m.origin, m.token, personalRequest{Action: "device", Policy: &p}, 200)
	parts := map[string]any{"action": "subscribe", "subscription": map[string]any{"endpoint": "http://localhost:1090/", "keys": map[string]string{}}}
	do(m, a, m.origin, m.token, parts, 400)
	do(m, b, m.origin, m.token, personalRequest{Action: "revoke"}, 200)
	if do(m, a, "", "", nil, 200)["policy"].(map[string]any)["success"] != "all" {
		t.Fatal("another device revoked")
	}
}

type pushRoundTrip func(*http.Request) (*http.Response, error)

func (f pushRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Decrypt the actual RFC 8291 payload at a controlled recipient with its own key.
func decryptPersonalNotice(t *testing.T, payload []byte, key *ecdh.PrivateKey, auth []byte) map[string]any {
	t.Helper()
	if len(payload) < 86 {
		t.Fatal("short push record")
	}
	ln := int(payload[20])
	if len(payload) < 21+ln {
		t.Fatal("short sender key")
	}
	sender := payload[21 : 21+ln]
	peer, err := ecdh.P256().NewPublicKey(sender)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := key.ECDH(peer)
	if err != nil {
		t.Fatal(err)
	}
	info := append(append([]byte("WebPush: info\x00"), key.PublicKey().Bytes()...), sender...)
	derive := func(secret, salt []byte, info string, n int) []byte {
		v, err := hkdf.Key(sha256.New, secret, salt, info, n)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	ikm := derive(shared, auth, string(info), 32)
	salt := payload[:16]
	block, err := aes.NewCipher(derive(ikm, salt, "Content-Encoding: aes128gcm\x00", 16))
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	clear, err := gcm.Open(nil, derive(ikm, salt, "Content-Encoding: nonce\x00", 12), payload[21+ln:], nil)
	if err != nil {
		t.Fatal(err)
	}
	clear = bytes.TrimRight(clear, "\x00")
	if len(clear) < 2 || clear[len(clear)-1] != 2 {
		t.Fatal("invalid record delimiter")
	}
	var out map[string]any
	if err = json.Unmarshal(clear[:len(clear)-1], &out); err != nil {
		t.Fatal(err)
	}
	return out
}
func TestPersonalMonitorDeliversCommittedOutcomeAfterRestart(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"new Run", "already indexed, clock moved backwards"} {
		t.Run(name, func(t *testing.T) { t.Parallel(); testPersonalDelivery(t, name != "new Run") })
	}
}
func testPersonalDelivery(t *testing.T, known bool) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "authority")
	monitorFixture(t, root)
	c := newMonitorCatalog(t.TempDir(), nil)
	c.add(root)
	m, err := openPersonalMonitor(c, "127.0.0.1:7777", "https://monitor.example")
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := bytes.Repeat([]byte{9}, 16)
	sub := &webpush.Subscription{Endpoint: "https://fcm.googleapis.com/fcm/send/private", Keys: webpush.Keys{P256dh: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), Auth: base64.RawURLEncoding.EncodeToString(auth)}}
	if !validPushSubscription(sub) {
		t.Fatal("browser subscription refused")
	}
	since := time.Now()
	if err = m.state(func(s *personalState) (bool, error) {
		d := newPersonalDevice()
		d.Policy.Enabled = true
		d.Policy.Success = "all"
		d.Subscription = sub
		d.baseline(since)
		s.Devices["phone"] = d
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	engine, err := prifly.Open(root, false)
	if err != nil {
		t.Fatal(err)
	}
	workflow := emptyCLIWorkflow(t)
	workflow.ID = "test:workflow/phone"
	workflow.AllowedOutcomes = []string{"succeeded"}
	stage := workflow.Definition.Stages["done"]
	stage.Outcome = "succeeded"
	workflow.Definition.Stages["done"] = stage
	body, _ := json.Marshal(workflow)
	if err = os.WriteFile(filepath.Join(root, "workflows", "phone.json"), body, 0600); err != nil {
		t.Fatal(err)
	}
	start, err := engine.Start(ctx, prifly.StartOptions{CommandID: "command:phone", WorkflowFile: "workflows/phone.json", BriefFile: "brief.json", Inputs: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	if known {
		c.refresh(ctx)
		positions := m.positions(ctx)
		err = m.state(func(s *personalState) (bool, error) {
			d := s.Devices["phone"]
			d.baseline(time.Now().Add(time.Hour))
			d.capturePositions(positions, nil)
			return true, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err = engine.Drive(ctx, start.Receipt.RunID); err != nil {
		t.Fatal(err)
	}
	if known {
		v, err := engine.MonitorView(ctx, start.Receipt.RunID)
		if err != nil {
			t.Fatal(err)
		}
		late := newPersonalDevice()
		late.capturePositions(m.positions(ctx), nil)
		source := c.sourceList()[0]
		position := noticeRowKey(monitorRun{Source: source.ID, RunSummary: prifly.RunSummary{ID: start.Receipt.RunID}}, source.Authority)
		if late.Cursors[position] != v.EventSequence {
			t.Fatalf("new subscription captured stale catalogue head %d; committed head %d", late.Cursors[position], v.EventSequence)
		}
	}
	engine.Close()
	c.refresh(ctx)
	contacts := 0
	response := 503
	var tag string
	transport := pushRoundTrip(func(r *http.Request) (*http.Response, error) {
		contacts++
		if r.URL.String() != sub.Endpoint || r.Header.Get("Content-Encoding") != "aes128gcm" || !strings.HasPrefix(r.Header.Get("Authorization"), "vapid ") {
			t.Fatal("invalid encrypted Web Push request")
		}
		wire, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		msg := decryptPersonalNotice(t, wire, key, auth)
		if msg["title"] != "Задача выполнена" || msg["silent"] != true || msg["body"] != "Открыть Run в Pri-Fly" {
			t.Fatal(msg)
		}
		link, err := url.Parse(msg["path"].(string))
		if err != nil {
			t.Fatal(err)
		}
		route, err := url.ParseQuery(link.Fragment)
		if err != nil || route.Get("run") != start.Receipt.RunID || route.Get("tab") != "overview" || route.Get("cut") == "" {
			t.Fatal("incorrect target", msg)
		}
		if tag != "" && msg["tag"] != tag {
			t.Fatal("retry changed notification identity")
		}
		tag = msg["tag"].(string)
		return &http.Response{StatusCode: response, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
	})
	m.client.Transport = transport
	now := time.Now()
	if known {
		// The local delivery clock can be days ahead of the source that committed the event.
		now = now.Add(48 * time.Hour)
	}
	m.tick(ctx, now)
	if contacts != 1 {
		t.Fatalf("expected one delivery attempt, got %d", contacts)
	}
	m, err = openPersonalMonitor(c, "127.0.0.1:7777", m.origin)
	if err != nil {
		t.Fatal(err)
	}
	m.client.Transport = transport
	response = 201
	m.tick(ctx, now.Add(2*time.Minute))
	m.tick(ctx, now.Add(3*time.Minute))
	if contacts != 2 {
		t.Fatalf("retry and receipt across restart: %d", contacts)
	}
	if err = m.state(func(s *personalState) (bool, error) {
		d := s.Devices["phone"]
		d.baseline(time.Now())
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	m.tick(ctx, time.Now())
	if contacts != 2 {
		t.Fatal("new subscription replayed completed history")
	}
}
func TestPersonalNoticeTargetsAndCurrentState(t *testing.T) {
	t.Parallel()
	n := personalNotice{Kind: "question", Source: "src", Run: "run:a", Attempt: "attempt:a", Decision: "review", Digest: "sha256:q", Seq: 7, At: time.Now()}
	var view prifly.MonitorRunView
	view.Run.PendingDecision = &prifly.DecisionRequest{AttemptID: n.Attempt, DecisionID: n.Decision, DefinitionDigest: n.Digest}
	view.Run.DecisionLedger = []prifly.DecisionRecord{{AttemptID: n.Attempt, DefinitionID: n.Decision, DefinitionDigest: n.Digest, Status: "pending"}}
	if !n.current(view) || !strings.Contains(n.route(), "decision_attempt=attempt%3Aa") {
		t.Fatal(n.route())
	}
	view.AnswerQueued = true
	if n.current(view) {
		t.Fatal("queued answer still alerts")
	}
	view.AnswerQueued = false
	view.Run.PendingDecision = nil
	if n.current(view) {
		t.Fatal("closed question still alerts")
	}
	view.Run.PendingDecision = &prifly.DecisionRequest{AttemptID: n.Attempt, DecisionID: n.Decision, DefinitionDigest: n.Digest}
	view.PendingRequestDigest = "sha256:second"
	view.Run.DecisionLedger = []prifly.DecisionRecord{
		{AttemptID: n.Attempt, DefinitionID: n.Decision, DefinitionDigest: n.Digest, Status: "answered"},
		{AttemptID: n.Attempt, DefinitionID: n.Decision, DefinitionDigest: n.Digest, Status: "pending"},
	}
	previous := n
	previous.RequestDigest, previous.Record = "sha256:first", 1
	if previous.current(view) {
		t.Fatal("superseded question matched the next request in the same attempt")
	}
	n.RequestDigest, n.Record = "sha256:second", 2
	if !n.current(view) || !strings.Contains(n.route(), "decision_record=2") {
		t.Fatal("current repeated question must open its own ledger record")
	}
	n.Kind = "wait"
	a := &prifly.Attempt{ID: n.Attempt, Session: &prifly.SessionHandoff{HostState: prifly.SessionAwaiting, Handed: prifly.Observation{UTC: time.Now().UTC().Format(time.RFC3339Nano)}}}
	view.Run.Attempts = map[string]*prifly.Attempt{a.ID: a}
	n.Delivery = waitDelivery(a)
	if !n.current(view) || !strings.Contains(n.route(), "tab=workflow") {
		t.Fatal(n.route())
	}
	a.Session.Taken = &prifly.Observation{}
	if n.current(view) {
		t.Fatal("taken assignment still alerts")
	}
	for _, kind := range []string{"failed", "inspection", "partial", "rejected", "succeeded"} {
		n.Kind = kind
		if !strings.Contains(n.route(), "source=src") || noticeTitles[kind] == "" {
			t.Fatal(kind)
		}
	}
}

func TestPersonalNotificationPolicy(t *testing.T) {
	t.Parallel()
	now := time.Now()
	d := newPersonalDevice()
	d.baseline(now)
	d.Policy.Enabled = true
	d.Subscription = &webpush.Subscription{}
	for _, tc := range []struct{ kind, want string }{{"question", "normal"}, {"inspection", "normal"}, {"failed", "normal"}, {"partial", "silent"}, {"rejected", "silent"}, {"wait", "off"}, {"succeeded", "off"}} {
		n := personalNotice{Kind: tc.kind, Source: "source", Run: "run", At: now.Add(time.Second), Detail: "private title"}
		if got := d.mode(n); got != tc.want {
			t.Fatalf("%s default %q", tc.kind, got)
		}
		if strings.Contains(string(n.payload(d)), n.Detail) {
			t.Fatal("private title in short notification")
		}
	}
	n := personalNotice{Kind: "succeeded", Source: "one", Run: "run", At: now.Add(time.Second), Detail: "private title"}
	d.Watched["one/run"] = true
	if d.mode(n) != "silent" {
		t.Fatal("marked Run omitted")
	}
	d.Policy.Success = "never"
	if d.mode(n) != "off" {
		t.Fatal("disabled success")
	}
	d.Policy.Success = "all"
	d.Policy.Projects = []string{"two"}
	if d.mode(n) != "off" {
		t.Fatal("unexpected project")
	}
	d.Policy.Projects = nil
	d.Policy.Detailed = true
	if !strings.Contains(string(n.payload(d)), n.Detail) {
		t.Fatal("detailed text omitted")
	}
	d.Pending[n.key()] = n
	d.baseline(now.Add(time.Minute))
	if len(d.Pending) != 0 || !d.Since.Equal(now.Add(time.Minute)) {
		t.Fatal("resume retained an old delivery")
	}
}

func TestPersonalActivationStartsAtCatalogPosition(t *testing.T) {
	t.Parallel()
	row := monitorRun{Source: "source", RunSummary: prifly.RunSummary{ID: "run:existing", Events: 39}}
	positions := []personalPosition{{row.Source, noticeRowKey(row, "installation"), row.Events}}
	d := newPersonalDevice()
	d.Subscription = &webpush.Subscription{}
	policy := d.Policy
	policy.Enabled = true
	now := time.Now()
	d.setPolicy(policy, now, positions)
	if d.Cursors[noticeRowKey(row, "installation")] != 39 || !d.Since.Equal(now) {
		t.Fatal("activation must fence the recorded head")
	}
	n := personalNotice{Kind: "wait", Authority: "installation", Source: row.Source, Run: row.ID, Attempt: "attempt:a", At: now.Add(time.Minute)}
	key := n.key()
	d.Pending[key] = n
	waitKey := noticeRowKey(row, "installation") + "/" + n.Attempt
	d.Waits[waitKey] = "issued"
	policy.WaitMinutes = 60
	d.setPolicy(policy, now, positions)
	if _, ok := d.Pending[key]; ok || d.Waits[waitKey] != "" {
		t.Fatal("changed wait threshold must be evaluated again")
	}
}

func TestPersonalInspectionTracksTheRecordedObligation(t *testing.T) {
	t.Parallel()
	var v prifly.MonitorRunView
	v.Run.Status = "uncertain"
	v.Run.HasUnresolvedEffects = true
	v.Run.Attempts = map[string]*prifly.Attempt{"first": {Status: "failed"}, "other": {Status: "uncertain"}}
	v.Run.CheckExecutions = map[string]*prifly.CheckExecution{"checked": {Status: "failed"}, "unknown": {Status: "uncertain"}}
	if (personalNotice{Kind: "inspection", Attempt: "same"}).key() == (personalNotice{Kind: "inspection", Check: "same"}).key() {
		t.Fatal("two obligations in one committed event shared a notification")
	}
	for _, tc := range []struct {
		data string
		want bool
	}{{`{"Kind":"inspection","Attempt":"first"}`, false}, {`{"Kind":"inspection","Attempt":"other"}`, true}, {`{"Kind":"inspection","Check":"checked"}`, false}, {`{"Kind":"inspection","Check":"unknown"}`, true}} {
		var n personalNotice
		if err := json.Unmarshal([]byte(tc.data), &n); err != nil {
			t.Fatal(err)
		}
		if n.current(v) != tc.want {
			t.Errorf("%s: expected current=%v", tc.data, tc.want)
		}
	}
}

func TestPersonalPolicyChangeDuringScan(t *testing.T) {
	t.Parallel()
	now := time.Now()
	d := newPersonalDevice()
	d.baseline(now)
	d.Policy.Enabled = true
	d.Policy.Modes["wait"] = "normal"
	d.Subscription = &webpush.Subscription{}
	scanned := *d
	next := d.Policy
	next.WaitMinutes = 60
	d.setPolicy(next, now.Add(time.Minute), nil)
	n := personalNotice{Kind: "wait", Source: "source", Run: "run", Attempt: "attempt", Delivery: "handoff"}
	key := personalRunKey("installation", n.Source, n.Run)
	if d.enqueue(&scanned, key, 1, []personalNotice{n}, now.Add(21*time.Minute)) || len(d.Pending) != 0 || d.Cursors[key] != 0 {
		t.Fatal("a scan with the old threshold advanced the cursor or enqueued an early alert")
	}
	n.QueuedAt = now
	d.Pending[n.key()] = n
	replacement := n
	replacement.QueuedAt = now.Add(time.Hour)
	d.Pending[n.key()] = replacement
	if d.hasDelivery(&scanned, n.key(), n) || !d.hasDelivery(d, n.key(), replacement) {
		t.Fatal("a stale response could consume a replacement delivery")
	}
}

func TestPersonalRestoreExcludedSource(t *testing.T) {
	t.Parallel()
	now := time.Now()
	d := newPersonalDevice()
	d.baseline(now)
	d.Policy.Enabled = true
	d.Subscription = &webpush.Subscription{}
	kept := personalRunKey("installation", "a", "run:kept")
	restored := personalRunKey("installation", "b", "run:old")
	d.Cursors[kept], d.Cursors[restored] = 5, 9
	next := d.Policy
	next.Projects = []string{"a"}
	d.setPolicy(next, now.Add(time.Minute), nil)
	next.Projects = nil
	d.setPolicy(next, now.Add(time.Hour), nil) // Source b is inaccessible when added back.
	if _, ok := d.Cursors[restored]; ok || d.Cursors[kept] != 5 {
		t.Fatal("an unavailable restored source reused its old cursor")
	}
	if !d.sourceSince("a").Equal(now) || !d.sourceSince("b").Equal(now.Add(time.Hour)) || !d.sourceSince("previously unknown").Equal(now.Add(time.Hour)) {
		t.Fatal("restoring all projects lost a retained or new source baseline")
	}
	next.Projects = []string{"b"}
	d.setPolicy(next, now.Add(2*time.Hour), nil)
	next.Projects = []string{"b", "a"}
	d.setPolicy(next, now.Add(3*time.Hour), nil)
	if !d.sourceSince("b").Equal(now.Add(time.Hour)) || !d.sourceSince("a").Equal(now.Add(3*time.Hour)) {
		t.Fatal("restoring one project changed the baseline of a retained project")
	}
}
