package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/stenhigh/prifly/internal/local"
)

func TestRunNameIsSeparateFromExecutionAndReplay(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, options := emptyRuntime(t)
	options.RunName = "Initial name"
	start, err := e.Start(ctx, options)
	if err != nil || start.Receipt.Rejection != nil {
		t.Fatal(start, err)
	}
	id := start.Receipt.RunID
	first, err := e.MonitorSummary(ctx, id)
	if err != nil || first.RunName != options.RunName || first.Subject == "" {
		t.Fatal(first.RunName, first.Subject, err)
	}
	before, err := e.Store.Read(ctx, id, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.RenameRun(ctx, id, "   New name  ", "command:rename"); err != nil {
		t.Fatal(err)
	}
	replay, err := e.Start(ctx, options)
	if err != nil || !replay.Duplicate || replay.Receipt.RunID != id {
		t.Fatal(replay, err)
	}
	after, err := e.Store.Read(ctx, id, 0, 100)
	if err != nil || !reflect.DeepEqual(before.Snapshot, after.Snapshot) || !reflect.DeepEqual(before.Events, after.Events) {
		t.Fatal("rename changed the Run snapshot or history", err)
	}
	view, err := e.MonitorView(ctx, id)
	if err != nil || view.RunName != "New name" {
		t.Fatal(view.RunName, err)
	}
	if err := e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := e.RenameRun(ctx, id, "Completed name", "command:rename-completed"); err != nil {
		t.Fatal(err)
	}
	final, err := e.MonitorSummary(ctx, id)
	if err != nil || final.RunName != "Completed name" || final.Status != "completed" {
		t.Fatal(final.RunName, final.Status, err)
	}
	if err := e.RenameRun(ctx, id, " ", "command:rename-empty"); err == nil {
		t.Fatal("empty name was accepted")
	}
	if err := e.RenameRun(ctx, "run:absent", "New name", "command:absent"); !errors.Is(err, local.ErrNotFound) {
		t.Fatal("unknown Run", err)
	}
}

func TestRunNameAuthorityRequiresManagement(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, options := emptyRuntime(t)
	options.RunName = "Original"
	start, err := e.Start(ctx, options)
	if err != nil || start.Receipt.Rejection != nil {
		t.Fatal(start, err)
	}
	cmd := local.AuthorityCommand{ID: "command:test-read-only", Actor: e.owner, Key: AuthorityControlKey, Payload: json.RawMessage(`{}`)}
	_, err = e.Store.ApplyAuthority(ctx, cmd, func(snapshot local.AuthoritySnapshot) (local.AuthorityChange, error) {
		control, err := decodeControl(snapshot.Data)
		if err != nil {
			return local.AuthorityChange{}, err
		}
		for i := range control.Access {
			control.Access[i].Operations = []string{ControlOperationRead}
		}
		data, err := canonicalState(control)
		return local.AuthorityChange{Data: data, Result: json.RawMessage(`{}`)}, err
	})
	if err != nil {
		t.Fatal(err)
	}
	id := start.Receipt.RunID
	if problem, _ := ProblemFor(e.RenameRun(ctx, id, "Forbidden", "command:test-forbidden")); problem.Code != "object_access_denied" {
		t.Fatal(problem)
	}
	view, err := e.MonitorView(ctx, id)
	if err != nil || view.RunName != options.RunName {
		t.Fatal(view.RunName, err)
	}
}

func TestRejectedRunAdmissionLeavesNoName(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, options := emptyRuntime(t)
	options.RunName = "Must not appear"
	stop, err := e.RestrictControl(ctx, ControlRestrictRequest{
		CommandID: "command:stop-before-named-run", Scope: "project", Reason: "Exercise admission refusal",
	})
	if err != nil || stop.Receipt.Rejection != nil {
		t.Fatal(stop, err)
	}
	_, err = e.Start(ctx, options)
	rejectionCode(t, err, "control_stop_active")
	key := local.RunNameKey(e.IntendedRunID(options.CommandID))
	if _, err := e.Store.ReadAuthority(ctx, key); !errors.Is(err, local.ErrNotFound) {
		t.Fatal("rejected admission wrote Run name metadata", err)
	}
}

func TestRunCleanupPrunesRunName(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, options := emptyRuntime(t)
	options.RunName = "Name bound to retained Run"
	start, err := e.Start(ctx, options)
	if err != nil || start.Receipt.Rejection != nil {
		t.Fatal(start, err)
	}
	id := start.Receipt.RunID
	if err := e.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	maintenance, err := OpenMonitorMaintenance(e.Root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer maintenance.Close()
	plan, err := maintenance.PreviewCleanup(ctx, id)
	if err != nil || plan.Runs[id] == 0 {
		t.Fatal(plan, err)
	}
	if _, err := maintenance.Cleanup(ctx, id, plan.Digest); err != nil {
		t.Fatal(err)
	}
	if _, err := maintenance.Store.ReadAuthority(ctx, local.RunNameKey(id)); !errors.Is(err, local.ErrNotFound) {
		t.Fatal("Run name survived cleanup", err)
	}
	if err := maintenance.RenameRun(ctx, id, "Too late", "command:rename-pruned"); !errors.Is(err, local.ErrNotFound) && !errors.Is(err, local.ErrRunRetired) {
		t.Fatal("retired Run", err)
	}
}

func TestEpicTaskChatNameSurvivesRunRename(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, options := emptyRuntime(t)
	options.RunName = "Explicit coordinator name"
	options.EpicName = "Yolo Epic: 001"
	start, err := e.Start(ctx, options)
	if err != nil || start.Receipt.Rejection != nil {
		t.Fatal(start, err)
	}
	id := start.Receipt.RunID
	saved, err := e.Store.ReadAuthority(ctx, local.EpicNameKey(id))
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidatePublicSchema("EpicLaunchNameV1", saved.Data); err != nil {
		t.Fatal(err)
	}
	read := func(taskID, want string) {
		t.Helper()
		got, err := e.EpicTaskChatName(ctx, id, taskID)
		if err != nil || got != want {
			t.Fatalf("task %q: got %q, %v; want %q", taskID, got, err, want)
		}
	}
	read("default-805", "Yolo Epic: 001 task: 805")
	if err := e.RenameRun(ctx, id, "New coordinator name", "command:rename-epic"); err != nil {
		t.Fatal(err)
	}
	read("frontend-check", "Yolo Epic: 001 task: frontend-check")
	replay, err := e.Start(ctx, options)
	if err != nil || !replay.Duplicate || replay.Receipt.RunID != id {
		t.Fatal(replay, err)
	}
	read("default-008", "Yolo Epic: 001 task: 008")
	options.CommandID, options.EpicName = "command:epic-before-chat-naming", ""
	older, err := e.Start(ctx, options)
	if err != nil || older.Receipt.Rejection != nil {
		t.Fatal(older, err)
	}
	options.EpicName = "Yolo Epic: 001"
	replay, err = e.Start(ctx, options)
	if err != nil || !replay.Duplicate || replay.Receipt.RunID != older.Receipt.RunID {
		t.Fatal(replay, err)
	}
	name, err := e.EpicTaskChatName(ctx, older.Receipt.RunID, "default-805")
	if err != nil || name != "" {
		t.Fatal(name, err)
	}
}
