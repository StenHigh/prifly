package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/local"
)

type EpicCommand struct {
	SchemaVersion   string            `json:"schema_version"`
	OrchestratorID  string            `json:"orchestrator_run_id"`
	CommandID       string            `json:"command_id"`
	Action          string            `json:"action"`
	TaskID          string            `json:"task_id,omitempty"`
	ExpectedVersion int64             `json:"expected_version"`
	Reason          string            `json:"reason,omitempty"`
	OperationID     string            `json:"operation_id,omitempty"`
	ChatID          string            `json:"chat_id,omitempty"`
	ChatURL         string            `json:"chat_url,omitempty"`
	Confirmation    *EpicConfirmation `json:"confirmation,omitempty"`
}

type EpicTaskView struct {
	Definition    EpicTaskDefinition `json:"definition"`
	State         EpicTaskState      `json:"state"`
	Status        string             `json:"status"`
	Reason        string             `json:"reason,omitempty"`
	BlockedBy     []string           `json:"blocked_by"`
	RunStatus     string             `json:"run_status,omitempty"`
	RunVersion    int64              `json:"run_version,omitempty"`
	RunOutcome    string             `json:"run_outcome,omitempty"`
	Pending       *DecisionRequest   `json:"pending_decision,omitempty"`
	PendingDigest string             `json:"pending_decision_digest,omitempty"`
	ResourceWait  *EpicResourceWait  `json:"resource_wait,omitempty"`
}

type EpicView struct {
	SchemaVersion  string         `json:"schema_version"`
	AuthorityID    string         `json:"authority_id"`
	ProjectID      string         `json:"project_id"`
	OrchestratorID string         `json:"orchestrator_run_id"`
	Status         string         `json:"status"`
	Version        int64          `json:"version"`
	Cut            int64          `json:"cut"`
	Host           string         `json:"host"`
	Parallelism    int            `json:"parallelism"`
	Tasks          []EpicTaskView `json:"tasks"`
}

type epicRunFact struct {
	run     Run
	version int64
}

func epicKey(runID string) string { return epicAuthorityKey("epic", runID) }

func epicAuthorityKey(kind, identity string) string {
	digest := strings.TrimPrefix(rawDigest([]byte(identity)), "sha256:")
	return kind + ":x" + digest[:31] + ":x" + digest[31:62] + ":x" + digest[62:]
}

func (e *Engine) readEpic(ctx context.Context, runID string) (Epic, local.AuthoritySnapshot, error) {
	if _, err := e.readAccess(ctx); err != nil {
		return Epic{}, local.AuthoritySnapshot{}, err
	}
	snapshot, err := e.Store.ReadAuthority(ctx, epicKey(runID))
	if err != nil {
		return Epic{}, snapshot, err
	}
	epic, err := e.decodeEpic(snapshot)
	return epic, snapshot, err
}

func (e *Engine) decodeEpic(snapshot local.AuthoritySnapshot) (Epic, error) {
	var epic Epic
	if len(snapshot.Data) == 0 {
		return epic, nil
	}
	if json.Unmarshal(snapshot.Data, &epic) != nil ||
		!slices.Contains([]string{EpicStateVersion, EpicStateVersionV2}, epic.SchemaVersion) ||
		epic.AuthorityID != e.Installation.ID || epic.ProjectID != e.Config.ID ||
		epicKey(epic.Plan.OrchestratorRunID) != snapshot.Key || len(epic.Plan.Tasks) != len(epic.Tasks) ||
		!slices.Contains([]string{"active", "paused", "cancelling", "cancelled", "succeeded", "failed"}, epic.Status) {
		return Epic{}, local.ErrIntegrity
	}
	if limit := epic.parallelism(); limit < 1 || limit > len(epic.Plan.Tasks) ||
		epic.SchemaVersion == EpicStateVersion && epic.Parallelism != 0 {
		return Epic{}, local.ErrIntegrity
	}
	for _, task := range epic.Plan.Tasks {
		if epic.Tasks[task.ID] == nil {
			return Epic{}, local.ErrIntegrity
		}
	}
	return epic, nil
}

func (e *Engine) OpenEpic(ctx context.Context, commandID string, plan EpicPlan) (local.AuthorityApplyResult, error) {
	if err := validateEpicPlan(plan); err != nil {
		return local.AuthorityApplyResult{}, err
	}
	cmd, err := e.epicAuthorityCommand(ctx, plan.OrchestratorRunID, commandID, "open", plan)
	if err != nil {
		return local.AuthorityApplyResult{}, err
	}
	if result, exists, err := e.epicReplay(ctx, cmd); exists || err != nil {
		return result, err
	}
	run, view, err := e.load(ctx, plan.OrchestratorRunID)
	if err != nil {
		return local.AuthorityApplyResult{}, err
	}
	if run.AuthorityID != e.Installation.ID || run.ProjectID != e.Config.ID || run.terminal() {
		return local.AuthorityApplyResult{}, fault("epic_orchestrator_invalid", "epic requires a live coordinator Run in this project")
	}
	var completion *WaitRegistration
	for _, wait := range run.Waits {
		if wait.InvocationID == run.RootInvocationID && wait.TargetStageID == plan.CompletionStage && wait.Status == "active" && wait.ExpiresAt == "" {
			completion = wait
			break
		}
	}
	if completion == nil {
		return local.AuthorityApplyResult{}, fault("epic_orchestrator_invalid", "coordinator must be waiting at its declared completion stage")
	}
	compiled, err := run.planFor(run.RootInvocationID)
	if err != nil {
		return local.AuthorityApplyResult{}, err
	}
	_, publication := compiled.PublicationSource(completion.SourceRef)
	if publication || flow.ValidateSchema(compiled.Registry, completion.EventSchemaRef, []byte(`{"status":"succeeded"}`)) != nil ||
		flow.ValidateSchema(compiled.Registry, completion.EventSchemaRef, []byte(`{"status":"failed"}`)) != nil {
		return local.AuthorityApplyResult{}, fault("epic_orchestrator_invalid", "completion wait must accept both epic result payloads")
	}
	for _, event := range run.Inbox {
		if event.RegistrationID == completion.ID && event.Disposition == "held" {
			return local.AuthorityApplyResult{}, fault("epic_orchestrator_invalid", "completion wait already received a signal")
		}
	}
	cmd.RunPins = []local.RunPin{{ID: run.ID, Version: view.Snapshot.Version}}
	return e.applyEpic(ctx, cmd, func(epic *Epic) (any, error) {
		if epic.SchemaVersion != "" {
			return nil, local.Reject("epic_exists", "the coordinator already has an immutable epic graph")
		}
		*epic = newEpic(plan, e.Installation.ID, e.Config.ID)
		return map[string]string{"orchestrator_run_id": run.ID}, nil
	})
}

func (e *Engine) epicAuthorityCommand(ctx context.Context, runID, commandID, action string, payload any) (local.AuthorityCommand, error) {
	if !validEpicID(runID) || !validEpicID(commandID) {
		return local.AuthorityCommand{}, fault("epic_command_invalid", "the coordinator Run and a stable command identity are required")
	}
	control, version, err := e.ensureControl(ctx)
	if err != nil {
		return local.AuthorityCommand{}, err
	}
	if !control.allows(e.owner, "project", e.Config.ID, ControlOperationAdmit) {
		return local.AuthorityCommand{}, local.Reject("object_access_denied", "the principal cannot manage epics for this project")
	}
	data, err := canonical(map[string]any{"operation": action, "request": payload})
	if err != nil {
		return local.AuthorityCommand{}, err
	}
	return local.AuthorityCommand{Key: epicKey(runID), ID: commandID, Actor: e.owner, Payload: data,
		AuthorityGuards: []local.AuthorityGuard{{Key: AuthorityControlKey, Check: func(s local.AuthoritySnapshot) error {
			if s.Version != version {
				return local.Reject("control_conflict", "authority access changed")
			}
			return nil
		}}}}, nil
}

func (e *Engine) epicReplay(ctx context.Context, command local.AuthorityCommand) (local.AuthorityApplyResult, bool, error) {
	receipt, err := e.Store.LookupAuthorityReceipt(ctx, command)
	if errors.Is(err, local.ErrNotFound) {
		return local.AuthorityApplyResult{}, false, nil
	}
	return local.AuthorityApplyResult{Receipt: receipt, Duplicate: err == nil}, err == nil, err
}

func (e *Engine) applyEpic(ctx context.Context, command local.AuthorityCommand, transform func(*Epic) (any, error)) (local.AuthorityApplyResult, error) {
	return e.Store.ApplyAuthority(ctx, command, func(snapshot local.AuthoritySnapshot) (local.AuthorityChange, error) {
		epic, err := e.decodeEpic(snapshot)
		if err != nil {
			return local.AuthorityChange{}, err
		}
		result, err := transform(&epic)
		if err != nil {
			return local.AuthorityChange{}, err
		}
		data, err := canonical(epic)
		if err != nil {
			return local.AuthorityChange{}, err
		}
		resultData, err := canonical(result)
		return local.AuthorityChange{Data: data, Result: resultData}, err
	})
}

func (e *Engine) epicFacts(ctx context.Context, epic Epic) (map[string]epicRunFact, []local.RunPin, error) {
	facts := make(map[string]epicRunFact, len(epic.Tasks))
	pins := []local.RunPin{}
	for _, task := range epic.Plan.Tasks {
		state := epic.Tasks[task.ID]
		id := state.RunID
		if id == "" {
			continue
		}
		run, view, err := e.load(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		if run.ProjectID != epic.ProjectID || run.AuthorityID != epic.AuthorityID {
			return nil, nil, local.ErrIntegrity
		}
		facts[task.ID] = epicRunFact{run: run, version: view.Snapshot.Version}
		pins = append(pins, local.RunPin{ID: id, Version: view.Snapshot.Version})
	}
	return facts, pins, nil
}

func (e *Engine) EpicView(ctx context.Context, coordinator string) (EpicView, error) {
	for range 8 {
		before, err := e.Store.ReadCut(ctx)
		if err != nil {
			return EpicView{}, err
		}
		view, err := e.readEpicView(ctx, coordinator)
		after, cutErr := e.Store.ReadCut(ctx)
		if cutErr != nil {
			return EpicView{}, cutErr
		}
		if before == after {
			view.Cut = after
			return view, err
		}
	}
	return EpicView{}, fault("epic_read_changed", "authority changed during the read; repeat the observation")
}

func (e *Engine) readEpicView(ctx context.Context, coordinator string) (EpicView, error) {
	epic, snapshot, err := e.readEpic(ctx, coordinator)
	if err != nil {
		return EpicView{}, err
	}
	facts, _, err := e.epicFacts(ctx, epic)
	if err != nil {
		return EpicView{}, err
	}
	view := EpicView{SchemaVersion: EpicReadVersion, AuthorityID: epic.AuthorityID, ProjectID: epic.ProjectID,
		OrchestratorID: coordinator, Status: epic.Status, Version: snapshot.Version, Cut: snapshot.Cut,
		Host: epic.Plan.Host, Parallelism: epic.parallelism(), Tasks: make([]EpicTaskView, 0, len(epic.Tasks))}
	available := epic.hasCapacity(facts)
	for _, definition := range epic.Plan.Tasks {
		task := epic.Tasks[definition.ID]
		run := facts[definition.ID].run
		blocked := epic.blockers(definition)
		status, reason := epicTaskStatus(epic, task, run, blocked)
		if status == "working" && task.Chat != nil && task.Chat.Status == "waiting_capacity" && available {
			status, reason = "dispatching", "the continuation is ready for epic admission"
		}
		if !available && (status == "ready" || (status == "choosing_workflow" || status == "working") && task.Chat != nil && task.Chat.Status == "waiting_capacity") {
			status, reason = "waiting_capacity", "the epic has no free task slot"
		}
		if work, _ := nextKind(run); status == "working" && work == "session_resume" && !available {
			status, reason = "waiting_capacity", "the answer is stored and the same Run is waiting for an epic slot"
		}
		taskView := EpicTaskView{Definition: definition, State: *task, Status: status, Reason: reason,
			BlockedBy: blocked, RunStatus: run.Status, RunVersion: facts[definition.ID].version, Pending: run.PendingDecision}
		if taskView.Pending != nil {
			digest, err := DecisionRequestDigest(*taskView.Pending)
			if err != nil {
				return EpicView{}, err
			}
			taskView.PendingDigest = digest
		}
		if run.ID != "" {
			wait, err := e.findEpicResourceWait(ctx, run)
			if err != nil {
				return EpicView{}, err
			}
			taskView.ResourceWait = wait
			if wait != nil && status == "working" {
				taskView.Status, taskView.Reason = "waiting_resource", "waiting for named resources to admit the current stage"
			}
		}
		if run.Outcome != nil {
			taskView.RunOutcome = *run.Outcome
		}
		view.Tasks = append(view.Tasks, taskView)
	}
	return view, nil
}

func epicTaskStatus(epic Epic, task *EpicTaskState, run Run, blocked []string) (string, string) {
	switch {
	case task.Confirmation != nil:
		return "confirmed", ""
	case task.ClosedReason != "":
		return "closed", task.ClosedReason
	case task.Chat != nil && task.Chat.Status == "unknown":
		return "reconcile", "chat creation result is unknown"
	case task.Chat != nil && task.Chat.Status == "unavailable":
		return "waiting_human", "the previous chat is unavailable"
	case task.Launch != nil && task.RunID == "":
		return "dispatching", "reviewed launch needs settlement"
	case run.PendingDecision != nil:
		return "waiting_human", "the Run has a pending decision"
	case run.HasUnresolvedEffects:
		return "reconcile", "the Run has an unresolved effect"
	case task.WaitReason != "":
		return "waiting_human", task.WaitReason
	case run.Outcome != nil && *run.Outcome == "succeeded":
		return "waiting_confirmation", "the Run succeeded and its result is not confirmed"
	case run.ID != "" && run.terminal():
		return "waiting_retry", epicRetryReason(run)
	case len(blocked) != 0:
		return "blocked", strings.Join(blocked, ", ")
	case epic.Status != "active":
		return epic.Status, "epic admission is closed"
	case run.ID != "":
		return "working", ""
	case task.Chat == nil:
		return "ready", ""
	case task.Chat.Status == "opening":
		return "opening_chat", ""
	default:
		return "choosing_workflow", ""
	}
}

func epicRetryReason(run Run) string {
	const fallback = "the Run ended without a confirmed result"
	if run.Fork == nil {
		return fallback
	}
	var latest *Attempt
	if run.Status != "failed" {
		for _, attempt := range run.Attempts {
			if attempt == nil || attempt.Accepted == nil || attempt.Accepted.Verdict == "pass" {
				continue
			}
			if latest == nil || attempt.AdmittedVersion > latest.AdmittedVersion {
				latest = attempt
			}
		}
	}
	for i := len(run.Diagnostics) - 1; i >= 0; i-- {
		diagnostic := run.Diagnostics[i]
		if diagnostic.Severity != "error" || diagnostic.Message == "" {
			continue
		}
		if run.Status == "failed" {
			return diagnostic.Message
		}
		// on_error can finish a Run after a failed activation. The settlement
		// observation distinguishes the final failure from retries of that activation.
		activation := run.Activations[diagnostic.ActivationID]
		if run.Status != "completed" || activation == nil || activation.Status != "failed" ||
			activation.Settled == nil || *activation.Settled != diagnostic.Observed {
			continue
		}
		if latest == nil || latest.Settled != nil && epicErrorAfter(*latest.Settled, diagnostic.Observed) {
			return diagnostic.Message
		}
		break
	}
	if latest != nil && strings.TrimSpace(latest.Accepted.Summary) != "" {
		return latest.Accepted.Summary
	}
	return fallback
}

func epicErrorAfter(report, failure Observation) bool {
	if clockComparable(report, failure) && report.MonotonicMS != failure.MonotonicMS {
		return report.MonotonicMS < failure.MonotonicMS
	}
	return utcBackwards(failure, report)
}

func (epic Epic) hasCapacity(facts map[string]epicRunFact) bool {
	return epic.occupiedSlots(facts) < epic.parallelism()
}

func (epic Epic) occupiedSlots(facts map[string]epicRunFact) int {
	count := 0
	for id, task := range epic.Tasks {
		run := facts[id].run
		action, _ := nextKind(run)
		if task.Chat == nil || task.Chat.Status == "unknown" || task.Chat.Status == "unavailable" || task.Chat.Status == "waiting_capacity" ||
			task.WaitReason != "" || task.ClosedReason != "" || task.Confirmation != nil ||
			run.PendingDecision != nil || action == "session_resume" || run.terminal() {
			continue
		}
		count++
	}
	return count
}

func (e *Engine) ApplyEpic(ctx context.Context, request EpicCommand) (local.AuthorityApplyResult, error) {
	if request.SchemaVersion != EpicCommandVersion || request.ExpectedVersion < 1 || len(request.Reason) > 4096 {
		return local.AuthorityApplyResult{}, fault("epic_command_invalid", "command version, expected state version and bounded reason are required")
	}
	cmd, err := e.epicAuthorityCommand(ctx, request.OrchestratorID, request.CommandID, request.Action, request)
	if err != nil {
		return local.AuthorityApplyResult{}, err
	}
	cmd.ExpectedVersion = &request.ExpectedVersion
	if result, exists, err := e.epicReplay(ctx, cmd); exists || err != nil {
		return result, err
	}
	epic, snapshot, err := e.readEpic(ctx, request.OrchestratorID)
	if err != nil {
		return local.AuthorityApplyResult{}, err
	}
	if snapshot.Version != request.ExpectedVersion {
		return local.AuthorityApplyResult{}, fault("epic_version_conflict", "read the current epic before applying a command")
	}
	facts, pins, err := e.epicFacts(ctx, epic)
	if err != nil {
		return local.AuthorityApplyResult{}, err
	}
	cmd.RunPins = pins
	if request.Action == "resolve-launch" {
		task := epic.Tasks[request.TaskID]
		if task == nil || task.Launch == nil || task.Launch.CommandID != request.OperationID {
			return local.AuthorityApplyResult{}, fault("epic_launch_reconcile", "reconciliation must name the current launch command")
		}
		lock, err := e.LockNamedProjectLaunch(request.OperationID)
		if err != nil {
			return local.AuthorityApplyResult{}, err
		}
		defer lock.Close()
		cmd.RunPins = append(cmd.RunPins, local.RunPin{ID: task.Launch.RunID, Version: 0})
	}
	return e.applyEpic(ctx, cmd, func(epic *Epic) (any, error) {
		return transformEpic(epic, request, facts)
	})
}

func transformEpic(epic *Epic, request EpicCommand, facts map[string]epicRunFact) (any, error) {
	switch request.Action {
	case "pause":
		if epic.Status == "active" {
			epic.Status = "paused"
			return epic.Status, nil
		}
	case "resume":
		if epic.Status == "paused" {
			epic.Status = "active"
			return epic.Status, nil
		}
	case "cancel":
		if epic.Status == "active" || epic.Status == "paused" {
			epic.Status = "cancelling"
			return epic.Status, nil
		}
	case "settle":
		return settleEpic(epic, facts)
	default:
		task := epic.Tasks[request.TaskID]
		if task == nil {
			return nil, local.Reject("epic_task_unknown", "task is not in the approved graph")
		}
		return transformEpicTask(epic, task, request, facts)
	}
	return nil, local.Reject("epic_state_conflict", "command is invalid for the current epic state")
}

func transformEpicTask(epic *Epic, task *EpicTaskState, request EpicCommand, facts map[string]epicRunFact) (any, error) {
	run := facts[request.TaskID].run
	definition, _ := epic.definition(request.TaskID)
	switch request.Action {
	case "open-chat":
		if epic.Status != "active" || task.ClosedReason != "" || len(epic.blockers(definition)) != 0 ||
			task.Chat != nil || task.RunID != "" ||
			!validEpicID(request.OperationID) {
			break
		}
		if !epic.hasCapacity(facts) {
			return nil, local.Reject("epic_capacity_unavailable", "the epic has no free task slot")
		}
		for _, other := range epic.Tasks {
			if other.Chat != nil && other.Chat.OperationID == request.OperationID {
				return nil, local.Reject("epic_operation_conflict", "chat operation belongs to another task")
			}
		}
		task.Chat = &EpicChat{OperationID: request.OperationID, Status: "opening"}
		return task, nil
	case "chat-created", "chat-unknown", "chat-not-created":
		if task.Chat == nil || task.Chat.OperationID != request.OperationID ||
			(task.Chat.Status != "opening" && task.Chat.Status != "unknown") {
			break
		}
		if request.Action == "chat-not-created" && strings.TrimSpace(request.Reason) != "" {
			task.ChatHistory = append(task.ChatHistory, *task.Chat)
			task.Chat = nil
			return task, nil
		}
		if request.Action == "chat-unknown" {
			task.Chat.Status = "unknown"
			return task, nil
		}
		if request.Action != "chat-created" || !validEpicID(request.ChatID) || len(request.ChatURL) > 4096 {
			break
		}
		for id, other := range epic.Tasks {
			if id != request.TaskID && other.Chat != nil && other.Chat.ID == request.ChatID {
				return nil, local.Reject("epic_chat_conflict", "chat already belongs to a different task")
			}
		}
		// An unknown chat gave up its slot. Record its identity separately
		// from admission so reconciliation can finish even while paused.
		status := "ready"
		if task.Chat.Status == "unknown" && (epic.Status == "paused" || epic.Status == "active" && !epic.hasCapacity(facts)) {
			status = "waiting_capacity"
			if epic.SchemaVersion == EpicStateVersion {
				epic.SchemaVersion, epic.Parallelism = EpicStateVersionV2, epic.Plan.Parallelism
			}
		}
		task.Chat.ID, task.Chat.URL, task.Chat.Status = request.ChatID, request.ChatURL, status
		return task, nil
	case "wait-launch", "resume-launch":
		if task.Chat != nil && (task.Chat.Status == "ready" || task.Chat.Status == "waiting_capacity") && task.RunID == "" && task.Launch == nil &&
			task.ClosedReason == "" && strings.TrimSpace(request.Reason) != "" {
			if request.Action == "wait-launch" {
				task.WaitReason = request.Reason
			} else if epic.Status == "active" {
				if !epic.hasCapacity(facts) {
					return nil, local.Reject("epic_capacity_unavailable", "the epic has no free task slot")
				}
				task.WaitReason = ""
				task.Chat.Status = "ready"
			} else {
				break
			}
			return task, nil
		}
	case "resolve-launch":
		if task.RunID == "" && task.Launch != nil && task.Launch.CommandID == request.OperationID && strings.TrimSpace(request.Reason) != "" {
			task.Launch = nil
			return task, nil
		}
	case "confirm":
		if err := acceptEpicConfirmation(task, definition.Result, run, request.Confirmation); err != nil {
			return nil, err
		}
		return task, nil
	case "retry":
		if epic.Status == "active" && task.ClosedReason == "" && task.Confirmation == nil && run.ID != "" &&
			run.terminal() && !run.HasUnresolvedEffects && (run.Outcome == nil || *run.Outcome != "succeeded") && strings.TrimSpace(request.Reason) != "" {
			if task.Chat != nil && task.Chat.Status == "ready" && !epic.hasCapacity(facts) {
				break
			}
			task.RunHistory = append(task.RunHistory, task.RunID)
			task.RunID, task.Launch, task.WaitReason = "", nil, ""
			return task, nil
		}
	case "chat-unavailable":
		if task.Chat != nil && (task.Chat.Status == "ready" || task.Chat.Status == "waiting_capacity") && task.Launch == nil &&
			(run.ID == "" || run.terminal()) && strings.TrimSpace(request.Reason) != "" {
			task.Chat.Status, task.WaitReason = "unavailable", request.Reason
			return task, nil
		}
	case "replace-chat":
		if epic.Status == "active" && task.Chat != nil && task.Chat.Status == "unavailable" &&
			task.RunID == "" && task.ClosedReason == "" && strings.TrimSpace(request.Reason) != "" {
			task.ChatHistory = append(task.ChatHistory, *task.Chat)
			task.Chat, task.WaitReason = nil, ""
			return task, nil
		}
	case "close-task":
		if task.Confirmation == nil && task.ClosedReason == "" && task.Launch == nil &&
			(task.Chat == nil || task.Chat.Status == "ready" || task.Chat.Status == "unavailable" || task.Chat.Status == "waiting_capacity") &&
			(run.ID == "" || run.terminal() && !run.HasUnresolvedEffects) && strings.TrimSpace(request.Reason) != "" {
			task.ClosedReason = request.Reason
			return task, nil
		}
	}
	return nil, local.Reject("epic_state_conflict", "task command is invalid for its current state or admission is closed")
}

func acceptEpicConfirmation(task *EpicTaskState, contract EpicResultContract, run Run, evidence *EpicConfirmation) error {
	if evidence == nil || task.Confirmation != nil || task.ClosedReason != "" ||
		run.ID == "" || run.Outcome == nil || *run.Outcome != "succeeded" || !run.terminal() ||
		run.HasUnresolvedEffects || evidence.RunID != task.RunID || evidence.RunID != run.ID ||
		evidence.Verifier != contract.Verifier || !json.Valid(evidence.Evidence) ||
		len(evidence.Evidence) > 65536 || len(evidence.Evidence) == 0 ||
		evidence.Result.ArtifactID == "" || evidence.Result != run.Outputs[contract.Output] {
		return local.Reject("epic_confirmation_invalid", "confirmation must name the current successful Run, its exact result and the declared verifier")
	}
	task.Confirmation = evidence
	return nil
}

func settleEpic(epic *Epic, facts map[string]epicRunFact) (any, error) {
	if epic.Status == "paused" || epic.Status == "cancelled" || epic.Status == "failed" || epic.Status == "succeeded" {
		return nil, local.Reject("epic_state_conflict", "this epic cannot settle in its current state")
	}
	failed := map[string]bool{}
	for id, task := range epic.Tasks {
		if task.ClosedReason != "" {
			failed[id] = true
		}
		run := facts[id].run
		if task.Launch != nil || task.Chat != nil && (task.Chat.Status == "opening" || task.Chat.Status == "unknown") ||
			run.ID != "" && (!run.terminal() || run.HasUnresolvedEffects) {
			return nil, local.Reject("epic_unsettled", "task "+id+" still has running or uncertain work")
		}
	}
	if epic.Status == "cancelling" {
		epic.Status = "cancelled"
		return epic.Status, nil
	}
	for changed := true; changed; {
		changed = false
		for _, task := range epic.Plan.Tasks {
			if !failed[task.ID] && slices.ContainsFunc(task.DependsOn, func(id string) bool { return failed[id] }) {
				failed[task.ID], changed = true, true
			}
		}
	}
	for id, task := range epic.Tasks {
		if task.Confirmation == nil && !failed[id] {
			return nil, local.Reject("epic_unsettled", "task "+id+" still requires a result or a decision")
		}
	}
	epic.Status = "succeeded"
	if len(failed) != 0 {
		epic.Status = "failed"
	}
	return epic.Status, nil
}
