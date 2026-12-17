package delegate

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestPrepareSessionHomeForCwd_ClaudeMigratesConsultToCaseCellAndBack(t *testing.T) {
	t.Parallel()
	sessionHome := t.TempDir()
	repoRoot := evalOrAbs(t.TempDir())
	cellBase := t.TempDir()
	workCell := filepath.Join(cellBase, ".nerv", "CASE-87_solve")
	if err := os.MkdirAll(workCell, 0o700); err != nil {
		t.Fatal(err)
	}
	workCell = evalOrAbs(workCell)

	const nativeID = "claude-sess-101"
	// Turn 1: Consult ran in repoRoot and persisted session file + binding with repoRoot cwd.
	repoProjFile := filepath.Join(sessionHome, ".claude", "projects", encodeClaudeWorkdirHyphen(repoRoot), nativeID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(repoProjFile), 0o700); err != nil {
		t.Fatal(err)
	}
	turn1Data := `{"sessionId":"` + nativeID + `","type":"user","message":{"content":"consult turn 1"}}` + "\n"
	if err := os.WriteFile(repoProjFile, []byte(turn1Data), 0o600); err != nil {
		t.Fatal(err)
	}
	writePersistedNativeSessionID(sessionHome, "claude", nativeID, repoRoot)

	// Turn 2: case_solve runs in workCell (with dots & underscores) -> must migrate session file and update binding cwd.
	gotID, err := prepareSessionHomeForCwd(sessionHome, "claude", workCell)
	if err != nil {
		t.Fatalf("prepareSessionHomeForCwd(workCell): %v", err)
	}
	if gotID != nativeID {
		t.Fatalf("expected resumed nativeID %q, got %q", nativeID, gotID)
	}
	cellPrimary := filepath.Join(sessionHome, ".claude", "projects", encodeClaudeWorkdirHyphen(workCell), nativeID+".jsonl")
	cellAlt := filepath.Join(sessionHome, ".claude", "projects", encodeSessionWorkdirHyphen(workCell), nativeID+".jsonl")
	for _, p := range []string{cellPrimary, cellAlt} {
		raw, rErr := os.ReadFile(p)
		if rErr != nil {
			t.Fatalf("expected migrated Claude session at %s: %v", p, rErr)
		}
		if string(raw) != turn1Data {
			t.Fatalf("unexpected migrated content at %s: %q", p, string(raw))
		}
	}
	binding, err := loadNativeSessionBinding(sessionHome, "claude")
	if err != nil || binding.Cwd != workCell {
		t.Fatalf("expected binding.Cwd=%q after migration, got %+v (err=%v)", workCell, binding, err)
	}

	// Simulate Claude appending Turn 2 in workCell.
	turn2Line := `{"sessionId":"` + nativeID + `","type":"assistant","message":{"content":"case solve turn 2"}}` + "\n"
	f, err := os.OpenFile(cellPrimary, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(turn2Line); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	// Turn 3: Subsequent consult back in repoRoot must receive Turn 2's appended history too!
	gotID3, err := prepareSessionHomeForCwd(sessionHome, "claude", repoRoot)
	if err != nil || gotID3 != nativeID {
		t.Fatalf("prepareSessionHomeForCwd(repoRoot) got (%q, %v), want %q", gotID3, err, nativeID)
	}
	afterRepoRaw, err := os.ReadFile(repoProjFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(afterRepoRaw), "case solve turn 2") {
		t.Fatalf("expected repoRoot session file to include turn 2 after sync back, got:\n%s", string(afterRepoRaw))
	}
}

func TestPrepareSessionHomeForCwd_MagiRewritesWorkdirIncludingLegacyBinding(t *testing.T) {
	t.Parallel()
	sessionHome := t.TempDir()
	repoRoot := evalOrAbs(t.TempDir())
	workCell := evalOrAbs(t.TempDir())

	const nativeID = "s_magi_909"
	repoProjFile := filepath.Join(sessionHome, ".magi-data", "projects", encodeSessionWorkdirHyphen(repoRoot), nativeID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(repoProjFile), 0o700); err != nil {
		t.Fatal(err)
	}
	created := `{"seq":1,"sessionId":"` + nativeID + `","type":"session.created","data":{"workdir":` + mustJSON(t, repoRoot) + `,"project":"repo"}}` + "\n"
	turn1 := `{"seq":2,"sessionId":"` + nativeID + `","type":"part.appended","data":{"role":"assistant","part":{"kind":"text","text":"consult answer"}}}` + "\n"
	if err := os.WriteFile(repoProjFile, []byte(created+turn1), 0o600); err != nil {
		t.Fatal(err)
	}
	// Legacy binding without cwd field.
	if err := os.WriteFile(filepath.Join(sessionHome, ".nerv-session-binding.json"), []byte(`{"harness":"magi","native_session_id":"`+nativeID+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	gotID, err := prepareSessionHomeForCwd(sessionHome, "magi", workCell)
	if err != nil || gotID != nativeID {
		t.Fatalf("prepareSessionHomeForCwd(magi, workCell) got (%q, %v), want %q", gotID, err, nativeID)
	}
	cellFile := filepath.Join(sessionHome, ".magi-data", "projects", encodeSessionWorkdirHyphen(workCell), nativeID+".jsonl")
	raw, err := os.ReadFile(cellFile)
	if err != nil {
		t.Fatalf("expected migrated Magi session at %s: %v", cellFile, err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 JSONL lines, got %d: %s", len(lines), string(raw))
	}
	var hdr struct {
		Type string `json:"type"`
		Data struct {
			Workdir string `json:"workdir"`
			Project string `json:"project"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &hdr); err != nil {
		t.Fatal(err)
	}
	if hdr.Data.Workdir != workCell || hdr.Data.Project != "" {
		t.Fatalf("expected rewritten workdir=%q and empty project, got %+v", workCell, hdr.Data)
	}
	if !strings.Contains(lines[1], "consult answer") {
		t.Fatalf("expected turn 1 preserved in migrated Magi session, got %s", lines[1])
	}
	binding, err := loadNativeSessionBinding(sessionHome, "magi")
	if err != nil || binding.Cwd != workCell {
		t.Fatalf("expected binding.Cwd=%q, got %+v (err=%v)", workCell, binding, err)
	}
}

func TestPrepareSessionHomeForCwd_DropsUnmigratableCrossCwdBinding(t *testing.T) {
	t.Parallel()
	sessionHome := t.TempDir()
	repoRoot := evalOrAbs(t.TempDir())
	workCell := evalOrAbs(t.TempDir())

	writePersistedNativeSessionID(sessionHome, "claude", "missing-sess-1", repoRoot)
	gotID, err := prepareSessionHomeForCwd(sessionHome, "claude", workCell)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotID != "" {
		t.Fatalf("expected empty session ID when cross-cwd session file is missing, got %q", gotID)
	}
}

func TestCLIDelegate_ConsultRepoRootThenExecuteCaseCellResumesClaudeCleanly(t *testing.T) {
	t.Parallel()
	stateRoot := t.TempDir()
	repoRoot := evalOrAbs(t.TempDir())
	workCell := evalOrAbs(t.TempDir())
	binDir := t.TempDir()

	// Fake claude binary that strictly requires its project-dir JSONL file for $PWD when --resume is passed.
	fakeClaude := filepath.Join(binDir, "fake-claude.sh")
	script := `#!/bin/sh
set -e
RESUME=""
while [ $# -gt 0 ]; do
  if [ "$1" = "--resume" ]; then
    RESUME="$2"
    shift 2
    continue
  fi
  shift
done
ENC=$(printf '%s' "$PWD" | sed 's/[^a-zA-Z0-9]/-/g')
PDIR="$HOME/.claude/projects/$ENC"
mkdir -p "$PDIR"
if [ -n "$RESUME" ]; then
  SFILE="$PDIR/$RESUME.jsonl"
  if [ ! -f "$SFILE" ]; then
    echo "No conversation found with session ID: $RESUME (expected $SFILE)" >&2
    exit 1
  fi
  printf '{"type":"assistant","text":"turn2"}\n' >> "$SFILE"
  echo "{\"type\":\"result\",\"session_id\":\"$RESUME\",\"result\":\"RESUMED_IN:$PWD\"}"
else
  SID="claude-new-77"
  printf '{"type":"assistant","text":"turn1"}\n' > "$PDIR/$SID.jsonl"
  echo "{\"type\":\"result\",\"session_id\":\"$SID\",\"result\":\"STARTED_IN:$PWD\"}"
fi
`
	if err := os.WriteFile(fakeClaude, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	del := NewCLIDelegate(Config{
		Harness:        "claude",
		BinaryOverride: fakeClaude,
		Zone:           zone.Secure,
		RepoRoot:       repoRoot,
		StateRoot:      stateRoot,
	})

	// 1. Consult first in repoRoot.
	out1, err := del.Consult(context.Background(), port.ConsultRequest{
		RunID:     "run-consult-1",
		Workdir:   repoRoot,
		Zone:      zone.Secure,
		SeatID:    "ws-seat",
		SessionID: "ws-sess-1",
		Prompt:    "initial question",
	})
	if err != nil {
		t.Fatalf("Consult in repoRoot failed: %v (out=%+v)", err, out1)
	}
	if !strings.Contains(out1.Text, "STARTED_IN:"+repoRoot) {
		t.Fatalf("unexpected Consult output: %s", out1.Text)
	}

	// 2. Execute case_solve in a brand-new workCell cwd on the same seat+session.
	out2, err := del.Execute(context.Background(), port.ExecuteRequest{
		RunID:        "run-solve-1",
		CellPath:     workCell,
		Zone:         zone.Secure,
		DirectPrompt: "solve case",
		Task: pact.Task{
			TaskID:    "case_solve",
			Seat:      "ws-seat",
			SessionID: "ws-sess-1",
			Zone:      zone.Secure,
			Delegate:  "claude",
		},
	})
	if err != nil {
		t.Fatalf("Execute in workCell failed (session-home cwd mismatch!): %v (out=%+v)", err, out2)
	}
	if !strings.Contains(out2.Text, "RESUMED_IN:"+workCell) {
		t.Fatalf("expected Execute to resume seamlessly in workCell %s, got: %s", workCell, out2.Text)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPrepareSessionHomeForCwd_ReverseCaseCellDeletedThenConsultRepoRoot(t *testing.T) {
	t.Parallel()
	// Reverse direction: case_solve runs FIRST in a per-case worktree cell, the cell is then
	// deleted by ReleaseCaseWorktree, and a subsequent Consult runs in repoRoot.
	repoRoot := evalOrAbs(t.TempDir())
	cellParent := t.TempDir()
	workCell := filepath.Join(cellParent, ".nerv", "CASE-87_solve")
	if err := os.MkdirAll(workCell, 0o700); err != nil {
		t.Fatal(err)
	}
	workCell = evalOrAbs(workCell)

	// 1. Claude reverse direction
	claudeHome := t.TempDir()
	const claudeID = "claude-case-first-1"
	claudeCellFile := filepath.Join(claudeHome, ".claude", "projects", encodeClaudeWorkdirHyphen(workCell), claudeID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(claudeCellFile), 0o700); err != nil {
		t.Fatal(err)
	}
	claudeContent := `{"sessionId":"` + claudeID + `","type":"assistant","message":{"content":"solved in cell"}}` + "\n"
	if err := os.WriteFile(claudeCellFile, []byte(claudeContent), 0o600); err != nil {
		t.Fatal(err)
	}
	writePersistedNativeSessionID(claudeHome, "claude", claudeID, workCell)

	// 2. Magi reverse direction (including shared sessions/<id>.jsonl)
	magiHome := t.TempDir()
	const magiID = "s_magi_case_first_1"
	magiCellFile := filepath.Join(magiHome, ".magi-data", "projects", encodeSessionWorkdirHyphen(workCell), magiID+".jsonl")
	magiSharedFile := filepath.Join(magiHome, ".magi-data", "sessions", magiID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(magiCellFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(magiSharedFile), 0o700); err != nil {
		t.Fatal(err)
	}
	magiCreated := `{"seq":1,"sessionId":"` + magiID + `","type":"session.created","data":{"workdir":` + mustJSON(t, workCell) + `}}` + "\n"
	magiTurn := `{"seq":2,"sessionId":"` + magiID + `","type":"part.appended","data":{"role":"assistant","part":{"kind":"text","text":"solved in cell"}}}` + "\n"
	if err := os.WriteFile(magiCellFile, []byte(magiCreated+magiTurn), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(magiSharedFile, []byte(magiCreated+magiTurn), 0o600); err != nil {
		t.Fatal(err)
	}
	writePersistedNativeSessionID(magiHome, "magi", magiID, workCell)

	// Delete the case worktree cell on disk (simulating ReleaseCaseWorktree).
	if err := os.RemoveAll(workCell); err != nil {
		t.Fatal(err)
	}

	// Subsequent Consult in repoRoot must migrate both Claude and Magi cleanly!
	gotClaude, err := prepareSessionHomeForCwd(claudeHome, "claude", repoRoot)
	if err != nil || gotClaude != claudeID {
		t.Fatalf("claude reverse prepareSessionHomeForCwd got (%q, %v), want %q", gotClaude, err, claudeID)
	}
	claudeRepoFile := filepath.Join(claudeHome, ".claude", "projects", encodeClaudeWorkdirHyphen(repoRoot), claudeID+".jsonl")
	rawClaude, err := os.ReadFile(claudeRepoFile)
	if err != nil || string(rawClaude) != claudeContent {
		t.Fatalf("expected claude repoRoot file synced from deleted cell, got (%q, %v)", string(rawClaude), err)
	}

	gotMagi, err := prepareSessionHomeForCwd(magiHome, "magi", repoRoot)
	if err != nil || gotMagi != magiID {
		t.Fatalf("magi reverse prepareSessionHomeForCwd got (%q, %v), want %q", gotMagi, err, magiID)
	}
	magiRepoFile := filepath.Join(magiHome, ".magi-data", "projects", encodeSessionWorkdirHyphen(repoRoot), magiID+".jsonl")
	for _, p := range []string{magiRepoFile, magiSharedFile} {
		rawMagi, rErr := os.ReadFile(p)
		if rErr != nil {
			t.Fatalf("expected magi file at %s: %v", p, rErr)
		}
		firstLine := strings.SplitN(string(rawMagi), "\n", 2)[0]
		if !strings.Contains(firstLine, repoRoot) || strings.Contains(firstLine, "CASE-87_solve") {
			t.Fatalf("expected %s line 1 workdir rewritten to %q, got %s", p, repoRoot, firstLine)
		}
	}
}

func TestNativeRPC_CrossCwdResumeFallback(t *testing.T) {
	t.Parallel()
	// 1. Codex: thread/resume fails on cross-cwd transition -> falls back to thread/start.
	{
		pr, pw, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer pr.Close()
		defer pw.Close()
		frames := make(chan rpcMessage, 8)
		go func() {
			dec := json.NewDecoder(pr)
			for {
				var req struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				if err := dec.Decode(&req); err != nil {
					return
				}
				switch req.Method {
				case "initialize":
					frames <- rpcMessage{ID: req.ID, Result: json.RawMessage(`{}`)}
				case "thread/resume":
					frames <- rpcMessage{ID: req.ID, Error: &struct {
						Message string `json:"message"`
					}{Message: "thread workspace mismatch"}}
				case "thread/start":
					frames <- rpcMessage{ID: req.ID, Result: json.RawMessage(`{"thread":{"id":"thread-fresh-2"}}`)}
				}
			}
		}()
		rpc := &nativeRPC{input: json.NewEncoder(pw), frames: frames}
		got, err := rpc.codexSession(context.Background(), "/repo/root", "thread-old-cell", true, nil)
		if err != nil || got != "thread-fresh-2" {
			t.Fatalf("codexSession cross-cwd fallback got (%q, %v), want thread-fresh-2", got, err)
		}
	}

	// 2. Agy ACP: session/load fails on cross-cwd transition -> falls back to session/new.
	{
		pr, pw, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer pr.Close()
		defer pw.Close()
		frames := make(chan rpcMessage, 8)
		go func() {
			dec := json.NewDecoder(pr)
			for {
				var req struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				if err := dec.Decode(&req); err != nil {
					return
				}
				switch req.Method {
				case "initialize":
					frames <- rpcMessage{ID: req.ID, Result: json.RawMessage(`{}`)}
				case "session/load":
					frames <- rpcMessage{ID: req.ID, Error: &struct {
						Message string `json:"message"`
					}{Message: "session not found for directory"}}
				case "session/new":
					frames <- rpcMessage{ID: req.ID, Result: json.RawMessage(`{"sessionId":"acp-fresh-2"}`)}
				}
			}
		}()
		rpc := &nativeRPC{input: json.NewEncoder(pw), frames: frames}
		got, err := rpc.acpSession(context.Background(), "/repo/root", "acp-old-cell", true, nil, &peerMCP{})
		if err != nil || got != "acp-fresh-2" {
			t.Fatalf("acpSession cross-cwd fallback got (%q, %v), want acp-fresh-2", got, err)
		}
	}
}

func TestPrepareSessionHomeForCwd_MagiRejectsHeaderlessTailFileAndPreservesValidSession(t *testing.T) {
	t.Parallel()
	sessionHome := t.TempDir()
	base := evalOrAbs(t.TempDir())
	oldDir := filepath.Join(base, "old-cwd")
	newDir := filepath.Join(base, "new-cwd")
	for _, d := range []string{oldDir, newDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	const nativeID = "s_magi_header_guard_288"
	projRoot := filepath.Join(sessionHome, ".magi-data", "projects")
	validPath := filepath.Join(projRoot, encodeSessionWorkdirHyphen(oldDir), nativeID+".jsonl")
	tailPath := filepath.Join(projRoot, encodeSessionWorkdirHyphen(newDir), nativeID+".jsonl")
	for _, p := range []string{validPath, tailPath} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	// Valid session file with seq 1..100 starting with session.created header.
	validContent := `{"seq":1,"sessionId":"` + nativeID + `","type":"session.created","data":{"workdir":` + mustJSON(t, oldDir) + `}}` + "\n" +
		`{"seq":100,"sessionId":"` + nativeID + `","type":"part.appended","data":{"text":"valid-history-seq-100"}}` + "\n"
	if err := os.WriteFile(validPath, []byte(validContent), 0o600); err != nil {
		t.Fatal(err)
	}

	// Corrupt/headerless tail file with higher seq (101..105) starting with part.appended (no session.created!).
	tailContent := `{"seq":101,"sessionId":"` + nativeID + `","type":"part.appended","data":{"text":"orphan-tail-101"}}` + "\n" +
		`{"seq":105,"sessionId":"` + nativeID + `","type":"council.verdict","data":{"text":"orphan-tail-105"}}` + "\n"
	if err := os.WriteFile(tailPath, []byte(tailContent), 0o600); err != nil {
		t.Fatal(err)
	}
	writePersistedNativeSessionID(sessionHome, "magi", nativeID, oldDir)

	// Relocating to newDir must choose validPath (seq 1..100), rewrite workdir=newDir,
	// overwrite the corrupt tail at tailPath, and never select the headerless tail file!
	gotID, err := prepareSessionHomeForCwd(sessionHome, "magi", newDir)
	if err != nil || gotID != nativeID {
		t.Fatalf("prepareSessionHomeForCwd got (%q, %v), want %q", gotID, err, nativeID)
	}
	raw, err := os.ReadFile(tailPath)
	if err != nil {
		t.Fatalf("read canonical target: %v", err)
	}
	if !strings.Contains(string(raw), "valid-history-seq-100") || strings.Contains(string(raw), "orphan-tail-105") {
		t.Fatalf("expected valid session preserved instead of headerless tail, got:\n%s", string(raw))
	}
	if err := verifyMagiSessionFileWorkdir(tailPath, newDir); err != nil {
		t.Fatalf("expected valid session.created header with workdir=%q: %v", newDir, err)
	}
	matches, _ := filepath.Glob(filepath.Join(projRoot, "*", nativeID+".jsonl"))
	if len(matches) != 1 || matches[0] != tailPath {
		t.Fatalf("expected single canonical file at %s, got %v", tailPath, matches)
	}
}

func TestPrepareSessionHomeForCwd_MagiFailsClosedWhenOnlyHeaderlessTailExists(t *testing.T) {
	t.Parallel()
	sessionHome := t.TempDir()
	base := evalOrAbs(t.TempDir())
	oldDir := filepath.Join(base, "old-cwd")
	newDir := filepath.Join(base, "new-cwd")
	for _, d := range []string{oldDir, newDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	const nativeID = "s_magi_tail_only_288"
	projRoot := filepath.Join(sessionHome, ".magi-data", "projects")
	tailPath := filepath.Join(projRoot, encodeSessionWorkdirHyphen(oldDir), nativeID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(tailPath), 0o700); err != nil {
		t.Fatal(err)
	}
	tailContent := `{"seq":7258,"sessionId":"` + nativeID + `","type":"part.appended","data":{"text":"orphan-only"}}` + "\n"
	if err := os.WriteFile(tailPath, []byte(tailContent), 0o600); err != nil {
		t.Fatal(err)
	}
	writePersistedNativeSessionID(sessionHome, "magi", nativeID, oldDir)

	id, err := prepareSessionHomeForCwd(sessionHome, "magi", newDir)
	if err == nil || id != "" {
		t.Fatalf("expected fail-closed error when only headerless tail exists, got id=%q err=%v", id, err)
	}
	// Corrupt file must NOT be silently deleted when no valid copy exists.
	if raw, rErr := os.ReadFile(tailPath); rErr != nil || string(raw) != tailContent {
		t.Fatalf("expected existing file preserved on fail-closed error, err=%v raw=%q", rErr, string(raw))
	}
}

func TestPeekNativeSessionIDForCwd_MagiDoesNotMutateOrDeleteBeforeLock(t *testing.T) {
	t.Parallel()
	sessionHome := t.TempDir()
	base := evalOrAbs(t.TempDir())
	oldDir := filepath.Join(base, "old-cwd")
	newDir := filepath.Join(base, "new-cwd")
	for _, d := range []string{oldDir, newDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	const nativeID = "s_magi_peek_288"
	projRoot := filepath.Join(sessionHome, ".magi-data", "projects")
	oldPath := filepath.Join(projRoot, encodeSessionWorkdirHyphen(oldDir), nativeID+".jsonl")
	newPath := filepath.Join(projRoot, encodeSessionWorkdirHyphen(newDir), nativeID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(oldPath), 0o700); err != nil {
		t.Fatal(err)
	}
	validContent := `{"seq":1,"sessionId":"` + nativeID + `","type":"session.created","data":{"workdir":` + mustJSON(t, oldDir) + `}}` + "\n"
	if err := os.WriteFile(oldPath, []byte(validContent), 0o600); err != nil {
		t.Fatal(err)
	}
	writePersistedNativeSessionID(sessionHome, "magi", nativeID, oldDir)

	gotID, err := peekNativeSessionIDForCwd(sessionHome, "magi", newDir)
	if err != nil || gotID != nativeID {
		t.Fatalf("peekNativeSessionIDForCwd got (%q, %v), want %q", gotID, err, nativeID)
	}
	// Must NOT delete oldPath or create newPath before acquiring .nerv-worker.lock!
	if !fileIsRegular(oldPath) {
		t.Fatalf("peekNativeSessionIDForCwd must not delete active old session file %s", oldPath)
	}
	if fileIsRegular(newPath) {
		t.Fatalf("peekNativeSessionIDForCwd must not relocate session file %s before lock", newPath)
	}
}
