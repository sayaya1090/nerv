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
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const drillID = "out-of-band-deploy"

func drillProof(sha string) *delivery.DeploymentProof {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	inputs := delivery.PathInputs{Script: strings.Repeat("a", 64), Workflow: strings.Repeat("b", 64), Runner: strings.Repeat("c", 64)}
	return &delivery.DeploymentProof{CandidateSHA: sha, DrillRunID: "drill-1", Replaced: true, Restarted: true, Restored: true, Inputs: inputs, Pages: &delivery.PagesProof{
		DrillRunID: "drill-1", Branch: "gh-pages", Labels: []string{"self-hosted", "nerv-local"}, CommitURL: "https://github.com/sayaya1090/nerv-demo/commit/" + strings.Repeat("e", 40), CommitMessage: "Deploy console demo from sayaya1090/nerv@" + sha[:7], PublishConclusion: "success",
		SourceSHA: sha, RunID: "123", JobID: "456", JobURL: "https://github.com/sayaya1090/nerv/actions/runs/123/job/456",
		Workflow: "console-demo-pages", Runner: "nerv-local", PublishStep: "Publish to sayaya1090/nerv-demo (gh-pages)", Conclusion: "success",
		DemoCommit: strings.Repeat("e", 40), OutageStart: at, JobStart: at.Add(time.Second), PublishStart: at.Add(2 * time.Second), CommitTime: at.Add(3 * time.Second), PublishEnd: at.Add(4 * time.Second), JobEnd: at.Add(5 * time.Second), OutageEnd: at.Add(6 * time.Second), Inputs: inputs, Basis: "original job and commit matched",
	}}
}

func submitDrill(ctx context.Context, s *Service, c *caseflow.Case, status string, p *delivery.DeploymentProof, defect string) (delivery.TestMilestone, error) {
	return submitDrillChecks(ctx, s, c, status, p, defect, []delivery.ChecklistItem{{ID: "observe", Checked: status == "passed"}})
}

func submitDrillChecks(ctx context.Context, s *Service, c *caseflow.Case, status string, p *delivery.DeploymentProof, defect string, checks []delivery.ChecklistItem) (delivery.TestMilestone, error) {
	target := c.VerificationTarget
	ctx = WithMCPCallerScope(ctx, MCPCallerScope{VerificationTarget: target, CaseID: c.ID, Role: "operator"})
	args := map[string]any{"comment": "checked originals", "release_id": target.ReleaseID, "milestone_id": drillID, "status": status, "deployment_proof": p, "defect_ref": defect,
		"checklist": checks}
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
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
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
	custom := &delivery.ReleasePolicy{Repo: "acme/shop", Publication: &delivery.PublicationPolicy{Target: "acme/docs", Branch: "site", SSHHost: "ssh.example.com", Workflow: "ship", PublishStep: "upload", CommitFormat: "docs {sha}", Labels: []string{"builder"}}}
	customGate := m
	customGate.DeploymentProof = p
	if customGate.ValidOfflineCallFor(sha, custom, time.Now()) {
		t.Fatal("accepted wrong SSH target")
	}
	historical := customGate
	scope := *m.PublicationScope
	scope.ApprovedAt = now
	historical.PublicationScope = &scope
	checkTimeBoundary(t, call.RestoredAt, func(at time.Time) bool { return historical.ValidOfflineCallFor(sha, r.Policy, at) })
	originalCall := call
	call.Destination = "git@ssh.example.com:acme/docs.git"
	call.Branch = "site"
	call.SSHCommand = "git-receive-pack 'acme/docs.git'"
	if !customGate.ValidOfflineCallFor(sha, custom, time.Now()) || customGate.ValidOfflineCallFor(sha, r.Policy, time.Now()) {
		t.Fatal("offline approval scope mismatch")
	}
	call = originalCall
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
		if _, err := deploymentSubmission(r, m, &bad, time.Now()); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	bad := *p
	bad.Pages = pages
	if _, err := deploymentSubmission(r, m, &bad, time.Now()); err == nil {
		t.Fatal("mixed proof")
	}
	bad = *p
	bad.Inputs.Workflow = hash
	if _, err := deploymentSubmission(r, m, &bad, time.Now()); err == nil {
		t.Fatal("wrong workflow")
	}
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	restarted := NewService(st, nil)
	restarted.stateRoot = s.stateRoot
	m, err = submitDrill(ctx, restarted, c, "passed", p, "")
	if err != nil || m.Status != delivery.MilestonePassed || !m.ValidDeploymentProof(r, time.Now()) {
		t.Fatalf("pass: %v %+v", err, m)
	}
	r.TestSchedule[0] = m
	rep := r.CheckReadiness(nil, nil, time.Now())
	if rep.PublicationKind != "offline_call" || len(rep.Unverified) != 4 || rep.MilestonesPassed != 1 {
		t.Fatalf("readiness %+v", rep)
	}
	r.Deployment.CandidateSHA = strings.Repeat("e", 40)
	if r.CheckReadiness(nil, nil, time.Now()).MilestonesPassed != 0 {
		t.Fatal("accepted stale candidate")
	}
	invalidateVerificationCase(nil, &m, "changed", true)
	if m.PublicationScope != nil || m.DeploymentProof != nil {
		t.Fatal("retained offline approval")
	}
}

func TestRecoveryOnlyPlanAndReplay(t *testing.T) {
	ctx := t.Context()
	project := delivery.Project{BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, WorkspaceID: "nerv", ProjectID: "nerv-prod", RepoID: "nerv", Zone: zone.Secure, DefaultEnvironment: delivery.EnvProduction, Milestones: []delivery.ProjectMilestoneSpec{{
		MilestoneID: drillID, Mode: delivery.MilestoneModeAgentAuto, OwnerSeat: "qa-soak", TestKind: delivery.RecoveryOnly, Checklist: []string{"교체", "복구"},
	}}}
	setup := func(s *Service) {
		s.WithWorkspaces(map[string]workspace.Workspace{"nerv": {ID: "nerv", Repositories: []string{"nerv"}, Seats: []string{"qa-soak"}}})
		s.WithProjects(map[string]delivery.Project{"nerv-prod": project})
	}
	s, dir, c := runningVerificationPlan(t, false, drillID, func(s *Service, r *delivery.Release) {
		setup(s)
		r.WorkspaceID = "nerv"
		if err := s.ResolveReleaseDefaultsFromProject(ctx, r.ProjectID, r, r.FreezeDate, r.ReleaseDate); err != nil {
			t.Fatal(err)
		}
	})
	for _, kind := range []string{"pages", "offline_call"} {
		explicit := project
		explicit.Milestones = []delivery.ProjectMilestoneSpec{project.Milestones[0]}
		explicit.Milestones[0].TestKind = kind
		explicit.Milestones[0].Checklist = []string{"교체", "복구", "게시"}
		if got := delivery.NormalizeProject(explicit).Milestones[0]; got.TestKind != kind || len(got.Checklist) != 3 {
			t.Fatal(got)
		}
	}
	for _, labels := range [][]string{nil, {"교체", "복구"}, {"교체", "복구", "격리 NERV 중단 중 별도 러너가 데모 게시 경로를 호출하는지 로컬 전송 대역으로 확인한다. GitHub 서비스·실제 게시 성공은 검증 범위에서 제외한다."}} {
		custom := project
		custom.Milestones = []delivery.ProjectMilestoneSpec{project.Milestones[0]}
		custom.Milestones[0].TestKind = ""
		custom.Milestones[0].Checklist = labels
		if delivery.NormalizeProject(custom).Milestones[0].TestKind == delivery.RecoveryOnly {
			t.Fatal("custom checklist changed policy")
		}
	}
	for _, gate := range []delivery.TestMilestone{
		{MilestoneID: drillID, StageID: "nerv-prod", Mode: delivery.MilestoneModeAgentAuto, RecoveryOnly: true},
		{MilestoneID: drillID, StageID: "other", Mode: delivery.MilestoneModeAgentAuto},
		{MilestoneID: drillID, StageID: "nerv-prod", Mode: delivery.MilestoneModeAgentAuto, TestKind: "pages"},
		{MilestoneID: drillID, StageID: "nerv-prod", Mode: delivery.MilestoneModeCIAuto},
		{MilestoneID: drillID, StageID: "nerv-prod", Mode: delivery.MilestoneModeAgentAuto, Checklist: []delivery.ChecklistItem{{ID: "chk-1"}}},
	} {
		if err := s.pinRecoveryTemplate(delivery.Release{Zone: zone.Secure, WorkspaceID: "nerv", ProjectID: "nerv-prod", TargetRepoID: "nerv"}, &gate); err == nil {
			t.Fatal("accepted invalid gate", gate)
		}
	}
	target := c.VerificationTarget
	checks := []delivery.ChecklistItem{{ID: "chk-1", Checked: true}, {ID: "chk-2", Checked: true}}
	p := &delivery.DeploymentProof{CandidateSHA: target.CandidateSHA, DrillRunID: "isolated-417", Replaced: true, Restarted: true, Restored: true}
	for _, mutate := range []func(*delivery.DeploymentProof){
		func(p *delivery.DeploymentProof) { p.Restored = false }, func(p *delivery.DeploymentProof) { p.Restarted = false }, func(p *delivery.DeploymentProof) { p.Replaced = false },
		func(p *delivery.DeploymentProof) { p.CandidateSHA = strings.Repeat("f", 40) }, func(p *delivery.DeploymentProof) { p.DrillRunID = "" }, func(p *delivery.DeploymentProof) { p.Pages = drillProof(target.CandidateSHA).Pages },
	} {
		bad := *p
		mutate(&bad)
		if _, err := submitDrillChecks(ctx, s, c, "passed", &bad, "", checks); err == nil {
			t.Fatal("accepted invalid recovery proof")
		}
	}
	if _, err := submitDrillChecks(ctx, s, c, "passed", nil, "", checks); err == nil {
		t.Fatal("missing drill")
	}
	if _, err := submitDrillChecks(ctx, s, c, "passed", p, "", checks[:1]); err == nil {
		t.Fatal("missing backup check")
	}
	m, err := submitDrillChecks(ctx, s, c, "blocked", nil, "", checks[:1])
	if err != nil || !m.RecoveryOnly || m.VerificationHold == nil || strings.Join(m.VerificationHold.Missing, ",") != "chk-2,candidate_drill" {
		t.Fatalf("hold=%+v err=%v", m.VerificationHold, err)
	}
	for _, prompt := range []string{buildReleaseVerificationPrompt(delivery.Release{}, m), remainingVerificationPrompt(delivery.Release{}, m, nil)} {
		if !strings.Contains(prompt, "recovery_only") || strings.Contains(prompt, "--pages-evidence") {
			t.Fatal(prompt)
		}
	}
	restart := func() *Service {
		st, err := jsonl.New(dir)
		if err != nil {
			t.Fatal(err)
		}
		svc := NewService(st, nil)
		svc.stateRoot = s.stateRoot
		setup(svc)
		return svc
	}
	s = restart()
	if _, err = submitDrillChecks(ctx, s, c, "passed", p, "", checks); err != nil {
		t.Fatal(err)
	}
	s = restart()
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	r := rels[target.ReleaseID]
	m = r.TestSchedule[0]
	rep := r.CheckReadiness(nil, nil, time.Now())
	if rep.PublicationKind != delivery.RecoveryOnly || rep.MilestonesPassed != 1 || !m.ValidDeploymentProof(r, time.Now()) || m.DeploymentProof.DrillRunID != p.DrillRunID || len(m.Comments) == 0 {
		t.Fatalf("replay %+v %+v", rep, m)
	}
	legacy := m
	legacy.TestKind = ""
	legacy.RecoveryOnly = false
	if legacy.ValidDeploymentProof(r, time.Now()) {
		t.Fatal("legacy checklist deletion bypass")
	}
	foreign := m
	foreign.StageID = "orders-live"
	other := r
	other.WorkspaceID, other.ProjectID, other.TargetIDs = "retail", "orders-live", []string{"orders-live"}
	if !foreign.ValidDeploymentProof(other, time.Now()) {
		t.Fatal("proof depends on project name")
	}
	m.Checklist = m.Checklist[:1]
	if m.ValidDeploymentProof(r, time.Now()) {
		t.Fatal("deleted recovery check")
	}
	r.TestSchedule = append(r.TestSchedule, delivery.TestMilestone{StageID: "nerv-staging", MilestoneID: "demo-deploy", Mode: delivery.MilestoneModeCIAuto, Status: delivery.MilestoneFailed, Title: "demo-deploy"})
	if x := r.CheckReadiness(nil, nil, time.Now()); x.Ready || !strings.Contains(strings.Join(x.Blockers, " "), "demo-deploy") {
		t.Fatal(x)
	}
	next := strings.Repeat("c", 40)
	changed, err := s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{CandidateSHA: &next})
	if err != nil {
		t.Fatal(err)
	}
	again := changed.TestSchedule[0]
	if !again.RecoveryOnly || again.DeploymentProof != nil || again.Status != delivery.MilestonePending || again.Checklist[0].Checked || len(again.Comments) < len(m.Comments) {
		t.Fatal(again)
	}
}

func TestPinnedPublicationAcrossRestart(t *testing.T) {
	target := &delivery.PublicationPolicy{Target: "acme/site", Branch: "www", SSHHost: "git.example.org", Labels: []string{"linux", "team"}, Workflow: "Docs", PublishStep: "Deploy site", CommitFormat: "Ship {repo} {sha} to {branch}"}
	_, dir, c := runningVerificationPlan(t, true, drillID, func(s *Service, r *delivery.Release) {
		r.ProjectID = "live"
		r.TargetIDs = []string{"live"}
		r.TargetRepoID = "shop"
		r.TestSchedule[0].StageID = "live"
		stage := delivery.Project{BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "live", RepoID: "shop", Zone: r.Zone, Policy: &delivery.ReleasePolicy{Repo: "acme/shop", Publication: target}, Milestones: []delivery.ProjectMilestoneSpec{{MilestoneID: drillID, Mode: "agent_auto"}}}
		s.WithProjects(map[string]delivery.Project{"live": stage})
		bad := *r
		bad.Policy = &delivery.ReleasePolicy{}
		if _, err := s.PlanRelease(t.Context(), bad); err == nil {
			t.Fatal("accepted client policy")
		}
	})
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	restarted := NewService(st, nil)
	releases, err := restarted.ListReleases(t.Context(), zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	r := releases[c.VerificationTarget.ReleaseID]
	m := r.TestSchedule[0]
	sha := r.Deployment.CandidateSHA
	proof := drillProof(sha)
	if _, err := deploymentSubmission(r, m, proof, time.Now()); err == nil {
		t.Fatal("accepted legacy target")
	}
	page := proof.Pages
	page.Branch = "www"
	page.JobURL = "https://github.com/acme/shop/actions/runs/123/job/456"
	page.CommitURL = "https://github.com/acme/site/commit/" + page.DemoCommit
	page.CommitMessage = "Ship acme/shop " + sha + " to www"
	page.Workflow = "Docs"
	page.PublishStep = "Deploy site"
	page.Labels = []string{"team", "linux"}
	if !strings.Contains(buildReleaseVerificationPrompt(r, m), "acme/site") {
		t.Fatal("missing pinned target")
	}
	for _, mutate := range []func(*delivery.PagesProof){
		func(p *delivery.PagesProof) { p.Branch = "main" },
		func(p *delivery.PagesProof) { p.Labels = []string{"team"} },
		func(p *delivery.PagesProof) { p.PublishStep = "Other" },
		func(p *delivery.PagesProof) { p.CommitMessage = "other" },
		func(p *delivery.PagesProof) { p.SourceSHA = strings.Repeat("c", 40) },
	} {
		bad := *page
		mutate(&bad)
		if bad.ValidFor(r.Policy, time.Now()) {
			t.Fatal("accepted altered target")
		}
	}
	if page.ValidFor(&delivery.ReleasePolicy{}, time.Now()) {
		t.Fatal("accepted missing policy")
	}
	got, err := submitDrill(t.Context(), restarted, c, "passed", proof, "")
	if err != nil || !got.ValidDeploymentProof(r, time.Now()) {
		t.Fatal(err)
	}
}

func TestPolicyStageCannotBeSubstituted(t *testing.T) {
	stage := delivery.Project{ProjectID: "live", RepoID: "shop", Zone: zone.Secure, Policy: &delivery.ReleasePolicy{SelfDeployID: "boot", SoakID: "watch"}, Milestones: []delivery.ProjectMilestoneSpec{
		{MilestoneID: "boot", Mode: "script", Script: "scripts/boot.sh"}, {MilestoneID: "watch", Mode: "agent_auto"},
	}}
	svc := NewService(nil, nil).WithProjects(map[string]delivery.Project{"live": stage})
	r := delivery.Release{Zone: zone.Secure, ProjectID: "live", TargetRepoID: "shop", TestSchedule: []delivery.TestMilestone{
		{MilestoneID: "boot", StageID: "live", Mode: "script", Script: "scripts/boot.sh", Status: "pending"},
		{MilestoneID: "watch", StageID: "live", Mode: "agent_auto", Status: "pending"},
	}}
	if err := svc.pinReleasePolicy(&r); err != nil {
		t.Fatal(err)
	}
	svc.WithProjects(map[string]delivery.Project{"live": {Zone: r.Zone, RepoID: "other"}})
	if svc.resolveReleaseRepoID(r, "live") != "shop" {
		t.Fatal("project edit redirected deployment")
	}
	svc.WithProjects(map[string]delivery.Project{"live": stage})
	if checkPolicyReview(r, r.TestSchedule[:1]) == nil {
		t.Fatal("deleted observation")
	}
	other := r.TestSchedule[0]
	other.Script = "scripts/fake.sh"
	if checkPolicyReview(r, []delivery.TestMilestone{other, r.TestSchedule[1]}) == nil {
		t.Fatal("substituted deployment")
	}
	r.Policy = nil
	r.TestSchedule[1].StageID = "other"
	if err := svc.pinReleasePolicy(&r); err == nil {
		t.Fatal("moved observation outside dependency")
	}
}

// Revisit the earlier instant after a pass to catch accidental dependence on wall time or cached verdicts.
func checkTimeBoundary(t *testing.T, end time.Time, valid func(time.Time) bool) {
	t.Helper()
	for _, delta := range []time.Duration{-time.Nanosecond, 0, time.Nanosecond, -time.Nanosecond} {
		if got := valid(end.Add(delta)); got != (delta >= 0) {
			t.Fatalf("evidence at %s, evaluation offset %v: valid=%v", end, delta, got)
		}
	}
}

func TestDeploymentProofHistoricalReadiness(t *testing.T) {
	sha := strings.Repeat("a", 40)
	p := drillProof(sha)
	scope := &delivery.PublicationScope{CandidateSHA: sha, ApprovedBy: "manager", Reason: "drill", Kind: delivery.PagesPublication, ApprovedAt: p.Pages.OutageStart}
	checkTimeBoundary(t, scope.ApprovedAt, func(at time.Time) bool { return scope.ValidFor(sha, nil, at) })
	r := delivery.Release{Deployment: delivery.DeploymentPlan{CandidateSHA: sha}, TestSchedule: []delivery.TestMilestone{{MilestoneID: delivery.IndependentDeploymentID, Mode: delivery.MilestoneModeAgentAuto, Status: delivery.MilestonePassed, DeploymentProof: p, PublicationScope: scope}}}
	checkTimeBoundary(t, p.Pages.OutageEnd, func(at time.Time) bool { return r.CheckReadiness(nil, nil, at).MilestonesPassed == 1 })
}
