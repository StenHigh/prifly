package main

import (
	"sort"

	prifly "github.com/stenhigh/prifly/internal/runtime"
)

// One compact record per Run, including collapsed and nonmatching siblings so
// a search within the family can find any path without fetching whole Runs.
type monitorFamilyRow struct {
	monitorBranchTip
	ParentStages  []string                    `json:"parent_stages,omitempty"`
	Parent        string                      `json:"fork_source_run_id,omitempty"`
	ForkReason    string                      `json:"fork_reason,omitempty"`
	RunName       string                      `json:"run_name,omitempty"`
	Subject       string                      `json:"subject,omitempty"`
	Created       string                      `json:"created,omitempty"`
	Matched       bool                        `json:"matched"`
	MissingParent bool                        `json:"missing_parent,omitempty"`
	Reason        *prifly.MonitorBranchReason `json:"reason,omitempty"`
}

func monitorFamily(all map[string]monitorRun, matched []monitorRun, source, id string) []monitorFamilyRow {
	root := source + "\x00" + id
	index := monitorLineageIndex(all, matched)
	if node := index[root]; node == nil || node.parent != "" {
		return nil
	}
	children := make(map[string][]string)
	for key, node := range index {
		if node.parent != "" {
			children[node.parent] = append(children[node.parent], key)
		}
	}
	keys := []string{root}
	var rows []monitorFamilyRow
	for i := 0; i < len(keys); i++ {
		key := keys[i]
		node, run := index[key], all[key]
		row := monitorFamilyRow{
			monitorBranchTip: monitorBranchTip{StagePosition: run.StagePosition, ID: run.ID, Status: run.Status, Outcome: run.Outcome, LastObserved: run.LastObserved},
			ParentStages:     run.ParentStages, Parent: run.ForkSourceRunID, ForkReason: run.ForkReason, Subject: run.Subject, RunName: run.RunName, Created: run.Created,
			Matched: node.matched, MissingParent: node.parent == "" && run.ForkSourceRunID != "",
		}
		if run.Branch != nil {
			row.Reason = &run.Branch.Reason
		}
		rows = append(rows, row)
		keys = append(keys, children[key]...)
	}
	// Stable bytes let successive reads of the same catalogue preserve the screen.
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	return rows
}
