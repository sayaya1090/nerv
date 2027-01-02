package pluginmanifest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
)

func example(t *testing.T, suffix string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../docs/onboarding/examples/ext-audit." + suffix)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestManifest(t *testing.T) {
	raw := example(t, "json")
	m, err := Parse(raw)
	if err != nil || m.ID != "ext-audit" || m.SDK != SDKVersion || m.Installation != "workspace" {
		t.Fatal(m, err)
	}
	m.Installation = "node"
	m.Extensions = []string{"api.read", "api.command"}
	m.Permissions = []string{"workspace.read", "plugin.data.write"}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(b); err != nil {
		t.Fatal(err)
	}
}

func TestRejectManifest(t *testing.T) {
	raw := example(t, "json")
	for _, tc := range []struct {
		key   string
		value any
		want  error
	}{
		{"contract_version", 2, ErrVersion}, {"sdk_version", "1.1.0", ErrVersion}, {"sdk_version", "2.0.0", ErrVersion},
		{"version", "01.0.0", ErrVersion}, {"version", "latest", ErrVersion},
		{"kind", "builtin", ErrInvalid}, {"id", "repo", ErrInvalid}, {"id", "ext-../repo", ErrInvalid},
		{"id", "ext-" + strings.Repeat("a", 60), ErrInvalid}, {"source", "https://example.org", ErrInvalid},
		{"key_id", "", ErrInvalid}, {"artifact_sha256", strings.Repeat("A", 64), ErrInvalid},
		{"installation", "open", ErrInvalid}, {"execution", "node", ErrInvalid}, {"runtime", "go", ErrInvalid},
		{"callback", "activate", ErrInvalid}, {"bundle_path", "/a.js", ErrInvalid}, {"signature_status", "verified", ErrInvalid},
		{"data_version", 0, ErrInvalid}, {"data_version", 1.5, ErrInvalid}, {"permissions", nil, ErrInvalid},
		{"permissions", []string{"workspace.read", "*"}, ErrInvalid},
		{"permissions", []string{"workspace.read", "secret.read"}, ErrInvalid},
		{"permissions", []string{"workspace.read", "workspace.read"}, ErrInvalid},
		{"permissions", []string{"workspace.read", "plugin.data.write"}, ErrInvalid},
		{"extensions", []string{"api.read", "api.command"}, ErrInvalid},
		{"extensions", []string{"api.read", "api.read"}, ErrInvalid},
		{"extensions", []string{"api.read", "ui.script"}, ErrInvalid},
		{"extensions", []string{"ui.iframe"}, ErrInvalid},
	} {
		t.Run(tc.key, func(t *testing.T) {
			var fields map[string]any
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			fields[tc.key] = tc.value
			b, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := Parse(b); err != tc.want || got.ID != "" {
				t.Fatalf("got %v %v, want %v", got, err, tc.want)
			}
		})
	}
	for _, bad := range []string{"", "{}", "[]", string(raw) + "{}", string(raw) + "!", string(raw[:len(raw)-2]),
		strings.Replace(string(raw), `"id"`, `"ID"`, 1),
		strings.Replace(string(raw), `"id"`, `"\u0069d":"ext-other","id"`, 1),
		strings.Repeat(" ", MaxManifest) + string(raw), string([]byte{0xff})} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Fatal("accepted malformed manifest")
		}
	}
}

func TestVerify(t *testing.T) {
	raw, data := example(t, "json"), example(t, "fixture")
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(priv, raw)
	pin := Pin{"trusted-registry", "ext-audit", "audit-2026", pub, ""}
	const release = "1.2.0"
	if m, err := Verify(raw, sig, bytes.NewReader(data), pin, release); err != nil || m.ID != pin.ID {
		t.Fatal(m, err)
	}
	for _, tc := range []struct {
		name                string
		manifest, signature []byte
		artifact            io.Reader
		trust               Pin
		requested           string
		want                error
	}{
		{"registry", raw, sig, nil, Pin{"other", pin.ID, pin.KeyID, pub, ""}, release, ErrSource},
		{"identity", raw, sig, nil, Pin{pin.Source, "ext-other", pin.KeyID, pub, ""}, release, ErrSource},
		{"key rotation", raw, sig, nil, Pin{pin.Source, pin.ID, "revoked", pub, ""}, release, ErrSource},
		{"missing key", raw, sig, nil, Pin{pin.Source, pin.ID, pin.KeyID, nil, ""}, release, ErrSource},
		{"unsigned", raw, nil, nil, pin, release, ErrSignature},
		{"modified manifest", append(bytes.Clone(raw), ' '), sig, nil, pin, release, ErrSignature},
		{"unexpected version", raw, sig, nil, pin, "1.3.0", ErrVersion},
		{"modified artifact", raw, sig, bytes.NewReader(data[1:]), pin, release, ErrIntegrity},
		{"missing artifact", raw, sig, nil, pin, release, ErrIntegrity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if m, err := Verify(tc.manifest, tc.signature, tc.artifact, tc.trust, tc.requested); err != tc.want || m.ID != "" {
				t.Fatalf("got %v %v, want %v", m, err, tc.want)
			}
		})
	}
}

func TestArtifactSize(t *testing.T) {
	m, err := Parse(example(t, "json"))
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	pin := Pin{m.Source, m.ID, m.KeyID, pub, ""}
	for _, size := range []int{0, MaxArtifact, MaxArtifact + 1} {
		data := make([]byte, size)
		m.SHA256 = fmt.Sprintf("%x", sha256.Sum256(data))
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		_, err = Verify(raw, ed25519.Sign(priv, raw), bytes.NewReader(data), pin, m.Version)
		if size == MaxArtifact && err != nil || size != MaxArtifact && err != ErrIntegrity {
			t.Fatalf("%d bytes: %v", size, err)
		}
	}
}

func TestCouplingProjectionGrant(t *testing.T) {
	m, err := Parse(example(t, "json"))
	if err != nil {
		t.Fatal(err)
	}
	m.ID = "ext-analysis"
	m.Permissions = []string{"workspace.read", "org.coupling.read"}
	if !validAccess(m) {
		t.Fatal("workspace projection refused")
	}
	for name, change := range map[string]func(*Manifest){

		"node":         func(v *Manifest) { v.Installation = "node" },
		"schema":       func(v *Manifest) { v.DataVersion = 2 },
		"case":         func(v *Manifest) { v.Permissions = append(v.Permissions, "case.read") },
		"write":        func(v *Manifest) { v.Extensions = append(v.Extensions, "api.command") },
		"no workspace": func(v *Manifest) { v.Permissions = v.Permissions[1:] },
	} {
		v := m
		change(&v)
		if validAccess(v) {
			t.Errorf("accepted %s", name)
		}
	}
}

func TestCouplingRequiresExplicitHostPin(t *testing.T) {
	m, err := Parse(example(t, "json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, permission := range []string{CouplingRead, AnalysisRead} {
		m.Permissions = []string{"workspace.read", permission}
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		pub, priv, err := ed25519.GenerateKey(nil)
		if err != nil {
			t.Fatal(err)
		}
		sig := ed25519.Sign(priv, raw)
		pin := Pin{ID: m.ID, Source: m.Source, KeyID: m.KeyID, PublicKey: pub}
		for _, projection := range []string{"", "case.read", CouplingRead, AnalysisRead} {
			pin.Projection = projection
			_, err = Verify(raw, sig, bytes.NewReader(example(t, "fixture")), pin, m.Version)
			if projection == permission && err != nil || projection != permission && err != ErrSource {
				t.Fatalf("%q: %v", projection, err)
			}
		}
	}
}

func TestUIModeCombinations(t *testing.T) {
	base, err := Parse(example(t, "json"))
	if err != nil {
		t.Fatal(err)
	}
	// Legacy manifest omitting ui_mode remains valid and resolves to isolated_iframe.
	if got := UIModeOf(base); got != UIModeIsolatedIframe {
		t.Fatalf("legacy UIModeOf = %q, want %q", got, UIModeIsolatedIframe)
	}

	validCases := []struct {
		name     string
		mode     string
		exts     []string
		perms    []string
		wantMode string
	}{
		{"none-explicit", UIModeNone, []string{"api.read"}, []string{"workspace.read"}, UIModeNone},
		{"none-legacy", "", []string{"api.read"}, []string{"workspace.read"}, UIModeNone},
		{"host-data", UIModeHostData, []string{"api.read", "ui.host_data"}, []string{"workspace.read"}, UIModeHostData},
		{"host-data-with-command", UIModeHostData, []string{"api.read", "api.command", "ui.host_data"}, []string{"workspace.read", "plugin.data.write"}, UIModeHostData},
		{"design-system", UIModeDesignSystem, []string{"api.read", "ui.iframe", "ui.design_system"}, []string{"workspace.read"}, UIModeDesignSystem},
		{"isolated-iframe", UIModeIsolatedIframe, []string{"api.read", "ui.iframe"}, []string{"workspace.read"}, UIModeIsolatedIframe},
	}
	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			m := base
			m.UIMode = tc.mode
			m.Extensions = tc.exts
			m.Permissions = tc.perms
			raw, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := Parse(raw)
			if err != nil {
				t.Fatalf("Parse failed: %v", err)
			}
			if got := UIModeOf(parsed); got != tc.wantMode {
				t.Fatalf("UIModeOf = %q, want %q", got, tc.wantMode)
			}
		})
	}

	invalidCases := []struct {
		name string
		mode string
		exts []string
		want string
	}{
		{"host-data-and-iframe", UIModeHostData, []string{"api.read", "ui.host_data", "ui.iframe"}, "ui.host_data cannot be combined"},
		{"design-system-without-iframe", UIModeDesignSystem, []string{"api.read", "ui.design_system"}, "ui.design_system requires ui.iframe"},
		{"none-with-iframe", UIModeNone, []string{"api.read", "ui.iframe"}, "ui_mode=none cannot declare UI extensions"},
		{"host-data-missing-ext", UIModeHostData, []string{"api.read"}, "ui_mode=host_data requires ui.host_data"},
		{"isolated-with-ds", UIModeIsolatedIframe, []string{"api.read", "ui.iframe", "ui.design_system"}, "ui_mode=isolated_iframe requires ui.iframe without ui.design_system"},
		{"unknown-mode", "native_dom", []string{"api.read"}, "unknown ui_mode"},
		{"guide-without-ui", UIModeNone, []string{"api.read", "ui.guide"}, "ui.guide requires ui.iframe or ui.host_data"},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			m := base
			m.UIMode = tc.mode
			m.Extensions = tc.exts
			raw, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			_, err = Parse(raw)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err=%v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestSourceConfigurationPin(t *testing.T) {
	m, err := Parse(example(t, "json"))
	if err != nil {
		t.Fatal(err)
	}
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	pin := Pin{ID: m.ID, Source: m.Source, KeyID: m.KeyID, PublicKey: pub}
	m.Permissions = []string{"workspace.read", SourceConfigurationRead}
	verify := func(projection string, want error) {
		t.Helper()
		pin.Projection = projection
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		_, err = Verify(raw, ed25519.Sign(key, raw), bytes.NewReader(example(t, "fixture")), pin, m.Version)
		if err != want {
			t.Fatalf("%q: %v, want %v", projection, err, want)
		}
	}
	verify("", ErrSource)
	verify(CouplingRead, ErrSource)
	verify(SourceConfigurationRead, ErrSource)
	verify(SourceConfigurationRead+":../other", ErrSource)
	verify(SourceConfigurationRead+":github", nil)
	m.Permissions = append(m.Permissions, "case.read")
	verify(SourceConfigurationRead+":github", ErrInvalid)
	m.Permissions = []string{"workspace.read"}
	verify(SourceConfigurationRead+":github", ErrSource)
}
