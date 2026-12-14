package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"sort"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/local"
)

// CapabilityManifest describes implemented contracts, not grants or release
// qualification. A profile's meaning is stable while its supported subset grows.
type CapabilityManifest struct {
	SchemaVersion    string                `json:"schema_version"`
	CoreBuild        string                `json:"core_build"`
	ProtocolVersions []string              `json:"protocol_versions"`
	StorageVersion   int                   `json:"storage_version"`
	EventVersion     int                   `json:"event_version"`
	Profiles         []ProfileCapabilities `json:"profiles"`
	Unsupported      []string              `json:"unsupported"`
}

type ProfileCapabilities struct {
	Profile          string   `json:"semantics_profile"`
	WorkflowVersions []string `json:"workflow_definition_versions"`
	StepVersions     []string `json:"step_definition_versions"`
	StateVersion     string   `json:"state_version"`
	ReadVersion      string   `json:"read_version"`
	Capabilities     []string `json:"capabilities"`
	StateVersions    []string `json:"state_versions,omitempty"`
	ReadVersions     []string `json:"read_versions,omitempty"`
}

func Capabilities() CapabilityManifest {
	base := []string{"artifact_attachments", "step", "finish", "local_process", "state_hook", "event_hook", "telemetry.catalog", "telemetry.records", "telemetry.aggregate", "storage_budget_management", "run_storage_generation", "local_installation_reset"}
	core := append(append([]string{}, base...), "on_error", "json_projection", "input_configuration", "choice", "call", "repeat", "partial", "local_workflow_aliases", "context_resources", "full_context", "source_import", "context_request", "automatic_checks", "assisted_session", "quality_waivers", "parallel", "map", "wait", "schedule", "live_guards", "reported_cost", "artifact_publication", "artifact_publication_checks", "artifact_close", "publication_subscription_once", "publication_subscription_each", "publication_subscription_new_only", "publication_subscription_terminal_failure", "publication_subscription_blob", "action_intent_proposal", "action_admission", "action_grant_admission", "action_delivery_prepared", "run_fork", "workspace_modes", "workspace_tree_artifacts", "decision_catalog")
	manifest := CapabilityManifest{
		SchemaVersion: "capabilities/2", CoreBuild: Version, ProtocolVersions: []string{"1"}, StorageVersion: local.StorageVersion, EventVersion: local.EventVersion,
		Profiles: []ProfileCapabilities{
			{Profile: flow.Profile, WorkflowVersions: []string{"1"}, StepVersions: []string{"1", "2"}, StateVersion: StateVersion, ReadVersion: ReadVersion, Capabilities: base, StateVersions: []string{StateVersion}, ReadVersions: []string{ReadVersion}},
			{Profile: flow.CoreProfile, WorkflowVersions: []string{"1", "2", "3"}, StepVersions: []string{"1", "2", "3", "4", "5"}, StateVersion: CoreDecisionStateVersion, ReadVersion: CoreDecisionReadVersion, Capabilities: core, StateVersions: []string{CoreStateVersion, CoreInvocationStateVersion, CoreRepeatStateVersion, CoreContextStateVersion, CoreSessionStateVersion, CoreWaiverStateVersion, CoreParallelStateVersion, CoreMapStateVersion, CoreWaitStateVersion, CoreGuardStateVersion, CoreReportedCostStateVersion, CoreArtifactPublicationStateVersion, CoreArtifactClosureStateVersion, CorePublicationSubscriptionStateVersion, CorePublicationChecksStateVersion, CorePublicationNewOnlyStateVersion, CorePublicationFailureStateVersion, CoreActionIntentStateVersion, CoreActionAdmissionStateVersion, CoreActionGrantAdmissionStateVersion, CoreActionDeliveryStateVersion, CoreForkStateVersion, CoreWorkspaceStateVersion, CoreWorkspaceTreeStateVersion, CoreDecisionStateVersion}, ReadVersions: []string{CoreReadVersion, CoreInvocationReadVersion, CoreRepeatReadVersion, CoreContextReadVersion, CoreSessionReadVersion, CoreWaiverReadVersion, CoreParallelReadVersion, CoreMapReadVersion, CoreWaitReadVersion, CoreGuardReadVersion, CoreReportedCostReadVersion, CoreArtifactPublicationReadVersion, CoreArtifactClosureReadVersion, CorePublicationSubscriptionReadVersion, CorePublicationChecksReadVersion, CorePublicationNewOnlyReadVersion, CorePublicationFailureReadVersion, CoreActionIntentReadVersion, CoreActionAdmissionReadVersion, CoreActionGrantAdmissionReadVersion, CoreActionDeliveryReadVersion, CoreForkReadVersion, CoreWorkspaceReadVersion, CoreWorkspaceTreeReadVersion, CoreDecisionReadVersion}},
		},
		// live_guards is implemented over the facts a Run already holds. It is
		// no longer unsupported, and saying otherwise while the operator works
		// would be the manifest lying about its own build.
		Unsupported: []string{"artifact_checks", "subscriptions", "unattended", "external_write", "destructive", "managed_isolation", "automatic_retry", "telemetry.compare", "provider_usage", "profiling"},
	}
	profile := &manifest.Profiles[1]
	profile.Capabilities = append(profile.Capabilities, "git_diff_artifacts")
	profile.Capabilities = append(profile.Capabilities, "project_call_extensions", "project_extension_points")
	profile.Capabilities = append(profile.Capabilities, "workflow_composition", "workflow_composition_with_points", "project_compile_parameters", "project_strict_child_outcome_routes")
	profile.StateVersion, profile.ReadVersion = CoreNeutralStateVersion, CoreNeutralReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreNeutralStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreNeutralReadVersion)
	profile.Capabilities = append(profile.Capabilities, "neutral_start", "execution_bindings")
	profile.StateVersion, profile.ReadVersion = CoreTimingStateVersion, CoreTimingReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreTimingStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreTimingReadVersion)
	profile.StepVersions = append(profile.StepVersions, "6")
	profile.Capabilities = append(profile.Capabilities, "assisted_session_timing")
	profile.StateVersion, profile.ReadVersion = CoreRoutedStateVersion, CoreRoutedReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreRoutedStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreRoutedReadVersion)
	profile.WorkflowVersions = append(profile.WorkflowVersions, flow.WorkflowRevisionVerdictVersion)
	// A stage may declare how many more attempts a technical failure may take.
	profile.WorkflowVersions = append(profile.WorkflowVersions, flow.WorkflowRevisionRetryVersion)
	profile.Capabilities = append(profile.Capabilities, "declared_technical_retries")
	profile.Capabilities = append(profile.Capabilities, "routed_session_verdicts", "declared_impossible_verdicts")
	profile.StateVersion, profile.ReadVersion = CoreEffectsStateVersion, CoreEffectsReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreEffectsStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreEffectsReadVersion)
	profile.Capabilities = append(profile.Capabilities, "assisted_effects_enforced")
	// v7 is a step contract, not a state one: it adds only the spelling for an
	// assisted step that declares no work deadline. A build that does not name
	// it here would refuse the definitions it can in fact seal and run.
	profile.StepVersions = append(profile.StepVersions, "7")
	profile.Capabilities = append(profile.Capabilities, "assisted_session_unbounded_work")
	// A read-only step may have a captured tree materialized for it without
	// capturing one back: step contract v8, and state/read 30 for the handoff
	// that records what was placed and the view that names what stopped a Run.
	profile.StateVersion, profile.ReadVersion = CoreMaterializedStateVersion, CoreMaterializedReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreMaterializedStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreMaterializedReadVersion)
	profile.StepVersions = append(profile.StepVersions, "8")
	profile.Capabilities = append(profile.Capabilities, "materialize_only_workspace_tree", "run_failure_named")
	// The next-action answer names the kind of work a ready stage holds, so a
	// host chooses how to call the driver before calling it.
	profile.StateVersion, profile.ReadVersion = CoreStageWorkStateVersion, CoreStageWorkReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreStageWorkStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreStageWorkReadVersion)
	profile.Capabilities = append(profile.Capabilities, "stage_work_named")
	// A sealed executor config may name where a value comes from rather than
	// carry it; only the state and the read that show that config changed.
	profile.StateVersion, profile.ReadVersion = CoreEnvironmentSourceStateVersion, CoreEnvironmentSourceReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreEnvironmentSourceStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreEnvironmentSourceReadVersion)
	profile.Capabilities = append(profile.Capabilities, "execution_environment_source")
	// The next-action answer names what a ready program stage would hand its
	// program. No state or read version is minted for it: nothing new is
	// recorded, and the published capability document caps state_versions at
	// 32 entries, which this build already fills.
	profile.Capabilities = append(profile.Capabilities, "program_environment_named")
	// A step may declare the profile of model it wants and the host reports
	// what it did with that declaration. The report is recorded, so this one
	// mints a state version -- the thirty-third, one past the cap every bundle
	// published before model-profile:34 sets on these lists. The owner
	// withdrew that compatibility on 2026-09-19; the new bundle allows more,
	// the old ones are untouched, and a reader pinned to one of them can no
	// longer validate this document. That is the price, and it is named here
	// rather than discovered.
	profile.StateVersion, profile.ReadVersion = CoreModelProfileStateVersion, CoreModelProfileReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreModelProfileStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreModelProfileReadVersion)
	profile.StepVersions = append(profile.StepVersions, "9")
	profile.Capabilities = append(profile.Capabilities, "model_profile_declared")
	// The project may say what a profile name means for its host, and the Run
	// seals that at its start. The values stay opaque: this build carries them
	// to the host and reads nothing from them.
	profile.StateVersion, profile.ReadVersion = CoreProfileTranslationStateVersion, CoreProfileTranslationReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreProfileTranslationStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreProfileTranslationReadVersion)
	profile.Capabilities = append(profile.Capabilities, "model_profile_translation")
	profile.StateVersion, profile.ReadVersion = CoreProjectTitleStateVersion, CoreProjectTitleReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreProjectTitleStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreProjectTitleReadVersion)
	profile.Capabilities = append(profile.Capabilities, "project_title")
	profile.StateVersion, profile.ReadVersion = CoreRecoveryStateVersion, CoreRecoveryReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreRecoveryStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreRecoveryReadVersion)
	profile.Capabilities = append(profile.Capabilities, "failed_stage_recovery")
	// A terminal Run names the finish stage it stopped at and, where the
	// sealed plan says so without ambiguity, the edge that reached it. No
	// state or read version is minted: nothing new is recorded, and the answer
	// is derived at read time from the activations and the plan the Run
	// already carries. A Run started before this build therefore answers under
	// it too.
	profile.Capabilities = append(profile.Capabilities, "run_finish_named")
	// A step may say it could not judge the work at all, which is not a
	// judgement that the work is bad. Two declarations carry it and a reader
	// needs both: the revision whose graphs may route it, and the result
	// contract a step references to be allowed to return it. The build
	// compiled revision 6 before this line existed and its own document said
	// it could not -- which is the answer a package checks before adopting it.
	profile.WorkflowVersions = append(profile.WorkflowVersions, flow.WorkflowRevisionBlockedVersion)
	// Step contract 10 lets an output be promised for that verdict, so a gate
	// stopped by something it does not judge hands over what it found instead
	// of leaving the reason in the journal.
	profile.StepVersions = append(profile.StepVersions, "10")
	profile.Capabilities = append(profile.Capabilities, "blocked_verdict")
	// An assisted step may declare a bounded change to a system this authority
	// does not observe. The boundary is the author's, carried to the host
	// verbatim; the engine reaches nothing and verifies nothing about the
	// change itself, and says so rather than implying a receipt.
	profile.StateVersion, profile.ReadVersion = CoreExternalWriteStateVersion, CoreExternalWriteReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreExternalWriteStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreExternalWriteReadVersion)
	profile.StepVersions = append(profile.StepVersions, "11")
	profile.Capabilities = append(profile.Capabilities, "declared_external_write", "repository_workspace_read")
	// A workflow says what it keeps and what it continues from: the schema of
	// its checkpoint, the stages reporting it, and where each input of a
	// continuation comes from in the Run it continues. The authority takes
	// exactly that and hands over the finished Run's tree; it names no
	// workflow of its own.
	profile.StateVersion, profile.ReadVersion = CoreContinuationStateVersion, CoreContinuationReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreContinuationStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreContinuationReadVersion)
	profile.WorkflowVersions = append(profile.WorkflowVersions, flow.WorkflowRevisionContinuationVersion)
	profile.Capabilities = append(profile.Capabilities, "workflow_continuation")
	// Step contract 12 lets a program promise an output for blocked, as 10
	// lets an assisted step: the reason it could not judge reaches the stage
	// the author routed blocked to.
	profile.StepVersions = append(profile.StepVersions, "12")
	// Step contract 13 lets an assisted step ask to read the Run's claimed Git
	// tree without any right to change it (repository_workspace_read above).
	profile.StepVersions = append(profile.StepVersions, "13")
	// Next 41 hands a Run to an executor without the history before it: how
	// it got to its action, its checkpoint, the bounded repeats around it and
	// what continues it once it has ended. It is an answer, not a record.
	profile.Capabilities = append(profile.Capabilities, "next_handoff")
	// Revision 8 lets a workflow resume its own stopped Runs from where they
	// stopped: the accepted stages before that point are carried, the rest
	// runs again in the source's tree. The recovery plan does the carrying.
	profile.WorkflowVersions = append(profile.WorkflowVersions, flow.WorkflowRevisionResumeVersion)
	profile.Capabilities = append(profile.Capabilities, "workflow_resume")
	profile.WorkflowVersions = append(profile.WorkflowVersions, flow.WorkflowRevisionDecisionVersion)
	profile.WorkflowVersions = append(profile.WorkflowVersions, flow.WorkflowRevisionOwnerAttemptVersion)
	profile.Capabilities = append(profile.Capabilities, "choice_runtime_decision", "owner_attempt")
	// Step contract 14 lets a program declare a bounded external write, as 11
	// lets an assisted step. Its retry class then decides whether a program
	// that ended without an accepted result runs again unattended: only
	// idempotent does; the others leave the Run uncertain for the owner.
	profile.StepVersions = append(profile.StepVersions, "14")
	profile.Capabilities = append(profile.Capabilities, "program_external_write")
	// Next 42 names a task waiting for its host as awaiting_host with the
	// command that takes it, and names what each step declared it may change.
	profile.Capabilities = append(profile.Capabilities, "next_awaiting_host")
	// State 41: every assisted report in a project Run says which questions
	// its step answered and on what basis, and a runtime decision records when
	// it was requested so the wait for its answer is measured.
	profile.StateVersion, profile.ReadVersion = CoreQuestionStateVersion, CoreQuestionReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreQuestionStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreQuestionReadVersion)
	profile.Capabilities = append(profile.Capabilities, "answered_questions")
	// State 42: a project names exclusive resources and the stages holding
	// them; an attempt is admitted only while each of its resources has room
	// among the attempts of every Run of the authority.
	profile.StateVersion, profile.ReadVersion = CoreResourceStateVersion, CoreResourceReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreResourceStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreResourceReadVersion)
	profile.Capabilities = append(profile.Capabilities, "exclusive_resources")
	// State 43: a program's executor may open its output to a reader of the
	// Run and name its per-stream output limit.
	profile.StateVersion, profile.ReadVersion = CoreLiveOutputStateVersion, CoreLiveOutputReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreLiveOutputStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreLiveOutputReadVersion)
	profile.Capabilities = append(profile.Capabilities, "program_live_output")
	// A program may report its own progress over fd 4. The report is kept
	// beside the Run, never in it, so no state or read version is minted.
	profile.Capabilities = append(profile.Capabilities, "program_progress")
	profile.StateVersion, profile.ReadVersion = CoreQueueStateVersion, CoreQueueReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreQueueStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreQueueReadVersion)
	profile.Capabilities = append(profile.Capabilities, "project_task_queue", "project_worktree_naming", "project_owned_naming_inputs", "light_task_board")

	profile.StateVersion, profile.ReadVersion = CoreSchemaMigrationStateVersion, CoreSchemaMigrationReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreSchemaMigrationStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreSchemaMigrationReadVersion)
	profile.StateVersion, profile.ReadVersion = CoreOwnerStateVersion, CoreOwnerReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreOwnerStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreOwnerReadVersion)
	profile.Capabilities = append(profile.Capabilities, "shared_schema_migration", "project_launch_schema_migration")
	profile.Capabilities = append(profile.Capabilities, "epic_orchestration", "epic_resource_wait", "epic_parallelism_control")
	profile.Capabilities = append(profile.Capabilities, "run_chat_link", "monitor_decision_answer")
	profile.StateVersion, profile.ReadVersion = CoreTestOffloadStateVersion, CoreTestOffloadReadVersion
	profile.StateVersions = append(profile.StateVersions, CoreTestOffloadStateVersion)
	profile.ReadVersions = append(profile.ReadVersions, CoreTestOffloadReadVersion)
	profile.Capabilities = append(profile.Capabilities, "test_offload_admission")
	return manifest
}

func supportedRun(r Run) bool {
	if !testOffloadInvariant(r) {
		return false
	}
	if recoveryInvariant(r) != nil {
		return false
	}
	if !isProjectTitleState(r.SchemaVersion) && r.ProjectTitle != "" {
		return false
	}
	if sessionTimingInvariant(r) != nil {
		return false
	}
	if decisionInvariant(r) != nil {
		return false
	}
	if forkProvenanceInvariant(r) != nil {
		return false
	}
	if actionIntentInvariant(r) != nil {
		return false
	}
	if artifactPublicationInvariant(r) != nil {
		return false
	}
	if artifactClosureInvariant(r) != nil {
		return false
	}
	if publicationSubscriptionInvariant(r) != nil {
		return false
	}
	if r.guardInvariant() != nil {
		return false
	}
	if !isContextState(r.SchemaVersion) && hasContextStateFields(r) {
		return false
	}
	if !isSessionState(r.SchemaVersion) && hasSessionStateFields(r) {
		return false
	}
	if !isReportedCostState(r.SchemaVersion) && hasReportedCostStateFields(r) {
		return false
	}
	if !isWorkspaceState(r.SchemaVersion) && hasWorkspaceStateFields(r) {
		return false
	}
	if (len(r.StageResources) != 0 || len(r.ResourceLimits) != 0) && !isResourceState(r.SchemaVersion) {
		return false
	}
	if requiresLiveOutputState(r.Executors) && !isLiveOutputState(r.SchemaVersion) {
		return false
	}
	for _, record := range r.DecisionLedger {
		if record.Requested != nil && !isQuestionState(r.SchemaVersion) {
			return false
		}
	}
	for _, attempt := range r.Attempts {
		if attempt == nil {
			continue
		}
		if validateReportedCosts(attempt.ReportedCosts) != nil {
			return false
		}
		if (attempt.QuestionReport != nil || attempt.Session != nil && attempt.Session.Taken != nil) && !isQuestionState(r.SchemaVersion) {
			return false
		}
		if attempt.Session != nil {
			want := AssistedSessionVersion
			if isReportedCostState(r.SchemaVersion) {
				want = AssistedSessionCostVersion
			}
			if isDecisionState(r.SchemaVersion) {
				want = AssistedSessionDecisionVersion
			} else if isWorkspaceTreeState(r.SchemaVersion) {
				want = AssistedSessionTreeVersion
			} else if isWorkspaceState(r.SchemaVersion) {
				want = AssistedSessionWorkspaceVersion
			}
			if attempt.Session.Timing != nil {
				if !isTimingState(r.SchemaVersion) {
					return false
				}
				want = AssistedSessionTimingVersion
			}
			// The routed contract is state-wide: every assisted step of such a
			// Run is handed it, with or without a declared allowance.
			if isRoutedState(r.SchemaVersion) {
				want = AssistedSessionRoutedVersion
			}
			if attempt.Session.SchemaVersion != want {
				return false
			}
			if (attempt.Session.SchemaVersion == AssistedSessionWorkspaceVersion || attempt.Session.SchemaVersion == AssistedSessionTreeVersion) && attempt.Session.ClaimID != "" && (attempt.Session.WorkspaceMode != "worktree" && attempt.Session.WorkspaceMode != "checkout") {
				return false
			}
		}
	}
	if !isWaiverState(r.SchemaVersion) && (len(r.Waivers) != 0 || r.WaiverApplied) {
		return false
	}
	if !isRepeatState(r.SchemaVersion) {
		for _, a := range r.Activations {
			if a != nil && a.Repeat != nil {
				return false
			}
		}
		for _, inv := range r.Invocations {
			if inv != nil && inv.Iteration != nil {
				return false
			}
		}
	}
	if !isInvocationState(r.SchemaVersion) {
		for _, stop := range r.Stops {
			if stop.Scope != "" || stop.ScopeID != "" {
				return false
			}
		}
	}
	switch r.Profile {
	case flow.Profile:
		return r.SchemaVersion == StateVersion && r.EffectiveConfiguration == nil && r.Invocations == nil && r.WorkflowConfigurations == nil
	case flow.CoreProfile:
		c := r.EffectiveConfiguration
		if c == nil || c.SchemaVersion != "effective-configuration/1" || c.WorkflowRef != r.WorkflowRef || c.Inputs == nil {
			return false
		}
		if r.SchemaVersion == CoreStateVersion {
			return r.Invocations == nil && r.WorkflowConfigurations == nil
		}
		return isInvocationState(r.SchemaVersion) && r.Invocations != nil && r.Invocations[r.RootInvocationID] != nil && r.WorkflowConfigurations != nil && r.Ready == nil
	default:
		return false
	}
}

// A closure is visited once per exact definition, while execution budgets count
// every call site. Definition reuse must not expand an exponential plan tree.
func workflowPlans(root *flow.Plan) []*flow.Plan {
	result := []*flow.Plan{}
	seen := map[string]bool{}
	var visit func(*flow.Plan)
	visit = func(p *flow.Plan) {
		if seen[p.Digest] {
			return
		}
		seen[p.Digest] = true
		result = append(result, p)
		ids := make([]string, 0, len(p.Calls)+len(p.Repeats)+len(p.Maps))
		for id := range p.Calls {
			ids = append(ids, id)
		}
		for id := range p.Repeats {
			ids = append(ids, id)
		}
		// A map's body is one child definition serving every item. Leaving it
		// out would hide its resources, budgets and required state version.
		for id := range p.Maps {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			if body := p.BodyPlan(id); body != nil {
				visit(body)
			} else {
				visit(p.Maps[id])
			}
		}
		// A branch is an ordinary child definition. Leaving it out of the
		// closure would hide its resources, budgets and required state version.
		stages := make([]string, 0, len(p.Branches))
		for stage := range p.Branches {
			stages = append(stages, stage)
		}
		sort.Strings(stages)
		for _, stage := range stages {
			branches := make([]string, 0, len(p.Branches[stage]))
			for branch := range p.Branches[stage] {
				branches = append(branches, branch)
			}
			sort.Strings(branches)
			for _, branch := range branches {
				visit(p.Branches[stage][branch])
			}
		}
	}
	visit(root)
	return result
}

func planRef(p *flow.Plan) flow.Ref {
	return flow.Ref{ID: p.Workflow.ID, Version: p.Workflow.Version, Digest: p.Digest}
}

func requiresInvocationState(p *flow.Plan) bool {
	// A wait stops its own invocation rather than the Run, so it needs the
	// scoped frontier even when it is the only operator in the workflow. An
	// external write seals the state that records its boundary, which is a
	// scoped one: a flat program Run keyed its executor by the flat key and
	// was then read under the scoped one, and its program never started.
	return requiresContextState(p) || requiresArtifactPublicationState(p) || requiresExternalWriteState(p) || len(p.Calls) != 0 || len(p.Repeats) != 0 || len(p.Branches) != 0 || len(p.Maps) != 0 || requiresWaitState(p) || slices.Contains(p.Workflow.AllowedOutcomes, "partial")
}

// CompileCore is the explicit context/check semantics opt-in. The preceding
// CompileProfile contract always leaves this selected resource map nil.
func requiresContextState(p *flow.Plan) bool { return p.Resources != nil || len(p.Checks) != 0 }

// A parallel stage anywhere in the closure needs the branch fan-out state, not
// only when the root declares it: a branch may itself contain one.
func requiresParallelState(p *flow.Plan) bool {
	for _, child := range workflowPlans(p) {
		if len(child.Branches) != 0 {
			return true
		}
	}
	return false
}

// A wait anywhere in the closure needs the registration state: an early
// callback has to have somewhere durable to land, wherever the wait sits.
func requiresWaitState(p *flow.Plan) bool {
	for _, child := range workflowPlans(p) {
		for _, stage := range child.Workflow.Definition.Stages {
			if stage.Kind == "wait" {
				return true
			}
		}
	}
	return false
}

// A map anywhere in the closure needs the sealed-collection state, for the same
// reason: the body of one may itself contain another.
func requiresMapState(p *flow.Plan) bool {
	for _, child := range workflowPlans(p) {
		if len(child.Maps) != 0 {
			return true
		}
	}
	return false
}

func requiresRepeatState(p *flow.Plan) bool {
	for _, child := range workflowPlans(p) {
		if len(child.Repeats) != 0 {
			return true
		}
	}
	return false
}

func requiresTimingState(p *flow.Plan) bool {
	for _, child := range workflowPlans(p) {
		for _, step := range child.Steps {
			if step.SessionLimits != nil {
				return true
			}
		}
	}
	return false
}

// Artifact hooks live in StepDefinition v3 anywhere in the pinned closure.
// Their publications need the latest scoped state even in a flat workflow.
func requiresArtifactPublicationState(p *flow.Plan) bool {
	for _, child := range workflowPlans(p) {
		for _, step := range child.Steps {
			for _, hook := range step.Hooks {
				if hook.Kind == "artifact" {
					return true
				}
			}
		}
	}
	return false
}

func requiresArtifactClosureState(p *flow.Plan) bool {
	for _, child := range workflowPlans(p) {
		for _, step := range child.Steps {
			for _, hook := range step.Hooks {
				if hook.Kind == "artifact" && hook.Artifact != nil && hook.Artifact.Cardinality == "keyed_many" {
					return true
				}
			}
		}
	}
	return false
}

func requiresPublicationSubscriptionState(p *flow.Plan) bool {
	for _, child := range workflowPlans(p) {
		for _, stage := range child.Workflow.Definition.Stages {
			if source, ok := child.PublicationSource(stage.SourceRef); ok && source.Mode == "each_publication" {
				return true
			}
		}
	}
	return false
}

func requiresPublicationChecksState(p *flow.Plan) bool {
	for _, child := range workflowPlans(p) {
		for _, step := range child.Steps {
			for _, hook := range step.Hooks {
				if hook.Kind == "artifact" && hook.Artifact != nil && len(hook.Artifact.ContentCheckRefs) != 0 {
					return true
				}
			}
		}
	}
	return false
}

func requiresPublicationNewOnlyState(p *flow.Plan) bool {
	for _, child := range workflowPlans(p) {
		for _, stage := range child.Workflow.Definition.Stages {
			if source, ok := child.PublicationSource(stage.SourceRef); ok && source.Initial == "new_only" {
				return true
			}
		}
	}
	return false
}

func requiresPublicationFailureState(p *flow.Plan) bool {
	for _, child := range workflowPlans(p) {
		for _, stage := range child.Workflow.Definition.Stages {
			if source, ok := child.PublicationSource(stage.SourceRef); ok && source.ProducerFailure == "interrupt_on_terminal_failure" {
				return true
			}
		}
	}
	return false
}

func (e *Engine) workflowConfigurations(p *flow.Plan, root *EffectiveConfiguration) (map[string]*EffectiveConfiguration, error) {
	if !requiresInvocationState(p) {
		return nil, nil
	}
	values := map[string]*EffectiveConfiguration{p.Digest: root}
	for _, child := range workflowPlans(p)[1:] {
		c, err := e.effectiveConfiguration(child, nil, nil, false)
		if err != nil {
			return nil, err
		}
		values[child.Digest] = c
	}
	for _, parent := range workflowPlans(p) {
		configuration := values[parent.Digest]
		for _, id := range parent.Sequence {
			if stage := parent.Workflow.Definition.Stages[id]; stage.Kind == "repeat" {
				if _, err := repeatLimit(parent, configuration, id); err != nil {
					return nil, err
				}
			}
			child := parent.BodyPlan(id)
			if child == nil {
				continue
			}
			stage := parent.Workflow.Definition.Stages[id]
			bindings := []map[string]flow.Binding{stage.InputBindings}
			if stage.Kind == "repeat" {
				bindings[0] = stage.InitialBindings
				if stage.MaxIterations > 1 {
					bindings = append(bindings, stage.NextBindings)
				}
			}
			for _, inputs := range bindings {
				for name, port := range child.Workflow.Inputs {
					_, bound := inputs[name]
					if port.Required && port.Configuration != nil && !bound && len(values[child.Digest].Inputs[name].Value) == 0 {
						return nil, faultf("missing_required_configuration", "%s %s %s input %s", parent.Workflow.ID, stage.Kind, id, name)
					}
				}
			}
		}
	}
	return values, nil
}

// repeatLimit reads only a value already pinned with the WorkflowRevision's
// configuration. It deliberately accepts no run override: that would make a
// reviewed project limit change at dispatch time instead of at Start.
func repeatLimit(p *flow.Plan, configuration *EffectiveConfiguration, stageID string) (int64, error) {
	stage, exists := p.Workflow.Definition.Stages[stageID]
	if !exists || stage.Kind != "repeat" || configuration == nil || configuration.WorkflowRef != planRef(p) {
		return 0, local.ErrIntegrity
	}
	if stage.LimitConfiguration == "" {
		return stage.MaxIterations, nil
	}
	value, exists := configuration.Inputs[stage.LimitConfiguration]
	if !exists || len(value.Value) == 0 {
		return 0, faultf("missing_repeat_limit_configuration", "%s", stage.LimitConfiguration)
	}
	decoder := json.NewDecoder(bytes.NewReader(value.Value))
	decoder.UseNumber()
	var number json.Number
	if err := decoder.Decode(&number); err != nil || decoder.More() {
		return 0, faultf("invalid_repeat_limit_configuration", "%s must be an integer", stage.LimitConfiguration)
	}
	limit, err := number.Int64()
	if err != nil || limit < 1 || limit > stage.MaxIterations {
		return 0, faultf("invalid_repeat_limit_configuration", "%s must be between 1 and %d", stage.LimitConfiguration, stage.MaxIterations)
	}
	return limit, nil
}

func executorKey(r Run, ref flow.Ref, definitionID string) string {
	if isInvocationState(r.SchemaVersion) {
		return ref.String()
	}
	return definitionID
}

type ConfigurationValue struct {
	Source string          `json:"source"`
	Value  json.RawMessage `json:"value,omitempty"`
}

// EffectiveConfiguration is pinned with the Run's lock. Values are ordinary
// declared JSON inputs, never executor arguments, credentials or permissions.
type EffectiveConfiguration struct {
	SchemaVersion string                        `json:"schema_version"`
	WorkflowRef   flow.Ref                      `json:"workflow_ref"`
	Inputs        map[string]ConfigurationValue `json:"inputs"`
}

// ProjectionManifest records the exact transformation beside the source bytes.
// It is an ordinary immutable JSON artifact, not executable converter code.
type ProjectionManifest struct {
	SchemaVersion      string      `json:"schema_version"`
	Source             ArtifactRef `json:"source_ref"`
	Pointer            string      `json:"pointer"`
	ProjectedSchemaRef flow.Ref    `json:"projected_schema_ref"`
	WorkflowRef        flow.Ref    `json:"workflow_ref"`
}

func (e *Engine) effectiveConfiguration(p *flow.Plan, files map[string]string, refs map[string]ArtifactRef, requireInputs bool) (*EffectiveConfiguration, error) {
	return e.effectiveConfigurationWithValues(p, files, refs, nil, requireInputs)
}

func (e *Engine) effectiveConfigurationWithValues(p *flow.Plan, files map[string]string, refs map[string]ArtifactRef, values map[string]json.RawMessage, requireInputs bool) (*EffectiveConfiguration, error) {
	if p.Profile == flow.Profile {
		if len(e.Config.Configuration.InputValues) != 0 {
			return nil, fault("unsupported_configuration", "input values require core-workflow/1")
		}
		return nil, nil
	}
	c := &EffectiveConfiguration{SchemaVersion: "effective-configuration/1", WorkflowRef: flow.Ref{ID: p.Workflow.ID, Version: p.Workflow.Version, Digest: p.Digest}, Inputs: map[string]ConfigurationValue{}}
	project := e.Config.Configuration.InputValues[p.Workflow.ID]
	for name := range project {
		port, ok := p.Workflow.Inputs[name]
		if !ok || port.Configuration == nil {
			return nil, faultf("unknown_configuration_input", "%s", name)
		}
	}
	for name, port := range p.Workflow.Inputs {
		declaration := port.Configuration
		if declaration == nil {
			continue
		}
		value := ConfigurationValue{Source: "absent"}
		if len(declaration.Default) != 0 {
			value = ConfigurationValue{Source: "package_default", Value: declaration.Default}
		}
		if configured, ok := project[name]; ok {
			value = ConfigurationValue{Source: "project", Value: configured}
		}
		file, hasFile := files[name]
		ref, hasRef := refs[name]
		inline, hasValue := values[name]
		if hasFile || hasRef || hasValue {
			if declaration.Scope != "run" {
				return nil, faultf("configuration_scope", "run override is forbidden for %s", name)
			}
			if hasFile && hasRef {
				return nil, errors.New("input file and reference cannot both bind the same port")
			}
			if hasValue && (hasFile || hasRef) {
				return nil, errors.New("input value, file and reference cannot bind the same port")
			}
			var err error
			value.Source = "run"
			if hasValue {
				value.Value = inline
				if len(inline) == 0 {
					return nil, fault("invalid_json", "configuration input requires a JSON value")
				}
			} else if hasFile {
				value.Value, err = e.inputBytes(file)
			} else {
				var artifact Artifact
				artifact, value.Value, err = e.Artifact(ref)
				if err == nil {
					err = e.validatePortArtifact(p, port.Port, artifact, value.Value)
				}
			}
			if err != nil {
				return nil, err
			}
		}
		if len(value.Value) == 0 {
			if requireInputs && port.Required {
				return nil, faultf("missing_required_configuration", "%s", name)
			}
		} else {
			if port.Format != "json" || port.SchemaRef == nil {
				return nil, errors.New("configuration requires an explicitly typed JSON input")
			}
			if port.SchemaRef.ID == sourceSnapshotSchemaID && !hasRef {
				return nil, local.Reject("source_snapshot_invalid", "source configuration requires an acquired snapshot reference, not a literal or file descriptor")
			}
			if err := p.ValidateJSON(*port.SchemaRef, value.Value); err != nil {
				return nil, err
			}
			data, err := flow.Canonical(value.Value)
			if err != nil {
				return nil, err
			}
			value.Value = data
		}
		c.Inputs[name] = value
	}
	return c, nil
}
