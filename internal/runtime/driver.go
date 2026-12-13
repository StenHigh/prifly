package runtime

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/local"
)

// Drive owns one foreground authority lock. It has no background scheduler,
// retry loop or permission to dispatch an uncertain previous launch.
// DriveOption bounds what one drive will do on the caller's behalf.
type DriveOption func(*driveOptions)

type driveOptions struct{ stopBeforeProgram bool }

// StopBeforeProgram drives through control stages and handoffs and hands
// control back before a program step is admitted. A program runs to completion
// inside the drive call, and a host whose tool call is bounded needs to start
// that drive differently; until now it could only find out by having the call
// swallow a twelve-minute test run. The boundary is a guarantee, not a
// prediction: what lies behind a control stage cannot be foretold, because a
// choice picks its branch from data that does not exist when the caller asks.
func StopBeforeProgram() DriveOption {
	return func(o *driveOptions) { o.stopBeforeProgram = true }
}

func (e *Engine) Drive(ctx context.Context, runID string, options ...DriveOption) (retErr error) {
	if e.ReadOnly {
		return local.ErrReadOnly
	}
	bounds := driveOptions{}
	for _, option := range options {
		option(&bounds)
	}
	epicBinding, err := e.EpicRunBinding(ctx, runID)
	if err != nil {
		return err
	}
	if epicBinding != nil {
		ctx = context.WithValue(ctx, epicDriveKey{}, *epicBinding)
	}
	lock, err := e.driverLock(runID)
	if err != nil {
		return err
	}
	defer lock.Close()
	defer func() {
		if ctx.Err() != nil {
			retErr = errors.Join(retErr, e.interruptDriver(runID))
		}
	}()
	var socket string
	var closeServer func()
	defer func() {
		if closeServer != nil {
			closeServer()
		}
	}()
	checkedEpicAdmission := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		r, v, err := e.load(ctx, runID)
		if err != nil {
			return err
		}
		if epicBinding != nil && epicBinding.Launch == "" && !checkedEpicAdmission {
			allowed, err := e.admitEpicContinuation(ctx, *epicBinding, r)
			if err != nil || !allowed {
				return err
			}
			checkedEpicAdmission = true
		}
		if progressed, err := e.expireSession(ctx, r, v); err != nil {
			return err
		} else if progressed {
			continue
		}
		// A deadline that has passed is work nobody scheduled: the wait holds no
		// frontier, so the driver looks for it directly before asking what is
		// ready. Nothing fires here on its own - this build owns no timer, and
		// a deadline is observed when the authority next looks.
		if isWaitState(r.SchemaVersion) {
			// An event held for an entered wait is taken before a deadline: it
			// was delivered while the scope was paused, and a pause must not
			// turn an answer into a timeout.
			if waiting, held := r.heldForEnteredWait(); waiting != nil {
				p, err := r.planFor(waiting.InvocationID)
				if err != nil {
					return err
				}
				if err := e.resolveWaitWithEvent(ctx, r, v, p, waiting, *held); err != nil {
					return err
				}
				continue
			}
			if due := r.dueWait(e.clock.now().UTC); due != nil {
				p, err := r.planFor(due.InvocationID)
				if err != nil {
					return err
				}
				if err := e.resolveWaitWithTimeout(ctx, r, v, p, due); err != nil {
					return err
				}
				continue
			}
		}
		// Guards are read before anything is admitted. Nothing wakes up here
		// either: a guard reads facts this Run already holds, so its answer can
		// only change when the Run does, and it is re-read when the authority
		// next looks rather than the moment a fact lands.
		if progressed, err := e.advanceGuards(ctx, r, v); err != nil {
			return err
		} else if progressed {
			continue
		}
		kind, work := nextKind(r)
		switch kind {
		case "terminal":
			return nil
		case "uncertain":
			return recoveryError(r)
		case "restricted", "resume_required", "idle", "blocked_child", "guarded", "waiting_decision":
			return nil
		case "cancel":
			if err := e.finishCancellation(ctx, runID, work); err != nil {
				return err
			}
		case "session_resume":
			var err error
			if epicBinding != nil {
				err = e.resumeEpicSession(ctx, *epicBinding, r, v, r.Attempts[work])
			} else {
				err = e.resumeTimedSession(ctx, r, v, r.Attempts[work])
			}
			if err != nil {
				return err
			}
		case "check":
			check := r.CheckExecutions[work]
			if check.Dispatch == nil && r.admissionsBlockedFor(check.Request.InvocationID) && !r.cancelRequestedFor(check.Request.InvocationID) {
				return nil
			}
			if err := e.executePendingCheck(ctx, r, v, check); err != nil {
				return err
			}
		case "acceptance":
			if err := e.driveAcceptance(ctx, r, v); err != nil {
				return err
			}
		case "publication_checks":
			if err := e.driveArtifactPublicationChecks(ctx, r, v); err != nil {
				return err
			}
		case "active":
			a := r.Attempts[work]
			activation := r.Activations[a.ActivationID]
			if activation == nil {
				return local.ErrIntegrity
			}
			if a.Dispatch != nil {
				// The saved journal already proves the process group was empty,
				// so nothing of this attempt can still be running: it is closed
				// as a lost settlement instead of holding the slot uncertain.
				if a.ExecutorEnd != nil {
					if err := e.settleRecoveredExecutorEnd(ctx, runID, a.ID); err != nil {
						return err
					}
					continue
				}
				return e.recoverUncertain(ctx, r, "dispatch boundary exists without this driver's live ownership")
			}
			if r.cancelRequestedFor(activation.InvocationID) {
				if a.Session != nil {
					// Cancellation must settle an already saved report, not
					// mistake it for an open delivery with an unknown outcome.
					var err error
					if a.Session.HostState == SessionReported && a.Settled == nil {
						err = e.settleAssisted(ctx, runID, a.ID)
					} else {
						err = e.closeSession(ctx, r, v, a, "run_cancelled")
					}
					if err != nil {
						return err
					}
					continue
				}
				if err := e.settleUnstarted(ctx, r.ID, a.ID, "", "cancelled"); err != nil {
					return err
				}
				continue
			}
			if r.admissionsBlockedFor(activation.InvocationID) {
				return nil
			}
			// An assisted attempt is held by a session this driver did not
			// start. There is nothing to spawn and nothing to wait on here.
			// A report that arrived without being judged is still closed, so a
			// crash between report and settlement does not lose the result.
			if a.Session != nil {
				if a.Session.HostState == SessionReported && a.Settled == nil {
					return e.settleAssisted(ctx, runID, a.ID)
				}
				return nil
			}
			if socket == "" {
				socket, closeServer, err = e.serveSteps()
				if err != nil {
					return err
				}
			}
			if err := e.executePending(ctx, r, v, a, socket); err != nil {
				return err
			}
		case "stage":
			invocationID, stageID := r.readyScope()
			if stageID != work || invocationID == "" {
				return local.ErrIntegrity
			}
			// Nothing is activated and no slot is taken: the caller reads the
			// same ready stage back, now knowing it holds a program.
			if bounds.stopBeforeProgram && e.stageWork(r, invocationID, stageID) == StageWorkProgram {
				return nil
			}
			p, err := r.planFor(invocationID)
			if err != nil {
				return err
			}
			a := r.activationForInvocation(invocationID, work)
			if a == nil {
				activationID, stepID := newID("activation"), newID("step")
				// A wait may have been promised to a sender before it existed,
				// so its identity is derived rather than minted.
				if p.Workflow.Definition.Stages[work].Kind == "wait" {
					activationID = waitActivationID(runID, invocationID, work)
				}
				_, err = e.apply(ctx, e.owner, newID("command"), runID, "stage.activated", map[string]any{"stage_id": work}, &v.Snapshot.Version, local.CommandCAS, func(r *Run, s local.Snapshot, obs Observation) (local.Change, error) {
					if r.admissionsBlockedFor(invocationID) || r.cancelRequestedFor(invocationID) || r.HasUnresolvedEffects {
						return local.Change{}, local.Reject("active_stop", "activation blocked")
					}
					if err := activateFor(r, p, invocationID, work, activationID, stepID, s.EventSeq, obs); err != nil {
						return local.Change{}, err
					}
					if isInvocationState(r.SchemaVersion) {
						data, err := canonical(map[string]any{"stage_activation_id": activationID, "stage_id": work, "workflow_invocation_id": invocationID, "kind": p.Workflow.Definition.Stages[work].Kind, "observation": obs})
						return local.Change{RequireStorageBudget: true, Events: []local.EventInput{{Type: "stage.activated", Version: 1, Data: data}}}, err
					}
					return local.Change{}, nil
				})
				if err != nil {
					return err
				}
				continue
			}
			switch a.Kind {
			case "finish":
				if err := e.finish(ctx, r, v, p, a); err != nil {
					return err
				}
			case "choice":
				decision := e.evaluateChoiceFor(r, p, invocationID, work)
				if _, err := e.commitChoice(ctx, r, v, p, a, newID("command"), decision); err != nil {
					return err
				}
			case "step":
				if err := e.admitStage(ctx, r, v, p, a); err != nil {
					var rejection *local.Rejection
					if epicBinding != nil && errors.As(err, &rejection) && rejection.Code == "resource_busy" {
						if recordErr := e.recordEpicResourceWait(ctx, r, v.Snapshot.Version, a.ID); recordErr != nil {
							return errors.Join(err, recordErr)
						}
						return nil
					}
					return err
				}
			case "call":
				if a.Status == "ready" {
					err = e.enterCall(ctx, r, v, p, a)
				} else {
					err = e.returnCall(ctx, r, v, p, a)
				}
				if err != nil {
					return err
				}
			case flow.OwnerAttemptStage:
				if err := e.driveOwnerAttempt(ctx, r, v, p, a); err != nil {
					return err
				}
			case "repeat":
				if a.Status == "ready" {
					err = e.enterRepeat(ctx, r, v, p, a)
				} else {
					err = e.decideRepeat(ctx, r, v, p, a)
				}
				if err != nil {
					return err
				}
			case "parallel":
				if a.Status == "ready" {
					err = e.enterParallel(ctx, r, v, p, a)
				} else {
					err = e.decideJoin(ctx, r, v, p, a)
				}
				if err != nil {
					return err
				}
			case "wait":
				// Entering is work. Waiting is not: once entered, the driver
				// has nothing to do here until a deadline passes, and a
				// delivered event resolves the wait through its own command.
				if a.Status == "ready" {
					err = e.enterWait(ctx, r, v, p, a)
				} else {
					err = e.resolveWaitWithTimeout(ctx, r, v, p, a)
				}
				if err != nil {
					return err
				}
			case "map":
				// Only entry differs: a map seals its collection into the
				// branches a parallel stage declares. From the first decision
				// on, both are the same fan-out.
				if a.Status == "ready" {
					err = e.enterMap(ctx, r, v, p, a)
				} else {
					err = e.decideJoin(ctx, r, v, p, a)
				}
				if err != nil {
					return err
				}
			default:
				return errors.New("unsupported activation kind")
			}
		default:
			return errors.New("unhandled planner state")
		}
	}
}

func (e *Engine) finish(ctx context.Context, r Run, v local.ReadView, p *flow.Plan, activation *Activation) error {
	stageID, invocationID := activation.StageID, activation.InvocationID
	stage := p.Workflow.Definition.Stages[stageID]
	ports := map[string]flow.InputPort{}
	for name, out := range p.Workflow.Outputs {
		ports[name] = flow.InputPort{Port: out.Port, Required: slices.Contains(out.RequiredFor, stage.Outcome)}
	}
	commandID := newID("command")
	checked := pendingPassed(r, "workflow_output", activation.ID)
	var refs map[string]ArtifactRef
	var err error
	if checked {
		refs = maps.Clone(r.PendingAcceptance.Bindings)
		err = e.validateBoundArtifacts(p, ports, refs)
	} else {
		refs, err = e.prepareBindings(r, invocationID, stage.OutputBindings, ports, commandID)
	}
	if err != nil {
		return e.failPreparation(ctx, r, v, p, activation, err, "output_binding_failed")
	}
	if !checked {
		if prepared, err := e.prepareBoundaryAcceptance(ctx, r, v, p, "workflow_output", activation, refs, commandID); prepared || err != nil {
			return err
		}
	}
	event := "run.finished"
	if invocationID != r.RootInvocationID {
		event = "invocation.finished"
	}
	_, err = e.apply(ctx, e.owner, commandID, r.ID, event, map[string]any{"stage_id": stageID, "workflow_invocation_id": invocationID, "outcome": stage.Outcome, "outputs": refs}, &v.Snapshot.Version, local.CommandCAS, func(r *Run, s local.Snapshot, obs Observation) (local.Change, error) {
		// A finish concerns its own scope. Another branch still running is that
		// branch's business; what must be settled here is this scope's own work.
		// The Run cannot finish over a live branch regardless, because the
		// fan-out that owns them does not settle while any of them is live.
		if r.admissionsBlockedFor(invocationID) || r.cancelRequestedFor(invocationID) || r.activeIn(invocationID) != "" || r.ActiveCheckID != "" || r.HasUnresolvedEffects {
			return local.Change{}, local.Reject("unsettled", "terminal invariant or restriction prevents finish")
		}
		a := r.activationForInvocation(invocationID, stageID)
		if a == nil || a.ID != activation.ID || a.Kind != "finish" || a.Status != "ready" {
			return local.Change{}, local.Reject("stage_conflict", "finish activation is absent")
		}
		if r.PendingAcceptance != nil {
			if !pendingPassed(*r, "workflow_output", activation.ID) || !maps.Equal(refs, r.PendingAcceptance.Bindings) {
				return local.Change{}, local.Reject("acceptance_blocked", "workflow exports differ from the checked boundary")
			}
			r.PendingAcceptance = nil
		}
		a.Status = "completed"
		a.Settled = &obs
		if err := r.setReadyFor(invocationID, []string{}); err != nil {
			return local.Change{}, err
		}
		outcome, err := reportedOutcome(r, p, invocationID, stage.Outcome)
		if err != nil {
			return local.Change{}, err
		}
		if isInvocationState(r.SchemaVersion) {
			inv := r.Invocations[invocationID]
			inv.Outputs, inv.Outcome = refs, &outcome
		} else {
			r.Outputs, r.Outcome = refs, &outcome
		}
		if err := r.setInvocationStatus(invocationID, "completed", &obs); err != nil {
			return local.Change{}, err
		}
		if isInvocationState(r.SchemaVersion) {
			finished, err := invocationFinishedEvent(r.Invocations[invocationID], r.RootInvocationID, obs)
			return local.Change{Events: []local.EventInput{finished}}, err
		}
		return local.Change{}, nil
	})
	return err
}

func (e *Engine) admit(ctx context.Context, r Run, v local.ReadView, p *flow.Plan, a *Activation) error {
	return e.admitAt(ctx, r, v, p, a, nil)
}

func (e *Engine) admitAt(ctx context.Context, r Run, v local.ReadView, p *flow.Plan, a *Activation, placement *TestPlacement) (err error) {
	stage := p.Workflow.Definition.Stages[a.StageID]
	step := p.Steps[a.StageID]
	if !isInvocationState(r.SchemaVersion) && len(r.Attempts) >= int(p.Workflow.Limits.MaxStepInstances) {
		return fault("budget_exhausted", "max step instances")
	}
	commandID, attemptID, admissionID, reservationID := newID("command"), newID("attempt"), newID("admission"), newID("reservation")
	checked := pendingPassed(r, "step_input", a.ID)
	var inputs map[string]ArtifactRef
	if checked {
		inputs = maps.Clone(r.PendingAcceptance.Bindings)
		err = e.validateBoundArtifacts(p, step.Inputs, inputs)
	} else {
		inputs, err = e.prepareBindings(r, a.InvocationID, stage.InputBindings, step.Inputs, commandID)
	}
	if err != nil {
		return e.failPreparation(ctx, r, v, p, a, err, "input_binding_failed")
	}
	if !checked {
		if prepared, err := e.prepareBoundaryAcceptance(ctx, r, v, p, "step_input", a, inputs, commandID); prepared || err != nil {
			return err
		}
	}
	manifest := ContextManifest{SchemaVersion: "local-context/1", Inputs: map[string]LocalPort{}, Outputs: map[string]OutputSlot{}, Dependencies: []flow.Ref{}}
	for port, ref := range inputs {
		manifest.Inputs[port] = LocalPort{ref, "inputs/" + port}
	}
	for port := range step.Outputs {
		// A port the engine captures from the workspace gets no slot. The slot
		// was never the executor's: the engine wrote the sealed manifest into
		// it and read it back, and advertising that channel as an output slot
		// invited the one action that earns workspace_tree_output_host_supplied.
		// context.json now agrees with the guide and with the submission
		// template, both of which already left the port out.
		if workspaceTreeBinding(step, port) != nil {
			continue
		}
		if gitDiffOutput(step, port) {
			continue
		}
		manifest.Outputs[port] = OutputSlot{ArtifactID: outputArtifactID(attemptID, port), Revision: 1, Path: "outputs/" + port}
	}
	for _, d := range r.Definitions {
		manifest.Dependencies = append(manifest.Dependencies, d.Ref)
	}
	executor := r.Executors[executorKey(r, stage.StepRef, step.ID)]
	assisted := isAssistedExecutor(r.Definitions, flow.Executor{AdapterRef: step.Executor.AdapterRef, Operation: step.Executor.Operation})
	if err := validateGitDiffOutputs(step, assisted); err != nil {
		return e.failPreparation(ctx, r, v, p, a, err, "git_diff_binding_invalid")
	}
	var full FullContextManifest
	var sources []ContextSource
	var contextArtifact Artifact
	if executor.ContextProfile != nil {
		full, sources, contextArtifact, err = e.prepareFullContext(r, step, attemptID, commandID, *executor.ContextProfile, inputs)
		manifest.SchemaVersion = "local-context/2"
		manifest.Manifest = &LocalPort{Ref: contextArtifact.Ref(), Path: "context/manifest.json"}
		for i, source := range sources {
			port := LocalPort{Ref: source.Artifact.Ref(), Path: ContextSourcePath(i)}
			manifest.Sources = append(manifest.Sources, port)
			if strings.HasPrefix(full.Entries[i].SourceID, "input:") {
				manifest.Inputs[strings.TrimPrefix(full.Entries[i].SourceID, "input:")] = port
			}
		}
		for _, resource := range r.ContextResources {
			manifest.Dependencies = append(manifest.Dependencies, resource.Ref)
		}
	} else {
		var data []byte
		data, err = canonical(manifest)
		if err == nil {
			schema := builtinRef(r.Definitions, "core:schema/local-context")
			contextArtifact, err = e.putArtifact(data, "json", &schema, "artifact:"+strings.TrimPrefix(attemptID, "attempt:")+"/context", map[string]any{"kind": "authority", "authority_id": r.AuthorityID, "command_id": commandID, "port": "context"}, nil, r.registry())
		}
	}
	if err != nil {
		return e.failPreparation(ctx, r, v, p, a, err, "context_preparation_failed")
	}
	created := e.clock.now()
	now, err := time.Parse(time.RFC3339Nano, created.UTC)
	if err != nil {
		return err
	}
	cfg := executor.Config
	if assisted {
		cfg.TimeoutMS, cfg.MaxOutputBytes = assistedAttemptTimeoutMS, MaxArtifactBytes
		if step.SessionLimits != nil {
			cfg.TimeoutMS = step.SessionLimits.ActiveAllowanceMS()
		}
	}
	attemptDeadline := now.Add(time.Duration(cfg.TimeoutMS) * time.Millisecond).Format(time.RFC3339Nano)
	dispatchNotAfter := now.Add(dispatchWindow).Format(time.RFC3339Nano)
	if assisted {
		// An assisted envelope is handed over inside the admission transaction
		// itself, so no interval exists between admission and dispatch for a
		// pickup window to bound. Declaring a shorter one states a deadline
		// nothing ever checks; the working window is the only deadline this
		// attempt has, and the report path enforces that one.
		dispatchNotAfter = attemptDeadline
	}
	envelope := map[string]any{"schema_version": "1", "run_id": r.ID, "authority_id": r.AuthorityID, "workflow_invocation_id": a.InvocationID, "stage_activation_id": a.ID, "step_instance_id": a.StepID, "attempt_id": attemptID, "execution_admission_id": admissionID, "admitted_run_version": v.Snapshot.Version + 1, "control_epoch": r.ControlEpoch, "workflow_ref": planRef(p), "step_ref": stage.StepRef, "policy_ref": p.Workflow.PolicyRef, "package_lock_digest": r.LockRef.Digest, "input_artifacts": inputs, "context_manifest_ref": contextArtifact.Ref(), "grant_refs": []any{}, "claims": []any{}, "budget_reservation_id": reservationID, "dispatch_not_after": dispatchNotAfter, "attempt_deadline": attemptDeadline, "output_contracts": step.Outputs}
	envelopeBytes, err := canonical(envelope)
	if err != nil {
		return err
	}
	if err := flow.ValidateProtocol("ExecutionEnvelope", envelopeBytes); err != nil {
		return err
	}
	if executor.ContextProfile != nil {
		rendered, err := RenderContext(full, envelopeBytes, sources)
		if err != nil {
			return e.failPreparation(ctx, r, v, p, a, err, "context_preparation_failed")
		}
		// Rendering may exceed the per-JSON-document compiler limit. It is an
		// immutable transport blob, not a claim of author JSON schema validity.
		artifact, err := e.putArtifact(rendered, "blob", nil, derivedID("artifact", attemptID, "rendering"), map[string]any{"kind": "authority", "authority_id": r.AuthorityID, "command_id": commandID, "port": "rendering"}, []ArtifactRef{contextArtifact.Ref()}, r.registry(), "application/json")
		if err != nil {
			return e.failPreparation(ctx, r, v, p, a, err, "context_preparation_failed")
		}
		manifest.Rendering = &LocalPort{Ref: artifact.Ref(), Path: "context/rendered.json"}
	}
	manifestBytes, err := canonical(manifest)
	if err != nil {
		return err
	}
	if executor.ContextProfile != nil {
		if err := flow.ValidateSchema(r.registry(), builtinVersionRef(r.Definitions, "core:schema/local-context", "2.0.0"), manifestBytes); err != nil {
			return e.failPreparation(ctx, r, v, p, a, err, "context_preparation_failed")
		}
	}
	workspaceName := strings.TrimPrefix(attemptID, "attempt:")
	workspace, err := e.prepareWorkspace(r, stage.StepRef, step, workspaceName, manifest, manifestBytes)
	if err != nil {
		return e.failPreparation(ctx, r, v, p, a, err, "workspace_preparation_failed")
	}
	// The release always runs: it closes the workspace root either way and
	// rolls the placement back only when the step was not admitted. A refusal
	// that leaves an input tree behind puts files in the repository the owner
	// works in, for a step they never got.
	treeRelease := func(bool) []string { return nil }
	treeAdmitted := false
	defer func() {
		// The release always runs: it closes the workspace root either way and
		// rolls the placement back only when the step was not admitted. What it
		// could not take back joins the refusal rather than disappearing --
		// diagnostics live in Run state, which a refused command does not write,
		// and a rollback that says nothing reads the same whether it removed
		// everything or nothing.
		left := treeRelease(!treeAdmitted)
		if len(left) == 0 {
			return
		}
		leftover := fault("workspace_tree_rollback_incomplete", "preparation placed files in "+r.ID+"'s workspace that this refusal could not take back: "+strings.Join(left, ", "))
		if err == nil {
			err = leftover
			return
		}
		// The original refusal stays first, so the reported code is still the
		// reason the step was not admitted.
		err = errors.Join(err, leftover)
	}()
	var handoff *SessionHandoff
	var claimBinding *claimRunBinding
	if assisted {
		skills := assistedSkillRefs(step)
		if _, err := e.materializeSkills(r, workspace, skills); err != nil {
			return e.failPreparation(ctx, r, v, p, a, err, "context_preparation_failed")
		}
		version := AssistedSessionVersion
		if isReportedCostState(r.SchemaVersion) {
			version = AssistedSessionCostVersion
		}
		if isWorkspaceState(r.SchemaVersion) {
			version = AssistedSessionWorkspaceVersion
		}
		if len(step.WorkspaceTrees) != 0 {
			version = AssistedSessionTreeVersion
		}
		if isDecisionState(r.SchemaVersion) {
			version = AssistedSessionDecisionVersion
		}
		if step.SessionLimits != nil {
			version = AssistedSessionTimingVersion
		}
		// The routed contract is reached by the state alone: what it adds — the
		// verdicts this node routes and the deadline in force — is owed to every
		// assisted step, not only to one that declared its own limits.
		if isRoutedState(r.SchemaVersion) {
			version = AssistedSessionRoutedVersion
		}
		handoff = &SessionHandoff{SchemaVersion: version, PrincipalID: e.owner, SkillRefs: skills, HostState: SessionAwaiting}
		if version == AssistedSessionDecisionVersion || timedEdition(version) {
			handoff.DecisionContext = decisionSessionContext(r.DecisionCatalog, r.DecisionSheet)
			handoff.DeliveryGeneration = 1
		}
		if timedEdition(version) && step.SessionLimits != nil {
			handoff.Timing = &SessionTiming{Limits: *step.SessionLimits, RemainingMS: step.SessionLimits.ActiveAllowanceMS()}
			handoff.DeliveryGeneration = 0
		}
		// A read-only step may still be handed a captured tree to read: it is
		// materialized into the Run's own claim before the mark below is
		// taken, so the mark holds the step to what it may touch and not to
		// what the engine placed there for it. Nothing is captured back.
		if step.Effects.Class != "workspace_write" && len(step.WorkspaceTrees) != 0 {
			claim, err := e.runActiveClaim(ctx, r.ID)
			if err != nil {
				return e.failPreparation(ctx, r, v, p, a, err, "workspace_tree_preparation_failed")
			}
			trees, rollback, err := e.prepareWorkspaceTrees(r, step, inputs, claim)
			if err != nil {
				return e.failPreparation(ctx, r, v, p, a, err, "workspace_tree_preparation_failed")
			}
			treeRelease, handoff.WorkspaceTrees = rollback, trees
			handoff.ClaimID, handoff.ClaimGeneration, handoff.WorkspaceMode = claim.ID, claim.Generation, claimMode(claim)
		}
		if step.RepositoryWorkspace == "read_only" && handoff.ClaimID == "" {
			claim, err := e.runActiveClaim(ctx, r.ID)
			if err != nil {
				return e.failPreparation(ctx, r, v, p, a, err, "repository_workspace_preparation_failed")
			}
			handoff.ClaimID, handoff.ClaimGeneration, handoff.WorkspaceMode = claim.ID, claim.Generation, claimMode(claim)
		}
		// A step permitted no workspace effect is handed the Run's workspaces
		// as they stand, so its report can be refused if it left them changed.
		// Recorded only under the state that enforces it: an older Run keeps
		// the boundary as prose.
		if step.Effects.Class != "workspace_write" && isEffectsState(r.SchemaVersion) {
			paths, err := e.effectsBoundaryPaths(ctx, r.ID)
			if err != nil {
				return err
			}
			for claimID, path := range paths {
				mark, status, err := e.workspaceMark(ctx, path)
				if err != nil {
					// Not a repository, or no commit yet: nothing to hold a
					// step to, and nothing an executor could reproduce.
					continue
				}
				if handoff.WorkspaceMarks == nil {
					handoff.WorkspaceMarks, handoff.WorkspaceStatus = map[string]string{}, map[string]string{}
				}
				handoff.WorkspaceMarks[claimID], handoff.WorkspaceStatus[claimID] = mark, status
			}
		}
		// A worktree is claimed for a step that declared it will write one. A
		// proposal-only step is handed no worktree, so it cannot quietly share
		// one with another step that is running beside it.
		if step.Effects.Class == "workspace_write" {
			claimBinding, err = e.prepareClaimRunBinding(ctx, r.ID, "", 0)
			if err != nil {
				return err
			}
			claim := claimBinding.Claim
			handoff.ClaimID, handoff.ClaimGeneration = claim.ID, claim.Generation
			if version == AssistedSessionWorkspaceVersion || version == AssistedSessionDecisionVersion || timedEdition(version) {
				handoff.WorkspaceMode = claimMode(claim)
			}
			if version == AssistedSessionTreeVersion || ((version == AssistedSessionDecisionVersion || timedEdition(version)) && len(step.WorkspaceTrees) != 0) {
				handoff.WorkspaceMode = claimMode(claim)
				trees, rollback, err := e.prepareWorkspaceTrees(r, step, inputs, claim)
				if err != nil {
					return e.failPreparation(ctx, r, v, p, a, err, "workspace_tree_preparation_failed")
				}
				treeRelease, handoff.WorkspaceTrees = rollback, trees
			}
		}
	}
	pin, blocked, err := e.admissionGate(ctx)
	if err != nil {
		return err
	}
	packagePin, packageBlocked, err := e.revokedPin(ctx, r)
	if err != nil {
		return err
	}
	if blocked == nil {
		blocked = packageBlocked
	}
	pins := []local.ControlPin{}
	if packagePin != nil {
		pins = append(pins, *packagePin)
	}
	var claimMutation func(local.AuthoritySnapshot, Observation) (json.RawMessage, error)
	var ownershipCut *int64
	if claimBinding != nil {
		if pin != nil {
			pins = append(pins, *pin)
		}
		pin, claimMutation = &claimBinding.Pin, claimBinding.mutate
		ownershipCut = claimBinding.ReadCut
	}
	inputWrites, err := e.captureInputAttachments(ctx, r, attemptID, workspace, handoff, manifest)
	if err != nil {
		return err
	}
	payload := map[string]any{"attempt_id": attemptID, "envelope_digest": rawDigest(envelopeBytes), "reservation_id": reservationID}
	if placement != nil {
		payload["test_placement"] = placement
	}
	_, err = e.applyWithReadCut(ctx, ownershipCut, pin, pins, nil, claimMutation, nil, e.owner, commandID, r.ID, "attempt.admitted", payload, &v.Snapshot.Version, local.CommandCAS, func(r *Run, s local.Snapshot, obs Observation) (local.Change, error) {
		if blocked != nil {
			return local.Change{}, blocked
		}
		// Running work in another scope is that scope's business. What bounds
		// admission is this scope having work of its own and the simultaneity
		// the Run itself declared; the authority's slots are enforced by the
		// slot table in this same transaction.
		simultaneous, err := r.declaredParallelism()
		if err != nil {
			return local.Change{}, err
		}
		if r.admissionsBlockedFor(a.InvocationID) || r.cancelRequestedFor(a.InvocationID) || r.HasUnresolvedEffects || r.activeIn(a.InvocationID) != "" || r.ActiveCheckID != "" || r.executingAttempts() >= simultaneous {
			return local.Change{}, local.Reject("admission_blocked", "restriction or unsettled work prevents admission")
		}
		stepState := r.Steps[a.StepID]
		if stepState == nil || stepState.Status != "ready" {
			return local.Change{}, local.Reject("step_conflict", "step is not ready")
		}
		if r.PendingAcceptance != nil {
			if !pendingPassed(*r, "step_input", a.ID) || !maps.Equal(inputs, r.PendingAcceptance.Bindings) {
				return local.Change{}, local.Reject("acceptance_blocked", "step inputs differ from the checked boundary")
			}
			r.PendingAcceptance = nil
		}
		deadline, dispatchDeadline := created, created
		deadline.MonotonicMS += cfg.TimeoutMS
		dispatchDeadline.MonotonicMS += dispatchWindow.Milliseconds()
		deadline.UTC = attemptDeadline
		dispatchDeadline.UTC = dispatchNotAfter
		if handoff != nil {
			// The host's working window opens when the envelope is handed over.
			// Canonicalizing context, materializing the workspace and claiming a
			// worktree is the authority's time, not the host's, and the pilot
			// measured it running 32 ms before anyone held the envelope. Only the
			// assisted branch may move the anchor: a native attempt is dispatched
			// later and verifyWorkspace re-reads its envelope byte for byte.
			handed, err := sessionDeadline(obs, cfg.TimeoutMS)
			if err != nil {
				return local.Change{}, err
			}
			deadline, dispatchDeadline = handed, handed
			handoff.Handed, handoff.DeadlineTrust = obs, obs.UTCTrust
		}
		r.Attempts[attemptID] = &Attempt{Session: handoff, ID: attemptID, StepID: a.StepID, ActivationID: a.ID, Status: "pending", AdmissionID: admissionID, ReservationID: reservationID, AdmittedVersion: s.Version + 1, ControlEpoch: r.ControlEpoch, Envelope: envelopeBytes, EnvelopeDigest: rawDigest(envelopeBytes), Workspace: workspace, Context: manifest, Admitted: obs, Deadline: deadline, DispatchDeadline: dispatchDeadline, TestPlacement: placement}
		if timedSession(r.Attempts[attemptID]) {
			if err := recordTimedDelivery(r.Attempts[attemptID], obs); err != nil {
				return local.Change{}, err
			}
		}
		if err := r.bindOwnerAttempt(a, attemptID); err != nil {
			return local.Change{}, err
		}
		stepState.AttemptIDs = append(stepState.AttemptIDs, attemptID)
		// Attempts accumulate: another scope's running work is not this one's,
		// and replacing the set would silently drop an admitted attempt.
		r.Active = append(append([]string{}, r.Active...), attemptID)
		slices.Sort(r.Active)
		if err := r.setReadyFor(a.InvocationID, []string{}); err != nil {
			return local.Change{}, err
		}
		if err := r.setInvocationStatus(a.InvocationID, "running", nil); err != nil {
			return local.Change{}, err
		}
		claims := r.resourcesFor(a.ID)
		if placement != nil && placement.Provider != "" {
			claims = slices.DeleteFunc(claims, func(claim local.ResourceClaim) bool { return claim.Name == testLocalResource })
		}
		change := local.Change{AcquireSlot: attemptID, AcquireResources: claims}
		if isInvocationState(r.SchemaVersion) {
			data, err := canonical(map[string]any{"attempt_id": attemptID, "step_instance_id": a.StepID, "stage_activation_id": a.ID, "workflow_invocation_id": a.InvocationID, "envelope_digest": r.Attempts[attemptID].EnvelopeDigest, "observation": obs})
			if err != nil {
				return local.Change{}, err
			}
			change.Events = []local.EventInput{{Type: "attempt.admitted", Version: 1, Data: data}}
		}
		return change, nil
	}, inputWrites...)
	if err == nil {
		treeAdmitted = true
	}
	return err
}

// No Attempt or execution slot exists yet. A binding/materialization failure
// can take a declared error path, but admission, budget and stop rejections
// cannot be caught here to bypass their guards.
func (e *Engine) failPreparation(ctx context.Context, loaded Run, view local.ReadView, p *flow.Plan, activation *Activation, cause error, fallback string) error {
	if loaded.Profile != flow.CoreProfile {
		return cause
	}
	if activation == nil {
		return local.ErrIntegrity
	}
	commandID, code := newID("command"), driverFailureCode(cause, fallback)
	if isContextState(loaded.SchemaVersion) {
		var problem *flow.Problem
		if errors.As(cause, &problem) {
			code = problem.Code
		}
	}
	_, err := e.apply(ctx, e.owner, commandID, loaded.ID, "stage.failed", map[string]any{"stage_activation_id": activation.ID, "failure": code, "execution": "not_admitted"}, &view.Snapshot.Version, local.CommandCAS, func(r *Run, s local.Snapshot, obs Observation) (local.Change, error) {
		a := r.Activations[activation.ID]
		if a == nil || a.Status != "ready" || r.admissionsBlockedFor(a.InvocationID) || r.cancelRequestedFor(a.InvocationID) || r.HasUnresolvedEffects || r.activeIn(a.InvocationID) != "" {
			return local.Change{}, local.Reject("stage_conflict", "preparation no longer owns a ready stage")
		}
		if r.PendingAcceptance != nil {
			if r.PendingAcceptance.ActivationID != a.ID || r.PendingAcceptance.Status != "passed" {
				return local.Change{}, local.Reject("acceptance_blocked", "another boundary owns preparation")
			}
			r.PendingAcceptance = nil
		}
		category := "executor"
		if a.Kind == "step" {
			step := r.Steps[a.StepID]
			if step == nil || len(step.AttemptIDs) != 0 {
				return local.Change{}, local.Reject("stage_conflict", "preparation failure cannot settle an admitted attempt")
			}
			step.Status, step.Settled = "failed", &obs
		} else if (a.Kind == "finish" || a.Kind == "call" || a.Kind == "repeat" || a.Kind == flow.OwnerAttemptStage || a.Kind == "wait" || fanOut(a.Kind)) && a.StepID == "" {
			category = "workflow"
		} else {
			return local.Change{}, local.Reject("stage_conflict", "unsupported preparation activation")
		}
		a.Status, a.Settled = "failed", &obs
		if err := r.failInvocation(a.InvocationID, obs); err != nil {
			return local.Change{}, err
		}
		// One sentence for every preparation failure said only that one had
		// happened. Where the refusal wrote its own detail — which file, which
		// binding — that is the answer, and it is engine-authored, so it
		// carries no foreign text into the record.
		message := "Stage binding or preparation failed without an execution admission"
		if detail := refusalDetail(leafError(cause)); detail != "" {
			message = detail
		}
		if err := recordDiagnostic(r, Diagnostic{ID: derivedID("diagnostic", r.ID, commandID, "preparation", code), RunID: r.ID, ActivationID: a.ID, Origin: "core", Severity: "error", Code: code, Category: category, Phase: "preparation", Message: message, Observed: obs, CauseRefs: []string{}}); err != nil {
			return local.Change{}, err
		}
		event, handled, err := routeKnownError(r, p, a.ID, "", code, obs)
		if err != nil {
			return local.Change{}, err
		}
		data, err := canonical(map[string]any{"stage_activation_id": a.ID, "failure": code, "execution": "not_admitted", "observation": obs})
		change := local.Change{Events: []local.EventInput{{Type: "stage.failed", Version: local.EventVersion, Data: data}}}
		if handled {
			change.Events = append(change.Events, event)
		}
		return change, err
	})
	return err
}

func (e *Engine) prepareWorkspace(r Run, ref flow.Ref, step flow.StepDefinition, name string, manifest ContextManifest, manifestBytes []byte) (string, error) {
	workspace, err := e.prepareExecutorWorkspace(r.Executors[executorKey(r, ref, step.ID)], name, manifest, manifestBytes, nil)
	if err != nil {
		return workspace, err
	}
	return workspace, e.writeWorkspaceTreeGuide(workspace, step)
}

func (e *Engine) prepareExecutorWorkspace(executor PinnedExecutor, name string, manifest ContextManifest, manifestBytes []byte, prepared map[ArtifactRef]Artifact) (string, error) {
	project, err := os.OpenRoot(e.Root)
	if err != nil {
		return "", err
	}
	defer project.Close()
	workRoot, err := project.OpenRoot(e.Config.Configuration.WorkspaceRoot)
	if err != nil {
		return "", err
	}
	defer workRoot.Close()
	if err := workRoot.Mkdir(name, 0700); err != nil {
		return "", err
	}
	work, err := workRoot.OpenRoot(name)
	if err != nil {
		return "", err
	}
	defer work.Close()
	for _, dir := range []string{"inputs", "outputs", "tmp"} {
		if err := work.Mkdir(dir, 0700); err != nil {
			return "", err
		}
	}
	workspace := filepath.Join(e.Root, e.Config.Configuration.WorkspaceRoot, name)
	materialized := []LocalPort{}
	if manifest.SchemaVersion == "local-context/2" {
		if manifest.Manifest == nil || manifest.Rendering == nil {
			return "", local.ErrIntegrity
		}
		if err := work.MkdirAll("context/sources", 0700); err != nil {
			return "", err
		}
		materialized = append(materialized, *manifest.Manifest, *manifest.Rendering)
		materialized = append(materialized, manifest.Sources...)
	} else {
		for _, port := range manifest.Inputs {
			materialized = append(materialized, port)
		}
	}
	for _, port := range materialized {
		a, _, err := e.contextArtifact(port.Ref, prepared)
		if err != nil {
			return "", err
		}
		if err := e.Blobs.Export(local.BlobRef{Digest: a.Digest, Size: a.SizeBytes}, workspace, port.Path); err != nil {
			return "", err
		}
	}
	for target, blob := range executor.Files {
		dir := filepath.Dir(target)
		if dir != "." {
			if err := work.MkdirAll(dir, 0700); err != nil {
				return "", err
			}
		}
		if err := e.Blobs.Export(blob, workspace, target); err != nil {
			return "", err
		}
	}
	if err := writeExclusive(filepath.Join(workspace, "context.json"), manifestBytes); err != nil {
		return "", err
	}
	return workspace, nil
}

func driverFailureCode(err error, fallback string) string {
	if err == nil {
		return fallback
	}
	var rejection *local.Rejection
	if errors.As(err, &rejection) {
		return rejection.Code
	}
	var problem *flow.Problem
	if errors.As(err, &problem) {
		return problem.Code
	}
	// A refusal raised with a stable code and no message is the same refusal.
	// Recorded under the generic failure instead, a diagnostic keeps the phase
	// and loses what the driver already knew went wrong.
	if code, _, _ := strings.Cut(leafError(err).Error(), ":"); validProblemCode(code) {
		return code
	}
	return fallback
}

// deadlineClockSlewAllowance is how far the wall clock may lag the monotonic
// clock within one session before that reads as a reset. The lag cannot buy
// execution -- the monotonic allowance governs and the wall clock can only
// shorten it -- so the check is a tamper signal, and a signal that fires on
// ordinary discipline is noise: a laptop's wall clock is slewed by NTP a few
// milliseconds a minute, and a 2 ms allowance killed a tests program 58 s into
// its half hour with deadline_clock_rollback on a first battle Run. A reset
// worth refusing moves the clock by seconds or more.
const deadlineClockSlewAllowance = 5 * time.Second

// remainingBudget never reconstructs a monotonic deadline from a wall date.
// The unqualified wall clock can only shorten a same-session allowance; an
// apparent rollback beyond deadlineClockSlewAllowance is refused. Across
// sessions only explicitly trusted UTC bounds can authorize more execution.
func remainingBudget(admitted, deadline, now Observation) (time.Duration, error) {
	expired := func() (time.Duration, error) {
		return 0, local.Reject("attempt_deadline_expired", "admitted deadline has expired")
	}
	unqualified := func() (time.Duration, error) {
		return 0, local.Reject("deadline_clock_unqualified", "deadline cannot be compared in this clock domain")
	}
	startUTC, err := time.Parse(time.RFC3339Nano, admitted.UTC)
	if err != nil {
		return unqualified()
	}
	dueUTC, err := time.Parse(time.RFC3339Nano, deadline.UTC)
	if err != nil {
		return unqualified()
	}
	nowUTC, err := time.Parse(time.RFC3339Nano, now.UTC)
	if err != nil {
		return unqualified()
	}
	if !nowUTC.Before(dueUTC) {
		return expired()
	}
	wall := dueUTC.Sub(nowUTC)
	if nowUTC.Before(startUTC.Add(-2*time.Millisecond)) || wall > time.Hour {
		return unqualified()
	}
	sameClock := func(a, b Observation) bool {
		return a.Session != "" && a.Session == b.Session && a.Source != "" && a.Source == b.Source &&
			slices.Contains([]string{"includes_suspend", "excludes_suspend", "excludes_suspend_on_darwin"}, a.SuspendBasis) && a.SuspendBasis == b.SuspendBasis
	}
	if !sameClock(admitted, deadline) || !sameClock(deadline, now) {
		if admitted.UTCTrust != "trusted" || deadline.UTCTrust != "trusted" || now.UTCTrust != "trusted" {
			return unqualified()
		}
		return wall, nil
	}
	if now.MonotonicMS < admitted.MonotonicMS || admitted.MonotonicMS < 0 {
		return unqualified()
	}
	if deadline.MonotonicMS <= now.MonotonicMS {
		return expired()
	}
	ms := deadline.MonotonicMS - now.MonotonicMS
	if ms > int64(time.Hour/time.Millisecond) {
		return unqualified()
	}
	monotonic := time.Duration(ms) * time.Millisecond
	if wall > monotonic+deadlineClockSlewAllowance {
		return 0, local.Reject("deadline_clock_rollback", "wall clock moved backwards relative to the admitted clock by more than "+deadlineClockSlewAllowance.String())
	}
	return min(monotonic, wall), nil
}

func verifyWorkspace(a *Attempt, executor PinnedExecutor) error {
	if rawDigest(a.Envelope) != a.EnvelopeDigest || flow.ValidateProtocol("ExecutionEnvelope", a.Envelope) != nil {
		return local.Reject("envelope_drift", "admitted envelope no longer validates")
	}
	// A subset decoder reads already schema-validated v1 fields; it adds no
	// fields or alternate worker wire contract.
	var envelope struct {
		Context          ArtifactRef            `json:"context_manifest_ref"`
		Deadline         string                 `json:"attempt_deadline"`
		DispatchDeadline string                 `json:"dispatch_not_after"`
		Inputs           map[string]ArtifactRef `json:"input_artifacts"`
	}
	if err := json.Unmarshal(a.Envelope, &envelope); err != nil || envelope.Deadline != a.Deadline.UTC || envelope.DispatchDeadline != a.DispatchDeadline.UTC {
		return local.Reject("envelope_drift", "admitted deadline fields differ")
	}
	manifest, err := canonical(a.Context)
	if err != nil {
		return local.Reject("context_manifest_drift", "admitted context cannot be encoded")
	}
	materialized, err := readLocal(a.Workspace, "context.json", MaxDefinitionBytes)
	if err != nil || !bytes.Equal(materialized, manifest) {
		return local.Reject("context_manifest_drift", "materialized context differs from the admitted manifest")
	}
	if a.Context.SchemaVersion == "local-context/2" {
		if err := verifyFullWorkspaceContext(a.Workspace, a.Context, envelope.Context, envelope.Inputs, executor.ContextProfile); err != nil {
			return err
		}
	} else if a.Context.SchemaVersion != "local-context/1" || executor.ContextProfile != nil || rawDigest(materialized) != envelope.Context.Digest {
		return local.Reject("context_manifest_drift", "local context transport differs from its pinned adapter contract")
	}
	for _, port := range a.Context.Inputs {
		data, err := readLocal(a.Workspace, port.Path, MaxArtifactBytes)
		if err != nil || rawDigest(data) != port.Ref.Digest {
			return local.Reject("workspace_input_drift", "materialized input differs from admitted bytes")
		}
	}
	for path, blob := range executor.Files {
		data, err := readLocal(a.Workspace, path, MaxArtifactBytes)
		if err != nil || rawDigest(data) != blob.Digest || int64(len(data)) != blob.Size {
			return local.Reject("workspace_script_drift", "materialized executor file differs from pinned bytes")
		}
	}
	return nil
}

func (e *Engine) executePending(ctx context.Context, r Run, v local.ReadView, a *Attempt, socket string) error {
	// Only this foreground owner can assert no spawn on these paths. Recovery
	// never calls this function after a persisted dispatch boundary.
	tokenHash := ""
	failBeforeStart := func(code string) error {
		if ctx.Err() != nil {
			if err := e.requestDriverCancellation(r.ID); err != nil {
				return err
			}
		}
		settleCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return e.settleUnstarted(settleCtx, r.ID, a.ID, tokenHash, code)
	}
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return failBeforeStart("launch_identity_unavailable")
	}
	token := hex.EncodeToString(nonce[:])
	tokenHash = rawDigest([]byte(token))
	activation := r.Activations[a.ActivationID]
	if activation == nil {
		return failBeforeStart("activation_missing")
	}
	p, err := r.planFor(activation.InvocationID)
	if err != nil {
		return failBeforeStart("pinned_plan_invalid")
	}
	step := p.Steps[activation.StageID]
	executor := r.Executors[executorKey(r, p.Workflow.Definition.Stages[activation.StageID].StepRef, step.ID)]
	// Verify all materialized bytes immediately before the durable dispatch boundary.
	if err := verifyWorkspace(a, executor); err != nil {
		return failBeforeStart(driverFailureCode(err, "workspace_validation_failed"))
	}
	placementEnv, err := testProviderEnvironment(r, a)
	if err != nil {
		return errors.Join(err, failBeforeStart(driverFailureCode(err, "test_offload_profile_unavailable")))
	}
	// The declared sources are read here, at the moment of dispatch, and never
	// when the binding was sealed: a value read at launch would sit in the
	// Run's saved state and in every document made from it. A refusal here
	// settles the attempt unstarted with its own code, so the Run says which
	// variable was missing instead of the program failing on authentication
	// several minutes in.
	fromSources, err := resolveEnvironmentSources(executor.Config)
	if err != nil {
		if refusal := failBeforeStart("execution_environment_unavailable"); refusal != nil {
			return errors.Join(err, refusal)
		}
		return err
	}
	var remaining time.Duration
	dispatch, err := e.apply(ctx, e.owner, newID("command"), r.ID, "attempt.dispatching", map[string]any{"attempt_id": a.ID}, &v.Snapshot.Version, local.CommandCAS, func(r *Run, s local.Snapshot, obs Observation) (local.Change, error) {
		current := r.Attempts[a.ID]
		if current == nil || current.Dispatch != nil || current.Status != "pending" || r.admissionsBlockedFor(activation.InvocationID) || r.cancelRequestedFor(activation.InvocationID) {
			return local.Change{}, local.Reject("dispatch_blocked", "attempt changed or is restricted")
		}
		if _, err := remainingBudget(current.Admitted, current.DispatchDeadline, obs); err != nil {
			return local.Change{}, err
		}
		var err error
		remaining, err = remainingBudget(current.Admitted, current.Deadline, obs)
		if err != nil {
			return local.Change{}, err
		}
		current.Dispatch = &obs
		current.Status = "dispatching"
		current.TokenHash = tokenHash
		data, err := canonical(map[string]any{"observation": obs, "attempt_id": current.ID, "admission_control_epoch": current.ControlEpoch, "dispatch_control_epoch": r.ControlEpoch})
		return local.Change{Events: []local.EventInput{{Type: "attempt.dispatching", Version: 1, Data: data}}}, err
	})
	if err != nil {
		// A concurrent pause may leave an undispatched admission waiting. It
		// must not become a worker failure solely because run CAS advanced.
		current, _, readErr := e.load(context.Background(), r.ID)
		if readErr != nil {
			return errors.Join(err, readErr)
		}
		pending := current.Attempts[a.ID]
		if pending != nil && pending.Dispatch == nil && current.admissionsBlockedFor(activation.InvocationID) && !current.cancelRequestedFor(activation.InvocationID) && ctx.Err() == nil {
			return nil
		}
		return failBeforeStart(driverFailureCode(err, "dispatch_failed"))
	}
	remaining, err = remainingBudget(a.Admitted, a.Deadline, e.clock.now())
	if err != nil {
		return failBeforeStart(driverFailureCode(err, "deadline_unavailable"))
	}
	// This timer starts before runner hashing/setup. RunProcess's own runtime
	// limit is an additional bound, never a fresh full configured timeout.
	processCtx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	watchDone := make(chan struct{})
	watchExited := make(chan struct{})
	var watchErr error
	// The watcher belongs to this call and must not outlive it. Its job is to
	// cancel the Run when the caller is interrupted; left running by an early
	// return it does that later, to a Run that has moved on, naming a driver
	// that finished long ago. Once, so the ordinary path may still stop it
	// where it always did — before the settlement reads watchErr.
	stopWatch := sync.OnceFunc(func() {
		close(watchDone)
		<-watchExited
	})
	defer stopWatch()
	go func() {
		defer close(watchExited)
		deadline := time.Now().Add(remaining)
		timer := time.NewTimer(remaining)
		defer timer.Stop()
		ticker := time.NewTicker(watchInterval)
		defer ticker.Stop()
		// The dispatch transaction just checked cancellation for this scope.
		// Read the full state only when a subsequent observation advances it.
		version, sequence := dispatch.Receipt.Version, dispatch.Receipt.EventSeq
		for {
			select {
			case <-watchDone:
				return
			case <-timer.C:
				cancel(local.Reject("attempt_deadline_expired", "admitted attempt deadline expired"))
				return
			case <-ctx.Done():
				// Stop is durable before cancellation is reported as settled.
				// Signal promptly even if the control database is unavailable.
				cancel(ctx.Err())
				watchErr = e.requestDriverCancellation(r.ID)
				return
			case <-ticker.C:
				budget, err := remainingBudget(a.Admitted, a.Deadline, e.clock.now())
				if err != nil {
					cancel(err)
					return
				}
				// A wall-clock advance (including sleep on Darwin) may shorten
				// the bound. A later rollback never extends the tightened timer.
				if next := time.Now().Add(budget); next.Before(deadline) {
					deadline = next
					timer.Reset(time.Until(deadline))
				}
				// Ask what the stored state is before reading it: an idle wait
				// then costs one indexed row, not a full state decode.
				readCtx, readCancel := context.WithTimeout(context.Background(), time.Second)
				currentVersion, currentSequence, err := e.Store.Revision(readCtx, r.ID)
				if err == nil && (currentVersion != version || currentSequence != sequence) {
					version, sequence = currentVersion, currentSequence
					var current Run
					current, err = e.liveRun(readCtx, r.ID)
					if err == nil && current.cancelRequestedFor(activation.InvocationID) {
						readCancel()
						cancel(context.Canceled)
						return
					}
				}
				readCancel()
				if err != nil {
					cancel(local.Reject("control_observation_failed", "cannot observe current cancellation state"))
					return
				}
			}
		}
	}()
	env := map[string]string{"PATH": "/usr/bin:/bin", "LANG": "C.UTF-8", "TMPDIR": filepath.Join(a.Workspace, "tmp"), "PRIFLY_SOCKET": socket, "PRIFLY_TOKEN": token, "PRIFLY_CONTEXT_FILE": filepath.Join(a.Workspace, "context.json"), "PRIFLY_RUN_ID": r.ID, "PRIFLY_STEP_ID": a.StepID, "PRIFLY_ATTEMPT_ID": a.ID}
	for name, value := range executor.Config.Environment {
		env[name] = value
	}
	for name, value := range fromSources {
		env[name] = value
	}
	for name, value := range placementEnv {
		env[name] = value
	}
	// A program is handed the Run's claimed repository workspace the way a host
	// is: a tests program has to run the project's suite in the tree the write
	// steps produced, and guessing the path from claim naming is a workaround.
	// The path travels in the process environment, beside the socket and the
	// context file, because context.json is a published contract. A step
	// permitted no workspace effect is measured on the same mark a host's
	// report is, so the program cannot change the tree it was shown.
	boundary, err := e.processWorkspaceBoundary(ctx, r, step)
	if err != nil {
		stopWatch()
		return errors.Join(watchErr, failBeforeStart(driverFailureCode(err, "workspace_validation_failed")))
	}
	if boundary.path != "" {
		env["PRIFLY_REPOSITORY_WORKSPACE"], env["PRIFLY_CLAIM_ID"] = boundary.path, boundary.claimID
	}
	// Only a program whose sealed executor opened its output hands it on; for
	// every other one no copy readable beside the Run is ever made.
	var liveOutput func(local.OutputDelivery) error
	if executor.Config.LiveOutput && isLiveOutputState(r.SchemaVersion) {
		liveOutput = func(d local.OutputDelivery) error {
			putCtx, putCancel := context.WithTimeout(context.Background(), progressWriteDeadline)
			defer putCancel()
			chunk := local.AttemptOutput{Stream: d.Stream, Offset: d.Offset, Data: d.Data, Observed: d.At.UTC(), LaunchID: d.LaunchID}
			return retryOnBusy(putCtx, func() error { return e.Store.PutAttemptOutput(putCtx, r.ID, a.ID, chunk) })
		}
	}
	outcome, runErr := local.RunProcess(processCtx, local.ProcessSpec{Executable: executor.Config.Executable, ExecutableDigest: executor.ExecutableDigest, Args: executor.Config.Args, Dir: a.Workspace, Env: env, Envelope: a.Envelope, MaxRuntime: remaining, GracePeriod: time.Duration(executor.Config.GraceMS) * time.Millisecond, KillWait: 2 * time.Second, MaxStdoutBytes: programOutputLimit(executor.Config), MaxStderrBytes: programOutputLimit(executor.Config), MaxResultBytes: 1 << 20, Output: liveOutput, BeforeStart: func() error {
		readCtx, readCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer readCancel()
		current, err := e.liveRun(readCtx, r.ID)
		if err != nil {
			return err
		}
		attempt := current.Attempts[a.ID]
		if attempt == nil || attempt.Dispatch == nil || attempt.Settled != nil || attempt.Started != nil || attempt.TokenHash != tokenHash || !slices.Contains(current.Active, a.ID) {
			return local.Reject("dispatch_ownership_lost", "attempt no longer belongs to this launch")
		}
		if current.cancelRequestedFor(activation.InvocationID) {
			return local.Reject("cancelled", "cancellation committed before process start")
		}
		// Pause/epoch changes after dispatch do not revoke this admitted work.
		now := e.clock.now()
		if _, err := remainingBudget(attempt.Admitted, attempt.DispatchDeadline, now); err != nil {
			return err
		}
		_, err = remainingBudget(attempt.Admitted, attempt.Deadline, now)
		return err
	}, Progress: func(d local.ProgressDelivery) error {
		// A report is a diagnostic beside the Run, not a Run change: it moves no
		// version or deadline. It runs on the process loop, so it is bounded
		// well below the observation deadline; a busy store is tried again with
		// the next report rather than holding the loop.
		putCtx, putCancel := context.WithTimeout(context.Background(), progressWriteDeadline)
		defer putCancel()
		record := local.AttemptProgress{RunID: r.ID, AttemptID: a.ID, LaunchID: d.LaunchID, Observed: d.At.UTC(), Accepted: d.Accepted, Rejected: d.Rejected, Truncated: d.Truncated}
		if d.Latest != nil {
			record.Progress = *d.Latest
		}
		return retryOnBusy(putCtx, func() error { return e.Store.PutAttemptProgress(putCtx, record) })
	}}, func(observation local.ProcessObservation) error {
		observeCtx, observeCancel := context.WithTimeout(context.Background(), observationDeadline)
		defer observeCancel()
		return e.observe(observeCtx, r.ID, a.ID, observation)
	})
	stopWatch()
	if ctx.Err() != nil && watchErr == nil {
		watchErr = e.requestDriverCancellation(r.ID)
	}
	if cause := context.Cause(processCtx); cause != nil && (outcome.StopReason == "" || outcome.StopReason == "cancelled") {
		outcome.StopReason = driverFailureCode(cause, "cancelled")
	}
	if !outcome.Started {
		code := driverFailureCode(runErr, "executor_start_failed")
		if outcome.StopReason != "" {
			code = outcome.StopReason
		}
		return errors.Join(watchErr, failBeforeStart(code))
	}
	effectDetail := ""
	if outcome.StopReason == "" {
		changed, err := boundary.changes(ctx, e)
		switch {
		case err != nil:
			outcome.StopReason, effectDetail = "workspace_mark_unreadable", err.Error()
		case changed != "":
			outcome.StopReason, effectDetail = "effect_not_permitted", changed
		}
	}
	settleCtx, settleCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer settleCancel()
	actor := "runner:" + strings.TrimPrefix(a.ID, "attempt:")
	return errors.Join(watchErr, e.settleWith(settleCtx, r.ID, a.ID, settlementEvidence{Kind: "process", Outcome: &outcome, Actor: actor, CommandID: newID("command"), EffectDetail: effectDetail}, runErr))
}

// exitCodeText names an exit code, including the case where the process was
// settled without one: "unknown" is an answer, an invented zero is not.
func exitCodeText(code *int) string {
	if code == nil {
		return "without a recorded code"
	}
	return strconv.Itoa(*code)
}

// dispatchWindow bounds how long an admitted attempt may sit between its
// dispatch record and its actual launch. It is not the step's own timeout: it
// only says how long a launch may take to begin.
const dispatchWindow = 30 * time.Second

// observationDeadline bounds recording one process observation. It is longer
// than the store's busy timeout on purpose: a concurrent writer must be waited
// out and retried, because a dropped observation costs the worker its evidence.
const observationDeadline = 15 * time.Second

// progressWriteDeadline bounds recording one progress report. It is short
// because the write runs on the loop that also watches the process.
const progressWriteDeadline = 2 * time.Second

// retryOnBusy repeats a write that SQLite refused because another writer held
// the database. The observation it carries has nowhere else to go: dropping it
// turns a live worker into an unexplained failure, so it is retried for as long
// as the caller's own context allows.
func retryOnBusy(ctx context.Context, write func() error) error {
	const busyRetryInterval = 50 * time.Millisecond
	for {
		err := write()
		if !local.IsBusy(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(busyRetryInterval):
		}
	}
}

func (e *Engine) observe(ctx context.Context, runID, attemptID string, o local.ProcessObservation) error {
	return retryOnBusy(ctx, func() error { return e.observeOnce(ctx, runID, attemptID, o) })
}

func (e *Engine) observeOnce(ctx context.Context, runID, attemptID string, o local.ProcessObservation) error {
	if o.Kind == "result_candidate" {
		return e.observeResult(ctx, runID, attemptID, o)
	}
	eventType := "attempt.observed"
	if o.Kind == "start_returned" {
		eventType = "attempt.started"
	}
	_, err := e.apply(ctx, "runner:"+strings.TrimPrefix(attemptID, "attempt:"), newID("command"), runID, eventType, map[string]any{"attempt_id": attemptID, "kind": o.Kind}, nil, local.CommandGuarded, func(r *Run, s local.Snapshot, obs Observation) (local.Change, error) {
		a := r.Attempts[attemptID]
		if a == nil || a.Dispatch == nil || a.Settled != nil || r.HasUnresolvedEffects || !slices.Contains(r.Active, attemptID) {
			return local.Change{}, local.Reject("stale_attempt", "observation does not own active attempt")
		}
		switch o.Kind {
		case "start_returned":
			if a.Started != nil {
				return local.Change{}, local.Reject("duplicate_start", "attempt already has a started process")
			}
			a.Started = &obs
			a.Process = &o.Identity
			a.Status = "running"
			r.Steps[a.StepID].Status = "running"
			r.Activations[a.ActivationID].Status = "running"
		case "group_empty":
			a.ExecutorEnd = &obs
			a.Status = "verifying"
			r.Steps[a.StepID].Status = "verifying"
			r.Activations[a.ActivationID].Status = "verifying"
		case "term_sent", "kill_sent":
			a.Status = "stopping"
			r.Steps[a.StepID].Status = "stopping"
			r.Activations[a.ActivationID].Status = "stopping"
		}
		data, _ := canonical(map[string]any{"observation": obs, "process_observation": o, "attempt_id": attemptID})
		return local.Change{Events: []local.EventInput{{Type: eventType, Version: 1, Data: data}}}, nil
	})
	return err
}

// watchInterval is how often a running attempt or check asks whether its Run
// changed. It is a control latency, not a deadline: the deadline has its own
// timer, and asking more often only re-read state nobody had written.
const watchInterval = 250 * time.Millisecond

const maxLateResultsPerRun = 32
const maxLateResultsPerAttempt = 4
const maxResultEvidenceBytes = 1 << 20

func resultIntakeOwner(r *Run, attemptID string, result Result) (*Attempt, error) {
	a := r.Attempts[attemptID]
	if a == nil || a.Dispatch == nil {
		return nil, local.Reject("stale_attempt", "result has no dispatched attempt")
	}
	if result.RunID != r.ID || result.AttemptID != attemptID || result.StepInstanceID != a.StepID || result.EnvelopeDigest != a.EnvelopeDigest {
		return nil, local.Reject("result_identity_mismatch", "candidate differs from the admitted attempt")
	}
	return a, nil
}

func resultDisposition(r *Run, a *Attempt, candidate []byte) (string, bool) {
	active := a.Settled == nil && !r.terminal() && !r.HasUnresolvedEffects && slices.Contains(r.Active, a.ID)
	if len(a.Candidate) > 0 && !bytes.Equal(a.Candidate, candidate) {
		return "conflicting", active
	}
	if !active {
		return "late", false
	}
	return "candidate", true
}

func resultEvidenceQuota(r *Run, attemptID string) error {
	total, own := 0, 0
	for _, d := range r.Diagnostics {
		if d.Phase == "result_intake" && (d.Code == "late_result" || d.Code == "conflicting_result") {
			total++
			if d.AttemptID == attemptID {
				own++
			}
		}
	}
	if total >= maxLateResultsPerRun || own >= maxLateResultsPerAttempt {
		return local.Reject("result_evidence_limit", "late/conflicting result evidence allowance is exhausted")
	}
	return nil
}

// A result receipt acknowledges intake, never semantic acceptance. Its identity
// is independent of delivery time so an exact retry remains a retry after the
// attempt settles. Raw bodies are restricted artifacts, not ordinary read DTOs.
func (e *Engine) observeResult(ctx context.Context, runID, attemptID string, o local.ProcessObservation) error {
	candidate, err := flow.Canonical(o.Result)
	if err != nil {
		return err
	}
	if len(candidate) > maxResultEvidenceBytes {
		return local.Reject("result_payload_limit", "result evidence exceeds the local byte allowance")
	}
	// The widest shape a StepResult may take, not the one any particular step
	// may return: intake happens before the step is resolved, and the step's
	// own declared result schema is what narrows it -- at settlement for a
	// program (driver) and at submission for an assisted session. Validating
	// the narrow contract here refused a verdict the author had declared their
	// step could return, before anything could read that declaration.
	if err := flow.ValidateProtocol("StepResultV2", candidate); err != nil {
		return err
	}
	var parsed Result
	if err := decode(candidate, &parsed); err != nil {
		return err
	}
	r, _, err := e.load(ctx, runID)
	if err != nil {
		return err
	}
	a, err := resultIntakeOwner(&r, attemptID, parsed)
	if err != nil {
		return err
	}
	digest := rawDigest(candidate)
	commandID := derivedID("command", "result-intake", runID, attemptID, digest)
	actor := "runner:" + strings.TrimPrefix(attemptID, "attempt:")
	payload := map[string]any{"attempt_id": attemptID, "kind": "result_candidate", "candidate_digest": digest}
	var evidence ArtifactRef
	// Current ownership is checked above even for retained receipts. A retry
	// neither reseals bytes nor needs the mutable source or an intact old workspace.
	_, lookupErr := e.Store.LookupReceipt(ctx, actor, commandID)
	if errors.Is(lookupErr, local.ErrNotFound) {
		if disposition, _ := resultDisposition(&r, a, candidate); disposition != "candidate" {
			if err := resultEvidenceQuota(&r, attemptID); err != nil {
				return err
			}
		}
		resultSchema := resultSchemaRefFor(&r, a)
		artifact, err := e.putArtifact(candidate, "json", &resultSchema, derivedID("artifact", "result-intake", runID, attemptID, digest), map[string]any{"kind": "authority", "authority_id": r.AuthorityID, "command_id": commandID, "port": "result_intake"}, nil, r.registry())
		if err != nil {
			return err
		}
		evidence = artifact.Ref()
	} else if lookupErr != nil {
		return lookupErr
	}
	_, err = e.apply(ctx, actor, commandID, runID, "attempt.result_candidate", payload, nil, local.CommandGuarded, func(r *Run, _ local.Snapshot, obs Observation) (local.Change, error) {
		a, err := resultIntakeOwner(r, attemptID, parsed)
		if err != nil {
			return local.Change{}, err
		}
		if evidence.ArtifactID == "" {
			return local.Change{}, local.ErrIntegrity // A retained receipt cannot disappear in F1.
		}
		disposition, active := resultDisposition(r, a, candidate)
		diagnosticIDs := []string{}
		if disposition != "candidate" {
			if err := resultEvidenceQuota(r, attemptID); err != nil {
				return local.Change{}, err
			}
			code := "late_result"
			if disposition == "conflicting" {
				code = "conflicting_result"
			}
			diagnosticID := derivedID("diagnostic", commandID)
			if err := recordDiagnostic(r, Diagnostic{ID: diagnosticID, RunID: r.ID, AttemptID: attemptID, Origin: "core", Severity: "warn", Code: code, Category: "executor", Phase: "result_intake", Message: "Result evidence was retained without replacing an accepted result", Observed: obs, CauseRefs: []string{evidence.ArtifactID}}); err != nil {
				return local.Change{}, err
			}
			diagnosticIDs = append(diagnosticIDs, diagnosticID)
		}
		if active {
			if disposition == "conflicting" {
				a.CandidateConflict = true
			} else if len(a.Candidate) == 0 {
				a.Candidate, a.CandidateAt = candidate, &obs
			}
		}
		data, err := canonical(map[string]any{"observation": obs, "process_observation": o, "attempt_id": attemptID, "candidate_digest": digest, "evidence_ref": evidence, "disposition": disposition})
		if err != nil {
			return local.Change{}, err
		}
		ack, err := canonical(map[string]any{"run_id": r.ID, "attempt_id": attemptID, "candidate_digest": digest, "evidence_ref": evidence, "disposition": disposition, "diagnostic_ids": diagnosticIDs})
		if err != nil {
			return local.Change{}, err
		}
		return local.Change{Events: []local.EventInput{{Type: "attempt.result_candidate", Version: 1, Data: data}}, Result: ack, RequireStorageBudget: disposition != "candidate"}, nil
	})
	return err
}

func (e *Engine) acceptedOutputs(r Run, a *Attempt, step flow.StepDefinition, p *flow.Plan, result Result) error {
	_, _, err := e.resultOutputs(r, a, step, p, result, false)
	return err
}

// outputProblem names the exact port an intake refusal is about, so a host
// corrects the report it sent instead of guessing which port was wrong.
func outputProblem(code, port, message string) error {
	return &flow.Problem{Code: code, Path: "/result/outputs/" + port, Message: message}
}

// readResultOutputs is the side-effect-free half of output intake: it checks
// the reported ports against the step and the admitted slots and returns the
// slot bytes, sealing nothing. Assisted intake runs it before a candidate is
// recorded, so a report that acceptance would reject is refused while its
// handoff is still awaiting instead of burning the attempt.
func (e *Engine) readResultOutputs(r Run, a *Attempt, step flow.StepDefinition, p *flow.Plan, result Result) (map[string][]byte, error) {
	if len(result.EvidenceRefs) > 0 || len(result.EffectReceiptRefs) > 0 {
		return nil, fault("unsupported_evidence", "local output checks do not trust worker-supplied external receipts")
	}
	for port, definition := range step.Outputs {
		if slices.Contains(definition.RequiredFor, result.Verdict) {
			if _, ok := result.Outputs[port]; !ok {
				return nil, outputProblem("output_required_missing", port, "this output port is required for the reported verdict and was not reported")
			}
		}
	}
	activation := r.Activations[a.ActivationID]
	if activation == nil {
		return nil, local.ErrIntegrity
	}
	contents := map[string][]byte{}
	for port, ref := range result.Outputs {
		definition, ok := step.Outputs[port]
		if !ok {
			return nil, outputProblem("output_port_undeclared", port, "this step declares no such output port")
		}
		// A captured port has no slot to compare against or read from: the
		// engine produced both its identity and its bytes, and they travel
		// beside the captured files.
		path := capturedManifestPath(port)
		if gitDiffOutput(step, port) {
			if ref.ArtifactID != outputArtifactID(a.ID, port) || ref.Revision != 1 || !gitDiffDigest.MatchString(ref.Digest) || a.Session == nil {
				return nil, outputProblem("output_identity_mismatch", port, "the result does not name the comparison captured by the authority")
			}
			path = gitDiffCapturePath(ref)
		} else if workspaceTreeBinding(step, port) == nil {
			slot := a.Context.Outputs[port]
			if ref.ArtifactID != slot.ArtifactID || ref.Revision != slot.Revision {
				return nil, outputProblem("output_identity_mismatch", port, "the reported artifact identity differs from the admitted output slot")
			}
			path = slot.Path
		} else if ref.ArtifactID != outputArtifactID(a.ID, port) || ref.Revision != 1 {
			return nil, outputProblem("output_identity_mismatch", port, "the reported artifact identity differs from the one the runtime sealed for this captured port")
		}
		limit := r.Executors[executorKey(r, p.Workflow.Definition.Stages[activation.StageID].StepRef, step.ID)].Config.MaxOutputBytes
		if limit == 0 && a.Session != nil {
			limit = MaxArtifactBytes
		}
		content, err := readLocal(a.Workspace, path, limit)
		if errors.Is(err, os.ErrNotExist) {
			return nil, outputProblem("output_slot_empty", port, "the admitted output slot holds no file")
		}
		if err != nil {
			return nil, err
		}
		if rawDigest(content) != ref.Digest {
			return nil, outputProblem("output_digest_mismatch", port, "the bytes in the admitted output slot do not match the reported digest")
		}
		if definition.Format == "json" {
			if err := p.ValidateJSON(*definition.SchemaRef, content); err != nil {
				return nil, err
			}
		}
		contents[port] = content
	}
	return contents, nil
}

func (e *Engine) resultOutputs(r Run, a *Attempt, step flow.StepDefinition, p *flow.Plan, result Result, deferred bool) (map[string]Artifact, string, error) {
	contents, err := e.readResultOutputs(r, a, step, p, result)
	if err != nil {
		return nil, "", err
	}
	// Check the exact digest-verified report before publishing outputs or
	// releasing the attempt for deferred acceptance.
	refusal, err := validateTestSettlement(contents["report"], a, &result)
	if err != nil {
		return nil, "", err
	}
	activation := r.Activations[a.ActivationID]
	if activation == nil {
		return nil, "", local.ErrIntegrity
	}
	outputs := map[string]Artifact{}
	for port, ref := range result.Outputs {
		definition := step.Outputs[port]
		slot := a.Context.Outputs[port]
		if gitDiffOutput(step, port) {
			slot.ArtifactID = ref.ArtifactID
		}
		data := contents[port]
		if workspaceTreeBinding(step, port) != nil {
			if deferred {
				return nil, "", fault("workspace_tree_deferred_acceptance_unsupported", "")
			}
			artifact, err := e.sealWorkspaceTreeOutput(r, a, step, definition, port, ref, data)
			if err != nil {
				return nil, "", err
			}
			if err := e.validatePortArtifact(p, definition.Port, artifact, data); err != nil {
				return nil, "", err
			}
			outputs[port] = artifact
			continue
		}
		producer := map[string]any{"kind": "step", "run_id": r.ID, "workflow_invocation_id": activation.InvocationID, "stage_activation_id": a.ActivationID, "step_instance_id": a.StepID, "attempt_id": a.ID, "port": port}
		var artifact Artifact
		if deferred {
			artifact, err = e.prepareArtifact(data, definition.Format, definition.SchemaRef, slot.ArtifactID, producer, nil, r.registry(), portMedia(definition.Port))
		} else {
			artifact, err = e.putArtifact(data, definition.Format, definition.SchemaRef, slot.ArtifactID, producer, nil, r.registry(), portMedia(definition.Port))
		}
		if err != nil {
			return nil, "", err
		}
		if artifact.Ref() != ref {
			return nil, "", outputProblem("output_seal_mismatch", port, "the sealed artifact identity differs from the reported one")
		}
		if err := e.validatePortArtifact(p, definition.Port, artifact, data); err != nil {
			return nil, "", err
		}
		outputs[port] = artifact
	}
	return outputs, refusal, nil
}

// settlementEvidence names what a settlement rests on. A managed attempt rests
// on observed process facts; an assisted attempt rests on the host's own
// report. Nothing may substitute one for the other: a fabricated ProcessOutcome
// would record an observation of a process that never existed.
type settlementEvidence struct {
	Kind      string
	Outcome   *local.ProcessOutcome
	Actor     string
	CommandID string
	// Failure names a settlement whose verdict is already known without
	// reading the attempt: recovery closes what it can prove, and does not
	// judge a saved result candidate it never owned.
	Failure string
	// EffectDetail names what a program changed in the workspace it was
	// shown when the outcome stopped for effect_not_permitted.
	EffectDetail string
}

func (e *Engine) settle(ctx context.Context, runID, attemptID string, outcome local.ProcessOutcome, runErr error) error {
	actor := "runner:" + strings.TrimPrefix(attemptID, "attempt:")
	return e.settleWith(ctx, runID, attemptID, settlementEvidence{Kind: "process", Outcome: &outcome, Actor: actor, CommandID: newID("command")}, runErr)
}

func (e *Engine) settleWith(ctx context.Context, runID, attemptID string, evidence settlementEvidence, runErr error) error {
	r, _, err := e.load(ctx, runID)
	if err != nil {
		return err
	}
	a := r.Attempts[attemptID]
	if a == nil {
		return errors.New("attempt missing")
	}
	activation := r.Activations[a.ActivationID]
	if activation == nil {
		return errors.New("attempt activation missing")
	}
	p, planErr := r.planFor(activation.InvocationID)
	var accepted *Result
	var refusal string
	var pending *PendingAcceptance
	var outputWrites []local.AuthorityMutation
	failure := evidence.Failure
	detail := ""
	outcome := evidence.Outcome
	uncertain := outcome != nil && (outcome.Uncertain || (outcome.Started && (!outcome.WaitReturned || !outcome.GroupEmpty)))
	if failure != "" {
		// The caller already read the evidence and named the failure.
	} else if uncertain {
		failure = "executor_settlement_unknown"
	} else if r.cancelRequestedFor(activation.InvocationID) {
		failure = "cancelled"
	} else if outcome != nil && !outcome.Started {
		failure = "executor_start_failed"
	} else if persistenceFailure(runErr) {
		// The authority could not record what it observed. That is this
		// authority failing, not a verdict about the worker, so no declared
		// error route answers it.
		failure = "authority_persistence_failed"
	} else if runErr != nil {
		failure = "executor_observation_failed"
	} else if outcome != nil && outcome.StopReason != "" {
		failure = outcome.StopReason
		if failure == "effect_not_permitted" {
			detail = evidence.EffectDetail
		}
	} else if outcome != nil && (outcome.ExitCode == nil || *outcome.ExitCode != 0) {
		failure = "nonzero_exit"
		// "inspect recorded evidence" sent a cold start looking for the
		// program's output, which this engine deliberately does not keep. The
		// refusal names the code it did record and the boundary of the rest.
		detail = "the program exited " + exitCodeText(outcome.ExitCode) + "; the engine keeps its exit code, stop reason and timings, not its own output"
	} else if outcome != nil && outcome.ResultError != "" || a.CandidateConflict {
		failure = "invalid_result"
	} else if len(a.Candidate) == 0 {
		failure = "missing_result"
	} else if planErr != nil {
		failure = "pinned_plan_invalid"
	} else {
		step := p.Steps[activation.StageID]
		var value Result
		if err := decode(a.Candidate, &value); err != nil {
			failure, detail = "invalid_result", err.Error()
		} else if err := p.ValidateJSON(step.ResultSchemaRef, a.Candidate); err != nil {
			failure, detail = "result_schema_invalid", err.Error()
		} else {
			deferred := isContextState(r.SchemaVersion) && hasStepAcceptanceChecks(step)
			var outputs map[string]Artifact
			outputs, refusal, err = e.resultOutputs(r, a, step, p, value, deferred)
			if err != nil {
				failure, detail = sealingClass(err, "invalid_output"), err.Error()
			} else if deferred {
				digest := rawDigest(a.Candidate)
				candidate := ArtifactRef{ArtifactID: derivedID("artifact", "result-intake", r.ID, a.ID, digest), Revision: 1, Digest: digest}
				if _, _, err = e.Artifact(candidate); err == nil {
					pending, err = newPendingAcceptance(r, p, "step_result", activation.InvocationID, activation.ID, a.ID, value.Outputs, outputs, &candidate, e.clock.now())
				}
				if err != nil {
					failure, detail = sealingClass(err, "result_evidence_invalid"), err.Error()
				} else if pending == nil {
					// All checked output ports were optional and absent. No check
					// is invented, but any other prepared outputs still publish.
					for _, output := range outputs {
						if _, err = e.publishPreparedArtifact(output, r.registry()); err != nil {
							failure, detail = sealingClass(err, "invalid_output"), err.Error()
							break
						}
					}
					if failure == "" {
						accepted = &value
					}
				}
			} else {
				accepted = &value
			}
		}
	}
	if accepted != nil || pending != nil {
		outputWrites, err = e.captureOutputAttachments(ctx, r, a, pending)
		if err != nil {
			return err
		}
	}
	// The transform checks the current owning attempt. Concurrent stops and
	// publications are new facts, not stale run-CAS failures that kill a worker.
	commandID := evidence.CommandID
	payload := map[string]any{"attempt_id": attemptID, "evidence": evidence.Kind, "candidate_digest": rawDigest(a.Candidate), "accepted": accepted != nil, "failure": failure}
	if outcome != nil {
		payload["outcome"] = *outcome
	}
	_, err = e.applyWithReadCut(ctx, nil, nil, nil, nil, nil, nil, evidence.Actor, commandID, runID, "attempt.settled", payload, nil, local.CommandGuarded, func(r *Run, s local.Snapshot, obs Observation) (local.Change, error) {
		current := r.Attempts[attemptID]
		if current == nil || current.Settled != nil || !slices.Contains(r.Active, attemptID) {
			return local.Change{}, local.Reject("stale_attempt", "result belongs to another or settled attempt")
		}
		// An assisted attempt records no process facts and no executor end: the
		// host reported, which is not proof that its session stopped working.
		if outcome != nil {
			current.ProcessOutcome = outcome
			if outcome.Started && outcome.GroupEmpty && current.ExecutorEnd == nil {
				current.ExecutorEnd = &obs
			}
			// The program's last report did not reach the authority. The attempt
			// is judged as before; the reader of its progress is told why the
			// record may be behind what the program said.
			if detail := outcome.OutputError; detail != "" {
				if len(detail) > maxDiagnosticDetailBytes {
					detail = strings.ToValidUTF8(detail[:maxDiagnosticDetailBytes], "")
				}
				if err := recordDiagnostic(r, Diagnostic{ID: derivedID("diagnostic", r.ID, commandID, "execution", "output_unrecorded"), RunID: r.ID, AttemptID: attemptID, Origin: "core", Severity: "warn", Code: "output_unrecorded", Category: "executor", Phase: "execution", Message: "Part of the program's opened output was not recorded: " + detail, Observed: obs, CauseRefs: []string{}}); err != nil {
					return local.Change{}, err
				}
			}
			if detail := outcome.ProgressError; detail != "" {
				if len(detail) > maxDiagnosticDetailBytes {
					detail = strings.ToValidUTF8(detail[:maxDiagnosticDetailBytes], "")
				}
				if err := recordDiagnostic(r, Diagnostic{ID: derivedID("diagnostic", r.ID, commandID, "execution", "progress_unrecorded"), RunID: r.ID, AttemptID: attemptID, Origin: "core", Severity: "warn", Code: "progress_unrecorded", Category: "executor", Phase: "execution", Message: "The program's last progress report was not recorded: " + detail, Observed: obs, CauseRefs: []string{}}); err != nil {
					return local.Change{}, err
				}
			}
		}
		if uncertain {
			current.Status = "uncertain"
			r.Steps[current.StepID].Status = "uncertain"
			r.Activations[current.ActivationID].Status = "uncertain"
			if err := r.setInvocationStatus(activation.InvocationID, "uncertain", nil); err != nil {
				return local.Change{}, err
			}
			r.HasUnresolvedEffects = true
			if err := diagnostic(r, commandID, attemptID, failure, "settlement", "Executor settlement is not proven", obs); err != nil {
				return local.Change{}, err
			}
			return local.Change{}, nil
		}
		if (accepted != nil || pending != nil) && (current.CandidateConflict || !bytes.Equal(current.Candidate, a.Candidate)) {
			accepted = nil
			pending = nil
			failure = "result_candidate_changed"
		}
		// A program that started and ended without an accepted result left the
		// external system in a state nobody observed. Its group being empty
		// proves it stopped, not what it had changed, so unless its author said
		// running it again is safe by itself, the Run waits for the owner.
		if accepted == nil && pending == nil && planErr == nil && (current.Started != nil || outcome != nil && outcome.Started) {
			if step := p.Steps[activation.StageID]; externalWriteNeedsAttestation(step) {
				current.Status = "uncertain"
				r.Steps[current.StepID].Status = "uncertain"
				r.Activations[current.ActivationID].Status = "uncertain"
				if err := r.setInvocationStatus(activation.InvocationID, "uncertain", nil); err != nil {
					return local.Change{}, err
				}
				r.HasUnresolvedEffects = true
				message := "Stage " + activation.StageID + " changes an external system and declares retry_class " + step.Effects.RetryClass + ": it ended without an accepted result, and running it again waits for the owner to attest with run resolve whether its change was applied or not_applied"
				if err := diagnosticDetail(r, commandID, attemptID, "external_write_unreconciled", "settlement", message, "the program ended "+failure+unreconciledDetail(detail), obs); err != nil {
					return local.Change{}, err
				}
				return local.Change{}, nil
			}
		}
		current.Settled = &obs
		if timedSession(current) {
			current.Session.Timing.SlotHeld = false
		}
		removeActive(r, attemptID)
		stepState := r.Steps[current.StepID]
		stageState := r.Activations[current.ActivationID]
		if pending != nil && !r.cancelRequestedFor(activation.InvocationID) {
			current.Status = "completed" // Proven process success, not result acceptance.
			if err := r.holdAcceptance(pending, obs); err != nil {
				return local.Change{}, err
			}
			// Proven process settlement consumes the reserved storage allowance.
			// A soft quota may reject the next check, never discard this proof.
			return local.Change{ReleaseSlot: attemptID}, nil
		}
		stepState.Settled = &obs
		stageState.Settled = &obs
		change := local.Change{ReleaseSlot: attemptID}
		if r.cancelRequestedFor(activation.InvocationID) {
			current.Status = "cancelled"
			stepState.Status = "cancelled"
			stageState.Status = "cancelled"
			if isInvocationState(r.SchemaVersion) {
				if err := r.setInvocationStatus(activation.InvocationID, "stopping", nil); err != nil {
					return local.Change{}, err
				}
			} else {
				r.Status, r.Settled = "cancelled", &obs
			}
		} else if refusal != "" && accepted != nil {
			current.Status, current.Accepted = "completed", accepted
			return change, recordTestDecline(r, current, commandID, refusal, obs)
		} else if accepted != nil {
			current.Accepted = accepted
			current.Status = "completed"
			stepState.Status = "completed"
			stageState.Status = "completed"
			stepState.Verdict = accepted.Verdict
			stepState.Outputs = accepted.Outputs
			next, routeErr := p.Next(activation.StageID, accepted.Verdict)
			if routeErr != nil {
				if err := r.failInvocation(activation.InvocationID, obs); err != nil {
					return local.Change{}, err
				}
				if err := diagnostic(r, commandID, attemptID, "unhandled_verdict", "routing", "Accepted verdict has no declared handler", obs); err != nil {
					return local.Change{}, err
				}
			} else {
				if err := r.advanceInvocation(activation.InvocationID, next); err != nil {
					return local.Change{}, err
				}
			}
		} else {
			current.Status = "failed"
			stepState.Status = "failed"
			stageState.Status = "failed"
			if retryTechnicalFailure(r, p, stageState, stepState) {
				if err := diagnosticDetail(r, commandID, attemptID, failure, "settlement", "Executor or result validation failed; the stage is taking its declared retry", detail, obs); err != nil {
					return local.Change{}, err
				}
				return local.Change{ReleaseSlot: attemptID}, nil
			}
			if err := r.failInvocation(activation.InvocationID, obs); err != nil {
				return local.Change{}, err
			}
			if err := diagnosticDetail(r, commandID, attemptID, failure, "settlement", "Executor or result validation failed; inspect recorded evidence", detail, obs); err != nil {
				return local.Change{}, err
			}
			if planErr == nil {
				event, handled, err := routeKnownError(r, p, current.ActivationID, attemptID, failure, obs)
				if err != nil {
					return local.Change{}, err
				}
				if handled {
					data, _ := canonical(map[string]any{"observation": obs, "attempt_id": attemptID, "status": current.Status, "failure": failure})
					change.Events = []local.EventInput{{Type: "attempt.settled", Version: local.EventVersion, Data: data}, event}
				}
			}
		}
		return change, nil
	}, outputWrites...)
	if err == nil && refusal != "" && accepted != nil && !r.cancelRequestedFor(activation.InvocationID) {
		// End this drive after the durable release. Do not spin on the same activation.
		return fault("test_execution_unavailable", testRefusalMessage(refusal))
	}
	return err
}

// externalWriteNeedsAttestation answers whether an interrupted program of this
// step may be run again only after the owner attests what it changed. Only
// idempotent says repeating it is safe by itself; the assisted line is not
// asked here, because a lost session is uncertain whatever its retry class.
func externalWriteNeedsAttestation(step flow.StepDefinition) bool {
	return step.Executor.Operation == "process" && step.Effects.Class == "external_write" && step.Effects.RetryClass != "idempotent"
}

func unreconciledDetail(detail string) string {
	if detail == "" {
		return ""
	}
	return ": " + detail
}

// resultSchemaRefFor labels a stored result with the contract its own step
// declared, falling back to the builtin first version when the plan cannot be
// read here. The label used to be that first version for every result, which
// would describe a result carrying a later verdict as conforming to a contract
// that does not name it.
func resultSchemaRefFor(r *Run, a *Attempt) flow.Ref {
	fallback := builtinRef(r.Definitions, "core:schema/step-result")
	if a == nil {
		return fallback
	}
	activation := r.Activations[a.ActivationID]
	if activation == nil {
		return fallback
	}
	p, err := r.planFor(activation.InvocationID)
	if err != nil || p == nil {
		return fallback
	}
	step, exists := p.Steps[activation.StageID]
	if !exists || step.ResultSchemaRef == (flow.Ref{}) {
		return fallback
	}
	return step.ResultSchemaRef
}

// settleRecoveredExecutorEnd closes an attempt whose process group was already
// observed empty and journalled before this driver lost the run. That end is
// saved evidence, not a guess, so the attempt fails and its slot is released
// instead of being held for an owner resolution. The saved result candidate is
// not accepted here: judging it belongs to the driver that owned the dispatch.
func (e *Engine) settleRecoveredExecutorEnd(ctx context.Context, runID, attemptID string) error {
	evidence := settlementEvidence{
		Kind:      "recovered_executor_end",
		Actor:     e.owner,
		CommandID: derivedID("command", attemptID, "settlement-lost"),
		Failure:   "executor_settlement_lost",
	}
	return e.settleWith(ctx, runID, attemptID, evidence, nil)
}

// settleUnstarted is only for a launch this foreground owner knows never
// reached cmd.Start. A recovered dispatch cannot supply that knowledge merely
// by reading the persisted token hash or finding its old PID absent.
// retryTechnicalFailure takes the stage again when its author declared a
// budget for exactly this: a failure of the machinery, not a verdict about the
// work. The attempt that failed stays in the record and is what the budget is
// counted from, the StepInstance is the same one, and the stage returns to
// ready as it does after a reopen. It answers false when the stage declared
// nothing, when the budget is spent, or when this build cannot read the plan —
// and then the Run fails exactly as it did before.
func retryTechnicalFailure(r *Run, p *flow.Plan, activation *Activation, stepState *Step) bool {
	if p == nil || activation == nil || stepState == nil {
		return false
	}
	stage, exists := p.Workflow.Definition.Stages[activation.StageID]
	if !exists || stage.TechnicalRetries == 0 {
		return false
	}
	spent := int64(0)
	for _, attempt := range r.Attempts {
		if attempt != nil && attempt.StepID == stepState.ID && attempt.Settled != nil {
			spent++
		}
	}
	if spent > stage.TechnicalRetries {
		return false
	}
	activation.Status, activation.Settled = "ready", nil
	stepState.Status, stepState.Settled = "ready", nil
	return r.advanceInvocation(activation.InvocationID, activation.StageID) == nil
}

func (e *Engine) settleUnstarted(ctx context.Context, runID, attemptID, tokenHash, code string) error {
	loaded, _, err := e.load(ctx, runID)
	if err != nil {
		return err
	}
	prior := loaded.Attempts[attemptID]
	if prior == nil || loaded.Activations[prior.ActivationID] == nil {
		return local.ErrIntegrity
	}
	invocationID := loaded.Activations[prior.ActivationID].InvocationID
	p, planErr := loaded.planFor(invocationID)
	commandID := newID("command")
	_, err = e.apply(ctx, e.owner, commandID, runID, "attempt.settled", map[string]any{"attempt_id": attemptID, "spawn_observation": "known_not_started", "failure": code}, nil, local.CommandGuarded, func(r *Run, s local.Snapshot, obs Observation) (local.Change, error) {
		a := r.Attempts[attemptID]
		if a == nil || a.Settled != nil || a.Started != nil || a.Process != nil || r.HasUnresolvedEffects || !slices.Contains(r.Active, attemptID) {
			return local.Change{}, local.Reject("unstarted_conflict", "attempt is not a known unstarted admission")
		}
		if a.Dispatch != nil && (tokenHash == "" || a.TokenHash != tokenHash) {
			return local.Change{}, local.Reject("dispatch_conflict", "no local no-spawn evidence for this dispatch")
		}
		status := "failed"
		if r.cancelRequestedFor(invocationID) {
			status = "cancelled"
		}
		a.Status, a.Settled = status, &obs
		a.ProcessOutcome = &local.ProcessOutcome{Started: false, StopReason: code}
		step, stage := r.Steps[a.StepID], r.Activations[a.ActivationID]
		step.Status, step.Settled = status, &obs
		stage.Status, stage.Settled = status, &obs
		removeActive(r, attemptID)
		if err := r.setReadyFor(invocationID, []string{}); err != nil {
			return local.Change{}, err
		}
		if status == "cancelled" && isInvocationState(r.SchemaVersion) {
			if err := r.setInvocationStatus(invocationID, "stopping", nil); err != nil {
				return local.Change{}, err
			}
		} else if err := r.setInvocationStatus(invocationID, status, &obs); err != nil {
			return local.Change{}, err
		}
		change := local.Change{ReleaseSlot: attemptID}
		if status == "failed" {
			if err := diagnostic(r, commandID, attemptID, code, "dispatch", "Process was not started; the admission and slot are settled", obs); err != nil {
				return local.Change{}, err
			}
			if planErr == nil && retryTechnicalFailure(r, p, stage, step) {
				return change, nil
			}
			if planErr == nil {
				event, handled, err := routeKnownError(r, p, a.ActivationID, attemptID, code, obs)
				if err != nil {
					return local.Change{}, err
				}
				if handled {
					data, _ := canonical(map[string]any{"observation": obs, "attempt_id": attemptID, "spawn_observation": "known_not_started", "failure": code})
					change.Events = []local.EventInput{{Type: "attempt.settled", Version: local.EventVersion, Data: data}, event}
				}
			}
		}
		return change, nil
	})
	return err
}

// Only a proven settled failure can consume on_error. The failed StepInstance
// stays failed; the durable transition names its activation and next stage.
// Unknown effects, cancellation and an invalid pinned plan never enter here.
// authorityFailures are failures of this authority itself. A declared on_error
// branch answers what the worker did; it must never be entered because the
// engine could not persist or seal the evidence of what the worker did.
var authorityFailures = map[string]bool{"authority_persistence_failed": true, "authority_output_sealing_failed": true}

// sealingClass separates this authority's own storage failure from a worker's
// invalid output. Only the second is a verdict about the work, and only the
// second may be answered by a declared error route.
func sealingClass(err error, workerCode string) string {
	if persistenceFailure(err) || errors.Is(err, local.ErrBlobLimit) || errors.Is(err, local.ErrSampleLimit) || errors.Is(err, local.ErrReadOnly) {
		return "authority_output_sealing_failed"
	}
	return workerCode
}

func routeKnownError(r *Run, p *flow.Plan, activationID, attemptID, code string, obs Observation) (local.EventInput, bool, error) {
	if authorityFailures[code] {
		return local.EventInput{}, false, nil
	}
	if r.Profile != flow.CoreProfile || p.Profile != r.Profile || r.HasUnresolvedEffects || len(r.Active) != 0 || r.ActiveCheckID != "" || r.PendingAcceptance != nil {
		return local.EventInput{}, false, nil
	}
	a := r.Activations[activationID]
	if a == nil || a.Status != "failed" || a.Settled == nil {
		return local.EventInput{}, false, errors.New("error transition requires a settled failed activation")
	}
	if r.cancelRequestedFor(a.InvocationID) {
		return local.EventInput{}, false, nil
	}
	next, err := p.NextError(a.StageID)
	if err != nil {
		return local.EventInput{}, false, nil // An absent handler leaves the failure terminal.
	}
	if err := r.advanceInvocation(a.InvocationID, next); err != nil {
		return local.EventInput{}, false, err
	}
	data, err := canonical(map[string]any{"stage_activation_id": activationID, "stage_id": a.StageID, "attempt_id": attemptID, "failure": code, "next_stage_id": next, "observation": obs})
	return local.EventInput{Type: "stage.error_handled", Version: local.EventVersion, Data: data}, true, err
}

func (e *Engine) finishCancellation(ctx context.Context, runID, invocationID string) error {
	_, err := e.apply(ctx, e.owner, newID("command"), runID, "run.finished", map[string]any{"kind": "cancel"}, nil, local.CommandGuarded, func(r *Run, s local.Snapshot, obs Observation) (local.Change, error) {
		if !r.cancelRequestedFor(invocationID) || len(r.Active) > 0 || r.ActiveCheckID != "" || r.HasUnresolvedEffects {
			return local.Change{}, local.Reject("unsettled", "active obligations prevent cancellation")
		}
		if req := r.PendingDecision; req != nil && req.OwnerTarget != nil && r.withinInvocation(req.OwnerTarget.InvocationID, invocationID) {
			if !r.openOwnerRequest(req) {
				return local.Change{}, local.ErrIntegrity
			}
			rec := &r.DecisionLedger[req.OwnerTarget.RecordNumber-1]
			rec.Status, rec.Observed = "cancelled", &obs
			r.PendingDecision = nil
		}
		if pending := r.PendingAcceptance; pending != nil && r.withinInvocation(pending.InvocationID, invocationID) {
			r.PendingAcceptance = nil
		}
		if isInvocationState(r.SchemaVersion) {
			for _, a := range r.Activations {
				if !r.withinInvocation(a.InvocationID, invocationID) || a.Settled != nil {
					continue
				}
				a.Status, a.Settled = "cancelled", &obs
				if a.StepID != "" {
					step := r.Steps[a.StepID]
					if step == nil {
						return local.Change{}, local.ErrIntegrity
					}
					step.Status, step.Settled = "cancelled", &obs
				}
			}
			ids := make([]string, 0, len(r.Invocations))
			for id := range r.Invocations {
				ids = append(ids, id)
			}
			slices.Sort(ids)
			change := local.Change{}
			for _, id := range ids {
				inv := r.Invocations[id]
				if r.withinInvocation(inv.ID, invocationID) && !invocationTerminal(inv.Status) {
					inv.Ready = []string{}
					inv.Status, inv.Settled = "cancelled", &obs
					event, err := invocationFinishedEvent(inv, r.RootInvocationID, obs)
					if err != nil {
						return local.Change{}, err
					}
					change.Events = append(change.Events, event)
				}
			}
			return change, nil
		}
		// A choice has no worker to settle it later. Cancellation closes its
		// own activation and timing without inventing a branch decision.
		for _, a := range r.Activations {
			if a.Kind != "choice" || a.Settled != nil {
				continue
			}
			if r.Profile != flow.CoreProfile || a.Status != "ready" || a.StepID != "" || !slices.Contains(r.Ready, a.StageID) {
				return local.Change{}, local.Reject("stage_conflict", "cancellation cannot settle an invalid choice activation")
			}
			a.Status, a.Settled = "cancelled", &obs
		}
		r.Status, r.Settled = "cancelled", &obs
		r.Ready = []string{}
		return local.Change{}, nil
	})
	if os.Getenv("LOG_LEVEL") == "debug" {
		log.Printf("[FIX:parallel-cancel] finish run=%s invocation=%s error=%v", runID, invocationID, err)
	}
	return err
}

func (e *Engine) requestDriverCancellation(runID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	r, _, err := e.load(ctx, runID)
	if err != nil || r.terminal() || r.CancelRequested {
		return err
	}
	_, err = e.Restrict(ctx, RestrictCommand{SchemaVersion: "1", CommandID: newID("command"), Scope: "run", ScopeID: runID, Kind: "cancel", Reason: "foreground driver interrupted"})
	return err
}

func (e *Engine) interruptDriver(runID string) error {
	if err := e.requestDriverCancellation(runID); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r, _, err := e.load(ctx, runID)
	if err != nil || r.terminal() || r.HasUnresolvedEffects {
		return err
	}
	if r.ActiveCheckID != "" {
		check := r.CheckExecutions[r.ActiveCheckID]
		if check.Dispatch == nil {
			return e.settleCheckUnstarted(ctx, runID, check.ID, "", "cancelled")
		}
		return nil
	}
	if len(r.Active) == 0 {
		return e.finishCancellation(ctx, runID, r.RootInvocationID)
	}
	a := r.Attempts[r.Active[0]]
	if a.Dispatch == nil {
		return e.settleUnstarted(ctx, runID, a.ID, "", "cancelled")
	}
	return nil // No signal or retry authority can be inferred from persisted state.
}

func (e *Engine) recoverUncertain(ctx context.Context, r Run, reason string) error {
	commandID := newID("command")
	_, err := e.apply(ctx, e.owner, commandID, r.ID, "run.recovered", map[string]any{"reason": reason}, nil, local.CommandGuarded, func(r *Run, s local.Snapshot, obs Observation) (local.Change, error) {
		if len(r.Active) == 0 || r.terminal() {
			return local.Change{}, local.Reject("recovery_conflict", "there is no active dispatched attempt to recover")
		}
		previous := r.LastObserved
		r.Status = "uncertain"
		r.HasUnresolvedEffects = true
		r.Gaps = append(r.Gaps, TimingGap{previous, obs, "driver_ownership_lost"})
		for _, id := range r.Active {
			a := r.Attempts[id]
			a.Status = "uncertain"
			r.Steps[a.StepID].Status = "uncertain"
			r.Activations[a.ActivationID].Status = "uncertain"
			if err := r.setInvocationStatus(r.Activations[a.ActivationID].InvocationID, "uncertain", nil); err != nil {
				return local.Change{}, err
			}
		}
		if err := diagnostic(r, commandID, "", "executor_ownership_lost", "recovery", "Dispatch may have started; no automatic re-execution is allowed", obs); err != nil {
			return local.Change{}, err
		}
		return local.Change{}, nil
	})
	if err != nil {
		return err
	}
	return &DiagnosticError{ID: derivedID("diagnostic", r.ID, commandID, "recovery", "executor_ownership_lost"), Err: fault("recovery_required", "uncertain attempt retained; no process was launched")}
}

func recoveryError(r Run) error {
	err := fault("recovery_required", "an unresolved execution retains the slot; no blind retry")
	for i := len(r.Diagnostics) - 1; i >= 0; i-- {
		if r.Diagnostics[i].Origin == "core" {
			return &DiagnosticError{ID: r.Diagnostics[i].ID, Err: err}
		}
	}
	return err
}
