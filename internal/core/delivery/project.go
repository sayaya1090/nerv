package delivery

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

// MilestoneSource determines where automated release test milestone rules come from.
type MilestoneSource string

const (
	MilestoneSourceManual               MilestoneSource = "manual"
	MilestoneSourceProjectConfig        MilestoneSource = "project_config"
	MilestoneSourceRepoFile             MilestoneSource = "repo_file"
	MilestoneSourceRepoFileWithFallback MilestoneSource = "repo_file_with_fallback"
)

func (m MilestoneSource) Valid() bool {
	switch m {
	case "", MilestoneSourceManual, MilestoneSourceProjectConfig, MilestoneSourceRepoFile, MilestoneSourceRepoFileWithFallback:
		return true
	default:
		return false
	}
}

// ProjectMilestoneSpec defines one default release verification milestone on a Project.
type ProjectMilestoneSpec struct {
	Required        []TestRequirement     `json:"required,omitempty"`
	Environment     string                `json:"environment,omitempty"`
	TestKind        string                `json:"test_kind,omitempty"`
	OwnerSeat       string                `json:"owner_seat,omitempty"`
	MilestoneID     string                `json:"milestone_id"`
	Title           string                `json:"title"`
	Mode            MilestoneMode         `json:"mode,omitempty"`             // MilestoneModeManual | MilestoneModeCIAuto | MilestoneModeScript | MilestoneModeAgentAuto
	Workflow        string                `json:"workflow,omitempty"`         // CI workflow path/name when mode == "ci_auto"
	Script          string                `json:"script,omitempty"`           // repo-relative script path when mode == "script"
	ScriptArgs      []string              `json:"script_args,omitempty"`      // optional arguments when mode == "script"
	Detached        bool                  `json:"detached,omitempty"`         // run in independent process group when mode == "script"
	Trigger         MilestoneTrigger      `json:"trigger,omitempty"`          // TriggerObserve (default) | TriggerDispatch
	Report          string                `json:"report,omitempty"`           // normalized report filename
	PublishArtifact string                `json:"publish_artifact,omitempty"` // CI artifact deliverable to pull & publish to Hub ("<artifact>:<path>" or "<path>")
	Platforms       map[string]string     `json:"platforms,omitempty"`        // platform -> CI job name
	WorkflowInputs  map[string]string     `json:"workflow_inputs,omitempty"`  // CI workflow dispatch inputs (constants or {var} templates)
	Labels          []string              `json:"labels,omitempty"`           // Trello-style tags inherited by releases
	Checklist       []string              `json:"checklist,omitempty"`        // verification checklist item labels
	Attachments     []MilestoneAttachment `json:"attachments,omitempty"`      // runbook/dashboard links inherited by releases
}

// Project groups a repository, CI/GitOps/canary/doc connectors, default planner seat,
// deployment defaults, and release milestone policy into a reusable release automation profile.
type Project struct {
	DeploymentMode     DeploymentMode         `json:"deployment_mode,omitempty"`
	WorkspaceID        string                 `json:"workspace_id,omitempty"`
	ProjectID          string                 `json:"project_id"`
	Name               string                 `json:"name"`
	Description        string                 `json:"description,omitempty"`
	Zone               zone.Zone              `json:"zone"`
	RepoID             string                 `json:"repo_id"`
	UpstreamTargets    []string               `json:"upstream_targets,omitempty"`
	DefaultBranch      string                 `json:"default_branch,omitempty"`
	VersionScheme      string                 `json:"version_scheme,omitempty"`       // "semver" | "calver"
	TagPattern         string                 `json:"tag_pattern,omitempty"`          // e.g. "v{version}"
	CIConnector        string                 `json:"ci_connector,omitempty"`         // [integrations.<name>]
	GitOpsConnector    string                 `json:"gitops_connector,omitempty"`     // [integrations.<name>]
	GitOpsApp          string                 `json:"gitops_app,omitempty"`           // default Argo CD app
	CanaryConnector    string                 `json:"canary_connector,omitempty"`     // [integrations.<name>]
	CanaryWindow       string                 `json:"canary_window,omitempty"`        // e.g. "15m"
	DocTarget          string                 `json:"doc_target,omitempty"`           // "confluence:<name>" or "vault:<name>"
	DefaultPlannerSeat string                 `json:"default_planner_seat,omitempty"` // default seat for release drafting
	DefaultEnvironment DeployEnvironment      `json:"default_environment,omitempty"`  // "production" | "staging" | "post_release"
	DefaultStrategy    DeployStrategy         `json:"default_strategy,omitempty"`     // "canary" | "blue_green" | "rolling"
	RollbackRefPolicy  string                 `json:"rollback_ref_policy,omitempty"`  // "last_deployed_tag" | "manual"
	MilestoneSource    MilestoneSource        `json:"milestone_source,omitempty"`     // default "manual"
	RepoMilestoneFile  string                 `json:"repo_milestone_file,omitempty"`  // default ".nerv/release-milestones.toml"
	Milestones         []ProjectMilestoneSpec `json:"milestones,omitempty"`
}

var commitRevisionPattern = regexp.MustCompile("^(?:[0-9a-fA-F]{40}|[0-9a-fA-F]{64})$")

func ValidCommitRevision(value string) bool { return commitRevisionPattern.MatchString(value) }

var projectIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// NormalizeProject trims fields and applies safe defaults without mutating secrets.
func NormalizeProject(p Project) Project {
	p.ProjectID = strings.TrimSpace(p.ProjectID)
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		p.Name = p.ProjectID
	}
	p.Description = strings.TrimSpace(p.Description)
	if p.Zone == "" {
		p.Zone = zone.Secure
	}
	p.RepoID = strings.TrimSpace(p.RepoID)
	p.DefaultBranch = strings.TrimSpace(p.DefaultBranch)
	p.VersionScheme = strings.TrimSpace(p.VersionScheme)
	if p.VersionScheme == "" {
		p.VersionScheme = "semver"
	}
	p.TagPattern = strings.TrimSpace(p.TagPattern)
	if p.TagPattern == "" {
		p.TagPattern = "v{version}"
	}
	p.CIConnector = strings.TrimSpace(p.CIConnector)
	p.GitOpsConnector = strings.TrimSpace(p.GitOpsConnector)
	p.GitOpsApp = strings.TrimSpace(p.GitOpsApp)
	p.CanaryConnector = strings.TrimSpace(p.CanaryConnector)
	p.CanaryWindow = strings.TrimSpace(p.CanaryWindow)
	p.DocTarget = strings.TrimSpace(p.DocTarget)
	p.DefaultPlannerSeat = strings.TrimSpace(p.DefaultPlannerSeat)
	if p.DefaultEnvironment == "" {
		p.DefaultEnvironment = EnvProduction
	}
	if p.DefaultStrategy == "" {
		p.DefaultStrategy = StrategyCanary
	}
	p.RollbackRefPolicy = strings.TrimSpace(p.RollbackRefPolicy)
	if p.RollbackRefPolicy == "" {
		p.RollbackRefPolicy = "last_deployed_tag"
	}
	if p.MilestoneSource == "" {
		p.MilestoneSource = MilestoneSourceManual
	}
	p.RepoMilestoneFile = strings.TrimSpace(p.RepoMilestoneFile)
	if p.RepoMilestoneFile == "" && (p.MilestoneSource == MilestoneSourceRepoFile || p.MilestoneSource == MilestoneSourceRepoFileWithFallback) {
		p.RepoMilestoneFile = ".nerv/release-milestones.toml"
	}
	if len(p.Milestones) > 0 {
		cleaned := make([]ProjectMilestoneSpec, 0, len(p.Milestones))
		for _, m := range p.Milestones {
			m.MilestoneID = strings.TrimSpace(m.MilestoneID)
			m.Title = strings.TrimSpace(m.Title)
			if m.Title == "" {
				m.Title = m.MilestoneID
			}
			m.Mode = NormalizeMilestoneMode(string(m.Mode))
			if m.Mode == MilestoneModeAgentAuto {
				m.OwnerSeat = strings.TrimSpace(m.OwnerSeat)
			} else {
				m.OwnerSeat = ""
			}
			m.Workflow = strings.TrimSpace(m.Workflow)
			m.Script = strings.TrimSpace(m.Script)
			if len(m.ScriptArgs) > 0 {
				args := make([]string, 0, len(m.ScriptArgs))
				for _, a := range m.ScriptArgs {
					if ca := strings.TrimSpace(a); ca != "" {
						args = append(args, ca)
					}
				}
				m.ScriptArgs = args
			}
			m.Trigger = NormalizeMilestoneTrigger(string(m.Trigger))
			if m.Mode == MilestoneModeCIAuto && m.Trigger == "" {
				m.Trigger = TriggerObserve
			}
			m.Report = strings.TrimSpace(m.Report)
			if len(m.Platforms) > 0 {
				pm := make(map[string]string, len(m.Platforms))
				for k, v := range m.Platforms {
					ck, cv := strings.TrimSpace(k), strings.TrimSpace(v)
					if ck != "" && cv != "" {
						pm[ck] = cv
					}
				}
				m.Platforms = pm
			}
			if len(m.WorkflowInputs) > 0 {
				wm := make(map[string]string, len(m.WorkflowInputs))
				for k, v := range m.WorkflowInputs {
					ck, cv := strings.TrimSpace(k), strings.TrimSpace(v)
					if ck != "" {
						wm[ck] = cv
					}
				}
				m.WorkflowInputs = wm
			}
			if len(m.Labels) > 0 {
				seenLbl := make(map[string]bool, len(m.Labels))
				ll := make([]string, 0, len(m.Labels))
				for _, item := range m.Labels {
					if t := strings.TrimSpace(item); t != "" && !seenLbl[t] {
						seenLbl[t] = true
						ll = append(ll, t)
					}
				}
				m.Labels = ll
			}
			if len(m.Checklist) > 0 {
				cl := make([]string, 0, len(m.Checklist))
				for _, item := range m.Checklist {
					if t := strings.TrimSpace(item); t != "" {
						cl = append(cl, t)
					}
				}
				m.Checklist = cl
			}
			if len(m.Attachments) > 0 {
				al := make([]MilestoneAttachment, 0, len(m.Attachments))
				for idx, a := range m.Attachments {
					u := SanitizeExternalHTTPURL(strings.TrimSpace(a.URL))
					if u == "" {
						continue
					}
					t := strings.TrimSpace(a.Title)
					if t == "" {
						t = u
					}
					id := strings.TrimSpace(a.ID)
					if id == "" {
						id = fmt.Sprintf("att-%d", idx+1)
					}
					al = append(al, MilestoneAttachment{ID: id, Title: t, URL: u})
				}
				m.Attachments = al
			}
			cleaned = append(cleaned, m)
		}
		p.Milestones = cleaned
	}
	return p
}

// ValidateProject enforces structural invariants for a release Project profile.
func ValidateProject(p Project) error {
	if !p.DeploymentMode.Valid() {
		return errors.New("invalid deployment mode")
	}
	if p.DeploymentMode == DeployModeSync && (p.GitOpsConnector == "" || p.GitOpsApp == "") {
		return errors.New("sync requires a GitOps connector and application")
	}
	p = NormalizeProject(p)
	if !projectIDPattern.MatchString(p.ProjectID) {
		return fmt.Errorf("invalid project_id %q (use lowercase letters, digits, '.', '_', '-')", p.ProjectID)
	}
	if !p.Zone.Valid() {
		return zone.ErrInvalidZone
	}
	if p.RepoID == "" {
		return errors.New("repo_id is required")
	}
	if !p.DefaultEnvironment.Valid() {
		return fmt.Errorf("invalid default_environment %q", p.DefaultEnvironment)
	}
	switch p.DefaultStrategy {
	case StrategyCanary, StrategyBlueGreen, StrategyRolling:
	default:
		return fmt.Errorf("invalid default_strategy %q", p.DefaultStrategy)
	}
	switch p.VersionScheme {
	case "semver", "calver":
	default:
		return fmt.Errorf("invalid version_scheme %q", p.VersionScheme)
	}
	switch p.RollbackRefPolicy {
	case "last_deployed_tag", "manual":
	default:
		return fmt.Errorf("invalid rollback_ref_policy %q", p.RollbackRefPolicy)
	}
	if !p.MilestoneSource.Valid() {
		return fmt.Errorf("invalid milestone_source %q", p.MilestoneSource)
	}
	if strings.Contains(p.RepoMilestoneFile, "..") || strings.HasPrefix(p.RepoMilestoneFile, "/") {
		return fmt.Errorf("invalid repo_milestone_file %q (must be a relative repository path)", p.RepoMilestoneFile)
	}
	seen := make(map[string]bool, len(p.Milestones))
	environmentJobs := map[string]string{}
	for _, m := range p.Milestones {
		if m.MilestoneID == "" {
			return errors.New("milestone_id is required for every project milestone")
		}
		if seen[m.MilestoneID] {
			return fmt.Errorf("duplicate milestone_id %q", m.MilestoneID)
		}
		seen[m.MilestoneID] = true
		if err := m.validateReport(); err != nil {
			return fmt.Errorf("milestone %s: %w", m.MilestoneID, err)
		}
		if err := ValidateWorkflowInputTemplates(m.WorkflowInputs); err != nil {
			return fmt.Errorf("milestone %s: %w", m.MilestoneID, err)
		}
		switch m.Mode {
		case "manual", "ci_auto", "script", "agent_auto":
		default:
			return fmt.Errorf("invalid milestone mode %q for %s", m.Mode, m.MilestoneID)
		}
		if m.Mode == "script" {
			if err := ValidateScriptPath(m.Script); err != nil {
				return fmt.Errorf("milestone %s: %w", m.MilestoneID, err)
			}
		}
		if m.Mode == "ci_auto" {
			for _, job := range environmentJobNames(m) {
				key := strings.ToLower(m.Workflow) + "\x00" + job
				if env, ok := environmentJobs[key]; ok && env != m.Environment {
					return fmt.Errorf("environments require distinct workflow or job evidence for %s", m.Workflow)
				}
				environmentJobs[key] = m.Environment
			}
			if m.Workflow == "" {
				return fmt.Errorf("workflow is required for ci_auto milestone %q", m.MilestoneID)
			}
			if m.Trigger != TriggerObserve && m.Trigger != TriggerDispatch {
				return fmt.Errorf("invalid trigger %q for milestone %q", m.Trigger, m.MilestoneID)
			}
		}
	}
	return nil
}

func environmentJobNames(m ProjectMilestoneSpec) []string {
	if len(m.Platforms) == 0 {
		return []string{""}
	}
	var jobs []string
	for _, job := range m.Platforms {
		jobs = append(jobs, job)
	}
	return jobs
}

// ValidateScriptPath ensures a milestone script path is strictly a clean repository-relative
// path without parent traversal, absolute roots, backslashes, or shell metacharacters.
func ValidateScriptPath(raw string) error {
	s := strings.TrimSpace(raw)
	if s == "" {
		return errors.New("script path is required for script milestone")
	}
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "\\") || strings.ContainsAny(s, "\\:\x00;|`$\n\r") {
		return fmt.Errorf("invalid script path %q (must be a clean relative repository path)", s)
	}
	cleaned := path.Clean(s)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || !fs.ValidPath(cleaned) {
		return fmt.Errorf("invalid script path %q (path traversal is not allowed)", s)
	}
	return nil
}

// rollbackBaselineTime is independent of release finalization. A post-release
// gate may itself verify the next rollback baseline before the release closes.
func (r Release) rollbackBaselineTime() string {
	if r.State == ReleaseReleased {
		return r.Deployment.DeployedAt
	}
	if (r.State != ReleaseTesting && r.State != ReleaseReadyForDeploy) || !ValidCommitRevision(r.Deployment.CandidateSHA) {
		return ""
	}
	if r.PostDeploy != nil && (r.PostDeploy.Status == PostDeployDrifted || r.PostDeploy.Status == PostDeployDegraded) {
		return ""
	}
	// Replanning retains receipts. Require current candidate bindings on every
	// deployed stage, and positive evidence that only post-release work remains.
	binding := r.Deployment.CandidateBindingHash()
	pendingPost := false
	for _, stage := range r.TargetIDs {
		if r.StageStates[stage] == ReleaseReleased {
			if r.StageDeployedSHA[stage] != binding || r.StageBlockedByUpstream(stage) {
				return ""
			}
			continue
		}
		post := false
		for _, m := range r.TestSchedule {
			if m.StageID != stage || m.Environment == "" {
				continue
			}
			if m.Environment != string(EnvPostRelease) {
				return ""
			}
			post = true
		}
		if !post {
			return ""
		}
		pendingPost = true
	}
	if !pendingPost {
		return ""
	}
	// Only the latest production receipt can describe the current deployment.
	for i := len(r.DeploymentReceipts) - 1; i >= 0; i-- {
		rc := r.DeploymentReceipts[i]
		if rc.Environment != EnvProduction {
			continue
		}
		if !slices.Contains(r.TargetIDs, rc.StageID) || r.StageStates[rc.StageID] != ReleaseReleased ||
			rc.Version != r.Version || rc.CandidateSHA != r.Deployment.CandidateSHA || rc.DeployDecisionID == "" {
			return ""
		}
		return rc.DeployedAt
	}
	return ""
}

func (p Project) lastDeployedRelease(releases map[string]Release) Release {
	var latest time.Time
	var chosen Release
	for _, r := range releases {
		if r.ProjectID != p.ProjectID || r.Zone != p.Zone || r.WorkspaceID != p.WorkspaceID || r.TargetRepoID != p.RepoID {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, r.rollbackBaselineTime())
		if err != nil {
			continue
		}
		if at.After(latest) || at.Equal(latest) && r.ReleaseID > chosen.ReleaseID {
			latest, chosen = at, r
		}
	}
	return chosen
}

// LastDeployedTag selects the most recently deployed release in this target.
func (p Project) LastDeployedTag(releases map[string]Release) string {
	if p.RollbackRefPolicy != "last_deployed_tag" {
		return ""
	}
	chosen := p.lastDeployedRelease(releases)
	if p.DeploymentMode == DeployModeSync && ValidCommitRevision(chosen.Deployment.CandidateSHA) {
		return chosen.Deployment.CandidateSHA
	}
	return chosen.Version
}

// LastDeployedCommit uses the same release as the tag when Git lacks the tag.
func (p Project) LastDeployedCommit(releases map[string]Release) string {
	sha := p.lastDeployedRelease(releases).Deployment.CandidateSHA
	if ValidCommitRevision(sha) {
		return sha
	}
	return ""
}

// PredefinedWorkflowInputVars lists all supported {variable} placeholders for CI workflow_inputs.
var PredefinedWorkflowInputVars = map[string]bool{
	"release_id":       true,
	"version":          true,
	"title":            true,
	"release_date":     true,
	"candidate_sha":    true,
	"short_sha":        true,
	"previous_tag":     true,
	"stage_id":         true,
	"stage_name":       true,
	"environment":      true,
	"strategy":         true,
	"repo_id":          true,
	"branch":           true,
	"gate_id":          true,
	"gate_title":       true,
	"test_environment": true,
	"included_cases":   true,
	"included_issues":  true,
}

var workflowVarPattern = regexp.MustCompile(`\{([a-zA-Z0-9_]+)\}`)

// ValidateWorkflowInputTemplates rejects unknown {var} placeholders at configuration time.
func ValidateWorkflowInputTemplates(inputs map[string]string) error {
	for k, tmpl := range inputs {
		if strings.TrimSpace(k) == "" {
			return errors.New("workflow_inputs key cannot be empty")
		}
		for _, m := range workflowVarPattern.FindAllStringSubmatch(tmpl, -1) {
			if len(m) < 2 {
				continue
			}
			if !PredefinedWorkflowInputVars[m[1]] {
				return fmt.Errorf("workflow_inputs[%s]: unknown variable {%s}", k, m[1])
			}
		}
	}
	return nil
}

// ExpandWorkflowInputs resolves {variable} placeholders against vars while preserving constants.
func ExpandWorkflowInputs(templates map[string]string, vars map[string]string) (map[string]string, error) {
	if len(templates) == 0 {
		return nil, nil
	}
	if err := ValidateWorkflowInputTemplates(templates); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(templates))
	for k, tmpl := range templates {
		out[k] = workflowVarPattern.ReplaceAllStringFunc(tmpl, func(match string) string {
			name := match[1 : len(match)-1]
			return vars[name]
		})
	}
	return out, nil
}
