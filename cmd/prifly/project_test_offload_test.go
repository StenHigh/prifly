package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	prifly "github.com/stenhigh/prifly/internal/runtime"
)

func TestProjectOffloadLaunchRecordsPlacement(t *testing.T) {
	t.Parallel()
	checkProjectOffloadLaunch(t, "prifly-project-workflow/1", "")
}

func TestProjectOffloadComposedLaunch(t *testing.T) {
	t.Parallel()
	for _, marker := range []string{"prifly-project-workflow/2", "prifly-project-workflow/3"} {
		t.Run(marker, func(t *testing.T) {
			t.Parallel()
			checkProjectOffloadLaunch(t, marker, "")
		})
	}
}

func TestProjectOffloadUnifiedLaunch(t *testing.T) {
	t.Parallel()
	checkProjectOffloadLaunch(t, "prifly-project-workflow/3", "authoring: prifly-extension/5\n")
}

func checkProjectOffloadLaunch(t *testing.T, marker, header string) {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	root, authority := singleLaunchFixture(t)
	folder := ".prifly/workflows/single/"
	path := filepath.Join(root, folder+"workflow.yaml")
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	workflow := strings.Replace(string(source), "core:policy/local@3.0.0", "core:policy/local@4.0.0", 1)
	workflow = strings.Replace(workflow, "prifly-project-workflow/1", marker, 1)
	workflow = strings.Replace(workflow, "    assisted_adapter:", "    process: core:adapter/local-process@2.0.0\n    assisted_adapter:", 1)
	writeFixtureFile(t, root, folder+"workflow.yaml", workflow+`execution_bindings:
  steps:
    example:step/work:
      executable: python
      args: [-B, pilot.py]
      files: {pilot.py: project/pilot.py}
      timeout_ms: 10000
      grace_ms: 200
      max_output_bytes: 8192
`)
	writeFixtureFile(t, root, folder+"steps/work.yaml", `authoring: prifly-step/1
id: example:step/work
version: 1.0.0
kind: worker
executor: {adapter_ref: "{{process}}", operation: process}
effects: {class: external_write, retry_class: reconcile_required}
external_write: {system: colab, operations: [session.allocate, session.stop], target: cpu-test}
result_schema_ref: "{{step_result_schema}}"
`)
	writeFixtureFile(t, root, folder+"extend.yaml", header+"resources: {heavy: {stages: [work], offload_stages: [work]}}\n")
	writeFixtureFile(t, root, folder+"project/pilot.py", `import json, os, sys
envelope = json.load(sys.stdin)
assert os.environ["PRIFLY_TEST_SITE"] == "local"
with os.fdopen(3, "w") as output:
    json.dump({
        "schema_version": "1", "verdict": "pass", "summary": "pilot stub",
        "run_id": envelope["run_id"], "step_instance_id": envelope["step_instance_id"],
        "attempt_id": envelope["attempt_id"], "envelope_digest": os.environ["PRIFLY_ENVELOPE_DIGEST"],
        "outputs": {}, "evidence_refs": [], "effect_receipt_refs": [],
    }, output)
    output.write("\n")
`)
	if code, _, stderr := runCLI(t, "project", "local", "set", "--repository", root, "--allow-executable", "python="+python); code != 0 {
		t.Fatalf("machine executable: %d %s", code, stderr)
	}
	gitFixture(t, root, "add", folder)
	gitFixture(t, root, "commit", "-qm", "test offload pilot")
	args := []string{"--repository", root, "--launch", "single", "--host", "codex-cli", "--input", "task=" + filepath.Join(root, "task.json"), "--allow-execution"}
	code, _, stderr := runCLI(t, append([]string{"--project", authority, "project", "questionnaire", "--prepare"}, args...)...)
	if code != 0 || !strings.Contains(stderr, "test offload enabled in the workflow for work") {
		t.Fatalf("opt-in missing from launch review: %d %s", code, stderr)
	}
	start := func(want string) {
		t.Helper()
		code, out, stderr := runCLI(t, append([]string{"--project", authority, "project", "start"}, args...)...)
		if code != 0 {
			t.Fatalf("launch failed: %d %s", code, stderr)
		}
		if marker != "prifly-project-workflow/1" {
			if err := prifly.ValidatePublicSchema("ProjectStartV12", []byte(out)); err != nil {
				t.Fatalf("offloaded composition receipt: %v", err)
			}
		}
		var start projectStartResult
		if err := json.Unmarshal([]byte(out), &start); err != nil {
			t.Fatal(err)
		}
		code, out, stderr = runCLI(t, "--project", authority, "run", "status", start.RunID, "--json")
		if code != 0 {
			t.Fatalf("status failed: %d %s", code, stderr)
		}
		var view prifly.RunView
		if err := json.Unmarshal([]byte(out), &view); err != nil {
			t.Fatal(err)
		}
		if view.SchemaVersion != prifly.CoreTestOffloadReadVersion || view.Run.Status != "completed" || len(view.Run.Attempts) != 1 {
			t.Fatalf("launch did not complete the opt-in stage: %+v", view.Run.TestOffload)
		}
		for _, attempt := range view.Run.Attempts {
			if attempt.TestPlacement == nil || attempt.TestPlacement.Site != want {
				t.Fatalf("run did not record requested placement: %+v", attempt.TestPlacement)
			}
		}
	}
	start("local")
	control := t.TempDir()
	cli := filepath.Join(control, "fake-provider")
	if err := os.WriteFile(cli, []byte(`#!/bin/sh
echo "$1" >> "$0.calls"
printf '%s\n' '{"version":"1","profile":"cpu","authorized":true,"availability":"ready","balance_milliunits":1000,"rate_milliunits_per_hour":80,"no_paid_overage":true}'
`), 0700); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(control, "profile.json")
	data, err := json.Marshal(map[string]any{
		"min_available_memory_mib": int64(1 << 50),
		"providers": []any{map[string]any{"name": "mock", "profile": "cpu", "cli": cli, "version": "1", "auth_ref": "pilot",
			"timeout_seconds": 120, "budget_milliunits": 40}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(profile, data, 0600); err != nil {
		t.Fatal(err)
	}
	localPath := filepath.Join(root, ".prifly", "local.yaml")
	local, err := os.ReadFile(localPath)
	if err != nil {
		t.Fatal(err)
	}
	writeFixtureFile(t, root, ".prifly/local.yaml", string(local)+"test_offload_profile: "+profile+"\n")
	code, _, stderr = runCLI(t, append([]string{"--project", authority, "project", "start"}, args...)...)
	if code == 0 || !strings.Contains(stderr, "snapshot_required") {
		t.Fatalf("cloud launch without snapshot: %d %s", code, stderr)
	}
	if _, err := os.Stat(cli + ".calls"); !os.IsNotExist(err) {
		t.Fatal("contacted a provider without an approved snapshot")
	}
	checkManagedOffload(t, root, authority, args, control, start, marker == "prifly-project-workflow/1")
}

func checkManagedOffload(t *testing.T, root, authority string, args []string, control string, start func(string), checkRecovery bool) {
	t.Helper()
	const folder = ".prifly/workflows/single/"
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	// Exercise the shipped worker and the real result pipe. The provider
	// declines after a positive probe, then accepts the next drive.
	const files = "prifly_colab_worker.py: project/prifly_colab_worker.py, prifly_colab_remote.py: project/prifly_colab_remote.py, prifly_colab_snapshot.py: project/prifly_colab_snapshot.py"
	workflow := read(filepath.Join(root, folder+"workflow.yaml"))
	workflow = strings.Replace(workflow, "pilot.py: project/pilot.py", files, 1)
	workflow = strings.Replace(workflow, "-B, pilot.py", "-B, prifly_colab_worker.py", 1)
	writeFixtureFile(t, root, folder+"workflow.yaml", workflow)
	for _, name := range []string{"prifly_colab_worker.py", "prifly_colab_remote.py", "prifly_colab_snapshot.py"} {
		writeFixtureFile(t, root, folder+"project/"+name, read(filepath.Join("..", "..", "scripts", name)))
	}
	step := read(filepath.Join(root, folder+"steps/work.yaml"))
	writeFixtureFile(t, root, folder+"steps/work.yaml", step+"outputs: {report: {format: blob, media_types: [application/json], required_for: [pass, needs_revision]}}\n")
	gitFixture(t, root, "add", folder)
	gitFixture(t, root, "commit", "-qm", "managed test offload")
	local := read(filepath.Join(root, ".prifly/local.yaml"))
	writeFixtureFile(t, root, ".prifly/local.yaml", local+"environment: {PILOT_SOURCE_SNAPSHOT: "+control+"}\n")
	provider := filepath.Join(control, "fake-provider")
	profilePath := filepath.Join(control, "profile.json")
	var profile map[string]any
	if err := json.Unmarshal([]byte(read(profilePath)), &profile); err != nil {
		t.Fatal(err)
	}
	pin := map[string]string{"revision": strings.Repeat("a", 40), "sha256": strings.Repeat("b", 64), "suite": "go-smoke"}
	profile["snapshot"] = pin
	for file, value := range map[string]any{"profile.json": profile, "source.json": pin} {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		writeFixtureFile(t, control, file, string(data))
	}
	if err := os.WriteFile(provider, []byte(`#!/usr/bin/env python3
import json, sys, hashlib
from pathlib import Path
if sys.argv[1] == "probe":
    print('{"version":"1","profile":"cpu","authorized":true,"availability":"ready","balance_milliunits":1000,"rate_milliunits_per_hour":80,"no_paid_overage":true}')
else:
    if sys.argv[1] == "recover":
        raise SystemExit(1)
    assert sys.argv[1] == "execute"
    args = dict(zip(sys.argv[2::2], sys.argv[3::2]))
    root = Path(args["--snapshot"])
    pin = json.loads((root / "source.json").read_text())
    job = [args["--run-id"], args["--activation-id"], pin["suite"], pin["revision"], pin["sha256"]]
    (root / "run").write_text(job[0])
    result = "passed" if (root / "available").exists() else "provider_declined"
    digest = hashlib.sha256(json.dumps(job, separators=(",",":")).encode()).hexdigest()
    record = {"job": digest, "outcome": result, "phase": "stopped", "reservation": 0}
    if result == "passed":
        record["report"] = {"job": digest, "snapshot": pin, "outcome": "tests", "exit_code": 0,
                            "test_uid": 1000, "test_gid": 1000, "temporary_directory_mode": "0750",
                            "setup_seconds": 1, "test_seconds": 0.01, "cpu_count": 2, "stderr": "",
                            "stdout": "--- PASS: TestConciseWorkflowYAMLCompilesToTheSameRevision (0.01s)"}
    if (root / "uncertain").exists():
        record.update(attempt=args["--attempt-id"], endpoint="fake-session", snapshot=pin, outcome="tests_failed")
        record["report"].update(exit_code=1, stdout="FAIL")
        (root / "recovered.json").write_text(json.dumps(record))
        raise SystemExit(1)
    print(json.dumps(record))
`), 0700); err != nil {
		t.Fatal(err)
	}
	writeFixtureFile(t, control, "available", "yes")
	start("cloud")
	if !checkRecovery {
		return
	}
	if err := os.Remove(filepath.Join(control, "available")); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := runCLI(t, append([]string{"--project", authority, "project", "start"}, args...)...)
	if code == 0 || !strings.Contains(stderr, "test_execution_unavailable") {
		t.Fatalf("expected provider wait: %d %s", code, stderr)
	}
	runID := read(filepath.Join(control, "run"))
	readRun := func() prifly.Run {
		t.Helper()
		raw := queueCLICommand(t, "--project", authority, "run", "status", runID, "--json")
		var view prifly.RunView
		if err := json.Unmarshal([]byte(raw), &view); err != nil {
			t.Fatal(err)
		}
		return view.Run
	}
	waiting := readRun()
	if waiting.Status != "ready" || len(waiting.Active) != 0 || len(waiting.Attempts) != 1 || len(waiting.Diagnostics) == 0 {
		t.Fatalf("decline did not leave a single settled attempt: %s %v", waiting.Status, waiting.Diagnostics)
	}
	var activation string
	for _, a := range waiting.Attempts {
		activation = a.ActivationID
	}
	// The load clears after the refusal. A damaged local archive must leave
	// this same activation retryable without an external-write obligation.
	profile["min_available_memory_mib"] = 0
	writeFixtureFile(t, control, "profile.json", string(mustOffloadJSON(t, profile)))
	writeFixtureFile(t, control, "source.tar", "damaged")
	code, _, stderr = runCLI(t, "--project", authority, "run", "drive", runID)
	rejected := readRun()
	if code == 0 || !strings.Contains(stderr, "test_execution_unavailable") || rejected.Status != "ready" ||
		len(rejected.Active) != 0 || rejected.HasUnresolvedEffects || len(rejected.Attempts) != 2 {
		t.Fatalf("failed local verification held the slot: %d %s %s", code, stderr, rejected.Status)
	}
	rejectedLocally := false
	for _, a := range rejected.Attempts {
		if a.TestPlacement.Site == "local" {
			rejectedLocally = a.Accepted != nil && a.Accepted.Summary == "input_rejected"
		}
	}
	if !rejectedLocally {
		t.Fatal("local archive rejection missing")
	}
	profile["min_available_memory_mib"] = int64(1 << 50)
	writeFixtureFile(t, control, "profile.json", string(mustOffloadJSON(t, profile)))
	writeFixtureFile(t, control, "available", "yes")
	queueCLICommand(t, "--project", authority, "run", "drive", runID)
	done := readRun()
	if done.Status != "completed" || len(done.Attempts) != 3 {
		t.Fatalf("drive after repair: %s %v", done.Status, done.Diagnostics)
	}
	for _, a := range done.Attempts {
		if a.ActivationID != activation || a.TestPlacement.Snapshot == nil || a.TestPlacement.Snapshot.Suite != "go-smoke" {
			t.Fatalf("activation or snapshot changed: %+v", a.TestPlacement)
		}
	}
	// A failed stop and readback must keep the obligation. After manual
	// reconciliation the owner can preserve the report without re-execution.
	writeFixtureFile(t, control, "uncertain", "yes")
	runCLI(t, append([]string{"--project", authority, "project", "start"}, args...)...)
	runID = read(filepath.Join(control, "run"))
	held := readRun()
	if held.Status != "uncertain" || len(held.Active) != 1 {
		t.Fatalf("expected one uncertain attempt, got %s %v", held.Status, held.Active)
	}
	attemptID := held.Active[0]
	resolve := []string{"--project", authority, "run", "resolve", runID, "--attempt", attemptID, "--outcome", "applied", "--reason", "stop confirmed by recovery", "--test-report"}
	recovered := filepath.Join(control, "recovered.json")
	data := read(recovered)
	claimedPass := strings.NewReplacer("tests_failed", "passed", "\"exit_code\": 1", "\"exit_code\": 0").Replace(data)
	if !strings.Contains(claimedPass, "\"exit_code\": 0") {
		t.Fatal("invalid success fixture")
	}
	focusedPass := strings.Replace(claimedPass, "FAIL", "--- PASS: TestConciseWorkflowYAMLCompilesToTheSameRevision (0.01s)", 1)
	for _, wrong := range []string{
		claimedPass,
		strings.Replace(data, `"phase": "stopped"`, `"phase": "stopping", "phase": "stopped"`, 1),
		strings.Replace(data, `"exit_code": 1`, `"exit_code": 0, "exit_code": 1`, 1),
		strings.Replace(focusedPass, `"stderr": ""`, `"stderr": "go: go.mod requires go >= 1.27.5 (running go 1.27.4; GOTOOLCHAIN=local)"`, 1),
		strings.Replace(focusedPass, `"stderr": ""`, `"stderr": "go: inconsistent vendoring in /tmp/src:"`, 1),
		strings.Replace(focusedPass, `"stderr": ""`, `"stderr": "go: inconsistent vendoring", "ſtderr": ""`, 1),
		strings.Replace(focusedPass, `"stderr": ""`, `"stderr": "verifying example.org/pkg@v1.0.0: checksum mismatch"`, 1),
		strings.Replace(focusedPass, `"stderr": ""`, `"stderr": "verifying module: SECURITY ERROR"`, 1),
		strings.Replace(focusedPass, `"stderr": ""`, `"stderr": "", "truncated_streams": ["stdout"]`, 1),
		strings.Replace(focusedPass, `"stderr": ""`, `"stderr": "`+strings.Repeat("x", 196609)+`"`, 1),
		strings.Replace(claimedPass, "FAIL", "--- PASS: TestOther (0.01s)", 1),
		strings.Replace(claimedPass, "FAIL", "--- PASS: TestConciseWorkflowYAMLCompilesToTheSameRevision (0.01s)\\npanic: timeout", 1),
		strings.Replace(data, attemptID, "attempt:other", 1),
		strings.Replace(data, "stopped", "stopping", 1),
		strings.Replace(data, "tests_failed", "passed", 1),
		strings.Replace(data, pin["sha256"], strings.Repeat("c", 64), 1),
	} {
		if wrong == data || wrong == focusedPass {
			t.Fatal("invalid recovery fixture")
		}
		writeFixtureFile(t, control, "wrong.json", wrong)
		if code, _, _ := runCLI(t, append(resolve, filepath.Join(control, "wrong.json"))...); code == 0 || readRun().Status != "uncertain" {
			t.Fatal("invalid evidence released the obligation")
		}
	}
	queueCLICommand(t, append(resolve, recovered)...)
	resolved := readRun()
	a := resolved.Attempts[attemptID]
	if resolved.Status != "failed" || resolved.HasUnresolvedEffects || a.Accepted != nil || a.RecoveredTestReport == nil || len(resolved.Attempts) != 1 {
		t.Fatalf("resolution lost evidence or invented a verdict: %+v", a)
	}
	if err := prifly.ValidatePublicSchema("CoreRunStateV47", mustOffloadJSON(t, resolved)); err != nil {
		t.Fatal(err)
	}
	writeFixtureFile(t, control, "ref.json", string(mustOffloadJSON(t, a.RecoveredTestReport)))
	exported := filepath.Join(control, "exported.json")
	queueCLICommand(t, "--project", authority, "artifact", "export", "--ref", filepath.Join(control, "ref.json"), "--output", exported)
	if read(exported) != data {
		t.Fatal("the recovered report lost the original test output or exit code")
	}

	// Exercise Core independently of the shipped worker. A different program
	// can emit a schema-valid refusal with a contradictory, sealed report.
	writeFixtureFile(t, root, folder+"project/prifly_colab_worker.py", `import hashlib, json, os, sys
from pathlib import Path
from prifly_colab_snapshot import identity
envelope = json.load(sys.stdin)
run = envelope["run_id"]
root = Path(os.environ["PILOT_SOURCE_SNAPSHOT"])
(root / "run").write_text(run)
job = identity(run, envelope["stage_activation_id"], json.loads(os.environ["PRIFLY_TEST_SNAPSHOT"]))
slot = json.loads(Path(os.environ["PRIFLY_CONTEXT_FILE"]).read_text())["outputs"]["report"]
report = {"job": job, "site": "cloud", "provider": "mock", "phase": "stopped",
          "outcome": "provider_declined", "reservation": 99, "exec_exit_code": 0, "stop_requested": True}
if (root / "duplicate").exists():
    del report["exec_exit_code"], report["stop_requested"]
    data = json.dumps(report)[:-1] + ', "reservation": 0}'
else:
    data = json.dumps(report)
data = data.encode()
Path(slot["path"]).write_bytes(data)
with os.fdopen(3, "w") as result:
    json.dump({"run_id": run, "attempt_id": envelope["attempt_id"], "step_instance_id": envelope["step_instance_id"],
               "schema_version": "1", "envelope_digest": os.environ["PRIFLY_ENVELOPE_DIGEST"],
               "verdict": "needs_revision", "summary": "provider declined allocation", "evidence_refs": [], "effect_receipt_refs": [],
               "outputs": {"report": {"artifact_id": slot["artifact_id"], "revision": slot["revision"],
                                      "digest": "sha256:" + hashlib.sha256(data).hexdigest()}}}, result)
    result.write("\n")
`)
	gitFixture(t, root, "add", folder)
	gitFixture(t, root, "commit", "-qm", "test independent executor")
	for _, duplicate := range []bool{false, true} {
		if duplicate {
			writeFixtureFile(t, control, "duplicate", "yes")
		}
		previous := runID
		runCLI(t, append([]string{"--project", authority, "project", "start"}, args...)...)
		runID = read(filepath.Join(control, "run"))
		held = readRun()
		if previous == runID || held.Status != "uncertain" || len(held.Active) != 1 || !held.HasUnresolvedEffects ||
			held.Attempts[held.Active[0]].Accepted != nil {
			t.Fatalf("contradictory refusal released the obligation: %s %v", held.Status, held.Active)
		}
		if code, _, stderr := runCLI(t, "--project", authority, "run", "drive", runID); code == 0 || !strings.Contains(stderr, "recovery_required") || len(readRun().Attempts) != 1 {
			t.Fatalf("drive did not preserve the uncertain attempt: %d %s", code, stderr)
		}
	}
}

func mustOffloadJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestOffloadAuthoringKeepsTheExistingExtensionSchema(t *testing.T) {
	t.Parallel()
	const declaration = `"resources":{"heavy":{"stages":["work"],"offload_stages":["work"]}}`
	if err := validateAuthoringForTest(t, "extension", []byte("{"+declaration+"}")); err == nil {
		t.Fatal("the historical editor schema accepted the opt-in")
	}
	const unified = `{"authoring":"prifly-extension/5",` + declaration + "}"
	if err := validateAuthoringForTest(t, "extension-v5", []byte(unified)); err == nil {
		t.Fatal("the historical /5 schema accepted the opt-in")
	}
	for _, document := range []string{"{" + declaration + "}", unified} {
		if err := validateAuthoringForTest(t, "extension-test-offload-v1", []byte(document)); err != nil {
			t.Fatal(err)
		}
	}
	if err := validateAuthoringForTest(t, "extension-test-offload-v1", []byte(strings.Replace("{"+declaration+"}", "heavy", "other", 1))); err == nil {
		t.Fatal("the pilot opted in a resource other than heavy")
	}
}

func TestProjectOffloadUnifiedRejectsInvalidResources(t *testing.T) {
	t.Parallel()
	const invalidShape = "project_extension_point_invalid"
	for _, tc := range []struct{ name, resources, code string }{
		{"wrong resource", `{"other":{"stages":["work"],"offload_stages":["work"]}}`, invalidShape},
		{"empty", `{"heavy":{"stages":["work"],"offload_stages":[]}}`, invalidShape},
		{"duplicate", `{"heavy":{"stages":["work"],"offload_stages":["work","work"]}}`, invalidShape},
		{"unknown field", `{"heavy":{"stages":["work"],"offload_stages":["work"],"unexpected":true}}`, invalidShape},
		{"not held", `{"heavy":{"stages":["work"],"offload_stages":["other"]}}`, "project_composition_invalid_layer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var doc map[string]any
			if err := json.Unmarshal([]byte(`{"authoring":"prifly-extension/5","resources":`+tc.resources+`}`), &doc); err != nil {
				t.Fatal(err)
			}
			reader := projectCompositionReader{unified: true}
			_, err := reader.optionsDocument(&projectCompositionNode{}, doc, "extend.yaml", 0)
			if code := compositionFaultCode(err); code != tc.code {
				t.Fatalf("got %q (%v), want %q", code, err, tc.code)
			}
		})
	}
}
