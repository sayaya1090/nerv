package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/app"
	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const packagePrefix = "/api/packages/"

var packageRoute = regexp.MustCompile(`^/plugins/[a-z][a-z0-9-]*$`)

type PackageInfo struct {
	Kind                 string             `json:"kind,omitempty"`
	UIMode               string             `json:"ui_mode,omitempty"`
	Isolation            string             `json:"isolation,omitempty"`
	FramePath            string             `json:"frame_path,omitempty"`
	CommandPath          string             `json:"command_path,omitempty"`
	GuideEnabled         bool               `json:"guide_enabled,omitempty"`
	GuideContractVersion int                `json:"guide_contract_version,omitempty"`
	FallbackTitle        string             `json:"fallback_title"`
	APIPath              string             `json:"api_path"`
	BundlePath           string             `json:"bundle_path"`
	Route                string             `json:"route"`
	Scopes               port.PackageScopes `json:"scopes"`
	DataVersion          int                `json:"data_version"`
}

type registeredPackage struct {
	releases     map[string]registeredPackage
	external     *externalModule
	legacyRoutes []string
	operation    port.PackageOperation
	project      func(c.Descriptor, int, port.FeatureSettings) (port.FeatureSettings, error)
	provider     string
	managed      bool
	descriptor   c.Descriptor
	generation   uint64
	info         PackageInfo
	bundle       string
	read         func(context.Context, port.FeatureScope) (json.RawMessage, error)
}

// RegisterPackages stages all resources before the registry commit. settingsMu
// serializes publication with catalog reads, approval changes and dispatch.
func (s *Server) RegisterPackages(ps ...port.BuiltinPackage) error {
	if len(ps) == 0 {
		return nil
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	if s.capabilities == nil {
		return c.ErrInvalid
	}
	var policy policyMap
	if _, ok := s.store.(port.FeatureSettingsStore); ok {
		var err error
		_, policy, err = s.readPolicy(context.Background())
		if err != nil {
			return err
		}
	}
	routes := map[string]bool{}
	for _, p := range s.packages {
		routes[p.info.Route] = true
	}
	owners := make(map[string]string)
	ds := make([]c.Descriptor, 0, len(ps))
	for _, p := range ps {
		d := p.Feature
		if p.Operation != "" && (s.operations[p.Operation] != d.ID || p.Scopes.Installation != "node" || p.Scopes.Execution != "workspace") {
			return c.ErrInvalid
		}
		for op, owner := range s.operations {
			if owner == d.ID && (p.Operation != op || !p.Managed || p.ProjectSettings == nil) {
				return c.ErrInvalid
			}
		}
		// A persisted owner cannot be replaced by switching to legacy grants or
		// by assigning the same command to a different package after restart.
		for id, entry := range policy {
			if id == d.ID {
				if !p.Managed || entry.Operation != p.Operation || !slices.Equal(entry.LegacyRoutes, p.LegacyRoutes) || entry.Scopes != p.Scopes || entry.Provider != p.Provider || entry.CommandPath != p.CommandPath {
					return c.ErrInvalid
				}
			} else if p.CommandPath != "" && entry.CommandPath == p.CommandPath {
				return c.ErrDuplicate
			}
		}
		if path := p.CommandPath; path != "" {
			if path != genericStagesPath || !slices.Contains(d.Permissions, "stage.write") {
				return c.ErrInvalid
			}
			if prior := s.packageOwners[path]; prior != "" && prior != d.ID || owners[path] != "" {
				return c.ErrDuplicate
			}
			owners[path] = d.ID
		}
		for path, owner := range s.packageOwners {
			if owner == d.ID && path != p.CommandPath {
				return c.ErrInvalid
			}
		}
		if p.BundleVersion != d.Version {
			return c.ErrVersion
		}
		if !packageRoute.MatchString(p.Route) || p.Read == nil || strings.TrimSpace(p.BundleJS) == "" || p.DataVersion < 1 ||
			!validScopes(p) ||
			!slices.Equal(d.Modes, []string{c.Workspace}) || !slices.Contains(d.ExtensionPoints, "route") ||
			len(d.UIExtensionIDs) == 0 || len(d.Permissions) == 0 {
			return c.ErrInvalid
		}
		for _, id := range d.UIExtensionIDs {
			if !strings.HasPrefix(id, "pkg."+d.ID+".") {
				return c.ErrInvalid
			}
		}
		for _, permission := range d.Permissions {
			if permission != "workspace.read" && permission != "case.read" && !(permission == "stage.write" && p.CommandPath == genericStagesPath) {
				return c.ErrInvalid
			}
		}
		if _, exists := s.packages[d.ID]; exists || routes[p.Route] {
			return c.ErrDuplicate
		}
		routes[p.Route] = true
		ds = append(ds, d)
	}
	epochs, err := s.capabilities.RegisterBatch(ds)
	if err != nil {
		return err
	}
	// Ownership survives removal to prevent fallback to legacy access.
	if s.packageOwners == nil {
		s.packageOwners = map[string]string{}
	}
	for path, id := range owners {
		s.packageOwners[path] = id
	}
	if s.packages == nil {
		s.packages = map[string]registeredPackage{}
	}
	for _, p := range ps {
		id := p.Feature.ID
		prefix := packagePrefix + id + "/"
		title := strings.TrimSpace(p.FallbackTitle)
		if title == "" {
			title = id
		}
		info := PackageInfo{CommandPath: p.CommandPath, FallbackTitle: title, APIPath: prefix + "read", BundlePath: prefix + "bundle.js", Route: p.Route, Scopes: p.Scopes, DataVersion: p.DataVersion}
		s.packages[id] = registeredPackage{legacyRoutes: slices.Clone(p.LegacyRoutes), operation: p.Operation, project: p.ProjectSettings, provider: p.Provider, managed: p.Managed, descriptor: p.Feature.Clone(), generation: epochs[id], info: info, bundle: p.BundleJS, read: p.Read}
	}
	return nil
}

func (s *Server) UnregisterPackage(id string) bool {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	return s.unregisterPackageLocked(id)
}

func (s *Server) unregisterPackageLocked(id string) bool {
	p, ok := s.packages[id]
	if !ok {
		return false
	}
	removed := s.capabilities.UnregisterGeneration(id, p.generation)
	if p.external != nil {
		for ws := range p.external.reads {
			p.external.cancel(ws)
		}
		for ws := range p.external.calls {
			p.external.cancel(ws)
		}
	}
	delete(s.packages, id)
	for k, a := range s.featureApprovals {
		if k.ID == id && a.registration == p.generation {
			s.executionGrants.Delete(k)
			delete(s.featureApprovals, k)
			ws := k.Scope.Workspace
			if ws == nodeScope {
				ws = ""
			}
			s.notifyCapabilityUpdated(CapabilityUpdated{"capability.updated", c.ContractVersion, string(k.Scope.Zone), ws, ""})
		}
	}
	return removed
}

// Resolve the same scoped snapshot as preview/save before dispatch. Do not
// pass the HTTP request, credentials, service or store into package code.
func (s *Server) packageAccess(r *http.Request, scope port.FeatureScope, id string) (registeredPackage, string) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	return s.packageAccessLocked(r, scope, id)
}
func (s *Server) packageAccessLocked(r *http.Request, scope port.FeatureScope, id string) (registeredPackage, string) {
	p, ok := s.packages[id]
	store, available := s.store.(port.FeatureSettingsStore)
	approval := s.featureApprovals[approvalKey{scope, id}]
	if !ok || !available || !s.matchesPackageScope(scope, p) || approval.registration != p.generation || !sessionActive(r) {
		return registeredPackage{}, ""
	}
	state, err := store.ReadFeatures(r.Context(), scope)
	if err != nil || (!p.managed && !state.Features[id].Selection.Enabled) {
		return registeredPackage{}, ""
	}
	if err := s.projectPackages(r.Context(), scope, &state); err != nil {
		return registeredPackage{}, ""
	}
	resources := s.capabilityResources(CapabilityCatalog{WorkspaceID: scope.Workspace, Zone: string(scope.Zone)})
	var revision string
	s.capabilities.WithRegistrations(c.Workspace, func(ds []c.Descriptor, epochs map[string]uint64) {
		if epochs[id] != p.generation {
			return
		}
		v := s.featureView(scope, c.Workspace, true, ds, epochs, state, resources)
		if !v.snap.Current[id].Enabled {
			return
		}
		result := app.ResolveCapabilities(v.snap, nil)
		// Legacy activation validates the entire selection. Managed packages
		// have independent grants, but global errors still block every grant.
		valid := result.Valid()
		if p.managed {
			valid = !slices.ContainsFunc(result.Issues, func(issue c.Issue) bool {
				return !issue.Warning && (issue.Feature == id || issue.Feature == "")
			})
		}
		if valid && result.Next[id].Enabled {
			revision = v.cat.Revision
		}
	})
	if p.external != nil && revision != "" {
		p = p.releases[state.Features[id].Version]
		if p.external == nil {
			return registeredPackage{}, ""
		}
	}
	if revision != "" && scope.Workspace == nodeScope {
		state, entries, err := s.readPolicy(r.Context())
		if err != nil || !s.row(id, nodeScope, p, entries[id]).Active {
			return registeredPackage{}, ""
		}
		revision = s.management(nodeScope, state, entries).Revision
	}
	return p, revision
}

func (s *Server) handlePackage(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	// A distinct URL per catalog revision also invalidates the browser's module map.
	version := q.Get("v")
	if q.Has("v") && len(q["v"]) == 1 && version != "" {
		q.Del("v")
	}
	// Only the analysis package read may select an operation. Keep the
	// closed query contract for all other packages and resources.
	kind := q.Get("kind")
	if len(q["kind"]) == 1 && (kind == "impact" || kind == "diagnosis") {
		q.Del("kind")
	}
	node := wc.current.ID == ""
	if err != nil || (node && (len(q) != 1 || s.authenticate(r) != privSecureManager)) || (!node && (len(q) != 2 || len(q["workspace_id"]) != 1 || !wc.isAdmin() || len(r.Header.Values("X-Nerv-Workspace")) != 1)) || len(q["zone"]) != 1 ||
		q.Get("workspace_id") != wc.current.ID || q.Get("zone") != "secure" ||
		wc.zone != zone.Secure {
		writeJSONError(w, 403, "invalid package scope")
		return
	}
	id, resource, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, packagePrefix), "/")
	scope := port.FeatureScope{Node: s.settingsNode(), Zone: wc.zone, Workspace: wc.current.ID}
	if node {
		scope.Workspace = nodeScope
	}
	p, revision := s.packageAccess(r, scope, id)
	if revision == "" || kind != "" && (resource != "read" || !p.providesAnalysis()) {
		// Use the same denial for missing and revoked packages to avoid disclosing installation.
		writeNoStoreJSON(w, 403, map[string]any{"error": "package unavailable", "schema_version": 1, "reason_code": "denied", "reason_message": serviceReasonMessages["denied"]})
		return
	}
	if version != "" && version != revision {
		writeNoStoreJSON(w, 409, map[string]string{"code": "revision_conflict", "error": "reload package catalog"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	switch resource {
	case "module-session":
		// Native import() cannot send X-Nerv-Token. Only a manager authenticated
		// by header can exchange it for a narrowly scoped module cookie.
		if version == "" || requestSession(r) != nil || r.Header.Get("X-Nerv-Token") == "" || s.authenticate(r) != privSecureManager {
			writeJSONError(w, 403, "module session denied")
			return
		}
		path := p.info.BundlePath
		if p.external != nil {
			path = p.info.FramePath
		}
		if path == "" {
			writeJSONError(w, 403, "no frame")
			return
		}
		s.issueModuleCookie(w, r, path)
		writeNoStoreJSON(w, 200, map[string]bool{"ready": true})
	case "frame.html":
		serveFrame(w, r, p, version)
	case "command":
		if p.external == nil || r.Method != "POST" {
			http.NotFound(w, r)
			return
		}
		if p.external.manifest.Services != nil {
			s.serviceCommand(w, r, scope, id, revision)
			return
		}
		s.invokeExternal(w, r, scope, p, revision, resource)
	case "bundle.js":
		if p.external != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Write([]byte(p.bundle))
	case "read":
		if p.providesAnalysis() {
			s.serveAnalysisFrame(w, r, scope, p, revision, kind)
			return
		}
		if p.providesCoupling() {
			s.serveCouplingFrameData(w, r, scope, p, revision)
			return
		}
		if p.external != nil {
			s.invokeExternal(w, r, scope, p, revision, resource)
			return
		}
		// Pass cancellation without passing request identity or session values.
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		stop := context.AfterFunc(r.Context(), cancel)
		defer stop()
		execution := scope
		if node {
			execution.Workspace = ""
		}
		ctx = port.WithPackageNamespace(ctx, execution, id, p.provider)
		data, err := p.read(ctx, execution)
		if err != nil || !json.Valid(data) {
			writeJSONError(w, 503, "package read failed")
			return
		}
		if _, current := s.packageAccess(r, scope, id); current != revision {
			writeJSONError(w, 403, "package changed")
			return
		}
		writeNoStoreJSON(w, 200, data)
	default:
		http.NotFound(w, r)
	}
}
