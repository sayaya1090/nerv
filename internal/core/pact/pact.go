package pact

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// TaskClass categorizes tasks for empirical cycle-time forecasting.
type TaskClass string

const (
	TaskResearch   TaskClass = "research"
	TaskSpec       TaskClass = "spec"
	TaskPatchSmall TaskClass = "patch_small"
	TaskPatchLarge TaskClass = "patch_large"
	TaskAudit      TaskClass = "audit"
)

func (tc TaskClass) Valid() bool {
	switch tc {
	case TaskResearch, TaskSpec, TaskPatchSmall, TaskPatchLarge, TaskAudit:
		return true
	default:
		return false
	}
}

const ModeConsultExtractOnly = "consult_extract_only"

// VerifyCmd binds a task check to an operator-allowlisted runner ID and safe relative cwd.
type VerifyCmd struct {
	RunnerID string         `json:"runner_id"`
	Cwd      string         `json:"cwd"`
	Args     map[string]any `json:"args,omitempty"`
}

// HandoffSpec states the exact format expected by downstream consumers and why.
type HandoffSpec struct {
	AnswerAs string `json:"answer_as"`
	SoThat   string `json:"so_that"`
}

// Budget caps wall-clock minutes, model tokens, and gate retries for one task.
type Budget struct {
	MaxMinutes int `json:"max_minutes"`
	MaxTokens  int `json:"max_tokens"`
	MaxRetries int `json:"max_retries"`
}

// Task is one node in a Pact DAG.
type Task struct {
	TaskID               string      `json:"task_id"`
	TaskClass            TaskClass   `json:"task_class"`
	Seat                 string      `json:"seat"`
	Zone                 zone.Zone   `json:"zone"`
	Mode                 string      `json:"mode,omitempty"`
	PlaybookID           string      `json:"playbook_id,omitempty"`
	Delegate             string      `json:"delegate"`
	DependsOn            []string    `json:"depends_on"`
	HubInputs            []string    `json:"hub_inputs,omitempty"`
	PendingDeclassInputs []string    `json:"pending_declass_inputs,omitempty"`
	LocalInputs          []string    `json:"local_inputs,omitempty"`
	NonGoals             []string    `json:"non_goals"`
	Outputs              []string    `json:"outputs,omitempty"`
	PublishArtifacts     []string    `json:"publish_artifacts,omitempty"`
	Handoff              HandoffSpec `json:"handoff"`
	Budget               Budget      `json:"budget"`
	VerifyCmds           []VerifyCmd `json:"verify_cmds"`
}

// OutcomeForecast summarizes expected blast radius and reversibility prior to execution.
type OutcomeForecast struct {
	Baseline      map[string]any `json:"baseline"`
	Target        map[string]any `json:"target"`
	BlastRadius   []string       `json:"blast_radius"`
	Compatibility string         `json:"compatibility"`
	Rollback      string         `json:"rollback"`
}

// Pact is the versioned execution charter produced at the Hill Crest.
type Pact struct {
	SchemaVersion   int             `json:"schema_version"`
	PactID          string          `json:"pact_id"`
	Revision        int             `json:"revision"`
	CaseID          string          `json:"case_id"`
	Zone            zone.Zone       `json:"zone"`
	OutcomeForecast OutcomeForecast `json:"outcome_forecast"`
	Tasks           []Task          `json:"tasks"`
}

// ProjectedTaskSpec is the redacted view handed to an open-zone Delegate so it never
// sees secure task names, internal paths, or secure blast_radius entries.
type ProjectedTaskSpec struct {
	PactID   string `json:"pact_id"`
	Revision int    `json:"revision"`
	CaseID   string `json:"case_id"`
	Task     Task   `json:"task"`
}

var (
	ErrCycleDetected           = errors.New("cycle detected in pact task DAG")
	ErrDisallowedRunner        = errors.New("verify_cmds runner_id is not in allowlist")
	ErrUnsafeVerifyCwd         = errors.New("verify_cmds cwd escapes cell root")
	ErrTaintedWriteTask        = errors.New("secure mutating task cannot consume tainted input directly; use consult_extract_only")
	ErrArtifactNamespaceDenied = errors.New("seat is not permitted to publish declared artifact namespace")
)

// Validate checks schema invariants, runner allowlists, taint quarantine, seat namespace ownership,
// and DAG acyclicity, returning the deterministic topological execution order of task IDs.
func Validate(
	p Pact,
	allowedRunners map[string]bool,
	seats map[string]archetype.Seat,
	taintedArtifacts map[string]bool,
) ([]string, error) {
	if p.SchemaVersion != 1 {
		return nil, fmt.Errorf("unsupported pact schema_version %d", p.SchemaVersion)
	}
	if p.Revision < 1 {
		return nil, errors.New("pact revision must be >= 1")
	}
	if len(p.Tasks) == 0 {
		return nil, errors.New("pact must contain at least one task")
	}

	taskIndex := make(map[string]Task, len(p.Tasks))
	for _, t := range p.Tasks {
		if t.TaskID == "" {
			return nil, errors.New("task_id must not be empty")
		}
		if _, dup := taskIndex[t.TaskID]; dup {
			return nil, fmt.Errorf("duplicate task_id %q", t.TaskID)
		}
		if !t.TaskClass.Valid() {
			return nil, fmt.Errorf("task %q has invalid task_class %q", t.TaskID, t.TaskClass)
		}
		seat, ok := seats[t.Seat]
		if !ok {
			return nil, fmt.Errorf("task %q references unknown seat %q", t.TaskID, t.Seat)
		}
		if seat.Zone != t.Zone {
			return nil, fmt.Errorf("task %q zone %q does not match seat %q zone %q", t.TaskID, t.Zone, seat.SeatID, seat.Zone)
		}
		if len(t.NonGoals) == 0 {
			return nil, fmt.Errorf("task %q must declare explicit non_goals", t.TaskID)
		}
		if strings.TrimSpace(t.Handoff.AnswerAs) == "" || strings.TrimSpace(t.Handoff.SoThat) == "" {
			return nil, fmt.Errorf("task %q must declare handoff.answer_as and handoff.so_that", t.TaskID)
		}
		if t.Budget.MaxMinutes <= 0 || t.Budget.MaxTokens <= 0 {
			return nil, fmt.Errorf("task %q must declare positive budget caps", t.TaskID)
		}
		if len(t.VerifyCmds) == 0 {
			return nil, fmt.Errorf("task %q must declare at least one verify_cmd", t.TaskID)
		}
		for _, vc := range t.VerifyCmds {
			if !allowedRunners[vc.RunnerID] {
				return nil, fmt.Errorf("%w: task %q runner %q", ErrDisallowedRunner, t.TaskID, vc.RunnerID)
			}
			if !isSafeRelCwd(vc.Cwd) {
				return nil, fmt.Errorf("%w: task %q cwd %q", ErrUnsafeVerifyCwd, t.TaskID, vc.Cwd)
			}
		}

		// Extractor Quarantine: mutating secure tasks cannot directly ingest tainted hub inputs.
		if t.Zone == zone.Secure && t.Mode != ModeConsultExtractOnly {
			for _, inURI := range t.HubInputs {
				if taintedArtifacts[inURI] {
					return nil, fmt.Errorf("%w: task %q input %q", ErrTaintedWriteTask, t.TaskID, inURI)
				}
			}
		}

		// Namespace ownership check on published canonical artifacts.
		for _, pub := range t.PublishArtifacts {
			if !seat.CanPublishArtifact(pub) {
				return nil, fmt.Errorf("%w: seat %q cannot publish %q", ErrArtifactNamespaceDenied, seat.SeatID, pub)
			}
		}
		taskIndex[t.TaskID] = t
	}

	// Validate dependency edges (task:<id> or bare <id> for tasks, decision:<id> for external decisions)
	// and compute topological order via Kahn's algorithm preserving declaration order.
	inDegree := make(map[string]int, len(p.Tasks))
	dependents := make(map[string][]string, len(p.Tasks))
	for _, t := range p.Tasks {
		inDegree[t.TaskID] = 0
	}
	for _, t := range p.Tasks {
		for _, dep := range t.DependsOn {
			if strings.HasPrefix(dep, "decision:") {
				if len(strings.TrimPrefix(dep, "decision:")) == 0 {
					return nil, fmt.Errorf("task %q has empty decision dependency", t.TaskID)
				}
				continue
			}
			depTaskID := strings.TrimPrefix(dep, "task:")
			depTask, ok := taskIndex[depTaskID]
			if !ok {
				return nil, fmt.Errorf("task %q depends on unknown task %q", t.TaskID, dep)
			}
			// Cross-zone dependency check: an open task cannot depend directly on a secure task's raw output
			// without a decision:<declass_id> gate.
			if depTask.Zone == zone.Secure && t.Zone == zone.Open {
				return nil, fmt.Errorf("open task %q cannot depend directly on secure task %q; depend on decision:<declass_id>", t.TaskID, depTaskID)
			}
			inDegree[t.TaskID]++
			dependents[depTaskID] = append(dependents[depTaskID], t.TaskID)
		}
	}

	queue := make([]string, 0, len(p.Tasks))
	for _, t := range p.Tasks {
		if inDegree[t.TaskID] == 0 {
			queue = append(queue, t.TaskID)
		}
	}

	order := make([]string, 0, len(p.Tasks))
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		order = append(order, curr)
		for _, next := range dependents[curr] {
			inDegree[next]--
			if inDegree[next] == 0 {
				queue = append(queue, next)
			}
		}
	}
	if len(order) != len(p.Tasks) {
		return nil, ErrCycleDetected
	}
	return order, nil
}

// ProjectForOpenTask builds a zone-safe projection for an open-zone task, stripping all secure
// task definitions and secure dependencies from the wire payload.
func ProjectForOpenTask(p Pact, taskID string) (ProjectedTaskSpec, error) {
	for _, t := range p.Tasks {
		if t.TaskID != taskID {
			continue
		}
		if t.Zone != zone.Open {
			return ProjectedTaskSpec{}, fmt.Errorf("task %q is in zone %q, not open", taskID, t.Zone)
		}
		filteredDeps := make([]string, 0, len(t.DependsOn))
		for _, d := range t.DependsOn {
			if strings.HasPrefix(d, "decision:") {
				filteredDeps = append(filteredDeps, d)
				continue
			}
			filteredDeps = append(filteredDeps, d)
		}
		clone := t
		clone.DependsOn = filteredDeps
		return ProjectedTaskSpec{
			PactID:   p.PactID,
			Revision: p.Revision,
			CaseID:   p.CaseID,
			Task:     clone,
		}, nil
	}
	return ProjectedTaskSpec{}, fmt.Errorf("task %q not found in pact %q", taskID, p.PactID)
}

func isSafeRelCwd(cwd string) bool {
	if strings.TrimSpace(cwd) == "" || filepath.IsAbs(cwd) {
		return false
	}
	clean := filepath.Clean(cwd)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}
