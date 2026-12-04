package runtime

import (
	"context"

	"github.com/stenhigh/prifly/internal/local"
)

type MonitorEpicSummary struct {
	OrchestratorID string `json:"orchestrator_run_id"`
	RunName        string `json:"run_name,omitempty"`
	Status         string `json:"status"`
	TaskCount      int    `json:"task_count"`
	Confirmed      int    `json:"confirmed"`
}

func (e *Engine) MonitorEpics(ctx context.Context, after string) ([]MonitorEpicSummary, string, error) {
	if _, err := e.readAccess(ctx); err != nil {
		return nil, "", err
	}
	start := ""
	if after != "" {
		start = epicKey(after)
	}
	page := []MonitorEpicSummary{}
	more, err := e.Store.VisitEpicStates(ctx, start, 50, func(state local.AuthoritySnapshot) error {
		epic, err := e.decodeEpic(state)
		if err != nil {
			return err
		}
		row := MonitorEpicSummary{OrchestratorID: epic.Plan.OrchestratorRunID, Status: epic.Status, TaskCount: len(epic.Tasks)}
		for _, task := range epic.Tasks {
			if task.Confirmation != nil {
				row.Confirmed++
			}
		}
		page = append(page, row)
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	// Read current names independently of the indexed Run summaries.
	for i := range page {
		page[i].RunName, err = e.readRunName(ctx, page[i].OrchestratorID)
		if err != nil {
			return nil, "", err
		}
	}
	if more {
		return page, page[len(page)-1].OrchestratorID, nil
	}
	return page, "", nil
}

func (e *Engine) MonitorEpicRunName(ctx context.Context, id string) (string, error) {
	if _, err := e.readAccess(ctx); err != nil {
		return "", err
	}
	return e.readRunName(ctx, id)
}

// MonitorEpicQuestion is a read-only link to the exact ledger entry in a Run
// continuation. It does not participate in epic dispatch or confirmation.
type MonitorEpicQuestion struct {
	RunID  string                `json:"run_id"`
	Title  string                `json:"title"`
	Target MonitorDecisionTarget `json:"target"`
}

func (e *Engine) MonitorEpicContinuationQuestions(ctx context.Context, epic EpicView, candidates []string) (map[string][]MonitorEpicQuestion, error) {
	if _, err := e.readAccess(ctx); err != nil {
		return nil, err
	}
	tasks := make(map[string]string, len(epic.Tasks))
	for _, task := range epic.Tasks {
		if task.State.RunID != "" {
			tasks[task.State.RunID] = task.Definition.ID
		}
	}
	questions := make(map[string][]MonitorEpicQuestion)
	if len(tasks) == 0 {
		return questions, nil
	}
	for _, id := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if tasks[id] != "" {
			continue
		}
		run, err := e.liveRun(ctx, id)
		if err != nil || run.terminal() || run.Fork == nil {
			continue
		}
		target, title := monitorPendingQuestion(run)
		if target == nil {
			continue
		}
		task := e.monitorContinuationTask(ctx, run, tasks)
		if task == "" {
			continue
		}
		binding, err := e.EpicRunBinding(ctx, id)
		if err != nil || binding != nil && (binding.OrchestratorID != epic.OrchestratorID || binding.TaskID != task) {
			continue
		}
		questions[task] = append(questions[task], MonitorEpicQuestion{RunID: id, Title: title, Target: *target})
	}
	return questions, ctx.Err()
}

func (e *Engine) monitorContinuationTask(ctx context.Context, run Run, tasks map[string]string) string {
	seen := map[string]bool{run.ID: true}
	for range continuationChainLimit {
		fork, err := epicBindingSource(run)
		if err != nil || fork.Reason == RecoveryReason || seen[fork.SourceRunID] {
			return ""
		}
		seen[fork.SourceRunID] = true
		snapshot, err := e.Store.SnapshotAtVersion(ctx, fork.SourceRunID, fork.SourceRunVersion)
		if err != nil {
			return ""
		}
		run, err = e.decodeSnapshot(snapshot)
		if err != nil || run.ID != fork.SourceRunID || !run.terminal() {
			return ""
		}
		if task := tasks[run.ID]; task != "" {
			return task
		}
	}
	return ""
}
