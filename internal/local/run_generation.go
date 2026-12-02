package local

import (
	"context"
	"database/sql"
)

const runGenerationSchema = `CREATE TABLE prestable_runs(run_id TEXT PRIMARY KEY, retired_cut INTEGER CHECK(retired_cut>0));
CREATE INDEX prestable_retired_cut ON prestable_runs(retired_cut) WHERE retired_cut IS NOT NULL;
`
const generationOneHeader = "PRAGMA application_id=1347569229;"

// Run generation is independent of the workflow-specific state version. The
// application ID also fences binaries that predate the retirement protocol.
func runGeneration(ctx context.Context, conn *sql.Conn) (int, error) {
	var id int
	if err := conn.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); err != nil {
		return 0, err
	}
	switch id {
	case legacyApplicationID:
		return 0, nil
	case applicationID:
		return 1, nil
	default:
		return 0, ErrIncompatible
	}
}

// missingRun is also used for historical reads before a live Run was born.
func missingRun(ctx context.Context, conn *sql.Conn, id string) error {
	generation, err := runGeneration(ctx, conn)
	if err != nil {
		return err
	}
	if generation == 1 {
		var retired bool
		if err := conn.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM prestable_runs WHERE run_id=? AND retired_cut IS NOT NULL)", id).Scan(&retired); err != nil {
			return err
		}
		if retired {
			return ErrRunRetired
		}
	}
	return ErrNotFound
}

// RunRetirementPopulation returns stored payload sizes, excluding shared
// fragments and receipts. It never materializes historical event payloads.
func (s *Store) RunRetirementPopulation(ctx context.Context) (int, map[string]int64, error) {
	conn, err := s.begin(ctx, false)
	if err != nil {
		return 0, nil, err
	}
	defer rollbackClose(conn)
	generation, err := runGeneration(ctx, conn)
	if err != nil {
		return 0, nil, err
	}
	source := "runs r"
	if generation == 1 {
		source += " JOIN prestable_runs p ON p.run_id=r.run_id"
	}
	rows, err := conn.QueryContext(ctx, "SELECT r.run_id,length(r.snapshot)+COALESCE((SELECT sum(length(data)+coalesce(length(state_after),0)) FROM events WHERE run_id=r.run_id),0) FROM "+source)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	sizes := map[string]int64{}
	for rows.Next() {
		var id string
		var size int64
		if err := rows.Scan(&id, &size); err != nil {
			return 0, nil, err
		}
		sizes[id] = size
	}
	return generation, sizes, rows.Err()
}

// Freeze the original population once, in the same transaction as pruning
// and the authority receipt. Later calls can only prune a member of that set.
func prepareRunRetirement(ctx context.Context, conn *sql.Conn, deleting map[string]int64) error {
	generation, err := runGeneration(ctx, conn)
	if err != nil {
		return err
	}
	if generation == 0 {
		_, err = conn.ExecContext(ctx, runGenerationSchema+"INSERT INTO prestable_runs(run_id) SELECT run_id FROM runs;"+generationOneHeader)
		if err != nil {
			return err
		}
	}
	for id := range deleting {
		var eligible bool
		if err := conn.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM prestable_runs WHERE run_id=?)", id).Scan(&eligible); err != nil {
			return err
		}
		if !eligible {
			return ErrIncompatible
		}
	}
	return nil
}

// CheckRunRetired probes the tombstone without decoding a live Run. Monitor
// caches use it after access checks before serving a retained read model.
func (s *Store) CheckRunRetired(ctx context.Context, id string) error {
	conn, err := s.begin(ctx, false)
	if err != nil {
		return err
	}
	defer rollbackClose(conn)
	return checkRunRetired(ctx, conn, id)
}

func checkRunRetired(ctx context.Context, conn *sql.Conn, id string) error {
	err := missingRun(ctx, conn, id)
	if err == ErrNotFound {
		return nil
	}
	return err
}

// RetirementSince tells a cached observer when its population is obsolete.
func (s *Store) RetirementSince(ctx context.Context, cut int64) (bool, error) {
	conn, err := s.begin(ctx, false)
	if err != nil {
		return false, err
	}
	defer rollbackClose(conn)
	generation, err := runGeneration(ctx, conn)
	if err != nil || generation == 0 {
		return false, err
	}
	var stale bool
	err = conn.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM prestable_runs WHERE retired_cut>?)", cut).Scan(&stale)
	return stale, err
}

// The legacy set is a partition: a protected ID has a live Run, a retired
// ID has a committed authority receipt at its removal cut.
func verifyRunGeneration(ctx context.Context, conn *sql.Conn, cut int64) error {
	generation, err := runGeneration(ctx, conn)
	if err != nil || generation == 0 {
		return err
	}
	var inconsistent bool
	err = conn.QueryRowContext(ctx, `SELECT EXISTS(
SELECT 1 FROM prestable_runs p LEFT JOIN runs r ON p.run_id=r.run_id
LEFT JOIN authority_commands c ON c.cut=p.retired_cut
WHERE (p.retired_cut IS NULL AND r.run_id IS NULL)
OR (p.retired_cut IS NOT NULL AND (r.run_id IS NOT NULL OR p.retired_cut>? OR c.cut IS NULL)))`, cut).Scan(&inconsistent)
	if err != nil {
		return err
	}
	if inconsistent {
		return ErrIntegrity
	}
	return nil
}
