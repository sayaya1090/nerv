package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// Include synchronized cases too, so an empty repair preview can be verified.
type ReleaseAssignmentSnapshot struct {
	Targets     map[string]string `json:"targets"`
	OtherCases  int               `json:"other_cases"`
	OtherSHA256 string            `json:"other_ledger_sha256"`
}

func (s *Service) SnapshotReleaseAssignments(ctx context.Context, z zone.Zone, selected []string) (ReleaseAssignmentSnapshot, error) {
	var empty ReleaseAssignmentSnapshot
	if err := s.checkZoneAllowedByTier(z); err != nil {
		return empty, err
	}
	wanted := make(map[string]bool)
	for _, id := range selected {
		if id == "" || wanted[id] {
			return empty, fmt.Errorf("expected distinct non-empty case IDs")
		}
		wanted[id] = true
	}
	if len(wanted) == 0 {
		return empty, fmt.Errorf("missing case IDs")
	}
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return empty, err
	}
	slices.Sort(ids)
	out := ReleaseAssignmentSnapshot{Targets: make(map[string]string)}
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, id := range ids {
		c, events, err := s.LoadCaseWithEvents(ctx, id)
		if err != nil {
			return empty, err
		}
		if c.Zone != z {
			continue
		}
		if wanted[id] {
			out.Targets[id] = c.TargetReleaseID
			continue
		}
		// Hash in case ID and event order without exporting event contents.
		if err := enc.Encode(id); err != nil {
			return empty, err
		}
		for i := range events {
			if err := enc.Encode(&events[i]); err != nil {
				return empty, err
			}
		}
		out.OtherCases++
	}
	if len(out.Targets) != len(wanted) {
		return empty, fmt.Errorf("one or more cases unavailable in requested zone")
	}
	out.OtherSHA256 = fmt.Sprintf("%x", h.Sum(nil))
	return out, nil
}

type ReleaseAssignmentReport struct {
	Scanned int                    `json:"scanned"`
	Rows    []ReleaseAssignmentRow `json:"rows"`
	Preview string                 `json:"preview"`
}
type ReleaseAssignmentRow struct {
	ID        string         `json:"case_id"`
	Before    string         `json:"before"`
	After     string         `json:"after"`
	Sequence  int64          `json:"case_seq"`
	Candidate string         `json:"candidate,omitempty"`
	Branch    string         `json:"branch,omitempty"`
	Blocked   string         `json:"blocked,omitempty"`
	PRs       []AssignmentPR `json:"pull_requests,omitempty"`
	Applied   bool           `json:"applied,omitempty"`
}
type AssignmentPR struct {
	Number     int                       `json:"number"`
	Repo       string                    `json:"repo"`
	Base       string                    `json:"base,omitempty"`
	BaseSHA    string                    `json:"base_sha,omitempty"`
	Head       string                    `json:"head,omitempty"`
	HeadSHA    string                    `json:"head_sha,omitempty"`
	State      string                    `json:"state,omitempty"`
	Files      []string                  `json:"files,omitempty"`
	Comparison *port.GitHubCompareResult `json:"comparison,omitempty"`
	Advice     string                    `json:"advice,omitempty"`
}

func (s *Service) assignmentPRs(ctx context.Context, c *caseflow.Case, r delivery.Release) []AssignmentPR {
	var list []AssignmentPR
	allowed := s.releaseAllowedPRRepos(r)
	for _, link := range s.collectCasePullRequests(c) {
		if len(allowed) > 0 && !allowed[strings.ToLower(link.Repo)] {
			continue
		}
		p := AssignmentPR{Number: link.Number, Repo: link.Repo, Advice: "PR 상태 확인 필요"}
		conn, ops, ok := s.resolveGitHubOpsConnector(r, link.Connector, link.Repo)
		if ok && s.permits(c.Zone, c.WorkspaceID, port.ConnectorAccess, port.RepositoryAccess) && s.caseConnectorAllowed(c, conn) {
			if live, err := ops.GetPullRequestDetail(ctx, link.Number); err == nil {
				p.State, p.Base, p.BaseSHA, p.Head, p.HeadSHA = live.State, live.BaseRef, live.BaseSHA, live.HeadRef, live.HeadSHA
				p.Advice = ""
				if !live.Merged && live.State != "closed" {
					for _, f := range live.Files {
						p.Files = append(p.Files, f.Filename)
					}
					slices.Sort(p.Files)
					if cmp, ok := conn.(port.BranchComparator); ok && r.Deployment.CandidateSHA != "" && live.HeadSHA != "" {
						if v, err := cmp.CompareRefs(ctx, r.Deployment.CandidateSHA, live.HeadSHA); err == nil {
							p.Comparison = &v
						}
					}
					p.Advice = "새 후보 기준 변경분과 검증 SHA 재확인 필요"
					if live.BaseRef != assignmentBranch(r) {
						p.Advice = "기존 PR 별도 이관 필요. 새 후보와 변경분을 대조하고 다시 검증하세요"
					}
				}
			}
		}
		list = append(list, p)
	}
	return list
}
func assignmentBranch(r delivery.Release) string {
	if v := r.EffectiveReleaseBranch(); v != "" {
		return v
	}
	return r.EffectiveBaseBranch()
}

// RepairReleaseAssignments is read-only unless apply matches the current preview.
// Only case events are appended. A partial failure requires a fresh preview.
func (s *Service) RepairReleaseAssignments(ctx context.Context, z zone.Zone, apply string) (ReleaseAssignmentReport, error) {
	var report ReleaseAssignmentReport
	if err := s.checkZoneAllowedByTier(z); err != nil {
		return report, err
	}
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()
	snap, err := s.loadReleaseGlobalSnapshot(ctx)
	if err != nil {
		return report, err
	}
	h, err := s.membershipHistory(ctx, z, snap.seqByZone[z])
	if err != nil {
		return report, err
	}
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return report, err
	}
	slices.Sort(ids)
	var changes []assignmentChange
	var indexes []int
	for _, id := range ids {
		c, evs, err := s.LoadCaseWithEvents(ctx, id)
		if err != nil {
			return report, err
		}
		if c.Zone != z {
			continue
		}
		report.Scanned++
		old := snap.releases[c.TargetReleaseID]
		next, ownerErr := s.assignmentOwner(c, snap.releases, "")
		if ownerErr == nil && next.ReleaseID == "" && (c.TargetReleaseID == "" || slices.Contains(old.IncludedCases, id)) {
			continue
		}
		row := ReleaseAssignmentRow{ID: id, Before: c.TargetReleaseID, After: next.ReleaseID, Sequence: evs[len(evs)-1].Seq}
		switch {
		case ownerErr != nil:
			row.Blocked = ownerErr.Error()
		case next.ReleaseID == "":
			// A plan removal may have committed before the case append failed.
			if !old.State.CanDeploy() || old.PublishedTag != nil || s.assignmentScope(c, old) != nil || !h.canReplace(c, evs, old, old) || !s.permits(z, c.WorkspaceID, port.ReleaseExecution) {
				row.Blocked = "no unique active release or confirmed removal"
				break
			}
			indexes = append(indexes, len(report.Rows))
			changes = append(changes, assignmentChange{c, row.Sequence, "", c.AutoMergeOnVerify, nil})
		case next.ReleaseID == c.TargetReleaseID:
			// The plan may already be synchronized while the old PR is still open.
			if len(c.PullRequests) == 0 || !slices.ContainsFunc(evs, func(ev ledger.Event) bool {
				prior, ok := assignmentEvent(ev)
				return ok && prior != "" && prior != next.ReleaseID
			}) {
				continue
			}
			row.Branch, row.Candidate = assignmentBranch(next), next.Deployment.CandidateSHA
			row.PRs = s.assignmentPRs(ctx, c, next)
			if !slices.ContainsFunc(row.PRs, func(pr AssignmentPR) bool { return pr.Advice != "" }) {
				continue
			}
		case !s.permits(z, c.WorkspaceID, port.ReleaseExecution):
			row.Blocked = "release execution denied"
		case next.PublishedTag != nil:
			row.Blocked = "published release"
		case c.TargetReleaseID != "" && !h.canReplace(c, evs, old, next):
			row.Blocked = "explicit target, missing removal or scope mismatch"
		case c.TargetReleaseID == "" && !previousAssignmentInScope(evs, snap.releases, next):
			row.Blocked = "release transfer scope mismatch"
		case c.TargetReleaseID == "" && !h.added[membershipKey{next.ReleaseID, id}].After(lastAssignment(evs)):
			row.Blocked = "case edited after inclusion"
		default:
			row.Candidate = next.Deployment.CandidateSHA
			row.Branch = assignmentBranch(next)
			row.PRs = s.assignmentPRs(ctx, c, next)
			indexes = append(indexes, len(report.Rows))
			changes = append(changes, assignmentChange{c, row.Sequence, next.ReleaseID, c.AutoMergeOnVerify, nil})
		}
		report.Rows = append(report.Rows, row)
	}
	b, err := json.Marshal([]any{z, snap.seqByZone[z], report.Rows})
	if err != nil {
		return report, err
	}
	report.Preview = fmt.Sprintf("%x", sha256.Sum256(b))
	if apply == "" {
		return report, nil
	}
	if strings.TrimSpace(apply) != report.Preview {
		return report, fmt.Errorf("%w: release assignment preview changed", port.ErrLedgerSeqConflict)
	}
	for i, change := range changes {
		if err := s.commitAssignments(ctx, z, snap.seqByZone[z], []assignmentChange{change}); err != nil {
			return report, err
		}
		report.Rows[indexes[i]].Applied = true
	}
	return report, nil
}
