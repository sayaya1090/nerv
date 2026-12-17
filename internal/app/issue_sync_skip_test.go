package app

import (
	"context"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type incrementalTestConnector struct {
	port.ExternalConnector
	name          string
	incremental   bool
	backfillCalls []string
}

func (c *incrementalTestConnector) Name() string    { return c.name }
func (c *incrementalTestConnector) Zone() zone.Zone { return zone.Secure }
func (c *incrementalTestConnector) FetchOpenItems(context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (c *incrementalTestConnector) SupportsIncrementalIssueSync() bool { return c.incremental }
func (c *incrementalTestConnector) FetchIssueByRef(_ context.Context, ref string) (port.ExternalIssueEnvelope, bool, error) {
	c.backfillCalls = append(c.backfillCalls, ref)
	return port.ExternalIssueEnvelope{}, false, nil
}

func TestIngestExternalItems_SkipsLinkedAndClosedIssuesButUpdatesUnlinkedOpen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)

	seed := []delivery.Issue{
		{
			IssueID:         "ISS-LINKED",
			Title:           "Linked original",
			Body:            "Original body",
			ExternalRef:     "github:org/repo#1",
			Zone:            zone.Secure,
			Severity:        delivery.SeverityMedium,
			Status:          delivery.IssueInCase,
			ActiveCaseID:    "CASE-99",
			SourceConnector: "gh",
		},
		{
			IssueID:         "ISS-CLOSED",
			Title:           "Closed original",
			Body:            "Closed body",
			ExternalRef:     "github:org/repo#2",
			Zone:            zone.Secure,
			Severity:        delivery.SeverityMedium,
			Status:          delivery.IssueClosed,
			SourceConnector: "gh",
		},
		{
			IssueID:         "ISS-RELEASED",
			Title:           "Released original",
			Body:            "Released body",
			ExternalRef:     "github:org/repo#3",
			Zone:            zone.Secure,
			Severity:        delivery.SeverityMedium,
			Status:          delivery.IssueReleased,
			SourceConnector: "gh",
		},
		{
			IssueID:         "ISS-WONTFIX",
			Title:           "Wontfix original",
			Body:            "Wontfix body",
			ExternalRef:     "github:org/repo#4",
			Zone:            zone.Secure,
			Severity:        delivery.SeverityLow,
			Status:          delivery.IssueWontFix,
			SourceConnector: "gh",
		},
		{
			IssueID:         "ISS-VERIFIED",
			Title:           "Verified original",
			Body:            "Verified body",
			ExternalRef:     "github:org/repo#5",
			Zone:            zone.Secure,
			Severity:        delivery.SeverityMedium,
			Status:          delivery.IssueVerified,
			SourceConnector: "gh",
		},
		{
			IssueID:         "ISS-OPEN",
			Title:           "Open original",
			Body:            "Open body",
			ExternalRef:     "github:org/repo#6",
			Zone:            zone.Secure,
			Severity:        delivery.SeverityMedium,
			Status:          delivery.IssueOpen,
			SourceConnector: "gh",
		},
	}
	for _, iss := range seed {
		if err := svc.OpenIssue(ctx, iss); err != nil {
			t.Fatal(err)
		}
	}

	evsBefore, err := st.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	if err != nil {
		t.Fatal(err)
	}

	sum, err := svc.IngestExternalItems(ctx, "gh", zone.Secure, []port.ExternalIssueEnvelope{
		{ExternalRef: "github:org/repo#1", Title: "Linked edited", Body: "Edited body", State: "open", Comments: []port.ExternalIssueComment{{ID: "c1", Body: "new comment"}}, CommentsSynced: true},
		{ExternalRef: "github:org/repo#2", Title: "Closed edited", Body: "Edited body", State: "closed", Comments: []port.ExternalIssueComment{{ID: "c2", Body: "new comment"}}, CommentsSynced: true},
		{ExternalRef: "github:org/repo#3", Title: "Released edited", Body: "Edited body", State: "closed"},
		{ExternalRef: "github:org/repo#4", Title: "Wontfix edited", Body: "Edited body", State: "closed"},
		{ExternalRef: "github:org/repo#5", Title: "Verified edited", Body: "Edited body", State: "closed"},
		{ExternalRef: "github:org/repo#6", Title: "Open edited", Body: "Open body v2", State: "open", Comments: []port.ExternalIssueComment{{ID: "c6", Body: "comment v2"}}, CommentsSynced: true},
	}, nil)
	if err != nil {
		t.Fatalf("IngestExternalItems: %v", err)
	}
	if sum.IssuesOpened != 0 || sum.IssuesUpdated != 1 {
		t.Fatalf("expected only 1 unlinked open issue updated, got %+v", sum)
	}

	evsAfter, err := st.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evsAfter)-len(evsBefore) != 1 {
		t.Fatalf("expected exactly 1 issue.updated event appended, got %d", len(evsAfter)-len(evsBefore))
	}

	got, err := svc.ListIssues(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if got["ISS-LINKED"].Title != "Linked original" || len(got["ISS-LINKED"].Comments) != 0 {
		t.Fatalf("linked issue must not be overwritten: %+v", got["ISS-LINKED"])
	}
	if got["ISS-CLOSED"].Title != "Closed original" || got["ISS-RELEASED"].Title != "Released original" || got["ISS-WONTFIX"].Title != "Wontfix original" || got["ISS-VERIFIED"].Title != "Verified original" {
		t.Fatalf("terminal issues must not be overwritten: closed=%q released=%q wontfix=%q verified=%q",
			got["ISS-CLOSED"].Title, got["ISS-RELEASED"].Title, got["ISS-WONTFIX"].Title, got["ISS-VERIFIED"].Title)
	}
	if got["ISS-OPEN"].Title != "Open edited" || got["ISS-OPEN"].Body != "Open body v2" || len(got["ISS-OPEN"].Comments) != 1 || got["ISS-OPEN"].Comments[0].Body != "comment v2" {
		t.Fatalf("unlinked open issue should be updated cleanly: %+v", got["ISS-OPEN"])
	}
}

func TestPullExternalConnector_SkipsBackfillForIncrementalConnectorAndTerminalOrLinkedIssues(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	incConn := &incrementalTestConnector{name: "gh-inc", incremental: true}
	legacyConn := &incrementalTestConnector{name: "legacy", incremental: false}
	svc := NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{
		"gh-inc": incConn,
		"legacy": legacyConn,
	})

	for _, iss := range []delivery.Issue{
		{IssueID: "INC-OPEN", Title: "inc open", ExternalRef: "github:org/repo#10", Zone: zone.Secure, Severity: delivery.SeverityLow, Status: delivery.IssueOpen, SourceConnector: "gh-inc"},
		{IssueID: "LEG-LINKED", Title: "leg linked", ExternalRef: "legacy#1", Zone: zone.Secure, Severity: delivery.SeverityLow, Status: delivery.IssueInCase, ActiveCaseID: "CASE-1", SourceConnector: "legacy"},
		{IssueID: "LEG-CLOSED", Title: "leg closed", ExternalRef: "legacy#2", Zone: zone.Secure, Severity: delivery.SeverityLow, Status: delivery.IssueClosed, SourceConnector: "legacy"},
		{IssueID: "LEG-RELEASED", Title: "leg released", ExternalRef: "legacy#3", Zone: zone.Secure, Severity: delivery.SeverityLow, Status: delivery.IssueReleased, SourceConnector: "legacy"},
		{IssueID: "LEG-OPEN", Title: "leg open", ExternalRef: "legacy#4", Zone: zone.Secure, Severity: delivery.SeverityLow, Status: delivery.IssueOpen, SourceConnector: "legacy"},
	} {
		if err := svc.OpenIssue(ctx, iss); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := svc.PullExternalConnector(ctx, "gh-inc"); err != nil {
		t.Fatal(err)
	}
	if len(incConn.backfillCalls) != 0 {
		t.Fatalf("incremental connector must skip per-issue backfill, got calls=%v", incConn.backfillCalls)
	}

	if _, err := svc.PullExternalConnector(ctx, "legacy"); err != nil {
		t.Fatal(err)
	}
	if len(legacyConn.backfillCalls) != 1 || legacyConn.backfillCalls[0] != "legacy#4" {
		t.Fatalf("legacy backfill must only query unlinked open issues, got calls=%v", legacyConn.backfillCalls)
	}
}
