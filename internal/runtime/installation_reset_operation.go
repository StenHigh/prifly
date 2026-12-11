package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const resetJournalFile = "operation.json"
const resetJournalLimit = 64 << 20

type resetJournal struct {
	Plan             InstallationResetView `json:"plan"`
	Next             int                   `json:"next"`
	Pending          bool                  `json:"pending"`
	DirectoryEntries map[string]string     `json:"directory_entries,omitempty"`
}

// LockLocalInstallation coordinates changes to the user catalog with reset.
// Lock the directory itself, so reading a preview never creates a lock file.
func LockLocalInstallation(path string, exclusive bool) (*os.File, error) {
	if err := os.MkdirAll(path, 0700); err != nil {
		return nil, err
	}
	dir, err := os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	if err = checkResetDirectoryLock(path, dir); err == nil {
		mode := syscall.LOCK_SH
		if exclusive {
			mode = syscall.LOCK_EX
		}
		err = flockWithGrace(dir, mode)
	}
	if err != nil {
		_ = dir.Close()
		return nil, wrapFault("reset_installation_busy", "the local installation is in use", err)
	}
	return dir, nil
}

func checkResetDirectoryLock(path string, dir *os.File) error {
	actual, err := resetPathID(path)
	if err != nil {
		return err
	}
	stat, err := dir.Stat()
	if err != nil {
		return err
	}
	locked, _, err := resetStatID(stat)
	if err != nil || locked != actual {
		return fault("reset_identity_changed", "installation directory changed while opening the lock")
	}
	return nil
}

func ResetLocalInstallation(ctx context.Context, opts InstallationResetOptions) (InstallationResetView, error) {
	journalDir := filepath.Join(opts.UserDir, resetJournalName)
	if opts.Resume == "" && opts.Confirm == "" {
		if journal, err := readResetJournal(journalDir); err == nil {
			return journal.view("incomplete"), nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return InstallationResetView{}, err
		}
		return resetPreview(ctx, opts, nil)
	}
	if opts.Resume == "" {
		// Reject a bad or stale confirmation before creating any directory or
		// taking Git locks. Repeat the same check with every lock held.
		preview, err := resetPreview(ctx, opts, nil)
		if err != nil {
			return preview, err
		}
		if err := checkResetConfirmation(preview, opts.Confirm); err != nil {
			return preview, err
		}
		if len(preview.Objects) == 0 {
			preview.Status = "completed"
			return preview, nil
		}
	}
	lock, err := LockLocalInstallation(opts.UserDir, true)
	if err != nil {
		return InstallationResetView{}, err
	}
	defer lock.Close()
	locks := &resetLocks{}
	defer locks.close()
	if opts.Resume != "" {
		return resumeInstallationReset(ctx, opts, journalDir, locks)
	}
	if _, err = os.Lstat(journalDir); err == nil {
		return InstallationResetView{}, fault("reset_incomplete", "a reset is already recorded; use --resume with its operation id")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return InstallationResetView{}, err
	}
	view, err := resetPreview(ctx, opts, locks)
	if err != nil {
		return view, err
	}
	if err := checkResetConfirmation(view, opts.Confirm); err != nil {
		return view, err
	}
	view.OperationID = newID("reset")
	journal := resetJournal{Plan: view}
	if err := startResetJournal(journalDir, journal); err != nil {
		return view, err
	}
	return applyInstallationReset(ctx, journalDir, journal, locks)
}

func checkResetConfirmation(plan InstallationResetView, digest string) error {
	if len(plan.Blockers) != 0 {
		return fault("reset_blocked", "the preview contains blocked paths or Authorities")
	}
	if plan.Digest == "" || plan.Digest != digest {
		return fault("reset_stale_confirmation", "confirm the exact digest in a fresh preview")
	}
	return nil
}

func (j resetJournal) view(status string) InstallationResetView {
	view := j.Plan
	view.Status, view.Completed = status, j.Next
	return view
}

func readResetJournal(dir string) (resetJournal, error) {
	var journal resetJournal
	id, err := resetPathID(dir)
	if err != nil {
		return journal, err
	}
	if id.Mode != os.ModeDir {
		return journal, fault("reset_journal_invalid", "reset journal directory was replaced")
	}
	path := filepath.Join(dir, resetJournalFile)
	info, err := os.Lstat(path)
	if err != nil {
		return journal, wrapFault("reset_journal_invalid", "reset journal has no operation record", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return journal, fault("reset_journal_invalid", "reset journal is not a private regular file")
	}
	raw, err := readLocal(dir, resetJournalFile, resetJournalLimit)
	if err != nil {
		return journal, err
	}
	if decode(raw, &journal) != nil || journal.Plan.SchemaVersion != resetVersion ||
		journal.Plan.OwnerUID != os.Geteuid() || !validResetID(journal.Plan.OperationID) ||
		journal.Next < 0 || journal.Next > len(journal.Plan.Objects) ||
		journal.Pending && journal.Next == len(journal.Plan.Objects) ||
		len(journal.DirectoryEntries) != 0 && (!journal.Pending || journal.Plan.Objects[journal.Next].File.Mode != os.ModeDir) {
		return journal, fault("reset_journal_invalid", "reset journal identity or progress is invalid")
	}
	return journal, nil
}

func validResetID(id string) bool {
	suffix, ok := strings.CutPrefix(id, "reset:")
	return ok && len(suffix) == 32 && resetHex(suffix)
}

func startResetJournal(dir string, journal resetJournal) error {
	parent := filepath.Dir(dir)
	stage, err := os.MkdirTemp(parent, ".pending-prifly-reset-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := saveResetJournal(stage, journal); err != nil {
		return err
	}
	if err := os.Rename(stage, dir); err != nil {
		return err
	}
	return syncResetDir(parent)
}

func saveResetJournal(dir string, journal resetJournal) error {
	body, err := canonical(journal)
	if err != nil {
		return err
	}
	if len(body) > resetJournalLimit {
		return fault("reset_journal_limit", "the confirmed reset plan exceeds the journal size limit")
	}
	id, err := resetPathID(dir)
	if err != nil || id.Mode != os.ModeDir {
		return fault("reset_journal_invalid", "cannot verify the reset journal directory")
	}
	tmp, err := os.CreateTemp(dir, ".operation-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(body)
	if err := errors.Join(writeErr, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, resetJournalFile)); err != nil {
		return err
	}
	return errors.Join(syncResetDir(dir), syncResetDir(filepath.Dir(dir)))
}

func syncResetDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func resumeInstallationReset(ctx context.Context, opts InstallationResetOptions, dir string, locks *resetLocks) (InstallationResetView, error) {
	journal, err := readResetJournal(dir)
	if err != nil {
		return InstallationResetView{}, err
	}
	if !validResetID(opts.Resume) || opts.Resume != journal.Plan.OperationID {
		return InstallationResetView{}, fault("reset_operation_not_found", "no pending reset with that operation id")
	}
	if err := lockResetRemainder(ctx, journal, locks); err != nil {
		return journal.view("incomplete"), err
	}
	view, changed, err := reviewResetRemainder(ctx, journal, locks)
	if err != nil {
		return view, err
	}
	if changed || opts.Confirm != "" {
		if err := checkResetConfirmation(view, opts.Confirm); err != nil {
			return view, err
		}
		journal.Plan.Objects = view.Objects
		journal.Plan.Digest = view.Digest
	}
	return applyInstallationReset(ctx, dir, journal, locks)
}

func lockResetRemainder(ctx context.Context, journal resetJournal, locks *resetLocks) error {
	hasState := map[string]string{}
	claims := map[string]*resetWorktree{}
	for _, obj := range journal.Plan.Objects {
		if obj.Git != nil {
			claims[obj.Git.Claim.ID] = obj.Git
		}
	}
	for _, obj := range journal.Plan.Objects[journal.Next:] {
		if obj.Kind == "state" {
			hasState[obj.Authority] = obj.Path
		}
	}
	for _, authority := range journal.Plan.Authorities {
		if state := hasState[authority.ID]; state != "" {
			if _, err := os.Lstat(state); err == nil {
				plan, err := readResetAuthority(ctx, authority.Path, locks)
				if err != nil {
					return err
				}
				if plan.authority != authority {
					return fault("reset_identity_changed", "Authority identity changed since confirmation")
				}
				if err := checkResetClaimsScope(plan, claims); err != nil {
					return err
				}
				continue
			} else if !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		lock, err := lockResetAuthority(authority)
		if errors.Is(err, fs.ErrNotExist) && resetInstallationAlreadyRemoved(journal, authority.ID) {
			continue
		}
		if err != nil {
			return wrapFault("reset_authority_unavailable", "cannot lock the previously approved Authority", err)
		}
		locks.authorities = append(locks.authorities, lock)
	}

	repositories := map[string]RepositoryIdentity{}
	for _, obj := range journal.Plan.Objects[journal.Next:] {
		if obj.Git != nil {
			identity, err := resetPathID(obj.Git.Repository.CommonDir)
			if err != nil || identity != obj.Git.GitDir {
				return fault("reset_repository_changed", "Git common directory changed since confirmation")
			}
			repositories[obj.Git.Repository.CommonDir] = obj.Git.Repository
		}
	}
	return locks.lockGit(ctx, repositories)
}

func checkResetClaimsScope(plan resetAuthorityPlan, approved map[string]*resetWorktree) error {
	engine := &Engine{Root: plan.authority.Path, Installation: Installation{ID: plan.authority.ID}}
	for _, claim := range plan.claims {
		expected := approved[claim.ID]
		// Release clears the Git ownership entry before marking a claim
		// released. Its history can disappear without widening the reset.
		if expected == nil && claim.Status == "released" {
			continue
		}
		actual, err := engine.sharedClaim(claim)
		if err != nil || expected == nil || expected.Claim != actual || expected.Repository != claim.Repository {
			return fault("reset_scope_changed", "release the claim outside the confirmed scope before resuming: "+claim.ID)
		}
	}
	return nil
}

func resetInstallationAlreadyRemoved(journal resetJournal, id string) bool {
	return slices.ContainsFunc(journal.Plan.Objects[:journal.Next], func(obj resetObject) bool {
		return obj.Authority == id && obj.Kind == "installation"
	}) || journal.Pending && journal.Plan.Objects[journal.Next].Authority == id && journal.Plan.Objects[journal.Next].Kind == "installation"
}

func reviewResetRemainder(ctx context.Context, journal resetJournal, locks *resetLocks) (InstallationResetView, bool, error) {
	view := journal.view("remainder")
	view.Objects = slices.Clone(view.Objects)
	exempt := resetOwnedWorktrees(journal)
	changed := false
	keepConfiguration := map[string]bool{}
	for index := journal.Next; index < len(view.Objects); index++ {
		obj := view.Objects[index]
		if err := ctx.Err(); err != nil {
			return view, false, err
		}
		finished, err := resetObjectAlreadyAbsent(ctx, journal, index)
		if err != nil {
			return view, false, err
		}
		if finished {
			staged := filepath.Join(filepath.Dir(obj.Path), resetQuarantineName(journal, index))
			if err := checkResetTrackedData(ctx, obj, staged); err != nil {
				return view, false, err
			}
			continue
		}
		actual, err := reviewResetObject(ctx, obj, locks, exempt)
		if err != nil {
			return view, false, err
		}
		if actual.File != obj.File || actual.Kind != obj.Kind {
			return view, false, fault("reset_identity_changed", "the original object was replaced or removed: "+obj.Path)
		}
		different := actual.Proof != obj.Proof || !sameResetGitState(actual.Git, obj.Git)
		if generatedResetSetting(obj) {
			tracked, err := resetSettingsTracked(ctx, filepath.Dir(obj.Path))
			if err != nil {
				return view, false, err
			}
			if different || tracked {
				keepConfiguration[obj.Authority] = true
			}
		}
		if different {
			view.Objects[index] = actual
			changed = true
		}
	}
	for index := journal.Next; index < len(view.Objects); index++ {
		obj := &view.Objects[index]
		if keepConfiguration[obj.Authority] && generatedResetSetting(*obj) {
			obj.Kind = "preserve_author_file"
			changed = true
		}
	}
	digest, err := resetDigest(view)
	view.Digest = digest
	return view, changed, err
}

func generatedResetSetting(obj resetObject) bool {
	return obj.Kind == "configuration" || obj.Kind == "registry"
}

func resetSettingsTracked(ctx context.Context, project string) (bool, error) {
	for _, name := range []string{"prifly.json", "definitions.json"} {
		tracked, err := resetPathTracked(ctx, filepath.Join(project, name))
		if err != nil || tracked {
			return tracked, err
		}
	}
	return false, nil
}

func resetPathTracked(ctx context.Context, path string) (bool, error) {
	toplevel, err := resetContainingRepository(ctx, filepath.Dir(path))
	if err != nil || toplevel == "" {
		return false, err
	}
	relative, err := filepath.Rel(toplevel, path)
	if err != nil {
		return false, err
	}
	return resetGitTracks(ctx, toplevel, filepath.ToSlash(relative))
}

func checkResetTrackedData(ctx context.Context, obj resetObject, staged string) error {
	if obj.Authority == "" || obj.Git != nil || generatedResetSetting(obj) || obj.Kind == "preserve_author_file" {
		return nil
	}
	paths := []string{obj.Path}
	if staged != "" {
		paths = append(paths, staged)
	}
	for _, path := range paths {
		tracked, err := resetPathTracked(ctx, path)
		if err != nil {
			return err
		}
		if tracked {
			return fault("reset_repository_protected", "the path now contains Git-tracked data: "+path)
		}
	}
	return nil
}

func checkResetSettingsBeforeRemoval(ctx context.Context, journal *resetJournal, obj resetObject) error {
	tracked, err := resetSettingsTracked(ctx, filepath.Dir(obj.Path))
	if err != nil {
		return err
	}
	if tracked {
		return fault("reset_stale_confirmation", "settings are now tracked by Git")
	}
	for _, companion := range journal.Plan.Objects[journal.Next+1:] {
		if companion.Authority != obj.Authority || !generatedResetSetting(companion) {
			continue
		}
		actual, err := reviewResetObject(ctx, companion, nil, nil)
		if err != nil {
			return err
		}
		if actual.File != companion.File || actual.Proof != companion.Proof {
			return fault("reset_stale_confirmation", "the other settings file changed after confirmation")
		}
	}
	return nil
}

func sameResetGitState(a, b *resetWorktree) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Claim == b.Claim && a.Repository == b.Repository && a.GitDir == b.GitDir &&
		a.Head == b.Head && a.Branch == b.Branch && a.IndexProof == b.IndexProof &&
		slices.Equal(a.LocalFiles, b.LocalFiles) && slices.Equal(a.LocalCommits, b.LocalCommits)
}

func reviewResetObject(ctx context.Context, obj resetObject, locks *resetLocks, exempt map[string]bool) (resetObject, error) {
	totals := map[resetInode]resetDiskUsage{}
	if obj.Git != nil {
		if err := verifyResetRepository(ctx, obj.Git); err != nil {
			return resetObject{}, err
		}
		if obj.Kind == "worktree" {
			value := *obj.Git
			value.LocalFiles, value.LocalCommits = []string{}, []string{}
			obj.Git = &value
			return inspectResetWorktree(ctx, obj, locks, totals)
		}
		_, err := resetLedgerEntry(obj.Git, locks, false)
		if err == nil && obj.Kind == "absent_worktree_ownership" {
			absent, absenceErr := resetWorktreeAbsent(ctx, obj)
			if absenceErr != nil || !absent {
				err = fault("reset_identity_changed", "a worktree reappeared at "+obj.Path)
			}
		}
		return obj, err
	}
	if err := checkResetTrackedData(ctx, obj, ""); err != nil {
		return resetObject{}, err
	}
	actual, err := inspectResetPath(resetPath{path: obj.Path, kind: obj.Kind}, exempt, totals)
	actual.Authority = obj.Authority
	return actual, err
}

func resetOwnedWorktrees(journal resetJournal) map[string]bool {
	exempt := map[string]bool{}
	for _, obj := range journal.Plan.Objects {
		if obj.Kind == "worktree" {
			exempt[obj.Path] = true
		}
	}
	if journal.Pending {
		obj := journal.Plan.Objects[journal.Next]
		if obj.Kind == "worktree" {
			exempt[filepath.Join(filepath.Dir(obj.Path), resetQuarantineName(journal, journal.Next))] = true
		}
	}
	return exempt
}

func applyInstallationReset(ctx context.Context, dir string, journal resetJournal, locks *resetLocks) (InstallationResetView, error) {
	exempt := resetOwnedWorktrees(journal)
	for journal.Next < len(journal.Plan.Objects) {
		if err := ctx.Err(); err != nil {
			return journal.view("incomplete"), err
		}
		index := journal.Next
		obj := journal.Plan.Objects[index]
		started, err := resetObjectAlreadyAbsent(ctx, journal, index)
		if err != nil {
			return journal.view("incomplete"), err
		}
		if !started {
			actual, err := reviewResetObject(ctx, obj, locks, exempt)
			if err != nil {
				return journal.view("incomplete"), err
			}
			if actual.File != obj.File || actual.Kind != obj.Kind || actual.Proof != obj.Proof ||
				!sameResetGitState(actual.Git, obj.Git) {
				return journal.view("incomplete"), fault("reset_stale_confirmation", "object changed before removal: "+obj.Path)
			}
		}
		journal.Pending = true
		if err := saveResetJournal(dir, journal); err != nil {
			return journal.view("incomplete"), err
		}
		if err := removeResetObject(ctx, dir, &journal, obj, locks, started); err != nil {
			var refusal *Fault
			if errors.As(err, &refusal) && (refusal.Code == "reset_stale_confirmation" || refusal.Code == "reset_scope_changed" || refusal.Code == "reset_repository_protected") {
				return journal.view("incomplete"), err
			}
			return journal.view("incomplete"), wrapFault("reset_incomplete", "could not finish the approved object "+obj.Path, err)
		}
		journal.Next++
		journal.Pending, journal.DirectoryEntries = false, nil
		if err := saveResetJournal(dir, journal); err != nil {
			return journal.view("incomplete"), err
		}
	}
	if err := finishResetJournal(dir); err != nil {
		return journal.view("incomplete"), err
	}
	return journal.view("completed"), nil
}

func finishResetJournal(dir string) error {
	// Atomically retire the live operation only after its last readback.
	parent := filepath.Dir(dir)
	retired, err := os.MkdirTemp(parent, ".finished-prifly-reset-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(retired)
	if err := os.Rename(dir, filepath.Join(retired, "operation")); err != nil {
		return err
	}
	return errors.Join(syncResetDir(parent), os.RemoveAll(retired), syncResetDir(parent))
}

func resetQuarantineName(journal resetJournal, index int) string {
	return fmt.Sprintf(".prifly-reset-%s-%d", strings.TrimPrefix(journal.Plan.OperationID, "reset:"), index)
}

// An intent followed by a missing target is reconciled from the filesystem
// and, for worktrees, the Git registry. Never use prunes that affect other
// registrations or repeat an effect against a replacement path.
func resetObjectAlreadyAbsent(ctx context.Context, journal resetJournal, index int) (bool, error) {
	if journal.Pending && index == journal.Next {
		return resetEffectStarted(ctx, journal, index)
	}
	obj := journal.Plan.Objects[index]
	if obj.Kind == "registration" {
		// A running monitor may remove a registration once this same reset
		// removes the installation marker. Its absence is already the goal.
		_, err := os.Lstat(obj.Path)
		if errors.Is(err, fs.ErrNotExist) {
			return true, nil
		}
		return false, err
	}
	return false, nil
}

func resetEffectStarted(ctx context.Context, journal resetJournal, index int) (bool, error) {
	obj := journal.Plan.Objects[index]
	if obj.Kind == "worktree" {
		registration, missing, err := resetMissingWorktree(ctx, obj)
		if err != nil || !missing || registration == nil {
			return missing, err
		}
		return true, checkResetResidualRegistration(obj, registration)
	}
	if obj.Git != nil {
		return false, nil
	}
	path := filepath.Join(filepath.Dir(obj.Path), resetQuarantineName(journal, index))
	id, err := resetPathID(path)
	if err == nil {
		if id != obj.File {
			return false, fault("reset_identity_changed", "staged removal path was replaced")
		}
		if _, err := os.Lstat(obj.Path); !errors.Is(err, fs.ErrNotExist) {
			return false, fault("reset_identity_changed", "a new object appeared at the original path")
		}
		return true, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	_, err = os.Lstat(obj.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	return false, err
}

func resetMissingWorktree(ctx context.Context, obj resetObject) (*gitWorktree, bool, error) {
	registration, err := resetWorktreeRegistration(ctx, obj.Git)
	if err != nil {
		return nil, false, err
	}
	_, err = os.Lstat(obj.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return registration, true, nil
	}
	return registration, false, err
}

func resetWorktreeAbsent(ctx context.Context, obj resetObject) (bool, error) {
	registration, missing, err := resetMissingWorktree(ctx, obj)
	return missing && registration == nil, err
}

func checkResetResidualRegistration(obj resetObject, registration *gitWorktree) error {
	if registration.locked || !registration.prunable ||
		registration.head != obj.Git.Head || registration.branch != obj.Git.Branch {
		return fault("reset_identity_changed", "the residual Git registration differs from the approved worktree")
	}
	return nil
}

func removeResetObject(ctx context.Context, journalDir string, journal *resetJournal, obj resetObject, locks *resetLocks, started bool) error {
	if obj.Git == nil {
		return removeResetPath(ctx, journalDir, journal, obj, started)
	}
	ledger, err := resetLedgerEntry(obj.Git, locks, obj.Kind == "worktree" && !started)
	if err != nil {
		return err
	}
	if obj.Kind == "worktree" {
		if err := removeResetWorktree(ctx, journalDir, journal, obj, locks, ledger, started); err != nil {
			return err
		}
	}

	return ledger.forget(obj.Git.Claim)
}

func removeResetWorktree(ctx context.Context, journalDir string, journal *resetJournal, obj resetObject, locks *resetLocks, ledger *sharedOwnership, started bool) error {
	w := obj.Git
	engine := &Engine{}
	registry, err := engine.gitWorktreeRegistryLock(ctx, w.Repository.Toplevel)
	if err != nil {
		return err
	}
	defer registry.Close()
	if started {
		if err := verifyResetRepository(ctx, w); err != nil {
			return err
		}
		registration, missing, err := resetMissingWorktree(ctx, obj)
		if err != nil || !missing {
			return fault("reset_identity_changed", "the interrupted Git worktree changed during reconciliation")
		}
		if registration != nil {
			if err := checkResetResidualRegistration(obj, registration); err != nil {
				return err
			}
		}
		staged := filepath.Join(filepath.Dir(obj.Path), resetQuarantineName(*journal, journal.Next))
		if _, err := os.Lstat(staged); registration != nil || !errors.Is(err, fs.ErrNotExist) {
			if err := ledger.prove(w.Claim); err != nil {
				return err
			}
		}
	} else {
		actual, err := reviewResetObject(ctx, obj, locks, nil)
		if err != nil {
			return err
		}
		if actual.File != obj.File || actual.Proof != obj.Proof || !sameResetGitState(actual.Git, obj.Git) {
			return fault("reset_stale_confirmation", "worktree changed before Git removal")
		}
	}
	// Keep Git registry cleanup separate from data removal. A retry can
	// prove and remove the staged remainder even after .git disappeared.
	if err := removeResetPath(ctx, journalDir, journal, obj, started); err != nil {
		return err
	}
	registration, missing, err := resetMissingWorktree(ctx, obj)
	if err != nil || !missing {
		return fault("reset_effect_unverified", "the original worktree path still exists")
	}
	if registration == nil {
		return nil
	}
	if err := checkResetResidualRegistration(obj, registration); err != nil {
		return err
	}
	if _, err := resetGit(ctx, w.Repository.Toplevel, "worktree", "remove", "--force", "--", obj.Path); err != nil {
		return err
	}
	removed, err := resetWorktreeAbsent(ctx, obj)
	if err != nil || !removed {
		return fault("reset_effect_unverified", "Git still has the worktree or its directory")
	}
	return nil
}

func removeResetPath(ctx context.Context, journalDir string, journal *resetJournal, obj resetObject, started bool) error {
	if obj.Kind == "preserve_author_file" && !started {
		return nil
	}
	dir, name := filepath.Split(obj.Path)
	dir = filepath.Clean(dir)
	if started {
		staged := filepath.Join(dir, resetQuarantineName(*journal, journal.Next))
		if _, err := os.Lstat(staged); errors.Is(err, fs.ErrNotExist) {
			return nil // Readback already proved that the approved target is gone.
		}
	}
	parent, err := resetPathID(dir)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	st, err := root.Stat(".")
	if err != nil {
		return err
	}
	id, _, err := resetStatID(st)
	if err != nil || id != parent {
		return fault("reset_identity_changed", "parent directory changed before removal")
	}
	staged := resetQuarantineName(*journal, journal.Next)
	if obj.Kind == "preserve_author_file" {
		return restoreResetPath(root, obj, name, staged)
	}
	if !started {
		if _, err := root.Lstat(staged); !errors.Is(err, fs.ErrNotExist) {
			return fault("reset_identity_changed", "the staged removal path already exists")
		}
		info, err := root.Lstat(name)
		if err != nil {
			return err
		}
		actual, _, err := resetStatID(info)
		if err != nil || actual != obj.File {
			return fault("reset_identity_changed", "the reviewed filesystem object was replaced")
		}
		if err := root.Rename(name, staged); err != nil {
			return err
		}
		if err := syncResetDir(dir); err != nil {
			return err
		}
	}
	if _, err := root.Lstat(staged); err == nil {
		if err := removeStagedResetPath(ctx, root, journalDir, journal, obj, name, staged); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, path := range []string{name, staged} {
		if _, err := root.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			return fault("reset_effect_unverified", "an object remains at the removal or staging path")
		}
	}
	return syncResetDir(dir)
}

// Renaming authorizes no additional files. A resumed removal uses the
// original directory entries and removes paths individually, never recursively.
func removeStagedResetPath(ctx context.Context, root *os.Root, journalDir string, journal *resetJournal, obj resetObject, name, staged string) error {
	var entries map[string]string
	if obj.File.Mode == os.ModeDir {
		entries = map[string]string{}
	}
	proof, err := stagedResetProof(root, staged, obj, entries)
	if len(journal.DirectoryEntries) == 0 && (err != nil || proof != obj.Proof) {
		return errors.Join(err, restoreStagedResetPath(root, obj, name, staged))
	}
	if err != nil {
		return err
	}
	if err := checkResetTrackedData(ctx, obj, filepath.Join(root.Name(), staged)); err != nil {
		if len(journal.DirectoryEntries) == 0 {
			return errors.Join(err, restoreResetPath(root, obj, name, staged))
		}
		return err
	}
	if obj.File.Mode != os.ModeDir {
		if generatedResetSetting(obj) {
			if err := checkResetSettingsBeforeRemoval(ctx, journal, obj); err != nil {
				return errors.Join(err, restoreStagedResetPath(root, obj, name, staged))
			}
			// A Git index check can outlast a write through an open file handle.
			proof, err = stagedResetProof(root, staged, obj, nil)
			if err != nil || proof != obj.Proof {
				return errors.Join(err, restoreStagedResetPath(root, obj, name, staged))
			}
		}
		return root.Remove(staged)
	}
	if len(journal.DirectoryEntries) == 0 {
		journal.DirectoryEntries = entries
		if err := saveResetJournal(journalDir, *journal); err != nil {
			return err
		}
	}
	return removeApprovedResetEntries(ctx, root, staged, obj, journal.DirectoryEntries)
}

func stagedResetProof(root *os.Root, name string, obj resetObject, entries map[string]string) (string, error) {
	if err := checkStagedResetIdentity(root, name, obj); err != nil {
		return "", err
	}
	proof, _, err := reviewResetTree(filepath.Join(root.Name(), name), obj.File.Device, nil, map[resetInode]resetDiskUsage{}, obj.Kind == "worktree", entries)
	return proof, err
}

func removeApprovedResetEntries(ctx context.Context, root *os.Root, staged string, obj resetObject, approved map[string]string) error {
	remaining := map[string]string{}
	if _, err := stagedResetProof(root, staged, obj, remaining); err != nil {
		return err
	}
	paths := make([]string, 0, len(remaining))
	for path, proof := range remaining {
		if approved[path] != proof {
			return fault("reset_scope_changed", "the staged directory contains an unconfirmed entry: "+filepath.Join(obj.Path, path))
		}
		if path != "." {
			paths = append(paths, path)
		}
	}
	scope, err := root.OpenRoot(staged)
	if err != nil {
		return err
	}
	defer scope.Close()
	if err := checkStagedResetIdentity(scope, ".", obj); err != nil {
		return err
	}
	// Lexicographic descending order removes descendants before their
	// parents. Remove refuses a non-empty directory if an entry appeared.
	slices.SortFunc(paths, func(first, second string) int { return strings.Compare(second, first) })
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := scope.Lstat(path)
		if err != nil {
			return err
		}
		id, _, err := resetStatID(info)
		if err != nil {
			return err
		}
		hash := sha256.New()
		if err := writeResetEntry(hash, filepath.Join(scope.Name(), path), path, info, id, obj.Kind == "worktree"); err != nil {
			return err
		}
		if "sha256:"+hex.EncodeToString(hash.Sum(nil)) != approved[path] {
			return fault("reset_scope_changed", "entry changed before removal: "+filepath.Join(obj.Path, path))
		}
		if err := scope.Remove(path); err != nil {
			return err
		}
	}
	if err := checkStagedResetIdentity(root, staged, obj); err != nil {
		return err
	}
	return root.Remove(staged)
}

func checkStagedResetIdentity(root *os.Root, name string, obj resetObject) error {
	st, err := root.Lstat(name)
	if err != nil {
		return err
	}
	id, _, err := resetStatID(st)
	if err != nil || id != obj.File {
		return fault("reset_identity_changed", "staged object no longer has the reviewed filesystem identity")
	}
	return nil
}

func restoreStagedResetPath(root *os.Root, obj resetObject, name, staged string) error {
	if err := restoreResetPath(root, obj, name, staged); err != nil {
		return err
	}
	return fault("reset_stale_confirmation", "the staged bytes changed after confirmation and were restored: "+obj.Path)
}

func restoreResetPath(root *os.Root, obj resetObject, name, staged string) error {
	if _, err := root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
		return fault("reset_identity_changed", "cannot restore the updated object over a replacement: "+obj.Path)
	}
	if err := checkStagedResetIdentity(root, staged, obj); err != nil {
		return err
	}
	if err := root.Rename(staged, name); err != nil {
		return err
	}
	return syncResetDir(root.Name())
}
