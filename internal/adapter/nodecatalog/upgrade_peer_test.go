package nodecatalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestPeerUpgradeEndToEndMTLS_PullVerifyReplaceAckAndComplete(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	caPath, certCoordPath, keyCoordPath, certPeerPath, keyPeerPath := makePairingTestCerts(t, dir)

	initCfg := func(id, certP, keyP string) config {
		return config{ID: id, Listen: "127.0.0.1:0", Cert: certP, Key: keyP, CA: caPath}
	}
	cfgCoordPath := filepath.Join(dir, "nodes-coord.json")
	cfgPeerPath := filepath.Join(dir, "nodes-peer.json")
	rawCoord, _ := json.Marshal(initCfg("node-coord", certCoordPath, keyCoordPath))
	rawPeer, _ := json.Marshal(initCfg("node-peer", certPeerPath, keyPeerPath))
	_ = os.WriteFile(cfgCoordPath, rawCoord, 0o600)
	_ = os.WriteFile(cfgPeerPath, rawPeer, 0o600)

	catCoord, err := Load(cfgCoordPath, func(context.Context, Peer) ([]Seat, error) { return nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	catPeer, err := Load(cfgPeerPath, func(context.Context, Peer) ([]Seat, error) { return nil, nil })
	if err != nil {
		t.Fatal(err)
	}

	// Mock release feed serving a verified new binary.
	newBinary := []byte("#!/bin/sh\necho nerv-v1.4.0\n")
	sum := sha256.Sum256(newBinary)
	wantSHA := hex.EncodeToString(sum[:])

	var feedSrv *httptest.Server
	feedSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"releases": []ReleaseEntry{{
					Version:     "v1.4.0",
					DownloadURL: feedSrv.URL + "/bin/nerv-v1.4.0",
					SHA256:      wantSHA,
					Notes:       "Peer auto-apply test",
				}},
			})
		case "/bin/nerv-v1.4.0":
			_, _ = w.Write(newBinary)
		default:
			http.NotFound(w, r)
		}
	}))
	defer feedSrv.Close()

	coordState := filepath.Join(dir, "coord-state")
	mgr := NewClusterUpgradeManager(coordState, NodeVersionInfo{Version: "v1.3.0"}, feedSrv.URL+"/releases", feedSrv.Client())
	catCoord.SetUpgradeManager(mgr)

	// Start coordinator mTLS listener.
	coordTLS := httptest.NewUnstartedServer(catCoord)
	coordTLS.TLS = catCoord.TLSConfig()
	coordTLS.StartTLS()
	defer coordTLS.Close()

	// Pair coordinator <-> peer mutually.
	if err := catCoord.UpsertPeer(Peer{
		ID:         "node-peer",
		URL:        "https://127.0.0.1:19444",
		CertSHA256: catPeer.localCertSHA256,
		Project:    "nerv",
		Zone:       zone.Secure,
	}); err != nil {
		t.Fatal(err)
	}
	if err := catPeer.UpsertPeer(Peer{
		ID:         "node-coord",
		URL:        coordTLS.URL,
		CertSHA256: catCoord.localCertSHA256,
		Project:    "nerv",
		Zone:       zone.Secure,
	}); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	proposed, err := mgr.TriggerManualUpgrade(ctx, "v1.4.0", []string{"node-peer"}, "")
	if err != nil {
		t.Fatalf("TriggerManualUpgrade: %v", err)
	}
	staged, err := mgr.ApproveAndStage(ctx, proposed.UpgradeID)
	if err != nil {
		t.Fatalf("ApproveAndStage: %v", err)
	}
	if staged.State != UpgradeStaged {
		t.Fatalf("expected state=%s, got %s", UpgradeStaged, staged.State)
	}

	// Prepare existing peer binary to verify atomic replacement + .prev backup.
	peerBinDir := filepath.Join(dir, "peer-bin")
	_ = os.MkdirAll(peerBinDir, 0o755)
	targetBin := filepath.Join(peerBinDir, "nerv-web")
	oldBinary := []byte("#!/bin/sh\necho nerv-v1.3.0\n")
	if err := os.WriteFile(targetBin, oldBinary, 0o755); err != nil {
		t.Fatal(err)
	}

	restartedVer := ""
	results := catPeer.PollAndApplyUpgrades(ctx, PeerApplyOptions{
		StateDir:   filepath.Join(dir, "peer-state"),
		BinaryPath: targetBin,
		RestartFunc: func(_ context.Context, man UpgradeManifest) error {
			restartedVer = man.Version
			return nil
		},
	})
	if len(results) != 1 {
		t.Fatalf("expected 1 apply result, got %d (%+v)", len(results), results)
	}
	res := results[0]
	if res.Error != "" || !res.Acknowledged || !res.Restarted {
		t.Fatalf("unexpected peer apply result: %+v", res)
	}
	if res.SHA256 != wantSHA || res.Version != "v1.4.0" || restartedVer != "v1.4.0" {
		t.Fatalf("unexpected version/sha/restart: %+v restartedVer=%q", res, restartedVer)
	}

	// Verify atomic binary swap and .prev backup.
	gotNew, err := os.ReadFile(targetBin)
	if err != nil || string(gotNew) != string(newBinary) {
		t.Fatalf("replaced binary mismatch: got %q err=%v", string(gotNew), err)
	}
	gotPrev, err := os.ReadFile(targetBin + ".prev")
	if err != nil || string(gotPrev) != string(oldBinary) {
		t.Fatalf("backup binary (.prev) mismatch: got %q err=%v", string(gotPrev), err)
	}

	// Coordinator must now be UpgradeCompleted with staging directory cleaned up.
	finalMan, ok := mgr.GetUpgrade(proposed.UpgradeID)
	if !ok {
		t.Fatalf("upgrade %s not found", proposed.UpgradeID)
	}
	if finalMan.State != UpgradeCompleted {
		t.Fatalf("coordinator state = %s, want %s", finalMan.State, UpgradeCompleted)
	}
	if finalMan.PeerStatuses["node-peer"] != "applied" {
		t.Fatalf("expected peer status applied, got %+v", finalMan.PeerStatuses)
	}
	if _, statErr := os.Stat(filepath.Join(coordState, "staging", "upgrades", proposed.UpgradeID)); !os.IsNotExist(statErr) {
		t.Fatalf("expected coordinator staging dir to be cleaned up, statErr=%v", statErr)
	}

	// Re-polling must be a no-op (already completed).
	again := catPeer.PollAndApplyUpgrades(ctx, PeerApplyOptions{
		StateDir:   filepath.Join(dir, "peer-state"),
		BinaryPath: targetBin,
	})
	if len(again) != 0 {
		t.Fatalf("expected 0 results on second poll, got %+v", again)
	}
}
