package runtime

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stenhigh/prifly/internal/flow"
)

func TestInstallationResetPreviewWithCompletedRun(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e, id, _ := assistedFixture(t)
	task := handOver(t, e, id)
	if _, err := e.SubmitSession(ctx, hostResult(t, e, task, "planned")); err != nil {
		t.Fatal(err)
	}
	if err := e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	run := driverRun(t, e, id)
	if run.Status != "completed" || run.Outcome == nil || *run.Outcome != "succeeded" {
		t.Fatalf("expected a successful Run, got %s %v", run.Status, run.Outcome)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}

	view, err := ResetLocalInstallation(ctx, InstallationResetOptions{UserDir: t.TempDir(), ScanRoots: []string{e.Root}})
	if err != nil || len(view.Blockers) != 0 || view.Digest == "" || len(view.Authorities) != 1 || view.Authorities[0].ID != e.Installation.ID {
		t.Fatalf("preview after completion: %v, blockers: %+v, authorities: %+v", err, view.Blockers, view.Authorities)
	}
	reader, err := Open(e.Root, true)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if got := driverRun(t, reader, id); got.Status != run.Status {
		t.Fatalf("preview changed Run status to %s", got.Status)
	}
}

func TestInstallationResetPreviewBlocksActiveSession(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e, id, _ := assistedFixture(t)
	task := handOver(t, e, id)
	if _, err := e.TakeSession(ctx, id, task.AttemptID); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}

	view, err := ResetLocalInstallation(ctx, InstallationResetOptions{UserDir: t.TempDir(), ScanRoots: []string{e.Root}})
	if err != nil || view.Digest != "" || len(view.Blockers) != 1 || !strings.HasPrefix(view.Blockers[0].Reason, "reset_execution_active:") {
		t.Fatalf("preview with active session: %v, blockers: %+v, digest: %q", err, view.Blockers, view.Digest)
	}
}

func TestInstallationResetReconcilesInterruptedRemovalAndFreshConfirmation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	opts := InstallationResetOptions{UserDir: filepath.Join(root, "user"), ScanRoots: []string{filepath.Join(root, "original")}}
	authority := opts.ScanRoots[0]
	if err := InitProfile(authority, flow.Profile); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "preserved.txt")
	if err := os.WriteFile(outside, []byte("external bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(authority, ".prifly/state/link")); err != nil {
		t.Fatal(err)
	}

	view, err := ResetLocalInstallation(ctx, opts)
	if err != nil || len(view.Blockers) > 0 || len(view.Objects) == 0 || view.Objects[0].Kind != "state" {
		t.Fatalf("preview: %+v, %v", view, err)
	}
	view.OperationID = newID("reset")
	journal := resetJournal{Plan: view, Pending: true}
	if err := os.Mkdir(opts.UserDir, 0700); err != nil {
		t.Fatal(err)
	}
	journalDir := filepath.Join(opts.UserDir, resetJournalName)
	if err := startResetJournal(journalDir, journal); err != nil {
		t.Fatal(err)
	}
	state := view.Objects[0].Path
	staged := filepath.Join(filepath.Dir(state), resetQuarantineName(journal, 0))
	if err := os.Rename(state, staged); err != nil {
		t.Fatal(err)
	}
	journal.DirectoryEntries = testApprovedDirectory(t, staged, view.Objects[0])
	if err := saveResetJournal(journalDir, journal); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(staged, "state.sqlite3")); err != nil {
		t.Fatal(err)
	}
	remaining := filepath.Join(authority, ".prifly/artifacts/new")
	if err := os.WriteFile(remaining, []byte("changed after confirmation"), 0600); err != nil {
		t.Fatal(err)
	}

	// A newly initialized Authority is outside this operation, even when
	// current-user discovery would find it on a new reset.
	second := filepath.Join(opts.UserDir, "authorities", "c15da6c0ea7d115dedeca74b74f87a2f8fee66f836e6bf201bec49964b08bba09")
	if err := InitProfile(second, flow.Profile); err != nil {
		t.Fatal(err)
	}
	opts.ScanRoots = nil
	pending, err := ResetLocalInstallation(ctx, opts)
	if err != nil || pending.OperationID != journal.Plan.OperationID || pending.Status != "incomplete" {
		t.Fatalf("pending: %+v, %v", pending, err)
	}
	opts.Resume = pending.OperationID
	updated, err := ResetLocalInstallation(ctx, opts)
	checkResetFault(t, err, "reset_stale_confirmation")
	if updated.Digest == "" || updated.Digest == view.Digest || updated.Status != "remainder" {
		t.Fatalf("remainder: %+v", updated)
	}
	if _, err := os.Stat(remaining); err != nil {
		t.Fatal("review removed a file before renewed confirmation", err)
	}

	opts.Confirm = updated.Digest
	done, err := ResetLocalInstallation(ctx, opts)
	if err != nil || done.Status != "completed" || done.Completed != len(view.Objects) {
		t.Fatalf("completed: %+v, %v", done, err)
	}
	for _, path := range []string{staged, remaining, filepath.Join(authority, resetInstallationFile), journalDir} {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("reset left %s: %v", path, err)
		}
	}
	if _, err := os.Stat(filepath.Join(second, resetInstallationFile)); err != nil {
		t.Fatal("resume changed an Authority outside the approved scope", err)
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "external bytes" {
		t.Fatalf("reset changed a symlink target: %q, %v", data, err)
	}
}

func TestInstallationResetRefusesAnOpenAuthorityAndUnrelatedGitRepository(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	authority := filepath.Join(root, "authority")
	opts := InstallationResetOptions{UserDir: filepath.Join(root, "user"), ScanRoots: []string{authority}}
	if err := InitProfile(authority, flow.Profile); err != nil {
		t.Fatal(err)
	}
	preview, err := ResetLocalInstallation(ctx, opts)
	if err != nil || preview.Digest == "" {
		t.Fatalf("preview: %+v, %v", preview, err)
	}
	engine, err := Open(authority, true)
	if err != nil {
		t.Fatal(err)
	}
	opts.Confirm = preview.Digest
	_, err = ResetLocalInstallation(ctx, opts)
	checkResetFault(t, err, "reset_blocked")
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(authority, ".prifly/work/unrelated/.git")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	_, err = ResetLocalInstallation(ctx, opts)
	checkResetFault(t, err, "reset_blocked")
	if _, err := os.Stat(directory); err != nil {
		t.Fatal("reset did not preserve the unrelated repository", err)
	}

	first, err := LockLocalInstallation(opts.UserDir, true)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := LockLocalInstallation(opts.UserDir, true)
	if second != nil {
		_ = second.Close()
	}
	checkResetFault(t, err, "reset_installation_busy")
	if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
		t.Fatalf("expected contention from directory lock, got %v", err)
	}
}

func TestInstallationResetResumesAnInterruptedGitRemoval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root, repository := t.TempDir(), gitRepository(t)
	authority := filepath.Join(root, "authority")
	if err := InitProfile(authority, flow.Profile); err != nil {
		t.Fatal(err)
	}
	engine, err := Open(authority, false)
	if err != nil {
		t.Fatal(err)
	}
	claim, claimErr := engine.ClaimWorktree(ctx, ClaimRequest{
		CommandID: "command:reset-git", OwnerID: "session:reset-git", Repository: repository,
	})
	if err := errors.Join(claimErr, engine.Close()); err != nil {
		t.Fatal(err)
	}
	opts := InstallationResetOptions{UserDir: filepath.Join(root, "user"), ScanRoots: []string{authority}}
	view, err := ResetLocalInstallation(ctx, opts)
	if err != nil || len(view.Objects) == 0 || view.Objects[0].Kind != "worktree" {
		t.Fatalf("preview: %+v, %v", view, err)
	}
	refs, err := resetGit(ctx, repository, "show-ref")
	if err != nil {
		t.Fatal(err)
	}
	view.OperationID = newID("reset")
	journal := resetJournal{Plan: view, Pending: true}
	if err := os.Mkdir(opts.UserDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := startResetJournal(filepath.Join(opts.UserDir, resetJournalName), journal); err != nil {
		t.Fatal(err)
	}
	// Model the effect boundary between Git removing the directory and Git
	// removing the administrative entry. The exact approval is in the journal.
	if err := os.RemoveAll(view.Objects[0].Path); err != nil {
		t.Fatal(err)
	}
	opts.ScanRoots, opts.Resume = nil, view.OperationID
	done, err := ResetLocalInstallation(ctx, opts)
	if err != nil || done.Status != "completed" {
		t.Fatalf("resume: %+v, %v", done, err)
	}
	w := view.Objects[0].Git
	registration, err := resetWorktreeRegistration(ctx, w)
	if err != nil || registration != nil {
		t.Fatalf("residual registration: %+v, %v", registration, err)
	}
	ledger, err := readSharedOwnership(w.Repository.CommonDir)
	if err != nil || ledger.claims[claim.ID].ID != "" {
		t.Fatalf("residual ownership: %+v, %v", ledger, err)
	}
	after, err := resetGit(ctx, repository, "show-ref")
	if err != nil || after != refs {
		t.Fatalf("Git refs changed: %q, %v", after, err)
	}
}

func TestInstallationResetFindsNestedExplicitAuthorities(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	outer := filepath.Join(root, "outer")
	nested := filepath.Join(outer, "ordinary-directory", "nested")
	for _, authority := range []string{outer, nested} {
		if err := InitProfile(authority, flow.Profile); err != nil {
			t.Fatal(err)
		}
	}
	opts := InstallationResetOptions{UserDir: filepath.Join(root, "user"), ScanRoots: []string{outer}}
	view, err := ResetLocalInstallation(ctx, opts)
	if err != nil || len(view.Blockers) != 0 || len(view.Authorities) != 2 || view.Authorities[1].Path != nested {
		t.Fatalf("nested Authority missing from review: %+v, %v", view.Authorities, err)
	}
}

func TestInstallationResetRemainderRefusesNewCheckoutOwnership(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root, repository := t.TempDir(), gitRepository(t)
	authority := filepath.Join(root, "authority")
	if err := InitProfile(authority, flow.Profile); err != nil {
		t.Fatal(err)
	}
	opts := InstallationResetOptions{UserDir: filepath.Join(root, "user"), ScanRoots: []string{authority}}
	view, err := ResetLocalInstallation(ctx, opts)
	if err != nil || view.Digest == "" {
		t.Fatalf("preview: %+v, %v", view, err)
	}
	view.OperationID = newID("reset")
	if err := os.Mkdir(opts.UserDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := startResetJournal(filepath.Join(opts.UserDir, resetJournalName), resetJournal{Plan: view}); err != nil {
		t.Fatal(err)
	}
	engine, err := Open(authority, false)
	if err != nil {
		t.Fatal(err)
	}
	claim, claimErr := engine.ClaimWorktree(ctx, ClaimRequest{
		CommandID: "command:reset-new-checkout", OwnerID: "session:new-checkout", Repository: repository, WorkspaceMode: "checkout",
	})
	if err := errors.Join(claimErr, engine.Close()); err != nil {
		t.Fatal(err)
	}
	opts.ScanRoots, opts.Resume = nil, view.OperationID
	remaining, err := ResetLocalInstallation(ctx, opts)
	checkResetFault(t, err, "reset_scope_changed")
	if remaining.Completed != 0 {
		t.Fatalf("unexpected progress with a new claim: %+v", remaining)
	}
	engine, err = Open(authority, false)
	if err != nil {
		t.Fatal(err)
	}
	_, releaseErr := engine.ReleaseWorktree(ctx, ClaimReleaseRequest{
		CommandID: "command:reset-release-checkout", ClaimID: claim.ID, Generation: claim.Generation,
	})
	if err := errors.Join(releaseErr, engine.Close()); err != nil {
		t.Fatal(err)
	}
	review, err := ResetLocalInstallation(ctx, opts)
	checkResetFault(t, err, "reset_stale_confirmation")
	opts.Confirm = review.Digest
	result, err := ResetLocalInstallation(ctx, opts)
	if err != nil || result.Status != "completed" {
		t.Fatalf("resume after release: %+v, %v", result, err)
	}
	if _, err := os.Stat(filepath.Join(repository, ".git")); err != nil {
		t.Fatal("source Git repository was changed", err)
	}
}

func TestInstallationResetRechecksStagedFileBeforeRemoval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	authority := filepath.Join(root, "authority")
	if err := InitProfile(authority, flow.Profile); err != nil {
		t.Fatal(err)
	}
	opts := InstallationResetOptions{UserDir: filepath.Join(root, "user"), ScanRoots: []string{authority}}
	view, err := ResetLocalInstallation(ctx, opts)
	if err != nil || view.Digest == "" {
		t.Fatalf("preview: %+v, %v", view, err)
	}
	index := 0
	for index < len(view.Objects) && view.Objects[index].Kind != "configuration" {
		index++
	}
	if index == len(view.Objects) {
		t.Fatal("missing generated configuration")
	}
	view.OperationID = newID("reset")
	journal := resetJournal{Plan: view, Next: index, Pending: true}
	if err := os.Mkdir(opts.UserDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := startResetJournal(filepath.Join(opts.UserDir, resetJournalName), journal); err != nil {
		t.Fatal(err)
	}
	for _, done := range view.Objects[:index] {
		if err := os.RemoveAll(done.Path); err != nil {
			t.Fatal(err)
		}
	}
	path := view.Objects[index].Path
	staged := filepath.Join(filepath.Dir(path), resetQuarantineName(journal, index))
	if err := os.Rename(path, staged); err != nil {
		t.Fatal(err)
	}
	configured, err := os.ReadFile(staged)
	if err != nil {
		t.Fatal(err)
	}
	authored := append(configured, '\n')
	if err := os.WriteFile(staged, authored, 0600); err != nil {
		t.Fatal(err)
	}
	opts.ScanRoots, opts.Resume = nil, view.OperationID
	_, err = ResetLocalInstallation(ctx, opts)
	checkResetFault(t, err, "reset_stale_confirmation")
	if data, err := os.ReadFile(path); err != nil || string(data) != string(authored) {
		t.Fatalf("the authored configuration was not restored: %q, %v", data, err)
	}
	review, err := ResetLocalInstallation(ctx, opts)
	checkResetFault(t, err, "reset_stale_confirmation")
	if review.Objects[index].Kind != "preserve_author_file" || review.Digest == "" {
		t.Fatalf("updated author file should be preserved: %+v", review)
	}
	opts.Confirm = review.Digest
	done, err := ResetLocalInstallation(ctx, opts)
	if err != nil || done.Status != "completed" {
		t.Fatalf("resume while preserving authored bytes: %+v, %v", done, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != string(authored) {
		t.Fatalf("the completed reset changed authored bytes: %q, %v", data, err)
	}
	if err := InitProfile(authority, flow.Profile); err != nil {
		t.Fatal("init must recreate the missing generated registry", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != string(authored) {
		t.Fatalf("fresh init changed authored bytes: %q, %v", data, err)
	}

}

func TestInstallationResetPreservesSettingsPairDuringResume(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"tracked", "edited", "staged-peer"} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			authority := gitRepository(t)
			if err := InitProfile(authority, flow.Profile); err != nil {
				t.Fatal(err)
			}
			opts := InstallationResetOptions{UserDir: t.TempDir(), ScanRoots: []string{authority}}
			view, err := ResetLocalInstallation(ctx, opts)
			if err != nil || view.Digest == "" {
				t.Fatalf("preview: %+v, %v", view, err)
			}
			index := 0
			for index < len(view.Objects) && view.Objects[index].Kind != "registry" {
				if err := os.RemoveAll(view.Objects[index].Path); err != nil {
					t.Fatal(err)
				}
				index++
			}
			if index == len(view.Objects) {
				t.Fatal("missing generated registry")
			}
			view.OperationID = newID("reset")
			journalDir := filepath.Join(opts.UserDir, resetJournalName)
			journal := resetJournal{Plan: view, Next: index, Pending: change == "staged-peer"}
			registry := filepath.Join(authority, "definitions.json")
			setting := registry
			if change == "staged-peer" {
				staged := filepath.Join(authority, resetQuarantineName(journal, index))
				if err := os.Rename(registry, staged); err != nil {
					t.Fatal(err)
				}
				setting = filepath.Join(authority, "prifly.json")
			}
			if err := startResetJournal(journalDir, journal); err != nil {
				t.Fatal(err)
			}
			if change == "tracked" {
				if _, err := resetGit(ctx, authority, "add", "--", "definitions.json"); err != nil {
					t.Fatal(err)
				}
			} else {
				data, err := os.ReadFile(setting)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(setting, append(data, '\n'), 0600); err != nil {
					t.Fatal(err)
				}
			}
			opts.ScanRoots, opts.Resume = nil, view.OperationID
			review, err := ResetLocalInstallation(ctx, opts)
			checkResetFault(t, err, "reset_stale_confirmation")
			if review.Objects[index].Kind != "preserve_author_file" || review.Objects[index+1].Kind != "preserve_author_file" {
				t.Fatalf("the settings pair is not protected: %+v", review.Objects[index:index+2])
			}
			opts.Confirm = review.Digest
			completed, err := ResetLocalInstallation(ctx, opts)
			if err != nil || completed.Status != "completed" {
				t.Fatalf("resume: %+v, %v", completed, err)
			}
			if _, err := os.Stat(registry); err != nil {
				t.Fatal("preserved registry was not restored to its original path", err)
			}
			if err := InitProfile(authority, flow.Profile); err != nil {
				t.Fatal("init with preserved settings failed", err)
			}
		})
	}
}

func TestInstallationResetRefusesUnapprovedStagedDirectoryEntry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	authority := t.TempDir()
	if err := InitProfile(authority, flow.Profile); err != nil {
		t.Fatal(err)
	}
	opts := InstallationResetOptions{UserDir: t.TempDir(), ScanRoots: []string{authority}}
	view, err := ResetLocalInstallation(ctx, opts)
	if err != nil || view.Digest == "" || view.Objects[0].Kind != "state" {
		t.Fatalf("preview: %+v, %v", view, err)
	}
	view.OperationID = newID("reset")
	journal := resetJournal{Plan: view, Pending: true}
	state := view.Objects[0].Path
	staged := filepath.Join(filepath.Dir(state), resetQuarantineName(journal, 0))
	if err := os.Rename(state, staged); err != nil {
		t.Fatal(err)
	}
	journal.DirectoryEntries = testApprovedDirectory(t, staged, view.Objects[0])
	if err := startResetJournal(filepath.Join(opts.UserDir, resetJournalName), journal); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(staged, "new-data.txt")
	if err := os.WriteFile(extra, []byte("unconfirmed"), 0600); err != nil {
		t.Fatal(err)
	}
	opts.ScanRoots, opts.Resume = nil, view.OperationID
	_, err = ResetLocalInstallation(ctx, opts)
	checkResetFault(t, err, "reset_scope_changed")
	if data, err := os.ReadFile(extra); err != nil || string(data) != "unconfirmed" {
		t.Fatalf("new data in the staged directory was removed: %q, %v", data, err)
	}
}

func TestInstallationResetProtectsNewlyTrackedData(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	authority := gitRepository(t)
	if err := InitProfile(authority, flow.Profile); err != nil {
		t.Fatal(err)
	}
	data := ".prifly/artifacts/authored"
	if err := os.WriteFile(filepath.Join(authority, data), []byte("preserve indexed content"), 0600); err != nil {
		t.Fatal(err)
	}
	opts := InstallationResetOptions{UserDir: t.TempDir(), ScanRoots: []string{authority}}
	view, err := ResetLocalInstallation(ctx, opts)
	if err != nil || view.Digest == "" || view.Objects[0].Kind != "state" {
		t.Fatalf("preview: %+v, %v", view, err)
	}
	view.OperationID = newID("reset")
	if err := os.RemoveAll(view.Objects[0].Path); err != nil {
		t.Fatal(err)
	}
	journal := resetJournal{Plan: view, Next: 1}
	if err := startResetJournal(filepath.Join(opts.UserDir, resetJournalName), journal); err != nil {
		t.Fatal(err)
	}
	if _, err := resetGit(ctx, authority, "add", "-f", "--", data); err != nil {
		t.Fatal(err)
	}
	opts.ScanRoots, opts.Resume = nil, view.OperationID
	_, err = ResetLocalInstallation(ctx, opts)
	checkResetFault(t, err, "reset_repository_protected")
	if got, err := os.ReadFile(filepath.Join(authority, data)); err != nil || string(got) != "preserve indexed content" {
		t.Fatalf("newly tracked path was removed: %q, %v", got, err)
	}
}

func TestInstallationResetResumesWithPartOfAStagedWorktree(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository, authority := gitRepository(t), t.TempDir()
	if err := InitProfile(authority, flow.Profile); err != nil {
		t.Fatal(err)
	}
	engine, err := Open(authority, false)
	if err != nil {
		t.Fatal(err)
	}
	_, claimErr := engine.ClaimWorktree(ctx, ClaimRequest{
		CommandID: "command:staged-git-reset", OwnerID: "session:staged-reset", Repository: repository,
	})
	if err := errors.Join(claimErr, engine.Close()); err != nil {
		t.Fatal(err)
	}
	opts := InstallationResetOptions{UserDir: t.TempDir(), ScanRoots: []string{authority}}
	view, err := ResetLocalInstallation(ctx, opts)
	if err != nil || len(view.Objects) == 0 || view.Objects[0].Kind != "worktree" {
		t.Fatalf("preview: %+v, %v", view, err)
	}
	obj := view.Objects[0]
	view.OperationID = newID("reset")
	journal := resetJournal{Plan: view, Pending: true, DirectoryEntries: map[string]string{}}
	staged := filepath.Join(filepath.Dir(obj.Path), resetQuarantineName(journal, 0))
	if err := os.Rename(obj.Path, staged); err != nil {
		t.Fatal(err)
	}
	proof, _, err := reviewResetTree(staged, obj.File.Device, nil, map[resetInode]resetDiskUsage{}, true, journal.DirectoryEntries)
	if err != nil || proof != obj.Proof {
		t.Fatalf("cannot stage approved worktree: %s, %v", proof, err)
	}
	if err := startResetJournal(filepath.Join(opts.UserDir, resetJournalName), journal); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(staged, ".git")); err != nil {
		t.Fatal(err)
	}
	refs, err := resetGit(ctx, repository, "show-ref")
	if err != nil {
		t.Fatal(err)
	}
	opts.ScanRoots, opts.Resume = nil, view.OperationID
	completed, err := ResetLocalInstallation(ctx, opts)
	if err != nil || completed.Status != "completed" {
		t.Fatalf("resume partial staged worktree: %+v, %v", completed, err)
	}
	if _, err := os.Lstat(staged); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("staged worktree was not removed: %v", err)
	}
	if got, err := resetGit(ctx, repository, "show-ref"); err != nil || got != refs {
		t.Fatalf("source refs changed: %q, %v", got, err)
	}
}

func testApprovedDirectory(t *testing.T, path string, obj resetObject) map[string]string {
	t.Helper()
	entries := map[string]string{}
	proof, _, err := reviewResetTree(path, obj.File.Device, nil, map[resetInode]resetDiskUsage{}, false, entries)
	if err != nil || proof != obj.Proof {
		t.Fatalf("staged directory differs from the reviewed bytes: %s, %v", proof, err)
	}
	return entries
}

func checkResetFault(t *testing.T, err error, code string) {
	t.Helper()
	var got *Fault
	if !errors.As(err, &got) || got.Code != code {
		t.Fatalf("want %s, got %v", code, err)
	}
}
