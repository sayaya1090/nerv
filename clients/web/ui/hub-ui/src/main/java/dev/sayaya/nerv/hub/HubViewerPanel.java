package dev.sayaya.nerv.hub;

import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.FlowGraph;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLElement;
import elemental2.dom.HTMLInputElement;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.Collections;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;

final class HubViewerPanel {
    private final Hub host;

    HubViewerPanel(Hub host) {
        this.host = host;
    }

    void renderDocumentCanvas(
            HTMLElement canvas,
            JSONObject row,
            Map<String, Integer> maxVerByKey,
            Map<String, List<JSONObject>> versionsByBaseZone,
            Map<String, String> keyByRef,
            Map<String, List<String>> derivedByMap,
            boolean allowDeclass,
            String fallbackCaseId,
            java.util.function.Consumer<String> onSelectKey,
            Runnable onBackHome) {

        String uri = str(row, "artifact_uri");
        String ver = str(row, "version");
        String fullKey = uri + "@v" + ver;
        String originZone = str(row, "origin_zone");
        String baseZone = uri + "|" + originZone;
        Integer maxV = maxVerByKey.get(baseZone);
        boolean isLatest = maxV == null || Hub.parseVer(ver) == maxV;
        boolean tainted = "true".equals(str(row, "tainted"));
        boolean stale = "true".equals(str(row, "stale"));
        String tone = Hub.rowTone(row, isLatest);
        String badgeText = Hub.rowBadge(row, isLatest);
        String content = str(row, "content");
        String docTitle = str(row, "title").trim();
        if (docTitle.isEmpty()) docTitle = uri;
        canvas.setAttribute("data-artifact-ref", fullKey);
        canvas.setAttribute("data-artifact-title", docTitle);
        host.gateway.setContextFocus("artifact", fullKey, docTitle);

        // 1. Top Breadcrumb & Toolbar
        HTMLElement topBar = add(canvas, "div", "");
        topBar.className = "hub-wiki-topbar";

        HTMLElement crumb = add(topBar, "div", "");
        crumb.className = "hub-wiki-breadcrumb";
        HTMLElement backBtn = add(crumb, "md-text-button", Labels.t("hub.wikiBackHome", "전체 목록으로"));
        backBtn.id = "hub-back-home-btn";
        backBtn.className = "hub-back-home-btn";
        Icons.slot(backBtn, "icon", Icons.ARROW_LEFT);
        backBtn.addEventListener("click", evt -> onBackHome.run());
        HTMLElement rootCrumb = add(crumb, "button", Labels.t("hub.wikiSpace", "산출물 위키"));
        rootCrumb.setAttribute("type", "button");
        rootCrumb.className = "hub-wiki-crumb-root is-clickable";
        rootCrumb.addEventListener("click", evt -> onBackHome.run());
        for (String seg : uri.split("/")) {
            String s = seg.trim();
            if (s.isEmpty()) continue;
            add(crumb, "span", "/").className = "hub-wiki-crumb-sep";
            add(crumb, "span", s).className = "hub-wiki-crumb-seg";
        }

        HTMLElement tools = add(topBar, "div", "");
        tools.className = "hub-wiki-tools";

        // Version switcher dropdown if multiple versions exist (avoids crowding toolbar with dozens of chips)
        List<JSONObject> verList = versionsByBaseZone.get(baseZone);
        if (verList != null && verList.size() > 1) {
            HTMLElement verSelect = add(tools, "md-outlined-select", "");
            verSelect.id = "hub-version-select";
            verSelect.className = "hub-wiki-ver-select";
            verSelect.setAttribute("label", Labels.t("hub.wikiVersionLabel", "버전"));
            verSelect.setAttribute("aria-label", Labels.t("hub.wikiVersionLabel", "버전"));
            String curRowKey = Hub.rowKey(row);
            for (JSONObject vRow : verList) {
                String vStr = str(vRow, "version");
                String vKey = Hub.rowKey(vRow);
                boolean activeVer = vKey.equals(curRowKey);
                boolean isLatestVer = maxV != null && Hub.parseVer(vStr) == maxV;
                String optLabel = isLatestVer
                        ? ("v" + vStr + " (" + Labels.t("hub.wikiLatestTag", "최신") + ")")
                        : ("v" + vStr);
                HTMLElement opt = add(verSelect, "md-select-option", "");
                opt.setAttribute("value", vKey);
                if (activeVer) {
                    opt.setAttribute("selected", "");
                    Js.asPropertyMap(opt).set("selected", true);
                }
                HTMLElement headline = add(opt, "div", optLabel);
                headline.setAttribute("slot", "headline");
            }
            setFieldValue(verSelect, curRowKey);
            verSelect.addEventListener("change", evt -> {
                String picked = fieldValue(verSelect).trim();
                if (!picked.isEmpty() && !picked.equals(curRowKey)) {
                    onSelectKey.accept(picked);
                }
            });
        }

        HTMLElement rawToggleBtn = null;
        if (!content.isEmpty()) {
            rawToggleBtn = add(tools, "md-outlined-button", Labels.t("docReader.viewRaw", "원문 보기"));
            rawToggleBtn.className = "doc-reader-toggle hub-wiki-raw-btn";
        }

        // 2. Document Title + Status Badges
        HTMLElement docHead = add(canvas, "header", "");
        docHead.className = "hub-wiki-doc-header";
        HTMLElement h1 = add(docHead, "h2", docTitle);
        h1.className = "hub-wiki-doc-title";

        HTMLElement badges = add(docHead, "div", "");
        badges.className = "hub-wiki-doc-badges";
        add(badges, "span", badgeText).className = "badge " + tone;
        add(badges, "span", originZone).className = "badge neutral";
        add(badges, "code", uri + " @v" + ver).className = "hub-wiki-uri-code";
        if (stale) add(badges, "span", Labels.t("hub.s026", "재검토 필요")).className = "badge warn";

        // 3. Confluence-style Byline Metadata Strip
        HTMLElement byline = add(canvas, "div", "");
        byline.className = "hub-wiki-byline";
        String producer = str(row, "producer_seat").trim();
        if (!producer.isEmpty()) {
            addBylineItem(byline, Labels.t("hub.s021", "작성 에이전트"), producer, null);
        }
        String caseId = str(row, "source_case_id").trim();
        if (!caseId.isEmpty()) {
            addBylineItem(byline, Labels.t("hub.s022", "출처 케이스"), caseId, () -> host.gateway.navigate("/cases/" + URL.encodePathSegment(caseId)));
        }
        String routineId = str(row, "source_routine_id").trim();
        String routineRunId = str(row, "source_routine_run_id").trim();
        if (!routineId.isEmpty() || !routineRunId.isEmpty()) {
            String routineLabel = !routineRunId.isEmpty()
                    ? (!routineId.isEmpty() ? routineId + " · " + routineRunId : routineRunId)
                    : routineId;
            String routinePath = !routineId.isEmpty()
                    ? "/routines/" + URL.encodePathSegment(routineId) + (!routineRunId.isEmpty() ? "?run=" + URL.encodeQueryString(routineRunId) : "")
                    : "/routines?run=" + URL.encodeQueryString(routineRunId);
            addBylineItem(byline, Labels.t("hub.sourceRoutine", "출처 루틴"), routineLabel, () -> host.gateway.navigate(routinePath));
        }
        addBylineItem(byline, Labels.t("hub.s023", "검증 상태"),
                tainted ? Labels.t("hub.s003", "정제 필요") : Labels.t("hub.s024", "오염 신호 없음"), null);
        JSONObject receipt = obj(row, "gate_receipt");
        if (receipt != null) {
            String receiptId = str(receipt, "receipt_id");
            String verifier = str(receipt, "verifier_delegate");
            if ("operator_bootstrap".equals(receiptId)) {
                addBylineItem(byline, Labels.t("hub.s027", "등재 경로"), Labels.t("hub.s028", "운영자 부트스트랩 (Gate 미실행)"), null);
            } else if (!verifier.isEmpty()) {
                addBylineItem(byline, Labels.t("hub.s029", "교차 검증"), str(receipt, "producer_delegate") + " → " + verifier, null);
            }
        }
        if (!str(row, "sha256").isEmpty()) {
            addBylineItem(byline, Labels.t("hub.s030", "무결성 검증"), Labels.t("hub.s031", "정본 내용 고정됨"), null);
        }

        // 4. Bidirectional Lineage Chips (upstream derived_from + downstream derived_by)
        List<JSONValue> lineage = values(row, "derived_from");
        String declassSrc = str(row, "declassified_from_uri");
        List<String> derivedBy = derivedByMap.get(fullKey);
        if ((derivedBy == null || derivedBy.isEmpty()) && derivedByMap.containsKey(uri)) {
            derivedBy = derivedByMap.get(uri);
        }
        boolean hasUpstream = !lineage.isEmpty() || !declassSrc.isEmpty();
        boolean hasDownstream = derivedBy != null && !derivedBy.isEmpty();
        if (hasUpstream || hasDownstream) {
            HTMLElement linBar = add(canvas, "div", "");
            linBar.className = "hub-wiki-lineage-bar";
            if (hasUpstream) {
                HTMLElement upGroup = add(linBar, "div", "");
                upGroup.className = "hub-wiki-lineage-group";
                add(upGroup, "span", Labels.t("hub.wikiLineageUpstream", "상위 참조")).className = "hub-wiki-lineage-label";
                HTMLElement chips = add(upGroup, "md-chip-set", "");
                chips.className = "chips";
                if (!declassSrc.isEmpty()) {
                    appendWikiLineageChip(chips, Labels.t("hub.s032", "반출 원본: ") + declassSrc, declassSrc, keyByRef, onSelectKey);
                }
                for (JSONValue item : lineage) {
                    if (item.isString() != null) {
                        String ref = item.isString().stringValue();
                        appendWikiLineageChip(chips, ref, ref, keyByRef, onSelectKey);
                    }
                }
            }
            if (hasDownstream) {
                HTMLElement downGroup = add(linBar, "div", "");
                downGroup.className = "hub-wiki-lineage-group";
                add(downGroup, "span", Labels.t("hub.wikiLineageDownstream", "하위 파생")).className = "hub-wiki-lineage-label";
                HTMLElement chips = add(downGroup, "md-chip-set", "");
                chips.className = "chips";
                for (String childRef : derivedBy) {
                    appendWikiLineageChip(chips, childRef, childRef, keyByRef, onSelectKey);
                }
            }
        }

        // 5. Full Rendered Markdown Document Body (Confluence canvas)
        HTMLElement bodyWrap = add(canvas, "div", "");
        bodyWrap.className = "hub-wiki-body";
        if (!content.isEmpty()) {
            HTMLElement mdWrap = renderMarkdown(bodyWrap, content);
            HTMLElement rawPre = add(bodyWrap, "pre", content);
            rawPre.className = "doc-reader-raw";
            rawPre.setAttribute("hidden", "");
            if (rawToggleBtn != null) {
                final HTMLElement toggleEl = rawToggleBtn;
                toggleEl.addEventListener("click", evt -> {
                    boolean showRaw = rawPre.hasAttribute("hidden");
                    if (showRaw) {
                        rawPre.removeAttribute("hidden");
                        mdWrap.setAttribute("hidden", "");
                    } else {
                        rawPre.setAttribute("hidden", "");
                        mdWrap.removeAttribute("hidden");
                    }
                    toggleEl.textContent = showRaw
                            ? Labels.t("docReader.viewRendered", "서식 보기")
                            : Labels.t("docReader.viewRaw", "원문 보기");
                });
            }
        } else {
            HTMLElement noContent = add(bodyWrap, "p", Labels.t("hub.wikiNoContent", "이 산출물에는 저장된 본문 미리보기가 없습니다."));
            noContent.className = "hub-wiki-empty-content";
        }

        // 6. Declassification Box (for eligible secure artifacts)
        if (allowDeclass && "secure".equals(originZone) && !tainted && !uri.endsWith(".public")) {
            String defCase = !caseId.isEmpty() ? caseId : fallbackCaseId;
            HTMLElement dBox = add(canvas, "details", "");
            dBox.className = "inquiry-box declass-request-box hub-wiki-declass";
            HTMLElement dSum = add(dBox, "summary", "");
            dSum.className = "form-summary";
            Icons.inline(dSum, Icons.SHIELD_CHECK);
            add(dSum, "span", Labels.t("hub.s037", "비식별 공개본(.public) 반출 요청"));

            HTMLElement dGrid = add(dBox, "div", "");
            dGrid.className = "form-grid";

            HTMLElement caseInput = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
            caseInput.setAttribute("id", "declass-case-input");
            caseInput.className = "declass-case-input";
            caseInput.setAttribute("label", Labels.t("hub.s038", "심사 연결 케이스 ID"));
            caseInput.setAttribute("aria-label", Labels.t("hub.s038", "심사 연결 케이스 ID"));
            caseInput.setAttribute("placeholder", defCase.isEmpty() ? "CASE-18" : defCase);
            Icons.slot(caseInput, "leading-icon", Icons.FOLDER_OPEN);
            if (!defCase.isEmpty()) setFieldValue(caseInput, defCase);
            dGrid.appendChild(caseInput);

            HTMLElement sumInput = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
            sumInput.setAttribute("id", "declass-summary-input");
            sumInput.className = "declass-summary-input form-span-full";
            sumInput.setAttribute("type", "textarea");
            sumInput.setAttribute("rows", "3");
            sumInput.setAttribute("label", Labels.t("hub.s039", "비식별 공개 요약문 (시크릿/사내 호스트/5줄 초과 코드 금지)"));
            sumInput.setAttribute("aria-label", Labels.t("hub.s039", "비식별 공개 요약문 (시크릿/사내 호스트/5줄 초과 코드 금지)"));
            sumInput.setAttribute("placeholder", Labels.t("hub.publicSummaryPlaceholder", "{0} — 공개 요약본", docTitle));
            dGrid.appendChild(sumInput);

            HTMLElement dAct = add(dBox, "div", "");
            dAct.className = "form-actions";
            HTMLElement subBtn = actionWithIcon(dAct, Labels.t("hub.s040", "스캐너 검사 및 반출 상정"), () -> {
                String cid = fieldValue(caseInput).trim();
                String pubSummary = fieldValue(sumInput).trim();
                if (cid.isEmpty()) { caseInput.focus(); return; }
                if (pubSummary.isEmpty()) { sumInput.focus(); return; }
                host.gateway.requestDeclassify(cid, "", fullKey, pubSummary);
            }, true, Icons.SHIELD_CHECK, false);
            subBtn.setAttribute("id", "submit-declass-btn");
            subBtn.classList.add("submit-declass-btn");
        }
    }

    private static void addBylineItem(HTMLElement parent, String label, String value, Runnable onClick) {
        HTMLElement item = add(parent, "div", "");
        item.className = "hub-wiki-byline-item";
        add(item, "span", label).className = "hub-wiki-byline-k";
        if (onClick != null) {
            HTMLElement btn = add(item, "button", value);
            btn.setAttribute("type", "button");
            btn.className = "hub-wiki-byline-link";
            btn.addEventListener("click", evt -> onClick.run());
        } else {
            add(item, "span", value).className = "hub-wiki-byline-v";
        }
    }

    private static void appendWikiLineageChip(
            HTMLElement chipSet,
            String label,
            String ref,
            Map<String, String> keyByRef,
            java.util.function.Consumer<String> onSelectKey) {
        HTMLElement chip = add(chipSet, "md-assist-chip", "");
        chip.className = "lineage-chip";
        chip.setAttribute("label", label);
        Icons.slot(chip, "icon", Icons.CODE_BRANCH);
        chip.addEventListener("click", evt -> {
            String target = keyByRef.get(ref);
            if (target != null) {
                onSelectKey.accept(target);
            }
        });
    }

    static void addUniqueRef(Map<String, List<String>> map, String key, String value) {
        if (key == null || key.isEmpty() || value == null || value.isEmpty() || key.equals(value)) return;
        List<String> list = map.get(key);
        if (list == null) {
            list = new ArrayList<>();
            map.put(key, list);
        }
        if (!list.contains(value)) {
            list.add(value);
        }
    }

}
