package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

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
