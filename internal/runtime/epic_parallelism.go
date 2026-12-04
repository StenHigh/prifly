package runtime

import (
	"context"

	"github.com/stenhigh/prifly/internal/local"
)

const EpicParallelismCommandVersion = "epic-parallelism-command/1"

type EpicParallelismCommand struct {
	SchemaVersion   string `json:"schema_version"`
	OrchestratorID  string `json:"orchestrator_run_id"`
	CommandID       string `json:"command_id"`
	ExpectedVersion int64  `json:"expected_version"`
	Parallelism     int    `json:"parallelism"`
}

func (e *Engine) SetEpicParallelism(ctx context.Context, request EpicParallelismCommand) (local.AuthorityApplyResult, error) {
	if request.SchemaVersion != EpicParallelismCommandVersion || request.ExpectedVersion < 1 {
		return local.AuthorityApplyResult{}, fault("epic_command_invalid", "command version and expected epic version are required")
	}
	cmd, err := e.epicAuthorityCommand(ctx, request.OrchestratorID, request.CommandID, "set-parallelism", request)
	if err != nil {
		return local.AuthorityApplyResult{}, err
	}
	cmd.ExpectedVersion = &request.ExpectedVersion
	cmd.StaleRejectionCode = "epic_version_conflict"
	return e.applyEpic(ctx, cmd, func(epic *Epic) (any, error) {
		if epic.Status != "active" {
			return nil, local.Reject("epic_state_conflict", "only an active epic can change its parallelism")
		}
		if request.Parallelism < 1 || request.Parallelism > len(epic.Plan.Tasks) {
			return nil, local.Reject("epic_parallelism_invalid", "parallelism must be between 1 and the number of epic tasks")
		}
		epic.SchemaVersion, epic.Parallelism = EpicStateVersionV2, request.Parallelism
		return map[string]int{"parallelism": epic.Parallelism}, nil
	})
}
