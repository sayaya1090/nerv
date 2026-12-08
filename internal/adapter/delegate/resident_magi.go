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

func openMagiConversation(ctx context.Context, dir, resume string, exit <-chan struct{}) (m magiConversation, err error) {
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
	for {
		frame, e := m.next()
		if e != nil {
			return m, e
		}
		if len(frame.Event) > 0 {
			var e struct{ Seq int64 }
			if json.Unmarshal(frame.Event, &e) == nil && e.Seq > m.lastSeq {
				m.lastSeq = e.Seq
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
func (m *magiConversation) turn(ctx context.Context, prompt string, writeSession bool, emit func(string), question port.NativeQuestionHandler, onSubmitted func() func()) (string, string, bool, error) {
	if err := m.call(ctx, "submit", prompt); err != nil {
		return "", "", false, err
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
	var wire bytes.Buffer
	started := false
	needsUserInput := false
	for {
		f, err := m.next()
		if err != nil {
			return "", "", needsUserInput, err
		}
		if len(f.Event) == 0 {
			continue
		}
		var ev struct {
			Seq       int64
			Type      string
			SessionID string `json:"sessionId"`
			Data      struct {
				Question  string
				Options   []string
				Recovered bool
				Message   string
				CallID    string `json:"callId"`
				Name      string `json:"name"`
			}
		}
		if err = json.Unmarshal(f.Event, &ev); err != nil {
			return "", "", needsUserInput, err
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
		switch ev.Type {
		case "permission.requested":
			if ev.Data.CallID != "" {
				dec := "allow"
				if !writeSession {
					switch strings.ToLower(strings.TrimSpace(ev.Data.Name)) {
					case "write", "edit", "multiedit", "coding_task":
						dec = "deny"
					}
				}
				_ = m.rpc(ctx, map[string]string{
					"method":   "permission",
					"session":  m.id,
					"callId":   ev.Data.CallID,
					"decision": dec,
				})
			}
			continue
		case "question.answered":
			if ev.Data.CallID == currentCall && withdraw != nil {
				withdraw()
				withdraw = nil
			}
			continue
		case "question.requested":
			if question != nil && ev.Data.CallID != "" {
				if withdraw != nil {
					withdraw()
				}
				callID := ev.Data.CallID
				currentCall = callID
				withdraw, err = question(callID, ev.Data.Question, ev.Data.Options, func(ctx context.Context, answer string) error {
					return m.rpc(ctx, map[string]string{"method": "answer", "session": m.id, "callId": callID, "answer": answer})
				})
				if err != nil {
					return "", "", false, err
				}
				continue
			}
			needsUserInput = true
			if ev.Data.CallID != "" {
				_ = m.rpc(ctx, map[string]string{
					"method":  "answer",
					"session": m.id,
					"callId":  ev.Data.CallID,
					"answer":  "사용자 확인이 필요합니다. 질문과 선택지를 텍스트 응답으로 정리해 마무리해 주세요.",
				})
			}
			continue
		}
		emit(string(f.Event))
		switch ev.Type {
		case "error", "turn.failed":
			if !ev.Data.Recovered && ctx.Err() == nil {
				return "", "", needsUserInput, fmt.Errorf("magi turn: %s", ev.Data.Message)
			}
		case "part.appended", "turn.finished":
			if wire.Len()+len(f.Event)+1 > maxDelegateCaptureBytes {
				return "", "", needsUserInput, errors.New("magi answer exceeds capture limit")
			}
			wire.Write(f.Event)
			wire.WriteByte('\n')
			if ev.Type == "turn.finished" {
				return wire.String(), m.id, needsUserInput, nil
			}
		}
	}
}
