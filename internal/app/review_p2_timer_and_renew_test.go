package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestActiveRunDelayedPersistNeverResurrectsCompletedRun(t *testing.T) {
	t.Parallel()
	// P2-2 regression: when UpdateActiveRunOutput schedules a delayed persistTimer (or flushes concurrently)
	// and cleanup() runs immediately afterward, the timer goroutine MUST NEVER recreate `<stateRoot>/active-runs/<runID>.json`
	// or leave the completed run visible in ListActiveRuns!
	stateDir := t.TempDir()
	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, declass.New())

	var wg sync.WaitGroup
	for i := range 24 {
		runID := fmt.Sprintf("race-run-%02d", i)
		_, cleanup := svc.registerActiveRun(context.Background(), ActiveRunInfo{
			RunID:    runID,
			CaseID:   "CASE-RACE-1",
			SeatID:   "seat-1",
			Delegate: "codex",
			Mode:     "execute",
			Zone:     zone.Secure,
		})
		// First chunk triggers immediate write (lastPersistAt = now); second chunk right after schedules persistTimer!
		svc.UpdateActiveRunOutput(runID, "first line\n")
		svc.UpdateActiveRunOutput(runID, "second line\n")

		wg.Add(1)
		go func(id string, doneFn func()) {
			defer wg.Done()
			for range 8 {
				svc.UpdateActiveRunOutput(id, "streaming chunk\n")
			}
			doneFn()
		}(runID, cleanup)
	}
	wg.Wait()

	// Wait strictly past activeRunPersistInterval so every scheduled AfterFunc timer has fired!
	time.Sleep(activeRunPersistInterval + 180*time.Millisecond)

	active := svc.ListActiveRuns(zone.Secure)
	if len(active) != 0 {
		t.Fatalf("P2-2 regression: completed runs remained active after delayed timer fired: %+v", active)
	}
	ents, err := os.ReadDir(filepath.Join(stateDir, "active-runs"))
	if err == nil {
		for _, de := range ents {
			if strings.HasSuffix(de.Name(), ".json") {
				t.Fatalf("P2-2 regression: lingering active-run JSON file on disk after cleanup: %s", de.Name())
			}
		}
	}
}

func TestNervHTTPSRenewBatchPropagatesFailureWithoutFalseOK(t *testing.T) {
	t.Parallel()
	// P2-3 regression: in `nerv-https-renew.sh renew` batch mode, `issue_or_renew_domain ... || rc=$?`
	// previously disabled Bash `set -e` inside the function, causing failed acme.sh/certbot/copy commands
	// to print `[ok]` and exit 0! Verify both failing-domain and mixed batch runs exit non-zero and NEVER print `[ok]` for a failed domain.
	scriptPath, err := filepath.Abs(filepath.Join("..", "..", "scripts", "nerv-https-renew.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(scriptPath); err != nil {
		t.Fatalf("missing script %s: %v", scriptPath, err)
	}

	tlsDir := t.TempDir()
	binDir := t.TempDir()
	fakeHome := t.TempDir()

	// Mock acme.sh: succeeds ONLY for `good.example.com`, fails (rc=1) for `broken.example.com`!
	fakeAcme := filepath.Join(binDir, "acme.sh")
	acmeBody := "#!/usr/bin/env bash\n" +
		"all_args=\"$*\"\n" +
		"if [[ \"$all_args\" == *\"broken.example.com\"* ]]; then\n" +
		"  echo \"mock acme failure for broken.example.com\" >&2\n" +
		"  exit 1\n" +
		"fi\n" +
		"if [[ \"$all_args\" == *\"--install-cert\"* ]]; then\n" +
		"  while [[ $# -gt 0 ]]; do\n" +
		"    case \"$1\" in\n" +
		"      --fullchain-file) echo 'MOCK_CERT' > \"$2\"; shift 2 ;;\n" +
		"      --key-file) echo 'MOCK_KEY' > \"$2\"; shift 2 ;;\n" +
		"      *) shift ;;\n" +
		"    esac\n" +
		"  done\n" +
		"fi\n" +
		"exit 0\n"
	if err := os.WriteFile(fakeAcme, []byte(acmeBody), 0o700); err != nil {
		t.Fatal(err)
	}

	for _, dom := range []string{"broken.example.com", "good.example.com"} {
		domDir := filepath.Join(tlsDir, dom)
		if err := os.MkdirAll(domDir, 0o700); err != nil {
			t.Fatal(err)
		}
		meta := "MODE=dns\nTOOL=acme\nEMAIL=ops@example.com\nDNS_PROVIDER=dns_cf\nWEBROOT=''\n"
		if err := os.WriteFile(filepath.Join(domDir, "meta.env"), []byte(meta), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	cmd := exec.Command("bash", scriptPath, "renew", "--force")
	cmd.Env = []string{
		"HOME=" + fakeHome,
		"NERV_TLS_DIR=" + tlsDir,
		"PATH=" + binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
	}
	outBytes, runErr := cmd.CombinedOutput()
	out := string(outBytes)
	if runErr == nil {
		t.Fatalf("P2-3 regression: expected non-zero exit code when broken.example.com fails in batch renew, got exit 0!\nOutput:\n%s", out)
	}
	if strings.Contains(out, "[ok] broken.example.com") {
		t.Fatalf("P2-3 regression: script printed false [ok] for failing domain broken.example.com!\nOutput:\n%s", out)
	}
	if !strings.Contains(out, "[ok] good.example.com") {
		t.Fatalf("expected healthy sibling domain good.example.com in batch renew to still succeed, got:\n%s", out)
	}
}
