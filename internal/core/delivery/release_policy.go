package delivery

import (
	"errors"
	"regexp"
	"strings"
)

// ReleasePolicy is copied from manager-controlled stages at planning time.
// Only historical ledger entries lack a snapshot.
type ReleasePolicy struct {
	ObservationSource   string             `json:"observation_source,omitempty"`
	ReleaseBranchPrefix string             `json:"release_branch_prefix,omitempty"`
	PostMergeVerifier   string             `json:"post_merge_verifier,omitempty"`
	Repo                string             `json:"repo,omitempty"`
	BackMerge           *BackMergeBinding  `json:"back_merge,omitempty"`
	Tag                 *TagPolicy         `json:"tag,omitempty"`
	Publication         *PublicationPolicy `json:"publication,omitempty"`
	SelfDeployID        string             `json:"self_deploy_id,omitempty"`
	SoakID              string             `json:"soak_id,omitempty"`
}

type PublicationPolicy struct {
	Method       string   `json:"method,omitempty"`
	EvidenceHost string   `json:"evidence_host,omitempty"`
	Verifier     string   `json:"verifier,omitempty"`
	Guidance     string   `json:"guidance,omitempty"`
	Target       string   `json:"target"`
	Branch       string   `json:"branch"`
	Labels       []string `json:"labels"`
	Workflow     string   `json:"workflow"`
	PublishStep  string   `json:"publish_step"`
	CommitFormat string   `json:"commit_format"`
	SSHHost      string   `json:"ssh_host"`
}

var githubSlug = regexp.MustCompile("^[a-zA-Z0-9_-]+/[a-zA-Z0-9_-][a-zA-Z0-9_.-]*$")
var sshHost = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9.-]*$")

// Empty fields preserve the Actions proof contract of existing snapshots.
func (p PublicationPolicy) Host() string {
	if p.EvidenceHost == "" {
		return "github.com"
	}
	return p.EvidenceHost
}
func (p PublicationPolicy) PublicationMethod() string {
	if p.Method == "" {
		return "pages"
	}
	return p.Method
}

func (p PublicationPolicy) Destination() string { return "git@" + p.SSHHost + ":" + p.Target + ".git" }
func (p PublicationPolicy) Command() string     { return "git-receive-pack '" + p.Target + ".git'" }

func (p *ReleasePolicy) Validate() error {
	if p == nil {
		return nil
	}
	if v := p.ReleaseBranchPrefix; v != "" && (!strings.HasSuffix(v, "/") || !ValidReleasePair(v+"v1", "main")) {
		return errors.New("invalid release_branch_prefix: use a dedicated namespace such as rc/")
	}
	if v := p.PostMergeVerifier; v != "" && v != "hub_lineage" {
		id, ok := strings.CutPrefix(v, "ci:")
		if !ok || id == "" || strings.TrimSpace(id) != id {
			return errors.New("invalid post_merge_verifier")
		}
	}
	if (p.Repo != "" || p.Tag != nil || p.BackMerge != nil || p.Publication != nil) && !githubSlug.MatchString(p.Repo) {
		return errors.New("release policy requires owner/repository")
	}
	if p.BackMerge != nil {
		if err := p.BackMerge.Validate(); err != nil {
			return err
		}
		if p.BackMerge.Repo != p.Repo {
			return errors.New("back merge repository mismatch")
		}
	}
	if p.Tag != nil {
		if err := p.Tag.Validate(); err != nil {
			return err
		}
	}
	if src := p.ObservationSource; src != "" {
		if p.SoakID == "" || p.SelfDeployID == "" {
			return errors.New("observation_source requires soak_id and self_deploy_id")
		}
		if src == "nerv-process" {
			if p.Repo != "sayaya1090/nerv" {
				return errors.New("nerv-process requires the NERV repository")
			}
		} else if id, ok := strings.CutPrefix(src, "script:"); !ok || id == "" || strings.TrimSpace(id) != id || id == p.SoakID || id == p.SelfDeployID {
			return errors.New("unsupported observation_source: use script:<milestone> or nerv-process")
		}
	}
	if v := p.Publication; v != nil {
		if v.PublicationMethod() != "pages" && v.Method != "git_push" {
			return errors.New("unsupported publication method: use pages or git_push")
		}
		if v.Verifier != "" && v.Verifier != "actions_commit" || v.Method == "git_push" && (v.Verifier == "" || v.EvidenceHost == "") {
			return errors.New("unsupported publication verifier: git_push requires actions_commit and evidence_host")
		}
		if len(v.Host()) > 253 {
			return errors.New("invalid publication evidence_host")
		}
		for _, label := range strings.Split(v.Host(), ".") {
			if len(label) > 63 || !sshHost.MatchString(label) || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
				return errors.New("invalid publication evidence_host")
			}
		}
		if !githubSlug.MatchString(v.Target) || !sshHost.MatchString(v.SSHHost) || v.Branch == "" || NormalizeReleaseBranch(v.Branch) != v.Branch || strings.TrimSpace(v.Workflow) == "" || strings.TrimSpace(v.PublishStep) == "" || len(v.Labels) == 0 || (!strings.Contains(v.CommitFormat, "{sha}") && !strings.Contains(v.CommitFormat, "{sha7}")) {
			return errors.New("incomplete publication policy")
		}
		for _, l := range v.Labels {
			if strings.TrimSpace(l) == "" {
				return errors.New("empty publication runner label")
			}
		}
	}
	return nil
}

// Historical plans used a single fixed evidence contract.
func (p *ReleasePolicy) PublicationTarget() (string, *PublicationPolicy) {
	if p != nil {
		return p.Repo, p.Publication
	}
	return "sayaya1090/nerv", &PublicationPolicy{Target: "sayaya1090/nerv-demo", Branch: "gh-pages", SSHHost: "github.com", Labels: []string{"self-hosted", "nerv-local"}, Workflow: "console-demo-pages", PublishStep: "Publish to sayaya1090/nerv-demo (gh-pages)", CommitFormat: "Deploy console demo from {repo}@{sha7}"}
}
