package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/stenhigh/prifly/internal/flow"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

func TestMonitorReviewDocumentsNeedLinkedReceipts(t *testing.T) {
	t.Parallel()
	ref := func(id string) prifly.ArtifactRef {
		return prifly.ArtifactRef{ArtifactID: id, Revision: 1, Digest: "digest-" + id}
	}
	gate, old, changed := ref("gate"), ref("old"), ref("current")
	body := prifly.MonitorRoundResult{Outputs: map[string]prifly.ArtifactRef{"gate": gate, "implementation": changed},
		Final: prifly.MonitorRoundStep{Definition: flow.Ref{ID: "aif:step/fix"}, AttemptID: "last", Verdict: "pass", Inputs: map[string]prifly.ArtifactRef{"gate": gate, "implementation": old}, Outputs: map[string]prifly.ArtifactRef{"implementation": changed}},
		Other: []prifly.MonitorRoundStep{{Definition: flow.Ref{ID: "aif:step/review"}, AttemptID: "earlier", Inputs: map[string]prifly.ArtifactRef{"implementation": old}, Outputs: map[string]prifly.ArtifactRef{"gate": gate}}}}
	kind := "review"
	lookup := func(r prifly.ArtifactRef) (prifly.Artifact, []byte, error) {
		switch r {
		case gate:
			return prifly.Artifact{SchemaRef: &flow.Ref{ID: "aif:schema/gate-result"}}, []byte(`{"gate":"` + kind + `"}`), nil
		case old, changed:
			return prifly.Artifact{SchemaRef: &flow.Ref{ID: "aif:schema/implementation"}}, []byte(`{"head_commit":"` + strings.Repeat("a", 40) + `"}`), nil
		default:
			return prifly.Artifact{}, nil, errors.New("missing fixture")
		}
	}
	if got := monitorReviewResult(&body, lookup); got == nil || got.Attempt != "last" || got.FinalStep != "aif:step/fix" || got.ReviewStep != "aif:step/review" || got.GateSchema != "aif:schema/gate-result" {
		t.Fatalf("missing receipts %+v", got)
	}
	kind = "verify"
	if monitorReviewResult(&body, lookup) != nil {
		t.Fatal("other gate supplied review wording")
	}
	kind = "review"
	body.Other[0].Inputs["implementation"] = changed
	if monitorReviewResult(&body, lookup) != nil {
		t.Fatal("reviewed a different input")
	}
	body.Other[0].Inputs["implementation"] = old
	body.Outputs["implementation"] = old
	if monitorReviewResult(&body, lookup) != nil {
		t.Fatal("wrong finish output")
	}
}
