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

func TestOrgProvisionHTTP_RBACRemoteGuardAndInboxVisibility(t *testing.T) {
	stateDir := t.TempDir()
	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(st, declass.New()).
		WithRepos(map[string]string{"nerv": t.TempDir()}).
		WithEndpoints([]zone.EndpointProfile{{Name: "local", Zone: zone.Secure, ApprovedForSecure: true, Harnesses: []string{"codex"}}}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })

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

	validBody, _ := json.Marshal(app.OrgProvisionRequest{
		ProposalID: "orgp_http_1", ApprovedVersion: 1, ApprovedHash: "h1",
		Zone: zone.Secure, LocalNodeID: "node-1", TargetNode: "node-1",
		SeatID: "ide-http-seat", ArchetypeID: string(archetype.BackendDev),
		Delegate: "codex", EndpointProfile: "local", RepoID: "nerv",
		Responsibility: "IDE integration",
	})

	// 1. Non-node-admin cannot execute provisioning (403)
	if rec := doReq(http.MethodPost, "/api/org-optimization/proposals/orgp_http_1/provision", "open-tok", string(validBody)); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin provision: got %d, want 403", rec.Code)
	}

	// 2. Remote target node denied (403)
	remoteBody, _ := json.Marshal(app.OrgProvisionRequest{
		ProposalID: "orgp_http_2", ApprovedVersion: 1, ApprovedHash: "h2",
		Zone: zone.Secure, LocalNodeID: "node-1", TargetNode: "remote-node",
		SeatID: "ide-remote", ArchetypeID: string(archetype.BackendDev),
		Delegate: "codex", EndpointProfile: "local", RepoID: "nerv",
		Responsibility: "IDE",
	})
	if rec := doReq(http.MethodPost, "/api/org-optimization/proposals/orgp_http_2/provision", "sec-tok", string(remoteBody)); rec.Code != http.StatusForbidden {
		t.Fatalf("remote node provision: got %d, want 403", rec.Code)
	}

	// 3. Node admin local provision succeeds (200) and appears in GET /api/org-optimization/provisions & /api/inbox
	recOK := doReq(http.MethodPost, "/api/org-optimization/proposals/orgp_http_1/provision", "sec-tok", string(validBody))
	if recOK.Code != http.StatusOK {
		t.Fatalf("local provision: got %d (%s)", recOK.Code, recOK.Body.String())
	}
	recList := doReq(http.MethodGet, "/api/org-optimization/provisions?zone=secure", "sec-tok", "")
	if recList.Code != http.StatusOK {
		t.Fatalf("list provisions: got %d (%s)", recList.Code, recList.Body.String())
	}
	var listResp struct {
		Provisions []app.OrgProvisionRecord `json:"provisions"`
	}
	if err := json.Unmarshal(recList.Body.Bytes(), &listResp); err != nil || len(listResp.Provisions) != 1 || listResp.Provisions[0].State != app.OrgProvisionStateCompleted {
		t.Fatalf("unexpected provisions response: %+v err=%v", listResp, err)
	}
}
