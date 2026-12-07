package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

const (
	defaultSelfDeployMilestoneID = "post-prod-self-deploy"
	selfDeployTriggerFilename    = "self-deploy.trigger.json"
	selfDeployReceiptFilename    = "self-deploy.receipt.json"
)

// SelfDeployTrigger is written atomically by NERV so an out-of-band OS watcher
// (macOS launchd WatchPaths or Linux systemd .path) can pull, rebuild, swap,
// and restart NERV without running as a child process of NERV.
type SelfDeployTrigger struct {
	TriggerID    string `json:"trigger_id"`
	ReleaseID    string `json:"release_id"`
	MilestoneID  string `json:"milestone_id"`
	Version      string `json:"version"`
	CandidateSHA string `json:"candidate_sha,omitempty"`
	RepoDir      string `json:"repo_dir"`
	BinaryPath   string `json:"binary_path"`
	HealthURL    string `json:"health_url"`
	RequestedBy  string `json:"requested_by,omitempty"`
	RequestedAt  string `json:"requested_at"`
}

// SelfDeployReceipt is written atomically by scripts/nerv-self-deploy.sh after
// completing (or rolling back) an out-of-band self-deploy run.
type SelfDeployReceipt struct {
	TriggerID   string `json:"trigger_id"`
	ReleaseID   string `json:"release_id"`
	MilestoneID string `json:"milestone_id"`
	Version     string `json:"version"`
	SHA         string `json:"sha"`
	Status      string `json:"status"` // "passed" | "failed"
	RolledBack  bool   `json:"rolled_back"`
	Error       string `json:"error,omitempty"`
	StartedAt   string `json:"started_at"`
	FinishedAt  string `json:"finished_at"`
	LogTail     string `json:"log_tail,omitempty"`
}

// SelfDeployDir returns the state directory holding self-deploy trigger and receipt files.
func (s *Service) SelfDeployDir() string {
	if env := strings.TrimSpace(os.Getenv("NERV_SELF_DEPLOY_DIR")); env != "" {
		return env
	}
	if strings.TrimSpace(s.stateRoot) != "" {
		return filepath.Join(s.stateRoot, "self-deploy")
	}
	return ""
}

// TriggerReleaseSelfDeploy writes self-deploy.trigger.json atomically for an out-of-band
// OS updater (launchd/systemd) and marks the target post-production milestone as running.
func (s *Service) TriggerReleaseSelfDeploy(
	ctx context.Context,
	releaseID, milestoneID, actorID, healthURL string,
) (SelfDeployTrigger, error) {
	cleanRelID := strings.TrimSpace(releaseID)
	if cleanRelID == "" {
		return SelfDeployTrigger{}, errors.New("release_id is required")
	}
	dir := s.SelfDeployDir()
	if dir == "" {
		return SelfDeployTrigger{}, errors.New("self-deploy state directory is not configured")
	}
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return SelfDeployTrigger{}, err
	}
	rel, ok := rels[cleanRelID]
	if !ok {
		return SelfDeployTrigger{}, fmt.Errorf("release %q not found", cleanRelID)
	}
	if rel.State == delivery.ReleaseReleased || rel.State == delivery.ReleaseRolledBack {
		return SelfDeployTrigger{}, fmt.Errorf("%w: release %s is %s", ErrReleaseFinalized, cleanRelID, rel.State)
	}

	msID := strings.TrimSpace(milestoneID)
	if msID == "" {
		msID = defaultSelfDeployMilestoneID
	}
	hasMilestone := false
	for _, m := range rel.TestSchedule {
		if m.MilestoneID == msID {
			hasMilestone = true
			break
		}
	}
	if !hasMilestone {
		return SelfDeployTrigger{}, fmt.Errorf("milestone %q not found on release %s", msID, cleanRelID)
	}

	// Resolve target repository path from release project/targets or configured repos.
	repoDir := ""
	if strings.TrimSpace(rel.ProjectID) != "" {
		if proj, ok := s.GetProject(rel.ProjectID, zone.Secure); ok && strings.TrimSpace(proj.RepoID) != "" {
			repoDir = s.ConfiguredRepoPath(zone.Secure, proj.RepoID)
		}
	}
	if repoDir == "" {
		for _, tid := range rel.TargetIDs {
			if proj, ok := s.GetProject(tid, zone.Secure); ok && strings.TrimSpace(proj.RepoID) != "" {
				if p := s.ConfiguredRepoPath(zone.Secure, proj.RepoID); p != "" {
					repoDir = p
					break
				}
			}
		}
	}
	if repoDir == "" {
		if ids := s.ConfiguredRepoIDs(zone.Secure); len(ids) == 1 {
			repoDir = s.ConfiguredRepoPath(zone.Secure, ids[0])
		}
	}
	if repoDir == "" {
		return SelfDeployTrigger{}, errors.New("could not resolve local repository directory for release self-deploy")
	}

	binPath := strings.TrimSpace(os.Getenv("NERV_SELF_DEPLOY_BINARY"))
	if binPath == "" {
		if exe, exeErr := os.Executable(); exeErr == nil {
			binPath = exe
		}
	}
	if binPath == "" {
		return SelfDeployTrigger{}, errors.New("could not resolve NERV binary path for self-deploy")
	}

	cleanHealth := strings.TrimSpace(healthURL)
	if cleanHealth == "" {
		cleanHealth = "http://127.0.0.1:8080/healthz"
	}

	now := time.Now().UTC()
	trigger := SelfDeployTrigger{
		TriggerID:    fmt.Sprintf("sd-%d", now.UnixNano()),
		ReleaseID:    cleanRelID,
		MilestoneID:  msID,
		Version:      rel.Version,
		CandidateSHA: strings.TrimSpace(rel.Deployment.CandidateSHA),
		RepoDir:      repoDir,
		BinaryPath:   binPath,
		HealthURL:    cleanHealth,
		RequestedBy:  strings.TrimSpace(actorID),
		RequestedAt:  now.Format(time.RFC3339),
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return SelfDeployTrigger{}, fmt.Errorf("create self-deploy dir: %w", err)
	}
	raw, err := json.MarshalIndent(trigger, "", "  ")
	if err != nil {
		return SelfDeployTrigger{}, err
	}
	raw = append(raw, '\n')
	tmpPath := filepath.Join(dir, fmt.Sprintf(".trigger.%d.tmp", now.UnixNano()))
	if err := os.WriteFile(tmpPath, raw, 0o600); err != nil {
		return SelfDeployTrigger{}, fmt.Errorf("write self-deploy trigger temp: %w", err)
	}
	finalPath := filepath.Join(dir, selfDeployTriggerFilename)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return SelfDeployTrigger{}, fmt.Errorf("commit self-deploy trigger: %w", err)
	}

	// Mark the post-production self-deploy milestone as running with trigger evidence.
	if _, _, err := s.UpdateReleaseMilestone(ctx, cleanRelID, msID, delivery.MilestoneRunning, "", "", strings.TrimSpace(actorID)); err == nil {
		_, _, _ = s.UpdateReleaseMilestone(
			ctx,
			cleanRelID,
			msID,
			delivery.MilestoneRunning,
			"",
			"",
			strings.TrimSpace(actorID),
			delivery.TestEvidence{Name: "self_deploy_trigger_id", Value: trigger.TriggerID},
			delivery.TestEvidence{Name: "target_sha", Value: trigger.CandidateSHA},
		)
	}
	return trigger, nil
}

// ReconcileSelfDeployReceipt inspects self-deploy.receipt.json (written by the independent
// OS updater after restart) and applies the result to the matching release milestone once.
func (s *Service) ReconcileSelfDeployReceipt(ctx context.Context) (*SelfDeployReceipt, bool, error) {
	dir := s.SelfDeployDir()
	if dir == "" {
		return nil, false, nil
	}
	receiptPath := filepath.Join(dir, selfDeployReceiptFilename)
	raw, err := os.ReadFile(receiptPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	var receipt SelfDeployReceipt
	if err := json.Unmarshal(raw, &receipt); err != nil {
		return nil, false, fmt.Errorf("parse self-deploy receipt: %w", err)
	}
	if strings.TrimSpace(receipt.ReleaseID) == "" {
		return &receipt, false, nil
	}
	msID := strings.TrimSpace(receipt.MilestoneID)
	if msID == "" {
		msID = defaultSelfDeployMilestoneID
	}

	status := delivery.MilestoneFailed
	if strings.EqualFold(strings.TrimSpace(receipt.Status), "passed") {
		status = delivery.MilestonePassed
	}
	evs := []delivery.TestEvidence{
		{Name: "self_deploy_trigger_id", Value: receipt.TriggerID},
		{Name: "deployed_sha", Value: receipt.SHA},
		{Name: "rolled_back", Value: fmt.Sprintf("%t", receipt.RolledBack)},
		{Name: "started_at", Value: receipt.StartedAt},
		{Name: "finished_at", Value: receipt.FinishedAt},
	}
	if strings.TrimSpace(receipt.Error) != "" {
		evs = append(evs, delivery.TestEvidence{Name: "error", Value: receipt.Error})
	}
	if strings.TrimSpace(receipt.LogTail) != "" {
		tail := receipt.LogTail
		if len(tail) > 1500 {
			tail = tail[len(tail)-1500:]
		}
		evs = append(evs, delivery.TestEvidence{Name: "log_tail", Value: tail})
	}

	if _, _, err := s.UpdateReleaseMilestone(ctx, receipt.ReleaseID, msID, status, "", "", "self-deploy"); err != nil {
		return &receipt, false, err
	}
	if _, _, err := s.UpdateReleaseMilestone(ctx, receipt.ReleaseID, msID, status, "", "", "self-deploy", evs...); err != nil {
		return &receipt, false, err
	}

	// Archive the processed receipt so subsequent startups/polls are idempotent.
	archiveDir := filepath.Join(dir, "receipts")
	_ = os.MkdirAll(archiveDir, 0o700)
	archiveName := strings.TrimSpace(receipt.TriggerID)
	if archiveName == "" {
		archiveName = fmt.Sprintf("receipt-%d", time.Now().UTC().UnixNano())
	}
	_ = os.Rename(receiptPath, filepath.Join(archiveDir, archiveName+".json"))
	return &receipt, true, nil
}
