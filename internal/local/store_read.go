package local

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

func (s *Store) Read(ctx context.Context, runID string, after int64, limit int) (ReadView, error) {
	return s.ReadAt(ctx, runID, -1, after, limit)
}

// CurrentSnapshot reads the verified live projection without loading historical
// event payloads. The read transaction covers any referenced packed bytes.
func (s *Store) CurrentSnapshot(ctx context.Context, runID string) (Snapshot, error) {
	if !validIdentity(runID) {
		return Snapshot{}, errors.New("invalid run identity")
	}
	conn, err := s.begin(ctx, false)
	if err != nil {
		return Snapshot{}, err
	}
	defer rollbackClose(conn)
	return loadSnapshotWithPacking(ctx, conn, runID, s.packedColumn("snapshot_packed"))
}

// ReadCut returns the current boundary of durable authority observations.
func (s *Store) ReadCut(ctx context.Context) (int64, error) {
	conn, err := s.begin(ctx, false)
	if err != nil {
		return 0, err
	}
	defer rollbackClose(conn)
	return currentCut(ctx, conn)
}

// ReadAt uses one SQLite read transaction. cut=-1 selects the current cut;
// cut=0 is the actual empty authority, not an alias for the latest state.
// Reading history never refreshes meters, runs a checkpoint or changes state.
func (s *Store) ReadAt(ctx context.Context, runID string, cut, after int64, limit int) (ReadView, error) {
	view := ReadView{Events: []Event{}}
	if !validIdentity(runID) || after < 0 {
		return view, errors.New("invalid read scope or cursor")
	}
	limit, err := readLimit(limit)
	if err != nil {
		return view, err
	}
	conn, err := s.begin(ctx, false)
	if err != nil {
		return view, err
	}
	defer rollbackClose(conn)
	view.Cut, err = readCut(ctx, conn, cut)
	if err != nil {
		return view, err
	}
	view.Snapshot, err = snapshotAt(ctx, conn, runID, view.Cut, s.packedColumn("state_packed"))
	if err != nil {
		return view, err
	}
	rows, err := conn.QueryContext(ctx, `SELECT seq,run_version,cut,type,schema_version,actor,command_id,data,digest,state_after,state_digest,`+s.packedColumn("state_packed")+` FROM events WHERE run_id=? AND seq>? AND seq<=? ORDER BY seq LIMIT ?`, runID, after, view.Snapshot.EventSeq, limit+1)
	if err != nil {
		return view, err
	}
	defer rows.Close()
	bytes := len(view.Snapshot.Data)
	for rows.Next() {
		var e Event
		e.RunID = runID
		var stateDigest sql.NullString
		var statePacked bool
		if err := rows.Scan(&e.Seq, &e.RunVersion, &e.Cut, &e.Type, &e.Version, &e.Actor, &e.CommandID, scanJSON{&e.Data}, &e.Digest, scanJSON{&e.StateAfter}, &stateDigest, &statePacked); err != nil {
			return view, err
		}
		if e.StateAfter, err = restore(ctx, conn, e.StateAfter, statePacked, stateDigest.String); err != nil {
			return view, err
		}
		if e.Version != EventVersion || !s.eventTypes[e.Type] {
			return view, ErrIncompatible
		}
		if digestBytes(e.Data) != e.Digest {
			return view, ErrIntegrity
		}
		bytes += len(e.Data) + len(e.StateAfter)
		if len(view.Events) == limit || bytes > 64<<20 {
			view.More = true
			break
		}
		view.Events = append(view.Events, e)
	}
	return view, rows.Err()
}

// ReadEventsOfType returns one Run's events of a single type, oldest first. It
// is bounded like every other read: a Run with more of them than the limit
// reports that the rest was not read, so a caller can say its answer is partial
// instead of quietly dropping history.
// Revision reports what a Run's stored state currently is, without reading it.
// A watchdog asks this on every tick and reads the Run itself only when the
// answer changed, which keeps an idle wait off the decoding path entirely.
func (s *Store) Revision(ctx context.Context, runID string) (int64, int64, error) {
	conn, err := s.begin(ctx, false)
	if err != nil {
		return 0, 0, err
	}
	defer rollbackClose(conn)
	var version, sequence int64
	err = conn.QueryRowContext(ctx, "SELECT version,event_seq FROM runs WHERE run_id=?", runID).Scan(&version, &sequence)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, missingRun(ctx, conn, runID)
	}
	return version, sequence, err
}

// RunHistoryPage indexes recoverable frames by sequence. Several events may
// share a cut, and publications can share a Run version. Index the last
// snapshot in each cut, including cuts with several snapshots in older Runs.
// Reading the index never loads the snapshot payload.
type RunHistoryPage struct {
	Cuts    []int64 `json:"cuts"`
	Through int64   `json:"through"`
	After   int64   `json:"after"`
	More    bool    `json:"more"`
}

func (s *Store) RunHistory(ctx context.Context, id string, after, through int64, limit int) (RunHistoryPage, error) {
	page := RunHistoryPage{Cuts: []int64{}, After: after, Through: through}
	if !validIdentity(id) || after < 0 || through < -1 {
		return page, errors.New("invalid Run history cursor")
	}
	limit, err := readLimit(limit)
	if err != nil {
		return page, err
	}
	conn, err := s.begin(ctx, false)
	if err != nil {
		return page, err
	}
	defer rollbackClose(conn)
	var head int64
	if err := conn.QueryRowContext(ctx, "SELECT event_seq FROM runs WHERE run_id=?", id).Scan(&head); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return page, missingRun(ctx, conn, id)
		}
		return page, err
	}
	if through == -1 {
		page.Through = head
	}
	if page.Through > head || after > page.Through {
		return page, errors.New("history cursor outside run journal")
	}
	// Select the final snapshot in each cut within the pinned sequence range.
	// A cursor issued by an older reader may point into a cut it already showed.
	rows, err := conn.QueryContext(ctx, `
SELECT snap.seq, snap.cut
FROM events AS snap
WHERE snap.run_id=?1 AND snap.seq>?2 AND snap.seq<=?3 AND snap.state_after IS NOT NULL
  AND snap.cut IS NOT (
    SELECT cut FROM events WHERE run_id=?1 AND seq<=?2 AND state_after IS NOT NULL ORDER BY seq DESC LIMIT 1
  )
  AND snap.cut IS NOT (
    SELECT cut FROM events WHERE run_id=?1 AND seq>snap.seq AND seq<=?3 AND state_after IS NOT NULL ORDER BY seq LIMIT 1
  )
ORDER BY snap.seq LIMIT ?4`, id, after, page.Through, limit+1)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(page.Cuts) == limit {
			page.More = true
			break
		}
		var seq, cut int64
		if err := rows.Scan(&seq, &cut); err != nil {
			return page, err
		}
		page.Cuts = append(page.Cuts, cut)
		page.After = seq
	}
	return page, rows.Err()
}

// CheckRunFrame rejects an older snapshot if the journal already records later
// work on this Run by the selected cut. Other Runs can share the authority.
func (s *Store) CheckRunFrame(ctx context.Context, id string, seq, cut int64) error {
	var missing bool
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE((
SELECT cut FROM events WHERE run_id=? AND seq>? ORDER BY seq LIMIT 1) <= ?, 0)`, id, seq, cut).Scan(&missing)
	if err != nil {
		return err
	}
	if missing {
		return ErrNotFound
	}
	return nil
}

// RunHistoryEvent links a journal fact to its own committed frame. Older
// journals can contain facts for which that exact frame is unavailable.
type RunHistoryEvent struct {
	Seq       int64           `json:"seq"`
	Cut       int64           `json:"cut"`
	Type      string          `json:"type"`
	Data      json.RawMessage `json:"data"`
	Available bool            `json:"available"`
	Shared    bool            `json:"shared"`
}

// RunHistoryEvents reads a descending page bounded by the selected snapshot's
// event sequence. The next page starts immediately before the last row.
func (s *Store) RunHistoryEvents(ctx context.Context, id string, through int64, limit int) ([]RunHistoryEvent, bool, error) {
	if !validIdentity(id) || through < 0 {
		return nil, false, errors.New("invalid Run history cursor")
	}
	limit, err := readLimit(limit)
	if err != nil {
		return nil, false, err
	}
	conn, err := s.begin(ctx, false)
	if err != nil {
		return nil, false, err
	}
	defer rollbackClose(conn)
	rows, err := conn.QueryContext(ctx, `
SELECT e.seq, e.cut, e.type, e.schema_version, e.data, e.digest,
 EXISTS(SELECT 1 FROM events s WHERE s.cut=e.cut AND s.run_id=e.run_id AND s.state_after IS NOT NULL),
 EXISTS(SELECT 1 FROM events n WHERE n.run_id=e.run_id AND n.seq IN (e.seq-1,e.seq+1) AND n.cut=e.cut)
FROM events e WHERE e.run_id=? AND e.seq<=? ORDER BY e.seq DESC LIMIT ?`, id, through, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	events := []RunHistoryEvent{}
	var size int
	for rows.Next() {
		if len(events) == limit {
			return events, true, nil
		}
		var event RunHistoryEvent
		var digest string
		var version int
		if err := rows.Scan(&event.Seq, &event.Cut, &event.Type, &version, scanJSON{&event.Data}, &digest, &event.Available, &event.Shared); err != nil {
			return nil, false, err
		}
		if version != EventVersion || !s.eventTypes[event.Type] {
			return nil, false, ErrIncompatible
		}
		if digestBytes(event.Data) != digest {
			return nil, false, ErrIntegrity
		}
		size += len(event.Data)
		if size > 64<<20 && len(events) > 0 {
			return events, true, nil
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if len(events) == 0 {
		if err := checkRunRetired(ctx, conn, id); err != nil {
			return nil, false, err
		}
	}
	return events, false, nil
}

// RevisionPage enumerates metadata without the full-snapshot telemetry ceiling.
// Callers load changed snapshots through Read, retaining its integrity checks.
func (s *Store) RevisionPage(ctx context.Context, after string, limit int) ([]Snapshot, string, error) {
	if after != "" && !validIdentity(after) {
		return nil, "", errors.New("invalid revision cursor")
	}
	limit, err := readLimit(limit)
	if err != nil {
		return nil, "", err
	}
	conn, err := s.begin(ctx, false)
	if err != nil {
		return nil, "", err
	}
	defer rollbackClose(conn)
	rows, err := conn.QueryContext(ctx, "SELECT run_id,version,event_seq FROM runs WHERE run_id>? ORDER BY run_id LIMIT ?", after, limit+1)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	page := []Snapshot{}
	next := ""
	for rows.Next() {
		var row Snapshot
		if err := rows.Scan(&row.RunID, &row.Version, &row.EventSeq); err != nil {
			return nil, "", err
		}
		if len(page) == limit {
			next = page[len(page)-1].RunID
			break
		}
		page = append(page, row)
	}
	if err := rows.Close(); err != nil {
		return nil, "", err
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	if s.info.StorageVersion >= 2 {
		if err := readRunNameVersions(ctx, conn, page); err != nil {
			return nil, "", err
		}
	}
	return page, next, nil
}

// ReadEventsOfType pages the events of one type between two sequence numbers.
// The upper bound is not optional: a reader that asked for a historical cut and
// got events committed after it produced a report whose intervals contradicted
// the cut it printed. Pass the snapshot's EventSeq; there is no "everything"
// value, because every caller here reads as of something.
func (s *Store) ReadEventsOfType(ctx context.Context, runID, eventType string, after, through int64, limit int) ([]Event, bool, error) {
	limit, err := readLimit(limit)
	if err != nil {
		return nil, false, err
	}
	conn, err := s.begin(ctx, false)
	if err != nil {
		return nil, false, err
	}
	defer rollbackClose(conn)
	rows, err := conn.QueryContext(ctx, "SELECT seq,run_version,cut,type,schema_version,actor,command_id,data,digest FROM events WHERE run_id=? AND type=? AND seq>? AND seq<=? ORDER BY seq LIMIT ?", runID, eventType, after, through, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	events := []Event{}
	for rows.Next() {
		var e Event
		e.RunID = runID
		if err := rows.Scan(&e.Seq, &e.RunVersion, &e.Cut, &e.Type, &e.Version, &e.Actor, &e.CommandID, scanJSON{&e.Data}, &e.Digest); err != nil {
			return nil, false, err
		}
		if digestBytes(e.Data) != e.Digest {
			return nil, false, ErrIntegrity
		}
		if len(events) == limit {
			return events, true, rows.Err()
		}
		events = append(events, e)
	}
	return events, false, rows.Err()
}

func (s *Store) ReadAll(ctx context.Context, limit int) ([]Snapshot, int64, error) {
	return s.ReadAllAt(ctx, -1, limit)
}

// ReadAllAt fails instead of silently truncating a population used in telemetry.
// F1 keeps complete history; the cut is also valid for a later ReadSamples call.
func (s *Store) ReadAllAt(ctx context.Context, cut int64, limit int) ([]Snapshot, int64, error) {
	limit, err := readLimit(limit)
	if err != nil {
		return nil, 0, err
	}
	conn, err := s.begin(ctx, false)
	if err != nil {
		return nil, 0, err
	}
	defer rollbackClose(conn)
	current, err := currentCut(ctx, conn)
	if err != nil {
		return nil, 0, err
	}
	cut, err = readCut(ctx, conn, cut)
	if err != nil {
		return nil, 0, err
	}
	// At the current cut every Run's latest state is already the runs row; only
	// a historical cut has to find the last state each Run had recorded by then.
	query, arguments := `SELECT run_id,version,event_seq,snapshot,snapshot_digest,`+s.packedColumn("snapshot_packed")+` FROM runs ORDER BY run_id LIMIT ?`, []any{limit + 1}
	if cut != current {
		query, arguments = `SELECT e.run_id,e.run_version,e.seq,e.state_after,e.state_digest,`+s.packedColumn("e.state_packed")+`
FROM events e WHERE e.state_after IS NOT NULL AND e.cut<=? AND NOT EXISTS
(SELECT 1 FROM events n WHERE n.run_id=e.run_id AND n.state_after IS NOT NULL AND n.seq>e.seq AND n.cut<=?)
ORDER BY e.run_id LIMIT ?`, []any{cut, cut, limit + 1}
	}
	rows, err := conn.QueryContext(ctx, query, arguments...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	result := []Snapshot{}
	bytes := 0
	for rows.Next() {
		var st Snapshot
		var digest string
		var packed bool
		if err := rows.Scan(&st.RunID, &st.Version, &st.EventSeq, scanJSON{&st.Data}, &digest, &packed); err != nil {
			return nil, 0, err
		}
		if st.Data, err = restore(ctx, conn, st.Data, packed, digest); err != nil {
			return nil, 0, err
		}
		if digestBytes(st.Data) != digest {
			return nil, 0, ErrIntegrity
		}
		bytes += len(st.Data)
		if len(result) == limit || int64(bytes) > MaxScanBytes {
			reason := "bytes"
			if len(result) == limit {
				reason = "count"
			}
			return nil, 0, &ScanLimitError{Reason: reason, Records: int64(len(result) + 1), RestoredBytes: int64(bytes), RecordLimit: int64(limit), ByteLimit: MaxScanBytes}
		}
		result = append(result, st)
	}
	return result, cut, rows.Err()
}

// LookupReceipt supports recovery when COMMIT succeeded but its response was
// lost. The caller still performs current read authorization for the target.
func (s *Store) LookupReceipt(ctx context.Context, actor, id string) (Receipt, error) {
	var receipt Receipt
	if !validIdentity(actor) || !validIdentity(id) {
		return receipt, errors.New("invalid receipt scope")
	}
	var data []byte
	var digest string
	err := s.db.QueryRowContext(ctx, "SELECT receipt,receipt_digest FROM commands WHERE actor=? AND command_id=?", actor, id).Scan(&data, &digest)
	if errors.Is(err, sql.ErrNoRows) {
		return receipt, ErrNotFound
	}
	if err != nil {
		return receipt, err
	}
	if digestBytes(data) != digest || json.Unmarshal(data, &receipt) != nil {
		return receipt, ErrIntegrity
	}
	return receipt, nil
}

// ReadReceiptsAt provides the complete bounded command population, including
// persisted rejections. Transport duplicates have no additional receipt row.
// Runtime checks current owner access before exposing any receipt contents.
func (s *Store) ReadReceiptsAt(ctx context.Context, cut int64, limit int) ([]Receipt, int64, error) {
	if limit == 0 {
		limit = 1000
	}
	if limit < 1 || limit > MaxReceiptRecords {
		return nil, 0, fmt.Errorf("receipt scan limit must be within 1..%d", MaxReceiptRecords)
	}
	conn, err := s.begin(ctx, false)
	if err != nil {
		return nil, 0, err
	}
	defer rollbackClose(conn)
	cut, err = readCut(ctx, conn, cut)
	if err != nil {
		return nil, 0, err
	}
	rows, err := conn.QueryContext(ctx, "SELECT receipt,receipt_digest FROM commands WHERE cut<=? ORDER BY cut LIMIT ?", cut, limit+1)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	receipts := []Receipt{}
	bytes := 0
	for rows.Next() {
		var data []byte
		var digest string
		var receipt Receipt
		if err := rows.Scan(&data, &digest); err != nil {
			return nil, 0, err
		}
		if digestBytes(data) != digest || json.Unmarshal(data, &receipt) != nil {
			return nil, 0, ErrIntegrity
		}
		bytes += len(data)
		if len(receipts) == limit || bytes > 64<<20 {
			return nil, 0, errors.New("receipt population exceeds requested complete scan limit or 64 MiB (maximum 100000 records)")
		}
		receipts = append(receipts, receipt)
	}
	return receipts, cut, rows.Err()
}

// Slot exposes ownership as a read, not as permission to dispatch. Acquisition
// and release always take place atomically inside Apply. It reports the single
// held slot when exactly one is held, so a one-slot installation reads exactly
// as before; Slots reports the whole set.
func (s *Store) Slot(ctx context.Context) (id, runID string, err error) {
	held, err := s.Slots(ctx)
	if err != nil || len(held) != 1 {
		return "", "", err
	}
	for slot, run := range held {
		return slot, run, nil
	}
	return "", "", nil
}

// Slots reports every held admission slot with its owning run.
func (s *Store) Slots(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, s.slotsQuery())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	held := map[string]string{}
	for rows.Next() {
		var slot, run string
		if err := rows.Scan(&slot, &run); err != nil {
			return nil, err
		}
		held[slot] = run
	}
	return held, rows.Err()
}

func (s *Store) slotsQuery() string {
	if s.info.StorageVersion < 3 {
		return "SELECT slot_id,slot_run FROM authority WHERE singleton=1 AND (slot_id<>'' OR slot_run<>'')"
	}
	return "SELECT slot_id,run_id FROM slots"
}

// SlotResources reports, for each exclusive resource held now, the admitted
// attempts holding it. Empty on storage written before resources existed.
func (s *Store) SlotResources(ctx context.Context) (map[string][]string, error) {
	held := map[string][]string{}
	if s.info.StorageVersion < 7 {
		return held, nil
	}
	rows, err := s.db.QueryContext(ctx, "SELECT resource,slot_id FROM slot_resources ORDER BY resource,slot_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var resource, slot string
		if err := rows.Scan(&resource, &slot); err != nil {
			return nil, err
		}
		held[resource] = append(held[resource], slot)
	}
	return held, rows.Err()
}

// SlotWaiters reports the admission queue: which runs are waiting and since
// which cut. The order this map implies is the declared policy's order.
func (s *Store) SlotWaiters(ctx context.Context) (map[string]int64, error) {
	if s.info.StorageVersion < 4 {
		return map[string]int64{}, nil
	}
	rows, err := s.db.QueryContext(ctx, "SELECT run_id,since_seq FROM slot_waiters ORDER BY since_seq,run_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	waiting := map[string]int64{}
	for rows.Next() {
		var runID string
		var since int64
		if err := rows.Scan(&runID, &since); err != nil {
			return nil, err
		}
		waiting[runID] = since
	}
	return waiting, rows.Err()
}

// SlotCapacity reports how many attempts this authority admits at once.
func (s *Store) SlotCapacity(ctx context.Context) (int64, error) {
	var capacity int64
	err := s.db.QueryRowContext(ctx, s.slotCapacityQuery()).Scan(&capacity)
	return capacity, err
}

func (s *Store) slotCapacityQuery() string {
	if s.info.StorageVersion < 3 {
		return "SELECT 1"
	}
	return "SELECT slot_capacity FROM authority WHERE singleton=1"
}

// packedColumn names the column that records whether a stored document was
// packed, or the constant 0 for a database written before packing existed. A
// read-only open does not migrate, so both shapes have to stay readable.
func (s *Store) packedColumn(column string) string {
	if s.info.StorageVersion < 6 {
		return "0"
	}
	return column
}

func readLimit(limit int) (int, error) {
	if limit == 0 {
		limit = 100
	}
	if limit < 1 || limit > MaxReadRecords {
		return 0, fmt.Errorf("read limit must be between 1 and %d", MaxReadRecords)
	}
	return limit, nil
}

func currentCut(ctx context.Context, conn *sql.Conn) (int64, error) {
	var current int64
	err := conn.QueryRowContext(ctx, "SELECT cut FROM authority WHERE singleton=1").Scan(&current)
	return current, err
}

func readCut(ctx context.Context, conn *sql.Conn, requested int64) (int64, error) {
	current, err := currentCut(ctx, conn)
	if err != nil {
		return 0, err
	}
	if requested < -1 || requested > current {
		return 0, errors.New("cut lies outside stored history")
	}
	if requested == -1 {
		requested = current
	}
	return requested, nil
}

func snapshotAt(ctx context.Context, conn *sql.Conn, runID string, cut int64, packedColumn string) (Snapshot, error) {
	row := conn.QueryRowContext(ctx, "SELECT run_version,seq,state_after,state_digest,"+packedColumn+" FROM events WHERE run_id=? AND cut<=? AND state_after IS NOT NULL ORDER BY seq DESC LIMIT 1", runID, cut)
	return scanJournalSnapshot(ctx, conn, runID, row)
}

// SnapshotAtVersion returns only the state pinned by a linked Run.
func (s *Store) SnapshotAtVersion(ctx context.Context, runID string, version int64) (Snapshot, error) {
	conn, err := s.begin(ctx, false)
	if err != nil {
		return Snapshot{}, err
	}
	defer rollbackClose(conn)
	row := conn.QueryRowContext(ctx, "SELECT run_version,seq,state_after,state_digest,"+s.packedColumn("state_packed")+" FROM events WHERE run_id=? AND run_version=? AND state_after IS NOT NULL ORDER BY seq DESC LIMIT 1", runID, version)
	return scanJournalSnapshot(ctx, conn, runID, row)
}

func scanJournalSnapshot(ctx context.Context, conn *sql.Conn, runID string, row *sql.Row) (Snapshot, error) {
	state := Snapshot{RunID: runID}
	var digest string
	var packed bool
	err := row.Scan(&state.Version, &state.EventSeq, scanJSON{&state.Data}, &digest, &packed)
	if errors.Is(err, sql.ErrNoRows) {
		return state, missingRun(ctx, conn, runID)
	}
	if err != nil {
		return state, err
	}
	if state.Data, err = restore(ctx, conn, state.Data, packed, digest); err != nil {
		return state, err
	}
	if digestBytes(state.Data) != digest {
		return state, ErrIntegrity
	}
	return state, nil
}

// Verify checks the materialized projection against the journal without replaying
// a process or consulting mutable workflow files. Unknown events fail closed.
func (s *Store) Verify(ctx context.Context) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = s.verifyFrom(ctx, conn, 0)
	return err
}

// verifyFrom checks everything recorded after a cut. Zero means the whole
// database, which is what `doctor` asks for and what a store that has never
// recorded a verified cut still does on open. Above zero it checks only what
// was written since, seeding each affected Run from the last event it already
// verified, so opening an authority costs its new records rather than its
// history.
func (s *Store) verifyFrom(ctx context.Context, conn *sql.Conn, from int64) (int64, error) {
	if _, err := conn.ExecContext(ctx, "BEGIN"); err != nil {
		return 0, err
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	if err := storageHeader(ctx, conn); err != nil {
		return 0, err
	}
	cut, err := currentCut(ctx, conn)
	if err != nil {
		return 0, err
	}
	if from < 0 || from > cut {
		return 0, ErrIntegrity
	}
	if err := s.verifyRecords(ctx, conn, from, cut); err != nil {
		return 0, err
	}
	return cut, nil
}

func (s *Store) verifyRecords(ctx context.Context, conn *sql.Conn, from, cut int64) error {
	if s.info.StorageVersion >= 10 {
		if _, _, err := readStorageBudget(ctx, conn, s.softLimitBytes); err != nil {
			return err
		}
	}
	if from == 0 {
		// A page-level check reads the whole file, so it belongs to the first
		// verification of a database and to doctor, not to every open.
		if err := verifyRunGeneration(ctx, conn, cut); err != nil {
			return err
		}
		var check string
		if err := conn.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&check); err != nil {
			return err
		}
		if check != "ok" {
			return ErrIntegrity
		}
	}
	fkRows, err := conn.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	failed := fkRows.Next()
	err = fkRows.Err()
	_ = fkRows.Close()
	if err != nil {
		return err
	}
	if failed {
		return ErrIntegrity
	}
	// Keep snapshot identity and journal position without retaining payloads.
	type verifiedRun struct {
		sequence, cut        int64
		snapshotSeq, version int64
		digest               string
	}
	last := make(map[string]verifiedRun)
	// Seed an affected Run with the last event and snapshot already verified.
	seed := func(runID string) (verifiedRun, error) {
		var run verifiedRun
		err := conn.QueryRowContext(ctx, "SELECT seq,cut FROM events WHERE run_id=? AND cut<=? ORDER BY seq DESC LIMIT 1", runID, from).Scan(&run.sequence, &run.cut)
		if errors.Is(err, sql.ErrNoRows) {
			return run, nil
		}
		if err != nil {
			return run, err
		}
		var state json.RawMessage
		var digest sql.NullString
		var packed bool
		err = conn.QueryRowContext(ctx, "SELECT seq,run_version,state_after,state_digest,"+s.packedColumn("state_packed")+" FROM events WHERE run_id=? AND cut<=? AND state_after IS NOT NULL ORDER BY seq DESC LIMIT 1", runID, from).Scan(&run.snapshotSeq, &run.version, scanJSON{&state}, &digest, &packed)
		if errors.Is(err, sql.ErrNoRows) {
			return run, nil
		}
		if err != nil {
			return run, err
		}
		if state, err = restore(ctx, conn, state, packed, digest.String); err != nil {
			return run, err
		}
		if !digest.Valid || digestBytes(state) != digest.String {
			return run, ErrIntegrity
		}
		run.digest = digest.String
		return run, nil
	}

	query := "SELECT run_id,seq,run_version,cut,type,schema_version,data,digest,state_after,state_digest," + s.packedColumn("state_packed") + " FROM events ORDER BY run_id,seq"
	arguments := []any{}
	if from > 0 {
		query = "SELECT run_id,seq,run_version,cut,type,schema_version,data,digest,state_after,state_digest," + s.packedColumn("state_packed") + " FROM events WHERE cut>? ORDER BY run_id,seq"
		arguments = append(arguments, from)
	}
	rows, err := conn.QueryContext(ctx, query, arguments...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var e Event
		var stateDigest sql.NullString
		var statePacked bool
		if err := rows.Scan(&e.RunID, &e.Seq, &e.RunVersion, &e.Cut, &e.Type, &e.Version, scanJSON{&e.Data}, &e.Digest, scanJSON{&e.StateAfter}, &stateDigest, &statePacked); err != nil {
			_ = rows.Close()
			return err
		}
		if e.StateAfter, err = restore(ctx, conn, e.StateAfter, statePacked, stateDigest.String); err != nil {
			_ = rows.Close()
			return err
		}
		if !s.eventTypes[e.Type] || e.Version != EventVersion {
			_ = rows.Close()
			return fmt.Errorf("%w: %s/%d", ErrIncompatible, e.Type, e.Version)
		}
		previous, seen := last[e.RunID]
		if from > 0 && !seen {
			previous, err = seed(e.RunID)
			if err != nil {
				_ = rows.Close()
				return err
			}
		}
		if e.Seq != previous.sequence+1 || e.Cut < previous.cut || !json.Valid(e.Data) || digestBytes(e.Data) != e.Digest {
			_ = rows.Close()
			return ErrIntegrity
		}
		if e.Cut > previous.cut && previous.sequence != previous.snapshotSeq {
			_ = rows.Close()
			return ErrIntegrity
		}
		if e.StateAfter != nil {
			if !stateDigest.Valid || !json.Valid(e.StateAfter) || digestBytes(e.StateAfter) != stateDigest.String {
				_ = rows.Close()
				return ErrIntegrity
			}
			if e.RunVersion < previous.version || e.RunVersion > previous.version+1 || (previous.version == 0 && e.RunVersion != 1) {
				_ = rows.Close()
				return ErrIntegrity
			}
			previous.version, previous.snapshotSeq, previous.digest = e.RunVersion, e.Seq, stateDigest.String
		}
		previous.sequence, previous.cut = e.Seq, e.Cut
		last[e.RunID] = previous
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	for _, run := range last {
		if run.snapshotSeq != run.sequence {
			return ErrIntegrity
		}
	}
	query, arguments = "SELECT run_id,version,event_seq,snapshot,snapshot_digest,"+s.packedColumn("snapshot_packed")+" FROM runs", nil
	if from > 0 {
		// Only the Runs this cut touched: reading every snapshot again is the
		// cost an incremental verification exists to avoid.
		touched := make([]any, 0, len(last))
		for runID := range last {
			touched = append(touched, runID)
		}
		if len(touched) == 0 {
			return s.verifyCommands(ctx, conn, from, cut)
		}
		query, arguments = "SELECT run_id,version,event_seq,snapshot,snapshot_digest,"+s.packedColumn("snapshot_packed")+" FROM runs WHERE run_id IN ("+placeholders(len(touched))+")", touched
	}
	rows, err = conn.QueryContext(ctx, query, arguments...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var st Snapshot
		var digest string
		var packed bool
		if err := rows.Scan(&st.RunID, &st.Version, &st.EventSeq, scanJSON{&st.Data}, &digest, &packed); err != nil {
			_ = rows.Close()
			return err
		}
		if st.Data, err = restore(ctx, conn, st.Data, packed, digest); err != nil {
			_ = rows.Close()
			return err
		}
		e, ok := last[st.RunID]
		if !ok || st.Version != e.version || st.EventSeq != e.snapshotSeq || digest != e.digest || digestBytes(st.Data) != digest {
			_ = rows.Close()
			return ErrIntegrity
		}
		delete(last, st.RunID)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	if len(last) != 0 {
		return ErrIntegrity
	}
	return s.verifyCommands(ctx, conn, from, cut)
}

// verifyCommands checks the receipts and authority records of one cut range.
func (s *Store) verifyCommands(ctx context.Context, conn *sql.Conn, from, cut int64) error {
	query, arguments := "SELECT actor,command_id,run_id,digest,cut,receipt,receipt_digest FROM commands", []any(nil)
	if from > 0 {
		query, arguments = "SELECT actor,command_id,run_id,digest,cut,receipt,receipt_digest FROM commands WHERE cut>?", []any{from}
	}
	rows, err := conn.QueryContext(ctx, query, arguments...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var actor, id, runID, digest, bodyDigest string
		var cut int64
		var data []byte
		var receipt Receipt
		if err := rows.Scan(&actor, &id, &runID, &digest, &cut, &data, &bodyDigest); err != nil {
			_ = rows.Close()
			return err
		}
		if digestBytes(data) != bodyDigest || json.Unmarshal(data, &receipt) != nil || receipt.ID != id || receipt.Actor != actor || receipt.RunID != runID || receipt.Cut != cut || receipt.Digest != digest {
			_ = rows.Close()
			return ErrIntegrity
		}
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	if s.info.StorageVersion >= 2 {
		query, arguments = "SELECT state_key,version,cut,data,digest FROM authority_states", nil
		if from > 0 {
			query, arguments = "SELECT state_key,version,cut,data,digest FROM authority_states WHERE cut>?", []any{from}
		}
		rows, err = conn.QueryContext(ctx, query, arguments...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var key, digest string
			var version, cut int64
			var data []byte
			if err := rows.Scan(&key, &version, &cut, &data, &digest); err != nil {
				_ = rows.Close()
				return err
			}
			if !validIdentity(key) || version < 1 || cut < 1 || !json.Valid(data) || digestBytes(data) != digest {
				_ = rows.Close()
				return ErrIntegrity
			}
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return err
		}
		query, arguments = "SELECT actor,command_id,state_key,digest,cut,receipt,receipt_digest FROM authority_commands", nil
		if from > 0 {
			query, arguments = "SELECT actor,command_id,state_key,digest,cut,receipt,receipt_digest FROM authority_commands WHERE cut>?", []any{from}
		}
		rows, err = conn.QueryContext(ctx, query, arguments...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var actor, id, key, digest, bodyDigest string
			var cut int64
			var data []byte
			var receipt AuthorityReceipt
			if err := rows.Scan(&actor, &id, &key, &digest, &cut, &data, &bodyDigest); err != nil {
				_ = rows.Close()
				return err
			}
			if digestBytes(data) != bodyDigest || json.Unmarshal(data, &receipt) != nil || receipt.ID != id || receipt.Actor != actor || receipt.Key != key || receipt.Cut != cut || receipt.Digest != digest {
				_ = rows.Close()
				return ErrIntegrity
			}
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return err
		}
	}
	query, arguments = "SELECT data,digest FROM samples", nil
	if from > 0 {
		query, arguments = "SELECT data,digest FROM samples WHERE cut>?", []any{from}
	}
	rows, err = conn.QueryContext(ctx, query, arguments...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var data []byte
		var digest string
		if err := rows.Scan(&data, &digest); err != nil {
			_ = rows.Close()
			return err
		}
		if !json.Valid(data) || digestBytes(data) != digest {
			_ = rows.Close()
			return ErrIntegrity
		}
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	var maxCut int64
	maxCutSQL := "SELECT COALESCE(MAX(cut),0) FROM (SELECT cut FROM commands UNION ALL SELECT cut FROM samples)"
	if s.info.StorageVersion >= 2 {
		maxCutSQL = "SELECT COALESCE(MAX(cut),0) FROM (SELECT cut FROM commands UNION ALL SELECT cut FROM samples UNION ALL SELECT cut FROM authority_commands)"
	}
	if err := conn.QueryRowContext(ctx, maxCutSQL).Scan(&maxCut); err != nil {
		return err
	}
	if cut != maxCut {
		return ErrIntegrity
	}
	// Every held slot belongs to a run that exists, and the set never exceeds
	// the recorded capacity: an over-limit admission would otherwise be a
	// storage fact nobody noticed.
	var capacity int64
	if err := conn.QueryRowContext(ctx, s.slotCapacityQuery()).Scan(&capacity); err != nil {
		return err
	}
	slotRows, err := conn.QueryContext(ctx, s.slotsQuery())
	if err != nil {
		return err
	}
	held := int64(0)
	owners := []string{}
	for slotRows.Next() {
		var slot, owner string
		if err := slotRows.Scan(&slot, &owner); err != nil {
			_ = slotRows.Close()
			return err
		}
		if !validIdentity(slot) || !validIdentity(owner) {
			_ = slotRows.Close()
			return ErrIntegrity
		}
		held++
		owners = append(owners, owner)
	}
	err = slotRows.Err()
	_ = slotRows.Close()
	if err != nil {
		return err
	}
	if capacity < 1 || held > capacity {
		return ErrIntegrity
	}
	// The admission queue is bounded too: an unbounded queue would be a second
	// unbounded resource hiding behind a bounded one.
	if s.info.StorageVersion >= 4 {
		var waiting int64
		if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM slot_waiters").Scan(&waiting); err != nil {
			return err
		}
		if waiting > MaxSlotWaiters {
			return ErrIntegrity
		}
	}
	for _, owner := range owners {
		if _, err := loadSnapshotWithPacking(ctx, conn, owner, s.packedColumn("snapshot_packed")); err != nil {
			return ErrIntegrity
		}
	}
	return nil
}
