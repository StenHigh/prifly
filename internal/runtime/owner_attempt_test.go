package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stenhigh/prifly/internal/flow"
)

// The automatic repeat and its owner-controlled continuation use the same
// work definition. Reaching the automatic boundary must not dispatch it twice.
func ownerAttemptFixture(t *testing.T, limit int64) (*Engine, map[string]any, StartOptions) {
	t.Helper()
	e, workflow, _, options := repeatFixture(t, "commit-pass", "partial", limit, 1<<30)
	// This integration fixture starts a real worker for each approved target.
	worker := e.Config.Configuration.Executors["test:step/driver"]
	worker.TimeoutMS = 120000
	e.Config.Configuration.Executors["test:step/driver"] = worker
	workflow["limits"].(map[string]any)["max_step_instances"] = limit
	workflow["limits"].(map[string]any)["max_control_transitions"] = 3*limit + 3
	workflow["schema_version"] = "10"
	stages := choiceStages(workflow)
	automatic := stages["work"].(map[string]any)
	automatic["on_limit"] = "owner"
	stages["owner"] = map[string]any{
		"kind": "owner_attempt", "decision_id": "continue",
		"body_workflow_ref": automatic["body_workflow_ref"],
		"action_stage":      "work", "target_input": "source", "report_input": "source",
		"initial_bindings": map[string]any{"source": map[string]any{"from": "stage_output", "stage_id": "work", "port": "report"}},
		"next_bindings":    map[string]any{"source": map[string]any{"from": "iteration_output", "port": "report"}},
		"continue_on":      []string{"partial"}, "on_complete": map[string]any{}, "on_stop": "done",
	}
	owner := stages["owner"].(map[string]any)
	for _, field := range []string{"initial_bindings", "next_bindings"} {
		for name, binding := range automatic["initial_bindings"].(map[string]any) {
			if name != "source" {
				owner[field].(map[string]any)[name] = binding
			}
		}
	}
	decision := DecisionDefinition{
		SchemaVersion: DecisionDefinitionVersion, ID: "continue", Title: "Process this result once?", Phase: "runtime",
		Choices:     []DecisionChoice{{ID: "allow", Title: "Allow", Value: json.RawMessage("true")}, {ID: "stop", Title: "Stop", Value: json.RawMessage("false")}},
		Sensitivity: "scope-changing", Destination: DecisionDestination{Kind: "session_context", Name: "continue"},
	}
	catalog := DecisionCatalog{SchemaVersion: DecisionCatalogVersion, Decisions: []DecisionDefinition{decision}}
	digest, err := DecisionCatalogDigest(catalog)
	if err != nil {
		t.Fatal(err)
	}
	options.DecisionCatalog = &catalog
	options.DecisionSheet = &DecisionSheet{SchemaVersion: DecisionSheetVersion, CatalogDigest: digest, ProfileSource: "none", Records: []DecisionRecord{}}
	return e, workflow, options
}

func TestOwnerAttemptWaitsAfterOneAutomaticResult(t *testing.T) {
	t.Parallel()
	e, workflow, options := ownerAttemptFixture(t, 1)
	runID := choiceStart(t, e, workflow, options)
	if err := e.Drive(context.Background(), runID); err != nil {
		t.Fatal(err)
	}
	run := driverRun(t, e, runID)
	if run.PendingDecision == nil || run.PendingDecision.DecisionID != "continue" || len(run.Attempts) != 1 {
		t.Fatalf("after automatic boundary: pending=%+v attempts=%d", run.PendingDecision, len(run.Attempts))
	}
	if err := validatePublic(t, "CoreRunStateV46", run); err != nil {
		t.Fatal(err)
	}
	if err := validatePublic(t, "DecisionRequestV3", run.PendingDecision); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	injected := *run.PendingDecision
	injected.SchemaVersion = DecisionRequestVersion
	if _, err := e.RequestDecision(ctx, injected); refusalCode(err) != "decision_request_unsupported" {
		t.Fatalf("executor supplied a controller target: %v", err)
	}
	first := ownerAnswer(t, e, run, "true")
	if _, err := e.AnswerDecision(ctx, first); err != nil {
		t.Fatal(err)
	}
	// Reopening between consent and admission must not consume another permission.
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(e.Root, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	e = reopened
	if err := e.Drive(ctx, runID); err != nil {
		t.Fatal(err)
	}
	run = driverRun(t, e, runID)
	if len(run.Attempts) != 2 || run.PendingDecision == nil || run.DecisionLedger[0].AuthorizedAttemptID == "" {
		t.Fatalf("after consent: attempts=%d ledger=%+v", len(run.Attempts), run.DecisionLedger)
	}
	stop := ownerAnswer(t, e, run, "false")
	first.ExpectedRunVersion = stop.ExpectedRunVersion
	if _, err := e.AnswerDecision(ctx, first); refusalCode(err) != "decision_conflict" {
		t.Fatalf("stale request with current version: %v", err)
	}
	if _, err := e.AnswerDecision(ctx, stop); err != nil {
		t.Fatal(err)
	}
	if err := e.Drive(ctx, runID); err != nil {
		t.Fatal(err)
	}
	run = driverRun(t, e, runID)
	if run.Status != "completed" || run.PendingDecision != nil || len(run.Attempts) != 2 {
		t.Fatalf("stop created more work: status=%s attempts=%d", run.Status, len(run.Attempts))
	}

	root := run.Invocations[run.RootInvocationID]
	if root.AuthorizedSteps != 1 || root.StepInstances != 2 || root.AuthorizedTransitions == 0 || root.ControlTransitions <= 6 {
		t.Fatalf("incorrect authorized charge: %+v", root)
	}
	if err := validatePublic(t, "DecisionRecordV3", run.DecisionLedger[0]); err != nil {
		t.Fatal(err)
	}

}

func ownerAnswer(t *testing.T, e *Engine, r Run, value string) DecisionAnswer {
	t.Helper()
	request := r.PendingDecision
	next, err := e.Next(context.Background(), r.ID)
	if err != nil || next.Action != "waiting_decision" {
		t.Fatalf("next = %+v, %v; diagnostics=%+v", next, err, r.Diagnostics)
	}
	digest, err := DecisionRequestDigest(*request)
	if err != nil {
		t.Fatal(err)
	}
	return DecisionAnswer{SchemaVersion: DecisionAnswerVersion, RunID: r.ID, DecisionID: request.DecisionID, DefinitionDigest: request.DefinitionDigest, RequestDigest: digest, ExpectedRunVersion: next.RunVersion, Value: json.RawMessage(value)}
}
func checkOwnerSeries(t *testing.T, limit int64, consents int) {
	t.Helper()
	ctx := context.Background()
	e, workflow, options := ownerAttemptFixture(t, limit)
	id := choiceStart(t, e, workflow, options)
	for i := 0; i <= consents; i++ {
		if err := e.Drive(ctx, id); err != nil {
			t.Fatal(err)
		}
		run := driverRun(t, e, id)
		if len(run.Attempts) != int(limit)+i || len(run.DecisionLedger) != i+1 || run.PendingDecision == nil {
			t.Fatalf("after %d consents: %d attempts, %d records, pending=%v, %s: %+v", i, len(run.Attempts), len(run.DecisionLedger), run.PendingDecision, run.Status, run.Diagnostics)
		}
		answer := ownerAnswer(t, e, run, "true")
		if i == consents {
			answer.Value = json.RawMessage("false")
		}
		if _, err := e.AnswerDecision(ctx, answer); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	run := driverRun(t, e, id)
	if run.ID != id || run.PendingDecision != nil || run.Status != "completed" || len(run.Attempts) != int(limit)+consents {
		t.Fatalf("invalid final state after %d consents", consents)
	}
	seen := map[string]bool{}
	for i, record := range run.DecisionLedger {
		if record.Status != "answered" || record.OwnerTarget.RecordNumber != i+1 {
			t.Fatalf("record %d: %+v", i+1, record)
		}
		if i == consents {
			if string(record.Value) != "false" || record.AuthorizedAttemptID != "" {
				t.Fatal("stop created work")
			}
			continue
		}
		if seen[record.AuthorizedAttemptID] || run.Attempts[record.AuthorizedAttemptID] == nil || string(record.Value) != "true" {
			t.Fatalf("record %d does not identify a distinct admitted attempt", i+1)
		}
		seen[record.AuthorizedAttemptID] = true
	}
}

func TestOwnerAttemptSeries(t *testing.T) {
	t.Parallel()
	for _, limit := range []int64{1, 3, 8} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) { t.Parallel(); checkOwnerSeries(t, limit, int(2*limit)+1) })
	}
}

func TestOwnerAttemptBeforeLocalLimit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name               string
		steps, transitions int64
		want               int
	}{
		{"step_budget", 2, 64, 2}, {"transition_budget", 8, 9, 2}, {"both_exhausted", 1, 6, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e, w, o := ownerAttemptFixture(t, 8)
			limits := w["limits"].(map[string]any)
			limits["max_step_instances"], limits["max_control_transitions"] = tc.steps, tc.transitions
			id := choiceStart(t, e, w, o)
			if err := e.Drive(context.Background(), id); err != nil {
				t.Fatal(err)
			}
			run := driverRun(t, e, id)
			if run.PendingDecision == nil || len(run.Attempts) != tc.want {
				t.Fatalf("expected a question after %d attempts, got %d (%s)", tc.want, len(run.Attempts), run.Status)
			}
		})
	}
}

func TestOwnerAttemptAnswerChannels(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"ordinary", "epic"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			e, w, o := ownerAttemptFixture(t, 1)
			id := choiceStart(t, e, w, o)
			if err := e.Drive(ctx, id); err != nil {
				t.Fatal(err)
			}
			run := driverRun(t, e, id)
			plan := exampleEpicPlan()
			answer := ownerAnswer(t, e, run, "true")
			if mode == "epic" {
				bindOwnerTestChat(t, e, plan, id, answer.DefinitionDigest)
			}
			view, err := e.MonitorView(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			target, title := monitorPendingQuestion(view.Run)
			if title == "" || target == nil || target.Activation != run.PendingDecision.OwnerTarget.ActivationID || target.Record != "1" || view.PendingRequestDigest != answer.RequestDigest {
				t.Fatalf("wrong monitor question: %+v", target)
			}
			if facts := monitorBranchFacts(run, nil); facts.Reason.Question == nil || facts.Reason.Question.Activation != target.Activation {
				t.Fatalf("missing branch link: %+v", facts)
			}
			monitorAnswer := answer
			monitorAnswer.Value = nil
			if mode == "ordinary" {
				ready := make(chan struct{})
				results := make(chan error, 2)
				go func() { <-ready; _, err := e.AnswerDecision(ctx, answer); results <- err }()
				go func() { <-ready; _, err := e.SubmitMonitorAnswer(ctx, monitorAnswer, "stop"); results <- err }()
				close(ready)
				first, second := <-results, <-results
				if (first == nil) == (second == nil) {
					t.Fatalf("opposite answers: %v, %v", first, second)
				}
			} else {
				queued, err := e.SubmitMonitorAnswer(ctx, monitorAnswer, "allow")
				if !queued || err != nil {
					t.Fatalf("queue: %t, %v", queued, err)
				}
				task := EpicTaskView{State: EpicTaskState{RunID: id, Chat: &EpicChat{ID: "original", Status: "ready"}}, Pending: run.PendingDecision, PendingDigest: answer.RequestDigest, RunVersion: view.RunVersion}
				delivery, err := e.EpicMonitorAnswer(ctx, task)
				if err != nil || delivery == nil || delivery.Decision.RequestDigest != answer.RequestDigest {
					t.Fatalf("chat delivery: %+v, %v", delivery, err)
				}
				receipt := EpicAnswer{SchemaVersion: EpicAnswerVersion, OrchestratorID: plan.OrchestratorRunID, TaskID: "a", Host: plan.Host, ChatID: delivery.ChatID, Participant: "owner", MessageID: "owner-1", Decision: delivery.Decision}
				if _, err := e.AnswerEpic(ctx, receipt); err != nil {
					t.Fatal(err)
				}
				duplicate, err := e.AnswerEpic(ctx, receipt)
				if err != nil || !duplicate.Duplicate {
					t.Fatalf("duplicate message: %+v, %v", duplicate, err)
				}
			}
			if err := e.Drive(ctx, id); err != nil {
				t.Fatal(err)
			}
			run = driverRun(t, e, id)
			accepted := run.DecisionLedger[0]
			want := 1
			if string(accepted.Value) == "true" {
				want = 2
			}
			if accepted.Status != "answered" || len(run.Attempts) != want || (accepted.AuthorizedAttemptID != "") != (want == 2) {
				t.Fatalf("answer produced inconsistent work: %+v (%d attempts)", accepted, len(run.Attempts))
			}
		})
	}
}

func TestOwnerAttemptRejectsInvalidBindings(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"target_input", "action_stage", "initial_bindings", "next_bindings", "wrong_type"} {
		t.Run(field, func(t *testing.T) {
			t.Parallel()
			e, workflow, options := ownerAttemptFixture(t, 1)
			stage := choiceStages(workflow)["owner"].(map[string]any)
			switch field {
			case "target_input", "action_stage":
				stage[field] = "missing"
			case "wrong_type":
				stage["next_bindings"].(map[string]any)["control"] = map[string]any{"from": "iteration_output", "port": "report"}
			default:
				delete(stage[field].(map[string]any), "source")
			}
			writeRuntimeJSON(t, filepath.Join(e.Root, options.WorkflowFile), workflow)
			writeRuntimeJSON(t, filepath.Join(e.Root, "prifly.json"), e.Config)
			if _, err := e.Start(context.Background(), options); err == nil {
				t.Fatal("admitted an invalid binding")
			}
		})
	}
}

func TestOwnerAttemptCancelPending(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, w, o := ownerAttemptFixture(t, 1)
	id := choiceStart(t, e, w, o)
	if err := e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	answer := ownerAnswer(t, e, driverRun(t, e, id), "true")
	if _, err := e.Restrict(ctx, RestrictCommand{SchemaVersion: "1", CommandID: newID("command"), Scope: "run", ScopeID: id, Kind: "cancel", Reason: "cancel before admission"}); err != nil {
		t.Fatal(err)
	}
	if err := e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	r := driverRun(t, e, id)
	if r.Status != "cancelled" || r.PendingDecision != nil || r.DecisionLedger[0].Status != "cancelled" || len(r.Attempts) != 1 {
		t.Fatalf("cancellation: %s, %+v, %+v", r.Status, r.PendingDecision, r.DecisionLedger)
	}
	if _, err := e.AnswerDecision(ctx, answer); err == nil {
		t.Fatal("accepted answer after cancellation")
	}
}

func TestOwnerAttemptReservesSiblingBaseWork(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, inner, opts := ownerAttemptFixture(t, 8)
	ref := callRegister(t, e, inner, "workflows/owner-inner.json")
	outer := callClone(t, inner)
	outer["id"] = "test:workflow/owner-wrapper"
	outer["limits"].(map[string]any)["max_step_instances"] = 3
	outer["limits"].(map[string]any)["max_control_transitions"] = 64
	stages := choiceStages(outer)
	delete(stages, "owner")
	inputs := outer["inputs"].(map[string]any)
	stages["work"] = callStage(ref, inputs, "partial", "sibling")
	stages["sibling"] = callStage(ref, inputs, "partial", "done")
	id := choiceStart(t, e, outer, opts)
	// The first call can afford two automatic steps. One remains reserved
	// for the mandatory first result in the sibling invocation.
	if err := e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	run := driverRun(t, e, id)
	if run.PendingDecision == nil || len(run.Attempts) != 2 {
		t.Fatalf("first boundary: %d attempts, %v", len(run.Attempts), run.PendingDecision)
	}
	if _, err := e.AnswerDecision(ctx, ownerAnswer(t, e, run, "true")); err != nil {
		t.Fatal(err)
	}
	if err := e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	run = driverRun(t, e, id)
	if run.PendingDecision == nil || len(run.Attempts) != 3 {
		t.Fatalf("missing authorized child: %+v", run.Diagnostics)
	}
	if _, err := e.AnswerDecision(ctx, ownerAnswer(t, e, run, "false")); err != nil {
		t.Fatal(err)
	}
	if err := e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	run = driverRun(t, e, id)
	if run.PendingDecision == nil || len(run.Attempts) != 4 || run.Invocations[run.RootInvocationID].AuthorizedSteps != 1 {
		t.Fatalf("sibling spent another invocation's consent: status=%s, attempts=%d", run.Status, len(run.Attempts))
	}
}

func TestOwnerAttemptSuccessReturnsAuthorizedResult(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, w, o := ownerAttemptFixture(t, 1)
	raw, err := os.ReadFile(filepath.Join(e.Root, "workflows/call-child.json"))
	if err != nil {
		t.Fatal(err)
	}
	var child map[string]any
	if err := json.Unmarshal(raw, &child); err != nil {
		t.Fatal(err)
	}
	child["id"] = "test:workflow/verified-result"
	child["allowed_outcomes"] = []string{"partial", "succeeded"}
	child["outputs"].(map[string]any)["report"].(map[string]any)["required_for"] = []string{"partial", "succeeded"}
	choiceStages(child)["done"].(map[string]any)["outcome"] = "succeeded"
	ref := callRegister(t, e, child, "workflows/verified-result.json")
	stages := choiceStages(w)
	owner := stages["owner"].(map[string]any)
	owner["body_workflow_ref"] = ref
	owner["on_complete"] = map[string]any{"succeeded": "approved"}
	w["allowed_outcomes"] = []string{"partial", "succeeded"}
	w["outputs"].(map[string]any)["report"].(map[string]any)["required_for"] = []string{"partial", "succeeded"}
	stages["approved"] = map[string]any{"kind": "finish", "outcome": "succeeded", "output_bindings": map[string]any{"report": map[string]any{"from": "stage_output", "stage_id": "owner", "port": "report"}}}
	id := choiceStart(t, e, w, o)
	if err := e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	run := driverRun(t, e, id)
	if _, err := e.AnswerDecision(ctx, ownerAnswer(t, e, run, "true")); err != nil {
		t.Fatal(err)
	}
	if err := e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	run = driverRun(t, e, id)
	record := run.DecisionLedger[0]
	action := run.Attempts[record.AuthorizedAttemptID]
	if run.Status != "completed" || run.Outcome == nil || *run.Outcome != "succeeded" || action == nil || action.Accepted == nil || run.Outputs["report"] != action.Accepted.Outputs["report"] || len(run.Attempts) != 2 || run.PendingDecision != nil {
		t.Fatalf("lost verified result: %+v, %+v", record, run.Diagnostics)
	}
}

func TestOwnerAttemptQueuedAdmissionIsUnique(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, w, o := ownerAttemptFixture(t, 1)
	id := choiceStart(t, e, w, o)
	if err := e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	answer := ownerAnswer(t, e, driverRun(t, e, id), "true")
	o.CommandID = newID("command")
	other, err := e.Start(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	holder := other.Receipt.RunID
	repeatEnter(t, e, holder)
	held, view, plan, stage := callActivateReady(t, e, holder)
	if err := e.admit(ctx, held, view, plan, stage); err != nil {
		t.Fatal(err)
	}
	if _, err := e.AnswerDecision(ctx, answer); err != nil {
		t.Fatal(err)
	}
	err = e.Drive(ctx, id)
	switch refusalCode(err) {
	case "capacity_exhausted", "capacity_conflict", "admission_not_turn":
	default:
		t.Fatalf("expected busy admission, got %v", err)
	}
	run := driverRun(t, e, id)
	if len(run.Attempts) != 1 || run.DecisionLedger[0].AuthorizedAttemptID != "" {
		t.Fatal("reserved permission spent while capacity was busy")
	}
	socket, closeServer, err := e.serveSteps()
	if err != nil {
		t.Fatal(err)
	}
	defer closeServer()
	held, view, err = e.load(ctx, holder)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.executePending(ctx, held, view, held.Attempts[held.Active[0]], socket); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	go func() { results <- e.Drive(ctx, id) }()
	go func() { results <- e.Drive(ctx, id) }()
	first, second := <-results, <-results
	if first != nil && second != nil {
		t.Fatalf("neither driver completed: %v, %v", first, second)
	}
	run = driverRun(t, e, id)
	rec := run.DecisionLedger[0]
	if rec.AuthorizedAttemptID == "" || run.Attempts[rec.AuthorizedAttemptID] == nil || len(run.Attempts) != 2 || run.PendingDecision == nil {
		t.Fatalf("duplicate or missing attempt after releasing capacity: %+v", rec)
	}
}

func TestOwnerAttemptRejectsSecondProtectedStep(t *testing.T) {
	t.Parallel()
	e, w, o := ownerAttemptFixture(t, 1)
	raw, err := os.ReadFile(filepath.Join(e.Root, "workflows/call-child.json"))
	if err != nil {
		t.Fatal(err)
	}
	var child map[string]any
	if err := json.Unmarshal(raw, &child); err != nil {
		t.Fatal(err)
	}
	child["id"] = "test:workflow/second-review"
	child["limits"].(map[string]any)["max_step_instances"] = 2
	stages := choiceStages(child)
	work := stages["work"].(map[string]any)
	stages["again"] = callClone(t, work)
	work["on"] = map[string]any{"pass": "again"}
	ref := callRegister(t, e, child, "workflows/second-review.json")
	choiceStages(w)["owner"].(map[string]any)["body_workflow_ref"] = ref
	writeRuntimeJSON(t, filepath.Join(e.Root, o.WorkflowFile), w)
	writeRuntimeJSON(t, filepath.Join(e.Root, "prifly.json"), e.Config)
	_, err = e.Start(context.Background(), o)
	if err == nil || !strings.Contains(err.Error(), "invalid_owner_action") {
		t.Fatalf("incorrect refusal for duplicate protected action: %v", err)
	}
}

func TestOwnerAttemptErrorBeforeQuestionHasNoStopOutputs(t *testing.T) {
	t.Parallel()
	owner := &Activation{ID: "owner", InvocationID: "root", StageID: "owner", Kind: flow.OwnerAttemptStage, Status: "completed", Owner: &OwnerAttemptProgress{}}
	run := Run{Activations: map[string]*Activation{owner.ID: owner}}
	for _, port := range []string{flow.OwnerTargetPort, flow.OwnerReportPort} {
		refs, err := bindingRefsForBody(run, owner.InvocationID, "", map[string]flow.Binding{"optional": {From: "stage_output", StageID: owner.StageID, Port: port}})
		if err != nil || len(refs) != 0 {
			t.Fatalf("optional %s before the first decision: refs=%v err=%v", port, refs, err)
		}
	}
}

func TestOwnerAttemptChoiceReadsFirstStopReport(t *testing.T) {
	t.Parallel()
	e, workflow, options := ownerAttemptFixture(t, 1)
	stages := choiceStages(workflow)
	owner := stages["owner"].(map[string]any)
	bodyPath := filepath.Join(e.Root, "workflows/call-child.json")
	data, err := os.ReadFile(bodyPath)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatal(err)
	}
	body["id"] = "test:workflow/with-json-report"
	control := body["inputs"].(map[string]any)["control"].(map[string]any)
	body["outputs"].(map[string]any)["context"] = map[string]any{"format": "json", "schema_ref": control["schema_ref"], "required_for": []string{"partial"}}
	choiceStages(body)["done"].(map[string]any)["output_bindings"].(map[string]any)["context"] = map[string]any{"from": "workflow_input", "port": "control"}
	ref := callRegister(t, e, body, "workflows/with-json-report.json")
	stages["work"].(map[string]any)["body_workflow_ref"] = ref
	owner["body_workflow_ref"], owner["report_input"], owner["on_stop"] = ref, "control", "pick"
	owner["initial_bindings"].(map[string]any)["control"] = map[string]any{"from": "stage_output", "stage_id": "work", "port": "context"}
	owner["next_bindings"].(map[string]any)["control"] = map[string]any{"from": "iteration_output", "port": "context"}
	predicate := choiceFieldEqual("/flag", true)
	predicate["left"].(map[string]any)["ref"] = map[string]any{"from": "stage_output", "stage_id": "owner", "port": flow.OwnerReportPort, "pointer": "/flag"}
	stages["pick"] = choiceStage("exclusive", choiceBranch("stopped", predicate, "done"))
	workflow["limits"].(map[string]any)["max_control_transitions"] = 12
	ctx := context.Background()
	id := choiceStart(t, e, workflow, options)
	if err := e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	run := driverRun(t, e, id)
	if _, err := e.AnswerDecision(ctx, ownerAnswer(t, e, run, "false")); err != nil {
		t.Fatal(err)
	}
	if err := e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	run = driverRun(t, e, id)
	_, decisions := choiceHistory(t, e, id)
	if len(decisions) != 1 {
		t.Fatalf("want one choice decision, got %d", len(decisions))
	}
	var pick ChoiceDecision
	if err := json.Unmarshal(decisions[0].Data, &pick); err != nil {
		t.Fatal(err)
	}
	if pick.BranchID != "stopped" || len(pick.Inputs) != 1 || pick.Inputs[0].SourceRef == nil || *pick.Inputs[0].SourceRef != run.DecisionLedger[0].OwnerTarget.Report {
		t.Fatalf("choice did not read the declined request's report: %+v", pick)
	}
}
