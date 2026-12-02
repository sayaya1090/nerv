package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"strings"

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
			hash, err := g.svc.cells.TreeHash(ctx, g.cell.Path)
			if err != nil {
				return nil, err
			}
			g.closedTreeHash = hash
		}
		status = "closed_for_edits"
	} else {
		g.closedTreeHash = ""
	}
	return map[string]string{"status": status, "case_id": g.c.ID, "worktree": g.cell.Path, "workdir": dir, "branch": g.cell.Branch, "base": g.cell.BaseSHA}, nil
}
