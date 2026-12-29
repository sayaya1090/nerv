package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type spyCellProvider struct {
	dir             string
	workCellCreated int
	commitCalled    int
}

func (c *spyCellProvider) CreateWorkCell(_ context.Context, _, _ string, _ zone.Zone, _ string) (port.Cell, error) {
	c.workCellCreated++
	return port.Cell{Path: c.dir}, nil
}
func (c *spyCellProvider) CommitWorkCell(_ context.Context, cell port.Cell, _ string) (port.Cell, bool, error) {
	c.commitCalled++
	return cell, false, nil
}
func (c *spyCellProvider) CreateVerifyCell(_ context.Context, _ port.Cell) (port.Cell, error) {
	return port.Cell{Path: c.dir}, nil
}
func (c *spyCellProvider) CreateIntegrationCell(_ context.Context, _, _ string) (port.Cell, error) {
	return port.Cell{Path: c.dir}, nil
}
func (c *spyCellProvider) MergeIntoIntegration(_ context.Context, _ port.Cell, _, _ string) (string, error) {
	return "", nil
}
func (c *spyCellProvider) AdvanceBranch(_ context.Context, _, _ string) error { return nil }
func (c *spyCellProvider) TreeHash(_ context.Context, _ string) (string, error) {
	return "tree-unchanged", nil
}
func (c *spyCellProvider) Cleanup(_ context.Context, _ port.Cell) error { return nil }

type spyConsultDelegate struct {
	consultCalled int
	executeCalled int
	lastMode      string
}

func (d *spyConsultDelegate) Name() string        { return "spy" }
func (d *spyConsultDelegate) ModelFamily() string { return "spy" }
func (d *spyConsultDelegate) Probe(_ context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: "spy"}, nil
}
func (d *spyConsultDelegate) Consult(_ context.Context, _ port.ConsultRequest) (port.RunOutput, error) {
	d.consultCalled++
	d.lastMode = "consult"
	return port.RunOutput{Text: "verified checklist items read-only"}, nil
}
func (d *spyConsultDelegate) Execute(_ context.Context, _ port.ExecuteRequest) (port.RunOutput, error) {
	d.executeCalled++
	d.lastMode = "execute"
	return port.RunOutput{Text: "should not execute"}, nil
}
func (d *spyConsultDelegate) Verify(_ context.Context, _ port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "ok"}, nil
}
func (d *spyConsultDelegate) Interrupt(_ context.Context, _ string) error { return nil }

func TestOutOfBandVerificationEvidenceInstructions(t *testing.T) {
	r := delivery.Release{ReleaseID: "REL-1"}
	m := delivery.TestMilestone{MilestoneID: "out-of-band-deploy"}
	for _, prompt := range []string{buildReleaseVerificationPrompt(r, m), remainingVerificationPrompt(r, m, nil)} {
		for _, want := range []string{"nerv_hub_overview", "verify-out-of-band.py", "--pages-evidence", "중단 구간", "running", "ask_operator", "passed", "failed"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("missing %q in %s", want, prompt)
			}
		}
	}
	m.MilestoneID = "other"
	if strings.Contains(buildReleaseVerificationPrompt(r, m), "verify-out-of-band.py") {
		t.Fatal("unrelated verification instructed to run a drill")
	}
}

func TestReleaseAgentVerification_FourHardConstraintsAndMCPChecklist(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	svc.stateRoot = t.TempDir()

	// Provision two seats so cross-verification prefers the non-author seat ("qa-reviewer").
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "dev-author", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: "local", Delegate: "spy", AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "qa-reviewer", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: "local", Delegate: "spy", AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}

	// Open a regular feature case authored by dev-author.
	if _, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID: "CASE-FEAT-1", Goal: "Feature work", Zone: zone.Secure,
		AssignedSeat: "dev-author", MaxMinutes: 30, MaxCostUSD: 5,
	}); err != nil {
		t.Fatal(err)
	}

	// Validate ProjectMilestoneSpec supports mode: "agent_auto".
	proj := delivery.Project{
		BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "st-stg",
		Name:               "Staging",
		Zone:               zone.Secure,
		RepoID:             "nerv",
		DefaultEnvironment: delivery.EnvStaging,
		DefaultStrategy:    delivery.StrategyRolling,
		Milestones: []delivery.ProjectMilestoneSpec{
			{
				MilestoneID: "sec-check",
				Title:       "보안 구역 회귀 점검",
				Mode:        "agent_auto",
				Checklist:   []string{"secure/open 격리 확인", "권한 경계 확인"},
			},
		},
	}
	if err := delivery.ValidateProject(proj); err != nil {
		t.Fatalf("ValidateProject failed for agent_auto: %v", err)
	}
	svc.WithProjects(map[string]delivery.Project{"st-stg": proj})

	sha := "1111111111111111111111111111111111111111"
	rel := delivery.Release{
		ReleaseID:     "REL-AGENT-1",
		ProjectID:     "st-stg",
		TargetIDs:     []string{"st-stg"},
		TargetRepoID:  "nerv",
		Version:       "v1.0.0",
		Title:         "Agent Auto Verify Release",
		Zone:          zone.Secure,
		FreezeDate:    "2026-12-14",
		ReleaseDate:   "2026-12-14",
		IncludedCases: []string{"CASE-FEAT-1"},
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID: "sec-check",
				StageID:     "st-stg",
				Mode:        "agent_auto",
				Title:       "보안 구역 회귀 점검",
				PlannedDate: "2026-12-14",
				Status:      delivery.MilestonePending,
				Checklist: []delivery.ChecklistItem{
					{ID: "chk-1", Label: "secure/open 격리 확인"},
					{ID: "chk-2", Label: "권한 경계 확인"},
				},
			},
			{
				MilestoneID: "other-ms",
				StageID:     "st-stg",
				Mode:        "manual",
				Title:       "기타 수동 점검",
				PlannedDate: "2026-12-14",
				Status:      delivery.MilestonePending,
			},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			CandidateSHA: sha,
			RollbackRef:  "v0.9.9",
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	// Trigger StartReleaseTestsWithOptions -> creates verification case with cross-verification seat ("qa-reviewer").
	if err := svc.StartReleaseTestsWithOptions(ctx, "REL-AGENT-1", ReleaseTestStartOptions{}); err != nil {
		t.Fatalf("StartReleaseTestsWithOptions: %v", err)
	}
	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	gotRel := rels["REL-AGENT-1"]
	vcID := gotRel.TestSchedule[0].VerificationCaseID
	if vcID == "" {
		t.Fatalf("expected verification_case_id bound on agent_auto milestone, got %+v", gotRel.TestSchedule[0])
	}
	if gotRel.TestSchedule[0].Status != delivery.MilestoneRunning {
		t.Fatalf("expected milestone status=running, got %s", gotRel.TestSchedule[0].Status)
	}
	if gotRel.TestSchedule[0].OwnerSeat != "qa-reviewer" {
		t.Fatalf("expected cross-verification seat qa-reviewer, got %q", gotRel.TestSchedule[0].OwnerSeat)
	}
	vc, err := svc.LoadCase(ctx, vcID)
	if err != nil {
		t.Fatalf("LoadCase(%s): %v", vcID, err)
	}
	if vc.VerificationTarget == nil || vc.VerificationTarget.ReleaseID != "REL-AGENT-1" || vc.VerificationTarget.MilestoneID != "sec-check" || vc.VerificationTarget.CandidateSHA != sha {
		t.Fatalf("unexpected verification_target on case: %+v", vc.VerificationTarget)
	}

	// Hard Constraint 2 (Idempotency): re-running RunReleaseTests without force does NOT duplicate the case.
	_, sameVCID, err := svc.RunReleaseAgentVerificationMilestone(ctx, "REL-AGENT-1", "sec-check", false)
	if err != nil {
		t.Fatalf("idempotent RunReleaseAgentVerificationMilestone: %v", err)
	}
	if sameVCID != vcID {
		t.Fatalf("expected idempotent verification_case_id %s, got %s", vcID, sameVCID)
	}

	// Hard Constraint 1: Verification case MUST be rejected from release included_cases (PlanRelease & UpdateReleasePlan).
	_, err = svc.UpdateReleasePlan(ctx, "REL-AGENT-1", ReleasePlanPatch{
		IncludedCases: []string{"CASE-FEAT-1", vcID},
		HasCases:      true,
	})
	if !errors.Is(err, ErrVerificationCaseNotReleasable) {
		t.Fatalf("expected ErrVerificationCaseNotReleasable from UpdateReleasePlan, got %v", err)
	}
	badRel := rel
	badRel.ReleaseID = "REL-AGENT-BAD"
	badRel.IncludedCases = []string{vcID}
	if _, err := svc.PlanRelease(ctx, badRel); !errors.Is(err, ErrVerificationCaseNotReleasable) {
		t.Fatalf("expected ErrVerificationCaseNotReleasable from PlanRelease, got %v", err)
	}

	// Hard Constraint 3: SolveCaseAutonomously on a verification case MUST run strictly in Consult mode
	// even though qa-reviewer is a BackendDev seat capable of autonomous write execution!
	spy := &spyConsultDelegate{}
	spyCells := &spyCellProvider{dir: t.TempDir()}
	svc.WithExecutionEngine(spyCells, nil, map[string]port.DelegateAdapter{"spy": spy})
	res, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: vcID, SeatID: "qa-reviewer"})
	if err != nil {
		t.Fatalf("SolveCaseAutonomously on verification case: %v", err)
	}
	if res.ResultingHillState == "verified" || !strings.Contains(res.Output, "저장되지 않았습니다") {
		t.Fatalf("a report alone cannot complete a verification: %+v", res)
	}
	if res.Mode != "consult" || spy.consultCalled == 0 || spy.executeCalled != 0 {
		t.Fatalf("expected strict consult-only execution (consult=%d execute=%d mode=%q)", spy.consultCalled, spy.executeCalled, res.Mode)
	}
	if spyCells.commitCalled != 0 {
		t.Fatalf("expected zero commits for read-only verification case (commit=%d)", spyCells.commitCalled)
	}

	// Hard Constraint 4: MCP nerv_release_update_milestone rejects out-of-scope milestone updates
	// when called from a verification case caller scope.
	qaSeat := archetype.Seat{SeatID: "qa-reviewer", Zone: zone.Secure}
	scopedCtx := WithMCPCallerScope(ctx, MCPCallerScope{
		Role:               "operator",
		CaseID:             vcID,
		VerificationTarget: vc.VerificationTarget,
	})
	badArgs, _ := json.Marshal(map[string]any{
		"release_id":   "REL-AGENT-1",
		"milestone_id": "other-ms",
		"status":       "passed",
	})
	if _, _, err := svc.handleSystemMCP(scopedCtx, qaSeat, "nerv_release_update_milestone", badArgs); !errors.Is(err, ErrVerificationMilestoneScopeDenied) {
		t.Fatalf("expected ErrVerificationMilestoneScopeDenied for other milestone, got %v", err)
	}

	// Partial evidence must leave the same case open without satisfying completion.
	waitArgs := []byte(`{"release_id":"REL-AGENT-1","milestone_id":"sec-check","status":"running","checklist":[{"id":"chk-1","checked":true}],"comment":"권한 확인 대기"}`)
	if _, _, err := svc.handleSystemMCP(scopedCtx, qaSeat, "nerv_release_update_milestone", waitArgs); err != nil {
		t.Fatal(err)
	}
	if err := svc.checkConsultationTarget(ctx, vc, false); err != nil {
		t.Fatal(err)
	}
	if err := svc.checkConsultationTarget(ctx, vc, true); !errors.Is(err, ErrInvalidReleaseState) {
		t.Fatalf("pending evidence allowed completion: %v", err)
	}
	waiting, id, err := svc.RunReleaseAgentVerificationMilestone(ctx, rel.ReleaseID, "sec-check", false)
	if err != nil || id != vcID {
		t.Fatalf("waiting verification changed: %s %v", id, err)
	}
	if m := waiting.TestSchedule[0]; m.Status != delivery.MilestoneRunning || !m.Checklist[0].Checked || m.Checklist[1].Checked {
		t.Fatalf("partial verification lost: %+v", m)
	}

	// Valid MCP call: updates individual checklist items + comment/report + status=failed (keeps case active/unarchived).
	failArgs, _ := json.Marshal(map[string]any{
		"release_id":   "REL-AGENT-1",
		"milestone_id": "sec-check",
		"status":       "failed",
		"checklist": []map[string]any{
			{"id": "chk-1", "checked": true},
			{"id": "chk-2", "checked": false},
		},
		"comment": "권한 경계 테스트 1건 실패",
	})
	if _, _, err := svc.handleSystemMCP(scopedCtx, qaSeat, "nerv_release_update_milestone", failArgs); err != nil {
		t.Fatalf("mcpReleaseUpdateMilestone failed: %v", err)
	}
	if svc.GetCaseArchive(vcID, zone.Secure, zone.Secure).Archived {
		t.Fatalf("expected verification case to remain unarchived when milestone status=failed")
	}

	// Valid MCP call: all checklist items checked + report + status=passed -> auto-archives verification case!
	passArgs, _ := json.Marshal(map[string]any{
		"release_id":     "REL-AGENT-1",
		"milestone_id":   "sec-check",
		"status":         "passed",
		"checklist":      []map[string]any{{"id": "chk-1", "checked": true}, {"id": "chk-2", "checked": true}},
		"report":         "모든 보안 구역 격리 및 권한 경계 항목 통과",
		"evidence_name":  "QA 검증 보고",
		"evidence_value": "2/2 체크리스트 통과",
	})
	if _, _, err := svc.handleSystemMCP(scopedCtx, qaSeat, "nerv_release_update_milestone", passArgs); err != nil {
		t.Fatalf("mcpReleaseUpdateMilestone passed: %v", err)
	}
	rels, _ = svc.ListReleases(ctx, zone.Secure)
	finalMS := rels["REL-AGENT-1"].TestSchedule[0]
	if finalMS.CompletionKind != "agent" || finalMS.CompletionActor != "agent:"+qaSeat.SeatID || finalMS.RemainingChecks == nil || *finalMS.RemainingChecks != 0 {
		t.Fatalf("missing agent audit: %+v", finalMS)
	}
	if finalMS.Status != delivery.MilestonePassed {
		t.Fatalf("expected sec-check status=passed, got %s", finalMS.Status)
	}
	if len(finalMS.Checklist) != 2 || !finalMS.Checklist[0].Checked || !finalMS.Checklist[1].Checked {
		t.Fatalf("expected both checklist items checked, got %+v", finalMS.Checklist)
	}
	if len(finalMS.Comments) < 2 || !strings.Contains(finalMS.Comments[len(finalMS.Comments)-1].Text, "모든 보안 구역 격리") {
		t.Fatalf("expected verification report comment recorded, got %+v", finalMS.Comments)
	}
	if len(finalMS.Evidence) == 0 || finalMS.Evidence[0].Name != "QA 검증 보고" {
		t.Fatalf("expected evidence recorded alongside status transition, got %+v", finalMS.Evidence)
	}
	if !svc.GetCaseArchive(vcID, zone.Secure, zone.Secure).Archived {
		t.Fatalf("expected verification case %s to be auto-archived when milestone passed", vcID)
	}
	finalVC, err := svc.LoadCase(ctx, vcID)
	if err != nil {
		t.Fatalf("LoadCase(%s) after milestone pass: %v", vcID, err)
	}
	if finalVC.State != caseflow.Verified {
		t.Fatalf("expected verification case %s state=verified after milestone pass, got %s", vcID, finalVC.State)
	}
}

func TestReleaseAgentVerify_AutoArchiveTransitionsCaseToVerified(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, _, vcBefore := runningSoakCase(t, false)
	vcID := vcBefore.ID
	qaSeat := archetype.Seat{SeatID: "qa-soak", Zone: zone.Secure}
	scopedCtx := WithMCPCallerScope(ctx, MCPCallerScope{
		Role:               "operator",
		CaseID:             vcID,
		VerificationTarget: vcBefore.VerificationTarget,
	})
	passArgs, _ := json.Marshal(map[string]any{
		"release_id":   "REL-SOAK-880",
		"milestone_id": "post-prod-soak",
		"status":       "passed",
		"report":       "운영 안정화 지표 정상 확인",
	})
	if _, _, err := svc.handleSystemMCP(scopedCtx, qaSeat, "nerv_release_update_milestone", passArgs); err != nil {
		t.Fatalf("nerv_release_update_milestone(passed): %v", err)
	}

	vcAfter, err := svc.LoadCase(ctx, vcID)
	if err != nil {
		t.Fatalf("LoadCase(%s) after pass: %v", vcID, err)
	}
	if vcAfter.State != caseflow.Verified {
		t.Fatalf("expected verification case %s state=verified, got %s", vcID, vcAfter.State)
	}
	if !svc.GetCaseArchive(vcID, zone.Secure, zone.Secure).Archived {
		t.Fatalf("expected verification case %s to be auto-archived", vcID)
	}
}

func TestReleaseAgentStageOwners(t *testing.T) {
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, nil)
	svc.stateRoot = t.TempDir()
	ws := workspace.Workspace{ID: "w", Repositories: []string{"nerv"}, Seats: []string{"author", "qa-a", "qa-b", "open-qa"}}
	svc.WithWorkspaces(map[string]workspace.Workspace{"w": ws})
	for _, id := range []string{"author", "qa-a", "qa-b", "outside", "open-qa"} {
		z := zone.Secure
		if id == "open-qa" {
			z = zone.Open
		}
		ep := zone.EndpointProfile{Name: string(z), Zone: z, ApprovedForSecure: z == zone.Secure}
		if err := svc.ProvisionSeat(ctx, archetype.Seat{SeatID: id, ArchetypeID: archetype.BackendDev, Zone: z, EndpointProfile: ep.Name, Delegate: "spy", AllowedNamespaces: []string{"services/**"}}, ep); err != nil {
			t.Fatal(err)
		}
	}
	p := delivery.Project{BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "st", Name: "Stage", Zone: zone.Secure, WorkspaceID: "w", RepoID: "nerv", DefaultPlannerSeat: "author", DefaultEnvironment: delivery.EnvStaging, DefaultStrategy: delivery.StrategyRolling}
	for _, id := range []string{"one", "two", "auto"} {
		p.Milestones = append(p.Milestones, delivery.ProjectMilestoneSpec{MilestoneID: id, Title: id, Mode: "agent_auto", Checklist: []string{"verify"}})
	}
	for _, id := range []string{"missing", "outside", "open-qa"} {
		p.Milestones[0].OwnerSeat = id
		if _, err := svc.UpsertProject(ctx, p); err == nil || !strings.Contains(err.Error(), "다시 지정") {
			t.Fatalf("invalid %s: %v", id, err)
		}
	}
	p.Milestones[0].OwnerSeat = " qa-b "
	p.Milestones[1].OwnerSeat = "qa-a"
	p.Milestones = append(p.Milestones, delivery.ProjectMilestoneSpec{MilestoneID: "manual", Title: "manual", Mode: "manual", OwnerSeat: "outside"})
	if _, err := svc.UpsertProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	saved, ok := svc.GetProject("st", zone.Secure)
	if !ok || saved.Milestones[0].OwnerSeat != "qa-b" || saved.Milestones[3].OwnerSeat != "" {
		t.Fatal(saved)
	}
	rel := delivery.Release{ReleaseID: "REL-924", Version: "v1.2.3", Title: "Verification", FreezeDate: "2026-12-13", ReleaseDate: "2026-12-14", Deployment: delivery.DeploymentPlan{CandidateSHA: strings.Repeat("1", 40), RollbackRef: "v1.2.2"}}
	resolve := func(r *delivery.Release) {
		t.Helper()
		if err := svc.ResolveReleaseDefaultsFromProject(ctx, "st", r, r.FreezeDate, r.ReleaseDate); err != nil {
			t.Fatal(err)
		}
	}
	existing := rel
	existing.TestSchedule = []delivery.TestMilestone{{MilestoneID: "one", OwnerSeat: "author"}, {MilestoneID: "two", VerificationCaseID: "CASE-OLD", Status: delivery.MilestonePassed}}
	resolve(&existing)
	if existing.TestSchedule[0].OwnerSeat != "author" || existing.TestSchedule[1].OwnerSeat != "" || existing.TestSchedule[1].VerificationCaseID != "CASE-OLD" {
		t.Fatal(existing.TestSchedule)
	}
	resolve(&rel)
	for i, want := range []string{"qa-b", "qa-a", "", "author"} {
		if rel.TestSchedule[i].OwnerSeat != want {
			t.Fatal(rel.TestSchedule)
		}
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatal(err)
	}
	ws.Seats = []string{"author", "qa-a"}
	svc.WithWorkspaces(map[string]workspace.Workspace{"w": ws})
	if _, _, err := svc.RunReleaseAgentVerificationMilestone(ctx, rel.ReleaseID, "one", false); err == nil || !strings.Contains(err.Error(), "다시 지정") {
		t.Fatalf("stale owner: %v", err)
	}
	ws.Seats = append(ws.Seats, "qa-b")
	svc.WithWorkspaces(map[string]workspace.Workspace{"w": ws})
	for i, id := range []string{"one", "two"} {
		_, cid, err := svc.RunReleaseAgentVerificationMilestone(ctx, rel.ReleaseID, id, false)
		if err != nil {
			t.Fatal(err)
		}
		c, err := svc.LoadCase(ctx, cid)
		if err != nil || c.AssignedSeat != rel.TestSchedule[i].OwnerSeat {
			t.Fatalf("case %s: %+v %v", cid, c, err)
		}
	}
}

func runningSoakCase(t *testing.T, manual bool) (*Service, string, *caseflow.Case) {
	t.Helper()
	return runningVerificationCase(t, manual, "post-prod-soak")
}
func runningVerificationCase(t *testing.T, manual bool, milestoneID string) (*Service, string, *caseflow.Case) {
	return runningVerificationPlan(t, manual, milestoneID, func(s *Service, r *delivery.Release) {
		policy := &delivery.ReleasePolicy{}
		switch milestoneID {
		case drillID:
			policy.Repo, policy.Publication = (*delivery.ReleasePolicy)(nil).PublicationTarget()
		case "post-prod-soak":
			policy.SoakID = milestoneID
		default:
			return
		}
		s.WithProjects(map[string]delivery.Project{r.ProjectID: {BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, RepoID: r.TargetRepoID, Zone: r.Zone, Policy: policy, Milestones: []delivery.ProjectMilestoneSpec{{MilestoneID: milestoneID, Mode: delivery.MilestoneModeAgentAuto}}}})
	})
}

func runningVerificationPlan(t *testing.T, manual bool, milestoneID string, configure func(*Service, *delivery.Release)) (*Service, string, *caseflow.Case) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	svc.stateRoot = t.TempDir()

	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "qa-soak", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: "local", Delegate: "spy", AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}

	rel := delivery.Release{
		ReleaseID:    "REL-SOAK-880",
		ProjectID:    "nerv-prod",
		TargetIDs:    []string{"nerv-prod"},
		TargetRepoID: "nerv",
		Version:      "v0.10.95",
		Title:        "Post-prod soak verification",
		Zone:         zone.Secure,
		FreezeDate:   "2026-12-26",
		ReleaseDate:  "2026-12-26",
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID: milestoneID,
				StageID:     "nerv-prod",
				Mode:        "agent_auto",
				Title:       "운영 배포 후 안정화 모니터링",
				PlannedDate: "2026-12-26",
				Status:      delivery.MilestonePending,
			},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvProduction,
			Strategy:     delivery.StrategyRolling,
			CandidateSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			RollbackRef:  "v0.10.94",
		},
	}
	if manual {
		rel.TestSchedule[0].Checklist = []delivery.ChecklistItem{{ID: "observe", Label: "Observe"}}
	}
	svc.WithProjects(map[string]delivery.Project{"nerv-prod": {ProjectID: "nerv-prod", RepoID: "nerv", Zone: zone.Secure, BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}}})
	if configure != nil {
		configure(svc, &rel)
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	_, vcID, err := svc.RunReleaseAgentVerificationMilestone(ctx, "REL-SOAK-880", milestoneID, false)
	if err != nil {
		t.Fatalf("RunReleaseAgentVerificationMilestone: %v", err)
	}
	vc, err := svc.LoadCase(ctx, vcID)
	if err != nil {
		t.Fatalf("LoadCase(%s): %v", vcID, err)
	}
	// Simulate the verification case currently running in investigating state (as during an active consult turn).
	moveData, _ := json.Marshal(hillMovedPayload{
		From:            vc.State,
		To:              caseflow.Investigating,
		AssignedSeat:    vc.AssignedSeat,
		AssignedSession: vc.AssignedSession,
		Reason:          "starting soak verification",
	})
	if _, err := st.AppendCase(ctx, vcID, ledger.Event{
		Type:   ledger.HillMoved,
		CaseID: vcID,
		Zone:   vc.Zone,
		Actor:  ledger.Actor{Kind: "coordinator", ID: "nerv"},
		Data:   moveData,
	}); err != nil {
		t.Fatalf("AppendCase(HillMoved -> investigating): %v", err)
	}
	vcBefore, err := svc.LoadCase(ctx, vcID)
	if err != nil || vcBefore.State != caseflow.Investigating {
		t.Fatalf("expected case state=investigating before milestone pass, got state=%v err=%v", vcBefore.State, err)
	}

	return svc, dir, vcBefore
}

func TestReleaseAgentVerifyOperatorCompletionRestart(t *testing.T) {
	for _, kind := range []string{"manual", "waived"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			svc, dir, vc := runningSoakCase(t, true)
			const rel = "REL-SOAK-880"
			const ms = "post-prod-soak"
			if _, err := svc.SaveCaseSteps(vc.ID, vc.Zone, []CaseStep{{Title: "finished", Status: CaseStepDone}, {Title: "pending", Status: CaseStepPending}}); err != nil {
				t.Fatal(err)
			}
			status := delivery.MilestonePassed
			decision := ""
			if kind == "waived" {
				status = delivery.MilestoneWaived
				decision = "dec_soak"
				if _, _, err := svc.UpdateReleaseMilestone(ctx, rel, ms, status, "", decision, "operator"); !errors.Is(err, ErrWaiveApprovalRequired) {
					t.Fatal(err)
				}
				if err := svc.RequestMilestoneWaive(ctx, vc.ID, decision, rel, ms, "maintenance"); err != nil {
					t.Fatal(err)
				}
				if err := svc.ResolveDecision(ctx, vc.ID, decision, "approve_waive"); err != nil {
					t.Fatal(err)
				}
			}
			if _, _, err := svc.UpdateReleaseMilestoneWithMeta(ctx, rel, ms, status, "evidence", decision, "operator", &MilestoneMetaPatch{AddComment: "maintenance"}); err != nil {
				t.Fatal(err)
			}
			store, err := jsonl.New(dir)
			if err != nil {
				t.Fatal(err)
			}
			replay := NewService(store, nil)
			replay.stateRoot = svc.stateRoot
			if err := replay.RecoverReleaseTests(ctx); err != nil {
				t.Fatal(err)
			}
			r, id, err := replay.RunReleaseAgentVerificationMilestone(ctx, rel, ms, false)
			if err != nil || id != vc.ID {
				t.Fatalf("requeued %s %v", id, err)
			}
			m := r.TestSchedule[0]
			if m.CompletionKind != kind || m.CompletionActor != "operator" || m.CompletionReason != "maintenance" || m.ArtifactURI != "evidence" || m.WaiveDecisionID != decision || m.RemainingChecks == nil || *m.RemainingChecks != 1 || m.RemainingTodos == nil || *m.RemainingTodos != 1 || m.Checklist[0].Checked {
				t.Fatalf("lost completion: %+v", m)
			}
			after, err := replay.LoadCase(ctx, vc.ID)
			if err != nil || after.State != caseflow.Closed || !replay.GetCaseArchive(vc.ID, vc.Zone, vc.Zone).Archived || len(replay.ListCaseSteps(vc.ID, vc.Zone, vc.Zone)) != 2 {
				t.Fatalf("closure %+v %v", after, err)
			}
			late := WithMCPCallerScope(ctx, MCPCallerScope{CaseID: vc.ID, VerificationTarget: vc.VerificationTarget})
			if _, _, err := replay.UpdateReleaseMilestone(late, rel, ms, delivery.MilestonePassed, "", "", "qa"); !errors.Is(err, ErrVerificationMilestoneScopeDenied) {
				t.Fatalf("late agent: %v", err)
			}
		})
	}
}
