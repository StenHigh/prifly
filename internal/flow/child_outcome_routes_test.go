package flow

import (
	"slices"
	"testing"
)

func TestRepeatOutcomeRoutePredicateProof(t *testing.T) {
	t.Parallel()
	exists := Predicate{Op: "exists", Ref: &FieldRef{From: "workflow_input", Port: "value"}}
	for _, tc := range []struct {
		name string
		expr Predicate
		want predicateTruths
	}{
		{"true", conditionFixturePredicate("true"), canBeTrue},
		{"false", conditionFixturePredicate("false"), canBeFalse},
		{"dynamic", conditionFixturePredicate("unknown"), allPredicateTruths},
		{"any true with field", Predicate{Op: "any", Args: []Predicate{conditionFixturePredicate("true"), exists}}, canBeTrue},
		{"all false with field", Predicate{Op: "all", Args: []Predicate{conditionFixturePredicate("false"), exists}}, canBeFalse},
		{"any true with unavoidable error", Predicate{Op: "any", Args: []Predicate{conditionFixturePredicate("true"), conditionFixturePredicate("error")}}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := possiblePredicateTruths(tc.expr); got != tc.want {
				t.Fatalf("possible results = %03b, want %03b", got, tc.want)
			}
		})
	}
}

func TestMissingChildOutcomeRoutesUsesExactResolvedClosure(t *testing.T) {
	t.Parallel()
	body := &Plan{Digest: "body", Workflow: WorkflowRevision{ID: "test:workflow/body", Version: "1.0.0", AllowedOutcomes: []string{"succeeded", "rejected", "partial"}}}
	body.Workflow.Definition.Stages = map[string]Stage{
		"one":       {Kind: "finish", Outcome: "succeeded"},
		"two":       {Kind: "finish", Outcome: "rejected"},
		"duplicate": {Kind: "finish", Outcome: "rejected"},
	}
	makeCaller := func(digest string) *Plan {
		caller := &Plan{
			Digest:   digest,
			Workflow: WorkflowRevision{ID: "test:workflow/caller", Version: "1.0.0"},
			Calls:    map[string]*Plan{"invoke/x": body},
			Repeats:  map[string]*Plan{"loop": body},
		}
		caller.Workflow.Definition.Stages = map[string]Stage{
			"invoke/x": {Kind: "call", On: map[string]string{"succeeded": "done"}},
			"loop":     {Kind: "repeat", ContinueOn: []string{"rejected"}, Until: conditionFixturePredicate("true"), OnComplete: map[string]string{"succeeded": "done"}},
		}
		return caller
	}
	first, second := makeCaller("first"), makeCaller("second")
	root := &Plan{Workflow: WorkflowRevision{ID: "test:workflow/root", Version: "1.0.0"}, Digest: "root",
		Maps:     map[string]*Plan{"map": first},
		Branches: map[string]map[string]*Plan{"parallel": {"first": first, "second": second}},
	}
	got := MissingChildOutcomeRoutes(root, first)
	var pointers []string
	for _, route := range got {
		if route.Child.Digest != "body" {
			t.Fatalf("wrong child: %+v", route)
		}
		pointers = append(pointers, route.Caller.Digest+route.Pointer())
	}
	want := []string{
		"first/definition/stages/invoke~1x/on/rejected", "first/definition/stages/loop/on_complete/rejected",
		"second/definition/stages/invoke~1x/on/rejected", "second/definition/stages/loop/on_complete/rejected",
	}
	if !slices.Equal(pointers, want) {
		t.Fatalf("violations = %v, want %v", pointers, want)
	}
}
