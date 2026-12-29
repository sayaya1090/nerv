package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestDeployRelease_RecordsImmutableReceiptAndBlocksMismatchAndReuse(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())

	if _, err := svc.OpenCase(ctx, "CASE-RCPT-1", "배포 증적 및 불변성 회귀 검증", zone.Secure, 30, 3.0); err != nil {
		t.Fatal(err)
	}

	const (
		shaApproved = "1111111111111111111111111111111111111111"
		shaTampered = "2222222222222222222222222222222222222222"
	)

	// 1. Client-supplied deployment receipts MUST be rejected in PlanRelease.
	forged := delivery.Release{
		ReleaseID:          "REL-FORGED",
		Version:            "v1.0.0",
		Title:              "Forged Receipt",
		Zone:               zone.Secure,
		FreezeDate:         "2026-12-07",
		ReleaseDate:        "2026-12-08",
		DeploymentReceipts: []delivery.DeploymentReceipt{{ReceiptID: "rcpt-fake", Environment: delivery.EnvProduction, Version: "v1.0.0", DeployedAt: "2026-12-07T00:00:00Z"}},
		Deployment:         delivery.DeploymentPlan{Environment: delivery.EnvProduction, Strategy: delivery.StrategyRolling, RollbackRef: "v0.9.0", CandidateSHA: shaApproved},
		TestSchedule:       []delivery.TestMilestone{{MilestoneID: "qa", Title: "QA", Status: delivery.MilestonePassed}},
	}
	if _, err := svc.PlanRelease(ctx, forged); err == nil {
		t.Fatalf("expected PlanRelease to reject client-supplied deployment_receipts")
	}

	// 2. Plan a legitimate production release with artifact metadata.
	rel := delivery.Release{
		ReleaseID:   "REL-RCPT-1",
		Version:     "v3.0.0",
		Title:       "Production Release With Receipt",
		Zone:        zone.Secure,
		FreezeDate:  "2026-12-07",
		ReleaseDate: "2026-12-08",
		Deployment: delivery.DeploymentPlan{
			Environment:    delivery.EnvProduction,
			Strategy:       delivery.StrategyRolling,
			RollbackRef:    "v2.9.0",
			CandidateSHA:   shaApproved,
			ArtifactID:     "nerv-server-v3.0.0",
			ArtifactURI:    "oci://registry.local/nerv:3.0.0",
			ArtifactDigest: "sha256:abcdef123456",
		},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "m-qa", Title: "Staging QA", PlannedDate: "2026-12-07", Status: delivery.MilestonePending},
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease failed: %v", err)
	}
	if _, _, err := svc.UpdateReleaseMilestone(ctx, "REL-RCPT-1", "m-qa", delivery.MilestonePassed, "", "", ""); err != nil {
		t.Fatalf("UpdateReleaseMilestone failed: %v", err)
	}
	if err := svc.RequestDeployApproval(ctx, "CASE-RCPT-1", "dec_dep_rcpt_1", "REL-RCPT-1"); err != nil {
		t.Fatalf("RequestDeployApproval failed: %v", err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-RCPT-1", "dec_dep_rcpt_1", "approve_deploy"); err != nil {
		t.Fatalf("ResolveDecision failed: %v", err)
	}

	// 3. Attempting to deploy with a tampered SHA MUST fail-closed and record 0 receipts.
	if _, err := svc.DeployReleaseStageByActor(ctx, "REL-RCPT-1", shaTampered, "", ledger.Actor{Kind: "manager", ID: "alice"}); !errors.Is(err, delivery.ErrDeployCandidateMismatch) {
		t.Fatalf("expected ErrDeployCandidateMismatch on tampered SHA, got %v", err)
	}
	relsBefore, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if len(relsBefore["REL-RCPT-1"].DeploymentReceipts) != 0 {
		t.Fatalf("expected 0 receipts after blocked deploy, got %+v", relsBefore["REL-RCPT-1"].DeploymentReceipts)
	}

	// 4. Deploying the exact approved SHA succeeds and persists an immutable DeploymentReceipt.
	deployed, err := svc.DeployReleaseStageByActor(ctx, "REL-RCPT-1", shaApproved, "", ledger.Actor{Kind: "manager", ID: "alice"})
	if err != nil {
		t.Fatalf("DeployReleaseStageByActor failed: %v", err)
	}
	if deployed.State != delivery.ReleaseReleased {
		t.Fatalf("expected ReleaseReleased, got %s", deployed.State)
	}
	if len(deployed.DeploymentReceipts) != 1 {
		t.Fatalf("expected 1 DeploymentReceipt, got %d", len(deployed.DeploymentReceipts))
	}
	rcpt := deployed.DeploymentReceipts[0]
	if rcpt.Version != "v3.0.0" || rcpt.Environment != delivery.EnvProduction ||
		rcpt.CandidateSHA != shaApproved || rcpt.ArtifactID != "nerv-server-v3.0.0" ||
		rcpt.ArtifactDigest != "sha256:abcdef123456" || rcpt.DeployDecisionID != "dec_dep_rcpt_1" ||
		rcpt.ActorID != "alice" || rcpt.DeployedAt == "" || len(rcpt.VerifiedMilestones) != 1 || rcpt.VerifiedMilestones[0] != "m-qa" {
		t.Fatalf("unexpected DeploymentReceipt: %+v", rcpt)
	}

	// 5. Verify ledger replay persistence and Markdown deliverable exposure.
	reloaded, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded["REL-RCPT-1"].DeploymentReceipts) != 1 || reloaded["REL-RCPT-1"].DeploymentReceipts[0].ReceiptID != rcpt.ReceiptID {
		t.Fatalf("DeploymentReceipt did not persist across ledger replay: %+v", reloaded["REL-RCPT-1"].DeploymentReceipts)
	}
	md := delivery.RenderReleaseMarkdown(reloaded["REL-RCPT-1"], nil, nil, time.Now())
	for _, want := range []string{"배포 실행 증적 (Deployment Receipts)", rcpt.ReceiptID, "nerv-server-v3.0.0", "sha256:abcdef123456", "dec_dep_rcpt_1", "alice"} {
		if !strings.Contains(md, want) {
			t.Fatalf("expected RenderReleaseMarkdown to contain %q, got:\n%s", want, md)
		}
	}

	// 6. Reusing the already-consumed approval decision on a second release MUST be blocked!
	rel2 := delivery.Release{
		ReleaseID:   "REL-RCPT-2",
		Version:     "v3.0.1",
		Title:       "Attempted Approval Reuse",
		Zone:        zone.Secure,
		FreezeDate:  "2026-12-07",
		ReleaseDate: "2026-12-08",
		Deployment: delivery.DeploymentPlan{
			Environment:      delivery.EnvProduction,
			Strategy:         delivery.StrategyRolling,
			RollbackRef:      "v3.0.0",
			CandidateSHA:     shaApproved,
			DeployCaseID:     "CASE-RCPT-1",
			DeployDecisionID: "dec_dep_rcpt_1",
		},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "m-qa", Title: "Staging QA", PlannedDate: "2026-12-07", Status: delivery.MilestonePassed},
		},
	}
	if _, err := svc.PlanRelease(ctx, rel2); err != nil {
		t.Fatalf("PlanRelease rel2 failed: %v", err)
	}
	if _, err := svc.DeployRelease(ctx, "REL-RCPT-2", shaApproved); !errors.Is(err, delivery.ErrDeployDecisionReused) {
		t.Fatalf("expected ErrDeployDecisionReused when reusing consumed decision, got %v", err)
	}
}
