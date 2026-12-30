// Package releasecontract preserves the wire format and validation of pinned
// publication evidence, including plans predating explicit bindings. It has
// no access to live feature registrations or connector implementations.
package releasecontract

import (
	"errors"
	"regexp"
	"strings"
)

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

func (p PublicationPolicy) Command() string { return "git-receive-pack '" + p.Target + ".git'" }

func NormalizeReleaseBranch(raw string) string {
	b := strings.TrimSpace(raw)
	b = strings.TrimPrefix(b, "refs/heads/")
	b = strings.Trim(b, "/")
	if b == "" || strings.Contains(b, "..") || strings.ContainsAny(b, " \t\r\n~^:?*[\\") {
		return ""
	}
	return b
}

func ValidRepository(repo string) bool { return githubSlug.MatchString(repo) }

func ValidateObservation(src, repo, soak, deploy string) error {
	if src == "" {
		return nil
	}
	if soak == "" || deploy == "" {
		return errors.New("observation_source requires soak_id and self_deploy_id")
	}
	if src == "nerv-process" {
		if repo != "sayaya1090/nerv" {
			return errors.New("nerv-process requires the NERV repository")
		}
	} else if id, ok := strings.CutPrefix(src, "script:"); !ok || id == "" || strings.TrimSpace(id) != id || id == soak || id == deploy {
		return errors.New("unsupported observation_source: use script:<milestone> or nerv-process")
	}
	return nil
}

func (v *PublicationPolicy) Validate() error {
	if v == nil {
		return nil
	}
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
	return nil
}

func LegacyPublication() (string, *PublicationPolicy) {
	return "sayaya1090/nerv", &PublicationPolicy{Target: "sayaya1090/nerv-demo", Branch: "gh-pages", SSHHost: "github.com", Labels: []string{"self-hosted", "nerv-local"}, Workflow: "console-demo-pages", PublishStep: "Publish to sayaya1090/nerv-demo (gh-pages)", CommitFormat: "Deploy console demo from {repo}@{sha7}"}
}
