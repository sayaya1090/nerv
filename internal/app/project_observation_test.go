package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestConfiguredObservation(t *testing.T) {
	sha := strings.Repeat("a", 40)
	p := &delivery.ReleasePolicy{Repo: "acme/orders", SelfDeployID: "deploy", SoakID: "watch", ObservationSource: "script:metrics"}
	stage := delivery.Project{ProjectID: "live", RepoID: "orders", Zone: zone.Secure, Policy: p, Milestones: []delivery.ProjectMilestoneSpec{
		{MilestoneID: "deploy", Mode: "script", Script: "tools/install.sh"},
		{MilestoneID: "metrics", Mode: "script", Script: "tools/check.sh"},
		{MilestoneID: "watch", Mode: "agent_auto"},
	}}
	r := delivery.Release{Zone: zone.Secure, ProjectID: "live", TargetRepoID: "orders", Deployment: delivery.DeploymentPlan{CandidateSHA: sha}}
	for _, s := range stage.Milestones {
		r.TestSchedule = append(r.TestSchedule, delivery.TestMilestone{StageID: "live", MilestoneID: s.MilestoneID, Mode: s.Mode, Script: s.Script, Status: "pending"})
	}
	svc := NewService(nil, nil).WithProjects(map[string]delivery.Project{"live": stage})
	if err := svc.pinReleasePolicy(&r); err != nil {
		t.Fatal(err)
	}
	if r.Policy.ObservationSource != p.ObservationSource {
		t.Fatal("source missing")
	}
	if checkPolicyReview(r, []delivery.TestMilestone{r.TestSchedule[0], r.TestSchedule[2]}) == nil {
		t.Fatal("removed observer")
	}
	altered := append([]delivery.TestMilestone(nil), r.TestSchedule...)
	altered[1].Script = "tools/wrong.sh"
	if checkPolicyReview(r, altered) == nil || bindStagePolicy(stage, altered) == nil {
		t.Fatal("substituted source")
	}
	for i, at := range []string{"2026-01-01T00:00:00Z", "2026-01-01T00:05:00Z"} {
		m := &r.TestSchedule[i]
		m.Status, m.VerifiedSHA, m.CompletedAt = "passed", sha, at
	}
	sample := "{\"sha\":\"" + sha + "\",\"from\":\"2026-01-01T00:00:01Z\",\"to\":\"2026-01-01T00:04:59Z\",\"samples\":8,\"errors\":0}"
	r.TestSchedule[1].Evidence = []delivery.TestEvidence{{Name: "script", Value: "passed (exit 0)"}, {Name: "output", Value: sample}}
	data, _ := json.Marshal(r)
	var replay delivery.Release
	if err := json.Unmarshal(data, &replay); err != nil {
		t.Fatal(err)
	}
	o := ReleaseSoak(zone.Secure, replay)
	if o == nil || !o.External || o.SHA != sha || o.Source != "script:metrics" || o.Samples != 8 || o.Errors == nil || *o.Errors != 0 || o.WS != nil || len(o.Gaps) > 0 {
		t.Fatal(o)
	}
	for _, input := range []string{strings.Replace(sample, "8,", "0,", 1), strings.Replace(sample, sha, strings.Repeat("b", 40), 1), strings.Replace(sample, "00:04", "00:06", 1), strings.Replace(sample, ",\"errors\":0", "", 1)} {
		replay.TestSchedule[1].Evidence[1].Value = input
		if o = ReleaseSoak(zone.Secure, replay); o.Errors != nil || o.Samples != 0 || len(o.Gaps) == 0 {
			t.Fatal(o)
		}
	}
	replay.TestSchedule[1].Evidence[1].Value = sample
	replay.StageDeployedSHA = map[string]string{"live": strings.Repeat("b", 40)}
	if o = ReleaseSoak(zone.Secure, replay); o.Errors != nil || o.Gaps[0] != "deployment_mismatch" {
		t.Fatal(o)
	}
	replay.StageDeployedSHA["live"] = sha
	replay.TestSchedule[0].VerifiedSHA = strings.Repeat("b", 40)
	if o = ReleaseSoak(zone.Secure, replay); o.Errors != nil || o.Gaps[0] != "deployment_unverified" {
		t.Fatal(o)
	}
	if ReleaseSoak(zone.Open, r) != nil {
		t.Fatal("zone leak")
	}
	for _, msg := range []string{buildReleaseVerificationPrompt(r, r.TestSchedule[2]), remainingVerificationPrompt(r, r.TestSchedule[2], nil)} {
		if !strings.Contains(msg, "script:metrics") || strings.Contains(msg, smokeName) {
			t.Fatal(msg)
		}
	}
	p.ObservationSource = "nerv-process"
	if p.Validate() == nil {
		t.Fatal("external service used local telemetry")
	}
}

func TestSoakProcessRequiresNERV(t *testing.T) {
	r := delivery.Release{Zone: zone.Secure, TargetRepoID: "nerv", Policy: &delivery.ReleasePolicy{Repo: "sayaya1090/nerv", SelfDeployID: "boot", SoakID: "watch", ObservationSource: "nerv-process"}, TestSchedule: []delivery.TestMilestone{{StageID: "live", MilestoneID: "watch"}}}
	if err := r.Policy.Validate(); err != nil {
		t.Fatal(err)
	}
	if o := ReleaseSoak(zone.Secure, r); o.External || !strings.Contains(o.Source, "nerv-web") {
		t.Fatal(o)
	}
	r.Policy.Repo = "acme/nerv"
	if o := ReleaseSoak(zone.Secure, r); !o.External || o.WS != nil || o.SSE != nil || o.RSSPeak != 0 || o.Instance != "" {
		t.Fatal(o)
	}
}

func TestPublicationGitPushPolicy(t *testing.T) {
	sha := strings.Repeat("a", 40)
	proof := drillProof(sha)
	job := proof.Pages
	pub := &delivery.PublicationPolicy{Method: "git_push", Verifier: "actions_commit", EvidenceHost: "git.example.org", Guidance: "Check production mirror", Target: "acme/release", Branch: "stable", SSHHost: "ssh.example.org", Workflow: "publish.yml", PublishStep: "Push", CommitFormat: "publish {sha}", Labels: []string{"orders"}}
	policy := &delivery.ReleasePolicy{Repo: "acme/orders", Publication: pub}
	m := delivery.TestMilestone{MilestoneID: drillID, Mode: "agent_auto", Checklist: []delivery.ChecklistItem{{ID: "chk-3", Label: "NERV Pages", Checked: true}}, DeploymentProof: proof}
	r := delivery.Release{Policy: policy, Deployment: delivery.DeploymentPlan{CandidateSHA: sha}, TestSchedule: []delivery.TestMilestone{m}}
	job.CommitURL = "https://git.example.org/acme/release/commit/" + job.DemoCommit
	job.JobURL = "https://git.example.org/acme/orders/actions/runs/123/job/456"
	job.CommitMessage, job.Workflow, job.Branch, job.Labels, job.PublishStep = "publish "+sha, pub.Workflow, pub.Branch, pub.Labels, pub.PublishStep
	if !m.ValidDeploymentProof(r, time.Now()) || job.Valid(time.Now()) || r.CheckReadiness(nil, nil, time.Now()).PublicationKind != "git_push" {
		t.Fatal("wrong contract")
	}
	approval := &delivery.PublicationScope{Kind: "pages", CandidateSHA: sha, ApprovedBy: "manager", ApprovedAt: time.Now().UTC(), Reason: "switch"}
	if approval.ValidFor(sha, policy, time.Now()) {
		t.Fatal("wrong publication type")
	}
	approval.Kind = "git_push"
	if !approval.ValidFor(sha, policy, time.Now()) {
		t.Fatal("approved git_push rejected")
	}
	for _, mutate := range []func(*delivery.PagesProof){
		func(p *delivery.PagesProof) {
			p.CommitURL = strings.Replace(p.CommitURL, "git.example.org", "github.com", 1)
		},
		func(p *delivery.PagesProof) {
			p.JobURL = strings.Replace(p.JobURL, "git.example.org", "git.example.org.evil", 1)
		},
		func(p *delivery.PagesProof) { p.SourceSHA = strings.Repeat("b", 40) },
		func(p *delivery.PagesProof) { p.CommitTime = p.OutageEnd.Add(time.Second) },
	} {
		bad := *job
		mutate(&bad)
		if bad.ValidFor(policy, time.Now()) {
			t.Fatal("accepted invalid proof")
		}
	}
	for _, msg := range []string{buildReleaseVerificationPrompt(r, m), remainingVerificationPrompt(r, m, nil)} {
		if strings.Contains(msg, "Pages") || strings.Contains(msg, "docs/") || strings.Contains(msg, "NERV") || !strings.Contains(msg, pub.Guidance) || !strings.Contains(msg, pub.Workflow) || !strings.Contains(msg, pub.EvidenceHost) {
			t.Fatal(msg)
		}
	}
	m.RecoveryOnly = true
	m.Checklist = nil
	if msg := buildReleaseVerificationPrompt(r, m); strings.Contains(msg, pub.Workflow) || !strings.Contains(msg, "recovery_only") {
		t.Fatal(msg)
	}
	for _, bad := range []string{"git.example.org/path", "name@host", "git.example.org:443", ""} {
		pub.EvidenceHost = bad
		if policy.Validate() == nil {
			t.Fatal(bad)
		}
	}
	pub.EvidenceHost = "git.example.org"
	pub.Method = "unsupported"
	if policy.Validate() == nil || job.ValidFor(policy, time.Now()) {
		t.Fatal("unknown method")
	}
	pub.Method = "git_push"
	pub.Verifier = "unsupported"
	if policy.Validate() == nil || job.ValidFor(policy, time.Now()) {
		t.Fatal("unknown verifier")
	}
}
