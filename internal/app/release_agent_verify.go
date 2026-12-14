package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
)

// RunReleaseAgentVerificationMilestone creates (idempotently) a read-only verification Case
// bound to an `agent_auto` release milestone, links `milestone.verification_case_id`,
// transitions the milestone to `running`, and launches asynchronous read-only verification
// when a delegate harness is registered for the assigned seat.
func (s *Service) RunReleaseAgentVerificationMilestone(ctx context.Context, releaseID, milestoneID string, force bool) (delivery.Release, string, error) {
	releaseID = strings.TrimSpace(releaseID)
	milestoneID = strings.TrimSpace(milestoneID)
	if releaseID == "" || milestoneID == "" {
		return delivery.Release{}, "", errors.New("release_id and milestone_id are required")
	}

	snap, err := s.loadConsistentDeliverySnapshot(ctx)
	if err != nil {
		return delivery.Release{}, "", err
	}
	rel, ok := snap.releases[releaseID]
	if !ok {
		return delivery.Release{}, "", fmt.Errorf("release %q not found", releaseID)
	}
	if !rel.State.CanUpdateMilestones() {
		return delivery.Release{}, "", fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, rel.State)
	}

	idx := slices.IndexFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool { return m.MilestoneID == milestoneID })
	if idx < 0 {
		return delivery.Release{}, "", fmt.Errorf("milestone %q not found in release %s", milestoneID, releaseID)
	}
	ms := rel.TestSchedule[idx]
	if strings.TrimSpace(ms.Workflow) != "" || strings.TrimSpace(ms.Script) != "" {
		return delivery.Release{}, "", fmt.Errorf("milestone %q is not an agent_auto checklist milestone", milestoneID)
	}
	if ms.StageID != "" && rel.StageBlockedByUpstream(ms.StageID) {
		return delivery.Release{}, "", fmt.Errorf("%w: upstream stage is not yet deployed for %s", ErrInvalidReleaseState, ms.StageID)
	}

	candSHA := strings.TrimSpace(rel.Deployment.CandidateSHA)
	// Hard Constraint 2 (Idempotency): Do not create duplicate verification cases for the same
	// (release_id, milestone_id, candidate_sha) when an active or passed verification case exists.
	if !force && strings.TrimSpace(ms.VerificationCaseID) != "" {
		if ms.Status == delivery.MilestonePassed && (candSHA == "" || ms.VerifiedSHA == candSHA) {
			return rel, ms.VerificationCaseID, nil
		}
		if existing, lErr := s.LoadCase(ctx, ms.VerificationCaseID); lErr == nil && existing != nil && existing.VerificationTarget != nil {
			if strings.TrimSpace(existing.VerificationTarget.CandidateSHA) == candSHA &&
				(ms.Status == delivery.MilestoneRunning || !s.GetCaseArchive(existing.ID, existing.Zone, existing.Zone).Archived) {
				return rel, existing.ID, nil
			}
		}
	}

	chosenSeat, seatObj, err := s.pickVerificationSeatForRelease(ctx, rel, ms)
	if err != nil {
		return delivery.Release{}, "", err
	}

	goal := fmt.Sprintf("[%s] %s 검증 (%s)", rel.Version, strings.TrimSpace(ms.Title), ms.MilestoneID)
	if strings.TrimSpace(rel.Version) == "" {
		goal = fmt.Sprintf("[%s] %s 검증 (%s)", rel.ReleaseID, strings.TrimSpace(ms.Title), ms.MilestoneID)
	}
	prompt := buildReleaseVerificationPrompt(rel, ms)

	vc, err := s.OpenCaseWithOptions(ctx, OpenCaseOptions{
		AutoGenerateID: true,
		WorkspaceID:    rel.WorkspaceID,
		Zone:           rel.Zone,
		Goal:           goal,
		Details:        prompt,
		AssignedSeat:   chosenSeat,
		MaxMinutes:     30,
		MaxCostUSD:     3.0,
		VerificationTarget: &caseflow.VerificationTarget{
			ReleaseID:    rel.ReleaseID,
			StageID:      ms.StageID,
			MilestoneID:  ms.MilestoneID,
			CandidateSHA: candSHA,
		},
	})
	if err != nil {
		return delivery.Release{}, "", err
	}

	updatedRel, err := s.bindVerificationCaseToMilestone(ctx, rel.ReleaseID, ms.MilestoneID, vc.ID, chosenSeat)
	if err != nil {
		return delivery.Release{}, "", err
	}

	// Launch asynchronous read-only verification when a delegate harness is configured for the seat.
	if seatObj.Delegate != "" && s.delegates != nil {
		if _, hasDel := s.delegates[seatObj.Delegate]; hasDel {
			caseID := vc.ID
			seatID := chosenSeat
			go func() {
				runCtx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
				defer cancel()
				_, _ = s.SolveCaseAutonomously(runCtx, AutonomousSolveRequest{
					CaseID: caseID,
					SeatID: seatID,
				})
			}()
		}
	}

	return updatedRel, vc.ID, nil
}

func (s *Service) bindVerificationCaseToMilestone(ctx context.Context, releaseID, milestoneID, caseID, ownerSeat string) (delivery.Release, error) {
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()

	for casAttempt := 0; casAttempt < 3; casAttempt++ {
		snap, err := s.loadReleaseGlobalSnapshot(ctx)
		if err != nil {
			return delivery.Release{}, err
		}
		rel, ok := snap.releases[releaseID]
		if !ok {
			return delivery.Release{}, fmt.Errorf("release %q not found", releaseID)
		}
		idx := slices.IndexFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool { return m.MilestoneID == milestoneID })
		if idx < 0 {
			return delivery.Release{}, fmt.Errorf("milestone %q not found in release %s", milestoneID, releaseID)
		}
		rel.TestSchedule[idx].VerificationCaseID = caseID
		rel.TestSchedule[idx].Status = delivery.MilestoneRunning
		if ownerSeat != "" {
			rel.TestSchedule[idx].OwnerSeat = ownerSeat
		}
		rel.State = delivery.ReleaseTesting

		b, err := json.Marshal(rel)
		if err != nil {
			return delivery.Release{}, err
		}
		appErr := s.appendGlobalIfSeq(ctx, rel.Zone, snap.seqByZone[rel.Zone], ledger.Event{
			Type:  ledger.ReleaseTestUpdated,
			Zone:  rel.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"},
			Data:  b,
		})
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 {
			continue
		}
		if appErr != nil {
			return delivery.Release{}, appErr
		}
		_, _ = s.publishReleaseDeliverable(ctx, rel)
		return rel, nil
	}
	return delivery.Release{}, port.ErrLedgerSeqConflict
}

func (s *Service) pickVerificationSeatForRelease(ctx context.Context, rel delivery.Release, ms delivery.TestMilestone) (string, archetype.Seat, error) {
	seats, err := s.ListSeats(ctx, rel.Zone)
	if err != nil {
		return "", archetype.Seat{}, err
	}
	var wsSeats []string
	if rel.WorkspaceID != "" {
		if ws, ok := s.Workspace(rel.WorkspaceID); ok {
			wsSeats = ws.Seats
		}
	}
	allowed := func(st archetype.Seat) bool {
		if st.Zone != rel.Zone {
			return false
		}
		if len(wsSeats) > 0 && !slices.Contains(wsSeats, st.SeatID) {
			return false
		}
		return true
	}

	// 1. Honor explicit owner_seat on the milestone when provisioned and allowed.
	if explicit := strings.TrimSpace(ms.OwnerSeat); explicit != "" {
		if st, ok := seats[explicit]; ok && allowed(st) {
			return st.SeatID, st, nil
		}
	}

	// 2. Prefer cross-verification: pick a seat that did NOT author the release's included cases.
	authorSeats := make(map[string]bool)
	for _, cid := range rel.IncludedCases {
		if c, lErr := s.LoadCase(ctx, cid); lErr == nil && c != nil && strings.TrimSpace(c.AssignedSeat) != "" {
			authorSeats[strings.TrimSpace(c.AssignedSeat)] = true
		}
	}

	var candidates []archetype.Seat
	for _, st := range seats {
		if allowed(st) {
			candidates = append(candidates, st)
		}
	}
	slices.SortFunc(candidates, func(a, b archetype.Seat) int {
		return strings.Compare(a.SeatID, b.SeatID)
	})
	for _, st := range candidates {
		if !authorSeats[st.SeatID] {
			return st.SeatID, st, nil
		}
	}
	if len(candidates) > 0 {
		return candidates[0].SeatID, candidates[0], nil
	}
	return "", archetype.Seat{}, fmt.Errorf("no provisioned %s seat available for agent_auto milestone %q", rel.Zone, ms.MilestoneID)
}

func buildReleaseVerificationPrompt(rel delivery.Release, ms delivery.TestMilestone) string {
	var b strings.Builder
	b.WriteString("## 릴리즈 자동 검증 지시 (읽기 전용)\n")
	fmt.Fprintf(&b, "- 릴리즈: `%s` (%s) — %s\n", rel.ReleaseID, rel.Version, rel.Title)
	if ms.StageID != "" {
		fmt.Fprintf(&b, "- 스테이지: `%s`\n", ms.StageID)
	}
	fmt.Fprintf(&b, "- 마일스톤: `%s` (%s)\n", ms.MilestoneID, ms.Title)
	if sha := strings.TrimSpace(rel.Deployment.CandidateSHA); sha != "" {
		fmt.Fprintf(&b, "- 후보 커밋 SHA: `%s`\n", sha)
	}
	if len(rel.IncludedCases) > 0 {
		fmt.Fprintf(&b, "- 포함 케이스: %s\n", strings.Join(rel.IncludedCases, ", "))
	}
	if len(ms.Checklist) > 0 {
		b.WriteString("\n### 체크리스트 항목\n")
		for _, item := range ms.Checklist {
			mark := "[ ]"
			if item.Checked {
				mark = "[x]"
			}
			fmt.Fprintf(&b, "- %s `%s`: %s\n", mark, item.ID, item.Label)
		}
	}
	b.WriteString("\n### 수행 규약\n")
	b.WriteString("1. 본 케이스는 **읽기 전용 검증 케이스**입니다. 저장소 파일을 수정하거나 커밋/PR을 만들지 마세요.\n")
	b.WriteString("2. 위 체크리스트 각 항목을 코드·테스트·환경 근거로 점검하세요.\n")
	fmt.Fprintf(&b, "3. 검증이 끝나면 반드시 `nerv_release_update_milestone` MCP 도구를 호출해 `release_id=%q`, `milestone_id=%q`, 항목별 `checklist` (`[{id, checked}]`), 근거 `comment`/`report`, 최종 `status` (`passed` 또는 `failed`)를 기록하세요.\n", rel.ReleaseID, ms.MilestoneID)
	return b.String()
}
