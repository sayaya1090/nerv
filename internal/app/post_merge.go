package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
)

// Store the obligation atomically with the PR link. Later merge-only
// patches must not erase the original head or the reviewed contract.
type postMergeLink struct {
	CandidateSHA string `json:"candidate_sha,omitempty"`
	Resynced     bool   `json:"resynced,omitempty"`
	caseflow.CasePullRequest
	Check *postMergeCheck `json:"post_merge_check,omitempty"`
}

type postMergeCheck struct {
	Kind     string                `json:"verification_kind,omitempty"`
	Stage    string                `json:"stage_id,omitempty"`
	Workflow string                `json:"workflow,omitempty"`
	Owner    string                `json:"owner"`
	Release  string                `json:"release_id"`
	RepoID   string                `json:"repo_id"`
	Reviews  []HubDocManifestEntry `json:"reviews"`
	Todos    []CaseStep            `json:"todos,omitempty"`
}

// Resolve only the manager-pinned release policy. Replayed PR links retain
// their own contract even when the project is subsequently reconfigured.
func (s *Service) planPostMerge(ctx context.Context, c *caseflow.Case, cell port.Cell, auto bool) (*postMergeCheck, error) {
	if !auto || !cell.RepoBacked || c.BackMerge != nil || c.Repair != nil || c.VerificationTarget != nil || c.RemoteHandoff != nil || c.ParentCase != "" {
		return nil, nil
	}
	rel, err := s.caseRelease(ctx, c)
	if err != nil {
		return nil, err
	}
	return resolvePostMerge(ctx, s.repository.Read, c, cell, rel)
}

func resolvePostMerge(ctx context.Context, repo port.RepositoryFiles, c *caseflow.Case, cell port.Cell, rel delivery.Release) (*postMergeCheck, error) {
	if rel.Policy == nil || rel.Policy.PostMergeVerifier == "" {
		return nil, nil
	}
	if rel.TargetRepoID == "" || rel.TargetRepoID != cell.RepoID || rel.WorkspaceID != c.WorkspaceID || rel.Zone != c.Zone {
		return nil, fmt.Errorf("병합 후 검증 저장소 범위 불일치")
	}
	var check *postMergeCheck
	var err error
	if rel.Policy.PostMergeVerifier == "hub_lineage" {
		check, err = readHubLineageCheck(ctx, repo, c, cell)
	} else {
		check, err = ciPostMergeCheck(rel)
	}
	if check != nil {
		check.Release = rel.ReleaseID
		check.RepoID = rel.TargetRepoID
	}
	return check, err
}

func ciPostMergeCheck(rel delivery.Release) (*postMergeCheck, error) {
	if rel.Policy == nil {
		return nil, fmt.Errorf("병합 후 CI 정책 누락")
	}
	kind := rel.Policy.PostMergeVerifier
	id, ok := strings.CutPrefix(kind, "ci:")
	if !ok || id == "" {
		return nil, fmt.Errorf("지원하지 않는 병합 후 검증 %q", kind)
	}
	var check *postMergeCheck
	for _, m := range rel.TestSchedule {
		if m.MilestoneID != id {
			continue
		}
		if check != nil || m.Mode != delivery.MilestoneModeCIAuto || m.Workflow == "" || m.StageID == "" {
			return nil, fmt.Errorf("병합 후 CI 설정 오류 %q", id)
		}
		check = &postMergeCheck{Kind: kind, Stage: m.StageID, Workflow: m.Workflow}
	}
	if check == nil {
		return nil, fmt.Errorf("병합 후 CI 누락 %q", id)
	}
	return check, nil
}

func readHubLineageCheck(ctx context.Context, repo port.RepositoryFiles, c *caseflow.Case, cell port.Cell) (*postMergeCheck, error) {
	if !isHexCommitSHA(cell.HeadSHA) || cell.Path == "" {
		return nil, fmt.Errorf("Hub 검증 커밋 확인 필요")
	}
	raw, ok, err := readRepoFileAtRef(ctx, repo, cell.Path, cell.HeadSHA, hubDocManifestRelPath)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("Hub 계보 정책에 필요한 %s 누락", hubDocManifestRelPath)
	}
	m, err := parseCaseHubManifest(raw, c.ID)
	if err != nil {
		return nil, err
	}
	p := postMergeCheck{Kind: "hub_lineage"}
	for _, entry := range m.Entries {
		r := entry.LineageReview
		if r == nil || r.CaseID != c.ID {
			continue
		}
		body, exists, e := readRepoFileAtRef(ctx, repo, cell.Path, cell.HeadSHA, entry.Path)
		if e != nil || !exists || r.WorkspaceID == "" || r.Zone != c.Zone || r.WorkspaceID != c.WorkspaceID || r.Version < 1 || r.SHA256 != sha256Hex(body) || len(r.UpstreamSHA256) == 0 || len(r.ResultSHA256) != 64 || !isHexCommitSHA(r.ResultSHA256) {
			return nil, fmt.Errorf("%s 계보 검토 범위·본문·증빙을 확인하세요", entry.ArtifactURI)
		}
		if len(entry.DerivedFrom) != len(r.UpstreamSHA256) {
			return nil, fmt.Errorf("%s 계보 검토 상위 정본 수 불일치", entry.ArtifactURI)
		}
		for ref, digest := range r.UpstreamSHA256 {
			uri, v := parseArtifactVersion(ref)
			if uri == "" || ref != fmt.Sprintf("%s@v%d", uri, v) || (!slices.Contains(entry.DerivedFrom, uri) && !slices.Contains(entry.DerivedFrom, ref)) || len(digest) != 64 || !isHexCommitSHA(digest) {
				return nil, fmt.Errorf("%s 상위 정본 버전·해시 확인 필요", entry.ArtifactURI)
			}
		}
		p.Reviews = append(p.Reviews, entry)
	}
	if len(p.Reviews) == 0 {
		return nil, nil
	}
	return &p, nil
}

func (p *postMergeCheck) verifier() string {
	// Older PR links persisted the reviewed entries before a kind was recorded.
	if p.Kind == "" && len(p.Reviews) > 0 {
		return "hub_lineage"
	}
	return p.Kind
}

// An explicit policy match is necessary. Text can veto, never grant deferral.
func (p *postMergeCheck) deferred(t CaseStep) bool {
	if p == nil || t.Phase != "post_merge" || t.VerificationKind == "" || t.VerificationKind != p.verifier() {
		return false
	}
	if t.AssignedSession != "" || t.AssignedSeat != "" || t.Status != CaseStepPending || len(t.Todos) > 0 || t.Completion != "" {
		return false
	}
	return !preMergeOnly(t.Title)
}

func preMergeOnly(label string) bool {
	title := strings.ToLower(strings.TrimSpace(label))
	guardText := strings.ReplaceAll(title, "latest", "")
	for _, term := range []string{"승인", "보안", "독립", "qa", "수정", "구현", "로컬", "테스트", "approval", "security", "implement", "local", "test", "권한", "실패", "차단", "배포", "검토", "수행", "개발", "코딩", "결재", "심사", "코드 변경", "coding", "code change", "permission", "failed", "blocked", "deploy", "review"} {
		if strings.Contains(guardText, term) {
			return true
		}
	}
	return false
}

func (p *postMergeCheck) beforePR(steps []CaseStep) []CaseStep {
	if p == nil {
		return steps
	}
	var local []CaseStep
	for _, t := range steps {
		if p.deferred(t) {
			p.Todos = append(p.Todos, t)
			continue
		}
		if len(t.Todos) > 0 {
			t.Todos = p.beforePR(t.Todos)
		}
		local = append(local, t)
	}
	return local
}

func pendingPostMerge(events []ledger.Event) *postMergeLink {
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Type == ledger.HillMoved {
			var move hillMovedPayload
			if json.Unmarshal(e.Data, &move) == nil && (move.To == caseflow.Verified || move.To == caseflow.Closed) {
				return nil
			}
		}
		if e.Type != ledger.CasePRLinked || e.Actor.Kind != "coordinator" || e.Actor.ID != "auto_pr" {
			continue
		}
		var l postMergeLink
		if json.Unmarshal(e.Data, &l) == nil && l.Check != nil {
			return &l
		}
	}
	return nil
}

func (p *postMergeCheck) evidence(records []port.ArtifactRecord, candidate string) (string, error) {
	var refs []string
	for _, entry := range p.Reviews {
		r := entry.LineageReview
		if r == nil {
			return "", fmt.Errorf("계보 검토 누락")
		}
		latest := map[string]port.ArtifactRecord{}
		var source port.ArtifactRecord
		for _, a := range records {
			if a.WorkspaceID != r.WorkspaceID || a.OriginZone != r.Zone {
				continue
			}
			if a.ArtifactURI == entry.ArtifactURI && a.Version == r.Version {
				source = a
			}
			if a.Version > latest[a.ArtifactURI].Version {
				latest[a.ArtifactURI] = a
			}
		}
		a := latest[entry.ArtifactURI]
		if a.Title != source.Title || !r.matches(source, a.DerivedFrom, latest) || a.Version <= r.Version || a.Stale || a.ProducerSeat != "nerv-pr-sync" || !a.Canonical || a.ExternalSourced || a.Kind != source.Kind || a.SHA256 != r.SHA256 || a.LineageReviewCommit != candidate || sha256Hex([]byte(a.Content)) != r.SHA256 || source.Content != a.Content {
			return "", fmt.Errorf("%s 이력·최신 계보·본문·생산자 또는 동기화 SHA 불일치 (v%d, stale=%t)", entry.ArtifactURI, a.Version, a.Stale)
		}
		refs = append(refs, fmt.Sprintf("%s@v%d ← %s sha256=%s stale=false producer=%s", entry.ArtifactURI, a.Version, strings.Join(a.DerivedFrom, ","), a.SHA256, a.ProducerSeat))
	}
	if len(refs) == 0 {
		return "", fmt.Errorf("검증 대상 없음")
	}
	return strings.Join(refs, " · "), nil
}

func (s *Service) postMergeProgress(ctx context.Context, c *caseflow.Case, l *postMergeLink) (CaseProgress, string) {
	p := CaseProgress{State: "blocked", Owner: l.Check.Owner, Target: fmt.Sprintf("%s#%d @ %s", l.Repo, l.Number, l.HeadSHA), Next: "대상 PR과 릴리즈 후보 확인 후 재검증"}
	i := slices.IndexFunc(c.PullRequests, func(pr caseflow.CasePullRequest) bool {
		return pr.Number == l.Number && pr.Connector == l.Connector && pr.Repo == l.Repo
	})
	if i < 0 || c.PullRequests[i].HeadSHA != l.HeadSHA || c.PullRequests[i].BaseBranch != l.BaseBranch || c.PullRequests[i].HeadBranch != l.HeadBranch {
		p.Reason = "PR 대상 변경"
		return p, ""
	}
	merge := c.PullRequests[i].MergeSHA
	if merge == "" {
		p.State = "waiting"
		p.Reason = "PR 병합 대기"
		p.Next = "병합 후 후보 증빙 확인 · " + l.Check.verifier()
		return p, ""
	}
	rel, err := s.caseRelease(ctx, c)
	if err != nil || rel.Zone != c.Zone || rel.WorkspaceID != c.WorkspaceID || rel.ReleaseID != l.Check.Release || rel.EffectiveReleaseBranch() != l.BaseBranch || !isHexCommitSHA(merge) || !slices.Contains(rel.IncludedCases, c.ID) {
		p.Reason = "릴리즈 또는 브랜치 변경"
		return p, ""
	}
	candidate := rel.Deployment.CandidateSHA
	p.Target += " → " + candidate
	// A batch may have advanced the tip past this PR. Require both ancestry
	// and evidence for that exact tip.
	if !isHexCommitSHA(candidate) {
		p.Reason = "릴리즈 후보 SHA 미확인"
		return p, ""
	}
	if candidate != merge {
		if git, ok := s.cells.(interface {
			IsAncestor(context.Context, string, string, string) (bool, error)
		}); ok {
			if included, err := git.IsAncestor(ctx, l.Check.RepoID, merge, candidate); err == nil && included {
				merge = candidate
			}
		}
	}
	if candidate != merge {
		p.Reason = "병합 SHA와 후보 불일치"
		return p, ""
	}
	if l.Check.Kind != "" && (rel.Policy == nil || rel.Policy.PostMergeVerifier != l.Check.Kind || rel.TargetRepoID != l.Check.RepoID) {
		p.Reason = "병합 후 검증 정책 또는 저장소 변경"
		return p, ""
	}
	if l.Check.verifier() != "hub_lineage" {
		p.Next = "동일 후보의 CI 실행 결과 확인 · " + l.Check.verifier()
		report, err := s.inspectCommitCI(ctx, rel, candidate, c.Zone, false)
		if err != nil || report == nil || report.Error != "" || report.Connector != l.Connector || !strings.EqualFold(report.Repo, l.Repo) {
			p.Reason = "후보 CI 조회 불가 · 저장소와 커넥터 확인"
			return p, ""
		}
		rel.TestSchedule = slices.Clone(rel.TestSchedule)
		rel.ProjectCIMilestones(report)
		proof, err := l.ciProof(rel)
		if err != nil {
			p.Reason = err.Error()
			return p, ""
		}
		p.State, p.Reason, p.Next = "ready", proof, "검증 증빙 기록"
		return p, candidate
	}
	if s.artifacts == nil {
		p.Reason = "Hub 조회 불가"
		return p, ""
	}
	records, err := s.artifacts.ListVisible(ctx, c.Zone)
	if err != nil {
		p.Reason = "Hub 이력 조회 실패"
		return p, ""
	}
	proof, err := l.Check.evidence(records, candidate)
	if err != nil {
		p.Reason = err.Error()
		p.Next = "nerv-pr-sync 실행 결과와 상위 정본 확인"
		return p, ""
	}
	p.State = "ready"
	p.Reason = proof
	p.Next = "검증 증빙 기록"
	return p, candidate
}

func (l *postMergeLink) ciProof(rel delivery.Release) (string, error) {
	check, err := ciPostMergeCheck(rel)
	if err != nil || check == nil || check.Kind != l.Check.Kind || check.Stage != l.Check.Stage || check.Workflow != l.Check.Workflow {
		return "", fmt.Errorf("병합 후 CI 대상 변경")
	}
	for _, m := range rel.TestSchedule {
		if "ci:"+m.MilestoneID != check.Kind {
			continue
		}
		if m.Status != delivery.MilestonePassed || m.WaiveDecisionID != "" {
			return "", fmt.Errorf("%s 상태 %s", check.Kind, m.Status)
		}
		if m.VerifiedSHA != rel.Deployment.CandidateSHA || !strings.EqualFold(m.VerifiedRepo, l.Repo) || m.ArtifactURI == "" || m.CompletedAt == "" {
			return "", fmt.Errorf("CI 후보 SHA·저장소·실행 증빙 확인 필요")
		}
		if ok, reason := rel.MilestoneVerificationMatchesCandidate(m); !ok {
			return "", fmt.Errorf("CI 증빙 불일치: %s", reason)
		}
		return fmt.Sprintf("%s · %s · %s", check.Kind, m.Workflow, m.ArtifactURI), nil
	}
	return "", fmt.Errorf("병합 후 CI 누락")
}

func (s *Service) readbackBlocked(ctx context.Context, c *caseflow.Case, events []ledger.Event) bool {
	return s.readbackHold(ctx, c, events) || s.pendingPeerReview(ctx, c, events) != ""
}
func (s *Service) readbackHold(ctx context.Context, c *caseflow.Case, events []ledger.Event) bool {
	if c.Interrupted || c.Aborted || c.VerificationTarget != nil || c.Repair != nil || c.ParentCase != "" || c.RemoteHandoff != nil || c.BackMerge != nil {
		return true
	}
	for _, d := range c.Decisions {
		if !d.Resolved && d.Kind == caseflow.KindProtectedPaths {
			return true
		}
	}
	return hasUnresolvedBlockingDecision(c) || operatorHold(c, events) != "" || s.GetCaseArchive(c.ID, c.Zone, c.Zone).Archived || authorizeWork(ctx, c.WorkspaceID, c.ID) != nil
}

func (s *Service) finishPostMerge(ctx context.Context, c *caseflow.Case, events []ledger.Event, l *postMergeLink) {
	if c.State != caseflow.Coordinating || s.readbackBlocked(ctx, c, events) {
		return
	}
	pending, _, err := pendingCheckpointsFromEvents(events)
	if err != nil || len(pending) != 0 {
		return
	}
	p, candidate := s.postMergeProgress(ctx, c, l)
	if candidate == "" {
		return
	}
	steps := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
	if !l.Check.satisfied(steps) {
		return
	}
	if current, e := s.caseRelease(ctx, c); e != nil || current.ReleaseID != l.Check.Release || current.Deployment.CandidateSHA != candidate {
		return
	}
	reason := p.Target + " · " + p.Reason
	if len(l.Check.Todos) > 0 {
		rows, err := s.editCaseSteps(c.ID, c.Zone, func(rows []CaseStep) []CaseStep {
			if l.Check.satisfied(rows) {
				detail := p.Reason
				if l.Check.verifier() == "hub_lineage" {
					detail = "stale=false · nerv-pr-sync"
				}
				l.Check.mark(rows, detail+" @ "+candidate)
			}
			return rows
		})
		if err != nil || !l.Check.satisfied(rows) {
			return
		}
	}
	ev := hillMoveEvent(c, c.State, caseflow.Verified, 0, c.AssignedSeat, c.AssignedSession, reason)
	if s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, ev) != nil {
		return
	}
	s.syncLinkedIssuesAfterCaseVerified(ctx, c, c.AssignedSeat, c.AssignedSession, l.URL)
	s.notifyRuntimeChange(c.Zone)
}

func (p *postMergeCheck) tracked(t CaseStep) bool {
	return slices.ContainsFunc(p.Todos, func(old CaseStep) bool {
		if old.StepID != t.StepID || old.Title != t.Title || old.Phase != t.Phase || old.VerificationKind != t.VerificationKind {
			return false
		}
		if p.Kind == "" && len(p.Reviews) > 0 && old.Phase == "" { // already deferred by a legacy PR link
			t.Phase, t.VerificationKind = "post_merge", "hub_lineage"
		}
		return p.deferred(t)
	})
}
func (p *postMergeCheck) satisfied(rows []CaseStep) bool {
	for _, t := range rows {
		if (!t.Status.IsTerminal() && !p.tracked(t)) || !p.satisfied(t.Todos) {
			return false
		}
	}
	return true
}
func (p *postMergeCheck) mark(rows []CaseStep, reason string) {
	for i, t := range rows {
		if p.tracked(t) {
			rows[i].Status = CaseStepDone
			rows[i].Detail = reason
		}
		p.mark(t.Todos, reason)
	}
}

// Repair a lost merge event on a release retry only for the exact reviewed PR.
func (s *Service) recoverReadbackMerge(ctx context.Context, release string, pr delivery.ReleasePRStatus) {
	if !pr.Merged || !isHexCommitSHA(pr.MergeSHA) || pr.CaseID == "" {
		return
	}
	c, events, err := s.LoadCaseWithEvents(ctx, pr.CaseID)
	if err != nil || len(events) == 0 || c.TargetReleaseID != "" && c.TargetReleaseID != release {
		return
	}
	l := pendingPostMerge(events)
	if l != nil && (c.State != caseflow.Coordinating || l.Check.Release != release || l.Number != pr.Number || l.Connector != pr.Connector || l.Repo != pr.Repo || l.HeadSHA != pr.HeadSHA || l.HeadBranch != pr.HeadBranch || l.BaseBranch != pr.BaseBranch) {
		return
	}
	for _, linked := range c.PullRequests {
		if linked.Number == pr.Number && linked.Connector == pr.Connector && linked.Repo == pr.Repo && isHexCommitSHA(pr.HeadSHA) && linked.HeadSHA == pr.HeadSHA && linked.HeadBranch == pr.HeadBranch && linked.BaseBranch == pr.BaseBranch && linked.MergeSHA == "" {
			linked.MergeSHA = pr.MergeSHA
			data, _ := json.Marshal(linked)
			_ = s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, ledger.Event{Type: ledger.CasePRLinked, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "merge_recovery"}, Data: data})
			return
		}
	}
}
