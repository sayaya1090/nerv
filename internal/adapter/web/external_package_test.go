package web

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/adapter/pluginruntime"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"github.com/sayaya1090/nerv/sdk/pluginbundle"
	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == pluginruntime.WorkerArg {
		os.Exit(pluginruntime.Worker())
	}
	os.Exit(m.Run())
}

type pluginFaultStore struct {
	*jsonl.Store
	rejectPolicy  atomic.Bool
	corruptBackup atomic.Bool
}

func (f *pluginFaultStore) CommitFeatures(ctx context.Context, state port.SettingsSnapshot) error {
	if f.rejectPolicy.Load() && state.Scope.Workspace == policyScope {
		return port.ErrSettingsConflict
	}
	return f.Store.CommitFeatures(ctx, state)
}
func (f *pluginFaultStore) ReadFeatures(ctx context.Context, scope port.FeatureScope) (port.SettingsSnapshot, error) {
	state, err := f.Store.ReadFeatures(ctx, scope)
	if f.corruptBackup.Load() && strings.HasPrefix(scope.Workspace, "@package/data/") && strings.Count(scope.Workspace, "/") == 2 {
		state.PluginData = []byte(`{"unexpected":1}`)
	}
	return state, err
}

func TestExternalConfirmation(t *testing.T) {
	s := &Server{bundleKey: "test-only"}
	r := httptest.NewRequest("POST", managementPath, nil)
	cmd := packageCommand{ID: "ext-test", Action: "update", Preview: true}
	res := managementResult{Revision: "v1"}
	sign := func(req *http.Request) string { return s.confirmPlugin(req, cmd, "one", res, "digest", nil) }
	cmd.Confirmation = sign(r)
	cmd.Preview = false
	if sign(r) != cmd.Confirmation {
		t.Fatal("invalid confirmation")
	}
	other := r.WithContext(context.WithValue(r.Context(), identityKey{}, &loginSession{grant: userGrant{Subject: "another"}}))
	if sign(other) == cmd.Confirmation {
		t.Fatal("actor mismatch accepted")
	}
	cmd.Confirmation = "1.expired"
	if sign(r) != "" {
		t.Fatal("expired confirmation accepted")
	}
	if !newerRelease("1.10.0", "1.9.1") || newerRelease("1.9.1", "1.10.0") {
		t.Fatal("numeric semver")
	}
}

func TestExternalPlugin(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("go", append([]string{"run", "./cmd/nerv-plugin"}, args...)...)
		cmd.Dir = "../../.."
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(b))
		}
	}
	project := filepath.Join(dir, "demo")
	run("init", project, "ext-demo")
	file := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(project, path))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	main := strings.Replace(string(file("main.go")), "read, nil", "read, command", 1)
	// Exercise a rejected SDK mount in the same signed browser fixture.
	ui := strings.Replace(string(file("ui.js")), "let active = true;", `if (t("title") === messages.ko.title) throw Error("mount failed");
  let active = true;`, 1)
	if err := os.WriteFile(filepath.Join(project, "ui.js"), []byte(ui), 0600); err != nil {
		t.Fatal(err)
	}
	main = strings.Replace(main, "return host.Workspace(), nil", `
 if host.Workspace().Name=="Crash" {panic("test")}
 if host.Workspace().Name=="Slow" {for{}}
 return host.Workspace(),nil`, 1)
	main += `
func command(h *plugin.Host, body json.RawMessage)(any,error){
 if string(body)=="123" { for{} }
 if os.Getenv("NERV_WEB_TOKEN")!="" {panic("environment exposed")}
 if _,err:=os.ReadFile("/etc/hosts");err==nil{panic("filesystem exposed")}
 return true,h.Put("record",body)
}
`
	if err := os.WriteFile(filepath.Join(project, "main.go"), []byte(main), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := pluginmanifest.Parse(file("manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	m.Extensions = append(m.Extensions, "api.command")
	m.Permissions = append(m.Permissions, "plugin.data.write")
	b, _ := json.Marshal(m)
	if err = os.WriteFile(filepath.Join(project, "manifest.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	run("pack", project)
	t.Setenv("NERV_WEB_TOKEN", "test-only")
	raw, artifact := file("dist/manifest.json"), file("dist/artifact.bin")
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	pin := pluginmanifest.Pin{ID: m.ID, KeyID: m.KeyID, Source: m.Source, PublicKey: pub}
	sig := ed25519.Sign(priv, raw)
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := features.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	svc.WithCapabilities(reg)
	svc.WithWorkspaces(map[string]workspace.Workspace{"one": {ID: "one", Name: "First"}, "two": {ID: "two"}, "crash": {ID: "crash", Name: "Crash"}, "slow": {ID: "slow", Name: "Slow"}})
	faults := &pluginFaultStore{Store: st}
	s, err := NewServer(svc, faults, Config{Capabilities: reg, SessionToken: "mgr"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	load := func() error { return s.LoadExternal(t.Context(), pin, m.Version, raw, sig, artifact) }
	bad := pin
	bad.Source = "other"
	if err = s.LoadExternal(t.Context(), bad, m.Version, raw, sig, artifact); err != pluginmanifest.ErrSource {
		t.Fatal(err)
	}
	broken, err := pluginbundle.Build(m, []byte("\x00asm\x01\x00\x00\x00\xff"), []byte("<!doctype html><!--ext-demo@1.0.0-->"))
	if err != nil {
		t.Fatal(err)
	}
	m.SHA256 = fmt.Sprintf("%x", sha256.Sum256(broken))
	b, _ = json.Marshal(m)
	if err = s.LoadExternal(t.Context(), pin, m.Version, b, ed25519.Sign(priv, b), broken); err != pluginruntime.ErrFailed || len(s.packages) != 0 {
		t.Fatal("partial registration", err)
	}
	if err = load(); err != nil {
		t.Fatal(err)
	}
	call, manage := pluginTestClient(t, &s)
	act := func(ws, action string) { manage(m.ID, ws, action) }
	const prefix = "/api/packages/ext-demo/"
	call("one", prefix+"read", "", 403)
	act("", "allow")
	act("one", "install")
	act("one", "enable")
	call("", prefix+"read", "", 403)
	call("two", prefix+"read", "", 403)
	call("one", prefix+"read?zone=open", "", 403)
	call("one", prefix+"bundle.js", "", 404)
	var cat CapabilityCatalog
	if err = json.Unmarshal(call("one", capabilitiesPath, "", 200).Body.Bytes(), &cat); err != nil {
		t.Fatal(err)
	}
	frame := call("one", prefix+"frame.html?zone=secure&v="+cat.Revision, "", 200)
	if !strings.Contains(frame.Header().Get("Content-Security-Policy"), "sandbox allow-scripts; default-src 'none'") || !bytes.Contains(frame.Body.Bytes(), []byte("nerv:init")) {
		t.Fatal("unsafe frame")
	}
	read := call("one", prefix+"read", "", 200)
	if !strings.Contains(read.Body.String(), "First") {
		t.Fatal(read.Body)
	}
	call("two", prefix+"command", "{}", 403)
	call("one", prefix+"command", `{"text":"saved"}`, 200)
	scope := port.FeatureScope{Node: "local", Zone: zone.Secure, Workspace: "one"}
	ns := port.PackageNamespace{FeatureScope: scope, Feature: m.ID, Provider: m.Source}
	dataScope := scope
	dataScope.Workspace = "@" + ns.DataKey()
	state, err := st.ReadFeatures(t.Context(), dataScope)
	if err != nil || !bytes.Contains(state.PluginData, []byte("saved")) {
		t.Fatal(err)
	}
	act("two", "install")
	act("two", "enable")
	// Revoke two in-flight commands. A third must fail fast, and the
	// cancelled requests must never publish guest output or writes.
	done := make(chan int, 2)
	for range 2 {
		go func() {
			r := httptest.NewRequest("POST", "https://localhost"+prefix+"command?zone=secure&workspace_id=one", strings.NewReader("123"))
			r.Header.Set("Origin", "https://localhost")
			r.Header.Set("X-Nerv-Token", "mgr")
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			done <- w.Code
		}()
	}
	deadline := time.Now().Add(time.Second)
	for {
		s.settingsMu.Lock()
		active := len(s.packages[m.ID].external.calls["one"])
		s.settingsMu.Unlock()
		if active == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("workers not started")
		}
		time.Sleep(time.Millisecond)
	}
	call("one", prefix+"read", "", 429)
	expectRefresh := func(ws string, change func()) {
		t.Helper()
		frames := make(chan any, 1)
		s.stream.feeds[zone.Secure] = &zoneFeed{listeners: map[chan any]struct{}{frames: {}}}
		defer delete(s.stream.feeds, zone.Secure)
		change()
		select {
		case frame := <-frames:
			hint, ok := frame.(CapabilityUpdated)
			if !ok || hint.Type != "capability.updated" || hint.WorkspaceID != ws || hint.Zone != "secure" {
				t.Fatal(frame)
			}
		default:
			t.Fatal("missing capability refresh", ws)
		}
	}
	expectRefresh("one", func() { act("one", "disable") })
	for range 2 {
		select {
		case code := <-done:
			if code != 403 {
				t.Fatalf("revoked call returned %d", code)
			}
		case <-time.After(time.Second):
			t.Fatal("worker still active")
		}
	}
	assertRevoked := func(ws string, absent bool) {
		t.Helper()
		call(ws, prefix+"read", "", 403)
		call(ws, prefix+"command", "{}", 403)
		for _, resource := range []string{"frame.html", "module-session"} {
			call(ws, prefix+resource+"?zone=secure&v="+cat.Revision, "", 403)
		}
		var snapshot CapabilityCatalog
		if err := json.Unmarshal(call(ws, capabilitiesPath, "", 200).Body.Bytes(), &snapshot); err != nil {
			t.Fatal(err)
		}
		for _, f := range snapshot.Features {
			if f.ID == m.ID && (absent || f.EffectiveState == "enabled") {
				t.Fatalf("%s: stale capability %s", ws, f.EffectiveState)
			}
		}
		key := approvalKey{port.FeatureScope{Node: "local", Zone: zone.Secure, Workspace: ws}, m.ID}
		if _, ok := s.featureApprovals[key]; ok {
			t.Fatal("stale approval", ws)
		}
		if _, ok := s.executionGrants.Load(key); ok {
			t.Fatal("stale grant", ws)
		}
	}
	assertRevoked("one", false)
	call("two", prefix+"read", "", 200)
	// Load an independent SDK release into the same host before forcing failures.
	project = filepath.Join(dir, "other")
	run("init", project, "ext-other")
	run("pack", project)
	otherRaw := file("dist/manifest.json")
	other, err := pluginmanifest.Parse(otherRaw)
	if err != nil {
		t.Fatal(err)
	}
	otherPin := pluginmanifest.Pin{ID: other.ID, KeyID: other.KeyID, Source: other.Source, PublicKey: pub}
	if err := s.LoadExternal(t.Context(), otherPin, other.Version, otherRaw, ed25519.Sign(priv, otherRaw), file("dist/artifact.bin")); err != nil {
		t.Fatal(err)
	}
	manage(other.ID, "", "allow")
	manage(other.ID, "two", "install")
	manage(other.ID, "two", "enable")
	for _, ws := range []string{"crash", "slow"} {
		act(ws, "install")
		act(ws, "enable")
		expectRefresh(ws, func() { call(ws, prefix+"read", "", 503) })
		assertRevoked(ws, false)
		call("two", prefix+"read", "", 200)
		call("two", "/api/packages/ext-other/read", "", 200)
	}
	expectRefresh("", func() { act("", "deny") })
	assertRevoked("two", false)
	act("", "allow")
	assertRevoked("two", false)
	act("one", "enable")
	expectRefresh("one", func() { act("one", "remove") })
	assertRevoked("one", false)
	act("one", "install")
	assertRevoked("one", false)
	act("one", "enable")
	expectRefresh("one", func() {
		if !s.UnregisterPackage(m.ID) {
			t.Fatal("unregister")
		}
	})
	assertRevoked("one", true)
	// Match the watcher's revoke-before-replace sequence.
	if err := s.LoadExternal(t.Context(), pin, m.Version, b, ed25519.Sign(priv, b), broken); err != pluginruntime.ErrFailed {
		t.Fatal("expected replacement to fail in the worker", err)
	}
	assertRevoked("one", true)
	call("two", "/api/packages/ext-other/read", "", 200)
	if err = load(); err != nil {
		t.Fatal(err)
	}
	assertRevoked("one", false)
	act("one", "enable")
	call("one", prefix+"read", "", 200)
	// Prepare independent signed releases with a real SDK backend. An
	// unpublished or failed update must never disturb the installed version.
	publish := func(version string, schema int, crash bool) func() error {
		t.Helper()
		project = filepath.Join(dir, "release-"+version)
		run("init", project, m.ID)
		code := main
		if crash {
			code = strings.Replace(code, "Crash", "Preflight", 1)
		}
		next := m
		next.Version = version
		next.Permissions = append([]string{"case.read"}, m.Permissions...)
		next.DataVersion = schema
		desc, _ := json.Marshal(next)
		for name, data := range map[string][]byte{"manifest.json": desc, "main.go": []byte(code)} {
			if err := os.WriteFile(filepath.Join(project, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		run("pack", project)
		raw, artifact := file("dist/manifest.json"), file("dist/artifact.bin")
		signature := ed25519.Sign(priv, raw)
		return func() error { return s.LoadExternal(t.Context(), pin, version, raw, signature, artifact) }
	}
	change := func(action string) (managementResult, string) {
		t.Helper()
		var state managementResult
		if err := json.Unmarshal(call("one", managementPath, "", 200).Body.Bytes(), &state); err != nil {
			t.Fatal(err)
		}
		payload := map[string]any{"expected_revision": state.Revision, "id": m.ID, "action": action, "preview": true}
		b, _ := json.Marshal(payload)
		raw := call("one", managementPath, string(b), 200).Body.Bytes()
		var preview managementResult
		if err := json.Unmarshal(raw, &preview); err != nil {
			t.Fatal(err)
		}
		// A missing boolean decodes to false in Go. Check the actual wire fields.
		var flags struct {
			Valid   *bool `json:"valid"`
			Blocked *bool `json:"blocked"`
		}
		if err := json.Unmarshal(raw, &flags); err != nil || flags.Valid == nil || flags.Blocked == nil || *flags.Valid == *flags.Blocked {
			t.Fatalf("%s preview must explicitly report valid and blocked", action)
		}
		payload["preview"] = false
		payload["confirmation"] = preview.Confirmation
		b, _ = json.Marshal(payload)
		return preview, string(b)
	}
	if err := publish("1.1.0", 2, false)(); err != nil {
		t.Fatal(err)
	}
	blocked, body := change("update")
	if !blocked.Blocked || !blocked.Migration || blocked.Valid || blocked.ReasonCode != "migration_required" {
		t.Fatal(blocked)
	}
	call("one", managementPath, body, 409)
	call("one", prefix+"read", "", 200)
	s.UnloadExternal(m.ID, "1.1.0")
	if err := publish("1.2.0", 1, true)(); err != nil {
		t.Fatal(err)
	}
	_, body = change("update")
	if !strings.Contains(call("one", managementPath, body, 503).Body.String(), "activation_failed") {
		t.Fatal("bad probe accepted")
	}
	call("one", prefix+"read", "", 200)
	s.UnloadExternal(m.ID, "1.2.0")
	reload := publish("1.10.0", 1, false)
	if err := reload(); err != nil {
		t.Fatal(err)
	}
	act("two", "enable")
	// Even a registered candidate must pass verification immediately before install.
	candidate := s.packages[m.ID].external
	candidate.signature[0] ^= 1
	var catalog managementResult
	if err := json.Unmarshal(call("one", managementPath, "", 200).Body.Bytes(), &catalog); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]any{"id": m.ID, "expected_revision": catalog.Revision, "action": "update", "preview": true})
	if !strings.Contains(call("one", managementPath, string(payload), 422).Body.String(), "signature_invalid") {
		t.Fatal("invalid signature accepted")
	}
	candidate.signature[0] ^= 1
	preview, body := change("update")
	if preview.Target != "1.10.0" || len(preview.Diff.Added) != 1 || preview.Diff.Added[0] != "case.read" || preview.Confirmation == "" {
		t.Fatal(preview)
	}
	call("one", prefix+"command", `{"before":"snapshot"}`, 200)
	call("one", managementPath, body, 409)
	_, body = change("update")
	faults.rejectPolicy.Store(true)
	conflict := call("one", managementPath, body, 409)
	faults.rejectPolicy.Store(false)
	var reason struct {
		Code   string `json:"code"`
		Reason string `json:"reason_code"`
	}
	if err := json.Unmarshal(conflict.Body.Bytes(), &reason); err != nil || reason.Code != "revision_conflict" || reason.Reason != reason.Code {
		t.Fatalf("policy conflict response: %s", conflict.Body)
	}
	call("one", prefix+"read", "", 200)
	_, body = change("update")
	call("one", managementPath, body, 200)
	call("one", managementPath, body, 409)
	call("one", prefix+"read", "", 403)
	call("two", prefix+"read", "", 200)
	act("one", "enable")
	call("one", prefix+"command", `{"after":"snapshot"}`, 200)
	checkData := func(version, contains string) {
		t.Helper()
		_, entries, err := s.readPolicy(t.Context())
		e := entries[m.ID]
		if err != nil || e.Versions["one"] != version || e.Versions["two"] != "1.0.0" {
			t.Fatal(err, e.Versions)
		}
		dataScope.Workspace = dataLocation(ns, e.DataRoots["one"])
		state, err := st.ReadFeatures(t.Context(), dataScope)
		if err != nil || !bytes.Contains(state.PluginData, []byte(contains)) {
			t.Fatal(err, string(state.PluginData))
		}
		log, _ := json.Marshal(e.Audit)
		if len(e.Audit) == 0 || bytes.Contains(log, []byte("mgr")) || bytes.Contains(log, []byte("snapshot")) {
			t.Fatal("unsafe audit")
		}
	}
	checkData("1.10.0", "after")
	// Recreate the host, register in reverse order, and require fresh approval.
	s.Close()
	reg, err = features.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	svc.WithCapabilities(reg)
	s, err = NewServer(svc, faults, Config{Capabilities: reg, SessionToken: "mgr"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := reload(); err != nil {
		t.Fatal(err)
	}
	if err := load(); err != nil {
		t.Fatal(err)
	}
	call("one", prefix+"read", "", 403)
	checkData("1.10.0", "after")
	act("one", "enable")
	preview, body = change("rollback")
	if !preview.Restore || preview.Target != "1.0.0" || len(preview.Diff.Removed) != 1 {
		t.Fatal(preview)
	}
	faults.corruptBackup.Store(true)
	if !strings.Contains(call("one", managementPath, body, 503).Body.String(), "rollback_failed") {
		t.Fatal("corrupt rollback")
	}
	faults.corruptBackup.Store(false)
	checkData("1.10.0", "after")
	s.UnloadExternal(m.ID, "1.0.0")
	call("one", managementPath, body, 409)
	checkData("1.10.0", "after")
	if err := load(); err != nil {
		t.Fatal(err)
	}
	act("one", "rollback")
	checkData("1.0.0", "before")
	call("one", prefix+"read", "", 403)
	act("one", "enable")
	call("one", prefix+"read", "", 200)
	s.UnloadExternal(m.ID, "1.10.0")
	act("one", "remove")
	call("one", prefix+"read", "", 403)
	act("one", "install")
	call("one", prefix+"read", "", 403)
	act("one", "enable")
	checkData("1.0.0", "before")
	t.Log("PASS migration and startup failure preservation, preview invalidation, two versions, restart, rollback, reinstall and audit")
	if os.Getenv("NERV_PLUGIN_BROWSER") == "1" {
		if err := reload(); err != nil {
			t.Fatal(err)
		}
		server := httptest.NewServer(s)
		defer server.Close()
		cmd := exec.Command("node", "../../../clients/web/ui/test/plugin-runtime.cjs", server.URL)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		} else {
			t.Log(string(out))
		}
	}

}

// Follow the server pointer across the restart exercised by TestExternalPlugin.
func pluginTestClient(t *testing.T, server **Server) (func(string, string, string, int) *httptest.ResponseRecorder, func(string, string, string)) {
	call := func(ws, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		if !strings.Contains(path, "?") {
			path += "?zone=secure"
		}
		if ws != "" {
			path += "&workspace_id=" + ws
		}
		r := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		r.Header.Set("Origin", "https://localhost")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Nerv-Token", "mgr")
		r.Header.Set("Sec-Fetch-Dest", "iframe")
		w := httptest.NewRecorder()
		started := time.Now()
		(*server).ServeHTTP(w, r)
		if w.Code != status {
			// Management requests and previews can contain confirmation values.
			var request struct{ Action string }
			var response struct{ Error string }
			_ = json.Unmarshal([]byte(body), &request)
			_ = json.Unmarshal(w.Body.Bytes(), &response)
			t.Fatalf("%s %s %s action=%q elapsed=%s: got %d want %d error=%q", ws, method, path, request.Action, time.Since(started), w.Code, status, response.Error)
		}
		return w
	}
	manage := func(id, ws, action string) {
		t.Helper()
		var state managementResult
		if err := json.Unmarshal(call(ws, managementPath, "", 200).Body.Bytes(), &state); err != nil {
			t.Fatal(err)
		}
		change := map[string]any{"id": id, "expected_revision": state.Revision, "action": action}
		if action == "install" || action == "update" || action == "remove" || action == "rollback" {
			direct, _ := json.Marshal(change)
			call(ws, managementPath, string(direct), 409)
			change["preview"] = true
			preview, _ := json.Marshal(change)
			var response managementResult
			if err := json.Unmarshal(call(ws, managementPath, string(preview), 200).Body.Bytes(), &response); err != nil || response.Confirmation == "" {
				t.Fatal("missing installation confirmation", err)
			}
			change["preview"] = false
			change["confirmation"] = response.Confirmation
		}
		cmd, _ := json.Marshal(change)
		call(ws, managementPath, string(cmd), 200)
	}
	return call, manage
}
