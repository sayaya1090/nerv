package web

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	s, err := NewServer(svc, st, Config{Capabilities: reg, SessionToken: "mgr"})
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
		s.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s %s: got %d want %d %s", ws, path, body, w.Code, status, w.Body)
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
		if action == "install" || action == "remove" {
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
	blocked := func(ws string, absent bool) {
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
	blocked("one", false)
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
		blocked(ws, false)
		call("two", prefix+"read", "", 200)
		call("two", "/api/packages/ext-other/read", "", 200)
	}
	expectRefresh("", func() { act("", "deny") })
	blocked("two", false)
	act("", "allow")
	blocked("two", false)
	act("one", "enable")
	expectRefresh("one", func() { act("one", "remove") })
	blocked("one", false)
	act("one", "install")
	blocked("one", false)
	act("one", "enable")
	expectRefresh("one", func() {
		if !s.UnregisterPackage(m.ID) {
			t.Fatal("unregister")
		}
	})
	blocked("one", true)
	// Match the watcher's revoke-before-replace sequence.
	if err := s.LoadExternal(t.Context(), pin, m.Version, b, ed25519.Sign(priv, b), broken); err != pluginruntime.ErrFailed {
		t.Fatal("expected replacement to fail in the worker", err)
	}
	blocked("one", true)
	call("two", "/api/packages/ext-other/read", "", 200)
	if err = load(); err != nil {
		t.Fatal(err)
	}
	blocked("one", false)
	act("one", "enable")
	call("one", prefix+"read", "", 200)
	if os.Getenv("NERV_PLUGIN_BROWSER") == "1" {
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
