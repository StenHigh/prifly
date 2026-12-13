package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/local"
)

type mutation func(*Run, local.Snapshot, Observation) (local.Change, error)

func (e *Engine) load(ctx context.Context, id string) (Run, local.ReadView, error) {
	v, err := e.Store.Read(ctx, id, 0, 1)
	if err != nil {
		return Run{}, v, err
	}
	r, err := e.decodeSnapshot(v.Snapshot)
	return r, v, err
}

// liveRun is the current control observation for an executing process. An
// observation needs neither the event cursor nor an older journal snapshot.
func (e *Engine) liveRun(ctx context.Context, id string) (Run, error) {
	snapshot, err := e.Store.CurrentSnapshot(ctx, id)
	if err != nil {
		return Run{}, err
	}
	return e.decodeSnapshot(snapshot)
}

func (e *Engine) decodeSnapshot(snapshot local.Snapshot) (Run, error) {
	var r Run
	if err := decodeState(snapshot.Data, &r); err != nil {
		return r, err
	}
	if !supportedRun(r) || r.AuthorityID != e.Installation.ID || r.ProjectID != e.Config.ID {
		return r, errors.New("unsupported or foreign run manifest")
	}
	if err := invocationInvariant(r); err != nil {
		return r, err
	}
	if err := contextPinnedInvariant(r); err != nil {
		return r, err
	}
	if err := acceptanceInvariant(r); err != nil {
		return r, err
	}
	return r, nil
}

func invariant(r Run) error {
	if r.ID == "" || !supportedRun(r) {
		return errors.New("run identity and profile are required")
	}
	if r.terminal() && (len(r.Active) != 0 || r.ActiveCheckID != "" || r.PendingAcceptance != nil || r.HasUnresolvedEffects) {
		return errors.New("terminal invariant: active or unresolved obligations")
	}
	if r.Status == "completed" && r.Outcome == nil {
		return errors.New("completed run lacks outcome")
	}
	if r.Status != "completed" && r.Outcome != nil {
		return errors.New("non-completed run has outcome")
	}
	for _, id := range r.Active {
		a, ok := r.Attempts[id]
		if !ok || a.Settled != nil {
			return errors.New("invalid active attempt set")
		}
	}
	// A Run runs no more at once than it declared. The foundation profile
	// declares one; Core may declare more, and the number is read from the
	// pinned workflow rather than assumed.
	simultaneous, err := r.declaredParallelism()
	if err != nil {
		return err
	}
	if r.executingAttempts() > simultaneous {
		return errors.New("declared simultaneity exceeded")
	}
	if err := contextPinnedInvariant(r); err != nil {
		return err
	}
	if err := acceptanceInvariant(r); err != nil {
		return err
	}
	if err := artifactPublicationInvariant(r); err != nil {
		return err
	}
	if err := artifactClosureInvariant(r); err != nil {
		return err
	}
	if err := actionIntentInvariant(r); err != nil {
		return err
	}
	if err := forkProvenanceInvariant(r); err != nil {
		return err
	}
	return invocationInvariant(r)
}

func (e *Engine) apply(ctx context.Context, actor, id, runID, eventType string, payload any, expected *int64, mode local.CommandMode, fn mutation) (local.ApplyResult, error) {
	return e.applyControlled(ctx, nil, actor, id, runID, eventType, payload, expected, mode, fn)
}

// applyControlled pins a command that grants new work to the authority control
// version its caller checked. Only admissions carry a pin: a stop committed in
// the meantime rejects them instead of being overtaken.
// applyPackageAdmission fences native nested work with the same package facts
// that admit an executor. Revocation between review and commit cannot create
// a child invocation under a stale binding.
func (e *Engine) applyPackageAdmission(ctx context.Context, run Run, actor, id, runID, eventType string, payload any, expected *int64, mode local.CommandMode, fn mutation) (local.ApplyResult, error) {
	control, blocked, err := e.admissionGate(ctx)
	if err != nil {
		return local.ApplyResult{}, err
	}
	pin, packageBlocked, err := e.revokedPin(ctx, run)
	if err != nil {
		return local.ApplyResult{}, err
	}
	if blocked != nil {
		return local.ApplyResult{}, blocked
	}
	if packageBlocked != nil {
		return local.ApplyResult{}, packageBlocked
	}
	pins := []local.ControlPin{}
	if pin != nil {
		pins = append(pins, *pin)
	}
	return e.applyControlledWithPins(ctx, control, pins, actor, id, runID, eventType, payload, expected, mode, fn)
}

func (e *Engine) applyControlled(ctx context.Context, control *local.ControlPin, actor, id, runID, eventType string, payload any, expected *int64, mode local.CommandMode, fn mutation) (local.ApplyResult, error) {
	return e.applyControlledWithPins(ctx, control, nil, actor, id, runID, eventType, payload, expected, mode, fn)
}

func (e *Engine) applyControlledWithPins(ctx context.Context, control *local.ControlPin, pins []local.ControlPin, actor, id, runID, eventType string, payload any, expected *int64, mode local.CommandMode, fn mutation) (local.ApplyResult, error) {
	return e.applyControlledWithControlMutation(ctx, control, pins, nil, actor, id, runID, eventType, payload, expected, mode, fn)
}

// applyControlledWithControlMutation is the narrow coupled path for an
// admission that changes both its Run ledger and the pinned authority control.
// The authority reducer is internal code; its result is committed only after
// the Run reducer accepted in the same SQLite transaction.
func (e *Engine) applyControlledWithControlMutation(ctx context.Context, control *local.ControlPin, pins []local.ControlPin, controlMutation func(local.AuthoritySnapshot, Observation) (json.RawMessage, error), actor, id, runID, eventType string, payload any, expected *int64, mode local.CommandMode, fn mutation) (local.ApplyResult, error) {
	return e.applyControlledWithSourcePin(ctx, control, pins, nil, controlMutation, actor, id, runID, eventType, payload, expected, mode, fn)
}

func (e *Engine) applyControlledWithSourcePin(ctx context.Context, control *local.ControlPin, pins []local.ControlPin, source *local.RunPin, controlMutation func(local.AuthoritySnapshot, Observation) (json.RawMessage, error), actor, id, runID, eventType string, payload any, expected *int64, mode local.CommandMode, fn mutation) (local.ApplyResult, error) {
	return e.applyWithAuthorityGuards(ctx, control, pins, source, controlMutation, nil, actor, id, runID, eventType, payload, expected, mode, fn)
}

func (e *Engine) applyWithAuthorityGuards(ctx context.Context, control *local.ControlPin, pins []local.ControlPin, source *local.RunPin, controlMutation func(local.AuthoritySnapshot, Observation) (json.RawMessage, error), authorityGuards []local.AuthorityGuard, actor, id, runID, eventType string, payload any, expected *int64, mode local.CommandMode, fn mutation) (local.ApplyResult, error) {
	return e.applyWithReadCut(ctx, nil, control, pins, source, controlMutation, authorityGuards, actor, id, runID, eventType, payload, expected, mode, fn)
}

func (e *Engine) applyWithReadCut(ctx context.Context, expectedCut *int64, control *local.ControlPin, pins []local.ControlPin, source *local.RunPin, controlMutation func(local.AuthoritySnapshot, Observation) (json.RawMessage, error), authorityGuards []local.AuthorityGuard, actor, id, runID, eventType string, payload any, expected *int64, mode local.CommandMode, fn mutation, authorityMutations ...local.AuthorityMutation) (local.ApplyResult, error) {
	if e.ReadOnly {
		return local.ApplyResult{}, local.ErrReadOnly
	}
	if id == "" {
		return local.ApplyResult{}, errors.New("command_id required")
	}
	commandBytes, err := canonical(map[string]any{"operation": eventType, "payload": payload})
	if err != nil {
		return local.ApplyResult{}, err
	}
	started := time.Now()
	var observed Observation
	if binding, ok := ctx.Value(epicDriveKey{}).(EpicRunBinding); ok && epicDriveGrantsWork(eventType, payload) {
		resumeVersion, _ := ctx.Value(epicResumeVersionKey{}).(int64)
		authorityGuards = append(authorityGuards, e.epicDriveGuard(binding, runID, resumeVersion))
	}
	command := local.Command{ID: id, Actor: actor, RunID: runID, Payload: commandBytes, ExpectedVersion: expected, Mode: mode, Control: control, Pins: pins, SourceRun: source, ExpectedCut: expectedCut, AuthorityGuards: authorityGuards, Samples: e.commandTelemetry(id, runID, started)}
	command.AuthorityMutations = authorityMutations
	command.RetryAdmissionObservation = eventType == "run.created" && ctx.Value(namedAdmissionObservationKey{}) == true
	if controlMutation != nil {
		command.ControlMutation = func(snapshot local.AuthoritySnapshot) (json.RawMessage, error) {
			return controlMutation(snapshot, observed)
		}
	}
	result, err := e.Store.Apply(ctx, command, func(s local.Snapshot) (local.Change, error) {
		observed = e.clock.now()
		var r Run
		if len(s.Data) > 0 {
			if err := decodeState(s.Data, &r); err != nil {
				return local.Change{}, err
			}
			if !supportedRun(r) || r.AuthorityID != e.Installation.ID || r.ProjectID != e.Config.ID {
				return local.Change{}, local.Reject("incompatible_run", "unsupported or foreign run")
			}
			if err := invocationInvariant(r); err != nil {
				return local.Change{}, err
			}
			if err := contextPinnedInvariant(r); err != nil {
				return local.Change{}, err
			}
			if err := acceptanceInvariant(r); err != nil {
				return local.Change{}, err
			}
		} else if eventType != "run.created" {
			return local.Change{}, local.Reject("not_found", "run not found")
		}
		var queueBefore *QueueTaskBinding
		if r.QueueTask != nil {
			copy := *r.QueueTask
			queueBefore = &copy
		}
		var migrationBefore *SchemaMigrationBinding
		if r.SchemaMigration != nil {
			copy := *r.SchemaMigration
			copy.Selections = append([]SchemaMigrationSelection{}, copy.Selections...)
			migrationBefore = &copy
		}
		queueRequestBefore := append([]byte(nil), r.QueueRequestBytes...)
		before := states(r)
		previousAcceptance := ""
		if r.PendingAcceptance != nil {
			previousAcceptance = r.PendingAcceptance.ID
		}
		profile, stateVersion := r.Profile, r.SchemaVersion
		diagnosticStart := len(r.Diagnostics)
		change, err := fn(&r, s, observed)
		if err != nil {
			return local.Change{}, err
		}
		if err := schemaMigrationDefinitionsInvariant(r); err != nil {
			return local.Change{}, err
		}
		if err := schemaMigrationBindingInvariant(r); err != nil {
			return local.Change{}, err
		}
		if err := queueBindingInvariant(r); err != nil {
			return local.Change{}, err
		}
		if len(s.Data) != 0 && !reflect.DeepEqual(migrationBefore, r.SchemaMigration) {
			return local.Change{}, local.ErrIntegrity
		}
		if len(s.Data) != 0 && (!reflect.DeepEqual(queueBefore, r.QueueTask) || !bytes.Equal(queueRequestBefore, r.QueueRequestBytes)) {
			return local.Change{}, local.ErrIntegrity
		}
		if len(s.Data) != 0 && (r.Profile != profile || r.SchemaVersion != stateVersion) {
			return local.Change{}, local.Reject("incompatible_run", "pinned profile and state contract cannot change")
		}
		change.RequireStorageBudget = change.RequireStorageBudget || eventType == "step.publication" || eventType == "run.created" || eventType == "attempt.admitted"
		if change.ReceiptOnly {
			return change, nil
		}
		// A Run that has settled will never ask for admission again, so holding
		// its place in the queue only blocks whoever is behind it. Set here
		// rather than at each settling site: terminal status is reached from
		// cancellation, completion and failure alike, and one of them would have
		// been forgotten.
		change.LeaveAdmissionQueue = change.LeaveAdmissionQueue || r.terminal()
		if err := r.syncInvocationState(); err != nil {
			return local.Change{}, err
		}
		failureEvents, err := e.interruptTerminalPublicationFailures(&r, observed)
		if err != nil {
			return local.Change{}, err
		}
		if len(failureEvents) != 0 {
			change.RequireStorageBudget = true
			change.Events = append(change.Events, failureEvents...)
			if err := r.syncInvocationState(); err != nil {
				return local.Change{}, err
			}
		}
		after := states(r)
		keys := make([]string, 0, len(after))
		for key := range after {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		// A Run's state changes are journal facts, not state that a Run carries
		// forward: keeping them in the snapshot meant every version, and every
		// event that records one, repeated the whole history so far. They are
		// recorded once here and read back from the journal.
		transitions := []StateChange{}
		for _, key := range keys {
			if before[key] != after[key] {
				parts := strings.SplitN(key, "|", 2)
				transitions = append(transitions, StateChange{parts[0], parts[1], before[key], after[key], observed})
			}
		}
		r.LastObserved = observed
		if err := invariant(r); err != nil {
			return local.Change{}, err
		}
		change.Data, err = canonicalState(r)
		if err != nil {
			return local.Change{}, err
		}
		if change.RequireStorageBudget && len(change.Data) > 8<<20 {
			return local.Change{}, local.Reject("state_budget_exhausted", "control and settlement reserve is protected")
		}
		if len(change.Events) == 0 && (eventType != "diagnostic.recorded" || len(r.Diagnostics) == diagnosticStart) {
			data, _ := canonical(map[string]any{"observation": observed, "status": r.Status})
			change.Events = []local.EventInput{{Type: eventType, Version: 1, Data: data}}
		}
		if len(transitions) != 0 {
			data, err := canonical(map[string]any{"transitions": transitions, "observation": observed})
			if err != nil {
				return local.Change{}, err
			}
			change.Events = append(change.Events, local.EventInput{Type: "state.changed", Version: local.EventVersion, Data: data})
		}
		if r.PendingAcceptance != nil && r.PendingAcceptance.ID != previousAcceptance {
			event, err := acceptancePreparedEvent(r.PendingAcceptance)
			if err != nil {
				return local.Change{}, err
			}
			if eventType == "acceptance.prepared" {
				change.Events = []local.EventInput{event}
			} else {
				change.Events = append(change.Events, event)
			}
		}
		if isInvocationState(r.SchemaVersion) {
			// Every terminal invocation has one explicit lifecycle fact, including
			// failures settled by a worker/choice rather than a finish stage.
			ids := make([]string, 0, len(r.Invocations))
			for id := range r.Invocations {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			for _, id := range ids {
				inv := r.Invocations[id]
				if !invocationTerminal(inv.Status) || before["invocation|"+id] == inv.Status {
					continue
				}
				present := false
				for _, event := range change.Events {
					if event.Type != "invocation.finished" && event.Type != "run.finished" {
						continue
					}
					var fact struct {
						InvocationID string `json:"workflow_invocation_id"`
					}
					if err := json.Unmarshal(event.Data, &fact); err != nil {
						return local.Change{}, err
					}
					present = present || fact.InvocationID == id
				}
				if !present {
					event, err := invocationFinishedEvent(inv, r.RootInvocationID, observed)
					if err != nil {
						return local.Change{}, err
					}
					change.Events = append(change.Events, event)
				}
			}
		}
		diagnosticIDs := []string{}
		for _, d := range r.Diagnostics[diagnosticStart:] {
			diagnosticIDs = append(diagnosticIDs, d.ID)
			data, err := canonical(map[string]any{"diagnostic_id": d.ID, "attempt_id": d.AttemptID, "code": d.Code, "origin": d.Origin, "severity": d.Severity, "cause_refs": d.CauseRefs, "observation": d.Observed})
			if err != nil {
				return local.Change{}, err
			}
			change.Events = append(change.Events, local.EventInput{Type: "diagnostic.recorded", Version: 1, Data: data})
		}
		if change.Result == nil {
			change.Result, _ = canonical(map[string]any{"run_id": r.ID, "status": r.Status, "diagnostic_ids": diagnosticIDs})
		}
		return change, nil
	})
	e.recordCommand(id, runID, started, result, err)
	if err != nil {
		return result, err
	}
	if result.Receipt.Rejection != nil {
		return result, result.Receipt.Rejection
	}
	return result, nil
}

// maxRecordedTransitions bounds how much recorded history one read restores.
// A Run with more changes than this is read up to the bound and says so: the
// read stopping here is not the Run having no more history, and timing must not
// report the second when it measured the first. A var, so a test can reach the
// bound without writing sixty-five thousand transitions.
var maxRecordedTransitions = 1 << 16

// hydrateTransitions restores a Run's recorded state changes from the journal.
// A Run written before this build keeps them in its snapshot, a Run written now
// keeps them as events, and one that spans both is the two in order. It reads up
// to one exact point of the journal: the bound is the caller's cut, because a
// view or a report that named a cut and then mixed in transitions committed
// after it contradicted itself, and the contradiction was invisible because both
// numbers looked plausible.
func (e *Engine) hydrateTransitions(ctx context.Context, r *Run, through int64) error {
	after := int64(0)
	r.TransitionsPartial = false
	for {
		events, more, err := e.Store.ReadEventsOfType(ctx, r.ID, "state.changed", after, through, 500)
		if err != nil {
			return err
		}
		for index, event := range events {
			var recorded struct {
				Transitions []StateChange `json:"transitions"`
				Observation Observation   `json:"observation"`
			}
			if err := decode(event.Data, &recorded); err != nil {
				return err
			}
			r.Transitions = append(r.Transitions, recorded.Transitions...)
			after = event.Seq
			if len(r.Transitions) < maxRecordedTransitions {
				continue
			}
			// The bound was checked only between pages, so one page of five
			// hundred events overshot it by as much as it liked and the bound
			// bounded nothing. Stopping inside the page means saying whether
			// anything was actually left behind: landing exactly on the bound
			// with nothing further to read is a complete history.
			unread := len(r.Transitions) > maxRecordedTransitions || index+1 < len(events) || more
			r.Transitions = r.Transitions[:maxRecordedTransitions]
			r.TransitionsPartial = unread
			return nil
		}
		if !more {
			return nil
		}
	}
}

func (e *Engine) View(ctx context.Context, id string) (RunView, error) {
	r, read, err := e.load(ctx, id)
	if err != nil {
		return RunView{}, err
	}
	if err := e.hydrateTransitions(ctx, &r, read.Snapshot.EventSeq); err != nil {
		return RunView{}, err
	}
	asOf, live := e.clock.now(), e.driverLiveFor(id)
	timing := Timing(r, asOf, live)
	// Read before the definitions are stripped below: which output is the
	// checkpoint is written in the sealed plans. Two checkpoints settled at the
	// same moment name none rather than one chosen by guess; the status itself
	// still answers.
	var checkpoint *CheckpointRef
	if isContinuationState(r.SchemaVersion) {
		checkpoint, err = lastCheckpoint(r)
		var rejection *local.Rejection
		if errors.As(err, &rejection) && rejection.Code == "continuation_source_ambiguous" {
			checkpoint, err = nil, nil
		}
		if err != nil {
			return RunView{}, err
		}
	}
	// Views never dump executable arguments, environment, raw definitions or
	// publication credentials. They do carry what a worker reported about its
	// own work: withholding an accepted summary left the owner reading an empty
	// field where the engine held the text, which reads as work that produced
	// nothing. A view is therefore the owner's to read, not a document to
	// forward wholesale: the reported text is worker-authored and unvetted.
	// What each step declared it may change is read from the sealed
	// definitions, so before they are stripped. It travels beside the view,
	// not in it: the published read contracts are fixed by the Run's state.
	stepEffects := r.StepEffects()
	r.Definitions = nil
	r.ContextResources = nil
	r.Executors = nil
	r.Workflow = nil
	for _, a := range r.Attempts {
		a.TokenHash = ""
		a.Envelope = nil
		a.Candidate = nil
	}
	for _, check := range r.CheckExecutions {
		check.TokenHash = ""
	}
	version := readVersionFor(r.SchemaVersion, r.Profile)
	view := RunView{SchemaVersion: version, RunVersion: read.Snapshot.Version, EventSequence: read.Snapshot.EventSeq, Cut: read.Cut, AsOf: asOf, DriverLive: live, Run: r, Timing: timing}
	if isMaterializedState(r.SchemaVersion) {
		view.Failure = runFailure(r)
	}
	view.Checkpoint = checkpoint
	view.StepEffects = stepEffects
	return view, nil
}
func (e *Engine) Events(ctx context.Context, id string, after int64, limit int) (local.ReadView, error) {
	return e.EventsAt(ctx, id, -1, after, limit)
}

func (e *Engine) EventsAt(ctx context.Context, id string, cut, after int64, limit int) (local.ReadView, error) {
	if _, err := e.readAccess(ctx); err != nil {
		return local.ReadView{}, err
	}
	v, err := e.Store.ReadAt(ctx, id, cut, after, limit)
	if err != nil {
		return v, err
	}
	// StateAfter is replay material, not an ordinary diagnostic payload.
	v.Snapshot.Data = nil
	for i := range v.Events {
		v.Events[i].StateAfter = nil
	}
	return v, nil
}
func (e *Engine) driverLive() bool {
	return e.driverLiveFor("")
}

// driverLiveFor answers whether a driver is live: for one Run, or with runID
// empty, for any Run of this authority. Every driver holds the authority lock
// shared and its own Run's lock exclusively; a driver of an older build held
// the authority lock exclusively with its Run id written into it, and still
// reads as live here.
func (e *Engine) driverLiveFor(runID string) bool {
	authority, err := os.OpenFile(e.authorityLockPath(), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return false
	}
	defer authority.Close()
	if runID == "" {
		// Any holder -- shared by a driver, exclusive by an older one -- is
		// a live driver.
		err = flockWithin(authority, syscall.LOCK_EX, driverProbeGrace)
		if err == nil {
			_ = syscall.Flock(int(authority.Fd()), syscall.LOCK_UN)
		}
		return errors.Is(err, syscall.EWOULDBLOCK)
	}
	if err = flockWithin(authority, syscall.LOCK_SH, driverProbeGrace); errors.Is(err, syscall.EWOULDBLOCK) {
		return driverHolder(authority) == runID
	}
	if err == nil {
		_ = syscall.Flock(int(authority.Fd()), syscall.LOCK_UN)
	}
	run, err := os.OpenFile(e.runLockPath(runID), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return false
	}
	defer run.Close()
	err = flockWithin(run, syscall.LOCK_SH, driverProbeGrace)
	if err == nil {
		_ = syscall.Flock(int(run.Fd()), syscall.LOCK_UN)
	}
	return errors.Is(err, syscall.EWOULDBLOCK)
}

func (e *Engine) authorityLockPath() string {
	return filepath.Join(e.Root, e.Config.Configuration.StateRoot, "driver.lock")
}

// runLockPath is the lock a driver of one Run holds. The name is a digest of
// the Run id, so no id can reach outside the directory.
func (e *Engine) runLockPath(runID string) string {
	return filepath.Join(e.Root, e.Config.Configuration.StateRoot, "drivers", fmt.Sprintf("%x.lock", sha256.Sum256([]byte(runID))))
}

// driverHolder reads the Run whose driver holds the lock. The holder writes its
// id into the same file it locks, so a refused caller can name it without a
// second source of truth; an unreadable or empty file simply leaves it unnamed.
func driverHolder(f *os.File) string {
	b := make([]byte, 256)
	n, err := f.ReadAt(b, 0)
	if err != nil && n == 0 {
		return ""
	}
	return string(b[:n])
}

// driverBusyMessage says what actually blocks the caller. The refusal used to
// carry no message at all, so the reader was sent to doctor and run status,
// neither of which reports on a driver lock -- and it is not the admission
// bound, so raising capacity does not lift it.
func driverBusyMessage(held string) string {
	if held == "" {
		return "a driver is working in this authority, and this operation may not overlap any driver; let the Runs it drives reach a point where they wait (run status --id ID says where each is), then repeat"
	}
	return "a driver for " + held + " is already running it, and one Run has one driver at a time; drivers of other Runs are not held back by it, and capacity set does not change this — let it reach a settled state or a wait, or end it with run cancel --id ID, and run status --id ID says where it is"
}

// driverLockProbeGrace is how long an exclusive lock -- the driver's, or
// maintenance's on the installation -- keeps being asked for before the other
// holder is reported. Every read of a Run asks whether a driver is live by
// taking the lock shared for a moment; a driver that started in that moment was
// refused as driver_already_active although nobody was driving, and a monitor
// polling every 1.5 s made that moment a regular one. A real driver holds the
// lock for the whole Run, far past this window.
//
// driverProbeGrace is the same window for the question "is a driver live",
// kept short because every read of a Run asks it: a child between fork and
// exec carries a released lock for moments, a running driver for the whole
// Run, and each read of a running Run waits the window out.
const (
	driverLockProbeGrace = 250 * time.Millisecond
	driverProbeGrace     = 50 * time.Millisecond
	driverLockRetryEvery = 5 * time.Millisecond
)

func flockExclusive(f *os.File) error { return flockWithGrace(f, syscall.LOCK_EX) }

// flockWithGrace takes a non-blocking lock, asking again for a short window.
// A lock another holder has just released can still be carried for a moment
// by a child process between fork and exec, which holds a copy of every
// descriptor until exec closes it.
func flockWithGrace(f *os.File, mode int) error { return flockWithin(f, mode, driverLockProbeGrace) }

func flockWithin(f *os.File, mode int, grace time.Duration) error {
	deadline := time.Now().Add(grace)
	for {
		err := syscall.Flock(int(f.Fd()), mode|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(driverLockRetryEvery)
	}
}

// driverLease is what a driver holds while it works: the authority lock,
// shared with the drivers of other Runs, and its own Run's lock, which no
// second driver of that Run can take.
type driverLease struct{ files []*os.File }

func (l *driverLease) Close() error {
	var err error
	for index := len(l.files) - 1; index >= 0; index-- {
		err = errors.Join(err, l.files[index].Close())
	}
	return err
}

// driverLock takes what a driver of runID holds. With runID empty it takes the
// authority lock exclusively instead, for what may not overlap any driver:
// releasing a claimed tree a driver may be materializing into.
//
// Until 0.13.71 one lock served every Run, so a program of one Run held back
// every other Run of the project for as long as it ran.
func (e *Engine) driverLock(runID string) (io.Closer, error) {
	authority, err := os.OpenFile(e.authorityLockPath(), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if runID == "" {
		if err := flockExclusive(authority); err != nil {
			authority.Close()
			return nil, wrapFault("driver_already_active", driverBusyMessage(""), err)
		}
		return &driverLease{files: []*os.File{authority}}, nil
	}
	if err := flockWithGrace(authority, syscall.LOCK_SH); err != nil {
		held := driverHolder(authority)
		authority.Close()
		return nil, wrapFault("driver_already_active", driverBusyMessage(held), err)
	}
	if err := os.MkdirAll(filepath.Dir(e.runLockPath(runID)), 0700); err != nil {
		authority.Close()
		return nil, err
	}
	run, err := os.OpenFile(e.runLockPath(runID), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		authority.Close()
		return nil, err
	}
	if err := flockExclusive(run); err != nil {
		run.Close()
		authority.Close()
		return nil, wrapFault("driver_already_active", driverBusyMessage(runID), err)
	}
	return &driverLease{files: []*os.File{authority, run}}, nil
}

// nextKind is pure. A paused run may accept facts, but cannot create another
// activation/admission or finish past its restriction boundary.
func nextKind(r Run) (string, string) {
	if r.terminal() {
		return "terminal", ""
	}
	if r.HasUnresolvedEffects || r.Status == "uncertain" {
		return "uncertain", ""
	}
	if r.ActiveCheckID != "" {
		if check := r.CheckExecutions[r.ActiveCheckID]; check != nil && check.Request.Boundary == "artifact_publication" {
			return "check", r.ActiveCheckID
		}
	}
	if r.PendingArtifactPublication != nil {
		return "publication_checks", r.PendingArtifactPublication.ID
	}
	if r.PendingDecision != nil {
		if target := r.PendingDecision.OwnerTarget; target != nil && !r.cancelRequestedFor(target.InvocationID) {
			return "waiting_decision", r.PendingDecision.DecisionID
		}
		attempt := r.Attempts[r.PendingDecision.AttemptID]
		// A mixed Run does not upgrade a legacy session's waiting contract.
		if attempt != nil && !timedSession(attempt) && r.Activations[attempt.ActivationID] != nil && !r.cancelRequestedFor(r.Activations[attempt.ActivationID].InvocationID) {
			return "waiting_decision", r.PendingDecision.DecisionID
		}
	}
	// An assisted attempt awaiting its host is not work this driver can do:
	// reporting it would stop the driver from handing out the next branch.
	for _, id := range r.Active {
		attempt := r.Attempts[id]
		if attempt == nil {
			return "active", id
		}
		if timedSession(attempt) && (attempt.Session.HostState == sessionWaitingDecision || attempt.Session.HostState == SessionWaitingAdmission) {
			if r.cancelRequestedFor(r.Activations[attempt.ActivationID].InvocationID) {
				return "active", id
			}
			continue
		}
		if attempt.Session != nil && attempt.Session.HostState == SessionAwaiting && attempt.Settled == nil {
			// Awaiting a host is not work this driver can do — unless the scope
			// was asked to stop, in which case closing the handoff is exactly
			// the work, and skipping it would leave the stop unfinished.
			activation := r.Activations[attempt.ActivationID]
			if activation == nil || !r.cancelRequestedFor(activation.InvocationID) {
				continue
			}
		}
		return "active", id
	}
	if r.ActiveCheckID != "" {
		return "check", r.ActiveCheckID
	}
	if scope := r.pendingCancellation(); scope != "" {
		return "cancel", scope
	}
	if pending := r.PendingAcceptance; pending != nil {
		if r.restrictedFor(pending.InvocationID) {
			return "restricted", pending.InvocationID
		}
		if r.admissionsBlockedFor(pending.InvocationID) {
			return "resume_required", pending.InvocationID
		}
		if pending.Status == "pending" || pending.Kind == "step_result" {
			return "acceptance", pending.ID
		}
	}
	if isInvocationState(r.SchemaVersion) {
		invID, stageID := r.readyScope()
		if invID != "" {
			if r.restrictedFor(invID) {
				return "restricted", invID
			}
			if r.admissionsBlockedFor(invID) {
				return "resume_required", invID
			}
			// A live guard is the last thing asked before ordinary work is
			// admitted into its scope, so an observation that has not been
			// acted on cannot be overtaken by the admission it might forbid.
			if guard, _ := r.guardBlock(invID, stageID); guard != "" {
				return "guarded", invID
			}
			return "stage", stageID
		}
		// A saved answer does not outrank ready independent work or its checks.
		// In particular, a stopped/expired claim must not hide a sibling result.
		for _, id := range r.Active {
			a := r.Attempts[id]
			if timedSession(a) && a.Session.HostState == SessionWaitingAdmission {
				invocationID := r.Activations[a.ActivationID].InvocationID
				if r.restrictedFor(invocationID) {
					return "restricted", invocationID
				}
				if r.admissionsBlockedFor(invocationID) {
					return "resume_required", invocationID
				}
				return "session_resume", id
			}
		}
		if child := r.blockedChild(); child != "" {
			if r.PendingDecision != nil {
				return "waiting_decision", r.PendingDecision.DecisionID
			}
			return "blocked_child", child
		}
		if r.PendingDecision != nil {
			return "waiting_decision", r.PendingDecision.DecisionID
		}
		return "idle", ""
	}
	if r.restricted() {
		return "restricted", ""
	}
	if r.ResumeRequired {
		return "resume_required", ""
	}
	if len(r.Ready) == 1 {
		return "stage", r.Ready[0]
	}
	return "idle", ""
}

type NextView struct {
	SchemaVersion   string   `json:"schema_version"`
	RunID           string   `json:"run_id"`
	RunVersion      int64    `json:"run_version"`
	Cut             int64    `json:"cut"`
	Action          string   `json:"action"`
	WorkID          string   `json:"work_id"`
	ReadOnly        bool     `json:"read_only"`
	Admission       bool     `json:"admission"`
	DriverLive      bool     `json:"driver_live"`
	ControlEpoch    int64    `json:"control_epoch"`
	ResumeRequired  bool     `json:"resume_required"`
	SafeNextActions []string `json:"safe_next_actions"`
	InvocationID    string   `json:"workflow_invocation_id,omitempty"`
	StageID         string   `json:"stage_id,omitempty"`
	ReasonCode      string   `json:"reason_code,omitempty"`
	// StageWork is the kind of work the driver would do for a ready stage:
	// an assisted step it would hand to a host, a program it would run to
	// completion inside the call, or a control stage that only moves the
	// graph. Absent when this build cannot tell, which is not the same as
	// control, and absent for every action but a ready stage.
	StageWork string `json:"stage_work,omitempty"`
	// ProgramEnvironment names what the program of a ready program stage will
	// be given. Never a value: a name and, where the owner declared one, the
	// place the value is read from at dispatch. Absent for every other action
	// and for a build that does not carry it.
	ProgramEnvironment *ProgramEnvironmentView `json:"program_environment,omitempty"`
	// Finish is where a Run that reached an outcome stopped. Absent for every
	// other action, and for a Run that stopped without reaching a finish
	// stage: a failed or cancelled Run names what stopped it in the read view
	// instead.
	Finish *RunFinish `json:"finish,omitempty"`
	// ArrivedFrom is the accepted result that led to the current action or to
	// the finish: the stage, the verdict or child outcome it took and its
	// outputs. Absent when this build cannot name one edge.
	ArrivedFrom *NextArrival `json:"arrived_from,omitempty"`
	// Checkpoint is the Run's last accepted checkpoint, where its workflow
	// declares one.
	Checkpoint *CheckpointRef `json:"checkpoint,omitempty"`
	// NextCommand is the prifly command that takes the work of an
	// awaiting_host action: the task waiting for its host. Next 42 only.
	NextCommand string `json:"next_command,omitempty"`
	// Effects is what the step of the current action declares it may change:
	// a ready stage's before it runs, a held attempt's while it runs. Next 42.
	Effects *DeclaredEffect `json:"effects,omitempty"`
	// StepEffects names what every step instance of the Run declared, with its
	// stage, from the sealed definitions. Next 42.
	StepEffects []StepEffect `json:"step_effects,omitempty"`
	// Repeats are the bounded repeats the current action runs inside,
	// outermost first.
	Repeats []RepeatPosition `json:"repeats,omitempty"`
	// Continuations are, for a completed or cancelled Run, the workflows of
	// installed packages that declare they continue it. Empty means no
	// installed package declares one, not that continuing is impossible.
	Continuations *[]flow.Ref `json:"continuations,omitempty"`
}

// RunFinish names the place a Run's graph stopped and, where the sealed plan
// says so without ambiguity, the declared edge that reached it. Both halves
// were held by the authority already — the activation in the state, the edge
// in the plan — and neither was said, so a host ordered activations by hand
// and then opened the workflow source to learn why its Run ended rejected.
type RunFinish struct {
	InvocationID string `json:"workflow_invocation_id"`
	StageID      string `json:"stage_id"`
	// Outcome is what the Run reports, which a recorded waiver may have
	// reduced from the outcome StageID declares.
	Outcome string `json:"outcome"`
	// FromStageID and Verdict name the declared edge into StageID. Verdict is
	// a step stage's accepted verdict or a call stage's child outcome --
	// separate vocabularies, and this carries whichever the naming stage routes
	// by. Both are absent together when this build cannot name one edge: when
	// more than one settled stage declares a route here, or when the stage
	// routes by something else again, such as a repeat's decision. Absent means
	// "not named", never "there was none".
	FromStageID string `json:"from_stage_id,omitempty"`
	Verdict     string `json:"verdict,omitempty"`
}

// runFinish reads the finish of a Run that reached an outcome. The edge is
// resolved by asking the plan's own routing where each settled step's accepted
// verdict goes -- the same function the driver routed with, so this is a second
// reading of one rule rather than a second copy of it.
func runFinish(r Run) *RunFinish {
	if r.Status != "completed" || r.Outcome == nil {
		return nil
	}
	var finish *Activation
	for _, a := range r.Activations {
		if a.Kind == "finish" && a.Status == "completed" && a.InvocationID == r.RootInvocationID {
			finish = a
			break
		}
	}
	if finish == nil {
		return nil
	}
	view := &RunFinish{InvocationID: finish.InvocationID, StageID: finish.StageID, Outcome: *r.Outcome}
	p, err := r.planFor(finish.InvocationID)
	if err != nil || p == nil {
		return view
	}
	for _, a := range r.Activations {
		if a.InvocationID != finish.InvocationID || a.ID == finish.ID {
			continue
		}
		// A step routes by the verdict it settled on; a call routes by the
		// outcome its child reached. Reading only the first named no edge at
		// all on a graph built from child workflows, which is what a real one
		// is: the case this answer exists for.
		taken, next := "", ""
		switch {
		case a.StepID != "":
			step := r.Steps[a.StepID]
			if step == nil || step.Verdict == "" {
				continue
			}
			taken = step.Verdict
			routed, err := p.Next(a.StageID, taken)
			if err != nil {
				continue
			}
			next = routed
		case a.Kind == "call":
			child := r.childForCall(a.ID)
			if child == nil || child.Outcome == nil {
				continue
			}
			taken = *child.Outcome
			routed, err := p.NextOutcome(a.StageID, taken)
			if err != nil {
				continue
			}
			next = routed
		default:
			continue
		}
		if next != finish.StageID {
			continue
		}
		step := &Step{Verdict: taken}
		if view.FromStageID != "" && (view.FromStageID != a.StageID || view.Verdict != step.Verdict) {
			// Two settled stages declare a route here and nothing in the state
			// says which one was taken. Naming either would be a guess.
			view.FromStageID, view.Verdict = "", ""
			return view
		}
		view.FromStageID, view.Verdict = a.StageID, step.Verdict
	}
	return view
}

// ProgramEnvironmentView is the composition of one program's environment, in
// the two halves a reviewer can act on: what is written down in this machine's
// settings, and what is read from somewhere else when the program starts. The
// value of neither half appears here.
type ProgramEnvironmentView struct {
	Names   []string          `json:"names"`
	Sources map[string]string `json:"sources,omitempty"`
}

// Stage work kinds. A host reads these to choose how it calls the driver: a
// program runs inside that call, so a host with a client timeout starts the
// driver in the background for it.
const (
	StageWorkAssistedSession = "assisted_session"
	StageWorkProgram         = "program"
	StageWorkControl         = "control"
)

// stageWork names the work a ready stage holds, from the pinned definition of
// its step rather than from its name. An unreadable plan or an executor this
// build does not know reports nothing: a guess here would send a host to run a
// long program in the foreground, which is the mistake the field exists for.
func (e *Engine) stageWork(r Run, invocationID, stageID string) string {
	if stageID == "" {
		return ""
	}
	p, err := r.planFor(invocationID)
	if err != nil || p == nil {
		return ""
	}
	stage, exists := p.Workflow.Definition.Stages[stageID]
	if !exists {
		return ""
	}
	if stage.Kind != "step" {
		return StageWorkControl
	}
	step, exists := p.Steps[stageID]
	if !exists {
		return ""
	}
	definitions, _, err := Builtins()
	if err != nil {
		return ""
	}
	if isAssistedExecutor(definitions, step.Executor) {
		return StageWorkAssistedSession
	}
	if step.Executor.Operation == "process" {
		return StageWorkProgram
	}
	return ""
}

// programEnvironment answers what the pinned executor of a ready stage would
// hand its program. It reads the sealed configuration of this Run, not the
// machine's current settings: a setting changed after the start does not reach
// a Run that was sealed before it, and this answer is the only place that
// difference becomes visible before the program runs.
func (e *Engine) programEnvironment(r Run, invocationID, stageID string) *ProgramEnvironmentView {
	p, err := r.planFor(invocationID)
	if err != nil || p == nil {
		return nil
	}
	stage, exists := p.Workflow.Definition.Stages[stageID]
	if !exists {
		return nil
	}
	step, exists := p.Steps[stageID]
	if !exists {
		return nil
	}
	executor, exists := r.Executors[executorKey(r, stage.StepRef, step.ID)]
	if !exists {
		return nil
	}
	view := &ProgramEnvironmentView{Names: make([]string, 0, len(executor.Config.Environment)+len(executor.Config.EnvironmentFrom))}
	for name := range executor.Config.Environment {
		view.Names = append(view.Names, name)
	}
	if len(executor.Config.EnvironmentFrom) != 0 {
		view.Sources = make(map[string]string, len(executor.Config.EnvironmentFrom))
	}
	for name, source := range executor.Config.EnvironmentFrom {
		view.Names = append(view.Names, name)
		view.Sources[name] = source.Place()
	}
	slices.Sort(view.Names)
	return view
}

func (e *Engine) Next(ctx context.Context, id string) (NextView, error) {
	r, v, err := e.load(ctx, id)
	if err != nil {
		return NextView{}, err
	}
	kind, work := nextKind(r)
	reason := ""
	var finish *RunFinish
	if a, code := sessionTimingIssue(r, e.clock.now()); a != nil && kind != "terminal" && kind != "uncertain" && !r.cancelRequestedFor(r.Activations[a.ActivationID].InvocationID) {
		kind, work, reason = "session_expired", a.ID, code
	}
	actions := []string{"run.status", "run.events"}
	switch kind {
	case "stage", "acceptance", "publication_checks", "session_resume", "session_expired":
		actions = append(actions, "run.drive", "run.pause", "run.cancel")
	case "restricted":
		actions = append(actions, "run.release", "run.cancel")
	case "guarded":
		// A guarded scope holds no slot and nothing fires by itself. Driving it
		// again is the action that re-reads the facts; cancelling is the other.
		actions = append(actions, "run.drive", "run.cancel")
	case "resume_required":
		actions = append(actions, "run.resume", "run.cancel")
	case "active", "check":
		actions = append(actions, "run.cancel")
	case "cancel":
		// Cancellation is already requested and nothing is left running, so the
		// move that finishes it is the driver stating that. Listing run.cancel
		// here offered a loop that changes nothing: a dependent session spent
		// four commands hunting an exit while `action` already said "cancel"
		// and the one command that settles the Run was absent from the list.
		actions = append(actions, "run.drive")
	case "waiting_decision":
		actions = append(actions, "run.decision.answer", "run.cancel")
	case "blocked_child":
		actions = append(actions, "run.cancel")
	case "terminal":
		// A Run that broke without answering has one move left, and until now
		// the answer that names moves did not name it: a dependent session
		// learned about run reopen from a message instead of from the tool.
		if r.reopenable() {
			actions = append(actions, "run.reopen")
		}
		// Only the states whose next contract declares the field carry it: a
		// Run answering an older contract answers exactly what it always did.
		if next := nextVersionFor(r.SchemaVersion); next == CoreRunFinishNextVersion || handoffNext(next) {
			finish = runFinish(r)
		}
	case "idle":
		// A wait holds no frontier, so the answer is idle -- but a wait whose
		// held event may now be applied, or whose deadline has passed, moves
		// only when the driver looks. Without naming that, a host read idle
		// and left an answered wait unread until it timed out.
		if isWaitState(r.SchemaVersion) {
			if waiting, _ := r.heldForEnteredWait(); waiting != nil || r.dueWait(e.clock.now().UTC) != nil {
				actions = append(actions, "run.drive")
			}
		}
	case "uncertain":
		// An unresolved execution keeps its slot and nothing retries it blindly,
		// so the only move that advances the Run is the owner saying what
		// happened. Offering a diagnostic alone reads as guidance and leads
		// nowhere: run drive answers recovery_required, and the disconnect it
		// names is refused for a timed delivery, so the reader walks a circle.
		actions = append(actions, "run.resolve", "doctor")
	}
	// An attempt awaiting its host is work this driver cannot do, so the action
	// stays what the driver sees. Reading the handoff is still the move, and
	// without it the view looks like a Run with nothing left in it.
	awaiting := ""
	for _, attemptID := range r.Active {
		attempt := r.Attempts[attemptID]
		if attempt != nil && attempt.Session != nil && attempt.Session.HostState == SessionAwaiting && attempt.Settled == nil && kind != "session_expired" {
			actions = append(actions, "session.task")
			awaiting = attemptID
			break
		}
	}
	// idle meant "the driver has nothing to do", and a reader who took it for
	// "nothing to do" stopped with a task waiting for it. From 42 a waiting
	// task is an action of its own; the driver still has nothing, and idle is
	// kept for a Run where nobody waits on anybody.
	nextCommand := ""
	if kind == "idle" && awaiting != "" && nextVersionFor(r.SchemaVersion) == CoreAwaitingHostNextVersion {
		kind, work = "awaiting_host", awaiting
		nextCommand = "session task --run " + id + " --all"
	}
	next := NextView{SchemaVersion: nextVersionFor(r.SchemaVersion), RunID: id, RunVersion: v.Snapshot.Version, Cut: v.Cut, Action: kind, WorkID: work, ReadOnly: true, Admission: false, DriverLive: e.driverLiveFor(id), ControlEpoch: r.ControlEpoch, ResumeRequired: r.ResumeRequired, SafeNextActions: actions, Finish: finish}
	next.ReasonCode = reason
	next.NextCommand = nextCommand
	if reason != "" {
		next.SafeNextActions = append(next.SafeNextActions, "doctor")
	}
	if isInvocationState(r.SchemaVersion) {
		if kind == "stage" {
			next.InvocationID, next.StageID = r.readyScope()
			// What the driver would do here, read before it is asked to do it.
			if isStageWorkState(r.SchemaVersion) {
				next.StageWork = e.stageWork(r, next.InvocationID, next.StageID)
			}
			if next.StageWork == StageWorkProgram {
				next.ProgramEnvironment = e.programEnvironment(r, next.InvocationID, next.StageID)
			}
		}
		if kind == "active" || kind == "session_resume" || kind == "session_expired" || kind == "awaiting_host" {
			next.InvocationID = r.Activations[r.Attempts[work].ActivationID].InvocationID
		}
		if kind == "check" {
			next.InvocationID = r.CheckExecutions[work].Request.InvocationID
		}
		if kind == "acceptance" {
			next.InvocationID = r.PendingAcceptance.InvocationID
			if activation := r.Activations[r.PendingAcceptance.ActivationID]; activation != nil {
				next.StageID = activation.StageID
			}
		}
		if kind == "publication_checks" {
			next.InvocationID = r.Activations[r.PendingArtifactPublication.ActivationID].InvocationID
		}
		if slices.Contains([]string{"cancel", "restricted", "resume_required", "blocked_child", "guarded"}, kind) {
			next.InvocationID = work
		}
		if next.InvocationID != "" {
			next.ResumeRequired = r.admissionsBlockedFor(next.InvocationID) && !r.restrictedFor(next.InvocationID)
		}
	}
	if handoffNext(next.SchemaVersion) {
		if err := e.handOffNext(ctx, r, kind, work, &next); err != nil {
			return NextView{}, err
		}
	}
	if next.SchemaVersion == CoreAwaitingHostNextVersion {
		if err := nameEffects(r, kind, work, &next); err != nil {
			return NextView{}, err
		}
	}
	return next, nil
}

// handoffNext answers whether a next contract carries the handoff 41 added;
// every later one does.
func handoffNext(version string) bool {
	return version == CoreHandoffNextVersion || version == CoreAwaitingHostNextVersion
}

// nameEffects says what each step of the Run declared it may change, and what
// the step of the current action declares: a ready stage's before it runs, a
// held attempt's while it runs. Declarations from the sealed plan, never an
// observation of what a step did.
func nameEffects(r Run, kind, work string, next *NextView) error {
	next.StepEffects = r.StepEffects()
	switch kind {
	case "stage":
		if next.InvocationID == "" || next.StageID == "" {
			return nil
		}
		p, err := r.planFor(next.InvocationID)
		if err != nil {
			return err
		}
		if step, ok := p.Steps[next.StageID]; ok {
			next.Effects = &DeclaredEffect{Class: step.Effects.Class, RetryClass: step.Effects.RetryClass, ExternalWrite: step.ExternalWrite}
		}
	case "active", "session_resume", "session_expired", "awaiting_host":
		if attempt := r.Attempts[work]; attempt != nil {
			if step := r.Steps[attempt.StepID]; step != nil {
				if declared, ok := r.declaredEffect(step.Ref); ok {
					next.Effects = &declared
				}
			}
		}
	}
	return nil
}

// handOffNext says what a fresh executor needs to go on without the history of
// whoever came before: how the Run got to this action, its checkpoint, the
// bounded repeats it is inside and, once it has ended, what continues it.
// Everything is read from what the Run and the installed packages already
// hold; no artifact content is read.
func (e *Engine) handOffNext(ctx context.Context, r Run, kind, work string, next *NextView) error {
	invocationID, stageID := next.InvocationID, next.StageID
	switch kind {
	case "active", "session_resume", "session_expired", "awaiting_host":
		if attempt := r.Attempts[work]; attempt != nil {
			if activation := r.Activations[attempt.ActivationID]; activation != nil {
				stageID = activation.StageID
			}
		}
	case "terminal":
		if next.Finish != nil {
			invocationID, stageID = next.Finish.InvocationID, next.Finish.StageID
		}
	}
	if invocationID != "" && stageID != "" {
		p, err := r.planFor(invocationID)
		if err != nil {
			return err
		}
		next.ArrivedFrom = arrivalAt(r, p, invocationID, stageID)
		repeats, err := repeatsAround(r, invocationID)
		if err != nil {
			return err
		}
		if len(repeats) != 0 {
			next.Repeats = repeats
		}
	}
	if isContinuationState(r.SchemaVersion) {
		checkpoint, err := lastCheckpoint(r)
		var rejection *local.Rejection
		if errors.As(err, &rejection) && rejection.Code == "continuation_source_ambiguous" {
			checkpoint, err = nil, nil
		}
		if err != nil {
			return err
		}
		next.Checkpoint = checkpoint
	}
	if kind == "terminal" && (r.Status == "completed" && r.Outcome != nil || r.Status == "cancelled") {
		continuations, err := e.continuationsOf(ctx, r)
		if err != nil {
			return err
		}
		next.Continuations = &continuations
		if len(continuations) != 0 {
			next.SafeNextActions = append(next.SafeNextActions, "project.continue")
		}
	}
	return nil
}

// A receipt is read under current access, including on an exact retry: holding
// a command identity is not proof of the right to read its decision.
func (e *Engine) Receipt(ctx context.Context, commandID string) (local.Receipt, error) {
	if _, err := e.readAccess(ctx); err != nil {
		return local.Receipt{}, err
	}
	return e.Store.LookupReceipt(ctx, e.owner, commandID)
}

type RestrictCommand struct {
	SchemaVersion      string `json:"schema_version"`
	CommandID          string `json:"command_id"`
	Scope              string `json:"scope"`
	ScopeID            string `json:"scope_id"`
	Kind               string `json:"kind"`
	Reason             string `json:"reason"`
	ObservedRunVersion *int64 `json:"observed_run_version,omitempty"`
}

func (e *Engine) Restrict(ctx context.Context, c RestrictCommand) (local.ApplyResult, error) {
	b, err := canonical(c)
	if err != nil {
		return local.ApplyResult{}, err
	}
	if err := flow.ValidateProtocol("RestrictCommand", b); err != nil {
		return local.ApplyResult{}, err
	}
	if c.Scope != "run" && c.Scope != "invocation" {
		return local.ApplyResult{}, fault("unsupported_scope", "F1 control targets one explicitly selected run")
	}
	runID := c.ScopeID
	if c.Scope == "invocation" {
		runID, err = e.invocationRun(ctx, c.ScopeID)
		if err != nil {
			return local.ApplyResult{}, err
		}
	}
	return e.apply(ctx, e.owner, c.CommandID, runID, "run.restricted", c, nil, local.CommandMonotonic, func(r *Run, s local.Snapshot, obs Observation) (local.Change, error) {
		if r.ID == "" {
			return local.Change{}, local.Reject("not_found", "run not found")
		}
		if r.terminal() {
			return local.Change{}, local.Reject("terminal_run", "terminal run cannot be restricted")
		}
		var inv *Invocation
		if c.Scope == "invocation" {
			inv = r.Invocations[c.ScopeID]
			if !isInvocationState(r.SchemaVersion) || inv == nil {
				return local.Change{}, local.Reject("scope_not_found", "invocation does not belong to this Run")
			}
			if invocationTerminal(inv.Status) {
				return local.Change{}, local.Reject("terminal_invocation", "terminal invocation cannot be restricted")
			}
		}
		r.ControlEpoch++
		stop := Stop{ID: derivedID("stop", e.owner, c.CommandID), Generation: 1, Epoch: r.ControlEpoch, Kind: c.Kind, Reason: c.Reason, Actor: e.owner, Status: "active", Created: obs}
		if isInvocationState(r.SchemaVersion) {
			stop.Scope, stop.ScopeID = c.Scope, c.ScopeID
		}
		r.Stops = append(r.Stops, stop)
		if inv != nil {
			if c.Kind == "cancel" {
				inv.CancelRequested, inv.Status = true, "stopping"
			} else {
				inv.ResumeRequired = true
				if len(r.Active) == 0 {
					inv.Status = "waiting"
				}
			}
			return local.Change{}, nil
		}
		if c.Kind == "cancel" {
			r.CancelRequested = true
			r.Status = "stopping"
		} else {
			r.ResumeRequired = true
			if len(r.Active) == 0 {
				r.Status = "waiting"
			}
		}
		return local.Change{}, nil
	})
}

type StopGeneration struct {
	ID         string `json:"id"`
	Generation int64  `json:"generation"`
}
type ReleaseRequest struct {
	CommandID            string           `json:"command_id"`
	RunID                string           `json:"run_id"`
	ExpectedControlEpoch int64            `json:"expected_control_epoch"`
	Stops                []StopGeneration `json:"stop_generations"`
	Reason               string           `json:"reason"`
}

func (e *Engine) Release(ctx context.Context, c ReleaseRequest) (local.ApplyResult, error) {
	if c.CommandID == "" || c.Reason == "" || len(c.Reason) > 4096 || len(c.Stops) == 0 || len(c.Stops) > 128 {
		return local.ApplyResult{}, errors.New("explicit command, reason and exact stop generations required")
	}
	r, _, err := e.load(ctx, c.RunID)
	if err != nil {
		return local.ApplyResult{}, err
	}
	intentPayload, err := canonical(map[string]any{"run_id": c.RunID, "expected_control_epoch": c.ExpectedControlEpoch, "stop_generations": c.Stops, "reason": c.Reason})
	if err != nil {
		return local.ApplyResult{}, err
	}
	policy, err := rPolicy(r)
	if err != nil {
		return local.ApplyResult{}, err
	}
	artifact, ib, expiry, err := e.controlIntentFor("stop.release", "run", c.RunID, policy, r.registry(), c.CommandID, intentPayload)
	if err != nil {
		return local.ApplyResult{}, err
	}
	command := map[string]any{"schema_version": "1", "command_id": c.CommandID, "scope": "run", "scope_id": c.RunID, "expected_control_epoch": c.ExpectedControlEpoch, "stop_generations": c.Stops, "control_intent_ref": artifact.Ref(), "approval_refs": []any{}, "reason": c.Reason}
	cb, _ := canonical(command)
	if err := flow.ValidateProtocol("ReleaseStopCommand", cb); err != nil {
		return local.ApplyResult{}, err
	}
	return e.apply(ctx, e.owner, c.CommandID, c.RunID, "stop.released", command, nil, local.CommandGuarded, func(r *Run, s local.Snapshot, obs Observation) (local.Change, error) {
		now, err := time.Parse(time.RFC3339Nano, obs.UTC)
		if err != nil || !now.Before(expiry) {
			return local.Change{}, local.Reject("intent_expired", "prepare a new explicit release command against current stops")
		}
		if r.ControlEpoch != c.ExpectedControlEpoch {
			return local.Change{}, local.Reject("control_epoch_conflict", "a newer restriction exists")
		}
		if r.CancelRequested || r.terminal() {
			return local.Change{}, local.Reject("cancel_not_reversible", "cancel or terminal run cannot be released into execution")
		}
		seen := map[string]bool{}
		for _, requested := range c.Stops {
			if seen[requested.ID] {
				return local.Change{}, local.Reject("duplicate_stop", "duplicate stop reference")
			}
			seen[requested.ID] = true
			found := false
			for i := range r.Stops {
				stop := &r.Stops[i]
				if stop.ID == requested.ID && stop.Generation == requested.Generation && stop.Status == "active" {
					if stop.Kind == "cancel" {
						return local.Change{}, local.Reject("cancel_not_reversible", "invocation cancellation cannot be released")
					}
					stop.Status = "released"
					stop.Released = &obs
					found = true
					break
				}
			}
			if !found {
				return local.Change{}, local.Reject("stop_generation_conflict", "stop is absent, changed or already released")
			}
		}
		r.ControlEpoch++
		admission := map[string]any{"schema_version": "1", "id": derivedID("control-admission", e.owner, c.CommandID), "scope": "run", "scope_id": c.RunID, "command_id": c.CommandID, "intent_digest": rawDigest(ib), "approval_refs": []any{}, "control_epoch": r.ControlEpoch, "admitted_at": obs.UTC}
		ab, _ := canonical(admission)
		if err := flow.ValidateProtocol("ControlAdmission", ab); err != nil {
			return local.Change{}, err
		}
		data, _ := canonical(map[string]any{"observation": obs, "control_intent": artifact.Ref(), "control_admission": admission, "stop_generations": c.Stops})
		return local.Change{Events: []local.EventInput{{Type: "stop.released", Version: 1, Data: data}}}, nil
	})
}

type controlIntent struct {
	SchemaVersion          string   `json:"schema_version"`
	ID                     string   `json:"id"`
	Scope                  string   `json:"scope"`
	ScopeID                string   `json:"scope_id"`
	Operation              string   `json:"operation"`
	ProtectedPayloadDigest string   `json:"protected_payload_digest"`
	PolicyRef              flow.Ref `json:"policy_ref"`
	ProposedBy             string   `json:"proposed_by"`
	ExpiresAt              string   `json:"expires_at"`
}

// A retry uses the original immutable five-minute intent. It cannot extend the
// decision's lifetime, replace its payload, or manufacture an approval.
func (e *Engine) controlIntentFor(operation, scope, scopeID string, policy flow.Ref, reg flow.Registry, commandID string, payload []byte) (Artifact, []byte, time.Time, error) {
	intentID := derivedID("intent", e.owner, commandID)
	artifactID := derivedID("artifact", intentID)
	readExisting := func() (Artifact, []byte, time.Time, error) {
		metadata, err := readLocal(e.Root, artifactMetadataPath(artifactID), MaxDefinitionBytes)
		if err != nil {
			return Artifact{}, nil, time.Time{}, err
		}
		var artifact Artifact
		if err := decode(metadata, &artifact); err != nil {
			return Artifact{}, nil, time.Time{}, err
		}
		artifact, data, err := e.Artifact(artifact.Ref())
		if err != nil {
			return Artifact{}, nil, time.Time{}, err
		}
		if err := flow.ValidateProtocol("ControlIntent", data); err != nil {
			return Artifact{}, nil, time.Time{}, err
		}
		var intent controlIntent
		if err := decode(data, &intent); err != nil {
			return Artifact{}, nil, time.Time{}, err
		}
		if intent.ID != intentID || intent.Scope != scope || intent.ScopeID != scopeID || intent.Operation != operation || intent.ProposedBy != e.owner || intent.PolicyRef != policy || intent.ProtectedPayloadDigest != rawDigest(payload) {
			return Artifact{}, nil, time.Time{}, local.ErrCommandConflict
		}
		expiry, err := time.Parse(time.RFC3339Nano, intent.ExpiresAt)
		return artifact, data, expiry, err
	}
	if a, b, expiry, err := readExisting(); err == nil {
		return a, b, expiry, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return Artifact{}, nil, time.Time{}, err
	}
	expiry := time.Now().UTC().Add(5 * time.Minute)
	intent := controlIntent{"1", intentID, scope, scopeID, operation, rawDigest(payload), policy, e.owner, expiry.Format(time.RFC3339Nano)}
	data, err := canonical(intent)
	if err != nil {
		return Artifact{}, nil, time.Time{}, err
	}
	if err := flow.ValidateProtocol("ControlIntent", data); err != nil {
		return Artifact{}, nil, time.Time{}, err
	}
	artifact, err := e.putArtifact(data, "blob", nil, artifactID, map[string]any{"kind": "authority", "authority_id": e.Installation.ID, "command_id": commandID, "port": "control_intent"}, nil, reg)
	if errors.Is(err, ErrArtifactIdentity) {
		return readExisting()
	}
	return artifact, data, expiry, err
}

// A control decision is admitted only inside its immutable intent lifetime; a
// retry reuses that lifetime rather than extending it.
func controlIntentCurrent(intent Artifact, expiry time.Time, obs Observation) error {
	now, err := time.Parse(time.RFC3339Nano, obs.UTC)
	if err != nil || !now.Before(expiry) {
		return local.Reject("intent_expired", "prepare a new explicit control command against current state")
	}
	if intent.ID == "" {
		return local.ErrIntegrity
	}
	return nil
}

// rPolicy reads the policy a Run's pinned workflow declares. A workflow that
// cannot be read has no policy to report, and saying so is the difference
// between "this Run has no policy" and "nobody looked".
func rPolicy(r Run) (flow.Ref, error) {
	var w flow.WorkflowRevision
	if err := json.Unmarshal(r.Workflow, &w); err != nil {
		return flow.Ref{}, wrapFault("pinned_workflow_unreadable", "the Run's pinned workflow could not be read", err)
	}
	return w.PolicyRef, nil
}

func (e *Engine) Resume(ctx context.Context, runID, commandID, reason string, expected int64) (local.ApplyResult, error) {
	command := map[string]any{"schema_version": "1", "command_id": commandID, "run_id": runID, "expected_run_version": expected, "payload": map[string]any{"reason": reason}}
	b, _ := canonical(command)
	if err := flow.ValidateProtocol("ResumeCommand", b); err != nil {
		return local.ApplyResult{}, err
	}
	return e.apply(ctx, e.owner, commandID, runID, "run.resumed", command, &expected, local.CommandCAS, func(r *Run, s local.Snapshot, obs Observation) (local.Change, error) {
		if r.terminal() || r.CancelRequested {
			// Resume is the natural first guess for a Run that stopped, and on
			// a Run that broke without answering it was a dead end: the command
			// that takes that state is a different one, and nothing said so.
			if r.reopenable() {
				return local.Change{}, local.Reject("terminal_run", "resume continues a Run that is still going; this one broke without reaching an outcome, and run reopen takes that state")
			}
			return local.Change{}, local.Reject("terminal_run", "resume cannot reopen cancellation or a terminal run")
		}
		if r.restricted() {
			// Naming the obstacle without naming its shape cost a reader three
			// attempts: a stop is released by its own id and generation, and
			// run status prints both.
			return local.Change{}, local.Reject("active_stop", "resume cannot lift a stop; release each one first with run release --stop ID:GENERATION --expected-epoch EPOCH, and read run status for the ids, their generations and the control epoch")
		}
		if r.HasUnresolvedEffects || r.Status == "uncertain" {
			return local.Change{}, local.Reject("recovery_required", "unsettled attempt cannot be retried by resume")
		}
		for _, id := range r.Active {
			if r.Attempts[id].Dispatch != nil {
				return local.Change{}, local.Reject("recovery_required", "resume cannot recover a dispatched attempt")
			}
		}
		r.ResumeRequired = false
		if isInvocationState(r.SchemaVersion) {
			for _, inv := range r.Invocations {
				if !invocationTerminal(inv.Status) {
					inv.ResumeRequired = false
				}
			}
		}
		if len(r.Active) > 0 {
			r.Status = "running"
		} else {
			r.Status = "ready"
		}
		return local.Change{}, nil
	})
}

// Reopen runs a stage again in the Run that broke on it. It is not a second
// opinion about a verdict: an accepted fail or needs_revision ends a Run at a
// finish stage with an outcome, and this refuses any Run that reached one. A
// Run whose status is failed with no outcome never produced an answer at all —
// its program could not start, its environment was missing, its authority
// could not be read — and repeating six completed stages to retry the seventh
// is paying twice for work that is already sealed.
//
// The completed stages are not re-run: their StepInstances stay as they are,
// their outputs stay sealed, and the reopened stage gets a new activation and
// a new StepInstance, which spends the declared step budget like any other.
// Rights are not restored with the work: the claim is taken again at the next
// admission, and approvals and grants of the original attempt do not return.
func (e *Engine) Reopen(ctx context.Context, runID, commandID, reason string, expected int64) (local.ApplyResult, error) {
	command := map[string]any{"schema_version": "1", "command_id": commandID, "run_id": runID, "expected_run_version": expected, "payload": map[string]any{"reason": reason}}
	b, err := canonical(command)
	if err != nil {
		return local.ApplyResult{}, err
	}
	if err := flow.ValidateProtocol("ResumeCommand", b); err != nil {
		return local.ApplyResult{}, err
	}
	original, _, err := e.load(ctx, runID)
	if err != nil {
		return local.ApplyResult{}, err
	}
	var guards []local.AuthorityGuard
	if original.QueueTask != nil {
		guards = append(guards, e.queueReopenGuard(*original.QueueTask))
	}
	return e.applyWithAuthorityGuards(ctx, nil, nil, nil, nil, guards, e.owner, commandID, runID, "run.reopened", command, &expected, local.CommandCAS, func(r *Run, s local.Snapshot, obs Observation) (local.Change, error) {
		if r.Status != "failed" || r.Outcome != nil {
			return local.Change{}, local.Reject("not_a_broken_run", "reopen takes a Run that failed technically and reached no outcome; a Run with an outcome answered its question")
		}
		if r.CancelRequested || r.restricted() {
			return local.Change{}, local.Reject("active_stop", "reopen cannot lift a stop or a cancellation; release each stop first with run release --stop ID:GENERATION")
		}
		if r.HasUnresolvedEffects || len(r.Active) != 0 {
			return local.Change{}, local.Reject("recovery_required", "reopen needs a settled Run; an unresolved effect or an active attempt is recovered first")
		}
		activation := r.brokenStage()
		if activation == nil {
			return local.Change{}, local.Reject("stage_not_reopenable", "no failed stage of this Run can be run again; read run status for the diagnostics that ended it")
		}
		if !r.reopenable() {
			return local.Change{}, local.Reject("stage_not_reopenable", "this Run is not in the state reopen takes; read run next for the moves it does have")
		}
		step := r.Steps[activation.StepID]
		if step == nil {
			return local.Change{}, local.Reject("stage_not_reopenable", "the failed stage has no step instance to run again")
		}
		// The same StepInstance runs again under a new Attempt: that is what a
		// step instance is for, and it keeps the failed attempt in the record
		// instead of inventing a second step that did the same work.
		activation.Status, activation.Settled = "ready", nil
		step.Status, step.Settled = "ready", nil
		if err := r.advanceInvocation(activation.InvocationID, activation.StageID); err != nil {
			return local.Change{}, err
		}
		r.Settled = nil
		if err := r.syncInvocationState(); err != nil {
			return local.Change{}, err
		}
		r.Status = "ready"
		data, err := canonical(map[string]any{"observation": obs, "stage_id": activation.StageID, "workflow_invocation_id": activation.InvocationID, "stage_activation_id": activation.ID, "reason": reason})
		return local.Change{Events: []local.EventInput{{Type: "run.reopened", Version: local.EventVersion, Data: data}}}, err
	})
}

// brokenStage names the stage this Run broke on: the failed activation that
// has no successor, in the invocation that failed with it. A Run that failed
// for another reason — no activation of its own, several open failures —
// answers nothing rather than guessing which stage the owner meant.
// reopenable is the one answer both the command and the view about it read: a
// Run that broke technically without reaching an outcome, holds nothing
// unsettled, and has exactly one failed stage to run again. Two readers of one
// question is how a tool ends up offering a move it then refuses.
func (r Run) reopenable() bool {
	if r.Status != "failed" || r.Outcome != nil || r.CancelRequested || r.restricted() {
		return false
	}
	if r.HasUnresolvedEffects || len(r.Active) != 0 {
		return false
	}
	return r.brokenStage() != nil
}

func (r Run) brokenStage() *Activation {
	var broken *Activation
	for _, activation := range r.Activations {
		if activation == nil || activation.Status != "failed" || activation.Settled == nil {
			continue
		}
		if broken != nil {
			return nil
		}
		broken = activation
	}
	return broken
}

func diagnostic(r *Run, occurrence, attemptID, code, phase, message string, obs Observation) error {
	return diagnosticDetail(r, occurrence, attemptID, code, phase, message, "", obs)
}

// maxDiagnosticDetailBytes bounds the recorded cause. A stored error text is
// evidence, not a log: it must not grow the Run state without limit.
const maxDiagnosticDetailBytes = 512

func diagnosticDetail(r *Run, occurrence, attemptID, code, phase, message, detail string, obs Observation) error {
	if len(detail) > maxDiagnosticDetailBytes {
		detail = strings.ToValidUTF8(detail[:maxDiagnosticDetailBytes], "")
	}
	// The cause joins the engine-authored sentence instead of taking a field of
	// its own: the published v1 diagnostic contract is pinned by digest.
	if detail != "" {
		message += ": " + detail
	}
	id := derivedID("diagnostic", r.ID, occurrence, phase, code)
	return recordDiagnostic(r, Diagnostic{ID: id, RunID: r.ID, AttemptID: attemptID, Origin: "core", Severity: "error", Code: code, Category: "executor", Phase: phase, Message: message, Observed: obs, CauseRefs: []string{}})
}

func recordDiagnostic(r *Run, d Diagnostic) error {
	if d.ID == "" || d.RunID != r.ID {
		return local.Reject("diagnostic_identity_mismatch", "diagnostic belongs to another run")
	}
	if r.Profile == flow.CoreProfile {
		attempt := r.Attempts[d.AttemptID]
		if d.AttemptID != "" {
			if attempt == nil || attempt.ActivationID == "" || d.ActivationID != "" && d.ActivationID != attempt.ActivationID {
				return local.Reject("diagnostic_identity_mismatch", "diagnostic does not match its attempt activation")
			}
			d.ActivationID = attempt.ActivationID
		}
		if d.ActivationID != "" {
			activation := r.Activations[d.ActivationID]
			if activation == nil || activation.ID != d.ActivationID {
				return local.Reject("diagnostic_identity_mismatch", "diagnostic activation is absent from the run")
			}
			if activation.Kind == "step" {
				step := r.Steps[activation.StepID]
				if step == nil || step.ID != activation.StepID || step.ActivationID != activation.ID || attempt != nil && attempt.StepID != step.ID {
					return local.Reject("diagnostic_identity_mismatch", "diagnostic does not match its step instance")
				}
			} else if activation.StepID != "" || d.AttemptID != "" {
				return local.Reject("diagnostic_identity_mismatch", "control-stage diagnostic cannot refer to a step instance or attempt")
			}
		}
	}
	for _, previous := range r.Diagnostics {
		if previous.ID == d.ID {
			old, err := canonical(previous)
			if err != nil {
				return err
			}
			next, err := canonical(d)
			if err != nil {
				return err
			}
			if !bytes.Equal(old, next) {
				return local.Reject("diagnostic_conflict", "an occurrence cannot be rewritten")
			}
			return nil
		}
	}
	r.Diagnostics = append(r.Diagnostics, d)
	return nil
}
func removeActive(r *Run, id string) {
	r.Active = slices.DeleteFunc(r.Active, func(v string) bool { return v == id })
}
func states(r Run) map[string]string {
	m := map[string]string{}
	if r.ID != "" {
		m["run|"+r.ID] = r.Status
		if isInvocationState(r.SchemaVersion) {
			for id, inv := range r.Invocations {
				m["invocation|"+id] = inv.Status
			}
		} else {
			m["invocation|"+r.RootInvocationID] = r.Status
		}
	}
	for _, a := range r.Activations {
		m["activation|"+a.ID] = a.Status
	}
	for _, s := range r.Steps {
		m["step|"+s.ID] = s.Status
	}
	for _, a := range r.Attempts {
		m["attempt|"+a.ID] = a.Status
	}
	if isContextState(r.SchemaVersion) {
		for id, check := range r.CheckExecutions {
			if check != nil {
				m["check_execution|"+id] = check.Status
			}
		}
	}
	return m
}
