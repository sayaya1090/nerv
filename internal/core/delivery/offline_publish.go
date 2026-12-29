package delivery

import (
	"strings"
	"time"
)

// PublicationScope is pinned by the release manager, never by the verifier.
// Legacy plans with no scope require real Pages evidence.
type PublicationScope struct {
	Kind           string    `json:"kind"`
	CandidateSHA   string    `json:"candidate_sha"`
	WorkflowSHA256 string    `json:"workflow_sha256,omitempty"`
	PublishSHA256  string    `json:"publish_run_sha256,omitempty"`
	ApprovedBy     string    `json:"approved_by"`
	ApprovedAt     time.Time `json:"approved_at"`
	Reason         string    `json:"reason"`
}

const (
	PagesPublication   = "pages"
	GitPushPublication = "git_push"
	OfflinePublication = "offline_call"
)

func (s *PublicationScope) ValidFor(sha string, policy *ReleasePolicy, at time.Time) bool {
	if s == nil {
		return true
	}
	_, target := policy.PublicationTarget()
	return s.Valid(sha, at) && target != nil && policy.Validate() == nil && (s.Kind == OfflinePublication || s.Kind == target.PublicationMethod())
}

func (s *PublicationScope) Valid(sha string, at time.Time) bool {
	if s == nil {
		return true
	}
	if s.CandidateSHA != sha || !commitPattern.MatchString(sha) || strings.TrimSpace(s.ApprovedBy) == "" || s.ApprovedAt.IsZero() || s.ApprovedAt.After(at) || strings.TrimSpace(s.Reason) == "" {
		return false
	}
	switch s.Kind {
	case PagesPublication, GitPushPublication:
		return s.WorkflowSHA256 == "" && s.PublishSHA256 == ""
	case OfflinePublication:
		return digestPattern.MatchString(s.WorkflowSHA256) && digestPattern.MatchString(s.PublishSHA256)
	}
	return false
}

func (m TestMilestone) OfflinePublication() bool {
	return m.PublicationScope != nil && m.PublicationScope.Kind == OfflinePublication
}

// OfflineCallProof records a Git push observed at an isolated SSH double.
// DownSamples are successful process-absent checks including both endpoints.
type OfflineCallProof struct {
	SourceSHA      string      `json:"source_sha"`
	DrillRunID     string      `json:"drill_run_id"`
	PublishSHA256  string      `json:"publish_run_sha256"`
	Runner         string      `json:"runner"`
	Server         string      `json:"server"`
	NetworkNone    bool        `json:"network_none"`
	PrivatePID     bool        `json:"private_pid"`
	NoHostMounts   bool        `json:"no_host_mounts"`
	NoCredentials  bool        `json:"no_credentials"`
	Destination    string      `json:"destination"`
	Branch         string      `json:"branch"`
	SSHCommand     string      `json:"ssh_command"`
	PushAt         time.Time   `json:"push_at"`
	SSHAt          time.Time   `json:"ssh_at"`
	DownSamples    []time.Time `json:"down_samples"`
	Uninterrupted  bool        `json:"uninterrupted"`
	RestoredAt     time.Time   `json:"restored_at"`
	BackupSHA256   string      `json:"backup_sha256"`
	RestoredSHA256 string      `json:"restored_sha256"`
	Basis          string      `json:"basis"`
}

func (m TestMilestone) ValidOfflineCall(sha string, at time.Time) bool {
	return m.ValidOfflineCallFor(sha, nil, at)
}
func (m TestMilestone) ValidOfflineCallFor(sha string, policy *ReleasePolicy, at time.Time) bool {
	_, target := policy.PublicationTarget()
	if target == nil || policy.Validate() != nil {
		return false
	}
	p, s := m.DeploymentProof, m.PublicationScope
	if !m.IndependentDeployment() || !m.OfflinePublication() || !s.Valid(sha, at) || !p.ValidDrill() || p.CandidateSHA != sha || p.Pages != nil || p.ReuseBasis != "" || p.Offline == nil || !p.Inputs.Complete() || p.Inputs.Workflow != s.WorkflowSHA256 {
		return false
	}
	c := p.Offline
	if c.SourceSHA != sha || c.DrillRunID != p.DrillRunID || c.PublishSHA256 != s.PublishSHA256 || strings.TrimSpace(c.Basis) == "" ||
		strings.TrimSpace(c.Runner) == "" || strings.TrimSpace(c.Server) == "" || strings.EqualFold(strings.TrimSpace(c.Runner), strings.TrimSpace(c.Server)) ||
		!c.NetworkNone || !c.PrivatePID || !c.NoHostMounts || !c.NoCredentials ||
		c.Destination != target.Destination() || c.Branch != target.Branch || c.SSHCommand != target.Command() ||
		!digestPattern.MatchString(c.BackupSHA256) || c.BackupSHA256 != c.RestoredSHA256 {
		return false
	}
	samples := c.DownSamples
	if !c.Uninterrupted || len(samples) < 2 || samples[0].IsZero() || !samples[0].Before(c.PushAt) || c.SSHAt.Before(c.PushAt) ||
		!c.SSHAt.Before(samples[len(samples)-1]) || !samples[len(samples)-1].Before(c.RestoredAt) || c.RestoredAt.After(at) {
		return false
	}
	for i := 1; i < len(samples); i++ {
		if gap := samples[i].Sub(samples[i-1]); gap <= 0 || gap > time.Second {
			return false
		}
	}
	return true
}
