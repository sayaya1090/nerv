package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestCodexJudgeRelativeStateAndMissingCell(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	// Like codex exec, resolve -C from the child's initial working directory.
	bin := filepath.Join(root, "mock-codex")
	script := `#!/bin/sh
cat >/dev/null
test -d "$HOME" && test -d "$TMPDIR" || exit 2
while [ "$#" -gt 1 ]; do
 if [ "$1" = "-C" ]; then
   cd "$2" || { echo "Error: No such file or directory (os error 2)" >&2; exit 1; }
   echo '{"verdict":"ok","reason":"ready","ids":[]}'
   exit 0
 fi
 shift
done
exit 3
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Judges:    map[zone.Zone]config.JudgeProfile{zone.Secure: {Zone: zone.Secure, Delegate: "codex"}},
		Delegates: map[string]config.DelegateProfile{"codex": {Binary: "./mock-codex"}},
	}
	js, err := buildJudgesFromConfig(cfg, Options{StateDir: ".state", DisableOSSandbox: true})
	if err != nil {
		t.Fatal(err)
	}
	cell := filepath.Join(".state", "judge-cells", "secure")
	for i := 0; i < 2; i++ {
		got, err := js[zone.Secure].Judge(t.Context(), "rank", nil)
		if err != nil || got.Reason != "ready" {
			t.Fatalf("attempt %d: %+v %v", i, got, err)
		}
		if err := os.Remove(cell); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(cell, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := js[zone.Secure].Judge(t.Context(), "rank", nil); err == nil {
		t.Fatal("unusable judge directory accepted")
	}
}
