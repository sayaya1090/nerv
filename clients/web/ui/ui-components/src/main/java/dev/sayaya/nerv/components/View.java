package dev.sayaya.nerv.components;

import com.google.gwt.json.client.*;
import elemental2.dom.*;
import jsinterop.base.Js;
import java.util.ArrayList;
import java.util.List;

public class View {
    private static final String SVG_NS = "http://www.w3.org/2000/svg";

    public static final class HillPin {
        public final String id;
        public final String label;
        public final String state;
        public final Runnable onClick;

        public HillPin(String id, String label, String state, Runnable onClick) {
            this.id = id == null ? "" : id;
            this.label = label == null ? "" : label;
            this.state = state == null ? "" : state;
            this.onClick = onClick;
        }
    }

    public static final class CaseStepItem {
        public final String stepId;
        public final String title;
        public final String status;
        public final String detail;
        public JSONArray todos;
        public final String completion;
        public final String session;
        public final String assignedSeat;

        public CaseStepItem(String stepId, String title, String status, String detail) {
            this(stepId, title, status, detail, "", "", "");
        }

        public CaseStepItem(String stepId, String title, String status, String detail, String assignedSeat, String completion, String session) {
            this.completion = completion;
            this.session = session;
            this.stepId = stepId == null ? "" : stepId;
            this.title = title == null ? "" : title;
            this.status = status == null ? "pending" : status;
            this.detail = detail == null ? "" : detail;
            this.assignedSeat = assignedSeat == null ? "" : assignedSeat.trim();
        }
    }

    public static final class CasePipelineRow {
        public final String caseId;
        public final String goal;
        public final String state;
        public final String stateLabel;
        public final String assignedSeat;
        public final boolean activeRun;
        public final List<CaseStepItem> steps;
        public final Runnable onClick;

        public CasePipelineRow(
                String caseId,
                String goal,
                String state,
                String stateLabel,
                String assignedSeat,
                boolean activeRun,
                List<CaseStepItem> steps,
                Runnable onClick
        ) {
            this.caseId = caseId == null ? "" : caseId;
            this.goal = goal == null ? "" : goal;
            this.state = state == null ? "" : state;
            this.stateLabel = stateLabel == null ? "" : stateLabel;
            this.assignedSeat = assignedSeat == null ? "" : assignedSeat;
            this.activeRun = activeRun;
            this.steps = steps == null ? new ArrayList<>() : steps;
            this.onClick = onClick;
        }
    }

    private static HTMLElement panelRoot;

    public static HTMLElement root() {
        return panelRoot == null ? (HTMLElement) DomGlobal.document.getElementById("nerv-view") : panelRoot;
    }

    public static HTMLElement panel(String key, Runnable draw, Object... inputs) {
        return panelAt(root(), key, draw, inputs);
    }

    public static HTMLElement panelAt(HTMLElement parent, String key, Runnable draw, Object... inputs) {
        JSONArray signature = new JSONArray();
        for (int i = 0; i < inputs.length; i++) {
            signature.set(i, inputs[i] == null ? JSONNull.getInstance() : new JSONString(inputs[i].toString()));
        }
        HTMLElement mounted = dev.sayaya.nerv.bridge.Host.renderPanel(parent, key, signature.toString(), staging -> {
            panelRoot = staging;
            try { draw.run(); } finally { panelRoot = null; }
        });
        if (mounted != null && key != null && !key.isEmpty()) {
            mounted.setAttribute("data-panel-key", key);
        }
        return mounted;
    }

    public static JSONObject fields(JSONObject source, String... keys) {
        JSONObject result = new JSONObject();
        for (String key : keys) if (source.get(key) != null) result.put(key, source.get(key));
        return result;
    }

    public static HTMLElement add(Element parent, String tag, String text) {
        HTMLElement e = (HTMLElement) DomGlobal.document.createElement(tag);
        e.textContent = text;
        parent.appendChild(e);
        return e;
    }

    public static JSONObject parse(String source) { return JSONParser.parseStrict(source).isObject(); }

    public static String str(JSONObject obj, String key) {
        JSONValue v = obj == null ? null : obj.get(key);
        if (v == null || v.isNull() != null) return "";
        return v.isString() == null ? v.toString() : v.isString().stringValue();
    }

    public static double num(JSONObject obj, String key) {
        JSONValue v = obj == null ? null : obj.get(key);
        if (v == null || v.isNumber() == null) return 0;
        return v.isNumber().doubleValue();
    }

    public static boolean bool(JSONObject obj, String key) {
        JSONValue v = obj == null ? null : obj.get(key);
        if (v == null || v.isBoolean() == null) return false;
        return v.isBoolean().booleanValue();
    }

    public static JSONObject obj(JSONObject parent, String key) {
        if (parent == null) return null;
        JSONValue value = parent.get(key);
        return value == null ? null : value.isObject();
    }

    public static List<JSONValue> values(JSONObject parent, String key) {
        List<JSONValue> result = new ArrayList<>();
        if (parent == null) return result;
        JSONValue v = parent.get(key);
        if (v == null) return result;
        JSONArray a = v.isArray();
        if (a != null) for (int i = 0; i < a.size(); i++) result.add(a.get(i));
        JSONObject o = v.isObject();
        if (o != null) for (String k : o.keySet()) result.add(o.get(k));
        return result;
    }

    public static HTMLElement card(String id, String title, String status) {
        return cardIn(root(), id, title, status, "");
    }

    public static HTMLElement cardIn(Element parent, String id, String title, String status, String tone) {
        HTMLElement c = add(parent, "md-outlined-card", "");
        c.className = parent != root() ? "nerv-card kcard" : "nerv-card";
        if (id != null && !id.isEmpty()) c.setAttribute("data-card-id", id);
        HTMLElement line = add(c, "header", "");
        add(line, "code", id);
        if (!status.isEmpty()) {
            HTMLElement badge = add(line, "small", status);
            if (tone != null && !tone.isEmpty()) badge.setAttribute("data-tone", tone);
        }
        add(c, "h2", title);
        return c;
    }

    public static HTMLElement subCardIn(Element parent, String id, String title, String status, String tone) {
        HTMLElement c = add(parent, "md-filled-card", "");
        c.className = "kcard subcard";
        if (id != null && !id.isEmpty()) c.setAttribute("data-card-id", id);
        HTMLElement line = add(c, "header", "");
        add(line, "code", id);
        if (!status.isEmpty()) {
            HTMLElement badge = add(line, "small", status);
            if (tone != null && !tone.isEmpty()) badge.setAttribute("data-tone", tone);
        }
        add(c, "h3", title);
        return c;
    }

    public static HTMLElement kanbanBoard(Element parent, String eyebrow, String heading, String subtitle, String extraClass) {
        HTMLElement section = add(parent, "section", "");
        section.className = "kanban-board" + (extraClass == null || extraClass.isEmpty() ? "" : " " + extraClass);
        HTMLElement head = add(section, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        if (eyebrow != null && !eyebrow.isEmpty()) {
            HTMLElement eb = add(titles, "p", eyebrow);
            eb.className = "eyebrow";
        }
        add(titles, "h3", heading);
        if (subtitle != null && !subtitle.isEmpty()) {
            HTMLElement sub = add(head, "span", subtitle);
            sub.className = "panel-sub";
        }
        HTMLElement lanes = add(section, "div", "");
        lanes.className = "lanes";
        lanes.addEventListener("wheel", evt -> {
            WheelEvent we = Js.uncheckedCast(evt);
            if (we.deltaX != 0 || we.deltaY == 0) return;
            if (lanes.scrollWidth <= lanes.clientWidth) return;
            if (!we.shiftKey && evt.target instanceof Element) {
                Element laneBody = ((Element) evt.target).closest(".lane-body");
                if (laneBody != null && laneBody.scrollHeight > laneBody.clientHeight + 1) {
                    return;
                }
            }
            lanes.scrollLeft += we.deltaY;
            evt.preventDefault();
        });
        return lanes;
    }

    public static HTMLElement kanbanLane(HTMLElement lanesContainer, String title, String tone) {
        return kanbanLaneWithIcon(lanesContainer, title, tone, null);
    }

    public static HTMLElement kanbanLaneWithIcon(HTMLElement lanesContainer, String title, String tone, Icons.Icon icon) {
        HTMLElement lane = add(lanesContainer, "div", "");
        lane.className = "lane";
        if (tone != null && !tone.isEmpty()) lane.setAttribute("data-tone", tone);
        HTMLElement head = add(lane, "div", "");
        head.className = "lane-head";
        HTMLElement name = add(head, "span", "");
        name.className = "lane-title";
        if (icon != null) Icons.inline(name, icon);
        add(name, "span", title);
        HTMLElement count = add(head, "b", "0");
        count.className = "lane-count";
        HTMLElement body = add(lane, "div", "");
        body.className = "lane-body";
        return body;
    }

    public static void finishKanban(HTMLElement lanesContainer) {
        finishKanban(lanesContainer, null, -1);
    }

    public static void finishKanban(HTMLElement lanesContainer, int[] counts) {
        finishKanban(lanesContainer, counts, -1);
    }

    public static void finishKanban(HTMLElement lanesContainer, int[] counts, int defaultLaneIndex) {
        NodeList<Element> laneEls = lanesContainer.querySelectorAll(".lane");
        List<Carousel.SlideSpec> specs = new ArrayList<>();
        for (int i = 0; i < laneEls.getLength(); i++) {
            Element lane = laneEls.getAt(i);
            Element body = lane.querySelector(".lane-body");
            Element count = lane.querySelector(".lane-count");
            Element titleEl = lane.querySelector(".lane-title span:last-child");
            if (body == null) continue;
            int n = counts == null ? body.childElementCount : counts[i];
            if (count != null) count.textContent = String.valueOf(n);
            if (n == 0) {
                HTMLElement empty = add(body, "p", Labels.t("view.s001", "해당 단계 항목 없음"));
                empty.className = "lane-empty";
            }
            String title = titleEl != null ? titleEl.textContent : (Labels.t("flow.s002", "단계 ") + (i + 1));
            String tone = lane.getAttribute("data-tone");
            specs.add(new Carousel.SlideSpec(title, String.valueOf(n), tone, n > 0));
        }
        if (lanesContainer.parentElement instanceof HTMLElement) {
            Carousel.enhance((HTMLElement) lanesContainer.parentElement, lanesContainer, ".lane", specs, defaultLaneIndex);
        }
    }

    public static void updateBoardCounts(HTMLElement board, HTMLElement[] lanes, int[] counts, String subtitle) {
        setTextIfChanged(board.querySelector(".panel-sub"), subtitle);
        NodeList<Element> badges = board.querySelectorAll(".carousel-pill-count");
        for (int i = 0; i < counts.length; i++) {
            String count = String.valueOf(counts[i]);
            setTextIfChanged(lanes[i].parentElement.querySelector(".lane-count"), count);
            if (i < badges.getLength()) setTextIfChanged(badges.getAt(i), count);
            Element empty = lanes[i].querySelector(".lane-empty");
            if (counts[i] == 0 && empty == null) {
                HTMLElement emptyEl = add(lanes[i], "p", Labels.t("view.s001", "해당 단계 항목 없음"));
                emptyEl.className = "lane-empty nerv-empty-entering";
                DomGlobal.setTimeout(args -> emptyEl.classList.remove("nerv-empty-entering"), 240);
            }
            if (counts[i] > 0 && empty != null) lanes[i].removeChild(empty);
        }
    }

    public static void setTextIfChanged(Element element, String text) {
        if (element != null && !text.equals(element.textContent)) element.textContent = text;
    }

    public static void syncKanbanCarousel(HTMLElement lanesContainer) {
        if (lanesContainer == null || !(lanesContainer.parentElement instanceof HTMLElement)) return;
        NodeList<Element> counts = lanesContainer.querySelectorAll(".lane .lane-count");
        List<String> vals = new ArrayList<>(counts.getLength());
        for (int i = 0; i < counts.getLength(); i++) {
            vals.add(counts.getAt(i).textContent);
        }
        Carousel.syncCounts((HTMLElement) lanesContainer.parentElement, vals);
    }

    public static void makeCardTitleClickable(HTMLElement cardEl, Runnable onOpen) {
        if (cardEl == null || onOpen == null) return;
        Element h2 = cardEl.querySelector("h2");
        if (h2 != null) {
            h2.className = "card-link-title";
            h2.setAttribute("role", "link");
            h2.setAttribute("tabindex", "0");
            h2.addEventListener("click", evt -> onOpen.run());
            h2.addEventListener("keydown", evt -> {
                KeyboardEvent ke = Js.uncheckedCast(evt);
                if ("Enter".equals(ke.key) || " ".equals(ke.key)) {
                    evt.preventDefault();
                    onOpen.run();
                }
            });
        }
        Element code = cardEl.querySelector("header > code");
        if (code != null) {
            String txt = code.textContent;
            code.textContent = "";
            code.className = "card-link-code";
            code.setAttribute("role", "link");
            code.setAttribute("tabindex", "0");
            Icons.inline(code, Icons.FOLDER_OPEN);
            code.appendChild(DomGlobal.document.createTextNode(txt));
            code.addEventListener("click", evt -> onOpen.run());
            code.addEventListener("keydown", evt -> {
                KeyboardEvent ke = Js.uncheckedCast(evt);
                if ("Enter".equals(ke.key) || " ".equals(ke.key)) {
                    evt.preventDefault();
                    onOpen.run();
                }
            });
        }
    }

    public static void decorateCardBadge(HTMLElement cardEl, Icons.Icon icon) {
        if (cardEl == null || icon == null) return;
        Element sm = cardEl.querySelector("header > small");
        if (sm != null) {
            String txt = sm.textContent;
            sm.textContent = "";
            Icons.inline(sm, icon);
            sm.appendChild(DomGlobal.document.createTextNode(txt));
        }
    }

    public static void field(Element parent, String label, String value) {
        fieldWithIcon(parent, label, value, null);
    }

    public static void fieldMarkdown(Element parent, String label, String markdown) {
        if (markdown == null || markdown.trim().isEmpty()) return;
        HTMLElement row = add(parent, "div", "");
        row.className = "field field-md";
        HTMLElement lbl = add(row, "span", "");
        lbl.className = "field-label";
        lbl.appendChild(DomGlobal.document.createTextNode(label));
        HTMLElement val = add(row, "div", "");
        val.className = "field-md-value";
        renderMarkdown(val, markdown);
    }

    public static void fieldWithIcon(Element parent, String label, String value, Icons.Icon icon) {
        if (value == null || value.isEmpty()) return;
        HTMLElement row = add(parent, "div", "");
        row.className = "field";
        HTMLElement lbl = add(row, "span", "");
        lbl.className = "field-label";
        if (icon != null) Icons.inline(lbl, icon);
        lbl.appendChild(DomGlobal.document.createTextNode(label));
        add(row, "strong", value);
    }

    public static void progress(Element parent, double current, double max) {
        if (max <= 0) return;
        double ratio = Math.max(0, Math.min(1, current / max));
        HTMLElement wrap = add(parent, "div", "");
        wrap.className = "meter-wrap";
        HTMLElement bar = add(wrap, "md-linear-progress", "");
        Js.asPropertyMap(bar).set("value", ratio);
    }

    public static void stagePipeline(Element parent, List<HillPin> pins) {
        HTMLElement panel = add(parent, "section", "");
        panel.className = "flow-panel stage-pipeline";
        HTMLElement head = add(panel, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        HTMLElement eb = add(titles, "p", "STAGE PIPELINE");
        eb.className = "eyebrow";
        add(titles, "h3", Labels.t("view.s002", "단계별 케이스 진행 파이프라인"));
        HTMLElement sub = add(head, "span", Labels.t("view.s003", "케이스 칩을 누르면 하위 상세 계층으로 진입합니다"));
        sub.className = "panel-sub";

        String[][] defs = new String[][]{
                {"01", Labels.t("view.s004", "원인 및 해법 조사"), Labels.t("view.s005", "재현 증거 및 근본 원인 파악")},
                {"02", Labels.t("view.s006", "실행 계획 작성"), Labels.t("view.s007", "작업 및 검증 기준 구성")},
                {"03", Labels.t("view.s008", "실행 계획 승인 대기"), Labels.t("view.s009", "실행 계획 승인 / 반출 승인 / 결정 요청")},
                {"04", Labels.t("view.s010", "실행 및 검증"), Labels.t("view.s011", "격리 작업공간 실행 및 검증 확인")},
                {"05", Labels.t("view.s012", "검증 통과 및 종결"), Labels.t("view.s013", "통합 작업공간 병합 및 정본 산출물 등록")}
        };
        List<List<HillPin>> buckets = new ArrayList<>(defs.length);
        for (int i = 0; i < defs.length; i++) buckets.add(new ArrayList<>());
        for (HillPin hp : pins) {
            buckets.get(pipelineStageIndex(hp.state)).add(hp);
        }

        HTMLElement track = add(panel, "div", "");
        track.className = "pipeline-track";
        for (int i = 0; i < defs.length; i++) {
            List<HillPin> list = buckets.get(i);
            boolean hasAlert = false;
            for (HillPin hp : list) {
                if ("at_risk".equals(hp.state) || "blocked_on_decision".equals(hp.state)) {
                    hasAlert = true;
                    break;
                }
            }
            HTMLElement step = add(track, "div", "");
            step.className = "pipeline-step";
            String tone = hasAlert ? "warn" : (!list.isEmpty() ? (i == 4 ? "done" : "active") : "neutral");
            step.setAttribute("data-tone", tone);
            if (list.isEmpty()) step.setAttribute("data-empty", "true");

            HTMLElement stepTop = add(step, "div", "");
            stepTop.className = "pipeline-step-head";
            HTMLElement stepNo = add(stepTop, "code", defs[i][0]);
            stepNo.className = "pipeline-step-no";
            HTMLElement cnt = add(stepTop, "b", list.size() + Labels.t("view.s014", "건"));
            cnt.className = "lane-count";

            Icons.Icon[] stepIcons = new Icons.Icon[]{
                    Icons.MAGNIFYING_GLASS, Icons.COMPASS_DRAFTING, Icons.SHIELD_CHECK, Icons.GEARS, Icons.CIRCLE_CHECK_SOLID
            };
            HTMLElement title = add(step, "div", "");
            title.className = "pipeline-step-title";
            Icons.inline(title, stepIcons[i]);
            title.appendChild(DomGlobal.document.createTextNode(defs[i][1]));
            HTMLElement desc = add(step, "div", defs[i][2]);
            desc.className = "pipeline-step-desc";

            HTMLElement items = add(step, "div", "");
            items.className = "pipeline-items";
            if (list.isEmpty()) {
                HTMLElement none = add(items, "span", Labels.t("view.s015", "진행 건 없음"));
                none.className = "pipeline-empty";
            } else {
                for (HillPin hp : list) {
                    boolean alert = "at_risk".equals(hp.state) || "blocked_on_decision".equals(hp.state);
                    HTMLElement chip = add(items, "md-assist-chip", "");
                    chip.setAttribute("label", hp.id + (hp.label.isEmpty() ? "" : " - " + hp.label));
                    chip.className = "pipeline-chip";
                    chip.setAttribute("data-case-id", hp.id);
                    Icons.slot(chip, "icon", alert ? Icons.TRIANGLE_EXCLAMATION_SOLID : (i == 4 ? Icons.CIRCLE_CHECK : Icons.FOLDER_OPEN));
                    if (alert) chip.setAttribute("data-alert", "true");
                    if (hp.onClick != null) {
                        chip.addEventListener("click", evt -> hp.onClick.run());
                    }
                }
            }
        }
    }

    public static void dynamicCasePipeline(Element parent, List<CasePipelineRow> rows) {
        HTMLElement panel = add(parent, "section", "");
        panel.className = "flow-panel stage-pipeline dynamic-stage-pipeline";
        HTMLElement head = add(panel, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        HTMLElement eb = add(titles, "p", "STAGE PIPELINE");
        eb.className = "eyebrow";
        add(titles, "h3", Labels.t("view.s002", "단계별 케이스 진행 파이프라인"));
        HTMLElement sub = add(head, "span", Labels.t("cases.dynPipeSub", "케이스별 에이전트 작업 단계 — 항목을 누르면 상세 화면으로 진입합니다"));
        sub.className = "panel-sub";

        HTMLElement grid = add(panel, "div", "");
        grid.className = "case-pipeline-rows";
        for (CasePipelineRow r : rows) {
            boolean isDone = "verified".equals(r.state) || "closed".equals(r.state);
            boolean isAlert = "at_risk".equals(r.state) || "blocked_on_decision".equals(r.state);
            HTMLElement rowEl = add(grid, "div", "");
            rowEl.className = "case-pipeline-row";
            rowEl.setAttribute("data-tone", isAlert ? "warn" : (isDone ? "done" : (r.activeRun ? "active" : "neutral")));

            HTMLElement meta = add(rowEl, "button", "");
            meta.setAttribute("type", "button");
            meta.className = "case-pipe-meta pipeline-chip";
            meta.setAttribute("data-case-id", r.caseId);
            if (r.onClick != null) {
                meta.addEventListener("click", evt -> r.onClick.run());
            }
            HTMLElement metaTop = add(meta, "div", "");
            metaTop.className = "case-pipe-meta-top";
            add(metaTop, "code", r.caseId).className = "case-pipe-id";

            int doneCnt = 0;
            for (CaseStepItem st : r.steps) {
                if ("done".equals(st.status)) doneCnt++;
            }
            String summaryBadge = !r.steps.isEmpty()
                    ? (doneCnt + " / " + r.steps.size())
                    : r.stateLabel;
            HTMLElement badge = add(metaTop, "small", summaryBadge);
            badge.setAttribute("data-tone", isAlert ? "warn" : (isDone ? "done" : (r.activeRun ? "active" : "neutral")));

            add(meta, "strong", r.goal).className = "case-pipe-goal";
            if (!r.assignedSeat.isEmpty()) {
                add(meta, "span", r.assignedSeat).className = "case-pipe-seat";
            }

            HTMLElement stepsTrack = add(rowEl, "div", "");
            stepsTrack.className = "case-pipe-steps";
            if (!r.steps.isEmpty()) {
                for (int i = 0; i < r.steps.size(); i++) {
                    CaseStepItem st = r.steps.get(i);
                    String pillState = mapCaseStepTone(st.status);
                    HTMLElement pill = add(stepsTrack, "span", "");
                    pill.className = "stepper-pill";
                    pill.setAttribute("data-step", pillState);
                    if ("done".equals(pillState)) Icons.inline(pill, Icons.CHECK);
                    else if ("alert".equals(pillState)) Icons.inline(pill, Icons.TRIANGLE_EXCLAMATION_SOLID);
                    else if ("active".equals(pillState)) Icons.inline(pill, Icons.BOLT);
                    pill.appendChild(DomGlobal.document.createTextNode((i + 1) + ". " + st.title));
                }
            } else {
                HTMLElement waitPill = add(stepsTrack, "span", "");
                waitPill.className = "stepper-pill";
                String fallbackStep = isDone ? "done" : (isAlert ? "alert" : (r.activeRun ? "active" : "pending"));
                waitPill.setAttribute("data-step", fallbackStep);
                if ("done".equals(fallbackStep)) Icons.inline(waitPill, Icons.CHECK);
                else if ("alert".equals(fallbackStep)) Icons.inline(waitPill, Icons.TRIANGLE_EXCLAMATION_SOLID);
                else if ("active".equals(fallbackStep)) Icons.inline(waitPill, Icons.BOLT);
                String msg = isDone ? r.stateLabel
                        : (isAlert ? r.stateLabel : Labels.t("cases.planWait", "컴패니언 작업 단계 수립 대기"));
                waitPill.appendChild(DomGlobal.document.createTextNode(msg));
            }
        }
    }

    public static void dynamicStageStepper(HTMLElement track, List<CaseStepItem> steps, String state) {
        if (steps.isEmpty()) {
            boolean done = "verified".equals(state) || "closed".equals(state);
            boolean alert = "at_risk".equals(state) || "blocked_on_decision".equals(state);
            updateStagePill(track, "summary-empty", done ? "done" : alert ? "alert" : "pending",
                    done ? Labels.t("view.s020", "검증 통과") : Labels.t("cases.planWait", "컴패니언 작업 단계 수립 대기"));
        }
        for (int i = 0; i < steps.size(); i++) {
            CaseStepItem item = steps.get(i);
            updateStagePill(track, "summary-step-" + item.stepId, mapCaseStepTone(item.status), (i + 1) + ". " + item.title);
        }
    }

    private static void updateStagePill(HTMLElement track, String key, String tone, String label) {
        HTMLElement pill = panelAt(track, key, () -> add(root(), "span", "").className = "stepper-pill");
        if (tone.equals(pill.getAttribute("data-step")) && label.equals(pill.textContent)) return;
        pill.setAttribute("data-step", tone);
        pill.textContent = "";
        if ("done".equals(tone)) Icons.inline(pill, Icons.CHECK);
        else if ("alert".equals(tone)) Icons.inline(pill, Icons.TRIANGLE_EXCLAMATION_SOLID);
        else if ("active".equals(tone)) Icons.inline(pill, Icons.BOLT);
        pill.appendChild(DomGlobal.document.createTextNode(label));
    }

    private static String mapCaseStepTone(String status) {
        if ("done".equals(status)) return "done";
        if ("in_progress".equals(status)) return "active";
        if ("failed".equals(status)) return "alert";
        return "pending";
    }

    public static void stageStepper(Element parent, String state) {
        String[] labels = new String[]{Labels.t("view.s016", "조사"), Labels.t("view.s017", "실행 계획 작성"), Labels.t("view.s018", "계획 승인 대기"), Labels.t("view.s019", "실행 및 검증"), Labels.t("view.s020", "검증 통과")};
        int active = pipelineStageIndex(state);
        boolean alert = "at_risk".equals(state) || "blocked_on_decision".equals(state);

        HTMLElement bar = add(parent, "div", "");
        bar.className = "stage-stepper";
        bar.setAttribute("role", "group");
        bar.setAttribute("aria-label", Labels.t("view.s021", "진행 단계"));
        for (int i = 0; i < labels.length; i++) {
            String stepState = i < active ? "done" : (i == active ? (alert ? "alert" : "active") : "pending");
            HTMLElement pill = add(bar, "span", "");
            pill.className = "stepper-pill";
            pill.setAttribute("data-step", stepState);
            if ("done".equals(stepState)) Icons.inline(pill, Icons.CHECK);
            else if ("alert".equals(stepState)) Icons.inline(pill, Icons.TRIANGLE_EXCLAMATION_SOLID);
            else if ("active".equals(stepState)) Icons.inline(pill, Icons.BOLT);
            pill.appendChild(DomGlobal.document.createTextNode((i + 1) + ". " + labels[i]));
        }
    }

    public static int pipelineStageIndex(String state) {
        if (state == null) return 0;
        switch (state) {
            case "pact_drafted":
                return 1;
            case "crest_review":
            case "blocked_on_decision":
                return 2;
            case "cell_running":
            case "gate_checking":
            case "integrating":
                return 3;
            case "verified":
            case "closed":
                return 4;
            default:
                return 0;
        }
    }

    public static HTMLElement action(Element parent, String label, Runnable handler, boolean primary) {
        return actionWithIcon(parent, label, handler, primary, null, false);
    }

    public static HTMLElement actionWithIcon(Element parent, String label, Runnable handler, boolean primary, Icons.Icon icon, boolean trailing) {
        HTMLElement b = add(parent, primary ? "md-filled-button" : "md-outlined-button", label);
        if (trailing) b.setAttribute("trailing-icon", "");
        if (icon != null) Icons.slot(b, "icon", icon);
        b.addEventListener("click", event -> handler.run());
        return b;
    }

    public static HTMLElement tonalAction(Element parent, String label, Runnable handler) {
        HTMLElement b = add(parent, "md-filled-tonal-button", label);
        b.addEventListener("click", event -> handler.run());
        return b;
    }

    public static HTMLElement textAction(Element parent, String label, Runnable handler) {
        return textActionWithIcon(parent, label, handler, null);
    }

    public static HTMLElement textActionWithIcon(Element parent, String label, Runnable handler, Icons.Icon icon) {
        HTMLElement b = add(parent, "md-text-button", label);
        if (icon != null) Icons.slot(b, "icon", icon);
        b.addEventListener("click", event -> handler.run());
        return b;
    }

    public static HTMLElement divider(Element parent) {
        HTMLElement d = add(parent, "md-divider", "");
        d.className = "card-divider";
        return d;
    }

    /** Value of a sayaya-ui form field (md-outlined-text-field / md-outlined-select). */
    public static String fieldValue(Element field) {
        Object v = Js.asPropertyMap(field).get("value");
        return v == null ? "" : String.valueOf(v);
    }

    public static void setFieldValue(Element field, String value) {
        Js.asPropertyMap(field).set("value", value == null ? "" : value);
    }

    public static boolean isChecked(Element el) {
        if (el == null) return false;
        Object v = Js.asPropertyMap(el).get("checked");
        if (v instanceof Boolean) return (Boolean) v;
        Object sel = Js.asPropertyMap(el).get("selected");
        if (sel instanceof Boolean) return (Boolean) sel;
        return el.hasAttribute("checked") || el.hasAttribute("selected");
    }

    public static void setChecked(Element el, boolean checked) {
        if (el == null) return;
        Js.asPropertyMap(el).set("checked", checked);
        if (checked) el.setAttribute("checked", "");
        else el.removeAttribute("checked");
    }

    public static void empty(String message) {
        HTMLElement c = add(root(), "div", "");
        c.className = "empty";
        add(c, "h2", message);
    }

    /** Renders zone-filtered external tracker / PR / incident links using M3 `md-chip-set` + link `md-assist-chip`. */
    public static void externalLinks(Element parent, List<JSONValue> links) {
        if (links == null || links.isEmpty()) return;
        HTMLElement row = null;
        for (JSONValue val : links) {
            JSONObject obj = val == null ? null : val.isObject();
            if (obj == null) continue;
            String label = str(obj, "label");
            String ref = str(obj, "ref");
            String url = str(obj, "url");
            String provider = str(obj, "provider");
            if (label.isEmpty()) label = ref;
            if (label.isEmpty()) continue;
            if (row == null) {
                row = add(parent, "md-chip-set", "");
                row.className = "ext-links";
            }
            boolean safeHttp = url.startsWith("https://") || url.startsWith("http://");
            if (safeHttp) {
                HTMLElement chip = add(row, "md-assist-chip", "");
                chip.className = "ext-link";
                chip.setAttribute("label", label);
                chip.setAttribute("href", url);
                chip.setAttribute("target", "_blank");
                if (!provider.isEmpty()) chip.setAttribute("data-provider", provider);
                if (!ref.isEmpty()) chip.setAttribute("title", ref);
                Icons.slot(chip, "icon", Icons.forProvider(provider));
                chip.addEventListener("click", Event::stopPropagation);
            } else {
                HTMLElement chip = add(row, "md-suggestion-chip", "");
                chip.className = "ext-link ext-ref-only";
                chip.setAttribute("label", label);
                chip.setAttribute("disabled", "");
                if (!provider.isEmpty()) chip.setAttribute("data-provider", provider);
                Icons.slot(chip, "icon", Icons.forProvider(provider));
            }
        }
    }

    /**
     * Renders read-only CI workflow execution results strictly bound to {@code candidate_sha}
     * (used on both Release cards and {@code deploy_approve} Decision cards).
     */
    public static void renderCIReport(Element parent, JSONObject ciReport) {
        if (parent == null || ciReport == null) return;
        String candSha = str(ciReport, "candidate_sha");
        String overall = str(ciReport, "overall_status");
        String errText = str(ciReport, "error");
        List<JSONValue> checks = values(ciReport, "checks");
        if (candSha.isEmpty() && checks.isEmpty() && errText.isEmpty() && !"ambiguous".equals(overall)) return;

        boolean queryFailed = !errText.isEmpty() && ("missing".equals(overall) || overall.isEmpty());
        HTMLElement box = add(parent, "section", "");
        box.className = "ci-status-panel";
        box.setAttribute("data-ci-status", queryFailed ? "error" : overall);

        HTMLElement head = add(box, "div", "");
        head.className = "ci-panel-head";
        HTMLElement titleWrap = add(head, "span", "");
        titleWrap.className = "ci-panel-title";
        Icons.inline(titleWrap, queryFailed ? Icons.TRIANGLE_EXCLAMATION_SOLID : ciStatusIcon(overall));
        titleWrap.appendChild(DomGlobal.document.createTextNode(Labels.t("view.s022", "후보 커밋 CI 검증")));

        HTMLElement badge = add(head, "small", queryFailed ? Labels.t("view.s053", "조회 오류") : ciStatusLabel(overall));
        badge.setAttribute("data-tone", queryFailed ? "error" : ciStatusTone(overall));

        String shortSha = candSha.length() > 10 ? candSha.substring(0, 10) : candSha;
        String repo = str(ciReport, "repo");
        String metaText = (repo.isEmpty() ? "" : repo + " @ ") + shortSha;
        if (!metaText.isEmpty()) {
            HTMLElement shaCode = add(box, "code", metaText);
            shaCode.className = "ci-sha-code";
            if (!candSha.isEmpty()) shaCode.setAttribute("title", candSha);
        }
        if (!errText.isEmpty()) {
            HTMLElement warn = add(box, "div", "");
            warn.className = "doc-drift-alert";
            Icons.inline(warn, Icons.TRIANGLE_EXCLAMATION_SOLID);
            warn.appendChild(DomGlobal.document.createTextNode(errText));
        }

        if (!checks.isEmpty()) {
            HTMLElement list = add(box, "div", "");
            list.className = "ci-check-list";
            for (JSONValue val : checks) {
                JSONObject chk = val == null ? null : val.isObject();
                if (chk == null) continue;
                String wf = str(chk, "workflow");
                String st = str(chk, "status");
                String doneAt = str(chk, "completed_at");
                String runUrl = str(chk, "run_url");
                String prov = str(chk, "provider");

                HTMLElement row = add(list, "div", "");
                row.className = "ci-check-row";
                row.setAttribute("data-status", st);

                HTMLElement wfLeft = add(row, "div", "");
                wfLeft.className = "ci-check-main";
                Icons.inline(wfLeft, ciStatusIcon(st));
                add(wfLeft, "strong", wf);
                HTMLElement stPill = add(wfLeft, "small", ciStatusLabel(st));
                stPill.setAttribute("data-tone", ciStatusTone(st));

                HTMLElement wfRight = add(row, "div", "");
                wfRight.className = "ci-check-meta";
                if (!doneAt.isEmpty()) {
                    HTMLElement ts = add(wfRight, "span", doneAt);
                    ts.className = "ci-check-time";
                }
                if (runUrl.startsWith("https://") || runUrl.startsWith("http://")) {
                    HTMLElement chip = add(wfRight, "md-assist-chip", "");
                    chip.className = "ext-link ci-run-link";
                    chip.setAttribute("label", Labels.t("view.s023", "실행 로그"));
                    chip.setAttribute("href", runUrl);
                    chip.setAttribute("target", "_blank");
                    if (!prov.isEmpty()) chip.setAttribute("data-provider", prov);
                    Icons.slot(chip, "icon", Icons.forProvider(prov));
                    chip.addEventListener("click", Event::stopPropagation);
                }
            }
        }
    }

    /** Renders read-only Argo CD GitOps sync and health verification against {@code candidate_sha}. */
    public static void renderGitOpsReport(Element parent, JSONObject gitopsReport) {
        if (parent == null || gitopsReport == null) return;
        String app = str(gitopsReport, "application");
        if (app.isEmpty()) return;

        String sync = str(gitopsReport, "sync_status");
        String health = str(gitopsReport, "health_status");
        boolean revMatch = bool(gitopsReport, "revision_match");
        String syncedRev = str(gitopsReport, "synced_revision");
        String candSha = str(gitopsReport, "candidate_sha");
        String finishedAt = str(gitopsReport, "finished_at");
        String appUrl = str(gitopsReport, "app_url");

        boolean ok = "Synced".equals(sync) && "Healthy".equals(health) && (candSha.isEmpty() || revMatch);
        boolean degraded = "Degraded".equals(health) || "Missing".equals(health) || (!candSha.isEmpty() && !revMatch && !"Progressing".equals(health));
        String tone = ok ? "done" : (degraded ? "error" : "warn");

        HTMLElement box = add(parent, "section", "");
        box.className = "ci-status-panel gitops-panel";
        box.setAttribute("data-ci-status", ok ? "passed" : (degraded ? "failed" : "running"));

        HTMLElement head = add(box, "div", "");
        head.className = "ci-panel-head";
        HTMLElement titleWrap = add(head, "span", "");
        titleWrap.className = "ci-panel-title";
        Icons.inline(titleWrap, Icons.CUBES);
        titleWrap.appendChild(DomGlobal.document.createTextNode(Labels.t("view.s035", "Argo CD 운영 동기화 상태")));

        HTMLElement badge = add(head, "small", sync + " / " + health);
        badge.setAttribute("data-tone", tone);

        HTMLElement row = add(box, "div", "");
        row.className = "ci-check-row";
        HTMLElement left = add(row, "div", "");
        left.className = "ci-check-main";
        add(left, "strong", app);
        if (!syncedRev.isEmpty()) {
            String shortRev = syncedRev.length() > 10 ? syncedRev.substring(0, 10) : syncedRev;
            add(left, "code", shortRev);
        }
        if (!candSha.isEmpty()) {
            HTMLElement matchBadge = add(left, "small", revMatch
                    ? Labels.t("view.s036", "후보 SHA 일치")
                    : Labels.t("view.s037", "후보 SHA 불일치"));
            matchBadge.setAttribute("data-tone", revMatch ? "done" : "error");
        }

        HTMLElement right = add(row, "div", "");
        right.className = "ci-check-meta";
        if (!finishedAt.isEmpty()) {
            add(right, "span", finishedAt).className = "ci-check-time";
        }
        if (appUrl.startsWith("https://") || appUrl.startsWith("http://")) {
            HTMLElement chip = add(right, "md-assist-chip", "");
            chip.className = "ext-link";
            chip.setAttribute("label", "Argo CD");
            chip.setAttribute("href", appUrl);
            chip.setAttribute("target", "_blank");
            chip.setAttribute("data-provider", "argocd");
            Icons.slot(chip, "icon", Icons.CUBES);
            chip.addEventListener("click", Event::stopPropagation);
        }
    }

    /** Renders read-only Prometheus canary metric observation (Before -> After vs Threshold). */
    public static void renderCanaryReport(Element parent, JSONObject canaryReport) {
        if (parent == null || canaryReport == null) return;
        String state = str(canaryReport, "state");
        List<JSONValue> metrics = values(canaryReport, "metrics");
        if (state.isEmpty() && metrics.isEmpty()) return;

        String tone = "healthy".equals(state) ? "done"
                : (("breached".equals(state) || "ambiguous".equals(state)) ? "error" : "warn");
        String stateLabel;
        if ("healthy".equals(state)) stateLabel = Labels.t("view.s039", "기준선 이내 정상");
        else if ("breached".equals(state)) stateLabel = Labels.t("view.s040", "기준선 이탈 경보");
        else if ("missing".equals(state)) stateLabel = Labels.t("view.s049", "필수 지표 누락");
        else if ("ambiguous".equals(state)) stateLabel = Labels.t("view.s050", "다중 시계열 오류");
        else stateLabel = Labels.t("view.s041", "카나리 관측 중");

        HTMLElement box = add(parent, "section", "");
        box.className = "ci-status-panel canary-panel";
        box.setAttribute("data-ci-status", "healthy".equals(state) ? "passed"
                : (("breached".equals(state) || "ambiguous".equals(state)) ? "failed" : "running"));

        HTMLElement head = add(box, "div", "");
        head.className = "ci-panel-head";
        HTMLElement titleWrap = add(head, "span", "");
        titleWrap.className = "ci-panel-title";
        Icons.inline(titleWrap, Icons.WAVE_PULSE);
        String win = str(canaryReport, "window");
        titleWrap.appendChild(DomGlobal.document.createTextNode(
                Labels.t("view.s038", "Prometheus 카나리 관측") + (win.isEmpty() ? "" : " (" + win + ")")));

        HTMLElement badge = add(head, "small", stateLabel);
        badge.setAttribute("data-tone", tone);

        if (!metrics.isEmpty()) {
            HTMLElement list = add(box, "div", "");
            list.className = "ci-check-list";
            for (JSONValue mv : metrics) {
                JSONObject m = mv == null ? null : mv.isObject();
                if (m == null) continue;
                String key = str(m, "key");
                String unit = str(m, "unit");
                String mStatus = str(m, "status");
                boolean breached = bool(m, "breached") || "breached".equals(mStatus);
                boolean ambiguous = "ambiguous".equals(mStatus);
                boolean missing = "missing".equals(mStatus) || (!bool(m, "has_after") && !ambiguous && !breached && !"ok".equals(mStatus));
                double before = num(m, "baseline");
                double current = num(m, "current");
                double threshold = num(m, "threshold");
                String dir = str(m, "direction");
                String cmp = "min".equals(dir) ? ">= " : "<= ";

                HTMLElement row = add(list, "div", "");
                row.className = "ci-check-row";
                HTMLElement left = add(row, "div", "");
                left.className = "ci-check-main";
                Icons.inline(left, (breached || ambiguous || missing) ? Icons.TRIANGLE_EXCLAMATION_SOLID : Icons.CIRCLE_CHECK_SOLID);
                add(left, "strong", key);
                String rowBadgeTxt = breached ? Labels.t("view.s042", "이탈")
                        : (ambiguous ? Labels.t("view.s052", "다중 시계열")
                        : (missing ? Labels.t("view.s051", "누락") : Labels.t("view.s043", "정상")));
                String rowTone = (breached || ambiguous) ? "error" : (missing ? "warn" : "done");
                HTMLElement stBadge = add(left, "small", rowBadgeTxt);
                stBadge.setAttribute("data-tone", rowTone);

                HTMLElement right = add(row, "div", "");
                right.className = "ci-check-meta";
                String suffix = unit.isEmpty() ? "" : unit;
                String valText = missing ? ("— (" + Labels.t("view.s044", "기준 ") + cmp + fmtNum(threshold) + suffix + ")")
                        : (fmtNum(before) + suffix + " -> " + fmtNum(current) + suffix
                        + " (" + Labels.t("view.s044", "기준 ") + cmp + fmtNum(threshold) + suffix + ")");
                add(right, "code", valText);
            }
        }
        String dashUrl = str(canaryReport, "dashboard_url");
        if (dashUrl.startsWith("https://") || dashUrl.startsWith("http://")) {
            HTMLElement row = add(box, "div", "");
            row.className = "ci-check-meta";
            HTMLElement chip = add(row, "md-assist-chip", "");
            chip.className = "ext-link";
            chip.setAttribute("label", Labels.t("view.s045", "관측 대시보드"));
            chip.setAttribute("href", dashUrl);
            chip.setAttribute("target", "_blank");
            chip.setAttribute("data-provider", "prometheus");
            Icons.slot(chip, "icon", Icons.WAVE_PULSE);
            chip.addEventListener("click", Event::stopPropagation);
        }
    }

    /** Renders outbound published Case completion reports or Release Notes (Obsidian Vault / Confluence). */
    public static void renderPublishedDocs(Element parent, List<JSONValue> publishedDocs) {
        if (parent == null || publishedDocs == null || publishedDocs.isEmpty()) return;
        HTMLElement box = add(parent, "section", "");
        box.className = "doc-refs-panel published-docs-panel";

        HTMLElement head = add(box, "div", "");
        head.className = "ci-panel-head";
        HTMLElement titleWrap = add(head, "span", "");
        titleWrap.className = "ci-panel-title";
        Icons.inline(titleWrap, Icons.FILE_LINES);
        titleWrap.appendChild(DomGlobal.document.createTextNode(Labels.t("view.s046", "발행된 완료 보고서 및 릴리즈 노트")));

        for (JSONValue val : publishedDocs) {
            JSONObject doc = val == null ? null : val.isObject();
            if (doc == null) continue;
            String prov = str(doc, "provider");
            String src = str(doc, "source_name");
            String title = str(doc, "title");
            String ver = str(doc, "version");
            String relPath = str(doc, "rel_path");
            String docId = str(doc, "doc_id");
            String url = str(doc, "url");
            boolean preserved = bool(doc, "preserved_existing");

            HTMLElement row = add(box, "div", "");
            row.className = "ci-check-row";
            HTMLElement left = add(row, "div", "");
            left.className = "ci-check-main";
            Icons.inline(left, Icons.forProvider(prov));
            String display = !title.isEmpty() ? title : (!relPath.isEmpty() ? relPath : docId);
            add(left, "strong", display);
            HTMLElement provBadge = add(left, "small", prov + (ver.isEmpty() ? "" : " v" + ver));
            provBadge.setAttribute("data-tone", "done");
            if (preserved) {
                HTMLElement pBadge = add(left, "small", Labels.t("view.s047", "기존 수기 편집본 보존됨"));
                pBadge.setAttribute("data-tone", "warn");
            }

            HTMLElement right = add(row, "div", "");
            right.className = "ci-check-meta";
            String loc = !relPath.isEmpty() ? (src.isEmpty() ? relPath : src + ":" + relPath)
                    : (src.isEmpty() ? docId : src + "#" + docId);
            if (!loc.isEmpty()) add(right, "code", loc);
            if (url.startsWith("https://") || url.startsWith("http://")) {
                HTMLElement chip = add(right, "md-assist-chip", "");
                chip.className = "ext-link";
                chip.setAttribute("label", Labels.t("view.s026", "원문 열기"));
                chip.setAttribute("href", url);
                chip.setAttribute("target", "_blank");
                chip.setAttribute("data-provider", prov);
                Icons.slot(chip, "icon", Icons.EXTERNAL_LINK);
                chip.addEventListener("click", Event::stopPropagation);
            }
        }
    }

    /**
     * Renders version/hash-pinned reference documents (Confluence runbooks &amp; Obsidian Vault Markdown notes),
     * highlighting pre-approval drift and separating post-approval notes from frozen decision snapshots.
     */
    public static void renderDocReferences(Element parent, List<JSONValue> docRefs) {
        if (parent == null || docRefs == null || docRefs.isEmpty()) return;
        HTMLElement box = add(parent, "section", "");
        box.className = "doc-refs-panel";

        HTMLElement head = add(box, "div", "");
        head.className = "ci-panel-head";
        HTMLElement titleWrap = add(head, "span", "");
        titleWrap.className = "ci-panel-title";
        Icons.inline(titleWrap, Icons.FILE_LINES);
        titleWrap.appendChild(DomGlobal.document.createTextNode(Labels.t("view.s024", "참조 문서 스냅샷 (미승인 · 공식 지침 아님)")));

        for (JSONValue val : docRefs) {
            JSONObject ref = val == null ? null : val.isObject();
            if (ref == null) continue;
            String prov = str(ref, "provider");
            String docId = str(ref, "doc_id");
            String title = str(ref, "title");
            String revVer = str(ref, "reviewed_version");
            String url = str(ref, "url");
            String excerpt = str(ref, "snapshot_excerpt");
            boolean drifted = bool(ref, "drifted");
            boolean postDec = bool(ref, "post_decision");
            String driftNotice = str(ref, "drift_notice");

            HTMLElement item = add(box, "div", "");
            item.className = "doc-ref-item";
            if (drifted) item.setAttribute("data-drifted", "true");

            HTMLElement top = add(item, "div", "");
            top.className = "ci-check-row";
            HTMLElement left = add(top, "div", "");
            left.className = "ci-check-main";
            Icons.inline(left, Icons.forProvider(prov));
            add(left, "strong", title.isEmpty() ? docId : title);
            HTMLElement verBadge = add(left, "small",
                    Labels.t("view.s025", "고정 버전 ") + (revVer.isEmpty() ? "—" : revVer));
            verBadge.setAttribute("data-tone", drifted ? "warn" : "done");
            if (postDec) {
                HTMLElement postBadge = add(left, "small", Labels.t("view.s048", "승인 이후 후속 첨부"));
                postBadge.setAttribute("data-tone", "neutral");
            }

            HTMLElement right = add(top, "div", "");
            right.className = "ci-check-meta";
            add(right, "code", prov + ":" + docId);
            if (url.startsWith("https://") || url.startsWith("http://")) {
                HTMLElement chip = add(right, "md-assist-chip", "");
                chip.className = "ext-link";
                chip.setAttribute("label", Labels.t("view.s026", "원문 열기"));
                chip.setAttribute("href", url);
                chip.setAttribute("target", "_blank");
                Icons.slot(chip, "icon", Icons.EXTERNAL_LINK);
                chip.addEventListener("click", Event::stopPropagation);
            }

            if (drifted && !driftNotice.isEmpty()) {
                HTMLElement warn = add(item, "div", "");
                warn.className = "doc-drift-alert";
                Icons.inline(warn, Icons.TRIANGLE_EXCLAMATION_SOLID);
                warn.appendChild(DomGlobal.document.createTextNode(
                        driftNotice + Labels.t("view.s027", " — 승인 전 원문이 변경되었습니다")));
            }
            if (!excerpt.isEmpty()) {
                renderMarkdownDocReader(item, Labels.t("view.s028", "검토 당시 고정 본문 스냅샷 열람"), null, excerpt, "doc-snapshot-reader");
            }
        }
    }

    private static String fmtNum(double v) {
        long rounded = Math.round(v * 100.0);
        if (rounded % 100 == 0) return String.valueOf(rounded / 100);
        if (rounded % 10 == 0) return (rounded / 100) + "." + Math.abs((rounded / 10) % 10);
        long absRem = Math.abs(rounded % 100);
        return (rounded / 100) + "." + (absRem < 10 ? "0" + absRem : String.valueOf(absRem));
    }

    private static Icons.Icon ciStatusIcon(String st) {
        if ("passed".equals(st)) return Icons.CIRCLE_CHECK_SOLID;
        if ("running".equals(st)) return Icons.ARROWS_ROTATE;
        if ("ambiguous".equals(st)) return Icons.TRIANGLE_EXCLAMATION_SOLID;
        if ("failed".equals(st) || "cancelled".equals(st)) return Icons.TRIANGLE_EXCLAMATION_SOLID;
        return Icons.CLOCK;
    }

    private static String ciStatusTone(String st) {
        if ("passed".equals(st)) return "done";
        if ("running".equals(st) || "ambiguous".equals(st)) return "warn";
        if ("failed".equals(st) || "cancelled".equals(st)) return "error";
        return "neutral";
    }

    private static String ciStatusLabel(String st) {
        if ("passed".equals(st)) return Labels.t("view.s029", "필수 검사 통과");
        if ("running".equals(st)) return Labels.t("view.s030", "재실행 / 진행 중");
        if ("failed".equals(st)) return Labels.t("view.s031", "검사 실패");
        if ("cancelled".equals(st)) return Labels.t("view.s032", "취소됨");
        if ("ambiguous".equals(st)) return Labels.t("view.s034", "CI 커넥터 선택 필요");
        return Labels.t("view.s033", "해당 SHA 실행 없음");
    }

    /**
     * Renders a collapsible `<details class="doc-reader">` viewer that lazily renders Markdown
     * (including Mermaid diagrams) when opened and provides a raw-source toggle.
     */
    public static HTMLElement renderMarkdownDocReader(Element parent, String summaryText, Icons.Icon icon, String content, String extraClass) {
        HTMLDetailsElement det = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        det.className = (extraClass == null || extraClass.trim().isEmpty())
                ? "doc-reader"
                : ("doc-reader " + extraClass.trim());
        HTMLElement sum = add(det, "summary", "");
        if (icon != null) Icons.inline(sum, icon);
        add(sum, "span", summaryText == null ? "" : summaryText);

        HTMLElement body = add(det, "div", "");
        body.className = "doc-reader-body";
        final boolean[] rendered = new boolean[]{false};
        Runnable mountBody = () -> {
            if (rendered[0]) return;
            rendered[0] = true;
            HTMLElement toolbar = add(body, "div", "");
            toolbar.className = "doc-reader-toolbar";
            HTMLElement toggleBtn = add(toolbar, "button", Labels.t("docReader.viewRaw", "원문 보기"));
            toggleBtn.className = "doc-reader-toggle";
            toggleBtn.setAttribute("type", "button");

            HTMLElement mdWrap = renderMarkdown(body, content);
            HTMLElement rawPre = add(body, "pre", content == null ? "" : content);
            rawPre.className = "doc-reader-raw";
            rawPre.setAttribute("hidden", "");

            toggleBtn.addEventListener("click", evt -> {
                boolean showRaw = rawPre.hasAttribute("hidden");
                if (showRaw) {
                    rawPre.removeAttribute("hidden");
                    mdWrap.setAttribute("hidden", "");
                } else {
                    rawPre.setAttribute("hidden", "");
                    mdWrap.removeAttribute("hidden");
                }
                toggleBtn.textContent = showRaw
                        ? Labels.t("docReader.viewRendered", "서식 보기")
                        : Labels.t("docReader.viewRaw", "원문 보기");
            });
        };
        det.addEventListener("toggle", evt -> {
            if (det.open) mountBody.run();
        });
        parent.appendChild(det);
        return det;
    }

    /**
     * Renders GitHub-flavored Markdown prose (`**bold**`, `` `code` ``, fenced code blocks, Mermaid diagrams,
     * headings, tables, task/bullet/numbered lists, blockquotes, and `http(s)` links) strictly via safe DOM
     * element construction (NEVER `innerHTML`), preventing XSS on untrusted/unverified agent output.
     */
    public static HTMLElement renderMarkdown(Element parent, String markdown) {
        HTMLElement rootEl = add(parent, "div", "");
        rootEl.className = "md-prose";
        if (markdown == null || markdown.trim().isEmpty()) return rootEl;
        try {
            dev.sayaya.nerv.bridge.Host.renderMarkdown(rootEl, markdown);
        } catch (Throwable ignored) {
            add(rootEl, "p", markdown).className = "md-p";
        }
        return rootEl;
    }

    public static String resolveSeatRuntimeState(JSONObject payload, String seatId, String sessionId) {
        if (payload == null || seatId == null || seatId.trim().isEmpty()) return "stopped";
        JSONObject states = obj(payload, "seat_runtime_states");
        if (states == null) return "stopped";
        JSONObject seatObj = obj(states, seatId.trim());
        if (seatObj == null) return "stopped";
        String sess = sessionId == null ? "" : sessionId.trim();
        if (!sess.isEmpty()) {
            JSONObject sessMap = obj(seatObj, "sessions");
            if (sessMap != null) {
                String sessState = str(sessMap, sess);
                if (!sessState.isEmpty()) return sessState;
            }
        }
        String agg = str(seatObj, "state");
        return agg.isEmpty() ? "stopped" : agg;
    }

    public static String agentRuntimeLabel(String state) {
        if ("working".equals(state)) return Labels.t("agent.state.working", "작업 중");
        if ("booting".equals(state)) return Labels.t("agent.state.booting", "부팅 중");
        if ("idle".equals(state)) return Labels.t("agent.state.idle", "대기 중");
        return Labels.t("agent.state.stopped", "미기동");
    }

    public static String agentRuntimeTooltip(String state) {
        if ("working".equals(state)) return Labels.t("agent.state.working_tip", "에이전트 프로세스 실행 중 (작업 중)");
        if ("booting".equals(state)) return Labels.t("agent.state.booting_tip", "에이전트 프로세스 시작 및 초기화 중");
        if ("idle".equals(state)) return Labels.t("agent.state.idle_tip", "에이전트 프로세스 상주 중 (유휴 대기)");
        return Labels.t("agent.state.stopped_tip", "상주 프로세스 미기동 (요청 시 자동 시작)");
    }

    public static HTMLElement appendAgentStatusBadge(HTMLElement parent, JSONObject payload, String seatId, String sessionId) {
        String state = resolveSeatRuntimeState(payload, seatId, sessionId);
        HTMLElement badge = add(parent, "span", "");
        badge.className = "agent-runtime-badge";
        badge.setAttribute("data-runtime-state", state);
        badge.title = agentRuntimeTooltip(state);
        HTMLElement dot = add(badge, "span", "");
        dot.className = "agent-runtime-dot";
        dot.setAttribute("aria-hidden", "true");
        HTMLElement lbl = add(badge, "span", agentRuntimeLabel(state));
        lbl.className = "agent-runtime-label";
        return badge;
    }

    public static void renderCollapsibleToolCalls(Element parent, List<String> toolLines) {
        if (toolLines == null || toolLines.isEmpty()) return;
        if (toolLines.size() <= 4) {
            for (String line : toolLines) {
                renderSingleToolCallRow(parent, line);
            }
            return;
        }
        HTMLElement details = add(parent, "details", "");
        details.className = "md-tool-call";
        HTMLElement summary = add(details, "summary", "");
        summary.className = "md-tool-summary";
        Icons.inline(summary, Icons.GEARS);
        add(summary, "span", Labels.t("md.toolCalls", "도구 호출 ") + toolLines.size() + Labels.t("md.toolCallsUnit", "건")).className = "md-tool-name";
        StringBuilder preview = new StringBuilder();
        for (int idx = 0; idx < Math.min(toolLines.size(), 3); idx++) {
            String[] parsed = splitToolLine(toolLines.get(idx));
            if (preview.length() > 0) preview.append(", ");
            preview.append(parsed[1]);
        }
        if (toolLines.size() > 3) preview.append(" ...");
        add(summary, "span", preview.toString()).className = "md-tool-preview";

        HTMLElement body = add(details, "div", "");
        body.className = "md-tool-body";
        for (String line : toolLines) {
            renderSingleToolCallRow(body, line);
        }
    }

    private static void renderSingleToolCallRow(Element parent, String line) {
        String[] parsed = splitToolLine(line);
        HTMLElement details = add(parent, "details", "");
        details.className = "md-tool-call";
        HTMLElement summary = add(details, "summary", "");
        summary.className = "md-tool-summary";
        Icons.inline(summary, "cmd".equals(parsed[0]) ? Icons.BOLT : Icons.GEARS);
        add(summary, "span", parsed[0]).className = "md-tool-tag";
        add(summary, "span", parsed[1]).className = "md-tool-name";
        if (!parsed[2].isEmpty()) {
            add(summary, "span", parsed[2]).className = "md-tool-preview";
        }
        if (!parsed[2].isEmpty()) {
            HTMLElement body = add(details, "div", "");
            body.className = "md-tool-body";
            renderToolArgsMagiStyle(body, parsed[2]);
        }
    }

    private static void renderToolArgsMagiStyle(Element parent, String rawArgs) {
        String trimmed = rawArgs == null ? "" : rawArgs.trim();
        if (trimmed.startsWith("{") && trimmed.endsWith("}")) {
            try {
                JSONValue parsed = JSONParser.parseStrict(trimmed);
                JSONObject obj = parsed == null ? null : parsed.isObject();
                if (obj != null && !obj.keySet().isEmpty()) {
                    HTMLElement grid = add(parent, "div", "");
                    grid.className = "md-tool-args-grid";
                    for (String key : obj.keySet()) {
                        JSONValue val = obj.get(key);
                        String valStr = val == null ? "" : (val.isString() != null ? val.isString().stringValue() : val.toString());
                        add(grid, "span", key).className = "md-tool-argk";
                        HTMLElement vEl = add(grid, "pre", valStr);
                        vEl.className = valStr.contains("\n") || valStr.length() > 80 ? "md-tool-argv tall" : "md-tool-argv";
                    }
                    return;
                }
            } catch (Exception ignored) {}
        }
        add(parent, "pre", trimmed).className = "md-tool-args";
    }

    private static String[] splitToolLine(String line) {
        String tag = "tool";
        String rest = line;
        if (line.startsWith("[tool:fail] ")) {
            tag = "tool:fail";
            rest = line.substring(12).trim();
        } else if (line.startsWith("[tool] ")) {
            tag = "tool";
            rest = line.substring(7).trim();
        } else if (line.startsWith("[cmd] ")) {
            tag = "cmd";
            rest = line.substring(6).trim();
        } else if (line.startsWith("[compaction:start]")) {
            tag = "compaction";
            String extra = line.substring(18).trim();
            rest = "↯ " + Labels.t("cases.compacting", "컨텍스트 압축 중") + (extra.isEmpty() ? "" : " | " + extra);
        } else if (line.startsWith("[compaction:done]")) {
            tag = "compaction";
            String extra = line.substring(17).trim();
            rest = "↯ " + Labels.t("cases.compacted", "컨텍스트 압축 완료") + (extra.isEmpty() ? "" : " | " + extra);
        } else if (line.startsWith("[subagent:start]")) {
            tag = Labels.t("cases.subagentRunning", "서브에이전트");
            rest = line.substring(16).trim();
        } else if (line.startsWith("[subagent:done]")) {
            tag = Labels.t("cases.subagentDone", "서브에이전트 완료");
            rest = line.substring(15).trim();
        } else if (line.startsWith("[subagent:fail]")) {
            tag = Labels.t("cases.subagentFail", "서브에이전트 실패");
            rest = line.substring(15).trim();
        } else if (line.startsWith("[council")) {
            int close = line.indexOf(']');
            if (close > 1) {
                tag = line.substring(1, close);
                rest = line.substring(close + 1).trim();
            }
        }
        String name = rest;
        String detail = "";
        int pipe = rest.indexOf(" | ");
        if (pipe > 0) {
            name = rest.substring(0, pipe).trim();
            detail = rest.substring(pipe + 3).trim();
        }
        return new String[]{tag, name, detail};
    }

    public static double parseIsoMillis(String iso) {
        if (iso == null) return 0;
        String trimmed = iso.trim();
        if (trimmed.isEmpty()) return 0;
        double ms = elemental2.core.JsDate.parse(trimmed);
        return Double.isNaN(ms) ? 0 : ms;
    }

    public static String formatArchivedTimestamp(String iso) {
        if (iso == null) return "";
        String trimmed = iso.trim();
        if (trimmed.isEmpty()) return "";
        double ms = elemental2.core.JsDate.parse(trimmed);
        if (Double.isNaN(ms)) {
            String normalized = trimmed.replace('T', ' ');
            return normalized.length() >= 16 ? normalized.substring(0, 16) : normalized;
        }
        elemental2.core.JsDate d = new elemental2.core.JsDate(ms);
        int year = d.getFullYear();
        int month = d.getMonth() + 1;
        int day = d.getDate();
        int hour = d.getHours();
        int minute = d.getMinutes();
        return year + "-" + pad2(month) + "-" + pad2(day) + " " + pad2(hour) + ":" + pad2(minute);
    }

    private static String pad2(int n) {
        return n < 10 ? ("0" + n) : String.valueOf(n);
    }

}
