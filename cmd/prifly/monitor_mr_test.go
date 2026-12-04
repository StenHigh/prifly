package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stenhigh/prifly/internal/flow"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

const monitorMRTestChat = "00000000-0000-4000-a000-000000000001"

func TestMonitorApprovesExactDraftMRInBoundChat(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	runID, head := monitorDraftMRFixture(t, root, monitorMRTestChat)
	legacyRoot := t.TempDir()
	legacy, _ := monitorDraftMRFixture(t, legacyRoot, "")
	log := filepath.Join(root, "codex-requests")
	codex := filepath.Join(root, "fake-codex")
	catalog := newMonitorCatalog(filepath.Join(t.TempDir(), "registry"), nil)
	catalog.add(root)
	catalog.add(legacyRoot)
	catalog.codexExecutable = codex
	handler := monitorHost("127.0.0.1:7777")(monitorMux(catalog))
	const origin = "http://127.0.0.1:7777"
	source := monitorSourceID(root)
	runURL := "/api/run?source=" + source + "&id=" + runID
	read := func(url string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, origin+url, nil))
		return rec
	}
	current := func() (monitorMRApprovalView, int64) {
		t.Helper()
		rec := read(runURL)
		var response struct {
			Cut int64                 `json:"cut"`
			MR  monitorMRApprovalView `json:"mr_approval"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); rec.Code != 200 || err != nil || response.MR.MonitorMRApproval == nil {
			t.Fatalf("no Draft MR action: %d %v %s", rec.Code, err, rec.Body.String())
		}
		return response.MR, response.Cut
	}
	mr, cut := current()
	if mr.Status != "ready" || mr.Token == "" || mr.Head != head || mr.IID != 35 ||
		mr.ChatURL != "codex://threads/"+monitorMRTestChat {
		t.Fatalf("incorrect MR action: %+v %+v", mr, mr.MonitorMRApproval)
	}
	historical := read(fmt.Sprintf("%s&cut=%d", runURL, cut))
	if historical.Code != 200 || strings.Contains(historical.Body.String(), "mr_approval") {
		t.Fatalf("historical action leaked or snapshot failed: %d", historical.Code)
	}
	unbound := read("/api/run?source=" + monitorSourceID(legacyRoot) + "&id=" + legacy)
	if unbound.Code != 200 || strings.Contains(unbound.Body.String(), "mr_approval") {
		t.Fatalf("unbound Run was offered an approval: %d", unbound.Code)
	}

	post := func(site, token, review string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"source": source, "run": runID, "review": review})
		req := httptest.NewRequest(http.MethodPost, origin+monitorMRApprovalPath, strings.NewReader(string(body)))
		req.Header.Set("Origin", site)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-PriFly-MR-Approval", token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	for _, invalid := range []struct {
		site, token, review string
		status              int
	}{
		{"http://other.example", mr.Token, mr.Review, 403},
		{origin, "wrong-token", mr.Review, 403},
		{origin, mr.Token, "old-review", 409},
	} {
		if rec := post(invalid.site, invalid.token, invalid.review); rec.Code != invalid.status {
			t.Fatalf("unexpected refusal: %d %s", rec.Code, rec.Body)
		}
	}
	if rec := post(origin, mr.Token, mr.Review); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"retry"`) {
		t.Fatalf("failed executable should allow retry: %d %s", rec.Code, rec.Body)
	}
	if err := os.WriteFile(codex, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" >> \"$(dirname \"$0\")/codex-requests\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	// Concurrent approvals race for the same durable reservation.
	var concurrent sync.WaitGroup
	results := make([]*httptest.ResponseRecorder, 2)
	for i := range results {
		concurrent.Go(func() { results[i] = post(origin, mr.Token, mr.Review) })
	}
	concurrent.Wait()
	codes := map[int]int{}
	for _, result := range results {
		codes[result.Code]++
	}
	if codes[200] != 1 || codes[409] != 1 {
		t.Fatalf("concurrent results: %v", codes)
	}
	receiptURL := origin + "/api/run?" + (url.Values{"id": {runID}, "source": {source}}).Encode()
	data, err := os.ReadFile(log)
	if err != nil || strings.Count(string(data), "\n--thread\n") != 1 ||
		!strings.Contains(string(data), "queue\n--thread\n"+monitorMRTestChat+"\n--message\n") ||
		!strings.Contains(string(data), mr.URL) || !strings.Contains(string(data), head) ||
		!strings.Contains(string(data), receiptURL) || !strings.Contains(string(data), mr.Review) ||
		!strings.Contains(string(data), "development") || !strings.HasSuffix(string(data), "\n--resume\n") {
		t.Fatalf("unexpected delivery: %v %s", err, data)
	}
	handler = monitorHost("127.0.0.1:7777")(monitorMux(catalog))
	if after, _ := current(); after.Status != "queued" || after.Token != "" || after.Merged {
		t.Fatalf("delivery was not persisted independently of a merge: %+v", after)
	}

	glab := filepath.Join(root, "fake-glab")
	script := `#!/bin/sh
test "$*" = 'api --method GET --hostname gitlab.com projects/example%2Fproject/merge_requests/35' || exit 42
cat "$(dirname "$0")/gitlab.json"
`
	if err := os.WriteFile(glab, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	gitLab := newMonitorGitLab(t.Context(), glab, "gitlab.com")
	catalog.gitLab = gitLab
	for _, test := range []struct {
		state, sha, branch string
		wantMerged         bool
	}{
		{"opened", head, mr.TargetBranch, false},
		{"merged", strings.Repeat("b", 40), mr.TargetBranch, false},
		{"merged", head, "other", false},
		{"merged", head, mr.TargetBranch, true},
	} {
		payload, err := json.Marshal(map[string]any{
			"state": test.state, "iid": mr.IID, "web_url": mr.URL,
			"sha": test.sha, "diff_refs": map[string]string{"head_sha": test.sha},
			"source_branch": mr.SourceBranch, "target_branch": test.branch,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "gitlab.json"), payload, 0600); err != nil {
			t.Fatal(err)
		}
		// Advance past the previous observation's retry interval.
		gitLab.mu.Lock()
		clear(gitLab.checks)
		gitLab.mu.Unlock()
		if before, _ := current(); before.Merged {
			t.Fatal("merge appeared before any GitLab response")
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			gitLab.mu.Lock()
			active := gitLab.active
			gitLab.mu.Unlock()
			if active == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("GitLab check did not complete")
			}
			time.Sleep(10 * time.Millisecond)
		}
		after, _ := current()
		if after.Merged != test.wantMerged || after.Status != "queued" || after.Review != mr.Review {
			t.Fatalf("GitLab %s (%s, %s): merged=%v, delivery=%s, review=%s",
				test.state, test.sha, test.branch, after.Merged, after.Status, after.Review)
		}
	}
}

func monitorDraftMRFixture(t *testing.T, root, chat string) (string, string) {
	t.Helper()
	ctx := context.Background()
	if err := prifly.Init(root); err != nil {
		t.Fatal(err)
	}
	e, err := prifly.Open(root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	writeJSON := func(name string, value any) []byte {
		t.Helper()
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		data, err = flow.Canonical(data)
		if err != nil {
			t.Fatal(err)
		}
		writeFixtureFile(t, root, name, string(data))
		return data
	}
	digest := func(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }
	defs, _, err := prifly.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	builtin := func(id, version string) flow.Ref {
		t.Helper()
		for _, def := range defs {
			if def.Ref.ID == id && def.Ref.Version == version {
				return def.Ref
			}
		}
		t.Fatalf("missing definition %s@%s", id, version)
		return flow.Ref{}
	}
	schema := flow.Ref{ID: "test:schema/merge-request", Version: "1.4.0"}
	schema.Digest = digest(writeJSON("schemas/mr.json", map[string]string{
		"$schema": "https://json-schema.org/draft/2020-12/schema", "id": schema.ID, "version": schema.Version, "type": "object",
	}))
	notes := "# Publish fixture\nReturn the fixed Draft MR data.\n"
	writeFixtureFile(t, root, "resources/mr.md", notes)
	instructions := flow.Ref{ID: "test:context/mr", Version: "1.0.0", Digest: digest([]byte(notes))}
	step := flow.StepDefinition{SchemaVersion: "2", ID: "test:step/mr", Version: "1.0.0", Title: "Publish", Kind: "worker",
		Inputs: map[string]flow.InputPort{}, Outputs: map[string]flow.OutputPort{"mr": {Port: flow.Port{Format: "json", SchemaRef: &schema}, RequiredFor: []string{"pass"}}},
		InstructionsRef: &instructions, ContextRefs: []flow.Ref{}, RequiredCapabilities: []string{}, ResultCheckRefs: []flow.Ref{},
		ResultSchemaRef: builtin("core:schema/step-result", "1.0.0")}
	step.Executor.AdapterRef, step.Executor.Operation = builtin("core:adapter/assisted-session", "1.0.0"), "session"
	step.Effects.Class, step.Effects.RetryClass = "none", "never"
	stepRef := flow.Ref{ID: step.ID, Version: step.Version, Digest: digest(writeJSON("steps/mr.json", step))}
	writeJSON(e.Config.Configuration.RegistryFile, prifly.RegistryFile{SchemaVersion: "3", Entries: []prifly.Definition{
		{Ref: stepRef, Kind: "step", Path: "steps/mr.json"}, {Ref: schema, Kind: "schema", Path: "schemas/mr.json"},
		{Ref: instructions, Kind: "resource", Path: "resources/mr.md", ByteEncoding: "utf8_text", MediaType: "text/markdown; charset=utf-8"},
	}})
	writeJSON("brief.json", prifly.Brief{SchemaVersion: "1", ID: "test:brief/monitor-mr", Subject: "Publish Draft MR", DesiredOutcome: "Publish one Draft MR", InScope: []string{"Publish"}, OutOfScope: []string{}, CompletionCriteria: []string{"Publish"}, SourceRefs: []prifly.ArtifactRef{}, Assumptions: []string{}, Confirmation: "explicit"})
	policy := builtin("core:policy/local", "2.0.0")
	e.Config.Configuration.SemanticsProfile = flow.CoreProfile
	e.Config.Configuration.SchemaVersion = prifly.CoreContextConfigVersion
	e.Config.ConfigurationSchemaRef = builtin("core:schema/core-configuration", "2.0.0")
	e.Config.DefaultPolicyRef = policy
	e.Config.AdapterBindings["local_process"] = builtin("core:adapter/local-process", "2.0.0")
	writeJSON("prifly.json", e.Config)
	workflow := emptyCLIWorkflow(t)
	workflow.PolicyRef = policy
	workflow.AllowedOutcomes = []string{"succeeded"}
	workflow.Definition.Entry = "publish"
	workflow.Definition.Stages = map[string]flow.Stage{
		"publish": {Kind: "step", StepRef: stepRef, InputBindings: map[string]flow.Binding{}, On: map[string]string{"pass": "done"}},
		"done":    {Kind: "finish", Outcome: "succeeded", OutputBindings: map[string]flow.Binding{}},
	}
	writeJSON("workflows/mr.json", workflow)
	opts := prifly.StartOptions{CommandID: "command:fixture-mr", WorkflowFile: "workflows/mr.json", BriefFile: "brief.json", LaunchHost: "codex-app"}
	if chat != "" {
		opts.ChatURL = "codex://threads/" + chat
	}
	start, err := e.Start(ctx, opts)
	if err != nil || start.Receipt.Rejection != nil {
		t.Fatalf("start: %v %v", err, start.Receipt.Rejection)
	}
	runID := start.Receipt.RunID
	if err := e.Drive(ctx, runID); err != nil {
		t.Fatal(err)
	}
	tasks, err := e.SessionTasks(ctx, runID)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("session tasks: %v %v", tasks, err)
	}
	task, err := e.SessionTask(ctx, runID, tasks[0].AttemptID)
	if err != nil {
		t.Fatal(err)
	}
	head := strings.Repeat("a", 40)
	mr, err := flow.Canonical([]byte(fmt.Sprintf(`{"draft":true,"head_commit":%q,"source_branch":"feature/mr","target":{"canonical_id":"gitlab.com/example/project","provider_ref":"gitlab","branch":"development"},"published":{"remote_commit":%q,"mr_iid":35,"mr_url":"https://gitlab.com/example/project/-/merge_requests/35"}}`, head, head)))
	if err != nil {
		t.Fatal(err)
	}
	slot := task.Context.Outputs["mr"]
	if err := os.WriteFile(filepath.Join(task.Workspace, slot.Path), mr, 0600); err != nil {
		t.Fatal(err)
	}
	result := prifly.Result{SchemaVersion: "1", RunID: runID, StepInstanceID: task.StepInstanceID, AttemptID: task.AttemptID,
		EnvelopeDigest: task.EnvelopeDigest, Verdict: "pass", Outputs: map[string]prifly.ArtifactRef{"mr": {ArtifactID: slot.ArtifactID, Revision: slot.Revision, Digest: digest(mr)}},
		EvidenceRefs: []any{}, EffectReceiptRefs: []any{}, Summary: "Fixture published"}
	raw, _ := json.Marshal(result)
	submit := prifly.SessionSubmission{SchemaVersion: task.SchemaVersion, RunID: runID, AttemptID: task.AttemptID, EnvelopeDigest: task.EnvelopeDigest, Result: raw}
	if task.QuestionReport == "required" {
		submit.AnsweredQuestions = &[]prifly.AnsweredQuestion{}
	}
	receipt, err := e.SubmitSession(ctx, submit)
	if err != nil || receipt.Receipt.Rejection != nil {
		t.Fatalf("publish: %v %v", err, receipt.Receipt.Rejection)
	}
	if err := e.Drive(ctx, runID); err != nil {
		t.Fatal(err)
	}
	return runID, head
}
