package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/stenhigh/prifly/internal/local"
)

const resetInstallationFile = ".prifly/installation.json"

type resetAuthorityPlan struct {
	authority resetAuthority
	claims    []WorktreeClaim
	paths     []resetPath
}

type resetLocks struct {
	authorities  []*os.File
	repositories map[string]*sharedOwnership
}

func (locks *resetLocks) close() {
	for _, git := range locks.repositories {
		git.close()
	}
	for _, f := range locks.authorities {
		_ = f.Close()
	}
}

func (locks *resetLocks) lockRepositories(ctx context.Context, plans []resetAuthorityPlan) error {
	repositories := map[string]RepositoryIdentity{}
	for _, plan := range plans {
		engine := &Engine{Root: plan.authority.Path}
		for _, claim := range plan.claims {
			actual, err := engine.repositoryIdentity(ctx, claim.Repository.Toplevel)
			if err != nil || actual != claim.Repository {
				return fault("reset_repository_changed", "cannot confirm the Git repository of claim "+claim.ID)
			}
			repositories[actual.CommonDir] = actual
		}
	}
	return locks.lockGit(ctx, repositories)
}

func (locks *resetLocks) lockGit(ctx context.Context, repositories map[string]RepositoryIdentity) error {
	keys := make([]string, 0, len(repositories))
	for key := range repositories {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	locks.repositories = make(map[string]*sharedOwnership, len(keys))
	for _, path := range keys {
		ownership, err := openSharedOwnership(ctx, repositories[path])
		if err != nil {
			return wrapFault("reset_ownership_unavailable", "cannot lock shared Git claim ownership", err)
		}
		locks.repositories[path] = ownership
	}
	return nil
}

func readResetAuthority(ctx context.Context, path string, locks *resetLocks) (resetAuthorityPlan, error) {
	var plan resetAuthorityPlan
	marker := filepath.Join(path, resetInstallationFile)
	identity, err := resetPathID(marker)
	if err != nil || identity.Mode != 0 || identity.UID != uint32(os.Geteuid()) {
		return plan, fault("reset_owner_unproven", "installation identity is not a regular file owned by this user")
	}
	// SQLite may create WAL bookkeeping even for a read-only connection.
	// Open a private snapshot while the existing installation lock excludes
	// writers. Keep the original inode locked across confirmed deletion.
	var temp string
	defer func() {
		if temp != "" {
			_ = os.RemoveAll(temp)
		}
	}()
	engine, err := openEngineWithStore(path, true, true, nil, func(source string) (string, error) {
		// The lock in Open was acquired on the identity that discovery read.
		actual, err := resetPathID(marker)
		if err != nil || actual != identity {
			return "", fault("reset_identity_changed", "installation identity changed while acquiring its lock")
		}
		temp, err = os.MkdirTemp("", "prifly-reset-reading-")
		if err != nil {
			return "", err
		}
		return temp, copyResetDatabase(source, temp)
	})
	if err != nil {
		return plan, err
	}
	defer engine.Close()
	stat, err := engine.maintenanceLock.Stat()
	if err != nil {
		return plan, err
	}
	lockedIdentity, _, err := resetStatID(stat)
	if err != nil || lockedIdentity != identity {
		return plan, fault("reset_identity_changed", "installation lock refers to a replaced file")
	}
	if err := engine.checkCleanupAccess(ctx, true); err != nil {
		return plan, err
	}
	if err := checkResetRunWriters(ctx, engine); err != nil {
		return plan, err
	}
	record, err := engine.Claims(ctx)
	if err != nil {
		return plan, err
	}
	plan.authority = resetAuthority{Path: engine.Root, ID: engine.Installation.ID, Installation: identity}
	plan.claims = sharedClaimOrder(record.Claims)
	plan.paths, err = resetAuthorityPaths(ctx, engine)
	if err != nil {
		return plan, err
	}
	if locks != nil {
		locks.authorities = append(locks.authorities, engine.maintenanceLock)
		engine.maintenanceLock = nil
	}
	return plan, nil
}

func checkResetRunWriters(ctx context.Context, engine *Engine) error {
	after := ""
	for {
		revisions, next, err := engine.MonitorRevisions(ctx, after)
		if err != nil {
			return err
		}
		for _, revision := range revisions {
			// MonitorRevisions lists identifiers and versions without the Run state.
			run, err := engine.liveRun(ctx, revision.RunID)
			if err != nil {
				return err
			}
			if run.ID != revision.RunID {
				return local.ErrIntegrity
			}
			for _, id := range run.Active {
				attempt := run.Attempts[id]
				if attempt == nil || attempt.Settled != nil {
					continue
				}
				if attempt.Session != nil && attempt.Session.HostState == SessionAwaiting &&
					(attempt.Session.Taken != nil || !timedSession(attempt)) {
					return fault("reset_execution_active", "assisted execution still owns attempt "+id)
				}
				if attempt.Process != nil {
					probe := local.ProbeProcess(*attempt.Process)
					if probe.State == "unknown" || probe.GroupAlive != nil && *probe.GroupAlive ||
						probe.State == "absent" && resetProcessGroupExists(attempt.Process.PGID) {
						return fault("reset_execution_active", "cannot exclude a live program for attempt "+id)
					}
				}
			}
		}
		if next == "" {
			return nil
		}
		after = next
	}
}

func resetProcessGroupExists(id int) bool {
	if id <= 1 {
		return true
	}
	err := syscall.Kill(-id, 0)
	return !errors.Is(err, syscall.ESRCH)
}

func copyResetDatabase(source, dest string) error {
	for _, name := range []string{"state.sqlite3", "state.sqlite3-wal"} {
		path := filepath.Join(source, name)
		id, err := resetPathID(path)
		if name != "state.sqlite3" && errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if id.Mode != 0 {
			return fault("reset_unsafe_path", "Authority database or WAL is not a regular file")
		}
		output, err := os.OpenFile(filepath.Join(dest, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		if err := errors.Join(resetHashFile(path, output), output.Close()); err != nil {
			return err
		}
	}
	return nil
}

func resetAuthorityPaths(ctx context.Context, engine *Engine) ([]resetPath, error) {
	cfg := engine.Config.Configuration
	root := engine.Root
	dirs := []struct{ path, kind string }{
		{cfg.StateRoot, "state"},
		{cfg.ArtifactRoot, "artifacts"},
		{cfg.WorkspaceRoot, "workspaces"},
		{".prifly/artifact-refs", "artifact_refs"},
		{".prifly/inventory", "inventory"},
		{PackageRoot, "installed_packages"},
	}
	toplevel, err := resetContainingRepository(ctx, root)
	if err != nil {
		return nil, err
	}
	var paths []resetPath
	for _, dir := range dirs {
		if !slices.Contains([]string{".prifly/state", ".prifly/artifacts", ".prifly/work", ".prifly/artifact-refs", ".prifly/inventory", PackageRoot}, dir.path) {
			return nil, fault("reset_path_unproven", "cannot establish ownership of the custom Authority data path "+dir.path)
		}
		if toplevel != "" {
			rel, err := filepath.Rel(toplevel, filepath.Join(root, dir.path))
			if err != nil {
				return nil, err
			}
			tracked, err := resetGitTracks(ctx, toplevel, filepath.ToSlash(rel))
			if err != nil || tracked {
				return nil, fault("reset_repository_protected", "Authority data overlaps Git-tracked source files: "+dir.path)
			}
		}
		paths = append(paths, resetPath{filepath.Join(root, dir.path), dir.kind, true})
	}
	generated, err := resetGeneratedConfig(engine)
	if err != nil {
		return nil, err
	}
	// Keep author configuration and tracked files together. The installation
	// marker is removed last so a half-reset cannot open as a new installation.
	if toplevel != "" {
		for _, name := range []string{"prifly.json", "definitions.json", resetInstallationFile} {
			rel, err := filepath.Rel(toplevel, filepath.Join(root, name))
			if err != nil {
				return nil, err
			}
			tracked, err := resetGitTracks(ctx, toplevel, filepath.ToSlash(rel))
			if err != nil {
				return nil, err
			}
			if tracked && name == resetInstallationFile {
				return nil, fault("reset_repository_protected", "the installation marker is Git-tracked")
			}
			generated = generated && !tracked
		}
	}
	if generated {
		paths = append(paths,
			resetPath{filepath.Join(root, "definitions.json"), "registry", false},
			resetPath{filepath.Join(root, "prifly.json"), "configuration", false})
	}
	paths = append(paths, resetPath{filepath.Join(root, resetInstallationFile), "installation", false})
	return paths, nil
}

func resetGeneratedConfig(engine *Engine) (bool, error) {
	cfg := engine.Config.Configuration
	defs, _, err := Builtins()
	if err != nil {
		return false, err
	}
	expected := initialProjectConfig(engine.Config.ID, cfg.SemanticsProfile, cfg.SchemaVersion == CoreContextConfigVersion, defs)
	for _, file := range []struct {
		name string
		want any
	}{{"prifly.json", expected}, {"definitions.json", RegistryFile{SchemaVersion: "1", Entries: []Definition{}}}} {
		data, err := readLocal(engine.Root, file.name, MaxDefinitionBytes)
		if err != nil {
			return false, err
		}
		generated, err := json.MarshalIndent(file.want, "", "  ")
		if err != nil {
			return false, err
		}
		if !bytes.Equal(append(generated, '\n'), data) {
			return false, nil
		}
	}
	return true, nil
}

func resetContainingRepository(ctx context.Context, root string) (string, error) {
	for dir := root; ; dir = filepath.Dir(dir) {
		_, err := os.Lstat(filepath.Join(dir, ".git"))
		if err == nil {
			result, err := resetGit(ctx, root, "rev-parse", "--show-toplevel")
			if err != nil {
				return "", fmt.Errorf("cannot verify Git paths in %s: %w", root, err)
			}
			return filepath.EvalSymlinks(string(bytes.TrimSuffix([]byte(result), []byte("\n"))))
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if dir == filepath.Dir(dir) {
			return "", nil
		}
	}
}

func lockResetAuthority(authority resetAuthority) (*os.File, error) {
	path := filepath.Join(authority.Path, resetInstallationFile)
	id, err := resetPathID(path)
	if err != nil {
		return nil, err
	}
	if id != authority.Installation {
		return nil, fault("reset_identity_changed", "the installation at the approved path was replaced")
	}
	lock, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	stat, err := lock.Stat()
	if err == nil {
		var actual resetFileID
		actual, _, err = resetStatID(stat)
		if err == nil && actual != authority.Installation {
			err = fault("reset_identity_changed", "installation lock refers to a replaced file")
		}
	}
	if err == nil {
		err = flockExclusive(lock)
	}
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	return lock, nil
}
