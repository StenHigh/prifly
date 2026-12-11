package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

type resetWorktree struct {
	Claim        sharedClaim        `json:"claim"`
	Repository   RepositoryIdentity `json:"repository"`
	GitDir       resetFileID        `json:"git_common_dir_identity"`
	Branch       string             `json:"branch,omitempty"`
	Head         string             `json:"head,omitempty"`
	LocalFiles   []string           `json:"local_files"`
	LocalCommits []string           `json:"local_commits"`
	GitStatus    string             `json:"status"`
	IndexProof   string             `json:"index_proof,omitempty"`
}

func inspectResetClaim(ctx context.Context, authority resetAuthority, claim WorktreeClaim, locks *resetLocks, totals map[resetInode]resetDiskUsage) (resetObject, error) {
	engine := &Engine{Root: authority.Path, Installation: Installation{ID: authority.ID}}
	proof, err := engine.sharedClaim(claim)
	if err != nil {
		return resetObject{}, err
	}
	worktree, err := resetGitOwnership(ctx, engine, claim.Repository, proof)
	if err != nil {
		return resetObject{}, err
	}
	obj := resetObject{Path: proof.Path, Authority: authority.ID, Git: worktree}
	if proof.Mode == "checkout" {
		if _, err := resetLedgerEntry(worktree, locks, false); err != nil {
			return resetObject{}, err
		}
		obj.Kind, worktree.GitStatus = "checkout_ownership", "preserved"
		return obj, nil
	}
	if filepath.Dir(proof.Path) != filepath.Join(authority.Path, ClaimRoot) ||
		claim.Status != "active" && claim.Status != "released" {
		return resetObject{}, fault("reset_claim_unproven", "claim has an unexpected worktree path or unsettled ownership")
	}
	return inspectResetWorktree(ctx, obj, locks, totals)
}

func resetGitOwnership(ctx context.Context, engine *Engine, repo RepositoryIdentity, claim sharedClaim) (*resetWorktree, error) {
	actual, err := engine.repositoryIdentity(ctx, repo.Toplevel)
	if err != nil || actual != repo {
		return nil, fault("reset_repository_changed", "cannot verify original Git repository: "+repo.Toplevel)
	}
	common, err := resetPathID(repo.CommonDir)
	if err != nil || common.Mode != os.ModeDir {
		return nil, fault("reset_repository_changed", "cannot verify original Git common directory")
	}
	return &resetWorktree{Repository: repo, Claim: claim, GitDir: common, LocalFiles: []string{}, LocalCommits: []string{}}, nil
}

func verifyResetRepository(ctx context.Context, w *resetWorktree) error {
	repo := w.Repository
	canonical, err := resetGit(ctx, repo.Toplevel, "rev-parse", "--show-toplevel")
	if err != nil || strings.TrimSuffix(canonical, "\n") != repo.Toplevel {
		return fault("reset_repository_changed", "cannot verify original Git repository: "+repo.Toplevel)
	}
	common, err := resetGit(ctx, repo.Toplevel, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || strings.TrimSuffix(common, "\n") != repo.CommonDir {
		return fault("reset_repository_changed", "the original Git common directory changed")
	}
	id, err := resetPathID(repo.CommonDir)
	if err != nil || id != w.GitDir {
		return fault("reset_repository_changed", "the original Git common directory was replaced")
	}
	return nil
}

func resetLedgerEntry(w *resetWorktree, locks *resetLocks, require bool) (*sharedOwnership, error) {
	var ledger *sharedOwnership
	var err error
	if locks == nil {
		ledger, err = readSharedOwnership(w.Repository.CommonDir)
	} else {
		ledger = locks.repositories[w.Repository.CommonDir]
	}
	if err != nil || ledger == nil {
		return nil, fault("reset_ownership_unavailable", "cannot read shared Git claim ownership")
	}
	if require {
		if err := ledger.prove(w.Claim); err != nil {
			return nil, err
		}
	} else if existing, ok := ledger.claims[w.Claim.ID]; ok && existing != w.Claim {
		return nil, fault("reset_claim_unproven", "shared Git ownership names a different path or identity")
	}
	return ledger, nil
}

func inspectResetWorktree(ctx context.Context, obj resetObject, locks *resetLocks, totals map[resetInode]resetDiskUsage) (resetObject, error) {
	w := obj.Git
	registration, err := resetWorktreeRegistration(ctx, w)
	if err != nil {
		return obj, err
	}
	info, statErr := os.Lstat(obj.Path)
	if errors.Is(statErr, fs.ErrNotExist) && registration == nil {
		_, err := resetLedgerEntry(w, locks, false)
		obj.Kind, w.GitStatus = "absent_worktree_ownership", "absent"
		return obj, err
	}
	if statErr != nil || !info.IsDir() || registration == nil || registration.locked || registration.prunable ||
		!commitPattern.MatchString(registration.head) {
		return obj, fault("reset_claim_unproven", "Git registration or claimed directory is missing, locked or replaced")
	}
	obj.File, err = resetPathID(obj.Path)
	if err != nil || obj.File.Inode != w.Claim.Inode {
		return obj, fault("reset_claim_unproven", "worktree inode differs from the ownership record")
	}
	if _, err := resetLedgerEntry(w, locks, true); err != nil {
		return obj, err
	}
	values := []struct {
		args []string
		want string
	}{
		{[]string{"rev-parse", "--show-toplevel"}, obj.Path},
		{[]string{"rev-parse", "--path-format=absolute", "--git-common-dir"}, w.Repository.CommonDir},
		{[]string{"rev-parse", "--verify", "HEAD"}, registration.head},
	}
	for _, check := range values {
		actual, err := resetGit(ctx, obj.Path, check.args...)
		if err != nil || strings.TrimSuffix(actual, "\n") != check.want {
			return obj, fault("reset_claim_unproven", "worktree Git identity differs from the registration")
		}
	}
	obj.Kind, w.Head, w.Branch = "worktree", registration.head, registration.branch
	obj.Proof, obj.Bytes, err = resetTreeProof(obj.Path, obj.File.Device, nil, totals, true)
	if err != nil {
		return obj, err
	}
	if err := resetLocalGitState(ctx, obj.Path, w); err != nil {
		return obj, err
	}
	return obj, nil
}

func resetLocalGitState(ctx context.Context, path string, w *resetWorktree) error {
	index, err := resetGit(ctx, path, "ls-files", "--stage", "-z")
	if err != nil {
		return err
	}
	flags, err := resetGit(ctx, path, "ls-files", "-v", "-z")
	if err != nil {
		return err
	}
	w.IndexProof = rawDigest([]byte(index + flags))
	for _, file := range resetGitRecords(flags) {
		if len(file) > 2 && (file[0] == 'S' || file[0] >= 'a' && file[0] <= 'z') {
			w.LocalFiles = append(w.LocalFiles, "review masked index path "+file[2:])
		}
	}
	// Status may run a user-configured clean filter. Disable every configured
	// filter for this inspection. The actual tree bytes are always part of
	// the proof, including paths that Git intentionally hides from status.
	filterKeys, err := resetGit(ctx, path, "config", "--null", "--name-only", "--list")
	if err != nil {
		return err
	}
	var args []string
	for _, key := range resetGitRecords(filterKeys) {
		if strings.HasPrefix(key, "filter.") {
			if suffix := strings.LastIndexByte(key, '.'); suffix > len("filter.") {
				args = append(args, "-c", key[:suffix]+".clean=", "-c", key[:suffix]+".process=", "-c", key[:suffix]+".required=false")
			}
		}
	}
	args = append(args, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignored=traditional", "--ignore-submodules=none")
	status, err := resetGit(ctx, path, args...)
	if err != nil {
		return err
	}
	w.LocalFiles = append(w.LocalFiles, resetGitRecords(status)...)
	refs, err := resetGit(ctx, w.Repository.Toplevel, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/tags", "refs/remotes")
	if err != nil {
		return err
	}
	reflog, err := resetGit(ctx, path, "reflog", "show", "--format=%H", "HEAD")
	if err != nil {
		return err
	}
	local := []string{w.Head}
	for commit := range strings.SplitSeq(reflog, "\n") {
		if commitPattern.MatchString(commit) {
			local = append(local, commit)
		}
	}
	revs := append([]string{"rev-list"}, resetUniquePaths(local)...)
	revs = append(revs, "--not")
	for ref := range strings.SplitSeq(refs, "\n") {
		if ref != "" && ref != w.Branch && !strings.HasPrefix(ref, "refs/heads/prifly/") {
			revs = append(revs, ref)
		}
	}
	result, err := resetGit(ctx, w.Repository.Toplevel, revs...)
	if err != nil {
		return err
	}
	for commit := range strings.SplitSeq(result, "\n") {
		if commit != "" {
			w.LocalCommits = append(w.LocalCommits, commit)
		}
	}
	slices.Sort(w.LocalCommits)
	w.GitStatus = "clean"
	if len(w.LocalFiles) > 0 || len(w.LocalCommits) > 0 {
		w.GitStatus = "local_work"
	}
	return nil
}

func resetGitRecords(output string) []string {
	if output == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(output, "\x00"), "\x00")
}

func resetWorktreeRegistration(ctx context.Context, w *resetWorktree) (*gitWorktree, error) {
	// A read-only listing must not create the registry lock in the original
	// repository. An incomplete concurrent registration fails closed.
	output, err := resetGit(ctx, w.Repository.Toplevel, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	return findWorktreeRegistration(output, w.Claim.Path)
}

func resetGit(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	argv := []string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-c", "core.trustctime=true", "-c", "core.checkStat=default"}
	command := exec.CommandContext(ctx, "git", append(argv, args...)...)
	command.Dir = dir
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_REPLACE_OBJECTS=1"}
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		return "", fmt.Errorf("cannot inspect Git in %s: %w (%s)", dir, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
