package app_test

import (
	"context"
	"errors"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// Pause a merge just before persistence to race it against a previously displayed card.
type proposalMergeStore struct {
	port.ConditionalLedgerStore
	started, resume chan struct{}
}

func (s *proposalMergeStore) AppendGlobal(ctx context.Context, z zone.Zone, events ...ledger.Event) ([]int64, error) {
	for _, ev := range events {
		if ev.Type == ledger.IssueUpdated {
			select {
			case <-s.started:
			default:
				close(s.started)
				select {
				case <-s.resume:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
		}
	}
	return s.ConditionalLedgerStore.AppendGlobal(ctx, z, events...)
}

func TestCaseProposalMergeDuringAdmission(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := &proposalMergeStore{st, make(chan struct{}), make(chan struct{})}
	svc := app.NewService(store, nil)
	const ref = "github:sayaya1090/nerv#1180"
	iss := delivery.Issue{IssueID: "ISS-1180", Title: "legacy", ExternalRef: ref, SourceConnector: "gh", Zone: zone.Secure, Severity: delivery.SeverityMedium, Status: delivery.IssueOpen}
	if err := svc.OpenIssue(ctx, iss); err != nil {
		t.Fatal(err)
	}
	c, d, err := svc.ProposeCaseForIssues(ctx, []string{iss.IssueID})
	if err != nil {
		t.Fatal(err)
	}
	merged := make(chan error, 1)
	go func() {
		_, err := svc.IngestExternalItems(ctx, "gh", zone.Secure, nil, []port.ExternalPREnvelope{{ExternalRef: ref, Title: "merged", State: "merged"}})
		merged <- err
	}()
	select {
	case <-store.started:
	case err := <-merged:
		t.Fatalf("merge did not reach persistence: %v", err)
	}
	accepted := make(chan error, 1)
	go func() { accepted <- svc.ResolveDecisionVerified(ctx, c.ID, d.DecisionID, "admit_case", "", "web") }()
	close(store.resume)
	if err := <-merged; err != nil {
		t.Fatal(err)
	}
	if err := <-accepted; err == nil {
		t.Fatal("admitted merged PR")
	}
	current, err := svc.LoadCase(ctx, c.ID)
	if err != nil || !current.IsDismissedProposal() {
		t.Fatalf("proposal not retired: %+v %v", current, err)
	}
	issues, err := svc.ListIssues(ctx, zone.Secure)
	if err != nil || issues[iss.IssueID].ActiveCaseID != "" || issues[iss.IssueID].Status != delivery.IssueVerified {
		t.Fatalf("merged issue changed: %v %v", issues, err)
	}
	_, cards, err := svc.Dashboard(ctx)
	if err != nil || len(cards) != 0 {
		t.Fatalf("stale inbox: %v %v", cards, err)
	}
}

func TestCaseProposalStaleSources(t *testing.T) {
	for _, status := range []delivery.IssueStatus{delivery.IssueOpen, delivery.IssueClosed, delivery.IssueVerified} {
		t.Run(string(status), func(t *testing.T) {
			ctx := t.Context()
			st, err := jsonl.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			svc := app.NewService(st, nil)
			iss := delivery.Issue{IssueID: "ISS-1181", Title: "legacy", ExternalRef: "github:sayaya1090/nerv#1181", SourceConnector: "gh", Zone: zone.Secure, Severity: delivery.SeverityMedium, Status: delivery.IssueOpen}
			if err := svc.OpenIssue(ctx, iss); err != nil {
				t.Fatal(err)
			}
			c, d, err := svc.ProposeCaseForIssues(ctx, []string{iss.IssueID})
			if err != nil {
				t.Fatal(err)
			}
			iss.Status = status
			if status == delivery.IssueOpen {
				iss.ExternalPRRefs = []string{iss.ExternalRef}
			}
			if err := svc.UpdateIssue(ctx, iss); err != nil {
				t.Fatal(err)
			}
			if _, cards, err := svc.Dashboard(ctx); err != nil || len(cards) != 0 {
				t.Fatalf("legacy card still visible: %v %v", cards, err)
			}
			for _, opt := range []string{"admit_case", "custom_directive"} {
				if err := svc.ResolveDecisionVerified(ctx, c.ID, d.DecisionID, opt, "", "web"); !errors.Is(err, app.ErrIssueAlreadyFinalized) {
					t.Fatalf("stale %s: %v", opt, err)
				}
			}
			if _, err := svc.IngestExternalItems(ctx, "gh", zone.Secure, nil, nil); err != nil {
				t.Fatal(err)
			}
			got, err := svc.LoadCase(ctx, c.ID)
			if err != nil || !got.IsDismissedProposal() {
				t.Fatalf("proposal not dismissed: %v %v", got, err)
			}
		})
	}
}

func TestCaseProposalSyncOrderAndArchive(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil).WithScheduler(app.SchedulerConfig{AutoProposeCases: true})
	archived, err := svc.OpenCase(ctx, "CASE-NERV-1181", "archived", zone.Secure, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendCase(ctx, archived.ID, ledger.Event{Type: ledger.HillMoved, CaseID: archived.ID, Zone: zone.Secure, Data: []byte(`{"from":"triage","to":"at_risk"}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetCaseArchived(ctx, archived.ID, true); err != nil {
		t.Fatal(err)
	}
	before, err := st.ReadCase(ctx, archived.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	const ref = "github:sayaya1090/nerv#1181"
	for range 2 {
		sum, err := svc.IngestExternalItems(ctx, "gh", zone.Secure, []port.ExternalIssueEnvelope{{ExternalRef: ref, Title: "initial issue projection", State: "open"}}, []port.ExternalPREnvelope{{ExternalRef: ref, Title: "PR", State: "merged"}})
		if err != nil || len(sum.CasesProposed) != 0 {
			t.Fatalf("premature proposal: %v %v", sum, err)
		}
	}
	ids, err := st.ListCases(ctx)
	if err != nil || len(ids) != 1 || ids[0] != archived.ID {
		t.Fatalf("unexpected proposal ledger: %v %v", ids, err)
	}
	after, err := st.ReadCase(ctx, archived.ID, 0)
	if err != nil || len(before) != len(after) || !svc.GetCaseArchive(archived.ID, zone.Secure, zone.Secure).Archived {
		t.Fatalf("archive changed: %v", err)
	}
}
