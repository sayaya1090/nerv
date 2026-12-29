package delivery_test

import (
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestFeedbackTaintIssueLifecycleAndReleaseReadiness(t *testing.T) {
	t.Parallel()
	// 1. External customer feedback is tainted AND propagates taint onto the linked Issue!
	fb := delivery.Feedback{
		FeedbackID: "fb_20261128_01",
		Channel:    delivery.ChannelCustomerPortal,
		OriginZone: zone.Open,
		Reporter:   "enterprise-customer-a",
		Summary:    "팀 좌석 30명 초과 시 결제 페이지 응답이 2초 이상 걸립니다.",
	}
	if !fb.IsTainted() {
		t.Fatal("expected external customer_portal feedback to be tainted by default")
	}
	fbMap := map[string]delivery.Feedback{fb.FeedbackID: fb}

	issues := map[string]delivery.Issue{
		"ISS-42": {
			IssueID:         "ISS-42",
			Title:           "팀 요금제 좌석 조회 N+1 지연",
			Kind:            "perf",
			Severity:        delivery.SeverityHigh,
			Status:          delivery.IssueInCase,
			Zone:            zone.Secure,
			FeedbackIDs:     []string{"fb_20261128_01"},
			ActiveCaseID:    "CASE-11",
			TargetReleaseID: "REL-2026.12.01",
		},
	}
	if !issues["ISS-42"].IsTainted(fbMap) {
		t.Fatal("expected Issue linked to tainted Feedback to inherit taint until cleared")
	}

	// Typo environment like "prod" must be rejected by ValidateRelease!
	badEnv := delivery.Release{
		ReleaseID:    "REL-BAD",
		Version:      "v1.0.0",
		Zone:         zone.Secure,
		TestSchedule: []delivery.TestMilestone{{MilestoneID: "u", Title: "u", Status: delivery.MilestonePassed}},
		Deployment:   delivery.DeploymentPlan{Environment: "prod", RollbackRef: "v0.9.0"},
	}
	if err := delivery.ValidateRelease(badEnv); err == nil {
		t.Fatal("expected ValidateRelease to reject non-canonical environment 'prod'")
	}

	rel := delivery.Release{
		ReleaseID:     "REL-2026.12.01",
		Version:       "v1.4.0",
		Title:         "팀 요금제 정식 출시 및 결제 지연 개선",
		Zone:          zone.Secure,
		State:         delivery.ReleaseTesting,
		FreezeDate:    "2026-12-01",
		ReleaseDate:   "2026-12-03",
		IncludedCases: []string{"CASE-11", "CASE-18"},
		IncludedIssue: []string{"ISS-42"},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "unit_regression", Title: "전체 단위/경합 회귀 테스트", OwnerSeat: "billing-api", PlannedDate: "2026-12-01", Status: delivery.MilestonePassed, ArtifactURI: "qa/unit-report@v1"},
			{MilestoneID: "staging_e2e", Title: "스테이징 통합 시나리오 검증", OwnerSeat: "qa-lead", PlannedDate: "2026-12-02", Status: delivery.MilestoneWaived, WaiveDecisionID: "dec_waive_01"},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:      delivery.EnvProduction,
			Strategy:         delivery.StrategyCanary,
			CandidateSHA:     "abc12345",
			RollbackRef:      "v1.3.2",
			DeployCaseID:     "CASE-18",
			DeployDecisionID: "dec_deploy_01",
		},
	}

	if err := delivery.ValidateRelease(rel); err != nil {
		t.Fatalf("ValidateRelease failed: %v", err)
	}

	// Without resolved approve_waive and approve_deploy decisions, BOTH waived milestone and prod deploy are blocked!
	rep := rel.CheckReadiness(issues, nil, time.Unix(1700000000, 0))
	if rep.Ready || len(rep.Blockers) != 3 {
		t.Fatalf("expected 3 blockers (unapproved waive, unresolved issue, unapproved prod deploy), got %+v", rep)
	}

	iss := issues["ISS-42"]
	iss.Status = delivery.IssueVerified
	issues["ISS-42"] = iss

	// Cross-release replay (RefID="REL-OTHER") or wrong Kind ("declassify") MUST NOT unlock readiness!
	forged := map[string]delivery.VerifiedDecision{
		"dec_waive_01":  {DecisionID: "dec_waive_01", CaseID: "CASE-18", Kind: "deploy_approve", RefID: "REL-OTHER:staging_e2e", SelectedOption: "approve_waive"},
		"dec_deploy_01": {DecisionID: "dec_deploy_01", CaseID: "CASE-18", Kind: "declassify", RefID: "REL-2026.12.01", SelectedOption: "approve_deploy"},
	}
	if badRep := rel.CheckReadiness(issues, forged, time.Unix(1700000000, 0)); badRep.Ready || len(badRep.Blockers) != 2 {
		t.Fatalf("expected wrong RefID / wrong Kind approvals to be rejected, got %+v", badRep)
	}

	// Mismatched candidate SHA on deploy_approve MUST NOT unlock readiness!
	mismatchDec := map[string]delivery.VerifiedDecision{
		"dec_waive_01":  {DecisionID: "dec_waive_01", CaseID: "CASE-18", Kind: "milestone_waive", RefID: "REL-2026.12.01:staging_e2e", SelectedOption: "approve_waive"},
		"dec_deploy_01": {DecisionID: "dec_deploy_01", CaseID: "CASE-18", Kind: "deploy_approve", RefID: "REL-2026.12.01", TargetSHA: "other_sha_999", SelectedOption: "approve_deploy"},
	}
	if swRep := rel.CheckReadiness(issues, mismatchDec, time.Unix(1700000000, 0)); swRep.Ready {
		t.Fatalf("expected mismatched TargetSHA approval to be rejected, got %+v", swRep)
	}

	// Authentic target-bound + candidate_sha-bound, unconsumed decisions -> Ready!
	decisions := map[string]delivery.VerifiedDecision{
		"dec_waive_01":  {DecisionID: "dec_waive_01", CaseID: "CASE-18", Kind: "milestone_waive", RefID: "REL-2026.12.01:staging_e2e", SelectedOption: "approve_waive"},
		"dec_deploy_01": {DecisionID: "dec_deploy_01", CaseID: "CASE-18", Kind: "deploy_approve", RefID: "REL-2026.12.01", TargetSHA: "abc12345", SelectedOption: "approve_deploy"},
	}

	repReady := rel.CheckReadiness(issues, decisions, time.Unix(1700000000, 0))
	if !repReady.Ready || repReady.MilestonesPassed != 2 {
		t.Fatalf("expected release ready with 2/2 milestones after target-bound approvals, got %+v", repReady)
	}

	// Once consumed by another release, replay MUST be blocked!
	decisions["dec_deploy_01"] = delivery.VerifiedDecision{
		DecisionID: "dec_deploy_01", CaseID: "CASE-18", Kind: "deploy_approve",
		RefID: "REL-2026.12.01", TargetSHA: "abc12345", SelectedOption: "approve_deploy", ConsumedByEntity: "REL-2026.11.01",
	}
	if replayed := rel.CheckReadiness(issues, decisions, time.Unix(1700000000, 0)); replayed.Ready {
		t.Fatalf("expected already-consumed deploy decision to be rejected, got %+v", replayed)
	}

	decisions["dec_deploy_01"] = delivery.VerifiedDecision{
		DecisionID: "dec_deploy_01", CaseID: "CASE-18", Kind: "deploy_approve",
		RefID: "REL-2026.12.01", TargetSHA: "abc12345", SelectedOption: "approve_deploy",
	}
	md := delivery.RenderReleaseMarkdown(rel, issues, decisions, time.Unix(1700000000, 0))
	if !strings.Contains(md, "v1.4.0") || !strings.Contains(md, "ISS-42") || !strings.Contains(md, "배포 준비 완료") {
		t.Fatalf("unexpected rendered markdown:\n%s", md)
	}
}

func TestProjectIssuesForZoneUnifiesListAndReleaseVisibility(t *testing.T) {
	t.Parallel()
	raw := map[string]delivery.Issue{
		// 1) open -> open Case & open Release: visible in both open and secure
		"ISS-OPEN-OPEN": {
			IssueID: "ISS-OPEN-OPEN", Title: "공개 케이스 연결 이슈", Kind: "bug",
			Severity: delivery.SeverityLow, Status: delivery.IssueInCase, Zone: zone.Open,
			ActiveCaseID: "CASE-OPEN-1", TargetReleaseID: "REL-OPEN-1",
		},
		// 2) open -> secure Case via secureCrossZoneCases (ActiveCaseID empty in open ledger) + secure TargetReleaseID
		"ISS-OPEN-SEC": {
			IssueID: "ISS-OPEN-SEC", Title: "비공개 케이스 연결 공개 이슈", Kind: "bug",
			Severity: delivery.SeverityMedium, Status: delivery.IssueTriaged, Zone: zone.Open,
			TargetReleaseID: "REL-SEC-1",
		},
		// 3) Legacy open ledger record that directly carried a secure Case ID + in_case status
		"ISS-LEGACY-DIRECT": {
			IssueID: "ISS-LEGACY-DIRECT", Title: "구버전 원장 직접 기록 이슈", Kind: "perf",
			Severity: delivery.SeverityHigh, Status: delivery.IssueInCase, Zone: zone.Open,
			ActiveCaseID: "CASE-SEC-LEGACY",
		},
		// 4) Pure secure issue: hidden from open viewers
		"ISS-SEC-ONLY": {
			IssueID: "ISS-SEC-ONLY", Title: "내부 전용 보안 이슈", Kind: "security",
			Severity: delivery.SeverityCritical, Status: delivery.IssueInCase, Zone: zone.Secure,
			ActiveCaseID: "CASE-SEC-9",
		},
	}
	openCases := map[string]bool{"CASE-OPEN-1": true}
	openRels := map[string]bool{"REL-OPEN-1": true}
	secBindings := map[string]string{"ISS-OPEN-SEC": "CASE-SEC-9"}

	openView := delivery.ProjectIssuesForZone(raw, zone.Open, openCases, openRels, secBindings)
	if _, leaked := openView["ISS-SEC-ONLY"]; leaked {
		t.Fatal("open projection leaked secure issue ISS-SEC-ONLY")
	}
	if got := openView["ISS-OPEN-OPEN"]; got.ActiveCaseID != "CASE-OPEN-1" || got.Status != delivery.IssueInCase || got.TargetReleaseID != "REL-OPEN-1" {
		t.Fatalf("expected open->open issue links preserved, got %+v", got)
	}
	if got := openView["ISS-OPEN-SEC"]; got.ActiveCaseID != "" || got.Status != delivery.IssueTriaged || got.TargetReleaseID != "" {
		t.Fatalf("expected open->secure binding and secure target release hidden in open view, got %+v", got)
	}
	if got := openView["ISS-LEGACY-DIRECT"]; got.ActiveCaseID != "" || got.Status != delivery.IssueTriaged {
		t.Fatalf("expected legacy secure ActiveCaseID stripped and status downgraded to triaged in open view, got %+v", got)
	}

	// Render an open Release Markdown from `openView` and verify zero secure Case IDs appear!
	openRel := delivery.Release{
		ReleaseID:     "REL-OPEN-1",
		Version:       "v1.0.0",
		Title:         "공개 릴리즈",
		Zone:          zone.Open,
		IncludedIssue: []string{"ISS-OPEN-OPEN", "ISS-OPEN-SEC", "ISS-LEGACY-DIRECT"},
		TestSchedule:  []delivery.TestMilestone{{MilestoneID: "m1", Title: "m1", Status: delivery.MilestonePassed}},
		Deployment:    delivery.DeploymentPlan{Environment: delivery.EnvStaging, Strategy: delivery.StrategyRolling, RollbackRef: "v0.9.0"},
	}
	openMD := delivery.RenderReleaseMarkdown(openRel, openView, nil, time.Unix(1700000000, 0))
	if strings.Contains(openMD, "CASE-SEC-9") || strings.Contains(openMD, "CASE-SEC-LEGACY") {
		t.Fatalf("open release markdown leaked secure Case ID:\n%s", openMD)
	}
	if !strings.Contains(openMD, "CASE-OPEN-1") {
		t.Fatalf("open release markdown lost valid open Case ID:\n%s", openMD)
	}

	// Secure projection restores cross-zone binding and upgrades status to `in_case`!
	secView := delivery.ProjectIssuesForZone(raw, zone.Secure, openCases, openRels, secBindings)
	if got := secView["ISS-OPEN-SEC"]; got.ActiveCaseID != "CASE-SEC-9" || got.Status != delivery.IssueInCase {
		t.Fatalf("expected secure projection to restore CASE-SEC-9 and in_case on ISS-OPEN-SEC, got %+v", got)
	}
	if _, ok := secView["ISS-SEC-ONLY"]; !ok {
		t.Fatal("expected secure projection to retain ISS-SEC-ONLY")
	}
}

func TestProjectCIMilestones_SkipsStalePreviousRunAfterRerun(t *testing.T) {
	t.Parallel()
	rel := delivery.Release{
		ReleaseID:    "REL-CI-1",
		TargetRepoID: "repo-1",
		TargetIDs:    []string{"st-stg", "st-prod"},
		Deployment:   delivery.DeploymentPlan{Connector: "github", CandidateSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "stg-ci", StageID: "st-stg", Title: "Staging CI", Workflow: "ci.yml", Status: delivery.MilestonePending},
			{MilestoneID: "prod-ci", StageID: "st-prod", Title: "Prod CI", Workflow: "ci.yml", Status: delivery.MilestonePending},
		},
		TestDispatches: map[string]delivery.TestDispatch{
			"st-stg:ci.yml":  {CandidateSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", PreviousRun: "run-100"},
			"st-prod:ci.yml": {CandidateSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", PreviousRun: "run-200"},
		},
	}

	// Only stale PreviousRun exists: stg-ci must remain pending (awaiting new run), NOT passed.
	stale := &delivery.ReleaseCIReport{
		Connector:    "github",
		Repo:         "org/repo",
		CandidateSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Checks: []delivery.CIWorkflowCheck{
			{RunID: "run-100", Repo: "org/repo", Workflow: "ci.yml", CommitSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Status: delivery.CIStatusPassed},
		},
	}
	rel.ProjectCIMilestones(stale)
	if rel.TestSchedule[0].Status != delivery.MilestonePending {
		t.Fatalf("expected stg-ci to stay pending while only stale PreviousRun exists, got %s", rel.TestSchedule[0].Status)
	}

	// A different run must first be bound to the requesting stage.
	fresh := &delivery.ReleaseCIReport{
		Connector:    "github",
		Repo:         "org/repo",
		CandidateSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Checks: []delivery.CIWorkflowCheck{
			{RunID: "run-101", Repo: "org/repo", Workflow: "ci.yml", CommitSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Status: delivery.CIStatusPassed},
			{RunID: "run-100", Repo: "org/repo", Workflow: "ci.yml", CommitSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Status: delivery.CIStatusPassed},
		},
	}
	rel.ProjectCIMilestones(fresh)
	if rel.TestSchedule[0].Status != delivery.MilestonePending || rel.TestSchedule[1].Status != delivery.MilestonePending {
		t.Fatal("unbound run was accepted")
	}
	receipt := rel.TestDispatches["st-stg:ci.yml"]
	receipt.RunID = "run-101"
	rel.TestDispatches["st-stg:ci.yml"] = receipt
	rel.ProjectCIMilestones(fresh)
	if rel.TestSchedule[1].Status != delivery.MilestonePending {
		t.Fatal("staging run accepted for production")
	}
	if rel.TestSchedule[0].Status != delivery.MilestonePassed {
		t.Fatalf("expected stg-ci to pass on run-101, got status=%s", rel.TestSchedule[0].Status)
	}
}

func TestStageBlockedByUpstream_ChecksDeployedSHA(t *testing.T) {
	t.Parallel()
	rel := delivery.Release{
		ReleaseID:      "REL-SHA-1",
		TargetIDs:      []string{"st-stg", "st-prod"},
		StageUpstreams: map[string][]string{"st-prod": {"st-stg"}},
		StageStates:    map[string]delivery.ReleaseState{"st-stg": delivery.ReleaseReleased},
		StageDeployedSHA: map[string]string{
			"st-stg": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		},
		Deployment: delivery.DeploymentPlan{CandidateSHA: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
	}
	if !rel.StageBlockedByUpstream("st-prod") {
		t.Fatalf("expected st-prod blocked when st-stg deployed different SHA")
	}
	rel.StageDeployedSHA["st-stg"] = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if rel.StageBlockedByUpstream("st-prod") {
		t.Fatalf("expected st-prod unblocked when st-stg deployed matching SHA")
	}
}

func TestCheckStageReadiness_DoesNotDuplicateUntaggedAcrossStages(t *testing.T) {
	t.Parallel()
	rel := delivery.Release{
		ReleaseID: "REL-STAGE-COUNT",
		ProjectID: "st-prod",
		TargetIDs: []string{"st-stg", "st-prod"},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "m-stg", StageID: "st-stg", Title: "Staging smoke", Status: delivery.MilestoneFailed},
			{MilestoneID: "m-global", StageID: "", Title: "Release manual gate", Status: delivery.MilestonePassed},
		},
	}
	stgRep := rel.CheckStageReadiness("st-stg", delivery.EnvStaging, nil, nil, time.Unix(1700000000, 0))
	if stgRep.MilestonesTotal != 1 || stgRep.MilestonesPassed != 0 {
		t.Fatalf("expected st-stg to count only its own milestone (0/1), got %d/%d", stgRep.MilestonesPassed, stgRep.MilestonesTotal)
	}
	prodRep := rel.CheckStageReadiness("st-prod", delivery.EnvProduction, nil, nil, time.Unix(1700000000, 0))
	if prodRep.MilestonesTotal != 1 || prodRep.MilestonesPassed != 1 {
		t.Fatalf("expected primary stage st-prod to own untagged milestone (1/1), got %d/%d", prodRep.MilestonesPassed, prodRep.MilestonesTotal)
	}
}

func TestCheckStageReadiness_EvaluatesTestPlanReviewAcrossFullRelease(t *testing.T) {
	t.Parallel()
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	rel := delivery.Release{
		ReleaseID:      "REL-REVIEW-MULTI",
		ProjectID:      "st-stg",
		TargetIDs:      []string{"st-stg", "st-prod"},
		IncludedCases:  []string{"CASE-26"},
		TestPlanReview: &delivery.TestPlanReview{CandidateSHA: sha, Baseline: "HEAD~1"},
		Deployment: delivery.DeploymentPlan{
			CandidateSHA:     sha,
			RollbackRef:      "HEAD~1",
			DeployDecisionID: "dec_deploy_1",
		},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "step-1", StageID: "st-stg", Title: "Verify CASE-26", Status: delivery.MilestonePassed, Covers: []string{"CASE-26"}},
			{MilestoneID: "prod-ci", StageID: "st-prod", Title: "Prod deploy check", Status: delivery.MilestonePassed},
		},
	}
	resolved := map[string]delivery.VerifiedDecision{
		"dec_deploy_1": {
			DecisionID:     "dec_deploy_1",
			Kind:           "deploy_approve",
			RefID:          "REL-REVIEW-MULTI",
			SelectedOption: "approve_deploy",
			TargetSHA:      sha,
		},
	}
	prodRep := rel.CheckStageReadiness("st-prod", delivery.EnvProduction, nil, resolved, time.Unix(1700000000, 0))
	if !prodRep.Ready {
		t.Fatalf("expected st-prod ready when CASE-26 is covered in st-stg, got blockers=%v", prodRep.Blockers)
	}
}
