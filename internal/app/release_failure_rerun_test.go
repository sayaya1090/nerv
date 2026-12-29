package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func failedRetro(t *testing.T) (*Service, delivery.Release, *recoveryDelegate) {
	t.Helper()
	s, _, c := runningVerificationCase(t, false, "post-release-retro")
	rels, err := s.ListReleases(t.Context(), c.Zone)
	if err != nil {
		t.Fatal(err)
	}
	r := rels[c.VerificationTarget.ReleaseID]
	r.TestSchedule[0].Status = delivery.MilestoneFailed
	r.TestSchedule[0].Evidence = []delivery.TestEvidence{{Name: "failure", Value: "prior run"}}
	r.TestSchedule = append(r.TestSchedule, delivery.TestMilestone{MilestoneID: "other", StageID: r.TestSchedule[0].StageID, Mode: "agent_auto", Status: delivery.MilestonePending})
	retryReleaseEvent(t, s, r)
	d := &recoveryDelegate{requests: make(chan port.ConsultRequest, 4), release: make(chan struct{})}
	s.WithExecutionEngine(&spyCellProvider{dir: t.TempDir()}, nil, map[string]port.DelegateAdapter{"spy": d})
	return s, r, d
}

func rerunDecision(t *testing.T, s *Service, r delivery.Release) caseflow.DecisionItem {
	t.Helper()
	ctx := t.Context()
	if n, err := s.AutoRequestReleaseFailureTriage(ctx, r.ReleaseID, nil); err != nil || n != 1 {
		t.Fatalf("cards %d %v", n, err)
	}
	cards, err := s.GlobalDecisions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, card := range cards {
		if card.Resolved || card.RefID != r.ReleaseID+":"+r.TestSchedule[0].MilestoneID {
			continue
		}
		if err := s.ResolveDecision(ctx, "", card.DecisionID, "rerun_milestone"); err != nil {
			t.Fatal(err)
		}
		return card
	}
	t.Fatal("missing card")
	return caseflow.DecisionItem{}
}

func waitTriageReturn(t *testing.T, s *Service, id string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		_, events, err := s.LoadCaseWithEvents(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		a, err := latestVerificationAttempt(events)
		if err != nil {
			t.Fatal(err)
		}
		if a.End != "" {
			return
		}
	}
	t.Fatal("verification did not return")
}

func TestTriageRerunConcurrentRestart(t *testing.T) {
	s, r, d := failedRetro(t)
	ctx := t.Context()
	card := rerunDecision(t, s, r)
	other := NewService(s.store, nil).WithExecutionEngine(s.cells, nil, s.delegates)
	other.stateRoot = s.stateRoot
	results := make(chan ReleaseFailureTriageActionResult, 8)
	for i := range 8 {
		worker := []*Service{s, other}[i%2]
		go func() {
			res, err := worker.ExecuteReleaseFailureTriageAction(ctx, card, "rerun_milestone")
			if err != nil && !errors.Is(err, port.ErrLedgerSeqConflict) {
				t.Errorf("dispatch: %v", err)
			}
			results <- res
		}()
	}
	var id string
	for range 8 {
		if res := <-results; res.RerunDispatched {
			if id != "" {
				t.Fatal("duplicate accepted")
			}
			id = res.VerificationCaseID
		}
	}
	if id == "" || id == r.TestSchedule[0].VerificationCaseID {
		t.Fatal("no new verification", id)
	}
	select {
	case req := <-d.requests:
		if req.RunID == "" || !strings.Contains(req.Prompt, "post-release-retro") {
			t.Fatal("wrong consultation")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("no actual verification call")
	}
	restarted := NewService(s.store, nil).WithExecutionEngine(s.cells, nil, s.delegates)
	restarted.stateRoot = s.stateRoot
	res, err := restarted.ExecuteReleaseFailureTriageAction(ctx, card, "rerun_milestone")
	if err != nil || !res.Deduplicated || res.RerunDispatched {
		t.Fatalf("replay %+v %v", res, err)
	}
	if err := restarted.RecoverAgentVerifications(ctx); err != nil {
		t.Fatal(err)
	}
	rels, _ := s.ListReleases(ctx, r.Zone)
	latest := rels[r.ReleaseID]
	if latest.TestSchedule[1].Status != delivery.MilestonePending || latest.TestSchedule[0].VerificationCaseID != id || len(latest.TestSchedule[0].Evidence) != 1 || len(d.requests) != 0 || restarted.VerificationRuns(ctx, latest)["post-release-retro"] != "started" {
		t.Fatal(latest.TestSchedule)
	}
	c, err := s.LoadCase(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	bound := WithMCPCallerScope(ctx, MCPCallerScope{CaseID: id, VerificationTarget: c.VerificationTarget, Role: "operator"})
	if _, _, err := s.UpdateReleaseMilestone(bound, r.ReleaseID, "post-release-retro", delivery.MilestonePassed, "", "", "qa-soak", delivery.TestEvidence{Name: "proof", Value: "run-2"}); err != nil {
		t.Fatal(err)
	}
	close(d.release)
	waitTriageReturn(t, s, id)
	rels, _ = restarted.ListReleases(ctx, r.Zone)
	if m := rels[r.ReleaseID].TestSchedule[0]; m.Status != delivery.MilestonePassed || m.CompletionKind != "agent" || m.VerifiedSHA != r.Deployment.CandidateSHA {
		t.Fatal(m)
	}
}

func TestTriageCandidateChangesDuringCellWait(t *testing.T) {
	s, r, d := failedRetro(t)
	ctx := t.Context()
	p := &pausedVerificationCells{&spyCellProvider{dir: t.TempDir()}, make(chan struct{}), make(chan struct{})}
	s.cells = p
	close(d.release)
	res, err := s.ExecuteReleaseFailureTriageAction(ctx, rerunDecision(t, s, r), "rerun_milestone")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no cell request")
	}
	rels, _ := s.ListReleases(ctx, r.Zone)
	current := rels[r.ReleaseID]
	if s.VerificationRuns(ctx, current)["post-release-retro"] != "accepted" {
		t.Error("not queued")
	}
	current.Deployment.CandidateSHA = strings.Repeat("c", 40)
	retryReleaseEvent(t, s, current)
	close(p.proceed)
	waitTriageReturn(t, s, res.VerificationCaseID)
	if len(d.requests) != 0 {
		t.Fatal("stale execution")
	}
	c, err := s.LoadCase(ctx, res.VerificationCaseID)
	if err != nil {
		t.Fatal(err)
	}
	bound := WithMCPCallerScope(ctx, MCPCallerScope{CaseID: c.ID, VerificationTarget: c.VerificationTarget, Role: "operator"})
	if _, _, err := s.UpdateReleaseMilestone(bound, r.ReleaseID, "post-release-retro", delivery.MilestonePassed, "", "", "qa-soak", delivery.TestEvidence{Name: "proof", Value: "stale"}); err == nil {
		t.Fatal("stale result accepted")
	}
}

func TestTriageRerunGuards(t *testing.T) {
	for _, kind := range []string{"candidate", "owner", "hold", "upstream", "missing delegate", "stage", "recovered", "wrong target"} {
		t.Run(kind, func(t *testing.T) {
			s, r, d := failedRetro(t)
			ctx := t.Context()
			close(d.release)
			m := &r.TestSchedule[0]
			if kind == "owner" {
				m.OwnerSeat = "retired"
			}
			if kind == "wrong target" {
				m.StageID = "unrelated"
			}
			if kind == "upstream" {
				r.Policy = &delivery.ReleasePolicy{SelfDeployID: "rollout-service"}
				r.TestSchedule = append(r.TestSchedule, delivery.TestMilestone{StageID: m.StageID, MilestoneID: r.Policy.SelfDeployID, Mode: "script", Script: "scripts/restart-service.sh", Status: delivery.MilestonePending})
			}
			retryReleaseEvent(t, s, r)
			card := rerunDecision(t, s, r)
			switch kind {
			case "candidate":
				r.Deployment.CandidateSHA = strings.Repeat("c", 40)
			case "stage":
				m.StageID = "other"
			case "recovered":
				m.Status = delivery.MilestonePassed
			case "missing delegate":
				s.delegates = nil
			case "hold":
				raw, _ := json.Marshal(caseflow.DecisionItem{Kind: caseflow.KindAgentClarify, CaseID: m.VerificationCaseID, DecisionID: "dec_hold", Headline: "retry?", TriedAndEvidence: []string{"failed"}, BlockingCase: true, Options: []caseflow.DecisionOption{{OptionID: "answer_3", Label: "검증 보류"}}})
				if _, err := s.store.AppendCase(ctx, m.VerificationCaseID, ledger.Event{Type: ledger.DecisionRequested, CaseID: m.VerificationCaseID, Zone: r.Zone, Actor: ledger.Actor{Kind: "seat", ID: "qa"}, Data: raw}); err != nil {
					t.Fatal(err)
				}
				if err := s.ResolveDecision(ctx, m.VerificationCaseID, "dec_hold", "answer_3"); err != nil {
					t.Fatal(err)
				}
			}
			retryReleaseEvent(t, s, r)
			if res, err := s.ExecuteReleaseFailureTriageAction(ctx, card, "rerun_milestone"); err == nil || res.RerunDispatched {
				t.Fatalf("unexpected dispatch %+v %v", res, err)
			}
			if ids, _ := s.store.ListCases(ctx); len(ids) != 1 || len(d.requests) != 0 {
				t.Fatalf("unexpected case %v", ids)
			}
		})
	}
}

type failedTriageCells struct{ *spyCellProvider }

func (failedTriageCells) CreateWorkCell(context.Context, string, string, zone.Zone, string) (port.Cell, error) {
	return port.Cell{}, errors.New("verification cell unavailable")
}
func TestTriageRerunLaunchFailure(t *testing.T) {
	s, r, d := failedRetro(t)
	close(d.release)
	s.cells = failedTriageCells{&spyCellProvider{}}
	card := rerunDecision(t, s, r)
	res, err := s.ExecuteReleaseFailureTriageAction(t.Context(), card, "rerun_milestone")
	if err != nil || !res.RerunDispatched {
		t.Fatal(err)
	}
	waitTriageReturn(t, s, res.VerificationCaseID)
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		rels, _ := s.ListReleases(t.Context(), r.Zone)
		if m := rels[r.ReleaseID].TestSchedule[0]; m.Status == delivery.MilestoneFailed && strings.Contains(m.VerificationRecovery, "verification cell unavailable") && len(d.requests) == 0 {
			return
		}
	}
	t.Fatal("failed launch left running")
}

func TestTriageNoResult(t *testing.T) {
	s, r, d := failedRetro(t)
	close(d.release)
	ctx := t.Context()
	res, err := s.ExecuteReleaseFailureTriageAction(ctx, rerunDecision(t, s, r), "rerun_milestone")
	if err != nil || !res.RerunDispatched {
		t.Fatal(res, err)
	}
	waitTriageReturn(t, s, res.VerificationCaseID)
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		rels, _ := s.ListReleases(ctx, r.Zone)
		m := rels[r.ReleaseID].TestSchedule[0]
		c, err := s.LoadCase(ctx, res.VerificationCaseID)
		if err == nil && m.Status == delivery.MilestoneFailed && m.VerificationRecovery != "" && len(c.Decisions) > 0 && len(d.requests) > 0 {
			return
		}
	}
	t.Fatal("missing result without recovery decision")
}

func TestTriageCIAndScript(t *testing.T) {
	for _, kind := range []string{"ci", "script", "manual", "observe"} {
		t.Run(kind, func(t *testing.T) {
			s, r, _ := failedRetro(t)
			ctx := t.Context()
			m := delivery.TestMilestone{MilestoneID: "check", Title: "check", StageID: r.ProjectID, Status: delivery.MilestoneFailed}
			conn := &fakeReleasePRConnector{name: "test", target: "example/repo", allowPush: true}
			s.WithConnectors(map[string]port.ExternalConnector{"test": conn})
			s.WithProjects(map[string]delivery.Project{r.ProjectID: {RepoID: r.TargetRepoID, Zone: r.Zone, CIConnector: "test", DefaultBranch: "trunk"}})
			switch kind {
			case "ci", "observe":
				r.Deployment.Connector = "test"
				m.Workflow = "checks.yml"
				if kind == "ci" {
					m.Trigger = delivery.TriggerDispatch
				}
				sha := r.Deployment.CandidateSHA
				conn.ciChecks = map[string][]delivery.CIWorkflowCheck{sha: {{CommitSHA: sha, Workflow: m.Workflow, Status: delivery.CIStatusFailed, RunID: "old", Repo: conn.target}}}
			case "script":
				dir := t.TempDir()
				s.WithRepositoryPorts(gitrepo.Local()).WithRepos(map[string]string{r.TargetRepoID: dir})
				m.Script = "check.sh"
				if err := os.WriteFile(filepath.Join(dir, m.Script), []byte("#!/bin/sh\necho ok\n"), 0755); err != nil {
					t.Fatal(err)
				}
				runGitOrFail(t, dir, "init", "-b", "trunk")
				runGitOrFail(t, dir, "add", ".")
				runGitOrFail(t, dir, "-c", "user.name=test", "-c", "user.email=test@example.org", "commit", "-qm", "test")
				r.Deployment.CandidateSHA = runGitOrFail(t, dir, "rev-parse", "HEAD")
			case "manual":
				m.Mode = delivery.MilestoneModeManual
			}
			r.TestSchedule[0] = m
			retryReleaseEvent(t, s, r)
			if kind == "manual" || kind == "observe" {
				if n, err := s.AutoRequestReleaseFailureTriage(ctx, r.ReleaseID, nil); err != nil || n != 1 {
					t.Fatal(n, err)
				}
				cards, _ := s.GlobalDecisions(ctx)
				for _, card := range cards {
					if hasDecisionOption(card, "rerun_milestone") || card.IsApprovalOption("rerun_milestone") {
						t.Fatal(card)
					}
				}
				return
			}
			card := rerunDecision(t, s, r)
			res, err := s.ExecuteReleaseFailureTriageAction(ctx, card, "rerun_milestone")
			if err != nil || !res.RerunDispatched {
				t.Fatal(res, err)
			}
			if kind == "ci" && len(conn.dispatchLog) != 1 {
				t.Fatal(conn.dispatchLog)
			}
			rels, _ := s.ListReleases(ctx, r.Zone)
			if kind == "script" && rels[r.ReleaseID].TestSchedule[0].Status != delivery.MilestonePassed {
				t.Fatal(rels[r.ReleaseID].TestSchedule[0])
			}
		})
	}
}
