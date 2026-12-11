package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/local"
)

type EpicRunBinding struct {
	OrchestratorID string `json:"orchestrator_run_id"`
	TaskID         string `json:"task_id"`
	ChatID         string `json:"chat_id"`
	Launch         string `json:"launch"`
	Host           string `json:"host"`
	ReviewDigest   string `json:"review_digest"`
	CommandDigest  string `json:"command_digest"`
}

type EpicLaunchInputs struct {
	Definition EpicTaskDefinition
	Values     map[string]json.RawMessage
	Refs       map[string]ArtifactRef
}

func epicRunKey(runID string) string { return epicAuthorityKey("epic_run", runID) }

func (e *Engine) EpicLaunchInputs(ctx context.Context, binding EpicRunBinding) (EpicLaunchInputs, error) {
	epic, _, err := e.readEpic(ctx, binding.OrchestratorID)
	if err != nil {
		return EpicLaunchInputs{}, err
	}
	task, ok := epic.definition(binding.TaskID)
	if !ok || epic.Plan.Host != binding.Host || !slices.Contains(task.Launches, binding.Launch) {
		return EpicLaunchInputs{}, fault("epic_launch_incompatible", "launch or host is outside the approved task definition")
	}
	state := epic.Tasks[binding.TaskID]
	if epic.Status != "active" || len(epic.blockers(task)) != 0 || state.ClosedReason != "" || state.WaitReason != "" ||
		state.Chat == nil || state.Chat.Status != "ready" || state.Chat.ID != binding.ChatID || state.RunID != "" || state.Launch != nil {
		return EpicLaunchInputs{}, fault("epic_task_not_ready", "task has no available chat launch or needs reconciliation")
	}
	inputs := EpicLaunchInputs{Definition: task, Values: map[string]json.RawMessage{}, Refs: map[string]ArtifactRef{}}
	for name, input := range task.Inputs {
		if input.Dependency != "" {
			inputs.Refs[name] = epic.Tasks[input.Dependency].Confirmation.Result
		} else {
			inputs.Values[name] = input.Value
		}
	}
	return inputs, nil
}

func CheckEpicWorkflow(definition EpicTaskDefinition, workflow flow.WorkflowRevision) error {
	output, ok := workflow.Outputs[definition.Result.Output]
	if !ok || output.SchemaRef == nil || *output.SchemaRef != definition.Result.Schema ||
		!slices.Contains(output.RequiredFor, "succeeded") {
		return fault("epic_launch_incompatible", "selected Workflow must require the declared typed result on success")
	}
	return nil
}

func (e *Engine) ReserveEpicLaunch(ctx context.Context, commandID string, binding EpicRunBinding) error {
	if !validEpicProtocolValue("Digest", binding.ReviewDigest) || !validEpicProtocolValue("Digest", binding.CommandDigest) {
		return fault("epic_command_invalid", "epic launches require a reviewed launch digest")
	}
	cmd, err := e.epicAuthorityCommand(ctx, binding.OrchestratorID, derivedID("epic-start", commandID), "reserve-launch",
		map[string]any{"command_id": commandID, "binding": binding})
	if err != nil {
		return err
	}
	if _, err := e.EpicLaunchInputs(ctx, binding); err != nil {
		return err
	}
	cmd.AbsentCommandID = commandID
	epic, snapshot, err := e.readEpic(ctx, binding.OrchestratorID)
	if err != nil {
		return err
	}
	if epic.SchemaVersion == EpicStateVersion {
		// Legacy snapshots could mark a reconciled chat ready without a free slot.
		facts, pins, err := e.epicFacts(ctx, epic)
		if err != nil {
			return err
		}
		if epic.occupiedSlots(facts) > epic.parallelism() {
			return fault("epic_capacity_unavailable", "the epic has no free task slot")
		}
		cmd.ExpectedVersion, cmd.RunPins = &snapshot.Version, pins
	}
	result, err := e.applyEpic(ctx, cmd, func(epic *Epic) (any, error) {
		// The ready chat already holds its task slot, even if the limit dropped.
		task := epic.Tasks[binding.TaskID]
		definition, ok := epic.definition(binding.TaskID)
		if !ok || epic.Status != "active" || len(epic.blockers(definition)) != 0 ||
			task.Chat == nil || task.Chat.Status != "ready" || task.Chat.ID != binding.ChatID || task.RunID != "" || task.Launch != nil ||
			task.ClosedReason != "" || task.WaitReason != "" {
			return nil, local.Reject("epic_task_not_ready", "launch requires an available ready task and chat")
		}
		task.Launch = &EpicLaunch{CommandID: commandID, CommandDigest: binding.CommandDigest, Launch: binding.Launch,
			RunID: e.IntendedRunID(commandID), ReviewDigest: binding.ReviewDigest}
		return task.Launch, nil
	})
	if err != nil {
		return err
	}
	if result.Receipt.Rejection != nil {
		return result.Receipt.Rejection
	}
	if result.Duplicate {
		return fault("epic_launch_reconcile", "a dispatcher already reserved this reviewed launch")
	}
	return nil
}

func (e *Engine) EpicRunBinding(ctx context.Context, runID string) (*EpicRunBinding, error) {
	snapshot, err := e.Store.ReadAuthority(ctx, epicRunKey(runID))
	if errors.Is(err, local.ErrNotFound) {
		link, err := e.epicLinkedRun(ctx, runID)
		if link == nil || err != nil {
			return nil, err
		}
		return &EpicRunBinding{OrchestratorID: link.OrchestratorID, TaskID: link.TaskID, ChatID: link.ChatID, Host: link.Host}, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeEpicRunBinding(snapshot)
}

func decodeEpicRunBinding(snapshot local.AuthoritySnapshot) (*EpicRunBinding, error) {
	var binding EpicRunBinding
	if json.Unmarshal(snapshot.Data, &binding) != nil || !validEpicID(binding.OrchestratorID) ||
		!validEpicID(binding.TaskID) || !validEpicID(binding.ChatID) || !validEpicID(binding.Host) || !validEpicID(binding.Launch) ||
		!validEpicProtocolValue("Digest", binding.CommandDigest) {
		return nil, local.ErrIntegrity
	}
	return &binding, nil
}

func (e *Engine) epicAdmissionWrites(binding EpicRunBinding, commandID, runID string) []local.AuthorityMutation {
	return []local.AuthorityMutation{
		{Key: epicKey(binding.OrchestratorID), Transform: func(snapshot local.AuthoritySnapshot) (json.RawMessage, error) {
			epic, err := e.decodeEpic(snapshot)
			if err != nil {
				return nil, err
			}
			task := epic.Tasks[binding.TaskID]
			if task == nil || epic.Status != "active" || epic.Plan.Host != binding.Host || task.Launch == nil ||
				task.Launch.CommandID != commandID || task.Launch.CommandDigest != binding.CommandDigest || task.Launch.RunID != runID || task.Launch.Launch != binding.Launch ||
				task.Launch.ReviewDigest != binding.ReviewDigest || task.RunID != "" || task.Chat == nil || task.Chat.ID != binding.ChatID {
				return nil, local.Reject("epic_launch_reconcile", "the exact reviewed reservation must still own this task")
			}
			task.RunID, task.Launch = runID, nil
			return canonical(epic)
		}},
		{Key: epicRunKey(runID), Transform: func(snapshot local.AuthoritySnapshot) (json.RawMessage, error) {
			if snapshot.Version != 0 {
				return nil, local.Reject("epic_launch_reconcile", "Run already belongs to a task")
			}
			return canonical(binding)
		}},
	}
}

func (e *Engine) ValidateEpicLaunchWorkflow(ctx context.Context, binding EpicRunBinding, workflow flow.WorkflowRevision) error {
	epic, _, err := e.readEpic(ctx, binding.OrchestratorID)
	if err != nil {
		return err
	}
	definition, ok := epic.definition(binding.TaskID)
	if !ok || !slices.Contains(definition.Launches, binding.Launch) || epic.Plan.Host != binding.Host {
		return fault("epic_launch_incompatible", "launch or host is outside the approved task definition")
	}
	return CheckEpicWorkflow(definition, workflow)
}
