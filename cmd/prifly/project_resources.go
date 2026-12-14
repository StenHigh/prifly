package main

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/stenhigh/prifly/internal/flow"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

// projectResource is one exclusive resource as extend.yaml declares it, or as
// local.yaml overrides its limit.
type projectResource struct {
	Limit         int64
	Stages        []string
	OffloadStages []string `json:",omitempty"`
}

var projectResourceName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

// projectReadResources reads `resources: {NAME: {limit: N, stages: [...]}}`.
// In local.yaml only the limit is read: which stages hold a resource is the
// workflow's shape, shared by the team, and a machine says only how much of
// it it can take.
func projectReadResources(raw any, local bool) (map[string]projectResource, error) {
	file := "extend.yaml"
	code := "project_extension_invalid"
	if local {
		file, code = "local.yaml", "project_local_invalid"
	}
	object, ok := raw.(map[string]any)
	if !ok {
		return nil, refusal(code, file+" resources maps a resource name to {limit, stages}")
	}
	result := map[string]projectResource{}
	for name, rawResource := range object {
		if !projectResourceName.MatchString(name) {
			return nil, refusal(code, fmt.Sprintf("%s resource %q: a name is lowercase letters, digits, - and _", file, name))
		}
		fields, ok := rawResource.(map[string]any)
		if !ok {
			return nil, refusal(code, file+" resource "+name+" is an object")
		}
		resource := projectResource{Limit: 1}
		for key, value := range fields {
			switch {
			case key == "limit":
				limit, ok := wholeNumber(value)
				if !ok || limit < 1 || limit > prifly.MaxResourceLimit {
					return nil, refusal(code, fmt.Sprintf("%s resource %s: limit is a whole number from 1 to %d", file, name, prifly.MaxResourceLimit))
				}
				resource.Limit = limit
			case !local && (key == "stages" || name == "heavy" && key == "offload_stages"):
				items, ok := value.([]any)
				if !ok || len(items) == 0 {
					return nil, refusal(code, fmt.Sprintf("%s resource %s: %s is a non-empty list of stage ids", file, name, key))
				}
				var stages []string
				for _, item := range items {
					stage, ok := item.(string)
					if !ok || stage == "" || slices.Contains(stages, stage) {
						return nil, refusal(code, fmt.Sprintf("%s resource %s: %s lists each stage id once", file, name, key))
					}
					stages = append(stages, stage)
				}
				if key == "stages" {
					resource.Stages = stages
				} else {
					resource.OffloadStages = stages
				}
			default:
				return nil, refusal(code, fmt.Sprintf("%s resource %s has unknown field %s", file, name, key))
			}
		}
		if !local && len(resource.Stages) == 0 {
			return nil, refusal(code, file+" resource "+name+" names no stages that hold it")
		}
		for _, stage := range resource.OffloadStages {
			if !slices.Contains(resource.Stages, stage) {
				return nil, refusal(code, "heavy offload_stages must also be named in heavy stages")
			}
		}
		result[name] = resource
	}
	return result, nil
}

// projectLaunchResources turns the declaration into what a Run seals: for each
// root stage, the resources it holds, and each resource's limit, with this
// machine's local.yaml limit in place of the shared one. A stage the workflow
// does not have is refused before anything is created.
func projectLaunchResources(root string, declared map[string]projectResource, plan *flow.Plan) (map[string][]string, map[string]int64, *prifly.TestOffload, error) {
	if len(declared) == 0 {
		return nil, nil, nil, nil
	}
	_, local, err := readProjectLocalExecutionAll(root)
	if err != nil {
		return nil, nil, nil, err
	}
	stages, limits := map[string][]string{}, map[string]int64{}
	for name, resource := range declared {
		limits[name] = resource.Limit
		if limit, overridden := local.ResourceLimits[name]; overridden {
			limits[name] = limit
		}
		for _, stage := range resource.Stages {
			if _, exists := plan.Workflow.Definition.Stages[stage]; !exists {
				return nil, nil, nil, refusal("project_resource_stage_unknown", fmt.Sprintf("extend.yaml resource %s names stage %s, which workflow %s does not have", name, stage, plan.Workflow.ID))
			}
			stages[stage] = append(stages[stage], name)
		}
	}
	for stage := range stages {
		slices.Sort(stages[stage])
	}
	heavy := declared["heavy"]
	if len(heavy.OffloadStages) == 0 {
		return stages, limits, nil, nil
	}
	offload := &prifly.TestOffload{Stages: heavy.OffloadStages, MachineProfile: local.TestOffloadProfile}
	if err := offload.Validate(plan, stages); err != nil {
		return nil, nil, nil, err
	}
	return stages, limits, offload, nil
}

// wholeNumber reads an integer whichever numeric type the YAML reader chose.
func wholeNumber(value any) (int64, bool) {
	switch number := value.(type) {
	case int:
		return int64(number), true
	case int64:
		return number, true
	case uint64:
		return int64(number), number <= math.MaxInt64
	case float64:
		return int64(number), number == math.Trunc(number) && math.Abs(number) < 1<<53
	case json.Number:
		parsed, err := number.Int64()
		return parsed, err == nil
	}
	return 0, false
}

// projectResourceLine names the exclusive resources a launch will seal, each
// with its limit and the stages holding it, or nothing when it declares none.
func projectResourceLine(stages map[string][]string, limits map[string]int64) string {
	if len(limits) == 0 {
		return ""
	}
	held := map[string][]string{}
	for stage, names := range stages {
		for _, name := range names {
			held[name] = append(held[name], stage)
		}
	}
	names := make([]string, 0, len(limits))
	for name := range limits {
		names = append(names, name)
	}
	slices.Sort(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		slices.Sort(held[name])
		parts = append(parts, fmt.Sprintf("%s (limit %d) on %s", name, limits[name], strings.Join(held[name], ", ")))
	}
	return "project: exclusive resources this launch holds: " + strings.Join(parts, "; ") + " -- a stage waits with resource_busy while another Run holds its resource at the limit"
}
