package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stenhigh/prifly/internal/flow"
)

func TestCleanupReleasesExplicitAttachmentAndKeepsReceipt(t *testing.T) {
	t.Parallel()
	e, id, claim := assistedFixture(t)
	ctx := t.Context()
	task := handOver(t, e, id)
	command := AttachmentCommand{SchemaVersion: attachmentVersion, CommandID: "command:attach-report", RunID: id, StepID: task.StepInstanceID, AttemptID: task.AttemptID, EnvelopeDigest: task.EnvelopeDigest, OutputPort: "plan", Path: "review.txt"}
	path := filepath.Join(task.Workspace, command.Path)
	if err := os.WriteFile(path, []byte("unique attachment body"), 0600); err != nil {
		t.Fatal(err)
	}
	first, err := e.AttachSession(ctx, command)
	if err != nil || first.Receipt.Rejection != nil {
		t.Fatalf("attach: %+v %v", first, err)
	}
	var row Attachment
	if err := json.Unmarshal(first.Receipt.Result, &row); err != nil || row.Ref == nil {
		t.Fatalf("attachment receipt: %s %v", first.Receipt.Result, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SubmitSession(ctx, hostResult(t, e, task, "planned")); err != nil {
		t.Fatal(err)
	}
	if err := e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	replay, err := e.AttachSession(ctx, command)
	if err != nil || !replay.Duplicate || string(replay.Receipt.Result) != string(first.Receipt.Result) {
		t.Fatalf("replay after settlement: %+v %v", replay, err)
	}
	if _, err := e.ReleaseWorktree(ctx, ClaimReleaseRequest{CommandID: "command:release", ClaimID: claim.ID, Generation: claim.Generation}); err != nil {
		t.Fatal(err)
	}
	root := e.Root
	e.Close()
	m, err := OpenMonitorMaintenance(root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	plan, err := m.PreviewCleanup(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Cleanup(ctx, id, plan.Digest); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, artifactMetadataPath(row.Ref.ArtifactID))); !os.IsNotExist(err) {
		t.Fatalf("explicit attachment survived its Run: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, m.Config.Configuration.ArtifactRoot, strings.TrimPrefix(row.Ref.Digest, "sha256:"))); !os.IsNotExist(err) {
		t.Fatalf("attachment bytes survived their Run: %v", err)
	}
	saved, err := m.Store.LookupReceipt(ctx, first.Receipt.Actor, command.CommandID)
	if err != nil || string(saved.Result) != string(first.Receipt.Result) {
		t.Fatalf("cleanup lost the receipt: %+v %v", saved, err)
	}
}

func TestCleanupReleasesUnacceptedOutputWhileRunIsRetained(t *testing.T) {
	t.Parallel()
	e, id, _ := assistedWorkspaceFixtureWithDecisions(t, "", nil, nil, func(step *flow.StepDefinition) {
		optional := step.Outputs["plan"]
		optional.RequiredFor = []string{}
		step.Outputs["optional"] = optional
	})
	ctx := t.Context()
	task := handOver(t, e, id)
	attach := func(port, url string) ArtifactRef {
		t.Helper()
		cmd := AttachmentCommand{SchemaVersion: attachmentVersion, CommandID: "command:attach-" + port, RunID: id, StepID: task.StepInstanceID, AttemptID: task.AttemptID, EnvelopeDigest: task.EnvelopeDigest, OutputPort: port, URL: url}
		result, err := e.AttachSession(ctx, cmd)
		var row Attachment
		if err != nil || result.Receipt.Rejection != nil || json.Unmarshal(result.Receipt.Result, &row) != nil || row.Ref == nil {
			t.Fatalf("attach to %s: %+v %v", port, result, err)
		}
		return *row.Ref
	}
	accepted := attach("plan", "https://example.org/accepted")
	discarded := attach("optional", "https://example.org/discarded")
	if _, err := e.SubmitSession(ctx, hostResult(t, e, task, "planned")); err != nil {
		t.Fatal(err)
	}
	if err := e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	root := e.Root
	e.Close()
	m, err := OpenMonitorMaintenance(root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	plan, err := m.PreviewCleanup(ctx, "")
	if err != nil || len(plan.Runs) != 0 {
		t.Fatalf("claim must retain the Run: %+v %v", plan, err)
	}
	if _, err := m.Cleanup(ctx, "", plan.Digest); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Artifact(accepted); err != nil {
		t.Fatalf("accepted attachment: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, artifactMetadataPath(discarded.ArtifactID))); !os.IsNotExist(err) {
		t.Fatalf("unaccepted attachment remained in storage: %v", err)
	}
}

func TestCleanupRefusesUnfinishedAndUnresolved(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"running", "waiting", "pending", "uncertain", "stopping"} {
		if cleanupRefusal(Run{Status: status, Settled: &Observation{}}) == "" {
			t.Fatal("accepted", status)
		}
	}
	for _, run := range []Run{
		{Status: "completed"},
		{Status: "completed", Settled: &Observation{}, HasUnresolvedEffects: true},
		{Status: "cancelled", Settled: &Observation{}, Attempts: map[string]*Attempt{"a": {}}},
		{Status: "failed", Settled: &Observation{}, ResumeRequired: true},
	} {
		if cleanupRefusal(run) == "" {
			t.Fatal("accepted incomplete terminal Run")
		}
	}
	for _, status := range []string{"completed", "failed", "cancelled"} {
		if reason := cleanupRefusal(Run{Status: status, Settled: &Observation{}}); reason != "" {
			t.Fatal(status, reason)
		}
	}
}

func TestCleanupRemovesOnlyOwnedWorkspace(t *testing.T) {
	t.Parallel()
	e, id := driverProject(t, "pass", 10000)
	ctx := context.Background()
	if err := e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	run := driverRun(t, e, id)
	if reason := cleanupRefusal(run); reason != "" {
		t.Fatal(reason, run.Status)
	}
	var workspace string
	for _, a := range run.Attempts {
		workspace = a.Workspace
	}
	outside := filepath.Join(t.TempDir(), "keep.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(workspace, "external-link")); err != nil {
		t.Fatal(err)
	}
	root := e.Root
	e.Close()
	m, err := OpenMonitorMaintenance(root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	// A validation probe in metadata blocks even a single-Run cleanup. Name
	// the probe, keep the Run, and allow retry once probes leave metadata.
	probe := filepath.Join(root, ".prifly", "fp")
	if err := os.Mkdir(probe, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(probe, "symlinked.json")); err != nil {
		t.Fatal(err)
	}
	for _, selected := range []string{id, ""} {
		_, err := m.PreviewCleanup(ctx, selected)
		problem, _ := ProblemFor(err)
		if err == nil || problem.Code != "unsafe_path" || !strings.Contains(problem.Message, ".prifly/fp/symlinked.json") {
			t.Fatalf("cleanup must name the blocking metadata link: %+v (%v)", problem, err)
		}
	}
	if _, err := m.Cleanup(ctx, id, "unconfirmed"); err != nil {
		problem, _ := ProblemFor(err)
		if problem.Code != "unsafe_path" || !strings.Contains(problem.Message, ".prifly/fp/symlinked.json") {
			t.Fatalf("cleanup must recheck metadata before the digest: %+v", problem)
		}
	} else {
		t.Fatal("cleanup ignored the metadata link")
	}
	if kept := driverRun(t, m, id); kept.ID != id {
		t.Fatal("refused cleanup removed the Run")
	}
	if err := os.Rename(probe, filepath.Join(root, "fp")); err != nil {
		t.Fatal(err)
	}
	plan, err := m.PreviewCleanup(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(workspace, 0500); err != nil {
		t.Fatal(err)
	}
	result, err := m.Cleanup(ctx, id, plan.Digest)
	if err != nil || result.DeletedRuns != 1 || len(result.Warnings) == 0 {
		t.Fatal("partial cleanup was not reported", result, err)
	}
	if err = os.Chmod(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	plan, err = m.PreviewCleanup(ctx, "")
	if err != nil {
		t.Fatal("cannot recover orphan workspace", err)
	}
	result, err = m.Cleanup(ctx, "", plan.Digest)
	if err != nil || len(result.Warnings) > 0 {
		t.Fatal(result, err)
	}
	if _, err = os.Stat(workspace); !os.IsNotExist(err) {
		t.Fatal("workspace survived", err)
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "outside" {
		t.Fatal("symlink target changed", err)
	}
	if err = m.Store.Verify(ctx); err != nil {
		t.Fatal(err)
	}
}
