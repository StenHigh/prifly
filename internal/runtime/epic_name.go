package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/stenhigh/prifly/internal/local"
)

const EpicLaunchNameVersion = "epic-launch-name/1"

type EpicLaunchName struct {
	SchemaVersion  string `json:"schema_version"`
	OrchestratorID string `json:"orchestrator_run_id"`
	Name           string `json:"name"`
}

// NormalizeEpicLaunchName allows the project prefix in addition to a full
// external ID, which can already be as long as a Run name.
func NormalizeEpicLaunchName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if !validDisplayName(name, 8192) {
		return "", fault("invalid_run_name", "provide a single-line epic launch name of at most 8192 bytes")
	}
	return name, nil
}

// EpicDisplayNumber selects a display suffix without changing the source ID.
func EpicDisplayNumber(id, number string) string {
	if digits, ok := strings.CutPrefix(id, "default-"); ok && digits != "" &&
		!strings.ContainsFunc(digits, func(r rune) bool { return r < '0' || r > '9' }) {
		return digits
	}
	if number != "" {
		return number
	}
	return id
}

func encodeEpicName(runID, name string) (json.RawMessage, error) {
	if name == "" {
		return nil, nil
	}
	normalized, err := NormalizeEpicLaunchName(name)
	if err != nil {
		return nil, err
	}
	return canonical(EpicLaunchName{SchemaVersion: EpicLaunchNameVersion, OrchestratorID: runID, Name: normalized})
}

// EpicTaskChatName uses the name pinned at launch. A later Run rename only
// affects Full, including when this task becomes ready after that rename.
func (e *Engine) EpicTaskChatName(ctx context.Context, runID, taskID string) (string, error) {
	if _, err := e.readAccess(ctx); err != nil {
		return "", err
	}
	snapshot, err := e.Store.ReadAuthority(ctx, local.EpicNameKey(runID))
	if errors.Is(err, local.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var launch EpicLaunchName
	if json.Unmarshal(snapshot.Data, &launch) != nil || launch.SchemaVersion != EpicLaunchNameVersion || launch.OrchestratorID != runID {
		return "", local.ErrIntegrity
	}
	if name, err := NormalizeEpicLaunchName(launch.Name); err != nil || name != launch.Name {
		return "", local.ErrIntegrity
	}
	return launch.Name + " task: " + EpicDisplayNumber(taskID, ""), nil
}
