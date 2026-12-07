package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestReleaseScriptMilestone_PassFailTraversalAndAutoRunOnUpstreamUnblock(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repoDir := t.TempDir()
	scriptsDir := filepath.Join(repoDir, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	writeScript := func(name, body string) {
		t.Helper()
		p := filepath.Join(scriptsDir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeScript("pass.sh", `echo "rel=$NERV_RELEASE_ID ver=$NERV_VERSION stage=$NERV_STAGE_ID sha=$NERV_CANDIDATE_SHA rb=$NERV_ROLLBACK_REF arg1=$1"`)
	writeScript("fail.sh", `echo "boom on $NERV_STAGE_ID" >&2; exit 2`)
	writeScript("detached.sh", `cat > "$NERV_RECEIPT_PATH" <<EOF
{"release_id":"$NERV_RELEASE_ID","milestone_id":"$NERV_MILESTONE_ID","candidate_sha":"$NERV_CANDIDATE_SHA","status":"passed","summary":"detached ok"}
EOF`)

	// 1. Path traversal and unsafe script paths MUST be rejected.
	for _, bad := range []string{"", "../outside.sh", "/etc/passwd", "scripts/ok.sh;id", "scripts/../../a.sh"} {
		if err := delivery.ValidateScriptPath(bad); err == nil {
			t.Fatalf("expected ValidateScriptPath(%q) to fail", bad)
		}
		badProj := delivery.NormalizeProject(delivery.Project{
			ProjectID: "bad-stage",
			RepoID:    "demo",
			Zone:      zone.Secure,
			Milestones: []delivery.ProjectMilestoneSpec{
				{MilestoneID: "m1", Title: "Bad", Mode: "script", Script: bad},
			},
		})
		if err := delivery.ValidateProject(badProj); err == nil {
			t.Fatalf("expected ValidateProject to reject bad script path %q", bad)
		}
	}

	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones").WithRepos(map[string]string{"demo": repoDir})
	svc.stateRoot = t.TempDir()

	svc.WithProjects(map[string]delivery.Project{
		"st-stg": {
			ProjectID:          "st-stg",
			Name:               "Staging",
			Zone:               zone.Secure,
			RepoID:             "demo",
			DefaultEnvironment: delivery.EnvStaging,
			DeploymentMode:     "record",
			Milestones: []delivery.ProjectMilestoneSpec{
				{MilestoneID: "stg-qa", Title: "Staging QA", Mode: "manual"},
			},
		},
		"st-post": {
			ProjectID:          "st-post",
			Name:               "Post-Deploy",
			Zone:               zone.Secure,
			RepoID:             "demo",
			UpstreamTargets:    []string{"st-stg"},
			DefaultEnvironment: delivery.EnvPostRelease,
			DeploymentMode:     "record",
			Milestones: []delivery.ProjectMilestoneSpec{
				{
					MilestoneID: "post-deploy-script",
					Title:       "Local Deploy Script",
					Mode:        "script",
					Script:      "scripts/pass.sh",
					ScriptArgs:  []string{"--fast"},
				},
			},
		},
	})

	const sha = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	rel := delivery.Release{
		ReleaseID:    "REL-SCRIPT-1",
		ProjectID:    "st-stg",
		TargetIDs:    []string{"st-stg", "st-post"},
		TargetRepoID: "demo",
		Version:      "v1.2.3",
		Title:        "Script Milestone Auto-Run Test",
		Zone:         zone.Secure,
		FreezeDate:   "2026-12-07",
		ReleaseDate:  "2026-12-08",
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			CandidateSHA: sha,
			RollbackRef:  "v1.2.2",
		},
	}
	if err := svc.ResolveReleaseDefaultsFromProject(ctx, "st-stg", &rel, rel.FreezeDate, rel.ReleaseDate); err != nil {
		t.Fatalf("ResolveReleaseDefaultsFromProject: %v", err)
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	// Running downstream script before upstream st-stg is released MUST be blocked.
	if _, err := svc.RunReleaseScriptMilestone(ctx, "REL-SCRIPT-1", "post-deploy-script", false); !errors.Is(err, ErrInvalidReleaseState) {
		t.Fatalf("expected ErrInvalidReleaseState while upstream stage unreleased, got %v", err)
	}

	// Pass st-stg manual milestone and deploy st-stg -> downstream post-deploy-script MUST auto-run and pass!
	if _, _, err := svc.UpdateReleaseMilestone(ctx, "REL-SCRIPT-1", "stg-qa", delivery.MilestonePassed, "", "", ""); err != nil {
		t.Fatalf("pass stg-qa: %v", err)
	}
	if _, err := svc.DeployReleaseStage(ctx, "REL-SCRIPT-1", sha, "st-stg"); err != nil {
		t.Fatalf("DeployReleaseStage st-stg: %v", err)
	}

	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	got := rels["REL-SCRIPT-1"]
	var postMS *delivery.TestMilestone
	for i := range got.TestSchedule {
		if got.TestSchedule[i].MilestoneID == "post-deploy-script" {
			postMS = &got.TestSchedule[i]
			break
		}
	}
	if postMS == nil || postMS.Status != delivery.MilestonePassed || postMS.VerifiedSHA != sha {
		t.Fatalf("expected post-deploy-script auto-passed for sha %s, got %+v", sha, postMS)
	}
	var outEv string
	for _, ev := range postMS.Evidence {
		if ev.Name == "output" {
			outEv = ev.Value
		}
	}
	for _, want := range []string{"rel=REL-SCRIPT-1", "ver=v1.2.3", "stage=st-post", "sha=" + sha, "rb=v1.2.2", "arg1=--fast"} {
		if !strings.Contains(outEv, want) {
			t.Fatalf("expected script output to contain %q, got %q", want, outEv)
		}
	}

	// 2. Failing script -> MilestoneFailed with stderr evidence.
	relFail := delivery.Release{
		ReleaseID:    "REL-SCRIPT-FAIL",
		TargetRepoID: "demo",
		Version:      "v1.2.4",
		Title:        "Failing Script Test",
		Zone:         zone.Secure,
		FreezeDate:   "2026-12-07",
		ReleaseDate:  "2026-12-08",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "fail-ms", Title: "Failing Script", Script: "scripts/fail.sh", PlannedDate: "2026-12-07", Status: delivery.MilestonePending},
			{MilestoneID: "det-ms", Title: "Detached Script", Script: "scripts/detached.sh", Detached: true, PlannedDate: "2026-12-07", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			CandidateSHA: sha,
			RollbackRef:  "v1.2.3",
		},
	}
	if _, err := svc.PlanRelease(ctx, relFail); err != nil {
		t.Fatalf("PlanRelease fail: %v", err)
	}
	afterFail, err := svc.RunReleaseScriptMilestone(ctx, "REL-SCRIPT-FAIL", "fail-ms", true)
	if err != nil {
		t.Fatalf("RunReleaseScriptMilestone fail-ms returned unexpected error: %v", err)
	}
	if afterFail.TestSchedule[0].Status != delivery.MilestoneFailed {
		t.Fatalf("expected fail-ms status=failed, got %+v", afterFail.TestSchedule[0])
	}

	// 3. Detached script -> starts running, writes receipt asynchronously, ReconcileScriptReceipt marks passed.
	afterDet, err := svc.RunReleaseScriptMilestone(ctx, "REL-SCRIPT-FAIL", "det-ms", true)
	if err != nil {
		t.Fatalf("RunReleaseScriptMilestone det-ms failed: %v", err)
	}
	if afterDet.TestSchedule[1].Status != delivery.MilestoneRunning {
		t.Fatalf("expected det-ms status=running immediately after detached start, got %+v", afterDet.TestSchedule[1])
	}
	var reconciled bool
	var finalDet delivery.Release
	for range 20 {
		finalDet, reconciled, err = svc.ReconcileScriptReceipt(ctx, "REL-SCRIPT-FAIL", "det-ms")
		if err != nil {
			t.Fatalf("ReconcileScriptReceipt: %v", err)
		}
		if reconciled {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !reconciled || finalDet.TestSchedule[1].Status != delivery.MilestonePassed || finalDet.TestSchedule[1].VerifiedSHA != sha {
		t.Fatalf("expected detached script receipt reconciled to passed, reconciled=%v ms=%+v", reconciled, finalDet.TestSchedule[1])
	}
}
