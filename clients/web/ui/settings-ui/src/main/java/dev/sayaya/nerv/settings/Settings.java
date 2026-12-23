package dev.sayaya.nerv.settings;

import com.google.gwt.core.client.EntryPoint;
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

public class Settings implements EntryPoint {
    private String lastDoctorJson = "";
    private boolean doctorLoading = false;
    private String activeTab = "";

    @Override
    public void onModuleLoad() {
        Host.register("settings", this::render);
    }

    private void render(String source, String detail) {
        JSONObject payload = parse(source);
        boolean canManage = bool(payload, "can_manage");
        boolean isManagerSession = bool(payload, "is_manager_session");

        panel("settings-crumb", () -> {
            HTMLElement crumb = add(root(), "nav", "");
            crumb.className = "depth-crumb";
            crumb.setAttribute("aria-label", Labels.t("settings.s050", "설정 화면 경로"));
            HTMLElement backBtn = add(crumb, "md-text-button", Labels.t("settings.s051", "이전 운영 화면으로 돌아가기"));
            backBtn.className = "crumb-back";
            Icons.slot(backBtn, "icon", Icons.ARROW_LEFT);
            backBtn.addEventListener("click", evt -> Host.goBack());
        }, "crumb");

        String zoneStr = str(payload, "zone");
        String tierStr = str(payload, "deployment_tier");

        String wsScopeId = str(payload, "workspace_id");
        if (!wsScopeId.isEmpty()) {
            boolean canAdminWs = canManage || "admin".equals(str(payload, "workspace_role"));
            panel("settings-ws-scope", () -> {
                HTMLElement scopeBanner = card("WORKSPACE SCOPE",
                        wsScopeId + " " + Labels.t("settings.wsSettingsSuffix", "워크스페이스 설정"),
                        Labels.t("auth.workspace", "워크스페이스"));
                add(scopeBanner, "p", Labels.t("settings.wsScopeDesc",
                        "현재 선택한 워크스페이스의 연결 자원, 원격 노드 페어링, 멤버 역할을 관리합니다. 런타임 정책·엔드포인트·Vault·클러스터 업데이트 등 노드 전역 설정은 '노드 관리'에서 변경할 수 있습니다."));
                if (bool(payload, "node_admin")) {
                    HTMLElement foot = add(scopeBanner, "footer", "");
                    action(foot, Labels.t("auth.node", "노드 관리"), Host::openNodeSettings, true).id = "open-node-settings";
                }
                if ("admin".equals(str(payload, "workspace_role"))) renderMembershipForm(payload);
            }, fields(payload, "workspace_id", "workspace_role", "node_admin", "issuer"));
            if (canAdminWs) {
                panel("settings-ws-resources", () -> renderWorkspaceConfigPanel(wsScopeId), "ws-res", wsScopeId, canAdminWs);
                panel("settings-ws-peers", () -> renderPeerPairingPanel(wsScopeId), "ws-peers", wsScopeId, canAdminWs);
            }
            panel("settings-display", () -> renderDisplayPreferencesPanel(zoneStr, tierStr), zoneStr, tierStr);
            Host.syncPreferenceControls();
            return;
        }
        if (!canManage) {
            panel("settings-viewer", () -> {
                HTMLElement note = card("VIEWER SESSION", Labels.t("settings.s001", "런타임 설정 및 환경 진단 권한 안내"), Labels.t("settings.s002", "열람 전용"));
                fieldWithIcon(note, Labels.t("settings.s003", "현재 접속 구역"), zoneStr, Icons.GLOBE);
                fieldWithIcon(note, Labels.t("settings.s004", "배포 보안 등급"), tierStr, Icons.LOCK);
                add(note, "p", Labels.t("settings.s005", "언어 및 테마 설정은 모든 세션에서 즉시 변경할 수 있습니다. 런타임 구성 편집과 시스템 환경 진단은 관리자 토큰 세션에서만 허용됩니다."));
                if (isManagerSession) {
                    HTMLElement foot = add(note, "footer", "");
                    actionWithIcon(foot, Labels.t("settings.s052", "Secure 관리자 구역으로 전환"),
                            () -> Host.switchZone("secure"), true, Icons.SHIELD_CHECK_SOLID, false).id = "switch-secure-settings-btn";
                }
            }, zoneStr, tierStr, isManagerSession);
            panel("settings-display", () -> renderDisplayPreferencesPanel(zoneStr, tierStr), zoneStr, tierStr);
            Host.syncPreferenceControls();
            return;
        }

        if (activeTab.isEmpty()) {
            activeTab = loadInitialSettingsTab();
        }
        panel("settings-tabs", this::renderCategoryTabs, "tabs", activeTab);
        panel("settings-doctor", this::renderDoctorPanel, "doctor", canManage);
        panel("settings-runtime", () -> renderRuntimeConfigEditor(payload),
                fields(payload, "config_path", "persisted_tier", "deployment_tier", "scheduler", "repos", "vaults", "integrations", "endpoints", "workspace_id"));
        panel("settings-workspaces", () -> renderWorkspaceConfigPanel(""), "ws", canManage);
        panel("settings-peers", () -> renderPeerPairingPanel(""), "peers", canManage);
        panel("settings-cluster-upgrade", this::renderClusterUpgradePanel, "cluster-upgrade", canManage);
        panel("settings-access", this::renderAccessAndIdentityPanel, "access", canManage);
        panel("settings-display", () -> renderDisplayPreferencesPanel(zoneStr, tierStr), zoneStr, tierStr);
        Host.syncPreferenceControls();
        applySettingsTabVisibility(activeTab);
    }

    private void renderCategoryTabs() {
        HTMLElement nav = add(root(), "nav", "");
        nav.id = "settings-category-tabs";
        nav.className = "settings-category-tabs";
        nav.setAttribute("role", "tablist");
        nav.setAttribute("aria-label", Labels.t("settings.tabsAria", "설정 카테고리"));
        HTMLElement chipSet = add(nav, "md-chip-set", "");
        String[][] tabs = new String[][]{
                {"core", Labels.t("settings.tabCore", "노드 상태 · 핵심 정책")},
                {"resources", Labels.t("settings.tabResources", "워크스페이스 · 운영 자원")},
                {"cluster", Labels.t("settings.tabCluster", "클러스터 · 원격 협업")},
                {"access", Labels.t("settings.tabAccess", "접근 제어 · 개인 환경")}
        };
        for (String[] tab : tabs) {
            final String tabId = tab[0];
            HTMLElement chip = add(chipSet, "md-filter-chip", "");
            chip.id = "settings-tab-" + tabId;
            chip.setAttribute("role", "tab");
            chip.setAttribute("data-tab", tabId);
            chip.setAttribute("label", tab[1]);
            setChipSelected(chip, tabId.equals(activeTab));
            chip.addEventListener("click", evt -> {
                activeTab = tabId;
                saveSettingsTab(tabId);
                applySettingsTabVisibility(tabId);
            });
        }
    }

    private static void setChipSelected(HTMLElement chip, boolean selected) {
        jsinterop.base.Js.asPropertyMap(chip).set("selected", selected);
        if (selected) {
            chip.setAttribute("selected", "");
            chip.setAttribute("aria-selected", "true");
        } else {
            chip.removeAttribute("selected");
            chip.setAttribute("aria-selected", "false");
        }
    }

    private static native String loadInitialSettingsTab() /*-{
        var valid = {core: true, resources: true, cluster: true, access: true};
        try {
            var hash = ($wnd.location && $wnd.location.hash || "").replace(/^#/, "").trim();
            if (valid[hash]) return hash;
        } catch (e) {}
        try {
            var saved = $wnd.sessionStorage && $wnd.sessionStorage.getItem("nerv.settings.tab");
            if (valid[saved]) return saved;
        } catch (e) {}
        return "core";
    }-*/;

    private static native void saveSettingsTab(String tab) /*-{
        try {
            if ($wnd.sessionStorage) $wnd.sessionStorage.setItem("nerv.settings.tab", tab);
        } catch (e) {}
        try {
            if ($wnd.history && $wnd.history.replaceState && $wnd.location) {
                $wnd.history.replaceState(null, "", $wnd.location.pathname + $wnd.location.search + "#" + tab);
            }
        } catch (e) {}
    }-*/;

    private static native void applySettingsTabVisibility(String tab) /*-{
        var active = tab || "core";
        var tabsEl = $doc.getElementById("settings-category-tabs");
        if (tabsEl) {
            var chips = tabsEl.querySelectorAll("md-filter-chip[data-tab]");
            for (var i = 0; i < chips.length; i++) {
                var c = chips[i];
                var on = c.getAttribute("data-tab") === active;
                c.selected = on;
                c.setAttribute("aria-selected", on ? "true" : "false");
                if (on) c.setAttribute("selected", ""); else c.removeAttribute("selected");
            }
        }
        var map = {
            "settings-doctor": ["core"],
            "settings-runtime": ["core", "resources"],
            "settings-workspaces": ["resources"],
            "settings-peers": ["cluster"],
            "settings-cluster-upgrade": ["cluster"],
            "settings-access": ["access"],
            "settings-display": ["access"]
        };
        var hosts = $doc.querySelectorAll("[data-panel-key]");
        for (var j = 0; j < hosts.length; j++) {
            var h = hosts[j];
            var pid = h.getAttribute("data-panel-key");
            if (map[pid]) {
                var show = map[pid].indexOf(active) >= 0;
                h.hidden = !show;
                if (pid === "settings-runtime") {
                    var ed = h.classList && h.classList.contains("settings-editor-panel") ? h : h.querySelector(".settings-editor-panel");
                    if (ed) ed.setAttribute("data-tab-view", active);
                }
            }
        }
    }-*/;

    private void renderMembershipForm(JSONObject payload) {
        HTMLElement card = add(root(), "section", "");
        card.className = "flow-panel access-panel";
        HTMLElement header = add(card, "header", "");
        header.className = "panel-head";
        HTMLElement titles = add(header, "div", "");
        add(titles, "p", "WORKSPACE ACCESS").className = "eyebrow";
        add(titles, "h3", str(payload, "workspace_id") + " - " + Labels.t("auth.workspaceRoles", "워크스페이스별 역할"));
        HTMLElement form = add(card, "form", "");
        form.className = "user-form-grid";
        form.id = "workspace-membership";
        HTMLElement provider = add(form, "md-outlined-select", "");
        provider.id = "membership-provider";
        provider.setAttribute("label", Labels.t("auth.identity", "로그인 방식"));
        addMdOption(provider, "urn:nerv:local", Labels.t("auth.local", "로컬 계정"), true);
        String issuer = str(payload, "issuer");
        if (!issuer.isEmpty()) addMdOption(provider, issuer, "SSO", false);
        HTMLElement subj = add(form, "md-outlined-text-field", "");
        subj.id = "membership-subject";
        subj.setAttribute("label", Labels.t("auth.subject", "사용자 ID"));
        subj.setAttribute("placeholder", Labels.t("settings.userSubjPlaceholder", "예: alice@acme.example"));
        subj.setAttribute("required", "");
        HTMLElement role = add(form, "md-outlined-select", "");
        role.id = "membership-role";
        role.setAttribute("label", Labels.t("auth.role", "역할"));
        boolean firstRole = true;
        for (String key : new String[]{"viewer", "operator", "admin"}) {
            addMdOption(role, key, Labels.t("auth." + key, key), firstRole);
            firstRole = false;
        }
        addMdOption(role, "", Labels.t("auth.noAccess", "접근 없음"), false);
        HTMLElement status = add(form, "output", "");
        status.id = "membership-status";
        status.className = "panel-sub form-span-full";
        HTMLElement actions = add(form, "div", "");
        actions.className = "form-actions access-form-actions";
        HTMLElement submit = add(actions, "md-filled-button", Labels.t("auth.save", "권한 저장"));
        submit.setAttribute("type", "submit");
        Host.manageUsers();
    }

    private void renderWorkspaceConfigPanel(String scopedWorkspaceId) {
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
        HTMLElement wsId = workspaceField(wsForm, "workspace-id", "input", Labels.t("settings.wsIdLabel", "ID (선택 - 비워두면 자동 생성)"));
        wsId.setAttribute("placeholder", Labels.t("settings.wsIdPlaceholder", "예: payments (비워두면 자동 생성)"));
        if (isScoped) {
            setFieldValue(wsId, scopedWorkspaceId.trim());
            wsId.setAttribute("readonly", "");
        }
        HTMLElement wsName = workspaceField(wsForm, "workspace-name", "input", Labels.t("auth.workspaceName", "이름"));
        wsName.setAttribute("placeholder", "예: 결제 서비스 팀");
        wsName.setAttribute("required", "");
        HTMLElement wsDesc = workspaceField(wsForm, "workspace-description", "textarea", Labels.t("auth.workspaceDescription", "워크스페이스 설명"));
        wsDesc.setAttribute("rows", "3");
        wsDesc.setAttribute("placeholder", Labels.t("settings.wsDescPlaceholder", "예: 결제 서비스 팀이 사용하는 저장소와 에이전트 운영 범위"));
        if (wsDesc.parentElement != null) wsDesc.parentElement.classList.add("form-span-full");
        HTMLElement wsRepos = add(wsForm, "fieldset", "");
        wsRepos.id = "workspace-repos";
        add(wsRepos, "legend", Labels.t("auth.repositories", "포함 저장소"));
        add(wsRepos, "div", "");
        HTMLElement wsSeats = add(wsForm, "fieldset", "");
        wsSeats.id = "workspace-seats";
        add(wsSeats, "legend", Labels.t("menu.seats", "컴패니언"));
        add(wsSeats, "div", "");
        HTMLElement wsConns = add(wsForm, "fieldset", "");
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
            Host.manageUsers();
        }
    }

    private void renderAccessAndIdentityPanel() {
        HTMLElement access = add(root(), "section", "");
        access.className = "flow-panel access-panel";
        HTMLElement header = add(access, "header", "");
        header.className = "panel-head";
        HTMLElement accessTitles = add(header, "div", "");
        add(accessTitles, "p", "ACCESS & IDENTITY").className = "eyebrow";
        add(accessTitles, "h3", Labels.t("auth.access", "사용자 및 로그인"));
        HTMLElement headerRight = add(header, "div", "");
        headerRight.className = "access-head-actions";
        add(headerRight, "span", "").id = "user-issuer";
        actionWithIcon(headerRight, Labels.t("auth.users", "사용자 목록 새로고침"), Host::manageUsers, false, Icons.USERS, false).id = "manage-users";

        HTMLElement userList = add(access, "ul", "");
        userList.id = "user-list";

        HTMLElement recovery = add(access, "output", "");
        recovery.id = "recovery-output";
        recovery.className = "recovery-banner";

        HTMLElement form = add(access, "form", "");
        form.id = "user-form";
        form.className = "user-form-grid";

        HTMLElement typeSelect = add(form, "md-outlined-select", "");
        typeSelect.id = "user-type";
        typeSelect.setAttribute("label", Labels.t("auth.identity", "로그인 방식"));
        addMdOption(typeSelect, "local", Labels.t("auth.local", "로컬 계정"), true);
        addMdOption(typeSelect, "sso", "SSO", false);

        HTMLElement subjInput = add(form, "md-outlined-text-field", "");
        subjInput.id = "user-subject";
        subjInput.setAttribute("label", Labels.t("auth.subject", "사용자 ID"));
        subjInput.setAttribute("maxlength", "255");
        subjInput.setAttribute("placeholder", Labels.t("settings.userSubjPlaceholder", "예: alice@acme.example"));
        subjInput.setAttribute("required", "required");

        HTMLElement roleSelect = add(form, "md-outlined-select", "");
        roleSelect.id = "user-role";
        roleSelect.setAttribute("label", Labels.t("auth.role", "역할"));
        addMdOption(roleSelect, "member", Labels.t("auth.member", "워크스페이스 구성원"), true);
        addMdOption(roleSelect, "viewer", Labels.t("auth.viewer", "조회자"), false);
        addMdOption(roleSelect, "operator", Labels.t("auth.operator", "운영자"), false);
        addMdOption(roleSelect, "admin", Labels.t("auth.admin", "관리자"), false);

        HTMLElement scopeSelect = add(form, "md-outlined-select", "");
        scopeSelect.id = "user-scope";
        scopeSelect.setAttribute("label", Labels.t("auth.scope", "접근 범위"));
        addMdOption(scopeSelect, "open", "open", true);
        addMdOption(scopeSelect, "secure", "secure + open", false);

        HTMLElement workspaceRoles = add(form, "fieldset", "");
        workspaceRoles.id = "user-workspaces";
        add(workspaceRoles, "legend", Labels.t("auth.workspaceRoles", "워크스페이스별 역할"));
        add(workspaceRoles, "div", "");

        HTMLElement seatOwners = add(form, "fieldset", "");
        seatOwners.id = "seat-owners";
        add(seatOwners, "legend", Labels.t("auth.managedSeats", "원격 요청 승인 컴패니언"));
        add(seatOwners, "div", "");

        HTMLElement userErr = add(form, "p", "");
        userErr.id = "user-error";
        userErr.setAttribute("role", "alert");

        HTMLElement formActions = add(form, "div", "");
        formActions.className = "form-actions access-form-actions";
        HTMLElement saveBtn = add(formActions, "md-filled-button", Labels.t("auth.save", "권한 저장"));
        saveBtn.setAttribute("type", "submit");

        HTMLElement oidcPanel = add(access, "details", "");
        oidcPanel.id = "oidc-panel";
        oidcPanel.className = "rel-advanced oidc-inline-panel";
        HTMLElement oidcSum = add(oidcPanel, "summary", "");
        oidcSum.id = "configure-oidc";
        oidcSum.className = "rel-advanced-summary";
        Icons.inline(oidcSum, Icons.KEY);
        add(oidcSum, "span", Labels.t("auth.provider", "OIDC (SSO) 공급자 설정"));
        oidcPanel.addEventListener("toggle", evt -> {
            if (oidcPanel.hasAttribute("open")) Host.configureOIDC();
        });

        HTMLElement oidcStatus = add(oidcPanel, "p", "");
        oidcStatus.id = "oidc-status";
        oidcStatus.className = "panel-sub";
        oidcStatus.setAttribute("role", "status");

        HTMLElement oidcForm = add(oidcPanel, "form", "");
        oidcForm.id = "oidc-form";
        oidcForm.className = "form-grid";
        HTMLElement oidcIssuer = add(oidcForm, "md-outlined-text-field", "");
        oidcIssuer.id = "oidc-issuer";
        oidcIssuer.className = "form-span-full";
        oidcIssuer.setAttribute("label", "Issuer URL");
        oidcIssuer.setAttribute("required", "required");

        HTMLElement oidcClient = add(oidcForm, "md-outlined-text-field", "");
        oidcClient.id = "oidc-client";
        oidcClient.setAttribute("label", "Client ID");
        oidcClient.setAttribute("required", "required");

        HTMLElement oidcCallback = add(oidcForm, "md-outlined-text-field", "");
        oidcCallback.id = "oidc-callback";
        oidcCallback.setAttribute("label", Labels.t("settings.oidcCallbackLabel", "Callback URL (선택 - 비워두면 자동 설정)"));

        HTMLElement oidcSecret = add(oidcForm, "md-outlined-text-field", "");
        oidcSecret.id = "oidc-secret";
        oidcSecret.className = "form-span-full";
        oidcSecret.setAttribute("label", "Client secret");
        oidcSecret.setAttribute("type", "password");
        oidcSecret.setAttribute("autocomplete", "new-password");

        HTMLElement keepLabel = add(oidcForm, "label", "");
        keepLabel.className = "dialog-check form-span-full";
        HTMLElement keepInput = add(keepLabel, "md-switch", "");
        keepInput.id = "keep-secret";
        add(keepLabel, "span", Labels.t("auth.keepSecret", "저장된 시크릿 유지"));

        HTMLElement oidcActions = add(oidcForm, "div", "");
        oidcActions.className = "form-actions form-span-full";
        HTMLElement oidcSave = add(oidcActions, "md-filled-button", Labels.t("auth.saveProvider", "공급자 저장"));
        oidcSave.id = "oidc-save";
        oidcSave.setAttribute("type", "submit");

        Host.manageUsers();
    }

    private static void addMdOption(HTMLElement select, String value, String text, boolean selected) {
        HTMLElement opt = add(select, "md-select-option", "");
        opt.setAttribute("value", value == null ? "" : value);
        if (selected) {
            opt.setAttribute("selected", "");
            jsinterop.base.Js.asPropertyMap(opt).set("selected", true);
        }
        add(opt, "div", text == null ? "" : text).setAttribute("slot", "headline");
    }

    private static boolean isSwitchSelected(HTMLElement sw) {
        Object v = jsinterop.base.Js.asPropertyMap(sw).get("selected");
        if (v instanceof Boolean) return (Boolean) v;
        return sw.hasAttribute("selected");
    }

    private static void setSwitchSelected(HTMLElement sw, boolean on) {
        jsinterop.base.Js.asPropertyMap(sw).set("selected", on);
        if (on) sw.setAttribute("selected", "");
        else sw.removeAttribute("selected");
    }

    private HTMLElement workspaceField(HTMLElement form, String id, String tag, String caption) {
        HTMLElement label = add(form, "label", "");
        add(label, "span", caption);
        HTMLElement field = add(label, tag, "");
        field.id = id;
        return field;
    }

    private void renderDisplayPreferencesPanel(String zone, String tier) {
        HTMLElement panel = add(root(), "section", "");
        panel.className = "flow-panel prefs-panel";
        HTMLElement head = add(panel, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        add(titles, "p", "DISPLAY PREFERENCES").className = "eyebrow";
        add(titles, "h3", Labels.t("settings.s006", "화면 표시 언어 및 관제실 테마"));
        add(head, "span", Labels.t("settings.s007", "브라우저에 자동 저장되며 상단 툴바는 보안 구역 전환에만 집중합니다")).className = "panel-sub";

        HTMLElement grid = add(panel, "div", "");
        grid.className = "prefs-controls-row";

        HTMLElement langSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        langSelect.id = "lang";
        langSelect.className = "lang-select";
        langSelect.setAttribute("label", Labels.t("settings.s008", "표시 언어"));
        Icons.slot(langSelect, "leading-icon", Icons.GLOBE);
        String curLang = Host.getLang();
        appendOption(langSelect, "ko", "한국어", !"en".equals(curLang));
        appendOption(langSelect, "en", "English", "en".equals(curLang));
        langSelect.addEventListener("change", evt -> Host.setLang(fieldValue(langSelect)));
        grid.appendChild(langSelect);

        HTMLElement themeWrap = add(grid, "div", "");
        themeWrap.className = "theme-control-box";
        HTMLElement themeBtn = (HTMLElement) DomGlobal.document.createElement("md-icon-button");
        themeBtn.id = "theme";
        themeBtn.className = "theme-toggle";
        themeBtn.setAttribute("type", "button");
        HTMLElement themeTip = (HTMLElement) DomGlobal.document.createElement("md-tooltip");
        themeTip.id = "theme-tip";
        themeTip.setAttribute("for", "theme");
        themeTip.setAttribute("variant", "plain");
        themeTip.setAttribute("position", "bottom");
        HTMLElement themeDesc = add(themeWrap, "span", "");
        themeDesc.className = "theme-mode-label";
        Runnable updateThemeDesc = () -> {
            boolean dark = "dark".equals(Host.getTheme());
            themeDesc.textContent = dark
                    ? Labels.t("settings.s009", "현재 테마: 다크 관제실 팔레트")
                    : Labels.t("settings.s010", "현재 테마: 라이트 슬레이트 팔레트");
        };
        updateThemeDesc.run();
        themeBtn.addEventListener("click", evt -> {
            Host.toggleTheme();
            updateThemeDesc.run();
        });
        themeWrap.insertBefore(themeTip, themeDesc);
        themeWrap.insertBefore(themeBtn, themeTip);

        HTMLElement scanlineWrap = add(grid, "label", "");
        scanlineWrap.className = "theme-control-box scanline-control-box";
        HTMLElement scanlineToggle = add(scanlineWrap, "md-switch", "");
        scanlineToggle.id = "scanline-toggle";
        scanlineToggle.className = "scanline-switch";
        setSwitchSelected(scanlineToggle, Host.getScanline());
        HTMLElement scanlineDesc = add(scanlineWrap, "span", "");
        scanlineDesc.className = "theme-mode-label";
        Runnable updateScanlineDesc = () -> {
            boolean on = isSwitchSelected(scanlineToggle);
            scanlineDesc.textContent = on
                    ? Labels.t("settings.scanlineOn", "HUD 스캔라인: 표시")
                    : Labels.t("settings.scanlineOff", "HUD 스캔라인: 숨김");
        };
        updateScanlineDesc.run();
        scanlineToggle.addEventListener("change", evt -> {
            Host.setScanline(isSwitchSelected(scanlineToggle));
            updateScanlineDesc.run();
        });

        HTMLElement scopeBox = add(grid, "div", "");
        scopeBox.className = "inbox-summary-cell";
        HTMLElement scopeLbl = add(scopeBox, "span", "");
        Icons.inline(scopeLbl, Icons.SHIELD_CHECK);
        scopeLbl.appendChild(DomGlobal.document.createTextNode(Labels.t("settings.s011", "활성 보안 구역 / 등급")));
        add(scopeBox, "strong", (zone.isEmpty() ? Host.currentZone() : zone) + (tier.isEmpty() ? "" : " (" + tier + ")"));

        Host.syncPreferenceControls();
    }

    private void renderDoctorPanel() {
        HTMLElement panel = add(root(), "section", "");
        panel.className = "flow-panel doctor-panel";
        HTMLElement head = add(panel, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        add(titles, "p", "SYSTEM DOCTOR").className = "eyebrow";
        add(titles, "h3", Labels.t("settings.s012", "시스템 환경 진단 (nerv doctor)"));

        HTMLElement body = add(panel, "div", "");
        body.className = "doctor-body";

        Runnable runProbe = () -> {
            if (doctorLoading) return;
            doctorLoading = true;
            body.textContent = "";
            add(body, "p", Labels.t("settings.s013", "커널 샌드박스, CLI 하네스 4종, Vault, 커넥터 상태를 점검하는 중…"));
            Host.runDoctor(jsonStr -> {
                doctorLoading = false;
                lastDoctorJson = jsonStr == null ? "" : jsonStr;
                populateDoctorBody(body, lastDoctorJson);
            });
        };

        HTMLElement runBtn = actionWithIcon(head, Labels.t("settings.s014", "진단 실행"), runProbe, false, Icons.ARROWS_ROTATE, false);
        runBtn.id = "run-doctor-btn";

        if (lastDoctorJson.isEmpty()) {
            runProbe.run();
        } else {
            populateDoctorBody(body, lastDoctorJson);
        }
    }

    private void populateDoctorBody(HTMLElement body, String jsonStr) {
        body.textContent = "";
        if (jsonStr == null || jsonStr.isEmpty() || "{}".equals(jsonStr)) {
            add(body, "p", Labels.t("settings.s015", "진단 결과가 아직 없습니다. 상단의 진단 실행 버튼을 누르세요."));
            return;
        }
        JSONObject rep = parse(jsonStr);
        if (rep == null) return;

        boolean overall = bool(rep, "overall_passed");
        boolean tierPassed = bool(rep, "tier_passed");
        JSONObject sb = obj(rep, "sandbox");
        boolean sbPassed = sb != null && bool(sb, "passed");

        HTMLElement strip = add(body, "div", "");
        strip.className = "inbox-summary-grid kpi-strip";
        doctorSummaryCell(strip, Labels.t("settings.s016", "종합 판정"),
                overall ? Labels.t("settings.s017", "정상 통과") : Labels.t("settings.s018", "점검 필요"),
                overall ? Icons.CIRCLE_CHECK_SOLID : Icons.TRIANGLE_EXCLAMATION_SOLID);
        doctorSummaryCell(strip, Labels.t("settings.s004", "배포 보안 등급"),
                str(rep, "deployment_tier") + " (" + str(rep, "tier_mode") + " / " + (tierPassed ? "OK" : "FAIL") + ")",
                tierPassed ? Icons.SHIELD_CHECK_SOLID : Icons.TRIANGLE_EXCLAMATION_SOLID);
        if (sb != null) {
            doctorSummaryCell(strip, Labels.t("settings.s019", "OS 커널 샌드박스"),
                    str(sb, "tool") + " — " + str(sb, "detail"),
                    sbPassed ? Icons.LOCK : Icons.TRIANGLE_EXCLAMATION_SOLID);
        }

        for (JSONValue vv : values(rep, "tier_violations")) {
            if (vv.isString() != null) {
                HTMLElement warn = add(body, "div", "");
                warn.className = "doc-drift-alert";
                Icons.inline(warn, Icons.TRIANGLE_EXCLAMATION_SOLID);
                warn.appendChild(DomGlobal.document.createTextNode(vv.isString().stringValue()));
            }
        }

        List<JSONValue> dels = values(rep, "delegates");
        if (!dels.isEmpty()) {
            HTMLElement grid = add(body, "div", "");
            grid.className = "scheduler-grid";
            for (JSONValue dv : dels) {
                JSONObject d = dv.isObject();
                if (d == null) continue;
                boolean healthy = bool(d, "healthy");
                String binPath = str(d, "binary_path");
                boolean isA2A = "a2a".equalsIgnoreCase(str(d, "model_family"))
                        || binPath.startsWith("http://") || binPath.startsWith("https://");
                String familyLabel = isA2A ? "A2A · " + str(d, "model_family") : str(d, "model_family");
                HTMLElement c = subCardIn(grid, familyLabel, str(d, "delegate"),
                        healthy ? Labels.t("settings.s020", "감지됨") : Labels.t("settings.s021", "미감지"),
                        healthy ? "done" : "neutral");
                field(c, Labels.t("settings.s022", "버전 / 상태"), str(d, "version"));
                if (isA2A && !binPath.isEmpty()) {
                    field(c, Labels.t("settings.a2aEndpoint", "A2A 엔드포인트"), binPath);
                }
            }
        }

        List<JSONValue> vaults = values(rep, "vaults");
        List<JSONValue> conns = values(rep, "connectors");
        if (!vaults.isEmpty() || !conns.isEmpty()) {
            HTMLElement subGrid = add(body, "div", "");
            subGrid.className = "scheduler-grid";
            for (JSONValue v : vaults) {
                JSONObject vo = v.isObject();
                if (vo == null) continue;
                boolean acc = bool(vo, "accessible");
                HTMLElement c = subCardIn(subGrid, "Obsidian / " + str(vo, "zone"), str(vo, "name"),
                        acc ? "OK" : "ERROR", acc ? "done" : "error");
                field(c, Labels.t("settings.s022", "버전 / 상태"), str(vo, "detail"));
            }
            for (JSONValue cv : conns) {
                JSONObject co = cv.isObject();
                if (co == null) continue;
                HTMLElement c = subCardIn(subGrid, str(co, "provider") + " / " + str(co, "zone"), str(co, "name"), "CONFIGURED", "active");
                field(c, Labels.t("settings.s023", "대상"), str(co, "target"));
            }
        }
    }

    private void renderRuntimeConfigEditor(JSONObject payload) {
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
        add(resourcesWrap, "h3", Labels.t("settings.reposTitle", "작업 저장소 목록 ([repos.*])")).className = "settings-subhead";
        add(resourcesWrap, "p", Labels.t("settings.reposSub",
                "컴패니언, 워크스페이스, 릴리즈 저장소(target_repo_id)가 참조하는 이 NERV 인스턴스의 로컬 Git 저장소 목록입니다.")).className = "panel-sub";
        HTMLElement repoListEl = add(resourcesWrap, "div", "");
        repoListEl.className = "settings-item-list";

        HTMLElement addRepoGrid = add(resourcesWrap, "div", "");
        addRepoGrid.className = "form-grid settings-add-grid";
        HTMLElement rId = inputField(addRepoGrid, "add-repo-id", Labels.t("settings.repoId", "저장소 ID"), "", "예: nerv 또는 orders-service", Icons.CODE_BRANCH);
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

        HTMLElement addRepoAct = add(panel, "div", "");
        addRepoAct.className = "form-actions";
        actionWithIcon(addRepoAct, Labels.t("settings.addRepo", "저장소 추가 / 갱신"), () -> {
            if (fieldValue(rId).trim().isEmpty()) { rId.focus(); return; }
            if (fieldValue(rPath).trim().isEmpty()) { rPath.focus(); return; }
            commitPendingRepo.run();
        }, false, Icons.PLUS, false).id = "add-repo-btn";

        divider(panel);

        // 2. Obsidian Vaults Section ([vaults.*] in nerv.toml)
        add(panel, "h3", Labels.t("settings.s032", "옵시디언 및 로컬 마크다운 Vault 목록")).className = "settings-subhead";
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
        add(panel, "h3", Labels.t("settings.s039", "외부 연동 커넥터 (인증 및 통신 설정)")).className = "settings-subhead";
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
            appendOption(iProv, p, p, "github".equals(p));
        }
        addIntGrid.appendChild(iProv);
        HTMLElement iZone = zoneSelectField(addIntGrid, "add-int-zone", Labels.t("settings.s036", "구역"), "secure");
        HTMLElement iUrl = inputField(addIntGrid, "add-int-url", Labels.t("settings.s043", "API 주소 (api_base_url)"), "", "https://wiki.corp.internal", Icons.GLOBE);
        HTMLElement iTarget = inputField(addIntGrid, "add-int-target", Labels.t("settings.s044", "저장소 / 스페이스 / 앱"), "", "acme/orders-service 또는 OPS", Icons.FOLDER_OPEN);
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
        add(panel, "h3", Labels.t("settings.s047", "모델 엔드포인트 프로필")).className = "settings-subhead";
        add(panel, "p", Labels.t("settings.s059",
                "LLM 모델 엔드포인트 주소, 보안 구역, 인증 방식 및 허용 하네스를 추가·편집·삭제합니다. 저장 시 nerv.toml에 즉시 반영됩니다.")).className = "panel-sub";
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
        for (String am : new String[]{"", "api_key", "none", "gemini_oauth", "claude_oauth", "codex_oauth"}) {
            appendOption(eAuthMode, am, am.isEmpty() ? "default (api_key / none)" : am, am.isEmpty());
        }
        addEpGrid.appendChild(eAuthMode);
        HTMLElement eUrl = inputField(addEpGrid, "add-ep-url", Labels.t("settings.s055", "기본 URL (base_url)"), "", "http://127.0.0.1:11434/v1", Icons.GLOBE);
        HTMLElement eAuthEnv = inputField(addEpGrid, "add-ep-auth-env", Labels.t("settings.s045", "인증 환경변수 (auth_env)"), "", "OPENAI_API_KEY (선택)", Icons.KEY);
        HTMLElement eModel = inputField(addEpGrid, "add-ep-model", Labels.t("settings.s056", "기본 모델 (fallback_model)"), "", "예: gpt-5", Icons.LIGHTBULB);
        HTMLElement eHarnesses = inputField(addEpGrid, "add-ep-harnesses", Labels.t("settings.epHarnesses", "허용 하네스 (쉼표 구분)"), "", "agy, claude, codex, magi, opencode", Icons.GEARS);
        HTMLElement eApproved = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        eApproved.id = "add-ep-approved-secure";
        eApproved.setAttribute("label", Labels.t("settings.epApprovedSecure", "보안 구역 승인 (approved_for_secure)"));
        Icons.slot(eApproved, "leading-icon", Icons.SHIELD_CHECK);
        appendOption(eApproved, "true", Labels.t("settings.epApprovedYes", "승인 (secure 허용)"), true);
        appendOption(eApproved, "false", Labels.t("settings.epApprovedNo", "미승인 (open 전용)"), false);
        addEpGrid.appendChild(eApproved);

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

        Runnable commitPendingEp = () -> {
            String nm = fieldValue(eName).trim();
            if (nm.isEmpty()) return;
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
            replaceOrAddByName(endpoints, nm, ne);
            setFieldValue(eName, "");
            setFieldValue(eUrl, "");
            setFieldValue(eAuthEnv, "");
            setFieldValue(eModel, "");
            setFieldValue(eHarnesses, "");
            redrawEps[0].run();
        };

        actionWithIcon(addEpGrid, Labels.t("settings.s057", "모델 연결 프로필 추가"), () -> {
            if (fieldValue(eName).trim().isEmpty()) { eName.focus(); return; }
            commitPendingEp.run();
        }, false, Icons.PLUS, false).id = "add-ep-btn";

        divider(panel);

        // 4.5. A2A & Delegate Runtime Section ([delegates.<name>] in nerv.toml)
        add(panel, "h3", Labels.t("settings.delegatesTitle", "에이전트 런타임 및 A2A 연결 ([delegates.*])")).className = "settings-subhead";
        add(panel, "p", Labels.t("settings.delegatesSub",
                "NERV와 에이전트 간 A2A(Agent2Agent) 프로토콜 엔드포인트(a2a_url) 또는 로컬 하네스 오버라이드를 관리합니다.")).className = "panel-sub";
        HTMLElement delListEl = add(panel, "div", "");
        delListEl.className = "settings-item-list";

        HTMLElement addDelGrid = add(panel, "div", "");
        addDelGrid.className = "form-grid settings-add-grid";
        HTMLElement dName = inputField(addDelGrid, "add-del-name", Labels.t("settings.delName", "에이전트 런타임 이름"), "", "예: a2a-worker 또는 agy", Icons.SERVER);
        HTMLElement dProto = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        dProto.id = "add-del-protocol";
        dProto.setAttribute("label", Labels.t("settings.delProtocol", "통신 프로토콜"));
        appendOption(dProto, "a2a", "A2A (Agent2Agent)", true);
        appendOption(dProto, "cli", Labels.t("settings.protoCli", "CLI (로컬 하네스)"), false);
        addDelGrid.appendChild(dProto);
        HTMLElement dUrl = inputField(addDelGrid, "add-del-a2a-url", Labels.t("settings.delA2AUrl", "A2A 엔드포인트 URL (a2a_url)"), "", "http://127.0.0.1:9500", Icons.GLOBE);
        HTMLElement dAuth = inputField(addDelGrid, "add-del-auth-env", Labels.t("settings.s045", "인증 환경변수 (auth_env)"), "", "NERV_A2A_TOKEN (선택)", Icons.KEY);
        HTMLElement dModel = inputField(addDelGrid, "add-del-model", Labels.t("settings.delModel", "기본 모델 (선택)"), "", "예: claude-sonnet-4", Icons.LIGHTBULB);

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
            commitPendingRepo.run();
            commitPendingVault.run();
            commitPendingInt.run();
            commitPendingEp.run();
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
            Host.saveSettings(out.toString());
        }, true, Icons.CHECK, false);
        saveBtn.id = "save-settings-btn";
    }

    private static void doctorSummaryCell(HTMLElement grid, String label, String value, Icons.Icon icon) {
        HTMLElement cell = add(grid, "div", "");
        cell.className = "inbox-summary-cell";
        HTMLElement lbl = add(cell, "span", "");
        if (icon != null) Icons.inline(lbl, icon);
        lbl.appendChild(DomGlobal.document.createTextNode(label));
        add(cell, "strong", value);
    }

    private static HTMLElement inputField(HTMLElement parent, String id, String label, String val, String placeholder, Icons.Icon icon) {
        HTMLElement tf = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        tf.id = id;
        tf.setAttribute("label", label);
        tf.setAttribute("aria-label", label);
        tf.setAttribute("placeholder", placeholder);
        if (icon != null) Icons.slot(tf, "leading-icon", icon);
        if (val != null && !val.isEmpty()) setFieldValue(tf, val);
        parent.appendChild(tf);
        return tf;
    }

    private static HTMLElement zoneSelectField(HTMLElement parent, String id, String label, String defVal) {
        HTMLElement sel = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        sel.id = id;
        sel.setAttribute("label", label);
        Icons.slot(sel, "leading-icon", Icons.LOCK);
        appendOption(sel, "secure", "secure", "secure".equals(defVal));
        appendOption(sel, "open", "open", "open".equals(defVal));
        parent.appendChild(sel);
        return sel;
    }

    private static HTMLElement appendOption(HTMLElement select, String val, String headline, boolean selected) {
        HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
        opt.setAttribute("value", val);
        if (selected) opt.setAttribute("selected", "");
        add(opt, "div", headline).setAttribute("slot", "headline");
        select.appendChild(opt);
        return opt;
    }

    private static JSONObject cloneObj(JSONObject src) {
        if (src == null) return new JSONObject();
        JSONValue parsed = JSONParser.parseStrict(src.toString());
        return parsed != null && parsed.isObject() != null ? parsed.isObject() : new JSONObject();
    }

    private static List<JSONObject> cloneList(List<JSONValue> vals) {
        List<JSONObject> out = new ArrayList<>();
        for (JSONValue v : vals) {
            if (v != null && v.isObject() != null) out.add(cloneObj(v.isObject()));
        }
        return out;
    }

    private static JSONObject findByName(List<JSONObject> list, String name) {
        for (JSONObject item : list) {
            if (name.equals(str(item, "name"))) return item;
        }
        return null;
    }

    private static void replaceOrAddByName(List<JSONObject> list, String name, JSONObject next) {
        for (int i = 0; i < list.size(); i++) {
            if (name.equals(str(list.get(i), "name"))) {
                list.set(i, next);
                return;
            }
        }
        list.add(next);
    }

    private static JSONArray toJsonArray(List<JSONObject> list) {
        JSONArray arr = new JSONArray();
        for (int i = 0; i < list.size(); i++) arr.set(i, list.get(i));
        return arr;
    }

    private static int tierRank(String tier) {
        if ("airgapped".equals(tier)) return 3;
        if ("vpc-private".equals(tier)) return 2;
        if ("hybrid-zones".equals(tier)) return 1;
        return 0;
    }

    private void renderPeerPairingPanel(String scopedWorkspaceId) {
        String wsFilter = scopedWorkspaceId == null ? "" : scopedWorkspaceId.trim();
        boolean isScoped = !wsFilter.isEmpty();
        HTMLElement section = add(root(), "section", "");
        section.className = "flow-panel peer-pairing-panel";
        section.id = "peer-pairing-panel";
        if (isScoped) {
            section.setAttribute("data-scoped-workspace-id", wsFilter);
        }
        HTMLElement header = add(section, "header", "");
        header.className = "panel-head";
        HTMLElement titles = add(header, "div", "");
        add(titles, "p", "REMOTE PEER PAIRING").className = "eyebrow";
        add(titles, "h3", isScoped
                ? wsFilter + " - " + Labels.t("settings.peersTitle", "원격 노드 페어링 및 공개 관리")
                : Labels.t("settings.peersTitle", "원격 노드 페어링 및 공개 관리"));
        HTMLElement headActions = add(header, "div", "");
        headActions.className = "upgrade-session-actions";
        HTMLElement joinWizardBtn = actionWithIcon(headActions, Labels.t("settings.peersJoinWizardBtn", "위자드로 클러스터 합류"), () -> {
            Host.go("/workspaces/new?mode=join");
        }, false, Icons.GLOBE, false);
        joinWizardBtn.id = "peer-join-wizard-btn";
        HTMLElement probeBtn = add(headActions, "md-outlined-button", Labels.t("settings.peersProbeBtn", "실시간 상태 검사"));
        probeBtn.id = "peer-probe-refresh-btn";
        add(section, "p", Labels.t("settings.peersSub", "1회용 초대 키로 두 NERV 노드 간 양방향 mTLS 신뢰를 자동 완성하고 피어별 공개 에이전트를 제어합니다.")).className = "panel-sub";

        HTMLElement body = add(section, "div", "");
        body.className = "peer-pairing-body";

        Runnable[] reloadRef = new Runnable[]{null};
        probeBtn.addEventListener("click", e -> {
            if (reloadRef[0] != null) reloadRef[0].run();
        });
        reloadRef[0] = () -> Host.loadPeers(json -> {
            body.innerHTML = "";
            JSONObject data = parse(json);
            if (!bool(data, "enabled")) {
                add(body, "p", Labels.t("settings.peersDisabled", "이 노드는 원격 노드 카탈로그(--node-catalog)가 비활성화되어 있습니다.")).className = "panel-sub";
                return;
            }
            String localNode = str(data, "local_node");
            String localPin = str(data, "local_cert_sha256");
            if (!localNode.isEmpty()) {
                add(body, "div", localNode + " · " + (localPin.length() > 16 ? localPin.substring(0, 16) + "…" : localPin)).className = "panel-sub";
            }

            HTMLElement grid = add(body, "div", "");
            grid.className = "peer-section-grid";

            // 1. Invite box
            HTMLElement invBox = add(grid, "div", "");
            invBox.className = "peer-box";
            List<JSONValue> wsList = values(data, "workspaces");
            List<String> wsIds = new ArrayList<>();
            if (isScoped && !wsFilter.isEmpty()) {
                wsIds.add(wsFilter);
            }
            for (JSONValue wv : wsList) {
                if (wv != null && wv.isString() != null) {
                    String wsVal = wv.isString().stringValue().trim();
                    if (!wsVal.isEmpty() && !wsIds.contains(wsVal)) wsIds.add(wsVal);
                }
            }
            HTMLElement scopeInput;
            if (!wsIds.isEmpty()) {
                scopeInput = add(invBox, "md-outlined-select", "");
                scopeInput.id = "peer-invite-scope";
                scopeInput.setAttribute("label", Labels.t("settings.peersInviteScope", "공유 스코프 (워크스페이스/프로젝트)"));
                Icons.slot(scopeInput, "leading-icon", Icons.FOLDER_OPEN);
                for (int i = 0; i < wsIds.size(); i++) {
                    String optVal = wsIds.get(i);
                    boolean sel = isScoped ? wsFilter.equals(optVal) : (i == 0);
                    appendOption(scopeInput, optVal, optVal, sel);
                }
                if (isScoped) {
                    setFieldValue(scopeInput, wsFilter);
                    scopeInput.setAttribute("disabled", "");
                }
            } else {
                scopeInput = add(invBox, "md-outlined-text-field", "");
                scopeInput.id = "peer-invite-scope";
                scopeInput.setAttribute("label", Labels.t("settings.peersInviteScope", "공유 스코프 (워크스페이스/프로젝트)"));
                if (isScoped) {
                    setFieldValue(scopeInput, wsFilter);
                    scopeInput.setAttribute("readonly", "");
                }
            }
            HTMLElement zoneSelect = add(invBox, "md-outlined-select", "");
            zoneSelect.id = "peer-invite-zone";
            zoneSelect.setAttribute("label", Labels.t("settings.peersInviteZone", "초대 구역 (Zone)"));
            Icons.slot(zoneSelect, "leading-icon", Icons.SHIELD_CHECK_SOLID);
            appendOption(zoneSelect, "secure", Labels.t("settings.peersInviteZoneSecure", "secure (사내 보안 구역)"), true);
            appendOption(zoneSelect, "open", Labels.t("settings.peersInviteZoneOpen", "open (공개/외부 구역)"), false);
            HTMLElement advUrlInput = add(invBox, "md-outlined-text-field", "");
            advUrlInput.id = "peer-invite-url";
            advUrlInput.setAttribute("label", Labels.t("settings.peersInviteUrl", "내 노드 공개 HTTPS URL (원격 접속 주소)"));
            advUrlInput.setAttribute("placeholder", "https://nerv-node.example.com:9444");
            advUrlInput.setAttribute("supporting-text", Labels.t("settings.peersInviteUrlHint", "0.0.0.0 리슨 또는 localhost 접속 환경에서는 원격 노드가 도달할 HTTPS 주소를 반드시 입력하세요."));
            HTMLElement inviteOut = add(invBox, "div", "");
            inviteOut.id = "peer-invite-output";
            inviteOut.className = "peer-invite-output";
            inviteOut.setAttribute("hidden", "");
            HTMLElement inviteKeyText = add(inviteOut, "code", "");
            inviteKeyText.id = "peer-invite-key-text";
            inviteKeyText.className = "peer-invite-key-text";
            final String[] issuedInviteKey = {""};
            HTMLElement copyBtn = add(inviteOut, "md-outlined-button", Labels.t("settings.peersCopyBtn", "키 복사"));
            copyBtn.id = "peer-invite-copy-btn";
            copyBtn.className = "peer-invite-copy-btn";
            copyBtn.addEventListener("click", evt -> {
                String keyVal = issuedInviteKey[0];
                if (keyVal == null || keyVal.isEmpty()) return;
                copyToClipboard(keyVal);
                copyBtn.textContent = Labels.t("settings.peersCopied", "복사됨");
                copyBtn.classList.add("is-copied");
                DomGlobal.setTimeout(args -> {
                    copyBtn.textContent = Labels.t("settings.peersCopyBtn", "키 복사");
                    copyBtn.classList.remove("is-copied");
                }, 2000);
            });
            HTMLElement invActions = add(invBox, "div", "");
            invActions.className = "form-actions";
            HTMLElement invBtn = actionWithIcon(invActions, Labels.t("settings.peersInviteBtn", "1회용 초대 키 발급"), () -> {
                String targetScope = isScoped ? wsFilter : fieldValue(scopeInput).trim();
                String chosenZone = fieldValue(zoneSelect).trim();
                if (chosenZone.isEmpty()) chosenZone = "secure";
                JSONObject req = new JSONObject();
                req.put("zone", new JSONString(chosenZone));
                req.put("project", new JSONString(targetScope));
                req.put("advertise_url", new JSONString(fieldValue(advUrlInput).trim()));
                Host.createPeerInvite(req.toString(), resJson -> {
                    JSONObject res = parse(resJson);
                    String key = str(res, "invite_key");
                    if (!key.isEmpty()) {
                        issuedInviteKey[0] = key;
                        inviteKeyText.textContent = key;
                        copyBtn.textContent = Labels.t("settings.peersCopyBtn", "키 복사");
                        copyBtn.classList.remove("is-copied");
                        inviteOut.removeAttribute("hidden");
                    }
                });
            }, true, Icons.KEY, false);
            invBtn.id = "peer-invite-btn";

            // 2. Register box
            HTMLElement regBox = add(grid, "div", "");
            regBox.className = "peer-box";
            HTMLElement keyInput = add(regBox, "md-outlined-text-field", "");
            keyInput.id = "peer-register-key";
            keyInput.setAttribute("label", Labels.t("settings.peersRegisterKey", "상대 노드 초대 키 (nerv-peer-v1:...)"));
            HTMLElement localUrlInput = add(regBox, "md-outlined-text-field", "");
            localUrlInput.id = "peer-register-local-url";
            localUrlInput.setAttribute("label", Labels.t("settings.peersLocalUrl", "내 노드 HTTPS URL (선택)"));

            HTMLElement sendRow = add(regBox, "label", "");
            sendRow.className = "check-row";
            HTMLElement sendChk = add(sendRow, "md-checkbox", "");
            sendChk.id = "peer-register-send-handoffs";
            sendChk.setAttribute("checked", "");
            add(sendRow, "span", Labels.t("settings.peersSendHandoffs", "원격 핸드오프 송신 허용"));

            HTMLElement wsRow = add(regBox, "label", "");
            wsRow.className = "check-row";
            HTMLElement createWsChk = add(wsRow, "md-checkbox", "");
            createWsChk.id = "peer-register-create-ws";
            add(wsRow, "span", Labels.t("settings.peersCreateWorkspace", "로컬에 없는 워크스페이스 함께 생성"));

            HTMLElement regActions = add(regBox, "div", "");
            regActions.className = "form-actions";
            HTMLElement regBtn = actionWithIcon(regActions, Labels.t("settings.peersRegisterBtn", "초대 키로 양방향 연결"), () -> {
                JSONObject req = new JSONObject();
                req.put("invite_key", new JSONString(fieldValue(keyInput).trim()));
                req.put("local_url", new JSONString(fieldValue(localUrlInput).trim()));
                req.put("send_handoffs", JSONBoolean.getInstance(isChecked(sendChk)));
                req.put("create_workspace", JSONBoolean.getInstance(isChecked(createWsChk)));
                Host.registerPeerInvite(req.toString(), resJson -> {
                    JSONObject res = parse(resJson);
                    if (bool(res, "paired") && reloadRef[0] != null) reloadRef[0].run();
                });
            }, true, Icons.GLOBE, false);
            regBtn.id = "peer-register-btn";

            // 3. Connected peer cards with per-seat publish toggles
            HTMLElement listWrap = add(body, "div", "");
            listWrap.className = "peer-card-list";
            List<JSONValue> rawPeers = values(data, "peers");
            List<JSONObject> peers = new ArrayList<>();
            for (JSONValue pv : rawPeers) {
                JSONObject p = pv == null ? null : pv.isObject();
                if (p == null) continue;
                if (isScoped && !wsFilter.equals(str(p, "project"))) continue;
                peers.add(p);
            }
            List<JSONValue> seatList = values(data, "seats");
            if (peers.isEmpty()) {
                add(listWrap, "p", isScoped
                        ? Labels.t("settings.peersEmptyWorkspace", "이 워크스페이스에 연결된 원격 노드가 없습니다.")
                        : Labels.t("settings.peersEmpty", "연결된 원격 노드가 없습니다.")).className = "panel-sub";
                return;
            }
            for (JSONObject p : peers) {
                String pid = str(p, "id");
                HTMLElement row = add(listWrap, "div", "");
                row.className = "peer-card-row";
                HTMLElement rowHead = add(row, "div", "");
                rowHead.className = "peer-card-head";
                HTMLElement rowTitleGroup = add(rowHead, "div", "");
                rowTitleGroup.className = "peer-card-title-group";
                add(rowTitleGroup, "strong", pid + " · " + str(p, "project") + " (" + str(p, "zone") + ")");

                String pStatus = str(p, "status");
                boolean isOnline = "online".equals(pStatus);
                String latencyStr = str(p, "latency_ms");
                String checkedAt = str(p, "checked_at");
                String probeErr = str(p, "error");
                HTMLElement statusBadge = add(rowTitleGroup, "span",
                        isOnline
                                ? Labels.t("settings.peersStatusOnline", "온라인") + (latencyStr.isEmpty() ? "" : " · " + latencyStr + "ms")
                                : Labels.t("settings.peersStatusOffline", "오프라인"));
                statusBadge.className = "peer-status-badge " + (isOnline ? "is-online" : "is-offline");
                String statusTip = checkedAt.isEmpty() ? "" : Labels.t("settings.peersCheckedAt", "검사 시각: ") + checkedAt;
                if (!probeErr.isEmpty()) {
                    statusTip = (statusTip.isEmpty() ? "" : statusTip + " · ") + probeErr;
                }
                if (!statusTip.isEmpty()) {
                    statusBadge.title = statusTip;
                }

                String pVer = str(p, "version");
                String pRel = str(p, "version_relation");
                if (pRel.isEmpty()) pRel = "unknown";
                String relLabel;
                if ("same".equals(pRel)) relLabel = Labels.t("settings.peersVerSame", "일치");
                else if ("newer".equals(pRel)) relLabel = Labels.t("settings.peersVerNewer", "신버전");
                else if ("older".equals(pRel)) relLabel = Labels.t("settings.peersVerOlder", "구버전");
                else if ("dev".equals(pRel)) relLabel = Labels.t("settings.peersVerDev", "개발빌드");
                else relLabel = Labels.t("settings.peersVerUnknown", "확인 불가");
                String verText = pVer.isEmpty() ? relLabel : (pVer + " · " + relLabel);
                HTMLElement verBadge = add(rowTitleGroup, "span", verText);
                verBadge.className = "peer-version-badge is-" + pRel;
                String commitSha = str(p, "commit_sha");
                if (!commitSha.isEmpty()) {
                    verBadge.title = "commit " + commitSha;
                }

                HTMLElement delBtn = add(rowHead, "md-text-button", Labels.t("settings.peersDeleteBtn", "연결 해제"));
                delBtn.className = "peer-delete-btn";
                delBtn.addEventListener("click", e -> Host.deletePeer(pid, rj -> {
                    if (reloadRef[0] != null) reloadRef[0].run();
                }));

                if (!seatList.isEmpty()) {
                    HTMLElement pubRow = add(row, "div", "");
                    pubRow.className = "seat-remote-publish-bar";
                    add(pubRow, "span", Labels.t("settings.peersPublishLabel", "공개 에이전트 (기본 비공개)")).className = "seat-remote-publish-label";
                    HTMLElement chips = add(pubRow, "md-chip-set", "");
                    List<JSONValue> curPubs = values(p, "publish");
                    for (JSONValue sv : seatList) {
                        if (sv.isString() == null) continue;
                        String sid = sv.isString().stringValue();
                        boolean published = false;
                        for (JSONValue cpv : curPubs) {
                            JSONObject cp = cpv == null ? null : cpv.isObject();
                            if (cp != null && sid.equals(str(cp, "seat"))) { published = true; break; }
                        }
                        HTMLElement chip = add(chips, "md-filter-chip", "");
                        chip.setAttribute("label", sid);
                        if (published) chip.setAttribute("selected", "");
                        final boolean wasPub = published;
                        chip.addEventListener("click", e -> {
                            JSONObject bodyObj = new JSONObject();
                            JSONObject tog = new JSONObject();
                            tog.put("seat", new JSONString(sid));
                            tog.put("enabled", JSONBoolean.getInstance(!wasPub));
                            tog.put("handoff", JSONBoolean.getInstance(true));
                            bodyObj.put("toggle_seat", tog);
                            Host.updatePeerPublish(pid, bodyObj.toString(), rj -> {
                                if (reloadRef[0] != null) reloadRef[0].run();
                            });
                        });
                    }
                }
            }
        });
        reloadRef[0].run();
    }

    private static native void copyToClipboard(String text) /*-{
        if (!text) return;
        if ($wnd.navigator && $wnd.navigator.clipboard && $wnd.navigator.clipboard.writeText) {
            $wnd.navigator.clipboard.writeText(text)["catch"](function() {
                try {
                    var ta = $doc.createElement("textarea");
                    ta.value = text;
                    ta.style.position = "fixed";
                    ta.style.opacity = "0";
                    $doc.body.appendChild(ta);
                    ta.focus();
                    ta.select();
                    $doc.execCommand("copy");
                    $doc.body.removeChild(ta);
                } catch (e) {}
            });
            return;
        }
        try {
            var ta = $doc.createElement("textarea");
            ta.value = text;
            ta.style.position = "fixed";
            ta.style.opacity = "0";
            $doc.body.appendChild(ta);
            ta.focus();
            ta.select();
            $doc.execCommand("copy");
            $doc.body.removeChild(ta);
        } catch (e) {}
    }-*/;

    private void renderClusterUpgradePanel() {
        HTMLElement section = add(root(), "section", "");
        section.className = "flow-panel cluster-upgrade-panel";
        section.id = "cluster-upgrade-panel";
        HTMLElement header = add(section, "header", "");
        header.className = "panel-head";
        HTMLElement titles = add(header, "div", "");
        add(titles, "p", "CLUSTER VERSION & UPGRADE").className = "eyebrow";
        add(titles, "h3", Labels.t("settings.upgradeTitle", "클러스터 버전 및 업데이트"));
        HTMLElement refreshBtn = add(header, "md-outlined-button", Labels.t("settings.upgradeRefreshBtn", "상태 새로고침"));
        refreshBtn.id = "upgrade-refresh-btn";
        add(section, "p", Labels.t("settings.upgradeSub", "공식 또는 사내 미러 릴리즈 피드를 확인하고, 승인 기반 단일 정본 스테이징으로 클러스터 전체 노드를 안전하게 동기화합니다.")).className = "panel-sub";

        HTMLElement body = add(section, "div", "");
        body.className = "cluster-upgrade-body";

        Runnable[] reloadRef = new Runnable[]{null};
        final String[] lastCheckedVersion = new String[]{""};
        refreshBtn.addEventListener("click", e -> {
            if (reloadRef[0] != null) reloadRef[0].run();
        });

        reloadRef[0] = () -> Host.loadClusterUpgrade(json -> {
            body.innerHTML = "";
            JSONObject data = parse(json);
            String err = str(data, "error");
            if (!err.isEmpty()) {
                add(body, "p", err).className = "panel-sub";
                return;
            }

            // 1. Local & peer version summary
            JSONObject localVer = obj(data, "local_version");
            String lvStr = localVer != null ? str(localVer, "version") : "";
            String lvChan = localVer != null ? str(localVer, "release_channel") : "";
            List<JSONValue> livePeers = values(data, "peers");
            int onlineCount = 0;
            int mismatchCount = 0;
            for (JSONValue pv : livePeers) {
                JSONObject po = pv == null ? null : pv.isObject();
                if (po == null) continue;
                if ("online".equals(str(po, "status"))) onlineCount++;
                String rel = str(po, "version_relation");
                if ("newer".equals(rel) || "older".equals(rel)) mismatchCount++;
            }

            HTMLElement summaryBox = add(body, "div", "");
            summaryBox.className = "upgrade-summary-bar";
            add(summaryBox, "span", Labels.t("settings.upgradeLocalVersion", "로컬 노드 버전: ") + (lvStr.isEmpty() ? "unknown" : lvStr)
                    + (lvChan.isEmpty() ? "" : " (" + lvChan + ")")).className = "upgrade-summary-pill";
            add(summaryBox, "span", Labels.t("settings.upgradePeersOnline", "피어 연결: ") + onlineCount + " / " + livePeers.size()).className = "upgrade-summary-pill";
            if (mismatchCount > 0) {
                add(summaryBox, "span", Labels.t("settings.upgradePeersMismatch", "버전 차이 피어: ") + mismatchCount).className = "upgrade-summary-pill is-warn";
            }

            // 2. Configurable release feed URL
            HTMLElement feedBox = add(body, "div", "");
            feedBox.className = "peer-box upgrade-feed-box";
            HTMLElement feedInput = add(feedBox, "md-outlined-text-field", "");
            feedInput.id = "upgrade-feed-url";
            feedInput.setAttribute("label", Labels.t("settings.upgradeFeedUrlLabel", "릴리즈 확인 URL (공식 GitHub 또는 사내 미러)"));
            setFieldValue(feedInput, str(data, "release_feed_url"));

            HTMLElement feedActions = add(feedBox, "div", "");
            feedActions.className = "form-actions upgrade-actions-row";
            HTMLElement statusText = add(feedBox, "div", "");
            statusText.id = "upgrade-check-result";
            statusText.className = "upgrade-check-result";

            HTMLElement saveFeedBtn = add(feedActions, "md-outlined-button", Labels.t("settings.upgradeSaveFeedBtn", "피드 URL 저장"));
            saveFeedBtn.id = "upgrade-save-feed-btn";
            saveFeedBtn.addEventListener("click", e -> {
                JSONObject req = new JSONObject();
                req.put("release_feed_url", new JSONString(fieldValue(feedInput).trim()));
                Host.updateClusterUpgradeConfig(req.toString(), resJson -> {
                    JSONObject res = parse(resJson);
                    if (bool(res, "saved")) {
                        statusText.textContent = Labels.t("settings.upgradeFeedSaved", "릴리즈 피드 URL을 저장했습니다: ") + str(res, "release_feed_url");
                    } else if (!str(res, "error").isEmpty()) {
                        statusText.textContent = str(res, "error");
                    }
                });
            });

            HTMLElement checkBtn = add(feedActions, "md-filled-tonal-button", Labels.t("settings.upgradeCheckBtn", "최신 버전 확인"));
            checkBtn.id = "upgrade-check-btn";

            HTMLElement triggerBtn = add(feedActions, "md-filled-button", Labels.t("settings.upgradeTriggerBtn", "업데이트 제안 발행"));
            triggerBtn.id = "upgrade-trigger-btn";

            checkBtn.addEventListener("click", e -> {
                statusText.textContent = Labels.t("settings.upgradeChecking", "릴리즈 피드에서 최신 버전을 확인하는 중…");
                JSONObject req = new JSONObject();
                String curUrl = fieldValue(feedInput).trim();
                if (!curUrl.isEmpty()) req.put("feed_url", new JSONString(curUrl));
                Host.checkClusterUpgradeFeed(req.toString(), resJson -> {
                    JSONObject res = parse(resJson);
                    String rErr = str(res, "error");
                    if (!rErr.isEmpty()) {
                        statusText.textContent = rErr;
                        return;
                    }
                    String latest = str(res, "latest_verified");
                    boolean avail = bool(res, "update_available");
                    lastCheckedVersion[0] = latest;
                    if (latest.isEmpty()) {
                        statusText.textContent = Labels.t("settings.upgradeNoVerified", "검증된 공식 릴리즈를 찾지 못했습니다.");
                    } else if (avail) {
                        statusText.textContent = Labels.t("settings.upgradeAvailableMsg", "업데이트 가능: 최신 검증 버전 ") + latest;
                    } else {
                        statusText.textContent = Labels.t("settings.upgradeUpToDateMsg", "최신 상태입니다 (최신 검증 버전: ") + latest + ")";
                    }
                });
            });

            triggerBtn.addEventListener("click", e -> {
                JSONObject req = new JSONObject();
                if (!lastCheckedVersion[0].isEmpty()) {
                    req.put("version", new JSONString(lastCheckedVersion[0]));
                }
                String curUrl = fieldValue(feedInput).trim();
                if (!curUrl.isEmpty()) req.put("feed_url", new JSONString(curUrl));
                Host.triggerClusterUpgrade(req.toString(), resJson -> {
                    JSONObject res = parse(resJson);
                    if (!str(res, "error").isEmpty()) {
                        statusText.textContent = str(res, "error");
                        return;
                    }
                    if (reloadRef[0] != null) reloadRef[0].run();
                });
            });

            // 3. Upgrade sessions & staging/fanout controls
            List<JSONValue> upgrades = values(data, "upgrades");
            HTMLElement upgList = add(body, "div", "");
            upgList.className = "peer-card-list";
            if (upgrades.isEmpty()) {
                add(upgList, "p", Labels.t("settings.upgradeEmpty", "진행 중이거나 기록된 클러스터 업그레이드가 없습니다.")).className = "panel-sub";
                return;
            }
            for (JSONValue uv : upgrades) {
                JSONObject u = uv == null ? null : uv.isObject();
                if (u == null) continue;
                String uid = str(u, "upgrade_id");
                String tVer = str(u, "target_version");
                String uState = str(u, "state");
                String sha = str(u, "artifact_sha256");
                String reason = str(u, "cancel_reason");
                List<JSONValue> targets = values(u, "target_peers");
                JSONObject acksObj = obj(u, "acked_peers");
                int ackCount = acksObj != null ? acksObj.keySet().size() : 0;

                HTMLElement row = add(upgList, "div", "");
                row.className = "peer-card-row upgrade-session-row";
                HTMLElement rowHead = add(row, "div", "");
                rowHead.className = "peer-card-head";
                HTMLElement left = add(rowHead, "div", "");
                left.className = "peer-card-title-group";
                add(left, "strong", uid + " · " + tVer);
                HTMLElement stateBadge = add(left, "span", uState);
                stateBadge.className = "upgrade-state-badge is-" + uState;

                HTMLElement meta = add(row, "div", "");
                meta.className = "panel-sub";
                String metaTxt = Labels.t("settings.upgradeAckProgress", "피어 적용: ") + ackCount + " / " + targets.size();
                if (!sha.isEmpty()) {
                    metaTxt += " · SHA-256: " + (sha.length() > 16 ? sha.substring(0, 16) + "…" : sha);
                }
                if (!reason.isEmpty()) {
                    metaTxt += " · " + reason;
                }
                meta.textContent = metaTxt;

                if ("pending_approval".equals(uState) || "staging".equals(uState) || "ready".equals(uState)) {
                    HTMLElement actRow = add(rowHead, "div", "");
                    actRow.className = "upgrade-session-actions";
                    if ("pending_approval".equals(uState)) {
                        HTMLElement approveBtn = add(actRow, "md-filled-button", Labels.t("settings.upgradeApproveBtn", "승인 및 스테이징 시작"));
                        approveBtn.addEventListener("click", ev -> Host.actClusterUpgrade(uid, "approve", rj -> {
                            if (reloadRef[0] != null) reloadRef[0].run();
                        }));
                    }
                    HTMLElement cancelBtn = add(actRow, "md-text-button", Labels.t("settings.upgradeCancelBtn", "취소"));
                    cancelBtn.addEventListener("click", ev -> Host.actClusterUpgrade(uid, "cancel", rj -> {
                        if (reloadRef[0] != null) reloadRef[0].run();
                    }));
                }
            }
        });
        reloadRef[0].run();
    }
}
