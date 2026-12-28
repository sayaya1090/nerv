package web

import (
	"context"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type stubWebCIConnector struct {
	port.ExternalConnector
	name   string
	repo   string
	z      zone.Zone
	checks []delivery.CIWorkflowCheck
}

func (s *stubWebCIConnector) Name() string                { return s.name }
func (s *stubWebCIConnector) Provider() string            { return "github" }
func (s *stubWebCIConnector) Target() string              { return s.repo }
func (s *stubWebCIConnector) Zone() zone.Zone             { return s.z }
func (s *stubWebCIConnector) EndpointOrigin() string      { return "http://127.0.0.1" }
func (s *stubWebCIConnector) AllowsPublicPush() bool      { return true }
func (s *stubWebCIConnector) RequiredWorkflows() []string { return nil }
func (s *stubWebCIConnector) FetchOpenItems(context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (s *stubWebCIConnector) PushGovernanceStatus(context.Context, port.ExternalStatusPush) error {
	return nil
}
func (s *stubWebCIConnector) FetchCommitCIStatus(context.Context, string, []string) ([]delivery.CIWorkflowCheck, error) {
	return s.checks, nil
}

func TestReleaseHasActiveCITests_ObserveFailedAndPending(t *testing.T) {
	t.Parallel()
	const sha = "a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2"
	rel := delivery.Release{
		ReleaseID: "REL-OBS-1",
		State:     delivery.ReleaseTesting,
		TargetIDs: []string{"magi-staging", "magi-production"},
		StageUpstreams: map[string][]string{
			"magi-production": {"magi-staging"},
		},
		Deployment: delivery.DeploymentPlan{CandidateSHA: sha},
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID: "ms-ci",
				StageID:     "magi-staging",
				Workflow:    "ci.yml",
				Trigger:     "observe",
				Status:      delivery.MilestoneFailed,
			},
			{
				MilestoneID: "ms-prod",
				StageID:     "magi-production",
				Workflow:    "release.yml",
				Trigger:     "dispatch",
				Status:      delivery.MilestonePending,
			},
		},
	}
	if !releaseHasActiveCITests(rel) {
		t.Fatal("expected observe-mode failed milestone to keep CI watcher active for manual GitHub re-runs")
	}

	rel.TestSchedule[0].Status = delivery.MilestonePending
	if !releaseHasActiveCITests(rel) {
		t.Fatal("expected observe-mode pending milestone to keep CI watcher active")
	}

	rel.TestSchedule[0].Status = delivery.MilestonePassed
	if releaseHasActiveCITests(rel) {
		t.Fatal("expected passed observe milestone with blocked undispatched downstream stage to stop CI watcher")
	}
}

func TestReleaseExternalFingerprint_TracksDispatchAndStageChanges(t *testing.T) {
	t.Parallel()
	const sha = "a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2"
	rel := delivery.Release{
		ReleaseID:  "REL-FP-1",
		State:      delivery.ReleaseTesting,
		Deployment: delivery.DeploymentPlan{CandidateSHA: sha},
		TestDispatches: map[string]delivery.TestDispatch{
			"magi-production:release.yml": {
				State:        "accepted",
				CandidateSHA: sha,
			},
		},
		StageStates: map[string]delivery.ReleaseState{
			"magi-staging": delivery.ReleaseTesting,
		},
	}
	fp1 := releaseExternalFingerprint(rel, false)

	rel.TestDispatches["magi-production:release.yml"] = delivery.TestDispatch{
		State:        "observed",
		CandidateSHA: sha,
		RunID:        "48466320282",
	}
	fp2 := releaseExternalFingerprint(rel, false)
	if fp1 == fp2 {
		t.Fatalf("expected fingerprint to change when dispatch transitions accepted -> observed with run_id")
	}

	rel.StageStates["magi-staging"] = delivery.ReleaseReleased
	fp3 := releaseExternalFingerprint(rel, false)
	if fp2 == fp3 {
		t.Fatalf("expected fingerprint to change when stage state transitions to released")
	}
}

func TestIsDeployApprovalApproved_DistinguishesPendingVsApproved(t *testing.T) {
	t.Parallel()
	const sha = "a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2"
	rel := delivery.Release{
		ReleaseID: "REL-BANNER-1",
		Deployment: delivery.DeploymentPlan{
			CandidateSHA:     sha,
			DeployDecisionID: "dec_deploy_REL-BANNER-1",
		},
	}

	// 1. Pending in inbox (not yet approved): requested=true, approved=false
	pending := map[string]bool{"dec_deploy_REL-BANNER-1": true}
	if !isDeployApprovalRequested(rel, pending, nil) {
		t.Fatal("expected requested=true for pending decision")
	}
	if isDeployApprovalApproved(rel, nil) {
		t.Fatal("expected approved=false for pending decision")
	}

	// 2. Approved (unconsumed, even if another milestone still blocks deploy): requested=true, approved=true
	approved := map[string]delivery.VerifiedDecision{
		"dec_deploy_REL-BANNER-1": {
			DecisionID:     "dec_deploy_REL-BANNER-1",
			Kind:           string(caseflow.KindDeployApprove),
			SelectedOption: "approve_deploy",
			TargetSHA:      sha,
		},
	}
	if !isDeployApprovalRequested(rel, nil, approved) {
		t.Fatal("expected requested=true for approved unconsumed decision")
	}
	if !isDeployApprovalApproved(rel, approved) {
		t.Fatal("expected approved=true for approved unconsumed decision")
	}

	// 3. Consumed: requested=false, approved=false
	consumed := map[string]delivery.VerifiedDecision{
		"dec_deploy_REL-BANNER-1": {
			DecisionID:       "dec_deploy_REL-BANNER-1",
			Kind:             string(caseflow.KindDeployApprove),
			SelectedOption:   "approve_deploy",
			TargetSHA:        sha,
			ConsumedByEntity: "REL-BANNER-1",
		},
	}
	if isDeployApprovalRequested(rel, nil, consumed) || isDeployApprovalApproved(rel, consumed) {
		t.Fatal("expected both requested and approved to be false once consumed")
	}
}

func TestReconcileReleaseCIAndPromote_ObserveRerunUnblocksProdDispatch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const sha = "a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2"
	ciChecks := []delivery.CIWorkflowCheck{
		{
			Provider:    "github",
			Repo:        "sayaya1090/magi",
			Workflow:    "ci.yml",
			CommitSHA:   sha,
			Status:      delivery.CIStatusPassed,
			RunID:       "48466300002",
			RunURL:      "https://github.com/sayaya1090/magi/actions/runs/48466300002",
			CompletedAt: "2026-12-10T12:00:00Z",
		},
		{
			Provider:    "github",
			Repo:        "sayaya1090/magi",
			Workflow:    "release.yml",
			CommitSHA:   sha,
			Status:      delivery.CIStatusPassed,
			RunID:       "48466320282",
			RunURL:      "https://github.com/sayaya1090/magi/actions/runs/48466320282",
			CompletedAt: "2026-12-10T12:05:00Z",
		},
	}
	svc := app.NewService(st, declass.New()).WithConnectors(map[string]port.ExternalConnector{
		"github-magi": &stubWebCIConnector{
			name:   "github-magi",
			repo:   "sayaya1090/magi",
			z:      zone.Secure,
			checks: ciChecks,
		},
	})
	srv := &Server{
		svc:            svc,
		store:          st,
		releaseWatcher: newReleaseWatcher(defaultReleaseExternalCacheTTL),
	}

	if _, err := svc.UpsertProject(ctx, delivery.Project{
		BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "magi-staging",
		Name:               "MAGI Staging",
		Zone:               zone.Secure,
		RepoID:             "magi",
		DefaultEnvironment: delivery.EnvStaging,
		CIConnector:        "github-magi",
		Milestones: []delivery.ProjectMilestoneSpec{
			{MilestoneID: "ms-ci", Title: "CI", Workflow: "ci.yml", Trigger: "observe"},
		},
	}); err != nil {
		t.Fatalf("upsert staging project: %v", err)
	}
	if _, err := svc.UpsertProject(ctx, delivery.Project{
		BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "magi-production",
		Name:               "MAGI Production",
		Zone:               zone.Secure,
		RepoID:             "magi",
		DefaultEnvironment: delivery.EnvProduction,
		CIConnector:        "github-magi",
		UpstreamTargets:    []string{"magi-staging"},
		Milestones: []delivery.ProjectMilestoneSpec{
			{MilestoneID: "ms-goreleaser", Title: "GoReleaser", Workflow: "release.yml", Trigger: "dispatch"},
		},
	}); err != nil {
		t.Fatalf("upsert prod project: %v", err)
	}

	rel := delivery.Release{
		ReleaseID:     "REL-v0.43.0",
		ReleaseBranch: "none",
		Version:       "v0.43.0",
		Title:         "MAGI v0.43.0",
		Zone:          zone.Secure,
		ProjectID:     "magi-production",
		TargetIDs:     []string{"magi-staging", "magi-production"},
		StageUpstreams: map[string][]string{
			"magi-production": {"magi-staging"},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvProduction,
			CandidateSHA: sha,
			RollbackRef:  "v0.42.0",
			Connector:    "github-magi",
		},
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID: "ms-ci",
				StageID:     "magi-staging",
				Title:       "CI",
				Workflow:    "ci.yml",
				Trigger:     "observe",
				Status:      delivery.MilestonePending,
			},
			{
				MilestoneID: "ms-goreleaser",
				StageID:     "magi-production",
				Title:       "GoReleaser",
				Workflow:    "release.yml",
				Trigger:     "dispatch",
				Status:      delivery.MilestonePending,
			},
		},
		TestDispatches: map[string]delivery.TestDispatch{
			"magi-production:release.yml": {
				State:        "observed",
				CandidateSHA: sha,
				RunID:        "48466320282",
			},
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatalf("ListReleases: %v", err)
	}
	cur := rels["REL-v0.43.0"]
	cur.TestDispatches = rel.TestDispatches

	ciRep := &delivery.ReleaseCIReport{
		Connector:    "github-magi",
		Repo:         "sayaya1090/magi",
		CandidateSHA: sha,
		Checks: []delivery.CIWorkflowCheck{
			{
				Provider:    "github",
				Repo:        "sayaya1090/magi",
				Workflow:    "ci.yml",
				CommitSHA:   sha,
				Status:      delivery.CIStatusPassed,
				RunID:       "48466300002",
				RunURL:      "https://github.com/sayaya1090/magi/actions/runs/48466300002",
				CompletedAt: "2026-12-10T12:00:00Z",
			},
			{
				Provider:    "github",
				Repo:        "sayaya1090/magi",
				Workflow:    "release.yml",
				CommitSHA:   sha,
				Status:      delivery.CIStatusPassed,
				RunID:       "48466320282",
				RunURL:      "https://github.com/sayaya1090/magi/actions/runs/48466320282",
				CompletedAt: "2026-12-10T12:05:00Z",
			},
		},
	}

	srv.reconcileReleaseCIAndPromote(ctx, &cur, ciRep, zone.Secure)

	if cur.StageStates["magi-staging"] != delivery.ReleaseReleased {
		t.Fatalf("expected magi-staging auto-promoted to released, got %+v", cur.StageStates)
	}
	// Note: TestDispatches wasn't persisted via ledger in this setup, so re-project with dispatch receipt to verify unblocked prod projection.
	cur.TestDispatches = rel.TestDispatches
	cur.ProjectCIMilestones(ciRep)
	if cur.TestSchedule[1].Status != delivery.MilestonePassed {
		t.Fatalf("expected magi-production goreleaser passed once magi-staging auto-promoted, got %s", cur.TestSchedule[1].Status)
	}
}

func TestReconcileReleaseCIAndPromote_AutoQueuesFailureTriageIdempotentlyWithoutWatcher(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())

	svc.WithProjects(map[string]delivery.Project{"nerv-staging": {Zone: zone.Secure, BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}}})
	sha := "761243a162b39302d6cb4e7d15a2606b36ef472a"
	rel := delivery.Release{
		ReleaseID:   "REL-825-FAIL",
		ProjectID:   "nerv-staging",
		TargetIDs:   []string{"nerv-staging", "nerv-prod"},
		Version:     "v0.10.92",
		Title:       "NERV v0.10.92",
		Zone:        zone.Secure,
		State:       delivery.ReleaseTesting,
		StageStates: map[string]delivery.ReleaseState{"nerv-staging": delivery.ReleaseTesting, "nerv-prod": delivery.ReleasePlanning},
		Deployment: delivery.DeploymentPlan{
			Mode:         "record",
			Environment:  "staging",
			CandidateSHA: sha,
			RollbackRef:  "v0.10.91",
			Connector:    "github-nerv",
		},
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID: "console-build",
				StageID:     "nerv-staging",
				Title:       "Go 테스트(-race) · GWT 콘솔 빌드",
				Mode:        "ci_auto",
				Workflow:    "ci.yml",
				Status:      delivery.MilestonePending,
			},
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatal(err)
	}
	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	cur := rels[rel.ReleaseID]

	// Server with no active watchReleaseTests background watcher: observing a failed workflow
	// via /api/releases (reconcileReleaseCIAndPromote) must still queue release_failure_triage once.
	srv := &Server{svc: svc}
	failedCIRep := &delivery.ReleaseCIReport{
		Connector:    "github-nerv",
		Repo:         "sayaya1090/nerv",
		CandidateSHA: sha,
		Checks: []delivery.CIWorkflowCheck{
			{
				Provider:    "github",
				Repo:        "sayaya1090/nerv",
				Workflow:    "ci.yml",
				CommitSHA:   sha,
				Status:      delivery.CIStatusFailed,
				RunID:       "520000001",
				RunURL:      "https://github.com/sayaya1090/nerv/actions/runs/520000001",
				CompletedAt: "2026-12-26T07:35:00Z",
			},
		},
	}

	// First observation: creates exactly 1 release_failure_triage card.
	srv.reconcileReleaseCIAndPromote(ctx, &cur, failedCIRep, zone.Secure)
	if cur.TestSchedule[0].Status != delivery.MilestoneFailed {
		t.Fatalf("expected console-build projected as failed, got %s", cur.TestSchedule[0].Status)
	}

	// Second observation (e.g. next /api/releases poll): must remain idempotent (no duplicate card).
	cur2 := rels[rel.ReleaseID]
	srv.reconcileReleaseCIAndPromote(ctx, &cur2, failedCIRep, zone.Secure)

	decs, err := svc.GlobalDecisions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var triageCount int
	for _, d := range decs {
		if d.Kind == caseflow.KindReleaseFailureTriage && d.RefID == "REL-825-FAIL:console-build" {
			triageCount++
		}
	}
	if triageCount != 1 {
		t.Fatalf("expected exactly 1 release_failure_triage decision card for REL-825-FAIL:console-build, got %d (all=%+v)", triageCount, decs)
	}
}
