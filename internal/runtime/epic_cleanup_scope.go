package runtime

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	"github.com/stenhigh/prifly/internal/local"
)

// epicCleanupScope keeps the task ownership evidence used when a Run appears
// in several records. A conflicting owner blocks the whole epic.
type epicCleanupScope struct {
	epics    map[string]Epic
	versions map[string]int64
	owners   map[string]map[string]string // Run ID, then coordinator ID and task ID
	blocked  map[string][]string
}

func (s *epicCleanupScope) add(coordinator, task, runID string) {
	if !validEpicID(runID) {
		s.blocked[coordinator] = append(s.blocked[coordinator], "Невозможно проверить идентичность Run задачи "+task)
		return
	}
	if s.owners[runID] == nil {
		s.owners[runID] = map[string]string{}
	}
	if previous, exists := s.owners[runID][coordinator]; exists && previous != task {
		s.blocked[coordinator] = append(s.blocked[coordinator], "Run "+runID+" указан у нескольких задач")
	}
	s.owners[runID][coordinator] = task
}

func (e *Engine) epicCleanupOwners(ctx context.Context, runs map[string]Run) (epicCleanupScope, error) {
	scope := epicCleanupScope{
		epics: map[string]Epic{}, versions: map[string]int64{}, owners: map[string]map[string]string{},
		blocked: map[string][]string{},
	}
	states, err := e.Store.AuthorityStates(ctx, "epic")
	if err != nil {
		return scope, err
	}
	for _, state := range states {
		epic, err := e.decodeEpic(state)
		if err != nil {
			return scope, err
		}
		id := epic.Plan.OrchestratorRunID
		scope.epics[id], scope.versions[id] = epic, state.Version
		scope.add(id, "", id)
		for _, task := range epic.Plan.Tasks {
			current := epic.Tasks[task.ID]
			for _, runID := range current.RunHistory {
				scope.add(id, task.ID, runID)
			}
			if current.RunID != "" {
				scope.add(id, task.ID, current.RunID)
			}
			if current.Launch != nil && current.Launch.RunID != "" {
				scope.add(id, task.ID, current.Launch.RunID)
			}
			if current.Confirmation != nil {
				scope.add(id, task.ID, current.Confirmation.RunID)
			}
		}
	}
	bindings := map[string]EpicRunBinding{} // Authority key, not a reversible Run ID.
	states, err = e.Store.AuthorityStates(ctx, "epic_run")
	if err != nil {
		return scope, err
	}
	// Only live epics hold history. A binding for a pruned epic can remain as
	// command evidence, but cannot authorise deleting any other Run.
	for _, state := range states {
		binding, err := decodeEpicRunBinding(state)
		if err != nil {
			return scope, err
		}
		if _, exists := scope.epics[binding.OrchestratorID]; exists {
			bindings[state.Key] = *binding
		}
	}
	for id := range runs {
		key := epicRunKey(id)
		binding, exists := bindings[key]
		if !exists {
			continue
		}
		epic := scope.epics[binding.OrchestratorID]
		definition, known := epic.definition(binding.TaskID)
		if !known || epic.Plan.Host != binding.Host || !slices.Contains(definition.Launches, binding.Launch) {
			scope.blocked[binding.OrchestratorID] = append(scope.blocked[binding.OrchestratorID], "Не согласуется сохранённая связь Run "+id)
		}
		scope.add(binding.OrchestratorID, binding.TaskID, id)
		delete(bindings, key)
	}
	for id := range scope.owners {
		if binding, exists := bindings[epicRunKey(id)]; exists {
			scope.add(binding.OrchestratorID, binding.TaskID, id)
			delete(bindings, epicRunKey(id))
		}
	}
	for _, missing := range bindings {
		scope.blocked[missing.OrchestratorID] = append(scope.blocked[missing.OrchestratorID], "Сохранённая связь задачи "+missing.TaskID+" не имеет Run")
	}
	return scope, nil
}

func (s epicCleanupScope) closedRuns(coordinator string, runs map[string]Run, queueReads []string) ([]string, []string) {
	epic := s.epics[coordinator]
	blocked := slices.Clone(s.blocked[coordinator])
	switch epic.Status {
	case "succeeded", "failed", "cancelled":
	default:
		blocked = append(blocked, "Эпик не завершён окончательно")
	}
	for _, definition := range epic.Plan.Tasks {
		task := epic.Tasks[definition.ID]
		if task.Launch != nil || task.Chat != nil && (task.Chat.Status == "opening" || task.Chat.Status == "unknown") {
			blocked = append(blocked, "Есть несверенная операция задачи "+definition.ID)
		}
	}
	queued := make(map[string]bool, len(queueReads))
	for _, id := range queueReads {
		queued[id] = true
	}
	var members []string
	for _, id := range slices.Sorted(maps.Keys(s.owners)) {
		owners := s.owners[id]
		if _, belongs := owners[coordinator]; !belongs {
			continue
		}
		members = append(members, id)
		if len(owners) > 1 {
			blocked = append(blocked, id+": Run принадлежит нескольким эпикам")
		}
		run, exists := runs[id]
		if !exists {
			blocked = append(blocked, id+": отсутствует история Run")
		} else if reason := cleanupRefusal(run); reason != "" {
			blocked = append(blocked, id+": "+reason)
		}
		if queued[id] {
			blocked = append(blocked, id+": Run удерживает очередь")
		}
	}
	for _, id := range slices.Sorted(maps.Keys(runs)) {
		if _, belongs := s.owners[id][coordinator]; belongs {
			continue
		}
		run := runs[id]
		for _, source := range epicCleanupRunSources(run) {
			if _, belongs := s.owners[source][coordinator]; belongs {
				blocked = append(blocked, source+": исходный Run удерживает "+id)
			}
		}
	}
	slices.Sort(blocked)
	return members, slices.Compact(blocked)
}

func epicCleanupRunSources(run Run) []string {
	var sources []string
	if run.Fork != nil {
		sources = append(sources, run.Fork.SourceRunID)
	}
	if run.Recovery != nil && !slices.Contains(sources, run.Recovery.SourceRunID) {
		sources = append(sources, run.Recovery.SourceRunID)
	}
	return sources
}

type epicCleanupHistory struct {
	epicVersion int64
	holders     map[string][]string
	versions    map[string]int64
	blocked     []string
	cut         int64
	audit       json.RawMessage
}

func (e *Engine) readEpicCleanupHistory(ctx context.Context, coordinator string) (epicCleanupHistory, error) {
	var history epicCleanupHistory
	if err := e.checkCleanupAccess(ctx, true); err != nil {
		return history, err
	}
	runs := map[string]Run{}
	versions := map[string]int64{}
	holders := map[string][]string{}
	scan, err := e.Store.ScanSnapshots(ctx, func(snapshot local.Snapshot) error {
		run, err := e.decodeSnapshot(snapshot)
		if err != nil {
			return err
		}
		if run.ID != snapshot.RunID {
			return local.ErrIntegrity
		}
		for _, attempt := range run.Attempts {
			if attempt != nil && attempt.Session != nil && attempt.Session.ClaimID != "" {
				id := attempt.Session.ClaimID
				if !slices.Contains(holders[id], run.ID) {
					holders[id] = append(holders[id], run.ID)
				}
			}
		}
		runs[run.ID], versions[run.ID] = run, snapshot.Version
		return nil
	})
	if err != nil {
		return history, err
	}
	scope, err := e.epicCleanupOwners(ctx, runs)
	if err != nil {
		return history, err
	}
	queue, _, err := e.readTaskQueue(ctx)
	if err != nil {
		return history, err
	}
	cut, err := e.Store.ReadCut(ctx)
	if err != nil {
		return history, err
	}
	if scan.Cut != cut {
		return history, fault("cleanup_plan_changed", "authority changed while checking the epic")
	}
	if _, exists := scope.epics[coordinator]; !exists {
		return history, local.ErrNotFound
	}
	selected, blocked := scope.closedRuns(coordinator, runs, queueRunIDs(queue))
	history = epicCleanupHistory{
		epicVersion: scope.versions[coordinator], holders: holders,
		versions: make(map[string]int64, len(selected)), blocked: blocked, cut: cut,
	}
	for _, id := range selected {
		history.versions[id] = versions[id]
	}
	history.audit, err = runCleanupAudit(runs, history.versions)
	return history, err
}
