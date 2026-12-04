package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/local"
)

func TestMonitorEpicCatalogPagesAndTaskStates(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := artifactEngine(t)
	var selected string
	for i := range 51 {
		id := fmt.Sprintf("run:epic%d", i)
		plan := exampleEpicPlan()
		plan.OrchestratorRunID = id
		epic := Epic{SchemaVersion: EpicStateVersion, AuthorityID: e.Installation.ID, ProjectID: e.Config.ID, Status: "active", Plan: plan, Tasks: map[string]*EpicTaskState{}}
		for _, def := range plan.Tasks {
			epic.Tasks[def.ID] = &EpicTaskState{}
		}
		epic.Tasks["a"].Confirmation = &EpicConfirmation{Verifier: "check"}
		data, err := json.Marshal(epic)
		if err != nil {
			t.Fatal(err)
		}
		cmd := local.AuthorityCommand{ID: fmt.Sprintf("command:seed%d", i), Actor: "owner", Key: epicKey(id), Payload: json.RawMessage(`{}`)}
		if _, err := e.Store.ApplyAuthority(ctx, cmd, func(local.AuthoritySnapshot) (local.AuthorityChange, error) {
			return local.AuthorityChange{Data: data, Result: json.RawMessage(`{}`)}, nil
		}); err != nil {
			t.Fatal(err)
		}
		selected = id
	}
	first, next, err := e.MonitorEpics(ctx, "")
	if err != nil || len(first) != 50 || next == "" {
		t.Fatalf("first page %d, next %q, error %v", len(first), next, err)
	}
	second, next, err := e.MonitorEpics(ctx, next)
	if err != nil || len(second) != 1 || next != "" {
		t.Fatalf("last page %d, next %q, error %v", len(second), next, err)
	}
	seen := map[string]bool{}
	for _, r := range append(first, second...) {
		if seen[r.OrchestratorID] || r.TaskCount != 4 || r.Confirmed != 1 || r.Status != "active" {
			t.Fatalf("invalid summary %+v", r)
		}
		seen[r.OrchestratorID] = true
	}
	view, err := e.EpicView(ctx, selected)
	if err != nil || len(view.Tasks) != 4 || view.Tasks[0].Status != "confirmed" {
		t.Fatalf("detail %+v, error %v", view, err)
	}
}

func TestMonitorEpicContinuationQuestionsUsePinnedLineage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, source, options := timedFixture(t, flow.SessionLimits{}, "none")
	start := func() string {
		t.Helper()
		options.CommandID = newID("command")
		result, err := e.Start(ctx, options)
		if err != nil || result.Receipt.Rejection != nil {
			t.Fatalf("start: %v %v", err, result.Receipt.Rejection)
		}
		return result.Receipt.RunID
	}
	cancel := func(id string) int64 {
		t.Helper()
		_, err := e.Restrict(ctx, RestrictCommand{SchemaVersion: "1", CommandID: newID("command"),
			Scope: "run", ScopeID: id, Kind: "cancel", Reason: "Recorded continuation fixture"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.Drive(ctx, id); err != nil {
			t.Fatal(err)
		}
		run, read, err := e.load(ctx, id)
		if err != nil || !run.terminal() {
			t.Fatalf("settle %s: %s %v", id, run.Status, err)
		}
		return read.Snapshot.Version
	}
	link := func(id, parent, reason string, version int64) int64 {
		t.Helper()
		run, read, err := e.load(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		run.SchemaVersion = higherState(run.SchemaVersion, CoreContinuationStateVersion)
		run.Fork = &ForkProvenance{SchemaVersion: "1", SourceRunID: parent, SourceRunVersion: version,
			CommandID: newID("command"), Reason: reason, ReuseRefs: []ArtifactRef{}}
		data, err := canonicalState(run)
		if err != nil {
			t.Fatal(err)
		}
		command := local.Command{ID: newID("command"), Actor: "owner", RunID: id,
			Mode: local.CommandCAS, ExpectedVersion: &read.Snapshot.Version, Payload: json.RawMessage(`{}`)}
		result, err := e.Store.Apply(ctx, command, func(local.Snapshot) (local.Change, error) {
			return local.Change{Data: data, Events: []local.EventInput{{Type: "run.created", Version: 1, Data: json.RawMessage(`{}`)}}}, nil
		})
		if err != nil || result.Receipt.Rejection != nil {
			t.Fatalf("seed %s provenance: %v %v", id, err, result.Receipt.Rejection)
		}
		if _, err := e.liveRun(ctx, id); err != nil {
			t.Fatalf("read %s fixture: %v", id, err)
		}
		return result.Receipt.Version
	}
	sourceVersion := cancel(source)
	middle := start()
	cancel(middle)
	middleVersion := link(middle, source, ContinuationReason, sourceVersion)

	question := func(parent, reason string, version int64) string {
		t.Helper()
		id := start()
		parkTimed(t, e, handOver(t, e, id))
		link(id, parent, reason, version)
		return id
	}
	var candidates []string
	for i := range 50 {
		candidates = append(candidates, fmt.Sprintf("run:no-longer-indexed-%d", i))
	}
	direct := question(source, ContinuationReason, sourceVersion)
	descendant := question(middle, ContinuationReason, middleVersion)
	candidates = append(candidates, direct, descendant,
		question(source, "ordinary fork", sourceVersion),
		question("run:missing", ContinuationReason, sourceVersion),
		question(source, ContinuationReason, sourceVersion+1),
	)
	other, foreign, _ := timedFixture(t, flow.SessionLimits{}, "none")
	parkTimed(t, other, handOver(t, other, foreign))
	candidates = append(candidates, foreign)

	epic := EpicView{AuthorityID: e.Installation.ID, ProjectID: e.Config.ID, Tasks: []EpicTaskView{{
		Definition: EpicTaskDefinition{ID: "a"}, State: EpicTaskState{RunID: source}, Status: "waiting_retry",
	}}}
	questions, err := e.MonitorEpicContinuationQuestions(ctx, epic, candidates)
	if err != nil {
		t.Fatal(err)
	}
	found := questions["a"]
	if len(found) != 2 || found[0].RunID != direct || found[1].RunID != descendant {
		t.Fatalf("continuation questions: %+v", found)
	}
	for _, question := range found {
		if question.Target.Record != "1" || question.Target.Decision != "continue" {
			t.Fatalf("question target: %+v", question)
		}
	}
}
