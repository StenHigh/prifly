package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/stenhigh/prifly/internal/local"
)

func TestMonitorChatSurvivesCompletionAndReopen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, options := emptyRuntime(t)
	options.ChatURL = "https://chat.example/team/run-1"
	result, err := e.Start(ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	events, _, err := e.Store.ReadEventsOfType(ctx, result.Receipt.RunID, "run.created", 0, int64(1), 1)
	if err != nil || len(events) != 1 || !bytes.Contains(events[0].Data, []byte(options.ChatURL)) {
		t.Fatalf("missing compatible creation event: %v, %v", events, err)
	}
	id := result.Receipt.RunID
	if err := e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	reader, err := Open(e.Root, true)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	view, err := reader.MonitorView(ctx, id)
	if err != nil || view.ChatURL != options.ChatURL || !view.Run.terminal() {
		t.Fatalf("finished Run chat %q, status %s, error %v", view.ChatURL, view.Run.Status, err)
	}
	for _, raw := range []string{"", "javascript:alert(1)", "https://x@chat.example", "codex://threads/../other", "codex://threads/%2ffake"} {
		if ValidRunChatURL(raw) {
			t.Errorf("unsafe link accepted %q", raw)
		}
	}
}

func TestMonitorDecisionDelivery(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"ordinary", "epic"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			def := DecisionDefinition{SchemaVersion: DecisionDefinitionVersion, ID: "continue", Title: "Continue?", Phase: "runtime", Choices: []DecisionChoice{{ID: "yes", Title: "Yes", Value: json.RawMessage(`true`)}, {ID: "no", Title: "No", Value: json.RawMessage(`false`)}}, Sensitivity: "ordinary", Destination: DecisionDestination{Kind: "session_context", Name: "continue"}}
			catalog := DecisionCatalog{SchemaVersion: DecisionCatalogVersion, Decisions: []DecisionDefinition{def}}
			digest, err := DecisionCatalogDigest(catalog)
			if err != nil {
				t.Fatal(err)
			}
			sheet := DecisionSheet{SchemaVersion: DecisionSheetVersion, CatalogDigest: digest, ProfileSource: "none", Records: []DecisionRecord{}}
			e, id, _ := assistedWorkspaceFixtureWithDecisions(t, "", &catalog, &sheet)
			task := handOver(t, e, id)
			defDigest, err := DecisionDefinitionDigest(def)
			if err != nil {
				t.Fatal(err)
			}
			req := DecisionRequest{SchemaVersion: DecisionRequestVersion, RunID: id, AttemptID: task.AttemptID, EnvelopeDigest: task.EnvelopeDigest, DecisionID: def.ID, DefinitionDigest: defDigest, ExpectedRunVersion: task.RunVersion}
			if _, err := e.SubmitSession(ctx, SessionSubmission{SchemaVersion: task.SchemaVersion, RunID: id, AttemptID: task.AttemptID, EnvelopeDigest: task.EnvelopeDigest, DecisionRequest: &req}); err != nil {
				t.Fatal(err)
			}
			plan := exampleEpicPlan()
			if mode == "epic" {
				bindOwnerTestChat(t, e, plan, id, defDigest)
			}
			view, err := e.MonitorView(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if view.PendingRequestDigest == "" || view.PendingRequestDigest == defDigest {
				t.Fatal("request digest missing or confused with definition")
			}
			answer := DecisionAnswer{SchemaVersion: DecisionAnswerVersion, RunID: id, DecisionID: def.ID, DefinitionDigest: defDigest, RequestDigest: view.PendingRequestDigest, ExpectedRunVersion: view.RunVersion}
			stale := answer
			stale.ExpectedRunVersion--
			if _, err := e.SubmitMonitorAnswer(ctx, stale, "yes"); err == nil {
				t.Fatal("accepted stale version")
			}
			if _, err := e.SubmitMonitorAnswer(ctx, answer, "unknown"); err == nil {
				t.Fatal("accepted unknown choice")
			}
			queued, err := e.SubmitMonitorAnswer(ctx, answer, "no")
			if err != nil || queued != (mode == "epic") {
				t.Fatalf("enqueue %v %v", queued, err)
			}
			if mode == "epic" {
				if !view.EpicTask || view.ChatURL != "codex://threads/original" {
					t.Fatal("incorrect bound chat")
				}
				view, err = e.MonitorView(ctx, id)
				if err != nil || !view.AnswerQueued || view.Run.PendingDecision == nil {
					t.Fatalf("queue prematurely settled: %v", err)
				}
				if ok, err := e.SubmitMonitorAnswer(ctx, answer, "no"); !ok || err != nil {
					t.Fatalf("replay %v", err)
				}
				if _, err := e.SubmitMonitorAnswer(ctx, answer, "yes"); err == nil {
					t.Fatal("second choice replaced queued answer")
				}
				tv := EpicTaskView{State: EpicTaskState{RunID: id, Chat: &EpicChat{ID: "original", Status: "ready"}}, Pending: &req, PendingDigest: answer.RequestDigest, RunVersion: view.RunVersion}
				delivery, err := e.EpicMonitorAnswer(ctx, tv)
				if err != nil || delivery == nil || string(delivery.Decision.Value) != "false" {
					t.Fatalf("missing host delivery: %v", err)
				}
				receipt := EpicAnswer{SchemaVersion: EpicAnswerVersion, OrchestratorID: plan.OrchestratorRunID, TaskID: "a", Host: plan.Host, ChatID: "other", Participant: "owner", MessageID: "message-1", Decision: delivery.Decision}
				if _, err := e.AnswerEpic(ctx, receipt); err == nil {
					t.Fatal("wrong chat accepted")
				}
				receipt.ChatID = delivery.ChatID
				if _, err := e.AnswerEpic(ctx, receipt); err != nil {
					t.Fatal(err)
				}
				if obsolete, err := e.EpicMonitorAnswer(ctx, tv); err != nil || obsolete != nil {
					t.Fatalf("closed question still has a delivery: %v, %v", obsolete != nil, err)
				}

			}
			view, err = e.MonitorView(ctx, id)
			if err != nil || view.AnswerQueued || view.Run.PendingDecision != nil || len(view.Run.DecisionLedger) != 1 || string(view.Run.DecisionLedger[0].Value) != "false" {
				t.Fatalf("decision not recorded: %v", err)
			}
			// A second occurrence in the same session has its own ledger target.
			next := handOver(t, e, id)
			req.ExpectedRunVersion = next.RunVersion
			req.EnvelopeDigest = next.EnvelopeDigest
			if _, err = e.SubmitSession(ctx, SessionSubmission{SchemaVersion: next.SchemaVersion, RunID: id, AttemptID: next.AttemptID, EnvelopeDigest: next.EnvelopeDigest, DecisionRequest: &req}); err != nil {
				t.Fatal(err)
			}
			if _, err = e.SubmitMonitorAnswer(ctx, answer, "yes"); err == nil {
				t.Fatal("stale answer changed second question")
			}
			view, err = e.MonitorView(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			target, title := monitorPendingQuestion(view.Run)
			if target == nil || target.Record != "2" || target.Attempt != task.AttemptID || title != def.Title || view.PendingRequestDigest == answer.RequestDigest ||
				len(view.Run.DecisionLedger) != 2 || string(view.Run.DecisionLedger[0].Value) != "false" || view.Run.DecisionLedger[1].Status != "pending" || view.AnswerQueued {
				t.Fatalf("wrong ledger after repeated question: %+v", target)
			}
		})
	}
}

func bindOwnerTestChat(t *testing.T, e *Engine, plan EpicPlan, id, defDigest string) {
	t.Helper()
	ctx := context.Background()
	epic := newEpic(plan, e.Installation.ID, e.Config.ID)
	epic.Tasks["a"].RunID = id
	epic.Tasks["a"].Chat = &EpicChat{ID: "original", URL: "codex://threads/original", Status: "ready"}
	binding := EpicRunBinding{OrchestratorID: plan.OrchestratorRunID, TaskID: "a", ChatID: "original", Host: plan.Host, Launch: "report", CommandDigest: defDigest}
	for key, v := range map[string]any{epicKey(plan.OrchestratorRunID): epic, epicRunKey(id): binding} {
		data, err := canonical(v)
		if err != nil {
			t.Fatal(err)
		}
		cmd := local.AuthorityCommand{ID: derivedID("command", key), Key: key, Actor: "owner", Payload: data}
		if _, err := e.Store.ApplyAuthority(ctx, cmd, func(local.AuthoritySnapshot) (local.AuthorityChange, error) {
			return local.AuthorityChange{Data: data, Result: json.RawMessage(`{}`)}, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}
