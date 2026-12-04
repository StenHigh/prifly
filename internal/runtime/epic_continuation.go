package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/local"
)

// EpicContinuationStart connects a reviewed continuation to its task and receipt.
type EpicContinuationStart struct {
	Binding EpicRunBinding
	Replay  EpicContinuationReplay
}

// EpicContinuationReplay records the reviewed request alongside its accepted
// launch response so a lost invocation reply cannot start another Run.
type EpicContinuationReplay struct {
	Fingerprint string          `json:"request_digest"`
	Response    json.RawMessage `json:"response"`
}

func (e *Engine) AcceptedEpicContinuation(ctx context.Context, commandID, fingerprint string) (json.RawMessage, string, error) {
	receipt, err := e.Receipt(ctx, commandID)
	if errors.Is(err, local.ErrNotFound) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	if receipt.Rejection != nil {
		return nil, "", receipt.Rejection
	}
	var result struct {
		Replay *EpicContinuationReplay `json:"epic_continuation_replay"`
	}
	if err := json.Unmarshal(receipt.Result, &result); err != nil {
		return nil, "", err
	}
	if result.Replay == nil {
		return nil, "", nil
	}
	if result.Replay.Fingerprint != fingerprint {
		return nil, "", local.ErrCommandConflict
	}
	if receipt.RunID != e.IntendedRunID(commandID) || !json.Valid(result.Replay.Response) {
		return nil, "", local.ErrIntegrity
	}
	return result.Replay.Response, receipt.RunID, nil
}

// EpicContinuationBinding recognizes a continuation requested by the task's
// bound host and chat. The caller must separately verify the claim handover.
func (e *Engine) EpicContinuationBinding(ctx context.Context, sourceRunID string, sourceVersion int64, host, chatURL string, workflow flow.WorkflowRevision) (*EpicRunBinding, error) {
	if chatURL == "" || host == "" {
		return nil, nil
	}
	binding, err := e.EpicRunBinding(ctx, sourceRunID)
	if err != nil || binding == nil || binding.Host != host {
		return nil, err
	}
	epic, _, err := e.readEpic(ctx, binding.OrchestratorID)
	if err != nil {
		return nil, err
	}
	task := epic.Tasks[binding.TaskID]
	if task == nil || task.Chat == nil || task.Chat.ID != binding.ChatID || task.Chat.URL != chatURL {
		return nil, nil
	}
	if err := checkEpicBindingTask(epic, task, sourceRunID); err != nil {
		return nil, err
	}
	source, view, err := e.load(ctx, sourceRunID)
	if err != nil {
		return nil, err
	}
	if view.Snapshot.Version != sourceVersion || source.Outcome != nil && *source.Outcome == "succeeded" {
		return nil, fault("epic_binding_conflict", "the source must still be the current Run waiting for retry")
	}
	if err := checkEpicBindingSettlement(source); err != nil {
		return nil, err
	}
	definition, _ := epic.definition(binding.TaskID)
	return binding, CheckEpicWorkflow(definition, workflow)
}

func (e *Engine) epicContinuationAdmission(ctx context.Context, options StartOptions, fork *ForkProvenance, workflow flow.WorkflowRevision, runID string) ([]local.AuthorityMutation, error) {
	if fork == nil || (fork.Reason != ContinuationReason && fork.Reason != ResumeReason) ||
		options.WorkspaceClaim == nil || options.WorkspaceClaim.RunID != fork.SourceRunID {
		return nil, fault("epic_binding_conflict", "the continuation must take over the current task's workspace")
	}
	binding, err := e.EpicContinuationBinding(ctx, fork.SourceRunID, fork.SourceRunVersion, options.LaunchHost, options.ChatURL, workflow)
	if err != nil {
		return nil, err
	}
	reviewed := options.EpicContinuation
	if binding == nil || *binding != reviewed.Binding || !validEpicProtocolValue("Digest", reviewed.Replay.Fingerprint) || !json.Valid(reviewed.Replay.Response) {
		return nil, fault("epic_binding_conflict", "the reviewed continuation must still match the current task and chat")
	}
	return e.epicContinuationWrites(*binding, fork.SourceRunID, runID, options.ChatURL)
}

func (e *Engine) epicContinuationWrites(binding EpicRunBinding, sourceRunID, runID, chatURL string) ([]local.AuthorityMutation, error) {
	link, err := canonical(epicRunLink{SchemaVersion: epicRunLinkVersion, OrchestratorID: binding.OrchestratorID,
		TaskID: binding.TaskID, ChatID: binding.ChatID, Host: binding.Host, SourceRunID: sourceRunID})
	if err != nil {
		return nil, err
	}
	return []local.AuthorityMutation{
		{Key: epicKey(binding.OrchestratorID), Transform: func(snapshot local.AuthoritySnapshot) (json.RawMessage, error) {
			epic, err := e.decodeEpic(snapshot)
			if err != nil {
				return nil, err
			}
			task := epic.Tasks[binding.TaskID]
			if err := checkEpicBindingTask(epic, task, sourceRunID); err != nil {
				return nil, err
			}
			if epic.Plan.Host != binding.Host || task.Chat.ID != binding.ChatID || task.Chat.URL != chatURL {
				return nil, local.Reject("epic_binding_conflict", "the bound chat changed before continuation was accepted")
			}
			task.RunHistory = append(task.RunHistory, task.RunID)
			task.RunID = runID
			task.Chat.Status = "waiting_capacity"
			if epic.SchemaVersion == EpicStateVersion {
				epic.SchemaVersion, epic.Parallelism = EpicStateVersionV2, epic.Plan.Parallelism
			}
			return canonical(epic)
		}},
		{Key: epicRunLinkKey(runID), Transform: func(snapshot local.AuthoritySnapshot) (json.RawMessage, error) {
			if err := requireUnboundEpicRun(snapshot); err != nil {
				return nil, err
			}
			return link, nil
		}},
	}, nil
}

func (e *Engine) admitEpicContinuation(ctx context.Context, binding EpicRunBinding, run Run) (bool, error) {
	epic, snapshot, err := e.readEpic(ctx, binding.OrchestratorID)
	if err != nil {
		return false, err
	}
	task := epic.Tasks[binding.TaskID]
	if task == nil || task.RunID != run.ID || task.Chat == nil || task.Chat.Status != "waiting_capacity" || run.terminal() || run.CancelRequested {
		return true, nil
	}
	if epic.Status != "active" {
		return false, nil
	}
	facts, pins, err := e.epicFacts(ctx, epic)
	if err != nil || !epic.hasCapacity(facts) {
		return false, err
	}
	command, err := e.epicAuthorityCommand(ctx, binding.OrchestratorID,
		derivedID("epic-admit-continuation", run.ID, strconv.FormatInt(snapshot.Version, 10), newID("observation")), "admit-continuation", run.ID)
	if err != nil {
		return false, err
	}
	command.ExpectedVersion, command.RunPins = &snapshot.Version, pins
	result, err := e.applyEpic(ctx, command, func(current *Epic) (any, error) {
		task := current.Tasks[binding.TaskID]
		task.Chat.Status = "ready"
		return task.RunID, nil
	})
	if err != nil {
		return false, err
	}
	if rejected := result.Receipt.Rejection; rejected != nil {
		if epicControlRefused(rejected, "version_conflict", "runs_changed") {
			return false, nil
		}
		return false, rejected
	}
	return true, nil
}
