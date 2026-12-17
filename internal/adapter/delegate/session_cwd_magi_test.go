package delegate

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPrepareSessionHomeForCwd_MagiRoundTripDeduplicatesAndPreservesNewestSeq(t *testing.T) {
	t.Parallel()
	sessionHome := t.TempDir()
	base := evalOrAbs(t.TempDir())

	// Intentionally pick names whose lexical order puts origin ("zzz-origin") AFTER worktrees ("aaa-wt-a", "mmm-wt-b").
	origin := filepath.Join(base, "zzz-origin")
	wtA := filepath.Join(base, "aaa-wt-a")
	wtB := filepath.Join(base, "mmm-wt-b")
	for _, dir := range []string{origin, wtA, wtB} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	const nativeID = "s_magi_roundtrip_1"
	projRoot := filepath.Join(sessionHome, ".magi-data", "projects")
	originLog := filepath.Join(projRoot, encodeSessionWorkdirHyphen(origin), nativeID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(originLog), 0o700); err != nil {
		t.Fatal(err)
	}
	initial := `{"seq":1,"sessionId":"` + nativeID + `","type":"session.created","data":{"workdir":` + mustJSON(t, origin) + `,"project":"origin"}}` + "\n" +
		`{"seq":2,"sessionId":"` + nativeID + `","type":"part.appended","data":{"text":"origin-turn-1"}}` + "\n"
	if err := os.WriteFile(originLog, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	writePersistedNativeSessionID(sessionHome, "magi", nativeID, origin)

	assertSingleCanonical := func(wantDir, wantMarker string) string {
		t.Helper()
		matches, err := filepath.Glob(filepath.Join(projRoot, "*", nativeID+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		wantPath := filepath.Join(projRoot, encodeSessionWorkdirHyphen(wantDir), nativeID+".jsonl")
		if len(matches) != 1 || matches[0] != wantPath {
			t.Fatalf("expected exactly 1 canonical MAGI log at %s, got %v", wantPath, matches)
		}
		raw, err := os.ReadFile(wantPath)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), wantMarker) {
			t.Fatalf("expected canonical log %s to preserve %q, got:\n%s", wantPath, wantMarker, string(raw))
		}
		if err := verifyMagiSessionFileWorkdir(wantPath, wantDir); err != nil {
			t.Fatalf("canonical log workdir mismatch: %v", err)
		}
		b, err := loadNativeSessionBinding(sessionHome, "magi")
		if err != nil || b.Cwd != wantDir {
			t.Fatalf("expected binding cwd=%q, got %+v (err=%v)", wantDir, b, err)
		}
		return wantPath
	}

	appendTurn := func(logPath string, seq int, marker string) {
		t.Helper()
		f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		line := `{"seq":` + mustJSON(t, seq) + `,"sessionId":"` + nativeID + `","type":"part.appended","data":{"text":` + mustJSON(t, marker) + `}}` + "\n"
		if _, err := f.WriteString(line); err != nil {
			t.Fatal(err)
		}
	}

	// Step 1: origin -> wtA
	if id, err := prepareSessionHomeForCwd(sessionHome, "magi", wtA); err != nil || id != nativeID {
		t.Fatalf("origin->wtA got (%q, %v)", id, err)
	}
	logA := assertSingleCanonical(wtA, "origin-turn-1")
	appendTurn(logA, 3, "wtA-turn-2")

	// Step 2: wtA -> wtB
	if id, err := prepareSessionHomeForCwd(sessionHome, "magi", wtB); err != nil || id != nativeID {
		t.Fatalf("wtA->wtB got (%q, %v)", id, err)
	}
	logB := assertSingleCanonical(wtB, "wtA-turn-2")
	appendTurn(logB, 4, "wtB-turn-3")

	// Step 3: wtB -> origin
	if id, err := prepareSessionHomeForCwd(sessionHome, "magi", origin); err != nil || id != nativeID {
		t.Fatalf("wtB->origin got (%q, %v)", id, err)
	}
	assertSingleCanonical(origin, "wtB-turn-3")
}

func TestPrepareSessionHomeForCwd_MagiDeduplicatesPreExistingCopiesAndPicksHighestSeq(t *testing.T) {
	t.Parallel()
	sessionHome := t.TempDir()
	base := evalOrAbs(t.TempDir())

	origin := filepath.Join(base, "zzz-origin")
	wtA := filepath.Join(base, "aaa-wt-a")
	wtB := filepath.Join(base, "mmm-wt-b")
	for _, dir := range []string{origin, wtA, wtB} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	const nativeID = "s_magi_dup_90"
	projRoot := filepath.Join(sessionHome, ".magi-data", "projects")
	writeLog := func(dir string, seq int, text string) string {
		p := filepath.Join(projRoot, encodeSessionWorkdirHyphen(dir), nativeID+".jsonl")
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		body := `{"seq":1,"sessionId":"` + nativeID + `","type":"session.created","data":{"workdir":` + mustJSON(t, dir) + `}}` + "\n" +
			`{"seq":` + mustJSON(t, seq) + `,"sessionId":"` + nativeID + `","type":"part.appended","data":{"text":` + mustJSON(t, text) + `}}` + "\n"
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// Simulate pre-existing duplicate logs where binding points to stale wtA (seq=2),
	// while origin actually holds the latest events (seq=5).
	writeLog(wtA, 2, "stale-wtA")
	writeLog(wtB, 3, "stale-wtB")
	writeLog(origin, 5, "latest-in-origin")
	writePersistedNativeSessionID(sessionHome, "magi", nativeID, wtA)

	// Re-entering wtA (even with cwdChanged == false!) must pick seq=5 from origin,
	// rewrite workdir to wtA, and remove all stale duplicates!
	id, err := prepareSessionHomeForCwd(sessionHome, "magi", wtA)
	if err != nil || id != nativeID {
		t.Fatalf("prepareSessionHomeForCwd got (%q, %v)", id, err)
	}
	matches, _ := filepath.Glob(filepath.Join(projRoot, "*", nativeID+".jsonl"))
	wantPath := filepath.Join(projRoot, encodeSessionWorkdirHyphen(wtA), nativeID+".jsonl")
	if len(matches) != 1 || matches[0] != wantPath {
		t.Fatalf("expected stale duplicates removed leaving only %s, got %v", wantPath, matches)
	}
	raw, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "latest-in-origin") {
		t.Fatalf("expected newest seq=5 history preserved, got:\n%s", string(raw))
	}
	if err := verifyMagiSessionFileWorkdir(wantPath, wtA); err != nil {
		t.Fatalf("expected workdir rewritten to wtA: %v", err)
	}
}

func TestPrepareSessionHomeForCwd_MagiCopyFailurePreservesOriginalAndFailsClosed(t *testing.T) {
	t.Parallel()
	sessionHome := t.TempDir()
	base := evalOrAbs(t.TempDir())
	origin := filepath.Join(base, "origin")
	wtA := filepath.Join(base, "wt-a")
	if err := os.MkdirAll(origin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wtA, 0o700); err != nil {
		t.Fatal(err)
	}

	const nativeID = "s_magi_fail_closed"
	projRoot := filepath.Join(sessionHome, ".magi-data", "projects")
	originLog := filepath.Join(projRoot, encodeSessionWorkdirHyphen(origin), nativeID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(originLog), 0o700); err != nil {
		t.Fatal(err)
	}
	origContent := `{"seq":1,"sessionId":"` + nativeID + `","type":"session.created","data":{"workdir":` + mustJSON(t, origin) + `}}` + "\n" +
		`{"seq":2,"sessionId":"` + nativeID + `","type":"part.appended","data":{"text":"must-not-be-lost"}}` + "\n"
	if err := os.WriteFile(originLog, []byte(origContent), 0o600); err != nil {
		t.Fatal(err)
	}
	writePersistedNativeSessionID(sessionHome, "magi", nativeID, origin)

	// Block creation of the target project directory by placing a regular file at that path.
	blocker := filepath.Join(projRoot, encodeSessionWorkdirHyphen(wtA))
	if err := os.WriteFile(blocker, []byte("blocker"), 0o600); err != nil {
		t.Fatal(err)
	}

	id, err := prepareSessionHomeForCwd(sessionHome, "magi", wtA)
	if err == nil || id != "" {
		t.Fatalf("expected fail-closed error on copy failure, got id=%q err=%v", id, err)
	}
	raw, rErr := os.ReadFile(originLog)
	if rErr != nil || string(raw) != origContent {
		t.Fatalf("original log must be preserved intact on failure: err=%v raw=%q", rErr, string(raw))
	}
}

func TestOpenMagiConversationForWorkdir_RejectsWorkdirMismatchFailClosed(t *testing.T) {
	t.Parallel()
	sockDir, err := os.MkdirTemp(os.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(sockDir)
	origin := evalOrAbs(t.TempDir())
	wtA := evalOrAbs(t.TempDir())

	sockPath := filepath.Join(sockDir, "daemon-.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer ln.Close()

	if err := os.WriteFile(sockPath+".session", []byte(`{"session":"s_fresh"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	servedWorkdir := origin
	go func() {
		for {
			c, aErr := ln.Accept()
			if aErr != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				sc := bufio.NewScanner(conn)
				if !sc.Scan() {
					return
				}
				var req struct {
					Method  string `json:"method"`
					Session string `json:"session"`
				}
				_ = json.Unmarshal(sc.Bytes(), &req)
				switch req.Method {
				case "resume":
					_, _ = conn.Write([]byte(`{"ok":true}` + "\n"))
				case "transcript":
					ev := `{"seq":1,"type":"session.created","data":{"workdir":` + mustJSON(t, servedWorkdir) + `}}`
					_, _ = conn.Write([]byte(`{"ok":true,"event":` + ev + `}` + "\n"))
					_, _ = conn.Write([]byte(`{"ok":true,"live":true}` + "\n"))
					time.Sleep(200 * time.Millisecond)
				}
			}(c)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Daemon serves origin workdir when wtA was expected -> must fail closed!
	m, err := openMagiConversationForWorkdir(ctx, sockDir, "s_resumed", wtA, make(chan struct{}))
	if err == nil || !strings.Contains(err.Error(), "workdir mismatch") {
		m.close()
		t.Fatalf("expected workdir mismatch error, got err=%v", err)
	}

	// When expectedWorkdir matches origin, connection succeeds cleanly.
	m2, err := openMagiConversationForWorkdir(ctx, sockDir, "s_resumed", origin, make(chan struct{}))
	if err != nil {
		t.Fatalf("expected matching workdir to succeed, got err=%v", err)
	}
	m2.close()
}
