package main

import (
	"encoding/json"
	"reflect"
	"slices"

	"github.com/stenhigh/prifly/internal/projectwire"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

func epicCommandV2Schema() ([]byte, error) {
	const name = "EpicCommandV2"
	const definition = "runtime_EpicBindRunCommand"
	g := generator{defs: map[string]any{}}
	g.defs[name] = g.schema(reflect.TypeFor[prifly.EpicBindRunCommand]())
	g.property(definition, "schema_version", map[string]any{"const": prifly.EpicBindRunVersion})
	g.property(definition, "action", map[string]any{"const": prifly.EpicBindRunAction})
	g.property(definition, "expected_version", map[string]any{"type": "integer", "minimum": 1, "maximum": 9007199254740991})
	for _, field := range []string{"command_id", "orchestrator_run_id", "task_id", "source_run_id", "target_run_id"} {
		g.property(definition, field, map[string]any{"type": "string", "pattern": "^[A-Za-z][A-Za-z0-9._:/-]{0,127}$"})
	}
	return schemaBytes(map[string]any{
		"$schema": "https://json-schema.org/draft/2020-12/schema", "$id": "urn:prifly:epic-command:2",
		"title": "Pri-Fly epic Run binding command", "$ref": "#/$defs/" + name,
		"$defs": g.defs, "x-prifly-contracts": []string{name},
	})
}

func epicOrchestrationSchema() ([]byte, error) {
	base, err := prifly.PublicSchema("ProjectLaunchSummaryV10")
	if err != nil {
		return nil, err
	}
	var bundle map[string]any
	if err := json.Unmarshal(base, &bundle); err != nil {
		return nil, err
	}
	defs := bundle["$defs"].(map[string]any)
	g := generator{defs: defs}
	roots := map[string]reflect.Type{
		"EpicPlanV1":         reflect.TypeFor[prifly.EpicPlan](),
		"EpicStateV1":        reflect.TypeFor[prifly.Epic](),
		"EpicReadV1":         reflect.TypeFor[prifly.EpicView](),
		"EpicCommandV1":      reflect.TypeFor[prifly.EpicCommand](),
		"EpicAnswerV1":       reflect.TypeFor[prifly.EpicAnswer](),
		"EpicHostRequestV1":  reflect.TypeFor[prifly.EpicHostRequest](),
		"EpicHostReplyV1":    reflect.TypeFor[prifly.EpicHostReply](),
		"EpicResourceWaitV1": reflect.TypeFor[prifly.EpicResourceWait](),
		"EpicRunBindingV1":   reflect.TypeFor[prifly.EpicRunBinding](),
		"EpicLaunchReplayV1": reflect.TypeFor[projectwire.EpicLaunchReplay](),
		"EpicLaunchReviewV1": reflect.TypeFor[projectwire.EpicLaunchReview](),
	}
	names := make([]string, 0, len(roots)+2)
	for name, typ := range roots {
		defs[name] = g.schema(typ)
		names = append(names, name)
	}
	delete(defs["runtime_Epic"].(map[string]any)["properties"].(map[string]any), "parallelism")
	for name, version := range map[string]string{
		"runtime_EpicPlan":             prifly.EpicPlanVersion,
		"runtime_Epic":                 prifly.EpicStateVersion,
		"runtime_EpicView":             prifly.EpicReadVersion,
		"runtime_EpicCommand":          prifly.EpicCommandVersion,
		"runtime_EpicAnswer":           prifly.EpicAnswerVersion,
		"runtime_EpicHostRequest":      prifly.EpicHostVersion,
		"runtime_EpicHostReply":        prifly.EpicHostVersion,
		"runtime_EpicResourceWait":     prifly.EpicResourceWaitVersion,
		"projectwire_EpicLaunchReplay": "epic-launch-replay/1",
	} {
		g.property(name, "schema_version", map[string]any{"const": version})
	}
	g.property("projectwire_LaunchSummary", "schema_version", map[string]any{"const": "project-launch-summary/11"})
	g.property("projectwire_LaunchSummary", "epic_task", map[string]any{"$ref": "#/$defs/EpicLaunchReviewV1"})
	summary := defs["projectwire_LaunchSummary"].(map[string]any)
	summary["required"] = epicContractFields(summary["required"].([]any), "epic_task")
	g.property("projectwire_StartResult", "schema_version", map[string]any{"const": "project-start/11"})
	g.property("projectwire_StartResult", "launch_summary", map[string]any{"$ref": "#/$defs/ProjectLaunchSummaryV11"})
	start := defs["projectwire_StartResult"].(map[string]any)
	start["required"] = epicContractFields(start["required"].([]any), "launch_summary")
	if err := includeEpicRunViews(defs, start); err != nil {
		return nil, err
	}
	defs["ProjectLaunchSummaryV11"] = map[string]any{"$ref": "#/$defs/projectwire_LaunchSummary"}
	defs["ProjectStartV11"] = map[string]any{"$ref": "#/$defs/projectwire_StartResult"}
	names = append(names, "ProjectLaunchSummaryV11", "ProjectStartV11")
	slices.Sort(names)
	bundle["$id"], bundle["title"], bundle["x-prifly-contracts"] = "urn:prifly:epic-orchestration:1", "Pri-Fly epic orchestration", names
	delete(bundle, "$ref")
	pruneMigrationDefinitions(bundle)
	return schemaBytes(bundle)
}

func epicParallelismSchema() ([]byte, error) {
	base, err := prifly.PublicSchema("EpicStateV1")
	if err != nil {
		return nil, err
	}
	var bundle map[string]any
	if err := json.Unmarshal(base, &bundle); err != nil {
		return nil, err
	}
	defs := bundle["$defs"].(map[string]any)
	g := generator{defs: defs}
	defs["EpicStateV2"] = defs["EpicStateV1"]
	defs["EpicParallelismCommandV1"] = g.schema(reflect.TypeFor[prifly.EpicParallelismCommand]())
	g.property("runtime_Epic", "schema_version", map[string]any{"const": prifly.EpicStateVersionV2})
	g.property("runtime_EpicParallelismCommand", "schema_version", map[string]any{"const": prifly.EpicParallelismCommandVersion})
	for _, name := range []string{"runtime_Epic", "runtime_EpicParallelismCommand"} {
		g.property(name, "parallelism", map[string]any{"type": "integer", "minimum": 1, "maximum": 256})
	}
	g.property("runtime_EpicParallelismCommand", "expected_version", map[string]any{"type": "integer", "minimum": 1})
	state := defs["runtime_Epic"].(map[string]any)
	state["required"] = epicContractFields(state["required"].([]any), "parallelism")
	bundle["$id"], bundle["title"] = "urn:prifly:epic-parallelism:1", "Pri-Fly epic parallelism"
	bundle["x-prifly-contracts"] = []string{"EpicParallelismCommandV1", "EpicStateV2"}
	delete(bundle, "$ref")
	pruneMigrationDefinitions(bundle)
	return schemaBytes(bundle)
}

func includeEpicRunViews(defs map[string]any, start map[string]any) error {
	previous, err := prifly.PublicSchema("ProjectStartV8")
	if err != nil {
		return err
	}
	var document struct {
		Definitions map[string]any `json:"$defs"`
	}
	if err := json.Unmarshal(previous, &document); err != nil {
		return err
	}
	for name, definition := range document.Definitions {
		if _, exists := defs[name]; !exists {
			defs[name] = definition
		}
	}
	previousStart := document.Definitions["projectwire_StartResult"].(map[string]any)
	previousRunView := previousStart["properties"].(map[string]any)["run"]
	properties := start["properties"].(map[string]any)
	properties["run"] = map[string]any{"oneOf": []any{previousRunView, properties["run"]}}
	return nil
}

func epicContractFields(fields []any, mandatory string) []any {
	fields = slices.DeleteFunc(fields, func(field any) bool {
		return field == "schema_migration" || field == "schema_migration_choice"
	})
	if !slices.Contains(fields, any(mandatory)) {
		fields = append(fields, mandatory)
	}
	return fields
}

func epicNamesSchema() ([]byte, error) {
	const chatName = "EpicChatNameV1"
	const launchName = "EpicLaunchNameV1"
	g := generator{defs: map[string]any{}}
	g.defs[chatName] = g.schema(reflect.TypeFor[projectwire.EpicChatName]())
	g.defs[launchName] = g.schema(reflect.TypeFor[prifly.EpicLaunchName]())
	g.property("projectwire_EpicChatName", "schema_version", map[string]any{"const": projectwire.EpicChatNameVersion})
	g.property("projectwire_EpicChatName", "authority_id", map[string]any{"type": "string", "minLength": 1})
	g.property("projectwire_EpicChatName", "name", map[string]any{"type": "string", "minLength": 1, "maxLength": 4096})
	g.property("runtime_EpicLaunchName", "schema_version", map[string]any{"const": prifly.EpicLaunchNameVersion})
	g.property("runtime_EpicLaunchName", "orchestrator_run_id", map[string]any{"type": "string", "pattern": "^run:[A-Za-z0-9._:/-]+$"})
	g.property("runtime_EpicLaunchName", "name", map[string]any{"type": "string", "minLength": 1, "maxLength": 8192})
	return schemaBytes(map[string]any{
		"$schema": "https://json-schema.org/draft/2020-12/schema", "$id": "urn:prifly:epic-names:1",
		"title": "Pri-Fly epic names", "$defs": g.defs, "x-prifly-contracts": []string{chatName, launchName},
	})
}
