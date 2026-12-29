package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
)

var validSessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// InquiryStreamBlock preserves chronological interleaving of thinking, tool calls,
// harness interventions, and intermediate/final text blocks emitted during an agent turn.
type InquiryStreamBlock struct {
	Kind  string   `json:"kind"` // "thinking" | "tool" | "harness" | "text"
	Tag   string   `json:"tag,omitempty"`
	Text  string   `json:"text,omitempty"`
	Lines []string `json:"lines,omitempty"`
}

// SeatInquiry records a direct free-form consultation turn between an operator and a provisioned Seat.
type SeatInquiry struct {
	Diagnostic      *RoutineDiagnostic `json:"diagnostic,omitempty"`
	ArchiveBytes    int64              `json:"archive_bytes,omitempty"`
	ReportTruncated bool               `json:"report_truncated,omitempty"`

	routineFailure    error                // Safe scheduler diagnostic, never serialized.
	TokensUsed        int                  `json:"tokens_used,omitempty"`
	OutputID          string               `json:"output_id,omitempty"`
	WorkspaceID       string               `json:"workspace_id,omitempty"`
	RequestID         string               `json:"request_id,omitempty"`
	CaseID            string               `json:"case_id,omitempty"`
	RunID             string               `json:"run_id,omitempty"`
	Status            string               `json:"status,omitempty"`
	CacheUsage        *port.CacheUsage     `json:"cache_usage,omitempty"`
	InquiryID         string               `json:"inquiry_id"`
	SeatID            string               `json:"seat_id"`
	SessionID         string               `json:"session_id"`
	Zone              zone.Zone            `json:"zone"`
	Delegate          string               `json:"delegate"`
	Question          string               `json:"question"`
	Answer            string               `json:"answer"`
	ToolCalls         []string             `json:"tool_calls,omitempty"`
	Thinking          string               `json:"thinking,omitempty"`
	StreamBlocks      []InquiryStreamBlock `json:"stream_blocks,omitempty"`
	UICommands        []UICommand          `json:"ui_commands,omitempty"`
	ReplayUICommands  []UICommand          `json:"replay_ui_commands,omitempty"`
	ReplayContextPath string               `json:"replay_context_path,omitempty"`
	ChangeTarget      string               `json:"change_target,omitempty"`
	ChangeSummary     string               `json:"change_summary,omitempty"`
	ChangePath        string               `json:"change_path,omitempty"`
	Source            string               `json:"source"` // delegate_consult, runtime_unavailable, security_alert, or a historical source
	Error             string               `json:"error,omitempty"`
	AskedAt           string               `json:"asked_at"`

	SteeringStatus string `json:"steering_status,omitempty"`
}

// CloseIssueRequest specifies how an Issue should be resolved/closed (with an optional Agent-drafted or
// operator-supplied comment and optional external tracker comment+close sync).

func normalizeSeatSessionID(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return "default", nil
	}
	if !validSessionIDPattern.MatchString(clean) {
		return "", fmt.Errorf("invalid session_id %q (allowed: A-Z, a-z, 0-9, '.', '_', '-', max 64 chars)", raw)
	}
	return clean, nil
}

func normalizeOptionalSessionID(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return "", nil
	}
	if !validSessionIDPattern.MatchString(clean) {
		return "", fmt.Errorf("invalid session_id %q (allowed: A-Z, a-z, 0-9, '.', '_', '-', max 64 chars)", raw)
	}
	return clean, nil
}

// An explicit choice or the case's binding takes precedence over the seat's usual session.
func (s *Service) caseRunSession(ctx context.Context, explicit string, c *caseflow.Case, seat archetype.Seat) (string, error) {
	raw := strings.TrimSpace(explicit)
	if raw == "" && c != nil && c.AssignedSeat == seat.SeatID {
		raw = strings.TrimSpace(c.AssignedSession)
	}
	if raw == "" {
		raw = s.preferredCaseSession(ctx, c, seat)
	}
	return normalizeSeatSessionID(raw)
}

func (s *Service) preferredCaseSession(ctx context.Context, c *caseflow.Case, st archetype.Seat) string {
	if c != nil {
		return s.workSession(ctx, c.WorkspaceID, st)
	}
	return s.workSession(ctx, "", st)
}

func (s *Service) consultSessionLock(key string) *sync.Mutex {
	s.consultLocksMu.Lock()
	defer s.consultLocksMu.Unlock()
	if s.consultLocks == nil {
		s.consultLocks = make(map[string]*sync.Mutex)
	}
	mu, ok := s.consultLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		s.consultLocks[key] = mu
	}
	return mu
}

func (s *Service) hasPersistedNativeConsultSession(st archetype.Seat, sessionID string) bool {
	del := strings.ToLower(strings.TrimSpace(st.Delegate))
	switch del {
	case "agy", "magi", "claude", "codex", "opencode":
	default:
		return false
	}
	sessionHome := s.resolveSeatSessionHome(st, sessionID)
	if sessionHome == "" {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(sessionHome, ".nerv-session-binding.json"))
	if err != nil {
		return false
	}
	var b struct {
		Harness         string `json:"harness"`
		NativeSessionID string `json:"native_session_id"`
	}
	return json.Unmarshal(raw, &b) == nil && b.Harness == del && strings.TrimSpace(b.NativeSessionID) != ""
}

const nervManagedInstructionsHeader = "<!-- nerv-seat-instructions -->\n"

// sessionHomeInstructionsPath returns the isolated session-home global instructions file path
// for harnesses that natively load persistent system-level instructions from HOME (outside the
// git worktree, so protected-path invariants are never violated and compaction never drops them).
func sessionHomeInstructionsPath(sessionHome, delegateName string) (string, bool) {
	if strings.TrimSpace(sessionHome) == "" {
		return "", false
	}
	switch strings.ToLower(strings.TrimSpace(delegateName)) {
	case "claude":
		return filepath.Join(sessionHome, ".claude", "CLAUDE.md"), true
	case "agy":
		return filepath.Join(sessionHome, ".gemini", "GEMINI.md"), true
	case "codex":
		return filepath.Join(sessionHome, ".codex", "AGENTS.md"), true
	case "opencode":
		return filepath.Join(sessionHome, ".config", "opencode", "AGENTS.md"), true
	default:
		return "", false
	}
}

// stageSeatSessionHomeInstructions writes (or clears) seat.Instructions into the isolated
// sessionHome instructions file for supported harnesses. Returns true when handled natively via
// sessionHome so callers can omit duplicate user-prompt injection.
func (s *Service) stageSeatSessionHomeInstructions(st archetype.Seat, sessionID string) (string, bool) {
	sessionHome := s.resolveSeatSessionHome(st, sessionID)
	targetPath, supported := sessionHomeInstructionsPath(sessionHome, st.Delegate)
	if !supported {
		return "", false
	}
	// Refuse symlinked components even when the child directory is still absent.
	stateRoot := canonicalRepoPath(s.stateRoot)
	for dir := filepath.Dir(targetPath); dir != stateRoot; dir = filepath.Dir(dir) {
		if dir == filepath.Dir(dir) {
			return "", false
		}
		if info, err := os.Lstat(dir); err == nil && !info.IsDir() || err != nil && !os.IsNotExist(err) {
			return "", false
		}
	}
	if fi, err := os.Lstat(targetPath); err == nil && !fi.Mode().IsRegular() || err != nil && !os.IsNotExist(err) {
		return "", false
	}
	inst := strings.TrimSpace(st.Instructions)
	if inst == "" {
		if existing, err := os.ReadFile(targetPath); err == nil && strings.HasPrefix(string(existing), nervManagedInstructionsHeader) {
			if err := os.Remove(targetPath); err != nil {
				return "", false
			}
		}
		return targetPath, true
	}
	desired := nervManagedInstructionsHeader + inst + "\n"
	if existing, err := os.ReadFile(targetPath); err == nil && string(existing) == desired {
		return targetPath, true
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o700); err != nil {
		return "", false
	}
	tmp, err := os.CreateTemp(filepath.Dir(targetPath), ".nerv-inst-*")
	if err != nil {
		return "", false
	}
	tmpPath := tmp.Name()
	if _, err := tmp.WriteString(desired); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", false
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", false
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", false
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", false
	}
	return targetPath, true
}

// InvalidateSeatInstructionsMarker removes the per-session instructions delivery digest marker
// so fallback harnesses re-inject seat.Instructions once on the next turn after context compaction.
func (s *Service) InvalidateSeatInstructionsMarker(z zone.Zone, seatID, delegateName, sessionID string) bool {
	if !z.Valid() || strings.TrimSpace(seatID) == "" || strings.TrimSpace(delegateName) == "" || strings.TrimSpace(sessionID) == "" {
		return false
	}
	sessionHome := s.resolveSeatSessionHome(archetype.Seat{
		SeatID:   seatID,
		Zone:     z,
		Delegate: delegateName,
	}, sessionID)
	if sessionHome == "" {
		return false
	}
	markerPath := filepath.Join(sessionHome, ".nerv-instructions.sha256")
	if err := os.Remove(markerPath); err == nil {
		return true
	}
	return false
}

// seatInstructionsForTurn delivers seat.Instructions into the isolated sessionHome global
// instructions file for supported harnesses (immune to context compaction, no duplicate user
// prompt injection), or falls back to once-per-persisted-session user-prompt injection tracked
// by `.nerv-instructions.sha256` (which is invalidated automatically on compaction completion).
// Callers must invoke markDelivered() after the delegate turn completes cleanly.
func (s *Service) seatInstructionsForTurn(st archetype.Seat, sessionID string, resetFresh bool) (string, func()) {
	if _, staged := s.stageSeatSessionHomeInstructions(st, sessionID); staged {
		return "", func() {}
	}
	inst := strings.TrimSpace(st.Instructions)
	if inst == "" {
		return "", func() {}
	}
	sessionHome := s.resolveSeatSessionHome(st, sessionID)
	if sessionHome == "" {
		return inst, func() {}
	}
	sum := sha256.Sum256([]byte(inst))
	digest := hex.EncodeToString(sum[:])
	markerPath := filepath.Join(sessionHome, ".nerv-instructions.sha256")
	if !resetFresh && s.hasPersistedNativeConsultSession(st, sessionID) {
		if raw, err := os.ReadFile(markerPath); err == nil && strings.TrimSpace(string(raw)) == digest {
			return "", func() {}
		}
	}
	return inst, func() {
		if os.MkdirAll(sessionHome, 0o700) == nil {
			_ = os.WriteFile(markerPath, []byte(digest+"\n"), 0o600)
		}
	}
}

// preparePersistentSeatSessionWorkspace binds read-only `secure` Seat Consult turns directly to the Seat's
// canonical repository root (`repoRoot`) under NERV's outer OS kernel read-only Seatbelt/bwrap confinement,
// serializing turns per `(zone, seat, session)`. Running directly in `repoRoot` keeps `Working directory:` in
// the system prompt and encoded project session directories (`.magi-data/projects/<enc>`, `.claude/projects/<enc>`)
// byte-for-byte identical to existing terminal CLI sessions so Question #1 hits the LLM Prefix KV Cache immediately.
func (s *Service) preparePersistentSeatSessionWorkspace(ctx context.Context, st archetype.Seat, sessionID, runID string) (string, string, func(), error) {
	if provider := s.workspaceProvider(st); provider != nil || st.Folder != "" {
		cell, release, err := s.acquireSeatCell(ctx, provider, st, "", false)
		return cell.Path, firstNonEmptyStr(st.RepoID, "default"), release, err
	}
	if st.Zone == zone.Secure {
		if repoRoot := s.seatRepoRootPath(st); repoRoot != "" {
			if stInfo, sErr := os.Stat(repoRoot); sErr == nil && stInfo != nil && stInfo.IsDir() {
				safeSeat := sanitizeSeatFilename(st.SeatID)
				safeSess := sanitizeSeatFilename(sessionID)
				lockKey := string(st.Zone) + "\x00" + safeSeat + "\x00" + safeSess
				mu := s.consultSessionLock(lockKey)
				mu.Lock()
				unlocked := false
				unlockOnce := func() {
					if !unlocked {
						unlocked = true
						mu.Unlock()
					}
				}
				repoLabel := strings.TrimSpace(st.RepoID)
				if repoLabel == "" {
					repoLabel = "default"
				}
				return repoRoot, repoLabel, unlockOnce, nil
			}
		}
	}
	return s.prepareSeatConsultWorkspace(ctx, st, "seat-ask", runID)
}

// prepareSeatConsultWorkspace provisions an isolated read-only workspace for `st`:
//   - For `secure` Seats when a CellProvider is configured: checks out a disposable Git worktree of the Seat's
//     assigned project repository (`st.RepoID`), so the agent sees the real project files at `.` without touching
//     the host working copy.
//   - For `open` Seats (or when no Git repository/CellProvider is wired): creates an empty non-repository scratch dir.
func (s *Service) prepareSeatConsultWorkspace(ctx context.Context, st archetype.Seat, purpose, runID string) (string, string, func(), error) {
	cellProv := s.cells
	if cellProv == nil {
		cellProv = s.consultCells
	}
	if st.Zone == zone.Secure && cellProv != nil {
		var wc port.Cell
		var cErr error
		if rcp, ok := cellProv.(port.RepoCellProvider); ok && strings.TrimSpace(st.RepoID) != "" {
			wc, cErr = rcp.CreateWorkCellForRepo(ctx, st.RepoID, purpose, runID, zone.Secure, "")
		} else {
			wc, cErr = cellProv.CreateWorkCell(ctx, purpose, runID, zone.Secure, "")
		}
		if cErr == nil && strings.TrimSpace(wc.Path) != "" {
			repoLabel := strings.TrimSpace(st.RepoID)
			if repoLabel == "" {
				repoLabel = strings.TrimSpace(wc.RepoID)
			}
			if repoLabel == "" {
				repoLabel = "default"
			}
			return wc.Path, repoLabel, func() { _ = cellProv.Cleanup(context.Background(), wc) }, nil
		}
	}
	rtRoot := filepath.Join(os.TempDir(), fmt.Sprintf("nerv-runtime-%d", os.Getuid()))
	if err := os.MkdirAll(rtRoot, 0o700); err != nil {
		return "", "", nil, err
	}
	dir, err := os.MkdirTemp(rtRoot, purpose+"-*")
	if err != nil {
		return "", "", nil, err
	}
	return dir, "", func() { _ = os.RemoveAll(dir) }, nil
}

func (s *Service) buildLinkedCaseContextForSession(ctx context.Context, st archetype.Seat, sessID string) string {
	cleanSess := strings.TrimSpace(sessID)
	if cleanSess == "" || cleanSess == "default" {
		return ""
	}
	var targetCase *caseflow.Case
	if candID, ok := strings.CutPrefix(cleanSess, "case-"); ok && strings.TrimSpace(candID) != "" {
		if c, err := s.LoadCase(ctx, strings.TrimSpace(candID)); err == nil && c != nil && c.AssignedSeat == st.SeatID {
			targetCase = c
		}
	}
	if targetCase == nil {
		if cids, err := s.store.ListCases(ctx); err == nil {
			for _, cid := range cids {
				if c, lErr := s.LoadCase(ctx, cid); lErr == nil && c != nil && c.AssignedSeat == st.SeatID && c.AssignedSession == cleanSess && c.Zone == st.Zone {
					// A shared session alone cannot identify the intended case.
					if targetCase != nil {
						return ""
					}
					targetCase = c
				}
			}
		}
	}
	scope, _ := mcpCallerScopeFrom(ctx)
	if targetCase == nil || !zone.CanFlowDirect(targetCase.Zone, st.Zone) || (scope.WorkspaceID != "" && targetCase.WorkspaceID != scope.WorkspaceID) {
		return ""
	}
	var lines []string
	lines = append(lines, fmt.Sprintf("--- 연결된 케이스 [%s] ---", targetCase.ID))
	lines = append(lines, fmt.Sprintf("목표: %s (현재 단계: %s)", targetCase.Goal, targetCase.State))
	if strings.TrimSpace(targetCase.ExternalRef) != "" {
		lines = append(lines, "외부 트래커 참조: "+strings.TrimSpace(targetCase.ExternalRef))
	}
	if allIssues, iErr := s.ListIssues(ctx, st.Zone); iErr == nil {
		var issLines []string
		for _, iss := range allIssues {
			if iss.ActiveCaseID == targetCase.ID && zone.CanFlowDirect(iss.Zone, st.Zone) {
				line := fmt.Sprintf("  - %s (%s/%s): %s", iss.IssueID, iss.Severity, iss.Kind, iss.Title)
				if strings.TrimSpace(iss.ExternalRef) != "" {
					line += " [" + strings.TrimSpace(iss.ExternalRef) + "]"
				}
				issLines = append(issLines, line)
			}
		}
		slices.Sort(issLines)
		if len(issLines) > 0 {
			lines = append(lines, "연결된 이슈:")
			lines = append(lines, issLines...)
		}
	}
	if steer := s.FormatCaseSteeringPromptForSession(targetCase.ID, st.Zone, st.SeatID, cleanSess); steer != "" {
		lines = append(lines, steer)
	}
	return strings.Join(lines, "\n")
}

func isSubstantiveSessionTurn(turn SeatInquiry) bool {
	if turn.Source == "security_alert" || turn.Source == "cancelled" || turn.Status == "cancelled" || turn.Source == "interrupted" || turn.Status == "interrupted" {
		return false
	}
	if (turn.Source == "runtime_unavailable" || turn.Source == "dossier_brief" || turn.Source == "context_brief") && turn.Delegate == "coordinator" {
		return false
	}
	return strings.TrimSpace(turn.Question) != "" && strings.TrimSpace(turn.Answer) != ""
}

// BuildSeatSessionContext formats recent conversation turns for `(seatZone, seatID, sessionID)` so Uphill investigations
// and Downhill Pact tasks assigned to a specific session inherit that session's prior Q&A context within the same Zone.
func (s *Service) BuildSeatSessionContext(seatZone zone.Zone, seatID, sessionID string) string {
	cleanSeat := strings.TrimSpace(seatID)
	cleanSess := strings.TrimSpace(sessionID)
	if !seatZone.Valid() || cleanSeat == "" || cleanSess == "" {
		return ""
	}
	var sessionTurns []SeatInquiry
	seats, err := s.ListSeats(context.Background(), seatZone)
	st, ok := seats[cleanSeat]
	if err != nil || !ok || st.Zone != seatZone {
		return ""
	}
	if seatZone == zone.Secure && cleanSess != "default" {
		sessionTurns = append(sessionTurns, s.LoadHarnessSessionTurns(st, cleanSess, 6)...)
	}
	priorTurns := s.seatHistory(st)
	for _, turn := range priorTurns {
		if turn.SessionID == cleanSess && isSubstantiveSessionTurn(turn) {
			sessionTurns = append(sessionTurns, turn)
		}
	}
	for _, ro := range s.readAllZoneCaseOutputs(seatZone) {
		if (ro.SeatID == cleanSeat || slices.Contains(st.PreviousSeatIDs, ro.SeatID)) && sessionRecordVisible(st, ro.CreatedAt) && ro.SessionID == cleanSess && ro.Status == "completed" && strings.TrimSpace(ro.Excerpt) != "" {
			sessionTurns = append(sessionTurns, SeatInquiry{
				SeatID:    cleanSeat,
				SessionID: cleanSess,
				Zone:      seatZone,
				Question:  strings.TrimSpace(ro.RequestSummary),
				Answer:    strings.TrimSpace(ro.Excerpt),
				Source:    "case_output",
				AskedAt:   ro.CreatedAt,
			})
		}
	}
	if len(sessionTurns) == 0 {
		return ""
	}
	if len(sessionTurns) > 6 {
		sessionTurns = sessionTurns[len(sessionTurns)-6:]
	}
	var lines []string
	for _, pt := range sessionTurns {
		lines = append(lines, "Q: "+strings.TrimSpace(pt.Question))
		lines = append(lines, "A: "+strings.TrimSpace(pt.Answer))
	}
	joined := trimUTF8Tail(strings.Join(lines, "\n"), 2048)
	return fmt.Sprintf("[좌석 세션 대화 맥락 - 세션: %s]\n%s", cleanSess, joined)
}

func extractCenteredSnippet(haystack, needle string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(strings.TrimSpace(haystack)), " ")
	if collapsed == "" {
		return ""
	}
	lowerHay := strings.ToLower(collapsed)
	lowerNeedle := strings.ToLower(strings.TrimSpace(needle))
	idx := -1
	if lowerNeedle != "" {
		for _, tok := range strings.Fields(lowerNeedle) {
			if pos := strings.Index(lowerHay, tok); pos >= 0 {
				idx = pos
				break
			}
		}
	}
	runes := []rune(collapsed)
	if len(runes) <= maxRunes {
		return collapsed
	}
	if idx < 0 {
		return string(runes[:maxRunes]) + "..."
	}
	runeIdx := len([]rune(collapsed[:min(idx, len(collapsed))]))
	start := max(0, runeIdx-maxRunes/3)
	if start+maxRunes > len(runes) {
		start = max(0, len(runes)-maxRunes)
	}
	end := min(len(runes), start+maxRunes)
	prefix := ""
	suffix := ""
	if start > 0 {
		prefix = "..."
	}
	if end < len(runes) {
		suffix = "..."
	}
	return prefix + string(runes[start:end]) + suffix
}

// Keep an established default thread. For seats using named sessions, prefer existing activity.
func PreferredSeatSessions(meta map[string][]SeatSessionSummary) map[string]string {
	out := make(map[string]string, len(meta))
	for sid, list := range meta {
		bestID := "default"
		bestTS := ""
		for _, item := range list {
			if strings.TrimSpace(item.SessionID) == "" {
				continue
			}
			if item.SessionID == "default" && item.UpdatedAt != "" {
				bestID = "default"
				bestTS = item.UpdatedAt
				break
			}
			if item.UpdatedAt != "" && item.UpdatedAt > bestTS {
				bestTS = item.UpdatedAt
				bestID = item.SessionID
			}
		}
		if bestTS == "" {
			for _, item := range list {
				if item.SessionID != "" && item.SessionID != "default" {
					bestID = item.SessionID
					break
				}
			}
		}
		out[sid] = bestID
	}
	return out
}

// PreferredSessions uses a running session first, including a worker whose first
// turn has not yet produced a transcript. Within that set use the usual ordering.
func (s *Service) PreferredSessions(z zone.Zone, meta map[string][]SeatSessionSummary) map[string]string {
	selected := PreferredSeatSessions(meta)
	for seat, ids := range s.ResidentSessions(z) {
		items, visible := meta[seat]
		if !visible || slices.Contains(ids, selected[seat]) {
			continue
		}
		selected[seat] = ids[0]
		for _, item := range items {
			if slices.Contains(ids, item.SessionID) {
				selected[seat] = item.SessionID
				break
			}
		}
	}
	return selected
}

// PreferredSeatSessionForSeat selects a reusable session inside the seat’s zone.
func (s *Service) PreferredSeatSessionForSeat(ctx context.Context, st archetype.Seat) string {
	seatMap := map[string]archetype.Seat{st.SeatID: st}
	_, meta := s.BuildSeatSessionsAndMeta(ctx, st.Zone, seatMap, nil, nil, nil, nil)
	if pref := s.PreferredSessions(st.Zone, meta)[st.SeatID]; pref != "" {
		return pref
	}
	return "default"
}

// SearchSeatSessions searches across ALL sessions belonging to `seatID` within `readerZone`, matching `query`
// against session IDs, titles, NERV inquiry turns, case outputs, AND native CLI `/resume` session transcripts.
func (s *Service) SearchSeatSessions(ctx context.Context, readerZone zone.Zone, seatID, query string) ([]SeatSessionSummary, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	cleanSeat := strings.TrimSpace(seatID)
	if cleanSeat == "" {
		return nil, errors.New("seat_id is required")
	}
	seats, err := s.ListSeats(ctx, readerZone)
	if err != nil {
		return nil, err
	}
	st, ok := seats[cleanSeat]
	if !ok || (readerZone == zone.Open && st.Zone != zone.Open) {
		return nil, fmt.Errorf("seat %q is not provisioned", cleanSeat)
	}
	seatOnly := map[string]archetype.Seat{cleanSeat: st}
	_, metaMap := s.BuildSeatSessionsAndMeta(ctx, readerZone, seatOnly, nil, s.ListActiveRuns(readerZone), nil, nil)
	candidates := metaMap[cleanSeat]

	qTrim := strings.TrimSpace(query)
	if qTrim == "" {
		sorted := slices.Clone(candidates)
		slices.SortFunc(sorted, func(a, b SeatSessionSummary) int {
			if a.UpdatedAt != b.UpdatedAt {
				return strings.Compare(b.UpdatedAt, a.UpdatedAt)
			}
			if a.SessionID == "default" {
				return 1
			}
			if b.SessionID == "default" {
				return -1
			}
			return strings.Compare(a.SessionID, b.SessionID)
		})
		if len(sorted) > 50 {
			sorted = sorted[:50]
		}
		return sorted, nil
	}

	tokens := strings.Fields(strings.ToLower(qTrim))
	matchesAllTokens := func(blobLower string) bool {
		for _, tok := range tokens {
			if !strings.Contains(blobLower, tok) {
				return false
			}
		}
		return true
	}

	inquiries := s.seatHistory(st)
	inquiriesBySess := make(map[string][]SeatInquiry)
	for _, inq := range inquiries {
		sid := strings.TrimSpace(inq.SessionID)
		if sid == "" {
			sid = "default"
		}
		inquiriesBySess[sid] = append(inquiriesBySess[sid], inq)
	}
	outputsBySess := make(map[string][]CaseAgentOutputEntry)
	for _, ro := range s.readAllZoneCaseOutputs(st.Zone) {
		if (ro.SeatID == st.SeatID || slices.Contains(st.PreviousSeatIDs, ro.SeatID)) && sessionRecordVisible(st, ro.CreatedAt) && strings.TrimSpace(ro.SessionID) != "" {
			outputsBySess[strings.TrimSpace(ro.SessionID)] = append(outputsBySess[strings.TrimSpace(ro.SessionID)], ro)
		}
	}

	type scoredMatch struct {
		rank int
		item SeatSessionSummary
	}
	var matched []scoredMatch
	harnessTranscriptScans := 0

	for _, cand := range candidates {
		idLower := strings.ToLower(cand.SessionID)
		titleLower := strings.ToLower(cand.Title)
		prevLower := strings.ToLower(cand.Preview)

		if matchesAllTokens(idLower) {
			cp := cand
			if cp.MatchSnippet == "" && cp.Preview != "" {
				cp.MatchSnippet = cp.Preview
			}
			rank := 1
			if idLower == strings.ToLower(qTrim) || strings.HasPrefix(idLower, strings.ToLower(qTrim)) {
				rank = 0
			}
			matched = append(matched, scoredMatch{rank: rank, item: cp})
			continue
		}
		if matchesAllTokens(idLower + " " + titleLower + " " + prevLower) {
			cp := cand
			srcText := cand.Title
			if !matchesAllTokens(titleLower) && cand.Preview != "" {
				srcText = cand.Preview
			}
			cp.MatchSnippet = extractCenteredSnippet(srcText, qTrim, 96)
			matched = append(matched, scoredMatch{rank: 2, item: cp})
			continue
		}

		var turnTexts []string
		for _, inq := range inquiriesBySess[cand.SessionID] {
			turnTexts = append(turnTexts, inq.Question, inq.Answer)
		}
		for _, ro := range outputsBySess[cand.SessionID] {
			turnTexts = append(turnTexts, ro.RequestSummary, ro.Excerpt)
		}
		if readerZone == zone.Secure && st.Zone == zone.Secure && cand.SessionID != "default" && harnessTranscriptScans < 40 {
			harnessTranscriptScans++
			for _, ht := range s.loadHarnessSessionTurns(ctx, st, cand.SessionID, 40) {
				turnTexts = append(turnTexts, ht.Question, ht.Answer)
			}
		}
		if len(turnTexts) == 0 {
			continue
		}
		fullBlob := strings.Join(turnTexts, "\n")
		if matchesAllTokens(strings.ToLower(fullBlob)) {
			cp := cand
			bestLine := fullBlob
			for _, piece := range turnTexts {
				if strings.TrimSpace(piece) != "" && strings.Contains(strings.ToLower(piece), tokens[0]) {
					bestLine = piece
				}
			}
			cp.MatchSnippet = extractCenteredSnippet(bestLine, qTrim, 96)
			matched = append(matched, scoredMatch{rank: 3, item: cp})
		}
	}

	slices.SortFunc(matched, func(a, b scoredMatch) int {
		if a.rank != b.rank {
			return a.rank - b.rank
		}
		if a.item.UpdatedAt != b.item.UpdatedAt {
			return strings.Compare(b.item.UpdatedAt, a.item.UpdatedAt)
		}
		return strings.Compare(a.item.SessionID, b.item.SessionID)
	})
	out := make([]SeatSessionSummary, 0, min(len(matched), 30))
	for i := 0; i < len(matched) && i < 30; i++ {
		out = append(out, matched[i].item)
	}
	return out, nil
}

// BuildSeatSessionsMap aggregates known session IDs per visible Seat in `readerZone` (`"default"` always first, followed
// by newest `/resume` harness sessions + NERV sessions) with ZERO extra Case ledger reads.
func (s *Service) BuildSeatSessionsMap(
	ctx context.Context,
	readerZone zone.Zone,
	seats map[string]archetype.Seat,
	inquiries map[string][]SeatInquiry,
	activeRuns []ActiveRunInfo,
	steeringNotes []CaseSteeringEntry,
	recentOutputs []CaseAgentOutputEntry,
) map[string][]string {
	sessIDs, _ := s.BuildSeatSessionsAndMeta(ctx, readerZone, seats, inquiries, activeRuns, steeringNotes, recentOutputs)
	return sessIDs
}

// BuildSeatSessionsAndMeta aggregates both ordered session IDs (`"default"` first, then `/resume` harness sessions
// newest-first, then NERV sessions) and rich `SeatSessionSummary` metadata per Seat with ZERO extra Case ledger reads.
func (s *Service) BuildSeatSessionsAndMeta(
	ctx context.Context,
	readerZone zone.Zone,
	seats map[string]archetype.Seat,
	inquiries map[string][]SeatInquiry,
	activeRuns []ActiveRunInfo,
	steeringNotes []CaseSteeringEntry,
	recentOutputs []CaseAgentOutputEntry,
) (map[string][]string, map[string][]SeatSessionSummary) {
	outIDs := make(map[string][]string)
	outMeta := make(map[string][]SeatSessionSummary)
	if !readerZone.Valid() {
		return outIDs, outMeta
	}
	if seats == nil {
		seats, _ = s.ListSeats(ctx, readerZone)
	}
	if inquiries == nil {
		inquiries = s.ListSeatInquiriesFast(readerZone, seats)
	}
	if recentOutputs == nil {
		recentOutputs = append(recentOutputs, s.readAllZoneCaseOutputs(zone.Open)...)
		if readerZone == zone.Secure {
			recentOutputs = append(recentOutputs, s.readAllZoneCaseOutputs(zone.Secure)...)
		}
	}
	nervSeenBySeat := make(map[string]map[string]SeatSessionSummary, len(seats))
	defaultMetaBySeat := make(map[string]SeatSessionSummary, len(seats))
	addNervSess := func(seatID, sessID, title, preview, ts string) {
		sid := strings.TrimSpace(seatID)
		st, ok := seats[sid]
		if !ok || (readerZone == zone.Open && st.Zone != zone.Open) || !sessionRecordVisible(st, ts) {
			return
		}
		clean := strings.TrimSpace(sessID)
		if clean == "" || clean == "default" {
			defCur := defaultMetaBySeat[sid]
			defCur.SessionID = "default"
			defCur.Source = "nerv"
			if strings.TrimSpace(title) != "" {
				defCur.Title = compactOneLineTitle(title, 72)
			}
			if strings.TrimSpace(preview) != "" {
				defCur.Preview = compactOneLineTitle(preview, 180)
			}
			if strings.TrimSpace(ts) > defCur.UpdatedAt {
				defCur.UpdatedAt = strings.TrimSpace(ts)
			}
			defaultMetaBySeat[sid] = defCur
			return
		}
		if !validSessionIDPattern.MatchString(clean) {
			return
		}
		if nervSeenBySeat[sid] == nil {
			nervSeenBySeat[sid] = make(map[string]SeatSessionSummary)
		}
		cur := nervSeenBySeat[sid][clean]
		cur.SessionID = clean
		cur.Source = "nerv"
		if cur.Title == "" && strings.TrimSpace(title) != "" {
			cur.Title = compactOneLineTitle(title, 72)
		}
		if strings.TrimSpace(preview) != "" {
			cur.Preview = compactOneLineTitle(preview, 180)
		}
		if strings.TrimSpace(ts) > cur.UpdatedAt {
			cur.UpdatedAt = strings.TrimSpace(ts)
		}
		nervSeenBySeat[sid][clean] = cur
	}

	for sid, st := range seats {
		if readerZone == zone.Open && st.Zone != zone.Open {
			continue
		}
		nervSeenBySeat[sid] = make(map[string]SeatSessionSummary)
	}
	for sid, list := range inquiries {
		for _, inq := range list {
			addNervSess(sid, inq.SessionID, inq.Question, inq.Question+" "+inq.Answer, inq.AskedAt)
		}
	}
	for _, ar := range activeRuns {
		addNervSess(ar.SeatID, ar.SessionID, ar.RequestSummary, ar.RequestSummary+" "+ar.LatestOutput, ar.StartedAt)
	}
	owners := legacySessionIndex(seats)
	for _, stNote := range steeringNotes {
		addNervSess(firstNonEmptyStr(owners[stNote.Zone][stNote.SeatID], stNote.SeatID), stNote.SessionID, stNote.Directive, stNote.Directive+" "+stNote.AgentAck, stNote.CreatedAt)
	}
	for _, ro := range recentOutputs {
		addNervSess(firstNonEmptyStr(owners[ro.Zone][ro.SeatID], ro.SeatID), ro.SessionID, ro.RequestSummary, ro.RequestSummary+" "+ro.Excerpt, ro.CreatedAt)
	}

	for sid, nervMap := range nervSeenBySeat {
		st := seats[sid]
		var harnessList []SeatSessionSummary
		if readerZone == zone.Secure && st.Zone == zone.Secure {
			harnessList = s.DiscoverHarnessSessions(ctx, st)
		}
		defSummary := SeatSessionSummary{
			SessionID: "default",
			Title:     "기본 세션",
			Source:    "nerv",
		}
		if dm, hasDef := defaultMetaBySeat[sid]; hasDef {
			if dm.Title != "" {
				defSummary.Title = "기본 세션 - " + dm.Title
			}
			defSummary.Preview = dm.Preview
			defSummary.UpdatedAt = dm.UpdatedAt
		}
		combined := make([]SeatSessionSummary, 0, 1+len(harnessList)+len(nervMap))
		combined = append(combined, defSummary)
		seen := map[string]bool{"default": true}

		var mergedRest []SeatSessionSummary
		for _, hs := range harnessList {
			if seen[hs.SessionID] {
				continue
			}
			if nm, hasNerv := nervMap[hs.SessionID]; hasNerv {
				if hs.Title == "" && nm.Title != "" {
					hs.Title = nm.Title
				}
				if nm.Preview != "" {
					hs.Preview = nm.Preview
				}
				if nm.UpdatedAt > hs.UpdatedAt {
					hs.UpdatedAt = nm.UpdatedAt
				}
			}
			seen[hs.SessionID] = true
			mergedRest = append(mergedRest, hs)
		}
		var nervOnly []SeatSessionSummary
		for k, nm := range nervMap {
			if !seen[k] {
				seen[k] = true
				nervOnly = append(nervOnly, nm)
			}
		}
		mergedRest = append(nervOnly, mergedRest...)
		slices.SortFunc(mergedRest, func(a, b SeatSessionSummary) int {
			if a.UpdatedAt != b.UpdatedAt {
				return strings.Compare(b.UpdatedAt, a.UpdatedAt)
			}
			return strings.Compare(a.SessionID, b.SessionID)
		})
		combined = append(combined, mergedRest...)

		ids := make([]string, 0, len(combined))
		for _, item := range combined {
			ids = append(ids, item.SessionID)
		}
		outIDs[sid] = ids
		outMeta[sid] = combined
	}
	return outIDs, outMeta
}

// ListSeatInquiriesFast reads stored SeatInquiry transcripts for an already-loaded `seats` map without re-reading ledgers.
func (s *Service) ListSeatInquiriesFast(readerZone zone.Zone, seats map[string]archetype.Seat) map[string][]SeatInquiry {
	out := make(map[string][]SeatInquiry, len(seats))
	for sid, st := range seats {
		if readerZone == zone.Open && st.Zone != zone.Open {
			continue
		}
		if list := s.seatHistory(st); len(list) > 0 {
			out[sid] = list
		}
	}
	return out
}

// AskSeatDirectly sends a free-form operator question directly to any provisioned Agent Seat (`seatID`),
// supporting independent multi-session threads (`sessionID`) on the same Seat without requiring an active Case
// or Decision card. Transcripts are isolated by `(seat.Zone, seat.SeatID)`.
