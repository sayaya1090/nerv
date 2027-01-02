package dev.sayaya.nerv.settings;

import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONBoolean;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONParser;
import com.google.gwt.json.client.JSONString;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.List;

import static dev.sayaya.nerv.components.View.*;
import static dev.sayaya.nerv.settings.Settings.*;

final class SettingsNodeConfigPanel {
    final Settings host;
    SettingsNodeConfigPanel(Settings host) { this.host = host; }

    void renderWorkspaceConfigPanel(String scopedWorkspaceId) {
        boolean isScoped = scopedWorkspaceId != null && !scopedWorkspaceId.trim().isEmpty();
        HTMLElement wsSection = add(root(), "section", "");
        wsSection.className = "flow-panel access-panel workspace-config-panel";
        if (isScoped) {
            wsSection.id = "workspace-scoped-resources-panel";
        }
        HTMLElement header = add(wsSection, "header", "");
        header.className = "panel-head";
        HTMLElement titles = add(header, "div", "");
        add(titles, "p", isScoped ? "WORKSPACE RESOURCES" : "WORKSPACES").className = "eyebrow";
        add(titles, "h3", isScoped
                ? scopedWorkspaceId + " - " + Labels.t("settings.wsResourcesTitle", "워크스페이스 연결 자원")
                : Labels.t("auth.workspaceSettings", "워크스페이스 구성"));
        HTMLElement headerActions = add(header, "div", "");
        headerActions.id = "workspace-head-actions";
        headerActions.className = "access-head-actions workspace-head-actions";
        add(wsSection, "p", isScoped
                ? Labels.t("settings.wsResourcesDesc", "현재 워크스페이스에 연결된 이름·설명·저장소·컴패니언·외부 커넥터 바인딩을 편집합니다.")
                : Labels.t("auth.workspaceSettingsDesc", "팀 단위의 워크스페이스를 만들고 사용할 저장소, 컴패니언, 이슈 동기화 커넥터 범위를 지정합니다.")).className = "panel-sub";

        HTMLElement wsForm = add(wsSection, "form", "");
        wsForm.id = "workspace-form";
        wsForm.className = "user-form-grid";
        if (isScoped) {
            wsForm.setAttribute("data-scoped-workspace-id", scopedWorkspaceId.trim());
        }
        HTMLElement wsEdit = workspaceField(wsForm, "workspace-edit", "select", Labels.t("auth.workspace", "워크스페이스"));
        if (wsEdit.parentElement != null) {
            wsEdit.parentElement.classList.add("form-span-full");
            if (isScoped) wsEdit.parentElement.setAttribute("hidden", "");
        }

        // Group 1: Cluster-shared metadata (name, description)
        HTMLElement sharedGroup = add(wsForm, "section", "");
        sharedGroup.className = "ws-scope-group is-shared form-span-full";
        HTMLElement sharedHead = add(sharedGroup, "div", "");
        sharedHead.className = "ws-scope-group-head";
        add(sharedHead, "strong", Labels.t("settings.wsGroupSharedTitle", "클러스터 공유 정보"));
        appendScopeBadge(sharedHead, true);
        add(sharedGroup, "p", Labels.t("settings.wsGroupSharedDesc", "페어링된 피어 노드와 동기화되는 메타데이터입니다."))
                .className = "ws-scope-group-desc";
        HTMLElement sharedGrid = add(sharedGroup, "div", "");
        sharedGrid.className = "ws-scope-group-grid";

        HTMLElement wsId = workspaceField(sharedGrid, "workspace-id", "input", Labels.t("settings.wsIdLabel", "ID (선택 - 비워두면 자동 생성)"));
        wsId.setAttribute("placeholder", Labels.t("settings.wsIdPlaceholder", "예: payments (비워두면 자동 생성)"));
        if (isScoped) {
            setFieldValue(wsId, scopedWorkspaceId.trim());
            wsId.setAttribute("readonly", "");
        }
        HTMLElement wsName = workspaceField(sharedGrid, "workspace-name", "input", Labels.t("auth.workspaceName", "이름"));
        wsName.setAttribute("placeholder", Labels.t("settings.wsNamePlaceholder", "예: 결제 서비스 팀"));
        wsName.setAttribute("required", "");
        wsName.setAttribute("data-cluster-shared", "true");
        HTMLElement wsDesc = workspaceField(sharedGrid, "workspace-description", "textarea", Labels.t("auth.workspaceDescription", "워크스페이스 설명"));
        wsDesc.setAttribute("rows", "3");
        wsDesc.setAttribute("placeholder", Labels.t("settings.wsDescPlaceholder", "예: 결제 서비스 팀이 사용하는 저장소와 에이전트 운영 범위"));
        wsDesc.setAttribute("data-cluster-shared", "true");
        if (wsDesc.parentElement != null) {
            wsDesc.parentElement.classList.add("form-span-full");
        }

        // Group 2: Node-local resource bindings (repositories, seats, connectors)
        HTMLElement localGroup = add(wsForm, "section", "");
        localGroup.className = "ws-scope-group is-local form-span-full";
        HTMLElement localHead = add(localGroup, "div", "");
        localHead.className = "ws-scope-group-head";
        add(localHead, "strong", Labels.t("settings.wsGroupLocalTitle", "이 노드 전용 자원 연결"));
        appendScopeBadge(localHead, false);
        add(localGroup, "p", Labels.t("settings.wsGroupLocalDesc", "이 노드 로컬에만 저장되며 다른 피어 노드로 동기화되지 않습니다."))
                .className = "ws-scope-group-desc";
        HTMLElement localGrid = add(localGroup, "div", "");
        localGrid.className = "ws-scope-group-grid";

        HTMLElement wsRepos = add(localGrid, "fieldset", "");
        wsRepos.id = "workspace-repos";
        add(wsRepos, "legend", Labels.t("auth.repositories", "포함 저장소"));
        add(wsRepos, "div", "");
        HTMLElement wsSeats = add(localGrid, "fieldset", "");
        wsSeats.id = "workspace-seats";
        add(wsSeats, "legend", Labels.t("menu.seats", "컴패니언"));
        add(wsSeats, "div", "");
        HTMLElement wsConns = add(localGrid, "fieldset", "");
        wsConns.id = "workspace-connectors";
        add(wsConns, "legend", Labels.t("auth.connectors", "연결 커넥터 (이슈 동기화 스코핑)"));
        add(wsConns, "div", "");
        HTMLElement wsErr = add(wsForm, "p", "");
        wsErr.id = "workspace-error";
        wsErr.setAttribute("role", "alert");
        HTMLElement wsActions = add(wsForm, "div", "");
        wsActions.className = "form-actions access-form-actions";
        HTMLElement wsSave = add(wsActions, "md-filled-button", Labels.t("auth.saveWorkspace", "워크스페이스 저장"));
        wsSave.setAttribute("type", "submit");
        if (isScoped) {
            Settings.currentGateway.manageUsers();
        }
    }

    private static void appendScopeBadge(elemental2.dom.Element parent, boolean shared) {
        HTMLElement badge = add(parent, "span", "");
        badge.className = shared ? "sync-scope-badge is-shared" : "sync-scope-badge is-local";
        Icons.inline(badge, shared ? Icons.GLOBE : Icons.LOCK);
        add(badge, "span", shared
                ? Labels.t("settings.scopeShared", "클러스터 공유")
                : Labels.t("settings.scopeLocal", "이 노드 전용"));
    }


    private HTMLElement workspaceField(HTMLElement form, String id, String tag, String caption) {
        HTMLElement label = add(form, "label", "");
        add(label, "span", caption);
        HTMLElement field = add(label, tag, "");
        field.id = id;
        return field;
    }


    void renderRuntimeConfigEditor(JSONObject payload) {
        String persistedTier = str(payload, "persisted_tier");
        String currentTier = str(payload, "deployment_tier");
        if (currentTier.isEmpty()) currentTier = persistedTier.isEmpty() ? "hybrid-zones" : persistedTier;

        List<JSONObject> repos = cloneList(values(payload, "repos"));
        List<JSONObject> delegates = cloneList(values(payload, "delegates"));
        List<JSONObject> endpoints = cloneList(values(payload, "endpoints"));
        List<JSONObject> vaults = cloneList(values(payload, "vaults"));
        List<JSONObject> integrations = cloneList(values(payload, "integrations"));
        JSONObject sched = obj(payload, "scheduler");

        HTMLElement panel = add(root(), "section", "");
        panel.className = "flow-panel settings-editor-panel";
        HTMLElement head = add(panel, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        add(titles, "p", "RUNTIME CONFIGURATION").className = "eyebrow";
        add(titles, "h3", Labels.t("settings.s024", "런타임 구성 편집기 (nerv.toml)"));
        String cfgFile = str(payload, "config_path");
        add(head, "span", (cfgFile.isEmpty() ? "nerv.toml" : cfgFile) + Labels.t("settings.s025", " — 저장 즉시 커넥터 및 스케줄러에 무중단 반영")).className = "panel-sub";

        // 1. Tier & Scheduler Form Grid
        HTMLElement coreGrid = add(panel, "div", "");
        coreGrid.className = "form-grid settings-runtime-core";

        HTMLElement tierSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        tierSelect.id = "cfg-tier";
        tierSelect.setAttribute("label", Labels.t("settings.s004", "배포 보안 등급"));
        Icons.slot(tierSelect, "leading-icon", Icons.SHIELD_CHECK_SOLID);
        int minRank = tierRank(persistedTier);
        for (String[] td : new String[][]{
                {"hybrid-zones", Labels.t("settings.tierHybrid", "hybrid-zones (사내 secure + 공개 open)")},
                {"vpc-private", Labels.t("settings.tierVpc", "vpc-private (사내 전용 / open 금지)")},
                {"airgapped", Labels.t("settings.tierAirgapped", "airgapped (완전 폐쇄망 / 외부 연동 금지)")}
        }) {
            HTMLElement opt = appendOption(tierSelect, td[0], td[1], td[0].equals(currentTier));
            if (tierRank(td[0]) < minRank) opt.setAttribute("disabled", "");
        }
        coreGrid.appendChild(tierSelect);

        HTMLElement schedEnabled = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        schedEnabled.id = "cfg-sched-enabled";
        schedEnabled.setAttribute("label", Labels.t("settings.s026", "백그라운드 스케줄러"));
        Icons.slot(schedEnabled, "leading-icon", Icons.CLOCK);
        boolean isSchedOn = sched != null && bool(sched, "enabled");
        appendOption(schedEnabled, "true", Labels.t("settings.s027", "활성 (주기적 자동 실행)"), isSchedOn);
        appendOption(schedEnabled, "false", Labels.t("settings.s028", "비활성 (수동 실행만)"), !isSchedOn);
        coreGrid.appendChild(schedEnabled);

        HTMLElement syncInput = inputField(coreGrid, "cfg-sched-sync", Labels.t("settings.s029", "동기화 주기 (sync_interval)"),
                sched == null || str(sched, "sync_interval").isEmpty() ? "5m" : str(sched, "sync_interval"), "5m", Icons.ARROWS_ROTATE);
        HTMLElement staleInput = inputField(coreGrid, "cfg-sched-stale", Labels.t("settings.s031", "Stale 점검 주기 (stale_interval)"),
                sched == null || str(sched, "stale_interval").isEmpty() ? "30m" : str(sched, "stale_interval"), "30m", Icons.CLOCK);

        HTMLElement autoProposeSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        autoProposeSelect.id = "cfg-sched-autopropose";
        autoProposeSelect.setAttribute("label", Labels.t("settings.s060", "신규 이슈 케이스 자동 제안 (auto_propose_cases)"));
        Icons.slot(autoProposeSelect, "leading-icon", Icons.LIGHTBULB);
        boolean isAutoPropose = sched != null && bool(sched, "auto_propose_cases");
        appendOption(autoProposeSelect, "true", Labels.t("settings.s061", "활성 (결정 수신함에 확인 카드 자동 생성)"), isAutoPropose);
        appendOption(autoProposeSelect, "false", Labels.t("settings.s062", "비활성 (수동으로만 케이스 생성)"), !isAutoPropose);
        coreGrid.appendChild(autoProposeSelect);

        HTMLElement resourcesWrap = add(panel, "div", "");
        resourcesWrap.className = "settings-runtime-resources";
        divider(resourcesWrap);

        // 1.5. Instance Repositories Section ([repos.<id>] in nerv.toml)
        HTMLElement reposHead = add(resourcesWrap, "h3", "");
        reposHead.className = "settings-subhead";
        Icons.inline(reposHead, Icons.CODE_BRANCH);
        add(reposHead, "span", Labels.t("settings.reposTitle", "작업 저장소 목록 ([repos.*])"));
        add(resourcesWrap, "p", Labels.t("settings.reposSub",
                "컴패니언, 워크스페이스, 릴리즈 저장소(target_repo_id)가 참조하는 이 NERV 인스턴스의 로컬 Git 저장소 목록입니다.")).className = "panel-sub";
        HTMLElement repoListEl = add(resourcesWrap, "div", "");
        repoListEl.className = "settings-item-list";

        HTMLElement addRepoGrid = add(resourcesWrap, "div", "");
        addRepoGrid.className = "form-grid settings-add-grid settings-repo-add-row";
        HTMLElement rId = inputField(addRepoGrid, "add-repo-id", Labels.t("settings.repoId", "저장소 ID"), "",
                Labels.t("settings.repoIdPlaceholder", "예: nerv 또는 orders-service"), Icons.CODE_BRANCH);
        HTMLElement rPath = inputField(addRepoGrid, "add-repo-path", Labels.t("settings.repoPath", "로컬 디렉터리 경로"), "", "/Users/you/IdeaProjects/project", Icons.FOLDER_OPEN);

        Runnable[] redrawRepos = new Runnable[1];
        redrawRepos[0] = () -> {
            repoListEl.textContent = "";
            if (repos.isEmpty()) {
                add(repoListEl, "p", Labels.t("settings.reposEmpty", "등록된 작업 저장소가 없습니다.")).className = "lane-empty";
                return;
            }
            for (int i = 0; i < repos.size(); i++) {
                final int idx = i;
                JSONObject rp = repos.get(i);
                HTMLElement row = add(repoListEl, "div", "");
                row.className = "ci-check-row settings-list-row";
                HTMLElement left = add(row, "div", "");
                left.className = "ci-check-main";
                Icons.inline(left, Icons.FOLDER_OPEN);
                add(left, "strong", str(rp, "id"));
                add(left, "code", str(rp, "path"));
                HTMLElement right = add(row, "div", "");
                right.className = "ci-check-meta";
                textActionWithIcon(right, Labels.t("settings.s053", "편집"), () -> {
                    setFieldValue(rId, str(rp, "id"));
                    setFieldValue(rPath, str(rp, "path"));
                    rPath.focus();
                }, Icons.COMPASS_DRAFTING);
                textActionWithIcon(right, Labels.t("settings.s034", "제거"), () -> {
                    repos.remove(idx);
                    redrawRepos[0].run();
                }, Icons.TRASH_CAN);
            }
        };
        redrawRepos[0].run();

        Runnable commitPendingRepo = () -> {
            String rid = fieldValue(rId).trim();
            String rpath = fieldValue(rPath).trim();
            if (rid.isEmpty() || rpath.isEmpty()) return;
            JSONObject nr = new JSONObject();
            nr.put("id", new JSONString(rid));
            nr.put("path", new JSONString(rpath));
            boolean replaced = false;
            for (int i = 0; i < repos.size(); i++) {
                if (rid.equals(str(repos.get(i), "id"))) {
                    repos.set(i, nr);
                    replaced = true;
                    break;
                }
            }
            if (!replaced) repos.add(nr);
            setFieldValue(rId, "");
            setFieldValue(rPath, "");
            redrawRepos[0].run();
        };

        actionWithIcon(addRepoGrid, Labels.t("settings.addRepo", "저장소 추가 / 갱신"), () -> {
            if (fieldValue(rId).trim().isEmpty()) { rId.focus(); return; }
            if (fieldValue(rPath).trim().isEmpty()) { rPath.focus(); return; }
            commitPendingRepo.run();
        }, false, Icons.PLUS, false).id = "add-repo-btn";

        divider(panel);

        // 2. Obsidian Vaults Section ([vaults.*] in nerv.toml)
        HTMLElement vaultsHead = add(panel, "h3", "");
        vaultsHead.className = "settings-subhead";
        Icons.inline(vaultsHead, Icons.KEY);
        add(vaultsHead, "span", Labels.t("settings.s032", "옵시디언 및 로컬 마크다운 Vault 목록"));
        add(panel, "p", Labels.t("settings.s058",
                "로컬 마크다운 및 옵시디언 Vault 경로와 보안 구역을 추가·편집·삭제합니다. 저장 시 nerv.toml에 즉시 반영됩니다.")).className = "panel-sub";
        HTMLElement vaultListEl = add(panel, "div", "");
        vaultListEl.className = "settings-item-list";

        HTMLElement addVaultGrid = add(panel, "div", "");
        addVaultGrid.className = "form-grid settings-add-grid";
        HTMLElement vName = inputField(addVaultGrid, "add-vault-name", Labels.t("settings.s035", "Vault 이름"), "", "team-docs", Icons.FILE_LINES);
        HTMLElement vZone = zoneSelectField(addVaultGrid, "add-vault-zone", Labels.t("settings.s036", "보안 구역"), "secure");
        HTMLElement vPath = inputField(addVaultGrid, "add-vault-path", Labels.t("settings.s037", "로컬 디렉터리 경로"), "", "/path/to/obsidian-vault", Icons.FOLDER_OPEN);

        Runnable[] redrawVaults = new Runnable[1];
        redrawVaults[0] = () -> {
            vaultListEl.textContent = "";
            if (vaults.isEmpty()) {
                add(vaultListEl, "p", Labels.t("settings.s033", "등록된 Vault가 없습니다.")).className = "lane-empty";
                return;
            }
            for (int i = 0; i < vaults.size(); i++) {
                final int idx = i;
                JSONObject v = vaults.get(i);
                HTMLElement row = add(vaultListEl, "div", "");
                row.className = "ci-check-row settings-list-row";
                HTMLElement left = add(row, "div", "");
                left.className = "ci-check-main";
                Icons.inline(left, Icons.FILE_LINES);
                add(left, "strong", str(v, "name"));
                String vz = str(v, "zone").isEmpty() ? "secure" : str(v, "zone");
                add(left, "small", vz).setAttribute("data-tone", "secure".equals(vz) ? "done" : "active");
                add(left, "code", str(v, "path"));
                HTMLElement right = add(row, "div", "");
                right.className = "ci-check-meta";
                textActionWithIcon(right, Labels.t("settings.s053", "편집"), () -> {
                    setFieldValue(vName, str(v, "name"));
                    setFieldValue(vZone, vz);
                    setFieldValue(vPath, str(v, "path"));
                    vPath.focus();
                }, Icons.COMPASS_DRAFTING);
                textActionWithIcon(right, Labels.t("settings.s034", "제거"), () -> {
                    vaults.remove(idx);
                    redrawVaults[0].run();
                }, Icons.TRASH_CAN);
            }
        };
        redrawVaults[0].run();

        Runnable commitPendingVault = () -> {
            String nm = fieldValue(vName).trim();
            String vp = fieldValue(vPath).trim();
            if (nm.isEmpty() || vp.isEmpty()) return;
            JSONObject nv = new JSONObject();
            nv.put("name", new JSONString(nm));
            String vz = fieldValue(vZone).trim();
            nv.put("zone", new JSONString(vz.isEmpty() ? "secure" : vz));
            nv.put("path", new JSONString(vp));
            replaceOrAddByName(vaults, nm, nv);
            setFieldValue(vName, "");
            setFieldValue(vPath, "");
            redrawVaults[0].run();
        };

        actionWithIcon(addVaultGrid, Labels.t("settings.s038", "Vault 추가"), () -> {
            if (fieldValue(vName).trim().isEmpty()) { vName.focus(); return; }
            if (fieldValue(vPath).trim().isEmpty()) { vPath.focus(); return; }
            commitPendingVault.run();
        }, false, Icons.PLUS, false).id = "add-vault-btn";

        divider(panel);

        // 3. External Integrations Section (preserves required_workflows, webhook_secret_env, metrics, sync_mode, etc.!)
        HTMLElement intHead = add(panel, "h3", "");
        intHead.className = "settings-subhead";
        Icons.inline(intHead, Icons.GLOBE);
        add(intHead, "span", Labels.t("settings.s039", "외부 연동 커넥터 (인증 및 통신 설정)"));
        add(panel, "p", Labels.t("settings.connectorsSub",
                "GitHub, GitLab, Confluence, Argo CD 등 외부 서비스에 인증하고 통신하는 커넥터 설정입니다. 실제 작업할 Git 저장소는 위의 작업 저장소 목록에서 별도로 연결합니다.")).className = "panel-sub";
        HTMLElement intListEl = add(panel, "div", "");
        intListEl.className = "settings-item-list";

        HTMLElement addIntGrid = add(panel, "div", "");
        addIntGrid.className = "form-grid settings-add-grid";
        HTMLElement iName = inputField(addIntGrid, "add-int-name", Labels.t("settings.s041", "커넥터 이름"), "", "ops-wiki", Icons.CODE_BRANCH);
        HTMLElement iProv = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        iProv.id = "add-int-provider";
        iProv.setAttribute("label", Labels.t("settings.s042", "공급자 (provider)"));
        Icons.slot(iProv, "leading-icon", Icons.EXTERNAL_LINK);
        for (String p : new String[]{"github", "gitlab", "confluence", "argocd", "prometheus", "jira", "linear", "slack", "sentry", "alertmanager"}) {
            HTMLElement pOpt = appendOption(iProv, p, p, "github".equals(p));
            Icons.slot(pOpt, "start", Icons.forProvider(p));
        }
        addIntGrid.appendChild(iProv);
        HTMLElement iZone = zoneSelectField(addIntGrid, "add-int-zone", Labels.t("settings.s036", "구역"), "secure");
        HTMLElement iUrl = inputField(addIntGrid, "add-int-url", Labels.t("settings.s043", "API 주소 (api_base_url)"), "", "https://wiki.corp.internal", Icons.GLOBE);
        HTMLElement iTarget = inputField(addIntGrid, "add-int-target", Labels.t("settings.s044", "저장소 / 스페이스 / 앱"), "",
                Labels.t("settings.intTargetPlaceholder", "acme/orders-service 또는 OPS"), Icons.FOLDER_OPEN);
        HTMLElement iAuth = inputField(addIntGrid, "add-int-auth", Labels.t("settings.s045", "인증 환경변수 (auth_env)"), "", "GITHUB_TOKEN", Icons.KEY);
        HTMLElement iWebhookEnv = inputField(addIntGrid, "add-int-webhook-env", Labels.t("settings.intWebhookEnv", "웹훅 시크릿 환경변수 (선택)"), "", "GITHUB_WEBHOOK_SECRET", Icons.LOCK);

        HTMLElement iAllowPush = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        iAllowPush.id = "add-int-allow-push";
        iAllowPush.setAttribute("label", Labels.t("settings.intAllowPush", "외부 쓰기 허용 (allow_outbound_push)"));
        Icons.slot(iAllowPush, "leading-icon", Icons.PAPER_PLANE);
        appendOption(iAllowPush, "false", Labels.t("settings.intReadOnly", "비허용 (읽기 전용)"), true);
        appendOption(iAllowPush, "true", Labels.t("settings.intAllowPushOn", "허용 (PR Merge · 댓글 · Branch Push)"), false);
        addIntGrid.appendChild(iAllowPush);

        HTMLElement iAutoPR = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        iAutoPR.id = "add-int-auto-pr";
        iAutoPR.setAttribute("label", Labels.t("settings.intAutoPR", "자동 PR 워크플로우 (auto_pr)"));
        Icons.slot(iAutoPR, "leading-icon", Icons.CODE_BRANCH);
        appendOption(iAutoPR, "false", Labels.t("settings.intAutoPROff", "비활성 (로컬 통합)"), true);
        appendOption(iAutoPR, "true", Labels.t("settings.intAutoPROn", "활성 (케이스 완료 시 자동 PR 생성)"), false);
        addIntGrid.appendChild(iAutoPR);

        Runnable syncProviderOptionsVisibility = () -> {
            String p = fieldValue(iProv).trim().toLowerCase();
            boolean isGitHost = "github".equals(p) || "gitlab".equals(p) || p.isEmpty();
            iAutoPR.style.setProperty("display", isGitHost ? "" : "none");
            if (!isGitHost) {
                setFieldValue(iAutoPR, "false");
            }
        };
        syncProviderOptionsVisibility.run();

        final boolean[] iProvTouched = new boolean[]{false};
        final boolean[] iZoneTouched = new boolean[]{false};
        final boolean[] iOptionsTouched = new boolean[]{false};
        final boolean[] intExplicitlyRemoved = new boolean[]{false};
        final String[] loadedIntName = new String[]{""};
        final String baseDigest = str(payload, "config_digest");
        final HTMLElement[] addIntBtnRef = new HTMLElement[]{null};
        iProv.addEventListener("change", evt -> {
            iProvTouched[0] = true;
            syncProviderOptionsVisibility.run();
        });
        iZone.addEventListener("change", evt -> iZoneTouched[0] = true);
        iAllowPush.addEventListener("change", evt -> {
            iOptionsTouched[0] = true;
            if (!"true".equals(fieldValue(iAllowPush))) {
                setFieldValue(iAutoPR, "false");
            }
        });
        iAutoPR.addEventListener("change", evt -> {
            iOptionsTouched[0] = true;
            if ("true".equals(fieldValue(iAutoPR))) {
                setFieldValue(iAllowPush, "true");
            }
        });

        Runnable[] redrawInts = new Runnable[1];
        redrawInts[0] = () -> {
            intListEl.textContent = "";
            if (integrations.isEmpty()) {
                add(intListEl, "p", Labels.t("settings.s040", "등록된 외부 연동 커넥터가 없습니다.")).className = "lane-empty";
                return;
            }
            for (int i = 0; i < integrations.size(); i++) {
                final int idx = i;
                JSONObject it = integrations.get(i);
                String prov = str(it, "provider");
                String target = !str(it, "repo").isEmpty() ? str(it, "repo")
                        : (!str(it, "project").isEmpty() ? str(it, "project")
                        : (!str(it, "app").isEmpty() ? str(it, "app") : str(it, "api_base_url")));
                HTMLElement row = add(intListEl, "div", "");
                row.className = "ci-check-row settings-list-row";
                HTMLElement left = add(row, "div", "");
                left.className = "ci-check-main";
                Icons.inline(left, Icons.forProvider(prov));
                add(left, "strong", str(it, "name"));
                add(left, "small", prov + " / " + str(it, "zone")).setAttribute("data-tone", "active");
                if (bool(it, "allow_outbound_push")) {
                    add(left, "small", Labels.t("settings.intPushBadge", "쓰기 허용")).setAttribute("data-tone", "done");
                }
                if (bool(it, "auto_pr")) {
                    add(left, "small", Labels.t("settings.intAutoPRBadge", "자동 PR")).setAttribute("data-tone", "active");
                }
                if (!target.isEmpty()) add(left, "code", target);
                HTMLElement right = add(row, "div", "");
                right.className = "ci-check-meta";
                textActionWithIcon(right, Labels.t("settings.s053", "편집"), () -> {
                    String existingTarget = !str(it, "repo").isEmpty() ? str(it, "repo")
                            : (!str(it, "app").isEmpty() ? str(it, "app") : str(it, "project"));
                    setFieldValue(iName, str(it, "name"));
                    if (!prov.isEmpty()) setFieldValue(iProv, prov);
                    setFieldValue(iZone, str(it, "zone").isEmpty() ? "secure" : str(it, "zone"));
                    setFieldValue(iUrl, str(it, "api_base_url"));
                    setFieldValue(iTarget, existingTarget);
                    setFieldValue(iAuth, str(it, "auth_env"));
                    setFieldValue(iWebhookEnv, str(it, "webhook_secret_env"));
                    setFieldValue(iAllowPush, bool(it, "allow_outbound_push") ? "true" : "false");
                    setFieldValue(iAutoPR, bool(it, "auto_pr") ? "true" : "false");
                    syncProviderOptionsVisibility.run();
                    loadedIntName[0] = str(it, "name");
                    iProvTouched[0] = true;
                    iZoneTouched[0] = true;
                    iOptionsTouched[0] = true;
                    if (addIntBtnRef[0] != null) {
                        addIntBtnRef[0].textContent = Labels.t("settings.intUpdateBtn", "커넥터 변경 적용");
                        Icons.slot(addIntBtnRef[0], "icon", Icons.CHECK);
                    }
                    iAllowPush.focus();
                }, Icons.COMPASS_DRAFTING);
                textActionWithIcon(right, Labels.t("settings.s034", "제거"), () -> {
                    integrations.remove(idx);
                    intExplicitlyRemoved[0] = true;
                    redrawInts[0].run();
                }, Icons.TRASH_CAN);
            }
        };
        redrawInts[0].run();
        panel.insertBefore(intListEl, addIntGrid);

        Runnable commitPendingInt = () -> {
            String nm = fieldValue(iName).trim();
            if (nm.isEmpty()) return;
            JSONObject prev = findByName(integrations, nm);
            boolean wasLoaded = prev != null && nm.equals(loadedIntName[0]);

            JSONObject ni = prev != null ? cloneObj(prev) : new JSONObject();
            ni.put("name", new JSONString(nm));

            String prov = (prev == null || iProvTouched[0] || wasLoaded) ? fieldValue(iProv) : str(prev, "provider");
            if (prov.isEmpty()) prov = fieldValue(iProv);
            ni.put("provider", new JSONString(prov));

            if (prev == null || iZoneTouched[0] || wasLoaded) {
                ni.put("zone", new JSONString(fieldValue(iZone)));
            }
            if (str(ni, "sync_mode").isEmpty()) {
                ni.put("sync_mode", new JSONString("envelope_only"));
            }

            String urlVal = fieldValue(iUrl).trim();
            if (!urlVal.isEmpty()) {
                ni.put("api_base_url", new JSONString(urlVal));
            } else if (wasLoaded) {
                ni.put("api_base_url", new JSONString(""));
            }

            String authVal = fieldValue(iAuth).trim();
            if (!authVal.isEmpty()) {
                ni.put("auth_env", new JSONString(authVal));
            } else if (wasLoaded) {
                ni.put("auth_env", new JSONString(""));
            }

            String webhookVal = fieldValue(iWebhookEnv).trim();
            if (!webhookVal.isEmpty()) {
                ni.put("webhook_secret_env", new JSONString(webhookVal));
            } else if (wasLoaded) {
                ni.put("webhook_secret_env", new JSONString(""));
            }

            if (prev == null || iOptionsTouched[0] || wasLoaded) {
                boolean allowPushVal = "true".equals(fieldValue(iAllowPush));
                boolean autoPRVal = ("github".equals(prov) || "gitlab".equals(prov)) && "true".equals(fieldValue(iAutoPR));
                if (autoPRVal) allowPushVal = true;
                ni.put("allow_outbound_push", JSONBoolean.getInstance(allowPushVal));
                ni.put("auto_pr", JSONBoolean.getInstance(autoPRVal));
            }

            String tgt = fieldValue(iTarget).trim();
            if (!tgt.isEmpty() || wasLoaded) {
                if ("github".equals(prov) || "gitlab".equals(prov)) {
                    ni.put("repo", new JSONString(tgt));
                } else if ("argocd".equals(prov)) {
                    ni.put("app", new JSONString(tgt));
                } else {
                    ni.put("project", new JSONString(tgt));
                }
            }

            replaceOrAddByName(integrations, nm, ni);
            setFieldValue(iName, "");
            setFieldValue(iUrl, "");
            setFieldValue(iTarget, "");
            setFieldValue(iAuth, "");
            setFieldValue(iWebhookEnv, "");
            setFieldValue(iAllowPush, "false");
            setFieldValue(iAutoPR, "false");
            loadedIntName[0] = "";
            iProvTouched[0] = false;
            iZoneTouched[0] = false;
            iOptionsTouched[0] = false;
            if (addIntBtnRef[0] != null) {
                addIntBtnRef[0].textContent = Labels.t("settings.s046", "커넥터 추가");
                Icons.slot(addIntBtnRef[0], "icon", Icons.PLUS);
            }
            redrawInts[0].run();
        };

        HTMLElement addIntBtn = actionWithIcon(addIntGrid, Labels.t("settings.s046", "커넥터 추가"), () -> {
            if (fieldValue(iName).trim().isEmpty()) { iName.focus(); return; }
            commitPendingInt.run();
        }, false, Icons.PLUS, false);
        addIntBtn.id = "add-int-btn";
        addIntBtnRef[0] = addIntBtn;

        divider(panel);

        // 4. Model Endpoints Section ([endpoints.*] in nerv.toml)
        HTMLElement epHead = add(panel, "h3", "");
        epHead.className = "settings-subhead";
        Icons.inline(epHead, Icons.SERVER);
        add(epHead, "span", Labels.t("settings.s047", "모델 엔드포인트 프로필"));
        add(panel, "p", Labels.t("settings.s059",
                "LLM 모델 엔드포인트 주소, 보안 구역, 인증 방식 및 허용 하네스를 추가·편집·삭제합니다. 저장 시 nerv.toml에 즉시 반영됩니다.")).className = "panel-sub";
        add(panel, "p", Labels.t("settings.epOpenCodex", "open_codex_chatgpt는 open 구역의 codex 전용입니다. 별도 인증 서비스에서 컴패니언을 연결하고 chatgpt.com을 허용하세요. 기본 URL과 인증 환경변수는 비우고 보안 구역 승인은 끄세요. 연결이 없으면 별도 Responses 프로필을 사용하세요.")).className = "panel-sub";
        add(panel, "p", Labels.t("settings.epOpenCodexManaged", "open_codex_managed는 개인 계정 전용이며 open 구역의 로컬 조회·루틴 전용 codex 인증 방식입니다. base_url과 auth_env를 비우고 chatgpt.com을 허용하며 보안 구역 승인은 끄세요. API 키 자동 전환은 제공하지 않습니다.")).className = "panel-sub";
        HTMLElement epListEl = add(panel, "div", "");
        epListEl.className = "settings-item-list";

        HTMLElement addEpGrid = add(panel, "div", "");
        addEpGrid.className = "form-grid settings-add-grid";
        HTMLElement eName = inputField(addEpGrid, "add-ep-name", Labels.t("settings.s054", "모델 연결 프로필 이름"), "", "local-ollama", Icons.SERVER);
        HTMLElement eZone = zoneSelectField(addEpGrid, "add-ep-zone", Labels.t("settings.s036", "보안 구역"), "secure");
        HTMLElement eAuthMode = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        eAuthMode.id = "add-ep-auth-mode";
        eAuthMode.setAttribute("label", Labels.t("settings.epAuthMode", "인증 방식 (auth_mode)"));
        Icons.slot(eAuthMode, "leading-icon", Icons.KEY);
        for (String am : new String[]{"", "api_key", "none", "gemini_oauth", "claude_oauth", "codex_oauth", "open_codex_chatgpt", "open_codex_managed"}) {
            appendOption(eAuthMode, am, am.isEmpty() ? "default (api_key / none)" : am, am.isEmpty());
        }
        addEpGrid.appendChild(eAuthMode);
        HTMLElement eUrl = inputField(addEpGrid, "add-ep-url", Labels.t("settings.s055", "기본 URL (base_url)"), "", "http://127.0.0.1:11434/v1", Icons.GLOBE);
        HTMLElement eAuthEnv = inputField(addEpGrid, "add-ep-auth-env", Labels.t("settings.s045", "인증 환경변수 (auth_env)"), "",
                Labels.t("settings.epAuthPlaceholder", "OPENAI_API_KEY (선택)"), Icons.KEY);
        HTMLElement eModel = inputField(addEpGrid, "add-ep-model", Labels.t("settings.s056", "기본 모델 (fallback_model)"), "",
                Labels.t("settings.epModelPlaceholder", "예: gpt-5"), Icons.LIGHTBULB);
        HTMLElement eDomains = inputField(addEpGrid, "add-ep-domains", Labels.t("settings.epDomains", "허용 도메인 (쉼표 구분)"), "", "chatgpt.com", Icons.GLOBE);
        HTMLElement eHarnesses = inputField(addEpGrid, "add-ep-harnesses", Labels.t("settings.epHarnesses", "허용 하네스 (쉼표 구분)"), "", "agy, claude, codex, magi, opencode", Icons.GEARS);
        HTMLElement eApproved = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        eApproved.id = "add-ep-approved-secure";
        eApproved.setAttribute("label", Labels.t("settings.epApprovedSecure", "보안 구역 승인 (approved_for_secure)"));
        Icons.slot(eApproved, "leading-icon", Icons.SHIELD_CHECK);
        appendOption(eApproved, "true", Labels.t("settings.epApprovedYes", "승인 (secure 허용)"), true);
        appendOption(eApproved, "false", Labels.t("settings.epApprovedNo", "미승인 (open 전용)"), false);
        addEpGrid.appendChild(eApproved);

        eAuthMode.addEventListener("change", evt -> {
            if ("open_codex_managed".equals(fieldValue(eAuthMode).trim())) {
                setFieldValue(eZone, "open");
                setFieldValue(eUrl, "");
                setFieldValue(eAuthEnv, "");
                if (fieldValue(eDomains).trim().isEmpty()) setFieldValue(eDomains, "chatgpt.com");
                if (fieldValue(eHarnesses).trim().isEmpty()) setFieldValue(eHarnesses, "codex");
                setFieldValue(eApproved, "false");
            }
        });

        Runnable[] redrawEps = new Runnable[1];
        redrawEps[0] = () -> {
            epListEl.textContent = "";
            if (endpoints.isEmpty()) {
                add(epListEl, "p", Labels.t("settings.s048", "등록된 엔드포인트 프로필이 없습니다.")).className = "lane-empty";
                return;
            }
            for (int i = 0; i < endpoints.size(); i++) {
                final int idx = i;
                JSONObject ep = endpoints.get(i);
                String ez = !str(ep, "zone").isEmpty() ? str(ep, "zone") : str(ep, "kind");
                HTMLElement row = add(epListEl, "div", "");
                row.className = "ci-check-row settings-list-row";
                HTMLElement left = add(row, "div", "");
                left.className = "ci-check-main";
                Icons.inline(left, Icons.SERVER);
                add(left, "strong", str(ep, "name"));
                if (!ez.isEmpty()) add(left, "small", ez).setAttribute("data-tone", "secure".equals(ez) ? "done" : "active");
                if (!str(ep, "base_url").isEmpty()) add(left, "code", str(ep, "base_url"));
                if (!str(ep, "fallback_model").isEmpty()) add(left, "small", str(ep, "fallback_model")).setAttribute("data-tone", "neutral");
                HTMLElement right = add(row, "div", "");
                right.className = "ci-check-meta";
                textActionWithIcon(right, Labels.t("settings.s053", "편집"), () -> {
                    setFieldValue(eName, str(ep, "name"));
                    setFieldValue(eZone, ez.isEmpty() ? "secure" : ez);
                    setFieldValue(eAuthMode, str(ep, "auth_mode"));
                    setFieldValue(eUrl, str(ep, "base_url"));
                    setFieldValue(eAuthEnv, str(ep, "auth_env"));
                    setFieldValue(eModel, str(ep, "fallback_model"));
                    List<String> domains = new ArrayList<>();
                    for (JSONValue domain : values(ep, "allowed_domains")) {
                        if (domain != null && domain.isString() != null) domains.add(domain.isString().stringValue());
                    }
                    setFieldValue(eDomains, String.join(", ", domains));
                    List<String> hs = new ArrayList<>();
                    for (JSONValue hv : values(ep, "harnesses")) {
                        if (hv != null && hv.isString() != null && !hv.isString().stringValue().trim().isEmpty()) {
                            hs.add(hv.isString().stringValue().trim());
                        }
                    }
                    setFieldValue(eHarnesses, String.join(", ", hs));
                    setFieldValue(eApproved, bool(ep, "approved_for_secure") ? "true" : "false");
                    eUrl.focus();
                }, Icons.COMPASS_DRAFTING);
                textActionWithIcon(right, Labels.t("settings.s034", "제거"), () -> {
                    endpoints.remove(idx);
                    redrawEps[0].run();
                }, Icons.TRASH_CAN);
            }
        };
        redrawEps[0].run();

        HTMLElement epError = add(panel, "p", "");
        epError.id = "endpoint-validation-error";
        epError.setAttribute("role", "alert");
        epError.setAttribute("data-tone", "error");
        epError.setAttribute("hidden", "");
        java.util.function.Supplier<Boolean> commitPendingEp = () -> {
            epError.setAttribute("hidden", "");
            String nm = fieldValue(eName).trim();
            boolean managed = "open_codex_managed".equals(fieldValue(eAuthMode).trim());
            if (nm.isEmpty() && !managed) return true;
            JSONObject existingEp = null;
            for (JSONObject item : endpoints) {
                if (nm.equals(str(item, "name"))) {
                    existingEp = item;
                    break;
                }
            }
            JSONObject ne = existingEp != null ? cloneObj(existingEp) : new JSONObject();
            ne.put("name", new JSONString(nm));
            String ez = fieldValue(eZone).trim();
            if (ez.isEmpty()) ez = "secure";
            ne.put("zone", new JSONString(ez));
            String am = fieldValue(eAuthMode).trim();
            if (!am.isEmpty()) ne.put("auth_mode", new JSONString(am));
            else ne.put("auth_mode", null);
            String u = fieldValue(eUrl).trim();
            if (!u.isEmpty()) ne.put("base_url", new JSONString(u));
            else ne.put("base_url", null);
            String ae = fieldValue(eAuthEnv).trim();
            if (!ae.isEmpty()) ne.put("auth_env", new JSONString(ae));
            else ne.put("auth_env", null);
            String fm = fieldValue(eModel).trim();
            if (!fm.isEmpty()) ne.put("fallback_model", new JSONString(fm));
            else ne.put("fallback_model", null);
            String rawDomains = fieldValue(eDomains).trim();
            if (!rawDomains.isEmpty()) {
                JSONArray domains = new JSONArray();
                for (String part : rawDomains.split(",")) {
                    if (!part.trim().isEmpty()) domains.set(domains.size(), new JSONString(part.trim()));
                }
                if (domains.size() > 0) ne.put("allowed_domains", domains);
            }
            String rawH = fieldValue(eHarnesses).trim();
            if (!rawH.isEmpty()) {
                JSONArray ha = new JSONArray();
                int hi = 0;
                for (String part : rawH.split(",")) {
                    String clean = part.trim();
                    if (!clean.isEmpty()) ha.set(hi++, new JSONString(clean));
                }
                ne.put("harnesses", ha);
            }
            ne.put("approved_for_secure", JSONBoolean.getInstance("true".equals(fieldValue(eApproved))));
            if (managed) {
                boolean allowed = false;
                for (String domain : rawDomains.split(",")) {
                    if ("chatgpt.com".equalsIgnoreCase(domain.trim())) allowed = true;
                }
                JSONArray harnesses = ne.get("harnesses") == null ? null : ne.get("harnesses").isArray();
                String error = "";
                if (nm.isEmpty() || (fm.isEmpty() && values(ne, "models").isEmpty())) {
                    error = Labels.t("settings.epManagedRequired", "관리형 프로필 이름과 기본 모델을 입력하세요.");
                } else if (!"open".equals(ez) || bool(ne, "approved_for_secure") || rawH.isEmpty()
                        || harnesses == null || harnesses.size() != 1 || !"codex".equals(harnesses.get(0).isString().stringValue())) {
                    error = Labels.t("settings.epManagedScope", "관리형 구독은 open 구역에서만 사용합니다. 보안 구역 승인을 끄고 허용 하네스에 codex만 입력하세요.");
                } else if (!u.isEmpty() || !ae.isEmpty()) {
                    error = Labels.t("settings.epManagedCredentials", "관리형 구독을 사용하려면 기본 URL(base_url)과 인증 환경변수(auth_env)를 비우세요.");
                } else if (!allowed) {
                    error = Labels.t("settings.epManagedDomain", "허용 도메인에 chatgpt.com을 별도 항목으로 추가하세요.");
                }
                if (!error.isEmpty()) {
                    epError.textContent = error;
                    epError.removeAttribute("hidden");
                    epError.setAttribute("tabindex", "-1");
                    epError.focus();
                    return false;
                }
            }
            replaceOrAddByName(endpoints, nm, ne);
            if (managed) setFieldValue(eAuthMode, "");
            setFieldValue(eName, "");
            setFieldValue(eUrl, "");
            setFieldValue(eAuthEnv, "");
            setFieldValue(eModel, "");
            setFieldValue(eDomains, "");
            setFieldValue(eHarnesses, "");
            redrawEps[0].run();
            return true;
        };

        actionWithIcon(addEpGrid, Labels.t("settings.s057", "모델 연결 프로필 추가"), () -> {
            if (fieldValue(eName).trim().isEmpty()) { eName.focus(); return; }
            commitPendingEp.get();
        }, false, Icons.PLUS, false).id = "add-ep-btn";

        if ("secure".equals(Settings.currentGateway.currentZone())) {
            renderOpenCodexManagedPanel(panel, payload, endpoints);
        }

        divider(panel);

        // 4.5. A2A & Delegate Runtime Section ([delegates.<name>] in nerv.toml)
        HTMLElement delHead = add(panel, "h3", "");
        delHead.className = "settings-subhead";
        Icons.inline(delHead, Icons.CUBES);
        add(delHead, "span", Labels.t("settings.delegatesTitle", "에이전트 런타임 및 A2A 연결 ([delegates.*])"));
        add(panel, "p", Labels.t("settings.delegatesSub",
                "NERV와 에이전트 간 A2A(Agent2Agent) 프로토콜 엔드포인트(a2a_url) 또는 로컬 하네스 오버라이드를 관리합니다.")).className = "panel-sub";
        HTMLElement delListEl = add(panel, "div", "");
        delListEl.className = "settings-item-list";

        HTMLElement addDelGrid = add(panel, "div", "");
        addDelGrid.className = "form-grid settings-add-grid";
        HTMLElement dName = inputField(addDelGrid, "add-del-name", Labels.t("settings.delName", "에이전트 런타임 이름"), "",
                Labels.t("settings.delNamePlaceholder", "예: a2a-worker 또는 agy"), Icons.SERVER);
        HTMLElement dProto = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        dProto.id = "add-del-protocol";
        dProto.setAttribute("label", Labels.t("settings.delProtocol", "통신 프로토콜"));
        appendOption(dProto, "a2a", "A2A (Agent2Agent)", true);
        appendOption(dProto, "cli", Labels.t("settings.protoCli", "CLI (로컬 하네스)"), false);
        addDelGrid.appendChild(dProto);
        HTMLElement dUrl = inputField(addDelGrid, "add-del-a2a-url", Labels.t("settings.delA2AUrl", "A2A 엔드포인트 URL (a2a_url)"), "", "http://127.0.0.1:9500", Icons.GLOBE);
        HTMLElement dAuth = inputField(addDelGrid, "add-del-auth-env", Labels.t("settings.s045", "인증 환경변수 (auth_env)"), "",
                Labels.t("settings.delAuthPlaceholder", "NERV_A2A_TOKEN (선택)"), Icons.KEY);
        HTMLElement dModel = inputField(addDelGrid, "add-del-model", Labels.t("settings.delModel", "기본 모델 (선택)"), "",
                Labels.t("settings.delModelPlaceholder", "예: claude-sonnet-4"), Icons.LIGHTBULB);

        Runnable[] redrawDels = new Runnable[1];
        redrawDels[0] = () -> {
            delListEl.textContent = "";
            if (delegates.isEmpty()) {
                add(delListEl, "p", Labels.t("settings.delegatesEmpty", "등록된 사용자 정의 런타임/A2A 연결이 없습니다.")).className = "lane-empty";
                return;
            }
            for (int i = 0; i < delegates.size(); i++) {
                final int idx = i;
                JSONObject dp = delegates.get(i);
                String proto = str(dp, "protocol");
                String a2aUrl = str(dp, "a2a_url");
                if (proto.isEmpty() && !a2aUrl.isEmpty()) proto = "a2a";
                HTMLElement row = add(delListEl, "div", "");
                row.className = "ci-check-row settings-list-row";
                HTMLElement left = add(row, "div", "");
                left.className = "ci-check-main";
                Icons.inline(left, Icons.SERVER);
                add(left, "strong", str(dp, "name"));
                if (!proto.isEmpty()) add(left, "small", proto.toUpperCase()).setAttribute("data-tone", "a2a".equalsIgnoreCase(proto) ? "active" : "neutral");
                if (!a2aUrl.isEmpty()) add(left, "code", a2aUrl);
                else if (!str(dp, "binary").isEmpty()) add(left, "code", str(dp, "binary"));
                if (!str(dp, "model").isEmpty()) add(left, "small", str(dp, "model")).setAttribute("data-tone", "neutral");
                HTMLElement right = add(row, "div", "");
                right.className = "ci-check-meta";
                textActionWithIcon(right, Labels.t("settings.s053", "편집"), () -> {
                    setFieldValue(dName, str(dp, "name"));
                    setFieldValue(dProto, "cli".equalsIgnoreCase(str(dp, "protocol")) ? "cli" : "a2a");
                    setFieldValue(dUrl, str(dp, "a2a_url"));
                    setFieldValue(dAuth, str(dp, "auth_env"));
                    setFieldValue(dModel, str(dp, "model"));
                    dUrl.focus();
                }, Icons.COMPASS_DRAFTING);
                textActionWithIcon(right, Labels.t("settings.s034", "제거"), () -> {
                    delegates.remove(idx);
                    redrawDels[0].run();
                }, Icons.TRASH_CAN);
            }
        };
        redrawDels[0].run();

        Runnable commitPendingDel = () -> {
            String nm = fieldValue(dName).trim();
            if (nm.isEmpty()) return;
            JSONObject nd = new JSONObject();
            nd.put("name", new JSONString(nm));
            String pr = fieldValue(dProto).trim();
            if (pr.isEmpty()) pr = "a2a";
            nd.put("protocol", new JSONString(pr));
            String u = fieldValue(dUrl).trim();
            if (!u.isEmpty()) nd.put("a2a_url", new JSONString(u));
            String ae = fieldValue(dAuth).trim();
            if (!ae.isEmpty()) nd.put("auth_env", new JSONString(ae));
            String md = fieldValue(dModel).trim();
            if (!md.isEmpty()) nd.put("model", new JSONString(md));
            replaceOrAddByName(delegates, nm, nd);
            setFieldValue(dName, "");
            setFieldValue(dUrl, "");
            setFieldValue(dAuth, "");
            setFieldValue(dModel, "");
            redrawDels[0].run();
        };

        actionWithIcon(addDelGrid, Labels.t("settings.addDelegate", "A2A / 런타임 추가"), () -> {
            if (fieldValue(dName).trim().isEmpty()) { dName.focus(); return; }
            commitPendingDel.run();
        }, false, Icons.PLUS, false).id = "add-del-btn";

        HTMLElement saveActions = add(panel, "div", "");
        saveActions.className = "form-actions";
        HTMLElement saveBtn = actionWithIcon(saveActions, Labels.t("settings.s049", "설정 저장 및 즉시 반영"), () -> {
            if (!commitPendingEp.get()) return;
            commitPendingRepo.run();
            commitPendingVault.run();
            commitPendingInt.run();
            commitPendingDel.run();
            JSONObject out = new JSONObject();
            if (!baseDigest.isEmpty()) out.put("base_digest", new JSONString(baseDigest));
            if (intExplicitlyRemoved[0] && integrations.isEmpty()) {
                out.put("allow_clear_integrations", JSONBoolean.getInstance(true));
            }
            out.put("deployment_tier", new JSONString(fieldValue(tierSelect)));
            JSONObject schedOut = sched != null ? cloneObj(sched) : new JSONObject();
            schedOut.put("enabled", JSONBoolean.getInstance("true".equals(fieldValue(schedEnabled))));
            schedOut.put("sync_interval", new JSONString(fieldValue(syncInput).trim()));
            schedOut.put("stale_interval", new JSONString(fieldValue(staleInput).trim()));
            schedOut.put("open_stale_cases", JSONBoolean.getInstance(sched != null && bool(sched, "open_stale_cases")));
            schedOut.put("auto_propose_cases", JSONBoolean.getInstance("true".equals(fieldValue(autoProposeSelect))));
            out.put("scheduler", schedOut);
            out.put("repos", toJsonArray(repos));
            out.put("delegates", toJsonArray(delegates));
            out.put("vaults", toJsonArray(vaults));
            out.put("integrations", toJsonArray(integrations));
            out.put("endpoints", toJsonArray(endpoints));
            Settings.currentGateway.saveSettings(out.toString());
        }, true, Icons.CHECK, false);
        saveBtn.id = "save-settings-btn";
    }

    private void renderOpenCodexManagedPanel(HTMLElement panel, JSONObject payload, List<JSONObject> endpoints) {
        String defaultWorkspace = str(payload, "workspace_id").trim();
        String defaultProfile = "";
        String defaultModel = "";
        for (JSONObject ep : endpoints) {
            if ("open_codex_managed".equals(str(ep, "auth_mode").trim())) {
                defaultProfile = str(ep, "name").trim();
                defaultModel = str(ep, "fallback_model").trim();
                break;
            }
        }

        HTMLElement section = add(panel, "section", "");
        section.id = "open-codex-managed-panel";
        section.className = "ws-scope-group is-local open-codex-managed-panel";

        HTMLElement head = add(section, "div", "");
        head.className = "ws-scope-group-head";
        Icons.inline(head, Icons.KEY);
        add(head, "strong", Labels.t("settings.openCodexTitle", "open 구역 관리형 Codex 개인 계정 인증 (open_codex_managed)"));

        add(section, "p", Labels.t("settings.openCodexDesc",
                "개인 계정으로 open 구역에서 로컬 조회와 루틴만 실행할 수 있습니다. 상업용 또는 호스팅 서비스에서는 이 인증 방식을 사용할 수 없습니다. 먼저 open_codex_managed 프로필을 저장하고 컴패니언에 할당한 뒤, 로그인(일회용 기기 코드) → 연결 테스트(인증·model/list 확인) → 승인 순서로 진행하세요. 인증은 전용 Codex 홈에 보관됩니다. 지원하지 않는 모델은 계정에서 사용 가능한 모델로 바꾸세요. API 키로 자동 전환하지 않습니다.")).className = "panel-sub";

        HTMLElement wsGuidance = add(section, "p", defaultWorkspace.isEmpty()
                ? Labels.t("settings.openCodexWsGuideNode", "보안 구역 노드 관리자는 모든 워크스페이스의 open_codex_managed 연결을 조회·관리할 수 있습니다. 아래에서 대상 워크스페이스를 지정하거나 저장된 연결을 선택하세요.")
                : Labels.t("settings.openCodexWsGuideCurrent", "현재 워크스페이스: {0} (보안 구역 노드 관리자는 모든 워크스페이스의 저장된 연결을 조회·관리할 수 있습니다).", defaultWorkspace));
        wsGuidance.id = "open-codex-ws-guidance";
        wsGuidance.className = "panel-sub";

        HTMLElement savedWrap = add(section, "div", "");
        savedWrap.id = "open-codex-connections-wrap";
        savedWrap.className = "open-codex-connections-wrap";
        HTMLElement savedHead = add(savedWrap, "div", "");
        savedHead.className = "open-codex-connections-head";
        add(savedHead, "strong", Labels.t("settings.openCodexSavedTitle", "저장된 관리형 Codex 연결"));
        HTMLElement refreshSavedBtn = textAction(savedHead, Labels.t("settings.openCodexRefreshBtn", "상태 새로고침"), () -> {});
        refreshSavedBtn.id = "open-codex-refresh-btn";
        HTMLElement savedHint = add(savedWrap, "p", Labels.t("settings.openCodexLoading", "저장된 연결 상태를 확인하고 있습니다…"));
        savedHint.id = "open-codex-connections-hint";
        savedHint.className = "panel-sub";
        HTMLElement savedList = add(savedWrap, "div", "");
        savedList.id = "open-codex-connections-list";
        savedList.className = "open-codex-connections-list";
        savedList.style.display = "flex";
        savedList.style.flexWrap = "wrap";
        savedList.style.setProperty("gap", "6px");

        HTMLElement grid = add(section, "div", "");
        grid.className = "form-grid settings-add-grid";
        HTMLElement wsInput = inputField(grid, "open-codex-workspace",
                Labels.t("settings.openCodexWorkspace", "워크스페이스 ID (workspace_id)"), defaultWorkspace, "nerv", Icons.FOLDER_OPEN);
        HTMLElement seatInput = inputField(grid, "open-codex-seat",
                Labels.t("settings.openCodexSeat", "컴패니언 ID (seat_id)"), "", "open-codex-seat", Icons.USERS);
        HTMLElement profileInput = inputField(grid, "open-codex-profile",
                Labels.t("settings.openCodexProfile", "엔드포인트 프로필 (profile)"), defaultProfile, "open-codex", Icons.SERVER);
        HTMLElement modelInput = inputField(grid, "open-codex-model",
                Labels.t("settings.openCodexModel", "대상 모델 (model)"), defaultModel, "gpt-5-codex", Icons.LIGHTBULB);

        HTMLElement statusBox = add(section, "p", "");
        statusBox.id = "open-codex-status";
        statusBox.className = "panel-sub";
        statusBox.setAttribute("role", "status");
        statusBox.setAttribute("aria-live", "polite");

        HTMLElement deviceBox = add(section, "div", "");
        deviceBox.id = "open-codex-device-box";
        deviceBox.className = "open-codex-device-box";
        deviceBox.setAttribute("hidden", "");

        HTMLElement actions = add(section, "div", "");
        actions.className = "open-codex-actions";
        actions.style.display = "flex";
        actions.style.flexWrap = "wrap";
        actions.style.setProperty("gap", "8px");
        actions.style.setProperty("margin-top", "8px");

        boolean[] testedReady = new boolean[]{false};
        boolean[] busy = new boolean[]{false};
        boolean[] syncingFields = new boolean[]{false};
        boolean[] userEdited = new boolean[]{false};
        String[] selectedKey = new String[]{""};
        List<JSONObject> savedConnections = new ArrayList<>();
        HTMLElement[] approveBtnRef = new HTMLElement[1];
        HTMLElement[] allBtns = new HTMLElement[4];

        Runnable clearEphemeralDevice = () -> {
            deviceBox.textContent = "";
            deviceBox.setAttribute("hidden", "");
        };

        Runnable syncButtons = () -> {
            for (HTMLElement field : new HTMLElement[]{wsInput, seatInput, profileInput, modelInput}) {
                if (busy[0]) field.setAttribute("disabled", "");
                else field.removeAttribute("disabled");
            }
            for (HTMLElement btn : allBtns) {
                if (btn == null) continue;
                boolean disable = busy[0] || (btn == approveBtnRef[0] && !testedReady[0]);
                if (disable) btn.setAttribute("disabled", "");
                else btn.removeAttribute("disabled");
            }
        };

        java.util.function.BiConsumer<String, Boolean> applyStatusDisplay = (rawStatus, fromHydration) -> {
            String st = rawStatus == null ? "" : rawStatus.trim();
            if (!"pending".equals(st)) {
                clearEphemeralDevice.run();
            }
            testedReady[0] = "ready".equals(st);
            switch (st) {
                case "ready":
                    statusBox.textContent = Labels.t("settings.openCodexStatusReady",
                            "인증 및 model/list 확인 완료 (ready). 이제 승인을 진행할 수 있습니다.");
                    statusBox.setAttribute("data-tone", "done");
                    break;
                case "approved":
                    statusBox.textContent = Labels.t("settings.openCodexStatusApproved",
                            "open 구역 관리형 Codex 인증을 승인했습니다 ({0}).", st);
                    statusBox.setAttribute("data-tone", "done");
                    break;
                case "pending":
                    statusBox.textContent = fromHydration
                            ? Labels.t("settings.openCodexStatusPendingSaved",
                                    "기기 로그인 대기 중 (pending). 일회용 기기 코드는 저장·재노출되지 않으므로 브라우저 인증 완료 후 연결 테스트를 실행하거나 새 로그인을 시작하세요.")
                            : Labels.t("settings.openCodexStatusPending",
                                    "기기 로그인 대기 중 ({0}). 아래 일회용 코드를 입력해 개인 계정 인증을 완료한 뒤 테스트를 실행하세요.", st);
                    statusBox.setAttribute("data-tone", "active");
                    break;
                case "test_required":
                    statusBox.textContent = Labels.t("settings.openCodexStatusTestRequired",
                            "재테스트 필요 (test_required). 승인이 차단되어 있으며 인증·모델 테스트를 다시 통과해야 합니다.");
                    statusBox.setAttribute("data-tone", "warn");
                    break;
                case "timeout":
                    statusBox.textContent = Labels.t("settings.openCodexStatusTimeout",
                            "인증 확인 시간이 초과되었습니다 (timeout). 승인은 차단되었으며, 로그인이 완료됐다면 '2. 인증·모델 테스트'로 상태를 다시 확인할 수 있습니다.");
                    statusBox.setAttribute("data-tone", "warn");
                    break;
                case "expired":
                    statusBox.textContent = Labels.t("settings.openCodexStatusExpired",
                            "인증이 만료되었습니다 (expired). 승인이 차단되었으며 연결을 해제한 뒤 기기 로그인을 다시 진행하세요.");
                    statusBox.setAttribute("data-tone", "error");
                    break;
                case "login_failed":
                    statusBox.textContent = Labels.t("settings.openCodexStatusLoginFailed",
                            "기기 로그인에 실패했습니다 (login_failed). 승인이 차단되었으며 계정 상태를 확인한 뒤 로그인을 다시 시작하세요.");
                    statusBox.setAttribute("data-tone", "error");
                    break;
                case "error":
                    statusBox.textContent = Labels.t("settings.openCodexStatusError",
                            "연결 오류 상태입니다 (error). 승인이 차단되었으며 프로필·컴패니언 설정을 확인한 뒤 테스트하거나 다시 로그인하세요.");
                    statusBox.setAttribute("data-tone", "error");
                    break;
                case "revoked":
                    statusBox.textContent = Labels.t("settings.openCodexStatusRevoked",
                            "open 구역 관리형 Codex 인증을 해제했습니다 ({0}).", st);
                    statusBox.setAttribute("data-tone", "neutral");
                    break;
                case "disconnected":
                default:
                    statusBox.textContent = Labels.t("settings.openCodexStatusDisconnected",
                            "미연결 상태입니다 (disconnected). 기기 로그인을 시작해 계정을 연결하세요.");
                    statusBox.setAttribute("data-tone", "neutral");
                    break;
            }
            syncButtons.run();
        };

        Runnable invalidateTest = () -> {
            if (syncingFields[0]) return;
            userEdited[0] = true;
            boolean wasReadyOrSelected = testedReady[0] || !selectedKey[0].isEmpty();
            testedReady[0] = false;
            clearEphemeralDevice.run();
            if (wasReadyOrSelected) {
                statusBox.textContent = Labels.t("settings.openCodexChangedBlocked",
                        "연결 정보가 변경되어 승인이 차단되었습니다. 변경된 값으로 인증·모델 테스트를 다시 통과하세요.");
                statusBox.setAttribute("data-tone", "warn");
            }
            syncButtons.run();
        };
        for (HTMLElement field : new HTMLElement[]{wsInput, seatInput, profileInput, modelInput}) {
            field.addEventListener("input", evt -> invalidateTest.run());
            field.addEventListener("change", evt -> invalidateTest.run());
        }

        Runnable[] renderSavedListRef = new Runnable[1];
        java.util.function.Consumer<JSONObject> selectConnection = conn -> {
            if (conn == null) return;
            String cWs = str(conn, "workspace_id").trim();
            String cSeat = str(conn, "seat_id").trim();
            String cProf = str(conn, "profile").trim();
            String cModel = str(conn, "model").trim();
            String cStatus = str(conn, "status").trim();
            selectedKey[0] = cWs + "|" + cSeat + "|" + cProf;
            userEdited[0] = false;
            syncingFields[0] = true;
            setFieldValue(wsInput, cWs);
            setFieldValue(seatInput, cSeat);
            setFieldValue(profileInput, cProf);
            setFieldValue(modelInput, cModel);
            syncingFields[0] = false;
            applyStatusDisplay.accept(cStatus, true);
            if (renderSavedListRef[0] != null) renderSavedListRef[0].run();
        };

        renderSavedListRef[0] = () -> {
            savedList.textContent = "";
            if (savedConnections.isEmpty()) {
                savedHint.textContent = Labels.t("settings.openCodexSavedEmpty",
                        "저장된 관리형 Codex 연결이 없습니다. 아래 필드를 입력해 새 연결을 시작하세요.");
                savedHint.removeAttribute("data-tone");
                return;
            }
            if (savedConnections.size() > 1 && selectedKey[0].isEmpty()) {
                savedHint.textContent = Labels.t("settings.openCodexMultiSelectPrompt",
                        "저장된 연결이 {0}건 있습니다. 임의 자동 선택을 방지하기 위해 관리할 연결을 아래에서 직접 선택하세요.",
                        String.valueOf(savedConnections.size()));
                savedHint.setAttribute("data-tone", "warn");
            } else {
                savedHint.textContent = Labels.t("settings.openCodexSavedCount",
                        "저장된 연결 {0}건 (항목을 클릭해 정확히 선택할 수 있습니다).",
                        String.valueOf(savedConnections.size()));
                savedHint.removeAttribute("data-tone");
            }
            for (JSONObject conn : savedConnections) {
                String cWs = str(conn, "workspace_id").trim();
                String cSeat = str(conn, "seat_id").trim();
                String cProf = str(conn, "profile").trim();
                String cModel = str(conn, "model").trim();
                String cStatus = str(conn, "status").trim();
                String k = cWs + "|" + cSeat + "|" + cProf;
                String label = cWs + " / " + cSeat + " · " + cProf + (cModel.isEmpty() ? "" : " (" + cModel + ")") + " [" + cStatus + "]";
                HTMLElement itemBtn = add(savedList, "button", label);
                itemBtn.setAttribute("type", "button");
                itemBtn.className = "open-codex-conn-chip" + (k.equals(selectedKey[0]) ? " is-selected" : "");
                itemBtn.setAttribute("data-conn-key", k);
                itemBtn.setAttribute("data-conn-status", cStatus);
                itemBtn.setAttribute("aria-pressed", k.equals(selectedKey[0]) ? "true" : "false");
                itemBtn.addEventListener("click", evt -> selectConnection.accept(conn));
            }
        };

        Runnable[] hydrateConnectionsRef = new Runnable[1];
        hydrateConnectionsRef[0] = () -> {
            Settings.currentGateway.listOpenCodex(raw -> {
                savedConnections.clear();
                JSONObject res = null;
                try {
                    JSONValue parsed = raw != null && !raw.trim().isEmpty() ? JSONParser.parseStrict(raw) : null;
                    if (parsed != null) res = parsed.isObject();
                } catch (Exception ignored) {
                    res = null;
                }
                if (res != null && res.get("connections") != null) {
                    for (JSONValue item : values(res, "connections")) {
                        if (item != null && item.isObject() != null) {
                            savedConnections.add(item.isObject());
                        }
                    }
                }
                // Match exact saved connection without arbitrary auto-selection when multiple exist
                String curKey = fieldValue(wsInput).trim() + "|" + fieldValue(seatInput).trim() + "|" + fieldValue(profileInput).trim();
                JSONObject exactMatch = null;
                for (JSONObject conn : savedConnections) {
                    String k = str(conn, "workspace_id").trim() + "|" + str(conn, "seat_id").trim() + "|" + str(conn, "profile").trim();
                    if (!selectedKey[0].isEmpty() && k.equals(selectedKey[0])) {
                        exactMatch = conn;
                        break;
                    }
                    if (!curKey.equals("||") && k.equals(curKey)) {
                        exactMatch = conn;
                    }
                }
                if (exactMatch != null) {
                    selectConnection.accept(exactMatch);
                } else if (savedConnections.size() == 1 && !userEdited[0] && fieldValue(seatInput).trim().isEmpty()) {
                    selectConnection.accept(savedConnections.get(0));
                } else {
                    if (savedConnections.size() > 1) {
                        selectedKey[0] = "";
                        testedReady[0] = false;
                        syncButtons.run();
                    }
                    renderSavedListRef[0].run();
                }
            });
        };
        refreshSavedBtn.addEventListener("click", evt -> hydrateConnectionsRef[0].run());

        java.util.function.Consumer<String> runAction = action -> {
            if (busy[0]) return;
            String ws = fieldValue(wsInput).trim();
            String seat = fieldValue(seatInput).trim();
            String prof = fieldValue(profileInput).trim();
            String mdl = fieldValue(modelInput).trim();
            if (ws.isEmpty() || seat.isEmpty() || prof.isEmpty() || mdl.isEmpty()) {
                statusBox.textContent = Labels.t("settings.openCodexRequired",
                        "workspace_id, seat_id, profile, model 네 필드를 모두 입력해 주세요.");
                statusBox.setAttribute("data-tone", "error");
                return;
            }
            if ("approve".equals(action) && !testedReady[0]) {
                statusBox.textContent = Labels.t("settings.openCodexTestFirst",
                        "승인 전 연결 테스트(인증 및 model/list 확인)를 먼저 통과해야 합니다.");
                statusBox.setAttribute("data-tone", "error");
                return;
            }
            clearEphemeralDevice.run();
            busy[0] = true;
            syncButtons.run();
            statusBox.textContent = Labels.t("settings.openCodexBusy", "요청을 처리하고 있습니다…");
            statusBox.removeAttribute("data-tone");

            JSONObject req = new JSONObject();
            req.put("action", new JSONString(action));
            req.put("workspace_id", new JSONString(ws));
            req.put("seat_id", new JSONString(seat));
            req.put("profile", new JSONString(prof));
            req.put("model", new JSONString(mdl));

            Settings.currentGateway.manageOpenCodex(req.toString(), raw -> {
                busy[0] = false;
                JSONObject res = null;
                try {
                    JSONValue parsed = raw != null && !raw.trim().isEmpty() ? JSONParser.parseStrict(raw) : null;
                    if (parsed != null) res = parsed.isObject();
                } catch (Exception ignored) {
                    res = null;
                }
                String errCode = res == null ? "" : str(res, "error").trim();
                String st = res == null ? "" : str(res, "status").trim();
                boolean expected = ("login".equals(action) && "pending".equals(st))
                        || ("test".equals(action) && ("ready".equals(st) || "approved".equals(st)))
                        || ("approve".equals(action) && "approved".equals(st))
                        || ("revoke".equals(action) && "revoked".equals(st));
                if (!expected || !errCode.isEmpty()) {
                    testedReady[0] = false;
                    clearEphemeralDevice.run();
                    String safeCode = errCode.matches("codex_[a-z_]+") ? errCode : "codex_request_failed";
                    switch (safeCode) {
                        case "codex_account_unavailable":
                            statusBox.textContent = Labels.t("settings.openCodexHintAccountUnavailable",
                                    "계정 정보를 조회할 수 없습니다 ({0}). 잠시 후 '2. 인증·모델 테스트'를 다시 실행하거나 계정 로그인 상태를 확인하세요.", safeCode);
                            break;
                        case "codex_model_unsupported":
                            statusBox.textContent = Labels.t("settings.openCodexHintModel", "이 계정에서 사용할 수 있는 모델을 프로필과 컴패니언에 동일하게 지정하세요. ({0})", safeCode);
                            break;
                        case "codex_domain_denied":
                            statusBox.textContent = Labels.t("settings.openCodexHintDomain", "허용 도메인에 chatgpt.com과 필요한 공개 조사 출처를 지정하세요. ({0})", safeCode);
                            break;
                        case "codex_auth_unsupported":
                            statusBox.textContent = Labels.t("settings.openCodexHintUnsupported", "기기 로그인과 도구 격리를 지원하는 공식 Codex를 사용하거나 별도 Responses 프로필을 선택하세요. ({0})", safeCode);
                            break;
                        case "codex_auth_expired":
                            statusBox.textContent = Labels.t("settings.openCodexHintExpired", "인증이 만료됐습니다. 연결을 해제하고 다시 로그인하세요. ({0})", safeCode);
                            break;
                        case "codex_subscription_missing":
                            statusBox.textContent = Labels.t("settings.openCodexHintMissing", "이 범위에 연결된 계정이 없습니다. 기기 로그인을 시작하세요. ({0})", safeCode);
                            break;
                        case "codex_auth_revoked":
                            statusBox.textContent = Labels.t("settings.openCodexHintRevoked", "해제된 연결입니다. 다시 사용하려면 기기 로그인과 승인을 진행하세요. ({0})", safeCode);
                            break;
                        case "codex_login_pending":
                            statusBox.textContent = Labels.t("settings.openCodexHintPending", "로그인 또는 실행이 끝난 뒤 다시 테스트하세요. ({0})", safeCode);
                            break;
                        case "codex_runtime_unavailable":
                            statusBox.textContent = Labels.t("settings.openCodexHintRuntime", "Codex 실행기의 설치와 활성 상태를 확인하세요. ({0})", safeCode);
                            break;
                        default:
                            if ("timeout".equals(st) || "test_required".equals(st) || "expired".equals(st) || "login_failed".equals(st) || "error".equals(st)) {
                                applyStatusDisplay.accept(st, false);
                                return;
                            }
                            statusBox.textContent = Labels.t("settings.openCodexError",
                                    "요청을 완료하지 못했습니다 ({0}). 프로필 저장·컴패니언 할당·권한 상태를 확인해 주세요.", safeCode);
                    }
                    statusBox.setAttribute("data-tone", "error");
                    syncButtons.run();
                    return;
                }

                selectedKey[0] = ws + "|" + seat + "|" + prof;
                userEdited[0] = false;
                if ("login".equals(action)) {
                    testedReady[0] = false;
                    String verifyUrl = str(res, "verification_url").trim();
                    String userCode = str(res, "user_code").trim();
                    statusBox.textContent = Labels.t("settings.openCodexStatusPending",
                            "기기 로그인 대기 중 ({0}). 아래 일회용 코드를 입력해 개인 계정 인증을 완료한 뒤 테스트를 실행하세요.",
                            st.isEmpty() ? "pending" : st);
                    statusBox.setAttribute("data-tone", "active");
                    if (!verifyUrl.isEmpty() || !userCode.isEmpty()) {
                        deviceBox.textContent = "";
                        add(deviceBox, "p", Labels.t("settings.openCodexDeviceNotice",
                                "일회용 사용자 기기 코드 (임시 표시 — 저장·기록되지 않으며 테스트·해제 시 즉시 지워집니다)")).className = "panel-sub";
                        if (!userCode.isEmpty()) {
                            HTMLElement codeRow = add(deviceBox, "p", "");
                            add(codeRow, "strong", Labels.t("settings.openCodexUserCode", "일회용 코드: "));
                            HTMLElement codeEl = add(codeRow, "code", userCode);
                            codeEl.id = "open-codex-user-code";
                        }
                        if ("https://auth.openai.com/codex/device".equals(verifyUrl)) {
                            HTMLElement linkRow = add(deviceBox, "p", "");
                            HTMLElement a = add(linkRow, "a", verifyUrl);
                            a.id = "open-codex-verification-link";
                            a.setAttribute("href", verifyUrl);
                            a.setAttribute("target", "_blank");
                            a.setAttribute("rel", "noopener noreferrer");
                        }
                        deviceBox.removeAttribute("hidden");
                        String shown = deviceBox.textContent;
                        DomGlobal.setTimeout(ignored -> {
                            if (shown.equals(deviceBox.textContent)) clearEphemeralDevice.run();
                        }, 600000);
                    }
                } else if ("test".equals(action) && !"approved".equals(st)) {
                    clearEphemeralDevice.run();
                    testedReady[0] = "ready".equals(st);
                    if (testedReady[0]) {
                        statusBox.textContent = Labels.t("settings.openCodexStatusReady",
                                "인증 및 model/list 확인 완료 (ready). 이제 승인을 진행할 수 있습니다.");
                        statusBox.setAttribute("data-tone", "done");
                    } else {
                        statusBox.textContent = Labels.t("settings.openCodexStatusNotReady",
                                "연결 준비 상태가 아닙니다 ({0}). 로그인을 완료한 뒤 다시 테스트하세요.", st.isEmpty() ? "pending" : st);
                        statusBox.setAttribute("data-tone", "error");
                    }
                } else if ("approved".equals(st)) {
                    clearEphemeralDevice.run();
                    testedReady[0] = false;
                    statusBox.textContent = Labels.t("settings.openCodexStatusApproved",
                            "open 구역 관리형 Codex 인증을 승인했습니다 ({0}).", st.isEmpty() ? "approved" : st);
                    statusBox.setAttribute("data-tone", "done");
                } else if ("revoke".equals(action)) {
                    clearEphemeralDevice.run();
                    testedReady[0] = false;
                    statusBox.textContent = Labels.t("settings.openCodexStatusRevoked",
                            "open 구역 관리형 Codex 인증을 해제했습니다 ({0}).", st.isEmpty() ? "revoked" : st);
                    statusBox.setAttribute("data-tone", "neutral");
                }
                syncButtons.run();
            });
        };

        HTMLElement loginBtn = actionWithIcon(actions, Labels.t("settings.openCodexLoginBtn", "1. 기기 로그인 시작"),
                () -> runAction.accept("login"), false, Icons.KEY, false);
        loginBtn.id = "open-codex-login-btn";
        HTMLElement testBtn = actionWithIcon(actions, Labels.t("settings.openCodexTestBtn", "2. 인증·모델 테스트"),
                () -> runAction.accept("test"), false, Icons.WAVE_PULSE, false);
        testBtn.id = "open-codex-test-btn";
        HTMLElement approveBtn = actionWithIcon(actions, Labels.t("settings.openCodexApproveBtn", "3. 승인"),
                () -> runAction.accept("approve"), true, Icons.SHIELD_CHECK, false);
        approveBtn.id = "open-codex-approve-btn";
        approveBtnRef[0] = approveBtn;
        HTMLElement revokeBtn = actionWithIcon(actions, Labels.t("settings.openCodexRevokeBtn", "연결 해제"),
                () -> runAction.accept("revoke"), false, Icons.BAN, false);
        revokeBtn.id = "open-codex-revoke-btn";

        allBtns[0] = loginBtn;
        allBtns[1] = testBtn;
        allBtns[2] = approveBtn;
        allBtns[3] = revokeBtn;
        syncButtons.run();
        hydrateConnectionsRef[0].run();
    }

}
