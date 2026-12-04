package runtime

import (
	"fmt"
	"testing"

	"github.com/stenhigh/prifly/internal/flow"
)

func TestMonitorCompletedStepKeepsPriorRounds(t *testing.T) {
	t.Parallel()
	plan := func(id string) *flow.Plan {
		return &flow.Plan{Profile: flow.CoreProfile, Workflow: flow.WorkflowRevision{ID: id, Version: "1", AllowedOutcomes: []string{"succeeded"}}, Digest: "digest-" + id}
	}
	root, review, body := plan("root"), plan("review"), plan("body")
	done := flow.Stage{Kind: "finish", Outcome: "succeeded"}
	finalRef := flow.Ref{ID: "final"}
	root.Workflow.Definition.Entry = "inspect"
	root.Workflow.Definition.Stages = map[string]flow.Stage{
		"inspect": {Kind: "call", WorkflowRef: planRef(review), On: map[string]string{"succeeded": "save"}},
		"save":    {Kind: "step", StepRef: finalRef, On: map[string]string{"pass": "done"}},
		"done":    done,
	}
	root.Calls = map[string]*flow.Plan{"inspect": review}
	review.Workflow.Definition.Entry = "round"
	review.Workflow.Definition.Stages = map[string]flow.Stage{
		"round": {Kind: "repeat", BodyWorkflowRef: planRef(body), OnComplete: map[string]string{"succeeded": "clean"}},
		"clean": done,
	}
	review.Repeats = map[string]*flow.Plan{"round": body}
	outcome, seen, one := "succeeded", Observation{}, int64(1)
	r := Run{ID: "run", SchemaVersion: "core-state/41", RootInvocationID: "root", WorkflowRef: planRef(root), Outcome: &outcome}
	r.Invocations = map[string]*Invocation{
		"root":   {ID: "root", RunID: r.ID, Status: "completed", Outcome: &outcome, WorkflowRef: planRef(root)},
		"review": {ID: "review", RunID: r.ID, ParentInvocationID: "root", CallerActivationID: "inspect", Status: "completed", Outcome: &outcome, WorkflowRef: planRef(review)},
		"body":   {ID: "body", RunID: r.ID, ParentInvocationID: "review", CallerActivationID: "round", Status: "completed", Outcome: &outcome, WorkflowRef: planRef(body), Iteration: &one, Settled: &seen},
	}
	d := &RepeatDecision{RunID: r.ID, InvocationID: "review", ActivationID: "round", StageID: "round", WorkflowRef: planRef(review), BodyInvocationID: "body", Iteration: 1, BodyStatus: "completed", BodyOutcome: &outcome, Route: "on_complete", NextStageID: "clean"}
	r.Activations = map[string]*Activation{
		"inspect": {ID: "inspect", StageID: "inspect", InvocationID: "root", Kind: "call", Status: "completed"},
		"save":    {ID: "save", StageID: "save", InvocationID: "root", Kind: "step", StepID: "saved", Status: "completed"},
		"done":    {ID: "done", StageID: "done", InvocationID: "root", Kind: "finish", Status: "completed"},
		"round":   {ID: "round", StageID: "round", InvocationID: "review", Kind: "repeat", Status: "completed", Repeat: &RepeatProgress{IterationCount: 1, CurrentBodyInvocationID: "body", LastDecision: d}},
		"clean":   {ID: "clean", StageID: "clean", InvocationID: "review", Kind: "finish", Status: "completed"},
	}
	r.Steps = map[string]*Step{"saved": {ID: "saved", ActivationID: "save", Ref: finalRef, Verdict: "pass", AttemptIDs: []string{"accepted"}}}
	r.Attempts = map[string]*Attempt{"accepted": {ID: "accepted", StepID: "saved", ActivationID: "save", Settled: &seen, Accepted: &Result{RunID: r.ID, StepInstanceID: "saved", AttemptID: "accepted", Verdict: "pass"}}}
	trace := monitorTrace{root: root, run: r}
	local := trace.terminal(r.Invocations["review"])
	if local == nil || local.Rounds != 1 || local.RoundScope == "" {
		t.Fatalf("fixture lacks its completed review round: %+v", local)
	}
	final := trace.terminal(r.Invocations["root"])
	if final == nil || final.Rounds != 1 || final.RoundScope != local.RoundScope || final.Reason.AttemptID != "accepted" || final.LastRound != nil || final.Limit != 0 {
		t.Fatalf("final step lost its own reason or the preceding review count: %+v", final)
	}
	delete(r.Invocations, "body")
	final = trace.terminal(r.Invocations["root"])
	if final == nil || final.Rounds != 0 || final.Reason.AttemptID != "accepted" {
		t.Fatalf("an incomplete review changed the final step's cause: %+v", final)
	}
}

func TestMonitorSeriesCountsExecutedInnerRounds(t *testing.T) {
	t.Parallel()
	for _, more := range []bool{false, true} {
		t.Run(fmt.Sprintf("followup=%t", more), func(t *testing.T) {
			t.Parallel()
			pin := func(id string) *flow.Plan {
				return &flow.Plan{Profile: flow.CoreProfile, Workflow: flow.WorkflowRevision{ID: id, Version: "1", AllowedOutcomes: []string{"partial", "rejected"}}, Digest: "digest-" + id}
			}
			batch, group, follow, unit := pin("batch"), pin("group"), pin("follow"), pin("unit")
			end := flow.Stage{Kind: "finish", Outcome: "partial"}
			repeat := func(body *flow.Plan) flow.Stage {
				return flow.Stage{Kind: "repeat", BodyWorkflowRef: planRef(body), MaxIterations: 3, OnLimit: "end", OnComplete: map[string]string{"rejected": "end"}}
			}
			call := func(child *flow.Plan, next string) flow.Stage {
				return flow.Stage{Kind: "call", WorkflowRef: planRef(child), On: map[string]string{"partial": next}}
			}
			batch.Workflow.Definition.Entry = "initial"
			batch.Workflow.Definition.Stages = map[string]flow.Stage{"initial": call(group, "followup"), "followup": repeat(follow), "end": end}
			batch.Calls, batch.Repeats = map[string]*flow.Plan{"initial": group}, map[string]*flow.Plan{"followup": follow}
			group.Workflow.Definition.Entry = "units"
			group.Workflow.Definition.Stages = map[string]flow.Stage{"units": repeat(unit), "end": end}
			group.Repeats = map[string]*flow.Plan{"units": unit}
			askRef := flow.Ref{ID: "ask"}
			follow.Workflow.Definition.Entry = "ask"
			follow.Workflow.Definition.Stages = map[string]flow.Stage{"ask": {Kind: "step", StepRef: askRef, On: map[string]string{"fail": "declined", "pass": "next"}}, "next": call(group, "end"), "declined": {Kind: "finish", Outcome: "rejected"}, "end": end}
			follow.Calls = map[string]*flow.Plan{"next": group}
			seen := Observation{}
			r := Run{ID: "run", SchemaVersion: "core-state/41", RootInvocationID: "root", WorkflowRef: planRef(batch), Invocations: map[string]*Invocation{}, Activations: map[string]*Activation{}, Steps: map[string]*Step{}, Attempts: map[string]*Attempt{}}
			invoke := func(id, parent, caller string, p *flow.Plan, outcome string) *Invocation {
				inv := &Invocation{ID: id, RunID: r.ID, ParentInvocationID: parent, CallerActivationID: caller, WorkflowRef: planRef(p), Status: "completed", Settled: &seen, Outcome: &outcome}
				r.Invocations[id] = inv
				return inv
			}
			activate := func(inv *Invocation, id, kind string) *Activation {
				a := &Activation{ID: inv.ID + "/" + id, InvocationID: inv.ID, StageID: id, Kind: kind, Status: "completed", Settled: &seen}
				r.Activations[a.ID] = a
				return a
			}
			body := func(a *Activation, p, child *flow.Plan, n int64, outcome, route string) *Invocation {
				id := fmt.Sprintf("%s/%d", a.ID, n)
				inv := invoke(id, a.InvocationID, a.ID, child, outcome)
				inv.Iteration = &n
				a.Repeat = &RepeatProgress{IterationCount: n, CurrentBodyInvocationID: id, LastDecision: &RepeatDecision{RunID: r.ID, InvocationID: a.InvocationID, ActivationID: a.ID, StageID: a.StageID, WorkflowRef: planRef(p), BodyInvocationID: id, Iteration: n, BodyStatus: "completed", BodyOutcome: inv.Outcome, Route: route, NextStageID: "end"}}
				return inv
			}
			series := func(parent *Invocation, id string) *Invocation {
				caller := activate(parent, id, "call")
				inv := invoke(caller.ID, parent.ID, caller.ID, group, "partial")
				round := activate(inv, "units", "repeat")
				for n := int64(1); n <= 3; n++ {
					body(round, group, unit, n, "partial", "on_limit")
				}
				activate(inv, "end", "finish")
				return inv
			}
			root := invoke("root", "", "", batch, "partial")
			first := series(root, "initial")
			outer := activate(root, "followup", "repeat")
			outcome, route, verdict, finish, want := "rejected", "on_complete", "fail", "declined", 3
			if more {
				outcome, route, verdict, finish, want = "partial", "on_limit", "pass", "end", 6
			}
			item := body(outer, batch, follow, 1, outcome, route)
			ask := activate(item, "ask", "step")
			ask.StepID = "question"
			r.Steps[ask.StepID] = &Step{ID: ask.StepID, ActivationID: ask.ID, Ref: askRef, Verdict: verdict, AttemptIDs: []string{"answer"}}
			r.Attempts["answer"] = &Attempt{ID: "answer", StepID: ask.StepID, ActivationID: ask.ID, Settled: &seen, Accepted: &Result{RunID: r.ID, StepInstanceID: ask.StepID, AttemptID: "answer", Verdict: verdict}}
			if more {
				series(item, "next")
			}
			activate(item, finish, "finish")
			activate(root, "end", "finish")
			trace := monitorTrace{run: r, root: batch}
			facts := trace.terminal(root)
			if facts == nil || facts.Rounds != want || facts.Limit != 0 || facts.Reason.ActivationID != outer.ID {
				t.Fatalf("wrong series result: want %d recorded rounds, got %+v", want, facts)
			}
			delete(r.Invocations, first.ID+"/units/2")
			facts = trace.terminal(root)
			if facts == nil || facts.Rounds != 0 || facts.Reason.ActivationID != outer.ID {
				t.Fatalf("incomplete series reported exact rounds %+v", facts)
			}
		})
	}
}

// The issue's two Runs use the same sealed control path. The names here differ
// deliberately: a finish label, an attempt count or a carried result is not a route.
func TestMonitorBranchTraceThroughReviewLimit(t *testing.T) {
	t.Parallel()
	for _, continued := range []bool{false, true} {
		t.Run(fmt.Sprintf("continued=%t", continued), func(t *testing.T) {
			t.Parallel()
			pin := func(id string) *flow.Plan {
				return &flow.Plan{Profile: flow.CoreProfile, Workflow: flow.WorkflowRevision{ID: id, Version: "1", AllowedOutcomes: []string{"partial"}}, Digest: "digest-" + id}
			}
			root, batch, round := pin("root"), pin("batch"), pin("round")
			fixRef, reviewRef := flow.Ref{ID: "repair-def"}, flow.Ref{ID: "check-def"}
			root.Workflow.Definition.Stages = map[string]flow.Stage{"call": {Kind: "call", WorkflowRef: planRef(batch), On: map[string]string{"partial": "stop"}}, "stop": {Kind: "finish", Outcome: "partial"}, "commit": {Kind: "step"}, "done": {Kind: "finish", Outcome: "succeeded"}}
			batch.Workflow.Definition.Stages = map[string]flow.Stage{"loop": {Kind: "repeat", BodyWorkflowRef: planRef(round), MaxIterations: 8, LimitConfiguration: "rounds", OnLimit: "limit"}, "limit": {Kind: "finish", Outcome: "partial"}}
			round.Workflow.Definition.Stages = map[string]flow.Stage{"check": {Kind: "step", StepRef: reviewRef, On: map[string]string{"pass": "repair"}}, "repair": {Kind: "step", StepRef: fixRef, On: map[string]string{"pass": "end"}}, "end": {Kind: "finish", Outcome: "partial"}}
			root.Calls = map[string]*flow.Plan{"call": batch}
			batch.Repeats = map[string]*flow.Plan{"loop": round}
			partial := "partial"
			observed := Observation{}
			r := Run{ID: "test", SchemaVersion: "core-state/41", RootInvocationID: "root", Status: "completed", Outcome: &partial, WorkflowRef: planRef(root),
				Invocations: map[string]*Invocation{}, Activations: map[string]*Activation{}, Steps: map[string]*Step{}, Attempts: map[string]*Attempt{},
				WorkflowConfigurations: map[string]*EffectiveConfiguration{batch.Digest: {WorkflowRef: planRef(batch), Inputs: map[string]ConfigurationValue{"rounds": {Value: []byte("3")}}}}}
			r.Invocations["root"] = &Invocation{ID: "root", RunID: r.ID, WorkflowRef: planRef(root), Status: "completed", Settled: &observed, Outcome: &partial}
			r.Invocations["batch"] = &Invocation{ID: "batch", RunID: r.ID, ParentInvocationID: "root", CallerActivationID: "call", WorkflowRef: planRef(batch), Status: "completed", Settled: &observed, Outcome: &partial}
			activation := func(id, inv, kind string) *Activation {
				a := &Activation{ID: id, StageID: id, InvocationID: inv, Kind: kind, Status: "completed", Settled: &observed}
				r.Activations[id] = a
				return a
			}
			activation("call", "root", "call")
			activation("stop", "root", "finish")
			a := activation("loop", "batch", "repeat")
			activation("limit", "batch", "finish")
			for i := int64(1); i <= 3; i++ {
				id := fmt.Sprintf("body-%d", i)
				r.Invocations[id] = &Invocation{ID: id, RunID: r.ID, ParentInvocationID: "batch", CallerActivationID: a.ID, WorkflowRef: planRef(round), Iteration: &i, Status: "completed", Settled: &observed, Outcome: &partial}
			}
			d := RepeatDecision{RunID: r.ID, InvocationID: "batch", ActivationID: a.ID, StageID: "loop", WorkflowRef: planRef(batch), BodyInvocationID: "body-3", Iteration: 3, BodyStatus: "completed", BodyOutcome: &partial, Route: "on_limit", NextStageID: "limit"}
			a.Repeat = &RepeatProgress{IterationCount: 3, CurrentBodyInvocationID: "body-3", LastDecision: &d}
			artifact := func(id string) ArtifactRef { return ArtifactRef{ArtifactID: id, Revision: 1, Digest: "digest-" + id} }
			gate, old, changed := artifact("gate"), artifact("before"), artifact("after")
			body := r.Invocations["body-3"]
			body.Outputs = map[string]ArtifactRef{"gate": gate, "implementation": changed}
			activation("end", body.ID, "finish")
			receipt := func(stage string, ref flow.Ref, outputs map[string]ArtifactRef) *Attempt {
				a := activation(stage, body.ID, "step")
				a.StepID = "step-" + stage
				id := "attempt-" + stage
				r.Steps[a.StepID] = &Step{ID: a.StepID, ActivationID: a.ID, Ref: ref, Verdict: "pass", AttemptIDs: []string{id}, Outputs: outputs}
				at := &Attempt{ID: id, StepID: a.StepID, ActivationID: a.ID, Settled: &observed, Context: ContextManifest{Inputs: map[string]LocalPort{"implementation": {Ref: old}}}, Accepted: &Result{RunID: r.ID, AttemptID: id, StepInstanceID: a.StepID, Verdict: "pass", Outputs: outputs}}
				r.Attempts[id] = at
				return at
			}
			receipt("check", reviewRef, map[string]ArtifactRef{"gate": gate})
			fix := receipt("repair", fixRef, map[string]ArtifactRef{"implementation": changed})
			fix.Context.Inputs["gate"] = LocalPort{Ref: gate}
			r.Attempts["retry"] = &Attempt{ID: "retry", StepID: fix.StepID, Settled: &observed}
			r.Steps[fix.StepID].AttemptIDs = []string{"retry", fix.ID}
			if continued {
				r.Recovery = &RecoveryProvenance{SourceRunID: "old", Reused: make([]RecoveryReuse, 23)}
			}
			trace := monitorTrace{run: r, root: root}
			f := trace.terminal(r.Invocations["root"])
			if f == nil || f.Rounds != 3 || f.Limit != 3 || f.LastRound == nil || f.LastRound.Final.AttemptID != fix.ID || f.LastRound.Final.Definition != fixRef || f.Reason.Code != "repeat_limit" || f.Reason.ActivationID != a.ID {
				t.Fatalf("wrong terminal cause %+v", f)
			}
			for _, stage := range []string{"commit", "done"} {
				if r.Activations[stage] != nil {
					t.Fatalf("unexecuted stage %s", stage)
				}
			}
			// When a later review routes to the finish, the fix is no longer the final result.
			repairStage := round.Workflow.Definition.Stages["repair"]
			repairStage.On["pass"] = "checked-again"
			round.Workflow.Definition.Stages["checked-again"] = flow.Stage{Kind: "step", StepRef: reviewRef, On: map[string]string{"pass": "end"}}
			later := receipt("checked-again", reviewRef, map[string]ArtifactRef{"gate": artifact("new-gate")})
			later.Context.Inputs["implementation"] = LocalPort{Ref: changed}
			if f = trace.terminal(r.Invocations["root"]); f == nil || f.LastRound == nil || f.LastRound.Final.AttemptID != later.ID {
				t.Fatalf("ignored a later review %+v", f)
			}
			delete(r.Activations, "checked-again")
			repairStage.On["pass"] = "end"
			delete(fix.Context.Inputs, "gate")
			if f = trace.terminal(r.Invocations["root"]); f == nil || f.LastRound == nil || f.LastRound.Final.Inputs["gate"] != (ArtifactRef{}) {
				t.Fatalf("unsupported fix claim %+v", f)
			}
			delete(r.Invocations, "body-2")
			if f = trace.terminal(r.Invocations["root"]); f != nil {
				t.Fatalf("counted incomplete history %+v", f)
			}
		})
	}
}
