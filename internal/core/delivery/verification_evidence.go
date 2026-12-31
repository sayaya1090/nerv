package delivery

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

// A hold belongs to the existing verification case. Missing is derived from
// the saved checklist, never supplied by the reporter.
type VerificationHold struct {
	PrerequisiteIDs []string `json:"prerequisite_ids,omitempty"`
	Scope           string   `json:"scope,omitempty"`
	Missing         []string `json:"missing"`
	Reason          string   `json:"reason"`
	Needed          string   `json:"needed"`
	Owner           string   `json:"owner"`
	Resume          string   `json:"resume"`
}

type PathInputs struct {
	Script   string `json:"script_sha256"`
	Workflow string `json:"workflow_sha256"`
	Runner   string `json:"runner_sha256"`
}

var digestPattern = regexp.MustCompile("^[0-9a-f]{64}$")
var commitPattern = regexp.MustCompile("^[0-9a-f]{40}$")
var runPattern = regexp.MustCompile("^[1-9][0-9]*$")

func (i PathInputs) Complete() bool {
	return digestPattern.MatchString(i.Script) && digestPattern.MatchString(i.Workflow) && digestPattern.MatchString(i.Runner)
}

// PagesProof is the verifier's normalized GitHub Actions and demo commit
// observation. A local drill does not supply this record.
type PagesProof struct {
	Branch            string     `json:"branch,omitempty"`
	DrillRunID        string     `json:"drill_run_id"`
	Labels            []string   `json:"labels"`
	CommitURL         string     `json:"commit_url"`
	CommitMessage     string     `json:"commit_message"`
	PublishConclusion string     `json:"publish_conclusion"`
	SourceSHA         string     `json:"source_sha"`
	RunID             string     `json:"run_id"`
	JobID             string     `json:"job_id"`
	JobURL            string     `json:"job_url"`
	Workflow          string     `json:"workflow"`
	Runner            string     `json:"runner"`
	PublishStep       string     `json:"publish_step"`
	Conclusion        string     `json:"conclusion"`
	DemoCommit        string     `json:"demo_commit"`
	OutageStart       time.Time  `json:"outage_start"`
	JobStart          time.Time  `json:"job_start"`
	PublishStart      time.Time  `json:"publish_start"`
	CommitTime        time.Time  `json:"commit_time"`
	PublishEnd        time.Time  `json:"publish_end"`
	JobEnd            time.Time  `json:"job_end"`
	OutageEnd         time.Time  `json:"outage_end"`
	Inputs            PathInputs `json:"inputs"`
	Basis             string     `json:"basis"`
}

func (p PagesProof) Valid(at time.Time) bool { return p.ValidFor(nil, at) }

func (p PagesProof) ValidFor(policy *ReleasePolicy, at time.Time) bool {
	repo, target := policy.PublicationTarget()
	if target == nil || (policy != nil || p.Branch != "") && p.Branch != target.Branch || policy.Validate() != nil || !commitPattern.MatchString(p.SourceSHA) {
		return false
	}
	for _, label := range target.Labels {
		if !slices.Contains(p.Labels, label) {
			return false
		}
	}
	message := strings.NewReplacer("{sha}", p.SourceSHA, "{sha7}", p.SourceSHA[:7], "{repo}", repo, "{branch}", target.Branch).Replace(target.CommitFormat)
	if !commitPattern.MatchString(p.DemoCommit) || !runPattern.MatchString(p.RunID) || !runPattern.MatchString(p.JobID) ||
		strings.TrimSpace(p.DrillRunID) == "" ||
		p.CommitURL != "https://"+target.Host()+"/"+target.Target+"/commit/"+p.DemoCommit || p.CommitMessage != message || p.PublishConclusion != "success" ||
		p.JobURL != "https://"+target.Host()+"/"+repo+"/actions/runs/"+p.RunID+"/job/"+p.JobID ||
		p.Workflow != target.Workflow || p.PublishStep != target.PublishStep || p.Conclusion != "success" ||
		strings.TrimSpace(p.Runner) == "" || strings.TrimSpace(p.Basis) == "" || p.OutageStart.IsZero() || !p.OutageStart.Before(p.OutageEnd) || p.OutageEnd.After(at) {
		return false
	}
	prev := p.OutageStart
	for _, at := range []time.Time{p.JobStart, p.PublishStart, p.CommitTime, p.PublishEnd, p.JobEnd, p.OutageEnd} {
		if at.Before(prev) {
			return false
		}
		prev = at
	}
	return true
}

type DeploymentProof struct {
	Offline      *OfflineCallProof `json:"offline_call,omitempty"`
	CandidateSHA string            `json:"candidate_sha"`
	DrillRunID   string            `json:"drill_run_id"`
	Replaced     bool              `json:"replaced"`
	Restarted    bool              `json:"restarted"`
	Restored     bool              `json:"restored"`
	Inputs       PathInputs        `json:"inputs"`
	Pages        *PagesProof       `json:"pages,omitempty"`
	ReuseBasis   string            `json:"reuse_basis,omitempty"`
}

func (p *DeploymentProof) ValidDrill() bool {
	return p != nil && commitPattern.MatchString(p.CandidateSHA) && strings.TrimSpace(p.DrillRunID) != "" && p.Replaced && p.Restarted && p.Restored
}

const (
	IndependentDeploymentID = "out-of-band-deploy"
	RecoveryOnly            = "recovery_only"
)

func (m TestMilestone) IndependentDeployment() bool {
	return m.MilestoneID == IndependentDeploymentID && m.Mode == MilestoneModeAgentAuto
}

func (m TestMilestone) ValidDeploymentProof(r Release, at time.Time) bool {
	p := m.DeploymentProof
	if !p.ValidDrill() || p.CandidateSHA != r.Deployment.CandidateSHA || !m.PublicationScope.ValidFor(p.CandidateSHA, r.Policy, at) {
		return false
	}
	for _, item := range m.Checklist {
		if !item.Checked {
			return false
		}
	}
	if m.RecoveryOnly && m.PublicationScope == nil {
		return m.IndependentDeployment() && m.StageID != "" && (m.TestKind == "" || m.TestKind == RecoveryOnly) &&
			(m.StageID == r.ProjectID || slices.Contains(r.TargetIDs, m.StageID)) &&
			len(m.Checklist) == 2 && m.Checklist[0].ID == "chk-1" && m.Checklist[1].ID == "chk-2" &&
			p.Pages == nil && p.Offline == nil && p.ReuseBasis == ""
	}
	if m.OfflinePublication() {
		return m.ValidOfflineCallFor(r.Deployment.CandidateSHA, r.Policy, at)
	}
	if p.Offline != nil || p.Pages == nil || !p.Pages.ValidFor(r.Policy, at) {
		return false
	}
	if p.Pages.SourceSHA == p.CandidateSHA {
		return p.DrillRunID == p.Pages.DrillRunID && p.Inputs == p.Pages.Inputs
	}
	return p.DrillRunID != p.Pages.DrillRunID && p.Inputs.Complete() && p.Inputs == p.Pages.Inputs && strings.TrimSpace(p.ReuseBasis) != ""
}
