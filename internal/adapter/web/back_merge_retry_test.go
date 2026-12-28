package web

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
)

func TestBackMergeRetryAuthorization(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil).WithDeploymentTier("hybrid-zones")
	s, err := NewServer(svc, st, Config{SessionToken: "manager", OpenToken: "viewer", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, tc := range []struct {
		token string
		want  int
	}{{"viewer", 403}, {"manager", 409}} {
		req := httptest.NewRequest("POST", "/api/releases/REL-ACTOR/back-merge/retry", strings.NewReader(`{"attempt":0,"intent":"stale","candidate_sha":"stale"}`))
		req.Host = "localhost"
		req.Header.Set("X-Nerv-Token", tc.token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatalf("%d: %s", w.Code, w.Body.String())
		}
	}
}
