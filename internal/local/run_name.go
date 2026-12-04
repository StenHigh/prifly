package local

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// RunNameKey identifies the mutable name associated with a Run in this store.
func RunNameKey(runID string) string {
	digest := strings.TrimPrefix(digestBytes([]byte(runID)), "sha256:")
	return "run_name:x" + digest[:31] + ":x" + digest[31:62] + ":x" + digest[62:]
}

func readRunName(ctx context.Context, conn *sql.Conn, runID string) (AuthoritySnapshot, error) {
	name, err := loadAuthoritySnapshot(ctx, conn, RunNameKey(runID))
	if errors.Is(err, ErrNotFound) {
		return name, nil
	}
	return name, err
}

func readRunNameVersions(ctx context.Context, conn *sql.Conn, page []Snapshot) error {
	if len(page) == 0 {
		return nil
	}
	keys := make([]any, len(page))
	index := make(map[string]int, len(page))
	for i, run := range page {
		key := RunNameKey(run.RunID)
		keys[i], index[key] = key, i
	}
	rows, err := conn.QueryContext(ctx, "SELECT state_key,version FROM authority_states WHERE state_key IN ("+placeholders(len(keys))+")", keys...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var version int64
		if err := rows.Scan(&key, &version); err != nil {
			return err
		}
		page[index[key]].NameVersion = version
	}
	return rows.Err()
}
