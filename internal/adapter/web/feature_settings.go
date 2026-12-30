package web

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"github.com/sayaya1090/nerv/internal/app"
	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type approvalKey struct {
	Scope port.FeatureScope
	ID    string
}
type featureApproval struct {
	registration uint64
	epoch        string
	permissions  map[string]bool
}

// SetFeatureApproval is a host-only replacement, never an HTTP request.
// An empty grant revokes. Approval is volatile and bound to this registration.
func (s *Server) SetFeatureApproval(scope port.FeatureScope, id string, permissions ...string) error {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	if s.packages[id].managed && len(permissions) > 0 {
		return app.ErrCapabilityDenied
	}
	key := approvalKey{scope, id}
	if _, ok := s.packages[id]; ok {
		old := s.featureApprovals[key].epoch
		defer func() {
			if old != s.featureApprovals[key].epoch {
				ws := scope.Workspace
				if ws == nodeScope {
					ws = ""
				}
				s.notifyCapabilityUpdated(CapabilityUpdated{"capability.updated", c.ContractVersion, string(scope.Zone), ws, ""})
			}
		}()
	}
	s.revokePackage(key)
	if len(permissions) == 0 {
		return nil
	}
	if scope.Zone != zone.Secure || scope.Node != s.settingsNode() {
		return app.ErrCapabilityDenied
	}
	if _, ok := s.svc.Workspace(scope.Workspace); !ok {
		return app.ErrCapabilityDenied
	}
	grants := map[string]bool{}
	for _, p := range permissions {
		switch p {
		case "workspace.read", "case.read", "stage.write":
			grants[p] = true
		default:
			return app.ErrCapabilityDenied
		}
	}
	err := app.ErrCapabilityDenied
	s.capabilities.WithRegistrations(c.Workspace, func(ds []c.Descriptor, epochs map[string]uint64) {
		for _, d := range ds {
			if d.ID != id || slices.ContainsFunc(permissions, func(p string) bool { return !slices.Contains(d.Permissions, p) }) {
				continue
			}
			if s.featureApprovals == nil {
				s.featureApprovals = map[approvalKey]featureApproval{}
			}
			s.featureApprovals[key] = featureApproval{epochs[id], rand.Text(), grants}
			err = nil
		}
	})
	return err
}

func (s *Server) settingsNode() string {
	if s.nodeCatalog != nil && s.nodeCatalog.LocalID() != "" {
		return s.nodeCatalog.LocalID()
	}
	return "local"
}

type settingsView struct {
	cat  CapabilityCatalog
	snap c.Snapshot
}

func (s *Server) featureView(scope port.FeatureScope, mode string, admin bool, ds []c.Descriptor, epochs map[string]uint64, saved port.SettingsSnapshot, inventory port.FeatureInventory) settingsView {
	cat := CapabilityCatalog{ContractVersion: 1, Zone: string(scope.Zone), WorkspaceID: scope.Workspace, Mode: mode, Features: []CapabilityFeature{}, GrantedPermissions: []string{}}
	visible := map[string]uint64{}
	approvals := map[string]string{}
	grants := map[string]bool{}
	for _, d := range ds {
		pkg := s.packages[d.ID]
		if pkg.external != nil {
			pkg = pkg.releases[saved.Features[d.ID].Version]
			if pkg.external == nil {
				continue
			}
			d = pkg.descriptor.Clone()
		}
		if scope.Workspace != "" && pkg.managed && !saved.Features[d.ID].Selection.Enabled {
			continue
		}
		approval := s.featureApprovals[approvalKey{scope, d.ID}]
		if len(d.Permissions) > 0 && (!admin || approval.registration != epochs[d.ID] || slices.ContainsFunc(d.Permissions, func(p string) bool { return !approval.permissions[p] })) {
			continue
		}
		for _, p := range d.Permissions {
			grants[p] = true
		}
		visible[d.ID] = epochs[d.ID]
		if len(d.Permissions) > 0 {
			approvals[d.ID] = approval.epoch
		}
		var info *PackageInfo
		if scope.Workspace != "" && pkg.generation != 0 && pkg.generation == epochs[d.ID] {
			copyInfo := pkg.info
			info = &copyInfo
		}
		cat.Features = append(cat.Features, CapabilityFeature{Package: info, Descriptor: d, Configurable: admin && (scope.Workspace == "" || !s.packages[d.ID].managed), EffectiveState: "unknown", Reasons: []CapabilityDiagnostic{{Code: "not_evaluated", Message: "Activation has not been evaluated."}}})
	}
	cat.GrantedPermissions = append(cat.GrantedPermissions, slices.Sorted(maps.Keys(grants))...)
	snap := c.Snapshot{}
	for _, f := range cat.Features {
		snap.Features = append(snap.Features, f.Descriptor)
	}
	snap.Grants = grants
	app.BindFeatureResources(&snap, inventory)
	for i := range cat.Features {
		f := &cat.Features[i]
		v, ok := saved.Features[f.ID]
		if !ok {
			continue
		}
		commandPath := ""
		dataVersion := 0
		if f.Package != nil {
			commandPath = f.Package.CommandPath
			dataVersion = f.Package.DataVersion
		}
		if v.CommandPath != commandPath || v.DataVersion != dataVersion || v.Version != f.Version || !f.ValidOptions(v.Selection.Options) {
			f.Configurable = false
			f.EffectiveState = "blocked"
			f.Reasons = []CapabilityDiagnostic{{Code: "migration_required", Message: "Configuration migration required."}}
			delete(snap.Current, f.ID)
			continue
		}
		snap.Current[f.ID] = v.Selection
		f.SettingsRevision = v.Revision
		f.CurrentProviders = maps.Clone(v.Selection.Providers)
		maps.DeleteFunc(f.CurrentProviders, func(name, pid string) bool { return !app.ProviderVisible(snap, name, pid) })
		f.Options = maps.Clone(v.Selection.Options)
	}
	raw, _ := json.Marshal([]any{scope, cat, visible, approvals, snap.Resources, snap.Current, snap.Bindings, saved.Generation})
	cat.Revision = fmt.Sprintf("%x", sha256.Sum256(raw))
	snap.Revision = cat.Revision
	return settingsView{cat, snap}
}

func (s *Server) serveFeatureSettings(w http.ResponseWriter, r *http.Request, scope port.FeatureScope, mode string, admin bool, body *capabilityRequest) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	store, _ := s.store.(port.FeatureSettingsStore)
	saved := port.SettingsSnapshot{Scope: scope, Schema: 1, Features: map[string]port.FeatureSettings{}}
	save := r.Method == http.MethodPut
	if scope.Workspace != "" && store != nil {
		var err error
		saved, err = store.ReadFeatures(r.Context(), scope)
		if err != nil {
			writeJSONError(w, 503, "settings unavailable")
			return
		}
	}
	if save && store == nil {
		writeJSONError(w, 503, "settings unavailable")
		return
	}
	if save && (body.Expected == "" || len(body.Changes) == 0) {
		writeJSONError(w, 400, "revision and changes required")
		return
	}
	if scope.Workspace != "" {
		if _, ok := s.svc.Workspace(scope.Workspace); !ok {
			settingsError(w, app.ErrCapabilityDenied)
			return
		}
	}
	if !sessionActive(r) {
		writeJSONError(w, 403, "authorization changed")
		return
	}
	// Never acquire Service.cfgMu inside the registry lock. Project updates
	// take these locks in the opposite order.
	withInventory := func(resources port.FeatureInventory) {
		s.resolveFeatureRequest(w, r, scope, mode, admin, body, store, saved, resources)
	}
	if save {
		if !s.svc.WithFeatureInventory(scope.Workspace, withInventory) {
			settingsError(w, app.ErrCapabilityDenied)
		}
		return
	}
	withInventory(s.capabilityResources(CapabilityCatalog{WorkspaceID: scope.Workspace, Zone: string(scope.Zone)}))
}

func (s *Server) resolveFeatureRequest(w http.ResponseWriter, r *http.Request, scope port.FeatureScope, mode string, admin bool, body *capabilityRequest, store port.FeatureSettingsStore, saved port.SettingsSnapshot, resources port.FeatureInventory) {
	save := r.Method == http.MethodPut
	legacy := saved.Features
	if scope.Zone == zone.Secure && scope.Workspace != "" {
		saved.Features = maps.Clone(legacy)
		if err := s.projectPackages(r.Context(), scope, &saved); err != nil {
			settingsError(w, err)
			return
		}
	}
	registry := s.capabilities
	if scope.Workspace == "" {
		registry = s.setupRegistry()
	}
	registry.WithRegistrations(mode, func(ds []c.Descriptor, epochs map[string]uint64) {
		view := s.featureView(scope, mode, admin, ds, epochs, saved, resources)
		if body == nil {
			cat := view.cat
			if len(saved.Features) > 0 {
				cat = describeChange(cat, app.ResolveCapabilities(view.snap, nil)).CapabilityCatalog
			}
			writeNoStoreJSON(w, 200, cat)
			return
		}
		if body.Expected != "" && body.Expected != view.cat.Revision {
			settingsError(w, app.ErrCapabilityConflict)
			return
		}
		changes, ok := body.selections(w, view.snap.Features)
		if !ok {
			return
		}
		for _, f := range view.cat.Features {
			if _, edited := changes[f.ID]; edited && !f.Configurable {
				settingsError(w, app.ErrFeatureMigration)
				return
			}
		}
		if err := app.PrepareFeatureChanges(saved, view.snap, changes); err != nil {
			settingsError(w, err)
			return
		}
		out := describeChange(view.cat, app.ResolveCapabilities(view.snap, changes))
		if save && out.Valid {
			if !admin || scope.Zone != zone.Secure || scope.Workspace == "" || !sessionActive(r) {
				settingsError(w, app.ErrCapabilityDenied)
				return
			}
			projected := saved.Features
			saved.Features = maps.Clone(legacy)
			// Stamp the package schema in the same CAS as the first activation.
			for _, f := range view.cat.Features {
				if _, edited := changes[f.ID]; edited && f.Package != nil {
					v := saved.Features[f.ID]
					if v.Version == "" {
						v.Version = f.Version
						v.DataVersion = f.Package.DataVersion
						v.CommandPath = f.Package.CommandPath
						saved.Features[f.ID] = v
					}
				}
			}

			next, err := app.CommitFeatureChanges(r.Context(), store, saved, view.snap, changes, body.Expected)
			if err != nil {
				settingsError(w, err)
				return
			}
			for id, v := range changes {
				if !v.Enabled {
					s.revokePackage(approvalKey{scope, id})
				}
			}
			// Reuse the same policy projection under settingsMu. Never persist
			// managed grants or depend on a second policy read after the CAS.
			next.Features = maps.Clone(next.Features)
			for id, pkg := range s.packages {
				if pkg.managed {
					delete(next.Features, id)
					if feature, ok := projected[id]; ok {
						next.Features[id] = feature
					}
				}
			}
			updated := s.featureView(scope, mode, admin, ds, epochs, next, resources)
			affected := out.Affected
			out = describeChange(updated.cat, app.ResolveCapabilities(updated.snap, nil))
			out.Affected = affected
			out.Applied = true
			s.notifyCapabilityUpdated(CapabilityUpdated{"capability.updated", 1, string(scope.Zone), scope.Workspace, out.Revision})
		}
		writeNoStoreJSON(w, 200, out)
	})
}

func sessionActive(r *http.Request) bool {
	session := requestSession(r)
	return session == nil || session.life == nil || session.life.Err() == nil
}

func settingsError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, port.ErrSettingsConflict), errors.Is(err, app.ErrCapabilityConflict):
		writeNoStoreJSON(w, 409, map[string]string{"error": "catalog changed", "code": "revision_conflict", "reason_code": "revision_conflict"})
	case errors.Is(err, app.ErrFeatureMigration):
		writeNoStoreJSON(w, 409, map[string]string{"error": "migration required", "code": "migration_required", "reason_code": "migration_required"})
	case errors.Is(err, app.ErrCapabilityDenied):
		writeJSONError(w, 403, "feature unavailable")
	default:
		writeJSONError(w, 503, "settings unavailable")
	}
}
