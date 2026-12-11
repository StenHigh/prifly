package runtime

import (
	"context"
	"maps"
	"slices"

	"github.com/stenhigh/prifly/internal/local"
)

type EpicCleanupPreview struct {
	Authority    string                `json:"authority"`
	Orchestrator string                `json:"orchestrator"`
	Operation    string                `json:"operation"`
	Digest       string                `json:"digest"`
	Runs         []string              `json:"runs"`
	Worktrees    []EpicCleanupWorktree `json:"worktrees"`
	Blocked      []string              `json:"blocked"`
}

type epicCleanupReview struct {
	preview      EpicCleanupPreview
	history      epicCleanupHistory
	claims       []epicWorktreeReview
	claimVersion int64
}

func (e *Engine) PreviewEpicCleanup(ctx context.Context, orchestrator string) (EpicCleanupPreview, error) {
	review, err := e.reviewEpicCleanup(ctx, orchestrator)
	return review.preview, err
}

func (e *Engine) reviewEpicCleanup(ctx context.Context, orchestrator string) (epicCleanupReview, error) {
	var review epicCleanupReview
	history, err := e.readEpicCleanupHistory(ctx, orchestrator)
	if err != nil {
		return review, err
	}
	claims, version, err := e.readClaims(ctx)
	if err != nil {
		return review, err
	}
	worktrees, blocked, err := e.worktreesForEpic(ctx, history, claims)
	if err != nil {
		return review, err
	}
	cut, err := e.Store.ReadCut(ctx)
	if err != nil {
		return review, err
	}
	if cut != history.cut {
		return review, fault("cleanup_plan_changed", "authority changed while checking Git worktrees")
	}
	preview := EpicCleanupPreview{
		Authority: e.Installation.ID, Orchestrator: orchestrator, Runs: slices.Sorted(maps.Keys(history.versions)),
		Worktrees: make([]EpicCleanupWorktree, 0, len(worktrees)), Blocked: append(append([]string{}, history.blocked...), blocked...),
	}
	for _, worktree := range worktrees {
		preview.Worktrees = append(preview.Worktrees, worktree.Worktree)
		if worktree.Worktree.Reason != "" {
			preview.Blocked = append(preview.Blocked, worktree.Worktree.Path+": "+worktree.Worktree.Reason)
		}
	}
	slices.Sort(preview.Blocked)
	data, err := canonical(map[string]any{"preview": preview, "epic": history.epicVersion, "runs": history.versions, "claims": worktrees})
	if err != nil {
		return review, err
	}
	preview.Digest = rawDigest(data)
	preview.Operation = e.epicCleanupID(orchestrator, preview.Digest)
	return epicCleanupReview{preview: preview, history: history, claims: worktrees, claimVersion: version}, nil
}

// EpicCleanupCandidates exposes identifiers for the catalog. Preview still
// verifies every Run, worktree and dependency when the owner selects one.
func (e *Engine) EpicCleanupCandidates(ctx context.Context) ([]string, error) {
	if _, err := e.readAccess(ctx); err != nil {
		return nil, err
	}
	states, err := e.Store.AuthorityStates(ctx, "epic")
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, state := range states {
		epic, err := e.decodeEpic(state)
		if err != nil {
			return nil, err
		}
		if slices.Contains([]string{"succeeded", "failed", "cancelled"}, epic.Status) {
			ids = append(ids, epic.Plan.OrchestratorRunID)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

func epicCleanupDenied(review epicCleanupReview, digest string) error {
	if digest == "" || digest != review.preview.Digest {
		return fault("cleanup_plan_changed", "epic or worktree changed; preview and confirm again")
	}
	if len(review.preview.Blocked) != 0 {
		return fault("epic_not_deletable", "epic cleanup has blocking dependencies or worktrees")
	}
	if review.history.epicVersion < 1 || len(review.history.versions) == 0 {
		return local.ErrIntegrity
	}
	return nil
}
