package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/stenhigh/prifly/internal/local"
)

const EpicAnswerVersion = "epic-answer/1"

type EpicAnswer struct {
	SchemaVersion  string         `json:"schema_version"`
	OrchestratorID string         `json:"orchestrator_run_id"`
	TaskID         string         `json:"task_id"`
	Host           string         `json:"host"`
	ChatID         string         `json:"chat_id"`
	Participant    string         `json:"participant"`
	MessageID      string         `json:"message_id"`
	Decision       DecisionAnswer `json:"decision"`
}

type epicAnswerRecord struct {
	CommandID string `json:"command_id"`
	Digest    string `json:"digest"`
}

func (e *Engine) AnswerEpic(ctx context.Context, answer EpicAnswer) (local.ApplyResult, error) {
	if answer.SchemaVersion != EpicAnswerVersion || !validEpicID(answer.ChatID) ||
		!validEpicID(answer.MessageID) || !validEpicID(answer.Participant) {
		return local.ApplyResult{}, fault("epic_answer_invalid", "a versioned answer must name its participant, chat and message")
	}
	epic, _, err := e.readEpic(ctx, answer.OrchestratorID)
	if err != nil {
		return local.ApplyResult{}, err
	}
	task := epic.Tasks[answer.TaskID]
	if !slices.Contains(epic.Plan.Answerers, answer.Participant) || answer.Host != epic.Plan.Host ||
		task == nil || task.Chat == nil || task.Chat.ID != answer.ChatID || task.Chat.Status != "ready" {
		return local.ApplyResult{}, fault("epic_answer_denied", "message is not from an allowed participant of the bound chat")
	}
	raw, err := canonical(answer)
	if err != nil {
		return local.ApplyResult{}, err
	}
	digest := rawDigest(raw)
	key := epicAuthorityKey("epic_answer", answer.ChatID+"\x00"+answer.MessageID)
	commandID := derivedID("epic-decision", key)
	saved, err := e.Store.ReadAuthority(ctx, key)
	if err == nil {
		var record epicAnswerRecord
		if json.Unmarshal(saved.Data, &record) != nil {
			return local.ApplyResult{}, local.ErrIntegrity
		}
		if record.Digest != digest {
			return local.ApplyResult{}, fault("epic_answer_conflict", "message was already applied to a different request")
		}
		receipt, err := e.Receipt(ctx, record.CommandID)
		return local.ApplyResult{Receipt: receipt, Duplicate: err == nil}, err
	}
	if !errors.Is(err, local.ErrNotFound) {
		return local.ApplyResult{}, err
	}
	if task.RunID != answer.Decision.RunID || task.RunID == "" || (epic.Status != "active" && epic.Status != "paused") {
		return local.ApplyResult{}, fault("epic_answer_conflict", "message does not address this task's current Run")
	}
	record, err := canonical(epicAnswerRecord{CommandID: commandID, Digest: digest})
	if err != nil {
		return local.ApplyResult{}, err
	}
	guards := []local.AuthorityGuard{{Key: epicKey(answer.OrchestratorID), Check: func(snapshot local.AuthoritySnapshot) error {
		current, err := e.decodeEpic(snapshot)
		if err != nil {
			return err
		}
		if !current.acceptsAnswerFrom(answer.TaskID, answer.Decision.RunID, answer.ChatID) {
			return local.Reject("epic_answer_conflict", "epic changed before the message was recorded")
		}
		return nil
	}}}
	writes := []local.AuthorityMutation{{Key: key, Transform: func(snapshot local.AuthoritySnapshot) (json.RawMessage, error) {
		if snapshot.Version != 0 {
			return nil, local.Reject("epic_answer_conflict", "the message already belongs to an answer")
		}
		return record, nil
	}}}
	return e.answerDecision(ctx, answer.Decision, commandID, answer, guards, writes)
}

func (epic *Epic) acceptsAnswerFrom(taskID, runID, chatID string) bool {
	task := epic.Tasks[taskID]
	return (epic.Status == "active" || epic.Status == "paused") && task != nil && task.RunID == runID &&
		task.Chat != nil && task.Chat.Status == "ready" && task.Chat.ID == chatID
}
