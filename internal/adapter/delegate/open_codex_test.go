package delegate

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestCodexOpenSubscriptionBoundary(t *testing.T) {
	ep := zone.EndpointProfile{Name: "research", Zone: zone.Open, AuthMode: zone.AuthModeOpenCodex, Harnesses: []string{"codex"}, AllowedDomains: []string{"chatgpt.com"}}
	if err := checkOpenCodexEndpoint(ep); err != nil {
		t.Fatal(err)
	}
	if zone.ValidateSeatBinding(zone.Secure, ep) == nil {
		t.Fatal("cross-zone subscription")
	}
	if _, err := (&A2ADelegate{}).Consult(t.Context(), port.ConsultRequest{Endpoint: &ep}); err != errLoginUnsupported {
		t.Fatal(err)
	}
	env := BuildSanitizedEnv([]string{"CODEX_HOME=private", "OPENAI_API_KEY=private", "NERV_OPEN_CODEX_BROKER_SOCKET=private", "OPENAI_BASE_URL=private"}, "/isolated", "", zone.Open, ep, "http://127.0.0.1:4000", "", []string{"CODEX", "OPENAI", "NERV"})
	if raw := strings.Join(env, " "); strings.Contains(raw, "private") || !strings.Contains(raw, "HTTPS_PROXY=http://127.0.0.1:4000") {
		t.Fatal("unsafe inheritance or proxy missing")
	}
	ep.AllowedDomains = []string{"notchatgpt.com"}
	if err := checkOpenCodexEndpoint(ep); err == nil || !strings.Contains(err.Error(), "codex_domain_denied") {
		t.Fatal(err)
	}
	ep.AuthMode = zone.AuthModeCodexOAuth
	if zone.ValidateSeatBinding(zone.Open, ep) == nil {
		t.Fatal("host OAuth inherited")
	}
}

func TestCodexOpenSubscriptionRPC(t *testing.T) {
	t.Setenv("NERV_OPEN_CODEX_BROKER_SOCKET", "")
	l := &openCodexLogin{profile: "research", seat: "omc"}
	if _, err := l.grant(t.Context(), false); err != errLoginMissing {
		t.Fatal(err)
	}
	dir, err := privateSocketDir("oc")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(real, "s")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	t.Setenv("NERV_OPEN_CODEX_BROKER_SOCKET", path)
	future := time.Now().Add(time.Hour).Unix()
	grants := []subscriptionGrant{
		{Status: "missing"}, {Status: "expired"}, {Status: "revoked"},
		{"chatgpt", "fake.old.token", "account1", 1},
		{"chatgpt", "sk-not-allowed", "account1", future},
		{"chatgpt", "fake.first.token", "account1", future},
		{"chatgpt", "fake.next.token", "account1", future},
		{"chatgpt", "fake.last.token", "account2", future},
		{Status: "revoked"},
	}
	done := make(chan bool, 1)
	go func() {
		for i, g := range grants {
			c, err := ln.Accept()
			if err != nil {
				done <- false
				return
			}
			var req map[string]any
			valid := json.NewDecoder(c).Decode(&req) == nil && req["profile"] == "research" && req["zone"] == "open" && req["seat_id"] == "omc" && req["refresh"] == (i == 6)
			err = json.NewEncoder(c).Encode(g)
			c.Close()
			if !valid || err != nil {
				done <- false
				return
			}
		}
		done <- true
	}()
	for _, want := range []error{errLoginMissing, errLoginExpired, errLoginRevoked, errLoginExpired, errLoginUnsupported} {
		if _, err := l.grant(t.Context(), false); err != want {
			t.Fatalf("got %v want %v", err, want)
		}
	}
	frames := make(chan rpcMessage, 4)
	frames <- rpcMessage{ID: json.RawMessage("1"), Result: json.RawMessage(`{}`)}
	frames <- rpcMessage{ID: json.RawMessage("2"), Result: json.RawMessage(`{"type":"chatgptAuthTokens"}`)}
	frames <- rpcMessage{Method: "account/chatgptAuthTokens/refresh", ID: json.RawMessage("0"), Params: json.RawMessage(`{"reason":"unauthorized","previousAccountId":"account1"}`)}
	frames <- rpcMessage{ID: json.RawMessage("3"), Result: json.RawMessage(`{"thread":{"id":"thread"}}`)}
	close(frames)
	var buf bytes.Buffer
	r := nativeRPC{login: l, input: json.NewEncoder(&buf), frames: frames}
	id, err := r.codexSession(t.Context(), dir, "", false, nil)
	if err != nil || id != "thread" || !strings.Contains(buf.String(), "fake.next.token") || strings.Index(buf.String(), "account/login/start") < 0 || strings.Index(buf.String(), "account/login/start") > strings.Index(buf.String(), "thread/start") {
		t.Fatal("session handshake failed", err)
	}
	if _, err := r.handleLoginMessage(t.Context(), rpcMessage{Method: "account/login/completed", Params: json.RawMessage(`{"success":false,"error":"sensitive"}`)}); err != errLoginUnsupported {
		t.Fatal("failed login accepted")
	}
	if strings.Contains(zone.RedactSecrets(buf.String(), r.loginSecrets...), "fake.") {
		t.Fatal("unmasked credentials")
	}
	for range 2 {
		if err := r.loginOpen(t.Context()); err != errLoginRevoked {
			t.Fatal("account change or revoked connection accepted")
		}
	}
	if !<-done {
		t.Fatal("invalid broker request")
	}
	if err := os.Chmod(real, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := l.grant(t.Context(), false); err != errLoginUnavailable {
		t.Fatal("non-private socket accepted")
	}
}
