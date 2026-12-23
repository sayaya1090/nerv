package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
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

	// Online remote peer serving /api/a2a/card with newer version v1.3.0
	onlinePeerSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/a2a/card" {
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
