package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"unicode/utf8"

	"github.com/sayaya1090/nerv/sdk/pluginbundle"
	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

func buildFrame(dir string, m pluginmanifest.Manifest) ([]byte, error) {
	bridge, err := read(dir, "sdk/ui.js", 1<<20)
	if err != nil {
		return nil, err
	}
	source, err := read(dir, "ui.js", 1<<20)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(source) || !regexp.MustCompile(`(?m)^\s*(async\s+)?function\s+mount\s*\(`).Match(source) ||
		!regexp.MustCompile(`(?m)^\s*const\s+messages\s*=`).Match(source) {
		return nil, errors.New("missing_ui_entrypoint: ui.js requires const messages and function mount")
	}
	release, _ := json.Marshal(map[string]any{"id": m.ID, "version": m.Version, "command": slices.Contains(m.Extensions, "api.command")})
	script := bytes.Join([][]byte{[]byte(`"use strict";`), bridge, source, []byte(`;connectPlugin(window,document.querySelector("main"),` + string(release) + `,messages,mount);`)}, []byte("\n"))
	if bytes.Contains(bytes.ToLower(script), []byte("</script")) {
		return nil, errors.New("unsafe_inline_script")
	}
	if err := command(dir, script, nil, "node", "--check", "-"); err != nil {
		return nil, err
	}
	return []byte("<!doctype html><!--" + pluginbundle.Identity(m) + `--><meta charset="utf-8"><style>
:root { color-scheme: light dark; font: 1rem/1.5 system-ui, sans-serif; }
:focus-visible { outline: 3px solid Highlight; outline-offset: 3px; }
</style><main aria-live="polite"></main><script>` + string(script) + "</script>"), nil
}
