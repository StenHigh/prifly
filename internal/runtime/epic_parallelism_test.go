package runtime

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/stenhigh/prifly/internal/local"
)

func TestSetEpicParallelismKeepsPlanAndReplaysReceipt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := artifactEngine(t)
	plan := exampleEpicPlan()
	epic := newEpic(plan, e.Installation.ID, e.Config.ID)
	epic.Tasks["a"].Chat = &EpicChat{ID: "chat:a", OperationID: "operation:a", Status: "ready"}
	epic.Tasks["a"].RunHistory = []string{"run:previous"}
	data, err := canonical(epic)
	if err != nil {
		t.Fatal(err)
	}
	seed, err := e.Store.ApplyAuthority(ctx, local.AuthorityCommand{
		ID: "seed", Actor: e.owner, Key: epicKey(plan.OrchestratorRunID), Payload: json.RawMessage(`{}`),
	}, func(local.AuthoritySnapshot) (local.AuthorityChange, error) {
		return local.AuthorityChange{Data: data}, nil
	})
	if err != nil || seed.Receipt.Rejection != nil {
		t.Fatalf("seed: %+v, %v", seed, err)
	}
	view, err := e.EpicView(ctx, plan.OrchestratorRunID)
	if err != nil || view.Parallelism != plan.Parallelism {
		t.Fatalf("old state view: %+v, %v", view, err)
	}
	cmd := EpicParallelismCommand{SchemaVersion: EpicParallelismCommandVersion, OrchestratorID: plan.OrchestratorRunID,
		CommandID: "set-limit", ExpectedVersion: view.Version, Parallelism: 3}
	for _, limit := range []int{0, len(plan.Tasks) + 1} {
		invalid := cmd
		invalid.CommandID = "invalid-zero"
		if limit > 0 {
			invalid.CommandID = "invalid-high"
		}
		invalid.Parallelism = limit
		out, err := e.SetEpicParallelism(ctx, invalid)
		if err != nil || out.Receipt.Rejection == nil || out.Receipt.Rejection.Code != "epic_parallelism_invalid" {
			t.Fatalf("invalid limit %d: %+v, %v", limit, out, err)
		}
	}
	applied, err := e.SetEpicParallelism(ctx, cmd)
	if err != nil || applied.Receipt.Rejection != nil || applied.Receipt.Version != view.Version+1 {
		t.Fatalf("apply: %+v, %v", applied, err)
	}
	stale := cmd
	stale.CommandID, stale.Parallelism = "stale-limit", 1
	out, err := e.SetEpicParallelism(ctx, stale)
	if err != nil || out.Receipt.Rejection == nil || out.Receipt.Rejection.Code != "epic_version_conflict" {
		t.Fatalf("stale limit: %+v, %v", out, err)
	}
	have, snapshot, err := e.readEpic(ctx, plan.OrchestratorRunID)
	if err != nil || have.SchemaVersion != EpicStateVersionV2 || have.Parallelism != 3 ||
		!reflect.DeepEqual(have.Plan, plan) || !reflect.DeepEqual(have.Tasks, epic.Tasks) {
		t.Fatalf("stored state: %+v, %v", have, err)
	}
	pause, err := e.ApplyEpic(ctx, EpicCommand{SchemaVersion: EpicCommandVersion, OrchestratorID: plan.OrchestratorRunID,
		CommandID: "pause", ExpectedVersion: snapshot.Version, Action: "pause"})
	if err != nil || pause.Receipt.Rejection != nil {
		t.Fatalf("pause: %+v, %v", pause, err)
	}
	inactive := cmd
	inactive.CommandID, inactive.ExpectedVersion, inactive.Parallelism = "inactive-limit", pause.Receipt.Version, 1
	out, err = e.SetEpicParallelism(ctx, inactive)
	if err != nil || out.Receipt.Rejection == nil || out.Receipt.Rejection.Code != "epic_state_conflict" {
		t.Fatalf("paused limit: %+v, %v", out, err)
	}
	replay, err := e.SetEpicParallelism(ctx, cmd)
	if err != nil || !replay.Duplicate || !reflect.DeepEqual(replay.Receipt, applied.Receipt) {
		t.Fatalf("replay: %+v, %v", replay, err)
	}
	view, err = e.EpicView(ctx, plan.OrchestratorRunID)
	if err != nil || view.Parallelism != 3 || view.Version != pause.Receipt.Version || view.Status != "paused" {
		t.Fatalf("final view: %+v, %v", view, err)
	}
}

func TestEpicReconciledChatWaitsForCapacity(t *testing.T) {
	t.Parallel()
	plan := exampleEpicPlan()
	plan.Parallelism = 1
	plan.Tasks[1].DependsOn = nil
	epic := newEpic(plan, "authority", "project")
	apply := func(command EpicCommand) error {
		_, err := transformEpic(&epic, command, nil)
		return err
	}
	for _, command := range []EpicCommand{
		{TaskID: "a", Action: "open-chat", OperationID: "open-a"},
		{TaskID: "a", Action: "chat-unknown", OperationID: "open-a"},
		{TaskID: "b", Action: "open-chat", OperationID: "open-b"},
		{TaskID: "a", Action: "chat-created", OperationID: "open-a", ChatID: "chat-a"},
	} {
		if err := apply(command); err != nil {
			t.Fatal(err)
		}
	}
	if chat := epic.Tasks["a"].Chat; chat.ID != "chat-a" || chat.Status != "waiting_capacity" {
		t.Fatalf("reconciled chat: %+v", chat)
	}
	if epic.SchemaVersion != EpicStateVersionV2 || epic.Parallelism != plan.Parallelism {
		t.Fatalf("reconciliation must store the new status in epic-state/2 with the original limit: %+v", epic)
	}
	resume := EpicCommand{TaskID: "a", Action: "resume-launch", Reason: "retry admission"}
	if err := apply(resume); !epicControlRefused(err, "epic_capacity_unavailable") {
		t.Fatalf("reconciled chat must wait for the occupied slot: %v", err)
	}
	if err := apply(EpicCommand{TaskID: "b", Action: "chat-not-created", OperationID: "open-b", Reason: "adapter found no chat"}); err != nil {
		t.Fatal(err)
	}
	if err := apply(resume); err != nil {
		t.Fatal(err)
	}
	if chat := epic.Tasks["a"].Chat; chat.ID != "chat-a" || chat.Status != "ready" || epic.hasCapacity(nil) {
		t.Fatalf("reconciled chat did not take the freed slot: %+v", chat)
	}
}
