package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// CaseStep represents one dynamic, mutable progress step on a Case — either extracted live from the assigned
// agent's Todo tool calls / checklist output (`magi` todos.changed/todowrite, `agy` update_steps, `claude` TodoWrite,
// `codex` update_plan/todo_list, `opencode` todowrite, or Markdown task lists) or updated directly via API.
type CaseStep struct {
	RemovedAt       string     `json:"removed_at,omitempty"`
	ParentStepID    string     `json:"parent_step_id,omitempty"`
	Todos           []CaseStep `json:"todos,omitempty"`
	StepID          string     `json:"step_id"`
	Title           string     `json:"title"`
	Status          string     `json:"status"` // "pending" | "in_progress" | "done" | "skipped" | "failed"
	AssignedSeat    string     `json:"assigned_seat,omitempty"`
	AssignedSession string     `json:"assigned_session,omitempty"`
	Completion      string     `json:"completion,omitempty"`
	Detail          string     `json:"detail,omitempty"`
	UpdatedAt       string     `json:"updated_at,omitempty"`
}

// AutonomousSolveRequest asks the assigned Seat to solve a Case end-to-end without NERV wrapper prompts or manual Pact authoring.
type AutonomousSolveRequest struct {
	CaseID             string `json:"case_id"`
	SeatID             string `json:"seat_id,omitempty"`
	SessionID          string `json:"session_id,omitempty"`
	TargetBranch       string `json:"target_branch,omitempty"`
	Prompt             string `json:"prompt,omitempty"`
	ResetFresh         bool   `json:"reset_fresh,omitempty"`
	ConflictHeadBranch string `json:"-"`
	ConflictBaseBranch string `json:"-"`
}

// AutonomousSolveResult reports the outcome of an autonomous Case execution by its assigned Seat.
type AutonomousSolveResult struct {
	CaseID             string             `json:"case_id"`
	SeatID             string             `json:"seat_id"`
	SessionID          string             `json:"session_id"`
	Mode               string             `json:"mode"` // "execute" | "consult"
	Output             string             `json:"output"`
	MergeCommitSHA     string             `json:"merge_commit_sha,omitempty"`
	PullRequestURL     string             `json:"pull_request_url,omitempty"`
	ResultingHillState caseflow.HillState `json:"resulting_hill_state"`
	Steps              []CaseStep         `json:"steps,omitempty"`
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
func NormalizeCaseStepStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "done", "completed", "complete", "passed", "verified", "success":
		return "done"
	case "in_progress", "in-progress", "running", "active", "working", "doing", "started":
		return "in_progress"
	case "skipped", "cancelled", "canceled", "omitted":
		return "skipped"
	case "failed", "error", "blocked":
		return "failed"
	default:
		return "pending"
	}
}

// Skipped steps have been removed from the required work.
func unfinishedTodoReason(steps []CaseStep) string {
	var remaining []string
	for _, step := range steps {
		if step.Status != "done" && step.Status != "skipped" {
			remaining = append(remaining, step.Title)
		}
	}
	if len(remaining) == 0 {
		return ""
	}
	return "미완료 투두: " + strings.Join(remaining, ", ")
}

func cellHasCommittedChanges(cell port.Cell, changedThisTurn bool) bool {
	if changedThisTurn {
		return true
	}
	head := strings.TrimSpace(cell.HeadSHA)
	base := strings.TrimSpace(cell.BaseSHA)
	return head != "" && base != "" && head != base
}

const defaultSessionRolloverContextTokens = 160000

// sessionRolloverContextThreshold returns the last-step context token ceiling above which
// a brand-new case rolls over to a fresh session instead of inheriting an oversized session.
func sessionRolloverContextThreshold(seat archetype.Seat, ep *zone.EndpointProfile) int {
	modelName := strings.TrimSpace(seat.Model)
	if modelName != "" && ep != nil {
		for _, m := range ep.Models {
			if strings.EqualFold(strings.TrimSpace(m.Name), modelName) && m.ContextTokens > 0 {
				t := int(float64(m.ContextTokens) * 0.70)
				if t < 1024 {
					t = m.ContextTokens
				}
				return t
			}
		}
	}
	return defaultSessionRolloverContextTokens
}

func (s *Service) latestSessionContextTokens(ctx context.Context, seat archetype.Seat, sessionID string) int {
	all, err := s.ListSeatInquiries(ctx, seat.Zone)
	if err != nil {
		return 0
	}
	turns := all[seat.SeatID]
	latest := 0
	for _, turn := range turns {
		if turn.SessionID != sessionID || turn.CacheUsage == nil {
			continue
		}
		if turn.CacheUsage.LastInputTokens > 0 {
			latest = turn.CacheUsage.LastInputTokens
		}
	}
	return latest
}

func (s *Service) maybeRolloverOversizedCaseSession(ctx context.Context, c *caseflow.Case, seat archetype.Seat, sessionID string) (string, bool) {
	if c == nil || strings.TrimSpace(sessionID) == "" {
		return sessionID, false
	}
	// Never roll over mid-case; only guard when starting a fresh case that has no prior turns yet.
	if prior, err := s.ListCaseAgentOutputs(ctx, c.ID, c.Zone); err == nil && len(prior) > 0 {
		return sessionID, false
	}
	ep, _ := s.resolveSeatEndpoint(seat.Zone, seat.EndpointProfile)
	threshold := sessionRolloverContextThreshold(seat, ep)
	if threshold <= 0 {
		return sessionID, false
	}
	latestCtx := s.latestSessionContextTokens(ctx, seat, sessionID)
	if latestCtx < threshold {
		return sessionID, false
	}
	if wsID := strings.TrimSpace(c.WorkspaceID); wsID != "" {
		primary := workspace.SeatSessionID(wsID, seat.SeatID)
		suffix := fmt.Sprintf("r%x", time.Now().UTC().UnixNano()&0xffffffff)
		if len(primary)+1+len(suffix) <= 64 {
			return primary + "-" + suffix, true
		}
	}
	return fmt.Sprintf("session-%x", time.Now().UTC().UnixNano()), true
}

func combineTurnReports(prior, current string) string {
	p := strings.TrimSpace(prior)
	c := strings.TrimSpace(current)
	if p == "" {
		return c
	}
	if c == "" {
		return p
	}
	return p + "\n\n[후속 턴 결과]\n" + c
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
		if assignedSeat != "" && !validSessionIDPattern.MatchString(assignedSeat) {
			assignedSeat = ""
		}
		completion := st.Completion
		for _, kind := range stepCompletionKinds {
			if rest, ok := strings.CutPrefix(rawTitle, "["+kind+"] "); ok {
				completion, rawTitle = kind, rest
				break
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
			Todos:           slices.Clone(st.Todos),
			StepID:          id,
			Title:           title,
			Status:          NormalizeCaseStepStatus(st.Status),
			AssignedSeat:    assignedSeat,
			AssignedSession: strings.TrimSpace(st.AssignedSession),
			Completion:      completion,
			Detail:          compactOneLineTitle(st.Detail, 160),
			UpdatedAt:       upd,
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
		status := "pending"
		if s, isStr := m["status"].(string); isStr && strings.TrimSpace(s) != "" {
			hasExplicitStringStatus = true
			status = NormalizeCaseStepStatus(s)
		} else if done, isBool := m["completed"].(bool); isBool {
			if done {
				status = "done"
			}
		} else if done, isBool := m["done"].(bool); isBool {
			if done {
				status = "done"
			}
		}
		if status == "done" {
			hasDone = true
		} else if status == "in_progress" {
			hasInProgress = true
		}
		stepID := ""
		if rawID, isStr := m["id"].(string); isStr && validSessionIDPattern.MatchString(strings.TrimSpace(rawID)) {
			stepID = strings.TrimSpace(rawID)
		}
		assignedSeat := ""
		for _, k := range []string{"assigned_seat", "seat", "owner", "agent"} {
			if s, isStr := m[k].(string); isStr && validSessionIDPattern.MatchString(strings.TrimSpace(s)) {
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
		out = append(out, CaseStep{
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
		st := "pending"
		switch mark {
		case "x", "X":
			st = "done"
		case "-", "~", ">":
			st = "in_progress"
		case "!":
			st = "failed"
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
		if !caseStepsEqual(a[i].Todos, b[i].Todos) || a[i].StepID != b[i].StepID || a[i].Completion != b[i].Completion || a[i].AssignedSession != b[i].AssignedSession || a[i].Title != b[i].Title || a[i].Status != b[i].Status || a[i].AssignedSeat != b[i].AssignedSeat || a[i].Detail != b[i].Detail {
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
		if normalized[i].Completion != "" && !slices.Contains(stepCompletionKinds, normalized[i].Completion) {
			return nil, fmt.Errorf("unknown completion condition %q", normalized[i].Completion)
		}
		if _, err := normalizeOptionalSessionID(normalized[i].AssignedSession); err != nil {
			return nil, err
		}
		for j, todo := range normalized[i].Todos {
			normalized[i].Todos[j] = CaseStep{Title: s.redactObservabilityText(compactOneLineTitle(todo.Title, 120)), Status: NormalizeCaseStepStatus(todo.Status), StepID: todo.StepID}
		}
		normalized[i].Title = s.redactObservabilityText(normalized[i].Title)
		normalized[i].Detail = s.redactObservabilityText(normalized[i].Detail)
	}

	if err := identifySteps(prev, normalized); err != nil {
		return nil, err
	}
	for i := range normalized {
		var prior []CaseStep
		for _, old := range prev {
			if old.StepID == normalized[i].StepID {
				prior = old.Todos
				break
			}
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
	CaseID     string `json:"case_id"`
	Archived   bool   `json:"archived"`
	ArchivedAt string `json:"archived_at,omitempty"`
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
	raw, err := os.ReadFile(s.caseArchiveFilePath(caseZone, cleanID))
	if err != nil {
		return CaseArchiveMeta{}
	}
	var meta CaseArchiveMeta
	if json.Unmarshal(raw, &meta) != nil {
		return CaseArchiveMeta{}
	}
	return meta
}

const stalledRunRecoveryReason = "recovered stranded cell_running case after server restart"

// CanArchiveCase includes idle, unassigned at-risk cases in individual archiving.
func CanArchiveCase(c *caseflow.Case, hasActiveRun bool) bool {
	if c.State == caseflow.AtRisk && strings.TrimSpace(c.AssignedSeat) == "" {
		return !hasActiveRun
	}
	return c.Aborted || c.Interrupted || c.State == caseflow.Verified || c.State == caseflow.Closed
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
	if err := s.validateCaseArchive(c, archived); err != nil {
		return CaseArchiveMeta{}, err
	}
	meta, err := s.persistCaseArchive(c, archived)
	if err != nil {
		return meta, err
	}
	err = s.cascadeArchiveForCase(ctx, c.ID, c.Zone, archived)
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

func (s *Service) validateCaseArchive(c *caseflow.Case, archived bool) error {
	if archived {
		hasRun := false
		if c.State == caseflow.AtRisk && strings.TrimSpace(c.AssignedSeat) == "" {
			hasRun = slices.ContainsFunc(s.ListActiveRuns(zone.Secure), func(run ActiveRunInfo) bool { return run.CaseID == c.ID })
		}
		if !CanArchiveCase(c, hasRun) {
			return errors.New("archive requires a finalized or interrupted case, or an unassigned at-risk case with no active run")
		}
	}
	return nil
}

func (s *Service) persistCaseArchive(c *caseflow.Case, archived bool) (CaseArchiveMeta, error) {
	meta := CaseArchiveMeta{
		CaseID:   c.ID,
		Archived: archived,
	}
	if archived {
		meta.ArchivedAt = time.Now().UTC().Format(time.RFC3339)
	}

	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()
	memKey := string(c.Zone) + "/" + c.ID
	if s.stateRoot != "" {
		return meta, writeArchiveFileAtomically(s.caseArchiveFilePath(c.Zone, c.ID), archived, meta)
	}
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

// CanSeatExecuteCaseAutonomously reports whether `seat` and the currently wired runtime surface permit
// direct isolated Git worktree execution (`del.Execute`) on a Case.
func (s *Service) CanSeatExecuteCaseAutonomously(seat archetype.Seat) bool {
	if s.cells == nil || len(s.delegates) == 0 || seat.Zone != zone.Secure {
		return false
	}
	spec, ok := archetype.Lookup(seat.ArchetypeID)
	if !ok || !slices.Contains(spec.DefaultToolPresets, archetype.PresetCellWrite) {
		return false
	}
	del, hasDel := s.delegates[seat.Delegate]
	if !hasDel {
		return false
	}
	if surf, isSurf := del.(port.ExecutionSurface); isSurf && !surf.SurfaceCanExecuteWrite() {
		return false
	}
	return true
}

type sessionCellProvider interface {
	AcquireSeatWorkspace(context.Context, string, string, string, bool, func() string) (port.Cell, func(), error)
}

func (s *Service) acquireSeatCell(ctx context.Context, p sessionCellProvider, seat archetype.Seat, base string, forCase bool) (port.Cell, func(), error) {
	if seat.Folder != "" {
		return s.directSeatFolder(seat)
	}
	return p.AcquireSeatWorkspace(ctx, seat.RepoID, seat.SeatID, base, forCase, func() string { return s.PreferredSeatSessionForSeat(ctx, seat) })
}

func (s *Service) writableSessionProvider(st archetype.Seat) sessionCellProvider {
	if !s.CanSeatExecuteCaseAutonomously(st) {
		return nil
	}
	d, ok := s.delegates[st.Delegate].(interface{ SupportsResidentExecution() bool })
	if !ok || !d.SupportsResidentExecution() {
		return nil
	}
	p, _ := s.cells.(sessionCellProvider)
	return p
}

// workspaceProvider also serves read-only repository sessions. Execution permissions
// are still determined by writableSessionProvider and the selected operation.
func (s *Service) workspaceProvider(st archetype.Seat) sessionCellProvider {
	if p := s.writableSessionProvider(st); p != nil {
		return p
	}
	if st.Zone != zone.Secure {
		return nil
	}
	// Existing read-only seats with no configured start directory keep their original repository cwd.
	if st.StartDir == "" {
		return nil
	}
	for _, cells := range []port.CellProvider{s.cells, s.consultCells} {
		if p, ok := cells.(sessionCellProvider); ok {
			return p
		}
	}
	return nil
}

// SolveCaseAutonomously hands a Case directly to its assigned Seat on its sticky session without NERV prompt
// wrapper boilerplate or manual Pact JSON authoring, updating Case Todo steps dynamically as the agent works
// and integrating verified changes cleanly (or raising a Decision Inbox card only if human attention is needed).
func (s *Service) SolveCaseAutonomously(ctx context.Context, req AutonomousSolveRequest) (AutonomousSolveResult, error) {
	cleanCaseID := strings.TrimSpace(req.CaseID)
	if cleanCaseID == "" {
		return AutonomousSolveResult{}, errors.New("case_id is required")
	}
	if _, err := normalizeOptionalSessionID(req.SessionID); err != nil {
		return AutonomousSolveResult{}, err
	}
	c, err := s.LoadCase(ctx, cleanCaseID)
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
		return AutonomousSolveResult{}, err
	}
	if c.ParentCase != "" {
		return AutonomousSolveResult{}, fmt.Errorf("handoff execution is managed by case %s", c.ParentCase)
	}
	// Auto-resolve pending agent-clarify / retries-exhausted decisions when the operator explicitly starts or reassigns
	// an autonomous solve from the Case detail screen, while keeping governance decisions (declassify/deploy/pact) blocking.
	for _, d := range c.Decisions {
		if d.Resolved || !d.BlockingCase {
			continue
		}
		switch d.Kind {
		case caseflow.KindAgentClarify:
			_ = s.ResolveDecision(ctx, c.ID, d.DecisionID, "resume_autonomous")
		case caseflow.KindRetriesExhausted:
			_ = s.ResolveDecision(ctx, c.ID, d.DecisionID, "retry_autonomous")
		case caseflow.KindCasePropose:
			_ = s.ResolveDecision(ctx, c.ID, d.DecisionID, "admit_case")
		}
	}
	c, err = s.LoadCase(ctx, cleanCaseID)
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	if hasUnresolvedBlockingDecision(c) {
		return AutonomousSolveResult{}, fmt.Errorf("case %s has an unresolved blocking decision awaiting approval", c.ID)
	}
	if s.cells == nil || len(s.delegates) == 0 {
		return AutonomousSolveResult{}, ErrEngineNotConfigured
	}

	seats, err := s.caseSeats(ctx, c)
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	prevSeatID := strings.TrimSpace(c.AssignedSeat)
	prevSessID := strings.TrimSpace(c.AssignedSession)
	targetSeatID := strings.TrimSpace(req.SeatID)
	if targetSeatID == "" {
		targetSeatID = prevSeatID
	}
	var seat archetype.Seat
	var hasSeat bool
	if targetSeatID != "" {
		seat, hasSeat = seats[targetSeatID]
	}
	if !hasSeat && strings.TrimSpace(req.SeatID) == "" {
		seatIDs := make([]string, 0, len(seats))
		for k := range seats {
			seatIDs = append(seatIDs, k)
		}
		slices.Sort(seatIDs)
		for _, k := range seatIDs {
			cand := seats[k]
			if cand.Zone == c.Zone {
				seat = cand
				hasSeat = true
				break
			}
		}
	}
	if !hasSeat {
		return AutonomousSolveResult{}, fmt.Errorf("no compatible seat provisioned for case %s", c.ID)
	}
	if err := s.checkZoneAllowedByTier(seat.Zone); err != nil {
		return AutonomousSolveResult{}, err
	}
	if !zone.CanFlowDirect(c.Zone, seat.Zone) || (seat.Zone == zone.Secure && c.Zone == zone.Open) {
		return AutonomousSolveResult{}, fmt.Errorf("%w: cannot run %s seat %q on %s case %q",
			zone.ErrZoneWriteDownDenied, seat.Zone, seat.SeatID, c.Zone, c.ID)
	}
	del, ok := s.delegates[seat.Delegate]
	if !ok {
		return AutonomousSolveResult{}, fmt.Errorf("delegate %q is not registered", seat.Delegate)
	}

	seatChanged := prevSeatID != "" && seat.SeatID != prevSeatID
	resetSteps := req.ResetFresh || seatChanged || c.Aborted
	resetFresh := resetSteps || c.State == caseflow.Verified || c.State == caseflow.Closed
	var sessID string
	if req.ResetFresh && (strings.TrimSpace(req.SessionID) == "" || strings.TrimSpace(req.SessionID) == prevSessID) {
		sessID = fmt.Sprintf("session-%x", time.Now().UTC().UnixNano())
	} else {
		sessID, err = s.caseRunSession(ctx, req.SessionID, c, seat)
		if err != nil {
			return AutonomousSolveResult{}, err
		}
		if strings.TrimSpace(req.SessionID) == "" {
			if rolled, didRoll := s.maybeRolloverOversizedCaseSession(ctx, c, seat, sessID); didRoll {
				sessID = rolled
			}
		}
	}
	if c.Appetite.SpentMinutes >= c.Appetite.MaxMinutes {
		return s.pauseForCaseTime(ctx, c, seat.SeatID, sessID, 0)
	}
	if resetSteps {
		reseeded := ExtractAgentTodoSteps(c.Details)
		if reseeded == nil {
			reseeded = []CaseStep{}
		}
		_, _ = s.SaveCaseSteps(c.ID, c.Zone, reseeded)
	}

	if strings.TrimSpace(req.ConflictHeadBranch) == "" {
		if existingSteps := s.ListCaseSteps(c.ID, c.Zone, c.Zone); hasAssignedSteps(existingSteps) {
			return s.solveCaseBySteps(ctx, c, seats, seat, sessID, req)
		}
	}

	if req.Prompt == "" && !resetFresh {
		step := "case_solve"
		if !s.CanSeatExecuteCaseAutonomously(seat) {
			step = "uphill_consult"
		}
		req.Prompt, err = s.pendingTurnAnswer(ctx, c, seat.SeatID, sessID, step)
		if err != nil {
			return AutonomousSolveResult{}, err
		}
	}
	// Build un-doctored direct prompt from the Case goal itself (plus explicit operator prompt/steering if given).
	coreGoal := strings.TrimSpace(req.Prompt)
	if coreGoal == "" {
		coreGoal = strings.TrimSpace(c.Goal)
		if ext := strings.TrimSpace(c.ExternalRef); ext != "" && !strings.Contains(coreGoal, ext) {
			coreGoal += "\n(" + ext + ")"
		}
	}
	var sections []string
	onboardingForTurn, markOnboardingDelivered := s.nervOnboardingForTurn(seat, sessID, req.ResetFresh)
	if onboardingForTurn != "" {
		sections = append(sections, onboardingForTurn)
	}
	instForTurn, markInstDelivered := s.seatInstructionsForTurn(seat, sessID, req.ResetFresh)
	if instForTurn != "" {
		sections = append(sections, instForTurn)
	}
	sections = append(sections, coreGoal)
	if det := strings.TrimSpace(c.Details); det != "" && !strings.Contains(coreGoal, det) {
		sections = append(sections, "케이스 상세 설명 및 요구사항:\n"+det)
	}
	if issueCtx := s.formatLinkedCaseIssueContext(ctx, c, seat.Zone); issueCtx != "" {
		sections = append(sections, issueCtx)
	}
	if !req.ResetFresh {
		if !s.hasPersistedNativeConsultSession(seat, sessID) {
			if sessCtx := s.BuildSeatSessionContext(seat.Zone, seat.SeatID, sessID); sessCtx != "" {
				sections = append(sections, sessCtx)
			}
		}
	}
	sections = append(sections, "사용자 확인이나 방향 선택이 필요하면 일반 텍스트로만 묻고 종료하지 말고, 가능한 경우 구조화된 질문 도구(ask_user 등)로 구체적인 선택지 2~3개를 제시해 바로 선택받을 수 있게 하세요.")
	directPrompt := strings.Join(sections, "\n\n")

	if !s.CanSeatExecuteCaseAutonomously(seat) {
		qWithIssues := coreGoal
		if det := strings.TrimSpace(c.Details); det != "" && !strings.Contains(qWithIssues, det) {
			qWithIssues += "\n\n케이스 상세 설명 및 요구사항:\n" + det
		}
		if issueCtx := s.formatLinkedCaseIssueContext(ctx, c, seat.Zone); issueCtx != "" {
			qWithIssues += "\n\n" + issueCtx
		}
		return s.solveConsultation(ctx, c, seat, sessID, qWithIssues)
	}

	seat, err = s.caseWorktreeSeat(ctx, seat)
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	targetBranch := strings.TrimSpace(req.TargetBranch)
	if targetBranch == "" {
		targetBranch = s.ResolveDefaultBranchForRepo(seat.RepoID)
	}
	seatEP, err := s.resolveSeatEndpoint(seat.Zone, seat.EndpointProfile)
	if err != nil {
		_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
			RunID:          fmt.Sprintf("%s-preflight-%x", c.ID, time.Now().UTC().UnixNano()),
			CaseID:         c.ID,
			TaskID:         "case_solve",
			SeatID:         seat.SeatID,
			SessionID:      sessID,
			Delegate:       seat.Delegate,
			Zone:           seat.Zone,
			Mode:           "execute",
			Status:         "failed",
			RequestSummary: coreGoal,
			Headline:       "자율 수행 엔드포인트 준비 실패",
			Excerpt:        err.Error(),
		})
		return s.escalateAutonomousSolveFailure(ctx, c, seat, sessID, 0, fmt.Sprintf("엔드포인트 준비 실패: %v", err))
	}

	provider := s.writableSessionProvider(seat)
	var (
		workCell   port.Cell
		release    func()
		checkpoint caseCheckpoint
	)
	if strings.TrimSpace(req.ConflictHeadBranch) != "" {
		baseBr := strings.TrimSpace(req.ConflictBaseBranch)
		if baseBr == "" {
			baseBr = targetBranch
		}
		workCell, release, checkpoint, err = s.acquireConflictCaseWorkspace(ctx, c, seat, sessID, "case_solve", req.ConflictHeadBranch, baseBr)
	} else {
		workCell, release, checkpoint, err = s.acquireCaseWorkspace(ctx, c, seat, sessID, "case_solve", targetBranch)
	}
	if err != nil {
		_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
			RunID:          fmt.Sprintf("%s-preflight-%x", c.ID, time.Now().UTC().UnixNano()),
			CaseID:         c.ID,
			TaskID:         "case_solve",
			SeatID:         seat.SeatID,
			SessionID:      sessID,
			Delegate:       seat.Delegate,
			Zone:           seat.Zone,
			Mode:           "execute",
			Status:         "failed",
			RequestSummary: coreGoal,
			Headline:       fmt.Sprintf("자율 수행 작업공간 생성 실패 (대상 브랜치: %s)", targetBranch),
			Excerpt:        err.Error(),
		})
		return s.escalateAutonomousSolveFailure(ctx, c, seat, sessID, 0, fmt.Sprintf("작업공간 생성 실패 (대상 브랜치 %q): %v", targetBranch, err))
	}
	defer release()
	if provider != nil {
		s.StageExistingHarnessSession(ctx, seat, sessID, workCell.Path)
	}

	// Move Case into CellRunning with sticky seat + session assignment.
	moveRunBytes, _ := json.Marshal(hillMovedPayload{
		From:            c.State,
		To:              caseflow.CellRunning,
		AssignedSeat:    seat.SeatID,
		AssignedSession: sessID,
		Reason:          "autonomous seat execution started",
	})
	_, _ = s.store.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.HillMoved,
		CaseID: c.ID,
		Zone:   c.Zone,
		Actor:  ledger.Actor{Kind: "coordinator", ID: "nerv"},
		Data:   moveRunBytes,
	})

	prConn, prCreator, usePR := s.findPRConnectorForRepo(ctx, c.WorkspaceID, seat.RepoID)
	if usePR {
		directPrompt += "\n\n" + prWorkflowPromptNote(prConn.Name(), prConn.Target(), targetBranch, c.ID)
	}
	allowProtected := c.ProtectedPathsAllowed()
	if allowProtected {
		directPrompt += "\n\n[Protected Paths Approved] 관리자 고위험 승인으로 이 케이스의 자율 수행에서 .github/workflows 등 보호 경로 쓰기가 허용되었습니다."
	}
	protectedBefore := snapshotProtectedCellPaths(workCell.Path)
	maxMin := c.Appetite.MaxMinutes - c.Appetite.SpentMinutes
	turnPrompt := directPrompt
	var runID string
	var out port.RunOutput
	var excerptText string
	var minutesElapsed int
	var waiting bool
	var incompleteReason string
	var priorTurnReport string
	var mergeSHA string
	var prURL string

	ownedRunIDs := make(map[string]struct{})
	defer s.releaseSteeringLoopRuns(ownedRunIDs)
	retried := false
	for nudgeTurn := 0; ; nudgeTurn++ {
		runID = fmt.Sprintf("%s-solve-%s-%x", c.ID, seat.SeatID, time.Now().UTC().UnixNano())
		ownedRunIDs[runID] = struct{}{}
		s.registerSteeringLoopRun(runID)
		var claimedSteer string
		if !req.ResetFresh || nudgeTurn > 0 {
			claimedSteer, _ = s.claimPendingCaseSteering(c.ID, seat.Zone, seat.SeatID, sessID, runID, ownedRunIDs)
		}
		if nudgeTurn == 0 {
			turnPrompt = directPrompt
			if claimedSteer != "" {
				turnPrompt += "\n\n" + claimedSteer
			}
		} else if claimedSteer != "" {
			turnPrompt = coreGoal + "\n\n" + claimedSteer
		}
		execCtx, finishRun := s.registerActiveRun(ctx, ActiveRunInfo{
			RunID:          runID,
			CaseID:         c.ID,
			TaskID:         "case_solve",
			SeatID:         seat.SeatID,
			SessionID:      sessID,
			Delegate:       seat.Delegate,
			Zone:           effectiveVisibilityZone(c.Zone, seat.Zone),
			Mode:           "execute",
			RequestSummary: coreGoal,
			RequestPrompt:  turnPrompt,
		})

		start := time.Now()
		var execErr error
		out, execErr = s.withCasePeers(execCtx, c, seat, sessID, "case_solve", runID, workCell, turnPrompt, func(callCtx context.Context, message string) (port.RunOutput, error) {
			return del.Execute(callCtx, port.ExecuteRequest{
				OnQuestion:      s.nativeCaseQuestion(c, seat.SeatID, sessID, "case_solve", runID),
				ResidentSession: provider != nil,
				RunID:           runID,
				CellPath:        workCell.Path,
				StartDir:        seat.StartDir,
				Zone:            seat.Zone,
				DirectPrompt:    message,
				Task: pact.Task{
					TaskID:              "case_solve",
					TaskClass:           pact.TaskPatchSmall,
					Seat:                seat.SeatID,
					SessionID:           sessID,
					Zone:                seat.Zone,
					Mode:                pact.ModeCellExecute,
					Delegate:            seat.Delegate,
					AllowProtectedPaths: allowProtected,
					Budget:              pact.Budget{MaxMinutes: maxMin, MaxTokens: 120000},
				},
				MaxCostUSD: max(0, c.Appetite.MaxCostUSD-c.Appetite.SpentCostUSD),
				Endpoint:   seatEP,
				Model:      seat.Model,
				OnOutput: func(chunk string) {
					s.UpdateActiveRunOutput(runID, chunk)
				},
			})
		})
		liveSnap := s.ActiveRunOutputSnapshot(runID)

		if !allowProtected {
			if tampered := diffProtectedCellPaths(workCell.Path, protectedBefore); len(tampered) > 0 {
				finishRun()
				reasonMsg := "변조된 보호 경로: " + strings.Join(tampered, ", ")
				_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
					RunID:          runID,
					CaseID:         c.ID,
					TaskID:         "case_solve",
					SeatID:         seat.SeatID,
					SessionID:      sessID,
					Delegate:       seat.Delegate,
					Zone:           seat.Zone,
					Mode:           "execute",
					Status:         "failed",
					RequestSummary: coreGoal,
					RequestPrompt:  turnPrompt,
					Headline:       "보안 경보: 보호 경로 변조 감지 — 작업공간 변경 폐기",
					Excerpt:        reasonMsg,
				})
				escRes, _ := s.escalateAutonomousSolveFailure(ctx, c, seat, sessID, 1, "보호 경로 변조 감지 — "+reasonMsg)
				return escRes, fmt.Errorf("protected cell paths tampered during autonomous solve: %v", tampered)
			}
		}

		if execErr != nil && execCtx.Err() != nil && ctx.Err() == nil {
			_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
				RunID:          runID,
				CaseID:         c.ID,
				TaskID:         "case_solve",
				SeatID:         seat.SeatID,
				SessionID:      sessID,
				Delegate:       seat.Delegate,
				Zone:           seat.Zone,
				Mode:           "execute",
				Status:         "interrupted",
				RequestSummary: coreGoal,
				RequestPrompt:  turnPrompt,
				Excerpt:        liveSnap,
				DurationMS:     time.Since(start).Milliseconds(),
			})
			finishRun()
			return AutonomousSolveResult{}, fmt.Errorf("%w: %v", ErrManagerInterrupted, execErr)
		}

		// Graceful server shutdown / parent cancellation: return to Coordinating cleanly instead of polluting Decision Inbox.
		if ctx.Err() != nil {
			finishRun()
			bgCtx, bgCancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer bgCancel()
			_, _ = s.pauseCaseForShutdown(bgCtx, c, seat.SeatID, sessID, minutesElapsed, ShutdownPauseReason, liveSnap)
			return AutonomousSolveResult{}, ctx.Err()
		}

		if execErr == nil {
			markOnboardingDelivered()
			markInstDelivered()
		}
		excerptText = strings.TrimSpace(out.Text)
		if excerptText == "" {
			excerptText = liveSnap
		}
		statusStr := "completed"
		if out.NeedsUserInput {
			statusStr = "awaiting_input"
		}
		if execErr != nil {
			statusStr = "failed"
			if excerptText == "" {
				excerptText = execErr.Error()
			}
		}
		_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
			RunID:          runID,
			CaseID:         c.ID,
			TaskID:         "case_solve",
			SeatID:         seat.SeatID,
			SessionID:      sessID,
			Delegate:       seat.Delegate,
			Zone:           seat.Zone,
			Mode:           "execute",
			Status:         statusStr,
			RequestSummary: coreGoal,
			RequestPrompt:  turnPrompt,
			Excerpt:        excerptText,
			TokensUsed:     out.TokensUsed,
			CacheUsage:     out.CacheUsage,
			DurationMS:     out.DurationMS,
		})
		if execErr == nil {
			s.markCaseSteeringApplied(c.ID, seat.Zone, runID)
		}
		turnWorktreeClosed := s.runWorktreeClosed(runID)
		finishRun()

		turnMin := int(out.DurationMS / 60000)
		if turnMin == 0 && out.DurationMS > 0 {
			turnMin = 1
		}
		minutesElapsed += turnMin

		if fresh, err := s.LoadCase(ctx, c.ID); err != nil {
			return AutonomousSolveResult{}, err
		} else if fresh.Aborted || hasUnresolvedBlockingDecision(fresh) {
			return AutonomousSolveResult{CaseID: c.ID, SeatID: seat.SeatID, SessionID: sessID, Mode: "execute", Output: out.Text, ResultingHillState: fresh.State, Steps: s.ListCaseSteps(c.ID, c.Zone, c.Zone)}, nil
		}
		if execErr != nil {
			if errors.Is(execErr, errCaseTimeExhausted) {
				return s.pauseForCaseTime(ctx, c, seat.SeatID, sessID, maxMin)
			}
			if !retried && seat.Delegate == "agy" && strings.Contains(execErr.Error(), "oauth2: token expired") {
				retried = true
				continue
			}
			return s.escalateAutonomousSolveFailure(ctx, c, seat, sessID, minutesElapsed, fmt.Sprintf("에이전트 실행 오류: %v", execErr))
		}

		// A nudge can arrive after this turn's prompt was built. Give it a turn in
		// the same checkout and session before accepting or integrating the previous result.
		if !out.NeedsUserInput && nudgeTurn < maxFollowUpNudgeTurns && s.hasPendingCaseSteering(c.ID, seat.Zone, seat.SeatID, sessID, ownedRunIDs) {
			continue
		}

		// Commit & integrate any repository changes produced inside the isolated Work Cell.
		waiting = out.NeedsUserInput
		incompleteReason = ""
		todoOnlyIncomplete := false
		combinedReport := combineTurnReports(priorTurnReport, excerptText)
		assessTurn := func(hasChanges bool) {
			if !waiting {
				steps := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
				waiting, incompleteReason = s.assessCaseTurn(ctx, c, directPrompt, combinedReport, steps, hasChanges, completionWorkflowContext{
					WorktreeClosed: turnWorktreeClosed,
					AutoPREnabled:  usePR,
				}, &out)
				if !waiting && incompleteReason == "" {
					if todoReason := unfinishedTodoReason(steps); todoReason != "" {
						incompleteReason = todoReason
						todoOnlyIncomplete = true
					}
				}
			}
		}
		if !workCell.RepoBacked {
			assessTurn(false)
		}
		if workCell.RepoBacked {
			cleanEphemeralHarnessBookkeeping(workCell.Path)
			committedCell, changed, cErr := s.cells.CommitWorkCell(ctx, workCell, fmt.Sprintf("nerv(%s): %s", c.ID, compactOneLineTitle(c.Goal, 64)))
			if cErr != nil {
				return s.escalateAutonomousSolveFailure(ctx, c, seat, sessID, minutesElapsed, fmt.Sprintf("작업공간 커밋 오류: %v", cErr))
			}
			hasChanges := cellHasCommittedChanges(committedCell, changed)
			assessTurn(hasChanges)
			if (waiting || incompleteReason != "") && changed {
				if err := checkpoint.record(ctx, s, c, committedCell); err != nil {
					return AutonomousSolveResult{}, err
				}
				workCell = committedCell
			}
			if incompleteReason == "" && !waiting && hasChanges && strings.TrimSpace(committedCell.HeadSHA) != "" {
				if usePR {
					createdPR, prErr := s.deliverCasePR(ctx, c, seat, sessID, "case_solve", committedCell, targetBranch, combinedReport, prConn, prCreator)
					if prErr != nil {
						return s.escalateAutonomousSolveFailure(ctx, c, seat, sessID, minutesElapsed, prErr.Error())
					}
					if checkpoint.Head != "" {
						if err := checkpoint.record(ctx, s, c, port.Cell{}); err != nil {
							return AutonomousSolveResult{}, err
						}
					}
					_ = s.cells.Cleanup(context.WithoutCancel(ctx), committedCell)
					mergeSHA = committedCell.HeadSHA
					prURL = createdPR.URL
				} else {
					integCell, iErr := s.createRepoIntegrationCell(ctx, seat.RepoID, c.ID, targetBranch)
					if iErr != nil {
						return s.escalateAutonomousSolveFailure(ctx, c, seat, sessID, minutesElapsed, fmt.Sprintf("통합 작업공간 생성 오류: %v", iErr))
					}
					mergedHead, mErr := s.cells.MergeIntoIntegration(ctx, integCell, committedCell.HeadSHA, fmt.Sprintf("nerv(%s): integrate %s", c.ID, seat.SeatID))
					_ = s.cells.Cleanup(ctx, integCell)
					if mErr != nil {
						return s.escalateAutonomousSolveFailure(ctx, c, seat, sessID, minutesElapsed, fmt.Sprintf("브랜치 병합 충돌 또는 오류: %v", mErr))
					}
					if aErr := s.advanceRepoBranch(ctx, seat.RepoID, targetBranch, mergedHead); aErr != nil {
						return s.escalateAutonomousSolveFailure(ctx, c, seat, sessID, minutesElapsed, fmt.Sprintf("대상 브랜치(%s) 반영 오류: %v", targetBranch, aErr))
					}
					if checkpoint.Head != "" {
						if err := checkpoint.record(ctx, s, c, port.Cell{}); err != nil {
							return AutonomousSolveResult{}, err
						}
					}
					mergeSHA = mergedHead
				}
			}
		}

		if incompleteReason != "" && !retried && !strings.HasPrefix(incompleteReason, "판정 실패:") {
			retried = true
			priorTurnReport = combinedReport
			if todoOnlyIncomplete {
				turnPrompt = "구현 및 결과 검토는 완료되었으나 NERV 투두 체크리스트에 미완료 항목이 남아 있습니다:\n" + incompleteReason + "\n\n추가 코드 수정이 필요 없다면 실제로 완료된 항목을 update_todos로 모두 done 처리하고(필요 시 close_worktree 호출) 마무리해 주세요."
			} else {
				turnPrompt = "이전 실행 결과에 대한 검토 결과 아직 완료되지 않았습니다:\n" + incompleteReason + "\n\n부족한 부분을 마저 보완해 완료해 주세요."
			}
			continue
		}
		break
	}

	if incompleteReason != "" {
		return s.incompleteCaseTurn(ctx, c, seat.SeatID, sessID, minutesElapsed, incompleteReason, excerptText)
	}
	if waiting {
		clarifyText := excerptText
		if out.QuestionText != "" {
			clarifyText = out.QuestionText
		}
		if err := s.EscalateCaseForAgentClarify(ctx, c.ID, seat.SeatID, sessID, minutesElapsed, clarifyText, caseflow.NativeQuestionRef{NextTurn: true, SessionID: sessID, RunID: runID, StepID: "case_solve"}); err != nil {
			return AutonomousSolveResult{}, err
		}
		return AutonomousSolveResult{
			CaseID:             c.ID,
			SeatID:             seat.SeatID,
			SessionID:          sessID,
			Mode:               "execute",
			Output:             out.Text,
			MergeCommitSHA:     mergeSHA,
			ResultingHillState: caseflow.BlockedOnDecision,
			Steps:              s.ListCaseSteps(c.ID, c.Zone, c.Zone),
		}, nil
	}
	if mergeSHA == "" && strings.TrimSpace(excerptText) == "" {
		return s.incompleteCaseTurn(ctx, c, seat.SeatID, sessID, minutesElapsed, "최종 답변 또는 브랜치 변경이 필요합니다", out.Text)
	}
	doneBytes, _ := json.Marshal(hillMovedPayload{
		From:            caseflow.CellRunning,
		To:              caseflow.Verified,
		SpentMinutes:    minutesElapsed,
		AssignedSeat:    seat.SeatID,
		AssignedSession: sessID,
		Reason:          "autonomous seat execution completed",
	})
	if _, err := s.store.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.HillMoved,
		CaseID: c.ID,
		Zone:   c.Zone,
		Actor:  ledger.Actor{Kind: "coordinator", ID: "nerv"},
		Data:   doneBytes,
	}); err != nil {
		return AutonomousSolveResult{}, err
	}

	return AutonomousSolveResult{
		CaseID:             c.ID,
		SeatID:             seat.SeatID,
		SessionID:          sessID,
		Mode:               "execute",
		Output:             out.Text,
		MergeCommitSHA:     mergeSHA,
		PullRequestURL:     prURL,
		ResultingHillState: caseflow.Verified,
		Steps:              s.ListCaseSteps(c.ID, c.Zone, c.Zone),
	}, nil
}

// solveConsultation gives a read-only seat one follow-up turn for an incomplete report.
func (s *Service) solveConsultation(ctx context.Context, c *caseflow.Case, seat archetype.Seat, session, request string) (AutonomousSolveResult, error) {
	question := request
	for attempt := 0; ; attempt++ {
		turn, err := s.InvestigateCase(ctx, InvestigateRequest{autonomous: true, CaseID: c.ID, SeatID: seat.SeatID, SessionID: session, Question: question})
		if errors.Is(err, errCaseTimeExhausted) {
			return s.pauseForCaseTime(ctx, c, seat.SeatID, session, c.Appetite.MaxMinutes-c.Appetite.SpentMinutes)
		}
		if err != nil {
			if ctx.Err() != nil {
				bgCtx, bgCancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer bgCancel()
				_, _ = s.pauseCaseForShutdown(bgCtx, c, seat.SeatID, session, 0, ShutdownPauseReason, "")
			}
			return AutonomousSolveResult{}, err
		}
		result := AutonomousSolveResult{CaseID: c.ID, SeatID: seat.SeatID, SessionID: session, Mode: "consult", Output: turn.Findings, ResultingHillState: turn.ResultingHillState, Steps: s.ListCaseSteps(c.ID, c.Zone, c.Zone)}
		if turn.ResultingHillState == caseflow.BlockedOnDecision || turn.ResultingHillState == caseflow.Closed {
			return result, nil
		}
		var verdict port.Judgment
		if !turn.NeedsUserInput {
			if v, jErr := evaluateCompletion(ctx, s.judgeFor(c.Zone), c.Goal, request, turn.Findings, result.Steps, false, completionWorkflowContext{}); jErr == nil {
				verdict = v
			}
		}
		fresh, err := s.LoadCase(ctx, c.ID)
		if err != nil {
			return AutonomousSolveResult{}, err
		}
		result.ResultingHillState = fresh.State
		if fresh.Aborted || hasUnresolvedBlockingDecision(fresh) || (fresh.State != caseflow.Coordinating && fresh.State != caseflow.Investigating && fresh.State != caseflow.AtRisk) {
			return result, nil
		}
		if turn.NeedsUserInput || verdict.Verdict == "needs_input" {
			question := turn.QuestionText
			if !turn.NeedsUserInput {
				question = verdict.Reason
			}
			if question == "" {
				question = turn.Findings
			}
			ref := caseflow.NativeQuestionRef{NextTurn: true, RunID: turn.RunID, StepID: "uphill_consult", SessionID: session}
			if err := s.EscalateCaseForAgentClarify(ctx, c.ID, seat.SeatID, session, 0, question, ref); err != nil {
				return AutonomousSolveResult{}, err
			}
			result.ResultingHillState = caseflow.BlockedOnDecision
			return result, nil
		}
		if reason := unfinishedTodoReason(result.Steps); reason != "" && verdict.Verdict != "incomplete" {
			verdict = port.Judgment{Verdict: "incomplete", Reason: reason}
		}
		next, reason := caseflow.Verified, "consultation report delivered"
		if verdict.Verdict == "incomplete" {
			reason = s.redactObservabilityText(verdict.Reason)
			assessment := CaseAgentOutputEntry{CaseID: c.ID, TaskID: "uphill_consult", SeatID: seat.SeatID, SessionID: session, Mode: "assessment", Status: "incomplete", Excerpt: reason}
			if err := s.RecordCaseAgentOutput(c.Zone, assessment); err != nil {
				return AutonomousSolveResult{}, err
			}
			if attempt == 0 {
				c = fresh
				question = reason
				continue
			}
			next = caseflow.Coordinating
			result.Output += "\n\n" + reason
		} else if strings.TrimSpace(turn.Findings) == "" {
			return result, nil
		}
		data, _ := json.Marshal(hillMovedPayload{From: fresh.State, To: next, AssignedSeat: seat.SeatID, AssignedSession: session, Reason: reason})
		if _, err := s.store.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.HillMoved, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: data}); err != nil {
			return AutonomousSolveResult{}, err
		}
		result.ResultingHillState = next
		return result, nil
	}
}

// PlanCaseStepsRequest asks a lead Seat to draft a multi-agent Todo step plan (`@seat_id`) for a Case.
type PlanCaseStepsRequest struct {
	CaseID    string `json:"case_id"`
	SeatID    string `json:"seat_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
}

// PlanCaseStepsResult returns the saved per-step Todo plan drafted by the lead Seat.
type PlanCaseStepsResult struct {
	CaseID    string     `json:"case_id"`
	SeatID    string     `json:"seat_id"`
	SessionID string     `json:"session_id"`
	Steps     []CaseStep `json:"steps"`
	Output    string     `json:"output"`
}

// PlanCaseSteps asks the lead Seat to draft a concise Todo checklist assigning each step (`@seat_id`)
// to the most suitable provisioned Seat in the Case's zone.
func (s *Service) PlanCaseSteps(ctx context.Context, req PlanCaseStepsRequest) (PlanCaseStepsResult, error) {
	cleanCaseID := strings.TrimSpace(req.CaseID)
	if cleanCaseID == "" {
		return PlanCaseStepsResult{}, errors.New("case_id is required")
	}
	c, err := s.LoadCase(ctx, cleanCaseID)
	if err != nil {
		return PlanCaseStepsResult{}, err
	}
	seats, err := s.caseSeats(ctx, c)
	if err != nil || len(seats) == 0 {
		return PlanCaseStepsResult{}, errors.New("no provisioned seats available for planning")
	}
	seatID := strings.TrimSpace(req.SeatID)
	if seatID == "" {
		seatID = strings.TrimSpace(c.AssignedSeat)
	}
	var leadSeat archetype.Seat
	var found bool
	if seatID != "" {
		leadSeat, found = seats[seatID]
	}
	if !found && strings.TrimSpace(req.SeatID) != "" {
		return PlanCaseStepsResult{}, fmt.Errorf("lead seat %q is not provisioned", seatID)
	}
	if !found {
		ids := make([]string, 0, len(seats))
		for id, st := range seats {
			if st.Zone == c.Zone {
				ids = append(ids, id)
			}
		}
		slices.Sort(ids)
		if len(ids) == 0 {
			return PlanCaseStepsResult{}, fmt.Errorf("no provisioned seat in zone %q", c.Zone)
		}
		leadSeat = seats[ids[0]]
	}
	if leadSeat.Zone != c.Zone {
		return PlanCaseStepsResult{}, errors.New("리드 에이전트와 케이스의 구역이 다릅니다")
	}
	sessID, err := s.caseRunSession(ctx, req.SessionID, c, leadSeat)
	if err != nil {
		return PlanCaseStepsResult{}, err
	}

	seatIDs := make([]string, 0, len(seats))
	for id, st := range seats {
		if st.Zone == c.Zone {
			seatIDs = append(seatIDs, id)
		}
	}
	slices.Sort(seatIDs)
	var rosterLines []string
	for _, id := range seatIDs {
		st := seats[id]
		line := fmt.Sprintf("- @%s (%s / %s", st.SeatID, st.ArchetypeID, st.Delegate)
		if len(st.AllowedNamespaces) > 0 {
			line += " / scope: " + strings.Join(st.AllowedNamespaces, ", ")
		}
		line += ")"
		if inst := compactOneLineTitle(st.Instructions, 80); inst != "" {
			line += ": " + inst
		}
		rosterLines = append(rosterLines, line)
	}

	var promptParts []string
	promptParts = append(promptParts, fmt.Sprintf("케이스(%s)의 실행 단계(Todo) 초안을 작성해 주세요.\n목표: %s", c.ID, strings.TrimSpace(c.Goal)))
	if det := strings.TrimSpace(c.Details); det != "" {
		promptParts = append(promptParts, "상세 요구사항:\n"+det)
	}
	promptParts = append(promptParts, "사용 가능한 담당 에이전트 목록:\n"+strings.Join(rosterLines, "\n"))
	promptParts = append(promptParts, "각 단계는 한 줄에 하나씩 `- [ ] @에이전트ID [완료조건] 할 일 내용` 형식의 마크다운 체크리스트로 2~6개 작성해 주세요. 완료조건은 report(검토 결과), change(브랜치 반영), go-test(저장소 루트 Go 테스트 통과), change+go-test(반영과 테스트) 중 하나입니다. 파일 수정은 하지 말고 계획 초안만 답해 주세요.")

	var saved []CaseStep
	var lastAnswer string
	planPrompt := strings.Join(promptParts, "\n\n")
	for attempt := 0; attempt < 2; attempt++ {
		inq, err := s.AskSeatDirectly(ctx, c.Zone, leadSeat.SeatID, sessID, planPrompt)
		if err != nil {
			return PlanCaseStepsResult{}, err
		}
		if strings.TrimSpace(inq.Error) != "" {
			return PlanCaseStepsResult{}, errors.New(inq.Error)
		}
		lastAnswer = inq.Answer
		steps := ExtractAgentTodoSteps(inq.Answer)
		if inq.Source != "delegate_consult" || len(steps) < 2 || len(steps) > 6 {
			return PlanCaseStepsResult{}, errors.New("리드 에이전트의 Todo 초안을 읽을 수 없습니다")
		}
		for i := range steps {
			step := &steps[i]
			st, ok := seats[step.AssignedSeat]
			if !ok || st.Zone != c.Zone || step.Completion == "" {
				return PlanCaseStepsResult{}, fmt.Errorf("단계 %d의 담당 에이전트 또는 완료 조건이 누락되었거나 잘못되었습니다", i+1)
			}
			if step.Completion != "report" {
				spec, known := archetype.Lookup(st.ArchetypeID)
				if !known || !slices.Contains(spec.DefaultToolPresets, archetype.PresetCellWrite) {
					return PlanCaseStepsResult{}, fmt.Errorf("단계 %d의 완료 조건을 수행할 수 없는 좌석입니다", i+1)
				}
			}
			step.Status = "pending"
			step.AssignedSession = sessID
			if st.SeatID != leadSeat.SeatID {
				step.AssignedSession = s.preferredCaseSession(ctx, c, st)
			}
		}
		if j := s.judgeFor(c.Zone); j != nil {
			review, jErr := j.Judge(ctx, "Review this proposed Todo plan against the case requirements, seat capabilities, ordering and completion criteria. Return verdict accept or revise, explaining any required corrections.", map[string]any{"goal": c.Goal, "requirements": c.Details, "plan": steps, "seats": rosterLines})
			if jErr == nil && review.Verdict != "accept" {
				if attempt == 0 && review.Verdict == "revise" && strings.TrimSpace(review.Reason) != "" {
					planPrompt = "방금 작성한 Todo 초안에 대해 다음 수정 요청이 있습니다:\n" + review.Reason + "\n\n위 피드백을 반영해 `- [ ] @에이전트ID [완료조건] 할 일 내용` 형식(2~6개)으로 체크리스트를 다시 작성해 주세요."
					continue
				}
				return PlanCaseStepsResult{}, fmt.Errorf("Todo review (%s): %s", review.Verdict, review.Reason)
			}
		}
		saved, err = s.SaveCaseSteps(c.ID, c.Zone, steps)
		if err != nil {
			return PlanCaseStepsResult{}, err
		}
		break
	}
	return PlanCaseStepsResult{
		CaseID:    c.ID,
		SeatID:    leadSeat.SeatID,
		SessionID: sessID,
		Steps:     saved,
		Output:    lastAnswer,
	}, nil
}

func hasAssignedSteps(steps []CaseStep) bool {
	for _, step := range steps {
		if step.AssignedSeat != "" || step.AssignedSession != "" || step.Completion != "" {
			return true
		}
	}
	return false
}

func (s *Service) solveCaseBySteps(
	ctx context.Context,
	c *caseflow.Case,
	seats map[string]archetype.Seat,
	leadSeat archetype.Seat,
	leadSessID string,
	req AutonomousSolveRequest,
) (AutonomousSolveResult, error) {
	var lastSeatID = leadSeat.SeatID
	var lastSessID = leadSessID
	var lastMergeSHA string
	var lastPRURL string
	prHeadByRepo := map[string]string{}
	var outputs []string
	var prevSummary string
	totalMinutes := 0

	for {
		workingSteps := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
		i := slices.IndexFunc(workingSteps, func(st CaseStep) bool { return st.Status != "done" && st.Status != "skipped" })
		if i < 0 {
			break
		}
		remaining := c.Appetite.MaxMinutes - c.Appetite.SpentMinutes - totalMinutes
		if remaining <= 0 {
			return s.pauseForCaseTime(ctx, c, lastSeatID, lastSessID, totalMinutes)
		}
		saveProgress := func() ([]CaseStep, error) {
			return s.editCaseSteps(c.ID, c.Zone, func(current []CaseStep) []CaseStep {
				for j := range current {
					if current[j].StepID == workingSteps[i].StepID {
						current[j].Status = workingSteps[i].Status
						current[j].Detail = workingSteps[i].Detail
						current[j].AssignedSeat = workingSteps[i].AssignedSeat
						current[j].AssignedSession = workingSteps[i].AssignedSession
						break
					}
				}
				return current
			})
		}
		stepSeatID := strings.TrimSpace(workingSteps[i].AssignedSeat)
		if stepSeatID == "" {
			stepSeatID = leadSeat.SeatID
		}
		stepSeat, ok := seats[stepSeatID]
		if !ok {
			return s.escalateAutonomousSolveFailure(ctx, c, leadSeat, leadSessID, totalMinutes, fmt.Sprintf("단계 %d 담당 에이전트(%s)가 등록되어 있지 않습니다", i+1, stepSeatID))
		}
		if stepSeat.Zone != c.Zone {
			return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, leadSessID, totalMinutes, fmt.Sprintf("단계 %d 담당 에이전트(%s)의 구역(%s)이 케이스 구역(%s)과 다릅니다", i+1, stepSeat.SeatID, stepSeat.Zone, c.Zone))
		}
		del, ok := s.delegates[stepSeat.Delegate]
		if !ok {
			return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, leadSessID, totalMinutes, fmt.Sprintf("단계 %d 런타임(%s)이 등록되어 있지 않습니다", i+1, stepSeat.Delegate))
		}
		stepSessID := leadSessID
		if stepSeat.SeatID != leadSeat.SeatID {
			stepSessID = s.preferredCaseSession(ctx, c, stepSeat)
		}
		if workingSteps[i].AssignedSession != "" {
			stepSessID = workingSteps[i].AssignedSession
		}
		workingSteps[i].AssignedSession = stepSessID
		lastSeatID = stepSeat.SeatID
		lastSessID = stepSessID

		workingSteps[i].Detail = ""
		workingSteps[i].Status = "in_progress"
		workingSteps[i].AssignedSeat = stepSeat.SeatID
		if _, err := saveProgress(); err != nil {
			return AutonomousSolveResult{}, err
		}

		seatEP, epErr := s.resolveSeatEndpoint(stepSeat.Zone, stepSeat.EndpointProfile)
		if epErr != nil {
			workingSteps[i].Status = "failed"
			_, _ = saveProgress()
			return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, stepSessID, totalMinutes, fmt.Sprintf("엔드포인트 준비 실패: %v", epErr))
		}

		stepSeat, err := s.caseWorktreeSeat(ctx, stepSeat)
		if err != nil {
			return AutonomousSolveResult{}, err
		}
		stepTargetBranch := strings.TrimSpace(req.TargetBranch)
		if stepTargetBranch == "" {
			stepTargetBranch = s.ResolveDefaultBranchForRepo(stepSeat.RepoID)
		}

		canWrite := s.CanSeatExecuteCaseAutonomously(stepSeat)
		if !canWrite && workingSteps[i].Completion != "" && workingSteps[i].Completion != "report" {
			return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, stepSessID, totalMinutes, "이 단계에는 실행 권한이 있는 좌석이 필요합니다")
		}
		provider := s.writableSessionProvider(stepSeat)
		stepPRConn, stepPRCreator, stepUsePR := s.findPRConnectorForRepo(ctx, c.WorkspaceID, stepSeat.RepoID)
		checkoutBase := stepTargetBranch
		if stepUsePR && prHeadByRepo[stepSeat.RepoID] != "" {
			checkoutBase = prHeadByRepo[stepSeat.RepoID]
		}
		workCell, release, checkpoint, cellErr := s.acquireCaseWorkspace(ctx, c, stepSeat, stepSessID, workingSteps[i].StepID, checkoutBase)
		if cellErr != nil {
			workingSteps[i].Status = "failed"
			_, _ = saveProgress()
			return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, stepSessID, totalMinutes, fmt.Sprintf("작업공간 생성 실패 (%s): %v", stepSeat.SeatID, cellErr))
		}
		condition := workingSteps[i].Completion
		needsChange := condition == "change" || condition == "change+go-test"
		var folderBefore string
		if stepSeat.Folder != "" && needsChange {
			folderBefore, cellErr = s.cells.TreeHash(ctx, workCell.Path)
			if cellErr != nil {
				release()
				return AutonomousSolveResult{}, cellErr
			}
		}
		if provider != nil {
			s.StageExistingHarnessSession(ctx, stepSeat, stepSessID, workCell.Path)
		}

		if req.Prompt == "" {
			answer, err := s.pendingTurnAnswer(ctx, c, stepSeatID, stepSessID, workingSteps[i].StepID)
			if err != nil {
				release()
				return AutonomousSolveResult{}, err
			}
			req.Prompt = answer
		}
		moveBytes, _ := json.Marshal(hillMovedPayload{
			From:            c.State,
			To:              caseflow.CellRunning,
			AssignedSeat:    stepSeat.SeatID,
			AssignedSession: stepSessID,
			Reason:          fmt.Sprintf("step %d/%d (%s) assigned to %s", i+1, len(workingSteps), workingSteps[i].Title, stepSeat.SeatID),
		})
		_, _ = s.store.AppendCase(ctx, c.ID, ledger.Event{
			Type:   ledger.HillMoved,
			CaseID: c.ID,
			Zone:   c.Zone,
			Actor:  ledger.Actor{Kind: "coordinator", ID: "nerv"},
			Data:   moveBytes,
		})
		c.State = caseflow.CellRunning

		var sections []string
		stepOnboardingForTurn, markStepOnboardingDelivered := s.nervOnboardingForTurn(stepSeat, stepSessID, req.ResetFresh)
		if stepOnboardingForTurn != "" {
			sections = append(sections, stepOnboardingForTurn)
		}
		stepInstForTurn, markStepInstDelivered := s.seatInstructionsForTurn(stepSeat, stepSessID, req.ResetFresh)
		if stepInstForTurn != "" {
			sections = append(sections, stepInstForTurn)
		}
		sections = append(sections, fmt.Sprintf("케이스(%s) 목표: %s", c.ID, strings.TrimSpace(c.Goal)))
		if det := strings.TrimSpace(c.Details); det != "" {
			sections = append(sections, "케이스 상세 요구사항:\n"+det)
		}
		if prevSummary != "" {
			sections = append(sections, "이전 단계 완료 요약:\n"+prevSummary)
		}
		sections = append(sections, fmt.Sprintf("현재 담당 단계 (%d/%d): %s", i+1, len(workingSteps), workingSteps[i].Title))
		if extra := strings.TrimSpace(req.Prompt); extra != "" {
			sections = append(sections, "추가 메모:\n"+extra)
			req.Prompt = ""
		}
		if stepUsePR {
			sections = append(sections, prWorkflowPromptNote(stepPRConn.Name(), stepPRConn.Target(), stepTargetBranch, c.ID))
		}
		baseStepPrompt := strings.Join(sections, "\n\n")
		protectedBefore := snapshotProtectedCellPaths(workCell.Path)
		var runID string
		var stepPrompt string
		var out port.RunOutput
		var excerptText string
		stepReassigned := false
		stepWorktreeClosed := false
		stepOwnedRunIDs := make(map[string]struct{})
		defer s.releaseSteeringLoopRuns(stepOwnedRunIDs)

		for stepTurn := 0; ; stepTurn++ {
			runID = fmt.Sprintf("%s-%s-%x", c.ID, workingSteps[i].StepID, time.Now().UTC().UnixNano())
			stepOwnedRunIDs[runID] = struct{}{}
			s.registerSteeringLoopRun(runID)
			claimedSteer, _ := s.claimPendingCaseSteering(c.ID, stepSeat.Zone, stepSeat.SeatID, stepSessID, runID, stepOwnedRunIDs)
			if stepTurn == 0 {
				stepPrompt = baseStepPrompt
				if claimedSteer != "" {
					stepPrompt += "\n\n" + claimedSteer
				}
			} else {
				stepPrompt = fmt.Sprintf("현재 담당 단계 (%d/%d): %s\n\n%s", i+1, len(workingSteps), workingSteps[i].Title, claimedSteer)
			}
			execCtx, finishRun := s.registerActiveRun(ctx, ActiveRunInfo{
				RunID:          runID,
				CaseID:         c.ID,
				TaskID:         workingSteps[i].StepID,
				SeatID:         stepSeat.SeatID,
				SessionID:      stepSessID,
				Delegate:       stepSeat.Delegate,
				Zone:           effectiveVisibilityZone(c.Zone, stepSeat.Zone),
				Mode:           "execute",
				RequestSummary: workingSteps[i].Title,
				RequestPrompt:  stepPrompt,
			})

			execReq := port.ExecuteRequest{
				OnQuestion:      s.nativeCaseQuestion(c, stepSeatID, stepSessID, workingSteps[i].StepID, runID),
				ResidentSession: provider != nil,
				RunID:           runID,
				CellPath:        workCell.Path,
				StartDir:        stepSeat.StartDir,
				Zone:            stepSeat.Zone,
				DirectPrompt:    stepPrompt,
				Task: pact.Task{
					TaskID:              workingSteps[i].StepID,
					TaskClass:           pact.TaskPatchSmall,
					Seat:                stepSeat.SeatID,
					SessionID:           stepSessID,
					AllowProtectedPaths: c.ProtectedPathsAllowed(),
					Zone:      stepSeat.Zone,
					Delegate:  stepSeat.Delegate,
					Budget:    pact.Budget{MaxMinutes: remaining, MaxTokens: 32000, MaxRetries: 1},
				},
				MaxCostUSD: c.Appetite.MaxCostUSD,
				Endpoint:   seatEP,
				Model:      stepSeat.Model,
				OnOutput: func(chunk string) {
					s.UpdateActiveRunOutput(runID, chunk)
				},
			}
			var execErr error
			stepCase := *c
			stepCase.Appetite.SpentMinutes += totalMinutes
			out, execErr = s.withCasePeers(execCtx, &stepCase, stepSeat, stepSessID, workingSteps[i].StepID, runID, workCell, stepPrompt, func(callCtx context.Context, message string) (port.RunOutput, error) {
				if canWrite {
					execReq.DirectPrompt = message
					return del.Execute(callCtx, execReq)
				} else {
					return del.Consult(callCtx, port.ConsultRequest{StartDir: stepSeat.StartDir, RunID: runID, SeatID: stepSeatID, SessionID: stepSessID, Workdir: workCell.Path, Zone: stepSeat.Zone, Prompt: message, Endpoint: seatEP, Model: stepSeat.Model, OnOutput: execReq.OnOutput, OnQuestion: execReq.OnQuestion})
				}
			})
			liveSnap := s.ActiveRunOutputSnapshot(runID)
			elapsedMin := int(out.DurationMS / 60000)
			if elapsedMin == 0 && out.DurationMS > 0 {
				elapsedMin = 1
			}
			totalMinutes += elapsedMin

			var tampered []string
			if !c.ProtectedPathsAllowed() {
				tampered = diffProtectedCellPaths(workCell.Path, protectedBefore)
			}
			excerptText = strings.TrimSpace(out.Text)
			if excerptText == "" {
				excerptText = liveSnap
			}
			statusStr := "completed"
			if out.NeedsUserInput {
				statusStr = "awaiting_input"
			}
			if len(tampered) > 0 || execErr != nil {
				statusStr = "failed"
			}
			_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
				RunID:          runID,
				CaseID:         c.ID,
				TaskID:         workingSteps[i].StepID,
				SeatID:         stepSeat.SeatID,
				SessionID:      stepSessID,
				Delegate:       stepSeat.Delegate,
				Zone:           stepSeat.Zone,
				Mode:           "execute",
				Status:         statusStr,
				RequestSummary: workingSteps[i].Title,
				RequestPrompt:  stepPrompt,
				Excerpt:        excerptText,
				TokensUsed:     out.TokensUsed,
				CacheUsage:     out.CacheUsage,
				DurationMS:     out.DurationMS,
			})
			stillAssigned := false
			for _, step := range s.ListCaseSteps(c.ID, c.Zone, c.Zone) {
				if step.StepID == workingSteps[i].StepID {
					stillAssigned = step.Status == "in_progress" && step.AssignedSeat == stepSeatID && step.AssignedSession == stepSessID
					workingSteps[i].Todos = step.Todos
					break
				}
			}
			interrupted := execCtx.Err() != nil && ctx.Err() == nil
			if len(tampered) == 0 && execErr == nil {
				markStepOnboardingDelivered()
				markStepInstDelivered()
				s.markCaseSteeringApplied(c.ID, stepSeat.Zone, runID)
			}
			stepWorktreeClosed = s.runWorktreeClosed(runID)
			finishRun()

			if len(tampered) > 0 {
				release()
				workingSteps[i].Status = "failed"
				_, _ = saveProgress()
				escRes, _ := s.escalateAutonomousSolveFailure(ctx, c, stepSeat, stepSessID, totalMinutes, "보호 경로 변조 감지: "+strings.Join(tampered, ", "))
				return escRes, fmt.Errorf("protected cell paths tampered during step %s: %v", workingSteps[i].StepID, tampered)
			}
			if ctx.Err() != nil {
				release()
				bgCtx, bgCancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer bgCancel()
				_, _ = s.pauseCaseForShutdown(bgCtx, c, stepSeatID, stepSessID, totalMinutes, ShutdownPauseReason, liveSnap)
				return AutonomousSolveResult{}, ctx.Err()
			}
			if fresh, err := s.LoadCase(ctx, c.ID); err != nil {
				release()
				return AutonomousSolveResult{}, err
			} else if fresh.Aborted || hasUnresolvedBlockingDecision(fresh) {
				release()
				return AutonomousSolveResult{CaseID: c.ID, SeatID: stepSeatID, SessionID: stepSessID, Mode: "execute", Output: out.Text, ResultingHillState: fresh.State, Steps: s.ListCaseSteps(c.ID, c.Zone, c.Zone)}, nil
			}
			if !stillAssigned {
				stepReassigned = true
				break
			}
			if execErr != nil {
				release()
				if interrupted {
					return AutonomousSolveResult{}, fmt.Errorf("%w: %v", ErrManagerInterrupted, execErr)
				}
				if errors.Is(execErr, errCaseTimeExhausted) {
					return s.pauseForCaseTime(ctx, c, stepSeatID, stepSessID, c.Appetite.MaxMinutes-c.Appetite.SpentMinutes)
				}
				workingSteps[i].Status = "failed"
				_, _ = saveProgress()
				return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, stepSessID, totalMinutes, fmt.Sprintf("단계 %d(%s) 실행 오류: %v", i+1, stepSeat.SeatID, execErr))
			}
			// A nudge can arrive during any step (including the final step). Consume it in the
			// same checkout and session before committing, merging, or finalizing the step.
			if !out.NeedsUserInput && stepTurn < maxFollowUpNudgeTurns && s.hasPendingCaseSteering(c.ID, stepSeat.Zone, stepSeat.SeatID, stepSessID, stepOwnedRunIDs) {
				continue
			}
			break
		}
		s.releaseSteeringLoopRuns(stepOwnedRunIDs)
		if stepReassigned {
			release()
			continue
		}

		waiting := out.NeedsUserInput
		var incompleteReason string
		assessTurn := func(changed bool) {
			if !waiting {
				waiting, incompleteReason = s.assessCaseTurn(ctx, c, stepPrompt, excerptText, workingSteps[i:i+1], changed, completionWorkflowContext{
					WorktreeClosed: stepWorktreeClosed,
					AutoPREnabled:  stepUsePR,
				}, &out)
				if !waiting && incompleteReason == "" {
					incompleteReason = unfinishedTodoReason(workingSteps[i].Todos)
				}
			}
		}
		folderChanged := false
		if folderBefore != "" {
			after, err := s.cells.TreeHash(ctx, workCell.Path)
			if err != nil {
				release()
				return AutonomousSolveResult{}, err
			}
			folderChanged = after != folderBefore
		}
		if !(canWrite && workCell.RepoBacked) {
			assessTurn(folderChanged)
			if stepSeat.Folder != "" && !waiting && incompleteReason == "" && (condition == "go-test" || condition == "change+go-test") {
				if err := s.runStepTests(ctx, workCell, workingSteps[i].StepID); err != nil {
					incompleteReason = err.Error()
				}
			}
		}
		var stepMergeSHA string
		if canWrite && workCell.RepoBacked {
			cleanEphemeralHarnessBookkeeping(workCell.Path)
			committedCell, changed, cErr := s.cells.CommitWorkCell(ctx, workCell, fmt.Sprintf("nerv(%s/%s): %s", c.ID, workingSteps[i].StepID, compactOneLineTitle(workingSteps[i].Title, 56)))
			if cErr != nil {
				release()
				workingSteps[i].Status = "failed"
				_, _ = saveProgress()
				return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, stepSessID, totalMinutes, fmt.Sprintf("작업공간 커밋 오류: %v", cErr))
			}
			hasChanges := cellHasCommittedChanges(committedCell, changed)
			assessTurn(hasChanges)
			if (waiting || incompleteReason != "") && changed {
				if err := checkpoint.record(ctx, s, c, committedCell); err != nil {
					release()
					return AutonomousSolveResult{}, err
				}
			}
			if !waiting && !hasChanges && condition == "go-test" {
				verifyErr := s.checkStepTests(ctx, committedCell, workingSteps[i].StepID)
				if verifyErr != nil {
					release()
					return s.incompleteCaseTurn(ctx, c, stepSeatID, stepSessID, totalMinutes, verifyErr.Error(), out.Text)
				}
			}
			if incompleteReason == "" && !waiting && hasChanges && strings.TrimSpace(committedCell.HeadSHA) != "" {
				if stepUsePR {
					if condition == "go-test" || condition == "change+go-test" {
						if testErr := s.checkStepTests(ctx, committedCell, workingSteps[i].StepID); testErr != nil {
							saveErr := checkpoint.record(ctx, s, c, committedCell)
							release()
							if saveErr != nil {
								return AutonomousSolveResult{}, saveErr
							}
							return s.incompleteCaseTurn(ctx, c, stepSeatID, stepSessID, totalMinutes, testErr.Error(), out.Text)
						}
					}
					createdPR, prErr := s.deliverCasePR(ctx, c, stepSeat, stepSessID, workingSteps[i].StepID, committedCell, stepTargetBranch, excerptText, stepPRConn, stepPRCreator)
					if prErr != nil {
						release()
						workingSteps[i].Status = "failed"
						_, _ = saveProgress()
						return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, stepSessID, totalMinutes, prErr.Error())
					}
					if checkpoint.Head != "" {
						if err := checkpoint.record(ctx, s, c, port.Cell{}); err != nil {
							release()
							return AutonomousSolveResult{}, err
						}
					}
					_ = s.cells.Cleanup(context.WithoutCancel(ctx), committedCell)
					stepMergeSHA = committedCell.HeadSHA
					lastMergeSHA = committedCell.HeadSHA
					lastPRURL = createdPR.URL
					prHeadByRepo[stepSeat.RepoID] = committedCell.HeadSHA
				} else {
					integCell, iErr := s.createRepoIntegrationCell(ctx, stepSeat.RepoID, c.ID, stepTargetBranch)
					if iErr != nil {
						release()
						workingSteps[i].Status = "failed"
						_, _ = saveProgress()
						return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, stepSessID, totalMinutes, fmt.Sprintf("통합 작업공간 생성 오류: %v", iErr))
					}
					mergedHead, mErr := s.cells.MergeIntoIntegration(ctx, integCell, committedCell.HeadSHA, fmt.Sprintf("nerv(%s/%s): integrate %s", c.ID, workingSteps[i].StepID, stepSeat.SeatID))
					_ = s.cells.Cleanup(ctx, integCell)
					if mErr != nil {
						release()
						workingSteps[i].Status = "failed"
						_, _ = saveProgress()
						return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, stepSessID, totalMinutes, fmt.Sprintf("브랜치 병합 충돌 또는 오류: %v", mErr))
					}
					if condition == "go-test" || condition == "change+go-test" {
						candidate := committedCell
						candidate.HeadSHA = mergedHead
						if testErr := s.checkStepTests(ctx, candidate, workingSteps[i].StepID); testErr != nil {
							saveErr := checkpoint.record(ctx, s, c, committedCell)
							release()
							if saveErr != nil {
								return AutonomousSolveResult{}, saveErr
							}
							return s.incompleteCaseTurn(ctx, c, stepSeatID, stepSessID, totalMinutes, testErr.Error(), out.Text)
						}
					}
					if aErr := s.advanceRepoBranch(ctx, stepSeat.RepoID, stepTargetBranch, mergedHead); aErr != nil {
						release()
						workingSteps[i].Status = "failed"
						_, _ = saveProgress()
						return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, stepSessID, totalMinutes, fmt.Sprintf("대상 브랜치(%s) 반영 오류: %v", stepTargetBranch, aErr))
					}
					if checkpoint.Head != "" {
						if err := checkpoint.record(ctx, s, c, port.Cell{}); err != nil {
							release()
							return AutonomousSolveResult{}, err
						}
					}
					stepMergeSHA = mergedHead
					lastMergeSHA = mergedHead
				}
			}
		}
		release()

		if incompleteReason != "" {
			return s.incompleteCaseTurn(ctx, c, stepSeatID, stepSessID, totalMinutes, incompleteReason, excerptText)
		}
		if waiting {
			clarifyText := excerptText
			if out.QuestionText != "" {
				clarifyText = out.QuestionText
			}
			if err := s.EscalateCaseForAgentClarify(ctx, c.ID, stepSeat.SeatID, stepSessID, totalMinutes, clarifyText, caseflow.NativeQuestionRef{NextTurn: true, SessionID: stepSessID, RunID: runID, StepID: workingSteps[i].StepID}); err != nil {
				return AutonomousSolveResult{}, err
			}
			return AutonomousSolveResult{
				CaseID:             c.ID,
				SeatID:             stepSeat.SeatID,
				SessionID:          stepSessID,
				Mode:               "execute",
				Output:             out.Text,
				MergeCommitSHA:     lastMergeSHA,
				ResultingHillState: caseflow.BlockedOnDecision,
				Steps:              s.ListCaseSteps(c.ID, c.Zone, c.Zone),
			}, nil
		}
		if (condition == "go-test" && !(canWrite && (workCell.RepoBacked || stepSeat.Folder != ""))) || (needsChange && stepMergeSHA == "" && !folderChanged) || (condition == "report" && strings.TrimSpace(excerptText) == "") || (condition == "" && strings.TrimSpace(excerptText) == "" && stepMergeSHA == "") {
			return s.incompleteCaseTurn(ctx, c, stepSeatID, stepSessID, totalMinutes, "단계 완료 조건을 충족하는 결과가 없습니다: "+workingSteps[i].Title, out.Text)
		}
		workingSteps[i].Status = "done"
		if _, err := saveProgress(); err != nil {
			return AutonomousSolveResult{}, err
		}
		if excerptText != "" {
			outputs = append(outputs, fmt.Sprintf("[%s / %s] %s", stepSeat.SeatID, workingSteps[i].Title, excerptText))
			prevSummary = fmt.Sprintf("[%s] %s: %s", stepSeat.SeatID, workingSteps[i].Title, compactOneLineTitle(excerptText, 400))
		}
	}

	doneBytes, _ := json.Marshal(hillMovedPayload{
		From:            caseflow.CellRunning,
		To:              caseflow.Verified,
		SpentMinutes:    totalMinutes,
		AssignedSeat:    lastSeatID,
		AssignedSession: lastSessID,
		Reason:          "multi-seat step execution completed",
	})
	if _, err := s.store.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.HillMoved,
		CaseID: c.ID,
		Zone:   c.Zone,
		Actor:  ledger.Actor{Kind: "coordinator", ID: "nerv"},
		Data:   doneBytes,
	}); err != nil {
		return AutonomousSolveResult{}, err
	}
	return AutonomousSolveResult{
		CaseID:             c.ID,
		SeatID:             lastSeatID,
		SessionID:          lastSessID,
		Mode:               "execute",
		Output:             strings.Join(outputs, "\n\n"),
		MergeCommitSHA:     lastMergeSHA,
		PullRequestURL:     lastPRURL,
		ResultingHillState: caseflow.Verified,
		Steps:              s.ListCaseSteps(c.ID, c.Zone, c.Zone),
	}, nil
}

func (s *Service) checkStepTests(ctx context.Context, source port.Cell, step string) error {
	if s.runners == nil {
		return errors.New("검증 러너가 연결되지 않았습니다")
	}
	verify, err := s.cells.CreateVerifyCell(ctx, source)
	if err != nil {
		return err
	}
	defer s.cells.Cleanup(ctx, verify)
	return s.runStepTests(ctx, verify, step)
}

func (s *Service) runStepTests(ctx context.Context, cell port.Cell, step string) error {
	if s.runners == nil {
		return errors.New("검증 러너가 연결되지 않았습니다")
	}
	checks, err := s.runners.RunTaskChecks(ctx, cell.Path, pact.Task{TaskID: step, Zone: cell.Zone, VerifyCmds: []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "."}}})
	if err != nil {
		return err
	}
	if len(checks) != 1 || !checks[0].Passed {
		return errors.New("go-test 검증을 통과하지 못했습니다")
	}
	return nil
}

// RequestProtectedPathsApproval creates a high-risk `protected_paths` decision card in the
// Manager Decision Inbox so an operator can explicitly authorize writes to protected harness/CI
// paths (such as `.github/workflows`) for a secure-zone case's autonomous execution.
func (s *Service) RequestProtectedPathsApproval(ctx context.Context, caseID, reason string) (caseflow.DecisionItem, error) {
	c, err := s.LoadCase(ctx, strings.TrimSpace(caseID))
	if err != nil {
		return caseflow.DecisionItem{}, err
	}
	if c.Zone != zone.Secure {
		return caseflow.DecisionItem{}, errors.New("보호 경로 쓰기 예외는 보안 구역(secure) 케이스에서만 요청할 수 있습니다")
	}
	if c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified {
		return caseflow.DecisionItem{}, fmt.Errorf("케이스 %s는 이미 종료 상태(%s)입니다", c.ID, c.State)
	}
	for _, d := range c.Decisions {
		if d.Kind == caseflow.KindProtectedPaths && (d.Resolved && d.IsApprovalOption(d.SelectedOption) || !d.Resolved) {
			return d, nil
		}
	}
	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		cleanReason = "CI 워크플로(.github/workflows) 등 보호 경로 파일 생성 또는 수정 필요"
	}
	decID := "dec_protected_paths_" + strings.ToLower(c.ID)
	if _, exists := c.Decisions[decID]; exists {
		decID = fmt.Sprintf("dec_protected_paths_%s_%d", strings.ToLower(c.ID), time.Now().Unix())
	}
	dec := caseflow.DecisionItem{
		DecisionID:     decID,
		Zone:           zone.Secure,
		RefID:          c.ID,
		CaseID:         c.ID,
		Kind:           caseflow.KindProtectedPaths,
		RiskTier:       caseflow.RiskHigh,
		BlockingCase:   false,
		Headline:       fmt.Sprintf("보호 경로 쓰기 예외 승인: %s (%s)", c.ID, compactOneLineTitle(c.Goal, 80)),
		BlockingImpact: "승인 전까지 OS 샌드박스가 .github/workflows, .git, .nerv 등 보호 경로 쓰기를 차단합니다",
		TriedAndEvidence: []string{
			fmt.Sprintf("대상 케이스: %s — %s", c.ID, compactOneLineTitle(c.Goal, 160)),
			"요청 사유: " + compactOneLineTitle(cleanReason, 240),
			"보안 주의: 승인 시 이 케이스의 자율 수행 세션에서 .github/workflows 등 보호 경로 쓰기가 허용됩니다. PR/커밋 변경 범위를 반드시 검토하세요.",
		},
		Options: []caseflow.DecisionOption{
			{
				OptionID:        "approve_protected_paths",
				Label:           "이 케이스의 보호 경로 쓰기 허용",
				ExpectedOutcome: fmt.Sprintf("%s 자율 수행에서 .github/workflows 등 보호 경로 쓰기를 허용합니다", c.ID),
				Risk:            "CI 워크플로 또는 설정 파일 변경이 가능해지므로 PR 검토가 필수입니다",
			},
			{
				OptionID:        "reject_protected_paths",
				Label:           "거부 — 보호 경로 쓰기 차단 유지",
				ExpectedOutcome: "샌드박스 보호 경로 차단을 그대로 유지합니다",
				Risk:            "보호 경로 파일은 운영자가 직접 추가해야 합니다",
			},
		},
		ApproveOptions: []string{"approve_protected_paths"},
		SystemActions:  []string{"defer"},
		Recommendation: "",
	}
	if err := c.RequestDecision(dec); err != nil {
		return caseflow.DecisionItem{}, err
	}
	raw, err := json.Marshal(c.Decisions[decID])
	if err != nil {
		return caseflow.DecisionItem{}, err
	}
	if _, err := s.store.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.DecisionRequested,
		CaseID: c.ID,
		Zone:   c.Zone,
		Actor:  ledger.Actor{Kind: "manager", ID: "local"},
		Data:   raw,
	}); err != nil {
		return caseflow.DecisionItem{}, err
	}
	return c.Decisions[decID], nil
}

// ShutdownPauseReason is recorded on HillMoved when a running case is paused cleanly during server shutdown.
const ShutdownPauseReason = "서버 종료 또는 요청 취소로 중단됨 — 재개 가능"

// ShutdownQueueReason is recorded on HillMoved when a queued auto-solve case is persisted during server shutdown.
const ShutdownQueueReason = "서버 종료로 대기열 일시 중단됨 — 재개 가능"

// PauseQueuedCaseForShutdown persists a queued autonomous-solve case into the case ledger during
// server shutdown so ResumeShutdownPausedCases can safely re-enqueue it on the next startup.
func (s *Service) PauseQueuedCaseForShutdown(ctx context.Context, caseID, seat, session string) error {
	c, err := s.LoadCase(ctx, caseID)
	if err != nil || c == nil {
		return err
	}
	if c.Aborted || c.State == caseflow.Verified || c.State == caseflow.Closed || c.State == caseflow.BlockedOnDecision || hasUnresolvedBlockingDecision(c) {
		return nil
	}
	if s.GetCaseArchive(c.ID, zone.Secure, c.Zone).Archived {
		return nil
	}
	seat = strings.TrimSpace(seat)
	if seat == "" {
		seat = strings.TrimSpace(c.AssignedSeat)
	}
	if seat == "" {
		return nil
	}
	session = strings.TrimSpace(session)
	if session == "" {
		session = strings.TrimSpace(c.AssignedSession)
	}
	data, err := json.Marshal(hillMovedPayload{
		From:            c.State,
		To:              caseflow.Coordinating,
		AssignedSeat:    seat,
		AssignedSession: session,
		Reason:          ShutdownQueueReason,
	})
	if err != nil {
		return err
	}
	_, err = s.store.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.HillMoved,
		CaseID: c.ID,
		Zone:   c.Zone,
		Actor:  ledger.Actor{Kind: "coordinator", ID: "nerv"},
		Data:   data,
	})
	return err
}

// ListShutdownPausedCases returns active, non-archived cases whose latest HillMoved transition
// paused execution or queued execution due to server shutdown so the web server can auto-resume them on startup.
func (s *Service) ListShutdownPausedCases(ctx context.Context) ([]*caseflow.Case, error) {
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return nil, err
	}
	slices.Sort(ids)
	var out []*caseflow.Case
	for _, id := range ids {
		evs, err := s.store.ReadCase(ctx, id, 0)
		if err != nil || len(evs) == 0 {
			continue
		}
		c, err := s.LoadCase(ctx, id)
		if err != nil || c == nil || c.Aborted || c.State != caseflow.Coordinating {
			continue
		}
		if strings.TrimSpace(c.AssignedSeat) == "" || hasUnresolvedBlockingDecision(c) {
			continue
		}
		if s.GetCaseArchive(c.ID, zone.Secure, c.Zone).Archived {
			continue
		}
		var lastMove *hillMovedPayload
		for i := len(evs) - 1; i >= 0; i-- {
			if evs[i].Type == ledger.HillMoved {
				var p hillMovedPayload
				if json.Unmarshal(evs[i].Data, &p) == nil {
					lastMove = &p
				}
				break
			}
		}
		if lastMove == nil {
			continue
		}
		if (lastMove.From == caseflow.CellRunning && lastMove.To == caseflow.Coordinating && lastMove.Reason == ShutdownPauseReason) ||
			(lastMove.To == caseflow.Coordinating && lastMove.Reason == ShutdownQueueReason) {
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *Service) pauseCaseForShutdown(ctx context.Context, c *caseflow.Case, seat, session string, minutes int, reason, output string) (AutonomousSolveResult, error) {
	reason = s.redactObservabilityText(reason)
	steps := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
	for i := range steps {
		if steps[i].AssignedSeat == seat && steps[i].AssignedSession == session && steps[i].Status == "in_progress" {
			steps[i].Status = "pending"
			steps[i].Detail = compactOneLineTitle(reason, 160)
			if _, err := s.SaveCaseSteps(c.ID, c.Zone, steps); err != nil {
				return AutonomousSolveResult{}, err
			}
			break
		}
	}
	data, err := json.Marshal(hillMovedPayload{From: caseflow.CellRunning, To: caseflow.Coordinating, SpentMinutes: minutes, AssignedSeat: seat, AssignedSession: session, Reason: reason})
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	_, err = s.store.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.HillMoved, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: data})
	return AutonomousSolveResult{CaseID: c.ID, SeatID: seat, SessionID: session, Mode: "execute", Output: output, Steps: s.ListCaseSteps(c.ID, c.Zone, c.Zone), ResultingHillState: caseflow.Coordinating}, err
}

func (s *Service) incompleteCaseTurn(ctx context.Context, c *caseflow.Case, seat, session string, minutes int, reason, output string) (AutonomousSolveResult, error) {
	reason = s.redactObservabilityText(reason)
	stepID := "case_solve"
	steps := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
	for i := range steps {
		if steps[i].AssignedSeat == seat && steps[i].AssignedSession == session && steps[i].Status == "in_progress" {
			stepID = steps[i].StepID
			steps[i].Status = "pending"
			steps[i].Detail = compactOneLineTitle(reason, 160)
			if _, err := s.SaveCaseSteps(c.ID, c.Zone, steps); err != nil {
				return AutonomousSolveResult{}, err
			}
			break
		}
	}
	if err := s.EscalateCaseForAgentClarify(ctx, c.ID, seat, session, minutes, reason, caseflow.NativeQuestionRef{
		NextTurn:  true,
		SessionID: session,
		StepID:    stepID,
	}); err != nil {
		return AutonomousSolveResult{}, err
	}
	return AutonomousSolveResult{
		CaseID:             c.ID,
		SeatID:             seat,
		SessionID:          session,
		Mode:               "execute",
		Output:             output,
		Steps:              s.ListCaseSteps(c.ID, c.Zone, c.Zone),
		ResultingHillState: caseflow.BlockedOnDecision,
	}, nil
}

var errCaseTimeExhausted = errors.New("케이스 실행 시간 예산을 모두 사용했습니다")

func (s *Service) pauseForCaseTime(ctx context.Context, c *caseflow.Case, seat, session string, spent int) (AutonomousSolveResult, error) {
	fresh, events, err := s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	result := AutonomousSolveResult{CaseID: c.ID, SeatID: seat, SessionID: session, ResultingHillState: fresh.State}
	if hasUnresolvedBlockingDecision(fresh) || fresh.Aborted {
		return result, nil
	}
	decision := caseflow.DecisionItem{
		DecisionID:       fmt.Sprintf("dec_time_%s_%x", c.ID, time.Now().UnixNano()),
		CaseID:           c.ID,
		Zone:             c.Zone,
		Kind:             caseflow.KindBudgetTripped,
		RefID:            "autonomous_time",
		BlockingCase:     true,
		RiskTier:         caseflow.RiskLow,
		Headline:         fmt.Sprintf("케이스 %s 실행 시간 예산 소진", c.ID),
		BlockingImpact:   "시간을 연장하면 기존 담당 세션에서 작업을 재개합니다",
		TriedAndEvidence: []string{fmt.Sprintf("누적 사용 %d분 / 승인된 시간 %d분", fresh.Appetite.SpentMinutes+spent, fresh.Appetite.MaxMinutes)},
		Options:          []caseflow.DecisionOption{{OptionID: "extend_15m", Label: "시간 예산 15분 연장 후 재개", ExpectedOutcome: "연장된 시간으로 작업을 이어갑니다", Risk: "추가 실행 시간 사용"}},
		ApproveOptions:   []string{"extend_15m"},
		SystemActions:    []string{"defer", "abort_case"},
		Recommendation:   "extend_15m",
	}
	card, _ := json.Marshal(decision)
	move, _ := json.Marshal(hillMovedPayload{From: fresh.State, To: caseflow.BlockedOnDecision, ResumeTarget: caseflow.Coordinating, SpentMinutes: spent, AssignedSeat: seat, AssignedSession: session, Reason: errCaseTimeExhausted.Error()})
	actor := ledger.Actor{Kind: "coordinator", ID: "nerv"}
	err = s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, ledger.Event{Type: ledger.DecisionRequested, CaseID: c.ID, Zone: c.Zone, Actor: actor, Data: card}, ledger.Event{Type: ledger.HillMoved, CaseID: c.ID, Zone: c.Zone, Actor: actor, Data: move})
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	result.ResultingHillState = caseflow.BlockedOnDecision
	return result, nil
}

func (s *Service) escalateAutonomousSolveFailure(
	ctx context.Context,
	c *caseflow.Case,
	seat archetype.Seat,
	sessID string,
	spentMin int,
	reason string,
) (AutonomousSolveResult, error) {
	curSteps := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
	for i := range curSteps {
		if curSteps[i].Status == "in_progress" {
			curSteps[i].Status = "failed"
			curSteps[i].Detail = compactOneLineTitle(reason, 120)
		}
	}
	if len(curSteps) > 0 {
		_, _ = s.SaveCaseSteps(c.ID, c.Zone, curSteps)
	}

	decID := fmt.Sprintf("dec_solve_%s_%x", strings.ToLower(sanitizeSeatFilename(c.ID)), time.Now().UTC().UnixNano())
	dec := caseflow.DecisionItem{
		DecisionID:       decID,
		Zone:             c.Zone,
		CaseID:           c.ID,
		Kind:             caseflow.KindRetriesExhausted,
		RiskTier:         caseflow.RiskLow,
		BlockingCase:     true,
		Headline:         fmt.Sprintf("케이스 %s 자율 수행 중 관리자 확인 필요 (%s)", c.ID, seat.SeatID),
		BlockingImpact:   "확인 또는 추가 지시 전까지 케이스 자동 진행을 보류합니다",
		TriedAndEvidence: []string{s.redactObservabilityText(reason)},
		Options: []caseflow.DecisionOption{
			{OptionID: "retry_autonomous", Label: "(권장) 다시 시도 허용", ExpectedOutcome: "케이스 잠금을 해제하고 담당 에이전트 실행을 재개할 수 있습니다", Risk: "추가 토큰 소모"},
		},
		ApproveOptions: []string{"retry_autonomous"},
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: "retry_autonomous",
	}
	decBytes, _ := json.Marshal(dec)
	mvBytes, _ := json.Marshal(hillMovedPayload{
		From:            caseflow.CellRunning,
		To:              caseflow.BlockedOnDecision,
		ResumeTarget:    caseflow.Coordinating,
		SpentMinutes:    spentMin,
		AssignedSeat:    seat.SeatID,
		AssignedSession: sessID,
		Reason:          "autonomous solve escalated to decision inbox",
	})
	_, _ = s.store.AppendCase(ctx, c.ID,
		ledger.Event{Type: ledger.DecisionRequested, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: decBytes},
		ledger.Event{Type: ledger.HillMoved, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvBytes},
	)
	return AutonomousSolveResult{
		CaseID:             c.ID,
		SeatID:             seat.SeatID,
		SessionID:          sessID,
		Mode:               "execute",
		ResultingHillState: caseflow.BlockedOnDecision,
		Steps:              s.ListCaseSteps(c.ID, c.Zone, c.Zone),
	}, errors.New(reason)
}

func (s *Service) formatLinkedCaseIssueContext(ctx context.Context, c *caseflow.Case, seatZone zone.Zone) string {
	if c == nil {
		return ""
	}
	allIssues, err := s.ListIssues(ctx, seatZone)
	if err != nil || len(allIssues) == 0 {
		return ""
	}
	feedbackList, _ := s.ListFeedback(ctx, seatZone)
	feedbackByID := make(map[string]delivery.Feedback, len(feedbackList))
	for _, fb := range feedbackList {
		feedbackByID[fb.FeedbackID] = fb
	}
	ids := make([]string, 0, len(allIssues))
	for id, iss := range allIssues {
		if iss.ActiveCaseID == c.ID && zone.CanFlowDirect(iss.Zone, seatZone) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return ""
	}
	slices.Sort(ids)
	var b strings.Builder
	b.WriteString("연결된 이슈 상세:")
	for _, id := range ids {
		iss := allIssues[id]
		b.WriteString("\n- ")
		b.WriteString(iss.IssueID)
		if iss.ExternalRef != "" {
			b.WriteString(" [")
			b.WriteString(iss.ExternalRef)
			b.WriteString("]")
		}
		b.WriteString(": ")
		b.WriteString(strings.TrimSpace(iss.Title))
		canIncludeBody := iss.Zone == zone.Secure || seatZone == zone.Open || !iss.IsTainted(feedbackByID)
		if body := strings.TrimSpace(iss.Body); body != "" && canIncludeBody {
			b.WriteString("\n  원문:\n  ")
			b.WriteString(strings.ReplaceAll(body, "\n", "\n  "))
		}
		if len(iss.Comments) > 0 && canIncludeBody {
			b.WriteString("\n  댓글:")
			for _, cm := range iss.Comments {
				author := strings.TrimSpace(cm.Author)
				if author == "" {
					author = "unknown"
				}
				b.WriteString("\n  - [")
				b.WriteString(author)
				if ts := strings.TrimSpace(cm.CreatedAt); ts != "" {
					b.WriteString(" @ ")
					b.WriteString(ts)
				}
				b.WriteString("] ")
				b.WriteString(strings.ReplaceAll(strings.TrimSpace(cm.Body), "\n", "\n    "))
			}
		}
	}
	return b.String()
}

// EscalateCaseForAgentClarify raises a `KindAgentClarify` blocking Decision Inbox card whenever an assigned
// agent pauses waiting for human input, clarification, or confirmation without modifying repository files.
func (s *Service) EscalateCaseForAgentClarify(
	ctx context.Context,
	caseID, seatID, sessID string,
	spentMin int,
	agentReply string,
	refs ...caseflow.NativeQuestionRef,
) error {
	c, err := s.LoadCase(ctx, caseID)
	if err != nil || c == nil {
		return err
	}
	if c.Aborted || c.State == caseflow.Verified || c.State == caseflow.Closed || hasUnresolvedBlockingDecision(c) {
		return nil
	}
	excerpt := strings.TrimSpace(s.redactObservabilityText(agentReply))
	if excerpt == "" {
		excerpt = "담당 에이전트가 추가 확인 또는 지시를 요청하며 대기 중입니다."
	}
	decID := fmt.Sprintf("dec_clarify_%s_%x", strings.ToLower(sanitizeSeatFilename(c.ID)), time.Now().UTC().UnixNano()&0xffffff)
	ref := caseflow.NativeQuestionRef{
		NextTurn:  true,
		StepID:    "case_solve",
		SessionID: sessID,
	}
	if len(refs) == 1 {
		ref = refs[0]
		ref.NextTurn = true
		if strings.TrimSpace(ref.SessionID) == "" {
			ref.SessionID = sessID
		}
	}

	var opts []caseflow.DecisionOption
	var approveOpts []string
	if extracted := s.extractClarifyChoicesWithJudge(ctx, c.Zone, c.Goal, excerpt); len(extracted) > 0 {
		for i, label := range extracted {
			optID := fmt.Sprintf("answer_%d", i+1)
			opts = append(opts, caseflow.DecisionOption{
				OptionID: optID,
				Label:    label,
			})
			approveOpts = append(approveOpts, optID)
		}
	}
	opts = append(opts,
		caseflow.DecisionOption{
			OptionID: "answer_text",
			Label:    "직접 답변 입력 후 재개",
		},
		caseflow.DecisionOption{
			OptionID: "resume_autonomous",
			Label:    "추가 답변 없이 그대로 재개",
		},
		caseflow.DecisionOption{
			OptionID: "complete_without_changes",
			Label:    "코드 변경 없이 완료 처리",
		},
	)
	approveOpts = append(approveOpts, "answer_text", "resume_autonomous", "complete_without_changes")

	dec := caseflow.DecisionItem{
		DecisionID:       decID,
		Zone:             c.Zone,
		CaseID:           c.ID,
		Kind:             caseflow.KindAgentClarify,
		RiskTier:         caseflow.RiskLow,
		RefID:            seatID,
		BlockingCase:     true,
		NativeQuestion:   &ref,
		Headline:         fmt.Sprintf("담당 에이전트(%s) 확인 요청: %s", seatID, compactOneLineTitle(c.Goal, 72)),
		BlockingImpact:   "답변을 선택하거나 직접 입력하면 같은 세션에서 자율 수행이 이어집니다",
		TriedAndEvidence: []string{excerpt},
		Options:          opts,
		ApproveOptions:   approveOpts,
		SystemActions:    []string{"defer", "abort_case"},
		Recommendation:   "answer_text",
	}
	decBytes, _ := json.Marshal(dec)
	mvBytes, _ := json.Marshal(hillMovedPayload{
		From:            c.State,
		To:              caseflow.BlockedOnDecision,
		ResumeTarget:    caseflow.Coordinating,
		SpentMinutes:    spentMin,
		AssignedSeat:    seatID,
		AssignedSession: sessID,
		Reason:          "agent paused awaiting operator input in decision inbox",
	})
	_, appendErr := s.store.AppendCase(ctx, c.ID,
		ledger.Event{Type: ledger.DecisionRequested, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: decBytes},
		ledger.Event{Type: ledger.HillMoved, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvBytes},
	)
	return appendErr
}

func (s *Service) extractClarifyChoicesWithJudge(ctx context.Context, z zone.Zone, goal, excerpt string) []string {
	j := s.judgeFor(z)
	if j == nil || strings.TrimSpace(excerpt) == "" {
		return nil
	}
	jCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	prompt := "Extract 2 to 3 concise, concrete action choices for the manager in the same language as the agent message (Korean if Korean). Put each choice label (max 80 chars, no leading numbering) as a string in the 'ids' array. If no clear discrete choices are implied, return an empty ids array."
	res, err := j.Judge(jCtx, prompt, map[string]any{
		"goal":          compactOneLineTitle(goal, 160),
		"agent_message": excerpt,
	})
	if err != nil || len(res.IDs) == 0 {
		return nil
	}
	seen := make(map[string]bool, 3)
	out := make([]string, 0, 3)
	for _, raw := range res.IDs {
		clean := compactOneLineTitle(raw, 96)
		if clean == "" || seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
		if len(out) >= 3 {
			break
		}
	}
	return out
}

// ResolveDefaultBranchForRepo inspects the configured Git repository for `repoID` (or `"default"`) to determine
// its real local integration branch (`origin/HEAD` -> `main` / `master` / `dev` / `develop` -> checked-out branch),
// avoiding hardcoded `"main"` failures on repositories whose primary branch is `dev` or a release branch.
func (s *Service) ResolveDefaultBranchForRepo(repoID string) string {
	repoPath := ""
	cleanID := strings.TrimSpace(repoID)
	if cleanID != "" && s.repos != nil {
		repoPath = strings.TrimSpace(s.repos[cleanID])
	}
	if cleanID != "" && repoPath == "" {
		if roots, ok := s.cells.(interface{ RepositoryRoot(string) string }); ok {
			repoPath = roots.RepositoryRoot(cleanID)
		}
	}
	if repoPath == "" && s.repos != nil {
		repoPath = strings.TrimSpace(s.repos["default"])
	}
	if repoPath == "" && s.repos != nil && len(s.repos) == 1 {
		for _, p := range s.repos {
			repoPath = strings.TrimSpace(p)
		}
	}
	if repoPath == "" {
		return "main"
	}
	hasLocalBranch := func(branch string) bool {
		if strings.TrimSpace(branch) == "" {
			return false
		}
		cmd := exec.Command("git", "-C", repoPath, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
		return cmd.Run() == nil
	}
	if symOut, err := exec.Command("git", "-C", repoPath, "symbolic-ref", "-q", "refs/remotes/origin/HEAD").Output(); err == nil {
		sym := strings.TrimSpace(string(symOut))
		if br, ok := strings.CutPrefix(sym, "refs/remotes/origin/"); ok && hasLocalBranch(br) {
			return br
		}
	}
	for _, cand := range []string{"main", "master", "dev", "develop"} {
		if hasLocalBranch(cand) {
			return cand
		}
	}
	if curOut, err := exec.Command("git", "-C", repoPath, "symbolic-ref", "--short", "-q", "HEAD").Output(); err == nil {
		if cur := strings.TrimSpace(string(curOut)); cur != "" && hasLocalBranch(cur) {
			return cur
		}
	}
	return "main"
}

// RepoDefaultBranches returns a map of configured repo_id -> resolved default local branch for UI prefill.
func (s *Service) RepoDefaultBranches(readerZone zone.Zone) map[string]string {
	out := make(map[string]string)
	if readerZone != zone.Secure || s.repos == nil {
		return out
	}
	for id := range s.repos {
		if strings.TrimSpace(id) == "" {
			continue
		}
		out[id] = s.ResolveDefaultBranchForRepo(id)
	}
	if _, hasDefault := out["default"]; !hasDefault {
		out["default"] = s.ResolveDefaultBranchForRepo("")
	}
	return out
}

// ReconcileStalledAgentClarifyCases surfaces any previously stalled pre-Pact Case that either:
//  1. Recorded an investigation awaiting native user input without an open decision, OR
//  2. Was admitted via `case_propose -> admit_case` and stalled in `investigating` with zero outputs (e.g. when a prior
//     server build failed worktree setup on a non-`main` repository).
//
// Idempotent: once a `KindAgentClarify` decision exists on the Case, it is never re-created automatically on restart.
func (s *Service) ReconcileStalledAgentClarifyCases(ctx context.Context) error {
	if s.store == nil {
		return nil
	}
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return err
	}
	seats, _ := s.ListSeats(ctx, zone.Secure)
	for _, cid := range ids {
		c, lErr := s.LoadCase(ctx, cid)
		if lErr != nil || c == nil || c.ParentCase != "" || c.Aborted || c.AssignedSeat == "" || c.GatesTotal > 0 {
			continue
		}
		if c.State == caseflow.CellRunning && !hasUnresolvedBlockingDecision(c) {
			activeForCase := false
			for _, ar := range s.ListActiveRuns(c.Zone) {
				if ar.CaseID == c.ID {
					activeForCase = true
					break
				}
			}
			if !activeForCase {
				steps := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
				changedSteps := false
				for i := range steps {
					if steps[i].Status == "in_progress" {
						steps[i].Status = "pending"
						steps[i].Detail = "서버 재시작으로 중단됨 — 재개 가능"
						changedSteps = true
					}
				}
				if changedSteps {
					_, _ = s.SaveCaseSteps(c.ID, c.Zone, steps)
				}
				mvBytes, _ := json.Marshal(hillMovedPayload{
					From:            caseflow.CellRunning,
					To:              caseflow.Coordinating,
					AssignedSeat:    c.AssignedSeat,
					AssignedSession: c.AssignedSession,
					Reason:          stalledRunRecoveryReason,
					Interrupted:     true,
				})
				_, _ = s.store.AppendCase(ctx, c.ID, ledger.Event{
					Type:   ledger.HillMoved,
					CaseID: c.ID,
					Zone:   c.Zone,
					Actor:  ledger.Actor{Kind: "coordinator", ID: "nerv"},
					Data:   mvBytes,
				})
			}
			continue
		}
		if c.State != caseflow.Investigating && c.State != caseflow.Coordinating {
			continue
		}
		if hasUnresolvedBlockingDecision(c) {
			continue
		}
		alreadyClarified := false
		wasProposalAdmitted := false
		for _, d := range c.Decisions {
			if d.Kind == caseflow.KindAgentClarify || d.Kind == caseflow.KindRetriesExhausted {
				alreadyClarified = true
				break
			}
			if d.Kind == caseflow.KindCasePropose && d.Resolved && d.SelectedOption == "admit_case" {
				wasProposalAdmitted = true
			}
		}
		if alreadyClarified {
			continue
		}
		outs := s.CaseAgentOutputsForLoaded(c, c.Zone, nil)
		sess := strings.TrimSpace(c.AssignedSession)
		if sess == "" {
			if st, ok := seats[c.AssignedSeat]; ok {
				sess = s.preferredCaseSession(ctx, c, st)
			}
		}
		if len(outs) == 0 {
			if wasProposalAdmitted && c.State == caseflow.Investigating {
				defBr := "main"
				if st, ok := seats[c.AssignedSeat]; ok {
					defBr = s.ResolveDefaultBranchForRepo(st.RepoID)
				} else {
					defBr = s.ResolveDefaultBranchForRepo("")
				}
				msg := fmt.Sprintf("이전 자동 실행이 작업공간 기준 브랜치 준비 단계에서 중단되어 진행 기록이 없습니다. 감지된 기본 브랜치(%s)로 자율 수행을 재개하거나 케이스 상세 화면에서 대상 브랜치를 지정해 실행할 수 있습니다.", defBr)
				_ = s.EscalateCaseForAgentClarify(ctx, c.ID, c.AssignedSeat, sess, 0, msg)
			}
			continue
		}
		last := outs[len(outs)-1]
		if last.Mode != "investigate" || last.Status != "awaiting_input" {
			continue
		}
		if last.SeatID != c.AssignedSeat || (c.AssignedSession != "" && c.AssignedSession != last.SessionID) {
			continue
		}
		if strings.TrimSpace(c.AssignedSession) == "" && strings.TrimSpace(last.SessionID) != "" {
			sess = strings.TrimSpace(last.SessionID)
		}
		_ = s.EscalateCaseForAgentClarify(ctx, c.ID, c.AssignedSeat, sess, 0, last.Excerpt, caseflow.NativeQuestionRef{NextTurn: true, RunID: last.RunID, StepID: last.TaskID, SessionID: sess})
	}
	return nil
}

// cleanEphemeralHarnessBookkeeping removes untracked harness-internal bookkeeping files (such as `.magi/experience/*`
// and untracked `SESSION_SUMMARY.md` emitted automatically at Magi turn teardown) before `CommitWorkCell` so a pure
// investigation/clarification turn never produces a phantom commit on the target branch or bypasses Inbox escalation.
func cleanEphemeralHarnessBookkeeping(cellPath string) {
	if strings.TrimSpace(cellPath) == "" {
		return
	}
	if exec.Command("git", "-C", cellPath, "ls-files", "--error-unmatch", ".magi").Run() != nil {
		_ = os.RemoveAll(filepath.Join(cellPath, ".magi"))
	}
	if exec.Command("git", "-C", cellPath, "ls-files", "--error-unmatch", "SESSION_SUMMARY.md").Run() != nil {
		_ = os.Remove(filepath.Join(cellPath, "SESSION_SUMMARY.md"))
	}
}
