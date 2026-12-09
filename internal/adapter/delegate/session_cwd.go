package delegate

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func encodeSessionWorkdirHyphen(workdir string) string {
	var b strings.Builder
	for _, r := range workdir {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	if b.Len() == 0 {
		return "-"
	}
	return b.String()
}

func encodeClaudeWorkdirHyphen(workdir string) string {
	var b strings.Builder
	for _, r := range workdir {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	if b.Len() == 0 {
		return "-"
	}
	return b.String()
}

// prepareSessionHomeForCwd ensures a persisted native session bound in sessionHome
// is aligned with targetCwd before resuming. For project-path-scoped harnesses
// (Claude Code and Magi), when a seat first runs in one directory (e.g. repo root
// during Consult) and later runs in a case worktree cell (or vice versa), it syncs
// the latest session JSONL into the target cwd's project directory (rewriting Magi's
// session.created workdir) and updates .nerv-session-binding.json's cwd.
//
// If the binding explicitly points to a different cwd and no migratable session file
// exists in sessionHome, it returns an empty native session ID so the harness starts
// cleanly instead of failing with a cross-workspace resume error.
func prepareSessionHomeForCwd(sessionHome, harness, cwd string) (string, error) {
	binding, err := loadNativeSessionBinding(sessionHome, harness)
	if err != nil || binding.NativeSessionID == "" {
		return "", err
	}
	if harness != "claude" && harness != "magi" {
		return binding.NativeSessionID, nil
	}
	targetCwd := evalOrAbs(cwd)
	if targetCwd == "" {
		return binding.NativeSessionID, nil
	}
	boundCwd := evalOrAbs(binding.Cwd)
	cwdChanged := boundCwd != "" && boundCwd != targetCwd

	switch harness {
	case "claude":
		return syncClaudeSessionHomeForCwd(sessionHome, binding.NativeSessionID, boundCwd, targetCwd, cwdChanged), nil
	case "magi":
		return syncMagiSessionHomeForCwd(sessionHome, binding.NativeSessionID, boundCwd, targetCwd, cwdChanged), nil
	default:
		return binding.NativeSessionID, nil
	}
}

func readPersistedNativeSessionIDForCwd(sessionHome, harness, cwd string) string {
	id, _ := prepareSessionHomeForCwd(sessionHome, harness, cwd)
	return id
}

func syncClaudeSessionHomeForCwd(sessionHome, nativeID, boundCwd, targetCwd string, cwdChanged bool) string {
	projRoot := filepath.Join(sessionHome, ".claude", "projects")
	primaryEnc := encodeClaudeWorkdirHyphen(targetCwd)
	altEnc := encodeSessionWorkdirHyphen(targetCwd)
	primaryDst := filepath.Join(projRoot, primaryEnc, nativeID+".jsonl")
	altDst := ""
	if altEnc != primaryEnc {
		altDst = filepath.Join(projRoot, altEnc, nativeID+".jsonl")
	}

	hasTarget := fileIsRegular(primaryDst) || (altDst != "" && fileIsRegular(altDst))
	if !cwdChanged && hasTarget {
		ensureClaudeAlias(primaryDst, altDst)
		return nativeID
	}

	src := findClaudeSessionSource(projRoot, nativeID, boundCwd, primaryDst, altDst)
	if src != "" {
		if copyFileAtomic(src, primaryDst, 0o600) {
			if altDst != "" {
				linkOrCopyFileAtomic(primaryDst, altDst, 0o600)
			}
			writePersistedNativeSessionID(sessionHome, "claude", nativeID, targetCwd)
			return nativeID
		}
	}
	if hasTarget {
		ensureClaudeAlias(primaryDst, altDst)
		writePersistedNativeSessionID(sessionHome, "claude", nativeID, targetCwd)
		return nativeID
	}
	if cwdChanged {
		return ""
	}
	return nativeID
}

func ensureClaudeAlias(primaryDst, altDst string) {
	if altDst == "" {
		return
	}
	hasPrimary := fileIsRegular(primaryDst)
	hasAlt := fileIsRegular(altDst)
	if hasPrimary && !hasAlt {
		linkOrCopyFileAtomic(primaryDst, altDst, 0o600)
	} else if !hasPrimary && hasAlt {
		linkOrCopyFileAtomic(altDst, primaryDst, 0o600)
	}
}

func findClaudeSessionSource(projRoot, nativeID, boundCwd, primaryDst, altDst string) string {
	if boundCwd != "" {
		for _, enc := range []string{encodeClaudeWorkdirHyphen(boundCwd), encodeSessionWorkdirHyphen(boundCwd)} {
			cand := filepath.Join(projRoot, enc, nativeID+".jsonl")
			if cand != primaryDst && cand != altDst && fileIsRegular(cand) {
				return cand
			}
		}
	}
	matches, _ := filepath.Glob(filepath.Join(projRoot, "*", nativeID+".jsonl"))
	return pickNewestRegularFile(matches, primaryDst, altDst)
}

func syncMagiSessionHomeForCwd(sessionHome, nativeID, boundCwd, targetCwd string, cwdChanged bool) string {
	magiRoot := filepath.Join(sessionHome, ".magi-data")
	projRoot := filepath.Join(magiRoot, "projects")
	dst := filepath.Join(projRoot, encodeSessionWorkdirHyphen(targetCwd), nativeID+".jsonl")
	shared := filepath.Join(magiRoot, "sessions", nativeID+".jsonl")

	hasTarget := fileIsRegular(dst)
	if !cwdChanged && hasTarget {
		ensureMagiSessionWorkdir(dst, targetCwd)
		if fileIsRegular(shared) {
			ensureMagiSessionWorkdir(shared, targetCwd)
		}
		return nativeID
	}

	src := findMagiSessionSource(magiRoot, projRoot, nativeID, boundCwd, dst)
	if src != "" {
		if copyMagiSessionRewritingWorkdir(src, dst, targetCwd) {
			if fileIsRegular(shared) {
				if src != shared {
					_ = copyMagiSessionRewritingWorkdir(src, shared, targetCwd)
				} else {
					ensureMagiSessionWorkdir(shared, targetCwd)
				}
			}
			writePersistedNativeSessionID(sessionHome, "magi", nativeID, targetCwd)
			return nativeID
		}
	}
	if hasTarget {
		ensureMagiSessionWorkdir(dst, targetCwd)
		if fileIsRegular(shared) {
			ensureMagiSessionWorkdir(shared, targetCwd)
		}
		writePersistedNativeSessionID(sessionHome, "magi", nativeID, targetCwd)
		return nativeID
	}
	if cwdChanged {
		return ""
	}
	return nativeID
}

func findMagiSessionSource(magiRoot, projRoot, nativeID, boundCwd, dst string) string {
	if boundCwd != "" {
		cand := filepath.Join(projRoot, encodeSessionWorkdirHyphen(boundCwd), nativeID+".jsonl")
		if cand != dst && fileIsRegular(cand) {
			return cand
		}
	}
	matches, _ := filepath.Glob(filepath.Join(projRoot, "*", nativeID+".jsonl"))
	shared := filepath.Join(magiRoot, "sessions", nativeID+".jsonl")
	if fileIsRegular(shared) {
		matches = append(matches, shared)
	}
	return pickNewestRegularFile(matches, dst, "")
}

func pickNewestRegularFile(candidates []string, excludeA, excludeB string) string {
	var best string
	var bestMod time.Time
	for _, c := range candidates {
		if c == "" || c == excludeA || c == excludeB {
			continue
		}
		info, err := os.Stat(c)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if best == "" || info.ModTime().After(bestMod) {
			best = c
			bestMod = info.ModTime()
		}
	}
	return best
}

func fileIsRegular(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func copyFileAtomic(src, dst string, perm os.FileMode) bool {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return false
	}
	in, err := os.Open(src)
	if err != nil {
		return false
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".nerv-sess-sync-*")
	if err != nil {
		return false
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return false
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return false
	}
	if err := tmp.Close(); err != nil {
		return false
	}
	return os.Rename(tmp.Name(), dst) == nil
}

func linkOrCopyFileAtomic(src, dst string, perm os.FileMode) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return
	}
	_ = os.Remove(dst)
	if os.Link(src, dst) == nil {
		return
	}
	_ = copyFileAtomic(src, dst, perm)
}

func ensureMagiSessionWorkdir(path, targetCwd string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	r := bufio.NewReader(f)
	first, rErr := r.ReadBytes('\n')
	_ = f.Close()
	if rErr != nil && rErr != io.EOF {
		return
	}
	if _, changed := rewriteMagiSessionCreatedWorkdir(first, targetCwd); !changed {
		return
	}
	_ = copyMagiSessionRewritingWorkdir(path, path, targetCwd)
}

func copyMagiSessionRewritingWorkdir(src, dst, targetCwd string) bool {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return false
	}
	in, err := os.Open(src)
	if err != nil {
		return false
	}
	defer in.Close()
	r := bufio.NewReader(in)
	first, rErr := r.ReadBytes('\n')
	if rErr != nil && rErr != io.EOF {
		return false
	}
	rewritten, _ := rewriteMagiSessionCreatedWorkdir(first, targetCwd)
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".nerv-magi-sync-*")
	if err != nil {
		return false
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(rewritten); err != nil {
		_ = tmp.Close()
		return false
	}
	if rErr != io.EOF {
		if _, err := io.Copy(tmp, r); err != nil {
			_ = tmp.Close()
			return false
		}
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return false
	}
	if err := tmp.Close(); err != nil {
		return false
	}
	return os.Rename(tmp.Name(), dst) == nil
}

func rewriteMagiSessionCreatedWorkdir(line []byte, effWorkdir string) ([]byte, bool) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return line, false
	}
	var doc map[string]any
	if err := json.Unmarshal(trimmed, &doc); err != nil {
		return line, false
	}
	if t, _ := doc["type"].(string); t != "session.created" {
		return line, false
	}
	data, ok := doc["data"].(map[string]any)
	if !ok {
		return line, false
	}
	cur, _ := data["workdir"].(string)
	if cur == effWorkdir {
		return line, false
	}
	data["workdir"] = effWorkdir
	delete(data, "project")
	doc["data"] = data
	out, err := json.Marshal(doc)
	if err != nil {
		return line, false
	}
	return append(out, '\n'), true
}
