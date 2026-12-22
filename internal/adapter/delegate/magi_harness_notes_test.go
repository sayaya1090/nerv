package delegate

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"testing"
)

func TestMagiHarnessNotice_NormalizeAgentStreamLine(t *testing.T) {
	cases := []struct {
		name string
		line string
		want string
	}{
		{
			name: "permission.requested with tool, decision, and note",
			line: `{"type":"permission.requested","data":{"callId":"c1","name":"write","decision":"deny","note":"read-only consult mode"}}`,
			want: "[permission] write (deny): read-only consult mode",
		},
		{
			name: "permission.note message only",
			line: `{"type":"permission.note","data":{"message":"write access restricted to cell worktree"}}`,
			want: "[permission] write access restricted to cell worktree",
		},
		{
			name: "permission.resolved with tool and outcome",
			line: `{"type":"permission.resolved","data":{"tool":"bash","outcome":"allow","reason":"approved by policy"}}`,
			want: "[permission] bash (allow): approved by policy",
		},
		{
			name: "harness note event",
			line: `{"type":"note","data":{"message":"using cached workspace index"}}`,
			want: "[note] using cached workspace index",
		},
		{
			name: "harness warning event",
			line: `{"type":"warning","data":{"message":"context window nearing limit"}}`,
			want: "[warning] context window nearing limit",
		},
		{
			name: "status non-compacting message",
			line: `{"type":"status","data":{"status":"info","message":"loaded 3 MCP tools"}}`,
			want: "[note] loaded 3 MCP tools",
		},
		{
			name: "part.appended permission-note kind",
			line: `{"type":"part.appended","data":{"role":"system","part":{"kind":"permission-note","text":"tool edit denied outside workspace"}}}`,
			want: "[permission] tool edit denied outside workspace",
		},
		{
			name: "part.appended note kind",
			line: `{"type":"part.appended","data":{"role":"system","part":{"kind":"note","text":"session resumed cleanly"}}}`,
			want: "[note] session resumed cleanly",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := normalizeAgentStreamLine(tc.line)
			if got != tc.want {
				t.Fatalf("normalizeAgentStreamLine:\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
}

func TestMagiResidentTurn_EmitsAndCapturesPermissionAndHarnessNotes(t *testing.T) {
	dir := makeShortTestSocketDir(t)
	socket := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var gotPermDecision string
	doneSrv := make(chan struct{})
	go func() {
		defer close(doneSrv)
		for i := 0; i < 2; i++ {
			conn, aErr := ln.Accept()
			if aErr != nil {
				return
			}
			var req map[string]any
			_ = json.NewDecoder(conn).Decode(&req)
			if req["method"] == "permission" {
				gotPermDecision, _ = req["decision"].(string)
			}
			_, _ = conn.Write([]byte(`{"ok":true}` + "\n"))
			_ = conn.Close()
		}
	}()

	frames := strings.NewReader(strings.Join([]string{
		`{"ok":true,"event":{"seq":1,"type":"prompt.submitted","sessionId":"agent","data":{}}}`,
		`{"ok":true,"event":{"seq":2,"type":"permission.requested","sessionId":"agent","data":{"callId":"perm-1","name":"write","note":"consult workspace is read-only"}}}`,
		`{"ok":true,"event":{"seq":3,"type":"permission.note","sessionId":"agent","data":{"message":"fell back to read-only inspection"}}}`,
		`{"ok":true,"event":{"seq":4,"type":"warning","sessionId":"agent","data":{"message":"sandbox denied file write"}}}`,
		`{"ok":true,"event":{"seq":5,"type":"part.appended","sessionId":"agent","data":{"role":"assistant","part":{"kind":"text","text":"최종 답변"}}}}`,
		`{"ok":true,"event":{"seq":6,"type":"turn.finished","sessionId":"agent","data":{"usage":{"in":10,"out":5}}}}`,
	}, "\n") + "\n")

	m := magiConversation{socket: socket, id: "agent", events: bufio.NewScanner(frames)}
	var emitted []string
	wire, _, _, _, err := m.turn(context.Background(), "check", false, func(line string) {
		if norm := normalizeAgentStreamLine(line); norm != "" {
			emitted = append(emitted, norm)
		}
	}, nil, nil, nil)
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	<-doneSrv

	if gotPermDecision != "deny" {
		t.Fatalf("expected read-only write permission auto-decision 'deny', got %q", gotPermDecision)
	}
	joinedEmitted := strings.Join(emitted, "\n")
	for _, want := range []string{
		"[permission] write (deny): consult workspace is read-only",
		"[permission] fell back to read-only inspection",
		"[warning] sandbox denied file write",
		"최종 답변",
	} {
		if !strings.Contains(joinedEmitted, want) {
			t.Fatalf("expected emitted stream to contain %q, got:\n%s", want, joinedEmitted)
		}
	}
	for _, wantWire := range []string{`"permission.requested"`, `"decision":"deny"`, `"permission.note"`, `"warning"`} {
		if !strings.Contains(wire, wantWire) {
			t.Fatalf("expected captured wire to contain %s, got:\n%s", wantWire, wire)
		}
	}
	// Ensure NormalizeMagiOutput keeps the clean assistant answer unpolluted by harness notes.
	cleanAns, tokens := NormalizeMagiOutput(wire, false)
	if cleanAns != "최종 답변" || tokens != 15 {
		t.Fatalf("NormalizeMagiOutput: got (%q, %d), want (%q, 15)", cleanAns, tokens, "최종 답변")
	}
}
