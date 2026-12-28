package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func saveFixPlan(t *testing.T, s *Service, r delivery.Release) {
	t.Helper()
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.store.AppendGlobal(t.Context(), r.Zone, ledger.Event{Type: ledger.ReleasePlanned, Data: raw}); err != nil {
		t.Fatal(err)
	}
}

func fixPlan(t *testing.T, s *Service) delivery.Release {
	t.Helper()
	rs, err := s.ListReleases(t.Context(), zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	return rs["REL-1051"]
}

func requestFix(t *testing.T, s *Service, r delivery.Release) ReleaseFailureTriageActionResult {
	t.Helper()
	card := caseflow.DecisionItem{RefID: r.ReleaseID + ":console-build", TargetSHA256: releaseCandidateBinding(r)}
	result, err := s.ExecuteReleaseFailureTriageAction(t.Context(), card, "create_fix_case")
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func newFixFixture(t *testing.T) (*Service, *jsonl.Store, string) {
	t.Helper()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(st, nil)
	s.WithWorkspaces(map[string]workspace.Workspace{"ws": {ID: "ws", Name: "test"}})
	sha := strings.Repeat("a", 40)
	r := delivery.Release{ReleaseID: "REL-1051", Zone: zone.Secure, WorkspaceID: "ws", Version: "v1.2.3", Title: "test", State: delivery.ReleaseTesting, Deployment: delivery.DeploymentPlan{Environment: delivery.EnvStaging, CandidateSHA: sha, RollbackRef: "v1.2.2"},
		TestSchedule: []delivery.TestMilestone{{MilestoneID: "console-build", StageID: "staging", Title: "Build", Workflow: "ci.yml", Status: delivery.MilestoneFailed, VerifiedSHA: sha, ArtifactURI: "https://example.org/run/1", FailureSummary: "go-test-core (Go tests)", FailureLog: "--- FAIL: TestHub (0.01s)\n missing file"}}}
	saveFixPlan(t, s, r)
	id := requestFix(t, s, r).CreatedCaseID
	if !slices.Contains(fixPlan(t, s).IncludedCases, id) {
		t.Fatal("fixture missing inclusion")
	}
	return s, st, id
}

func moveFix(t *testing.T, s *Service, id string, to caseflow.HillState) {
	t.Helper()
	raw, _ := json.Marshal(hillMovedPayload{To: to})
	if _, err := s.store.AppendCase(t.Context(), id, ledger.Event{Type: ledger.HillMoved, Zone: zone.Secure, Data: raw}); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseFixReuse(t *testing.T) {
	s, _, id := newFixFixture(t)
	moveFix(t, s, id, caseflow.Coordinating)
	sha := strings.Repeat("b", 40)
	if _, err := s.UpdateReleasePlan(t.Context(), "REL-1051", ReleasePlanPatch{CandidateSHA: &sha}); err != nil {
		t.Fatal(err)
	}
	r := fixPlan(t, s)
	if r.TestSchedule[0].Status != delivery.MilestonePending || r.TestSchedule[0].VerifiedSHA != "" {
		t.Fatal("new candidate must be reverified")
	}
	m := &r.TestSchedule[0]
	m.VerifiedSHA, m.Status, m.ArtifactURI = sha, delivery.MilestoneFailed, "https://example.org/run/2"
	m.FailureSummary, m.FailureLog = "go-test-core (Go tests)", "--- FAIL: TestHub (0.03s)\n missing file"
	saveFixPlan(t, s, r)
	for range 2 {
		result := requestFix(t, s, r)
		if result.CreatedCaseID != id || !result.Deduplicated {
			t.Fatalf("duplicate: %+v", result)
		}
	}
	c, evs, err := s.LoadCaseWithEvents(t.Context(), id)
	if err != nil || strings.Count(c.Details, sha) != 1 || !strings.Contains(c.Details, "run/2") || !strings.Contains(c.Details, "run/1") {
		t.Fatalf("missing evidence: %v %+v", err, c)
	}
	if len(evs) != 4 {
		t.Fatalf("expected one link, got %d events", len(evs))
	}
	m.FailureLog = "--- FAIL: TestOther (0.03s)\n missing file"
	saveFixPlan(t, s, r)
	if requestFix(t, s, r).CreatedCaseID == id {
		t.Fatal("different test folded into original failure")
	}
}

func TestReleaseFixRecovery(t *testing.T) {
	for _, mode := range []string{"closed", "already-archived", "manually-excluded", "archive-retry"} {
		t.Run(mode, func(t *testing.T) {
			s, st, id := newFixFixture(t)
			moveFix(t, s, id, caseflow.Closed)
			r := fixPlan(t, s)
			r.IncludedCases = append(r.IncludedCases, "manual")
			if mode == "manually-excluded" {
				r.IncludedCases = []string{"manual"}
				r.Deployment.DeployCaseID = "manual"
			}
			saveFixPlan(t, s, r)
			if mode == "already-archived" {
				if _, err := s.SetCaseArchived(t.Context(), id, true); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "archive-retry" {
				block := filepath.Join(st.Root(), "case-archives")
				if err := os.WriteFile(block, []byte("fixture"), 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := s.CleanupObsoleteReleaseFailureTriageCases(t.Context(), r.ReleaseID, releaseCandidateBinding(r)); err == nil {
					t.Fatal("archive error lost")
				}
				if slices.Contains(fixPlan(t, s).IncludedCases, id) {
					t.Fatal("scope change not committed")
				}
				if err := os.Remove(block); err != nil {
					t.Fatal(err)
				}
			}
			var previous CaseArchiveMeta
			for range 2 {
				s = NewService(st, nil)
				s.recoverClosedReleaseFixes(t.Context(), map[string]delivery.Release{r.ReleaseID: fixPlan(t, s)})
				after := fixPlan(t, s)
				if !slices.Equal(after.IncludedCases, []string{"manual"}) || after.TestSchedule[0].Status != delivery.MilestoneFailed || after.Deployment.DeployCaseID == id {
					t.Fatalf("unexpected plan %+v", after)
				}
				meta := s.GetCaseArchive(id, zone.Secure, zone.Secure)
				if !meta.Archived || (mode != "already-archived" && meta.Reason == "") || previous.Archived && previous != meta {
					t.Fatalf("archive %+v", meta)
				}
				previous = meta
			}
			evs, err := st.ReadGlobal(t.Context(), zone.Secure, zone.Secure, 0)
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			for _, ev := range evs {
				if strings.Contains(string(ev.Data), "excluded_fix_case") {
					count++
				}
			}
			if mode == "manually-excluded" && count != 0 || mode != "manually-excluded" && count != 1 {
				t.Fatalf("scope writes %d", count)
			}
		})
	}
}

// Inject a PR at the last possible point before the storage guard.
type linkOnCleanup struct{ *jsonl.Store }

func (l linkOnCleanup) WithCaseSeq(ctx context.Context, id string, seq int64, commit func() error) error {
	if _, err := l.AppendCase(ctx, id, ledger.Event{Type: ledger.CasePRLinked, Zone: zone.Secure, Data: json.RawMessage(`{"number":42,"repo":"owner/repo"}`)}); err != nil {
		return err
	}
	return l.Store.WithCaseSeq(ctx, id, seq, commit)
}

func TestReleaseFixProtected(t *testing.T) {
	for _, mode := range []string{"bad-todos", "pin", "checkpoint", "changes", "racing-pr", "running", "manual-removal"} {
		t.Run(mode, func(t *testing.T) {
			s, st, id := newFixFixture(t)
			r := fixPlan(t, s)
			if mode == "manual-removal" {
				r.IncludedCases = nil
				saveFixPlan(t, s, r)
			} else {
				moveFix(t, s, id, caseflow.Closed)
			}
			switch mode {
			case "bad-todos":
				path := s.caseStepsFilePath(zone.Secure, id)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			case "pin":
				r.PinnedPRs = []delivery.PinnedReleasePR{{CaseID: id, Number: 42, Repo: "owner/repo", HeadSHA: strings.Repeat("a", 40)}}
				saveFixPlan(t, s, r)
			case "checkpoint", "changes":
				typ := ledger.CellCheckpoint
				if mode == "changes" {
					typ = ledger.CellCompleted
				}
				if _, err := st.AppendCase(t.Context(), id, ledger.Event{Type: typ, Zone: zone.Secure, Data: json.RawMessage(`{"head":"abc","changed":true}`)}); err != nil {
					t.Fatal(err)
				}
			case "racing-pr":
				s = NewService(linkOnCleanup{st}, nil)
			case "running":
				_, stop := s.registerActiveRun(t.Context(), ActiveRunInfo{RunID: "run-fix", CaseID: id, Zone: zone.Secure})
				defer stop()
			}
			ids, err := s.CleanupObsoleteReleaseFailureTriageCases(t.Context(), r.ReleaseID, releaseCandidateBinding(r))
			if mode == "racing-pr" && !errors.Is(err, port.ErrLedgerSeqConflict) {
				t.Fatalf("expected conflict, got %v", err)
			}
			if len(ids) > 0 || !slices.Equal(fixPlan(t, s).IncludedCases, r.IncludedCases) || s.GetCaseArchive(id, zone.Secure, zone.Secure).Archived {
				t.Fatal("protected case retired")
			}
		})
	}
}
