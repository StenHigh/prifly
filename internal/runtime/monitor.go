package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/stenhigh/prifly/internal/local"
)

// MonitorMaxRuns bounds one metadata page, not the complete Run population.
const MonitorMaxRuns = 200

// RunSummary is the compact local monitor projection. Recorded fields retain
// their meaning; Board derives presentation categories from one authority cut.
type RunSummary struct {
	RunName         string                `json:"run_name,omitempty"`
	NameVersion     int64                 `json:"-"`
	StagePosition   *MonitorStagePosition `json:"stage_position,omitempty"`
	ParentStages    []string              `json:"parent_stages,omitempty"`
	Branch          *MonitorBranchFacts   `json:"branch_facts,omitempty"`
	Board           *MonitorBoard         `json:"board,omitempty"`
	Subject         string                `json:"subject"`
	ProjectTitle    string                `json:"project_title,omitempty"`
	ForkSourceRunID string                `json:"fork_source_run_id,omitempty"`
	ForkReason      string                `json:"fork_reason,omitempty"`
	Executors       []string              `json:"executors"`
	SchemaVersion   string                `json:"schema_version"`
	ID              string                `json:"run_id"`
	WorkflowID      string                `json:"workflow_id"`
	Profile         string                `json:"profile"`
	Status          string                `json:"status"`
	Outcome         *string               `json:"outcome"`
	Created         string                `json:"created"`
	LastObserved    string                `json:"last_observed"`
	Steps           int                   `json:"step_instances"`
	Attempts        int                   `json:"attempts"`
	Invocations     int                   `json:"invocations"`
	Active          int                   `json:"active_attempts"`
	AwaitingHosts   int                   `json:"awaiting_hosts"`
	// Settled counts what is already behind: with one work finishing as another
	// starts, the momentary counters can repeat while the Run is moving.
	SettledAttempts int   `json:"settled_attempts"`
	Version         int64 `json:"run_version"`
	Events          int64 `json:"event_sequence"`
}

func monitorTaskTitle(data []byte) string {
	var task struct {
		Title string `json:"title"`
	}
	if json.Unmarshal(data, &task) != nil {
		return ""
	}
	return strings.TrimSpace(task.Title)
}

func monitorSubject(brief Brief, task []byte) string {
	if brief.Subject != "" {
		return brief.Subject
	}
	return monitorTaskTitle(task)
}

// Runs lists the runs this reader may see, newest observation first. Access is
// checked before anything is selected, exactly as it is for telemetry: a reader
// who may not read this project sees nothing rather than a filtered subset.
func (e *Engine) Runs(ctx context.Context) ([]RunSummary, error) {
	if _, err := e.readAccess(ctx); err != nil {
		return nil, err
	}
	summaries := []RunSummary{}
	after := ""
	for {
		revisions, next, err := e.MonitorRevisions(ctx, after)
		if err != nil {
			return nil, err
		}
		for _, revision := range revisions {
			summary, err := e.MonitorSummary(ctx, revision.RunID)
			if err != nil {
				return nil, err
			}
			summaries = append(summaries, summary)
		}
		if next == "" {
			break
		}
		after = next
	}
	sort.Slice(summaries, func(i, j int) bool {
		a, _ := time.Parse(time.RFC3339Nano, summaries[i].LastObserved)
		b, _ := time.Parse(time.RFC3339Nano, summaries[j].LastObserved)
		if a.Equal(b) {
			return summaries[i].ID < summaries[j].ID
		}
		return a.After(b)
	})
	return summaries, nil
}

func (e *Engine) MonitorRevisions(ctx context.Context, after string) ([]local.Snapshot, string, error) {
	if _, err := e.readAccess(ctx); err != nil {
		return nil, "", err
	}
	return e.Store.RevisionPage(ctx, after, MonitorMaxRuns)
}

func (e *Engine) MonitorSummary(ctx context.Context, id string) (RunSummary, error) {
	if _, err := e.readAccess(ctx); err != nil {
		return RunSummary{}, err
	}
	view, err := e.Store.ReadMonitor(ctx, id)
	if err != nil {
		return RunSummary{}, err
	}
	r, err := e.decodeSnapshot(view.Snapshot)
	if err != nil {
		return RunSummary{}, err
	}
	name, err := decodeRunName(view.RunName)
	if err != nil {
		return RunSummary{}, err
	}
	snapshot := view.Snapshot
	var brief Brief
	if r.Brief != (ArtifactRef{}) {
		_, body, err := e.Artifact(r.Brief)
		if err != nil {
			return RunSummary{}, err
		}
		if err := json.Unmarshal(body, &brief); err != nil {
			return RunSummary{}, err
		}
	}
	var taskBody []byte
	if brief.Subject == "" {
		if task, ok := r.Inputs["task"]; ok {
			if _, body, err := e.Artifact(task); err == nil {
				taskBody = body
			}
		}
	}
	brief.Subject = monitorSubject(brief, taskBody)
	executorNames := map[string]bool{}
	for name := range r.Executors {
		executorNames[name] = true
	}
	for _, attempt := range r.Attempts {
		if attempt != nil && attempt.Session != nil && attempt.Session.PrincipalID != "" {
			executorNames[attempt.Session.PrincipalID] = true
		}
	}
	executors := []string{}
	for name := range executorNames {
		executors = append(executors, name)
	}
	sort.Strings(executors)
	awaiting, settled := 0, 0
	for _, a := range r.Attempts {
		if a == nil {
			continue
		}
		if a.Settled != nil {
			settled++
		}
		if a.Session != nil && a.Session.HostState == SessionAwaiting && a.Settled == nil {
			awaiting++
		}
	}
	sourceRunID, forkReason := "", ""
	if r.Fork != nil {
		sourceRunID, forkReason = r.Fork.SourceRunID, r.Fork.Reason
	}
	board := monitorBoard(r, view)
	var branch *MonitorBranchFacts
	if r.PendingDecision != nil || r.Status == "completed" && r.Outcome != nil {
		choices, err := e.monitorChoices(ctx, id, snapshot.EventSeq)
		if err != nil {
			return RunSummary{}, err
		}
		branch = monitorBranchFacts(r, choices)
	} else {
		for _, reason := range board.Reasons {
			if reason.Code == "terminal" {
				continue
			}
			if reason.Code == "decision" {
				reason.Text = "Точная запись вопроса недоступна"
			}
			branch = &MonitorBranchFacts{Reason: MonitorBranchReason{MonitorReason: reason}}
			break
		}
	}
	var parentStages []string
	if r.Fork != nil && r.Fork.SourceRunVersion > 0 {
		parent, err := e.Store.SnapshotAtVersion(ctx, r.Fork.SourceRunID, r.Fork.SourceRunVersion)
		if err != nil && !errors.Is(err, local.ErrNotFound) {
			return RunSummary{}, err
		}
		if err == nil {
			source, err := e.decodeSnapshot(parent)
			if err != nil {
				return RunSummary{}, err
			}
			if position := monitorStagePosition(source, nil); position != nil {
				parentStages = position.Stages
			}
		}
	}
	return RunSummary{RunName: name, NameVersion: view.RunName.Version, StagePosition: monitorStagePosition(r, board), ParentStages: parentStages, Branch: branch, Board: board, Subject: brief.Subject, ProjectTitle: r.ProjectTitle, ForkSourceRunID: sourceRunID, ForkReason: forkReason, Executors: executors,
		SchemaVersion: r.SchemaVersion, ID: r.ID, WorkflowID: r.WorkflowRef.ID, Profile: r.Profile,
		Status: r.Status, Outcome: r.Outcome, Created: r.Created.UTC, LastObserved: r.LastObserved.UTC,
		Steps: len(r.Steps), Attempts: len(r.Attempts), Invocations: len(r.Invocations),
		Active: len(r.Active), AwaitingHosts: awaiting, SettledAttempts: settled,
		Version: snapshot.Version, Events: snapshot.EventSeq,
	}, nil
}

// MonitorView is the owner's local inspection surface. It includes pinned plans
// and the actual task payload; credentials and executable environments stay out.
// The ordinary public View keeps its existing redaction and wire behavior.
type MonitorRunView struct {
	RunView
	RunName              string                            `json:"run_name,omitempty"`
	LaunchHost           string                            `json:"launch_host,omitempty"`
	ProgramExecutors     map[string]MonitorProgramExecutor `json:"program_executors,omitempty"`
	ChatURL              string                            `json:"chat_url,omitempty"`
	EpicTask             bool                              `json:"epic_task,omitempty"`
	PendingRequestDigest string                            `json:"pending_request_digest,omitempty"`
	AnswerQueued         bool                              `json:"answer_queued,omitempty"`
	SchemaVersion        string                            `json:"schema_version"`
	ReadVersion          string                            `json:"read_version"`
	Choices              []ChoiceDecision                  `json:"choices"`
	InputValues          map[string]json.RawMessage        `json:"input_values"`
}

func (e *Engine) MonitorView(ctx context.Context, id string) (MonitorRunView, error) {
	return e.MonitorViewAt(ctx, id, -1)
}

// MonitorViewAt reconstructs the Run at one committed authority cut. Historical
// timers use its last observation and never probe the present driver.
func (e *Engine) MonitorViewAt(ctx context.Context, id string, cut int64) (MonitorRunView, error) {
	if _, err := e.readAccess(ctx); err != nil {
		return MonitorRunView{}, err
	}
	read, err := e.Store.ReadAt(ctx, id, cut, 0, 1)
	if err != nil {
		return MonitorRunView{}, err
	}
	if cut >= 0 {
		if err := e.Store.CheckRunFrame(ctx, id, read.Snapshot.EventSeq, cut); err != nil {
			return MonitorRunView{}, err
		}
	}
	r, err := e.decodeSnapshot(read.Snapshot)
	if err != nil {
		return MonitorRunView{}, err
	}
	if err = e.hydrateTransitions(ctx, &r, read.Snapshot.EventSeq); err != nil {
		return MonitorRunView{}, err
	}
	asOf, live := r.LastObserved, false
	if cut == -1 {
		asOf, live = e.clock.now(), e.driverLiveFor(id)
	}
	timing := Timing(r, asOf, live)
	programExecutors := monitorProgramExecutors(r)
	r.Executors = nil
	for _, a := range r.Attempts {
		a.TokenHash = ""
	}
	for _, check := range r.CheckExecutions {
		check.TokenHash = ""
	}
	inputValues := map[string]json.RawMessage{}
	for name, ref := range r.Inputs {
		if _, body, artifactErr := e.Artifact(ref); artifactErr == nil && json.Valid(body) {
			inputValues[name] = body
		}
	}
	choices, err := e.monitorChoices(ctx, id, read.Snapshot.EventSeq)
	if err != nil {
		return MonitorRunView{}, err
	}
	name, err := e.readRunName(ctx, id)
	if err != nil {
		return MonitorRunView{}, err
	}
	view := MonitorRunView{RunName: name, RunView: RunView{SchemaVersion: readVersionFor(r.SchemaVersion, r.Profile), RunVersion: read.Snapshot.Version, EventSequence: read.Snapshot.EventSeq, Cut: read.Cut, AsOf: asOf, DriverLive: live, Run: r, Timing: timing}, Choices: choices, InputValues: inputValues, ProgramExecutors: programExecutors, SchemaVersion: "local-run-monitor/1", ReadVersion: readVersionFor(r.SchemaVersion, r.Profile)}
	err = e.monitorChat(ctx, &view, cut == -1)
	return view, err
}

func (e *Engine) monitorChoices(ctx context.Context, id string, through int64) ([]ChoiceDecision, error) {
	choices := []ChoiceDecision{}
	after := int64(0)
	for {
		events, more, err := e.Store.ReadEventsOfType(ctx, id, "stage.choice_decided", after, through, 200)
		if err != nil {
			return nil, err
		}
		for _, event := range events {
			after = event.Seq
			if event.Seq > through {
				continue
			}
			var decision ChoiceDecision
			if err = json.Unmarshal(event.Data, &decision); err != nil {
				return nil, err
			}
			choices = append(choices, decision)
		}
		if !more || after >= through {
			break
		}
	}
	return choices, nil
}

func (e *Engine) MonitorAccess(ctx context.Context) error {
	_, err := e.readAccess(ctx)
	return err
}
