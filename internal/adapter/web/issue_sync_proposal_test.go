package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type proposalSyncConnector struct {
	blockingWebSyncConnector
	state string
}

func (c *proposalSyncConnector) FetchOpenItems(context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	const ref = "github:sayaya1090/nerv#"
	return []port.ExternalIssueEnvelope{{ExternalRef: ref + "1200", Title: "real issue", State: "open", LinkedPRRefs: []string{ref + "1201"}}},
		[]port.ExternalPREnvelope{
			{ExternalRef: ref + "1180", Title: "PR 1180", State: c.state},
			{ExternalRef: ref + "1181", Title: "PR 1181", State: c.state},
			{ExternalRef: ref + "1201", Title: "related PR", State: c.state, LinkedIssueRefs: []string{ref + "1200"}},
		}, nil
}

func TestWorkspaceIssueSyncStandalonePR(t *testing.T) {
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	conn := &proposalSyncConnector{blockingWebSyncConnector: blockingWebSyncConnector{name: "github-nerv", z: zone.Secure}}
	ws := workspace.Workspace{ID: "nerv", Name: "Nerv", Connectors: []string{conn.Name()}}
	svc := app.NewService(store, nil).WithConnectors(map[string]port.ExternalConnector{conn.Name(): conn}).WithScheduler(app.SchedulerConfig{AutoProposeCases: true})
	svc.WithWorkspaces(map[string]workspace.Workspace{ws.ID: ws})
	srv, err := NewServer(svc, store, Config{UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	wc := workspaceRequestContext{current: workspaceChoice{ID: ws.ID}, zone: zone.Secure}
	for n, state := range []string{"open", "merged", "merged"} {
		want := 0
		if n == 0 {
			want = 1
		}
		conn.state = state
		w := httptest.NewRecorder()
		srv.serveWorkspaceSyncIssues(w, httptest.NewRequest(http.MethodPost, "/api/issues/sync", nil), wc)
		var result struct {
			Synced, Proposed int
			Errors           []string
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Errors) != 0 || result.Synced != 1 || result.Proposed != want {
			t.Fatalf("sync %d: %d %s", n, w.Code, w.Body.String())
		}
		w = httptest.NewRecorder()
		srv.serveScopedIssuesPropose(w, httptest.NewRequest(http.MethodPost, "/api/issues/propose", strings.NewReader("{}")), &ws)
		if w.Code != 201 || !strings.Contains(w.Body.String(), `"count":0`) {
			t.Fatalf("bulk: %d %s", w.Code, w.Body.String())
		}
		if ids, err := svc.ProposeCasesForUnlinkedIssues(ctx); err != nil || len(ids) != 0 {
			t.Fatalf("scheduled: %v %v", ids, err)
		}
		issues, err := svc.ListIssues(ctx, zone.Secure)
		if err != nil || len(issues) != 3 {
			t.Fatalf("issues: %v %v", issues, err)
		}
		for id, iss := range issues {
			if strings.HasSuffix(iss.ExternalRef, "#1200") {
				continue
			}
			if _, _, err := svc.ProposeCaseForIssuesInWorkspace(ctx, []string{id}, ws.ID); err == nil {
				t.Fatalf("manual PR proposal allowed: %s", id)
			}
		}
		rows, cards, err := svc.Dashboard(ctx)
		if err != nil || len(rows) != 1 || len(cards) != 1 || cards[0].CaseID != "CASE-NERV-1200" {
			t.Fatalf("sync %d: %v %v", n, cards, err)
		}
	}
}
