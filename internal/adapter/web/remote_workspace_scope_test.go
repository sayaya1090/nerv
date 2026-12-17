package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestRemoteHandoffWorkspaceScopeInboxIsolation(t *testing.T) {
	t.Parallel()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, declass.New())
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-design": {ID: "ws-design", Seats: []string{"design-seat"}}, // No repositories!
		"ws-other":  {ID: "ws-other", Seats: []string{"other-seat"}},
	})
	userFile := filepath.Join(t.TempDir(), "users.json")
	s, err := NewServer(svc, store, Config{UserFile: userFile})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	dir := t.TempDir()
	for _, item := range []struct{ id, seat, project string }{
		{"h-design", "design-seat", "ws-design"},
		{"h-other", "other-seat", "ws-other"},
	} {
		job := nodecatalog.Handoff{
			Node:    "peer",
			Receipt: nodecatalog.Receipt{Status: "pending"},
			RemoteRequest: port.RemoteRequest{
				ID:      item.id,
				Seat:    item.seat,
				Project: item.project,
				Zone:    zone.Secure,
				Expires: time.Now().Add(time.Hour),
			},
		}
		b, _ := json.Marshal(job)
		if err := os.WriteFile(filepath.Join(dir, "peer~"+item.id+".json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s.nodeCatalog = &nodecatalog.Catalog{}
	if err := s.nodeCatalog.EnableHandoffs(dir, nil); err != nil {
		t.Fatal(err)
	}

	grant := userGrant{
		Subject:        "designer",
		Issuer:         localIssuer,
		Role:           "member",
		Scope:          zone.Secure,
		ManagedSeats:   []string{"design-seat"},
		WorkspaceRoles: map[string]string{"ws-design": "operator"},
	}
	if err := s.users.update(grant, false); err != nil {
		t.Fatal(err)
	}
	code, err := s.users.issueRecovery(grant)
	if err != nil {
		t.Fatal(err)
	}

	call := func(method, path, body, cookie string, wantStatus int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		r.Header.Set("Origin", "https://localhost")
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "nerv_sso", Value: cookie})
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != wantStatus {
			t.Fatalf("%s %s: got %d, want %d (%s)", method, path, w.Code, wantStatus, w.Body.String())
		}
		return w
	}

	call("POST", "/auth/recover", `{"subject":"designer","password":"designpass1","code":"`+code+`"}`, "", 200)
	cookie := call("POST", "/auth/password", `{"subject":"designer","password":"designpass1"}`, "", 200).Result().Cookies()[0].Value

	// Workspace-scoped remote handoff (j.Project == "ws-design", no repo) is visible in ws-design and isolated from ws-other.
	resp := call("GET", "/api/remote-handoffs?zone=secure&workspace=ws-design", "", cookie, 200).Body.String()
	if !strings.Contains(resp, `"id":"h-design"`) {
		t.Fatalf("expected ws-design member to see workspace-scoped handoff h-design, got %s", resp)
	}
	if !strings.Contains(resp, `"workspace_id":"ws-design"`) {
		t.Fatalf("expected /api/remote-handoffs response to include resolved workspace_id=ws-design, got %s", resp)
	}
	if strings.Contains(resp, `"id":"h-other"`) {
		t.Fatalf("expected ws-other handoff to be isolated, got %s", resp)
	}
}
