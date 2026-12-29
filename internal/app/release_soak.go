package app

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/soak"
)

// SoakEvidence is a read-only projection, never a milestone verdict.
type SoakEvidence struct {
	soak.Report
	External     bool   `json:"external,omitempty"`
	Errors       *int   `json:"errors,omitempty"`
	Advisory     bool   `json:"advisory"`
	Candidate    string `json:"candidate_sha,omitempty"`
	Smoke        string `json:"authenticated_console_smoke,omitempty"`
	SoakID       string `json:"soak_milestone_id,omitempty"`
	DeploymentID string `json:"deployment_milestone_id,omitempty"`
	StageID      string `json:"stage_id,omitempty"`
	Source       string `json:"source"`
	Resume       string `json:"resume"`
}

// A multi-repo binding hash is not a running binary revision.
func soakCandidate(r delivery.Release, m delivery.TestMilestone) string {
	sha := r.Deployment.CandidateSHA
	if len(r.Deployment.Candidates) > 0 {
		sha = ""
		for _, c := range r.Deployment.Candidates {
			if m.TargetRepo != "" && !strings.EqualFold(c.Repo, m.TargetRepo) || c.TargetID != "" && c.TargetID != m.StageID {
				continue
			}
			if sha != "" || !delivery.ValidCommitRevision(c.CommitSHA) {
				return ""
			}
			sha = c.CommitSHA
		}
	}
	if !delivery.ValidCommitRevision(sha) {
		return ""
	}
	return strings.ToLower(sha)
}

func soakMilestone(r delivery.Release, id string) bool {
	if r.Policy != nil {
		return id != "" && id == r.Policy.SoakID
	}
	return id == "post-prod-soak"
}

func ReleaseSoak(z zone.Zone, r delivery.Release) *SoakEvidence {
	if z != zone.Secure || r.Zone != zone.Secure {
		return nil
	}
	var since time.Time
	// Only historical plans may show telemetry on a standalone deployment.
	var stage, deploymentID, candidate, smoke, soakID string
	for _, m := range r.TestSchedule {
		if soakMilestone(r, m.MilestoneID) {
			stage = m.StageID
			candidate = soakCandidate(r, m)
			for _, e := range m.Evidence {
				if e.Name == smokeName && validateSmoke(r, m.MilestoneID, candidate, []delivery.TestEvidence{e}) == nil {
					smoke = e.Value
				}
			}
			soakID = m.MilestoneID
			break
		}
	}
	if r.Policy != nil && soakID == "" {
		return nil
	}
	for _, m := range r.TestSchedule {
		if !selfDeployment(r, m) || m.Status != delivery.MilestonePassed || m.VerifiedSHA == "" {
			continue
		}
		sha := soakCandidate(r, m)
		if (soakID != "" && (m.StageID != stage || sha != candidate)) || !strings.EqualFold(m.VerifiedSHA, sha) {
			continue
		}
		if at, err := time.Parse(time.RFC3339, m.CompletedAt); err == nil && at.After(since) {
			since, stage, deploymentID = at, m.StageID, m.MilestoneID
			candidate = sha
		}
	}
	if soakID == "" && deploymentID == "" {
		return nil
	}
	if !localObservation(r) {
		obs := &SoakEvidence{
			Advisory: true, External: true, Candidate: candidate,
			StageID: stage, DeploymentID: deploymentID, SoakID: soakID,
			Report: soak.Report{Since: since}, Source: "unconfigured",
			Resume: "관측원·배포 SHA·표본 시각을 확인하세요. 표본 없음은 미확인입니다.",
		}
		if legacySmoke(r) {
			obs.Smoke = smoke
		}
		if gap := externalObservation(r, obs); gap != "" {
			obs.Gaps = []string{gap}
		}
		return obs
	}
	return &SoakEvidence{
		Advisory:     true,
		SoakID:       soakID,
		Candidate:    candidate,
		Smoke:        smoke,
		StageID:      stage,
		DeploymentID: deploymentID,
		Report:       soak.Process.Snapshot(candidate, since, time.Now().UTC()),
		Source:       "nerv-web / self RSS / WebSocket / in-process SSE / pre-HTTP TLS / 10s / 1h",
		Resume:       "참고용 관측입니다. 누락은 미확인으로 남기며 릴리즈 조건을 추가하지 않습니다. observed=0은 연결 표본 없음입니다. 필요하면 배포 시각과 실행 SHA를 확인하고 같은 인스턴스에서 10초 간격으로 두 표본이 쌓인 후 다시 조회하세요.",
	}
}

// Pre-source snapshots may include a manually reported smoke run. It is
// independent of the process metrics and never supplies an observation.
func legacySmoke(r delivery.Release) bool {
	return r.TargetRepoID == "" && (r.Policy == nil || r.Policy.Repo == "" && r.Policy.ObservationSource == "")
}

// Only the coordinator's own release may use process-wide measurements.
func localObservation(r delivery.Release) bool {
	if r.TargetRepoID != "" && r.TargetRepoID != "nerv" && r.TargetRepoID != "sayaya1090/nerv" {
		return false
	}
	for _, c := range r.Deployment.Candidates {
		if c.Repo != "" && c.Repo != "nerv" && c.Repo != "sayaya1090/nerv" {
			return false
		}
	}
	if r.BackMergePolicy != nil && r.BackMergePolicy.Repo != "" && r.BackMergePolicy.Repo != "sayaya1090/nerv" {
		return false
	}
	if r.Policy != nil {
		if r.Policy.Repo != "" && r.Policy.Repo != "sayaya1090/nerv" {
			return false
		}
		if r.Policy.ObservationSource != "" {
			return r.Policy.ObservationSource == "nerv-process" && r.Policy.Repo == "sayaya1090/nerv"
		}
		if r.Policy.SoakID != "post-prod-soak" || r.Policy.SelfDeployID != "post-prod-self-deploy" {
			return false
		}
	}
	return r.TargetRepoID != "" || r.Policy != nil && r.Policy.Repo == "sayaya1090/nerv"
}

// Only a completed same-stage script may supply the advisory. Never
// project raw script output or substitute coordinator metrics on failure.
func externalObservation(r delivery.Release, o *SoakEvidence) string {
	if r.Policy == nil || r.Policy.ObservationSource == "" {
		return "source_unconfigured"
	}
	o.Source = r.Policy.ObservationSource
	id, ok := strings.CutPrefix(o.Source, "script:")
	if !ok || r.Policy.Validate() != nil {
		return "unsupported_source"
	}
	if deployed := r.StageDeployedSHA[o.StageID]; deployed != "" && !strings.EqualFold(deployed, r.Deployment.CandidateBindingHash()) && !strings.EqualFold(deployed, o.Candidate) {
		return "deployment_mismatch"
	}
	if o.Since.IsZero() || o.Candidate == "" {
		return "deployment_unverified"
	}
	for _, m := range r.TestSchedule {
		if m.MilestoneID != id {
			continue
		}
		if m.StageID != o.StageID || m.Mode != delivery.MilestoneModeScript || m.Script == "" || m.Detached || m.Status != delivery.MilestonePassed || m.VerifiedSHA != o.Candidate || soakCandidate(r, m) != o.Candidate {
			return "source_mismatch"
		}
		end, err := time.Parse(time.RFC3339, m.CompletedAt)
		if err != nil || end.Before(o.Since) || end.After(time.Now()) {
			return "invalid_window"
		}
		if len(m.Evidence) != 2 || m.Evidence[0].Name != "script" || m.Evidence[0].Value != "passed (exit 0)" || m.Evidence[1].Name != "output" {
			return "missing_output"
		}
		var sample struct {
			SHA     string    `json:"sha"`
			From    time.Time `json:"from"`
			To      time.Time `json:"to"`
			Samples int       `json:"samples"`
			Errors  *int      `json:"errors"`
		}
		if json.Unmarshal([]byte(m.Evidence[1].Value), &sample) != nil || sample.SHA != o.Candidate {
			return "invalid_observation"
		}
		if sample.From.Before(o.Since) || sample.To.Before(sample.From) || sample.To.After(end) {
			return "invalid_window"
		}
		if sample.Samples == 0 {
			return "no_samples"
		}
		if sample.Samples < 0 || sample.Errors == nil || *sample.Errors < 0 {
			return "invalid_counts"
		}
		o.SHA, o.From, o.To, o.Samples, o.Errors = sample.SHA, sample.From, sample.To, sample.Samples, sample.Errors
		return ""
	}
	return "missing_source"
}

const smokeName = "authenticated-console-smoke"

var smokeRef = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})/[a-zA-Z0-9._-]{1,100}$`)

// Check under the release write CAS so a replan cannot relabel a stale run.
func validateSmoke(r delivery.Release, ms, sha string, evidence []delivery.TestEvidence) error {
	for _, e := range evidence {
		if strings.TrimSpace(e.Name) != smokeName {
			continue
		}
		match := smokeRef.FindStringSubmatch(e.Value)
		if (!localObservation(r) && !legacySmoke(r)) || !soakMilestone(r, ms) || match == nil || match[1] != sha || e.URL != "" || e.Unit != "" {
			return fmt.Errorf("authenticated-console-smoke requires the configured soak milestone and current candidate SHA/run ID only")
		}
	}
	return nil
}
