package delivery_test

import (
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestFeedbackTaintIssueLifecycleAndReleaseReadiness(t *testing.T) {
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
			{MilestoneID: "unit_regression", Title: "전체 단위·경합 회귀 테스트", OwnerSeat: "billing-api", PlannedDate: "2026-12-01", Status: delivery.MilestonePassed, ArtifactURI: "qa/unit-report@v1"},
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
	rep := rel.CheckReadiness(issues, nil)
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
	if badRep := rel.CheckReadiness(issues, forged); badRep.Ready || len(badRep.Blockers) != 2 {
		t.Fatalf("expected wrong RefID / wrong Kind approvals to be rejected, got %+v", badRep)
	}

	// Mismatched candidate SHA on deploy_approve MUST NOT unlock readiness!
	mismatchDec := map[string]delivery.VerifiedDecision{
		"dec_waive_01":  {DecisionID: "dec_waive_01", CaseID: "CASE-18", Kind: "milestone_waive", RefID: "REL-2026.12.01:staging_e2e", SelectedOption: "approve_waive"},
		"dec_deploy_01": {DecisionID: "dec_deploy_01", CaseID: "CASE-18", Kind: "deploy_approve", RefID: "REL-2026.12.01", TargetSHA: "other_sha_999", SelectedOption: "approve_deploy"},
	}
	if swRep := rel.CheckReadiness(issues, mismatchDec); swRep.Ready {
		t.Fatalf("expected mismatched TargetSHA approval to be rejected, got %+v", swRep)
	}

	// Authentic target-bound + candidate_sha-bound, unconsumed decisions -> Ready!
	decisions := map[string]delivery.VerifiedDecision{
		"dec_waive_01":  {DecisionID: "dec_waive_01", CaseID: "CASE-18", Kind: "milestone_waive", RefID: "REL-2026.12.01:staging_e2e", SelectedOption: "approve_waive"},
		"dec_deploy_01": {DecisionID: "dec_deploy_01", CaseID: "CASE-18", Kind: "deploy_approve", RefID: "REL-2026.12.01", TargetSHA: "abc12345", SelectedOption: "approve_deploy"},
	}

	repReady := rel.CheckReadiness(issues, decisions)
	if !repReady.Ready || repReady.MilestonesPassed != 2 {
		t.Fatalf("expected release ready with 2/2 milestones after target-bound approvals, got %+v", repReady)
	}

	// Once consumed by another release, replay MUST be blocked!
	decisions["dec_deploy_01"] = delivery.VerifiedDecision{
		DecisionID: "dec_deploy_01", CaseID: "CASE-18", Kind: "deploy_approve",
		RefID: "REL-2026.12.01", TargetSHA: "abc12345", SelectedOption: "approve_deploy", ConsumedByEntity: "REL-2026.11.01",
	}
	if replayed := rel.CheckReadiness(issues, decisions); replayed.Ready {
		t.Fatalf("expected already-consumed deploy decision to be rejected, got %+v", replayed)
	}

	decisions["dec_deploy_01"] = delivery.VerifiedDecision{
		DecisionID: "dec_deploy_01", CaseID: "CASE-18", Kind: "deploy_approve",
		RefID: "REL-2026.12.01", TargetSHA: "abc12345", SelectedOption: "approve_deploy",
	}
	md := delivery.RenderReleaseMarkdown(rel, issues, decisions)
	if !strings.Contains(md, "v1.4.0") || !strings.Contains(md, "ISS-42") || !strings.Contains(md, "배포 준비 완료") {
		t.Fatalf("unexpected rendered markdown:\n%s", md)
	}
}
