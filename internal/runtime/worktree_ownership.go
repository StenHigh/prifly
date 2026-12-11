package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/stenhigh/prifly/internal/local"
	"github.com/stenhigh/prifly/internal/purity"
)

const sharedOwnershipFile = "prifly-claim-ownership.json"

type sharedClaim struct {
	Authority string `json:"authority"`
	ID        string `json:"id"`
	Path      string `json:"path"`
	Mode      string `json:"mode"`
	Branch    string `json:"branch,omitempty"`
	Device    uint64 `json:"device,omitempty"`
	Inode     uint64 `json:"inode,omitempty"`
}

type sharedOwnership struct {
	lock   *os.File
	common string
	claims map[string]sharedClaim
}

func openSharedOwnership(ctx context.Context, repository RepositoryIdentity) (*sharedOwnership, error) {
	purity.Guard("open shared worktree ownership")
	if !filepath.IsAbs(repository.CommonDir) || filepath.Clean(repository.CommonDir) != repository.CommonDir {
		return nil, local.ErrUnsafePath
	}
	lock, err := gitResourceLock(ctx, repository.CommonDir, "prifly-claim-ownership.lock")
	if err != nil {
		return nil, err
	}
	ownership, err := readSharedOwnership(repository.CommonDir)
	if err != nil {
		lock.Close()
		return nil, err
	}
	ownership.lock = lock
	return ownership, nil
}

func readSharedOwnership(common string) (*sharedOwnership, error) {
	ownership := &sharedOwnership{common: common, claims: map[string]sharedClaim{}}
	data, err := readLocal(common, sharedOwnershipFile, local.MaxSnapshotBytes)
	if errors.Is(err, os.ErrNotExist) {
		return ownership, nil
	}
	if err != nil {
		return nil, err
	}
	record := struct {
		Version int                    `json:"version"`
		Claims  map[string]sharedClaim `json:"claims"`
	}{}
	if decode(data, &record) != nil || record.Version != 1 || record.Claims == nil {
		return nil, local.ErrIntegrity
	}
	for id, claim := range record.Claims {
		if id != claim.ID || !claimIDPattern.MatchString(id) || claim.Authority == "" ||
			!filepath.IsAbs(claim.Path) || filepath.Clean(claim.Path) != claim.Path ||
			!slices.Contains([]string{"worktree", "checkout"}, claim.Mode) {
			return nil, local.ErrIntegrity
		}
	}
	ownership.claims = record.Claims
	return ownership, nil
}

func (o *sharedOwnership) close() { _ = o.lock.Close() }

// Only callers holding the shared Git lock write this file. A replacement
// leaves the previous complete record readable until the rename.
func (o *sharedOwnership) save() error {
	purity.Guard("record shared worktree ownership")
	body, err := canonical(map[string]any{"version": 1, "claims": o.claims})
	if err != nil {
		return err
	}
	if len(body) > local.MaxSnapshotBytes {
		return local.ErrIntegrity
	}
	file, err := os.CreateTemp(o.common, ".prifly-claim-ownership-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(body); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err = errors.Join(err, closeErr); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), filepath.Join(o.common, sharedOwnershipFile)); err != nil {
		return err
	}
	dir, err := os.Open(o.common)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func (e *Engine) sharedClaim(claim WorktreeClaim) (sharedClaim, error) {
	path, err := e.claimWorkspacePath(claim)
	if err != nil {
		return sharedClaim{}, err
	}
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || !claimIDPattern.MatchString(claim.ID) {
		return sharedClaim{}, local.ErrUnsafePath
	}
	return sharedClaim{Authority: e.Installation.ID, ID: claim.ID, Path: path, Mode: claimMode(claim),
		Branch: claim.Branch, Device: claim.Device, Inode: claim.Inode}, nil
}

func (o *sharedOwnership) check(candidate sharedClaim, includeOwn bool) error {
	for id, held := range o.claims {
		if held.Authority == candidate.Authority && (!includeOwn || id == candidate.ID) {
			continue
		}
		if held.Path == candidate.Path || held.Mode == "checkout" || candidate.Mode == "checkout" {
			return local.Reject("claim_conflict", claimConflictMessage)
		}
	}
	return nil
}

func (o *sharedOwnership) reserve(candidate sharedClaim) error {
	if err := o.check(candidate, true); err != nil {
		return err
	}
	if previous, exists := o.claims[candidate.ID]; exists {
		if previous.Authority != candidate.Authority || previous.Mode != candidate.Mode ||
			previous.Inode != 0 && (previous.Path != candidate.Path || previous.Branch != candidate.Branch || previous.Inode != candidate.Inode) {
			return fault("claim_identity_conflict", "the shared ownership record names a different worktree")
		}
		if previous == candidate {
			return nil
		}
	}
	o.claims[candidate.ID] = candidate
	return o.save()
}

func (o *sharedOwnership) forget(candidate sharedClaim) error {
	held, exists := o.claims[candidate.ID]
	if !exists {
		return nil // A legacy release has no shared entry to remove.
	}
	if held.Authority != candidate.Authority || held.Path != candidate.Path || held.Mode != candidate.Mode {
		return fault("claim_identity_conflict", "the shared ownership record names a different worktree")
	}
	delete(o.claims, candidate.ID)
	return o.save()
}

func (o *sharedOwnership) prove(candidate sharedClaim) error {
	if err := o.check(candidate, true); err != nil {
		return err
	}
	if held, exists := o.claims[candidate.ID]; !exists || held != candidate || candidate.Inode == 0 {
		return fault("claim_owner_unproven", "shared ownership does not confirm this worktree")
	}
	return nil
}

// Each multi-repository operation acquires the same locks in this order.
func sharedClaimOrder(claims []WorktreeClaim) []WorktreeClaim {
	ordered := slices.Clone(claims)
	slices.SortFunc(ordered, func(left, right WorktreeClaim) int {
		return strings.Compare(left.Repository.CommonDir, right.Repository.CommonDir)
	})
	return ordered
}

func (e *Engine) reserveSharedClaim(ownership *sharedOwnership, claim WorktreeClaim) error {
	candidate, err := e.sharedClaim(claim)
	if err != nil {
		return err
	}
	return ownership.reserve(candidate)
}
