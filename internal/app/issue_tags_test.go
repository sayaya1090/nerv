package app_test

import (
	"context"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"slices"
	"testing"
)

type taggingJudge struct {
	port.ExternalConnector
	calls int
}

func (*taggingJudge) Zone() zone.Zone                                { return zone.Secure }
func (*taggingJudge) IssueClassificationCatalog() (string, []string) { return "m1", []string{"Chat"} }
func (j *taggingJudge) Judge(context.Context, string, any) (port.Judgment, error) {
	j.calls++
	return port.Judgment{Verdict: "defect", IDs: []string{"feature:Chat", "repo:web"}, Reason: "reported regression"}, nil
}
func TestIssueImportTaggingTimeAndReplay(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).WithRepos(map[string]string{"web": "."})
	in := port.ExternalIssueEnvelope{Title: "HTTP 429", Body: "ENOENT ![image](https://example.org/e.png) [trace](https://example.org/server.log)", CreatedAt: "2026-12-01T10:11:12+09:00", ExternalRef: "github:acme/web#42", Labels: []string{"Support", "Support"}}
	pull := func(name string) app.SyncSummary {
		t.Helper()
		s, e := svc.IngestExternalItems(ctx, name, zone.Secure, []port.ExternalIssueEnvelope{in}, nil)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	first := pull("one")
	id := first.SyncedIssueID[0]
	all, err := svc.ListIssues(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	iss := all[id]
	if iss.SourceCreatedAt != "2026-12-01T01:11:12Z" || iss.SourceRepo != "acme/web" || iss.Tags.Handling != "" || !slices.Equal(iss.Tags.ErrorCodes, []string{"ENOENT", "HTTP 429"}) || !slices.Equal(iss.Tags.Attachments, []string{"image", "log"}) || !slices.Equal(iss.Tags.Labels, []string{"Support"}) {
		t.Fatalf("unexpected metadata: %+v", iss)
	}
	j := &taggingJudge{}
	svc.WithJudges(map[zone.Zone]port.JudgmentProvider{zone.Secure: j})
	pull("one")
	if s := pull("one"); s.IssuesUpdated != 0 || j.calls != 1 {
		t.Fatalf("repeat: %+v, calls=%d", s, j.calls)
	}
	if _, err := svc.SetIssueHandling(ctx, id, "environment"); err != nil {
		t.Fatal(err)
	}
	in.Body = ""
	in.Title = "changed"
	pull("one")
	all, err = svc.ListIssues(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	iss = all[id]
	if iss.HandlingOverride != "environment" || iss.Tags.Handling != "defect" || len(iss.Tags.ErrorCodes) != 0 || len(iss.Tags.Attachments) != 0 || !slices.Equal(iss.Tags.Features, []string{"Chat"}) || !slices.Equal(iss.Tags.TargetRepos, []string{"web"}) {
		t.Fatalf("resync: %+v", iss)
	}
	if s := pull("two"); s.IssuesOpened != 1 || s.SyncedIssueID[0] == id {
		t.Fatalf("source collision: %+v", s)
	}
}
