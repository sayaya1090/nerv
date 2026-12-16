package delegate

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAgyUnifiedAccountSwitch(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("macOS Keychain")
	}
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, ".gemini"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ input, want string }{
		{`{"unified":true,"token":{"access_token":"short","refresh_token":"private"}}`, "antigravity-unified"},
		{`{"token":{"access_token":"short","refresh_token":"private"}}`, "antigravity"},
	} {
		clean, _, _, err := SanitizeAntigravityKeyringSecret(goKeyringBase64Prefix + base64.StdEncoding.EncodeToString([]byte(tc.input)))
		if err != nil {
			t.Fatal(err)
		}
		b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(clean, goKeyringBase64Prefix))
		if err != nil || strings.Contains(string(b), "private") {
			t.Fatal("unsafe credential")
		}
		got, err := stageAgyAccount(home, clean)
		if err != nil || got != tc.want || antigravityKeychainAccount(home) != tc.want {
			t.Fatalf("account %q, want %q: %v", got, tc.want, err)
		}
	}
}
func TestAgyUnifiedAccessOnly(t *testing.T) {
	t.Parallel()
	clean, _, _, err := SanitizeAntigravityKeyringSecret(`{"unified":true,"token":{"access_token":"short","refresh_token":"private"}}`)
	if err != nil {
		t.Fatal(err)
	}
	out, err := unifiedAccessOnly(clean)
	if err != nil {
		t.Fatal(err)
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(out, goKeyringBase64Prefix))
	if err != nil || strings.Contains(string(b), "private") || !strings.Contains(string(b), `"refresh_token":"unavailable"`) || !strings.Contains(string(b), "short") {
		t.Fatal("incorrect unified access-only credential")
	}
}
