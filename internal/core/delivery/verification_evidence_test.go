package delivery

import (
	"strings"
	"testing"
	"time"
)

func TestEvidenceProductionGate(t *testing.T) {
	r := Release{ReleaseID: "rel", TargetIDs: []string{"stage", "prod"}, Deployment: DeploymentPlan{Environment: EnvProduction}, TestSchedule: []TestMilestone{{MilestoneID: "out-of-band-deploy", StageID: "stage", Title: "drill", Mode: MilestoneModeAgentAuto, Status: MilestoneBlocked}}}
	for _, env := range []DeployEnvironment{EnvProduction, ""} {
		if rep := r.CheckStagePrerequisites("prod", env, nil, nil, time.Unix(1700000000, 0)); rep.Ready || !strings.Contains(strings.Join(rep.Blockers, " "), "blocked") {
			t.Fatalf("approval request overlooked cross-stage hold: %+v", rep)
		}
		rep := r.CheckStageReadiness("prod", env, nil, nil, time.Unix(1700000000, 0))
		if rep.Ready || !strings.Contains(strings.Join(rep.Blockers, " "), "blocked") {
			t.Fatalf("missing hold: %+v", rep)
		}
	}
	m := &r.TestSchedule[0]
	m.Status = MilestonePassed
	if rep := r.CheckStageReadiness("prod", EnvProduction, nil, nil, time.Unix(1700000000, 0)); !strings.Contains(strings.Join(rep.Blockers, " "), "독립 배포 증빙") {
		t.Fatalf("legacy pass bypass: %+v", rep)
	}
	m.Status = MilestoneWaived
	m.WaiveDecisionID = "decision"
	approval := map[string]VerifiedDecision{"decision": {Kind: "milestone_waive", RefID: "rel:out-of-band-deploy", SelectedOption: "approve_waive"}}
	if rep := r.CheckStagePrerequisites("prod", EnvProduction, nil, nil, time.Unix(1700000000, 0)); rep.Ready {
		t.Fatal("unapproved waiver allowed an approval request")
	}
	if rep := r.CheckStagePrerequisites("prod", EnvProduction, nil, approval, time.Unix(1700000000, 0)); !rep.Ready {
		t.Fatalf("approved waiver should allow requesting deployment: %+v", rep)
	}
	if rep := r.CheckStageReadiness("prod", EnvProduction, nil, approval, time.Unix(1700000000, 0)); rep.MilestonesPassed != 1 || rep.Ready {
		t.Fatalf("waiver must satisfy only the milestone, not production approval: %+v", rep)
	}
}

func TestPostDeployObservationPriority(t *testing.T) {
	at := time.Date(2020, 2, 1, 1, 0, 0, 0, time.FixedZone("UTC+1", 3600))
	git := &ReleaseGitOpsReport{CheckedAt: " 2020-01-31T23:58:00Z "}
	canary := &ReleaseCanaryReport{CheckedAt: "2020-01-31T23:59:00Z"}
	for _, want := range []string{"2020-01-31T23:58:00Z", "2020-01-31T23:59:00Z", "2020-02-01T00:00:00Z"} {
		if got := EvaluatePostDeployVerification(Release{}, "", git, canary, at).CheckedAt; got != want {
			t.Fatalf("checked at %q want %q", got, want)
		}
		if git.CheckedAt != "" {
			git.CheckedAt = ""
		} else {
			canary.CheckedAt = ""
		}
	}
	if EvaluatePostDeployVerification(Release{}, "", nil, nil, at) != nil {
		t.Error("missing observations produced a verdict")
	}
}
