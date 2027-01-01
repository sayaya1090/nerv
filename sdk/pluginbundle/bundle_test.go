package pluginbundle

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
	"testing"
)

func TestBundle(t *testing.T) {
	m := pluginmanifest.Manifest{ID: "ext-a", Version: "1.0.0", Extensions: []string{"api.read", "ui.iframe"}}
	wasm := []byte("\x00asm\x01\x00\x00\x00\x00\x01\x00")
	frame := []byte("<!doctype html><!--ext-a@1.0.0--><main></main>")
	for _, bad := range [][]byte{nil, []byte("<!doctype html><!--ext-a@2.0.0-->")} {
		if _, err := Build(m, wasm, bad); err == nil {
			t.Fatal("invalid UI accepted")
		}
	}
	if _, err := Build(m, nil, frame); err == nil {
		t.Fatal("missing server")
	}
	raw, err := Build(m, wasm, frame)
	if err != nil {
		t.Fatal(err)
	}
	m.SHA256 = fmt.Sprintf("%x", sha256.Sum256(raw))
	if files, err := Inspect(m, raw); err != nil || len(files) != 2 {
		t.Fatal(err)
	}
	for _, test := range []struct {
		source string
		want   string
	}{
		{string(identitySection(m)), "server_identity_mismatch"},
		{"<!doctype html><!--ext-a@1.0.0-->", "ui_identity_mismatch"},
	} {
		files, err := Inspect(m, raw)
		if err != nil {
			t.Fatal(err)
		}
		name := "server.wasm"
		if test.want == "ui_identity_mismatch" {
			name = "frame.html"
		}
		altered := bytes.Replace(files[name], []byte(test.source), []byte("wrong"), 1)
		if err := validate(m, name, altered); err == nil || err.Error() != test.want {
			t.Fatal(err)
		}
	}
	m.Version = "2.0.0"
	if _, err := Inspect(m, raw); err == nil {
		t.Fatal("version mismatch")
	}
	m.Version = "1.0.0"
	raw[0] ^= 1
	if _, err := Inspect(m, raw); err != pluginmanifest.ErrIntegrity {
		t.Fatal(err)
	}
	m.Extensions = []string{"api.read"}
	if _, err := Build(m, wasm, frame); err == nil {
		t.Fatal("undeclared UI")
	}
	if _, err := Build(m, wasm, nil); err != nil {
		t.Fatal(err)
	}
}

func TestBundleHostDataAndDesignSystem(t *testing.T) {
	wasm := []byte("\x00asm\x01\x00\x00\x00\x00\x01\x00")
	// host_data packages must not embed frame.html
	hostM := pluginmanifest.Manifest{ID: "ext-host", Version: "1.0.0", UIMode: pluginmanifest.UIModeHostData, Extensions: []string{"api.read", "ui.host_data"}}
	frame := []byte("<!doctype html><!--ext-host@1.0.0--><main></main>")
	if _, err := Build(hostM, wasm, frame); err == nil {
		t.Fatal("host_data must reject frame.html")
	}
	rawHost, err := Build(hostM, wasm, nil)
	if err != nil {
		t.Fatalf("host_data build: %v", err)
	}
	hostM.SHA256 = fmt.Sprintf("%x", sha256.Sum256(rawHost))
	if files, err := Inspect(hostM, rawHost); err != nil || len(files) != 1 || len(files["server.wasm"]) == 0 {
		t.Fatalf("host_data inspect: %v %d", err, len(files))
	}

	// design_system packages require frame.html under sandboxed iframe
	dsM := pluginmanifest.Manifest{ID: "ext-ds", Version: "1.0.0", UIMode: pluginmanifest.UIModeDesignSystem, Extensions: []string{"api.read", "ui.iframe", "ui.design_system"}}
	dsFrame := []byte("<!doctype html><!--ext-ds@1.0.0--><main></main>")
	if _, err := Build(dsM, wasm, nil); err == nil {
		t.Fatal("design_system must require frame.html")
	}
	rawDS, err := Build(dsM, wasm, dsFrame)
	if err != nil {
		t.Fatalf("design_system build: %v", err)
	}
	dsM.SHA256 = fmt.Sprintf("%x", sha256.Sum256(rawDS))
	if files, err := Inspect(dsM, rawDS); err != nil || len(files) != 2 || len(files["frame.html"]) == 0 {
		t.Fatalf("design_system inspect: %v %d", err, len(files))
	}
}
