  function tokenOf(init) {
    try {
      let raw = (new Headers(init.headers || {}).get("X-Nerv-Token") || "").trim();
      if (raw.startsWith("{")) {
        const obj = JSON.parse(raw);
        raw = String(obj.secure_token || obj.open_token || raw).trim();
      }
      return raw;
    } catch { return ""; }
  }
  async function handle(path, params, init) {
    await ready;
    const method = String(init.method || "GET").toUpperCase();
    if (method === "GET" && path === "/auth/options") {
      return json(200, {oidc: false});
    }
    const role = TOKENS[tokenOf(init)];
    if (!role) return json(401, {error: "missing or invalid session token"});
    if (method === "POST" && path === "/api/logout") {
      return json(200, {ok: true});
    }
    if (method === "POST" && path === "/api/stream/ticket") {
      const zt = zoneFor(role, params);
      if (zt.error) return json(zt.status, {error: zt.error});
      return issueTicket(role, zt.zone);
    }
    if (method !== "GET") {
      if (role !== "manager") return json(403, {error: "mutation requires secure manager session token"});
      const relAttMatch = /^\/api\/releases\/([^/]+)\/milestones\/([^/]+)\/attachments$/.exec(path);
      if (method === "POST" && relAttMatch && typeof FormData !== "undefined" && init.body instanceof FormData) {
        const rid = decodeURIComponent(relAttMatch[1]);
        const msId = decodeURIComponent(relAttMatch[2]);
        const row = state.releases.find(r => r.release.release_id === rid);
        if (!row) return json(404, {error: "release not found"});
        const ms = (row.release.test_schedule || []).find(m => m.milestone_id === msId);
        if (!ms) return json(404, {error: "milestone not found"});
        const file = init.body.get("file");
        const titleVal = String(init.body.get("title") || "").trim();
        if (!file || typeof file === "string") return json(400, {error: "file is required"});
        const attId = "att-up-" + Date.now().toString(36);
        const url = URL.createObjectURL(file);
        const att = {
          id: attId,
          title: titleVal || file.name || "첨부파일",
          url,
          filename: file.name || "attachment",
          content_type: file.type || "application/octet-stream",
          size_bytes: file.size || 0,
          added_by: "demo-manager",
          created_at: new Date().toISOString()
        };
        ms.attachments = Array.isArray(ms.attachments) ? ms.attachments : [];
        ms.attachments.push(att);
        broadcast({type: "release.test_updated", zone: "secure", data: {release_id: rid}});
        return json(201, {attachment: att, release: row.release});
      }
      let body = {};
      try { if (init.body) body = JSON.parse(init.body); } catch { return json(400, {error: "invalid JSON body"}); }

      if ((path === "/api/capabilities/preview" || path === "/api/setup/capabilities/preview" || path === "/api/capabilities") && (method === "POST" || method === "PUT")) {
        const z = params.get("zone") || body.zone || "secure";
        const wsId = params.get("workspace_id") || body.workspace_id || "nerv";
        const modeVal = body.mode || (path.startsWith("/api/setup/") ? "initial" : "workspace");
        state.capState = state.capState || {
          revision: "demo-cap-v1",
          enabled: { repo: true, seats: true, connector: true, stages: true },
          providers: { "pr.provider": "github-orders", "ci.provider": "github-orders" },
        };
        if (body.changes && typeof body.changes === "object") {
          if (body.expected_revision && body.expected_revision !== state.capState.revision) {
            return json(409, { error: "catalog changed", code: "revision_conflict" });
          }
          const nextEnabled = { ...state.capState.enabled };
          const nextProviders = { ...state.capState.providers };
          for (const [fid, patch] of Object.entries(body.changes)) {
            if (typeof patch?.enabled === "boolean") nextEnabled[fid] = patch.enabled;
            if (patch?.providers && typeof patch.providers === "object") {
              Object.assign(nextProviders, patch.providers);
            }
          }
          const affected = [];
          const diagnostics = [];
          if (!nextEnabled.repo && nextEnabled.stages) {
            affected.push("stages");
            diagnostics.push({
              code: "missing_capability",
              severity: "warning",
              feature_id: "stages",
              capability: "repository.git",
              message: "Disabling Git repository affects PR and back-merge automation; generic stages remain available.",
              action_path: "/settings",
            });
          }
          const valid = diagnostics.every(d => d.severity !== "error");
          const applied = method === "PUT" && path === "/api/capabilities" && valid;
          if (applied) {
            state.capState.enabled = nextEnabled;
            state.capState.providers = nextProviders;
            state.capState.revision = "demo-cap-v" + (Date.now() % 10000);
          }
          const mkFeat = (id, order, uiExtIds, extra = {}) => ({
            id, version: "1.0.0", modes: ["initial", "workspace"], order,
            configurable: true,
            desired_state: nextEnabled[id] ? "enabled" : "disabled",
            effective_state: nextEnabled[id] ? "enabled" : "disabled",
            ui_extension_ids: uiExtIds,
            permissions: [],
            reasons: diagnostics.filter(d => d.feature_id === id),
            ...extra,
          });
          return json(200, {
            contract_version: 1,
            revision: state.capState.revision,
            mode: modeVal,
            zone: z,
            workspace_id: wsId,
            valid,
            applied,
            affected,
            diagnostics,
            granted_permissions: [],
            features: [
              mkFeat("repo", 10, [], { provides: [{ capability: "repository.git", version: "1.0.0" }] }),
              mkFeat("seats", 20, ["seats"], { provides: [{ capability: "companion.manage", version: "1.0.0" }] }),
              mkFeat("connector", 30, [], {
                provides: [{ capability: "pr.provider", version: "1.0.0" }, { capability: "ci.provider", version: "1.0.0" }],
                providers: [
                  { id: "github-orders", label: "GitHub (acme/orders-service)", capabilities: ["pr.provider", "ci.provider"] },
                  { id: "gitlab-orders", label: "GitLab (acme/orders-service)", capabilities: ["pr.provider", "ci.provider"] },
                ],
                current_providers: { ...nextProviders },
              }),
              mkFeat("stages", 40, ["releases"], { provides: [{ capability: "stage.manage", version: "1.0.0" }] }),
            ],
          });
        }
        const selected = Array.isArray(body.selected_features) ? body.selected_features : [];
        const chosenProviders = (body.provider_choices && typeof body.provider_choices === "object") ? body.provider_choices : {};
        const stageKind = String(body.stage_kind || "software").trim().toLowerCase();
        const repoCfg = state.settings?.repos;
        const hasExistingRepo = Array.isArray(repoCfg) ? repoCfg.length > 0 : Object.keys(repoCfg || {}).length > 0;
        const hasRepo = selected.includes("repo") || hasExistingRepo;
        const stagesBlocked = selected.includes("stages") && stageKind === "software" && !hasRepo;
        const features = [
          {
            id: "repo", version: "1.0.0", modes: ["initial", "workspace", "join_cluster"], order: 10,
            provides: [{capability: "git.repository", version: "1"}], requires: [], optional: [], conflicts: [],
            effective_state: selected.includes("repo") ? "enabled" : "disabled", reasons: [], later_path: "/settings",
          },
          {
            id: "seats", version: "1.0.0", modes: ["initial", "workspace", "join_cluster"], order: 20,
            provides: [{capability: "companion.seats", version: "1"}], requires: [], optional: [], conflicts: [],
            effective_state: selected.includes("seats") ? "enabled" : "disabled", reasons: [], later_path: "/companions",
          },
          {
            id: "connector", version: "1.0.0", modes: ["initial", "workspace"], order: 30,
            provides: [{capability: "pr.provider", version: "1"}, {capability: "ci.provider", version: "1"}],
            requires: [], optional: [], conflicts: [],
            providers: [
              {id: "github-orders", label: "GitHub (acme/orders-service)", capabilities: ["pr.provider", "ci.provider"]},
              {id: "gitlab-orders", label: "GitLab (acme/orders-service)", capabilities: ["pr.provider", "ci.provider"]},
            ],
            effective_state: selected.includes("connector") ? "enabled" : "disabled", reasons: [], later_path: "/settings",
          },
          {
            id: "stages", version: "1.0.0", modes: ["initial", "workspace"], order: 40,
            provides: [{capability: "release.stages", version: "1"}], requires: [], optional: [], conflicts: [],
            conditional_requires: [
              {when: "pr_automation", requires: [{capability: "pr.provider", version: "1"}]},
              {when: "backmerge", requires: [{capability: "pr.provider", version: "1"}]},
              {when: "ci", requires: [{capability: "ci.provider", version: "1"}]},
            ],
            effective_state: stagesBlocked ? "blocked" : (selected.includes("stages") ? "enabled" : "disabled"),
            reasons: stagesBlocked ? [{code: "missing_repository", message: "Software delivery requires a connected repository.", feature_id: "repo", action_path: "/settings"}] : [],
            later_path: "/releases/stages",
          },
        ];
        const missingProvider = selected.includes("connector") && !chosenProviders["pr.provider"];
        return json(200, {
          contract_version: 1,
          revision: "demo-cap-v1",
          mode: modeVal,
          zone: z,
          workspace_id: wsId,
          valid: !stagesBlocked && !missingProvider,
          applied: false,
          features,
          diagnostics: stagesBlocked
            ? [{code: "missing_repository", message: "Software delivery stage requires a Git repository."}]
            : (missingProvider ? [{code: "provider_choice_required", message: "Explicitly choose a provider for pr.provider."}] : []),
        });
      }

      if (path === "/api/agents/quota/refresh" && method === "POST") {
        const zt = zoneFor(role, params);
        if (zt.error) return json(zt.status, {error: zt.error});
        const z = zt.zone;
        if (role !== "manager" || z !== "secure") return json(403, {error: "forbidden"});
        const rtId = String(body?.runtime_id || "").trim();
        if (!rtId) return json(400, {error: "invalid runtime_id"});
        const target = byZone(state.agents, z).find(a => a.runtime_id === rtId);
        if (!target) return json(404, {error: "runtime not found"});
        const nowIso = new Date().toISOString();
        const prev = target.provider_quota;
        if (!prev || prev.status === "unsupported") {
          return json(200, {
            runtime_id: rtId,
            provider_quota: {
              status: "unsupported", source: prev?.source || null, observed_at: null,
              stale: false, can_refresh: false, retry_at: null, windows: []
            }
          });
        }
        if (prev.status === "auth_expired") {
          target.provider_quota = {
            ...prev,
            status: "auth_expired",
            stale: Boolean(prev.observed_at),
            can_refresh: true
          };
          return json(200, {runtime_id: rtId, provider_quota: target.provider_quota});
        }
        const nextWindows = (prev.windows || []).map((w, i) => {
          if (i === 0 && typeof w.remaining_pct === "number") {
            const nextPct = w.remaining_pct === 0 ? 0 : Math.min(100, Math.round((w.remaining_pct + 5.5) * 10) / 10);
            return {...w, remaining_pct: nextPct};
          }
          return w;
        });
        target.provider_quota = {
          ...prev,
          status: "ok",
          observed_at: nowIso,
          stale: false,
          can_refresh: true,
          retry_at: null,
          windows: nextWindows
        };
        return json(200, {runtime_id: rtId, provider_quota: target.provider_quota});
      }

      if (path === "/api/users" && method === "PUT") {
        const subject = String(body.subject || "").trim();
        const userRole = String(body.role || "viewer").trim();
        const scope = userRole === "admin" ? "secure" : String(body.scope || "open").trim();
        if (!subject) return json(400, {error: "subject is required"});
        const entry = {issuer: body.issuer || state.usersIssuer, subject, role: userRole, scope, managed_seats:body.managed_seats || []};
        const idx = state.users.findIndex(u => u.subject === subject && u.issuer === entry.issuer);
        if (idx >= 0) state.users[idx] = entry;
        else state.users.push(entry);
        return json(200, {user: entry, users: state.users});
      }
      if (path === "/api/users" && method === "DELETE") {
        const subject = String(body.subject || "").trim();
        state.users = state.users.filter(u => u.subject !== subject || u.issuer !== body.issuer);
        return json(200, {revoked: true, subject});
      }
      if (path === "/api/users/end-sessions" && method === "POST") {
        const subject = String(body.subject || "").trim();
        return json(200, {ended: true, subject});
      }
      if (path === "/api/remote-handoffs" && method === "POST") {
        const id = String(body.id || "").trim();
        const node = String(body.node || "").trim();
        const act = String(body.action || "").trim();
        const idx = state.remoteHandoffs.findIndex(h => h.id === id && (!node || h.node === node));
        if (idx < 0) return json(404, {error: "remote handoff not found"});
        const job = state.remoteHandoffs[idx];
        if (act === "approve") {
          job.status = "review";
          job.draft = `에이전트 분석 초안: ${job.seat} 담당 에이전트가 원격 요청("${job.request}")을 검토했습니다.\n예상 산출물(${job.expected})을 기준으로 원 세션(${job.node} / ${job.parent})에 회신할 내용을 검토 후 전송해 주세요.`;
          broadcast({type: "node.catalog.changed", zone: job.zone, data: {id: job.id, status: job.status}});
          return json(200, {ok: true, request: job});
        }
        if (act === "release" || act === "reject") {
          state.remoteHandoffs.splice(idx, 1);
          broadcast({type: "node.catalog.changed", zone: job.zone, data: {id: job.id, action: act}});
          return json(200, {ok: true, action: act, id: job.id});
        }
        return json(400, {error: "unsupported remote handoff action"});
      }
      const patchRelMatch = /^\/api\/releases\/([^/]+)$/.exec(path);
      if (method === "PATCH" && patchRelMatch) {
        const rid = decodeURIComponent(patchRelMatch[1]);
        const row = state.releases.find(r => r.release.release_id === rid);
        if (!row) return json(404, {error: "release not found"});
        if (row.release.state === "released" || row.release.state === "rolled_back") {
          return json(409, {error: "cannot modify finalized release"});
        }
        const rel = row.release;
        const issues = typeof body.issues_csv === "string" ? splitCsv(body.issues_csv) : body.included_issues || rel.included_issues || [];
        const issueError = demoReleaseIssueError(issues, rel.zone || "secure");
        if (issueError) return issueError;
        if (typeof body.version === "string" && body.version.trim()) rel.version = body.version.trim();
        if (typeof body.title === "string" && body.title.trim()) rel.title = body.title.trim();
        if (typeof body.release_date === "string" && body.release_date.trim()) rel.release_date = body.release_date.trim();
        if (typeof body.freeze_date === "string" && body.freeze_date.trim()) rel.freeze_date = body.freeze_date.trim();
        rel.deployment = rel.deployment || {};
        if (typeof body.candidate_sha === "string") rel.deployment.candidate_sha = body.candidate_sha.trim();
        if (typeof body.rollback_ref === "string") rel.deployment.rollback_ref = body.rollback_ref.trim();
        if (typeof body.connector === "string") rel.deployment.connector = body.connector.trim();
        if (typeof body.deploy_case_id === "string") rel.deployment.deploy_case_id = body.deploy_case_id.trim();
        if (typeof body.workflows_csv === "string") {
          rel.deployment.required_workflows = body.workflows_csv.split(",").map(s => s.trim()).filter(Boolean);
        }
        if (typeof body.cases_csv === "string") {
          rel.included_cases = body.cases_csv.split(",").map(s => s.trim()).filter(Boolean);
        }
        rel.included_issues = issues;
        rel.state = "planning";
        rel.deployment.deploy_decision_id = "";
        for (const ms of (rel.test_schedule || [])) {
          ms.status = "pending";
          ms.completed_at = "";
          ms.artifact_uri = "";
          ms.waive_decision_id = "";
          if (rel.release_date) ms.planned_date = rel.release_date;
        }
        recomputeDemoReleaseReadiness(row);
        broadcast({type: "release.updated", zone: rel.zone, data: {release_id: rid}});
        return json(200, {release: rel});
      }

      const pruneMatch = /^\/api\/seats\/([^/]+)\/dossier\/([^/]+)$/.exec(path);
      if (method === "DELETE" && pruneMatch) {
        const zr = zoneFor(role, params);
        if (zr.error) return json(zr.status, {error: zr.error});
        return pruneDossier(decodeURIComponent(pruneMatch[1]), decodeURIComponent(pruneMatch[2]), zr.zone);
      }
      const delSeatMatch = /^\/api\/seats\/([^/]+)$/.exec(path);
      if (method === "DELETE" && delSeatMatch) {
        const sid = decodeURIComponent(delSeatMatch[1]);
        const idx = state.seats.findIndex(s => s.seat_id === sid);
        if (idx < 0) return json(404, {error: "seat not found"});
        const removed = state.seats.splice(idx, 1)[0];
        broadcast({type: "seat.retired", zone: removed.zone, data: {seat_id: sid}});
        return json(200, {deleted: true, seat_id: sid});
      }
      const deployMatch = /^\/api\/releases\/([^/]+)\/deploy$/.exec(path);
      if (method === "POST" && deployMatch) return deployDemoRelease(decodeURIComponent(deployMatch[1]));
      const rollbackMatch = /^\/api\/releases\/([^/]+)\/rollback$/.exec(path);
      if (method === "POST" && rollbackMatch) return rollbackDemoRelease(decodeURIComponent(rollbackMatch[1]));
      const relDocsMatch = /^\/api\/releases\/([^/]+)\/docs$/.exec(path);
      if (method === "POST" && relDocsMatch) return publishDemoReleaseDoc(decodeURIComponent(relDocsMatch[1]), body);
      const relTestsMatch = /^\/api\/releases\/([^/]+)\/tests$/.exec(path);
      if (method === "POST" && relTestsMatch) {
        const rid = decodeURIComponent(relTestsMatch[1]);
        const row = state.releases.find(r => r.release.release_id === rid);
        if (!row) return json(404, {error: "release not found"});
        const wf = String(body.workflow || "").trim();
        const stId = String(body.stage_id || "").trim();
        for (const m of row.release.test_schedule || []) {
          if (wf && m.workflow !== wf) continue;
          if (stId && m.stage_id !== stId) continue;
          if (m.workflow) m.status = "running";
        }
        recomputeDemoReleaseReadiness(row);
        broadcast({type: "release.test_updated", zone: "secure", data: {release_id: rid}});
        return json(200, {checked: true});
      }
      const relMsMatch = /^\/api\/releases\/([^/]+)\/milestones\/([^/]+)$/.exec(path);
      if (method === "POST" && relMsMatch) return updateDemoReleaseMilestone(decodeURIComponent(relMsMatch[1]), decodeURIComponent(relMsMatch[2]), body);
      const reqDeployMatch = /^\/api\/releases\/([^/]+)\/request-deploy$/.exec(path);
      if (method === "POST" && reqDeployMatch) return requestDemoReleaseDeploy(decodeURIComponent(reqDeployMatch[1]), body);
      const archRelMatch = /^\/api\/releases\/([^/]+)\/archive$/.exec(path);
      if (method === "POST" && archRelMatch) {
        const rid = decodeURIComponent(archRelMatch[1]);
        const relRow = state.releases.find(r => r.release.release_id === rid);
        if (!relRow) return json(404, {error: "release not found"});
        const wantArch = body.archived === undefined ? true : Boolean(body.archived);
        const st = relRow.release.state;
        if (wantArch && st !== "released" && st !== "rolled_back") {
          return json(400, {error: "only finalized releases can be archived"});
        }
        const nowIso = wantArch ? new Date().toISOString() : "";
        relRow.archived = wantArch;
        relRow.archived_at = nowIso;
        const linkedCaseIds = new Set(relRow.release.included_cases || []);
        if (relRow.release.deploy_case_id) linkedCaseIds.add(relRow.release.deploy_case_id);
        const linkedIssueIds = new Set(relRow.release.included_issues || []);
        for (const iss of state.issues) {
          if (iss.target_release_id === rid) {
            linkedIssueIds.add(iss.issue_id);
            if (iss.active_case_id) linkedCaseIds.add(iss.active_case_id);
          }
        }
        for (const c of state.cases) {
          if (!linkedCaseIds.has(c.case_id)) continue;
          c.archived = wantArch;
          c.archived_at = nowIso;
        }
        const linkedFbIds = new Set();
        for (const iss of state.issues) {
          if (!linkedIssueIds.has(iss.issue_id) && !linkedCaseIds.has(iss.active_case_id)) continue;
          iss.archived = wantArch;
          iss.archived_at = nowIso;
          if (wantArch && iss.status !== "released" && iss.status !== "closed" && iss.status !== "wontfix") iss.status = "closed";
          for (const fid of (iss.feedback_ids || [])) linkedFbIds.add(fid);
        }
        for (const fb of state.feedbacks) {
          if (linkedFbIds.has(fb.feedback_id) || linkedIssueIds.has(fb.linked_issue_id)) {
            fb.archived = wantArch;
            fb.archived_at = nowIso;
          }
        }
        broadcast({type: "release.updated", zone: relRow.release.zone || "secure", data: {release_id: rid, archived: wantArch}});
        return json(200, {release_id: rid, archived: wantArch, archived_at: nowIso});
      }
      const reqWaiveMatch = /^\/api\/releases\/([^/]+)\/request-waive$/.exec(path);
      if (method === "POST" && reqWaiveMatch) return requestDemoMilestoneWaive(decodeURIComponent(reqWaiveMatch[1]), body);
      if (method === "POST" && path === "/api/releases/validate-issues") {
        const ids = body.included_issues?.length ? body.included_issues : splitCsv(body.issues_csv);
        return demoReleaseIssueError(ids, body.zone || "secure") || json(200, {valid:true});
      }
      if (method === "POST" && path === "/api/releases") return planDemoRelease(body);
      if (method === "POST" && path === "/api/projects") {
        const pid = String(body.project_id || "").trim();
        if (!pid) return json(400, {error: "project_id is required"});
        if (!String(body.repo_id || "").trim()) return json(400, {error: "repo_id is required"});
        const proj = {
          zone: "secure", default_branch: "main", default_env: "prod", default_strategy: "rolling",
          milestone_source: "inline", enabled: true, ...body, project_id: pid,
          name: String(body.name || pid).trim()
        };
        const idx = state.projects.findIndex(p => p.project_id === pid);
        if (idx >= 0) state.projects[idx] = proj;
        else state.projects.push(proj);
        broadcast({type: "project.updated", zone: proj.zone, data: {project_id: pid}});
        return json(201, {project: proj});
      }
      const projValMatch = /^\/api\/projects\/([^/]+)\/validate$/.exec(path);
      if (method === "POST" && projValMatch) {
        const pid = decodeURIComponent(projValMatch[1]);
        const proj = state.projects.find(p => p.project_id === pid);
        if (!proj) return json(404, {error: "project not found"});
        const checks = [
          {name: "repo", status: "ok", message: `대상 저장소(${proj.repo_id}) 연결 확인됨`},
          {name: "ci_connector", status: proj.ci_connector ? "ok" : "warn", message: proj.ci_connector ? `CI 커넥터(${proj.ci_connector}) 확인됨` : "CI 커넥터가 미지정 상태입니다"}
        ];
        if (proj.gitops_connector) checks.push({name: "gitops_connector", status: "ok", message: `GitOps 커넥터(${proj.gitops_connector}) 확인됨`});
        if (proj.canary_connector) checks.push({name: "canary_connector", status: "ok", message: `카나리아 커넥터(${proj.canary_connector}) 확인됨`});
        return json(200, {project_id: pid, ok: checks.every(c => c.status !== "error"), checks});
      }
      const projItemMatch = /^\/api\/projects\/([^/]+)$/.exec(path);
      if (method === "PUT" && projItemMatch) {
        const pid = decodeURIComponent(projItemMatch[1]);
        const idx = state.projects.findIndex(p => p.project_id === pid);
        const proj = {
          zone: "secure", default_branch: "main", default_env: "prod", default_strategy: "rolling",
          milestone_source: "inline", enabled: true, ...body, project_id: pid
        };
        if (idx >= 0) state.projects[idx] = proj;
        else state.projects.push(proj);
        broadcast({type: "project.updated", zone: proj.zone, data: {project_id: pid}});
        return json(200, {project: proj});
      }
      if (method === "DELETE" && projItemMatch) {
        const pid = decodeURIComponent(projItemMatch[1]);
        const idx = state.projects.findIndex(p => p.project_id === pid);
        if (idx < 0) return json(404, {error: "project not found"});
        state.projects.splice(idx, 1);
        broadcast({type: "project.deleted", zone: "secure", data: {project_id: pid}});
        return json(200, {deleted: true, project_id: pid});
      }
      if (method === "POST" && path === "/api/declassify") return requestDemoDeclassify(body);
      const solveMatch = /^\/api\/cases\/([^/]+)\/solve$/.exec(path);
      if (method === "POST" && solveMatch) {
        const cid = decodeURIComponent(solveMatch[1]);
        const c = state.cases.find(x => x.case_id === cid);
        if (!c) return json(404, {error: "case not found"});
        const sid = String(body.seat_id || c.assigned_seat || "orders-api").trim();
        const sess = String(body.session_id || c.assigned_session || ("case-" + cid)).trim();
        c.assigned_seat = sid;
        c.assigned_session = sess;
        c.state = "verified";
        c.evidence_secured = true;
        c.steps = [
          {step_id: "step_1", title: "케이스 목표 및 코드 영향 범위 확인", status: "done"},
          {step_id: "step_2", title: "격리 작업공간 구현 및 회귀 테스트 통과", status: "done"},
          {step_id: "step_3", title: "대상 브랜치 통합 완료", status: "done"}
        ];
        (state.caseOutputs[cid] ||= []).push({
          output_id: `out_solve_${cid}_${Date.now()}`,
          case_id: cid,
          task_id: "case_solve",
          seat_id: sid,
          session_id: sess,
          delegate: "codex",
          zone: c.zone,
          mode: "execute",
          status: "completed",
          request_summary: String(body.prompt || c.goal || "").trim(),
          request_prompt: String(body.prompt || c.goal || "").trim(),
          headline: "담당 에이전트 자율 수행 및 통합 완료",
          excerpt: "- [x] 케이스 목표 및 코드 영향 범위 확인\n- [x] 격리 작업공간 구현 및 회귀 테스트 통과\n- [x] 대상 브랜치 통합 완료",
          created_at: new Date().toISOString()
        });
        broadcast({type: "hill.moved", case_id: cid, zone: c.zone, data: {to: "verified"}});
        return json(200, {case_id: cid, seat_id: sid, session_id: sess, mode: "execute", resulting_hill_state: "verified", steps: c.steps});
      }
      const stepsMatch = /^\/api\/cases\/([^/]+)\/steps$/.exec(path);
      if (method === "POST" && stepsMatch) {
        const cid = decodeURIComponent(stepsMatch[1]);
        const c = state.cases.find(x => x.case_id === cid);
        if (!c) return json(404, {error: "case not found"});
        c.steps = (Array.isArray(body.steps) ? body.steps : []).map((st, idx) => ({
          step_id: st.step_id || ("step_" + (idx + 1)),
          title: String(st.title || "").trim(),
          status: String(st.status || "pending").trim(),
          ...(st.assigned_seat ? {assigned_seat: String(st.assigned_seat).trim()} : {})
        })).filter(st => st.title);
        broadcast({type: "stream.output", zone: c.zone});
        return json(200, {case_id: cid, steps: c.steps});
      }
      const planStepsMatch = /^\/api\/cases\/([^/]+)\/plan-steps$/.exec(path);
      if (method === "POST" && planStepsMatch) {
        const cid = decodeURIComponent(planStepsMatch[1]);
        const c = state.cases.find(x => x.case_id === cid);
        if (!c) return json(404, {error: "case not found"});
        const zSeats = state.seats.filter(s => s.zone === c.zone);
        const s1 = String(body.seat_id || c.assigned_seat || zSeats[0]?.seat_id || "sec-dev").trim();
        const s2 = zSeats.find(s => s.seat_id !== s1)?.seat_id || s1;
        c.steps = [
          {step_id: "step_1", title: "원인 분석 및 핵심 수정", status: "pending", assigned_seat: s1},
          {step_id: "step_2", title: "연관 모듈 반영 및 회귀 검증", status: "pending", assigned_seat: s2}
        ];
        broadcast({type: "stream.output", zone: c.zone});
        return json(200, {case_id: cid, seat_id: s1, session_id: c.assigned_session || ("case-" + cid), steps: c.steps});
      }
      const assigneeMatch = /^\/api\/cases\/([^/]+)\/assignee$/.exec(path);
      if (method === "POST" && assigneeMatch) {
        const cid = decodeURIComponent(assigneeMatch[1]);
        const c = state.cases.find(x => x.case_id === cid);
        if (!c) return json(404, {error: "case not found"});
        const seatId = String(body.seat_id || "").trim();
        if (!seatId) return json(400, {error: "seat_id is required"});
        if (c.aborted || c.state === "closed" || c.state === "verified") {
          return json(409, {code: "case_finalized", error: "case is finalized"});
        }
        const expected = String(body.expected_assigned_seat || "").trim();
        const prevSeat = String(c.assigned_seat || "").trim();
        if (expected && prevSeat !== expected) {
          return json(409, {code: "assignee_conflict", error: "concurrent assignee conflict"});
        }
        const seatObj = state.seats.find(s => s.seat_id === seatId);
        if (!seatObj) return json(404, {error: "seat not found"});
        if (c.zone === "open" && seatObj.zone === "secure") {
          return json(403, {error: "cannot assign open-zone case to secure seat"});
        }
        const nextSess = String(body.session_id || "").trim();
        c.assigned_seat = seatId;
        c.assigned_session = seatId === prevSeat && !nextSess ? (c.assigned_session || "") : nextSess;
        const activeRunPreserved = c.state === "cell_running" || c.state === "downhill" || (Array.isArray(c.active_runs) && c.active_runs.length > 0);
        const queued = Number(c.queue_position || 0) > 0;
        const queueReplaced = queued && prevSeat !== seatId;
        broadcast({type: "case.updated", case_id: cid, zone: c.zone, data: {assigned_seat: c.assigned_seat, assigned_session: c.assigned_session}});
        return json(200, {
          case_id: cid,
          assigned_seat: c.assigned_seat,
          assigned_session: c.assigned_session,
          previous_seat: prevSeat,
          state: c.state,
          queued,
          queue_position: queued ? Number(c.queue_position || 1) : 0,
          queue_replaced: queueReplaced,
          active_run_preserved: activeRunPreserved
        });
      }
      const relOptsMatch = /^\/api\/cases\/([^/]+)\/release-options$/.exec(path);
      if (method === "POST" && relOptsMatch) {
        const cid = decodeURIComponent(relOptsMatch[1]);
        const c = state.cases.find(x => x.case_id === cid);
        if (!c) return json(404, {error: "case not found"});
        const targetRelId = String(body.target_release_id || "").trim();
        const autoMerge = Boolean(body.auto_merge_on_verify);
        if (autoMerge && !targetRelId) {
          return json(400, {error: "auto_merge_on_verify requires target_release_id"});
        }
        c.target_release_id = targetRelId;
        c.auto_merge_on_verify = autoMerge;
        if (targetRelId) {
          const relRow = state.releases.find(r => r.release.release_id === targetRelId && r.release.state !== "released" && r.release.state !== "rolled_back");
          if (relRow) {
            relRow.release.included_cases = relRow.release.included_cases || [];
            if (!relRow.release.included_cases.includes(cid)) relRow.release.included_cases.push(cid);
            if (relRow.release.release_branch) c.target_branch = relRow.release.release_branch;
          }
        }
        broadcast({type: "case.updated", case_id: cid, zone: c.zone, data: {target_release_id: targetRelId, auto_merge_on_verify: autoMerge}});
        return json(200, {case: c, target_release_id: c.target_release_id, auto_merge_on_verify: c.auto_merge_on_verify});
      }
      const invMatch = /^\/api\/cases\/([^/]+)\/investigate$/.exec(path);
      if (method === "POST" && invMatch) return investigateDemoCase(decodeURIComponent(invMatch[1]), body);
      const pactSubMatch = /^\/api\/cases\/([^/]+)\/pact\/submit$/.exec(path);
      if (method === "POST" && pactSubMatch) return submitDemoCasePact(decodeURIComponent(pactSubMatch[1]), body);
      const pactRatMatch = /^\/api\/cases\/([^/]+)\/pact\/ratify$/.exec(path);
      if (method === "POST" && pactRatMatch) return ratifyDemoCasePact(decodeURIComponent(pactRatMatch[1]));
      const runCaseMatch = /^\/api\/cases\/([^/]+)\/run$/.exec(path);
      if (method === "POST" && runCaseMatch) return runDemoCase(decodeURIComponent(runCaseMatch[1]), body);
      const steerCaseMatch = /^\/api\/cases\/([^/]+)\/steer$/.exec(path);
      if (method === "POST" && steerCaseMatch) return steerDemoCase(decodeURIComponent(steerCaseMatch[1]), body);
      const retroMatch = /^\/api\/cases\/([^/]+)\/retro$/.exec(path);
      if (method === "POST" && retroMatch) return publishDemoCaseReport(decodeURIComponent(retroMatch[1]), body);
      const caseDocsMatch = /^\/api\/cases\/([^/]+)\/docs$/.exec(path);
      if (method === "POST" && caseDocsMatch) return attachDemoCaseDoc(decodeURIComponent(caseDocsMatch[1]), body);
      if (method === "POST" && path === "/api/issues/triage") return triageDemoIssues(body);
      if (method === "POST" && path === "/api/issues/propose") return proposeDemoIssues(body);
      const closeIssMatch = /^\/api\/issues\/([^/]+)\/close$/.exec(path);
      if (method === "POST" && closeIssMatch) return closeDemoIssue(decodeURIComponent(closeIssMatch[1]), body);
      function cascadeDemoCaseArchive(cid, wantArch, nowIso) {
        const linkedIssIds = new Set();
        const linkedFbIds = new Set();
        for (const iss of state.issues) {
          if (iss.active_case_id !== cid) continue;
          iss.archived = wantArch;
          iss.archived_at = nowIso;
          if (wantArch && iss.status !== "released" && iss.status !== "closed" && iss.status !== "wontfix") iss.status = "closed";
          linkedIssIds.add(iss.issue_id);
          for (const fid of (iss.feedback_ids || [])) linkedFbIds.add(fid);
        }
        for (const fb of state.feedbacks) {
          if (linkedFbIds.has(fb.feedback_id) || linkedIssIds.has(fb.linked_issue_id)) {
            fb.archived = wantArch;
            fb.archived_at = nowIso;
          }
        }
      }
      if (method === "POST" && path === "/api/cases/archive-completed") {
        const targetZone = String(body.zone || "secure") === "open" ? "open" : "secure";
        let count = 0;
        const nowIso = new Date().toISOString();
        for (const c of state.cases) {
          if (targetZone === "open" && c.zone !== "open") continue;
          const isFin = c.state === "verified" || c.state === "closed" || Boolean(c.aborted);
          if (isFin && !c.archived) {
            c.archived = true;
            c.archived_at = nowIso;
            cascadeDemoCaseArchive(c.case_id, true, nowIso);
            count++;
          }
        }
        return json(200, {zone: targetZone, count});
      }
      const archCaseMatch = /^\/api\/cases\/([^/]+)\/archive$/.exec(path);
      if (method === "POST" && archCaseMatch) {
        const cid = decodeURIComponent(archCaseMatch[1]);
        const c = state.cases.find(x => x.case_id === cid);
        if (!c) return json(404, {error: "case not found"});
        const wantArch = body.archived === undefined ? true : Boolean(body.archived);
        if (wantArch && !canArchiveCase(c, activeRunsFor("secure", cid))) return json(400, {error: "case cannot be archived"});
        const nowIso = wantArch ? new Date().toISOString() : "";
        c.archived = wantArch;
        c.archived_at = nowIso;
        cascadeDemoCaseArchive(cid, wantArch, nowIso);
        return json(200, {case_id: cid, archived: c.archived, archived_at: c.archived_at});
      }
      if (method === "POST" && path === "/api/cases") return createDemoCase(body);
      if (method === "POST" && path === "/api/team-roles") {
        const z = String(body.zone || "secure").trim() || "secure";
        state.teamRoles ||= {secure: {revision: 0, text: ""}, open: {revision: 0, text: ""}};
        const cur = state.teamRoles[z] || {revision: 0, text: ""};
        state.teamRoles[z] = {revision: cur.revision + 1, text: String(body.text || "").trim()};
        return json(200, state.teamRoles[z]);
      }
      if (method === "POST" && path === "/api/seats") return provisionDemoSeat(body);
      if (method === "POST" && path === "/api/judges") {
        const z = String(body.zone || "secure").trim() || "secure";
        state.judges ||= [];
        state.judges = state.judges.filter(j => j.zone !== z);
        if (!body.delete) {
          state.judges.push({
            zone: z,
            delegate: String(body.delegate || "").trim(),
            endpoint_profile: String(body.endpoint_profile || "").trim(),
            model: String(body.model || "").trim(),
            ...(Array.isArray(body.issue_features) && body.issue_features.length ? {issue_features: body.issue_features} : {})
          });
        }
        return json(200, {saved: true, judges: state.judges});
      }
      if (method === "POST" && path === "/api/judges/diagnose-roles") {
        const z = String(body.zone || "secure").trim() || "secure";
        const zSeats = byZone(state.seats, z);
        const unassigned = zSeats.filter(s => !String(s.responsibility || "").trim()).map(s => s.seat_id);
        return json(200, {
          zone: z,
          verdict: "gaps_found",
          summary: "현재 백엔드 개발 컴패니언은 구성되어 있으나, 독립적인 **QA/E2E 검증 전담**과 **릴리즈/보안 반출 검토** 역할이 비어 있습니다. 아래 제안 역할을 클릭해 새 에이전트에 바로 배정할 수 있습니다.",
          suggested_roles: ["QA/E2E 자동 검증 전담", "보안 및 반출 검토", "릴리즈 운영 및 모니터링"],
          seats_count: zSeats.length,
          unassigned_seats: unassigned
        });
      }
      const askSeatMatch = /^\/api\/seats\/([^/]+)\/ask$/.exec(path);
      if (method === "POST" && askSeatMatch) return askDemoSeat(decodeURIComponent(askSeatMatch[1]), body);
      const swSeatMatch = /^\/api\/seats\/([^/]+)\/switch$/.exec(path);
      if (method === "POST" && swSeatMatch) return switchDemoSeat(decodeURIComponent(swSeatMatch[1]), body);
      const drSeatMatch = /^\/api\/seats\/([^/]+)\/dream$/.exec(path);
      if (method === "POST" && drSeatMatch) return dreamDemoSeat(decodeURIComponent(drSeatMatch[1]));
      if (method === "POST" && path === "/api/peers/invite") {
        const z = String(body.zone || "secure").trim() || "secure";
        const project = String(body.project || "").trim() || (state.settings?.workspaces?.[0]?.id || "orders-service");
        const advUrl = String(body.advertise_url || "").trim() || "https://seoul-hq.nerv.internal:18443";
        const expiresAt = new Date(Date.now() + 10 * 60 * 1000).toISOString();
        const payloadObj = {
          v: 1,
          node_id: "node-seoul-hq",
          url: advUrl,
          cert_sha256: "7f4e9a2c1b8d6034e5a19f02c8b7d4e61234567890abcdef1234567890abcdef",
          zone: z,
          project,
          pairing_token: "demo_tok_" + Math.random().toString(36).slice(2, 12),
          expires_at: expiresAt
        };
        const rawJson = JSON.stringify(payloadObj);
        const b64 = (typeof btoa === "function"
          ? btoa(unescape(encodeURIComponent(rawJson)))
          : Buffer.from(rawJson, "utf8").toString("base64"))
          .replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
        return json(200, {
          invite_key: "nerv-peer-v1:" + b64,
          node_id: payloadObj.node_id,
          url: payloadObj.url,
          cert_sha256: payloadObj.cert_sha256,
          zone: z,
          project,
          expires_at: expiresAt
        });
      }
      if (method === "POST" && path === "/api/peers/register") {
        const rawKey = String(body.invite_key || "").trim();
        if (!rawKey) return json(400, {error: "invite_key is required"});
        let parsed = null;
        if (rawKey.startsWith("nerv-peer-v1:")) {
          try {
            const b64 = rawKey.slice("nerv-peer-v1:".length).replace(/-/g, "+").replace(/_/g, "/");
            const padded = b64 + "=".repeat((4 - (b64.length % 4)) % 4);
            const decoded = typeof atob === "function"
              ? decodeURIComponent(escape(atob(padded)))
              : Buffer.from(padded, "base64").toString("utf8");
            parsed = JSON.parse(decoded);
          } catch (_) {
            parsed = null;
          }
        }
        state.configuredPeers ||= [];
        const peerId = String(parsed?.node_id || ("node-paired-" + (state.configuredPeers.length + 1))).trim();
        const peerZone = String(parsed?.zone || "secure").trim() || "secure";
        const peerProject = String(parsed?.project || "orders-service").trim() || "orders-service";
        const peerUrl = String(parsed?.url || ("https://" + peerId + ".nerv.internal:18443")).trim();
        const peerPin = String(parsed?.cert_sha256 || "3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b1c2d3e4f5a6b7c8d9e0f1a2b3c4d").trim();
        const sendHandoffs = body.send_handoffs !== false;
        const existingIdx = state.configuredPeers.findIndex(p => p.id === peerId);
        const peerEntry = {
          id: peerId,
          url: peerUrl,
          cert_sha256: peerPin,
          zone: peerZone,
          project: peerProject,
          send_handoffs: sendHandoffs,
          publish: existingIdx >= 0 ? (state.configuredPeers[existingIdx].publish || []) : []
        };
        if (existingIdx >= 0) state.configuredPeers[existingIdx] = peerEntry;
        else state.configuredPeers.push(peerEntry);
        state.remoteNodes ||= [];
        if (!state.remoteNodes.some(n => n.node_id === peerId)) {
          state.remoteNodes.push({node_id: peerId, project: peerProject, zone: peerZone, online: true, seats: []});
        }
        let createdWorkspace = false;
        const remoteMeta = buildDemoWorkspaceMeta(peerProject);
        if (body.create_workspace && peerProject) {
          state.settings ||= {};
          state.settings.workspaces ||= [];
          if (!state.settings.workspaces.some(w => (w.workspace_id || w.id) === peerProject)) {
            state.settings.workspaces.push({workspace_id: peerProject, name: remoteMeta.name || peerProject, repositories: [], seats: [], connectors: []});
            state.workspaceContexts[peerProject] = {description: remoteMeta.description || ""};
            state.workspaceMetaRevisions[peerProject] = remoteMeta.revision || 1;
            createdWorkspace = true;
          }
        }
        return json(200, {paired: true, peer: peerEntry, created_workspace: createdWorkspace, workspace_meta: remoteMeta});
      }
      if (method === "POST" && path === "/api/peers/pair/accept") {
        const peerProject = String(body.project || "orders-service").trim() || "orders-service";
        const peerId = String(body.node_id || "node-remote-peer").trim();
        return json(200, {
          paired: true,
          peer: {id: peerId, url: String(body.url || "https://remote-peer.nerv.internal:18443"), zone: String(body.zone || "secure"), project: peerProject, send_handoffs: true},
          workspace_meta: buildDemoWorkspaceMeta(peerProject)
        });
      }
      if (method === "PUT" && path === "/api/workspaces") {
        const wsId = String(body.workspace_id || body.id || "").trim();
        if (!wsId) return json(400, {error: "workspace_id is required"});
        const wsName = String(body.name || wsId).trim() || wsId;
        const wsDesc = String(body.description || "").trim();
        const entry = {
          workspace_id: wsId,
          name: wsName,
          repositories: Array.isArray(body.repositories) ? body.repositories.map(s => String(s || "").trim()).filter(Boolean) : [],
          seats: Array.isArray(body.seats) ? body.seats.map(s => String(s || "").trim()).filter(Boolean) : [],
          connectors: Array.isArray(body.connectors) ? body.connectors.map(s => String(s || "").trim()).filter(Boolean) : []
        };
        state.settings.workspaces ||= [];
        const idx = state.settings.workspaces.findIndex(w => (w.workspace_id || w.id) === wsId);
        if (idx >= 0) state.settings.workspaces[idx] = entry;
        else state.settings.workspaces.push(entry);
        state.workspaceContexts ||= {};
        state.workspaceContexts[wsId] = {description: wsDesc};
        state.workspaceMetaRevisions ||= {};
        state.workspaceMetaRevisions[wsId] = Number(state.workspaceMetaRevisions[wsId] || 0) + 1;
        broadcast({type: "node.catalog.changed", zone: "secure", data: {workspace_id: wsId, revision: state.workspaceMetaRevisions[wsId]}});
        return json(200, {workspace: entry, revision: state.workspaceMetaRevisions[wsId]});
      }
      const peerPubMatch = /^\/api\/peers\/([^/]+)\/publish$/.exec(path);
      if (method === "PUT" && peerPubMatch) {
        const pid = decodeURIComponent(peerPubMatch[1]);
        state.configuredPeers ||= [];
        const peer = state.configuredPeers.find(p => p.id === pid);
        if (!peer) return json(404, {error: "peer not found"});
        peer.publish ||= [];
        if (body.toggle_seat && typeof body.toggle_seat === "object") {
          const seat = String(body.toggle_seat.seat || "").trim();
          const enabled = Boolean(body.toggle_seat.enabled);
          const roleText = String(body.toggle_seat.role || seat).trim();
          const handoff = body.toggle_seat.handoff !== false;
          if (!seat) return json(400, {error: "seat is required"});
          peer.publish = peer.publish.filter(x => x.seat !== seat);
          if (enabled) peer.publish.push({seat, role: roleText, handoff});
        } else if (Array.isArray(body.publish)) {
          peer.publish = body.publish.map(x => ({
            seat: String(x.seat || "").trim(),
            role: String(x.role || x.seat || "").trim(),
            handoff: x.handoff !== false
          })).filter(x => x.seat);
        }
        return json(200, {ok: true, peer});
      }
      if (method === "PUT" && path === "/api/peers/upgrade/config") {
        const feedUrl = String(body?.release_feed_url || "").trim();
        if (!feedUrl) return json(400, {error: "release_feed_url is required"});
        state.clusterUpgradeFeedUrl = feedUrl;
        return json(200, {saved: true, release_feed_url: feedUrl});
      }
      if (method === "POST" && path === "/api/peers/upgrade/check") {
        const usedUrl = String(body?.feed_url || state.clusterUpgradeFeedUrl || "https://api.github.com/repos/sayaya1090/nerv/releases");
        return json(200, {
          feed_url: usedUrl,
          local_version: {version: "v0.10.65", commit_sha: "demo1065", protocol_version: "1.0", release_channel: "stable", is_dev_build: false},
          latest_verified: "v0.10.66",
          update_available: true,
          releases: [
            {version: "v0.10.66", download_url: usedUrl + "/download/v0.10.66", sha256: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", notes: "Demo verified release", published_at: nowIso()}
          ]
        });
      }
      if (method === "POST" && path === "/api/peers/upgrade/trigger") {
        const ver = String(body?.version || "v0.10.66").trim() || "v0.10.66";
        const uid = "UPG-" + Math.random().toString(16).slice(2, 10).toUpperCase();
        const targets = (state.configuredPeers || []).map(p => p.id);
        const peerStatuses = {};
        targets.forEach(id => { peerStatuses[id] = "pending"; });
        const man = {
          upgrade_id: uid,
          version: ver,
          target_version: ver,
          state: "pending_approval",
          source: "manual",
          sha256: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
          artifact_sha256: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
          target_peers: targets,
          peer_statuses: peerStatuses,
          local_applied: false,
          created_at: nowIso()
        };
        state.clusterUpgrades = [man, ...(state.clusterUpgrades || [])];
        return json(200, {upgrade: man});
      }
      const upgActMatch = /^\/api\/peers\/upgrade\/([^/]+)\/(approve|apply-local|cancel)$/.exec(path);
      if (method === "POST" && upgActMatch) {
        const uid = decodeURIComponent(upgActMatch[1]);
        const act = upgActMatch[2];
        const found = (state.clusterUpgrades || []).find(u => u.upgrade_id === uid);
        if (!found) return json(404, {error: "upgrade not found"});
        if (act === "cancel") {
          found.state = "cancelled";
          return json(200, {cancelled: true, upgrade: found});
        }
        if (act === "apply-local") {
          found.local_applied = true;
          found.local_applied_at = nowIso();
          const targets = Array.isArray(found.target_peers) ? found.target_peers : [];
          const statuses = found.peer_statuses || {};
          if (targets.every(pid => statuses[pid] === "applied")) {
            found.state = "completed";
          }
          return json(200, {applied: true, restart_scheduled: false, upgrade: found});
        }
        found.state = "staged";
        return json(200, {approved: true, upgrade: found});
      }
      const peerDelMatch = /^\/api\/peers\/([^/]+)$/.exec(path);
      if (method === "DELETE" && peerDelMatch) {
        const pid = decodeURIComponent(peerDelMatch[1]);
        state.configuredPeers = (state.configuredPeers || []).filter(p => p.id !== pid);
        state.remoteNodes = (state.remoteNodes || []).filter(n => n.node_id !== pid);
        (state.clusterUpgrades || []).forEach(u => {
          if (Array.isArray(u.target_peers)) {
            u.target_peers = u.target_peers.filter(id => id !== pid);
          }
          if (u.peer_statuses && Object.prototype.hasOwnProperty.call(u.peer_statuses, pid)) {
            delete u.peer_statuses[pid];
          }
          if ((u.state === "staged" || u.state === "rolling_out") && u.local_applied && (!u.target_peers || u.target_peers.length === 0)) {
            u.state = "completed";
          }
        });
        return json(200, {ok: true, deleted: pid});
      }
      if (method === "POST" && path === "/api/scheduler/routines") {
        const seatId = String(body.seat_id || "").trim();
        const title = String(body.title || "").trim();
        const schedule = String(body.schedule || "").trim();
        const prompt = String(body.prompt || "").trim();
        if (!seatId || !title || !schedule || !prompt) {
          return json(400, {error: "seat_id, title, schedule, and prompt are required"});
        }
        const seatObj = state.seats.find(s => s.seat_id === seatId);
        if (!seatObj) return json(400, {error: "seat not found"});
        const rawId = String(body.id || "").trim();
        const slug = rawId || ("rt_" + title.toLowerCase().replace(/[^a-z0-9]+/g, "_").replace(/^_+|_+$/g, "").slice(0, 24) + "_" + Date.now().toString(36).slice(-4));
        const now = new Date().toISOString();
        const enabled = body.enabled === undefined ? true : Boolean(body.enabled);
        const rt = {
          id: slug,
          kind: "companion",
          seat_id: seatId,
          workspace_id: String(body.workspace_id || "orders-service").trim(),
          zone: seatObj.zone || "secure",
          title,
          enabled,
          schedule,
          prompt,
          artifact_uri: String(body.artifact_uri || "").trim(),
          notify_on_change: Boolean(body.notify_on_change),
          max_cost_usd: Number(body.max_cost_usd) > 0 ? Number(body.max_cost_usd) : 2.0,
          max_turns: Number(body.max_turns) > 0 ? Number(body.max_turns) : 12,
          max_consecutive_errors: Number(body.max_consecutive_errors) > 0 ? Number(body.max_consecutive_errors) : 3,
          last_status: enabled ? "idle" : "disabled",
          runs_total: 0,
          updated_at: now
        };
        state.routines ||= [];
        const idx = state.routines.findIndex(r => r.id === rt.id);
        if (idx >= 0) state.routines[idx] = {...state.routines[idx], ...rt};
        else state.routines.push(rt);
        broadcast({type: "delegate.status_changed", zone: rt.zone, data: {routine_id: rt.id}});
        return json(201, {routine: rt, scheduler: schedulerStatusFor("secure")});
      }
      const rtRunMatch = /^\/api\/scheduler\/routines\/([^/]+)\/run$/.exec(path);
      if (method === "POST" && rtRunMatch) {
        const rid = decodeURIComponent(rtRunMatch[1]);
        const rt = (state.routines || []).find(r => r.id === rid);
        if (!rt) return json(404, {error: "routine not found"});
        const now = new Date().toISOString();
        rt.runs_total = (rt.runs_total || 0) + 1;
        rt.last_run_at = now;
        rt.updated_at = now;
        rt.last_status = "ok";
        rt.last_summary = `${rt.title} 즉시 실행 완료 (데모)`;
        if (rt.artifact_uri) {
          rt.last_artifact_uri = rt.artifact_uri;
          rt.last_artifact_version = (rt.last_artifact_version || 0) + 1;
        }
        broadcast({type: "delegate.status_changed", zone: rt.zone || "secure", data: {routine_id: rid}});
        return json(200, {routine: rt, scheduler: schedulerStatusFor("secure")});
      }
      const rtItemMatch = /^\/api\/scheduler\/routines\/([^/]+)$/.exec(path);
      if (method === "PUT" && rtItemMatch) {
        const rid = decodeURIComponent(rtItemMatch[1]);
        const rt = (state.routines || []).find(r => r.id === rid);
        if (!rt) return json(404, {error: "routine not found"});
        const now = new Date().toISOString();
        const onlyToggle = body.enabled !== undefined && !String(body.seat_id || "").trim() && !String(body.title || "").trim() && !String(body.schedule || "").trim() && !String(body.prompt || "").trim();
        if (onlyToggle) {
          rt.enabled = Boolean(body.enabled);
          rt.last_status = rt.enabled ? (rt.runs_total > 0 ? "ok" : "idle") : "disabled";
          rt.updated_at = now;
        } else {
          if (String(body.seat_id || "").trim()) {
            const seatObj = state.seats.find(s => s.seat_id === String(body.seat_id).trim());
            if (!seatObj) return json(400, {error: "seat not found"});
            rt.seat_id = seatObj.seat_id;
            rt.zone = seatObj.zone || rt.zone;
          }
          if (String(body.title || "").trim()) rt.title = String(body.title).trim();
          if (String(body.schedule || "").trim()) rt.schedule = String(body.schedule).trim();
          if (String(body.prompt || "").trim()) rt.prompt = String(body.prompt).trim();
          if (body.artifact_uri !== undefined) rt.artifact_uri = String(body.artifact_uri || "").trim();
          if (body.enabled !== undefined) {
            rt.enabled = Boolean(body.enabled);
            rt.last_status = rt.enabled ? (rt.runs_total > 0 ? "ok" : "idle") : "disabled";
          }
          if (body.notify_on_change !== undefined) rt.notify_on_change = Boolean(body.notify_on_change);
          if (Number(body.max_cost_usd) > 0) rt.max_cost_usd = Number(body.max_cost_usd);
          if (Number(body.max_turns) > 0) rt.max_turns = Number(body.max_turns);
          rt.updated_at = now;
        }
        broadcast({type: "delegate.status_changed", zone: rt.zone || "secure", data: {routine_id: rid}});
        return json(200, {routine: rt, scheduler: schedulerStatusFor("secure")});
      }
      if (method === "DELETE" && rtItemMatch) {
        const rid = decodeURIComponent(rtItemMatch[1]);
        const idx = (state.routines || []).findIndex(r => r.id === rid);
        if (idx < 0) return json(404, {error: "routine not found"});
        const removed = state.routines.splice(idx, 1)[0];
        broadcast({type: "delegate.status_changed", zone: removed.zone || "secure", data: {routine_id: rid, deleted: true}});
        return json(200, {deleted: true, id: rid, scheduler: schedulerStatusFor("secure")});
      }
      if (method === "POST" && path === "/api/scheduler/run") return runDemoScheduler(body);
      if (method === "POST" && path === "/api/settings") return saveDemoSettings(body);
      if (method === "POST" && path === "/api/decisions/ask") return askDecision(body);
      if (method === "POST" && path === "/api/decisions/evidence") return inspectEvidence(body);
      if (method === "POST" && path === "/api/decisions/resolve") {
        if (!String(body.snapshot_token || "").trim()) return json(400, {error: "snapshot_token is required to prevent TOCTOU queue shifts"});
        return resolveDecision(body);
      }
      return json(404, {error: "unknown API endpoint"});
    }
    if (path === "/api/secure/hub") {
      if (role !== "manager") return json(403, {error: "secure hub requires secure manager privilege"});
      const secCases = state.cases.filter(c => c.zone === "secure" && c.state !== "closed").map(c => c.case_id);
      return json(200, {zone: "secure", deployment_tier: state.settings.deployment_tier, cases: secCases, artifacts: state.artifacts});
    }
    if (path === "/api/open/hub") {
      const openArts = byZone(state.artifacts, "open", "origin_zone").map(({declassified_from_uri, ...rest}) => rest);
      return json(200, {zone: "open", artifacts: openArts});
    }
    if (path === "/api/doctor") {
      if (role !== "manager") return json(403, {error: "doctor diagnostics require secure manager privilege"});
      return json(200, doctorReport());
    }
    if (path === "/api/peers") {
      if (role !== "manager") return json(403, {error: "peer catalog requires secure manager privilege"});
      const wsIds = (state.settings?.workspaces || []).map(w => w.id || w.workspace_id).filter(Boolean);
      const seatIds = (state.seats || []).map(s => s.seat_id).filter(Boolean);
      const now = nowIso();
      const enriched = (state.configuredPeers || []).map((p, idx) => ({
        ...p,
        status: p.status || "online",
        latency_ms: p.latency_ms ?? (14 + idx * 7),
        checked_at: now,
        version: p.version || "v0.10.65",
        commit_sha: p.commit_sha || "demo1065",
        protocol_version: p.protocol_version || "1.0",
        release_channel: p.release_channel || "stable",
        is_dev_build: Boolean(p.is_dev_build),
        version_relation: p.version_relation || "same"
      }));
      return json(200, {
        enabled: true,
        local_node: "node-seoul-hq",
        local_cert_sha256: "7f4e9a2c1b8d6034e5a19f02c8b7d4e61234567890abcdef1234567890abcdef",
        local_version: {version: "v0.10.65", commit_sha: "demo1065", protocol_version: "1.0", release_channel: "stable", is_dev_build: false},
        workspaces: wsIds.length ? wsIds : ["orders-service", "billing-platform"],
        seats: seatIds,
        peers: enriched
      });
    }
    if (path === "/api/peers/upgrade") {
      if (role !== "manager") return json(403, {error: "cluster upgrade requires secure manager privilege"});
      const now = nowIso();
      const livePeers = (state.configuredPeers || []).map((p, idx) => ({
        peer_id: p.id,
        url: p.url || "",
        zone: p.zone || "secure",
        project: p.project || "",
        status: p.status || "online",
        latency_ms: p.latency_ms ?? (14 + idx * 7),
        checked_at: now,
        version: p.version || "v0.10.65",
        commit_sha: p.commit_sha || "demo1065",
        protocol_version: p.protocol_version || "1.0",
        release_channel: p.release_channel || "stable",
        is_dev_build: Boolean(p.is_dev_build),
        version_relation: p.version_relation || "same"
      }));
      return json(200, {
        local_version: {version: "v0.10.65", commit_sha: "demo1065", protocol_version: "1.0", release_channel: "stable", is_dev_build: false},
        release_feed_url: state.clusterUpgradeFeedUrl || "https://api.github.com/repos/sayaya1090/nerv/releases",
        peers: livePeers,
        upgrades: state.clusterUpgrades || []
      });
    }
    function buildDemoSeatMetaList(seat) {
      const sid = seat.seat_id;
      const inqList = state.seatInquiries[sid] || [];
      const outList = Object.values(state.caseOutputs || {}).flat().filter(o => o.seat_id === sid);
      const map = new Map();
      map.set("default", {session_id: "default", title: "기본 세션 (default)", preview: "", updated_at: "", source: "nerv"});
      if (seat.zone === "secure") {
        map.set("resume-cli-01", {
          session_id: "resume-cli-01",
          title: "기존 CLI 세션에서 나눴던 아키텍처 점검 질문",
          preview: "기존 CLI 세션에서 나눴던 아키텍처 점검 질문 기존 CLI 세션에서 기록된 /resume 답변 본문입니다.",
          updated_at: "2026-11-28T01:00:00Z",
          source: "harness"
        });
      }
      for (const inq of inqList) {
        const sess = (inq.session_id || "default").trim();
        const cur = map.get(sess) || {session_id: sess, title: "", preview: "", updated_at: "", source: "nerv"};
        if ((!cur.title || sess === "default") && inq.question) {
          cur.title = sess === "default" ? ("기본 세션 (default) - " + inq.question.slice(0, 48)) : inq.question.slice(0, 64);
        }
        cur.preview = `${inq.question || ""} ${inq.answer || ""}`.trim().slice(0, 180);
        if ((inq.asked_at || "") >= (cur.updated_at || "")) cur.updated_at = inq.asked_at || new Date().toISOString();
        map.set(sess, cur);
      }
      for (const ro of outList) {
        const sess = (ro.session_id || "").trim();
        if (!sess) continue;
        const cur = map.get(sess) || {session_id: sess, title: "", preview: "", updated_at: "", source: "nerv"};
        if (!cur.title && ro.request_summary) cur.title = ro.request_summary.slice(0, 64);
        cur.preview = `${ro.request_summary || ""} ${ro.excerpt || ""}`.trim().slice(0, 180);
        if ((ro.created_at || "") >= (cur.updated_at || "")) cur.updated_at = ro.created_at || new Date().toISOString();
        map.set(sess, cur);
      }
      return Array.from(map.values());
    }
    function buildDemoPreferredMap(metaMap) {
      const out = {};
      for (const [sid, list] of Object.entries(metaMap)) {
        let best = "default", bestTs = "";
        for (const it of list) {
          if (it.updated_at && it.updated_at > bestTs) {
            bestTs = it.updated_at;
            best = it.session_id;
          }
        }
        out[sid] = best;
      }
      return out;
    }
    const sessSearchMatch = /^\/api\/seats\/([^/]+)\/sessions$/.exec(path);
    if (sessSearchMatch) {
      const zrSearch = zoneFor(role, params);
      if (zrSearch.error) return json(zrSearch.status, {error: zrSearch.error});
      const sid = decodeURIComponent(sessSearchMatch[1]);
      const seatObj = byZone(state.seats, zrSearch.zone).find(s => s.seat_id === sid);
      if (!seatObj) return json(404, {error: "seat not provisioned"});
      const q = String(params.get("q") || "").trim().toLowerCase();
      const tokens = q ? q.split(/\s+/) : [];
      const allMeta = buildDemoSeatMetaList(seatObj);
      const matched = [];
      for (const item of allMeta) {
        if (!tokens.length) {
          matched.push(item);
          continue;
        }
        const turns = [
          ...(item.session_id === "resume-cli-01" ? ["기존 CLI 세션에서 나눴던 아키텍처 점검 질문", "기존 CLI 세션에서 기록된 /resume 답변 본문입니다."] : []),
          ...((state.seatInquiries[sid] || []).filter(x => (x.session_id || "default") === item.session_id).flatMap(x => [x.question || "", x.answer || ""])),
          ...(Object.values(state.caseOutputs || {}).flat().filter(o => o.seat_id === sid && o.session_id === item.session_id).flatMap(o => [o.request_summary || "", o.excerpt || ""]))
        ];
        const blob = `${item.session_id} ${item.title || ""} ${item.preview || ""} ${turns.join(" ")}`.toLowerCase();
        if (tokens.every(t => blob.includes(t))) {
          const hitTurn = turns.find(t => t.toLowerCase().includes(tokens[0])) || item.preview || item.title || "";
          matched.push({...item, match_snippet: hitTurn.slice(0, 96)});
        }
      }
      return json(200, {seat_id: sid, query: q, sessions: matched});
    }
    const sessTransMatch = /^\/api\/seats\/([^/]+)\/sessions\/([^/]+)$/.exec(path);
    if (sessTransMatch) {
      if (role !== "manager") return json(403, {error: "forbidden"});
      const sid = decodeURIComponent(sessTransMatch[1]), sess = decodeURIComponent(sessTransMatch[2]);
      const prefix = sess === "resume-cli-01" ? [{
        inquiry_id: "resume_1",
        seat_id: sid,
        session_id: sess,
        question: "기존 CLI 세션에서 나눴던 아키텍처 점검 질문",
        answer: "기존 CLI 세션에서 기록된 /resume 답변 본문입니다.",
        delegate: "opencode"
      }] : [];
      const turns = [...prefix, ...(state.seatInquiries[sid] || []).filter(x => (x.session_id || "default") === sess)];
      return json(200, {seat_id: sid, session_id: sess, turns});
    }
    const zr = zoneFor(role, params);
    if (zr.error) return json(zr.status, {error: zr.error});
    const z = zr.zone;
    const detail = method === "GET" && path !== "/api/releases/ci" && path.match(/^\/api\/(cases|seats|releases)\/([^/]+)$/);
    const selectedID = detail ? decodeURIComponent(detail[2]) : "";
    switch (detail ? "/api/" + detail[1] : path) {
      case "/api/menus": return json(200, menus(role, z));
      case "/api/settings/oidc": return role === "manager" ? json(200,{issuer:state.usersIssuer,client_id:"demo",environment_managed:true}) : json(403,{error:"administrator required"});
      case "/api/users": {
        if (role !== "manager") return json(403, {error: "manager privilege required"});
        return json(200, {
          issuer: state.usersIssuer,
          users: state.users,
          workspaces: state.settings.workspaces || [],
          workspace_contexts: state.workspaceContexts || {},
          workspace_peer_counts: workspacePeerCounts(),
          workspace_meta_revisions: state.workspaceMetaRevisions || {},
          repositories: (state.settings.repos || []).map(r => r.id),
          connectors: (state.settings.integrations || []).map(i => i.name)
        });
      }
      case "/api/workspace/config": {
        if (role !== "manager") return json(403, {error: "workspace admin privilege required"});
        return json(200, {
          workspaces: state.settings.workspaces || [],
          workspace_contexts: state.workspaceContexts || {},
          workspace_peer_counts: workspacePeerCounts(),
          workspace_meta_revisions: state.workspaceMetaRevisions || {},
          repositories: (state.settings.repos || []).map(r => r.id),
          connectors: (state.settings.integrations || []).map(i => i.name),
          seats: state.seats || []
        });
      }
      case "/api/routines/runs":
        return json(200, {zone:z, runs:[], total:0, routines:byZone(state.routines || [], z)});
      case "/api/scheduler/routines": {
        const seatFilter = String(params.get("seat_id") || "").trim();
        const st = schedulerStatusFor(z, seatFilter);
        return json(200, {
          zone: z,
          scheduler: st,
          routines: st.routines
        });
      }
      case "/api/cluster": {
        const localSeats = byZone(state.seats, z).map(s => ({
          id: s.seat_id,
          role: s.role_title || s.template || "",
          environment: s.repo_id || s.zone,
          busy: s.seat_id === "orders-api"
        }));
        return json(200, {
          local: {
            node_id: "node-seoul-hq",
            project: "orders-service",
            zone: z,
            online: true,
            seats: localSeats
          },
          peers: remoteNodesFor(z)
        });
      }
      case "/api/remote-handoffs": {
        if (role !== "manager") return json(403, {error: "manager privilege required"});
        const jobs = pendingRemoteHandoffs(z);
        if (params.get("count") === "1") return json(200, {count: jobs.length});
        return json(200, {zone: z, requests: jobs});
      }
      case "/api/inbox": {
        if (role !== "manager") return json(403, {error: "manager decision inbox requires secure manager privilege"});
        if (z !== "secure") return json(403, {error: "manager decision inbox requires secure zone"});
        const items = pending();
        const assignees = {}, inquiries = {}, case_links = {}, doc_refs = {}, ci_reports = {}, gitops_reports = {};
        for (const it of items) {
          assignees[it.decision_id] = assigneesForDecision(it);
          if (state.inquiries[it.decision_id]) inquiries[it.decision_id] = state.inquiries[it.decision_id];
          const refs = (state.docRefs || []).filter(r => r.case_id === it.case_id && (!r.decision_id || r.decision_id === it.decision_id));
          if (refs.length > 0) doc_refs[it.decision_id] = refs;
          if (!case_links[it.case_id]) {
            const lks = linksForCase(it.case_id, "secure");
            if (lks.length > 0) case_links[it.case_id] = lks;
          }
          if (it.kind === "deploy_approve" && it.ref_id) {
            const relRow = state.releases.find(r => r.release.release_id === it.ref_id);
            if (relRow?.ci_report) ci_reports[it.decision_id] = relRow.ci_report;
            if (relRow?.gitops_report) gitops_reports[it.decision_id] = relRow.gitops_report;
          }
        }
        const secSeats = byZone(state.seats, "secure");
        const seat_session_meta = Object.fromEntries(secSeats.map(s => [s.seat_id, buildDemoSeatMetaList(s)]));
        const seat_sessions = Object.fromEntries(secSeats.map(s => [s.seat_id, seat_session_meta[s.seat_id].map(m => m.session_id)]));
        const preferred_sessions = buildDemoPreferredMap(seat_session_meta);
        const case_sessions = Object.fromEntries(state.cases.filter(c => c.assigned_session).map(c => [c.case_id, c.assigned_session]));
        const case_seats = Object.fromEntries(state.cases.filter(c => c.assigned_seat).map(c => [c.case_id, c.assigned_seat]));
        const seat_runtime_states = Object.fromEntries(secSeats.map((s, idx) => {
          const st = idx === 0 ? "working" : (idx === 1 ? "idle" : "stopped");
          return [s.seat_id, {state: st, alive: st !== "stopped", active_runs: st === "working" ? 1 : 0}];
        }));
        return json(200, {
          remote_requests: pendingRemoteHandoffs(z), snapshot_token: snapshot(items), items, assignees, inquiries,
          active_releases: activeReleasesFor(z), workspace_projects: state.workspaceProjects || [],
          seat_sessions, seat_session_meta, preferred_sessions, seat_runtime_states, case_seats, case_sessions, case_links, doc_refs, ci_reports, gitops_reports
        });
      }
      case "/api/cases": {
        const vaults = state.settings.vaults.filter(v => z === "secure" || v.zone === "open").map(v => ({name: v.name, zone: v.zone}));
        const connectors = state.settings.integrations.filter(i => z === "secure" || i.zone === "open").map(i => ({name: i.name, provider: i.provider, zone: i.zone}));
        const cList = casesFor(z).filter(c => selectedID ? c.case_id === selectedID : !c.archived || params.get("include_archived") === "1");
        const cIdSet = new Set(cList.map(c => c.case_id));
        const issList = byZone(state.issues, z).map(i => ({
          ...i,
          active_case_id: z === "secure" || cIdSet.has(i.active_case_id) ? i.active_case_id : "",
          external_links: linksForIssue(i)
        }));
        return json(200, {
          zone: z,
          deployment_tier: state.settings.deployment_tier,
          investigate_enabled: z === "secure",
          execution_enabled: z === "secure",
          cases: cList,
          issues: issList,
          active_releases: activeReleasesFor(z),
          workspace_projects: z === "secure" ? (state.workspaceProjects || []) : [],
          squad_matrix: squadMatrixFor(z),
          seats: z === "secure" ? state.seats : [],
          ...(() => {
            const zsSeats = byZone(state.seats, z);
            const seat_session_meta = Object.fromEntries(zsSeats.map(s => [s.seat_id, buildDemoSeatMetaList(s)]));
            const seat_sessions = Object.fromEntries(zsSeats.map(s => [s.seat_id, seat_session_meta[s.seat_id].map(m => m.session_id)]));
            const preferred_sessions = buildDemoPreferredMap(seat_session_meta);
            const seat_runtime_states = Object.fromEntries(zsSeats.map((s, idx) => {
              const st = idx === 0 ? "working" : (idx === 1 ? "idle" : "stopped");
              return [s.seat_id, {state: st, alive: st !== "stopped", active_runs: st === "working" ? 1 : 0}];
            }));
            return {seat_sessions, seat_session_meta, preferred_sessions, seat_runtime_states};
          })(),
          vaults,
          connectors
        });
      }
      case "/api/seats": {
        const visibleSeats = byZone(state.seats, z).filter(s => !selectedID || s.seat_id === selectedID);
        const dossiers = {}, inquiries = {};
        for (const s of visibleSeats) {
          if (state.dossiers[s.seat_id]) dossiers[s.seat_id] = state.dossiers[s.seat_id];
          if (state.seatInquiries[s.seat_id]) inquiries[s.seat_id] = state.seatInquiries[s.seat_id];
        }
        return json(200, {
          zone: z,
          active_runs: activeRunsFor(z),
          local_node: "node-seoul-hq", remote_nodes: remoteNodesFor(z),
          configured_peers: role === "manager" ? (state.configuredPeers || []) : [],
          deployment_tier: state.settings.deployment_tier,
          endpoints: (state.settings.endpoints || []).map(e => e.name),
          endpoint_profiles: (state.settings.endpoints || [])
            .filter(e => z === "secure" || e.zone === "open")
            .map(e => ({
              name: e.name,
              zone: e.zone,
              harnesses: Array.isArray(e.harnesses) && e.harnesses.length > 0 ? e.harnesses : ["codex", "opencode", "claude"],
              fallback_model: e.fallback_model || "",
              supports_vision: true,
              supports_image_gen: false
            })),
          repos: z === "secure" ? ["orders-service", "payments-service"] : [],
          seat_runtime_states: Object.fromEntries(visibleSeats.map((s, idx) => {
            const st = idx === 0 ? "working" : (idx === 1 ? "idle" : "stopped");
            return [s.seat_id, {state: st, alive: st !== "stopped", active_runs: st === "working" ? 1 : 0}];
          })),
          team_roles: (state.teamRoles && state.teamRoles[z]) || {revision: 0, text: ""},
          judges: (state.judges || []).filter(j => z === "secure" || j.zone === z),
          templates: [
            {id: "code-readwrite", title_en: "Internal Workspace (Read & Write)", title_ko: "내부 수정 (읽기 및 쓰기)", summary_ko: "보안 구역 격리 워크트리에서 코드 탐색, 수정, 검증 러너 및 외부 자료 조회 가능 (호스트 비밀키 격리)", summary_en: "Reads and modifies code inside an isolated secure worktree (host credentials isolated)", default_zone: "secure", allowed_zones: ["secure"], modality: "text", required_capabilities: ["repo_read", "cell_write"], optional_capabilities: ["vision_input", "image_gen"], default_namespace: "services/**"},
            {id: "code-readonly", title_en: "Internal Read-Only (Inspect & Verify)", title_ko: "내부 읽기 전용 (분석 및 검증)", summary_ko: "보안 구역 저장소를 읽기 전용으로 조사 및 검증하며 파일 쓰기 권한 차단", summary_en: "Strictly read-only repository inspection and verification", default_zone: "secure", allowed_zones: ["secure"], modality: "text", required_capabilities: ["repo_read"], optional_capabilities: ["vision_input"], default_namespace: "reviews/**"},
            {id: "external-research", title_en: "External Work (Open Zone Only)", title_ko: "외부 작업 (개방 구역 전용)", summary_ko: "외부 허용 도메인 탐색, 시각/시장 분석, 대외 소통 초안 작성 (내부 저장소 마운트 차단)", summary_en: "Open-zone external endpoint for web research, visual analysis, and public comms (internal repos blocked)", default_zone: "open", allowed_zones: ["open"], modality: "text", required_capabilities: ["web_egress"], optional_capabilities: ["vision_input", "external_publish", "image_gen"], default_namespace: "research/**"}
          ],
          native_routes: z === "secure" ? [
            {template: "code-readwrite", delegate: "magi", zone: "secure", endpoint: "", model: "", capabilities: ["repo_read", "cell_write"]},
            {template: "code-readwrite", delegate: "codex", zone: "secure", endpoint: "", model: "", capabilities: ["repo_read", "cell_write", "vision_input"]},
            {template: "code-readwrite", delegate: "opencode", zone: "secure", endpoint: "", model: "", capabilities: ["repo_read", "cell_write", "vision_input"]},
            {template: "code-readwrite", delegate: "claude", zone: "secure", endpoint: "", model: "", capabilities: ["repo_read", "cell_write"]},
            {template: "code-readwrite", delegate: "agy", zone: "secure", endpoint: "", model: "", capabilities: ["repo_read", "cell_write"]},
            {template: "code-readonly", delegate: "magi", zone: "secure", endpoint: "", model: "", capabilities: ["repo_read"]},
            {template: "code-readonly", delegate: "codex", zone: "secure", endpoint: "", model: "", capabilities: ["repo_read", "vision_input"]},
            {template: "code-readonly", delegate: "opencode", zone: "secure", endpoint: "", model: "", capabilities: ["repo_read", "vision_input"]},
            {template: "code-readonly", delegate: "claude", zone: "secure", endpoint: "", model: "", capabilities: ["repo_read"]},
            {template: "code-readonly", delegate: "agy", zone: "secure", endpoint: "", model: "", capabilities: ["repo_read"]},
            {template: "external-research", delegate: "codex", zone: "open", endpoint: "", model: "", capabilities: ["web_egress", "vision_input", "external_publish"]},
            {template: "external-research", delegate: "opencode", zone: "open", endpoint: "", model: "", capabilities: ["web_egress", "vision_input", "external_publish"]},
            {template: "external-research", delegate: "agy", zone: "open", endpoint: "", model: "", capabilities: ["web_egress", "external_publish"]}
          ] : [
            {template: "external-research", delegate: "codex", zone: "open", endpoint: "", model: "", capabilities: ["web_egress", "vision_input", "external_publish"]},
            {template: "external-research", delegate: "opencode", zone: "open", endpoint: "", model: "", capabilities: ["web_egress", "vision_input", "external_publish"]},
            {template: "external-research", delegate: "agy", zone: "open", endpoint: "", model: "", capabilities: ["web_egress", "external_publish"]}
          ],
          runtime_providers: {
            magi: [
              {id: "claudecode", label: "claudecode (Claude Code)", prefix_model: true, models: ["opus", "sonnet", "haiku"]},
              {id: "codex", label: "codex (OpenAI Codex)", prefix_model: true, models: ["codex-default", "gpt-5.4", "o3"]},
              {id: "antigravity", label: "antigravity (Antigravity)", prefix_model: true, models: ["Gemini 3.1 Pro (High)", "Gemini 3.1 Flash (Medium)"]},
              {id: "default", label: "default (http://localhost:11434/v1)", prefix_model: true, models: ["qwen3-coder:30b", "gpt-oss:20b"]}
            ],
            claude: [
              {id: "claude", label: "Claude Code", prefix_model: false, models: ["opus", "sonnet", "haiku"]}
            ],
            codex: [
              {id: "codex", label: "OpenAI Codex", prefix_model: false, models: ["gpt-5.4", "o3", "o4-mini"]}
            ],
            agy: [
              {id: "agy", label: "Antigravity", prefix_model: false, models: ["Gemini 3.1 Pro (High)", "Gemini 3.1 Flash (Medium)"]}
            ],
            opencode: [
              {id: "anthropic", label: "anthropic", prefix_model: true, models: ["claude-opus-4-6", "claude-sonnet-4-6"]},
              {id: "ollama", label: "ollama", prefix_model: true, models: ["qwen3-coder:30b", "gpt-oss:20b"]}
            ]
          },
          template_routes: z === "secure" ? [
            {template: "code-readwrite", delegate: "codex", zone: "secure", endpoint: "corp-gateway", model: "gpt-5-codex", capabilities: ["repo_read", "cell_write", "vision_input"]},
            {template: "code-readwrite", delegate: "opencode", zone: "secure", endpoint: "corp-gateway", model: "gpt-5-codex", capabilities: ["repo_read", "cell_write", "vision_input"]},
            {template: "code-readwrite", delegate: "claude", zone: "secure", endpoint: "corp-gateway", model: "gpt-5-codex", capabilities: ["repo_read", "cell_write"]},
            {template: "code-readwrite", delegate: "codex", zone: "secure", endpoint: "corp-gateway", model: "qwen3-coder:30b", capabilities: ["repo_read", "cell_write"]},
            {template: "code-readwrite", delegate: "magi", zone: "secure", endpoint: "local-ollama", model: "local-qwen", capabilities: ["repo_read", "cell_write"]},
            {template: "code-readonly", delegate: "claude", zone: "secure", endpoint: "vpc-bedrock", model: "claude-private", capabilities: ["repo_read"]},
            {template: "external-research", delegate: "codex", zone: "open", endpoint: "public-gemini", model: "gemini-public", capabilities: ["web_egress", "vision_input"]},
            {template: "external-research", delegate: "agy", zone: "open", endpoint: "public-gemini", model: "gemini-public", capabilities: ["web_egress"]}
          ] : [
            {template: "external-research", delegate: "codex", zone: "open", endpoint: "public-gemini", model: "gemini-public", capabilities: ["web_egress", "vision_input"]},
            {template: "external-research", delegate: "agy", zone: "open", endpoint: "public-gemini", model: "gemini-public", capabilities: ["web_egress"]}
          ],
          seats: visibleSeats,
          routines: byZone(state.routines || [], z),
          ...(() => {
            const seat_session_meta = Object.fromEntries(visibleSeats.map(s => [s.seat_id, buildDemoSeatMetaList(s)]));
            const seat_sessions = Object.fromEntries(visibleSeats.map(s => [s.seat_id, seat_session_meta[s.seat_id].map(m => m.session_id)]));
            const preferred_sessions = buildDemoPreferredMap(seat_session_meta);
            return {seat_sessions, seat_session_meta, preferred_sessions};
          })(),
          dossiers,
          inquiries
        });
      }
      case "/api/releases": {
        const cList = visibleCases(z).map(c => ({
          case_id: c.case_id, goal: c.goal, state: c.state, zone: c.zone,
          repo_id: c.repo_id || "orders-service",
          archived: Boolean(c.archived),
          gates_passed: c.gates_passed, gates_total: c.gates_total,
          external_links: linksForCase(c.case_id, z)
        }));
        const cIds = new Set(cList.map(c => c.case_id));
        const rawRels = state.releases.filter(r => (!selectedID || r.release.release_id === selectedID) && (z === "secure" || r.release.zone === "open"));
        const rIds = new Set(rawRels.map(r => r.release.release_id));
        const iss = byZone(state.issues, z).map(i => ({
          ...i,
          active_case_id: z === "secure" || cIds.has(i.active_case_id) ? i.active_case_id : "",
          target_release_id: z === "secure" || rIds.has(i.target_release_id) ? i.target_release_id : "",
          external_links: linksForIssue(i)
        }));
        const issById = Object.fromEntries(iss.map(i => [i.issue_id, i]));
        const rels = rawRels.map(r => {
          const seen = new Set(), external_links = [];
          for (const iid of (r.release.included_issues || [])) {
            for (const lk of (issById[iid]?.external_links || [])) {
              if (!seen.has(lk.ref)) { seen.add(lk.ref); external_links.push(lk); }
            }
          }
          for (const cid of (r.release.included_cases || [])) {
            for (const lk of linksForCase(cid, z)) {
              if (!seen.has(lk.ref)) { seen.add(lk.ref); external_links.push(lk); }
            }
          }
          if (r.gitops_report?.app_url) {
            const ref = "argocd:" + r.gitops_report.application;
            if (!seen.has(ref)) {
              seen.add(ref);
              external_links.push({provider: "argocd", kind: "gitops", ref, label: `Argo CD ${r.gitops_report.application} (${r.gitops_report.sync_status}/${r.gitops_report.health_status})`, url: r.gitops_report.app_url});
            }
          }
          const published_docs = (state.publishedDocs || []).filter(p => p.entity_kind === "release" && p.entity_id === r.release.release_id && (z === "secure" || p.zone === "open"));
          for (const pd of published_docs) {
            if (pd.url) {
              const ref = `${pd.provider}:relnote:${r.release.release_id}:${pd.doc_id || pd.version}`;
              if (!seen.has(ref)) {
                seen.add(ref);
                external_links.push({provider: pd.provider, kind: "doc", ref, label: `Confluence 릴리즈 노트 #${pd.doc_id || "1"}`, url: pd.url});
              }
            }
          }
          const approved_waive_decisions = {};
          if (z === "secure") {
            for (const d of state.decisions) {
              if (d.kind === "milestone_waive" && d.resolved && d.selected_option === "approve_waive" && String(d.ref_id || "").startsWith(r.release.release_id + ":")) {
                approved_waive_decisions[d.ref_id.slice(r.release.release_id.length + 1)] = d.decision_id;
              }
            }
          }
          return {
            ...r,
            archived: Boolean(r.archived),
            archived_at: r.archived_at || "",
            can_archive: r.release.state === "released" || r.release.state === "rolled_back",
            published_docs,
            approved_waive_decisions,
            can_export_vault: z === "secure" && state.settings.vaults.length > 0,
            can_publish_wiki: z === "secure" && state.settings.integrations.some(i => i.provider === "confluence"),
            external_links
          };
        });
        const issIds = new Set(iss.map(i => i.issue_id));
        const fbs = byZone(state.feedbacks, z, "origin_zone").map(f => ({
          ...f,
          linked_issue_id: z === "secure" || issIds.has(f.linked_issue_id) ? f.linked_issue_id : ""
        }));
        const connectors = state.settings.integrations.filter(i => z === "secure" || i.zone === "open").map(i => ({name: i.name, provider: i.provider, zone: i.zone}));
        const has_connector_ci = connectors.some(c => c.provider === "github");
        const release_planners = {};
        if (z === "secure") {
          for (const seat of state.seats.filter(s => s.zone === "secure" && s.repo_id).sort((a, b) => a.seat_id.localeCompare(b.seat_id))) {
            release_planners[seat.repo_id] ??= seat.seat_id;
          }
        }
        const repo_heads = {
          "orders-service": {
            head_sha: "7f4e2a9c18b304d5e6f7a8b9c0d1e2f3a4b5c6d7",
            default_branch: "main",
            connector: "github-orders",
            gitops_connector: "argocd-prod",
            gitops_app: "orders-service-prod",
            canary_connector: "prom-canary",
            planner_seat: "orders-api",
            workflows: ["ci.yml", "e2e.yml"],
            suggested_milestones: [
              {milestone_id: "ci", title: "CI 빌드 및 단위 테스트", mode: "ci_auto", workflow: "ci.yml"},
              {milestone_id: "e2e", title: "E2E 통합 테스트", mode: "ci_auto", workflow: "e2e.yml"}
            ],
            commits: [
              {sha: "7f4e2a9c18b304d5e6f7a8b9c0d1e2f3a4b5c6d7", short_sha: "7f4e2a9", subject: "feat(billing): team plan tier API"},
              {sha: "3a91c0de48f2b19a77e1c2d3e4f5061728394a5b", short_sha: "3a91c0d", subject: "perf(orders): batch query p99 fix"}
            ]
          },
          "payments-service": {
            head_sha: "9c8d7e6f5a4b3c2d1e0f9a8b7c6d5e4f3a2b1c0d",
            default_branch: "main",
            connector: "github-orders",
            gitops_connector: "argocd-prod",
            gitops_app: "payments-service-prod",
            canary_connector: "prom-canary",
            planner_seat: "payments-api",
            workflows: ["ci.yml", "release-e2e.yml"],
            suggested_milestones: [
              {milestone_id: "ci", title: "CI 빌드 및 단위 테스트", mode: "ci_auto", workflow: "ci.yml"},
              {milestone_id: "release-e2e", title: "E2E 통합 테스트", mode: "ci_auto", workflow: "release-e2e.yml"}
            ],
            commits: [
              {sha: "9c8d7e6f5a4b3c2d1e0f9a8b7c6d5e4f3a2b1c0d", short_sha: "9c8d7e6", subject: "fix(payments): idempotency key check"}
            ]
          }
        };
        const seat_ids = state.seats.filter(s => z === "secure" || s.zone === "open").map(s => s.seat_id).sort();
        const projects = byZone(state.projects || [], z);
        return json(200, {
          zone: z, releases: rels, issues: iss, feedbacks: fbs, cases: cList, connectors, has_connector_ci, release_planners,
          projects, seat_ids, repo_heads, next_release_id: "REL-2026.12.15", next_version: "v2.5.0", today: "2026-12-03"
        });
      }
      case "/api/projects": {
        return json(200, {zone: z, projects: byZone(state.projects || [], z)});
      }
      case "/api/releases/ci": {
        const ghConns = state.settings.integrations.filter(i => i.provider === "github" && (z === "secure" || i.zone === "open"));
        const connector_ci = ghConns.map(c => {
          const matchRel = state.releases.find(r => r.ci_report?.connector === c.name);
          if (matchRel?.ci_report) return matchRel.ci_report;
          return {
            connector: c.name, provider: "github", repo: c.repo || "acme/orders-service",
            candidate_sha: "7f4e2a9c18b304d5e6f7a8b9c0d1e2f3a4b5c6d7",
            required_workflows: c.required_workflows || ["ci.yml"],
            overall_status: "passed",
            checks: (c.required_workflows || ["ci.yml"]).map(w => ({
              provider: "github", repo: c.repo || "acme/orders-service", workflow: w,
              commit_sha: "7f4e2a9c18b304d5e6f7a8b9c0d1e2f3a4b5c6d7", status: "passed",
              completed_at: "2026-11-28T16:40:12Z", run_url: `https://github.com/${c.repo || "acme/orders-service"}/actions`
            }))
          };
        });
        return json(200, {zone: z, connector_ci});
      }
      case "/api/agents": {
        const canOperateAgents = role === "manager" && z === "secure";
        const scopedAgents = byZone(state.agents, z).map(a => {
          if (!a.provider_quota) return a;
          return {
            ...a,
            provider_quota: {
              ...a.provider_quota,
              can_refresh: Boolean(a.provider_quota.can_refresh && canOperateAgents && a.zone === "secure")
            }
          };
        });
        return json(200, {
          zone: z,
          workspace_id: params.get("workspace_id") || "nerv",
          node_admin: role === "manager",
          can_operate_workspace_agents: canOperateAgents,
          agents: scopedAgents,
          seats: byZone(state.seats, z),
          active_runs: activeRunsFor(z),
          recent_outputs: latestOutputsByDelegate(z),
          companion_workloads: companionWorkloadsFor(z),
          squad_matrix: squadMatrixFor(z),
          scheduler: schedulerStatusFor(z)
        });
      }
      case "/api/telemetry/usage": return json(200, usageFor(z));
      case "/api/capabilities":
      case "/api/setup/capabilities": {
        const modeVal = params.get("mode") || (path.startsWith("/api/setup/") ? "initial" : "workspace");
        state.capState = state.capState || {
          revision: "demo-cap-v1",
          enabled: { repo: true, seats: true, connector: true, stages: true },
          providers: { "pr.provider": "github-orders", "ci.provider": "github-orders" },
        };
        const en = state.capState.enabled;
        return json(200, {
          contract_version: 1,
          revision: state.capState.revision,
          mode: modeVal,
          zone: z,
          workspace_id: params.get("workspace_id") || "nerv",
          granted_permissions: ["repository.read", "pull_request.write"],
          features: [
            {
              id: "repo", version: "1.0.0", modes: ["initial", "workspace", "join_cluster"], order: 10,
              configurable: true, ui_extension_ids: [], permissions: ["repository.read"],
              provides: [{capability: "repository.git", version: "1.0.0"}], requires: [], optional: [], conflicts: [],
              desired_state: en.repo ? "enabled" : "disabled",
              effective_state: en.repo ? "enabled" : "disabled", reasons: [], later_path: "/settings",
            },
            {
              id: "seats", version: "1.0.0", modes: ["initial", "workspace", "join_cluster"], order: 20,
              configurable: true, ui_extension_ids: ["seats"], permissions: [],
              provides: [{capability: "companion.manage", version: "1.0.0"}], requires: [], optional: [], conflicts: [],
              desired_state: en.seats ? "enabled" : "disabled",
              effective_state: en.seats ? "enabled" : "disabled", reasons: [], later_path: "/companions",
            },
            {
              id: "connector", version: "1.0.0", modes: ["initial", "workspace"], order: 30,
              configurable: true, ui_extension_ids: [], permissions: ["pull_request.write"],
              provides: [{capability: "pr.provider", version: "1.0.0"}, {capability: "ci.provider", version: "1.0.0"}],
              requires: [], optional: [], conflicts: [],
              providers: [
                {id: "github-orders", label: "GitHub (acme/orders-service)", capabilities: ["pr.provider", "ci.provider"]},
                {id: "gitlab-orders", label: "GitLab (acme/orders-service)", capabilities: ["pr.provider", "ci.provider"]},
              ],
              current_providers: { ...state.capState.providers },
              desired_state: en.connector ? "enabled" : "disabled",
              effective_state: en.connector ? "enabled" : "disabled", reasons: [], later_path: "/settings",
            },
            {
              id: "stages", version: "1.0.0", modes: ["initial", "workspace"], order: 40,
              configurable: true, ui_extension_ids: ["releases"], permissions: [],
              provides: [{capability: "stage.manage", version: "1.0.0"}], requires: [], optional: [], conflicts: [],
              conditional_requires: [
                {when: "pr_automation", requires: [{capability: "pr.provider", version: "1.0.0"}]},
                {when: "backmerge", requires: [{capability: "pr.provider", version: "1.0.0"}]},
                {when: "ci", requires: [{capability: "ci.provider", version: "1.0.0"}]},
              ],
              desired_state: en.stages ? "enabled" : "disabled",
              effective_state: en.stages ? "enabled" : "disabled", reasons: [], later_path: "/releases/stages",
            },
          ],
        });
      }
      case "/api/settings": {
        if (role !== "manager" || z !== "secure") {
          return json(200, {
            zone: z, can_manage: false, is_manager_session: role === "manager",
            can_manage_workspace_scheduler: false,
            deployment_tier: state.settings.deployment_tier,
            scheduler_status: schedulerStatusFor(z)
          });
        }
        return json(200, {
          zone: z, can_manage: true, is_manager_session: true,
          can_manage_workspace_scheduler: true,
          ...state.settings,
          scheduler_status: schedulerStatusFor(z)
        });
      }
      default: return json(404, {error: "unknown API endpoint"});
    }
  }

  const realFetch = window.fetch.bind(window);
  window.fetch = (input, init = {}) => {
    const url = new URL(typeof input === "string" ? input : input.url, location.href);
    let path = url.pathname;
    if (BASE && (path.startsWith(BASE + "/api/") || path.startsWith(BASE + "/auth/"))) path = path.slice(BASE.length);
    if (url.origin !== location.origin || (!path.startsWith("/api/") && !path.startsWith("/auth/"))) return realFetch(input, init);
    return handle(path, url.searchParams, init);
  };

  function decorate() {
    const banner = document.createElement("div");
    banner.id = "demo-banner";
    banner.setAttribute("role", "note");
    const verPrefix = DEMO_VERSION ? `데모 (${DEMO_VERSION})` : "데모";
    banner.textContent = `${verPrefix} — 모든 데이터는 가짜이며 실제 NERV 서버나 에이전트, 토큰과 연결되지 않습니다. 새로고침하면 처음 상태로 돌아갑니다.`;
    document.body.prepend(banner);
    const hint = document.querySelector("#login-form .hint");
    if (hint) hint.textContent = "데모 토큰 — 관리자: demo-manager | 열람자(open 구역): demo-viewer";
    const form = document.getElementById("login-form"), connect = document.getElementById("connect"), input = document.getElementById("token");
    if (!form || !connect || !input) return;
    const quick = document.createElement("div");
    quick.className = "demo-quick";
    for (const [label, value, iconName] of [["관리자로 체험", "demo-manager", "shield-halved"], ["열람자로 체험", "demo-viewer", "users"]]) {
      const button = document.createElement("md-outlined-button");
      button.setAttribute("type", "button");
      const ic = window.__nervIcons?.svg?.(iconName, { size: "sm", slot: "icon" });
      if (ic) button.append(ic);
      button.append(document.createTextNode(label));
      button.addEventListener("click", () => {
        const attempt = tries => {
          if (connect.disabled && tries < 100) { setTimeout(() => attempt(tries + 1), 100); return; }
          input.value = value;
          form.requestSubmit();
        };
        attempt(0);
      });
      quick.append(button);
    }
    connect.after(quick);
  }
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", decorate);
  else decorate();
})();
