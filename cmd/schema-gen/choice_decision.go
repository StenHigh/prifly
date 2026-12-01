package main

import (
	"reflect"

	"github.com/stenhigh/prifly/internal/flow"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

func choiceSchemaV2() map[string]any {
	bundle := choiceSchema()
	bundle["$id"] = "urn:prifly:choice-decision:2"
	bundle["$ref"] = "#/$defs/ChoiceDecisionV2"
	bundle["x-prifly-contracts"] = []string{"ChoiceDecisionV2"}
	defs := bundle["$defs"].(map[string]any)
	defs["ChoiceDecisionV2"] = defs["ChoiceDecision"]
	delete(defs, "ChoiceDecision")
	g := generator{defs: defs, core: true}
	g.property("runtime_ChoiceDecision", "schema_version", map[string]any{"const": prifly.ChoiceDecisionRecordVersion})
	field := defs["FieldRef"].(map[string]any)
	field["oneOf"] = append(field["oneOf"].([]any), flow.DecisionFieldSchema())

	ref := func(name string) map[string]any { return map[string]any{"$ref": "#/$defs/" + name} }
	record := g.schema(reflect.TypeFor[prifly.ChoiceDecisionRecord]())
	for _, name := range []string{"catalog_digest", "definition_digest", "record_digest"} {
		g.property("runtime_ChoiceDecisionRecord", name, ref("Digest"))
	}
	g.property("runtime_ChoiceDecisionRecord", "attempt_id", ref("Identifier"))
	g.property("runtime_ChoiceDecisionRecord", "record_number", map[string]any{"type": "integer", "minimum": 1})
	g.property("runtime_ChoiceDecisionRecord", "status", enum("answered", "defaulted", "pending", "cancelled", "expired", "rejected"))
	details := defs["runtime_ChoiceDecisionRecord"].(map[string]any)
	details["dependentRequired"] = map[string]any{
		"record_number": []string{"attempt_id", "record_digest", "status"},
		"record_digest": []string{"record_number"}, "status": []string{"record_number"},
	}
	input := defs["runtime_ChoiceInput"].(map[string]any)
	g.property("runtime_ChoiceInput", "decision", record)
	artifactRules := map[string]any{"if": input["if"], "then": input["then"], "not": map[string]any{"required": []string{"decision"}}}
	input["if"] = map[string]any{"properties": map[string]any{"field_ref": flow.DecisionFieldSchema()}}
	input["then"] = map[string]any{
		"required": []string{"decision"}, "not": map[string]any{"required": []string{"source_ref"}},
		"if": map[string]any{"properties": map[string]any{"availability": map[string]any{"const": "present"}}},
		"then": map[string]any{"required": []string{"producer_activation_id"}, "properties": map[string]any{
			"decision": map[string]any{"required": []string{"record_number"}, "properties": map[string]any{"status": enum("answered", "defaulted")}},
		}},
	}
	input["else"] = artifactRules
	return bundle
}
