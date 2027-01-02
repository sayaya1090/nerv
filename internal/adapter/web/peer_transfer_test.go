package web

import (
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPeerTransferAccess(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil).WithDeploymentTier("hybrid-zones")
	srv, err := NewServer(svc, st, Config{SessionToken: "manager-token", OpenToken: "open-token", StaticRoot: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	c, err := svc.OpenCase(t.Context(), "CASE-TRANSFER", "transfer", zone.Secure, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"", "open-token", "manager-token"} {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8570/api/cases/"+c.ID+"/peer-transfer", strings.NewReader(`{"peer_id":"peer-missing"}`))
		req.Header.Set("X-Nerv-Token", token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if token == "manager-token" && w.Code != 409 || token != "manager-token" && w.Code != 403 && w.Code != 401 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}
