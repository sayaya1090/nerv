package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type recoveringPromotionCI struct {
	*failingCILogConnector
	calls atomic.Int32
}

func (c *recoveringPromotionCI) BranchHead(context.Context, string) (string, error) {
	return strings.Repeat("b", 40), nil
}

func (c *recoveringPromotionCI) FetchCommitCIStatus(_ context.Context, sha string, _ []string) ([]delivery.CIWorkflowCheck, error) {
	if c.calls.Add(1) == 1 {
		return nil, errors.New("temporary CI outage")
	}
	return []delivery.CIWorkflowCheck{{Provider: "github", Repo: c.repo, Workflow: "ci.yml", CommitSHA: sha, Status: delivery.CIStatusPassed, Conclusion: "success", RunID: "200"}}, nil
}

type promotionStore struct {
	*jsonl.Store
	failApproval atomic.Bool
}

func (s *promotionStore) AppendGlobalIfSeq(ctx context.Context, z zone.Zone, seq int64, events ...ledger.Event) ([]int64, error) {
	for _, event := range events {
		if event.Type == ledger.DecisionRequested && s.failApproval.CompareAndSwap(true, false) {
			return nil, port.ErrLedgerSeqConflict
		}
	}
	return s.Store.AppendGlobalIfSeq(ctx, z, seq, events...)
}

func TestPromotionRecoveryAfterCandidateChange(t *testing.T) {
	t.Run("MCP", func(t *testing.T) { testPromotionRecovery(t, false) })
	t.Run("retryApprovalAfterConflict", func(t *testing.T) { testPromotionRecovery(t, true) })
}

func testPromotionRecovery(t *testing.T, failApproval bool) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := &promotionStore{Store: st}
	store.failApproval.Store(failApproval)
	conn := &recoveringPromotionCI{failingCILogConnector: &failingCILogConnector{name: "github-nerv", repo: "org/repo"}}
	newService := func() *Service {
		svc := NewService(store, nil).WithConnectors(map[string]port.ExternalConnector{conn.name: conn})
		for _, p := range []delivery.Project{
			{ProjectID: "stg", Name: "Staging", RepoID: "repo", Zone: zone.Secure, DefaultEnvironment: delivery.EnvStaging},
			{ProjectID: "prod", Name: "Production", RepoID: "repo", Zone: zone.Secure, DefaultEnvironment: delivery.EnvProduction, UpstreamTargets: []string{"stg"}},
		} {
			if _, err := svc.UpsertProject(ctx, p); err != nil {
				t.Fatal(err)
			}
		}
		return svc
	}
	svc := newService()
	old, sha := strings.Repeat("a", 40), strings.Repeat("b", 40)
	rel := delivery.Release{
		ReleaseID: "REL-RECOVER", Title: "Promotion recovery", Version: "v1.2.3",
		Zone: zone.Secure, State: delivery.ReleasePlanning, ReleaseBranch: "release/v1.2.3",
		ProjectID: "stg", TargetIDs: []string{"stg", "prod"},
		StageUpstreams:     map[string][]string{"prod": {"stg"}},
		Deployment:         delivery.DeploymentPlan{Mode: delivery.DeployModeRecord, Environment: delivery.EnvStaging, CandidateSHA: sha, Connector: conn.name},
		DeploymentReceipts: []delivery.DeploymentReceipt{{StageID: "stg", CandidateSHA: old, ReceiptID: "old"}},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ci", StageID: "stg", Title: "CI", Workflow: "ci.yml", Status: delivery.MilestonePending},
			{MilestoneID: "verify", StageID: "prod", Title: "Verify", Status: delivery.MilestonePending},
		}}
	raw, _ := json.Marshal(rel)
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.ReleasePlanned, Zone: zone.Secure, Data: raw}); err != nil {
		t.Fatal(err)
	}
	read := func() delivery.Release {
		rs, err := svc.ListReleases(ctx, zone.Secure)
		if err != nil {
			t.Fatal(err)
		}
		return rs[rel.ReleaseID]
	}
	svc.recoverReleasePromotions(ctx)
	if conn.calls.Load() != 1 || len(read().DeploymentReceipts) != 1 {
		t.Fatal("first CI failure must defer promotion")
	}
	svc = newService()
	if _, _, err := svc.AutoPromoteNonProdStages(ctx, rel.ReleaseID, &delivery.ReleaseCIReport{CandidateSHA: old}); !errors.Is(err, delivery.ErrDeployCandidateMismatch) {
		t.Fatalf("stale report: %v", err)
	}
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() { svc.recoverReleasePromotions(ctx) })
	}
	wg.Wait()
	current := read()
	if len(current.DeploymentReceipts) != 2 || current.DeploymentReceipts[1].CandidateSHA != sha || current.StageStates["stg"] != delivery.ReleaseReleased || current.Deployment.DeployDecisionID != "" {
		t.Fatalf("stages=%v receipts=%v decision=%s", current.StageStates, current.DeploymentReceipts, current.Deployment.DeployDecisionID)
	}
	args := json.RawMessage(`{"release_id":"REL-RECOVER","milestone_id":"verify","status":"passed","comment":"verified"}`)
	if _, err := svc.mcpReleaseUpdateMilestone(ctx, archetype.Seat{SeatID: "qa", Zone: zone.Secure}, args); err != nil {
		t.Fatal(err)
	}
	if failApproval {
		if store.failApproval.Load() || read().Deployment.DeployDecisionID != "" {
			t.Fatal("failed approval must not leave a dangling reference")
		}
		svc = newService()
		for range 3 {
			wg.Go(func() { svc.recoverReleasePromotions(ctx) })
		}
		wg.Wait()
	}
	if read().Deployment.DeployDecisionID == "" {
		t.Fatal("MCP completion did not request approval")
	}
	for range 3 {
		wg.Go(func() {
			if _, _, err := svc.AutoPromoteNonProdStages(ctx, rel.ReleaseID, nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	events, err := st.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, ev := range events {
		if ev.Type != ledger.DecisionRequested {
			continue
		}
		var d caseflow.DecisionItem
		if err := json.Unmarshal(ev.Data, &d); err != nil {
			t.Fatal(err)
		}
		if d.Kind == caseflow.KindDeployApprove {
			count++
			if d.TargetSHA256 != sha {
				t.Fatal(d.TargetSHA256)
			}
		}
	}
	if count != 1 || len(read().DeploymentReceipts) != 2 {
		t.Fatalf("approval events=%d receipts=%v", count, read().DeploymentReceipts)
	}
}

func TestPromotionUsesVerifiedCaseWhileIssueStillInCase(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	if _, err := svc.UpsertProject(ctx, delivery.Project{ProjectID: "stg", Name: "Staging", RepoID: "repo", Zone: zone.Secure, DefaultEnvironment: delivery.EnvStaging}); err != nil {
		t.Fatal(err)
	}
	c, err := svc.OpenCase(ctx, "CASE-STALE", "Verify", zone.Secure, 30, 2)
	if err != nil {
		t.Fatal(err)
	}
	issue := delivery.Issue{IssueID: "ISS-STALE", Title: "Pending sync", Kind: "bug", Severity: delivery.SeverityMedium, Status: delivery.IssueInCase, Zone: zone.Secure, ActiveCaseID: c.ID}
	if err := svc.UpdateIssue(ctx, issue); err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("a", 40)
	r := delivery.Release{ReleaseID: "REL-STALE", Version: "v1.0.1", Title: "Issue sync", Zone: zone.Secure, State: delivery.ReleaseTesting,
		ProjectID: "stg", TargetIDs: []string{"stg"}, IncludedCases: []string{c.ID}, IncludedIssue: []string{issue.IssueID},
		Deployment:   delivery.DeploymentPlan{CandidateSHA: sha, Environment: delivery.EnvStaging},
		TestSchedule: []delivery.TestMilestone{{MilestoneID: "test", StageID: "stg", Status: delivery.MilestonePassed, VerifiedSHA: sha}}}
	raw, _ := json.Marshal(r)
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.ReleasePlanned, Zone: zone.Secure, Data: raw}); err != nil {
		t.Fatal(err)
	}
	if _, promoted, err := svc.AutoPromoteNonProdStages(ctx, r.ReleaseID, nil); err != nil || len(promoted) != 0 {
		t.Fatalf("unverified case: %v %v", promoted, err)
	}
	if _, err := st.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.HillMoved, CaseID: c.ID, Zone: zone.Secure, Data: []byte(`{"from":"triage","to":"verified","reason":"done"}`)}); err != nil {
		t.Fatal(err)
	}
	if _, promoted, err := svc.AutoPromoteNonProdStages(ctx, r.ReleaseID, nil); err != nil || len(promoted) != 1 {
		t.Fatalf("verified case: %v %v", promoted, err)
	}
}
