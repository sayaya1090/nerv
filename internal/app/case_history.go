package app

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
)

func (s *Service) seatInstructions(ctx context.Context, seat archetype.Seat) (any, error) {
	rules := []string{}
	if s.dossiers != nil {
		d, err := s.dossiers.LoadDossier(ctx, seat.SeatID, seat.Zone)
		if err != nil {
			return nil, err
		}
		if d != nil {
			for _, c := range d.StandingCorrections {
				if c.SourceZone == seat.Zone {
					rules = append(rules, c.Rule)
				}
			}
		}
	}
	return map[string]any{"instructions": seat.Instructions, "operator_corrections": rules}, nil
}

func (s *Service) caseHistory(ctx context.Context, seat archetype.Seat, args json.RawMessage) (any, error) {
	return s.workspaceCaseHistory(ctx, seat, args, "")
}
func (s *Service) workspaceCaseHistory(ctx context.Context, seat archetype.Seat, args json.RawMessage, workspace string) (any, error) {
	var q struct {
		ID    string `json:"case_id"`
		Query string `json:"query"`
	}
	if len(args) > 0 && json.Unmarshal(args, &q) != nil {
		return nil, errors.New("invalid case history query")
	}
	if q.ID != "" {
		if !fs.ValidPath(q.ID) || strings.Contains(q.ID, "/") || q.ID == "." {
			return nil, errors.New("invalid case ID")
		}
		c, events, err := s.LoadCaseWithEvents(ctx, q.ID)
		if err != nil || c == nil || c.WorkspaceID != workspace || c.Zone != seat.Zone {
			return nil, errors.New("case unavailable")
		}
		results := []map[string]string{}
		for _, o := range slices.Backward(s.CaseAgentOutputsForLoaded(c, seat.Zone, nil)) {
			results = append(results, map[string]string{"output_id": o.OutputID, "run_id": o.RunID, "delegate": o.Delegate, "task_id": o.TaskID, "recorded_at": o.CreatedAt, "seat": o.SeatID, "status": string(o.Status), "result": compactOneLineTitle(o.Excerpt, 1000)})
			if len(results) == 20 {
				break
			}
		}
		return map[string]any{"case_id": c.ID, "goal": c.Goal, "state": c.State, "results": results, "submitted_results": AssignmentResults(events)}, nil
	}
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return nil, err
	}
	slices.Sort(ids)
	needle := strings.ToLower(strings.TrimSpace(q.Query))
	rows := []map[string]string{}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c, err := s.LoadCase(ctx, id)
		if err != nil || c == nil || c.WorkspaceID != workspace || c.Zone != seat.Zone || !strings.Contains(strings.ToLower(id+" "+c.Goal), needle) {
			continue
		}
		rows = append(rows, map[string]string{"case_id": id, "goal": compactOneLineTitle(c.Goal, 300), "state": string(c.State)})
		if len(rows) == 30 {
			break
		}
	}
	return rows, nil
}
