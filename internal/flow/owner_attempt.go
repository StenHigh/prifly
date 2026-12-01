package flow

import (
	"fmt"
	"maps"
	"slices"
)

// workflowRevisionV10 adds the controller without widening the repeat stage.
func workflowRevisionV10(root, baseline map[string]any) {
	defs := root["$defs"].(map[string]any)
	workflow := defs["WorkflowRevisionV9"].(map[string]any)
	delete(defs, "WorkflowRevisionV9")
	defs["WorkflowRevisionV10"] = workflow
	root["$id"], root["$ref"] = "urn:prifly:workflow-revision:10", "#/$defs/WorkflowRevisionV10"
	workflow["properties"].(map[string]any)["schema_version"] = map[string]any{"const": WorkflowRevisionOwnerAttemptVersion}

	repeat := baseline["RepeatStage"].(map[string]any)["properties"].(map[string]any)
	properties := map[string]any{"kind": map[string]any{"const": OwnerAttemptStage}}
	for _, field := range []string{"description", "body_workflow_ref", "initial_bindings", "next_bindings", "continue_on", "on_error"} {
		properties[field] = repeat[field]
	}
	properties["target_pointer"] = map[string]any{"$ref": "#/$defs/Pointer"}
	outcomes := maps.Clone(repeat["on_complete"].(map[string]any))
	delete(outcomes, "minProperties")
	properties["on_complete"] = outcomes
	for _, field := range []string{"decision_id", "action_stage", "on_stop"} {
		properties[field] = map[string]any{"$ref": "#/$defs/Identifier"}
	}
	for _, field := range []string{"target_input", "report_input"} {
		properties[field] = map[string]any{"$ref": "#/$defs/PortName"}
	}
	defs["OwnerAttemptStage"] = map[string]any{
		"type": "object", "additionalProperties": false, "properties": properties,
		"required": []string{"kind", "decision_id", "action_stage", "on_stop", "target_input", "report_input", "body_workflow_ref", "initial_bindings", "next_bindings", "continue_on", "on_complete"},
	}
	stage := maps.Clone(baseline["Stage"].(map[string]any))
	stage["oneOf"] = append(slices.Clone(stage["oneOf"].([]any)), map[string]any{"$ref": "#/$defs/OwnerAttemptStage"})
	defs["Stage"] = stage
}

func (p *Plan) checkOwnerAction(stage Stage, body *Plan, path string) error {
	action, err := body.OwnerAction(stage)
	if err != nil {
		return problem("invalid_owner_action", path+"/action_stage", err.Error())
	}
	for _, name := range []string{stage.TargetInput, stage.ReportInput} {
		port, ok := body.Workflow.Inputs[name]
		initial, next := stage.InitialBindings[name], stage.NextBindings[name]
		if !ok || !port.Required || initial.From != "stage_output" || next.From != "iteration_output" {
			return problem("invalid_owner_action", path, "target and report must bind accepted, typed outputs at entry and after each repair")
		}
	}
	if stage.TargetPointer != "" {
		if body.Workflow.Inputs[stage.TargetInput].Format != "json" {
			return problem("port_type_mismatch", path+"/target_pointer", "the label pointer requires a JSON target")
		}
		if _, err := pointerParts(stage.TargetPointer); err != nil {
			return problem("invalid_pointer", path+"/target_pointer", err.Error())
		}
	}
	for _, outcome := range body.Workflow.AllowedOutcomes {
		if slices.Contains(stage.ContinueOn, outcome) == (stage.OnComplete[outcome] != "") {
			return problem("invalid_outcome", path+"/on_complete", "each body outcome either requests new consent or exits")
		}
	}
	for _, name := range []string{OwnerTargetPort, OwnerReportPort} {
		if _, exists := body.Workflow.Outputs[name]; exists {
			return problem("invalid_owner_action", path+"/body_workflow_ref", "controller output name is reserved")
		}
	}
	return checkOwnerBody(body, action.StepRef, true, path, map[*Plan]bool{})
}

const OwnerTargetPort = "owner_target"
const OwnerReportPort = "owner_report"

// OwnerAction follows entry calls only. Every call must forward the target
// unchanged to the next entry, all the way into the first executable step.
func (body *Plan) OwnerAction(stage Stage) (Stage, error) {
	if body.Workflow.Definition.Entry != stage.ActionStage {
		return Stage{}, fmt.Errorf("the action must name the body's entry stage")
	}
	targets := map[string]bool{stage.TargetInput: true}
	for {
		id := body.Workflow.Definition.Entry
		entry := body.Workflow.Definition.Stages[id]
		forwarded := map[string]bool{}
		for name, binding := range entry.InputBindings {
			if binding.From == "workflow_input" && targets[binding.Port] && binding.Pointer == nil {
				forwarded[name] = true
			}
		}
		if len(forwarded) == 0 {
			return Stage{}, fmt.Errorf("the entry must receive the exact target")
		}
		switch entry.Kind {
		case "step":
			if entry.TechnicalRetries != 0 {
				return Stage{}, fmt.Errorf("the protected step cannot retry automatically")
			}
			return entry, nil
		case "call":
			body, targets = body.Calls[id], forwarded
		default:
			return Stage{}, fmt.Errorf("the protected entry must be a step or a direct call")
		}
	}
}

func checkOwnerBody(body *Plan, protected Ref, entryPath bool, path string, seen map[*Plan]bool) error {
	// Shared definitions off the entry path use a separate traversal state.
	// Calling the authorized definition again from another route is an error.
	if !entryPath && seen[body] {
		return nil
	}
	if !entryPath {
		seen[body] = true
	}
	for id, stage := range body.Workflow.Definition.Stages {
		isEntry := entryPath && id == body.Workflow.Definition.Entry
		if stage.Kind == OwnerAttemptStage || stage.Kind == "step" && stage.StepRef == protected && !isEntry {
			return problem("invalid_owner_action", path+"/body_workflow_ref", "an authorized body cannot request nested consent or dispatch the protected action again")
		}
		if child := body.BodyPlan(id); child != nil {
			if err := checkOwnerBody(child, protected, isEntry && stage.Kind == "call", path, seen); err != nil {
				return err
			}
		}
		for _, child := range body.Branches[id] {
			if err := checkOwnerBody(child, protected, false, path, seen); err != nil {
				return err
			}
		}
		if child := body.Maps[id]; child != nil {
			if err := checkOwnerBody(child, protected, false, path, seen); err != nil {
				return err
			}
		}
	}
	return nil
}
