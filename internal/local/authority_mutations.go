package local

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// AuthorityMutation is an internal pure reducer. Its stable inputs must be in
// the containing command payload and it must not run on a receipt-only retry.
type AuthorityMutation struct {
	Key       string
	Transform func(AuthoritySnapshot) (json.RawMessage, error)
}

type authorityWrite struct {
	key     string
	version int64
	data    json.RawMessage
}

func validateAuthorityMutations(command Command) error {
	seen := map[string]bool{StorageBudgetKey: true}
	if command.Control != nil {
		seen[command.Control.Key] = true
	}
	if len(command.AuthorityMutations) > 8 {
		return errors.New("too many authority mutations")
	}
	for _, mutation := range command.AuthorityMutations {
		if !validAuthorityKey(mutation.Key) || seen[mutation.Key] || mutation.Transform == nil {
			return errors.New("invalid or duplicate authority mutation")
		}
		seen[mutation.Key] = true
	}
	return nil
}

func prepareAuthorityWrites(ctx context.Context, conn *sql.Conn, mutations []AuthorityMutation, nextRunVersion, nextEventSeq int64) ([]authorityWrite, error) {
	writes := make([]authorityWrite, 0, len(mutations))
	for _, mutation := range mutations {
		snapshot, err := loadAuthoritySnapshot(ctx, conn, mutation.Key)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, err
		}
		snapshot.NextRunVersion = nextRunVersion
		snapshot.NextEventSeq = nextEventSeq
		data, err := applyControlMutation(mutation.Transform, snapshot)
		if err != nil {
			return nil, err
		}
		if len(data) == 0 || len(data) > MaxSnapshotBytes || !json.Valid(data) {
			return nil, errors.New("authority mutation requires bounded valid state")
		}
		writes = append(writes, authorityWrite{key: mutation.Key, version: snapshot.Version + 1, data: data})
	}
	return writes, nil
}

func (write authorityWrite) apply(ctx context.Context, conn *sql.Conn, cut int64) error {
	_, err := conn.ExecContext(ctx, `INSERT INTO authority_states(state_key,version,cut,data,digest) VALUES(?,?,?,?,?)
ON CONFLICT(state_key) DO UPDATE SET version=excluded.version,cut=excluded.cut,data=excluded.data,digest=excluded.digest`,
		write.key, write.version, cut, []byte(write.data), digestBytes(write.data))
	return err
}
