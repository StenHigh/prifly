package runtime

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/local"
)

func TestEpicContinuationShowsCurrentDecisionAndTerminalReason(t *testing.T) {
	t.Parallel()
	plan := exampleEpicPlan()
	epic := newEpic(plan, "authority", "project")
	task := epic.Tasks["a"]
	task.Chat = &EpicChat{ID: "chat:a", Status: "ready"}
	task.RunID = "run:latest"
	task.RunHistory = []string{"run:original"}
	run := Run{ID: task.RunID, Fork: &ForkProvenance{SourceRunID: "run:original"}, Status: "ready"}

	if status, _ := epicTaskStatus(epic, task, run, nil); status != "working" {
		t.Fatalf("active continuation is %s", status)
	}
	run.PendingDecision = &DecisionRequest{}
	if status, _ := epicTaskStatus(epic, task, run, nil); status != "waiting_human" {
		t.Fatalf("continuation with a decision is %s", status)
	}
	run.PendingDecision = nil
	run.Status = "completed"
	run.Diagnostics = []Diagnostic{{Severity: "error", Message: "A previous technical retry recovered"}}
	run.Attempts = map[string]*Attempt{
		"prior": {AdmittedVersion: 2, Accepted: &Result{Verdict: "needs_revision", Summary: "Earlier report"}},
		"final": {AdmittedVersion: 4, Accepted: &Result{Verdict: "fail", Summary: "Last report"}},
	}
	for _, outcome := range []string{"partial", "rejected"} {
		run.Outcome = &outcome
		if status, reason := epicTaskStatus(epic, task, run, nil); status != "waiting_retry" || reason != "Last report" {
			t.Fatalf("%s continuation has %q, %q", outcome, status, reason)
		}
	}
	outcome := "succeeded"
	run.Outcome = &outcome
	if status, _ := epicTaskStatus(epic, task, run, nil); status != "waiting_confirmation" {
		t.Fatalf("successful continuation is %s", status)
	}
}

func TestEpicContinuationShowsTechnicalErrorHandledByWorkflow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, workflow := coreDriverFixture(t, "nonzero")
	runID := coreDriverStart(t, e, workflow)
	if err := e.Drive(ctx, runID); err != nil {
		t.Fatal(err)
	}
	run := driverRun(t, e, runID)
	if run.Status != "completed" || run.Outcome == nil || *run.Outcome != "rejected" || len(run.Diagnostics) != 1 || run.Diagnostics[0].Code != "nonzero_exit" {
		t.Fatalf("expected an execution error routed to a rejected outcome")
	}
	run.Fork = &ForkProvenance{SourceRunID: "run:original"}
	if got := epicRetryReason(run); got != run.Diagnostics[0].Message {
		t.Fatalf("rejected continuation reason = %q, want %q", got, run.Diagnostics[0].Message)
	}
}

func TestEpicContinuationChoosesLatestNonpassingEvidence(t *testing.T) {
	t.Parallel()
	older := Observation{UTC: "2026-01-01T00:00:01Z"}
	failure := Observation{UTC: "2026-01-01T00:00:02Z"}
	newer := Observation{UTC: "2026-01-01T00:00:03Z"}
	run := Run{
		Status: "completed",
		Fork:   &ForkProvenance{SourceRunID: "run:original"},
		Activations: map[string]*Activation{
			"stage": {Status: "failed", Settled: &failure},
		},
		Diagnostics: []Diagnostic{
			{ActivationID: "stage", Severity: "error", Message: "Earlier technical retry", Observed: older},
			{ActivationID: "stage", Severity: "error", Message: "Final technical failure", Observed: failure},
		},
		Attempts: map[string]*Attempt{
			"report": {AdmittedVersion: 2, Settled: &older, Accepted: &Result{Verdict: "fail", Summary: "Accepted report"}},
		},
	}
	if got := epicRetryReason(run); got != "Final technical failure" {
		t.Fatalf("reason after technical failure = %q", got)
	}
	run.Attempts["report"].Settled = &newer
	if got := epicRetryReason(run); got != "Accepted report" {
		t.Fatalf("reason after accepted report = %q", got)
	}
	run.Diagnostics = run.Diagnostics[:1]
	run.Attempts = nil
	if got := epicRetryReason(run); got == "Earlier technical retry" {
		t.Fatalf("reason used the diagnostic from a retry before final settlement")
	}
}

func TestEpicContinuationAdmitsOneRunIntoLastSlot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := artifactEngine(t)
	plan := exampleEpicPlan()
	plan.Parallelism = 1
	epic := newEpic(plan, e.Installation.ID, e.Config.ID)
	var runs [2]Run
	var bindings [2]EpicRunBinding
	for i, id := range []string{"a", "b"} {
		run := Run{ID: "run:" + id, AuthorityID: e.Installation.ID, ProjectID: e.Config.ID,
			SchemaVersion: StateVersion, Profile: flow.Profile, Status: "ready"}
		data, err := canonical(run)
		if err != nil {
			t.Fatal(err)
		}
		seed, err := e.Store.Apply(ctx, local.Command{ID: "seed:" + id, Actor: e.owner, RunID: run.ID,
			Payload: json.RawMessage(`{}`), Mode: local.CommandCAS, ExpectedVersion: new(int64)}, func(local.Snapshot) (local.Change, error) {
			return local.Change{Data: data, Events: []local.EventInput{{Type: "run.created", Data: json.RawMessage(`{}`)}}}, nil
		})
		if err != nil || seed.Receipt.Rejection != nil {
			t.Fatalf("seed Run %s: %+v, %v", id, seed.Receipt, err)
		}
		task := epic.Tasks[id]
		task.Chat = &EpicChat{ID: "chat:" + id, Status: "waiting_capacity"}
		task.RunID = run.ID
		runs[i] = run
		bindings[i] = EpicRunBinding{OrchestratorID: plan.OrchestratorRunID, TaskID: id, ChatID: task.Chat.ID, Host: plan.Host}
	}
	data, err := canonical(epic)
	if err != nil {
		t.Fatal(err)
	}
	seed, err := e.Store.ApplyAuthority(ctx, local.AuthorityCommand{
		ID: "seed:epic", Actor: e.owner, Key: epicKey(plan.OrchestratorRunID), Payload: json.RawMessage(`{}`),
	}, func(local.AuthoritySnapshot) (local.AuthorityChange, error) {
		return local.AuthorityChange{Data: data}, nil
	})
	if err != nil || seed.Receipt.Rejection != nil {
		t.Fatalf("seed epic: %+v, %v", seed.Receipt, err)
	}

	var allowed [2]bool
	var failures [2]error
	var drivers sync.WaitGroup
	for i := range runs {
		drivers.Go(func() {
			allowed[i], failures[i] = e.admitEpicContinuation(ctx, bindings[i], runs[i])
		})
	}
	drivers.Wait()
	if failures[0] != nil || failures[1] != nil || allowed[0] == allowed[1] {
		t.Fatalf("one continuation may take the slot: allowed %v, errors %v", allowed, failures)
	}
	current, _, err := e.readEpic(ctx, plan.OrchestratorRunID)
	if err != nil {
		t.Fatal(err)
	}
	for i, binding := range bindings {
		if ready := current.Tasks[binding.TaskID].Chat.Status == "ready"; ready != allowed[i] {
			t.Fatalf("%s: restored admission = %t, want %t", binding.TaskID, ready, allowed[i])
		}
	}
}

func TestEpicContinuationCanReplaceCancelledSourceBeforeSlotAdmission(t *testing.T) {
	t.Parallel()
	epic := newEpic(exampleEpicPlan(), "authority", "project")
	task := epic.Tasks["a"]
	task.Chat = &EpicChat{ID: "chat:a", Status: "waiting_capacity"}
	task.RunID = "run:cancelled"
	source := Run{ID: task.RunID, Status: "cancelled"}
	if status, _ := epicTaskStatus(epic, task, source, nil); status != "waiting_retry" {
		t.Fatalf("cancelled Run status = %q", status)
	}
	if err := checkEpicBindingSettlement(source); err != nil {
		t.Fatalf("cancelled Run should be settled: %v", err)
	}
	if err := checkEpicBindingTask(epic, task, source.ID); err != nil {
		t.Fatalf("the same chat should accept another continuation: %v", err)
	}
}
