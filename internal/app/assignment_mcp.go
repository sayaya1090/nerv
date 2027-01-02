package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (g *peerGroup) assignment(ctx context.Context) (any, error) {
	c, err := g.svc.LoadCase(ctx, g.c.ID)
	if err != nil {
		return nil, err
	}
	dir, err := g.svc.resolveStartDir(g.cell.Path, g.owner.StartDir)
	if err != nil {
		return nil, err
	}
	mode := g.svc.activeRunMode(g.runID)
	if mode == "" {
		if g.step == "uphill_consult" || !g.cell.RepoBacked {
			mode = "consult"
		} else {
			mode = "execute"
		}
	}
	result := map[string]any{
		"case_id":                 c.ID,
		"goal":                    c.Goal,
		"details":                 c.Details,
		"request":                 g.request,
		"seat":                    g.owner.SeatID,
		"session":                 g.session,
		"task_id":                 g.step,
		"workdir":                 dir,
		"mode":                    mode,
		"hill_state":              string(c.State),
		"protected_paths_allowed": c.ProtectedPathsAllowed(),
		"protected_paths_pending": c.HasPendingProtectedPathsRequest(),
		"steering":                g.svc.FormatCaseSteeringPromptForSession(c.ID, c.Zone, g.owner.SeatID, g.session),
	}
	if part := c.SplitPart(); part != nil {
		result["approved_split"] = c.Split
		result["goal"] = part.Goal
		result["details"] = splitInstructions(c)
	}
	if g.cell.RepoBacked && strings.TrimSpace(g.cell.Path) != "" {
		result["worktree"] = g.cell.Path
		if r := g.cell.ReleaseCheckout; r != nil {
			result["release_tip"] = r.Tip
			result["checkpoint"] = r.Checkpoint
			result["merge_conflicts"] = r.Conflicts
		}
		repo := firstNonEmptyString(g.cell.RepoID, g.owner.RepoID)
		if repo != "" {
			result["repo_id"] = repo
			if ids := g.svc.stepRunners(ctx, c, repo); len(ids) > 0 {
				result["verification_runners"] = ids
			}
			if rel, e := g.svc.caseRelease(ctx, c); e == nil && rel.TargetRepoID == repo && rel.Policy != nil && rel.Policy.PostMergeVerifier != "" {
				result["post_merge_verifier"] = rel.Policy.PostMergeVerifier
			}
			var checks []string
			for _, p := range g.svc.ListProjects(c.Zone) {
				instruction := strings.TrimSpace(p.VerificationInstructions)
				if p.Zone == c.Zone && p.WorkspaceID == c.WorkspaceID && p.RepoID == repo && instruction != "" && !slices.Contains(checks, instruction) {
					checks = append(checks, instruction)
				}
			}
			if len(checks) > 0 {
				result["verification_instructions"] = checks
			}
		}
		if strings.TrimSpace(g.cell.Branch) != "" {
			result["branch"] = g.cell.Branch
		}
		if strings.TrimSpace(g.cell.BaseSHA) != "" {
			result["base"] = g.cell.BaseSHA
		}
	}
	for _, st := range g.svc.ListCaseSteps(c.ID, c.Zone, c.Zone) {
		if st.StepID == g.step {
			result["step"] = st
			break
		}
	}
	return result, nil
}

func (s *Service) activeRunMode(runID string) string {
	id := strings.TrimSpace(runID)
	if s == nil || id == "" {
		return ""
	}
	s.activeRunsMu.Lock()
	defer s.activeRunsMu.Unlock()
	if ent, ok := s.activeRuns[id]; ok {
		return strings.TrimSpace(string(ent.info.Mode))
	}
	return ""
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
	g.svc.markRunHadInFlightChat(g.runID)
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
		Question   string
		RepairSeat string `json:"repair_seat"`
		Options    []string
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
	if a.RepairSeat != "" {
		if len(a.Options) != 0 {
			return nil, errors.New("repair_seat requires a question without answer options")
		}
		return g.requestRepair(ctx, a.RepairSeat, a.Question)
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
	Binding *evidenceBinding `json:"binding,omitempty"`
	ID      string           `json:"id"`
	Step    string           `json:"step"`
	TodoID  string           `json:"todo_id,omitempty"`
	Seat    string           `json:"seat"`
	Session string           `json:"session"`
	RunID   string           `json:"run_id"`
	Report  string           `json:"report"`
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
	for {
		fresh, evs, err := g.svc.LoadCaseWithEvents(ctx, g.c.ID)
		if err != nil {
			return nil, err
		}
		for _, old := range AssignmentResults(evs) {
			if old.ID == id {
				if fresh.ApprovedDefects != "" || fresh.Split != nil {
					turn := completionTurn{g.owner.SeatID, g.session, g.step, g.cell}
					current := g.svc.completionBinding(ctx, fresh, turn, g.svc.operatorAnswers(fresh, evs, turn))
					if fresh.Split != nil && old.TodoID == "" && current.Scope != "" {
						current.Scope = splitHash([]string{current.Scope, fresh.Split.ApprovedVersion})
					}
					if old.Binding == nil || old.Binding.Scope != current.Scope {
						return nil, errors.New("scope changed: reverify and submit with a new key")
					}
				}
				if old.Report != result.Report || old.TodoID != result.TodoID {
					return nil, errors.New("result key already used with different contents")
				}
				if g.cell.ReleaseCheckout != nil {
					tree, e := g.svc.cells.(port.ReleaseWorkspace).SubmissionTree(ctx, g.cell)
					if e != nil || old.Binding == nil || old.Binding.Candidate != g.cell.BaseSHA || old.Binding.Revision != tree {
						return nil, errors.New("stale result key: verify this checkout and submit with a new key")
					}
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
		turn := completionTurn{g.owner.SeatID, g.session, g.step, g.cell}
		binding := g.svc.completionBinding(ctx, fresh, turn, g.svc.operatorAnswers(fresh, evs, turn))
		if fresh.Split != nil && a.TodoID == "" && binding.Scope != "" {
			binding.Scope = splitHash([]string{binding.Scope, fresh.Split.ApprovedVersion})
		}
		binding.Criterion = criterionHash(g.svc.ListCaseSteps(g.c.ID, g.c.Zone, g.c.Zone), g.step, a.TodoID)
		if g.cell.ReleaseCheckout != nil && binding.Revision == "" {
			return nil, errors.New("cannot bind result to release tree")
		}
		if g.cell.ReleaseCheckout != nil {
			for _, old := range turnSubmissions(g.c, evs, turn) {
				if old.Report == result.Report && old.Binding != nil && (old.Binding.Candidate != binding.Candidate || old.Binding.Revision != binding.Revision) {
					return nil, errors.New("stale report: include the current candidate and fresh verification results")
				}
			}
		}
		result.Binding = &binding
		raw, err := json.Marshal(result)
		if err != nil {
			return nil, err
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
