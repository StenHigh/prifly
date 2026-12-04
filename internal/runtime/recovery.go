package runtime

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/local"
)

type RecoveryRequest struct {
	SourceRunID      string `json:"source_run_id"`
	SourceRunVersion int64  `json:"source_run_version"`
	ReviewDigest     string `json:"review_digest"`
	// FromStage names an accepted stage of the source's root invocation, run
	// before the point the source stopped at, to start again from instead.
	FromStage string `json:"from_stage,omitempty"`
}

// RecoveryReason and ResumeReason are the fork reasons of a Run made from a
// recovery plan: a technical failure run again, or a stopped Run resumed by
// its own workflow's declaration.
const (
	RecoveryReason = "recover_failed_stage"
	ResumeReason   = "resume_stopped_run"
)

// CheckRecoveryContext refuses to silently change the decisions or executor
// profile that made the accepted prefix meaningful.
func (e *Engine) CheckRecoveryContext(ctx context.Context, request RecoveryRequest, catalog *DecisionCatalog, sheet *DecisionSheet, profiles map[string]ModelProfileTranslation) error {
	source, view, err := e.load(ctx, request.SourceRunID)
	if err != nil {
		return err
	}
	if view.Snapshot.Version != request.SourceRunVersion {
		return local.Reject("recover_source_changed", "source Run changed after prepare")
	}
	if !reflect.DeepEqual(source.DecisionCatalog, catalog) || !recoverySameChoices(source.DecisionSheet, sheet) || !reflect.DeepEqual(source.ModelProfileTranslations, profiles) {
		return local.Reject("recover_context_changed", "source decisions or executor profile differ from the recovery launch")
	}
	return nil
}

func recoverySameChoices(a, b *DecisionSheet) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if len(a.Records) != len(b.Records) {
		return false
	}
	for i := range a.Records {
		x, y := a.Records[i], b.Records[i]
		if x.DefinitionID != y.DefinitionID || x.DefinitionDigest != y.DefinitionDigest || x.Status != y.Status || !bytes.Equal(x.Value, y.Value) {
			return false
		}
	}
	return true
}

type RecoveryPlan struct {
	SchemaVersion     string                            `json:"schema_version"`
	SourceRunID       string                            `json:"source_run_id"`
	SourceRunVersion  int64                             `json:"source_run_version"`
	TargetWorkflowRef flow.Ref                          `json:"target_workflow_ref"`
	Checkpoint        *CheckpointRef                    `json:"checkpoint,omitempty"`
	Claim             *ContinuationClaim                `json:"claim,omitempty"`
	FrontierStageID   string                            `json:"frontier_stage_id"`
	FrontierAttemptID string                            `json:"source_frontier_attempt_id,omitempty"`
	FrontierAction    string                            `json:"frontier_action"`
	FrontierReason    string                            `json:"frontier_reason"`
	NextStageID       string                            `json:"next_stage_id,omitempty"`
	CandidateRef      *ArtifactRef                      `json:"candidate_ref,omitempty"`
	Reused            []RecoveryReuse                   `json:"reused"`
	RootOutputs       map[string]map[string]ArtifactRef `json:"root_output_refs"`
	ReviewDigest      string                            `json:"review_digest"`
}

type RecoveryProvenance struct {
	SchemaVersion    string `json:"schema_version"`
	SourceRunID      string `json:"source_run_id"`
	SourceRunVersion int64  `json:"source_run_version"`
	ReviewDigest     string `json:"review_digest"`
	// SubjectCommit is kept by recovery/1 only, which chose its tree by a
	// commit read out of an artifact. recovery/2 takes the source Run's own
	// tree over and chooses nothing, so it records the field empty.
	SubjectCommit   string                            `json:"subject_commit,omitempty"`
	FrontierStageID string                            `json:"frontier_stage_id"`
	FrontierAction  string                            `json:"frontier_action,omitempty"`
	CandidateRef    *ArtifactRef                      `json:"source_candidate_ref,omitempty"`
	Reused          []RecoveryReuse                   `json:"reused"`
	RootOutputs     map[string]map[string]ArtifactRef `json:"root_output_refs"`
}

func recoveryInvariant(r Run) error {
	if r.Recovery == nil {
		return nil
	}
	p := r.Recovery
	if !isRecoveryState(r.SchemaVersion) || !(p.SchemaVersion == "recovery/1" && recoveryCommit(p.SubjectCommit) || p.SchemaVersion == "recovery/2" && p.SubjectCommit == "" && isContinuationState(r.SchemaVersion)) || r.Fork == nil || r.Fork.SourceRunID != p.SourceRunID || r.Fork.SourceRunVersion != p.SourceRunVersion || p.ReviewDigest == "" || p.FrontierStageID == "" || p.FrontierAction != "" && p.FrontierAction != "execute" && p.FrontierAction != "revalidate" || p.FrontierAction == "revalidate" && p.CandidateRef == nil || len(p.Reused) == 0 || p.RootOutputs == nil {
		return local.ErrIntegrity
	}
	for stageID, outputs := range p.RootOutputs {
		if stageID == "" || len(outputs) == 0 {
			return local.ErrIntegrity
		}
		for port, ref := range outputs {
			if port == "" || ref.ArtifactID == "" || ref.Revision < 1 || ref.Digest == "" {
				return local.ErrIntegrity
			}
		}
	}
	return nil
}

// PlanRecovery reads only immutable source evidence and compiled target bytes.
// The caller may compile a not-yet-imported package, then review this digest
// before any claim, import or new Run exists.
func (e *Engine) PlanRecovery(ctx context.Context, request RecoveryRequest, target *flow.Plan, definitions []PinnedDefinition, resources []PinnedResource) (RecoveryPlan, error) {
	var result RecoveryPlan
	source, view, err := e.load(ctx, request.SourceRunID)
	if err != nil {
		return result, err
	}
	if view.Snapshot.Version != request.SourceRunVersion || source.Profile != flow.CoreProfile {
		return result, local.Reject("recover_source_changed", "source Run version or profile differs from recovery request")
	}
	oldPlan, err := source.plan()
	if err != nil {
		return result, err
	}
	events := []local.Event{}
	for after := int64(0); ; {
		page, err := e.Events(ctx, source.ID, after, 1000)
		if err != nil {
			return result, err
		}
		events = append(events, page.Events...)
		if len(page.Events) == 0 || int64(len(events)) >= view.Snapshot.EventSeq {
			break
		}
		after = page.Events[len(page.Events)-1].Seq
	}
	sequences, err := activationSequences(events)
	if err != nil {
		return result, err
	}
	// Preserve source eligibility precedence before following its ancestry.
	if _, err := recoveryPointOf(source, oldPlan, target, sequences, "", events); err != nil {
		return result, err
	}
	history, err := e.recoveryHistory(ctx, source, map[string]bool{source.ID: true})
	if err != nil {
		return result, err
	}
	point, inheritedCut, err := recoveryPointWithHistory(source, oldPlan, target, sequences, request.FromStage, history, events)
	if err != nil {
		return result, err
	}
	reused, rootOutputs, err := recoveryTraceWithHistory(source, oldPlan, target, definitions, resources, sequences, point, history, inheritedCut)
	if err != nil {
		return result, err
	}
	for _, entry := range reused {
		for _, ref := range entry.Outputs {
			if _, _, err := e.Artifact(ref); err != nil {
				return result, local.Reject("recover_evidence_unavailable", "accepted source output is unavailable: "+entry.StageID)
			}
		}
	}
	// The failed stage runs again in the tree it failed in, so the source's
	// claim is handed over as it was left. A released tree is gone; nothing
	// the authority holds could stand in for it.
	claim, released, err := e.recoveryClaim(ctx, source.ID)
	if err != nil {
		return result, err
	}
	if released {
		return result, local.Reject("recover_workspace_released", "the source Run's tree was released, so the stage has no tree to run in again")
	}
	checkpoint, err := lastCheckpoint(source)
	if err != nil {
		return result, err
	}
	result = RecoveryPlan{SchemaVersion: "recovery-plan/1", SourceRunID: source.ID, SourceRunVersion: view.Snapshot.Version, TargetWorkflowRef: flow.Ref{ID: target.Workflow.ID, Version: target.Workflow.Version, Digest: target.Digest}, Checkpoint: checkpoint, Claim: claim, FrontierStageID: point.StageID, FrontierAction: "execute", FrontierReason: point.Reason, Reused: reused, RootOutputs: rootOutputs}
	// Only a failed Attempt can have left a result that passes without
	// another process; a stage resumed or chosen runs again.
	attempt := point.Attempt
	if attempt == nil {
		return digestRecoveryPlan(result)
	}
	result.FrontierAttemptID = attempt.ID
	if recoveryResolutionSequence(source, attempt, events) != 0 {
		result.FrontierReason = "the owner resolved the effects, not a successful result; the writer and following stages run again"
		return digestRecoveryPlan(result)
	}
	frontier := point.Activation
	candidate, err := recoveryCandidateRef(events, attempt.ID)
	if err != nil {
		return RecoveryPlan{}, err
	}
	if candidate != (ArtifactRef{}) {
		result.CandidateRef = &candidate
		_, data, err := e.Artifact(candidate)
		if err != nil {
			return RecoveryPlan{}, local.Reject("recover_candidate_invalid", "candidate evidence cannot be read")
		}
		var reported Result
		if json.Unmarshal(data, &reported) != nil || reported.AttemptID != attempt.ID || reported.RunID != source.ID || reported.StepInstanceID != attempt.StepID || reported.EnvelopeDigest != attempt.EnvelopeDigest {
			return RecoveryPlan{}, local.Reject("recover_candidate_invalid", "candidate evidence does not belong to the failed Attempt")
		}
		sealed := reported.Outputs != nil && attempt.ProcessOutcome != nil && attempt.ProcessOutcome.ExitCode != nil && *attempt.ProcessOutcome.ExitCode == 0 && !attempt.ProcessOutcome.Uncertain && attempt.ProcessOutcome.StopReason == ""
		output := func(port string, ref ArtifactRef) ([]byte, error) {
			return e.recoveryOutputBytes(source, attempt.ID, port, ref)
		}
		for port, ref := range reported.Outputs {
			if _, err := output(port, ref); err != nil {
				sealed = false
			}
		}
		// A candidate the corrected contract still refuses, or whose verdict the
		// target no longer routes, is no reason to refuse the recovery: the
		// stage runs again, which is what recovery does without a candidate.
		next := target.Workflow.Definition.Stages[frontier.StageID].On[reported.Verdict]
		switch {
		case !sealed:
		case e.recoveryValidateCandidate(target, frontier.StageID, reported, data, output) != nil:
			result.FrontierReason = "the sealed candidate fails the target contract, so the stage runs again"
		case next == "" || target.Workflow.Definition.Stages[next].Kind == "":
			result.FrontierReason = "the sealed candidate's verdict has no route in the target, so the stage runs again"
		default:
			result.FrontierAction, result.FrontierReason, result.NextStageID = "revalidate", "sealed candidate bytes pass the target contract without another process", next
			if len(reported.Outputs) != 0 {
				result.RootOutputs[frontier.StageID] = reported.Outputs
			}
		}
	}
	return digestRecoveryPlan(result)
}

func digestRecoveryPlan(result RecoveryPlan) (RecoveryPlan, error) {
	toDigest := result
	toDigest.ReviewDigest = ""
	encoded, err := json.Marshal(toDigest)
	if err != nil {
		return RecoveryPlan{}, err
	}
	result.ReviewDigest, err = flow.Digest(encoded)
	return result, err
}

// recoveryOutputBytes is what a failed Attempt produced on one port: the
// accepted artifact when it was published, else the bytes it left in its own
// output slot -- taken only when they are exactly the bytes its result named.
// A refused result is never published, so a Run that failed on its output
// contract keeps its outputs nowhere else; this is the case recovery exists
// for, and without it the stage always ran again.
func (e *Engine) recoveryOutputBytes(source Run, attemptID, port string, ref ArtifactRef) ([]byte, error) {
	if _, data, err := e.Artifact(ref); err == nil {
		return data, nil
	}
	a := source.Attempts[attemptID]
	if a == nil || a.Workspace == "" {
		return nil, local.Reject("recover_candidate_invalid", "the failed Attempt left no workspace for output "+port)
	}
	slot, declared := a.Context.Outputs[port]
	if !declared || slot.ArtifactID != ref.ArtifactID || slot.Revision != ref.Revision {
		return nil, local.Reject("recover_candidate_invalid", "the result names an output the Attempt was not given: "+port)
	}
	data, err := readLocal(a.Workspace, slot.Path, MaxArtifactBytes)
	if err != nil || rawDigest(data) != ref.Digest {
		return nil, local.Reject("recover_candidate_invalid", "the bytes left for output "+port+" are not the ones its result named")
	}
	return data, nil
}

func (e *Engine) recoveryValidateCandidate(target *flow.Plan, stageID string, reported Result, data []byte, read func(string, ArtifactRef) ([]byte, error)) error {
	step, exists := target.Steps[stageID]
	if !exists || step.Effects.Class != "none" || len(step.WorkspaceTrees) != 0 || len(step.ResultCheckRefs) != 0 || len(reported.EvidenceRefs) != 0 || len(reported.EffectReceiptRefs) != 0 || target.ValidateJSON(step.ResultSchemaRef, data) != nil {
		return local.Reject("recover_candidate_invalid", "sealed result candidate fails the target result contract")
	}
	for name, output := range step.Outputs {
		if slices.Contains(output.RequiredFor, reported.Verdict) && reported.Outputs[name] == (ArtifactRef{}) {
			return local.Reject("recover_candidate_invalid", "sealed candidate is missing a required output: "+name)
		}
	}
	for name, ref := range reported.Outputs {
		output, ok := step.Outputs[name]
		if !ok || len(output.ContentCheckRefs) != 0 {
			return local.Reject("recover_candidate_invalid", "sealed candidate has an undeclared output: "+name)
		}
		bytes, err := read(name, ref)
		if err != nil || output.Format == "json" && target.ValidateJSON(*output.SchemaRef, bytes) != nil {
			return local.Reject("recover_candidate_invalid", "sealed candidate output fails the target contract: "+name)
		}
	}
	return nil
}

func recoveryCommit(value string) bool {
	if len(value) != 40 {
		return false
	}
	return strings.Trim(value, "0123456789abcdef") == ""
}

// recoveryPoint is where a new Run starts again from a stopped one: the stage,
// its activation in the source when it had one, the failed Attempt of a
// technical failure, and the journal sequence before which accepted stages
// are carried. A stage never activated before the source stopped has no
// activation, and everything the source accepted is carried.
type recoveryPoint struct {
	StageID    string
	Activation *Activation
	Attempt    *Attempt
	Cutoff     int64
	Reason     string
}

// recoveryFrontier identifies one settled technical failure. It does not
// authorize reuse: that decision also needs pinned bytes, route and subject.
func recoveryFrontier(source Run, journals ...[]local.Event) (*Activation, *Attempt, error) {
	if source.Status != "failed" || source.Outcome != nil || source.Settled == nil {
		return nil, nil, local.Reject("recover_source_ineligible", "recovery requires a technically failed Run without an outcome")
	}
	var events []local.Event
	if len(journals) != 0 {
		events = journals[0]
	}
	reviewedCancellation := recoveryCancellationResolved(source, events)
	if recoverySourceUnsettled(source) || (source.CancelRequested || source.restricted()) && !reviewedCancellation {
		return nil, nil, local.Reject("recover_source_unsettled", "source Run holds a stop, active work or unresolved obligation; inspect and resolve its effects before reviewed recovery")
	}
	frontier, err := recoveryFailureRoot(source, events, reviewedCancellation)
	if err != nil {
		return nil, nil, err
	}
	if frontier.Kind != "step" {
		return frontier, nil, nil
	}
	attempt, err := recoveryFailedAttempt(source, frontier, events)
	return frontier, attempt, err
}

func recoverySourceUnsettled(source Run) bool {
	return source.HasUnresolvedEffects || len(source.Active) != 0 || source.ActiveCheckID != "" || source.PendingAcceptance != nil || source.PendingArtifactPublication != nil || source.PendingDecision != nil
}

// recoveryPointOf finds where the source stopped. A technical failure stops at
// its failed step and needs no declaration. A Run that ended with an outcome,
// or was cancelled, is resumed only when the target -- a revision of its own
// workflow -- declares resumable for it: it stopped at the stage whose
// accepted result led to finish, or at the stage it was cancelled at. An
// operator may name an accepted root stage run before that point instead.
func recoveryPointOf(source Run, oldPlan, target *flow.Plan, sequences map[string]int64, fromStage string, journals ...[]local.Event) (recoveryPoint, error) {
	var point recoveryPoint
	if oldPlan == nil || target == nil || oldPlan.Workflow.ID != target.Workflow.ID {
		return point, local.Reject("recover_prefix_changed", "root workflow changed")
	}
	switch {
	case source.Status == "uncertain":
		// Not ineligible: it becomes eligible the moment its owner says what
		// the unresolved execution did, and that is the one step to name.
		return point, local.Reject("recover_source_unsettled", "source Run holds an execution whose outcome nobody observed; attest it with run resolve --outcome applied|not_applied, then run it again")
	case source.Status == "failed" && source.Outcome == nil:
		frontier, attempt, err := recoveryFrontier(source, journals...)
		if err != nil {
			return point, err
		}
		reason := "failed Attempt outputs were not all sealed"
		if attempt == nil {
			reason = "recorded technical failure runs the whole root stage again"
		}
		point = recoveryPoint{StageID: frontier.StageID, Activation: frontier, Attempt: attempt, Cutoff: sequences[frontier.ID], Reason: reason}
	case source.Status == "completed" && source.Outcome != nil, source.Status == "cancelled":
		declared := target.Workflow.Resumable
		if source.Status == "cancelled" && (declared == nil || !declared.FromCancelled) {
			return point, local.Reject("resume_undeclared", "workflow "+target.Workflow.ID+" does not declare resumable from_cancelled, so its cancelled Run is not resumed")
		}
		if source.Status == "completed" && (declared == nil || !slices.Contains(declared.FromOutcomes, *source.Outcome)) {
			return point, local.Reject("resume_undeclared", "workflow "+target.Workflow.ID+" does not declare resumable from_outcomes "+*source.Outcome+", so its Run is not resumed")
		}
		if source.Settled == nil || recoverySourceUnsettled(source) {
			return point, local.Reject("recover_source_unsettled", "source Run holds active work or an unresolved obligation")
		}
		stopped, err := resumeStop(source, oldPlan, sequences)
		if err != nil {
			return point, err
		}
		point = stopped
	default:
		return point, local.Reject("recover_source_ineligible", "only a technically failed, ended or cancelled Run is run again")
	}
	if fromStage != "" {
		chosen := source.activationForInvocation(source.RootInvocationID, fromStage)
		if chosen == nil || chosen.Status != "completed" || chosen.Settled == nil || sequences[chosen.ID] == 0 || sequences[chosen.ID] >= point.Cutoff {
			return recoveryPoint{}, local.Reject("resume_from_stage_invalid", "stage "+fromStage+" is not an accepted stage of the source's root workflow run before "+point.StageID)
		}
		point = recoveryPoint{StageID: fromStage, Activation: chosen, Cutoff: sequences[chosen.ID], Reason: "the operator chose to start again from this accepted stage"}
	}
	switch target.Workflow.Definition.Stages[point.StageID].Kind {
	case "step", "call", "repeat":
	default:
		return recoveryPoint{}, local.Reject("resume_frontier_unsupported", "the source stopped at "+point.StageID+", which is not a step, call or repeat; name an accepted stage before it with --from-stage")
	}
	return point, nil
}

// resumeStop is where an ended or cancelled Run stopped, read with the same
// routing the driver used. Two candidates are never guessed between.
func resumeStop(source Run, p *flow.Plan, sequences map[string]int64) (recoveryPoint, error) {
	root := source.RootInvocationID
	ambiguous := local.Reject("resume_frontier_ambiguous", "the stage the source stopped at cannot be named from its record; name an accepted stage with --from-stage")
	if source.Status == "completed" {
		for _, a := range source.Activations {
			if a.InvocationID != root || a.Kind != "finish" || a.Status != "completed" {
				continue
			}
			arrival := arrivalAt(source, p, root, a.StageID)
			if arrival == nil {
				return recoveryPoint{}, ambiguous
			}
			stopped := source.activationForInvocation(root, arrival.StageID)
			if stopped == nil {
				return recoveryPoint{}, ambiguous
			}
			return recoveryPoint{StageID: stopped.StageID, Activation: stopped, Cutoff: sequences[stopped.ID], Reason: "the Run ended " + *source.Outcome + " on the result of this stage"}, nil
		}
		return recoveryPoint{}, ambiguous
	}
	var cancelled, last *Activation
	for _, a := range source.Activations {
		if a.InvocationID != root {
			continue
		}
		if a.Status == "cancelled" {
			if cancelled != nil {
				return recoveryPoint{}, ambiguous
			}
			cancelled = a
		}
		if a.Status == "completed" && (last == nil || sequences[a.ID] > sequences[last.ID]) {
			last = a
		}
	}
	if cancelled != nil {
		return recoveryPoint{StageID: cancelled.StageID, Activation: cancelled, Cutoff: sequences[cancelled.ID], Reason: "the Run was cancelled at this stage"}, nil
	}
	// Cancelled between stages: the next stage was never activated, and it is
	// where the last accepted one routed.
	if last == nil {
		return recoveryPoint{}, ambiguous
	}
	_, next, _, ok := routeTaken(source, p, last)
	if !ok {
		return recoveryPoint{}, ambiguous
	}
	return recoveryPoint{StageID: next, Cutoff: math.MaxInt64, Reason: "the Run was cancelled before this stage started"}, nil
}

// recoveryCandidateRef reads the immutable result-intake record rather than
// the failed Attempt's cleared in-memory candidate or its mutable output slot.
func recoveryCandidateRef(events []local.Event, attemptID string) (ArtifactRef, error) {
	var selected ArtifactRef
	for _, event := range events {
		if event.Type != "attempt.result_candidate" || event.Version != 1 {
			continue
		}
		var record struct {
			AttemptID       string      `json:"attempt_id"`
			CandidateDigest string      `json:"candidate_digest"`
			Disposition     string      `json:"disposition"`
			EvidenceRef     ArtifactRef `json:"evidence_ref"`
		}
		if err := json.Unmarshal(event.Data, &record); err != nil {
			return ArtifactRef{}, local.Reject("recover_candidate_invalid", "candidate event cannot be decoded")
		}
		if record.AttemptID != attemptID || record.Disposition != "candidate" {
			continue
		}
		if record.EvidenceRef.ArtifactID == "" || record.EvidenceRef.Revision < 1 || record.EvidenceRef.Digest == "" || record.EvidenceRef.Digest != record.CandidateDigest {
			return ArtifactRef{}, local.Reject("recover_candidate_invalid", "candidate event has no matching sealed evidence reference")
		}
		if selected != (ArtifactRef{}) && selected != record.EvidenceRef {
			return ArtifactRef{}, local.Reject("recover_candidate_ambiguous", "failed Attempt has conflicting candidate evidence")
		}
		selected = record.EvidenceRef
	}
	return selected, nil
}

// recoveryEffectiveBytes resolves exact references before comparing a reused
// definition. Project profile /3 changes compiled versions throughout the
// closure when one unrelated component changes; comparing those outer refs
// would always miss a genuinely unchanged gate.
func recoveryEffectiveBytes(ref flow.Ref, definitions []PinnedDefinition, resources []PinnedResource) ([]byte, error) {
	values := make(map[flow.Ref][]byte, len(definitions)+len(resources))
	for _, definition := range definitions {
		values[definition.Ref] = definition.Bytes
	}
	for _, resource := range resources {
		values[resource.Ref] = resource.Bytes
	}
	active := map[flow.Ref]bool{}
	var resolve func(flow.Ref) (any, error)
	var normalize func(any) (any, error)
	normalize = func(value any) (any, error) {
		switch current := value.(type) {
		case map[string]any:
			if len(current) == 3 {
				id, idOK := current["id"].(string)
				version, versionOK := current["version"].(string)
				digest, digestOK := current["digest"].(string)
				if idOK && versionOK && digestOK {
					if id == "" && version == "" && digest == "" {
						return nil, nil
					}
					child := flow.Ref{ID: id, Version: version, Digest: digest}
					resolved, err := resolve(child)
					if err != nil {
						return nil, err
					}
					return map[string]any{"id": id, "effective": resolved}, nil
				}
			}
			result := make(map[string]any, len(current))
			for key, item := range current {
				resolved, err := normalize(item)
				if err != nil {
					return nil, err
				}
				result[key] = resolved
			}
			return result, nil
		case []any:
			result := make([]any, len(current))
			for index, item := range current {
				resolved, err := normalize(item)
				if err != nil {
					return nil, err
				}
				result[index] = resolved
			}
			return result, nil
		default:
			return value, nil
		}
	}
	resolve = func(current flow.Ref) (any, error) {
		data, exists := values[current]
		if !exists || len(data) == 0 || active[current] {
			return nil, local.Reject("recover_definition_unavailable", "effective definition is missing or recursive: "+current.ID)
		}
		active[current] = true
		defer delete(active, current)
		var value any
		if err := json.Unmarshal(data, &value); err != nil {
			return map[string]any{"text": string(data)}, nil
		}
		object, ok := value.(map[string]any)
		if !ok {
			return normalize(value)
		}
		// Only the definition's own compiled version is identity noise. A
		// nested schema/version field remains meaningful unless it is an exact
		// reference resolved by the branch above.
		delete(object, "version")
		return normalize(object)
	}
	value, err := resolve(ref)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode effective definition: %w", err)
	}
	return flow.Canonical(bytes.TrimSpace(encoded))
}

func recoveryEffectiveStage(stage flow.Stage, definitions []PinnedDefinition, resources []PinnedResource) ([]byte, error) {
	data, err := json.Marshal(stage)
	if err != nil {
		return nil, err
	}
	digest, err := flow.Digest(data)
	if err != nil {
		return nil, err
	}
	ref := flow.Ref{ID: "recovery:stage/effective", Version: "1.0.0", Digest: digest}
	return recoveryEffectiveBytes(ref, append(definitions, PinnedDefinition{Ref: ref, Kind: "stage", Bytes: data}), resources)
}

// RecoveryReuse is evidence from the source Run, not an execution in the new
// Run. The source identities remain visible even when its package changes.
type RecoveryReuse struct {
	InvocationID string                 `json:"source_workflow_invocation_id"`
	ActivationID string                 `json:"source_stage_activation_id"`
	StageID      string                 `json:"stage_id"`
	Kind         string                 `json:"kind"`
	StepID       string                 `json:"source_step_instance_id,omitempty"`
	AttemptID    string                 `json:"source_attempt_id,omitempty"`
	Outputs      map[string]ArtifactRef `json:"output_refs,omitempty"`
	Sequence     int64                  `json:"source_event_sequence"`
}

// activationSequences reads when each activation was created from the Run's
// journal: the order the stages ran in, which the state alone does not keep.
func activationSequences(events []local.Event) (map[string]int64, error) {
	sequences := map[string]int64{}
	for _, event := range events {
		switch event.Type {
		case "state.changed":
			var record struct {
				Transitions []struct {
					ID, Kind, From, To string
				} `json:"transitions"`
			}
			if json.Unmarshal(event.Data, &record) != nil {
				return nil, local.Reject("recover_trace_invalid", "state transition journal is invalid")
			}
			for _, transition := range record.Transitions {
				if transition.Kind == "activation" && transition.From == "" && transition.To == "ready" && sequences[transition.ID] == 0 {
					sequences[transition.ID] = event.Seq
				}
			}
		case "stage.activated":
			var record struct {
				ActivationID string `json:"stage_activation_id"`
			}
			if err := json.Unmarshal(event.Data, &record); err != nil || record.ActivationID == "" || sequences[record.ActivationID] != 0 {
				return nil, local.Reject("recover_trace_invalid", "stage activation journal is ambiguous")
			}
			sequences[record.ActivationID] = event.Seq
		}
	}
	return sequences, nil
}

// recoveryTrace checks the actual settled path, including nested calls,
// repeats and owner attempts. Unsupported control shapes fail before any
// new Run or claim is created.
func recoveryTrace(source Run, oldPlan, newPlan *flow.Plan, newDefinitions []PinnedDefinition, newResources []PinnedResource, sequences map[string]int64, point recoveryPoint) ([]RecoveryReuse, map[string]map[string]ArtifactRef, error) {
	if oldPlan == nil || newPlan == nil || oldPlan.Workflow.ID != newPlan.Workflow.ID || oldPlan.Workflow.Definition.Entry != newPlan.Workflow.Definition.Entry {
		return nil, nil, local.Reject("recover_prefix_changed", "root workflow or entry changed")
	}
	reused, rootOutputs, err := recoveryAcceptedTrace(source, oldPlan, newPlan, newDefinitions, newResources, sequences, point.Cutoff)
	if err != nil {
		return nil, nil, err
	}
	if len(reused) == 0 {
		return nil, nil, local.Reject("resume_prefix_empty", "nothing was accepted before "+point.StageID+", so there is nothing to carry; preserve the source workspace before reviewing a new start")
	}
	if err := recoveryFrontierShape(source, oldPlan, newPlan, newDefinitions, newResources, point); err != nil {
		return nil, nil, err
	}
	return reused, rootOutputs, nil
}

func recoveryFrontierShape(source Run, oldPlan, newPlan *flow.Plan, newDefinitions []PinnedDefinition, newResources []PinnedResource, point recoveryPoint) error {
	oldFrontier, oldOK := oldPlan.Workflow.Definition.Stages[point.StageID]
	newFrontier, newOK := newPlan.Workflow.Definition.Stages[point.StageID]
	if !oldOK || !newOK || oldFrontier.Kind != newFrontier.Kind {
		return local.Reject("recover_frontier_unsupported", "stage "+point.StageID+" is absent from the target workflow or changed its kind")
	}
	// The stage run again may change what it runs -- its step or the workflow
	// it calls; its incoming bindings and route cannot. Otherwise the carried
	// prefix would feed a different action.
	oldFrontier.StepRef, newFrontier.StepRef = flow.Ref{}, flow.Ref{}
	oldFrontier.WorkflowRef, newFrontier.WorkflowRef = flow.Ref{}, flow.Ref{}
	oldFrontier.BodyWorkflowRef, newFrontier.BodyWorkflowRef = flow.Ref{}, flow.Ref{}
	oldShape, err := recoveryEffectiveStage(oldFrontier, source.Definitions, source.ContextResources)
	if err != nil {
		return err
	}
	newShape, err := recoveryEffectiveStage(newFrontier, newDefinitions, newResources)
	if err != nil {
		return err
	}
	if !bytes.Equal(oldShape, newShape) {
		return local.Reject("recover_frontier_changed", "stage "+point.StageID+" changed its bindings or route")
	}
	return nil
}

// recoveryAcceptedTrace checks only executions actually recorded in one Run.
// Its event sequences are never compared with those of another Run.
func recoveryAcceptedTrace(source Run, oldPlan, newPlan *flow.Plan, newDefinitions []PinnedDefinition, newResources []PinnedResource, sequences map[string]int64, cutoff int64) ([]RecoveryReuse, map[string]map[string]ArtifactRef, error) {
	oldPlans, newPlans := map[string]*flow.Plan{source.RootInvocationID: oldPlan}, map[string]*flow.Plan{source.RootInvocationID: newPlan}
	resolving := map[string]bool{}
	var resolveInvocation func(string) error
	resolveInvocation = func(id string) error {
		if newPlans[id] != nil {
			return nil
		}
		if resolving[id] {
			return local.Reject("recover_trace_invalid", "nested invocation ancestry is cyclic")
		}
		resolving[id] = true
		defer delete(resolving, id)
		inv := source.Invocations[id]
		if inv == nil || inv.ParentInvocationID == "" || inv.CallerActivationID == "" || inv.Status != "completed" {
			return local.Reject("recover_trace_invalid", "nested invocation is missing or unsettled")
		}
		if err := resolveInvocation(inv.ParentInvocationID); err != nil {
			return err
		}
		caller := source.Activations[inv.CallerActivationID]
		if caller == nil || caller.InvocationID != inv.ParentInvocationID || caller.Kind != "call" && caller.Kind != "repeat" && caller.Kind != flow.OwnerAttemptStage {
			return local.Reject("recover_topology_unsupported", "source Run history contains an unsupported nested caller")
		}
		oldChild := oldPlans[inv.ParentInvocationID].BodyPlan(caller.StageID)
		newChild := newPlans[inv.ParentInvocationID].BodyPlan(caller.StageID)
		if oldChild == nil || newChild == nil || oldChild.Workflow.ID != newChild.Workflow.ID || oldChild.Workflow.Definition.Entry != newChild.Workflow.Definition.Entry {
			return local.Reject("recover_prefix_changed", "nested workflow or entry changed")
		}
		if caller.Kind == flow.OwnerAttemptStage {
			stage := oldPlans[inv.ParentInvocationID].Workflow.Definition.Stages[caller.StageID]
			record := source.ownerRecord(inv)
			if record == nil || record.AuthorizedAttemptID == "" || inv.WorkflowRef != planRef(oldChild) ||
				record.DefinitionID != stage.DecisionID || inv.Inputs[stage.TargetInput] != record.OwnerTarget.Target ||
				inv.Inputs[stage.ReportInput] != record.OwnerTarget.Report {
				return local.Reject("recover_trace_invalid", "source owner attempt is missing its original authorization: "+caller.StageID)
			}
		}
		oldPlans[id], newPlans[id] = oldChild, newChild
		return nil
	}
	reused := make([]RecoveryReuse, 0, len(source.Activations))
	rootOutputs := map[string]map[string]ArtifactRef{}
	// In journal order, so a changed prefix is reported at its first changed
	// stage: that is the one a restart has to begin from, and a map order
	// named any of them.
	activations := slices.Collect(maps.Values(source.Activations))
	slices.SortFunc(activations, func(a, b *Activation) int {
		if a == nil || b == nil {
			return 0
		}
		if order := cmp.Compare(sequences[a.ID], sequences[b.ID]); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	// changed names the way out: a root stage can be started again from, a
	// nested one only from a root stage before it.
	changed := func(activation *Activation, what string, present bool) error {
		hint := "; resume from an accepted root stage before it with --from-stage"
		if present && activation.InvocationID == source.RootInvocationID {
			hint = "; resume with --from-stage " + activation.StageID + " to run it and everything after it again"
		}
		return local.Reject("recover_prefix_changed", what+activation.StageID+hint)
	}
	for _, activation := range activations {
		if activation == nil {
			continue
		}
		// Only what the source accepted before the point is carried; the
		// point itself, anything it called and everything after run again.
		sequence := sequences[activation.ID]
		if sequence == 0 {
			return nil, nil, local.Reject("recover_trace_invalid", "accepted stage is missing from the prefix journal")
		}
		if sequence >= cutoff {
			continue
		}
		if activation.Status != "completed" || activation.Settled == nil {
			return nil, nil, local.Reject("recover_trace_invalid", "source prefix contains an unsettled stage")
		}
		if err := resolveInvocation(activation.InvocationID); err != nil {
			return nil, nil, err
		}
		switch activation.Kind {
		case "step", "call", "repeat", "choice", "finish", flow.OwnerAttemptStage:
		default:
			return nil, nil, local.Reject("recover_topology_unsupported", "source Run history contains unsupported stage kind "+activation.Kind)
		}
		oldStage, oldOK := oldPlans[activation.InvocationID].Workflow.Definition.Stages[activation.StageID]
		newStage, newOK := newPlans[activation.InvocationID].Workflow.Definition.Stages[activation.StageID]
		if !oldOK || !newOK || oldStage.Kind != activation.Kind || newStage.Kind != activation.Kind {
			return nil, nil, changed(activation, "stage is missing or changed: ", newOK && newStage.Kind == activation.Kind)
		}
		oldEffective, err := recoveryEffectiveStage(oldStage, source.Definitions, source.ContextResources)
		if err != nil {
			return nil, nil, err
		}
		newEffective, err := recoveryEffectiveStage(newStage, newDefinitions, newResources)
		if err != nil {
			return nil, nil, err
		}
		if !bytes.Equal(oldEffective, newEffective) {
			return nil, nil, changed(activation, "effective contract changed at stage ", true)
		}
		entry := RecoveryReuse{InvocationID: activation.InvocationID, ActivationID: activation.ID, StageID: activation.StageID, Kind: activation.Kind, Sequence: sequence}
		if activation.Kind == "step" {
			step := source.Steps[activation.StepID]
			if step == nil || step.Status != "completed" || step.Ref != oldStage.StepRef || len(step.AttemptIDs) == 0 {
				return nil, nil, local.Reject("recover_trace_invalid", "accepted step evidence is missing")
			}
			attemptID := step.AttemptIDs[len(step.AttemptIDs)-1]
			attempt := source.Attempts[attemptID]
			if attempt == nil || attempt.Settled == nil || attempt.Accepted == nil || attempt.Accepted.Verdict != step.Verdict || !reflect.DeepEqual(attempt.Accepted.Outputs, step.Outputs) {
				return nil, nil, local.Reject("recover_trace_invalid", "accepted Attempt evidence is missing")
			}
			entry.StepID, entry.AttemptID, entry.Outputs = step.ID, attemptID, step.Outputs
		} else if activation.Kind == "call" || activation.Kind == "repeat" {
			child := source.currentBody(activation)
			if child == nil || child.Status != "completed" {
				return nil, nil, local.Reject("recover_trace_invalid", "nested workflow has no accepted exports")
			}
			entry.Outputs = child.Outputs
		} else if activation.Kind == flow.OwnerAttemptStage {
			entry.Outputs, err = recoveryOwnerOutputs(source, activation, oldStage)
			if err != nil {
				return nil, nil, err
			}
		}
		if activation.InvocationID == source.RootInvocationID && len(entry.Outputs) != 0 {
			rootOutputs[activation.StageID] = entry.Outputs
		}
		reused = append(reused, entry)
	}
	return reused, rootOutputs, nil
}

// Preserve the accepted body outputs and the reserved outputs of a declined
// request. The decision stays in the Run that recorded it.
func recoveryOwnerOutputs(source Run, activation *Activation, stage flow.Stage) (map[string]ArtifactRef, error) {
	missing := local.Reject("recover_trace_invalid", "source owner attempt is missing its settled decision or exports: "+activation.StageID)
	target, stopped, err := source.ownerStopOutput(activation, flow.OwnerTargetPort)
	if err != nil {
		return nil, missing
	}
	body := source.currentBody(activation)
	if stopped {
		report, _, err := source.ownerStopOutput(activation, flow.OwnerReportPort)
		if err != nil {
			return nil, missing
		}
		outputs := map[string]ArtifactRef{flow.OwnerTargetPort: target, flow.OwnerReportPort: report}
		if body != nil && body.Status == "completed" {
			maps.Copy(outputs, body.Outputs)
		}
		return outputs, nil
	}
	if body == nil && activation.Owner.RecordNumber == 0 && stage.OnError != "" {
		return nil, nil
	}
	if body == nil || body.Status != "completed" || body.Outcome == nil ||
		body.OwnerRecordNumber != activation.Owner.RecordNumber || stage.OnComplete[*body.Outcome] == "" && stage.OnError == "" {
		return nil, missing
	}
	return body.Outputs, nil
}

// recoveryClaim is the source Run's tree: the claim still bound to it, or the
// fact that one was bound and has since been released.
func (e *Engine) recoveryClaim(ctx context.Context, runID string) (*ContinuationClaim, bool, error) {
	record, _, err := e.readClaims(ctx)
	if err != nil {
		return nil, false, err
	}
	released := false
	for _, claim := range record.Claims {
		if claim.RunID != runID {
			continue
		}
		if claim.Status == "active" {
			return &ContinuationClaim{ID: claim.ID, Generation: claim.Generation, Mode: claimMode(claim), Path: claim.Path}, false, nil
		}
		released = true
	}
	return nil, released, nil
}
