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

final class SettingsDoctorPanel {
    final Settings host;
    SettingsDoctorPanel(Settings host) { this.host = host; }

    void renderDoctorPanel() {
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
            if (host.doctorLoading) return;
            host.doctorLoading = true;
            body.textContent = "";
            add(body, "p", Labels.t("settings.s013", "커널 샌드박스, CLI 하네스 4종, Vault, 커넥터 상태를 점검하는 중…"));
            Host.runDoctor(jsonStr -> {
                host.doctorLoading = false;
                host.lastDoctorJson = jsonStr == null ? "" : jsonStr;
                populateDoctorBody(body, host.lastDoctorJson);
            });
        };

        HTMLElement runBtn = actionWithIcon(head, Labels.t("settings.s014", "진단 실행"), runProbe, false, Icons.ARROWS_ROTATE, false);
        runBtn.id = "run-doctor-btn";

        if (host.lastDoctorJson.isEmpty()) {
            runProbe.run();
        } else {
            populateDoctorBody(body, host.lastDoctorJson);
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


    private static void doctorSummaryCell(HTMLElement grid, String label, String value, Icons.Icon icon) {
        HTMLElement cell = add(grid, "div", "");
        cell.className = "inbox-summary-cell";
        HTMLElement lbl = add(cell, "span", "");
        if (icon != null) Icons.inline(lbl, icon);
        lbl.appendChild(DomGlobal.document.createTextNode(label));
        add(cell, "strong", value);
    }

}
