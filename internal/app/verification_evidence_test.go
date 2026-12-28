package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const drillID = "out-of-band-deploy"

func drillProof(sha string) *delivery.DeploymentProof {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	inputs := delivery.PathInputs{Script: strings.Repeat("a", 64), Workflow: strings.Repeat("b", 64), Runner: strings.Repeat("c", 64)}
	return &delivery.DeploymentProof{CandidateSHA: sha, DrillRunID: "drill-1", Replaced: true, Restarted: true, Restored: true, Inputs: inputs, Pages: &delivery.PagesProof{
		DrillRunID: "drill-1", Labels: []string{"self-hosted", "nerv-local"}, CommitURL: "https://github.com/sayaya1090/nerv-demo/commit/" + strings.Repeat("e", 40), CommitMessage: "Deploy console demo from sayaya1090/nerv@" + sha[:7], PublishConclusion: "success",
		SourceSHA: sha, RunID: "123", JobID: "456", JobURL: "https://github.com/sayaya1090/nerv/actions/runs/123/job/456",
		Workflow: "console-demo-pages", Runner: "nerv-local", PublishStep: "Publish to sayaya1090/nerv-demo (gh-pages)", Conclusion: "success",
		DemoCommit: strings.Repeat("e", 40), OutageStart: at, JobStart: at.Add(time.Second), PublishStart: at.Add(2 * time.Second), CommitTime: at.Add(3 * time.Second), PublishEnd: at.Add(4 * time.Second), JobEnd: at.Add(5 * time.Second), OutageEnd: at.Add(6 * time.Second), Inputs: inputs, Basis: "original job and commit matched",
	}}
}

func submitDrill(ctx context.Context, s *Service, c *caseflow.Case, status string, p *delivery.DeploymentProof, defect string) (delivery.TestMilestone, error) {
	target := c.VerificationTarget
	ctx = WithMCPCallerScope(ctx, MCPCallerScope{VerificationTarget: target, CaseID: c.ID, Role: "operator"})
	args := map[string]any{"comment": "checked originals", "release_id": target.ReleaseID, "milestone_id": drillID, "status": status, "deployment_proof": p, "defect_ref": defect,
		"checklist": []delivery.ChecklistItem{{ID: "observe", Checked: status == "passed"}}}
	if status == "blocked" {
		args["block_reason"] = "access restricted"
		args["needed_evidence"] = "original job"
	}
	raw, _ := json.Marshal(args)
	res, err := s.mcpReleaseUpdateMilestone(ctx, archetype.Seat{Zone: zone.Secure, SeatID: c.AssignedSeat}, raw)
	if err != nil {
		return delivery.TestMilestone{}, err
	}
	return res.(map[string]any)["release"].(delivery.Release).TestSchedule[0], nil
}

func TestEvidenceHoldRestartAndResume(t *testing.T) {
	ctx := t.Context()
	s, dir, c := runningVerificationCase(t, true, drillID)
	target := c.VerificationTarget
	m, err := submitDrill(ctx, s, c, "failed", nil, "")
	if err != nil || m.Status != delivery.MilestoneBlocked || m.VerificationHold == nil {
		t.Fatalf("misclassified missing evidence: %+v %v", m, err)
	}
	m, err = submitDrill(ctx, s, c, "blocked", nil, "")
	if err != nil || m.VerificationHold.Reason != "access restricted" || m.VerificationHold.Owner != c.AssignedSeat || m.VerificationHold.Missing[0] != "observe" {
		t.Fatalf("incomplete hold: %+v %v", m, err)
	}
	duplicate, err := submitDrill(ctx, s, c, "blocked", nil, "")
	if err != nil || len(duplicate.Comments) != len(m.Comments) {
		t.Fatalf("duplicate hold: %v", err)
	}
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	restarted := NewService(st, nil)
	restarted.stateRoot = s.stateRoot
	card := caseflow.DecisionItem{Kind: caseflow.KindReleaseFailureTriage, RefID: target.ReleaseID + ":" + drillID}
	var wg sync.WaitGroup
	for i := range 6 {
		worker := []*Service{s, restarted}[i%2]
		wg.Go(func() {
			if _, id, err := worker.RunReleaseAgentVerificationMilestone(ctx, target.ReleaseID, drillID, true); err != nil || id != c.ID {
				t.Errorf("new case %s: %v", id, err)
			}
			if n, err := worker.AutoRequestReleaseFailureTriage(ctx, target.ReleaseID, nil); err != nil || n != 0 {
				t.Errorf("triage %d %v", n, err)
			}
			if _, err := worker.ExecuteReleaseFailureTriageAction(ctx, card, "create_fix_case"); err == nil {
				t.Error("stale action succeeded")
			}
		})
	}
	wg.Wait()
	if err := restarted.RecoverAgentVerifications(ctx); err != nil {
		t.Fatal(err)
	}
	if ids, err := st.ListCases(ctx); err != nil || len(ids) != 1 {
		t.Fatalf("duplicate cases %v %v", ids, err)
	}
	rels, _ := restarted.ListReleases(ctx, zone.Secure)
	if !restarted.IsReleaseFailureTriageStale(card, rels, nil) {
		t.Fatal("hold did not retire triage")
	}
	if _, _, err := restarted.UpdateReleaseMilestone(ctx, target.ReleaseID, drillID, delivery.MilestonePassed, "", "", "operator"); err == nil {
		t.Fatal("manual pass bypass")
	}
	if _, _, err := restarted.UpdateReleaseMilestone(ctx, target.ReleaseID, drillID, delivery.MilestoneWaived, "", "unapproved", "operator"); err == nil {
		t.Fatal("waiver bypass")
	}
	p := drillProof(target.CandidateSHA)
	m, err = submitDrill(ctx, restarted, c, "passed", p, "")
	if err != nil || m.Status != delivery.MilestonePassed || m.VerificationCaseID != c.ID || m.VerificationHold != nil || m.VerifiedSHA != target.CandidateSHA {
		t.Fatalf("resume: %+v %v", m, err)
	}
	if _, err = submitDrill(ctx, restarted, c, "blocked", nil, ""); err == nil {
		t.Fatal("late hold replaced pass")
	}
}

func TestEvidenceHoldStopsProductionApproval(t *testing.T) {
	ctx := t.Context()
	s, _, c := runningVerificationCase(t, true, drillID)
	if _, err := submitDrill(ctx, s, c, "blocked", nil, ""); err != nil {
		t.Fatal(err)
	}
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	r := rels[c.VerificationTarget.ReleaseID]
	// Simulate an automatic approval scan that started before the hold.
	err = s.requestDeployApproval(ctx, "dec_stale", r.ReleaseID, r.Deployment.CandidateSHA, r.Deployment.CandidateBindingHash())
	if !errors.Is(err, delivery.ErrReleaseNotReady) {
		t.Fatalf("stale approval scan: %v", err)
	}
	// An already deployed upstream stage can still have outstanding evidence.
	r.TestSchedule[0].StageID = "stage"
	r.TargetIDs = []string{"stage", r.ProjectID}
	r.StageStates = map[string]delivery.ReleaseState{"stage": delivery.ReleaseReleased}
	if _, err := s.UpsertProject(ctx, delivery.Project{ProjectID: r.ProjectID, Name: "Production", RepoID: "nerv", Zone: zone.Secure, DefaultEnvironment: delivery.EnvProduction}); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.ReleaseTestUpdated, Zone: zone.Secure, Data: raw}); err != nil {
		t.Fatal(err)
	}
	updated, promoted, err := s.AutoPromoteNonProdStages(ctx, r.ReleaseID, nil)
	if err != nil || len(promoted) != 0 || updated.Deployment.DeployDecisionID != "" {
		t.Fatalf("unexpected approval or promotion: %q %v %v", updated.Deployment.DeployDecisionID, promoted, err)
	}
}

func TestEvidenceResumeInterruptedWrite(t *testing.T) {
	ctx := t.Context()
	s, dir, c := runningVerificationCase(t, true, drillID)
	m, err := submitDrill(ctx, s, c, "blocked", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveCaseSteps(c.ID, c.Zone, []CaseStep{{Title: "Observe", Status: CaseStepDone}}); err != nil {
		t.Fatal(err)
	}
	s.store = interruptedVerificationStore{s.store.(port.ConditionalLedgerStore)}
	if _, err := submitDrill(ctx, s, c, "passed", drillProof(c.VerificationTarget.CandidateSHA), ""); err == nil || !strings.Contains(err.Error(), "server stopped") {
		t.Fatalf("write not interrupted: %v", err)
	}
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	restarted := NewService(st, nil)
	restarted.stateRoot = s.stateRoot
	for range 2 {
		if err := restarted.RecoverAgentVerifications(ctx); err != nil {
			t.Fatal(err)
		}
	}
	rels, err := restarted.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	m = rels[c.VerificationTarget.ReleaseID].TestSchedule[0]
	if m.Status != delivery.MilestonePassed || m.VerificationCaseID != c.ID || m.DeploymentProof == nil {
		t.Fatalf("resume after restart: %+v", m)
	}
}

func TestEvidenceDefectTriage(t *testing.T) {
	s, _, c := runningVerificationCase(t, true, drillID)
	ctx := t.Context()
	m, err := submitDrill(ctx, s, c, "failed", nil, "drill-2: restore hash mismatch")
	if err != nil || m.Status != delivery.MilestoneFailed {
		t.Fatalf("confirmed defect %v %v", m, err)
	}
	var wg sync.WaitGroup
	counts := make(chan int, 6)
	for range cap(counts) {
		wg.Go(func() {
			n, err := s.AutoRequestReleaseFailureTriage(ctx, c.VerificationTarget.ReleaseID, nil)
			if err != nil {
				t.Error(err)
			}
			counts <- n
		})
	}
	wg.Wait()
	close(counts)
	total := 0
	for n := range counts {
		total += n
	}
	if total != 1 {
		t.Fatalf("duplicate triage: %d", total)
	}
	if n, err := s.AutoRequestReleaseFailureTriage(ctx, c.VerificationTarget.ReleaseID, nil); err != nil || n != 0 {
		t.Fatalf("replayed triage %d %v", n, err)
	}
}

func TestEvidenceCandidateChange(t *testing.T) {
	ctx := t.Context()
	s, _, c := runningVerificationCase(t, true, drillID)
	old := drillProof(c.VerificationTarget.CandidateSHA)
	if _, err := submitDrill(ctx, s, c, "passed", old, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertProject(ctx, delivery.Project{ProjectID: "nerv-prod", Name: "Production", RepoID: "nerv", Zone: zone.Secure, DefaultEnvironment: delivery.EnvProduction}); err != nil {
		t.Fatal(err)
	}
	next := strings.Repeat("b", 40)
	r, err := s.UpdateReleasePlan(ctx, c.VerificationTarget.ReleaseID, ReleasePlanPatch{CandidateSHA: &next})
	if err != nil {
		t.Fatal(err)
	}
	m := r.TestSchedule[0]
	if m.Status != delivery.MilestonePending || m.VerifiedSHA != "" || m.DeploymentProof == nil || m.DeploymentProof.DrillRunID != "" || m.DeploymentProof.Pages == nil || m.Checklist[0].Checked {
		t.Fatalf("incorrect reset %+v", m)
	}
	if _, err := submitDrill(ctx, s, c, "passed", old, ""); err == nil {
		t.Fatal("stale verifier accepted")
	}
	for _, change := range []string{"feature", "script", "workflow", "runner", "unknown", "missing basis", "same run", "old drill", "forged history"} {
		t.Run(change, func(t *testing.T) {
			fresh := drillProof(next)
			fresh.Pages = nil
			fresh.DrillRunID = "drill-2"
			fresh.ReuseBasis = "same script, workflow and runner measurements"
			switch change {
			case "script":
				fresh.Inputs.Script = strings.Repeat("d", 64)
			case "workflow":
				fresh.Inputs.Workflow = strings.Repeat("d", 64)
			case "runner":
				fresh.Inputs.Runner = strings.Repeat("d", 64)
			case "unknown":
				fresh.Inputs.Runner = ""
			case "missing basis":
				fresh.ReuseBasis = ""
			case "same run":
				fresh.DrillRunID = old.DrillRunID
			case "old drill":
				fresh.CandidateSHA = old.CandidateSHA
			case "forged history":
				fresh.Pages = old.Pages
			}
			item := m
			checks := []delivery.ChecklistItem{{ID: "observe", Checked: true}}
			_, err := classifyVerification(r, &item, delivery.MilestonePassed, &MilestoneMetaPatch{DeploymentProof: fresh, Checklist: &checks}, true)
			if (err == nil) != (change == "feature") {
				t.Fatalf("unexpected outcome %v", err)
			}
			if err == nil && (item.DeploymentProof.Pages.SourceSHA != old.CandidateSHA || item.DeploymentProof.Pages.RunID != "123" || item.DeploymentProof.ReuseBasis == "") {
				t.Fatal("missing audit trail")
			}
		})
	}
	_, caseID, err := s.RunReleaseAgentVerificationMilestone(ctx, r.ReleaseID, drillID, false)
	if err != nil || caseID == c.ID {
		t.Fatalf("current candidate verification %q %v", caseID, err)
	}
	current, err := s.LoadCase(ctx, caseID)
	if err != nil {
		t.Fatal(err)
	}
	proof := drillProof(next)
	proof.DrillRunID = "drill-2"
	proof.Pages = nil
	proof.ReuseBasis = "inputs measured and identical"
	saved, err := submitDrill(ctx, s, current, "passed", proof, "")
	if err != nil || saved.Status != delivery.MilestonePassed || saved.DeploymentProof.Pages.SourceSHA != old.CandidateSHA || saved.VerifiedSHA != next {
		t.Fatalf("reuse through MCP: %+v %v", saved, err)
	}
}

func TestEvidenceOutageGate(t *testing.T) {
	s, _, c := runningVerificationCase(t, true, drillID)
	for _, change := range []string{"local", "runner", "commit", "publish", "outside", "wrong job", "no restore", "other SHA"} {
		p := drillProof(c.VerificationTarget.CandidateSHA)
		switch change {
		case "runner":
			p.Pages.Labels = nil
		case "commit":
			p.Pages.CommitMessage = "other"
		case "publish":
			p.Pages.PublishConclusion = "failure"
		case "local":
			p.Pages = nil
		case "outside":
			p.Pages.OutageEnd = p.Pages.PublishStart
		case "wrong job":
			p.Pages.JobID = "42"
		case "no restore":
			p.Restored = false
		case "other SHA":
			p.Pages.SourceSHA = strings.Repeat("f", 40)
		}
		if _, err := submitDrill(t.Context(), s, c, "passed", p, ""); err == nil {
			t.Fatalf("%s accepted", change)
		}
	}
}

func TestOfflineCallApprovalAndReadiness(t *testing.T) {
	ctx := t.Context()
	s, dir, c := runningVerificationCase(t, true, drillID)
	id, sha := c.VerificationTarget.ReleaseID, c.VerificationTarget.CandidateSHA
	if _, err := s.mcpReleaseUpdateMilestone(ctx, archetype.Seat{Zone: zone.Secure}, json.RawMessage(`{"publication_scope":{"kind":"offline_call"}}`)); err == nil || !strings.Contains(err.Error(), "secure managers") {
		t.Fatalf("MCP approval restriction: %v", err)
	}
	p := drillProof(sha)
	pages := p.Pages
	p.Pages = nil
	now := time.Now().UTC().Add(-time.Minute)
	hash := strings.Repeat("d", 64)
	call := delivery.OfflineCallProof{SourceSHA: sha, DrillRunID: p.DrillRunID, PublishSHA256: hash, Runner: "runner", Server: "server", NetworkNone: true, PrivatePID: true, NoHostMounts: true, NoCredentials: true,
		Destination: "git@github.com:sayaya1090/nerv-demo.git", Branch: "gh-pages", SSHCommand: "git-receive-pack 'sayaya1090/nerv-demo.git'", PushAt: now.Add(time.Millisecond), SSHAt: now.Add(2 * time.Millisecond), DownSamples: []time.Time{now, now.Add(time.Second)}, Uninterrupted: true, RestoredAt: now.Add(2 * time.Second), BackupSHA256: hash, RestoredSHA256: hash, Basis: "hub/run"}
	p.Offline = &call
	if _, err := submitDrill(ctx, s, c, "passed", p, ""); err == nil {
		t.Fatal("offline accepted as Pages")
	}
	if _, err := submitDrill(ctx, s, c, "blocked", nil, ""); err != nil {
		t.Fatal(err)
	}
	a := PublicationApproval{Kind: delivery.OfflinePublication, CandidateSHA: sha, WorkflowSHA256: p.Inputs.Workflow, PublishSHA256: hash, Reason: "isolated test"}
	r, err := s.UpdateReleaseMilestoneMeta(ctx, id, drillID, MilestoneMetaPatch{PublicationApproval: &a}, "manager")
	if err != nil {
		t.Fatal(err)
	}
	m := r.TestSchedule[0]
	if !m.OfflinePublication() || m.VerificationHold == nil || !strings.Contains(strings.Join(m.VerificationHold.Missing, ","), "offline_call") {
		t.Fatalf("scope lost: %+v", m)
	}
	example := m
	example.Checklist = []delivery.ChecklistItem{{ID: "chk-3", Label: "old Pages instruction"}}
	view := verificationView(delivery.Release{TestSchedule: []delivery.TestMilestone{example}})
	label := view.TestSchedule[0].Checklist[0].Label
	pagesOnly := example
	pagesOnly.PublicationScope = nil
	pagesOnly.Checklist = []delivery.ChecklistItem{{ID: "chk-3", Label: "로컬 전송 대역"}}
	public := verificationView(delivery.Release{TestSchedule: []delivery.TestMilestone{pagesOnly}})
	if !strings.Contains(public.TestSchedule[0].Checklist[0].Label, "실제 Pages") || pagesOnly.Checklist[0].Label != "로컬 전송 대역" {
		t.Fatal("unapproved local checklist must not override Pages or mutate the plan")
	}
	if label == example.Checklist[0].Label || !strings.Contains(remainingVerificationPrompt(r, example, nil), label) || !strings.Contains(buildReleaseVerificationPrompt(r, example), label) {
		t.Fatal("inconsistent offline checklist label")
	}
	var prompt strings.Builder
	writeVerificationInstructions(&prompt, r, m)
	if !strings.Contains(prompt.String(), hash) || strings.Contains(prompt.String(), "--pages-evidence") {
		t.Fatal(prompt.String())
	}
	for name, mutate := range map[string]func(*delivery.OfflineCallProof){
		"candidate": func(x *delivery.OfflineCallProof) { x.SourceSHA = strings.Repeat("f", 40) },
		"run":       func(x *delivery.OfflineCallProof) { x.DrillRunID = "other" },
		"hash":      func(x *delivery.OfflineCallProof) { x.PublishSHA256 = p.Inputs.Workflow },
		"runner":    func(x *delivery.OfflineCallProof) { x.Runner = x.Server },
		"network":   func(x *delivery.OfflineCallProof) { x.NetworkNone = false },
		"before":    func(x *delivery.OfflineCallProof) { x.PushAt = now.Add(-time.Second) },
		"after":     func(x *delivery.OfflineCallProof) { x.SSHAt = x.RestoredAt },
		"gap":       func(x *delivery.OfflineCallProof) { x.DownSamples = []time.Time{now, now.Add(1500 * time.Millisecond)} },
		"target":    func(x *delivery.OfflineCallProof) { x.Destination = "file:///local" },
		"branch":    func(x *delivery.OfflineCallProof) { x.Branch = "main" },
		"restore":   func(x *delivery.OfflineCallProof) { x.RestoredSHA256 = p.Inputs.Workflow },
	} {
		bad, x := *p, call
		mutate(&x)
		bad.Offline = &x
		if _, err := deploymentSubmission(r, m, &bad); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	bad := *p
	bad.Pages = pages
	if _, err := deploymentSubmission(r, m, &bad); err == nil {
		t.Fatal("mixed proof")
	}
	bad = *p
	bad.Inputs.Workflow = hash
	if _, err := deploymentSubmission(r, m, &bad); err == nil {
		t.Fatal("wrong workflow")
	}
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	restarted := NewService(st, nil)
	restarted.stateRoot = s.stateRoot
	m, err = submitDrill(ctx, restarted, c, "passed", p, "")
	if err != nil || m.Status != delivery.MilestonePassed || !m.ValidDeploymentProof(r) {
		t.Fatalf("pass: %v %+v", err, m)
	}
	r.TestSchedule[0] = m
	rep := r.CheckReadiness(nil, nil)
	if rep.PublicationKind != "offline_call" || len(rep.Unverified) != 4 || rep.MilestonesPassed != 1 {
		t.Fatalf("readiness %+v", rep)
	}
	r.Deployment.CandidateSHA = strings.Repeat("e", 40)
	if r.CheckReadiness(nil, nil).MilestonesPassed != 0 {
		t.Fatal("accepted stale candidate")
	}
	invalidateVerificationCase(&m, "changed", true)
	if m.PublicationScope != nil || m.DeploymentProof != nil {
		t.Fatal("retained offline approval")
	}
}
