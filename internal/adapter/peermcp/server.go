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
	for k, d := range map[string]string{
		"node":     "Remote node ID from list_peers (optional if seat uniquely matches a single online remote peer or R&R/environment). Remote requests are synchronously verified for receipt and wait for remote inbox approval.",
		"key":      "Stable idempotency key for this handoff (auto-normalized if omitted or containing spaces); reuse the same key to retry a failed handoff",
		"seat":     "Target seat ID from list_peers (or a clear R&R/environment description such as 'staging' when uniquely matching a remote peer)",
		"todo_id":  "Optional stable NERV todo ID when known; omit for a step-level handoff",
		"request":  "Self-contained task, evidence, relevant repo and revision",
		"expected": "Result the owner needs (defaults to a summary if omitted)",
	} {
		props[k] = map[string]string{"type": "string", "description": d}
	}
	props["kind"] = map[string]any{
		"type":        "string",
		"enum":        []string{"verify", "implement", "consult"},
		"description": "Optional handoff kind: 'verify' or 'implement' requires verification evidence (or emits evidence_missing warning); 'consult' is a lightweight opinion/question without forced evidence format.",
	}
	props["evidence_required"] = map[string]any{
		"type":        "boolean",
		"description": "Optional explicit flag requiring concrete verification evidence in the reply (overrides default for omitted kind).",
	}
	todo := schema(map[string]any{
		"phase":             map[string]any{"type": "string", "enum": []string{"pre_merge", "post_merge"}},
		"verification_kind": map[string]string{"type": "string", "description": "For post_merge copy post_merge_verifier from get_assignment and keep pending. Never defer implementation, local checks, approvals, security or QA."},
		"id":                map[string]string{"type": "string"},
		"title":             map[string]string{"type": "string"},
		"status":            map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "done", "failed", "skipped"}},
	}, []string{"title", "status"})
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
	pathInputs := schema(map[string]any{"script_sha256": text, "workflow_sha256": text, "runner_sha256": text}, []string{"script_sha256", "workflow_sha256", "runner_sha256"})
	pages := map[string]any{"inputs": pathInputs}
	pagesRequired := []string{"drill_run_id", "commit_url", "commit_message", "publish_conclusion", "source_sha", "run_id", "job_id", "job_url", "workflow", "runner", "publish_step", "conclusion", "demo_commit", "outage_start", "job_start", "publish_start", "commit_time", "publish_end", "job_end", "outage_end", "basis"}
	for _, key := range pagesRequired {
		pages[key] = text
	}
	pages["branch"] = strField("Published branch required by the pinned release policy")
	pages["labels"] = strArrayField("Original GitHub job runner labels including the pinned release policy labels")
	pagesRequired = append(pagesRequired, "labels")
	booleanField := map[string]string{"type": "boolean"}
	offlineRequired := []string{"source_sha", "drill_run_id", "publish_run_sha256", "runner", "server", "destination", "branch", "ssh_command", "push_at", "ssh_at", "restored_at", "backup_sha256", "restored_sha256", "basis"}
	offline := map[string]any{}
	for _, key := range offlineRequired {
		offline[key] = text
	}
	for _, key := range []string{"network_none", "private_pid", "no_host_mounts", "no_credentials", "uninterrupted"} {
		offline[key] = booleanField
		offlineRequired = append(offlineRequired, key)
	}
	offline["down_samples"] = strArrayField("UTC process-absent samples bracketing push and SSH, max 1s apart. Only approved offline_call with inputs. GitHub access, authentication, publication and Pages remain unverified. Never combine with pages or reuse_basis.")
	offlineRequired = append(offlineRequired, "down_samples")
	readOnly := func() map[string]any {
		return map[string]any{"readOnlyHint": true}
	}
	return []any{
		map[string]any{"name": "case_project_settings", "description": "Read this case's project stages. Use get then validate or preview the full ordered stages with expected_revision and reason. Apply only the returned proposal_id against the latest revision after any required manager approval. Restore previews a previous apply by proposal_id. No deployment, dispatch, waiver or credential changes.", "inputSchema": schema(map[string]any{
			"action":            map[string]any{"type": "string", "enum": []string{"get", "preview", "validate", "apply", "restore"}},
			"expected_revision": text, "reason": text, "proposal_id": text,
			"stages": map[string]any{"type": "array", "items": schema(map[string]any{
				"id": text, "name": text, "repo_id": text, "release_branch_prefix": text, "back_merge_mode": text, "upstream_targets": strArrayField("Preceding stage IDs"),
				"milestones": map[string]any{"type": "array", "items": schema(map[string]any{"milestone_id": text, "title": text, "mode": text, "script": text, "workflow": text}, []string{"milestone_id", "title", "mode"})},
			}, []string{"id", "name", "repo_id", "upstream_targets", "milestones"})},
		}, []string{"action"})},
		map[string]any{"name": "get_assignment", "description": "Read the goal, request, assigned working directory (worktree, branch, base), current step, completion condition and steering for this case assignment.", "inputSchema": schema(map[string]any{}, []string{}), "annotations": readOnly()},
		map[string]any{"name": "list_handoffs", "description": "Read this case’s persisted outgoing peer requests, linked Todo and child case IDs, status and returned results.", "inputSchema": schema(map[string]any{}, []string{}), "annotations": readOnly()},
		map[string]any{"name": "nerv_propose_case_split", "description": "Preview with empty input to read the immutable requirement list and version. Propose independent work only. Put the source first, assign every original criterion exactly once. Omit child case_id for a new case. No change until manager approval.", "inputSchema": schema(map[string]any{
			"reason": text, "version": text, "parts": map[string]any{"type": "array", "items": schema(map[string]any{"case_id": text, "goal": text, "criteria": map[string]any{"type": "array", "items": text}, "seat": text, "release_id": text, "depends_on": map[string]any{"type": "array", "items": text}, "reuse": text, "issue_url": text}, []string{"goal", "criteria", "seat", "reuse"})},
		}, []string{})},
		map[string]any{"name": "report_defect", "description": "Record a verification finding before editing. Use a stable symptom key (failing test name). Compare candidate and change. Regression: repair within original scope. Unknown: collect evidence. Existing: request inbox approval for new or exact target case ID including current. Preserve unrelated edits separately. Stop only if blocked.", "inputSchema": schema(map[string]any{
			"key": text, "class": enumField([]string{"existing", "unknown", "regression"}, "Cause"), "target": strField("new or exact case ID, required for existing"), "reproduction": text, "expected": text, "actual": text, "comparison": text, "paths": text, "blocking": map[string]string{"type": "boolean"}, "reason": text, "criteria": text, "checks": text, "impact": strField("Schedule, permissions and release impact"),
		}, []string{"key", "class", "reproduction", "expected", "actual", "comparison", "paths", "blocking", "reason", "criteria", "checks", "impact"})},
		map[string]any{"name": "ask_operator", "description": "Plain options only reply and never assign work. For a repair handoff from investigation, supply repair_seat (exact writable seat ID) and question only. This posts an approval, returns immediately and requires ending this turn. You independently verify the resulting change.", "inputSchema": schema(map[string]any{"question": text, "repair_seat": text, "options": map[string]any{"type": "array", "items": text}}, []string{"question"})},
		map[string]any{"name": "reply_operator", "description": "Send a non-blocking mid-turn reply directly to the operator's Agent Dock chat without pausing or ending the current work turn. Use this to answer live operator messages injected while working on a case.", "inputSchema": schema(map[string]any{"message": strField("Concise reply message to display immediately in the operator's Agent Dock chat.")}, []string{"message"})},
		map[string]any{"name": "request_protected_paths", "description": "Request high-risk operator approval in the decision inbox to write protected repository paths (such as .github/workflows) for this secure-zone case, and wait for the decision in this turn.", "inputSchema": schema(map[string]any{"reason": strField("Why this case needs write access to protected paths."), "paths": strArrayField("Optional list of protected repository paths to modify (e.g. ['.github/workflows/ci.yml']).")}, []string{"reason"})},
		map[string]any{"name": "submit_result", "description": "Record a report or evidence for this assignment and optional Todo. Include commit or test details in report. Reuse key on retries. Submission does not mark work complete.", "inputSchema": schema(map[string]any{"key": text, "todo_id": text, "report": text}, []string{"key", "report"})},
		map[string]any{"name": "list_todos", "description": "Read the current assignment’s ordered Todo items, stable IDs and revision.", "inputSchema": schema(map[string]any{}, []string{}), "annotations": readOnly()},
		map[string]any{"name": "update_todos", "description": "Save the complete ordered checklist for this assignment. Use the revision from list_todos. Keep IDs for renames and moves, omit IDs for new tasks, and omit withdrawn tasks from the list.", "inputSchema": schema(map[string]any{"revision": map[string]string{"type": "string"}, "items": map[string]any{"type": "array", "items": todo}}, []string{"revision", "items"})},
		map[string]any{"name": "case_history", "description": "Find case IDs and goals in this zone, or read recorded results by case_id. Optional query filters IDs and goals.", "inputSchema": schema(map[string]any{"case_id": map[string]string{"type": "string"}, "query": map[string]string{"type": "string"}}, []string{}), "annotations": readOnly()},
		map[string]any{"name": "seat_instructions", "description": "Read this seat's configured instructions and explicit operator corrections. On-demand only: do not re-call on every turn or case if already read in this session or present in your system prompt, unless notified of an instruction update.", "inputSchema": schema(map[string]any{}, []string{}), "annotations": readOnly()},
		map[string]any{"name": "team_roles", "description": "Read current team responsibilities (R&R) for this zone to see which teammate agent owns each area.", "inputSchema": schema(map[string]any{}, []string{}), "annotations": readOnly()},
		map[string]any{"name": "list_peers", "description": "List eligible teammate agents (seats) you can hand off or delegate work to when a task belongs to another agent's responsibility, tools, or independent verification.", "inputSchema": schema(map[string]any{}, []string{}), "annotations": readOnly()},
		map[string]any{"name": "request_work", "description": "Hand off (delegate) a task to a local or remote teammate agent via NERV. Check list_peers first (use call_example for remote nodes). For remote peers, NERV synchronously verifies remote node receipt before returning accepted=true; if delivery fails, an error is returned immediately. After accepted=true, end the current turn and wait for the remote operator's approval and returned result before completing milestones. Failed handoffs can be retried with the same key.", "inputSchema": schema(props, []string{"seat", "request"})},
		map[string]any{
			"name":        "nerv_system_guide",
			"description": "Read NERV's embedded development documentation (docs/AGENT_GUIDE.md and docs/*.md) for NERV's architecture, standard Korean/English glossary, console screens, CSS selectors, release/case/access workflows, and blocking rules. On-demand only: do not re-call for documents or rules already read in this session or present in your system prompt. For long docs, use toc_only=true to inspect headings first, then section='<heading>' or start_line/end_line to read only the needed part without bloating context.",
			"inputSchema": schema(map[string]any{
				"topic":      enumField([]string{"all", "releases", "cases", "settings", "access", "architecture", "ui"}, "Optional topic bundle to load AGENT_GUIDE.md plus related development docs."),
				"doc":        strField("Optional exact Markdown filename under docs/ (e.g. 'AGENT_GUIDE.md', 'RELEASE_PROJECTS.md', 'CONSOLE_ACCESS.md', 'ARCHITECTURE.md') to read directly. Defaults to 'AGENT_GUIDE.md' when toc_only, section, or start_line/end_line is set."),
				"toc_only":   map[string]any{"type": "boolean", "description": "Optional. When true, return only the Markdown heading table of contents (level, title, start_line, end_line, bytes) without the document body."},
				"section":    strField("Optional case-insensitive heading keyword to extract only matching Markdown section(s) from doc."),
				"start_line": map[string]any{"type": "integer", "description": "Optional 1-based start line for reading a line slice of doc."},
				"end_line":   map[string]any{"type": "integer", "description": "Optional 1-based inclusive end line for reading a line slice of doc (defaults to start_line+199 when omitted)."},
			}, []string{}),
			"annotations": readOnly(),
		},
		map[string]any{
			"name":        "nerv_workspace_overview",
			"description": "Inspect accessible workspaces, projects, repositories, connectors, deployment targets, agents and team responsibilities.",
			"inputSchema": schema(map[string]any{}, []string{}),
			"annotations": readOnly(),
		},
		map[string]any{
			"name":        "nerv_runtime_overview",
			"description": "Inspect current agent runs, scheduler status, usage, vaults or health. The section argument selects the relevant data.",
			"inputSchema": schema(map[string]any{
				"section": enumField([]string{"all", "runs", "scheduler", "cost", "vaults", "doctor"}, "Optional section filter: 'all' (default), 'runs', 'scheduler', 'cost', 'vaults', or 'doctor'."),
			}, []string{}),
			"annotations": readOnly(),
		},
		map[string]any{
			"name":        "nerv_case_overview",
			"description": "List cases and synced issues, or inspect a case and its linked issues, unresolved pending decisions, steps, and compact output summaries by ID. Pass include_outputs=true for full agent output excerpts or include_resolved_decisions=true for resolved decision history.",
			"inputSchema": schema(map[string]any{
				"case_id":                    strField("Exact case ID (e.g. CASE-18) to inspect in detail including linked issues, Todo steps, unresolved pending decisions, and compact output summaries."),
				"issue_id":                   strField("Exact synced external issue ID (e.g. ISS-EXT-...) to inspect its full body, synced comments (discussion replies), labels, source repo, and external links."),
				"workspace_id":               strField("Optional workspace ID to filter cases and synced external issues to that workspace scope."),
				"query":                      strField("Optional case-insensitive substring filter applied to case IDs/goals and external issue titles/refs/repos."),
				"include_outputs":            map[string]any{"type": "boolean", "description": "Optional (with case_id). When true, include full recent_outputs (excerpts, prompts, reports; up to 10). Default false returns compact recent_output_summaries metadata only."},
				"include_resolved_decisions": map[string]any{"type": "boolean", "description": "Optional (with case_id). When true, also include resolved_decisions history. By default pending_decisions returns only unresolved decisions."},
			}, []string{}),
			"annotations": readOnly(),
		},
		map[string]any{
			"name":        "nerv_release_overview",
			"description": "Inspect release readiness, blockers, verification milestones, candidate revision and included changes. Omit release_id to list targets and releases.",
			"inputSchema": schema(map[string]any{
				"retrospective": map[string]any{"type": "boolean", "description": "With release_id, return only read-only secure retrospective: remote tag object and peeled commit, release notes comparison, local tag, current plan and next production rollback defaults with receipt and UTC timestamps."},
				"release_id":    strField("Exact release ID (e.g. REL-42) to inspect in full detail including readiness blockers and test schedule. Omit to list all releases in the current zone."),
			}, []string{}),
			"annotations": readOnly(),
		},
		map[string]any{
			"name":        "nerv_hub_overview",
			"description": "List published artifacts in the /hub artifact wiki or inspect a specific artifact's metadata, lineage (derived_from), taint/stale status, versions, and Markdown content.",
			"inputSchema": schema(map[string]any{
				"artifact_uri": strField("Optional artifact URI (e.g. 'specs/team-plan-features' or 'specs/team-plan-features@v1') to inspect full metadata, lineage, and Markdown content."),
				"workspace_id": strField("Optional workspace ID to filter artifacts to that workspace scope."),
				"query":        strField("Optional case-insensitive substring filter applied to artifact URIs, titles, source cases, and producer seats."),
			}, []string{}),
			"annotations": readOnly(),
		},
		map[string]any{
			"name":        "nerv_release_update_plan",
			"description": "Apply explicitly requested fields to a non-finalized release plan. Included case and issue arrays replace their previous lists. Saves the plan without deploying.",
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
			"name":        "nerv_release_update_milestone",
			"description": "Record or update a release verification milestone's status (pending, running, blocked, passed, failed), individual checklist item states, comments/report, and optional test evidence. Call ONLY when the operator explicitly asks or when running inside a bound release verification case. Inspect the release with nerv_release_overview first to get the exact milestone_id and checklist IDs. For independent deployment with recovery_only=true verify chk-1 (current candidate replacement, restart and restore) and chk-2 (recovery command and backup access) and submit only the five required deployment_proof fields plus a separate comment citing original records. Do not request publication, infer it from CI or submit pages, offline_call or reuse_basis. Otherwise use pages by default. Only a manager-approved publication_scope.kind=offline_call permits offline_call with matching candidate, workflow and publish digests, isolated runner, continuous outage samples, SSH call and restoration. Note: 'waived' status cannot be set directly because it requires operator approval in the inbox.",
			"inputSchema": schema(map[string]any{
				"release_id":       strField("Required target release ID (e.g. REL-42)."),
				"milestone_id":     strField("Required milestone ID from nerv_release_overview's test_schedule."),
				"status":           enumField([]string{"pending", "running", "blocked", "passed", "failed"}, "Use blocked for insufficient evidence or access restrictions. Resume in the same verification case."),
				"block_reason":     strField("Why a check is unverified."),
				"prerequisite_ids": strArrayField("Exact predecessor milestone IDs for blocked agent verification. Omit block_reason and needed_evidence only when these are the sole blockers."),
				"needed_evidence":  strField("Original records or access needed to resume."),
				"defect_ref":       strField("Confirmed defect evidence reference. Required for out-of-band-deploy failure."),
				"deployment_proof": schema(map[string]any{"candidate_sha": text, "drill_run_id": text, "replaced": booleanField, "restarted": booleanField, "restored": booleanField, "inputs": pathInputs, "offline_call": schema(offline, offlineRequired), "pages": schema(pages, pagesRequired), "reuse_basis": strField("Why prior Pages evidence applies; submit current input digests and omit pages to reuse.")}, []string{"candidate_sha", "drill_run_id", "replaced", "restarted", "restored"}),
				"checklist": map[string]any{
					"type":        "array",
					"description": "Optional list of checklist item updates ({id, checked, label?}) merged by id into the milestone checklist.",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"id":      strField("Checklist item ID (e.g. 'chk-1')."),
							"checked": map[string]any{"type": "boolean", "description": "Whether the checklist item passed verification."},
							"label":   strField("Optional label when adding a new checklist item."),
						},
						"required":             []string{"id", "checked"},
						"additionalProperties": false,
					},
				},
				"comment":        strField("Optional verification comment or failure rationale appended to the milestone."),
				"report":         strField("Optional markdown verification report summary appended to the milestone."),
				"artifact_uri":   strField("Optional link or URI to the verification artifact or CI run."),
				"evidence_name":  strField("Optional short label for test evidence (e.g. 'QA report' or 'CI log'). Must be paired with evidence_value."),
				"evidence_value": strField("Optional summary or value of the test evidence. Must be paired with evidence_name."),
				"evidence_url":   strField("Optional HTTP/HTTPS URL to supporting evidence."),
			}, []string{"release_id", "milestone_id", "status"}),
		},
		map[string]any{
			"name":        "nerv_release_request_deploy",
			"description": "Submit a high-risk production deployment approval card to the decision inbox for a release so the operator only needs to approve once in /inbox. Does not execute deployment directly.",
			"inputSchema": schema(map[string]any{
				"release_id":    strField("Required target release ID (e.g. REL-42)."),
				"case_id":       strField("Optional lead case ID; defaults to the release's deploy_case_id or first included case."),
				"candidate_sha": strField("Optional candidate commit SHA to lock; defaults to the release's current candidate_sha."),
			}, []string{"release_id"}),
		},
		map[string]any{
			"name":        "nerv_release_request_waive",
			"description": "Submit a verification milestone waive approval card to the decision inbox for a release so the operator can approve or reject waiving the check in /inbox.",
			"inputSchema": schema(map[string]any{
				"release_id":   strField("Required target release ID (e.g. REL-42)."),
				"milestone_id": strField("Required milestone ID from nerv_release_overview's test_schedule."),
				"reason":       strField("Required explanation of why waiving this verification milestone is justified."),
				"case_id":      strField("Optional lead case ID; defaults to the release's deploy_case_id or first included case."),
			}, []string{"release_id", "milestone_id", "reason"}),
		},
		map[string]any{
			"name":        "nerv_hub_request_declassify",
			"description": "Submit a declassification approval card to the decision inbox to export a secure-zone artifact summary into the open zone.",
			"inputSchema": schema(map[string]any{
				"source_uri":  strField("Required secure-zone artifact URI to declassify (e.g. 'specs/design@v1')."),
				"summary":     strField("Required sanitized summary proposed for open-zone publication."),
				"case_id":     strField("Required secure-zone case ID associated with this declassification request."),
				"decision_id": strField("Optional custom decision ID; auto-generated when omitted."),
			}, []string{"source_uri", "summary", "case_id"}),
		},
		map[string]any{
			"name":        "nerv_hub_publish_artifact",
			"description": "Publish a markdown or text deliverable directly to the /hub artifact wiki with automatic versioning, SHA-256 integrity, optional case linkage, and derived_from lineage metadata. Publishes strictly into the caller seat's security zone (open-zone publishes must pass secret/declassification scanning).",
			"inputSchema": schema(map[string]any{
				"name":         strField("Required artifact URI/path (e.g. 'specs/api-design', 'reports/perf-audit'). Optional '@vN' suffix sets an explicit version; omitting '@vN' auto-increments '@v1', '@v2', etc."),
				"content":      strField("Required markdown or text body to publish into the /hub wiki."),
				"title":        strField("Optional human-readable wiki title for the artifact."),
				"case_id":      strField("Optional case ID (e.g. 'CASE-149') to link this artifact to within the caller's zone and workspace."),
				"content_type": strField("Optional MIME content type (defaults to 'text/markdown')."),
				"derived_from": map[string]any{
					"type":        "array",
					"description": "Optional list of upstream artifact URIs (e.g. ['specs/api-design@v1']) to record in the /hub lineage graph.",
					"items":       map[string]any{"type": "string"},
				},
			}, []string{"name", "content"}),
		},
		map[string]any{
			"name":        "nerv_ui_guide",
			"description": "Navigate, highlight an item, guide the operator through multiple steps, or pre-fill non-sensitive fields. Ordered attention steps form a walkthrough. The operator reviews and submits forms.",
			"inputSchema": schema(map[string]any{
				"commands": map[string]any{
					"type":        "array",
					"description": "Ordered list of UI guidance commands executed sequentially in the operator's browser tab.",
					"items": schema(map[string]any{
						"type":         enumField([]string{"navigate", "fill", "highlight", "attention", "scroll", "notify"}, "Command type: 'navigate' opens a console route, 'fill' populates form controls (text fields, dropdowns/selects, filter chips and chip groups via comma-separated values, checkboxes, switches) without clicking submit/save buttons, 'scroll' scrolls to an element, 'highlight' pulses an element without text, 'attention' shows a spotlight/coachmark overlay with message, 'notify' shows a toast."),
						"path":         strField("Internal console route for 'navigate' (e.g. '/inbox', '/work', '/work/cases/CASE-18', '/work/routines', '/work/runs', '/releases', '/companions', '/settings'). Must start with '/'."),
						"action_id":    strField("Stable action from nerv_system_guide actions. Supply target_id for detail routes. Quote only verified labels in the console locale. queued is not success. Check results and field statuses."),
						"milestone_id": strField("Exact milestone for release.rerun. Required to disambiguate multiple CI workflows in the same stage."),
						"stage_id":     strField("Exact stage ID for release.deploy, release.request or release.rerun, with the release target_id."),
						"selector":     strField("CSS selector (e.g. '#new-case-goal', '#proj-env', '#proj-upstream-targets', '#proj-milestones', '#proj-submit-btn'; consult nerv_system_guide only when a selector is not already known). Prefer specific fields, section headings, or buttons over tall whole-form containers like '#proj-form' or '#workspace-form' so spotlight/coachmark callouts stay focused and readable. Use selector or target_id."),
						"target_id":    strField("Domain item ID (e.g. 'REL-42', 'CASE-18', 'ISS-7') to locate and focus on the current page. Preferred over raw CSS selectors for domain cards/rows."),
						"value":        strField("Single value to populate when type='fill' with 'selector'. Works for text inputs, dropdowns (option value or label), checkboxes/switches ('true'/'false'), individual chips ('true'/'false'), or chip containers (comma-separated chip keys/labels, e.g. 'vision_input,image_gen' or 'CASE-18,CASE-19')."),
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
			"description": "Render a Mermaid diagram in the chat drawer. Top-down layouts and short labels fit the narrow view.",
			"inputSchema": schema(map[string]any{
				"title":   strField("Short human-readable title for the diagram (e.g. '릴리즈 배포 승인 흐름')."),
				"mermaid": strField("Valid Mermaid diagram source code without triple backticks (prefer 'flowchart TD\\n  A[후보 커밋] --> B[CI 검증] --> C[승인]'). Quote node labels containing parentheses or brackets."),
			}, []string{"mermaid"}),
		},
		map[string]any{
			"name":        "nerv_github_issue_comment",
			"description": "Post a comment on a GitHub issue or pull request through NERV's governed GitHub connector without accessing raw tokens. Supply number and body. Check comment.id. For review verdicts use nerv_github_pr_review.",
			"inputSchema": schema(map[string]any{
				"connector": strField("Optional GitHub connector name (auto-resolved when the workspace has a single eligible GitHub connector)."),
				"number":    map[string]any{"type": "integer", "description": "GitHub issue or pull request number (e.g. 12)."},
				"body":      strField("Markdown comment body to post."),
			}, []string{"number", "body"}),
		},
		map[string]any{
			"name":        "nerv_github_issue_update",
			"description": "Create or update a GitHub issue, manage labels, assignees and milestone, or pin/unpin. Use action=create with title and optional body for 이슈 올려. Close/reopen via action=update with number and state=closed/open. Check issue.number, issue.url and issue.state.",
			"inputSchema": schema(map[string]any{
				"connector":    strField("Optional GitHub connector name (auto-resolved when unambiguous)."),
				"action":       enumField([]string{"create", "update", "add_labels", "remove_label", "assign", "unassign", "pin", "unpin"}, "Operation to perform on the GitHub issue."),
				"number":       map[string]any{"type": "integer", "description": "Target issue number (required for all actions except 'create')."},
				"title":        strField("Issue title (required for create, optional for update)."),
				"body":         strField("Issue markdown body (for 'create' or 'update')."),
				"state":        enumField([]string{"open", "closed"}, "Target issue state (for 'update')."),
				"state_reason": enumField([]string{"completed", "not_planned", "reopened"}, "Optional GitHub state_reason when changing state."),
				"labels":       strArrayField("Label names (for 'create', 'update' replacement, or 'add_labels')."),
				"label":        strField("Single label name (for 'remove_label' or 'add_labels')."),
				"assignees":    strArrayField("GitHub usernames (for 'create', 'update', 'assign', or 'unassign')."),
				"milestone":    map[string]any{"type": "integer", "description": "Optional milestone number (0 clears milestone on 'update')."},
			}, []string{"action"}),
		},
		map[string]any{
			"name":        "nerv_github_pr_inspect",
			"description": "Inspect a GitHub pull request: metadata, changed file list (without diff patches by default to save context), existing reviews, and inline review comments. Pass include_patch=true or files=['path'] when diff patches are needed.",
			"inputSchema": schema(map[string]any{
				"connector":     strField("Optional GitHub connector name (auto-resolved when unambiguous)."),
				"number":        map[string]any{"type": "integer", "description": "Target pull request number."},
				"include_patch": map[string]any{"type": "boolean", "description": "Optional. When true, include diff patch bodies for changed files. Defaults to false (or true when files filter is supplied)."},
				"files":         strArrayField("Optional list of file paths or path substrings to filter changed files (implies include_patch=true unless include_patch=false is explicitly set)."),
			}, []string{"number"}),
			"annotations": readOnly(),
		},
		map[string]any{
			"name":        "nerv_github_pr_review",
			"description": "Review or manage a GitHub pull request: submit APPROVE/REQUEST_CHANGES/COMMENT reviews with optional inline diff comments, request reviewers, update metadata, or merge. Use number and action=review with event, or action=merge only for an explicit authorized merge after checking approvals and CI. Verify merge.merged and merge.sha.",
			"inputSchema": schema(map[string]any{
				"connector":      strField("Optional GitHub connector name (auto-resolved when unambiguous)."),
				"action":         enumField([]string{"review", "request_reviewers", "update", "merge"}, "Operation to perform on the pull request."),
				"number":         map[string]any{"type": "integer", "description": "Target pull request number."},
				"event":          enumField([]string{"APPROVE", "REQUEST_CHANGES", "COMMENT"}, "Review verdict for action='review'."),
				"body":           strField("Review summary body (for 'review') or PR body fallback (for 'update')."),
				"commit_id":      strField("Optional head commit SHA to bind the review to."),
				"comments":       map[string]any{"type": "array", "description": "Optional inline diff comments for action='review'.", "items": schema(map[string]any{"path": strField("Relative file path in the PR diff."), "line": map[string]any{"type": "integer", "description": "Line number in the diff."}, "side": enumField([]string{"RIGHT", "LEFT"}, "Diff side (default RIGHT)."), "body": strField("Inline review comment text.")}, []string{"path", "line", "body"})},
				"reviewers":      strArrayField("GitHub usernames to request as reviewers (for 'request_reviewers')."),
				"team_reviewers": strArrayField("GitHub team slugs to request as reviewers (for 'request_reviewers')."),
				"title":          strField("Updated PR title (for 'update')."),
				"pr_body":        strField("Updated PR description body (for 'update')."),
				"state":          enumField([]string{"open", "closed"}, "Updated PR state (for 'update')."),
				"base":           strField("Updated base branch name (for 'update')."),
				"merge_method":   enumField([]string{"merge", "squash", "rebase"}, "Merge method for action='merge' (default 'squash')."),
				"commit_title":   strField("Optional merge commit title."),
				"commit_message": strField("Optional merge commit message."),
				"sha":            strField("Optional expected head SHA guard for merge."),
			}, []string{"action", "number"}),
		},
		map[string]any{
			"name":        "nerv_gitlab_issue_comment",
			"description": "Post a comment (note) on a GitLab issue through NERV's governed GitLab connector without accessing raw tokens. Supply number and body. Check comment.id. For MR notes use nerv_gitlab_mr_review with action=review, number (IID), event=COMMENT and body.",
			"inputSchema": schema(map[string]any{
				"connector": strField("Optional GitLab connector name (auto-resolved when the workspace has a single eligible GitLab connector)."),
				"number":    map[string]any{"type": "integer", "description": "GitLab issue IID (e.g. 12)."},
				"body":      strField("Markdown comment body to post."),
			}, []string{"number", "body"}),
		},
		map[string]any{
			"name":        "nerv_gitlab_issue_update",
			"description": "Create or update a GitLab issue and manage labels, assignees and milestone. Use action=create with title and optional body for 이슈 올려. Close/reopen via action=update with number (IID) and state=closed/open. Check issue.number, issue.url and issue.state.",
			"inputSchema": schema(map[string]any{
				"connector": strField("Optional GitLab connector name (auto-resolved when unambiguous)."),
				"action":    enumField([]string{"create", "update", "add_labels", "remove_label", "assign", "unassign"}, "Operation to perform on the GitLab issue."),
				"number":    map[string]any{"type": "integer", "description": "Target issue IID (required for all actions except 'create')."},
				"title":     strField("Issue title (required for create, optional for update)."),
				"body":      strField("Issue markdown description (for 'create' or 'update')."),
				"state":     enumField([]string{"open", "closed"}, "Target issue state (for 'update')."),
				"labels":    strArrayField("Label names (for 'create', 'update' replacement, or 'add_labels')."),
				"label":     strField("Single label name (for 'remove_label' or 'add_labels')."),
				"assignees": strArrayField("GitLab usernames or numeric user IDs (for 'create', 'update', 'assign', or 'unassign')."),
				"milestone": map[string]any{"type": "integer", "description": "Optional milestone ID (0 clears milestone on 'update')."},
			}, []string{"action"}),
		},
		map[string]any{
			"name":        "nerv_gitlab_mr_inspect",
			"description": "Inspect a GitLab merge request: metadata, changed file list (without diff patches by default to save context), approvals, notes, and inline diff comments. Pass include_patch=true or files=['path'] when diff patches are needed.",
			"inputSchema": schema(map[string]any{
				"connector":     strField("Optional GitLab connector name (auto-resolved when unambiguous)."),
				"number":        map[string]any{"type": "integer", "description": "Target merge request IID."},
				"include_patch": map[string]any{"type": "boolean", "description": "Optional. When true, include diff patch bodies for changed files. Defaults to false (or true when files filter is supplied)."},
				"files":         strArrayField("Optional list of file paths or path substrings to filter changed files (implies include_patch=true unless include_patch=false is explicitly set)."),
			}, []string{"number"}),
			"annotations": readOnly(),
		},
		map[string]any{
			"name":        "nerv_gitlab_mr_review",
			"description": "Review or manage a GitLab merge request: APPROVE approves, COMMENT posts a note and REQUEST_CHANGES posts feedback without a blocking verdict, request reviewers, update metadata, or merge. Use number and action=review with event, or action=merge only for an explicit authorized merge after checking approvals and CI. Verify merge.merged and merge.sha.",
			"inputSchema": schema(map[string]any{
				"connector":      strField("Optional GitLab connector name (auto-resolved when unambiguous)."),
				"action":         enumField([]string{"review", "request_reviewers", "update", "merge"}, "Operation to perform on the merge request."),
				"number":         map[string]any{"type": "integer", "description": "Target merge request IID."},
				"event":          enumField([]string{"APPROVE", "REQUEST_CHANGES", "COMMENT"}, "Review verdict for action='review'."),
				"body":           strField("Review summary body (for 'review') or MR description fallback (for 'update')."),
				"commit_id":      strField("Optional head commit SHA to bind approval to."),
				"comments":       map[string]any{"type": "array", "description": "Optional inline diff comments for action='review'.", "items": schema(map[string]any{"path": strField("Relative file path in the MR diff."), "line": map[string]any{"type": "integer", "description": "Line number in the diff."}, "side": enumField([]string{"RIGHT", "LEFT"}, "Diff side (default RIGHT)."), "body": strField("Inline review comment text.")}, []string{"path", "line", "body"})},
				"reviewers":      strArrayField("GitLab usernames or numeric user IDs to request as reviewers (for 'request_reviewers')."),
				"title":          strField("Updated MR title (for 'update')."),
				"pr_body":        strField("Updated MR description body (for 'update')."),
				"state":          enumField([]string{"open", "closed"}, "Updated MR state (for 'update')."),
				"base":           strField("Updated target branch name (for 'update')."),
				"merge_method":   enumField([]string{"merge", "squash", "rebase"}, "Merge method for action='merge' (default 'squash')."),
				"commit_title":   strField("Optional merge commit title."),
				"commit_message": strField("Optional merge commit message."),
				"sha":            strField("Optional expected head SHA guard for merge."),
			}, []string{"action", "number"}),
		},
		map[string]any{
			"name":        "nerv_confluence_search",
			"description": "Search Confluence wiki pages connected to this workspace using keywords or CQL without accessing raw credentials.",
			"inputSchema": schema(map[string]any{
				"connector": strField("Optional Confluence connector name (auto-resolved when the workspace has a single eligible Confluence connector)."),
				"query":     strField("Search keyword phrase or Confluence CQL expression (e.g. 'deployment runbook' or 'title ~ \"ADR\"')."),
				"space_key": strField("Optional Confluence space key filter (defaults to the connector's configured project/space when set)."),
				"limit":     map[string]any{"type": "integer", "description": "Optional maximum number of results (1-25, default 10)."},
			}, []string{"query"}),
			"annotations": readOnly(),
		},
		map[string]any{
			"name":        "nerv_confluence_read",
			"description": "Read a Confluence page snapshot (title, version, SHA-256, plain-text excerpt, and web URL) by page ID or same-origin URL.",
			"inputSchema": schema(map[string]any{
				"connector": strField("Optional Confluence connector name (auto-resolved when unambiguous)."),
				"page_id":   strField("Confluence page ID, 'confluence:<id>' ref, or same-origin Confluence page URL."),
				"url":       strField("Optional alias for page_id when passing a same-origin Confluence page URL."),
			}, []string{}),
			"annotations": readOnly(),
		},
		map[string]any{
			"name":        "nerv_confluence_publish",
			"description": "Create or safely update a Confluence page from Markdown on a workspace-connected Confluence connector with allow_outbound_push enabled.",
			"inputSchema": schema(map[string]any{
				"connector":        strField("Optional Confluence connector name (auto-resolved when unambiguous)."),
				"title":            strField("Confluence page title."),
				"markdown_body":    strField("Markdown document content to publish as Confluence storage HTML."),
				"previous_doc_id":  strField("Optional existing page ID when updating a previously published page."),
				"previous_version": strField("Optional previous integer version string to detect concurrent wiki edits."),
				"case_id":          strField("Optional related NERV case ID for audit attribution."),
				"release_id":       strField("Optional related NERV release ID for audit attribution."),
			}, []string{"title", "markdown_body"}),
		},
		map[string]any{
			"name":        "nerv_prometheus_query",
			"description": "Execute a bounded, read-only PromQL instant or range query against a workspace-connected Prometheus connector for incident analysis or release verification.",
			"inputSchema": schema(map[string]any{
				"connector": strField("Optional Prometheus connector name (auto-resolved when the workspace has a single eligible Prometheus connector)."),
				"query":     strField("PromQL expression to evaluate (read-only)."),
				"time":      strField("Optional evaluation timestamp (RFC3339 or Unix seconds) for instant queries."),
				"start":     strField("Optional range start timestamp (RFC3339 or Unix seconds). When both start and end are provided, executes a range query."),
				"end":       strField("Optional range end timestamp (RFC3339 or Unix seconds)."),
				"step":      strField("Optional range query resolution step (e.g. '60s', '5m'; default '60s')."),
			}, []string{"query"}),
			"annotations": readOnly(),
		},
	}
}

// InitializeInstructions is returned in the MCP `initialize` response so MCP clients
// (MAGI, Claude Code, AGY, Codex, OpenCode) pin the global NERV working protocol in
// their fixed system prompt where it survives context compaction and stays KV-cache friendly.
const InitializeInstructions = `NERV Agent Working Protocol:
1. Per-case dynamic state: Call get_assignment and list_todos when a new case starts to read your current worktree, goal, and checklist.
2. On-demand references (no repeat calls): Do NOT re-call nerv_system_guide or seat_instructions every turn/case if already read in this session or present in your system prompt; call them only when a rule/screen/selector is unclear (prefer toc_only/section) or after an explicit seat-instruction update.
3. Worktree & Git lifecycle: NERV automatically manages Git worktrees (open, commit, integrate, cleanup, push, PR). Edit and test only in the assigned worktree/workdir from get_assignment, and never run git push or gh pr create directly.
4. Progress, local verification & evidence: Track steps with update_todos and record evidence with submit_result. Follow verification_instructions from get_assignment, repository instructions (AGENTS.md or docs/AGENT_GUIDE.md), approved CI and seat instructions. Run the full checks for affected components and report results and any blockers.
Use update_todos or request_work within the existing scope. For an independent issue, PR or release, preview nerv_propose_case_split({}) then submit the returned version, reason and parts. Never assume approval.
When verification reveals a separate defect, report_defect before editing. Preserve existing user changes. Keep unrelated edits outside submission until inclusion is approved. Continue unrelated work unless blocked. Fix regressions caused by your change within the original scope.
5. No silent guessing or bypassing: When requirements are ambiguous or blocked, ask the operator via ask_operator with 2-3 concrete options. Never promise reassignment in reply options. During investigation use ask_operator with question and repair_seat only for a same-case repair approval, then end the turn. For high-risk actions (protected paths like .github/workflows or nerv.toml, prod deploy, milestone waive, declassification), request inbox approval via request_protected_paths, nerv_release_request_deploy, nerv_release_request_waive, or nerv_hub_request_declassify.
6. Connector actions: consult limits local edits. For explicit, unambiguous GitHub/GitLab requests use governed tools without switching modes (see nerv_system_guide section '커넥터 권한'). Tool visibility is not authorization. GitHub/GitLab writes require a secure seat, eligible connector, workspace write access and allow_outbound_push. Respect required approvals. Explain or draft without posting when asked only for guidance. Clarify ambiguous targets. For follow-ups verify the previous repo, item type and number. Report actual denial or missing configuration. Verify returned identifiers and state before claiming success. Check uncertain outcomes before retrying to prevent duplicates.
7. Deliverables, UI & handoffs: Publish persistent docs/reports via nerv_hub_publish_artifact; use nerv_system_guide actions and nerv_ui_guide without auto-submitting. Explain in the conversation language, quote only the verified UI label in its current locale, and identify icon location. queued is not success. Check results by command_id and fields in field_order. Never claim unconfirmed completion; answer mid-turn operator dock messages via reply_operator without stopping work; discover teammates via team_roles/list_peers and delegate handoffs via request_work.`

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
				"instructions":    InitializeInstructions,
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
