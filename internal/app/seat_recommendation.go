package app

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const (
	writeTask   = "cell_write"
	readTask    = "repo_read"
	unclearTask = "unknown"
)

var (
	reviewObject    = regexp.MustCompile(`(?i)(?:수정|구현)(?:\s*(?:사항|내용|결과|내역|여부|코드|안))?\s*(?:을|를)?\s*(?:독립\s*)?(?:검증|검토|확인)|\b(?:verify|review|audit|check) (?:the )?(?:fix|implementation|changes?)\b`)
	readOnlyRequest = regexp.MustCompile(`(?i)읽기\s*전용\s*(?:조사|검토|검증|분석)|\bread[- ]only (?:review|audit|investigation)\b|(?:수정|변경|구현)\s*(?:없이|금지|하지\s*말)|조사만|검증만|\b(?:no|without) (?:code )?(?:edits?|changes?)\b`)
	writeRequest    = regexp.MustCompile(`(?i)구현|수정|리팩[터토]|버그\s*해결|코드\s*(?:변경|정리|제거)|(?:기능|버튼|화면|테스트|코드)\s*(?:추가|삭제)|화면.{0,15}개선|\b(?:fix|implement|refactor|rewrite|remove|add|modify)\b`)
	readRequest     = regexp.MustCompile(`(?i)읽기\s*전용|\bread[- ]only\b|조사|검증|분석|확인|검토|진단|점검|질문|보고|재현|실패|독립 QA|\b(?:investigate|verify|review|audit|diagnose|check|analysis|inspect|failure|reproduce)\b`)
	uiTerm          = regexp.MustCompile(`(?i)\b(?:ui|ux|css|html|frontend|front-end|dashboard|web)\b|화면|대시보드|프론트|스타일|버튼|레이아웃`)
	qaTerm          = regexp.MustCompile(`(?i)\b(?:qa|verification|audit|testing)\b|검증|품질|테스트|회귀`)
)

func taskRequirement(text string) string {
	switch {
	case readOnlyRequest.MatchString(text):
		return readTask
	case writeRequest.MatchString(reviewObject.ReplaceAllString(text, "")):
		return writeTask
	case readRequest.MatchString(text):
		return readTask
	default:
		return unclearTask
	}
}

// Only use the actual request for capability classification. Quoted issue
// discussion may inform ranking but cannot grant write access.
func issueRequirement(issues []delivery.Issue) string {
	required := readTask
	for _, issue := range issues {
		task := taskRequirement(issue.Title + "\n" + issue.Body)
		if task == unclearTask {
			return unclearTask
		}
		if task == writeTask {
			required = writeTask
		}
	}
	return required
}

func (s *Service) seatExclusion(st archetype.Seat, required string) string {
	spec, ok := archetype.Lookup(st.ArchetypeID)
	if !ok {
		return "unknown_template"
	}
	tools := st.ToolPresets
	if tools == nil {
		tools = spec.DefaultPresetsForZone(st.Zone)
	}
	if required != readTask && required != writeTask {
		return "unknown_requirement"
	}
	if required == writeTask {
		if st.Zone != zone.Secure || !slices.Contains(spec.DefaultToolPresets, archetype.PresetCellWrite) || !slices.Contains(tools, archetype.PresetCellWrite) {
			return "no_cell_write"
		}
		// A planning-only service has no execution adapters. With an engine
		// configured also enforce the delegate's actual write surface.
		if len(s.delegates) > 0 {
			del, registered := s.delegates[st.Delegate]
			if !registered {
				return "delegate_unavailable"
			}
			if runtime, ok := del.(port.TemplateRuntime); ok && !slices.Contains(runtime.TemplateCapabilities(), archetype.CapCellWrite) {
				return "write_unavailable"
			}
			if surface, ok := del.(port.ExecutionSurface); ok && !surface.SurfaceCanExecuteWrite() {
				return "write_unavailable"
			}
		}
		if s.cells != nil && !s.CanSeatExecuteCaseAutonomously(st) {
			return "write_unavailable"
		}
	} else if st.Zone == zone.Secure && !slices.Contains(tools, archetype.PresetRepoReadonly) {
		return "no_repo_read"
	}
	return ""
}

func seatFit(st archetype.Seat, duties []string, goal, hint, required string) (int, string) {
	score := 0
	reasons := []string{}
	if hint != "" && strings.EqualFold(st.RepoID, hint) {
		score += 50
		reasons = append(reasons, "repository")
	}
	role := strings.Join([]string{string(st.ArchetypeID), st.DisplayName, st.Responsibility, strings.Join(duties, " "), strings.Join(st.AllowedNamespaces, " "), st.Instructions}, " ")
	if required == readTask && (qaTerm.MatchString(st.DisplayName+" "+st.Responsibility+" "+strings.Join(duties, " ")) || st.ArchetypeID == archetype.CodeReadOnly) {
		score += 30
		if st.ArchetypeID == archetype.CodeReadOnly {
			score += 15
		}
		reasons = append(reasons, "review_role")
	}
	if uiTerm.MatchString(goal) && uiTerm.MatchString(role) {
		score += 10
		reasons = append(reasons, "ui_role")
	}
	for _, d := range append(slices.Clone(duties), st.Responsibility) {
		if strings.TrimSpace(d) != "" && strings.Contains(strings.ToLower(goal), strings.ToLower(d)) {
			score += 15
			reasons = append(reasons, "duty")
			break
		}
	}
	if len(reasons) == 0 {
		return score, "capability"
	}
	return score, strings.Join(reasons, "+")
}

func (s *Service) recommendedSeat(ctx context.Context, z zone.Zone, goal, required, hint string, seats map[string]archetype.Seat) (*caseflow.SeatRecommendation, error) {
	a := &caseflow.SeatRecommendation{Required: required, Path: "blocked"}
	roles, err := s.TeamRoles(z)
	if err != nil {
		return nil, err
	}
	candidates := map[string]string{}
	best, score := "", -1
	// External references can be aliases. Enforce a repository match when
	// the hint resolves to a known repository in this scope.
	scoped := hint != "" && slices.Contains(s.ConfiguredRepoIDs(z), hint)
	for _, st := range seats {
		if st.Zone == z && repoMatchesTarget(st.RepoID, hint) {
			scoped = true
			break
		}
	}
	for _, id := range slices.Sorted(maps.Keys(seats)) {
		st := seats[id]
		if st.Zone != z {
			continue
		}
		reason := s.seatExclusion(st, required)
		if reason == "" && required == writeTask && scoped && !repoMatchesTarget(st.RepoID, hint) {
			reason = "repository_mismatch"
		}
		if reason == "" && s.IsSeatProvisionIncomplete(ctx, z, id) {
			reason = "provision_incomplete"
		}
		eligible := reason == ""
		if eligible {
			duties := roles.duties(id)
			points, fit := seatFit(st, duties, goal, hint, required)
			reason = fit
			if points > score {
				best, score = id, points
			}
			candidates[id] = strings.Join([]string{string(st.ArchetypeID), st.DisplayName, st.RepoID, strings.Join(st.AllowedNamespaces, ", "), st.Responsibility, st.Instructions, strings.Join(duties, "\n")}, "\n")
		}
		a.Candidates = append(a.Candidates, caseflow.SeatCandidate{SeatID: id, Eligible: eligible, Reason: reason})
	}
	if best == "" {
		a.Reason = "필수 능력(" + required + ")을 갖춘 같은 구역의 담당자가 없습니다. 워크스페이스를 지정하고 담당자 권한과 실행 설정을 확인하세요."
		if required == unclearTask {
			a.Reason = "작업 범위가 불명확합니다. 조사·검증 또는 구현·수정 여부를 명시하거나 담당자를 직접 선택하세요."
		}
		return a, nil
	}
	a.Selected = best
	a.Path = "fallback"
	a.Reason = "judge_unavailable"
	if len(candidates) == 1 {
		a.Path = "single"
		a.Reason = "only_eligible"
		return a, nil
	}
	if j := s.judgeFor(z); j != nil {
		r, e := judgeRanking(ctx, j, "Choose at most one suitable seat based on capabilities, repository scope and instructions. Required capability: "+required, goal, candidates, 1)
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case errors.Is(e, zone.ErrZoneReadDenied) || errors.Is(e, zone.ErrZoneWriteDownDenied):
			return nil, e
		case e != nil:
			a.Reason = "judge_failed"
		case len(r.IDs) == 0:
			a.Reason = "judge_empty"
		default:
			a.Selected = r.IDs[0]
			a.Path = "judge"
			a.Reason = "eligible_selection"
		}
	}
	return a, nil
}

func (s *Service) recommendCase(ctx context.Context, c *caseflow.Case, required string) (*caseflow.SeatRecommendation, error) {
	seats, err := s.caseSeats(ctx, c)
	if err != nil {
		return nil, err
	}
	goal := strings.TrimSpace(c.Goal + "\n" + c.Details)
	if required == "" {
		required = taskRequirement(goal)
	}
	if c.VerificationTarget != nil || c.RemoteHandoff != nil {
		required = readTask
	}
	if c.WorkspaceID == "" && s.HasWorkspaces() {
		clear(seats)
	}
	hint := extractRepoHintFromIssues([]delivery.Issue{{ExternalRef: c.ExternalRef}})
	return s.recommendedSeat(ctx, c.Zone, goal, required, hint, seats)
}

// Re-evaluation outside opening/admission is a routing decision, never work evidence.
func (s *Service) refreshRecommendation(ctx context.Context, c *caseflow.Case) (*caseflow.SeatRecommendation, error) {
	current, events, err := s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	if current == nil || len(events) == 0 || current.WorkspaceID != c.WorkspaceID || current.Zone != c.Zone || current.AssignedSeat != c.AssignedSeat || current.State != c.State {
		return nil, errors.New("case changed before recommendation")
	}
	a, err := s.recommendCase(ctx, current, caseRequirement(current))
	if err != nil || reflect.DeepEqual(current.SeatRecommendation, a) {
		return a, err
	}
	raw, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	err = s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, ledger.Event{
		Type: ledger.SeatRecommended, Zone: c.Zone, CaseID: c.ID, Actor: ledger.Actor{Kind: "system", ID: "routing"}, Data: raw,
	})
	return a, err
}

func caseRequirement(c *caseflow.Case) string {
	if c.SeatRecommendation != nil {
		return c.SeatRecommendation.Required
	}
	return ""
}
