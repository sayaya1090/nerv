package delegate

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestManagedCodexLifecycle(t *testing.T) {
	ctx := t.Context()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := port.ManagedBinding{Workspace: "w", Seat: "s", Profile: "p", Model: "fixture"}
	ep := zone.EndpointProfile{Name: "p", AuthMode: zone.AuthModeManagedCodex, Zone: zone.Open, Harnesses: []string{"codex"}, AllowedDomains: []string{"chatgpt.com"}, FallbackModel: b.Model}
	m := NewManagedCodex(root).(*managedCodex)
	var buf bytes.Buffer
	account := ""
	model := "fixture"
	isolated := true
	m.start = func(_ context.Context, dir string) (*nativeRPC, func(), error) {
		if !strings.HasPrefix(dir, root+"/open-codex-private/") {
			t.Fatal(dir)
		}
		frames := make(chan rpcMessage, 10)
		script := []string{
			`{"id":1,"result":{"type":"chatgptDeviceCode","verificationUrl":"https://auth.openai.com/codex/device","userCode":"ABCD-1234","loginId":"one"}}`,
			`{"method":"account/login/completed","params":{"loginId":"one","success":true}}`,
		}
		if account != "" {
			script = []string{`{"id":1,"result":{"account":` + account + `}}`, `{"id":2,"result":{"data":[{"model":"` + model + `"}]}}`,
				`{"id":3,"result":{"isolatedDynamicTools":true,"model":"fixture","modelProvider":"openai","sandbox":{"type":"readOnly","networkAccess":false},"thread":{"id":"t"}}}`,
				`{"id":4,"result":{"turn":{"id":"z"}}}`,
				`{"method":"item/completed","params":{"threadId":"t","turnId":"z","item":{"type":"agentMessage","text":"report eyJtest.ABC.signature"}}}`,
				`{"method":"turn/completed","params":{"threadId":"t","turn":{"id":"z","status":"completed"}}}`}
			if !isolated {
				script[2] = strings.Replace(script[2], "true", "false", 1)
			}
		}
		for _, line := range script {
			var msg rpcMessage
			if json.Unmarshal([]byte(line), &msg) != nil {
				t.Fatal(line)
			}
			frames <- msg
		}
		close(frames)
		return &nativeRPC{input: json.NewEncoder(&buf), frames: frames}, func() {}, nil
	}
	run := func() (port.RunOutput, error) { return m.Research(ctx, b, ep, "research", func() error { return nil }) }
	if _, err := run(); err != errLoginMissing {
		t.Fatal(err)
	}
	if s, err := m.Control(ctx, b, "login", ep); err != nil || s.Code != "ABCD-1234" {
		t.Fatal(s.Status, err)
	}
	account = `{"type":"chatgpt","email":"fake@example.invalid"}`
	deadline := time.Now().Add(time.Second)
	for {
		s, err := m.Control(ctx, b, "test", ep)
		if err == errManagedPending && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
			continue
		}
		if err != nil || s.Status != "ready" {
			t.Fatal(s, err)
		}
		break
	}
	if _, err := run(); err != errManagedScope {
		t.Fatal(err)
	}
	isolated = false
	if _, err := m.Control(ctx, b, "approve", ep); err != errLoginUnsupported {
		t.Fatal("approval without isolation", err)
	}
	if strings.Contains(buf.String(), "turn/start") {
		t.Fatal("setup started a model turn")
	}
	isolated = true
	if s, err := m.Control(ctx, b, "approve", ep); err != nil || s.Status != "approved" {
		t.Fatal(s, err)
	}
	restart := NewManagedCodex(root).(*managedCodex)
	restart.start = m.start
	m = restart
	out, err := run()
	if err != nil || out.Text != "report [REDACTED]" || !strings.Contains(buf.String(), `"refreshToken":true`) || strings.Contains(buf.String(), "fake@example") {
		t.Fatal(err)
	}
	for _, field := range []*string{&b.Workspace, &b.Seat, &b.Profile, &b.Model} {
		old := *field
		*field = "other"
		if _, err := run(); err == nil {
			t.Fatal("cross binding")
		}
		*field = old
	}
	isolated = false
	if _, err := run(); err != errLoginUnsupported {
		t.Fatal(err)
	}
	isolated = true
	ep.AllowedDomains = append(ep.AllowedDomains, "example.com")
	if _, err := run(); err != errManagedScope {
		t.Fatal(err)
	}
	ep.AllowedDomains = ep.AllowedDomains[:1]
	model = "other"
	if _, err := run(); err != errManagedModel {
		t.Fatal(err)
	}
	account = "null"
	if _, err := run(); err != errLoginExpired {
		t.Fatal(err)
	}
	if _, err := m.Control(ctx, b, "revoke", ep); err != nil {
		t.Fatal(err)
	}
	if _, err := run(); err != errLoginRevoked {
		t.Fatal(err)
	}
}

func TestManagedCodexResearchPolicy(t *testing.T) {
	for _, addr := range []string{"127.0.0.1", "169.254.169.254", "10.0.0.1", "::1", "::ffff:10.0.0.1", "100.64.0.2", "64:ff9b::a00:1", "fc00::1", "2002:7f00:1::"} {
		if publicResearchIP(net.ParseIP(addr)) {
			t.Fatal(addr)
		}
	}
	if !publicResearchIP(net.ParseIP("8.8.8.8")) {
		t.Fatal("public address denied")
	}
	for _, raw := range []string{"http://example.org", "https://example.org:8443", "https://localhost", "https://127.0.0.1", "https://[::1]", "https://192.168.1.1", "https://169.254.169.254", "https://example.org@evil.org", "https://evil.org", "https://chatgpt.com/backend-api"} {
		if _, ok := researchPage(t.Context(), raw, []string{"example.org", "chatgpt.com", "127.0.0.1", "192.168.1.1", "169.254.169.254"}); ok {
			t.Fatal(raw)
		}
	}
	if _, ok := researchTool(t.Context(), "shell", json.RawMessage("{}"), zone.EndpointProfile{}); ok {
		t.Fatal("unrestricted tool")
	}
}

func TestManagedCodexNoSecretPublication(t *testing.T) {
	ctx := port.WithPeerTools(t.Context(), func(context.Context, string, json.RawMessage) (any, error) {
		t.Fatal("sensitive artifact reached publisher")
		return nil, nil
	})
	for _, content := range []string{"sk-0123456789abcdef1234", "Bearer abcdefghijklmn", "eyJtest.ABC.signature"} {
		body, _ := json.Marshal(map[string]string{"name": "research/harness/omc-trends", "content": content})
		if _, ok := researchTool(ctx, "nerv_hub_publish_artifact", body, zone.EndpointProfile{}); ok {
			t.Fatal("secret accepted")
		}
	}
}

func TestManagedCodexRequiresNetworkIsolation(t *testing.T) {
	for _, policy := range []string{`{"type":"readOnly"}`, `{"type":"readOnly","networkAccess":true}`, `{"type":"workspaceWrite","networkAccess":false}`} {
		frames := make(chan rpcMessage, 1)
		frames <- rpcMessage{ID: json.RawMessage("1"), Result: json.RawMessage(`{"thread":{"id":"t"},"model":"fixture","modelProvider":"openai","isolatedDynamicTools":true,"sandbox":` + policy + `}`)}
		close(frames)
		var buf bytes.Buffer
		r := &nativeRPC{input: json.NewEncoder(&buf), frames: frames}
		if _, err := r.startManagedThread(t.Context(), port.ManagedBinding{Model: "fixture"}, zone.EndpointProfile{}, false); err != errLoginUnsupported {
			t.Fatal(policy, err)
		}
	}
}
