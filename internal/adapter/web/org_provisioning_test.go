package web

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/sayaya1090/nerv/internal/adapter/workdir"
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
	t.Parallel()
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

	svc := app.NewService(st, declass.New()).WithWorkdirFS(workdir.Local{}).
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

	// 4. Approving a provision_seat proposal via POST /api/org-optimization/proposals/{id}/decide
	//    MUST automatically execute provisioning and create the seat immediately.
	autoProp, err := svc.CreateOrReviseOrgProposal(ctx, app.CreateOrgProposalRequest{
		Scope:      app.OrgProposalScope{NodeID: localHost, Zone: zone.Secure, WorkspaceID: "ws-nerv", RepoIDs: []string{"nerv"}},
		ActionKind: app.OrgActionProvisionSeat,
		Title:      "Auto-provision on approve",
		TargetNode: localHost,
		ProposedConfig: app.OrgSeatChangeConfig{
			SeatID:          "ide-auto-approved",
			ArchetypeID:     string(archetype.BackendDev),
			Zone:            zone.Secure,
			RepoID:          "nerv",
			AreaKey:         "internal/ide",
			StartDir:        "internal/ide",
			Delegate:        "codex",
			EndpointProfile: "local",
			WorkspaceIDs:    []string{"ws-nerv"},
			Responsibility:  "Auto IDE",
		},
		CreatedBy: "admin",
	})
	if err != nil {
		t.Fatalf("create autoProp: %v", err)
	}
	decideBody, _ := json.Marshal(map[string]any{
		"zone":                 "secure",
		"action":               "approve",
		"expected_version":     autoProp.Version,
		"expected_config_hash": autoProp.ConfigHash,
		"target_node":          localHost,
	})
	recDecide := doReq(http.MethodPost, "/api/org-optimization/proposals/"+autoProp.ProposalID+"/decide", "sec-tok", string(decideBody))
	if recDecide.Code != http.StatusOK {
		t.Fatalf("decide approve: got %d (%s)", recDecide.Code, recDecide.Body.String())
	}
	var decideResp struct {
		State          string                  `json:"state"`
		Provision      *app.OrgProvisionRecord `json:"provision"`
		ProvisionError string                  `json:"provision_error"`
	}
	if err := json.Unmarshal(recDecide.Body.Bytes(), &decideResp); err != nil {
		t.Fatalf("unmarshal decide response: %v", err)
	}
	if decideResp.State != app.OrgProposalStateApproved || decideResp.Provision == nil || decideResp.Provision.State != app.OrgProvisionStateCompleted || decideResp.ProvisionError != "" {
		t.Fatalf("expected approve to auto-complete provisioning, got %+v", decideResp)
	}
	seatsAfter, err := svc.ListSeats(ctx, zone.Secure)
	if err != nil {
		t.Fatalf("ListSeats: %v", err)
	}
	if _, ok := seatsAfter["ide-auto-approved"]; !ok {
		t.Fatalf("expected ide-auto-approved seat to exist immediately after /decide(approve)")
	}
}

func TestOrgProvisionHTTP_WorkspaceIsolationMinimalInboxDTOAndWorkspaceRetryRoute(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(st, declass.New()).WithWorkdirFS(workdir.Local{}).
		WithEndpoints([]zone.EndpointProfile{{Name: "local", Zone: zone.Secure, ApprovedForSecure: true, Harnesses: []string{"codex"}}}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-a": {ID: "ws-a", Seats: []string{"seat-a"}},
		"ws-b": {ID: "ws-b", Seats: []string{"seat-b"}},
	})
	srv, err := NewServer(svc, st, Config{
		SessionToken: "sec-tok",
		OpenToken:    "open-tok",
		StaticRoot:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	localHost, _ := os.Hostname()
	if localHost == "" {
		localHost = "local"
	}

	// Create and approve proposals in ws-a and ws-b.
	propA, err := svc.CreateOrReviseOrgProposal(ctx, app.CreateOrgProposalRequest{
		Scope:      app.OrgProposalScope{NodeID: localHost, Zone: zone.Secure, WorkspaceID: "ws-a"},
		ActionKind: app.OrgActionProvisionSeat,
		Title:      "Seat A",
		TargetNode: localHost,
		ProposedConfig: app.OrgSeatChangeConfig{
			SeatID: "ws-a-new-seat", ArchetypeID: string(archetype.BackendDev), Zone: zone.Secure,
			Delegate: "codex", EndpointProfile: "local", WorkspaceIDs: []string{"ws-a"},
			Responsibility: "WS-A secret duty", Instructions: "SECRET_INSTRUCTIONS_A",
		},
	})
	if err != nil {
		t.Fatalf("create propA: %v", err)
	}
	if _, err := svc.DecideOrgProposal(ctx, app.DecideOrgProposalRequest{
		Zone: zone.Secure, ProposalID: propA.ProposalID, Action: "approve",
		ExpectedVersion: propA.Version, ExpectedConfigHash: propA.ConfigHash, TargetNode: localHost, Actor: "admin",
	}); err != nil {
		t.Fatalf("approve propA: %v", err)
	}

	propB, err := svc.CreateOrReviseOrgProposal(ctx, app.CreateOrgProposalRequest{
		Scope:      app.OrgProposalScope{NodeID: localHost, Zone: zone.Secure, WorkspaceID: "ws-b"},
		ActionKind: app.OrgActionProvisionSeat,
		Title:      "Seat B",
		TargetNode: localHost,
		ProposedConfig: app.OrgSeatChangeConfig{
			SeatID: "ws-b-new-seat", ArchetypeID: string(archetype.BackendDev), Zone: zone.Secure,
			Delegate: "codex", EndpointProfile: "local", WorkspaceIDs: []string{"ws-b"},
			Responsibility: "WS-B secret duty", Instructions: "SECRET_INSTRUCTIONS_B",
		},
	})
	if err != nil {
		t.Fatalf("create propB: %v", err)
	}
	if _, err := svc.DecideOrgProposal(ctx, app.DecideOrgProposalRequest{
		Zone: zone.Secure, ProposalID: propB.ProposalID, Action: "approve",
		ExpectedVersion: propB.Version, ExpectedConfigHash: propB.ConfigHash, TargetNode: localHost, Actor: "admin",
	}); err != nil {
		t.Fatalf("approve propB: %v", err)
	}

	// Simulate failed/incomplete provisions in both ws-a and ws-b.
	_, _ = svc.ExecuteApprovedOrgProposal(ctx, zone.Secure, propA.ProposalID, propA.Version, "admin", app.OrgProvisionHooks{
		AfterStepHook: func(step string) error {
			if step == app.OrgProvisionStepPreflight {
				return os.ErrDeadlineExceeded
			}
			return nil
		},
	})
	_, _ = svc.ExecuteApprovedOrgProposal(ctx, zone.Secure, propB.ProposalID, propB.Version, "admin", app.OrgProvisionHooks{
		AfterStepHook: func(step string) error {
			if step == app.OrgProvisionStepPreflight {
				return os.ErrDeadlineExceeded
			}
			return nil
		},
	})

	doWSReq := func(method, target, wsID, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, bytes.NewBufferString(body))
		req.Host = "127.0.0.1:18180"
		req.Header.Set("X-Nerv-Token", "sec-tok")
		if wsID != "" {
			req.Header.Set("X-Nerv-Workspace", wsID)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// 1. P1-1: /api/inbox scoped to ws-a MUST ONLY return ws-a's incomplete provision and MUST NOT leak ApprovedSnapshot or ws-b.
	recInboxA := doWSReq(http.MethodGet, "/api/inbox?zone=secure", "ws-a", "")
	if recInboxA.Code != http.StatusOK {
		t.Fatalf("inbox ws-a: got %d (%s)", recInboxA.Code, recInboxA.Body.String())
	}
	inboxBody := recInboxA.Body.String()
	if bytes.Contains([]byte(inboxBody), []byte("ws-b-new-seat")) {
		t.Fatalf("ws-a inbox leaked ws-b provision: %s", inboxBody)
	}
	if bytes.Contains([]byte(inboxBody), []byte("approved_snapshot")) || bytes.Contains([]byte(inboxBody), []byte("SECRET_INSTRUCTIONS_A")) {
		t.Fatalf("inbox org_provisions leaked ApprovedSnapshot/instructions: %s", inboxBody)
	}
	if !bytes.Contains([]byte(inboxBody), []byte("ws-a-new-seat")) {
		t.Fatalf("ws-a inbox missing ws-a incomplete provision: %s", inboxBody)
	}

	// 2. P1-2: Workspace-scoped POST /api/org-optimization/proposals/{id}/provision MUST NOT 403 for ws-a admin retrying ws-a,
	//    and MUST 403 if ws-a tries to retry ws-b's proposal.
	retryBody := `{"zone":"secure","approved_version":1}`
	recCrossWS := doWSReq(http.MethodPost, "/api/org-optimization/proposals/"+propB.ProposalID+"/provision", "ws-a", retryBody)
	if recCrossWS.Code != http.StatusForbidden {
		t.Fatalf("cross-workspace provision retry: got %d, want 403 (%s)", recCrossWS.Code, recCrossWS.Body.String())
	}
	recRetryA := doWSReq(http.MethodPost, "/api/org-optimization/proposals/"+propA.ProposalID+"/provision", "ws-a", retryBody)
	if recRetryA.Code != http.StatusOK {
		t.Fatalf("ws-a provision retry via workspace router: got %d, want 200 (%s)", recRetryA.Code, recRetryA.Body.String())
	}
	// Workspace-scoped GET /api/org-optimization/provisions MUST only return ws-a.
	recListA := doWSReq(http.MethodGet, "/api/org-optimization/provisions?zone=secure", "ws-a", "")
	if recListA.Code != http.StatusOK || bytes.Contains(recListA.Body.Bytes(), []byte("ws-b-new-seat")) {
		t.Fatalf("ws-a list provisions leaked ws-b or failed: %d %s", recListA.Code, recListA.Body.String())
	}
}
