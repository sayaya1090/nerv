package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

func TestCheck(t *testing.T) {
	raw, err := os.ReadFile("../../docs/onboarding/examples/ext-audit.json")
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := check(bytes.NewReader(raw), &out); err != nil || out.String() != "PASS manifest ext-audit@1.2.0 sdk=1.0.0 signature=unchecked artifact=unchecked\n" {
		t.Fatal(out.String(), err)
	}
	for _, bad := range []string{string(raw) + "{}", strings.Replace(string(raw), "wasm", "builtin", 1), strings.Repeat(" ", pluginmanifest.MaxManifest) + string(raw)} {
		out.Reset()
		if err := check(strings.NewReader(bad), &out); err != pluginmanifest.ErrInvalid || out.Len() != 0 {
			t.Fatalf("invalid input: output %q error %v", out.String(), err)
		}
	}
}
