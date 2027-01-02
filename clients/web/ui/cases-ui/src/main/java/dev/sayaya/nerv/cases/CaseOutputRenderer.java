package dev.sayaya.nerv.cases;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.RxBindings;
import dev.sayaya.nerv.components.SessionSuggestBox;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.subject.BehaviorSubject;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONBoolean;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONString;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.FlowGraph;
import dev.sayaya.nerv.components.View.CaseStepItem;
import elemental2.dom.AddEventListenerOptions;
import elemental2.dom.DOMRect;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.Event;
import elemental2.dom.EventListener;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.HTMLInputElement;
import elemental2.dom.KeyboardEvent;
import elemental2.dom.Node;
import elemental2.dom.TouchEvent;
import elemental2.dom.WheelEvent;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;

import static dev.sayaya.nerv.cases.Cases.*;

final class CaseOutputRenderer {
    private static String runDelegate(JSONObject run) {
        String name = str(run, "delegate").trim();
        if ("agy".equals(name)) return "Antigravity (agy)";
        if ("codex".equals(name)) return "Codex";
        return name.isEmpty() ? Labels.t("cases.unknownDelegate", "미상") : name;
    }

    private static final double FOLLOW_PAUSE_THRESHOLD_PX = 48.0;
    private static final double FOLLOW_USER_UP_PAUSE_THRESHOLD_PX = 8.0;
    private static final double FOLLOW_RESUME_THRESHOLD_PX = 24.0;
    private static final double FOLLOW_TOP_VISIBLE_MARGIN_PX = 48.0;
    private static final int FOLLOW_PROGRAMMATIC_GRACE_MS = 180;
    private static final double FOLLOW_USER_UP_INTENT_WINDOW_MS = 450.0;

    private final Cases host;
    private final CaseDetailPanel detail;
    private String logFilter = "all"; // "all" | "errors"
    private boolean followLive = true;
    private boolean followManuallyDisabled = false;
    private HTMLElement followBtn;
    private boolean programmaticScrollActive = false;
    private int programmaticScrollSeq = 0;
    private double lastUserUpIntentAt = 0;
    private double lastTouchClientY = Double.NaN;
    private EventListener followScrollListener;
    private EventListener followWheelListener;
    private EventListener followTouchStartListener;
    private EventListener followTouchMoveListener;
    private EventListener followKeyDownListener;

    CaseOutputRenderer(Cases host, CaseDetailPanel detail) {
        this.host = host;
        this.detail = detail;
    }

    void renderCaseCardOutputSnippet(HTMLElement cardEl, List<JSONValue> activeRuns, List<JSONValue> recentOutputs) {
        String actor = "";
        String reqLine = "";
        String line = "";
        boolean isLive = false;
        for (int i = 0; i < activeRuns.size(); i++) {
            JSONObject ar = activeRuns.get(i).isObject();
            if (ar == null) continue;
            String hl = str(ar, "output_headline");
            if (hl.isEmpty()) hl = lastLines(str(ar, "latest_output"), 1);
            String rl = str(ar, "request_summary");
            if (!hl.isEmpty() || !rl.isEmpty()) {
                actor = seatDisplayName(host.payloadForSessionTitles, str(ar, "seat_id")) + " / " + runDelegate(ar);
                reqLine = rl;
                line = hl;
                isLive = true;
                break;
            }
        }
        if (line.isEmpty() && reqLine.isEmpty() && !recentOutputs.isEmpty()) {
            JSONObject last = recentOutputs.get(recentOutputs.size() - 1).isObject();
            if (last != null) {
                String lastMode = str(last, "mode");
                boolean lastAutoPR = "auto_pr".equals(lastMode) || ("nerv".equals(str(last, "delegate")) && str(last, "run_id").contains("-pr-"));
                actor = lastAutoPR ? Labels.t("cases.autoPrActor", "NERV 자동 PR") : (seatDisplayName(host.payloadForSessionTitles, str(last, "seat_id")) + " / " + runDelegate(last));
                reqLine = lastAutoPR ? "" : str(last, "request_summary");
                line = str(last, "headline");
                if (line.isEmpty()) line = lastLines(str(last, "excerpt"), 1);
            }
        }
        if (line.isEmpty() && reqLine.isEmpty()) return;

        HTMLElement wrap = add(cardEl, "div", "");
        wrap.className = "case-output-preview";
        HTMLElement head = add(wrap, "div", "");
        head.className = "case-output-preview-head";
        add(head, "strong", Labels.t("cases.s165", "최근 출력") + (actor.isEmpty() ? "" : " (" + actor + ")"));
        if (isLive) {
            add(head, "small", Labels.t("cases.s159", "실시간 출력 중")).setAttribute("data-tone", "active");
        }
        if (!reqLine.isEmpty()) {
            add(wrap, "p", Labels.t("cases.s167", "받은 요청") + ": " + reqLine).className = "case-request-preview-line";
        }
        if (!line.isEmpty()) {
            add(wrap, "p", line).className = "case-output-preview-line";
        }
    }

    void renderRequestBlock(HTMLElement itemEl, String reqSummary, String reqPrompt) {
        String cleanSum = reqSummary == null ? "" : reqSummary.trim();
        String cleanPrompt = reqPrompt == null ? "" : reqPrompt.trim();
        if (cleanSum.isEmpty() && !cleanPrompt.isEmpty()) {
            cleanSum = lastLines(cleanPrompt, 1);
        }
        if (cleanSum.isEmpty()) return;

        // CASE-NERV-1584: Delegate to shared NervRunHistoryTimeline.renderRequestBlock so Case Detail
        // and Routine Detail share the same sanitized request renderer and DOM structure.
        Object shared = Js.asPropertyMap(DomGlobal.window).get("NervRunHistoryTimeline");
        if (shared != null) {
            Object fnObj = Js.asPropertyMap(shared).get("renderRequestBlock");
            if (fnObj != null) {
                jsinterop.base.JsPropertyMap<Object> opts = jsinterop.base.JsPropertyMap.of();
                opts.set("kickerLabel", Labels.t("cases.s167", "받은 요청"));
                opts.set("kickerSuffix", ":");
                opts.set("expandLabel", Labels.t("cases.s168", "전달된 요청 전문 펼치기"));
                opts.set("boxClass", "agent-request-block");
                opts.set("summaryClass", "agent-request-summary");
                ((elemental2.core.Function) fnObj).call(shared, itemEl, cleanSum, cleanPrompt, opts);
                return;
            }
        }

        HTMLElement reqBox = add(itemEl, "div", "");
        reqBox.className = "agent-request-block";
        add(reqBox, "span", Labels.t("cases.s167", "받은 요청") + ":").className = "agent-io-kicker";
        add(reqBox, "span", cleanSum).className = "agent-request-summary";
        if (!cleanPrompt.isEmpty() && (lineCount(cleanPrompt) > 1 || cleanPrompt.length() > cleanSum.length() + 12)) {
            HTMLDetailsElement reqExp = (HTMLDetailsElement) DomGlobal.document.createElement("details");
            reqExp.className = "agent-output-expand agent-request-expand";
            add(reqExp, "summary", Labels.t("cases.s168", "전달된 요청 전문 펼치기"));
            HTMLElement reqFullBox = add(reqExp, "div", "");
            reqFullBox.className = "agent-output-full";
            renderMarkdown(reqFullBox, cleanPrompt);
            reqBox.appendChild(reqExp);
        }
    }

    void renderCurrentTaskBlock(HTMLElement itemEl, String taskId, String mode) {
        String label = taskId == null ? "" : taskId.trim();
        if (label.isEmpty() && "investigate".equals(mode)) {
            label = Labels.t("cases.s006", "원인 및 해법 조사");
        }
        if (label.isEmpty()) return;
        HTMLElement taskBox = add(itemEl, "div", "");
        taskBox.className = "agent-request-block agent-current-task-block";
        add(taskBox, "span", Labels.t("cases.s179", "현재 작업") + ":").className = "agent-io-kicker";
        add(taskBox, "code", label);
    }

    void renderAgentOutputFeed(HTMLElement parent, List<JSONValue> activeRuns, List<JSONValue> recentOutputs) {
        panelAt(parent, "feed", () -> {
            HTMLElement feed = add(root(), "div", "");
            feed.id = "case-agent-output-feed";
            feed.className = "agent-output-feed";

            HTMLElement head = add(feed, "div", "");
            head.className = "agent-output-feed-head";
            HTMLElement title = add(head, "div", "");
            title.className = "agent-output-feed-title";
            Icons.inline(title, Icons.FILE_LINES);
            add(title, "span", Labels.t("cases.s157", "실행 상세 (받은 요청 / 현재 작업 / 최근 출력)"));
            add(head, "small", Labels.t("cases.s158", "에이전트 출력 원문, 미검증")).setAttribute("data-tone", "warn");

            HTMLElement tools = add(head, "div", "");
            tools.className = "agent-output-feed-tools";
            HTMLElement filterAllBtn = add(tools, "button", Labels.t("cases.logFilter.all", "전체"));
            filterAllBtn.setAttribute("type", "button");
            filterAllBtn.className = "case-log-tool-btn is-active";
            filterAllBtn.setAttribute("data-log-filter", "all");
            filterAllBtn.setAttribute("aria-pressed", "true");

            HTMLElement filterErrBtn = add(tools, "button", Labels.t("cases.logFilter.errors", "오류·결론만"));
            filterErrBtn.setAttribute("type", "button");
            filterErrBtn.className = "case-log-tool-btn";
            filterErrBtn.setAttribute("data-log-filter", "errors");
            filterErrBtn.setAttribute("aria-pressed", "false");

            HTMLElement followButton = add(tools, "button", Labels.t("cases.logFollow", "Follow"));
            followButton.setAttribute("type", "button");
            followButton.className = "case-log-tool-btn is-active";
            followButton.setAttribute("data-log-follow", "true");
            followButton.setAttribute("aria-pressed", "true");
            followButton.setAttribute("data-log-follow-state", "following");
            this.followBtn = followButton;
            this.followLive = true;
            this.followManuallyDisabled = false;
            this.programmaticScrollActive = false;
            this.lastUserUpIntentAt = 0;
            this.lastTouchClientY = Double.NaN;
            syncFollowButton();
            bindFollowListeners();

            filterAllBtn.addEventListener("click", evt -> {
                logFilter = "all";
                filterAllBtn.classList.add("is-active");
                filterAllBtn.setAttribute("aria-pressed", "true");
                filterErrBtn.classList.remove("is-active");
                filterErrBtn.setAttribute("aria-pressed", "false");
                applyLogFilter();
            });
            filterErrBtn.addEventListener("click", evt -> {
                logFilter = "errors";
                filterErrBtn.classList.add("is-active");
                filterErrBtn.setAttribute("aria-pressed", "true");
                filterAllBtn.classList.remove("is-active");
                filterAllBtn.setAttribute("aria-pressed", "false");
                applyLogFilter();
            });
            followButton.addEventListener("click", evt -> {
                if (followLive) {
                    followLive = false;
                    followManuallyDisabled = true;
                    syncFollowButton();
                } else {
                    followLive = true;
                    followManuallyDisabled = false;
                    lastUserUpIntentAt = 0;
                    syncFollowButton();
                    HTMLElement activeLive = findActiveLiveElement();
                    if (activeLive != null) {
                        scrollLiveToBottom(activeLive);
                    }
                }
            });

            outputList = add(feed, "div", "");
            outputList.className = "agent-output-list";
        });
        int displayed = 0;
        for (int i = 0; i < activeRuns.size(); i++) {
            JSONObject ar = activeRuns.get(i).isObject();
            if (ar == null) continue;
            String rawOut = str(ar, "latest_output");
            if (rawOut.isEmpty()) rawOut = str(ar, "output_headline");
            String reqSum = str(ar, "request_summary");
            String reqFull = str(ar, "request_prompt");
            if (rawOut.isEmpty() && reqSum.isEmpty() && reqFull.isEmpty()) continue;
            displayed++;
            String key = str(ar, "run_id");
            String arSessTitle = host.resolveCaseSessionTitle(str(ar, "seat_id"), str(ar, "session_id"), "");
            String liveUpdatedAt = str(ar, "updated_at").trim();
            if (liveUpdatedAt.isEmpty()) liveUpdatedAt = str(ar, "started_at").trim();
            HTMLElement item = panelAt(outputList, "live/" + (key.isEmpty() ? i : key), () -> renderLiveOutput(ar, reqSum, reqFull),
                    fields(ar, "seat_id", "delegate", "task_id", "session_id", "mode", "waiting_for_peers", "compacting", "compaction_note", "started_at"), arSessTitle, reqSum, reqFull);
            updateLiveOutput(item, rawOut, str(ar, "started_at"), liveUpdatedAt);
        }

        int shown = 0;
        for (int i = recentOutputs.size() - 1; i >= 0 && shown < 10; i--) {
            JSONObject ro = recentOutputs.get(i).isObject();
            if (ro == null) continue;
            String excerpt = str(ro, "report");
            if (excerpt.isEmpty()) excerpt = str(ro, "excerpt");
            if (excerpt.isEmpty()) excerpt = str(ro, "headline");
            String reqSum = str(ro, "request_summary");
            String reqFull = str(ro, "request_prompt");
            if (excerpt.isEmpty() && reqSum.isEmpty() && reqFull.isEmpty()) continue;
            displayed++;
            shown++;
            final String text = excerpt;
            final boolean isLatestHistory = shown == 1 && activeRuns.isEmpty();
            String key = str(ro, "output_id");
            String roSessTitle = host.resolveCaseSessionTitle(str(ro, "seat_id"), str(ro, "session_id"), "");
            panelAt(outputList, "history/" + (key.isEmpty() ? i : key), () -> renderOutputHistory(ro, text, reqSum, reqFull, isLatestHistory), ro, roSessTitle, isLatestHistory);
        }

        if (displayed == 0) panelAt(outputList, "empty-feed", () ->
                add(root(), "p", Labels.t("cases.s164", "아직 기록된 에이전트 요청 및 출력이 없습니다. 원인 조사 또는 셀 실행이 시작되면 전달된 요청과 최근 출력이 여기에 실시간 표시됩니다."))
                        .className = "agent-output-empty");
        applyLogFilter();
    }

    private void applyLogFilter() {
        if (outputList == null) return;
        boolean errorsOnly = "errors".equals(logFilter);
        elemental2.dom.NodeList<elemental2.dom.Element> items = outputList.querySelectorAll(".agent-output-item");
        for (int i = 0; i < items.getLength(); i++) {
            HTMLElement item = (HTMLElement) items.getAt(i);
            if (!errorsOnly) {
                CaseDetailPanel.setElementVisible(item, true);
                continue;
            }
            boolean isLive = "true".equals(item.getAttribute("data-live-run"));
            String st = item.getAttribute("data-output-status");
            String kind = item.getAttribute("data-output-kind");
            boolean keep = isLive
                    || "failed".equals(st) || "interrupted".equals(st) || "incomplete".equals(st)
                    || "assessment".equals(kind) || "auto_pr".equals(kind);
            CaseDetailPanel.setElementVisible(item, keep);
        }
    }

    HTMLElement outputList;

    private static double nowMs() {
        return elemental2.core.JsDate.now();
    }

    private static boolean isElementVisible(HTMLElement el) {
        if (el == null || !el.isConnected) return false;
        DOMRect rect = el.getBoundingClientRect();
        return rect != null && rect.height > 0 && rect.width > 0;
    }

    private HTMLElement findActiveLiveElement() {
        if (outputList == null || !outputList.isConnected) return null;
        elemental2.dom.NodeList<Element> liveNodes = outputList.querySelectorAll(".agent-output-item[data-live-run='true'] > .agent-live-activity");
        HTMLElement lastVisible = null;
        for (int i = 0; i < liveNodes.getLength(); i++) {
            HTMLElement el = (HTMLElement) liveNodes.getAt(i);
            if (isElementVisible(el)) {
                lastVisible = el;
            }
        }
        return lastVisible;
    }

    private void syncFollowButton() {
        if (followBtn == null) return;
        followBtn.classList.toggle("is-active", followLive);
        followBtn.setAttribute("data-log-follow", followLive ? "true" : "false");
        followBtn.setAttribute("aria-pressed", followLive ? "true" : "false");
        String state = followLive ? "following" : (followManuallyDisabled ? "manual-off" : "paused");
        followBtn.setAttribute("data-log-follow-state", state);
    }

    private void scrollLiveToBottom(HTMLElement liveEl) {
        if (!isElementVisible(liveEl)) return;
        programmaticScrollActive = true;
        final int seq = ++programmaticScrollSeq;
        liveEl.scrollIntoView(false);
        DomGlobal.setTimeout(args -> {
            if (programmaticScrollSeq == seq) {
                programmaticScrollActive = false;
            }
        }, FOLLOW_PROGRAMMATIC_GRACE_MS);
    }

    private void bindFollowListeners() {
        unbindFollowListeners();
        AddEventListenerOptions passiveCapture = AddEventListenerOptions.create();
        passiveCapture.setPassive(true);
        passiveCapture.setCapture(true);

        followScrollListener = this::handleFollowScroll;
        followWheelListener = evt -> {
            WheelEvent we = Js.uncheckedCast(evt);
            programmaticScrollActive = false;
            if (we != null && we.deltaY < 0) {
                lastUserUpIntentAt = nowMs();
            }
        };
        followTouchStartListener = evt -> {
            programmaticScrollActive = false;
            TouchEvent te = Js.uncheckedCast(evt);
            if (te != null && te.touches != null && te.touches.length > 0 && te.touches.getAt(0) != null) {
                lastTouchClientY = te.touches.getAt(0).clientY;
            } else {
                lastTouchClientY = Double.NaN;
            }
        };
        followTouchMoveListener = evt -> {
            programmaticScrollActive = false;
            TouchEvent te = Js.uncheckedCast(evt);
            if (te != null && te.touches != null && te.touches.length > 0 && te.touches.getAt(0) != null) {
                double cy = te.touches.getAt(0).clientY;
                if (!Double.isNaN(lastTouchClientY) && (cy - lastTouchClientY) > 6.0) {
                    lastUserUpIntentAt = nowMs();
                }
                lastTouchClientY = cy;
            }
        };
        followKeyDownListener = evt -> {
            KeyboardEvent ke = Js.uncheckedCast(evt);
            if (ke == null) return;
            Element target = evt.target instanceof Element ? (Element) evt.target : null;
            if (target != null) {
                String tag = target.tagName == null ? "" : target.tagName;
                boolean editable = "INPUT".equalsIgnoreCase(tag) || "TEXTAREA".equalsIgnoreCase(tag)
                        || "SELECT".equalsIgnoreCase(tag)
                        || Js.isTruthy(Js.asPropertyMap(target).get("isContentEditable"));
                if (editable) return;
            }
            String key = ke.key == null ? "" : ke.key;
            boolean isUpKey = "ArrowUp".equals(key) || "PageUp".equals(key) || "Home".equals(key)
                    || ((" ".equals(key) || "Spacebar".equals(key)) && ke.shiftKey);
            boolean isDownKey = "ArrowDown".equals(key) || "PageDown".equals(key) || "End".equals(key)
                    || ((" ".equals(key) || "Spacebar".equals(key)) && !ke.shiftKey);
            if (isUpKey) {
                programmaticScrollActive = false;
                lastUserUpIntentAt = nowMs();
                if (followLive) {
                    HTMLElement activeLive = findActiveLiveElement();
                    if (activeLive != null) {
                        DOMRect liveRect = activeLive.getBoundingClientRect();
                        if (DomGlobal.window.scrollY > 0 || (liveRect != null && liveRect.top < 0)) {
                            followLive = false;
                            followManuallyDisabled = false;
                            syncFollowButton();
                        }
                    }
                }
            } else if (isDownKey) {
                programmaticScrollActive = false;
                lastUserUpIntentAt = 0;
            }
        };

        DomGlobal.window.addEventListener("scroll", followScrollListener, passiveCapture);
        DomGlobal.window.addEventListener("wheel", followWheelListener, passiveCapture);
        DomGlobal.window.addEventListener("touchstart", followTouchStartListener, passiveCapture);
        DomGlobal.window.addEventListener("touchmove", followTouchMoveListener, passiveCapture);
        DomGlobal.window.addEventListener("keydown", followKeyDownListener, true);
        Cases.currentGateway.onPageCleanup(this::unbindFollowListeners);
    }

    private void unbindFollowListeners() {
        if (followScrollListener != null) {
            DomGlobal.window.removeEventListener("scroll", followScrollListener, true);
            followScrollListener = null;
        }
        if (followWheelListener != null) {
            DomGlobal.window.removeEventListener("wheel", followWheelListener, true);
            followWheelListener = null;
        }
        if (followTouchStartListener != null) {
            DomGlobal.window.removeEventListener("touchstart", followTouchStartListener, true);
            followTouchStartListener = null;
        }
        if (followTouchMoveListener != null) {
            DomGlobal.window.removeEventListener("touchmove", followTouchMoveListener, true);
            followTouchMoveListener = null;
        }
        if (followKeyDownListener != null) {
            DomGlobal.window.removeEventListener("keydown", followKeyDownListener, true);
            followKeyDownListener = null;
        }
        programmaticScrollActive = false;
    }

    private void handleFollowScroll(Event evt) {
        if (programmaticScrollActive) return;
        if (outputList == null || !outputList.isConnected) {
            unbindFollowListeners();
            return;
        }
        if (evt != null && evt.target != null && evt.target != DomGlobal.window && evt.target != DomGlobal.document) {
            if (evt.target instanceof Node) {
                Node targetNode = (Node) evt.target;
                if (!targetNode.contains(outputList) && !outputList.contains(targetNode)) {
                    return;
                }
            }
        }
        HTMLElement liveEl = findActiveLiveElement();
        if (liveEl == null) return;
        DOMRect rect = liveEl.getBoundingClientRect();
        double viewportBottom = DomGlobal.window.innerHeight;
        double distanceBelowViewport = rect.bottom - viewportBottom;
        boolean recentUpIntent = (nowMs() - lastUserUpIntentAt) <= FOLLOW_USER_UP_INTENT_WINDOW_MS;

        if (followLive) {
            double pauseThreshold = recentUpIntent ? FOLLOW_USER_UP_PAUSE_THRESHOLD_PX : FOLLOW_PAUSE_THRESHOLD_PX;
            boolean scrolledUpPastLiveBottom = distanceBelowViewport > pauseThreshold;
            boolean scrolledDownPastLive = rect.bottom < FOLLOW_TOP_VISIBLE_MARGIN_PX;
            if (scrolledUpPastLiveBottom || scrolledDownPastLive) {
                followLive = false;
                followManuallyDisabled = false;
                syncFollowButton();
            }
        } else if (!followManuallyDisabled) {
            boolean liveBottomInView = !recentUpIntent
                    && distanceBelowViewport <= FOLLOW_RESUME_THRESHOLD_PX
                    && rect.bottom >= FOLLOW_TOP_VISIBLE_MARGIN_PX;
            if (liveBottomInView) {
                followLive = true;
                syncFollowButton();
            }
        }
    }

    void renderLiveOutput(JSONObject ar, String reqSum, String reqFull) {
        HTMLElement item = add(root(), "div", "");
        item.className = "agent-output-item";
        item.setAttribute("data-case-run", str(ar, "run_id"));
        item.setAttribute("data-live-run", "true");
        HTMLElement meta = add(item, "div", "");
        meta.className = "agent-output-meta";
        String who = seatDisplayName(host.payloadForSessionTitles, str(ar, "seat_id")) + " / " + runDelegate(ar);
        if (!str(ar, "task_id").isEmpty()) who += " [" + str(ar, "task_id") + "]";
        add(meta, "strong", who);
        String arSess = str(ar, "session_id");
        if (!arSess.isEmpty()) {
            host.appendSessionBadge(meta, str(ar, "seat_id"), arSess, "");
        }
        if (bool(ar, "compacting")) {
            HTMLElement badge = add(meta, "small", "↯ " + Labels.t("cases.compacting", "컨텍스트 압축 중"));
            badge.setAttribute("data-tone", "warn");
            String note = str(ar, "compaction_note");
            if (!note.isEmpty()) badge.title = note;
        } else {
            add(meta, "small", bool(ar, "waiting_for_peers") ? Labels.t("cases.peerWait", "동료 응답 대기") : Labels.t("cases.s159", "실시간 출력 중")).setAttribute("data-tone", "active");
        }
        HTMLElement updatedTimeEl = add(meta, "time", "");
        updatedTimeEl.className = "case-live-updated-at";
        updatedTimeEl.setAttribute("data-live-updated-at", "");
        updatedTimeEl.setAttribute("hidden", "");
        if ((Cases.currentGateway.canOperate() || Cases.currentGateway.canManage()) && !str(ar, "run_id").isEmpty() && !"pipeline".equals(str(ar, "mode"))) {
            String runId = str(ar, "run_id");
            String caseId = str(ar, "case_id");
            String seatId = str(ar, "seat_id");
            String startedAt = str(ar, "started_at");
            String phaseText = bool(ar, "compacting")
                    ? Labels.t("cases.compacting", "컨텍스트 압축 중")
                    : (str(ar, "task_id").isEmpty() ? Labels.t("cases.s159", "실시간 출력 중") : str(ar, "task_id"));
            HTMLElement stopBtn = add(meta, "button", Labels.t("cases.stopRun", "중단"));
            stopBtn.setAttribute("type", "button");
            stopBtn.className = "case-live-stop-btn";
            final String actorLabel = who;
            stopBtn.addEventListener("click", evt -> Cases.currentGateway.requestStopRun(runId, caseId, seatId, actorLabel, phaseText, startedAt));
        }

        renderRequestBlock(item, reqSum, reqFull);
        renderCurrentTaskBlock(item, str(ar, "task_id"), str(ar, "mode"));
        add(item, "span", Labels.t("cases.s165", "최근 출력") + ":").className = "agent-io-kicker agent-response-label";
        add(item, "div", "").className = "agent-live-activity";
        add(item, "div", "").className = "agent-output-tail";
        HTMLDetailsElement exp = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        exp.className = "agent-output-expand agent-response-expand";
        add(exp, "summary", Labels.t("cases.s163", "최근 출력 전문 펼치기"));
        add(exp, "div", "").className = "agent-output-full";
        item.appendChild(exp);
        bindOutputExpandToggle(item, exp);
    }

    static String formatIsoUpdateStamp(String iso) {
        String s = iso == null ? "" : iso.trim();
        if (s.length() >= 19 && s.charAt(10) == 'T') {
            String base = s.substring(0, 10) + " " + s.substring(11, 19);
            return s.endsWith("Z") ? (base + " UTC") : base;
        }
        return s;
    }

    void updateLiveOutput(HTMLElement item, String text, String startedAtIso, String updatedAtIso) {
        String clean = text == null ? "" : text.trim();
        HTMLElement updatedEl = (HTMLElement) item.querySelector(".case-live-updated-at");
        if (updatedEl != null) {
            String rawIso = updatedAtIso == null ? "" : updatedAtIso.trim();
            if (!rawIso.isEmpty()) {
                updatedEl.setAttribute("datetime", rawIso);
                updatedEl.setAttribute("data-live-updated-at", rawIso);
                updatedEl.textContent = Labels.t("cases.liveUpdatedAt", "갱신") + " " + formatIsoUpdateStamp(rawIso);
                updatedEl.removeAttribute("hidden");
            } else {
                updatedEl.textContent = "";
                updatedEl.setAttribute("hidden", "");
            }
        }
        HTMLElement liveEl = (HTMLElement) item.querySelector(":scope > .agent-live-activity");
        HTMLElement tailEl = (HTMLElement) item.querySelector(":scope > .agent-output-tail");
        HTMLDetailsElement exp = (HTMLDetailsElement) item.querySelector(":scope > details.agent-response-expand");
        HTMLElement fullEl = exp == null ? null : (HTMLElement) exp.querySelector(":scope > .agent-output-full");
        if (liveEl != null) {
            String prev = liveEl.getAttribute("data-live-raw");
            if (prev == null || !prev.equals(clean)) {
                liveEl.setAttribute("data-live-raw", clean);
                Cases.currentGateway.renderLiveActivity(liveEl, clean, true, startedAtIso == null ? "" : startedAtIso);
                if (followLive && item.isConnected) {
                    scrollLiveToBottom(liveEl);
                }
            }
            CaseDetailPanel.setElementVisible(liveEl, true);
            CaseDetailPanel.setElementVisible(tailEl, false);
            CaseDetailPanel.setElementVisible((HTMLElement) item.querySelector(":scope > .agent-response-label"), !clean.isEmpty());
            CaseDetailPanel.setElementVisible(exp, false);
            return;
        }
        String tail = markdownTail(clean, 4);
        boolean expandedTextAvailable = isExpandedOutputNeeded(clean, tail);
        if (!expandedTextAvailable && exp != null && exp.open) {
            exp.open = false;
        }
        renderMarkdownIfChanged(tailEl, tail);
        renderMarkdownIfChanged(fullEl, expandedTextAvailable ? clean : "");
        CaseDetailPanel.setElementVisible((HTMLElement) item.querySelector(":scope > .agent-response-label"), !clean.isEmpty());
        CaseDetailPanel.setElementVisible(exp, expandedTextAvailable);
        syncOutputExpandState(item, exp);
    }

    void renderOutputHistory(JSONObject ro, String text, String reqSum, String reqFull) {
        renderOutputHistory(ro, text, reqSum, reqFull, false);
    }

    void renderOutputHistory(JSONObject ro, String text, String reqSum, String reqFull, boolean autoExpandLatest) {
        HTMLElement item = add(root(), "div", "");
        item.className = "agent-output-item";
        String status = str(ro, "status");
        String mode = str(ro, "mode");
        boolean isAutoPR = "auto_pr".equals(mode) || ("nerv".equals(str(ro, "delegate")) && str(ro, "run_id").contains("-pr-"));
        boolean isAssessment = "assessment".equals(mode);
        item.setAttribute("data-case-run", str(ro, "run_id"));
        item.setAttribute("data-output-status", status);
        item.setAttribute("data-output-kind", isAutoPR ? "auto_pr" : (isAssessment ? "assessment" : "agent"));

        HTMLElement meta = add(item, "div", "");
        meta.className = "agent-output-meta";
        String who;
        if (isAutoPR) {
            who = Labels.t("cases.autoPrActor", "NERV 자동 PR");
        } else if (isAssessment) {
            who = Labels.t("cases.assessmentActor", "판정 심사 (Judge)");
        } else {
            who = seatDisplayName(host.payloadForSessionTitles, str(ro, "seat_id")) + " / " + runDelegate(ro);
            if (!str(ro, "task_id").isEmpty()) who += " [" + str(ro, "task_id") + "]";
        }
        add(meta, "strong", who);
        String roSess = str(ro, "session_id");
        if (!isAutoPR && !roSess.isEmpty()) {
            host.appendSessionBadge(meta, str(ro, "seat_id"), roSess, "");
        }

        String badgeText;
        String badgeTone;
        if (isAutoPR) {
            badgeText = Labels.t("cases.autoPrBadge", "PR 자동 생성");
            badgeTone = "done";
        } else if (isAssessment) {
            badgeText = "incomplete".equals(status)
                    ? Labels.t("cases.reviewIncomplete", "보완 필요")
                    : Labels.t("cases.assessmentBadge", "완료 검토");
            badgeTone = "incomplete".equals(status) ? "warn" : "neutral";
        } else {
            badgeText = "interrupted".equals(status) ? Labels.t("cases.s161", "실행 중단됨")
                    : ("failed".equals(status) ? Labels.t("cases.s162", "실행 실패") : Labels.t("cases.s160", "실행 완료"));
            badgeTone = "interrupted".equals(status) ? "warn" : ("failed".equals(status) ? "error" : "done");
            if ("incomplete".equals(status)) { badgeText = Labels.t("cases.reviewIncomplete", "보완 필요"); badgeTone = "warn"; }
        }
        add(meta, "small", badgeText).setAttribute("data-tone", badgeTone);
        double durSec = num(ro, "duration_sec");
        if (durSec <= 0) durSec = num(ro, "duration_ms") / 1000.0;
        if (durSec > 0) {
            String durStr = durSec >= 60 ? (Math.round(durSec / 60.0) + "m") : (Math.round(durSec) + "s");
            add(meta, "span", durStr).className = "agent-output-duration";
        }
        String summaryHeadline = str(ro, "headline").trim();
        if (!summaryHeadline.isEmpty()) {
            add(meta, "span", summaryHeadline).className = "agent-output-summary-line";
        }

        if (!isAutoPR && !isAssessment) {
            renderRequestBlock(item, reqSum, reqFull);
            renderCurrentTaskBlock(item, str(ro, "task_id"), mode);
        }
        String clean = text == null ? "" : text.trim();
        if (!clean.isEmpty()) {
            if (!isAutoPR && !isAssessment) {
                add(item, "span", Labels.t("cases.s165", "최근 출력") + ":").className = "agent-io-kicker agent-response-label";
            }
            String tail = markdownTail(clean, 3);
            HTMLElement tailEl = add(item, "div", "");
            tailEl.className = "agent-output-tail";
            renderMarkdownIfChanged(tailEl, tail);
            if (isExpandedOutputNeeded(clean, tail)) {
                HTMLDetailsElement exp = (HTMLDetailsElement) DomGlobal.document.createElement("details");
                exp.className = "agent-output-expand agent-response-expand";
                if (autoExpandLatest) exp.open = true;
                add(exp, "summary", Labels.t("cases.s163", "최근 출력 전문 펼치기"));
                HTMLElement fullEl = add(exp, "div", "");
                fullEl.className = "agent-output-full";
                renderMarkdownIfChanged(fullEl, clean);
                item.appendChild(exp);
                bindOutputExpandToggle(item, exp);
            }
        }
    }

    static void bindOutputExpandToggle(HTMLElement item, HTMLDetailsElement exp) {
        if (item == null || exp == null) return;
        exp.addEventListener("toggle", evt -> syncOutputExpandState(item, exp));
        syncOutputExpandState(item, exp);
    }

    static void syncOutputExpandState(HTMLElement item, HTMLDetailsElement exp) {
        if (item == null) return;
        HTMLElement tailEl = (HTMLElement) item.querySelector(":scope > .agent-output-tail");
        String rawTail = tailEl == null ? null : tailEl.getAttribute("data-md-raw");
        boolean hasText = rawTail != null && !rawTail.isEmpty();
        boolean canExpand = exp != null && !exp.hasAttribute("hidden");
        boolean isExpanded = canExpand && exp.open;
        if (exp != null) {
            HTMLElement summaryEl = (HTMLElement) exp.querySelector(":scope > summary");
            setTextIfChanged(summaryEl, isExpanded
                    ? Labels.t("cases.outputCollapse", "최근 출력 전문 접기")
                    : Labels.t("cases.s163", "최근 출력 전문 펼치기"));
        }
        CaseDetailPanel.setElementVisible(tailEl, hasText && !isExpanded);
    }

    static void renderMarkdownIfChanged(HTMLElement container, String markdown) {
        if (container == null) return;
        String next = markdown == null ? "" : markdown;
        String prev = container.getAttribute("data-md-raw");
        if (next.equals(prev) && (next.isEmpty() || container.firstElementChild != null)) return;
        container.setAttribute("data-md-raw", next);
        container.textContent = "";
        if (!next.isEmpty()) {
            renderMarkdown(container, next);
        }
    }

    static boolean isExpandedOutputNeeded(String fullText, String tailText) {
        if (fullText == null || fullText.isEmpty()) return false;
        String normFull = fullText.replace("\r\n", "\n").replace('\r', '\n').trim();
        String normTail = tailText == null ? "" : tailText.replace("\r\n", "\n").replace('\r', '\n').trim();
        if (normFull.isEmpty()) return false;
        return !normFull.equals(normTail) || normFull.length() > 320;
    }

    static String markdownTail(String text, int maxLines) {
        if (text == null) return "";
        String normalized = text.replace("\r\n", "\n").replace('\r', '\n').trim();
        if (normalized.isEmpty()) return "";
        String[] lines = normalized.split("\n", -1);
        int contentCount = 0;
        int startIdx = 0;
        for (int i = lines.length - 1; i >= 0; i--) {
            String trimmed = lines[i].trim();
            if (!trimmed.isEmpty() && !trimmed.startsWith("```")) {
                contentCount++;
                if (contentCount >= maxLines) {
                    startIdx = i;
                    break;
                }
            }
        }
        if (contentCount < maxLines) {
            return normalized;
        }
        boolean inFence = false;
        String fenceHeader = "";
        for (int i = 0; i < startIdx; i++) {
            String trimmed = lines[i].trim();
            if (trimmed.startsWith("```")) {
                if (!inFence) {
                    inFence = true;
                    fenceHeader = trimmed;
                } else {
                    inFence = false;
                    fenceHeader = "";
                }
            }
        }
        while (startIdx < lines.length && lines[startIdx].trim().isEmpty()) {
            startIdx++;
        }
        StringBuilder sb = new StringBuilder();
        if (inFence) {
            if (startIdx < lines.length && lines[startIdx].trim().startsWith("```")) {
                startIdx++;
                while (startIdx < lines.length && lines[startIdx].trim().isEmpty()) {
                    startIdx++;
                }
            } else {
                sb.append(fenceHeader);
            }
        } else if (startIdx > 0 && startIdx < lines.length && lines[startIdx].trim().indexOf('|') >= 0) {
            int tableTop = startIdx;
            while (tableTop > 0) {
                String above = lines[tableTop - 1].trim();
                if (above.isEmpty() || above.indexOf('|') < 0 || above.startsWith("```")) break;
                tableTop--;
            }
            if (tableTop + 1 < lines.length && startIdx > tableTop + 1 && isMarkdownTableSeparator(lines[tableTop + 1].trim())) {
                sb.append(lines[tableTop]).append('\n').append(lines[tableTop + 1]);
            }
        }
        for (int i = startIdx; i < lines.length; i++) {
            if (sb.length() > 0) sb.append('\n');
            sb.append(lines[i]);
        }
        return sb.toString().trim();
    }

    static boolean isMarkdownTableSeparator(String sep) {
        if (sep.isEmpty() || sep.indexOf('|') < 0 || sep.indexOf('-') < 0) return false;
        String s = sep;
        if (s.startsWith("|")) s = s.substring(1);
        if (s.endsWith("|")) s = s.substring(0, s.length() - 1);
        String[] cells = s.split("\\|", -1);
        if (cells.length == 0) return false;
        for (String raw : cells) {
            String c = raw.trim();
            if (c.isEmpty()) return false;
            int st = c.startsWith(":") ? 1 : 0;
            int en = c.endsWith(":") ? c.length() - 1 : c.length();
            if (en <= st) return false;
            for (int k = st; k < en; k++) {
                if (c.charAt(k) != '-') return false;
            }
        }
        return true;
    }

    void renderReadOnlyOutputHistory(HTMLElement cardEl, List<JSONValue> recentOutputs) {
        if (recentOutputs.isEmpty()) return;
        HTMLDetailsElement box = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        box.className = "inquiry-box";
        HTMLElement sum = add(box, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.FILE_LINES);
        add(sum, "span", Labels.t("cases.s166", "에이전트 수신 요청 및 수행 출력 이력"));
        detail.feedParent = add(box, "div", "");
        cardEl.appendChild(box);
    }

    static int lineCount(String text) {
        if (text == null || text.isEmpty()) return 0;
        int n = 1;
        for (int i = 0; i < text.length(); i++) {
            if (text.charAt(i) == '\n') n++;
        }
        return n;
    }

    static String lastLines(String text, int maxLines) {
        if (text == null) return "";
        String trimmed = text.trim();
        if (trimmed.isEmpty()) return "";
        String[] parts = trimmed.split("\\r?\\n");
        List<String> nonEmpty = new ArrayList<>();
        for (String p : parts) {
            if (!p.trim().isEmpty()) nonEmpty.add(p);
        }
        if (nonEmpty.isEmpty()) return trimmed;
        int start = Math.max(0, nonEmpty.size() - maxLines);
        StringBuilder sb = new StringBuilder();
        for (int i = start; i < nonEmpty.size(); i++) {
            if (sb.length() > 0) sb.append('\n');
            sb.append(nonEmpty.get(i));
        }
        return sb.toString();
    }

}
