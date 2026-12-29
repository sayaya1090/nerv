package web

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"slices"

	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

const capabilityPreviewPath = capabilitiesPath + "/preview"

func (s *Server) previewWorkspaceCapabilities(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	s.writeCapabilities(w, r, string(wc.zone), wc.current.ID, c.Workspace, wc.isAdmin())
}

// Only the host can supply existing providers. A repository checkbox is
// not proof of a usable checkout. New resources are validated by setup/apply.
func (s *Server) capabilityResources(cat CapabilityCatalog) c.Snapshot {
	snap := c.Snapshot{Current: map[string]c.Selection{}, Resources: map[string][]c.Ref{}, ResourceOwners: map[string]string{}}
	if cat.WorkspaceID == "" || cat.Zone != "secure" {
		return snap
	}
	ws, ok := s.svc.Workspace(cat.WorkspaceID)
	if !ok {
		return snap
	}
	for _, id := range s.svc.ConfiguredRepoIDs(zone.Secure) {
		if slices.Contains(ws.Repositories, id) {
			snap.Current["repo"] = c.Selection{Enabled: true}
			snap.ResourceOwners["repo:"+id] = "repo"
			snap.Resources["repo:"+id] = []c.Ref{{Capability: "repository.git", Version: "1.0.0"}}
		}
	}
	connectors, _ := s.svc.ListConnectors(zone.Secure)
	for _, conn := range connectors {
		if conn.Zone != zone.Secure || !slices.Contains(ws.Connectors, conn.Name) {
			continue
		}
		if conn.CIStatus || conn.PullRequestHost {
			snap.Current["connector"] = c.Selection{Enabled: true}
			snap.ResourceOwners["connector:"+conn.Name] = "connector"
			key := "connector:" + conn.Name
			if conn.CIStatus {
				snap.Resources[key] = append(snap.Resources[key], c.Ref{Capability: "ci.checks", Version: "1.0.0"})
			}
			if conn.PullRequestHost {
				snap.Resources[key] = append(snap.Resources[key], c.Ref{Capability: "source_host.pull_request", Version: "1.0.0"})
			}
		}
	}
	// Distinct projects can already have different, equally valid targets.
	targets := map[string]bool{}
	for _, p := range s.svc.ListProjects(zone.Secure) {
		if p.WorkspaceID != ws.ID || p.Zone != zone.Secure {
			continue
		}
		targets["repo:"+p.RepoID] = true
	}
	if len(targets) > 0 {
		snap.Current["stages"] = c.Selection{Enabled: true, Options: map[string]string{"stage_kind": "software"}}
		snap.Bindings = map[string]map[string][]string{"stages": {"repository.git": slices.Sorted(maps.Keys(targets))}}
	}
	return snap
}

var capabilityHelp = map[string]string{
	"unregistered":         "Register the required feature or remove its dependent selection.",
	"disabled":             "Enable the dependency explicitly or select an accessible resource.",
	"missing_permission":   "Request access before retrying.",
	"incompatible_version": "Choose a provider within the required version range.",
	"missing_capability":   "Configure a compatible provider.",
	"provider_required":    "Choose one of the available providers.",
	"invalid_provider":     "Review the saved provider and select an available replacement.",
	"cycle":                "Break the dependency cycle before enabling these features.",
	"conflict":             "Resolve the conflicting selections explicitly.",
}

type capabilityRequest struct {
	ContractVersion int    `json:"contract_version"`
	Expected        string `json:"expected_revision"`
	Changes         map[string]struct {
		Enabled   *bool             `json:"enabled"`
		Options   map[string]string `json:"options"`
		Providers map[string]string `json:"providers"`
	} `json:"changes"`
}

func decodeCapabilityRequest(w http.ResponseWriter, r *http.Request) *capabilityRequest {
	var body capabilityRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF || body.ContractVersion != 1 || body.Changes == nil {
		writeJSONError(w, 400, "invalid capability request")
		return nil
	}
	return &body
}
func (body capabilityRequest) selections(w http.ResponseWriter) (map[string]c.Selection, bool) {
	changes := map[string]c.Selection{}
	for id, patch := range body.Changes {
		if patch.Enabled == nil {
			writeJSONError(w, 400, "explicit enabled required")
			return nil, false
		}
		sel := c.Selection{Enabled: *patch.Enabled, Options: patch.Options, Providers: patch.Providers}
		if !validFeatureOptions(id, sel.Options) {
			writeJSONError(w, 400, "invalid capability option")
			return nil, false
		}
		changes[id] = sel
	}
	return changes, true
}
func describeChange(cat CapabilityCatalog, resolved c.Resolution) CapabilityChange {
	out := CapabilityChange{CapabilityCatalog: cat, Valid: resolved.Valid(), Affected: resolved.Affected, Diagnostics: []CapabilityDiagnostic{}}
	for _, i := range resolved.Issues {
		severity := "error"
		if i.Warning {
			severity = "warning"
		}
		out.Diagnostics = append(out.Diagnostics, CapabilityDiagnostic{Code: i.Code, Severity: severity, FeatureID: i.Feature, Capability: i.Capability, Field: i.Field, Path: i.Path, Candidates: i.Candidates, Message: capabilityHelp[i.Code], ActionPath: "/settings"})
	}
	for n := range out.Features {
		f := &out.Features[n]
		sel, ok := resolved.Next[f.ID]
		if !ok {
			continue
		}
		f.DesiredState = "disabled"
		if sel.Enabled {
			f.DesiredState = "enabled"
		}
		f.EffectiveState = f.DesiredState
		f.Reasons = []CapabilityDiagnostic{}
		for _, diag := range out.Diagnostics {
			if diag.FeatureID == f.ID {
				f.Reasons = append(f.Reasons, diag)
				if diag.Severity == "error" {
					f.EffectiveState = "blocked"
				}
			}
		}
	}
	return out
}

func validFeatureOptions(id string, options map[string]string) bool {
	for key, val := range options {
		if id != "stages" || !(key == "stage_kind" && (val == "software" || val == "generic") || (key == "ci_gate" || key == "pr_automation") && (val == "enabled" || val == "disabled")) {
			return false
		}
	}
	return true
}
