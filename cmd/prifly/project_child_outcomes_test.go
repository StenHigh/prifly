package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stenhigh/prifly/internal/flow"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

const childOutcomeFolder = ".prifly/workflows/neutral/"

func childOutcomeFixture(t *testing.T, profile string, preflight bool) (string, string) {
	t.Helper()
	root, authority := newProjectFixture(t)
	cfg := "schema_version: prifly-project-profile/" + profile + "\n" + projectHostsYAML + `packages: {neutral: {source: .prifly/workflows/neutral}}
launches:
  neutral:
    title: Child outcome fixture
    description: Exercise a child Outcome through Project CLI.
    kind: workflow
    workflow: .prifly/workflows/neutral/workflow.yaml
`
	if preflight {
		cfg += "    preflight: {executable: shell, args: [preflight.sh], timeout_ms: 10000}\n"
		if code, _, stderr := runCLI(t, "project", "local", "set", "--repository", root, "--allow-executable", "shell=/bin/sh"); code != 0 {
			t.Fatalf("allow preflight: %d %s", code, stderr)
		}
	}
	writeFixtureFile(t, root, ".prifly/project.yaml", cfg)
	writeFixtureFile(t, root, childOutcomeFolder+"workflows/child.yaml", `authoring: prifly-workflow/1
id: neutral:workflow/child
schema_version: "4"
version: 1.0.0
title: Child
refs: {local_policy: "{{local_policy}}"}
inputs: {}
limits: {max_step_instances: 1, max_control_transitions: 5, max_parallelism: 1, max_child_depth: 1}
policy_ref: local_policy
entry: choose
stages:
  choose:
    kind: choice
    selection: exclusive
    branches:
      - id: accept
        predicate: {op: eq, left: false, right: true}
        next: done
    default: stop
  done: {kind: finish, outcome: succeeded}
  stop: {kind: finish, outcome: rejected}
`)
	return root, authority
}

const childOutcomeCall = `  invoke:
    kind: call
    workflow_ref: child
    on: {succeeded: done}
`

func writeChildOutcomeParent(t *testing.T, root, stage, inputs string) {
	t.Helper()
	writeFixtureFile(t, root, childOutcomeFolder+"workflow.yaml", `authoring: prifly-project-workflow/1
package:
  id: neutral:package/parent
  version: 1.0.0
  description: Child outcome fixture.
  requires_core_protocol: "1"
  references: {local_policy: "core:policy/local@3.0.0"}
id: neutral:workflow/parent
schema_version: "4"
version: 1.0.0
title: Parent
refs:
  local_policy: "{{local_policy}}"
  child: "{{workflow_child}}"
inputs: `+inputs+`
limits: {max_step_instances: 2, max_control_transitions: 25, max_parallelism: 1, max_child_depth: 2}
policy_ref: local_policy
entry: invoke
stages:
`+stage+`  done: {kind: finish, outcome: succeeded}
`)
}

func checkMissingChildRouteProblem(t *testing.T, exit int, out, stderr, pointer string) {
	t.Helper()
	var problem prifly.Problem
	if exit != 2 || out != "" || json.Unmarshal([]byte(stderr), &problem) != nil ||
		problem.Code != "project_missing_child_outcome_route" || problem.Retryable || len(problem.Violations) != 1 ||
		problem.Violations[0].Pointer != pointer || len(problem.SafeNextActions) != 1 || problem.SafeNextActions[0] != "project.compile" {
		t.Fatalf("want one pre-execution route Problem: exit=%d stdout=%s stderr=%s", exit, out, stderr)
	}
	if reason := problem.Violations[0].Reason; !strings.Contains(reason, "neutral:workflow/child@") ||
		!strings.Contains(reason, "neutral:workflow/parent@") || strings.Count(reason, "#sha256:") != 2 {
		t.Fatalf("diagnostic lacks exact caller or child: %s", reason)
	}
	if err := flow.ValidateProtocol("Problem", []byte(stderr)); err != nil {
		t.Fatalf("invalid Problem contract: %v", err)
	}
}

func childOutcomeRun(t *testing.T, authority string, args []string, failure, outcome string) {
	t.Helper()
	exit, out, stderr := runCLI(t, args...)
	var start projectStartResult
	if exit != 0 || json.Unmarshal([]byte(out), &start) != nil || start.Run.Run.ID == "" {
		t.Fatalf("start=%d stdout=%s stderr=%s", exit, out, stderr)
	}
	if exit, _, stderr := runCLI(t, "--project", authority, "run", "drive", start.Run.Run.ID); exit != 0 {
		t.Fatalf("drive=%d %s", exit, stderr)
	}
	exit, out, stderr = runCLI(t, "--project", authority, "run", "status", start.Run.Run.ID)
	if exit != 0 {
		t.Fatalf("status=%d %s", exit, stderr)
	}
	var status struct {
		Run struct {
			Status  string `json:"status"`
			Outcome string `json:"outcome"`
		} `json:"run"`
		Failure struct{ Code string } `json:"failure"`
	}
	if json.Unmarshal([]byte(out), &status) != nil || status.Failure.Code != failure || status.Run.Outcome != outcome ||
		failure != "" && status.Run.Status != "failed" || outcome != "" && status.Run.Status != "completed" {
		t.Fatalf("want failure=%q outcome=%q, got %s", failure, outcome, out)
	}
}

func TestProjectStrictCallOutcomeRoutes(t *testing.T) {
	t.Parallel()
	root, authority := childOutcomeFixture(t, "3", true)
	writeChildOutcomeParent(t, root, childOutcomeCall, "{}")
	output := filepath.Join(t.TempDir(), "compiled")
	compile := []string{"--project", authority, "project", "compile", "--repository", root, "--host", "codex-cli", "--package", "neutral", "--output", output}
	start := []string{"--project", authority, "project", "start", "--repository", root, "--host", "codex-cli", "--launch", "neutral"}
	strict := "--strict-child-outcome-routes"
	exit, out, stderr := runCLI(t, append(compile, strict)...)
	checkMissingChildRouteProblem(t, exit, out, stderr, "/definition/stages/invoke/on/rejected")
	if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("strict Compile left an output: %v", err)
	}
	gitBefore := gitFixture(t, root, "status", "--porcelain=v1", "--untracked-files=all")
	packagesBefore := readChildOutcomeAuthority(t, authority)
	worktreesBefore := gitFixture(t, root, "worktree", "list", "--porcelain")
	exit, out, stderr = runCLI(t, append(start, strict)...)
	checkMissingChildRouteProblem(t, exit, out, stderr, "/definition/stages/invoke/on/rejected")
	if gitFixture(t, root, "status", "--porcelain=v1", "--untracked-files=all") != gitBefore ||
		gitFixture(t, root, "worktree", "list", "--porcelain") != worktreesBefore ||
		!reflect.DeepEqual(readChildOutcomeAuthority(t, authority), packagesBefore) {
		t.Fatal("strict refusal changed Git, claims or the authority")
	}
	// The hook file does not exist yet. A Start that invoked it could not
	// return the route Problem above.
	writeFixtureFile(t, root, "preflight.sh", "#!/bin/sh\nexit 0\n")
	if exit, _, stderr := runCLI(t, compile...); exit != 0 {
		t.Fatalf("plain compile=%d %s", exit, stderr)
	}
	childOutcomeRun(t, authority, start, "unhandled_child_outcome", "")
	for _, change := range []string{"succeeded: done, operation_failed: done", "succeeded: missing"} {
		writeChildOutcomeParent(t, root, strings.Replace(childOutcomeCall, "succeeded: done", change, 1), "{}")
		args := slices.Clone(compile)
		args[len(args)-1] = filepath.Join(t.TempDir(), "invalid")
		exit, _, stderr := runCLI(t, append(args, strict)...)
		if exit != 2 || strings.Contains(stderr, "project_missing_child_outcome_route") {
			t.Fatalf("strict checking masked the normal validation for %s: %d %s", change, exit, stderr)
		}
	}

	fixed := strings.Replace(childOutcomeCall, "succeeded: done", "succeeded: done, rejected: done", 1)
	writeChildOutcomeParent(t, root, fixed, "{}")
	writeFixtureFile(t, root, "preflight.sh", "#!/bin/sh\nprintf 'called\n' >> calls.log\nprintf 'not a workflow\n' > "+childOutcomeFolder+"workflow.yaml\n")
	childOutcomeRun(t, authority, append(start, strict), "", "succeeded")
	if content, err := os.ReadFile(filepath.Join(root, "calls.log")); err != nil || string(content) != "called\n" {
		t.Fatalf("preflight should run exactly once after the strict check: %q %v", content, err)
	}
}

func TestProjectStrictRepeatOutcomeRoutes(t *testing.T) {
	t.Parallel()
	root, authority := childOutcomeFixture(t, "3", false)
	writeFixtureFile(t, root, childOutcomeFolder+"schemas/value.yaml", "id: neutral:schema/value\nversion: 1.0.0\ntype: object\n")
	inputs := `{value: {schema_ref: "{{schema_value}}"}}`
	input := filepath.Join(t.TempDir(), "input.json")
	if err := os.WriteFile(input, []byte(`{"signal":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	repeat := `  invoke:
    kind: repeat
    body_workflow_ref: child
    initial_bindings: {}
    next_bindings: {}
    continue_on: [rejected]
    until: PREDICATE
    max_iterations: 1
    on_complete: {succeeded: done}
    on_limit: done
`
	start := []string{"--project", authority, "project", "start", "--repository", root, "--host", "codex-cli", "--launch", "neutral", "--input", "value=" + input, "--strict-child-outcome-routes"}
	writeChildOutcomeParent(t, root, strings.Replace(repeat, "PREDICATE", "{op: exists, ref: $inputs.value#/signal}", 1), inputs)
	childOutcomeRun(t, authority, start, "unhandled_outcome", "")
	static := strings.Replace(repeat, "PREDICATE", "{op: any, args: [true, {op: exists, ref: $inputs.value#/signal}]}", 1)
	writeChildOutcomeParent(t, root, static, inputs)
	exit, out, stderr := runCLI(t, start...)
	checkMissingChildRouteProblem(t, exit, out, stderr, "/definition/stages/invoke/on_complete/rejected")
	compile := []string{"--project", authority, "project", "compile", "--repository", root, "--host", "codex-cli", "--package", "neutral", "--output", filepath.Join(t.TempDir(), "compiled"), "--strict-child-outcome-routes"}
	exit, out, stderr = runCLI(t, compile...)
	checkMissingChildRouteProblem(t, exit, out, stderr, "/definition/stages/invoke/on_complete/rejected")
	nonContinuing := strings.Replace(strings.Replace(repeat, "continue_on: [rejected]", "continue_on: [succeeded]", 1), "PREDICATE", "false", 1)
	nonContinuing = strings.Replace(nonContinuing, "    on_limit: done", "    on_limit: done\n    on_unknown: done\n    on_error: done", 1)
	writeChildOutcomeParent(t, root, nonContinuing, inputs)
	exit, out, stderr = runCLI(t, start...)
	checkMissingChildRouteProblem(t, exit, out, stderr, "/definition/stages/invoke/on_complete/rejected")
	writeChildOutcomeParent(t, root, strings.Replace(repeat, "PREDICATE", "{op: all, args: [false, {op: exists, ref: $inputs.value#/signal}]}", 1), inputs)
	childOutcomeRun(t, authority, start, "", "succeeded")
	for _, predicate := range []string{"{op: any, args: [true, {op: exists, ref: $inputs.value#/signal}]}", "{op: exists, ref: $inputs.value#/signal}"} {
		fixed := strings.Replace(repeat, "succeeded: done", "succeeded: done, rejected: done", 1)
		writeChildOutcomeParent(t, root, strings.Replace(fixed, "PREDICATE", predicate, 1), inputs)
		childOutcomeRun(t, authority, start, "", "succeeded")
	}
}

func readChildOutcomeAuthority(t *testing.T, authority string) prifly.PackageRecord {
	t.Helper()
	engine, err := prifly.Open(authority, true)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	runs, err := engine.Runs(context.Background())
	if err != nil || len(runs) != 0 {
		t.Fatalf("strict refusal left Runs: %v, %v", runs, err)
	}
	packages, err := engine.Packages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return packages
}

func childOutcomeBrief(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFixtureFile(t, dir, "brief.json", `{"schema_version":"1","id":"neutral:brief/outcome","subject":"Check outcomes","desired_outcome":"Route the child Outcome","in_scope":["fixture"],"out_of_scope":[],"completion_criteria":["child outcome handled"],"source_refs":[],"assumptions":[],"confirmation":"explicit"}`)
	return filepath.Join(dir, "brief.json")
}

func TestProjectStrictLegacyCompileBeforeOutput(t *testing.T) {
	t.Parallel()
	root, authority := childOutcomeFixture(t, "2", false)
	writeChildOutcomeParent(t, root, childOutcomeCall, "{}")
	output := filepath.Join(t.TempDir(), "missing-parent", "compiled")
	args := []string{"--project", authority, "project", "compile", "--repository", root, "--host", "codex-cli", "--package", "neutral", "--output", output}
	var stdout, stderr bytes.Buffer
	exit := execute(context.Background(), append(slices.Clone(args), "--strict-child-outcome-routes"), &stdout, &stderr)
	checkMissingChildRouteProblem(t, exit, stdout.String(), stderr.String(), "/definition/stages/invoke/on/rejected")
	if exit, _, stderr := runCLI(t, append(slices.Clone(args), "--strict-child-outcome-routes=false")...); exit == 0 || !strings.Contains(stderr, `"code":"not_found"`) {
		t.Fatalf("legacy plain Compile should reach mkdir and fail: exit=%d %s", exit, stderr)
	}
	writeChildOutcomeParent(t, root, strings.Replace(childOutcomeCall, "succeeded: done", "succeeded: done, rejected: done", 1), "{}")
	gitFixture(t, root, "add", ".")
	gitFixture(t, root, "commit", "-qm", "Fixture")
	childOutcomeRun(t, authority, []string{"--project", authority, "project", "start", "--repository", root, "--host", "codex-cli", "--launch", "neutral",
		"--brief", childOutcomeBrief(t), "--workspace", "checkout", "--strict-child-outcome-routes"}, "", "succeeded")
}

func TestProjectStrictStartIgnoresUncalledWorkflowAndPreservesReview(t *testing.T) {
	t.Parallel()
	root, authority := childOutcomeFixture(t, "3", false)
	writeChildOutcomeParent(t, root, childOutcomeCall, "{}")
	path := filepath.Join(root, childOutcomeFolder, "workflow.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	neighbor := strings.Replace(string(data), "neutral:workflow/parent", "neutral:workflow/neighbor", 1)
	writeFixtureFile(t, root, childOutcomeFolder+"workflows/neighbor.yaml", neighbor[strings.Index(neighbor, "id: neutral:workflow/neighbor"):])
	unifiedRewriteFixture(t, filepath.Join(root, childOutcomeFolder, "workflows/neighbor.yaml"), func(v map[string]any) {
		v["authoring"] = "prifly-workflow/1"
	})
	fixed := strings.Replace(childOutcomeCall, "succeeded: done", "succeeded: done, rejected: done", 1)
	writeChildOutcomeParent(t, root, fixed, "{}")
	compile := []string{"--project", authority, "project", "compile", "--repository", root, "--package", "neutral", "--output", filepath.Join(t.TempDir(), "compiled"), "--strict-child-outcome-routes"}
	exit, out, stderr := runCLI(t, compile...)
	if exit != 2 || out != "" || !strings.Contains(stderr, "project_missing_child_outcome_route") || !strings.Contains(stderr, "workflow/neighbor") {
		t.Fatalf("Compile must diagnose the neighboring root: %d %s %s", exit, out, stderr)
	}

	queueCLISummary(t, queueCLICommand(t, "project", "queue", "add", "--repository", root,
		"--input", queueCLIRequest(t, root, "Review route coverage"), "--command-id", "strict:task"))
	task := queueCLISummary(t, queueCLICommand(t, "project", "queue", "claim-next", "--repository", root, "--owner", "host:strict", "--command-id", "strict:claim"))
	shared := append([]string{"--repository", root, "--launch", "neutral", "--host", "codex-cli"}, queueSelectionArgs(task)...)
	prepared := queueCLICommand(t, append([]string{"project", "questionnaire", "--prepare"}, shared...)...)
	var summary projectLaunchSummary
	if err := json.Unmarshal([]byte(prepared), &summary); err != nil || summary.ReviewDigest == "" {
		t.Fatalf("prepare: %v %s", err, prepared)
	}
	start := append(append([]string{"project", "start"}, shared...), "--expected-launch-digest", summary.ReviewDigest, "--command-id", "strict:replay")
	show := []string{"project", "queue", "show", "--repository", root, "--task-id", task.ID}
	before := queueCLICommand(t, show...)
	writeChildOutcomeParent(t, root, childOutcomeCall, "{}")
	exit, out, stderr = runCLI(t, append(slices.Clone(start), "--strict-child-outcome-routes")...)
	checkMissingChildRouteProblem(t, exit, out, stderr, "/definition/stages/invoke/on/rejected")
	if after := queueCLICommand(t, show...); before != after {
		t.Fatal("strict refusal changed the queue")
	}
	writeChildOutcomeParent(t, root, fixed, "{}")
	first := queueCLICommand(t, append(slices.Clone(start), "--strict-child-outcome-routes")...)
	writeChildOutcomeParent(t, root, childOutcomeCall, "{}")
	if replay := queueCLICommand(t, append(slices.Clone(start), "--strict-child-outcome-routes=false")...); replay != first {
		t.Fatalf("flag changed the receipt: %s versus %s", replay, first)
	}
	for _, command := range [][]string{{"questionnaire", "--prepare"}, {"continue"}, {"recover"}} {
		args := append(append([]string{"project"}, command...), shared...)
		if exit, _, stderr := runCLI(t, append(args, "--strict-child-outcome-routes")...); exit != 2 || !strings.Contains(stderr, "flag provided but not defined") {
			t.Fatalf("%v accepted the strict flag: %d %s", command, exit, stderr)
		}
	}
}

func TestProjectStrictOutcomeRouteProblemTruncatesAfterSorting(t *testing.T) {
	t.Parallel()
	child := &flow.Plan{Digest: "sha256:" + strings.Repeat("a", 64), Workflow: flow.WorkflowRevision{ID: "test:workflow/child", Version: "1.0.0"}}
	child.Workflow.Definition.Stages = map[string]flow.Stage{"done": {Kind: "finish", Outcome: "rejected"}}
	caller := &flow.Plan{
		Digest: "sha256:" + strings.Repeat("b", 64), Workflow: flow.WorkflowRevision{ID: "test:workflow/caller", Version: "1.0.0"},
		Calls: make(map[string]*flow.Plan),
	}
	caller.Workflow.Definition.Stages = make(map[string]flow.Stage)
	for i := 129; i >= 0; i-- {
		id := fmt.Sprintf("invoke~/%03d", i)
		caller.Calls[id] = child
		caller.Workflow.Definition.Stages[id] = flow.Stage{Kind: "call"}
	}
	err := projectCheckChildOutcomeRoutes(child, caller, caller)
	var fault *prifly.Fault
	if !errors.As(err, &fault) || len(fault.Violations) != 128 || !strings.Contains(fault.Message, "130 missing") || !strings.Contains(fault.Message, "2 routes are omitted") {
		t.Fatalf("wrong typed diagnostic: %+v", fault)
	}
	again := projectCheckChildOutcomeRoutes(caller, child)
	if !reflect.DeepEqual(err, again) ||
		fault.Violations[0].Pointer != "/definition/stages/invoke~0~1000/on/rejected" ||
		fault.Violations[127].Pointer != "/definition/stages/invoke~0~1127/on/rejected" {
		t.Fatal("the visible violations are unstable or incorrectly escaped")
	}
}

func TestProjectStrictChecksBothEffectiveB2Variants(t *testing.T) {
	t.Parallel()
	root, authority := writeUnifiedImportFixture(t)
	compile := func(strict bool) (projectCompileResult, string) {
		t.Helper()
		output := filepath.Join(t.TempDir(), "compiled")
		out := queueCLICommand(t, "--project", authority, "project", "compile", "--repository", root,
			"--package", "transport", "--output", output, "--explain", fmt.Sprintf("--strict-child-outcome-routes=%t", strict))
		validateUnifiedView(t, "ProjectCompileV4", []byte(out))
		var result projectCompileResult
		if err := json.Unmarshal([]byte(out), &result); err != nil {
			t.Fatal(err)
		}
		return result, output
	}
	plain, plainDir := compile(false)
	strict, strictDir := compile(true)
	plain.Output, strict.Output = "", ""
	if !reflect.DeepEqual(plain, strict) {
		t.Fatal("strict flag changed the b2 Compile response")
	}
	packageBytes := func(dir string) map[string]string {
		t.Helper()
		files := make(map[string]string)
		err := fs.WalkDir(os.DirFS(dir), ".", func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, err := os.ReadFile(filepath.Join(dir, path))
			files[path] = string(data)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return files
	}
	if !reflect.DeepEqual(packageBytes(plainDir), packageBytes(strictDir)) {
		t.Fatal("strict flag changed the b2 sealed package")
	}
	unifiedRewriteFixture(t, filepath.Join(root, ".prifly/workflows/transport/workflow.yaml"), func(v map[string]any) {
		for _, id := range []string{"first", "second"} {
			delete(v["stages"].(map[string]any)[id].(map[string]any)["on"].(map[string]any), "rejected")
		}
	})
	updated, updatedDir := compile(false)
	var effective flow.WorkflowRevision
	for _, component := range updated.Components {
		if component.Ref.ID != "report-probe:workflow/transport" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(updatedDir, component.Path))
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(data, &effective); err != nil {
			t.Fatal(err)
		}
	}
	first, second := effective.Definition.Stages["first"], effective.Definition.Stages["second"]
	childA, childB := first.WorkflowRef, second.WorkflowRef
	if childA.ID == "" || childA.ID != childB.ID || childA == childB {
		t.Fatalf("fixture must resolve two different b2 revisions of one workflow: %v %v", childA, childB)
	}
	output := filepath.Join(t.TempDir(), "refused")
	exit, out, stderr := runCLI(t, "--project", authority, "project", "compile", "--repository", root,
		"--package", "transport", "--output", output, "--explain", "--strict-child-outcome-routes")
	var p prifly.Problem
	if exit != 2 || out != "" || json.Unmarshal([]byte(stderr), &p) != nil ||
		p.Code != "project_missing_child_outcome_route" || len(p.Violations) != 2 ||
		p.Violations[0].Pointer != "/definition/stages/first/on/rejected" || !strings.Contains(p.Violations[0].Reason, childA.String()) ||
		p.Violations[1].Pointer != "/definition/stages/second/on/rejected" || !strings.Contains(p.Violations[1].Reason, childB.String()) {
		t.Fatalf("expected diagnostic for both effective b2 variants: %d %s %s", exit, out, stderr)
	}
}

func TestProjectStrictRefusalDoesNotReserveEpic(t *testing.T) {
	t.Parallel()
	root, authority := childOutcomeFixture(t, "3", true)
	writeChildOutcomeParent(t, root, childOutcomeCall, "{}")
	if err := os.CopyFS(filepath.Join(root, ".prifly/workflows/coordinator"),
		os.DirFS("../../examples/workflows/epic-artifacts/coordinator")); err != nil {
		t.Fatal(err)
	}
	unifiedRewriteFixture(t, filepath.Join(root, ".prifly/project.yaml"), func(v map[string]any) {
		v["packages"].(map[string]any)["coordinator"] = map[string]string{"source": ".prifly/workflows/coordinator"}
		v["launches"].(map[string]any)["coordinator"] = map[string]string{
			"title": "Coordinator", "description": "Wait for epic results", "kind": "workflow",
			"workflow": ".prifly/workflows/coordinator/workflow.yaml",
		}
	})
	writeFixtureFile(t, root, "ticket.json", `{"status":"pending"}`)
	launch := queueCLICommand(t, "project", "start", "--repository", root, "--host", "codex-cli", "--launch", "coordinator",
		"--input", "ticket="+filepath.Join(root, "ticket.json"))
	var coordinator projectStartResult
	if err := json.Unmarshal([]byte(launch), &coordinator); err != nil {
		t.Fatal(err)
	}
	engine, err := prifly.Open(authority, false)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	ctx := context.Background()
	ticket, _, err := engine.Artifact(coordinator.Run.Run.Inputs["ticket"])
	if err != nil || ticket.SchemaRef == nil {
		t.Fatalf("epic event schema: %v %v", ticket.SchemaRef, err)
	}
	plan := prifly.EpicPlan{SchemaVersion: prifly.EpicPlanVersion, OrchestratorRunID: coordinator.RunID,
		CompletionStage: "wait", ApprovedBy: "owner", Host: "codex-cli", Parallelism: 1, Answerers: []string{"owner"},
		Tasks: []prifly.EpicTaskDefinition{{ID: "route", Description: "Review the route", DependsOn: []string{}, Launches: []string{"neutral"},
			Result: prifly.EpicResultContract{Output: "report", Schema: *ticket.SchemaRef, Verifier: "check"}}}}
	if result, err := engine.OpenEpic(ctx, "strict:epic", plan); err != nil || result.Receipt.Rejection != nil {
		t.Fatalf("open epic: %+v %v", result.Receipt.Rejection, err)
	}
	for i, action := range []string{"open-chat", "chat-created"} {
		command := prifly.EpicCommand{
			SchemaVersion: prifly.EpicCommandVersion, OrchestratorID: coordinator.RunID,
			CommandID: "strict:" + action, Action: action, TaskID: "route",
			ExpectedVersion: int64(i + 1), OperationID: "strict:chat",
		}
		if action == "chat-created" {
			command.ChatID = "chat:strict"
		}
		if result, err := engine.ApplyEpic(ctx, command); err != nil || result.Receipt.Rejection != nil {
			t.Fatalf("%s: %+v %v", action, result.Receipt.Rejection, err)
		}
	}
	before, err := engine.EpicView(ctx, coordinator.RunID)
	if err != nil {
		t.Fatal(err)
	}
	exit, out, stderr := runCLI(t, "project", "start", "--repository", root, "--host", "codex-cli", "--launch", "neutral",
		"--epic-run", coordinator.RunID, "--epic-task", "route", "--epic-chat", "chat:strict", "--command-id", "strict:epic-start",
		"--expected-launch-digest", "sha256:"+strings.Repeat("a", 64), "--strict-child-outcome-routes")
	checkMissingChildRouteProblem(t, exit, out, stderr, "/definition/stages/invoke/on/rejected")
	if after, err := engine.EpicView(ctx, coordinator.RunID); err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("strict refusal reserved a launch: %+v %v", after, err)
	}
}

func TestProjectStrictUsesInstalledExactChildRevision(t *testing.T) {
	t.Parallel()
	root, authority := childOutcomeFixture(t, "2", false)
	original := filepath.Join(root, childOutcomeFolder, "workflows/child.yaml")
	child, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(original); err != nil {
		t.Fatal(err)
	}
	unifiedRewriteFixture(t, filepath.Join(root, ".prifly/project.yaml"), func(v map[string]any) {
		v["packages"].(map[string]any)["provider"] = map[string]string{"source": ".prifly/workflows/provider"}
	})
	for _, version := range []string{"1.0.0", "2.0.0"} {
		body := strings.Replace(string(child), "authoring: prifly-workflow/1", `authoring: prifly-project-workflow/1
package:
  id: neutral:package/provider
  version: VERSION
  description: Installed child Outcome fixture.
  requires_core_protocol: "1"
  references: {local_policy: "core:policy/local@3.0.0"}`, 1)
		body = strings.Replace(body, "VERSION", version, 1)
		if version == "2.0.0" {
			body = strings.Replace(body, "version: 1.0.0", "version: 2.0.0", 1)
			body = strings.Replace(body, "outcome: rejected", "outcome: partial", 1)
		}
		writeFixtureFile(t, root, ".prifly/workflows/provider/workflow.yaml", body)
		output := filepath.Join(t.TempDir(), "provider")
		queueCLICommand(t, "--project", authority, "project", "compile", "--repository", root,
			"--host", "codex-cli", "--package", "provider", "--output", output)
		queueCLICommand(t, "--project", authority, "package", "import", "--dir", output, "--reason", "install explicit child revision")
	}
	writeChildOutcomeParent(t, root, childOutcomeCall, "{}")
	parent := filepath.Join(root, childOutcomeFolder, "workflow.yaml")
	setVersion := func(version string) {
		t.Helper()
		unifiedRewriteFixture(t, parent, func(v map[string]any) {
			pkg := v["package"].(map[string]any)
			pkg["references"].(map[string]any)["workflow_child"] = "neutral:workflow/child@" + version
		})
	}
	setVersion("1.0.0")
	compile := []string{"--project", authority, "project", "compile", "--repository", root, "--host", "codex-cli",
		"--package", "neutral", "--output", filepath.Join(t.TempDir(), "compiled")}
	start := []string{"--project", authority, "project", "start", "--repository", root, "--host", "codex-cli", "--launch", "neutral", "--brief", childOutcomeBrief(t)}
	for _, args := range [][]string{compile, start} {
		exit, out, stderr := runCLI(t, append(slices.Clone(args), "--strict-child-outcome-routes")...)
		checkMissingChildRouteProblem(t, exit, out, stderr, "/definition/stages/invoke/on/rejected")
		if !strings.Contains(stderr, "neutral:workflow/child@1.0.0#sha256:") {
			t.Fatalf("used a different installed child revision: %s", stderr)
		}
	}
	setVersion("9.0.0")
	for _, args := range [][]string{compile, start} {
		exit, _, stderr := runCLI(t, append(slices.Clone(args), "--strict-child-outcome-routes")...)
		if exit != 2 || !strings.Contains(stderr, "logical reference is not installed") || strings.Contains(stderr, "project_missing_child_outcome_route") {
			t.Fatalf("expected existing resolver error: %d %s", exit, stderr)
		}
	}
}
