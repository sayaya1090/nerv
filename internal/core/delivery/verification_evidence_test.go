package delivery

import (
	"strings"
	"testing"
)

func TestEvidenceProductionGate(t *testing.T) {
	r := Release{ReleaseID: "rel", TargetIDs: []string{"stage", "prod"}, Deployment: DeploymentPlan{Environment: EnvProduction}, TestSchedule: []TestMilestone{{MilestoneID: "out-of-band-deploy", StageID: "stage", Title: "drill", Mode: MilestoneModeAgentAuto, Status: MilestoneBlocked}}}
	for _, env := range []DeployEnvironment{EnvProduction, ""} {
		if rep := r.CheckStagePrerequisites("prod", env, nil, nil); rep.Ready || !strings.Contains(strings.Join(rep.Blockers, " "), "blocked") {
			t.Fatalf("approval request overlooked cross-stage hold: %+v", rep)
		}
		rep := r.CheckStageReadiness("prod", env, nil, nil)
		if rep.Ready || !strings.Contains(strings.Join(rep.Blockers, " "), "blocked") {
			t.Fatalf("missing hold: %+v", rep)
		}
	}
	m := &r.TestSchedule[0]
	m.Status = MilestonePassed
	if rep := r.CheckStageReadiness("prod", EnvProduction, nil, nil); !strings.Contains(strings.Join(rep.Blockers, " "), "독립 배포 증빙") {
		t.Fatalf("legacy pass bypass: %+v", rep)
	}
	m.Status = MilestoneWaived
	m.WaiveDecisionID = "decision"
	approval := map[string]VerifiedDecision{"decision": {Kind: "milestone_waive", RefID: "rel:out-of-band-deploy", SelectedOption: "approve_waive"}}
	if rep := r.CheckStagePrerequisites("prod", EnvProduction, nil, nil); rep.Ready {
		t.Fatal("unapproved waiver allowed an approval request")
	}
	if rep := r.CheckStagePrerequisites("prod", EnvProduction, nil, approval); !rep.Ready {
		t.Fatalf("approved waiver should allow requesting deployment: %+v", rep)
	}
	if rep := r.CheckStageReadiness("prod", EnvProduction, nil, approval); rep.MilestonesPassed != 1 || rep.Ready {
		t.Fatalf("waiver must satisfy only the milestone, not production approval: %+v", rep)
	}
}
