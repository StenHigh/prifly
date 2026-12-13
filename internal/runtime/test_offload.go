package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/local"
)

const (
	CoreTestOffloadStateVersion = "core-state/47"
	CoreTestOffloadReadVersion  = "core-read/47"
	testLocalResource           = "heavy"
	maxTestStreamBytes          = 192 * 1024
)

// TestOffload is the opt-in of a root program stage. MachineProfile is a
// machine-owned path; the settings and credentials it references stay there.
type TestOffload struct {
	Stages         []string `json:"stages"`
	MachineProfile string   `json:"machine_profile,omitempty"`
}

// TestSourceSnapshot pins the machine-approved public inputs before dispatch.
type TestSourceSnapshot struct {
	Revision string `json:"revision"`
	SHA256   string `json:"sha256"`
	Suite    string `json:"suite"`
}

var testRevision = regexp.MustCompile("^[a-f0-9]{40}$")
var testArchiveHash = regexp.MustCompile("^[a-f0-9]{64}$")

// TestPlacement is fixed when the Attempt acquires its ordinary slot.
type TestPlacement struct {
	Snapshot       *TestSourceSnapshot     `json:"snapshot,omitempty"`
	Site           string                  `json:"site"`
	Provider       string                  `json:"provider,omitempty"`
	Profile        string                  `json:"profile,omitempty"`
	Reason         string                  `json:"reason"`
	ProviderDigest string                  `json:"provider_digest,omitempty"`
	Alternates     []TestProviderCandidate `json:"alternates,omitempty"`
	Refusals       []TestProviderRefusal   `json:"provider_refusals,omitempty"`
}

type TestProviderCandidate struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
}

type TestProviderRefusal struct {
	Provider string `json:"provider"`
	Reason   string `json:"reason"`
}

// Validate binds the opt-in to the program stage and its declared resource.
func (d TestOffload) Validate(p *flow.Plan, resources map[string][]string) error {
	if len(d.Stages) == 0 || (d.MachineProfile != "" && !filepath.IsAbs(d.MachineProfile)) {
		return fault("test_offload_invalid", "test offload requires opted-in stages and an absolute machine profile path when configured")
	}
	for i, stage := range d.Stages {
		def := p.Workflow.Definition.Stages[stage]
		step := p.Steps[stage]
		if slices.Contains(d.Stages[:i], stage) || def.Kind != "step" || step.Executor.Operation != "process" ||
			!slices.Contains(resources[stage], testLocalResource) || step.Effects.Class != "external_write" ||
			step.ExternalWrite == nil || step.Effects.RetryClass != "reconcile_required" {
			return faultf("test_offload_invalid", "stage %s must be a root program step holding heavy and declaring reconciled external write", stage)
		}
	}
	return nil
}

func testOffloadInvariant(r Run) bool {
	if r.SchemaVersion == CoreTestOffloadStateVersion && r.TestOffload == nil ||
		r.TestOffload != nil && !atLeast(r.SchemaVersion, CoreTestOffloadStateVersion) {
		return false
	}
	for _, attempt := range r.Attempts {
		if attempt == nil {
			continue
		}
		activation := r.Activations[attempt.ActivationID]
		enabled := r.TestOffload != nil && activation != nil && activation.InvocationID == r.RootInvocationID &&
			slices.Contains(r.TestOffload.Stages, activation.StageID)
		placement := attempt.TestPlacement
		if attempt.RecoveredTestReport != nil && (placement == nil || placement.Site != "cloud" || attempt.Status != "failed" || attempt.Accepted != nil) {
			return false
		}
		if enabled != (placement != nil) {
			return false
		}
		if placement != nil && (attempt.Session != nil || placement.Reason == "" ||
			!(placement.Site == "local" && placement.Provider == "" && placement.Profile == "" && placement.ProviderDigest == "" ||
				placement.Site == "cloud" && resourceName.MatchString(placement.Provider) && resourceName.MatchString(placement.Profile) && strings.HasPrefix(placement.ProviderDigest, "sha256:"))) {
			return false
		}
	}
	return true
}

type testMachineProfile struct {
	Snapshot           *TestSourceSnapshot `json:"snapshot,omitempty"`
	MaxLoadPercent     int64               `json:"max_load_percent"`
	MinAvailableMemory int64               `json:"min_available_memory_mib"`
	Providers          []testProvider      `json:"providers"`
}

type testProvider struct {
	Name    string `json:"name"`
	Profile string `json:"profile"`
	CLI     string `json:"cli"`
	Version string `json:"version"`
	AuthRef string `json:"auth_ref"`
	Timeout int64  `json:"timeout_seconds"`
	Budget  int64  `json:"budget_milliunits"`
}

type testProbe struct {
	Version       string `json:"version"`
	Profile       string `json:"profile"`
	Authorization bool   `json:"authorized"`
	Availability  string `json:"availability"`
	Balance       *int64 `json:"balance_milliunits"`
	Rate          *int64 `json:"rate_milliunits_per_hour"`
	NoOverage     bool   `json:"no_paid_overage"`
}

func loadTestMachineProfile(path string) (testMachineProfile, error) {
	var profile testMachineProfile
	if path == "" {
		return profile, nil
	}
	data, err := readTestOffloadFile(path)
	if err != nil {
		return profile, err
	}
	if !decodeTestConfig(data, &profile) ||
		profile.MaxLoadPercent < 0 || profile.MaxLoadPercent > 1000 ||
		profile.MinAvailableMemory < 0 || len(profile.Providers) > 16 {
		return profile, fault("test_offload_profile_invalid", "invalid test offload limits or provider configuration")
	}
	if pin := profile.Snapshot; pin != nil && (!testRevision.MatchString(pin.Revision) ||
		!testArchiveHash.MatchString(pin.SHA256) || !resourceName.MatchString(pin.Suite)) {
		return profile, fault("test_offload_profile_invalid", "invalid approved source snapshot")
	}
	seen := map[string]bool{}
	for _, provider := range profile.Providers {
		if !resourceName.MatchString(provider.Name) || !resourceName.MatchString(provider.Profile) ||
			!filepath.IsAbs(provider.CLI) || provider.Version == "" || provider.AuthRef == "" ||
			provider.Timeout < 1 || provider.Timeout > 24*60*60 || provider.Budget < 0 ||
			provider.Budget > 1_000_000_000 || seen[provider.Name] {
			return profile, fault("test_offload_profile_invalid", "invalid or repeated test provider")
		}
		seen[provider.Name] = true
	}
	return profile, nil
}

func readTestOffloadFile(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fault("test_offload_profile_unavailable", "test offload settings could not be opened")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > flow.MaxDocumentBytes {
		return nil, fault("test_offload_profile_unavailable", "test offload settings must be a bounded regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, flow.MaxDocumentBytes+1))
	if err != nil || len(data) > flow.MaxDocumentBytes {
		return nil, fault("test_offload_profile_unavailable", "test offload settings could not be read")
	}
	return data, nil
}

func (p testMachineProfile) localUnavailable(proc string, cpus int) string {
	if p.MaxLoadPercent > 0 {
		data, err := os.ReadFile(filepath.Join(proc, "loadavg"))
		fields := strings.Fields(string(data))
		if err != nil || len(fields) == 0 {
			return "load_unknown"
		}
		load, err := strconv.ParseFloat(fields[0], 64)
		if err != nil || math.IsNaN(load) || math.IsInf(load, 0) || load < 0 {
			return "load_unknown"
		}
		if load*100 > float64(p.MaxLoadPercent)*float64(cpus) {
			return "cpu_busy"
		}
	}
	if p.MinAvailableMemory > 0 {
		data, err := os.ReadFile(filepath.Join(proc, "meminfo"))
		if err != nil {
			return "memory_unknown"
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) != 3 || fields[0] != "MemAvailable:" || fields[2] != "kB" {
				continue
			}
			availableKiB, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil || availableKiB < 0 {
				break
			}
			if availableKiB/1024 < p.MinAvailableMemory {
				return "memory_low"
			}
			return ""
		}
		return "memory_unknown"
	}
	return ""
}

func (p testProvider) probe(ctx context.Context) string {
	if p.Budget == 0 {
		return "budget_disabled"
	}
	probeContext, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeContext, p.CLI, "probe", "--profile", p.Profile, "--auth-ref", p.AuthRef)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	cmd.WaitDelay = time.Second
	var output testProbeOutput
	cmd.Stdout = &output
	if err := cmd.Run(); err != nil {
		return "cli_unavailable"
	}
	var report testProbe
	if !decodeTestConfig(output.buffer.Bytes(), &report) || report.Version != p.Version || report.Profile != p.Profile {
		return "unsupported_profile"
	}
	if !report.Authorization {
		return "authorization_unavailable"
	}
	if report.Availability != "ready" {
		return "profile_unavailable"
	}
	if report.Balance == nil || report.Rate == nil || *report.Rate <= 0 || *report.Rate > 1_000_000_000 {
		return "quota_unknown"
	}
	// Round the maximum job cost up to the next milliunit. Stop and download
	// must fit inside the configured session duration.
	cost := max(10, (*report.Rate*p.Timeout+3599)/3600)
	if *report.Balance < cost || p.Budget < cost || !report.NoOverage {
		return "budget_unavailable"
	}
	return ""
}

type testProbeOutput struct{ buffer bytes.Buffer }

func (out *testProbeOutput) Write(p []byte) (int, error) {
	if len(p) > 4096-out.buffer.Len() {
		return 0, errors.New("test provider output exceeded 4096 bytes")
	}
	return out.buffer.Write(p)
}

func (e *Engine) admitStage(ctx context.Context, r Run, view local.ReadView, plan *flow.Plan, a *Activation) error {
	if r.TestOffload == nil || a.InvocationID != r.RootInvocationID || !slices.Contains(r.TestOffload.Stages, a.StageID) {
		return e.admit(ctx, r, view, plan, a)
	}
	profile, err := loadTestMachineProfile(r.TestOffload.MachineProfile)
	if err != nil {
		return err
	}
	for _, prior := range r.Attempts {
		if prior.ActivationID == a.ID && prior.TestPlacement != nil {
			profile.Snapshot = prior.TestPlacement.Snapshot
			break
		}
	}
	reason := profile.localUnavailable("/proc", goruntime.NumCPU())
	if reason == "" {
		err = e.admitAt(ctx, r, view, plan, a, &TestPlacement{Snapshot: profile.Snapshot, Site: "local", Reason: "local_available"})
		var rejection *local.Rejection
		if !errors.As(err, &rejection) || rejection.Code != "resource_busy" || rejection.Resource != testLocalResource {
			return err
		}
		reason = "heavy_busy"
	}
	if len(profile.Providers) == 0 && err != nil {
		return err
	}
	if len(profile.Providers) == 0 {
		return e.waitForTestPlacement(ctx, r, view, a, reason)
	}
	if profile.Snapshot == nil {
		return e.waitForTestPlacement(ctx, r, view, a, "snapshot_required")
	}
	var refused []TestProviderRefusal
	for index, provider := range profile.Providers {
		digest, err := provider.digest()
		if err != nil {
			refused = append(refused, TestProviderRefusal{Provider: provider.Name, Reason: "cli_unavailable"})
			continue
		}
		if code := provider.probe(ctx); code != "" {
			if err := ctx.Err(); err != nil {
				return err
			}
			refused = append(refused, TestProviderRefusal{Provider: provider.Name, Reason: code})
			continue
		}
		var alternatives []TestProviderCandidate
		for _, alternative := range profile.Providers[index+1:] {
			// Keep the position of unavailable alternatives. An empty digest
			// can only produce a refusal, even if the CLI reappears later.
			digest, err := alternative.digest()
			if err != nil {
				refused = append(refused, TestProviderRefusal{Provider: alternative.Name, Reason: "cli_unavailable"})
				digest = ""
			}
			alternatives = append(alternatives, TestProviderCandidate{Name: alternative.Name, Digest: digest})
		}
		return e.admitAt(ctx, r, view, plan, a, &TestPlacement{Snapshot: profile.Snapshot, Site: "cloud", Provider: provider.Name, Profile: provider.Profile, ProviderDigest: digest, Alternates: alternatives, Reason: reason, Refusals: refused})
	}
	return e.waitForTestPlacement(ctx, r, view, a, reason, refused...)
}

// An unavailable placement leaves this activation ready. Repeated drives
// with the same observations do not add another copy of the diagnostic.
func (e *Engine) waitForTestPlacement(ctx context.Context, r Run, view local.ReadView, a *Activation, reason string, refused ...TestProviderRefusal) error {
	details := []string{reason}
	for _, provider := range refused {
		details = append(details, provider.Provider+"="+provider.Reason)
	}
	const code = "test_execution_unavailable"
	message := "test execution is waiting (" + strings.Join(details, ", ") + ")"
	id := derivedID("diagnostic", r.ID, a.ID, code, message)
	if !slices.ContainsFunc(r.Diagnostics, func(d Diagnostic) bool { return d.ID == id }) {
		_, err := e.apply(ctx, e.owner, newID("command"), r.ID, "diagnostic.recorded",
			map[string]any{"diagnostic_id": id}, &view.Snapshot.Version, local.CommandCAS,
			func(current *Run, _ local.Snapshot, obs Observation) (local.Change, error) {
				record := Diagnostic{ID: id, RunID: r.ID, ActivationID: a.ID, Code: code, Origin: "core",
					Severity: "warn", Category: "executor", Phase: "admission", Message: message, Observed: obs, CauseRefs: []string{}}
				return local.Change{RequireStorageBudget: true}, recordDiagnostic(current, record)
			})
		if err != nil {
			return err
		}
	}
	return fault(code, message)
}

func (p testProvider) digest() (string, error) {
	executable, err := local.ProcessExecutableDigest(p.CLI)
	if err != nil {
		return "", err
	}
	pins := map[string]any{"provider": p, "cli_digest": executable}
	if filepath.IsAbs(p.AuthRef) {
		profile, err := readTestOffloadFile(p.AuthRef)
		if err != nil {
			return "", err
		}
		pins["auth_profile_digest"] = rawDigest(profile)
	}
	data, err := canonical(pins)
	if err != nil {
		return "", err
	}
	return rawDigest(data), nil
}

// testProviderEnvironment gives a local program the machine-owned CLI
// reference granted at admission. It never resolves or copies credentials.
func testProviderEnvironment(r Run, a *Attempt) (map[string]string, error) {
	placement := a.TestPlacement
	if placement == nil {
		return nil, nil
	}
	env := map[string]string{"PRIFLY_TEST_SITE": placement.Site, "PRIFLY_TEST_ACTIVATION_ID": a.ActivationID}
	pin, err := canonical(placement.Snapshot)
	if err != nil {
		return nil, err
	}
	env["PRIFLY_TEST_SNAPSHOT"] = string(pin)
	if placement.Site == "local" {
		return env, nil
	}
	if placement.Snapshot == nil {
		return nil, fault("test_offload_profile_invalid", "cloud dispatch requires an admitted snapshot")
	}
	profile, err := loadTestMachineProfile(r.TestOffload.MachineProfile)
	if err != nil {
		return nil, err
	}
	env["PRIFLY_TEST_STATE"] = r.TestOffload.MachineProfile + ".jobs"
	for _, provider := range profile.Providers {
		if provider.Name != placement.Provider {
			continue
		}
		digest, err := provider.digest()
		if err != nil || digest != placement.ProviderDigest {
			break
		}
		env["PRIFLY_TEST_PROVIDER"], env["PRIFLY_TEST_PROFILE"] = provider.Name, provider.Profile
		env["PRIFLY_TEST_PROVIDER_CLI"], env["PRIFLY_TEST_AUTH_REF"] = provider.CLI, provider.AuthRef
		env["PRIFLY_TEST_TIMEOUT_SECONDS"] = strconv.FormatInt(provider.Timeout, 10)
		env["PRIFLY_TEST_BUDGET_MILLIUNITS"] = strconv.FormatInt(provider.Budget, 10)
		var alternatives []any
		for _, candidate := range placement.Alternates {
			// Never expose credentials or an executable for an unpinned route.
			var route any = map[string]string{"name": candidate.Name, "skip_reason": "cli_unavailable"}
			for _, alternative := range profile.Providers {
				if alternative.Name != candidate.Name || candidate.Digest == "" {
					continue
				}
				if digest, err := alternative.digest(); err == nil {
					if digest == candidate.Digest {
						route = alternative
					} else {
						route = map[string]string{"name": candidate.Name, "skip_reason": "profile_changed"}
					}
				}
				break
			}
			alternatives = append(alternatives, route)
		}
		if len(alternatives) != 0 {
			data, err := canonical(alternatives)
			if err != nil {
				return nil, err
			}
			env["PRIFLY_TEST_ALTERNATES"] = string(data)
		}
		return env, nil
	}
	return nil, fault("test_offload_profile_changed", "the approved test provider changed before dispatch")
}

// Validate the original bytes before extracting fields. Reports are blobs
// and can have provider metadata. Keep those bytes intact for export.
func validTestJSON(data []byte) bool {
	value, err := flow.Parse(data, "json")
	object, ok := value.(map[string]any)
	return err == nil && ok && testRecordKeys(object)
}

func decodeTestRecord(data []byte, dst any) bool {
	return validTestJSON(data) && json.Unmarshal(data, dst) == nil
}

// Machine profiles and probe replies are closed contracts.
func decodeTestConfig(data []byte, dst any) bool {
	if !validTestJSON(data) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst) == nil
}

// encoding/json folds even some non-ASCII letters onto ASCII struct
// fields (e.g. ſ onto s). Restrict keys before decoding into structs.
func testRecordKeys(v any) bool {
	switch v := v.(type) {
	case map[string]any:
		for key, child := range v {
			for _, c := range key {
				if c > 127 || ('A' <= c && c <= 'Z') {
					return false
				}
			}
			if !testRecordKeys(child) {
				return false
			}
		}
	case []any:
		for _, child := range v {
			if !testRecordKeys(child) {
				return false
			}
		}
	}
	return true
}

// The adapter samples the idle account once before allocation. Any later
// observation is evidence of monitoring or cleanup, regardless of rounding.
func idleTestBaseline(raw json.RawMessage) bool {
	if raw == nil {
		return true
	}
	var samples []struct{ Balance, Rate, Assignments *int64 }
	if json.Unmarshal(raw, &samples) != nil || samples == nil || len(samples) > 1 {
		return false
	}
	if len(samples) == 0 {
		return true
	}
	s := samples[0]
	return s.Balance != nil && *s.Balance > 0 && s.Rate != nil && *s.Rate == 0 &&
		s.Assignments != nil && *s.Assignments == 0
}

func testJobID(runID string, a *Attempt) string {
	pin := a.TestPlacement.Snapshot
	if pin == nil {
		return ""
	}
	key, err := canonical([]string{runID, a.ActivationID, pin.Suite, pin.Revision, pin.SHA256})
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(rawDigest(key), "sha256:")
}

type testSettlement struct {
	Site, Phase, Outcome, Provider, Job string
	Reservation                         *int64
	Report, Endpoint, Samples           json.RawMessage
	Exec                                json.RawMessage `json:"exec_exit_code"`
	Stop                                json.RawMessage `json:"stop_requested"`
	Cost                                json.RawMessage `json:"measured_milliunits"`
}

// validateTestSettlement checks the verdict against the sealed report.
// Only a verified refusal without effects returns a reason to reopen the
// activation. The free-text summary never controls settlement or retry.
func validateTestSettlement(data []byte, a *Attempt, result *Result) (string, error) {
	placement := a.TestPlacement
	if placement == nil || (placement.Site == "local" && data == nil && placement.Snapshot == nil && result.Verdict != "needs_revision") {
		return "", nil
	}
	invalid := outputProblem("invalid_output", "report", "the test report does not confirm the declared result")
	var record testSettlement
	if !decodeTestRecord(data, &record) || record.Site != placement.Site {
		return "", invalid
	}
	job := a.ID
	if placement.Site == "cloud" {
		job = testJobID(result.RunID, a)
		if job == "" || record.Job != job || record.Phase != "stopped" ||
			(record.Provider != placement.Provider && !slices.ContainsFunc(placement.Alternates, func(candidate TestProviderCandidate) bool {
				return candidate.Digest != "" && candidate.Name == record.Provider
			})) {
			return "", invalid
		}
	}
	switch record.Outcome {
	case "input_rejected", "provider_declined":
		if result.Verdict != "needs_revision" || !record.confirmedNoDispatch(job) {
			return "", invalid
		}
		return record.Outcome, nil
	case "local_failed", "cloud_failed":
		if record.Outcome != placement.Site+"_failed" || result.Verdict != "needs_revision" {
			return "", invalid
		}
	case "passed", "tests_failed":
		if placement.Snapshot == nil || (record.Outcome == "passed" && result.Verdict != "pass") ||
			(record.Outcome == "tests_failed" && result.Verdict != "fail") ||
			!validTestResult(record.Report, job, *placement.Snapshot, record.Outcome) {
			return "", invalid
		}
	default:
		return "", invalid
	}
	return "", nil
}

func (r testSettlement) confirmedNoDispatch(job string) bool {
	if r.Phase != "stopped" || r.Job == "" || r.Job != job || r.Reservation == nil || *r.Reservation != 0 ||
		r.Exec != nil || r.Stop != nil || r.Cost != nil ||
		(r.Endpoint != nil && string(r.Endpoint) != "null") || (r.Report != nil && string(r.Report) != "null") {
		return false
	}
	if r.Site == "local" {
		return r.Outcome == "input_rejected" && r.Provider == "" && r.Samples == nil
	}
	return idleTestBaseline(r.Samples)
}

// A confirmed refusal settles only this attempt. Leave the same activation
// ready, and return to the caller after committing the diagnostic.
func recordTestDecline(r *Run, a *Attempt, commandID, outcome string, obs Observation) error {
	step, stage := r.Steps[a.StepID], r.Activations[a.ActivationID]
	step.Status, step.Settled = "ready", nil
	stage.Status, stage.Settled = "ready", nil
	if err := r.advanceInvocation(stage.InvocationID, stage.StageID); err != nil {
		return err
	}
	return diagnostic(r, commandID, a.ID, "test_execution_unavailable", "settlement", testRefusalMessage(outcome), obs)
}

func testRefusalMessage(outcome string) string {
	if outcome == "input_rejected" {
		return "The test archive failed verification before dispatch. Restore the approved archive before driving again."
	}
	return "No test provider accepted the job. The same activation is ready for a later drive."
}

// A recovered success must carry the same proof as the standalone worker
// in scripts/prifly_colab_remote.py, including every selected test.
var testGoFailure = regexp.MustCompile(`^(?:FAIL(?:\s|$)|--- FAIL:|make(?:\[\d+\])?: \*\*\*|panic:|fatal error:|Traceback \(most recent call last\):)|checksum mismatch|SECURITY ERROR`)

const testGoModule = `[A-Za-z0-9._~+/-]+`
const testGoVersion = `v[0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9.-]+)?(?:\+incompatible)?`

var testGoProgress = regexp.MustCompile(`^go: (?:(?:downloading|extracting) ` + testGoModule + ` ` + testGoVersion +
	`|finding module for package ` + testGoModule + `|found ` + testGoModule + ` in ` + testGoModule + ` ` + testGoVersion + `)$`)

// Match Python str.splitlines, including separators other than CR and LF.
func testLineBreak(c rune) bool {
	switch c {
	case '\n', '\r', '\v', '\f', '\x1c', '\x1d', '\x1e', '\u0085', '\u2028', '\u2029':
		return true
	}
	return false
}

func failedTestOutput(text string) bool {
	for line := range strings.FieldsFuncSeq(text, testLineBreak) {
		line = strings.TrimLeft(line, " \t")
		if testGoFailure.MatchString(line) || (strings.HasPrefix(line, "go:") && !testGoProgress.MatchString(line)) {
			return true
		}
	}
	return false
}

var testGoPackage = regexp.MustCompile(`^ok[ \t]+\S+[ \t]+\d+(?:\.\d+)?s(?:[ \t]|$)`)
var testGoPass = regexp.MustCompile(`^--- PASS: (\w+) `)
var focusedGoTests = map[string][]string{
	"go-smoke": {
		"TestConciseWorkflowYAMLCompilesToTheSameRevision",
	},
	"go-permissions": {
		"TestCleanupRemovesOnlyOwnedWorkspace",
		"TestUnavailableBlobStoreAtSettlementIsAnAuthorityFailure",
		"TestWorktreeRemovalFailureNamesTheClaimAndGitsReason",
	},
	"go-cli-permissions": {
		"TestCLIProjectSchemaMigrationIsExplicitReviewedAndSerializedAtTen",
		"TestProjectOwnedNamingChangedAfterSummaryBeforePreflight",
		"TestProjectOwnedNamingClosedWorkflowBeforeEffects",
		"TestProjectOwnedNamingNamespaceAndFlagRefusals",
		"TestProjectOwnedNamingRecoveryFromTechnicalFailure",
		"TestProjectOwnedNamingRefusalsAndPathGuards",
		"TestProjectOwnedNamingRepeatIgnoresFlagOrder",
		"TestProjectOwnedNamingReviewFreshnessAndPersistedStart",
		"TestProjectOwnedNamingSnapshotOverflowBeforeStartEffects",
		"TestProjectOwnedNamingSourceSnapshotAfterHandover",
		"TestProjectOwnedNamingSourceSnapshotAfterPolicyRemoval",
		"TestProjectOwnedNamingUnifiedCompositionAndQueue",
	},
}

func completeTestSuccess(suite, stdout, stderr string) bool {
	if failedTestOutput(stdout) || failedTestOutput(stderr) {
		return false
	}
	// Use the same boundaries for proof of success as for diagnostics.
	// A package name must never span two lines.
	lines := strings.FieldsFuncSeq(stdout, testLineBreak)
	if suite == "go-test" {
		for line := range lines {
			if testGoPackage.MatchString(line) {
				return true
			}
		}
		return false
	}
	expected, ok := focusedGoTests[suite]
	if !ok {
		return false
	}
	var names []string
	for line := range lines {
		if match := testGoPass.FindStringSubmatch(line); match != nil {
			if len(names) == len(expected) {
				return false
			}
			names = append(names, match[1])
		}
	}
	slices.Sort(names)
	return slices.Equal(names, expected)
}

// The enclosing settlement has already passed strict recursive JSON validation.
func validTestResult(data json.RawMessage, job string, snapshot TestSourceSnapshot, outcome string) bool {
	var report struct {
		Job, Outcome   string
		Snapshot       TestSourceSnapshot
		ExitCode       *int `json:"exit_code"`
		Stdout, Stderr *string
		TestUID        *int     `json:"test_uid"`
		TestGID        *int     `json:"test_gid"`
		CPU            *int     `json:"cpu_count"`
		Setup          *float64 `json:"setup_seconds"`
		Duration       *float64 `json:"test_seconds"`
		Mode           string   `json:"temporary_directory_mode"`
		Error          json.RawMessage
		Truncated      json.RawMessage `json:"truncated_streams"`
	}
	if json.Unmarshal(data, &report) != nil || report.Job != job || report.Snapshot != snapshot || report.Outcome != "tests" ||
		report.ExitCode == nil || report.Stdout == nil || report.Stderr == nil || report.Error != nil || report.Truncated != nil ||
		len(*report.Stdout) > maxTestStreamBytes || len(*report.Stderr) > maxTestStreamBytes ||
		report.TestUID == nil || *report.TestUID <= 0 || report.TestGID == nil || *report.TestGID <= 0 ||
		report.CPU == nil || *report.CPU <= 0 || report.Setup == nil || *report.Setup < 0 ||
		report.Duration == nil || *report.Duration < 0 || (report.Mode != "0750" && report.Mode != "0700") ||
		(*report.ExitCode == 0 && (outcome != "passed" || !completeTestSuccess(snapshot.Suite, *report.Stdout, *report.Stderr))) ||
		(*report.ExitCode != 0 && outcome != "tests_failed") {
		return false
	}
	return true
}

// Recovery is evidence supplied by the owner. Validate its binding and the
// terminal observation before publishing the blob, outside the CAS transform.
func (e *Engine) sealRecoveredTestReport(ctx context.Context, runID, commandID, attemptID string, data []byte) (ArtifactRef, error) {
	r, _, err := e.load(ctx, runID)
	if err != nil {
		return ArtifactRef{}, err
	}
	a := r.Attempts[attemptID]
	if a == nil || a.TestPlacement == nil || a.TestPlacement.Site != "cloud" || a.TestPlacement.Snapshot == nil ||
		(a.Status != "uncertain" && a.RecoveredTestReport == nil) {
		return ArtifactRef{}, fault("invalid_resolution", "the attempt has no uncertain cloud test job")
	}
	var record struct {
		Job, Phase, Outcome, Endpoint, Attempt string
		Snapshot                               TestSourceSnapshot
		Report                                 json.RawMessage
	}
	if !decodeTestRecord(data, &record) || record.Job == "" || record.Job != testJobID(runID, a) ||
		record.Attempt != attemptID || record.Phase != "stopped" || record.Endpoint == "" ||
		record.Snapshot != *a.TestPlacement.Snapshot {
		return ArtifactRef{}, fault("invalid_resolution", "recovery must confirm the stopped session for this attempt and snapshot")
	}
	if !validTestResult(record.Report, record.Job, record.Snapshot, record.Outcome) {
		return ArtifactRef{}, fault("invalid_resolution", "the recovered test report is incomplete or inconsistent")
	}
	artifact, err := e.putArtifact(data, "blob", nil, derivedID("artifact", "recovered-test", runID, attemptID, commandID, rawDigest(data)),
		map[string]any{"kind": "authority", "authority_id": r.AuthorityID, "command_id": commandID, "port": "recovered_test_report"},
		nil, r.registry(), "application/json")
	return artifact.Ref(), err
}
