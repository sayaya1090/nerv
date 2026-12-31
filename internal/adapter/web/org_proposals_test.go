package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestOrgOptimizationHTTP_InboxIntegrationAndRBAC(t *testing.T) {
	t.Parallel()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(st, declass.New()).
		WithRepos(map[string]string{"nerv": t.TempDir()}).
		WithEndpoints([]zone.EndpointProfile{{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}})

	srv, err := NewServer(svc, st, Config{
		SessionToken: "sec-tok",
		OpenToken:    "open-tok",
		StaticRoot:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	doReq := func(method, target, tok, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, bytes.NewBufferString(body))
		req.Host = "127.0.0.1:18180"
		req.Header.Set("X-Nerv-Token", tok)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// 1. Open viewer cannot query secure org-optimization proposals
	if rec := doReq(http.MethodGet, "/api/org-optimization/proposals?zone=secure", "open-tok", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("open viewer on secure proposals: got %d, want 403", rec.Code)
	}

	// 2. Diagnosis requires a granted workspace even for a secure manager
	recDiag := doReq(http.MethodPost, "/api/org-optimization/diagnose?zone=secure", "sec-tok", `{"zone":"secure"}`)
	if recDiag.Code != http.StatusForbidden {
		t.Fatalf("diagnose: got %d (%s)", recDiag.Code, recDiag.Body.String())
	}

	// 3. Create proposal -> appears in GET /api/inbox under org_proposals
	createBody, _ := json.Marshal(app.CreateOrgProposalRequest{
		Scope:      app.OrgProposalScope{NodeID: "node-1", Zone: zone.Secure},
		SnapshotID: "snap_test",
		ActionKind: app.OrgActionProvisionSeat,
		Title:      "IDE Integration",
		Rationale:  "Isolated recurring IDE changes",
		ProposedConfig: app.OrgSeatChangeConfig{
			SeatID: "ide-integration", ArchetypeID: string(archetype.CodeReadWrite), Zone: zone.Secure, RepoID: "nerv", EndpointProfile: "local",
		},
	})
	recCreate := doReq(http.MethodPost, "/api/org-optimization/proposals?zone=secure", "sec-tok", string(createBody))
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("create proposal: got %d (%s)", recCreate.Code, recCreate.Body.String())
	}
	var prop app.OrgProposal
	if err := json.Unmarshal(recCreate.Body.Bytes(), &prop); err != nil {
		t.Fatalf("decode created proposal: %v", err)
	}

	recInbox := doReq(http.MethodGet, "/api/inbox?zone=secure", "sec-tok", "")
	if recInbox.Code != http.StatusOK {
		t.Fatalf("inbox: got %d (%s)", recInbox.Code, recInbox.Body.String())
	}
	var inboxResp struct {
		OrgProposals []app.OrgProposal `json:"org_proposals"`
	}
	if err := json.Unmarshal(recInbox.Body.Bytes(), &inboxResp); err != nil {
		t.Fatalf("decode inbox: %v", err)
	}
	if len(inboxResp.OrgProposals) != 1 || inboxResp.OrgProposals[0].ProposalID != prop.ProposalID {
		t.Fatalf("expected 1 org_proposal in /api/inbox, got %+v", inboxResp.OrgProposals)
	}

	// 4. Open token cannot approve proposal (RBAC)
	approveBody, _ := json.Marshal(map[string]any{
		"zone": "secure", "action": "approve",
		"expected_version": prop.Version, "expected_config_hash": prop.ConfigHash, "target_node": prop.TargetNode,
	})
	if rec := doReq(http.MethodPost, "/api/org-optimization/proposals/"+prop.ProposalID+"/decide", "open-tok", string(approveBody)); rec.Code != http.StatusForbidden {
		t.Fatalf("open token approve: got %d, want 403", rec.Code)
	}

	// 5. Stale version approval returns 409 Conflict
	staleBody, _ := json.Marshal(map[string]any{
		"zone": "secure", "action": "approve",
		"expected_version": 999, "expected_config_hash": prop.ConfigHash, "target_node": prop.TargetNode,
	})
	if rec := doReq(http.MethodPost, "/api/org-optimization/proposals/"+prop.ProposalID+"/decide", "sec-tok", string(staleBody)); rec.Code != http.StatusConflict {
		t.Fatalf("stale approval: got %d, want 409", rec.Code)
	}

	// 6. Node admin valid bound approval returns 200 OK
	if rec := doReq(http.MethodPost, "/api/org-optimization/proposals/"+prop.ProposalID+"/decide", "sec-tok", string(approveBody)); rec.Code != http.StatusOK {
		t.Fatalf("node admin approve: got %d (%s)", rec.Code, rec.Body.String())
	}
}
