//go:build cgo

package local

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestMonitorRevisionPages(t *testing.T) {
	t.Parallel()
	s, _ := testStore(t)
	ctx := context.Background()
	for _, cursor := range []string{"bad\n cursor", strings.Repeat("x", 257)} {
		if _, _, err := s.RevisionPage(ctx, cursor, 100); err == nil {
			t.Fatal("accepted invalid cursor")
		}
	}
	for i := 0; i < 205; i++ {
		applyChange(t, s, storeCommand(fmt.Sprintf("cmd:%03d", i), fmt.Sprintf("run:%03d", i), 0), storeChange(`{"n":1}`))
	}
	cursor := ""
	count := 0
	for {
		page, next, err := s.RevisionPage(ctx, cursor, 37)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range page {
			if row.RunID <= cursor || row.Version != 1 || row.EventSeq != 1 || len(row.Data) != 0 {
				t.Fatalf("invalid revision: %+v", row)
			}
			cursor = row.RunID
			count++
		}
		if next == "" {
			break
		}
		if next != cursor {
			t.Fatal("cursor does not follow last row")
		}
	}
	if count != 205 {
		t.Fatalf("read %d runs", count)
	}
}

func TestMonitorPageKeepsSnapshotIntegrity(t *testing.T) {
	t.Parallel()
	s, _ := testStore(t)
	applyChange(t, s, storeCommand("first", "run:one", 0), storeChange(`{"n":1}`))
	if _, err := s.db.Exec("UPDATE events SET state_after='{}'"); err != nil {
		t.Fatal(err)
	}
	page, _, err := s.RevisionPage(context.Background(), "", 10)
	if err != nil || len(page) != 1 {
		t.Fatal(page, err)
	}
	if _, err := s.ReadMonitor(context.Background(), page[0].RunID); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("corrupt monitor snapshot was served: %v", err)
	}
	if _, err := s.Read(context.Background(), page[0].RunID, 0, 1); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("corrupt snapshot was served: %v", err)
	}
}

func TestMonitorHistoryIndexesCommittedSnapshotsAcrossPublications(t *testing.T) {
	t.Parallel()
	s, _ := testStore(t)
	ctx := context.Background()
	cmd := storeChange(`{"value":1}`)
	cmd.Events = append(cmd.Events, cmd.Events[0])
	first := applyChange(t, s, storeCommand("first", "run-a", 0), cmd)
	publication := storeCommand("publish", "run-a", 0)
	publication.Mode, publication.ExpectedVersion = CommandPublication, nil
	pub := storeChange(`{"value":2}`)
	pub.Events[0].Type = "step.publication"
	second := applyChange(t, s, publication, pub)
	index, err := s.RunHistory(ctx, "run-a", 0, -1, 1)
	if err != nil || !index.More || len(index.Cuts) != 1 || index.Cuts[0] != first.Receipt.Cut || index.After != 2 {
		t.Fatalf("first history page: %+v %v", index, err)
	}
	applyChange(t, s, storeCommand("third", "run-a", 1), cmd)
	tail, err := s.RunHistory(ctx, "run-a", index.After, index.Through, 1)
	if err != nil || tail.More || len(tail.Cuts) != 1 || tail.Cuts[0] != second.Receipt.Cut || tail.After != 3 {
		t.Fatalf("fixed history lost publication or included later command: %+v %v", tail, err)
	}
}

func TestMonitorHistorySkipsDuplicateLegacyForkSnapshots(t *testing.T) {
	t.Parallel()
	s, _ := testStore(t)
	ctx := context.Background()
	applyChange(t, s, storeCommand("create", "run:source", 0), storeChange(`{"source":true}`))
	change := storeChange(`{"fork":true}`)
	change.Events = append(change.Events, change.Events[0])
	fork, err := s.CreateLinkedRun(ctx, LinkedRunCommand{ID: "fork", Actor: "owner", SourceRunID: "run:source", NewRunID: "run:fork", ExpectedVersion: 1, Payload: json.RawMessage(`{}`)}, func(Snapshot) (Change, error) {
		return change, nil
	})
	if err != nil || fork.Receipt.Rejection != nil {
		t.Fatalf("create fork: %+v %v", fork, err)
	}
	// A historical Fork attached the same recoverable state to both events.
	if _, err := s.db.Exec(`UPDATE events SET
state_after=(SELECT state_after FROM events WHERE run_id='run:fork' AND seq=2),
state_digest=(SELECT state_digest FROM events WHERE run_id='run:fork' AND seq=2),
state_packed=(SELECT state_packed FROM events WHERE run_id='run:fork' AND seq=2)
WHERE run_id='run:fork' AND seq=1`); err != nil {
		t.Fatal(err)
	}
	next := applyChange(t, s, storeCommand("update", "run:fork", 1), storeChange(`{"fork":false}`))
	first, err := s.RunHistory(ctx, "run:fork", 0, -1, 1)
	if err != nil || !first.More || first.After != 2 || len(first.Cuts) != 1 || first.Cuts[0] != fork.Receipt.Cut {
		t.Fatalf("first fork history page: %+v %v", first, err)
	}
	for _, after := range []int64{1, first.After} {
		tail, err := s.RunHistory(ctx, "run:fork", after, first.Through, 1)
		if err != nil || tail.More || len(tail.Cuts) != 1 || tail.Cuts[0] != next.Receipt.Cut {
			t.Fatalf("history duplicated a cut after sequence %d: %+v %v", after, tail, err)
		}
	}
}

func TestMonitorHistoryEventsLinkToTheirOwnSnapshot(t *testing.T) {
	t.Parallel()
	s, _ := testStore(t)
	ctx := context.Background()
	change := storeChange(`{"value":1}`)
	change.Events = append(change.Events, change.Events[0])
	first := applyChange(t, s, storeCommand("first", "run-a", 0), change)
	other := applyChange(t, s, storeCommand("other", "run-b", 0), change)
	if err := s.CheckRunFrame(ctx, "run-a", 2, other.Receipt.Cut); err != nil {
		t.Fatalf("unrelated change invalidated snapshot: %v", err)
	}
	head, more, err := s.RunHistoryEvents(ctx, "run-a", 2, 1)
	if err != nil || !more || len(head) != 1 || head[0].Seq != 2 || head[0].Cut != first.Receipt.Cut || !head[0].Shared || !head[0].Available {
		t.Fatalf("wrong head: %+v %v %v", head, more, err)
	}
	applyChange(t, s, storeCommand("next", "run-a", 1), change)
	tail, more, err := s.RunHistoryEvents(ctx, "run-a", head[0].Seq-1, 1)
	if err != nil || more || len(tail) != 1 || tail[0].Seq != 1 || tail[0].Cut != first.Receipt.Cut || !tail[0].Available || !tail[0].Shared {
		t.Fatalf("wrong continuation after concurrent write: %+v %v %v", tail, more, err)
	}
	// A legacy journal may retain events after losing their matching frame.
	// A later frame must never be offered as a substitute for that cut.
	if _, err := s.db.Exec("UPDATE events SET state_after=NULL WHERE run_id=? AND cut=?", "run-a", first.Receipt.Cut); err != nil {
		t.Fatal(err)
	}
	missing, _, err := s.RunHistoryEvents(ctx, "run-a", 2, 2)
	if err != nil || len(missing) != 2 || missing[0].Available || missing[1].Available {
		t.Fatalf("advertised unavailable cut: %+v %v", missing, err)
	}
	if err := s.CheckRunFrame(ctx, "run-a", 0, first.Receipt.Cut); err != ErrNotFound {
		t.Fatalf("expected missing frame, got %v", err)
	}
}
