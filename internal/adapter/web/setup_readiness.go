package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// Keep the permissive legacy decoder. A v1 request must explicitly choose
// whether to write, and cannot smuggle runner grants or arbitrary commands.
func (p *provisionPlanRequest) UnmarshalJSON(raw []byte) error {
	type wire provisionPlanRequest
	var header struct {
		Version json.RawMessage `json:"onboarding_version"`
		Dry     *bool           `json:"dry_run"`
	}
	if err := json.Unmarshal(raw, &header); err != nil {
		return err
	}
	if header.Version == nil {
		return json.Unmarshal(raw, (*wire)(p))
	}
	if string(header.Version) != "1" || header.Dry == nil {
		return errors.New("unsupported onboarding request")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode((*wire)(p))
}

type stageDiagnostic struct {
	Code   string `json:"code"`
	Status string `json:"status"`
	Field  string `json:"field"`
	Detail string `json:"detail"`
}
type stageResult struct {
	ProjectID   string            `json:"project_id"`
	Readiness   string            `json:"readiness"`
	Approved    []string          `json:"approved_runner_ids"`
	Diagnostics []stageDiagnostic `json:"diagnostics"`
}

func (r *stageResult) report(index int, d stageDiagnostic) {
	d.Field = fmt.Sprintf("stages[%d].%s", index, d.Field)
	r.Diagnostics = append(r.Diagnostics, d)
	switch d.Status {
	case "fail":
		r.Readiness = "blocked"
	case "unknown":
		if r.Readiness != "blocked" {
			r.Readiness = "unknown"
		}
	case "pass":
		if r.Readiness == "" {
			r.Readiness = "ready"
		}
	case "skipped":
		if r.Readiness == "" {
			r.Readiness = "not_applicable"
		}
	}
}

func attachReadiness(resp map[string]any, results []stageResult, valid bool) {
	state := "not_applicable"
	for _, r := range results {
		switch r.Readiness {
		case "blocked":
			valid = false
		case "unknown":
			state = "unknown"
		case "ready":
			if state == "not_applicable" {
				state = "ready"
			}
		}
	}
	if !valid {
		state = "blocked"
	}
	resp["onboarding_version"] = 1
	resp["readiness"] = state
	resp["stage_results"] = results
}

func stageConfigCheck(p delivery.Project, cfg *config.Config, join, duplicate bool) (string, string) {
	if join || duplicate {
		return "policy_conflict", "project_id"
	}
	if p.ProjectID == "" {
		return "missing_field", "project_id"
	}
	if p.RepoID == "" {
		return "missing_field", "target_repo_id"
	}
	if p.PRUsage == "" {
		return "missing_field", "pr_usage"
	}
	nervCI := p.BackMergeVerification == delivery.BackMergeNervCI
	if (nervCI && p.BackMergeMode == "disabled") || (!nervCI && p.BackMergeVerification != "" && p.BackMergeVerification != delivery.BackMergeGitHub) {
		return "policy_conflict", "back_merge_verification"
	}
	if p.BackMergeMode == "" {
		return "missing_field", "back_merge_mode"
	}
	if p.PRUsage != "allowed" && p.PRUsage != "forbidden" {
		return "policy_conflict", "pr_usage"
	}
	if p.BackMergeMode != "disabled" && (p.PRUsage == "forbidden" || p.BackMergeMode != "case" && p.BackMergeMode != "actions") {
		return "policy_conflict", "back_merge_mode"
	}
	if p.BackMergeMode != "disabled" && p.BackMergeMethod == "" {
		return "missing_field", "back_merge_method"
	}
	if (p.BackMergeMode == "disabled" && p.BackMergeMethod != "") || (p.BackMergeMode != "disabled" && p.BackMergeMethod != "merge") {
		return "policy_conflict", "back_merge_method"
	}
	for _, f := range []struct{ field, value string }{
		{"back_merge_workflow", p.BackMergeWorkflow}, {"back_merge_ci", p.BackMergeCI}, {"back_merge_check", p.BackMergeCheck},
	} {
		needed := p.BackMergeMode == "actions" || nervCI && f.field != "back_merge_workflow"
		if needed && strings.TrimSpace(f.value) == "" {
			return "missing_field", f.field
		}
		if !needed && f.value != "" {
			return "policy_conflict", f.field
		}
	}
	if p.BackMergeMode == "actions" || nervCI {
		if strings.ContainsAny(p.BackMergeCheck, "\r\n\x00") || strings.TrimSpace(p.BackMergeCheck) != p.BackMergeCheck {
			return "policy_conflict", "back_merge_check"
		}
		if p.BackMergeCI == p.BackMergeWorkflow || !delivery.ValidBackWorkflow(p.BackMergeCI) {
			return "policy_conflict", "back_merge_ci"
		}
	}
	if p.BackMergeSettings.Validate() != nil {
		return "policy_conflict", "back_merge_workflow"
	}
	if !delivery.ValidBackBranch(p.DefaultBranch) {
		return "policy_conflict", "default_branch"
	}
	ws := cfg.Workspaces[p.WorkspaceID]
	if !slices.Contains(ws.Repositories, p.RepoID) {
		return "scope_mismatch", "target_repo_id"
	}
	ip := cfg.Integrations[p.CIConnector]
	if p.CIConnector == "" && p.BackMergeMode != "disabled" {
		return "missing_field", "ci_connector"
	}
	if p.CIConnector != "" && (!slices.Contains(ws.Connectors, p.CIConnector) || ip.Zone != zone.Secure || ip.Repo != "" && !app.RepoMatchesTarget(p.RepoID, ip.Repo)) {
		return "scope_mismatch", "ci_connector"
	}
	for j, m := range p.Milestones {
		field := fmt.Sprintf("milestones[%d]", j)
		if m.OwnerSeat != "" && (m.Mode != delivery.MilestoneModeAgentAuto || !slices.Contains(ws.Seats, m.OwnerSeat)) {
			return "scope_mismatch", field + ".owner_seat"
		}
		if m.Mode != "" && delivery.NormalizeMilestoneMode(string(m.Mode)) != m.Mode {
			return "policy_conflict", field + ".mode"
		}
		if m.Mode == delivery.MilestoneModeScript && (m.Workflow != "" || delivery.ValidateScriptPath(m.Script) != nil) {
			return "policy_conflict", field + ".script"
		}
		if m.Mode == delivery.MilestoneModeCIAuto && p.CIConnector == "" {
			return "missing_field", "ci_connector"
		}
		if m.Mode != delivery.MilestoneModeScript && (m.Script != "" || len(m.ScriptArgs) > 0 || m.Detached) {
			return "policy_conflict", field + ".script"
		}
	}
	if policy := p.Policy; policy != nil {
		if policy.Validate() != nil {
			return "policy_conflict", "release_policy"
		}
		if policy.Repo != "" && (!app.RepoMatchesTarget(p.RepoID, policy.Repo) || ip.Repo != "" && policy.Repo != ip.Repo) {
			return "scope_mismatch", "release_policy.repo"
		}
		if policy.Tag != nil && p.CIConnector == "" {
			return "missing_field", "ci_connector"
		}
		if policy.Tag != nil && policy.Tag.StageID != p.ProjectID {
			return "scope_mismatch", "release_policy.tag.stage_id"
		}
		if b := policy.BackMerge; b != nil && (p.BackMergeMode != "actions" || b.Connector != p.CIConnector || b.Repo != ip.Repo || b.BaseBranch != p.DefaultBranch || b.Workflow != p.BackMergeWorkflow || b.CIWorkflow != p.BackMergeCI) {
			return "policy_conflict", "release_policy.back_merge"
		}
	}
	if !p.DefaultEnvironment.Valid() {
		return "policy_conflict", "default_environment"
	}
	if delivery.ValidateProject(p) != nil {
		return "policy_conflict", "milestones"
	}
	return "", ""
}

// Follow only the selected stage's dependencies. Unrelated pipelines may
// legitimately use different policies in the same workspace.
func checkStageChain(p delivery.Project, projects map[string]delivery.Project) (string, string) {
	var stages []delivery.Project
	seen := map[string]bool{}
	var walk func(delivery.Project) bool
	walk = func(cur delivery.Project) bool {
		if done, ok := seen[cur.ProjectID]; ok {
			return done
		}
		seen[cur.ProjectID] = false
		for _, id := range cur.UpstreamTargets {
			up, ok := projects[id]
			if !ok || up.WorkspaceID != p.WorkspaceID || up.RepoID != p.RepoID || up.Zone != p.Zone || !walk(up) {
				return false
			}
		}
		seen[cur.ProjectID] = true
		stages = append(stages, cur)
		return true
	}
	if !walk(p) {
		return "scope_mismatch", "upstream_targets"
	}
	if app.ValidateStagePolicies(stages) != nil {
		return "policy_conflict", "release_policy"
	}
	return "", ""
}

func skippedBackMerge() stageDiagnostic {
	return stageDiagnostic{"not_applicable", "skipped", "back_merge_mode", "역병합 검사 대상이 아닙니다."}
}

func probeStages(ctx context.Context, cfg app.RuntimeConfigBundle, results []stageResult) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	probes := map[string]func(delivery.BackMergePolicy) error{}
	for i := range results {
		result := &results[i]
		p := cfg.Projects[result.ProjectID]
		if p.BackMergeMode == "disabled" {
			result.report(i, skippedBackMerge())
			continue
		}
		prefix := "release/"
		if p.Policy != nil && p.Policy.ReleaseBranchPrefix != "" {
			prefix = p.Policy.ReleaseBranchPrefix
		}
		g, ok := cfg.Connectors[p.CIConnector].(port.BackMergePreflight)
		if !ok {
			result.report(i, stageDiagnostic{"unsupported_provider", "unknown", "ci_connector", "해당 제공자의 역병합 검사를 지원하지 않습니다."})
			continue
		}
		if !g.AllowsPublicPush() || (cfg.DeploymentTier == config.TierVPCPrivate && !config.IsPrivateOrInternalURL(g.EndpointOrigin())) {
			result.report(i, stageDiagnostic{"connector_permission", "fail", "ci_connector", "커넥터 전송 권한과 배포 구역을 확인하세요."})
			continue
		}
		if probes[p.CIConnector] == nil {
			probes[p.CIConnector] = g.NewBackMergePreflight(ctx)
		}
		policy := delivery.BackMergePolicy{BackMergeSettings: p.BackMergeSettings, Connector: p.CIConnector, Repo: g.Target(), Base: p.DefaultBranch, Branch: prefix + "v1"}
		result.report(i, backMergeDiagnostic(probes[p.CIConnector](policy)))
	}
}

func backMergeDiagnostic(err error) stageDiagnostic {
	if err == nil {
		return stageDiagnostic{"ok", "pass", "back_merge_mode", "역병합 정책 확인 완료"}
	}
	var check port.BackMergeDiagnostic
	if !errors.As(err, &check) {
		return stageDiagnostic{"provider_unavailable", "unknown", "ci_connector", "커넥터에서 정책을 확인할 수 없습니다."}
	}
	status := "fail"
	code, field, message := check.BackMergeDiagnostic()
	switch code {
	case "rate_limited", "provider_unavailable", "connector_permission", "back_merge_environment_unavailable":
		status = "unknown"
	}
	return stageDiagnostic{code, status, field, message}
}

func (plan provisionPlanRequest) conflicts(cfg *config.Config, wsID string) bool {
	if cfg == nil {
		cfg = &config.Config{}
	}
	if _, ok := cfg.Workspaces[wsID]; ok && plan.JoinPeer == nil {
		return true
	}
	for _, p := range plan.Stages {
		if _, ok := cfg.Projects[strings.TrimSpace(p.ProjectID)]; ok {
			return true
		}
	}
	seen := map[string]bool{}
	duplicate := func(kind, id string) bool {
		key := kind + ":" + strings.TrimSpace(id)
		if seen[key] {
			return true
		}
		seen[key] = true
		return false
	}
	for _, repo := range plan.Repos {
		if path, ok := cfg.Repos[strings.TrimSpace(repo.ID)]; duplicate("repo", repo.ID) || ok && path != expandUserHomePath(repo.Path) {
			return true
		}
	}
	for _, ip := range plan.Integrations {
		if _, ok := cfg.Integrations[strings.TrimSpace(ip.Name)]; ok || duplicate("connector", ip.Name) {
			return true
		}
	}
	for _, ep := range plan.Endpoints {
		if _, ok := cfg.Endpoints[strings.TrimSpace(ep.Name)]; ok || duplicate("endpoint", ep.Name) {
			return true
		}
	}
	for _, vp := range plan.Vaults {
		if _, ok := cfg.Vaults[strings.TrimSpace(vp.Name)]; ok || duplicate("vault", vp.Name) {
			return true
		}
	}
	for _, seat := range plan.Seats {
		if duplicate("seat", seat.SeatID) {
			return true
		}
	}
	return false
}
