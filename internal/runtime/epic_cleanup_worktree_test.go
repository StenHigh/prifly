package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stenhigh/prifly/internal/local"
)

func TestSharedWorktreeOwnershipRefusesForeignCheckout(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	first, second := contextRegistryRuntime(t), contextRegistryRuntime(t)
	repo := gitRepository(t)
	owned, err := first.ClaimWorktree(ctx, ClaimRequest{CommandID: "epic-worktree", Repository: repo, OwnerID: "epic-run"})
	if err != nil {
		t.Fatal(err)
	}
	path, err := first.ClaimWorkspacePath(owned)
	if err != nil {
		t.Fatal(err)
	}
	_, err = second.ClaimWorktree(ctx, ClaimRequest{
		CommandID: "foreign-checkout", Repository: path, OwnerID: "other-run", WorkspaceMode: "checkout",
	})
	if refusalCode(err) != "claim_conflict" {
		t.Fatalf("foreign checkout of an owned worktree: %v", err)
	}
	independent, err := second.ClaimWorktree(ctx, ClaimRequest{CommandID: "different-worktree", Repository: repo, OwnerID: "other-run"})
	if err != nil || independent.Path == owned.Path && second.Root == first.Root {
		t.Fatalf("independent worktrees must coexist: %+v %v", independent, err)
	}
	if _, err := first.ReleaseWorktree(ctx, ClaimReleaseRequest{CommandID: "release-first", ClaimID: owned.ID, Generation: owned.Generation}); err != nil {
		t.Fatal(err)
	}
	if _, err := second.ReleaseWorktree(ctx, ClaimReleaseRequest{CommandID: "release-second", ClaimID: independent.ID, Generation: independent.Generation}); err != nil {
		t.Fatal(err)
	}
	checkout, err := second.ClaimWorktree(ctx, ClaimRequest{
		CommandID: "next-checkout", Repository: repo, OwnerID: "other-run", WorkspaceMode: "checkout",
	})
	if err != nil {
		t.Fatalf("checkout after both claims were released: %v", err)
	}
	before, version, err := first.readClaims(ctx)
	if err != nil {
		t.Fatal(err)
	}
	request := ClaimRequest{
		CommandID: "competing-named", Repository: repo, OwnerID: "named-run",
		Naming: &WorktreeNamingRequest{Base: "competing", Policy: WorktreeNamingPolicy},
	}
	_, created, err := first.ClaimWorktreeWithOutcome(ctx, request)
	if refusalCode(err) != "claim_conflict" || created {
		t.Fatalf("named worktree reserved despite the foreign checkout: created=%t, %v", created, err)
	}
	after, afterVersion, err := first.readClaims(ctx)
	if err != nil || afterVersion != version || len(after.Claims) != len(before.Claims) {
		t.Fatalf("refusal changed the claims ledger: %+v, %v", after, err)
	}
	if _, err := second.ReleaseWorktree(ctx, ClaimReleaseRequest{CommandID: "release-checkout", ClaimID: checkout.ID, Generation: checkout.Generation}); err != nil {
		t.Fatal(err)
	}
	if _, created, err := first.ClaimWorktreeWithOutcome(ctx, request); err != nil || !created {
		t.Fatalf("retry after the conflict ended: created=%t, %v", created, err)
	}
}

func TestEpicCleanupStalePreviewAndRecovery(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, coordinator := driverProject(t, "pass", 10000)
	member, unrelated := driverStart(t, e), driverStart(t, e)
	commandID := newID("command")
	shared, err := e.Start(ctx, StartOptions{
		CommandID: commandID, WorkflowFile: "workflows/driver.json", BriefFile: "brief.json", Inputs: map[string]string{"source": "source.txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{coordinator, member, unrelated, shared.Receipt.RunID} {
		if err := e.Drive(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	storedRun := driverRun(t, e, shared.Receipt.RunID)
	sharedInput := storedRun.Inputs["source"]
	repo := gitRepository(t)
	var owned []WorktreeClaim
	for _, id := range []string{coordinator, member} {
		claim, err := e.ClaimWorktree(ctx, ClaimRequest{CommandID: newID("command"), Repository: repo, OwnerID: id})
		if err != nil {
			t.Fatal(err)
		}
		owned = append(owned, claim)
	}
	record, _, err := e.readClaims(ctx)
	if err != nil || len(record.Claims) != 2 {
		t.Fatalf("claims: %+v, %v", record, err)
	}
	record.Claims[0].RunID = coordinator
	released := e.clock.now()
	record.Claims[1].RunID, record.Claims[1].Status, record.Claims[1].Released = member, "released", &released
	plan := exampleEpicPlan()
	plan.OrchestratorRunID = coordinator
	epic := newEpic(plan, e.Installation.ID, e.Config.ID)
	epic.Status = "succeeded"
	epic.Tasks["a"].RunHistory = []string{member}
	seedTestEpicCleanup(t, e, epic, record)

	// Remove the shared proof without changing Git or the local ledger.
	ownership, err := openSharedOwnership(ctx, owned[1].Repository)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := e.sharedClaim(owned[1])
	if err != nil || ownership.forget(legacy) != nil {
		ownership.close()
		t.Fatalf("legacy fixture: %v", err)
	}
	ownership.close()
	root := e.Root
	e.Close()
	m, err := OpenMonitorMaintenance(root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	preview, err := m.PreviewEpicCleanup(ctx, coordinator)
	if err != nil || len(preview.Blocked) != 1 || !strings.Contains(preview.Blocked[0], "не подтверждает владение") {
		t.Fatalf("unproven old claim: %+v, %v", preview, err)
	}
	if _, err := m.ConfirmEpicCleanup(ctx, coordinator, preview.Digest); refusalCode(err) != "epic_not_deletable" {
		t.Fatalf("unproven old claim was not refused: %v", err)
	}
	ownership, err = openSharedOwnership(ctx, owned[1].Repository)
	if err != nil {
		t.Fatal(err)
	}
	err = ownership.reserve(legacy)
	ownership.close()
	if err != nil {
		t.Fatal(err)
	}
	review, err := m.reviewEpicCleanup(ctx, coordinator)
	if err != nil || len(review.preview.Blocked) != 0 || len(review.claims) != 2 || len(review.preview.Runs) != 2 {
		t.Fatalf("getting exact preview: %+v, %v", review.preview, err)
	}
	dirtyPath := filepath.Join(review.claims[1].Worktree.Path, "local.txt")
	if err := os.WriteFile(dirtyPath, []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ConfirmEpicCleanup(ctx, coordinator, review.preview.Digest); refusalCode(err) != "cleanup_plan_changed" {
		t.Fatalf("stale preview not refused: %v", err)
	}
	for _, tree := range review.claims {
		if _, err := os.Stat(tree.Worktree.Path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(dirtyPath); err != nil {
		t.Fatal(err)
	}

	// Simulate a stopped host after the first Git effect, before its receipt.
	journal := epicCleanupJournal{
		Version: 1, ID: review.preview.Operation, Authority: m.Installation.ID, Orchestrator: coordinator, Status: "running",
		EpicVersion: review.history.epicVersion, Runs: review.history.versions, Audit: review.history.audit,
		Items: []epicCleanupItem{{Review: review.claims[0], Phase: "intent"}, {Review: review.claims[1], Phase: "pending"}},
	}
	if _, err := m.writeEpicCleanup(ctx, journal, 0, nil, local.AuthorityChange{}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.git(ctx, repo, "worktree", "remove", "--end-of-options", review.claims[0].Worktree.Path); err != nil {
		t.Fatal(err)
	}
	m.Close()
	m, err = OpenMonitorMaintenance(root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	status, err := m.EpicCleanupStatus(ctx, journal.ID)
	if err != nil || status.Worktrees[0].Status != "removed" || status.Worktrees[1].Status != "pending" || len(status.DeletedRuns) != 0 {
		t.Fatalf("lost reply report: %+v, %v", status, err)
	}
	if err := os.WriteFile(dirtyPath, []byte("arrived during restart"), 0600); err != nil {
		t.Fatal(err)
	}
	status, err = m.ResumeEpicCleanup(ctx, journal.ID, "")
	if err != nil || !status.Reconfirm || status.Worktrees[0].Status != "removed" {
		t.Fatalf("changed remainder: %+v, %v", status, err)
	}
	if err := os.Remove(dirtyPath); err != nil {
		t.Fatal(err)
	}
	remainder, err := m.PreviewEpicCleanupRemainder(ctx, journal.ID)
	if err != nil || len(remainder.Blocked) != 0 {
		t.Fatalf("new review: %+v, %v", remainder, err)
	}
	status, err = m.ResumeEpicCleanup(ctx, journal.ID, remainder.Digest)
	if err != nil || status.Status != "completed" || len(status.DeletedRuns) != 2 {
		t.Fatalf("recovered operation: %+v, %v", status, err)
	}
	status, err = m.ConfirmEpicCleanup(ctx, coordinator, review.preview.Digest)
	if err != nil || status.ID != journal.ID || status.Status != "completed" {
		t.Fatalf("duplicate confirmation after history commit: %+v, %v", status, err)
	}
	for _, id := range []string{coordinator, member} {
		if _, _, err := m.load(ctx, id); !errors.Is(err, local.ErrNotFound) {
			t.Fatalf("deleted Run %s: %v", id, err)
		}
	}
	if _, _, err := m.load(ctx, unrelated); err != nil {
		t.Fatal("lost unrelated Run", err)
	}
	if _, data, err := m.Artifact(sharedInput); err != nil || string(data) != "pinned input" {
		t.Fatalf("lost an input shared with an unrelated Run: %q, %v", data, err)
	}
	if receipt, err := m.Receipt(ctx, commandID); err != nil || receipt.RunID != shared.Receipt.RunID {
		t.Fatalf("lost command receipt: %+v, %v", receipt, err)
	}
	if candidates, err := m.EpicCleanupCandidates(ctx); err != nil || slices.Contains(candidates, coordinator) {
		t.Fatalf("deleted epic remains in catalogue: %v, %v", candidates, err)
	}
	for _, claim := range owned {
		if _, err := m.resolveCommit(ctx, repo, claim.Branch); err != nil {
			t.Fatal("branch must survive:", err)
		}
		path, err := m.claimWorkspacePath(claim)
		if err != nil {
			t.Fatal(err)
		}
		got, err := m.worktreeRegistration(ctx, repo, path)
		if err != nil || got != nil {
			t.Fatalf("Git still lists removed copy: %+v, %v", got, err)
		}
	}
	if err := m.Store.Verify(ctx); err != nil {
		t.Fatal(err)
	}
}

func seedTestEpicCleanup(t *testing.T, e *Engine, epic Epic, record ClaimRecord) {
	t.Helper()
	for key, value := range map[string]any{AuthorityClaimsKey: record, epicKey(epic.Plan.OrchestratorRunID): epic} {
		data, err := canonicalState(value)
		if err != nil {
			t.Fatal(err)
		}
		applied, err := e.Store.ApplyAuthority(context.Background(), local.AuthorityCommand{ID: newID("command"), Actor: e.owner, Key: key, Payload: data}, func(local.AuthoritySnapshot) (local.AuthorityChange, error) {
			return local.AuthorityChange{Data: data}, nil
		})
		if err != nil || applied.Receipt.Rejection != nil {
			t.Fatalf("seed %s: %v, %+v", key, err, applied.Receipt.Rejection)
		}
	}
}

func TestEpicWorktreeRefusesHiddenIndexChanges(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := contextRegistryRuntime(t)
	repo := gitRepository(t)
	for _, flag := range []string{"assume-unchanged", "skip-worktree"} {
		claim, err := e.ClaimWorktree(ctx, ClaimRequest{CommandID: "claim:" + flag, Repository: repo, OwnerID: "run:epic"})
		if err != nil {
			t.Fatal(err)
		}
		path, err := e.claimWorkspacePath(claim)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.git(ctx, path, "update-index", "--"+flag, "--", "README.md"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "README.md"), []byte("hidden local work"), 0600); err != nil {
			t.Fatal(err)
		}
		review, err := e.inspectEpicWorktree(ctx, claim, nil)
		if err != nil || review.Worktree.Status != "blocked" {
			t.Errorf("%s must block deletion: %+v, %v", flag, review.Worktree, err)
		}
	}
}

func TestEpicWorktreeAcceptsRenumberedVolume(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := contextRegistryRuntime(t)
	repo := gitRepository(t)
	claim, err := e.ClaimWorktree(ctx, ClaimRequest{CommandID: "owned", Repository: repo, OwnerID: "run:epic"})
	if err != nil {
		t.Fatal(err)
	}
	claim.Device += 4
	ownership, err := openSharedOwnership(ctx, claim.Repository)
	if err != nil {
		t.Fatal(err)
	}
	// The saved facts agree. Only the OS device number changed after reboot.
	err = e.reserveSharedClaim(ownership, claim)
	ownership.close()
	if err != nil {
		t.Fatal(err)
	}
	review, err := e.inspectEpicWorktree(ctx, claim, nil)
	if err != nil || review.Worktree.Status != "ready" {
		t.Fatalf("retained claim lost its Git identity after reboot: %+v, %v", review.Worktree, err)
	}
}

func TestEpicCleanupClearsOwnershipOfAbsentWorktree(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, coordinator := driverProject(t, "pass", 10000)
	if err := e.Drive(ctx, coordinator); err != nil {
		t.Fatal(err)
	}
	repo := gitRepository(t)
	claim, err := e.ClaimWorktree(ctx, ClaimRequest{CommandID: "owned", Repository: repo, OwnerID: coordinator})
	if err != nil {
		t.Fatal(err)
	}
	path, err := e.claimWorkspacePath(claim)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.git(ctx, repo, "worktree", "remove", "--end-of-options", path); err != nil {
		t.Fatal(err)
	}
	record, _, err := e.readClaims(ctx)
	if err != nil {
		t.Fatal(err)
	}
	record.Claims[0].RunID = coordinator
	plan := exampleEpicPlan()
	plan.OrchestratorRunID = coordinator
	epic := newEpic(plan, e.Installation.ID, e.Config.ID)
	epic.Status = "succeeded"
	seedTestEpicCleanup(t, e, epic, record)
	root := e.Root
	e.Close()
	maintenance, err := OpenMonitorMaintenance(root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer maintenance.Close()
	preview, err := maintenance.PreviewEpicCleanup(ctx, coordinator)
	if err != nil || len(preview.Blocked) != 0 || len(preview.Worktrees) != 1 || preview.Worktrees[0].Status != "absent" {
		t.Fatalf("preview of absent worktree: %+v, %v", preview, err)
	}
	res, err := maintenance.ConfirmEpicCleanup(ctx, coordinator, preview.Digest)
	if err != nil || res.Status != "completed" {
		t.Fatalf("cleanup of absent worktree: %+v, %v", res, err)
	}
	second := contextRegistryRuntime(t)
	if _, err := second.ClaimWorktree(ctx, ClaimRequest{
		CommandID: "next-checkout", Repository: repo, OwnerID: "other-run", WorkspaceMode: "checkout",
	}); err != nil {
		t.Fatalf("the absent worktree still holds the Git repository: %v", err)
	}
}
