package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"

	"github.com/sayaya1090/nerv/internal/app"
	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const managementPath = "/api/package-management"

// Reserved outside the workspace ID grammar. The policy CAS is separate from
// per-workspace settings and never contains credentials or document data.
const nodeScope = "@node"
const policyScope = port.PackagePolicyScope

func validScopes(p port.BuiltinPackage) bool {
	sc := p.Scopes
	if sc.Execution != sc.Settings || sc.Data != sc.Execution {
		return false
	}
	if sc.Execution == "node" {
		return p.Managed && sc.Installation == "node" && p.CommandPath == ""
	}
	return sc.Execution == "workspace" && (sc.Installation == "node" || p.Managed && sc.Installation == "workspace")
}

type installation struct {
	Previous     map[string]pluginSnapshot `json:"previous,omitempty"`
	DataRoots    map[string]string         `json:"data_roots,omitempty"`
	Schemas      map[string]int            `json:"schemas,omitempty"`
	Audit        []pluginAudit             `json:"audit,omitempty"`
	LegacyRoutes []string                  `json:"legacy_routes,omitempty"`
	Operation    port.PackageOperation     `json:"operation,omitempty"`
	Provider     string
	Scopes       port.PackageScopes
	CommandPath  string
	Allowed      bool
	Versions     map[string]string
	Digests      map[string]string `json:"digests,omitempty"`
	DataVersion  int
	// Random approval identities must also have a live host grant.
	Requests map[string]string
}
type policyMap map[string]installation

type packageRow struct {
	ServiceMaps      []serviceView      `json:"service_maps,omitempty"`
	RollbackVersion  string             `json:"rollback_version,omitempty"`
	Runtime          string             `json:"runtime_status,omitempty"`
	Granted          []string           `json:"granted_permissions,omitempty"`
	Kind             string             `json:"kind,omitempty"`
	Source           string             `json:"source,omitempty"`
	Digest           string             `json:"artifact_sha256,omitempty"`
	Signature        string             `json:"signature_status,omitempty"`
	Requested        []string           `json:"requested_permissions,omitempty"`
	ID               string             `json:"id"`
	Version          string             `json:"version"`
	InstalledVersion string             `json:"installed_version"`
	Scopes           port.PackageScopes `json:"scopes"`
	Manager          string             `json:"manager"`
	Installed        bool               `json:"installed"`
	Active           bool               `json:"active"`
	Reason           string             `json:"reason"`
	Actions          []string           `json:"actions"`
}
type packageImpact struct {
	WorkspaceName string   `json:"workspace_name,omitempty"`
	Workspace     string   `json:"workspace_id"`
	Features      []string `json:"features"`
}
type managementResult struct {
	*PluginPreview
	ContractVersion int                 `json:"contract_version"`
	Zone            string              `json:"zone"`
	Workspace       string              `json:"workspace_id"`
	Features        []CapabilityFeature `json:"features,omitempty"`
	Revision        string              `json:"revision"`
	Packages        []packageRow        `json:"packages"`
	Impact          []packageImpact     `json:"impact"`
	Confirmation    string              `json:"confirmation,omitempty"`
	Valid           bool                `json:"valid"`
	ReasonCode      string              `json:"reason_code,omitempty"`
	Blocked         bool                `json:"blocked"`
}
type packageCommand struct {
	ID           string `json:"id"`
	Action       string `json:"action"`
	Expected     string `json:"expected_revision"`
	Preview      bool   `json:"preview"`
	Confirmation string `json:"confirmation"`
}

func (s *Server) readPolicy(ctx context.Context) (port.SettingsSnapshot, policyMap, error) {
	store, ok := s.store.(port.FeatureSettingsStore)
	if !ok {
		return port.SettingsSnapshot{}, nil, port.ErrSettingsUnavailable
	}
	state, err := store.ReadFeatures(ctx, port.FeatureScope{Node: s.settingsNode(), Zone: zone.Secure, Workspace: policyScope})
	entries := policyMap{}
	if err != nil || len(state.PackagePolicy) > 0 && json.Unmarshal(state.PackagePolicy, &entries) != nil || entries == nil {
		return state, nil, port.ErrSettingsUnavailable
	}
	return state, entries, nil
}
func (p registeredPackage) location(ws string) string {
	if p.info.Scopes.Installation == "node" {
		return nodeScope
	}
	return ws
}
func (s *Server) row(id, ws string, p registeredPackage, e installation) packageRow {
	node := ws == nodeScope
	sc := p.info.Scopes
	v := e.Versions[p.location(ws)]
	row := packageRow{ID: id, Version: p.descriptor.Version, InstalledVersion: v, Installed: v != "", Manager: sc.Installation, Scopes: sc, Actions: []string{}}
	key := p.location(ws)
	installed := p
	if p.external != nil {
		row.Runtime = "stopped"
		installed = p.releases[v]
		prev := e.Previous[key]
		if prior := p.releases[prev.Version]; prior.external != nil && prior.external.manifestHash == prev.Digest {
			row.RollbackVersion = prev.Version
		}
		row.Kind = "external"
		row.Source = p.provider
		row.Signature = "verified"
		row.Digest = p.external.manifest.SHA256
		row.Requested = p.descriptor.Permissions
		if installed.external != nil {
			// Enable always applies to the installed version, even when an update exists.
			row.Requested = installed.descriptor.Permissions
		}
		if v != "" && (installed.external == nil || installed.external.manifestHash != e.Digests[key]) {
			row.Runtime = "blocked"
			row.Reason = "integrity_mismatch"
			if node && e.Allowed {
				row.Actions = append(row.Actions, "deny")
			}
			if (node && sc.Installation == "node") || (!node && sc.Installation == "workspace" && e.Allowed) {
				row.Actions = append(row.Actions, "remove")
			}
			return row
		}
	}
	if e.Scopes.Installation != "" && (e.Operation != p.operation || !slices.Equal(e.LegacyRoutes, p.legacyRoutes) || e.Scopes != sc || (p.external == nil && e.CommandPath != p.info.CommandPath) || e.Provider != p.provider) {
		row.Reason = "scope_conflict"
		return row
	}
	if node {
		if e.Allowed {
			row.Actions = append(row.Actions, "deny")
		} else {
			row.Actions = append(row.Actions, "allow")
		}
	}
	if (node && sc.Installation == "node" && (p.external == nil || e.Allowed)) || (!node && sc.Installation == "workspace" && e.Allowed) {
		if !row.Installed {
			row.Actions = append(row.Actions, "install")
		} else {
			row.Actions = append(row.Actions, "remove")
			if row.RollbackVersion != "" {
				row.Actions = append(row.Actions, "rollback")
			}
			if v != row.Version && (p.external == nil || newerRelease(row.Version, v)) {
				row.Actions = append(row.Actions, "update")
			}
		}
	}
	switch {
	case !e.Allowed:
		row.Reason = "node_denied"
	case node && sc.Installation == "workspace":
		row.Reason = "workspace_managed"
	case v == "":
		row.Reason = "not_installed"
	case v != installed.descriptor.Version || e.schema(key) != installed.info.DataVersion:
		row.Reason = "update_required"
	case node && sc.Execution == "workspace":
		row.Reason = "workspace_activation"
	default:
		scope := port.FeatureScope{Node: s.settingsNode(), Zone: zone.Secure, Workspace: ws}
		grant := s.featureApprovals[approvalKey{scope, id}]
		row.Active = grant.registration == p.generation && grant.epoch != "" && grant.epoch == e.Requests[ws]
		row.Manager = sc.Execution
		if row.Active {
			row.Actions = append(row.Actions, "disable")
		} else {
			row.Reason = "approval_required"
			row.Actions = append(row.Actions, "enable")
			if e.Requests[ws] != "" {
				row.Actions = append(row.Actions, "disable")
			}
		}
	}
	if p.external != nil {
		if row.Active {
			row.Runtime = "running"
			row.Granted = installed.descriptor.Permissions
		}
		if !e.Allowed {
			row.Runtime = "blocked"
		}
	}
	return row
}

// Check the execution boundary independently of the transport and grant map.
// Reserved node keys can never be selected by a workspace identifier.
func (s *Server) matchesPackageScope(scope port.FeatureScope, p registeredPackage) bool {
	if scope.Zone != zone.Secure || scope.Node != s.settingsNode() {
		return false
	}
	if p.info.Scopes.Execution == "node" {
		return scope.Workspace == nodeScope
	}
	return workspace.ValidID(scope.Workspace)
}

func (s *Server) projectPackages(ctx context.Context, scope port.FeatureScope, state *port.SettingsSnapshot) error {
	var entries policyMap
	var active map[string]bool
	for id, p := range s.packages {
		if !p.managed {
			continue
		}
		if entries == nil {
			var err error
			_, entries, err = s.readPolicy(ctx)
			if err != nil {
				return err
			}
		}
		old := state.Features[id]
		delete(state.Features, id)
		if !s.matchesPackageScope(scope, p) || !s.row(id, scope.Workspace, p, entries[id]).Active {
			continue
		}
		if p.external != nil {
			p = p.releases[entries[id].Versions[p.location(scope.Workspace)]]
			if p.external != nil && p.external.manifest.Services != nil {
				if active == nil {
					active = map[string]bool{}
					w, _ := s.svc.Workspace(scope.Workspace)
					for _, repo := range w.Repositories {
						for name, st := range s.serviceGraphLocked(serviceScope{scope.Workspace, repo}, entries).resolve() {
							if st.Active {
								active[name] = true
							}
						}
					}
				}
				if !active[id] {
					continue
				}
			}
		}
		if p.project != nil {
			if entries[id].DataVersion != p.info.DataVersion {
				continue
			}
			projected, err := p.project(p.descriptor, p.info.DataVersion, old)
			if err != nil {
				continue
			}
			state.Features[id] = projected
			continue
		}
		state.Features[id] = port.FeatureSettings{Version: p.descriptor.Version, DataVersion: p.info.DataVersion, CommandPath: p.info.CommandPath, Selection: c.Selection{Enabled: true}}
	}
	return nil
}

func (s *Server) nodeManagement(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager || r.Header.Get("X-Nerv-Workspace") != "" {
		writeJSONError(w, 403, "node administrator required")
		return
	}
	s.managePackages(w, r, nodeScope)
}
func (s *Server) workspaceManagement(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	if !wc.isSecure() || !wc.isAdmin() || !workspace.ValidID(wc.current.ID) {
		writeJSONError(w, 403, "workspace administrator required")
		return
	}
	s.managePackages(w, r, wc.current.ID)
}

func (s *Server) managePackages(w http.ResponseWriter, r *http.Request, ws string) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	node := ws == nodeScope
	if err != nil || len(q["zone"]) != 1 || q.Get("zone") != "secure" || node && len(q) != 1 || !node && (len(q) != 2 || len(q["workspace_id"]) != 1 || q.Get("workspace_id") != ws) {
		writeJSONError(w, 403, "invalid scope")
		return
	}
	var cmd packageCommand
	if r.Method == "POST" {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if dec.Decode(&cmd) != nil || dec.Decode(new(any)) != io.EOF || cmd.ID == "" || cmd.Action == "" {
			writeJSONError(w, 400, "invalid package change")
			return
		}
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	if !sessionActive(r) {
		writeJSONError(w, 403, "session revoked")
		return
	}
	state, entries, err := s.readPolicy(r.Context())
	if err != nil {
		settingsError(w, err)
		return
	}
	result := s.management(ws, state, entries)
	if r.Method == "GET" {
		s.effectiveRows(r, ws, &result)
		writeNoStoreJSON(w, 200, result)
		return
	}
	if cmd.Expected != result.Revision {
		pluginError(w, 409, "revision_conflict")
		return
	}
	id := cmd.ID
	p, ok := s.packages[id]
	e := entries[id]
	if !ok || !p.managed || !node && p.info.Scopes.Execution == "node" || !slices.Contains(s.row(id, ws, p, e).Actions, cmd.Action) {
		writeJSONError(w, 403, "action unavailable")
		return
	}
	if e.Scopes.Installation == "" {
		e = installation{LegacyRoutes: p.legacyRoutes, Operation: p.operation, Provider: p.provider, Scopes: p.info.Scopes, CommandPath: p.info.CommandPath, Versions: map[string]string{}, Requests: map[string]string{}, DataVersion: p.info.DataVersion}
	}
	if e.Versions == nil || e.Requests == nil {
		writeJSONError(w, 503, "invalid policy")
		return
	}
	key := p.location(ws)
	from := e.Versions[key]
	if p.external != nil && cmd.Action == "enable" {
		p = p.releases[from]
		if err := p.external.verify(); err != nil {
			pluginError(w, 422, err.Error())
			return
		}
	}
	destructive := cmd.Action == "remove" || cmd.Action == "update" || cmd.Action == "rollback"
	requiresConfirmation := destructive || (cmd.Action == "install" && p.external != nil)
	if requiresConfirmation || cmd.Action == "disable" {
		result.Impact, err = s.impact(r.Context(), ws, id, p, entries, destructive)
		if err != nil {
			settingsError(w, err)
			return
		}
		for _, impact := range result.Impact {
			if len(impact.Features) > 1 {
				result.Blocked = true
				result.Valid = false
				result.ReasonCode = "dependent_features"
			}
		}
		if requiresConfirmation && p.external != nil {
			if !s.prepareRelease(w, r, ws, cmd, p, &e, &result) {
				return
			}
		} else if requiresConfirmation {
			raw, _ := json.Marshal([]any{ws, id, cmd.Action, result.Revision, result.Impact})
			result.Confirmation = s.moduleSignature(managementPath, string(raw), "preview")
		}
		if !cmd.Preview && (result.Blocked || requiresConfirmation && cmd.Confirmation != result.Confirmation) {
			pluginError(w, 409, "impact_confirmation_required")
			return
		}
	}
	if cmd.Action == "enable" && !s.canActivate(r.Context(), ws, p) {
		pluginError(w, 409, "dependency_blocked")
		return
	}
	if p.external == nil && (cmd.Action == "install" || cmd.Action == "update") && e.DataVersion != p.info.DataVersion {
		if !cmd.Preview {
			pluginError(w, 409, "migration_required")
			return
		}
		result.Valid = false
		result.Blocked = true
		result.ReasonCode = "migration_required"
	}
	if cmd.Preview {
		writeNoStoreJSON(w, 200, result)
		return
	}
	scope := port.FeatureScope{Node: s.settingsNode(), Zone: zone.Secure, Workspace: ws}
	k := approvalKey{scope, id}
	switch cmd.Action {
	case "allow":
		e.Allowed = true
	case "deny":
		e.Allowed = false
		clear(e.Requests)
	case "install", "update", "rollback":
		if p.external == nil {
			e.Versions[key] = p.descriptor.Version
		}
	case "remove":
		delete(e.Versions, key)
	case "enable":
		e.Requests[ws] = rand.Text()
	case "disable":
		delete(e.Requests, ws)
	}
	if destructive {
		if node {
			clear(e.Requests)
		} else {
			delete(e.Requests, ws)
		}
	}
	if p.external != nil {
		e.Audit = append(e.Audit, auditChange(r, ws, cmd, from, e.Versions[key], "committed"))
		if len(e.Audit) > 128 {
			e.Audit = e.Audit[len(e.Audit)-128:]
		}
	}
	entries[id] = e
	state.Generation++
	state.PackagePolicy, err = json.Marshal(entries)
	if err != nil || !sessionActive(r) {
		writeJSONError(w, 403, "authorization changed")
		return
	}
	if err = s.store.(port.FeatureSettingsStore).CommitFeatures(r.Context(), state); err != nil {
		settingsError(w, err)
		return
	}
	for a := range s.featureApprovals {
		if a.ID == id && e.Requests[a.Scope.Workspace] == "" {
			s.revokePackage(a)
		}
	}
	if cmd.Action == "enable" {
		if s.featureApprovals == nil {
			s.featureApprovals = map[approvalKey]featureApproval{}
		}
		perms := map[string]bool{}
		for _, permission := range p.descriptor.Permissions {
			perms[permission] = true
		}
		s.featureApprovals[k] = featureApproval{p.generation, e.Requests[ws], perms}
		if p.project != nil {
			s.executionGrants.Store(k, executionGrant{epoch: e.Requests[ws], version: p.descriptor.Version, provider: p.provider, schema: p.info.DataVersion, scopes: p.info.Scopes})
		}
	}
	s.notifyCapabilityUpdated(CapabilityUpdated{"capability.updated", 1, "secure", q.Get("workspace_id"), ""})
	result = s.management(ws, state, entries)
	s.effectiveRows(r, ws, &result)
	writeNoStoreJSON(w, 200, result)
}

func (s *Server) effectiveRows(r *http.Request, ws string, result *managementResult) {
	scope := port.FeatureScope{Node: s.settingsNode(), Zone: zone.Secure, Workspace: ws}
	for i := range result.Packages {
		row := &result.Packages[i]
		if !row.Active {
			continue
		}
		if _, rev := s.packageAccessLocked(r, scope, row.ID); rev == "" {
			row.Active = false
			row.Reason = "dependency_blocked"
			if row.Kind == "external" {
				row.Runtime = "blocked"
				row.Granted = nil
			}
			result.Features = slices.DeleteFunc(result.Features, func(f CapabilityFeature) bool { return f.ID == row.ID })
		}
	}
}

func (s *Server) management(ws string, state port.SettingsSnapshot, entries policyMap) managementResult {
	result := managementResult{Valid: true, ContractVersion: 1, Zone: "secure", Packages: []packageRow{}, Impact: []packageImpact{}}
	if ws != nodeScope {
		result.Workspace = ws
	}
	views := s.serviceMapsLocked(ws, entries)
	// Bind previews to the exact external release and live registration.
	var registrations []any
	for _, id := range slices.Sorted(maps.Keys(s.packages)) {
		p := s.packages[id]
		if !p.managed || ws != nodeScope && p.info.Scopes.Execution == "node" {
			continue
		}
		if p.external != nil {
			for _, version := range slices.Sorted(maps.Keys(p.releases)) {
				registrations = append(registrations, id, p.generation, p.releases[version].external.manifestHash, p.releases[version].external.registration)
			}
		}
		row := s.row(id, ws, p, entries[id])
		row.ServiceMaps = views[id]
		result.Packages = append(result.Packages, row)
		if ws == nodeScope && row.Active {
			info := p.info
			result.Features = append(result.Features, CapabilityFeature{Package: &info, Descriptor: p.descriptor, EffectiveState: "enabled"})
		}
	}
	raw, _ := json.Marshal([]any{state.Scope, ws, state.Generation, result.Packages, registrations, s.bundleKey})
	result.Revision = fmt.Sprintf("%x", sha256.Sum256(raw))
	return result
}

func (s *Server) canActivate(ctx context.Context, ws string, p registeredPackage) bool {
	scope := port.FeatureScope{Node: s.settingsNode(), Zone: zone.Secure, Workspace: ws}
	saved, err := s.store.(port.FeatureSettingsStore).ReadFeatures(ctx, scope)
	original := saved.Features[p.descriptor.ID]
	if err != nil || s.projectPackages(ctx, scope, &saved) != nil {
		return false
	}
	snap := s.capabilityResources(CapabilityCatalog{Zone: "secure", WorkspaceID: ws})
	valid := false
	s.capabilities.WithRegistrations(c.Workspace, func(ds []c.Descriptor, epochs map[string]uint64) {
		if epochs[p.descriptor.ID] != p.generation {
			return
		}
		view := s.featureView(scope, c.Workspace, true, ds, epochs, saved, snap)
		view.snap.Features = append(view.snap.Features, p.descriptor)
		for _, permission := range p.descriptor.Permissions {
			view.snap.Grants[permission] = true
		}
		selection := c.Selection{Enabled: true}
		if p.project != nil {
			profile, err := p.project(p.descriptor, p.info.DataVersion, original)
			if err != nil {
				return
			}
			selection = profile.Selection
			// Rebuild bindings with the proposed owner present. Otherwise a suspended
			// dependent cannot see its existing repository when it is reapproved.
			current := view.snap.Current
			app.BindFeatureResources(&view.snap, snap)
			maps.Copy(view.snap.Current, current)
		}
		valid = app.ResolveCapabilities(view.snap, map[string]c.Selection{p.descriptor.ID: selection}).Valid()
	})
	return valid
}

func (s *Server) impact(ctx context.Context, ws, id string, p registeredPackage, entries policyMap, destructive bool) ([]packageImpact, error) {
	out := []packageImpact{}
	targets := []string{ws}
	if destructive && ws == nodeScope && p.info.Scopes.Execution == "workspace" {
		targets = nil
		for _, workspace := range s.svc.Workspaces() {
			targets = append(targets, workspace.ID)
		}
		slices.Sort(targets)
	}
	var ds []c.Descriptor
	s.capabilities.WithRegistrations(c.Workspace, func(list []c.Descriptor, _ map[string]uint64) { ds = list })
	for _, target := range targets {
		scope := port.FeatureScope{Node: s.settingsNode(), Zone: zone.Secure, Workspace: target}
		saved, err := s.store.(port.FeatureSettingsStore).ReadFeatures(ctx, scope)
		if err != nil {
			return nil, err
		}
		if err = s.projectPackages(ctx, scope, &saved); err != nil {
			return nil, err
		}
		affected := []string{id}
		// Include indirect dependants and suspended activation requests on restart.
		queue := []c.Descriptor{p.descriptor}
		for len(queue) > 0 {
			source := queue[0]
			queue = queue[1:]
			for _, d := range ds {
				if slices.Contains(affected, d.ID) || (!saved.Features[d.ID].Selection.Enabled && entries[d.ID].Requests[target] == "") {
					continue
				}
				requires := slices.Clone(d.Requires)
				for _, cond := range d.ConditionalRequires {
					if saved.Features[d.ID].Selection.Options[cond.Field] == cond.Equals {
						requires = append(requires, cond.Requires...)
					}
				}
				if slices.Contains(d.DependsOn, source.ID) || slices.ContainsFunc(requires, func(ref c.Ref) bool {
					return slices.ContainsFunc(source.Provides, func(provided c.Ref) bool { return provided.Capability == ref.Capability })
				}) {
					affected = append(affected, d.ID)
					queue = append(queue, d)
				}
			}
		}
		if p.external == nil && len(affected) == 1 && entries[id].Requests[target] == "" && destructive && ws == nodeScope && target != nodeScope {
			continue
		}
		item := packageImpact{Features: affected}
		if target != nodeScope {
			item.Workspace = target
			if workspace, ok := s.svc.Workspace(target); ok {
				item.WorkspaceName = workspace.Name
			}
		}
		out = append(out, item)
	}
	return out, nil
}
