package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const resetVersion = "local-installation-reset/1"
const resetJournalName = ".reset-local-installation"

type InstallationResetOptions struct {
	UserDir   string
	LegacyDir string
	ScanRoots []string
	Confirm   string
	Resume    string
}

type InstallationResetView struct {
	SchemaVersion string           `json:"schema_version"`
	OwnerUID      int              `json:"owner_uid"`
	SearchRoots   []string         `json:"search_roots"`
	Authorities   []resetAuthority `json:"authorities"`
	Objects       []resetObject    `json:"objects"`
	Blockers      []resetBlocker   `json:"blockers"`
	Bytes         int64            `json:"bytes"`
	Digest        string           `json:"digest,omitempty"`
	OperationID   string           `json:"operation_id,omitempty"`
	Completed     int              `json:"completed"`
	Status        string           `json:"status"`
}

type resetAuthority struct {
	Path         string      `json:"path"`
	ID           string      `json:"id"`
	Installation resetFileID `json:"installation"`
}

type resetBlocker struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type resetObject struct {
	Kind      string         `json:"kind"`
	Path      string         `json:"path"`
	Authority string         `json:"authority,omitempty"`
	File      resetFileID    `json:"file"`
	Proof     string         `json:"proof,omitempty"`
	Bytes     int64          `json:"bytes"`
	Git       *resetWorktree `json:"git,omitempty"`
}

func resetDigest(view InstallationResetView) (string, error) {
	view.Digest = ""
	view.Status = ""
	data, err := canonical(view)
	if err != nil {
		return "", err
	}
	return rawDigest(data), nil
}

func resetPreview(ctx context.Context, opts InstallationResetOptions, locks *resetLocks) (InstallationResetView, error) {
	view := InstallationResetView{
		SchemaVersion: resetVersion, OwnerUID: os.Geteuid(), Status: "preview",
		SearchRoots: []string{}, Authorities: []resetAuthority{}, Objects: []resetObject{}, Blockers: []resetBlocker{},
	}
	sources, err := discoverResetSources(opts, &view)
	if err != nil {
		return view, err
	}
	seenRoots, seenIDs := map[resetFileID]bool{}, map[string]string{}
	var plans []resetAuthorityPlan
	for _, path := range sources.authorities {
		if err := ctx.Err(); err != nil {
			return view, err
		}
		id, err := resetPathID(path)
		if err != nil {
			view.block(path, err)
			continue
		}
		if seenRoots[id] {
			continue
		}
		seenRoots[id] = true
		plan, err := readResetAuthority(ctx, path, locks)
		if err != nil {
			view.block(path, err)
			continue
		}
		if previous := seenIDs[plan.authority.ID]; previous != "" {
			view.block(path, fmt.Errorf("the same Authority identity also exists at %s", previous))
			continue
		}
		seenIDs[plan.authority.ID] = path
		view.Authorities = append(view.Authorities, plan.authority)
		plans = append(plans, plan)
	}
	if locks != nil && len(view.Blockers) != 0 {
		return view, nil
	}
	if locks != nil {
		if err := locks.lockRepositories(ctx, plans); err != nil {
			return view, err
		}
	}
	totals := map[resetInode]resetDiskUsage{}
	registered := map[string]bool{}
	for _, plan := range plans {
		for _, claim := range plan.claims {
			obj, err := inspectResetClaim(ctx, plan.authority, claim, locks, totals)
			if err != nil {
				view.block(claim.Path, err)
				continue
			}
			if obj.Kind != "" {
				view.Objects = append(view.Objects, obj)
			}
			if obj.Kind == "worktree" {
				registered[obj.Path] = true
			}
		}
	}
	for _, plan := range plans {
		for _, path := range plan.paths {
			view.addPath(path, plan.authority.ID, registered, totals)
		}
	}
	for _, path := range sources.paths {
		view.addPath(path, "", nil, totals)
	}
	view.validateBoundaries(opts)
	if len(view.Blockers) == 0 {
		view.Bytes = resetFreedBytes(totals)
		view.Digest, err = resetDigest(view)
	}
	return view, err
}

func (view *InstallationResetView) block(path string, err error) {
	view.Blockers = append(view.Blockers, resetBlocker{Path: path, Reason: err.Error()})
}

func (view *InstallationResetView) addPath(path resetPath, authority string, exempt map[string]bool, totals map[resetInode]resetDiskUsage) {
	obj, err := inspectResetPath(path, exempt, totals)
	if errors.Is(err, os.ErrNotExist) && path.optional {
		return
	}
	if err != nil {
		view.block(path.path, err)
		return
	}
	obj.Authority = authority
	view.Objects = append(view.Objects, obj)
}

func (view *InstallationResetView) validateBoundaries(opts InstallationResetOptions) {
	journal := filepath.Join(opts.UserDir, resetJournalName)
	protected := []string{journal}
	if exe, err := os.Executable(); err == nil {
		path, err := filepath.EvalSymlinks(exe)
		if err == nil {
			protected = append(protected, path)
		}
	}
	for _, obj := range view.Objects {
		if obj.Git != nil {
			protected = append(protected, obj.Git.Repository.CommonDir, obj.Git.Repository.Toplevel)
		}
	}
	for _, obj := range view.Objects {
		if obj.Kind == "checkout_ownership" || obj.Kind == "absent_worktree_ownership" {
			continue
		}
		for _, path := range protected {
			if resetContains(obj.Path, path) {
				view.block(obj.Path, fmt.Errorf("would remove protected path %s", path))
			}
		}
		for _, authority := range view.Authorities {
			if resetContains(obj.Path, authority.Path) {
				view.block(obj.Path, fmt.Errorf("would remove Authority root %s", authority.Path))
			}
		}
	}
}

func resetContains(parent, path string) bool {
	rel, err := filepath.Rel(parent, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func resetUniquePaths(paths []string) []string {
	slices.Sort(paths)
	return slices.Compact(paths)
}
