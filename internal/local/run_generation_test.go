//go:build cgo

package local

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestRetirementCommitsGenerationWithReceipt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, dir := testStore(t)
	if _, err := s.db.Exec("DROP TABLE prestable_runs; PRAGMA application_id=1347569228"); err != nil {
		t.Fatal(err)
	}
	create := storeCommand("command:first", "run:old", 0)
	first := applyChange(t, s, create, storeChange(`{"value":1}`))
	applyChange(t, s, storeCommand("command:other", "run:protected", 0), storeChange(`{"value":2}`))
	cmd := AuthorityCommand{Actor: "owner", ID: "retire:confirmed", Key: "retention:review", Payload: json.RawMessage(`{}`)}
	remove := func(AuthoritySnapshot) (AuthorityChange, error) {
		return AuthorityChange{Data: json.RawMessage(`{}`), PruneRuns: map[string]int64{"run:old": 1}, RetirePrestable: true}, nil
	}
	if _, err := s.db.Exec("CREATE TRIGGER fail_retirement BEFORE INSERT ON authority_commands BEGIN SELECT RAISE(ABORT,'injected write failure'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyAuthority(ctx, cmd, remove); err == nil {
		t.Fatal("receipt failure committed")
	}
	generation, population, err := s.RunRetirementPopulation(ctx)
	if err != nil || generation != 0 || len(population) != 2 {
		t.Fatalf("partial transition: %v %v %v", generation, population, err)
	}
	if _, err = s.db.Exec("DROP TRIGGER fail_retirement"); err != nil {
		t.Fatal(err)
	}
	applied, err := s.ApplyAuthority(ctx, cmd, remove)
	if err != nil || applied.Receipt.Rejection != nil {
		t.Fatal(applied, err)
	}
	var header int
	if err := s.db.QueryRow("PRAGMA application_id").Scan(&header); err != nil || header == legacyApplicationID {
		t.Fatal("legacy writer fence", header, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	current, err := OpenStore(dir, storeTestOptions)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	replay, err := current.ApplyAuthority(ctx, cmd, nil)
	if err != nil || !replay.Duplicate || replay.Receipt.Cut != applied.Receipt.Cut {
		t.Fatal(replay, err)
	}
	receipt, err := current.LookupReceipt(ctx, create.Actor, create.ID)
	if err != nil || receipt.Digest != first.Receipt.Digest {
		t.Fatal(receipt, err)
	}
	if _, err := current.Apply(ctx, storeCommand("command:reuse", "run:old", 0), nil); !errors.Is(err, ErrRunRetired) {
		t.Fatal("retired identity reusable", err)
	}
	applyChange(t, current, storeCommand("command:new", "run:new", 0), storeChange(`{"value":1}`))
	generation, population, err = current.RunRetirementPopulation(ctx)
	if err != nil || generation != 1 || len(population) != 1 || population["run:protected"] == 0 {
		t.Fatal(generation, population, err)
	}
	if err := current.Verify(ctx); err != nil {
		t.Fatal(err)
	}
}
