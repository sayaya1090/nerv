package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

type OIDCSettings struct {
	Issuer   string `json:"issuer"`
	ClientID string `json:"client_id"`
	Secret   string `json:"client_secret,omitempty"`
	Callback string `json:"callback"`
}

func ReadOIDCSettings(path string) (OIDCSettings, error) {
	var cfg OIDCSettings
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return OIDCSettings{}, err
	}
	return cfg, nil
}
func (s *Server) oidcSettings(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, 403, "administrator required")
		return
	}
	if s.oidcFile == "" {
		writeJSONError(w, 503, "OIDC configuration storage unavailable")
		return
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	cfg, err := ReadOIDCSettings(s.oidcFile)
	if err != nil {
		writeJSONError(w, 500, "cannot load provider settings")
		return
	}
	if r.Method == "GET" {
		if s.envOIDC {
			cfg = OIDCSettings{Issuer: os.Getenv("NERV_OIDC_ISSUER"), ClientID: os.Getenv("NERV_OIDC_CLIENT_ID"), Callback: os.Getenv("NERV_OIDC_CALLBACK")}
		}
		writeNoStoreJSON(w, 200, map[string]any{"issuer": cfg.Issuer, "client_id": cfg.ClientID, "callback": cfg.Callback, "has_secret": cfg.Secret != "", "environment_managed": s.envOIDC, "active_issuer": s.users.externalIssuer()})
		return
	}
	if s.envOIDC {
		writeJSONError(w, 409, "provider is managed by environment")
		return
	}
	var req struct {
		OIDCSettings
		KeepSecret bool `json:"keep_secret"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	next := req.OIDCSettings
	target, err := url.Parse(next.Callback)
	if err != nil || target.Path != s.basePath+"/auth/callback" || !s.isAllowedHost(target.Host) || !validOIDCURL(next.Issuer) || !validOIDCURL(next.Callback) || strings.TrimSpace(next.ClientID) == "" {
		writeJSONError(w, 400, "check HTTPS issuer, client ID and the registered callback URL")
		return
	}
	if req.KeepSecret && next.Secret == "" {
		if cfg.Issuer != next.Issuer || cfg.ClientID != next.ClientID || cfg.Callback != next.Callback {
			writeJSONError(w, 400, "enter a new client secret when changing provider or client")
			return
		}
		next.Secret = cfg.Secret
	}
	f, err := os.CreateTemp(filepath.Dir(s.oidcFile), ".oidc-")
	if err == nil {
		defer os.Remove(f.Name())
		err = json.NewEncoder(f).Encode(next)
		if err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
		if err == nil {
			err = os.Rename(f.Name(), s.oidcFile)
		}
	}
	if err != nil {
		writeJSONError(w, 500, "cannot save provider settings")
		return
	}
	writeNoStoreJSON(w, 200, map[string]bool{"restart_required": true})
}
func validOIDCURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == "" && u.RawQuery == ""
}
