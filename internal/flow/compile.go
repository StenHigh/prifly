package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Plan is a validated definition snapshot, not an execution admission.
// Sequence is the F1 pass chain or the CoreProfile's deterministic topological
// order. A topological order is not a prediction of the path a Run will take.
type Plan struct {
	Profile  string
	Workflow WorkflowRevision
	// DecisionIDs are runtime definitions required by choices in this workflow.
	DecisionIDs map[string]bool
	Steps       map[string]StepDefinition
	// Calls is keyed by the caller's local stage ID. Cached definitions are
	// shared, while each runtime call creates a distinct WorkflowInvocation.
	Calls   map[string]*Plan
	Repeats map[string]*Plan
	// Maps is keyed by the map stage ID. Every item runs the same pinned body,
	// so one definition serves the whole fan-out however many items it seals.
	Maps map[string]*Plan
	// Branches is keyed by the parallel stage ID and then by branch ID. A
	// branch is an ordinary child workflow, so it shares the same cycle,
	// budget and pinning rules as a call.
	Branches  map[string]map[string]*Plan
	Sequence  []string
	Canonical []byte
	Digest    string
	Registry  Registry
	// Resources contains the selected typed context closure for CompileCore.
	// Legacy entrypoints leave it nil. Bytes never alias the supplied inventory.
	Resources ContextResources
	// Checks is the selected exact automatic-check closure. It shares parsed
	// definitions across calls/repeats, not CheckExecutions or admission costs.
	// Like Resources, only CompileCore makes this map non-nil.
	Checks             map[Ref]CheckDefinition
	schemas            map[Ref][]byte
	schemaValues       map[Ref]any
	projectionSources  map[Ref]bool
	dependencyBytes    int
	compilation        *compilation
	conditionChecked   map[Ref]bool
	publicationSources map[Ref]PublicationSourceDefinition
	ownerRepeats       map[string]bool
	bounds             executionBounds
}

// Compile validates every declared stage, including unreachable ones. Policy
// qualification, actual input bytes, executable trust and authority are checked
// by runtime before admission; successful compilation grants no permission.
func Compile(data []byte, format string, registry Registry) (*Plan, error) {
	return CompileProfile(data, format, registry, Profile)
}

// CompileProfile never infers execution semantics from newer definition bytes.
// The caller explicitly selects a supported profile and pins it in the Run.
func CompileProfile(data []byte, format string, registry Registry, profile string) (*Plan, error) {
	return compileProfile(data, format, registry, profile, false)
}

// CompilePinned reconstructs a previously admitted Run from sealed JSON. A
// nil resource inventory selects the original JSON-only profile. A cap or
// binding refused by the current compiler may be valid under the fan-out
// checks that applied when the Run was admitted.
func CompilePinned(data []byte, registry Registry, profile string, resources ContextResources) (*Plan, error) {
	if resources != nil && profile != CoreProfile {
		return nil, problem("unsupported_profile", "", "typed context resources require the Core execution profile")
	}
	compile := func(pinnedReplay bool) (*Plan, error) {
		if resources == nil {
			return compileProfile(data, "json", registry, profile, pinnedReplay)
		}
		shared := newCompilation()
		shared.pinnedReplay = pinnedReplay
		return compileContextWorkflow(data, "json", registry, resources, shared)
	}
	plan, err := compile(false)
	var rejected *Problem
	if errors.As(err, &rejected) && (rejected.Code == "missing_binding" ||
		rejected.Code == "limit_exceeded" && rejected.Path == "/limits/max_child_depth") {
		// The replay compiler relaxes only parallel depth and map required
		// bindings. All other checks still apply, including the pre-existing
		// depth and binding checks for call and repeat.
		return compile(true)
	}
	return plan, err
}

func compileProfile(data []byte, format string, registry Registry, profile string, pinnedReplay bool) (*Plan, error) {
	if profile != Profile && profile != CoreProfile {
		return nil, problem("unsupported_profile", "", "execution semantics profile is not supported")
	}
	var shared *compilation
	if profile == CoreProfile {
		shared = newCompilation()
		shared.pinnedReplay = pinnedReplay
	}
	return compileWorkflow(data, format, registry, profile, shared)
}

func compileWorkflow(data []byte, format string, registry Registry, profile string, shared *compilation) (*Plan, error) {
	value, _, err := workflowValue(data, format)
	if err != nil {
		return nil, err
	}
	contract := "WorkflowRevision"
	if object, ok := value.(map[string]any); ok && profile == CoreProfile {
		contract = workflowContract(object)
	}
	if err := validateProtocolValue(contract, value, ""); err != nil {
		return nil, err
	}
	if err := supportedWorkflowProfile(value.(map[string]any), profile, shared); err != nil {
		return nil, err
	}
	plan := &Plan{Profile: profile, Steps: make(map[string]StepDefinition), Registry: make(Registry), schemas: make(map[Ref][]byte), schemaValues: make(map[Ref]any), conditionChecked: make(map[Ref]bool), publicationSources: make(map[Ref]PublicationSourceDefinition), compilation: shared}
	if shared != nil {
		plan.Branches = make(map[string]map[string]*Plan)
		plan.Calls = make(map[string]*Plan)
		plan.Repeats = make(map[string]*Plan)
		plan.Maps = make(map[string]*Plan)
		plan.Registry, plan.schemas, plan.schemaValues = shared.pinned, shared.schemas, shared.schemaValues
		plan.Resources = shared.resources
		if plan.Resources != nil {
			if shared.checks == nil {
				shared.checks = make(map[Ref]CheckDefinition)
			}
			plan.Checks = shared.checks
		}
		plan.conditionChecked = shared.conditionChecked
	}
	if err := decodeValue(value, &plan.Workflow); err != nil {
		return nil, err
	}
	jsonBytes, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	plan.Canonical, err = Canonical(jsonBytes)
	if err != nil {
		return nil, err
	}
	plan.Digest, err = Digest(plan.Canonical)
	if err != nil {
		return nil, err
	}
	if shared != nil {
		ref := Ref{ID: plan.Workflow.ID, Version: plan.Workflow.Version, Digest: plan.Digest}
		if plan.isContextResource(ref) {
			return nil, problem("resource_type_mismatch", "", "context resource cannot be a workflow definition")
		}
		if err := shared.enter(ref); err != nil {
			return nil, err
		}
		defer delete(shared.active, ref)
		defer delete(shared.activeIdentities, definitionIdentity{ref.ID, ref.Version})
		shared.plans[ref] = plan
	}
	if err := plan.pinRefs(value, registry, "", make(map[Ref]bool)); err != nil {
		return nil, err
	}
	for _, name := range keys(plan.Workflow.Inputs) {
		input := plan.Workflow.Inputs[name]
		path := "/inputs/" + escapePointer(name)
		if err := plan.checkPort(input.Port, path); err != nil {
			return nil, err
		}
		if input.Configuration != nil {
			if input.Format != "json" || input.SchemaRef == nil {
				return nil, problem("unsupported", path+"/configuration", "configuration values require a JSON input port")
			}
			if len(input.Configuration.Default) != 0 {
				if err := plan.ValidateJSON(*input.SchemaRef, input.Configuration.Default); err != nil {
					return nil, problem("invalid_default", path+"/configuration/default", err.Error())
				}
			}
		}
	}
	for _, name := range keys(plan.Workflow.Outputs) {
		output := plan.Workflow.Outputs[name]
		path := "/outputs/" + escapePointer(name)
		if err := plan.checkPort(output.Port, path); err != nil {
			return nil, err
		}
		for _, outcome := range output.RequiredFor {
			if !slices.Contains(plan.Workflow.AllowedOutcomes, outcome) {
				return nil, problem("invalid_outcome", path+"/required_for", "output requires an outcome not allowed by workflow")
			}
		}
	}
	stepCache := make(map[Ref]StepDefinition)
	if shared != nil {
		stepCache = shared.steps
	}
	for _, id := range keys(plan.Workflow.Definition.Stages) {
		stage := plan.Workflow.Definition.Stages[id]
		if stage.Kind == "parallel" {
			branches := map[string]*Plan{}
			for i, branch := range stage.ParallelBranches {
				child, err := shared.child(plan, branch.WorkflowRef, fmt.Sprintf("/definition/stages/%s/branches/%d/workflow_ref", escapePointer(id), i))
				if err != nil {
					return nil, err
				}
				branches[branch.ID] = child
			}
			plan.Branches[id] = branches
			continue
		}
		if stage.Kind == "call" || stage.Kind == "repeat" || stage.Kind == OwnerAttemptStage || stage.Kind == "map" {
			ref, field := stage.WorkflowRef, "workflow_ref"
			if stage.Kind == "repeat" || stage.Kind == OwnerAttemptStage || stage.Kind == "map" {
				ref, field = stage.BodyWorkflowRef, "body_workflow_ref"
			}
			child, err := shared.child(plan, ref, "/definition/stages/"+escapePointer(id)+"/"+field)
			if err != nil {
				return nil, err
			}
			switch stage.Kind {
			case "call":
				plan.Calls[id] = child
			case "repeat", OwnerAttemptStage:
				plan.Repeats[id] = child
			default:
				plan.Maps[id] = child
			}
			continue
		}
		if stage.Kind != "step" {
			continue
		}
		path := "/definition/stages/" + escapePointer(id) + "/step_ref"
		if step, exists := stepCache[stage.StepRef]; exists {
			plan.Steps[id] = step
			continue
		}
		step, err := plan.loadStep(stage.StepRef, path)
		if err != nil {
			return nil, err
		}
		plan.Steps[id] = step
		stepCache[stage.StepRef] = step
	}
	for id, stage := range plan.Workflow.Definition.Stages {
		if stage.TechnicalRetries == 0 {
			continue
		}
		// The author of the step says whether repeating it is safe; the author
		// of the graph says how many times. A stage that asks to repeat a step
		// declared never repeatable is refused here rather than accepted and
		// quietly ignored, which would read as a budget that exists.
		step := plan.Steps[id]
		if !RepeatableRetryClasses[step.Effects.RetryClass] {
			return nil, problem("unsupported_retries", "/definition/stages/"+escapePointer(id)+"/technical_retries", "this step declares retry_class "+step.Effects.RetryClass+": repeating it is the step author's decision, and it says no")
		}
		// "pure" means the step leaves nothing behind, so a step that claims it
		// while declaring an effect is contradicting itself, and a budget is
		// the one place where believing the wrong half repeats a partial write.
		// A step that really may write and really may repeat says idempotent.
		if step.Effects.RetryClass == "pure" && step.Effects.Class != "none" {
			return nil, problem("unsupported_retries", "/definition/stages/"+escapePointer(id)+"/technical_retries", "this step declares retry_class pure and effects.class "+step.Effects.Class+": a step that leaves something behind is not pure, and a budget would repeat that; declare idempotent if repeating it is genuinely safe")
		}
	}
	if err := plan.checkCheckpoint(); err != nil {
		return nil, err
	}
	if continuation := plan.Workflow.Continuation; continuation != nil {
		for _, name := range keys(continuation.Inputs) {
			if _, exists := plan.Workflow.Inputs[name]; !exists {
				return nil, problem("invalid_continuation", "/continuation/inputs/"+escapePointer(name), "the continuation fills an input this workflow does not declare")
			}
		}
	}
	checkGraph := plan.checkGraph
	if profile == CoreProfile {
		checkGraph = plan.checkCoreGraph
	}
	if err := checkGraph(); err != nil {
		return nil, err
	}
	if shared != nil && len(shared.active) == 1 {
		if err := plan.checkPublicationCompositions(); err != nil {
			return nil, err
		}
	}
	return plan, nil
}

// checkCheckpoint holds a workflow to one checkpoint shape. A step stage names
// the output that reports it, and that output carries the declared schema; a
// workflow it calls reports into the same Run, so it may only declare the same
// one. The last accepted checkpoint of a Run is then always one shape, which a
// continuation's input can be checked against.
func (p *Plan) checkCheckpoint() error {
	declared := p.Workflow.Checkpoint
	for _, id := range keys(p.Workflow.Definition.Stages) {
		stage := p.Workflow.Definition.Stages[id]
		if stage.Checkpoint == "" {
			continue
		}
		path := "/definition/stages/" + escapePointer(id) + "/checkpoint"
		if declared == nil {
			return problem("invalid_checkpoint", path, "the stage reports a checkpoint this workflow does not declare")
		}
		output, exists := p.Steps[id].Outputs[stage.Checkpoint]
		if !exists {
			return problem("invalid_checkpoint", path, "the step declares no output named "+stage.Checkpoint)
		}
		if output.Format != "json" || output.SchemaRef == nil || *output.SchemaRef != declared.SchemaRef {
			return problem("invalid_checkpoint", path, "the output "+stage.Checkpoint+" does not carry the workflow's checkpoint schema")
		}
	}
	children := map[string]*Plan{}
	for id, child := range p.Calls {
		children["/definition/stages/"+escapePointer(id)] = child
	}
	for id, child := range p.Repeats {
		children["/definition/stages/"+escapePointer(id)] = child
	}
	for id, child := range p.Maps {
		children["/definition/stages/"+escapePointer(id)] = child
	}
	for id, branches := range p.Branches {
		for branch, child := range branches {
			children["/definition/stages/"+escapePointer(id)+"/branches/"+escapePointer(branch)] = child
		}
	}
	for _, path := range keys(children) {
		child := children[path].Workflow.Checkpoint
		if child != nil && (declared == nil || child.SchemaRef != declared.SchemaRef) {
			return problem("invalid_checkpoint", path, "the called workflow declares a checkpoint of another schema; a Run keeps one checkpoint shape")
		}
	}
	return nil
}

func supportedWorkflowProfile(workflow map[string]any, profile string, shared *compilation) error {
	stages := workflow["definition"].(map[string]any)["stages"].(map[string]any)
	workflowVersion, _ := workflow["schema_version"].(string)
	for _, id := range keys(stages) {
		stage := stages[id].(map[string]any)
		path := "/definition/stages/" + escapePointer(id)
		if stage["kind"] != "step" && stage["kind"] != "finish" && !(profile == CoreProfile && (stage["kind"] == "choice" || stage["kind"] == "call" || stage["kind"] == "repeat" || stage["kind"] == OwnerAttemptStage || stage["kind"] == "parallel" || stage["kind"] == "map" || stage["kind"] == "wait")) {
			return problem("unsupported", path+"/kind", fmt.Sprintf("%s does not support %v", profile, stage["kind"]))
		}
		for _, field := range []string{"compensation", "on_error"} {
			if field == "on_error" && profile == CoreProfile {
				continue
			}
			if _, exists := stage[field]; exists {
				return problem("unsupported", path+"/"+field, profile+" does not support "+field)
			}
		}
		if on, ok := stage["on"].(map[string]any); ok {
			for _, verdict := range keys(on) {
				if stage["kind"] == "parallel" {
					if !slices.Contains([]string{"satisfied", "unsatisfied"}, verdict) {
						return problem("unsupported", path+"/on/"+verdict, "a parallel stage routes on its join result, not on an outcome")
					}
					continue
				}
				if stage["kind"] == "map" {
					// A collection that turned out to be empty is not a join
					// result, so it gets a route of its own beside the two.
					if !slices.Contains([]string{"satisfied", "unsatisfied", "empty"}, verdict) {
						return problem("unsupported", path+"/on/"+verdict, "a map stage routes on its join result or on an empty collection")
					}
					continue
				}
				if stage["kind"] == "call" {
					if !slices.Contains([]string{"succeeded", "rejected", "no_work", "partial", "completed_with_waivers"}, verdict) {
						return problem("unsupported", path+"/on/"+verdict, "child outcome is not supported by "+profile)
					}
					continue
				}
				if !slices.Contains(VerdictsRequiredBy(workflowVersion), verdict) {
					return problem("unsupported", path+"/on/"+verdict, "verdict route is not supported by "+profile+" at workflow revision "+workflowVersion)
				}
			}
		}
		// Only the revision that introduced impossible_verdicts answers for
		// completeness. A Run sealed under an older contract is recompiled on
		// every load, so applying the new rule to it would refuse to resume
		// work that was already accepted.
		if _, declared := stage["technical_retries"]; declared && stage["kind"] != "step" {
			return problem("unsupported_retries", path+"/technical_retries", "only a step stage repeats: a control stage has no attempt to take again")
		}
		if stage["kind"] == "step" && slices.Contains(verdictRevisions, workflowVersion) {
			// A document raised to this revision by a project's insertion carries
			// stages nobody in this project wrote. Requiring completeness of them
			// asks the project to answer for a package author's routing, which it
			// cannot do and cannot get done: the only exits were dropping the
			// declaration or waiting for someone else's release. The declaration
			// itself is the mark of a stage its author owns, so the rule applies
			// there and the rest are named instead of refused.
			_, declares := stage["impossible_verdicts"]
			if shared != nil && shared.raisedByInsertion && !declares {
				if err := checkVerdictCoverage(stage, path, workflowVersion); err != nil {
					shared.unclosedPackageStages = append(shared.unclosedPackageStages, id)
				}
			} else if err := checkVerdictCoverage(stage, path, workflowVersion); err != nil {
				return err
			}
		}
		for _, field := range []string{"input_bindings", "output_bindings", "initial_bindings", "next_bindings"} {
			bindings, _ := stage[field].(map[string]any)
			for _, port := range keys(bindings) {
				binding := bindings[port].(map[string]any)
				bindingPath := path + "/" + field + "/" + escapePointer(port)
				streamVersion := workflowVersion == "3" || workflowVersion == WorkflowRevisionVerdictVersion || WorkflowRevisionAtLeast(workflowVersion, WorkflowRevisionDecisionVersion)
				streamBinding := profile == CoreProfile && streamVersion && (binding["from"] == "publication" && stage["kind"] == "call" && field == "input_bindings" || binding["from"] == "subscription" && stage["kind"] == "repeat" && (field == "initial_bindings" || field == "next_bindings"))
				if !slices.Contains([]any{"workflow_input", "stage_output", "literal"}, binding["from"]) && !(profile == CoreProfile && (stage["kind"] == "repeat" || stage["kind"] == OwnerAttemptStage) && field == "next_bindings" && binding["from"] == "iteration_output") && !streamBinding {
					return problem("unsupported", bindingPath+"/from", "binding source is not supported by "+profile)
				}
				for _, projection := range []string{"pointer", "projected_schema_ref"} {
					if _, exists := binding[projection]; exists && profile == Profile {
						return problem("unsupported", bindingPath+"/"+projection, "only whole-port bindings are supported")
					}
				}
			}
		}
	}
	limits := workflow["limits"].(map[string]any)
	if n, _ := limits["max_parallelism"].(json.Number).Float64(); n != 1 {
		// The foundation profile advances one stage at a time by definition.
		// Core admits concurrent attempts up to what this build is qualified
		// for; beyond that a definition would claim simultaneity nobody tested.
		if profile != CoreProfile {
			return problem("unsupported", "/limits/max_parallelism", profile+" permits one active Attempt")
		}
		if n < 1 || n > MaxQualifiedParallelism {
			return problem("unsupported", "/limits/max_parallelism", fmt.Sprintf("%s is qualified for 1 to %d active Attempts", profile, MaxQualifiedParallelism))
		}
	}
	if n, _ := limits["max_child_depth"].(json.Number).Float64(); n != 0 && profile == Profile {
		return problem("unsupported", "/limits/max_child_depth", "child invocations are not supported")
	}
	for _, outcome := range workflow["allowed_outcomes"].([]any) {
		// completed_with_waivers is not a second kind of success: it is the
		// declared success reported with its quality reduction still visible.
		// The published state already carries it on any invocation, so a
		// workflow that may rest on a waived check must be able to declare it.
		core := profile == CoreProfile && (outcome == "partial" || outcome == "completed_with_waivers")
		if !slices.Contains([]any{"succeeded", "rejected", "no_work"}, outcome) && !core {
			return problem("unsupported", "/allowed_outcomes", "outcome is not supported by "+profile)
		}
	}
	return nil
}

// StepVerdicts is the closed set a StepResult may carry. Nothing in the
// protocol narrows it by step kind, adapter or effect class, so every step
// stage answers for all four.
var StepVerdicts = []string{"pass", "fail", "needs_revision", "no_work", "blocked"}

// sealedRevisionVerdicts is the set revisions 4 and 5 were published answering
// for. It is written out rather than derived from StepVerdicts on purpose: a
// plan is recompiled from sealed bytes on every read of its Run, so a set
// derived from the growing list would make a document that read yesterday
// incomplete today. Those bytes cannot name a verdict added later, and their
// published schema refuses to, so the rule has to stop where they stopped.
var sealedRevisionVerdicts = []string{"pass", "fail", "needs_revision", "no_work"}

// VerdictsRequiredBy is the set a revision must answer for. A revision that can
// name every legal verdict answers for every legal verdict: one nobody has to
// route is one an author can forget. Every caller asking "which verdicts does
// this document deal in" asks this and not StepVerdicts: the global list is
// what a StepResult may legally carry, which is a different question and grows.
func VerdictsRequiredBy(workflowVersion string) []string {
	if WorkflowRevisionAtLeast(workflowVersion, WorkflowRevisionBlockedVersion) {
		return StepVerdicts
	}
	return sealedRevisionVerdicts
}

// WorkflowRevisionVerdictVersion is the WorkflowRevision schema_version that
// introduced impossible_verdicts and, with it, the requirement that a step
// stage answer for every verdict. Bytes sealed under an earlier version cannot
// carry the declaration and are not judged by the rule: they keep accepting the
// report and reporting the routing gap at run time.
const WorkflowRevisionVerdictVersion = "4"

// RepeatableRetryClasses are the step retry classes a technical failure may be
// taken again under. "deduplicated" and "reconcile_required" describe external
// effects that need their own protocol before a second attempt, and "never"
// speaks for itself.
var RepeatableRetryClasses = map[string]bool{"pure": true, "idempotent": true}

// WorkflowRevisionRetryVersion is the WorkflowRevision schema_version that
// introduced technical_retries. An earlier document cannot carry the field, so
// its stages keep ending the Run on the first technical failure.
const WorkflowRevisionRetryVersion = "5"

// WorkflowRevisionBlockedVersion is the WorkflowRevision schema_version that
// answers for the verdict a step returns when it could not judge the work at
// all. Revisions 4 and 5 were sealed before that verdict existed and cannot
// name it, so they keep answering for the four they were published with.
const WorkflowRevisionBlockedVersion = "6"

// WorkflowRevisionContinuationVersion is the WorkflowRevision schema_version
// in which a workflow declares its checkpoint and what it continues from. It
// answers for the same verdicts as revision 6.
const WorkflowRevisionContinuationVersion = "7"

// WorkflowRevisionResumeVersion is the WorkflowRevision schema_version in
// which a workflow declares that its own stopped Runs may be resumed. It
// answers for the same verdicts as revision 6.
const WorkflowRevisionResumeVersion = "8"

// WorkflowRevisionDecisionVersion adds scoped runtime decision fields to choices.
const WorkflowRevisionDecisionVersion = "9"

const WorkflowRevisionOwnerAttemptVersion = "10"
const OwnerAttemptStage = "owner_attempt"

// verdictRevisions are the revisions the completeness rule applies to, in the
// order they were introduced. Each answers for the set VerdictsRequiredBy gives
// it, never for the global list.
var verdictRevisions = []string{WorkflowRevisionVerdictVersion, WorkflowRevisionRetryVersion, WorkflowRevisionBlockedVersion, WorkflowRevisionContinuationVersion, WorkflowRevisionResumeVersion, WorkflowRevisionDecisionVersion, WorkflowRevisionOwnerAttemptVersion}

// WorkflowRevisionAtLeast answers whether the first revision is the second or
// newer, by the order they were introduced. A revision this build does not know
// is not comparable and answers false either way: read with slices.Index alone
// it answered that every known revision is at least an unknown one, which is
// how a caller raising a document would have lowered one it cannot reason
// about.
func WorkflowRevisionAtLeast(version, other string) bool {
	at, to := slices.Index(WorkflowRevisions, version), slices.Index(WorkflowRevisions, other)
	return at >= 0 && to >= 0 && at >= to
}

func workflowContract(object map[string]any) string {
	version, _ := object["schema_version"].(string)
	if version != "1" && slices.Contains(WorkflowRevisions, version) {
		return "WorkflowRevisionV" + version
	}
	return "WorkflowRevision"
}

// WorkflowRevisions are every revision this build compiles, oldest first. A
// caller asking "may I load this document" asks here: the same list written
// out a second time is how a new revision comes to be compiled by one check
// and refused by another.
var WorkflowRevisions = append([]string{"1", "2", "3"}, verdictRevisions...)

// checkVerdictCoverage refuses a step stage that leaves a verdict its step can
// return undeclared. An author certain a verdict cannot occur here says so in
// impossible_verdicts; saying nothing is not that statement, and the sealed
// graph used to carry the difference into a Run that died on the seventh step.
// The set is the revision's own: see verdictsRequiredBy.
func checkVerdictCoverage(stage map[string]any, path, workflowVersion string) error {
	on, _ := stage["on"].(map[string]any)
	declared, _ := stage["impossible_verdicts"].([]any)
	impossible := make(map[string]bool, len(declared))
	for _, verdict := range declared {
		impossible[verdict.(string)] = true
	}
	for _, verdict := range VerdictsRequiredBy(workflowVersion) {
		_, routed := on[verdict]
		switch {
		case routed && impossible[verdict]:
			return problem("contradictory_verdict", path+"/impossible_verdicts", "this stage routes "+verdict+" and also declares it impossible: keep the route or drop the declaration")
		case !routed && !impossible[verdict]:
			return problem("missing_handler", path+"/on/"+verdict, "this stage does not say where "+verdict+" leads: add on."+verdict+" or list "+verdict+" in impossible_verdicts")
		}
	}
	return nil
}

// pinRefs follows exact JSON dependency references, not arbitrary schema URLs.
// Repeated refs are cached and cycles terminate. Nothing reads ambient files.
func (p *Plan) pinRefs(value any, registry Registry, path string, active map[Ref]bool) error {
	return p.pinValueRefs(value, registry, path, active, definitionReferences)
}

type referenceContext uint8

const (
	definitionReferences referenceContext = iota
	schemaReference
	inputConfiguration
	workflowReference
	stepReference
	stepDefinitionReferences
	contextResourceReference
	checkReference
)

type referenceUse struct {
	ref     Ref
	context referenceContext
}

func (p *Plan) pinValueRefs(value any, registry Registry, path string, active map[Ref]bool, context referenceContext) error {
	switch value := value.(type) {
	case map[string]any:
		_, isID := value["id"].(string)
		_, isVersion := value["version"].(string)
		_, isDigest := value["digest"].(string)
		if len(value) == 3 && isID && isVersion && isDigest {
			if err := validateProtocolValue("ImmutableRef", value, path); err != nil {
				return err
			}
			var ref Ref
			if err := decodeValue(value, &ref); err != nil {
				return err
			}
			if p.compilation != nil {
				if err := p.compilation.identify(ref, path); err != nil {
					return err
				}
			}
			if p.Resources != nil {
				if context == contextResourceReference {
					return p.pinContextResource(ref, registry, path, active)
				}
				if p.isContextResource(ref) {
					return problem("resource_type_mismatch", path, "context resource cannot be used as a definition")
				}
			}
			if context == workflowReference && p.Profile == CoreProfile && !p.conditionChecked[ref] {
				if data, exists := registry[ref]; exists {
					if err := ValidateWorkflowConditions(data, "json"); err != nil {
						return err
					}
					p.conditionChecked[ref] = true
				}
			}
			canonical, pinned := p.Registry[ref]
			var expandedUses map[referenceUse]bool
			if p.compilation != nil {
				expandedUses = p.compilation.expandedUses
			}
			use := referenceUse{ref, context}
			// CompileCore pins bytes once but expands each actual reference
			// role: a schema use cannot suppress later Step/check dependencies.
			// A nil role cache preserves the delivered legacy entrypoints.
			if active[ref] || pinned && (expandedUses == nil || expandedUses[use]) {
				return nil
			}
			if !pinned && len(p.Registry)+len(p.Resources) >= 1024 || len(active) >= MaxDepth {
				return problem("dependency_limit", path, "dependency closure exceeds 1024 documents or depth 64")
			}
			if !pinned {
				data, exists := registry[ref]
				if !exists {
					return problem("missing_ref", path, "exact dependency is not supplied: "+ref.String())
				}
				var err error
				canonical, err = Canonical(data)
				if err != nil {
					return problem("invalid_dependency", path, err.Error())
				}
				digest, err := Digest(canonical)
				if err != nil || digest != ref.Digest {
					return problem("digest_mismatch", path, "dependency bytes do not match exact reference")
				}
			}
			parsed, err := Parse(canonical, "json")
			if err != nil {
				return err
			}
			if object, ok := parsed.(map[string]any); ok {
				if id, exists := object["id"]; exists && id != ref.ID {
					return problem("ref_identity_mismatch", path, "dependency id differs from exact reference")
				}
				if version, exists := object["version"]; exists && version != ref.Version {
					return problem("ref_identity_mismatch", path, "dependency version differs from exact reference")
				}
			}
			if context == checkReference && p.Checks != nil {
				// Reject recursive checks or other undeclared fields before
				// following any purported dependencies in their payload.
				definition, err := ParseCheckDefinition(canonical)
				if err != nil {
					return checkDefinitionAt(err, path)
				}
				p.Checks[ref] = definition
			}
			active[ref] = true
			if !pinned {
				dependencyBytes := &p.dependencyBytes
				if p.compilation != nil {
					dependencyBytes = &p.compilation.dependencyBytes
				}
				if *dependencyBytes+len(canonical) > 64<<20 {
					return problem("dependency_limit", path, "dependency closure exceeds 64 MiB")
				}
				*dependencyBytes += len(canonical)
				p.Registry[ref] = canonical
			}
			// JSON Schema is its own namespace: properties, const/default/enum
			// values and examples are not Pri-Fly dependency references. Schema
			// $refs are validated separately with external loading disabled.
			if context != schemaReference {
				childContext := definitionReferences
				if p.Resources != nil && context == stepReference {
					childContext = stepDefinitionReferences
				}
				if err := p.pinValueRefs(parsed, registry, path+"@"+ref.ID, active, childContext); err != nil {
					return err
				}
			}
			delete(active, ref)
			if expandedUses != nil {
				expandedUses[use] = true
			}
			return nil
		}
		for _, key := range keys(value) {
			// Only the actual literal/configuration value is instance data.
			// A stage or port named value/default is still a definition node.
			if key == "value" && value["from"] == "literal" || key == "default" && context == inputConfiguration {
				continue
			}
			childContext := definitionReferences
			if p.Checks != nil && (key == "content_check_refs" && (value["format"] == "json" || value["format"] == "blob") || key == "result_check_refs" && context == stepDefinitionReferences) {
				childContext = checkReference
			} else if p.Resources != nil && context == stepDefinitionReferences && (key == "instructions_ref" || key == "context_refs") {
				childContext = contextResourceReference
			} else if p.Resources != nil && key == "step_ref" && value["kind"] == "step" {
				childContext = stepReference
			} else if key == "schema_ref" || strings.HasSuffix(key, "_schema_ref") {
				childContext = schemaReference
			} else if key == "workflow_ref" && value["kind"] == "call" || key == "body_workflow_ref" && (value["kind"] == "repeat" || value["kind"] == OwnerAttemptStage) {
				childContext = workflowReference
			} else if key == "configuration" && (value["format"] == "json" || value["format"] == "blob") {
				if _, isInput := value["required"].(bool); isInput {
					childContext = inputConfiguration
				}
			}
			if err := p.pinValueRefs(value[key], registry, path+"/"+escapePointer(key), active, childContext); err != nil {
				return err
			}
		}
	case []any:
		for i, child := range value {
			childContext := definitionReferences
			if context == contextResourceReference || context == checkReference {
				childContext = context
			}
			if err := p.pinValueRefs(child, registry, fmt.Sprintf("%s/%d", path, i), active, childContext); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *Plan) loadStep(ref Ref, path string) (StepDefinition, error) {
	var step StepDefinition
	data := p.Registry[ref]
	value, err := Parse(data, "json")
	if err != nil {
		return step, err
	}
	name := "StepDefinition"
	if object, ok := value.(map[string]any); ok {
		// A step contract this build does not know was written for a newer
		// one. Validated against the base contract it was refused as "the
		// declared value is 1", which sends the reader to downgrade the step.
		if version, _ := object["schema_version"].(string); version != "1" && StepContractFor(version) == "" {
			if number, err := strconv.Atoi(version); err == nil && number > 1 {
				return step, problem("unsupported_contract", path+"/schema_version", "step contract "+version+" is newer than this build, which knows up to "+StepContracts[len(StepContracts)-1]+": update prifly")
			}
		}
		switch object["schema_version"] {
		case "2":
			name = "StepDefinitionV2"
		case "3":
			if p.Profile != CoreProfile {
				return step, problem("unsupported", path+"/schema_version", "artifact hooks require core-workflow/1")
			}
			name = "StepDefinitionV3"
		case "4":
			if p.Profile != CoreProfile {
				return step, problem("unsupported", path+"/schema_version", "artifact subscriptions require core-workflow/1")
			}
			name = "StepDefinitionV4"
		case "5":
			if p.Profile != CoreProfile {
				return step, problem("unsupported", path+"/schema_version", "workspace trees require core-workflow/1")
			}
			name = "StepDefinitionV5"
		case "6":
			if p.Profile != CoreProfile {
				return step, problem("unsupported", path+"/schema_version", "assisted session limits require core-workflow/1")
			}
			name = "StepDefinitionV6"
		case "7":
			if p.Profile != CoreProfile {
				return step, problem("unsupported", path+"/schema_version", "assisted session limits require core-workflow/1")
			}
			name = "StepDefinitionV7"
		case "8":
			if p.Profile != CoreProfile {
				return step, problem("unsupported", path+"/schema_version", "workspace trees require core-workflow/1")
			}
			name = "StepDefinitionV8"
		case "9":
			if p.Profile != CoreProfile {
				return step, problem("unsupported", path+"/schema_version", "a declared model profile requires core-workflow/1")
			}
			name = "StepDefinitionV9"
		case "10":
			if p.Profile != CoreProfile {
				return step, problem("unsupported", path+"/schema_version", "an output promised for the blocked verdict requires core-workflow/1")
			}
			name = "StepDefinitionV10"
		case "11":
			if p.Profile != CoreProfile {
				return step, problem("unsupported", path+"/schema_version", "a declared external write requires core-workflow/1")
			}
			name = "StepDefinitionV11"
		case "12":
			if p.Profile != CoreProfile {
				return step, problem("unsupported", path+"/schema_version", "an output promised for the blocked verdict requires core-workflow/1")
			}
			name = "StepDefinitionV12"
		case "13":
			if p.Profile != CoreProfile {
				return step, problem("unsupported", path+"/schema_version", "read-only repository workspace requires core-workflow/1")
			}
			name = "StepDefinitionV13"
		case "14":
			if p.Profile != CoreProfile {
				return step, problem("unsupported", path+"/schema_version", "a declared external write requires core-workflow/1")
			}
			name = "StepDefinitionV14"
		}
	}
	if err := validateProtocolValue(name, value, path); err != nil {
		return step, err
	}
	if err := decodeValue(value, &step); err != nil {
		return step, err
	}
	if step.RepositoryWorkspace != "" && step.Effects.Class == "workspace_write" {
		return step, problem("unsupported", path+"/repository_workspace", "read_only repository workspace cannot be combined with workspace_write")
	}
	if len(step.ResultCheckRefs) != 0 {
		if p.Checks == nil {
			return step, problem("unsupported", path+"/result_check_refs", "implement domain checks as ordinary steps")
		}
		if err := p.loadChecks(step.ResultCheckRefs, "result", path+"/result_check_refs"); err != nil {
			return step, err
		}
	}
	if len(step.ContextRefs) != 0 && p.Resources == nil {
		return step, problem("unsupported", path+"/context_refs", "F1 accepts explicit inputs; context composition belongs to F2")
	}
	switch step.Effects.Class {
	case "none", "workspace_write":
		if step.ExternalWrite != nil {
			return step, problem("unsupported", path+"/external_write", "only a step declaring effects.class external_write bounds an external write")
		}
	case "external_write":
		// The boundary is what makes the permission finite. Without it the step
		// says "I change something outside" and nothing says what, which is not
		// a permission a host can act under or an owner can review.
		if step.ExternalWrite == nil {
			return step, problem("unsupported", path+"/external_write", "a step declaring effects.class external_write declares the system, the changing operations and the target it may change")
		}
		// pure says the step leaves nothing behind, which an external write
		// contradicts. idempotent is the author's statement that running the
		// step again brings the external state to what it should be without
		// changing it twice -- an ensure, not a create. Nothing here checks
		// that statement; it decides whether an interrupted program is run
		// again without an owner's attestation.
		if step.Effects.RetryClass == "pure" {
			return step, problem("unsupported", path+"/effects/retry_class", "retry_class pure means a step without effects, and this step changes an external system: declare idempotent if running it again is safe by itself (it ensures a state rather than creating anew), otherwise deduplicated, reconcile_required or never, which stop an interrupted run until the owner attests what happened")
		}
	default:
		return step, problem("unsupported", path+"/effects/class", "destructive steps are outside F1 qualification")
	}
	for _, name := range keys(step.Inputs) {
		if err := p.checkPort(step.Inputs[name].Port, path+"/inputs/"+escapePointer(name)); err != nil {
			return step, err
		}
	}
	for _, name := range keys(step.Outputs) {
		output := step.Outputs[name]
		if err := p.checkPort(output.Port, path+"/outputs/"+escapePointer(name)); err != nil {
			return step, err
		}
		for _, verdict := range output.RequiredFor {
			if verdict == "skipped" || verdict == "waived" {
				return step, problem("unsupported", path+"/outputs/"+escapePointer(name)+"/required_for", "skip and waiver are not supported")
			}
		}
	}
	if _, err := p.schema(step.ResultSchemaRef); err != nil {
		return step, err
	}
	if err := p.checkHooks(step, path); err != nil {
		return step, err
	}
	if err := p.checkWorkspaceTrees(step, path); err != nil {
		return step, err
	}
	return step, nil
}

// stepVersionAtLeast answers whether a step contract is the named one or a
// later one. Each step contract is the previous plus its own change, so a rule
// that lists the versions allowing something has to be edited again for every
// contract after it -- and 0.13.41 shipped with v9 added to one such list and
// not the other, which made a read-only gate that asked for a model profile
// impossible to compile. Ask the question the rule means instead of naming the
// answers it had when it was written.
func stepVersionAtLeast(version, minimum string) bool {
	have, err := strconv.Atoi(version)
	if err != nil {
		return false
	}
	want, err := strconv.Atoi(minimum)
	if err != nil {
		return false
	}
	return have >= want
}

func (p *Plan) checkWorkspaceTrees(step StepDefinition, path string) error {
	if len(step.WorkspaceTrees) == 0 {
		return nil
	}
	if !stepVersionAtLeast(step.SchemaVersion, "5") {
		return problem("invalid_workspace_tree", path+"/workspace_trees", "workspace trees require StepDefinition v5 or newer")
	}
	// A binding that captures needs a step that may write; a binding that only
	// materializes needs a step that may not, because a tree read without being
	// captured on a writing step would leave its changes without a manifest.
	// The two forms never share a step: one effect class answers for all.
	materializeOnly := slices.ContainsFunc(step.WorkspaceTrees, WorkspaceTreeBinding.MaterializeOnly)
	if materializeOnly && !stepVersionAtLeast(step.SchemaVersion, "8") {
		return problem("invalid_workspace_tree", path+"/workspace_trees", "a workspace tree without output_port requires StepDefinition v8 or newer")
	}
	if materializeOnly && step.Effects.Class != "none" {
		return problem("invalid_workspace_tree", path+"/workspace_trees", "a workspace tree without output_port is materialized for a step whose effects class is none; a step that may write captures its trees through output_port")
	}
	if !materializeOnly && step.Effects.Class != "workspace_write" {
		return problem("invalid_workspace_tree", path+"/workspace_trees", "workspace trees with output_port require workspace_write; a read-only step declares input_port only under StepDefinition v8 or newer")
	}
	seenPaths, seenOutputs, seenInputs := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for index, binding := range step.WorkspaceTrees {
		bindingPath := fmt.Sprintf("%s/workspace_trees/%d", path, index)
		if seenPaths[binding.Capture.Path] || binding.OutputPort != "" && seenOutputs[binding.OutputPort] || binding.MaterializeOnly() && seenInputs[binding.InputPort] {
			return problem("invalid_workspace_tree", bindingPath, "workspace tree paths and ports must be unique")
		}
		seenPaths[binding.Capture.Path], seenOutputs[binding.OutputPort], seenInputs[binding.InputPort] = true, true, true
		if binding.MaterializeOnly() != materializeOnly {
			return problem("invalid_workspace_tree", bindingPath, "a step declares either materialize-only trees or captured trees, not both")
		}
		if len(step.ResultCheckRefs) != 0 {
			return problem("unsupported_workspace_tree_check", bindingPath, "workspace-tree results cannot use deferred acceptance checks")
		}
		var manifestRef *Ref
		if !binding.MaterializeOnly() {
			output, exists := step.Outputs[binding.OutputPort]
			if !exists || output.Format != "json" || output.SchemaRef == nil || output.SchemaRef.ID != WorkspaceTreeManifestSchemaID {
				return problem("invalid_workspace_tree", bindingPath+"/output_port", "workspace tree output names one declared JSON manifest port")
			}
			if len(output.ContentCheckRefs) != 0 {
				return problem("unsupported_workspace_tree_check", bindingPath, "workspace-tree results cannot use deferred acceptance checks")
			}
			manifestRef = output.SchemaRef
		}
		if binding.InputPort == "" {
			continue
		}
		input, exists := step.Inputs[binding.InputPort]
		if !exists || input.Format != "json" || input.SchemaRef == nil || input.SchemaRef.ID != WorkspaceTreeManifestSchemaID || manifestRef != nil && *input.SchemaRef != *manifestRef {
			return problem("invalid_workspace_tree", bindingPath+"/input_port", "workspace tree input names a compatible declared JSON manifest port")
		}
	}
	return nil
}

func (p *Plan) checkPort(port Port, path string) error {
	if len(port.ContentCheckRefs) > 0 {
		if p.Checks == nil {
			return problem("unsupported", path+"/content_check_refs", "content check plugins are not supported; use an ordinary check step")
		}
		if err := p.loadChecks(port.ContentCheckRefs, "content", path+"/content_check_refs"); err != nil {
			return err
		}
	}
	if port.SchemaRef != nil {
		if _, err := p.schema(*port.SchemaRef); err != nil {
			return problem("invalid_schema_ref", path+"/schema_ref", err.Error())
		}
	}
	return nil
}

func (p *Plan) schema(ref Ref) ([]byte, error) {
	if p.isContextResource(ref) {
		return nil, problem("resource_type_mismatch", "", "context resource cannot be used as a schema")
	}
	if schema := p.schemas[ref]; schema != nil {
		return schema, nil
	}
	data, exists := p.Registry[ref]
	if !exists {
		return nil, problem("missing_ref", "", "schema is not pinned: "+ref.String())
	}
	value, err := Parse(data, "json")
	if err != nil {
		return nil, err
	}
	if err := checkSchema(data, nil); err != nil {
		return nil, err
	}
	p.schemas[ref] = bytes.Clone(data)
	p.schemaValues[ref] = value
	return p.schemas[ref], nil
}

// ValidateJSON validates actual input/output/publication bytes against a schema
// pinned during compilation. It does not accept a mutable external schema URL.
func (p *Plan) ValidateJSON(ref Ref, data []byte) error {
	schema := p.schemas[ref]
	if schema == nil {
		return problem("missing_ref", "", "schema was not compiled: "+ref.String())
	}
	_, err := Parse(data, "json")
	if err != nil {
		return err
	}
	return checkSchema(schema, data)
}

func (p *Plan) checkGraph() error {
	w := &p.Workflow
	completed := make(map[string]string)
	reached := make(map[string]bool)
	passSeen := make(map[string]bool)
	current := w.Definition.Entry
	for {
		stage, exists := w.Definition.Stages[current]
		if !exists {
			return problem("missing_stage", "/definition", "transition target does not exist: "+current)
		}
		path := "/definition/stages/" + escapePointer(current)
		if passSeen[current] {
			return problem("cycle", path, "pass chain re-enters a stage")
		}
		reached[current] = true
		passSeen[current] = true
		p.Sequence = append(p.Sequence, current)
		if stage.Kind == "finish" {
			if err := p.checkFinish(stage, path, completed); err != nil {
				return err
			}
			break
		}
		step := p.Steps[current]
		if err := p.checkInputs(stage.InputBindings, step.Inputs, completed, path+"/input_bindings"); err != nil {
			return err
		}
		if _, exists := stage.On["pass"]; !exists {
			return problem("missing_handler", path+"/on/pass", "each F1 step requires a pass route")
		}
		for _, verdict := range []string{"fail", "needs_revision", "no_work"} {
			target, exists := stage.On[verdict]
			if !exists {
				continue // Declared impossible at v4, or simply unrouted in an older revision; either way runtime reports the routing error.
			}
			finish, exists := w.Definition.Stages[target]
			if !exists {
				return problem("missing_stage", path+"/on/"+verdict, "transition target does not exist")
			}
			if finish.Kind != "finish" {
				return problem("unsupported", path+"/on/"+verdict, "negative routes must lead directly to finish")
			}
			expected := "rejected"
			if verdict == "no_work" {
				expected = "no_work"
			}
			if finish.Outcome != expected {
				return problem("invalid_outcome", path+"/on/"+verdict, "verdict must terminate with "+expected)
			}
			completed[current] = verdict
			if err := p.checkFinish(finish, "/definition/stages/"+escapePointer(target), completed); err != nil {
				return err
			}
			reached[target] = true
		}
		completed[current] = "pass"
		current = stage.On["pass"]
	}
	for _, id := range keys(w.Definition.Stages) {
		if !reached[id] {
			return problem("unreachable_stage", "/definition/stages/"+escapePointer(id), "stage is outside the pass chain and its terminal routes")
		}
	}
	if int64(len(p.Sequence)-1) > w.Limits.MaxStepInstances {
		return problem("limit_exceeded", "/limits/max_step_instances", "limit cannot cover the pass chain")
	}
	if int64(len(p.Sequence)) > w.Limits.MaxControlTransitions {
		return problem("limit_exceeded", "/limits/max_control_transitions", "limit cannot cover stage activations on the pass chain")
	}
	return nil
}

func (p *Plan) checkInputs(bindings map[string]Binding, inputs map[string]InputPort, completed map[string]string, path string) error {
	return checkInputBindings(bindings, inputs, path, func(binding Binding, target Port, required bool, path string) error {
		return p.checkBinding(binding, target, required, completed, path)
	})
}

func checkInputBindings(bindings map[string]Binding, inputs map[string]InputPort, path string, check func(Binding, Port, bool, string) error) error {
	for _, name := range keys(inputs) {
		if _, exists := bindings[name]; inputs[name].Required && !exists {
			return problem("missing_binding", path+"/"+escapePointer(name), "required input has no binding")
		}
	}
	for _, name := range keys(bindings) {
		target, exists := inputs[name]
		if !exists {
			return problem("unknown_port", path+"/"+escapePointer(name), "input port is not declared")
		}
		if err := check(bindings[name], target.Port, target.Required, path+"/"+escapePointer(name)); err != nil {
			return err
		}
	}
	return nil
}

func (p *Plan) checkFinish(stage Stage, path string, completed map[string]string) error {
	return p.checkFinishBindings(stage, path, func(binding Binding, target Port, required bool, path string) error {
		return p.checkBinding(binding, target, required, completed, path)
	})
}

func (p *Plan) checkFinishBindings(stage Stage, path string, check func(Binding, Port, bool, string) error) error {
	if !slices.Contains(p.Workflow.AllowedOutcomes, stage.Outcome) {
		return problem("invalid_outcome", path+"/outcome", "finish outcome is not allowed by workflow")
	}
	for _, name := range keys(p.Workflow.Outputs) {
		port := p.Workflow.Outputs[name]
		if _, exists := stage.OutputBindings[name]; slices.Contains(port.RequiredFor, stage.Outcome) && !exists {
			return problem("missing_binding", path+"/output_bindings/"+escapePointer(name), "required workflow output has no export")
		}
	}
	for _, name := range keys(stage.OutputBindings) {
		target, exists := p.Workflow.Outputs[name]
		bindingPath := path + "/output_bindings/" + escapePointer(name)
		if !exists {
			return problem("unknown_port", bindingPath, "workflow output is not declared")
		}
		if err := check(stage.OutputBindings[name], target.Port, slices.Contains(target.RequiredFor, stage.Outcome), bindingPath); err != nil {
			return err
		}
	}
	return nil
}

// The reasons a bound value is not guaranteed on a path. They are decided in
// five places and printed in one, and each names a different exit: telling a
// reader whose input is merely optional to move a choice inside a called
// workflow sends them to fix something that is not there. The package session
// cut exactly that on the first version of this text. An empty reason means
// guaranteed.
const (
	unguaranteedOptionalInput   = "the workflow input is optional and has no default: make it required, give it a default, or bind the port to something present on every route"
	unguaranteedNotRequiredFor  = "the producer ran on this route, but its output is not required_for the verdict this route follows: declare it required_for that verdict, or do not read it on this route"
	unguaranteedNotEveryRoute   = "the producer does not deliver this output on every route into this stage: a choice may skip it, an on_error edge may reach here without it, or a check may fail after it wrote. Do not bind to an older producer that is guaranteed -- that value goes stale on the routes where the newer one ran. Make the producer guaranteed instead: move the choice inside the called workflow and pass the input through unchanged when its gate is off, or send the route that lacks the output somewhere that does not read it"
	unguaranteedNotEveryOutcome = "the output is not required for every outcome of the repeat body: declare it required_for each outcome the body can end in"
)

func (p *Plan) checkBinding(binding Binding, target Port, required bool, completed map[string]string, path string) error {
	var source Port
	unguaranteed := ""
	switch binding.From {
	case "workflow_input":
		input, exists := p.Workflow.Inputs[binding.Port]
		if !exists {
			return problem("unknown_port", path+"/port", "workflow input does not exist")
		}
		source = input.Port
		if !input.Required {
			unguaranteed = unguaranteedOptionalInput
		}
	case "stage_output":
		verdict, exists := completed[binding.StageID]
		if !exists {
			return problem("unavailable_output", path+"/stage_id", "producer has not executed on this path")
		}
		output, exists := p.Steps[binding.StageID].Outputs[binding.Port]
		if !exists {
			return problem("unknown_port", path+"/port", "producer output does not exist")
		}
		source = output.Port
		if !slices.Contains(output.RequiredFor, verdict) {
			unguaranteed = unguaranteedNotRequiredFor + " (" + verdict + ")"
		}
	case "literal":
		var err error
		if source, err = p.literalPort(binding, path); err != nil {
			return err
		}
	default:
		return problem("unsupported", path+"/from", "unsupported binding source")
	}
	return p.checkBoundPort(binding, source, target, required, unguaranteed, path)
}

func (p *Plan) literalPort(binding Binding, path string) (Port, error) {
	source := Port{Format: "json", SchemaRef: binding.SchemaRef}
	if binding.SchemaRef == nil {
		return source, problem("missing_ref", path+"/schema_ref", "literal requires a schema")
	}
	if _, err := p.schema(*binding.SchemaRef); err != nil {
		return source, err
	}
	if err := p.ValidateJSON(*binding.SchemaRef, binding.Value); err != nil {
		return source, problem("invalid_literal", path+"/value", err.Error())
	}
	return source, nil
}

func (p *Plan) checkBoundPort(binding Binding, source, target Port, required bool, unguaranteed string, path string) error {
	if required && unguaranteed != "" {
		// The refusal is right; what an author did under its pressure was not
		// always. A package bound review and commit to the one producer
		// guaranteed on every route -- the original implementation -- and
		// after a fix round the artifact named a commit two behind the tree.
		// The words that would have stopped that belong to the reason that
		// applies, so each site that decides "not guaranteed" says why.
		return problem("unavailable_output", path, "required value is not guaranteed on this path: "+unguaranteed)
	}
	if binding.Pointer != nil {
		if p.Profile != CoreProfile {
			return problem("unsupported", path+"/pointer", "projection requires "+CoreProfile)
		}
		if source.Format != "json" || source.SchemaRef == nil || binding.ProjectedSchemaRef == nil {
			return problem("port_type_mismatch", path, "projection requires JSON source and explicit projected schema")
		}
		if _, err := pointerParts(*binding.Pointer); err != nil {
			return problem("invalid_pointer", path+"/pointer", err.Error())
		}
		if _, err := p.schema(*binding.ProjectedSchemaRef); err != nil {
			return problem("invalid_schema_ref", path+"/projected_schema_ref", err.Error())
		}
		if required {
			if p.projectionSources == nil {
				p.projectionSources = make(map[Ref]bool)
			}
			if !p.projectionSources[*source.SchemaRef] {
				if nestedResourceID(p.schemaValues[*source.SchemaRef], true) {
					return problem("unsupported_projection", path+"/pointer", "projection presence proof does not support nested schema resource identities")
				}
				p.projectionSources[*source.SchemaRef] = true
			}
			present, err := projectionGuaranteed(p.schemaValues[*source.SchemaRef], *binding.Pointer)
			if err != nil {
				return problem("unsupported_projection", path+"/pointer", err.Error())
			}
			if !present {
				return problem("unavailable_output", path+"/pointer", "required projection is not guaranteed by the source schema")
			}
		}
		source = Port{Format: "json", SchemaRef: binding.ProjectedSchemaRef}
	}
	if source.Format != target.Format {
		return problem("port_type_mismatch", path, "source and destination formats differ")
	}
	if source.Format == "json" {
		if source.SchemaRef == nil || target.SchemaRef == nil || *source.SchemaRef != *target.SchemaRef {
			return problem("port_type_mismatch", path, "JSON ports require the same exact schema reference")
		}
	} else {
		for _, mediaType := range source.MediaTypes {
			if !slices.Contains(target.MediaTypes, mediaType) {
				return problem("port_type_mismatch", path, "destination does not accept every producer media type")
			}
		}
	}
	return nil
}

// Next chooses a route from an accepted result. It never accepts that result,
// creates a worker, changes a verdict or treats an absent handler as pass.
func (p *Plan) Next(stageID, verdict string) (string, error) {
	stage, exists := p.Workflow.Definition.Stages[stageID]
	if !exists || stage.Kind != "step" {
		return "", problem("invalid_stage", "/definition/stages/"+escapePointer(stageID), "expected a compiled step stage")
	}
	if !slices.Contains(StepVerdicts, verdict) {
		return "", problem("invalid_verdict", "", "not a StepResult verdict")
	}
	next, exists := stage.On[verdict]
	if !exists {
		// Two revisions reach here: a v4 stage whose author asserted this
		// verdict was impossible and was wrong, and an older stage sealed
		// before completeness was required. The accepted result stands either
		// way; only the routing fails.
		return "", problem("unhandled_verdict", "/definition/stages/"+escapePointer(stageID)+"/on", "accepted result has no declared route: "+verdict)
	}
	return next, nil
}

func keys[V any](values map[string]V) []string {
	result := make([]string, 0, len(values))
	for key := range values {
		result = append(result, key)
	}
	slices.Sort(result)
	return result
}
