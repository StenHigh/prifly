package runtime

import (
	"encoding/json"
	"testing"

	"github.com/stenhigh/prifly/internal/flow"
)

func TestRecordedChoiceUsesOnlyTheAcceptedAttemptInItsInvocation(t *testing.T) {
	t.Parallel()
	def := DecisionDefinition{ID: "allow", Phase: "runtime", When: &DecisionCondition{Profiles: []string{"active"}}, Destination: DecisionDestination{Kind: "session_context", Name: "worker_key"}}
	definitionDigest, err := DecisionDefinitionDigest(def)
	if err != nil {
		t.Fatal(err)
	}
	record := DecisionRecord{DefinitionID: "allow", DefinitionDigest: definitionDigest, Status: "answered", Value: json.RawMessage("true")}
	for _, tc := range []struct {
		name                    string
		attempt, status, digest string
		value                   json.RawMessage
		present                 bool
	}{
		{"sealed preanswer without request", "", "answered", definitionDigest, record.Value, false},
		{"superseded attempt", "retry", "answered", definitionDigest, record.Value, false},
		{"sibling invocation", "sibling", "answered", definitionDigest, record.Value, false},
		{"pending after answer", "accepted", "pending", definitionDigest, nil, false},
		{"closed after answer", "accepted", "cancelled", definitionDigest, nil, false},
		{"expired after answer", "accepted", "expired", definitionDigest, nil, false},
		{"stale definition", "accepted", "answered", "other", record.Value, false},
		{"latest false", "accepted", "answered", definitionDigest, json.RawMessage("false"), true},
		{"accepted policy value", "accepted", "defaulted", definitionDigest, json.RawMessage("false"), true},
		{"present null", "accepted", "answered", definitionDigest, json.RawMessage("null"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := Run{ID: "run", DecisionCatalog: &DecisionCatalog{Decisions: []DecisionDefinition{def}},
				DecisionSheet: &DecisionSheet{CatalogDigest: "catalog", PackageProfile: "active"},
				Activations: map[string]*Activation{
					"a": {ID: "a", InvocationID: "inv", StageID: "prepare", StepID: "s", Kind: "step", Status: "completed"},
					"b": {ID: "b", InvocationID: "other", StageID: "prepare", StepID: "sibling-step", Kind: "step", Status: "completed"},
				},
				Steps:    map[string]*Step{"s": {ID: "s", ActivationID: "a", Status: "completed", Verdict: "pass", AttemptIDs: []string{"retry", "accepted"}}},
				Attempts: map[string]*Attempt{"accepted": {ID: "accepted", StepID: "s", ActivationID: "a", Settled: &Observation{}, Accepted: &Result{RunID: "run", AttemptID: "accepted", StepInstanceID: "s", Verdict: "pass"}}},
			}
			if tc.attempt == "accepted" {
				previous := record
				previous.AttemptID = "accepted"
				r.DecisionLedger = append(r.DecisionLedger, previous)
			}
			latest := record
			latest.AttemptID, latest.Status, latest.DefinitionDigest, latest.Value = tc.attempt, tc.status, tc.digest, tc.value
			r.DecisionLedger = append(r.DecisionLedger, latest)
			field, value, present, err := recordedChoiceSource(r, "inv", flow.FieldRef{From: flow.RecordedDecisionSource, StageID: "prepare", Port: "allow"})
			if err != nil || present != tc.present || present && value != nil && value != false {
				t.Fatalf("resolved %v, present=%v, error=%v", value, present, err)
			}
			if field.Decision == nil || field.Decision.DefinitionDigest != definitionDigest || field.Decision.AttemptID != "accepted" || field.ProducerActivationID != "a" {
				t.Fatalf("incorrect scope: %+v", field)
			}
			if tc.present {
				r.DecisionSheet.PackageProfile = "inactive"
				inactive, _, available, err := recordedChoiceSource(r, "inv", field.FieldRef)
				if err != nil || available || inactive.Decision == nil || *inactive.Decision != *field.Decision {
					t.Fatalf("inapplicable answer lost its scope or supplied a value: %+v %v", inactive, err)
				}
			}
			if (tc.attempt == "accepted") != (field.Decision.RecordNumber == len(r.DecisionLedger) && field.Decision.RecordDigest != "") {
				t.Fatalf("incorrect ledger reference: %+v", field.Decision)
			}
		})
	}
}

func TestChoiceDecisionRecordPublicContracts(t *testing.T) {
	t.Parallel()
	digest := rawDigest([]byte("sealed"))
	decision := ChoiceDecision{
		SchemaVersion: ChoiceDecisionRecordVersion, ID: "decision:choose", RunID: "run:one",
		InvocationID: "invocation:one", ActivationID: "activation:choose", StageID: "choose",
		WorkflowRef: flow.Ref{ID: "workflow:test", Version: "1.0.0", Digest: digest},
		Selection:   "exclusive", Route: "branch", BranchID: "allowed", NextStageID: "perform",
		Evaluations: []ChoiceEvaluation{{BranchID: "allowed", Result: "true"}},
		Observed:    Observation{Session: "clock:test", UTC: "2026-12-01T00:00:00Z"},
		Inputs: []ChoiceInput{{
			FieldRef:     flow.FieldRef{From: flow.RecordedDecisionSource, StageID: "prepare", Port: "allow"},
			Availability: "present", ProducerActivationID: "activation:prepare",
			Decision: &ChoiceDecisionRecord{CatalogDigest: digest, DefinitionDigest: digest, AttemptID: "attempt:one", RecordNumber: 1, RecordDigest: digest, Status: "answered"},
		}},
	}
	if err := validatePublic(t, "ChoiceDecisionV2", decision); err != nil {
		t.Fatal(err)
	}
	if err := validatePublic(t, "ChoiceDecision", decision); err == nil {
		t.Fatal("legacy bundle admitted a decision input")
	}
	decision.Inputs[0].SourceRef = &ArtifactRef{ArtifactID: "artifact:echo", Revision: 1, Digest: digest}
	if err := validatePublic(t, "ChoiceDecisionV2", decision); err == nil {
		t.Fatal("decision evidence admitted a worker ArtifactRef")
	}
	decision.Inputs[0].SourceRef = nil
	decision.Inputs[0].Decision.RecordNumber = 0
	if err := validatePublic(t, "ChoiceDecisionV2", decision); err == nil {
		t.Fatal("present answer lost its ledger position")
	}
}
