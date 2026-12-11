package local

import "context"

// AuthorityStates lists the states in one authority namespace. A namespace
// excludes its neighbours, for example epic excludes epic_run.
func (s *Store) AuthorityStates(ctx context.Context, namespace string) ([]AuthoritySnapshot, error) {
	if !validAuthorityKey(namespace) {
		return nil, ErrIntegrity
	}
	rows, err := s.db.QueryContext(ctx, `SELECT state_key,version,cut,data,digest
FROM authority_states WHERE state_key>=? AND state_key<? ORDER BY state_key`, namespace+":", namespace+";")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var states []AuthoritySnapshot
	for rows.Next() {
		var state AuthoritySnapshot
		var digest string
		if err := rows.Scan(&state.Key, &state.Version, &state.Cut, scanJSON{&state.Data}, &digest); err != nil {
			return nil, err
		}
		if digestBytes(state.Data) != digest {
			return nil, ErrIntegrity
		}
		states = append(states, state)
	}
	return states, rows.Err()
}
