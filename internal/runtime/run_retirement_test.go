package runtime

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/stenhigh/prifly/internal/local"
)

func closeAsPrestableFixture(t *testing.T, e *Engine) {
	t.Helper()
	path := filepath.Join(e.Root, e.Config.Configuration.StateRoot, "state.sqlite3")
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("DROP TABLE prestable_runs; PRAGMA application_id=1347569228"); err != nil {
		t.Fatal(err)
	}
}

func TestGenerationReviewKeepsCurrentRunsAndSharedBytes(t *testing.T) {
	t.Parallel()
	e, options := emptyRuntime(t)
	ctx := context.Background()
	root := e.Root
	legacy, err := e.Start(ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	id := legacy.Receipt.RunID
	run := driverRun(t, e, id)
	brief := run.Brief
	_, original, err := e.Artifact(brief)
	if err != nil {
		t.Fatal(err)
	}
	pendingOptions := options
	pendingOptions.CommandID = "command:legacy-pending"
	pending, err := e.Start(ctx, pendingOptions)
	if err != nil {
		t.Fatal(err)
	}
	pendingID := pending.Receipt.RunID
	closeAsPrestableFixture(t, e)
	writer, err := Open(root, false)
	if err != nil {
		t.Fatal(err)
	}
	before, err := writer.PreviewRunRetirement(ctx)
	if err != nil || before.Generation != 0 || before.Protected[id] == "" || len(before.Runs) != 0 {
		t.Fatal(before, err)
	}
	if err = writer.Drive(ctx, id); err != nil {
		t.Fatal(err)
	}
	ready, err := writer.PreviewRunRetirement(ctx)
	if err != nil || ready.Runs[id] == 0 || ready.Protected[pendingID] == "" || ready.HistoryBytes == 0 {
		t.Fatal(ready, err)
	}
	if err = validatePublic(t, "RunRetirementReview", ready); err != nil {
		t.Fatal(err)
	}
	writer.Close()
	m, err := OpenMonitorMaintenance(root, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.RetireRuns(ctx, before.ReviewDigest); err == nil {
		t.Fatal("stale review accepted")
	}
	result, err := m.RetireRuns(ctx, ready.ReviewDigest)
	if err != nil || result.DeletedRuns != 1 || result.Generation != 1 {
		t.Fatal(result, err)
	}
	if err = validatePublic(t, "RunRetirementResult", result); err != nil {
		t.Fatal(err)
	}
	m.Close()
	m, err = OpenMonitorMaintenance(root, false)
	if err != nil {
		t.Fatal(err)
	}
	again, err := m.RetireRuns(ctx, ready.ReviewDigest)
	if err != nil || again != result {
		t.Fatal(again, err)
	}
	if _, err = m.Attachments(ctx, id); !errors.Is(err, local.ErrRunRetired) {
		t.Fatal("retired attachments", err)
	}
	if _, err = m.View(ctx, id); !errors.Is(err, local.ErrRunRetired) {
		t.Fatal("retired Run", err)
	}
	if _, err = m.View(ctx, "run:never-existed"); !errors.Is(err, local.ErrNotFound) {
		t.Fatal("unknown Run", err)
	}
	if _, body, err := m.Artifact(brief); err != nil || string(body) != string(original) {
		t.Fatal("lost shared artifact", err)
	}
	options.CommandID = "command:current"
	start, err := m.Start(ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	current := driverRun(t, m, start.Receipt.RunID)
	if current.SchemaVersion != run.SchemaVersion {
		t.Fatal("fixture must create the same state format across generations")
	}
	preview, err := m.PreviewRunRetirement(ctx)
	if err != nil || preview.Generation != 1 || len(preview.Runs) != 0 || len(preview.Protected) != 1 || preview.Protected[pendingID] == "" {
		t.Fatal(preview, err)
	}
	if err = m.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err = reopened.Drive(ctx, pendingID); err != nil {
		t.Fatal(err)
	}
	preview, err = reopened.PreviewRunRetirement(ctx)
	if err != nil || len(preview.Runs) != 1 || preview.Runs[pendingID] == 0 {
		t.Fatal(preview, err)
	}
	duplicate, err := reopened.Start(ctx, options)
	if err != nil || !duplicate.Duplicate || duplicate.Receipt.Cut != start.Receipt.Cut {
		t.Fatal(duplicate, err)
	}
	stop := RestrictCommand{SchemaVersion: "1", CommandID: "command:pause-new", Scope: "run", ScopeID: current.ID, Kind: "pause", Reason: "pause for review"}
	if _, err = reopened.Restrict(ctx, stop); err != nil {
		t.Fatal(err)
	}
	paused := driverRun(t, reopened, current.ID)
	released, err := reopened.Release(ctx, ReleaseRequest{"command:release-new", current.ID, paused.ControlEpoch, []StopGeneration{{paused.Stops[0].ID, paused.Stops[0].Generation}}, "reviewed"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.Resume(ctx, current.ID, "command:resume-new", "reviewed", released.Receipt.Version); err != nil {
		t.Fatal(err)
	}
	if err = reopened.Drive(ctx, current.ID); err != nil {
		t.Fatal(err)
	}
}

func TestRetirementKeepsScheduleFiringAcrossCutover(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, schedule := createdSchedule(t, []string{"09:00", "21:00"}, nil)
	backdateSchedule(t, e, schedule.ID, time.Now().Add(-72*time.Hour))
	fired, err := e.FireDueSlots(ctx, schedule.ID)
	if err != nil || len(fired) < 2 {
		t.Fatal(fired, err)
	}
	finished := fired[0].RunID
	for _, decision := range fired {
		if err := e.Drive(ctx, decision.RunID); err != nil {
			t.Fatal(err)
		}
	}
	// Stop between the next slot's Start and its ledger confirmation.
	record, version, err := e.readSchedules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	entry := record.entry(schedule.ID)
	watermark, err := time.Parse(time.RFC3339Nano, entry.DecidedThrough)
	if err != nil {
		t.Fatal(err)
	}
	calendar, inputs, err := e.scheduleDocuments(schedule)
	if err != nil {
		t.Fatal(err)
	}
	due, err := dueSlots(schedule, calendar, watermark, watermark.Add(24*time.Hour))
	if err != nil || len(due) == 0 {
		t.Fatal(due, err)
	}
	next := due[0]
	slot := SlotDecision{SlotID: slotID(schedule.ID, next.localTime, next.fold), LocalTime: next.localTime,
		InstantUTC: next.instant.Format(time.RFC3339Nano), Fold: next.fold, Disposition: "firing", Decided: e.clock.now()}
	slot.CommandID = scheduleCommandID(schedule.ID, slot.SlotID)
	slot.RunID = startRunID(e.owner, slot.CommandID)
	if err = e.recordSlotDecision(ctx, version, schedule.ID, slot, nil); err != nil {
		t.Fatal(err)
	}
	if err = e.startSlotRun(ctx, schedule, inputs, slot.CommandID); err != nil {
		t.Fatal(err)
	}
	pending := slot.RunID
	if err = e.Drive(ctx, pending); err != nil {
		t.Fatal(err)
	}
	closeAsPrestableFixture(t, e)
	maintenance, err := OpenMonitorMaintenance(e.Root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer maintenance.Close()
	review, err := maintenance.PreviewRunRetirement(ctx)
	if err != nil || review.Runs[finished] == 0 || review.Protected[pending] == "" {
		t.Fatal(review, err)
	}
	if _, err = maintenance.RetireRuns(ctx, review.ReviewDigest); err != nil {
		t.Fatal(err)
	}
	if _, err = maintenance.View(ctx, finished); !errors.Is(err, local.ErrRunRetired) {
		t.Fatal(err)
	}
	decisions, err := maintenance.FireDueSlots(ctx, schedule.ID)
	if err != nil || len(decisions) == 0 || decisions[0].RunID != pending || decisions[0].Disposition != "fired" {
		t.Fatal(decisions, err)
	}
}

func TestRetirementProtectsSourceChainAcrossGenerations(t *testing.T) {
	t.Parallel()
	plan := CleanupPlan{Runs: map[string]int64{"source": 1, "intermediate": 2, "unrelated": 3}, Protected: map[string]string{}}
	runs := map[string]Run{"current": {Fork: &ForkProvenance{SourceRunID: "intermediate"}}, "intermediate": {Fork: &ForkProvenance{SourceRunID: "source"}}}
	protectForkSources(runs, &plan)
	if len(plan.Runs) != 1 || plan.Runs["unrelated"] != 3 || plan.Protected["intermediate"] == "" || plan.Protected["source"] == "" {
		t.Fatal(plan)
	}
}
