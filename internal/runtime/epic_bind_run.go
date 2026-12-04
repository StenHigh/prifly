package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/stenhigh/prifly/internal/local"
)

const EpicBindRunVersion = "epic-command/2"
const EpicBindRunAction = "bind-run"

type EpicBindRunCommand struct {
	SchemaVersion   string `json:"schema_version"`
	OrchestratorID  string `json:"orchestrator_run_id"`
	CommandID       string `json:"command_id"`
	Action          string `json:"action"`
	TaskID          string `json:"task_id"`
	ExpectedVersion int64  `json:"expected_version"`
	SourceRunID     string `json:"source_run_id"`
	TargetRunID     string `json:"target_run_id"`
}

const epicRunLinkVersion = "epic-run-link/1"

// This record links a continuation to its task. An initial reviewed launch
// keeps its own binding with the reserved launch identity.
type epicRunLink struct {
	SchemaVersion  string `json:"schema_version"`
	OrchestratorID string `json:"orchestrator_run_id"`
	TaskID         string `json:"task_id"`
	ChatID         string `json:"chat_id"`
	Host           string `json:"host"`
	SourceRunID    string `json:"source_run_id"`
}

func epicRunLinkKey(runID string) string { return epicAuthorityKey("epic_run_link", runID) }

func (e *Engine) epicLinkedRun(ctx context.Context, runID string) (*epicRunLink, error) {
	snapshot, err := e.Store.ReadAuthority(ctx, epicRunLinkKey(runID))
	if errors.Is(err, local.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var link epicRunLink
	if json.Unmarshal(snapshot.Data, &link) != nil || link.SchemaVersion != epicRunLinkVersion ||
		!validEpicID(link.OrchestratorID) || !validEpicID(link.TaskID) || !validEpicID(link.ChatID) ||
		!validEpicID(link.Host) || !validEpicID(link.SourceRunID) || link.SourceRunID == runID {
		return nil, local.ErrIntegrity
	}
	return &link, nil
}

func (e *Engine) BindEpicRun(ctx context.Context, request EpicBindRunCommand) (local.AuthorityApplyResult, error) {
	if request.SchemaVersion != EpicBindRunVersion || request.Action != EpicBindRunAction || request.ExpectedVersion < 1 ||
		!validEpicID(request.TaskID) || !validEpicID(request.SourceRunID) || !validEpicID(request.TargetRunID) {
		return local.AuthorityApplyResult{}, fault("epic_command_invalid", "bind-run requires an epic version and valid task and Run identities")
	}
	command, err := e.epicAuthorityCommand(ctx, request.OrchestratorID, request.CommandID, request.Action, request)
	if err != nil {
		return local.AuthorityApplyResult{}, err
	}
	command.ExpectedVersion = &request.ExpectedVersion
	if result, exists, err := e.epicReplay(ctx, command); exists || err != nil {
		return result, err
	}
	result, err := e.bindEpicRun(ctx, request, command)
	if err != nil {
		// A duplicate can commit after the initial receipt lookup but before
		// this caller checks the source and the expected epic version.
		if replay, exists, replayErr := e.epicReplay(ctx, command); exists || replayErr != nil {
			return replay, replayErr
		}
	}
	return result, err
}

func (e *Engine) bindEpicRun(ctx context.Context, request EpicBindRunCommand, command local.AuthorityCommand) (local.AuthorityApplyResult, error) {
	if request.SourceRunID == request.TargetRunID {
		return local.AuthorityApplyResult{}, fault("epic_command_invalid", "bind-run requires distinct source and target Runs")
	}
	epic, snapshot, err := e.readEpic(ctx, request.OrchestratorID)
	if err != nil {
		return local.AuthorityApplyResult{}, err
	}
	if snapshot.Version != request.ExpectedVersion {
		return local.AuthorityApplyResult{}, fault("epic_version_conflict", "read the current epic before binding a Run")
	}
	task := epic.Tasks[request.TaskID]
	if err := checkEpicBindingTask(epic, task, request.SourceRunID); err != nil {
		return local.AuthorityApplyResult{}, err
	}
	definition, _ := epic.definition(request.TaskID)
	target, err := e.epicBindingChain(ctx, request, &command)
	if err != nil {
		return local.AuthorityApplyResult{}, err
	}
	if err := e.checkEpicBindingOutput(target, definition); err != nil {
		return local.AuthorityApplyResult{}, err
	}
	link, err := canonical(epicRunLink{SchemaVersion: epicRunLinkVersion, OrchestratorID: request.OrchestratorID,
		TaskID: request.TaskID, ChatID: task.Chat.ID, Host: epic.Plan.Host, SourceRunID: request.SourceRunID})
	if err != nil {
		return local.AuthorityApplyResult{}, err
	}
	command.AuthorityMutations = []local.AuthorityMutation{{
		Key: epicRunLinkKey(request.TargetRunID), Transform: func(current local.AuthoritySnapshot) (json.RawMessage, error) {
			if current.Version != 0 {
				return nil, local.Reject("epic_binding_conflict", "the selected Run already belongs to an epic task")
			}
			return link, nil
		},
	}}
	return e.applyEpic(ctx, command, func(current *Epic) (any, error) {
		task := current.Tasks[request.TaskID]
		if err := checkEpicBindingTask(*current, task, request.SourceRunID); err != nil {
			return nil, err
		}
		task.RunHistory = append(task.RunHistory, task.RunID)
		task.RunID = request.TargetRunID
		task.Chat.Status = "ready"
		return task, nil
	})
}

func checkEpicBindingTask(epic Epic, task *EpicTaskState, sourceID string) error {
	if task == nil {
		return local.Reject("epic_task_unknown", "task is not in the approved graph")
	}
	if epic.Status != "active" || task.RunID != sourceID || task.Confirmation != nil || task.ClosedReason != "" ||
		task.WaitReason != "" || task.Launch != nil || task.Chat == nil ||
		(task.Chat.Status != "ready" && task.Chat.Status != "waiting_capacity") {
		return local.Reject("epic_binding_conflict", "the named Run must still belong to an active task with an available chat")
	}
	return nil
}

func checkEpicBindingSettlement(run Run) error {
	if !run.terminal() || recoverySourceUnsettled(run) {
		return local.Reject("epic_binding_unsettled", "a Run in the binding chain still has work or an unresolved outcome")
	}
	return nil
}

func epicBindingSource(run Run) (*ForkProvenance, error) {
	fork := run.Fork
	if fork != nil && validEpicID(fork.SourceRunID) && fork.SourceRunID != run.ID && fork.SourceRunVersion > 0 {
		switch fork.Reason {
		case ContinuationReason:
			// Ordinary forks accept an owner-written reason. Only project
			// continuation saves it in a continuation-capable state.
			if isContinuationState(run.SchemaVersion) && run.Recovery == nil {
				return fork, nil
			}
		case ResumeReason, RecoveryReason:
			if isRecoveryState(run.SchemaVersion) && run.Recovery != nil &&
				run.Recovery.SourceRunID == fork.SourceRunID && run.Recovery.SourceRunVersion == fork.SourceRunVersion {
				return fork, nil
			}
		}
	}
	return nil, local.Reject("epic_binding_unrelated", "the selected Run must descend from the current Run through recorded project continuation")
}

func (e *Engine) epicBindingChain(ctx context.Context, request EpicBindRunCommand, command *local.AuthorityCommand) (Run, error) {
	var target Run
	expectedVersion := int64(0)
	id := request.TargetRunID
	for hop := 0; hop <= continuationChainLimit; hop++ {
		if slices.ContainsFunc(command.RunPins, func(pin local.RunPin) bool { return pin.ID == id }) {
			break
		}
		run, view, err := e.load(ctx, id)
		if errors.Is(err, local.ErrNotFound) {
			return Run{}, local.Reject("epic_binding_unrelated", "a Run in the recorded continuation chain is unavailable")
		}
		if err != nil {
			return Run{}, err
		}
		if err := checkEpicBindingSettlement(run); err != nil {
			return Run{}, err
		}
		if expectedVersion != 0 && view.Snapshot.Version != expectedVersion {
			return Run{}, local.Reject("epic_binding_unrelated", "a recorded source version differs from the available Run")
		}
		command.RunPins = append(command.RunPins, local.RunPin{ID: id, Version: view.Snapshot.Version})
		binding, err := e.EpicRunBinding(ctx, id)
		if err != nil {
			return Run{}, err
		}
		if binding != nil && (hop == 0 || binding.OrchestratorID != request.OrchestratorID || binding.TaskID != request.TaskID) {
			return Run{}, local.Reject("epic_binding_conflict", "a Run in the chain belongs to another binding")
		}
		if binding == nil {
			command.AuthorityGuards = append(command.AuthorityGuards,
				local.AuthorityGuard{Key: epicRunKey(id), Check: requireUnboundEpicRun},
				local.AuthorityGuard{Key: epicRunLinkKey(id), Check: requireUnboundEpicRun})
		}
		if hop == 0 {
			if run.Outcome == nil || *run.Outcome != "succeeded" {
				return Run{}, local.Reject("epic_binding_incompatible", "the selected Run must have succeeded")
			}
			target = run
		}
		if id == request.SourceRunID {
			if binding == nil || run.Outcome != nil && *run.Outcome == "succeeded" {
				return Run{}, local.Reject("epic_binding_conflict", "the source must be the task's bound Run waiting for retry")
			}
			return target, nil
		}
		fork, err := epicBindingSource(run)
		if err != nil {
			return Run{}, err
		}
		id, expectedVersion = fork.SourceRunID, fork.SourceRunVersion
	}
	return Run{}, local.Reject("epic_binding_unrelated", "the recorded continuation chain is cyclic or too deep")
}

func requireUnboundEpicRun(current local.AuthoritySnapshot) error {
	if current.Version != 0 {
		return local.Reject("epic_binding_conflict", "a Run in the chain was bound while the command was prepared")
	}
	return nil
}

func (e *Engine) checkEpicBindingOutput(run Run, definition EpicTaskDefinition) error {
	plan, err := run.plan()
	if err != nil {
		return err
	}
	if err := CheckEpicWorkflow(definition, plan.Workflow); err != nil {
		return local.Reject("epic_binding_incompatible", "the selected Workflow must require the task's exact typed output on success")
	}
	ref := run.Outputs[definition.Result.Output]
	if ref.ArtifactID == "" {
		return local.Reject("epic_binding_incompatible", "the selected Run has no accepted artifact at the task's declared output")
	}
	artifact, _, err := e.Artifact(ref)
	if err != nil {
		return local.Reject("epic_binding_incompatible", "the selected Run's accepted output revision cannot be read")
	}
	if artifact.SchemaRef == nil || *artifact.SchemaRef != definition.Result.Schema {
		return local.Reject("epic_binding_incompatible", "the accepted output revision has a different schema")
	}
	return nil
}
