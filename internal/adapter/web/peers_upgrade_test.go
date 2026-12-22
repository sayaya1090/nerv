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
