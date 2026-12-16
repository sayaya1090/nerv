package app

import (
	"errors"
	"strings"
	"testing"
)

func TestCheckLinuxBwrapDoctor(t *testing.T) {
	t.Parallel()
	avail, detail := checkLinuxBwrapDoctor("/usr/bin/bwrap", func(string) (string, bool, error) {
		return "0.4.0", false, errors.New("linux bwrap sandbox requires bubblewrap >= 0.5.0 (for --perms), found 0.4.0 at /usr/bin/bwrap")
	})
	if avail {
		t.Fatalf("expected unavailable for bwrap 0.4.0, detail=%q", detail)
	}
	if !strings.Contains(detail, "0.5.0") || !strings.Contains(detail, "0.4.0") {
		t.Fatalf("expected actionable version detail, got %q", detail)
	}

	avail, detail = checkLinuxBwrapDoctor("/home/user/.local/bin/bwrap", func(string) (string, bool, error) {
		return "0.11.0", true, nil
	})
	if !avail {
		t.Fatalf("expected available for bwrap 0.11.0, detail=%q", detail)
	}
	if !strings.Contains(detail, "0.11.0") {
		t.Fatalf("expected version 0.11.0 in doctor detail, got %q", detail)
	}
}
