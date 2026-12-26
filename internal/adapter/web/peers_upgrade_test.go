package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/a2a"
)

func TestPeerUpgradeHTTP_ConfigurableFeedManualCheckTriggerApproveAndCleanup(t *testing.T) {
	t.Parallel()
	var officialDownloads atomic.Int32
	payload := []byte("nerv-v2.1.0-mirror-artifact")
	sum := sha256.Sum256(payload)
	validSHA := hex.EncodeToString(sum[:])

	var mirror *httptest.Server
	mirror = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mirror/releases":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"releases": []nodecatalog.ReleaseEntry{
					{Version: "v2.1.0", DownloadURL: mirror.URL + "/mirror/nerv-v2.1.0", SHA256: validSHA, Notes: "Mirror release"},
				},
			})
		case "/mirror/nerv-v2.1.0":
			officialDownloads.Add(1)
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mirror.Close)

	stateDir := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "nerv.toml")
	if err := os.WriteFile(cfgPath, []byte("deployment_tier = \"hybrid-zones\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	srv, err := NewServer(svc, st, Config{
		SessionToken: "mgr-tok",
		OpenToken:    "open-tok",
		ConfigPath:   cfgPath,
		StateDir:     stateDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	srv.peerPairClient = mirror.Client()

	doReq := func(method, path, tok string, body any) *httptest.ResponseRecorder {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, "http://127.0.0.1"+path, rdr)
		req.Header.Set("Origin", "http://127.0.0.1")
		req.Header.Set("X-Nerv-Token", tok)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// 1. Update release_feed_url to custom mirror and verify persistence in nerv.toml.
	cfgW := doReq(http.MethodPut, "/api/peers/upgrade/config", "mgr-tok", map[string]any{
		"release_feed_url": mirror.URL + "/mirror/releases",
	})
	if cfgW.Code != http.StatusOK {
		t.Fatalf("PUT /api/peers/upgrade/config failed: %d (%s)", cfgW.Code, cfgW.Body.String())
	}
	loadedCfg, err := config.Load(cfgPath)
	if err != nil || loadedCfg.Upgrade.ReleaseFeedURL != mirror.URL+"/mirror/releases" {
		t.Fatalf("expected persisted release_feed_url in nerv.toml, got %+v err=%v", loadedCfg, err)
	}

	// 2. Manual check against custom mirror feed reports update_available=true & latest_verified=v2.1.0.
	chkW := doReq(http.MethodPost, "/api/peers/upgrade/check", "mgr-tok", map[string]any{})
	if chkW.Code != http.StatusOK {
		t.Fatalf("POST /api/peers/upgrade/check failed: %d (%s)", chkW.Code, chkW.Body.String())
	}
	var chkResp struct {
		LatestVerified  string `json:"latest_verified"`
		UpdateAvailable bool   `json:"update_available"`
	}
	if err := json.Unmarshal(chkW.Body.Bytes(), &chkResp); err != nil {
		t.Fatal(err)
	}
	if !chkResp.UpdateAvailable || chkResp.LatestVerified != "v2.1.0" {
		t.Fatalf("unexpected check response: %+v", chkResp)
	}

	// 3. Manual trigger -> Approve -> 2 peers download shared staged artifact -> Ack -> staging cleaned up!
	trigW := doReq(http.MethodPost, "/api/peers/upgrade/trigger", "mgr-tok", map[string]any{
		"version":      "v2.1.0",
		"target_peers": []string{"peer-a", "peer-b"},
	})
	if trigW.Code != http.StatusOK {
		t.Fatalf("trigger failed: %d (%s)", trigW.Code, trigW.Body.String())
	}
	var trigResp struct {
		Upgrade nodecatalog.UpgradeManifest `json:"upgrade"`
	}
	_ = json.Unmarshal(trigW.Body.Bytes(), &trigResp)
	uid := trigResp.Upgrade.UpgradeID
	if uid == "" || trigResp.Upgrade.State != nodecatalog.UpgradePendingApproval {
		t.Fatalf("unexpected trigger upgrade: %+v", trigResp.Upgrade)
	}

	appW := doReq(http.MethodPost, "/api/peers/upgrade/"+uid+"/approve", "mgr-tok", map[string]any{})
	if appW.Code != http.StatusOK {
		t.Fatalf("approve failed: %d (%s)", appW.Code, appW.Body.String())
	}

	for _, pid := range []string{"peer-a", "peer-b"} {
		dlW := doReq(http.MethodGet, "/api/peers/upgrade/"+uid+"/artifact?peer_id="+pid, "mgr-tok", nil)
		if dlW.Code != http.StatusOK || !bytes.Equal(dlW.Body.Bytes(), payload) {
			t.Fatalf("peer %s artifact download mismatch: code=%d len=%d", pid, dlW.Code, dlW.Body.Len())
		}
		ackW := doReq(http.MethodPost, "/api/peers/upgrade/"+uid+"/ack", "mgr-tok", map[string]any{"peer_id": pid})
		if ackW.Code != http.StatusOK {
			t.Fatalf("peer %s ack failed: %d (%s)", pid, ackW.Code, ackW.Body.String())
		}
	}

	if officialDownloads.Load() != 1 {
		t.Fatalf("expected mirror binary downloaded ONCE, got %d", officialDownloads.Load())
	}
	stageDir := filepath.Join(stateDir, "staging", "upgrades", uid)
	if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
		t.Fatalf("expected staging dir %s cleaned up after convergence, stat err=%v", stageDir, err)
	}
}

func TestPeersLiveProbe_OnlineNewerAndOfflinePeersParallel(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	caPath, certA, keyA, _, _ := makeWebPeerCerts(t, dir)

	// Online remote peer serving standard A2A Agent Card (/.well-known/agent.json) with newer version v1.3.0
	onlinePeerSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != a2a.AgentCardPath {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"version":         "v1.3.0",
			"protocolVersion": "1.0",
			"metadata": map[string]any{
				"version":          "v1.3.0",
				"commit_sha":       "abc1300",
				"protocol_version": "1.0",
				"release_channel":  "stable",
				"is_dev_build":     false,
			},
		})
	}))
	t.Cleanup(onlinePeerSrv.Close)

	// Closed server URL for offline peer probe
	offlineSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	offlineURL := offlineSrv.URL
	offlineSrv.Close()

	catPath := filepath.Join(dir, "nodes.json")
	rawCat, _ := json.Marshal(map[string]any{
		"id":     "local-node",
		"listen": "127.0.0.1:0",
		"ca":     caPath,
		"cert":   certA,
		"key":    keyA,
		"peers": []map[string]any{
			{"id": "peer-newer", "url": onlinePeerSrv.URL, "zone": "secure", "project": "ws-1", "cert_sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
			{"id": "peer-offline", "url": offlineURL, "zone": "secure", "project": "ws-1", "cert_sha256": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
		},
	})
	if err := os.WriteFile(catPath, rawCat, 0o600); err != nil {
		t.Fatal(err)
	}
	cat, err := nodecatalog.Load(catPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	cat.SetLocalVersionInfo(nodecatalog.NodeVersionInfo{
		Version:         "v1.2.0",
		CommitSHA:       "loc1200",
		ProtocolVersion: "1.0",
		ReleaseChannel:  "stable",
	})

	stateDir := t.TempDir()
	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	srv, err := NewServer(svc, st, Config{
		SessionToken: "mgr-tok",
		OpenToken:    "open-tok",
		StateDir:     stateDir,
		NodeCatalog:  cat,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	srv.peerPairClient = onlinePeerSrv.Client()

	getJSON := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+path, nil)
		req.Header.Set("Origin", "http://127.0.0.1")
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// 1. GET /api/peers returns enriched live status & version_relation
	wPeers := getJSON("/api/peers")
	if wPeers.Code != http.StatusOK {
		t.Fatalf("GET /api/peers failed: %d (%s)", wPeers.Code, wPeers.Body.String())
	}
	var peersResp struct {
		Enabled      bool                        `json:"enabled"`
		LocalVersion nodecatalog.NodeVersionInfo `json:"local_version"`
		Peers        []struct {
			ID              string `json:"id"`
			Status          string `json:"status"`
			CheckedAt       string `json:"checked_at"`
			Error           string `json:"error"`
			Version         string `json:"version"`
			CommitSHA       string `json:"commit_sha"`
			VersionRelation string `json:"version_relation"`
		} `json:"peers"`
	}
	if err := json.Unmarshal(wPeers.Body.Bytes(), &peersResp); err != nil {
		t.Fatal(err)
	}
	if !peersResp.Enabled || peersResp.LocalVersion.Version != "v1.2.0" || len(peersResp.Peers) != 2 {
		t.Fatalf("unexpected /api/peers payload: %+v", peersResp)
	}
	byID := map[string]int{}
	for i, p := range peersResp.Peers {
		byID[p.ID] = i
	}
	onlineP := peersResp.Peers[byID["peer-newer"]]
	if onlineP.Status != "online" || onlineP.Version != "v1.3.0" || onlineP.CommitSHA != "abc1300" || onlineP.VersionRelation != "newer" || onlineP.CheckedAt == "" {
		t.Fatalf("expected peer-newer online with v1.3.0 newer relation, got %+v", onlineP)
	}
	offlineP := peersResp.Peers[byID["peer-offline"]]
	if offlineP.Status != "offline" || offlineP.Error == "" || offlineP.VersionRelation != "unknown" || offlineP.CheckedAt == "" {
		t.Fatalf("expected peer-offline reported safely as offline with error, got %+v", offlineP)
	}

	// 2. GET /api/peers/upgrade also includes parallel live peers snapshot
	wUpg := getJSON("/api/peers/upgrade")
	if wUpg.Code != http.StatusOK {
		t.Fatalf("GET /api/peers/upgrade failed: %d (%s)", wUpg.Code, wUpg.Body.String())
	}
	var upgResp struct {
		LocalVersion nodecatalog.NodeVersionInfo  `json:"local_version"`
		Peers        []nodecatalog.PeerLiveStatus `json:"peers"`
	}
	if err := json.Unmarshal(wUpg.Body.Bytes(), &upgResp); err != nil {
		t.Fatal(err)
	}
	if upgResp.LocalVersion.Version != "v1.2.0" || len(upgResp.Peers) != 2 {
		t.Fatalf("unexpected /api/peers/upgrade live peers: %+v", upgResp)
	}
}

func TestPeerUpgradeHTTP_ApplyLocalAndDeletePeerPrunesStagedSession(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	caPath, certA, keyA, _, _ := makeWebPeerCerts(t, dir)

	oldBin := []byte("nerv-v1.0.0-old")
	newBin := []byte("nerv-v2.2.0-self-upgrade")
	sum := sha256.Sum256(newBin)
	validSHA := hex.EncodeToString(sum[:])

	var mirror *httptest.Server
	mirror = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"releases": []nodecatalog.ReleaseEntry{
					{Version: "v2.2.0", DownloadURL: mirror.URL + "/bin/v2.2.0", SHA256: validSHA},
				},
			})
		case "/bin/v2.2.0":
			_, _ = w.Write(newBin)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mirror.Close)

	catPath := filepath.Join(dir, "nodes.json")
	rawCat, _ := json.Marshal(map[string]any{
		"id":     "local-coord",
		"listen": "127.0.0.1:0",
		"ca":     caPath,
		"cert":   certA,
		"key":    keyA,
		"peers": []map[string]any{
			{"id": "peer-gone", "url": "https://127.0.0.1:19443", "zone": "secure", "project": "ws-1", "cert_sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		},
	})
	if err := os.WriteFile(catPath, rawCat, 0o600); err != nil {
		t.Fatal(err)
	}
	cat, err := nodecatalog.Load(catPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	cat.SetLocalVersionInfo(nodecatalog.NodeVersionInfo{Version: "v1.0.0", ProtocolVersion: "1.0", ReleaseChannel: "stable"})

	stateDir := t.TempDir()
	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	srv, err := NewServer(svc, st, Config{
		SessionToken: "mgr-tok",
		OpenToken:    "open-tok",
		StateDir:     stateDir,
		NodeCatalog:  cat,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	srv.peerPairClient = mirror.Client()

	targetBin := filepath.Join(t.TempDir(), "nerv")
	if err := os.WriteFile(targetBin, oldBin, 0o755); err != nil {
		t.Fatal(err)
	}
	restartCh := make(chan string, 1)
	srv.peerUpgradeApplyOpts = &nodecatalog.PeerApplyOptions{
		StateDir:   stateDir,
		BinaryPath: targetBin,
		RestartFunc: func(_ context.Context, man nodecatalog.UpgradeManifest) error {
			restartCh <- man.Version
			return nil
		},
	}

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, "http://127.0.0.1"+path, rdr)
		req.Header.Set("Origin", "http://127.0.0.1")
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// 1. Trigger + approve while peer-gone is registered (0/1).
	trigW := doReq(http.MethodPost, "/api/peers/upgrade/trigger", map[string]any{
		"version":  "v2.2.0",
		"feed_url": mirror.URL + "/releases",
	})
	if trigW.Code != http.StatusOK {
		t.Fatalf("trigger failed: %d (%s)", trigW.Code, trigW.Body.String())
	}
	var trigResp struct {
		Upgrade nodecatalog.UpgradeManifest `json:"upgrade"`
	}
	_ = json.Unmarshal(trigW.Body.Bytes(), &trigResp)
	uid := trigResp.Upgrade.UpgradeID
	if len(trigResp.Upgrade.TargetPeers) != 1 || trigResp.Upgrade.TargetPeers[0] != "peer-gone" {
		t.Fatalf("expected target_peers=[peer-gone], got %+v", trigResp.Upgrade.TargetPeers)
	}
	if appW := doReq(http.MethodPost, "/api/peers/upgrade/"+uid+"/approve", map[string]any{}); appW.Code != http.StatusOK {
		t.Fatalf("approve failed: %d (%s)", appW.Code, appW.Body.String())
	}

	// 2. Delete peer-gone -> active staged session target_peers must be pruned to 0!
	if delW := doReq(http.MethodDelete, "/api/peers/peer-gone", nil); delW.Code != http.StatusOK {
		t.Fatalf("DELETE /api/peers/peer-gone failed: %d (%s)", delW.Code, delW.Body.String())
	}
	manAfterDel, ok := srv.ensureUpgradeManager().GetUpgrade(uid)
	if !ok || len(manAfterDel.TargetPeers) != 0 {
		t.Fatalf("expected peer-gone pruned from staged upgrade, got %+v", manAfterDel)
	}

	// 3. Apply locally via POST /api/peers/upgrade/{uid}/apply-local -> replaces binary, completes, cleans staging, schedules restart.
	applyW := doReq(http.MethodPost, "/api/peers/upgrade/"+uid+"/apply-local", map[string]any{})
	if applyW.Code != http.StatusOK {
		t.Fatalf("apply-local failed: %d (%s)", applyW.Code, applyW.Body.String())
	}
	var applyResp struct {
		Applied          bool                        `json:"applied"`
		RestartScheduled bool                        `json:"restart_scheduled"`
		Upgrade          nodecatalog.UpgradeManifest `json:"upgrade"`
	}
	if err := json.Unmarshal(applyW.Body.Bytes(), &applyResp); err != nil {
		t.Fatal(err)
	}
	if !applyResp.Applied || !applyResp.RestartScheduled || !applyResp.Upgrade.LocalApplied || applyResp.Upgrade.State != nodecatalog.UpgradeCompleted {
		t.Fatalf("unexpected apply-local response: %+v", applyResp)
	}
	if gotBin, err := os.ReadFile(targetBin); err != nil || string(gotBin) != string(newBin) {
		t.Fatalf("expected replaced binary, got %q (err=%v)", gotBin, err)
	}
	if gotPrev, err := os.ReadFile(targetBin + ".prev"); err != nil || string(gotPrev) != string(oldBin) {
		t.Fatalf("expected .prev backup, got %q (err=%v)", gotPrev, err)
	}
	select {
	case ver := <-restartCh:
		if ver != "v2.2.0" {
			t.Fatalf("unexpected restart version %q", ver)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for async RestartFunc invocation")
	}
	stageDir := filepath.Join(stateDir, "staging", "upgrades", uid)
	if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
		t.Fatalf("expected staging dir cleaned up after apply-local completion")
	}

	// 4. Staged session manual cancel via POST /api/peers/upgrade/{uid2}/cancel cleans up staging.
	trig2 := doReq(http.MethodPost, "/api/peers/upgrade/trigger", map[string]any{
		"version":  "v2.2.0",
		"feed_url": mirror.URL + "/releases",
	})
	var trig2Resp struct {
		Upgrade nodecatalog.UpgradeManifest `json:"upgrade"`
	}
	_ = json.Unmarshal(trig2.Body.Bytes(), &trig2Resp)
	uid2 := trig2Resp.Upgrade.UpgradeID
	if app2 := doReq(http.MethodPost, "/api/peers/upgrade/"+uid2+"/approve", map[string]any{}); app2.Code != http.StatusOK {
		t.Fatalf("approve2 failed: %d", app2.Code)
	}
	if can2 := doReq(http.MethodPost, "/api/peers/upgrade/"+uid2+"/cancel", map[string]any{}); can2.Code != http.StatusOK {
		t.Fatalf("cancel2 failed: %d (%s)", can2.Code, can2.Body.String())
	}
	if _, err := os.Stat(filepath.Join(stateDir, "staging", "upgrades", uid2)); !os.IsNotExist(err) {
		t.Fatalf("expected staging dir cleaned up after cancel")
	}
}

func TestProbeJoinPeerReachability_ValidatesAgentCardPathAndRejects404(t *testing.T) {
	t.Parallel()

	newProbeSrv := func(t *testing.T, h http.HandlerFunc) (*Server, *httptest.Server) {
		t.Helper()
		ts := httptest.NewTLSServer(h)
		t.Cleanup(ts.Close)
		return &Server{clusterState: clusterState{peerPairClient: ts.Client()}}, ts
	}

	// 1. Standard /.well-known/agent.json returning 200 OK succeeds.
	srv200, ts200 := newProbeSrv(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != a2a.AgentCardPath {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"version":"v1.0.0"}`))
	})
	if err := srv200.probeJoinPeerReachability(context.Background(), ts200.URL); err != nil {
		t.Fatalf("expected 200 on %s to pass reachability, got %v", a2a.AgentCardPath, err)
	}

	// 2. Unpaired nodecatalog mTLS listener returning 403 Forbidden on /.well-known/agent.json succeeds.
	srv403, ts403 := newProbeSrv(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != a2a.AgentCardPath {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "forbidden", http.StatusForbidden)
	})
	if err := srv403.probeJoinPeerReachability(context.Background(), ts403.URL); err != nil {
		t.Fatalf("expected 403 on %s (unpaired mTLS catalog) to pass reachability, got %v", a2a.AgentCardPath, err)
	}

	// 3. Server returning 404 Not Found on both /.well-known/agent.json and /api/a2a/card must FAIL.
	srv404, ts404 := newProbeSrv(t, func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	if err := srv404.probeJoinPeerReachability(context.Background(), ts404.URL); err == nil {
		t.Fatalf("expected 404 endpoint to fail probeJoinPeerReachability, got nil")
	}

	// 4. Server returning 502 Bad Gateway must FAIL.
	srv502, ts502 := newProbeSrv(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad gateway", http.StatusBadGateway)
	})
	if err := srv502.probeJoinPeerReachability(context.Background(), ts502.URL); err == nil {
		t.Fatalf("expected 502 endpoint to fail probeJoinPeerReachability, got nil")
	}
}

func TestPeerUpgrade_SetApplyOptionsRestartAndPeerDiagnostics(t *testing.T) {
	t.Parallel()
	payload := []byte("nerv-v2.9.0-binary")
	sum := sha256.Sum256(payload)
	validSHA := hex.EncodeToString(sum[:])

	var mirror *httptest.Server
	mirror = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"releases": []nodecatalog.ReleaseEntry{
					{Version: "v2.9.0", DownloadURL: mirror.URL + "/nerv-v2.9.0", SHA256: validSHA},
				},
			})
		case "/nerv-v2.9.0":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mirror.Close)

	stateDir := t.TempDir()
	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	srv, err := NewServer(svc, st, Config{
		SessionToken: "mgr-tok",
		OpenToken:    "open-tok",
		StateDir:     stateDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	srv.peerPairClient = mirror.Client()

	targetBin := filepath.Join(t.TempDir(), "nerv-web")
	if err := os.WriteFile(targetBin, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	restartedCh := make(chan string, 1)
	srv.SetPeerUpgradeApplyOptions(nodecatalog.PeerApplyOptions{
		BinaryPath: targetBin,
		RestartFunc: func(ctx context.Context, man nodecatalog.UpgradeManifest) error {
			restartedCh <- man.UpgradeID
			return nil
		},
	})

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, "http://127.0.0.1"+path, rdr)
		req.Header.Set("Origin", "http://127.0.0.1")
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// Trigger + Approve with a target peer so staging stays active and peer_details can be inspected.
	trigW := doReq(http.MethodPost, "/api/peers/upgrade/trigger", map[string]any{
		"version":      "v2.9.0",
		"feed_url":     mirror.URL + "/releases",
		"target_peers": []string{"peer-win"},
	})
	if trigW.Code != http.StatusOK {
		t.Fatalf("trigger failed: %d %s", trigW.Code, trigW.Body.String())
	}
	var trigResp struct {
		Upgrade nodecatalog.UpgradeManifest `json:"upgrade"`
	}
	_ = json.Unmarshal(trigW.Body.Bytes(), &trigResp)
	uid := trigResp.Upgrade.UpgradeID

	if appW := doReq(http.MethodPost, "/api/peers/upgrade/"+uid+"/approve", map[string]any{}); appW.Code != http.StatusOK {
		t.Fatalf("approve failed: %d %s", appW.Code, appW.Body.String())
	}

	// GET /api/peers/upgrade reports restart_supported=true and peer_details for target_peers.
	getW := doReq(http.MethodGet, "/api/peers/upgrade", nil)
	if getW.Code != http.StatusOK {
		t.Fatalf("GET /api/peers/upgrade failed: %d %s", getW.Code, getW.Body.String())
	}
	var statusResp struct {
		RestartSupported bool                  `json:"restart_supported"`
		LocalPlatform    string                `json:"local_platform"`
		Upgrades         []upgradeManifestView `json:"upgrades"`
	}
	if err := json.Unmarshal(getW.Body.Bytes(), &statusResp); err != nil {
		t.Fatal(err)
	}
	if !statusResp.RestartSupported || statusResp.LocalPlatform == "" {
		t.Fatalf("expected restart_supported=true and non-empty local_platform, got %+v", statusResp)
	}
	if len(statusResp.Upgrades) != 1 || len(statusResp.Upgrades[0].PeerDetails) != 1 || statusResp.Upgrades[0].PeerDetails[0].Status != "pending" {
		t.Fatalf("expected pending peer_detail for peer-win, got %+v", statusResp.Upgrades)
	}

	// Verify buildUpgradePeerDetails classifies arch_mismatch & offline accurately.
	archDetails := buildUpgradePeerDetails(nodecatalog.UpgradeManifest{
		TargetPeers: []string{"peer-win", "peer-off"},
		Platform:    "darwin/arm64",
	}, []nodecatalog.PeerLiveStatus{
		{PeerID: "peer-win", Status: "online", Version: "v2.8.0", Platform: "windows/amd64"},
		{PeerID: "peer-off", Status: "offline", Error: "connection refused"},
	})
	if len(archDetails) != 2 || archDetails[0].Status != "arch_mismatch" || archDetails[1].Status != "offline" {
		t.Fatalf("unexpected peer details classification: %+v", archDetails)
	}

	// Apply local upgrade must report restart_scheduled=true and invoke RestartFunc asynchronously.
	applyW := doReq(http.MethodPost, "/api/peers/upgrade/"+uid+"/apply-local", map[string]any{})
	if applyW.Code != http.StatusOK {
		t.Fatalf("apply-local failed: %d %s", applyW.Code, applyW.Body.String())
	}
	var applyResp struct {
		Applied          bool `json:"applied"`
		RestartScheduled bool `json:"restart_scheduled"`
	}
	_ = json.Unmarshal(applyW.Body.Bytes(), &applyResp)
	if !applyResp.Applied || !applyResp.RestartScheduled {
		t.Fatalf("expected applied=true and restart_scheduled=true, got %+v", applyResp)
	}
	select {
	case gotUID := <-restartedCh:
		if gotUID != uid {
			t.Fatalf("RestartFunc got %q, want %q", gotUID, uid)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("expected RestartFunc to be invoked asynchronously after apply-local")
	}
}
