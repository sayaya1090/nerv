package dev.sayaya.nerv.settings;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONBoolean;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONParser;
import com.google.gwt.json.client.JSONString;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.Live;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.Observable;
import dev.sayaya.rx.subject.BehaviorSubject;
import jsinterop.base.JsPropertyMap;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.List;

import static dev.sayaya.nerv.components.View.*;

public class Settings implements EntryPoint {
    final SettingsGateway gateway;
    static SettingsGateway currentGateway = new HostSettingsGateway();

    public Settings() {
        this(new HostSettingsGateway());
    }

    Settings(SettingsGateway gateway) {
        this.gateway = gateway != null ? gateway : new HostSettingsGateway();
        currentGateway = this.gateway;
    }
    String lastDoctorJson = "";
    boolean doctorLoading = false;
    String activeTab = "";
    private final SettingsAuthPanel authPanel = new SettingsAuthPanel(this);
    private final SettingsDoctorPanel doctorPanel = new SettingsDoctorPanel(this);
    private final SettingsNodeConfigPanel nodeConfigPanel = new SettingsNodeConfigPanel(this);
    private final SettingsPeersPanel peersPanel = new SettingsPeersPanel(this);

    @Override
    public void onModuleLoad() {
        Settings.currentGateway.register("settings", this::render);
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
            backBtn.addEventListener("click", evt -> Settings.currentGateway.goBack());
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
                if ("admin".equals(str(payload, "workspace_role"))) authPanel.renderMembershipForm(payload);
            }, fields(payload, "workspace_id", "workspace_role", "node_admin", "issuer"));
            if (canAdminWs) {
                panel("settings-capabilities", () -> renderCapabilitiesPanel(zoneStr, wsScopeId, true), "cap", zoneStr, wsScopeId, true);
                panel("settings-ws-resources", () -> nodeConfigPanel.renderWorkspaceConfigPanel(wsScopeId), "ws-res", wsScopeId, canAdminWs);
                panel("settings-ws-peers", () -> peersPanel.renderPeerPairingPanel(wsScopeId), "ws-peers", wsScopeId, canAdminWs);
            } else {
                panel("settings-capabilities", () -> renderCapabilitiesPanel(zoneStr, wsScopeId, false), "cap", zoneStr, wsScopeId, false);
            }
            boolean canRunWsScheduler = bool(payload, "can_manage_workspace_scheduler") || canAdminWs;
            if (obj(payload, "scheduler_status") != null) {
                panel("settings-ws-scheduler", () -> doctorPanel.renderBackgroundSchedulerPanel(payload, canRunWsScheduler),
                        stableFields(payload, "scheduler_status", "can_manage_workspace_scheduler", "workspace_role", "node_admin"));
            }
            panel("settings-display", () -> renderDisplayPreferencesPanel(zoneStr, tierStr), zoneStr, tierStr);
            bindLivePreferencesAndSession();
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
                            () -> Settings.currentGateway.switchZone("secure"), true, Icons.SHIELD_CHECK_SOLID, false).id = "switch-secure-settings-btn";
                }
            }, zoneStr, tierStr, isManagerSession);
            panel("settings-capabilities", () -> renderCapabilitiesPanel(zoneStr, "", false), "cap-viewer", zoneStr);
            panel("settings-display", () -> renderDisplayPreferencesPanel(zoneStr, tierStr), zoneStr, tierStr);
            bindLivePreferencesAndSession();
            return;
        }

        if (activeTab.isEmpty()) {
            activeTab = loadInitialSettingsTab();
        }
        panel("settings-tabs", this::renderCategoryTabs, "tabs", activeTab);
        panel("settings-capabilities", () -> renderCapabilitiesPanel(zoneStr, "", canManage), "cap", zoneStr, canManage);
        panel("settings-doctor", doctorPanel::renderDoctorPanel, "doctor", canManage);
        panel("settings-scheduler", () -> doctorPanel.renderBackgroundSchedulerPanel(payload, canManage),
                stableFields(payload, "scheduler_status", "can_manage"));
        panel("settings-runtime", () -> nodeConfigPanel.renderRuntimeConfigEditor(payload),
                stableFields(payload, "config_path", "persisted_tier", "deployment_tier", "scheduler", "repos", "vaults", "integrations", "endpoints", "workspace_id"));
        panel("settings-workspaces", () -> nodeConfigPanel.renderWorkspaceConfigPanel(""), "ws", canManage);
        panel("settings-peers", () -> peersPanel.renderPeerPairingPanel(""), "peers", canManage);
        panel("settings-cluster-upgrade", peersPanel::renderClusterUpgradePanel, "cluster-upgrade", canManage);
        panel("settings-access", authPanel::renderAccessAndIdentityPanel, "access", canManage);
        panel("settings-display", () -> renderDisplayPreferencesPanel(zoneStr, tierStr), zoneStr, tierStr);
        bindLivePreferencesAndSession();
        applySettingsTabVisibility(activeTab);
    }

    private void renderCapabilitiesPanel(String zoneStr, String wsId, boolean canManage) {
        HTMLElement section = add(root(), "section", "");
        section.id = "settings-capabilities-panel";
        section.className = "flow-panel settings-capabilities-panel";
        section.setAttribute("data-zone", zoneStr == null ? "" : zoneStr);
        section.setAttribute("data-workspace-id", wsId == null ? "" : wsId);
        section.setAttribute("data-can-manage", canManage ? "true" : "false");
        if (canManage && "secure".equals(zoneStr)) {
            HTMLElement packages = add(section, "section", "");
            mountPackages(packages, wsId == null ? "" : wsId);
        }
        HTMLElement features = add(section, "div", "");
        mountCapabilitiesPanel(features, zoneStr == null ? "" : zoneStr, wsId == null ? "" : wsId, canManage);
    }

    private static native void mountPackages(HTMLElement container, String workspaceId) /*-{
        if ($wnd.NervPackageManagement) $wnd.NervPackageManagement.mount(container, workspaceId);
    }-*/;

    private static native void mountCapabilitiesPanel(HTMLElement container, String zoneStr, String wsId, boolean canManage) /*-{
        if ($wnd.NervSettingsCapabilities && typeof $wnd.NervSettingsCapabilities.mount === "function") {
            $wnd.NervSettingsCapabilities.mount(container, {
                zone: zoneStr,
                workspaceId: wsId,
                canManage: canManage
            });
        }
    }-*/;

    private void bindLivePreferencesAndSession() {
        SubscriptionBag pageBag = SubscriptionBag.forCurrentPage();
        Observable<JsPropertyMap<Object>> prefs$ = Live.prefs();
        if (prefs$ != null) {
            pageBag.add(prefs$.subscribe(p -> Settings.currentGateway.syncPreferenceControls()));
        } else {
            Settings.currentGateway.syncPreferenceControls();
        }
        Observable<JsPropertyMap<Object>> session$ = Live.session();
        if (session$ != null) {
            pageBag.add(session$.skip(1).subscribe(s -> {
                String z = Live.text(s, "zone");
                if (!z.isEmpty() && root() != null) {
                    root().setAttribute("data-session-zone", z);
                }
            }));
        }
    }

    private void renderCategoryTabs() {
        HTMLElement nav = add(root(), "md-tabs", "");
        nav.id = "settings-category-tabs";
        nav.className = "settings-category-tabs";
        nav.setAttribute("aria-label", Labels.t("settings.tabsAria", "설정 카테고리"));
        String[][] tabs = new String[][]{
                {"core", Labels.t("settings.tabCore", "노드 상태 · 핵심 정책"), Labels.t("settings.tabCoreShort", "핵심 정책")},
                {"resources", Labels.t("settings.tabResources", "워크스페이스 · 운영 자원"), Labels.t("settings.tabResourcesShort", "운영 자원")},
                {"cluster", Labels.t("settings.tabCluster", "클러스터 · 원격 협업"), Labels.t("settings.tabClusterShort", "클러스터")},
                {"access", Labels.t("settings.tabAccess", "접근 제어 · 개인 환경"), Labels.t("settings.tabAccessShort", "접근·환경")}
        };
        Icons.Icon[] icons = new Icons.Icon[]{
                Icons.SHIELD_CHECK_SOLID,
                Icons.FOLDER_OPEN,
                Icons.SERVER,
                Icons.KEY
        };
        int activeIdx = 0;
        for (int i = 0; i < tabs.length; i++) {
            final String tabId = tabs[i][0];
            String fullLabel = tabs[i][1];
            String shortLabel = tabs[i][2];
            boolean isActive = tabId.equals(activeTab);
            if (isActive) activeIdx = i;
            HTMLElement tabEl = add(nav, "md-primary-tab", "");
            tabEl.id = "settings-tab-" + tabId;
            tabEl.setAttribute("inline-icon", "");
            tabEl.setAttribute("data-tab", tabId);
            tabEl.setAttribute("aria-label", fullLabel);
            tabEl.title = fullLabel;
            if (isActive) tabEl.setAttribute("active", "");
            Icons.slot(tabEl, "icon", icons[i]);
            add(tabEl, "span", shortLabel).className = "settings-tab-label";
        }
        createScrollableTabShell(root(), nav);
        jsinterop.base.Js.asPropertyMap(nav).set("activeTabIndex", activeIdx);
        SubscriptionBag tabBag = SubscriptionBag.forCurrentPage();
        BehaviorSubject<String> activeTab$ = BehaviorSubject.behavior(activeTab);
        tabBag.add(activeTab$.skip(1).distinctUntilChanged().subscribe(tabId -> {
            if (tabId == null || tabId.isEmpty()) return;
            activeTab = tabId;
            saveSettingsTab(tabId);
            applySettingsTabVisibility(tabId);
        }));
        tabBag.add(Observable.fromEvent(nav, "change").subscribe(evt -> {
            Object activeObj = jsinterop.base.Js.asPropertyMap(nav).get("activeTab");
            if (activeObj instanceof elemental2.dom.Element) {
                String tabId = ((elemental2.dom.Element) activeObj).getAttribute("data-tab");
                if (tabId != null && !tabId.isEmpty()) {
                    activeTab$.next(tabId);
                }
            }
        }));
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
            var tabs = tabsEl.querySelectorAll("md-primary-tab[data-tab]");
            var activeIdx = 0;
            for (var i = 0; i < tabs.length; i++) {
                var t = tabs[i];
                var on = t.getAttribute("data-tab") === active;
                if (on) activeIdx = i;
                t.active = on;
                if (on) t.setAttribute("active", ""); else t.removeAttribute("active");
            }
            if (tabsEl.activeTabIndex !== activeIdx) {
                tabsEl.activeTabIndex = activeIdx;
            }
            if (typeof tabsEl.__nervSyncTabScroll === "function") {
                tabsEl.__nervSyncTabScroll();
            }
        }
        var map = {
            "settings-capabilities": ["core", "resources"],
            "settings-doctor": ["core"],
            "settings-scheduler": ["core"],
            "settings-runtime": ["core", "resources"],
            "settings-workspaces": ["resources"],
            "settings-peers": ["cluster"],
            "settings-cluster-upgrade": ["core"],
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


    static void addMdOption(HTMLElement select, String value, String text, boolean selected) {
        HTMLElement opt = add(select, "md-select-option", "");
        opt.setAttribute("value", value == null ? "" : value);
        if (selected) {
            opt.setAttribute("selected", "");
            jsinterop.base.Js.asPropertyMap(opt).set("selected", true);
        }
        add(opt, "div", text == null ? "" : text).setAttribute("slot", "headline");
    }

    static boolean isSwitchSelected(HTMLElement sw) {
        Object v = jsinterop.base.Js.asPropertyMap(sw).get("selected");
        if (v instanceof Boolean) return (Boolean) v;
        return sw.hasAttribute("selected");
    }

    static void setSwitchSelected(HTMLElement sw, boolean on) {
        jsinterop.base.Js.asPropertyMap(sw).set("selected", on);
        if (on) sw.setAttribute("selected", "");
        else sw.removeAttribute("selected");
    }


    private void renderDisplayPreferencesPanel(String zone, String tier) {
        HTMLElement panel = add(root(), "section", "");
        panel.className = "flow-panel prefs-panel";
        panel.setAttribute("data-dirty-ignore", "true");
        HTMLElement head = add(panel, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        add(titles, "p", "PERSONAL BROWSER PREFERENCES").className = "eyebrow";
        add(titles, "h3", Labels.t("settings.s006", "화면 표시 언어 및 관제실 테마"));
        HTMLElement personalBadge = add(head, "span", Labels.t("settings.displayPersonalBadge", "개인 브라우저 설정 · 이 기기 전용"));
        personalBadge.className = "badge neutral prefs-personal-badge";
        add(panel, "p", Labels.t("settings.displayPersonalHint", "이 브라우저(localStorage)에만 적용되며 워크스페이스나 노드 공유 설정에는 영향을 주지 않습니다.")).className = "panel-sub";

        HTMLElement grid = add(panel, "div", "");
        grid.className = "prefs-controls-row";

        HTMLElement langSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        langSelect.id = "lang";
        langSelect.className = "lang-select";
        langSelect.setAttribute("label", Labels.t("settings.s008", "표시 언어"));
        Icons.slot(langSelect, "leading-icon", Icons.GLOBE);
        String curLang = Settings.currentGateway.getLang();
        appendOption(langSelect, "ko", "한국어", !"en".equals(curLang));
        appendOption(langSelect, "en", "English", "en".equals(curLang));
        langSelect.addEventListener("change", evt -> Settings.currentGateway.setLang(fieldValue(langSelect)));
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
            boolean dark = "dark".equals(Settings.currentGateway.getTheme());
            themeDesc.textContent = dark
                    ? Labels.t("settings.s009", "현재 테마: 다크 관제실 팔레트")
                    : Labels.t("settings.s010", "현재 테마: 라이트 슬레이트 팔레트");
        };
        updateThemeDesc.run();
        themeBtn.addEventListener("click", evt -> {
            Settings.currentGateway.toggleTheme();
            updateThemeDesc.run();
        });
        themeWrap.insertBefore(themeTip, themeDesc);
        themeWrap.insertBefore(themeBtn, themeTip);

        HTMLElement scanlineWrap = add(grid, "label", "");
        scanlineWrap.className = "theme-control-box scanline-control-box";
        HTMLElement scanlineToggle = add(scanlineWrap, "md-switch", "");
        scanlineToggle.id = "scanline-toggle";
        scanlineToggle.className = "scanline-switch";
        setSwitchSelected(scanlineToggle, Settings.currentGateway.getScanline());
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
            Settings.currentGateway.setScanline(isSwitchSelected(scanlineToggle));
            updateScanlineDesc.run();
        });

        HTMLElement scopeBox = add(grid, "div", "");
        scopeBox.className = "inbox-summary-cell";
        HTMLElement scopeLbl = add(scopeBox, "span", "");
        Icons.inline(scopeLbl, Icons.SHIELD_CHECK);
        scopeLbl.appendChild(DomGlobal.document.createTextNode(Labels.t("settings.s011", "활성 보안 구역 / 등급")));
        add(scopeBox, "strong", (zone.isEmpty() ? Settings.currentGateway.currentZone() : zone) + (tier.isEmpty() ? "" : " (" + tier + ")"));

        Settings.currentGateway.syncPreferenceControls();
    }


    static HTMLElement inputField(HTMLElement parent, String id, String label, String val, String placeholder, Icons.Icon icon) {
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

    static HTMLElement zoneSelectField(HTMLElement parent, String id, String label, String defVal) {
        HTMLElement sel = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        sel.id = id;
        sel.setAttribute("label", label);
        Icons.slot(sel, "leading-icon", Icons.LOCK);
        appendOption(sel, "secure", "secure", "secure".equals(defVal));
        appendOption(sel, "open", "open", "open".equals(defVal));
        parent.appendChild(sel);
        return sel;
    }

    static HTMLElement appendOption(HTMLElement select, String val, String headline, boolean selected) {
        HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
        opt.setAttribute("value", val);
        if (selected) opt.setAttribute("selected", "");
        add(opt, "div", headline).setAttribute("slot", "headline");
        select.appendChild(opt);
        if (selected) setFieldValue(select, val);
        return opt;
    }

    static JSONObject cloneObj(JSONObject src) {
        if (src == null) return new JSONObject();
        JSONValue parsed = JSONParser.parseStrict(src.toString());
        return parsed != null && parsed.isObject() != null ? parsed.isObject() : new JSONObject();
    }

    static List<JSONObject> cloneList(List<JSONValue> vals) {
        List<JSONObject> out = new ArrayList<>();
        for (JSONValue v : vals) {
            if (v != null && v.isObject() != null) out.add(cloneObj(v.isObject()));
        }
        return out;
    }

    static JSONObject findByName(List<JSONObject> list, String name) {
        for (JSONObject item : list) {
            if (name.equals(str(item, "name"))) return item;
        }
        return null;
    }

    static void replaceOrAddByName(List<JSONObject> list, String name, JSONObject next) {
        for (int i = 0; i < list.size(); i++) {
            if (name.equals(str(list.get(i), "name"))) {
                list.set(i, next);
                return;
            }
        }
        list.add(next);
    }

    static JSONArray toJsonArray(List<JSONObject> list) {
        JSONArray arr = new JSONArray();
        for (int i = 0; i < list.size(); i++) arr.set(i, list.get(i));
        return arr;
    }

    static int tierRank(String tier) {
        if ("airgapped".equals(tier)) return 3;
        if ("vpc-private".equals(tier)) return 2;
        if ("hybrid-zones".equals(tier)) return 1;
        return 0;
    }

}
