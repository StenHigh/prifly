package flow

import (
	"cmp"
	"maps"
	"slices"
)

// MissingChildOutcomeRoute locates an omitted route in a compiled caller.
type MissingChildOutcomeRoute struct {
	Caller  Ref
	Stage   string
	Child   Ref
	Outcome string
	Field   string
}

func (r MissingChildOutcomeRoute) Pointer() string {
	return "/definition/stages/" + escapePointer(r.Stage) + "/" + r.Field + "/" + escapePointer(r.Outcome)
}

// MissingChildOutcomeRoutes checks validated plans without changing their
// admission or routing rules. The closure includes only resolved child plans.
func MissingChildOutcomeRoutes(roots ...*Plan) []MissingChildOutcomeRoute {
	visited := map[Ref]bool{}
	outcomes := map[Ref][]string{}
	var missing []MissingChildOutcomeRoute
	ref := func(plan *Plan) Ref {
		return Ref{ID: plan.Workflow.ID, Version: plan.Workflow.Version, Digest: plan.Digest}
	}
	var visit func(*Plan)
	visit = func(plan *Plan) {
		caller := ref(plan)
		if visited[caller] {
			return
		}
		visited[caller] = true
		check := func(id string, child *Plan, field string, routes map[string]string, omit []string) {
			childRef := ref(child)
			finishes, known := outcomes[childRef]
			if !known {
				var declared []string
				for _, stage := range child.Workflow.Definition.Stages {
					if stage.Kind == "finish" {
						declared = append(declared, stage.Outcome)
					}
				}
				slices.Sort(declared)
				finishes = slices.Compact(declared)
				outcomes[childRef] = finishes
			}
			for _, outcome := range finishes {
				if routes[outcome] == "" && !slices.Contains(omit, outcome) {
					missing = append(missing, MissingChildOutcomeRoute{Caller: caller, Stage: id, Child: childRef, Outcome: outcome, Field: field})
				}
			}
			visit(child)
		}
		for id, child := range plan.Calls {
			check(id, child, "on", plan.Workflow.Definition.Stages[id].On, nil)
		}
		for id, body := range plan.Repeats {
			stage := plan.Workflow.Definition.Stages[id]
			if stage.Kind != "repeat" {
				visit(body)
				continue
			}
			omit := stage.ContinueOn
			if possiblePredicateTruths(stage.Until) == canBeTrue {
				omit = nil
			}
			check(id, body, "on_complete", stage.OnComplete, omit)
		}
		for child := range maps.Values(plan.Maps) {
			visit(child)
		}
		for branches := range maps.Values(plan.Branches) {
			for child := range maps.Values(branches) {
				visit(child)
			}
		}
	}
	for _, root := range roots {
		visit(root)
	}
	compareRef := func(a, b Ref) int {
		return cmp.Or(cmp.Compare(a.ID, b.ID), cmp.Compare(a.Version, b.Version), cmp.Compare(a.Digest, b.Digest))
	}
	slices.SortFunc(missing, func(a, b MissingChildOutcomeRoute) int {
		return cmp.Or(compareRef(a.Caller, b.Caller), cmp.Compare(a.Stage, b.Stage), compareRef(a.Child, b.Child),
			cmp.Compare(a.Outcome, b.Outcome), cmp.Compare(a.Field, b.Field))
	})
	return missing
}

type predicateTruths uint8

const (
	canBeFalse predicateTruths = 1 << iota
	canBeTrue
	canBeUnknown
	allPredicateTruths = canBeFalse | canBeTrue | canBeUnknown
)

// Only successful results appear in the set. A dynamic read may fail but
// does not remove any successful result. An unavoidable error has no result,
// even under a parent with a literal that would determine its boolean value.
func possiblePredicateTruths(predicate Predicate) predicateTruths {
	switch predicate.Op {
	case "exists":
		return canBeFalse | canBeTrue
	case "eq", "ne":
		if predicate.Left == nil || predicate.Right == nil {
			return 0
		}
		if predicate.Left.Ref != nil || predicate.Right.Ref != nil {
			return allPredicateTruths
		}
		nodes := 0
		truth, err := evaluatePredicate(predicate, nil, "", 1, &nodes)
		if err != nil {
			return 0
		}
		switch truth {
		case TruthTrue:
			return canBeTrue
		case TruthFalse:
			return canBeFalse
		default:
			return canBeUnknown
		}
	case "all", "any":
		// For "all", false determines the result and true is the identity.
		// For "any" the roles are reversed. Both still evaluate every child.
		determining, identity := canBeFalse, canBeTrue
		if predicate.Op == "any" {
			determining, identity = canBeTrue, canBeFalse
		}
		result := identity
		for _, child := range predicate.Args {
			next := possiblePredicateTruths(child)
			if next == 0 {
				return 0
			}
			var combined predicateTruths
			if (result|next)&determining != 0 {
				combined |= determining
			}
			if result&next&identity != 0 {
				combined |= identity
			}
			if result&canBeUnknown != 0 && next&(canBeUnknown|identity) != 0 ||
				next&canBeUnknown != 0 && result&identity != 0 {
				combined |= canBeUnknown
			}
			result = combined
		}
		return result
	default:
		return allPredicateTruths
	}
}
