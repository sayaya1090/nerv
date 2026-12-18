package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestWebReleaseDecisions_CaseLessWorkspaceScopedFlow(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(st, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-a": {ID: "ws-a", Name: "Workspace A"},
		"ws-b": {ID: "ws-b", Name: "Workspace B"},
	})

	sha := "dddddddddddddddddddddddddddddddddddddddd"
	rel := delivery.Release{
		ReleaseID:   "REL-WS-A",
		Version:     "v2.0.0",
		Title:       "Case-less workspace release",
		WorkspaceID: "ws-a",
		Zone:        zone.Secure,
		State:       delivery.ReleaseTesting,
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "qa", Title: "QA", Status: delivery.MilestonePassed, VerifiedSHA: sha},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvProduction,
			CandidateSHA: sha,
		},
	}
	rawRel, _ := json.Marshal(rel)
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "test"},
		Data:  rawRel,
	}); err != nil {
		t.Fatalf("AppendGlobal: %v", err)
	}

	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr-tok"})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	doReq := func(method, path, ws, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		if ws != "" {
			req.Header.Set("X-Nerv-Workspace", ws)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// 1. Request deploy approval without case_id from ws-a succeeds; ws-b gets 404.
	if rec := doReq(http.MethodPost, "/api/releases/REL-WS-A/request-deploy", "ws-b", `{"candidate_sha":"`+sha+`"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-workspace request-deploy, got %d (%s)", rec.Code, rec.Body.String())
	}
	reqDepRec := doReq(http.MethodPost, "/api/releases/REL-WS-A/request-deploy", "ws-a", `{"candidate_sha":"`+sha+`"}`)
	if reqDepRec.Code != http.StatusOK {
		t.Fatalf("request-deploy without case_id: expected 200, got %d (%s)", reqDepRec.Code, reqDepRec.Body.String())
	}
	var reqDepResp struct {
		DecisionID string `json:"decision_id"`
	}
	_ = json.Unmarshal(reqDepRec.Body.Bytes(), &reqDepResp)
	if reqDepResp.DecisionID == "" {
		t.Fatalf("expected decision_id in response, got %s", reqDepRec.Body.String())
	}

	// 2. Request milestone waive without case_id also succeeds.
	waiveRec := doReq(http.MethodPost, "/api/releases/REL-WS-A/request-waive", "ws-a", `{"milestone_id":"qa","reason":"urgent"}`)
	if waiveRec.Code != http.StatusOK {
		t.Fatalf("request-waive without case_id: expected 200, got %d (%s)", waiveRec.Code, waiveRec.Body.String())
	}

	// 3. /api/inbox exposes deploy_approve card in ws-a and hides it in ws-b.
	inboxARec := doReq(http.MethodGet, "/api/inbox?zone=secure", "ws-a", "")
	if inboxARec.Code != http.StatusOK {
		t.Fatalf("GET /api/inbox (ws-a): %d %s", inboxARec.Code, inboxARec.Body.String())
	}
	var inboxA struct {
		SnapshotToken string `json:"snapshot_token"`
		Items         []struct {
			DecisionID string `json:"decision_id"`
			CaseID     string `json:"case_id"`
			RefID      string `json:"ref_id"`
		} `json:"items"`
	}
	_ = json.Unmarshal(inboxARec.Body.Bytes(), &inboxA)
	foundA := false
	for _, it := range inboxA.Items {
		if it.DecisionID == reqDepResp.DecisionID {
			foundA = true
			if it.CaseID != "" || it.RefID != "REL-WS-A" {
				t.Fatalf("expected case_id=\"\", ref_id=REL-WS-A, got %+v", it)
			}
		}
	}
	if !foundA {
		t.Fatalf("expected %s in ws-a inbox, got %+v", reqDepResp.DecisionID, inboxA.Items)
	}

	inboxBRec := doReq(http.MethodGet, "/api/inbox?zone=secure", "ws-b", "")
	if strings.Contains(inboxBRec.Body.String(), reqDepResp.DecisionID) {
		t.Fatalf("ws-b inbox must not see ws-a release decision %s", reqDepResp.DecisionID)
	}

	// 4. ws-b cannot inspect evidence (403); ws-a inspects and resolves without case_id.
	if rec := doReq(http.MethodPost, "/api/decisions/evidence", "ws-b", `{"case_id":"","decision_id":"`+reqDepResp.DecisionID+`"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for ws-b evidence inspect, got %d (%s)", rec.Code, rec.Body.String())
	}
	evRec := doReq(http.MethodPost, "/api/decisions/evidence", "ws-a", `{"case_id":"","decision_id":"`+reqDepResp.DecisionID+`"}`)
	if evRec.Code != http.StatusOK {
		t.Fatalf("evidence inspect (ws-a): expected 200, got %d (%s)", evRec.Code, evRec.Body.String())
	}
	var evResp struct {
		EvidenceToken string `json:"evidence_token"`
	}
	_ = json.Unmarshal(evRec.Body.Bytes(), &evResp)
	resRec := doReq(http.MethodPost, "/api/decisions/resolve", "ws-a", `{"case_id":"","decision_id":"`+reqDepResp.DecisionID+`","option":"approve_deploy","snapshot_token":"`+inboxA.SnapshotToken+`","evidence_token":"`+evResp.EvidenceToken+`"}`)
	if resRec.Code != http.StatusOK {
		t.Fatalf("resolve deploy_approve without case_id: expected 200, got %d (%s)", resRec.Code, resRec.Body.String())
	}
}
