package web

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/adapter/pluginruntime"
	"github.com/sayaya1090/nerv/internal/app"
	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"github.com/sayaya1090/nerv/sdk/pluginbundle"
	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

type externalModule struct {
	registration                     string
	sourceProvider                   string
	raw, signature                   []byte
	publicKey                        ed25519.PublicKey
	serverHash, frameHash, guideHash [32]byte
	manifest                         pluginmanifest.Manifest
	manifestHash                     string
	wasm, frame, guideRaw            []byte
	guide                            *pluginmanifest.GuideDeclaration
	// Guarded by settingsMu. A scope revoke never cancels another workspace.
	calls map[string]map[string]context.CancelFunc
	// Reads also cover evidence collection and dependent provider work,
	// outside the per-worker concurrency budget.
	reads map[string]map[string]context.CancelFunc
}

func (e *externalModule) verify() error {
	if len(e.publicKey) != ed25519.PublicKeySize || !ed25519.Verify(e.publicKey, e.raw, e.signature) {
		return pluginmanifest.ErrSignature
	}
	if fmt.Sprintf("%x", sha256.Sum256(e.raw)) != e.manifestHash || sha256.Sum256(e.wasm) != e.serverHash || sha256.Sum256(e.frame) != e.frameHash || sha256.Sum256(e.guideRaw) != e.guideHash {
		return pluginmanifest.ErrIntegrity
	}
	return nil
}

func (e *externalModule) cancel(ws string) {
	if e == nil {
		return
	}
	for _, cancel := range e.calls[ws] {
		cancel()
	}
	delete(e.calls, ws)
	for _, cancel := range e.reads[ws] {
		cancel()
	}
	delete(e.reads, ws)
}

// LoadExternal accepts a host-selected pin and immutable release. It does not
// install or grant any permission. No guest is converted to a built-in callback.
func (s *Server) LoadExternal(ctx context.Context, pin pluginmanifest.Pin, version string, raw, signature, artifact []byte) error {
	m, err := pluginmanifest.Verify(raw, signature, bytes.NewReader(artifact), pin, version)
	if err != nil {
		return err
	}
	files, err := pluginbundle.Inspect(m, artifact)
	if err != nil {
		return err
	}
	ext := &externalModule{reads: make(map[string]map[string]context.CancelFunc), manifest: m, sourceProvider: pin.SourceProvider(), manifestHash: fmt.Sprintf("%x", sha256.Sum256(raw)), wasm: files["server.wasm"], frame: files["frame.html"], guideRaw: files["guide.json"], calls: make(map[string]map[string]context.CancelFunc)}
	if len(ext.guideRaw) > 0 {
		parsedGuide, gErr := pluginmanifest.ParseGuide(m, ext.guideRaw)
		if gErr != nil {
			return gErr
		}
		ext.guide = &parsedGuide
	}
	if _, err = pluginruntime.Invoke(ctx, ext.wasm, nil); err != nil {
		return err
	}
	// Seal the inspected slices without retaining a second 16 MiB archive.
	ext.raw, ext.signature, ext.publicKey = bytes.Clone(raw), bytes.Clone(signature), bytes.Clone(pin.PublicKey)
	ext.serverHash, ext.frameHash, ext.guideHash = sha256.Sum256(ext.wasm), sha256.Sum256(ext.frame), sha256.Sum256(ext.guideRaw)
	ext.registration = rand.Text()
	id := m.ID
	prefix := packagePrefix + id + "/"
	uiMode := pluginmanifest.UIModeOf(m)
	info := PackageInfo{Kind: "external", UIMode: uiMode, FallbackTitle: id, APIPath: prefix + "read", DataVersion: m.DataVersion,
		Scopes: port.PackageScopes{Installation: m.Installation, Execution: "workspace", Settings: "workspace", Data: "workspace"}}
	d := c.Descriptor{ID: id, StepID: id, Version: version, ContractVersion: 1, Group: "external", LaterPath: "/settings", Modes: []string{c.Workspace}, Permissions: m.Permissions, Provides: []c.Ref{{Capability: id + ".view", Version: version}}, ConfigSchema: c.Schema{Type: "object"}, ExtensionPoints: []string{"settings"},
		I18n: c.I18n{Title: id + ".title", Summary: id + ".summary", On: id + ".on", Off: id + ".off", Short: id + ".short", What: id + ".what", Define: id + ".define", Workflow: id + ".workflow"}}
	switch uiMode {
	case pluginmanifest.UIModeHostData:
		info.Isolation = "host_data"
		info.Route = "/plugins/" + id
		d.UIExtensionIDs = []string{id + "-ui"}
		d.ExtensionPoints = []string{"route", "menu"}
	case pluginmanifest.UIModeDesignSystem, pluginmanifest.UIModeIsolatedIframe:
		if len(ext.frame) > 0 {
			info.Isolation = "iframe"
			info.Route = "/plugins/" + id
			info.FramePath = prefix + "frame.html"
			d.UIExtensionIDs = []string{id + "-ui"}
			d.ExtensionPoints = []string{"route", "menu"}
		}
	}
	if ext.guide != nil {
		info.GuideEnabled = true
		info.GuideContractVersion = ext.guide.ContractVersion
	}
	if slices.Contains(m.Extensions, "api.command") {
		info.CommandPath = prefix + "command"
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if s.capabilities == nil || s.externalClosed {
		return c.ErrInvalid
	}
	if _, ok := s.store.(port.FeatureSettingsStore); !ok {
		return port.ErrSettingsUnavailable
	}
	_, entries, err := s.readPolicy(ctx)
	if err != nil {
		return err
	}
	if owner, exists := entries[id]; exists && (owner.Provider != m.Source || owner.Scopes != info.Scopes || owner.Operation != "" || len(owner.LegacyRoutes) > 0) {
		return c.ErrInvalid
	}
	if err := d.Validate(); err != nil {
		return err
	}
	release := registeredPackage{external: ext, managed: true, descriptor: d, provider: m.Source, info: info}
	// The privileged projection must resolve to exactly one provider.
	for key, existing := range s.packages {
		if existing.external == nil {
			continue
		}
		if (key == id && existing.providesAnalysis() != release.providesAnalysis()) || (key != id && existing.providesAnalysis() && release.providesAnalysis()) {
			return c.ErrDuplicate
		}
		hasProjection := existing.providesCoupling()
		if (key == id && hasProjection != release.providesCoupling()) || (key != id && hasProjection && release.providesCoupling()) {
			return c.ErrDuplicate
		}
	}
	if current, exists := s.packages[id]; exists {
		if current.external == nil || current.external.sourceProvider != ext.sourceProvider || current.provider != m.Source || current.info.Scopes != info.Scopes || current.releases[version].external != nil {
			return c.ErrDuplicate
		}
		release.generation = current.generation
		ext.calls = current.external.calls
		ext.reads = current.external.reads
		current.releases[version] = release
		s.packages[id] = latestRelease(current.releases)
		s.notifyCapabilityUpdated(CapabilityUpdated{"capability.updated", 1, "secure", "", ""})
		return nil
	}
	for key, p := range s.packages {
		if key == id || info.Route != "" && info.Route == p.info.Route {
			return c.ErrDuplicate
		}
	}
	epochs, err := s.capabilities.RegisterBatch([]c.Descriptor{d})
	if err != nil {
		return err
	}
	if s.packages == nil {
		s.packages = map[string]registeredPackage{}
	}
	release.generation = epochs[id]
	s.packages[id] = latestRelease(map[string]registeredPackage{version: release})
	s.notifyCapabilityUpdated(CapabilityUpdated{"capability.updated", 1, "secure", "", ""})
	return nil
}

func serveFrame(w http.ResponseWriter, r *http.Request, p registeredPackage, version string) {
	if p.external == nil || p.info.FramePath == "" || version == "" || r.Header.Get("Sec-Fetch-Dest") != "iframe" {
		writeJSONError(w, 403, "frame unavailable")
		return
	}
	w.Header().Set("Content-Security-Policy", "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(p.external.frame)
}

type guestResponse struct {
	Contract  int                        `json:"contract_version"`
	RequestID string                     `json:"request_id"`
	Data      json.RawMessage            `json:"data"`
	Writes    map[string]json.RawMessage `json:"writes"`
}

func (s *Server) invokeExternal(w http.ResponseWriter, r *http.Request, scope port.FeatureScope, p registeredPackage, revision, op string) {
	data, status, message := s.runExternal(r, scope, p, revision, op, nil)
	if status != 200 {
		writeJSONError(w, status, message)
		return
	}
	writeNoStoreJSON(w, 200, data)
}

func sourceConfigurationPayload(provider string, repositories []string) map[string]any {
	return map[string]any{"schema_version": 1, "interface": "SourceControl", "major": 1, "operation": "configuration.read", "provider": provider, "repositories": repositories}
}

func (s *Server) runExternal(r *http.Request, scope port.FeatureScope, p registeredPackage, revision, op string, projection any) (json.RawMessage, int, string) {
	e := p.external
	m := e.manifest
	ws, ok := s.svc.Workspace(scope.Workspace)
	if !ok || ws.ID != scope.Workspace || m.Source != p.provider || m.ID != p.descriptor.ID ||
		(op == "command" && (p.info.CommandPath == "" || r.Method != "POST")) {
		return nil, 403, "plugin unavailable"
	}
	req := map[string]any{"contract_version": 1, "id": m.ID, "version": m.Version, "operation": op, "grants": m.Permissions, "workspace": map[string]string{"id": ws.ID, "name": ws.Name}}
	if p.providesAnalysis() {
		if projection == nil || op != "read" {
			return nil, 403, "analysis unavailable"
		}
		req["workspace"] = map[string]string{"id": "scoped", "name": "Scoped"}
	}
	if projection != nil {
		req["payload"] = projection
	}
	requestID := ""
	if op == "command" {
		payload, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, pluginruntime.MaxMessage))
		if err != nil || !json.Valid(payload) {
			return nil, 400, "invalid command"
		}
		requestID = rand.Text()
		req["request_id"] = requestID
		req["payload"] = json.RawMessage(payload)
	}
	ctx, cancel := context.WithTimeout(r.Context(), pluginruntime.TotalLimit)
	defer cancel()
	if sess := requestSession(r); sess != nil && sess.life != nil {
		defer context.AfterFunc(sess.life, cancel)()
	}
	s.settingsMu.Lock()
	current, rev := s.packageAccessLocked(r, scope, m.ID)
	if current.external != e || rev != revision {
		s.settingsMu.Unlock()
		return nil, 403, "plugin changed"
	}
	calls := e.calls[ws.ID]
	if len(calls) >= 2 {
		s.settingsMu.Unlock()
		return nil, 429, "plugin busy"
	}
	if calls == nil {
		calls = map[string]context.CancelFunc{}
		e.calls[ws.ID] = calls
	}
	key := rand.Text()
	calls[key] = cancel
	s.settingsMu.Unlock()
	defer func() { s.settingsMu.Lock(); delete(calls, key); s.settingsMu.Unlock() }()
	if slices.Contains(m.Permissions, "case.read") {
		ids, err := s.store.ListCases(ctx)
		if err != nil {
			return nil, 503, "projection unavailable"
		}
		rows := []map[string]string{}
		projectionBytes := 0
		for _, id := range ids {
			if ctx.Err() != nil {
				return nil, 503, "projection cancelled"
			}
			item, _, err := s.svc.LoadCaseWithEvents(ctx, id)
			if err == nil && item != nil && item.WorkspaceID == ws.ID && item.Zone == scope.Zone && !item.IsDismissedProposal() {
				projectionBytes += len(item.ID) + len(item.Goal) + len(item.State) + 40
				if projectionBytes > pluginruntime.MaxMessage {
					return nil, 413, "projection too large"
				}
				rows = append(rows, map[string]string{"case_id": item.ID, "title": item.Goal, "state": string(item.State)})
			}
		}
		req["cases"] = rows
	}
	var targets []string
	if e.sourceProvider != "" {
		if op != "read" || projection != nil || scope.Zone != "secure" {
			return nil, 403, "projection denied"
		}
		targets, ok = s.svc.SourceConfiguration(ws.ID, e.sourceProvider)
		if !ok {
			return nil, 403, "projection denied"
		}
		req["payload"] = sourceConfigurationPayload(e.sourceProvider, targets)
	}
	input, err := json.Marshal(req)
	if err != nil || len(input) > pluginruntime.MaxMessage {
		return nil, 413, "projection too large"
	}
	output, err := pluginruntime.Invoke(ctx, e.wasm, input)
	if e.sourceProvider != "" {
		latest, allowed := s.svc.SourceConfiguration(ws.ID, e.sourceProvider)
		if !allowed || !slices.Equal(targets, latest) {
			return nil, 403, "projection changed"
		}
	}
	var result guestResponse
	valid := err == nil && json.Unmarshal(output, &result) == nil && result.Contract == 1 && result.RequestID == requestID && len(result.Data) > 0 && (len(result.Writes) == 0 || op == "command" && slices.Contains(m.Permissions, "plugin.data.write"))
	status, message := func() (int, string) {
		s.settingsMu.Lock()
		defer s.settingsMu.Unlock()
		current, rev = s.packageAccessLocked(r, scope, m.ID)
		if current.external != e || rev != revision || r.Context().Err() != nil {
			return 403, "plugin changed"
		}
		if errors.Is(err, pluginruntime.ErrBusy) {
			return 429, "plugin busy"
		}
		if !valid || ctx.Err() != nil {
			s.revokePackage(approvalKey{scope, m.ID})
			s.notifyCapabilityUpdated(CapabilityUpdated{"capability.updated", 1, "secure", ws.ID, ""})
			return 503, "plugin execution failed"
		}
		if len(result.Writes) > 0 {
			ns := port.PackageNamespace{FeatureScope: scope, Feature: m.ID, Provider: m.Source}
			if err := s.commitGuest(ctx, ns, result.Writes); err != nil {
				return 409, "plugin write rejected"
			}
		}
		return 200, ""
	}()
	return result.Data, status, message
}

// Store guest records in a reserved scope outside workspace ID grammar.
// Only host-derived namespace keys reach the settings store.
func (s *Server) commitGuest(ctx context.Context, ns port.PackageNamespace, writes map[string]json.RawMessage) error {
	store := s.store.(port.FeatureSettingsStore)
	scope := ns.FeatureScope
	_, policy, err := s.readPolicy(ctx)
	if err != nil {
		return err
	}
	entry := policy[ns.Feature]
	key := s.packages[ns.Feature].location(scope.Workspace)
	scope.Workspace = dataLocation(ns, entry.DataRoots[key])
	state, err := store.ReadFeatures(ctx, scope)
	if err != nil {
		return err
	}
	values := map[string]json.RawMessage{}
	if len(state.PluginData) > 0 && (json.Unmarshal(state.PluginData, &values) != nil || values == nil) {
		return port.ErrSettingsUnavailable
	}
	for k, v := range writes {
		if len(k) > 64 || strings.TrimSpace(k) == "" {
			return c.ErrInvalid
		}
		values[k] = v
	}
	state.PluginData, err = json.Marshal(values)
	if err != nil || len(state.PluginData) > 1<<20 {
		return c.ErrInvalid
	}
	state.Generation++
	return store.CommitFeatures(ctx, state)
}

// trackRead binds a whole projection request to the exact workspace grant.
// Diagnosis binds the same context to both providers, even between WASI calls.
func (s *Server) trackRead(r *http.Request, scope port.FeatureScope, p registeredPackage, rev string) (*http.Request, func()) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	current, v := s.packageAccessLocked(r, scope, p.descriptor.ID)
	if v == "" || v != rev || current.external != p.external || r.Context().Err() != nil {
		return nil, nil
	}
	ctx, cancel := context.WithCancel(r.Context())
	reads := p.external.reads[scope.Workspace]
	if reads == nil {
		reads = map[string]context.CancelFunc{}
		p.external.reads[scope.Workspace] = reads
	}
	key := rand.Text()
	reads[key] = cancel
	return r.WithContext(ctx), func() {
		cancel()
		s.settingsMu.Lock()
		delete(reads, key)
		if len(reads) == 0 && len(p.external.reads[scope.Workspace]) == 0 {
			delete(p.external.reads, scope.Workspace)
		}
		s.settingsMu.Unlock()
	}
}

func (s *Server) revokePackage(k approvalKey) {
	s.packages[k.ID].external.cancel(k.Scope.Workspace)
	s.executionGrants.Delete(k)
	delete(s.featureApprovals, k)
}

// ListPluginGuides returns dynamically discovered, workspace-authorized plugin UI guide
// descriptors for the active version of each enabled external plugin.
func (s *Server) ListPluginGuides(ctx context.Context, workspaceID string) []app.PluginGuideDescriptor {
	wsID := strings.TrimSpace(workspaceID)
	if s == nil || wsID == "" || s.capabilities == nil {
		return nil
	}
	store, ok := s.store.(port.FeatureSettingsStore)
	if !ok {
		return nil
	}
	scope := port.FeatureScope{Zone: zone.Secure, Workspace: wsID}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	if s.externalClosed || len(s.packages) == 0 {
		return nil
	}
	state, err := store.ReadFeatures(ctx, scope)
	if err != nil {
		return nil
	}
	if err := s.projectPackages(ctx, scope, &state); err != nil {
		return nil
	}
	resources := s.capabilityResources(CapabilityCatalog{WorkspaceID: wsID, Zone: string(zone.Secure)})
	var out []app.PluginGuideDescriptor
	s.capabilities.WithRegistrations(c.Workspace, func(ds []c.Descriptor, epochs map[string]uint64) {
		v := s.featureView(scope, c.Workspace, true, ds, epochs, state, resources)
		result := app.ResolveCapabilities(v.snap, nil)
		for id, basePkg := range s.packages {
			if basePkg.external == nil || epochs[id] != basePkg.generation {
				continue
			}
			if !s.matchesPackageScope(scope, basePkg) {
				continue
			}
			approval := s.featureApprovals[approvalKey{scope, id}]
			if approval.registration != basePkg.generation {
				continue
			}
			if !v.snap.Current[id].Enabled || !result.Next[id].Enabled {
				continue
			}
			valid := !slices.ContainsFunc(result.Issues, func(issue c.Issue) bool {
				return !issue.Warning && (issue.Feature == id || issue.Feature == "")
			})
			if !valid {
				continue
			}
			activeVer := state.Features[id].Version
			activePkg := basePkg.releases[activeVer]
			if activePkg.external == nil || activePkg.external.guide == nil {
				continue
			}
			if activePkg.external.verify() != nil {
				continue
			}
			g := activePkg.external.guide
			actionsCopy := make(map[string]pluginmanifest.GuideActionSpec, len(g.Actions))
			for k, spec := range g.Actions {
				actionsCopy[k] = spec
			}
			var tutorialsCopy []pluginmanifest.GuideTutorial
			if len(g.Tutorials) > 0 {
				tutorialsCopy = make([]pluginmanifest.GuideTutorial, len(g.Tutorials))
				copy(tutorialsCopy, g.Tutorials)
			}
			out = append(out, app.PluginGuideDescriptor{
				ContractVersion: g.ContractVersion,
				PluginID:        g.PluginID,
				PluginVersion:   g.PluginVersion,
				WorkspaceID:     wsID,
				Route:           activePkg.info.Route,
				Actions:         actionsCopy,
				Tutorials:       tutorialsCopy,
			})
		}
	})
	slices.SortFunc(out, func(a, b app.PluginGuideDescriptor) int {
		return strings.Compare(a.PluginID, b.PluginID)
	})
	return out
}
