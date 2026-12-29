package app

import (
	"context"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestCustomReleasePRFilter(t *testing.T) {
	r := delivery.Release{ReleaseBranch: "rc/2", Policy: &delivery.ReleasePolicy{ReleaseBranchPrefix: "rc/"}}
	impl := delivery.ReleasePRStatus{CaseID: "C", Repo: "example/widget", HeadBranch: "nerv/c", BaseBranch: "rc/2"}
	old := delivery.ReleasePRStatus{CaseID: impl.CaseID, Repo: impl.Repo, HeadBranch: "rc/1", BaseBranch: "main", HeadSHA: "sha", BaseMismatch: true, State: "open", Error: branchMismatch("main", "rc/2").Error()}
	for _, field := range []string{"old", "pin", "repo", "error", "namespace", "case"} {
		pr := old
		switch field {
		case "pin":
			pr.PinnedHeadSHA = "sha"
		case "repo":
			pr.Repo = "other/widget"
		case "error":
			pr.Error = "lookup failed"
		case "namespace":
			pr.HeadBranch = "release/v1"
		case "case":
			pr.CaseID = "D"
		}
		got := filterReleasePRItemsByBranch([]delivery.ReleasePRStatus{impl, pr}, r)
		if (len(got) == 1) != (field == "old") {
			t.Fatal(field, got)
		}
	}
}

type scopedReleaseCell struct {
	*fakePRCellProvider
	calls int
}

func (p *scopedReleaseCell) EnsureRemoteReleaseBranch(ctx context.Context, repo, head, base, token string) (string, error) {
	p.calls++
	if !port.ReleaseBranchAllowed(ctx, repo, head, base) || port.ReleaseBranchAllowed(ctx, repo, "release/other", base) {
		return "", branchMismatch(head, base)
	}
	return strings.Repeat("a", 40), nil
}

func TestCustomReleasePlanAndPeer(t *testing.T) {
	for _, branch := range []string{"rc/1.2", "auto", "direct", "release/v1", "main", "rc/.hidden", "rc/x.lock", "rc/1/", "refs/tags/rc/1"} {
		t.Run(branch, func(t *testing.T) {
			ctx := t.Context()
			s, _, r := newBranchGuardFixture(t)
			cells := &scopedReleaseCell{fakePRCellProvider: &fakePRCellProvider{slug: "org/repo"}}
			s.cells = cells
			conn := &fakePRConnector{name: "gh", target: cells.slug, autoPR: true, allowPush: true}
			s.WithConnectors(map[string]port.ExternalConnector{"gh": conn})
			p := delivery.Project{ProjectID: "widget", Zone: zone.Secure, RepoID: "repo", CIConnector: "gh", DefaultBranch: "main", Policy: &delivery.ReleasePolicy{ReleaseBranchPrefix: "rc/"}, BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}}
			s.WithProjects(map[string]delivery.Project{"widget": p})
			r.ReleaseID = "REL-CUSTOM"
			r.TargetRepoID = "repo"
			r.ProjectID = "widget"
			r.Policy = nil
			r.ReleaseBranch = branch
			r.IncludedCases = nil
			r.Deployment.CandidateSHA = ""
			_, err := s.PlanRelease(ctx, r)
			if branch != "rc/1.2" && branch != "auto" && branch != "direct" {
				if err == nil || cells.calls != 0 {
					t.Fatal(err, cells.calls)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			rels, err := s.ListReleases(ctx, zone.Secure)
			if err != nil {
				t.Fatal(err)
			}
			saved := rels[r.ReleaseID]
			want := branch
			if branch == "auto" {
				want = "rc/9.1"
			}
			if branch == "direct" {
				want = ""
			}
			if saved.ReleaseBranch != want || (want == "" && cells.calls != 0) || (want != "" && cells.calls != 1) {
				t.Fatal(saved.ReleaseBranch, cells.calls)
			}
			other := "release/other"
			if _, err = s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{ReleaseBranch: &other}); err == nil {
				t.Fatal("unapproved edit")
			}
			parent, err := s.OpenCase(ctx, "CASE-CUSTOM", "custom", zone.Secure, 45, 2)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{HasCases: true, IncludedCases: []string{parent.ID}}); err != nil {
				t.Fatal(err)
			}
			g := peerGroup{svc: s, c: parent}
			child, err := g.ensureChild(ctx, PeerWork{ChildCase: "CASE-peer-custom", To: "ui", Request: "repair"})
			if err != nil {
				t.Fatal(err)
			}
			if want == "" {
				want = "main"
			}
			if got, err := s.caseBranch(ctx, child, "repo", ""); err != nil || got != want {
				t.Fatal(got, err)
			}
			if _, err = s.caseBranch(ctx, child, "repo", "rc/other"); err == nil {
				t.Fatal("peer override")
			}
			seat := archetype.Seat{SeatID: "dev", Zone: zone.Secure, RepoID: "repo"}
			wc := port.Cell{RepoBacked: true, RepoID: "repo", HeadSHA: strings.Repeat("b", 40)}
			if _, err := s.deliverCasePR(ctx, parent, seat, "sess", "solve", wc, "rc/other", "", conn, conn); err == nil || cells.pushedBranch != "" {
				t.Fatal("unexpected push", err)
			}
			if _, err := s.deliverCasePR(ctx, parent, seat, "sess", "solve", wc, want, "", conn, conn); err != nil || conn.lastReq.BaseBranch != want || cells.pushedSHA != wc.HeadSHA {
				t.Fatal("auto PR", err, conn.lastReq)
			}

		})
	}
}
