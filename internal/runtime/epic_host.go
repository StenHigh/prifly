package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/stenhigh/prifly/internal/local"
)

type EpicHostRequest struct {
	SchemaVersion string   `json:"schema_version"`
	Action        string   `json:"action"`
	Epic          EpicView `json:"epic"`
	TaskID        string   `json:"task_id,omitempty"`
}

type EpicHostReply struct {
	SchemaVersion string      `json:"schema_version"`
	Status        string      `json:"status"`
	Host          string      `json:"host,omitempty"`
	ChatID        string      `json:"chat_id,omitempty"`
	ChatURL       string      `json:"chat_url,omitempty"`
	Reason        string      `json:"reason,omitempty"`
	Answer        *EpicAnswer `json:"answer,omitempty"`
}

// TickEpic is one pass of a running host. Transitions which open or resume a
// conversation are returned by the host protocol, while Core drives eligible
// existing Runs through their already reviewed control and program stages.
func (e *Engine) TickEpic(ctx context.Context, coordinator string) (EpicView, error) {
	return e.tickEpic(ctx, coordinator, func(runs []Run, cancelling bool) error {
		driveErrors := make([]error, len(runs))
		var drivers sync.WaitGroup
		for i, run := range runs {
			drivers.Go(func() {
				driveErrors[i] = e.driveEpicTask(ctx, coordinator, run, cancelling)
			})
		}
		drivers.Wait()
		return errors.Join(driveErrors...)
	})
}

// WatchEpic keeps observing while individual task drivers run programs.
// Each Run can have a driver and a cancellation request in flight.
func (e *Engine) WatchEpic(ctx context.Context, coordinator string, observe func(context.Context) error) (view EpicView, watchErr error) {
	var drivers sync.WaitGroup
	type driveKey struct {
		runID      string
		cancelling bool
	}
	inFlight := map[driveKey]chan error{}
	collect := func() error {
		var failures []error
		for key, result := range inFlight {
			select {
			case err := <-result:
				delete(inFlight, key)
				if err != nil {
					failures = append(failures, err)
				}
			default:
			}
		}
		return errors.Join(failures...)
	}
	// An observation failure stops polling, but only the caller can interrupt
	// a Run the host is already driving.
	defer func() {
		drivers.Wait()
		if err := collect(); err != nil {
			watchErr = errors.Join(watchErr, err)
		}
	}()
	schedule := func(runs []Run, cancelling bool) error {
		for _, run := range runs {
			key := driveKey{runID: run.ID, cancelling: cancelling}
			if inFlight[key] != nil {
				continue
			}
			result := make(chan error, 1)
			inFlight[key] = result
			drivers.Go(func() {
				result <- e.driveEpicTask(ctx, coordinator, run, cancelling)
			})
		}
		return nil
	}
	for {
		if err := collect(); err != nil {
			return EpicView{}, err
		}
		if observe != nil {
			if err := observe(ctx); err != nil {
				return EpicView{}, err
			}
		}
		view, err := e.tickEpic(ctx, coordinator, schedule)
		if err != nil && !epicControlRefused(err, "epic_read_changed") {
			return EpicView{}, err
		}
		if view.Status == "succeeded" || view.Status == "failed" || view.Status == "cancelled" {
			return view, err
		}
		select {
		case <-ctx.Done():
			return EpicView{}, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (e *Engine) tickEpic(ctx context.Context, coordinator string, drive func(runs []Run, cancelling bool) error) (EpicView, error) {
	epic, snapshot, err := e.readEpic(ctx, coordinator)
	if err != nil {
		return EpicView{}, err
	}
	facts, _, err := e.epicFacts(ctx, epic)
	if err != nil {
		return EpicView{}, err
	}
	switch epic.Status {
	case "paused":
		return e.EpicView(ctx, coordinator)
	case "cancelled", "succeeded", "failed":
		if err := e.completeEpicRun(ctx, epic); err != nil {
			return EpicView{}, err
		}
		return e.EpicView(ctx, coordinator)
	}
	var runs []Run
	for _, definition := range epic.Plan.Tasks {
		run := facts[definition.ID].run
		if run.ID == "" || run.terminal() || run.HasUnresolvedEffects {
			continue
		}
		runs = append(runs, run)
	}
	if err := drive(runs, epic.Status == "cancelling"); err != nil {
		return EpicView{}, err
	}
	// A scan is only a suggestion. The mutation checks every read Run and
	// the epic's version before it may turn completion into a durable fact.
	if _, err := settleEpic(&epic, facts); err == nil {
		result, err := e.ApplyEpic(ctx, EpicCommand{
			SchemaVersion: EpicCommandVersion, OrchestratorID: coordinator, Action: "settle",
			CommandID:       newID("epic-settle"),
			ExpectedVersion: snapshot.Version,
		})
		if err != nil {
			if epicControlRefused(err, "epic_version_conflict", "runs_changed") {
				return e.EpicView(ctx, coordinator)
			}
			return EpicView{}, err
		}
		if result.Receipt.Rejection != nil {
			if epicControlRefused(result.Receipt.Rejection, "version_conflict", "runs_changed", "epic_unsettled") {
				return e.EpicView(ctx, coordinator)
			}
			return EpicView{}, result.Receipt.Rejection
		}
		if err := e.completeEpicRun(ctx, epic); err != nil {
			return EpicView{}, err
		}
	}
	return e.EpicView(ctx, coordinator)
}

func (e *Engine) driveEpicTask(ctx context.Context, coordinator string, run Run, cancelling bool) error {
	if cancelling {
		return e.cancelEpicRun(ctx, coordinator, run)
	}
	return e.driveEpicTaskIfReady(ctx, run)
}

func (e *Engine) driveEpicTaskIfReady(ctx context.Context, run Run) error {
	ready, err := e.Next(ctx, run.ID)
	if err != nil || !slices.Contains(ready.SafeNextActions, "run.drive") || e.driverLiveFor(run.ID) {
		return err
	}
	wait, err := e.findEpicResourceWait(ctx, run)
	if err != nil {
		return err
	}
	available, err := e.epicResourceReady(ctx, wait)
	if err != nil || !available {
		return err
	}
	err = e.Drive(ctx, run.ID)
	if epicControlRefused(err, "epic_admission_closed", "driver_already_active", "admission_refused", "resource_busy", "test_execution_unavailable", "runs_changed") {
		return nil
	}
	return err
}

func (e *Engine) cancelEpicRun(ctx context.Context, coordinator string, run Run) error {
	restricted, err := e.Restrict(ctx, RestrictCommand{
		SchemaVersion: "1", CommandID: derivedID("epic-cancel", coordinator, run.ID),
		Scope: "run", ScopeID: run.ID, Kind: "cancel", Reason: "epic cancellation",
	})
	if err != nil && !epicControlRefused(err, "terminal_run") {
		return err
	}
	if restricted.Receipt.Rejection != nil && restricted.Receipt.Rejection.Code != "terminal_run" {
		return restricted.Receipt.Rejection
	}
	if e.driverLiveFor(run.ID) {
		return nil
	}
	err = e.Drive(ctx, run.ID)
	if epicControlRefused(err, "driver_already_active", "recovery_required") {
		return nil
	}
	return err
}

func epicControlRefused(err error, codes ...string) bool {
	var refusal *local.Rejection
	if errors.As(err, &refusal) && slices.Contains(codes, refusal.Code) {
		return true
	}
	var engineFault *Fault
	return errors.As(err, &engineFault) && slices.Contains(codes, engineFault.Code)
}

func (e *Engine) completeEpicRun(ctx context.Context, epic Epic) error {
	run, _, err := e.load(ctx, epic.Plan.OrchestratorRunID)
	if err != nil || run.terminal() {
		return err
	}
	if epic.Status == "cancelled" {
		return e.cancelEpicRun(ctx, run.ID, run)
	}
	eventID := derivedID("epic-result", run.ID, epic.Status)
	for _, event := range run.Inbox {
		if event.Envelope.EventID == eventID && event.Disposition != "refused" {
			return e.Drive(ctx, run.ID)
		}
	}
	plan, err := run.planFor(run.RootInvocationID)
	if err != nil {
		return err
	}
	for _, wait := range run.Waits {
		if wait.InvocationID != run.RootInvocationID || wait.TargetStageID != epic.Plan.CompletionStage || wait.Status != "active" {
			continue
		}
		payload, err := json.Marshal(map[string]string{"status": epic.Status})
		if err != nil {
			return err
		}
		outcome, err := e.deliverEvent(ctx, DeliverEventRequest{RunID: run.ID, CommandID: derivedID("epic-notify", eventID),
			RegistrationID: wait.ID, EventID: eventID, Nonce: wait.Nonce, Generation: wait.Generation,
			EventType: plan.Workflow.Definition.Stages[wait.TargetStageID].EventType, Payload: payload}, epic.Status)
		if err != nil {
			return err
		}
		if outcome.Disposition == "refused" {
			return fault("epic_orchestrator_invalid", "the coordinator refused its completion notification")
		}
		return e.Drive(ctx, run.ID)
	}
	return fault("epic_orchestrator_invalid", "the coordinator no longer has its declared completion wait")
}

func (e *Engine) resumeEpicSession(ctx context.Context, binding EpicRunBinding, run Run, version local.ReadView, attempt *Attempt) error {
	lock, err := e.LockNamedProjectLaunch(derivedID("epic-resume", binding.OrchestratorID))
	if err != nil {
		return err
	}
	defer lock.Close()
	epic, snapshot, err := e.readEpic(ctx, binding.OrchestratorID)
	if err != nil {
		return err
	}
	facts, _, err := e.epicFacts(ctx, epic)
	if err != nil {
		return err
	}
	if epic.Status != "active" || !epic.hasCapacity(facts) {
		return fault("epic_admission_closed", "the answered Run is waiting for epic admission")
	}
	return e.resumeTimedSession(context.WithValue(ctx, epicResumeVersionKey{}, snapshot.Version), run, version, attempt)
}
