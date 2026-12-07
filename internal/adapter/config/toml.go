package config

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

var (
	ErrEndpointNotConfigured   = errors.New("endpoint profile is not defined in nerv.toml")
	ErrDeploymentTierViolation = errors.New("nerv.toml violates declared deployment_tier security constraints")
)

const (
	TierAirgapped   = "airgapped"
	TierVPCPrivate  = "vpc-private"
	TierHybridZones = "hybrid-zones"
)

// DelegateProfile holds optional operator-configured executable path, default model, and family overrides
// under `[delegates.<harness>]` in nerv.toml.
type DelegateProfile struct {
	Name        string
	Binary      string
	Model       string
	ModelFamily string
}

// CanaryMetricSpec defines an operator-allowlisted Prometheus PromQL metric check (`[integrations.<name>.metrics.<key>]`).
type CanaryMetricSpec struct {
	Key         string  `json:"key"`
	Query       string  `json:"query"`
	Threshold   float64 `json:"threshold"`
	Unit        string  `json:"unit,omitempty"`
	Direction   string  `json:"direction,omitempty"` // "max" (default) | "min"
	Baseline    float64 `json:"baseline,omitempty"`
	HasBaseline bool    `json:"has_baseline,omitempty"`
}

// IntegrationProfile configures a Thin Governance Envelope external connector (`[integrations.<name>]` in nerv.toml).
// Credentials are referenced strictly via environment variable names (`auth_env`, `webhook_secret_env`), never inline secrets.
type IntegrationProfile struct {
	IssueFeatures     []string                    `json:"issue_features,omitempty"`
	Name              string                      `json:"name"`
	Provider          string                      `json:"provider"`                     // "github" | "gitlab" | "confluence" | "argocd" | "prometheus" | "jira" | "linear" | "sentry" | "alertmanager" | "slack" | "webhook"
	Repo              string                      `json:"repo,omitempty"`               // "owner/repo" for github, "group/project" for gitlab
	Project           string                      `json:"project,omitempty"`            // project/space key for jira/linear/confluence
	ParentPageID      string                      `json:"parent_page_id,omitempty"`     // optional Confluence parent page ID for published reports/release notes
	App               string                      `json:"app,omitempty"`                // default Argo CD application name
	CanaryWindow      string                      `json:"canary_window,omitempty"`      // default Prometheus canary observation window (e.g. "15m")
	Metrics           map[string]CanaryMetricSpec `json:"metrics,omitempty"`            // allowlisted Prometheus canary metric definitions
	Zone              zone.Zone                   `json:"zone"`                         // defaults to "open" (external inputs tainted fail-closed)
	APIBaseURL        string                      `json:"api_base_url"`                 // defaults to "https://api.github.com" for github
	SyncMode          string                      `json:"sync_mode"`                    // "envelope_only"
	AuthEnv           string                      `json:"auth_env,omitempty"`           // env var holding API bearer token
	WebhookSecretEnv  string                      `json:"webhook_secret_env,omitempty"` // env var holding webhook HMAC/token secret
	Labels            []string                    `json:"labels,omitempty"`
	RequiredWorkflows []string                    `json:"required_workflows,omitempty"`  // required CI workflow/job names for candidate_sha verification
	AllowOutboundPush bool                        `json:"allow_outbound_push,omitempty"` // required to push secure metadata to non-private SaaS hosts
	AutoPR            bool                        `json:"auto_pr,omitempty"`             // push case work branch and open PR/MR instead of local merge
}

// JudgeProfile configures a dedicated LLM judge agent for a security zone (`[judges.<zone>]` in nerv.toml).
// It runs via a selected runtime delegate (agy, codex, claude, magi, opencode) or an optional [endpoints.<name>] profile.
type JudgeProfile struct {
	Zone            zone.Zone `json:"zone"`
	Delegate        string    `json:"delegate,omitempty"`
	EndpointProfile string    `json:"endpoint_profile,omitempty"`
	Model           string    `json:"model"`
	IssueFeatures   []string  `json:"issue_features,omitempty"`
}

// VaultProfile configures an Obsidian-compatible local Markdown directory (`[vaults.<name>]` in nerv.toml)
// for reference-only Case/Decision document attachment and closed-Case/Release Markdown publication.
type VaultProfile struct {
	Name string    `json:"name"`
	Path string    `json:"path"`
	Zone zone.Zone `json:"zone"` // defaults to "secure"
}

// SchedulerProfile configures the background polling, idle Dream consolidation, and Stale artifact triage worker (`[scheduler]` in nerv.toml).
type SchedulerProfile struct {
	Enabled          bool   `json:"enabled"`
	SyncInterval     string `json:"sync_interval,omitempty"`  // e.g. "2m"
	DreamInterval    string `json:"dream_interval,omitempty"` // e.g. "30m"
	StaleInterval    string `json:"stale_interval,omitempty"` // e.g. "15m"
	OpenStaleCases   bool   `json:"open_stale_cases,omitempty"`
	AutoProposeCases bool   `json:"auto_propose_cases,omitempty"`
}

// Config holds operator-authorized deployment tier, endpoint profiles, repository roots, delegate overrides,
// external tracker/CI/runbook/GitOps/canary connectors, local Markdown vaults, and background scheduler settings loaded from nerv.toml.
type Config struct {
	DeploymentTier string
	Endpoints      map[string]zone.EndpointProfile
	Repos          map[string]string
	Workspaces     map[string]workspace.Workspace
	Projects       map[string]delivery.Project
	Delegates      map[string]DelegateProfile
	Judges         map[zone.Zone]JudgeProfile
	Integrations   map[string]IntegrationProfile
	Vaults         map[string]VaultProfile
	Scheduler      SchedulerProfile
}

// Load parses a minimal TOML configuration defining [endpoints.<name>], [repos.<id>], [delegates.<name>],
// and [integrations.<name>] sections, preserving '#' characters inside quoted string values.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return loadReader(f, path)
}

func loadReader(r io.Reader, path string) (*Config, error) {
	cfg := &Config{
		Endpoints:    make(map[string]zone.EndpointProfile),
		Repos:        make(map[string]string),
		Workspaces:   make(map[string]workspace.Workspace),
		Projects:     make(map[string]delivery.Project),
		Delegates:    make(map[string]DelegateProfile),
		Judges:       make(map[zone.Zone]JudgeProfile),
		Integrations: make(map[string]IntegrationProfile),
		Vaults:       make(map[string]VaultProfile),
	}
	var currentKind, currentSection, currentSubKey string

	sc := bufio.NewScanner(r)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(stripTOMLComment(sc.Text()))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[[") && strings.HasSuffix(line, "]]") {
			sec := strings.TrimSpace(line[2 : len(line)-2])
			currentSubKey = ""
			if rest, ok := strings.CutPrefix(sec, "projects."); ok {
				if pid, ok := strings.CutSuffix(rest, ".milestones.required"); ok {
					pr := cfg.Projects[pid]
					idx := len(pr.Milestones) - 1
					if idx < 0 {
						return nil, fmt.Errorf("%s:%d: required test must follow its milestone", path, lineNo)
					}
					pr.Milestones[idx].Required = append(pr.Milestones[idx].Required, delivery.TestRequirement{})
					cfg.Projects[pid] = pr
					currentKind, currentSection = "milestone_requirement", pid
					continue
				}
				if projID, ok2 := strings.CutSuffix(rest, ".milestones"); ok2 && strings.TrimSpace(projID) != "" {
					pid := strings.TrimSpace(projID)
					currentKind = "project_milestone"
					currentSection = pid
					pr := cfg.Projects[pid]
					pr.ProjectID = pid
					pr.Milestones = append(pr.Milestones, delivery.ProjectMilestoneSpec{})
					cfg.Projects[pid] = pr
					continue
				}
			}
			currentKind = ""
			currentSection = ""
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			sec := strings.TrimSpace(line[1 : len(line)-1])
			currentSubKey = ""
			if sec == "scheduler" {
				currentKind = "scheduler"
				currentSection = "scheduler"
				cfg.Scheduler.Enabled = true
				continue
			}
			if epRest, ok := strings.CutPrefix(sec, "endpoints."); ok && strings.TrimSpace(epRest) != "" {
				if idx := strings.Index(epRest, ".models."); idx > 0 {
					epName := strings.TrimSpace(epRest[:idx])
					rawModelKey := strings.TrimSpace(epRest[idx+len(".models."):])
					modelName := rawModelKey
					if len(rawModelKey) >= 2 && ((rawModelKey[0] == '"' && rawModelKey[len(rawModelKey)-1] == '"') || (rawModelKey[0] == '\'' && rawModelKey[len(rawModelKey)-1] == '\'')) {
						uq, uErr := unquoteString(rawModelKey)
						if uErr != nil {
							return nil, fmt.Errorf("%s:%d: %w", path, lineNo, uErr)
						}
						modelName = strings.TrimSpace(uq)
					}
					if epName == "" || modelName == "" {
						return nil, fmt.Errorf("%s:%d: invalid endpoint model section [%s]", path, lineNo, sec)
					}
					currentKind = "endpoint_model"
					currentSection = epName
					currentSubKey = modelName
					ep := cfg.Endpoints[epName]
					ep.Name = epName
					found := false
					for _, m := range ep.Models {
						if m.Name == modelName {
							found = true
							break
						}
					}
					if !found {
						ep.Models = append(ep.Models, zone.EndpointModel{Name: modelName})
					}
					cfg.Endpoints[epName] = ep
					continue
				}
				currentKind = "endpoint"
				currentSection = strings.TrimSpace(epRest)
				ep := cfg.Endpoints[currentSection]
				ep.Name = currentSection
				cfg.Endpoints[currentSection] = ep
				continue
			}
			if id, ok := strings.CutPrefix(sec, "workspaces."); ok {
				if wid, pid, nested := strings.Cut(id, ".projects."); nested {
					if !workspace.ValidID(wid) || !workspace.ValidID(pid) {
						return nil, fmt.Errorf("invalid workspace project %q", id)
					}
					ws := cfg.Workspaces[wid]
					if ws.Projects == nil {
						ws.Projects = map[string]workspace.Project{}
					}
					if _, dup := ws.Projects[pid]; dup {
						return nil, fmt.Errorf("duplicate workspace project %q", id)
					}
					ws.Projects[pid] = workspace.Project{ID: pid, Name: pid}
					cfg.Workspaces[wid] = ws
					currentKind, currentSection, currentSubKey = "workspace_project", wid, pid
					continue
				}
				if !workspace.ValidID(id) {
					return nil, fmt.Errorf("%s:%d: invalid workspace ID", path, lineNo)
				}
				ws := cfg.Workspaces[id]
				if ws.ID != "" {
					return nil, fmt.Errorf("duplicate workspace %q", id)
				}
				currentKind, currentSection = "workspace", id
				ws.ID, ws.Name = id, id
				cfg.Workspaces[id] = ws
				continue
			}
			if repoID, ok := strings.CutPrefix(sec, "repos."); ok && strings.TrimSpace(repoID) != "" {
				currentKind = "repo"
				currentSection = strings.TrimSpace(repoID)
				continue
			}
			if projID, ok := strings.CutPrefix(sec, "projects."); ok && strings.TrimSpace(projID) != "" {
				pid := strings.TrimSpace(projID)
				currentKind = "project"
				currentSection = pid
				pr := cfg.Projects[pid]
				pr.ProjectID = pid
				cfg.Projects[pid] = pr
				continue
			}
			if delName, ok := strings.CutPrefix(sec, "delegates."); ok && strings.TrimSpace(delName) != "" {
				currentKind = "delegate"
				currentSection = strings.TrimSpace(delName)
				dp := cfg.Delegates[currentSection]
				dp.Name = currentSection
				cfg.Delegates[currentSection] = dp
				continue
			}
			if intRest, ok := strings.CutPrefix(sec, "integrations."); ok && strings.TrimSpace(intRest) != "" {
				if idx := strings.Index(intRest, ".metrics."); idx > 0 {
					intName := strings.TrimSpace(intRest[:idx])
					metricKey := strings.TrimSpace(intRest[idx+len(".metrics."):])
					if intName != "" && metricKey != "" {
						currentKind = "integration_metric"
						currentSection = intName
						currentSubKey = metricKey
						ip := cfg.Integrations[intName]
						ip.Name = intName
						if ip.Zone == "" {
							ip.Zone = zone.Open
						}
						if ip.SyncMode == "" {
							ip.SyncMode = "envelope_only"
						}
						if ip.Provider == "" && strings.EqualFold(intName, "prometheus") {
							ip.Provider = "prometheus"
						}
						if ip.Metrics == nil {
							ip.Metrics = make(map[string]CanaryMetricSpec)
						}
						ms := ip.Metrics[metricKey]
						ms.Key = metricKey
						ip.Metrics[metricKey] = ms
						cfg.Integrations[intName] = ip
						continue
					}
				}
				currentKind = "integration"
				currentSection = strings.TrimSpace(intRest)
				ip := cfg.Integrations[currentSection]
				ip.Name = currentSection
				if ip.Zone == "" {
					ip.Zone = zone.Open
				}
				if ip.SyncMode == "" {
					ip.SyncMode = "envelope_only"
				}
				switch strings.ToLower(currentSection) {
				case "github", "gitlab", "confluence", "argocd", "prometheus", "jira", "linear", "sentry", "alertmanager", "slack", "webhook":
					if ip.Provider == "" {
						ip.Provider = strings.ToLower(currentSection)
					}
				}
				cfg.Integrations[currentSection] = ip
				continue
			}
			if judgeKey, ok := strings.CutPrefix(sec, "judges."); ok && strings.TrimSpace(judgeKey) != "" {
				currentKind = "judge"
				currentSection = strings.TrimSpace(judgeKey)
				z := zone.Zone(currentSection)
				jp := cfg.Judges[z]
				jp.Zone = z
				cfg.Judges[z] = jp
				continue
			}
			if vaultName, ok := strings.CutPrefix(sec, "vaults."); ok && strings.TrimSpace(vaultName) != "" {
				currentKind = "vault"
				currentSection = strings.TrimSpace(vaultName)
				vp := cfg.Vaults[currentSection]
				vp.Name = currentSection
				if vp.Zone == "" {
					vp.Zone = zone.Secure
				}
				cfg.Vaults[currentSection] = vp
				continue
			}
			currentKind = ""
			currentSection = ""
			continue
		}
		if currentSection == "" {
			k, rawVal, ok := strings.Cut(line, "=")
			if !ok {
				return nil, fmt.Errorf("%s:%d: invalid key=value syntax", path, lineNo)
			}
			if strings.TrimSpace(k) == "deployment_tier" {
				tier, err := unquoteString(strings.TrimSpace(rawVal))
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				cfg.DeploymentTier = strings.TrimSpace(tier)
			}
			continue
		}
		k, rawVal, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("%s:%d: invalid key=value syntax", path, lineNo)
		}
		key := strings.TrimSpace(k)
		val := strings.TrimSpace(rawVal)
		if currentKind == "workspace_project" {
			ws := cfg.Workspaces[currentSection]
			pr := ws.Projects[currentSubKey]
			var err error
			switch key {
			case "name":
				pr.Name, err = unquoteString(val)
			case "description":
				pr.Description, err = unquoteString(val)
			case "repositories":
				pr.Repositories, err = parseCasePreservingArray(val)
			case "resources":
				pr.Resources, err = parseCasePreservingArray(val)
			case "deployment_targets":
				pr.Targets, err = parseCasePreservingArray(val)
			default:
				return nil, fmt.Errorf("%s:%d: unknown project field %q", path, lineNo, key)
			}
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			ws.Projects[currentSubKey] = pr
			continue
		}
		if currentKind == "workspace" {
			ws := cfg.Workspaces[currentSection]
			var err error
			switch key {
			case "name":
				ws.Name, err = unquoteString(val)
			case "description":
				ws.Description, err = unquoteString(val)
			case "repositories":
				ws.Repositories, err = parseCasePreservingArray(val)
			case "seats":
				ws.Seats, err = parseCasePreservingArray(val)
			case "connectors":
				ws.Connectors, err = parseCasePreservingArray(val)
			default:
				return nil, fmt.Errorf("%s:%d: unknown workspace field %q", path, lineNo, key)
			}
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			cfg.Workspaces[currentSection] = ws
			continue
		}
		if currentKind == "repo" {
			if key == "path" {
				s, err := unquoteString(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				cfg.Repos[currentSection] = s
			}
			continue
		}
		if currentKind == "project" {
			pr := cfg.Projects[currentSection]
			if key == "upstream_targets" {
				arr, err := parseStringOrArray(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				pr.UpstreamTargets = arr
				cfg.Projects[currentSection] = pr
				continue
			}
			s, err := unquoteString(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			switch key {
			case "workspace_id":
				pr.WorkspaceID = s
			case "name":
				pr.Name = s
			case "description":
				pr.Description = s
			case "zone":
				pr.Zone = zone.Zone(strings.TrimSpace(s))
			case "repo_id":
				pr.RepoID = strings.TrimSpace(s)
			case "default_branch":
				pr.DefaultBranch = strings.TrimSpace(s)
			case "version_scheme":
				pr.VersionScheme = strings.TrimSpace(s)
			case "tag_pattern":
				pr.TagPattern = strings.TrimSpace(s)
			case "ci_connector":
				pr.CIConnector = strings.TrimSpace(s)
			case "deployment_mode":
				pr.DeploymentMode = s
			case "gitops_connector":
				pr.GitOpsConnector = strings.TrimSpace(s)
			case "gitops_app":
				pr.GitOpsApp = strings.TrimSpace(s)
			case "canary_connector":
				pr.CanaryConnector = strings.TrimSpace(s)
			case "canary_window":
				pr.CanaryWindow = strings.TrimSpace(s)
			case "doc_target":
				pr.DocTarget = strings.TrimSpace(s)
			case "default_planner_seat":
				pr.DefaultPlannerSeat = strings.TrimSpace(s)
			case "default_environment":
				pr.DefaultEnvironment = delivery.DeployEnvironment(strings.TrimSpace(s))
			case "default_strategy":
				pr.DefaultStrategy = delivery.DeployStrategy(strings.TrimSpace(s))
			case "rollback_ref_policy":
				pr.RollbackRefPolicy = strings.TrimSpace(s)
			case "milestone_source":
				pr.MilestoneSource = delivery.MilestoneSource(strings.TrimSpace(s))
			case "repo_milestone_file":
				pr.RepoMilestoneFile = strings.TrimSpace(s)
			}
			cfg.Projects[currentSection] = pr
			continue
		}
		if currentKind == "milestone_requirement" {
			pr := cfg.Projects[currentSection]
			rules := pr.Milestones[len(pr.Milestones)-1].Required
			rule := &rules[len(rules)-1]
			var err error
			switch key {
			case "test_id":
				rule.ID, err = unquoteString(val)
			case "platforms":
				rule.Platforms, err = parseCasePreservingArray(val)
			case "requirement":
				rule.Requirement, err = unquoteString(val)
			case "pr":
				rule.PR, err = strconv.Atoi(val)
			default:
				return nil, fmt.Errorf("%s:%d: unknown test requirement field %q", path, lineNo, key)
			}
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			continue
		}
		if currentKind == "project_milestone" {
			pr := cfg.Projects[currentSection]
			if len(pr.Milestones) == 0 {
				continue
			}
			idx := len(pr.Milestones) - 1
			if key == "platforms" {
				pm, err := parseInlineStringMapTOML(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				pr.Milestones[idx].Platforms = pm
			} else if key == "workflow_inputs" {
				wm, err := parseInlineStringMapTOML(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				pr.Milestones[idx].WorkflowInputs = wm
			} else if key == "labels" {
				ll, err := parseStringArrayPreserveCase(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				pr.Milestones[idx].Labels = ll
			} else if key == "script_args" {
				sa, err := parseStringArrayPreserveCase(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				pr.Milestones[idx].ScriptArgs = sa
			} else if key == "detached" {
				b, err := strconv.ParseBool(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				pr.Milestones[idx].Detached = b
			} else if key == "checklist" {
				cl, err := parseStringArrayPreserveCase(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				pr.Milestones[idx].Checklist = cl
			} else if key == "attachments" {
				am, err := parseInlineStringMapTOML(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				keys := make([]string, 0, len(am))
				for k := range am {
					keys = append(keys, k)
				}
				slices.Sort(keys)
				var atts []delivery.MilestoneAttachment
				for _, title := range keys {
					atts = append(atts, delivery.MilestoneAttachment{Title: title, URL: am[title]})
				}
				pr.Milestones[idx].Attachments = atts
			} else {
				s, err := unquoteString(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				switch key {
				case "environment":
					pr.Milestones[idx].Environment = s
				case "test_kind":
					pr.Milestones[idx].TestKind = s
				case "milestone_id":
					pr.Milestones[idx].MilestoneID = strings.TrimSpace(s)
				case "title":
					pr.Milestones[idx].Title = strings.TrimSpace(s)
				case "mode":
					pr.Milestones[idx].Mode = strings.TrimSpace(s)
				case "workflow":
					pr.Milestones[idx].Workflow = strings.TrimSpace(s)
				case "script":
					pr.Milestones[idx].Script = strings.TrimSpace(s)
				case "trigger":
					pr.Milestones[idx].Trigger = strings.TrimSpace(s)
				case "report":
					pr.Milestones[idx].Report = strings.TrimSpace(s)
				case "publish_artifact":
					pr.Milestones[idx].PublishArtifact = strings.TrimSpace(s)
				}
			}
			cfg.Projects[currentSection] = pr
			continue
		}
		if currentKind == "delegate" {
			dp := cfg.Delegates[currentSection]
			s, err := unquoteString(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			switch key {
			case "binary":
				dp.Binary = strings.TrimSpace(s)
			case "model":
				dp.Model = strings.TrimSpace(s)
			case "model_family":
				dp.ModelFamily = strings.TrimSpace(s)
			}
			cfg.Delegates[currentSection] = dp
			continue
		}
		if currentKind == "scheduler" {
			switch key {
			case "enabled":
				b, err := strconv.ParseBool(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: invalid bool for scheduler.enabled: %w", path, lineNo, err)
				}
				cfg.Scheduler.Enabled = b
			case "open_stale_cases":
				b, err := strconv.ParseBool(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: invalid bool for scheduler.open_stale_cases: %w", path, lineNo, err)
				}
				cfg.Scheduler.OpenStaleCases = b
			case "auto_propose_cases":
				b, err := strconv.ParseBool(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: invalid bool for scheduler.auto_propose_cases: %w", path, lineNo, err)
				}
				cfg.Scheduler.AutoProposeCases = b
			case "sync_interval", "dream_interval", "stale_interval":
				s, err := unquoteString(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				s = strings.TrimSpace(s)
				switch key {
				case "sync_interval":
					cfg.Scheduler.SyncInterval = s
				case "dream_interval":
					cfg.Scheduler.DreamInterval = s
				case "stale_interval":
					cfg.Scheduler.StaleInterval = s
				}
			}
			continue
		}
		if currentKind == "integration_metric" {
			ip := cfg.Integrations[currentSection]
			ms := ip.Metrics[currentSubKey]
			switch key {
			case "threshold":
				fv, err := strconv.ParseFloat(val, 64)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: invalid float for threshold: %w", path, lineNo, err)
				}
				ms.Threshold = fv
			case "baseline":
				fv, err := strconv.ParseFloat(val, 64)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: invalid float for baseline: %w", path, lineNo, err)
				}
				ms.Baseline = fv
				ms.HasBaseline = true
			default:
				s, err := unquoteString(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				s = strings.TrimSpace(s)
				switch key {
				case "query":
					ms.Query = s
				case "unit":
					ms.Unit = s
				case "direction":
					ms.Direction = strings.ToLower(s)
				}
			}
			ip.Metrics[currentSubKey] = ms
			cfg.Integrations[currentSection] = ip
			continue
		}
		if currentKind == "endpoint_model" {
			ep := cfg.Endpoints[currentSection]
			mIdx := -1
			for i := range ep.Models {
				if ep.Models[i].Name == currentSubKey {
					mIdx = i
					break
				}
			}
			if mIdx < 0 {
				ep.Models = append(ep.Models, zone.EndpointModel{Name: currentSubKey})
				mIdx = len(ep.Models) - 1
			}
			switch key {
			case "context_tokens", "output_tokens":
				n, err := strconv.Atoi(val)
				if err != nil || n < 1 {
					return nil, fmt.Errorf("%s:%d: %s must be a positive integer", path, lineNo, key)
				}
				if key == "context_tokens" {
					ep.Models[mIdx].ContextTokens = n
				} else {
					ep.Models[mIdx].OutputTokens = n
				}
			case "modalities", "model_modalities":
				list, err := parseStringOrArray(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				for _, m := range list {
					if m != "text" && m != "multimodal" && m != "image_gen" {
						return nil, fmt.Errorf("%s:%d: unknown model modality %q", path, lineNo, m)
					}
				}
				ep.Models[mIdx].Modalities = list
			case "capabilities":
				list, err := parseStringOrArray(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				for _, capName := range list {
					if !isValidEndpointCapability(capName) {
						return nil, fmt.Errorf("%s:%d: unknown capability %q", path, lineNo, capName)
					}
				}
				ep.Models[mIdx].Capabilities = list
			default:
				return nil, fmt.Errorf("%s:%d: unsupported key %q in [endpoints.%s.models.%q]", path, lineNo, key, currentSection, currentSubKey)
			}
			cfg.Endpoints[currentSection] = ep
			continue
		}
		if currentKind == "vault" {
			vp := cfg.Vaults[currentSection]
			s, err := unquoteString(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			s = strings.TrimSpace(s)
			switch key {
			case "path":
				vp.Path = s
			case "zone":
				vp.Zone = zone.Zone(s)
			}
			cfg.Vaults[currentSection] = vp
			continue
		}
		if currentKind == "integration" {
			ip := cfg.Integrations[currentSection]
			switch key {
			case "token", "secret", "webhook_secret", "api_key", "password":
				return nil, fmt.Errorf("%s:%d: inline secret %q is forbidden in [integrations.%s]; use auth_env / webhook_secret_env instead", path, lineNo, key, currentSection)
			case "labels":
				lbls, err := parseStringOrArray(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				ip.Labels = lbls
			case "issue_features":
				features, err := parseCasePreservingArray(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				ip.IssueFeatures = features
			case "required_workflows":
				wfs, err := parseCasePreservingArray(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				ip.RequiredWorkflows = wfs
			case "allow_outbound_push":
				b, err := strconv.ParseBool(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: invalid bool for allow_outbound_push: %w", path, lineNo, err)
				}
				ip.AllowOutboundPush = b
			case "auto_pr":
				b, err := strconv.ParseBool(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: invalid bool for auto_pr: %w", path, lineNo, err)
				}
				ip.AutoPR = b
			default:
				s, err := unquoteString(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				s = strings.TrimSpace(s)
				switch key {
				case "provider":
					ip.Provider = strings.ToLower(s)
				case "repo":
					ip.Repo = s
				case "project", "space_key":
					ip.Project = s
				case "parent_page_id":
					ip.ParentPageID = s
				case "app":
					ip.App = s
				case "canary_window":
					ip.CanaryWindow = s
				case "zone":
					ip.Zone = zone.Zone(s)
				case "api_base_url":
					ip.APIBaseURL = s
				case "sync_mode":
					ip.SyncMode = s
				case "auth_env":
					ip.AuthEnv = s
				case "webhook_secret_env":
					ip.WebhookSecretEnv = s
				}
			}
			cfg.Integrations[currentSection] = ip
			continue
		}
		if currentKind == "judge" {
			z := zone.Zone(currentSection)
			jp := cfg.Judges[z]
			switch key {
			case "issue_features":
				features, err := parseCasePreservingArray(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				jp.IssueFeatures = features
			default:
				s, err := unquoteString(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				s = strings.TrimSpace(s)
				switch key {
				case "zone":
					jp.Zone = zone.Zone(s)
				case "delegate", "harness":
					jp.Delegate = strings.ToLower(s)
				case "endpoint_profile", "endpoint":
					jp.EndpointProfile = s
				case "model":
					jp.Model = s
				}
			}
			cfg.Judges[z] = jp
			continue
		}
		ep := cfg.Endpoints[currentSection]
		switch key {
		case "zone":
			s, err := unquoteString(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			ep.Zone = zone.Zone(s)
		case "base_url":
			s, err := unquoteString(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			ep.BaseURL = s
		case "approved_for_secure":
			b, err := strconv.ParseBool(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: invalid bool for approved_for_secure: %w", path, lineNo, err)
			}
			ep.ApprovedForSecure = b
		case "auth_env":
			s, err := unquoteString(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			ep.AuthEnv = s
		case "auth_mode":
			s, err := unquoteString(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			mode := strings.ToLower(strings.TrimSpace(s))
			switch mode {
			case "", zone.AuthModeNone, zone.AuthModeCodexOAuth, zone.AuthModeGeminiOAuth:
				ep.AuthMode = mode
			default:
				return nil, fmt.Errorf("%s:%d: unsupported auth_mode %q in [endpoints.%s] (expected \"none\", \"codex_oauth\", or \"gemini_oauth\")", path, lineNo, s, currentSection)
			}
		case "harnesses", "model_modalities", "capabilities", "models":
			list, err := parseStringOrArray(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			switch key {
			case "harnesses":
				ep.Harnesses = list
			case "model_modalities":
				for _, m := range list {
					if m != "text" && m != "multimodal" && m != "image_gen" {
						return nil, fmt.Errorf("%s:%d: unknown model modality %q", path, lineNo, m)
					}
				}
				ep.ModelModalities = list
			case "capabilities":
				for _, capName := range list {
					if !isValidEndpointCapability(capName) {
						return nil, fmt.Errorf("%s:%d: unknown capability %q", path, lineNo, capName)
					}
				}
				ep.Capabilities = list
			case "models":
				for _, mName := range list {
					clean := strings.TrimSpace(mName)
					if clean == "" {
						continue
					}
					exists := false
					for _, existing := range ep.Models {
						if existing.Name == clean {
							exists = true
							break
						}
					}
					if !exists {
						ep.Models = append(ep.Models, zone.EndpointModel{Name: clean})
					}
				}
			}
		case "fallback_model":
			s, err := unquoteString(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			ep.FallbackModel = s
		case "allowed_domains":
			doms, err := parseStringOrArray(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			ep.AllowedDomains = doms
		}
		cfg.Endpoints[currentSection] = ep
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	for name, ip := range cfg.Integrations {
		if ip.Provider == "" {
			ip.Provider = "webhook"
		}
		if ip.Provider == "github" && ip.APIBaseURL == "" {
			ip.APIBaseURL = "https://api.github.com"
		}
		if ip.Provider == "gitlab" && ip.APIBaseURL == "" {
			ip.APIBaseURL = "https://gitlab.com/api/v4"
		}
		if ip.Provider == "sentry" && ip.APIBaseURL == "" {
			ip.APIBaseURL = "https://sentry.io"
		}
		if !ip.Zone.Valid() {
			return nil, fmt.Errorf("%s: [integrations.%s]: %w (%q)", path, name, zone.ErrInvalidZone, ip.Zone)
		}
		if ip.SyncMode != "envelope_only" {
			return nil, fmt.Errorf("%s: [integrations.%s]: sync_mode must be \"envelope_only\" (got %q)", path, name, ip.SyncMode)
		}
		cfg.Integrations[name] = ip
	}
	cfgDir := filepath.Dir(path)
	for name, vp := range cfg.Vaults {
		if strings.TrimSpace(vp.Path) == "" {
			return nil, fmt.Errorf("%s: [vaults.%s]: path is required", path, name)
		}
		if !filepath.IsAbs(vp.Path) && cfgDir != "" && cfgDir != "." {
			vp.Path = filepath.Clean(filepath.Join(cfgDir, vp.Path))
		}
		if !vp.Zone.Valid() {
			return nil, fmt.Errorf("%s: [vaults.%s]: %w (%q)", path, name, zone.ErrInvalidZone, vp.Zone)
		}
		cfg.Vaults[name] = vp
	}
	for _, ep := range cfg.Endpoints {
		for _, model := range ep.Models {
			if (model.ContextTokens == 0) != (model.OutputTokens == 0) || model.OutputTokens > model.ContextTokens {
				return nil, fmt.Errorf("%s: endpoint %s model %s requires both token limits with output_tokens <= context_tokens", path, ep.Name, model.Name)
			}
		}
	}
	for k, jp := range cfg.Judges {
		if jp.Zone == "" {
			jp.Zone = k
		}
		if !jp.Zone.Valid() {
			return nil, fmt.Errorf("%s: [judges.%s]: %w (%q)", path, k, zone.ErrInvalidZone, jp.Zone)
		}
		jp.Delegate = strings.ToLower(strings.TrimSpace(jp.Delegate))
		epName := strings.TrimSpace(jp.EndpointProfile)
		if jp.Delegate == "" && epName == "" {
			return nil, fmt.Errorf("%s: [judges.%s]: delegate or endpoint_profile is required", path, jp.Zone)
		}
		if epName != "" {
			ep, ok := cfg.Endpoints[epName]
			if !ok {
				return nil, fmt.Errorf("%s: [judges.%s]: %w (%q)", path, jp.Zone, ErrEndpointNotConfigured, epName)
			}
			if ep.Zone != jp.Zone {
				return nil, fmt.Errorf("%s: [judges.%s]: endpoint %q belongs to zone %q, want %q", path, jp.Zone, epName, ep.Zone, jp.Zone)
			}
			jp.EndpointProfile = epName
			if strings.TrimSpace(jp.Model) == "" {
				jp.Model = strings.TrimSpace(ep.FallbackModel)
			}
		}
		if jp.Delegate == "" && strings.TrimSpace(jp.Model) == "" {
			return nil, fmt.Errorf("%s: [judges.%s]: model is required", path, jp.Zone)
		}
		if k != jp.Zone {
			delete(cfg.Judges, k)
		}
		cfg.Judges[jp.Zone] = jp
	}
	if cfg.DeploymentTier != "" {
		if _, _, err := cfg.ValidateDeploymentTier(); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	for id, ws := range cfg.Workspaces {
		if ws.ID != id {
			return nil, fmt.Errorf("workspace %s has no definition", id)
		}
		owners := map[string]string{}
		for pid, pr := range ws.Projects {
			if strings.TrimSpace(pr.Name) == "" {
				return nil, fmt.Errorf("project %s needs a name", pid)
			}
			for _, repo := range pr.Repositories {
				if !slices.Contains(ws.Repositories, repo) {
					return nil, fmt.Errorf("repository %s outside workspace %s", repo, id)
				}
			}
			for _, ref := range pr.Resources {
				conn, resource, ok := strings.Cut(ref, ":")
				if !ok || strings.TrimSpace(resource) == "" || !slices.Contains(ws.Connectors, conn) {
					return nil, fmt.Errorf("invalid project resource %q in %s", ref, pid)
				}
			}
			for _, target := range pr.Targets {
				t, ok := cfg.Projects[target]
				if !ok || t.WorkspaceID != id || !slices.Contains(pr.Repositories, t.RepoID) {
					return nil, fmt.Errorf("target %s is outside project %s repositories", target, pid)
				}
				if owners[target] != "" {
					return nil, fmt.Errorf("target %s already belongs to project %s", target, owners[target])
				}
				owners[target] = pid
			}
		}
	}
	for _, p := range cfg.Projects {
		if p.DeploymentMode != "" {
			if err := delivery.ValidateProject(p); err != nil {
				return nil, err
			}
		}
		if p.WorkspaceID == "" {
			continue
		}
		ws, ok := cfg.Workspaces[p.WorkspaceID]
		if !ok || !slices.Contains(ws.Repositories, p.RepoID) || (p.DefaultPlannerSeat != "" && !slices.Contains(ws.Seats, p.DefaultPlannerSeat)) {
			return nil, fmt.Errorf("deployment target %s references resources outside workspace %s", p.ProjectID, p.WorkspaceID)
		}
	}
	return cfg, nil
}

// ValidateDeploymentTier evaluates c against its declared `deployment_tier` (or infers the effective tier
// when omitted) and returns any security violations.
func (c *Config) ValidateDeploymentTier() (string, []string, error) {
	tier := strings.TrimSpace(c.DeploymentTier)
	explicit := tier != ""
	if !explicit {
		hasOpen := false
		allPrivateOrLoopback := true
		for _, ep := range c.Endpoints {
			if ep.Zone == zone.Open {
				hasOpen = true
			}
			if !isLoopbackOrPrivateEndpoint(ep.BaseURL) {
				allPrivateOrLoopback = false
			}
		}
		for _, ip := range c.Integrations {
			if ip.Zone == zone.Open {
				hasOpen = true
			}
			if !isLoopbackOrPrivateEndpoint(ip.APIBaseURL) {
				allPrivateOrLoopback = false
			}
		}
		switch {
		case hasOpen:
			tier = TierHybridZones
		case allPrivateOrLoopback && len(c.Integrations) == 0:
			tier = TierAirgapped
		default:
			tier = TierVPCPrivate
		}
	}

	var violations []string
	switch tier {
	case TierAirgapped:
		for _, ep := range c.AllEndpoints() {
			if ep.Zone == zone.Open {
				violations = append(violations, fmt.Sprintf("endpoint %q uses open zone under airgapped tier", ep.Name))
			}
			if !ep.ApprovedForSecure {
				violations = append(violations, fmt.Sprintf("endpoint %q must set approved_for_secure = true under airgapped tier", ep.Name))
			}
			if len(ep.AllowedDomains) > 0 {
				violations = append(violations, fmt.Sprintf("endpoint %q declares allowed_domains under airgapped tier", ep.Name))
			}
			if !isLoopbackOrPrivateEndpoint(ep.BaseURL) {
				violations = append(violations, fmt.Sprintf("endpoint %q base_url %q is not loopback or RFC1918 private IP under airgapped tier", ep.Name, ep.BaseURL))
			}
		}
		for _, ip := range c.AllIntegrations() {
			violations = append(violations, fmt.Sprintf("integration %q (%s) is forbidden under airgapped tier", ip.Name, ip.Provider))
		}
		for _, jp := range c.AllJudges() {
			if jp.Zone == zone.Open {
				violations = append(violations, "open judge is forbidden under airgapped tier")
			}
		}
		for _, vp := range c.AllVaults() {
			if vp.Zone == zone.Open {
				violations = append(violations, fmt.Sprintf("vault %q uses open zone under airgapped tier", vp.Name))
			}
		}
	case TierVPCPrivate:
		for _, ep := range c.AllEndpoints() {
			if ep.Zone == zone.Open {
				violations = append(violations, fmt.Sprintf("endpoint %q uses open zone under vpc-private tier", ep.Name))
			}
			if !ep.ApprovedForSecure {
				violations = append(violations, fmt.Sprintf("endpoint %q must set approved_for_secure = true under vpc-private tier", ep.Name))
			}
		}
		for _, ip := range c.AllIntegrations() {
			if ip.Zone == zone.Open {
				violations = append(violations, fmt.Sprintf("integration %q uses open zone under vpc-private tier (use internal secure tracker only)", ip.Name))
			} else if ip.APIBaseURL != "" && !IsPrivateOrInternalURL(ip.APIBaseURL) {
				violations = append(violations, fmt.Sprintf("integration %q api_base_url %q targets public internet under vpc-private tier (use internal VPC/RFC1918 host)", ip.Name, ip.APIBaseURL))
			}
		}
		for _, jp := range c.AllJudges() {
			if jp.Zone == zone.Open {
				violations = append(violations, "open judge is forbidden under vpc-private tier")
			}
		}
		for _, vp := range c.AllVaults() {
			if vp.Zone == zone.Open {
				violations = append(violations, fmt.Sprintf("vault %q uses open zone under vpc-private tier", vp.Name))
			}
		}
	case TierHybridZones:
		for _, ep := range c.AllEndpoints() {
			if ep.Zone == zone.Secure && !ep.ApprovedForSecure {
				violations = append(violations, fmt.Sprintf("secure endpoint %q must set approved_for_secure = true", ep.Name))
			}
			if explicit && ep.Zone == zone.Open && len(ep.AllowedDomains) == 0 {
				violations = append(violations, fmt.Sprintf("open endpoint %q must declare non-empty allowed_domains under explicit hybrid-zones tier", ep.Name))
			}
		}
	default:
		return tier, []string{"unknown deployment_tier"}, fmt.Errorf("%w: unknown deployment_tier %q (want airgapped, vpc-private, or hybrid-zones)", ErrDeploymentTierViolation, tier)
	}
	if len(violations) > 0 {
		return tier, violations, fmt.Errorf("%w (%s): %s", ErrDeploymentTierViolation, tier, strings.Join(violations, "; "))
	}
	return tier, nil, nil
}

// AllowsZone verifies whether security zone z is permitted under the declared deployment_tier.
// Both airgapped and vpc-private tiers forbid open-zone Seats, Cases, and external egress.
func (c *Config) AllowsZone(z zone.Zone) error {
	if !z.Valid() {
		return zone.ErrInvalidZone
	}
	tier := strings.TrimSpace(c.DeploymentTier)
	if tier == TierAirgapped || tier == TierVPCPrivate {
		if z == zone.Open {
			return fmt.Errorf("%w (%s): open zone is forbidden under %s deployment_tier", ErrDeploymentTierViolation, tier, tier)
		}
	}
	return nil
}

func isLoopbackOrPrivateEndpoint(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate()
	}
	return false
}

func splitTOMLCommaItems(inner string) []string {
	var parts []string
	var cur strings.Builder
	var quote byte
	escaped := false
	for i := 0; i < len(inner); i++ {
		ch := inner[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if quote != 0 {
			if quote == '"' && ch == '\\' {
				cur.WriteByte(ch)
				escaped = true
				continue
			}
			if ch == quote {
				quote = 0
			}
			cur.WriteByte(ch)
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			cur.WriteByte(ch)
			continue
		}
		if ch == ',' {
			parts = append(parts, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if strings.TrimSpace(cur.String()) != "" {
		parts = append(parts, cur.String())
	}
	return parts
}

func parseStringArrayPreserveCase(val string) ([]string, error) {
	trimmed := strings.TrimSpace(val)
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		inner := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
		if inner == "" {
			return nil, nil
		}
		var out []string
		for _, item := range splitTOMLCommaItems(inner) {
			s, err := unquoteString(strings.TrimSpace(item))
			if err != nil {
				return nil, err
			}
			if clean := strings.TrimSpace(s); clean != "" {
				out = append(out, clean)
			}
		}
		return out, nil
	}
	s, err := unquoteString(trimmed)
	if err != nil {
		return nil, err
	}
	if clean := strings.TrimSpace(s); clean != "" {
		return []string{clean}, nil
	}
	return nil, nil
}

func parseStringOrArray(val string) ([]string, error) {
	trimmed := strings.TrimSpace(val)
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		inner := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
		if inner == "" {
			return nil, nil
		}
		var out []string
		for _, item := range splitTOMLCommaItems(inner) {
			s, err := unquoteString(strings.TrimSpace(item))
			if err != nil {
				return nil, err
			}
			if clean := strings.ToLower(strings.TrimSpace(s)); clean != "" {
				out = append(out, clean)
			}
		}
		return out, nil
	}
	s, err := unquoteString(trimmed)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, part := range strings.Split(s, ",") {
		if clean := strings.ToLower(strings.TrimSpace(part)); clean != "" {
			out = append(out, clean)
		}
	}
	return out, nil
}

func parseCasePreservingArray(val string) ([]string, error) {
	trimmed := strings.TrimSpace(val)
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		inner := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
		if inner == "" {
			return nil, nil
		}
		var out []string
		for _, item := range strings.Split(inner, ",") {
			s, err := unquoteString(strings.TrimSpace(item))
			if err != nil {
				return nil, err
			}
			if clean := strings.TrimSpace(s); clean != "" {
				out = append(out, clean)
			}
		}
		return out, nil
	}
	s, err := unquoteString(trimmed)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, part := range strings.Split(s, ",") {
		if clean := strings.TrimSpace(part); clean != "" {
			out = append(out, clean)
		}
	}
	return out, nil
}

// AllVaults returns configured local Obsidian-compatible Markdown Vault profiles sorted by name.
func (c *Config) AllVaults() []VaultProfile {
	if c == nil || len(c.Vaults) == 0 {
		return nil
	}
	names := make([]string, 0, len(c.Vaults))
	for k := range c.Vaults {
		names = append(names, k)
	}
	slices.Sort(names)
	out := make([]VaultProfile, 0, len(names))
	for _, k := range names {
		out = append(out, c.Vaults[k])
	}
	return out
}

// ResolveEndpoint looks up an EndpointProfile by name from nerv.toml.
func (c *Config) ResolveEndpoint(name string) (zone.EndpointProfile, error) {
	ep, ok := c.Endpoints[name]
	if !ok {
		return zone.EndpointProfile{}, fmt.Errorf("%w: %q", ErrEndpointNotConfigured, name)
	}
	return ep, nil
}

// AllEndpoints returns all configured EndpointProfiles in deterministic name order.
func (c *Config) AllEndpoints() []zone.EndpointProfile {
	names := make([]string, 0, len(c.Endpoints))
	for k := range c.Endpoints {
		names = append(names, k)
	}
	slices.Sort(names)
	out := make([]zone.EndpointProfile, 0, len(names))
	for _, n := range names {
		out = append(out, c.Endpoints[n])
	}
	return out
}

// AllIntegrations returns all configured IntegrationProfiles in deterministic name order.
func (c *Config) AllIntegrations() []IntegrationProfile {
	names := make([]string, 0, len(c.Integrations))
	for k := range c.Integrations {
		names = append(names, k)
	}
	slices.Sort(names)
	out := make([]IntegrationProfile, 0, len(names))
	for _, n := range names {
		out = append(out, c.Integrations[n])
	}
	return out
}

// AllJudges returns all configured JudgeProfiles in deterministic zone order (secure, then open).
func (c *Config) AllJudges() []JudgeProfile {
	if c == nil || len(c.Judges) == 0 {
		return nil
	}
	out := make([]JudgeProfile, 0, len(c.Judges))
	for _, z := range []zone.Zone{zone.Secure, zone.Open} {
		if jp, ok := c.Judges[z]; ok {
			out = append(out, jp)
		}
	}
	return out
}

func stripTOMLComment(s string) string {
	inDouble := false
	inSingle := false
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && inDouble {
			escaped = true
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if ch == '#' && !inDouble && !inSingle {
			return s[:i]
		}
	}
	return s
}

func unquoteString(s string) (string, error) {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return strconv.Unquote(s)
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return s[1 : len(s)-1], nil
	}
	return "", fmt.Errorf("expected quoted string, got %q", s)
}

// IsPrivateOrInternalURL reports whether rawURL targets a loopback, RFC1918 private IP, or internal corporate domain (`.internal` / `.corp` / `.lan`).
func IsPrivateOrInternalURL(rawURL string) bool {
	if isLoopbackOrPrivateEndpoint(rawURL) {
		return true
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
	return strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".corp") || strings.HasSuffix(host, ".lan")
}

func isValidEndpointCapability(capName string) bool {
	switch strings.TrimSpace(capName) {
	case "repo_read", "cell_write", "vision_input", "web_egress", "external_publish", "image_gen":
		return true
	default:
		return false
	}
}

func quoteStringSliceTOML(items []string) string {
	quoted := make([]string, 0, len(items))
	for _, it := range items {
		if s := strings.TrimSpace(it); s != "" {
			quoted = append(quoted, strconv.Quote(s))
		}
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// FormatTOML serializes c into NERV's canonical TOML format (strictly referencing env var names, never inline secrets).
func FormatTOML(c *Config) string {
	if c == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("# NERV operator configuration\n")
	if strings.TrimSpace(c.DeploymentTier) != "" {
		fmt.Fprintf(&b, "deployment_tier = %s\n\n", strconv.Quote(strings.TrimSpace(c.DeploymentTier)))
	}
	if c.Scheduler.Enabled || c.Scheduler.SyncInterval != "" || c.Scheduler.DreamInterval != "" || c.Scheduler.StaleInterval != "" || c.Scheduler.OpenStaleCases || c.Scheduler.AutoProposeCases {
		b.WriteString("[scheduler]\n")
		fmt.Fprintf(&b, "enabled = %t\n", c.Scheduler.Enabled)
		if strings.TrimSpace(c.Scheduler.SyncInterval) != "" {
			fmt.Fprintf(&b, "sync_interval = %s\n", strconv.Quote(strings.TrimSpace(c.Scheduler.SyncInterval)))
		}
		if strings.TrimSpace(c.Scheduler.DreamInterval) != "" {
			fmt.Fprintf(&b, "dream_interval = %s\n", strconv.Quote(strings.TrimSpace(c.Scheduler.DreamInterval)))
		}
		if strings.TrimSpace(c.Scheduler.StaleInterval) != "" {
			fmt.Fprintf(&b, "stale_interval = %s\n", strconv.Quote(strings.TrimSpace(c.Scheduler.StaleInterval)))
		}
		if c.Scheduler.OpenStaleCases {
			b.WriteString("open_stale_cases = true\n")
		}
		if c.Scheduler.AutoProposeCases {
			b.WriteString("auto_propose_cases = true\n")
		}
		b.WriteString("\n")
	}
	for _, ep := range c.AllEndpoints() {
		fmt.Fprintf(&b, "[endpoints.%s]\n", ep.Name)
		fmt.Fprintf(&b, "zone = %s\n", strconv.Quote(string(ep.Zone)))
		fmt.Fprintf(&b, "base_url = %s\n", strconv.Quote(strings.TrimSpace(ep.BaseURL)))
		if strings.TrimSpace(ep.AuthEnv) != "" {
			fmt.Fprintf(&b, "auth_env = %s\n", strconv.Quote(strings.TrimSpace(ep.AuthEnv)))
		}
		if len(ep.Harnesses) > 0 {
			fmt.Fprintf(&b, "harnesses = %s\n", quoteStringSliceTOML(ep.Harnesses))
		}
		if len(ep.ModelModalities) > 0 {
			fmt.Fprintf(&b, "model_modalities = %s\n", quoteStringSliceTOML(ep.ModelModalities))
		}
		if len(ep.Capabilities) > 0 {
			fmt.Fprintf(&b, "capabilities = %s\n", quoteStringSliceTOML(ep.Capabilities))
		}
		if strings.TrimSpace(ep.AuthMode) != "" {
			fmt.Fprintf(&b, "auth_mode = %s\n", strconv.Quote(ep.AuthMode))
		}
		if strings.TrimSpace(ep.FallbackModel) != "" {
			fmt.Fprintf(&b, "fallback_model = %s\n", strconv.Quote(strings.TrimSpace(ep.FallbackModel)))
		}
		if len(ep.AllowedDomains) > 0 {
			fmt.Fprintf(&b, "allowed_domains = %s\n", quoteStringSliceTOML(ep.AllowedDomains))
		}
		fmt.Fprintf(&b, "approved_for_secure = %t\n\n", ep.ApprovedForSecure)
		for _, m := range ep.Models {
			if strings.TrimSpace(m.Name) == "" {
				continue
			}
			fmt.Fprintf(&b, "[endpoints.%s.models.%s]\n", ep.Name, strconv.Quote(strings.TrimSpace(m.Name)))
			if m.ContextTokens != 0 {
				fmt.Fprintf(&b, "context_tokens = %d\n", m.ContextTokens)
			}
			if m.OutputTokens != 0 {
				fmt.Fprintf(&b, "output_tokens = %d\n", m.OutputTokens)
			}
			if len(m.Modalities) > 0 {
				fmt.Fprintf(&b, "modalities = %s\n", quoteStringSliceTOML(m.Modalities))
			}
			if len(m.Capabilities) > 0 {
				fmt.Fprintf(&b, "capabilities = %s\n", quoteStringSliceTOML(m.Capabilities))
			}
			b.WriteString("\n")
		}
	}
	repoNames := make([]string, 0, len(c.Repos))
	for k := range c.Repos {
		repoNames = append(repoNames, k)
	}
	slices.Sort(repoNames)
	for _, rName := range repoNames {
		fmt.Fprintf(&b, "[repos.%s]\npath = %s\n\n", rName, strconv.Quote(strings.TrimSpace(c.Repos[rName])))
	}
	for _, id := range slices.Sorted(maps.Keys(c.Workspaces)) {
		ws := c.Workspaces[id]
		fmt.Fprintf(&b, "[workspaces.%s]\nname = %s\nrepositories = %s\nseats = %s\n", id, strconv.Quote(ws.Name), quoteStringSliceTOML(ws.Repositories), quoteStringSliceTOML(ws.Seats))
		if ws.Description != "" {
			fmt.Fprintf(&b, "description = %s\n", strconv.Quote(ws.Description))
		}
		if len(ws.Connectors) > 0 {
			fmt.Fprintf(&b, "connectors = %s\n", quoteStringSliceTOML(ws.Connectors))
		}
		b.WriteString("\n")
		for _, pid := range slices.Sorted(maps.Keys(ws.Projects)) {
			p := ws.Projects[pid]
			fmt.Fprintf(&b, "[workspaces.%s.projects.%s]\nname = %s\ndescription = %s\nrepositories = %s\nresources = %s\ndeployment_targets = %s\n\n", id, pid, strconv.Quote(p.Name), strconv.Quote(p.Description), quoteStringSliceTOML(p.Repositories), quoteStringSliceTOML(p.Resources), quoteStringSliceTOML(p.Targets))
		}
	}
	projNames := make([]string, 0, len(c.Projects))
	for k := range c.Projects {
		projNames = append(projNames, k)
	}
	slices.Sort(projNames)
	for _, pName := range projNames {
		pr := delivery.NormalizeProject(c.Projects[pName])
		fmt.Fprintf(&b, "[projects.%s]\n", pr.ProjectID)
		if pr.WorkspaceID != "" {
			fmt.Fprintf(&b, "workspace_id = %s\n", strconv.Quote(pr.WorkspaceID))
		}
		if pr.Name != "" {
			fmt.Fprintf(&b, "name = %s\n", strconv.Quote(pr.Name))
		}
		if pr.Description != "" {
			fmt.Fprintf(&b, "description = %s\n", strconv.Quote(pr.Description))
		}
		fmt.Fprintf(&b, "zone = %s\n", strconv.Quote(string(pr.Zone)))
		if pr.RepoID != "" {
			fmt.Fprintf(&b, "repo_id = %s\n", strconv.Quote(pr.RepoID))
		}
		if pr.DefaultBranch != "" {
			fmt.Fprintf(&b, "default_branch = %s\n", strconv.Quote(pr.DefaultBranch))
		}
		if pr.VersionScheme != "" {
			fmt.Fprintf(&b, "version_scheme = %s\n", strconv.Quote(pr.VersionScheme))
		}
		if pr.TagPattern != "" {
			fmt.Fprintf(&b, "tag_pattern = %s\n", strconv.Quote(pr.TagPattern))
		}
		if pr.CIConnector != "" {
			fmt.Fprintf(&b, "ci_connector = %s\n", strconv.Quote(pr.CIConnector))
		}
		if pr.DeploymentMode != "" {
			fmt.Fprintf(&b, "deployment_mode = %s\n", strconv.Quote(pr.DeploymentMode))
		}
		if pr.GitOpsConnector != "" {
			fmt.Fprintf(&b, "gitops_connector = %s\n", strconv.Quote(pr.GitOpsConnector))
		}
		if pr.GitOpsApp != "" {
			fmt.Fprintf(&b, "gitops_app = %s\n", strconv.Quote(pr.GitOpsApp))
		}
		if pr.CanaryConnector != "" {
			fmt.Fprintf(&b, "canary_connector = %s\n", strconv.Quote(pr.CanaryConnector))
		}
		if pr.CanaryWindow != "" {
			fmt.Fprintf(&b, "canary_window = %s\n", strconv.Quote(pr.CanaryWindow))
		}
		if pr.DocTarget != "" {
			fmt.Fprintf(&b, "doc_target = %s\n", strconv.Quote(pr.DocTarget))
		}
		if pr.DefaultPlannerSeat != "" {
			fmt.Fprintf(&b, "default_planner_seat = %s\n", strconv.Quote(pr.DefaultPlannerSeat))
		}
		if len(pr.UpstreamTargets) > 0 {
			fmt.Fprintf(&b, "upstream_targets = %s\n", quoteStringSliceTOML(pr.UpstreamTargets))
		}
		if pr.DefaultEnvironment != "" {
			fmt.Fprintf(&b, "default_environment = %s\n", strconv.Quote(string(pr.DefaultEnvironment)))
		}
		if pr.DefaultStrategy != "" {
			fmt.Fprintf(&b, "default_strategy = %s\n", strconv.Quote(string(pr.DefaultStrategy)))
		}
		if pr.RollbackRefPolicy != "" {
			fmt.Fprintf(&b, "rollback_ref_policy = %s\n", strconv.Quote(pr.RollbackRefPolicy))
		}
		if pr.MilestoneSource != "" {
			fmt.Fprintf(&b, "milestone_source = %s\n", strconv.Quote(string(pr.MilestoneSource)))
		}
		if pr.RepoMilestoneFile != "" {
			fmt.Fprintf(&b, "repo_milestone_file = %s\n", strconv.Quote(pr.RepoMilestoneFile))
		}
		b.WriteString("\n")
		for _, m := range pr.Milestones {
			fmt.Fprintf(&b, "[[projects.%s.milestones]]\n", pr.ProjectID)
			fmt.Fprintf(&b, "milestone_id = %s\n", strconv.Quote(m.MilestoneID))
			if m.Title != "" {
				fmt.Fprintf(&b, "title = %s\n", strconv.Quote(m.Title))
			}
			if m.Mode != "" {
				fmt.Fprintf(&b, "mode = %s\n", strconv.Quote(m.Mode))
			}
			if m.Workflow != "" {
				fmt.Fprintf(&b, "workflow = %s\n", strconv.Quote(m.Workflow))
			}
			if m.Script != "" {
				fmt.Fprintf(&b, "script = %s\n", strconv.Quote(m.Script))
			}
			if len(m.ScriptArgs) > 0 {
				fmt.Fprintf(&b, "script_args = %s\n", quoteStringSliceTOML(m.ScriptArgs))
			}
			if m.Detached {
				fmt.Fprintf(&b, "detached = true\n")
			}
			if m.Trigger != "" {
				fmt.Fprintf(&b, "trigger = %s\n", strconv.Quote(m.Trigger))
			}
			if m.Report != "" {
				fmt.Fprintf(&b, "report = %s\n", strconv.Quote(m.Report))
			}
			if m.PublishArtifact != "" {
				fmt.Fprintf(&b, "publish_artifact = %s\n", strconv.Quote(m.PublishArtifact))
			}
			if m.Environment != "" {
				fmt.Fprintf(&b, "environment = %s\n", strconv.Quote(m.Environment))
			}
			if m.TestKind != "" {
				fmt.Fprintf(&b, "test_kind = %s\n", strconv.Quote(m.TestKind))
			}
			if len(m.Platforms) > 0 {
				fmt.Fprintf(&b, "platforms = %s\n", formatInlineStringMapTOML(m.Platforms))
			}
			if len(m.WorkflowInputs) > 0 {
				fmt.Fprintf(&b, "workflow_inputs = %s\n", formatInlineStringMapTOML(m.WorkflowInputs))
			}
			if len(m.Labels) > 0 {
				fmt.Fprintf(&b, "labels = %s\n", quoteStringSliceTOML(m.Labels))
			}
			if len(m.Checklist) > 0 {
				fmt.Fprintf(&b, "checklist = %s\n", quoteStringSliceTOML(m.Checklist))
			}
			if len(m.Attachments) > 0 {
				am := make(map[string]string, len(m.Attachments))
				for _, a := range m.Attachments {
					if a.Title != "" && a.URL != "" {
						am[a.Title] = a.URL
					}
				}
				if len(am) > 0 {
					fmt.Fprintf(&b, "attachments = %s\n", formatInlineStringMapTOML(am))
				}
			}
			for _, rule := range m.Required {
				fmt.Fprintf(&b, "[[projects.%s.milestones.required]]\ntest_id = %s\nplatforms = %s\n", pr.ProjectID, strconv.Quote(rule.ID), quoteStringSliceTOML(rule.Platforms))
				if rule.PR != 0 {
					fmt.Fprintf(&b, "pr = %d\n", rule.PR)
				}
				if rule.Requirement != "" {
					fmt.Fprintf(&b, "requirement = %s\n", strconv.Quote(rule.Requirement))
				}
			}
			b.WriteString("\n")
		}
	}
	delNames := make([]string, 0, len(c.Delegates))
	for k := range c.Delegates {
		delNames = append(delNames, k)
	}
	slices.Sort(delNames)
	for _, dName := range delNames {
		dp := c.Delegates[dName]
		fmt.Fprintf(&b, "[delegates.%s]\n", dName)
		if strings.TrimSpace(dp.Binary) != "" {
			fmt.Fprintf(&b, "binary = %s\n", strconv.Quote(strings.TrimSpace(dp.Binary)))
		}
		if strings.TrimSpace(dp.Model) != "" {
			fmt.Fprintf(&b, "model = %s\n", strconv.Quote(strings.TrimSpace(dp.Model)))
		}
		if strings.TrimSpace(dp.ModelFamily) != "" {
			fmt.Fprintf(&b, "model_family = %s\n", strconv.Quote(strings.TrimSpace(dp.ModelFamily)))
		}
		b.WriteString("\n")
	}
	for _, ip := range c.AllIntegrations() {
		fmt.Fprintf(&b, "[integrations.%s]\n", ip.Name)
		fmt.Fprintf(&b, "provider = %s\n", strconv.Quote(strings.TrimSpace(ip.Provider)))
		z := ip.Zone
		if z == "" {
			z = zone.Open
		}
		fmt.Fprintf(&b, "zone = %s\n", strconv.Quote(string(z)))
		if strings.TrimSpace(ip.Repo) != "" {
			fmt.Fprintf(&b, "repo = %s\n", strconv.Quote(strings.TrimSpace(ip.Repo)))
		}
		if strings.TrimSpace(ip.Project) != "" {
			fmt.Fprintf(&b, "project = %s\n", strconv.Quote(strings.TrimSpace(ip.Project)))
		}
		if strings.TrimSpace(ip.ParentPageID) != "" {
			fmt.Fprintf(&b, "parent_page_id = %s\n", strconv.Quote(strings.TrimSpace(ip.ParentPageID)))
		}
		if strings.TrimSpace(ip.App) != "" {
			fmt.Fprintf(&b, "app = %s\n", strconv.Quote(strings.TrimSpace(ip.App)))
		}
		if strings.TrimSpace(ip.CanaryWindow) != "" {
			fmt.Fprintf(&b, "canary_window = %s\n", strconv.Quote(strings.TrimSpace(ip.CanaryWindow)))
		}
		if strings.TrimSpace(ip.APIBaseURL) != "" {
			fmt.Fprintf(&b, "api_base_url = %s\n", strconv.Quote(strings.TrimSpace(ip.APIBaseURL)))
		}
		syncMode := strings.TrimSpace(ip.SyncMode)
		if syncMode == "" {
			syncMode = "envelope_only"
		}
		fmt.Fprintf(&b, "sync_mode = %s\n", strconv.Quote(syncMode))
		if len(ip.IssueFeatures) > 0 {
			fmt.Fprintf(&b, "issue_features = %s\n", quoteStringSliceTOML(ip.IssueFeatures))
		}
		if len(ip.RequiredWorkflows) > 0 {
			fmt.Fprintf(&b, "required_workflows = %s\n", quoteStringSliceTOML(ip.RequiredWorkflows))
		}
		if len(ip.Labels) > 0 {
			fmt.Fprintf(&b, "labels = %s\n", quoteStringSliceTOML(ip.Labels))
		}
		if ip.AllowOutboundPush {
			b.WriteString("allow_outbound_push = true\n")
		}
		if ip.AutoPR {
			b.WriteString("auto_pr = true\n")
		}
		if strings.TrimSpace(ip.AuthEnv) != "" {
			fmt.Fprintf(&b, "auth_env = %s\n", strconv.Quote(strings.TrimSpace(ip.AuthEnv)))
		}
		if strings.TrimSpace(ip.WebhookSecretEnv) != "" {
			fmt.Fprintf(&b, "webhook_secret_env = %s\n", strconv.Quote(strings.TrimSpace(ip.WebhookSecretEnv)))
		}
		b.WriteString("\n")
		if len(ip.Metrics) > 0 {
			mKeys := make([]string, 0, len(ip.Metrics))
			for mk := range ip.Metrics {
				mKeys = append(mKeys, mk)
			}
			slices.Sort(mKeys)
			for _, mk := range mKeys {
				ms := ip.Metrics[mk]
				fmt.Fprintf(&b, "[integrations.%s.metrics.%s]\n", ip.Name, mk)
				fmt.Fprintf(&b, "query = %s\n", strconv.Quote(strings.TrimSpace(ms.Query)))
				fmt.Fprintf(&b, "threshold = %g\n", ms.Threshold)
				if strings.TrimSpace(ms.Unit) != "" {
					fmt.Fprintf(&b, "unit = %s\n", strconv.Quote(strings.TrimSpace(ms.Unit)))
				}
				if strings.TrimSpace(ms.Direction) != "" {
					fmt.Fprintf(&b, "direction = %s\n", strconv.Quote(strings.TrimSpace(ms.Direction)))
				}
				if ms.HasBaseline {
					fmt.Fprintf(&b, "baseline = %g\n", ms.Baseline)
				}
				b.WriteString("\n")
			}
		}
	}
	for _, jp := range c.AllJudges() {
		fmt.Fprintf(&b, "[judges.%s]\n", jp.Zone)
		if d := strings.TrimSpace(jp.Delegate); d != "" {
			fmt.Fprintf(&b, "delegate = %s\n", strconv.Quote(d))
		}
		if ep := strings.TrimSpace(jp.EndpointProfile); ep != "" {
			fmt.Fprintf(&b, "endpoint_profile = %s\n", strconv.Quote(ep))
		}
		if m := strings.TrimSpace(jp.Model); m != "" {
			fmt.Fprintf(&b, "model = %s\n", strconv.Quote(m))
		}
		if len(jp.IssueFeatures) > 0 {
			fmt.Fprintf(&b, "issue_features = %s\n", quoteStringSliceTOML(jp.IssueFeatures))
		}
		b.WriteString("\n")
	}
	for _, vp := range c.AllVaults() {
		fmt.Fprintf(&b, "[vaults.%s]\n", vp.Name)
		fmt.Fprintf(&b, "path = %s\n", strconv.Quote(strings.TrimSpace(vp.Path)))
		z := vp.Zone
		if z == "" {
			z = zone.Secure
		}
		fmt.Fprintf(&b, "zone = %s\n\n", strconv.Quote(string(z)))
	}
	return b.String()
}

// ValidateRoundTrip validates c against deployment_tier rules, serializes it to TOML in memory,
// and re-parses it without touching any file on disk.
func ValidateRoundTrip(c *Config) (*Config, error) {
	if c == nil {
		return nil, errors.New("nil config")
	}
	if _, _, err := c.ValidateDeploymentTier(); err != nil {
		return nil, err
	}
	return loadReader(strings.NewReader(FormatTOML(c)), "<memory>")
}

// SaveAtomic validates c against deployment_tier rules, writes it to a temporary 0600 file, re-parses it to verify
// round-trip integrity, and atomically replaces path.
func SaveAtomic(path string, c *Config) error {
	if c == nil {
		return errors.New("nil config")
	}
	if _, _, err := c.ValidateDeploymentTier(); err != nil {
		return err
	}
	cleanPath := strings.TrimSpace(path)
	if cleanPath == "" {
		cleanPath = "nerv.toml"
	}
	if err := os.MkdirAll(filepath.Dir(cleanPath), 0o700); err != nil {
		return err
	}
	raw := FormatTOML(c)
	tmp := cleanPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(raw), 0o600); err != nil {
		return err
	}
	if _, err := Load(tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, cleanPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func parseInlineStringMapTOML(raw string) (map[string]string, error) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
		return nil, fmt.Errorf("expected inline table {...}, got %q", raw)
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	out := make(map[string]string)
	if inner == "" {
		return out, nil
	}
	parts := splitTopLevelCSV(inner)
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			return nil, fmt.Errorf("invalid inline table entry %q", part)
		}
		key := strings.TrimSpace(k)
		if len(key) >= 2 && ((key[0] == '"' && key[len(key)-1] == '"') || (key[0] == '\'' && key[len(key)-1] == '\'')) {
			uq, err := unquoteString(key)
			if err != nil {
				return nil, err
			}
			key = strings.TrimSpace(uq)
		}
		val, err := unquoteString(strings.TrimSpace(v))
		if err != nil {
			return nil, err
		}
		if key != "" && strings.TrimSpace(val) != "" {
			out[key] = strings.TrimSpace(val)
		}
	}
	return out, nil
}

func splitTopLevelCSV(s string) []string {
	var parts []string
	var cur strings.Builder
	var quote byte
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if quote != 0 {
			if ch == '\\' && quote == '"' {
				escaped = true
			} else if ch == quote {
				quote = 0
			}
			cur.WriteByte(ch)
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			cur.WriteByte(ch)
			continue
		}
		if ch == ',' {
			parts = append(parts, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if cur.Len() > 0 {
		parts = append(parts, cur.String())
	}
	return parts
}

func formatInlineStringMapTOML(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s = %s", strconv.Quote(k), strconv.Quote(m[k])))
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}
