package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestSoakScopeAndSmokeBinding(t *testing.T) {
	sha := strings.Repeat("a", 40)
	r := delivery.Release{Zone: zone.Secure, Deployment: delivery.DeploymentPlan{CandidateSHA: sha}, TestSchedule: []delivery.TestMilestone{
		{MilestoneID: "post-prod-soak", StageID: "post"},
		{MilestoneID: "post-prod-self-deploy", StageID: "post", Script: "deploy", Status: delivery.MilestonePassed, VerifiedSHA: sha, CompletedAt: "2026-01-02T12:34:56Z"},
	}}
	if ReleaseSoak(zone.Open, r) != nil || ReleaseSoak(zone.Secure, r).Since.Format(time.RFC3339) != r.TestSchedule[1].CompletedAt {
		t.Fatal("scope or timestamp")
	}
	r.TestSchedule[1].VerifiedSHA = ""
	if !ReleaseSoak(zone.Secure, r).Since.IsZero() {
		t.Fatal("unbound deployment")
	}
	ev := []delivery.TestEvidence{{Name: smokeName, Value: sha + "/qa-123"}}
	if validateSmoke(r, "post-prod-soak", sha, ev) != nil || validateSmoke(r, "post-prod-soak", "different", ev) == nil || validateSmoke(r, "other", sha, ev) == nil {
		t.Fatal("wrong run scope")
	}
	ev[0].Value = sha + "/?token=redacted"
	if validateSmoke(r, "post-prod-soak", sha, ev) == nil {
		t.Fatal("accepted arbitrary query")
	}
}

func TestMCPSoakEvidence(t *testing.T) {
	svc, r := newStagedRelease(t)
	r.TestSchedule[1].MilestoneID = "post-prod-soak"
	retryReleaseEvent(t, svc, r)
	args, _ := json.Marshal(map[string]string{"release_id": r.ReleaseID})
	out, err := svc.mcpReleaseOverview(t.Context(), archetype.Seat{Zone: zone.Secure}, args)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(out)
	if err != nil || !strings.Contains(string(b), `"soak":`) || !strings.Contains(string(b), `"gaps":["source_unconfigured"]`) {
		t.Fatalf("expected missing telemetry reason, err=%v", err)
	}
	r.TargetRepoID = "nerv"
	if obs := ReleaseSoak(zone.Secure, r); obs == nil || obs.External || len(obs.Gaps) == 0 || obs.Gaps[0] != "not_started" {
		t.Fatal("legacy NERV telemetry", obs)
	}
}

func TestSoakStageBindingAndSmokeRefresh(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	r := delivery.Release{Zone: zone.Secure, Deployment: delivery.DeploymentPlan{CandidateSHA: a, Candidates: []delivery.ReleaseCandidateTarget{
		{TargetID: "staging", Repo: "org/nerv", CommitSHA: a},
		{TargetID: "post", Repo: "org/nerv", CommitSHA: b},
	}}, TestSchedule: []delivery.TestMilestone{
		{MilestoneID: "post-prod-self-deploy", StageID: "post", Script: "deploy", Status: delivery.MilestonePassed, VerifiedSHA: b, CompletedAt: "2026-01-02T12:34:56Z"},
		{MilestoneID: "post-prod-soak", StageID: "post", Evidence: []delivery.TestEvidence{
			{Name: smokeName, Value: b + "/qa-1"},
			{Name: smokeName, Value: a + "/stale"},
			{Name: smokeName, Value: b + "/?token=private"},
		}},
	}}
	obs := ReleaseSoak(zone.Secure, r)
	if obs == nil || obs.Candidate != b || obs.Since.IsZero() || obs.Smoke != b+"/qa-1" {
		t.Fatal(obs)
	}
	r.Deployment.Candidates[1].CommitSHA = strings.Repeat("c", 40)
	if obs = ReleaseSoak(zone.Secure, r); obs.Smoke != "" || !obs.Since.IsZero() {
		t.Fatal("stale evidence", obs)
	}
	r.Deployment.Candidates[0].TargetID = "post"
	if obs = ReleaseSoak(zone.Secure, r); obs.Candidate != "" || obs.Smoke != "" {
		t.Fatal("ambiguous candidate", obs)
	}
}

func TestSoakAdvisoryWithoutMilestone(t *testing.T) {
	sha := strings.Repeat("c", 40)
	deploy := delivery.TestMilestone{MilestoneID: "post-prod-self-deploy", StageID: "post", Script: "deploy", Status: delivery.MilestonePassed, VerifiedSHA: sha, CompletedAt: "2026-12-28T04:41:33Z"}
	r := delivery.Release{Zone: zone.Secure, Deployment: delivery.DeploymentPlan{CandidateSHA: sha}, TestSchedule: []delivery.TestMilestone{deploy}}
	before, _ := json.Marshal(r)
	obs := ReleaseSoak(zone.Secure, r)
	after, _ := json.Marshal(r)
	if obs == nil || !obs.Advisory || obs.StageID != "post" || obs.DeploymentID != deploy.MilestoneID || string(before) != string(after) {
		t.Fatal(obs)
	}
	r.TestSchedule[0].VerifiedSHA = strings.Repeat("d", 40)
	if ReleaseSoak(zone.Secure, r) != nil {
		t.Fatal("stale candidate")
	}
	r.TestSchedule[0] = deploy
	m := delivery.TestMilestone{MilestoneID: "post-prod-soak", StageID: "another"}
	r.TestSchedule = append(r.TestSchedule, m)
	if obs = ReleaseSoak(zone.Secure, r); obs == nil || !obs.Since.IsZero() || obs.DeploymentID != "" {
		t.Fatal("cross-stage measurements")
	}
	for _, prompt := range []string{buildReleaseVerificationPrompt(r, m), remainingVerificationPrompt(r, m, nil)} {
		if strings.Contains(prompt, "원격 `request_work`·") || !strings.Contains(prompt, "선택 관측의 누락만으로") || !strings.Contains(prompt, "참고용") {
			t.Fatal(prompt)
		}
	}
	if err := validateSmoke(r, m.MilestoneID, sha, nil); err != nil {
		t.Fatal("optional evidence required", err)
	}
}

func TestMCPAdvisoryWithoutSoakChecklist(t *testing.T) {
	svc, r := newStagedRelease(t)
	m := &r.TestSchedule[1]
	m.MilestoneID = "post-prod-self-deploy"
	m.Script = "deploy"
	m.VerifiedSHA = r.Deployment.CandidateSHA
	m.Status = delivery.MilestonePassed
	m.CompletedAt = "2026-12-28T04:41:33Z"
	retryReleaseEvent(t, svc, r)
	args, _ := json.Marshal(map[string]string{"release_id": r.ReleaseID})
	out, err := svc.mcpReleaseOverview(t.Context(), archetype.Seat{Zone: zone.Secure}, args)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(out)
	if err != nil || !strings.Contains(string(raw), `"advisory":true`) || strings.Contains(string(raw), `"milestone_id":"post-prod-soak"`) {
		t.Fatal("unexpected advisory scope", err)
	}
}

func TestConfiguredSoakAndDeploymentReplay(t *testing.T) {
	sha := strings.Repeat("b", 40)
	ev := []delivery.TestEvidence{{Name: smokeName, Value: sha + "/smoke-123"}}
	r := delivery.Release{Zone: zone.Secure, Policy: &delivery.ReleasePolicy{SelfDeployID: "rollout-orders", SoakID: "observe-orders"},
		Deployment: delivery.DeploymentPlan{CandidateSHA: sha}, TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "rollout-orders", StageID: "live", Script: "tools/install.sh", Mode: delivery.MilestoneModeScript, Status: delivery.MilestonePassed, VerifiedSHA: sha, CompletedAt: "2026-12-29T04:44:00Z"},
			{MilestoneID: "observe-orders", StageID: "live", Mode: delivery.MilestoneModeAgentAuto, Evidence: ev},
			{MilestoneID: "post-prod-self-deploy", StageID: "live", Script: "scripts/nerv-self-deploy.sh", Mode: delivery.MilestoneModeScript, Status: delivery.MilestonePending},
			{MilestoneID: "post-prod-soak", StageID: "live", Mode: delivery.MilestoneModeAgentAuto},
		}}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var replay delivery.Release
	if err := json.Unmarshal(data, &replay); err != nil {
		t.Fatal(err)
	}
	obs := ReleaseSoak(zone.Secure, replay)
	if obs == nil || obs.SoakID != "observe-orders" || obs.DeploymentID != "rollout-orders" || obs.Smoke != ev[0].Value || obs.Since.IsZero() {
		t.Fatal(obs)
	}
	watch, other := replay.TestSchedule[1], replay.TestSchedule[3]
	if validateSmoke(replay, watch.MilestoneID, sha, ev) != nil || validateSmoke(replay, other.MilestoneID, sha, ev) == nil || validateSmoke(replay, watch.MilestoneID, strings.Repeat("a", 40), ev) == nil {
		t.Fatal("smoke validation ignored policy or candidate")
	}
	for _, m := range []delivery.TestMilestone{watch, other} {
		for _, prompt := range []string{buildReleaseVerificationPrompt(replay, m), remainingVerificationPrompt(replay, m, nil)} {
			if strings.Contains(prompt, smokeName) != (m.MilestoneID == watch.MilestoneID) {
				t.Fatal(prompt)
			}
		}
	}
	if required, err := verificationDeployment(replay, watch); !required || err != nil {
		t.Fatal(required, err)
	}
	replay.TestSchedule[0].VerifiedSHA = strings.Repeat("a", 40)
	if required, err := verificationDeployment(replay, watch); !required || err == nil {
		t.Fatal("accepted stale deployment")
	}
	replay.Policy = &delivery.ReleasePolicy{}
	if ReleaseSoak(zone.Secure, replay) != nil || validateSmoke(replay, other.MilestoneID, sha, ev) == nil {
		t.Fatal("unconfigured soak")
	}
	if required, err := verificationDeployment(replay, watch); required || err != nil {
		t.Fatal("unconfigured deployment")
	}
}
