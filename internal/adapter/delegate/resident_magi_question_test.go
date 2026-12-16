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

func makeShortTestSocketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "mg")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestMagiTurnHandlesObjectOptionsAndQuestionsArray(t *testing.T) {
	t.Parallel()
	dir := makeShortTestSocketDir(t)
	socket := filepath.Join(dir, "d.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	calls := make(chan map[string]string, 2)
	go func() {
		for range 2 {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			var payload map[string]string
			if err := json.NewDecoder(conn).Decode(&payload); err == nil {
				calls <- payload
				_ = json.NewEncoder(conn).Encode(map[string]bool{"ok": true})
			}
			conn.Close()
		}
	}()

	frames := strings.NewReader(`{"ok":true,"event":{"seq":1,"type":"prompt.submitted","sessionId":"agent"}}
{"ok":true,"event":{"seq":2,"type":"question.requested","sessionId":"agent","data":{"call_id":"q-obj-1","questions":[{"question":"어느 범위로 배포할까요?","options":[{"label":"스테이징","description":"검증 환경"},{"label":"운영","description":"전체 트래픽"}]}]}}}
{"ok":true,"event":{"seq":3,"type":"question.answered","sessionId":"agent","data":{"call_id":"q-obj-1"}}}
{"ok":true,"event":{"seq":4,"type":"turn.finished","sessionId":"agent"}}
`)
	m := magiConversation{socket: socket, id: "agent", events: bufio.NewScanner(frames)}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var qText string
	var gotQ string
	var gotOpts []string
	_, _, needs, handledLive, err := m.turn(ctx, "배포 진행", true, func(string) {}, func(id, question string, options []string, reply func(context.Context, string) error) (func(), error) {
		if id != "q-obj-1" {
			t.Fatalf("callID = %q, want q-obj-1", id)
		}
		gotQ = question
		gotOpts = options
		return func() {}, reply(ctx, options[0])
	}, &qText, nil)
	if err != nil {
		t.Fatalf("magi turn failed on structured options: %v", err)
	}
	if needs || !handledLive {
		t.Fatalf("expected needs=false & handledLive=true, got needs=%v handledLive=%v", needs, handledLive)
	}
	if gotQ != "어느 범위로 배포할까요?" || len(gotOpts) != 2 || !strings.Contains(gotOpts[0], "스테이징") {
		t.Fatalf("unexpected parsed question/options: q=%q opts=%v", gotQ, gotOpts)
	}
	if first := <-calls; first["method"] != "submit" {
		t.Fatalf("expected submit RPC, got %+v", first)
	}
	if ans := <-calls; ans["method"] != "answer" || ans["callId"] != "q-obj-1" || !strings.Contains(ans["answer"], "스테이징") {
		t.Fatalf("unexpected answer RPC: %+v", ans)
	}
}

func TestMagiTurnAskUserToolCallWithoutLiveEventPreservesNeedsUserInput(t *testing.T) {
	t.Parallel()
	dir := makeShortTestSocketDir(t)
	socket := filepath.Join(dir, "d.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		var payload map[string]string
		_ = json.NewDecoder(conn).Decode(&payload)
		_ = json.NewEncoder(conn).Encode(map[string]bool{"ok": true})
		conn.Close()
	}()

	frames := strings.NewReader(`{"ok":true,"event":{"seq":1,"type":"prompt.submitted","sessionId":"agent"}}
{"ok":true,"event":{"seq":2,"type":"part.appended","sessionId":"agent","data":{"part":{"type":"tool_call","toolCall":{"name":"ask_user","input":{"question":"PR 머지 방식을 선택해 주세요","options":[{"label":"squash"},{"label":"rebase"}]}}}}}}
{"ok":true,"event":{"seq":3,"type":"turn.finished","sessionId":"agent"}}
`)
	m := magiConversation{socket: socket, id: "agent", events: bufio.NewScanner(frames)}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var qText string
	raw, _, needs, handledLive, err := m.turn(ctx, "작업", true, func(string) {}, func(string, string, []string, func(context.Context, string) error) (func(), error) {
		t.Fatalf("live handler should not be invoked when no question.requested event arrived")
		return nil, nil
	}, &qText, nil)
	if err != nil {
		t.Fatalf("turn error: %v", err)
	}
	if handledLive {
		t.Fatalf("expected handledLive=false when magi only emitted part.appended ask_user")
	}
	effectiveNeeds := needs || (!handledLive && DetectHarnessUserInputRequest(raw))
	if !effectiveNeeds {
		t.Fatalf("expected effectiveNeeds=true so case escalates to /inbox, raw=%s", raw)
	}
	if !strings.Contains(qText, "PR 머지 방식을 선택해 주세요") || !strings.Contains(qText, "squash") {
		t.Fatalf("expected captured questionText, got %q", qText)
	}
}

func TestMagiTurnQuestionRequestedWithoutHandlerCapturesQuestionText(t *testing.T) {
	t.Parallel()
	dir := makeShortTestSocketDir(t)
	socket := filepath.Join(dir, "d.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	go func() {
		for range 2 {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			var payload map[string]string
			_ = json.NewDecoder(conn).Decode(&payload)
			_ = json.NewEncoder(conn).Encode(map[string]bool{"ok": true})
			conn.Close()
		}
	}()

	frames := strings.NewReader(`{"ok":true,"event":{"seq":1,"type":"prompt.submitted","sessionId":"agent"}}
{"ok":true,"event":{"seq":2,"type":"question.requested","sessionId":"agent","data":{"callId":"c-no-h","question":"계속 진행할까요?","options":["예","아니오"]}}}
{"ok":true,"event":{"seq":3,"type":"turn.finished","sessionId":"agent"}}
`)
	m := magiConversation{socket: socket, id: "agent", events: bufio.NewScanner(frames)}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var qText string
	_, _, needs, handledLive, err := m.turn(ctx, "작업", true, func(string) {}, nil, &qText, nil)
	if err != nil {
		t.Fatalf("turn error: %v", err)
	}
	if !needs || handledLive {
		t.Fatalf("expected needs=true & handledLive=false, got needs=%v handledLive=%v", needs, handledLive)
	}
	if !strings.Contains(qText, "계속 진행할까요?") || !strings.Contains(qText, "예") {
		t.Fatalf("expected formatted questionText, got %q", qText)
	}
}
