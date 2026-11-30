package app

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// SeatSessionSummary describes one resumable conversation session belonging to a Seat (either recorded by NERV
// or discovered from the underlying CLI harness's `/resume` store for the Seat's assigned project repository).
type SeatSessionSummary struct {
	SessionID    string `json:"session_id"`
	Title        string `json:"title,omitempty"`
	Preview      string `json:"preview,omitempty"`
	MatchSnippet string `json:"match_snippet,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
	Source       string `json:"source"` // "nerv" | "harness"
}

type cachedHarnessFileMeta struct {
	size      int64
	modNano   int64
	valid     bool
	sessionID string
	workdir   string
	title     string
	updatedAt string
	isChild   bool
}

type cachedHarnessSessionList struct {
	expiresAt time.Time
	items     []SeatSessionSummary
}

func canonicalRepoPath(p string) string {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." {
		return ""
	}
	if eval, err := filepath.EvalSymlinks(clean); err == nil && strings.TrimSpace(eval) != "" {
		return filepath.Clean(eval)
	}
	return clean
}

func (s *Service) seatRepoRootPath(st archetype.Seat) string {
	if st.Zone != zone.Secure {
		return ""
	}
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	if len(s.repos) == 0 {
		return ""
	}
	if rid := strings.TrimSpace(st.RepoID); rid != "" {
		return canonicalRepoPath(s.repos[rid])
	}
	if len(s.repos) == 1 {
		for _, p := range s.repos {
			return canonicalRepoPath(p)
		}
	}
	return ""
}

func compactOneLineTitle(raw string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if collapsed == "" {
		return ""
	}
	r := []rune(collapsed)
	if len(r) > maxRunes {
		return string(r[:maxRunes]) + "..."
	}
	return collapsed
}

func encodeWorkdirHyphen(workdir string) string {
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

// DiscoverHarnessSessions returns all top-level `/resume` sessions belonging to `st` and its assigned repository
// across supported native harnesses (`magi`, `codex`, `claude`, `agy`, `opencode`), sorted newest-first.
// SECURITY INVARIANT: strictly disabled for `open` zone seats or seats without a configured repository root.
func (s *Service) DiscoverHarnessSessions(ctx context.Context, st archetype.Seat) []SeatSessionSummary {
	if st.Zone != zone.Secure {
		return nil
	}
	repoPath := s.seatRepoRootPath(st)
	if repoPath == "" {
		return nil
	}
	del := strings.ToLower(strings.TrimSpace(st.Delegate))
	if del == "" {
		return nil
	}
	cacheKey := del + "\x00" + repoPath
	now := time.Now()

	s.harnessSessMu.Lock()
	if hit, ok := s.harnessListCache[cacheKey]; ok && now.Before(hit.expiresAt) {
		cloned := slices.Clone(hit.items)
		s.harnessSessMu.Unlock()
		return cloned
	}
	s.harnessSessMu.Unlock()

	var discovered []SeatSessionSummary
	switch del {
	case "magi":
		discovered = s.discoverMagiSessions(repoPath)
	case "codex":
		discovered = s.discoverCodexSessions(repoPath)
	case "claude":
		discovered = s.discoverClaudeSessions(repoPath)
	case "agy":
		discovered = s.discoverAgySessions(ctx, repoPath)
	case "opencode":
		discovered = s.discoverOpenCodeSessions(ctx, repoPath)
	}

	var sanitized []SeatSessionSummary
	seen := make(map[string]bool, len(discovered))
	for _, it := range discovered {
		sid := strings.TrimSpace(it.SessionID)
		if sid == "" || !validSessionIDPattern.MatchString(sid) || seen[sid] {
			continue
		}
		seen[sid] = true
		it.SessionID = sid
		it.Title = s.redactObservabilityText(compactOneLineTitle(it.Title, 72))
		it.Source = "harness"
		sanitized = append(sanitized, it)
	}
	slices.SortFunc(sanitized, func(a, b SeatSessionSummary) int {
		if a.UpdatedAt != b.UpdatedAt {
			return strings.Compare(b.UpdatedAt, a.UpdatedAt)
		}
		return strings.Compare(b.SessionID, a.SessionID)
	})
	if len(sanitized) > 500 {
		sanitized = sanitized[:500]
	}

	s.harnessSessMu.Lock()
	if len(s.harnessListCache) > 128 {
		clear(s.harnessListCache)
	}
	s.harnessListCache[cacheKey] = cachedHarnessSessionList{
		expiresAt: time.Now().Add(2 * time.Second),
		items:     slices.Clone(sanitized),
	}
	s.harnessSessMu.Unlock()
	return sanitized
}

func magiDataRoots() []string {
	var roots []string
	if d := strings.TrimSpace(os.Getenv("MAGI_DATA_DIR")); d != "" {
		roots = append(roots, d)
	}
	if cacheBase, err := os.UserCacheDir(); err == nil && strings.TrimSpace(cacheBase) != "" {
		roots = append(roots, filepath.Join(cacheBase, "magi"))
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		roots = append(roots, filepath.Join(home, ".magi"))
	}
	return roots
}

func (s *Service) discoverMagiSessions(repoPath string) []SeatSessionSummary {
	type magiScanDir struct {
		path   string
		shared bool
	}
	var candidateDirs []magiScanDir
	enc := encodeWorkdirHyphen(repoPath)
	for _, r := range magiDataRoots() {
		candidateDirs = append(candidateDirs,
			magiScanDir{path: filepath.Join(r, "projects", enc), shared: false},
			magiScanDir{path: filepath.Join(r, "sessions"), shared: true},
		)
	}
	var out []SeatSessionSummary
	for _, cd := range candidateDirs {
		ents, err := os.ReadDir(cd.path)
		if err != nil {
			continue
		}
		for _, de := range ents {
			if de.IsDir() || !strings.HasSuffix(de.Name(), ".jsonl") {
				continue
			}
			fullPath := filepath.Join(cd.path, de.Name())
			meta := s.inspectMagiSessionFile(fullPath, strings.TrimSuffix(de.Name(), ".jsonl"))
			if !meta.valid || meta.isChild {
				continue
			}
			if cd.shared {
				if strings.TrimSpace(meta.workdir) == "" || canonicalRepoPath(meta.workdir) != repoPath {
					continue
				}
			} else if meta.workdir != "" && canonicalRepoPath(meta.workdir) != repoPath {
				continue
			}
			out = append(out, SeatSessionSummary{
				SessionID: meta.sessionID,
				Title:     meta.title,
				UpdatedAt: meta.updatedAt,
				Source:    "harness",
			})
		}
	}
	return out
}

func (s *Service) inspectMagiSessionFile(path, fallbackID string) cachedHarnessFileMeta {
	fi, err := os.Stat(path)
	if err != nil {
		return cachedHarnessFileMeta{}
	}
	cacheKey := "magi\x00" + path
	s.harnessSessMu.Lock()
	if hit, ok := s.harnessFileCache[cacheKey]; ok && hit.size == fi.Size() && hit.modNano == fi.ModTime().UnixNano() {
		s.harnessSessMu.Unlock()
		return hit
	}
	s.harnessSessMu.Unlock()

	f, err := os.Open(path)
	if err != nil {
		return cachedHarnessFileMeta{}
	}
	defer f.Close()

	res := cachedHarnessFileMeta{
		size:      fi.Size(),
		modNano:   fi.ModTime().UnixNano(),
		sessionID: fallbackID,
		updatedAt: fi.ModTime().UTC().Format(time.RFC3339),
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	linesRead := 0
	for sc.Scan() && linesRead < 32 {
		linesRead++
		var ev struct {
			SessionID string          `json:"sessionId"`
			Type      string          `json:"type"`
			Data      json.RawMessage `json:"data"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		if ev.SessionID != "" {
			res.sessionID = ev.SessionID
		}
		switch ev.Type {
		case "session.created":
			res.valid = true
			var created struct {
				Workdir string `json:"workdir"`
				Project string `json:"project"`
				Parent  string `json:"parent"`
			}
			if json.Unmarshal(ev.Data, &created) == nil {
				if strings.TrimSpace(created.Parent) != "" {
					res.isChild = true
					break
				}
				owner := strings.TrimSpace(created.Workdir)
				if strings.TrimSpace(created.Project) != "" {
					owner = strings.TrimSpace(created.Project)
				}
				res.workdir = owner
			}
		case "prompt.submitted":
			res.valid = true
			if res.title == "" {
				var ps struct {
					Parts []struct {
						Kind string `json:"kind"`
						Text string `json:"text"`
					} `json:"parts"`
				}
				if json.Unmarshal(ev.Data, &ps) == nil {
					for _, p := range ps.Parts {
						if p.Kind == "text" && strings.TrimSpace(p.Text) != "" {
							res.title = compactOneLineTitle(p.Text, 72)
							break
						}
					}
				}
			}
		}
		if res.isChild || (res.valid && res.title != "" && res.workdir != "") {
			break
		}
	}

	s.harnessSessMu.Lock()
	if len(s.harnessFileCache) >= 4096 {
		clear(s.harnessFileCache)
	}
	s.harnessFileCache[cacheKey] = res
	s.harnessSessMu.Unlock()
	return res
}

func codexHomeDir() string {
	if d := strings.TrimSpace(os.Getenv("CODEX_HOME")); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".codex")
}

func (s *Service) discoverCodexSessions(repoPath string) []SeatSessionSummary {
	cdxHome := codexHomeDir()
	if cdxHome == "" {
		return nil
	}
	type idxMeta struct {
		title     string
		updatedAt string
	}
	indexByID := make(map[string]idxMeta)
	if f, err := os.Open(filepath.Join(cdxHome, "session_index.jsonl")); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
		for sc.Scan() {
			var row struct {
				ID         string `json:"id"`
				ThreadName string `json:"thread_name"`
				UpdatedAt  string `json:"updated_at"`
			}
			if json.Unmarshal(sc.Bytes(), &row) == nil && strings.TrimSpace(row.ID) != "" {
				indexByID[strings.TrimSpace(row.ID)] = idxMeta{
					title:     strings.TrimSpace(row.ThreadName),
					updatedAt: strings.TrimSpace(row.UpdatedAt),
				}
			}
		}
		_ = f.Close()
	}

	matches, _ := filepath.Glob(filepath.Join(cdxHome, "sessions", "*", "*", "*", "*.jsonl"))
	var out []SeatSessionSummary
	for _, p := range matches {
		meta := s.inspectCodexSessionFile(p)
		if !meta.valid || meta.isChild || meta.sessionID == "" {
			continue
		}
		if canonicalRepoPath(meta.workdir) != repoPath {
			continue
		}
		title := meta.title
		upd := meta.updatedAt
		if idx, ok := indexByID[meta.sessionID]; ok {
			if idx.title != "" {
				title = idx.title
			}
			if idx.updatedAt != "" {
				upd = idx.updatedAt
			}
		}
		out = append(out, SeatSessionSummary{
			SessionID: meta.sessionID,
			Title:     title,
			UpdatedAt: upd,
			Source:    "harness",
		})
	}
	return out
}

func (s *Service) inspectCodexSessionFile(path string) cachedHarnessFileMeta {
	fi, err := os.Stat(path)
	if err != nil {
		return cachedHarnessFileMeta{}
	}
	cacheKey := "codex\x00" + path
	s.harnessSessMu.Lock()
	if hit, ok := s.harnessFileCache[cacheKey]; ok && hit.size == fi.Size() && hit.modNano == fi.ModTime().UnixNano() {
		s.harnessSessMu.Unlock()
		return hit
	}
	s.harnessSessMu.Unlock()

	f, err := os.Open(path)
	if err != nil {
		return cachedHarnessFileMeta{}
	}
	defer f.Close()

	res := cachedHarnessFileMeta{
		size:      fi.Size(),
		modNano:   fi.ModTime().UnixNano(),
		updatedAt: fi.ModTime().UTC().Format(time.RFC3339),
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	linesRead := 0
	for sc.Scan() && linesRead < 24 {
		linesRead++
		var ev struct {
			Type    string          `json:"type"`
			Payload json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		if ev.Type == "session_meta" {
			var sm struct {
				ID           string          `json:"id"`
				SessionID    string          `json:"session_id"`
				Cwd          string          `json:"cwd"`
				ThreadSource json.RawMessage `json:"thread_source"`
			}
			if json.Unmarshal(ev.Payload, &sm) == nil {
				sid := strings.TrimSpace(sm.ID)
				if sid == "" {
					sid = strings.TrimSpace(sm.SessionID)
				}
				res.sessionID = sid
				res.workdir = strings.TrimSpace(sm.Cwd)
				res.valid = sid != "" && res.workdir != ""
				tsRaw := strings.ToLower(string(sm.ThreadSource))
				if strings.Contains(tsRaw, "subagent") {
					res.isChild = true
					break
				}
			}
		} else if ev.Type == "response_item" && res.title == "" {
			var ri struct {
				Type    string `json:"type"`
				Role    string `json:"role"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			}
			if json.Unmarshal(ev.Payload, &ri) == nil && ri.Type == "message" && ri.Role == "user" {
				for _, c := range ri.Content {
					t := strings.TrimSpace(c.Text)
					if t != "" && !strings.HasPrefix(t, "<environment_context>") && !strings.HasPrefix(t, "<permissions") && !strings.HasPrefix(t, "# AGENTS.md") {
						res.title = compactOneLineTitle(t, 72)
						break
					}
				}
			}
		}
		if res.isChild || (res.valid && res.title != "" && res.workdir != "") {
			break
		}
	}

	s.harnessSessMu.Lock()
	if len(s.harnessFileCache) >= 4096 {
		clear(s.harnessFileCache)
	}
	s.harnessFileCache[cacheKey] = res
	s.harnessSessMu.Unlock()
	return res
}

func claudeConfigDir() string {
	if d := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".claude")
}

func (s *Service) discoverClaudeSessions(repoPath string) []SeatSessionSummary {
	root := claudeConfigDir()
	if root == "" {
		return nil
	}
	projDir := filepath.Join(root, "projects", encodeWorkdirHyphen(repoPath))
	ents, err := os.ReadDir(projDir)
	if err != nil {
		return nil
	}
	var out []SeatSessionSummary
	for _, de := range ents {
		name := de.Name()
		if de.IsDir() || !strings.HasSuffix(name, ".jsonl") || strings.HasPrefix(name, "agent-") {
			continue
		}
		stem := strings.TrimSuffix(name, ".jsonl")
		meta := s.inspectClaudeSessionFile(filepath.Join(projDir, name), stem)
		if !meta.valid || meta.isChild {
			continue
		}
		out = append(out, SeatSessionSummary{
			SessionID: meta.sessionID,
			Title:     meta.title,
			UpdatedAt: meta.updatedAt,
			Source:    "harness",
		})
	}
	return out
}

func (s *Service) inspectClaudeSessionFile(path, fallbackID string) cachedHarnessFileMeta {
	fi, err := os.Stat(path)
	if err != nil {
		return cachedHarnessFileMeta{}
	}
	cacheKey := "claude\x00" + path
	s.harnessSessMu.Lock()
	if hit, ok := s.harnessFileCache[cacheKey]; ok && hit.size == fi.Size() && hit.modNano == fi.ModTime().UnixNano() {
		s.harnessSessMu.Unlock()
		return hit
	}
	s.harnessSessMu.Unlock()

	f, err := os.Open(path)
	if err != nil {
		return cachedHarnessFileMeta{}
	}
	defer f.Close()

	res := cachedHarnessFileMeta{
		size:      fi.Size(),
		modNano:   fi.ModTime().UnixNano(),
		valid:     true,
		sessionID: fallbackID,
		updatedAt: fi.ModTime().UTC().Format(time.RFC3339),
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	linesRead := 0
	for sc.Scan() && linesRead < 24 {
		linesRead++
		var ev struct {
			SessionID   string          `json:"sessionId"`
			Type        string          `json:"type"`
			Summary     string          `json:"summary"`
			IsSidechain bool            `json:"isSidechain"`
			Message     json.RawMessage `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		if ev.IsSidechain {
			res.isChild = true
			break
		}
		if strings.TrimSpace(ev.SessionID) != "" {
			res.sessionID = strings.TrimSpace(ev.SessionID)
		}
		if ev.Type == "summary" && strings.TrimSpace(ev.Summary) != "" && res.title == "" {
			res.title = compactOneLineTitle(ev.Summary, 72)
		} else if ev.Type == "user" && res.title == "" {
			var msg struct {
				Content any `json:"content"`
			}
			if json.Unmarshal(ev.Message, &msg) == nil {
				switch v := msg.Content.(type) {
				case string:
					res.title = compactOneLineTitle(v, 72)
				case []any:
					for _, item := range v {
						if m, ok := item.(map[string]any); ok {
							if txt, _ := m["text"].(string); strings.TrimSpace(txt) != "" {
								res.title = compactOneLineTitle(txt, 72)
								break
							}
						}
					}
				}
			}
		}
		if res.title != "" {
			break
		}
	}

	s.harnessSessMu.Lock()
	if len(s.harnessFileCache) >= 4096 {
		clear(s.harnessFileCache)
	}
	s.harnessFileCache[cacheKey] = res
	s.harnessSessMu.Unlock()
	return res
}

func agyDataDir() string {
	if d := strings.TrimSpace(os.Getenv("AGY_DATA_DIR")); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity-cli")
}

func fileURIToCanonicalPath(rawURI string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURI))
	if err != nil || !strings.EqualFold(u.Scheme, "file") || strings.TrimSpace(u.Path) == "" {
		return "", false
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", false
	}
	p := filepath.FromSlash(u.Path)
	canon := canonicalRepoPath(p)
	if canon == "" {
		return "", false
	}
	return canon, true
}

// workspaceURIsMatchRepo returns true ONLY when `rawURIs` parses to at least one valid `file:` URI
// AND EVERY workspace URI attached to the session resolves exclusively to `repoPath` (preventing multi-repo
// sessions from leaking turns about sibling repositories into a single-repo Seat, while properly decoding
// percent-encoded characters such as `%20` in repository directory names).
func workspaceURIsMatchRepo(rawURIs, repoPath string) bool {
	targetRepo := canonicalRepoPath(repoPath)
	if targetRepo == "" {
		return false
	}
	var list []string
	if json.Unmarshal([]byte(strings.TrimSpace(rawURIs)), &list) == nil {
		if len(list) == 0 {
			return false
		}
		for _, rawU := range list {
			resolved, ok := fileURIToCanonicalPath(rawU)
			if !ok || resolved != targetRepo {
				return false
			}
		}
		return true
	}
	if resolved, ok := fileURIToCanonicalPath(rawURIs); ok {
		return resolved == targetRepo
	}
	return false
}

func querySQLiteJSON(parentCtx context.Context, dbPath, query string) ([]byte, error) {
	if _, err := os.Stat(dbPath); err != nil {
		return nil, err
	}
	sqliteBin, err := exec.LookPath("sqlite3")
	if err != nil {
		return nil, err
	}
	qCtx, cancel := context.WithTimeout(parentCtx, 1500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(qCtx, sqliteBin, "-readonly", "-json", dbPath, query)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Service) discoverAgySessions(ctx context.Context, repoPath string) []SeatSessionSummary {
	root := agyDataDir()
	if root == "" {
		return nil
	}
	dbPath := filepath.Join(root, "conversation_summaries.db")
	rawJSON, err := querySQLiteJSON(ctx, dbPath,
		"SELECT conversation_id, title, preview, last_modified_time, workspace_uris FROM conversation_summaries WHERE parent_conversation_id = '' AND nesting_depth = 0 AND killed = 0 ORDER BY last_modified_time DESC LIMIT 500;")
	if err != nil || len(strings.TrimSpace(string(rawJSON))) == 0 {
		return nil
	}
	var rows []struct {
		ConversationID   string `json:"conversation_id"`
		Title            string `json:"title"`
		Preview          string `json:"preview"`
		LastModifiedTime string `json:"last_modified_time"`
		WorkspaceURIs    string `json:"workspace_uris"`
	}
	if json.Unmarshal(rawJSON, &rows) != nil {
		return nil
	}
	var out []SeatSessionSummary
	for _, r := range rows {
		if !workspaceURIsMatchRepo(r.WorkspaceURIs, repoPath) {
			continue
		}
		title := strings.TrimSpace(r.Title)
		if title == "" {
			title = strings.TrimSpace(r.Preview)
		}
		out = append(out, SeatSessionSummary{
			SessionID: strings.TrimSpace(r.ConversationID),
			Title:     title,
			UpdatedAt: strings.TrimSpace(r.LastModifiedTime),
			Source:    "harness",
		})
	}
	return out
}

func opencodeDataDir() string {
	if d := strings.TrimSpace(os.Getenv("OPENCODE_DATA_DIR")); d != "" {
		return d
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
		return filepath.Join(xdg, "opencode")
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".local", "share", "opencode")
}

func (s *Service) discoverOpenCodeSessions(ctx context.Context, repoPath string) []SeatSessionSummary {
	root := opencodeDataDir()
	if root == "" {
		return nil
	}
	dbPath := filepath.Join(root, "opencode.db")
	rawJSON, err := querySQLiteJSON(ctx, dbPath,
		"SELECT id, directory, title, time_updated FROM session WHERE (parent_id IS NULL OR parent_id = '') AND time_archived IS NULL ORDER BY time_updated DESC LIMIT 500;")
	if err != nil || len(strings.TrimSpace(string(rawJSON))) == 0 {
		return nil
	}
	var rows []struct {
		ID          string `json:"id"`
		Directory   string `json:"directory"`
		Title       string `json:"title"`
		TimeUpdated int64  `json:"time_updated"`
	}
	if json.Unmarshal(rawJSON, &rows) != nil {
		return nil
	}
	var out []SeatSessionSummary
	for _, r := range rows {
		if canonicalRepoPath(r.Directory) != repoPath {
			continue
		}
		var upd string
		if r.TimeUpdated > 1_000_000_000_000 {
			upd = time.UnixMilli(r.TimeUpdated).UTC().Format(time.RFC3339)
		} else if r.TimeUpdated > 0 {
			upd = time.Unix(r.TimeUpdated, 0).UTC().Format(time.RFC3339)
		}
		out = append(out, SeatSessionSummary{
			SessionID: strings.TrimSpace(r.ID),
			Title:     strings.TrimSpace(r.Title),
			UpdatedAt: upd,
			Source:    "harness",
		})
	}
	return out
}

// LoadHarnessSessionTurns extracts up to `maxTurns` recent user/assistant message pairs from a CLI harness's
// on-disk session log (`magi`, `codex`, `claude`, `agy`) strictly within the Seat's assigned repository root.
func (s *Service) LoadHarnessSessionTurns(st archetype.Seat, sessionID string, maxTurns int) []SeatInquiry {
	if st.Zone != zone.Secure {
		return nil
	}
	cleanSess := strings.TrimSpace(sessionID)
	if cleanSess == "" || cleanSess == "default" || !validSessionIDPattern.MatchString(cleanSess) {
		return nil
	}
	repoPath := s.seatRepoRootPath(st)
	if repoPath == "" {
		return nil
	}
	if maxTurns <= 0 {
		maxTurns = 12
	}
	var turns []SeatInquiry
	switch strings.ToLower(strings.TrimSpace(st.Delegate)) {
	case "magi":
		turns = s.loadMagiSessionTurns(st, repoPath, cleanSess, maxTurns)
	case "codex":
		turns = s.loadCodexSessionTurns(st, repoPath, cleanSess, maxTurns)
	case "claude":
		turns = s.loadClaudeSessionTurns(st, repoPath, cleanSess, maxTurns)
	case "agy":
		turns = s.loadAgySessionTurns(st, repoPath, cleanSess, maxTurns)
	}
	if len(turns) > maxTurns {
		turns = turns[len(turns)-maxTurns:]
	}
	for i := range turns {
		turns[i].Question = s.redactObservabilityText(turns[i].Question)
		turns[i].Answer = s.redactObservabilityText(turns[i].Answer)
	}
	return turns
}

const (
	maxHarnessJSONLLineBytes = 2 * 1024 * 1024
	maxTurnAnswerAccBytes    = 256 * 1024
)

func appendBoundedTurn(turns []SeatInquiry, turn SeatInquiry, maxTurns int) []SeatInquiry {
	if maxTurns <= 0 {
		maxTurns = 12
	}
	if len(turns) >= maxTurns {
		copy(turns, turns[1:])
		turns[maxTurns-1] = turn
		return turns
	}
	return append(turns, turn)
}

func appendBoundedUTF8Chunk(buf *strings.Builder, chunk, sep string, maxBytes int) {
	if chunk == "" || maxBytes <= 0 {
		return
	}
	sepLen := 0
	if buf.Len() > 0 {
		sepLen = len(sep)
	}
	rem := maxBytes - buf.Len() - sepLen
	if rem <= 0 {
		return
	}
	if len(chunk) > rem {
		cut := rem
		for cut > 0 && !utf8.RuneStart(chunk[cut]) {
			cut--
		}
		if cut <= 0 {
			return
		}
		chunk = chunk[:cut]
	}
	if sepLen > 0 {
		buf.WriteString(sep)
	}
	buf.WriteString(chunk)
}

func readBoundedJSONLLine(br *bufio.Reader, maxBytes int) ([]byte, bool, error) {
	frag, err := br.ReadSlice('\n')
	head := bytes.Clone(frag[:min(len(frag), 512)])
	if !errors.Is(err, bufio.ErrBufferFull) {
		if len(frag) > maxBytes {
			return head, true, err
		}
		return frag, false, err
	}
	var acc []byte
	overflow := false
	acc = append(acc, frag...)
	if len(acc) > maxBytes {
		acc = nil
		overflow = true
	}
	for errors.Is(err, bufio.ErrBufferFull) {
		frag, err = br.ReadSlice('\n')
		if !overflow {
			if len(acc)+len(frag) > maxBytes {
				acc = nil
				overflow = true
			} else {
				acc = append(acc, frag...)
			}
		}
	}
	if overflow {
		return head, true, err
	}
	return acc, false, err
}

func (s *Service) loadMagiSessionTurns(st archetype.Seat, repoPath, sessionID string, maxTurns int) []SeatInquiry {
	enc := encodeWorkdirHyphen(repoPath)
	var targetPath string
	var fromShared bool
	for _, r := range magiDataRoots() {
		projCand := filepath.Join(r, "projects", enc, sessionID+".jsonl")
		if _, err := os.Stat(projCand); err == nil {
			meta := s.inspectMagiSessionFile(projCand, sessionID)
			if meta.valid && !meta.isChild && (meta.workdir == "" || canonicalRepoPath(meta.workdir) == repoPath) {
				targetPath = projCand
				fromShared = false
				break
			}
		}
		sharedCand := filepath.Join(r, "sessions", sessionID+".jsonl")
		if _, err := os.Stat(sharedCand); err == nil {
			meta := s.inspectMagiSessionFile(sharedCand, sessionID)
			if meta.valid && !meta.isChild && strings.TrimSpace(meta.workdir) != "" && canonicalRepoPath(meta.workdir) == repoPath {
				targetPath = sharedCand
				fromShared = true
				break
			}
		}
	}
	if targetPath == "" {
		return nil
	}
	meta := s.inspectMagiSessionFile(targetPath, sessionID)
	if !meta.valid || meta.isChild {
		return nil
	}
	if fromShared {
		if strings.TrimSpace(meta.workdir) == "" || canonicalRepoPath(meta.workdir) != repoPath {
			return nil
		}
	} else if meta.workdir != "" && canonicalRepoPath(meta.workdir) != repoPath {
		return nil
	}
	f, err := os.Open(targetPath)
	if err != nil {
		return nil
	}
	defer f.Close()

	var turns []SeatInquiry
	var seq int
	var curQ string
	var curAns strings.Builder
	var curTS string
	flushTurn := func() {
		if strings.TrimSpace(curQ) != "" && strings.TrimSpace(curAns.String()) != "" {
			seq++
			turns = appendBoundedTurn(turns, SeatInquiry{
				InquiryID: fmt.Sprintf("resume_%s_%d", sessionID, seq),
				SeatID:    st.SeatID,
				SessionID: sessionID,
				Zone:      st.Zone,
				Delegate:  st.Delegate,
				Question:  strings.TrimSpace(curQ),
				Answer:    strings.TrimSpace(curAns.String()),
				Source:    "delegate_consult",
				AskedAt:   curTS,
			}, maxTurns)
		}
		curQ = ""
		curAns.Reset()
	}

	br := bufio.NewReaderSize(f, 64*1024)
	for {
		line, tooLong, readErr := readBoundedJSONLLine(br, maxHarnessJSONLLineBytes)
		if tooLong {
			if curAns.Len() > 0 || bytes.Contains(line, []byte(`"prompt.submitted"`)) {
				flushTurn()
				curTS = ""
			}
		} else if len(line) > 0 {
			var ev struct {
				Type string          `json:"type"`
				TS   string          `json:"ts"`
				Data json.RawMessage `json:"data"`
			}
			if json.Unmarshal(line, &ev) == nil {
				switch ev.Type {
				case "prompt.submitted":
					flushTurn()
					curTS = ev.TS
					var ps struct {
						Parts []struct {
							Kind string `json:"kind"`
							Text string `json:"text"`
						} `json:"parts"`
					}
					if json.Unmarshal(ev.Data, &ps) == nil {
						var qParts []string
						for _, p := range ps.Parts {
							if p.Kind == "text" && strings.TrimSpace(p.Text) != "" {
								qParts = append(qParts, strings.TrimSpace(p.Text))
							}
						}
						curQ = strings.Join(qParts, "\n")
					}
				case "part.appended":
					var pa struct {
						Role string `json:"role"`
						Part struct {
							Kind string `json:"kind"`
							Text string `json:"text"`
						} `json:"part"`
					}
					if json.Unmarshal(ev.Data, &pa) == nil && pa.Role == "assistant" && pa.Part.Kind == "text" && curQ != "" {
						appendBoundedUTF8Chunk(&curAns, strings.TrimSpace(pa.Part.Text), "\n\n", maxTurnAnswerAccBytes)
					}
				}
			}
		}
		if readErr != nil {
			break
		}
	}
	flushTurn()
	return turns
}

func (s *Service) loadCodexSessionTurns(st archetype.Seat, repoPath, sessionID string, maxTurns int) []SeatInquiry {
	cdxHome := codexHomeDir()
	if cdxHome == "" {
		return nil
	}
	matches, _ := filepath.Glob(filepath.Join(cdxHome, "sessions", "*", "*", "*", "*"+sessionID+".jsonl"))
	if len(matches) == 0 {
		return nil
	}
	targetPath := matches[len(matches)-1]
	meta := s.inspectCodexSessionFile(targetPath)
	if !meta.valid || meta.isChild || canonicalRepoPath(meta.workdir) != repoPath {
		return nil
	}
	f, err := os.Open(targetPath)
	if err != nil {
		return nil
	}
	defer f.Close()

	var turns []SeatInquiry
	var seq int
	var curQ string
	var curAns strings.Builder
	flushTurn := func() {
		if strings.TrimSpace(curQ) != "" && strings.TrimSpace(curAns.String()) != "" {
			seq++
			turns = appendBoundedTurn(turns, SeatInquiry{
				InquiryID: fmt.Sprintf("resume_%s_%d", sessionID, seq),
				SeatID:    st.SeatID,
				SessionID: sessionID,
				Zone:      st.Zone,
				Delegate:  st.Delegate,
				Question:  strings.TrimSpace(curQ),
				Answer:    strings.TrimSpace(curAns.String()),
				Source:    "delegate_consult",
				AskedAt:   meta.updatedAt,
			}, maxTurns)
		}
		curQ = ""
		curAns.Reset()
	}

	br := bufio.NewReaderSize(f, 64*1024)
	for {
		line, tooLong, readErr := readBoundedJSONLLine(br, maxHarnessJSONLLineBytes)
		if tooLong {
			if curAns.Len() > 0 || bytes.Contains(line, []byte(`"role":"user"`)) || bytes.Contains(line, []byte(`"role": "user"`)) {
				flushTurn()
			}
		} else if len(line) > 0 {
			var ev struct {
				Type    string          `json:"type"`
				Payload json.RawMessage `json:"payload"`
			}
			if json.Unmarshal(line, &ev) == nil && ev.Type == "response_item" {
				var ri struct {
					Type    string `json:"type"`
					Role    string `json:"role"`
					Content []struct {
						Type string `json:"type"`
						Text string `json:"text"`
					} `json:"content"`
				}
				if json.Unmarshal(ev.Payload, &ri) == nil && ri.Type == "message" {
					var parts []string
					for _, c := range ri.Content {
						t := strings.TrimSpace(c.Text)
						if t == "" || strings.HasPrefix(t, "<environment_context>") || strings.HasPrefix(t, "<permissions") || strings.HasPrefix(t, "# AGENTS.md") {
							continue
						}
						parts = append(parts, t)
					}
					txt := strings.Join(parts, "\n")
					if txt != "" {
						if ri.Role == "user" {
							flushTurn()
							curQ = txt
						} else if ri.Role == "assistant" && curQ != "" {
							appendBoundedUTF8Chunk(&curAns, txt, "\n\n", maxTurnAnswerAccBytes)
						}
					}
				}
			}
		}
		if readErr != nil {
			break
		}
	}
	flushTurn()
	return turns
}

func (s *Service) loadClaudeSessionTurns(st archetype.Seat, repoPath, sessionID string, maxTurns int) []SeatInquiry {
	root := claudeConfigDir()
	if root == "" {
		return nil
	}
	targetPath := filepath.Join(root, "projects", encodeWorkdirHyphen(repoPath), sessionID+".jsonl")
	meta := s.inspectClaudeSessionFile(targetPath, sessionID)
	if !meta.valid || meta.isChild {
		return nil
	}
	f, err := os.Open(targetPath)
	if err != nil {
		return nil
	}
	defer f.Close()

	var turns []SeatInquiry
	var seq int
	var curQ string
	var curAns strings.Builder
	flushTurn := func() {
		if strings.TrimSpace(curQ) != "" && strings.TrimSpace(curAns.String()) != "" {
			seq++
			turns = appendBoundedTurn(turns, SeatInquiry{
				InquiryID: fmt.Sprintf("resume_%s_%d", sessionID, seq),
				SeatID:    st.SeatID,
				SessionID: sessionID,
				Zone:      st.Zone,
				Delegate:  st.Delegate,
				Question:  strings.TrimSpace(curQ),
				Answer:    strings.TrimSpace(curAns.String()),
				Source:    "delegate_consult",
				AskedAt:   meta.updatedAt,
			}, maxTurns)
		}
		curQ = ""
		curAns.Reset()
	}

	br := bufio.NewReaderSize(f, 64*1024)
	for {
		line, tooLong, readErr := readBoundedJSONLLine(br, maxHarnessJSONLLineBytes)
		if tooLong {
			if curAns.Len() > 0 || bytes.Contains(line, []byte(`"type":"user"`)) || bytes.Contains(line, []byte(`"type": "user"`)) {
				flushTurn()
			}
		} else if len(line) > 0 {
			var ev struct {
				Type    string          `json:"type"`
				Message json.RawMessage `json:"message"`
			}
			if json.Unmarshal(line, &ev) == nil && (ev.Type == "user" || ev.Type == "assistant") {
				var msg struct {
					Content any `json:"content"`
				}
				if json.Unmarshal(ev.Message, &msg) == nil {
					var txt string
					switch v := msg.Content.(type) {
					case string:
						txt = strings.TrimSpace(v)
					case []any:
						var parts []string
						for _, item := range v {
							if m, ok := item.(map[string]any); ok && m["type"] == "text" {
								if t, _ := m["text"].(string); strings.TrimSpace(t) != "" {
									parts = append(parts, strings.TrimSpace(t))
								}
							}
						}
						txt = strings.Join(parts, "\n")
					}
					if txt != "" {
						if ev.Type == "user" {
							flushTurn()
							curQ = txt
						} else if ev.Type == "assistant" && curQ != "" {
							appendBoundedUTF8Chunk(&curAns, txt, "\n\n", maxTurnAnswerAccBytes)
						}
					}
				}
			}
		}
		if readErr != nil {
			break
		}
	}
	flushTurn()
	return turns
}

func extractAgyUserRequest(raw, source string) string {
	const openTag = "<USER_REQUEST>"
	const closeTag = "</USER_REQUEST>"
	if start := strings.Index(raw, openTag); start >= 0 {
		body := raw[start+len(openTag):]
		if end := strings.Index(body, closeTag); end >= 0 {
			body = body[:end]
		}
		return strings.TrimSpace(body)
	}
	if source == "USER_EXPLICIT" {
		trimmed := strings.TrimSpace(raw)
		if !strings.HasPrefix(trimmed, "<") {
			return trimmed
		}
	}
	return ""
}

func (s *Service) loadAgySessionTurns(st archetype.Seat, repoPath, sessionID string, maxTurns int) []SeatInquiry {
	root := agyDataDir()
	if root == "" || !validSessionIDPattern.MatchString(sessionID) {
		return nil
	}
	if maxTurns <= 0 {
		maxTurns = 12
	}
	dbPath := filepath.Join(root, "conversation_summaries.db")
	escapedID := strings.ReplaceAll(sessionID, "'", "''")
	rawJSON, err := querySQLiteJSON(context.Background(), dbPath,
		"SELECT last_modified_time, workspace_uris, parent_conversation_id, nesting_depth, killed FROM conversation_summaries WHERE conversation_id = '"+escapedID+"' LIMIT 1;")
	if err != nil || len(strings.TrimSpace(string(rawJSON))) == 0 {
		return nil
	}
	var rows []struct {
		LastModifiedTime     string `json:"last_modified_time"`
		WorkspaceURIs        string `json:"workspace_uris"`
		ParentConversationID string `json:"parent_conversation_id"`
		NestingDepth         int    `json:"nesting_depth"`
		Killed               int    `json:"killed"`
	}
	if json.Unmarshal(rawJSON, &rows) != nil || len(rows) == 0 {
		return nil
	}
	row := rows[0]
	if strings.TrimSpace(row.ParentConversationID) != "" || row.NestingDepth != 0 || row.Killed != 0 || !workspaceURIsMatchRepo(row.WorkspaceURIs, repoPath) {
		return nil
	}

	logsDir := filepath.Join(root, "brain", sessionID, ".system_generated", "logs")
	targetPath := filepath.Join(logsDir, "transcript_full.jsonl")
	if _, statErr := os.Stat(targetPath); statErr != nil {
		targetPath = filepath.Join(logsDir, "transcript.jsonl")
	}
	f, err := os.Open(targetPath)
	if err != nil {
		return nil
	}
	defer f.Close()

	turns := make([]SeatInquiry, 0, maxTurns)
	var seq int
	var curQ string
	var curAns strings.Builder
	var curTS string
	flushTurn := func() {
		if strings.TrimSpace(curQ) != "" && strings.TrimSpace(curAns.String()) != "" {
			seq++
			askedAt := curTS
			if askedAt == "" {
				askedAt = strings.TrimSpace(row.LastModifiedTime)
			}
			turns = appendBoundedTurn(turns, SeatInquiry{
				InquiryID: fmt.Sprintf("resume_%s_%d", sessionID, seq),
				SeatID:    st.SeatID,
				SessionID: sessionID,
				Zone:      st.Zone,
				Delegate:  st.Delegate,
				Question:  strings.TrimSpace(curQ),
				Answer:    strings.TrimSpace(curAns.String()),
				Source:    "delegate_consult",
				AskedAt:   askedAt,
			}, maxTurns)
		}
		curQ = ""
		curAns.Reset()
		curTS = ""
	}

	br := bufio.NewReaderSize(f, 64*1024)
	for {
		line, tooLong, readErr := readBoundedJSONLLine(br, maxHarnessJSONLLineBytes)
		if tooLong {
			// Close any answered turn or skipped oversized USER_INPUT while allowing mid-turn oversized tool results (GENERIC).
			if curAns.Len() > 0 || bytes.Contains(line, []byte(`"USER_INPUT"`)) {
				flushTurn()
			}
		} else if len(line) > 0 && (bytes.Contains(line, []byte(`"USER_INPUT"`)) || bytes.Contains(line, []byte(`"PLANNER_RESPONSE"`))) {
			var ev struct {
				Type      string `json:"type"`
				Source    string `json:"source"`
				CreatedAt string `json:"created_at"`
				Content   string `json:"content"`
			}
			if json.Unmarshal(line, &ev) == nil {
				switch ev.Type {
				case "USER_INPUT":
					if q := extractAgyUserRequest(ev.Content, ev.Source); q != "" {
						flushTurn()
						curQ = q
						curTS = strings.TrimSpace(ev.CreatedAt)
					}
				case "PLANNER_RESPONSE":
					if ans := strings.TrimSpace(ev.Content); ans != "" && curQ != "" {
						appendBoundedUTF8Chunk(&curAns, ans, "\n\n", maxTurnAnswerAccBytes)
					}
				}
			}
		}
		if readErr != nil {
			break
		}
	}
	flushTurn()
	return turns
}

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

func (s *Service) resolveSeatSessionHome(st archetype.Seat, sessionID string) string {
	if strings.TrimSpace(s.stateRoot) == "" || !st.Zone.Valid() {
		return ""
	}
	sSeat := safeSessionHomeSegment(st.SeatID)
	sSess := safeSessionHomeSegment(sessionID)
	sHarn := safeSessionHomeSegment(strings.ToLower(strings.TrimSpace(st.Delegate)))
	if sSeat == "" || sSess == "" || sHarn == "" {
		return ""
	}
	absState := canonicalRepoPath(s.stateRoot)
	if absState == "" {
		return ""
	}
	return filepath.Join(absState, "session-homes", string(st.Zone), sHarn+"-"+sSeat, sSess)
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

func stageHostFileIntoSandbox(hostPath, sandboxPath string) (preSize int64, preModNano int64, hostPerm os.FileMode, hostOrigSize int64, ok bool) {
	hInfo, err := os.Stat(hostPath)
	if err != nil || !hInfo.Mode().IsRegular() {
		return 0, 0, 0, 0, false
	}
	hostPerm = hInfo.Mode().Perm()
	hostOrigSize = hInfo.Size()
	sbInfo, sbErr := os.Stat(sandboxPath)
	needCopy := sbErr != nil || !sbInfo.Mode().IsRegular() || hInfo.Size() > sbInfo.Size() || hInfo.ModTime().After(sbInfo.ModTime())
	if needCopy {
		if writeAtomicFileCopy(hostPath, sandboxPath, 0o600) != nil {
			return 0, 0, 0, 0, false
		}
		sbInfo, sbErr = os.Stat(sandboxPath)
	}
	if sbErr != nil {
		return 0, 0, 0, 0, false
	}
	return sbInfo.Size(), sbInfo.ModTime().UnixNano(), hostPerm, hostOrigSize, true
}

func writeSessionHomeBinding(sessionHome, harness, nativeID string) bool {
	if sessionHome == "" || strings.TrimSpace(nativeID) == "" {
		return false
	}
	if os.MkdirAll(sessionHome, 0o700) != nil {
		return false
	}
	raw, err := json.Marshal(struct {
		Harness         string `json:"harness"`
		NativeSessionID string `json:"native_session_id"`
	}{
		Harness:         harness,
		NativeSessionID: strings.TrimSpace(nativeID),
	})
	if err != nil {
		return false
	}
	dst := filepath.Join(sessionHome, ".nerv-session-binding.json")
	tmp := dst + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) != nil {
		return false
	}
	return os.Rename(tmp, dst) == nil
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

// StageExistingHarnessSession stages an existing repository-scoped host CLI session (`magi`, `claude`, `codex`, `agy`)
// into the Seat's isolated `sessionHome` BEFORE `Consult` so even Question #1 resumes and appends to that exact
// native session (hitting the LLM provider's Prefix KV Cache immediately), and returns `syncBack` to atomically
// persist the newly appended turn back to the host CLI session store once `Consult` succeeds.
func (s *Service) StageExistingHarnessSession(ctx context.Context, st archetype.Seat, sessionID, workdir string) (bool, func()) {
	if st.Zone != zone.Secure {
		return false, nil
	}
	cleanSess := strings.TrimSpace(sessionID)
	if cleanSess == "" || cleanSess == "default" || !validSessionIDPattern.MatchString(cleanSess) {
		return false, nil
	}
	repoPath := s.seatRepoRootPath(st)
	if repoPath == "" {
		return false, nil
	}
	sessionHome := s.resolveSeatSessionHome(st, cleanSess)
	if sessionHome == "" {
		return false, nil
	}
	effWorkdir := canonicalRepoPath(workdir)
	if effWorkdir == "" {
		effWorkdir = repoPath
	}
	del := strings.ToLower(strings.TrimSpace(st.Delegate))

	switch del {
	case "magi":
		encRepo := encodeWorkdirHyphen(repoPath)
		var hostPath string
		for _, r := range magiDataRoots() {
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
		preSize, preMod, hostPerm, hostOrigSize, ok := stageHostFileIntoSandbox(hostPath, sandboxPath)
		if !ok || !writeSessionHomeBinding(sessionHome, "magi", cleanSess) {
			return false, nil
		}
		return true, func() {
			sbInfo, err := os.Stat(sandboxPath)
			if err != nil || !sbInfo.Mode().IsRegular() {
				return
			}
			if (sbInfo.Size() > preSize || sbInfo.ModTime().UnixNano() > preMod) && sbInfo.Size() >= hostOrigSize {
				if writeAtomicFileCopy(sandboxPath, hostPath, hostPerm) == nil {
					s.invalidateHarnessSessionCaches("magi", repoPath, hostPath)
				}
			}
		}

	case "claude":
		root := claudeConfigDir()
		if root == "" {
			return false, nil
		}
		hostPath := filepath.Join(root, "projects", encodeWorkdirHyphen(repoPath), cleanSess+".jsonl")
		meta := s.inspectClaudeSessionFile(hostPath, cleanSess)
		if !meta.valid || meta.isChild {
			return false, nil
		}
		sandboxPath := filepath.Join(sessionHome, ".claude", "projects", encodeWorkdirHyphen(effWorkdir), cleanSess+".jsonl")
		preSize, preMod, hostPerm, hostOrigSize, ok := stageHostFileIntoSandbox(hostPath, sandboxPath)
		if !ok || !writeSessionHomeBinding(sessionHome, "claude", cleanSess) {
			return false, nil
		}
		return true, func() {
			sbInfo, err := os.Stat(sandboxPath)
			if err != nil || !sbInfo.Mode().IsRegular() {
				return
			}
			if (sbInfo.Size() > preSize || sbInfo.ModTime().UnixNano() > preMod) && sbInfo.Size() >= hostOrigSize {
				if writeAtomicFileCopy(sandboxPath, hostPath, hostPerm) == nil {
					s.invalidateHarnessSessionCaches("claude", repoPath, hostPath)
				}
			}
		}

	case "codex":
		cdxHome := codexHomeDir()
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
		preSize, preMod, hostPerm, hostOrigSize, ok := stageHostFileIntoSandbox(hostPath, sandboxPath)
		if !ok || !writeSessionHomeBinding(sessionHome, "codex", cleanSess) {
			return false, nil
		}
		return true, func() {
			bestSB := sandboxPath
			bestInfo, bErr := os.Stat(bestSB)
			sbMatches, _ := filepath.Glob(filepath.Join(sessionHome, ".codex", "sessions", "*", "*", "*", "*"+cleanSess+".jsonl"))
			for _, cand := range sbMatches {
				if ci, cErr := os.Stat(cand); cErr == nil && ci.Mode().IsRegular() {
					if bErr != nil || ci.Size() > bestInfo.Size() || ci.ModTime().After(bestInfo.ModTime()) {
						bestSB = cand
						bestInfo = ci
						bErr = nil
					}
				}
			}
			if bErr != nil || !bestInfo.Mode().IsRegular() {
				return
			}
			if (bestInfo.Size() > preSize || bestInfo.ModTime().UnixNano() > preMod) && bestInfo.Size() >= hostOrigSize {
				if writeAtomicFileCopy(bestSB, hostPath, hostPerm) == nil {
					s.invalidateHarnessSessionCaches("codex", repoPath, hostPath)
				}
			}
		}

	case "agy":
		root := agyDataDir()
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
		hostPerm := hConvInfo.Mode().Perm()
		hostOrigSize := hConvInfo.Size()
		var preSize, preMod int64
		if isSQLiteConv {
			sbInfo, sbErr := os.Stat(sbConvDB)
			if sbErr != nil || hConvInfo.ModTime().After(sbInfo.ModTime()) || hConvInfo.Size() > sbInfo.Size() {
				if backupSQLiteConvDB(ctx, hostConvDB, sbConvDB, 0o600) != nil {
					return false, nil
				}
				sbInfo, sbErr = os.Stat(sbConvDB)
			}
			if sbErr != nil {
				return false, nil
			}
			preSize, preMod = sbInfo.Size(), sbInfo.ModTime().UnixNano()
			sbSummariesDB := filepath.Join(sbAgyRoot, "conversation_summaries.db")
			_ = syncAgySummarySingleRow(ctx, dbPath, sbSummariesDB, cleanSess, true)
		} else {
			var ok bool
			preSize, preMod, hostPerm, hostOrigSize, ok = stageHostFileIntoSandbox(hostConvDB, sbConvDB)
			if !ok {
				return false, nil
			}
		}
		if !writeSessionHomeBinding(sessionHome, "agy", cleanSess) {
			return false, nil
		}
		hostLogsDir := filepath.Join(root, "brain", cleanSess, ".system_generated", "logs")
		sbLogsDir := filepath.Join(sbAgyRoot, "brain", cleanSess, ".system_generated", "logs")
		type logSyncPair struct {
			hostFile string
			sbFile   string
			preSize  int64
			origSize int64
			perm     os.FileMode
		}
		var logPairs []logSyncPair
		for _, logName := range []string{"transcript.jsonl", "transcript_full.jsonl"} {
			hp := filepath.Join(hostLogsDir, logName)
			sp := filepath.Join(sbLogsDir, logName)
			if lPreSize, _, lPerm, lOrig, lOK := stageHostFileIntoSandbox(hp, sp); lOK {
				logPairs = append(logPairs, logSyncPair{hostFile: hp, sbFile: sp, preSize: lPreSize, origSize: lOrig, perm: lPerm})
			} else {
				logPairs = append(logPairs, logSyncPair{hostFile: hp, sbFile: sp, perm: 0o600})
			}
		}
		return true, func() {
			synced := false
			if sbInfo, err := os.Stat(sbConvDB); err == nil && sbInfo.Mode().IsRegular() {
				sbChanged := sbInfo.Size() > preSize || sbInfo.ModTime().UnixNano() > preMod
				if wlInfo, wlErr := os.Stat(sbConvDB + "-wal"); wlErr == nil && wlInfo.Size() > 0 {
					sbChanged = true
				}
				if sbChanged && sbInfo.Size() >= hostOrigSize {
					if isSQLiteConv {
						if backupSQLiteConvDB(context.Background(), sbConvDB, hostConvDB, hostPerm) == nil {
							synced = true
							sbSummariesDB := filepath.Join(sbAgyRoot, "conversation_summaries.db")
							_ = syncAgySummarySingleRow(context.Background(), sbSummariesDB, dbPath, cleanSess, false)
						}
					} else if writeAtomicFileCopy(sbConvDB, hostConvDB, hostPerm) == nil {
						synced = true
					}
				}
			}
			for _, lp := range logPairs {
				if li, lErr := os.Stat(lp.sbFile); lErr == nil && li.Mode().IsRegular() && li.Size() > lp.preSize && li.Size() >= lp.origSize {
					if writeAtomicFileCopy(lp.sbFile, lp.hostFile, lp.perm) == nil {
						synced = true
					}
				}
			}
			if synced {
				s.invalidateHarnessSessionCaches("agy", repoPath, hostConvDB)
			}
		}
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
	for _, inq := range s.readSeatInquiriesForSeat(st.Zone, st.SeatID) {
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
