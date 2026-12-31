package dev.sayaya.nerv.releases;

import dev.sayaya.nerv.components.EntityLinks;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONValue;
import com.google.gwt.storage.client.Storage;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.bridge.MilestoneMode;
import dev.sayaya.nerv.components.FlowGraph;
import com.google.gwt.json.client.JSONString;
import elemental2.dom.DOMRect;
import elemental2.dom.DomGlobal;
import elemental2.dom.DragEvent;
import elemental2.dom.Element;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.HTMLInputElement;
import elemental2.dom.KeyboardEvent;
import elemental2.dom.NodeList;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;


final class MilestoneDetailModal {
    // A card and its open dialog can render the same checklist simultaneously.
    private static int nextChecklistId;

    final Releases host;

    MilestoneDetailModal(Releases host) {
        this.host = host;
    }

    static String labelColorClass(String label) {
        if (label == null) return "tone-neutral";
        String l = label.trim().toLowerCase();
        if (l.contains("보안") || l.contains("sec") || l.contains("긴급") || l.contains("hotfix")) return "tone-error";
        if (l.contains("qa") || l.contains("테스트") || l.contains("test")) return "tone-blue";
        if (l.contains("db") || l.contains("마이그레이션") || l.contains("data")) return "tone-amber";
        if (l.contains("성능") || l.contains("perf")) return "tone-purple";
        if (l.contains("인프라") || l.contains("infra") || l.contains("ops")) return "tone-teal";
        return "tone-neutral";
    }

    private static boolean matchesSoak(JSONObject report, String milestone, String stage) {
        return report != null && milestone != null && !milestone.isEmpty()
                && (milestone.equals(str(report, "soak_milestone_id"))
                    || milestone.equals(str(report, "deployment_milestone_id")))
                && str(report, "stage_id").equals(stage);
    }

    // Only replace this section when a new sampled snapshot arrives. Leave
    // the operator's in-progress checklist, evidence and comment edits intact.
    void updateSoak(Element dialog, String relId) {
        HTMLElement section = (HTMLElement) dialog.querySelector("[data-soak]");
        if (section == null) return;
        JSONObject report = host.soakReports.get(relId);
        if (!matchesSoak(report, dialog.getAttribute("data-milestone-id"), section.getAttribute("data-soak"))) {
            report = null;
        }
        String signature = report == null ? "-" : report.toString();
        if (signature.equals(section.getAttribute("data-snapshot"))) return;
        section.setAttribute("data-snapshot", signature);
        section.textContent = "";
        add(section, "h3", Labels.t("releases.soak.title", "서버 관측 · 참고용"));
        if (report == null) {
            add(section, "p", Labels.t("releases.soak.unavailable", "계측 정보 없음 · 실행 버전과 권한을 확인하세요."));
            return;
        }
        add(section, "p", Labels.t("releases.soak.optional", "관측값과 누락은 릴리즈 판정에 자동 반영되지 않습니다.")).className = "panel-sub";
        field(section, Labels.t("releases.soak.binary", "실행 SHA"), str(report, "sha"));
        field(section, Labels.t("releases.soak.candidate", "후보 SHA"), str(report, "candidate_sha"));
        if (bool(report, "external")) {
            field(section, Labels.t("releases.soak.source", "근거"), str(report, "source"));
            if (num(report, "samples") > 0 && !str(report, "errors").isEmpty()) {
                field(section, "UTC", str(report, "from") + " → " + str(report, "to"));
                field(section, Labels.t("releases.soak.counts", "표본 / 오류"), counts(report, "samples", "errors"));
            } else {
                add(section, "p", Labels.t("releases.soak.noEvidence", "관측 미확인 · 관측원과 배포 SHA, 표본 시각을 확인하세요."));
                for (JSONValue gap : values(report, "gaps")) add(section, "code", gap.isString().stringValue());
            }
            return;
        }
        String smoke = str(report, "authenticated_console_smoke");
        if (!smoke.isEmpty()) field(section, Labels.t("releases.soak.smoke", "인증 콘솔 점검 · SHA/실행 ID"), smoke);
        if (!str(report, "since").isEmpty()) field(section, Labels.t("releases.soak.since", "자체 배포 완료 (UTC)"), str(report, "since"));
        field(section, Labels.t("releases.soak.instance", "인스턴스"), str(report, "instance") + " · " + str(report, "started"));
        field(section, Labels.t("releases.soak.source", "근거"), str(report, "source"));
        String unknown = Labels.t("releases.soak.unknown", "미확인");
        String restarts = str(report, "restarts");
        field(section, Labels.t("releases.soak.restarts", "배포 후 재시작"), restarts.isEmpty() ? unknown : restarts);
        if (!str(report, "from").isEmpty()) {
            field(section, "UTC", str(report, "from") + " → " + str(report, "to"));
            field(section, Labels.t("releases.soak.samples", "RSS 표본 / 누락"), str(report, "samples") + " / " + str(report, "rss_missing"));
            if (num(report, "samples") > 0) {
                field(section, Labels.t("releases.soak.rss", "RSS 처음 / 마지막 / 최대 (MiB)"),
                    mib(report, "rss_first_bytes") + " / " + mib(report, "rss_last_bytes") + " / " + mib(report, "rss_peak_bytes"));
            }
        }
        if (obj(report, "ws") != null) {
            add(section, "p", Labels.t("releases.soak.legend", "연결 표본 / 신규 / 활성 / 정상 종료 / 비정상 종료 / 전송 오류"));
            for (String key : new String[]{"ws", "sse"}) {
                JSONObject t = obj(report, key);
                field(section, key.equals("ws") ? "WebSocket" : "SSE", num(t, "observed") == 0
                    ? Labels.t("releases.soak.empty", "표본 없음")
                    : counts(t, "observed", "opened", "active", "normal", "abnormal", "write_errors"));
            }
            field(section, Labels.t("releases.soak.tls", "TLS · 인증서 / 평문 / 시간 초과 / EOF / 기타"),
                obj(report, "tls") == null ? Labels.t("releases.soak.noTLS", "이 프로세스에서 TLS 미관측") : counts(obj(report, "tls"), "certificate", "plain_http", "timeout", "eof", "other"));
        }
        for (JSONValue reason : values(report, "gaps")) {
            String code = reason.isString().stringValue();
            add(section, "p", Labels.t("releases.soak." + code, code)).className = "panel-sub";
        }
        add(section, "p", Labels.t("releases.soak.resume", str(report, "resume")));
    }

    private static String counts(JSONObject data, String... keys) {
        List<String> parts = new ArrayList<>();
        for (String key : keys) parts.add(str(data, key));
        return String.join(" / ", parts);
    }

    private static String mib(JSONObject data, String key) {
        return "" + Math.round(num(data, key) / 104857.6) / 10.0;
    }

    static String dueDateUrgencyTone(String dueDate, boolean done) {
        if (done || dueDate == null || dueDate.length() < 10) return "is-normal";
        String today = currentIsoDate();
        int cmp = dueDate.substring(0, 10).compareTo(today);
        if (cmp < 0) return "is-overdue";
        if (cmp == 0) return "is-soon";
        return "is-normal";
    }

    static native String basePathPrefix() /*-{
        return ($wnd.__nervBase || "");
    }-*/;

    static native String currentIsoDate() /*-{
        var d = new Date();
        var y = d.getFullYear();
        var m = String(d.getMonth() + 1); if (m.length < 2) m = "0" + m;
        var day = String(d.getDate()); if (day.length < 2) day = "0" + day;
        return y + "-" + m + "-" + day;
    }-*/;

    static boolean isMdChecked(Element el) {
        if (el == null) return false;
        Object v = jsinterop.base.Js.asPropertyMap(el).get("checked");
        if (v instanceof Boolean) return (Boolean) v;
        return el.hasAttribute("checked");
    }

    static void setMdChecked(Element el, boolean checked) {
        if (el == null) return;
        jsinterop.base.Js.asPropertyMap(el).set("checked", checked);
        if (checked) el.setAttribute("checked", "");
        else el.removeAttribute("checked");
    }

    static HTMLElement mdTextField(Element parent, String label, String placeholder, String value, String type, String extraClass, boolean disabled) {
        HTMLElement tf = add(parent, "md-outlined-text-field", "");
        if (extraClass != null && !extraClass.isEmpty()) tf.className = extraClass;
        if (type != null && !type.isEmpty() && !"text".equals(type)) tf.setAttribute("type", type);
        if (label != null && !label.isEmpty()) {
            tf.setAttribute("label", label);
            tf.setAttribute("aria-label", label);
        } else if (placeholder != null && !placeholder.isEmpty()) {
            tf.setAttribute("aria-label", placeholder);
        }
        if (placeholder != null && !placeholder.isEmpty()) tf.setAttribute("placeholder", placeholder);
        if (disabled) tf.setAttribute("disabled", "");
        if (value != null && !value.isEmpty()) {
            tf.setAttribute("value", value);
            setFieldValue(tf, value);
        }
        return tf;
    }

    static HTMLElement mdSelectOption(Element select, String value, String label, boolean selected) {
        HTMLElement opt = add(select, "md-select-option", "");
        opt.setAttribute("value", value == null ? "" : value);
        if (selected) {
            opt.setAttribute("selected", "");
            jsinterop.base.Js.asPropertyMap(opt).set("selected", true);
        }
        add(opt, "div", label == null ? "" : label).setAttribute("slot", "headline");
        return opt;
    }

    static void closeModalSilently() {
        Element existing = DomGlobal.document.getElementById("ms-detail-modal");
        if (existing != null) {
            existing.setAttribute("data-silent-close", "1");
            jsinterop.base.Js.asPropertyMap(existing).set("open", false);
            existing.removeAttribute("open");
            if (existing.parentNode != null) existing.parentNode.removeChild(existing);
        }
    }

    void openMilestoneDetailModal(String relId, String msId, String stageId, JSONObject mRel, JSONObject m, String badgeText, String badgeTone, boolean editable) {
        openMilestoneDetailModal(relId, msId, stageId, mRel, m, badgeText, badgeTone, editable, true);
    }

    void openMilestoneDetailModal(String relId, String msId, String stageId, JSONObject mRel, JSONObject m, String badgeText, String badgeTone, boolean canEditRelease, boolean syncUrl) {
        // Publication scope is a planning decision. Keep ordinary edits locked on both entry paths.
        boolean editable = canEditRelease && host.pendingUpstreamStagesForMilestone(mRel, stageId).isEmpty();
        closeModalSilently();

        if (syncUrl) {
            Releases.currentGateway.syncURL("/releases/" + URL.encodePathSegment(relId) + "?milestone=" + URL.encodeQueryString(msId), false);
        }

        HTMLElement dialog = (HTMLElement) DomGlobal.document.createElement("md-dialog");
        dialog.id = "ms-detail-modal";
        dialog.className = "ms-modal-dialog";
        dialog.setAttribute("data-release-id", relId == null ? "" : relId);
        dialog.setAttribute("data-milestone-id", msId == null ? "" : msId);
        final boolean[] urlRestored = new boolean[]{false};
        Runnable closeDialog = () -> {
            jsinterop.base.Js.asPropertyMap(dialog).set("open", false);
            dialog.removeAttribute("open");
            if (dialog.parentNode != null) dialog.parentNode.removeChild(dialog);
        };
        Runnable restoreUrlIfNeeded = () -> {
            if (urlRestored[0] || "1".equals(dialog.getAttribute("data-silent-close"))) return;
            urlRestored[0] = true;
            Releases.currentGateway.syncURL("/releases/" + URL.encodePathSegment(relId), false);
        };
        Runnable close = () -> {
            closeDialog.run();
            restoreUrlIfNeeded.run();
        };
        dialog.addEventListener("closed", evt -> {
            if (dialog.parentNode != null) dialog.parentNode.removeChild(dialog);
            restoreUrlIfNeeded.run();
        });

        HTMLElement head = add(dialog, "div", "");
        head.setAttribute("slot", "headline");
        head.className = "ms-modal-head";
        HTMLElement headLeft = add(head, "div", "");
        headLeft.className = "ms-modal-title-wrap";
        HTMLElement subMeta = add(headLeft, "div", "");
        subMeta.className = "ms-modal-sub";
        if (!stageId.isEmpty()) add(subMeta, "span", stageId).className = "ms-stage-chip";
        HTMLElement modalIdCode = add(subMeta, "code", "");
        if (!EntityLinks.routeFor(relId).isEmpty()) {
            EntityLinks.link(modalIdCode, relId, relId, "", () -> {
                dialog.setAttribute("data-silent-close", "1");
                closeDialog.run();
            });
            modalIdCode.appendChild(DomGlobal.document.createTextNode(" / " + msId));
        } else {
            modalIdCode.textContent = relId + " / " + msId;
        }
        add(subMeta, "span", badgeText).className = "badge " + badgeTone;
        if (MilestoneMode.AGENT_AUTO.matches(str(m, "mode"))) {
            MilestoneKanban.renderVerification(subMeta, m, mRel);
        }
        String verificationCaseId = str(m, "verification_case_id").trim();
        if (!verificationCaseId.isEmpty()) {
            HTMLElement vcLink = add(subMeta, "button", Labels.t("releases.ms.verifyCaseLink", "검증 케이스") + " " + verificationCaseId);
            vcLink.setAttribute("type", "button");
            vcLink.className = "ms-stage-chip is-link ms-verify-case-link";
            vcLink.setAttribute("data-verification-case-id", verificationCaseId);
            vcLink.addEventListener("click", evt -> {
                dialog.setAttribute("data-silent-close", "1");
                closeDialog.run();
                Releases.currentGateway.go("/cases/" + URL.encodePathSegment(verificationCaseId));
            });
        }
        add(headLeft, "h3", str(m, "title").isEmpty() ? msId : str(m, "title"));
        HTMLElement closeBtn = add(head, "md-icon-button", "×");
        closeBtn.className = "ms-modal-close";
        closeBtn.setAttribute("aria-label", Labels.t("releases.ms.close", "닫기"));
        closeBtn.addEventListener("click", evt -> close.run());

        HTMLElement body = add(dialog, "div", "");
        body.setAttribute("slot", "content");
        body.className = "ms-modal-body";
        JSONObject observation = host.soakReports.get(relId);
        if (matchesSoak(observation, msId, str(m, "stage_id"))) {
            add(body, "section", "").setAttribute("data-soak", str(m, "stage_id"));
            updateSoak(dialog, relId);
        }

        if ("out-of-band-deploy".equals(msId) && MilestoneMode.AGENT_AUTO.matches(str(m, "mode"))) {
            publicationSection(body, mRel, m, relId, msId, canEditRelease, close);
        }

        // 1. Assignee + Due Date row
        HTMLElement metaGrid = add(body, "div", "");
        metaGrid.className = "ms-modal-meta-grid";
        HTMLElement ownerIn = mdTextField(
                metaGrid,
                Labels.t("releases.s030", "담당자"),
                Labels.t("releases.ms.ownerPlaceholder", "담당자 이름 또는 에이전트"),
                str(m, "owner_seat").trim(),
                "text",
                "ms-owner-input ms-modal-owner",
                !editable
        );
        Icons.slot(ownerIn, "leading-icon", Icons.USERS);
        if (editable) {
            final String[] lastOwner = new String[]{str(m, "owner_seat").trim()};
            ownerIn.addEventListener("blur", evt -> {
                String v = fieldValue(ownerIn).trim();
                if (!v.equals(lastOwner[0])) {
                    lastOwner[0] = v;
                    JSONObject p = new JSONObject();
                    p.put("owner_seat", new JSONString(v));
                    Releases.currentGateway.updateMilestoneMeta(relId, msId, p.toString());
                }
            });
        }

        HTMLElement dueIn = mdTextField(
                metaGrid,
                Labels.t("releases.ms.dueDate", "마감일"),
                "",
                str(m, "due_date").trim(),
                "date",
                "ms-owner-input ms-modal-due",
                !editable
        );
        Icons.slot(dueIn, "leading-icon", Icons.CLOCK);
        if (editable) {
            dueIn.addEventListener("change", evt -> {
                JSONObject p = new JSONObject();
                p.put("due_date", new JSONString(fieldValue(dueIn).trim()));
                Releases.currentGateway.updateMilestoneMeta(relId, msId, p.toString());
            });
        }

        // Stage assignment selector for manual milestones
        if (str(m, "workflow").trim().isEmpty() && mRel != null) {
            List<String> relStages = new ArrayList<>(host.strings(mRel, "target_ids"));
            String relProj = str(mRel, "project_id").trim();
            if (!relProj.isEmpty() && !relStages.contains(relProj)) relStages.add(relProj);
            if (!relStages.isEmpty()) {
                HTMLElement stSel = add(metaGrid, "md-outlined-select", "");
                stSel.className = "ms-owner-input";
                stSel.setAttribute("label", Labels.t("releases.prop.stageAria", "소속 스테이지"));
                Icons.slot(stSel, "leading-icon", Icons.DIAGRAM_PROJECT);
                if (!editable) stSel.setAttribute("disabled", "");
                for (String sid : relStages) {
                    mdSelectOption(stSel, sid, sid, sid.equals(stageId));
                }
                mdSelectOption(stSel, "", Labels.t("releases.prop.stageGlobal", "공통 (전체)"), stageId == null || stageId.isEmpty());
                setFieldValue(stSel, stageId == null ? "" : stageId);
                if (editable) {
                    stSel.addEventListener("change", evt -> {
                        JSONObject p = new JSONObject();
                        p.put("stage_id", new JSONString(fieldValue(stSel).trim()));
                        Releases.currentGateway.updateMilestoneMeta(relId, msId, p.toString());
                    });
                }
            }
        }

        // 1.5 CI Failure summary & log excerpt (when failed/cancelled)
        String failureSummary = str(m, "failure_summary").trim();
        String failureLog = str(m, "failure_log").trim();
        if (!failureSummary.isEmpty() || !failureLog.isEmpty()) {
            HTMLElement failSec = add(body, "section", "");
            failSec.className = "ms-modal-section ms-failure-section";
            HTMLElement failH = add(failSec, "h4", "");
            failH.className = "nerv-icon-inline";
            Icons.inline(failH, Icons.BUG, "sm");
            add(failH, "span", Labels.t("releases.ms.failureLogTitle", "CI 실패 로그"));
            if (!failureSummary.isEmpty()) {
                HTMLElement sumEl = add(failSec, "p", failureSummary);
                sumEl.className = "ms-failure-summary";
            }
            if (!failureLog.isEmpty()) {
                HTMLElement details = add(failSec, "details", "");
                details.className = "ms-failure-details";
                details.setAttribute("open", "");
                add(details, "summary", Labels.t("releases.ms.failureLogToggle", "에러 로그 발췌 보기/접기"));
                HTMLElement pre = add(details, "pre", failureLog);
                pre.className = "ms-failure-log";
            }
        }

        // 2. Labels section (works on BOTH manual and CI-auto!)
        HTMLElement lblSec = add(body, "section", "");
        lblSec.className = "ms-modal-section";
        HTMLElement lblH = add(lblSec, "h4", "");
        lblH.className = "nerv-icon-inline";
        Icons.inline(lblH, Icons.THUMBTACK, "sm");
        add(lblH, "span", Labels.t("releases.ms.labels", "라벨"));
        Set<String> activeLabels = new LinkedHashSet<>(host.strings(m, "labels"));
        HTMLElement lblWrap = add(lblSec, "div", "");
        lblWrap.className = "ms-modal-labels";
        Runnable saveLabels = () -> {
            JSONArray la = new JSONArray();
            int idx = 0;
            for (String l : activeLabels) la.set(idx++, new JSONString(l));
            JSONObject p = new JSONObject();
            p.put("labels", la);
            Releases.currentGateway.updateMilestoneMeta(relId, msId, p.toString());
        };
        Runnable[] rebuildLabels = new Runnable[1];
        rebuildLabels[0] = () -> {
            lblWrap.innerHTML = "";
            HTMLElement chipSet = add(lblWrap, "md-chip-set", "");
            chipSet.className = "ms-modal-label-chips";
            Set<String> allChoices = new LinkedHashSet<>(java.util.Arrays.asList(
                Labels.t("releases.label.security", "보안"),
                "QA",
                "DB",
                Labels.t("releases.label.perf", "성능"),
                Labels.t("releases.label.infra", "인프라"),
                Labels.t("releases.label.urgent", "긴급")
        ));
            allChoices.addAll(activeLabels);
            for (String choice : allChoices) {
                boolean on = activeLabels.contains(choice);
                if (!editable && !on) continue;
                HTMLElement chip = add(chipSet, "md-filter-chip", "");
                chip.setAttribute("label", choice);
                chip.className = "ms-label-chip " + labelColorClass(choice) + (on ? " is-active" : " is-inactive");
                if (on) {
                    jsinterop.base.Js.asPropertyMap(chip).set("selected", true);
                    chip.setAttribute("selected", "");
                }
                if (!editable) chip.setAttribute("disabled", "");
                if (editable) {
                    chip.addEventListener("click", evt -> {
                        if (activeLabels.contains(choice)) activeLabels.remove(choice);
                        else activeLabels.add(choice);
                        rebuildLabels[0].run();
                        saveLabels.run();
                    });
                }
            }
            if (editable) {
                HTMLElement customLbl = mdTextField(
                        lblWrap,
                        "",
                        Labels.t("releases.ms.customLabelPlaceholder", "+ 커스텀 라벨 (Enter)"),
                        "",
                        "text",
                        "ms-chk-add ms-label-custom-in ms-modal-label",
                        false
                );
                customLbl.addEventListener("keydown", evt -> {
                    KeyboardEvent ke = (KeyboardEvent) evt;
                    if ("Enter".equals(ke.key)) {
                        ke.preventDefault();
                        String v = fieldValue(customLbl).trim();
                        if (!v.isEmpty()) {
                            activeLabels.add(v);
                            rebuildLabels[0].run();
                            saveLabels.run();
                        }
                    }
                });
            }
        };
        rebuildLabels[0].run();

        // 3. Checklist section (works on BOTH manual and CI-auto!)
        HTMLElement chkSec = add(body, "section", "");
        chkSec.className = "ms-modal-section";
        renderMilestoneChecklist(chkSec, relId, msId, host.objects(m, "checklist"), editable, MilestoneKanban.offline(m));

        // 4. Attachments section (external links)
        HTMLElement attSec = add(body, "section", "");
        attSec.className = "ms-modal-section";
        add(attSec, "h4", Labels.t("releases.ms.attachments", "첨부 링크"));
        List<JSONObject> atts = new ArrayList<>();
        for (JSONObject a : host.objects(m, "attachments")) {
            JSONObject copy = new JSONObject();
            copy.put("id", new JSONString(str(a, "id")));
            copy.put("title", new JSONString(str(a, "title")));
            copy.put("url", new JSONString(str(a, "url")));
            atts.add(copy);
        }
        HTMLElement attList = add(attSec, "div", "");
        attList.className = "ms-att-list";
        Runnable saveAtts = () -> {
            JSONArray aa = new JSONArray();
            for (int i = 0; i < atts.size(); i++) aa.set(i, atts.get(i));
            JSONObject p = new JSONObject();
            p.put("attachments", aa);
            Releases.currentGateway.updateMilestoneMeta(relId, msId, p.toString());
        };
        Runnable[] rebuildAtts = new Runnable[1];
        rebuildAtts[0] = () -> {
            attList.innerHTML = "";
            if (atts.isEmpty()) {
                add(attList, "span", Labels.t("releases.ms.noAttachments", "등록된 첨부 링크가 없습니다.")).className = "ms-empty-muted";
            }
            for (int i = 0; i < atts.size(); i++) {
                final int pos = i;
                JSONObject a = atts.get(i);
                String u = str(a, "url");
                String t = str(a, "title").isEmpty() ? u : str(a, "title");
                HTMLElement row = add(attList, "div", "");
                row.className = "ms-att-item";
                boolean isLocalApi = u.startsWith("/api/releases/") && u.contains("/attachments/");
                String href = isLocalApi ? (basePathPrefix() + u) : u;
                if (host.isSafeHttpUrl(u) || isLocalApi) {
                    HTMLElement leftWrap = add(row, "div", "");
                    leftWrap.className = "ms-att-left";
                    String lowerTitle = t.toLowerCase();
                    if (isLocalApi && (lowerTitle.endsWith(".png") || lowerTitle.endsWith(".jpg") || lowerTitle.endsWith(".jpeg") || lowerTitle.endsWith(".gif") || lowerTitle.endsWith(".webp"))) {
                        HTMLElement img = add(leftWrap, "img", "");
                        img.setAttribute("src", href);
                        img.setAttribute("alt", t);
                        img.className = "ms-att-thumb";
                    }
                    HTMLElement link = add(leftWrap, "a", "📎 " + t);
                    link.setAttribute("href", href);
                    link.setAttribute("target", "_blank");
                    link.setAttribute("rel", "noopener noreferrer");
                } else {
                    add(row, "span", "📎 " + t);
                }
                if (editable) {
                    HTMLElement del = add(row, "md-icon-button", "");
                    del.className = "ms-chk-del";
                    del.setAttribute("aria-label", Labels.t("releases.ms.deleteItem", "항목 삭제"));
                    Icons.inline(del, Icons.TRASH_CAN);
                    del.addEventListener("click", evt -> {
                        atts.remove(pos);
                        rebuildAtts[0].run();
                        saveAtts.run();
                    });
                }
            }
        };
        rebuildAtts[0].run();
        if (editable) {
            HTMLElement attForm = add(attSec, "div", "");
            attForm.className = "ms-att-form";
            HTMLElement attTitle = mdTextField(attForm, "", Labels.t("releases.ms.attTitlePlaceholder", "링크 제목 (예: 대시보드)"), "", "text", "ms-owner-input ms-modal-att-title", false);
            HTMLElement attUrl = mdTextField(attForm, "", "https://...", "", "url", "ms-owner-input ms-modal-att-url", false);
            HTMLElement attBtn = add(attForm, "md-filled-tonal-button", Labels.t("releases.ms.attachBtn", "첨부"));
            attBtn.className = "ms-detail-open-btn";
            attBtn.addEventListener("click", evt -> {
                String u = fieldValue(attUrl).trim();
                if (!host.isSafeHttpUrl(u)) { attUrl.focus(); return; }
                String t = fieldValue(attTitle).trim();
                JSONObject na = new JSONObject();
                na.put("id", new JSONString("att-" + (atts.size() + 1) + "-" + System.currentTimeMillis()));
                na.put("title", new JSONString(t.isEmpty() ? u : t));
                na.put("url", new JSONString(u));
                atts.add(na);
                setFieldValue(attTitle, "");
                setFieldValue(attUrl, "");
                rebuildAtts[0].run();
                saveAtts.run();
            });

            HTMLInputElement fileIn = (HTMLInputElement) DomGlobal.document.createElement("input");
            fileIn.type = "file";
            fileIn.style.setProperty("display", "none");
            HTMLElement fileBtn = add(attForm, "md-outlined-button", Labels.t("releases.ms.attachFileBtn", "파일 첨부"));
            fileBtn.className = "ms-detail-open-btn";
            fileBtn.addEventListener("click", evt -> fileIn.click());
            fileIn.addEventListener("change", evt -> {
                if (fileIn.files == null || fileIn.files.length == 0) return;
                Object f = fileIn.files.item(0);
                Releases.currentGateway.uploadMilestoneAttachment(relId, msId, f, raw -> {
                    fileIn.value = "";
                    try {
                        JSONValue parsed = com.google.gwt.json.client.JSONParser.parseStrict(raw);
                        JSONObject res = parsed == null ? null : parsed.isObject();
                        JSONObject added = res == null ? null : obj(res, "attachment");
                        if (added != null) {
                            atts.add(added);
                            rebuildAtts[0].run();
                        }
                    } catch (Exception ignored) {}
                });
            });
            attForm.appendChild(fileIn);
        }

        // 5. Comments / Activity Log section
        HTMLElement cmtSec = add(body, "section", "");
        cmtSec.className = "ms-modal-section";
        add(cmtSec, "h4", Labels.t("releases.ms.comments", "코멘트 / 진행 메모"));
        List<JSONObject> comments = new ArrayList<>(host.objects(m, "comments"));
        HTMLElement cmtList = add(cmtSec, "div", "");
        cmtList.className = "ms-cmt-list";
        Runnable[] rebuildCmts = new Runnable[1];
        rebuildCmts[0] = () -> {
            cmtList.innerHTML = "";
            if (comments.isEmpty()) {
                add(cmtList, "span", Labels.t("releases.ms.noComments", "작성된 코멘트가 없습니다.")).className = "ms-empty-muted";
            }
            for (JSONObject c : comments) {
                HTMLElement item = add(cmtList, "div", "");
                item.className = "ms-cmt-item";
                HTMLElement ch = add(item, "div", "");
                ch.className = "ms-cmt-head";
                add(ch, "strong", str(c, "author").isEmpty() ? "operator" : str(c, "author"));
                String ts = str(c, "created_at");
                if (ts.length() > 16) ts = ts.substring(0, 16).replace("T", " ");
                if (!ts.isEmpty()) add(ch, "span", ts).className = "ms-cmt-time";
                HTMLElement cmtText = add(item, "div", "");
                cmtText.className = "ms-cmt-text";
                renderMarkdown(cmtText, str(c, "text"));
            }
        };
        rebuildCmts[0].run();
        if (editable) {
            HTMLElement cmtForm = add(cmtSec, "div", "");
            cmtForm.className = "ms-cmt-form";
            HTMLElement cmtIn = mdTextField(cmtForm, "", Labels.t("releases.ms.commentPlaceholder", "코멘트 또는 진행 메모 입력 (Enter)"), "", "text", "ms-owner-input ms-modal-comment", false);
            HTMLElement cmtBtn = add(cmtForm, "md-filled-tonal-button", Labels.t("releases.ms.postCommentBtn", "등록"));
            cmtBtn.className = "ms-detail-open-btn";
            Runnable postComment = () -> {
                String txt = fieldValue(cmtIn).trim();
                if (txt.isEmpty()) return;
                JSONObject nc = new JSONObject();
                nc.put("author", new JSONString(Labels.t("releases.ms.authorMe", "나")));
                nc.put("text", new JSONString(txt));
                nc.put("created_at", new JSONString(currentIsoDate()));
                comments.add(nc);
                setFieldValue(cmtIn, "");
                rebuildCmts[0].run();
                JSONObject p = new JSONObject();
                p.put("add_comment", new JSONString(txt));
                Releases.currentGateway.updateMilestoneMeta(relId, msId, p.toString());
            };
            cmtBtn.addEventListener("click", evt -> postComment.run());
            cmtIn.addEventListener("keydown", evt -> {
                KeyboardEvent ke = (KeyboardEvent) evt;
                if ("Enter".equals(ke.key)) { ke.preventDefault(); postComment.run(); }
            });
        }

        DomGlobal.document.body.appendChild(dialog);
        jsinterop.base.Js.asPropertyMap(dialog).set("open", true);
        dialog.setAttribute("open", "");
    }

    private void publicationSection(HTMLElement body, JSONObject rel, JSONObject m, String relId, String msId, boolean editable, Runnable close) {
        boolean offline = MilestoneKanban.offline(m);
        JSONObject scope = obj(m, "publication_scope");
        HTMLElement section = add(body, "div", "");
        section.style.setProperty("overflow-wrap", "anywhere");
        if (MilestoneKanban.recoveryOnly(m)) {
            JSONObject drill = obj(m, "deployment_proof");
            if (drill != null) add(section, "div", str(drill, "candidate_sha") + " · " + str(drill, "drill_run_id"));
            return;
        }
        JSONObject target = MilestoneKanban.publication(rel);
        if (target == null && rel != null && obj(rel, "release_policy") != null) {
            add(section, "p", Labels.t("releases.ms.noPolicy", "게시 정책 미등록 · 검증 보류"));
            return;
        }
        String workflowName = target == null ? "Workflow" : str(target, "workflow");
        String publicationKind = target == null || str(target, "method").isEmpty() ? "pages" : str(target, "method");
        if (target != null) {
            String hostName = str(target, "evidence_host");
            add(section, "div", publicationKind + " · " + workflowName + " · " + str(target, "publish_step"));
            add(section, "div", (hostName.isEmpty() ? "github.com" : hostName) + "/" + str(target, "target") + " · " + str(target, "branch"));
            if (!offline && !str(target, "guidance").isEmpty()) add(section, "p", str(target, "guidance"));
        }
        if (scope != null) {
            add(section, "div", str(scope, "approved_by") + " · " + str(scope, "approved_at") + " · " + str(scope, "reason"));
            if (offline) {
                add(section, "div", "workflow_sha256 " + str(scope, "workflow_sha256"));
                add(section, "div", "publish_run_sha256 " + str(scope, "publish_run_sha256"));
            }
        }
        JSONObject proof = obj(m, "deployment_proof");
        JSONObject call = proof == null ? null : obj(proof, offline ? "offline_call" : "pages");
        if (call != null) {
            add(section, "div", str(call, "source_sha") + " · " + str(call, "drill_run_id") + " · " + str(call, "runner"));
            if (offline) {
                add(section, "div", str(call, "destination") + " · " + str(call, "branch"));
                add(section, "div", "push " + str(call, "push_at") + " · SSH " + str(call, "ssh_at") + " · restore " + str(call, "restored_at"));
            }
            add(section, "div", str(call, "basis"));
        }
        String status = str(m, "status");
        JSONObject dep = rel == null ? null : obj(rel, "deployment");
        String sha = dep == null ? "" : str(dep, "candidate_sha");
        if (!editable || !Releases.currentGateway.canManage() || sha.isEmpty() ||
                !("pending".equals(status) || "blocked".equals(status))) return;
        HTMLElement form = add(section, "details", "");
        add(form, "summary", Labels.t("releases.ms.change", "게시 증빙 유형 변경"));
        add(form, "div", sha);
        add(form, "div", offline ? Labels.t("releases.ms.pages", "중단 중 실제 게시 증빙 필요") : Labels.t("releases.ms.offline", "격리 호출만 검증 · 원격 접속·인증·게시 미검증"));
        HTMLElement workflow = offline ? null : mdTextField(form, workflowName + " SHA-256", "", "", "text", "ms-owner-input", false);
        HTMLElement publish = offline ? null : mdTextField(form, "Publish run SHA-256", "", "", "text", "ms-owner-input", false);
        HTMLElement reason = mdTextField(form, Labels.t("releases.ms.reason", "변경 사유"), "", "", "text", "ms-owner-input", false);
        HTMLElement submit = add(form, "md-outlined-button", offline ? Labels.t("releases.ms.switchPages", "실제 게시 검증으로 변경") : Labels.t("releases.ms.switchOffline", "격리 호출 검증 승인"));
        HTMLElement error = add(form, "div", "");
        error.setAttribute("role", "alert");
        submit.addEventListener("click", evt -> {
            String why = fieldValue(reason).trim();
            String wf = offline ? "" : fieldValue(workflow).trim();
            String run = offline ? "" : fieldValue(publish).trim();
            if (why.isEmpty() || (!offline && (!wf.matches("[a-f0-9]{64}") || !run.matches("[a-f0-9]{64}")))) {
                error.textContent = Labels.t("releases.ms.invalidScope", "변경 사유와 필요한 SHA-256 값(소문자 64자리)을 확인하세요.");
                return;
            }
            if (!DomGlobal.confirm(Labels.t("releases.ms.confirmScope", "기존 chk-3을 이력에 남기고 다시 검증합니다. 변경하시겠습니까?"))) return;
            JSONObject approval = new JSONObject();
            approval.put("kind", new JSONString(offline ? publicationKind : "offline_call"));
            approval.put("candidate_sha", new JSONString(sha));
            approval.put("reason", new JSONString(why));
            approval.put("workflow_sha256", new JSONString(wf));
            approval.put("publish_run_sha256", new JSONString(run));
            JSONObject patch = new JSONObject();
            patch.put("publication_scope", approval);
            Releases.currentGateway.updateMilestoneMeta(relId, msId, patch.toString());
            close.run();
        });
    }

    void renderMilestoneChecklist(HTMLElement card, String relId, String msId, List<JSONObject> initialItems, boolean editable, boolean offline) {
        String idPrefix = "ms-check-" + (++nextChecklistId) + "-";
        HTMLElement box = add(card, "div", "");
        box.className = "ms-checklist";
        box.addEventListener("mousedown", evt -> evt.stopPropagation());
        box.addEventListener("dragstart", evt -> { evt.preventDefault(); evt.stopPropagation(); });

        List<JSONObject> items = new ArrayList<>();
        for (JSONObject it : initialItems) {
            JSONObject copy = new JSONObject();
            copy.put("id", new JSONString(str(it, "id")));
            copy.put("label", new JSONString(str(it, "label")));
            copy.put("checked", com.google.gwt.json.client.JSONBoolean.getInstance(bool(it, "checked")));
            if (!str(it, "checked_by").isEmpty()) copy.put("checked_by", new JSONString(str(it, "checked_by")));
            if (!str(it, "checked_at").isEmpty()) copy.put("checked_at", new JSONString(str(it, "checked_at")));
            items.add(copy);
        }

        Runnable saveAll = () -> {
            JSONArray arr = new JSONArray();
            for (int i = 0; i < items.size(); i++) arr.set(i, items.get(i));
            Releases.currentGateway.saveMilestoneChecklist(relId, msId, arr.toString());
        };

        Runnable[] rebuild = new Runnable[1];
        rebuild[0] = () -> {
            box.innerHTML = "";
            int doneCount = 0;
            for (JSONObject it : items) if (bool(it, "checked")) doneCount++;
            HTMLElement head = add(box, "div", "");
            head.className = "ms-chk-head";
            add(head, "span", Labels.t("releases.ms.checklist", "체크리스트")).className = "ms-chk-title";
            if (!items.isEmpty()) {
                add(head, "span", doneCount + "/" + items.size()).className = "ms-chk-ratio" + (doneCount == items.size() ? " is-done" : "");
            }
            if (!items.isEmpty()) {
                HTMLElement list = add(box, "div", "");
                list.className = "ms-chk-list";
                for (int idx = 0; idx < items.size(); idx++) {
                    final int pos = idx;
                    JSONObject it = items.get(idx);
                    boolean isChecked = bool(it, "checked");
                    HTMLElement row = add(list, "div", "");
                    row.className = "ms-chk-item" + (isChecked ? " is-checked" : "");
                    HTMLElement cb = add(row, "md-checkbox", "");
                    cb.className = "ms-chk-box";
                    cb.id = idPrefix + idx;
                    String itemLabel = str(it, "label");
                    if ("out-of-band-deploy".equals(msId) && "chk-3".equals(str(it, "id"))) {
                        itemLabel = offline ? Labels.t("releases.ms.offlineItem", "격리 서버 중단 중 독립 러너의 게시 호출 확인")
                                : Labels.t("releases.ms.pages", "중단 중 실제 게시 증빙 필요");
                    }
                    cb.setAttribute("aria-label", itemLabel);
                    setMdChecked(cb, isChecked);
                    if (!editable) cb.setAttribute("disabled", "");
                    if (editable) {
                        cb.addEventListener("change", evt -> {
                            it.put("checked", com.google.gwt.json.client.JSONBoolean.getInstance(isMdChecked(cb)));
                            rebuild[0].run();
                            saveAll.run();
                        });
                    }
                    HTMLElement lbl = add(row, "label", itemLabel);
                    lbl.setAttribute("for", cb.id);
                    lbl.className = "ms-chk-label";
                    String by = str(it, "checked_by").trim();
                    if (isChecked && !by.isEmpty()) {
                        add(row, "span", by).className = "ms-chk-by";
                    }
                    if (editable) {
                        HTMLElement del = add(row, "md-icon-button", "");
                        del.className = "ms-chk-del";
                        del.setAttribute("title", Labels.t("releases.ms.deleteItem", "항목 삭제"));
                        del.setAttribute("aria-label", Labels.t("releases.ms.deleteItem", "항목 삭제"));
                        Icons.inline(del, Icons.TRASH_CAN);
                        del.addEventListener("click", evt -> {
                            evt.stopPropagation();
                            items.remove(pos);
                            rebuild[0].run();
                            saveAll.run();
                        });
                    }
                }
            }
            if (editable) {
                HTMLElement addInput = mdTextField(
                        box,
                        "",
                        Labels.t("releases.ms.addCheckPlaceholder", "+ 체크 항목 추가 (Enter)"),
                        "",
                        "text",
                        "ms-chk-add ms-modal-chk-add",
                        false
                );
                addInput.addEventListener("keydown", evt -> {
                    KeyboardEvent ke = (KeyboardEvent) evt;
                    if ("Enter".equals(ke.key)) {
                        ke.preventDefault();
                        String txt = fieldValue(addInput).trim();
                        if (txt.isEmpty()) return;
                        JSONObject next = new JSONObject();
                        next.put("id", new JSONString("chk-" + (items.size() + 1) + "-" + System.currentTimeMillis()));
                        next.put("label", new JSONString(txt));
                        next.put("checked", com.google.gwt.json.client.JSONBoolean.getInstance(false));
                        items.add(next);
                        rebuild[0].run();
                        saveAll.run();
                    }
                });
            }
        };
        rebuild[0].run();
    }


    static Map<String, String> buildWorkflowInputVars(JSONObject rel, JSONObject stage, JSONObject ms) {
        Map<String, String> vars = new LinkedHashMap<>();
        JSONObject dep = rel == null ? null : obj(rel, "deployment");
        String sha = dep == null ? "" : str(dep, "candidate_sha").trim();
        String shortSha = sha.length() > 7 ? sha.substring(0, 7) : sha;
        String stageId = ms == null ? "" : str(ms, "stage_id").trim();
        if (stageId.isEmpty() && stage != null) stageId = str(stage, "project_id").trim();
        String stageName = stage == null ? "" : str(stage, "name").trim();
        if (stageName.isEmpty()) stageName = stageId;
        String env = stage == null ? "" : str(stage, "default_environment").trim();
        if (env.isEmpty() && dep != null) env = str(dep, "environment").trim();
        String strategy = dep == null ? "" : str(dep, "strategy").trim();
        JSONObject stageStrats = rel == null ? null : obj(rel, "stage_strategies");
        if (stageStrats != null && !stageId.isEmpty() && !str(stageStrats, stageId).trim().isEmpty()) {
            strategy = str(stageStrats, stageId).trim();
        } else if (strategy.isEmpty() && stage != null) {
            strategy = str(stage, "default_strategy").trim();
        }
        String repoId = rel == null ? "" : str(rel, "target_repo_id").trim();
        if (repoId.isEmpty() && stage != null) repoId = str(stage, "repo_id").trim();
        String branch = stage == null ? "" : str(stage, "default_branch").trim();
        List<String> incCases = new ArrayList<>();
        if (rel != null) {
            for (JSONValue v : values(rel, "included_cases")) {
                if (v.isString() != null && !v.isString().stringValue().trim().isEmpty()) incCases.add(v.isString().stringValue().trim());
            }
        }
        List<String> incIssues = new ArrayList<>();
        if (rel != null) {
            for (JSONValue v : values(rel, "included_issues")) {
                if (v.isString() != null && !v.isString().stringValue().trim().isEmpty()) incIssues.add(v.isString().stringValue().trim());
            }
        }
        vars.put("release_id", rel == null ? "" : str(rel, "release_id").trim());
        vars.put("version", rel == null ? "" : str(rel, "version").trim());
        vars.put("title", rel == null ? "" : str(rel, "title").trim());
        vars.put("release_date", rel == null ? "" : str(rel, "release_date").trim());
        vars.put("candidate_sha", sha);
        vars.put("short_sha", shortSha);
        vars.put("previous_tag", dep == null ? "" : str(dep, "rollback_ref").trim());
        vars.put("stage_id", stageId);
        vars.put("stage_name", stageName);
        vars.put("environment", env);
        vars.put("strategy", strategy);
        vars.put("repo_id", repoId);
        vars.put("branch", branch);
        vars.put("gate_id", ms == null ? "" : str(ms, "milestone_id").trim());
        vars.put("gate_title", ms == null ? "" : str(ms, "title").trim());
        vars.put("test_environment", ms == null ? "" : str(ms, "environment").trim());
        vars.put("included_cases", String.join(",", incCases));
        vars.put("included_issues", String.join(",", incIssues));
        return vars;
    }

    static String resolveWorkflowInputTemplate(String tmpl, Map<String, String> vars) {
        if (tmpl == null || tmpl.isEmpty() || !tmpl.contains("{")) return tmpl == null ? "" : tmpl;
        String out = tmpl;
        for (Map.Entry<String, String> e : vars.entrySet()) {
            String val = e.getValue();
            if (val != null && !val.isEmpty()) {
                out = out.replace("{" + e.getKey() + "}", val);
            }
        }
        return out;
    }


}
