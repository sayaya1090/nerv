package delegate

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/port"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The owned daemon publishes its socket and native session in our private runtime
// directory. Subscribe once, discard historical frames up to "live", then submit
// each turn on a separate RPC connection while consuming only its new events.
type magiConversation struct {
	socket, id        string
	conn              net.Conn
	events            *bufio.Scanner
	lastSeq           int64
	detachedWorkspace bool
}
type magiFrame struct {
	OK    bool
	Err   string `json:"error"`
	Live  bool
	Over  bool
	Event json.RawMessage
}

// A session worktree's daemon filename occupies 93 of Magi's 100 socket-path bytes.
func makeMagiRuntimeDir() (string, error) {
	for _, name := range "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789" {
		dir := filepath.Join("/tmp", string(name))
		err := os.Mkdir(dir, 0700)
		if err == nil {
			return dir, nil
		}
		if !os.IsExist(err) {
			return "", err
		}
	}
	return "", errors.New("all short Magi socket directories are in use")
}
func (m *magiConversation) close() {
	if m.conn != nil {
		m.conn.Close()
	}
}
func (m *magiConversation) rpc(ctx context.Context, payload map[string]string) error {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", m.socket)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err = json.NewEncoder(conn).Encode(payload); err != nil {
		return err
	}
	var resp magiFrame
	if err = json.NewDecoder(io.LimitReader(conn, 65536)).Decode(&resp); err != nil {
		return err
	}
	if !resp.OK {
		return fmt.Errorf("magi %s: %s", payload["method"], resp.Err)
	}
	return nil
}
func (m *magiConversation) call(ctx context.Context, method, text string) error {
	return m.rpc(ctx, map[string]string{"method": method, "session": m.id, "text": text})
}
func isMagiResumeFallbackErr(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "not a conversation of this workspace") ||
		strings.Contains(low, "conversation not found") ||
		strings.Contains(low, "no such conversation")
}

func openMagiConversation(ctx context.Context, dir, resume string, exit <-chan struct{}) (magiConversation, error) {
	return openMagiConversationForWorkdir(ctx, dir, resume, "", exit)
}

func openMagiConversationForWorkdir(ctx context.Context, dir, resume, expectedWorkdir string, exit <-chan struct{}) (m magiConversation, err error) {
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		paths, _ := filepath.Glob(filepath.Join(dir, "daemon-*.sock.session"))
		if len(paths) == 1 {
			b, e := os.ReadFile(paths[0])
			var info struct{ Session string }
			if e == nil && json.Unmarshal(b, &info) == nil && info.Session != "" {
				m.socket = strings.TrimSuffix(paths[0], ".session")
				m.id = info.Session
				break
			}
		}
		select {
		case <-exit:
			return m, errors.New("daemon exited before publishing session")
		case <-startup.Done():
			return m, startup.Err()
		case <-tick.C:
		}
	}
	if resume != "" && resume != m.id {
		fresh := m.id
		m.id = resume
		if err = m.call(startup, "resume", ""); err != nil {
			if isMagiResumeFallbackErr(err) {
				m.id = fresh
				m.detachedWorkspace = true
				err = nil
			} else {
				return m, err
			}
		}
	}
	m.conn, err = (&net.Dialer{}).DialContext(startup, "unix", m.socket)
	if err != nil {
		return m, err
	}
	defer func() {
		if err != nil {
			m.close()
		}
	}()
	deadline, _ := startup.Deadline()
	m.conn.SetDeadline(deadline)
	if err = json.NewEncoder(m.conn).Encode(map[string]string{"method": "transcript", "session": m.id}); err != nil {
		return m, err
	}
	m.events = bufio.NewScanner(m.conn)
	m.events.Buffer(make([]byte, 65536), maxDelegateCaptureBytes)
	wantWorkdir := evalOrAbs(expectedWorkdir)
	for {
		frame, e := m.next()
		if e != nil {
			return m, e
		}
		if len(frame.Event) > 0 {
			var ev struct {
				Seq  int64  `json:"seq"`
				Type string `json:"type"`
				Data struct {
					Workdir string `json:"workdir"`
				} `json:"data"`
			}
			if json.Unmarshal(frame.Event, &ev) == nil {
				if ev.Seq > m.lastSeq {
					m.lastSeq = ev.Seq
				}
				if wantWorkdir != "" && ev.Type == "session.created" && strings.TrimSpace(ev.Data.Workdir) != "" {
					gotWorkdir := evalOrAbs(ev.Data.Workdir)
					if gotWorkdir != "" && gotWorkdir != wantWorkdir {
						return m, fmt.Errorf("magi session %q workdir mismatch: daemon opened %q, expected %q", m.id, gotWorkdir, wantWorkdir)
					}
				}
			}
		}
		if frame.Live {
			break
		}
	}
	err = m.conn.SetDeadline(time.Time{})
	return m, err
}
func (m *magiConversation) next() (f magiFrame, err error) {
	if !m.events.Scan() {
		if e := m.events.Err(); e != nil {
			return f, e
		}
		return f, io.ErrUnexpectedEOF
	}
	if err = json.Unmarshal(m.events.Bytes(), &f); err != nil {
		return
	}
	if !f.OK || f.Over {
		return f, fmt.Errorf("magi transcript ended: %s", f.Err)
	}
	return
}
func parseMagiOptionItems(raw json.RawMessage) []string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	var items []json.RawMessage
	if json.Unmarshal(trimmed, &items) != nil {
		return nil
	}
	var out []string
	for _, item := range items {
		var s string
		if json.Unmarshal(item, &s) == nil {
			if clean := strings.TrimSpace(s); clean != "" {
				out = append(out, clean)
			}
			continue
		}
		var obj map[string]any
		if json.Unmarshal(item, &obj) == nil {
			label, _ := obj["label"].(string)
			if strings.TrimSpace(label) == "" {
				label, _ = obj["title"].(string)
			}
			if strings.TrimSpace(label) == "" {
				label, _ = obj["value"].(string)
			}
			label = strings.TrimSpace(label)
			if label == "" {
				continue
			}
			if desc, _ := obj["description"].(string); strings.TrimSpace(desc) != "" {
				out = append(out, label+" — "+strings.TrimSpace(desc))
			} else {
				out = append(out, label)
			}
		}
	}
	return out
}

func extractMagiQuestion(dataRaw json.RawMessage) (callID, question string, options []string) {
	if len(bytes.TrimSpace(dataRaw)) == 0 {
		return "", "", nil
	}
	var d struct {
		CallID    string          `json:"callId"`
		CallIDAlt string          `json:"call_id"`
		ID        string          `json:"id"`
		Question  string          `json:"question"`
		Prompt    string          `json:"prompt"`
		Message   string          `json:"message"`
		Options   json.RawMessage `json:"options"`
		Choices   json.RawMessage `json:"choices"`
		Questions []struct {
			Question string          `json:"question"`
			Prompt   string          `json:"prompt"`
			Options  json.RawMessage `json:"options"`
			Choices  json.RawMessage `json:"choices"`
		} `json:"questions"`
	}
	if json.Unmarshal(dataRaw, &d) != nil {
		return "", "", nil
	}
	for _, cand := range []string{d.CallID, d.CallIDAlt, d.ID} {
		if strings.TrimSpace(cand) != "" {
			callID = strings.TrimSpace(cand)
			break
		}
	}
	for _, cand := range []string{d.Question, d.Prompt, d.Message} {
		if strings.TrimSpace(cand) != "" {
			question = strings.TrimSpace(cand)
			break
		}
	}
	options = parseMagiOptionItems(d.Options)
	if len(options) == 0 {
		options = parseMagiOptionItems(d.Choices)
	}
	if len(d.Questions) > 0 {
		var qLines []string
		for _, item := range d.Questions {
			q := strings.TrimSpace(item.Question)
			if q == "" {
				q = strings.TrimSpace(item.Prompt)
			}
			if q != "" {
				qLines = append(qLines, q)
			}
			if len(options) == 0 {
				opts := parseMagiOptionItems(item.Options)
				if len(opts) == 0 {
					opts = parseMagiOptionItems(item.Choices)
				}
				options = append(options, opts...)
			}
		}
		if question == "" && len(qLines) > 0 {
			question = strings.Join(qLines, "\n")
		}
	}
	return callID, question, options
}

func formatMagiQuestionText(question string, options []string) string {
	question = strings.TrimSpace(question)
	if question == "" {
		return ""
	}
	if len(options) == 0 {
		return question
	}
	var b strings.Builder
	b.WriteString(question)
	for _, opt := range options {
		if clean := strings.TrimSpace(opt); clean != "" {
			b.WriteString("\n- ")
			b.WriteString(clean)
		}
	}
	return b.String()
}

func (m *magiConversation) turn(ctx context.Context, prompt string, writeSession bool, emit func(string), question port.NativeQuestionHandler, questionText *string, onSubmitted func() func()) (string, string, bool, bool, error) {
	if err := m.call(ctx, "submit", prompt); err != nil {
		return "", "", false, false, err
	}
	if onSubmitted != nil {
		defer onSubmitted()()
	}
	var withdraw func()
	var currentCall string
	defer func() {
		if withdraw != nil {
			withdraw()
		}
	}()
	var failure error
	var wire bytes.Buffer
	started := false
	needsUserInput := false
	handledLiveQuestion := false
	for {
		f, err := m.next()
		if err != nil {
			if failure != nil {
				err = failure
			}
			return wire.String(), m.id, needsUserInput, handledLiveQuestion, err
		}
		if len(f.Event) == 0 {
			continue
		}
		var ev struct {
			Seq       int64
			Type      string
			SessionID string          `json:"sessionId"`
			CallID    string          `json:"callId"`
			CallIDAlt string          `json:"call_id"`
			Data      json.RawMessage `json:"data"`
		}
		if err = json.Unmarshal(f.Event, &ev); err != nil {
			return "", "", needsUserInput, handledLiveQuestion, err
		}
		if ev.SessionID != m.id || (ev.Seq > 0 && ev.Seq <= m.lastSeq) {
			continue
		}
		if ev.Seq > 0 {
			m.lastSeq = ev.Seq
		}
		if ev.Type == "prompt.submitted" {
			started = true
		}
		if !started {
			continue
		}
		var basicData struct {
			Recovered bool
			Message   string
			CallID    string `json:"callId"`
			CallIDAlt string `json:"call_id"`
			Name      string `json:"name"`
		}
		_ = json.Unmarshal(ev.Data, &basicData)
		basicCallID := strings.TrimSpace(basicData.CallID)
		if basicCallID == "" {
			basicCallID = strings.TrimSpace(basicData.CallIDAlt)
		}
		if basicCallID == "" {
			basicCallID = strings.TrimSpace(ev.CallID)
		}
		if basicCallID == "" {
			basicCallID = strings.TrimSpace(ev.CallIDAlt)
		}
		switch strings.ToLower(strings.TrimSpace(ev.Type)) {
		case "permission.requested":
			dec := ""
			if basicCallID != "" {
				dec = "allow"
				if !writeSession {
					switch strings.ToLower(strings.TrimSpace(basicData.Name)) {
					case "write", "edit", "multiedit", "coding_task":
						dec = "deny"
					}
				}
				_ = m.rpc(ctx, map[string]string{
					"method":   "permission",
					"session":  m.id,
					"callId":   basicCallID,
					"decision": dec,
				})
			}
			permFrame := enrichMagiPermissionFrame(f.Event, dec)
			emit(string(permFrame))
			if wire.Len()+len(permFrame)+1 > maxDelegateCaptureBytes {
				return "", "", needsUserInput, handledLiveQuestion, errors.New("magi answer exceeds capture limit")
			}
			wire.Write(permFrame)
			wire.WriteByte('\n')
			continue
		case "question.answered", "question_answered", "user_input.answered":
			if (basicCallID == "" || basicCallID == currentCall) && withdraw != nil {
				withdraw()
				withdraw = nil
			}
			continue
		case "question.requested", "question_requested", "user_input.requested", "request_user_input":
			callID, qText, qOpts := extractMagiQuestion(ev.Data)
			if callID == "" {
				callID = basicCallID
			}
			if formatted := formatMagiQuestionText(qText, qOpts); formatted != "" && questionText != nil {
				*questionText = formatted
			}
			if question != nil && callID != "" && strings.TrimSpace(qText) != "" {
				if withdraw != nil {
					withdraw()
				}
				currentCall = callID
				withdraw, err = question(callID, qText, qOpts, func(ctx context.Context, answer string) error {
					return m.rpc(ctx, map[string]string{"method": "answer", "session": m.id, "callId": callID, "answer": answer})
				})
				if err != nil {
					return "", "", false, handledLiveQuestion, err
				}
				handledLiveQuestion = true
				continue
			}
			needsUserInput = true
			if callID != "" {
				_ = m.rpc(ctx, map[string]string{
					"method":  "answer",
					"session": m.id,
					"callId":  callID,
					"answer":  "사용자 확인이 필요합니다. 질문과 선택지를 텍스트 응답으로 정리해 마무리해 주세요.",
				})
			}
			continue
		}
		emit(string(f.Event))
		switch ev.Type {
		case "error", "turn.failed":
			if !basicData.Recovered && ctx.Err() == nil {
				if failure == nil {
					failure = fmt.Errorf("magi turn: %s", basicData.Message)
					// The provider may emit its accounting frame just after its error.
					if m.conn == nil {
						return wire.String(), m.id, needsUserInput, handledLiveQuestion, failure
					}
					_ = m.conn.SetReadDeadline(time.Now().Add(time.Second))
					defer m.conn.SetReadDeadline(time.Time{})
				}
			}
		case "part.appended", "step.finished", "usage.updated", "turn.usage", "message.finished", "turn.finished",
			"permission.resolved", "permission.note", "note", "system.note", "notice", "warning":
			if frameRequestsUserInput(f.Event) {
				if q := harnessQuestionText(string(f.Event)); q != "" && questionText != nil {
					*questionText = q
				}
			}
			if wire.Len()+len(f.Event)+1 > maxDelegateCaptureBytes {
				return "", "", needsUserInput, handledLiveQuestion, errors.New("magi answer exceeds capture limit")
			}
			wire.Write(f.Event)
			wire.WriteByte('\n')
			if ev.Type == "turn.finished" {
				return wire.String(), m.id, needsUserInput, handledLiveQuestion, failure
			}
		}
	}
}

func enrichMagiPermissionFrame(raw json.RawMessage, decision string) []byte {
	dec := strings.TrimSpace(decision)
	if dec == "" {
		return raw
	}
	var frame map[string]any
	if err := json.Unmarshal(raw, &frame); err != nil {
		return raw
	}
	dataMap, ok := frame["data"].(map[string]any)
	if !ok {
		dataMap = map[string]any{}
		frame["data"] = dataMap
	}
	if _, exists := dataMap["decision"]; !exists {
		dataMap["decision"] = dec
	}
	b, err := json.Marshal(frame)
	if err != nil {
		return raw
	}
	return b
}
