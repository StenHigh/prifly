package runtime

import (
	_ "embed"
	"encoding/json"
	"slices"

	"github.com/stenhigh/prifly/internal/flow"
)

//go:embed run-retirement.schema.json
var runRetirementContracts []byte

//go:embed storage-budget-status.schema.json
var storageBudgetStatusContracts []byte

//go:embed storage-budget-review.schema.json
var storageBudgetReviewContracts []byte

//go:embed storage-budget-result.schema.json
var storageBudgetResultContracts []byte

//go:embed authority-storage-budget.schema.json
var authorityStorageBudgetContracts []byte

//go:embed public.schema.json
var publicContracts []byte

//go:embed core-public.schema.json
var corePublicContracts []byte

//go:embed choice-decision-v2.schema.json
var choiceDecisionV2Contracts []byte

//go:embed choice-decision.schema.json
var choiceContracts []byte

//go:embed invocations.schema.json
var invocationPublicContracts []byte

//go:embed repeats.schema.json
var repeatPublicContracts []byte

//go:embed contexts.schema.json
var contextPublicContracts []byte

//go:embed sessions.schema.json
var sessionPublicContracts []byte

//go:embed waivers.schema.json
var waiverPublicContracts []byte

//go:embed parallel.schema.json
var parallelPublicContracts []byte

// Everything below this line ships the same way the bundles above do. A bundle
// that is generated and drift-checked but never embedded is a contract the tool
// announces and then cannot produce; three had accumulated that way before a
// test compared the files on disk against what this function can reach.
//
//go:embed map.schema.json
var mapPublicContracts []byte

//go:embed wait.schema.json
var waitPublicContracts []byte

//go:embed guards.schema.json
var guardPublicContracts []byte

//go:embed reported-cost.schema.json
var reportedCostPublicContracts []byte

//go:embed artifact-publication.schema.json
var artifactPublicationPublicContracts []byte

//go:embed artifact-closure.schema.json
var artifactClosurePublicContracts []byte

//go:embed publication-subscription.schema.json
var publicationSubscriptionPublicContracts []byte

//go:embed publication-checks.schema.json
var publicationChecksPublicContracts []byte

//go:embed publication-new-only.schema.json
var publicationNewOnlyPublicContracts []byte

//go:embed publication-failure.schema.json
var publicationFailurePublicContracts []byte

//go:embed action-intent.schema.json
var actionIntentPublicContracts []byte

//go:embed action-admission.schema.json
var actionAdmissionPublicContracts []byte

//go:embed action-grant-admission.schema.json
var actionGrantAdmissionPublicContracts []byte

//go:embed action-delivery.schema.json
var actionDeliveryPublicContracts []byte

//go:embed fork.schema.json
var forkPublicContracts []byte

//go:embed workspace.schema.json
var workspacePublicContracts []byte

//go:embed workspace-tree.schema.json
var workspaceTreePublicContracts []byte

//go:embed decision-state.schema.json
var decisionStatePublicContracts []byte

//go:embed run-decisions.schema.json
var runDecisionPublicContracts []byte

//go:embed neutral-start.schema.json
var neutralStartPublicContracts []byte

//go:embed timed-session.schema.json
var timedSessionPublicContracts []byte

//go:embed routed-session.schema.json
var routedSessionPublicContracts []byte

//go:embed effects-session.schema.json
var effectsSessionPublicContracts []byte

//go:embed materialized-session.schema.json
var materializedSessionPublicContracts []byte

//go:embed stage-work.schema.json
var stageWorkPublicContracts []byte

//go:embed environment-source.schema.json
var environmentSourcePublicContracts []byte

//go:embed program-environment.schema.json
var programEnvironmentPublicContracts []byte

//go:embed model-profile.schema.json
var modelProfilePublicContracts []byte

//go:embed profile-translation.schema.json
var profileTranslationPublicContracts []byte

//go:embed run-finish.schema.json
var runFinishPublicContracts []byte

//go:embed external-write.schema.json
var externalWritePublicContracts []byte

//go:embed continuation.schema.json
var continuationPublicContracts []byte

//go:embed questions.schema.json
var questionPublicContracts []byte

//go:embed live-output.schema.json
var liveOutputPublicContracts []byte

//go:embed task-queue.schema.json
var taskQueuePublicContracts []byte

//go:embed resources.schema.json
var resourcePublicContracts []byte

//go:embed next-handoff.schema.json
var nextHandoffPublicContracts []byte

//go:embed next-awaiting-host.schema.json
var nextAwaitingHostPublicContracts []byte

//go:embed recovery.schema.json
var recoveryPublicContracts []byte

// PublicSchema selects a named contract from its versioned public bundle.
// Baseline contracts (including RunSnapshot v1) remain in flow.ProtocolSchema.
// publicBundles is the ordered set PublicSchema searches. Listing and lookup
// read the same set, so a listed name always resolves.
//
//go:embed project-owned-naming.schema.json
var projectOwnedNamingContracts []byte

//go:embed worktree-naming.schema.json
var worktreeNamingContracts []byte

//go:embed workflow-composition.schema.json
var workflowCompositionContracts []byte

//go:embed workflow-composition-points.schema.json
var workflowCompositionPointsContracts []byte

//go:embed light.schema.json
var lightContracts []byte

//go:embed owner-attempt.schema.json
var ownerAttemptContracts []byte

//go:embed test-offload.schema.json
var testOffloadContracts []byte

//go:embed schema-migration.schema.json
var schemaMigrationPublicContracts []byte

//go:embed project-schema-migration.schema.json
var projectSchemaMigrationPublicContracts []byte

//go:embed launch-schema-migration.schema.json
var launchSchemaMigrationPublicContracts []byte

//go:embed epic-orchestration.schema.json
var epicOrchestrationPublicContracts []byte

//go:embed epic-parallelism.schema.json
var epicParallelismPublicContracts []byte

//go:embed epic-command-v2.schema.json
var epicCommandV2Contracts []byte

//go:embed epic-names.schema.json
var epicNamesContracts []byte

//go:embed attachments.schema.json
var attachmentContracts []byte

func publicBundles() [][]byte {
	return append(historicalPublicBundles(), choiceDecisionV2Contracts, workflowCompositionContracts, workflowCompositionPointsContracts, projectOwnedNamingContracts, schemaMigrationPublicContracts, projectSchemaMigrationPublicContracts, launchSchemaMigrationPublicContracts, epicOrchestrationPublicContracts, epicCommandV2Contracts, epicParallelismPublicContracts, epicNamesContracts, ownerAttemptContracts, testOffloadContracts, attachmentContracts, runRetirementContracts)
}

func historicalPublicBundles() [][]byte {
	return [][]byte{publicContracts, corePublicContracts, choiceContracts, invocationPublicContracts, repeatPublicContracts, contextPublicContracts, sessionPublicContracts, waiverPublicContracts, parallelPublicContracts, mapPublicContracts, waitPublicContracts, guardPublicContracts, reportedCostPublicContracts, artifactPublicationPublicContracts, artifactClosurePublicContracts, publicationSubscriptionPublicContracts, publicationChecksPublicContracts, publicationNewOnlyPublicContracts, publicationFailurePublicContracts, actionIntentPublicContracts, actionAdmissionPublicContracts, actionGrantAdmissionPublicContracts, actionDeliveryPublicContracts, forkPublicContracts, workspacePublicContracts, workspaceTreePublicContracts, decisionStatePublicContracts, runDecisionPublicContracts, neutralStartPublicContracts, executionBindingPublicContracts, timedSessionPublicContracts, routedSessionPublicContracts, effectsSessionPublicContracts, materializedSessionPublicContracts, stageWorkPublicContracts, environmentSourcePublicContracts, programEnvironmentPublicContracts, modelProfilePublicContracts, profileTranslationPublicContracts, runFinishPublicContracts, recoveryPublicContracts, externalWritePublicContracts, continuationPublicContracts, nextHandoffPublicContracts, nextAwaitingHostPublicContracts, questionPublicContracts, resourcePublicContracts, executionBindingSourceContracts, programProgressContracts, executionBindingOutputContracts, liveOutputPublicContracts, taskQueuePublicContracts, ClaimOwnershipSchema, storageBudgetStatusContracts, storageBudgetReviewContracts, storageBudgetResultContracts, authorityStorageBudgetContracts, worktreeNamingContracts, lightContracts}
}

// PublicSchemaNames lists every contract PublicSchema answers for.
func PublicSchemaNames() ([]string, error) {
	names := []string{}
	for _, content := range publicBundles() {
		var bundle map[string]json.RawMessage
		if err := json.Unmarshal(content, &bundle); err != nil {
			return nil, err
		}
		var bundled []string
		if err := json.Unmarshal(bundle["x-prifly-contracts"], &bundled); err != nil {
			return nil, err
		}
		names = append(names, bundled...)
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

func PublicSchema(name string) ([]byte, error) {
	for _, content := range publicBundles() {
		var bundle map[string]json.RawMessage
		if err := json.Unmarshal(content, &bundle); err != nil {
			return nil, err
		}
		var names []string
		if err := json.Unmarshal(bundle["x-prifly-contracts"], &names); err != nil {
			return nil, err
		}
		if !slices.Contains(names, name) {
			continue
		}
		ref, _ := json.Marshal("#/$defs/" + name)
		bundle["$ref"] = ref
		return json.Marshal(bundle)
	}
	return nil, &flow.Problem{Code: "unsupported_contract", Message: "Unknown explicitly selected public contract"}
}

// ValidatePublicSchema validates a JSON response against a named schema from
// the embedded public contract bundles.
func ValidatePublicSchema(name string, data []byte) error {
	schema, err := PublicSchema(name)
	if err != nil {
		return err
	}
	return flow.ValidateEmbeddedSchema(schema, data)
}
