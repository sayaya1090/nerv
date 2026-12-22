package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestOnboarding_CleanURLServesIndexHTML(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(st, nil)
	staticFS := fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><html><body>NERV_ONBOARDING_SPA</body></html>")},
	}
	srv, err := web.NewServer(svc, st, web.Config{
		SessionToken: "mgr-tok",
		StaticFS:     staticFS,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/onboarding", nil)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /onboarding (text/html): expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "NERV_ONBOARDING_SPA") {
		t.Fatalf("GET /onboarding: expected SPA shell HTML, got %q", rec.Body.String())
	}
}

func TestOnboarding_MenusReportEmptyNodeAndReadyState(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(st, nil)
	srv, err := web.NewServer(svc, st, web.Config{
		SessionToken: "mgr-tok",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	type menusResp struct {
		Onboarding struct {
			NeedsOnboarding bool `json:"needs_onboarding"`
			ReposCount      int  `json:"repos_count"`
			SeatsCount      int  `json:"seats_count"`
			ConnectorsCount int  `json:"connectors_count"`
			WorkspacesCount int  `json:"workspaces_count"`
		} `json:"onboarding"`
	}

	fetchMenus := func(z string) menusResp {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/menus?zone="+z, nil)
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/menus?zone=%s: expected 200, got %d (%s)", z, rec.Code, rec.Body.String())
		}
		var out menusResp
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal menus: %v", err)
		}
		return out
	}

	// 1. Empty node: repos=0, seats=0 => needs_onboarding=true
	empty := fetchMenus("secure")
	if !empty.Onboarding.NeedsOnboarding {
		t.Fatalf("expected needs_onboarding=true on empty node, got %+v", empty.Onboarding)
	}
	if empty.Onboarding.ReposCount != 0 || empty.Onboarding.SeatsCount != 0 {
		t.Fatalf("expected 0 repos and 0 seats, got %+v", empty.Onboarding)
	}

	// Open zone query also succeeds without error.
	openResp := fetchMenus("open")
	if !openResp.Onboarding.NeedsOnboarding {
		t.Fatalf("expected needs_onboarding=true on open zone empty node, got %+v", openResp.Onboarding)
	}

	// 2. Register a repo and a seat => needs_onboarding=false
	ep := zone.EndpointProfile{Name: "local-dev", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	svc.WithRepos(map[string]string{
		"demo": t.TempDir(),
	}).WithEndpoints([]zone.EndpointProfile{ep})
	if err := svc.ProvisionSeat(context.Background(), archetype.Seat{
		SeatID:            "dev-1",
		Zone:              zone.Secure,
		ArchetypeID:       archetype.BackendDev,
		Delegate:          "codex",
		EndpointProfile:   ep.Name,
		AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatalf("ProvisionSeat: %v", err)
	}

	ready := fetchMenus("secure")
	if ready.Onboarding.NeedsOnboarding {
		t.Fatalf("expected needs_onboarding=false once repo and seat exist, got %+v", ready.Onboarding)
	}
	if ready.Onboarding.ReposCount != 1 || ready.Onboarding.SeatsCount != 1 {
		t.Fatalf("expected repos_count=1 and seats_count=1, got %+v", ready.Onboarding)
	}
}
