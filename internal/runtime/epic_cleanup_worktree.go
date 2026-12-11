package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/stenhigh/prifly/internal/local"
)

type EpicCleanupWorktree struct {
	ClaimID string `json:"claim_id"`
	Path    string `json:"path"`
	Branch  string `json:"branch"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
}

type epicWorktreeReview struct {
	Worktree EpicCleanupWorktree `json:"worktree"`
	Claim    WorktreeClaim       `json:"claim"`
	Head     string              `json:"head,omitempty"`
	Refs     []string            `json:"refs,omitempty"`
}

type gitWorktree struct {
	path     string
	head     string
	branch   string
	locked   bool
	prunable bool
}

func (e *Engine) worktreeRegistration(ctx context.Context, toplevel, target string) (*gitWorktree, error) {
	output, err := e.git(ctx, toplevel, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	return findWorktreeRegistration(output, target)
}

func findWorktreeRegistration(output, target string) (*gitWorktree, error) {
	var found *gitWorktree
	var entry gitWorktree
	for _, property := range strings.Split(output, "\x00") {
		if property == "" {
			if entry.path == target {
				if found != nil {
					return nil, local.ErrIntegrity
				}
				matched := entry
				found = &matched
			}
			entry = gitWorktree{}
			continue
		}
		key, value, _ := strings.Cut(property, " ")
		switch key {
		case "worktree":
			entry.path = value
		case "HEAD":
			entry.head = value
		case "branch":
			entry.branch = value
		case "locked":
			entry.locked = true
		case "prunable":
			entry.prunable = true
		}
	}
	return found, nil
}

func (e *Engine) inspectEpicWorktree(ctx context.Context, claim WorktreeClaim, ownership *sharedOwnership) (epicWorktreeReview, error) {
	review := epicWorktreeReview{Claim: claim, Worktree: EpicCleanupWorktree{ClaimID: claim.ID, Path: claim.Path, Branch: claim.Branch}}
	block := func(reason string) (epicWorktreeReview, error) {
		review.Worktree.Status, review.Worktree.Reason = "blocked", reason
		return review, nil
	}
	if claimMode(claim) != "worktree" {
		return block("Эта копия — checkout, выбранный пользователем")
	}
	info, err := e.sharedClaim(claim)
	if err != nil || e.checkClaimRoot() != nil || filepath.Dir(info.Path) != filepath.Join(e.Root, ClaimRoot) {
		return block("Путь рабочей копии не принадлежит каталогу claim")
	}
	review.Worktree.Path = info.Path
	repository, err := e.repositoryIdentity(ctx, claim.Repository.Toplevel)
	if err != nil || repository != claim.Repository {
		return block("Git-репозиторий недоступен или заменён")
	}
	registered, err := e.worktreeRegistration(ctx, repository.Toplevel, info.Path)
	if err != nil {
		return block("Невозможно проверить регистрацию рабочей копии в Git")
	}
	stat, statErr := os.Lstat(info.Path)
	if ownership == nil {
		ownership, err = openSharedOwnership(ctx, repository)
		if err != nil {
			return block("Общий учёт владения недоступен")
		}
		defer ownership.close()
	}
	if errors.Is(statErr, os.ErrNotExist) && registered == nil {
		if held, exists := ownership.claims[info.ID]; exists && held != info {
			return block("Общий учёт относит claim к другой рабочей копии")
		}
		review.Worktree.Status = "absent"
		return review, nil
	}
	if statErr != nil || !stat.IsDir() || registered == nil || registered.locked || registered.prunable ||
		registered.branch != "refs/heads/"+claim.Branch || !commitPattern.MatchString(registered.head) {
		return block("Рабочая копия заменена, заблокирована или не подтверждена Git")
	}
	entry, ok := stat.Sys().(*syscall.Stat_t)
	// APFS can renumber a volume across boots. Git registration and the
	// directory inode still identify the same claimed worktree.
	if !ok || entry.Ino != claim.Inode {
		return block("Идентичность каталога отличается от записи claim")
	}
	if claim.Status != "active" && claim.Status != "released" {
		return block("У claim осталось незавершённое действие")
	}
	if err := ownership.prove(info); err != nil {
		return block("Общий учёт не подтверждает владение рабочей копией")
	}
	common, commonErr := e.git(ctx, info.Path, "rev-parse", "--path-format=absolute", "--git-common-dir")
	top, topErr := e.git(ctx, info.Path, "rev-parse", "--show-toplevel")
	head, headErr := e.git(ctx, info.Path, "rev-parse", "--verify", "HEAD")
	if commonErr != nil || topErr != nil || headErr != nil || common != repository.CommonDir || top != info.Path || head != registered.head {
		return block("Путь, репозиторий или HEAD рабочей копии изменился")
	}
	index, err := e.git(ctx, info.Path, "ls-files", "-v", "-z")
	if err != nil {
		return block("Невозможно проверить Git index рабочей копии")
	}
	for _, file := range strings.Split(index, "\x00") {
		if file == "" {
			continue
		}
		// Git may omit worktree changes for skip-worktree (S) and for
		// assume-unchanged (a lowercase status tag).
		if file[0] == 'S' || file[0] >= 'a' && file[0] <= 'z' {
			return block("Git index скрывает состояние части файлов")
		}
	}
	status, err := e.git(ctx, info.Path, "-c", "core.fsmonitor=false", "-c", "core.trustctime=true", "-c", "core.checkStat=default",
		"status", "--porcelain=v1", "--untracked-files=all", "--ignored=matching", "--ignore-submodules=none")
	if err != nil || status != "" {
		return block("В рабочей копии есть локальные файлы или Git не подтвердил её чистоту")
	}
	all, err := e.git(ctx, repository.Toplevel, "for-each-ref", "--contains="+head, "--format=%(refname) %(objectname)", "refs/heads", "refs/tags")
	if err != nil {
		return block("Невозможно проверить достижимость HEAD")
	}
	for _, ref := range strings.Split(all, "\n") {
		if ref != "" && !strings.HasPrefix(ref, "refs/heads/prifly/") {
			review.Refs = append(review.Refs, ref)
		}
	}
	if len(review.Refs) == 0 {
		return block("HEAD не достижим из сохраняемой ветки или тега")
	}
	review.Head, review.Worktree.Status = head, "ready"
	return review, nil
}

func (e *Engine) worktreesForEpic(ctx context.Context, history epicCleanupHistory, claims ClaimRecord) ([]epicWorktreeReview, []string, error) {
	var reviews []epicWorktreeReview
	var blocked []string
	for _, claim := range claims.Claims {
		_, belongs := history.versions[claim.RunID]
		holders := history.holders[claim.ID]
		delete(history.holders, claim.ID)
		inside := belongs
		external := claim.RunID != "" && !belongs
		for _, run := range holders {
			_, inEpic := history.versions[run]
			inside = inside || inEpic
			external = external || !inEpic
		}
		if !inside {
			continue
		}
		review, err := e.inspectEpicWorktree(ctx, claim, nil)
		if err != nil {
			return nil, nil, err
		}
		conflicting := slices.ContainsFunc(claims.Claims, func(other WorktreeClaim) bool {
			return other.ID != claim.ID && other.active() && claimsConflict(claim, other)
		})
		if external || conflicting {
			review.Worktree.Status, review.Worktree.Reason = "blocked", "Рабочую копию удерживает внешний claim или Run"
		}
		reviews = append(reviews, review)
	}
	for id, holders := range history.holders {
		if slices.ContainsFunc(holders, func(id string) bool {
			_, inEpic := history.versions[id]
			return inEpic
		}) {
			blocked = append(blocked, "Отсутствует запись о claim "+id)
		}
	}
	slices.SortFunc(reviews, func(left, right epicWorktreeReview) int {
		if order := strings.Compare(left.Worktree.Path, right.Worktree.Path); order != 0 {
			return order
		}
		return strings.Compare(left.Claim.ID, right.Claim.ID)
	})
	slices.Sort(blocked)
	return reviews, blocked, nil
}
