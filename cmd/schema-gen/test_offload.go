package main

import (
	"encoding/json"
	"reflect"

	prifly "github.com/stenhigh/prifly/internal/runtime"
)

func testOffloadField(t reflect.Type, name string) bool {
	return t == reflect.TypeFor[prifly.Run]() && name == "TestOffload" ||
		t == reflect.TypeFor[prifly.Attempt]() && (name == "TestPlacement" || name == "RecoveredTestReport")
}

func testOffloadSchema() ([]byte, error) {
	raw, err := prifly.PublicSchema("CoreRunStateV46")
	if err != nil {
		return nil, err
	}
	var bundle map[string]any
	if err := json.Unmarshal(raw, &bundle); err != nil {
		return nil, err
	}
	defs := bundle["$defs"].(map[string]any)
	g := generator{defs: defs}
	g.property("runtime_Run", "schema_version", map[string]any{"const": prifly.CoreTestOffloadStateVersion})
	g.property("runtime_RunView", "schema_version", map[string]any{"const": prifly.CoreTestOffloadReadVersion})
	g.property("runtime_Run", "test_offload", g.schema(reflect.TypeFor[prifly.TestOffload]()))
	g.property("runtime_Attempt", "test_placement", g.schema(reflect.TypeFor[prifly.TestPlacement]()))
	g.property("runtime_Attempt", "recovered_test_report", g.schema(reflect.TypeFor[prifly.ArtifactRef]()))
	g.property("runtime_TestPlacement", "site", map[string]any{"enum": []string{"local", "cloud"}})
	state := defs["runtime_Run"].(map[string]any)
	state["required"] = append(state["required"].([]any), "test_offload")
	defs["CoreRunStateV47"] = map[string]any{"$ref": "#/$defs/runtime_Run"}
	defs["CoreRunViewV47"] = map[string]any{"$ref": "#/$defs/runtime_RunView"}
	delete(bundle, "$ref")
	bundle["$id"] = "urn:prifly:test-offload:1"
	bundle["title"] = "Pri-Fly test offload admission"
	bundle["description"] = "State and read 47 seal the opt-in test stages and record an admitted test placement."
	// A launch receipt embeds the Run view. Preserve the exact existing
	// summary and receipt fields for each launch mode, but bind the view to /47.
	var receipts []any
	for _, name := range []string{"ProjectStartV5", "ProjectStartV6", "ProjectStartV7", "ProjectStartV8", "ProjectStartV10", "ProjectStartV11"} {
		data, err := prifly.PublicSchema(name)
		if err != nil {
			return nil, err
		}
		var source map[string]any
		if err := json.Unmarshal(data, &source); err != nil {
			return nil, err
		}
		start := source["$defs"].(map[string]any)["projectwire_StartResult"].(map[string]any)
		properties := start["properties"].(map[string]any)
		properties["schema_version"] = map[string]any{"const": "project-start/12"}
		properties["run"] = map[string]any{}
		receipts = append(receipts, importNamingSchema(defs, source, name))
	}
	defs["ProjectStartV12"] = map[string]any{
		"type": "object", "oneOf": receipts,
		"properties": map[string]any{"run": map[string]any{"$ref": "#/$defs/CoreRunViewV47"}},
	}
	bundle["x-prifly-contracts"] = []string{"CoreRunStateV47", "CoreRunViewV47", "ProjectStartV12"}
	pruneMigrationDefinitions(bundle)
	return schemaBytes(bundle)
}
