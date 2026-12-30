package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func inlineSnapshot(t *testing.T, srv *Server, caseID, decisionID string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/cases/"+caseID+"?zone=secure", nil)
	req.Header.Set("X-Nerv-Token", srv.Token())
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	var detail struct {
		Cases []struct {
			Snapshots map[string]string                `json:"decision_snapshots"`
			Decisions map[string]caseflow.DecisionItem `json:"decisions"`
		} `json:"cases"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &detail) != nil || len(detail.Cases) != 1 {
		t.Fatalf("case detail: %d %s", w.Code, w.Body.String())
	}
	row := detail.Cases[0]
	if row.Decisions[decisionID].DecisionID != decisionID || row.Snapshots[decisionID] == "" {
		t.Fatalf("missing inline decision or snapshot: %s", w.Body.String())
	}
	return row.Snapshots[decisionID]
}

func TestInlineProtectedPathsQueueShift(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())
	srv, err := NewServer(svc, st, Config{SessionToken: "mgr-tok", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ask := func(id string) caseflow.DecisionItem {
		if _, err := svc.OpenCase(ctx, id, "workflow", zone.Secure, 15, 1); err != nil {
			t.Fatal(err)
		}
		d, err := svc.RequestProtectedPathsApproval(ctx, id, "workflow")
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := ask("CASE-FIRST")
	resolve := func(snapshot string, want int) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"case_id": d.CaseID, "decision_id": d.DecisionID, "option": "reject_protected_paths", "snapshot_token": snapshot})
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/decisions/resolve", strings.NewReader(string(body)))
		req.Header.Set("X-Nerv-Token", srv.Token())
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("want %d, got %d %s", want, w.Code, w.Body.String())
		}
	}
	first := inlineSnapshot(t, srv, d.CaseID, d.DecisionID)
	resolve("", 400)
	resolve("expired", 409)
	other := ask("CASE-SECOND")
	resolve(first, 409)
	next := inlineSnapshot(t, srv, d.CaseID, d.DecisionID)
	if next == first {
		t.Fatal("case snapshot did not track queue change")
	}
	resolve(next, 200)
	c, err := svc.LoadCase(ctx, d.CaseID)
	if err != nil || c.ProtectedPathsAllowed() || c.Decisions[d.DecisionID].SelectedOption != "reject_protected_paths" {
		t.Fatalf("rejection failed: %v", err)
	}
	inlineSnapshot(t, srv, other.CaseID, other.DecisionID)
}
