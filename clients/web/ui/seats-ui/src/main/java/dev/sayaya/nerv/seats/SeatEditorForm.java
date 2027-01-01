package dev.sayaya.nerv.seats;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.RxHost;
import dev.sayaya.nerv.components.SessionSuggestBox;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.Observable;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONParser;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.KeyboardEvent;
import elemental2.dom.HTMLTextAreaElement;
import elemental2.dom.Node;
import jsinterop.base.Js;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import static dev.sayaya.nerv.components.View.*;

import static dev.sayaya.nerv.seats.Seats.*;

final class SeatEditorForm {
    final Seats host;
    SeatEditorForm(Seats host) { this.host = host; }

    void renderProvisionSeatPanel(JSONObject payload) {
        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.className = "flow-panel form-panel new-seat-panel";
        if (host.addOpen) panel.open = true;
        panel.addEventListener("toggle", evt -> host.addOpen = panel.open);

        HTMLElement sum = add(panel, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.PLUS);
        add(sum, "span", Labels.t("seats.s018", "컴패니언 등록"));

        HTMLElement grid = add(panel, "div", "");
        grid.className = "form-grid";

        HTMLElement idInput = seatTextField(grid, "new-seat-id", Labels.t("seats.s019", "컴패니언 표시 이름 (예: billing-api)"), "billing-api", Icons.SERVER);

        boolean isEn = Labels.locale().startsWith("en");
        String titleKey = isEn ? "title_en" : "title_ko";
        String summaryKey = isEn ? "summary_en" : "summary_ko";

        HTMLElement templateSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        templateSelect.id = "new-seat-archetype";
        templateSelect.setAttribute("label", Labels.t("seats.s020", "작업 템플릿"));
        templateSelect.setAttribute("aria-label", Labels.t("seats.s020", "작업 템플릿"));
        Icons.slot(templateSelect, "leading-icon", Icons.COMPASS_DRAFTING);

        List<JSONValue> tmplValues = values(payload, "templates");
        String firstTemplateId = "";
        if (!tmplValues.isEmpty()) {
            for (JSONValue v : tmplValues) {
                JSONObject spec = v.isObject();
                if (spec == null) continue;
                String tid = str(spec, "id");
                if (tid.isEmpty()) continue;
                boolean sel = firstTemplateId.isEmpty();
                if (sel) firstTemplateId = tid;
                String tLabel = str(spec, titleKey);
                appendSeatOption(templateSelect, tid, tLabel.isEmpty() ? tid : tLabel, sel);
            }
        } else {
            firstTemplateId = "code-readwrite";
            appendSeatOption(templateSelect, "code-readwrite", "code-readwrite", true);
        }
        grid.appendChild(templateSelect);

        HTMLElement routeSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        routeSelect.id = "new-seat-route";
        routeSelect.setAttribute("label", Labels.t("seats.s022", "에이전트 런타임"));
        routeSelect.setAttribute("aria-label", Labels.t("seats.s022", "에이전트 런타임"));
        Icons.slot(routeSelect, "leading-icon", Icons.GEARS);
        grid.appendChild(routeSelect);

        ModelPicker modelPicker = new ModelPicker(grid, payload, "new-seat");

        HTMLElement locationSection = add(grid, "div", "");
        locationSection.id = "new-seat-location-mode";
        locationSection.className = "seat-location-mode form-span-full";
        HTMLElement modeHead = add(locationSection, "div", "");
        modeHead.className = "seat-location-mode-head";
        add(modeHead, "span", Labels.t("seats.locationModeLabel", "작업 위치 방식")).className = "seat-location-mode-label";
        HTMLElement modeChips = add(modeHead, "md-chip-set", "");
        modeChips.className = "seat-location-mode-chips";
        List<JSONValue> provReposList = values(payload, "repos");
        final boolean[] useRepoMode = new boolean[]{!provReposList.isEmpty()};
        HTMLElement repoModeChip = add(modeChips, "md-filter-chip", "");
        repoModeChip.id = "new-seat-mode-repo";
        repoModeChip.setAttribute("label", Labels.t("seats.locationModeRepo", "등록된 저장소"));
        repoModeChip.setAttribute("data-location-mode", "repo");
        HTMLElement folderModeChip = add(modeChips, "md-filter-chip", "");
        folderModeChip.id = "new-seat-mode-folder";
        folderModeChip.setAttribute("label", Labels.t("seats.locationModeFolder", "일반 로컬 폴더"));
        folderModeChip.setAttribute("data-location-mode", "folder");

        HTMLElement modeHint = add(locationSection, "div", "");
        modeHint.className = "seat-location-mode-hint";
        modeHint.setAttribute("aria-live", "polite");

        HTMLElement repoGroup = add(locationSection, "div", "");
        repoGroup.className = "seat-location-group seat-location-repo-fields form-grid";
        HTMLElement provRepoSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        provRepoSelect.id = "new-seat-repo";
        provRepoSelect.setAttribute("label", Labels.t("seats.s004", "저장소"));
        provRepoSelect.setAttribute("aria-label", Labels.t("seats.s004", "저장소"));
        Icons.slot(provRepoSelect, "leading-icon", Icons.CODE_BRANCH);
        appendSeatOption(provRepoSelect, "", Labels.t("seats.defaultRepo", "기본 저장소"), provReposList.isEmpty());
        boolean firstProvRepo = true;
        for (JSONValue rv : provReposList) {
            String rid = rv.isString() != null ? rv.isString().stringValue() : (rv.isObject() != null ? str(rv.isObject(), "id") : "");
            if (!rid.isEmpty()) {
                appendSeatOption(provRepoSelect, rid, rid, firstProvRepo);
                firstProvRepo = false;
            }
        }
        repoGroup.appendChild(provRepoSelect);
        HTMLElement provRepoStartDir = seatTextField(repoGroup, "new-seat-repo-start-dir", Labels.t("seats.startDir", "작업 시작 위치 (저장소 기준)"), "services/orders", Icons.FOLDER_OPEN);

        HTMLElement folderGroup = add(locationSection, "div", "");
        folderGroup.className = "seat-location-group seat-location-folder-fields form-grid";
        HTMLElement startDir = seatTextField(folderGroup, "new-seat-start-dir", Labels.t("seats.folder", "시작 폴더"), "~/projects/…", Icons.FOLDER_OPEN);
        HTMLElement repoHint = add(folderGroup, "div", "");
        repoHint.id = "new-seat-repository";
        repoHint.className = "panel-sub";
        repoHint.setAttribute("aria-live", "polite");
        String emptyFolder = Labels.t("seats.privateFolder", "에이전트 전용 폴더 사용");
        repoHint.textContent = emptyFolder;
        SubscriptionBag provFolderBag = SubscriptionBag.forCurrentPage();
        Observable<String> startDirPath$ = Observable.fromEvent(startDir, "input")
                .map(evt -> fieldValue(startDir).trim());
        provFolderBag.add(startDirPath$.subscribe(path ->
                repoHint.textContent = path.isEmpty() ? emptyFolder : Labels.t("seats.checkFolder", "저장소 확인 중…")));
        provFolderBag.add(startDirPath$.debounceTime(250).distinctUntilChanged()
                .switchMap(path -> path.isEmpty() ? Observable.of(emptyFolder) : RxHost.inspectSeatFolder(path))
                .subscribe(label -> repoHint.textContent = label));

        Runnable syncProvLocationMode = () -> {
            boolean repoActive = useRepoMode[0];
            setChipSelected(repoModeChip, repoActive);
            setChipSelected(folderModeChip, !repoActive);
            if (repoActive) {
                repoGroup.removeAttribute("hidden");
                folderGroup.setAttribute("hidden", "");
                modeHint.textContent = Labels.t("seats.locationModeRepoHint", "등록된 저장소 기준 격리 워크트리·PR 자동화·원격 핸드오프를 지원합니다.");
            } else {
                repoGroup.setAttribute("hidden", "");
                folderGroup.removeAttribute("hidden");
                modeHint.textContent = Labels.t("seats.locationModeFolderHint", "일반 로컬 폴더에서 작업합니다. 저장소와 폴더는 동시에 지정할 수 없습니다.");
            }
        };
        repoModeChip.addEventListener("click", e -> { useRepoMode[0] = true; syncProvLocationMode.run(); });
        folderModeChip.addEventListener("click", e -> { useRepoMode[0] = false; syncProvLocationMode.run(); });
        syncProvLocationMode.run();

        HTMLElement capChipsWrap = add(grid, "div", "");
        capChipsWrap.id = "new-seat-capabilities";
        capChipsWrap.className = "seat-capability-chips form-span-full";

        HTMLElement capHint = add(grid, "div", "");
        capHint.id = "new-seat-capability-hint";
        capHint.className = "seat-capability-hint form-span-full";
        capHint.setAttribute("role", "status");

        HTMLElement provPluginStatus = add(grid, "div", "");
        provPluginStatus.id = "new-seat-runtime-plugin-status";
        provPluginStatus.className = "form-span-full";
        provPluginStatus.setAttribute("role", "status");
        provPluginStatus.setAttribute("hidden", "");

        HTMLElement nsInput = seatTextField(grid, "new-seat-ns", Labels.t("seats.s025", "담당 산출물 범위 (쉼표 구분)"), "services/**", Icons.FOLDER_OPEN);
        nsInput.classList.add("form-span-full");
        setFieldValue(nsInput, "services/**");

        HTMLElement consultWritableInput = seatTextField(
                grid,
                "new-seat-consult-writable-paths",
                Labels.t("seats.consultWritablePaths", "읽기 전용 대화 쓰기 허용 경로"),
                Labels.t("seats.consultWritablePathsPlaceholder", "예: docs/drafts, .cache/notes (쉼표 구분, 비-보호 상대 경로만 허용)"),
                Icons.FOLDER_OPEN
        );
        consultWritableInput.classList.add("form-span-full");
        consultWritableInput.setAttribute("supporting-text", Labels.t("seats.consultWritablePathsHint", "독(consult) 대화 중 에이전트 플러그인 메모리 저장용 상대 경로만 허용합니다. .git, .github, GEMINI.md 등 보호 경로와 .. 탈출은 차단됩니다."));

        HTMLElement respInput = seatTextField(grid, "new-seat-responsibility", Labels.t("seats.responsibilityRequired", "담당 업무 (R&R, 필수)"), Labels.t("seats.responsibilityPlaceholder", "예: 백엔드 API 설계, 릴리즈 검증, 프론트엔드 UI"), Icons.USERS);
        respInput.classList.add("form-span-full");
        respInput.setAttribute("type", "textarea");
        respInput.setAttribute("rows", "3");
        respInput.setAttribute("maxlength", "4000");

        HTMLElement instructions = seatTextField(grid, "new-seat-instructions", Labels.t("seats.instructions", "행동 지침"), "", Icons.FILE_LINES);
        instructions.classList.add("form-span-full");
        instructions.setAttribute("type", "textarea");
        instructions.setAttribute("rows", "3");
        instructions.setAttribute("maxlength", "4000");

        Set<String> selectedCaps = new LinkedHashSet<>();
        List<JSONObject> matches = new ArrayList<>();
        HTMLElement actions = add(panel, "div", "");
        actions.className = "form-actions";
        HTMLElement submit = actionWithIcon(actions, Labels.t("seats.s026", "컴패니언 등록"), () -> {
            String sid = fieldValue(idInput).trim();
            String ns = fieldValue(nsInput).trim();
            String resp = fieldValue(respInput).trim();
            if (sid.isEmpty()) { idInput.focus(); return; }
            if (ns.isEmpty()) { nsInput.focus(); return; }
            if (resp.isEmpty()) { respInput.focus(); return; }
            if (matches.isEmpty()) return;
            int routeIdx = 0;
            try {
                routeIdx = Integer.parseInt(fieldValue(routeSelect).trim());
            } catch (NumberFormatException ignored) {}
            if (routeIdx < 0 || routeIdx >= matches.size()) routeIdx = 0;
            JSONObject choice = matches.get(routeIdx);
            String chosenZone = str(choice, "zone");

            String reqCapsCsv = String.join(",", selectedCaps);
            boolean secureChoice = "secure".equals(chosenZone);
            String chosenRepoId = (secureChoice && useRepoMode[0]) ? fieldValue(provRepoSelect).trim() : "";
            String chosenStartDir = (secureChoice && useRepoMode[0]) ? fieldValue(provRepoStartDir).trim() : "";
            String chosenFolder = (secureChoice && !useRepoMode[0]) ? fieldValue(startDir).trim() : "";
            host.addOpen = false;
            Seats.currentGateway.provisionSeat(
                    sid,
                    fieldValue(templateSelect),
                    chosenZone,
                    str(choice, "delegate"),
                    "",
                    modelPicker.selectedModelValue(),
                    ns,
                    fieldValue(instructions),
                    chosenRepoId,
                    reqCapsCsv,
                    fieldValue(respInput),
                    chosenStartDir,
                    chosenFolder,
                    fieldValue(consultWritableInput)
            );
        }, true, Icons.PLUS, false);
        submit.id = "submit-new-seat";

        final String defaultFirstTemplate = firstTemplateId;
        final Runnable[] refreshRoutesRef = new Runnable[]{null};
        Runnable rebuildCapabilityChips = () -> {
            String id = fieldValue(templateSelect).trim();
            if (id.isEmpty()) id = defaultFirstTemplate;
            while (capChipsWrap.firstChild != null) capChipsWrap.removeChild(capChipsWrap.firstChild);
            List<String> optionalCaps = new ArrayList<>();
            for (JSONValue value : values(payload, "templates")) {
                JSONObject spec = value.isObject();
                if (spec == null || !id.equals(str(spec, "id"))) continue;
                String defNs = str(spec, "default_namespace");
                if (!defNs.isEmpty()) setFieldValue(nsInput, defNs);
                for (JSONValue cap : values(spec, "optional_capabilities")) {
                    if (cap.isString() != null && !cap.isString().stringValue().trim().isEmpty()) {
                        optionalCaps.add(cap.isString().stringValue().trim());
                    }
                }
            }
            selectedCaps.retainAll(optionalCaps);
            if (optionalCaps.isEmpty()) {
                capChipsWrap.setAttribute("hidden", "");
                return;
            }
            capChipsWrap.removeAttribute("hidden");
            HTMLElement lbl = add(capChipsWrap, "span", Labels.t("seats.requiredCaps", "추가 기능") + ":");
            lbl.className = "cap-chips-label";
            for (String capKey : optionalCaps) {
                HTMLElement chip = add(capChipsWrap, "md-filter-chip", "");
                chip.setAttribute("label", capabilityLabel(capKey));
                chip.setAttribute("data-capability", capKey);
                if (selectedCaps.contains(capKey)) {
                    chip.setAttribute("selected", "");
                    Js.asPropertyMap(chip).set("selected", true);
                }
                chip.addEventListener("click", e -> {
                    boolean sel = Boolean.TRUE.equals(Js.asPropertyMap(chip).get("selected"));
                    if (sel) selectedCaps.add(capKey);
                    else selectedCaps.remove(capKey);
                    if (refreshRoutesRef[0] != null) refreshRoutesRef[0].run();
                });
            }
        };

        Runnable refreshRoutes = () -> {
            String id = fieldValue(templateSelect).trim();
            if (id.isEmpty()) id = defaultFirstTemplate;
            matches.clear();
            while (routeSelect.firstChild != null) routeSelect.removeChild(routeSelect.firstChild);
            Icons.slot(routeSelect, "leading-icon", Icons.GEARS);

            String summaryText = "";
            String targetDefaultZone = "secure";
            for (JSONValue value : values(payload, "templates")) {
                JSONObject spec = value.isObject();
                if (spec == null || !id.equals(str(spec, "id"))) continue;
                summaryText = str(spec, summaryKey);
                if (!str(spec, "default_zone").isEmpty()) targetDefaultZone = str(spec, "default_zone");
            }

            List<JSONValue> routePool = values(payload, "native_routes");
            if (routePool.isEmpty()) {
                routePool = values(payload, "template_routes");
            }
            Set<String> seenDelZone = new LinkedHashSet<>();
            for (JSONValue v : routePool) {
                JSONObject r = v.isObject();
                if (r == null || !id.equals(str(r, "template"))) continue;
                if (!routeSupportsAll(r, selectedCaps)) continue;
                String del = str(r, "delegate");
                String zn = str(r, "zone");
                if (del.isEmpty() || !seenDelZone.add(del + "|" + zn)) continue;
                int idx = matches.size();
                appendSeatOption(routeSelect, String.valueOf(idx), del, idx == 0);
                matches.add(r);
            }
            if (!matches.isEmpty()) {
                setFieldValue(routeSelect, "0");
                String firstZone = str(matches.get(0), "zone");
                if ("secure".equals(firstZone)) locationSection.removeAttribute("hidden");
                else locationSection.setAttribute("hidden", "");
                String firstDel = str(matches.get(0), "delegate");
                modelPicker.bindDelegate(firstDel, "");
                RuntimePluginsView.renderInlineRuntimeStatus(provPluginStatus, payload, firstDel);
                capHint.removeAttribute("data-tone");
                capHint.textContent = summaryText;
                submit.removeAttribute("disabled");
            } else {
                locationSection.setAttribute("hidden", "");
                modelPicker.bindDelegate("", "");
                RuntimePluginsView.renderInlineRuntimeStatus(provPluginStatus, payload, "");
                capHint.setAttribute("data-tone", "warn");
                String missingReason = diagnoseMissingRouteReason(payload, targetDefaultZone, selectedCaps);
                capHint.textContent = summaryText.isEmpty() ? missingReason : (summaryText + " — " + missingReason);
                submit.setAttribute("disabled", "");
            }
        };
        refreshRoutesRef[0] = refreshRoutes;

        templateSelect.addEventListener("change", e -> {
            rebuildCapabilityChips.run();
            refreshRoutes.run();
        });
        routeSelect.addEventListener("change", e -> {
            int idx = 0;
            try { idx = Integer.parseInt(fieldValue(routeSelect).trim()); } catch (NumberFormatException ignored) {}
            if (idx >= 0 && idx < matches.size()) {
                if ("secure".equals(str(matches.get(idx), "zone"))) locationSection.removeAttribute("hidden");
                else locationSection.setAttribute("hidden", "");
                String pickedDel = str(matches.get(idx), "delegate");
                modelPicker.bindDelegate(pickedDel, "");
                RuntimePluginsView.renderInlineRuntimeStatus(provPluginStatus, payload, pickedDel);
            } else {
                locationSection.setAttribute("hidden", "");
                modelPicker.bindDelegate("", "");
                RuntimePluginsView.renderInlineRuntimeStatus(provPluginStatus, payload, "");
            }
        });
        rebuildCapabilityChips.run();
        refreshRoutes.run();
        root().appendChild(panel);
    }


    HTMLDetailsElement renderSeatSwitchBox(HTMLElement cardEl, JSONObject payload, String seatId, String displayName, String archId, String seatZone, String curDel, String curEp, String curModel, String curRepoId, String curNamespacesCsv, String curConsultWritableCsv, String curFolder, String curStartDir, String curResponsibility, String curInstructions, List<String> curReqCaps, boolean inDetail, boolean autoOpen) {
        HTMLDetailsElement box = (HTMLDetailsElement) add(cardEl, "details", "");
        box.className = "inquiry-box seat-switch-box";
        box.setAttribute("data-seat-editor", seatId);
        box.setAttribute("data-guide-companion", seatId);
        if (autoOpen) {
            box.open = true;
            cardEl.classList.add("is-editing");
        }
        final String seatBaseUrl = "/companions/" + com.google.gwt.http.client.URL.encodePathSegment(seatId);
        // Opening from /edit queues a toggle after the route may already
        // have changed on save. Only user changes should write history.
        boolean[] lastOpen = {box.open};
        box.addEventListener("toggle", evt -> {
            if (lastOpen[0] == box.open) return;
            lastOpen[0] = box.open;
            cardEl.classList.toggle("is-editing", box.open);
            if (inDetail && box.isConnected) {
                Seats.currentGateway.syncURL(box.open ? (seatBaseUrl + "/edit") : seatBaseUrl, false);
            }
        });

        HTMLElement sum = add(box, "summary", "");
        sum.className = "form-summary seat-edit-summary";
        Icons.inline(sum, Icons.GEARS);
        add(sum, "span", Labels.t("seats.s027", "컴패니언 편집"));

        HTMLElement sections = add(box, "div", "");
        sections.className = "seat-edit-sections";

        // Section 1: Basic Profile (ID, Archetype, R&R)
        HTMLElement profileSec = add(sections, "section", "");
        profileSec.className = "seat-edit-section";
        profileSec.setAttribute("data-edit-section", "profile");
        add(profileSec, "h4", Labels.t("seats.editSectionProfile", "기본 프로필")).className = "seat-edit-section-title";
        HTMLElement profileGrid = add(profileSec, "div", "");
        profileGrid.className = "form-grid";

        HTMLElement idInput = seatTextField(profileGrid, "", Labels.t("seats.seatId", "표시 이름"), displayName, Icons.USERS);
        idInput.classList.add("seat-switch-id");
        setFieldValue(idInput, displayName);

        HTMLElement archSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        archSelect.setAttribute("label", Labels.t("seats.archetype", "역할 템플릿"));
        archSelect.className = "seat-switch-archetype";
        Icons.slot(archSelect, "leading-icon", Icons.COMPASS_DRAFTING);
        boolean archMatched = false;
        for (JSONValue tv : values(payload, "templates")) {
            JSONObject tmpl = tv.isObject();
            if (tmpl == null) continue;
            String tid = str(tmpl, "id");
            if (tid.isEmpty()) continue;
            String tlabel = str(tmpl, "label");
            if (tlabel.isEmpty()) tlabel = tid;
            boolean sel = tid.equals(archId);
            if (sel) archMatched = true;
            appendSeatOption(archSelect, tid, tlabel, sel);
        }
        if (!archMatched && !archId.isEmpty()) {
            appendSeatOption(archSelect, archId, archId, true);
        }
        profileGrid.appendChild(archSelect);

        HTMLElement respInput = seatTextField(profileGrid, "", Labels.t("seats.responsibilityOpt", "담당 업무 (R&R, 선택)"), Labels.t("seats.responsibilityPlaceholder", "예: 백엔드 API 설계, 릴리즈 검증, 프론트엔드 UI"), Icons.USERS);
        respInput.classList.add("form-span-full");
        respInput.classList.add("seat-switch-responsibility");
        respInput.setAttribute("data-seat-field", "responsibility");
        respInput.setAttribute("type", "textarea");
        respInput.setAttribute("rows", "3");
        respInput.setAttribute("maxlength", "4000");
        setFieldValue(respInput, curResponsibility);

        // Section 2: Runtime & Model
        HTMLElement runtimeSec = add(sections, "section", "");
        runtimeSec.className = "seat-edit-section";
        runtimeSec.setAttribute("data-edit-section", "runtime");
        add(runtimeSec, "h4", Labels.t("seats.editSectionRuntime", "런타임 및 모델")).className = "seat-edit-section-title";
        HTMLElement runtimeGrid = add(runtimeSec, "div", "");
        runtimeGrid.className = "form-grid";

        Set<String> editSelectedCaps = new LinkedHashSet<>(curReqCaps);
        HTMLElement editCapChipsWrap = add(runtimeGrid, "md-chip-set", "");
        editCapChipsWrap.className = "cap-chips-wrap seat-switch-capabilities form-span-full";
        HTMLElement editCapWarn = add(runtimeGrid, "div", "");
        editCapWarn.className = "panel-sub seat-switch-cap-warning form-span-full";
        editCapWarn.setAttribute("aria-live", "polite");
        editCapWarn.setAttribute("hidden", "");

        List<JSONValue> routePool = values(payload, "native_routes");
        if (routePool.isEmpty()) {
            routePool = values(payload, "template_routes");
        }
        final List<JSONValue> editRoutePool = routePool;

        HTMLElement delSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        delSelect.className = "seat-switch-delegate";
        delSelect.setAttribute("label", Labels.t("seats.s022", "에이전트 런타임"));
        Icons.slot(delSelect, "leading-icon", Icons.GEARS);
        runtimeGrid.appendChild(delSelect);

        ModelPicker modPicker = new ModelPicker(runtimeGrid, payload, "");

        HTMLElement editPluginStatus = add(runtimeGrid, "div", "");
        editPluginStatus.className = "form-span-full";
        editPluginStatus.setAttribute("data-seat-runtime-plugin-status", seatId);
        editPluginStatus.setAttribute("role", "status");
        editPluginStatus.setAttribute("hidden", "");

        Runnable refreshEditDelegates = () -> {
            String activeArch = fieldValue(archSelect).trim();
            if (activeArch.isEmpty()) activeArch = archId;
            String prevDel = fieldValue(delSelect).trim();
            if (prevDel.isEmpty()) prevDel = curDel;

            Set<String> compatibleDelegates = new LinkedHashSet<>();
            for (JSONValue v : editRoutePool) {
                JSONObject r = v.isObject();
                if (r == null || !activeArch.equals(str(r, "template")) || !seatZone.equals(str(r, "zone"))) continue;
                if (!routeSupportsAll(r, editSelectedCaps)) continue;
                if (!str(r, "delegate").isEmpty()) compatibleDelegates.add(str(r, "delegate"));
            }

            while (delSelect.firstChild != null) delSelect.removeChild(delSelect.firstChild);
            Icons.slot(delSelect, "leading-icon", Icons.GEARS);
            List<String> delegateChoices = new ArrayList<>();
            if (!compatibleDelegates.isEmpty()) {
                delegateChoices.addAll(compatibleDelegates);
                if (!curDel.isEmpty() && !delegateChoices.contains(curDel)) delegateChoices.add(0, curDel);
                editCapWarn.textContent = "";
                editCapWarn.setAttribute("hidden", "");
            } else {
                for (String d : new String[]{"magi", "codex", "claude", "agy", "opencode"}) delegateChoices.add(d);
                if (!curDel.isEmpty() && !delegateChoices.contains(curDel)) delegateChoices.add(0, curDel);
                if (!editSelectedCaps.isEmpty() && !editRoutePool.isEmpty()) {
                    editCapWarn.textContent = Labels.t("seats.editNoCompatibleDelegate", "선택한 추가 기능 조합을 지원하는 런타임이 없습니다. 기능을 조정하거나 엔드포인트 구성을 확인하세요.");
                    editCapWarn.removeAttribute("hidden");
                } else {
                    editCapWarn.textContent = "";
                    editCapWarn.setAttribute("hidden", "");
                }
            }
            String chosenDel = delegateChoices.contains(prevDel) ? prevDel : (delegateChoices.isEmpty() ? curDel : delegateChoices.get(0));
            for (String d : delegateChoices) {
                appendSeatOption(delSelect, d, d, d.equals(chosenDel));
            }
            setFieldValue(delSelect, chosenDel);
            modPicker.bindDelegate(chosenDel, chosenDel.equals(curDel) ? curModel : "");
            RuntimePluginsView.renderInlineRuntimeStatus(editPluginStatus, payload, chosenDel);
        };

        Runnable rebuildEditCapabilityChips = () -> {
            String activeArch = fieldValue(archSelect).trim();
            if (activeArch.isEmpty()) activeArch = archId;
            while (editCapChipsWrap.firstChild != null) editCapChipsWrap.removeChild(editCapChipsWrap.firstChild);
            List<String> optionalCaps = new ArrayList<>();
            for (JSONValue value : values(payload, "templates")) {
                JSONObject spec = value.isObject();
                if (spec == null || !activeArch.equals(str(spec, "id"))) continue;
                for (JSONValue cap : values(spec, "optional_capabilities")) {
                    if (cap.isString() != null && !cap.isString().stringValue().trim().isEmpty()) {
                        optionalCaps.add(cap.isString().stringValue().trim());
                    }
                }
            }
            editSelectedCaps.retainAll(optionalCaps);
            if (optionalCaps.isEmpty()) {
                editCapChipsWrap.setAttribute("hidden", "");
                refreshEditDelegates.run();
                return;
            }
            editCapChipsWrap.removeAttribute("hidden");
            HTMLElement lbl = add(editCapChipsWrap, "span", Labels.t("seats.requiredCaps", "추가 기능") + ":");
            lbl.className = "cap-chips-label";
            for (String capKey : optionalCaps) {
                HTMLElement chip = add(editCapChipsWrap, "md-filter-chip", "");
                chip.setAttribute("label", capabilityLabel(capKey));
                chip.setAttribute("data-capability", capKey);
                if (editSelectedCaps.contains(capKey)) {
                    chip.setAttribute("selected", "");
                    Js.asPropertyMap(chip).set("selected", true);
                }
                chip.addEventListener("click", e -> {
                    boolean sel = Boolean.TRUE.equals(Js.asPropertyMap(chip).get("selected"));
                    if (sel) editSelectedCaps.add(capKey);
                    else editSelectedCaps.remove(capKey);
                    refreshEditDelegates.run();
                });
            }
            refreshEditDelegates.run();
        };

        archSelect.addEventListener("change", evt -> rebuildEditCapabilityChips.run());
        rebuildEditCapabilityChips.run();

        delSelect.addEventListener("change", evt -> {
            String nextDel = fieldValue(delSelect).trim();
            modPicker.bindDelegate(nextDel, nextDel.equals(curDel) ? curModel : "");
            RuntimePluginsView.renderInlineRuntimeStatus(editPluginStatus, payload, nextDel);
        });

        // Section 3: Behavioral Instructions (Markdown editor + live preview)
        HTMLElement instSec = add(sections, "section", "");
        instSec.className = "seat-edit-section seat-edit-instructions-section";
        instSec.setAttribute("data-edit-section", "instructions");
        HTMLElement instHead = add(instSec, "div", "");
        instHead.className = "seat-edit-section-head";
        add(instHead, "h4", Labels.t("seats.editSectionInstructions", "행동 지침 (Markdown)")).className = "seat-edit-section-title";
        HTMLElement instModeChips = add(instHead, "md-chip-set", "");
        instModeChips.className = "seat-inst-mode-chips";
        HTMLElement editModeChip = add(instModeChips, "md-filter-chip", "");
        editModeChip.className = "seat-inst-mode-edit";
        editModeChip.setAttribute("label", Labels.t("seats.editModeWrite", "편집"));
        HTMLElement previewModeChip = add(instModeChips, "md-filter-chip", "");
        previewModeChip.className = "seat-inst-mode-preview";
        previewModeChip.setAttribute("label", Labels.t("seats.editModePreview", "미리보기"));

        HTMLElement instInput = seatTextField(instSec, "", Labels.t("seats.instructions", "행동 지침"), "", Icons.FILE_LINES);
        instInput.classList.add("form-span-full");
        instInput.classList.add("seat-switch-instructions");
        instInput.setAttribute("type", "textarea");
        instInput.setAttribute("rows", "8");
        instInput.setAttribute("maxlength", "4000");
        setFieldValue(instInput, curInstructions);

        HTMLElement instPreview = add(instSec, "div", "");
        instPreview.className = "seat-switch-instructions-preview field-md-value";
        instPreview.setAttribute("hidden", "");

        final boolean[] instPreviewActive = new boolean[]{false};
        Runnable syncInstMode = () -> {
            boolean prev = instPreviewActive[0];
            setChipSelected(editModeChip, !prev);
            setChipSelected(previewModeChip, prev);
            if (prev) {
                instInput.setAttribute("hidden", "");
                instPreview.removeAttribute("hidden");
                String md = fieldValue(instInput);
                instPreview.innerHTML = "";
                if (md == null || md.trim().isEmpty()) {
                    add(instPreview, "p", Labels.t("seats.instructionsEmptyPreview", "작성된 행동 지침이 없습니다.")).className = "panel-sub";
                } else {
                    renderMarkdown(instPreview, md);
                }
            } else {
                instInput.removeAttribute("hidden");
                instPreview.setAttribute("hidden", "");
            }
        };
        editModeChip.addEventListener("click", e -> { instPreviewActive[0] = false; syncInstMode.run(); });
        previewModeChip.addEventListener("click", e -> { instPreviewActive[0] = true; syncInstMode.run(); });
        syncInstMode.run();

        // Section 4: Workspace Location, Scope & Audit Reason
        HTMLDetailsElement adv = (HTMLDetailsElement) add(sections, "details", "");
        adv.className = "seat-edit-advanced seat-edit-section";
        adv.setAttribute("data-edit-section", "workspace");
        if (autoOpen) adv.open = true;
        add(adv, "summary", Labels.t("seats.editAdvanced", "고급 설정 (저장소·담당 범위·폴더·변경 사유)"));
        HTMLElement advGrid = add(adv, "div", "");
        advGrid.className = "form-grid";

        final boolean isSecureSeat = "secure".equals(seatZone);
        final boolean allowHostFolder = Seats.currentGateway.canManage() && str(payload, "workspace_id").isEmpty();
        final boolean hadFolder = curFolder != null && !curFolder.trim().isEmpty();
        final boolean[] switchRepoMode = new boolean[]{!allowHostFolder || !hadFolder};
        final HTMLElement repoSelect;
        final HTMLElement folderInput;
        final HTMLElement startDirInput;
        List<JSONValue> reposList = values(payload, "repos");

        if (isSecureSeat) {
            HTMLElement swLocSection = add(advGrid, "div", "");
            swLocSection.className = "seat-location-mode seat-switch-location-mode form-span-full";
            HTMLElement swModeHead = add(swLocSection, "div", "");
            swModeHead.className = "seat-location-mode-head";
            add(swModeHead, "span", Labels.t("seats.locationModeLabel", "작업 위치 방식")).className = "seat-location-mode-label";
            HTMLElement swModeChips = add(swModeHead, "md-chip-set", "");
            swModeChips.className = "seat-location-mode-chips";
            HTMLElement swRepoChip = add(swModeChips, "md-filter-chip", "");
            swRepoChip.setAttribute("label", Labels.t("seats.locationModeRepo", "등록된 저장소"));
            swRepoChip.setAttribute("data-location-mode", "repo");
            HTMLElement swFolderChip = add(swModeChips, "md-filter-chip", "");
            swFolderChip.setAttribute("label", Labels.t("seats.locationModeFolder", "일반 로컬 폴더"));
            swFolderChip.setAttribute("data-location-mode", "folder");
            if (!allowHostFolder) {
                swFolderChip.setAttribute("hidden", "");
            }

            HTMLElement swModeHint = add(swLocSection, "div", "");
            swModeHint.className = "seat-location-mode-hint";
            swModeHint.setAttribute("aria-live", "polite");

            HTMLElement swRepoGroup = add(swLocSection, "div", "");
            swRepoGroup.className = "seat-location-group seat-location-repo-fields form-grid";
            if (!reposList.isEmpty()) {
                repoSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
                repoSelect.setAttribute("label", Labels.t("seats.s004", "저장소"));
                repoSelect.className = "seat-switch-repo";
                Icons.slot(repoSelect, "leading-icon", Icons.CODE_BRANCH);
                appendSeatOption(repoSelect, "", Labels.t("seats.defaultRepo", "기본 저장소"), curRepoId == null || curRepoId.isEmpty());
                for (JSONValue rv : reposList) {
                    String rid = rv.isString() != null ? rv.isString().stringValue() : (rv.isObject() != null ? str(rv.isObject(), "id") : "");
                    if (!rid.isEmpty()) {
                        appendSeatOption(repoSelect, rid, rid, rid.equals(curRepoId));
                    }
                }
                swRepoGroup.appendChild(repoSelect);
            } else {
                repoSelect = null;
            }
            startDirInput = seatTextField(swRepoGroup, "", Labels.t("seats.startDir", "작업 시작 위치 (저장소 기준)"), "services/orders", Icons.FOLDER_OPEN);
            startDirInput.classList.add("seat-switch-start-dir");
            setFieldValue(startDirInput, curStartDir);

            HTMLElement swFolderGroup = add(swLocSection, "div", "");
            swFolderGroup.className = "seat-location-group seat-location-folder-fields form-grid";
            folderInput = seatTextField(swFolderGroup, "", Labels.t("seats.folder", "시작 폴더"), "~/projects/…", Icons.FOLDER_OPEN);
            folderInput.classList.add("seat-switch-folder");
            setFieldValue(folderInput, curFolder);
            HTMLElement folderHint = add(swFolderGroup, "div", "");
            folderHint.className = "panel-sub";
            folderHint.setAttribute("aria-live", "polite");
            String emptyHint = Labels.t("seats.privateFolder", "에이전트 전용 폴더 사용");
            folderHint.textContent = (curFolder == null || curFolder.trim().isEmpty()) ? emptyHint : curFolder;
            SubscriptionBag swFolderBag = SubscriptionBag.forCurrentPage();
            Observable<String> swFolderPath$ = Observable.fromEvent(folderInput, "input")
                    .map(evt -> fieldValue(folderInput).trim());
            swFolderBag.add(swFolderPath$.subscribe(path ->
                    folderHint.textContent = path.isEmpty() ? emptyHint : Labels.t("seats.checkFolder", "저장소 확인 중…")));
            swFolderBag.add(swFolderPath$.debounceTime(250).distinctUntilChanged()
                    .switchMap(path -> path.isEmpty() ? Observable.of(emptyHint) : RxHost.inspectSeatFolder(path))
                    .subscribe(label -> folderHint.textContent = label));

            Runnable syncSwitchLocationMode = () -> {
                boolean repoActive = switchRepoMode[0];
                setChipSelected(swRepoChip, repoActive);
                setChipSelected(swFolderChip, !repoActive);
                if (repoActive) {
                    swRepoGroup.removeAttribute("hidden");
                    swFolderGroup.setAttribute("hidden", "");
                    swModeHint.textContent = !allowHostFolder
                            ? Labels.t("seats.workspaceRepoOnlyHint", "워크스페이스에서는 소속 저장소 기준으로만 작업 위치를 지정할 수 있습니다.")
                            : Labels.t("seats.locationModeRepoHint", "등록된 저장소 기준 격리 워크트리·PR 자동화·원격 핸드오프를 지원합니다.");
                } else {
                    swRepoGroup.setAttribute("hidden", "");
                    swFolderGroup.removeAttribute("hidden");
                    swModeHint.textContent = Labels.t("seats.locationModeFolderHint", "일반 로컬 폴더에서 작업합니다. 저장소와 폴더는 동시에 지정할 수 없습니다.");
                }
            };
            swRepoChip.addEventListener("click", e -> { switchRepoMode[0] = true; syncSwitchLocationMode.run(); });
            swFolderChip.addEventListener("click", e -> {
                if (!allowHostFolder) return;
                switchRepoMode[0] = false;
                syncSwitchLocationMode.run();
            });
            syncSwitchLocationMode.run();
        } else {
            repoSelect = null;
            folderInput = null;
            startDirInput = null;
        }

        HTMLElement nsInput = seatTextField(advGrid, "", Labels.t("seats.namespacesCsv", "담당 범위 (쉼표 구분)"), "services/**, docs/**", Icons.FOLDER_OPEN);
        nsInput.classList.add("form-span-full");
        nsInput.classList.add("seat-switch-namespaces");
        setFieldValue(nsInput, curNamespacesCsv);

        HTMLElement consultWritableInput = seatTextField(
                advGrid,
                "",
                Labels.t("seats.consultWritablePaths", "읽기 전용 대화 쓰기 허용 경로"),
                Labels.t("seats.consultWritablePathsPlaceholder", "예: docs/drafts, .cache/notes (쉼표 구분, 비-보호 상대 경로만 허용)"),
                Icons.FOLDER_OPEN
        );
        consultWritableInput.classList.add("form-span-full");
        consultWritableInput.classList.add("seat-switch-consult-writable-paths");
        consultWritableInput.setAttribute("supporting-text", Labels.t("seats.consultWritablePathsHint", "독(consult) 대화 중 에이전트 플러그인 메모리 저장용 상대 경로만 허용합니다. .git, .github, GEMINI.md 등 보호 경로와 .. 탈출은 차단됩니다."));
        setFieldValue(consultWritableInput, curConsultWritableCsv);

        HTMLElement rsnInput = seatTextField(advGrid, "", Labels.t("seats.s028", "변경 사유"),
                Labels.t("seats.editReasonPlaceholder", "컴패니언 구성 편집"), Icons.FILE_LINES);
        rsnInput.classList.add("form-span-full");
        rsnInput.classList.add("seat-switch-reason");

        HTMLElement validationEl = add(box, "div", "");
        validationEl.className = "seat-edit-validation";
        validationEl.setAttribute("aria-live", "polite");
        validationEl.setAttribute("hidden", "");

        HTMLElement act = add(box, "div", "");
        act.className = "form-actions seat-edit-actions";
        HTMLElement cancelBtn = add(act, "md-text-button", Labels.t("seats.editCancel", "편집 닫기"));
        Icons.slot(cancelBtn, "icon", Icons.ARROW_LEFT);
        cancelBtn.addEventListener("click", evt -> {
            box.open = false;
            cardEl.classList.remove("is-editing");
            if (inDetail) {
                Seats.currentGateway.syncURL(seatBaseUrl, false);
            }
        });
        cancelBtn.classList.add("seat-switch-cancel-btn");

        HTMLElement swBtn = actionWithIcon(act, Labels.t("seats.s029", "편집 내용 저장"), () -> {
            String nextId = fieldValue(idInput).trim();
            if (nextId.isEmpty()) {
                validationEl.textContent = Labels.t("seats.editIdRequired", "표시 이름을 입력해 주세요.");
                validationEl.removeAttribute("hidden");
                idInput.focus();
                return;
            }
            validationEl.textContent = "";
            validationEl.setAttribute("hidden", "");
            String nextStartDir = isSecureSeat ? (switchRepoMode[0] && startDirInput != null ? fieldValue(startDirInput) : "") : null;
            String nextFolder = isSecureSeat ? (!switchRepoMode[0] && folderInput != null ? fieldValue(folderInput) : (hadFolder ? "" : null)) : null;
            String nextRepo = isSecureSeat ? (switchRepoMode[0] && repoSelect != null ? fieldValue(repoSelect) : "") : null;
            String nextReqCapsCsv = String.join(",", editSelectedCaps);
            Seats.currentGateway.switchSeat(seatId, seatZone, fieldValue(delSelect), "", modPicker.selectedModelValue(), fieldValue(rsnInput), fieldValue(instInput), fieldValue(respInput), nextStartDir, nextFolder, nextId, fieldValue(archSelect), nextRepo, fieldValue(nsInput), fieldValue(consultWritableInput), nextReqCapsCsv);
        }, true, Icons.CHECK, false);
        swBtn.classList.add("switch-seat-btn");
        if (autoOpen) {
            // Initial focus must not interrupt input or navigation after mount.
            final Element focusAtOpen = DomGlobal.document.activeElement;
            DomGlobal.requestAnimationFrame(ignored -> {
                Element active = DomGlobal.document.activeElement;
                if (!box.isConnected || !box.open || box.contains(active)) return;
                if (active != DomGlobal.document.body && active != focusAtOpen) return;
                box.scrollIntoView();
                idInput.focus();
            });
        }
        return box;
    }

}
