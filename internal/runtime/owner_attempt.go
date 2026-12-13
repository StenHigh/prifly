package runtime

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/local"
)

const (
	CoreOwnerStateVersion = "core-state/46"
	CoreOwnerReadVersion  = "core-read/46"
	OwnerRequestVersion   = "decision-request/3"
	OwnerRecordVersion    = "decision-record/3"
)

// OwnerAttemptTarget identifies one proposed dispatch and the accepted artifacts it uses.
type OwnerAttemptTarget struct {
	TargetLabel  string      `json:"target_label,omitempty"`
	InvocationID string      `json:"workflow_invocation_id"`
	ActivationID string      `json:"stage_activation_id"`
	RecordNumber int         `json:"record_number"`
	ActionStage  string      `json:"action_stage"`
	ActionRef    flow.Ref    `json:"action_ref"`
	Target       ArtifactRef `json:"target_ref"`
	Report       ArtifactRef `json:"report_ref"`
}

type OwnerAttemptProgress struct {
	RecordNumber int                    `json:"record_number,omitempty"`
	Inputs       map[string]ArtifactRef `json:"input_refs,omitempty"`
	BodyID       string                 `json:"body_invocation_id,omitempty"`
}

// The two controller outputs come from the declined request, even if its body never ran.
func (a *Activation) isOwnerStopOutput(port string) bool {
	return a.Kind == flow.OwnerAttemptStage && (port == flow.OwnerTargetPort || port == flow.OwnerReportPort)
}

func (r Run) ownerStopOutput(a *Activation, port string) (ArtifactRef, bool, error) {
	if a.Owner == nil {
		return ArtifactRef{}, false, local.ErrIntegrity
	}
	n := a.Owner.RecordNumber
	if a.Status == "failed" || (a.Status == "completed" && n == 0) {
		// Preparation may take on_error before opening the first request.
		return ArtifactRef{}, false, nil
	}
	if a.Status != "completed" || n < 1 || n > len(r.DecisionLedger) {
		return ArtifactRef{}, false, local.ErrIntegrity
	}
	record := r.DecisionLedger[n-1]
	target := record.OwnerTarget
	if target == nil || target.RecordNumber != n || target.ActivationID != a.ID || target.InvocationID != a.InvocationID || record.Status != "answered" {
		return ArtifactRef{}, false, local.ErrIntegrity
	}
	if string(record.Value) != "false" {
		return ArtifactRef{}, false, nil
	}
	if port == flow.OwnerReportPort {
		return target.Report, true, nil
	}
	return target.Target, true, nil
}

func hasOwnerStage(plan *flow.Plan) bool {
	for _, p := range workflowPlans(plan) {
		for _, stage := range p.Workflow.Definition.Stages {
			if stage.Kind == flow.OwnerAttemptStage {
				return true
			}
		}
	}
	return false
}

func ownerDecisionDefinition(d DecisionDefinition) bool {
	if d.Phase != "runtime" || d.Destination.Kind != "session_context" || len(d.Choices) != 2 {
		return false
	}
	a, b := string(d.Choices[0].Value), string(d.Choices[1].Value)
	return a == "true" && b == "false" || a == "false" && b == "true"
}

func (r *Run) ownerRecord(inv *Invocation) *DecisionRecord {
	n := inv.OwnerRecordNumber
	if n < 1 || n > len(r.DecisionLedger) {
		return nil
	}
	rec := &r.DecisionLedger[n-1]
	t := rec.OwnerTarget
	if t == nil || t.RecordNumber != n || t.ActivationID != inv.CallerActivationID || t.InvocationID != inv.ParentInvocationID ||
		rec.Status != "answered" || string(rec.Value) != "true" || inv.OwnerRequestDigest != rec.RequestDigest ||
		inv.ID != derivedID("invocation", r.ID, rec.RequestDigest) {
		return nil
	}
	return rec
}

func validateOwnerRecord(r Run, rec DecisionRecord, def DecisionDefinition) error {
	target := rec.OwnerTarget
	if !atLeast(r.SchemaVersion, CoreOwnerStateVersion) || !ownerDecisionDefinition(def) || rec.AttemptID != "" || target == nil || target.RecordNumber < 1 || target.RecordNumber > len(r.DecisionLedger) || rec.RequestDigest == "" {
		return local.ErrIntegrity
	}
	a := r.Activations[target.ActivationID]
	if a == nil || a.Kind != flow.OwnerAttemptStage || a.InvocationID != target.InvocationID || a.Owner == nil {
		return local.ErrIntegrity
	}
	digest, err := DecisionDefinitionDigest(def)
	if err != nil || digest != rec.DefinitionDigest || rec.Observed == nil {
		return local.ErrIntegrity
	}
	switch rec.Status {
	case "answered":
		if rec.Source != "actor" || string(rec.Value) != "true" && string(rec.Value) != "false" {
			return local.ErrIntegrity
		}
	case "pending", "cancelled":
		if rec.Source != "unanswered" || len(rec.Value) != 0 {
			return local.ErrIntegrity
		}
	default:
		return local.ErrIntegrity
	}
	if rec.AuthorizedAttemptID != "" {
		at := r.Attempts[rec.AuthorizedAttemptID]
		if at == nil || string(rec.Value) != "true" {
			return local.ErrIntegrity
		}
		action := r.Activations[at.ActivationID]
		if action == nil || !r.withinInvocation(action.InvocationID, derivedID("invocation", r.ID, rec.RequestDigest)) || r.Steps[action.StepID] == nil || r.Steps[action.StepID].Ref != target.ActionRef {
			return local.ErrIntegrity
		}
	}
	return nil
}

func (r *Run) openOwnerRequest(req *DecisionRequest) bool {
	target := req.OwnerTarget
	if target == nil || req.AttemptID != "" || req.EnvelopeDigest != "" || req.YieldExecution || target.RecordNumber < 1 || target.RecordNumber > len(r.DecisionLedger) {
		return false
	}
	a := r.Activations[target.ActivationID]
	rec := r.DecisionLedger[target.RecordNumber-1]
	digest, err := DecisionRequestDigest(*req)
	return err == nil && rec.OwnerTarget != nil && *rec.OwnerTarget == *target && rec.RequestDigest == digest && rec.Status == "pending" && a != nil && a.Owner != nil && a.Owner.RecordNumber == target.RecordNumber && a.Settled == nil
}

func (r *Run) acceptOwnerAnswer(answer DecisionAnswer, value json.RawMessage, obs Observation) (local.Change, error) {
	rec := &r.DecisionLedger[r.PendingDecision.OwnerTarget.RecordNumber-1]
	rec.Status, rec.Source, rec.Value, rec.Observed = "answered", "actor", slices.Clone(value), &obs
	r.PendingDecision = nil
	data, err := canonical(map[string]any{"answer": answer, "request_digest": answer.RequestDigest, "observation": obs})
	return local.Change{Events: []local.EventInput{{Type: "decision.answered", Version: 1, Data: data}}}, err
}

func (r *Run) bindOwnerAttempt(a *Activation, attemptID string) error {
	inv := r.Invocations[a.InvocationID]
	for inv != nil && inv.OwnerRequestDigest == "" {
		inv = r.Invocations[inv.ParentInvocationID]
	}
	if inv == nil {
		return nil
	}
	rec := r.ownerRecord(inv)
	if rec == nil {
		return local.ErrIntegrity
	}
	step := r.Steps[a.StepID]
	if step == nil {
		return local.ErrIntegrity
	}
	if rec.OwnerTarget.ActionRef != step.Ref {
		return nil
	}
	if rec.AuthorizedAttemptID != "" {
		return fault("decision_conflict", "consent is already bound to an attempt")
	}
	for _, input := range r.Attempts[attemptID].Context.Inputs {
		if input.Ref == rec.OwnerTarget.Target {
			rec.AuthorizedAttemptID = attemptID
			return nil
		}
	}
	return fault("decision_conflict", "the protected attempt does not receive the authorized target")
}

func (e *Engine) driveOwnerAttempt(ctx context.Context, r Run, view local.ReadView, p *flow.Plan, a *Activation) error {
	stage := p.Workflow.Definition.Stages[a.StageID]
	body := p.BodyPlan(a.StageID)
	progress := a.Owner
	if progress == nil || body == nil || a.Settled != nil {
		return local.ErrIntegrity
	}
	if progress.RecordNumber != 0 {
		if progress.RecordNumber > len(r.DecisionLedger) {
			return local.ErrIntegrity
		}
		rec := r.DecisionLedger[progress.RecordNumber-1]
		if rec.Status != "answered" {
			return fault("decision_conflict", "waiting for owner answer")
		}
		if string(rec.Value) == "false" {
			return e.finishOwnerStage(ctx, r, view, a, stage.OnStop)
		}
		id := derivedID("invocation", r.ID, rec.RequestDigest)
		if progress.BodyID != id {
			return e.enterOwnerBody(ctx, r, view, a, stage, body, rec, id)
		}
		previous := r.Invocations[id]
		if previous == nil || previous.Settled == nil {
			return fault("stage_conflict", "authorized work has no accepted result")
		}
		if previous.Status != "completed" || previous.Outcome == nil {
			return e.finishOwnerStage(ctx, r, view, a, stage.OnError)
		}
		if !slices.Contains(stage.ContinueOn, *previous.Outcome) {
			return e.finishOwnerStage(ctx, r, view, a, stage.OnComplete[*previous.Outcome])
		}
	}
	commandID := newID("command")
	bindings := stage.InitialBindings
	if progress.BodyID != "" {
		bindings = stage.NextBindings
	}
	inputs, err := e.prepareBodyInputs(r, a.InvocationID, progress.BodyID, body, bindings, commandID, "")
	if err != nil {
		return e.finishOwnerStage(ctx, r, view, a, stage.OnError)
	}
	def, ok := decisionDefinition(r.DecisionCatalog, stage.DecisionID)
	if !ok || !ownerDecisionDefinition(def) {
		return local.ErrIntegrity
	}
	defDigest, err := DecisionDefinitionDigest(def)
	if err != nil {
		return err
	}
	action, err := body.OwnerAction(stage)
	if err != nil {
		return err
	}
	target := OwnerAttemptTarget{InvocationID: a.InvocationID, ActivationID: a.ID, RecordNumber: len(r.DecisionLedger) + 1, ActionStage: stage.ActionStage, ActionRef: action.StepRef, Target: inputs[stage.TargetInput], Report: inputs[stage.ReportInput]}
	if stage.TargetPointer != "" {
		artifact, data, readErr := e.Artifact(target.Target)
		if readErr != nil {
			return readErr
		}
		if artifact.Format != "json" {
			return e.finishOwnerStage(ctx, r, view, a, stage.OnError)
		}
		document, parseErr := flow.Parse(data, "json")
		if parseErr != nil {
			return parseErr
		}
		selected, present := flow.JSONPointer(document, stage.TargetPointer)
		label, valid := selected.(string)
		if !present || !valid || label == "" || len(label) > 1024 {
			return e.finishOwnerStage(ctx, r, view, a, stage.OnError)
		}
		target.TargetLabel = label
	}
	req := DecisionRequest{SchemaVersion: OwnerRequestVersion, RunID: r.ID, DecisionID: def.ID, DefinitionDigest: defDigest, ExpectedRunVersion: view.Snapshot.Version, OwnerTarget: &target}
	digest, err := DecisionRequestDigest(req)
	if err != nil {
		return err
	}
	_, err = e.applyPackageAdmission(ctx, r, e.owner, commandID, r.ID, "decision.requested", req, &view.Snapshot.Version, local.CommandCAS, func(live *Run, _ local.Snapshot, obs Observation) (local.Change, error) {
		if live.PendingDecision != nil || live.cancelRequestedFor(a.InvocationID) {
			return local.Change{}, fault("decision_conflict", "another request or cancellation is pending")
		}
		state := live.Activations[a.ID].Owner
		state.RecordNumber, state.Inputs = target.RecordNumber, inputs
		live.PendingDecision = &req
		live.DecisionLedger = append(live.DecisionLedger, DecisionRecord{SchemaVersion: OwnerRecordVersion, DefinitionID: def.ID, DefinitionDigest: defDigest, Status: "pending", Source: "unanswered", Observed: &obs, Requested: &obs, OwnerTarget: &target, RequestDigest: digest})
		data, err := canonical(map[string]any{"request": req, "request_digest": digest, "observation": obs})
		return local.Change{RequireStorageBudget: true, Events: []local.EventInput{{Type: "decision.requested", Version: 1, Data: data}}}, err
	})
	return err
}

func (e *Engine) enterOwnerBody(ctx context.Context, r Run, view local.ReadView, a *Activation, stage flow.Stage, body *flow.Plan, rec DecisionRecord, id string) error {
	payload := map[string]any{"workflow_invocation_id": id, "request_digest": rec.RequestDigest, "input_refs": a.Owner.Inputs}
	_, err := e.applyPackageAdmission(ctx, r, e.owner, newID("command"), r.ID, "invocation.created", payload, &view.Snapshot.Version, local.CommandCAS, func(live *Run, _ local.Snapshot, obs Observation) (local.Change, error) {
		if live.Invocations[id] != nil || live.PendingDecision != nil || live.cancelRequestedFor(a.InvocationID) {
			return local.Change{}, fault("decision_conflict", "the authorized body cannot be entered")
		}
		caller := live.Activations[a.ID]
		if caller.Owner.Inputs[stage.TargetInput] != rec.OwnerTarget.Target || caller.Owner.Inputs[stage.ReportInput] != rec.OwnerTarget.Report {
			return local.Change{}, fault("decision_conflict", "the admitted inputs differ from the approved target or report")
		}
		if err := live.setReadyFor(a.InvocationID, []string{}); err != nil {
			return local.Change{}, err
		}
		if err := live.setInvocationStatus(a.InvocationID, "waiting", nil); err != nil {
			return local.Change{}, err
		}
		caller.Owner.BodyID, caller.Status = id, "waiting"
		live.Invocations[id] = &Invocation{ID: id, RunID: r.ID, ParentInvocationID: a.InvocationID, CallerActivationID: a.ID, WorkflowRef: planRef(body), Status: "ready", Inputs: maps.Clone(caller.Owner.Inputs), Outputs: map[string]ArtifactRef{}, Ready: []string{body.Workflow.Definition.Entry}, Created: obs, OwnerRequestDigest: rec.RequestDigest, OwnerRecordNumber: rec.OwnerTarget.RecordNumber}
		if err := live.beginWorkflowInputAcceptance(body, id, obs); err != nil {
			return local.Change{}, err
		}
		data, err := canonical(map[string]any{"workflow_invocation_id": id, "parent_invocation_id": a.InvocationID, "caller_stage_activation_id": a.ID, "workflow_ref": planRef(body), "input_refs": caller.Owner.Inputs, "request_digest": rec.RequestDigest, "observation": obs})
		return local.Change{RequireStorageBudget: true, Events: []local.EventInput{{Type: "invocation.created", Version: 1, Data: data}}}, err
	})
	return err
}

func (e *Engine) finishOwnerStage(ctx context.Context, r Run, view local.ReadView, a *Activation, next string) error {
	payload := map[string]any{"stage_activation_id": a.ID, "next_stage_id": next}
	_, err := e.applyPackageAdmission(ctx, r, e.owner, newID("command"), r.ID, "stage.owner_finished", payload, &view.Snapshot.Version, local.CommandCAS, func(live *Run, _ local.Snapshot, obs Observation) (local.Change, error) {
		caller := live.Activations[a.ID]
		caller.Status, caller.Settled = "completed", &obs
		if next == "" {
			caller.Status = "failed"
			if err := live.failInvocation(a.InvocationID, obs); err != nil {
				return local.Change{}, err
			}
		} else if err := live.advanceInvocation(a.InvocationID, next); err != nil {
			return local.Change{}, err
		}
		data, err := canonical(payload)
		return local.Change{Events: []local.EventInput{{Type: "stage.owner_finished", Version: 1, Data: data}}}, err
	})
	return err
}
