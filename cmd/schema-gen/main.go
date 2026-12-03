// schema-gen is a development tool, never part of the execution path. It emits
// closed JSON DTO shapes plus explicit profile discriminators. Semantic authority,
// graph and payload-schema checks remain in their production handlers.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path"
	"reflect"
	"sort"
	"strings"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/local"
	"github.com/stenhigh/prifly/internal/projectwire"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

type generator struct {
	defs                  map[string]any
	core                  bool
	invocations           bool
	repeats               bool
	contexts              bool
	sessions              bool
	waivers               bool
	parallel              bool
	maps                  bool
	waits                 bool
	guards                bool
	reportedCosts         bool
	artifacts             bool
	closures              bool
	subscriptions         bool
	publicationChecks     bool
	publicationNewOnly    bool
	publicationFailure    bool
	actionIntents         bool
	actionAdmissions      bool
	actionGrantAdmissions bool
	actionDeliveries      bool
	forks                 bool
	workspaces            bool
	workspaceTrees        bool
	decisionState         bool
	neutralStart          bool
	timedSessions         bool
	routedSessions        bool
	effectsSessions       bool
	materializedSessions  bool
	stageWork             bool
	environmentSources    bool
	programEnvironment    bool
	modelProfiles         bool
	profileTranslations   bool
	projectTitles         bool
	runFinish             bool
	externalWrite         bool
	continuation          bool
	nextHandoff           bool
	awaitingHost          bool
	questions             bool
	resources             bool
	liveOutput            bool
	taskQueue             bool
	recovery              bool
}

func (g *generator) schema(t reflect.Type) map[string]any {
	if t == reflect.TypeFor[json.RawMessage]() {
		return map[string]any{}
	}
	if t == reflect.TypeFor[json.Number]() {
		return map[string]any{"type": "number"}
	}
	if t.Kind() == reflect.Pointer {
		return nullable(g.schema(t.Elem()))
	}
	switch t.Kind() {
	case reflect.Struct:
		name := path.Base(t.PkgPath()) + "_" + t.Name()
		if _, exists := g.defs[name]; !exists {
			g.defs[name] = map[string]any{}
			properties := map[string]any{}
			required := []string{}
			var fields func(reflect.Type)
			fields = func(t reflect.Type) {
				for i := 0; i < t.NumField(); i++ {
					field := t.Field(i)
					if t == reflect.TypeFor[prifly.Run]() && field.Name == "SchemaMigration" {
						continue
					}
					if (t == reflect.TypeFor[projectwire.LaunchSummary]() || t == reflect.TypeFor[projectwire.StartResult]()) && (field.Name == "SchemaMigrationID" || field.Name == "SchemaMigrationChoice") {
						continue
					}
					if field.PkgPath != "" {
						continue
					}
					if ownedNamingField(t, field.Name) || worktreeNamingField(t, field.Name) || t == reflect.TypeFor[projectwire.LaunchSummary]() && field.Name == "Composition" {
						continue
					}
					// Skip before recursion: removing the property afterwards would
					// still add new unreachable definitions to the immutable F1 bundle.
					if !g.core && field.Name == "EffectiveConfiguration" && (t == reflect.TypeFor[prifly.Run]() || t == reflect.TypeFor[prifly.Preview]()) {
						continue
					}
					if !g.core && t == reflect.TypeFor[prifly.Diagnostic]() && field.Name == "ActivationID" {
						continue
					}
					if !g.invocations && invocationField(t, field.Name) || g.invocations && t == reflect.TypeFor[prifly.Run]() && field.Name == "Ready" {
						continue
					}
					if !g.repeats && repeatField(t, field.Name) {
						continue
					}
					if !g.contexts && contextField(t, field.Name) {
						continue
					}
					if !g.sessions && sessionField(t, field.Name) {
						continue
					}
					if !g.waivers && waiverField(t, field.Name) {
						continue
					}
					if !g.parallel && !g.maps && parallelField(t, field.Name) {
						continue
					}
					if !g.maps && !g.waits && mapField(t, field.Name) {
						continue
					}
					if !g.waits && waitField(t, field.Name) {
						continue
					}
					if !g.guards && guardField(t, field.Name) {
						continue
					}
					if !g.reportedCosts && reportedCostField(t, field.Name) {
						continue
					}
					if !g.artifacts && artifactPublicationField(t, field.Name) {
						continue
					}
					if !g.closures && artifactClosureField(t, field.Name) {
						continue
					}
					if !g.subscriptions && publicationSubscriptionField(t, field.Name) {
						continue
					}
					if !g.publicationChecks && publicationChecksField(t, field.Name) {
						continue
					}
					if !g.publicationNewOnly && !g.publicationFailure && publicationNewOnlyField(t, field.Name) {
						continue
					}
					if !g.actionIntents && actionIntentField(t, field.Name) {
						continue
					}
					if !g.actionAdmissions && actionAdmissionField(t, field.Name) {
						continue
					}
					if !g.actionDeliveries && actionDeliveryField(t, field.Name) {
						continue
					}
					if !g.forks && forkField(t, field.Name) {
						continue
					}
					if !g.workspaces && workspaceField(t, field.Name) {
						continue
					}
					if !g.workspaceTrees && workspaceTreeField(t, field.Name) {
						continue
					}
					if !g.decisionState && decisionStateField(t, field.Name) {
						continue
					}
					if !g.timedSessions && timedSessionField(t, field.Name) {
						continue
					}
					if !g.routedSessions && routedSessionField(t, field.Name) {
						continue
					}
					if !g.effectsSessions && effectsSessionField(t, field.Name) {
						continue
					}
					if !g.materializedSessions && materializedSessionField(t, field.Name) {
						continue
					}
					if !g.stageWork && stageWorkField(t, field.Name) {
						continue
					}
					if !g.environmentSources && environmentSourceField(t, field.Name) {
						continue
					}
					if !g.profileTranslations && profileTranslationField(t, field.Name) {
						continue
					}
					if !g.projectTitles && t == reflect.TypeFor[prifly.Run]() && field.Name == "ProjectTitle" {
						continue
					}
					if !g.recovery && t == reflect.TypeFor[prifly.Run]() && field.Name == "Recovery" {
						continue
					}
					if !g.modelProfiles && modelProfileField(t, field.Name) {
						continue
					}
					if !g.programEnvironment && programEnvironmentField(t, field.Name) {
						continue
					}
					if !g.runFinish && runFinishField(t, field.Name) {
						continue
					}
					if !g.externalWrite && externalWriteField(t, field.Name) {
						continue
					}
					if !g.continuation && continuationField(t, field.Name) {
						continue
					}
					if !g.nextHandoff && nextHandoffField(t, field.Name) {
						continue
					}
					if !g.awaitingHost && awaitingHostField(t, field.Name) {
						continue
					}
					if !g.questions && questionField(t, field.Name) {
						continue
					}
					if !g.resources && t == reflect.TypeFor[prifly.Run]() && (field.Name == "StageResources" || field.Name == "ResourceLimits") {
						continue
					}
					if t == reflect.TypeFor[prifly.Run]() && (field.Name == "QueueTask" || field.Name == "QueueRequestBytes") {
						continue
					}
					if !g.liveOutput && t == reflect.TypeFor[prifly.ExecutorConfig]() && (field.Name == "LiveOutput" || field.Name == "OutputLimitBytes") {
						continue
					}
					tag := strings.Split(field.Tag.Get("json"), ",")
					if tag[0] == "-" {
						continue
					}
					if field.Anonymous && tag[0] == "" {
						fields(field.Type)
						continue
					}
					key := tag[0]
					if key == "" {
						key = field.Name
					}
					properties[key] = g.schema(field.Type)
					optional := false
					for _, value := range tag[1:] {
						if value == "omitempty" {
							optional = true
						}
					}
					if !g.routedSessions && routedSessionRequired(t, field.Name) {
						optional = false
					}
					if !g.materializedSessions && materializedSessionRequired(t, field.Name) {
						optional = false
					}
					if !g.continuation && continuationRequired(t, field.Name) {
						optional = false
					}
					if !optional {
						required = append(required, key)
					}
				}
			}
			fields(t)
			sort.Strings(required)
			g.defs[name] = map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
		}
		return map[string]any{"$ref": "#/$defs/" + name}
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer", "minimum": -9007199254740991, "maximum": 9007199254740991}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Map:
		return nullable(map[string]any{"type": "object", "additionalProperties": g.schema(t.Elem())})
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return nullable(map[string]any{"type": "string", "contentEncoding": "base64"})
		}
		return nullable(map[string]any{"type": "array", "items": g.schema(t.Elem())})
	case reflect.Array:
		return map[string]any{"type": "array", "items": g.schema(t.Elem()), "minItems": t.Len(), "maxItems": t.Len()}
	case reflect.Interface:
		return map[string]any{}
	default:
		panic("unsupported JSON DTO type: " + t.String())
	}
}
func nullable(value map[string]any) map[string]any {
	return map[string]any{"anyOf": []any{value, map[string]any{"type": "null"}}}
}
func (g *generator) property(def, field string, value any) {
	g.defs[def].(map[string]any)["properties"].(map[string]any)[field] = value
}

// describe annotates one generated field. A shape says what a value may look
// like, never what it means, and a caller who cannot read the meaning here
// reconstructs it by guessing. The annotation changes no validation.
func (g *generator) describe(def, field, text string) {
	definition, ok := g.defs[def].(map[string]any)
	if !ok {
		return
	}
	properties, ok := definition["properties"].(map[string]any)
	if !ok {
		return
	}
	if value, ok := properties[field].(map[string]any); ok {
		value["description"] = text
	}
}
func enum(values ...string) map[string]any { return map[string]any{"enum": values} }

// profileContracts are the generated contract sets, in the order they were
// introduced. Selecting one generates it and everything before it, which is what
// the chains of ORs used to spell out one profile at a time.
var profileContracts = []struct {
	flag, description string
	enable            func(*generator)
}{
	{"core", "generate core-workflow/1 public contracts", func(g *generator) { g.core = true }},
	{"invocations", "generate core invocation state/read version 2 contracts", func(g *generator) { g.invocations = true }},
	{"repeats", "generate core repeat state/read version 3 contracts", func(g *generator) { g.repeats = true }},
	{"contexts", "generate core context state/read version 4 contracts", func(g *generator) { g.contexts = true }},
	{"sessions", "generate assisted session state/read version 5 contracts", func(g *generator) { g.sessions = true }},
	{"waivers", "generate quality waiver state/read version 6 contracts", func(g *generator) { g.waivers = true }},
	{"parallel", "generate branch fan-out state/read version 7 contracts", func(g *generator) { g.parallel = true }},
	{"map", "generate sealed collection state/read version 8 contracts", func(g *generator) { g.maps = true }},
	{"wait", "generate wait registration state/read version 9 contracts", func(g *generator) { g.waits = true }},
	{"guard", "generate live guard state/read version 10 contracts", func(g *generator) { g.guards = true }},
	{"reported-cost", "generate named reported cost state/read version 11 contracts", func(g *generator) { g.reportedCosts = true }},
	{"artifact-publication", "generate early artifact publication state/read version 12 contracts", func(g *generator) { g.artifacts = true }},
	{"artifact-closure", "generate artifact closure state/read version 13 contracts", func(g *generator) { g.closures = true }},
	{"publication-subscription", "generate publication subscription state/read version 14 contracts", func(g *generator) { g.subscriptions = true }},
	{"publication-checks", "generate checked artifact publication state/read version 15 contracts", func(g *generator) { g.publicationChecks = true }},
	{"publication-new-only", "generate new-only publication source state/read version 16 contracts", func(g *generator) { g.publicationNewOnly = true }},
	{"publication-failure", "generate terminal producer-failure interruption state/read version 17 contracts", func(g *generator) { g.publicationFailure = true }},
	{"action-intent", "generate durable ActionIntent proposal state/read version 18 contracts", func(g *generator) { g.actionIntents = true }},
	{"action-admission", "generate durable ActionAdmission state/read version 19 contracts", func(g *generator) { g.actionAdmissions = true }},
	{"action-grant-admission", "generate ActionAdmission exact Grant state/read version 20 contracts", func(g *generator) { g.actionGrantAdmissions = true }},
	{"action-delivery", "generate prepared ActionDelivery state/read version 21 contracts", func(g *generator) { g.actionDeliveries = true }},
	{"fork", "generate linked Run fork state/read version 22 contracts", func(g *generator) { g.forks = true }},
	{"workspace", "generate declared repository workspace state/read version 23 contracts", func(g *generator) { g.workspaces = true }},
	{"workspace-tree", "generate workspace-tree state/read version 24 contracts", func(g *generator) { g.workspaceTrees = true }},
	{"decision-state", "generate decision catalog state/read version 25 contracts", func(g *generator) { g.decisionState = true }},
	{"neutral-start", "generate optional RunBrief state/read version 26 contracts", func(g *generator) { g.neutralStart = true }},
	{"timed-session", "generate assisted timing state/read version 27 contracts", func(g *generator) { g.timedSessions = true }},
	{"routed-session", "generate routed assisted session state/read version 28 contracts", func(g *generator) { g.routedSessions = true }},
	{"effects-session", "generate enforced assisted effects state/read version 29 contracts", func(g *generator) { g.effectsSessions = true }},
	{"materialized-session", "generate materialize-only tree and run failure state/read version 30 contracts", func(g *generator) { g.materializedSessions = true }},
	{"stage-work", "generate named stage work state/read version 31 contracts", func(g *generator) { g.stageWork = true }},
	{"environment-source", "generate declared execution value source state/read version 32 contracts", func(g *generator) { g.environmentSources = true }},
	{"program-environment", "generate named program environment read version 33 contracts", func(g *generator) { g.programEnvironment = true }},
	{"model-profile", "generate declared model profile session contracts", func(g *generator) { g.modelProfiles = true }},
	{"profile-translation", "generate sealed model profile translation state/read version 35 contracts", func(g *generator) { g.profileTranslations = true }},
	{"project-title", "generate sealed Project title state/read version 37 contracts", func(g *generator) { g.projectTitles = true }},
	{"run-finish", "generate named Run finish next version 36 contracts", func(g *generator) { g.runFinish = true }},
	{"recovery", "generate failed-stage recovery state/read version 38 contracts", func(g *generator) { g.recovery = true }},
	{"external-write", "generate declared external write state/read version 39 contracts", func(g *generator) { g.externalWrite = true }},
	{"continuation", "generate declared continuation state/read version 40 contracts", func(g *generator) { g.continuation = true }},
	{"next-handoff", "generate next version 41 handoff contracts", func(g *generator) { g.nextHandoff = true }},
	{"awaiting-host", "generate next version 42 awaiting-host contracts", func(g *generator) { g.awaitingHost = true }},
	{"questions", "generate answered-questions state/read version 41 contracts", func(g *generator) { g.questions = true }},
	{"resources", "generate exclusive-resources state/read version 42 contracts", func(g *generator) { g.resources = true }},
	{"live-output", "generate program live-output state/read version 43 contracts", func(g *generator) { g.liveOutput = true }},
	{"task-queue", "generate queue-bound Run state/read version 44 contracts", func(g *generator) { g.taskQueue = true }},
}

// documentContracts are the author-facing documents, each produced whole by the
// contract package rather than reflected from a Go type.
var documentContracts = []struct {
	flag, description string
	build             func() ([]byte, error)
}{
	{"light", "generate read-only Light contracts", lightSchema},
	{"schema-migration", "generate explicit shared schema migration contracts", schemaMigrationSchema},
	{"launch-schema-migration", "generate saved launch migration choice contracts", launchSchemaMigrationSchema},
	{"epic-orchestration", "generate epic orchestration and launch contracts", epicOrchestrationSchema},
	{"epic-parallelism", "generate epic parallelism command and state contracts", epicParallelismSchema},
	{"project-schema-migration", "generate Project selected migration contracts", projectSchemaMigrationSchema},
	{"project-owned-naming", "generate project-owned naming inputs contracts", projectOwnedNamingSchema},
	{"worktree-naming", "generate opt-in Project worktree naming contracts", worktreeNamingSchema},
	{"workflow-composition", "generate opt-in workflow composition contracts", workflowCompositionSchema},
	{"workflow-composition-points", "generate unified composition and points contracts", workflowCompositionPointsSchema},
	{"storage-budget-status", "generate StorageBudgetStatus", func() ([]byte, error) {
		return storageBudgetSchema("StorageBudgetStatus", "storage-budget-status", reflect.TypeFor[prifly.StorageBudgetStatus]())
	}},
	{"storage-budget-review", "generate StorageBudgetReview", func() ([]byte, error) {
		return storageBudgetSchema("StorageBudgetReview", "storage-budget-review", reflect.TypeFor[prifly.StorageBudgetReview]())
	}},
	{"storage-budget-result", "generate StorageBudgetResult", func() ([]byte, error) {
		return storageBudgetSchema("StorageBudgetResult", "storage-budget-result", reflect.TypeFor[prifly.StorageBudgetResult]())
	}},
	{"authority-storage-budget", "generate AuthorityStorageBudget", func() ([]byte, error) {
		return storageBudgetSchema("AuthorityStorageBudget", "authority-storage-budget", reflect.TypeFor[local.AuthorityStorageBudget]())
	}},
	{"claim-ownership", "generate claim ownership diagnostics", claimOwnershipSchema},
	{"project-task-queue", "generate local task queue ledger", func() ([]byte, error) { return flow.ProtocolSchema("ProjectTaskQueue") }},
	{"project-task-queue-read", "generate task queue read", func() ([]byte, error) { return flow.ProtocolSchema("ProjectTaskQueueRead") }},
	{"project-queue-task", "generate one queue task read", func() ([]byte, error) { return flow.ProtocolSchema("ProjectQueueTaskRead") }},

	{"step-definition-v3", "generate StepDefinition v3 author contract", func() ([]byte, error) { return flow.ProtocolSchema("StepDefinitionV3") }},
	{"step-definition-v4", "generate StepDefinition v4 author contract", func() ([]byte, error) { return flow.ProtocolSchema("StepDefinitionV4") }},
	{"step-definition-v5", "generate StepDefinition v5 author contract", func() ([]byte, error) { return flow.ProtocolSchema("StepDefinitionV5") }},
	{"step-definition-v6", "generate StepDefinition v6 author contract", func() ([]byte, error) { return flow.ProtocolSchema("StepDefinitionV6") }},
	{"step-definition-v7", "generate StepDefinition v7 author contract", func() ([]byte, error) { return flow.ProtocolSchema("StepDefinitionV7") }},
	{"step-definition-v8", "generate StepDefinition v8 author contract", func() ([]byte, error) { return flow.ProtocolSchema("StepDefinitionV8") }},
	{"step-definition-v10", "generate StepDefinition v10 author contract", func() ([]byte, error) { return flow.ProtocolSchema("StepDefinitionV10") }},
	{"step-definition-v12", "generate StepDefinition v12 program-line author contract", func() ([]byte, error) { return flow.ProtocolSchema("StepDefinitionV12") }},
	{"workflow-revision-v3", "generate WorkflowRevision v3 author contract", func() ([]byte, error) { return flow.ProtocolSchema("WorkflowRevisionV3") }},
	{"workflow-revision-v4", "generate WorkflowRevision v4 author contract", func() ([]byte, error) { return flow.ProtocolSchema("WorkflowRevisionV4") }},
	{"workflow-revision-v5", "generate WorkflowRevision v5 author contract", func() ([]byte, error) { return flow.ProtocolSchema("WorkflowRevisionV5") }},
	{"workflow-revision-v6", "generate WorkflowRevision v6 author contract", func() ([]byte, error) { return flow.ProtocolSchema("WorkflowRevisionV6") }},
	{"workflow-revision-v7", "generate WorkflowRevision v7 author contract", func() ([]byte, error) { return flow.ProtocolSchema("WorkflowRevisionV7") }},
	{"workflow-revision-v8", "generate WorkflowRevision v8 author contract", func() ([]byte, error) { return flow.ProtocolSchema("WorkflowRevisionV8") }},
	{"run-start-v2", "generate RunStart v2 contract", func() ([]byte, error) { return flow.ProtocolSchema("RunStartV2") }},
	{"package-manifest-v2", "generate PackageManifest v2 contract", func() ([]byte, error) { return flow.ProtocolSchema("PackageManifestV2") }},
	{"execution-bindings", "generate explicit execution bindings contract", func() ([]byte, error) { return prifly.PublicSchema("ExecutionBindings") }},
	{"execution-bindings-v2", "generate execution bindings contract with declared value sources", func() ([]byte, error) {
		return prifly.PublicSchema("ExecutionBindingsV2")
	}},
	{"execution-bindings-v3", "generate execution bindings contract with opened output and an output limit", func() ([]byte, error) {
		return prifly.PublicSchema("ExecutionBindingsV3")
	}},
	{"program-progress", "generate program progress report and read contract", func() ([]byte, error) { return prifly.PublicSchema("ProgramProgress") }},
	{"publication-source", "generate once artifact publication source author contract", func() ([]byte, error) { return flow.PublicationSourceSchema() }},
	{"publication-source-v2", "generate each-publication source author contract", func() ([]byte, error) { return flow.PublicationSourceSchemaV2() }},
	{"publication-source-v3", "generate once new-only source author contract", func() ([]byte, error) { return flow.PublicationSourceSchemaV3() }},
	{"publication-source-v4", "generate each-publication new-only source author contract", func() ([]byte, error) { return flow.PublicationSourceSchemaV4() }},
	{"publication-source-v5", "generate once source with terminal-failure interruption", func() ([]byte, error) { return flow.PublicationSourceSchemaV5() }},
	{"publication-source-v6", "generate each-publication source with terminal-failure interruption", func() ([]byte, error) { return flow.PublicationSourceSchemaV6() }},
	{"publication-source-v7", "generate once JSON/blob publication source author contract", func() ([]byte, error) { return flow.PublicationSourceSchemaV7() }},
	{"publication-source-v8", "generate each-publication JSON/blob source author contract", func() ([]byte, error) { return flow.PublicationSourceSchemaV8() }},
}

func main() {
	choice := flag.Bool("choice", false, "generate choice-decision/1 public contract")
	decisions := flag.Bool("run-decisions", false, "generate Run decision bridge contracts")
	profile := make([]*bool, len(profileContracts))
	for i, contract := range profileContracts {
		profile[i] = flag.Bool(contract.flag, false, contract.description)
	}
	document := make([]*bool, len(documentContracts))
	for i, contract := range documentContracts {
		document[i] = flag.Bool(contract.flag, false, contract.description)
	}
	flag.Parse()
	selected, exclusive := -1, 0
	for _, chosen := range []*bool{choice, decisions} {
		if *chosen {
			exclusive++
		}
	}
	for i, chosen := range profile {
		if *chosen {
			selected, exclusive = i, exclusive+1
		}
	}
	for i, chosen := range document {
		if *chosen {
			exclusive++
			if exclusive == 1 && flag.NArg() == 0 {
				data, err := documentContracts[i].build()
				if err != nil {
					panic(err)
				}
				_, _ = os.Stdout.Write(append(data, '\n'))
				return
			}
		}
	}
	if flag.NArg() != 0 || exclusive > 1 {
		fmt.Fprintln(os.Stderr, "schema-gen accepts one contract-selection flag")
		os.Exit(2)
	}
	if *choice {
		emit(choiceSchema())
		return
	}
	if *decisions {
		emit(decisionSchema())
		return
	}
	g := generator{defs: map[string]any{}}
	for i := 0; i <= selected; i++ {
		profileContracts[i].enable(&g)
	}
	contracts := map[string]reflect.Type{
		"FoundationRunView":             reflect.TypeFor[prifly.RunView](),
		"FoundationNextView":            reflect.TypeFor[prifly.NextView](),
		"FoundationPreview":             reflect.TypeFor[prifly.Preview](),
		"FoundationStepReadView":        reflect.TypeFor[prifly.StepReadView](),
		"PublishStepPublicationCommand": reflect.TypeFor[prifly.PublishCommand](),
		"StepPublication":               reflect.TypeFor[prifly.Publication](),
		"TelemetryQuery":                reflect.TypeFor[prifly.TelemetryQuery](),
		"TelemetryReport":               reflect.TypeFor[prifly.TelemetryResponse](),
		"TelemetryMetricDescriptor":     reflect.TypeFor[prifly.TelemetryDescriptor](),
		"TelemetrySample":               reflect.TypeFor[prifly.TelemetrySampleData](),
		"TimingTree":                    reflect.TypeFor[prifly.TimingTree](),
		"Duration":                      reflect.TypeFor[prifly.Duration](),
		"CommandReceipt":                reflect.TypeFor[local.Receipt](),
		"LocalContextManifest":          reflect.TypeFor[prifly.ContextManifest](),
		"ReleaseRequest":                reflect.TypeFor[prifly.ReleaseRequest](),
	}
	if g.core {
		contracts = map[string]reflect.Type{
			"CoreRunView":            reflect.TypeFor[prifly.RunView](),
			"CoreRunState":           reflect.TypeFor[prifly.Run](),
			"CorePreview":            reflect.TypeFor[prifly.Preview](),
			"CapabilityManifest":     reflect.TypeFor[prifly.CapabilityManifest](),
			"EffectiveConfiguration": reflect.TypeFor[prifly.EffectiveConfiguration](),
			"CoreConfiguration":      reflect.TypeFor[prifly.Configuration](),
			"JSONProjection":         reflect.TypeFor[prifly.ProjectionManifest](),
		}
	}
	if g.invocations {
		contracts = map[string]reflect.Type{
			"CoreRunViewV2":          reflect.TypeFor[prifly.RunView](),
			"CoreRunStateV2":         reflect.TypeFor[prifly.Run](),
			"CoreNextViewV2":         reflect.TypeFor[prifly.NextView](),
			"CorePreviewV2":          reflect.TypeFor[prifly.Preview](),
			"CoreWorkflowInvocation": reflect.TypeFor[prifly.Invocation](),
			"CoreCapabilitiesV2":     reflect.TypeFor[prifly.CapabilityManifest](),
			"LocalRegistryV2":        reflect.TypeFor[prifly.RegistryFile](),
		}
	}
	if g.repeats {
		contracts = map[string]reflect.Type{
			"CoreRunViewV3":            reflect.TypeFor[prifly.RunView](),
			"CoreRunStateV3":           reflect.TypeFor[prifly.Run](),
			"CoreNextViewV3":           reflect.TypeFor[prifly.NextView](),
			"CorePreviewV3":            reflect.TypeFor[prifly.Preview](),
			"CoreWorkflowInvocationV3": reflect.TypeFor[prifly.Invocation](),
			"RepeatProgress":           reflect.TypeFor[prifly.RepeatProgress](),
			"RepeatDecision":           reflect.TypeFor[prifly.RepeatDecision](),
		}
	}
	if g.guards {
		contracts = map[string]reflect.Type{
			"CoreRunViewV10":            reflect.TypeFor[prifly.RunView](),
			"CoreRunStateV10":           reflect.TypeFor[prifly.Run](),
			"CoreNextViewV10":           reflect.TypeFor[prifly.NextView](),
			"CorePreviewV10":            reflect.TypeFor[prifly.Preview](),
			"CoreWorkflowInvocationV10": reflect.TypeFor[prifly.Invocation](),
			"LocalRegistryV3":           reflect.TypeFor[prifly.RegistryFile](),
			"CoreConfigurationV2":       reflect.TypeFor[prifly.Configuration](),
			"LocalContextManifestV2":    reflect.TypeFor[prifly.ContextManifest](),
			"ContextProfile":            reflect.TypeFor[prifly.ContextProfile](),
			"CheckDefinition":           reflect.TypeFor[flow.CheckDefinition](),
			"CheckExecution":            reflect.TypeFor[prifly.CheckExecution](),
			"CheckRequest":              reflect.TypeFor[prifly.CheckRequest](),
			"CheckResult":               reflect.TypeFor[prifly.CheckResult](),
			"PendingAcceptance":         reflect.TypeFor[prifly.PendingAcceptance](),
			"SourceSnapshot":            reflect.TypeFor[prifly.SourceSnapshot](),
			"ContextRequest":            reflect.TypeFor[prifly.ContextRequest](),
			"SessionHandoff":            reflect.TypeFor[prifly.SessionHandoff](),
			"SessionTask":               reflect.TypeFor[prifly.SessionTask](),
			"SessionSubmission":         reflect.TypeFor[prifly.SessionSubmission](),
			"Waiver":                    reflect.TypeFor[prifly.Waiver](),
			"ParallelProgress":          reflect.TypeFor[prifly.ParallelProgress](),
			"JoinDecision":              reflect.TypeFor[prifly.JoinDecision](),
			"SealedItem":                reflect.TypeFor[prifly.SealedItem](),
			"WaitRegistration":          reflect.TypeFor[prifly.WaitRegistration](),
			"EventEnvelope":             reflect.TypeFor[prifly.EventEnvelope](),
			"InboxEvent":                reflect.TypeFor[prifly.InboxEvent](),
			"WaitProgress":              reflect.TypeFor[prifly.WaitProgress](),
			"GuardRegistration":         reflect.TypeFor[prifly.GuardRegistration](),
			"GuardObservation":          reflect.TypeFor[prifly.GuardObservation](),
		}
		if g.reportedCosts {
			for old, current := range map[string]string{
				"CoreRunViewV10": "CoreRunViewV11", "CoreRunStateV10": "CoreRunStateV11",
				"CoreNextViewV10": "CoreNextViewV11", "CoreWorkflowInvocationV10": "CoreWorkflowInvocationV11",
				"SessionHandoff": "SessionHandoffV2", "SessionTask": "SessionTaskV2", "SessionSubmission": "SessionSubmissionV2",
			} {
				contracts[current] = contracts[old]
				delete(contracts, old)
			}
			contracts["ReportedCost"] = reflect.TypeFor[prifly.ReportedCost]()
			if g.artifacts {
				for old, current := range map[string]string{
					"CoreRunViewV11": "CoreRunViewV12", "CoreRunStateV11": "CoreRunStateV12",
					"CoreNextViewV11": "CoreNextViewV12", "CoreWorkflowInvocationV11": "CoreWorkflowInvocationV12",
				} {
					contracts[current] = contracts[old]
					delete(contracts, old)
				}
				delete(contracts, "CorePreviewV10")
				contracts["CorePreviewV12"] = reflect.TypeFor[prifly.Preview]()
				contracts["CoreStepReadViewV12"] = reflect.TypeFor[prifly.StepReadView]()
				contracts["PublishStepPublicationCommandV2"] = reflect.TypeFor[prifly.PublishCommand]()
				contracts["ArtifactPublication"] = reflect.TypeFor[prifly.ArtifactPublication]()
				contracts["CoreCapabilitiesV12"] = reflect.TypeFor[prifly.CapabilityManifest]()
				if g.closures {
					for old, current := range map[string]string{
						"CoreRunViewV12": "CoreRunViewV13", "CoreRunStateV12": "CoreRunStateV13",
						"CoreNextViewV12": "CoreNextViewV13", "CoreWorkflowInvocationV12": "CoreWorkflowInvocationV13",
						"CorePreviewV12": "CorePreviewV13", "CoreStepReadViewV12": "CoreStepReadViewV13",
						"PublishStepPublicationCommandV2": "PublishStepPublicationCommandV3", "CoreCapabilitiesV12": "CoreCapabilitiesV13",
					} {
						contracts[current] = contracts[old]
						delete(contracts, old)
					}
					contracts["ArtifactManifest"] = reflect.TypeFor[prifly.ArtifactManifest]()
					contracts["ArtifactClosure"] = reflect.TypeFor[prifly.ArtifactClosure]()
					if g.subscriptions {
						for old, current := range map[string]string{
							"CoreRunViewV13": "CoreRunViewV14", "CoreRunStateV13": "CoreRunStateV14",
							"CoreNextViewV13": "CoreNextViewV14", "CoreWorkflowInvocationV13": "CoreWorkflowInvocationV14",
							"CorePreviewV13": "CorePreviewV14", "CoreStepReadViewV13": "CoreStepReadViewV14",
							"CoreCapabilitiesV13": "CoreCapabilitiesV14",
						} {
							contracts[current] = contracts[old]
							delete(contracts, old)
						}
						contracts["PublicationSubscription"] = reflect.TypeFor[prifly.PublicationSubscription]()
						contracts["PublicationAssignment"] = reflect.TypeFor[prifly.PublicationAssignment]()
						contracts["PublicationSubscriptionHandle"] = reflect.TypeFor[prifly.PublicationSubscriptionHandle]()
						contracts["PublicationCursor"] = reflect.TypeFor[prifly.PublicationCursor]()
						contracts["PublicationDelivery"] = reflect.TypeFor[prifly.PublicationDelivery]()
						if g.publicationChecks {
							for old, current := range map[string]string{
								"CoreRunViewV14": "CoreRunViewV15", "CoreRunStateV14": "CoreRunStateV15",
								"CoreNextViewV14": "CoreNextViewV15", "CoreWorkflowInvocationV14": "CoreWorkflowInvocationV15",
								"CorePreviewV14": "CorePreviewV15", "CoreStepReadViewV14": "CoreStepReadViewV15",
								"CoreCapabilitiesV14": "CoreCapabilitiesV15",
							} {
								contracts[current] = contracts[old]
								delete(contracts, old)
							}
							contracts["PendingArtifactPublication"] = reflect.TypeFor[prifly.PendingArtifactPublication]()
							if g.publicationNewOnly {
								for old, current := range map[string]string{
									"CoreRunViewV15": "CoreRunViewV16", "CoreRunStateV15": "CoreRunStateV16",
									"CoreNextViewV15": "CoreNextViewV16", "CoreWorkflowInvocationV15": "CoreWorkflowInvocationV16",
									"CorePreviewV15": "CorePreviewV16", "CoreStepReadViewV15": "CoreStepReadViewV16",
									"CoreCapabilitiesV15": "CoreCapabilitiesV16",
								} {
									contracts[current] = contracts[old]
									delete(contracts, old)
								}
								if g.publicationFailure {
									for old, current := range map[string]string{
										"CoreRunViewV16": "CoreRunViewV17", "CoreRunStateV16": "CoreRunStateV17",
										"CoreNextViewV16": "CoreNextViewV17", "CoreWorkflowInvocationV16": "CoreWorkflowInvocationV17",
										"CorePreviewV16": "CorePreviewV17", "CoreStepReadViewV16": "CoreStepReadViewV17",
										"CoreCapabilitiesV16": "CoreCapabilitiesV17",
									} {
										contracts[current] = contracts[old]
										delete(contracts, old)
									}
									if g.actionIntents {
										for old, current := range map[string]string{
											"CoreRunViewV17": "CoreRunViewV18", "CoreRunStateV17": "CoreRunStateV18",
											"CoreNextViewV17": "CoreNextViewV18", "CoreWorkflowInvocationV17": "CoreWorkflowInvocationV18",
											"CorePreviewV17": "CorePreviewV18", "CoreStepReadViewV17": "CoreStepReadViewV18",
											"CoreCapabilitiesV17": "CoreCapabilitiesV18",
										} {
											contracts[current] = contracts[old]
											delete(contracts, old)
										}
										contracts["ActionIntent"] = reflect.TypeFor[prifly.ActionIntent]()
										contracts["ActionIntentRecord"] = reflect.TypeFor[prifly.ActionIntentRecord]()
										contracts["ProposeActionCommand"] = reflect.TypeFor[prifly.ProposeActionCommand]()
										if g.actionAdmissions {
											for old, current := range map[string]string{
												"CoreRunViewV18": "CoreRunViewV19", "CoreRunStateV18": "CoreRunStateV19",
												"CoreNextViewV18": "CoreNextViewV19", "CoreWorkflowInvocationV18": "CoreWorkflowInvocationV19",
												"CorePreviewV18": "CorePreviewV19", "CoreStepReadViewV18": "CoreStepReadViewV19",
												"CoreCapabilitiesV18": "CoreCapabilitiesV19",
											} {
												contracts[current] = contracts[old]
												delete(contracts, old)
											}
											contracts["ActionAdmission"] = reflect.TypeFor[prifly.ActionAdmission]()
											contracts["AdmitActionCommand"] = reflect.TypeFor[prifly.AdmitActionCommand]()
											if g.actionGrantAdmissions {
												for old, current := range map[string]string{
													"CoreRunViewV19": "CoreRunViewV20", "CoreRunStateV19": "CoreRunStateV20",
													"CoreNextViewV19": "CoreNextViewV20", "CoreWorkflowInvocationV19": "CoreWorkflowInvocationV20",
													"CorePreviewV19": "CorePreviewV20", "CoreStepReadViewV19": "CoreStepReadViewV20",
													"CoreCapabilitiesV19": "CoreCapabilitiesV20",
												} {
													contracts[current] = contracts[old]
													delete(contracts, old)
												}
												if g.actionDeliveries {
													for old, current := range map[string]string{"CoreRunViewV20": "CoreRunViewV21", "CoreRunStateV20": "CoreRunStateV21", "CoreNextViewV20": "CoreNextViewV21", "CoreWorkflowInvocationV20": "CoreWorkflowInvocationV21", "CorePreviewV20": "CorePreviewV21", "CoreStepReadViewV20": "CoreStepReadViewV21", "CoreCapabilitiesV20": "CoreCapabilitiesV21"} {
														contracts[current] = contracts[old]
														delete(contracts, old)
													}
													contracts["ActionDelivery"] = reflect.TypeFor[prifly.ActionDelivery]()
													if g.forks {
														for old, current := range map[string]string{"CoreRunViewV21": "CoreRunViewV22", "CoreRunStateV21": "CoreRunStateV22", "CoreNextViewV21": "CoreNextViewV22", "CoreWorkflowInvocationV21": "CoreWorkflowInvocationV22", "CorePreviewV21": "CorePreviewV22", "CoreStepReadViewV21": "CoreStepReadViewV22", "CoreCapabilitiesV21": "CoreCapabilitiesV22"} {
															contracts[current] = contracts[old]
															delete(contracts, old)
														}
														contracts["ForkProvenance"] = reflect.TypeFor[prifly.ForkProvenance]()
														if g.workspaces {
															for old, current := range map[string]string{"CoreRunViewV22": "CoreRunViewV23", "CoreRunStateV22": "CoreRunStateV23", "CoreNextViewV22": "CoreNextViewV23", "CoreWorkflowInvocationV22": "CoreWorkflowInvocationV23", "CorePreviewV22": "CorePreviewV23", "CoreStepReadViewV22": "CoreStepReadViewV23", "CoreCapabilitiesV22": "CoreCapabilitiesV23", "SessionHandoffV2": "SessionHandoffV3", "SessionTaskV2": "SessionTaskV3", "SessionSubmissionV2": "SessionSubmissionV3"} {
																contracts[current] = contracts[old]
																delete(contracts, old)
															}
															if g.workspaceTrees {
																for old, current := range map[string]string{"CoreRunViewV23": "CoreRunViewV24", "CoreRunStateV23": "CoreRunStateV24", "CoreNextViewV23": "CoreNextViewV24", "CoreWorkflowInvocationV23": "CoreWorkflowInvocationV24", "CorePreviewV23": "CorePreviewV24", "CoreStepReadViewV23": "CoreStepReadViewV24", "CoreCapabilitiesV23": "CoreCapabilitiesV24", "SessionHandoffV3": "SessionHandoffV4", "SessionTaskV3": "SessionTaskV4", "SessionSubmissionV3": "SessionSubmissionV4"} {
																	contracts[current] = contracts[old]
																	delete(contracts, old)
																}
																contracts["WorkspaceTreeManifest"] = reflect.TypeFor[prifly.WorkspaceTreeManifest]()
																contracts["WorkspaceTreeEntry"] = reflect.TypeFor[prifly.WorkspaceTreeEntry]()
																contracts["WorkspaceTreeHandoff"] = reflect.TypeFor[prifly.WorkspaceTreeHandoff]()
																contracts["WorkspaceTreeLocation"] = reflect.TypeFor[prifly.WorkspaceTreeLocation]()
															}
														}
													}
												}
											}
										}
									}
								}
							}
						}
					}
				}
			}
		}
	} else if g.waits {
		contracts = map[string]reflect.Type{
			"CoreRunViewV9":            reflect.TypeFor[prifly.RunView](),
			"CoreRunStateV9":           reflect.TypeFor[prifly.Run](),
			"CoreNextViewV9":           reflect.TypeFor[prifly.NextView](),
			"CorePreviewV9":            reflect.TypeFor[prifly.Preview](),
			"CoreWorkflowInvocationV9": reflect.TypeFor[prifly.Invocation](),
			"LocalRegistryV3":          reflect.TypeFor[prifly.RegistryFile](),
			"CoreConfigurationV2":      reflect.TypeFor[prifly.Configuration](),
			"LocalContextManifestV2":   reflect.TypeFor[prifly.ContextManifest](),
			"ContextProfile":           reflect.TypeFor[prifly.ContextProfile](),
			"CheckDefinition":          reflect.TypeFor[flow.CheckDefinition](),
			"CheckExecution":           reflect.TypeFor[prifly.CheckExecution](),
			"CheckRequest":             reflect.TypeFor[prifly.CheckRequest](),
			"CheckResult":              reflect.TypeFor[prifly.CheckResult](),
			"PendingAcceptance":        reflect.TypeFor[prifly.PendingAcceptance](),
			"SourceSnapshot":           reflect.TypeFor[prifly.SourceSnapshot](),
			"ContextRequest":           reflect.TypeFor[prifly.ContextRequest](),
			"SessionHandoff":           reflect.TypeFor[prifly.SessionHandoff](),
			"SessionTask":              reflect.TypeFor[prifly.SessionTask](),
			"SessionSubmission":        reflect.TypeFor[prifly.SessionSubmission](),
			"Waiver":                   reflect.TypeFor[prifly.Waiver](),
			"ParallelProgress":         reflect.TypeFor[prifly.ParallelProgress](),
			"JoinDecision":             reflect.TypeFor[prifly.JoinDecision](),
			"SealedItem":               reflect.TypeFor[prifly.SealedItem](),
			"WaitRegistration":         reflect.TypeFor[prifly.WaitRegistration](),
			"EventEnvelope":            reflect.TypeFor[prifly.EventEnvelope](),
			"InboxEvent":               reflect.TypeFor[prifly.InboxEvent](),
			"WaitProgress":             reflect.TypeFor[prifly.WaitProgress](),
		}
	} else if g.maps {
		contracts = map[string]reflect.Type{
			"CoreRunViewV8":            reflect.TypeFor[prifly.RunView](),
			"CoreRunStateV8":           reflect.TypeFor[prifly.Run](),
			"CoreNextViewV8":           reflect.TypeFor[prifly.NextView](),
			"CorePreviewV8":            reflect.TypeFor[prifly.Preview](),
			"CoreWorkflowInvocationV8": reflect.TypeFor[prifly.Invocation](),
			"LocalRegistryV3":          reflect.TypeFor[prifly.RegistryFile](),
			"CoreConfigurationV2":      reflect.TypeFor[prifly.Configuration](),
			"LocalContextManifestV2":   reflect.TypeFor[prifly.ContextManifest](),
			"ContextProfile":           reflect.TypeFor[prifly.ContextProfile](),
			"CheckDefinition":          reflect.TypeFor[flow.CheckDefinition](),
			"CheckExecution":           reflect.TypeFor[prifly.CheckExecution](),
			"CheckRequest":             reflect.TypeFor[prifly.CheckRequest](),
			"CheckResult":              reflect.TypeFor[prifly.CheckResult](),
			"PendingAcceptance":        reflect.TypeFor[prifly.PendingAcceptance](),
			"SourceSnapshot":           reflect.TypeFor[prifly.SourceSnapshot](),
			"ContextRequest":           reflect.TypeFor[prifly.ContextRequest](),
			"SessionHandoff":           reflect.TypeFor[prifly.SessionHandoff](),
			"SessionTask":              reflect.TypeFor[prifly.SessionTask](),
			"SessionSubmission":        reflect.TypeFor[prifly.SessionSubmission](),
			"Waiver":                   reflect.TypeFor[prifly.Waiver](),
			"ParallelProgress":         reflect.TypeFor[prifly.ParallelProgress](),
			"JoinDecision":             reflect.TypeFor[prifly.JoinDecision](),
			"SealedItem":               reflect.TypeFor[prifly.SealedItem](),
		}
	} else if g.parallel {
		contracts = map[string]reflect.Type{
			"CoreRunViewV7":            reflect.TypeFor[prifly.RunView](),
			"CoreRunStateV7":           reflect.TypeFor[prifly.Run](),
			"CoreNextViewV7":           reflect.TypeFor[prifly.NextView](),
			"CorePreviewV7":            reflect.TypeFor[prifly.Preview](),
			"CoreWorkflowInvocationV7": reflect.TypeFor[prifly.Invocation](),
			"LocalRegistryV3":          reflect.TypeFor[prifly.RegistryFile](),
			"CoreConfigurationV2":      reflect.TypeFor[prifly.Configuration](),
			"LocalContextManifestV2":   reflect.TypeFor[prifly.ContextManifest](),
			"ContextProfile":           reflect.TypeFor[prifly.ContextProfile](),
			"CheckDefinition":          reflect.TypeFor[flow.CheckDefinition](),
			"CheckExecution":           reflect.TypeFor[prifly.CheckExecution](),
			"CheckRequest":             reflect.TypeFor[prifly.CheckRequest](),
			"CheckResult":              reflect.TypeFor[prifly.CheckResult](),
			"PendingAcceptance":        reflect.TypeFor[prifly.PendingAcceptance](),
			"SourceSnapshot":           reflect.TypeFor[prifly.SourceSnapshot](),
			"ContextRequest":           reflect.TypeFor[prifly.ContextRequest](),
			"SessionHandoff":           reflect.TypeFor[prifly.SessionHandoff](),
			"SessionTask":              reflect.TypeFor[prifly.SessionTask](),
			"SessionSubmission":        reflect.TypeFor[prifly.SessionSubmission](),
			"Waiver":                   reflect.TypeFor[prifly.Waiver](),
			"ParallelProgress":         reflect.TypeFor[prifly.ParallelProgress](),
			"JoinDecision":             reflect.TypeFor[prifly.JoinDecision](),
		}
	} else if g.waivers {
		contracts = map[string]reflect.Type{
			"CoreRunViewV6":            reflect.TypeFor[prifly.RunView](),
			"CoreRunStateV6":           reflect.TypeFor[prifly.Run](),
			"CoreNextViewV6":           reflect.TypeFor[prifly.NextView](),
			"CorePreviewV6":            reflect.TypeFor[prifly.Preview](),
			"CoreWorkflowInvocationV6": reflect.TypeFor[prifly.Invocation](),
			"LocalRegistryV3":          reflect.TypeFor[prifly.RegistryFile](),
			"CoreConfigurationV2":      reflect.TypeFor[prifly.Configuration](),
			"LocalContextManifestV2":   reflect.TypeFor[prifly.ContextManifest](),
			"ContextProfile":           reflect.TypeFor[prifly.ContextProfile](),
			"CheckDefinition":          reflect.TypeFor[flow.CheckDefinition](),
			"CheckExecution":           reflect.TypeFor[prifly.CheckExecution](),
			"CheckRequest":             reflect.TypeFor[prifly.CheckRequest](),
			"CheckResult":              reflect.TypeFor[prifly.CheckResult](),
			"PendingAcceptance":        reflect.TypeFor[prifly.PendingAcceptance](),
			"SourceSnapshot":           reflect.TypeFor[prifly.SourceSnapshot](),
			"ContextRequest":           reflect.TypeFor[prifly.ContextRequest](),
			"SessionHandoff":           reflect.TypeFor[prifly.SessionHandoff](),
			"SessionTask":              reflect.TypeFor[prifly.SessionTask](),
			"SessionSubmission":        reflect.TypeFor[prifly.SessionSubmission](),
			"Waiver":                   reflect.TypeFor[prifly.Waiver](),
		}
	} else if g.sessions {
		contracts = map[string]reflect.Type{
			"CoreRunViewV5":            reflect.TypeFor[prifly.RunView](),
			"CoreRunStateV5":           reflect.TypeFor[prifly.Run](),
			"CoreNextViewV5":           reflect.TypeFor[prifly.NextView](),
			"CorePreviewV5":            reflect.TypeFor[prifly.Preview](),
			"CoreWorkflowInvocationV5": reflect.TypeFor[prifly.Invocation](),
			"LocalRegistryV3":          reflect.TypeFor[prifly.RegistryFile](),
			"CoreConfigurationV2":      reflect.TypeFor[prifly.Configuration](),
			"LocalContextManifestV2":   reflect.TypeFor[prifly.ContextManifest](),
			"ContextProfile":           reflect.TypeFor[prifly.ContextProfile](),
			"CheckDefinition":          reflect.TypeFor[flow.CheckDefinition](),
			"CheckExecution":           reflect.TypeFor[prifly.CheckExecution](),
			"CheckRequest":             reflect.TypeFor[prifly.CheckRequest](),
			"CheckResult":              reflect.TypeFor[prifly.CheckResult](),
			"PendingAcceptance":        reflect.TypeFor[prifly.PendingAcceptance](),
			"SourceSnapshot":           reflect.TypeFor[prifly.SourceSnapshot](),
			"ContextRequest":           reflect.TypeFor[prifly.ContextRequest](),
			"SessionHandoff":           reflect.TypeFor[prifly.SessionHandoff](),
			"SessionTask":              reflect.TypeFor[prifly.SessionTask](),
			"SessionSubmission":        reflect.TypeFor[prifly.SessionSubmission](),
		}
	} else if g.contexts {
		contracts = map[string]reflect.Type{
			"CoreRunViewV4":            reflect.TypeFor[prifly.RunView](),
			"CoreRunStateV4":           reflect.TypeFor[prifly.Run](),
			"CoreNextViewV4":           reflect.TypeFor[prifly.NextView](),
			"CorePreviewV4":            reflect.TypeFor[prifly.Preview](),
			"CoreWorkflowInvocationV4": reflect.TypeFor[prifly.Invocation](),
			"LocalRegistryV3":          reflect.TypeFor[prifly.RegistryFile](),
			"CoreConfigurationV2":      reflect.TypeFor[prifly.Configuration](),
			"LocalContextManifestV2":   reflect.TypeFor[prifly.ContextManifest](),
			"ContextProfile":           reflect.TypeFor[prifly.ContextProfile](),
			"CheckDefinition":          reflect.TypeFor[flow.CheckDefinition](),
			"CheckExecution":           reflect.TypeFor[prifly.CheckExecution](),
			"CheckRequest":             reflect.TypeFor[prifly.CheckRequest](),
			"CheckResult":              reflect.TypeFor[prifly.CheckResult](),
			"PendingAcceptance":        reflect.TypeFor[prifly.PendingAcceptance](),
			"SourceSnapshot":           reflect.TypeFor[prifly.SourceSnapshot](),
			"ContextRequest":           reflect.TypeFor[prifly.ContextRequest](),
		}
	}
	if g.decisionState {
		for old, current := range map[string]string{"CoreRunViewV24": "CoreRunViewV25", "CoreRunStateV24": "CoreRunStateV25", "CoreNextViewV24": "CoreNextViewV25", "CoreWorkflowInvocationV24": "CoreWorkflowInvocationV25", "CorePreviewV24": "CorePreviewV25", "CoreStepReadViewV24": "CoreStepReadViewV25", "CoreCapabilitiesV24": "CoreCapabilitiesV25", "SessionHandoffV4": "SessionHandoffV5", "SessionTaskV4": "SessionTaskV5", "SessionSubmissionV4": "SessionSubmissionV5"} {
			contracts[current] = contracts[old]
			delete(contracts, old)
		}
		contracts["DecisionCatalog"] = reflect.TypeFor[prifly.DecisionCatalog]()
		contracts["DecisionDefinition"] = reflect.TypeFor[prifly.DecisionDefinition]()
		contracts["DecisionSheet"] = reflect.TypeFor[prifly.DecisionSheet]()
		contracts["DecisionRecord"] = reflect.TypeFor[prifly.DecisionRecord]()
	}
	if g.neutralStart {
		for _, name := range []string{"CoreRunView", "CoreRunState", "CoreNextView", "CoreWorkflowInvocation", "CorePreview", "CoreStepReadView", "CoreCapabilities"} {
			contracts[name+"V26"] = contracts[name+"V25"]
			delete(contracts, name+"V25")
		}
	}
	if g.timedSessions {
		for _, name := range []string{"CoreRunView", "CoreRunState", "CoreNextView", "CoreWorkflowInvocation", "CorePreview", "CoreStepReadView", "CoreCapabilities"} {
			contracts[name+"V27"] = contracts[name+"V26"]
			delete(contracts, name+"V26")
		}
		for _, name := range []string{"SessionHandoff", "SessionTask", "SessionSubmission"} {
			contracts[name+"V6"] = contracts[name+"V5"]
			delete(contracts, name+"V5")
		}
		delete(contracts, "DecisionRecord")
		contracts["DecisionRecordV2"] = reflect.TypeFor[prifly.DecisionRecord]()
		contracts["DecisionRequestV2"] = reflect.TypeFor[prifly.DecisionRequest]()
		contracts["SessionTiming"] = reflect.TypeFor[prifly.SessionTiming]()
		contracts["SessionDelivery"] = reflect.TypeFor[prifly.SessionDelivery]()
	}
	if g.routedSessions {
		for _, name := range []string{"CoreRunView", "CoreRunState", "CoreNextView", "CoreWorkflowInvocation", "CorePreview", "CoreStepReadView", "CoreCapabilities"} {
			contracts[name+"V28"] = contracts[name+"V27"]
			delete(contracts, name+"V27")
		}
		for _, name := range []string{"SessionHandoff", "SessionTask", "SessionSubmission"} {
			contracts[name+"V7"] = contracts[name+"V6"]
			delete(contracts, name+"V6")
		}
	}
	if g.effectsSessions {
		for _, name := range []string{"CoreRunView", "CoreRunState", "CoreNextView", "CoreWorkflowInvocation", "CorePreview", "CoreStepReadView", "CoreCapabilities"} {
			contracts[name+"V29"] = contracts[name+"V28"]
			delete(contracts, name+"V28")
		}
	}
	if g.materializedSessions {
		for _, name := range []string{"CoreRunView", "CoreRunState", "CoreNextView", "CoreWorkflowInvocation", "CorePreview", "CoreStepReadView", "CoreCapabilities"} {
			contracts[name+"V30"] = contracts[name+"V29"]
			delete(contracts, name+"V29")
		}
		contracts["RunFailure"] = reflect.TypeFor[prifly.RunFailure]()
	}
	if g.stageWork {
		for _, name := range []string{"CoreRunView", "CoreRunState", "CoreNextView", "CoreWorkflowInvocation", "CorePreview", "CoreStepReadView", "CoreCapabilities"} {
			contracts[name+"V31"] = contracts[name+"V30"]
			delete(contracts, name+"V30")
		}
	}
	if g.environmentSources {
		for _, name := range []string{"CoreRunView", "CoreRunState", "CoreNextView", "CoreWorkflowInvocation", "CorePreview", "CoreStepReadView", "CoreCapabilities"} {
			contracts[name+"V32"] = contracts[name+"V31"]
			delete(contracts, name+"V31")
		}
	}
	if g.programEnvironment {
		for _, name := range []string{"CoreRunView", "CoreRunState", "CoreNextView", "CoreWorkflowInvocation", "CorePreview", "CoreStepReadView", "CoreCapabilities"} {
			contracts[name+"V33"] = contracts[name+"V32"]
			delete(contracts, name+"V32")
		}
	}
	if g.modelProfiles {
		for _, name := range []string{"CoreRunView", "CoreRunState", "CoreNextView", "CoreWorkflowInvocation", "CorePreview", "CoreStepReadView", "CoreCapabilities"} {
			contracts[name+"V34"] = contracts[name+"V33"]
			delete(contracts, name+"V33")
		}
	}
	if g.profileTranslations {
		for _, name := range []string{"CoreRunView", "CoreRunState", "CoreNextView", "CoreWorkflowInvocation", "CorePreview", "CoreStepReadView", "CoreCapabilities"} {
			contracts[name+"V35"] = contracts[name+"V34"]
			delete(contracts, name+"V34")
		}
	}
	if g.runFinish {
		for _, name := range []string{"CoreRunView", "CoreRunState", "CoreNextView", "CoreWorkflowInvocation", "CorePreview", "CoreStepReadView", "CoreCapabilities"} {
			contracts[name+"V36"] = contracts[name+"V35"]
			delete(contracts, name+"V35")
		}
	}
	if g.recovery {
		for _, name := range []string{"CoreRunView", "CoreRunState", "CoreCapabilities"} {
			contracts[name+"V38"] = contracts[name+"V36"]
			delete(contracts, name+"V36")
		}
		contracts["RecoveryProvenance"] = reflect.TypeFor[prifly.RecoveryProvenance]()
		contracts["RecoveryReuse"] = reflect.TypeFor[prifly.RecoveryReuse]()
	}
	if g.externalWrite {
		for _, name := range []string{"CoreRunView", "CoreRunState", "CoreCapabilities"} {
			contracts[name+"V39"] = contracts[name+"V38"]
			delete(contracts, name+"V38")
		}
	}
	if g.continuation {
		for _, name := range []string{"CoreRunView", "CoreRunState", "CoreCapabilities"} {
			contracts[name+"V40"] = contracts[name+"V39"]
			delete(contracts, name+"V39")
		}
	}
	if g.nextHandoff {
		contracts["CoreNextViewV41"] = contracts["CoreNextViewV36"]
		delete(contracts, "CoreNextViewV36")
	}
	if g.awaitingHost {
		contracts["CoreNextViewV42"] = contracts["CoreNextViewV41"]
		delete(contracts, "CoreNextViewV41")
	}
	if g.questions {
		for _, name := range []string{"CoreRunView", "CoreRunState", "CoreCapabilities"} {
			contracts[name+"V41"] = contracts[name+"V40"]
			delete(contracts, name+"V40")
		}
	}
	if g.resources {
		for _, name := range []string{"CoreRunView", "CoreRunState", "CoreCapabilities"} {
			contracts[name+"V42"] = contracts[name+"V41"]
			delete(contracts, name+"V41")
		}
	}
	if g.liveOutput {
		for _, name := range []string{"CoreRunView", "CoreRunState", "CoreCapabilities"} {
			contracts[name+"V43"] = contracts[name+"V42"]
			delete(contracts, name+"V42")
		}
	}
	if g.taskQueue {
		for _, name := range []string{"CoreRunView", "CoreRunState", "CoreCapabilities"} {
			contracts[name+"V44"] = contracts[name+"V43"]
			delete(contracts, name+"V43")
		}
		contracts["ProjectLaunchSummaryV4"] = reflect.TypeFor[projectwire.LaunchSummary]()
		contracts["ProjectStartV4"] = reflect.TypeFor[projectwire.StartResult]()
		contracts["ProjectQueueCommand"] = reflect.TypeFor[projectwire.QueueCommand]()

	}

	names := make([]string, 0, len(contracts))
	for name, t := range contracts {
		g.defs[name] = g.schema(t)
		names = append(names, name)
	}
	sort.Strings(names)
	for def, version := range map[string]string{"runtime_RunView": prifly.ReadVersion, "runtime_Run": prifly.StateVersion, "runtime_NextView": "foundation-next/1", "runtime_Preview": "foundation-preview/1", "runtime_StepReadView": "foundation-step-read/1", "runtime_PublishCommand": "1", "runtime_TelemetryQuery": prifly.TelemetryQueryVersion, "runtime_TelemetryResponse": prifly.TelemetryReportVersion, "runtime_TelemetrySampleData": "telemetry-sample/1", "runtime_ContextManifest": "local-context/1", "runtime_TimingTree": "1"} {
		if _, exists := g.defs[def]; exists {
			g.property(def, "schema_version", map[string]any{"const": version})
		}
	}
	g.property("runtime_Run", "semantics_profile", map[string]any{"const": "foundation-sequence/1"})
	g.property("runtime_Run", "status", enum("ready", "running", "waiting", "stopping", "completed", "failed", "cancelled", "uncertain"))
	g.property("runtime_Run", "outcome", nullable(enum("succeeded", "rejected", "no_work")))
	g.property("runtime_Duration", "quality", enum("measured", "estimated", "partial", "unavailable", "not_applicable"))
	g.property("runtime_Preview", "admission", map[string]any{"const": false})
	for _, described := range []struct{ def, field, text string }{
		{"runtime_WorkspaceTreeLocation", "path", "Workspace-relative path of the tree this port is captured from. An exact_file policy admits only the declared capture path and the location may be omitted for it; a direct-child policy needs the chosen child name here."},
		{"runtime_WorkspaceTreeHandoff", "input_location", "Where the runtime already materialized this port's input tree. A submission may repeat this path or omit it, but may not name another."},
		{"runtime_SessionSubmission", "result", "The StepResult document itself. It is validated against the step's own result contract, not by this schema: read that contract with prifly schema StepResult."},
	} {
		g.describe(described.def, described.field, described.text)
	}
	bundle := map[string]any{"$schema": "https://json-schema.org/draft/2020-12/schema", "$id": "urn:prifly:foundation-public:1", "title": "Pri-Fly foundation public DTO contracts", "description": "Generated shapes plus explicit F1 versions. Payload, graph, authority, quotas and cross-field semantic checks additionally run in the core. Baseline v1 schemas remain unchanged.", "x-prifly-contracts": names, "$defs": g.defs}
	if g.core {
		for def, version := range map[string]string{"runtime_RunView": prifly.CoreReadVersion, "runtime_Run": prifly.CoreStateVersion, "runtime_Preview": "core-preview/1", "runtime_CapabilityManifest": "capabilities/1", "runtime_EffectiveConfiguration": "effective-configuration/1"} {
			if _, exists := g.defs[def]; exists {
				g.property(def, "schema_version", map[string]any{"const": version})
			}
		}
		for _, def := range []string{"runtime_Run", "runtime_Preview"} {
			g.property(def, "semantics_profile", map[string]any{"const": flow.CoreProfile})
			g.property(def, "effective_configuration", map[string]any{"$ref": "#/$defs/runtime_EffectiveConfiguration"})
			shape := g.defs[def].(map[string]any)
			required := append(shape["required"].([]string), "effective_configuration")
			sort.Strings(required)
			shape["required"] = required
		}
		if _, exists := g.defs["runtime_ProfileCapabilities"]; exists {
			g.property("runtime_ProfileCapabilities", "semantics_profile", enum(flow.Profile, flow.CoreProfile))
		}
		g.property("runtime_EffectiveConfiguration", "inputs", map[string]any{"type": "object", "additionalProperties": map[string]any{"$ref": "#/$defs/runtime_ConfigurationValue"}})
		g.property("runtime_ConfigurationValue", "source", enum("package_default", "project", "run", "absent"))
		g.defs["runtime_ConfigurationValue"].(map[string]any)["oneOf"] = []any{
			map[string]any{"properties": map[string]any{"source": map[string]any{"const": "absent"}}, "not": map[string]any{"required": []string{"value"}}},
			map[string]any{"properties": map[string]any{"source": enum("package_default", "project", "run")}, "required": []string{"value"}},
		}
		// Reuse the actual admission schemas instead of maintaining a weaker
		// second set of configuration/projection constraints.
		builtins, _, err := prifly.Builtins()
		if err != nil {
			panic(err)
		}
		for name, id := range map[string]string{"runtime_Configuration": "core:schema/core-configuration", "runtime_ProjectionManifest": "core:schema/json-projection"} {
			if _, exists := g.defs[name]; !exists {
				continue
			}
			var shape map[string]any
			for _, definition := range builtins {
				if definition.Ref.ID == id {
					if err := json.Unmarshal(definition.Bytes, &shape); err != nil {
						panic(err)
					}
					break
				}
			}
			if shape == nil {
				panic("builtin schema is missing: " + id)
			}
			g.defs[name] = shape
		}
		bundle["$id"] = "urn:prifly:core-public:1"
		bundle["title"] = "Pri-Fly core workflow public DTO contracts"
		bundle["description"] = "Generated shapes for core-workflow/1 with explicit versions and pinned configuration. Payload, graph, authority, quotas and cross-field semantic checks additionally run in the core. Foundation and baseline v1 schemas remain unchanged."
		if g.invocations {
			invocationConstraints(&g)
			bundle["$id"] = "urn:prifly:core-invocation-public:2"
			bundle["title"] = "Pri-Fly core invocation public DTO contracts"
			bundle["description"] = "Scoped invocation state/read version 2, child linkage, per-invocation frontiers and local author registry. Legacy foundation, core version 1 and baseline WorkflowInvocation contracts remain unchanged. Tree ownership, pinned closure, control and budget invariants additionally run in the core."
		}
		if g.repeats {
			repeatConstraints(&g)
			bundle["$id"] = "urn:prifly:core-repeat-public:3"
			bundle["title"] = "Pri-Fly bounded repeat public DTO contracts"
			bundle["description"] = "Invocation state/read version 3 adds a bounded repeat frontier, exact business iteration identities and the latest durable decision. Earlier decisions remain in the journal. Delivered foundation, core version 1, choice and invocation version 2 bundles stay unchanged; ownership, pinned limits and atomic admission are additionally checked by the runtime."
		}
		if g.contexts {
			contextConstraints(&g)
			bundle["$id"] = "urn:prifly:core-context-public:4"
			bundle["title"] = "Pri-Fly context and check public DTO contracts"
			bundle["description"] = "Context state/read version 4, typed resources, local context transport version 2, source snapshots and check protocols. Shapes do not qualify execution capability, semantic isolation, evidence authority or a product acceptance gate. Exact ownership, data integrity, pinned limits and cross-field checks remain in runtime admission. All five delivered public bundles remain unchanged."
		}
		if g.sessions {
			sessionConstraints(&g)
			bundle["$id"] = "urn:prifly:core-session-public:5"
			bundle["title"] = "Pri-Fly assisted session public DTO contracts"
			bundle["description"] = "Session state/read version 5 records assisted execution: which authenticated principal holds an attempt, the pinned skill references it was handed, its claimed worktree and whether the host ever reported. A missing report is its own state and never an outcome. Shapes do not qualify host isolation, provider identity or a product acceptance gate; identity, claim ownership, deadlines and current controls remain runtime admission checks. All six delivered public bundles remain unchanged."
		}
		if g.waivers {
			waiverConstraints(&g)
			bundle["$id"] = "urn:prifly:core-waiver-public:6"
			bundle["title"] = "Pri-Fly quality waiver public DTO contracts"
			bundle["description"] = "Waiver state/read version 6 records an explicit refusal to require one named quality check. A waiver is not a pass and produces no missing artifact: the check stays unpassed and the reduction stays visible as completed_with_waivers. Meaningfulness checks are outside this reach entirely. Shapes do not qualify who may waive, which reductions are acceptable or a product acceptance gate; approver access, protected classes and expiry remain runtime admission checks. All seven delivered public bundles remain unchanged."
		}
		if g.guards {
			mapConstraints(&g)
			waitConstraints(&g)
			guardConstraints(&g)
			bundle["$id"] = "urn:prifly:core-guard-public:10"
			bundle["title"] = "Pri-Fly live guard public DTO contracts"
			bundle["description"] = "Guard state/read version 10 records the live rules one Run was registered with and the observations they were decided on. A guard reads only facts the Run already holds - its inputs and completed stage outputs - and watches nothing outside it. Logic is three-valued: true, false and unknown, where missing, null and false stay three different answers, and a type or read fault is recorded as an error rather than folded into unknown. A start guard gates an activation the graph has already chosen and never creates work; once the activation is open, the guard turning false does not take it back. A stop guard declares both its action and its reaction to unknown, and both refuse new ordinary work: there is no implicit fail-open. Firing creates the ordinary durable stop, released only by the ordinary explicit release; recovered facts never lift it by themselves. A true observed while the cursor is behind it is latched and cannot be erased by a later false, and while unprocessed observations exist the guarded scope admits nothing. Shapes do not qualify external sources, freshness, timers or a product acceptance gate; scope ownership, budgets and pinned definitions remain runtime admission checks. All ten delivered public bundles remain unchanged."
		}
		if g.reportedCosts {
			reportedCostConstraints(&g)
			bundle["$id"] = "urn:prifly:core-reported-cost-public:11"
			bundle["title"] = "Pri-Fly named reported cost public DTO contracts"
			bundle["description"] = "Reported-cost state/read version 11 records exact non-negative decimal amounts that named sources claimed for one Attempt. Absence is unobserved, an explicit zero remains zero, and reports from different sources remain separate. Pri-Fly does not infer a price from usage, reconcile reports, convert currencies or qualify a provider bill. The assisted host principal and authority observation retain who transmitted the claims and when. Shapes do not add provider usage, rate cards, budgets, aggregation, late adjustments or a product acceptance gate. All twelve delivered public bundles remain unchanged."
		}
		if g.artifacts {
			artifactPublicationConstraints(&g)
			bundle["$id"] = "urn:prifly:core-artifact-publication:12"
			bundle["title"] = "Pri-Fly early artifact publication public DTO contracts"
			bundle["description"] = "Artifact-publication state/read version 12 records a typed logical item only after the authority has copied and sealed the exact candidate bytes. Its ArtifactRef is distinct from the producer workspace path and from the eventual final StepResult. Exact command and logical-key retries retain the first accepted record without rereading a changed candidate. This slice does not add subscriptions, close manifests or executable per-item checks. All thirteen delivered public bundles remain unchanged."
			if g.closures {
				artifactClosureConstraints(&g)
				bundle["$id"] = "urn:prifly:core-artifact-closure:13"
				bundle["title"] = "Pri-Fly artifact closure public DTO contracts"
				bundle["description"] = "Artifact-closure state/read version 13 records one authority-sealed exact manifest for a keyed-many artifact hook. Close requires the full ordered membership, is idempotent by logical hook identity, and forbids later items without settling the producer. This slice does not add subscription cursors, stream assignments or executable per-item checks. All fourteen delivered public bundles remain unchanged."
				if g.subscriptions {
					publicationSubscriptionConstraints(&g)
					bundle["$id"] = "urn:prifly:core-publication-subscription:14"
					bundle["title"] = "Pri-Fly publication subscription public DTO contracts"
					bundle["description"] = "Publication-subscription state/read version 14 records an independent durable cursor and assignment ledger for each bounded repeat subscriber. Item, Closed and Interrupted deliveries remain distinct; a pending item stays pinned until its repeat body settles. Earlier bundles remain unchanged."
					if g.publicationChecks {
						publicationChecksConstraints(&g)
						bundle["$id"] = "urn:prifly:core-publication-checks:15"
						bundle["title"] = "Pri-Fly checked artifact publication public DTO contracts"
						bundle["description"] = "Checked artifact-publication state/read version 15 retains one sealed candidate while each declared per-item content check runs. The item becomes visible only with all passing evidence; pending candidates are not deliveries. Earlier bundles remain unchanged."
						if g.publicationNewOnly {
							publicationNewOnlyConstraints(&g)
							bundle["$id"] = "urn:prifly:core-publication-new-only:16"
							bundle["title"] = "Pri-Fly new-only publication subscription public DTO contracts"
							bundle["description"] = "New-only publication state/read version 16 records the authority event cut at which each publication wait or stream subscription began. Retained sources remain unchanged; a new-only source may consume only publications and closures committed after its durable cut. Earlier bundles remain unchanged."
							if g.publicationFailure {
								publicationFailureConstraints(&g)
								bundle["$id"] = "urn:prifly:core-publication-terminal-failure:17"
								bundle["title"] = "Pri-Fly terminal producer-failure publication contracts"
								bundle["description"] = "Publication state/read version 17 records an explicit terminal producer failure as an interruption, rather than pretending it was deadline expiry. Only source versions that opt into this policy take that route; earlier bundles remain unchanged."
								if g.actionIntents {
									actionIntentConstraints(&g)
									bundle["$id"] = "urn:prifly:core-action-intent:18"
									bundle["title"] = "Pri-Fly durable ActionIntent proposal contracts"
									bundle["description"] = "Action-intent state/read version 18 records one exact tool operation proposed by the current assisted host, including its canonical digest and a copied sealed ToolDescriptor. Proposal is not an Action Admission, delivery or external effect; it consumes no approval or grant and never dispatches an adapter. Earlier bundles remain unchanged."
									if g.actionAdmissions {
										actionAdmissionConstraints(&g)
										bundle["$id"] = "urn:prifly:core-action-admission:19"
										bundle["title"] = "Pri-Fly durable ActionAdmission contracts"
										bundle["description"] = "Action-admission state/read version 19 records one authority decision for a sealed ActionIntent and the exact control approvals consumed with it in the same SQLite transaction. It does not consume grants, create an ActionDelivery, dispatch an adapter or claim an external effect. Earlier bundles remain unchanged."
										if g.actionGrantAdmissions {
											actionGrantAdmissionConstraints(&g)
											bundle["$id"] = "urn:prifly:core-action-grant-admission:20"
											bundle["title"] = "Pri-Fly exact resource-scoped ActionGrantAdmission contracts"
											bundle["description"] = "Action-grant-admission state/read version 20 records one exact resource-scoped Grant consumed atomically with any required approval and the ActionAdmission for a sealed ActionIntent. It does not create an ActionDelivery, dispatch an adapter or claim an external effect. Version 19 remains approval-only."
											if g.actionDeliveries {
												actionDeliveryConstraints(&g)
												bundle["$id"] = "urn:prifly:core-action-delivery:21"
												bundle["title"] = "Pri-Fly prepared ActionDelivery contracts"
												bundle["description"] = "Action-delivery state/read version 21 records one prepared delivery before any adapter call. Prepared means not_started; no credential, dispatch, receipt or external effect exists. Version 20 remains admission-only."
												if g.forks {
													forkConstraints(&g)
													bundle["$id"] = "urn:prifly:core-fork:22"
													bundle["title"] = "Pri-Fly linked Run fork contracts"
													bundle["description"] = "Fork state/read version 22 records a new Core Run linked to one exact source Run version. It preserves the source unchanged, copies no approval, mutable worker state or action safety, and permits only explicit source outputs that are separately declared as new inputs. It does not add general trusted reuse, cross-project sharing or a transfer of external-effect authority."
													if g.workspaces {
														workspaceConstraints(&g)
														bundle["$id"] = "urn:prifly:core-workspace:23"
														bundle["title"] = "Pri-Fly declared repository workspace contracts"
														bundle["description"] = "Workspace state/read version 23 records the exact worktree or explicitly selected checkout handed to an assisted workspace-write host. It keeps authority scratch separate from repository files and does not create a provider, switch branches, reset, clean or remove a checkout. Earlier worktree-only session contracts remain unchanged."
														if g.workspaceTrees {
															workspaceTreeConstraints(&g)
															bundle["$id"] = "urn:prifly:core-workspace-tree:24"
															bundle["title"] = "Pri-Fly workspace tree artifact contracts"
															bundle["description"] = "Workspace-tree state/read version 24 records a declared, bounded native file manifest for an assisted repository workspace. The host reports a confined location; the runtime seals the exact files and owns all artifact references. Earlier session and workspace contracts remain unchanged."
														}
													}
												}
											}
										}
									}
								}
							}
						}
					}
				}
			}
		}
		if g.decisionState {
			decisionStateConstraints(&g)
			bundle["$id"] = "urn:prifly:core-decisions:25"
			bundle["title"] = "Pri-Fly Run decision contracts"
			bundle["description"] = "Decision state/read version 25 seals a declared catalog and its answered preflight sheet with one Run. The catalog names values only; it grants no authority, changes no graph and cannot capture an executor's undeclared native dialog. Earlier bundles remain unchanged."
		}
		if g.neutralStart {
			neutralStartConstraints(&g)
			bundle["$id"] = "urn:prifly:core-neutral-start:26"
			bundle["title"] = "Pri-Fly neutral Start contracts"
			bundle["description"] = "Start v2 admits exact workflow, typed inputs and policy without a synthetic RunBrief. State/read 26 preserve its absence; prior contracts still require a brief. ExecutionEnvelope v1 remains unchanged and does not contain a brief field."
		}
		if g.timedSessions {
			timedSessionConstraints(&g)
			bundle["$id"] = "urn:prifly:core-timed-session:27"
			bundle["title"] = "Pri-Fly timed assisted session contracts"
			bundle["description"] = "State/read 27 preserves the remaining active work budget separately from declared decision waiting. Session 6 binds each delivery to its original envelope, decision context, generation and effective timing; legacy session 5 keeps its absolute deadline even in the same Run. Cooperative handover fences delivery through Core APIs, not the host process. Prior bundles remain unchanged."
		}
		if g.routedSessions {
			routedSessionConstraints(&g)
			bundle["$id"] = "urn:prifly:core-routed-session:28"
			bundle["title"] = "Pri-Fly routed assisted session contracts"
			bundle["description"] = "State/read 28 hands every assisted step of a Run the same session 7 contract. A task names the StepResult verdicts its own node routes, so an executor no longer picks a legal verdict the graph cannot receive, and it names the deadline actually in force, whether the step declared session limits or inherited the runtime default. An absent deadline is absent rather than an empty string. Route targets, the rest of the graph and every prior bundle remain unchanged."
		}
		if g.effectsSessions {
			effectsSessionConstraints(&g)
			bundle["$id"] = "urn:prifly:core-effects-session:29"
			bundle["title"] = "Pri-Fly enforced assisted effects contracts"
			bundle["description"] = "State/read 29 records, on the handoff of a step permitted no workspace effect, how each workspace the Run holds stood when the step began, and refuses the step's report with effect_not_permitted if one changed. The boundary that permitted_effects named since state 23 held by the executor's discipline alone; a dependent session paid for theirs with a reverted patch and a second test run. Session 7 tasks and submissions, route targets and every prior bundle remain unchanged."
		}
		if g.materializedSessions {
			materializedSessionConstraints(&g)
			bundle["$id"] = "urn:prifly:core-materialized-session:30"
			bundle["title"] = "Pri-Fly materialize-only tree and run failure contracts"
			bundle["description"] = "State/read 30 lets a read-only assisted step be handed a captured tree: the handoff records the entries the engine materialized so settlement takes back exactly those, and the read view of a failed or cancelled Run names the diagnostic that stopped it. Session 7 tasks and submissions are unchanged."
		}
		if g.stageWork {
			stageWorkConstraints(&g)
			bundle["$id"] = "urn:prifly:core-stage-work:31"
			bundle["title"] = "Pri-Fly named stage work contracts"
			bundle["description"] = "Read 31 answers what work a ready stage holds — an assisted step, a program the driver runs inside the call, or a control stage — so a host chooses how to call the driver before calling it. Reading names the work without doing it; session 7 tasks and submissions are unchanged."
		}
		if g.environmentSources {
			environmentSourceConstraints(&g)
			bundle["$id"] = "urn:prifly:core-environment-source:32"
			bundle["title"] = "Pri-Fly declared execution value source contracts"
			bundle["description"] = "State/read 32 lets a sealed executor config name where a value comes from — an environment variable of the caller, a whole file, or one key of a NAME=value file — instead of carrying the value. The engine reads it at the moment the program starts, so nothing enters the Run, its digests or any document made from them, and a source that is absent or empty refuses the start by name rather than letting the program fail on authentication. A Run whose owner named no source is unchanged, and the next action, the preview and the step read keep their 31 contracts."
		}
		// A profile enables every profile before it, so the block that runs
		// last is the one that names the bundle. These are in ladder order for
		// that reason: out of order, 34 and 35 were published carrying 33's
		// identity, and 35 pinned the Run state to 34.
		if g.programEnvironment {
			programEnvironmentConstraints(&g)
			bundle["$id"] = "urn:prifly:core-program-environment:33"
			bundle["title"] = "Pri-Fly named program environment contracts"
			bundle["description"] = "Read 33 answers, for a ready stage whose work is a program, what that program would be given: every variable by name and, for a value read at dispatch, the place it comes from. Never a value. The answer is read from the configuration the Run sealed at its start, so a machine-local setting changed afterwards is visibly not part of this Run. It mints no state version: nothing new is recorded, every Run that can describe a program stage answers under it whatever version its state was sealed at, and the published capability document caps state_versions at 32 entries this build already fills. State, read, preview and step read keep the 32 contracts, and session 7 tasks and submissions are unchanged."
		}
		if g.modelProfiles {
			modelProfileConstraints(&g)
			bundle["$id"] = "urn:prifly:core-model-profile:34"
			bundle["title"] = "Pri-Fly declared model profile contracts"
			bundle["description"] = "A task names the profile of model its step's author asked for, read from the sealed plan rather than stored a second time: two places for one fact are two places it can disagree. The declaration is a property of the step, so the handoff is unchanged and no Run records it. Nothing here selects a model -- an assisted session exists before the Run and this authority holds no channel to it -- so the declaration travels to the host and what the host did with it is reported, never inferred. Every prior bundle describes the task without this field, byte for byte."
		}
		if g.profileTranslations {
			profileTranslationConstraints(&g)
			bundle["$id"] = "urn:prifly:core-profile-translation:35"
			bundle["title"] = "Pri-Fly sealed model profile translation contracts"
			bundle["description"] = "State/read 35 seals what the project decided a declared model profile name means for the host a Run was started with, and the task carries it beside the declaration with the source that said so. The values are opaque: this authority checks their shape, hands them to the host and reads no meaning from them -- selecting a model remains something it cannot do and does not claim. A machine-local edit made after the start is visibly not part of the Run, the same way the machine's environment already is. Every prior bundle describes the Run and the task without these fields, byte for byte."
		}
		if g.projectTitles {
			bundle["$id"] = "urn:prifly:core-project-title:37"
			bundle["title"] = "Pri-Fly sealed Project title contracts"
			bundle["description"] = "State/read 37 seals the optional human-facing Project title from the execution profile with a new Run. A renamed profile therefore does not rewrite prior Run history; a Run without a title remains explicitly unnamed."
		}
		if g.runFinish {
			runFinishConstraints(&g)
			bundle["$id"] = "urn:prifly:core-run-finish:36"
			bundle["title"] = "Pri-Fly named Run finish contracts"
			bundle["description"] = "Next 36 answers, for a Run that reached an outcome, where its graph stopped: the invocation, the finish stage and that stage's outcome, and -- where the sealed plan's own routing names exactly one such edge among the stages the Run settled -- the stage and verdict that reached it. Both halves were held already, the activation in the state and the edge in the plan, and a host that wanted the reason for an outcome ordered activations by hand and then opened the workflow source. An edge this build cannot name without choosing between candidates is absent rather than guessed, and absent means not named rather than none. It mints no state version: nothing is recorded and the answer is derived at read time, so a Run started before this build answers under it too. State, read, preview and step read keep the 35 contracts, and session 7 tasks and submissions are unchanged."
		}
		if g.recovery {
			recoveryConstraints(&g)
			bundle["$id"] = "urn:prifly:core-recovery:38"
			bundle["title"] = "Pri-Fly failed-stage recovery contracts"
			bundle["description"] = "State/read 38 records exact source evidence in a distinct linked Run. Reused gates remain source Attempts, while only work after the failed frontier is executed in the new Run. Previous state, read and event editions remain unchanged."
		}
		if g.externalWrite {
			externalWriteConstraints(&g)
			bundle["$id"] = "urn:prifly:core-external-write:39"
			bundle["title"] = "Pri-Fly declared external write contracts"
			bundle["description"] = "State/read 39 lets an assisted step declare that it changes a system this authority does not observe, and bound what it may change: the system, the changing operations and the exact target. The handoff carries that boundary to the host as the permission it acts under, verbatim -- the engine reaches nothing, receipts nothing and reads no meaning from the values, so nothing here is evidence that the change happened. Operations name changes only; reading the same system is not a change, needs no permission from here, and its absence forbids nothing. A step declaring the class without a boundary is refused, and so is one declaring a repeatable retry class, because a blind second attempt writes twice. Every prior bundle describes the handoff without this field, byte for byte."
		}
		if g.continuation {
			continuationConstraints(&g)
			bundle["$id"] = "urn:prifly:core-continuation:40"
			bundle["title"] = "Pri-Fly declared continuation contracts"
			bundle["description"] = "State/read 40 carries what a workflow declares about continuing its work. The read names the Run's last accepted checkpoint -- the output a stage declared as the workflow's checkpoint, whose content is the author's and is never read here. A continuation takes exactly the inputs its workflow declares from the Run it continues and takes over that Run's claimed tree as it was left, so recovery/2 records no commit: the tree is the source's own. recovery/1 keeps the commit it chose its tree by. Every prior bundle is unchanged, byte for byte."
		}
		if g.nextHandoff {
			nextHandoffConstraints(&g)
			bundle["$id"] = "urn:prifly:core-next-handoff:41"
			bundle["title"] = "Pri-Fly next-action handoff contracts"
			bundle["description"] = "Next 41 hands a Run to an executor that has none of the history before it: the accepted result that led to the current action -- after a blocked, the reason the step handed over -- the Run's last accepted checkpoint, the bounded repeats the action runs inside with the limit this Run applies and where the workflow goes when it is reached, and, once the Run has ended, the installed workflows that declare they continue it. Everything is derived at read time from what the Run and the installed packages already hold, so it mints no state version and the states that answered 36 answer 41. State, read, preview and step read keep the 40 contracts."
		}
		if g.awaitingHost {
			awaitingHostConstraints(&g)
			bundle["$id"] = "urn:prifly:core-next-awaiting-host:42"
			bundle["title"] = "Pri-Fly next-action awaiting-host contracts"
			bundle["description"] = "Next 42 carries everything 41 does and names a task waiting for its host as the action awaiting_host, with the command that takes it, where 41 answered idle. It also names what each step of the Run declared it may change -- effects class, retry class and an external write's boundary -- from the sealed definitions, and what the step of the current action declares. Declarations, never observations. Derived at read time, so it mints no state version: the states that answered 41 answer 42. State, read, preview and step read keep the 40 contracts, and every earlier bundle is unchanged, byte for byte."
		}
		if g.questions {
			questionConstraints(&g)
			bundle["$id"] = "urn:prifly:core-questions:41"
			bundle["title"] = "Pri-Fly answered-questions contracts"
			bundle["description"] = "State/read 41 records, for every assisted report of a project Run, the questions the step met during the attempt and how each was answered: the question, the answer and its basis -- a decision the Run declares, an input of the step, the instructions it was handed, a person in the session or the executor's own judgement. The task says question_report required and a report without answered_questions is refused; an empty list is the host saying there were none. The list is the host's statement, kept on the attempt apart from the decision journal: it is no DecisionRecord, no Approval and no evidence of who answered. A runtime decision's record also keeps when it was requested, so the wait for its answer is measured. Next keeps 42 and every earlier bundle is unchanged, byte for byte."
		}
		if g.resources {
			g.property("runtime_Run", "schema_version", map[string]any{"const": prifly.CoreResourceStateVersion})
			g.property("runtime_RunView", "schema_version", map[string]any{"const": prifly.CoreResourceReadVersion})
			name := map[string]any{"type": "string", "pattern": "^[a-z][a-z0-9_-]{0,63}$"}
			g.property("runtime_Run", "stage_resources", map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "array", "items": name, "minItems": 1}})
			g.property("runtime_Run", "resource_limits", map[string]any{"type": "object", "propertyNames": name, "additionalProperties": map[string]any{"type": "integer", "minimum": 1, "maximum": prifly.MaxResourceLimit}})
			g.describe("runtime_Run", "stage_resources", "For each stage of the root workflow, the exclusive resources its attempts hold, and every attempt inside a call it makes. The names are the project's; the engine reads no meaning into them.")
			g.describe("runtime_Run", "resource_limits", "How many attempts of the whole authority may hold each resource at once, as this Run was started with. An attempt whose resource is full is refused as resource_busy and admitted on a later drive once a holder settles.")
			bundle["$id"] = "urn:prifly:core-resources:42"
			bundle["title"] = "Pri-Fly exclusive-resource contracts"
			bundle["description"] = "State/read 42 seals which root stages of a Run hold which exclusive resources, and each limit. An attempt of such a stage, or inside a call it makes, is admitted only while each of its resources has fewer holders than the limit among the attempts of every Run of the authority; otherwise it is refused as resource_busy, naming a holder, and nothing runs. Resource names are the project's and carry no meaning here. Next keeps 42 and every earlier bundle is unchanged, byte for byte."
		}
		if g.liveOutput {
			g.property("runtime_Run", "schema_version", map[string]any{"const": prifly.CoreLiveOutputStateVersion})
			g.property("runtime_RunView", "schema_version", map[string]any{"const": prifly.CoreLiveOutputReadVersion})
			g.property("runtime_ExecutorConfig", "output_limit_bytes", map[string]any{"type": "integer", "minimum": 1, "maximum": prifly.MaxProgramOutputBytes})
			g.describe("runtime_ExecutorConfig", "live_output", "The program's stdout and stderr are opened to readers of the Run while it works: the newest 64 KiB of each, kept beside the Run, never a transcript and never its result. Absent: nothing of its output is readable beside the Run.")
			g.describe("runtime_ExecutorConfig", "output_limit_bytes", "How much the program may print to each of stdout and stderr before it is stopped for it. Absent keeps 64 KiB.")
			bundle["$id"] = "urn:prifly:core-live-output:43"
			bundle["title"] = "Pri-Fly program live-output contracts"
			bundle["description"] = "State/read 43 seals, in a program's executor config, whether its stdout and stderr are opened to readers of the Run and how much it may print per stream. A Run is sealed at 43 only when an executor declares either. The output itself is not Run state: the newest bytes are kept beside the Run and read as program-output-read/1. Next keeps 42 and every earlier bundle is unchanged, byte for byte."
		}
		if g.taskQueue {
			g.property("runtime_Run", "schema_version", map[string]any{"const": prifly.CoreQueueStateVersion})
			g.property("runtime_RunView", "schema_version", map[string]any{"const": prifly.CoreQueueReadVersion})
			for _, contract := range []string{"QueueTaskBinding", "QueueTaskSummary", "QueueLaunchIntent"} {
				raw, err := flow.ProtocolSchema(contract)
				if err != nil {
					panic(err)
				}
				var binding map[string]any
				if err := json.Unmarshal(raw, &binding); err != nil {
					panic(err)
				}
				for name, def := range binding["$defs"].(map[string]any) {
					g.defs[name] = def
				}
			}
			g.property("runtime_Run", "queue_task", map[string]any{"$ref": "#/$defs/QueueTaskBinding"})
			g.property("runtime_Run", "queue_request_bytes", map[string]any{"type": "string", "minLength": 1, "contentEncoding": "base64", "pattern": "^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$"})
			def := g.defs["runtime_Run"].(map[string]any)
			def["required"] = append(def["required"].([]string), "queue_task", "queue_request_bytes")
			g.property("projectwire_LaunchSummary", "schema_version", map[string]any{"const": "project-launch-summary/4"})
			g.property("projectwire_LaunchSummary", "queue_task", map[string]any{"$ref": "#/$defs/QueueTaskSelection"})
			summaryDef := g.defs["projectwire_LaunchSummary"].(map[string]any)
			delete(summaryDef["properties"].(map[string]any), "epic_task")
			delete(g.defs, "projectwire_EpicLaunchReview")
			summaryDef["required"] = append(summaryDef["required"].([]string), "review_digest")
			g.property("projectwire_StartResult", "schema_version", map[string]any{"const": "project-start/4"})
			g.property("projectwire_StartResult", "queue_task", map[string]any{"$ref": "#/$defs/QueueTaskBinding"})
			g.property("projectwire_StartResult", "launch_summary", map[string]any{"$ref": "#/$defs/ProjectLaunchSummaryV4"})
			for _, name := range []string{"projectwire_LaunchSummary", "projectwire_StartResult"} {
				def := g.defs[name].(map[string]any)
				def["required"] = append(def["required"].([]string), "queue_task", "author_package", "build_key")
			}
			def = g.defs["projectwire_StartResult"].(map[string]any)
			def["required"] = append(def["required"].([]string), "launch_summary", "run_id", "next_command")
			g.property("projectwire_QueueCommand", "schema_version", map[string]any{"const": "project-queue-command/1"})
			g.property("projectwire_QueueCommand", "operation", enum("add", "update", "claim-next", "release", "complete", "reconcile"))
			g.property("projectwire_QueueCommand", "result", map[string]any{"oneOf": []any{map[string]any{"$ref": "#/$defs/QueueTaskSummary"}, map[string]any{"$ref": "#/$defs/QueueLaunchIntent"}}})

			bundle["$id"] = "urn:prifly:core-task-queue:44"
			bundle["title"] = "Pri-Fly queue-bound Run contracts"
			bundle["description"] = "State/read 44 requires the immutable queue task selection and launch intent admitted with this Run. Ordinary Runs retain their previous contract. Queue ownership is local and does not change the Run outcome."
		}

		if g.waits && !g.guards {
			mapConstraints(&g)
			waitConstraints(&g)
			bundle["$id"] = "urn:prifly:core-wait-public:9"
			bundle["title"] = "Pri-Fly wait registration public DTO contracts"
			bundle["description"] = "Wait state/read version 9 records a durable promise that one exact signal may resolve one exact wait, and an inbox of what actually arrived. A registration is reserved before it is active, and a reserved one routes nothing. A wait resolves exactly once, on an event or on expiry, and expiry creates no event: a timeout is the absence of a signal, never a manufactured one. A refused delivery is kept with its reason, because never arriving and arriving unusable are different answers. The nonce correlates a signal to a wait and is not authentication; who may speak is the source adapter's question. Received time is the authority's and is what deadlines are judged by. Shapes do not qualify durable wakeup, timer ownership or a product acceptance gate; correlation, generation, caps and pinned definitions remain runtime admission checks. All nine delivered public bundles remain unchanged."
		}
		if g.maps && !g.waits && !g.guards {
			mapConstraints(&g)
			bundle["$id"] = "urn:prifly:core-map-public:8"
			bundle["title"] = "Pri-Fly sealed collection public DTO contracts"
			bundle["description"] = "Map state/read version 8 records a fan-out whose branches were derived from a collection sealed before anything was admitted: one entry per item, each carrying its typed identity, its position in the sealed collection and the artifact cut from it. A position is evidence about the collection, never a business identity, and the number 1 is not the string \"1\". An empty collection seals nothing and takes its own declared route rather than a join verdict about no branches. Shapes do not qualify simultaneity, item isolation or a product acceptance gate; the sealed identities, the declared item cap, budgets and pinned definitions remain runtime admission checks. All eight delivered public bundles remain unchanged."
		}
		if g.parallel && !g.maps {
			parallelConstraints(&g)
			bundle["$id"] = "urn:prifly:core-parallel-public:7"
			bundle["title"] = "Pri-Fly branch fan-out public DTO contracts"
			bundle["description"] = "Parallel state/read version 7 records a fan-out as ordinary branch invocations and one durable join decision per settled branch. A satisfied join is not a successful outcome and a decision is evidence about one exact branch, never an instruction to run it again. This profile enters the declared branches one at a time, so a branch left out of a decided join was never entered rather than cancelled, and that disposition is recorded. Shapes do not qualify simultaneity, branch isolation or a product acceptance gate; the sealed branch order, budgets and pinned definitions remain runtime admission checks. All eight delivered public bundles remain unchanged."
		}
	} else {
		g.property("runtime_TelemetryQuery", "mode", enum("catalog", "records", "aggregate"))
		g.property("runtime_TelemetryQuery", "limit", map[string]any{"type": "integer", "minimum": 1, "maximum": 1000})
		g.property("runtime_TelemetryQuery", "cut", map[string]any{"type": "integer", "minimum": 0, "maximum": 9007199254740991})
		g.property("runtime_PublishCommand", "kind", enum("state", "event"))
		// Value became omitempty only so the v2 artifact variant can forbid it.
		// The delivered v1 state/event command still requires it byte-for-byte.
		publish := g.defs["runtime_PublishCommand"].(map[string]any)
		required := append(publish["required"].([]string), "value")
		sort.Strings(required)
		publish["required"] = required
		g.property("runtime_PublishCommand", "expected_state_version", map[string]any{"type": "integer", "minimum": 0, "maximum": 9007199254740991})
		g.defs["runtime_PublishCommand"].(map[string]any)["oneOf"] = []any{
			map[string]any{"properties": map[string]any{"kind": map[string]any{"const": "state"}}, "required": []string{"expected_state_version"}, "not": map[string]any{"required": []string{"event_key"}}},
			map[string]any{"properties": map[string]any{"kind": map[string]any{"const": "event"}, "event_key": map[string]any{"type": "string", "pattern": "^[A-Za-z][A-Za-z0-9._:/-]{0,127}$"}}, "required": []string{"event_key"}, "not": map[string]any{"required": []string{"expected_state_version"}}},
		}
		g.property("runtime_NextView", "admission", map[string]any{"const": false})
		g.property("runtime_NextView", "read_only", map[string]any{"const": true})
	}
	emit(bundle)
}

func emit(bundle map[string]any) {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(bundle); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// Choice decisions have their own contract; extending the delivered core Run
// bundle would silently change its meaning for P2-01 readers.
func choiceSchema() map[string]any {
	g := generator{defs: map[string]any{}, core: true}
	g.defs["ChoiceDecision"] = g.schema(reflect.TypeFor[prifly.ChoiceDecision]())
	for _, name := range []string{"FieldRef", "ImmutableRef", "ArtifactRef", "Timestamp"} {
		data, err := flow.ProtocolSchema(name)
		if err != nil {
			panic(err)
		}
		var source struct {
			Defs map[string]any `json:"$defs"`
		}
		if err := json.Unmarshal(data, &source); err != nil {
			panic(err)
		}
		for key, value := range source.Defs {
			g.defs[key] = value
		}
	}
	ref := func(name string) map[string]any { return map[string]any{"$ref": "#/$defs/" + name} }
	g.defs["flow_Ref"] = ref("ImmutableRef")
	g.defs["runtime_ArtifactRef"] = ref("ArtifactRef")
	// iteration_output is not part of P2-02. Keep the original schema intact.
	field := g.defs["FieldRef"].(map[string]any)
	field["oneOf"] = field["oneOf"].([]any)[:2]
	g.defs["flow_FieldRef"] = ref("FieldRef")
	g.property("runtime_ChoiceDecision", "schema_version", map[string]any{"const": prifly.ChoiceDecisionVersion})
	for _, name := range []string{"id", "run_id", "workflow_invocation_id", "stage_activation_id", "stage_id", "branch_id", "next_stage_id", "failure"} {
		g.property("runtime_ChoiceDecision", name, ref("Identifier"))
	}
	g.property("runtime_ChoiceDecision", "failure_path", ref("Pointer"))
	g.property("runtime_ChoiceDecision", "selection", enum("exclusive", "first_match"))
	g.property("runtime_ChoiceDecision", "route", enum("branch", "default", "on_unknown", "on_error", "failed"))
	g.property("runtime_ChoiceDecision", "evaluations", map[string]any{"type": "array", "items": ref("runtime_ChoiceEvaluation"), "minItems": 1, "maxItems": 64})
	g.property("runtime_ChoiceDecision", "inputs", map[string]any{"type": "array", "items": ref("runtime_ChoiceInput"), "maxItems": 512})
	g.property("runtime_ChoiceEvaluation", "branch_id", ref("Identifier"))
	g.property("runtime_ChoiceEvaluation", "result", enum("true", "false", "unknown", "error", "not_evaluated"))
	g.property("runtime_ChoiceInput", "source_ref", ref("ArtifactRef"))
	g.property("runtime_ChoiceInput", "producer_activation_id", ref("Identifier"))
	g.property("runtime_ChoiceInput", "availability", enum("present", "absent", "unavailable"))
	g.defs["runtime_ChoiceInput"].(map[string]any)["if"] = map[string]any{"properties": map[string]any{"availability": map[string]any{"const": "present"}}}
	g.defs["runtime_ChoiceInput"].(map[string]any)["then"] = map[string]any{"required": []string{"source_ref"}}
	g.property("runtime_Observation", "utc", ref("Timestamp"))
	g.property("runtime_Observation", "session", ref("Identifier"))
	g.property("runtime_Observation", "monotonic_ms", map[string]any{"type": "integer", "minimum": 0, "maximum": 9007199254740991})
	variants := []any{}
	for _, route := range []string{"branch", "default", "on_unknown", "on_error", "failed"} {
		variant := map[string]any{"properties": map[string]any{"route": map[string]any{"const": route}}}
		required, forbidden := []string{}, []any{}
		for _, name := range []string{"branch_id", "next_stage_id", "failure", "failure_path"} {
			allowed := name == "branch_id" && route == "branch" || name == "next_stage_id" && route != "failed" || (name == "failure" || name == "failure_path") && (route == "on_error" || route == "failed")
			if allowed && name != "failure_path" {
				required = append(required, name)
			} else if !allowed {
				forbidden = append(forbidden, map[string]any{"required": []string{name}})
			}
		}
		variant["required"] = required
		variant["not"] = map[string]any{"anyOf": forbidden}
		if route == "on_error" {
			variant["properties"].(map[string]any)["failure"] = map[string]any{"not": enum("condition_unknown", "no_transition")}
		}
		variants = append(variants, variant)
	}
	g.defs["runtime_ChoiceDecision"].(map[string]any)["oneOf"] = variants
	return map[string]any{"$schema": "https://json-schema.org/draft/2020-12/schema", "$id": "urn:prifly:choice-decision:1", "title": "Pri-Fly choice decision", "description": "Core decision event payload with ordered branch trace and exact input references. Route/activation ownership and atomic commit are enforced by the runtime.", "x-prifly-contracts": []string{"ChoiceDecision"}, "$ref": "#/$defs/ChoiceDecision", "$defs": g.defs}
}

func claimOwnershipSchema() ([]byte, error) {
	g := generator{defs: map[string]any{}}
	root := g.schema(reflect.TypeFor[prifly.ClaimOwnershipDiagnostics]())
	g.defs["runtime_ClaimOwnershipDiagnostics"].(map[string]any)["properties"].(map[string]any)["schema_version"] = map[string]any{"const": "claim-ownership-diagnostics/1"}
	root["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	root["$id"] = "urn:prifly:claim-ownership-diagnostics:1"
	g.defs["ClaimOwnershipDiagnostics"] = map[string]any{"$ref": "#/$defs/runtime_ClaimOwnershipDiagnostics"}
	root["x-prifly-contracts"] = []string{"ClaimOwnershipDiagnostics"}
	root["$defs"] = g.defs
	return json.MarshalIndent(root, "", "  ")
}

func storageBudgetSchema(contract, slug string, typ reflect.Type) ([]byte, error) {
	g := generator{defs: map[string]any{}}
	root := g.schema(typ)
	versions := map[string]string{"runtime_StorageBudgetStatus": "storage-budget-status/1", "runtime_StorageBudgetReview": "storage-budget-review/1", "runtime_StorageBudgetResult": "storage-budget-result/1", "local_AuthorityStorageBudget": "authority-storage-budget/1"}
	for name, version := range versions {
		if raw, ok := g.defs[name]; ok {
			definition := raw.(map[string]any)
			properties := definition["properties"].(map[string]any)
			properties["schema_version"] = map[string]any{"const": version}
		}
	}
	if raw, ok := g.defs["local_AuthorityStorageBudget"]; ok {
		properties := raw.(map[string]any)["properties"].(map[string]any)
		for _, name := range []string{"limit_bytes", "previous_limit_bytes"} {
			properties[name] = map[string]any{"type": "integer", "minimum": local.MinStorageBudgetBytes, "maximum": local.MaxStorageBudgetBytes}
		}
		properties["generation"] = map[string]any{"type": "integer", "minimum": 0, "maximum": 9007199254740991}
		properties["source"] = enum("default", "legacy_default", "bootstrap", "owner")
		properties["bootstrap_storage_version"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 10}
	}
	if raw, ok := g.defs["runtime_StorageBudgetStatus"]; ok {
		raw.(map[string]any)["properties"].(map[string]any)["measurement"] = enum("known", "unknown")
	}
	if raw, ok := g.defs["runtime_StorageBudgetReview"]; ok {
		properties := raw.(map[string]any)["properties"].(map[string]any)
		properties["storage_to_version"] = map[string]any{"const": 10}
		properties["target_bytes"] = map[string]any{"type": "integer", "minimum": local.MinStorageBudgetBytes, "maximum": local.MaxStorageBudgetBytes}
		properties["review_digest"] = map[string]any{"type": "string", "pattern": "^sha256:[a-f0-9]{64}$"}
	}
	name := typ.PkgPath()
	name = name[strings.LastIndex(name, "/")+1:] + "_" + typ.Name()
	g.defs[contract] = map[string]any{"$ref": "#/$defs/" + name}
	root["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	root["$id"] = "urn:prifly:" + slug + ":1"
	root["x-prifly-contracts"] = []string{contract}
	root["$ref"] = "#/$defs/" + contract
	root["$defs"] = g.defs
	return json.MarshalIndent(root, "", "  ")
}
