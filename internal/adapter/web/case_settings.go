package web

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func (s *Server) handleCaseSettings(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("caseID")
	ws := r.URL.Query().Get("workspace_id")
	header := r.Header.Get("X-Nerv-Workspace")
	if ws == "" {
		ws = header
	}
	admin := s.authenticate(r) == privSecureManager
	if session := requestSession(r); session != nil && session.grant.Scope == zone.Secure && session.grant.WorkspaceRoles[ws] == "admin" && header == ws {
		admin = true
	}
	if !admin || !sessionActive(r) || r.URL.Query().Get("zone") != "secure" || ws == "" || header != "" && header != ws {
		writeJSONError(w, 403, "project_settings_denied")
		return
	}
	if !s.allowCaseWork(w, r, id) {
		return
	}
	cmd := app.SettingsCommand{Action: "get"}
	if r.Method == http.MethodPost {
		var err error
		cmd, err = app.DecodeSettingsCommand(http.MaxBytesReader(w, r.Body, 512<<10))
		if err != nil || cmd.Action == "get" {
			writeJSONError(w, 400, "invalid_project_settings")
			return
		}
	}
	ctx := r.Context()
	if session := requestSession(r); session != nil && session.life != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		defer context.AfterFunc(session.life, cancel)()
	}
	v, err := s.svc.ManagerProjectSettings(ctx, id, ws, s.webActorID(r), cmd)
	if err != nil {
		status := 400
		switch {
		case errors.Is(err, app.ErrSettingsDenied):
			status = 403
		case errors.Is(err, app.ErrSettingsStale):
			status = 409
		case errors.Is(err, app.ErrSettingsSave):
			status = 503
		}
		writeJSONError(w, status, err.Error())
		return
	}
	if cmd.Action != "get" && cmd.Action != "validate" {
		s.broadcastSSE(zone.Secure)
	}
	writeNoStoreJSON(w, 200, v)
}

func matchesCaseCatalog(cfg *config.Config, want app.SettingsCatalog) bool {
	w, ok := cfg.Workspaces[want.Workspace.ID]
	if !ok {
		return false
	}
	actual := app.SettingsCatalog{Workspace: w, Targets: map[string]delivery.Project{}}
	for k, p := range cfg.Projects {
		actual.Targets[k] = delivery.NormalizeProject(p)
	}
	return actual.Revision() == want.Revision()
}

// Caller serializes with the manager editor and holds the catalog write lock.
// Validate a round trip before publishing. Keep the original bytes available
// until the case stream accepts the conditional audit event.
func (s *Server) saveCaseSettings(before, after app.SettingsCatalog, record func() error) error {
	path := s.configPath
	if path == "" {
		return app.ErrSettingsSave
	}
	old, err := os.ReadFile(path)
	if err != nil {
		return app.ErrSettingsSave
	}
	cfg, err := config.Load(path)
	if err != nil || !matchesCaseCatalog(cfg, before) {
		return app.ErrSettingsStale
	}
	cfg.Workspaces[after.Workspace.ID] = after.Workspace
	cfg.Projects = after.Targets
	dir, err := os.MkdirTemp(filepath.Dir(path), ".settings-*")
	if err != nil {
		return app.ErrSettingsSave
	}
	defer os.RemoveAll(dir)
	staged := filepath.Join(dir, "next.toml")
	backup := filepath.Join(dir, "previous.toml")
	if config.SaveAtomic(staged, cfg) != nil || os.WriteFile(backup, old, 0600) != nil {
		return app.ErrSettingsSave
	}
	check, err := config.Load(staged)
	if err != nil || !matchesCaseCatalog(check, after) {
		return app.ErrSettingsSave
	}
	current, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(current, old) {
		return app.ErrSettingsStale
	}
	if os.Rename(staged, path) != nil {
		return app.ErrSettingsSave
	}
	if err := record(); err != nil {
		if os.Rename(backup, path) != nil {
			return app.ErrSettingsSave
		}
		return app.ErrSettingsStale
	}
	return nil
}
