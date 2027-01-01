package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestReleaseScriptMilestone_PassFailTraversalAndAutoRunOnUpstreamUnblock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repoDir := t.TempDir()
	scriptsDir := filepath.Join(repoDir, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	writeScript := func(name, body string) {
		t.Helper()
		p := filepath.Join(scriptsDir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeScript("pass.sh", `echo "rel=$NERV_RELEASE_ID ver=$NERV_VERSION stage=$NERV_STAGE_ID sha=$NERV_CANDIDATE_SHA rb=$NERV_ROLLBACK_REF arg1=$1"`)
	writeScript("fail.sh", `echo "boom on $NERV_STAGE_ID" >&2; exit 2`)
	writeScript("detached.sh", `tmp="${NERV_RECEIPT_PATH}.tmp.$$"
cat > "$tmp" <<EOF
{"release_id":"$NERV_RELEASE_ID","milestone_id":"$NERV_MILESTONE_ID","candidate_sha":"$NERV_CANDIDATE_SHA","status":"passed","summary":"detached ok"}
EOF
mv -f "$tmp" "$NERV_RECEIPT_PATH"`)

	// 1. Path traversal and unsafe script paths MUST be rejected.
	for _, bad := range []string{"", "../outside.sh", "/etc/passwd", "scripts/ok.sh;id", "scripts/../../a.sh"} {
		if err := delivery.ValidateScriptPath(bad); err == nil {
			t.Fatalf("expected ValidateScriptPath(%q) to fail", bad)
		}
		badProj := delivery.NormalizeProject(delivery.Project{
			ProjectID: "bad-stage",
			RepoID:    "demo",
			Zone:      zone.Secure,
			Milestones: []delivery.ProjectMilestoneSpec{
				{MilestoneID: "m1", Title: "Bad", Mode: "script", Script: bad},
			},
		})
		if err := delivery.ValidateProject(badProj); err == nil {
			t.Fatalf("expected ValidateProject to reject bad script path %q", bad)
		}
	}

	svc := NewService(st, nil).WithRepositoryPorts(gitrepo.Local()).WithDeploymentTier("hybrid-zones").WithRepos(map[string]string{"demo": repoDir})
	svc.stateRoot = t.TempDir()

	svc.WithProjects(map[string]delivery.Project{
		"st-stg": {
			BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "st-stg",
			Name:               "Staging",
			Zone:               zone.Secure,
			RepoID:             "demo",
			DefaultEnvironment: delivery.EnvStaging,
			DeploymentMode:     "record",
			Milestones: []delivery.ProjectMilestoneSpec{
				{MilestoneID: "stg-qa", Title: "Staging QA", Mode: "manual"},
			},
		},
		"st-post": {
			BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "st-post",
			Name:               "Post-Deploy",
			Zone:               zone.Secure,
			RepoID:             "demo",
			UpstreamTargets:    []string{"st-stg"},
			DefaultEnvironment: delivery.EnvPostRelease,
			DeploymentMode:     "record",
			Milestones: []delivery.ProjectMilestoneSpec{
				{
					MilestoneID: "post-deploy-script",
					Title:       "Local Deploy Script",
					Mode:        "script",
					Script:      "scripts/pass.sh",
					ScriptArgs:  []string{"--fast"},
				},
			},
		},
	})

	var sha string
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=test", "-c", "user.email=test@localhost", "commit", "-qm", "script fixture"}, {"rev-parse", "HEAD"}} {
		out, err := exec.Command("git", append([]string{"-C", repoDir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
		sha = strings.TrimSpace(string(out))
	}
	writeScript("pass.sh", "exit 99") // uncommitted changes must never run
	rel := delivery.Release{
		ReleaseID:    "REL-SCRIPT-1",
		ProjectID:    "st-stg",
		TargetIDs:    []string{"st-stg", "st-post"},
		TargetRepoID: "demo",
		Version:      "v1.2.3",
		Title:        "Script Milestone Auto-Run Test",
		Zone:         zone.Secure,
		FreezeDate:   "2026-12-07",
		ReleaseDate:  "2026-12-08",
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			CandidateSHA: sha,
			RollbackRef:  "v1.2.2",
		},
	}
	if err := svc.ResolveReleaseDefaultsFromProject(ctx, "st-stg", &rel, rel.FreezeDate, rel.ReleaseDate); err != nil {
		t.Fatalf("ResolveReleaseDefaultsFromProject: %v", err)
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	// Running downstream script before upstream st-stg is released MUST be blocked.
	if _, err := svc.RunReleaseScriptMilestone(ctx, "REL-SCRIPT-1", "post-deploy-script", false); !errors.Is(err, ErrInvalidReleaseState) {
		t.Fatalf("expected ErrInvalidReleaseState while upstream stage unreleased, got %v", err)
	}

	// Pass st-stg manual milestone and deploy st-stg -> downstream post-deploy-script MUST auto-run and pass!
	if _, _, err := svc.UpdateReleaseMilestone(ctx, "REL-SCRIPT-1", "stg-qa", delivery.MilestonePassed, "", "", ""); err != nil {
		t.Fatalf("pass stg-qa: %v", err)
	}
	if _, err := svc.DeployReleaseStage(ctx, "REL-SCRIPT-1", sha, "st-stg"); err != nil {
		t.Fatalf("DeployReleaseStage st-stg: %v", err)
	}

	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	got := rels["REL-SCRIPT-1"]
	var postMS *delivery.TestMilestone
	for i := range got.TestSchedule {
		if got.TestSchedule[i].MilestoneID == "post-deploy-script" {
			postMS = &got.TestSchedule[i]
			break
		}
	}
	if postMS == nil || postMS.Status != delivery.MilestonePassed || postMS.VerifiedSHA != sha {
		t.Fatalf("expected post-deploy-script auto-passed for sha %s, got %+v", sha, postMS)
	}
	var outEv string
	for _, ev := range postMS.Evidence {
		if ev.Name == "output" {
			outEv = ev.Value
		}
	}
	for _, want := range []string{"rel=REL-SCRIPT-1", "ver=v1.2.3", "stage=st-post", "sha=" + sha, "rb=v1.2.2", "arg1=--fast"} {
		if !strings.Contains(outEv, want) {
			t.Fatalf("expected script output to contain %q, got %q", want, outEv)
		}
	}

	// 2. Failing script -> MilestoneFailed with stderr evidence.
	relFail := delivery.Release{ProjectID: "st-stg",
		ReleaseID:    "REL-SCRIPT-FAIL",
		TargetRepoID: "demo",
		Version:      "v1.2.4",
		Title:        "Failing Script Test",
		Zone:         zone.Secure,
		FreezeDate:   "2026-12-07",
		ReleaseDate:  "2026-12-08",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "fail-ms", Title: "Failing Script", Script: "scripts/fail.sh", PlannedDate: "2026-12-07", Status: delivery.MilestonePending},
			{MilestoneID: "det-ms", Title: "Detached Script", Script: "scripts/detached.sh", Detached: true, PlannedDate: "2026-12-07", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			CandidateSHA: sha,
			RollbackRef:  "v1.2.3",
		},
	}
	if _, err := svc.PlanRelease(ctx, relFail); err != nil {
		t.Fatalf("PlanRelease fail: %v", err)
	}
	afterFail, err := svc.RunReleaseScriptMilestone(ctx, "REL-SCRIPT-FAIL", "fail-ms", true)
	if err != nil {
		t.Fatalf("RunReleaseScriptMilestone fail-ms returned unexpected error: %v", err)
	}
	if afterFail.TestSchedule[0].Status != delivery.MilestoneFailed {
		t.Fatalf("expected fail-ms status=failed, got %+v", afterFail.TestSchedule[0])
	}

	// 3. Detached script -> starts running, writes receipt asynchronously, ReconcileScriptReceipt marks passed.
	afterDet, err := svc.RunReleaseScriptMilestone(ctx, "REL-SCRIPT-FAIL", "det-ms", true)
	if err != nil {
		t.Fatalf("RunReleaseScriptMilestone det-ms failed: %v", err)
	}
	if afterDet.TestSchedule[1].Status != delivery.MilestoneRunning {
		t.Fatalf("expected det-ms status=running immediately after detached start, got %+v", afterDet.TestSchedule[1])
	}
	var reconciled bool
	var finalDet delivery.Release
	deadline := time.Now().Add(5 * time.Second)
	for {
		finalDet, reconciled, err = svc.ReconcileScriptReceipt(ctx, "REL-SCRIPT-FAIL", "det-ms")
		if err != nil {
			t.Fatalf("ReconcileScriptReceipt: %v", err)
		}
		if reconciled || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !reconciled {
		t.Fatalf("expected detached script receipt reconciled to passed within 5s, got reconciled=false")
	}
	if len(finalDet.TestSchedule) < 2 {
		t.Fatalf("expected at least 2 milestones in reconciled release, got %d", len(finalDet.TestSchedule))
	}
	if finalDet.TestSchedule[1].Status != delivery.MilestonePassed || finalDet.TestSchedule[1].VerifiedSHA != sha {
		t.Fatalf("expected detached script receipt reconciled to passed, ms=%+v", finalDet.TestSchedule[1])
	}
}

// Opt-in, read-only inspection of the real user launchd domain through the
// detached milestone runner. Never run a deployment or read the installed wrapper as a trust source.
func TestDetachedLaunchdServicePreflight(t *testing.T) {
	pin := os.Getenv("NERV_TEST_APPROVED_WRAPPER_SHA256")
	if runtime.GOOS != "darwin" || pin == "" {
		t.Skip("requires Darwin and an independently reviewed test pin")
	}
	bin := os.Getenv("NERV_TEST_SERVICE_BIN_DIR")
	if !filepath.IsAbs(bin) {
		t.Fatal("set NERV_TEST_SERVICE_BIN_DIR")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("NERV_LAUNCHD_WRAPPER_SHA256", "")
	t.Setenv("NERV_TEST_APPROVED_WRAPPER_SHA256", "")
	if err := os.Mkdir(filepath.Join(home, ".nerv"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".nerv/io.nerv.magi-nerv-web.sha256"), []byte(pin), 0600); err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, "scripts"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"nerv-self-deploy.sh", "self_deploy_guard.py"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "scripts", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, "scripts", name), data, 0755); err != nil {
			t.Fatal(err)
		}
	}
	// Detached children have no wait handle. Record the unmodified script's exit status.
	const probe = "#!/bin/sh\n[ -z \"$NERV_LAUNCHD_WRAPPER_SHA256\" ] || exit 2\nscripts/nerv-self-deploy.sh check-service \"$@\"\nrc=$?\necho check-service exit=$rc\nexit $rc\n"
	if err := os.WriteFile(filepath.Join(repo, "scripts/probe.sh"), []byte(probe), 0755); err != nil {
		t.Fatal(err)
	}
	var sha string
	for _, args := range [][]string{{"init", "-q"}, {"add", "scripts"}, {"-c", "user.name=test", "-c", "user.email=test@localhost", "commit", "-qm", "preflight fixture"}, {"rev-parse", "HEAD"}} {
		out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
		sha = strings.TrimSpace(string(out))
	}
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil).WithRepositoryPorts(gitrepo.Local()).WithDeploymentTier("hybrid-zones").WithRepos(map[string]string{"demo": repo})
	svc.stateRoot = t.TempDir()
	ctx := context.Background()
	const id, ms = "REL-PREFLIGHT", "post-prod-self-deploy"
	rel := delivery.Release{ReleaseID: id, TargetRepoID: "demo", Version: "v1.2.3", Zone: zone.Secure,
		Title: "Detached preflight", FreezeDate: "2026-12-07", ReleaseDate: "2026-12-08",
		Deployment: delivery.DeploymentPlan{Environment: delivery.EnvStaging, Strategy: delivery.StrategyRolling, CandidateSHA: sha, RollbackRef: "v1.2.2"},
		TestSchedule: []delivery.TestMilestone{{MilestoneID: ms, Title: "Preflight", Script: "scripts/probe.sh",
			ScriptArgs: []string{"--service-label", "io.nerv.magi-nerv-web", "--bin-dir", bin},
			Detached:   true, PlannedDate: "2026-12-07", Status: delivery.MilestonePending}}}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RunReleaseScriptMilestone(ctx, id, ms, true); err != nil {
		t.Fatal(err)
	}
	logPath := svc.scriptReceiptPath(id, ms) + ".log"
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
		data, _ := os.ReadFile(logPath)
		if strings.Contains(string(data), "verified gui/") && strings.Contains(string(data), "via magi-nerv-web@"+pin+" -> "+filepath.Join(bin, "nerv-web")) &&
			strings.Contains(string(data), "check-service exit=0\n") {
			t.Log(strings.TrimSpace(string(data)))
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	data, _ := os.ReadFile(logPath)
	t.Fatalf("detached check-service did not verify: %s", data)
}

func TestReconcileAllScriptReceiptsAndAutoPromote(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	repoDir := t.TempDir()
	scriptDir := filepath.Join(repoDir, "scripts")
	if err := os.MkdirAll(scriptDir, 0o755); err != nil {
		t.Fatalf("mkdir scripts: %v", err)
	}
	if err := os.WriteFile(filepath.Join(scriptDir, "self-deploy.sh"), []byte("#!/usr/bin/env bash\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write self-deploy.sh: %v", err)
	}

	svc := NewService(st, nil).WithRepositoryPorts(gitrepo.Local()).WithDeploymentTier("hybrid-zones").WithRepos(map[string]string{"demo": repoDir})
	svc.stateRoot = t.TempDir()
	svc.WithProjects(map[string]delivery.Project{
		"st-post": {
			BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "st-post",
			Name:               "Post-Prod",
			Zone:               zone.Secure,
			RepoID:             "demo",
			DefaultEnvironment: delivery.EnvPostRelease,
			DefaultStrategy:    delivery.StrategyRolling,
			DeploymentMode:     "record",
			Milestones: []delivery.ProjectMilestoneSpec{
				{MilestoneID: "self-deploy", Title: "Self Deploy", Mode: "script", Script: "scripts/self-deploy.sh", Detached: true},
			},
		},
	})

	const sha = "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"
	rel := delivery.Release{
		ReleaseID:    "REL-RECONCILE-1",
		ProjectID:    "st-post",
		TargetIDs:    []string{"st-post"},
		TargetRepoID: "demo",
		Version:      "v1.3.0",
		Title:        "Reconcile All Test",
		Zone:         zone.Secure,
		FreezeDate:   "2026-12-07",
		ReleaseDate:  "2026-12-08",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "self-deploy", StageID: "st-post", Title: "Self Deploy", Script: "scripts/self-deploy.sh", Detached: true, PlannedDate: "2026-12-07", Status: delivery.MilestoneRunning},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvPostRelease,
			Strategy:     delivery.StrategyRolling,
			CandidateSHA: sha,
			RollbackRef:  "v1.2.9",
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	// Write a detached receipt in nerv-self-deploy.sh format (with log_tail & error fields).
	receiptPath := svc.scriptReceiptPath("REL-RECONCILE-1", "self-deploy")
	if err := os.MkdirAll(filepath.Dir(receiptPath), 0o700); err != nil {
		t.Fatalf("mkdir receipts: %v", err)
	}
	receiptJSON := `{"release_id":"REL-RECONCILE-1","milestone_id":"self-deploy","candidate_sha":"` + sha + `","status":"passed","summary":"self-deploy passed (version=v1.3.0)","log_tail":"Step 5/5: healthz ok"}`
	if err := os.WriteFile(receiptPath, []byte(receiptJSON), 0o600); err != nil {
		t.Fatalf("write receipt: %v", err)
	}

	// RecoverReleaseTests should reconcile the receipt and auto-promote the post-release stage to released.
	if err := svc.RecoverReleaseTests(ctx); err != nil {
		t.Fatalf("RecoverReleaseTests: %v", err)
	}
	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatalf("ListReleases: %v", err)
	}
	got := rels["REL-RECONCILE-1"]
	if got.TestSchedule[0].Status != delivery.MilestonePassed || got.TestSchedule[0].VerifiedSHA != sha {
		t.Fatalf("expected self-deploy reconciled to passed, got %+v", got.TestSchedule[0])
	}
	var hasLogTail bool
	for _, ev := range got.TestSchedule[0].Evidence {
		if ev.Name == "output" && strings.Contains(ev.Value, "healthz ok") {
			hasLogTail = true
		}
	}
	if !hasLogTail {
		t.Fatalf("expected log_tail captured in output evidence, got %+v", got.TestSchedule[0].Evidence)
	}
	if got.StageStates["st-post"] != delivery.ReleaseReleased || got.State != delivery.ReleaseReleased {
		t.Fatalf("expected post-release stage auto-promoted to released, stage=%q state=%q", got.StageStates["st-post"], got.State)
	}
	if _, statErr := os.Stat(receiptPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected receipt file removed after reconciliation, statErr=%v", statErr)
	}
}

func TestReconcileScriptReceipt_DefendsAgainstInProgressWrite(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := NewService(st, nil).WithRepositoryPorts(gitrepo.Local()).WithDeploymentTier("hybrid-zones")
	svc.stateRoot = t.TempDir()

	const sha = "cccccccccccccccccccccccccccccccccccccccc"
	rel := delivery.Release{
		ReleaseID:    "REL-INPROGRESS-1",
		TargetRepoID: "demo",
		Version:      "v1.3.1",
		Title:        "Receipt In-Progress Defense",
		Zone:         zone.Secure,
		FreezeDate:   "2026-12-09",
		ReleaseDate:  "2026-12-09",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "det-ms", Title: "Detached Script", Script: "scripts/det.sh", Detached: true, PlannedDate: "2026-12-09", Status: delivery.MilestoneRunning},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			CandidateSHA: sha,
			RollbackRef:  "v1.3.0",
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	receiptPath := svc.scriptReceiptPath("REL-INPROGRESS-1", "det-ms")
	if err := os.MkdirAll(filepath.Dir(receiptPath), 0o700); err != nil {
		t.Fatalf("mkdir receipts: %v", err)
	}

	// 1. Fresh 0-byte file (non-atomic redirect just created it): should defer without error.
	if err := os.WriteFile(receiptPath, nil, 0o600); err != nil {
		t.Fatalf("write empty receipt: %v", err)
	}
	if _, reconciled, err := svc.ReconcileScriptReceipt(ctx, "REL-INPROGRESS-1", "det-ms"); err != nil || reconciled {
		t.Fatalf("fresh empty receipt should defer cleanly, got reconciled=%v err=%v", reconciled, err)
	}

	// 2. Fresh truncated JSON (mid-write): should defer without error.
	if err := os.WriteFile(receiptPath, []byte(`{"release_id":"REL-INPROGRESS-1","status":"pas`), 0o600); err != nil {
		t.Fatalf("write partial receipt: %v", err)
	}
	if _, reconciled, err := svc.ReconcileScriptReceipt(ctx, "REL-INPROGRESS-1", "det-ms"); err != nil || reconciled {
		t.Fatalf("fresh truncated receipt should defer cleanly, got reconciled=%v err=%v", reconciled, err)
	}

	// 3. Stale truncated JSON (older than grace window): should surface parse error.
	stale := time.Now().Add(-5 * time.Second)
	if err := os.Chtimes(receiptPath, stale, stale); err != nil {
		t.Fatalf("chtimes stale receipt: %v", err)
	}
	if _, reconciled, err := svc.ReconcileScriptReceipt(ctx, "REL-INPROGRESS-1", "det-ms"); err == nil || reconciled {
		t.Fatalf("stale truncated receipt must return error, got reconciled=%v err=%v", reconciled, err)
	}

	// 4. Fresh genuinely malformed JSON (syntax error, not EOF): should surface parse error immediately.
	if err := os.WriteFile(receiptPath, []byte(`{bad-json}`), 0o600); err != nil {
		t.Fatalf("write malformed receipt: %v", err)
	}
	if _, reconciled, err := svc.ReconcileScriptReceipt(ctx, "REL-INPROGRESS-1", "det-ms"); err == nil || reconciled {
		t.Fatalf("malformed receipt must return error immediately, got reconciled=%v err=%v", reconciled, err)
	}

	// 5. Complete valid JSON: reconciles to passed and removes receipt file.
	valid := `{"release_id":"REL-INPROGRESS-1","milestone_id":"det-ms","candidate_sha":"` + sha + `","status":"passed","summary":"atomic ok"}`
	if err := os.WriteFile(receiptPath, []byte(valid), 0o600); err != nil {
		t.Fatalf("write valid receipt: %v", err)
	}
	got, reconciled, err := svc.ReconcileScriptReceipt(ctx, "REL-INPROGRESS-1", "det-ms")
	if err != nil || !reconciled || got.TestSchedule[0].Status != delivery.MilestonePassed {
		t.Fatalf("expected valid receipt reconciled to passed, reconciled=%v err=%v ms=%+v", reconciled, err, got.TestSchedule[0])
	}
}

func newScriptReleaseTestService(t *testing.T, scriptRelPath, scriptBody string) (*Service, string) {
	t.Helper()
	repoDir := t.TempDir()
	fullScriptPath := filepath.Join(repoDir, filepath.FromSlash(scriptRelPath))
	if err := os.MkdirAll(filepath.Dir(fullScriptPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullScriptPath, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}
	var sha string
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"add", "."},
		{"-c", "user.name=test", "-c", "user.email=test@localhost", "commit", "-qm", "init"},
		{"rev-parse", "HEAD"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repoDir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
		sha = strings.TrimSpace(string(out))
	}

	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil).WithRepositoryPorts(gitrepo.Local()).
		WithDeploymentTier("hybrid-zones").
		WithRepos(map[string]string{"demo": repoDir})
	svc.stateRoot = t.TempDir()
	return svc, sha
}

func TestRecoverReleaseTests_RunsPendingLocalScriptOnceAndRespectsUpstreamBlock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	counterFile := filepath.Join(t.TempDir(), "script-runs.log")
	scriptBody := "#!/usr/bin/env bash\nset -euo pipefail\necho run >> " + counterFile + "\necho linux-download-check ok\n"
	svc, sha := newScriptReleaseTestService(t, "scripts/linux-download-check.sh", scriptBody)

	// Register two stages: st-stg (root) and st-prod (depends on st-stg).
	if _, err := svc.UpsertProject(ctx, delivery.Project{
		BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "st-stg", Name: "Staging", RepoID: "demo", Zone: zone.Secure,
		DefaultEnvironment: delivery.EnvStaging, DefaultStrategy: delivery.StrategyRolling,
		Milestones: []delivery.ProjectMilestoneSpec{
			{MilestoneID: "linux-download-check", Title: "Linux Download Check", Mode: "script", Script: "scripts/linux-download-check.sh"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpsertProject(ctx, delivery.Project{
		BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "st-prod", Name: "Production", RepoID: "demo", Zone: zone.Secure,
		DefaultEnvironment: delivery.EnvProduction, DefaultStrategy: delivery.StrategyRolling,
		UpstreamTargets: []string{"st-stg"},
		Milestones: []delivery.ProjectMilestoneSpec{
			{MilestoneID: "prod-script-check", Title: "Prod Script Check", Mode: "script", Script: "scripts/linux-download-check.sh"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	rel := delivery.Release{
		ReleaseID:      "REL-SCRIPT-RECOVER-1",
		ProjectID:      "st-stg",
		TargetIDs:      []string{"st-stg", "st-prod"},
		StageUpstreams: map[string][]string{"st-prod": {"st-stg"}},
		TargetRepoID:   "demo",
		Version:        "v1.4.0",
		Title:          "Script Recovery Test",
		Zone:           zone.Secure,
		FreezeDate:     "2026-12-17",
		ReleaseDate:    "2026-12-17",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "linux-download-check", StageID: "st-stg", Title: "Linux Download Check", Script: "scripts/linux-download-check.sh", PlannedDate: "2026-12-17", Status: delivery.MilestonePending},
			{MilestoneID: "prod-script-check", StageID: "st-prod", Title: "Prod Script Check", Script: "scripts/linux-download-check.sh", PlannedDate: "2026-12-17", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			CandidateSHA: sha,
			RollbackRef:  "v1.3.9",
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	// 1. First RecoverReleaseTests runs unlocked st-stg script, skips upstream-blocked st-prod script.
	if err := svc.RecoverReleaseTests(ctx); err != nil {
		t.Fatalf("RecoverReleaseTests #1: %v", err)
	}
	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	got := rels["REL-SCRIPT-RECOVER-1"]
	if got.TestSchedule[0].Status != delivery.MilestonePassed {
		t.Fatalf("expected st-stg linux-download-check to pass after RecoverReleaseTests, got %+v", got.TestSchedule[0])
	}
	if got.TestSchedule[1].Status != delivery.MilestonePending {
		t.Fatalf("expected upstream-blocked st-prod script to remain pending, got %+v", got.TestSchedule[1])
	}

	// 2. Second RecoverReleaseTests must be idempotent (must not re-run passed script).
	if err := svc.RecoverReleaseTests(ctx); err != nil {
		t.Fatalf("RecoverReleaseTests #2: %v", err)
	}
	rawCount, err := os.ReadFile(counterFile)
	if err != nil {
		t.Fatalf("read counter file: %v", err)
	}
	if runs := len(strings.Split(strings.TrimSpace(string(rawCount)), "\n")); runs != 1 {
		t.Fatalf("expected script to run exactly once across repeated RecoverReleaseTests, got %d (%q)", runs, string(rawCount))
	}
}

func TestStartReleaseTestsWithOptions_RunsLocalScriptWhenWorkflowDispatchFails(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, sha := newScriptReleaseTestService(t, "scripts/linux-download-check.sh", "#!/usr/bin/env bash\necho ok\n")

	if _, err := svc.UpsertProject(ctx, delivery.Project{
		BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "st-stg", Name: "Staging", RepoID: "demo", Zone: zone.Secure,
		CIConnector:        "missing-ci-conn",
		DefaultEnvironment: delivery.EnvStaging, DefaultStrategy: delivery.StrategyRolling,
	}); err != nil {
		t.Fatal(err)
	}

	rel := delivery.Release{
		ReleaseID:    "REL-SCRIPT-WF-FAIL-1",
		ProjectID:    "st-stg",
		TargetIDs:    []string{"st-stg"},
		TargetRepoID: "demo",
		Version:      "v1.4.1",
		Title:        "Workflow Fail Does Not Block Script",
		Zone:         zone.Secure,
		FreezeDate:   "2026-12-17",
		ReleaseDate:  "2026-12-17",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ci-dispatch", StageID: "st-stg", Title: "CI Dispatch", Workflow: "ci.yml", Trigger: "dispatch", PlannedDate: "2026-12-17", Status: delivery.MilestonePending},
			{MilestoneID: "linux-download-check", StageID: "st-stg", Title: "Linux Download Check", Script: "scripts/linux-download-check.sh", PlannedDate: "2026-12-17", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			CandidateSHA: sha,
			RollbackRef:  "v1.4.0",
			Connector:    "other-ci-conn",
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	startErr := svc.StartReleaseTestsWithOptions(ctx, "REL-SCRIPT-WF-FAIL-1", ReleaseTestStartOptions{})
	if startErr == nil {
		t.Fatal("expected StartReleaseTestsWithOptions to return workflow dispatch error")
	}
	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	got := rels["REL-SCRIPT-WF-FAIL-1"]
	if got.TestSchedule[1].Status != delivery.MilestonePassed {
		t.Fatalf("expected independent local script milestone to pass despite workflow dispatch failure, got %+v", got.TestSchedule[1])
	}
}

func TestReconcileScriptReceipt_FailedReceiptWithMismatchedSHATransitionsRunningToFailed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := NewService(st, nil).WithRepositoryPorts(gitrepo.Local()).WithDeploymentTier("hybrid-zones")
	svc.stateRoot = t.TempDir()

	const (
		candSHA  = "66fd2df4803da2d8fb8816729ca5ea8c9ca9c34b"
		otherSHA = "113fade9aade347942fc2b33791fc0c54a526b47"
	)
	rel := delivery.Release{
		ReleaseID:    "REL-SCRIPT-FAIL-RECONCILE",
		TargetRepoID: "demo",
		Version:      "v0.10.81",
		Title:        "Failed Detached Receipt Reconcile",
		Zone:         zone.Secure,
		FreezeDate:   "2026-12-24",
		ReleaseDate:  "2026-12-24",
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID: "post-prod-self-deploy",
				Title:       "Self Deploy",
				Script:      "scripts/nerv-self-deploy.sh",
				Detached:    true,
				PlannedDate: "2026-12-24",
				Status:      delivery.MilestoneRunning,
			},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvProduction,
			Strategy:     delivery.StrategyRolling,
			CandidateSHA: candSHA,
			RollbackRef:  "v0.10.80",
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	receiptPath := svc.scriptReceiptPath("REL-SCRIPT-FAIL-RECONCILE", "post-prod-self-deploy")
	if err := os.MkdirAll(filepath.Dir(receiptPath), 0o700); err != nil {
		t.Fatalf("mkdir receipts: %v", err)
	}

	// 1. A passed receipt with a mismatched candidate_sha MUST still be rejected.
	badPass := `{"release_id":"REL-SCRIPT-FAIL-RECONCILE","milestone_id":"post-prod-self-deploy","candidate_sha":"` + otherSHA + `","status":"passed","summary":"wrong sha"}`
	if err := os.WriteFile(receiptPath, []byte(badPass), 0o600); err != nil {
		t.Fatalf("write badPass: %v", err)
	}
	if _, reconciled, err := svc.ReconcileScriptReceipt(ctx, "REL-SCRIPT-FAIL-RECONCILE", "post-prod-self-deploy"); err == nil || reconciled {
		t.Fatalf("passed receipt with mismatched SHA must be rejected, got reconciled=%v err=%v", reconciled, err)
	}

	// 2. A failed receipt with mismatched HEAD SHA MUST transition running -> failed and preserve error evidence.
	failedRcpt := `{"release_id":"REL-SCRIPT-FAIL-RECONCILE","milestone_id":"post-prod-self-deploy","candidate_sha":"` + otherSHA + `","status":"failed","error":"HEAD does not match candidate_sha","log_tail":"Local HEAD after pull: ` + otherSHA + `"}`
	if err := os.WriteFile(receiptPath, []byte(failedRcpt), 0o600); err != nil {
		t.Fatalf("write failedRcpt: %v", err)
	}
	updated, count, err := svc.ReconcileReleaseScriptReceipts(ctx, "REL-SCRIPT-FAIL-RECONCILE")
	if err != nil {
		t.Fatalf("ReconcileReleaseScriptReceipts: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 reconciled receipt, got %d", count)
	}
	ms := updated.TestSchedule[0]
	if ms.Status != delivery.MilestoneFailed {
		t.Fatalf("expected milestone status failed, got %s", ms.Status)
	}
	if _, statErr := os.Stat(receiptPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected receipt file removed after reconcile, statErr=%v", statErr)
	}
	hasErrEvidence := false
	for _, ev := range ms.Evidence {
		if strings.Contains(ev.Value, "HEAD does not match candidate_sha") {
			hasErrEvidence = true
			break
		}
	}
	if !hasErrEvidence {
		t.Fatalf("expected error summary in evidence, got %+v", ms.Evidence)
	}
}

func TestSelfDeployScript_SupportsReleaseBranchDryRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	scriptAbs, err := filepath.Abs(filepath.Join("..", "..", "scripts", "nerv-self-deploy.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(scriptAbs); err != nil {
		t.Skipf("nerv-self-deploy.sh not found at %s: %v", scriptAbs, err)
	}

	tmp := t.TempDir()
	originDir := filepath.Join(tmp, "origin.git")
	workDir := filepath.Join(tmp, "work")
	runGit := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}

	if err := os.MkdirAll(originDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(originDir, "init", "--bare", "-b", "main")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(workDir, "init", "-b", "main")
	runGit(workDir, "remote", "add", "origin", originDir)
	if err := os.WriteFile(filepath.Join(workDir, "README.md"), []byte("main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(workDir, "add", ".")
	runGit(workDir, "commit", "-m", "init main")
	runGit(workDir, "push", "-u", "origin", "main")

	// Create dedicated release branch with a new commit not on main.
	runGit(workDir, "checkout", "-b", "release/v0.10.81")
	if err := os.WriteFile(filepath.Join(workDir, "release.txt"), []byte("v0.10.81\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(workDir, "add", ".")
	runGit(workDir, "commit", "-m", "release v0.10.81")
	relSHA := runGit(workDir, "rev-parse", "HEAD")
	runGit(workDir, "push", "-u", "origin", "release/v0.10.81")

	// Switch working copy back to main (simulating production repo still on main before back-merge).
	runGit(workDir, "checkout", "main")

	receiptPath := filepath.Join(tmp, "receipt.json")
	stateDir := filepath.Join(tmp, "self-deploy-state")
	cmd := exec.CommandContext(ctx, "bash", scriptAbs, "run", "--dry-run")
	cmd.Env = append(os.Environ(),
		"NERV_SELF_DEPLOY_DIR="+stateDir,
		"NERV_RELEASE_ID=REL-2026.12.24-v0.10.81",
		"NERV_MILESTONE_ID=post-prod-self-deploy",
		"NERV_VERSION=v0.10.81",
		"NERV_RELEASE_BRANCH=release/v0.10.81",
		"NERV_CANDIDATE_SHA="+relSHA,
		"NERV_REPO_DIR="+workDir,
		"NERV_BINARY_PATH="+filepath.Join(tmp, "bin", "nerv"),
		"NERV_RECEIPT_PATH="+receiptPath,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("nerv-self-deploy.sh dry-run on release branch failed: %v\n%s", err, string(out))
	}
	raw, err := os.ReadFile(receiptPath)
	if err != nil {
		t.Fatalf("read receipt: %v", err)
	}
	var rcpt ScriptMilestoneReceipt
	if err := json.Unmarshal(raw, &rcpt); err != nil {
		t.Fatalf("unmarshal receipt: %v\n%s", err, string(raw))
	}
	if rcpt.Status != "passed" || rcpt.CandidateSHA != relSHA || !rcpt.DryRun || rcpt.Deploy != nil {
		t.Fatalf("expected passed receipt for %s, got %+v", relSHA, rcpt)
	}
}
