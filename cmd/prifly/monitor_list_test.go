package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	prifly "github.com/stenhigh/prifly/internal/runtime"
)

func TestMonitorFamilyKeepsEverySiblingAndOnlyRecordedParents(t *testing.T) {
	t.Parallel()
	m := newMonitorCatalog("", nil)
	add := func(source, id, parent string) {
		if m.runs[source] == nil {
			m.runs[source] = map[string]monitorRun{}
		}
		m.runs[source][id] = monitorRun{Source: source, RunSummary: prifly.RunSummary{ID: id, ForkSourceRunID: parent, Subject: "Та же задача", Status: "ready"}}
	}
	add("one", "root", "")
	add("one", "independent", "")
	add("two", "root", "")
	add("two", "foreign", "root")
	for i := 0; i < 72; i++ {
		add("one", fmt.Sprintf("child-%02d", i), "root")
	}
	add("one", "needle", "child-71")
	add("one", "orphan", "foreign")
	add("one", "loop-a", "loop-b")
	add("one", "loop-b", "loop-a")
	read := func(query string, code int) []monitorFamilyRow {
		t.Helper()
		w := httptest.NewRecorder()
		m.listHTTP(w, httptest.NewRequest("GET", "/api/runs?view=timeline&"+query, nil))
		if w.Code != code {
			t.Fatalf("%s returned %d: %s", query, w.Code, w.Body)
		}
		if code != http.StatusOK {
			return nil
		}
		var data struct{ Runs []monitorFamilyRow }
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return data.Runs
	}
	rows := read("source=one&family=root&q=needle", 200)
	if len(rows) != 74 {
		t.Fatalf("incomplete family: %d", len(rows))
	}
	for _, row := range rows {
		if row.Matched != (row.ID == "needle") || row.ID == "needle" && row.Parent != "child-71" {
			t.Fatalf("wrong search context or parent: %+v", row)
		}
	}
	short := read("source=one&family=root&q=%23child-71", 200)
	for _, row := range short {
		if row.Matched != (row.ID == "child-71") {
			t.Fatalf("displayed ID did not find the same Run: %+v", row)
		}
	}
	if orphan := read("source=one&family=orphan", 200); len(orphan) != 1 || orphan[0].Parent != "foreign" || !orphan[0].MissingParent {
		t.Fatal(orphan)
	}
	if cycle := read("source=one&family=loop-a", 200); len(cycle) != 2 || !cycle[0].MissingParent || cycle[1].Parent != "loop-a" {
		t.Fatal(cycle)
	}
	read("source=one&family=foreign", 404)
	read("source=one&family=child-00", 404)
	read("family=root", 400)
}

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

func TestMonitorCollapsedIntermediateQuestion(t *testing.T) {
	t.Parallel()
	m := newMonitorCatalog("", nil)
	target := prifly.MonitorDecisionTarget{Decision: "continue", Attempt: "attempt:middle", Digest: "sha256:sealed", Record: "3"}
	question := &prifly.MonitorBranchFacts{Rounds: 3, Limit: 3, Reason: prifly.MonitorBranchReason{Question: &target}}
	success := "succeeded"
	m.runs["one"] = map[string]monitorRun{
		"root":   {Source: "one", Project: "one", RunSummary: prifly.RunSummary{ID: "root"}},
		"middle": {Source: "one", Project: "one", RunSummary: prifly.RunSummary{ID: "middle", ForkSourceRunID: "root", Status: "running", Branch: question}},
		"left":   {Source: "one", Project: "one", RunSummary: prifly.RunSummary{ID: "left", ForkSourceRunID: "middle", Status: "completed", Outcome: &success}},
		"right":  {Source: "one", Project: "one", RunSummary: prifly.RunSummary{ID: "right", ForkSourceRunID: "middle", Status: "completed", Outcome: &success}},
	}
	m.runs["two"] = map[string]monitorRun{
		"middle": {Source: "two", Project: "two", RunSummary: prifly.RunSummary{ID: "middle", ForkSourceRunID: "root", Status: "running", Branch: question}},
	}
	type row struct {
		ID        string                     `json:"run_id"`
		Facts     *prifly.MonitorBranchFacts `json:"branch_facts"`
		Outcomes  []monitorBranchOutcome     `json:"branch_outcomes"`
		Questions []struct {
			ID    string                     `json:"run_id"`
			Facts *prifly.MonitorBranchFacts `json:"branch_facts"`
		} `json:"branch_questions"`
	}
	read := func(query string, matches int) row {
		t.Helper()
		rec := httptest.NewRecorder()
		m.listHTTP(rec, httptest.NewRequest("GET", "/api/runs?view=related&project=one"+query, nil))
		var data struct {
			Runs     []row
			Filtered int
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil || rec.Code != http.StatusOK || len(data.Runs) != 1 || data.Filtered != matches {
			t.Fatalf("catalogue %s: %+v, %v, status %d", query, data, err, rec.Code)
		}
		return data.Runs[0]
	}
	for _, tc := range []struct {
		query   string
		matches int
	}{{"", 4}, {"&attention=decision", 1}} {
		root := read(tc.query, tc.matches)
		if root.ID != "root" || len(root.Questions) != 1 || len(root.Outcomes) != 2 {
			t.Fatalf("the collapsed common ancestor lost a question or a leaf: %+v", root)
		}
		q := root.Questions[0]
		if q.ID != "middle" || q.Facts == nil || q.Facts.Reason.Question == nil || *q.Facts.Reason.Question != target || q.Facts.Rounds != 3 || q.Facts.Limit != 3 {
			t.Fatalf("wrong question target: %+v", q)
		}
		if root.Outcomes[0].ID != "left" || root.Outcomes[1].ID != "right" || *root.Outcomes[0].Outcome != success || *root.Outcomes[1].Outcome != success {
			t.Fatalf("a question replaced a leaf's own outcome: %+v", root.Outcomes)
		}
	}
	middle := read("&attention=decision&source=one&parent=root", 1)
	if middle.ID != "middle" || len(middle.Questions) != 0 || middle.Facts == nil || middle.Facts.Reason.Question == nil || *middle.Facts.Reason.Question != target {
		t.Fatalf("the visible question must belong to its own row exactly once: %+v", middle)
	}
}
