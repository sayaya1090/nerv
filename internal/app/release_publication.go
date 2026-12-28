package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var ErrPublishedRelease = errors.New("발행된 버전의 후보와 범위는 변경할 수 없습니다. 기존 태그를 보존하고 다음 미사용 버전으로 이관하세요")

type publicationTarget struct {
	name, repo, milestone string
}

// Decode only the immutable policy part of the release wire format. An
// explicit empty policy opts out even when an unrelated workflow has the
// historical filename. Never consult a mutable project during replay.
func publicationFor(r delivery.Release) (publicationTarget, error) {
	var target publicationTarget
	var snapshot struct {
		Policy *struct {
			Repo string `json:"repo"`
			Tag  *struct {
				Stage    string `json:"stage_id"`
				ID       string `json:"milestone_id"`
				Prefix   string `json:"prefix"`
				Workflow string `json:"workflow"`
			} `json:"tag"`
		} `json:"release_policy"`
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return target, err
	}
	if err = json.Unmarshal(raw, &snapshot); err != nil {
		return target, err
	}
	prefix := "v"
	for _, m := range r.TestSchedule {
		if m.Trigger != delivery.TriggerDispatch {
			continue
		}
		if p := snapshot.Policy; p != nil {
			if p.Tag == nil || p.Tag.ID != m.MilestoneID {
				continue
			}
			if p.Repo == "" || p.Tag.ID == "" || p.Tag.Workflow == "" || m.StageID != p.Tag.Stage || m.Workflow != p.Tag.Workflow {
				return target, errors.New("태그 게시 정책과 실행 대상 불일치")
			}
			prefix, target.repo = p.Tag.Prefix, p.Repo
		} else if strings.TrimPrefix(m.Workflow, ".github/workflows/") != "release-tag.yml" {
			continue
		}
		if snapshot.Policy == nil && (m.WorkflowInputs["version"] != "{version}" || m.WorkflowInputs["sha"] != "{candidate_sha}") {
			return target, errors.New("태그 버전 및 후보 입력 매핑을 확인하세요")
		}
		if m.MilestoneID == "" {
			return target, errors.New("태그 게시 작업 ID 누락")
		}
		if target.milestone != "" {
			return target, errors.New("태그 게시 작업 중복")
		}
		target.milestone = m.MilestoneID
		target.name = strings.TrimSpace(r.Version)
		if target.name == "" {
			return target, errors.New("태그 버전 누락")
		}
		if !strings.HasPrefix(target.name, prefix) {
			target.name = prefix + target.name
		}
	}
	if target.milestone == "" && (r.PublishedTag != nil || snapshot.Policy != nil && snapshot.Policy.Tag != nil) {
		return target, errors.New("태그 게시 작업 누락")
	}
	return target, nil
}

// A checked absence is different from a masked 404. The GitHub reader
// probes matching refs and peels annotated tags before returning a verdict.
func (s *Service) readPublication(ctx context.Context, r delivery.Release, t publicationTarget) (*delivery.PublishedTag, error) {
	c := s.connectorsSnapshot()[r.Deployment.Connector]
	reader, ok := c.(port.ReleaseTagReader)
	if !ok || !r.Zone.Valid() || c.Zone() != r.Zone || c.Provider() != "github" ||
		c.Name() != r.Deployment.Connector || !repoMatchesTarget(r.TargetRepoID, c.Target()) ||
		(t.repo != "" && !strings.EqualFold(c.Target(), t.repo)) || s.enforceConnectorOutboundReadPolicy(c, r.Zone) != nil {
		return nil, fmt.Errorf("태그 %s 조회 불가: 승인 저장소·커넥터·읽기 권한을 확인하세요", t.name)
	}
	if r.WorkspaceID != "" {
		ws, found := s.Workspace(r.WorkspaceID)
		if !found || !slices.ContainsFunc(s.WorkspaceConnectors(ws, r.Zone), func(i ConnectorInfo) bool { return i.Name == c.Name() }) {
			return nil, errors.New("태그 조회 권한 없음: 워크스페이스 커넥터 설정을 확인하세요")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var o port.ReleaseTagObservation
	if refs, ok := c.(port.ReleaseTagRefReader); ok {
		o = refs.ReadReleaseTagRef(ctx, t.name, r.Deployment.CandidateSHA)
	} else {
		o = reader.ReadReleaseTag(ctx, t.name, r.Deployment.CandidateSHA)
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("태그 %s 조회 시간 초과, 다시 확인하세요: %w", t.name, ctx.Err())
	}
	if o.Status == "missing" && o.ObjectType == "" && o.ObjectSHA == "" && o.CommitSHA == "" {
		if r.PublishedTag != nil {
			return nil, fmt.Errorf("%w: 기존 태그 %s 유실, 게시 이력을 확인하세요", ErrPublishedRelease, t.name)
		}
		return nil, nil
	}
	expected := "candidate_unknown"
	if delivery.ValidCommitRevision(r.Deployment.CandidateSHA) {
		expected = "mismatch"
		if strings.EqualFold(o.CommitSHA, r.Deployment.CandidateSHA) {
			expected = "match"
		}
	}
	if o.Status != expected || !delivery.ValidCommitRevision(o.CommitSHA) || !delivery.ValidCommitRevision(o.ObjectSHA) || (o.ObjectType != "tag" && o.ObjectType != "commit") || o.ObjectType == "commit" && o.ObjectSHA != o.CommitSHA {
		return nil, fmt.Errorf("태그 %s 확인 실패 (%s). 저장소 Contents 읽기 권한과 원격 응답을 확인한 뒤 재시도하세요", t.name, o.Status)
	}
	return &delivery.PublishedTag{Name: t.name, Repository: c.Target(), ObjectSHA: o.ObjectSHA, CommitSHA: o.CommitSHA, ObservedAt: time.Now().UTC()}, nil
}

// InspectProductionTag is read-only. Display snapshots never authorize deployments.
func (s *Service) InspectProductionTag(ctx context.Context, r delivery.Release) error {
	if !r.State.CanDeploy() || r.Zone != zone.Secure || r.Deployment.CandidateSHA == "" {
		return nil
	}
	_, err := s.inspectProductionTag(ctx, r)
	return err
}

func (s *Service) inspectProductionTag(ctx context.Context, r delivery.Release) (*delivery.PublishedTag, error) {
	t, err := publicationFor(r)
	if err != nil || t.name == "" {
		return nil, err
	}
	if !delivery.ValidCommitRevision(r.Deployment.CandidateSHA) {
		return nil, delivery.ErrCandidateSHARequired
	}
	tag, err := s.readPublication(ctx, r, t)
	if err != nil || tag == nil {
		return nil, err
	}
	if old := r.PublishedTag; old != nil && (!strings.EqualFold(old.Repository, tag.Repository) || old.Name != tag.Name) {
		return nil, fmt.Errorf("%w: 원격 태그 %s 변경 감지", ErrPublishedRelease, t.name)
	}
	if !strings.EqualFold(tag.CommitSHA, r.Deployment.CandidateSHA) {
		return tag, fmt.Errorf("%w: 태그 %s 충돌, 공개 %s / 후보 %s", ErrPublishedRelease, t.name, tag.CommitSHA, r.Deployment.CandidateSHA)
	}
	return tag, nil
}

func (s *Service) checkProductionTag(ctx context.Context, r *delivery.Release) error {
	tag, err := s.inspectProductionTag(ctx, *r)
	if err != nil {
		if tag != nil && r.PublishedTag == nil {
			return errors.Join(err, s.recordPublication(ctx, *r, tag))
		}
		return err
	}
	r.PublishedTag = tag
	return nil
}

func (s *Service) requireUnusedVersion(ctx context.Context, r delivery.Release) error {
	if r.PublishedTag != nil {
		return ErrPublishedRelease
	}
	t, err := publicationFor(r)
	if err != nil || t.name == "" {
		return err
	}
	for _, m := range r.TestSchedule {
		if m.MilestoneID != t.milestone {
			continue
		}
		if m.Status == delivery.MilestonePassed {
			return ErrPublishedRelease
		}
		if d, ok := r.TestDispatchFor(m.StageID, m.Workflow); ok && (m.Status != delivery.MilestoneFailed || d.State == "sending" || d.State == "unconfirmed") {
			return fmt.Errorf("태그 %s 발행 요청 %s 확인 중입니다. 실행 결과를 대조하고 추가 변경은 다음 미사용 버전으로 이관하세요", t.name, d.State)
		}
	}
	tag, err := s.readPublication(ctx, r, t)
	if err != nil || tag == nil {
		return err
	}
	if err := s.recordPublication(ctx, r, tag); err != nil {
		return err
	}
	return fmt.Errorf("%w (%s → %s)", ErrPublishedRelease, t.name, tag.CommitSHA)
}

// Persist an observed publication even when this mutation is refused.
func (s *Service) recordPublication(ctx context.Context, r delivery.Release, tag *delivery.PublishedTag) error {
	snap, err := s.loadReleaseGlobalSnapshot(ctx)
	if err != nil {
		return err
	}
	cur, ok := snap.releases[r.ReleaseID]
	if ok && cur.PublishedTag == nil && samePublicationScope(cur, r) {
		cur.PublishedTag = tag
		raw, err := json.Marshal(cur)
		if err != nil {
			return err
		}
		if err = s.appendGlobalIfSeq(ctx, r.Zone, snap.seqByZone[r.Zone], ledger.Event{Type: ledger.ReleaseTestUpdated, Zone: r.Zone, Actor: ledger.Actor{Kind: "system", ID: "release-tag"}, Data: raw}); err != nil {
			return err
		}
	}
	return nil
}

func samePublicationScope(a, b delivery.Release) bool {
	return a.Version == b.Version && a.TargetRepoID == b.TargetRepoID && a.Deployment.Connector == b.Deployment.Connector &&
		a.EffectiveReleaseBranch() == b.EffectiveReleaseBranch() && a.Deployment.CandidateSHA == b.Deployment.CandidateSHA &&
		a.Deployment.CandidateBindingHash() == b.Deployment.CandidateBindingHash() &&
		slices.Equal(a.IncludedCases, b.IncludedCases) && slices.Equal(a.IncludedIssue, b.IncludedIssue) && slices.Equal(a.PinnedPRs, b.PinnedPRs)
}

// A new plan cannot claim a tag already owned by another release, even
// when the caller supplies the same candidate under a different release ID.
func (s *Service) checkNewPublication(ctx context.Context, r delivery.Release, plans map[string]delivery.Release) error {
	t, err := publicationFor(r)
	if err != nil || t.name == "" {
		return err
	}
	for _, other := range plans {
		if other.ReleaseID == r.ReleaseID || other.Zone != r.Zone || !sameReleaseRepository(other, r) {
			continue
		}
		prev, err := publicationFor(other)
		if err != nil && other.Version != r.Version {
			continue
		}
		if err != nil || prev.name == t.name {
			return fmt.Errorf("%w: %s", ErrPublishedRelease, t.name)
		}
	}
	tag, err := s.readPublication(ctx, r, t)
	if err != nil {
		return err
	}
	if tag != nil {
		return fmt.Errorf("%w: %s → %s", ErrPublishedRelease, t.name, tag.CommitSHA)
	}
	return nil
}

func (s *Service) recheckUnpublishedPlan(ctx context.Context, r delivery.Release) error {
	t, err := publicationFor(r)
	if err != nil || t.name == "" {
		return err
	}
	snap, err := s.loadReleaseGlobalSnapshot(ctx)
	if err != nil {
		return err
	}
	current, ok := snap.releases[r.ReleaseID]
	if !ok || !current.State.CanDeploy() || !samePublicationScope(r, current) {
		return port.ErrLedgerSeqConflict
	}
	return s.requireUnusedVersion(ctx, current)
}

func (s *Service) checkPublicationWaiver(ctx context.Context, r delivery.Release, m delivery.TestMilestone) error {
	if hint, _ := ClassifyReleaseFailureHint(m.FailureSummary, m.FailureLog); hint == tagConflictHint {
		return ErrPublishedRelease
	}
	t, err := publicationFor(r)
	if err != nil || t.name == "" || t.milestone != m.MilestoneID {
		return err
	}
	// CI failures may exist only in the projected report. A waiver must
	// never substitute for an unconfirmed or conflicting remote publication.
	tag, err := s.inspectProductionTag(ctx, r)
	if err != nil {
		return err
	}
	if tag == nil || m.Status == delivery.MilestoneFailed {
		return errors.New("태그 게시 실패 또는 미확인은 면제할 수 없습니다. 원격 태그와 실행 결과를 확인하세요")
	}
	return nil
}
