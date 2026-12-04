package main

import (
	"encoding/json"
	"reflect"
	"slices"

	"github.com/stenhigh/prifly/internal/flow"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

// New properties are installed only by the new bundle. Excluding them before
// reflection also preserves the reachable definitions of earlier releases.
func ownerAttemptField(t reflect.Type, name string) bool {
	switch t {
	case reflect.TypeFor[prifly.Activation]():
		return name == "Owner"
	case reflect.TypeFor[prifly.Invocation]():
		return slices.Contains([]string{"OwnerRequestDigest", "OwnerRecordNumber", "AuthorizedTransitions", "AuthorizedSteps"}, name)
	case reflect.TypeFor[prifly.DecisionRecord]():
		return name == "OwnerTarget" || name == "RequestDigest" || name == "AuthorizedAttemptID"
	case reflect.TypeFor[prifly.DecisionRequest]():
		return name == "OwnerTarget"
	case reflect.TypeFor[flow.Stage]():
		return slices.Contains([]string{"DecisionID", "ActionStage", "TargetInput", "ReportInput", "TargetPointer", "OnStop"}, name)
	}
	return false
}

func ownerAttemptSchema() ([]byte, error) {
	raw, err := prifly.PublicSchema("CoreRunStateV45")
	if err != nil {
		return nil, err
	}
	var bundle map[string]any
	if err = json.Unmarshal(raw, &bundle); err != nil {
		return nil, err
	}
	defs := bundle["$defs"].(map[string]any)
	g := generator{defs: defs}
	ref := func(name string) map[string]any { return map[string]any{"$ref": "#/$defs/" + name} }
	target := g.schema(reflect.TypeFor[prifly.OwnerAttemptTarget]())
	g.property("runtime_Activation", "owner_attempt", g.schema(reflect.TypeFor[prifly.OwnerAttemptProgress]()))
	kind := defs["runtime_Activation"].(map[string]any)["properties"].(map[string]any)["kind"].(map[string]any)
	kind["enum"] = append(kind["enum"].([]any), flow.OwnerAttemptStage)
	for _, name := range []string{"authorized_transitions", "authorized_steps", "owner_record_number"} {
		g.property("runtime_Invocation", name, map[string]any{"type": "integer", "minimum": 0})
	}
	g.property("runtime_Invocation", "owner_request_digest", map[string]any{"$ref": "#/$defs/Digest"})
	request := map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{
		"schema_version": map[string]any{"const": prifly.OwnerRequestVersion}, "owner_target": target,
		"run_id": ref("Identifier"), "decision_id": ref("Identifier"), "definition_digest": ref("Digest"), "expected_run_version": map[string]any{"type": "integer", "minimum": 0},
	}, "required": []string{"schema_version", "owner_target", "run_id", "decision_id", "definition_digest", "expected_run_version"}}
	defs["DecisionRequestV3"] = request
	record := map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{
		"schema_version": map[string]any{"const": prifly.OwnerRecordVersion}, "owner_target": target, "request_digest": ref("Digest"),
		"definition_id": ref("Identifier"), "definition_digest": ref("Digest"), "source": map[string]any{"enum": []string{"unanswered", "actor"}}, "status": map[string]any{"enum": []string{"answered", "pending", "cancelled"}}, "authorized_attempt_id": ref("Identifier"),
		"observed": ref("runtime_Observation"), "requested": ref("runtime_Observation"), "value": map[string]any{"type": "boolean"},
	}, "required": []string{"schema_version", "definition_id", "definition_digest", "status", "source", "owner_target", "request_digest", "observed", "requested"}}
	defs["DecisionRecordV3"] = record
	state := defs["runtime_Run"].(map[string]any)
	removeSchemaRequired(state, "schema_migration")
	props := state["properties"].(map[string]any)
	variant := func(field string) map[string]any {
		return props[field].(map[string]any)["anyOf"].([]any)[0].(map[string]any)
	}
	for _, item := range []struct {
		schema map[string]any
		name   string
	}{{variant("pending_decision"), "DecisionRequestV3"}, {variant("decision_ledger")["items"].(map[string]any), "DecisionRecordV3"}} {
		item.schema["oneOf"] = append(item.schema["oneOf"].([]any), ref(item.name))
	}
	g.property("runtime_Run", "schema_version", map[string]any{"const": prifly.CoreOwnerStateVersion})
	g.property("runtime_RunView", "schema_version", map[string]any{"const": prifly.CoreOwnerReadVersion})
	defs["CoreRunStateV46"], defs["CoreRunViewV46"] = ref("runtime_Run"), ref("runtime_RunView")
	delete(bundle, "$ref")
	bundle["$id"], bundle["title"], bundle["description"] = "urn:prifly:owner-attempt:1", "Pri-Fly owner-authorized attempts", "Each answered controller request authorizes one attempt over its pinned target."
	bundle["x-prifly-contracts"] = []string{"CoreRunStateV46", "CoreRunViewV46", "DecisionRecordV3", "DecisionRequestV3"}
	pruneMigrationDefinitions(bundle)
	return schemaBytes(bundle)
}
