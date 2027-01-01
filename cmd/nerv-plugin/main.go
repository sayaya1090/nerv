// Command nerv-plugin scaffolds, tests and packages local developer projects.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/sdk"
	"github.com/sayaya1090/nerv/sdk/pluginbundle"
	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	usage := errors.New("usage: nerv-plugin init DIR ext-ID [--mode none|host_data|design_system|isolated_iframe] | {validate|test|pack} DIR | inspect DIST")
	if len(args) >= 3 && args[0] == "init" {
		mode := pluginmanifest.UIModeIsolatedIframe
		if len(args) == 5 && args[3] == "--mode" {
			mode = args[4]
		} else if len(args) != 3 {
			return usage
		}
		return initProjectWithMode(args[1], args[2], mode)
	}
	if len(args) != 2 {
		return usage
	}
	op, dir := args[0], args[1]
	if !slices.Contains([]string{"validate", "test", "pack", "inspect"}, op) {
		return usage
	}
	m, err := load(dir)
	if err != nil {
		return err
	}
	if op == "inspect" {
		raw, err := read(dir, "artifact.bin", pluginmanifest.MaxArtifact)
		if err != nil {
			return err
		}
		files, err := pluginbundle.Inspect(m, raw)
		if err != nil {
			return err
		}
		if err = wasmCheck(dir, files["server.wasm"]); err != nil {
			return err
		}
	} else {
		if err = project(dir, op, m); err != nil {
			return err
		}
	}
	fmt.Printf("PASS %s %s signature=unchecked\n", op, pluginbundle.Identity(m))
	return nil
}

func initProject(dir, id string) error {
	return initProjectWithMode(dir, id, pluginmanifest.UIModeIsolatedIframe)
}

func initProjectWithMode(dir, id, mode string) error {
	exts := []string{"api.read"}
	switch mode {
	case pluginmanifest.UIModeNone:
	case pluginmanifest.UIModeHostData:
		exts = append(exts, "ui.host_data")
	case pluginmanifest.UIModeDesignSystem:
		exts = append(exts, "ui.iframe", "ui.design_system")
	case "", pluginmanifest.UIModeIsolatedIframe:
		mode = pluginmanifest.UIModeIsolatedIframe
		exts = append(exts, "ui.iframe")
	default:
		return fmt.Errorf("unsupported_ui_combination: unknown ui_mode %q", mode)
	}
	m := pluginmanifest.Manifest{Contract: 1, SDK: pluginmanifest.SDKVersion, Kind: "external", ID: id, Version: "1.0.0", Source: "local", KeyID: "development", SHA256: strings.Repeat("0", 64), Installation: "workspace", Runtime: "wasm", UIMode: mode, Extensions: exts, Permissions: []string{"workspace.read"}, DataVersion: 1}
	raw, _ := json.MarshalIndent(m, "", "  ")
	if _, err := pluginmanifest.Parse(raw); err != nil {
		return fmt.Errorf("id %q: %w", id, err)
	}
	files := map[string][]byte{"go.mod": []byte("module example.org/plugin\n\ngo 1.26\n"), "manifest.json": append(raw, '\n')}
	copyMap := map[string]string{"main.go": "example/main.go.tmpl", "main_test.go": "example/main_test.go.tmpl", "sdk/host.go": "plugin/host.go"}
	if slices.Contains(exts, "ui.iframe") {
		copyMap["ui.js"] = "example/ui.js"
		copyMap["ui.test.cjs"] = "example/ui.test.cjs"
		copyMap["sdk/ui.js"] = "plugin/ui.js"
		copyMap["sdk/test-host.cjs"] = "plugin/test-host.cjs"
	}
	for dst, src := range copyMap {
		b, err := sdk.Files.ReadFile(src)
		if err != nil {
			return err
		}
		files[dst] = b
	}
	return writeNew(dir, files)
}

// Never replace a previous release or follow existing output symlinks.
func writeNew(dir string, files map[string][]byte) (err error) {
	if err = os.Mkdir(dir, 0755); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dir)
		}
	}()
	for name, b := range files {
		path := filepath.Join(dir, name)
		if err = os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		if err = os.WriteFile(path, b, 0644); err != nil {
			return err
		}
	}
	return nil
}

func read(dir, name string, limit int64) ([]byte, error) {
	path := filepath.Join(dir, name)
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("missing_input %s: %w", name, err)
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("invalid_input: %s", name)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit || len(bytes.TrimSpace(b)) == 0 {
		return nil, fmt.Errorf("empty_or_oversized: %s", name)
	}
	return b, nil
}

func load(dir string) (pluginmanifest.Manifest, error) {
	raw, err := read(dir, "manifest.json", pluginmanifest.MaxManifest)
	if err != nil {
		return pluginmanifest.Manifest{}, err
	}
	m, err := pluginmanifest.Parse(raw)
	if err != nil {
		return m, fmt.Errorf("manifest.json: %w", err)
	}
	return m, nil
}

func command(dir string, stdin []byte, env []string, name string, args ...string) error {
	c := exec.Command(name, args...)
	c.Dir = dir
	c.Env = append(c.Environ(), "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local", "GOPROXY=off", "CGO_ENABLED=0")
	c.Env = append(c.Env, env...)
	c.Stdin = bytes.NewReader(stdin)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", name, args[0], err)
	}
	return nil
}

func wasmCheck(dir string, wasm []byte) error {
	return command(dir, wasm, nil, "node", "-e", `
const mod = new WebAssembly.Module(require("node:fs").readFileSync(0));
if (!WebAssembly.Module.exports(mod).some(e=>e.kind==="function" && e.name==="_start") ||
    WebAssembly.Module.imports(mod).some(e=>e.module!=="wasi_snapshot_preview1"))
  throw Error("invalid_wasi_entrypoint");`)
}

func project(dir, op string, m pluginmanifest.Manifest) error {
	source, err := read(dir, "main.go", 1<<20)
	if err != nil {
		return err
	}
	if _, err := read(dir, "go.mod", 1<<16); err != nil {
		return err
	}
	if err := entrypoint(source, slices.Contains(m.Extensions, "api.command")); err != nil {
		return err
	}
	var frame []byte
	if slices.Contains(m.Extensions, "ui.iframe") {
		frame, err = buildFrame(dir, m)
		if err != nil {
			return err
		}
	}
	var guide []byte
	if slices.Contains(m.Extensions, "ui.guide") {
		guide, err = read(dir, "guide.json", pluginmanifest.MaxGuide)
		if err != nil {
			return err
		}
		if _, err := pluginmanifest.ParseGuide(m, guide); err != nil {
			return fmt.Errorf("guide.json: %w", err)
		}
	}
	flags := "-s -w -buildid= -X example.org/plugin/sdk.id=" + m.ID + " -X example.org/plugin/sdk.version=" + m.Version + " -X example.org/plugin/sdk.permissions=" + strings.Join(m.Permissions, ",")
	if op == "test" {
		if _, err := read(dir, "main_test.go", 1<<20); err != nil {
			return err
		}
		if err = command(dir, nil, nil, "go", "test", "-count=1", "-ldflags", flags, "./..."); err != nil {
			return err
		}
		if frame != nil {
			if err = command(dir, nil, nil, "node", "--test", "ui.test.cjs"); err != nil {
				return err
			}
		}
	}
	tmp, err := os.MkdirTemp("", "nerv-build-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err = command(dir, nil, []string{"GOOS=wasip1", "GOARCH=wasm"}, "go", "build", "-buildvcs=false", "-trimpath", "-ldflags", flags, "-o", filepath.Join(tmp, "server.wasm"), "."); err != nil {
		return err
	}
	wasm, err := read(tmp, "server.wasm", pluginmanifest.MaxArtifact)
	if err != nil {
		return err
	}
	if err = wasmCheck(dir, wasm); err != nil {
		return err
	}
	raw, err := pluginbundle.BuildWithGuide(m, wasm, frame, guide)
	if err != nil {
		return err
	}
	m.SHA256 = fmt.Sprintf("%x", sha256.Sum256(raw))
	if _, err = pluginbundle.Inspect(m, raw); err != nil {
		return err
	}
	if op != "pack" {
		return nil
	}
	manifest, _ := json.MarshalIndent(m, "", "  ")
	return writeNew(filepath.Join(dir, "dist"), map[string][]byte{"manifest.json": append(manifest, '\n'), "artifact.bin": raw})
}

// Keep a single explicit registration in the standalone v1 project.
func entrypoint(source []byte, command bool) error {
	f, err := parser.ParseFile(token.NewFileSet(), "main.go", source, 0)
	if err != nil {
		return err
	}
	count := 0
	valid := false
	ast.Inspect(f, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Release" {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || pkg.Name != "plugin" {
			return true
		}
		count++
		if len(call.Args) == 2 {
			read, _ := call.Args[0].(*ast.Ident)
			write, _ := call.Args[1].(*ast.Ident)
			valid = read != nil && read.Name != "nil" && write != nil && (write.Name != "nil") == command
		}
		return true
	})
	if count != 1 || !valid {
		return errors.New("invalid_entrypoint: main.go requires plugin.Release(read, command) with named handlers or nil for undeclared command")
	}
	return nil
}
