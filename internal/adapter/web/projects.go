package web

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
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
	var req delivery.Project
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if pathID := strings.TrimSpace(r.PathValue("projectID")); pathID != "" {
		req.ProjectID = pathID
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	prev, existed := s.svc.GetProject(req.ProjectID, zone.Secure)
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
	projectID := strings.TrimSpace(r.PathValue("projectID"))
	if projectID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing projectID")
		return
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	prev, existed := s.svc.GetProject(projectID, zone.Secure)
	if !existed {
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
	projectID := strings.TrimSpace(r.PathValue("projectID"))
	if projectID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing projectID")
		return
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
			if updated.State == delivery.ReleaseReleased {
				s.spawnPostReleaseCase(ctx, updated)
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
