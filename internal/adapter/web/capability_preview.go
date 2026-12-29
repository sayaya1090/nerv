package web

import (
	"encoding/json"
	"io"
	"net/http"

	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/port"
)

const capabilityPreviewPath = capabilitiesPath + "/preview"

func (s *Server) previewWorkspaceCapabilities(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	s.writeCapabilities(w, r, string(wc.zone), wc.current.ID, c.Workspace, wc.isAdmin())
}

func (s *Server) capabilityResources(cat CapabilityCatalog) port.FeatureInventory {
	if cat.WorkspaceID == "" || cat.Zone != "secure" {
		return port.FeatureInventory{}
	}
	return s.svc.FeatureInventory(cat.WorkspaceID)
}

var capabilityHelp = map[string]string{
	"invalid_option":       "Check the selected feature configuration.",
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

func (body capabilityRequest) selections(w http.ResponseWriter, features []c.Descriptor) (map[string]c.Selection, bool) {
	defs := map[string]c.Descriptor{}
	for _, d := range features {
		defs[d.ID] = d
	}
	changes := map[string]c.Selection{}
	for id, patch := range body.Changes {
		if patch.Enabled == nil {
			writeJSONError(w, 400, "explicit enabled required")
			return nil, false
		}
		sel := c.Selection{Enabled: *patch.Enabled, Options: patch.Options, Providers: patch.Providers}
		if !defs[id].ValidOptions(sel.Options) {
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
