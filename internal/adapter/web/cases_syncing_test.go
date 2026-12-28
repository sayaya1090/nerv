package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type blockingWebSyncConnector struct {
	port.ExternalConnector
	name    string
	z       zone.Zone
	started chan struct{}
	release chan struct{}
}

func (b *blockingWebSyncConnector) Name() string     { return b.name }
func (b *blockingWebSyncConnector) Provider() string { return "github" }
func (b *blockingWebSyncConnector) Target() string   { return "org/repo" }
func (b *blockingWebSyncConnector) Zone() zone.Zone  { return b.z }
func (b *blockingWebSyncConnector) FetchOpenItems(ctx context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	close(b.started)
	select {
	case <-b.release:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	return nil, nil, nil
}

func TestHandleCases_ExposesIssuesSyncingStateDuringPull(t *testing.T) {
	t.Parallel()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	conn := &blockingWebSyncConnector{
		name:    "gh-sync",
		z:       zone.Secure,
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	svc := app.NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{
		"gh-sync": conn,
	})
	srv, err := NewServer(svc, st, Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	fetchSyncState := func() (bool, []string) {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/cases", nil)
		req.Header.Set("Authorization", "Bearer "+srv.Token())
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/cases status=%d body=%s", rec.Code, rec.Body.String())
		}
		var payload struct {
			IssuesSyncing           bool     `json:"issues_syncing"`
			IssuesSyncingConnectors []string `json:"issues_syncing_connectors"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode /api/cases: %v", err)
		}
		return payload.IssuesSyncing, payload.IssuesSyncingConnectors
	}

	if syncing, conns := fetchSyncState(); syncing || len(conns) != 0 {
		t.Fatalf("before sync: expected syncing=false conns=[], got syncing=%v conns=%v", syncing, conns)
	}

	done := make(chan error, 1)
	go func() {
		_, err := svc.PullExternalConnector(context.Background(), "gh-sync")
		done <- err
	}()

	select {
	case <-conn.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for sync start")
	}

	syncing, conns := fetchSyncState()
	if !syncing || !slices.Equal(conns, []string{"gh-sync"}) {
		t.Fatalf("during sync: expected syncing=true conns=[gh-sync], got syncing=%v conns=%v", syncing, conns)
	}

	close(conn.release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("PullExternalConnector failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for sync completion")
	}

	if syncing, conns := fetchSyncState(); syncing || len(conns) != 0 {
		t.Fatalf("after sync: expected syncing=false conns=[], got syncing=%v conns=%v", syncing, conns)
	}
}

type webCloseTracker struct{ blockingWebSyncConnector }

func (*webCloseTracker) EndpointOrigin() string             { return "http://127.0.0.1" }
func (*webCloseTracker) AllowsPublicPush() bool             { return false }
func (*webCloseTracker) SupportsIssueClose(ref string) bool { return ref == "github:org/repo#7" }
func (*webCloseTracker) PushGovernanceStatus(context.Context, port.ExternalStatusPush) error {
	return nil
}

func TestCasesReleaseCloseProjection(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	conn := &webCloseTracker{blockingWebSyncConnector{name: "gh", z: zone.Secure, started: make(chan struct{}), release: make(chan struct{})}}
	close(conn.release)
	svc := app.NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{"gh": conn})
	srv, err := NewServer(svc, st, Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	r := delivery.Release{ReleaseID: "REL-7", Zone: zone.Secure, IncludedIssue: []string{"ISS-7"}, State: delivery.ReleaseReleased}
	raw, _ := json.Marshal(r)
	if _, err = st.AppendGlobal(ctx, r.Zone, ledger.Event{Type: ledger.ReleaseDeployed, Zone: r.Zone, Actor: ledger.Actor{Kind: "manager", ID: "test"}, Data: raw}); err != nil {
		t.Fatal(err)
	}
	i := delivery.Issue{IssueID: "ISS-7", Zone: r.Zone, Title: "sync", Severity: delivery.SeverityMedium, ExternalRef: "github:org/repo#7", SourceConnector: "gh", ExternalPRRefs: []string{"github:org/repo#8"}, ExternalPRURLs: map[string]string{"github:org/repo#8": "https://github.com/org/repo/pull/8"}, TargetReleaseID: r.ReleaseID, Status: delivery.IssueReleased, ResolutionKind: "release_close_pending"}
	if err = svc.UpdateIssue(ctx, i); err != nil {
		t.Fatal(err)
	}
	for n, want := range []string{"release_close_pending", "released"} {
		if n == 1 {
			if _, err = svc.PullExternalConnector(ctx, conn.name); err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/cases", nil)
		req.Header.Set("Authorization", "Bearer "+srv.Token())
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		var payload struct {
			Issues []struct {
				delivery.Issue
				Links []delivery.ExternalLink `json:"external_links"`
			}
		}
		if err = json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || rec.Code != 200 || len(payload.Issues) != 1 {
			t.Fatal(rec.Code, err)
		}
		got := payload.Issues[0]
		if got.Status != delivery.IssueReleased || got.ResolutionKind != want || (got.ClosedBySeat == "nerv-release") != (n == 1) || len(got.Links) != 2 || got.Links[1].URL != "https://github.com/org/repo/pull/8" {
			t.Fatal(got)
		}
	}
}
