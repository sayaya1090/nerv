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
	t.Parallel()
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
		err := s.OpenIssue(t.Context(), delivery.Issue{IssueID: ref, Title: ref, ExternalRef: ref, Zone: zone.Secure, Severity: delivery.SeverityLow, Status: delivery.IssueOpen, SourceConnector: "inbound", Comments: []delivery.IssueComment{{ID: "removed", Body: "before"}}})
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
	if err != nil || issues["issue-20"].Status != delivery.IssueVerified || len(issues["issue-20"].Comments) != 0 || len(issues["issue-19"].Comments) != 1 {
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
	t.Parallel()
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

func TestCaseOwnedPRsNotCollectedAsFeedback(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := app.NewService(store, nil)

	// 1. Direct NERV case with recorded CasePullRequest (custom branch name).
	cLinked, err := s.OpenCase(ctx, "CASE-101", "recorded case PR", zone.Secure, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	prPayload, _ := json.Marshal(caseflow.CasePullRequest{
		Connector:  "github-nerv",
		Repo:       "sayaya1090/nerv",
		Number:     201,
		URL:        "https://github.com/sayaya1090/nerv/pull/201",
		HeadBranch: "feat/case-101-custom",
		BaseBranch: "main",
		Title:      "custom branch PR",
	})
	if _, err := store.AppendCase(ctx, cLinked.ID, ledger.Event{
		Type:   ledger.CasePRLinked,
		CaseID: cLinked.ID,
		Zone:   cLinked.Zone,
		Data:   prPayload,
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Direct NERV case referenced by ID in a PR title/body.
	cRef, err := s.OpenCase(ctx, "CASE-102", "referenced case PR", zone.Secure, 10, 1)
	if err != nil {
		t.Fatal(err)
	}

	// 3. Existing external issue already bound to CASE-103: PR should link onto it, not duplicate.
	if err := s.OpenIssue(ctx, delivery.Issue{
		IssueID:         "ISS-EXT-103",
		Title:           "Customer bug",
		ExternalRef:     "github:sayaya1090/nerv#103",
		Zone:            zone.Secure,
		Severity:        delivery.SeverityMedium,
		Status:          delivery.IssueInCase,
		ActiveCaseID:    "CASE-103",
		SourceConnector: "github-nerv",
	}); err != nil {
		t.Fatal(err)
	}

	sum, err := s.IngestExternalItems(ctx, "github-nerv", zone.Secure, nil, []port.ExternalPREnvelope{
		{
			ExternalRef:     "github:sayaya1090/nerv#200",
			Title:           "[CASE-35] auto PR branch",
			HeadRef:         "nerv/case-35",
			URL:             "https://github.com/sayaya1090/nerv/pull/200",
			State:           "open",
			LinkedIssueRefs: []string{"CASE-35"},
		},
		{
			ExternalRef: "github:sayaya1090/nerv#201",
			Title:       "custom branch PR",
			HeadRef:     "feat/case-101-custom",
			URL:         "https://github.com/sayaya1090/nerv/pull/201",
			State:       "open",
		},
		{
			ExternalRef:     "github:sayaya1090/nerv#202",
			Title:           "feat(web): UI update (" + cRef.ID + ")",
			HeadRef:         "feat/ui-update",
			URL:             "https://github.com/sayaya1090/nerv/pull/202",
			State:           "open",
			LinkedIssueRefs: []string{cRef.ID},
		},
		{
			ExternalRef:     "github:sayaya1090/nerv#203",
			Title:           "[CASE-103] fix customer bug",
			HeadRef:         "nerv/case-103",
			URL:             "https://github.com/sayaya1090/nerv/pull/203",
			State:           "open",
			LinkedIssueRefs: []string{"CASE-103"},
		},
		{
			ExternalRef: "github:sayaya1090/nerv#204",
			Title:       "docs: external contributor typo fix",
			HeadRef:     "feat/case-101-custom",
			URL:         "https://github.com/sayaya1090/nerv/pull/204",
			State:       "open",
		},
	})
	if err != nil {
		t.Fatalf("IngestExternalItems failed: %v", err)
	}
	if sum.IssuesOpened != 3 {
		t.Fatalf("expected PRs 200,202,204: %+v", sum)
	}

	issues, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 4 {
		t.Fatalf("want 4 issues total (ISS-EXT-103 + standalone PRs), got %d: %+v", len(issues), issues)
	}
	iss103 := issues["ISS-EXT-103"]
	if len(iss103.ExternalPRRefs) != 1 || iss103.ExternalPRRefs[0] != "github:sayaya1090/nerv#203" {
		t.Fatalf("expected PR #203 linked onto ISS-EXT-103, got %+v", iss103.ExternalPRRefs)
	}
	fbs, err := s.ListFeedback(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if len(fbs) != 3 {
		t.Fatalf("unexpected feedback %+v", fbs)
	}
	for _, fb := range fbs {
		if fb.ExternalRef == "github:sayaya1090/nerv#201" {
			t.Fatal("re-ingested recorded PR")
		}
	}
	for _, tc := range []struct{ connector, repo string }{
		{"github-other", "acme/lib"},
		{"github-other", "sayaya1090/nerv"},
		{"github-nerv", "acme/lib"},
	} {
		sum, err := s.IngestExternalItems(ctx, tc.connector, zone.Secure, nil, []port.ExternalPREnvelope{{
			ExternalRef: "github:" + tc.repo + "#201", HeadRef: "feat/case-101-custom", Title: "independent contribution", State: "open", URL: "https://github.com/" + tc.repo + "/pull/201",
		}})
		if err != nil || sum.IssuesOpened != 1 {
			t.Fatalf("unrelated PR %v: %+v %v", tc, sum, err)
		}
	}
}
