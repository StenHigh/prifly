package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/stenhigh/prifly/internal/local"
)

const EpicResourceWaitVersion = "epic-resource-wait/1"

type EpicResourceWait struct {
	SchemaVersion string         `json:"schema_version"`
	RunID         string         `json:"run_id"`
	ActivationID  string         `json:"stage_activation_id"`
	Resources     []EpicResource `json:"resources"`
}

type EpicResource struct {
	Name  string `json:"name"`
	Limit int64  `json:"limit"`
}

type epicDriveKey struct{}

type epicResumeVersionKey struct{}

func epicResourceWaitKey(id string) string { return epicAuthorityKey("epic_resource", id) }

func (e *Engine) recordEpicResourceWait(ctx context.Context, run Run, version int64, activation string) error {
	claims := run.resourcesFor(activation)
	if len(claims) == 0 {
		return local.ErrIntegrity
	}
	wait := EpicResourceWait{SchemaVersion: EpicResourceWaitVersion, RunID: run.ID, ActivationID: activation,
		Resources: make([]EpicResource, 0, len(claims))}
	for _, claim := range claims {
		wait.Resources = append(wait.Resources, EpicResource(claim))
	}
	data, err := canonical(wait)
	if err != nil {
		return err
	}
	result, err := e.Store.ApplyAuthority(ctx, local.AuthorityCommand{
		ID: derivedID("epic-resource", run.ID, activation, strconv.FormatInt(version, 10)), Actor: e.owner,
		Key: epicResourceWaitKey(run.ID), Payload: data, RunPins: []local.RunPin{{ID: run.ID, Version: version}},
	}, func(local.AuthoritySnapshot) (local.AuthorityChange, error) {
		return local.AuthorityChange{Data: data, Result: data}, nil
	})
	if err != nil {
		return err
	}
	if result.Receipt.Rejection != nil {
		return result.Receipt.Rejection
	}
	return nil
}

func (e *Engine) findEpicResourceWait(ctx context.Context, run Run) (*EpicResourceWait, error) {
	if run.terminal() || len(run.StageResources) == 0 {
		return nil, nil
	}
	snapshot, err := e.Store.ReadAuthority(ctx, epicResourceWaitKey(run.ID))
	if errors.Is(err, local.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var wait EpicResourceWait
	if json.Unmarshal(snapshot.Data, &wait) != nil || wait.SchemaVersion != EpicResourceWaitVersion || wait.RunID != run.ID {
		return nil, local.ErrIntegrity
	}
	activation := run.Activations[wait.ActivationID]
	if activation == nil || activation.Status != "ready" || activation.Kind != "step" {
		return nil, nil
	}
	return &wait, nil
}

func (e *Engine) epicResourceReady(ctx context.Context, wait *EpicResourceWait) (bool, error) {
	if wait == nil {
		return true, nil
	}
	held, err := e.HeldResources(ctx)
	if err != nil {
		return false, err
	}
	for _, resource := range wait.Resources {
		if int64(len(held[resource.Name])) >= resource.Limit {
			return false, nil
		}
	}
	return true, nil
}

func (e *Engine) epicDriveGuard(binding EpicRunBinding, runID string, resumeVersion int64) local.AuthorityGuard {
	return local.AuthorityGuard{Key: epicKey(binding.OrchestratorID), Check: func(snapshot local.AuthoritySnapshot) error {
		epic, err := e.decodeEpic(snapshot)
		if err != nil {
			return err
		}
		task := epic.Tasks[binding.TaskID]
		if task == nil || task.RunID != runID {
			return local.Reject("epic_state_conflict", "the Run no longer executes the current task")
		}
		if epic.Status != "active" {
			return local.Reject("epic_admission_closed", "the epic is paused or stopping")
		}
		if resumeVersion != 0 && snapshot.Version != resumeVersion {
			return local.Reject("epic_admission_closed", "the epic changed while checking room to resume")
		}
		return nil
	}}
}

func epicDriveGrantsWork(eventType string, payload any) bool {
	switch eventType {
	case "attempt.admitted", "check.admitted":
		return true
	case "attempt.observed":
		values, ok := payload.(map[string]any)
		return ok && values["session_transition"] == "resumed"
	}
	return false
}
