package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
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
	PullRequestURL     string               `json:"pull_request_url,omitempty"`
	AutoMergeResult    *CaseAutoMergeResult `json:"auto_merge_result,omitempty"`
	IssueSyncError     string               `json:"issue_sync_error,omitempty"`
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
		hasRun := slices.ContainsFunc(s.ListActiveRuns(zone.Secure), func(run ActiveRunInfo) bool { return run.CaseID == c.ID })
		if !CanArchiveCase(c, hasRun) {
			return errors.New("archive requires a non-running finalized, interrupted, verification, coordinating, or at-risk case")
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
	prep, err := s.prepareAutonomousSolveContext(ctx, req)
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	c := prep.c
	seats := prep.seats
	seat := prep.seat
	if s.IsSeatProvisionIncomplete(ctx, c.Zone, seat.SeatID) {
		return AutonomousSolveResult{}, fmt.Errorf("%w: %s", ErrSeatProvisionIncomplete, seat.SeatID)
	}
	del := prep.del
	sessID := prep.sessID
	resetFresh := prep.resetFresh

	if c.Appetite.SpentMinutes >= c.Appetite.MaxMinutes {
		return s.pauseForCaseTime(ctx, c, seat.SeatID, sessID, 0)
	}
	if prep.resetSteps {
		reseeded := ExtractAgentTodoSteps(c.Details)
		if reseeded == nil {
			reseeded = []CaseStep{}
		}
		_, _ = s.SaveCaseSteps(c.ID, c.Zone, reseeded)
	}

	if c.VerificationTarget == nil && c.RemoteHandoff == nil && strings.TrimSpace(req.ConflictHeadBranch) == "" {
		if existingSteps := s.ListCaseSteps(c.ID, c.Zone, c.Zone); hasAssignedSteps(existingSteps) {
			return s.solveCaseBySteps(ctx, c, seats, seat, sessID, req)
		}
	}

	if req.Prompt == "" && !resetFresh {
		step := "case_solve"
		if c.VerificationTarget != nil || c.RemoteHandoff != nil || !s.CanSeatExecuteCaseAutonomously(seat) {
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
	directPrompt, markOnboardingDelivered, markInstDelivered := s.buildAutonomousSolvePrompt(ctx, c, seat, sessID, req.ResetFresh, coreGoal)

	// Hard Constraint 3: Release verification cases MUST run strictly read-only (Consult mode)
	// with zero write worktrees, zero git commits, and zero auto-PR creation.
	if c.VerificationTarget != nil || c.RemoteHandoff != nil || !s.CanSeatExecuteCaseAutonomously(seat) {
		qWithIssues := coreGoal
		if det := strings.TrimSpace(c.Details); det != "" && !strings.Contains(qWithIssues, det) {
			qWithIssues += "\n\n케이스 상세 설명 및 요구사항:\n" + det
		}
		if issueCtx := s.formatLinkedCaseIssueContext(ctx, c, seat.Zone); issueCtx != "" {
			qWithIssues += "\n\n" + issueCtx
		}
		consultCtx := ctx
		if c.VerificationTarget != nil {
			vtCopy := *c.VerificationTarget
			consultCtx = WithMCPCallerScope(ctx, MCPCallerScope{
				WorkspaceID:        c.WorkspaceID,
				Role:               "operator",
				CaseID:             c.ID,
				VerificationTarget: &vtCopy,
			})
		}
		return s.solveConsultation(consultCtx, c, seat, sessID, qWithIssues)
	}

	seat, err = s.caseWorktreeSeat(ctx, seat)
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	targetBranch := strings.TrimSpace(req.TargetBranch)
	if targetBranch == "" && strings.TrimSpace(c.TargetReleaseID) != "" {
		if rels, rErr := s.ListReleases(ctx, zone.Secure); rErr == nil {
			if rel, ok := rels[strings.TrimSpace(c.TargetReleaseID)]; ok {
				if rb := rel.EffectiveReleaseBranch(); rb != "" {
					_ = s.ensureRemoteReleaseBranch(ctx, c.WorkspaceID, seat.RepoID, rb, rel.EffectiveBaseBranch())
					targetBranch = rb
				}
			}
		}
	}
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
	_ = s.appendCaseHillMove(ctx, c, c.State, caseflow.CellRunning, 0, seat.SeatID, sessID, "autonomous seat execution started")

	prConn, prCreator, usePR := s.findPRConnectorForRepo(ctx, c.WorkspaceID, seat.RepoID)
	if usePR {
		directPrompt += "\n\n" + prWorkflowPromptNote(prConn.Name(), prConn.Target(), targetBranch, c.ID)
	}
	allowProtected := c.ProtectedPathsAllowed()
	protectedNoticeInjected := allowProtected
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
	const maxLiveChatResumeTurns = 6
	liveChatResumeTurns := 0
	retried := false
	for nudgeTurn := 0; ; nudgeTurn++ {
		allowProtected = s.latestProtectedPathsAllowed(ctx, c.ID, allowProtected)
		turnAllowProtected := allowProtected
		protectedJustApproved := allowProtected && !protectedNoticeInjected

		runID = fmt.Sprintf("%s-solve-%s-%x", c.ID, seat.SeatID, time.Now().UTC().UnixNano())
		ownedRunIDs[runID] = struct{}{}
		s.registerSteeringLoopRun(runID)
		var claimedSteer string
		if !req.ResetFresh || nudgeTurn > 0 {
			claimedSteer, _ = s.claimPendingCaseSteering(c.ID, seat.Zone, seat.SeatID, sessID, runID, ownedRunIDs)
		}
		if nudgeTurn == 0 {
			turnPrompt = directPrompt
			if protectedJustApproved {
				turnPrompt += "\n\n[Protected Paths Approved] 관리자 고위험 승인으로 이 케이스의 자율 수행에서 .github/workflows 등 보호 경로 쓰기가 허용되었습니다."
				protectedNoticeInjected = true
			}
			if claimedSteer != "" {
				turnPrompt += "\n\n" + claimedSteer
			}
		} else {
			if claimedSteer != "" {
				turnPrompt = coreGoal + "\n\n" + claimedSteer
			} else if protectedJustApproved {
				turnPrompt = coreGoal
			}
			if protectedJustApproved {
				turnPrompt += "\n\n[Protected Paths Approved] 관리자 고위험 승인으로 .github/workflows 등 보호 경로 쓰기가 허용되어 작업 샌드박스가 갱신되었습니다. 보호 경로 수정을 포함한 남은 작업을 완료하세요."
				protectedNoticeInjected = true
			}
		}
		permHeader := s.formatCaseTurnPermissionHeader(ctx, c, "execute", true)
		turnPrompt = permHeader + "\n\n" + turnPrompt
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

		checkpointCommitMsg := fmt.Sprintf("nerv(%s): checkpoint %s", c.ID, compactOneLineTitle(c.Goal, 56))
		allowProtected = s.latestProtectedPathsAllowed(ctx, c.ID, allowProtected)
		if !allowProtected {
			if tampered := diffProtectedCellPaths(workCell.Path, protectedBefore); len(tampered) > 0 {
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
					TokensUsed:     out.TokensUsed,
					CacheUsage:     out.CacheUsage,
				})
				finishRun()
				return s.finalizeHaltedTurn(ctx, turnHaltRequest{
					Reason:         turnHaltProtectedTampered,
					Case:           c,
					Seat:           seat,
					SessionID:      sessID,
					WorkCell:       workCell,
					Checkpoint:     &checkpoint,
					CanWrite:       true,
					CommitMessage:  checkpointCommitMsg,
					MinutesElapsed: 1,
					FailureMessage: "보호 경로 변조 감지 — " + reasonMsg,
					ReturnErr:      fmt.Errorf("protected cell paths tampered during autonomous solve: %v", tampered),
				})
			}
		}

		if ctx.Err() != nil || (execErr != nil && execCtx.Err() != nil) {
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
				RuntimeError:   errorMessage(execCtx.Err()),
				TokensUsed:     out.TokensUsed,
				CacheUsage:     out.CacheUsage,
				RequestSummary: coreGoal,
				RequestPrompt:  turnPrompt,
				Excerpt:        liveSnap,
				DurationMS:     time.Since(start).Milliseconds(),
			})
			finishRun()
			reason := turnHaltShutdown
			if ctx.Err() == nil {
				reason = turnHaltManagerInterrupt
			}
			return s.finalizeHaltedTurn(ctx, turnHaltRequest{
				Reason:         reason,
				Case:           c,
				Seat:           seat,
				SessionID:      sessID,
				WorkCell:       workCell,
				Checkpoint:     &checkpoint,
				CanWrite:       true,
				CommitMessage:  checkpointCommitMsg,
				MinutesElapsed: minutesElapsed,
				LiveSnapshot:   liveSnap,
				ExecErr:        execErr,
			})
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
			RuntimeError:   errorMessage(execErr),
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
		finishRun()
		hadLiveChat := s.consumeRunInFlightChat(runID) || strings.Contains(claimedSteer, inFlightLiveChatPrefix)

		minutesElapsed += turnElapsedMinutes(out.DurationMS)

		if fresh, err := s.LoadCase(ctx, c.ID); err != nil {
			return AutonomousSolveResult{}, err
		} else if fresh.Aborted || hasUnresolvedBlockingDecision(fresh) {
			return s.finalizeHaltedTurn(ctx, turnHaltRequest{
				Reason:        turnHaltCaseBlockedOrAborted,
				Case:          c,
				FreshCase:     fresh,
				Seat:          seat,
				SessionID:     sessID,
				WorkCell:      workCell,
				Checkpoint:    &checkpoint,
				CanWrite:      true,
				CommitMessage: checkpointCommitMsg,
				OutputText:    out.Text,
			})
		}
		if execErr != nil {
			if errors.Is(execErr, errCaseTimeExhausted) {
				return s.finalizeHaltedTurn(ctx, turnHaltRequest{
					Reason:         turnHaltTimeExhausted,
					Case:           c,
					Seat:           seat,
					SessionID:      sessID,
					WorkCell:       workCell,
					Checkpoint:     &checkpoint,
					CanWrite:       true,
					CommitMessage:  checkpointCommitMsg,
					TimePauseSpent: maxMin,
				})
			}
			if !retried && seat.Delegate == "agy" && strings.Contains(execErr.Error(), "oauth2: token expired") {
				retried = true
				continue
			}
			return s.finalizeHaltedTurn(ctx, turnHaltRequest{
				Reason:         turnHaltExecFailed,
				Case:           c,
				Seat:           seat,
				SessionID:      sessID,
				WorkCell:       workCell,
				Checkpoint:     &checkpoint,
				CanWrite:       true,
				CommitMessage:  checkpointCommitMsg,
				MinutesElapsed: minutesElapsed,
				FailureMessage: fmt.Sprintf("에이전트 실행 오류: %v", execErr),
				ExecErr:        execErr,
			})
		}

		// Consume any nudge that arrived after this turn's prompt was built before accepting/integrating.
		if !out.NeedsUserInput && nudgeTurn < maxFollowUpNudgeTurns && s.hasPendingCaseSteering(c.ID, seat.Zone, seat.SeatID, sessID, ownedRunIDs) {
			continue
		}
		// If protected paths were approved mid-turn while this turn ran under a restricted OS sandbox
		// and no protected path edits have landed yet, run a follow-up turn so the resident worker
		// rebinds with AllowProtectedWrites=true and completes the previously blocked edits.
		if !out.NeedsUserInput && nudgeTurn < maxFollowUpNudgeTurns && !turnAllowProtected && allowProtected && len(diffProtectedCellPaths(workCell.Path, protectedBefore)) == 0 {
			priorTurnReport = combineTurnReports(priorTurnReport, excerptText)
			continue
		}

		waiting = out.NeedsUserInput
		incompleteReason = ""
		todoOnlyIncomplete := false
		hasCommittedChanges := false
		combinedReport := combineTurnReports(priorTurnReport, excerptText)
		assessTurn := func(hasChanges bool) {
			if !waiting {
				steps := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
				waiting, incompleteReason = s.assessCaseTurn(ctx, c, directPrompt, combinedReport, steps, hasChanges, completionWorkflowContext{
					AutoPREnabled: usePR,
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
			hasCommittedChanges = hasChanges
			assessTurn(hasChanges)
			if (waiting || incompleteReason != "") && hasChanges {
				if err := checkpoint.record(ctx, s, c, committedCell); err != nil {
					return AutonomousSolveResult{}, err
				}
				workCell = committedCell
			}
			if incompleteReason == "" && !waiting && hasChanges && strings.TrimSpace(committedCell.HeadSHA) != "" {
				integ := s.integrateAutonomousCommittedCell(
					ctx, c, seat, sessID, "case_solve", committedCell, &checkpoint,
					targetBranch, combinedReport, fmt.Sprintf("nerv(%s): integrate %s", c.ID, seat.SeatID),
					prConn, prCreator, usePR, "",
				)
				if integ.fatalErr != nil {
					return AutonomousSolveResult{}, integ.fatalErr
				}
				if integ.escalateMsg != "" {
					return s.escalateAutonomousSolveFailure(ctx, c, seat, sessID, minutesElapsed, integ.escalateMsg)
				}
				mergeSHA = integ.mergeSHA
				prURL = integ.prURL
			}
		}

		// When an operator live dock chat (in_flight_chat / reply_operator / queued live chat) was handled
		// during this turn without an explicit native decision request (out.NeedsUserInput), automatically
		// resume the interrupted case work instead of halting into the Decision Inbox.
		if hadLiveChat && !out.NeedsUserInput && (waiting || incompleteReason != "" || (workCell.RepoBacked && !hasCommittedChanges)) && liveChatResumeTurns < maxLiveChatResumeTurns {
			liveChatResumeTurns++
			waiting = false
			incompleteReason = ""
			out.QuestionText = ""
			priorTurnReport = combinedReport
			turnPrompt = fmt.Sprintf("운영자와의 실시간 대화 응답이 완료되었습니다. 중단되었던 케이스 작업(%s: %s)을 이어서 마무리하고 검증까지 완료해 주세요.", c.ID, compactOneLineTitle(c.Goal, 80))
			continue
		}

		if incompleteReason != "" && !retried && !strings.HasPrefix(incompleteReason, "판정 실패:") {
			retried = true
			priorTurnReport = combinedReport
			if todoOnlyIncomplete {
				turnPrompt = "구현 및 결과 검토는 완료되었으나 NERV 투두 체크리스트에 미완료 항목이 남아 있습니다:\n" + incompleteReason + "\n\n추가 코드 수정이 필요 없다면 실제로 완료된 항목을 update_todos로 모두 done 처리하고 마무리해 주세요."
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
		return s.escalateAutonomousClarify(ctx, c, seat.SeatID, sessID, runID, "case_solve", minutesElapsed, out, excerptText, mergeSHA)
	}
	if mergeSHA == "" && strings.TrimSpace(excerptText) == "" {
		return s.incompleteCaseTurn(ctx, c, seat.SeatID, sessID, minutesElapsed, "최종 답변 또는 브랜치 변경이 필요합니다", out.Text)
	}
	return s.completeAutonomousVerified(ctx, c, seat.SeatID, sessID, minutesElapsed, out.Text, mergeSHA, prURL, "autonomous seat execution completed")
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
		if turn.AwaitingRemotePeer || turn.ResultingHillState == caseflow.BlockedOnDecision || turn.ResultingHillState == caseflow.Closed {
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
		if next == caseflow.Verified {
			result.IssueSyncError = s.syncLinkedIssuesAfterCaseVerified(ctx, c, seat.SeatID, session, "")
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
