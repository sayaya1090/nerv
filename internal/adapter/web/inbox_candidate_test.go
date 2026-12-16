package web

import (
	"testing"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
)

func TestResolveInboxDeployCandidate(t *testing.T) {
	t.Parallel()
	t.Run("single repo pinned SHA resolves identically for brief and CI", func(t *testing.T) {
		rel := delivery.Release{
			ReleaseID: "REL-1",
			Deployment: delivery.DeploymentPlan{
				CandidateSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			},
		}
		it := caseflow.DecisionItem{
			Kind:         caseflow.KindDeployApprove,
			RefID:        "REL-1",
			TargetSHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		}
		got := resolveInboxDeployCandidate(it, rel)
		if got.CandidateSHA != it.TargetSHA256 || got.CICommitSHA != it.TargetSHA256 || !got.CanInspectCI || got.CandidateBinding != "" {
			t.Fatalf("unexpected single-repo resolution: %+v", got)
		}
	})

	t.Run("multi-repo cand digest matching current release enables CI for release SHA", func(t *testing.T) {
		rel := delivery.Release{
			ReleaseID: "REL-MULTI",
			Deployment: delivery.DeploymentPlan{
				CandidateSHA: "1111111111111111111111111111111111111111",
				Candidates: []delivery.ReleaseCandidateTarget{
					{Repo: "nerv", CommitSHA: "1111111111111111111111111111111111111111"},
					{Repo: "magi", CommitSHA: "2222222222222222222222222222222222222222"},
				},
			},
		}
		binding := rel.Deployment.CandidateBindingHash()
		it := caseflow.DecisionItem{
			Kind:         caseflow.KindDeployApprove,
			RefID:        "REL-MULTI",
			TargetSHA256: binding,
			CandidateTargets: []caseflow.ApprovalCandidate{
				{Repo: "nerv", CommitSHA: "1111111111111111111111111111111111111111"},
				{Repo: "magi", CommitSHA: "2222222222222222222222222222222222222222"},
			},
		}
		got := resolveInboxDeployCandidate(it, rel)
		if got.CandidateSHA != "" || got.CandidateBinding != binding {
			t.Fatalf("expected binding %q and empty CandidateSHA, got %+v", binding, got)
		}
		if len(got.CandidateTargets) != 2 || !got.CanInspectCI || got.CICommitSHA != rel.Deployment.CandidateSHA {
			t.Fatalf("expected matching cand binding to allow CI lookup on %s, got %+v", rel.Deployment.CandidateSHA, got)
		}
	})

	t.Run("stale multi-repo cand digest disables CI lookup while keeping legacy evidence targets", func(t *testing.T) {
		rel := delivery.Release{
			ReleaseID: "REL-STALE",
			Deployment: delivery.DeploymentPlan{
				CandidateSHA: "9999999999999999999999999999999999999999",
				Candidates: []delivery.ReleaseCandidateTarget{
					{Repo: "nerv", CommitSHA: "9999999999999999999999999999999999999999"},
				},
			},
		}
		it := caseflow.DecisionItem{
			Kind:         caseflow.KindDeployApprove,
			RefID:        "REL-STALE",
			TargetSHA256: "cand:stale000000000000",
			TriedAndEvidence: []string{
				"candidate_target: nerv@aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa (artifact=sha256:1234)",
				"candidate_target: magi@bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			},
		}
		got := resolveInboxDeployCandidate(it, rel)
		if got.CanInspectCI || got.CICommitSHA != "" {
			t.Fatalf("stale cand digest must disable CI lookup, got %+v", got)
		}
		if got.CandidateBinding != "cand:stale000000000000" || len(got.CandidateTargets) != 2 {
			t.Fatalf("expected legacy evidence targets restored, got %+v", got)
		}
		if got.CandidateTargets[0].Repo != "nerv" || got.CandidateTargets[0].CommitSHA != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" ||
			got.CandidateTargets[1].Repo != "magi" || got.CandidateTargets[1].CommitSHA != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
			t.Fatalf("unexpected parsed targets: %+v", got.CandidateTargets)
		}
	})

	t.Run("empty candidate disables CI lookup", func(t *testing.T) {
		got := resolveInboxDeployCandidate(caseflow.DecisionItem{}, delivery.Release{})
		if got.CanInspectCI || got.CICommitSHA != "" || got.CandidateSHA != "" || got.CandidateBinding != "" {
			t.Fatalf("expected empty candidate resolution, got %+v", got)
		}
	})
}
