// Package peermcp serves MCP over a private, per-worker Unix socket. The stdio
// subprocess only relays bytes; case attribution and tool execution stay in NERV.
package peermcp

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/port"
	"io"
	"net"
	"os"
	"sync"
	"time"
)

type Server struct {
	mu     sync.RWMutex
	active port.PeerTools
	turn   context.Context
}

func (s *Server) Bind(ctx context.Context) func() {
	s.mu.Lock()
	s.active = port.CasePeerTools(ctx)
	s.turn = ctx
	s.mu.Unlock()
	return func() { s.mu.Lock(); s.active = nil; s.turn = nil; s.mu.Unlock() }
}
func (s *Server) Listen(ctx context.Context, path, token string) (func(), error) {
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(path, 0600); err != nil {
		l.Close()
		return nil, err
	}
	lifetime, stop := context.WithCancel(ctx)
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			go func() {
				defer c.Close()
				cancel := context.AfterFunc(lifetime, func() { c.Close() })
				defer cancel()
				c.SetReadDeadline(time.Now().Add(5 * time.Second))
				b := make([]byte, len(token))
				if _, e := io.ReadFull(c, b); e != nil || subtle.ConstantTimeCompare(b, []byte(token)) != 1 {
					return
				}
				c.SetReadDeadline(time.Time{})
				s.serve(c)
			}()
		}
	}()
	return func() { stop(); l.Close() }, nil
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		Protocol  string          `json:"protocolVersion"`
	} `json:"params"`
}

func toolsList() []any {
	schema := func(properties map[string]any, required []string) any {
		return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
	}
	props := map[string]any{}
	for k, d := range map[string]string{"node": "For a remote seat only, copy its node from list_peers. Its operator must approve the request and release the result.", "key": "Stable idempotency key for this handoff; reuse for retries", "seat": "Target seat from list_peers", "todo_id": "Optional stable NERV todo ID when known; omit for a step-level handoff", "request": "Self-contained task, evidence, relevant repo and revision", "expected": "Result the owner needs"} {
		props[k] = map[string]string{"type": "string", "description": d}
	}
	todo := schema(map[string]any{"id": map[string]string{"type": "string"}, "title": map[string]string{"type": "string"}, "status": map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "done", "failed", "skipped"}}}, []string{"title", "status"})
	text := map[string]string{"type": "string"}
	return []any{
		map[string]any{"name": "open_worktree", "description": "For Git case work, open the preallocated case checkout and use the returned workdir for edits and tests. Repeated calls reuse the checkout.", "inputSchema": schema(map[string]any{}, []string{})},
		map[string]any{"name": "close_worktree", "description": "Finish editing the current Git case checkout after tests. NERV handles commit, integration and cleanup after the turn returns. Reopen before further edits.", "inputSchema": schema(map[string]any{}, []string{})},
		map[string]any{"name": "get_assignment", "description": "Read the goal, request, working directory, current step, completion condition and steering for this case assignment.", "inputSchema": schema(map[string]any{}, []string{})},
		map[string]any{"name": "list_handoffs", "description": "Read this case’s persisted outgoing peer requests, linked Todo and child case IDs, status and returned results.", "inputSchema": schema(map[string]any{}, []string{})},
		map[string]any{"name": "ask_operator", "description": "Ask the operator through the decision inbox and wait for a selected option or free-text answer in this turn.", "inputSchema": schema(map[string]any{"question": text, "options": map[string]any{"type": "array", "items": text}}, []string{"question"})},
		map[string]any{"name": "submit_result", "description": "Record a report or evidence for this assignment and optional Todo. Include commit or test details in report. Reuse key on retries. Submission does not mark work complete.", "inputSchema": schema(map[string]any{"key": text, "todo_id": text, "report": text}, []string{"key", "report"})},
		map[string]any{"name": "list_todos", "description": "Read the current assignment’s ordered Todo items, stable IDs and revision.", "inputSchema": schema(map[string]any{}, []string{})},
		map[string]any{"name": "update_todos", "description": "Save the complete ordered checklist for this assignment. Use the revision from list_todos. Keep IDs for renames and moves, omit IDs for new tasks, and omit withdrawn tasks from the list.", "inputSchema": schema(map[string]any{"revision": map[string]string{"type": "string"}, "items": map[string]any{"type": "array", "items": todo}}, []string{"revision", "items"})},
		map[string]any{"name": "case_history", "description": "Find case IDs and goals in this zone, or read recorded results by case_id. Optional query filters IDs and goals.", "inputSchema": schema(map[string]any{"case_id": map[string]string{"type": "string"}, "query": map[string]string{"type": "string"}}, []string{})},
		map[string]any{"name": "seat_instructions", "description": "Read this seat's configured instructions and explicit operator corrections.", "inputSchema": schema(map[string]any{}, []string{})},
		map[string]any{"name": "team_roles", "description": "Read current team responsibilities (R&R) for this zone to see which teammate agent owns each area.", "inputSchema": schema(map[string]any{}, []string{})},
		map[string]any{"name": "list_peers", "description": "List eligible teammate agents (seats) you can hand off or delegate work to when a task belongs to another agent's responsibility, tools, or independent verification.", "inputSchema": schema(map[string]any{}, []string{})},
		map[string]any{"name": "request_work", "description": "Hand off (delegate) a task to another teammate agent's session via NERV. Use after checking team_roles/list_peers when work belongs to another agent's R&R. Continue independent work or end the current turn to receive results. To report back on an assigned handoff, return your final answer; request_work creates another assignment.", "inputSchema": schema(props, []string{"key", "seat", "request", "expected"})},
		map[string]any{"name": "nerv_system_guide", "description": "Read NERV's complete system specification, standard glossary (node, workspace, project, repository, connector, deployment target, release), workflow rules, and available NERV MCP tools.", "inputSchema": schema(map[string]any{"topic": map[string]any{"type": "string", "enum": []string{"all", "glossary", "cases", "releases", "settings"}}}, []string{})},
		map[string]any{"name": "nerv_workspace_overview", "description": "Inspect current NERV zone settings: workspaces, repositories, connectors (non-secret status), deployment targets, configured agent seats, and team R&R.", "inputSchema": schema(map[string]any{}, []string{})},
		map[string]any{"name": "nerv_case_overview", "description": "Inspect NERV cases and inbox pending decisions in the current zone. Omit case_id to list cases (optionally filtered by query), or provide case_id to inspect steps, pending decisions, and recent agent outputs.", "inputSchema": schema(map[string]any{"case_id": text, "query": text}, []string{})},
		map[string]any{"name": "nerv_release_overview", "description": "Inspect NERV deployment targets and releases, including readiness status, blockers (why a release is blocked), test milestones, included cases/issues, and CI results. Omit release_id to list all releases, or specify release_id for full detail.", "inputSchema": schema(map[string]any{"release_id": text}, []string{})},
		map[string]any{"name": "nerv_release_update_plan", "description": "Update mutable fields of a non-finalized release (version, title, candidate_sha, rollback_ref, included_cases, included_issues) when the operator explicitly asks to modify it.", "inputSchema": schema(map[string]any{"release_id": text, "version": text, "title": text, "candidate_sha": text, "rollback_ref": text, "included_cases": map[string]any{"type": "array", "items": text}, "included_issues": map[string]any{"type": "array", "items": text}}, []string{"release_id"})},
		map[string]any{"name": "nerv_release_update_milestone", "description": "Update a release verification milestone's status (pending, running, passed, failed) and optional test evidence when the operator asks to record or update a check.", "inputSchema": schema(map[string]any{"release_id": text, "milestone_id": text, "status": map[string]any{"type": "string", "enum": []string{"pending", "running", "passed", "failed"}}, "artifact_uri": text, "evidence_name": text, "evidence_value": text, "evidence_url": text}, []string{"release_id", "milestone_id", "status"})},
		map[string]any{"name": "nerv_ui_guide", "description": "Guide the operator directly on the NERV web console using UI commands (navigate, scroll, highlight, attention coachmark/spotlight, notify). Use highlight for simple pulse focus and attention (coachmark or spotlight) when showing an explanatory message on a specific UI element or item.", "inputSchema": schema(map[string]any{"commands": map[string]any{"type": "array", "items": schema(map[string]any{"type": map[string]any{"type": "string", "enum": []string{"navigate", "highlight", "attention", "scroll", "notify"}}, "path": text, "selector": text, "target_id": text, "style": map[string]any{"type": "string", "enum": []string{"coachmark", "spotlight", "pulse"}}, "message": text, "position": map[string]any{"type": "string", "enum": []string{"top", "bottom", "left", "right"}}, "level": map[string]any{"type": "string", "enum": []string{"info", "warning", "error"}}, "description": text}, []string{"type"})}}, []string{"commands"})},
	}
}
func (s *Server) serve(c io.ReadWriter) {
	lines := bufio.NewScanner(c)
	lines.Buffer(make([]byte, 4096), 1<<20)
	enc := json.NewEncoder(c)
	for lines.Scan() {
		var q request
		if json.Unmarshal(lines.Bytes(), &q) != nil {
			return
		}
		if q.ID == nil {
			continue
		}
		resp := map[string]any{"jsonrpc": "2.0", "id": q.ID}
		var result any
		switch q.Method {
		case "initialize":
			version := q.Params.Protocol
			switch version {
			case "2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25":
			default:
				version = "2025-11-25"
			}
			result = map[string]any{
				"protocolVersion": version,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]string{"name": "nerv", "version": "1"},
				"instructions":    "NERV system, case, release, and collaboration tools. Use nerv_system_guide to understand NERV's architecture, terminology, and workflow rules. Use nerv_workspace_overview, nerv_case_overview, and nerv_release_overview to inspect live workspaces, settings, cases, inbox decisions, and release blockers before answering operator questions. Use nerv_release_update_plan or nerv_release_update_milestone only when the operator asks to change a release. For Git implementation assignments use open_worktree before editing and close_worktree after testing; work only inside that checkout. During a case assignment, use list_todos and update_todos to revise the ordered plan. When a task belongs to another teammate agent's R&R, call team_roles and list_peers and use request_work to hand it off.",
			}
		case "ping":
			result = map[string]any{}
		case "tools/list":
			result = map[string]any{"tools": toolsList()}
		case "tools/call":
			s.mu.RLock()
			fn, ctx := s.active, s.turn
			s.mu.RUnlock()
			var data any
			var err error
			if fn == nil || ctx.Err() != nil {
				err = errors.New("no active case assignment")
			} else {
				data, err = fn(ctx, q.Params.Name, q.Params.Arguments)
			}
			var text string
			if err != nil {
				text = err.Error()
			} else {
				b, e := json.Marshal(data)
				if e != nil {
					return
				}
				text = string(b)
			}
			result = map[string]any{"isError": err != nil, "content": []any{map[string]string{"type": "text", "text": text}}}
		default:
			resp["error"] = map[string]any{"code": -32601, "message": "method not found"}
		}
		if result != nil {
			resp["result"] = result
		}
		if enc.Encode(resp) != nil {
			return
		}
	}
}
func Relay(path string) error {
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return fmt.Errorf("connect peer MCP: %w", err)
	}
	defer c.Close()
	if _, err = io.WriteString(c, os.Getenv("NERV_PEER_TOKEN")); err != nil {
		return err
	}
	go func() { _, _ = io.Copy(c, os.Stdin); _ = c.CloseWrite() }()
	_, err = io.Copy(os.Stdout, c)
	return err
}
