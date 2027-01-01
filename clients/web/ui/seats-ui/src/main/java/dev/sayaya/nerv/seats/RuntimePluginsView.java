package dev.sayaya.nerv.seats;

import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;

final class RuntimePluginsView {
    private static final List<String> PREFERRED_ORDER = Arrays.asList("opencode", "codex", "magi");

    static final class RuntimePluginInfo {
        final String name;
        final boolean installed;
        final boolean available;
        final String status;
        final String version;
        final List<String> features;
        final List<String> models;
        final String error;

        RuntimePluginInfo(String name, boolean installed, boolean available, String status,
                          String version, List<String> features, List<String> models, String error) {
            this.name = name;
            this.installed = installed;
            this.available = available;
            this.status = status;
            this.version = version;
            this.features = features;
            this.models = models;
            this.error = error;
        }
    }

    private RuntimePluginsView() {}

    static boolean hasRuntimePlugins(JSONObject payload) {
        JSONObject plugins = obj(payload, "runtime_plugins");
        return plugins != null && !plugins.keySet().isEmpty();
    }

    static List<String> orderedPluginNames(JSONObject payload) {
        JSONObject plugins = obj(payload, "runtime_plugins");
        if (plugins == null || plugins.keySet().isEmpty()) return Collections.emptyList();
        List<String> ordered = new ArrayList<>();
        Set<String> seen = new LinkedHashSet<>();
        for (String key : PREFERRED_ORDER) {
            if (plugins.containsKey(key) && plugins.get(key) != null && plugins.get(key).isObject() != null) {
                ordered.add(key);
                seen.add(key);
            }
        }
        List<String> extras = new ArrayList<>();
        for (String key : plugins.keySet()) {
            if (key == null || key.trim().isEmpty() || seen.contains(key)) continue;
            if (plugins.get(key) != null && plugins.get(key).isObject() != null) {
                extras.add(key);
            }
        }
        Collections.sort(extras);
        ordered.addAll(extras);
        return ordered;
    }

    static RuntimePluginInfo parsePlugin(JSONObject payload, String name) {
        if (payload == null || name == null || name.trim().isEmpty()) return null;
        String clean = name.trim();
        JSONObject plugins = obj(payload, "runtime_plugins");
        if (plugins == null) return null;
        JSONValue raw = plugins.get(clean);
        JSONObject entry = raw == null ? null : raw.isObject();
        if (entry == null) return null;

        boolean available = bool(entry, "available");
        String version = str(entry, "version").trim();
        String explicitStatus = str(entry, "status").trim().toLowerCase();
        String error = str(entry, "error").trim();
        if (error.isEmpty()) error = str(entry, "reason").trim();

        boolean installed;
        JSONValue installedVal = entry.get("installed");
        if (installedVal != null && installedVal.isBoolean() != null) {
            installed = installedVal.isBoolean().booleanValue();
        } else if ("not_installed".equals(explicitStatus) || "removed".equals(explicitStatus)) {
            installed = false;
        } else if ("revoked".equals(explicitStatus)) {
            installed = false;
        } else {
            installed = available || !version.isEmpty();
        }

        String status;
        if (!explicitStatus.isEmpty()) {
            status = explicitStatus;
        } else if (available) {
            status = "ready";
        } else if (!installed) {
            status = "not_installed";
        } else if (!error.isEmpty()) {
            status = "error";
        } else {
            status = "unavailable";
        }

        List<String> features = new ArrayList<>();
        for (JSONValue fv : values(entry, "features")) {
            if (fv.isString() != null && !fv.isString().stringValue().trim().isEmpty()) {
                features.add(fv.isString().stringValue().trim());
            }
        }

        List<String> models = extractModels(payload, entry, clean);
        return new RuntimePluginInfo(clean, installed, available, status, version, features, models, error);
    }

    static List<String> extractModels(JSONObject payload, JSONObject pluginEntry, String delegate) {
        Set<String> modelSet = new LinkedHashSet<>();
        if (pluginEntry != null) {
            for (JSONValue mv : values(pluginEntry, "models")) {
                if (mv.isString() != null && !mv.isString().stringValue().trim().isEmpty()) {
                    modelSet.add(mv.isString().stringValue().trim());
                }
            }
        }
        if (modelSet.isEmpty() && payload != null && delegate != null && !delegate.isEmpty()) {
            JSONObject providers = obj(payload, "runtime_providers");
            if (providers != null) {
                for (JSONValue pv : values(providers, delegate)) {
                    JSONObject prov = pv.isObject();
                    if (prov == null) continue;
                    String pid = str(prov, "id").trim();
                    boolean prefix = "true".equals(str(prov, "prefix_model"));
                    for (JSONValue mv : values(prov, "models")) {
                        if (mv.isString() == null) continue;
                        String m = mv.isString().stringValue().trim();
                        if (m.isEmpty()) continue;
                        modelSet.add((prefix && !pid.isEmpty()) ? (pid + "/" + m) : m);
                    }
                }
            }
        }
        return new ArrayList<>(modelSet);
    }

    static String installLabel(RuntimePluginInfo info) {
        if ("revoked".equals(info.status)) {
            return Labels.t("seats.runtimePlugins.revoked", "권한 회수됨");
        }
        return info.installed
                ? Labels.t("seats.runtimePlugins.installed", "설치됨")
                : Labels.t("seats.runtimePlugins.notInstalled", "미설치");
    }

    static String installTone(RuntimePluginInfo info) {
        if ("revoked".equals(info.status)) return "error";
        return info.installed ? "done" : "neutral";
    }

    static String availabilityLabel(RuntimePluginInfo info) {
        if (info.available) return Labels.t("seats.runtimePlugins.available", "사용 가능");
        if ("revoked".equals(info.status)) return Labels.t("seats.runtimePlugins.blocked", "차단됨");
        if ("disabled".equals(info.status)) return Labels.t("seats.runtimePlugins.disabled", "비활성");
        if ("error".equals(info.status)) return Labels.t("seats.runtimePlugins.error", "장애");
        return Labels.t("seats.runtimePlugins.unavailable", "사용 불가");
    }

    static String availabilityTone(RuntimePluginInfo info) {
        if (info.available) return "done";
        if ("revoked".equals(info.status) || "error".equals(info.status)) return "error";
        return "warn";
    }

    static String unavailableReason(RuntimePluginInfo info) {
        if (info.available) return "";
        if (!info.error.isEmpty()) return info.error;
        if ("revoked".equals(info.status)) {
            return Labels.t("seats.runtimePlugins.reasonRevoked", "플러그인 권한이 회수되어 실행할 수 없습니다. 기존 설정은 보존됩니다.");
        }
        if ("disabled".equals(info.status)) {
            return Labels.t("seats.runtimePlugins.reasonDisabled", "플러그인이 비활성화되어 있습니다. 기존 설정은 보존됩니다.");
        }
        if (!info.installed) {
            return Labels.t("seats.runtimePlugins.reasonNotInstalled", "런타임 플러그인이 설치되지 않았습니다. 기존 설정은 보존됩니다.");
        }
        return Labels.t("seats.runtimePlugins.reasonUnavailable", "플러그인은 설치되어 있으나 실행 바이너리 또는 런타임 점검이 준비되지 않았습니다.");
    }

    private static String formatModelsSummary(List<String> models) {
        if (models == null || models.isEmpty()) {
            return Labels.t("seats.runtimePlugins.modelsDefault", "기본 모델");
        }
        int limit = Math.min(models.size(), 3);
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < limit; i++) {
            if (i > 0) sb.append(", ");
            sb.append(models.get(i));
        }
        if (models.size() > limit) {
            sb.append(" +").append(models.size() - limit);
        }
        return sb.toString();
    }

    private static String formatFeaturesSummary(List<String> features) {
        if (features == null || features.isEmpty()) {
            return Labels.t("seats.runtimePlugins.featuresNone", "없음");
        }
        return String.join(", ", features);
    }

    static void renderRuntimePluginsPanel(Seats host, JSONObject payload) {
        List<String> names = orderedPluginNames(payload);
        if (names.isEmpty()) return;

        List<RuntimePluginInfo> infos = new ArrayList<>();
        int installedCount = 0;
        int availableCount = 0;
        for (String name : names) {
            RuntimePluginInfo info = parsePlugin(payload, name);
            if (info == null) continue;
            infos.add(info);
            if (info.installed) installedCount++;
            if (info.available) availableCount++;
        }
        if (infos.isEmpty()) return;

        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.className = "flow-panel form-panel runtime-plugins-panel";
        panel.setAttribute("data-runtime-plugins-panel", "true");
        if (host.runtimePluginsOpen) panel.open = true;
        panel.addEventListener("toggle", evt -> host.runtimePluginsOpen = panel.open);

        HTMLElement sum = add(panel, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.GEARS);
        String summaryCount = Labels.t("seats.runtimePlugins.summaryCount", "설치 {0}/{1} · 사용 가능 {2}/{1}")
                .replace("{0}", String.valueOf(installedCount))
                .replace("{1}", String.valueOf(infos.size()))
                .replace("{2}", String.valueOf(availableCount));
        add(sum, "span", Labels.t("seats.runtimePlugins.title", "런타임 플러그인 상태") + " (" + summaryCount + ")");

        add(panel, "p", Labels.t("seats.runtimePlugins.hint",
                "OpenCode·Codex·Magi 런타임 플러그인의 설치 여부와 실제 실행 가용성, 버전·모델·기능을 구분해 표시합니다. 미설치·회수·장애 상태에서도 기존 컴패니언 설정은 보존됩니다."))
                .className = "panel-sub";

        HTMLElement list = add(panel, "div", "");
        list.className = "ci-checks-list";

        for (RuntimePluginInfo info : infos) {
            HTMLElement row = add(list, "div", "");
            row.className = "ci-check-row settings-list-row";
            row.setAttribute("data-runtime-plugin", info.name);
            row.setAttribute("data-runtime-installed", info.installed ? "true" : "false");
            row.setAttribute("data-runtime-available", info.available ? "true" : "false");
            row.setAttribute("data-runtime-status", info.status);

            HTMLElement left = add(row, "div", "");
            left.className = "ci-check-main";
            Icons.inline(left, info.available ? Icons.CIRCLE_CHECK_SOLID : Icons.GEARS);
            add(left, "strong", info.name);

            HTMLElement installBadge = add(left, "span", installLabel(info));
            installBadge.className = "badge " + installTone(info);
            installBadge.setAttribute("data-runtime-install-badge", info.name);

            HTMLElement availBadge = add(left, "span", availabilityLabel(info));
            availBadge.className = "badge " + availabilityTone(info);
            availBadge.setAttribute("data-runtime-avail-badge", info.name);

            HTMLElement verCode = add(left, "code", info.version.isEmpty() ? "-" : info.version);
            verCode.setAttribute("data-runtime-version", info.name);

            HTMLElement right = add(row, "div", "");
            right.className = "ci-check-meta";

            HTMLElement featSpan = add(right, "small",
                    Labels.t("seats.runtimePlugins.featuresLabel", "기능") + ": " + formatFeaturesSummary(info.features));
            featSpan.setAttribute("data-runtime-features", info.name);

            HTMLElement modelSpan = add(right, "small",
                    Labels.t("seats.runtimePlugins.modelsLabel", "모델") + ": " + formatModelsSummary(info.models));
            modelSpan.setAttribute("data-runtime-models", info.name);

            String reason = unavailableReason(info);
            if (!reason.isEmpty()) {
                HTMLElement reasonEl = add(right, "small", reason);
                reasonEl.setAttribute("data-tone", "error".equals(availabilityTone(info)) ? "error" : "warn");
                reasonEl.setAttribute("data-runtime-reason", info.name);
            }
        }

        host.root().appendChild(panel);
    }

    static void renderInlineRuntimeStatus(HTMLElement container, JSONObject payload, String delegate) {
        if (container == null) return;
        container.textContent = "";
        RuntimePluginInfo info = parsePlugin(payload, delegate);
        if (info == null) {
            container.removeAttribute("data-runtime-inline-delegate");
            container.removeAttribute("data-runtime-installed");
            container.removeAttribute("data-runtime-available");
            container.removeAttribute("data-runtime-status");
            container.setAttribute("hidden", "");
            return;
        }
        container.removeAttribute("hidden");
        container.setAttribute("data-runtime-inline-delegate", info.name);
        container.setAttribute("data-runtime-installed", info.installed ? "true" : "false");
        container.setAttribute("data-runtime-available", info.available ? "true" : "false");
        container.setAttribute("data-runtime-status", info.status);

        HTMLElement head = add(container, "div", "");
        head.className = "ci-check-main";
        add(head, "strong", info.name);

        HTMLElement installBadge = add(head, "span", installLabel(info));
        installBadge.className = "badge " + installTone(info);

        HTMLElement availBadge = add(head, "span", availabilityLabel(info));
        availBadge.className = "badge " + availabilityTone(info);

        if (!info.version.isEmpty()) {
            add(head, "code", info.version);
        }
        if (!info.features.isEmpty()) {
            add(head, "small", Labels.t("seats.runtimePlugins.featuresLabel", "기능") + ": " + String.join(", ", info.features));
        }

        String reason = unavailableReason(info);
        if (!reason.isEmpty()) {
            HTMLElement note = add(container, "p", reason);
            note.className = "panel-sub";
            note.setAttribute("data-tone", "error".equals(availabilityTone(info)) ? "error" : "warn");
            note.setAttribute("data-runtime-inline-reason", info.name);
        }
    }

    static void appendSeatCardRuntimePluginNotice(HTMLElement cardEl, JSONObject payload, String delegate) {
        if (cardEl == null) return;
        RuntimePluginInfo info = parsePlugin(payload, delegate);
        if (info == null || info.available) return;
        HTMLElement notice = add(cardEl, "div", "");
        notice.className = "field";
        notice.setAttribute("data-seat-runtime-warning", info.name);
        notice.setAttribute("data-runtime-installed", info.installed ? "true" : "false");
        notice.setAttribute("data-runtime-available", "false");
        notice.setAttribute("data-runtime-status", info.status);

        HTMLElement lbl = add(notice, "span", Labels.t("seats.runtimePlugins.pluginStatusLabel", "플러그인 상태"));
        lbl.className = "field-label";

        HTMLElement val = add(notice, "span", "");
        val.className = "field-value";
        HTMLElement instBadge = add(val, "span", installLabel(info));
        instBadge.className = "badge " + installTone(info);
        val.appendChild(DomGlobal.document.createTextNode(" "));
        HTMLElement availBadge = add(val, "span", availabilityLabel(info));
        availBadge.className = "badge " + availabilityTone(info);
        if (!info.version.isEmpty()) {
            val.appendChild(DomGlobal.document.createTextNode(" "));
            add(val, "code", info.version);
        }
        String reason = unavailableReason(info);
        if (!reason.isEmpty()) {
            HTMLElement reasonEl = add(cardEl, "p", reason);
            reasonEl.className = "panel-sub";
            reasonEl.setAttribute("data-seat-runtime-reason", info.name);
            reasonEl.setAttribute("data-tone", "error".equals(availabilityTone(info)) ? "error" : "warn");
        }
    }
}
