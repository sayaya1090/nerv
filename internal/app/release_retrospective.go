package app

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type ProductionDefault struct {
	StageID string         `json:"stage_id"`
	Policy  string         `json:"policy"`
	Ref     string         `json:"rollback_ref"`
	Basis   *RollbackBasis `json:"rollback_basis"`
}

type ReleaseRetrospective struct {
	ReleaseID    string                     `json:"release_id"`
	RepoID       string                     `json:"repo_id"`
	WorkspaceID  string                     `json:"workspace_id"`
	Zone         zone.Zone                  `json:"zone"`
	Version      string                     `json:"version"`
	CandidateSHA string                     `json:"candidate_sha"`
	PlannedRef   string                     `json:"planned_rollback_ref"`
	Next         []ProductionDefault        `json:"next_production"`
	LocalCommit  string                     `json:"local_commit,omitempty"`
	LocalStatus  string                     `json:"local_status"`
	LocalAt      time.Time                  `json:"local_checked_at"`
	Connector    string                     `json:"connector,omitempty"`
	RemoteRepo   string                     `json:"remote_repo,omitempty"`
	Remote       port.ReleaseTagObservation `json:"remote"`
	CheckedAt    time.Time                  `json:"checked_at"`
}

// InspectReleaseRetrospective uses the same ledger snapshot and selector as a
// new plan. It never creates a draft, reconciles jobs, or fetches Git refs.
func (s *Service) InspectReleaseRetrospective(ctx context.Context, r delivery.Release, rels map[string]delivery.Release) ReleaseRetrospective {
	out := ReleaseRetrospective{ReleaseID: r.ReleaseID, RepoID: r.TargetRepoID, WorkspaceID: r.WorkspaceID, Zone: r.Zone, Version: r.Version, CandidateSHA: r.Deployment.CandidateSHA, PlannedRef: r.Deployment.RollbackRef, Next: []ProductionDefault{}, LocalStatus: "unavailable", Remote: port.ReleaseTagObservation{Status: "unavailable", NotesStatus: "not_checked"}}
	tagName := r.Version
	if r.Policy != nil && r.Policy.Tag != nil {
		tagName = r.Policy.Tag.TagName(r.Version)
	}
	if r.Zone == zone.Secure && r.TargetRepoID != "" {
		ids := r.TargetIDs
		if len(ids) == 0 {
			ids = []string{r.ProjectID}
		}
		for _, id := range ids {
			p, ok := s.GetProject(id, r.Zone)
			if !ok || p.Zone != r.Zone || p.WorkspaceID != r.WorkspaceID || p.RepoID != r.TargetRepoID || p.DefaultEnvironment != delivery.EnvProduction {
				continue
			}
			ref, b := s.ResolveRollbackDefault(ctx, p, rels)
			out.Next = append(out.Next, ProductionDefault{id, p.RollbackRefPolicy, ref, b})
		}
		if dir := s.ConfiguredRepoPath(r.Zone, r.TargetRepoID); dir != "" {
			out.LocalCommit, out.LocalStatus = localTag(ctx, dir, tagName)
			if out.LocalStatus == "resolved" {
				out.LocalStatus = "mismatch"
				if !delivery.ValidCommitRevision(out.CandidateSHA) {
					out.LocalStatus = "candidate_unknown"
				} else if strings.EqualFold(out.LocalCommit, out.CandidateSHA) {
					out.LocalStatus = "match"
				}
			}
		}
	}
	out.LocalAt = time.Now().UTC()
	s.observeReleaseTag(ctx, r, tagName, &out)
	out.CheckedAt = time.Now().UTC()
	return out
}

func (s *Service) observeReleaseTag(ctx context.Context, r delivery.Release, tagName string, out *ReleaseRetrospective) {
	if r.Zone != zone.Secure || s.DeploymentTier() == "airgapped" {
		out.Remote.Status = "policy_denied"
		return
	}
	var allowed []ConnectorInfo
	if r.WorkspaceID != "" {
		ws, ok := s.Workspace(r.WorkspaceID)
		if !ok {
			out.Remote.Status = "permission_denied"
			return
		}
		allowed = s.WorkspaceConnectors(ws, r.Zone)
	}
	var selected port.ExternalConnector
	for _, c := range s.connectorsSnapshot() {
		if c.Zone() != r.Zone || c.Provider() != "github" || !repoMatchesTarget(r.TargetRepoID, c.Target()) || r.Deployment.Connector != "" && c.Name() != r.Deployment.Connector {
			continue
		}
		if r.Policy != nil && r.Policy.Tag != nil && !strings.EqualFold(c.Target(), r.Policy.Repo) {
			continue
		}
		if r.WorkspaceID != "" && !slices.ContainsFunc(allowed, func(info ConnectorInfo) bool { return info.Name == c.Name() }) {
			continue
		}
		if _, ok := c.(port.ReleaseTagReader); !ok {
			continue
		}
		if selected != nil {
			out.Remote.Status = "ambiguous"
			return
		}
		selected = c
	}
	if selected == nil {
		out.Remote.Status = "connector_unavailable"
		return
	}
	if s.enforceConnectorOutboundReadPolicy(selected, r.Zone) != nil {
		out.Remote.Status = "policy_denied"
		return
	}
	out.Connector, out.RemoteRepo = selected.Name(), selected.Target()
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out.Remote = selected.(port.ReleaseTagReader).ReadReleaseTag(ctx, tagName, r.Deployment.CandidateSHA)
}

func localTag(ctx context.Context, dir, version string) (string, string) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ref := "refs/tags/" + version
	if exec.CommandContext(ctx, "git", "check-ref-format", ref).Run() != nil {
		return "", "invalid_tag"
	}
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	cmd.Env = append(cmd.Environ(), "GIT_NO_LAZY_FETCH=1")
	raw, err := cmd.Output()
	commit := strings.TrimSpace(string(raw))
	if err != nil || !delivery.ValidCommitRevision(commit) {
		return "", "tag_missing_or_unresolved"
	}
	return commit, "resolved"
}
