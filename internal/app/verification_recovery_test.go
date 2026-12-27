package app

import (
	"context"
	"errors"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type recoveryDelegate struct {
	spyConsultDelegate
	requests chan port.ConsultRequest
	release  chan struct{}
}

func (d *recoveryDelegate) Consult(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	d.requests <- req
	select {
	case <-d.release:
		return port.RunOutput{Text: "partial verification"}, nil
	case <-ctx.Done():
		return port.RunOutput{}, ctx.Err()
	}
}

func restartVerification(t *testing.T, change func(*verificationAttempt)) (*Service, *caseflow.Case, delivery.Release, *recoveryDelegate) {
	t.Helper()
	svc, dir, c := runningSoakCase(t, true)
	ctx := t.Context()
	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	r := rels[c.VerificationTarget.ReleaseID]
	m := r.TestSchedule[0]
	node, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	a := verificationAttempt{Scope: verificationPlan(r, m), Session: c.AssignedSession, Node: node, PID: 2147483647, RunID: "lost"}
	change(&a)
	events, err := svc.store.ReadCase(ctx, c.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.recordVerificationAttempt(ctx, c, events, a); err != nil {
		t.Fatal(err)
	}
	store, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, nil)
	s.stateRoot = svc.stateRoot
	d := &recoveryDelegate{requests: make(chan port.ConsultRequest, 4), release: make(chan struct{})}
	s.WithExecutionEngine(&spyCellProvider{dir: t.TempDir()}, nil, map[string]port.DelegateAdapter{"spy": d})
	return s, c, r, d
}

func TestVerificationRestartConcurrentScans(t *testing.T) {
	for _, partial := range []bool{true, false} {
		t.Run(map[bool]string{true: "partial", false: "just_started"}[partial], func(t *testing.T) {
			ctx := t.Context()
			s, c, r, d := restartVerification(t, func(*verificationAttempt) {})
			if partial {
				if _, err := s.SaveCaseSteps(c.ID, c.Zone, []CaseStep{{Title: "completed smoke", Status: CaseStepDone}, {Title: "remaining rollback", Status: CaseStepPending}}); err != nil {
					t.Fatal(err)
				}
			}
			var wg sync.WaitGroup
			other := NewService(s.store, nil)
			other.stateRoot = s.stateRoot
			other.WithExecutionEngine(&spyCellProvider{dir: t.TempDir()}, nil, map[string]port.DelegateAdapter{"spy": d})
			for i := range 6 {
				worker := []*Service{s, other}[i%2]
				wg.Go(func() {
					if err := worker.RecoverAgentVerifications(ctx); err != nil {
						t.Error(err)
					}
				})
			}
			wg.Wait()
			select {
			case req := <-d.requests:
				if req.SessionID != c.AssignedSession || req.Zone != c.Zone || !strings.Contains(req.Prompt, "Observe") || partial && !strings.Contains(req.Prompt, "remaining rollback") {
					t.Errorf("unexpected resume: %+v", req)
				}
			case <-time.After(4 * time.Second):
				t.Fatal("verification was not resumed")
			}
			if err := s.RecoverReleaseTests(ctx); err != nil {
				t.Error(err)
			}
			close(d.release)
			deadline := time.Now().Add(4 * time.Second)
			for {
				events, err := s.store.ReadCase(ctx, c.ID, 0)
				if err != nil {
					t.Fatal(err)
				}
				a, err := latestVerificationAttempt(events)
				if err != nil {
					t.Fatal(err)
				}
				if a.End != "" {
					if a.Retry != 1 || a.RunID == "" || a.RunID == "lost" || len(d.requests) != 0 {
						t.Errorf("duplicate or missing run %+v", a)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("no terminal record")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if partial {
				steps := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
				if len(steps) != 2 || steps[0].Status != CaseStepDone {
					t.Errorf("progress lost %+v", steps)
				}
			}
			if ids, err := s.store.ListCases(ctx); err != nil || len(ids) != 1 || ids[0] != r.TestSchedule[0].VerificationCaseID {
				t.Fatalf("unexpected cases %v %v", ids, err)
			}
		})
	}
}

func TestVerificationRecoverySafety(t *testing.T) {
	for _, scenario := range []string{"live", "remote", "lookup", "exhausted", "changed", "manual", "plan", "archived", "cancelled"} {
		t.Run(scenario, func(t *testing.T) {
			s, c, r, d := restartVerification(t, func(a *verificationAttempt) {
				switch scenario {
				case "cancelled":
					a.End = "cancelled"
				case "live":
					a.PID = os.Getpid()
				case "remote":
					a.Node = "remote-node"
				case "exhausted":
					a.Retry = maxVerificationResumes
				case "plan":
					a.Scope = "old"
				}
			})
			ctx := t.Context()
			switch scenario {
			case "lookup":
				dir := filepath.Join(s.stateRoot, "active-runs")
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "unknown.json"), []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			case "changed":
				r.Deployment.CandidateSHA = strings.Repeat("b", 40)
				retryReleaseEvent(t, s, r)
			case "manual":
				if _, _, err := s.UpdateReleaseMilestone(ctx, r.ReleaseID, r.TestSchedule[0].MilestoneID, delivery.MilestonePassed, "", "", "operator"); err != nil {
					t.Fatal(err)
				}
			case "archived":
				if _, err := s.persistCaseArchive(c, true); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				err := s.RecoverAgentVerifications(ctx)
				if (err != nil) != (scenario == "lookup") {
					t.Fatal(err)
				}
			}
			fresh, events, err := s.LoadCaseWithEvents(ctx, c.ID)
			if err != nil {
				t.Fatal(err)
			}
			a, err := latestVerificationAttempt(events)
			if err != nil || a.RunID != "lost" || len(d.requests) > 0 {
				t.Fatalf("unexpected execution %+v %v", a, err)
			}
			rels, err := s.ListReleases(ctx, c.Zone)
			if err != nil {
				t.Fatal(err)
			}
			m := rels[r.ReleaseID].TestSchedule[0]
			if scenario == "cancelled" || scenario == "exhausted" || scenario == "changed" || scenario == "plan" {
				if m.Status != delivery.MilestoneFailed || !strings.Contains(m.VerificationRecovery, "/cases/"+c.ID) || len(fresh.Decisions) != 1 {
					t.Fatalf("missing recovery notice %+v %+v", m, fresh.Decisions)
				}
			} else if len(fresh.Decisions) != 0 || m.VerificationRecovery != "" {
				t.Fatal("spurious alarm")
			}
		})
	}
}

type interruptedVerificationStore struct{ port.ConditionalLedgerStore }

func (interruptedVerificationStore) AppendGlobalIfSeq(context.Context, zone.Zone, int64, ...ledger.Event) ([]int64, error) {
	return nil, errors.New("server stopped before release write")
}

func TestVerificationRestartBeforeReleaseWrite(t *testing.T) {
	ctx := t.Context()
	s, _, c := runningSoakCase(t, true)
	target := c.VerificationTarget
	caller := WithMCPCallerScope(ctx, MCPCallerScope{CaseID: c.ID, VerificationTarget: target})
	if _, err := s.SaveCaseSteps(c.ID, c.Zone, []CaseStep{{Title: "Observe", Status: CaseStepDone}}); err != nil {
		t.Fatal(err)
	}
	original := s.store
	s.store = interruptedVerificationStore{original.(port.ConditionalLedgerStore)}
	checks := []delivery.ChecklistItem{{ID: "observe", Label: "Observe", Checked: true}}
	_, _, err := s.UpdateReleaseMilestoneWithMeta(caller, target.ReleaseID, target.MilestoneID, delivery.MilestonePassed, "", "", "agent:qa-soak", &MilestoneMetaPatch{Checklist: &checks, AddComment: "check complete"}, delivery.TestEvidence{Name: "report", Value: "smoke"})
	if err == nil || !strings.Contains(err.Error(), "server stopped") {
		t.Fatalf("write not interrupted: %v", err)
	}
	replay := NewService(original, nil)
	replay.stateRoot = s.stateRoot
	for range 2 {
		if err := replay.RecoverAgentVerifications(ctx); err != nil {
			t.Fatal(err)
		}
	}
	rels, err := replay.ListReleases(ctx, c.Zone)
	if err != nil {
		t.Fatal(err)
	}
	m := rels[target.ReleaseID].TestSchedule[0]
	if m.VerificationCaseID != c.ID || m.Status != delivery.MilestonePassed || len(m.Comments) != 1 || len(m.Evidence) != 1 {
		t.Fatalf("replayed result %+v", m)
	}
	fresh, err := replay.LoadCase(ctx, c.ID)
	if err != nil || fresh.State != caseflow.Verified {
		t.Fatalf("case %+v %v", fresh, err)
	}
}
