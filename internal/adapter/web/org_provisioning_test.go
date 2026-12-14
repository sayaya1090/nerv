package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestOrgProvisionHTTP_LedgerBackedRBACRemoteGuardAndTOMLPersistence(t *testing.T) {
	ctx := context.Background()
	stateDir := t.TempDir()
	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	repoDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repoDir, "internal", "ide"), 0o755); err != nil {
		t.Fatalf("mkdir start_dir: %v", err)
	}
	cfgPath := filepath.Join(t.TempDir(), "nerv.toml")
	if err := config.SaveAtomic(cfgPath, &config.Config{
		Workspaces: map[string]workspace.Workspace{
			"ws-nerv": {ID: "ws-nerv", Repositories: []string{"nerv"}, Seats: []string{"existing-seat"}},
		},
	}); err != nil {
		t.Fatalf("SaveAtomic initial nerv.toml: %v", err)
	}

	svc := app.NewService(st, declass.New()).
		WithRepos(map[string]string{"nerv": repoDir}).
		WithEndpoints([]zone.EndpointProfile{{Name: "local", Zone: zone.Secure, ApprovedForSecure: true, Harnesses: []string{"codex"}}}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-nerv": {ID: "ws-nerv", Repositories: []string{"nerv"}, Seats: []string{"existing-seat"}},
	})

	srv, err := NewServer(svc, st, Config{
		SessionToken: "sec-tok",
		OpenToken:    "open-tok",
		StaticRoot:   t.TempDir(),
		ConfigPath:   cfgPath,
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

	localHost, _ := os.Hostname()
	if localHost == "" {
		localHost = "local"
	}

	// Create and approve a local proposal in global.jsonl.
	localProp, err := svc.CreateOrReviseOrgProposal(ctx, app.CreateOrgProposalRequest{
		Scope:      app.OrgProposalScope{NodeID: localHost, Zone: zone.Secure, WorkspaceID: "ws-nerv", RepoIDs: []string{"nerv"}},
		ActionKind: app.OrgActionProvisionSeat,
		Title:      "Create IDE seat",
		TargetNode: localHost,
		ProposedConfig: app.OrgSeatChangeConfig{
			SeatID:          "ide-http-seat",
			ArchetypeID:     string(archetype.BackendDev),
			Zone:            zone.Secure,
			RepoID:          "nerv",
			AreaKey:         "internal/ide",
			StartDir:        "internal/ide",
			Delegate:        "codex",
			EndpointProfile: "local",
			WorkspaceIDs:    []string{"ws-nerv"},
			Responsibility:  "IDE integration",
		},
		CreatedBy: "admin",
	})
	if err != nil {
		t.Fatalf("create local proposal: %v", err)
	}

	// Unapproved proposal must be rejected (409).
	triggerBody := `{"zone":"secure","approved_version":1}`
	if rec := doReq(http.MethodPost, "/api/org-optimization/proposals/"+localProp.ProposalID+"/provision", "sec-tok", triggerBody); rec.Code != http.StatusConflict {
		t.Fatalf("unapproved provision: got %d, want 409 (%s)", rec.Code, rec.Body.String())
	}

	if _, err := svc.DecideOrgProposal(ctx, app.DecideOrgProposalRequest{
		Zone: zone.Secure, ProposalID: localProp.ProposalID, Action: "approve",
		ExpectedVersion: localProp.Version, ExpectedConfigHash: localProp.ConfigHash, TargetNode: localHost, Actor: "admin",
	}); err != nil {
		t.Fatalf("approve local proposal: %v", err)
	}

	// Create and approve a remote-node proposal in global.jsonl.
	remoteProp, err := svc.CreateOrReviseOrgProposal(ctx, app.CreateOrgProposalRequest{
		Scope:      app.OrgProposalScope{NodeID: "remote-node", Zone: zone.Secure, WorkspaceID: "ws-nerv", RepoIDs: []string{"nerv"}},
		ActionKind: app.OrgActionProvisionSeat,
		Title:      "Remote seat",
		TargetNode: "remote-node",
		ProposedConfig: app.OrgSeatChangeConfig{
			SeatID:          "ide-remote",
			ArchetypeID:     string(archetype.BackendDev),
			Zone:            zone.Secure,
			RepoID:          "nerv",
			Delegate:        "codex",
			EndpointProfile: "local",
			WorkspaceIDs:    []string{"ws-nerv"},
			Responsibility:  "IDE",
		},
		CreatedBy: "admin",
	})
	if err != nil {
		t.Fatalf("create remote proposal: %v", err)
	}
	if _, err := svc.DecideOrgProposal(ctx, app.DecideOrgProposalRequest{
		Zone: zone.Secure, ProposalID: remoteProp.ProposalID, Action: "approve",
		ExpectedVersion: remoteProp.Version, ExpectedConfigHash: remoteProp.ConfigHash, TargetNode: "remote-node", Actor: "admin",
	}); err != nil {
		t.Fatalf("approve remote proposal: %v", err)
	}

	// 1. Non-node-admin cannot execute provisioning (403)
	if rec := doReq(http.MethodPost, "/api/org-optimization/proposals/"+localProp.ProposalID+"/provision", "open-tok", triggerBody); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin provision: got %d, want 403", rec.Code)
	}

	// 2. Remote target node denied (403), even if client tries to spoof local_node_id in JSON.
	spoofRemoteBody := `{"zone":"secure","approved_version":1,"local_node_id":"remote-node"}`
	if rec := doReq(http.MethodPost, "/api/org-optimization/proposals/"+remoteProp.ProposalID+"/provision", "sec-tok", spoofRemoteBody); rec.Code != http.StatusForbidden {
		t.Fatalf("remote node provision: got %d, want 403 (%s)", rec.Code, rec.Body.String())
	}

	// 3. Node admin local provision succeeds (200) strictly from ledger, persists workspace seat to nerv.toml,
	//    and appears in GET /api/org-optimization/provisions.
	recOK := doReq(http.MethodPost, "/api/org-optimization/proposals/"+localProp.ProposalID+"/provision", "sec-tok", triggerBody)
	if recOK.Code != http.StatusOK {
		t.Fatalf("local provision: got %d (%s)", recOK.Code, recOK.Body.String())
	}
	reloadedCfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("reload nerv.toml: %v", err)
	}
	if !slices.Contains(reloadedCfg.Workspaces["ws-nerv"].Seats, "ide-http-seat") {
		t.Fatalf("expected ide-http-seat to be persisted in nerv.toml ws-nerv.seats, got %v", reloadedCfg.Workspaces["ws-nerv"].Seats)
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
	if listResp.Provisions[0].RepoID != "nerv" || listResp.Provisions[0].AreaKey != "internal/ide" {
		t.Fatalf("expected completed provision to carry repo_id=nerv area_key=internal/ide, got %+v", listResp.Provisions[0])
	}
}
