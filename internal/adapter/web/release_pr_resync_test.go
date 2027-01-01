package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
)

func TestResyncReleasePRRoute(t *testing.T) {
	spec, ok := LookupRouteSpec("POST /api/releases/{releaseID}/resync-pr")
	if !ok || !spec.AuthRequired || !spec.Mutates || spec.ZoneScope != ZoneScopeSecureOnly || spec.WorkspaceScope != WorkspaceScopeReleaseMutation || spec.MinWorkspaceRole != WorkspaceRoleAdmin {
		t.Fatal(spec)
	}
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(app.NewService(st, declass.New()), st, Config{SessionToken: "mgr-tok", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	for _, token := range []string{"", "mgr-tok"} {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/releases/REL-MISSING/resync-pr", strings.NewReader(`{"case_id":"CASE-TEST"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Nerv-Token", token)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if token == "" && w.Code != 401 && w.Code != 403 || token != "" && w.Code != 409 && w.Code != 404 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

func TestResyncReleasePRError(t *testing.T) {
	for _, tc := range []struct{ reason, hint string }{
		{"branch_conflict", "충돌"},
		{"remote_refs_inconsistent", "조회 지연"},
		{"mergeability_unconfirmed", "병합 가능"},
		{"pinned_sha_drift", "고정"},
		{"case_or_release_changed", "다시 조회"},
		{"case_link_changed", "다시 조회"},
		{"remote_revision_changed", "후보 SHA"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			w := httptest.NewRecorder()
			writePRResyncError(w, &app.PRResyncError{Reason: tc.reason})
			var body map[string]string
			if w.Code != http.StatusConflict || json.Unmarshal(w.Body.Bytes(), &body) != nil || body["reason"] != tc.reason || !strings.Contains(body["error"], tc.hint) {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
	w := httptest.NewRecorder()
	writePRResyncError(w, errors.New("private ledger path"))
	if strings.Contains(w.Body.String(), "private") || !strings.Contains(w.Body.String(), "resync_unavailable") {
		t.Fatal(w.Body.String())
	}
	w = httptest.NewRecorder()
	writePRResyncError(w, app.ErrCapabilityDenied)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "capability_denied") {
		t.Fatal(w.Code, w.Body.String())
	}
}
