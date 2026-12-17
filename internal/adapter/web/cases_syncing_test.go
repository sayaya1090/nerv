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
