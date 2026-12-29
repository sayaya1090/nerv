package web

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"github.com/sayaya1090/nerv/internal/core/capability"
)

const capabilitiesPath = "/api/capabilities"

// CapabilityUpdated is a scoped invalidation hint for the future settings
// writer. It never carries feature configuration or grants.
type CapabilityUpdated struct {
	Type            string `json:"type"`
	ContractVersion int    `json:"contract_version"`
	Zone            string `json:"zone"`
	WorkspaceID     string `json:"workspace_id"`
	Revision        string `json:"revision"`
}

type CapabilityDiagnostic struct {
	Field      string   `json:"field,omitempty"`
	Candidates []string `json:"candidates,omitempty"`
	ActionPath string   `json:"action_path,omitempty"`
	Message    string   `json:"message"`
	MessageKey string   `json:"message_key,omitempty"`
	Severity   string   `json:"severity,omitempty"`
	Code       string   `json:"code"`
	FeatureID  string   `json:"feature_id,omitempty"`
	Capability string   `json:"capability,omitempty"`
	Path       []string `json:"path,omitempty"`
}

type CapabilityFeature struct {
	capability.Descriptor
	DesiredState   string                 `json:"desired_state,omitempty"`
	Configurable   bool                   `json:"configurable"`
	EffectiveState string                 `json:"effective_state"`
	Reasons        []CapabilityDiagnostic `json:"reasons"`
}

type CapabilityCatalog struct {
	ContractVersion    int                 `json:"contract_version"`
	Revision           string              `json:"revision"`
	Zone               string              `json:"zone"`
	WorkspaceID        string              `json:"workspace_id"`
	Mode               string              `json:"mode"`
	Features           []CapabilityFeature `json:"features"`
	GrantedPermissions []string            `json:"granted_permissions"`
}

// CapabilityChange is the shared preview/save response. Only persistence may
// return Applied=true. No mutating route is installed by the catalog.
type CapabilityChange struct {
	Affected []string `json:"affected,omitempty"`
	CapabilityCatalog
	Valid       bool                   `json:"valid"`
	Applied     bool                   `json:"applied"`
	Diagnostics []CapabilityDiagnostic `json:"diagnostics"`
}

func (s *Server) handleSetupCapabilities(w http.ResponseWriter, r *http.Request) {
	initial, ok := s.authorizeSetupOrManager(r)
	if !ok {
		writeJSONError(w, 403, "setup token or node administrator required")
		return
	}
	mode := capability.Workspace
	if initial {
		mode = capability.Initial
	}
	if r.URL.Query().Get("mode") == capability.Join {
		mode = capability.Join
	}
	s.writeCapabilities(w, r, "secure", "", mode)
}

func (s *Server) handleWorkspaceCapabilities(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	s.writeCapabilities(w, r, string(wc.zone), wc.current.ID, capability.Workspace)
}

func (s *Server) writeCapabilities(w http.ResponseWriter, r *http.Request, z, ws, mode string) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(r.Header.Values("X-Nerv-Workspace")) > 1 || (ws == "" && r.Header.Get("X-Nerv-Workspace") != "") {
		writeJSONError(w, 400, "invalid capability scope")
		return
	}
	for k, values := range q {
		if len(values) != 1 || (k != "zone" && k != "workspace_id" && k != "mode" && k != "contract_version") {
			writeJSONError(w, 400, "invalid capability query")
			return
		}
	}
	if q.Has("contract_version") && q.Get("contract_version") != "1" {
		writeNoStoreJSON(w, 400, map[string]string{"error": "unsupported capability version", "code": "unsupported_contract"})
		return
	}
	if (q.Has("zone") && q.Get("zone") != z) || (q.Has("workspace_id") && (ws == "" || q.Get("workspace_id") != ws)) || (q.Has("mode") && q.Get("mode") != mode) {
		writeNoStoreJSON(w, 400, map[string]string{"error": "invalid capability scope", "code": "scope_mismatch"})
		return
	}
	result := CapabilityCatalog{ContractVersion: capability.ContractVersion, Zone: z, WorkspaceID: ws, Mode: mode, Features: []CapabilityFeature{}, GrantedPermissions: []string{}}
	// No additional feature grants until the host has verified scoped approvals.
	for _, d := range s.capabilities.Catalog(mode, nil) {
		result.Features = append(result.Features, CapabilityFeature{
			Descriptor: d, EffectiveState: "unknown", Configurable: true,
			Reasons: []CapabilityDiagnostic{{Code: "not_evaluated", Message: "Activation has not been evaluated."}},
		})
	}
	snap := s.capabilitySnapshot(result)
	raw, err := json.Marshal([]any{result, snap.Resources, snap.Current, snap.Bindings})
	if err != nil {
		writeJSONError(w, 500, "catalog unavailable")
		return
	}
	result.Revision = fmt.Sprintf("%x", sha256.Sum256(raw))
	if r.Method == http.MethodPost {
		s.previewCapabilities(w, r, result, snap)
		return
	}
	writeNoStoreJSON(w, 200, result)
}
