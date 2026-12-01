package runtime

import (
	"maps"
	"slices"

	"github.com/stenhigh/prifly/internal/flow"
)

// ChoiceDecisionRecord locates the immutable fact used by a choice. Record
// numbers are one-based positions in this Run's append-ordered ledger.
type ChoiceDecisionRecord struct {
	CatalogDigest    string `json:"catalog_digest"`
	DefinitionDigest string `json:"definition_digest"`
	AttemptID        string `json:"attempt_id,omitempty"`
	RecordNumber     int    `json:"record_number,omitempty"`
	RecordDigest     string `json:"record_digest,omitempty"`
	Status           string `json:"status,omitempty"`
}

// ValidateChoiceDecisions binds every source, including sources in called
// workflows, to the same catalogue that project start seals in the Run.
func ValidateChoiceDecisions(plan *flow.Plan, catalog *DecisionCatalog) error {
	for _, p := range workflowPlans(plan) {
		for _, stage := range p.Workflow.Definition.Stages {
			if stage.Kind == flow.OwnerAttemptStage {
				def, ok := decisionDefinition(catalog, stage.DecisionID)
				if !ok || !ownerDecisionDefinition(def) {
					return fault("unknown_decision", "controller needs a runtime yes/no decision")
				}
			}
		}
		for _, id := range slices.Sorted(maps.Keys(p.DecisionIDs)) {
			def, ok := decisionDefinition(catalog, id)
			if !ok || def.Phase != "runtime" || def.Destination.Kind != "session_context" {
				return fault("unknown_decision", "workflow "+p.Workflow.ID+" requires runtime session-context decision "+id)
			}
		}
	}
	return nil
}

func recordedChoiceSource(r Run, invocationID string, ref flow.FieldRef) (ChoiceInput, any, bool, error) {
	input := ChoiceInput{FieldRef: ref}
	def, ok := decisionDefinition(r.DecisionCatalog, ref.Port)
	if !ok || def.Phase != "runtime" || def.Destination.Kind != "session_context" || r.DecisionSheet == nil {
		return input, nil, false, &flow.Problem{Code: "condition_input_invalid", Message: "Decision source differs from the sealed catalogue"}
	}
	digest, err := DecisionDefinitionDigest(def)
	if err != nil {
		return input, nil, false, err
	}
	proof := &ChoiceDecisionRecord{CatalogDigest: r.DecisionSheet.CatalogDigest, DefinitionDigest: digest}
	input.Decision = proof
	activation := r.activationForInvocation(invocationID, ref.StageID)
	if activation == nil {
		return input, nil, false, nil
	}
	input.ProducerActivationID = activation.ID
	step := r.Steps[activation.StepID]
	if activation.Kind != "step" || activation.Status != "completed" || step == nil || step.ActivationID != activation.ID || step.Status != "completed" || len(step.AttemptIDs) == 0 {
		return input, nil, false, nil
	}
	id := step.AttemptIDs[len(step.AttemptIDs)-1]
	attempt := r.Attempts[id]
	if attempt == nil || attempt.ID != id || attempt.StepID != step.ID || attempt.ActivationID != activation.ID || attempt.Settled == nil {
		return input, nil, false, nil
	}
	result := attempt.Accepted
	if result == nil || result.RunID != r.ID || result.AttemptID != id || result.StepInstanceID != step.ID || result.Verdict != step.Verdict {
		return input, nil, false, nil
	}
	proof.AttemptID = id
	for i := len(r.DecisionLedger) - 1; i >= 0; i-- {
		record := r.DecisionLedger[i]
		if record.AttemptID != id || record.DefinitionID != def.ID {
			continue
		}
		encoded, err := canonical(record)
		if err != nil {
			return input, nil, false, err
		}
		proof.RecordNumber, proof.RecordDigest, proof.Status = i+1, rawDigest(encoded), record.Status
		if record.DefinitionDigest != digest || (record.Status != "answered" && record.Status != "defaulted") || !decisionApplies(def, r.DecisionSheet.PackageProfile, r.DecisionLedger) {
			return input, nil, false, nil
		}
		value, err := flow.Parse(record.Value, "json")
		return input, value, err == nil, err
	}
	return input, nil, false, nil
}
