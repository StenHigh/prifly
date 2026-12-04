package main

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/local"
	"github.com/stenhigh/prifly/internal/projectwire"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

var projectCommitID = regexp.MustCompile(`^[0-9a-f]{40}$`)

// projectContinuationReview is what a continuation takes, as its workflow
// declared it, and the tree it starts in: the source Run's own, handed over,
// unless the operator names a commit to claim instead.
type projectContinuationReview = projectwire.ContinuationReview

func projectCheckActiveContinuation(ctx context.Context, engine *prifly.Engine, sourceRunID string) error {
	runs, err := engine.Runs(ctx)
	if err != nil {
		return err
	}
	if run := projectActiveContinuation(runs, sourceRunID); run != nil {
		return refusal("project_continue_active_child", fmt.Sprintf("source Run already has active continuation %s (%s); inspect that Run before another start, or explicitly use --allow-duplicate-continuation for independent work", run.ID, run.Status))
	}
	return nil
}

func projectActiveContinuation(runs []prifly.RunSummary, sourceRunID string) *prifly.RunSummary {
	for _, run := range runs {
		if run.ForkSourceRunID == sourceRunID && (run.ForkReason == prifly.ContinuationReason || run.ForkReason == prifly.ResumeReason) && run.Status != "completed" && run.Status != "failed" && run.Status != "cancelled" {
			return &run
		}
	}
	return nil
}

func projectPrepareContinuation(ctx context.Context, engine *prifly.Engine, repository, runID, workspaceMode, workspaceCommit string, target *flow.Plan) (projectContinuationReview, map[string]json.RawMessage, error) {
	var review projectContinuationReview
	if workspaceCommit != "" && workspaceMode != "worktree" {
		return review, nil, refusal("project_continue_invalid_workspace", "--workspace-commit requires worktree mode so the claimed tree can start at that commit")
	}
	source, err := engine.ContinuationSource(ctx, runID, target)
	if err != nil {
		return review, nil, err
	}
	inputs := map[string]json.RawMessage{}
	for name, carried := range source.Inputs {
		_, value, err := engine.Artifact(carried.Ref)
		if err != nil {
			return review, nil, err
		}
		inputs[name] = value
	}
	if workspaceCommit != "" {
		if workspaceCommit, err = projectContinuationHead(ctx, repository, workspaceCommit); err != nil {
			return review, nil, err
		}
	}
	if workspaceMode == "checkout" && source.Claim == nil {
		status, err := projectGit(ctx, repository, projectGitListTimeout, "status", "--porcelain=v1", "--untracked-files=all")
		if err != nil || status != "" {
			return review, nil, refusal("project_continue_dirty_checkout", "checkout mode requires a clean repository")
		}
	}
	return projectContinuationReview{Source: source, WorkspaceCommit: workspaceCommit}, inputs, nil
}

func projectContinuationHead(ctx context.Context, repository, requested string) (string, error) {
	if !projectCommitID.MatchString(requested) {
		return "", refusal("project_continue_invalid_head", "--workspace-commit requires a full 40-character commit ID")
	}
	head, err := projectGit(ctx, repository, projectGitListTimeout, "rev-parse", "--verify", requested+"^{commit}")
	if err != nil || head != requested {
		return "", refusal("project_continue_invalid_head", "the selected workspace commit is not an available commit")
	}
	return head, nil
}

// projectContinuationPrepare reads what the launch's compiled workflow declares
// it continues from, then reads exactly that from the source Run.
func projectContinuationPrepare(ctx context.Context, engine *prifly.Engine, root string, plan *flow.Plan, sourceRun, workspace, standingWorkspace, workspaceCommit string, allowDuplicate bool) (projectContinuationReview, map[string]json.RawMessage, error) {
	if plan.Workflow.Continuation == nil {
		return projectContinuationReview{}, nil, refusal("project_continue_undeclared", "workflow "+plan.Workflow.ID+" declares no continuation; choose a launch whose workflow declares one")
	}
	if !allowDuplicate {
		if err := projectCheckActiveContinuation(ctx, engine, sourceRun); err != nil {
			return projectContinuationReview{}, nil, err
		}
	}
	mode := workspace
	if mode == "" {
		mode = standingWorkspace
	}
	if mode == "" {
		mode = "worktree"
	}
	return projectPrepareContinuation(ctx, engine, root, sourceRun, mode, workspaceCommit, plan)
}

func projectReplayEpicContinuation(ctx context.Context, engine *prifly.Engine, commandID, fingerprint string) (*projectStartResult, error) {
	metadata, runID, err := engine.AcceptedEpicContinuation(ctx, commandID, fingerprint)
	if err != nil || len(metadata) == 0 {
		return nil, err
	}
	var result projectStartResult
	if json.Unmarshal(metadata, &result) != nil || result.RunID != runID || result.Workspace == nil {
		return nil, local.ErrIntegrity
	}
	if err := projectRefreshAcceptedRun(ctx, engine, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// projectRefreshAcceptedRun fills all fields whose current value is known only
// after the creation transaction transferred the workspace to the new Run.
func projectRefreshAcceptedRun(ctx context.Context, engine *prifly.Engine, result *projectStartResult) error {
	view, err := engine.View(ctx, result.RunID)
	if err != nil {
		return err
	}
	result.Run = view
	result.NextCommand = "run next " + result.RunID
	if next, err := engine.Next(ctx, result.RunID); err == nil && next.NextCommand != "" {
		result.NextCommand = next.NextCommand
	}
	if result.Workspace == nil {
		return nil
	}
	record, err := engine.Claims(ctx)
	if err != nil {
		return err
	}
	for _, claim := range record.Claims {
		if claim.ID == result.Workspace.ID && claim.RunID == result.RunID {
			fresh := claim
			result.Workspace = &fresh
			result.WorkspacePath, err = engine.ClaimWorkspacePath(fresh)
			return err
		}
	}
	// A later Run may have taken the workspace since this command completed.
	result.Workspace, result.WorkspacePath = nil, ""
	return nil
}
