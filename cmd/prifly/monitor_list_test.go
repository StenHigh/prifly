package main

import (
	"testing"

	prifly "github.com/stenhigh/prifly/internal/runtime"
)

func TestMonitorBranchPathsCountOnlyTheirOwnRounds(t *testing.T) {
	t.Parallel()
	partial, success := "partial", "succeeded"
	all := map[string]monitorRun{}
	add := func(source, id, parent, scope string, rounds int, outcome *string) monitorRun {
		r := monitorRun{Source: source, RunSummary: prifly.RunSummary{ID: id, Subject: "same task", ForkSourceRunID: parent, Status: "completed", Outcome: outcome, Branch: &prifly.MonitorBranchFacts{RoundScope: scope, Rounds: rounds}}}
		all[monitorRunKey(r)] = r
		return r
	}
	root := add("one", "root", "", "review", 3, &partial)
	middle := add("one", "middle", "root", "verify", 2, &partial)
	middle.LastObserved = "2026-11-30T23:00:00Z"
	all[monitorRunKey(middle)] = middle
	add("one", "left", "middle", "review", 3, &partial)
	add("one", "right", "root", "review", 1, &success)
	add("two", "left", "root", "review", 9, &success)
	rows, _, ok := relatedRuns(all, []monitorRun{root}, "", "", true)
	if !ok || len(rows) != 1 || rows[0].LatestDescendant.ID != "middle" {
		t.Fatalf("missing parent context %+v", rows)
	}
	got := map[string]monitorBranchOutcome{}
	for _, b := range rows[0].BranchOutcomes {
		got[b.ID] = b
	}
	if len(got) != 2 || got["left"].RunCount != 3 || got["left"].Rounds != 6 || *got["left"].Outcome != "partial" || got["right"].RunCount != 2 || got["right"].Rounds != 4 || *got["right"].Outcome != "succeeded" || *rows[0].Outcome != "partial" {
		t.Fatalf("mixed branch outcomes %+v", got)
	}
	incomplete := add("one", "incomplete", "root", "review", 0, &partial)
	rows, _, _ = relatedRuns(all, []monitorRun{incomplete}, "root", "one", false)
	if len(rows) != 1 || rows[0].BranchOutcomes[0].Rounds != 0 {
		t.Fatalf("an incomplete leaf inherited an exact total %+v", rows)
	}
	recovered := add("one", "recovered", incomplete.ID, "review", 2, &partial)
	rows, _, _ = relatedRuns(all, []monitorRun{recovered}, incomplete.ID, "one", false)
	if len(rows) != 1 || rows[0].BranchOutcomes[0].Rounds != 0 {
		t.Fatalf("an incomplete ancestor yielded an exact total %+v", rows)
	}
	unscoped := add("one", "unscoped", "root", "", 0, &success)
	rows, _, _ = relatedRuns(all, []monitorRun{unscoped}, "root", "one", false)
	if len(rows) != 1 || rows[0].BranchOutcomes[0].Rounds != 0 {
		t.Fatalf("the parent's count was used as the whole unverified path: %+v", rows)
	}
	tail := add("one", "tail", unscoped.ID, "review", 1, &success)
	rows, _, _ = relatedRuns(all, []monitorRun{tail}, unscoped.ID, "one", false)
	if len(rows) != 1 || rows[0].BranchOutcomes[0].Rounds != 0 {
		t.Fatalf("the path count ignored an unscoped ancestor: %+v", rows)
	}
	foreign := all["two\x00left"]
	rows, _, ok = relatedRuns(all, []monitorRun{foreign}, "", "", false)
	if !ok || len(rows) != 1 || !rows[0].MissingParent || rows[0].BranchOutcomes[0].RunCount != 1 {
		t.Fatalf("missing ancestor crossed sources %+v", rows)
	}
}
