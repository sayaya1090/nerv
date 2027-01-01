package config

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

type tomlParser struct {
	cfg     *Config
	path    string
	kind    string
	section string
	subKey  string
}

func newTOMLParser(path string) *tomlParser {
	return &tomlParser{
		cfg: &Config{
			Endpoints:            make(map[string]zone.EndpointProfile),
			Repos:                make(map[string]string),
			RepoModuleBoundaries: make(map[string][]string),
			Workspaces:           make(map[string]workspace.Workspace),
			Projects:             make(map[string]delivery.Project),
			Delegates:            make(map[string]DelegateProfile),
			Judges:               make(map[zone.Zone]JudgeProfile),
			Integrations:         make(map[string]IntegrationProfile),
			Vaults:               make(map[string]VaultProfile),
		},
		path: path,
	}
}

func (p *tomlParser) enterArrayTable(sec string, lineNo int) error {
	p.subKey = ""
	if rest, ok := strings.CutPrefix(sec, "projects."); ok {
		if pid, ok := strings.CutSuffix(rest, ".milestones.required"); ok {
			pr := p.cfg.Projects[pid]
			idx := len(pr.Milestones) - 1
			if idx < 0 {
				return fmt.Errorf("%s:%d: required test must follow its milestone", p.path, lineNo)
			}
			pr.Milestones[idx].Required = append(pr.Milestones[idx].Required, delivery.TestRequirement{})
			p.cfg.Projects[pid] = pr
			p.kind, p.section = "milestone_requirement", pid
			return nil
		}
		if projID, ok2 := strings.CutSuffix(rest, ".milestones"); ok2 && strings.TrimSpace(projID) != "" {
			pid := strings.TrimSpace(projID)
			p.kind, p.section = "project_milestone", pid
			pr := p.cfg.Projects[pid]
			pr.ProjectID = pid
			pr.Milestones = append(pr.Milestones, delivery.ProjectMilestoneSpec{})
			p.cfg.Projects[pid] = pr
			return nil
		}
	}
	p.kind = ""
	p.section = ""
	return nil
}

func (p *tomlParser) enterTable(sec string, lineNo int) error {
	p.subKey = ""
	if sec == "scheduler" {
		p.kind = "scheduler"
		p.section = "scheduler"
		p.cfg.Scheduler.Enabled = true
		return nil
	}
	if sec == "org_optimization" {
		p.kind = "org_optimization"
		p.section = "org_optimization"
		return nil
	}
	if sec == "setup" {
		p.kind = "setup"
		p.section = "setup"
		return nil
	}
	if sec == "upgrade" {
		p.kind = "upgrade"
		p.section = "upgrade"
		return nil
	}
	if epRest, ok := strings.CutPrefix(sec, "endpoints."); ok && strings.TrimSpace(epRest) != "" {
		return p.enterEndpointTable(sec, epRest, lineNo)
	}
	if id, ok := strings.CutPrefix(sec, "workspaces."); ok {
		return p.enterWorkspaceTable(id, lineNo)
	}
	if repoID, ok := strings.CutPrefix(sec, "repos."); ok && strings.TrimSpace(repoID) != "" {
		p.kind = "repo"
		p.section = strings.TrimSpace(repoID)
		return nil
	}
	if projID, ok := strings.CutPrefix(sec, "projects."); ok && strings.TrimSpace(projID) != "" {
		pid := strings.TrimSpace(projID)
		p.kind = "project"
		p.section = pid
		pr := p.cfg.Projects[pid]
		pr.ProjectID = pid
		p.cfg.Projects[pid] = pr
		return nil
	}
	if delName, ok := strings.CutPrefix(sec, "delegates."); ok && strings.TrimSpace(delName) != "" {
		p.kind = "delegate"
		p.section = strings.TrimSpace(delName)
		dp := p.cfg.Delegates[p.section]
		dp.Name = p.section
		p.cfg.Delegates[p.section] = dp
		return nil
	}
	if intRest, ok := strings.CutPrefix(sec, "integrations."); ok && strings.TrimSpace(intRest) != "" {
		return p.enterIntegrationTable(intRest)
	}
	if judgeKey, ok := strings.CutPrefix(sec, "judges."); ok && strings.TrimSpace(judgeKey) != "" {
		p.kind = "judge"
		p.section = strings.TrimSpace(judgeKey)
		z := zone.Zone(p.section)
		jp := p.cfg.Judges[z]
		jp.Zone = z
		p.cfg.Judges[z] = jp
		return nil
	}
	if vaultName, ok := strings.CutPrefix(sec, "vaults."); ok && strings.TrimSpace(vaultName) != "" {
		p.kind = "vault"
		p.section = strings.TrimSpace(vaultName)
		vp := p.cfg.Vaults[p.section]
		vp.Name = p.section
		if vp.Zone == "" {
			vp.Zone = zone.Secure
		}
		p.cfg.Vaults[p.section] = vp
		return nil
	}
	p.kind = ""
	p.section = ""
	return nil
}

func (p *tomlParser) enterEndpointTable(sec, epRest string, lineNo int) error {
	if idx := strings.Index(epRest, ".models."); idx > 0 {
		epName := strings.TrimSpace(epRest[:idx])
		rawModelKey := strings.TrimSpace(epRest[idx+len(".models."):])
		modelName := rawModelKey
		if len(rawModelKey) >= 2 && ((rawModelKey[0] == '"' && rawModelKey[len(rawModelKey)-1] == '"') || (rawModelKey[0] == '\'' && rawModelKey[len(rawModelKey)-1] == '\'')) {
			uq, uErr := unquoteString(rawModelKey)
			if uErr != nil {
				return fmt.Errorf("%s:%d: %w", p.path, lineNo, uErr)
			}
			modelName = strings.TrimSpace(uq)
		}
		if epName == "" || modelName == "" {
			return fmt.Errorf("%s:%d: invalid endpoint model section [%s]", p.path, lineNo, sec)
		}
		p.kind = "endpoint_model"
		p.section = epName
		p.subKey = modelName
		ep := p.cfg.Endpoints[epName]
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
		p.cfg.Endpoints[epName] = ep
		return nil
	}
	p.kind = "endpoint"
	p.section = strings.TrimSpace(epRest)
	ep := p.cfg.Endpoints[p.section]
	ep.Name = p.section
	p.cfg.Endpoints[p.section] = ep
	return nil
}

func (p *tomlParser) enterWorkspaceTable(id string, lineNo int) error {
	if wid, pid, nested := strings.Cut(id, ".projects."); nested {
		if !workspace.ValidID(wid) || !workspace.ValidID(pid) {
			return fmt.Errorf("invalid workspace project %q", id)
		}
		ws := p.cfg.Workspaces[wid]
		if ws.Projects == nil {
			ws.Projects = map[string]workspace.Project{}
		}
		if _, dup := ws.Projects[pid]; dup {
			return fmt.Errorf("duplicate workspace project %q", id)
		}
		ws.Projects[pid] = workspace.Project{ID: pid, Name: pid}
		p.cfg.Workspaces[wid] = ws
		p.kind, p.section, p.subKey = "workspace_project", wid, pid
		return nil
	}
	if !workspace.ValidID(id) {
		return fmt.Errorf("%s:%d: invalid workspace ID", p.path, lineNo)
	}
	ws := p.cfg.Workspaces[id]
	if ws.ID != "" {
		return fmt.Errorf("duplicate workspace %q", id)
	}
	p.kind, p.section = "workspace", id
	ws.ID, ws.Name = id, id
	p.cfg.Workspaces[id] = ws
	return nil
}

func (p *tomlParser) enterIntegrationTable(intRest string) error {
	if idx := strings.Index(intRest, ".metrics."); idx > 0 {
		intName := strings.TrimSpace(intRest[:idx])
		metricKey := strings.TrimSpace(intRest[idx+len(".metrics."):])
		if intName != "" && metricKey != "" {
			p.kind = "integration_metric"
			p.section = intName
			p.subKey = metricKey
			ip := p.cfg.Integrations[intName]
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
			p.cfg.Integrations[intName] = ip
			return nil
		}
	}
	p.kind = "integration"
	p.section = strings.TrimSpace(intRest)
	ip := p.cfg.Integrations[p.section]
	ip.Name = p.section
	if ip.Zone == "" {
		ip.Zone = zone.Open
	}
	if ip.SyncMode == "" {
		ip.SyncMode = "envelope_only"
	}
	switch strings.ToLower(p.section) {
	case "github", "gitlab", "confluence", "argocd", "prometheus", "jira", "linear", "sentry", "alertmanager", "slack", "webhook":
		if ip.Provider == "" {
			ip.Provider = strings.ToLower(p.section)
		}
	}
	p.cfg.Integrations[p.section] = ip
	return nil
}

func (p *tomlParser) applyKeyValue(line string, lineNo int) error {
	k, rawVal, ok := strings.Cut(line, "=")
	if !ok {
		return fmt.Errorf("%s:%d: invalid key=value syntax", p.path, lineNo)
	}
	key := strings.TrimSpace(k)
	val := strings.TrimSpace(rawVal)
	if p.section == "" {
		if key == "deployment_tier" {
			tier, err := unquoteString(val)
			if err != nil {
				return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
			}
			p.cfg.DeploymentTier = strings.TrimSpace(tier)
		}
		return nil
	}
	switch p.kind {
	case "workspace_project":
		return p.applyWorkspaceProjectField(key, val, lineNo)
	case "workspace":
		return p.applyWorkspaceField(key, val, lineNo)
	case "repo":
		return p.applyRepoField(key, val, lineNo)
	case "project":
		return p.applyProjectField(key, val, lineNo)
	case "milestone_requirement":
		return p.applyMilestoneRequirementField(key, val, lineNo)
	case "project_milestone":
		return p.applyProjectMilestoneField(key, val, lineNo)
	case "delegate":
		return p.applyDelegateField(key, val, lineNo)
	case "scheduler":
		return p.applySchedulerField(key, val, lineNo)
	case "org_optimization":
		return p.applyOrgOptimizationField(key, val, lineNo)
	case "setup":
		return p.applySetupField(key, val, lineNo)
	case "upgrade":
		return p.applyUpgradeField(key, val, lineNo)
	case "integration_metric":
		return p.applyIntegrationMetricField(key, val, lineNo)
	case "endpoint_model":
		return p.applyEndpointModelField(key, val, lineNo)
	case "vault":
		return p.applyVaultField(key, val, lineNo)
	case "integration":
		return p.applyIntegrationField(key, val, lineNo)
	case "judge":
		return p.applyJudgeField(key, val, lineNo)
	default:
		return p.applyEndpointField(key, val, lineNo)
	}
}

func (p *tomlParser) applyWorkspaceProjectField(key, val string, lineNo int) error {
	ws := p.cfg.Workspaces[p.section]
	pr := ws.Projects[p.subKey]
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
		return fmt.Errorf("%s:%d: unknown project field %q", p.path, lineNo, key)
	}
	if err != nil {
		return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
	}
	ws.Projects[p.subKey] = pr
	return nil
}

func (p *tomlParser) applyWorkspaceField(key, val string, lineNo int) error {
	ws := p.cfg.Workspaces[p.section]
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
		return fmt.Errorf("%s:%d: unknown workspace field %q", p.path, lineNo, key)
	}
	if err != nil {
		return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
	}
	p.cfg.Workspaces[p.section] = ws
	return nil
}

func (p *tomlParser) applyRepoField(key, val string, lineNo int) error {
	switch key {
	case "path":
		s, err := unquoteString(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		p.cfg.Repos[p.section] = s
	case "module_boundaries":
		arr, err := parseCasePreservingArray(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		if p.cfg.RepoModuleBoundaries == nil {
			p.cfg.RepoModuleBoundaries = make(map[string][]string)
		}
		p.cfg.RepoModuleBoundaries[p.section] = arr
	}
	return nil
}

func (p *tomlParser) applyOrgOptimizationField(key, val string, lineNo int) error {
	n, err := strconv.Atoi(strings.TrimSpace(val))
	if err != nil || n < 0 {
		return fmt.Errorf("%s:%d: org_optimization.%s must be a non-negative integer", p.path, lineNo, key)
	}
	switch key {
	case "window_days":
		p.cfg.OrgOptimization.WindowDays = n
	case "min_samples":
		p.cfg.OrgOptimization.MinSamples = n
	case "defer_cooldown_days":
		p.cfg.OrgOptimization.DeferCooldownDays = n
		p.cfg.OrgOptimization.DeferCooldownSet = true
	default:
		return fmt.Errorf("%s:%d: unknown org_optimization field %q", p.path, lineNo, key)
	}
	return nil
}

func (p *tomlParser) applyProjectField(key, val string, lineNo int) error {
	pr := p.cfg.Projects[p.section]
	if key == "upstream_targets" || key == "verification_runners" {
		arr, err := parseStringOrArray(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		if key == "verification_runners" {
			pr.VerificationRunners = arr
		} else {
			pr.UpstreamTargets = arr
		}
		p.cfg.Projects[p.section] = pr
		return nil
	}
	s, err := unquoteString(val)
	if err != nil {
		return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
	}
	switch key {
	case "release_policy":
		if err := json.Unmarshal([]byte(s), &pr.Policy); err != nil {
			return fmt.Errorf("invalid release_policy: %w", err)
		}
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
	case "back_merge_verification":
		pr.BackMergeVerification = strings.TrimSpace(s)
	case "back_merge_mode":
		pr.BackMergeMode = strings.TrimSpace(s)
	case "pr_usage":
		pr.PRUsage = strings.TrimSpace(s)
	case "back_merge_workflow":
		pr.BackMergeWorkflow = strings.TrimSpace(s)
	case "back_merge_ci":
		pr.BackMergeCI = strings.TrimSpace(s)
	case "back_merge_check":
		pr.BackMergeCheck = strings.TrimSpace(s)
	case "back_merge_method":
		pr.BackMergeMethod = strings.TrimSpace(s)
	case "verification_instructions":
		pr.VerificationInstructions = strings.TrimSpace(s)
	case "default_branch":
		pr.DefaultBranch = strings.TrimSpace(s)
	case "version_scheme":
		pr.VersionScheme = strings.TrimSpace(s)
	case "tag_pattern":
		pr.TagPattern = strings.TrimSpace(s)
	case "ci_connector":
		pr.CIConnector = strings.TrimSpace(s)
	case "deployment_mode":
		pr.DeploymentMode = delivery.NormalizeDeploymentMode(s)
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
	p.cfg.Projects[p.section] = pr
	return nil
}

func (p *tomlParser) applyMilestoneRequirementField(key, val string, lineNo int) error {
	pr := p.cfg.Projects[p.section]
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
		return fmt.Errorf("%s:%d: unknown test requirement field %q", p.path, lineNo, key)
	}
	if err != nil {
		return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
	}
	return nil
}

func (p *tomlParser) applyProjectMilestoneField(key, val string, lineNo int) error {
	pr := p.cfg.Projects[p.section]
	if len(pr.Milestones) == 0 {
		return nil
	}
	idx := len(pr.Milestones) - 1
	switch key {
	case "platforms":
		pm, err := parseInlineStringMapTOML(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		pr.Milestones[idx].Platforms = pm
	case "workflow_inputs":
		wm, err := parseInlineStringMapTOML(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		pr.Milestones[idx].WorkflowInputs = wm
	case "labels":
		ll, err := parseStringArrayPreserveCase(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		pr.Milestones[idx].Labels = ll
	case "script_args":
		sa, err := parseStringArrayPreserveCase(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		pr.Milestones[idx].ScriptArgs = sa
	case "detached":
		b, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		pr.Milestones[idx].Detached = b
	case "checklist":
		cl, err := parseStringArrayPreserveCase(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		pr.Milestones[idx].Checklist = cl
	case "attachments":
		am, err := parseInlineStringMapTOML(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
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
	default:
		s, err := unquoteString(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		switch key {
		case "environment":
			pr.Milestones[idx].Environment = s
		case "test_kind":
			pr.Milestones[idx].TestKind = s
		case "milestone_id":
			pr.Milestones[idx].MilestoneID = strings.TrimSpace(s)
		case "owner_seat":
			pr.Milestones[idx].OwnerSeat = strings.TrimSpace(s)
		case "title":
			pr.Milestones[idx].Title = strings.TrimSpace(s)
		case "mode":
			pr.Milestones[idx].Mode = delivery.NormalizeMilestoneMode(s)
		case "workflow":
			pr.Milestones[idx].Workflow = strings.TrimSpace(s)
		case "script":
			pr.Milestones[idx].Script = strings.TrimSpace(s)
		case "trigger":
			pr.Milestones[idx].Trigger = delivery.NormalizeMilestoneTrigger(s)
		case "report":
			pr.Milestones[idx].Report = strings.TrimSpace(s)
		case "publish_artifact":
			pr.Milestones[idx].PublishArtifact = strings.TrimSpace(s)
		}
	}
	p.cfg.Projects[p.section] = pr
	return nil
}

func (p *tomlParser) applyDelegateField(key, val string, lineNo int) error {
	dp := p.cfg.Delegates[p.section]
	s, err := unquoteString(val)
	if err != nil {
		return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
	}
	switch key {
	case "protocol":
		dp.Protocol = strings.ToLower(strings.TrimSpace(s))
	case "runtime_pin":
		dp.RuntimePin = strings.TrimSpace(s)
	case "binary":
		dp.Binary = strings.TrimSpace(s)
	case "a2a_url":
		dp.A2AURL = strings.TrimSpace(s)
	case "auth_env":
		dp.AuthEnv = strings.TrimSpace(s)
	case "model":
		dp.Model = strings.TrimSpace(s)
	case "model_family":
		dp.ModelFamily = strings.TrimSpace(s)
	}
	p.cfg.Delegates[p.section] = dp
	return nil
}

func (p *tomlParser) applySchedulerField(key, val string, lineNo int) error {
	switch key {
	case "enabled":
		b, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("%s:%d: invalid bool for scheduler.enabled: %w", p.path, lineNo, err)
		}
		p.cfg.Scheduler.Enabled = b
	case "open_stale_cases":
		b, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("%s:%d: invalid bool for scheduler.open_stale_cases: %w", p.path, lineNo, err)
		}
		p.cfg.Scheduler.OpenStaleCases = b
	case "auto_propose_cases":
		b, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("%s:%d: invalid bool for scheduler.auto_propose_cases: %w", p.path, lineNo, err)
		}
		p.cfg.Scheduler.AutoProposeCases = b
	case "sync_interval", "dream_interval", "stale_interval":
		s, err := unquoteString(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		s = strings.TrimSpace(s)
		switch key {
		case "sync_interval":
			p.cfg.Scheduler.SyncInterval = s
		case "dream_interval":
			p.cfg.Scheduler.DreamInterval = s
		case "stale_interval":
			p.cfg.Scheduler.StaleInterval = s
		}
	}
	return nil
}

func (p *tomlParser) applySetupField(key, val string, lineNo int) error {
	switch key {
	case "provisioning_harness", "provisioning_model":
		s, err := unquoteString(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		s = strings.TrimSpace(s)
		switch key {
		case "provisioning_harness":
			p.cfg.Setup.ProvisioningHarness = s
		case "provisioning_model":
			p.cfg.Setup.ProvisioningModel = s
		}
	}
	return nil
}

func (p *tomlParser) applyUpgradeField(key, val string, lineNo int) error {
	switch key {
	case "release_feed_url":
		s, err := unquoteString(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		p.cfg.Upgrade.ReleaseFeedURL = strings.TrimSpace(s)
	case "auto_sync":
		b, err := strconv.ParseBool(strings.TrimSpace(val))
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		p.cfg.Upgrade.AutoSync = b
	}
	return nil
}

func (p *tomlParser) applyIntegrationMetricField(key, val string, lineNo int) error {
	ip := p.cfg.Integrations[p.section]
	ms := ip.Metrics[p.subKey]
	switch key {
	case "threshold":
		fv, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return fmt.Errorf("%s:%d: invalid float for threshold: %w", p.path, lineNo, err)
		}
		ms.Threshold = fv
	case "baseline":
		fv, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return fmt.Errorf("%s:%d: invalid float for baseline: %w", p.path, lineNo, err)
		}
		ms.Baseline = fv
		ms.HasBaseline = true
	default:
		s, err := unquoteString(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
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
	ip.Metrics[p.subKey] = ms
	p.cfg.Integrations[p.section] = ip
	return nil
}

func (p *tomlParser) applyEndpointModelField(key, val string, lineNo int) error {
	ep := p.cfg.Endpoints[p.section]
	mIdx := -1
	for i := range ep.Models {
		if ep.Models[i].Name == p.subKey {
			mIdx = i
			break
		}
	}
	if mIdx < 0 {
		ep.Models = append(ep.Models, zone.EndpointModel{Name: p.subKey})
		mIdx = len(ep.Models) - 1
	}
	switch key {
	case "context_tokens", "output_tokens":
		n, err := strconv.Atoi(val)
		if err != nil || n < 1 {
			return fmt.Errorf("%s:%d: %s must be a positive integer", p.path, lineNo, key)
		}
		if key == "context_tokens" {
			ep.Models[mIdx].ContextTokens = n
		} else {
			ep.Models[mIdx].OutputTokens = n
		}
	case "modalities", "model_modalities":
		list, err := parseStringOrArray(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		for _, m := range list {
			if m != "text" && m != "multimodal" && m != "image_gen" {
				return fmt.Errorf("%s:%d: unknown model modality %q", p.path, lineNo, m)
			}
		}
		ep.Models[mIdx].Modalities = list
	case "capabilities":
		list, err := parseStringOrArray(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		for _, capName := range list {
			if !isValidEndpointCapability(capName) {
				return fmt.Errorf("%s:%d: unknown capability %q", p.path, lineNo, capName)
			}
		}
		ep.Models[mIdx].Capabilities = list
	default:
		return fmt.Errorf("%s:%d: unsupported key %q in [endpoints.%s.models.%q]", p.path, lineNo, key, p.section, p.subKey)
	}
	p.cfg.Endpoints[p.section] = ep
	return nil
}

func (p *tomlParser) applyVaultField(key, val string, lineNo int) error {
	vp := p.cfg.Vaults[p.section]
	s, err := unquoteString(val)
	if err != nil {
		return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
	}
	s = strings.TrimSpace(s)
	switch key {
	case "path":
		vp.Path = s
	case "zone":
		vp.Zone = zone.Zone(s)
	}
	p.cfg.Vaults[p.section] = vp
	return nil
}

func (p *tomlParser) applyIntegrationField(key, val string, lineNo int) error {
	ip := p.cfg.Integrations[p.section]
	switch key {
	case "token", "secret", "webhook_secret", "api_key", "password":
		return fmt.Errorf("%s:%d: inline secret %q is forbidden in [integrations.%s]; use auth_env / webhook_secret_env instead", p.path, lineNo, key, p.section)
	case "labels":
		lbls, err := parseStringOrArray(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		ip.Labels = lbls
	case "issue_features":
		features, err := parseCasePreservingArray(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		ip.IssueFeatures = features
	case "required_workflows":
		wfs, err := parseCasePreservingArray(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		ip.RequiredWorkflows = wfs
	case "allow_outbound_push":
		b, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("%s:%d: invalid bool for allow_outbound_push: %w", p.path, lineNo, err)
		}
		ip.AllowOutboundPush = b
	case "auto_pr":
		b, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("%s:%d: invalid bool for auto_pr: %w", p.path, lineNo, err)
		}
		ip.AutoPR = b
	default:
		s, err := unquoteString(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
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
	p.cfg.Integrations[p.section] = ip
	return nil
}

func (p *tomlParser) applyJudgeField(key, val string, lineNo int) error {
	z := zone.Zone(p.section)
	jp := p.cfg.Judges[z]
	switch key {
	case "issue_features":
		features, err := parseCasePreservingArray(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		jp.IssueFeatures = features
	default:
		s, err := unquoteString(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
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
	p.cfg.Judges[z] = jp
	return nil
}

func (p *tomlParser) applyEndpointField(key, val string, lineNo int) error {
	ep := p.cfg.Endpoints[p.section]
	switch key {
	case "zone":
		s, err := unquoteString(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		ep.Zone = zone.Zone(s)
	case "base_url":
		s, err := unquoteString(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		ep.BaseURL = s
	case "approved_for_secure":
		b, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("%s:%d: invalid bool for approved_for_secure: %w", p.path, lineNo, err)
		}
		ep.ApprovedForSecure = b
	case "auth_env":
		s, err := unquoteString(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		ep.AuthEnv = s
	case "auth_mode":
		s, err := unquoteString(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		mode := strings.ToLower(strings.TrimSpace(s))
		switch mode {
		case "", zone.AuthModeNone, zone.AuthModeCodexOAuth, zone.AuthModeGeminiOAuth, zone.AuthModeOpenCodex, zone.AuthModeManagedCodex:
			ep.AuthMode = mode
		default:
			return fmt.Errorf("%s:%d: unsupported auth_mode in [endpoints.%s] (expected none, codex_oauth, gemini_oauth or open_codex_chatgpt/open_codex_managed)", p.path, lineNo, p.section)
		}
	case "harnesses", "model_modalities", "capabilities", "models":
		list, err := parseStringOrArray(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		switch key {
		case "harnesses":
			ep.Harnesses = list
		case "model_modalities":
			for _, m := range list {
				if m != "text" && m != "multimodal" && m != "image_gen" {
					return fmt.Errorf("%s:%d: unknown model modality %q", p.path, lineNo, m)
				}
			}
			ep.ModelModalities = list
		case "capabilities":
			for _, capName := range list {
				if !isValidEndpointCapability(capName) {
					return fmt.Errorf("%s:%d: unknown capability %q", p.path, lineNo, capName)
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
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		ep.FallbackModel = s
	case "allowed_domains":
		doms, err := parseStringOrArray(val)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", p.path, lineNo, err)
		}
		ep.AllowedDomains = doms
	}
	p.cfg.Endpoints[p.section] = ep
	return nil
}

func finalizeLoadedConfig(cfg *Config, path string) error {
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
			return fmt.Errorf("%s: [integrations.%s]: %w (%q)", path, name, zone.ErrInvalidZone, ip.Zone)
		}
		if ip.SyncMode != "envelope_only" {
			return fmt.Errorf("%s: [integrations.%s]: sync_mode must be \"envelope_only\" (got %q)", path, name, ip.SyncMode)
		}
		cfg.Integrations[name] = ip
	}
	cfgDir := filepath.Dir(path)
	for name, vp := range cfg.Vaults {
		if strings.TrimSpace(vp.Path) == "" {
			return fmt.Errorf("%s: [vaults.%s]: path is required", path, name)
		}
		if !filepath.IsAbs(vp.Path) && cfgDir != "" && cfgDir != "." {
			vp.Path = filepath.Clean(filepath.Join(cfgDir, vp.Path))
		}
		if !vp.Zone.Valid() {
			return fmt.Errorf("%s: [vaults.%s]: %w (%q)", path, name, zone.ErrInvalidZone, vp.Zone)
		}
		cfg.Vaults[name] = vp
	}
	for _, ep := range cfg.Endpoints {
		if err := ep.ValidateOpenCodex(); err != nil {
			return err
		}
		for _, model := range ep.Models {
			if (model.ContextTokens == 0) != (model.OutputTokens == 0) || model.OutputTokens > model.ContextTokens {
				return fmt.Errorf("%s: endpoint %s model %s requires both token limits with output_tokens <= context_tokens", path, ep.Name, model.Name)
			}
		}
	}
	for k, jp := range cfg.Judges {
		if jp.Zone == "" {
			jp.Zone = k
		}
		if !jp.Zone.Valid() {
			return fmt.Errorf("%s: [judges.%s]: %w (%q)", path, k, zone.ErrInvalidZone, jp.Zone)
		}
		jp.Delegate = strings.ToLower(strings.TrimSpace(jp.Delegate))
		epName := strings.TrimSpace(jp.EndpointProfile)
		if jp.Delegate == "" && epName == "" {
			return fmt.Errorf("%s: [judges.%s]: delegate or endpoint_profile is required", path, jp.Zone)
		}
		if epName != "" {
			ep, ok := cfg.Endpoints[epName]
			if !ok {
				return fmt.Errorf("%s: [judges.%s]: %w (%q)", path, jp.Zone, ErrEndpointNotConfigured, epName)
			}
			if ep.Zone != jp.Zone {
				return fmt.Errorf("%s: [judges.%s]: endpoint %q belongs to zone %q, want %q", path, jp.Zone, epName, ep.Zone, jp.Zone)
			}
			jp.EndpointProfile = epName
			if strings.TrimSpace(jp.Model) == "" {
				jp.Model = strings.TrimSpace(ep.FallbackModel)
			}
		}
		if jp.Delegate == "" && strings.TrimSpace(jp.Model) == "" {
			return fmt.Errorf("%s: [judges.%s]: model is required", path, jp.Zone)
		}
		if k != jp.Zone {
			delete(cfg.Judges, k)
		}
		cfg.Judges[jp.Zone] = jp
	}
	if cfg.DeploymentTier != "" {
		if _, _, err := cfg.ValidateDeploymentTier(); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	for id, ws := range cfg.Workspaces {
		if ws.ID != id {
			return fmt.Errorf("workspace %s has no definition", id)
		}
		owners := map[string]string{}
		for pid, pr := range ws.Projects {
			if strings.TrimSpace(pr.Name) == "" {
				return fmt.Errorf("project %s needs a name", pid)
			}
			for _, repo := range pr.Repositories {
				if !slices.Contains(ws.Repositories, repo) {
					return fmt.Errorf("repository %s outside workspace %s", repo, id)
				}
			}
			for _, ref := range pr.Resources {
				conn, resource, ok := strings.Cut(ref, ":")
				if !ok || strings.TrimSpace(resource) == "" || !slices.Contains(ws.Connectors, conn) {
					return fmt.Errorf("invalid project resource %q in %s", ref, pid)
				}
			}
			for _, target := range pr.Targets {
				t, ok := cfg.Projects[target]
				if !ok || t.WorkspaceID != id || !slices.Contains(pr.Repositories, t.RepoID) {
					return fmt.Errorf("target %s is outside project %s repositories", target, pid)
				}
				if owners[target] != "" {
					return fmt.Errorf("target %s already belongs to project %s", target, owners[target])
				}
				owners[target] = pid
			}
		}
	}
	for _, p := range cfg.Projects {
		if p.DeploymentMode != "" {
			if err := delivery.ValidateProject(p); err != nil {
				return err
			}
		}
		if p.WorkspaceID == "" {
			continue
		}
		ws, ok := cfg.Workspaces[p.WorkspaceID]
		if !ok || !slices.Contains(ws.Repositories, p.RepoID) || (p.DefaultPlannerSeat != "" && !slices.Contains(ws.Seats, p.DefaultPlannerSeat)) {
			return fmt.Errorf("deployment target %s references resources outside workspace %s", p.ProjectID, p.WorkspaceID)
		}
	}
	return nil
}
