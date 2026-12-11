package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/stenhigh/prifly/internal/local"
	"github.com/stenhigh/prifly/internal/purity"
)

// A claimed Git worktree is the only place an assisted session may change
// files. The claim is authority state, not a lock file inside the repository:
// a crashed session leaves a recorded claim that still names its owner and
// generation instead of an anonymous directory nobody may remove.
const (
	AuthorityClaimsKey           = "claims"
	AuthorityClaimsVersion       = "authority-claims/3"
	authorityClaimsModeVersion   = "authority-claims/2"
	authorityClaimsLegacyVersion = "authority-claims/1"

	ClaimRoot         = ".prifly/work/claims"
	MaxWorktreeClaims = 128
	gitTimeout        = 30 * time.Second
	// ponytail: one fixed lease until a policy contract can state its own; a
	// heartbeat extends it, and its expiry never frees the resource by itself.
	claimLease = 30 * time.Minute
)

var commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Branch names are our own, derived from the claim identity: a caller never
// supplies raw ref text that git could read as an option or a revision.
var claimIDPattern = regexp.MustCompile(`^claim:[0-9a-f]{64}$`)

type ClaimRecord struct {
	SchemaVersion string          `json:"schema_version"`
	AuthorityID   string          `json:"authority_id"`
	Claims        []WorktreeClaim `json:"claims"`
}

// claimsConflict decides whether two claims take the same resource. The
// resource is the working tree a claim occupies, and Path names it: a
// disposable worktree has its own, a checkout has the repository's. Two Runs in
// two worktrees of one repository share objects and refs, which git serializes
// itself; they do not share a tree, and refusing them cost the product its
// parallel work.
//
// A checkout claim keeps the older, wider exclusion: it works directly in the
// repository's own tree, where the engine bounds nothing, so it excludes and is
// excluded by every other claim on that repository. A missing mode in a
// historical record is the old worktree behaviour.
func claimsConflict(existing, taken WorktreeClaim) bool {
	if existing.Path == taken.Path {
		return true
	}
	if existing.Repository.CommonDir != taken.Repository.CommonDir {
		return false
	}
	return existing.Mode == "checkout" || taken.Mode == "checkout"
}

// claimConflictMessage names the relation, not just the obstacle. It used to
// say "this repository", which was both the old rule and unreadable to the
// person being refused: someone in their own worktree sees a different path and
// branch and concludes it is about somebody else. The relation is now the
// working tree, so the refusal names that and says what does not conflict.
const claimConflictMessage = "this working tree already has an active claim whose Run is still unfinished; claims conflict on the tree they occupy, so a Run in another worktree of the same repository does not conflict with this one, and two Runs on the same checkout do. A settled Run's claim is released for you, so claim list names the holder and either run drive finishes it, run cancel ends it, or claim release --id CLAIM --generation N drops it"

// Repository identity is the resolved common directory and top level, not the
// path the caller typed: a moved or symlinked source is the same repository.
type RepositoryIdentity struct {
	CommonDir string `json:"common_dir"`
	Toplevel  string `json:"toplevel"`
}

type WorktreeClaim struct {
	NamingSnapshot *WorktreeNamingSnapshot `json:"naming_snapshot,omitempty"`
	Naming         *WorktreeNameAllocation `json:"naming,omitempty"`
	ID             string                  `json:"id"`
	Repository     RepositoryIdentity      `json:"repository"`
	Path           string                  `json:"path"`
	// Mode distinguishes a disposable authority-owned worktree from the
	// repository checkout selected explicitly by the developer. A missing mode
	// in a historical record is always the old worktree behavior.
	Mode       string       `json:"mode,omitempty"`
	Branch     string       `json:"branch"`
	BaseCommit string       `json:"base_commit"`
	Generation int64        `json:"generation"`
	OwnerID    string       `json:"owner_id"`
	RunID      string       `json:"run_id,omitempty"`
	Actor      string       `json:"actor_id"`
	Status     string       `json:"status"`
	Device     uint64       `json:"device"`
	Inode      uint64       `json:"inode"`
	Claimed    Observation  `json:"claimed"`
	Released   *Observation `json:"released,omitempty"`
	// A lease bounds how long an owner is presumed present. Its expiry moves
	// ownership to suspected, never to free: an absent heartbeat is not proof
	// that the old owner stopped, and a conflicting claim stays blocked until
	// that is settled.
	LeaseUntil string       `json:"lease_until,omitempty"`
	Heartbeat  *Observation `json:"heartbeat,omitempty"`
	Process    ClaimProcess `json:"process"`
}

// ClaimProcess records which process created the claim, beyond a PID a later
// process could reuse. It is evidence in the record, not a right: an owner's
// next command is always a different process, so ownership is held by the actor.
type ClaimProcess struct {
	PID     int    `json:"pid"`
	Session string `json:"clock_session"`
	Started string `json:"started"`
}

func (c WorktreeClaim) active() bool {
	return c.Status == "preparing" || c.Status == "active" || c.Status == "releasing"
}

type ClaimRequest struct {
	Naming        *WorktreeNamingRequest
	CommandID     string
	Repository    string
	BaseRef       string
	OwnerID       string
	WorkspaceMode string
}

type ClaimReleaseRequest struct {
	CommandID  string
	ClaimID    string
	Generation int64
}

func (e *Engine) readClaims(ctx context.Context) (ClaimRecord, int64, error) {
	snapshot, err := e.Store.ReadAuthority(ctx, AuthorityClaimsKey)
	if errors.Is(err, local.ErrNotFound) {
		return ClaimRecord{SchemaVersion: AuthorityClaimsVersion, AuthorityID: e.Installation.ID, Claims: []WorktreeClaim{}}, 0, nil
	}
	if err != nil {
		return ClaimRecord{}, 0, err
	}
	record, err := e.decodeClaims(snapshot)
	return record, snapshot.Version, err
}

// Claims lists the recorded worktree claims of this installation.
func (e *Engine) Claims(ctx context.Context) (ClaimRecord, error) {
	record, _, err := e.readClaims(ctx)
	return record, err
}

// ClaimWorktrees takes several resources in one decision. Taking them one at a
// time would let two callers each hold part of what they need, so the whole set
// is recorded together or not at all. RUN-014 forbids "read the free ones, then
// lock them" as a substitute for this.
func (e *Engine) ClaimWorktrees(ctx context.Context, commandID string, requests []ClaimRequest) ([]WorktreeClaim, error) {
	if e.ReadOnly {
		return nil, local.ErrReadOnly
	}
	if commandID == "" || len(requests) == 0 || len(requests) > MaxWorktreeClaims {
		return nil, errors.New("an atomic claim names one command and 1..128 resources")
	}
	prepared := []WorktreeClaim{}
	seen := map[string]bool{}
	for index, request := range requests {
		if request.Naming != nil {
			return nil, fault("unsupported_capability", "atomic claim sets do not accept project naming requests")
		}
		if request.Repository == "" || request.OwnerID == "" {
			return nil, errors.New("every claimed resource names its repository and owner")
		}
		identity, err := e.repositoryIdentity(ctx, request.Repository)
		if err != nil {
			return nil, err
		}
		// Two aliases of one repository inside a single request would be two
		// owners of one resource, so the set is checked against itself first.
		if seen[identity.CommonDir] {
			return nil, local.Reject("claim_conflict", "the same repository was named twice in one atomic claim")
		}
		seen[identity.CommonDir] = true
		base := request.BaseRef
		if base == "" {
			base = "HEAD"
		}
		commit, err := e.resolveCommit(ctx, identity.Toplevel, base)
		if err != nil {
			return nil, err
		}
		claimID := derivedID("claim", e.Installation.ID, commandID, strconv.Itoa(index))
		if !claimIDPattern.MatchString(claimID) {
			return nil, local.ErrIntegrity
		}
		suffix := strings.TrimPrefix(claimID, "claim:")
		if request.WorkspaceMode != "" && request.WorkspaceMode != "worktree" {
			return nil, errors.New("atomic claims support worktree mode only")
		}
		prepared = append(prepared, WorktreeClaim{
			ID: claimID, Repository: identity, Path: ClaimRoot + "/" + suffix, Branch: "prifly/" + suffix,
			Mode:       "worktree",
			BaseCommit: commit, OwnerID: request.OwnerID, Actor: e.owner, Status: "preparing",
			Process: ClaimProcess{PID: os.Getpid(), Session: e.clock.session, Started: e.clock.start.UTC().Format(time.RFC3339Nano)},
		})
	}
	control, _, err := e.ensureControl(ctx)
	if err != nil {
		return nil, err
	}
	if !control.allows(e.owner, "project", e.Config.ID, ControlOperationAdmit) {
		return nil, local.Reject("object_access_denied", "the session principal cannot claim work resources for this project")
	}
	if stop := control.blockingStop(e.Installation.ID, e.Config.ID); stop != nil {
		return nil, local.Reject("control_stop_active", "an active "+stop.Scope+" stop forbids new claims")
	}
	for _, claim := range prepared {
		if err := e.releaseSettledClaim(ctx, claim.Repository.CommonDir); err != nil {
			return nil, err
		}
	}
	ownerships := make(map[string]*sharedOwnership, len(prepared))
	defer func() {
		for _, ownership := range ownerships {
			ownership.close()
		}
	}()
	for _, claim := range sharedClaimOrder(prepared) {
		if err := e.checkEpicCleanupFence(ctx, claim); err != nil {
			return nil, err
		}
		common := claim.Repository.CommonDir
		ownership, err := openSharedOwnership(ctx, claim.Repository)
		if err != nil {
			return nil, err
		}
		ownerships[common] = ownership
		candidate, err := e.sharedClaim(claim)
		if err != nil {
			return nil, err
		}
		if err := ownership.check(candidate, false); err != nil {
			return nil, err
		}
	}
	payload, err := canonical(map[string]any{"operation": "worktree.claim_set", "command_id": commandID, "claims": prepared})
	if err != nil {
		return nil, err
	}
	result, err := e.Store.ApplyAuthority(ctx, local.AuthorityCommand{ID: commandID, Actor: e.owner, Key: AuthorityClaimsKey, Payload: payload}, func(s local.AuthoritySnapshot) (local.AuthorityChange, error) {
		record, err := e.decodeClaims(s)
		if err != nil {
			return local.AuthorityChange{}, err
		}
		if len(record.Claims)+len(prepared) > MaxWorktreeClaims {
			return local.AuthorityChange{}, local.Reject("claim_capacity", "release recorded claims before taking another set")
		}
		obs := e.clock.now()
		now, err := time.Parse(time.RFC3339Nano, obs.UTC)
		if err != nil {
			return local.AuthorityChange{}, local.ErrIntegrity
		}
		for i := range prepared {
			claim := &prepared[i]
			var generation int64
			for _, existing := range record.Claims {
				if !claimsConflict(existing, *claim) {
					continue
				}
				if existing.active() {
					if claimPresence(existing, obs) == "suspected" {
						return local.AuthorityChange{}, local.Reject("claim_owner_unproven", "an existing claim's lease expired without proof its owner stopped; claim list names it and claim release --id CLAIM --generation N ends it")
					}
					return local.AuthorityChange{}, local.Reject("claim_conflict", claimConflictMessage)
				}
				if existing.Path == claim.Path && existing.Generation > generation {
					generation = existing.Generation
				}
			}
			claim.Generation, claim.Claimed = generation+1, obs
			claim.LeaseUntil = now.Add(claimLease).Format(time.RFC3339Nano)
		}
		record.Claims = append(record.Claims, prepared...)
		data, err := canonicalState(record)
		if err != nil {
			return local.AuthorityChange{}, err
		}
		return local.AuthorityChange{Data: data, Result: json.RawMessage(`{"status":"preparing"}`)}, nil
	})
	if err != nil {
		return nil, err
	}
	if result.Receipt.Rejection != nil {
		return nil, result.Receipt.Rejection
	}
	claims := []WorktreeClaim{}
	for _, claim := range prepared {
		if result.Duplicate {
			existing, err := e.claim(ctx, claim.ID)
			if err != nil {
				return nil, err
			}
			claims = append(claims, existing)
			continue
		}
		ownership := ownerships[claim.Repository.CommonDir]
		if err := e.reserveSharedClaim(ownership, claim); err != nil {
			return claims, err
		}
		device, inode, err := e.createWorktree(ctx, claim)
		if err != nil {
			return claims, err
		}
		claim.Device, claim.Inode = device, inode
		if err := e.reserveSharedClaim(ownership, claim); err != nil {
			return claims, err
		}
		activated, err := e.activateClaim(ctx, claim.ID, device, inode)
		if err != nil {
			return claims, err
		}
		claims = append(claims, activated)
	}
	return claims, nil
}

// ClaimWorktree records an exclusive claim and then creates exactly the Git
// worktree it describes. The claim is durable before the directory exists, so
// an interrupted preparation leaves an owned record to clean up rather than an
// unattributable directory.
func (e *Engine) ClaimWorktree(ctx context.Context, request ClaimRequest) (WorktreeClaim, error) {
	claim, _, err := e.ClaimWorktreeWithOutcome(ctx, request)
	if err != nil {
		return WorktreeClaim{}, err
	}
	return claim, nil
}

// ClaimWorktreeWithOutcome reports creation from the atomic receipt, rather
// than a pre-command list that can race an idempotent concurrent caller.
func (e *Engine) ClaimWorktreeWithOutcome(ctx context.Context, request ClaimRequest) (WorktreeClaim, bool, error) {
	if request.Naming != nil {
		return e.claimNamedWorktree(ctx, request)
	}
	if e.ReadOnly {
		return WorktreeClaim{}, false, local.ErrReadOnly
	}
	if request.CommandID == "" || request.Repository == "" || request.OwnerID == "" {
		return WorktreeClaim{}, false, errors.New("explicit command, repository and owner required")
	}
	identity, err := e.repositoryIdentity(ctx, request.Repository)
	if err != nil {
		return WorktreeClaim{}, false, err
	}
	base := request.BaseRef
	if base == "" {
		base = "HEAD"
	}
	commit, err := e.resolveCommit(ctx, identity.Toplevel, base)
	if err != nil {
		return WorktreeClaim{}, false, err
	}
	mode := request.WorkspaceMode
	if mode == "" {
		mode = "worktree"
	}
	if mode != "worktree" && mode != "checkout" {
		return WorktreeClaim{}, false, errors.New("workspace mode must be worktree or checkout")
	}
	var checkoutDevice, checkoutInode uint64
	if mode == "checkout" {
		checkoutDevice, checkoutInode, err = e.checkCleanCheckout(ctx, identity)
		if err != nil {
			return WorktreeClaim{}, false, err
		}
	}
	control, _, err := e.ensureControl(ctx)
	if err != nil {
		return WorktreeClaim{}, false, err
	}
	if !control.allows(e.owner, "project", e.Config.ID, ControlOperationAdmit) {
		return WorktreeClaim{}, false, local.Reject("object_access_denied", "the session principal cannot claim work resources for this project")
	}
	if stop := control.blockingStop(e.Installation.ID, e.Config.ID); stop != nil {
		return WorktreeClaim{}, false, local.Reject("control_stop_active", "an active "+stop.Scope+" stop forbids new claims")
	}
	if err := e.releaseSettledClaim(ctx, identity.CommonDir); err != nil {
		return WorktreeClaim{}, false, err
	}
	claimID := derivedID("claim", e.Installation.ID, request.CommandID)
	if !claimIDPattern.MatchString(claimID) {
		return WorktreeClaim{}, false, local.ErrIntegrity
	}
	path := ClaimRoot + "/" + strings.TrimPrefix(claimID, "claim:")
	branch := "prifly/" + strings.TrimPrefix(claimID, "claim:")
	if mode == "checkout" {
		path, branch = identity.Toplevel, ""
	}
	claim := WorktreeClaim{ID: claimID, Repository: identity, Path: path, Mode: mode, Branch: branch, BaseCommit: commit, OwnerID: request.OwnerID, Actor: e.owner, Status: "preparing",
		Process: ClaimProcess{PID: os.Getpid(), Session: e.clock.session, Started: e.clock.start.UTC().Format(time.RFC3339Nano)}}
	if err := e.checkEpicCleanupFence(ctx, claim); err != nil {
		return WorktreeClaim{}, false, err
	}
	ownership, err := openSharedOwnership(ctx, identity)
	if err != nil {
		return WorktreeClaim{}, false, err
	}
	defer ownership.close()
	candidate, err := e.sharedClaim(claim)
	if err != nil {
		return WorktreeClaim{}, false, err
	}
	if err := ownership.check(candidate, false); err != nil {
		return WorktreeClaim{}, false, err
	}
	if mode == "checkout" {
		// The directory may have changed while waiting on a foreign release.
		checkoutDevice, checkoutInode, err = e.checkCleanCheckout(ctx, identity)
		if err != nil {
			return WorktreeClaim{}, false, err
		}
	}
	payload, err := canonical(map[string]any{"operation": "worktree.claim", "command_id": request.CommandID, "repository": identity, "base_commit": commit, "owner_id": request.OwnerID, "workspace_mode": mode})
	if err != nil {
		return WorktreeClaim{}, false, err
	}
	result, err := e.Store.ApplyAuthority(ctx, local.AuthorityCommand{ID: request.CommandID, Actor: e.owner, Key: AuthorityClaimsKey, Payload: payload}, func(s local.AuthoritySnapshot) (local.AuthorityChange, error) {
		record, err := e.decodeClaims(s)
		if err != nil {
			return local.AuthorityChange{}, err
		}
		if len(record.Claims) >= MaxWorktreeClaims {
			return local.AuthorityChange{}, local.Reject("claim_capacity", "release recorded claims before taking another")
		}
		var generation int64
		for _, existing := range record.Claims {
			if !claimsConflict(existing, claim) {
				continue
			}
			if existing.active() {
				state := claimPresence(existing, e.clock.now())
				if state == "suspected" {
					// An expired lease is not proof the old owner stopped. Until
					// that is settled the conflicting claim stays blocked rather
					// than creating a second owner of one resource.
					return local.AuthorityChange{}, local.Reject("claim_owner_unproven", "the existing claim's lease expired without proof its owner stopped; claim list names it and claim release --id CLAIM --generation N ends it")
				}
				return local.AuthorityChange{}, local.Reject("claim_conflict", claimConflictMessage)
			}
			if existing.Path == path && existing.Generation > generation {
				generation = existing.Generation
			}
		}
		claim.Generation = generation + 1
		claim.Claimed = e.clock.now()
		leaseEnd, err := time.Parse(time.RFC3339Nano, claim.Claimed.UTC)
		if err != nil {
			return local.AuthorityChange{}, local.ErrIntegrity
		}
		claim.LeaseUntil = leaseEnd.Add(claimLease).Format(time.RFC3339Nano)
		record.Claims = append(record.Claims, claim)
		data, err := canonicalState(record)
		if err != nil {
			return local.AuthorityChange{}, err
		}
		return local.AuthorityChange{Data: data, Result: json.RawMessage(`{"status":"preparing"}`)}, nil
	})
	if err != nil {
		// The receipt could not establish a new creation. Report the candidate
		// identity for inspection, but never grant this caller rollback rights.
		return claim, false, err
	}
	if result.Receipt.Rejection != nil {
		return WorktreeClaim{}, false, result.Receipt.Rejection
	}
	if result.Duplicate {
		existing, err := e.claim(ctx, claimID)
		if err != nil {
			return claim, false, err
		}
		return existing, false, err
	}
	if err := e.reserveSharedClaim(ownership, claim); err != nil {
		return claim, true, err
	}
	device, inode := checkoutDevice, checkoutInode
	if mode == "worktree" {
		device, inode, err = e.createWorktree(ctx, claim)
		if err != nil {
			return claim, true, err
		}
	}
	claim.Device, claim.Inode = device, inode
	if err := e.reserveSharedClaim(ownership, claim); err != nil {
		return claim, true, err
	}
	activated, err := e.activateClaim(ctx, claimID, device, inode)
	if err != nil {
		return claim, true, err
	}
	return activated, true, nil
}

func (e *Engine) decodeClaims(s local.AuthoritySnapshot) (ClaimRecord, error) {
	return decodeClaimRecord(s, e.Installation.ID)
}

func decodeClaimRecord(s local.AuthoritySnapshot, authorityID string) (ClaimRecord, error) {
	record := ClaimRecord{SchemaVersion: AuthorityClaimsVersion, AuthorityID: authorityID, Claims: []WorktreeClaim{}}
	if s.Version == 0 {
		return record, nil
	}
	if len(s.Data) > local.MaxSnapshotBytes {
		return ClaimRecord{}, fault("unsupported_claim_contract", "claim record exceeds storage budget")
	}
	var header struct {
		SchemaVersion string `json:"schema_version"`
	}
	if err := json.Unmarshal(s.Data, &header); err != nil {
		return ClaimRecord{}, err
	}
	decoder := decode
	if header.SchemaVersion == SnapshotAuthorityClaimsVersion {
		decoder = decodeState
	}
	if err := decoder(s.Data, &record); err != nil {
		return ClaimRecord{}, err
	}
	if (record.SchemaVersion != SnapshotAuthorityClaimsVersion && record.SchemaVersion != NamedAuthorityClaimsVersion && record.SchemaVersion != AuthorityClaimsVersion && record.SchemaVersion != authorityClaimsModeVersion && record.SchemaVersion != authorityClaimsLegacyVersion) || record.AuthorityID != authorityID {
		return ClaimRecord{}, fault("unsupported_claim_contract", "unsupported or foreign claim record")
	}
	if record.SchemaVersion != SnapshotAuthorityClaimsVersion && record.SchemaVersion != AuthorityClaimsVersion && record.SchemaVersion != NamedAuthorityClaimsVersion {
		var wire struct {
			Claims []map[string]json.RawMessage `json:"claims"`
		}
		if err := json.Unmarshal(s.Data, &wire); err != nil {
			return ClaimRecord{}, err
		}
		for index, fields := range wire.Claims {
			if _, present := fields["run_id"]; present || record.Claims[index].Status == "releasing" {
				return ClaimRecord{}, fault("unsupported_claim_contract", "older claims cannot contain Run bindings or a release fence")
			}
		}
	}
	if record.SchemaVersion != SnapshotAuthorityClaimsVersion {
		var wire struct {
			Claims []map[string]json.RawMessage `json:"claims"`
		}
		if err := json.Unmarshal(s.Data, &wire); err != nil {
			return ClaimRecord{}, err
		}
		for _, claim := range wire.Claims {
			if _, present := claim["naming_snapshot"]; present {
				return ClaimRecord{}, fault("unsupported_claim_contract", "naming_snapshot requires authority-claims/5")
			}
		}
	}
	for _, claim := range record.Claims {
		if claim.NamingSnapshot != nil {
			if record.SchemaVersion != SnapshotAuthorityClaimsVersion || claim.Naming == nil {
				return ClaimRecord{}, fault("unsupported_claim_contract", "snapshot requires authority-claims/5 and naming")
			}
			if err := ValidateWorktreeNamingSnapshot(claim.NamingSnapshot); err != nil {
				return ClaimRecord{}, err
			}
		}
		if claim.Naming == nil {
			continue
		}
		if record.SchemaVersion != NamedAuthorityClaimsVersion && record.SchemaVersion != SnapshotAuthorityClaimsVersion {
			return ClaimRecord{}, fault("unsupported_claim_contract", "naming metadata requires authority-claims/4")
		}
		path, branch := worktreeCandidate(claim.Naming.Base, claim.Naming.Ordinal)
		if ValidateWorktreeName(claim.Naming.Base) != nil || claim.Naming.Policy != WorktreeNamingPolicy || claim.Naming.Ordinal < 1 || claim.Naming.Ordinal > MaxWorktreeNames || claim.Path != path || claim.Branch != branch || claim.Mode != "worktree" {
			return ClaimRecord{}, local.ErrIntegrity
		}
		switch claim.Naming.Phase {
		case "reserved", "directory", "creating_branch", "branch", "tree":
		default:
			return ClaimRecord{}, local.ErrIntegrity
		}
	}
	if record.SchemaVersion != NamedAuthorityClaimsVersion && record.SchemaVersion != SnapshotAuthorityClaimsVersion {
		record.SchemaVersion = AuthorityClaimsVersion
	}
	return record, nil
}

func (e *Engine) claim(ctx context.Context, id string) (WorktreeClaim, error) {
	record, _, err := e.readClaims(ctx)
	if err != nil {
		return WorktreeClaim{}, err
	}
	for _, claim := range record.Claims {
		if claim.ID == id {
			return claim, nil
		}
	}
	return WorktreeClaim{}, local.ErrNotFound
}

func (e *Engine) activateClaim(ctx context.Context, id string, device, inode uint64) (WorktreeClaim, error) {
	var activated WorktreeClaim
	payload, err := canonical(map[string]any{"operation": "worktree.activate", "claim_id": id, "device": device, "inode": inode})
	if err != nil {
		return WorktreeClaim{}, err
	}
	result, err := e.Store.ApplyAuthority(ctx, local.AuthorityCommand{ID: derivedID("command", id, "activate"), Actor: e.owner, Key: AuthorityClaimsKey, Payload: payload}, func(s local.AuthoritySnapshot) (local.AuthorityChange, error) {
		record, err := e.decodeClaims(s)
		if err != nil {
			return local.AuthorityChange{}, err
		}
		found := false
		for i := range record.Claims {
			claim := &record.Claims[i]
			if claim.ID != id {
				continue
			}
			if claim.Status != "preparing" {
				return local.AuthorityChange{}, local.Reject("claim_state_conflict", "only a preparing claim becomes active")
			}
			claim.Status, claim.Device, claim.Inode = "active", device, inode
			activated, found = *claim, true
		}
		if !found {
			return local.AuthorityChange{}, local.Reject("not_found", "claim not found")
		}
		data, err := canonicalState(record)
		if err != nil {
			return local.AuthorityChange{}, err
		}
		return local.AuthorityChange{Data: data, Result: json.RawMessage(`{"status":"active"}`)}, nil
	})
	if err != nil {
		return WorktreeClaim{}, err
	}
	if result.Receipt.Rejection != nil {
		return WorktreeClaim{}, result.Receipt.Rejection
	}
	if activated.ID == "" {
		return e.claim(ctx, id)
	}
	return activated, nil
}

// ReleaseWorktree fences admissions before touching files. Interrupted cleanup
// retains a releasing claim, so another Run cannot enter a half-removed tree.
func (e *Engine) ReleaseWorktree(ctx context.Context, request ClaimReleaseRequest) (WorktreeClaim, error) {
	return e.releaseWorktree(ctx, request, false)
}

// RollbackWorktreeClaim is the failed-start path: even a finished Run's claim
// is preserved. The ledger version and scan cut fence a concurrent admission.
func (e *Engine) RollbackWorktreeClaim(ctx context.Context, request ClaimReleaseRequest) (WorktreeClaim, error) {
	return e.releaseWorktree(ctx, request, true)
}

func (e *Engine) releaseWorktree(ctx context.Context, request ClaimReleaseRequest, unboundOnly bool) (WorktreeClaim, error) {
	if e.ReadOnly {
		return WorktreeClaim{}, local.ErrReadOnly
	}
	if request.CommandID == "" || request.ClaimID == "" || request.Generation < 1 {
		return WorktreeClaim{}, errors.New("explicit command, claim and generation required")
	}
	effectLock, err := e.claimEffectLock(request.ClaimID)
	if err != nil {
		return WorktreeClaim{}, err
	}
	defer effectLock.Close()
	// Admission materializes workspace inputs before its binding transaction.
	// Share the authority driver's lock so release cannot delete that directory
	// between its identity check and commit; the fence still survives a crash.
	lock, err := e.driverLock("")
	if err != nil {
		return WorktreeClaim{}, err
	}
	defer lock.Close()
	record, version, err := e.readClaims(ctx)
	if err != nil {
		return WorktreeClaim{}, err
	}
	var claim WorktreeClaim
	for _, candidate := range record.Claims {
		if candidate.ID == request.ClaimID {
			claim = candidate
			break
		}
	}
	if claim.ID == "" {
		return WorktreeClaim{}, local.ErrNotFound
	}
	if claim.Generation != request.Generation {
		return WorktreeClaim{}, local.Reject("claim_generation_conflict", "a newer generation owns this path")
	}
	if !claim.active() {
		return WorktreeClaim{}, local.Reject("claim_state_conflict", "claim is already released")
	}
	if err := e.checkEpicCleanupFence(ctx, claim); err != nil {
		return WorktreeClaim{}, err
	}
	ownership, err := openSharedOwnership(ctx, claim.Repository)
	if err != nil {
		return WorktreeClaim{}, err
	}
	defer ownership.close()
	candidate, err := e.sharedClaim(claim)
	if err != nil {
		return WorktreeClaim{}, err
	}
	if err := ownership.check(candidate, false); err != nil {
		return WorktreeClaim{}, err
	}
	var proofCut *int64
	if unboundOnly {
		if claim.RunID != "" {
			return WorktreeClaim{}, fault("claim_run_conflict", "an admitted Run holds this claim; failed-start rollback preserves it")
		}
		scan, scanErr := e.scanClaimHolders(ctx, claim.ID, false)
		if scanErr != nil {
			return WorktreeClaim{}, scanErr
		}
		proofCut = &scan.Cut
	} else {
		proofCut, err = e.prepareClaimRelease(ctx, claim)
		if err != nil {
			return WorktreeClaim{}, err
		}
	}
	payloadValue := map[string]any{"operation": "worktree.release", "command_id": request.CommandID, "claim_id": claim.ID, "generation": claim.Generation}
	if unboundOnly {
		payloadValue["unbound_only"] = true
	}
	payload, err := canonical(payloadValue)
	if err != nil {
		return WorktreeClaim{}, err
	}
	if claim.Status != "releasing" {
		result, err := e.Store.ApplyAuthority(ctx, local.AuthorityCommand{ID: derivedID("command", request.CommandID, "release-fence"), Actor: e.owner, Key: AuthorityClaimsKey, Payload: payload, ExpectedVersion: &version, ExpectedCut: proofCut}, func(s local.AuthoritySnapshot) (local.AuthorityChange, error) {
			current, err := e.decodeClaims(s)
			if err != nil {
				return local.AuthorityChange{}, err
			}
			for index := range current.Claims {
				candidate := &current.Claims[index]
				if candidate.ID != claim.ID {
					continue
				}
				if candidate.Generation != claim.Generation || candidate.RunID != claim.RunID || !candidate.active() {
					return local.AuthorityChange{}, fault("claim_generation_conflict", "claim changed before the release fence committed")
				}
				candidate.Status = "releasing"
				data, err := canonicalState(current)
				return local.AuthorityChange{Data: data, Result: json.RawMessage(`{"status":"releasing"}`)}, err
			}
			return local.AuthorityChange{}, local.ErrNotFound
		})
		if err != nil {
			return WorktreeClaim{}, err
		}
		if result.Receipt.Rejection != nil {
			return WorktreeClaim{}, result.Receipt.Rejection
		}
		claim, err = e.claim(ctx, claim.ID)
		if err != nil {
			return WorktreeClaim{}, err
		}
	}
	if claim.Status != "releasing" || claim.Generation != request.Generation {
		return WorktreeClaim{}, fault("claim_generation_conflict", "claim no longer owns this cleanup")
	}
	if err := e.removeWorktree(ctx, claim); err != nil {
		return WorktreeClaim{}, err
	}
	if err := ownership.forget(candidate); err != nil {
		return WorktreeClaim{}, err
	}
	observed := e.clock.now()
	var released WorktreeClaim
	result, err := e.Store.ApplyAuthority(ctx, local.AuthorityCommand{ID: derivedID("command", request.CommandID, "release-complete"), Actor: e.owner, Key: AuthorityClaimsKey, Payload: payload}, func(s local.AuthoritySnapshot) (local.AuthorityChange, error) {
		record, err := e.decodeClaims(s)
		if err != nil {
			return local.AuthorityChange{}, err
		}
		found := false
		for i := range record.Claims {
			current := &record.Claims[i]
			if current.ID != claim.ID {
				continue
			}
			if current.Generation != claim.Generation || current.RunID != claim.RunID || current.Status != "releasing" {
				return local.AuthorityChange{}, local.Reject("claim_generation_conflict", "claim changed before the release committed")
			}
			current.Status, current.Released = "released", &observed
			released, found = *current, true
		}
		if !found {
			return local.AuthorityChange{}, local.Reject("not_found", "claim not found")
		}
		data, err := canonicalState(record)
		if err != nil {
			return local.AuthorityChange{}, err
		}
		return local.AuthorityChange{Data: data, Result: json.RawMessage(`{"status":"released"}`)}, nil
	})
	if err != nil {
		return WorktreeClaim{}, err
	}
	if result.Receipt.Rejection != nil {
		return WorktreeClaim{}, result.Receipt.Rejection
	}
	if result.Duplicate {
		return e.claim(ctx, claim.ID)
	}
	return released, nil
}

// repositoryIdentity resolves what git itself considers the repository, and
// refuses one that overlaps the authority project root: an assisted session
// must not be able to change the state it is being controlled by.
func (e *Engine) repositoryIdentity(ctx context.Context, path string) (RepositoryIdentity, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return RepositoryIdentity{}, err
	}
	absolute, err = filepath.EvalSymlinks(absolute)
	if err != nil {
		return RepositoryIdentity{}, err
	}
	toplevel, err := e.git(ctx, absolute, "rev-parse", "--show-toplevel")
	if err != nil {
		return RepositoryIdentity{}, fmt.Errorf("not a git repository: %w", err)
	}
	common, err := e.git(ctx, absolute, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return RepositoryIdentity{}, err
	}
	toplevel, err = filepath.EvalSymlinks(toplevel)
	if err != nil {
		return RepositoryIdentity{}, err
	}
	if overlaps(filepath.ToSlash(toplevel), filepath.ToSlash(e.Root)) {
		return RepositoryIdentity{}, fault("unsafe_repository", "a claimed repository cannot overlap the authority project root")
	}
	return RepositoryIdentity{CommonDir: common, Toplevel: toplevel}, nil
}

func (e *Engine) resolveCommit(ctx context.Context, toplevel, ref string) (string, error) {
	if strings.HasPrefix(ref, "-") || strings.ContainsAny(ref, " \t\r\n\x00") {
		return "", errors.New("invalid base reference")
	}
	commit, err := e.git(ctx, toplevel, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("base reference does not resolve to a commit: %w", err)
	}
	if !commitPattern.MatchString(commit) {
		return "", errors.New("git returned an unexpected commit identity")
	}
	return commit, nil
}

func (e *Engine) createWorktree(ctx context.Context, claim WorktreeClaim) (uint64, uint64, error) {
	target := filepath.Join(e.Root, filepath.FromSlash(claim.Path))
	if err := os.MkdirAll(filepath.Join(e.Root, filepath.FromSlash(ClaimRoot)), 0700); err != nil {
		return 0, 0, err
	}
	if _, err := os.Lstat(target); err == nil {
		return 0, 0, errors.New("claim path already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, 0, err
	}
	if _, err := e.git(ctx, claim.Repository.Toplevel, "worktree", "add", "--detach", "--end-of-options", target, claim.BaseCommit); err != nil {
		return 0, 0, err
	}
	// The branch is created from the checked-out base commit, so the claim owns
	// a named ref instead of leaving the session on a detached HEAD.
	if _, err := e.git(ctx, target, "switch", "--create", claim.Branch); err != nil {
		return 0, 0, err
	}
	info, err := os.Lstat(target)
	if err != nil {
		return 0, 0, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() {
		return 0, 0, local.ErrUnsafePath
	}
	return uint64(stat.Dev), stat.Ino, nil
}

func (e *Engine) checkCleanCheckout(ctx context.Context, repository RepositoryIdentity) (uint64, uint64, error) {
	status, err := e.git(ctx, repository.Toplevel, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return 0, 0, err
	}
	if status != "" {
		return 0, 0, local.Reject("checkout_dirty", "checkout mode requires a clean repository")
	}
	info, err := os.Lstat(repository.Toplevel)
	if err != nil {
		return 0, 0, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() {
		return 0, 0, local.ErrUnsafePath
	}
	return uint64(stat.Dev), stat.Ino, nil
}

// removeWorktree deletes only the recorded directory identity. An absent one is
// already clean; a replaced one is refused, because removing it would delete
// something this claim never created.
func (e *Engine) removeWorktree(ctx context.Context, claim WorktreeClaim) error {
	if claim.Naming != nil {
		return e.removeNamedWorktree(ctx, claim)
	}
	if claimMode(claim) == "checkout" {
		return nil
	}
	target := filepath.Join(e.Root, filepath.FromSlash(claim.Path))
	info, err := os.Lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		_, _ = e.git(ctx, claim.Repository.Toplevel, "worktree", "prune")
		return nil
	}
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() {
		return local.ErrUnsafePath
	}
	// The inode identifies the directory; the device number does not. A volume
	// is renumbered across boots on APFS, so comparing it condemned the right
	// directory after a restart and locked the repository for good — the
	// documented way out, claim release, ran this same check and was refused by
	// it. The device stays recorded as evidence and is reported when it differs,
	// but replacement is what this guard is for, and a replaced directory has a
	// new inode.
	if claim.Inode == 0 || stat.Ino != claim.Inode {
		return fault("claim_identity_conflict", "the directory at "+claim.Path+" is not the one this claim created: its inode differs from the recorded one, so removing it would delete something this claim never made. Move or delete it yourself, then claim release --id "+claim.ID+" --generation N ends the claim")
	}
	// The second --force overrides a worktree lock. A tool that manages the
	// owner's repository locks every worktree it sees, this claim's included,
	// seconds after it appears; the directory was verified above to be the
	// one this claim created, so the lock protects nothing of the tool's.
	// Without the override the claim stayed releasing and every later start of
	// the repository was refused with a plain error naming neither the claim
	// nor git's reason.
	if _, err := e.git(ctx, claim.Repository.Toplevel, "worktree", "remove", "--force", "--force", "--end-of-options", target); err != nil {
		return fault("claim_worktree_removal_failed", "git could not remove the worktree of claim "+claim.ID+" at "+claim.Path+": "+strings.TrimPrefix(err.Error(), "git worktree: ")+". The directory is the claim's own; remove it and prune with git worktree prune yourself, then claim release --id "+claim.ID+" --generation N ends the claim")
	}
	if _, err := os.Lstat(target); err == nil {
		return fault("claim_worktree_removal_failed", "git removed nothing at "+claim.Path+" for claim "+claim.ID+"; remove the directory yourself, then claim release --id "+claim.ID+" --generation N ends the claim")
	}
	_, _ = e.git(ctx, claim.Repository.Toplevel, "branch", "--delete", "--force", "--end-of-options", claim.Branch)
	return nil
}

func claimMode(claim WorktreeClaim) string {
	if claim.Mode == "" {
		return "worktree"
	}
	return claim.Mode
}

// ClaimWorkspacePath is where a claim's working copy actually is. The record
// keeps a path relative to the authority, which beside repository.toplevel
// reads as relative to the repository: a caller that joined the two looked in
// the wrong place. A caller that needs to open the tree asks for this.
func (e *Engine) ClaimWorkspacePath(claim WorktreeClaim) (string, error) {
	return e.claimWorkspacePath(claim)
}

func (e *Engine) claimWorkspacePath(claim WorktreeClaim) (string, error) {
	if claimMode(claim) == "checkout" {
		if !filepath.IsAbs(claim.Path) || claim.Path != claim.Repository.Toplevel {
			return "", local.ErrIntegrity
		}
		return claim.Path, nil
	}
	if filepath.IsAbs(claim.Path) || !strings.HasPrefix(claim.Path, ClaimRoot+"/") {
		return "", local.ErrIntegrity
	}
	return filepath.Join(e.Root, filepath.FromSlash(claim.Path)), nil
}

// git runs one typed argv with no shell, no inherited environment beyond what
// git needs, and a bounded deadline. Task text never reaches this call.
func (e *Engine) git(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	if len(args) > 0 && args[0] == "worktree" {
		lock, err := e.gitWorktreeRegistryLock(ctx, dir)
		if err != nil {
			return "", err
		}
		defer lock.Close()
	}
	command := exec.CommandContext(ctx, "git", args...)
	command.Dir = dir
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0"}
	output, err := command.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(exit.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}

// Git exposes a worktree registration before its commondir is complete.
// Protect only registry commands; claims and work in separate trees stay concurrent.
func (e *Engine) gitWorktreeRegistryLock(ctx context.Context, dir string) (*os.File, error) {
	purity.Guard("git worktree registry lock")
	common, err := e.git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	return gitResourceLock(ctx, common, "prifly-worktrees.lock")
}

func gitResourceLock(ctx context.Context, common, name string) (*os.File, error) {
	file, err := os.OpenFile(filepath.Join(common, name), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = local.ErrUnsafePath
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	for {
		if err = ctx.Err(); err != nil {
			break
		}
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(driverLockRetryEvery):
		}
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// claimPresence reports whether the owner is still presumed present. An expired
// lease yields "suspected", never "free": ownership is settled by evidence, not
// by a clock running out.
func claimPresence(claim WorktreeClaim, obs Observation) string {
	if !claim.active() {
		return "released"
	}
	if claim.LeaseUntil == "" {
		return "present"
	}
	due, err := time.Parse(time.RFC3339Nano, claim.LeaseUntil)
	now, nowErr := time.Parse(time.RFC3339Nano, obs.UTC)
	if err != nil || nowErr != nil || now.Before(due) {
		return "present"
	}
	return "suspected"
}

type ClaimHeartbeatRequest struct {
	CommandID  string
	ClaimID    string
	Generation int64
}

// HeartbeatClaim extends a lease for the owning actor. An owner drives its Run
// with short commands, each a new process with its own clock session, so the
// right to extend belongs to the actor; a stranger still cannot keep it alive.
func (e *Engine) HeartbeatClaim(ctx context.Context, c ClaimHeartbeatRequest) (WorktreeClaim, error) {
	if e.ReadOnly {
		return WorktreeClaim{}, local.ErrReadOnly
	}
	if c.CommandID == "" || c.ClaimID == "" || c.Generation < 1 {
		return WorktreeClaim{}, errors.New("explicit command, claim and generation required")
	}
	payload, err := canonical(map[string]any{"operation": "worktree.heartbeat", "claim_id": c.ClaimID, "generation": c.Generation})
	if err != nil {
		return WorktreeClaim{}, err
	}
	var beaten WorktreeClaim
	result, err := e.Store.ApplyAuthority(ctx, local.AuthorityCommand{ID: c.CommandID, Actor: e.owner, Key: AuthorityClaimsKey, Payload: payload}, func(s local.AuthoritySnapshot) (local.AuthorityChange, error) {
		record, err := e.decodeClaims(s)
		if err != nil {
			return local.AuthorityChange{}, err
		}
		for i := range record.Claims {
			claim := &record.Claims[i]
			if claim.ID != c.ClaimID {
				continue
			}
			if claim.Generation != c.Generation || !claim.active() || claim.Status == "releasing" {
				return local.AuthorityChange{}, local.Reject("claim_generation_conflict", "a newer generation owns this path")
			}
			if claim.Actor != e.owner {
				return local.AuthorityChange{}, local.Reject("claim_owner_conflict", "only the claim's own actor extends its lease; re-run claim heartbeat as the actor claim list names for it")
			}
			obs := e.clock.now()
			now, err := time.Parse(time.RFC3339Nano, obs.UTC)
			if err != nil {
				return local.AuthorityChange{}, local.ErrIntegrity
			}
			claim.Heartbeat, claim.LeaseUntil = &obs, now.Add(claimLease).Format(time.RFC3339Nano)
			beaten = *claim
			data, err := canonicalState(record)
			if err != nil {
				return local.AuthorityChange{}, err
			}
			return local.AuthorityChange{Data: data, Result: json.RawMessage(`{"lease":"extended"}`)}, nil
		}
		return local.AuthorityChange{}, local.Reject("not_found", "claim not found")
	})
	if err != nil {
		return WorktreeClaim{}, err
	}
	if result.Receipt.Rejection != nil {
		return WorktreeClaim{}, result.Receipt.Rejection
	}
	return beaten, nil
}

// ClaimView is the reference CLI projection of the recorded claims.
func ClaimView(record ClaimRecord) map[string]any {
	claims := make([]WorktreeClaim, len(record.Claims))
	copy(claims, record.Claims)
	sort.Slice(claims, func(i, j int) bool { return claims[i].ID < claims[j].ID })
	version := "foundation-claims/2"
	if record.SchemaVersion == NamedAuthorityClaimsVersion {
		version = "foundation-claims/3"
	}
	if record.SchemaVersion == SnapshotAuthorityClaimsVersion {
		version = "foundation-claims/4"
	}
	return map[string]any{"schema_version": version, "claims": claims}
}
