package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/stenhigh/prifly/internal/local"
)

// NormalizeRunName validates a single-line display name at the input boundary.
func NormalizeRunName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if !validDisplayName(name, 4096) {
		return "", fault("invalid_run_name", "provide a nonempty single-line Run name of at most 4096 bytes")
	}
	return name, nil
}

func validDisplayName(name string, maxBytes int) bool {
	return name != "" && len(name) <= maxBytes && utf8.ValidString(name) && !strings.ContainsFunc(name, unicode.IsControl)
}

func (e *Engine) RenameRun(ctx context.Context, runID, name, commandID string) error {
	if e.ReadOnly {
		return local.ErrReadOnly
	}
	name, err := NormalizeRunName(name)
	if err != nil {
		return err
	}
	control, version, err := e.enrolControl(ctx)
	if err != nil {
		return err
	}
	if !control.allows(e.owner, "project", e.Config.ID, ControlOperationAdmit) {
		return fault("object_access_denied", "the principal cannot manage Runs for this project")
	}
	snapshot, err := e.Store.CurrentSnapshot(ctx, runID)
	if err != nil {
		return err
	}
	run, err := e.decodeSnapshot(snapshot)
	if err != nil {
		return err
	}
	data, err := canonical(name)
	if err != nil {
		return err
	}
	result, err := e.Store.ApplyAuthority(ctx, local.AuthorityCommand{
		ID: commandID, Actor: e.owner, Key: local.RunNameKey(run.ID), Payload: data,
		RunPins: []local.RunPin{{ID: run.ID, Version: snapshot.Version}},
		AuthorityGuards: []local.AuthorityGuard{{Key: AuthorityControlKey, Check: func(current local.AuthoritySnapshot) error {
			if current.Version != version {
				return local.Reject("control_conflict", "authority access changed")
			}
			return nil
		}}},
	}, func(local.AuthoritySnapshot) (local.AuthorityChange, error) {
		return local.AuthorityChange{Data: data, Result: json.RawMessage(`{}`)}, nil
	})
	if err == nil && result.Receipt.Rejection != nil {
		return result.Receipt.Rejection
	}
	return err
}

func decodeRunName(snapshot local.AuthoritySnapshot) (string, error) {
	if snapshot.Version == 0 {
		return "", nil
	}
	var name string
	if json.Unmarshal(snapshot.Data, &name) != nil {
		return "", local.ErrIntegrity
	}
	if normalized, err := NormalizeRunName(name); err != nil || normalized != name {
		return "", local.ErrIntegrity
	}
	return name, nil
}

func (e *Engine) readRunName(ctx context.Context, runID string) (string, error) {
	snapshot, err := e.Store.ReadAuthority(ctx, local.RunNameKey(runID))
	if errors.Is(err, local.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return decodeRunName(snapshot)
}
