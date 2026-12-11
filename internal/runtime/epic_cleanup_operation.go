package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/stenhigh/prifly/internal/local"
)

type EpicCleanupOperation struct {
	ID           string                `json:"id"`
	Orchestrator string                `json:"orchestrator"`
	Status       string                `json:"status"`
	Message      string                `json:"message,omitempty"`
	Reconfirm    bool                  `json:"reconfirm,omitempty"`
	Worktrees    []EpicCleanupWorktree `json:"worktrees"`
	Runs         []string              `json:"runs"`
	DeletedRuns  []string              `json:"deleted_runs"`
}

type epicCleanupItem struct {
	Review epicWorktreeReview `json:"review"`
	Phase  string             `json:"phase"`
}

type epicCleanupJournal struct {
	Version      int               `json:"version"`
	ID           string            `json:"id"`
	Authority    string            `json:"authority"`
	Orchestrator string            `json:"orchestrator"`
	Status       string            `json:"status"`
	Message      string            `json:"message,omitempty"`
	Reconfirm    bool              `json:"reconfirm,omitempty"`
	EpicVersion  int64             `json:"epic_version"`
	Runs         map[string]int64  `json:"runs"`
	Items        []epicCleanupItem `json:"items"`
	Audit        json.RawMessage   `json:"retained_audit,omitempty"`
}

func epicCleanupKey(id string) string { return epicAuthorityKey("epic_cleanup", id) }

func (e *Engine) epicCleanupID(coordinator, digest string) string {
	return derivedID("epic-cleanup", e.Installation.ID, coordinator, digest)
}

func (e *Engine) decodeEpicCleanup(state local.AuthoritySnapshot) (epicCleanupJournal, error) {
	var journal epicCleanupJournal
	if err := decode(state.Data, &journal); err != nil {
		return journal, err
	}
	if journal.Version != 1 || journal.Authority != e.Installation.ID ||
		!validEpicID(journal.ID) || epicCleanupKey(journal.ID) != state.Key ||
		journal.EpicVersion < 1 || len(journal.Runs) == 0 ||
		!slices.Contains([]string{"running", "blocked", "completed"}, journal.Status) {
		return journal, local.ErrIntegrity
	}
	return journal, nil
}

func (e *Engine) epicCleanupJournal(ctx context.Context, id string) (epicCleanupJournal, int64, error) {
	state, err := e.Store.ReadAuthority(ctx, epicCleanupKey(id))
	if err != nil {
		return epicCleanupJournal{}, 0, err
	}
	journal, err := e.decodeEpicCleanup(state)
	return journal, state.Version, err
}

func (e *Engine) epicCleanupJournals(ctx context.Context) ([]epicCleanupJournal, error) {
	states, err := e.Store.AuthorityStates(ctx, "epic_cleanup")
	if err != nil {
		return nil, err
	}
	journals := make([]epicCleanupJournal, 0, len(states))
	for _, state := range states {
		journal, err := e.decodeEpicCleanup(state)
		if err != nil {
			return nil, err
		}
		journals = append(journals, journal)
	}
	return journals, nil
}

func (j epicCleanupJournal) operation() EpicCleanupOperation {
	op := EpicCleanupOperation{
		ID: j.ID, Orchestrator: j.Orchestrator, Status: j.Status, Message: j.Message, Reconfirm: j.Reconfirm,
		Worktrees: make([]EpicCleanupWorktree, 0, len(j.Items)), Runs: slices.Sorted(maps.Keys(j.Runs)), DeletedRuns: []string{},
	}
	if j.Status == "completed" {
		op.DeletedRuns = op.Runs
	}
	for _, item := range j.Items {
		row := item.Review.Worktree
		if row.Status != "absent" {
			row.Status = item.Phase
			if item.Phase == "done" {
				row.Status = "removed"
			}
		}
		op.Worktrees = append(op.Worktrees, row)
	}
	return op
}

func (e *Engine) EpicCleanupStatus(ctx context.Context, id string) (EpicCleanupOperation, error) {
	if err := e.checkCleanupAccess(ctx, true); err != nil {
		return EpicCleanupOperation{}, err
	}
	journal, _, err := e.epicCleanupJournal(ctx, id)
	if err != nil {
		return EpicCleanupOperation{}, err
	}
	return e.observedEpicCleanup(ctx, journal), nil
}

func (e *Engine) observedEpicCleanup(ctx context.Context, journal epicCleanupJournal) EpicCleanupOperation {
	op := journal.operation()
	for i, item := range journal.Items {
		if item.Phase != "intent" || item.Review.Worktree.Status != "ready" {
			continue
		}
		claim := item.Review.Claim
		ownership, err := openSharedOwnership(ctx, claim.Repository)
		if err != nil {
			continue
		}
		current, err := e.inspectEpicWorktree(ctx, claim, ownership)
		candidate, pathErr := e.sharedClaim(claim)
		if err == nil && pathErr == nil && current.Worktree.Status == "absent" && ownership.prove(candidate) == nil {
			op.Worktrees[i].Status = "removed"
		}
		ownership.close()
	}
	return op
}

func (e *Engine) ActiveEpicCleanups(ctx context.Context) ([]EpicCleanupOperation, error) {
	if err := e.checkCleanupAccess(ctx, true); err != nil {
		return nil, err
	}
	journals, err := e.epicCleanupJournals(ctx)
	if err != nil {
		return nil, err
	}
	operations := []EpicCleanupOperation{}
	for _, journal := range journals {
		if journal.Status != "completed" {
			operations = append(operations, journal.operation())
		}
	}
	return operations, nil
}

func (e *Engine) writeEpicCleanup(ctx context.Context, journal epicCleanupJournal, version int64, cut *int64, changes local.AuthorityChange) (int64, error) {
	data, err := canonicalState(journal)
	if err != nil {
		return version, err
	}
	payload, err := canonical(map[string]string{"operation": journal.ID, "state_digest": rawDigest(data)})
	if err != nil {
		return version, err
	}
	key := epicCleanupKey(journal.ID)
	result, err := e.Store.ApplyAuthority(ctx, local.AuthorityCommand{
		ID: newID("epic-cleanup"), Actor: e.owner, Key: key, Payload: payload,
		ExpectedVersion: &version, ExpectedCut: cut, StaleRejectionCode: "cleanup_plan_changed",
	}, func(local.AuthoritySnapshot) (local.AuthorityChange, error) {
		changes.Data = data
		return changes, nil
	})
	if err != nil {
		return version, err
	}
	if result.Receipt.Rejection != nil {
		return version, result.Receipt.Rejection
	}
	return result.Receipt.Version, nil
}

func (e *Engine) ConfirmEpicCleanup(ctx context.Context, coordinator, digest string) (EpicCleanupOperation, error) {
	e.epicCleanupMu.Lock()
	defer e.epicCleanupMu.Unlock()
	if err := e.checkCleanupAccess(ctx, true); err != nil {
		return EpicCleanupOperation{}, err
	}
	if e.ReadOnly {
		return EpicCleanupOperation{}, local.ErrReadOnly
	}
	id := e.epicCleanupID(coordinator, digest)
	journal, version, err := e.epicCleanupJournal(ctx, id)
	if err == nil {
		return e.continueEpicCleanup(ctx, journal, version, "")
	}
	if !errors.Is(err, local.ErrNotFound) {
		return EpicCleanupOperation{}, err
	}
	active, err := e.ActiveEpicCleanups(ctx)
	if err != nil {
		return EpicCleanupOperation{}, err
	}
	if slices.ContainsFunc(active, func(op EpicCleanupOperation) bool { return op.Orchestrator == coordinator }) {
		return EpicCleanupOperation{}, fault("epic_cleanup_in_progress", "resume the confirmed operation for this epic")
	}
	review, err := e.reviewEpicCleanup(ctx, coordinator)
	if err != nil {
		return EpicCleanupOperation{}, err
	}
	if err := epicCleanupDenied(review, digest); err != nil {
		return EpicCleanupOperation{}, err
	}
	journal = epicCleanupJournal{
		Version: 1, ID: id, Authority: e.Installation.ID, Orchestrator: coordinator, Status: "running",
		EpicVersion: review.history.epicVersion, Runs: review.history.versions, Audit: review.history.audit,
		Items: make([]epicCleanupItem, 0, len(review.claims)),
	}
	for _, tree := range review.claims {
		journal.Items = append(journal.Items, epicCleanupItem{Review: tree, Phase: "pending"})
	}
	version, err = e.beginEpicCleanup(ctx, journal, review)
	if err != nil {
		return EpicCleanupOperation{}, err
	}
	return e.continueEpicCleanup(ctx, journal, version, "")
}

// Check every repository again under its ownership lock before the operation
// records intent. Taking locks by common directory matches atomic claim sets.
func (e *Engine) beginEpicCleanup(ctx context.Context, journal epicCleanupJournal, review epicCleanupReview) (int64, error) {
	repositories := map[string]RepositoryIdentity{}
	for _, item := range journal.Items {
		repo := item.Review.Claim.Repository
		repositories[repo.CommonDir] = repo
	}
	ownerships := make(map[string]*sharedOwnership, len(repositories))
	defer func() {
		for _, ownership := range ownerships {
			ownership.close()
		}
	}()
	for _, directory := range slices.Sorted(maps.Keys(repositories)) {
		ownership, err := openSharedOwnership(ctx, repositories[directory])
		if err != nil {
			return 0, err
		}
		ownerships[directory] = ownership
	}
	for _, item := range journal.Items {
		approved := item.Review
		current, err := e.inspectEpicWorktree(ctx, approved.Claim, ownerships[approved.Claim.Repository.CommonDir])
		if err != nil {
			return 0, err
		}
		if approved.Worktree != current.Worktree || approved.Head != current.Head || !slices.Equal(approved.Refs, current.Refs) {
			return 0, fault("cleanup_plan_changed", "worktree changed; preview and confirm again")
		}
	}
	return e.writeEpicCleanup(ctx, journal, 0, &review.history.cut, local.AuthorityChange{})
}

func (e *Engine) PreviewEpicCleanupRemainder(ctx context.Context, id string) (EpicCleanupPreview, error) {
	if err := e.checkCleanupAccess(ctx, true); err != nil {
		return EpicCleanupPreview{}, err
	}
	journal, _, err := e.epicCleanupJournal(ctx, id)
	if err != nil {
		return EpicCleanupPreview{}, err
	}
	review, err := e.reviewEpicCleanup(ctx, journal.Orchestrator)
	if err != nil {
		return EpicCleanupPreview{}, err
	}
	if !journal.sameScope(review) {
		review.preview.Blocked = append(review.preview.Blocked, "Состав подтверждённой операции изменился")
	}
	review.preview.Operation = id
	return review.preview, nil
}

func (e *Engine) ResumeEpicCleanup(ctx context.Context, id, digest string) (EpicCleanupOperation, error) {
	e.epicCleanupMu.Lock()
	defer e.epicCleanupMu.Unlock()
	if err := e.checkCleanupAccess(ctx, true); err != nil {
		return EpicCleanupOperation{}, err
	}
	if e.ReadOnly {
		return EpicCleanupOperation{}, local.ErrReadOnly
	}
	journal, version, err := e.epicCleanupJournal(ctx, id)
	if err != nil {
		return EpicCleanupOperation{}, err
	}
	return e.continueEpicCleanup(ctx, journal, version, digest)
}

func sameEpicClaim(left, right WorktreeClaim) bool {
	return left.ID == right.ID && left.RunID == right.RunID && left.Path == right.Path && left.Branch == right.Branch &&
		left.Repository == right.Repository && left.Generation == right.Generation &&
		left.Device == right.Device && left.Inode == right.Inode && claimMode(left) == claimMode(right)
}

func (j epicCleanupJournal) sameScope(review epicCleanupReview) bool {
	if len(j.Runs) != len(review.history.versions) || len(j.Items) != len(review.claims) {
		return false
	}
	for id := range j.Runs {
		if _, exists := review.history.versions[id]; !exists {
			return false
		}
	}
	for i, item := range j.Items {
		approvedAbsent := item.Review.Worktree.Status == "absent" || item.Phase == "done"
		if !sameEpicClaim(item.Review.Claim, review.claims[i].Claim) ||
			approvedAbsent && review.claims[i].Worktree.Status != "absent" {
			return false
		}
	}
	return true
}

func (e *Engine) blockEpicCleanup(ctx context.Context, journal epicCleanupJournal, version int64, message string, recheck bool) (EpicCleanupOperation, error) {
	journal.Status, journal.Message, journal.Reconfirm = "blocked", message, recheck
	_, err := e.writeEpicCleanup(ctx, journal, version, nil, local.AuthorityChange{})
	return e.observedEpicCleanup(ctx, journal), err
}

func (e *Engine) continueEpicCleanup(ctx context.Context, journal epicCleanupJournal, version int64, digest string) (EpicCleanupOperation, error) {
	if journal.Status == "completed" || journal.Reconfirm && digest == "" {
		return journal.operation(), nil
	}
	review, err := e.reviewEpicCleanup(ctx, journal.Orchestrator)
	if err != nil {
		return journal.operation(), err
	}
	if !journal.sameScope(review) || len(review.preview.Blocked) != 0 {
		return e.blockEpicCleanup(ctx, journal, version, "Состав или допуск изменился. Проверьте оставшиеся объекты.", true)
	}
	if digest != "" {
		if err := epicCleanupDenied(review, digest); err != nil {
			return journal.operation(), err
		}
		for i := range journal.Items {
			item := &journal.Items[i]
			if item.Phase == "done" {
				continue
			}
			if review.claims[i].Worktree.Status == "absent" && item.Review.Worktree.Status == "ready" {
				// Keep the confirmed identity to reconcile absence and clear
				// its shared ownership entry after recording the result.
				item.Phase = "intent"
				continue
			}
			item.Review = review.claims[i]
		}
		journal.EpicVersion, journal.Runs, journal.Audit = review.history.epicVersion, review.history.versions, review.history.audit
		journal.Status, journal.Message, journal.Reconfirm = "running", "", false
		version, err = e.writeEpicCleanup(ctx, journal, version, &review.history.cut, local.AuthorityChange{})
		if err != nil {
			return journal.operation(), err
		}
	}
	if journal.EpicVersion != review.history.epicVersion || !maps.Equal(journal.Runs, review.history.versions) {
		return e.blockEpicCleanup(ctx, journal, version, "Версии записей изменились. Подтвердите новый предпросмотр.", true)
	}
	for i := range journal.Items {
		recheck, err := e.removeEpicWorktree(ctx, &journal, &version, i)
		if err != nil {
			if ctx.Err() != nil {
				return journal.operation(), err
			}
			return e.blockEpicCleanup(ctx, journal, version, err.Error(), recheck)
		}
	}
	return e.finishEpicCleanup(ctx, journal, version)
}

func (e *Engine) removeEpicWorktree(ctx context.Context, journal *epicCleanupJournal, version *int64, index int) (bool, error) {
	item := &journal.Items[index]
	approved := item.Review
	claim := approved.Claim
	ownership, err := openSharedOwnership(ctx, claim.Repository)
	if err != nil {
		return false, err
	}
	defer ownership.close()
	identity, err := e.sharedClaim(claim)
	if err != nil {
		return true, err
	}
	current, err := e.inspectEpicWorktree(ctx, claim, ownership)
	if err != nil {
		return false, err
	}
	if approved.Worktree.Status == "absent" || item.Phase == "done" {
		if current.Worktree.Status != "absent" {
			return true, fault("cleanup_plan_changed", "ранее отсутствующая рабочая копия или её владение изменились")
		}
		return false, ownership.forget(identity)
	}
	if item.Phase == "intent" && current.Worktree.Status == "absent" {
		if err := ownership.prove(identity); err != nil {
			return true, err
		}
	} else {
		if current.Worktree.Status != "ready" || current.Head != approved.Head || !slices.Equal(current.Refs, approved.Refs) {
			return true, fault("cleanup_plan_changed", "состояние рабочей копии изменилось: "+approved.Worktree.Path)
		}
		if item.Phase == "pending" {
			item.Phase = "intent"
			if *version, err = e.writeEpicCleanup(ctx, *journal, *version, nil, local.AuthorityChange{}); err != nil {
				item.Phase = "pending"
				return false, err
			}
		}
		if _, err := e.git(ctx, claim.Repository.Toplevel, "worktree", "remove", "--end-of-options", identity.Path); err != nil {
			return false, wrapFault("claim_worktree_removal_failed", "Git не подтвердил удаление "+identity.Path, err)
		}
		after, err := e.inspectEpicWorktree(ctx, claim, ownership)
		if err != nil || after.Worktree.Status != "absent" {
			return false, fault("claim_worktree_removal_failed", "не удалось подтвердить отсутствие "+identity.Path)
		}
	}
	item.Phase = "done"
	if *version, err = e.writeEpicCleanup(ctx, *journal, *version, nil, local.AuthorityChange{}); err != nil {
		item.Phase = "intent"
		return false, err
	}
	return false, ownership.forget(identity)
}

func (e *Engine) finishEpicCleanup(ctx context.Context, journal epicCleanupJournal, version int64) (EpicCleanupOperation, error) {
	review, err := e.reviewEpicCleanup(ctx, journal.Orchestrator)
	if err != nil {
		return journal.operation(), err
	}
	if !journal.sameScope(review) || len(review.preview.Blocked) != 0 ||
		journal.EpicVersion != review.history.epicVersion || !maps.Equal(journal.Runs, review.history.versions) {
		return e.blockEpicCleanup(ctx, journal, version, "Граф или состояние Git изменилось перед удалением истории.", true)
	}
	for _, item := range review.claims {
		if item.Worktree.Status != "absent" {
			return e.blockEpicCleanup(ctx, journal, version, "Git всё ещё показывает рабочую копию эпика.", true)
		}
	}
	claims, claimVersion, err := e.readClaims(ctx)
	if err != nil {
		return journal.operation(), err
	}
	if claimVersion != review.claimVersion {
		return journal.operation(), fault("cleanup_plan_changed", "claims changed before history deletion")
	}
	replacements := map[string]local.AuthorityReplacement{epicKey(journal.Orchestrator): {Version: journal.EpicVersion}}
	if len(journal.Items) != 0 {
		now := e.clock.now()
		for i := range claims.Claims {
			claim := &claims.Claims[i]
			if claim.Released == nil && slices.ContainsFunc(journal.Items, func(item epicCleanupItem) bool { return sameEpicClaim(item.Review.Claim, *claim) }) {
				claim.Status, claim.Released = "released", &now
			}
		}
		data, err := canonicalState(claims)
		if err != nil {
			return journal.operation(), err
		}
		replacements[AuthorityClaimsKey] = local.AuthorityReplacement{Version: claimVersion, Data: data}
	}
	for id := range journal.Runs {
		for _, key := range []string{epicRunKey(id), epicResourceWaitKey(id)} {
			state, err := e.Store.ReadAuthority(ctx, key)
			if err == nil {
				replacements[key] = local.AuthorityReplacement{Version: state.Version}
			} else if !errors.Is(err, local.ErrNotFound) {
				return journal.operation(), err
			}
		}
	}
	journal.Status, journal.Message, journal.Reconfirm = "completed", "", false
	journal.Audit = review.history.audit
	_, err = e.writeEpicCleanup(ctx, journal, version, &review.history.cut, local.AuthorityChange{
		PruneRuns: journal.Runs, Replacements: replacements,
	})
	if err != nil {
		return EpicCleanupOperation{}, err
	}
	return journal.operation(), nil
}

func (e *Engine) epicCleanupFences(ctx context.Context) (map[string]bool, error) {
	journals, err := e.epicCleanupJournals(ctx)
	if err != nil {
		return nil, err
	}
	fenced := map[string]bool{}
	for _, journal := range journals {
		if journal.Status != "completed" {
			for _, item := range journal.Items {
				fenced[item.Review.Claim.ID] = true
				fenced[item.Review.Claim.Path] = true
			}
		}
	}
	return fenced, nil
}

func (e *Engine) checkEpicCleanupFence(ctx context.Context, claim WorktreeClaim) error {
	fenced, err := e.epicCleanupFences(ctx)
	if err != nil {
		return err
	}
	if fenced[claim.ID] || fenced[claim.Path] {
		return fault("epic_cleanup_in_progress", "the confirmed epic cleanup owns this claim")
	}
	return nil
}
