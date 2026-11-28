package runtime

import (
	"testing"

	"github.com/stenhigh/prifly/internal/flow"
)

func TestEpicGraphRejectsInvalidDependencies(t *testing.T) {
	t.Parallel()
	tests := map[string]func([]EpicTaskDefinition){
		"duplicate": func(tasks []EpicTaskDefinition) { tasks[1].ID = tasks[0].ID },
		"unknown":   func(tasks []EpicTaskDefinition) { tasks[1].DependsOn = []string{"missing"} },
		"cycle":     func(tasks []EpicTaskDefinition) { tasks[0].DependsOn = []string{"d"} },
	}
	for name, modify := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			plan := exampleEpicPlan()
			modify(plan.Tasks)
			if err := validateEpicPlan(plan); refusalCode(err) != "epic_graph_invalid" {
				t.Fatalf("invalid graph was not refused: %v", err)
			}
		})
	}
}

func TestEpicGraphWaitsForBothConfirmedDependencies(t *testing.T) {
	t.Parallel()
	plan := exampleEpicPlan()
	if err := validateEpicPlan(plan); err != nil {
		t.Fatal(err)
	}
	epic := newEpic(plan, "authority:test", "project:test")
	if blocked := epic.blockers(plan.Tasks[3]); len(blocked) != 2 {
		t.Fatalf("expected two blockers, got %v", blocked)
	}
	epic.Tasks["b"].Confirmation = &EpicConfirmation{RunID: "run:b"}
	if blocked := epic.blockers(plan.Tasks[3]); len(blocked) != 1 || blocked[0] != "c" {
		t.Fatalf("expected C to block D, got %v", blocked)
	}
	epic.Tasks["c"].Confirmation = &EpicConfirmation{RunID: "run:c"}
	if blocked := epic.blockers(plan.Tasks[3]); len(blocked) != 0 {
		t.Fatalf("D is still blocked after both confirmations: %v", blocked)
	}
}

func TestEpicRetainsKnownRunAndChatWhenRetrying(t *testing.T) {
	t.Parallel()
	epic := newEpic(exampleEpicPlan(), "authority:test", "project:test")
	task := epic.Tasks["a"]
	task.Chat = &EpicChat{ID: "chat:a", OperationID: "operation:a", Status: "ready"}
	task.RunID = "run:a"
	rejected := "rejected"
	facts := map[string]epicRunFact{"a": {run: Run{ID: task.RunID, Status: "completed", Outcome: &rejected}}}
	request := EpicCommand{Action: "retry", TaskID: "a", Reason: "operator approved another Run"}
	if _, err := transformEpic(&epic, request, facts); err != nil {
		t.Fatal(err)
	}
	if task.Chat.ID != "chat:a" || task.RunID != "" || len(task.RunHistory) != 1 || task.RunHistory[0] != "run:a" {
		t.Fatalf("retry did not retain history and the chat: %+v", task)
	}
	for _, action := range []string{"chat-unavailable", "replace-chat"} {
		if _, err := transformEpic(&epic, EpicCommand{Action: action, TaskID: "a", Reason: "closed by host"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if task.Chat != nil || len(task.ChatHistory) != 1 || task.ChatHistory[0].ID != "chat:a" {
		t.Fatalf("replacement did not retain the original chat: %+v", task)
	}
}

func TestEpicCancellationWaitsForChatReconciliation(t *testing.T) {
	t.Parallel()
	epic := newEpic(exampleEpicPlan(), "authority:test", "project:test")
	epic.Tasks["a"].Chat = &EpicChat{OperationID: "operation:a", Status: "unknown"}
	if _, err := transformEpic(&epic, EpicCommand{Action: "cancel"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := settleEpic(&epic, nil); err == nil || epic.Status != "cancelling" {
		t.Fatalf("unknown operation must prevent cancellation from settling: %s, %v", epic.Status, err)
	}
	if _, err := transformEpic(&epic, EpicCommand{Action: "chat-created", TaskID: "a", OperationID: "operation:a", ChatID: "chat:a"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := settleEpic(&epic, nil); err != nil || epic.Status != "cancelled" {
		t.Fatalf("known operation should allow cancellation to settle: %s, %v", epic.Status, err)
	}
}

func TestEpicConfirmationRejectsWrongRunArtifactAndVerifier(t *testing.T) {
	t.Parallel()
	definition := exampleEpicPlan().Tasks[0]
	succeeded := "succeeded"
	artifact := ArtifactRef{ArtifactID: "artifact:confirmed", Revision: 1, Digest: definition.Result.Schema.Digest}
	run := Run{ID: "run:a", Status: "completed", Outcome: &succeeded, Outputs: map[string]ArtifactRef{"report": artifact}}
	task := EpicTaskState{RunID: run.ID}
	confirmation := EpicConfirmation{RunID: run.ID, Result: artifact, Verifier: "check", Evidence: []byte(`{"checked":true}`)}
	for _, changed := range []EpicConfirmation{
		{RunID: "run:old", Result: artifact, Verifier: "check", Evidence: confirmation.Evidence},
		{RunID: run.ID, Result: artifact, Verifier: "other", Evidence: confirmation.Evidence},
		{RunID: run.ID, Result: ArtifactRef{ArtifactID: "artifact:other"}, Verifier: "check", Evidence: confirmation.Evidence},
	} {
		if err := acceptEpicConfirmation(&task, definition.Result, run, &changed); refusalCode(err) != "epic_confirmation_invalid" {
			t.Fatalf("unexpected confirmation result: %v", err)
		}
	}
	if err := acceptEpicConfirmation(&task, definition.Result, run, &confirmation); err != nil {
		t.Fatal(err)
	}
}

func exampleEpicPlan() EpicPlan {
	binding := EpicResultContract{Output: "report", Schema: flow.Ref{
		ID: "test:schema/report", Version: "1.0.0",
		Digest: "sha256:1111111111111111111111111111111111111111111111111111111111111111",
	}, Verifier: "check"}
	definition := func(id string, dependencies ...string) EpicTaskDefinition {
		return EpicTaskDefinition{ID: id, Description: "Produce a checked report", DependsOn: dependencies,
			Launches: []string{"report"}, Result: binding}
	}
	return EpicPlan{SchemaVersion: EpicPlanVersion, OrchestratorRunID: "run:orchestrator", CompletionStage: "wait", ApprovedBy: "owner",
		Host: "fixture", Parallelism: 2, Answerers: []string{"owner"}, Tasks: []EpicTaskDefinition{
			definition("a"), definition("b", "a"), definition("c", "a"), definition("d", "b", "c"),
		}}
}
