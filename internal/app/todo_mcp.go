package app

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

type mcpTodo struct {
	Phase            string `json:"phase,omitempty"`
	VerificationKind string `json:"verification_kind,omitempty"`

	ID     string `json:"id,omitempty"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

func todoRevision(items []mcpTodo) string {
	b, _ := json.Marshal(items)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// An assigned step owns its child checklist. A whole-case assignment can
// edit the top-level checklist only while it contains no delegated work.
func (g *peerGroup) todoScope(steps []CaseStep) (int, error) {
	for i, st := range steps {
		if st.StepID == g.step && st.AssignedSeat == g.owner.SeatID && st.AssignedSession == g.session && st.Status == "in_progress" {
			return i, nil
		}
	}
	if g.step == "case_solve" || g.step == "uphill_consult" || g.c.ID == "CASE-"+g.step {
		for _, st := range steps {
			if st.AssignedSeat != "" || st.AssignedSession != "" || st.Completion != "" {
				return -1, errors.New("case plan contains assigned steps")
			}
		}
		return -1, nil
	}
	return -1, errors.New("Todo assignment is no longer active")
}

func todoItems(steps []CaseStep) []mcpTodo {
	items := make([]mcpTodo, len(steps))
	for i, st := range steps {
		items[i] = mcpTodo{ID: st.StepID, Title: st.Title, Status: string(st.Status), Phase: st.Phase, VerificationKind: st.VerificationKind}
	}
	return items
}

func (g *peerGroup) manageTodos(method string, args json.RawMessage) (any, error) {
	var request struct {
		Revision string    `json:"revision"`
		Items    []mcpTodo `json:"items"`
	}
	if method == "update_todos" {
		if err := json.Unmarshal(args, &request); err != nil || request.Items == nil || request.Revision == "" {
			return nil, errors.New("supply revision and the complete ordered items array")
		}
	}
	var rejected error
	var result []mcpTodo
	access := func(plan []CaseStep) []CaseStep {
		i, err := g.todoScope(plan)
		if err != nil {
			rejected = err
			return plan
		}
		current := plan
		if i >= 0 {
			current = plan[i].Todos
		}
		result = todoItems(current)
		if method == "list_todos" {
			return plan
		}
		if request.Revision != todoRevision(result) {
			rejected = errors.New("plan changed; call list_todos and retry")
			return plan
		}
		next := make([]CaseStep, 0, len(request.Items))
		for _, item := range request.Items {
			title := strings.TrimSpace(item.Title)
			if title == "" || len([]rune(title)) > 120 || !CaseStepStatus(item.Status).Valid() {
				rejected = errors.New("invalid Todo title or status")
				return plan
			}
			if i < 0 {
				parsed := normalizeCaseStepsSlice([]CaseStep{{Title: title}}, "")
				if len(parsed) != 1 || parsed[0].AssignedSeat != "" || parsed[0].Completion != "" {
					rejected = errors.New("Todo titles cannot assign seats or set completion gates")
					return plan
				}
			}
			var st CaseStep
			if item.ID != "" {
				index := slices.IndexFunc(current, func(st CaseStep) bool { return st.StepID == item.ID })
				if index < 0 {
					rejected = errors.New("unknown Todo ID")
					return plan
				}
				st = current[index]
			} else {
				st.StepID = "todo_" + rand.Text()
			}
			if item.Phase != "" || item.VerificationKind != "" {
				if item.Phase != "pre_merge" && item.Phase != "post_merge" || item.Phase == "post_merge" && item.VerificationKind == "" {
					rejected = errors.New("invalid verification phase or missing verification_kind")
					return plan
				}
				st.Phase, st.VerificationKind = item.Phase, item.VerificationKind
			}
			if st.Phase == "post_merge" && item.Status != "pending" {
				rejected = errors.New("post_merge evidence is recorded by the coordinator")
				return plan
			}
			st.Title = title
			st.Status = CaseStepStatus(item.Status)
			next = append(next, st)
		}
		if i < 0 {
			return next
		}
		plan[i].Todos = next
		return plan
	}
	if method == "list_todos" {
		access(g.svc.ListCaseSteps(g.c.ID, g.c.Zone, g.c.Zone))
	} else {
		plan, err := g.svc.commitStepEdit(g.c.ID, g.c.Zone, access, func() {
			if rejected != nil {
				return
			}
			g.svc.activeRunsMu.Lock()
			if run, ok := g.svc.activeRuns[g.runID]; ok {
				run.explicitTodos = true
				g.svc.activeRuns[g.runID] = run
			}
			g.svc.activeRunsMu.Unlock()
		})
		if err != nil {
			return nil, err
		}
		if rejected == nil {
			i, err := g.todoScope(plan)
			if err != nil {
				return nil, err
			}
			if i >= 0 {
				plan = plan[i].Todos
			}
			result = todoItems(plan)
		}
	}
	if rejected != nil {
		return nil, rejected
	}
	return map[string]any{"items": result, "revision": todoRevision(result)}, nil
}

func (s *Service) runHasExplicitTodos(runID string) bool {
	s.activeRunsMu.Lock()
	defer s.activeRunsMu.Unlock()
	return s.activeRuns[runID].explicitTodos
}
