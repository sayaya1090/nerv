package app

import (
	"context"
	"errors"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type staticSyncConnector struct {
	name   string
	z      zone.Zone
	issues []port.ExternalIssueEnvelope
}

func (c *staticSyncConnector) Name() string          { return c.name }
func (c *staticSyncConnector) Provider() string      { return "github" }
func (c *staticSyncConnector) Target() string        { return "org/repo" }
func (c *staticSyncConnector) Zone() zone.Zone       { return c.z }
func (c *staticSyncConnector) AllowsPublicPush() bool { return false }
func (c *staticSyncConnector) FetchOpenItems(context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return c.issues, nil, nil
}
func (c *staticSyncConnector) VerifyAndParseWebhook(map[string]string, []byte) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (c *staticSyncConnector) PushGovernanceStatus(context.Context, port.ExternalStatusPush) error {
	return nil
}

type failingJudgeStub struct {
	err error
}

func (j failingJudgeStub) Judge(context.Context, string, any) (port.Judgment, error) {
	if j.err != nil {
		return port.Judgment{}, j.err
	}
	return port.Judgment{Verdict: "bogus-verdict"}, nil
}

type countingGlobalReadStore struct {
	port.LedgerStore
	fromSeqs []int64
}

func (s *countingGlobalReadStore) ReadGlobal(ctx context.Context, readerZone, targetZone zone.Zone, fromSeq int64) ([]ledger.Event, error) {
	if targetZone == zone.Secure {
		s.fromSeqs = append(s.fromSeqs, fromSeq)
	}
	return s.LedgerStore.ReadGlobal(ctx, readerZone, targetZone, fromSeq)
}

func TestSyncConnector_UnchangedIssuesWithLinksWriteZeroIssueUpdatedEvents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	conn := &staticSyncConnector{
		name: "opencode-voc-source",
		z:    zone.Secure,
		issues: []port.ExternalIssueEnvelope{
			{
				ExternalRef: "github:org/repo#101",
				URL:         "https://github.com/org/repo/issues/101",
				Title:       "Issue with plain HTTP links",
				Body:        "See https://example.com/docs/guide and https://github.com/org/repo/issues/42 for context.",
				State:       "open",
				CreatedAt:   "2026-12-16T01:00:00Z",
				Attachments: []string{"notes.txt"},
				Labels:      []string{"  "},
			},
			{
				ExternalRef: "github:org/repo#102",
				URL:         "https://github.com/org/repo/issues/102",
				Title:       "Issue with image and labels",
				Body:        "Screenshot ![bug](https://example.com/bug.png) HTTP 502",
				State:       "open",
				CreatedAt:   "2026-12-16T02:00:00Z",
				Labels:      []string{"bug", "p1"},
			},
		},
	}
	svc.WithConnectors(map[string]port.ExternalConnector{"opencode-voc-source": conn})

	sum1, err := svc.PullExternalConnector(ctx, "opencode-voc-source")
	if err != nil {
		t.Fatalf("PullExternalConnector #1: %v", err)
	}
	if sum1.IssuesOpened != 2 || sum1.IssuesUpdated != 0 {
		t.Fatalf("expected 2 opened / 0 updated on first sync, got %+v", sum1)
	}

	evsAfter1, err := st.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	if err != nil {
		t.Fatal(err)
	}

	// Repeated syncs with identical issues must append ZERO issue.updated events!
	for i := 2; i <= 4; i++ {
		sum, err := svc.PullExternalConnector(ctx, "opencode-voc-source")
		if err != nil {
			t.Fatalf("PullExternalConnector #%d: %v", i, err)
		}
		if sum.IssuesOpened != 0 || sum.IssuesUpdated != 0 {
			t.Fatalf("PullExternalConnector #%d: expected 0 opened / 0 updated, got %+v", i, sum)
		}
	}
	evsAfter4, err := st.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evsAfter4) != len(evsAfter1) {
		t.Fatalf("expected zero new ledger events across no-op syncs, before=%d after=%d", len(evsAfter1), len(evsAfter4))
	}
}

func TestTagImportedIssue_JudgeFailurePreservesPreviousClassification(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	svc.judges = map[zone.Zone]port.JudgmentProvider{
		zone.Secure: failingJudgeStub{err: errors.New("judge timeout")},
	}

	prev := delivery.Issue{
		IssueID:           "ISS-JUDGE-1",
		Title:             "Flaky sync",
		Body:              "See https://example.com/a",
		Zone:              zone.Secure,
		Status:            delivery.IssueOpen,
		ExternalRef:       "github:org/repo#1",
		SourceConnector:   "gh",
		SourceRepo:        "org/repo",
		ClassificationKey: "prior-key-abc",
		Tags: delivery.IssueTags{
			Handling:    "defect",
			Features:    []string{"sync"},
			TargetRepos: []string{"nerv"},
		},
	}
	updated := prev
	svc.tagImportedIssue(ctx, &updated, port.ExternalIssueEnvelope{
		ExternalRef: "github:org/repo#1",
		Title:       prev.Title,
		Body:        prev.Body,
	}, "gh")

	if !equalIssueEnvelope(prev, updated) {
		t.Fatalf("expected judge failure to preserve prior classification without diff: prev=%+v updated=%+v", prev, updated)
	}
}

func TestUpdateIssuesBatch_SkipsIdenticalNoOpWriteAndListIssuesUsesIncrementalCache(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	rawStore, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	spy := &countingGlobalReadStore{LedgerStore: rawStore}
	svc := NewService(spy, nil)

	iss := delivery.Issue{
		IssueID: "ISS-CACHE-1",
		Title:   "Initial title",
		Body:    "Initial body",
		Kind:    "bug",
		Severity: delivery.SeverityMedium,
		Status:  delivery.IssueOpen,
		Zone:    zone.Secure,
	}
	if err := svc.OpenIssue(ctx, iss); err != nil {
		t.Fatalf("OpenIssue: %v", err)
	}
	loaded, err := svc.ListIssues(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	persisted := loaded[iss.IssueID]

	evsBefore, err := rawStore.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Identical UpdateIssue must be a no-op (no ledger event appended).
	if err := svc.UpdateIssue(ctx, persisted); err != nil {
		t.Fatalf("no-op UpdateIssue: %v", err)
	}
	evsAfterNoOp, err := rawStore.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evsAfterNoOp) != len(evsBefore) {
		t.Fatalf("expected no-op UpdateIssue to append 0 events, before=%d after=%d", len(evsBefore), len(evsAfterNoOp))
	}

	// Verify incremental cache reads only from lastSeq (> 0) on subsequent ListIssues calls.
	spy.fromSeqs = nil
	if _, err := svc.ListIssues(ctx, zone.Secure); err != nil {
		t.Fatal(err)
	}
	if len(spy.fromSeqs) != 1 || spy.fromSeqs[0] == 0 {
		t.Fatalf("expected incremental ReadGlobal fromSeq > 0, got %v", spy.fromSeqs)
	}

	// Real update is persisted and immediately visible through incremental cache.
	persisted.Title = "Updated title"
	if err := svc.UpdateIssue(ctx, persisted); err != nil {
		t.Fatalf("real UpdateIssue: %v", err)
	}
	loaded2, err := svc.ListIssues(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if loaded2[iss.IssueID].Title != "Updated title" {
		t.Fatalf("expected updated title from incremental cache, got %q", loaded2[iss.IssueID].Title)
	}
}
