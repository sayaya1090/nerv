package app_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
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
