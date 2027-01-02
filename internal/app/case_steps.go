package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// CaseStepStatus declares the canonical lifecycle state of a CaseStep / Todo item.
type CaseStepStatus string

const (
	CaseStepPending    CaseStepStatus = "pending"
	CaseStepInProgress CaseStepStatus = "in_progress"
	CaseStepDone       CaseStepStatus = "done"
	CaseStepSkipped    CaseStepStatus = "skipped"
	CaseStepFailed     CaseStepStatus = "failed"
)

// Valid reports whether s is a recognized CaseStepStatus enum value.
func (s CaseStepStatus) Valid() bool {
	switch s {
	case CaseStepPending, CaseStepInProgress, CaseStepDone, CaseStepSkipped, CaseStepFailed:
		return true
	default:
		return false
	}
}

// IsTerminal reports whether the step no longer blocks completion (done or skipped).
func (s CaseStepStatus) IsTerminal() bool {
	return s == CaseStepDone || s == CaseStepSkipped
}

// CaseStep represents one dynamic, mutable progress step on a Case — either extracted live from the assigned
// agent's Todo tool calls / checklist output (`magi` todos.changed/todowrite, `agy` update_steps, `claude` TodoWrite,
// `codex` update_plan/todo_list, `opencode` todowrite, or Markdown task lists) or updated directly via API.
type CaseStep struct {
	OwnerGeneration  uint64 `json:"owner_generation,omitempty"`
	verifiedNow      bool   // set only by the solver after recording the runner result
	Phase            string `json:"phase,omitempty"`
	VerificationKind string `json:"verification_kind,omitempty"`

	RemovedAt       string         `json:"removed_at,omitempty"`
	ParentStepID    string         `json:"parent_step_id,omitempty"`
	Todos           []CaseStep     `json:"todos,omitempty"`
	StepID          string         `json:"step_id"`
	Title           string         `json:"title"`
	Status          CaseStepStatus `json:"status"`
	AssignedSeat    string         `json:"assigned_seat,omitempty"`
	AssignedSession string         `json:"assigned_session,omitempty"`
	Completion      string         `json:"completion,omitempty"`
	Detail          string         `json:"detail,omitempty"`
	UpdatedAt       string         `json:"updated_at,omitempty"`
}

var (
	stepCompletionKinds = []string{"report", "change", "go-test", "change+go-test"}
	todoOrdinalRe       = regexp.MustCompile(`^[0-9]+[.)](?:[[:space:]]*([^0-9[:space:]].*)|[[:space:]]+(.+)|$)`)
	mdChecklistLineRe   = regexp.MustCompile(`^\s*(?:[-*+]|\d+[.)])\s+\[([ xX\-~>!])\]\s+(.+?)\s*$`)
	stepSeatAtRe        = regexp.MustCompile(`^@([A-Za-z0-9][A-Za-z0-9._-]{0,63})(?:\s*[:\-]\s*|\s+)(.+)$`)
	stepSeatBracketRe   = regexp.MustCompile(`^\[([A-Za-z0-9][A-Za-z0-9._-]{0,63})\]\s+(.+)$`)
)

func extractSeatTagFromStepTitle(raw string) (string, string) {
	trimmed := strings.TrimSpace(raw)
	if m := stepSeatAtRe.FindStringSubmatch(trimmed); len(m) == 3 {
		return strings.TrimSpace(m[1]), strings.TrimSpace(m[2])
	}
	if m := stepSeatBracketRe.FindStringSubmatch(trimmed); len(m) == 3 && !slices.Contains(stepCompletionKinds, m[1]) {
		return strings.TrimSpace(m[1]), strings.TrimSpace(m[2])
	}
	return "", trimmed
}

// NormalizeCaseStepStatus maps harness-specific Todo status strings onto NERV's 5 canonical step states.
func NormalizeCaseStepStatus(raw string) CaseStepStatus {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "done", "completed", "complete", "passed", "verified", "success":
		return CaseStepDone
	case "in_progress", "in-progress", "running", "active", "working", "doing", "started":
		return CaseStepInProgress
	case "skipped", "cancelled", "canceled", "omitted":
		return CaseStepSkipped
	case "failed", "error", "blocked":
		return CaseStepFailed
	default:
		return CaseStepPending
	}
}

// Skipped steps have been removed from the required work.
func unfinishedTodoReason(steps []CaseStep) string {
	var remaining []string
	var collect func([]CaseStep)
	collect = func(items []CaseStep) {
		for _, step := range items {
			if !step.Status.IsTerminal() {
				remaining = append(remaining, firstNonEmptyString(step.Title, step.StepID, "제목 없는 항목"))
			}
			collect(step.Todos)
		}
	}
	collect(steps)
	if len(remaining) == 0 {
		return ""
	}
	return "미완료 투두: " + strings.Join(remaining, ", ")
}

func normalizeCaseStepsSlice(in []CaseStep, nowISO string) []CaseStep {
	if len(in) == 0 {
		return nil
	}
	if nowISO == "" {
		nowISO = time.Now().UTC().Format(time.RFC3339)
	}
	out := make([]CaseStep, 0, len(in))
	for _, st := range in {
		rawTitle := st.Title
		assignedSeat := strings.TrimSpace(st.AssignedSeat)
		if parsedSeat, cleaned := extractSeatTagFromStepTitle(rawTitle); parsedSeat != "" {
			if assignedSeat == "" {
				assignedSeat = parsedSeat
			}
			rawTitle = cleaned
		}
		completion := st.Completion
		rawTitle = strings.TrimSpace(rawTitle)
		if strings.HasPrefix(rawTitle, "[test:") || strings.HasPrefix(rawTitle, "[change+test:") {
			kind, rest, ok := strings.Cut(rawTitle[1:], "]")
			if !ok || strings.TrimSpace(rest) == "" || completion != "" && completion != kind {
				completion = "invalid-test-condition"
			} else {
				completion, rawTitle = kind, strings.TrimSpace(rest)
			}
		} else {
			for _, kind := range stepCompletionKinds {
				if rest, ok := strings.CutPrefix(rawTitle, "["+kind+"] "); ok {
					if completion != "" && completion != kind {
						completion = "invalid-completion-condition"
					} else {
						completion, rawTitle = kind, rest
					}
					break
				}
			}
		}
		title := compactOneLineTitle(rawTitle, 120)
		if title == "" {
			continue
		}
		id := strings.TrimSpace(st.StepID)
		if id == "" || !validSessionIDPattern.MatchString(id) {
			id = ""
		}
		upd := strings.TrimSpace(st.UpdatedAt)
		if upd == "" {
			upd = nowISO
		}
		out = append(out, CaseStep{
			verifiedNow:      st.verifiedNow,
			Todos:            slices.Clone(st.Todos),
			Phase:            st.Phase,
			VerificationKind: st.VerificationKind,
			StepID:           id,
			Title:            title,
			Status:           NormalizeCaseStepStatus(string(st.Status)),
			AssignedSeat:     assignedSeat,
			AssignedSession:  strings.TrimSpace(st.AssignedSession),
			Completion:       completion,
			Detail:           compactOneLineTitle(st.Detail, 160),
			UpdatedAt:        upd,
		})
	}
	return out
}

func parseStepListFromAnySlice(arr []any) []CaseStep {
	if len(arr) == 0 {
		return nil
	}
	out := make([]CaseStep, 0, len(arr))
	hasExplicitStringStatus := false
	hasDone := false
	hasInProgress := false
	for _, elem := range arr {
		m, ok := elem.(map[string]any)
		if !ok {
			continue
		}
		title := ""
		for _, k := range []string{"title", "content", "step", "text", "description", "label"} {
			if s, isStr := m[k].(string); isStr && strings.TrimSpace(s) != "" {
				title = strings.TrimSpace(s)
				break
			}
		}
		if title == "" {
			continue
		}
		status := CaseStepPending
		if s, isStr := m["status"].(string); isStr && strings.TrimSpace(s) != "" {
			hasExplicitStringStatus = true
			status = NormalizeCaseStepStatus(s)
		} else if done, isBool := m["completed"].(bool); isBool {
			if done {
				status = CaseStepDone
			}
		} else if done, isBool := m["done"].(bool); isBool {
			if done {
				status = CaseStepDone
			}
		}
		if status == CaseStepDone {
			hasDone = true
		} else if status == CaseStepInProgress {
			hasInProgress = true
		}
		stepID := ""
		if rawID, isStr := m["id"].(string); isStr && validSessionIDPattern.MatchString(strings.TrimSpace(rawID)) {
			stepID = strings.TrimSpace(rawID)
		}
		assignedSeat := ""
		for _, k := range []string{"assigned_seat", "seat", "owner", "agent"} {
			if s, isStr := m[k].(string); isStr && strings.TrimSpace(s) != "" {
				assignedSeat = strings.TrimSpace(s)
				break
			}
		}
		if parsedSeat, cleaned := extractSeatTagFromStepTitle(title); parsedSeat != "" {
			if assignedSeat == "" {
				assignedSeat = parsedSeat
			}
			title = cleaned
		}
		completion, _ := m["completion"].(string)
		out = append(out, CaseStep{
			Completion:   completion,
			StepID:       stepID,
			Title:        compactOneLineTitle(title, 120),
			Status:       status,
			AssignedSeat: assignedSeat,
		})
	}
	if len(out) == 0 {
		return nil
	}
	if !hasExplicitStringStatus && hasDone && !hasInProgress {
		for i := range out {
			if out[i].Status == "pending" {
				out[i].Status = "in_progress"
				break
			}
		}
	}
	return out
}

func extractTodoStepsFromJSONMap(m map[string]any, depth int) []CaseStep {
	if m == nil || depth > 6 {
		return nil
	}
	for _, listKey := range []string{"todos", "steps", "plan"} {
		if arr, ok := m[listKey].([]any); ok {
			if len(arr) == 0 {
				return []CaseStep{}
			}
			if parsed := parseStepListFromAnySlice(arr); len(parsed) > 0 {
				return parsed
			}
		}
	}
	if tp, _ := m["type"].(string); tp == "todo_list" {
		if arr, ok := m["items"].([]any); ok {
			if len(arr) == 0 {
				return []CaseStep{}
			}
			if parsed := parseStepListFromAnySlice(arr); len(parsed) > 0 {
				return parsed
			}
		}
	}
	var latest []CaseStep
	for _, nestKey := range []string{"data", "input", "arguments", "args", "params", "item", "part", "payload", "tool_input", "message", "content", "result", "tool_call"} {
		val, exists := m[nestKey]
		if !exists || val == nil {
			continue
		}
		switch sub := val.(type) {
		case map[string]any:
			if cand := extractTodoStepsFromJSONMap(sub, depth+1); cand != nil {
				latest = cand
			}
		case string:
			trimmed := strings.TrimSpace(sub)
			if strings.HasPrefix(trimmed, "{") {
				var decoded map[string]any
				if json.Unmarshal([]byte(trimmed), &decoded) == nil {
					if cand := extractTodoStepsFromJSONMap(decoded, depth+1); cand != nil {
						latest = cand
					}
				}
			}
		case []any:
			for _, elem := range sub {
				if subMap, ok := elem.(map[string]any); ok {
					if cand := extractTodoStepsFromJSONMap(subMap, depth+1); cand != nil {
						latest = cand
					}
				}
			}
		}
	}
	return latest
}

// ExtractAgentTodoSteps extracts the latest structured Todo / step plan from raw harness JSONL events
// (`magi` todos.changed/todowrite, `agy` update_steps, `claude` TodoWrite, `codex` update_plan/todo_list,
// `opencode` todowrite) or falls back to Markdown task checklists (`- [ ]` / `- [x]`) in prose output.
func ExtractAgentTodoSteps(raw string) []CaseStep {
	steps, _ := extractTodoUpdate(raw)
	return steps
}

// todoTitleKey treats Markdown list numbering as presentation. A numeric
// version such as 2.0 remains part of the task name.
func todoTitleKey(title string) string {
	title = strings.Join(strings.Fields(title), " ")
	if match := todoOrdinalRe.FindStringSubmatch(title); match != nil {
		return match[1] + match[2]
	}
	return title
}

// Structured plans are snapshots. A prose checklist may report only the items that changed.
func extractTodoUpdate(raw string) ([]CaseStep, bool) {
	if strings.TrimSpace(raw) == "" {
		return nil, false
	}
	var latestStructured []CaseStep
	lines := strings.Split(raw, "\n")
	afterSnapshot := 0
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "{") {
			continue
		}
		var obj map[string]any
		if json.Unmarshal([]byte(trimmed), &obj) == nil {
			if cand := extractTodoStepsFromJSONMap(obj, 0); cand != nil {
				latestStructured = cand
				afterSnapshot = i + 1
			}
		}
	}
	var mdSteps []CaseStep
	indexByTitle := make(map[string]int)
	for _, line := range lines[afterSnapshot:] {
		m := mdChecklistLineRe.FindStringSubmatch(line)
		if len(m) != 3 {
			continue
		}
		mark := m[1]
		title := strings.TrimSpace(m[2])
		key := todoTitleKey(title)
		if key == "" {
			continue
		}
		st := CaseStepPending
		switch mark {
		case "x", "X":
			st = CaseStepDone
		case "-", "~", ">":
			st = CaseStepInProgress
		case "!":
			st = CaseStepFailed
		}
		if idx, exists := indexByTitle[key]; exists {
			mdSteps[idx].Status = st
			continue
		}
		indexByTitle[key] = len(mdSteps)
		mdSteps = append(mdSteps, CaseStep{

			Title:  title,
			Status: st,
		})
	}
	if latestStructured != nil {
		steps := normalizeCaseStepsSlice(latestStructured, "")
		if len(mdSteps) > 0 {
			steps = mergeTodoUpdate(steps, normalizeCaseStepsSlice(mdSteps, ""), false)
		}
		return steps, true
	}
	if len(mdSteps) > 0 {
		return normalizeCaseStepsSlice(mdSteps, ""), false
	}
	return nil, false
}

func (s *Service) caseStepsFilePath(z zone.Zone, caseID string) string {
	return filepath.Join(s.stateRoot, "case-steps", string(z), sanitizeSeatFilename(caseID)+".json")
}

func caseStepsEqual(a, b []CaseStep) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Phase != b[i].Phase || a[i].VerificationKind != b[i].VerificationKind || !caseStepsEqual(a[i].Todos, b[i].Todos) || a[i].StepID != b[i].StepID || a[i].Completion != b[i].Completion || a[i].AssignedSession != b[i].AssignedSession || a[i].Title != b[i].Title || a[i].Status != b[i].Status || a[i].AssignedSeat != b[i].AssignedSeat || a[i].Detail != b[i].Detail {
			return false
		}
	}
	return true
}

// ListCaseSteps returns the current dynamic Todo steps recorded for `caseID`, enforcing strict Zone isolation.
func (s *Service) ListCaseSteps(caseID string, readerZone, caseZone zone.Zone) []CaseStep {
	active, _ := s.CaseStepPlan(caseID, readerZone, caseZone)
	return active
}

// CaseStepPlan reads the current plan and its withdrawn steps from one revision.
func (s *Service) CaseStepPlan(caseID string, readerZone, caseZone zone.Zone) ([]CaseStep, []CaseStep) {
	id := strings.TrimSpace(caseID)
	if id == "" || !caseZone.Valid() || !readerZone.Valid() || !zone.CanFlowDirect(caseZone, readerZone) {
		return nil, nil
	}
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()
	rows, _ := s.readStepRows(id, caseZone)
	return splitStepRows(rows)
}

func (s *Service) readStepRows(id string, z zone.Zone) ([]CaseStep, error) {
	if s.stateRoot == "" {
		return s.memCaseSteps[string(z)+"/"+id], nil
	}
	raw, err := os.ReadFile(s.caseStepsFilePath(z, id))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rows []CaseStep
	err = json.Unmarshal(raw, &rows)
	return rows, err
}

func splitStepRows(rows []CaseStep) (active, history []CaseStep) {
	for _, step := range rows {
		step.Todos = slices.Clone(step.Todos)
		if step.RemovedAt != "" {
			history = append(history, step)
		} else {
			active = append(active, step)
		}
	}
	return
}

// An explicit ID owns its identity even after a rename. For ID-less harnesses,
// consume matching previous titles once, in order, and mint IDs for new work.
func identifySteps(prev, next []CaseStep) error {
	used := map[string]bool{}
	for _, step := range next {
		if step.StepID == "" {
			continue
		}
		if used[step.StepID] {
			return fmt.Errorf("duplicate Todo ID %q", step.StepID)
		}
		used[step.StepID] = true
	}
	for i := range next {
		if next[i].StepID != "" {
			continue
		}
		for _, old := range prev {
			if old.StepID != "" && !used[old.StepID] && todoTitleKey(old.Title) == todoTitleKey(next[i].Title) {
				next[i].StepID = old.StepID
				break
			}
		}
		if next[i].StepID == "" {
			next[i].StepID = "todo_" + rand.Text()
		}
		used[next[i].StepID] = true
	}
	return nil
}

func withdrawnSteps(prev, next []CaseStep, parent, now string) []CaseStep {
	var removed []CaseStep
	for _, old := range prev {
		i := slices.IndexFunc(next, func(step CaseStep) bool { return step.StepID == old.StepID })
		if i < 0 {
			old.RemovedAt, old.ParentStepID = now, parent
			removed = append(removed, old)
		} else if parent == "" {
			removed = append(removed, withdrawnSteps(old.Todos, next[i].Todos, old.StepID, now)...)
		}
	}
	return removed
}

// SaveCaseSteps validates and atomically persists dynamic steps for `caseID` in `caseZone`.
func (s *Service) SaveCaseSteps(caseID string, caseZone zone.Zone, steps []CaseStep) ([]CaseStep, error) {
	return s.editCaseSteps(caseID, caseZone, func(_ []CaseStep) []CaseStep { return steps })
}

func (s *Service) editCaseSteps(caseID string, caseZone zone.Zone, change func([]CaseStep) []CaseStep) ([]CaseStep, error) {
	return s.commitStepEdit(caseID, caseZone, change, nil)
}

func (s *Service) commitStepEdit(caseID string, caseZone zone.Zone, change func([]CaseStep) []CaseStep, committed func()) ([]CaseStep, error) {
	cleanID := strings.TrimSpace(caseID)
	if cleanID == "" {
		return nil, errors.New("case_id is required")
	}
	if !caseZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	var result []CaseStep
	var changed bool
	save := func() error {
		var err error
		result, err = s.writeCaseSteps(cleanID, caseZone, change, &changed)
		if err == nil && committed != nil {
			committed()
		}
		return err
	}
	s.inquiryMu.Lock()
	var err error
	if s.stateRoot == "" {
		err = save()
	} else {
		p := s.caseStepsFilePath(caseZone, cleanID)
		if err = os.MkdirAll(filepath.Dir(p), 0700); err == nil {
			err = withExclusiveFileLock(p+".lock", save)
		}
	}
	s.inquiryMu.Unlock()
	if changed {
		s.notifyRuntimeChange(caseZone)
	}
	return result, err
}

func (s *Service) writeCaseSteps(cleanID string, caseZone zone.Zone, change func([]CaseStep) []CaseStep, changed *bool) ([]CaseStep, error) {
	rows, err := s.readStepRows(cleanID, caseZone)
	if err != nil {
		return nil, err
	}
	prev, history := splitStepRows(rows)
	editable, _ := splitStepRows(prev)
	steps := change(editable)
	nowISO := time.Now().UTC().Format(time.RFC3339)
	normalized := normalizeCaseStepsSlice(steps, nowISO)
	for i := range normalized {
		if normalized[i].Completion != "" && !validStepCondition(normalized[i].Completion) {
			return nil, fmt.Errorf("unknown completion condition %q", normalized[i].Completion)
		}
		if _, err := normalizeOptionalSessionID(normalized[i].AssignedSession); err != nil {
			return nil, err
		}
		for j, todo := range normalized[i].Todos {
			if stepRunner(todo.Completion) != "" {
				return nil, errors.New("test conditions require a top-level step")
			}
			normalized[i].Todos[j] = CaseStep{
				Title:            s.redactObservabilityText(compactOneLineTitle(todo.Title, 120)),
				Status:           NormalizeCaseStepStatus(string(todo.Status)),
				StepID:           todo.StepID,
				Phase:            todo.Phase,
				VerificationKind: todo.VerificationKind,
				Detail:           s.redactObservabilityText(compactOneLineTitle(todo.Detail, 160)),
				Completion:       todo.Completion,
				AssignedSeat:     todo.AssignedSeat,
				AssignedSession:  todo.AssignedSession,
			}
		}
		normalized[i].Title = s.redactObservabilityText(normalized[i].Title)
		normalized[i].Detail = s.redactObservabilityText(normalized[i].Detail)
	}

	if err := identifySteps(prev, normalized); err != nil {
		return nil, err
	}
	var seats map[string]archetype.Seat
	for i := range normalized {
		st := &normalized[i]
		newOwner := st.AssignedSeat != ""
		needsProof := st.Status == CaseStepDone && stepRunner(st.Completion) != "" && !st.verifiedNow
		st.verifiedNow = false
		var prior []CaseStep
		for _, old := range prev {
			if old.StepID == normalized[i].StepID {
				st.OwnerGeneration = old.OwnerGeneration
				if old.AssignedSeat != st.AssignedSeat || old.AssignedSession != st.AssignedSession {
					st.OwnerGeneration++
				}
				newOwner = newOwner && old.AssignedSeat != st.AssignedSeat
				if old.Status == CaseStepDone && old.Completion == st.Completion && old.AssignedSeat == st.AssignedSeat && old.Title == st.Title {
					needsProof = false
				}
				prior = old.Todos
				break
			}
		}
		// Validate new assignments against the registry. Retired owners on
		// historical steps must not prevent unrelated progress updates.
		if newOwner && s.store != nil {
			if seats == nil {
				seats, err = s.ListSeats(context.Background(), caseZone)
				if err != nil {
					return nil, err
				}
			}
			if seat, ok := seats[st.AssignedSeat]; !ok || seat.Zone != caseZone {
				return nil, fmt.Errorf("unknown step owner %q in zone %s", st.AssignedSeat, caseZone)
			}
		}
		if needsProof {
			return nil, errors.New("테스트 미실행: 실행 증빙 없이 단계를 완료할 수 없습니다")
		}
		if err := identifySteps(prior, normalized[i].Todos); err != nil {
			return nil, err
		}
	}
	if caseStepsEqual(prev, normalized) {
		return prev, nil
	}
	history = append(history, withdrawnSteps(prev, normalized, "", nowISO)...)
	rows = append(slices.Clone(normalized), history...)
	if s.stateRoot == "" {
		s.memCaseSteps[string(caseZone)+"/"+cleanID] = rows
		*changed = true
		return normalized, nil
	}
	p := s.caseStepsFilePath(caseZone, cleanID)
	encoded, err := json.Marshal(rows)
	if err != nil {
		return nil, err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, encoded, 0o600); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)

		return nil, err
	}

	*changed = true
	return normalized, nil
}

// CaseArchiveMeta records whether a finalized (`verified` / `closed` / `aborted`) Case has been archived
// out of the active Kanban board while remaining searchable and inspectable.
type CaseArchiveMeta struct {
	Reason           string `json:"reason,omitempty"`
	ArchivedByParent string `json:"archived_by_parent,omitempty"`
	CaseID           string `json:"case_id"`
	Archived         bool   `json:"archived"`
	ArchivedAt       string `json:"archived_at,omitempty"`
}

func (s *Service) caseArchiveFilePath(z zone.Zone, caseID string) string {
	return filepath.Join(s.stateRoot, "case-archives", string(z), sanitizeSeatFilename(caseID)+".json")
}

// GetCaseArchive returns the persisted archive metadata for `caseID`, enforcing strict Zone isolation.
func (s *Service) GetCaseArchive(caseID string, readerZone, caseZone zone.Zone) CaseArchiveMeta {
	cleanID := strings.TrimSpace(caseID)
	if cleanID == "" || !readerZone.Valid() || !caseZone.Valid() {
		return CaseArchiveMeta{}
	}
	if readerZone == zone.Open && caseZone != zone.Open {
		return CaseArchiveMeta{}
	}
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()

	memKey := string(caseZone) + "/" + cleanID
	if s.stateRoot == "" {
		return s.memCaseArchives[memKey]
	}
	if s.caseArchiveLoaded != nil && s.caseArchiveLoaded[memKey] {
		return s.memCaseArchives[memKey]
	}
	var meta CaseArchiveMeta
	if raw, err := os.ReadFile(s.caseArchiveFilePath(caseZone, cleanID)); err == nil {
		if json.Unmarshal(raw, &meta) != nil {
			meta = CaseArchiveMeta{}
		}
	}
	if s.caseArchiveLoaded == nil {
		s.caseArchiveLoaded = make(map[string]bool)
	}
	if s.memCaseArchives == nil {
		s.memCaseArchives = make(map[string]CaseArchiveMeta)
	}
	s.caseArchiveLoaded[memKey] = true
	if meta.Archived {
		s.memCaseArchives[memKey] = meta
	} else {
		delete(s.memCaseArchives, memKey)
	}
	return meta
}

const stalledRunRecoveryReason = "recovered stranded cell_running case after server restart"

// CanArchiveCase allows archiving finalized/interrupted cases, idle (no active run)
// verification cases (regardless of seat assignment), idle coordinating cases, and
// idle unassigned at-risk cases.
func CanArchiveCase(c *caseflow.Case, hasActiveRun bool) bool {
	if c == nil || hasActiveRun {
		return false
	}
	if c.Aborted || c.Interrupted || c.State == caseflow.Verified || c.State == caseflow.Closed {
		return true
	}
	if c.VerificationTarget != nil || c.RemoteHandoff != nil {
		return true
	}
	if c.State == caseflow.Coordinating {
		return true
	}
	return c.State == caseflow.AtRisk && strings.TrimSpace(c.AssignedSeat) == ""
}

// SetCaseArchived changes the reversible archive flag without changing the case ledger.
func (s *Service) SetCaseArchived(ctx context.Context, caseID string, archived bool) (CaseArchiveMeta, error) {
	s.archiveMu.Lock()
	defer s.archiveMu.Unlock()
	cleanID := strings.TrimSpace(caseID)
	if cleanID == "" {
		return CaseArchiveMeta{}, errors.New("case_id is required")
	}
	c, err := s.LoadCase(ctx, cleanID)
	if err != nil || c == nil {
		return CaseArchiveMeta{}, errors.New("case not found")
	}
	if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
		return CaseArchiveMeta{}, err
	}
	if err := s.validateCaseArchive(ctx, c, archived); err != nil {
		return CaseArchiveMeta{}, err
	}
	meta, err := s.persistCaseArchive(c, archived)
	if err != nil {
		return meta, err
	}
	err = errors.Join(s.cascadeArchiveForCase(ctx, c.ID, c.Zone, archived), s.syncPeerArchivesLocked(ctx, c.ID))
	if archived {
		if pruner, ok := s.cells.(interface {
			PruneCaseWorkBranches(context.Context, string) error
		}); ok {
			if pErr := pruner.PruneCaseWorkBranches(ctx, c.ID); pErr != nil {
				log.Printf("warn: prune work branches for archived case %s: %v", c.ID, pErr)
			}
		}
	}
	s.notifyRuntimeChange(c.Zone)
	return meta, err
}

func (s *Service) validateCaseArchive(ctx context.Context, c *caseflow.Case, archived bool) error {
	if archived {
		for id := range c.Decisions {
			if !strings.HasPrefix(id, transferPrefix) {
				continue
			}
			// The release tip may have advanced since completion.
			events, err := s.store.ReadCase(ctx, c.ID, 0)
			if err != nil || s.pendingPeerReview(ctx, c, events) != "" {
				return errTransfer
			}
			break
		}
		hasRun := slices.ContainsFunc(s.ListActiveRuns(zone.Secure), func(run ActiveRunInfo) bool { return run.CaseID == c.ID })
		if !CanArchiveCase(c, hasRun) {
			return errors.New("archive requires a non-running finalized, interrupted, verification, coordinating, or at-risk case")
		}
	}
	return nil
}

func (s *Service) persistCaseArchive(c *caseflow.Case, archived bool) (CaseArchiveMeta, error) {
	return s.persistArchiveOwner(c, archived, "")
}

func (s *Service) persistArchiveOwner(c *caseflow.Case, archived bool, owner string) (CaseArchiveMeta, error) {
	meta := CaseArchiveMeta{
		ArchivedByParent: owner,
		CaseID:           c.ID,
		Archived:         archived,
	}
	return s.persistArchiveMeta(c, meta)
}

func (s *Service) persistArchiveMeta(c *caseflow.Case, meta CaseArchiveMeta) (CaseArchiveMeta, error) {
	archived := meta.Archived
	if archived {
		meta.ArchivedAt = time.Now().UTC().Format(time.RFC3339)
	}

	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()
	memKey := string(c.Zone) + "/" + c.ID
	if s.stateRoot != "" {
		if err := writeArchiveFileAtomically(s.caseArchiveFilePath(c.Zone, c.ID), archived, meta); err != nil {
			return meta, err
		}
	}
	if s.memCaseArchives == nil {
		s.memCaseArchives = make(map[string]CaseArchiveMeta)
	}
	if s.caseArchiveLoaded == nil {
		s.caseArchiveLoaded = make(map[string]bool)
	}
	s.caseArchiveLoaded[memKey] = true
	if archived {
		s.memCaseArchives[memKey] = meta
	} else {
		delete(s.memCaseArchives, memKey)
	}
	return meta, nil
}

// ArchiveCompletedCases archives all unarchived finalized (`verified` / `closed` / `aborted`) Cases in `targetZone`.
func (s *Service) ArchiveCompletedCases(ctx context.Context, targetZone zone.Zone) (int, error) {
	if targetZone == "" {
		targetZone = zone.Secure
	}
	if !targetZone.Valid() {
		return 0, zone.ErrInvalidZone
	}
	if err := s.checkZoneAllowedByTier(targetZone); err != nil {
		return 0, err
	}
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, id := range ids {
		c, lErr := s.LoadCase(ctx, id)
		if lErr != nil || c == nil || c.IsDismissedProposal() {
			continue
		}
		if targetZone == zone.Open && c.Zone != zone.Open {
			continue
		}
		finalized := c.State == caseflow.Verified || c.State == caseflow.Closed || c.Aborted
		if !finalized {
			continue
		}
		cur := s.GetCaseArchive(c.ID, targetZone, c.Zone)
		if cur.Archived {
			continue
		}
		if _, aErr := s.SetCaseArchived(ctx, c.ID, true); aErr == nil {
			count++
		}
	}
	return count, nil
}

func (s *Service) maybeExtractAndSaveCaseSteps(runID, caseID string, caseZone zone.Zone, taskID, seat, session, rawText string) {
	if strings.TrimSpace(caseID) == "" || !caseZone.Valid() || strings.TrimSpace(rawText) == "" {
		return
	}
	extracted, snapshot := extractTodoUpdate(rawText)
	if !snapshot && len(extracted) == 0 {
		return
	}
	// Preserve any explicit per-step assigned_seat values already saved on this Case.
	_, _ = s.editCaseSteps(caseID, caseZone, func(existing []CaseStep) []CaseStep {
		if s.runHasExplicitTodos(runID) {
			return existing
		}
		for i, parent := range existing {
			if parent.Status == "in_progress" && parent.StepID == taskID && parent.AssignedSeat == seat && session != "" && parent.AssignedSession == session {
				existing[i].Todos = mergeTodoUpdate(parent.Todos, extracted, snapshot)
				return existing
			}
		}
		if taskID != "" && taskID != "case_solve" && taskID != "uphill_consult" {
			rows, _ := s.readStepRows(caseID, caseZone)
			for _, st := range rows {
				if st.StepID == taskID {
					return existing
				}
			}
		}
		if len(existing) > 0 {
			byTitle := make(map[string]string, len(existing))
			for _, prev := range existing {
				// Execution owns the status of assigned steps.
				if prev.AssignedSession != "" || prev.Completion != "" {
					return existing
				}
				if prev.AssignedSeat != "" {
					byTitle[prev.Title] = prev.AssignedSeat
				}
			}
			for i := range extracted {
				if extracted[i].AssignedSeat == "" {
					if seatID, ok := byTitle[extracted[i].Title]; ok {
						extracted[i].AssignedSeat = seatID
					}
				}
			}
		}
		return mergeTodoUpdate(existing, extracted, snapshot)
	})
}

func mergeTodoUpdate(existing, extracted []CaseStep, snapshot bool) []CaseStep {
	if snapshot || len(existing) == 0 {
		return extracted
	}
	// Old stream readers persisted number-only fragments and later appended
	// the complete item. Repair the unassigned, generated entries when a
	// matching checklist arrives, retaining the first real node's identity.
	numbered := make(map[string]bool)
	updated := make(map[string]bool)
	for _, step := range extracted {
		updated[todoTitleKey(step.Title)] = true
	}
	for _, list := range [][]CaseStep{existing, extracted} {
		for _, step := range list {
			if end := strings.IndexAny(step.Title, ".)"); end >= 0 && todoTitleKey(step.Title) != "" && todoOrdinalRe.MatchString(step.Title) && updated[todoTitleKey(step.Title)] {
				numbered[step.Title[:end+1]] = true
			}
		}
	}
	index := make(map[string]int, len(existing))

	retained := make([]CaseStep, 0, len(existing))
	for _, step := range existing {
		key := todoTitleKey(step.Title)
		if strings.HasPrefix(step.StepID, "step_") && step.AssignedSeat == "" && step.AssignedSession == "" && step.Completion == "" && step.Detail == "" && len(step.Todos) == 0 {
			if key == "" && numbered[step.Title] {
				continue
			}
			if _, duplicate := index[key]; duplicate && updated[key] {
				continue
			}
		}
		index[key] = len(retained)
		retained = append(retained, step)
	}
	existing = retained

	for _, update := range extracted {
		if idx, found := index[todoTitleKey(update.Title)]; found {
			existing[idx].Status = update.Status
			continue
		}
		index[todoTitleKey(update.Title)] = len(existing)
		existing = append(existing, update)
	}
	return existing
}
