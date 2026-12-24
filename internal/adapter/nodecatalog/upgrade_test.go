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
	"sync/atomic"
	"testing"
)

func TestClusterUpgrade_FailClosedOnMissingYankedAndDevBuilds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var downloads atomic.Int32

	binPayload := []byte("nerv-release-v1.2.0-binary-bytes")
	sum := sha256.Sum256(binPayload)
	validSHA := hex.EncodeToString(sum[:])

	var feedSrv *httptest.Server
	feedSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"releases": []ReleaseEntry{
					{Version: "v1.2.0", DownloadURL: feedSrv.URL + "/dl/v1.2.0", SHA256: validSHA},
					{Version: "v1.3.0", DownloadURL: feedSrv.URL + "/dl/v1.3.0", SHA256: validSHA, Yanked: true},
				},
			})
		default:
			downloads.Add(1)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(feedSrv.Close)

	mgr := NewClusterUpgradeManager(t.TempDir(), NodeVersionInfo{
		Version: "v1.1.0", ProtocolVersion: "1.0", ReleaseChannel: "stable",
	}, feedSrv.URL+"/releases", feedSrv.Client())

	// 1. Dev build (-dev / -dirty) must be excluded & auto-cancelled.
	devMan, err := mgr.ProposeFromPeerVersion(ctx, "peer-dev", "v2.0.0-dev", []string{"peer-a"}, "")
	if err != nil || devMan.State != UpgradeCancelled || devMan.CancelReason != "dev_build_excluded" {
		t.Fatalf("expected dev_build_excluded cancel, got man=%+v err=%v", devMan, err)
	}

	// 2. Deleted/non-existent release (v1.9.9 not in official feed) -> auto-cancelled fail-closed!
	missMan, err := mgr.ProposeFromPeerVersion(ctx, "peer-ghost", "v1.9.9", []string{"peer-a"}, "")
	if err != nil || missMan.State != UpgradeCancelled || missMan.CancelReason != "release_not_found_in_feed" {
		t.Fatalf("expected release_not_found_in_feed cancel, got man=%+v err=%v", missMan, err)
	}

	// 3. Yanked release (v1.3.0) -> auto-cancelled fail-closed!
	yankMan, err := mgr.ProposeFromPeerVersion(ctx, "peer-yanked", "v1.3.0", []string{"peer-a"}, "")
	if err != nil || yankMan.State != UpgradeCancelled || yankMan.CancelReason != "release_yanked" {
		t.Fatalf("expected release_yanked cancel, got man=%+v err=%v", yankMan, err)
	}

	if downloads.Load() != 0 {
		t.Fatalf("expected zero artifact downloads for cancelled proposals, got %d", downloads.Load())
	}

	// 4. Protocol compatibility checks
	if !ProtocolCompatible("1.0", "1.4") {
		t.Fatal("expected 1.0 and 1.4 to be protocol-compatible")
	}
	if ProtocolCompatible("1.0", "2.0") {
		t.Fatal("expected 1.0 and 2.0 to be protocol-incompatible")
	}
}

func TestClusterUpgrade_SingleDownloadSharedStagingAndAutoCleanup(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var officialDownloads atomic.Int32

	binPayload := []byte("canonical-nerv-v1.5.0-artifact-payload")
	sum := sha256.Sum256(binPayload)
	validSHA := hex.EncodeToString(sum[:])

	var feedSrv *httptest.Server
	feedSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"releases": []ReleaseEntry{
					{Version: "v1.5.0", DownloadURL: feedSrv.URL + "/bin/v1.5.0", SHA256: validSHA, Notes: "Stability release"},
				},
			})
		case "/bin/v1.5.0":
			officialDownloads.Add(1)
			_, _ = w.Write(binPayload)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(feedSrv.Close)

	stateDir := t.TempDir()
	mgr := NewClusterUpgradeManager(stateDir, NodeVersionInfo{
		Version: "v1.4.0", ProtocolVersion: "1.0",
	}, feedSrv.URL+"/releases", feedSrv.Client())

	peers := []string{"peer-1", "peer-2", "peer-3"}
	man, err := mgr.ProposeFromPeerVersion(ctx, "peer-new", "v1.5.0", peers, "")
	if err != nil || man.State != UpgradePendingApproval {
		t.Fatalf("expected pending_approval, got man=%+v err=%v", man, err)
	}

	// Approve -> downloads ONCE from official feed and pins to staging.
	staged, err := mgr.ApproveAndStage(ctx, man.UpgradeID)
	if err != nil || staged.State != UpgradeStaged {
		t.Fatalf("ApproveAndStage failed: man=%+v err=%v", staged, err)
	}
	// Idempotent re-approve must NOT download again.
	if _, err := mgr.ApproveAndStage(ctx, man.UpgradeID); err != nil {
		t.Fatalf("idempotent ApproveAndStage failed: %v", err)
	}
	if officialDownloads.Load() != 1 {
		t.Fatalf("expected official release downloaded EXACTLY ONCE, got %d", officialDownloads.Load())
	}

	stageDir := filepath.Join(stateDir, "staging", "upgrades", man.UpgradeID)
	if _, err := os.Stat(filepath.Join(stageDir, "nerv.bin")); err != nil {
		t.Fatalf("expected staged binary at %s: %v", stageDir, err)
	}

	// Expose coordinator staging endpoint and have all 3 peers pull & verify identical SHA-256!
	coordSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, _, oErr := mgr.OpenStagedArtifact(man.UpgradeID, r.URL.Query().Get("peer_id"))
		if oErr != nil {
			http.Error(w, oErr.Error(), http.StatusNotFound)
			return
		}
		http.ServeFile(w, r, p)
	}))
	t.Cleanup(coordSrv.Close)

	for _, pid := range peers {
		dest := filepath.Join(t.TempDir(), pid+"-nerv.bin")
		gotSHA, pErr := PullAndVerifyFromCoordinator(ctx, coordSrv.URL+"?peer_id="+pid, staged.SHA256, dest, coordSrv.Client())
		if pErr != nil {
			t.Fatalf("peer %s pull failed: %v", pid, pErr)
		}
		if gotSHA != validSHA {
			t.Fatalf("peer %s sha mismatch: got %s want %s", pid, gotSHA, validSHA)
		}
		updated, aErr := mgr.MarkPeerApplied(man.UpgradeID, pid)
		if aErr != nil {
			t.Fatalf("MarkPeerApplied(%s): %v", pid, aErr)
		}
		if pid == "peer-3" && updated.State != UpgradeCompleted {
			t.Fatalf("expected completed after last peer ack, got %s", updated.State)
		}
	}

	// Official feed must STILL have been hit only ONCE across all 3 peers.
	if officialDownloads.Load() != 1 {
		t.Fatalf("expected total official downloads == 1, got %d", officialDownloads.Load())
	}
	// Temporary staging directory must be automatically cleaned up after convergence!
	if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
		t.Fatalf("expected staging dir %s cleaned up on completion, stat err=%v", stageDir, err)
	}
}

func TestClusterUpgrade_CancelCleansUpStaging(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	binPayload := []byte("cancel-test-payload")
	sum := sha256.Sum256(binPayload)
	validSHA := hex.EncodeToString(sum[:])

	var feedSrv *httptest.Server
	feedSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/releases" {
			_ = json.NewEncoder(w).Encode([]ReleaseEntry{
				{Version: "v1.6.0", DownloadURL: feedSrv.URL + "/bin", SHA256: validSHA},
			})
			return
		}
		_, _ = w.Write(binPayload)
	}))
	t.Cleanup(feedSrv.Close)

	stateDir := t.TempDir()
	mgr := NewClusterUpgradeManager(stateDir, NodeVersionInfo{Version: "v1.0.0"}, feedSrv.URL+"/releases", feedSrv.Client())
	man, err := mgr.TriggerManualUpgrade(ctx, "v1.6.0", []string{"peer-1"}, "")
	if err != nil || man.State != UpgradePendingApproval {
		t.Fatalf("TriggerManualUpgrade: man=%+v err=%v", man, err)
	}
	if _, err := mgr.ApproveAndStage(ctx, man.UpgradeID); err != nil {
		t.Fatalf("ApproveAndStage: %v", err)
	}
	stageDir := filepath.Join(stateDir, "staging", "upgrades", man.UpgradeID)
	if _, err := os.Stat(stageDir); err != nil {
		t.Fatalf("expected staging dir to exist before cancel: %v", err)
	}
	cancelled, err := mgr.CancelAndCleanup(man.UpgradeID, "operator_aborted")
	if err != nil || cancelled.State != UpgradeCancelled {
		t.Fatalf("CancelAndCleanup: man=%+v err=%v", cancelled, err)
	}
	if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
		t.Fatalf("expected staging dir removed after cancel, stat err=%v", err)
	}
}

func TestCompareSemver_PrereleaseAndNaturalOrder(t *testing.T) {
	t.Parallel()
	cases := []struct {
		a, b string
		want int
	}{
		{"v0.10.69-gauss9", "v0.10.69-gauss10", -1},
		{"v0.10.69-gauss10", "v0.10.69-gauss91", -1},
		{"v0.10.69-gauss91", "v0.10.69-gauss92", -1},
		{"v0.10.69-gauss92", "v0.10.69-gauss91", 1},
		{"v0.10.69-gauss91", "v0.10.69-gauss91", 0},
		{"v0.10.69", "v0.10.69-gauss91", 1},
		{"v0.10.69-gauss91", "v0.10.69", -1},
		{"v0.10.69+build1", "v0.10.69+build2", 0},
		{"v0.10.70-gauss1", "v0.10.69", 1},
		{"v1.0.0-alpha", "v1.0.0-alpha.1", -1},
		{"v1.0.0-rc.2", "v1.0.0-rc.10", -1},
		{"v1.0.0-1", "v1.0.0-alpha", -1},
	}
	for _, tc := range cases {
		if got := CompareSemver(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}

	local := NodeVersionInfo{Version: "v0.10.69-gauss88", ProtocolVersion: DefaultProtocolVersion}
	if rel := ComparePeerVersionRelation(local, "v0.10.69-gauss91", false); rel != "newer" {
		t.Fatalf("ComparePeerVersionRelation(gauss88, gauss91) = %q, want newer", rel)
	}
	if rel := ComparePeerVersionRelation(local, "v0.10.69", false); rel != "newer" {
		t.Fatalf("ComparePeerVersionRelation(gauss88, v0.10.69) = %q, want newer", rel)
	}
	if rel := ComparePeerVersionRelation(local, "v0.10.69-gauss88", false); rel != "same" {
		t.Fatalf("ComparePeerVersionRelation(gauss88, gauss88) = %q, want same", rel)
	}
	if rel := ComparePeerVersionRelation(local, "v0.10.69-gauss80", false); rel != "older" {
		t.Fatalf("ComparePeerVersionRelation(gauss88, gauss80) = %q, want older", rel)
	}
}

func TestClusterUpgrade_DetectsNewerPrereleaseBuild(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	binPayload := []byte("nerv-v0.10.69-gauss91-payload")
	sum := sha256.Sum256(binPayload)
	validSHA := hex.EncodeToString(sum[:])

	var feedSrv *httptest.Server
	feedSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]ReleaseEntry{
			{Version: "v0.10.69-gauss88", DownloadURL: feedSrv.URL + "/88", SHA256: validSHA},
			{Version: "v0.10.69-gauss91", DownloadURL: feedSrv.URL + "/91", SHA256: validSHA},
		})
	}))
	t.Cleanup(feedSrv.Close)

	mgr := NewClusterUpgradeManager(t.TempDir(), NodeVersionInfo{
		Version: "v0.10.69-gauss88", ProtocolVersion: DefaultProtocolVersion, ReleaseChannel: "stable",
	}, feedSrv.URL+"/releases", feedSrv.Client())

	man, err := mgr.ProposeFromPeerVersion(ctx, "peer-new", "v0.10.69-gauss91", []string{"peer-a"}, "")
	if err != nil {
		t.Fatalf("ProposeFromPeerVersion: %v", err)
	}
	if man.State != UpgradePendingApproval || man.Version != "v0.10.69-gauss91" {
		t.Fatalf("expected pending_approval for v0.10.69-gauss91, got %+v", man)
	}
}

func TestClusterUpgrade_ApplyLocalUpgradeStandaloneBackupRestartAndCleanup(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	oldBin := []byte("old-nerv-v1.0.0-binary")
	newBin := []byte("new-nerv-v1.7.0-binary-verified")
	sum := sha256.Sum256(newBin)
	validSHA := hex.EncodeToString(sum[:])

	var feedSrv *httptest.Server
	feedSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/releases" {
			_ = json.NewEncoder(w).Encode([]ReleaseEntry{
				{Version: "v1.7.0", DownloadURL: feedSrv.URL + "/bin", SHA256: validSHA},
			})
			return
		}
		_, _ = w.Write(newBin)
	}))
	t.Cleanup(feedSrv.Close)

	stateDir := t.TempDir()
	targetBin := filepath.Join(t.TempDir(), "nerv")
	if err := os.WriteFile(targetBin, oldBin, 0o755); err != nil {
		t.Fatal(err)
	}

	var restarted atomic.Bool
	mgr := NewClusterUpgradeManager(stateDir, NodeVersionInfo{Version: "v1.0.0"}, feedSrv.URL+"/releases", feedSrv.Client())
	mgr.SetLocalApplyOptions(PeerApplyOptions{
		BinaryPath: targetBin,
		RestartFunc: func(_ context.Context, man UpgradeManifest) error {
			if man.Version != "v1.7.0" {
				t.Errorf("unexpected restart manifest version: %s", man.Version)
			}
			restarted.Store(true)
			return nil
		},
	})

	// Standalone node: zero target peers.
	man, err := mgr.TriggerManualUpgrade(ctx, "v1.7.0", nil, "")
	if err != nil || man.State != UpgradePendingApproval {
		t.Fatalf("TriggerManualUpgrade: man=%+v err=%v", man, err)
	}
	staged, err := mgr.ApproveAndStage(ctx, man.UpgradeID)
	if err != nil || staged.State != UpgradeStaged {
		t.Fatalf("ApproveAndStage: man=%+v err=%v", staged, err)
	}

	applied, err := mgr.ApplyLocalUpgrade(ctx, man.UpgradeID)
	if err != nil {
		t.Fatalf("ApplyLocalUpgrade failed: %v", err)
	}
	if !applied.LocalApplied || applied.LocalAppliedAt == nil || applied.LocalError != "" {
		t.Fatalf("expected local_applied=true with timestamp, got %+v", applied)
	}
	if applied.State != UpgradeCompleted {
		t.Fatalf("expected standalone upgrade to auto-complete, got state=%s", applied.State)
	}
	if !restarted.Load() {
		t.Fatal("expected RestartFunc to be invoked")
	}

	gotBin, err := os.ReadFile(targetBin)
	if err != nil || string(gotBin) != string(newBin) {
		t.Fatalf("expected replaced binary %q, got %q (err=%v)", newBin, gotBin, err)
	}
	gotPrev, err := os.ReadFile(targetBin + ".prev")
	if err != nil || string(gotPrev) != string(oldBin) {
		t.Fatalf("expected .prev backup %q, got %q (err=%v)", oldBin, gotPrev, err)
	}
	stageDir := filepath.Join(stateDir, "staging", "upgrades", man.UpgradeID)
	if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
		t.Fatalf("expected staging dir %s cleaned up after standalone completion, stat err=%v", stageDir, err)
	}
}

func TestClusterUpgrade_PruneTargetPeerResolvesStuckStagedSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	binPayload := []byte("nerv-v1.8.0-prune-test")
	sum := sha256.Sum256(binPayload)
	validSHA := hex.EncodeToString(sum[:])

	var feedSrv *httptest.Server
	feedSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/releases" {
			_ = json.NewEncoder(w).Encode([]ReleaseEntry{
				{Version: "v1.8.0", DownloadURL: feedSrv.URL + "/bin", SHA256: validSHA},
			})
			return
		}
		_, _ = w.Write(binPayload)
	}))
	t.Cleanup(feedSrv.Close)

	stateDir := t.TempDir()
	targetBin := filepath.Join(t.TempDir(), "nerv")
	if err := os.WriteFile(targetBin, []byte("old-bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	mgr := NewClusterUpgradeManager(stateDir, NodeVersionInfo{Version: "v1.0.0"}, feedSrv.URL+"/releases", feedSrv.Client())
	mgr.SetLocalApplyOptions(PeerApplyOptions{BinaryPath: targetBin})

	// Case A: Local applied while peer-1 is pending, then peer-1 is deleted -> auto-completes and cleans staging.
	manA, err := mgr.TriggerManualUpgrade(ctx, "v1.8.0", []string{"peer-1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.ApproveAndStage(ctx, manA.UpgradeID); err != nil {
		t.Fatal(err)
	}
	afterLocal, err := mgr.ApplyLocalUpgrade(ctx, manA.UpgradeID)
	if err != nil {
		t.Fatalf("ApplyLocalUpgrade: %v", err)
	}
	if afterLocal.State != UpgradeStaged || !afterLocal.LocalApplied {
		t.Fatalf("expected staged with local_applied=true while peer-1 pending, got %+v", afterLocal)
	}
	pruned := mgr.PruneTargetPeer("peer-1")
	if len(pruned) != 1 || len(pruned[0].TargetPeers) != 0 || pruned[0].State != UpgradeCompleted {
		t.Fatalf("expected pruned session to complete with 0 target peers, got %+v", pruned)
	}
	stageDirA := filepath.Join(stateDir, "staging", "upgrades", manA.UpgradeID)
	if _, err := os.Stat(stageDirA); !os.IsNotExist(err) {
		t.Fatalf("expected staging dir %s cleaned up after pruning last pending peer", stageDirA)
	}

	// Case B: Peer deleted BEFORE local apply -> target_peers becomes empty, session stays staged until local apply completes it.
	manB, err := mgr.TriggerManualUpgrade(ctx, "v1.8.0", []string{"peer-2"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.ApproveAndStage(ctx, manB.UpgradeID); err != nil {
		t.Fatal(err)
	}
	prunedB := mgr.PruneTargetPeer("peer-2")
	if len(prunedB) != 1 || len(prunedB[0].TargetPeers) != 0 || prunedB[0].State != UpgradeStaged {
		t.Fatalf("expected pruned session B to stay staged with 0 target peers until local apply, got %+v", prunedB)
	}
	completedB, err := mgr.ApplyLocalUpgrade(ctx, manB.UpgradeID)
	if err != nil || completedB.State != UpgradeCompleted {
		t.Fatalf("expected local apply to complete session B, got man=%+v err=%v", completedB, err)
	}
}
