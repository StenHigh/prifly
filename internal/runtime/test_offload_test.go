package runtime

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stenhigh/prifly/internal/flow"
)

func offloadCLI(t *testing.T, behavior string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "provider")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+behavior+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func offloadProvider(t *testing.T, name, response string) testProvider {
	t.Helper()
	cli := offloadCLI(t, "test \"$*\" = 'probe --profile cpu --auth-ref pilot' || exit 9\nprintf '%s\\n' '"+response+"'")
	return testProvider{Name: name, Profile: "cpu", AuthRef: "pilot", CLI: cli, Version: "v1", Timeout: 360, Budget: 25}
}

const readyOffloadProbe = `{"version":"v1","profile":"cpu","authorized":true,"availability":"ready","balance_milliunits":50,"rate_milliunits_per_hour":100,"no_paid_overage":true}`

func TestOffloadProbeRejectsUnavailableAndUnfundedProviders(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, find, replace, code string
	}{
		{"available", "", "", ""},
		{"version", `"v1"`, `"v2"`, "unsupported_profile"},
		{"profile", `"cpu"`, `"gpu"`, "unsupported_profile"},
		{"unauthorized", `"authorized":true`, `"authorized":false`, "authorization_unavailable"},
		{"busy", `"ready"`, `"busy"`, "profile_unavailable"},
		{"unknown-balance", `"balance_milliunits":50`, `"balance_milliunits":null`, "quota_unknown"},
		{"zero-balance", `"balance_milliunits":50`, `"balance_milliunits":0`, "budget_unavailable"},
		{"low-balance", `"balance_milliunits":50`, `"balance_milliunits":9`, "budget_unavailable"},
		{"duplicate-overage", `"no_paid_overage":true`, `"no_paid_overage":false,"no_paid_overage":true`, "unsupported_profile"},
		{"case-alias-overage", `"no_paid_overage":true`, `"no_paid_overage":false,"NO_PAID_OVERAGE":true`, "unsupported_profile"},
		{"overage", `"no_paid_overage":true`, `"no_paid_overage":false`, "budget_unavailable"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			report := strings.Replace(readyOffloadProbe, test.find, test.replace, 1)
			provider := offloadProvider(t, "colab", report)
			if got := provider.probe(context.Background()); got != test.code {
				t.Fatalf("probe returned %q, want %q", got, test.code)
			}
		})
	}
	t.Run("disabled-budget-never-runs-cli", func(t *testing.T) {
		t.Parallel()
		provider := testProvider{CLI: "/missing", Budget: 0}
		if got := provider.probe(context.Background()); got != "budget_disabled" {
			t.Fatalf("returned %q", got)
		}
		provider.Budget = 1
		if got := provider.probe(context.Background()); got != "cli_unavailable" {
			t.Fatalf("returned %q", got)
		}
	})
}

func startOffloadFixture(t *testing.T, e *Engine, profile string, optIn bool, resources ...string) string {
	t.Helper()
	options := StartOptions{
		CommandID: newID("command"), WorkflowFile: "workflows/driver.json", BriefFile: "brief.json",
		Inputs: map[string]string{"source": "source.txt"}, ResourceLimits: map[string]int64{},
		StageResources: map[string][]string{"work": resources},
	}
	for _, resource := range resources {
		options.ResourceLimits[resource] = 1
	}
	if optIn {
		options.TestOffload = &TestOffload{Stages: []string{"work"}, MachineProfile: profile}
	}
	started, err := e.Start(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	return started.Receipt.RunID
}

func offloadSnapshot() *TestSourceSnapshot {
	return &TestSourceSnapshot{Revision: strings.Repeat("a", 40), SHA256: strings.Repeat("b", 64), Suite: "go-test"}
}

func TestOffloadCloudRequiresSnapshotAndReport(t *testing.T) {
	t.Parallel()
	for _, pin := range []*TestSourceSnapshot{nil, offloadSnapshot()} {
		a := &Attempt{TestPlacement: &TestPlacement{Site: "cloud", Snapshot: pin}}
		for _, verdict := range []string{"pass", "fail"} {
			if _, err := validateTestSettlement(nil, a, &Result{Verdict: verdict}); err == nil {
				t.Errorf("cloud %s without report accepted with snapshot %v", verdict, pin)
			}
		}
	}
	e, _ := driverProject(t, "pass", 10000, programExternalWrite("reconcile_required"))
	path := filepath.Join(t.TempDir(), "offload.json")
	profile := testMachineProfile{MinAvailableMemory: 1 << 50, Providers: []testProvider{offloadProvider(t, "colab", readyOffloadProbe)}}
	writeRuntimeJSON(t, path, profile)
	id := startOffloadFixture(t, e, path, true, "heavy")
	ctx := context.Background()
	if err := e.Drive(ctx, id); refusalCode(err) != "test_execution_unavailable" || !strings.Contains(err.Error(), "snapshot_required") {
		t.Fatalf("missing snapshot did not block cloud admission: %v", err)
	}
	r := driverRun(t, e, id)
	if len(r.Attempts) != 0 || activationFor(&r, "work").Status != "ready" {
		t.Fatal("admission without a snapshot consumed the activation")
	}
	profile.Snapshot = offloadSnapshot()
	writeRuntimeJSON(t, path, profile)
	// The stub returns pass with no report. The external effect stays unresolved.
	held := driveUntilSettled(t, e, id)
	if held.Status != "uncertain" || !held.HasUnresolvedEffects || len(held.Active) != 1 || held.Attempts[held.Active[0]].Accepted != nil {
		t.Fatalf("missing report released the attempt: %s %v", held.Status, held.Diagnostics)
	}
}

func TestOffloadAdmissionUsesHeavyTransactionAndOrderedCLI(t *testing.T) {
	t.Parallel()
	e, _ := driverProject(t, "pass", 10000, programExternalWrite("reconcile_required"))
	ctx := context.Background()
	if _, err := e.SetAdmissionCapacity(ctx, CapacityRequest{CommandID: newID("command"), Capacity: 4, Reason: "test the heavy claim"}); err != nil {
		t.Fatal(err)
	}
	profilePath := filepath.Join(t.TempDir(), "offload.json")
	unknownBalance := strings.Replace(readyOffloadProbe, `"balance_milliunits":50`, `"balance_milliunits":null`, 1)
	missing := offloadProvider(t, "missing", readyOffloadProbe)
	missing.CLI += ".absent"
	changed := offloadProvider(t, "changed", readyOffloadProbe)
	writeRuntimeJSON(t, profilePath, testMachineProfile{Snapshot: offloadSnapshot(), Providers: []testProvider{
		offloadProvider(t, "first", unknownBalance),
		offloadProvider(t, "colab", readyOffloadProbe),
		missing, changed,
		offloadProvider(t, "last", readyOffloadProbe),
	}})
	a := startOffloadFixture(t, e, profilePath, true, "heavy")
	b := startOffloadFixture(t, e, profilePath, true, "heavy")
	legacy := startOffloadFixture(t, e, "", false, "heavy")
	type outcome struct {
		id  string
		err error
	}
	results := make(chan outcome, 2)
	ready := make(chan struct{}, 2)
	drive := make(chan struct{})
	for _, id := range []string{a, b} {
		r, v, err := e.load(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := r.plan()
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			ready <- struct{}{}
			<-drive
			err := e.admitStage(ctx, r, v, plan, activationFor(&r, "work"))
			results <- outcome{id, err}
		}()
	}
	<-ready
	<-ready
	close(drive)
	got := map[string]int{}
	for range 2 {
		result := <-results
		if result.err != nil {
			t.Fatal(result.err)
		}
		r := driverRun(t, e, result.id)
		if len(r.Attempts) != 1 || len(r.Active) != 1 {
			t.Fatalf("activated an unexpected number of attempts: %+v", r.Active)
		}
		attempt := r.Attempts[r.Active[0]]
		got[attempt.TestPlacement.Site]++
		if attempt.TestPlacement.Site == "cloud" && (attempt.TestPlacement.Provider != "colab" || attempt.TestPlacement.Reason != "heavy_busy") {
			t.Fatalf("the first available provider did not get the cloud placement: %+v", attempt.TestPlacement)
		}
		if p := attempt.TestPlacement; p.Site == "cloud" {
			if len(p.Refusals) != 2 || p.Refusals[1] != (TestProviderRefusal{Provider: "missing", Reason: "cli_unavailable"}) {
				t.Fatalf("missing provider disappeared at admission: %+v", p)
			}
			if err := os.WriteFile(changed.CLI, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(missing.CLI, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
				t.Fatal(err)
			}
			env, err := testProviderEnvironment(r, attempt)
			var routes []map[string]any
			if err != nil || json.Unmarshal([]byte(env["PRIFLY_TEST_ALTERNATES"]), &routes) != nil || len(routes) != 3 ||
				routes[0]["skip_reason"] != "cli_unavailable" || routes[1]["skip_reason"] != "profile_changed" ||
				len(routes[0]) != 2 || len(routes[1]) != 2 || routes[2]["name"] != "last" || routes[2]["cli"] == nil {
				t.Fatalf("lost or re-enabled a skipped provider: %v %v", routes, err)
			}
		}
		if err := validateInBundle(t, testOffloadContracts, "CoreRunStateV47", r); err != nil {
			t.Fatal(err)
		}
	}
	holds, err := e.HeldResources(ctx)
	if err != nil || got["local"] != 1 || got["cloud"] != 1 || len(holds["heavy"]) != 1 {
		t.Fatalf("placements %v and resources %v: %v", got, holds, err)
	}
	if err := e.Drive(ctx, legacy); refusalCode(err) != "resource_busy" || len(driverRun(t, e, legacy).Attempts) != 0 {
		t.Fatalf("legacy run changed how it waits for the resource: %v", err)
	}
}

func TestOffloadAdmissionPreservesCapacityAndStops(t *testing.T) {
	t.Parallel()
	e, _ := driverProject(t, "pass", 10000, programExternalWrite("reconcile_required"))
	ctx := context.Background()
	profilePath := filepath.Join(t.TempDir(), "offload.json")
	writeRuntimeJSON(t, profilePath, testMachineProfile{Snapshot: offloadSnapshot(), Providers: []testProvider{offloadProvider(t, "colab", readyOffloadProbe)}})
	holder := startOffloadFixture(t, e, "", false, "heavy")
	driverAdmit(t, e, holder)
	waiting := startOffloadFixture(t, e, profilePath, true, "heavy")
	if err := e.Drive(ctx, waiting); refusalCode(err) != "capacity_conflict" {
		t.Fatalf("cloud placement escaped the ordinary capacity gate: %v", err)
	}
	if _, err := e.Restrict(ctx, RestrictCommand{SchemaVersion: "1", CommandID: newID("command"), Scope: "run", ScopeID: waiting, Kind: "cancel", Reason: "cancel before admission"}); err != nil {
		t.Fatal(err)
	}
	if err := e.Drive(ctx, waiting); err != nil {
		t.Fatal(err)
	}
	r := driverRun(t, e, waiting)
	if r.Status != "cancelled" || len(r.Attempts) != 0 {
		t.Fatalf("cancelled Run admitted an attempt: %s %+v", r.Status, r.Attempts)
	}
}

func TestOffloadRefusesUnapprovedStages(t *testing.T) {
	t.Parallel()
	offload := TestOffload{Stages: []string{"tests"}}
	plan := &flow.Plan{}
	plan.Workflow.Definition.Stages = map[string]flow.Stage{"tests": {Kind: "call"}}
	err := offload.Validate(plan, map[string][]string{"tests": {"heavy"}})
	if err == nil || !strings.Contains(err.Error(), "test_offload_invalid") {
		t.Fatalf("unapproved test stage returned %v", err)
	}
}

func TestOffloadLoadUsesConfiguredThresholds(t *testing.T) {
	t.Parallel()
	proc := t.TempDir()
	for file, data := range map[string]string{
		"loadavg": "3.00 1.00 1.00 1/25 42\n",
		"meminfo": "MemTotal: 8192000 kB\nMemAvailable: 1024000 kB\n",
	} {
		if err := os.WriteFile(filepath.Join(proc, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		profile testMachineProfile
		reason  string
	}{
		{testMachineProfile{MaxLoadPercent: 70}, "cpu_busy"},
		{testMachineProfile{MaxLoadPercent: 80, MinAvailableMemory: 1024}, "memory_low"},
		{testMachineProfile{MaxLoadPercent: 80, MinAvailableMemory: 512}, ""},
	} {
		if got := test.profile.localUnavailable(proc, 4); got != test.reason {
			t.Fatalf("load reason %q, want %q", got, test.reason)
		}
	}
}

func offloadPassReport(t *testing.T, runID string) []byte {
	t.Helper()
	pin := offloadSnapshot()
	a := &Attempt{ActivationID: os.Getenv("PRIFLY_TEST_ACTIVATION_ID"), TestPlacement: &TestPlacement{Snapshot: pin}}
	job := testJobID(runID, a)
	data, err := json.Marshal(map[string]any{
		"job": job, "phase": "stopped", "site": "cloud", "provider": "colab", "outcome": "passed",
		"report": map[string]any{"job": job, "snapshot": pin, "outcome": "tests", "exit_code": 0,
			"test_uid": 1000, "test_gid": 1000, "temporary_directory_mode": "0750", "cpu_count": 2,
			"setup_seconds": 1, "test_seconds": 0.1, "stdout": "ok example.org/pkg 0.1s", "stderr": ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestOffloadUnavailableProviderLeavesStageReady(t *testing.T) {
	t.Parallel()
	e, _ := driverProject(t, "offload-pass", 10000, programExternalWrite("reconcile_required"))
	ctx := context.Background()
	if _, err := e.SetAdmissionCapacity(ctx, CapacityRequest{CommandID: newID("command"), Capacity: 2, Reason: "two eligible runs"}); err != nil {
		t.Fatal(err)
	}
	profilePath := filepath.Join(t.TempDir(), "offload.json")
	provider := offloadProvider(t, "colab", strings.Replace(readyOffloadProbe, `"balance_milliunits":50`, `"balance_milliunits":0`, 1))
	writeRuntimeJSON(t, profilePath, testMachineProfile{Snapshot: offloadSnapshot(), Providers: []testProvider{provider}})
	first := startOffloadFixture(t, e, "", false, "heavy")
	driverAdmit(t, e, first)
	waiting := startOffloadFixture(t, e, profilePath, true, "heavy")
	if err := e.Drive(ctx, waiting); refusalCode(err) != "test_execution_unavailable" || !strings.Contains(err.Error(), "colab=budget_unavailable") {
		t.Fatalf("expected a named retryable wait, got %v", err)
	}
	r := driverRun(t, e, waiting)
	if len(r.Attempts) != 0 || activationFor(&r, "work").Status != "ready" {
		t.Fatalf("test stage did not wait at the same activation: %+v", r.Active)
	}
	if len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "test_execution_unavailable" {
		t.Fatalf("provider refusal was not recorded on the Run: %+v", r.Diagnostics)
	}
	query := telemetryQuery("records", "core.diagnostics")
	query.RunIDs = []string{waiting}
	query.Filters.Severity = []string{"warn"}
	warnings := telemetryReport(t, e, query)
	if len(warnings.Records) != 1 || warnings.Records[0].Dimensions["code"] != "test_execution_unavailable" {
		t.Fatalf("missing warning in telemetry: %+v", warnings.Records)
	}
	if err := e.Drive(ctx, waiting); refusalCode(err) != "test_execution_unavailable" {
		t.Fatalf("expected the same refusal on retry, got %v", err)
	}
	if len(driverRun(t, e, waiting).Diagnostics) != 1 {
		t.Fatal("an unchanged wait appended another diagnostic")
	}
	writeRuntimeJSON(t, profilePath, testMachineProfile{Snapshot: offloadSnapshot(), Providers: []testProvider{offloadProvider(t, "colab", readyOffloadProbe)}})
	if err := e.Drive(ctx, waiting); err != nil {
		t.Fatal(err)
	}
	r = driverRun(t, e, waiting)
	counts := telemetryQuery("aggregate", "core.warning_run_fraction")
	counts.RunIDs = []string{waiting}
	pop := telemetryReport(t, e, counts).Population
	if pop.Ratios["core.warning_run_fraction"].Numerator+int64(pop.WarnedIncomplete) != 1 {
		t.Fatalf("lost warning after completion: %+v", pop)
	}
	if r.Status != "completed" || len(r.Attempts) != 1 {
		t.Fatalf("expected the same run to complete after eligibility changes: %s", r.Status)
	}
	for _, attempt := range r.Attempts {
		if attempt.TestPlacement.Site != "cloud" {
			t.Fatalf("expected admitted placement to survive managed dispatch: %+v", attempt.TestPlacement)
		}
	}
}

func TestOffloadRejectsQueueBeforeStart(t *testing.T) {
	t.Parallel()
	e, _ := driverProject(t, "pass", 10000, programExternalWrite("reconcile_required"))
	_, err := e.Start(context.Background(), StartOptions{CommandID: newID("command"), QueueTask: &QueueTaskBinding{}, TestOffload: &TestOffload{Stages: []string{"work"}}})
	if refusalCode(err) != "unsupported_test_offload" {
		t.Fatalf("queue response cannot contain core-read/47: %v", err)
	}
}

func TestOffloadLocalSnapshotSurvivesProfileEdit(t *testing.T) {
	t.Parallel()
	e, _ := driverProject(t, "pass", 10000, programExternalWrite("reconcile_required"))
	path := filepath.Join(t.TempDir(), "profile.json")
	pin := TestSourceSnapshot{Revision: strings.Repeat("a", 40), SHA256: strings.Repeat("b", 64), Suite: "go-test"}
	writeRuntimeJSON(t, path, testMachineProfile{Snapshot: &pin})
	id := startOffloadFixture(t, e, path, true, "heavy")
	ctx := context.Background()
	r, v, err := e.load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := r.plan()
	if err != nil {
		t.Fatal(err)
	}
	if err := e.admitStage(ctx, r, v, plan, activationFor(&r, "work")); err != nil {
		t.Fatal(err)
	}
	r = driverRun(t, e, id)
	modified := pin
	modified.Suite = "go-smoke"
	writeRuntimeJSON(t, path, testMachineProfile{Snapshot: &modified})
	env, err := testProviderEnvironment(r, r.Attempts[r.Active[0]])
	var got TestSourceSnapshot
	if err != nil || decode([]byte(env["PRIFLY_TEST_SNAPSHOT"]), &got) != nil || got != pin {
		t.Fatalf("local snapshot was not pinned: %v %v", got, err)
	}
}

func TestOffloadWireRejectsExplicitNullAndLegacyFields(t *testing.T) {
	t.Parallel()
	for _, version := range []string{CoreOwnerStateVersion, CoreTestOffloadStateVersion} {
		for _, field := range []string{"test_offload", "test_placement", "recovered_test_report"} {
			attempt := map[string]any{"context": map[string]any{}}
			state := map[string]any{"schema_version": version, "executors": map[string]any{}, "attempts": map[string]any{"a": attempt}}
			check := func(reject bool) {
				t.Helper()
				raw, err := json.Marshal(state)
				if err != nil {
					t.Fatal(err)
				}
				if err := decodeState(raw, &Run{}); (err != nil) != reject {
					t.Fatalf("decode %s reject=%v: %v", raw, reject, err)
				}
			}
			check(false)
			target := attempt
			if field == "test_offload" {
				target = state
			}
			target[field] = nil
			check(true)
			target[field] = map[string]any{}
			check(version == CoreOwnerStateVersion)
		}
	}
}

func TestOffloadRefusalRequiresProofOfNoDispatch(t *testing.T) {
	t.Parallel()
	a := &Attempt{ActivationID: "activation:a", TestPlacement: &TestPlacement{Site: "cloud", Provider: "fake", Snapshot: &TestSourceSnapshot{Suite: "go-test"}}}
	result := &Result{RunID: "run:test", Verdict: "needs_revision", Summary: "provider_declined"}
	for _, outcome := range []string{"provider_declined", "input_rejected"} {
		result.Summary = "free text"
		for field, value := range map[string]any{
			"": nil, "reservation": 99, "exec_exit_code": 0, "stop_requested": true,
			"measured_milliunits": 0, "endpoint": "other", "report": map[string]any{},
			"samples": []map[string]int{
				{"balance": 900, "assignments": 0, "rate": 0},
				{"balance": 880, "assignments": 1, "rate": 80},
			},
		} {
			record := map[string]any{"job": testJobID(result.RunID, a), "phase": "stopped", "site": "cloud", "outcome": outcome, "provider": "fake", "reservation": 0}
			if field != "" {
				record[field] = value
			}
			raw, err := json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			refusal, err := validateTestSettlement(raw, a, result)
			if (field == "" && (err != nil || refusal != outcome)) || (field != "" && (err == nil || refusal != "")) {
				t.Fatalf("unexpected refusal classification: %s", raw)
			}
		}
	}
}

func TestOffloadRefusalBaseline(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]bool{
		"null": false, "[]": true, "[{}]": false,
		`[{"balance":900,"assignments":0,"rate":0}]`:  true,
		`[{"balance":900,"assignments":1,"rate":0}]`:  false,
		`[{"balance":900,"assignments":0,"rate":80}]`: false,
	} {
		if idleTestBaseline(json.RawMessage(raw)) != want {
			t.Errorf("wrong baseline decision for %s", raw)
		}
	}
}

func TestOffloadRecoveredPassRequiresCompleteOutput(t *testing.T) {
	t.Parallel()
	const ok = "ok  example.org/pkg  0.1s"
	if !completeTestSuccess("go-test", ok, "go: downloading example.org/module v1.0.0") {
		t.Fatal("rejected complete Go result")
	}
	for _, message := range []string{"FAIL", "panic: test timed out after 10m0s", "go: errors parsing go.mod:", "make: *** [test] Error 2", "--- FAIL: TestBroken (0.00s)"} {
		if completeTestSuccess("go-test", ok, message) || completeTestSuccess("go-test", ok+"\n"+message, "") {
			t.Errorf("accepted %q", message)
		}
	}
	for suite, names := range focusedGoTests {
		var output string
		for _, name := range names {
			if completeTestSuccess(suite, output, "") {
				t.Errorf("accepted incomplete suite %s", suite)
			}
			output = "--- PASS: " + name + " (0.1s)\n" + output
		}
		if !completeTestSuccess(suite, output, "") || completeTestSuccess(suite, output+output, "") || completeTestSuccess(suite, output, "panic: failed") {
			t.Errorf("incorrect focused result for %s", suite)
		}
	}
}

func TestOffloadSharedReports(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../test/fixtures/test-offload/reports.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures struct {
		Base  map[string]any
		Cases []struct {
			Name, Expected string
			Changes        map[string]any
			Append         *struct {
				Stream, Text string
				Count        int
			}
		}
		InvalidJSON []string `json:"invalid_json"`
	}
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	if len(fixtures.Cases) == 0 || len(fixtures.InvalidJSON) == 0 {
		t.Fatal("empty report fixtures")
	}
	for _, raw := range fixtures.InvalidJSON {
		var obj map[string]any
		if decodeTestRecord([]byte(raw), &obj) {
			t.Errorf("accepted ambiguous report: %s", raw)
		}
	}
	for _, tc := range fixtures.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			t.Parallel()
			report := maps.Clone(fixtures.Base)
			snapshot := maps.Clone(report["snapshot"].(map[string]any))
			report["snapshot"] = snapshot
			for key, value := range tc.Changes {
				if key == "suite" {
					snapshot[key] = value
				} else {
					report[key] = value
				}
			}
			// Expand large streams here to keep the shared JSON small.
			if suffix := tc.Append; suffix != nil {
				report[suffix.Stream] = report[suffix.Stream].(string) + strings.Repeat(suffix.Text, suffix.Count)
			}
			raw, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			var binding struct {
				Job      string
				Snapshot TestSourceSnapshot
			}
			if !decodeTestRecord(raw, &binding) {
				t.Fatal("invalid fixture")
			}
			for _, outcome := range []string{"passed", "tests_failed"} {
				if validTestResult(raw, binding.Job, binding.Snapshot, outcome) != (outcome == tc.Expected) {
					t.Errorf("wrong decision for %s, expected %s", outcome, tc.Expected)
				}
			}
		})
	}
}
