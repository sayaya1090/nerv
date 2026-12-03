package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// UICommand represents a frontend guidance command emitted by an agent via
// the `nerv_ui_guide` MCP tool (inspired by the Agent Command Protocol).
type UICommand struct {
	Type        string `json:"type"`                  // navigate | highlight | attention | scroll | notify
	Path        string `json:"path,omitempty"`        // internal console path for navigate (e.g. /releases)
	Selector    string `json:"selector,omitempty"`    // canonical CSS selector
	TargetID    string `json:"target_id,omitempty"`   // domain ID (REL-42, CASE-18, etc.)
	Style       string `json:"style,omitempty"`       // coachmark | spotlight | pulse
	Message     string `json:"message,omitempty"`     // coachmark / spotlight / notify text
	Position    string `json:"position,omitempty"`    // top | bottom | left | right
	Level       string `json:"level,omitempty"`       // info | warning | error (for notify)
	Description string `json:"description,omitempty"` // human-readable step description
}

type uiCommandCollectorKey struct{}

type uiCommandCollector struct {
	mu   sync.Mutex
	cmds []UICommand
}

func (c *uiCommandCollector) add(cmds ...UICommand) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, cmd := range cmds {
		if len(c.cmds) >= 12 {
			break
		}
		c.cmds = append(c.cmds, cmd)
	}
}

func (c *uiCommandCollector) snapshot() []UICommand {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.cmds) == 0 {
		return nil
	}
	return slices.Clone(c.cmds)
}

func withUICommandCollector(ctx context.Context, col *uiCommandCollector) context.Context {
	return context.WithValue(ctx, uiCommandCollectorKey{}, col)
}

// handleSystemMCP dispatches NERV system specification, operational inspection,
// and safe release-update tools exposed on the per-worker `nerv` MCP server.
// It returns (result, handled, err).
func (s *Service) handleSystemMCP(ctx context.Context, st archetype.Seat, method string, args json.RawMessage) (any, bool, error) {
	switch method {
	case "nerv_system_guide":
		res, err := s.mcpSystemGuide(args)
		return res, true, err
	case "nerv_workspace_overview":
		res, err := s.mcpWorkspaceOverview(ctx, st)
		return res, true, err
	case "nerv_case_overview":
		res, err := s.mcpCaseOverview(ctx, st, args)
		return res, true, err
	case "nerv_release_overview":
		res, err := s.mcpReleaseOverview(ctx, st, args)
		return res, true, err
	case "nerv_release_update_plan":
		res, err := s.mcpReleaseUpdatePlan(ctx, st, args)
		return res, true, err
	case "nerv_release_update_milestone":
		res, err := s.mcpReleaseUpdateMilestone(ctx, st, args)
		return res, true, err
	case "nerv_ui_guide":
		res, err := s.mcpUIGuide(ctx, args)
		return res, true, err
	case "nerv_render_diagram":
		res, err := s.mcpRenderDiagram(ctx, args)
		return res, true, err
	default:
		return nil, false, nil
	}
}

func (s *Service) mcpSystemGuide(args json.RawMessage) (any, error) {
	var a struct {
		Topic string `json:"topic"`
	}
	if len(args) > 0 {
		_ = json.Unmarshal(args, &a)
	}
	topic := strings.ToLower(strings.TrimSpace(a.Topic))
	if topic == "" {
		topic = "all"
	}

	glossary := map[string]string{
		"노드 (Node)":               "NERV가 실행되는 인스턴스 단위입니다. 노드 관리자는 전체 노드 설정, 저장소, 커넥터, 사용자, 워크스페이스를 관리합니다.",
		"워크스페이스 (Workspace)":      "팀이 함께 일하고 사용자별 역할과 사용 가능한 저장소/에이전트 범위를 정하는 작업 공간입니다.",
		"프로젝트 (Project)":          "팀이 만드는 제품이나 서비스 단위입니다. 현재 백엔드 구현의 delivery.Project와 /api/projects는 배포 대상을 가리킵니다.",
		"저장소 (Repository)":        "NERV 인스턴스에 등록되어 케이스 작업과 릴리즈 후보 커밋 조회에 사용되는 Git 저장소입니다.",
		"커넥터 (Connector)":         "GitHub, GitLab, Jira, Confluence, CI 등 외부 서비스에 인증하고 통신하는 설정입니다.",
		"배포 대상 (Deployment target)": "출시할 대상 환경과 브랜치, 릴리즈 저장소, CI 검증 정책을 정의하는 프로필입니다.",
		"릴리즈 저장소 (Release repository)": "특정 릴리즈의 후보 커밋을 가져오는 대상 Git 저장소(target_repo_id)입니다.",
		"릴리즈 (Release) / 배포 (Deployment)": "릴리즈는 함께 내보낼 변경과 버전 및 검증 계획이며, 배포는 검증과 승인을 마친 버전을 대상 환경에 반영하는 절차입니다.",
		"보안 구역 (Secure) / 개방 구역 (Open)": "민감한 코드와 내부 운영 데이터는 보안 구역에 격리되며, 개방 구역 에이전트는 보안 구역 데이터를 읽을 수 없습니다.",
	}

	workflows := map[string]any{
		"cases": map[string]any{
			"summary": "케이스는 목표(goal)를 받아 단계별 계획을 수립하고 에이전트가 격리된 Git 워크트리에서 작업 및 검증을 수행하는 업무 단위입니다.",
			"stages":  []string{"케이스 생성 및 담당 에이전트 배정", "단계(Todo) 계획 수립 및 실행", "필요 시 동료 에이전트 핸드오프(request_work)", "사람 판단이 필요할 때 수신함 결정 카드 발행", "결과 제출 및 케이스 완료"},
		},
		"inbox": map[string]any{
			"summary": "수신함은 에이전트 질문, 원격 노드 핸드오프 승인, 릴리즈 배포 승인/예외(waive) 승인 등 운영자 결정이 필요한 카드를 모아 처리하는 화면입니다.",
		},
		"releases": map[string]any{
			"summary": "릴리즈는 배포 대상 선택 -> 후보 커밋과 포함할 케이스/이슈 확정 -> 변경별 테스트 계획 수립 -> CI 및 수동 검증 기록 -> 운영 승인 요청 -> 배포 확정 순서로 진행됩니다.",
			"blocking_rules": []string{
				"필수 검증 단계(milestone)가 모두 passed 또는 승인된 waived 상태여야 합니다.",
				"후보 커밋(candidate_sha)이 변경되거나 포함된 변경에 대응하는 검증이 누락되면 배포 준비가 차단됩니다.",
				"운영 배포 승인이 필요한 대상은 수신함에서 워크스페이스 관리자의 승인이 완료되어야 합니다.",
			},
		},
		"settings": map[string]any{
			"summary": "설정 화면에서는 노드 저장소([repos.*]), 커넥터 인증, 워크스페이스 구성 및 멤버 역할, OIDC/로컬 사용자, 원격 노드 페어링을 관리합니다.",
		},
	}

	mcpTools := []map[string]string{
		{"name": "nerv_system_guide", "purpose": "NERV 시스템 명세, 용어, 워크플로, 차단 규칙 조회"},
		{"name": "nerv_workspace_overview", "purpose": "현재 구역의 워크스페이스, 저장소, 커넥터, 배포 대상, 에이전트 목록 및 팀 R&R 조회"},
		{"name": "nerv_case_overview", "purpose": "케이스 목록/상세, 단계 진행 상황, 수신함 대기 결정 카드 조회"},
		{"name": "nerv_release_overview", "purpose": "릴리즈 목록/상세, 검증 단계, CI 결과, 배포 차단 사유(readiness/blockers) 조회"},
		{"name": "nerv_release_update_plan", "purpose": "릴리즈의 버전, 제목, 후보 커밋, 포함할 케이스/이슈 수정"},
		{"name": "nerv_release_update_milestone", "purpose": "릴리즈 검증 단계의 상태(pending/running/passed/failed)와 증거 기록"},
		{"name": "nerv_ui_guide", "purpose": "콘솔 화면 이동(navigate), 스크롤(scroll), 펄스 강조(highlight), 코치마크/스포트라이트 안내(attention), 알림(notify) 실행"},
		{"name": "nerv_render_diagram", "purpose": "채팅창에 Mermaid SVG 다이어그램 직접 렌더링 (클릭 시 확대 및 줌 가능)"},
	}

	screens := map[string]string{
		"/inbox":    "수신함 (DECISIONS): 승인 대기 결정 카드, 원격 핸드오프 승인, 릴리즈 배포/예외 승인 처리",
		"/cases":    "케이스 (CASES): 업무 케이스 생성/목록/칸반 및 상세(/cases/<CASE-ID>)에서 단계, 실행 계획, 산출물 확인",
		"/seats":    "담당 에이전트 (AGENTS): 에이전트 생성/삭제, 역할(R&R), 모델/엔드포인트, 업무 기록 정리(Dream), 원격 노드 확인",
		"/releases": "릴리즈 (RELEASES): 릴리즈 보드(#rel-tab-board)와 배포 대상 관리(#rel-tab-projects), 테스트 계획 제안 및 검증/배포 승인",
		"/agents":   "런타임 (RUNTIMES): 실행 중인 에이전트 프로세스 및 실시간 작업 상태 모니터링",
		"/hub":      "산출물/이슈 허브 (ARTIFACTS): 외부 커넥터 동기화 이슈, 문서 반출 및 공개 관리",
		"/cost":     "사용량/비용 (TELEMETRY): 에이전트/모델별 토큰 사용량 및 비용 통계",
		"/settings": "설정 및 진단 (SETTINGS): 화면 표시 -> 워크스페이스 구성 -> 사용자 및 로그인 -> 환경 진단(Doctor) -> 런타임 설정(저장소, 커넥터, 엔드포인트)",
	}

	canonicalSelectors := map[string]string{
		"워크스페이스 선택기 (좌상단)":           "#active-workspace",
		"보안 구역 선택기 (우상단)":            "#zone",
		"좌측 내비게이션 레일":                "#railNav",
		"설정 및 진단 메뉴 (좌하단)":           "#open-settings",
		"새로고침 버튼":                    "#refresh",
		"설정 > 워크스페이스 구성 폼":           "#workspace-form (경로: /settings)",
		"설정 > 워크스페이스 포함 저장소":         "#workspace-repos (경로: /settings)",
		"설정 > 워크스페이스 포함 에이전트":        "#workspace-seats (경로: /settings)",
		"설정 > 사용자 추가/편집 폼":           "#user-form (경로: /settings)",
		"설정 > 등록된 사용자 목록":            "#user-list (경로: /settings)",
		"설정 > OIDC 외부 로그인 설정":        "#oidc-panel (경로: /settings)",
		"설정 > 환경 진단(Doctor) 실행":       "#run-doctor-btn (경로: /settings)",
		"설정 > NERV 저장소 추가 버튼":        "#add-repo-btn (경로: /settings)",
		"설정 > 외부 커넥터 추가":             "#add-int-provider (경로: /settings)",
		"설정 > 런타임 설정 저장 버튼":          "#save-settings-btn (경로: /settings)",
		"릴리즈 > 릴리즈 보드 탭":             "#rel-tab-board (경로: /releases)",
		"릴리즈 > 배포 대상 관리 탭":           "#rel-tab-projects (경로: /releases)",
		"릴리즈 > 새 릴리즈 배포 대상 선택":       "#new-rel-project (경로: /releases)",
		"릴리즈 > 릴리즈 등록/수정 버튼":         "#submit-new-release (경로: /releases)",
		"특정 릴리즈/케이스/이슈/핸드오프 카드":      "target_id=\"<REL-ID|CASE-ID|ISS-ID>\" 사용 권장 (필요 시 navigate 먼저 호출)",
	}

	switch topic {
	case "glossary":
		return map[string]any{"topic": "glossary", "glossary": glossary}, nil
	case "releases":
		return map[string]any{"topic": "releases", "workflow": workflows["releases"], "screens": screens, "tools": mcpTools, "canonical_selectors": canonicalSelectors}, nil
	case "cases":
		return map[string]any{"topic": "cases", "workflow": workflows["cases"], "inbox": workflows["inbox"], "screens": screens, "tools": mcpTools, "canonical_selectors": canonicalSelectors}, nil
	case "settings":
		return map[string]any{"topic": "settings", "workflow": workflows["settings"], "screens": screens, "glossary": glossary, "canonical_selectors": canonicalSelectors}, nil
	default:
		return map[string]any{
			"system":              "NERV Operations Console & Multi-Agent Orchestrator",
			"zone_note":           "모든 조회/변경은 현재 에이전트의 보안 구역(zone)과 권한 범위 안에서 실행됩니다. 반드시 아래 screens와 canonical_selectors에 명시된 실제 경로와 선택자만 사용하세요.",
			"screens":             screens,
			"glossary":            glossary,
			"workflows":           workflows,
			"mcp_tools":           mcpTools,
			"canonical_selectors": canonicalSelectors,
		}, nil
	}
}

func (s *Service) mcpWorkspaceOverview(ctx context.Context, st archetype.Seat) (any, error) {
	z := st.Zone
	seatsMap, err := s.ListSeats(ctx, z)
	if err != nil {
		return nil, err
	}
	type seatSummary struct {
		SeatID         string `json:"seat_id"`
		ArchetypeID    string `json:"archetype_id,omitempty"`
		Zone           string `json:"zone"`
		Delegate       string `json:"delegate,omitempty"`
		Model          string `json:"model,omitempty"`
		RepoID         string `json:"repo_id,omitempty"`
		Responsibility string `json:"responsibility,omitempty"`
	}
	seats := make([]seatSummary, 0, len(seatsMap))
	for _, seat := range seatsMap {
		seats = append(seats, seatSummary{
			SeatID:         seat.SeatID,
			ArchetypeID:    string(seat.ArchetypeID),
			Zone:           string(seat.Zone),
			Delegate:       seat.Delegate,
			Model:          seat.Model,
			RepoID:         seat.RepoID,
			Responsibility: seat.Responsibility,
		})
	}
	slices.SortFunc(seats, func(a, b seatSummary) int { return strings.Compare(a.SeatID, b.SeatID) })

	projects := s.ListProjects(z)
	type targetSummary struct {
		ProjectID     string `json:"project_id"`
		Name          string `json:"name"`
		WorkspaceID   string `json:"workspace_id,omitempty"`
		TargetRepoID  string `json:"target_repo_id,omitempty"`
		DefaultBranch string `json:"default_branch,omitempty"`
		Environment   string `json:"default_environment,omitempty"`
		Description   string `json:"description,omitempty"`
		DefaultSeat   string `json:"default_planner_seat,omitempty"`
		CIConnector   string `json:"ci_connector,omitempty"`
	}
	targets := make([]targetSummary, 0, len(projects))
	for _, p := range projects {
		targets = append(targets, targetSummary{
			ProjectID:     p.ProjectID,
			Name:          p.Name,
			WorkspaceID:   p.WorkspaceID,
			TargetRepoID:  p.RepoID,
			DefaultBranch: p.DefaultBranch,
			Environment:   string(p.DefaultEnvironment),
			Description:   p.Description,
			DefaultSeat:   p.DefaultPlannerSeat,
			CIConnector:   p.CIConnector,
		})
	}

	connectorsRaw, _ := s.ListConnectors(z)
	type connectorSummary struct {
		Name        string `json:"name"`
		Provider    string `json:"provider"`
		Target      string `json:"target,omitempty"`
		CIStatus    bool   `json:"ci_status,omitempty"`
		CanDispatch bool   `json:"can_dispatch,omitempty"`
	}
	connectors := make([]connectorSummary, 0, len(connectorsRaw))
	for _, c := range connectorsRaw {
		connectors = append(connectors, connectorSummary{
			Name:        c.Name,
			Provider:    c.Provider,
			Target:      c.Target,
			CIStatus:    c.CIStatus,
			CanDispatch: c.CanDispatch,
		})
	}

	roles, _ := s.TeamRoles(z)
	workspaces := s.Workspaces()
	repos := s.ConfiguredRepoIDs(z)

	return map[string]any{
		"zone":               string(z),
		"current_seat_id":    st.SeatID,
		"deployment_tier":    s.DeploymentTier(),
		"workspaces":         workspaces,
		"repositories":       repos,
		"connectors":         connectors,
		"deployment_targets": targets,
		"seats":              seats,
		"team_roles":         roles,
	}, nil
}

func (s *Service) mcpCaseOverview(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	var a struct {
		CaseID string `json:"case_id"`
		Query  string `json:"query"`
	}
	if len(args) > 0 {
		_ = json.Unmarshal(args, &a)
	}
	z := st.Zone
	caseID := strings.TrimSpace(a.CaseID)
	if caseID != "" {
		c, err := s.LoadCase(ctx, caseID)
		if err != nil {
			return nil, err
		}
		if z == zone.Open && c.Zone != zone.Open {
			return nil, zone.ErrZoneWriteDownDenied
		}
		steps := s.ListCaseSteps(c.ID, z, c.Zone)
		outputs, _ := s.ListCaseAgentOutputs(ctx, c.ID, z)
		if len(outputs) > 10 {
			outputs = outputs[len(outputs)-10:]
		}
		var pending []caseflow.DecisionItem
		for _, d := range c.Decisions {
			pending = append(pending, d)
		}
		return map[string]any{
			"case_id":           c.ID,
			"workspace_id":      c.WorkspaceID,
			"zone":              string(c.Zone),
			"goal":              c.Goal,
			"details":           c.Details,
			"assigned_seat":     c.AssignedSeat,
			"state":             c.State,
			"interrupted":       c.Interrupted,
			"aborted":           c.Aborted,
			"pending_decisions": pending,
			"steps":             steps,
			"recent_outputs":    outputs,
		}, nil
	}

	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(a.Query))
	type caseSummary struct {
		CaseID           string                  `json:"case_id"`
		WorkspaceID      string                  `json:"workspace_id,omitempty"`
		Zone             string                  `json:"zone"`
		Goal             string                  `json:"goal"`
		AssignedSeat     string                  `json:"assigned_seat,omitempty"`
		State            caseflow.HillState      `json:"state"`
		Interrupted      bool                    `json:"interrupted,omitempty"`
		PendingDecisions []caseflow.DecisionItem `json:"pending_decisions,omitempty"`
	}
	var out []caseSummary
	for _, id := range ids {
		c, loadErr := s.LoadCase(ctx, id)
		if loadErr != nil {
			continue
		}
		if z == zone.Open && c.Zone != zone.Open {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(c.ID+" "+c.Goal), q) {
			continue
		}
		var pending []caseflow.DecisionItem
		for _, d := range c.Decisions {
			pending = append(pending, d)
		}
		out = append(out, caseSummary{
			CaseID:           c.ID,
			WorkspaceID:      c.WorkspaceID,
			Zone:             string(c.Zone),
			Goal:             c.Goal,
			AssignedSeat:     c.AssignedSeat,
			State:            c.State,
			Interrupted:      c.Interrupted,
			PendingDecisions: pending,
		})
		if len(out) >= 40 {
			break
		}
	}
	return map[string]any{
		"zone":  string(z),
		"count": len(out),
		"cases": out,
	}, nil
}

func (s *Service) mcpReleaseOverview(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	var a struct {
		ReleaseID string `json:"release_id"`
	}
	if len(args) > 0 {
		_ = json.Unmarshal(args, &a)
	}
	z := st.Zone
	rels, err := s.ListReleases(ctx, z)
	if err != nil {
		return nil, err
	}
	issues, _ := s.ListIssues(ctx, z)
	resolved := map[string]delivery.VerifiedDecision{}
	if snap, snapErr := s.loadConsistentDeliverySnapshot(ctx); snapErr == nil {
		resolved = snap.resolved
	}

	relID := strings.TrimSpace(a.ReleaseID)
	if relID != "" {
		rel, ok := rels[relID]
		if !ok {
			return nil, fmt.Errorf("release %q not found", relID)
		}
		readiness := rel.CheckReadiness(issues, resolved)
		var target *delivery.Project
		if p, found := s.GetProject(rel.ProjectID, z); found {
			target = &p
		}
		return map[string]any{
			"release":           rel,
			"deployment_target": target,
			"readiness":         readiness,
		}, nil
	}

	type releaseSummary struct {
		ReleaseID      string                `json:"release_id"`
		ProjectID      string                `json:"project_id"`
		Version        string                `json:"version"`
		Title          string                `json:"title,omitempty"`
		State          delivery.ReleaseState `json:"state"`
		CandidateSHA   string                `json:"candidate_sha,omitempty"`
		IncludedCases  []string              `json:"included_cases,omitempty"`
		IncludedIssues []string              `json:"included_issues,omitempty"`
		Ready          bool                  `json:"ready"`
		Blockers       []string              `json:"blockers,omitempty"`
	}
	list := make([]releaseSummary, 0, len(rels))
	for _, rel := range rels {
		rep := rel.CheckReadiness(issues, resolved)
		list = append(list, releaseSummary{
			ReleaseID:      rel.ReleaseID,
			ProjectID:      rel.ProjectID,
			Version:        rel.Version,
			Title:          rel.Title,
			State:          rel.State,
			CandidateSHA:   rel.Deployment.CandidateSHA,
			IncludedCases:  rel.IncludedCases,
			IncludedIssues: rel.IncludedIssue,
			Ready:          rep.Ready,
			Blockers:       rep.Blockers,
		})
	}
	slices.SortFunc(list, func(a, b releaseSummary) int { return strings.Compare(a.ReleaseID, b.ReleaseID) })
	return map[string]any{
		"zone":               string(z),
		"deployment_targets": s.ListProjects(z),
		"releases":           list,
	}, nil
}

func (s *Service) mcpReleaseUpdatePlan(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	if st.Zone != zone.Secure {
		return nil, zone.ErrZoneWriteDownDenied
	}
	var a struct {
		ReleaseID      string   `json:"release_id"`
		Version        *string  `json:"version"`
		Title          *string  `json:"title"`
		CandidateSHA   *string  `json:"candidate_sha"`
		RollbackRef    *string  `json:"rollback_ref"`
		IncludedCases  []string `json:"included_cases"`
		HasCases       bool     `json:"has_cases"`
		IncludedIssues []string `json:"included_issues"`
		HasIssues      bool     `json:"has_issues"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	if strings.TrimSpace(a.ReleaseID) == "" {
		return nil, errors.New("release_id is required")
	}
	patch := ReleasePlanPatch{
		Version:        a.Version,
		Title:          a.Title,
		CandidateSHA:   a.CandidateSHA,
		RollbackRef:    a.RollbackRef,
		IncludedCases:  a.IncludedCases,
		HasCases:       a.HasCases || a.IncludedCases != nil,
		IncludedIssues: a.IncludedIssues,
		HasIssues:      a.HasIssues || a.IncludedIssues != nil,
	}
	updated, err := s.UpdateReleasePlan(ctx, a.ReleaseID, patch)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"updated":    true,
		"release_id": updated.ReleaseID,
		"version":    updated.Version,
		"state":      updated.State,
		"release":    updated,
	}, nil
}

func (s *Service) mcpReleaseUpdateMilestone(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	if st.Zone != zone.Secure {
		return nil, zone.ErrZoneWriteDownDenied
	}
	var a struct {
		ReleaseID    string                  `json:"release_id"`
		MilestoneID  string                  `json:"milestone_id"`
		Status       string                  `json:"status"`
		ArtifactURI  string                  `json:"artifact_uri"`
		EvidenceName string                  `json:"evidence_name"`
		EvidenceVal  string                  `json:"evidence_value"`
		EvidenceURL  string                  `json:"evidence_url"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	if strings.TrimSpace(a.ReleaseID) == "" || strings.TrimSpace(a.MilestoneID) == "" {
		return nil, errors.New("release_id and milestone_id are required")
	}
	status := delivery.MilestoneStatus(strings.TrimSpace(a.Status))
	if status == delivery.MilestoneWaived {
		return nil, errors.New("waived status requires operator approval in inbox")
	}
	var evs []delivery.TestEvidence
	if strings.TrimSpace(a.EvidenceName) != "" && strings.TrimSpace(a.EvidenceVal) != "" {
		evs = append(evs, delivery.TestEvidence{
			Name:  strings.TrimSpace(a.EvidenceName),
			Value: strings.TrimSpace(a.EvidenceVal),
			URL:   strings.TrimSpace(a.EvidenceURL),
		})
	}
	updated, _, err := s.UpdateReleaseMilestone(ctx, a.ReleaseID, a.MilestoneID, status, a.ArtifactURI, "", "agent:"+st.SeatID, evs...)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"updated":      true,
		"release_id":   updated.ReleaseID,
		"milestone_id": a.MilestoneID,
		"status":       status,
		"release":      updated,
	}, nil
}

func (s *Service) mcpUIGuide(ctx context.Context, args json.RawMessage) (any, error) {
	var a struct {
		Commands []UICommand `json:"commands"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid ui guide arguments: %w", err)
	}
	if len(a.Commands) == 0 {
		return nil, errors.New("commands array must not be empty")
	}
	var accepted []UICommand
	for _, raw := range a.Commands {
		cmd := UICommand{
			Type:        strings.ToLower(strings.TrimSpace(raw.Type)),
			Path:        strings.TrimSpace(raw.Path),
			Selector:    strings.TrimSpace(raw.Selector),
			TargetID:    strings.TrimSpace(raw.TargetID),
			Style:       strings.ToLower(strings.TrimSpace(raw.Style)),
			Message:     strings.TrimSpace(raw.Message),
			Position:    strings.ToLower(strings.TrimSpace(raw.Position)),
			Level:       strings.ToLower(strings.TrimSpace(raw.Level)),
			Description: strings.TrimSpace(raw.Description),
		}
		switch cmd.Type {
		case "navigate":
			if !strings.HasPrefix(cmd.Path, "/") || strings.Contains(cmd.Path, "..") || strings.Contains(cmd.Path, "://") {
				return nil, fmt.Errorf("invalid navigate path %q", cmd.Path)
			}
		case "highlight", "scroll":
			if cmd.Selector == "" && cmd.TargetID == "" {
				return nil, fmt.Errorf("%s requires selector or target_id", cmd.Type)
			}
		case "attention":
			if cmd.Selector == "" && cmd.TargetID == "" {
				return nil, errors.New("attention requires selector or target_id")
			}
			if cmd.Style == "" {
				cmd.Style = "coachmark"
			}
		case "notify":
			if cmd.Message == "" {
				return nil, errors.New("notify requires message")
			}
			if cmd.Level == "" {
				cmd.Level = "info"
			}
		default:
			return nil, fmt.Errorf("unsupported ui command type %q", cmd.Type)
		}
		accepted = append(accepted, cmd)
	}
	if col, ok := ctx.Value(uiCommandCollectorKey{}).(*uiCommandCollector); ok && col != nil {
		col.add(accepted...)
	}
	return map[string]any{
		"queued":   len(accepted),
		"commands": accepted,
	}, nil
}

func (s *Service) mcpRenderDiagram(ctx context.Context, args json.RawMessage) (any, error) {
	var a struct {
		Title   string `json:"title"`
		Mermaid string `json:"mermaid"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid diagram arguments: %w", err)
	}
	src := strings.TrimSpace(a.Mermaid)
	src = strings.TrimPrefix(src, "```mermaid")
	src = strings.TrimPrefix(src, "```")
	src = strings.TrimSuffix(src, "```")
	src = strings.TrimSpace(src)
	if src == "" {
		return nil, errors.New("mermaid source is required")
	}
	if len(src) > 32768 {
		return nil, errors.New("mermaid source exceeds 32 KiB limit")
	}
	cmd := UICommand{
		Type:        "diagram",
		Description: strings.TrimSpace(a.Title),
		Message:     src,
	}
	if col, ok := ctx.Value(uiCommandCollectorKey{}).(*uiCommandCollector); ok && col != nil {
		col.add(cmd)
	}
	return map[string]any{
		"rendered": true,
		"title":    cmd.Description,
	}, nil
}
