package archetype

import "testing"

func TestStartDirPolicy(t *testing.T) {
	for raw, want := range map[string]string{"": "", " . ": "", " app/./src ": "app/src"} {
		if got, err := NormalizeStartDir("/repo", raw); err != nil || got != want {
			t.Errorf("%q: %q, %v", raw, got, err)
		}
	}
	for _, raw := range []string{"/repo/app", "../app", "app/../src", "app\\src", "a\x00b"} {
		if _, err := NormalizeStartDir("/repo", raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	if _, err := NormalizeStartDir("", "app"); err == nil {
		t.Error("missing root")
	}
	for dir, ok := range map[string]bool{"/repo": true, "/repo/src": true, "/repo-other": false, "/": false} {
		if (ValidateStartDirBoundary("/repo", dir) == nil) != ok {
			t.Errorf("wrong boundary for %q", dir)
		}
	}
}
