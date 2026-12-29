package web

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":     z,
		"projects": s.svc.ListProjects(z),
	})
}

func (s *Server) handleUpsertProject(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "manager privilege required to manage projects")
		return
	}
	s.upsertProject(w, r, nil)
}

func (s *Server) upsertProject(w http.ResponseWriter, r *http.Request, ws *workspace.Workspace) {
	var body struct {
		delivery.Project
		StageKind string `json:"stage_kind"`
	}
	if !decodeRequiredJSONBody(w, r, &body) {
		return
	}
	if body.StageKind != "" && body.StageKind != "software" {
		writeJSONError(w, 400, "software stage required")
		return
	}
	req := body.Project
	if pathID := strings.TrimSpace(r.PathValue("projectID")); pathID != "" {
		req.ProjectID = pathID
	}
	if ws != nil {
		req.WorkspaceID = ws.ID
		req.Zone = zone.Secure
		if repo := strings.TrimSpace(req.RepoID); repo != "" && !slices.Contains(ws.Repositories, repo) {
			writeJSONError(w, http.StatusForbidden, "repository is not assigned to this workspace")
			return
		}
		for _, connName := range []string{req.CIConnector, req.GitOpsConnector, req.CanaryConnector} {
			if c := strings.TrimSpace(connName); c != "" && !slices.Contains(ws.Connectors, c) {
				writeJSONError(w, http.StatusForbidden, "connector "+c+" is not assigned to this workspace")
				return
			}
		}
		if seat := strings.TrimSpace(req.DefaultPlannerSeat); seat != "" && !slices.Contains(ws.Seats, seat) {
			writeJSONError(w, http.StatusForbidden, "planner seat "+seat+" is not assigned to this workspace")
			return
		}
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	prev, existed := s.svc.GetProject(req.ProjectID, zone.Secure)
	if ws != nil && existed && prev.WorkspaceID != ws.ID {
		writeJSONError(w, http.StatusForbidden, "deployment target belongs to another workspace")
		return
	}
	// Preserve an existing policy when a legacy editor omits the whole group.
	if existed && req.BackMergeSettings == (delivery.BackMergeSettings{}) && prev.WorkspaceID == req.WorkspaceID && prev.RepoID == req.RepoID && prev.Zone == req.Zone {
		req.BackMergeSettings = prev.BackMergeSettings
	}
	// Only the operator configuration grants runner access. A stage edit must
	// neither widen the grant nor copy it to a new repository.
	var approved []string
	if existed && prev.WorkspaceID == req.WorkspaceID && prev.RepoID == req.RepoID && prev.Zone == req.Zone {
		approved = prev.VerificationRunners
	}
	if req.VerificationRunners != nil && !slices.Equal(req.VerificationRunners, approved) {
		writeJSONError(w, http.StatusForbidden, "verification_runners requires operator configuration")
		return
	}
	req.VerificationRunners = approved
	// Stage editors may omit repository instructions maintained in configuration.
	if existed && req.VerificationInstructions == "" && prev.WorkspaceID == req.WorkspaceID && prev.RepoID == req.RepoID && prev.Zone == req.Zone {
		req.VerificationInstructions = prev.VerificationInstructions
	}
	// Older editors omit the policy on label-only updates. Never infer it from the labels.
	if existed {
		if req.Policy == nil {
			req.Policy = prev.Policy
		}
		for i := range req.Milestones {
			m := &req.Milestones[i]
			if strings.TrimSpace(m.MilestoneID) != delivery.IndependentDeploymentID || m.Mode != delivery.MilestoneModeAgentAuto || strings.TrimSpace(m.TestKind) != "" {
				continue
			}
			for _, old := range prev.Milestones {
				if old.MilestoneID == delivery.IndependentDeploymentID && old.Mode == m.Mode {
					m.TestKind = old.TestKind
				}
			}
		}
	}
	saved, err := s.svc.UpsertProject(r.Context(), req)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrTierForbidsOpenZone) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	if err := s.persistProjectsToConfig(); err != nil {
		if existed {
			_, _ = s.svc.UpsertProject(r.Context(), prev)
		} else {
			_ = s.svc.DeleteProject(r.Context(), saved.ProjectID)
		}
		writeJSONError(w, http.StatusInternalServerError, "failed to persist project config: "+err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if saved.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		status = http.StatusCreated
	}
	writeNoStoreJSON(w, status, saved)
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "manager privilege required to delete projects")
		return
	}
	s.deleteProject(w, r, strings.TrimSpace(r.PathValue("projectID")), nil)
}

func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request, projectID string, ws *workspace.Workspace) {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing projectID")
		return
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	prev, existed := s.svc.GetProject(projectID, zone.Secure)
	if !existed || (ws != nil && prev.WorkspaceID != ws.ID) {
		writeJSONError(w, http.StatusNotFound, "project not found")
		return
	}
	if err := s.svc.DeleteProject(r.Context(), projectID); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrProjectInUse) {
			status = http.StatusConflict
		} else if errors.Is(err, app.ErrProjectNotFound) {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	if err := s.persistProjectsToConfig(); err != nil {
		// Roll back in-memory deletion on disk save failure.
		_, _ = s.svc.UpsertProject(r.Context(), prev)
		writeJSONError(w, http.StatusInternalServerError, "failed to persist project config: "+err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if prev.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"deleted": true, "project_id": projectID})
}

func (s *Server) handleValidateProject(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "manager privilege required to validate projects")
		return
	}
	s.validateProject(w, r, strings.TrimSpace(r.PathValue("projectID")), nil)
}

func (s *Server) validateProject(w http.ResponseWriter, r *http.Request, projectID string, ws *workspace.Workspace) {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing projectID")
		return
	}
	if ws != nil {
		prev, existed := s.svc.GetProject(projectID, zone.Secure)
		if !existed || prev.WorkspaceID != ws.ID {
			writeJSONError(w, http.StatusNotFound, "project not found")
			return
		}
	}
	rep, err := s.svc.ValidateProject(r.Context(), projectID)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrProjectNotFound) {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, rep)
}

type repoReleaseDefaults struct {
	HeadSHA          string              `json:"head_sha,omitempty"`
	ShortSHA         string              `json:"short_sha,omitempty"`
	DefaultBranch    string              `json:"default_branch,omitempty"`
	Commits          []repoCommitSummary `json:"commits,omitempty"`
	Workflows        []string            `json:"workflows,omitempty"`
	Connector        string              `json:"connector,omitempty"`
	GitOpsConnector  string              `json:"gitops_connector,omitempty"`
	GitOpsApp        string              `json:"gitops_app,omitempty"`
	CanaryConnector  string              `json:"canary_connector,omitempty"`
	PlannerSeat      string              `json:"planner_seat,omitempty"`
	HasMilestoneFile bool                `json:"has_milestone_file,omitempty"`
}

func (s *Server) buildRepoReleaseDefaults(ctx context.Context, z zone.Zone, repoIDs []string, zoneConns []app.ConnectorInfo, seatsByID map[string]archetype.Seat) (map[string]repoReleaseDefaults, map[string]string) {
	planners := map[string]string{}
	repoHeads := map[string]repoReleaseDefaults{}
	if z != zone.Secure {
		return repoHeads, planners
	}
	var firstCI, firstGitOps, firstCanary string
	for _, cs := range zoneConns {
		if firstCI == "" && (cs.Provider == "github" || cs.Provider == "gitlab") {
			firstCI = cs.Name
		} else if firstGitOps == "" && cs.Provider == "argocd" {
			firstGitOps = cs.Name
		} else if firstCanary == "" && cs.Provider == "prometheus" {
			firstCanary = cs.Name
		}
	}
	for _, repo := range repoIDs {
		planners[repo] = ""
		def := repoReleaseDefaults{
			DefaultBranch:   "main",
			GitOpsConnector: firstGitOps,
			CanaryConnector: firstCanary,
		}
		for _, cs := range zoneConns {
			if (cs.Provider == "github" || cs.Provider == "gitlab") && (strings.HasSuffix(strings.ToLower(cs.Target), "/"+strings.ToLower(repo)) || strings.EqualFold(cs.Target, repo)) {
				def.Connector = cs.Name
				break
			}
		}
		if def.Connector == "" {
			def.Connector = firstCI
		}
		if def.GitOpsConnector != "" {
			def.GitOpsApp = repo + "-prod"
		}
		if repoPath := s.svc.ConfiguredRepoPath(z, repo); repoPath != "" {
			gitCtx, gitCancel := context.WithTimeout(ctx, 2*time.Second)
			if rawBranch, bErr := exec.CommandContext(gitCtx, "git", "-C", repoPath, "symbolic-ref", "--short", "HEAD").Output(); bErr == nil {
				if br := strings.TrimSpace(string(rawBranch)); br != "" {
					def.DefaultBranch = br
				}
			}
			def.Commits = releaseCommitsPreferRemote(gitCtx, repoPath, def.DefaultBranch)
			if len(def.Commits) > 0 {
				def.HeadSHA = def.Commits[0].SHA
				def.ShortSHA = def.Commits[0].ShortSHA
			}
			gitCancel()
			if st, sErr := os.Stat(filepath.Join(repoPath, ".nerv", "release-milestones.toml")); sErr == nil && !st.IsDir() {
				def.HasMilestoneFile = true
			}
			if entries, wErr := os.ReadDir(filepath.Join(repoPath, ".github", "workflows")); wErr == nil {
				for _, ent := range entries {
					if ent.IsDir() {
						continue
					}
					n := ent.Name()
					if strings.HasSuffix(n, ".yml") || strings.HasSuffix(n, ".yaml") {
						def.Workflows = append(def.Workflows, n)
					}
				}
				slices.Sort(def.Workflows)
			}
		}
		repoHeads[repo] = def
	}
	for id, seat := range seatsByID {
		cur, configured := planners[seat.RepoID]
		if configured && seat.Zone == zone.Secure && (cur == "" || id < cur) {
			planners[seat.RepoID] = id
		}
	}
	for repo, seatID := range planners {
		if seatID == "" {
			continue
		}
		if def, ok := repoHeads[repo]; ok {
			def.PlannerSeat = seatID
			repoHeads[repo] = def
		}
	}
	return repoHeads, planners
}

func (s *Server) persistProjectsToConfig() error {
	if strings.TrimSpace(s.configPath) == "" {
		return nil
	}
	var cfg *config.Config
	if _, err := os.Stat(s.configPath); err == nil {
		loaded, lErr := config.Load(s.configPath)
		if lErr != nil {
			return lErr
		}
		cfg = loaded
	} else {
		cfg = &config.Config{
			Endpoints:    make(map[string]zone.EndpointProfile),
			Repos:        make(map[string]string),
			Projects:     make(map[string]delivery.Project),
			Delegates:    make(map[string]config.DelegateProfile),
			Judges:       make(map[zone.Zone]config.JudgeProfile),
			Integrations: make(map[string]config.IntegrationProfile),
			Vaults:       make(map[string]config.VaultProfile),
		}
	}
	next := make(map[string]delivery.Project)
	for _, p := range s.svc.ListProjects(zone.Secure) {
		next[p.ProjectID] = p
	}
	cfg.Projects = next
	return config.SaveAtomic(s.configPath, cfg)
}

// RecoverReleaseTests reconciles pending sends before resuming their CI watches.
func (s *Server) RecoverReleaseTests(ctx context.Context) error {
	recoveryErr := s.svc.RecoverReleaseTests(ctx)
	rels, err := s.svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		return errors.Join(recoveryErr, err)
	}
	for _, rel := range rels {
		if s.svc.GetReleaseArchive(rel.ReleaseID, zone.Secure, rel.Zone).Archived {
			continue
		}
		if releaseHasActiveCITests(rel) {
			s.watchReleaseTests(rel.ReleaseID)
		}
	}
	return recoveryErr
}

// MonitorReleaseRollouts resumes provider observation after a server restart.
func (s *Server) MonitorReleaseRollouts(ctx context.Context) {
	for ctx.Err() == nil {
		frames, stop, err := s.subscribeStream(zone.Secure)
		if err == nil {
			s.followReleaseRollouts(ctx, frames)
			stop()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func (s *Server) followReleaseRollouts(ctx context.Context, frames <-chan any) {
	for ctx.Err() == nil {
		releases, err := s.svc.ListReleases(ctx, zone.Secure)
		active := err != nil
		for _, r := range releases {
			if r.State != delivery.ReleaseDeploying && r.State != delivery.ReleaseRollingBack {
				continue
			}
			active = true
			updated, err := s.svc.ObserveReleaseRollout(ctx, r)
			if err != nil || updated.ReleaseID == "" || updated.State == r.State {
				continue
			}
			if updated.State == delivery.ReleaseReadyForDeploy {
				s.watchReleaseTests(updated.ReleaseID)
			}
			s.NotifyZone(updated.Zone)
		}
		var next <-chan time.Time
		if active {
			next = time.After(10 * time.Second)
		}
	waitForChange:
		for {
			select {
			case <-ctx.Done():
				return
			case <-next:
				break waitForChange
			case frame, ok := <-frames:
				if !ok {
					return
				}
				env, ok := frame.(StreamEnvelope)
				if ok && env.Type == string(ledger.ReleaseTestUpdated) &&
					(env.Data["state"] == string(delivery.ReleaseDeploying) || env.Data["state"] == string(delivery.ReleaseRollingBack)) {
					break waitForChange
				}
			}
		}
	}
}
