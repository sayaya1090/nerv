//go:build service_integration

package web

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

type testServiceConnector struct {
	approved, outbound, fail bool
	calls                    int
	after                    func()
}

func (c *testServiceConnector) Supports(string, int, string) bool { return true }
func (c *testServiceConnector) AllowsPublicPush() bool            { return c.outbound }
func (c *testServiceConnector) Authorize(_ context.Context, in ServiceCall) (string, bool) {
	if in.Operation == "issue.comment" && !c.approved {
		return "dec-fixture", false
	}
	return "", in.Workspace == "one" && in.Repository == "repo" && in.Number == 7
}
func (c *testServiceConnector) Execute(_ context.Context, in ServiceCall) (ServiceResult, error) {
	c.calls++
	if c.after != nil {
		c.after()
	}
	if c.fail {
		return ServiceResult{}, errors.New("SECRET-fixture")
	}
	return ServiceResult{Number: in.Number, State: "open"}, nil
}

func TestServiceAbsent(t *testing.T)    { exerciseServices(t, false) }
func TestServiceInstalled(t *testing.T) { exerciseServices(t, true) }
func exerciseServices(t *testing.T, installed bool) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	start := func() *Server {
		reg, e := features.Builtins()
		if e != nil {
			t.Fatal(e)
		}
		svc := app.NewService(st, nil).WithRepos(map[string]string{"repo": "fixture"})
		svc.WithCapabilities(reg)
		svc.WithWorkspaces(map[string]workspace.Workspace{"one": {ID: "one", Repositories: []string{"repo"}}, "two": {ID: "two", Repositories: []string{"repo"}}})
		server, e := NewServer(svc, st, Config{Capabilities: reg, SessionToken: "mgr"})
		if e != nil {
			t.Fatal(e)
		}
		return server
	}
	s := start()
	defer func() { s.Close() }()
	call, manage := pluginTestClient(t, &s)
	const consumer = "ext-consumer"
	const path = "/api/packages/ext-consumer/"
	const read = path + "read"
	const cmd = path + "command"
	const query = `{"repository":"repo","interface":"SourceControl","operation":"pr.read","number":7}`
	const comment = `{"repository":"repo","interface":"SourceControl","operation":"issue.comment","number":7,"comment":"approved text"}`
	const writer = "/api/packages/ext-writer/command"
	common := func(phase string) {
		for _, ws := range []string{"one", "two"} {
			call(ws, "/api/cases", "", 200)
			call(ws, "/api/menus", "", 200)
			catalog := call(ws, "/api/capabilities", "", 200).Body.String()
			if phase == "never-installed" || phase == "removed" || phase == "restarted" {
				if strings.Contains(catalog, consumer) {
					t.Fatalf("%s: stale capability in %s", phase, ws)
				}
				call(ws, read, "", 403)
				call(ws, cmd, query, 403)
				call(ws, cmd, `{"repository":"repo","topic":"pr.changed","event_id":"after"}`, 403)
			}
		}
		t.Log("PASS common", phase)
	}
	common("never-installed")
	if !installed {
		return
	}
	root := os.Getenv("SERVICE_RELEASES")
	if root == "" {
		t.Fatal("missing releases")
	}
	pub, priv, _ := ed25519.GenerateKey(nil)
	grants := map[string]ServiceGrant{}
	broker := &testServiceConnector{}
	configure := func() {
		t.Helper()
		if e := s.ConfigureServices("one", "repo", grants); e != nil {
			t.Fatal(e)
		}
	}
	loadRelease := func(dir string) string {
		t.Helper()
		file := func(name string) []byte {
			data, e := os.ReadFile(filepath.Join(root, dir, "dist", name))
			if e != nil {
				t.Fatal(e)
			}
			return data
		}
		raw, artifact := file("manifest.json"), file("artifact.bin")
		m, e := pluginmanifest.Parse(raw)
		if e != nil {
			t.Fatal(e)
		}
		pin := pluginmanifest.Pin{ID: m.ID, Source: m.Source, KeyID: m.KeyID, PublicKey: pub}
		if e = s.LoadExternal(t.Context(), pin, m.Version, raw, make([]byte, 64), artifact); e != pluginmanifest.ErrSignature {
			t.Fatalf("wrong signature %v", e)
		}
		if e = s.LoadExternal(t.Context(), pin, m.Version, raw, ed25519.Sign(priv, raw), artifact); e != nil {
			t.Fatal(e)
		}
		grants[m.ID] = ServiceGrant{ManifestSHA256: fmt.Sprintf("%x", sha256.Sum256(raw)), Operations: []string{"SourceControl/pr.read", "SourceControl/issue.comment"}, Connector: broker, Publish: []string{"pr.changed"}, Subscribe: []string{"pr.changed"}}
		t.Logf("PASS signature %s@%s %x", m.ID, m.Version, sha256.Sum256(artifact))
		return m.ID
	}
	add := func(dir string) {
		t.Helper()
		id := loadRelease(dir)
		configure()
		manage(id, "", "allow")
		manage(id, "one", "install")
		call("one", "/api/packages/"+id+"/read", "", 403)
		manage(id, "one", "enable")
	}
	expectDenied := func(path, body string) {
		t.Helper()
		var e struct {
			Code   string `json:"reason_code"`
			Schema int    `json:"schema_version"`
		}
		if err := json.Unmarshal(call("one", path, body, 403).Body.Bytes(), &e); err != nil || e.Code != "denied" || e.Schema != 1 {
			t.Fatalf("missing explicit denial: %+v %v", e, err)
		}
	}
	check := func(want string) {
		t.Helper()
		var state managementResult
		if err := json.Unmarshal(call("one", managementPath, "", 200).Body.Bytes(), &state); err != nil {
			t.Fatal(err)
		}
		for _, p := range state.Packages {
			if p.ID != consumer {
				continue
			}
			if !p.Installed || len(p.ServiceMaps) != 1 {
				t.Fatal("missing installed map", p)
			}
			info := p.ServiceMaps[0].State
			if want == "missing" || want == "ambiguous" || want == "denied" {
				if p.Active || info.Reason != want || info.Message == "" || p.ServiceMaps[0].Schema != 1 {
					t.Fatalf("%s: %+v", want, p)
				}
				expectDenied(read, "")
				expectDenied(cmd, query)
				if want == "ambiguous" {
					alts := info.Bindings[0].Alternatives
					if len(alts) != 2 || info.Bindings[0].Message == "" {
						t.Fatal(info)
					}
					for _, a := range alts {
						if a.ID == "" || a.Display == "" || a.Version == "" || a.Major != 1 || !a.Approved {
							t.Fatal(a)
						}
					}
				}
			} else {
				if !p.Active || info.Bindings[0].Provider != want || info.Bindings[1].Reason != "missing" {
					t.Fatalf("%s: %+v", want, p)
				}
				if !strings.Contains(call("one", cmd, query, 200).Body.String(), `"open"`) {
					t.Fatal("missing connector result")
				}
			}
			t.Log("PASS binding", want)
			return
		}
		t.Fatal("consumer absent")
	}
	add(consumer)
	check("missing")
	add("ext-direct")
	check("ext-direct")
	frames := make(chan any, 1)
	s.stream.feeds[zone.Secure] = &zoneFeed{listeners: map[chan any]struct{}{frames: {}}}
	if err := s.ConfigureServices("one", "repo", nil); err != nil {
		t.Fatal(err)
	}
	delete(s.stream.feeds, zone.Secure)
	select {
	case frame := <-frames:
		hint, ok := frame.(CapabilityUpdated)
		if !ok || hint.Type != "capability.updated" || hint.WorkspaceID != "one" || hint.Zone != "secure" {
			t.Fatal(frame)
		}
	default:
		t.Fatal("missing revocation signal")
	}
	check("denied")
	t.Log("PASS capability.updated and explicit read/command denial")
	g := grants["ext-direct"]
	disconnected := g
	disconnected.Connector = nil
	grants["ext-direct"] = disconnected
	configure()
	check("denied")
	grants["ext-direct"] = g
	configure()
	check("ext-direct")
	call("two", cmd, query, 403)
	manage(consumer, "two", "install")
	manage(consumer, "two", "enable")
	call("two", cmd, query, 403)
	call("one", cmd, strings.Replace(query, "repo\"", "else\"", 1), 403)
	call("one", cmd, comment, 403)
	call("one", cmd, strings.Replace(query, "{", `{"number":42,`, 1), 400)
	call("one", cmd, strings.Replace(query, "{", `{"token":"SECRET",`, 1), 400)
	t.Log("PASS workspace isolation, disconnect, revocation, invalid requests")
	beforeOptional := broker.calls
	optional := call("one", cmd, `{"repository":"repo","interface":"Notification","operation":"delivery.read","number":7}`, 409)
	if !strings.Contains(optional.Body.String(), `"reason_code":"missing"`) || broker.calls != beforeOptional {
		t.Fatal(optional.Body.String())
	}
	check("ext-direct")
	t.Log("PASS optional missing, required provider retained")
	common("installed")
	add("1.0.0")
	check("ambiguous")
	selectProvider := func(id string) {
		g := grants[consumer]
		g.Select = map[string]string{"SourceControl": id}
		grants[consumer] = g
		configure()
	}
	selectProvider("ext-sdk")
	check("ext-sdk")
	add("ext-writer")
	count := broker.calls
	call("one", writer, comment, 403)
	broker.outbound = true
	var decision struct {
		Code   string `json:"reason_code"`
		ID     string `json:"decision_id"`
		Schema int    `json:"schema_version"`
	}
	if err := json.Unmarshal(call("one", writer, comment, 403).Body.Bytes(), &decision); err != nil || decision.Code != "approval_required" || decision.ID != "dec-fixture" || decision.Schema != 1 || broker.calls != count {
		t.Fatal("unapproved write")
	}
	broker.approved = true
	call("one", writer, comment, 200)
	if broker.calls != count+1 {
		t.Fatal("expected one approved call")
	}
	t.Log("PASS denied, approval_required, single approved write")
	broker.fail = true
	if strings.Contains(call("one", cmd, query, 503).Body.String(), "SECRET") {
		t.Fatal("secret leak")
	}
	t.Log("PASS upstream error redacted")
	common("failure")
	broker.fail = false
	broker.after = func() { selectProvider("ext-direct") }
	expectDenied(cmd, query)
	t.Log("PASS stale response denied after rebind")
	broker.after = nil
	check("ext-direct")
	selectProvider("ext-sdk")
	previous := grants["ext-sdk"]
	loadRelease("1.1.0")
	manage("ext-sdk", "one", "update")
	check("ext-direct")
	configure()
	manage("ext-sdk", "one", "enable")
	check("ext-sdk")
	manage("ext-sdk", "one", "rollback")
	grants["ext-sdk"] = previous
	configure()
	manage("ext-sdk", "one", "enable")
	check("ext-sdk")
	add("ext-reject")
	publish := func(key string, delivered, failed int, duplicate bool) {
		t.Helper()
		raw := call("one", cmd, fmt.Sprintf(`{"repository":"repo","topic":"pr.changed","event_id":%q}`, key), 200).Body.Bytes()
		var resp struct {
			Delivered, Failed int
			Duplicate         bool
		}
		if json.Unmarshal(raw, &resp) != nil || resp.Delivered != delivered || resp.Failed != failed || resp.Duplicate != duplicate {
			t.Fatal(string(raw))
		}
		t.Logf("PASS event %s", raw)
	}
	publish("a", 2, 1, false)
	publish("a", 0, 0, true)
	listener := grants["ext-direct"]
	muted := listener
	muted.Subscribe = nil
	grants["ext-direct"] = muted
	configure()
	publish("muted", 1, 1, false)
	grants["ext-direct"] = listener
	configure()
	publish("restored", 2, 1, false)
	t.Log("PASS subscription revoked and restored without uninstall")
	sdk := s.packages["ext-sdk"].releases["1.0.0"].external
	saved := sdk.wasm
	sdk.wasm = nil
	expectDenied(cmd, `{"repository":"repo","topic":"pr.changed","event_id":"required-crash"}`)
	sdk.wasm = saved
	call("one", "/api/packages/ext-sdk/read", "", 403)
	var blocked managementResult
	if err := json.Unmarshal(call("one", managementPath, "", 200).Body.Bytes(), &blocked); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range blocked.Packages {
		if item.ID != consumer {
			continue
		}
		if len(item.ServiceMaps) != 1 {
			t.Fatal(item.ServiceMaps)
		}
		st := item.ServiceMaps[0].State
		if len(st.Bindings) == 0 || item.Active || st.Reason != "ambiguous" || len(st.Bindings[0].Alternatives) != 3 {
			t.Fatal(st)
		}
		approved := 0
		for _, alt := range st.Bindings[0].Alternatives {
			if alt.Approved {
				approved++
			}
			if alt.ID == "ext-sdk" && alt.Reason == "denied" {
				found = true
			}
		}
		if approved != 2 {
			t.Fatal(st)
		}
	}
	if !found {
		t.Fatal("missing denied provider")
	}
	expectDenied(cmd, query)
	manage("ext-sdk", "one", "enable")
	check("ext-sdk")
	publish("required-crash", 0, 0, true)
	t.Log("PASS required listener revoked, stale publication denied, two alternatives blocked, approval restored, duplicate suppressed")
	// A guest crash revokes its approval and changes the catalog revision.
	// The later SDK listener must still receive this event exactly once.
	listenerModule := s.packages["ext-reject"].releases["1.0.0"].external
	original := listenerModule.wasm
	listenerModule.wasm = nil
	publish("crash", 2, 1, false)
	listenerModule.wasm = original
	publish("crash", 0, 0, true)
	call("one", "/api/packages/ext-reject/read", "", 403)
	t.Log("PASS subscriber crash isolated, later listener delivered, duplicate suppressed")
	manage("ext-reject", "one", "enable")
	manage("ext-reject", "one", "disable")
	publish("b", 2, 0, false)
	manage("ext-direct", "one", "disable")
	publish("c", 1, 0, false)
	common("disabled")
	call("one", "/api/packages/ext-sdk/read", "", 200)
	manage("ext-sdk", "one", "remove")
	check("denied")
	manage("ext-direct", "one", "enable")
	check("ext-direct")
	manage("ext-direct", "one", "remove")
	manage("ext-reject", "one", "remove")
	check("missing")
	manage(consumer, "two", "remove")
	for _, id := range []string{consumer, "ext-writer"} {
		manage(id, "one", "remove")
	}
	for _, id := range []string{"ext-direct", "ext-reject", "ext-sdk", consumer, "ext-writer"} {
		s.UnloadExternal(id, "1.0.0")
	}
	s.UnloadExternal("ext-sdk", "1.1.0")
	call("one", cmd, query, 403)
	common("removed")
	s.Close()
	s = start()
	common("restarted")
	call("one", cmd, query, 403)
	if strings.Contains(call("one", managementPath, "", 200).Body.String(), consumer) {
		t.Fatal("stale registration")
	}
}
