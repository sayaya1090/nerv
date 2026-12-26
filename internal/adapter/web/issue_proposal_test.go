package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type unavailableProposalJudge struct{}

func (unavailableProposalJudge) Judge(context.Context, string, any) (port.Judgment, error) {
	return port.Judgment{}, os.ErrNotExist
}

func TestIssueProposalScopeBeforeJudgeFallback(t *testing.T) {
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{"alpha": {ID: "alpha", Name: "Alpha"}, "beta": {ID: "beta", Name: "Beta"}})
	if err := svc.OpenIssue(ctx, delivery.Issue{IssueID: "ISS-TEST", Title: "example", WorkspaceID: "alpha", Zone: zone.Secure, Severity: delivery.SeverityMedium, Status: delivery.IssueOpen}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{ID: "CASE-EXISTING", Goal: "existing", Zone: zone.Secure, WorkspaceID: "alpha", MaxMinutes: 45, MaxCostUSD: 2}); err != nil {
		t.Fatal(err)
	}
	svc.WithJudges(map[zone.Zone]port.JudgmentProvider{zone.Secure: unavailableProposalJudge{}})
	s, err := NewServer(svc, store, Config{UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, tc := range []struct {
		ws, role string
		want     int
	}{
		{"alpha", "viewer", http.StatusForbidden},
		{"beta", "operator", http.StatusForbidden},
		{"alpha", "operator", http.StatusCreated},
	} {
		g := userGrant{Issuer: localIssuer, Subject: tc.ws + tc.role, Role: "member", Scope: zone.Secure, WorkspaceRoles: map[string]string{tc.ws: tc.role}}
		if err := s.users.update(g, false); err != nil {
			t.Fatal(err)
		}
		s.users.mu.Lock()
		token, err := s.users.sessionLocked(ctx, g, time.Now().Add(time.Hour))
		s.users.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "https://localhost/api/issues/propose", strings.NewReader(`{"issue_ids":["ISS-TEST"]}`))
		r.Header.Set("Origin", "https://localhost")
		r.Header.Set("X-Nerv-Workspace", tc.ws)
		r.AddCookie(&http.Cookie{Name: "nerv_sso", Value: token})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("%+v: %d %s", tc, w.Code, w.Body.String())
		}
		if tc.want == http.StatusForbidden {
			if ids, err := store.ListCases(ctx); err != nil || len(ids) != 1 {
				t.Fatalf("unauthorized draft: %v %v", ids, err)
			}
		}
	}
}
