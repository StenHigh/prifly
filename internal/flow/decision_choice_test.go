package flow

import "testing"

func TestRecordedDecisionOperandIsScopedAndTyped(t *testing.T) {
	t.Parallel()
	ref, err := authorFieldRef("$decisions.nested.prepare.allow-next#/value", "/left")
	if err != nil || ref["from"] != "runtime_decision" || ref["stage_id"] != "nested.prepare" || ref["port"] != "allow-next" || ref["pointer"] != "/value" {
		t.Fatalf("decision operand = %v, %v", ref, err)
	}
	for _, source := range []string{"$decisions.allow", "$decisions..allow", "$decisions.prepare.", "$decisions.prepare.allow#bad"} {
		if _, err := authorFieldRef(source, "/left"); err == nil {
			t.Errorf("accepted malformed decision reference %q", source)
		}
	}
}

func TestWorkflowAliasResolvesDecisionRevision(t *testing.T) {
	t.Parallel()
	parent, registry := callWorkflow(t, "test:workflow/parent")
	child, _ := callWorkflow(t, "test:workflow/child")
	child.SchemaVersion = WorkflowRevisionDecisionVersion
	parent.Definition.Entry = "call"
	parent.Definition.Stages["call"] = callStage(Ref{}, "done")
	raw := aliasAuthor(t, parent, map[string]string{"call": "child"})
	resolved, pinned, err := ResolveWorkflowAliases(raw, "json", registry, map[string][]byte{"child": encoded(t, child)})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := CompileProfile(resolved, "json", pinned, CoreProfile)
	if err != nil || plan.Calls["call"].Workflow.SchemaVersion != WorkflowRevisionDecisionVersion {
		t.Fatalf("failed to resolve revision 9 child: %v", err)
	}
}

func TestDecisionRevisionAcceptsStreamBindings(t *testing.T) {
	t.Parallel()
	workflow, _ := fixture(t)
	workflow["schema_version"] = WorkflowRevisionDecisionVersion
	workflow["definition"].(map[string]any)["stages"] = map[string]any{
		"consume": map[string]any{"kind": "call", "input_bindings": map[string]any{"item": map[string]any{"from": "publication"}}},
		"listen":  map[string]any{"kind": "repeat", "initial_bindings": map[string]any{"handle": map[string]any{"from": "subscription"}}},
	}
	value, err := Parse(encoded(t, workflow), "json")
	if err != nil {
		t.Fatal(err)
	}
	if err := supportedWorkflowProfile(value.(map[string]any), CoreProfile, nil); err != nil {
		t.Fatalf("decision choice edition refused a Core stream binding: %v", err)
	}
}
