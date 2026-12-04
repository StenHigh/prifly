package main

import (
	"fmt"

	"github.com/stenhigh/prifly/internal/flow"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

func projectCheckChildOutcomeRoutes(plans ...*flow.Plan) error {
	const maxViolations = 128
	missing := flow.MissingChildOutcomeRoutes(plans...)
	if len(missing) == 0 {
		return nil
	}
	visible := min(len(missing), maxViolations)
	message := fmt.Sprintf("Found %d missing child outcome routes. Add the routes in the caller's source or declared extension and repeat the check.", len(missing))
	if hidden := len(missing) - visible; hidden > 0 {
		message += fmt.Sprintf(" %d routes are omitted from this report.", hidden)
	}
	violations := make([]prifly.Violation, 0, visible)
	for _, route := range missing[:visible] {
		kind := "call"
		if route.Field == "on_complete" {
			kind = "repeat"
		}
		violations = append(violations, prifly.Violation{
			Pointer: route.Pointer(),
			Reason: fmt.Sprintf("%s %q in %s invokes %s and needs %s.%s for outcome %q.",
				kind, route.Stage, route.Caller, route.Child, route.Field, route.Outcome, route.Outcome),
		})
	}
	return &prifly.Fault{Code: "project_missing_child_outcome_route", Message: message, Violations: violations}
}

func projectLaunchRouteCheck(root string, launch projectLaunch, legacyPath *string) projectPackageRouteCheck {
	return func(components []projectCompileComponent, build *projectBuildProvenance, plans map[string]*flow.Plan) error {
		if build == nil {
			path, err := projectCompiledLaunchWorkflow(root, launch, components)
			if err != nil {
				return err
			}
			*legacyPath = path
			return projectCheckChildOutcomeRoutes(plans[path])
		}
		for _, component := range components {
			if component.Ref == build.RootRef {
				return projectCheckChildOutcomeRoutes(plans[component.Path])
			}
		}
		return refusal("project_compile_invalid_provenance", "root is absent")
	}
}
