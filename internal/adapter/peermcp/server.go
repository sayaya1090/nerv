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
	strField := func(desc string) map[string]string {
		return map[string]string{"type": "string", "description": desc}
	}
	enumField := func(vals []string, desc string) map[string]any {
		return map[string]any{"type": "string", "enum": vals, "description": desc}
	}
	strArrayField := func(desc string) map[string]any {
		return map[string]any{"type": "array", "items": text, "description": desc}
	}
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
		map[string]any{
			"name":        "nerv_system_guide",
			"description": "Read NERV's live embedded development documentation (docs/AGENT_GUIDE.md and docs/*.md) — the single source of truth for NERV's architecture, standard Korean/English glossary, console screens, canonical CSS selectors, release/case/access workflows, and blocking rules. Call with topic ('all', 'releases', 'cases', 'settings', 'access', 'architecture', 'ui') or request a specific doc filename (e.g. doc='RELEASE_PROJECTS.md', 'CONSOLE_ACCESS.md', 'WEB_UI.md') from available_docs.",
			"inputSchema": schema(map[string]any{
				"topic": enumField([]string{"all", "releases", "cases", "settings", "access", "architecture", "ui"}, "Optional topic bundle to load AGENT_GUIDE.md plus related development docs."),
				"doc":   strField("Optional exact Markdown filename under docs/ (e.g. 'AGENT_GUIDE.md', 'RELEASE_PROJECTS.md', 'CONSOLE_ACCESS.md', 'ARCHITECTURE.md') to read directly."),
			}, []string{}),
		},
		map[string]any{
			"name": "nerv_workspace_overview",
			"description": "Call this proactively when the operator asks about current NERV configuration, workspaces, repositories, external connectors (GitHub/GitLab/CI/Jira/Confluence status without secrets), deployment targets (projects), provisioned agent seats, or team R&R, OR before answering any question that depends on what resources exist in the current zone.",
			"inputSchema": schema(map[string]any{}, []string{}),
		},
		map[string]any{
			"name": "nerv_runtime_overview",
			"description": "Call this proactively when the operator asks about live runtime operations: currently running cases/sessions (active_runs), running peer delegations (delegates), scheduler/cron/webhook status (scheduler), token/USD cost usage (usage), document/knowledge vaults (vaults), or system health checks (doctor, secure zone only). Pass section='all' (default) or a specific section to focus the response.",
			"inputSchema": schema(map[string]any{
				"section": enumField([]string{"all", "runs", "scheduler", "cost", "vaults", "doctor"}, "Optional section filter: 'all' (default), 'runs', 'scheduler', 'cost', 'vaults', or 'doctor'."),
			}, []string{}),
		},
		map[string]any{
			"name": "nerv_case_overview",
			"description": "Call this proactively when the operator asks about cases, synced external issues (pulled from GitHub/GitLab/Jira/Linear connectors), 'why is this case stuck?', 'what is waiting in inbox?', or references a CASE-* or ISS-* ID. Omit case_id/issue_id to list both cases and synced external issues (with optional workspace_id or query filter). Provide case_id for full case details + linked issues, or issue_id for full external issue body, labels, and links.",
			"inputSchema": schema(map[string]any{
				"case_id":      strField("Exact case ID (e.g. CASE-18) to inspect in full detail including linked issues, Todo steps, pending decisions, and recent outputs."),
				"issue_id":     strField("Exact synced external issue ID (e.g. ISS-EXT-...) to inspect its full body, synced comments (discussion replies), labels, source repo, and external links."),
				"workspace_id": strField("Optional workspace ID to filter cases and synced external issues to that workspace scope."),
				"query":        strField("Optional case-insensitive substring filter applied to case IDs/goals and external issue titles/refs/repos."),
			}, []string{}),
		},
		map[string]any{
			"name": "nerv_release_overview",
			"description": "Call this proactively when the operator asks 'why is this release blocked?', 'what checks are left?', 'what is in this release?', or references a REL-* ID or deployment target. Returns live readiness status (ready boolean and exact human-readable blockers), test milestones, included cases/issues, candidate SHA, and CI dispatches. Omit release_id to list all deployment targets and releases with their blockers.",
			"inputSchema": schema(map[string]any{
				"release_id": strField("Exact release ID (e.g. REL-42) to inspect in full detail including readiness blockers and test schedule. Omit to list all releases in the current zone."),
			}, []string{}),
		},
		map[string]any{
			"name": "nerv_release_update_plan",
			"description": "Modify mutable fields of a non-finalized release (version, title, candidate_sha, rollback_ref, included_cases, included_issues). Call ONLY when the operator explicitly asks to fix, add, remove, or update a release plan. Always inspect the release with nerv_release_overview first so you do not overwrite unrelated items, change only what was requested, do NOT auto-deploy or advance to the next workflow stage, and follow up with nerv_ui_guide to point the operator to the updated release.",
			"inputSchema": schema(map[string]any{
				"release_id":      strField("Required target release ID (e.g. REL-42)."),
				"version":         strField("Optional new version string (e.g. v2.4.0)."),
				"title":           strField("Optional new release title."),
				"candidate_sha":   strField("Optional candidate commit SHA to release."),
				"rollback_ref":    strField("Optional rollback reference tag or commit SHA."),
				"included_cases":  strArrayField("Complete replacement list of included case IDs when changing included cases."),
				"included_issues": strArrayField("Complete replacement list of included issue IDs when changing included issues."),
			}, []string{"release_id"}),
		},
		map[string]any{
			"name": "nerv_release_update_milestone",
			"description": "Record or update a release verification milestone's status (pending, running, passed, failed) and optional test evidence. Call ONLY when the operator explicitly asks to update a verification check or record manual test evidence. Inspect the release with nerv_release_overview first to get the exact milestone_id. Note: 'waived' status cannot be set directly because it requires operator approval in the inbox.",
			"inputSchema": schema(map[string]any{
				"release_id":     strField("Required target release ID (e.g. REL-42)."),
				"milestone_id":   strField("Required milestone ID from nerv_release_overview's test_schedule."),
				"status":         enumField([]string{"pending", "running", "passed", "failed"}, "New verification status for the milestone."),
				"artifact_uri":   strField("Optional link or URI to the verification artifact or CI run."),
				"evidence_name":  strField("Optional short label for test evidence (e.g. 'QA report' or 'CI log'). Must be paired with evidence_value."),
				"evidence_value": strField("Optional summary or value of the test evidence. Must be paired with evidence_name."),
				"evidence_url":   strField("Optional HTTP/HTTPS URL to supporting evidence."),
			}, []string{"release_id", "milestone_id", "status"}),
		},
		map[string]any{
			"name": "nerv_ui_guide",
			"description": "Visually guide the operator, run interactive multi-step walkthroughs, or pre-fill form fields directly inside the NERV web console! Call this proactively whenever: (1) the operator asks where a setting/menu/feature is ('어디서 설정해?', '워크스페이스 어디서 바꿔?'), (2) the operator asks HOW to do a multi-step workflow or onboarding ('처음 설정 어떻게 해?', '릴리즈 절차 알려줘', '새 서비스 등록 순서 알려줘') — emit a SEQUENTIAL TOUR by putting multiple 'attention' steps (interleaved with 'navigate' or 'fill' across screens!) in one 'commands' array; the console automatically turns 2+ 'attention' commands into an interactive step-by-step walkthrough ('단계 1/3 -> 다음 -> 단계 2/3 -> 완료'), pausing for the user to click '다음' between steps! Example sequential tour: [{\"type\":\"navigate\",\"path\":\"/settings\"},{\"type\":\"attention\",\"selector\":\"#add-repo-btn\",\"style\":\"spotlight\",\"message\":\"1단계: 먼저 Git 저장소를 등록합니다.\"},{\"type\":\"navigate\",\"path\":\"/releases\"},{\"type\":\"attention\",\"selector\":\"#rel-tab-projects\",\"style\":\"spotlight\",\"message\":\"2단계: 배포 대상을 구성합니다.\"},{\"type\":\"attention\",\"selector\":\"#submit-new-release\",\"style\":\"coachmark\",\"message\":\"3단계: 새 릴리즈를 등록합니다.\"}], (3) you explain why a specific release/case/card is blocked and want to highlight it on screen, or (4) the operator asks you to fill in example values or set up a form (text, dropdowns, chips, checkboxes). SAFETY RULE: 'fill' never fills secrets/passwords and NEVER clicks submit/save/delete buttons; end with 'attention' on the submit button so the operator reviews and saves.",
			"inputSchema": schema(map[string]any{
				"commands": map[string]any{
					"type":        "array",
					"description": "Ordered list of UI guidance commands executed sequentially in the operator's browser tab.",
					"items": schema(map[string]any{
						"type":        enumField([]string{"navigate", "fill", "highlight", "attention", "scroll", "notify"}, "Command type: 'navigate' opens a console route, 'fill' populates form controls (text fields, dropdowns/selects, filter chips and chip groups via comma-separated values, checkboxes, switches) without clicking submit/save buttons, 'scroll' scrolls to an element, 'highlight' pulses an element without text, 'attention' shows a spotlight/coachmark overlay with message, 'notify' shows a toast."),
						"path":        strField("Internal console route for 'navigate' (e.g. '/inbox', '/cases', '/cases/CASE-18', '/releases', '/seats', '/settings'). Must start with '/'."),
						"selector":    strField("Canonical CSS selector from nerv_system_guide (e.g. '#new-case-goal', '#new-seat-provider', '#new-seat-capabilities', '#workspace-repos'). Use selector or target_id."),
						"target_id":   strField("Domain item ID (e.g. 'REL-42', 'CASE-18', 'ISS-7') to locate and focus on the current page. Preferred over raw CSS selectors for domain cards/rows."),
						"value":       strField("Single value to populate when type='fill' with 'selector'. Works for text inputs, dropdowns (option value or label), checkboxes/switches ('true'/'false'), individual chips ('true'/'false'), or chip containers (comma-separated chip keys/labels, e.g. 'vision_input,image_gen' or 'CASE-18,CASE-19')."),
						"fields": map[string]any{
							"type":                 "object",
							"description":          "Map of {CSS selector: value} to populate multiple form controls (text fields, dropdowns, chips, checkboxes) in one 'fill' command (e.g. {'#workspace-name': '커머스팀', '#workspace-repos': 'nerv', '#workspace-seats': 'magi'}). Always inspect live IDs via nerv_workspace_overview first so you populate ALL required fields including chip groups and dropdowns, not just text inputs. Parent dropdowns are applied before dependent selects automatically. Sensitive password/secret fields are rejected.",
							"additionalProperties": map[string]any{"type": "string"},
						},
						"style":       enumField([]string{"coachmark", "spotlight", "pulse"}, "Visual style for 'attention': 'spotlight' dims everything else to draw strong focus, 'coachmark' shows a non-dimming callout bubble, 'pulse' flashes the border."),
						"message":     strField("Concise, actionable Korean/user-language guidance text displayed inside the coachmark/spotlight bubble or notify toast."),
						"position":    enumField([]string{"top", "bottom", "left", "right"}, "Preferred placement of the coachmark bubble relative to the target element."),
						"level":       enumField([]string{"info", "warning", "error"}, "Severity level for 'notify' toast."),
						"description": strField("Short human-readable description of this guidance step."),
					}, []string{"type"}),
				},
			}, []string{"commands"}),
		},
		map[string]any{
			"name":        "nerv_render_diagram",
			"description": "Render an interactive Mermaid diagram directly in the operator's NERV console chat drawer. Call this proactively whenever explaining architecture, workflows, case dependency graphs, release pipelines, sequence flows, or state transitions where a visual diagram is clearer than prose. Supported Mermaid types: flowchart/graph, sequenceDiagram, stateDiagram-v2, classDiagram, erDiagram. LAYOUT TIP: Because the console chat drawer is a narrow vertical sidebar (~380px wide), strongly prefer top-down layouts ('flowchart TD' / 'graph TD') over wide horizontal ('LR') chains, keep node labels concise (break long labels with <br/>), and avoid deeply nested wide subgraphs so text stays crisp and readable without heavy scrolling.",
			"inputSchema": schema(map[string]any{
				"title":   strField("Short human-readable title for the diagram (e.g. '릴리즈 배포 승인 흐름')."),
				"mermaid": strField("Valid Mermaid diagram source code without triple backticks (prefer 'flowchart TD\\n  A[후보 커밋] --> B[CI 검증] --> C[승인]'). Quote node labels containing parentheses or brackets."),
			}, []string{"mermaid"}),
		},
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
				"instructions":    "NERV Operations Console & Multi-Agent MCP Server. PROACTIVE PLAYBOOK: (1) Never guess NERV status or UI locations — call nerv_release_overview, nerv_case_overview, nerv_workspace_overview, nerv_runtime_overview, or nerv_system_guide FIRST to inspect live state, synced external issues, runtime/scheduler/cost/health, and blockers. (2) When the operator asks where to find a menu/setting or why a specific item is blocked, call nerv_ui_guide (e.g. navigate + attention with style='spotlight' or 'coachmark') so the web console visually highlights the exact target. When explaining a multi-step procedure, setup sequence, or onboarding flow, emit multiple navigate + attention steps in one nerv_ui_guide call — the console runs them automatically as an interactive 'Step 1/N -> Next -> Done' sequential walkthrough! (3) When the operator asks to pre-fill a form with example values or requested settings, call nerv_system_guide to verify exact selectors and use nerv_ui_guide with type='fill' (supports text, dropdowns, chips, checkboxes) followed by 'attention' on the submit button — never fill secrets/passwords and never auto-submit. (4) When the operator explicitly asks to fix/change a release or milestone, read it first via nerv_release_overview, apply only the requested change via nerv_release_update_plan or nerv_release_update_milestone, summarize the change in one line, and call nerv_ui_guide to highlight the updated item — never auto-advance to deployment or approval. (5) If the target item is ambiguous, list candidates first and ask one short clarifying question. (6) For Git case assignments, use open_worktree before editing, close_worktree after testing, list_todos/update_todos for plan revisions, and team_roles/list_peers/request_work for peer handoffs.",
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
