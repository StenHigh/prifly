package runtime

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stenhigh/prifly/internal/local"
)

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
	path := filepath.Join(root, e.Config.Configuration.StateRoot, "state.sqlite3")
	if err = e.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("DROP TABLE prestable_runs; PRAGMA application_id=1347569228"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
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
	if err != nil || ready.Runs[id] == 0 || ready.HistoryBytes == 0 {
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
	if err != nil || preview.Generation != 1 || len(preview.Runs)+len(preview.Protected) != 0 {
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

func TestRetirementProtectsSourceChainAcrossGenerations(t *testing.T) {
	t.Parallel()
	plan := CleanupPlan{Runs: map[string]int64{"source": 1, "intermediate": 2, "unrelated": 3}, Protected: map[string]string{}}
	runs := map[string]Run{"current": {Fork: &ForkProvenance{SourceRunID: "intermediate"}}, "intermediate": {Fork: &ForkProvenance{SourceRunID: "source"}}}
	protectForkSources(runs, &plan)
	if len(plan.Runs) != 1 || plan.Runs["unrelated"] != 3 || plan.Protected["intermediate"] == "" || plan.Protected["source"] == "" {
		t.Fatal(plan)
	}
}
