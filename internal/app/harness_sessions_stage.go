package app

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func safeSessionHomeSegment(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range trimmed {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	clean := strings.Trim(b.String(), ".")
	if clean == "" || len(clean) > 96 {
		sum := sha256.Sum256([]byte(trimmed))
		return hex.EncodeToString(sum[:12])
	}
	return clean
}

func (s *Service) resolveSeatSessionHomeDir(st archetype.Seat) string {
	if strings.TrimSpace(s.stateRoot) == "" || !st.Zone.Valid() {
		return ""
	}
	sSeat := safeSessionHomeSegment(st.SeatID)
	sHarn := safeSessionHomeSegment(strings.ToLower(strings.TrimSpace(st.Delegate)))
	if sSeat == "" || sHarn == "" {
		return ""
	}
	absState := canonicalRepoPath(s.stateRoot)
	if absState == "" {
		return ""
	}
	return filepath.Join(absState, "session-homes", string(st.Zone), sHarn+"-"+sSeat)
}

func (s *Service) resolveSeatSessionHome(st archetype.Seat, sessionID string) string {
	base := s.resolveSeatSessionHomeDir(st)
	if base == "" {
		return ""
	}
	sSess := safeSessionHomeSegment(sessionID)
	if sSess == "" {
		return ""
	}
	return filepath.Join(base, sSess)
}

func writeAtomicFileCopy(srcPath, dstPath string, perm os.FileMode) error {
	raw, err := os.ReadFile(srcPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return err
	}
	if perm == 0 {
		perm = 0o600
	}
	tmp := fmt.Sprintf("%s.nerv.%d.tmp", dstPath, time.Now().UnixNano())
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, wErr := f.Write(raw); wErr != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return wErr
	}
	if sErr := f.Sync(); sErr != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return sErr
	}
	if cErr := f.Close(); cErr != nil {
		_ = os.Remove(tmp)
		return cErr
	}
	if rErr := os.Rename(tmp, dstPath); rErr != nil {
		_ = os.Remove(tmp)
		return rErr
	}
	return nil
}

// Import a host file once. After import the local harness owns its continuation.
func importSessionFile(host, local string) bool {
	if info, err := os.Stat(local); err == nil {
		return info.Mode().IsRegular()
	}
	return writeAtomicFileCopy(host, local, 0600) == nil
}

// Append only when the current host file is an exact prefix of the local log.
// O_APPEND also preserves external writes made after the prefix check.
// stageMagiSessionForWorkdir copies a host Magi JSONL session into a session worktree's
// projects directory and rewrites line 1's session.created workdir to effWorkdir so Magi's
// daemon workspace check accepts resume inside the isolated worktree.
func stageMagiSessionForWorkdir(host, local, effWorkdir string) bool {
	if _, err := os.Stat(local); err == nil {
		// Already staged: check if line 1 already has effWorkdir; if so, preserve local continuation!
		if f, oErr := os.Open(local); oErr == nil {
			r := bufio.NewReader(f)
			first, _ := r.ReadBytes('\n')
			_ = f.Close()
			if rewritten, changed := rewriteMagiCreatedWorkdir(first, effWorkdir); !changed {
				return true
			} else if len(rewritten) > 0 {
				return rewriteFirstLineInPlace(local, rewritten)
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(local), 0o700); err != nil {
		return false
	}
	src, err := os.Open(host)
	if err != nil {
		return false
	}
	defer src.Close()
	r := bufio.NewReader(src)
	first, rErr := r.ReadBytes('\n')
	if rErr != nil && rErr != io.EOF {
		return false
	}
	rewritten, _ := rewriteMagiCreatedWorkdir(first, effWorkdir)
	tmp, err := os.CreateTemp(filepath.Dir(local), ".magi-stage-*")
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
	if err := tmp.Close(); err != nil {
		return false
	}
	return os.Rename(tmp.Name(), local) == nil
}

func rewriteFirstLineInPlace(path string, newFirstLine []byte) bool {
	src, err := os.Open(path)
	if err != nil {
		return false
	}
	defer src.Close()
	r := bufio.NewReader(src)
	if _, err := r.ReadBytes('\n'); err != nil && err != io.EOF {
		return false
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".magi-rewrite-*")
	if err != nil {
		return false
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(newFirstLine); err != nil {
		_ = tmp.Close()
		return false
	}
	if _, err := io.Copy(tmp, r); err != nil {
		_ = tmp.Close()
		return false
	}
	if err := tmp.Close(); err != nil {
		return false
	}
	return os.Rename(tmp.Name(), path) == nil
}

func rewriteMagiCreatedWorkdir(line []byte, effWorkdir string) ([]byte, bool) {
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

func appendSessionSuffix(host, local string, before os.FileInfo) bool {
	dst, err := os.OpenFile(host, os.O_RDWR|os.O_APPEND|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return false
	}
	defer dst.Close()
	if syscall.Flock(int(dst.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return false
	}
	src, err := os.OpenFile(local, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return false
	}
	defer src.Close()
	a, err := dst.Stat()
	if err != nil || before == nil || !os.SameFile(before, a) || before.Size() != a.Size() || !before.ModTime().Equal(a.ModTime()) || !a.Mode().IsRegular() {
		return false
	}
	b, err := src.Stat()
	if err != nil || !b.Mode().IsRegular() || b.Size() <= a.Size() {
		return false
	}
	n := b.Size() - a.Size()
	if n > 64<<20 {
		return false
	}
	h1, h2 := sha256.New(), sha256.New()
	if _, err = io.CopyN(h1, dst, a.Size()); err != nil {
		return false
	}
	if _, err = io.CopyN(h2, src, a.Size()); err != nil || !bytes.Equal(h1.Sum(nil), h2.Sum(nil)) {
		return false
	}
	tail := make([]byte, n)
	if _, err = io.ReadFull(src, tail); err != nil || tail[len(tail)-1] != '\n' {
		return false
	}
	if current, err := dst.Stat(); err != nil || current.Size() != a.Size() {
		return false
	}
	written, err := dst.Write(tail)
	return err == nil && written == len(tail)
}

func writeSessionHomeBinding(sessionHome, harness, nativeID, cwd string) bool {
	if sessionHome == "" || strings.TrimSpace(nativeID) == "" {
		return false
	}
	if os.MkdirAll(sessionHome, 0o700) != nil {
		return false
	}
	raw, err := json.Marshal(struct {
		Harness         string `json:"harness"`
		NativeSessionID string `json:"native_session_id"`
		Cwd             string `json:"cwd,omitempty"`
	}{
		Harness:         harness,
		NativeSessionID: strings.TrimSpace(nativeID),
		Cwd:             canonicalRepoPath(cwd),
	})
	if err != nil {
		return false
	}
	dst := filepath.Join(sessionHome, ".nerv-session-binding.json")
	if current, e := os.ReadFile(dst); e == nil && bytes.Equal(raw, current) {
		return true
	}
	tmp, err := os.CreateTemp(sessionHome, ".nerv-binding-*")
	if err != nil {
		return false
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(raw)
	if closeErr := tmp.Close(); err != nil || closeErr != nil {
		return false
	}
	return os.Rename(tmp.Name(), dst) == nil
}

func (s *Service) invalidateHarnessSessionCaches(delegateName, repoPath string, hostPaths ...string) {
	s.harnessSessMu.Lock()
	defer s.harnessSessMu.Unlock()
	delete(s.harnessListCache, delegateName+"\x00"+repoPath)
	for _, p := range hostPaths {
		if p != "" {
			delete(s.harnessFileCache, p)
		}
	}
}

// StageExistingHarnessSession imports repository-scoped native sessions into the
// seat home. JSONL sessions can publish a compatible suffix after a successful turn.
func (s *Service) StageExistingHarnessSession(ctx context.Context, st archetype.Seat, sessionID, workdir string) (bool, func()) {
	if st.Zone != zone.Secure {
		return false, nil
	}
	cleanSess := strings.TrimSpace(sessionID)
	if cleanSess == "" || cleanSess == "default" || !validSessionIDPattern.MatchString(cleanSess) {
		return false, nil
	}
	repoPath := s.seatHarnessProjectPath(st)
	if repoPath == "" {
		return false, nil
	}
	sessionHome := s.resolveSeatSessionHome(st, cleanSess)
	if sessionHome == "" {
		return false, nil
	}
	resolvedStart, err := archetype.ResolveStartDir(workdir, st.StartDir)
	if err != nil {
		return false, nil
	}
	effWorkdir := canonicalRepoPath(resolvedStart)
	if effWorkdir == "" {
		effWorkdir = repoPath
	}
	del := strings.ToLower(strings.TrimSpace(st.Delegate))

	if existing, err := os.ReadFile(filepath.Join(sessionHome, ".nerv-session-binding.json")); err == nil {
		var b struct {
			Harness         string `json:"harness"`
			NativeSessionID string `json:"native_session_id"`
			Cwd             string `json:"cwd"`
		}
		if json.Unmarshal(existing, &b) == nil && b.Harness == del && strings.TrimSpace(b.NativeSessionID) != "" {
			if boundCwd := canonicalRepoPath(b.Cwd); boundCwd != "" && boundCwd != effWorkdir {
				// Preserve the live session-home binding created in another cwd (e.g. a case cell)
				// so CLIDelegate migrates that newer continuation into effWorkdir instead of
				// clobbering it with an older host snapshot.
				return true, nil
			}
		}
	}

	stageLog := func(host, local string) (bool, func()) {
		before, err := os.Stat(host)
		if err != nil || !importSessionFile(host, local) || !writeSessionHomeBinding(sessionHome, del, cleanSess, effWorkdir) {
			return false, nil
		}
		return true, func() {
			candidates := []string{local}
			if del == "codex" {
				others, _ := filepath.Glob(filepath.Join(sessionHome, ".codex", "sessions", "*", "*", "*", "*"+cleanSess+".jsonl"))
				candidates = append(candidates, others...)
			}
			for _, path := range candidates {
				if appendSessionSuffix(host, path, before) {
					s.invalidateHarnessSessionCaches(del, repoPath, host)
					break
				}
			}
		}
	}
	switch del {
	case "magi":
		encRepo := encodeWorkdirHyphen(repoPath)
		var hostPath string
		for _, r := range s.magiDataRoots() {
			projCand := filepath.Join(r, "projects", encRepo, cleanSess+".jsonl")
			if _, err := os.Stat(projCand); err == nil {
				meta := s.inspectMagiSessionFile(projCand, cleanSess)
				if meta.valid && !meta.isChild && (meta.workdir == "" || canonicalRepoPath(meta.workdir) == repoPath) {
					hostPath = projCand
					break
				}
			}
			sharedCand := filepath.Join(r, "sessions", cleanSess+".jsonl")
			if _, err := os.Stat(sharedCand); err == nil {
				meta := s.inspectMagiSessionFile(sharedCand, cleanSess)
				if meta.valid && !meta.isChild && strings.TrimSpace(meta.workdir) != "" && canonicalRepoPath(meta.workdir) == repoPath {
					hostPath = sharedCand
					break
				}
			}
		}
		if hostPath == "" {
			return false, nil
		}
		sandboxPath := filepath.Join(sessionHome, ".magi-data", "projects", encodeWorkdirHyphen(effWorkdir), cleanSess+".jsonl")
		if effWorkdir != repoPath {
			if !stageMagiSessionForWorkdir(hostPath, sandboxPath, effWorkdir) || !writeSessionHomeBinding(sessionHome, del, cleanSess, effWorkdir) {
				return false, nil
			}
			return true, nil
		}
		return stageLog(hostPath, sandboxPath)

	case "claude":
		root := s.claudeConfigDir()
		if root == "" {
			return false, nil
		}
		hostPath := filepath.Join(root, "projects", encodeWorkdirHyphen(repoPath), cleanSess+".jsonl")
		meta := s.inspectClaudeSessionFile(hostPath, cleanSess)
		if !meta.valid || meta.isChild {
			return false, nil
		}
		sandboxPath := filepath.Join(sessionHome, ".claude", "projects", encodeWorkdirHyphen(effWorkdir), cleanSess+".jsonl")
		return stageLog(hostPath, sandboxPath)

	case "codex":
		cdxHome := s.codexHomeDir()
		if cdxHome == "" {
			return false, nil
		}
		matches, _ := filepath.Glob(filepath.Join(cdxHome, "sessions", "*", "*", "*", "*"+cleanSess+".jsonl"))
		var hostPath string
		for i := len(matches) - 1; i >= 0; i-- {
			meta := s.inspectCodexSessionFile(matches[i])
			if meta.valid && !meta.isChild && meta.sessionID == cleanSess && canonicalRepoPath(meta.workdir) == repoPath {
				hostPath = matches[i]
				break
			}
		}
		if hostPath == "" {
			return false, nil
		}
		rel, relErr := filepath.Rel(filepath.Join(cdxHome, "sessions"), hostPath)
		if relErr != nil || strings.HasPrefix(rel, "..") {
			rel = filepath.Join("2026", "01", "01", filepath.Base(hostPath))
		}
		sandboxPath := filepath.Join(sessionHome, ".codex", "sessions", rel)
		return stageLog(hostPath, sandboxPath)

	case "agy":
		if s.hasPersistedNativeConsultSession(st, cleanSess) {
			return true, nil
		}
		root := s.agyDataDir()
		if root == "" {
			return false, nil
		}
		dbPath := filepath.Join(root, "conversation_summaries.db")
		escapedID := strings.ReplaceAll(cleanSess, "'", "''")
		rawJSON, qErr := querySQLiteJSON(ctx, dbPath,
			"SELECT workspace_uris, parent_conversation_id, nesting_depth, killed FROM conversation_summaries WHERE conversation_id = '"+escapedID+"' LIMIT 1;")
		if qErr != nil || len(strings.TrimSpace(string(rawJSON))) == 0 {
			return false, nil
		}
		var rows []struct {
			WorkspaceURIs        string `json:"workspace_uris"`
			ParentConversationID string `json:"parent_conversation_id"`
			NestingDepth         int    `json:"nesting_depth"`
			Killed               int    `json:"killed"`
		}
		if json.Unmarshal(rawJSON, &rows) != nil || len(rows) == 0 {
			return false, nil
		}
		row := rows[0]
		if strings.TrimSpace(row.ParentConversationID) != "" || row.NestingDepth != 0 || row.Killed != 0 || !workspaceURIsMatchRepo(row.WorkspaceURIs, repoPath) {
			return false, nil
		}
		sbAgyRoot := filepath.Join(sessionHome, ".gemini", "antigravity-cli")
		hostConvDB := filepath.Join(root, "conversations", cleanSess+".db")
		sbConvDB := filepath.Join(sbAgyRoot, "conversations", cleanSess+".db")
		isSQLiteConv := true
		if _, stErr := os.Stat(hostConvDB); stErr != nil {
			hostConvDB = filepath.Join(root, "conversations", cleanSess+".pb")
			sbConvDB = filepath.Join(sbAgyRoot, "conversations", cleanSess+".pb")
			isSQLiteConv = false
		}
		hConvInfo, hErr := os.Stat(hostConvDB)
		if hErr != nil || !hConvInfo.Mode().IsRegular() {
			return false, nil
		}
		// Native AGY databases can be edited concurrently by a terminal process.
		// Keep the imported continuation in the seat home and never replace that live database.
		if _, err := os.Stat(sbConvDB); os.IsNotExist(err) {
			if isSQLiteConv {
				if backupSQLiteConvDB(ctx, hostConvDB, sbConvDB, 0600) != nil {
					return false, nil
				}
			} else if !importSessionFile(hostConvDB, sbConvDB) {
				return false, nil
			}
		}
		if isSQLiteConv {
			summaries := filepath.Join(sbAgyRoot, "conversation_summaries.db")
			if syncAgySummarySingleRow(ctx, dbPath, summaries, cleanSess, true) != nil {
				return false, nil
			}
		}
		for _, name := range []string{"transcript.jsonl", "transcript_full.jsonl"} {
			rel := filepath.Join("brain", cleanSess, ".system_generated", "logs", name)
			importSessionFile(filepath.Join(root, rel), filepath.Join(sbAgyRoot, rel))
		}
		return writeSessionHomeBinding(sessionHome, del, cleanSess, effWorkdir), nil
	}
	return false, nil
}

func backupSQLiteConvDB(ctx context.Context, srcDB, dstDB string, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dstDB), 0o700); err != nil {
		return err
	}
	if sqliteBin, err := exec.LookPath("sqlite3"); err == nil {
		escDst := strings.ReplaceAll(dstDB, "'", "''")
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cctx, sqliteBin, "-cmd", ".timeout 3000", srcDB, ".backup '"+escDst+"'")
		if cmd.Run() == nil {
			if perm != 0 {
				_ = os.Chmod(dstDB, perm)
			}
			return nil
		}
	}
	return writeAtomicFileCopy(srcDB, dstDB, perm)
}

func syncAgySummarySingleRow(ctx context.Context, srcSummariesDB, dstSummariesDB, convID string, ensureSchema bool) error {
	sqliteBin, err := exec.LookPath("sqlite3")
	if err != nil {
		return err
	}
	if _, sErr := os.Stat(srcSummariesDB); sErr != nil {
		return sErr
	}
	if err := os.MkdirAll(filepath.Dir(dstSummariesDB), 0o700); err != nil {
		return err
	}
	escSrc := strings.ReplaceAll(srcSummariesDB, "'", "''")
	escID := strings.ReplaceAll(convID, "'", "''")
	var sql strings.Builder
	if ensureSchema {
		sql.WriteString("CREATE TABLE IF NOT EXISTS `conversation_summaries` (`conversation_id` text,`title` text NOT NULL DEFAULT \"\",`preview` text NOT NULL DEFAULT \"\",`step_count` integer NOT NULL DEFAULT 0,`last_modified_time` datetime NOT NULL,`workspace_uris` text NOT NULL,`status` text NOT NULL DEFAULT \"\",`source` text NOT NULL DEFAULT \"\",`project_id` text NOT NULL DEFAULT \"\",`agent_name` text NOT NULL DEFAULT \"\",`parent_conversation_id` text NOT NULL DEFAULT \"\",`nesting_depth` integer NOT NULL DEFAULT 0,`battle_id` text NOT NULL DEFAULT \"\",`winning_conversation_id` text NOT NULL DEFAULT \"\",`not_fully_idle` numeric NOT NULL DEFAULT false,`killed` numeric NOT NULL DEFAULT false,`last_user_input_time` datetime NOT NULL,`last_user_input_step_index` integer NOT NULL DEFAULT -1,`app_data_dir` text NOT NULL DEFAULT \"\",`raw_summary` blob,`group_id` text NOT NULL DEFAULT \"\",PRIMARY KEY (`conversation_id`));")
	}
	fmt.Fprintf(&sql, "ATTACH DATABASE '%s' AS srcdb; INSERT OR REPLACE INTO main.conversation_summaries SELECT * FROM srcdb.conversation_summaries WHERE conversation_id = '%s'; DETACH DATABASE srcdb;", escSrc, escID)
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return exec.CommandContext(cctx, sqliteBin, "-cmd", ".timeout 3000", dstSummariesDB, sql.String()).Run()
}

// LoadSeatSessionTranscript returns combined `/resume` harness turns + NERV SeatInquiry turns for `(seatID, sessionID)`.
func (s *Service) LoadSeatSessionTranscript(ctx context.Context, readerZone zone.Zone, seatID, sessionID string) ([]SeatInquiry, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	cleanSeat := strings.TrimSpace(seatID)
	sessID, err := normalizeSeatSessionID(sessionID)
	if err != nil {
		return nil, err
	}
	seats, err := s.ListSeats(ctx, readerZone)
	if err != nil {
		return nil, err
	}
	st, ok := seats[cleanSeat]
	if !ok || (readerZone == zone.Open && st.Zone != zone.Open) {
		return nil, fmt.Errorf("seat %q is not provisioned", cleanSeat)
	}
	var nervInquiries []SeatInquiry
	type pendingMatch struct {
		question string
		used     bool
	}
	var nervQs []pendingMatch
	transcripts, err := s.ListSeatInquiries(ctx, readerZone)
	if err != nil {
		return nil, err
	}
	for _, inq := range transcripts[st.SeatID] {
		if inq.SessionID == sessID {
			nervInquiries = append(nervInquiries, inq)
			if qKey := strings.TrimSpace(inq.Question); qKey != "" && inq.Source == "delegate_consult" {
				nervQs = append(nervQs, pendingMatch{question: qKey})
			}
		}
	}
	var out []SeatInquiry
	if st.Zone == zone.Secure && sessID != "default" {
		harnessTurns := s.LoadHarnessSessionTurns(st, sessID, 25)
		keep := make([]bool, len(harnessTurns))
		for i := range keep {
			keep[i] = true
		}
		for i := len(harnessTurns) - 1; i >= 0; i-- {
			qFromLog := strings.TrimSpace(harnessTurns[i].Question)
			if idx := strings.Index(qFromLog, "[Read-only consultation]"); idx >= 0 {
				qFromLog = strings.TrimSpace(qFromLog[:idx])
			}
			if qFromLog == "" {
				continue
			}
			for j := len(nervQs) - 1; j >= 0; j-- {
				if !nervQs[j].used && (qFromLog == nervQs[j].question || strings.HasSuffix(qFromLog, "\n\n"+nervQs[j].question)) {
					nervQs[j].used = true
					keep[i] = false
					break
				}
			}
		}
		for i, ht := range harnessTurns {
			if keep[i] {
				out = append(out, ht)
			}
		}
	}
	out = append(out, nervInquiries...)
	return out, nil
}
