package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stenhigh/prifly/internal/local"
)

func TestAttachmentCandidatesKeepFieldsAndMarkdownDestinations(t *testing.T) {
	t.Parallel()
	data, err := json.Marshal(map[string]any{
		"reference":    "docs/spec",
		"description":  "Read [the report](<full report.md#changes>) and https://example.org/test.",
		"nested/field": []string{"~~~\nignored.md\n~~~\nshot.png"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rows, base, more := attachmentCandidates(Artifact{Format: "json"}, data)
	if base != "docs/spec" || more || len(rows) != 3 || rows[0].Target != "full report.md#changes" || rows[1].Target != "https://example.org/test" || rows[2].Field != "/nested~1field/0" || rows[2].Target != "shot.png" {
		t.Fatalf("unexpected candidates: %s %v %+v", base, more, rows)
	}
}

func TestAttachmentRejectsUnconfinedFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Symlink(filepath.Join(dir, "outside"), filepath.Join(dir, "symlink.txt")); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"symlink.txt", "/etc/hosts", "../outside", ".git/config", "dir/", "missing.txt"} {
		row, err := (&Engine{}).captureLink("run:test", dir, "", Attachment{Target: target, Origin: "text"}, newAttachmentBudget(nil))
		if err != nil || row.Ref != nil || row.Reason == "" {
			t.Fatalf("%q: %+v %v", target, row, err)
		}
	}
}

func TestAttachmentRetentionBudgetAndLegacyView(t *testing.T) {
	t.Parallel()
	data, err := json.Marshal(RunAttachments{RunID: "run:old"})
	if err != nil || strings.Contains(string(data), "attach") {
		t.Fatalf("%s %v", data, err)
	}
	run := Run{ID: "run:test"}
	first := ArtifactRef{"artifact:first", 1, "sha256:" + strings.Repeat("a", 64)}
	second := ArtifactRef{"artifact:second", 1, "sha256:" + strings.Repeat("b", 64)}
	rows := []Attachment{{Name: "a", Ref: &first, Size: attachmentByteBudget}, {Name: "b", Ref: &first, Size: attachmentByteBudget}, {Name: "c", Ref: &second, Size: 1}}
	data, err = attachmentWrite(run, rows, false, false).Transform(local.AuthoritySnapshot{})
	var result RunAttachments
	if err != nil || json.Unmarshal(data, &result) != nil || !result.Truncated || len(result.Attach) != 2 {
		t.Fatalf("%s %v", data, err)
	}
	_, err = attachmentWrite(run, rows[2:], false, true).Transform(local.AuthoritySnapshot{Data: data})
	if err == nil {
		t.Fatal("explicit attachment crossed the Run budget")
	}
	index, err := attachmentWrite(run, nil, false, false).Transform(local.AuthoritySnapshot{})
	if err != nil || !strings.Contains(string(index), `"attach":[]`) {
		t.Fatalf("%s %v", index, err)
	}
}

func TestAttachmentPendingVisibilityRequiresAcceptedPort(t *testing.T) {
	t.Parallel()
	attempt := &Attempt{ID: "attempt:test"}
	run := Run{Attempts: map[string]*Attempt{attempt.ID: attempt}}
	row := Attachment{Attempt: attempt.ID, Output: "report"}
	if _, ok := visibleAttachment(run, row); ok {
		t.Fatal("unaccepted output is visible")
	}
	ref := ArtifactRef{ArtifactID: "artifact:report", Revision: 1, Digest: "sha256:" + strings.Repeat("a", 64)}
	attempt.Accepted = &Result{Outputs: map[string]ArtifactRef{"report": ref}}
	if bound, ok := visibleAttachment(run, row); !ok || bound.Parent != ref {
		t.Fatalf("missing accepted port %+v", bound)
	}
}

func TestSettledUnacceptedPortReleasesAttachmentBudget(t *testing.T) {
	t.Parallel()
	a := &Attempt{ID: "attempt:first", Settled: &Observation{}}
	r := Run{ID: "run:test", Attempts: map[string]*Attempt{a.ID: a}}
	unaccepted := ArtifactRef{ArtifactID: "artifact:pending"}
	large := Attachment{Attempt: a.ID, Output: "optional", Ref: &unaccepted, Size: attachmentByteBudget}
	index, err := json.Marshal(RunAttachments{SchemaVersion: attachmentVersion, RunID: r.ID, Attach: []Attachment{large}})
	if err != nil {
		t.Fatal(err)
	}
	next := ArtifactRef{ArtifactID: "artifact:next"}
	small := Attachment{Name: "next", Ref: &next, Size: 1}
	write := func() ([]byte, error) {
		return attachmentWrite(r, []Attachment{small}, false, true).Transform(local.AuthoritySnapshot{Data: index})
	}
	r.PendingAcceptance = &PendingAcceptance{ProducerAttemptID: a.ID, Bindings: map[string]ArtifactRef{"optional": unaccepted}}
	if _, err := write(); err == nil {
		t.Fatal("pending acceptance lost its reserved bytes")
	}
	r.PendingAcceptance = nil
	data, err := write()
	var after RunAttachments
	if err != nil || json.Unmarshal(data, &after) != nil || len(after.Attach) != 1 || after.Attach[0].Name != small.Name {
		t.Fatalf("unaccepted port still occupies the Run budget: %s %v", data, err)
	}
}

func TestAttachmentPreservesPathAndURLBoundaries(t *testing.T) {
	t.Parallel()
	rows, _, _ := attachmentCandidates(Artifact{MediaType: "text/plain"}, []byte("/notes.md C:\\docs\\notes.md file:///tmp/notes.md (https://example.org/topic_(one))."))
	want := []string{"/notes.md", "C:\\docs\\notes.md", "file:///tmp/notes.md", "https://example.org/topic_(one)"}
	if len(rows) != len(want) {
		t.Fatalf("found %+v", rows)
	}
	for i, row := range rows {
		if row.Target != want[i] {
			t.Fatalf("target %d: %q, want %q", i, row.Target, want[i])
		}
	}
}

func TestLaunchAttachmentSourceScope(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ root, project, source, wantRoot, wantBase string }{
		{"/checkout", "/checkout", "/checkout/docs/task.json", "/checkout", "docs"},
		{"/work", "/checkout", "/checkout/docs/brief.json", "/work", "docs"},
		{"/work", "/checkout", "/outside/task.json", "", ""},
		{"", "", "/outside/task.json", "", ""},
		{"", "", "docs/raw.csv", "/authority", "docs"},
		{"/work", "", "/work/docs/input.csv", "/work", "docs"},
		{"/checkout", "/checkout", "-", "/checkout", ""},
	} {
		root, base := attachmentDocumentBase(test.root, test.project, "/authority", test.source)
		if root != test.wantRoot || base != test.wantBase {
			t.Fatalf("%+v: got %q %q", test, root, base)
		}
	}
	engine := Engine{Root: "/checkout/store"}
	if !engine.attachmentAuthorityFile("/checkout", "store/definitions.json") ||
		engine.attachmentAuthorityFile("/checkout", "store-guide.md") ||
		engine.attachmentAuthorityFile("/checkout/store/work/attempt", "result.txt") {
		t.Fatal("incorrect authority file boundary")
	}
}

func TestAttachmentRecordedAfterHistoricalCut(t *testing.T) {
	t.Parallel()
	e, id, _ := assistedFixture(t)
	task := handOver(t, e, id)
	r, _, err := e.load(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Manifest ArtifactRef `json:"context_manifest_ref"`
	}
	if err := json.Unmarshal(r.Attempts[task.AttemptID].Envelope, &envelope); err != nil {
		t.Fatal(err)
	}
	cmd := AttachmentCommand{SchemaVersion: attachmentVersion, CommandID: "command:historical-report", RunID: id, StepID: task.StepInstanceID, AttemptID: task.AttemptID, EnvelopeDigest: task.EnvelopeDigest, Parent: &envelope.Manifest, URL: "https://example.org/historical-report"}
	result, err := e.AttachSession(t.Context(), cmd)
	if err != nil || result.Receipt.Rejection != nil {
		t.Fatalf("attach: %+v %v", result, err)
	}
	for _, test := range []struct {
		cut  int64
		want bool
	}{{result.Receipt.Cut - 1, false}, {result.Receipt.Cut, true}} {
		index, err := e.AttachmentsAt(t.Context(), id, test.cut)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, row := range index.Attach {
			if row.Target == cmd.URL {
				found = true
			}
		}
		if found != test.want {
			t.Fatalf("cut %d: found=%v, want %v", test.cut, found, test.want)
		}
	}
}
