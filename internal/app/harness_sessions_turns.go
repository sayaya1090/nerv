package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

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
	repoPath := s.seatHarnessProjectPath(st)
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
	for _, r := range s.magiDataRoots() {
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
	cdxHome := s.codexHomeDir()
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
	root := s.claudeConfigDir()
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
	root := s.agyDataDir()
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
