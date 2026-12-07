package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func setupGitRemoteAndClone(t *testing.T) (repoDir string, headSHA string) {
	t.Helper()
	base := t.TempDir()
	remote := filepath.Join(base, "origin.git")
	work := filepath.Join(base, "work")
	runGit := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=NERV Test",
			"GIT_AUTHOR_EMAIL=nerv@test.invalid",
			"GIT_COMMITTER_NAME=NERV Test",
			"GIT_COMMITTER_EMAIL=nerv@test.invalid",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	runGit(base, "init", "--bare", remote)
	runGit(base, "clone", remote, work)
	runGit(work, "checkout", "-b", "main")
	if err := os.WriteFile(filepath.Join(work, "version.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(work, "add", "version.txt")
	runGit(work, "commit", "-m", "initial")
	runGit(work, "push", "-u", "origin", "main")
	runGit(remote, "symbolic-ref", "HEAD", "refs/heads/main")

	// Push a second commit from a separate clone so work needs git pull --ff-only
	pusher := filepath.Join(base, "pusher")
	runGit(base, "clone", remote, pusher)
	if err := os.WriteFile(filepath.Join(pusher, "version.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(pusher, "add", "version.txt")
	runGit(pusher, "commit", "-m", "release v2")
	runGit(pusher, "push", "origin", "main")
	sha := runGit(pusher, "rev-parse", "HEAD")
	return work, sha
}

func TestTriggerAndReconcileSelfDeployWithScriptSuccessAndRollback(t *testing.T) {
	ctx := context.Background()
	scriptPath, err := filepath.Abs(filepath.Join("..", "..", "scripts", "nerv-self-deploy.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(scriptPath); err != nil {
		t.Fatalf("script missing: %v", err)
	}

	// --- Scenario 1: Healthy self-deploy (pull -> build -> swap -> restart -> healthz OK -> receipt reconciled) ---
	repoDir, targetSHA := setupGitRemoteAndClone(t)
	stateRoot := t.TempDir()
	binDir := t.TempDir()
	binPath := filepath.Join(binDir, "nerv")
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\necho old-bin\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NERV_SELF_DEPLOY_BINARY", binPath)
	t.Setenv("NERV_SELF_DEPLOY_DIR", filepath.Join(stateRoot, "self-deploy"))

	healthOK := true
	healthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if healthOK {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer healthSrv.Close()

	st, err := jsonl.New(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil).WithRepos(map[string]string{"nerv": repoDir})
	svc.stateRoot = stateRoot

	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID: "REL-SD-1",
		Version:   "v0.6.0",
		Title:     "Self-deploy test release",
		Zone:      zone.Secure,
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "post-prod-self-deploy", Title: "로컬 pull · 빌드 · 독립 재시작", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  "staging",
			Strategy:     "rolling",
			RollbackRef:  "v0.5.0",
			CandidateSHA: targetSHA,
		},
	}); err != nil {
		t.Fatal(err)
	}

	trig, err := svc.TriggerReleaseSelfDeploy(ctx, "REL-SD-1", "", "operator", healthSrv.URL+"/healthz")
	if err != nil {
		t.Fatalf("TriggerReleaseSelfDeploy: %v", err)
	}
	if trig.CandidateSHA != targetSHA || trig.RepoDir != repoDir || trig.BinaryPath != binPath {
		t.Fatalf("unexpected trigger: %+v", trig)
	}

	// Execute out-of-band updater script with mocked build & restart commands
	restartMarker := filepath.Join(binDir, "restarted.count")
	cmd := exec.Command("bash", scriptPath, "run", "--state-dir", svc.SelfDeployDir())
	cmd.Env = append(os.Environ(),
		"NERV_HEALTH_TIMEOUT=3",
		`NERV_BUILD_CMD=printf '#!/bin/sh\necho new-bin\n' > "$BINARY_NEW" && chmod +x "$BINARY_NEW"`,
		"NERV_RESTART_CMD=echo 1 >> "+restartMarker,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("nerv-self-deploy.sh run failed: %v\n%s", err, string(out))
	}

	// Verify binary swapped and backup exists
	gotBin, _ := os.ReadFile(binPath)
	if !strings.Contains(string(gotBin), "new-bin") {
		t.Fatalf("expected swapped binary to contain new-bin, got %q", string(gotBin))
	}
	gotPrev, _ := os.ReadFile(binPath + ".prev")
	if !strings.Contains(string(gotPrev), "old-bin") {
		t.Fatalf("expected backup binary to contain old-bin, got %q", string(gotPrev))
	}

	// Reconcile receipt into release milestone
	rec, applied, err := svc.ReconcileSelfDeployReceipt(ctx)
	if err != nil || !applied || rec == nil || rec.Status != "passed" || rec.RolledBack {
		t.Fatalf("ReconcileSelfDeployReceipt: rec=%+v applied=%v err=%v", rec, applied, err)
	}
	// Second reconcile must be idempotent no-op
	if _, applied2, err2 := svc.ReconcileSelfDeployReceipt(ctx); err2 != nil || applied2 {
		t.Fatalf("expected idempotent second reconcile, applied=%v err=%v", applied2, err2)
	}
	rels, _ := svc.ListReleases(ctx, zone.Secure)
	if rels["REL-SD-1"].TestSchedule[0].Status != delivery.MilestonePassed {
		t.Fatalf("expected milestone passed, got %+v", rels["REL-SD-1"].TestSchedule[0])
	}

	// --- Scenario 2: Healthcheck fails -> automatic rollback to nerv.prev + failed receipt ---
	healthOK = false
	if _, err := svc.TriggerReleaseSelfDeploy(ctx, "REL-SD-1", "", "operator", healthSrv.URL+"/healthz"); err != nil {
		t.Fatalf("second TriggerReleaseSelfDeploy: %v", err)
	}
	cmdFail := exec.Command("bash", scriptPath, "run", "--state-dir", svc.SelfDeployDir())
	cmdFail.Env = append(os.Environ(),
		"NERV_HEALTH_TIMEOUT=1",
		`NERV_BUILD_CMD=printf '#!/bin/sh\necho broken-bin\n' > "$BINARY_NEW" && chmod +x "$BINARY_NEW"`,
		"NERV_RESTART_CMD=echo 1 >> "+restartMarker,
	)
	if err := cmdFail.Run(); err == nil {
		t.Fatalf("expected nerv-self-deploy.sh to fail when healthcheck fails")
	}

	// Binary must be rolled back to previous ("new-bin", which was active before broken-bin)
	rolledBin, _ := os.ReadFile(binPath)
	if !strings.Contains(string(rolledBin), "new-bin") {
		t.Fatalf("expected rolled-back binary to restore new-bin, got %q", string(rolledBin))
	}
	rawRec, err := os.ReadFile(filepath.Join(svc.SelfDeployDir(), selfDeployReceiptFilename))
	if err != nil {
		t.Fatalf("expected failure receipt: %v", err)
	}
	var failRec SelfDeployReceipt
	if err := json.Unmarshal(rawRec, &failRec); err != nil {
		t.Fatal(err)
	}
	if failRec.Status != "failed" || !failRec.RolledBack {
		t.Fatalf("expected failed+rolled_back receipt, got %+v", failRec)
	}
	_, appliedFail, err := svc.ReconcileSelfDeployReceipt(ctx)
	if err != nil || !appliedFail {
		t.Fatalf("ReconcileSelfDeployReceipt (rollback): applied=%v err=%v", appliedFail, err)
	}
	rels2, _ := svc.ListReleases(ctx, zone.Secure)
	if rels2["REL-SD-1"].TestSchedule[0].Status != delivery.MilestoneFailed {
		t.Fatalf("expected milestone failed after rollback receipt, got %+v", rels2["REL-SD-1"].TestSchedule[0])
	}
}
