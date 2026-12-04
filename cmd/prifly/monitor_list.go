package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	prifly "github.com/stenhigh/prifly/internal/runtime"
)

type monitorBranchOutcome struct {
	Review *monitorReviewDocuments `json:"review,omitempty"`
	monitorBranchTip
	RunCount   int    `json:"run_count"`
	Rounds     int    `json:"rounds,omitempty"`
	UsedRounds int    `json:"used_rounds,omitempty"`
	ForkReason string `json:"fork_reason,omitempty"`
	*prifly.MonitorBranchFacts
}

type monitorBranchQuestion struct {
	StagePosition *prifly.MonitorStagePosition `json:"stage_position,omitempty"`
	ID            string                       `json:"run_id"`
	Facts         *prifly.MonitorBranchFacts   `json:"branch_facts"`
}

type monitorBranchSummary struct {
	BranchOutcomes  []monitorBranchOutcome  `json:"branch_outcomes"`
	BranchQuestions []monitorBranchQuestion `json:"branch_questions,omitempty"`
}

type monitorRelatedRun struct {
	monitorBranchSummary
	monitorRun
	Children         int               `json:"children"`
	TotalChildren    int               `json:"total_children"`
	Descendants      int               `json:"descendants"`
	Matches          int               `json:"matches"`
	Context          bool              `json:"context"`
	MissingParent    bool              `json:"missing_parent"`
	LatestDescendant *monitorBranchTip `json:"latest_descendant,omitempty"`
}

type monitorBoardRun struct {
	monitorRun
	ForkSourceAvailable bool               `json:"fork_source_available"`
	RelatedRuns         []monitorBranchTip `json:"related_runs"`
}

type monitorBranchTip struct {
	StagePosition *prifly.MonitorStagePosition `json:"stage_position,omitempty"`
	ID            string                       `json:"run_id"`
	Status        string                       `json:"status"`
	Outcome       *string                      `json:"outcome"`
	LastObserved  string                       `json:"last_observed"`
}

func monitorRunKey(run monitorRun) string { return run.Source + "\x00" + run.ID }

type monitorLineage struct {
	parent          string
	pendingChildren int
	matches         int
	matched         bool
	visibleChildren int
	totalChildren   int
	descendants     int
	latest          string
	observed        time.Time
}

func monitorRunTime(value string) time.Time {
	instant, _ := time.Parse(time.RFC3339Nano, value)
	return instant
}

func monitorLineageIndex(all map[string]monitorRun, matched []monitorRun) map[string]*monitorLineage {
	lineage := make(map[string]*monitorLineage, len(all))
	for key, run := range all {
		lineage[key] = &monitorLineage{observed: monitorRunTime(run.LastObserved)}
	}
	for key, run := range all {
		if run.ForkSourceRunID == "" {
			continue
		}
		parentKey := run.Source + "\x00" + run.ForkSourceRunID
		if candidate := lineage[parentKey]; candidate != nil && parentKey != key {
			lineage[key].parent = parentKey
			candidate.pendingChildren++
		}
	}
	for _, run := range matched {
		if node := lineage[monitorRunKey(run)]; node != nil {
			node.matched = true
			node.matches++
		}
	}
	later := func(candidate, previous string) bool {
		if previous == "" {
			return true
		}
		order := lineage[candidate].observed.Compare(lineage[previous].observed)
		return order > 0 || order == 0 && candidate > previous
	}
	// Each node contributes to its parent once, after all children have
	// contributed. Branch tips include descendants hidden by the filter.
	collect := func(key string) {
		for node := lineage[key]; node.pendingChildren == 0 && node.parent != ""; node = lineage[key] {
			parentKey := node.parent
			target := lineage[parentKey]
			target.pendingChildren--
			target.totalChildren++
			if node.matches != 0 {
				target.visibleChildren++
				target.matches += node.matches
				target.descendants += node.descendants + 1
			}
			tip := key
			if node.latest != "" && later(node.latest, key) {
				tip = node.latest
			}
			if later(tip, target.latest) {
				target.latest = tip
			}
			key = parentKey
		}
	}
	leaves := make([]string, 0, len(lineage))
	for key, node := range lineage {
		if node.pendingChildren == 0 {
			leaves = append(leaves, key)
		}
	}
	for _, key := range leaves {
		collect(key)
	}
	// The remaining nodes form cycles. Drop the parent edge of the smallest
	// key in each cycle so malformed provenance has a stable root.
	for key, node := range lineage {
		if node.pendingChildren == 0 {
			continue
		}
		cut := key
		for at := node.parent; at != key; at = lineage[at].parent {
			if at < cut {
				cut = at
			}
		}
		head := lineage[cut].parent
		lineage[cut].parent = ""
		lineage[head].pendingChildren--
		collect(head)
	}
	return lineage
}

// relatedRuns exposes one bounded level. A matching descendant keeps its ancestor path.
func relatedRuns(all map[string]monitorRun, matched []monitorRun, parent string, source string, newestFirst bool) ([]monitorRelatedRun, int, bool) {
	root := ""
	if parent != "" {
		root = source + "\x00" + parent
		if _, ok := all[root]; !ok {
			return nil, len(matched), false
		}
	}
	lineage := monitorLineageIndex(all, matched)
	keys := []string{}
	created := map[string]time.Time{}
	for key, node := range lineage {
		if node.parent == root && node.matches != 0 {
			keys = append(keys, key)
			created[key] = monitorRunTime(all[key].Created)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		order := created[keys[i]].Compare(created[keys[j]])
		if order == 0 {
			return keys[i] < keys[j]
		}
		if newestFirst {
			return order > 0
		}
		return order < 0
	})
	branches := monitorBranchSummaries(all, lineage, keys, newestFirst)
	result := make([]monitorRelatedRun, 0, len(keys))
	for _, key := range keys {
		run, node := all[key], lineage[key]
		row := monitorRelatedRun{monitorRun: run, monitorBranchSummary: *branches[key], Children: node.visibleChildren, TotalChildren: node.totalChildren, Descendants: node.descendants, Matches: node.matches, Context: !node.matched, MissingParent: run.ForkSourceRunID != "" && node.parent == ""}
		if node.latest != "" {
			tip := all[node.latest]
			row.LatestDescendant = &monitorBranchTip{StagePosition: tip.StagePosition, ID: tip.ID, Status: tip.Status, Outcome: tip.Outcome, LastObserved: tip.LastObserved}
		}
		result = append(result, row)
	}
	return result, len(matched), true
}

// Every leaf and hidden intermediate question belongs to one visible row at
// this level. Walk each node once, including shared ancestors, before paging.
func monitorBranchSummaries(all map[string]monitorRun, lineage map[string]*monitorLineage, visible []string, newestFirst bool) map[string]*monitorBranchSummary {
	children := map[string][]string{}
	for key, node := range lineage {
		children[node.parent] = append(children[node.parent], key)
	}
	for _, siblings := range children {
		sort.Slice(siblings, func(i, j int) bool {
			a, b := siblings[i], siblings[j]
			cmp := monitorRunTime(all[a].Created).Compare(monitorRunTime(all[b].Created))
			if cmp == 0 {
				return a < b
			}
			if newestFirst {
				return cmp > 0
			}
			return cmp < 0
		})
	}
	result := make(map[string]*monitorBranchSummary, len(visible))
	for _, key := range visible {
		result[key] = &monitorBranchSummary{}
	}
	type path struct {
		key, owner   string
		count        int
		leaving      bool
		unknownScope bool
	}
	stack := []path{}
	for _, key := range children[""] {
		stack = append(stack, path{key: key})
	}
	type roundCount struct{ sum, unknown int }
	rounds := map[string]roundCount{}
	for len(stack) > 0 {
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		run := all[p.key]
		scope, used := "", 0
		if run.Branch != nil {
			scope, used = run.Branch.RoundScope, run.Branch.Rounds
		}
		if scope != "" {
			change := 1
			if p.leaving {
				change = -1
			}
			n := rounds[scope]
			n.sum += change * used
			if used == 0 {
				n.unknown += change
			}
			if n == (roundCount{}) {
				delete(rounds, scope)
			} else {
				rounds[scope] = n
			}
			if p.leaving {
				continue
			}
			stack = append(stack, path{key: p.key, leaving: true})
		}
		p.count++
		p.unknownScope = p.unknownScope || scope == ""
		if result[p.key] != nil {
			p.owner = p.key
		}
		siblings := children[p.key]
		for i := len(siblings) - 1; i >= 0; i-- {
			stack = append(stack, path{key: siblings[i], owner: p.owner, count: p.count, unknownScope: p.unknownScope})
		}
		summary := result[p.owner]
		if summary == nil {
			continue
		}
		if len(siblings) != 0 {
			if p.key != p.owner && awaitsMonitorAnswer(run) {
				summary.BranchQuestions = append(summary.BranchQuestions, monitorBranchQuestion{StagePosition: run.StagePosition, ID: run.ID, Facts: run.Branch})
			}
			continue
		}
		total := rounds[scope]
		if p.unknownScope || total.unknown > 0 {
			total.sum = 0
		}
		tip := monitorBranchTip{StagePosition: run.StagePosition, ID: run.ID, Status: run.Status, Outcome: run.Outcome, LastObserved: run.LastObserved}
		summary.BranchOutcomes = append(summary.BranchOutcomes, monitorBranchOutcome{monitorBranchTip: tip, Review: run.Review, RunCount: p.count, Rounds: total.sum, UsedRounds: used, ForkReason: run.ForkReason, MonitorBranchFacts: run.Branch})
	}
	return result
}

func awaitsMonitorAnswer(run monitorRun) bool {
	return run.Branch != nil && run.Branch.Reason.Question != nil
}

func (m *monitorCatalog) listHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page := 1
	if v := q.Get("page"); v != "" {
		var err error
		page, err = strconv.Atoi(v)
		if err != nil || page < 1 || page > 100000000 {
			http.Error(w, "invalid page", 400)
			return
		}
	}
	from, to := q.Get("from"), q.Get("to")
	for _, v := range []string{from, to} {
		if v != "" {
			if _, err := time.Parse("2006-01-02", v); err != nil {
				http.Error(w, "invalid date", 400)
				return
			}
		}
	}
	if from != "" && to != "" && from > to {
		http.Error(w, "invalid date range", 400)
		return
	}
	sortBy := q.Get("sort")
	if sortBy != "" && sortBy != "created" && sortBy != "oldest" && sortBy != "status" {
		http.Error(w, "invalid sort", 400)
		return
	}
	view := q.Get("view")
	if view != "" && view != "timeline" && view != "related" && view != "related-newest" && view != "flat" && view != "board" {
		http.Error(w, "invalid view", 400)
		return
	}
	isRelated := view == "timeline" || view == "related" || view == "related-newest"
	family := q.Get("family")
	if family != "" && (view != "timeline" || q.Get("source") == "" || q.Get("parent") != "") {
		http.Error(w, "invalid family", 400)
		return
	}
	if q.Get("parent") != "" && (!isRelated || q.Get("source") == "") {
		http.Error(w, "invalid parent", 400)
		return
	}
	search := strings.ToLower(q.Get("q"))
	rows := []monitorRun{}
	all := map[string]monitorRun{}
	statuses, projects, executors := map[string]bool{}, map[string]bool{}, map[string]bool{}
	m.mu.RLock()
	discovery := m.discovery
	discovery.Errors = append([]string{}, discovery.Errors...)
	total, active := 0, 0
	for _, runs := range m.runs {
		for _, run := range runs {
			if family != "" && run.Source != q.Get("source") {
				continue
			}
			all[monitorRunKey(run)] = run
			total++
			if run.Active > 0 {
				active++
			}
			statuses[run.Status] = true
			projects[run.Project] = true
			for _, v := range run.Executors {
				executors[v] = true
			}
			if q.Get("project") != "" && q.Get("project") != run.Project {
				continue
			}
			if q.Get("attention") == "decision" && !awaitsMonitorAnswer(run) {
				continue
			}
			if q.Get("status") != "" && q.Get("status") != run.Status {
				continue
			}
			if executor := q.Get("executor"); executor != "" {
				found := false
				for _, v := range run.Executors {
					if v == executor {
						found = true
					}
				}
				if !found {
					continue
				}
			}
			day := run.Created
			if len(day) > 10 {
				day = day[:10]
			}
			if from != "" && day < from || to != "" && day > to {
				continue
			}
			shortIDMatch := view == "timeline" && strings.HasPrefix(search, "#") && len(search) > 1 &&
				strings.HasPrefix(strings.TrimPrefix(strings.ToLower(run.ID), "run:"), search[1:])
			if !shortIDMatch && !strings.Contains(strings.ToLower(strings.Join([]string{run.ID, run.RunName, run.Subject, run.WorkflowID, run.Project, run.ProjectTitle, run.ProjectFallback, run.Root, strings.Join(run.Executors, " ")}, " ")), search) {
				continue
			}
			rows = append(rows, run)
		}
	}
	m.mu.RUnlock()
	if family != "" {
		nodes := monitorFamily(all, rows, q.Get("source"), family)
		if nodes == nil {
			http.Error(w, "unknown family", 404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"runs": nodes})
		return
	}
	filtered := len(rows)
	var related []monitorRelatedRun
	if isRelated {
		var ok bool
		related, filtered, ok = relatedRuns(all, rows, q.Get("parent"), q.Get("source"), view == "related-newest")
		if !ok {
			if os.Getenv("LOG_LEVEL") == "debug" {
				log.Printf("[FIX:run-lineage] unknown parent source=%q run=%q", q.Get("source"), q.Get("parent"))
			}
			http.Error(w, "unknown parent", 404)
			return
		}
		if os.Getenv("LOG_LEVEL") == "debug" {
			log.Printf("[FIX:run-lineage] source=%q parent=%q matches=%d visible=%d page=%d", q.Get("source"), q.Get("parent"), filtered, len(related), page)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		av, bv := a.LastObserved, b.LastObserved
		if sortBy == "created" || sortBy == "oldest" {
			av, bv = a.Created, b.Created
		}
		if sortBy == "status" {
			av, bv = a.Status, b.Status
		}
		if sortBy == "status" {
			if av == bv {
				return a.Source+a.ID < b.Source+b.ID
			}
			return av < bv
		}
		at, bt := monitorRunTime(av), monitorRunTime(bv)
		if at.Equal(bt) {
			return a.Source+a.ID < b.Source+b.ID
		}
		if sortBy == "oldest" {
			return at.Before(bt)
		}
		return at.After(bt)
	})
	pageLength := len(rows)
	if isRelated {
		pageLength = len(related)
	}
	pages := (pageLength + 49) / 50
	if pages < 1 {
		pages = 1
	}
	if page > pages {
		page = pages
	}
	start := (page - 1) * 50
	end := min(start+50, pageLength)
	if isRelated {
		related = related[start:end]
	} else {
		rows = rows[start:end]
	}
	keys := func(values map[string]bool) []string {
		result := []string{}
		for v := range values {
			if v != "" {
				result = append(result, v)
			}
		}
		sort.Strings(result)
		return result
	}
	w.Header().Set("Content-Type", "application/json")
	var result any = rows
	if isRelated {
		result = related
	}
	if view == "board" {
		children := map[string][]monitorBranchTip{}
		for _, run := range all {
			if run.ForkSourceRunID != "" {
				key := run.Source + "\x00" + run.ForkSourceRunID
				children[key] = append(children[key], monitorBranchTip{StagePosition: run.StagePosition, ID: run.ID, Status: run.Status, Outcome: run.Outcome, LastObserved: run.LastObserved})
			}
		}
		cards := make([]monitorBoardRun, 0, len(rows))
		for _, run := range rows {
			links := children[monitorRunKey(run)]
			sort.Slice(links, func(i, j int) bool { return links[i].ID < links[j].ID })
			if links == nil {
				links = []monitorBranchTip{}
			}
			_, parentAvailable := all[run.Source+"\x00"+run.ForkSourceRunID]
			cards = append(cards, monitorBoardRun{monitorRun: run, ForkSourceAvailable: parentAvailable && run.ForkSourceRunID != "", RelatedRuns: links})
		}
		result = cards
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"runs": result, "page": page, "pages": pages, "filtered": filtered, "total": total, "active": active, "sources": m.sourceList(), "discovery": discovery, "filters": map[string]any{"statuses": keys(statuses), "projects": keys(projects), "executors": keys(executors)}})
}
