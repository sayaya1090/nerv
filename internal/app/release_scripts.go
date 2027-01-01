package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	// ErrReleaseRemoteFetchFailed indicates fetching the configured remote target branch failed
	// (distinct from ErrReleaseCandidateMismatch where the remote was reachable but did not contain the candidate SHA).
	ErrReleaseRemoteFetchFailed = errors.New("release remote fetch failed")
	// ErrReleaseCandidateMismatch indicates the candidate SHA is missing from or not an ancestor of
	// the fetched remote target branch.
	ErrReleaseCandidateMismatch = errors.New("release candidate SHA mismatch")
)

// A later stage edit must never redirect a pinned restart script.
func pinnedScriptStage(rel delivery.Release, stageID string) bool {
	if rel.Policy == nil || rel.Policy.SelfDeployID == "" {
		return false
	}
	for _, m := range rel.TestSchedule {
		if m.MilestoneID == rel.Policy.SelfDeployID {
			return m.StageID == stageID
		}
	}
	return false
}

func (s *Service) resolveReleaseRepoID(rel delivery.Release, stageID string) string {
	if pinnedScriptStage(rel, stageID) {
		return rel.TargetRepoID
	}
	if strings.TrimSpace(stageID) != "" {
		if proj, ok := s.GetProject(stageID, rel.Zone); ok && strings.TrimSpace(proj.RepoID) != "" {
			return strings.TrimSpace(proj.RepoID)
		}
	}
	if strings.TrimSpace(rel.TargetRepoID) != "" {
		return strings.TrimSpace(rel.TargetRepoID)
	}
	if strings.TrimSpace(rel.ProjectID) != "" {
		if proj, ok := s.GetProject(rel.ProjectID, rel.Zone); ok && strings.TrimSpace(proj.RepoID) != "" {
			return strings.TrimSpace(proj.RepoID)
		}
	}
	for _, tid := range rel.TargetIDs {
		if proj, ok := s.GetProject(tid, rel.Zone); ok && strings.TrimSpace(proj.RepoID) != "" {
			return strings.TrimSpace(proj.RepoID)
		}
	}
	if ids := s.ConfiguredRepoIDs(rel.Zone); len(ids) == 1 {
		return ids[0]
	}
	return ""
}

func (s *Service) resolveReleaseDefaultBranch(ctx context.Context, rel delivery.Release, stageID, sourceRepo string) string {
	if pinnedScriptStage(rel, stageID) {
		return rel.BaseBranch
	}
	if repoID := s.resolveReleaseRepoID(rel, stageID); repoID != "" && rel.Zone == zone.Secure {
		if br := s.repoDefaultBranch(ctx, repoID, "", rel.Zone); br != "" {
			return br
		}
	}
	if out, err := s.repository.Checkout.OriginBranch(ctx, sourceRepo); err == nil {
		if br := strings.TrimPrefix(strings.TrimSpace(out), "origin/"); br != "" && br != "HEAD" {
			return br
		}
	}
	if out, err := s.repository.Checkout.CurrentBranch(ctx, sourceRepo); err == nil {
		if br := strings.TrimSpace(out); br != "" && br != "HEAD" {
			return br
		}
	}
	return "main"
}

func (s *Service) resolveReleaseTargetBranch(ctx context.Context, rel delivery.Release, stageID, sourceRepo string) string {
	if relBranch := rel.EffectiveReleaseBranch(); relBranch != "" {
		return relBranch
	}
	return s.resolveReleaseDefaultBranch(ctx, rel, stageID, sourceRepo)
}

// resolveAndVerifyReleaseCandidate resolves candidate SHA in sourceRepo. When an `origin` remote is
// configured, it fetches the target branch into refs/remotes/origin/<branch> without modifying local
// branches or working-tree files, then verifies that candidate is contained in origin/<branch> history.
func (s *Service) resolveAndVerifyReleaseCandidate(ctx context.Context, rel delivery.Release, stageID, sourceRepo, candidate string) (string, error) {
	repo := s.repository.Read
	checkout := s.repository.Checkout
	if repo == nil || checkout == nil {
		return "", port.ErrRepositoryUnavailable
	}
	if rel.ReleaseBranch != "" {
		if rel.ReleaseBranch != rel.EffectiveReleaseBranch() {
			return "", fmt.Errorf("invalid release branch %q", rel.ReleaseBranch)
		}
		if err := rel.CheckBranchBinding(s.resolveReleaseRepoID(rel, stageID)); err != nil {
			return "", err
		}
	}
	remotes, err := repo.Remotes(ctx, sourceRepo)
	if err != nil {
		return "", err
	}
	remoteConfigured := slices.Contains(strings.Fields(remotes), "origin")
	targetBranch := ""
	if remoteConfigured {
		targetBranch = s.resolveReleaseTargetBranch(ctx, rel, stageID, sourceRepo)
		if err := checkout.FetchOrigin(ctx, sourceRepo, targetBranch); err != nil {
			return "", fmt.Errorf("%w: git fetch origin %s: %w", ErrReleaseRemoteFetchFailed, targetBranch, err)
		}
	}
	commit, err := repo.ResolveCommit(ctx, sourceRepo, candidate)
	if err != nil {
		if remoteConfigured {
			return "", fmt.Errorf("%w: candidate %s not found after fetching origin/%s: %w", ErrReleaseCandidateMismatch, candidate, targetBranch, err)
		}
		return "", fmt.Errorf("resolve candidate %s: %w", candidate, err)
	}

	if !delivery.ValidCommitRevision(commit) || !strings.HasPrefix(commit, strings.ToLower(candidate)) {
		return "", fmt.Errorf("%w: candidate %s does not identify commit %s", ErrReleaseCandidateMismatch, candidate, commit)
	}

	if remoteConfigured {
		remoteRef := "refs/remotes/origin/" + targetBranch
		if err := repo.CheckAncestor(ctx, sourceRepo, commit, remoteRef); err != nil {
			if errors.Is(err, port.ErrNotAncestor) {
				return "", fmt.Errorf("%w: commit %s is not contained in %s history", ErrReleaseCandidateMismatch, commit, remoteRef)
			}
			return "", fmt.Errorf("verify candidate %s ancestry in %s: %w", commit, remoteRef, err)
		}
	}
	return commit, nil
}

// ScriptMilestoneReceipt is an optional JSON receipt written by a detached script milestone
// to NERV_RECEIPT_PATH so completion survives parent server restarts.
type ScriptMilestoneReceipt struct {
	Head         string           `json:"sha,omitempty"`
	RolledBack   bool             `json:"rolled_back,omitempty"`
	DryRun       bool             `json:"dry_run,omitempty"`
	BackupDigest string           `json:"backup_manifest_sha256,omitempty"`
	Deploy       *selfDeploySteps `json:"self_deploy,omitempty"`
	ReleaseID    string           `json:"release_id"`
	MilestoneID  string           `json:"milestone_id"`
	CandidateSHA string           `json:"candidate_sha,omitempty"`
	Status       string           `json:"status"` // "passed" | "failed"
	Summary      string           `json:"summary,omitempty"`
	Error        string           `json:"error,omitempty"`
	Output       string           `json:"output,omitempty"`
	LogTail      string           `json:"log_tail,omitempty"`
	CompletedAt  string           `json:"completed_at,omitempty"`
}

func (s *Service) scriptReceiptsDir() string {
	if strings.TrimSpace(s.stateRoot) != "" {
		return filepath.Join(s.stateRoot, "script-receipts")
	}
	return filepath.Join(os.TempDir(), "nerv-script-receipts")
}

func (s *Service) scriptReceiptPath(releaseID, milestoneID string) string {
	safeRel := strings.NewReplacer("/", "_", "\\", "_", "..", "_").Replace(strings.TrimSpace(releaseID))
	safeMS := strings.NewReplacer("/", "_", "\\", "_", "..", "_").Replace(strings.TrimSpace(milestoneID))
	return filepath.Join(s.scriptReceiptsDir(), fmt.Sprintf("%s__%s.json", safeRel, safeMS))
}

func (s *Service) resolveReleaseRepoDir(rel delivery.Release, stageID string) string {
	if pinnedScriptStage(rel, stageID) {
		return s.ConfiguredRepoPath(rel.Zone, rel.TargetRepoID)
	}
	if strings.TrimSpace(stageID) != "" {
		if proj, ok := s.GetProject(stageID, rel.Zone); ok && strings.TrimSpace(proj.RepoID) != "" {
			if p := s.ConfiguredRepoPath(rel.Zone, proj.RepoID); p != "" {
				return p
			}
		}
	}
	if strings.TrimSpace(rel.TargetRepoID) != "" {
		if p := s.ConfiguredRepoPath(rel.Zone, rel.TargetRepoID); p != "" {
			return p
		}
	}
	if strings.TrimSpace(rel.ProjectID) != "" {
		if proj, ok := s.GetProject(rel.ProjectID, rel.Zone); ok && strings.TrimSpace(proj.RepoID) != "" {
			if p := s.ConfiguredRepoPath(rel.Zone, proj.RepoID); p != "" {
				return p
			}
		}
	}
	for _, tid := range rel.TargetIDs {
		if proj, ok := s.GetProject(tid, rel.Zone); ok && strings.TrimSpace(proj.RepoID) != "" {
			if p := s.ConfiguredRepoPath(rel.Zone, proj.RepoID); p != "" {
				return p
			}
		}
	}
	if ids := s.ConfiguredRepoIDs(rel.Zone); len(ids) == 1 {
		return s.ConfiguredRepoPath(rel.Zone, ids[0])
	}
	return ""
}

func resolveSafeRepoScript(repoDir, relScript string) (string, error) {
	if err := delivery.ValidateScriptPath(relScript); err != nil {
		return "", err
	}
	repoReal, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		return "", fmt.Errorf("resolve repository root %q: %w", repoDir, err)
	}
	candidate := filepath.Join(repoReal, filepath.FromSlash(strings.TrimSpace(relScript)))
	info, err := os.Stat(candidate)
	if err != nil {
		return "", fmt.Errorf("script %q not found: %w", relScript, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("script %q is a directory", relScript)
	}
	realScript, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", fmt.Errorf("resolve script %q: %w", relScript, err)
	}
	relCheck, err := filepath.Rel(repoReal, realScript)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) || filepath.IsAbs(relCheck) {
		return "", fmt.Errorf("script %q escapes repository root", relScript)
	}
	return realScript, nil
}

// RunReleaseScriptMilestone executes a configured repo-relative script milestone for a Release,
// injecting standard NERV_* release environment variables and persisting the outcome and output log.
func (s *Service) RunReleaseScriptMilestone(ctx context.Context, releaseID, milestoneID string, force bool) (delivery.Release, error) {
	return s.runReleaseScriptMilestone(ctx, releaseID, milestoneID, force, "")
}

func (s *Service) runReleaseScriptMilestone(ctx context.Context, releaseID, milestoneID string, force bool, rerunScope string) (delivery.Release, error) {
	cleanRel := strings.TrimSpace(releaseID)
	cleanMS := strings.TrimSpace(milestoneID)
	if cleanRel == "" || cleanMS == "" {
		return delivery.Release{}, errors.New("release_id and milestone_id are required")
	}

	snap, err := s.loadConsistentDeliverySnapshot(ctx)
	if err != nil {
		return delivery.Release{}, err
	}
	rel, ok := snap.releases[cleanRel]
	if !ok {
		return delivery.Release{}, fmt.Errorf("release %q not found", cleanRel)
	}
	if err := s.checkZoneAllowedByTier(rel.Zone); err != nil {
		return delivery.Release{}, err
	}
	if !rel.State.CanDeploy() {
		return delivery.Release{}, fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, cleanRel, rel.State)
	}

	idx := -1
	for i := range rel.TestSchedule {
		if rel.TestSchedule[i].MilestoneID == cleanMS {
			idx = i
			break
		}
	}
	if idx < 0 {
		return delivery.Release{}, fmt.Errorf("milestone %q not found in release %s", cleanMS, cleanRel)
	}
	m := rel.TestSchedule[idx]
	if rerunScope != "" && (m.Status != delivery.MilestoneFailed || verificationScope(rel, m) != rerunScope) {
		return delivery.Release{}, ErrInvalidReleaseState
	}
	if strings.TrimSpace(m.Script) == "" {
		return delivery.Release{}, fmt.Errorf("milestone %q is not a script milestone", cleanMS)
	}
	if m.StageID != "" && rel.StageBlockedByUpstream(m.StageID) {
		return delivery.Release{}, fmt.Errorf("%w: 선행 스테이지가 배포 완료되기 전에는 %s 스크립트 마일스톤을 실행할 수 없습니다", ErrInvalidReleaseState, m.StageID)
	}
	if rel.Policy != nil && rel.Policy.ObservationSource == "script:"+cleanMS {
		if required, err := stageDeploymentDependency(rel, m); err != nil || !required {
			return delivery.Release{}, fmt.Errorf("%w: observation requires the current deployment", errSelfDeployPending)
		}
	}
	// Duplicate run guard unless forced.
	if !force {
		// Startup scans for pending checks must never retry a failed deployment.
		if selfDeployment(rel, m) && (m.Status == delivery.MilestoneFailed || m.Status == delivery.MilestoneWaived) {
			return rel, nil
		}
		if m.Status == delivery.MilestoneRunning {
			return rel, nil
		}
		if m.Status == delivery.MilestonePassed && (strings.TrimSpace(rel.Deployment.CandidateSHA) == "" || strings.EqualFold(strings.TrimSpace(m.VerifiedSHA), strings.TrimSpace(rel.Deployment.CandidateSHA))) {
			return rel, nil
		}
	}

	repoDir := s.resolveReleaseRepoDir(rel, m.StageID)
	if repoDir == "" {
		return delivery.Release{}, fmt.Errorf("could not resolve local repository directory for release %s", cleanRel)
	}
	sourceRepo := repoDir
	candidate := strings.TrimSpace(rel.Deployment.CandidateSHA)
	if len(candidate) < 7 || len(candidate) > 64 || strings.Trim(candidate, "0123456789abcdefABCDEF") != "" {
		return delivery.Release{}, errors.New("script test requires a candidate commit SHA")
	}
	commit, err := s.resolveAndVerifyReleaseCandidate(ctx, rel, m.StageID, sourceRepo, candidate)
	if err != nil {
		return delivery.Release{}, err
	}
	tree, err := s.repository.Checkout.CheckoutCandidate(ctx, sourceRepo, commit)
	if err != nil {
		return delivery.Release{}, fmt.Errorf("checkout candidate %s: %w", candidate, err)
	}
	repoDir = tree.Path()
	cleanup := true
	defer func() {
		if cleanup {
			if err := tree.Remove(context.WithoutCancel(ctx)); err != nil {
				log.Printf("remove test worktree %s: %v", repoDir, err)
			}
		}
	}()
	absScript, err := resolveSafeRepoScript(repoDir, m.Script)
	if err != nil {
		return delivery.Release{}, err
	}

	receiptPath := s.scriptReceiptPath(cleanRel, cleanMS)
	if err := os.MkdirAll(filepath.Dir(receiptPath), 0o700); err != nil {
		return delivery.Release{}, fmt.Errorf("prepare script receipt dir: %w", err)
	}
	_ = os.Remove(receiptPath)

	// Mark running before executing.
	runningRel, err := s.recordScriptMilestoneState(ctx, cleanRel, cleanMS, delivery.MilestoneRunning, candidate, []delivery.TestEvidence{
		{Name: "script", Value: m.Script + " (running)"},
		{Name: "receipt_path", Value: receiptPath},
	})
	if err != nil {
		return delivery.Release{}, err
	}

	env := append(os.Environ(),
		"NERV_RELEASE_ID="+rel.ReleaseID,
		"NERV_VERSION="+rel.Version,
		"NERV_STAGE_ID="+m.StageID,
		"NERV_MILESTONE_ID="+m.MilestoneID,
		"NERV_CANDIDATE_SHA="+strings.TrimSpace(rel.Deployment.CandidateSHA),
		"NERV_ROLLBACK_REF="+strings.TrimSpace(rel.Deployment.RollbackRef),
		"NERV_RELEASE_BRANCH="+rel.EffectiveReleaseBranch(),
		"NERV_BASE_BRANCH="+rel.EffectiveBaseBranch(),
		"NERV_REPO_DIR="+repoDir,
		"NERV_SOURCE_REPO_DIR="+sourceRepo,
		"NERV_RECEIPT_PATH="+receiptPath,
	)

	makeCmd := func(cmdCtx context.Context) *exec.Cmd {
		var cmd *exec.Cmd
		info, statErr := os.Stat(absScript)
		if statErr == nil && info.Mode()&0o111 != 0 {
			if cmdCtx != nil {
				cmd = exec.CommandContext(cmdCtx, absScript, m.ScriptArgs...)
			} else {
				cmd = exec.Command(absScript, m.ScriptArgs...)
			}
		} else {
			args := append([]string{absScript}, m.ScriptArgs...)
			if cmdCtx != nil {
				cmd = exec.CommandContext(cmdCtx, "/bin/sh", args...)
			} else {
				cmd = exec.Command("/bin/sh", args...)
			}
		}
		cmd.Dir = repoDir
		cmd.Env = env
		return cmd
	}

	if m.Detached {
		child := makeCmd(nil)
		// The wrapper owns cleanup even across a NERV restart.
		args := tree.DetachedWrapper()
		cmd := exec.Command("/bin/sh", append(args, child.Args...)...)
		cmd.Dir, cmd.Env = child.Dir, child.Env
		setDetachedProcAttr(cmd)
		logPath := receiptPath + ".log"
		if lf, lErr := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); lErr == nil {
			cmd.Stdout = lf
			cmd.Stderr = lf
			defer lf.Close()
		}
		if startErr := cmd.Start(); startErr != nil {
			return s.recordScriptMilestoneState(ctx, cleanRel, cleanMS, delivery.MilestoneFailed, candidate, []delivery.TestEvidence{
				{Name: "script", Value: fmt.Sprintf("detached start failed: %v", startErr)},
			})
		}
		cleanup = false
		_ = cmd.Process.Release()
		return runningRel, nil
	}

	runCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := makeCmd(runCtx)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	runErr := cmd.Run()

	outStr := strings.TrimSpace(buf.String())
	if len(outStr) > 4000 {
		outStr = "...(truncated)\n" + outStr[len(outStr)-4000:]
	}
	evs := []delivery.TestEvidence{}
	if runErr != nil {
		evs = append(evs, delivery.TestEvidence{Name: "script", Value: fmt.Sprintf("failed: %v", runErr)})
		if outStr != "" {
			evs = append(evs, delivery.TestEvidence{Name: "output", Value: outStr})
		}
		return s.recordScriptMilestoneState(ctx, cleanRel, cleanMS, delivery.MilestoneFailed, candidate, evs)
	}
	evs = append(evs, delivery.TestEvidence{Name: "script", Value: "passed (exit 0)"})
	if outStr != "" {
		evs = append(evs, delivery.TestEvidence{Name: "output", Value: outStr})
	}
	updated, recErr := s.recordScriptMilestoneState(ctx, cleanRel, cleanMS, delivery.MilestonePassed, candidate, evs)
	return updated, recErr
}

const scriptReceiptWriteGrace = 2 * time.Second

func isInProgressReceiptWrite(receiptPath string, parseErr error) bool {
	if parseErr != nil {
		var synErr *json.SyntaxError
		if !errors.Is(parseErr, io.ErrUnexpectedEOF) &&
			(!errors.As(parseErr, &synErr) || !strings.Contains(synErr.Error(), "unexpected end of JSON input")) {
			return false
		}
	}
	info, err := os.Stat(receiptPath)
	if err != nil {
		return false
	}
	return time.Since(info.ModTime()) < scriptReceiptWriteGrace
}

// ReconcileScriptReceipt checks NERV_RECEIPT_PATH for a detached script milestone and
// updates the milestone status to passed/failed when a matching receipt is present.
func (s *Service) ReconcileScriptReceipt(ctx context.Context, releaseID, milestoneID string) (delivery.Release, bool, error) {
	receiptPath := s.scriptReceiptPath(releaseID, milestoneID)
	raw, err := os.ReadFile(receiptPath)
	if err != nil {
		if os.IsNotExist(err) {
			return delivery.Release{}, false, nil
		}
		return delivery.Release{}, false, err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		if isInProgressReceiptWrite(receiptPath, nil) {
			return delivery.Release{}, false, nil
		}
		return delivery.Release{}, false, fmt.Errorf("parse script receipt: unexpected end of JSON input")
	}
	var rcpt ScriptMilestoneReceipt
	if err := json.Unmarshal(trimmed, &rcpt); err != nil {
		if isInProgressReceiptWrite(receiptPath, err) {
			return delivery.Release{}, false, nil
		}
		return delivery.Release{}, false, fmt.Errorf("parse script receipt: %w", err)
	}
	if strings.TrimSpace(rcpt.ReleaseID) != "" && rcpt.ReleaseID != strings.TrimSpace(releaseID) {
		return delivery.Release{}, false, nil
	}
	if strings.TrimSpace(rcpt.MilestoneID) != "" && rcpt.MilestoneID != strings.TrimSpace(milestoneID) {
		return delivery.Release{}, false, nil
	}
	status := delivery.MilestoneFailed
	if strings.EqualFold(strings.TrimSpace(rcpt.Status), "passed") {
		status = delivery.MilestonePassed
	}
	evs := []delivery.TestEvidence{{Name: "script", Value: firstNonEmptyString(rcpt.Summary, rcpt.Error, string(status))}}
	if outVal := strings.TrimSpace(firstNonEmptyString(rcpt.Output, rcpt.LogTail)); outVal != "" {
		evs = append(evs, delivery.TestEvidence{Name: "output", Value: outVal})
	}
	updated, err := s.recordScriptResult(ctx, releaseID, milestoneID, status, strings.TrimSpace(rcpt.CandidateSHA), evs, &rcpt)
	if err != nil {
		return delivery.Release{}, false, err
	}
	_ = os.Remove(receiptPath)
	return updated, true, nil
}

// ReconcileReleaseScriptReceipts checks all running script milestones for a single release,
// reconciles any completed detached receipts, and auto-promotes eligible non-prod/post-release stages.
func (s *Service) ReconcileReleaseScriptReceipts(ctx context.Context, releaseID string) (delivery.Release, int, error) {
	cleanRel := strings.TrimSpace(releaseID)
	if cleanRel == "" {
		return delivery.Release{}, 0, nil
	}
	snap, err := s.loadConsistentDeliverySnapshot(ctx)
	if err != nil {
		return delivery.Release{}, 0, err
	}
	rel, ok := snap.releases[cleanRel]
	if !ok || !rel.State.CanUpdateMilestones() {
		return rel, 0, nil
	}
	reconciled := 0
	var errs []error
	for _, m := range rel.TestSchedule {
		if strings.TrimSpace(m.Script) == "" || m.Status != delivery.MilestoneRunning {
			continue
		}
		updated, ok, rErr := s.ReconcileScriptReceipt(ctx, cleanRel, m.MilestoneID)
		if rErr != nil {
			errs = append(errs, fmt.Errorf("%s/%s: %w", cleanRel, m.MilestoneID, rErr))
			continue
		}
		if ok {
			rel = updated
			reconciled++
		}
	}
	if reconciled > 0 {
		if promotedRel, promoted, pErr := s.AutoPromoteNonProdStages(ctx, cleanRel, nil); pErr == nil && len(promoted) > 0 {
			rel = promotedRel
		}
		_, _ = s.AutoRequestReleaseFailureTriage(ctx, cleanRel, nil)
	}
	return rel, reconciled, errors.Join(errs...)
}

// ReconcileAllScriptReceipts scans all active releases for running detached script milestones
// whose receipt files have appeared on disk and reconciles them into the ledger.
func (s *Service) ReconcileAllScriptReceipts(ctx context.Context) ([]delivery.Release, error) {
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return nil, err
	}
	var updated []delivery.Release
	var errs []error
	for _, rel := range rels {
		if !rel.State.CanUpdateMilestones() || s.GetReleaseArchive(rel.ReleaseID, zone.Secure, rel.Zone).Archived {
			continue
		}
		hasRunningScript := false
		for _, m := range rel.TestSchedule {
			if strings.TrimSpace(m.Script) != "" && m.Status == delivery.MilestoneRunning {
				hasRunningScript = true
				break
			}
		}
		if !hasRunningScript {
			continue
		}
		after, count, rErr := s.ReconcileReleaseScriptReceipts(ctx, rel.ReleaseID)
		if rErr != nil {
			errs = append(errs, rErr)
		}
		if count > 0 {
			updated = append(updated, after)
		}
	}
	return updated, errors.Join(errs...)
}

func (s *Service) recordScriptMilestoneState(ctx context.Context, releaseID, milestoneID string, status delivery.MilestoneStatus, verifiedSHA string, evidence []delivery.TestEvidence) (delivery.Release, error) {
	return s.recordScriptResult(ctx, releaseID, milestoneID, status, verifiedSHA, evidence, nil)
}

func (s *Service) recordScriptResult(ctx context.Context, releaseID, milestoneID string, status delivery.MilestoneStatus, verifiedSHA string, evidence []delivery.TestEvidence, receipt *ScriptMilestoneReceipt) (delivery.Release, error) {
	var wake *delivery.Release
	defer func() {
		if wake != nil {
			s.wakeVerificationWaiters(ctx, *wake, milestoneID)
		}
	}()
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()

	for casAttempt := 0; casAttempt < 3; casAttempt++ {
		snap, err := s.loadConsistentDeliverySnapshot(ctx)
		if err != nil {
			return delivery.Release{}, err
		}
		rel, ok := snap.releases[releaseID]
		if !ok {
			return delivery.Release{}, fmt.Errorf("release %q not found", releaseID)
		}
		if !rel.State.CanUpdateMilestones() {
			return delivery.Release{}, fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, rel.State)
		}
		mIdx := -1
		for i := range rel.TestSchedule {
			if rel.TestSchedule[i].MilestoneID == milestoneID {
				mIdx = i
				break
			}
		}
		if mIdx < 0 {
			return delivery.Release{}, fmt.Errorf("milestone %q not found in release %s", milestoneID, releaseID)
		}
		// A delayed receipt must not resurrect a reset plan or overwrite a
		// result already reconciled by another polling path.
		if receipt != nil && (rel.TestSchedule[mIdx].Status != delivery.MilestoneRunning || rel.TestSchedule[mIdx].Script == "") {
			return delivery.Release{}, ErrInvalidReleaseState
		}
		if !strings.EqualFold(rel.Deployment.CandidateSHA, verifiedSHA) {
			// Passed results must always strictly match the current candidate_sha.
			// Failed receipts from a currently running detached script may carry an empty
			// or mismatched HEAD SHA (e.g. pre-build fetch/SHA mismatch failure); allow them
			// to transition the running milestone to failed instead of sticking at running.
			if !(status == delivery.MilestoneFailed && rel.TestSchedule[mIdx].Status == delivery.MilestoneRunning) {
				return delivery.Release{}, errors.New("script result belongs to a different candidate")
			}
		}
		m := &rel.TestSchedule[mIdx]
		m.Evidence = evidence
		if receipt != nil && status == delivery.MilestonePassed && selfDeployment(rel, *m) && (receipt.RolledBack || receipt.DryRun || receipt.Error != "" || receipt.Head != "" && receipt.Head != verifiedSHA) {
			m.Evidence = append(m.Evidence, delivery.TestEvidence{Name: "self-deploy", Value: "배포 성공 확인 불가 · 롤백, 모의 실행, 오류 또는 HEAD 불일치 확인"})
			m.Status = delivery.MilestoneFailed
		} else {
			m.Status = status
		}
		if m.Status == delivery.MilestonePassed {
			rel.TestSchedule[mIdx].VerifiedSHA = verifiedSHA
			rel.TestSchedule[mIdx].CompletedAt = time.Now().UTC().Format(time.RFC3339)
		} else {
			rel.TestSchedule[mIdx].VerifiedSHA = ""
			rel.TestSchedule[mIdx].CompletedAt = ""
		}
		if selfDeployment(rel, *m) {
			recordDeploymentChecks(rel, m, receipt)
		}
		rel.State = delivery.ReleaseTesting
		b, err := json.Marshal(rel)
		if err != nil {
			return delivery.Release{}, err
		}
		appErr := s.appendGlobalIfSeq(ctx, rel.Zone, snap.seqByZone[rel.Zone], ledger.Event{
			Type:  ledger.ReleaseTestUpdated,
			Zone:  rel.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "release_script"},
			Data:  b,
		})
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 {
			continue
		}
		if appErr != nil {
			return delivery.Release{}, appErr
		}
		_, _ = s.publishReleaseDeliverable(ctx, rel)
		if m.Status == delivery.MilestonePassed {
			wake = &rel
		}
		return rel, nil
	}
	return delivery.Release{}, port.ErrLedgerSeqConflict
}
