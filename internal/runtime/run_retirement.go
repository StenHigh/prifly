package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/stenhigh/prifly/internal/local"
)

type RunRetirementReview struct {
	SchemaVersion string            `json:"schema_version"`
	AuthorityID   string            `json:"authority_id"`
	Epoch         int64             `json:"epoch"`
	Root          string            `json:"root"`
	Generation    int               `json:"generation"`
	Cut           int64             `json:"cut"`
	Runs          map[string]int64  `json:"runs"`
	Protected     map[string]string `json:"protected"`
	HistoryBytes  int64             `json:"history_bytes"`
	ReviewDigest  string            `json:"review_digest"`
}

type RunRetirementResult struct {
	SchemaVersion string `json:"schema_version"`
	AuthorityID   string `json:"authority_id"`
	Generation    int    `json:"generation"`
	ReviewDigest  string `json:"review_digest"`
	DeletedRuns   int    `json:"deleted_runs"`
}

func (e *Engine) protectRetainedRuns(ctx context.Context, plan *CleanupPlan) error {
	protect := func(id, reason string) {
		if _, ok := plan.Runs[id]; ok {
			delete(plan.Runs, id)
			plan.Protected[id] = reason
		}
	}
	slots, err := e.Store.Slots(ctx)
	if err != nil {
		return err
	}
	for _, id := range slots {
		protect(id, "Run удерживает слот исполнения")
	}
	waiters, err := e.Store.SlotWaiters(ctx)
	if err != nil {
		return err
	}
	for id := range waiters {
		protect(id, "Run ожидает слот исполнения")
	}
	schedules, _, err := e.readSchedules(ctx)
	if err != nil {
		return err
	}
	for _, entry := range schedules.Schedules {
		for _, slot := range entry.Slots {
			if slot.Disposition == "firing" {
				protect(slot.RunID, "Расписание ожидает подтверждения запуска")
			}
		}
	}
	after := ""
	for {
		more, err := e.Store.VisitEpicStates(ctx, after, 100, func(state local.AuthoritySnapshot) error {
			after = state.Key
			epic, err := e.decodeEpic(state)
			if err != nil {
				return err
			}
			reason := "Сохраняется история эпика " + epic.Plan.OrchestratorRunID
			protect(epic.Plan.OrchestratorRunID, reason)
			for _, task := range epic.Tasks {
				protect(task.RunID, reason)
				for _, id := range task.RunHistory {
					protect(id, reason)
				}
				if task.Launch != nil {
					protect(task.Launch.RunID, reason)
				}
				if task.Confirmation != nil {
					protect(task.Confirmation.RunID, reason)
				}
			}
			return nil
		})
		if err != nil || !more {
			return err
		}
	}
}

func (e *Engine) PreviewRunRetirement(ctx context.Context) (RunRetirementReview, error) {
	review, _, err := e.runRetirementPlan(ctx)
	return review, err
}

func (e *Engine) runRetirementPlan(ctx context.Context) (RunRetirementReview, json.RawMessage, error) {
	var review RunRetirementReview

	if _, err := e.readAccess(ctx); err != nil {
		return review, nil, err
	}
	cut, err := e.Store.ReadCut(ctx)
	if err != nil {
		return review, nil, err
	}
	generation, sizes, err := e.Store.RunRetirementPopulation(ctx)
	if err != nil {
		return review, nil, err
	}
	plan := CleanupPlan{Runs: map[string]int64{}, Protected: map[string]string{}}
	runs, err := e.selectCleanupRuns(ctx, "", sizes, &plan)
	if err != nil {
		return review, nil, err
	}
	review = RunRetirementReview{SchemaVersion: "run-retirement-review/1", AuthorityID: e.Installation.ID, Epoch: e.Store.Info().Epoch, Root: e.Root, Generation: generation, Cut: cut, Runs: plan.Runs, Protected: plan.Protected}
	// Keep the confined workspace identities for a later, separately reviewed
	// file collection. The generation transition itself only writes SQLite.
	workspaces := map[string]cleanupFile{}
	root, err := os.OpenRoot(e.Root)
	if err != nil {
		return review, nil, err
	}
	defer root.Close()
	record := func(path, expected string) error {
		if path == "" {
			return nil
		}
		relative := filepath.Join(e.Config.Configuration.WorkspaceRoot, expected)
		if !safeRelative(relative) || filepath.Dir(relative) != e.Config.Configuration.WorkspaceRoot || path != filepath.Join(e.Installation.ProjectRoot, relative) {
			return local.ErrUnsafePath
		}
		file, err := inspectCleanupFile(root, relative)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !file.Directory {
			return local.ErrUnsafePath
		}
		workspaces[relative] = file
		return nil
	}
	for id := range plan.Runs {
		review.HistoryBytes += sizes[id]
		for _, a := range runs[id].Attempts {
			if a != nil {
				if err := record(a.Workspace, strings.TrimPrefix(a.ID, "attempt:")); err != nil {
					return review, nil, err
				}
			}
		}
		for _, c := range runs[id].CheckExecutions {
			if c != nil {
				if err := record(c.Workspace, strings.TrimPrefix(c.ID, "check:")); err != nil {
					return review, nil, err
				}
			}
		}
	}
	audit, err := canonical(map[string]any{"schema_version": "local-retention/1", "actor": e.owner, "runs": plan.Runs, "retained_audit": plan.audit, "workspace_roots": workspaces})
	if err != nil {
		return review, nil, err
	}
	rootIdentity, err := inspectCleanupFile(root, ".")
	if err != nil {
		return review, nil, err
	}
	data, err := canonical(map[string]any{"review": review, "root_identity": rootIdentity, "audit_digest": rawDigest(audit)})
	if err != nil {
		return review, nil, err
	}
	head, err := e.Store.ReadCut(ctx)
	if err != nil {
		return review, nil, err
	}
	if head != cut {
		return review, nil, fault("cleanup_plan_changed", "authority changed during preview; request a fresh list")
	}
	review.ReviewDigest = rawDigest(data)
	return review, audit, nil
}

func (e *Engine) RetireRuns(ctx context.Context, digest string) (RunRetirementResult, error) {
	var result RunRetirementResult
	if !e.maintenance || e.ReadOnly {
		return result, fault("maintenance_required", "exclusive writable authority access required")
	}
	if _, err := e.readAccess(ctx); err != nil {
		return result, err
	}
	if !retentionDigest.MatchString(digest) || len(digest) != 71 {
		return result, fault("cleanup_plan_changed", "supply the exact review digest")
	}
	hash := strings.TrimPrefix(digest, "sha256:")
	payload, err := canonical(map[string]string{"operation": "storage.runs.retire", "review_digest": digest})
	if err != nil {
		return result, err
	}
	cmd := local.AuthorityCommand{Key: "retention:r" + hash[:30], ID: "retire:" + hash, Actor: e.owner, Payload: payload}
	saved, err := e.Store.LookupAuthorityReceipt(ctx, cmd)
	if err == nil {
		if saved.Rejection != nil {
			return result, saved.Rejection
		}
		err = json.Unmarshal(saved.Result, &result)
		return result, err
	}
	if !errors.Is(err, local.ErrNotFound) {
		return result, err
	}
	if e.driverLive() {
		return result, fault("storage_busy", "driver is still active")
	}
	review, audit, err := e.runRetirementPlan(ctx)
	if err != nil {
		return result, err
	}
	if review.ReviewDigest != digest {
		return result, fault("cleanup_plan_changed", "authority changed; preview and confirm the new list")
	}
	result = RunRetirementResult{SchemaVersion: "run-retirement-result/1", AuthorityID: review.AuthorityID, Generation: 1, ReviewDigest: digest, DeletedRuns: len(review.Runs)}
	encoded, err := canonical(result)
	if err != nil {
		return result, err
	}
	cmd.ExpectedCut = &review.Cut
	cmd.StaleRejectionCode = "cleanup_plan_changed"
	applied, err := e.Store.ApplyAuthority(ctx, cmd, func(local.AuthoritySnapshot) (local.AuthorityChange, error) {
		return local.AuthorityChange{Data: audit, Result: encoded, PruneRuns: review.Runs, RetirePrestable: true}, nil
	})
	if err != nil {
		return RunRetirementResult{}, err
	}
	if applied.Receipt.Rejection != nil {
		return RunRetirementResult{}, applied.Receipt.Rejection
	}
	return result, nil
}
