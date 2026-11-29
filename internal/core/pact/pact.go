package pact

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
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

// TaskMode distinguishes read-only strict schema extraction from isolated Cell execution (docs/CONTRACTS.md §6.1).
type TaskMode string

const (
	ModeConsultExtractOnly TaskMode = "consult_extract_only"
	ModeCellExecute        TaskMode = "cell_execute"
)

func (m TaskMode) Valid() bool {
	return m == ModeConsultExtractOnly || m == ModeCellExecute
}

func isValidTaskSessionID(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if !((ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '.' || ch == '_' || ch == '-') {
			return false
		}
	}
	return true
}

// VerifyCmd binds a task check to an operator-allowlisted runner ID, safe relative cwd, and slot arguments.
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

// DecisionNode declares an explicit manager decision dependency in a Pact DAG (docs/CONTRACTS.md §6.1).
// RequiredOption specifies the exact option_id that unlocks dependent tasks (so rejecting a decision
// never unlocks downstream execution).
type DecisionNode struct {
	DecisionID       string                `json:"decision_id"`
	Kind             caseflow.DecisionKind `json:"kind"`
	RefID            string                `json:"ref_id,omitempty"`
	RequiredOption   string                `json:"required_option"`
	ZoneVisibility   zone.Zone             `json:"zone_visibility"`
	UnlocksSeat      *string               `json:"unlocks_seat"`
	UnlocksArtifacts []string              `json:"unlocks_artifacts"`
}

// Task is one node in a Pact DAG with uniform input/output field names across all tasks.
type Task struct {
	TaskID               string                 `json:"task_id"`
	TaskClass            TaskClass              `json:"task_class"`
	Seat                 string                 `json:"seat"`
	SessionID            string                 `json:"session_id,omitempty"`
	Zone                 zone.Zone              `json:"zone"`
	RepoID               string                 `json:"repo_id,omitempty"`
	Mode                 TaskMode               `json:"mode"`
	PlaybookID           string                 `json:"playbook_id,omitempty"`
	Delegate             string                 `json:"delegate"`
	VerifyQuorum         int                    `json:"verify_quorum,omitempty"`
	FanOut               int                    `json:"fan_out,omitempty"`
	WinnerMetric         string                 `json:"winner_metric,omitempty"`
	AllowProtectedPaths  bool                   `json:"allow_protected_paths,omitempty"`
	DependsOn            []string               `json:"depends_on"`
	HubInputs            []string               `json:"hub_inputs"`
	LocalInputs          []string               `json:"local_inputs"`
	ImageInputs          []string               `json:"image_inputs,omitempty"`
	RequiredCapabilities []archetype.Capability `json:"required_capabilities,omitempty"`
	NonGoals             []string               `json:"non_goals"`
	LocalOutputs         []string               `json:"local_outputs"`
	PublishArtifacts     []string               `json:"publish_artifacts"`
	Handoff              HandoffSpec            `json:"handoff"`
	Budget               Budget                 `json:"budget"`
	VerifyCmds           []VerifyCmd            `json:"verify_cmds"`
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
	SchemaVersion     int             `json:"schema_version"`
	PactID            string          `json:"pact_id"`
	Revision          int             `json:"revision"`
	CaseID            string          `json:"case_id"`
	Zone              zone.Zone       `json:"zone"`
	PrerequisiteCases []string        `json:"prerequisite_cases,omitempty"`
	OutcomeForecast   OutcomeForecast `json:"outcome_forecast"`
	Decisions         []DecisionNode  `json:"decisions,omitempty"`
	Tasks             []Task          `json:"tasks"`
}

// ProjectedTaskSpec is the redacted view handed to an open-zone Delegate so it never
// sees secure task names, internal paths, or secure blast_radius entries (docs/CONTRACTS.md §6.2).
type ProjectedTaskSpec struct {
	SchemaVersion    int            `json:"schema_version"`
	PactID           string         `json:"pact_id"`
	PactSHA256       string         `json:"pact_sha256"`
	Revision         int            `json:"revision"`
	CaseID           string         `json:"case_id"`
	ProjectedForZone zone.Zone      `json:"projected_for_zone"`
	Decisions        []DecisionNode `json:"decisions"`
	Task             Task           `json:"task"`
	RecallContext    string         `json:"recall_context,omitempty"`
}

var (
	ErrCycleDetected            = errors.New("cycle detected in pact task DAG")
	ErrDisallowedRunner         = errors.New("verify_cmds runner_id is not in allowlist")
	ErrUnsafeVerifyCwd          = errors.New("verify_cmds cwd escapes cell root")
	ErrInvalidSlotRef           = errors.New("verify_cmds slot reference is invalid or out of bounds")
	ErrInvalidTaskMode          = errors.New("task mode must be consult_extract_only or cell_execute")
	ErrUndeclaredDecision       = errors.New("task depends_on references an undeclared decision node")
	ErrSeatCapabilityMismatch   = errors.New("assigned seat does not satisfy task required capabilities")
	ErrTaintedWriteTask         = errors.New("secure cell_execute task cannot consume tainted input without strict_extract clearance")
	ErrArtifactNamespaceDenied  = errors.New("seat is not permitted to publish declared artifact namespace")
	ErrInvalidVerifyQuorum      = errors.New("task verify_quorum must be 0, 1, or 2")
	ErrInvalidFanOut            = errors.New("task fan_out must be between 0 and 3")
	ErrFanOutRequiresMetric     = errors.New("task fan_out > 1 requires explicit quantitative winner_metric")
	ErrInvalidWinnerMetric      = errors.New("task winner_metric has invalid source, selector, key, or direction")
	ErrRetireRequiresPhaseBCase = errors.New("Phase C breaking_retire / contract_retire Pact must declare non-empty prerequisite_cases")
	ErrRetireRequiresDecision   = errors.New("Phase C breaking_retire Pact must declare a contract_retire decision node")
)

// WinnerMetricSource pins the single authoritative origin from which competitive `fan_out` metrics are read.
type WinnerMetricSource string

const (
	MetricSourceAuto        WinnerMetricSource = ""             // runner first (if any runner emits key); otherwise declared local_output[0] or artifact[0]
	MetricSourceRunner      WinnerMetricSource = "runner"       // allowlisted verify_cmds runner output (`runner@key[:dir]` or `runner:<id>@key[:dir]`)
	MetricSourceLocalOutput WinnerMetricSource = "local_output" // declared local_outputs JSON (`local_output@key[:dir]` or `local_output:<path>@key[:dir]`)
	MetricSourceArtifact    WinnerMetricSource = "artifact"     // declared publish_artifacts JSON (`artifact@key[:dir]` or `artifact:<uri>@key[:dir]`)
)

// WinnerMetricSpec is a parsed `[<source>[:<selector>]@]<metric_key>[:min|:max]` declaration.
type WinnerMetricSpec struct {
	Source   WinnerMetricSource
	Selector string
	Key      string
	Maximize bool
}

// ParseWinnerMetricSpec parses and validates a `winner_metric` declaration.
// Producer stdout/prose (`runText`) is never a valid source.
func ParseWinnerMetricSpec(spec string) (WinnerMetricSpec, error) {
	raw := strings.TrimSpace(spec)
	if raw == "" {
		return WinnerMetricSpec{}, ErrFanOutRequiresMetric
	}
	var src WinnerMetricSource
	var selector string
	keyAndDir := raw
	if atIdx := strings.LastIndex(raw, "@"); atIdx >= 0 {
		prefix := strings.TrimSpace(raw[:atIdx])
		keyAndDir = strings.TrimSpace(raw[atIdx+1:])
		srcName, sel, hasSel := strings.Cut(prefix, ":")
		switch WinnerMetricSource(strings.ToLower(strings.TrimSpace(srcName))) {
		case MetricSourceRunner:
			src = MetricSourceRunner
		case MetricSourceLocalOutput:
			src = MetricSourceLocalOutput
		case MetricSourceArtifact:
			src = MetricSourceArtifact
		default:
			return WinnerMetricSpec{}, fmt.Errorf("%w: unknown source %q in %q (want runner, local_output, or artifact)", ErrInvalidWinnerMetric, srcName, spec)
		}
		if hasSel {
			selector = strings.TrimSpace(sel)
			if selector == "" {
				return WinnerMetricSpec{}, fmt.Errorf("%w: empty selector in %q", ErrInvalidWinnerMetric, spec)
			}
		}
	}
	key, dir, hasDir := strings.Cut(keyAndDir, ":")
	key = strings.TrimSpace(key)
	if key == "" {
		return WinnerMetricSpec{}, fmt.Errorf("%w: empty metric key in %q", ErrInvalidWinnerMetric, spec)
	}
	maximize := false
	if hasDir {
		switch strings.ToLower(strings.TrimSpace(dir)) {
		case "min", "asc", "lower":
			maximize = false
		case "max", "desc", "higher":
			maximize = true
		default:
			return WinnerMetricSpec{}, fmt.Errorf("%w: unsupported direction %q in %q (want min or max)", ErrInvalidWinnerMetric, dir, spec)
		}
	}
	return WinnerMetricSpec{Source: src, Selector: selector, Key: key, Maximize: maximize}, nil
}

// ComputeSHA256 computes the canonical hex SHA-256 digest of p for pact.ratified integrity pinning.
func ComputeSHA256(p Pact) (string, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// Validate checks schema invariants, declared decision nodes, runner allowlists, $slot bindings,
// full DAG taint propagation (including strict_extract clearance), seat namespace ownership,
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

	decisionIndex := make(map[string]DecisionNode, len(p.Decisions))
	for _, dn := range p.Decisions {
		if !strings.HasPrefix(dn.DecisionID, "dec_") {
			return nil, fmt.Errorf("decision node %q must use canonical prefix \"dec_\"", dn.DecisionID)
		}
		if !dn.Kind.Valid() {
			return nil, fmt.Errorf("decision node %q has invalid kind %q", dn.DecisionID, dn.Kind)
		}
		if strings.TrimSpace(dn.RequiredOption) == "" {
			return nil, fmt.Errorf("decision node %q must declare non-empty required_option", dn.DecisionID)
		}
		if !dn.ZoneVisibility.Valid() {
			return nil, fmt.Errorf("decision node %q has invalid zone_visibility %q", dn.DecisionID, dn.ZoneVisibility)
		}
		if _, dup := decisionIndex[dn.DecisionID]; dup {
			return nil, fmt.Errorf("duplicate decision_id %q in pact.decisions", dn.DecisionID)
		}
		decisionIndex[dn.DecisionID] = dn
	}

	hasContractRetireNode := false
	for _, dn := range p.Decisions {
		if dn.Kind == caseflow.KindContractRetire {
			hasContractRetireNode = true
			break
		}
	}
	isBreakingRetire := strings.EqualFold(strings.TrimSpace(p.OutcomeForecast.Compatibility), "breaking_retire")
	if isBreakingRetire && !hasContractRetireNode {
		return nil, ErrRetireRequiresDecision
	}
	if (isBreakingRetire || hasContractRetireNode) && len(p.PrerequisiteCases) == 0 {
		return nil, ErrRetireRequiresPhaseBCase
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
		if !t.Mode.Valid() {
			return nil, fmt.Errorf("%w: task %q mode %q", ErrInvalidTaskMode, t.TaskID, t.Mode)
		}
		seat, ok := seats[t.Seat]
		if !ok {
			return nil, fmt.Errorf("task %q references unknown seat %q", t.TaskID, t.Seat)
		}
		if seat.Zone != t.Zone {
			return nil, fmt.Errorf("task %q zone %q does not match seat %q zone %q", t.TaskID, t.Zone, seat.SeatID, seat.Zone)
		}
		taskCaps, capErr := t.EffectiveRequiredCapabilities()
		if capErr != nil {
			return nil, fmt.Errorf("task %q: %w", t.TaskID, capErr)
		}
		if spec, ok := archetype.Lookup(seat.ArchetypeID); ok {
			if !spec.Legacy {
				if t.Zone == zone.Secure && t.Mode == ModeCellExecute && !slices.Contains(seat.ToolPresets, archetype.PresetCellWrite) {
					return nil, fmt.Errorf("%w: task %q requires workspace write access unavailable to seat %q (%s)", ErrSeatCapabilityMismatch, t.TaskID, seat.SeatID, spec.ID)
				}
				seatCaps := seat.EffectiveRequiredCapabilities()
				for _, rc := range taskCaps {
					if !slices.Contains(seatCaps, rc) {
						return nil, fmt.Errorf("%w: task %q requires capability %q not enabled on seat %q", ErrSeatCapabilityMismatch, t.TaskID, rc, seat.SeatID)
					}
				}
			} else if len(t.RequiredCapabilities) > 0 || len(t.ImageInputs) > 0 {
				seatCaps := seat.EffectiveRequiredCapabilities()
				explicitCaps, _ := archetype.NormalizeCapabilities(t.RequiredCapabilities)
				if len(t.ImageInputs) > 0 && !slices.Contains(explicitCaps, archetype.CapVisionInput) {
					explicitCaps = append(explicitCaps, archetype.CapVisionInput)
				}
				for _, rc := range explicitCaps {
					if !slices.Contains(seatCaps, rc) {
						return nil, fmt.Errorf("%w: task %q requires capability %q not enabled on seat %q", ErrSeatCapabilityMismatch, t.TaskID, rc, seat.SeatID)
					}
				}
			}
		}
		if sid := strings.TrimSpace(t.SessionID); sid != "" && !isValidTaskSessionID(sid) {
			return nil, fmt.Errorf("task %q has invalid session_id %q", t.TaskID, t.SessionID)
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
		if t.VerifyQuorum < 0 || t.VerifyQuorum > 2 {
			return nil, fmt.Errorf("%w: task %q verify_quorum=%d", ErrInvalidVerifyQuorum, t.TaskID, t.VerifyQuorum)
		}
		if t.FanOut < 0 || t.FanOut > 3 {
			return nil, fmt.Errorf("%w: task %q fan_out=%d", ErrInvalidFanOut, t.TaskID, t.FanOut)
		}
		if t.FanOut > 1 && strings.TrimSpace(t.WinnerMetric) == "" {
			return nil, fmt.Errorf("%w: task %q", ErrFanOutRequiresMetric, t.TaskID)
		}
		if len(t.VerifyCmds) == 0 {
			return nil, fmt.Errorf("task %q must declare at least one verify_cmd", t.TaskID)
		}
		if strings.TrimSpace(t.WinnerMetric) != "" {
			ms, mErr := ParseWinnerMetricSpec(t.WinnerMetric)
			if mErr != nil {
				return nil, fmt.Errorf("task %q: %w", t.TaskID, mErr)
			}
			switch ms.Source {
			case MetricSourceRunner:
				if ms.Selector != "" {
					foundRunner := false
					for _, vc := range t.VerifyCmds {
						if vc.RunnerID == ms.Selector {
							foundRunner = true
							break
						}
					}
					if !foundRunner {
						return nil, fmt.Errorf("%w: task %q winner_metric references undeclared runner %q", ErrInvalidWinnerMetric, t.TaskID, ms.Selector)
					}
				}
			case MetricSourceLocalOutput:
				if len(t.LocalOutputs) == 0 || (ms.Selector != "" && !slices.Contains(t.LocalOutputs, ms.Selector)) {
					return nil, fmt.Errorf("%w: task %q winner_metric local_output %q not in local_outputs", ErrInvalidWinnerMetric, t.TaskID, ms.Selector)
				}
			case MetricSourceArtifact:
				if len(t.PublishArtifacts) == 0 || (ms.Selector != "" && !slices.Contains(t.PublishArtifacts, ms.Selector)) {
					return nil, fmt.Errorf("%w: task %q winner_metric artifact %q not in publish_artifacts", ErrInvalidWinnerMetric, t.TaskID, ms.Selector)
				}
			}
		}
		for _, vc := range t.VerifyCmds {
			if !allowedRunners[vc.RunnerID] {
				return nil, fmt.Errorf("%w: task %q runner %q", ErrDisallowedRunner, t.TaskID, vc.RunnerID)
			}
			if !isSafeRelCwd(vc.Cwd) {
				return nil, fmt.Errorf("%w: task %q cwd %q", ErrUnsafeVerifyCwd, t.TaskID, vc.Cwd)
			}
			if err := validateSlotArgs(vc.Args, t); err != nil {
				return nil, fmt.Errorf("task %q runner %q: %w", t.TaskID, vc.RunnerID, err)
			}
		}
		allLocalPaths := append(slices.Clone(t.LocalInputs), t.ImageInputs...)
		allLocalPaths = append(allLocalPaths, t.LocalOutputs...)
		for _, locPath := range allLocalPaths {
			cleanLoc := strings.TrimSpace(locPath)
			if cleanLoc == "" || !isSafeRelCwd(cleanLoc) {
				return nil, fmt.Errorf("%w: task %q local path %q", ErrUnsafeVerifyCwd, t.TaskID, locPath)
			}
			if !t.AllowProtectedPaths && isProtectedTaskRelPath(cleanLoc) {
				return nil, fmt.Errorf("task %q local path %q targets a protected harness/git path", t.TaskID, locPath)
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

	// Validate dependency edges (task:<id> or bare <id> for tasks, decision:<id> for declared decisions)
	// and compute topological order via Kahn's algorithm preserving declaration order.
	inDegree := make(map[string]int, len(p.Tasks))
	dependents := make(map[string][]string, len(p.Tasks))
	for _, t := range p.Tasks {
		inDegree[t.TaskID] = 0
	}
	for _, t := range p.Tasks {
		for _, dep := range t.DependsOn {
			if decID, ok := strings.CutPrefix(dep, "decision:"); ok {
				if _, exists := decisionIndex[decID]; !exists {
					return nil, fmt.Errorf("%w: task %q references %q", ErrUndeclaredDecision, t.TaskID, dep)
				}
				continue
			}
			depTaskID := strings.TrimPrefix(dep, "task:")
			depTask, ok := taskIndex[depTaskID]
			if !ok {
				return nil, fmt.Errorf("task %q depends on unknown task %q", t.TaskID, dep)
			}
			if depTask.Zone == zone.Secure && t.Zone == zone.Open {
				return nil, fmt.Errorf("open task %q cannot depend directly on secure task %q; depend on decision:<decision_id>", t.TaskID, depTaskID)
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

	// Evaluate taint propagation in topological order across hub_inputs and local_inputs (docs/CONTRACTS.md §2):
	// is_tainted = (external_sourced || has_tainted_input) && untainted_via == null
	dynamicTaintedHub := make(map[string]bool, len(taintedArtifacts))
	for k, v := range taintedArtifacts {
		if v {
			dynamicTaintedHub[k] = true
		}
	}
	taintedLocal := make(map[string]bool)

	for _, tid := range order {
		t := taskIndex[tid]
		hasTaintedInput := false
		for _, inURI := range t.HubInputs {
			if dynamicTaintedHub[inURI] {
				hasTaintedInput = true
				break
			}
		}
		if !hasTaintedInput {
			for _, loc := range append(slices.Clone(t.LocalInputs), t.ImageInputs...) {
				if taintedLocal[loc] {
					hasTaintedInput = true
					break
				}
			}
		}

		if t.Zone == zone.Secure && t.Mode == ModeCellExecute && hasTaintedInput {
			return nil, fmt.Errorf("%w: task %q", ErrTaintedWriteTask, t.TaskID)
		}

		var untaintedVia string
		if t.Mode == ModeConsultExtractOnly && hasRunner(t, "nerv-check-strict-extract") {
			untaintedVia = zone.UntaintStrictExtractPrefix + "planned_" + t.TaskID
		}
		outputTainted := zone.IsTainted(t.Zone == zone.Open, hasTaintedInput, untaintedVia)
		if outputTainted {
			for _, locOut := range t.LocalOutputs {
				taintedLocal[locOut] = true
			}
			for _, pubOut := range t.PublishArtifacts {
				dynamicTaintedHub[pubOut] = true
			}
		}
	}

	return order, nil
}

// ProjectForOpenTask builds a zone-safe projection for an open-zone task, stripping all secure
// task definitions, blast_radius entries, and secure-only decision nodes (docs/CONTRACTS.md §6.2).
func ProjectForOpenTask(p Pact, taskID string) (ProjectedTaskSpec, error) {
	digest, err := ComputeSHA256(p)
	if err != nil {
		return ProjectedTaskSpec{}, err
	}
	decMap := make(map[string]DecisionNode, len(p.Decisions))
	for _, dn := range p.Decisions {
		decMap[dn.DecisionID] = dn
	}

	for _, t := range p.Tasks {
		if t.TaskID != taskID {
			continue
		}
		if t.Zone != zone.Open {
			return ProjectedTaskSpec{}, fmt.Errorf("task %q is in zone %q, not open", taskID, t.Zone)
		}
		projDecisions := make([]DecisionNode, 0, len(t.DependsOn))
		for _, d := range t.DependsOn {
			if decID, ok := strings.CutPrefix(d, "decision:"); ok {
				if dn, exists := decMap[decID]; exists && dn.ZoneVisibility == zone.Open {
					projDecisions = append(projDecisions, dn)
				}
			}
		}
		return ProjectedTaskSpec{
			SchemaVersion:    p.SchemaVersion,
			PactID:           p.PactID,
			PactSHA256:       digest,
			Revision:         p.Revision,
			CaseID:           p.CaseID,
			ProjectedForZone: zone.Open,
			Decisions:        projDecisions,
			Task:             t,
		}, nil
	}
	return ProjectedTaskSpec{}, fmt.Errorf("task %q not found in pact %q", taskID, p.PactID)
}

// EffectiveRequiredCapabilities computes the full set of runtime/model capabilities required by t.
func (t Task) EffectiveRequiredCapabilities() ([]archetype.Capability, error) {
	normExplicit, err := archetype.NormalizeCapabilities(t.RequiredCapabilities)
	if err != nil {
		return nil, err
	}
	for _, c := range normExplicit {
		if !c.AllowedInZone(t.Zone) {
			return nil, fmt.Errorf("%w: capability %q is forbidden in zone %s", archetype.ErrTemplateZoneIncompatible, c, t.Zone)
		}
	}
	var merged []archetype.Capability
	if t.Zone == zone.Secure {
		merged = append(merged, archetype.CapRepoRead)
		if t.Mode == ModeCellExecute {
			merged = append(merged, archetype.CapCellWrite)
		}
	} else if t.Zone == zone.Open {
		merged = append(merged, archetype.CapWebEgress)
	}
	if len(t.ImageInputs) > 0 {
		merged = append(merged, archetype.CapVisionInput)
	}
	merged = append(merged, normExplicit...)
	return archetype.NormalizeCapabilities(merged)
}

func hasRunner(t Task, runnerID string) bool {
	for _, vc := range t.VerifyCmds {
		if vc.RunnerID == runnerID {
			return true
		}
	}
	return false
}

func validateSlotArgs(args map[string]any, t Task) error {
	for k, raw := range args {
		s, ok := raw.(string)
		if !ok || !strings.HasPrefix(s, "$slot:") {
			continue
		}
		expr := strings.TrimPrefix(s, "$slot:")
		if idxStr, ok := strings.CutPrefix(expr, "local_output["); ok && strings.HasSuffix(idxStr, "]") {
			idx, err := strconv.Atoi(strings.TrimSuffix(idxStr, "]"))
			if err != nil || idx < 0 || idx >= len(t.LocalOutputs) {
				return fmt.Errorf("%w: arg %q=%q (local_outputs len=%d)", ErrInvalidSlotRef, k, s, len(t.LocalOutputs))
			}
			continue
		}
		if idxStr, ok := strings.CutPrefix(expr, "publish_artifact["); ok && strings.HasSuffix(idxStr, "]") {
			idx, err := strconv.Atoi(strings.TrimSuffix(idxStr, "]"))
			if err != nil || idx < 0 || idx >= len(t.PublishArtifacts) {
				return fmt.Errorf("%w: arg %q=%q (publish_artifacts len=%d)", ErrInvalidSlotRef, k, s, len(t.PublishArtifacts))
			}
			continue
		}
		return fmt.Errorf("%w: arg %q=%q", ErrInvalidSlotRef, k, s)
	}
	return nil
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

func isProtectedTaskRelPath(rel string) bool {
	slash := filepath.ToSlash(filepath.Clean(rel))
	parts := strings.Split(slash, "/")
	for _, seg := range parts {
		switch strings.ToLower(strings.TrimSpace(seg)) {
		case ".git", ".github", ".gitmodules", ".gitattributes", ".gitconfig",
			".claude", ".codex", ".gemini", ".opencode", ".agents", ".cursor", ".vscode", ".nerv",
			"agents.md", "claude.md", "gemini.md", "opencode.json", "opencode.jsonc", "nerv.toml":
			return true
		}
	}
	return false
}
