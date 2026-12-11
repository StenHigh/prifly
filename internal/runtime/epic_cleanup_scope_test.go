package runtime

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/stenhigh/prifly/internal/local"
)

func TestEpicCleanupUsesSavedRunOwnership(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := artifactEngine(t)
	definition := exampleEpicPlan()
	coordinator := definition.OrchestratorRunID
	epic := newEpic(definition, e.Installation.ID, e.Config.ID)
	epic.SchemaVersion, epic.Parallelism, epic.Status = EpicStateVersionV2, definition.Parallelism, "succeeded"
	epic.Tasks["a"].RunID = "run:current"
	epic.Tasks["a"].RunHistory = []string{"run:prior", "run:prior"}
	epic.Tasks["a"].Confirmation = &EpicConfirmation{RunID: "run:current"}
	done := Run{Status: "completed", Settled: &Observation{}}
	continued := done
	continued.Fork = &ForkProvenance{SourceRunID: "run:prior", Reason: ContinuationReason}
	runs := map[string]Run{coordinator: done, "run:current": done, "run:prior": done, "run:continued": continued}
	for key, value := range map[string]any{
		epicKey(coordinator): epic,
		epicRunKey("run:continued"): EpicRunBinding{
			OrchestratorID: coordinator, TaskID: "a", Launch: definition.Tasks[0].Launches[0], Host: definition.Host,
			ChatID: "chat:task-a", CommandDigest: rawDigest([]byte("start")),
		},
	} {
		data, err := canonical(value)
		if err != nil {
			t.Fatal(err)
		}
		applied, err := e.Store.ApplyAuthority(ctx, local.AuthorityCommand{ID: key, Actor: e.owner, Key: key, Payload: data}, func(local.AuthoritySnapshot) (local.AuthorityChange, error) {
			return local.AuthorityChange{Data: data}, nil
		})
		if err != nil || applied.Receipt.Rejection != nil {
			t.Fatalf("seed: %v, %+v", err, applied.Receipt.Rejection)
		}
	}
	scope, err := e.epicCleanupOwners(ctx, runs)
	if err != nil {
		t.Fatal(err)
	}
	ids, blocked := scope.closedRuns(coordinator, runs, nil)
	if !reflect.DeepEqual(ids, []string{"run:continued", "run:current", coordinator, "run:prior"}) || len(blocked) != 0 {
		t.Fatalf("got members %v, blockers %v", ids, blocked)
	}

	epic.Tasks["a"].Launch = &EpicLaunch{RunID: "run:pending"}
	scope.epics[coordinator] = epic
	runs["run:current"] = Run{Status: "running"}
	runs["run:external"] = continued // The same provenance without task ownership is external.
	delete(runs, "run:prior")
	_, blocked = scope.closedRuns(coordinator, runs, []string{"run:continued"})
	for _, expected := range []string{"несверенная операция", "Run не завершён", "run:external", "отсутствует история", "удерживает очередь"} {
		if !strings.Contains(strings.Join(blocked, "\n"), expected) {
			t.Errorf("missing %q in %v", expected, blocked)
		}
	}
}

func TestOrdinaryCleanupRetainsEpicHistory(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, id := driverProject(t, "pass", 10000)
	if err := e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	plan := exampleEpicPlan()
	epic := newEpic(plan, e.Installation.ID, e.Config.ID)
	epic.Status = "succeeded"
	epic.Tasks["a"].RunHistory = []string{id}
	data, err := canonical(epic)
	if err != nil {
		t.Fatal(err)
	}
	applied, err := e.Store.ApplyAuthority(ctx, local.AuthorityCommand{ID: "seed-epic", Actor: e.owner, Key: epicKey(plan.OrchestratorRunID), Payload: data}, func(local.AuthoritySnapshot) (local.AuthorityChange, error) {
		return local.AuthorityChange{Data: data}, nil
	})
	if err != nil || applied.Receipt.Rejection != nil {
		t.Fatalf("seed: %v, %+v", err, applied.Receipt.Rejection)
	}
	root := e.Root
	e.Close()
	m, err := OpenMonitorMaintenance(root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, err := m.PreviewCleanup(ctx, id); err == nil {
		t.Fatal("ordinary cleanup permitted a member of a retained epic")
	} else if problem, _ := ProblemFor(err); problem.Code != "run_not_deletable" {
		t.Fatalf("unexpected cleanup refusal: %v", err)
	}
	history, err := m.readEpicCleanupHistory(ctx, plan.OrchestratorRunID)
	if err != nil || history.versions[id] == 0 || history.cut == 0 || len(history.blocked) != 1 ||
		!strings.Contains(history.blocked[0], plan.OrchestratorRunID) || !strings.Contains(string(history.audit), id) {
		t.Fatalf("incomplete history: %v, %+v", err, history)
	}
	bulk, err := m.PreviewCleanup(ctx, "")
	if err != nil || bulk.Protected[id] != "Сохраняется история эпика" {
		t.Fatalf("bulk preview: %v, %+v", err, bulk)
	}
}
