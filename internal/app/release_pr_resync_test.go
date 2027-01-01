package app

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
)

type resyncConnector struct {
	*branchGuardConnector
	live         port.GitHubPRDetail
	head         string
	calls        int
	beforeSecond func()
}

func (f *resyncConnector) GetLivePullRequestSummary(context.Context, int) (port.GitHubPRDetail, error) {
	f.calls++
	if f.calls == 2 && f.beforeSecond != nil {
		f.beforeSecond()
	}
	return f.live, nil
}
func (f *resyncConnector) BranchHead(_ context.Context, branch string) (string, error) {
	switch branch {
	case f.live.HeadRef:
		return f.head, nil
	case f.live.BaseRef:
		return f.mergeSHA, nil
	}
	return "", errors.New("unexpected ref")
}

func resyncFixture(t *testing.T) (*Service, *resyncConnector, delivery.Release, PRResyncRequest) {
	t.Helper()
	ctx := t.Context()
	s, gh, old := newBranchGuardFixture(t, 2)
	const id = "CASE-TEST"
	c, err := s.LoadCase(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	link := c.PullRequests[0]
	link.HeadSHA = strings.Repeat("c", 40)
	data, _ := json.Marshal(link)
	if _, err = s.store.AppendCase(ctx, id, ledger.Event{Type: ledger.CasePRLinked, CaseID: id, Zone: c.Zone, Data: data}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.UpdateReleasePlan(ctx, old.ReleaseID, ReleasePlanPatch{HasCases: true}); err != nil {
		t.Fatal(err)
	}
	r := assignmentRelease("REL-B", "v1.0.2", id)
	r.Deployment.Connector = gh.name
	r.Deployment.CandidateSHA = gh.mergeSHA
	live := gh.prs[2]
	yes := true
	live.BaseRef, live.BaseSHA, live.Mergeable = r.ReleaseBranch, gh.mergeSHA, &yes
	f := &resyncConnector{branchGuardConnector: gh, live: live, head: live.HeadSHA}
	s.WithConnectors(map[string]port.ExternalConnector{gh.name: f})
	if _, err = s.PlanRelease(ctx, r); err != nil {
		t.Fatal(err)
	}
	return s, f, r, PRResyncRequest{CaseID: id, Repo: gh.target, Number: 2, HeadBranch: link.HeadBranch, PreviousBase: link.BaseBranch, PreviousHead: link.HeadSHA, ExpectedHead: live.HeadSHA, Candidate: gh.mergeSHA}
}

func TestResyncReleasePR(t *testing.T) {
	ctx := t.Context()
	s, f, r, q := resyncFixture(t)
	pr := delivery.ReleasePRStatus{CaseID: q.CaseID, Repo: q.Repo, Connector: f.name, Number: q.Number, HeadSHA: q.ExpectedHead, HeadBranch: q.HeadBranch, BaseBranch: r.ReleaseBranch}
	verify := func() {
		data, _ := json.Marshal(hillMovedPayload{To: caseflow.Verified})
		if _, e := s.store.AppendCase(ctx, q.CaseID, ledger.Event{Type: ledger.HillMoved, CaseID: q.CaseID, Zone: r.Zone, Data: data}); e != nil {
			t.Fatal(e)
		}
	}
	verify()
	before, evs, err := s.LoadCaseWithEvents(ctx, q.CaseID)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := s.loadReleaseGlobalSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"updated", "unchanged"} {
		status, err := s.ResyncReleasePR(ctx, r.ReleaseID, "operator", q)
		if err != nil || status != want {
			t.Fatal(status, err)
		}
	}
	after, events, err := s.LoadCaseWithEvents(ctx, q.CaseID)
	if err != nil || len(events) != len(evs)+1 || len(after.PullRequests) != 1 || after.PullRequests[0].BaseBranch != r.ReleaseBranch || after.PullRequests[0].HeadSHA != q.ExpectedHead || !reflect.DeepEqual(before.Decisions, after.Decisions) {
		t.Fatal(after, err)
	}
	current, err := s.loadReleaseGlobalSnapshot(ctx)
	if err != nil || !reflect.DeepEqual(snap.releases, current.releases) {
		t.Fatal("changed release", err)
	}
	if err = s.checkTransferredPR(ctx, r.ReleaseID, pr); err == nil {
		t.Fatal("verification before resync reused")
	}
	f.prs[q.Number] = f.live
	if res := s.AutoMergeReleasePRs(ctx, r.ReleaseID, "", "manager"); len(f.mergedLog) != 0 || len(res.SkippedPRs) == 0 || res.SkippedPRs[0].Reason != "release_changed" {
		t.Fatal(res)
	}
	verify()
	if err = s.checkTransferredPR(ctx, r.ReleaseID, pr); err != nil {
		t.Fatal(err)
	}
	next := strings.Repeat("e", 40)
	f.mergeSHA = next
	if _, err = s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{CandidateSHA: &next}); err != nil {
		t.Fatal(err)
	}
	if err = s.checkTransferredPR(ctx, r.ReleaseID, pr); err == nil {
		t.Fatal("new candidate trusted")
	}
	f.live.BaseSHA = next
	q.Candidate, q.PreviousBase, q.PreviousHead = next, r.ReleaseBranch, q.ExpectedHead
	if status, e := s.ResyncReleasePR(ctx, r.ReleaseID, "operator", q); e != nil || status != "updated" {
		t.Fatal(status, e)
	}
	if err = s.checkTransferredPR(ctx, r.ReleaseID, pr); err == nil {
		t.Fatal("rebound candidate trusted before verification")
	}
	verify()
	if err = s.checkTransferredPR(ctx, r.ReleaseID, pr); err != nil {
		t.Fatal(err)
	}
}

func TestResyncReleasePRRejects(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"fork", "remote_target_mismatch"},
		{"number", "remote_target_mismatch"},
		{"head", "remote_target_mismatch"},
		{"base", "remote_target_mismatch"},
		{"closed", "remote_target_mismatch"},
		{"dirty", "branch_conflict"},
		{"unknown", "mergeability_unconfirmed"},
		{"lag", "remote_refs_inconsistent"},
		{"remote_move", "remote_revision_changed"},
		{"old_link", "case_link_changed"},
		{"candidate", "release_target_mismatch"},
		{"pin", "pinned_sha_drift"},
		{"case_race", "case_or_release_changed"},
		{"release_race", "case_or_release_changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s, f, r, q := resyncFixture(t)
			next := strings.Repeat("e", 40)
			switch tc.name {
			case "fork":
				f.live.HeadRepo = "other/repo"
			case "number":
				f.live.Number++
			case "head":
				f.live.HeadRef = "other"
			case "base":
				f.live.BaseRef = "main"
			case "closed":
				f.live.State = "closed"
			case "dirty":
				no := false
				f.live.Mergeable = &no
				f.live.MergeableState = "dirty"
			case "unknown":
				f.live.Mergeable = nil
			case "lag":
				f.head = next
			case "remote_move":
				f.beforeSecond = func() { f.live.HeadSHA = next }
			case "old_link":
				q.PreviousHead = next
			case "candidate":
				q.Candidate = next
			case "pin":
				if _, e := s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{HasPinnedPRs: true, PinnedPRs: []delivery.PinnedReleasePR{{Repo: q.Repo, Number: q.Number, HeadSHA: next}}}); e != nil {
					t.Fatal(e)
				}
			case "case_race":
				f.beforeSecond = func() {
					if _, e := s.store.AppendCase(ctx, q.CaseID, ledger.Event{Type: ledger.CaseRetryUpdated, CaseID: q.CaseID, Zone: r.Zone, Data: json.RawMessage("{}")}); e != nil {
						t.Fatal(e)
					}
				}
			case "release_race":
				f.beforeSecond = func() {
					if _, e := s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{HasPinnedPRs: true, PinnedPRs: []delivery.PinnedReleasePR{{Repo: q.Repo, Number: q.Number, HeadSHA: next}}}); e != nil {
						t.Fatal(e)
					}
				}
			}
			_, err := s.ResyncReleasePR(ctx, r.ReleaseID, "manager", q)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %s, got %v", tc.want, err)
			}
			c, e := s.LoadCase(ctx, q.CaseID)
			if e != nil || len(c.PullRequests) != 1 || c.PullRequests[0].BaseBranch != testDedicatedBranch || len(f.mergedLog) > 0 {
				t.Fatal(c, e)
			}
		})
	}
}
