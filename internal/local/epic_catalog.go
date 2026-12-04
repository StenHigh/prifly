package local

import "context"

// VisitEpicStates visits one key-ordered page within one read transaction.
// The visitor can discard each verified snapshot after extracting its summary.
func (s *Store) VisitEpicStates(ctx context.Context, after string, limit int, visit func(AuthoritySnapshot) error) (bool, error) {
	if s.info.StorageVersion < 2 {
		return false, nil
	}
	conn, err := s.begin(ctx, false)
	if err != nil {
		return false, err
	}
	defer rollbackClose(conn)
	if after == "" {
		after = "epic:"
	}
	rows, err := conn.QueryContext(ctx, "SELECT state_key,version,cut,data,digest FROM authority_states WHERE state_key > ? AND state_key >= 'epic:' AND state_key < 'epic;' ORDER BY state_key LIMIT ?", after, limit+1)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for count := 0; rows.Next(); count++ {
		if count == limit {
			return true, nil
		}
		var state AuthoritySnapshot
		var digest string
		if err := rows.Scan(&state.Key, &state.Version, &state.Cut, scanJSON{&state.Data}, &digest); err != nil {
			return false, err
		}
		if digestBytes(state.Data) != digest {
			return false, ErrIntegrity
		}
		if err := visit(state); err != nil {
			return false, err
		}
	}
	return false, rows.Err()
}
