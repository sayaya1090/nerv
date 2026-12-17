package delegate

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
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
		return syncMagiSessionHomeForCwd(sessionHome, binding.NativeSessionID, boundCwd, targetCwd, cwdChanged)
	default:
		return binding.NativeSessionID, nil
	}
}

func readPersistedNativeSessionIDForCwd(sessionHome, harness, cwd string) string {
	id, _ := prepareSessionHomeForCwd(sessionHome, harness, cwd)
	return id
}

// peekNativeSessionIDForCwd resolves the resumable native session ID without mutating or deleting
// any session files on disk. Used before acquiring the exclusive worker lock / retiring a live
// resident worker so stale copies are never unlinked while an active daemon is still writing.
func peekNativeSessionIDForCwd(sessionHome, harness, cwd string) (string, error) {
	binding, err := loadNativeSessionBinding(sessionHome, harness)
	if err != nil || binding.NativeSessionID == "" {
		return "", err
	}
	if harness != "magi" {
		return prepareSessionHomeForCwd(sessionHome, harness, cwd)
	}
	targetCwd := evalOrAbs(cwd)
	if targetCwd == "" {
		return binding.NativeSessionID, nil
	}
	boundCwd := evalOrAbs(binding.Cwd)
	cwdChanged := boundCwd != "" && boundCwd != targetCwd
	candidates := collectMagiSessionCandidates(sessionHome, binding.NativeSessionID, boundCwd, targetCwd)
	if len(candidates) == 0 {
		if cwdChanged {
			return "", nil
		}
		return binding.NativeSessionID, nil
	}
	if pickNewestMagiSessionFile(candidates) == "" {
		return "", fmt.Errorf("magi session %q has no valid session.created header across %d file(s)", binding.NativeSessionID, len(candidates))
	}
	return binding.NativeSessionID, nil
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

func collectMagiSessionCandidates(sessionHome, nativeID, boundCwd, targetCwd string) []string {
	magiRoot := filepath.Join(sessionHome, ".magi-data")
	projRoot := filepath.Join(magiRoot, "projects")
	dst := filepath.Join(projRoot, encodeSessionWorkdirHyphen(targetCwd), nativeID+".jsonl")
	shared := filepath.Join(magiRoot, "sessions", nativeID+".jsonl")

	allProjectCopies, _ := filepath.Glob(filepath.Join(projRoot, "*", nativeID+".jsonl"))
	candidates := make([]string, 0, len(allProjectCopies)+2)
	seen := make(map[string]bool, len(allProjectCopies)+2)
	addCand := func(p string) {
		if p != "" && !seen[p] && fileIsRegular(p) {
			seen[p] = true
			candidates = append(candidates, p)
		}
	}
	addCand(dst)
	if boundCwd != "" {
		addCand(filepath.Join(projRoot, encodeSessionWorkdirHyphen(boundCwd), nativeID+".jsonl"))
	}
	for _, p := range allProjectCopies {
		addCand(p)
	}
	addCand(shared)
	return candidates
}

func syncMagiSessionHomeForCwd(sessionHome, nativeID, boundCwd, targetCwd string, cwdChanged bool) (string, error) {
	magiRoot := filepath.Join(sessionHome, ".magi-data")
	projRoot := filepath.Join(magiRoot, "projects")
	dst := filepath.Join(projRoot, encodeSessionWorkdirHyphen(targetCwd), nativeID+".jsonl")
	shared := filepath.Join(magiRoot, "sessions", nativeID+".jsonl")

	candidates := collectMagiSessionCandidates(sessionHome, nativeID, boundCwd, targetCwd)
	if len(candidates) == 0 {
		if cwdChanged {
			return "", nil
		}
		return nativeID, nil
	}

	best := pickNewestMagiSessionFile(candidates)
	if best == "" {
		return "", fmt.Errorf("magi session %q has no valid session.created header across %d candidate file(s); refusing to overwrite or delete", nativeID, len(candidates))
	}

	// Ensure dst contains the newest valid history with session.created.data.workdir == targetCwd.
	if best != dst {
		if !copyMagiSessionRewritingWorkdir(best, dst, targetCwd) {
			return "", fmt.Errorf("failed to relocate magi session %q from %s to %s (original preserved)", nativeID, best, dst)
		}
	} else {
		if err := ensureMagiSessionWorkdirStrict(dst, targetCwd); err != nil {
			return "", fmt.Errorf("failed to align magi session %q workdir at %s: %w", nativeID, dst, err)
		}
	}

	// Strictly verify dst has a valid session.created header with workdir == targetCwd
	// before removing any duplicate project copies or orphan tail files.
	if err := verifyMagiSessionFileWorkdir(dst, targetCwd); err != nil {
		return "", fmt.Errorf("magi session %q workdir verification failed at %s: %w", nativeID, dst, err)
	}

	// Keep legacy shared sessions/<id>.jsonl synchronized if it already exists, so any reader
	// referencing it also observes targetCwd and the newest history.
	if fileIsRegular(shared) {
		if !copyMagiSessionRewritingWorkdir(dst, shared, targetCwd) {
			return "", fmt.Errorf("failed to sync magi shared session %q to %s", nativeID, shared)
		}
	}

	// Remove all other duplicate project copies (including orphan headerless tail files) of nativeID
	// so Magi's directory-order JSONL index deterministically resolves to dst.
	for _, p := range candidates {
		if p == dst || p == shared {
			continue
		}
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return "", fmt.Errorf("failed to remove stale magi session copy %s: %w", p, err)
		}
	}

	writePersistedNativeSessionID(sessionHome, "magi", nativeID, targetCwd)
	return nativeID, nil
}

type magiSessionFileRank struct {
	hasValidHeader bool
	maxSeq         int64
	lines          int
	modTime        time.Time
	size           int64
}

func isValidMagiSessionCreatedHeader(line []byte) bool {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return false
	}
	var doc map[string]any
	if err := json.Unmarshal(trimmed, &doc); err != nil {
		return false
	}
	t, _ := doc["type"].(string)
	if t != "session.created" {
		return false
	}
	_, ok := doc["data"].(map[string]any)
	return ok
}

func inspectMagiSessionFile(path string) (magiSessionFileRank, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return magiSessionFileRank{}, false
	}
	f, err := os.Open(path)
	if err != nil {
		return magiSessionFileRank{}, false
	}
	defer f.Close()
	rank := magiSessionFileRank{
		modTime: info.ModTime(),
		size:    info.Size(),
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	sawFirstNonEmpty := false
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		if !sawFirstNonEmpty {
			sawFirstNonEmpty = true
			if !isValidMagiSessionCreatedHeader(line) {
				// Reject headerless/corrupt tail files so they can never outrank or overwrite a valid session.
				return magiSessionFileRank{}, false
			}
			rank.hasValidHeader = true
		}
		rank.lines++
		var ev struct {
			Seq int64 `json:"seq"`
		}
		if json.Unmarshal(line, &ev) == nil && ev.Seq > rank.maxSeq {
			rank.maxSeq = ev.Seq
		}
	}
	if !rank.hasValidHeader {
		return magiSessionFileRank{}, false
	}
	return rank, true
}

func magiRankBetter(a, b magiSessionFileRank) bool {
	if a.maxSeq != b.maxSeq {
		return a.maxSeq > b.maxSeq
	}
	if a.lines != b.lines {
		return a.lines > b.lines
	}
	if !a.modTime.Equal(b.modTime) {
		return a.modTime.After(b.modTime)
	}
	return a.size > b.size
}

func pickNewestMagiSessionFile(candidates []string) string {
	var best string
	var bestRank magiSessionFileRank
	for _, c := range candidates {
		rank, ok := inspectMagiSessionFile(c)
		if !ok {
			continue
		}
		if best == "" || magiRankBetter(rank, bestRank) {
			best = c
			bestRank = rank
		}
	}
	return best
}

func ensureMagiSessionWorkdirStrict(path, targetCwd string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	r := bufio.NewReader(f)
	first, rErr := r.ReadBytes('\n')
	_ = f.Close()
	if rErr != nil && rErr != io.EOF {
		return rErr
	}
	if _, changed := rewriteMagiSessionCreatedWorkdir(first, targetCwd); !changed {
		return nil
	}
	if !copyMagiSessionRewritingWorkdir(path, path, targetCwd) {
		return fmt.Errorf("rewrite workdir failed for %s", path)
	}
	return nil
}

func verifyMagiSessionFileWorkdir(path, expectedCwd string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	first, rErr := r.ReadBytes('\n')
	if rErr != nil && rErr != io.EOF {
		return rErr
	}
	trimmed := bytes.TrimSpace(first)
	if len(trimmed) == 0 {
		return fmt.Errorf("empty magi session file %s (missing session.created header)", path)
	}
	var doc map[string]any
	if err := json.Unmarshal(trimmed, &doc); err != nil {
		return fmt.Errorf("invalid JSON header in %s: %w", path, err)
	}
	if t, _ := doc["type"].(string); t != "session.created" {
		return fmt.Errorf("invalid magi session header type %q in %s (want session.created)", t, path)
	}
	data, ok := doc["data"].(map[string]any)
	if !ok {
		return fmt.Errorf("missing data object in session.created header in %s", path)
	}
	cur, _ := data["workdir"].(string)
	if strings.TrimSpace(cur) == "" {
		return fmt.Errorf("missing workdir in session.created header in %s", path)
	}
	if evalOrAbs(cur) != evalOrAbs(expectedCwd) {
		return fmt.Errorf("session.created workdir=%q does not match expected %q", cur, expectedCwd)
	}
	return nil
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
	if !isValidMagiSessionCreatedHeader(first) {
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
