package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type widgetCase struct{ *widgetActions }

func (f *widgetCase) CreatePullRequest(ctx context.Context, req port.CreatePRRequest) (port.CreatedPR, error) {
	pr, err := f.fakeBackMergeConnector.CreatePullRequest(ctx, req)
	live := f.prs[pr.Number]
	live.HeadRepo = f.target
	live.HeadSHA = f.head
	live.Body = req.Body
	live.BaseSHA = strings.Repeat("b", 40)
	live.MergeableState = "clean"
	f.prs[pr.Number] = live
	return pr, err
}
func (f *widgetCase) GetPullRequestDetail(ctx context.Context, n int) (port.GitHubPRDetail, error) {
	return f.fakeReleasePRConnector.GetPullRequestDetail(ctx, n)
}
func (f *widgetCase) CompareRefs(ctx context.Context, base, head string) (port.GitHubCompareResult, error) {
	if base == "develop" && !f.reflected {
		return port.GitHubCompareResult{Status: "ahead", AheadBy: 1}, nil
	}
	if head == "develop" {
		return port.GitHubCompareResult{Status: "ahead", AheadBy: 1}, nil
	}
	return port.GitHubCompareResult{Status: "behind", BehindBy: 1}, nil
}

type widgetActions struct {
	actionFake
	checks    int
	automatic bool
	revoked   bool
}

func (f *widgetActions) AllowsPublicPush() bool { return f.allowPush }
func (f *widgetActions) AutoPR() bool           { return f.automatic }
func (f *widgetActions) CheckBackMergePolicy(context.Context, delivery.BackMergePolicy) error {
	f.checks++
	if f.revoked {
		return errors.New("policy unavailable")
	}
	return nil
}
func (f *widgetActions) GetPullRequestDetail(ctx context.Context, n int) (port.GitHubPRDetail, error) {
	d, e := f.actionFake.GetPullRequestDetail(ctx, n)
	d.HeadRepo = f.target
	d.HeadRef = "ship/v2"
	d.BaseRef = "develop"
	return d, e
}

func TestProjectBackMergePolicy(t *testing.T) {
	for _, tc := range []struct {
		mode, usage           string
		auto, denied, blocked bool
	}{
		{"disabled", "forbidden", false, false, false}, {"disabled", "allowed", true, false, false},
		{"case", "allowed", false, false, false}, {"actions", "allowed", false, false, false},
		{"actions", "forbidden", true, false, true}, {"case", "forbidden", false, false, true},
		{"case-ci", "allowed", false, false, false}, {"actions-ci", "allowed", false, false, false},
		{"actions", "allowed", false, true, true}, {"", "allowed", true, false, true},
	} {
		t.Run(tc.mode+"-"+tc.usage, func(t *testing.T) {
			strict := strings.HasSuffix(tc.mode, "-ci")
			tc.mode = strings.TrimSuffix(tc.mode, "-ci")
			ctx := t.Context()
			store, e := jsonl.New(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			f := &widgetActions{automatic: tc.auto}
			f.name, f.target, f.allowPush, f.head = "gh", "example/widget", !tc.denied, strings.Repeat("a", 40)
			verified := &verifiedCase{widgetCase: &widgetCase{f}}
			restart := func() *Service {
				var connector port.ExternalConnector = f
				if tc.mode == "case" {
					connector = &widgetCase{f}
					if strict {
						connector = verified
					}
				}
				return NewService(store, nil).WithDeploymentTier("hybrid-zones").WithConnectors(map[string]port.ExternalConnector{"gh": connector})
			}
			s := restart()
			p := delivery.Project{Policy: &delivery.ReleasePolicy{ReleaseBranchPrefix: "ship/"}, ProjectID: "widget", RepoID: "widget", Zone: zone.Secure, CIConnector: "gh", DefaultBranch: "develop", BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: tc.mode, PRUsage: tc.usage, BackMergeMethod: "merge", BackMergeWorkflow: "sync.yml", BackMergeCI: "verify.yml", BackMergeCheck: "quality-check"}}
			if strict {
				p.BackMergeVerification = delivery.BackMergeNervCI
				if tc.mode == "case" {
					p.BackMergeWorkflow = ""
				}
			}
			s.WithProjects(map[string]delivery.Project{"widget": p})
			r := delivery.Release{ProjectID: "widget", ReleaseID: "REL-2026.12.28-v2", Version: "v2.0.0", Title: "widget", Zone: zone.Secure, TargetRepoID: "widget", BaseBranch: "develop", ReleaseBranch: "ship/v2", TestSchedule: []delivery.TestMilestone{{MilestoneID: "gate", Title: "CI", Status: delivery.MilestonePassed, VerifiedSHA: f.head}}, Deployment: delivery.DeploymentPlan{Connector: "gh", Environment: delivery.EnvStaging, CandidateSHA: f.head, RollbackRef: "v1"}}
			_, err := s.PlanRelease(ctx, r)
			if (err != nil) != tc.blocked {
				t.Fatalf("blocked=%v err=%v", tc.blocked, err)
			}
			if f.dispatch != 0 || len(f.createdPRs) > 0 {
				t.Fatal("write during preflight")
			}
			if tc.blocked {
				return
			}
			current := readBackMergeRelease(t, s, r)
			if q := current.BackMergePolicy; q == nil || q.AutoPR != tc.auto || q.BackMergeMode != tc.mode {
				t.Fatal(q)
			}
			if tc.mode == "case" {
				if s.useBackMergeActions(current) || backMergeCaseID(current) == "" || f.checks != 1 {
					t.Fatal("case routing")
				}
				f.mergeSHA = strings.Repeat("c", 40)
				f.revoked = true
				if result := restart().BackMergeReleasedBranchToMain(ctx, current); result.Error == "" || len(f.createdPRs) != 0 {
					t.Fatal("policy drift", result)
				}
				f.revoked = false
				if strict {
					for _, failure := range []string{"ci_running", "ci_failed", "ci_unknown", "head", "base", "tip"} {
						verified.failure = failure
						result := restart().runBackMerge(ctx, current, true)
						if result.Merged || result.SkippedReason != "waiting" || len(f.mergedLog) != 0 || len(f.createdPRs) != 1 {
							t.Fatal(failure, result)
						}
						pr := f.prs[result.PRNumber]
						pr.HeadSHA = f.head
						pr.BaseSHA = strings.Repeat("b", 40)
						f.prs[result.PRNumber] = pr
					}
					verified.failure = ""
				}
				for range 2 {
					result := restart().runBackMerge(ctx, current, true)
					if !result.Merged || len(f.createdPRs) != 1 || len(f.mergedLog) != 1 || f.dispatch != 0 {
						t.Fatal(result, len(f.createdPRs), len(f.mergedLog))
					}
					f.reflected = true
				}
				return
			}
			got, err := s.DeployRelease(ctx, r.ReleaseID, f.head)
			if err != nil {
				t.Fatal(err)
			}
			if tc.mode == "disabled" {
				if got.State != delivery.ReleaseReleased || got.BackMergeCaseID != "" || got.BackMerge != nil || f.checks != 0 || f.dispatch != 0 || len(f.createdPRs) != 0 {
					t.Fatal(got.State, got.BackMerge, f.checks, f.dispatch)
				}
				return
			}
			if got.BackMerge == nil || !gateMatches(got, *got.BackMerge) || got.BackMerge.CheckName() != "quality-check" {
				t.Fatal(got.BackMerge)
			}
			forged := *got.BackMerge
			if strict {
				if forged.Verification != delivery.BackMergeNervCI {
					t.Fatal("verification lost")
				}
				forged.Verification = ""
				if gateMatches(got, forged) {
					t.Fatal("verification drift")
				}
				forged = *got.BackMerge
			}
			forged.Repo = "other/widget"
			if gateMatches(got, forged) {
				t.Fatal("repository drift")
			}
			step := func(status string) {
				t.Helper()
				s = restart()
				f.status = status
				if err := s.stepBackMerge(ctx, readBackMergeRelease(t, s, r), true); err != nil {
					t.Fatal(err)
				}
			}
			f.revoked = true
			step("")
			if f.dispatch != 0 || readBackMergeRelease(t, s, r).BackMerge.Status != "policy_unavailable" {
				t.Fatal("dispatch despite policy drift")
			}
			f.revoked = false
			step("")
			step("ci_running")
			step("approval")
			s.wakeBackMerge(ctx, "gh", "pull_request_review", []byte(`{"repository":{"full_name":"other/widget"},"pull_request":{"number":1058,"base":{"ref":"develop"}}}`))
			if f.dispatch != 1 {
				t.Fatal(f.dispatch)
			}
			step("ready")
			step("merged")
			if readBackMergeRelease(t, s, r).State != delivery.ReleaseBackMerging {
				t.Fatal("unconfirmed merge")
			}
			f.reflected = true
			step("merged")
			if final := readBackMergeRelease(t, s, r); final.State != delivery.ReleaseReleased || f.dispatch != 2 || len(final.BackMergeRuns) != 2 {
				t.Fatal(final.BackMerge, f.dispatch)
			}
		})
	}
}

type verifiedCase struct {
	*widgetCase
	failure string
}

func (f *verifiedCase) BranchHead(ctx context.Context, branch string) (string, error) {
	if branch == "develop" && f.failure != "tip" {
		return strings.Repeat("b", 40), nil
	}
	return f.head, nil
}
func (f *verifiedCase) VerifyBackMergeCI(ctx context.Context, p delivery.BackMergePolicy, pr port.GitHubPRDetail) error {
	if p.BackMergeCI != "verify.yml" || p.BackMergeCheck != "quality-check" || pr.HeadSHA != f.head {
		return errors.New("binding_error")
	}
	switch f.failure {
	case "head":
		pr.HeadSHA = strings.Repeat("e", 40)
	case "base":
		pr.BaseSHA = strings.Repeat("f", 40)
	case "", "tip":
		return nil
	default:
		return errors.New(f.failure)
	}
	f.prs[pr.Number] = pr
	return nil
}
