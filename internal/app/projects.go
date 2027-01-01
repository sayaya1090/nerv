package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	ErrProjectNotFound = errors.New("project not found")
	ErrProjectInUse    = errors.New("project is referenced by an active release")
)

// ProjectValidationCheck reports one preflight check for a release Project.
type ProjectValidationCheck struct {
	Name    string `json:"name"`
	Status  string `json:"status"` // "ok" | "warn" | "error"
	Message string `json:"message"`
}

// ProjectValidationReport summarizes preflight readiness for a release Project.
type ProjectValidationReport struct {
	ProjectID string                   `json:"project_id"`
	OK        bool                     `json:"ok"`
	Checks    []ProjectValidationCheck `json:"checks"`
}

// WithProjects registers operator-configured release automation Projects (`[projects.<id>]` in nerv.toml).
func (s *Service) WithProjects(projects map[string]delivery.Project) *Service {
	next := make(map[string]delivery.Project, len(projects))
	for k, p := range projects {
		if strings.TrimSpace(p.ProjectID) == "" {
			p.ProjectID = strings.TrimSpace(k)
		}
		norm := delivery.NormalizeProject(p)
		if norm.ProjectID != "" {
			next[norm.ProjectID] = norm
		}
	}
	s.cfgMu.Lock()
	s.projects = next
	s.connectorRevision++
	s.cfgMu.Unlock()
	return s
}

// ListProjects returns registered Projects visible to readerZone in deterministic project_id order.
func (s *Service) ListProjects(readerZone zone.Zone) []delivery.Project {
	s.cfgMu.RLock()
	out := make([]delivery.Project, 0, len(s.projects))
	for _, p := range s.projects {
		if readerZone == zone.Open && p.Zone != zone.Open {
			continue
		}
		p.VerificationRunners = slices.Clone(p.VerificationRunners)
		out = append(out, p)
	}
	s.cfgMu.RUnlock()
	slices.SortFunc(out, func(a, b delivery.Project) int {
		return strings.Compare(a.ProjectID, b.ProjectID)
	})
	return out
}

// GetProject returns a single Project visible to readerZone.
func (s *Service) GetProject(projectID string, readerZone zone.Zone) (delivery.Project, bool) {
	id := strings.TrimSpace(projectID)
	if id == "" {
		return delivery.Project{}, false
	}
	s.cfgMu.RLock()
	p, ok := s.projects[id]
	s.cfgMu.RUnlock()
	if !ok {
		return delivery.Project{}, false
	}
	if readerZone == zone.Open && p.Zone != zone.Open {
		return delivery.Project{}, false
	}
	p.VerificationRunners = slices.Clone(p.VerificationRunners)
	return p, true
}

// UpsertProject validates and registers/updates a release Project in memory.
func (s *Service) UpsertProject(ctx context.Context, p delivery.Project) (delivery.Project, error) {
	p = delivery.NormalizeProject(p)
	if p.WorkspaceID != "" {
		ws, ok := s.Workspace(p.WorkspaceID)
		if !ok || !slices.Contains(ws.Repositories, p.RepoID) {
			return delivery.Project{}, errors.New("deployment target repository outside workspace")
		}
		if p.DefaultPlannerSeat != "" && !slices.Contains(ws.Seats, p.DefaultPlannerSeat) {
			return delivery.Project{}, errors.New("planner outside workspace")
		}
	}
	if err := delivery.ValidateProject(p); err != nil {
		return delivery.Project{}, err
	}
	if err := s.checkZoneAllowedByTier(p.Zone); err != nil {
		return delivery.Project{}, err
	}
	validateOwner := s.verificationOwnerValidator(ctx, p.Zone, p.WorkspaceID)
	for _, m := range p.Milestones {
		if err := validateOwner(m.Mode, m.MilestoneID, m.OwnerSeat); err != nil {
			return delivery.Project{}, err
		}
	}
	s.cfgMu.Lock()
	if s.projects == nil {
		s.projects = make(map[string]delivery.Project)
	}
	if len(p.UpstreamTargets) > 0 {
		cleanUps := make([]string, 0, len(p.UpstreamTargets))
		seenUp := map[string]bool{}
		for _, raw := range p.UpstreamTargets {
			up := strings.TrimSpace(raw)
			if up == "" || seenUp[up] {
				continue
			}
			if up == p.ProjectID {
				s.cfgMu.Unlock()
				return delivery.Project{}, errors.New("upstream_targets cannot reference the deployment target itself")
			}
			targetProj, exists := s.projects[up]
			if !exists {
				s.cfgMu.Unlock()
				return delivery.Project{}, fmt.Errorf("upstream deployment target %q not found", up)
			}
			if p.WorkspaceID != "" && targetProj.WorkspaceID != p.WorkspaceID {
				s.cfgMu.Unlock()
				return delivery.Project{}, fmt.Errorf("upstream deployment target %q belongs to another workspace", up)
			}
			seenUp[up] = true
			cleanUps = append(cleanUps, up)
		}
		p.UpstreamTargets = cleanUps
		// Detect dependency cycles across upstream_targets.
		var hasCycle func(cur string, visited map[string]bool) bool
		hasCycle = func(cur string, visited map[string]bool) bool {
			if cur == p.ProjectID {
				return true
			}
			if visited[cur] {
				return false
			}
			visited[cur] = true
			if proj, ok := s.projects[cur]; ok {
				for _, nxt := range proj.UpstreamTargets {
					if hasCycle(nxt, visited) {
						return true
					}
				}
			}
			return false
		}
		for _, up := range p.UpstreamTargets {
			if hasCycle(up, map[string]bool{}) {
				s.cfgMu.Unlock()
				return delivery.Project{}, fmt.Errorf("cyclic upstream_targets detected via %q", up)
			}
		}
	}
	if err := s.checkStageLocked(p); err != nil {
		s.cfgMu.Unlock()
		return delivery.Project{}, err
	}
	s.projects[p.ProjectID] = p
	s.connectorRevision++
	p.VerificationRunners = slices.Clone(p.VerificationRunners)
	s.cfgMu.Unlock()
	return p, nil
}

// DeleteProject removes a Project if no unfinalized Release currently references it.
func (s *Service) DeleteProject(ctx context.Context, projectID string) error {
	id := strings.TrimSpace(projectID)
	if id == "" {
		return ErrProjectNotFound
	}
	s.cfgMu.RLock()
	project, exists := s.projects[id]
	s.cfgMu.RUnlock()
	if !exists {
		return ErrProjectNotFound
	}
	if !s.permits(project.Zone, project.WorkspaceID, port.StageExecution) {
		return ErrCapabilityDenied
	}
	if s.store != nil {
		rels, err := s.ListReleases(ctx, zone.Secure)
		if err != nil {
			return err
		}
		for _, rel := range rels {
			if rel.ProjectID == id && (rel.State.CanUpdateMilestones() || rel.State == delivery.ReleaseDeploying || rel.State == delivery.ReleaseRollingBack || rel.State == delivery.ReleaseRollbackFailed) {
				return fmt.Errorf("%w: %s (%s)", ErrProjectInUse, rel.ReleaseID, rel.State)
			}
		}
	}
	s.cfgMu.Lock()
	delete(s.projects, id)
	s.connectorRevision++
	s.cfgMu.Unlock()
	return nil
}

// ValidateProject runs preflight checks on a Project's repository, connectors, planner seat, and milestone file.
func (s *Service) ValidateProject(ctx context.Context, projectID string) (ProjectValidationReport, error) {
	p, ok := s.GetProject(projectID, zone.Secure)
	if !ok {
		return ProjectValidationReport{}, ErrProjectNotFound
	}
	if !s.permits(p.Zone, p.WorkspaceID, port.StageExecution, port.RepositoryAccess) || (p.CIConnector != "" || p.GitOpsConnector != "" || p.CanaryConnector != "") && !s.permits(p.Zone, p.WorkspaceID, port.ConnectorAccess) {
		return ProjectValidationReport{}, ErrCapabilityDenied
	}
	rep := ProjectValidationReport{ProjectID: p.ProjectID, OK: true}
	addCheck := func(name, status, msg string) {
		if status == "error" {
			rep.OK = false
		}
		rep.Checks = append(rep.Checks, ProjectValidationCheck{Name: name, Status: status, Message: msg})
	}

	// 1. Repository binding
	s.cfgMu.RLock()
	repoPath := strings.TrimSpace(s.repos[p.RepoID])
	conns := make(map[string]port.ExternalConnector, len(s.connectors))
	for k, v := range s.connectors {
		conns[k] = v
	}
	s.cfgMu.RUnlock()

	if repoPath == "" {
		addCheck("repository", "error", fmt.Sprintf("저장소 %q가 nerv.toml [repos]에 등록되어 있지 않습니다", p.RepoID))
	} else if info, err := os.Stat(repoPath); err != nil || !info.IsDir() {
		addCheck("repository", "error", fmt.Sprintf("저장소 경로(%s)에 접근할 수 없습니다", repoPath))
	} else {
		branch := p.DefaultBranch
		if branch == "" {
			branch = s.ResolveDefaultBranchForRepo(p.RepoID)
		}
		addCheck("repository", "ok", fmt.Sprintf("저장소 %s 연결 확인 (기준 브랜치: %s)", p.RepoID, branch))
	}

	// 2. CI connector
	if p.CIConnector != "" {
		conn, exists := conns[p.CIConnector]
		if !exists {
			addCheck("ci_connector", "error", fmt.Sprintf("CI 커넥터 %q가 등록되어 있지 않습니다", p.CIConnector))
		} else if _, isCI := conn.(port.CIStatusProvider); !isCI {
			addCheck("ci_connector", "error", fmt.Sprintf("커넥터 %q(%s)는 CI 상태 조회를 지원하지 않습니다", p.CIConnector, conn.Provider()))
		} else {
			addCheck("ci_connector", "ok", fmt.Sprintf("CI 커넥터 %s (%s) 연결됨", p.CIConnector, conn.Provider()))
		}
	} else if p.MilestoneSource != delivery.MilestoneSourceManual {
		addCheck("ci_connector", "warn", "자동 마일스톤 검증을 사용하려면 CI 커넥터를 지정하는 것이 권장됩니다")
	}

	// 3. GitOps connector
	if p.GitOpsConnector != "" {
		conn, exists := conns[p.GitOpsConnector]
		if !exists {
			addCheck("gitops_connector", "error", fmt.Sprintf("GitOps 커넥터 %q가 등록되어 있지 않습니다", p.GitOpsConnector))
		} else if _, ok := conn.(port.GitOpsStatusProvider); !ok || conn.Zone() != p.Zone {
			addCheck("gitops_connector", "error", "배포 대상 구역에서 GitOps 상태를 조회할 수 없습니다")
		} else if p.DeploymentMode == "sync" {
			_, dispatch := conn.(port.GitOpsDispatcher)
			writer, ok := conn.(outboundPolicyInspector)
			if !dispatch || !ok || !writer.AllowsPublicPush() {
				addCheck("gitops_connector", "error", "자동 배포에는 쓰기가 허용된 GitOps 커넥터가 필요합니다")
			} else if err := s.enforceConnectorOutboundReadPolicy(conn, p.Zone); err != nil {
				addCheck("gitops_connector", "error", err.Error())
			} else {
				addCheck("gitops_connector", "ok", fmt.Sprintf("%s · %s", p.GitOpsConnector, p.GitOpsApp))
			}
		} else {
			addCheck("gitops_connector", "ok", fmt.Sprintf("GitOps 커넥터 %s (%s) 연결됨", p.GitOpsConnector, conn.Provider()))
		}
	}

	// 4. Canary connector
	if p.CanaryConnector != "" {
		conn, exists := conns[p.CanaryConnector]
		if !exists {
			addCheck("canary_connector", "error", fmt.Sprintf("카나리 커넥터 %q가 등록되어 있지 않습니다", p.CanaryConnector))
		} else {
			addCheck("canary_connector", "ok", fmt.Sprintf("카나리 커넥터 %s (%s) 연결됨", p.CanaryConnector, conn.Provider()))
		}
	}

	validateOwner := s.verificationOwnerValidator(ctx, p.Zone, p.WorkspaceID)
	for _, m := range p.Milestones {
		if err := validateOwner(m.Mode, m.MilestoneID, m.OwnerSeat); err != nil {
			addCheck("owner_seat", "error", err.Error())
		}
	}
	// 5. Default planner seat
	if p.DefaultPlannerSeat != "" {
		seats, err := s.ListSeats(ctx, zone.Secure)
		if err != nil {
			addCheck("planner_seat", "warn", "에이전트 좌석 목록을 확인할 수 없습니다")
		} else if _, exists := seats[p.DefaultPlannerSeat]; !exists {
			addCheck("planner_seat", "error", fmt.Sprintf("기본 담당 에이전트 %q가 등록되어 있지 않습니다", p.DefaultPlannerSeat))
		} else {
			addCheck("planner_seat", "ok", fmt.Sprintf("기본 담당 에이전트 %s 연결됨", p.DefaultPlannerSeat))
		}
	}

	// 6. Milestone source / repo file
	switch p.MilestoneSource {
	case delivery.MilestoneSourceRepoFile, delivery.MilestoneSourceRepoFileWithFallback:
		relFile := p.RepoMilestoneFile
		if relFile == "" {
			relFile = ".nerv/release-milestones.toml"
		}
		if repoPath != "" {
			full := filepath.Join(repoPath, filepath.FromSlash(relFile))
			if _, err := os.Stat(full); err == nil {
				addCheck("milestone_file", "ok", fmt.Sprintf("저장소 설정 파일 확인됨: %s", relFile))
			} else if p.MilestoneSource == delivery.MilestoneSourceRepoFile {
				addCheck("milestone_file", "error", fmt.Sprintf("저장소 설정 파일(%s)이 없습니다", relFile))
			} else {
				addCheck("milestone_file", "warn", fmt.Sprintf("저장소에 %s 없음 — 프로젝트 기본 마일스톤(%d건)으로 폴백됩니다", relFile, len(p.Milestones)))
			}
		}
	case delivery.MilestoneSourceProjectConfig:
		if len(p.Milestones) == 0 {
			addCheck("milestones", "warn", "프로젝트 설정 모드이지만 등록된 마일스톤이 없습니다")
		} else {
			addCheck("milestones", "ok", fmt.Sprintf("프로젝트 기본 마일스톤 %d건 구성됨", len(p.Milestones)))
		}
	default:
		addCheck("milestones", "ok", "수동 마일스톤 모드로 구성됨")
	}

	return rep, nil
}

// ResolveReleaseDefaultsFromProject populates unset fields on rel from the registered Project profile.
func (s *Service) ResolveReleaseDefaultsFromProject(ctx context.Context, projectID string, rel *delivery.Release, freezeDate, relDate string) error {
	pid := strings.TrimSpace(projectID)
	if pid == "" || rel == nil {
		return nil
	}
	p, ok := s.GetProject(pid, zone.Secure)
	if !ok {
		return fmt.Errorf("%w: %s", ErrProjectNotFound, pid)
	}
	if rel.Zone != "" && rel.Zone != p.Zone {
		return errors.New("release and deployment target zones differ")
	}
	if rel.WorkspaceID != "" && rel.WorkspaceID != p.WorkspaceID {
		return errors.New("release and deployment target workspaces differ")
	}
	rel.WorkspaceID = p.WorkspaceID
	var policyErr error
	p, policyErr = s.candidateTestPolicy(ctx, p, rel.Deployment.CandidateSHA)
	if policyErr != nil {
		return policyErr
	}
	if err := delivery.ValidateProject(p); err != nil {
		return err
	}
	if rel.ProjectID != "" && rel.ProjectID != p.ProjectID {
		rel.TargetIDs = nil
	}
	rel.ProjectID = p.ProjectID
	rel.Deployment.Mode = p.DeploymentMode
	if p.DeploymentMode == "sync" {
		if rel.Deployment.Environment != "" && rel.Deployment.Environment != p.DefaultEnvironment {
			return errors.New("release environment does not match the configured sync target")
		}
		rel.Deployment.GitOpsConnector, rel.Deployment.GitOpsApp = p.GitOpsConnector, p.GitOpsApp
	}
	if strings.TrimSpace(rel.TargetRepoID) == "" {
		rel.TargetRepoID = p.RepoID
	}
	if rel.Zone == "" {
		rel.Zone = p.Zone
	}
	if rel.Deployment.Environment == "" {
		rel.Deployment.Environment = p.DefaultEnvironment
	}
	if rel.Deployment.Strategy == "" {
		rel.Deployment.Strategy = p.DefaultStrategy
	}
	if strings.TrimSpace(rel.Deployment.Connector) == "" && p.CIConnector != "" {
		rel.Deployment.Connector = p.CIConnector
	}
	if strings.TrimSpace(rel.Deployment.GitOpsConnector) == "" && p.GitOpsConnector != "" {
		rel.Deployment.GitOpsConnector = p.GitOpsConnector
	}
	if strings.TrimSpace(rel.Deployment.GitOpsApp) == "" && p.GitOpsApp != "" {
		rel.Deployment.GitOpsApp = p.GitOpsApp
	}
	if strings.TrimSpace(rel.Deployment.CanaryConnector) == "" && p.CanaryConnector != "" {
		rel.Deployment.CanaryConnector = p.CanaryConnector
	}
	if strings.TrimSpace(rel.Deployment.CanaryWindow) == "" && p.CanaryWindow != "" {
		rel.Deployment.CanaryWindow = p.CanaryWindow
	}
	if strings.TrimSpace(rel.Deployment.RollbackRef) == "" && p.RollbackRefPolicy == "last_deployed_tag" && s.store != nil {
		if rels, err := s.ListReleases(ctx, zone.Secure); err == nil {
			// A plan under revision must never become its own rollback target.
			delete(rels, rel.ReleaseID)
			rel.Deployment.RollbackRef, _ = s.ResolveRollbackDefault(ctx, p, rels)
		}
	}
	if strings.TrimSpace(p.RepoID) != "" && strings.TrimSpace(rel.TargetRepoID) != "" && rel.TargetRepoID != p.RepoID {
		return fmt.Errorf("selected repository %q does not match deployment target %q (repo %q)", rel.TargetRepoID, p.ProjectID, p.RepoID)
	}

	// Expand rel.TargetIDs to automatically include all transitive upstream stages
	// in topological order (upstreams before downstreams) so sequential promotion
	// gates and upstream stage milestones are never silently skipped.
	orderedStages := s.expandStagesTopologically(p, rel.TargetIDs)
	rel.TargetIDs = make([]string, 0, len(orderedStages))
	stageUpstreams := make(map[string][]string, len(orderedStages))
	for _, st := range orderedStages {
		rel.TargetIDs = append(rel.TargetIDs, st.ProjectID)
	}
	for _, st := range orderedStages {
		var ups []string
		for _, up := range st.UpstreamTargets {
			up = strings.TrimSpace(up)
			if up != "" && slices.Contains(rel.TargetIDs, up) && !slices.Contains(ups, up) {
				ups = append(ups, up)
			}
		}
		if len(ups) > 0 {
			stageUpstreams[st.ProjectID] = ups
		}
	}
	if len(stageUpstreams) > 0 {
		rel.StageUpstreams = stageUpstreams
	} else {
		rel.StageUpstreams = nil
	}

	supplied := len(rel.TestSchedule) > 0
	for _, st := range orderedStages {
		for _, spec := range st.Milestones {
			pos := slices.IndexFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool { return m.MilestoneID == spec.MilestoneID })
			if pos < 0 {
				if supplied && spec.Mode != "ci_auto" && spec.Mode != "script" && spec.Mode != "agent_auto" {
					continue
				}
				ownerSeat := st.DefaultPlannerSeat
				if ownerSeat == "" {
					ownerSeat = p.DefaultPlannerSeat
				}
				if spec.Mode == delivery.MilestoneModeAgentAuto {
					ownerSeat = spec.OwnerSeat
				}
				rel.TestSchedule = append(rel.TestSchedule, delivery.TestMilestone{MilestoneID: spec.MilestoneID, StageID: st.ProjectID, Mode: spec.Mode, Title: spec.Title, OwnerSeat: ownerSeat, PlannedDate: relDate, Status: delivery.MilestonePending})
				pos = len(rel.TestSchedule) - 1
			} else {
				if rel.TestSchedule[pos].StageID == "" {
					rel.TestSchedule[pos].StageID = st.ProjectID
				}
				if rel.TestSchedule[pos].Mode == "" && spec.Mode != "" {
					rel.TestSchedule[pos].Mode = spec.Mode
				}
			}
			// A new plan can include placeholders supplied by the custom-gate editor.
			if m := &rel.TestSchedule[pos]; spec.Mode == delivery.MilestoneModeAgentAuto && m.Mode == spec.Mode &&
				m.StageID == st.ProjectID && m.OwnerSeat == "" && m.VerificationCaseID == "" &&
				(m.Status == "" || m.Status == delivery.MilestonePending) {
				m.OwnerSeat = spec.OwnerSeat
			}
			if len(rel.TestSchedule[pos].Labels) == 0 && len(spec.Labels) > 0 {
				rel.TestSchedule[pos].Labels = slices.Clone(spec.Labels)
			}
			if len(rel.TestSchedule[pos].Checklist) == 0 && len(spec.Checklist) > 0 {
				cl := make([]delivery.ChecklistItem, 0, len(spec.Checklist))
				for ci, lbl := range spec.Checklist {
					if t := strings.TrimSpace(lbl); t != "" {
						cl = append(cl, delivery.ChecklistItem{ID: fmt.Sprintf("chk-%d", ci+1), Label: t})
					}
				}
				rel.TestSchedule[pos].Checklist = cl
			}
			if len(rel.TestSchedule[pos].Attachments) == 0 && len(spec.Attachments) > 0 {
				rel.TestSchedule[pos].Attachments = slices.Clone(spec.Attachments)
			}
			if spec.Mode == "script" {
				m := &rel.TestSchedule[pos]
				m.Status = delivery.MilestonePending
				m.Script = spec.Script
				if selfDeployment(delivery.Release{Policy: st.Policy}, *m) {
					normalizeDeployLabels(m)
				}
				m.ScriptArgs = slices.Clone(spec.ScriptArgs)
				m.Detached = spec.Detached
				m.Environment = spec.Environment
				m.TestKind = spec.TestKind
				m.VerifiedSHA = ""
				continue
			}
			if spec.Mode != "ci_auto" {
				continue
			}
			m := &rel.TestSchedule[pos]
			m.Status = delivery.MilestonePending
			stageCI := st.CIConnector
			if stageCI == "" {
				stageCI = p.CIConnector
			}
			if stageCI == "" || rel.Deployment.Connector != stageCI {
				return errors.New("automatic release tests require the CI connector configured on the deployment target")
			}
			m.Trigger = spec.Trigger
			m.Workflow = spec.Workflow
			m.Environment = spec.Environment
			m.TestKind = spec.TestKind
			m.RequiredJobs = maps.Clone(spec.Platforms)
			if len(spec.WorkflowInputs) > 0 || len(m.WorkflowInputs) > 0 {
				merged := maps.Clone(spec.WorkflowInputs)
				if merged == nil {
					merged = make(map[string]string, len(m.WorkflowInputs))
				}
				for k, v := range m.WorkflowInputs {
					merged[k] = v
				}
				m.WorkflowInputs = merged
			}
			m.Report, m.Required = spec.Report, slices.Clone(spec.Required)
			m.PublishArtifact = strings.TrimSpace(spec.PublishArtifact)
			m.VerifiedSHA = ""
			if !slices.Contains(rel.Deployment.RequiredWorkflows, spec.Workflow) {
				rel.Deployment.RequiredWorkflows = append(rel.Deployment.RequiredWorkflows, spec.Workflow)
			}
		}
	}
	for i := range rel.TestSchedule {
		m := &rel.TestSchedule[i]
		if m.VerifyWith == "" {
			continue
		}
		index := slices.IndexFunc(p.Milestones, func(spec delivery.ProjectMilestoneSpec) bool {
			return spec.MilestoneID == m.VerifyWith && spec.Mode == "ci_auto"
		})
		if index < 0 {
			return fmt.Errorf("unknown automatic test binding %q", m.VerifyWith)
		}
		spec := p.Milestones[index]
		m.Workflow = spec.Workflow
		m.Environment = spec.Environment
		m.TestKind = spec.TestKind
		m.RequiredJobs = maps.Clone(spec.Platforms)
		m.Report, m.Required = spec.Report, slices.Clone(spec.Required)
		m.Status = delivery.MilestonePending
		m.VerifiedSHA = ""
	}
	return nil
}

// expandStagesTopologically resolves primary + targetIDs along with all
// transitive UpstreamTargets in the same zone/workspace/repo, returning them
// in topological order (upstreams before downstreams).
func (s *Service) expandStagesTopologically(primary delivery.Project, targetIDs []string) []delivery.Project {
	seed := make([]string, 0, len(targetIDs)+1)
	for _, id := range targetIDs {
		id = strings.TrimSpace(id)
		if id != "" && !slices.Contains(seed, id) {
			seed = append(seed, id)
		}
	}
	if !slices.Contains(seed, primary.ProjectID) {
		seed = append(seed, primary.ProjectID)
	}
	visited := map[string]bool{}
	visiting := map[string]bool{}
	var ordered []delivery.Project
	var visit func(id string)
	visit = func(id string) {
		if visited[id] || visiting[id] {
			return
		}
		var st delivery.Project
		if id == primary.ProjectID {
			st = primary
		} else {
			var ok bool
			st, ok = s.GetProject(id, primary.Zone)
			if !ok {
				return
			}
		}
		if st.WorkspaceID != primary.WorkspaceID || st.RepoID != primary.RepoID {
			return
		}
		visiting[id] = true
		for _, up := range st.UpstreamTargets {
			up = strings.TrimSpace(up)
			if up != "" {
				visit(up)
			}
		}
		delete(visiting, id)
		visited[id] = true
		ordered = append(ordered, st)
	}
	for _, id := range seed {
		visit(id)
	}
	return ordered
}
