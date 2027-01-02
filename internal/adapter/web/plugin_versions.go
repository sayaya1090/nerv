package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/pluginruntime"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"github.com/sayaya1090/nerv/sdk/organalysis"
	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

// The verifier accepts exactly three numeric components without leading zeros.
func newerRelease(a, b string) bool {
	if b == "" {
		return a != ""
	}
	left, right := strings.Split(a, "."), strings.Split(b, ".")
	if len(left) != 3 || len(right) != 3 {
		return false
	}
	for i, x := range left {
		if len(x) != len(right[i]) {
			return len(x) > len(right[i])
		}
		if x != right[i] {
			return x > right[i]
		}
	}
	return false
}

// Keep one registry identity. Dispatch and feature projections select the
// installed release independently in each workspace.
func latestRelease(releases map[string]registeredPackage) registeredPackage {
	var v string
	for version := range releases {
		if newerRelease(version, v) {
			v = version
		}
	}
	p := releases[v]
	p.releases = releases
	return p
}

func (s *Server) UnloadExternal(id, version string) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	p := s.packages[id]
	if p.releases[version].external == nil {
		return
	}
	if len(p.releases) == 1 {
		s.unregisterPackageLocked(id)
		return
	}
	_, entries, err := s.readPolicy(context.Background())
	for k := range s.featureApprovals {
		if k.ID == id && (err != nil || entries[id].Versions[p.location(k.Scope.Workspace)] == version) {
			s.revokePackage(k)
		}
	}
	delete(p.releases, version)
	s.packages[id] = latestRelease(p.releases)
	s.notifyCapabilityUpdated(CapabilityUpdated{"capability.updated", 1, "secure", "", ""})
}

type pluginSnapshot struct {
	Version, Digest, Root string
	// Fingerprints include the namespace, data generation and content.
	Fingerprints map[string]string
}

type permissionDiff struct {
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
}

type PluginPreview struct {
	Services         *pluginmanifest.Services `json:"services,omitempty"`
	Target           string                   `json:"target_version,omitempty"`
	InstalledVersion string                   `json:"installed_version,omitempty"`
	RollbackVersion  string                   `json:"rollback_version,omitempty"`
	Source           string                   `json:"source,omitempty"`
	Signature        string                   `json:"signature_status,omitempty"`
	Digest           string                   `json:"artifact_sha256,omitempty"`
	Requested        []string                 `json:"requested_permissions"`
	Granted          []string                 `json:"granted_permissions"`
	Diff             permissionDiff           `json:"permission_diff"`
	Migration        bool                     `json:"migration_required"`
	Restore          bool                     `json:"restores_snapshot"`
}

func difference(a, b []string) []string {
	out := []string{}
	for _, v := range a {
		if !slices.Contains(b, v) {
			out = append(out, v)
		}
	}
	return out
}

func actorForChange(r *http.Request) string {
	if sess := requestSession(r); sess != nil {
		return sess.grant.actor()
	}
	return "secure-manager"
}

func (s *Server) confirmPlugin(r *http.Request, cmd packageCommand, ws string, res managementResult, hash string, fingerprints map[string]string) string {
	now := time.Now().Unix()
	expiry := strconv.FormatInt(now+300, 10)
	if !cmd.Preview {
		var ok bool
		expiry, _, ok = strings.Cut(cmd.Confirmation, ".")
		until, err := strconv.ParseInt(expiry, 10, 64)
		if !ok || err != nil || until <= now || until > now+300 {
			return ""
		}
	}
	// A successful CAS advances the generation, consuming the confirmation.
	raw, _ := json.Marshal([]any{actorForChange(r), ws, cmd.ID, cmd.Action, res.Revision, res.PluginPreview, res.Impact, hash, fingerprints})
	return expiry + "." + s.moduleSignature(managementPath, string(raw), expiry)
}

func dataLocation(ns port.PackageNamespace, root string) string {
	key := "@" + ns.DataKey()
	if root != "" {
		key += "/" + root
	}
	return key
}

func (s *Server) readPluginData(ctx context.Context, p registeredPackage, key, root string) (map[string]string, error) {
	workspaces := []string{key}
	if key == nodeScope {
		workspaces = nil
		for _, ws := range s.svc.Workspaces() {
			workspaces = append(workspaces, ws.ID)
		}
	}
	out := map[string]string{}
	for _, ws := range workspaces {
		scope := port.FeatureScope{Node: s.settingsNode(), Zone: zone.Secure, Workspace: ws}
		ns := port.PackageNamespace{FeatureScope: scope, Feature: p.descriptor.ID, Provider: p.provider}
		scope.Workspace = dataLocation(ns, root)
		state, err := s.store.(port.FeatureSettingsStore).ReadFeatures(ctx, scope)
		if err != nil {
			return nil, err
		}
		if len(state.PluginData) > 0 {
			var obj map[string]json.RawMessage
			if len(state.PluginData) > 1<<20 || json.Unmarshal(state.PluginData, &obj) != nil || obj == nil {
				return nil, port.ErrSettingsUnavailable
			}
		}
		out[scope.Workspace] = fmt.Sprintf("%d:%x", state.Generation, sha256.Sum256(state.PluginData))
	}
	return out, nil
}

// Copy into fresh, unreachable scopes. The policy CAS publishes the data root
// together with the version or leaves the previous release completely intact.
func (s *Server) clonePluginData(ctx context.Context, oldRoot string, fingerprints map[string]string) (string, error) {
	store := s.store.(port.FeatureSettingsStore)
	root := rand.Text()
	for key, expected := range fingerprints {
		scope := port.FeatureScope{Node: s.settingsNode(), Zone: zone.Secure, Workspace: key}
		old, err := store.ReadFeatures(ctx, scope)
		if err != nil || fmt.Sprintf("%d:%x", old.Generation, sha256.Sum256(old.PluginData)) != expected {
			return "", port.ErrSettingsConflict
		}
		if old.Generation == 0 {
			continue
		}
		if oldRoot != "" {
			key = strings.TrimSuffix(key, "/"+oldRoot)
		}
		old.Scope.Workspace = key + "/" + root
		old.Generation = 1
		if err = store.CommitFeatures(ctx, old); err != nil {
			return "", err
		}
	}
	return root, nil
}

// Use only synthetic input for the isolated health probe. No real workspace,
// credentials, writes or host callbacks are available before activation.
func probeRelease(ctx context.Context, p registeredPackage) bool {
	if p.providesAnalysis() {
		return probeAnalysis(ctx, p)
	}
	return probeRead(ctx, p, nil)
}

func probeRead(ctx context.Context, p registeredPackage, input *organalysis.Request) bool {
	m := p.external.manifest
	request := map[string]any{"contract_version": 1, "id": m.ID, "version": m.Version, "operation": "read", "workspace": map[string]string{"id": "preflight", "name": "Preflight"}, "cases": []any{}, "grants": m.Permissions}
	if p.providesCoupling() {
		request["payload"] = couplingProjection{1, [][]int{}}
	} else if input != nil {
		request["payload"] = input
	}
	if provider := p.external.sourceProvider; provider != "" {
		request["payload"] = sourceConfigurationPayload(provider, []string{})
	}
	raw, _ := json.Marshal(request)
	out, err := pluginruntime.Invoke(ctx, p.external.wasm, raw)
	var reply guestResponse
	if err != nil || json.Unmarshal(out, &reply) != nil || reply.Contract != 1 || reply.RequestID != "" || len(reply.Data) == 0 || len(reply.Writes) != 0 {
		return false
	}
	if input != nil {
		_, err := app.DecodeAnalysis(*input, reply.Data)
		return err == nil
	}
	if p.providesCoupling() {
		_, err = decodeCoupling(reply.Data, nil, couplingProjection{}, nil)
		return err == nil
	}
	return true
}

type pluginAudit struct {
	At                                          time.Time
	Actor, Workspace, Action, From, To, Outcome string
}

func auditChange(r *http.Request, ws string, cmd packageCommand, from, to, outcome string) pluginAudit {
	return pluginAudit{time.Now().UTC(), actorForChange(r), ws, cmd.Action, from, to, outcome}
}

func pluginError(w http.ResponseWriter, status int, reason string) {
	writeNoStoreJSON(w, status, map[string]any{"error": reason, "reason_code": reason, "blocked": true, "valid": false})
}

// Called under settingsMu. Never hold the host lock across guest execution.
func (s *Server) prepareRelease(w http.ResponseWriter, r *http.Request, ws string, cmd packageCommand, p registeredPackage, e *installation, result *managementResult) bool {
	ctx := r.Context()
	key := p.location(ws)
	v := e.Versions[key]
	current := p.releases[v]
	target := p
	prev := e.Previous[key]
	fail := func(status int, reason string) bool {
		log.Printf("plugin %s change %+v", cmd.ID, auditChange(r, ws, cmd, v, target.descriptor.Version, reason))
		pluginError(w, status, reason)
		return false
	}
	if cmd.Action == "rollback" {
		target = p.releases[prev.Version]
		if target.external == nil || target.external.manifestHash != prev.Digest {
			return fail(503, "rollback_failed")
		}
	}
	if cmd.Action == "remove" && current.external != nil {
		target = current
	}
	if cmd.Action != "remove" {
		if err := target.external.verify(); err != nil {
			return fail(422, err.Error())
		}
	}
	requested := target.descriptor.Permissions
	version := target.descriptor.Version
	if cmd.Action == "remove" {
		requested = []string{}
		version = ""
	}
	before := current.descriptor.Permissions
	granted := []string{}
	if s.row(cmd.ID, ws, p, *e).Active {
		granted = before
	}
	result.PluginPreview = &PluginPreview{Services: target.external.manifest.Services, Target: version, InstalledVersion: v, RollbackVersion: prev.Version, Source: p.provider, Signature: "verified", Digest: target.external.manifest.SHA256, Requested: requested, Granted: granted, Diff: permissionDiff{difference(requested, before), difference(before, requested)}, Restore: cmd.Action == "rollback"}
	if cmd.Action != "remove" && e.schema(key) != target.info.DataVersion && (v != "" || e.Digests[key] != "") {
		result.Valid = false
		result.Blocked = true
		result.Migration = true
		result.ReasonCode = "migration_required"
	}
	root := e.DataRoots[key]
	fingerprints, err := s.readPluginData(ctx, p, key, root)
	if err != nil {
		return fail(409, "migration_required")
	}
	if cmd.Action == "rollback" {
		data, err := s.readPluginData(ctx, p, key, prev.Root)
		if err != nil || !maps.Equal(data, prev.Fingerprints) {
			return fail(503, "rollback_failed")
		}
	}
	if result.Blocked {
		if cmd.Preview {
			return true
		}
		return fail(409, result.ReasonCode)
	}
	result.Confirmation = s.confirmPlugin(r, cmd, ws, *result, target.external.manifestHash, fingerprints)
	if cmd.Preview {
		return true
	}
	if result.Confirmation == "" || cmd.Confirmation != result.Confirmation {
		return fail(409, "impact_confirmation_required")
	}
	if cmd.Action == "remove" {
		delete(e.Previous, key)
		return true
	}
	s.settingsMu.Unlock()
	started := time.Now()
	healthy := probeRelease(pluginruntime.WithPreflight(ctx), target)
	log.Printf("WASI preflight action=%s manifest=%s healthy=%t elapsed=%s", cmd.Action, target.external.manifestHash, healthy, time.Since(started))
	s.settingsMu.Lock()
	if !healthy {
		if cmd.Action == "rollback" {
			return fail(503, "rollback_failed")
		}
		return fail(503, "activation_failed")
	}
	state, entries, err := s.readPolicy(ctx)
	if err != nil || !sessionActive(r) || s.management(ws, state, entries).Revision != cmd.Expected || s.packages[cmd.ID].releases[version].external != target.external {
		return fail(409, "revision_conflict")
	}
	impact, err := s.impact(ctx, ws, cmd.ID, p, entries, cmd.Action != "install")
	if err != nil || !slices.EqualFunc(impact, result.Impact, func(a, b packageImpact) bool {
		return a.Workspace == b.Workspace && a.WorkspaceName == b.WorkspaceName && slices.Equal(a.Features, b.Features)
	}) {
		return fail(409, "revision_conflict")
	}
	latest, err := s.readPluginData(ctx, p, key, root)
	if err != nil || !maps.Equal(fingerprints, latest) {
		return fail(409, "revision_conflict")
	}
	if e.DataRoots == nil {
		e.DataRoots = map[string]string{}
	}
	if e.Previous == nil {
		e.Previous = map[string]pluginSnapshot{}
	}
	if e.Schemas == nil {
		e.Schemas = map[string]int{}
	}
	if e.Digests == nil {
		e.Digests = map[string]string{}
	}
	switch cmd.Action {
	case "update":
		next, err := s.clonePluginData(ctx, root, fingerprints)
		if err != nil {
			return fail(409, "migration_required")
		}
		e.Previous[key] = pluginSnapshot{v, e.Digests[key], root, fingerprints}
		e.DataRoots[key] = next
	case "rollback":
		data, err := s.readPluginData(ctx, p, key, prev.Root)
		if err != nil || !maps.Equal(data, prev.Fingerprints) {
			return fail(503, "rollback_failed")
		}
		e.DataRoots[key] = prev.Root
		delete(e.Previous, key)
	}
	e.Schemas[key] = target.info.DataVersion
	e.Versions[key] = version
	e.Digests[key] = target.external.manifestHash
	return true
}

func (e installation) schema(key string) int {
	if v := e.Schemas[key]; v != 0 {
		return v
	}
	return e.DataVersion
}
