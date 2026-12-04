package runtime

import (
	"context"
	"github.com/stenhigh/prifly/internal/local"
)

type MonitorEpicSummary struct {
	OrchestratorID string `json:"orchestrator_run_id"`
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
	if more {
		return page, page[len(page)-1].OrchestratorID, nil
	}
	return page, "", nil
}
