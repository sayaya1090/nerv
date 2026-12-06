package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type backfillConnector struct {
	port.ExternalConnector
	calls []string
}

func (*backfillConnector) Name() string    { return "inbound" }
func (*backfillConnector) Zone() zone.Zone { return zone.Secure }
func (*backfillConnector) FetchOpenItems(context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (c *backfillConnector) FetchIssueByRef(_ context.Context, ref string) (port.ExternalIssueEnvelope, bool, error) {
	c.calls = append(c.calls, ref)
	if ref != "issue-20" {
		return port.ExternalIssueEnvelope{}, false, errors.New("unavailable")
	}
	return port.ExternalIssueEnvelope{ExternalRef: ref, Title: ref, State: "closed", CommentsSynced: true}, true, nil
}

func TestClosedIssueBackfillRotatesPastErrorsAfterRestart(t *testing.T) {
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	conn := &backfillConnector{}
	service := func() *app.Service {
		return app.NewService(store, nil).WithConnectors(map[string]port.ExternalConnector{"inbound": conn})
	}
	s := service()
	for i := 0; i < 21; i++ {
		ref := fmt.Sprintf("issue-%02d", i)
		err := s.OpenIssue(t.Context(), delivery.Issue{IssueID: ref, Title: ref, ExternalRef: ref, Zone: zone.Secure, Severity: delivery.SeverityLow, Status: delivery.IssueReleased, SourceConnector: "inbound", Comments: []delivery.IssueComment{{ID: "removed", Body: "before"}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		conn.calls = nil
		if _, err := service().PullExternalConnector(t.Context(), "inbound"); err != nil {
			t.Fatal(err)
		}
		if len(conn.calls) != 20 {
			t.Fatalf("pull %d attempted %d lookups", i, len(conn.calls))
		}
	}
	issues, err := s.ListIssues(t.Context(), zone.Secure)
	if err != nil || issues["issue-20"].Status != delivery.IssueReleased || len(issues["issue-20"].Comments) != 0 || len(issues["issue-19"].Comments) != 1 {
		t.Fatalf("deleted comments or failed requests handled incorrectly: %v %+v", err, issues["issue-20"])
	}
}

type prBackfillConnector struct {
	port.ExternalConnector
	prs map[string]port.ExternalPREnvelope
}

func (*prBackfillConnector) Name() string    { return "github-nerv" }
func (*prBackfillConnector) Zone() zone.Zone { return zone.Secure }
func (*prBackfillConnector) FetchOpenItems(context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (*prBackfillConnector) FetchIssueByRef(context.Context, string) (port.ExternalIssueEnvelope, bool, error) {
	// Simulates GitHubConnector.FetchIssueByRef skipping Pull Requests (gi.PullRequest != nil).
	return port.ExternalIssueEnvelope{}, false, nil
}
func (c *prBackfillConnector) FetchPRByRef(_ context.Context, ref string) (port.ExternalPREnvelope, bool, error) {
	pr, ok := c.prs[ref]
	return pr, ok, nil
}

func TestClosedAndMergedPRBackfillReconcilesIssueStatus(t *testing.T) {
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := app.NewService(store, nil)

	// Create, finalize, and archive a case to simulate a merged PR whose linked case is already archived.
	archivedCase, err := s.OpenCase(ctx, "archived-goal", "done", zone.Secure, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"from": archivedCase.State, "to": caseflow.AtRisk})
	if _, err := store.AppendCase(ctx, archivedCase.ID, ledger.Event{
		Type:   ledger.HillMoved,
		Zone:   archivedCase.Zone,
		CaseID: archivedCase.ID,
		Data:   raw,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCaseArchived(ctx, archivedCase.ID, true); err != nil {
		t.Fatal(err)
	}

	conn := &prBackfillConnector{
		prs: map[string]port.ExternalPREnvelope{
			"github:sayaya1090/nerv#14": {
				ExternalRef:     "github:sayaya1090/nerv#14",
				Title:           fmt.Sprintf("[%s] merged PR for archived case", archivedCase.ID),
				State:           "merged",
				LinkedIssueRefs: []string{archivedCase.ID},
			},
			"github:sayaya1090/nerv#15": {
				ExternalRef: "github:sayaya1090/nerv#15",
				Title:       "[CASE-27] closed PR without merge",
				State:       "closed",
			},
			"github:sayaya1090/nerv#16": {
				ExternalRef: "github:sayaya1090/nerv#16",
				Title:       "merged PR awaiting release",
				State:       "merged",
			},
		},
	}
	s.WithConnectors(map[string]port.ExternalConnector{"github-nerv": conn})

	for _, tc := range []struct {
		id  string
		ref string
	}{
		{"ISS-PR-14", "github:sayaya1090/nerv#14"},
		{"ISS-PR-15", "github:sayaya1090/nerv#15"},
		{"ISS-PR-16", "github:sayaya1090/nerv#16"},
	} {
		if err := s.OpenIssue(ctx, delivery.Issue{
			IssueID:         tc.id,
			Title:           tc.id,
			ExternalRef:     tc.ref,
			ExternalPRRefs:  []string{tc.ref},
			Zone:            zone.Secure,
			Severity:        delivery.SeverityMedium,
			Status:          delivery.IssueOpen,
			SourceConnector: "github-nerv",
		}); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := s.PullExternalConnector(ctx, "github-nerv"); err != nil {
		t.Fatalf("PullExternalConnector failed: %v", err)
	}

	issues, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if got := issues["ISS-PR-14"].Status; got != delivery.IssueClosed {
		t.Fatalf("merged PR with archived case: want status=%q, got %q", delivery.IssueClosed, got)
	}
	if got := issues["ISS-PR-15"].Status; got != delivery.IssueClosed {
		t.Fatalf("closed PR without merge: want status=%q, got %q", delivery.IssueClosed, got)
	}
	if got := issues["ISS-PR-16"].Status; got != delivery.IssueVerified {
		t.Fatalf("merged PR without archived case: want status=%q, got %q", delivery.IssueVerified, got)
	}
}
