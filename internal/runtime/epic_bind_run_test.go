package runtime

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stenhigh/prifly/internal/flow"
)

func TestEpicBindingOnlyAcceptsRecordedContinuation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		version string
		reason  string
		recover bool
		code    string
	}{
		{"project continuation", CoreContinuationStateVersion, ContinuationReason, false, ""},
		{"resumption", CoreContinuationStateVersion, ResumeReason, true, ""},
		{"recovery", CoreRecoveryStateVersion, RecoveryReason, true, ""},
		{"plain fork with a continuation reason", CoreForkStateVersion, ContinuationReason, false, "epic_binding_unrelated"},
		{"plain fork", CoreForkStateVersion, "owner text", false, "epic_binding_unrelated"},
		{"unknown reason", CoreContinuationStateVersion, "owner text", false, "epic_binding_unrelated"},
		{"missing recovery", CoreContinuationStateVersion, ResumeReason, false, "epic_binding_unrelated"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			run := Run{SchemaVersion: test.version, ID: "run:child", Fork: &ForkProvenance{
				SourceRunID: "run:parent", SourceRunVersion: 2, Reason: test.reason,
			}}
			if test.recover {
				run.Recovery = &RecoveryProvenance{SourceRunID: "run:parent", SourceRunVersion: 2}
			}
			parent, err := epicBindingSource(run)
			if test.code == "" && err != nil || test.code != "" && refusalCode(err) != test.code {
				t.Fatalf("got %v, want %q", err, test.code)
			}
			if err == nil && parent != run.Fork {
				t.Fatalf("parent = %+v, want %+v", parent, run.Fork)
			}
		})
	}
}

func TestEpicBindingRefusesUnsettledEffects(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"failed", "completed", "uncertain"} {
		run := Run{Status: stage, HasUnresolvedEffects: true}
		if err := checkEpicBindingSettlement(run); refusalCode(err) != "epic_binding_unsettled" {
			t.Fatalf("%s with an unknown effect: %v", stage, err)
		}
	}
}

func TestEpicBindingRequiresExactOutputContractAndRevision(t *testing.T) {
	t.Parallel()
	var schema flow.Ref
	e, id := treeFixture(t, flow.WorkspaceTreeCapturePolicy{Kind: "exact_file", Path: "plan.md"}, nil, nil, "worktree", false,
		func(_ *Engine, workflow *flow.WorkflowRevision, _ *RegistryFile) {
			builtins, _, err := Builtins()
			if err != nil {
				t.Fatal(err)
			}
			schema = builtinRef(builtins, flow.WorkspaceTreeManifestSchemaID)
			workflow.Outputs["report"] = flow.OutputPort{Port: flow.Port{Format: "json", SchemaRef: &schema}, RequiredFor: []string{"succeeded"}}
			done := workflow.Definition.Stages["done"]
			done.OutputBindings["report"] = flow.Binding{From: "stage_output", StageID: "implement", Port: "final"}
			workflow.Definition.Stages["done"] = done
		})
	run, _, err := e.load(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	wrongSchema := schema
	wrongSchema.Digest = rawDigest([]byte("another revision"))
	for name, contract := range map[string]EpicResultContract{
		"wrong port":            {Output: "other", Schema: schema},
		"wrong schema revision": {Output: "report", Schema: wrongSchema},
		"missing output":        {Output: "report", Schema: schema},
	} {
		t.Run(name, func(t *testing.T) {
			err := e.checkEpicBindingOutput(run, EpicTaskDefinition{Result: contract})
			rejectionCode(t, err, "epic_binding_incompatible")
		})
	}
	run.Outputs["report"] = ArtifactRef{ArtifactID: "artifact:missing", Revision: 1, Digest: rawDigest([]byte("{}"))}
	err = e.checkEpicBindingOutput(run, EpicTaskDefinition{Result: EpicResultContract{Output: "report", Schema: schema}})
	rejectionCode(t, err, "epic_binding_incompatible")
}

func TestEpicBindingCommandUsesClosedVersionTwoShape(t *testing.T) {
	t.Parallel()
	command := EpicBindRunCommand{SchemaVersion: EpicBindRunVersion, Action: EpicBindRunAction, OrchestratorID: "run:epic",
		CommandID: "command:bind", TaskID: "task", ExpectedVersion: 1, SourceRunID: "run:original", TargetRunID: "run:chosen"}
	data, err := json.Marshal(command)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidatePublicSchema("EpicCommandV2", data); err != nil {
		t.Fatal(err)
	}
	if err := ValidatePublicSchema("EpicCommandV1", data); err == nil {
		t.Fatal("version one accepted fields for binding a Run")
	}
	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"target_run_id", "expected_version"} {
		value := object[field]
		delete(object, field)
		missing, err := json.Marshal(object)
		if err != nil {
			t.Fatal(err)
		}
		if err := ValidatePublicSchema("EpicCommandV2", missing); err == nil {
			t.Fatalf("version two accepted an omitted %s", field)
		}
		object[field] = value
	}
	object["confirmation"] = nil
	extra, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidatePublicSchema("EpicCommandV2", extra); err == nil {
		t.Fatal("binding command accepted confirmation")
	}
}
