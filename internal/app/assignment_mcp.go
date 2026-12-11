package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (g *peerGroup) assignment(ctx context.Context) (any, error) {
	c, err := g.svc.LoadCase(ctx, g.c.ID)
	if err != nil {
		return nil, err
	}
	dir, err := archetype.ResolveStartDir(g.cell.Path, g.owner.StartDir)
	if err != nil {
		return nil, err
	}
	result := map[string]any{
		"case_id": c.ID, "goal": c.Goal, "details": c.Details, "request": g.request,
		"seat": g.owner.SeatID, "session": g.session, "task_id": g.step, "workdir": dir,
		"steering": g.svc.FormatCaseSteeringPromptForSession(c.ID, c.Zone, g.owner.SeatID, g.session),
	}
	for _, st := range g.svc.ListCaseSteps(c.ID, c.Zone, c.Zone) {
		if st.StepID == g.step {
			result["step"] = st
			break
		}
	}
	return result, nil
}

func (g *peerGroup) replyOperator(_ context.Context, args json.RawMessage) (any, error) {
	var in struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return nil, err
	}
	msg := strings.TrimSpace(in.Message)
	if msg == "" {
		return nil, errors.New("message is required")
	}
	msg = g.svc.redactObservabilityText(msg)
	sessID := strings.TrimSpace(g.session)
	if sessID == "" {
		sessID = "default"
	}
	inq := SeatInquiry{
		WorkspaceID: g.c.WorkspaceID,
		RunID:       g.runID,
		InquiryID:   newRandomInquiryID("reply_" + g.owner.SeatID),
		SeatID:      g.owner.SeatID,
		SessionID:   sessID,
		Zone:        g.owner.Zone,
		Delegate:    g.owner.Delegate,
		Question:    "",
		Answer:      msg,
		Source:      "reply_operator",
		Status:      "completed",
		AskedAt:     time.Now().Format(time.RFC3339),
	}
	if err := g.svc.appendSeatInquiryRecord(inq); err != nil {
		return nil, err
	}
	g.svc.notifyRuntimeChange(g.owner.Zone)
	return map[string]any{
		"delivered":  true,
		"inquiry_id": inq.InquiryID,
		"seat_id":    inq.SeatID,
		"session_id": inq.SessionID,
	}, nil
}

func (g *peerGroup) askOperator(ctx context.Context, args json.RawMessage) (any, error) {
	var a struct {
		Question string
		Options  []string
	}
	if json.Unmarshal(args, &a) != nil || strings.TrimSpace(a.Question) == "" || len(a.Question) > 8192 || len(a.Options) > 20 {
		return nil, errors.New("supply a question and up to 20 choices")
	}
	for _, opt := range a.Options {
		if strings.TrimSpace(opt) == "" || len(opt) > 1024 {
			return nil, errors.New("invalid question option")
		}
	}
	if g.c.Zone == zone.Open && g.svc.declass != nil && !g.svc.declass.Scan(a.Question+"\n"+strings.Join(a.Options, "\n")).Passed {
		return nil, zone.ErrZoneWriteDownDenied
	}
	answers := make(chan string, 1)
	withdraw, err := g.svc.nativeCaseQuestion(g.c, g.owner.SeatID, g.session, g.step, g.runID)("mcp_"+rand.Text(), a.Question, a.Options, func(_ context.Context, answer string) error {
		answers <- answer
		return nil
	})
	if err != nil {
		return nil, err
	}
	defer withdraw()
	select {
	case answer := <-answers:
		return map[string]string{"answer": answer}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (g *peerGroup) requestProtectedPaths(ctx context.Context, args json.RawMessage) (any, error) {
	if g.c.Zone != zone.Secure || g.owner.Zone != zone.Secure {
		return nil, zone.ErrZoneWriteDownDenied
	}
	var a struct {
		Reason string   `json:"reason"`
		Paths  []string `json:"paths"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid request_protected_paths arguments: %w", err)
	}
	reason := strings.TrimSpace(a.Reason)
	if reason == "" || len(reason) > 4096 {
		return nil, errors.New("reason is required (up to 4096 bytes)")
	}
	if len(a.Paths) > 32 {
		return nil, errors.New("too many paths (max 32)")
	}
	var cleanPaths []string
	for _, p := range a.Paths {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			cleanPaths = append(cleanPaths, trimmed)
		}
	}
	fullReason := reason
	if len(cleanPaths) > 0 {
		fullReason = fmt.Sprintf("%s (대상 경로: %s)", reason, strings.Join(cleanPaths, ", "))
	}

	c, err := g.svc.LoadCase(ctx, g.c.ID)
	if err != nil {
		return nil, err
	}
	if c.ProtectedPathsAllowed() {
		return map[string]any{
			"approved":        true,
			"already_allowed": true,
			"case_id":         c.ID,
		}, nil
	}

	dec, err := g.svc.RequestProtectedPathsApproval(ctx, g.c.ID, fullReason)
	if err != nil {
		return nil, err
	}
	if dec.Resolved && dec.IsApprovalOption(dec.SelectedOption) {
		return map[string]any{
			"approved":        true,
			"already_allowed": true,
			"decision_id":     dec.DecisionID,
			"action":          dec.SelectedOption,
			"case_id":         g.c.ID,
		}, nil
	}
	g.svc.notifyRuntimeChange(zone.Secure)

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
			cur, evs, lErr := g.svc.LoadCaseWithEvents(ctx, g.c.ID)
			if lErr != nil || cur == nil {
				continue
			}
			d, ok := cur.Decisions[dec.DecisionID]
			if !ok || !d.Resolved {
				continue
			}
			var note string
			for i := len(evs) - 1; i >= 0; i-- {
				if evs[i].Type != ledger.DecisionResolved {
					continue
				}
				var p decisionResolvedPayload
				if json.Unmarshal(evs[i].Data, &p) == nil && p.DecisionID == dec.DecisionID {
					note = strings.TrimSpace(p.CorrectionNote)
					break
				}
			}
			approved := d.IsApprovalOption(d.SelectedOption)
			return map[string]any{
				"approved":    approved,
				"decision_id": d.DecisionID,
				"action":      d.SelectedOption,
				"note":        note,
				"case_id":     g.c.ID,
			}, nil
		}
	}
}

type AssignmentResult struct {
	ID      string `json:"id"`
	Step    string `json:"step"`
	TodoID  string `json:"todo_id,omitempty"`
	Seat    string `json:"seat"`
	Session string `json:"session"`
	RunID   string `json:"run_id"`
	Report  string `json:"report"`
}

func AssignmentResults(events []ledger.Event) []AssignmentResult {
	var results []AssignmentResult
	for _, e := range events {
		if e.Type == ledger.AssignmentResultSubmitted {
			var result AssignmentResult
			if json.Unmarshal(e.Data, &result) == nil {
				results = append(results, result)
			}
		}
	}
	return results
}

func (g *peerGroup) submitResult(ctx context.Context, args json.RawMessage) (any, error) {
	var a struct {
		Key, Report string
		TodoID      string `json:"todo_id"`
	}
	if json.Unmarshal(args, &a) != nil || !validSessionIDPattern.MatchString(a.Key) || strings.TrimSpace(a.Report) == "" || len(a.Report) > 65536 {
		return nil, errors.New("supply a stable key and a report up to 64 KiB")
	}
	if g.c.Zone == zone.Open && g.svc.declass != nil && !g.svc.declass.Scan(a.Report).Passed {
		return nil, zone.ErrZoneWriteDownDenied
	}
	id := sha256Hex([]byte(strings.Join([]string{g.c.ID, g.owner.SeatID, g.session, g.step, a.Key}, "\x00")))
	result := AssignmentResult{ID: id, Step: g.step, Seat: g.owner.SeatID, Session: g.session, RunID: g.runID, TodoID: a.TodoID, Report: g.svc.redactObservabilityText(a.Report)}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	for {
		evs, err := g.svc.store.ReadCase(ctx, g.c.ID, 0)
		if err != nil {
			return nil, err
		}
		for _, old := range AssignmentResults(evs) {
			if old.ID == id {
				if old.Report != result.Report || old.TodoID != result.TodoID {
					return nil, errors.New("result key already used with different contents")
				}
				return map[string]string{"result_id": id}, nil
			}
		}
		if a.TodoID != "" {
			steps := g.svc.ListCaseSteps(g.c.ID, g.c.Zone, g.c.Zone)
			i, err := g.todoScope(steps)
			if err != nil {
				return nil, err
			}
			if i >= 0 {
				steps = steps[i].Todos
			}
			if !slices.ContainsFunc(steps, func(st CaseStep) bool { return st.StepID == a.TodoID }) {
				return nil, errors.New("unknown Todo in this assignment")
			}
		}
		if len(evs) == 0 {
			return nil, errors.New("case no longer exists")
		}
		err = g.svc.appendCaseIfSeq(ctx, g.c.ID, evs[len(evs)-1].Seq, ledger.Event{Type: ledger.AssignmentResultSubmitted, CaseID: g.c.ID, Zone: g.c.Zone, Actor: ledger.Actor{Kind: "seat", ID: g.owner.SeatID}, Data: raw})
		if errors.Is(err, port.ErrLedgerSeqConflict) && ctx.Err() == nil {
			continue
		}
		if err != nil {
			return nil, err
		}
		g.svc.notifyRuntimeChange(g.c.Zone)
		return map[string]string{"result_id": id}, nil
	}
}

// The runtime opens the case worktree before launching the harness so its cwd
// and sandbox refer to the checkout from the first instruction. A tool call
// attaches to that same checkout. Git cleanup runs after normal integration.
func (g *peerGroup) worktreeTool(ctx context.Context, method string) (any, error) {
	if !g.cell.RepoBacked || g.cell.Zone != zone.Secure || !strings.HasPrefix(g.cell.Branch, "nerv/work/") {
		return nil, errors.New("this assignment has no managed Git worktree")
	}
	dir, err := archetype.ResolveStartDir(g.cell.Path, g.owner.StartDir)
	if err != nil {
		return nil, err
	}
	status := "open"
	if method == "close_worktree" {
		if g.closedTreeHash == "" {
			hash, err := g.svc.worktreeSealHash(ctx, g.cell.Path)
			if err != nil {
				return nil, err
			}
			g.closedTreeHash = hash
		}
		status = "closed_for_edits"
	} else {
		g.closedTreeHash = ""
	}
	g.svc.activeRunsMu.Lock()
	if run, ok := g.svc.activeRuns[g.runID]; ok {
		run.worktreeClosed = method == "close_worktree"
		g.svc.activeRuns[g.runID] = run
	}
	g.svc.activeRunsMu.Unlock()
	return map[string]string{"status": status, "case_id": g.c.ID, "worktree": g.cell.Path, "workdir": dir, "branch": g.cell.Branch, "base": g.cell.BaseSHA}, nil
}

// worktreeSealHash hashes Git-visible working tree state (HEAD + tracked changes + non-ignored
// untracked files) so background writes to .gitignore-d build/daemon artifacts (e.g. Gradle daemon
// logs under build/ or .gradle/) do not trigger false-positive post-close_worktree failures.
func (s *Service) worktreeSealHash(ctx context.Context, dir string) (string, error) {
	headCmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "HEAD")
	headOut, headErr := headCmd.Output()
	if headErr != nil {
		if s != nil && s.cells != nil {
			return s.cells.TreeHash(ctx, dir)
		}
		return "", headErr
	}
	statusCmd := exec.CommandContext(ctx, "git", "-C", dir, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	statusOut, err := statusCmd.Output()
	if err != nil {
		return "", err
	}
	h := sha256.New()
	fmt.Fprintf(h, "head:%s\n", strings.TrimSpace(string(headOut)))
	h.Write(statusOut)
	h.Write([]byte{'\n'})

	// Parse NUL-delimited porcelain entries and hash the contents/mode of every changed or untracked path.
	tokens := bytes.Split(statusOut, []byte{0})
	var paths []string
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if len(tok) < 4 {
			continue
		}
		xy := string(tok[:2])
		rel := string(tok[3:])
		paths = append(paths, rel)
		if xy[0] == 'R' || xy[0] == 'C' || xy[1] == 'R' || xy[1] == 'C' {
			i++ // skip original path in rename/copy pair
		}
	}
	slices.Sort(paths)
	for _, rel := range paths {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		info, lErr := os.Lstat(full)
		if lErr != nil {
			if os.IsNotExist(lErr) {
				fmt.Fprintf(h, "deleted:%s\n", rel)
				continue
			}
			return "", lErr
		}
		fmt.Fprintf(h, "file:%s:mode:%o\n", rel, info.Mode()&fs.ModePerm)
		if info.Mode()&os.ModeSymlink != 0 {
			target, rErr := os.Readlink(full)
			if rErr != nil {
				return "", rErr
			}
			fmt.Fprintf(h, "symlink:%s\n", target)
			continue
		}
		if info.IsDir() {
			continue
		}
		f, oErr := os.Open(full)
		if oErr != nil {
			return "", oErr
		}
		_, cErr := io.Copy(h, f)
		f.Close()
		if cErr != nil {
			return "", cErr
		}
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
