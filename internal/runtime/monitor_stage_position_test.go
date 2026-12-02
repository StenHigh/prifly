package runtime

import (
	"reflect"
	"testing"
)

func TestMonitorStagePositionDuringParallelWork(t *testing.T) {
	t.Parallel()
	r := Run{Status: "running", Attempts: map[string]*Attempt{"ask": {ActivationID: "right"}}, Activations: map[string]*Activation{
		"left": {StageID: "build"}, "right": {StageID: "review"},
	}}
	board := &MonitorBoard{Stages: []MonitorStage{
		{StageID: "review", Attempts: []MonitorAttempt{{ID: "ask"}}},
		{StageID: "build", Attempts: []MonitorAttempt{{ID: "compile"}}},
		{StageID: "parallel", Kind: "parallel"},
	}}
	check := func(kind string, stages ...string) {
		t.Helper()
		got := monitorStagePosition(r, board)
		if got == nil || got.Kind != kind || !reflect.DeepEqual(got.Stages, stages) {
			t.Fatalf("want %s %v, got %+v", kind, stages, got)
		}
	}
	check("current", "build", "review")
	r.PendingDecision = &DecisionRequest{AttemptID: "ask"}
	check("question", "review")
	r.PendingDecision.AttemptID = "absent"
	if got := monitorStagePosition(r, board); got != nil {
		t.Fatalf("unrelated step shown for question: %+v", got)
	}
	r.PendingDecision = &DecisionRequest{OwnerTarget: &OwnerAttemptTarget{ActivationID: "left"}}
	check("question", "build")
	r.PendingDecision = nil
	r.Status = "failed"
	r.Diagnostics = []Diagnostic{{ID: "d", Severity: "error", AttemptID: "ask"}}
	check("stopped", "review")
}
