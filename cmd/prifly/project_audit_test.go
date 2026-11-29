package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/projectwire"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

func TestProjectWorkflowUpdateRollsBackWhenProfileWriteFails(t *testing.T) {
	t.Parallel()
	source := newWorkflowRepositoryFixture(t, "flows/sample")
	root, _ := newProjectFixture(t)
	if code, _, stderr := runCLI(t, "project", "workflows", "add", source, "--repository", root); code != 0 {
		t.Fatalf("add: %d %s", code, stderr)
	}
	writeFixtureFile(t, source, "flows/sample/README.md", "# update\n")
	gitFixture(t, source, "commit", "-qam", "update")
	folder := projectWorkflowFolderPath(root, "sample")
	writeFixtureFile(t, folder, "project/team.txt", "team changes")
	profile := filepath.Join(root, ".prifly")
	profileFile := filepath.Join(profile, "project.yaml")
	before, err := os.ReadFile(profileFile)
	if err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 {
		t.Skip("root can write to a read-only profile directory")
	}
	if err := os.Chmod(profile, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(profile, 0755) })
	if code, _, _ := runCLI(t, "project", "workflows", "update", "sample", "--repository", root); code == 0 {
		t.Fatal("update succeeded without writing the profile")
	}
	if current, err := os.ReadFile(profileFile); err != nil || !bytes.Equal(current, before) {
		t.Fatalf("profile changed: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(folder, "README.md")); err != nil || string(data) != "# sample\n" {
		t.Fatalf("installed folder changed: %q %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(folder, "project", "team.txt")); err != nil || string(data) != "team changes" {
		t.Fatalf("team content changed: %q %v", data, err)
	}
	if err := os.Chmod(profile, 0755); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runCLI(t, "project", "workflows", "update", "sample", "--repository", root); code != 0 {
		t.Fatalf("retry: %d %s", code, stderr)
	}
	if data, err := os.ReadFile(filepath.Join(folder, "README.md")); err != nil || string(data) != "# update\n" {
		t.Fatalf("retry did not install the update: %q %v", data, err)
	}
}

func TestProjectWorkflowUpdateRejectsDuplicateIdentity(t *testing.T) {
	t.Parallel()
	source := newWorkflowRepositoryFixture(t, "flows/sample", "flows/other")
	root, _ := newProjectFixture(t)
	for _, name := range []string{"sample", "other"} {
		if code, _, stderr := runCLI(t, "project", "workflows", "add", source, "--path", "flows/"+name, "--repository", root); code != 0 {
			t.Fatalf("add %s: %d %s", name, code, stderr)
		}
	}
	forward := strings.Replace(fixtureWorkflowYAML("sample"), "test:package/sample", "test:package/other", 1)
	writeFixtureFile(t, source, "flows/sample/workflow.yaml", forward)
	gitFixture(t, source, "commit", "-qam", "duplicate identity")
	if code, _, stderr := runCLI(t, "project", "workflows", "update", "sample", "--repository", root); code == 0 || !strings.Contains(stderr, "project_workflow_package_conflict") {
		t.Fatalf("duplicate update: %d %s", code, stderr)
	}
	for _, name := range []string{"sample", "other"} {
		if data, err := os.ReadFile(filepath.Join(projectWorkflowFolderPath(root, name), "workflow.yaml")); err != nil || string(data) != fixtureWorkflowYAML(name) {
			t.Fatalf("%s changed: %v", name, err)
		}
	}
}

func TestProjectCompileExplainRefusalLeavesOutputAvailable(t *testing.T) {
	t.Parallel()
	source := newWorkflowRepositoryFixture(t, "flows/sample")
	root, authority := newProjectFixture(t)
	if code, _, stderr := runCLI(t, "project", "workflows", "add", source, "--repository", root); code != 0 {
		t.Fatalf("add: %d %s", code, stderr)
	}
	output := filepath.Join(t.TempDir(), "compiled")
	args := []string{"--project", authority, "project", "compile", "--repository", root, "--host", "codex-cli", "--package", "sample", "--output", output}
	if code, _, stderr := runCLI(t, append(append([]string{}, args...), "--explain")...); code == 0 || !strings.Contains(stderr, "project_composition_marker_required") {
		t.Fatalf("explain: %d %s", code, stderr)
	}
	if _, err := os.Lstat(output); !os.IsNotExist(err) {
		t.Fatalf("refusal left output behind: %v", err)
	}
	if code, _, stderr := runCLI(t, args...); code != 0 {
		t.Fatalf("retry: %d %s", code, stderr)
	}
}

func TestCLIRefMatchesCompiledStepAuthoring(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../../examples/authoring/step-authoring-reference.yaml")
	if err != nil {
		t.Fatal(err)
	}
	value, err := flow.Parse(data, "yaml")
	if err != nil {
		t.Fatal(err)
	}
	component, err := compileProjectComponent("", "", projectPackageDocument{Kind: "step"}, value)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	writeFixtureFile(t, root, "step.yaml", string(data))
	code, out, stderr := runCLI(t, "--project", root, "ref", "step.yaml", "--id", component.Ref.ID, "--version", component.Ref.Version)
	var ref flow.Ref
	if code != 0 || json.Unmarshal([]byte(out), &ref) != nil || ref != component.Ref {
		t.Fatalf("ref: %d %s %s, want %+v", code, out, stderr, component.Ref)
	}
}

func TestMonitorRelatedRunsUsesChronologicalTimes(t *testing.T) {
	t.Parallel()
	all := map[string]monitorRun{}
	rows := []monitorRun{}
	for i, record := range []struct{ id, parent, time string }{
		{"root", "", "2026-11-29T10:01:00Z"},
		{"early", "root", "2026-11-29T10:01:00Z"},
		{"tenth", "root", "2026-11-29T10:01:00.1Z"},
		{"later", "tenth", "2026-11-29T10:01:00.123Z"},
	} {
		run := monitorRun{Source: "source", RunSummary: prifly.RunSummary{ID: record.id, ForkSourceRunID: record.parent, Created: record.time, LastObserved: record.time}}
		all[monitorRunKey(run)] = run
		if i < 3 {
			rows = append(rows, run)
		}
	}
	roots, _, ok := relatedRuns(all, rows, "", "", false)
	if !ok || len(roots) != 1 || roots[0].LatestDescendant == nil || roots[0].LatestDescendant.ID != "later" || roots[0].Descendants != 2 {
		t.Fatalf("related roots: %+v", roots)
	}
	children, _, ok := relatedRuns(all, rows, "root", "source", true)
	if !ok || len(children) != 2 || children[0].ID != "tenth" {
		t.Fatalf("related children: %+v", children)
	}
}

func TestMonitorRelatedRunsBreaksCyclesDeterministically(t *testing.T) {
	t.Parallel()
	all := map[string]monitorRun{}
	matched := []monitorRun{}
	for _, pair := range [][2]string{{"a", "b"}, {"b", "c"}, {"c", "a"}, {"leaf", "c"}, {"self", "self"}} {
		run := monitorRun{Source: "source", RunSummary: prifly.RunSummary{ID: pair[0], ForkSourceRunID: pair[1]}}
		matched = append(matched, run)
		all[monitorRunKey(run)] = run
	}
	roots, _, ok := relatedRuns(all, matched, "", "", false)
	if !ok || len(roots) != 2 || roots[0].ID != "a" || roots[0].Matches != 4 || roots[0].Descendants != 3 || !roots[0].MissingParent ||
		roots[1].ID != "self" || roots[1].Descendants != 0 {
		t.Fatalf("unexpected cycle roots: %+v", roots)
	}
}

func BenchmarkMonitorRelatedRunChain(b *testing.B) {
	for _, size := range []int{512, 1024} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			all := make(map[string]monitorRun, size)
			matched := make([]monitorRun, 0, size)
			parent := ""
			for n := range size {
				id := fmt.Sprint(n)
				run := monitorRun{Source: "source", RunSummary: prifly.RunSummary{ID: id, ForkSourceRunID: parent, Created: "2026-11-29T10:01:00Z", LastObserved: "2026-11-29T10:01:00Z"}}
				all[monitorRunKey(run)] = run
				matched = append(matched, run)
				parent = id
			}
			for b.Loop() {
				relatedRuns(all, matched, "", "", false)
			}
		})
	}
}

func TestProjectStartReceiptContractPrecedence(t *testing.T) {
	t.Parallel()
	decisions := projectPreflight{Declared: true, Sheet: prifly.DecisionSheet{DecisionPolicy: "autonomous"}}
	recovery := projectStartReceiptMode{recovery: true}
	queued := projectStartResult{QueueTask: &prifly.QueueTaskBinding{}}
	named := queued
	named.Workspace = &prifly.WorktreeClaim{Naming: &prifly.WorktreeNameAllocation{}}
	authored := projectCompileResult{AuthorPackage: &projectBuildIdentity{}, BuildKey: "building"}
	composed := authored
	composed.Composition = &projectwire.CompositionReview{}
	unified := composed
	unified.SchemaVersion = "project-compile/4"
	owned := projectLaunchSummary{WorktreeNaming: &projectwire.WorktreeNamingReview{Snapshot: &prifly.WorktreeNamingSnapshot{}}}
	migrationChoice := &prifly.LaunchSchemaMigrationReview{}
	owned.SchemaMigrationChoice = migrationChoice
	for _, test := range []struct {
		name      string
		result    projectStartResult
		compiled  projectCompileResult
		preflight projectPreflight
		summary   projectLaunchSummary
		mode      projectStartReceiptMode
		want      string
	}{
		{name: "start", want: "project-start/1"},
		{name: "recovery", mode: recovery, want: "project-recover/1"},
		{name: "decisions", preflight: decisions, want: "project-start/2"},
		{name: "recovery with decisions", preflight: decisions, mode: recovery, want: "project-recover/1"},
		{name: "author package", compiled: authored, preflight: decisions, want: "project-start/3"},
		{name: "queue", result: queued, compiled: authored, want: "project-start/4"},
		{name: "naming", result: named, compiled: authored, want: "project-start/5"},
		{name: "composition", result: named, compiled: composed, want: "project-start/6"},
		{name: "unified source", result: named, compiled: unified, want: "project-start/7"},
		{name: "owned naming", result: named, compiled: unified, summary: owned, want: "project-start/8"},
		{name: "migration", result: named, compiled: unified, summary: owned, mode: projectStartReceiptMode{migrationID: "migration"}, want: "project-start/10"},
		{name: "epic", result: named, compiled: unified, summary: owned, mode: projectStartReceiptMode{migrationID: "migration", epic: true}, want: "project-start/11"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got := assembleProjectStartResult(test.result, test.compiled, test.preflight, test.summary, test.mode)
			if got.SchemaVersion != test.want || got.QueueTask != test.result.QueueTask ||
				(got.DecisionSheet != nil) != test.preflight.Declared || (got.AutonomyUnanswered != nil) != test.preflight.Declared ||
				got.AuthorPackage != test.compiled.AuthorPackage || got.BuildKey != test.compiled.BuildKey ||
				got.SchemaMigrationID != test.mode.migrationID ||
				(got.LaunchSummary != nil) != (test.compiled.AuthorPackage != nil || test.mode.migrationID != "" || test.mode.epic) {
				t.Fatalf("receipt lost its contract or fields: %s vs %s, %+v", got.SchemaVersion, test.want, got)
			}
			if test.mode.migrationID != "" && got.SchemaMigrationChoice != migrationChoice {
				t.Fatal("receipt lost migration choice")
			}
		})
	}
}
