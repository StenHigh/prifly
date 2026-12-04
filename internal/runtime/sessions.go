package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/local"
	"github.com/stenhigh/prifly/internal/purity"
)

// An assisted host is a session that already exists: this authority does not
// start it, cannot signal it and holds no pipe to it. So the handoff is a
// recorded fact rather than a process. The host proves which work it holds by
// returning the exact attempt identity and envelope digest it was handed, and
// it acts as the authenticated session principal, never as a token bearer.
const (
	AssistedSessionVersion          = "assisted-session/1"
	AssistedSessionCostVersion      = "assisted-session/2"
	AssistedSessionWorkspaceVersion = "assisted-session/3"
	AssistedSessionTreeVersion      = "assisted-session/4"
	AssistedSessionDecisionVersion  = "assisted-session/5"
	AssistedSessionTimingVersion    = "assisted-session/6"
	AssistedSessionRoutedVersion    = "assisted-session/7"
	// There is no assisted-session/8. A declaration sealed in the plan needs no
	// edition of its own, and the one minted for the model profile was named by
	// four published bundles as the version a task carries -- which no task
	// ever did. The bundle that adds a field is what describes it; the edition
	// a task carries is the one its handoff was written under.
	ReportedCostVersion = "reported-cost/1"
	MaxReportedCosts    = 8

	SessionAwaiting         = "awaiting_host"
	SessionReported         = "reported"
	SessionDisconnected     = "disconnected"
	SessionWaitingAdmission = "waiting_admission"
)

// ReportedCost is the exact non-negative decimal amount one source claimed for
// this Attempt. Pri-Fly preserves separate sources and never derives this value
// from usage, reconciles reports or converts their currencies.
type ReportedCost struct {
	SchemaVersion string `json:"schema_version"`
	Source        string `json:"source"`
	Amount        string `json:"amount"`
	Currency      string `json:"currency"`
}

var (
	reportedCostAmount   = regexp.MustCompile(`^(?:0|[1-9][0-9]{0,29})(?:\.[0-9]{1,18})?$`)
	reportedCostCurrency = regexp.MustCompile(`^[A-Z]{3}$`)
	reportedCostSource   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._:/-]{0,127}$`)
)

func validateReportedCosts(costs []ReportedCost) error {
	if len(costs) > MaxReportedCosts {
		return fmt.Errorf("a submission carries at most %d named cost reports", MaxReportedCosts)
	}
	seen := map[string]bool{}
	for _, cost := range costs {
		if cost.SchemaVersion != ReportedCostVersion || !reportedCostSource.MatchString(cost.Source) {
			return errors.New("each reported cost names its schema version and source")
		}
		if !reportedCostAmount.MatchString(cost.Amount) || !reportedCostCurrency.MatchString(cost.Currency) {
			return errors.New("each reported cost carries an exact non-negative decimal amount and uppercase three-letter currency")
		}
		key := cost.Source + "\x00" + cost.Currency
		if seen[key] {
			return errors.New("one source reports at most one amount per currency for an attempt")
		}
		seen[key] = true
	}
	return nil
}

func hasReportedCostStateFields(r Run) bool {
	for _, attempt := range r.Attempts {
		if attempt != nil && (len(attempt.ReportedCosts) != 0 || attempt.Session != nil && (attempt.Session.SchemaVersion == AssistedSessionCostVersion || attempt.Session.SchemaVersion == AssistedSessionWorkspaceVersion || attempt.Session.SchemaVersion == AssistedSessionTreeVersion || attempt.Session.SchemaVersion == AssistedSessionDecisionVersion || attempt.Session.SchemaVersion == AssistedSessionTimingVersion || attempt.Session.SchemaVersion == AssistedSessionRoutedVersion)) {
			return true
		}
	}
	return false
}

func isReportedCostState(version string) bool { return atLeast(version, CoreReportedCostStateVersion) }

// SessionHandoff is what the Run knows about work given to a host. Absence of a
// report is never success: it becomes a disconnected fact that recovery reads.
type SessionHandoff struct {
	SchemaVersion   string                 `json:"schema_version"`
	PrincipalID     string                 `json:"principal_id"`
	SkillRefs       []flow.Ref             `json:"skill_refs"`
	ClaimID         string                 `json:"claim_id,omitempty"`
	ClaimGeneration int64                  `json:"claim_generation,omitempty"`
	WorkspaceMode   string                 `json:"workspace_mode,omitempty"`
	WorkspaceTrees  []WorkspaceTreeHandoff `json:"workspace_trees,omitempty"`
	// WorkspaceMarks records, by claim id, how each workspace the Run holds
	// stood when this step was handed over -- only for a step permitted no
	// workspace effect. A report that leaves one changed is refused; until this
	// the boundary named in permitted_effects held by the executor's discipline
	// alone, and a dependent session paid for theirs with a reverted patch and
	// an extra test run.
	WorkspaceMarks map[string]string `json:"workspace_marks,omitempty"`
	// WorkspaceStatus is the porcelain listing behind each mark, kept so a
	// refusal can name the paths that moved rather than only that some did.
	WorkspaceStatus    map[string]string          `json:"workspace_status,omitempty"`
	DecisionContext    map[string]json.RawMessage `json:"decision_context,omitempty"`
	DeliveryGeneration int64                      `json:"delivery_generation,omitempty"`
	Timing             *SessionTiming             `json:"timing,omitempty"`
	HostState          string                     `json:"host_state"`
	// DeadlineTrust names the clock the deadline is enforced on. The local
	// profile reports an unqualified wall clock; nothing here upgrades it.
	DeadlineTrust string       `json:"deadline_trust"`
	Handed        Observation  `json:"handed"`
	Reported      *Observation `json:"reported,omitempty"`
	// Taken is when the host said it took this task (session take), kept once:
	// a redelivery after an answer does not move it. Reading a task writes
	// nothing, so without it the wait for a host is inside the host's time.
	Taken *Observation `json:"taken,omitempty"`
}

func hasSessionStateFields(r Run) bool {
	for _, a := range r.Attempts {
		if a != nil && a.Session != nil {
			return true
		}
	}
	return false
}

func hasWorkspaceStateFields(r Run) bool {
	for _, attempt := range r.Attempts {
		if attempt != nil && attempt.Session != nil && (attempt.Session.SchemaVersion == AssistedSessionWorkspaceVersion || attempt.Session.SchemaVersion == AssistedSessionTreeVersion || attempt.Session.WorkspaceMode != "") {
			return true
		}
	}
	return false
}

// assistedAdapter is the only adapter this core executes without starting a
// process. It is selected by the StepDefinition, never by configuration, so no
// pinned configuration contract changes to admit it.
func assistedAdapter(definitions []PinnedDefinition) flow.Ref {
	return builtinRef(definitions, "core:adapter/assisted-session")
}

// isSessionWorkspaceEdition reports the assisted session contracts that carry
// the workspace fields. The list was spelled out at two call sites and drifted
// apart once already.
func isSessionWorkspaceEdition(version string) bool {
	switch version {
	case AssistedSessionWorkspaceVersion, AssistedSessionTreeVersion, AssistedSessionDecisionVersion, AssistedSessionTimingVersion, AssistedSessionRoutedVersion:
		return true
	}
	return false
}

func isAssistedExecutor(definitions []PinnedDefinition, executor flow.Executor) bool {
	return executor.AdapterRef == assistedAdapter(definitions) && executor.Operation == "session"
}

// requiresSessionState reports whether any admitted step of this plan is
// executed by a host session rather than by a process this authority starts.
func requiresSessionState(definitions []PinnedDefinition, p *flow.Plan) bool {
	for ref, executor := range executorDefinitions(p) {
		_ = ref
		if isAssistedExecutor(definitions, executor) {
			return true
		}
	}
	return false
}

// requiresExternalWriteState reports whether any step of this closure declares
// a bounded external write. The boundary is recorded on the handoff, so it is a
// fact of the Run and not only of the plan.
func requiresExternalWriteState(p *flow.Plan) bool {
	for _, workflow := range workflowPlans(p) {
		for _, step := range workflow.Steps {
			if step.ExternalWrite != nil && step.Effects.Class == "external_write" {
				return true
			}
		}
	}
	return false
}

// requiresModelProfileState reports whether any step of this closure declares
// a model profile. The declaration itself records nothing, but a step that
// carries one is a step whose attempt can carry the host's report about it,
// and that is a fact of the Run.
func requiresModelProfileState(p *flow.Plan) bool {
	for _, workflow := range workflowPlans(p) {
		for _, step := range workflow.Steps {
			if step.ModelProfile != nil {
				return true
			}
		}
	}
	return false
}

// Legacy definitions retain their original absolute deadline. New definitions
// pin the separate active and human-wait allowances in SessionLimits.
const assistedAttemptTimeoutMS = 60 * 60 * 1000

// validateAssistedStep keeps the assisted surface narrow: the host may change
// files in its claimed worktree and nothing else, and its skill bytes must be
// pinned context, not text the step invents at run time.
func validateAssistedStep(plan *flow.Plan, step flow.StepDefinition) error {
	if !requiresContextState(plan) {
		return fault("unsupported_executor", "an assisted session step requires the full context contract")
	}
	// A step that only produces a proposal has no business holding write
	// permission on a shared worktree: two such steps would be kept apart by
	// convention alone. Both declarations are admitted, and the declaration is
	// what decides whether a worktree is claimed at all.
	if step.Effects.Class != "workspace_write" && step.Effects.Class != "none" && step.Effects.Class != "external_write" {
		return fault("unsupported_effect", "an assisted session step declares none, workspace_write or external_write; this profile does not qualify destructive")
	}
	if len(step.RequiredCapabilities) > 0 {
		return fault("unsupported_capability", "the assisted contract supplies no extra capabilities")
	}
	if step.InstructionsRef == nil && len(step.ContextRefs) == 0 {
		return fault("unsupported_context", "an assisted session step names the pinned skill it hands over")
	}
	for _, output := range step.Outputs {
		if output.Format == "blob" && len(output.MediaTypes) > 1 {
			return fault("unsupported_output_media", "a fixed output slot requires one declared media type")
		}
	}
	return nil
}

// assistedSkillRefs is the exact pinned context the host is handed, in a stable
// order. Instructions come first because they are the skill itself.
func assistedSkillRefs(step flow.StepDefinition) []flow.Ref {
	refs := []flow.Ref{}
	if step.InstructionsRef != nil {
		refs = append(refs, *step.InstructionsRef)
	}
	refs = append(refs, step.ContextRefs...)
	return refs
}

// skillFileName names a pinned context file after its reference, so a host
// reads which entry it holds instead of inferring it from the listing order.
func skillFileName(ref flow.Ref) string {
	name := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.' {
			return r
		}
		return '-'
	}, ref.ID+"@"+ref.Version)
	return strings.Trim(name, "-")
}

// materializeSkills writes the pinned skill bytes into the attempt workspace.
// The host reads files; it never reaches into authority storage. A reference
// the Run did not pin is a preparation failure, not a silent omission.
func (e *Engine) materializeSkills(r Run, workspace string, refs []flow.Ref) ([]LocalPort, error) {
	ports := []LocalPort{}
	if len(refs) == 0 {
		return ports, nil
	}
	if err := os.MkdirAll(filepath.Join(workspace, "context", "skills"), 0700); err != nil {
		return nil, err
	}
	for _, ref := range refs {
		var pinned *PinnedResource
		for j := range r.ContextResources {
			if r.ContextResources[j].Ref == ref {
				pinned = &r.ContextResources[j]
				break
			}
		}
		if pinned == nil {
			return nil, faultf("missing_context", "%s is not pinned by this run", ref.ID)
		}
		if rawDigest(pinned.Bytes) != ref.Digest {
			return nil, local.ErrIntegrity
		}
		// The file is named after the reference it holds. Numbered files made
		// the mapping to skill_refs a matter of order, which is not a contract:
		// a host could only tell a skill from its bridge by reading both.
		path := "context/skills/" + skillFileName(ref)
		if err := writeExclusive(filepath.Join(workspace, filepath.FromSlash(path)), pinned.Bytes); err != nil {
			if errors.Is(err, os.ErrExist) {
				return nil, local.ErrIntegrity
			}
			return nil, err
		}
		ports = append(ports, LocalPort{Ref: ArtifactRef{}, Path: path})
	}
	return ports, nil
}

// assistedReportAdmissible answers a different question from remainingBudget.
// remainingBudget grants execution time and therefore refuses an unqualified
// clock; an assisted host's work is not bounded by this authority at all, and
// its report always arrives from another process, so no monotonic domain is
// ever shared. What the deadline governs here is only whether a report is still
// admitted, decided on recorded UTC.
//
// The bound is therefore exactly as good as the local wall clock, whose trust
// level is recorded in the handoff. A clock change moves it. This is a stated
// limitation of assisted execution, not a qualified guarantee.
func assistedReportAdmissible(admitted, deadline, now Observation) error {
	start, startErr := time.Parse(time.RFC3339Nano, admitted.UTC)
	due, dueErr := time.Parse(time.RFC3339Nano, deadline.UTC)
	current, nowErr := time.Parse(time.RFC3339Nano, now.UTC)
	if startErr != nil || dueErr != nil || nowErr != nil {
		return local.ErrIntegrity
	}
	if current.Before(start) {
		return local.Reject("deadline_clock_unqualified", "the local clock moved behind the handoff; this report cannot be placed in time")
	}
	if !current.Before(due) {
		return local.Reject("attempt_deadline_expired", "the handoff deadline passed before this report")
	}
	return nil
}

// SessionTask is what a host is handed. It carries the exact pinned skill
// references and digests, the sealed context manifest, the claim it may change
// files in, its deadline and the result contract. It carries no credentials and
// no authority handle: the host cannot write state through it.
type SessionTask struct {
	SchemaVersion       string                     `json:"schema_version"`
	RunID               string                     `json:"run_id"`
	AttemptID           string                     `json:"attempt_id"`
	StepInstanceID      string                     `json:"step_instance_id"`
	EnvelopeDigest      string                     `json:"envelope_digest"`
	RunVersion          int64                      `json:"run_version,omitempty"`
	PrincipalID         string                     `json:"principal_id"`
	SkillRefs           []flow.Ref                 `json:"skill_refs"`
	Context             ContextManifest            `json:"context"`
	Workspace           string                     `json:"workspace"`
	ClaimID             string                     `json:"claim_id,omitempty"`
	ClaimGeneration     int64                      `json:"claim_generation,omitempty"`
	ClaimPath           string                     `json:"claim_path,omitempty"`
	WorkspaceMode       string                     `json:"workspace_mode,omitempty"`
	RepositoryWorkspace string                     `json:"repository_workspace,omitempty"`
	WorkspaceTrees      []WorkspaceTreeHandoff     `json:"workspace_trees,omitempty"`
	DecisionSheet       *DecisionSheet             `json:"decision_sheet,omitempty"`
	DecisionContext     map[string]json.RawMessage `json:"decision_context,omitempty"`
	DecisionBridge      bool                       `json:"decision_bridge,omitempty"`
	Delivery            *SessionDelivery           `json:"delivery,omitempty"`
	ResultSchemaRef     flow.Ref                   `json:"result_schema_ref"`
	// RoutedVerdicts names the StepResult verdicts this node declares a route
	// for. A verdict outside it is a legal StepResult that the graph cannot
	// receive: the report is accepted and the invocation then fails routing,
	// which is how a pilot lost six accepted steps to a truthful answer. The
	// node owns only its own set; the targets of its routes stay unpublished.
	RoutedVerdicts []string `json:"routed_verdicts,omitempty"`
	// ModelProfile is what the step's author asked of the model that executes
	// it, projected from the sealed plan rather than stored a second time.
	// This authority cannot select a model: an assisted session exists before
	// the Run and it holds no channel to it. So the declaration travels here
	// and the report says what the host did with it; absent means the step
	// asked nothing, never that the host may decide silently.
	ModelProfile *flow.ModelProfile `json:"model_profile,omitempty"`
	// ModelProfileTranslation is what the project said that profile name means
	// for this host, sealed when the Run started. Absent means nobody has said
	// yet -- which is not a refusal: the host answers honestly with what it
	// has. This authority reads no meaning from the values.
	ModelProfileTranslation *ModelProfileTranslation `json:"model_profile_translation,omitempty"`
	// Deadline is the deadline actually in force, whether the step declared it
	// or inherited the default. Absent means no deadline exists, never an
	// empty string that reads as false and present at the same time.
	Deadline         string   `json:"deadline,omitempty"`
	PermittedEffects []string `json:"permitted_effects"`
	// ExternalWrite is the boundary the step declared for the one effect this
	// authority cannot observe. Operations name the changes permitted; reading
	// the same system is not a change, needs no permission from here, and its
	// absence from the list forbids nothing. Absent unless the step declares
	// effects.class external_write.
	ExternalWrite *flow.ExternalWriteBoundary `json:"external_write,omitempty"`
	// QuestionReport is "required" when this attempt's report must list the
	// questions the step answered (answered_questions). Absent in a Run sealed
	// before reports carried them.
	QuestionReport string `json:"question_report,omitempty"`
	// TakeCommand is the command that records the host taking this task, until
	// it has; absent before 41 and once taken.
	TakeCommand string `json:"take_command,omitempty"`
}

// SessionTaskFile is the handoff itself, written into the attempt workspace
// beside context.json. Neither the manifest nor the envelope could carry it:
// their version strings are embedded in every generation of the Run read
// contracts, those are frozen, and a live Run must stay readable by them. A
// sibling document moves no contract and reaches the same reader, who holds the
// workspace by construction. Until this existed the operator copied the answer
// of `session task` into a file by hand and handed the path over separately; a
// forgotten copy left the host with no envelope digest, no attempt identity and
// no decision context.
const SessionTaskFile = "task.json"

// SessionSubmission is the host's terminal report. It names the attempt and the
// envelope digest it was handed, so a report about other work is refused rather
// than accepted under the wrong identity.
type SessionSubmission struct {
	SchemaVersion   string                  `json:"schema_version"`
	RunID           string                  `json:"run_id"`
	AttemptID       string                  `json:"attempt_id"`
	EnvelopeDigest  string                  `json:"envelope_digest"`
	Result          json.RawMessage         `json:"result"`
	ReportedCosts   []ReportedCost          `json:"reported_costs,omitempty"`
	WorkspaceTrees  []WorkspaceTreeLocation `json:"workspace_trees,omitempty"`
	DecisionRequest *DecisionRequest        `json:"decision_request,omitempty"`
	// ModelProfile is what the host did with a profile its step declared.
	// Required exactly when the step declared one: the engine cannot check
	// that the answer is true, only that the host gave one, and silence is
	// not an answer.
	ModelProfile *ModelProfileStatement `json:"model_profile,omitempty"`
	// AnsweredQuestions lists the questions the step met during this attempt
	// and how each was answered. Required when the task says question_report
	// is required; an empty list says there were none, and absent says
	// nothing, so absent is refused there.
	AnsweredQuestions *[]AnsweredQuestion `json:"answered_questions,omitempty"`
}

// ModelProfileStatement is the host speaking about itself. Outcome is one of
// ModelProfileOutcomes; `named` belongs to `honoured` and `reason` to the two
// that are not.
type ModelProfileStatement struct {
	Outcome string `json:"outcome"`
	Named   string `json:"named,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// checkModelProfileStatement holds the report to the one thing that is
// checkable here: that a step which asked got an answer, in a shape a reader
// can act on. Whether the answer is true is beyond this authority, which holds
// no channel to a session that existed before the Run -- so nothing below
// tries to establish it, and no message calls it confirmed.
func checkModelProfileStatement(declared *flow.ModelProfile, statement *ModelProfileStatement) error {
	if declared == nil {
		if statement != nil {
			return &flow.Problem{Code: "model_profile_not_declared", Path: "/model_profile", Message: "this step declares no model profile, so there is nothing for a report to answer"}
		}
		return nil
	}
	if statement == nil {
		return &flow.Problem{Code: "model_profile_unanswered", Path: "/model_profile", Message: "this step declares the model profile " + declared.Requested + "; a report says what the host did with it -- honoured and which model, unavailable because the platform does not let it choose, or declined and why"}
	}
	if !slices.Contains(ModelProfileOutcomes, statement.Outcome) {
		return &flow.Problem{Code: "model_profile_outcome_invalid", Path: "/model_profile/outcome", Message: "a model profile is answered with one of " + strings.Join(ModelProfileOutcomes, ", ")}
	}
	if statement.Outcome == "honoured" {
		if statement.Named == "" {
			return &flow.Problem{Code: "model_profile_model_unnamed", Path: "/model_profile/named", Message: "honouring a profile names the model that was used; the name is the host's own statement and is recorded as such"}
		}
		if statement.Reason != "" {
			return &flow.Problem{Code: "model_profile_reason_unexpected", Path: "/model_profile/reason", Message: "a reason explains not honouring the profile; honouring it needs no excuse"}
		}
		return nil
	}
	if statement.Named != "" {
		return &flow.Problem{Code: "model_profile_model_unexpected", Path: "/model_profile/named", Message: "a host that did not honour the profile has no model to name under it"}
	}
	if statement.Reason == "" {
		return &flow.Problem{Code: "model_profile_reason_missing", Path: "/model_profile/reason", Message: "not honouring a declared profile is answered with why; \"no\" alone leaves the step's author nothing to act on"}
	}
	return nil
}

// SubmissionTemplate is the shape of a report, carrying everything the
// authority already knows and nothing it does not. A host had to assemble five
// fields around a nested result of ten from prose, and a whole class of its
// refusals was about that form rather than about the work.
//
// The identities are filled because a report that names them differently is
// refused, not corrected. The declared output slots are filled because their
// artifact identity is the admitted slot's and may not be invented. What is
// left blank is exactly what only the host can answer: the verdict, the summary
// and the digest of each artifact it produced.
func (t SessionTask) SubmissionTemplate() (SessionSubmission, error) {
	result := Result{
		SchemaVersion: "1", RunID: t.RunID, StepInstanceID: t.StepInstanceID, AttemptID: t.AttemptID,
		EnvelopeDigest: t.EnvelopeDigest, Outputs: map[string]ArtifactRef{},
		EvidenceRefs: []any{}, EffectReceiptRefs: []any{},
	}
	for port, slot := range t.Context.Outputs {
		// A port the engine captures from the workspace is not a blank to fill:
		// declaring it earns workspace_tree_output_host_supplied. The guide
		// beside this document says where its result is produced instead.
		if slices.ContainsFunc(t.WorkspaceTrees, func(tree WorkspaceTreeHandoff) bool { return tree.OutputPort == port }) {
			continue
		}
		result.Outputs[port] = ArtifactRef{ArtifactID: slot.ArtifactID, Revision: slot.Revision}
	}
	body, err := canonical(result)
	if err != nil {
		return SessionSubmission{}, err
	}
	submission := SessionSubmission{SchemaVersion: t.SchemaVersion, RunID: t.RunID, AttemptID: t.AttemptID, EnvelopeDigest: t.EnvelopeDigest, Result: body}
	// A step that declared a profile will have its report refused without an
	// answer about it, so a template that leaves the field out hands the host
	// a document that cannot be submitted. The first host to meet this learned
	// the shape from two refusals instead -- which is what the template exists
	// to prevent. The outcome is left blank because only the host knows it;
	// everything around it is the shape.
	if t.ModelProfile != nil {
		submission.ModelProfile = &ModelProfileStatement{}
	}
	return submission, nil
}

// routedVerdicts is the node's own declared set, read in the fixed StepResult
// order rather than map order so the same node hands over the same list twice.
// It answers only "what may this step return here": the stages those verdicts
// lead to are the graph's business and stay out of the handoff.
func routedVerdicts(p *flow.Plan, stageID string) []string {
	stage := p.Workflow.Definition.Stages[stageID]
	verdicts := []string{}
	// The legal set, not a copy of it written out here: a third spelling of
	// these four meant a verdict added to the contract was routed by the graph
	// and never named to the host that had to return it.
	for _, verdict := range flow.StepVerdicts {
		if _, routed := stage.On[verdict]; routed {
			verdicts = append(verdicts, verdict)
		}
	}
	return verdicts
}

// SessionTask returns one outstanding handoff for a Run, or a not-found error
// when no attempt is awaiting a host. A Run may hold several at once, so a host
// names the attempt it came for; without a name the first in identity order is
// returned, which is the whole set only when there is one.
func (e *Engine) SessionTask(ctx context.Context, runID, attemptID string) (SessionTask, error) {
	r, view, err := e.load(ctx, runID)
	if err != nil {
		return SessionTask{}, err
	}
	return e.sessionTaskFrom(ctx, r, view, attemptID)
}

// sessionTaskFrom projects one handoff from a Run that has already been read.
// Listing the handoffs called SessionTask once per awaiting attempt, and each
// of those read and decoded the whole Run again: answering one question about a
// Run holding n handoffs cost n+1 reads of it, and the answers could disagree
// with each other because each read took its own cut.
func (e *Engine) sessionTaskFrom(ctx context.Context, r Run, view local.ReadView, attemptID string) (SessionTask, error) {
	for _, id := range r.Active {
		a := r.Attempts[id]
		if a == nil || a.Session == nil || a.Session.HostState != SessionAwaiting {
			continue
		}
		if attemptID != "" && id != attemptID {
			continue
		}
		if timedSession(a) {
			if err := sessionReportAdmissible(r, a, e.clock.now()); err != nil {
				return SessionTask{}, err
			}
			if r.terminal() || r.HasUnresolvedEffects || r.cancelRequestedFor(r.Activations[a.ActivationID].InvocationID) {
				return SessionTask{}, local.Reject("dispatch_blocked", "this delivery was cancelled; drive the Run to close it")
			}
		}
		activation := r.Activations[a.ActivationID]
		if activation == nil {
			return SessionTask{}, local.ErrIntegrity
		}
		p, err := r.planFor(activation.InvocationID)
		if err != nil {
			return SessionTask{}, err
		}
		step := p.Steps[activation.StageID]
		task := SessionTask{
			SchemaVersion: a.Session.SchemaVersion, RunID: r.ID, AttemptID: a.ID, StepInstanceID: a.StepID,
			EnvelopeDigest: a.EnvelopeDigest, PrincipalID: a.Session.PrincipalID, SkillRefs: a.Session.SkillRefs,
			Context: a.Context, Workspace: a.Workspace, ClaimID: a.Session.ClaimID, ClaimGeneration: a.Session.ClaimGeneration,
			WorkspaceTrees: slices.Clone(a.Session.WorkspaceTrees), DecisionContext: cloneDecisionContext(a.Session.DecisionContext),
			ResultSchemaRef:  step.ResultSchemaRef,
			PermittedEffects: []string{"write_inside_declared_output_slot"},
		}
		if a.Session.SchemaVersion == AssistedSessionDecisionVersion || a.Session.SchemaVersion == AssistedSessionRoutedVersion || timedSession(a) {
			task.RunVersion = view.Snapshot.Version
			task.DecisionBridge, task.DecisionSheet = decisionRuntimeAvailable(r.DecisionCatalog, r.DecisionSheet), r.DecisionSheet
		}
		// Every assisted attempt is bounded, so every task names the bound. The
		// engine used to withhold it from a session without declared limits,
		// reasoning that an unqualified wall clock is worse than no deadline.
		// It is not: the report path enforces that hour anyway, so withholding
		// it left the bound in force and unstated, and a package author read
		// our sources after thirteen releases to find it. A timed session also
		// carries the whole observation in its delivery, which can be checked.
		task.Deadline = a.Deadline.UTC
		if timedSession(a) {
			delivery := sessionDelivery(a)
			task.Delivery = &delivery
		}
		if a.Session.SchemaVersion == AssistedSessionRoutedVersion {
			task.RoutedVerdicts = routedVerdicts(p, activation.StageID)
		}
		if isQuestionState(r.SchemaVersion) {
			task.QuestionReport = QuestionReportRequired
			if a.Session.Taken == nil {
				task.TakeCommand = "session take --run " + r.ID + " --attempt " + a.ID
			}
		}
		if step.ModelProfile != nil {
			// The declaration is the step's and comes from the plan; the
			// translation is the project's and comes from the Run. They travel
			// together because the host reads them together, and each says
			// where it came from.
			declared := *step.ModelProfile
			task.ModelProfile = &declared
			if translation, exists := r.ModelProfileTranslations[declared.Requested]; exists {
				copied := ModelProfileTranslation{Values: maps.Clone(translation.Values), Source: translation.Source}
				task.ModelProfileTranslation = &copied
			}
		}
		if step.Effects.Class == "workspace_write" {
			if isSessionWorkspaceEdition(a.Session.SchemaVersion) {
				task.PermittedEffects = []string{"write_inside_claimed_workspace", "local_git_commit_on_claimed_workspace"}
			} else {
				task.PermittedEffects = []string{"write_inside_claimed_worktree", "local_git_commit_on_claimed_base"}
			}
		}
		// The permission and its bounds travel together: a host told it may
		// change an external system, without being told which one and what,
		// would be acting on a permission nobody wrote down. The engine reaches
		// nothing itself and reads no meaning from these values.
		if step.ExternalWrite != nil && step.Effects.Class == "external_write" {
			task.PermittedEffects = append(task.PermittedEffects, "change_declared_external_target")
			boundary := *step.ExternalWrite
			boundary.Operations = slices.Clone(step.ExternalWrite.Operations)
			task.ExternalWrite = &boundary
		}
		if a.Session.ClaimID != "" {
			claim, err := e.claim(ctx, a.Session.ClaimID)
			if err != nil {
				return SessionTask{}, err
			}
			// claim_path stays the claim record's own path, relative to the
			// authority that holds it, because that is what the record means
			// and saved Runs carry it. The absolute one belongs beside it.
			task.ClaimPath = claim.Path
			if isSessionWorkspaceEdition(a.Session.SchemaVersion) {
				if a.Session.WorkspaceMode != claimMode(claim) {
					return SessionTask{}, local.ErrIntegrity
				}
				workspace, err := e.claimWorkspacePath(claim)
				if err != nil {
					return SessionTask{}, err
				}
				// Where the Run's workspace is, for every step that holds the
				// claim. What the step may do there is permitted_effects and
				// nothing else: a read-only gate handed a materialised tree
				// needs the path to read it, and naming the path was never a
				// grant. A host that read presence as permission was reading
				// the wrong field, and our own runner said so until 0.13.33.
				task.WorkspaceMode, task.RepositoryWorkspace = a.Session.WorkspaceMode, workspace
			}
		}
		return task, nil
	}
	// A Run that holds no handoff is not a Run that does not exist: reporting
	// both as not_found sends the reader looking for the wrong thing.
	return SessionTask{}, &flow.Problem{Code: "no_active_handoff", Message: "this run holds no handoff awaiting a host; read its next action or drive it"}
}

// HandOverSessionTask is SessionTask plus the hand-over: it materializes the
// envelope in the workspace so a host that knows the directory needs nothing
// else. Reading is separate from handing over on purpose — the machine-wide Run
// monitor lists outstanding handoffs across every authority on the machine, and
// a monitor that wrote a file into each workspace it displayed would stop being
// the read-only observer it is specified to be.
func (e *Engine) HandOverSessionTask(ctx context.Context, runID, attemptID string) (SessionTask, error) {
	task, err := e.SessionTask(ctx, runID, attemptID)
	if err != nil {
		return SessionTask{}, err
	}
	if err := e.writeSessionTask(task); err != nil {
		return SessionTask{}, err
	}
	return task, nil
}

// writeSessionTask materializes the handoff where the host already is. It
// replaces rather than refuses: writeExclusive belongs where the workspace is
// fresh, which is why materializeSkills reads an existing file there as
// corruption, and this document is written long after that moment. The same
// handoff is fetched again after every park, resume and re-delivery, and it
// differs each time — a stale copy of the one document a host is meant to trust
// is worse than none.
//
// A read-only authority still writes it. ReadOnly governs the event store and
// the blob store, and `session task` is deliberately a read so a host can fetch
// its work while another process holds the write lock: gating on it would mean
// the one path the operator actually uses is the one path that materializes
// nothing. The attempt workspace is not authority state — it holds a copy of an
// answer, at a path one attempt owns, rewritten by the next fetch.
func (e *Engine) writeSessionTask(task SessionTask) error {
	if task.Workspace == "" {
		return nil
	}
	data, err := canonical(task)
	if err != nil {
		return err
	}
	purity.Guard("write.local")
	root, err := os.OpenRoot(task.Workspace)
	if err != nil {
		return err
	}
	defer root.Close()
	// The staging name is unguessable, so a host writing inside its own
	// workspace cannot pre-empt it, and the rename replaces whatever stands at
	// the target without ever exposing a half-written handoff.
	staging := ".pending-" + newID("file")
	if err := root.WriteFile(staging, data, 0600); err != nil {
		return err
	}
	if err := root.Rename(staging, SessionTaskFile); err != nil {
		return errors.Join(err, root.Remove(staging))
	}
	return nil
}

// SessionTasks lists every outstanding handoff, so a caller can see that a Run
// is holding more than one and which attempt each belongs to.
// SessionTasks lists the handoffs a Run currently holds without handing any
// over: the machine-wide monitor reads every authority on the machine and must
// stay the read-only observer it is specified to be.
func (e *Engine) SessionTasks(ctx context.Context, runID string) ([]SessionTask, error) {
	return e.sessionTasks(ctx, runID, false)
}

// HandOverSessionTasks is the host's form of the same listing: a host asking
// for its work is handed it, so each task is materialized in its own attempt
// workspace. The help promised that file for `session task`, and the generated
// runner sends hosts to the listing form, so until 0.13.33 nobody following
// our own instructions ever saw it.
func (e *Engine) HandOverSessionTasks(ctx context.Context, runID string) ([]SessionTask, error) {
	return e.sessionTasks(ctx, runID, true)
}

func (e *Engine) sessionTasks(ctx context.Context, runID string, handOver bool) ([]SessionTask, error) {
	r, view, err := e.load(ctx, runID)
	if err != nil {
		return nil, err
	}
	tasks := []SessionTask{}
	for _, id := range r.Active {
		a := r.Attempts[id]
		if a == nil || a.Session == nil || a.Session.HostState != SessionAwaiting {
			continue
		}
		task, err := e.sessionTaskFrom(ctx, r, view, id)
		if err != nil {
			return nil, err
		}
		if handOver {
			if err := e.writeSessionTask(task); err != nil {
				return nil, err
			}
		}
		tasks = append(tasks, task)
	}
	return tasks, nil
}

func sessionPublisherAttempt(r Run, principal string, command PublishCommand) (*Attempt, *Activation, error) {
	attempt, activation, err := publicationAttempt(r, command)
	if err != nil || attempt.Session == nil || attempt.Session.PrincipalID != principal {
		return nil, nil, local.Reject("publisher_forbidden", "session principal has no current access to this publication namespace")
	}
	return attempt, activation, nil
}

func currentSessionPublisher(r *Run, principal string, command PublishCommand, definitionRef flow.Ref, invocationID, stageID string, obs Observation) (*Attempt, *Activation, error) {
	attempt, activation, err := sessionPublisherAttempt(*r, principal, command)
	if err != nil {
		return nil, nil, err
	}
	if r.terminal() || r.HasUnresolvedEffects || r.Status == "uncertain" || attempt.Settled != nil ||
		!slices.Contains(r.Active, attempt.ID) || attempt.Session.HostState != SessionAwaiting || attempt.Status != "pending" ||
		r.Steps[attempt.StepID].Ref != definitionRef || activation.InvocationID != invocationID || activation.StageID != stageID {
		return nil, nil, local.Reject("publisher_frozen", "terminal, inactive or fenced session publishers cannot create new publications")
	}
	if err := sessionReportAdmissible(*r, attempt, obs); err != nil {
		return nil, nil, err
	}
	return attempt, activation, nil
}

func (e *Engine) sessionPublisherReceipt(ctx context.Context, command PublishCommand, result local.ApplyResult, err error) (local.ApplyResult, error) {
	if err != nil {
		return result, err
	}
	current, _, readErr := e.load(ctx, command.RunID)
	if readErr == nil {
		_, _, readErr = sessionPublisherAttempt(current, e.owner, command)
	}
	if readErr != nil {
		return local.ApplyResult{}, local.Reject("publisher_forbidden", "session principal no longer has receipt read access")
	}
	return result, nil
}

// PublishSessionPublication is the assisted-host transport for publication
// variants that need the producer workspace or its live generation.
func (e *Engine) PublishSessionPublication(ctx context.Context, command PublishCommand) (local.ApplyResult, error) {
	if e.ReadOnly {
		return local.ApplyResult{}, local.ErrReadOnly
	}
	if err := validatePublishCommand(command); err != nil {
		return local.ApplyResult{}, err
	}
	if command.Kind != "artifact" && command.Kind != "close" {
		return local.ApplyResult{}, local.Reject("unsupported_publication", "assisted publication accepts artifact and close variants")
	}
	control, _, err := e.ensureControl(ctx)
	if err != nil {
		return local.ApplyResult{}, err
	}
	if !control.allows(e.owner, "project", e.Config.ID, ControlOperationAdmit) {
		return local.ApplyResult{}, local.Reject("object_access_denied", "the session principal cannot publish for this project")
	}
	r, _, err := e.load(ctx, command.RunID)
	if err != nil {
		return local.ApplyResult{}, err
	}
	attempt, activation, err := sessionPublisherAttempt(r, e.owner, command)
	if err != nil {
		return local.ApplyResult{}, err
	}
	definitionRef := r.Steps[attempt.StepID].Ref
	current := func(r *Run, obs Observation) (*Attempt, *Activation, error) {
		return currentSessionPublisher(r, e.owner, command, definitionRef, activation.InvocationID, activation.StageID, obs)
	}
	receipt := func(result local.ApplyResult, err error) (local.ApplyResult, error) {
		return e.sessionPublisherReceipt(ctx, command, result, err)
	}
	if command.Kind == "close" {
		return e.publishArtifactClosureAs(ctx, command, r, attempt, activation, current, receipt)
	}
	return e.publishArtifactAs(ctx, command, r, attempt, activation, current, receipt)
}

// PublishSessionArtifact retains the narrow Go API used by v2 callers.
func (e *Engine) PublishSessionArtifact(ctx context.Context, command PublishCommand) (local.ApplyResult, error) {
	if command.Kind != "artifact" {
		return local.ApplyResult{}, local.Reject("unsupported_publication", "this transport accepts only the artifact variant")
	}
	return e.PublishSessionPublication(ctx, command)
}

// reportLevelFields belong to the submission, beside result. A host that put
// one inside result met a bare schema_invalid with no pointer, and a weaker
// model cannot tell from that that the field is right and only misplaced.
var reportLevelFields = []string{"answered_questions", "reported_costs", "model_profile", "workspace_trees"}

func misplacedReportField(result []byte) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(result, &fields) != nil {
		return nil
	}
	for _, name := range reportLevelFields {
		if _, inside := fields[name]; inside {
			return submissionProblem("/result/"+name, name+" belongs to the report itself, beside result, not inside it: move it to the top level of the submission")
		}
	}
	return nil
}

// SubmitSession accepts a host report for exactly the attempt it was handed.
// submissionProblem names the field of a malformed report, so a host corrects
// that field instead of reading the runtime's own schemas to find it.
func submissionProblem(pointer, message string) error {
	return &flow.Problem{Code: "submission_shape_invalid", Path: pointer, Message: message}
}

// It is not a token exchange: the caller must be the enrolled session principal
// and must return the attempt identity and envelope digest of that handoff.
func (e *Engine) SubmitSession(ctx context.Context, submission SessionSubmission) (local.ApplyResult, error) {
	if e.ReadOnly {
		return local.ApplyResult{}, local.ErrReadOnly
	}
	if (submission.SchemaVersion != AssistedSessionVersion && submission.SchemaVersion != AssistedSessionCostVersion && submission.SchemaVersion != AssistedSessionWorkspaceVersion && submission.SchemaVersion != AssistedSessionTreeVersion && submission.SchemaVersion != AssistedSessionDecisionVersion && submission.SchemaVersion != AssistedSessionTimingVersion && submission.SchemaVersion != AssistedSessionRoutedVersion) || submission.RunID == "" || submission.AttemptID == "" || submission.EnvelopeDigest == "" {
		return local.ApplyResult{}, submissionProblem("/schema_version", "a submission names a supported schema version, run, attempt and envelope digest")
	}
	if submission.DecisionRequest != nil {
		request := submission.DecisionRequest
		if submission.SchemaVersion != AssistedSessionDecisionVersion && submission.SchemaVersion != AssistedSessionTimingVersion && submission.SchemaVersion != AssistedSessionRoutedVersion || len(submission.Result) != 0 || len(submission.ReportedCosts) != 0 || len(submission.WorkspaceTrees) != 0 || submission.AnsweredQuestions != nil || request.RunID != submission.RunID || request.AttemptID != submission.AttemptID || request.EnvelopeDigest != submission.EnvelopeDigest {
			return local.ApplyResult{}, submissionProblem("/decision_request", "a decision request is the only submission that carries no result, and it must name its delivery")
		}
		return e.RequestDecision(ctx, *request)
	}
	if submission.SchemaVersion == AssistedSessionVersion && len(submission.ReportedCosts) != 0 {
		return local.ApplyResult{}, &flow.Problem{Code: "submission_cost_unsupported", Path: "/reported_costs", Message: "assisted-session/1 cannot report cost"}
	}
	if err := validateReportedCosts(submission.ReportedCosts); err != nil {
		return local.ApplyResult{}, err
	}
	if len(submission.Result) == 0 || !json.Valid(submission.Result) || len(submission.Result) > local.MaxCommandBytes {
		return local.ApplyResult{}, submissionProblem("/result", "a submission carries one bounded JSON result")
	}
	control, _, err := e.ensureControl(ctx)
	if err != nil {
		return local.ApplyResult{}, err
	}
	if !control.allows(e.owner, "project", e.Config.ID, ControlOperationAdmit) {
		return local.ApplyResult{}, local.Reject("object_access_denied", "the session principal cannot report for this project")
	}
	r, view, err := e.load(ctx, submission.RunID)
	if err != nil {
		return local.ApplyResult{}, err
	}
	attempt := r.Attempts[submission.AttemptID]
	if attempt == nil || attempt.Session == nil {
		return local.ApplyResult{}, local.Reject("not_found", "no assisted attempt with this identity")
	}
	if attempt.Session.SchemaVersion != submission.SchemaVersion {
		return local.ApplyResult{}, local.Reject("session_version_conflict", "the report does not use the contract this attempt was handed")
	}
	if timedSession(attempt) && (attempt.Session.HostState == sessionWaitingDecision || attempt.Session.HostState == SessionWaitingAdmission || attempt.Session.HostState == SessionDisconnected) {
		return local.ApplyResult{}, local.Reject("session_state_conflict", "a parked or closed delivery cannot publish a result")
	}
	if timedSession(attempt) && attempt.Session.HostState == SessionAwaiting {
		if err := sessionReportAdmissible(r, attempt, e.clock.now()); err != nil {
			return local.ApplyResult{}, err
		}
	}
	canonicalResult, err := flow.Canonical(submission.Result)
	if err != nil {
		return local.ApplyResult{}, local.Reject("invalid_result", "the report is not canonicalizable JSON")
	}
	// The widest shape a StepResult may take. The step's own declared result
	// schema narrows it below, which is where a step that referenced the first
	// contract is still held to four verdicts. Validating the narrow contract
	// here refused a verdict the task itself had just told the host it routes.
	if err := misplacedReportField(canonicalResult); err != nil {
		return local.ApplyResult{}, err
	}
	if err := flow.ValidateProtocol("StepResultV2", canonicalResult); err != nil {
		return local.ApplyResult{}, err
	}
	var reported Result
	if err := decode(canonicalResult, &reported); err != nil {
		return local.ApplyResult{}, err
	}
	if reported.RunID != r.ID || reported.AttemptID != attempt.ID || reported.StepInstanceID != attempt.StepID || reported.EnvelopeDigest != attempt.EnvelopeDigest {
		return local.ApplyResult{}, local.Reject("result_identity_mismatch", "candidate differs from the assisted handoff")
	}
	activation := r.Activations[attempt.ActivationID]
	if activation == nil {
		return local.ApplyResult{}, local.ErrIntegrity
	}
	plan, err := r.planFor(activation.InvocationID)
	if err != nil {
		return local.ApplyResult{}, err
	}
	step, exists := plan.Steps[activation.StageID]
	if !exists {
		return local.ApplyResult{}, local.ErrIntegrity
	}
	if err := checkModelProfileStatement(step.ModelProfile, submission.ModelProfile); err != nil {
		return local.ApplyResult{}, err
	}
	if err := checkAnsweredQuestions(r, step, attempt.Session.DecisionContext, submission.AnsweredQuestions); err != nil {
		return local.ApplyResult{}, err
	}
	if submission.SchemaVersion != AssistedSessionTreeVersion && submission.SchemaVersion != AssistedSessionDecisionVersion && submission.SchemaVersion != AssistedSessionTimingVersion && submission.SchemaVersion != AssistedSessionRoutedVersion && len(submission.WorkspaceTrees) != 0 {
		return local.ApplyResult{}, &flow.Problem{Code: "submission_trees_unsupported", Path: "/workspace_trees", Message: "this assisted-session version cannot report workspace trees"}
	}
	// Capture follows the step's declared bindings, not the wording of the
	// report: a step that declares trees has them captured by the runtime even
	// when the host names no location, which is the only form it may use where
	// the location has a single legal value.
	if err := e.prepareGitDiffs(ctx, r, attempt, step, reported); err != nil {
		return local.ApplyResult{}, err
	}
	if len(step.WorkspaceTrees) != 0 || len(submission.WorkspaceTrees) != 0 {
		reported, err = e.captureWorkspaceTreeOutputs(attempt, step, reported, submission.WorkspaceTrees)
		if err != nil {
			return local.ApplyResult{}, err
		}
	}
	if len(step.WorkspaceTrees) != 0 || gitDiffOutput(step, "diff") {
		canonicalResult, err = canonical(reported)
		if err != nil {
			return local.ApplyResult{}, err
		}
		if err := flow.ValidateProtocol("StepResultV2", canonicalResult); err != nil {
			return local.ApplyResult{}, err
		}
	}
	// Acceptance checks the same ports later, but it settles the attempt: a
	// report it rejects is a failed attempt, and a step that never retries has
	// no second chance. Reading them here keeps a malformed report a refusal
	// with its handoff still awaiting.
	if err := plan.ValidateJSON(step.ResultSchemaRef, canonicalResult); err != nil {
		return local.ApplyResult{}, err
	}
	if err := e.checkEffectsBoundary(ctx, r, attempt, step); err != nil {
		return local.ApplyResult{}, err
	}
	if _, err := e.readResultOutputs(r, attempt, step, plan, reported); err != nil {
		return local.ApplyResult{}, err
	}
	// The identity covers the report itself, so an exact retry is idempotent
	// while a corrected report is a new command instead of a burnt identity.
	commandID := derivedID("command", submission.AttemptID, "session-report", submission.EnvelopeDigest, rawDigest(canonicalResult))
	payload := map[string]any{"attempt_id": submission.AttemptID, "envelope_digest": submission.EnvelopeDigest, "source": "assisted_session"}
	reportedCosts := append([]ReportedCost(nil), submission.ReportedCosts...)
	declaredModelProfile := ""
	if step.ModelProfile != nil {
		declaredModelProfile = step.ModelProfile.Requested
	}
	if submission.SchemaVersion != AssistedSessionVersion {
		costBytes, err := canonical(reportedCosts)
		if err != nil {
			return local.ApplyResult{}, err
		}
		costDigest := rawDigest(costBytes)
		commandID = derivedID("command", submission.AttemptID, "session-report-v2", submission.EnvelopeDigest, rawDigest(canonicalResult), costDigest)
		payload["reported_costs_digest"] = costDigest
	}
	// A corrected list is a new report, not a replay of the first: the list is
	// part of what the host said, so it is part of the identity.
	var answered []AnsweredQuestion
	if submission.AnsweredQuestions != nil {
		answered = slices.Clone(*submission.AnsweredQuestions)
		if answered == nil {
			answered = []AnsweredQuestion{}
		}
		questionBytes, err := canonical(answered)
		if err != nil {
			return local.ApplyResult{}, err
		}
		questionDigest := rawDigest(questionBytes)
		commandID = derivedID("command", commandID, "answered-questions", questionDigest)
		payload["answered_questions_digest"] = questionDigest
	}
	result, err := e.apply(ctx, e.owner, commandID, r.ID, "attempt.result_candidate", payload, &view.Snapshot.Version, local.CommandCAS, func(r *Run, s local.Snapshot, obs Observation) (local.Change, error) {
		current := r.Attempts[submission.AttemptID]
		if current == nil || current.Session == nil {
			return local.Change{}, local.Reject("not_found", "no assisted attempt with this identity")
		}
		if current.Session.PrincipalID != e.owner {
			return local.Change{}, local.Reject("session_identity_conflict", "this attempt was handed to a different session principal")
		}
		if current.Session.SchemaVersion != submission.SchemaVersion {
			return local.Change{}, local.Reject("session_version_conflict", "the report does not use the contract this attempt was handed")
		}
		if current.EnvelopeDigest != submission.EnvelopeDigest {
			return local.Change{}, local.Reject("envelope_conflict", "the report does not carry the envelope this attempt was handed")
		}
		if current.Session.HostState != SessionAwaiting {
			return local.Change{}, local.Reject("session_state_conflict", "this handoff is no longer awaiting a host report")
		}
		if err := sessionReportAdmissible(*r, current, obs); err != nil {
			return local.Change{}, err
		}
		if r.admissionsBlockedFor(r.Activations[current.ActivationID].InvocationID) || r.cancelRequestedFor(r.Activations[current.ActivationID].InvocationID) {
			return local.Change{}, local.Reject("dispatch_blocked", "a restriction forbids accepting new work for this attempt")
		}
		current.Session.HostState, current.Session.Reported = SessionReported, &obs
		current.Candidate = append(json.RawMessage(nil), canonicalResult...)
		current.CandidateAt = &obs
		current.ReportedCosts = reportedCosts
		if submission.ModelProfile != nil {
			// Requested is copied in so the record says what it was answering,
			// even for a reader who has the Run and not the plan.
			current.ModelProfileReport = &ModelProfileReport{
				SchemaVersion: ModelProfileReportVersion, Requested: declaredModelProfile,
				Outcome: submission.ModelProfile.Outcome, Named: submission.ModelProfile.Named,
				Reason: submission.ModelProfile.Reason, Reported: obs,
			}
		}
		if answered != nil {
			current.QuestionReport = &QuestionReport{SchemaVersion: QuestionReportVersion, Questions: answered, Reported: obs}
		}
		data, err := canonical(map[string]any{"observation": obs, "attempt_id": current.ID, "envelope_digest": current.EnvelopeDigest, "source": "assisted_session", "candidate_digest": rawDigest(canonicalResult)})
		if err != nil {
			return local.Change{}, err
		}
		events := []local.EventInput{{Type: "attempt.result_candidate", Version: 1, Data: data}}
		if len(reportedCosts) != 0 {
			costData, err := canonical(map[string]any{"observation": obs, "attempt_id": current.ID, "step_instance_id": current.StepID, "reported_by": e.owner, "reported_costs": reportedCosts})
			if err != nil {
				return local.Change{}, err
			}
			events = append(events, local.EventInput{Type: "attempt.cost_reported", Version: 1, Data: costData})
		}
		return local.Change{Events: events}, nil
	})
	if err != nil {
		return result, err
	}
	// The report is recorded before it is judged, so a crash between the two
	// leaves a reported handoff the driver can still close, not a lost result.
	return result, e.settleAssisted(ctx, submission.RunID, submission.AttemptID)
}

// settleAssisted closes an attempt on the host's own report. It classifies the
// outcome from the report and the declared outputs only, and records no process
// facts, so the journal never claims an observation it did not make. It is
// idempotent: its command identity is derived from the attempt.
func (e *Engine) settleAssisted(ctx context.Context, runID, attemptID string) error {
	evidence := settlementEvidence{Kind: "host_report", Actor: e.owner, CommandID: derivedID("command", attemptID, "session-settle")}
	if err := e.settleWith(ctx, runID, attemptID, evidence, nil); err != nil {
		return err
	}
	// The settlement is recorded before the workspace is tidied: a tree the
	// engine materialized for a read-only step is taken back afterwards, and
	// a failure to do so is a diagnostic on the Run, not a lost report.
	r, _, err := e.load(ctx, runID)
	if err != nil {
		return err
	}
	if err := e.removeMaterializedTrees(ctx, r, r.Attempts[attemptID]); err != nil {
		commandID := derivedID("command", attemptID, "materialized-tree-cleanup")
		message := "the tree materialized for this read-only step could not be taken back: " + err.Error()
		_, applyErr := e.apply(ctx, e.owner, commandID, runID, "diagnostic.recorded", map[string]any{"attempt_id": attemptID, "code": "workspace_tree_cleanup_failed", "message": message}, nil, local.CommandMonotonic, func(r *Run, s local.Snapshot, obs Observation) (local.Change, error) {
			return local.Change{}, diagnostic(r, attemptID, attemptID, "workspace_tree_cleanup_failed", "settlement", message, obs)
		})
		return applyErr
	}
	return nil
}

// TakeSession records when the host took a handed task. It is a separate write
// on purpose: session task stays a read, so a host fetches its work while
// another process holds the Run, and the many re-reads of one task never pass
// for a new start. Only the first take is kept.
func (e *Engine) TakeSession(ctx context.Context, runID, attemptID string) (local.ApplyResult, error) {
	return e.TakeSessionAs(ctx, runID, attemptID, "")
}

// TakeSessionAs records the name supplied by the receiving host on its first
// acknowledgement. Authentication continues to use the session principal.
func (e *Engine) TakeSessionAs(ctx context.Context, runID, attemptID, host string) (local.ApplyResult, error) {
	if host != "" && !validEpicID(host) {
		return local.ApplyResult{}, fault("invalid_request", "invalid host identifier")
	}
	if e.ReadOnly {
		return local.ApplyResult{}, local.ErrReadOnly
	}
	run, view, err := e.load(ctx, runID)
	if err != nil {
		return local.ApplyResult{}, err
	}
	if !isQuestionState(run.SchemaVersion) {
		return local.ApplyResult{}, local.Reject("session_take_unsupported", "this Run was sealed before a host could record taking its task; nothing to do")
	}
	commandID := derivedID("command", attemptID, "session-take")
	// The first take is the one kept; a later one is answered with its
	// receipt rather than a second command, whose request would differ in
	// nothing but the Run version it was read at.
	if current := run.Attempts[attemptID]; current != nil && current.Session != nil && current.Session.Taken != nil {
		receipt, err := e.Store.LookupReceipt(ctx, e.owner, commandID)
		if err != nil {
			return local.ApplyResult{}, err
		}
		return local.ApplyResult{Receipt: receipt, Duplicate: true}, nil
	}
	payload := map[string]any{"attempt_id": attemptID}
	if host != "" {
		payload["host"] = host
	}
	return e.apply(ctx, e.owner, commandID, runID, "attempt.session_taken", payload, &view.Snapshot.Version, local.CommandCAS, func(r *Run, s local.Snapshot, obs Observation) (local.Change, error) {
		current := r.Attempts[attemptID]
		if current == nil || current.Session == nil {
			return local.Change{}, local.Reject("not_found", "no assisted attempt with this identity")
		}
		if current.Session.PrincipalID != e.owner {
			return local.Change{}, local.Reject("session_identity_conflict", "this attempt was handed to a different session principal")
		}
		if current.Settled != nil || current.Session.Reported != nil {
			return local.Change{}, local.Reject("session_state_conflict", "this task is already reported; there is nothing left to take")
		}
		if current.Session.Taken != nil {
			return local.Change{}, local.Reject("session_state_conflict", "this task was taken already")
		}
		taken := obs
		current.Session.Taken = &taken
		event := map[string]any{"observation": obs, "attempt_id": current.ID}
		if host != "" {
			event["host"] = host
		}
		data, err := canonical(event)
		return local.Change{Events: []local.EventInput{{Type: "attempt.session_taken", Version: 1, Data: data}}}, err
	})
}

// MarkSessionDisconnected records that a handed attempt passed its deadline
// without a report. It never becomes a success and never retries by itself:
// the run keeps an honest non-terminal fact for recovery to resolve.
func (e *Engine) MarkSessionDisconnected(ctx context.Context, runID, attemptID string) (local.ApplyResult, error) {
	if e.ReadOnly {
		return local.ApplyResult{}, local.ErrReadOnly
	}
	run, view, err := e.load(ctx, runID)
	if err != nil {
		return local.ApplyResult{}, err
	}
	if timedSession(run.Attempts[attemptID]) {
		return local.ApplyResult{}, local.Reject("session_state_conflict", "timed deliveries use run drive to reconcile active/wait expiry; this legacy disconnect command cannot decide their outcome")
	}
	commandID := derivedID("command", attemptID, "session-disconnect", fmt.Sprint(view.Snapshot.Version))
	return e.apply(ctx, e.owner, commandID, runID, "diagnostic.recorded", map[string]any{"attempt_id": attemptID, "code": "assisted_host_disconnected"}, &view.Snapshot.Version, local.CommandCAS, func(r *Run, s local.Snapshot, obs Observation) (local.Change, error) {
		current := r.Attempts[attemptID]
		if current == nil || current.Session == nil {
			return local.Change{}, local.Reject("not_found", "no assisted attempt with this identity")
		}
		if current.Session.HostState != SessionAwaiting {
			return local.Change{}, local.Reject("session_state_conflict", "this handoff is not awaiting a host report")
		}
		deadline, err := time.Parse(time.RFC3339Nano, current.Deadline.UTC)
		now, parseErr := time.Parse(time.RFC3339Nano, obs.UTC)
		if err != nil || parseErr != nil {
			return local.Change{}, local.ErrIntegrity
		}
		if now.Before(deadline) {
			return local.Change{}, local.Reject("deadline_not_reached", "the host may still report before its deadline")
		}
		current.Session.HostState = SessionDisconnected
		// The effect is unknown, not failed: the host may have changed files in
		// its claimed worktree before it went away.
		r.HasUnresolvedEffects = true
		r.Status = "uncertain"
		// The obligation itself carries the uncertainty, not only the Run: the
		// owner resolves an attempt, and a Run whose attempt still read as
		// dispatched offered nothing to resolve.
		current.Status = "uncertain"
		if step := r.Steps[current.StepID]; step != nil {
			step.Status = "uncertain"
		}
		if activation := r.Activations[current.ActivationID]; activation != nil {
			activation.Status = "uncertain"
			if err := r.setInvocationStatus(activation.InvocationID, "uncertain", nil); err != nil {
				return local.Change{}, err
			}
		}
		if err := diagnostic(r, attemptID, attemptID, "assisted_host_disconnected", "dispatch", "the assisted host did not report before its deadline", obs); err != nil {
			return local.Change{}, err
		}
		return local.Change{}, nil
	})
}
