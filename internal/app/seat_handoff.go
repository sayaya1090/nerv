package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// SeatMatchesRemoteScope reports whether `st` is authorized to serve remote handoffs for `(z, scopeKey)`.
// It accepts either a legacy exact repository match (`st.RepoID == scopeKey`) or a configured workspace scope
// that explicitly contains `st.SeatID` (supporting non-repository/local-folder seats and multi-repo workspaces).
func (s *Service) SeatMatchesRemoteScope(st archetype.Seat, z zone.Zone, scopeKey string) bool {
	cleanScope := strings.TrimSpace(scopeKey)
	if cleanScope == "" || st.Zone != z {
		return false
	}
	if st.RepoID != "" && st.RepoID == cleanScope {
		return true
	}
	if ws, ok := s.Workspace(cleanScope); ok && slices.Contains(ws.Seats, st.SeatID) {
		return true
	}
	return false
}

// ResolveHandoffWorkspaceID returns the workspace ID owning a remote handoff's local case
// (falling back to seat/project scope matching before the local case is created).
func (s *Service) ResolveHandoffWorkspaceID(ctx context.Context, _ zone.Zone, seatID, project, caseID string) string {
	if cid := strings.TrimSpace(caseID); cid != "" {
		if c, err := s.LoadCase(ctx, cid); err == nil && c != nil && strings.TrimSpace(c.WorkspaceID) != "" {
			return strings.TrimSpace(c.WorkspaceID)
		}
	}
	if sid := strings.TrimSpace(seatID); sid != "" {
		return s.resolveRemoteHandoffWorkspace(archetype.Seat{SeatID: sid}, project, "")
	}
	return ""
}

func (s *Service) resolveRemoteHandoffWorkspace(st archetype.Seat, project, workspaceHint string) string {
	cleanProj := strings.TrimSpace(project)
	if cleanProj != "" {
		if ws, ok := s.Workspace(cleanProj); ok && slices.Contains(ws.Seats, st.SeatID) {
			return ws.ID
		}
		var repoMatch string
		matches := 0
		for _, ws := range s.Workspaces() {
			if slices.Contains(ws.Seats, st.SeatID) && slices.Contains(ws.Repositories, cleanProj) {
				repoMatch = ws.ID
				matches++
			}
		}
		if matches == 1 {
			return repoMatch
		}
	}
	if hint := strings.TrimSpace(workspaceHint); hint != "" {
		if ws, ok := s.Workspace(hint); ok && slices.Contains(ws.Seats, st.SeatID) {
			return ws.ID
		}
	}
	return ""
}

// ConsultPublishedSeat checks the exact approved route against the seat used by this turn.
func (s *Service) ConsultPublishedSeat(ctx context.Context, task port.RemoteRequest) (string, error) {
	if strings.TrimSpace(task.Project) == "" {
		return "", errors.New("missing remote project")
	}
	if !task.Zone.Valid() {
		return "", zone.ErrInvalidZone
	}
	seats, err := s.ListSeats(ctx, task.Zone)
	if err != nil {
		return "", err
	}
	cleanSeatID := strings.TrimSpace(task.Seat)
	st, exists := seats[cleanSeatID]
	if !exists || (task.Zone == zone.Open && st.Zone != zone.Open) {
		return "", fmt.Errorf("seat %q is not provisioned", cleanSeatID)
	}
	if s.IsSeatProvisionIncomplete(ctx, st.Zone, cleanSeatID) {
		return "", fmt.Errorf("%w: %s", ErrSeatProvisionIncomplete, cleanSeatID)
	}
	if !s.SeatMatchesRemoteScope(st, task.Zone, task.Project) {
		return "", errors.New("remote seat scope changed")
	}
	if task.Zone == zone.Open && s.declass != nil {
		if scan := s.declass.Scan(task.Request + "\n\n" + task.Expected); !scan.Passed {
			return "", fmt.Errorf("%w: remote request to open seat %q blocked by declassification scanner (%s)",
				zone.ErrZoneWriteDownDenied, st.SeatID, strings.Join(scan.Findings, "; "))
		}
	}

	meta := port.RemoteHandoffContextFrom(ctx)
	wsID := s.resolveRemoteHandoffWorkspace(st, task.Project, meta.WorkspaceHint)
	sessID := normalizePeerWorkKey("remote-"+task.ID, meta.Node, st.SeatID, task.Project)

	goalSnippet := strings.Join(strings.Fields(strings.TrimSpace(task.Request)), " ")
	if len([]rune(goalSnippet)) > 64 {
		goalSnippet = string([]rune(goalSnippet)[:64]) + "…"
	}
	originLabel := strings.TrimSpace(meta.Node)
	if originLabel == "" {
		originLabel = strings.TrimSpace(task.Project)
	}
	goal := fmt.Sprintf("[원격 요청] %s (%s)", goalSnippet, originLabel)

	var details strings.Builder
	details.WriteString("## 원격 노드 협업 요청 (읽기 전용)\n")
	if meta.Node != "" {
		fmt.Fprintf(&details, "- 요청 노드: `%s`\n", meta.Node)
	}
	if task.Parent != "" {
		fmt.Fprintf(&details, "- 원격 상위 케이스: `%s`\n", task.Parent)
	}
	fmt.Fprintf(&details, "- 핸드오프 ID: `%s`\n", task.ID)
	fmt.Fprintf(&details, "- 공유 스코프: `%s`\n", task.Project)
	details.WriteString("\n### 요청 내용\n")
	details.WriteString(strings.TrimSpace(task.Request))
	if exp := strings.TrimSpace(task.Expected); exp != "" {
		details.WriteString("\n\n### 기대 결과\n")
		details.WriteString(exp)
	}
	details.WriteString("\n\n### 수행 규약\n")
	details.WriteString("- 본 케이스는 원격 노드에서 승인된 **읽기 전용 협업 케이스**입니다. 저장소 파일을 수정하거나 커밋/PR을 만들지 마세요.\n")
	details.WriteString("- 최종 답변에 요청자가 검토·반출할 수 있도록 근거와 결과를 명확히 정리해 주세요.\n")

	vc, err := s.OpenCaseWithOptions(ctx, OpenCaseOptions{
		AutoGenerateID:  true,
		WorkspaceID:     wsID,
		Zone:            task.Zone,
		Goal:            goal,
		Details:         details.String(),
		AssignedSeat:    st.SeatID,
		AssignedSession: sessID,
		MaxMinutes:      30,
		MaxCostUSD:      3.0,
		RemoteHandoff: &caseflow.RemoteHandoffRef{
			Node:       meta.Node,
			HandoffID:  task.ID,
			ParentCase: task.Parent,
			Project:    task.Project,
		},
	})
	if err != nil {
		return "", err
	}
	if meta.OnCaseCreated != nil {
		meta.OnCaseCreated(vc.ID)
	}

	if s.cells != nil && len(s.delegates) > 0 {
		res, sErr := s.SolveCaseAutonomously(ctx, AutonomousSolveRequest{
			CaseID:    vc.ID,
			SeatID:    st.SeatID,
			SessionID: sessID,
		})
		if sErr != nil {
			return "", sErr
		}
		out := strings.TrimSpace(res.Output)
		if out == "" {
			return "", errors.New("remote agent consultation returned empty output")
		}
		return out, nil
	}

	// Fallback when no cell provider is configured (e.g., lightweight unit tests or non-repo nodes).
	fallbackRunID := fmt.Sprintf("%s-remote-%x", vc.ID, time.Now().UTC().UnixNano())
	fallbackPrompt := task.Request + "\n\n" + task.Expected
	fallbackCtx, finishFallback := s.registerActiveRun(ctx, ActiveRunInfo{
		Model:          st.Model,
		WorkspaceID:    wsID,
		RunID:          fallbackRunID,
		CaseID:         vc.ID,
		TaskID:         "uphill_consult",
		SeatID:         st.SeatID,
		SessionID:      sessID,
		Delegate:       st.Delegate,
		Zone:           effectiveVisibilityZone(vc.Zone, st.Zone),
		Mode:           "investigate",
		RequestSummary: task.Request,
		RequestPrompt:  fallbackPrompt,
	})
	answer, err := s.askSeat(fallbackCtx, task.Zone, task.Seat, sessID, fallbackPrompt, task.Project, "")
	outStatus := OutputStatusCompleted
	outText := strings.TrimSpace(answer.Answer)
	if err != nil {
		outStatus = OutputStatusFailed
		if outText == "" {
			outText = err.Error()
		}
	} else if answer.Source != "delegate_consult" || answer.Error != "" {
		outStatus = OutputStatusFailed
		if outText == "" {
			outText = firstNonEmptyStr(answer.Error, "remote agent consultation failed")
		}
	}
	_ = s.RecordCaseAgentOutput(vc.Zone, CaseAgentOutputEntry{
		RunID:          fallbackRunID,
		CaseID:         vc.ID,
		TaskID:         "uphill_consult",
		SeatID:         st.SeatID,
		SessionID:      sessID,
		Delegate:       firstNonEmptyStr(answer.Delegate, st.Delegate),
		Zone:           st.Zone,
		Mode:           "investigate",
		Status:         outStatus,
		RequestSummary: task.Request,
		RequestPrompt:  fallbackPrompt,
		Excerpt:        outText,
		CacheUsage:     answer.CacheUsage,
	})
	finishFallback()
	if err != nil {
		return "", err
	}
	if answer.Source != "delegate_consult" || answer.Error != "" {
		return "", errors.New("remote agent consultation failed")
	}
	return answer.Answer, nil
}
