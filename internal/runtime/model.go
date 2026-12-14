// Package runtime owns admission, lifecycle, and local protocol handling.
// Definitions and worker messages are data; they cannot change core code.
package runtime

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/local"
)

var Version = "0.2.0-dev.5"

const (
	ReadVersion      = "foundation-read/1"
	StateVersion     = "foundation-state/1"
	CoreReadVersion  = "core-read/1"
	CoreStateVersion = "core-state/1"
	// Invocation state is a separate wire contract. Flat Runs keep the
	// delivered state/read versions, including after a newer core opens them.
	CoreInvocationReadVersion    = "core-read/2"
	CoreInvocationStateVersion   = "core-state/2"
	CoreInvocationNextVersion    = "core-next/2"
	CoreInvocationPreviewVersion = "core-preview/2"
	CoreRepeatReadVersion        = "core-read/3"
	CoreRepeatStateVersion       = "core-state/3"
	CoreRepeatNextVersion        = "core-next/3"
	CoreRepeatPreviewVersion     = "core-preview/3"
	CoreContextReadVersion       = "core-read/4"
	CoreContextStateVersion      = "core-state/4"
	CoreContextNextVersion       = "core-next/4"
	CoreContextPreviewVersion    = "core-preview/4"
	// Assisted execution records who holds an attempt and whether the host ever
	// came back. Those facts belong in the Run, so they need their own version.
	CoreSessionReadVersion    = "core-read/5"
	CoreSessionStateVersion   = "core-state/5"
	CoreSessionNextVersion    = "core-next/5"
	CoreSessionPreviewVersion = "core-preview/5"
	// A waiver is a recorded reduction in quality that must stay visible in the
	// outcome, so it belongs in the Run and needs its own version.
	CoreWaiverReadVersion    = "core-read/6"
	CoreWaiverStateVersion   = "core-state/6"
	CoreWaiverNextVersion    = "core-next/6"
	CoreWaiverPreviewVersion = "core-preview/6"
	// A parallel stage owns branch invocations and one durable join decision
	// per settled branch. Those facts belong in the Run, so they need their
	// own version rather than an unannounced widening of the waiver state.
	CoreParallelReadVersion    = "core-read/7"
	CoreParallelStateVersion   = "core-state/7"
	CoreParallelNextVersion    = "core-next/7"
	CoreParallelPreviewVersion = "core-preview/7"
	// A map seals its collection into item identities and derived artifacts
	// before it admits anything. That seal is a durable fact about the Run, so
	// it needs its own version rather than an unannounced widening of parallel.
	CoreMapReadVersion    = "core-read/8"
	CoreMapStateVersion   = "core-state/8"
	CoreMapNextVersion    = "core-next/8"
	CoreMapPreviewVersion = "core-preview/8"
	// A wait holds durable registrations and an inbox of what arrived. Those
	// are facts about the Run, so they need their own version rather than an
	// unannounced widening of the sealed-collection state.
	CoreWaitReadVersion    = "core-read/9"
	CoreWaitStateVersion   = "core-state/9"
	CoreWaitNextVersion    = "core-next/9"
	CoreWaitPreviewVersion = "core-preview/9"
	// A live guard is a durable rule about whether one scope of this Run may
	// start or must stop, together with the observations it was decided on.
	// Those are facts about the Run, so they need their own version rather than
	// an unannounced widening of the wait state.
	// There is no core-preview/10: a preview describes a workflow, and a guard
	// is declared when the Run is created rather than by the workflow, so no
	// preview this build can produce would ever carry that version.
	CoreGuardReadVersion  = "core-read/10"
	CoreGuardStateVersion = "core-state/10"
	CoreGuardNextVersion  = "core-next/10"
	// A reported cost is an exact amount claimed by a named source for one
	// Attempt. It is durable Run data, not a price computed from usage, so the
	// additive state/read contract gets its own version.
	CoreReportedCostReadVersion  = "core-read/11"
	CoreReportedCostStateVersion = "core-state/11"
	CoreReportedCostNextVersion  = "core-next/11"
	// An early artifact publication adds an immutable result record while its
	// producer may still be running. The workflow preview changes too because
	// StepDefinition v3 exposes the declared artifact hook.
	CoreArtifactPublicationReadVersion     = "core-read/12"
	CoreArtifactPublicationStateVersion    = "core-state/12"
	CoreArtifactPublicationNextVersion     = "core-next/12"
	CoreArtifactPublicationPreviewVersion  = "core-preview/12"
	CoreArtifactPublicationStepReadVersion = "core-step-read/12"
	// Closing a keyed-many artifact hook adds one sealed exact manifest and a
	// durable closure fact. Older publication Runs cannot silently acquire it.
	CoreArtifactClosureReadVersion        = "core-read/13"
	CoreArtifactClosureStateVersion       = "core-state/13"
	CoreArtifactClosureNextVersion        = "core-next/13"
	CoreArtifactClosurePreviewVersion     = "core-preview/13"
	CoreArtifactClosureStepReadVersion    = "core-step-read/13"
	CorePublicationChecksReadVersion      = "core-read/15"
	CorePublicationChecksStateVersion     = "core-state/15"
	CorePublicationChecksNextVersion      = "core-next/15"
	CorePublicationChecksPreviewVersion   = "core-preview/15"
	CorePublicationChecksStepReadVersion  = "core-step-read/15"
	CorePublicationNewOnlyReadVersion     = "core-read/16"
	CorePublicationNewOnlyStateVersion    = "core-state/16"
	CorePublicationNewOnlyNextVersion     = "core-next/16"
	CorePublicationNewOnlyPreviewVersion  = "core-preview/16"
	CorePublicationNewOnlyStepReadVersion = "core-step-read/16"
	CorePublicationFailureReadVersion     = "core-read/17"
	CorePublicationFailureStateVersion    = "core-state/17"
	CorePublicationFailureNextVersion     = "core-next/17"
	CorePublicationFailurePreviewVersion  = "core-preview/17"
	CorePublicationFailureStepReadVersion = "core-step-read/17"
	// An ActionIntent is a durable exact proposal. It is not an admission or
	// delivery, but its ownership and digest must survive a restart before any
	// later approval can refer to it.
	CoreActionIntentReadVersion     = "core-read/18"
	CoreActionIntentStateVersion    = "core-state/18"
	CoreActionIntentNextVersion     = "core-next/18"
	CoreActionIntentPreviewVersion  = "core-preview/18"
	CoreActionIntentStepReadVersion = "core-step-read/18"
	// ActionAdmission records the separately authorized decision for an exact
	// ActionIntent. It still does not create a delivery or external effect.
	CoreActionAdmissionReadVersion     = "core-read/19"
	CoreActionAdmissionStateVersion    = "core-state/19"
	CoreActionAdmissionNextVersion     = "core-next/19"
	CoreActionAdmissionPreviewVersion  = "core-preview/19"
	CoreActionAdmissionStepReadVersion = "core-step-read/19"
	// ActionGrantAdmission adds exact resource-scoped Grant consumption to the
	// separately authorized action decision. Version 19 remains approval-only.
	CoreActionGrantAdmissionReadVersion     = "core-read/20"
	CoreActionGrantAdmissionStateVersion    = "core-state/20"
	CoreActionGrantAdmissionNextVersion     = "core-next/20"
	CoreActionGrantAdmissionPreviewVersion  = "core-preview/20"
	CoreActionGrantAdmissionStepReadVersion = "core-step-read/20"
	// ActionDelivery records the durable pre-dispatch boundary. It does not call
	// an adapter; prepared means an effect has not started.
	CoreActionDeliveryReadVersion     = "core-read/21"
	CoreActionDeliveryStateVersion    = "core-state/21"
	CoreActionDeliveryNextVersion     = "core-next/21"
	CoreActionDeliveryPreviewVersion  = "core-preview/21"
	CoreActionDeliveryStepReadVersion = "core-step-read/21"
	// Fork provenance makes a new Run's causal source readable without
	// widening older Run records or pretending their history changed.
	CoreForkReadVersion     = "core-read/22"
	CoreForkStateVersion    = "core-state/22"
	CoreForkNextVersion     = "core-next/22"
	CoreForkPreviewVersion  = "core-preview/22"
	CoreForkStepReadVersion = "core-step-read/22"
	// Workspace state records the exact selected repository workspace for an
	// assisted handoff. Older sessions only know disposable worktrees, so they
	// must not read a direct checkout as one.
	CoreWorkspaceReadVersion     = "core-read/23"
	CoreWorkspaceStateVersion    = "core-state/23"
	CoreWorkspaceNextVersion     = "core-next/23"
	CoreWorkspacePreviewVersion  = "core-preview/23"
	CoreWorkspaceStepReadVersion = "core-step-read/23"
	// A workspace-tree handoff adds a declared native-file boundary to the
	// assisted session. Older Runs must not acquire that wider state silently.
	CoreWorkspaceTreeReadVersion     = "core-read/24"
	CoreWorkspaceTreeStateVersion    = "core-state/24"
	CoreWorkspaceTreeNextVersion     = "core-next/24"
	CoreWorkspaceTreePreviewVersion  = "core-preview/24"
	CoreWorkspaceTreeStepReadVersion = "core-step-read/24"
	// Decision state seals a package's declared human choices with one Run.
	// Older Runs retain their prior schemas and therefore no invented ledger.
	CoreDecisionReadVersion     = "core-read/25"
	CoreDecisionStateVersion    = "core-state/25"
	CoreDecisionNextVersion     = "core-next/25"
	CoreDecisionPreviewVersion  = "core-preview/25"
	CoreDecisionStepReadVersion = "core-step-read/25"
	// Neutral Start records its declared inputs without requiring task intake.
	CoreNeutralReadVersion     = "core-read/26"
	CoreNeutralStateVersion    = "core-state/26"
	CoreNeutralNextVersion     = "core-next/26"
	CoreNeutralPreviewVersion  = "core-preview/26"
	CoreNeutralStepReadVersion = "core-step-read/26"
	// Timed assisted deliveries distinguish active work from declared waiting.
	CoreTimingReadVersion     = "core-read/27"
	CoreTimingStateVersion    = "core-state/27"
	CoreTimingNextVersion     = "core-next/27"
	CoreTimingPreviewVersion  = "core-preview/27"
	CoreTimingStepReadVersion = "core-step-read/27"
	// A routed handoff names the verdicts its own node routes and the deadline
	// actually in force. Older Runs keep their handoffs, where the executor
	// chose from the whole StepResult set and inherited an undeclared hour.
	CoreRoutedReadVersion     = "core-read/28"
	CoreRoutedStateVersion    = "core-state/28"
	CoreRoutedNextVersion     = "core-next/28"
	CoreRoutedPreviewVersion  = "core-preview/28"
	CoreRoutedStepReadVersion = "core-step-read/28"
	// A handoff records the claimed workspaces as they stood, so a step that
	// was permitted only its output slot is refused a report that left them
	// changed. Older Runs keep the boundary as prose in permitted_effects,
	// where it held by the executor's discipline alone.
	CoreEffectsReadVersion     = "core-read/29"
	CoreEffectsStateVersion    = "core-state/29"
	CoreEffectsNextVersion     = "core-next/29"
	CoreEffectsPreviewVersion  = "core-preview/29"
	CoreEffectsStepReadVersion = "core-step-read/29"
	// A read-only step may have a captured tree materialized for it: the
	// handoff records which entries the engine placed, so settlement takes
	// back exactly those, and the read view of a Run that stopped names the
	// diagnostic that stopped it. Older Runs keep the shapes they were sealed
	// under; a materialize-only handoff or a failure summary never enters them.
	CoreMaterializedReadVersion     = "core-read/30"
	CoreMaterializedStateVersion    = "core-state/30"
	CoreMaterializedNextVersion     = "core-next/30"
	CoreMaterializedPreviewVersion  = "core-preview/30"
	CoreMaterializedStepReadVersion = "core-step-read/30"
	// The answer about the next action names the kind of work the driver would
	// do for a ready stage, so a host knows before it calls whether that call
	// will hand out a task, run a program to completion, or only move the
	// graph. Older reads keep an answer without that field.
	CoreStageWorkReadVersion     = "core-read/31"
	CoreStageWorkStateVersion    = "core-state/31"
	CoreStageWorkNextVersion     = "core-next/31"
	CoreStageWorkPreviewVersion  = "core-preview/31"
	CoreStageWorkStepReadVersion = "core-step-read/31"
	// A pinned executor may name where a value comes from instead of carrying
	// it, so the state that holds the sealed binding, and the read that shows
	// it, gain one field. Nothing else changes shape: the next action, the
	// preview and the step read never carried an executor config, so they keep
	// answering under 31 rather than being reissued unchanged.
	CoreEnvironmentSourceReadVersion  = "core-read/32"
	CoreEnvironmentSourceStateVersion = "core-state/32"
	// A ready program stage says what its program will be given: the names it
	// will carry and, for a value read at start, the place it comes from. The
	// owner asks this before the call that runs it, so it stands beside the
	// answer that already names the kind of work.
	//
	// 33 is an answer, not a record: nothing new is stored, so it mints no
	// state version. That is not only economy. The published capability
	// document caps state_versions at 32 entries, and this build already lists
	// 32; a thirty-third would be invalid against every bundle ever published,
	// including the ones that declared the cap. A read-only addition must
	// therefore ride an existing state, and this one does.
	CoreProgramEnvironmentNextVersion = "core-next/33"
	// A step may declare the profile of model it wants, and the host reports
	// what it did with that declaration. The declaration is sealed in the plan
	// and records nothing; the report is a new fact of one attempt, so it is
	// the report, not the declaration, that mints a state version.
	//
	// 34 is the first addition to pass the cap the published capability
	// document sets on state_versions and read_versions. The owner lifted that
	// cap as a design constraint on 2026-09-19 — this engine has one user —
	// and the price is named where it is paid: five assertions that today's
	// capability document still validates against bundles V2, V12, V15 and V31
	// stop holding, because that is exactly the promise being withdrawn.
	CoreModelProfileStateVersion    = "core-state/34"
	CoreModelProfileReadVersion     = "core-read/34"
	CoreModelProfileNextVersion     = "core-next/34"
	CoreModelProfilePreviewVersion  = "core-preview/34"
	CoreModelProfileStepReadVersion = "core-step-read/34"
	// A project may say what a declared profile name means for its host. The
	// Run seals that at its start, like the machine's environment, so a
	// setting edited afterwards is visibly not part of it -- which is a new
	// recorded fact and therefore a state version.
	CoreProfileTranslationStateVersion    = "core-state/35"
	CoreProfileTranslationReadVersion     = "core-read/35"
	CoreProfileTranslationNextVersion     = "core-next/35"
	CoreProfileTranslationPreviewVersion  = "core-preview/35"
	CoreProfileTranslationStepReadVersion = "core-step-read/35"
	// A Project title is declared by its owner and sealed with a Run so the
	// monitor does not reinterpret historical work through a renamed profile.
	CoreProjectTitleStateVersion = "core-state/37"
	CoreProjectTitleReadVersion  = "core-read/37"
	// Recovery records source evidence separately from this Run's new work.
	CoreRecoveryStateVersion = "core-state/38"
	CoreRecoveryReadVersion  = "core-read/38"
	// An assisted step may declare that it changes an external system, bounded
	// by what it named. The handoff carries that permission and its bounds, so
	// the Run records a fact it did not before -- which is why this mints a
	// state version rather than riding an existing one.
	CoreExternalWriteStateVersion = "core-state/39"
	CoreExternalWriteReadVersion  = "core-read/39"
	// A workflow declares its checkpoint and what it continues from, and a
	// continuation or recovery takes the source Run's tree over. The read
	// names the last accepted checkpoint and recovery/2 records no commit, so
	// both halves are new facts in the contract.
	CoreContinuationStateVersion = "core-state/40"
	CoreContinuationReadVersion  = "core-read/40"
	// An assisted step reports the questions it answered and on what basis,
	// and a runtime decision records when it was requested, so the wait for
	// its answer can be measured. Both are facts the Run did not hold before.
	CoreQuestionStateVersion = "core-state/41"
	CoreQuestionReadVersion  = "core-read/41"
	// A project names exclusive resources and the stages that hold them, and
	// the Run seals which of its stages hold which, with each limit: two Runs
	// of one project then run side by side without both running what the
	// project said may not overlap.
	CoreResourceStateVersion = "core-state/42"
	CoreResourceReadVersion  = "core-read/42"
	// A program's executor may open its stdout and stderr to a reader of the
	// Run and name how much it may print. Both are sealed in the executor
	// config, so a Run that declares either is sealed at 43.
	CoreLiveOutputStateVersion = "core-state/43"
	CoreLiveOutputReadVersion  = "core-read/43"
	CoreQueueStateVersion      = "core-state/44"
	CoreQueueReadVersion       = "core-read/44"
	// A terminal Run names where its graph stopped. Both halves were already
	// held: the finish activation is in the state, and the edge that reached
	// it is declared in the plan the Run sealed. A host that wanted the reason
	// for an outcome ordered activations by hand and then opened the workflow
	// source, which is the one thing an authority exists to make unnecessary.
	//
	// 36 is an answer, not a record, so it mints no state version and rides
	// the states that already answer 33, 34 and 35 — which is why a Run
	// started before this build also answers under it.
	CoreRunFinishNextVersion = "core-next/36"
	// 41 hands a Run to a fresh executor: how it got to its action, its
	// checkpoint, the bounded repeats around it and what continues it once it
	// has ended. Like 36 it is an answer, not a record, and rides the states
	// that answered 36.
	CoreHandoffNextVersion = "core-next/41"
	// 42 names a task waiting for its host as an action of its own rather
	// than idle, says the command that takes it, and names what each step
	// declared it may change. A pilot read idle right after its start while
	// its first task waited, and found its step's external-write boundary in
	// no read at all. An answer again, riding the states that answered 41.
	CoreAwaitingHostNextVersion = "core-next/42"
	CoreConfigVersion           = "core-configuration/1"
	CoreContextConfigVersion    = "core-configuration/2"
	MaxDefinitionBytes          = 2 << 20
	MaxArtifactBytes            = 16 << 20
	MaxRunPublications          = 1024
)

// Clock observations are explicit inputs to state transitions. Persisted time
// never relies on time.Time's in-memory monotonic component surviving JSON.
type Observation struct {
	UTC          string `json:"utc"`
	Session      string `json:"session"`
	MonotonicMS  int64  `json:"monotonic_ms"`
	Source       string `json:"source"`
	SuspendBasis string `json:"suspend_basis"`
	UTCTrust     string `json:"utc_trust"`
}

type clock struct {
	start   time.Time
	session string
}

func newClock() clock { return clock{time.Now(), newID("clock")} }
func (c clock) now() Observation {
	now := time.Now()
	return Observation{now.UTC().Format(time.RFC3339Nano), c.session, now.Sub(c.start).Milliseconds(), "go.time.monotonic", "excludes_suspend_on_darwin", "local_wall_unqualified"}
}
func newID(kind string) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return kind + ":" + hex.EncodeToString(b[:])
}
func rawDigest(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }
func derivedID(kind string, parts ...string) string {
	return fmt.Sprintf("%s:%x", kind, sha256.Sum256([]byte(strings.Join(parts, "\x00"))))
}

type ArtifactRef struct {
	ArtifactID string `json:"artifact_id"`
	Revision   int64  `json:"revision"`
	Digest     string `json:"digest"`
}
type Artifact struct {
	SchemaVersion        string         `json:"schema_version"`
	ID                   string         `json:"id"`
	Revision             int64          `json:"revision"`
	Digest               string         `json:"digest"`
	Producer             map[string]any `json:"producer"`
	Format               string         `json:"format"`
	SchemaRef            *flow.Ref      `json:"schema_ref,omitempty"`
	MediaType            string         `json:"media_type"`
	SizeBytes            int64          `json:"size_bytes"`
	Classification       string         `json:"classification"`
	ContentCheckEvidence []any          `json:"content_check_evidence"`
	Provenance           []ArtifactRef  `json:"provenance"`
	CreatedAt            string         `json:"created_at"`
}

func (a Artifact) Ref() ArtifactRef { return ArtifactRef{a.ID, a.Revision, a.Digest} }

type Definition struct {
	Ref  flow.Ref `json:"ref"`
	Kind string   `json:"kind"`
	Path string   `json:"path"`
	// Registry3 context resources declare both fields. Their absence keeps
	// the existing canonical JSON definition interpretation.
	ByteEncoding string `json:"byte_encoding,omitempty"`
	MediaType    string `json:"media_type,omitempty"`
}
type RegistryFile struct {
	SchemaVersion string       `json:"schema_version"`
	Entries       []Definition `json:"entries"`
	// Aliases are author-local workflow names, resolved to exact references
	// before the package lock is created. Version 1 registries omit this field.
	Aliases map[string]string `json:"aliases,omitempty"`
}
type PinnedDefinition struct {
	Ref       flow.Ref        `json:"ref"`
	Kind      string          `json:"kind"`
	RawDigest string          `json:"raw_digest"`
	Bytes     json.RawMessage `json:"bytes"`
}

// ExecutorConfig is the configuration schema's local process binding, not an
// extra field inserted into StepDefinition or ExecutionEnvelope v1.
type ExecutorConfig struct {
	Executable  string            `json:"executable"`
	Args        []string          `json:"args"`
	Files       map[string]string `json:"files"`
	Environment map[string]string `json:"environment"`
	// EnvironmentFrom names where a value comes from instead of carrying it.
	// A project's database password lives in a file the project already has;
	// copying it into machine-local configuration is what a host's credential
	// classifier refuses, and what left a Run standing before its tests step.
	// The declaration is sealed — it is part of what this Run was reviewed to
	// run — and the value is read at the moment the program starts, never
	// stored, never printed.
	EnvironmentFrom   map[string]EnvironmentSource `json:"environment_from,omitempty"`
	TimeoutMS         int64                        `json:"timeout_ms"`
	GraceMS           int64                        `json:"grace_ms"`
	MaxOutputBytes    int64                        `json:"max_output_bytes"`
	ContextProfileRef *flow.Ref                    `json:"context_profile_ref,omitempty"`
	// LiveOutput opens this program's stdout and stderr to a reader of the
	// Run while it works: the newest bytes of each stream, beside the Run,
	// never a transcript and never its result. It is the author's decision
	// for their own program and is sealed with the Run (state 43).
	LiveOutput bool `json:"live_output,omitempty"`
	// OutputLimitBytes is how much the program may print to each of stdout
	// and stderr before it is stopped for it. Absent keeps 64 KiB.
	OutputLimitBytes int64 `json:"output_limit_bytes,omitempty"`
}

// DefaultProgramOutputBytes is the per-stream limit of a program that names
// none; MaxProgramOutputBytes is the most one may name.
const (
	DefaultProgramOutputBytes = 64 << 10
	MaxProgramOutputBytes     = 16 << 20
)

// programOutputLimit is the per-stream limit a program runs under.
func programOutputLimit(config ExecutorConfig) int64 {
	if config.OutputLimitBytes == 0 {
		return DefaultProgramOutputBytes
	}
	return config.OutputLimitBytes
}

// EnvironmentSource is exactly one place a value is read from: the caller's
// own environment, a whole file, or one key of a file written as NAME=value
// lines. The grammar of that third form is deliberately small — the first
// line whose name matches, its value taken verbatim to the end of the line —
// because guessing at quoting rules would hand a program a password with a
// quote in it and call that success.
type EnvironmentSource struct {
	Env    string `json:"env,omitempty"`
	File   string `json:"file,omitempty"`
	DotEnv string `json:"dotenv,omitempty"`
	Key    string `json:"key,omitempty"`
}

type PinnedExecutor struct {
	Config           ExecutorConfig           `json:"config"`
	ExecutableDigest string                   `json:"executable_digest"`
	Files            map[string]local.BlobRef `json:"files"`
	ContextProfile   *ContextProfile          `json:"context_profile,omitempty"`
}
type Configuration struct {
	SchemaVersion    string                                `json:"schema_version"`
	SemanticsProfile string                                `json:"semantics_profile"`
	TrustProfile     string                                `json:"trust_profile"`
	StateRoot        string                                `json:"state_root"`
	ArtifactRoot     string                                `json:"artifact_root"`
	WorkspaceRoot    string                                `json:"workspace_root"`
	RegistryFile     string                                `json:"registry_file"`
	Executors        map[string]ExecutorConfig             `json:"executors"`
	InputValues      map[string]map[string]json.RawMessage `json:"input_values,omitempty"`
}
type ProjectConfig struct {
	SchemaVersion          string              `json:"schema_version"`
	ID                     string              `json:"id"`
	InstalledPackages      []flow.Ref          `json:"installed_packages"`
	DefaultPolicyRef       flow.Ref            `json:"default_policy_ref"`
	AdapterBindings        map[string]flow.Ref `json:"adapter_bindings"`
	ConfigurationSchemaRef flow.Ref            `json:"configuration_schema_ref"`
	Configuration          Configuration       `json:"configuration"`
	SecretRefs             map[string]string   `json:"secret_refs"`
}
type Installation struct {
	SchemaVersion      string `json:"schema_version"`
	ID                 string `json:"id"`
	ProjectRoot        string `json:"project_root"`
	OwnerUID           int    `json:"owner_uid"`
	CreatedAt          string `json:"created_at"`
	TelemetryCursorKey string `json:"telemetry_cursor_key"`
}
type Brief struct {
	SchemaVersion      string        `json:"schema_version"`
	ID                 string        `json:"id"`
	Subject            string        `json:"subject"`
	DesiredOutcome     string        `json:"desired_outcome"`
	InScope            []string      `json:"in_scope"`
	OutOfScope         []string      `json:"out_of_scope"`
	CompletionCriteria []string      `json:"completion_criteria"`
	SourceRefs         []ArtifactRef `json:"source_refs"`
	Assumptions        []string      `json:"assumptions"`
	Confirmation       string        `json:"confirmation"`
}

type Stop struct {
	ID         string       `json:"id"`
	Generation int64        `json:"generation"`
	Epoch      int64        `json:"control_epoch"`
	Kind       string       `json:"kind"`
	Reason     string       `json:"reason"`
	Actor      string       `json:"actor_id"`
	Status     string       `json:"status"`
	Created    Observation  `json:"created"`
	Released   *Observation `json:"released,omitempty"`
	// Empty scope fields preserve a legacy Run-wide stop. Invocation-scoped
	// stops are admitted only by the invocation state contract.
	Scope   string `json:"scope,omitempty"`
	ScopeID string `json:"scope_id,omitempty"`
}
type Activation struct {
	ID           string       `json:"id"`
	StageID      string       `json:"stage_id"`
	InvocationID string       `json:"workflow_invocation_id"`
	Kind         string       `json:"kind"`
	Status       string       `json:"status"`
	StepID       string       `json:"step_instance_id,omitempty"`
	Created      Observation  `json:"created"`
	Settled      *Observation `json:"settled,omitempty"`
	// Repeat owns only the bounded loop's current progress. Previous body
	// invocations and decisions remain separately identified in the journal.
	Owner  *OwnerAttemptProgress `json:"owner_attempt,omitempty"`
	Repeat *RepeatProgress       `json:"repeat,omitempty"`
	// Parallel owns only the fan-out's current progress. Every branch remains
	// a separately identified invocation and every decision stays in the journal.
	Parallel *ParallelProgress `json:"parallel,omitempty"`
	// Wait owns the registration this activation holds and its one resolution.
	Wait *WaitProgress `json:"wait,omitempty"`
}
type Step struct {
	ID           string                 `json:"id"`
	ActivationID string                 `json:"stage_activation_id"`
	Ref          flow.Ref               `json:"definition_ref"`
	Status       string                 `json:"status"`
	Verdict      string                 `json:"verdict,omitempty"`
	AttemptIDs   []string               `json:"attempt_ids"`
	Outputs      map[string]ArtifactRef `json:"outputs"`
	Created      Observation            `json:"created"`
	Settled      *Observation           `json:"settled,omitempty"`
}
type Result struct {
	SchemaVersion     string                 `json:"schema_version"`
	RunID             string                 `json:"run_id"`
	StepInstanceID    string                 `json:"step_instance_id"`
	AttemptID         string                 `json:"attempt_id"`
	EnvelopeDigest    string                 `json:"envelope_digest"`
	Verdict           string                 `json:"verdict"`
	Outputs           map[string]ArtifactRef `json:"outputs"`
	EvidenceRefs      []any                  `json:"evidence_refs"`
	EffectReceiptRefs []any                  `json:"effect_receipt_refs"`
	Summary           string                 `json:"summary"`
}
type LocalPort struct {
	Ref  ArtifactRef `json:"ref"`
	Path string      `json:"path"`
}
type ContextManifest struct {
	SchemaVersion string                `json:"schema_version"`
	Inputs        map[string]LocalPort  `json:"inputs"`
	Outputs       map[string]OutputSlot `json:"outputs"`
	Dependencies  []flow.Ref            `json:"dependencies"`
	Manifest      *LocalPort            `json:"manifest,omitempty"`
	Rendering     *LocalPort            `json:"rendering,omitempty"`
	Sources       []LocalPort           `json:"sources,omitempty"`
}
type OutputSlot struct {
	ArtifactID string `json:"artifact_id"`
	Revision   int64  `json:"revision"`
	Path       string `json:"path"`
}

// ObligationResolution is the owner's statement about an obligation whose
// outcome the authority could not establish. Recovery preserves that
// uncertainty and keeps the slot it holds; nothing but this statement removes
// it, and it removes it by being told what happened, never by guessing.
type ObligationResolution struct {
	Outcome  string      `json:"outcome"`
	Reason   string      `json:"reason"`
	Actor    string      `json:"actor"`
	Observed Observation `json:"observed"`
}

type Attempt struct {
	ID                string                 `json:"id"`
	StepID            string                 `json:"step_instance_id"`
	ActivationID      string                 `json:"stage_activation_id"`
	Status            string                 `json:"status"`
	AdmissionID       string                 `json:"execution_admission_id"`
	ReservationID     string                 `json:"budget_reservation_id"`
	AdmittedVersion   int64                  `json:"admitted_run_version"`
	ControlEpoch      int64                  `json:"control_epoch"`
	Envelope          json.RawMessage        `json:"envelope"`
	EnvelopeDigest    string                 `json:"envelope_digest"`
	TokenHash         string                 `json:"token_hash"`
	Workspace         string                 `json:"workspace"`
	Context           ContextManifest        `json:"context"`
	Admitted          Observation            `json:"admitted"`
	Deadline          Observation            `json:"deadline"`
	DispatchDeadline  Observation            `json:"dispatch_deadline"`
	Dispatch          *Observation           `json:"dispatch,omitempty"`
	Started           *Observation           `json:"started,omitempty"`
	CandidateAt       *Observation           `json:"candidate_at,omitempty"`
	ExecutorEnd       *Observation           `json:"executor_end,omitempty"`
	Settled           *Observation           `json:"settled,omitempty"`
	Process           *local.ProcessIdentity `json:"process,omitempty"`
	ProcessOutcome    *local.ProcessOutcome  `json:"process_outcome,omitempty"`
	Candidate         json.RawMessage        `json:"candidate,omitempty"`
	CandidateConflict bool                   `json:"candidate_conflict"`
	Accepted          *Result                `json:"accepted,omitempty"`
	// ReportedCosts is absent when nobody named a cost. An explicit zero is a
	// ReportedCost with amount "0"; those two facts must not collapse.
	ReportedCosts []ReportedCost `json:"reported_costs,omitempty"`
	// Session is present only for an assisted attempt. It names the host that
	// holds the work, so a Run never claims a dispatch nobody is answering for.
	Session *SessionHandoff `json:"session,omitempty"`
	// ModelProfileReport is what the host said it did with a declared model
	// profile. Present only when the step declared one, because only then is
	// the host required to answer. It is the host's statement about itself and
	// nothing more: this authority holds no channel to a session that existed
	// before the Run and cannot observe what it ran on.
	ModelProfileReport *ModelProfileReport `json:"model_profile_report,omitempty"`
	// QuestionReport is what the host said about the questions its step
	// answered during this attempt. Present on every accepted report in a Run
	// sealed at 41; an empty list is the host saying there were none.
	QuestionReport      *QuestionReport `json:"question_report,omitempty"`
	RecoveredTestReport *ArtifactRef    `json:"recovered_test_report,omitempty"`
	TestPlacement       *TestPlacement  `json:"test_placement,omitempty"`
}

// ModelProfileReport records one of three answers a host gives about a
// declared profile. `honoured` names the model it used; `unavailable` says the
// platform does not let it choose; `declined` says it chose otherwise and why.
// Nothing here is verified, and no answer of this engine calls it a confirmed
// selection.
type ModelProfileReport struct {
	SchemaVersion string `json:"schema_version"`
	// Requested is copied from the sealed plan at intake, so the report says
	// what it was answering even after the plan is read from somewhere else.
	Requested string `json:"requested"`
	Outcome   string `json:"outcome"`
	// Named is the model the host says it used. Required with `honoured`,
	// refused otherwise: a host that could not choose has no model to name.
	Named string `json:"named,omitempty"`
	// Reason is required with `unavailable` and `declined`. An answer that
	// says only "no" tells the step's author nothing they can act on.
	Reason   string      `json:"reason,omitempty"`
	Reported Observation `json:"reported"`
}

// ModelProfileTranslation is what a project decided one declared profile name
// means for one host, plus which of its two sources said so. The values are
// opaque: this authority checks their shape, seals them and hands them to the
// host, and reads no meaning from them -- choosing a model remains something
// it cannot do and does not claim.
type ModelProfileTranslation struct {
	Values map[string]string `json:"values"`
	Source string            `json:"source"`
}

// ModelProfileTranslationSources are the two places a translation can come
// from: the package the team shares, or this one machine.
var ModelProfileTranslationSources = []string{"project_default", "local"}

// ModelProfileReportVersion is the record, not the session contract: the
// report is stored, so it carries its own version like every other stored fact.
const ModelProfileReportVersion = "model-profile-report/1"

// ModelProfileOutcomes are the three answers, in the order a reader meets them:
// it worked, the platform could not, the host chose otherwise.
var ModelProfileOutcomes = []string{"honoured", "unavailable", "declined"}

type Diagnostic struct {
	ID            string      `json:"id"`
	RunID         string      `json:"run_id"`
	AttemptID     string      `json:"attempt_id,omitempty"`
	ActivationID  string      `json:"stage_activation_id,omitempty"`
	Origin        string      `json:"origin"`
	Severity      string      `json:"severity"`
	Code          string      `json:"code"`
	Category      string      `json:"category"`
	Phase         string      `json:"phase"`
	Message       string      `json:"message"`
	Observed      Observation `json:"observed"`
	PublicationID string      `json:"publication_id,omitempty"`
	CauseRefs     []string    `json:"cause_refs"`
}
type Publication struct {
	ID        string          `json:"id"`
	AttemptID string          `json:"attempt_id"`
	StepID    string          `json:"step_instance_id"`
	Hook      string          `json:"hook"`
	Kind      string          `json:"kind"`
	Version   int64           `json:"state_version"`
	EventKey  string          `json:"event_key,omitempty"`
	Value     json.RawMessage `json:"value"`
	Digest    string          `json:"digest"`
	Received  Observation     `json:"received"`
	Actor     string          `json:"actor_id"`
}

const ArtifactPublicationVersion = "artifact-publication/1"

const (
	ArtifactManifestVersion = "artifact-manifest/1"
	ArtifactClosureVersion  = "artifact-closure/1"
)

// ArtifactPublication is the accepted logical item, distinct from both the
// mutable candidate path and the producer's eventual final StepResult.
type ArtifactPublication struct {
	SchemaVersion        string        `json:"schema_version"`
	ID                   string        `json:"id"`
	AttemptID            string        `json:"attempt_id"`
	StepID               string        `json:"step_instance_id"`
	Hook                 string        `json:"hook"`
	ItemKey              string        `json:"item_key"`
	Artifact             ArtifactRef   `json:"artifact_ref"`
	Format               string        `json:"format"`
	SchemaRef            flow.Ref      `json:"schema_ref"`
	MediaType            string        `json:"media_type"`
	SizeBytes            int64         `json:"size_bytes"`
	ContentCheckEvidence []EvidenceRef `json:"content_check_evidence"`
	Classification       string        `json:"classification"`
	Consumption          string        `json:"consumption"`
	AcceptedSequence     int64         `json:"accepted_sequence"`
	Accepted             Observation   `json:"accepted"`
	Actor                string        `json:"actor_id"`
}

// PendingArtifactPublication holds authority-sealed bytes while the declared
// readiness checks decide whether they may become a visible publication.
// It is deliberately distinct from ArtifactPublication: subscribers never
// receive a candidate whose checks have not passed.
type PendingArtifactPublication struct {
	ID           string      `json:"id"`
	CommandID    string      `json:"command_id"`
	AttemptID    string      `json:"attempt_id"`
	StepID       string      `json:"step_instance_id"`
	ActivationID string      `json:"stage_activation_id"`
	Hook         string      `json:"hook"`
	ItemKey      string      `json:"item_key"`
	Artifact     ArtifactRef `json:"artifact_ref"`
	Format       string      `json:"format"`
	SchemaRef    flow.Ref    `json:"schema_ref"`
	MediaType    string      `json:"media_type"`
	SizeBytes    int64       `json:"size_bytes"`
	CheckIDs     []string    `json:"check_execution_ids"`
	Created      Observation `json:"created"`
}

// ArtifactManifest is the authority-sealed exact cut of one keyed-many hook.
// Items retain their full accepted PublicationRecords, not just content hashes.
type ArtifactManifest struct {
	SchemaVersion string                `json:"schema_version"`
	RunID         string                `json:"run_id"`
	StepID        string                `json:"step_instance_id"`
	Hook          string                `json:"hook"`
	ItemCount     int64                 `json:"item_count"`
	CutSequence   int64                 `json:"cut_sequence"`
	Items         []ArtifactPublication `json:"items"`
}

// ArtifactClosure is the durable acceptance of one exact manifest. The
// manifest bytes live in artifact storage; ItemKeys and the cut keep the state
// invariant checkable without filesystem I/O.
type ArtifactClosure struct {
	SchemaVersion    string      `json:"schema_version"`
	ID               string      `json:"id"`
	AttemptID        string      `json:"attempt_id"`
	StepID           string      `json:"step_instance_id"`
	Hook             string      `json:"hook"`
	ItemKeys         []string    `json:"item_keys"`
	Manifest         ArtifactRef `json:"manifest_ref"`
	ItemCount        int64       `json:"item_count"`
	CutSequence      int64       `json:"cut_sequence"`
	AcceptedSequence int64       `json:"accepted_sequence"`
	Accepted         Observation `json:"accepted"`
	Actor            string      `json:"actor_id"`
}
type PublishCommand struct {
	SchemaVersion        string          `json:"schema_version"`
	CommandID            string          `json:"command_id"`
	RunID                string          `json:"run_id"`
	StepID               string          `json:"step_instance_id"`
	AttemptID            string          `json:"attempt_id"`
	EnvelopeDigest       string          `json:"envelope_digest"`
	Hook                 string          `json:"hook"`
	Kind                 string          `json:"kind"`
	ExpectedStateVersion *int64          `json:"expected_state_version,omitempty"`
	EventKey             string          `json:"event_key,omitempty"`
	Value                json.RawMessage `json:"value,omitempty"`
	ItemKey              string          `json:"item_key,omitempty"`
	CandidatePath        string          `json:"candidate_path,omitempty"`
	ExpectedDigest       string          `json:"expected_digest,omitempty"`
	ExpectedSizeBytes    *int64          `json:"expected_size_bytes,omitempty"`
	ItemKeys             []string        `json:"item_keys,omitempty"`
}
type Run struct {
	SchemaMigration        *SchemaMigrationBinding   `json:"schema_migration,omitempty"`
	QueueRequestBytes      []byte                    `json:"queue_request_bytes,omitempty"`
	QueueTask              *QueueTaskBinding         `json:"queue_task,omitempty"`
	SchemaVersion          string                    `json:"schema_version"`
	ID                     string                    `json:"id"`
	AuthorityID            string                    `json:"authority_id"`
	ProjectID              string                    `json:"project_id"`
	ProjectTitle           string                    `json:"project_title,omitempty"`
	Profile                string                    `json:"semantics_profile"`
	TrustProfile           string                    `json:"trust_profile"`
	InteractionMode        string                    `json:"interaction_mode"`
	ExecutionMode          string                    `json:"execution_mode"`
	CapacityProfile        string                    `json:"capacity_profile"`
	Status                 string                    `json:"status"`
	Outcome                *string                   `json:"outcome"`
	RootInvocationID       string                    `json:"root_workflow_invocation_id"`
	WorkflowRef            flow.Ref                  `json:"workflow_ref"`
	Workflow               json.RawMessage           `json:"workflow"`
	Definitions            []PinnedDefinition        `json:"definitions"`
	ContextResources       []PinnedResource          `json:"context_resources,omitempty"`
	Executors              map[string]PinnedExecutor `json:"executors"`
	EffectiveConfiguration *EffectiveConfiguration   `json:"effective_configuration,omitempty"`
	// WorkflowConfigurations pins configuration for the transitive workflow
	// closure by exact workflow digest; call entry never reads live settings.
	WorkflowConfigurations map[string]*EffectiveConfiguration `json:"workflow_configurations,omitempty"`
	// Fork records the immutable source of a semantic rework. It names a
	// separate Run rather than changing the source Run's history in place.
	Fork            *ForkProvenance        `json:"fork,omitempty"`
	Recovery        *RecoveryProvenance    `json:"recovery,omitempty"`
	Brief           ArtifactRef            `json:"brief_ref"`
	LockRef         flow.Ref               `json:"package_lock_ref"`
	Inputs          map[string]ArtifactRef `json:"input_artifacts"`
	Outputs         map[string]ArtifactRef `json:"output_artifacts"`
	DecisionCatalog *DecisionCatalog       `json:"decision_catalog,omitempty"`
	DecisionSheet   *DecisionSheet         `json:"decision_sheet,omitempty"`
	DecisionLedger  []DecisionRecord       `json:"decision_ledger,omitempty"`
	PendingDecision *DecisionRequest       `json:"pending_decision,omitempty"`
	Ready           []string               `json:"ready_stages"`
	// Invocations owns the scoped frontiers in core-state/2 and core-state/3.
	// Ready is legacy state only and is omitted from their JSON by MarshalJSON.
	Invocations       map[string]*Invocation     `json:"invocations,omitempty"`
	Active            []string                   `json:"active_attempt_ids"`
	Activations       map[string]*Activation     `json:"activations"`
	Steps             map[string]*Step           `json:"steps"`
	Attempts          map[string]*Attempt        `json:"attempts"`
	CheckExecutions   map[string]*CheckExecution `json:"check_executions,omitempty"`
	ActiveCheckID     string                     `json:"active_check_execution_id,omitempty"`
	PendingAcceptance *PendingAcceptance         `json:"pending_acceptance,omitempty"`
	// A run written before recorded waivers carries neither field, which
	// honestly means nothing was waived rather than an unknown quality.
	Waivers       []Waiver `json:"waivers,omitempty"`
	WaiverApplied bool     `json:"waiver_applied,omitempty"`
	// Waits are the durable promises this Run has made about signals it will
	// accept. Inbox is what actually arrived, including what was refused: a
	// delivery nobody used is evidence, not litter.
	Waits map[string]*WaitRegistration `json:"wait_registrations,omitempty"`
	Inbox []InboxEvent                 `json:"inbox,omitempty"`
	// Guards are the live rules this Run was registered with: whether a scope
	// may start, and whether it must stop. They read only facts this Run
	// already holds, and each carries the observations it was decided on.
	Guards                     map[string]*GuardRegistration       `json:"guards,omitempty"`
	Stops                      []Stop                              `json:"stops"`
	ControlEpoch               int64                               `json:"control_epoch"`
	ControlTransitions         int64                               `json:"control_transitions"`
	HasUnresolvedEffects       bool                                `json:"has_unresolved_effects"`
	CancelRequested            bool                                `json:"cancel_requested"`
	ResumeRequired             bool                                `json:"resume_required"`
	Publications               []Publication                       `json:"publications"`
	ArtifactPublications       []ArtifactPublication               `json:"artifact_publications,omitempty"`
	PendingArtifactPublication *PendingArtifactPublication         `json:"pending_artifact_publication,omitempty"`
	ArtifactClosures           []ArtifactClosure                   `json:"artifact_closures,omitempty"`
	PublicationSubscriptions   map[string]*PublicationSubscription `json:"publication_subscriptions,omitempty"`
	PublicationAssignments     []PublicationAssignment             `json:"publication_assignments,omitempty"`
	ActionIntents              map[string]ActionIntentRecord       `json:"action_intents,omitempty"`
	ActionAdmissions           map[string]ActionAdmission          `json:"action_admissions,omitempty"`
	ActionDeliveries           map[string]ActionDelivery           `json:"action_deliveries,omitempty"`
	Diagnostics                []Diagnostic                        `json:"diagnostics"`
	Created                    Observation                         `json:"created"`
	LastObserved               Observation                         `json:"last_observed"`
	Settled                    *Observation                        `json:"settled,omitempty"`
	CoreBuild                  string                              `json:"core_build"`
	Gaps                       []TimingGap                         `json:"gaps"`
	Transitions                []StateChange                       `json:"transitions"`
	// ModelProfileTranslations is what the project said each declared profile
	// name means for the host this Run was started with, sealed at its start.
	// A machine-local edit made afterwards is visibly not part of this Run.
	ModelProfileTranslations map[string]ModelProfileTranslation `json:"model_profile_translations,omitempty"`
	// StageResources names, for each stage of the root workflow, the exclusive
	// resources its attempts hold -- and every attempt inside a call it makes.
	// ResourceLimits is how many attempts of the whole authority may hold each
	// at once, as this Run was started with. Both are the project's words; the
	// engine reads no meaning into the names.
	StageResources map[string][]string `json:"stage_resources,omitempty"`
	ResourceLimits map[string]int64    `json:"resource_limits,omitempty"`
	TestOffload    *TestOffload        `json:"test_offload,omitempty"`
	// TransitionsPartial reports that a read stopped at maxRecordedTransitions
	// with history still unread. It never leaves this process: it describes one
	// read, not the Run, and a reader that treated the two as the same said a
	// recorded interval was never recorded at all.
	TransitionsPartial bool `json:"-"`
}

// ForkProvenance names only the exact source cut and the artifacts explicitly
// carried into a new Run. It never transports approvals, worker state or an
// assertion that an earlier external effect is safe to repeat.
type ForkProvenance struct {
	SchemaVersion    string        `json:"schema_version"`
	SourceRunID      string        `json:"source_run_id"`
	SourceRunVersion int64         `json:"source_run_version"`
	CommandID        string        `json:"command_id"`
	Reason           string        `json:"reason"`
	ReuseRefs        []ArtifactRef `json:"reuse_refs"`
}
type TimingGap struct {
	From   Observation `json:"from"`
	To     Observation `json:"to"`
	Reason string      `json:"reason"`
}
type StateChange struct {
	Kind string      `json:"kind"`
	ID   string      `json:"id"`
	From string      `json:"from"`
	To   string      `json:"to"`
	At   Observation `json:"at"`
}

func (r Run) terminal() bool {
	return r.Status == "completed" || r.Status == "failed" || r.Status == "cancelled"
}
func (r Run) restricted() bool {
	for _, s := range r.Stops {
		if s.Status == "active" {
			return true
		}
	}
	return false
}
func (r Run) admissionsBlocked() bool { return r.restricted() || r.ResumeRequired }
func (r Run) registry() flow.Registry {
	reg := make(flow.Registry, len(r.Definitions))
	for _, d := range r.Definitions {
		reg[d.Ref] = d.Bytes
	}
	return reg
}

// planCache keeps compiled plans. Compiling parses the workflow, resolves every
// pinned definition and validates their schemas — work that a command must not
// repeat, least of all inside a transaction. Every input is immutable pinned
// state, so the same key names the same plan, and a compiled plan is read-only
// and shared between goroutines.
var planCache = struct {
	sync.Mutex
	entries map[string]*flow.Plan
}{entries: map[string]*flow.Plan{}}

// maxCachedPlans bounds the cache. Eviction is a deliberate reset: a plan is
// cheap to recompile and one process runs few distinct workflows.
const maxCachedPlans = 64

// planCompilations counts actual compilations. A test reads it to prove that
// driving a Run compiles its workflow once, not once per command.
var planCompilations atomic.Int64

func compiledPlan(key string, compile func() (*flow.Plan, error)) (*flow.Plan, error) {
	planCache.Lock()
	cached, found := planCache.entries[key]
	planCache.Unlock()
	if found {
		return cached, nil
	}
	planCompilations.Add(1)

	p, err := compile()
	if err != nil {
		return nil, err
	}
	planCache.Lock()
	if len(planCache.entries) >= maxCachedPlans {
		clear(planCache.entries)
	}
	planCache.entries[key] = p
	planCache.Unlock()
	return p, nil
}

// planKey names everything a compile reads: the workflow bytes, the semantics
// it is compiled under and the exact pinned definitions and context resources.
func (r Run) planKey() string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|%s|", r.SchemaVersion, r.Profile, rawDigest(r.Workflow))
	// The same pinned set is the same plan whatever order it was recorded in.
	pins := make([]string, 0, len(r.Definitions)+len(r.ContextResources))
	for _, d := range r.Definitions {
		pins = append(pins, "d:"+d.Ref.ID+"@"+d.Ref.Version+":"+d.Ref.Digest)
	}
	for _, resource := range r.ContextResources {
		pins = append(pins, "r:"+resource.Ref.ID+"@"+resource.Ref.Version+":"+resource.Ref.Digest+":"+resource.RawDigest+":"+resource.ByteEncoding+":"+resource.MediaType)
	}
	slices.Sort(pins)
	for _, pin := range pins {
		fmt.Fprintf(h, "%s|", pin)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (r Run) plan() (*flow.Plan, error) {
	if !supportedRun(r) {
		return nil, faultf("incompatible_run", "unsupported state/semantics profile")
	}
	if isContextState(r.SchemaVersion) {
		if err := contextPinnedInvariant(r); err != nil {
			return nil, err
		}
	}
	p, err := compiledPlan(r.planKey(), func() (*flow.Plan, error) {
		if isContextState(r.SchemaVersion) {
			resources, resourceErr := resourcesFromPins(r.ContextResources)
			if resourceErr != nil {
				return nil, resourceErr
			}
			return flow.CompilePinned(r.Workflow, r.registry(), r.Profile, resources)
		}
		return flow.CompilePinned(r.Workflow, r.registry(), r.Profile, nil)
	})
	if err != nil {
		return nil, err
	}
	if requiresRepeatState(p) && !isRepeatState(r.SchemaVersion) {
		return nil, faultf("incompatible_run", "repeat closure requires core-state/3")
	}
	if requiresPublicationNewOnlyState(p) && !isPublicationNewOnlyState(r.SchemaVersion) {
		return nil, faultf("incompatible_run", "new-only publication source requires core-state/16")
	}
	if requiresPublicationFailureState(p) && !isPublicationFailureState(r.SchemaVersion) {
		return nil, faultf("incompatible_run", "terminal-failure publication source requires core-state/17")
	}
	return p, nil
}

type RunView struct {
	SchemaVersion string      `json:"schema_version"`
	RunVersion    int64       `json:"run_version"`
	EventSequence int64       `json:"event_sequence"`
	Cut           int64       `json:"cut"`
	AsOf          Observation `json:"as_of"`
	DriverLive    bool        `json:"driver_live"`
	Run           Run         `json:"run"`
	Timing        TimingTree  `json:"timing"`
	// Failure names what stopped a failed, cancelled or uncertain Run, derived
	// from its diagnostics at read time; a completed or running Run carries none.
	Failure *RunFailure `json:"failure,omitempty"`
	// Checkpoint is the Run's last accepted checkpoint, derived at read time
	// from its accepted results and the plans naming which output is one.
	Checkpoint *CheckpointRef `json:"checkpoint,omitempty"`
	// StepEffects is what each step declared it may change, read from the
	// sealed definitions this view strips. It is for the text summary; the
	// JSON forms of a read are fixed by the Run's state, and next 42 carries
	// the same list.
	StepEffects []StepEffect `json:"-"`
}

// RunFailure is the one diagnostic a reader of a stopped Run needs first: the
// reason lived only somewhere in diagnostics[], with outcome null beside it.
type RunFailure struct {
	Code           string `json:"code"`
	DiagnosticID   string `json:"diagnostic_id"`
	AttemptID      string `json:"attempt_id,omitempty"`
	StepInstanceID string `json:"step_instance_id,omitempty"`
}

// runFailure picks the diagnostic that stopped a Run: the last error the
// engine recorded, which is the settlement or cancellation that ended it. An
// uncertain Run is stopped too, waiting for the owner, and the reader needs
// its reason as much: run next offers run.resolve without saying why.
func runFailure(r Run) *RunFailure {
	if r.Status != "failed" && r.Status != "cancelled" && r.Status != "uncertain" {
		return nil
	}
	for index := len(r.Diagnostics) - 1; index >= 0; index-- {
		d := r.Diagnostics[index]
		if d.Severity != "error" {
			continue
		}
		failure := &RunFailure{Code: d.Code, DiagnosticID: d.ID, AttemptID: d.AttemptID}
		if attempt := r.Attempts[d.AttemptID]; attempt != nil {
			failure.StepInstanceID = attempt.StepID
		}
		return failure
	}
	return nil
}
