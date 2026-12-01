package runtime

import (
	"slices"
	"strconv"

	"github.com/stenhigh/prifly/internal/flow"
)

// MonitorDecisionTarget selects one occurrence, even when a session asks the
// same definition again. Record is one-based in the Run's append-only ledger.
type MonitorDecisionTarget struct {
	Decision   string `json:"decision"`
	Attempt    string `json:"decision_attempt,omitempty"`
	Activation string `json:"decision_activation,omitempty"`
	Digest     string `json:"decision_digest"`
	Record     string `json:"decision_record"`
}

// MonitorBranchReason adds Full's exact navigation target to the board's
// published reason without changing the Light projection.
type MonitorBranchReason struct {
	MonitorReason
	InvocationID string                 `json:"workflow_invocation_id,omitempty"`
	Question     *MonitorDecisionTarget `json:"question,omitempty"`
}

type MonitorBranchFacts struct {
	RoundScope string              `json:"-"` // Identity of the pinned repeat across the continuation path.
	Reason     MonitorBranchReason `json:"reason"`
	Rounds     int                 `json:"rounds,omitempty"`
	Limit      int64               `json:"limit,omitempty"`
	LastRound  *MonitorRoundResult `json:"-"`
}

// MonitorRoundResult carries immutable receipt references only. Full selects
// the presentation for the contracts it understands.
type MonitorRoundResult struct {
	Outputs map[string]ArtifactRef
	Final   MonitorRoundStep
	Other   []MonitorRoundStep
}
type MonitorRoundStep struct {
	Definition flow.Ref
	AttemptID  string
	Verdict    string
	Inputs     map[string]ArtifactRef
	Outputs    map[string]ArtifactRef
}

func monitorPendingQuestion(r Run) (*MonitorDecisionTarget, string) {
	d := r.PendingDecision
	if d == nil || d.RunID != r.ID || d.DefinitionDigest == "" {
		return nil, ""
	}
	def, ok := decisionDefinition(r.DecisionCatalog, d.DecisionID)
	digest, err := DecisionDefinitionDigest(def)
	if !ok || err != nil || digest != d.DefinitionDigest {
		return nil, ""
	}
	if d.OwnerTarget != nil {
		if !r.openOwnerRequest(d) {
			return nil, ""
		}
		return &MonitorDecisionTarget{Decision: d.DecisionID, Activation: d.OwnerTarget.ActivationID, Digest: d.DefinitionDigest, Record: strconv.Itoa(d.OwnerTarget.RecordNumber)}, def.Title
	}
	if d.AttemptID == "" || r.Attempts[d.AttemptID] == nil {
		return nil, ""
	}
	target := (*MonitorDecisionTarget)(nil)
	for i, record := range r.DecisionLedger {
		if record.Status != "pending" || record.DefinitionID != d.DecisionID || record.AttemptID != d.AttemptID || record.DefinitionDigest != d.DefinitionDigest {
			continue
		}
		if target != nil {
			return nil, ""
		}
		target = &MonitorDecisionTarget{Decision: d.DecisionID, Attempt: d.AttemptID, Digest: d.DefinitionDigest, Record: strconv.Itoa(i + 1)}
	}
	return target, def.Title
}

type monitorTrace struct {
	run     Run
	root    *flow.Plan
	choices map[string]ChoiceDecision
}

func monitorBranchFacts(r Run, choices []ChoiceDecision) *MonitorBranchFacts {
	root, err := r.plan()
	trace := monitorTrace{run: r, root: root, choices: map[string]ChoiceDecision{}}
	for _, choice := range choices {
		if choice.RunID == r.ID {
			trace.choices[choice.ActivationID] = choice
		}
	}
	if pending := r.PendingDecision; pending != nil {
		target, title := monitorPendingQuestion(r)
		if target == nil {
			title = "Точная запись вопроса недоступна"
		}
		facts := MonitorBranchFacts{Reason: MonitorBranchReason{MonitorReason: MonitorReason{Code: "decision", Text: title, Action: "facts", AttemptID: pending.AttemptID}, Question: target}}
		if target != nil && err == nil {
			activationID := target.Activation
			if target.Attempt != "" {
				activationID = r.Attempts[target.Attempt].ActivationID
			}
			prior := trace.precedingRepeat(r.Activations[activationID])
			if prior != nil && prior.Limit > 0 {
				facts.RoundScope, facts.Rounds, facts.Limit = prior.RoundScope, prior.Rounds, prior.Limit
			}
		}
		return &facts
	}
	if err != nil || r.Outcome == nil {
		return nil
	}
	inv := r.Invocations[r.RootInvocationID]
	if inv == nil || inv.Outcome == nil || *r.Outcome != *inv.Outcome {
		return nil
	}
	return trace.terminal(inv)
}

func (t *monitorTrace) finish(inv *Invocation, p *flow.Plan) *Activation {
	if inv == nil || inv.Status != "completed" || inv.Outcome == nil {
		return nil
	}
	var finish *Activation
	for _, a := range t.run.Activations {
		if a == nil || a.InvocationID != inv.ID || a.Kind != "finish" || a.Status != "completed" {
			continue
		}
		stage := p.Workflow.Definition.Stages[a.StageID]
		if finish != nil || stage.Kind != "finish" || stage.Outcome != *inv.Outcome {
			return nil
		}
		finish = a
	}
	return finish
}

// predecessor follows only an edge actually taken in this invocation. A
// choice's recorded selection is read through the same cut as the snapshot.
func (t *monitorTrace) predecessor(target *Activation, p *flow.Plan) *Activation {
	var from *Activation
	for _, a := range t.run.Activations {
		if a == nil || a.InvocationID != target.InvocationID || a.Status != "completed" || p.Workflow.Definition.Stages[a.StageID].Kind != a.Kind {
			continue
		}
		_, next, _, ok := routeTaken(t.run, p, a)
		if a.Kind == "choice" {
			choice := t.choices[a.ID]
			next, ok = choice.NextStageID, choice.InvocationID == a.InvocationID && choice.StageID == a.StageID && choice.WorkflowRef == planRef(p)
		}
		if ok && next == target.StageID {
			if from != nil {
				return nil
			}
			from = a
		}
	}
	return from
}

func (t *monitorTrace) accepted(a *Activation, p *flow.Plan) *Attempt {
	if a == nil || a.Kind != "step" {
		return nil
	}
	step := t.run.Steps[a.StepID]
	if step == nil || step.ActivationID != a.ID || step.Ref != p.Workflow.Definition.Stages[a.StageID].StepRef {
		return nil
	}
	for _, id := range step.AttemptIDs {
		at := t.run.Attempts[id]
		if at == nil || at.ID != id || at.StepID != step.ID || at.ActivationID != a.ID || at.Settled == nil {
			continue
		}
		result := at.Accepted
		if result != nil && result.RunID == t.run.ID && result.AttemptID == id && result.StepInstanceID == step.ID && result.Verdict == step.Verdict {
			return at
		}
	}
	return nil
}

func (t *monitorTrace) terminal(inv *Invocation) *MonitorBranchFacts {
	facts := t.terminalReason(inv)
	// A final step can accept the output of an earlier repeat. Keep its own
	// receipt as the cause and use the preceding repeat only for its count.
	if facts != nil && facts.Reason.Code == "accepted_verdict" {
		previous := t.precedingRepeat(t.run.Activations[facts.Reason.ActivationID])
		if previous != nil {
			facts.RoundScope, facts.Rounds = previous.RoundScope, previous.Rounds
		}
	}
	return facts
}

func (t *monitorTrace) terminalReason(inv *Invocation) *MonitorBranchFacts {
	if inv == nil {
		return nil
	}
	p, err := t.run.planForCompiled(t.root, inv.ID)
	if err != nil {
		return nil
	}
	finish := t.finish(inv, p)
	if finish == nil {
		return nil
	}
	from := t.predecessor(finish, p)
	if from == nil {
		return nil
	}
	reason := MonitorBranchReason{MonitorReason: MonitorReason{Action: "workflow", ActivationID: from.ID}, InvocationID: inv.ID}
	switch from.Kind {
	case "call":
		return t.terminalReason(t.run.childForCall(from.ID))
	case "repeat":
		return t.repeat(from, p)
	case "choice":
		reason.Code, reason.Text = "choice_route", "Сохранённый выбор привёл к завершению "+finish.StageID
	case "step":
		at := t.accepted(from, p)
		if at == nil {
			return nil
		}
		reason.Code, reason.Text, reason.AttemptID = "accepted_verdict", "Принят результат "+from.StageID+" · "+at.Accepted.Verdict, at.ID
	default:
		return nil
	}
	return &MonitorBranchFacts{Reason: reason}
}

func (t *monitorTrace) repeat(a *Activation, p *flow.Plan) *MonitorBranchFacts {
	bodies, err := t.run.repeatBodies(a.ID)
	if err != nil || len(bodies) == 0 {
		return nil
	}
	last := bodies[len(bodies)-1]
	d := a.Repeat.LastDecision
	if d == nil || d.RunID != t.run.ID || d.ActivationID != a.ID || d.InvocationID != a.InvocationID || d.StageID != a.StageID || d.WorkflowRef != planRef(p) ||
		d.BodyInvocationID != last.ID || last.WorkflowRef != p.Workflow.Definition.Stages[a.StageID].BodyWorkflowRef || d.Iteration != *last.Iteration || last.Settled == nil ||
		last.Status != "completed" || d.BodyStatus != last.Status || last.Outcome == nil || d.BodyOutcome == nil || *d.BodyOutcome != *last.Outcome {
		return nil
	}
	scope := p.Workflow.ID + "\x00" + a.StageID + "\x00" + last.WorkflowRef.Digest
	for inv := t.run.Invocations[a.InvocationID]; inv != nil && inv.ParentInvocationID != ""; inv = t.run.Invocations[inv.ParentInvocationID] {
		caller := t.run.Activations[inv.CallerActivationID]
		scope += "\x00" + caller.StageID + "\x00" + inv.BranchID
	}
	rounds, grouped := t.roundCount(a, p, bodies)
	facts := &MonitorBranchFacts{RoundScope: scope, Rounds: rounds, Reason: MonitorBranchReason{MonitorReason: MonitorReason{Code: "repeat_route", Text: "Повтор завершён с исходом " + *last.Outcome, Action: "workflow", ActivationID: a.ID}, InvocationID: a.InvocationID}}
	if d.Route == "on_limit" && d.NextStageID == p.Workflow.Definition.Stages[a.StageID].OnLimit {
		facts.Reason.Code, facts.Reason.Text = "repeat_limit", "Достигнут лимит повторов"
		if grouped {
			return facts
		}
		if limit, err := repeatLimit(p, t.run.WorkflowConfigurations[p.Digest], a.StageID); err == nil && limit == d.Iteration {
			facts.Limit = limit
		}
		facts.LastRound = t.lastRound(last, p.BodyPlan(a.StageID))
	}
	return facts
}

// A repeat can run groups of rounds, including a group that only asks whether
// to continue. Count the inner repeat reached by each recorded terminal path.
// Multiple possible inner repeats, or a missing path, leave the number unknown.
func (t *monitorTrace) roundCount(a *Activation, p *flow.Plan, bodies []*Invocation) (rounds int, grouped bool) {
	bodyPlan := p.BodyPlan(a.StageID)
	if bodyPlan == nil {
		return 0, true
	}
	var owner *flow.Plan
	var stageID string
	for _, sub := range workflowPlans(bodyPlan) {
		for id := range sub.Repeats {
			if owner != nil {
				return 0, true
			}
			owner, stageID = sub, id
		}
	}
	if owner == nil {
		return len(bodies), false
	}
	ownerRef := planRef(owner)
	count := func(inv *Invocation) (int, bool) {
		facts := t.terminalReason(inv)
		if facts == nil {
			return 0, false
		}
		from := t.run.Activations[facts.Reason.ActivationID]
		if from == nil {
			return 0, false
		}
		enclosing := t.run.Invocations[from.InvocationID]
		if from.Kind == "repeat" && from.StageID == stageID && enclosing != nil && enclosing.WorkflowRef == ownerRef && facts.Rounds > 0 {
			return facts.Rounds, true
		}
		// A settled entry step that led directly to this body's finish
		// proves that no call to the inner rounds took place.
		skipped := facts.Reason.Code == "accepted_verdict" && from.InvocationID == inv.ID &&
			inv.WorkflowRef == planRef(bodyPlan) && from.StageID == bodyPlan.Workflow.Definition.Entry
		return 0, skipped
	}

	// The first group may run before the outer repeat starts. Only its
	// actual predecessor can contribute, and only for the same pinned group.
	prev := t.predecessor(a, p)
	if prev == nil && p.Workflow.Definition.Entry != a.StageID {
		return 0, true
	}
	if prev != nil && prev.Kind == "call" {
		prefix := p.Calls[prev.StageID]
		if prefix != nil && slices.ContainsFunc(workflowPlans(prefix), func(sub *flow.Plan) bool { return planRef(sub) == ownerRef }) {
			n, ok := count(t.run.childForCall(prev.ID))
			if !ok {
				return 0, true
			}
			rounds = n
		}
	}
	for _, inv := range bodies {
		n, ok := count(inv)
		if !ok {
			return 0, true
		}
		rounds += n
	}
	return rounds, true
}

func (t *monitorTrace) lastRound(body *Invocation, p *flow.Plan) *MonitorRoundResult {
	if p == nil {
		return nil
	}
	finish := t.finish(body, p)
	if finish == nil {
		return nil
	}
	final := t.accepted(t.predecessor(finish, p), p)
	if final == nil {
		return nil
	}
	receipt := func(at *Attempt) MonitorRoundStep {
		inputs := make(map[string]ArtifactRef, len(at.Context.Inputs))
		for name, port := range at.Context.Inputs {
			inputs[name] = port.Ref
		}
		return MonitorRoundStep{Definition: t.run.Steps[at.StepID].Ref, AttemptID: at.ID, Verdict: at.Accepted.Verdict, Inputs: inputs, Outputs: at.Accepted.Outputs}
	}
	result := &MonitorRoundResult{Outputs: body.Outputs, Final: receipt(final)}
	for _, a := range t.run.Activations {
		if a == nil || a.InvocationID != body.ID {
			continue
		}
		if other := t.accepted(a, p); other != nil && other.ID != final.ID {
			result.Other = append(result.Other, receipt(other))
		}
	}
	return result
}

// Follow recorded predecessors of a step. A question may be the entry of a
// called workflow immediately after a completed repeat in its parent.
func (t *monitorTrace) precedingRepeat(at *Activation) *MonitorBranchFacts {
	seen := map[string]bool{}
	for at != nil && !seen[at.ID] {
		seen[at.ID] = true
		p, err := t.run.planForCompiled(t.root, at.InvocationID)
		if err != nil {
			return nil
		}
		prev := t.predecessor(at, p)
		if prev != nil {
			switch prev.Kind {
			case "repeat":
				return t.repeat(prev, p)
			case "call":
				return t.terminalReason(t.run.childForCall(prev.ID))
			case "choice":
				at = prev
			default:
				return nil
			}
		} else {
			if p.Workflow.Definition.Entry != at.StageID {
				return nil
			}
			inv := t.run.Invocations[at.InvocationID]
			at = t.run.Activations[inv.CallerActivationID]
		}
	}
	return nil
}
