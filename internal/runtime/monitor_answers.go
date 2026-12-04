package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/local"
)

// ValidRunChatURL is shared by admission and the reader of older epic records.
func ValidRunChatURL(raw string) bool {
	if len(raw) == 0 || len(raw) > 4096 || strings.Contains(raw, "\\") || strings.IndexFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	return u.Scheme == "codex" && u.Host == "threads" && u.RawQuery == "" && u.Fragment == "" && validEpicID(strings.TrimPrefix(u.EscapedPath(), "/")) && u.Path != "/." && u.Path != "/.."
}

func (e *Engine) boundRunChat(ctx context.Context, binding *EpicRunBinding) (string, error) {
	epic, _, err := e.readEpic(ctx, binding.OrchestratorID)
	if err != nil {
		return "", err
	}
	task := epic.Tasks[binding.TaskID]
	if task == nil || epic.Plan.Host != binding.Host {
		return "", nil
	}
	if chat := task.Chat; chat != nil && chat.ID == binding.ChatID && ValidRunChatURL(chat.URL) {
		return chat.URL, nil
	}
	for _, chat := range task.ChatHistory {
		if chat.ID == binding.ChatID && ValidRunChatURL(chat.URL) {
			return chat.URL, nil
		}
	}
	return "", nil
}

func (e *Engine) monitorChat(ctx context.Context, view *MonitorRunView, live bool) error {
	run := &view.Run
	binding, err := e.EpicRunBinding(ctx, run.ID)
	if err != nil {
		return err
	}
	view.EpicTask = binding != nil
	events, _, err := e.Store.ReadEventsOfType(ctx, run.ID, "run.created", 0, view.EventSequence, 1)
	if err != nil {
		return err
	}
	if len(events) != 0 {
		var created struct {
			ChatURL    string `json:"chat_url"`
			LaunchHost string `json:"launch_host"`
		}
		if json.Unmarshal(events[0].Data, &created) != nil || created.ChatURL != "" && !ValidRunChatURL(created.ChatURL) {
			return local.ErrIntegrity
		}
		view.ChatURL = created.ChatURL
		view.LaunchHost = created.LaunchHost
	}
	if view.LaunchHost == "" && binding != nil {
		view.LaunchHost = binding.Host
	}
	if view.ChatURL == "" && binding != nil {
		// Older epic Runs already pinned their launch chat ID.
		view.ChatURL, err = e.boundRunChat(ctx, binding)
		if errors.Is(err, local.ErrNotFound) {
			err = nil
		}
		if err != nil {
			return err
		}
	}
	if live && run.PendingDecision != nil {
		view.PendingRequestDigest, err = DecisionRequestDigest(*run.PendingDecision)
		if err == nil && binding != nil {
			var delivery *MonitorAnswerDelivery
			delivery, err = e.pendingMonitorAnswer(ctx, run.ID, view.PendingRequestDigest, view.RunVersion)
			view.AnswerQueued = delivery != nil
		}
	}
	return err
}

// MonitorAnswerDelivery accompanies read-answer only. It authorizes one
// message in an exact chat. The adapter still supplies a real message receipt.
type MonitorAnswerDelivery struct {
	Decision  DecisionAnswer `json:"decision"`
	ChatID    string         `json:"chat_id"`
	Answerers []string       `json:"answerers"`
}

func monitorAnswerKey(runID string) string { return epicAuthorityKey("monitor_answer", runID) }

func (e *Engine) pendingMonitorAnswer(ctx context.Context, runID, digest string, version int64) (*MonitorAnswerDelivery, error) {
	record, err := e.Store.ReadAuthority(ctx, monitorAnswerKey(runID))
	if errors.Is(err, local.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var delivery MonitorAnswerDelivery
	if json.Unmarshal(record.Data, &delivery) != nil || delivery.Decision.RunID != runID {
		return nil, local.ErrIntegrity
	}
	if delivery.Decision.RequestDigest != digest || delivery.Decision.ExpectedRunVersion != version {
		return nil, nil
	}
	return &delivery, nil
}

// EpicMonitorAnswer qualifies the queued answer against current authority state.
func (e *Engine) EpicMonitorAnswer(ctx context.Context, task EpicTaskView) (*MonitorAnswerDelivery, error) {
	if task.Pending == nil || task.State.Chat == nil || task.State.Chat.Status != "ready" {
		return nil, nil
	}
	delivery, err := e.pendingMonitorAnswer(ctx, task.State.RunID, task.PendingDigest, task.RunVersion)
	if err != nil || delivery == nil || delivery.ChatID != task.State.Chat.ID {
		return nil, err
	}
	binding, err := e.EpicRunBinding(ctx, delivery.Decision.RunID)
	if err != nil || binding == nil || binding.ChatID != delivery.ChatID {
		return nil, err
	}
	epic, _, err := e.readEpic(ctx, binding.OrchestratorID)
	if err != nil || !epic.acceptsAnswerFrom(binding.TaskID, delivery.Decision.RunID, delivery.ChatID) {
		return nil, err
	}
	run, view, err := e.load(ctx, delivery.Decision.RunID)
	if errors.Is(err, local.ErrNotFound) {
		return nil, nil
	}
	if err != nil || view.Snapshot.Version != delivery.Decision.ExpectedRunVersion {
		return nil, err
	}
	if _, _, err := pendingAnswerTarget(&run, delivery.Decision, delivery.Decision.Value, e.clock.now()); err != nil {
		problem, _ := ProblemFor(err)
		switch problem.Code {
		case "decision_not_pending", "decision_conflict", "decision_wait_expired", "deadline_clock_unqualified":
			return nil, nil
		default:
			return nil, err
		}
	}
	return delivery, nil
}

// SubmitMonitorAnswer returns queued only for an epic. Only AnswerEpic,
// after the chat host has read back the message, can accept that decision.
func (e *Engine) SubmitMonitorAnswer(ctx context.Context, answer DecisionAnswer, choiceID string) (queued bool, err error) {
	if err := e.MonitorAccess(ctx); err != nil {
		return false, err
	}
	if choiceID != "" {
		run, _, err := e.load(ctx, answer.RunID)
		if err != nil {
			return false, err
		}
		def, ok := decisionDefinition(run.DecisionCatalog, answer.DecisionID)
		if !ok || len(answer.Value) != 0 {
			return false, fault("invalid_decision_answer", "unknown question or ambiguous choice")
		}
		for _, choice := range def.Choices {
			if choice.ID == choiceID {
				answer.Value = choice.Value
				break
			}
		}
		if len(answer.Value) == 0 {
			return false, fault("invalid_decision_answer", "unknown choice")
		}
	}
	binding, err := e.EpicRunBinding(ctx, answer.RunID)
	if err != nil {
		return false, err
	}
	if binding == nil {
		result, err := e.AnswerDecision(ctx, answer)
		if err == nil && result.Receipt.Rejection != nil {
			err = result.Receipt.Rejection
		}
		return false, err
	}
	if e.ReadOnly {
		return false, local.ErrReadOnly
	}
	run, view, err := e.load(ctx, answer.RunID)
	if err != nil {
		return false, err
	}
	if answer.SchemaVersion != DecisionAnswerVersion || view.Snapshot.Version != answer.ExpectedRunVersion {
		return false, fault("decision_conflict", "refresh the current question")
	}
	answer.Value, err = flow.Canonical(answer.Value)
	if err != nil {
		return false, fault("invalid_decision_answer", "the value is not valid JSON")
	}
	if _, _, err := pendingAnswerTarget(&run, answer, answer.Value, e.clock.now()); err != nil {
		return false, err
	}
	epic, snapshot, err := e.readEpic(ctx, binding.OrchestratorID)
	if err != nil {
		return false, err
	}
	if !epic.acceptsAnswerFrom(binding.TaskID, run.ID, binding.ChatID) {
		return false, fault("epic_answer_conflict", "the chat no longer owns this question")
	}
	delivery := MonitorAnswerDelivery{Decision: answer, ChatID: binding.ChatID, Answerers: epic.Plan.Answerers}
	data, err := canonical(delivery)
	if err != nil {
		return false, err
	}
	// One stable command identity per displayed question version. A second
	// value conflicts; the same bytes replay the original enqueue receipt.
	id := derivedID("monitor-answer", run.ID, answer.RequestDigest, strconv.FormatInt(answer.ExpectedRunVersion, 10))
	cmd, err := e.epicAuthorityCommand(ctx, binding.OrchestratorID, id, "queue-monitor-answer", delivery)
	if err != nil {
		return false, err
	}
	cmd.Key = monitorAnswerKey(run.ID)
	cmd.RunPins = []local.RunPin{{ID: run.ID, Version: answer.ExpectedRunVersion}}
	cmd.AuthorityGuards = append(cmd.AuthorityGuards, local.AuthorityGuard{Key: snapshot.Key, Check: func(current local.AuthoritySnapshot) error {
		latest, err := e.decodeEpic(current)
		if err != nil {
			return err
		}
		if !latest.acceptsAnswerFrom(binding.TaskID, run.ID, binding.ChatID) {
			return local.Reject("epic_answer_conflict", "the task changed before queueing")
		}
		return nil
	}})
	result, err := e.Store.ApplyAuthority(ctx, cmd, func(local.AuthoritySnapshot) (local.AuthorityChange, error) {
		return local.AuthorityChange{Data: data, Result: json.RawMessage(`{"queued":true}`)}, nil
	})
	if err == nil && result.Receipt.Rejection != nil {
		err = result.Receipt.Rejection
	}
	return err == nil, err
}
