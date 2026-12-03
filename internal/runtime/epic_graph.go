package runtime

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/stenhigh/prifly/internal/flow"
)

const (
	EpicPlanVersion    = "epic-plan/1"
	EpicStateVersion   = "epic-state/1"
	EpicStateVersionV2 = "epic-state/2"
	EpicReadVersion    = "epic-read/1"
	EpicHostVersion    = "epic-host/1"
	EpicCommandVersion = "epic-command/1"
)

type EpicPlan struct {
	SchemaVersion     string               `json:"schema_version"`
	OrchestratorRunID string               `json:"orchestrator_run_id"`
	CompletionStage   string               `json:"completion_stage"`
	ApprovedBy        string               `json:"approved_by"`
	Host              string               `json:"host"`
	Parallelism       int                  `json:"parallelism"`
	Answerers         []string             `json:"answerers"`
	Tasks             []EpicTaskDefinition `json:"tasks"`
}

type EpicTaskDefinition struct {
	ID          string               `json:"id"`
	Description string               `json:"description"`
	DependsOn   []string             `json:"depends_on"`
	Launches    []string             `json:"launches"`
	Inputs      map[string]EpicInput `json:"inputs,omitempty"`
	Result      EpicResultContract   `json:"result"`
}

// An input either carries project data or reads an explicitly named
// predecessor. Merely listing a dependency never imports its outputs.
type EpicInput struct {
	Value      json.RawMessage `json:"value,omitempty"`
	Dependency string          `json:"dependency,omitempty"`
}

type EpicResultContract struct {
	Output   string   `json:"output"`
	Schema   flow.Ref `json:"schema"`
	Verifier string   `json:"verifier"`
}

type Epic struct {
	SchemaVersion string                    `json:"schema_version"`
	AuthorityID   string                    `json:"authority_id"`
	ProjectID     string                    `json:"project_id"`
	Plan          EpicPlan                  `json:"plan"`
	Status        string                    `json:"status"`
	Tasks         map[string]*EpicTaskState `json:"tasks"`
	Parallelism   int                       `json:"parallelism,omitempty"` // Present from epic-state/2.
}

func (epic Epic) parallelism() int {
	if epic.SchemaVersion == EpicStateVersionV2 {
		return epic.Parallelism
	}
	return epic.Plan.Parallelism
}

type EpicTaskState struct {
	Chat         *EpicChat         `json:"chat,omitempty"`
	ChatHistory  []EpicChat        `json:"chat_history,omitempty"`
	RunID        string            `json:"run_id,omitempty"`
	RunHistory   []string          `json:"run_history,omitempty"`
	Launch       *EpicLaunch       `json:"launch,omitempty"`
	Confirmation *EpicConfirmation `json:"confirmation,omitempty"`
	WaitReason   string            `json:"wait_reason,omitempty"`
	ClosedReason string            `json:"closed_reason,omitempty"`
}

type EpicChat struct {
	OperationID string `json:"operation_id"`
	Status      string `json:"status"`
	ID          string `json:"id,omitempty"`
	URL         string `json:"url,omitempty"`
}

type EpicLaunch struct {
	CommandID     string `json:"command_id"`
	CommandDigest string `json:"command_digest"`
	RunID         string `json:"run_id"`
	Launch        string `json:"launch"`
	ReviewDigest  string `json:"review_digest"`
}

type EpicConfirmation struct {
	RunID    string          `json:"run_id"`
	Result   ArtifactRef     `json:"result"`
	Verifier string          `json:"verifier"`
	Evidence json.RawMessage `json:"evidence"`
}

var epicIdentifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)

func validEpicID(id string) bool { return epicIdentifier.MatchString(id) }

func validateEpicPlan(plan EpicPlan) error {
	if plan.SchemaVersion != EpicPlanVersion || !validEpicID(plan.OrchestratorRunID) || !validEpicID(plan.CompletionStage) ||
		!validEpicID(plan.ApprovedBy) || !validEpicID(plan.Host) ||
		len(plan.Tasks) == 0 || len(plan.Tasks) > 256 ||
		plan.Parallelism < 1 || plan.Parallelism > len(plan.Tasks) || !uniqueEpicIDs(plan.Answerers) {
		return fault("epic_graph_invalid", "the plan requires approval, a host, answerers, tasks and a bounded parallelism")
	}
	byID := make(map[string]EpicTaskDefinition, len(plan.Tasks))
	for _, task := range plan.Tasks {
		if err := validateEpicDefinition(task); err != nil {
			return err
		}
		if _, exists := byID[task.ID]; exists {
			return fault("epic_graph_invalid", "duplicate task "+task.ID)
		}
		byID[task.ID] = task
	}
	visited := make(map[string]bool, len(plan.Tasks))
	active := make(map[string]bool, len(plan.Tasks))
	for _, task := range plan.Tasks {
		if err := visitEpicTask(task.ID, byID, visited, active); err != nil {
			return err
		}
	}
	return nil
}

func validateEpicDefinition(task EpicTaskDefinition) error {
	if !validEpicID(task.ID) || strings.TrimSpace(task.Description) == "" ||
		len(task.Description) > 12000 || !utf8.ValidString(task.Description) ||
		!uniqueEpicIDs(task.Launches) || len(task.DependsOn) != 0 && !uniqueEpicIDs(task.DependsOn) {
		return fault("epic_graph_invalid", "invalid task definition: "+task.ID)
	}
	if !validEpicID(task.Result.Output) || !validEpicID(task.Result.Verifier) ||
		!validEpicProtocolValue("Identifier", task.Result.Schema.ID) || !validEpicProtocolValue("Version", task.Result.Schema.Version) ||
		!validEpicProtocolValue("Digest", task.Result.Schema.Digest) {
		return fault("epic_graph_invalid", "result must declare an output, exact schema and verifier: "+task.ID)
	}
	for name, input := range task.Inputs {
		if !validEpicID(name) || (len(input.Value) == 0) == (input.Dependency == "") ||
			len(input.Value) != 0 && !json.Valid(input.Value) ||
			input.Dependency != "" && !slices.Contains(task.DependsOn, input.Dependency) {
			return fault("epic_graph_invalid", "input must bind a value or a direct dependency: "+task.ID+"/"+name)
		}
	}
	return nil
}

func validEpicProtocolValue(definition, value string) bool {
	raw, _ := json.Marshal(value)
	return flow.ValidateProtocol(definition, raw) == nil
}

func visitEpicTask(id string, definitions map[string]EpicTaskDefinition, visited, active map[string]bool) error {
	if active[id] {
		return fault("epic_graph_invalid", "dependency cycle through "+id)
	}
	if visited[id] {
		return nil
	}
	task, ok := definitions[id]
	if !ok {
		return fault("epic_graph_invalid", "unknown dependency "+id)
	}
	active[id] = true
	for _, dependency := range task.DependsOn {
		if err := visitEpicTask(dependency, definitions, visited, active); err != nil {
			return err
		}
	}
	delete(active, id)
	visited[id] = true
	return nil
}

func uniqueEpicIDs(ids []string) bool {
	if len(ids) == 0 || len(ids) > 256 {
		return false
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !validEpicID(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func newEpic(plan EpicPlan, authority, project string) Epic {
	epic := Epic{SchemaVersion: EpicStateVersion, AuthorityID: authority, ProjectID: project,
		Plan: plan, Status: "active", Tasks: make(map[string]*EpicTaskState, len(plan.Tasks))}
	for _, definition := range plan.Tasks {
		epic.Tasks[definition.ID] = &EpicTaskState{}
	}
	return epic
}

func (epic Epic) blockers(definition EpicTaskDefinition) []string {
	blockers := []string{}
	for _, dependency := range definition.DependsOn {
		if epic.Tasks[dependency].Confirmation == nil {
			blockers = append(blockers, dependency)
		}
	}
	return blockers
}

func (epic Epic) definition(id string) (EpicTaskDefinition, bool) {
	for _, definition := range epic.Plan.Tasks {
		if definition.ID == id {
			return definition, true
		}
	}
	return EpicTaskDefinition{}, false
}
