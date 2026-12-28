package dev.sayaya.nerv.agents;

import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.core.JsDate;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.List;

import static dev.sayaya.nerv.components.View.*;

/**
 * Renders provider quota summary on runtime cards, per-window breakdown in diagnostics,
 * and single-runtime quota refresh controls following API Contract v1 (#1024/#1025).
 */
final class AgentQuotaView {

    static final class RefreshError {
        final int httpStatus;
        final double retryUntilMs;

        RefreshError(int httpStatus, double retryUntilMs) {
            this.httpStatus = httpStatus;
            this.retryUntilMs = retryUntilMs;
        }

        @Override
        public String toString() {
            return httpStatus + ":" + (long) retryUntilMs;
        }
    }

    static final class WindowEntry {
        final String id;
        final double durationSeconds;
        final Double remainingPct;
        final Double used;
        final Double limit;
        final String unit;
        final String resetAt;
        final double resetMs;

        WindowEntry(String id, double durationSeconds, Double remainingPct, Double used, Double limit, String unit, String resetAt, double resetMs) {
            this.id = id;
            this.durationSeconds = durationSeconds;
            this.remainingPct = remainingPct;
            this.used = used;
            this.limit = limit;
            this.unit = unit;
            this.resetAt = resetAt;
            this.resetMs = resetMs;
        }
    }

    private AgentQuotaView() {}

    static void renderSummary(
            HTMLElement card,
            String delegateName,
            String runtimeId,
            JSONObject providerQuota,
            boolean refreshing,
            RefreshError refreshError,
            Runnable onRefresh
    ) {
        if (providerQuota == null) return;

        double nowMs = JsDate.now();
        String status = str(providerQuota, "status");
        if (status.isEmpty()) status = "unknown";
        boolean stale = bool(providerQuota, "stale");
        boolean canRefresh = !runtimeId.isEmpty() && bool(providerQuota, "can_refresh");
        String observedAt = str(providerQuota, "observed_at");
        String retryAt = str(providerQuota, "retry_at");
        double retryAtMs = parseIsoMillis(retryAt);
        List<WindowEntry> windows = parseWindows(providerQuota);

        int bottleneckIdx = findBottleneckIndex(windows);
        int earliestResetIdx = findEarliestResetIndex(windows, nowMs);
        WindowEntry bottleneck = bottleneckIdx >= 0 ? windows.get(bottleneckIdx) : null;
        boolean exhausted = bottleneck != null && bottleneck.remainingPct != null && bottleneck.remainingPct <= 0.0;

        HTMLElement box = add(card, "section", "");
        box.className = "agent-quota-summary";
        box.setAttribute("data-quota-status", status);
        if (!runtimeId.isEmpty()) box.setAttribute("data-runtime-id", runtimeId);
        if (stale) box.setAttribute("data-quota-stale", "true");
        box.setAttribute("aria-label", Labels.t("agents.quotaSectionAria", "{0} 공급자 쿼터 요약", delegateName));

        // Top row: status badge + stale badge + refresh button
        HTMLElement head = add(box, "div", "");
        head.className = "agent-quota-head";

        HTMLElement badges = add(head, "div", "");
        badges.className = "agent-quota-badges";

        String statusTone = statusTone(status, bottleneck, exhausted);
        String statusText = statusLabel(status, bottleneck, exhausted);
        HTMLElement statusBadge = add(badges, "span", "");
        statusBadge.className = "agent-quota-badge";
        statusBadge.setAttribute("data-tone", statusTone);
        statusBadge.setAttribute("data-quota-badge", status);
        Icons.inline(statusBadge, statusIcon(status, exhausted));
        add(statusBadge, "span", statusText);

        if (stale) {
            HTMLElement staleBadge = add(badges, "span", Labels.t("agents.quotaStale", "오래된 값"));
            staleBadge.className = "agent-quota-badge is-stale";
            staleBadge.setAttribute("data-tone", "warn");
            staleBadge.setAttribute("data-quota-stale-badge", "true");
        }

        if (canRefresh && onRefresh != null) {
            double effectiveRetryMs = Math.max(retryAtMs, refreshError != null ? refreshError.retryUntilMs : 0);
            boolean retryBlocked = effectiveRetryMs > nowMs;
            HTMLElement btn = add(head, "button", "");
            btn.setAttribute("type", "button");
            btn.className = "agent-quota-refresh-btn";
            btn.setAttribute("data-quota-refresh", runtimeId);
            btn.setAttribute("aria-label", Labels.t("agents.quotaRefreshAria", "{0} 쿼터 새로고침", delegateName));
            if (refreshing) {
                btn.setAttribute("disabled", "");
                btn.setAttribute("aria-busy", "true");
                btn.classList.add("is-loading");
            } else if (retryBlocked) {
                btn.setAttribute("disabled", "");
                btn.setAttribute("data-retry-blocked", "true");
            }
            Icons.inline(btn, Icons.ARROWS_ROTATE);
            add(btn, "span", refreshing
                    ? Labels.t("agents.quotaRefreshing", "조회 중…")
                    : Labels.t("agents.quotaRefresh", "새로고침"));
            btn.addEventListener("click", evt -> {
                evt.stopPropagation();
                if (!refreshing && !retryBlocked) {
                    onRefresh.run();
                }
            });
        }

        // Primary / bottleneck window summary
        if (bottleneck != null) {
            double pct = clampPct(bottleneck.remainingPct);
            String winName = formatWindowLabel(bottleneck);
            HTMLElement primary = add(box, "div", "");
            primary.className = "agent-quota-primary";

            HTMLElement primaryTop = add(primary, "div", "");
            primaryTop.className = "agent-quota-primary-row";

            HTMLElement labelWrap = add(primaryTop, "span", "");
            labelWrap.className = "agent-quota-primary-label";
            add(labelWrap, "strong", winName);
            if (windows.size() > 1) {
                HTMLElement tag = add(labelWrap, "span", exhausted
                        ? Labels.t("agents.quotaExhaustedTag", "소진됨")
                        : Labels.t("agents.quotaBottleneckTag", "먼저 소진 예정"));
                tag.className = "agent-quota-bottleneck-tag";
                tag.setAttribute("data-tone", exhausted ? "error" : "warn");
            }

            HTMLElement pctEl = add(primaryTop, "span", formatPct(pct));
            pctEl.className = "agent-quota-pct";
            pctEl.setAttribute("data-tone", pctTone(pct));
            pctEl.setAttribute("data-quota-pct", formatPct(pct));

            HTMLElement bar = add(primary, "div", "");
            bar.className = "agent-quota-bar";
            bar.setAttribute("role", "progressbar");
            bar.setAttribute("aria-valuemin", "0");
            bar.setAttribute("aria-valuemax", "100");
            bar.setAttribute("aria-valuenow", formatPctNumber(pct));
            bar.setAttribute("aria-label", Labels.t("agents.quotaBarAria", "{0} 잔여율 {1}", winName, formatPct(pct)));
            HTMLElement fill = add(bar, "span", "");
            fill.className = "agent-quota-bar-fill";
            fill.setAttribute("data-tone", pctTone(pct));
            fill.style.setProperty("width", formatPctNumber(pct) + "%");

            if (!bottleneck.resetAt.isEmpty()) {
                HTMLElement resetLine = add(primary, "div", "");
                resetLine.className = "agent-quota-reset";
                Icons.inline(resetLine, Icons.CLOCK);
                add(resetLine, "span", formatResetSummary(bottleneck.resetAt, bottleneck.resetMs, nowMs));
            }
        } else if (!windows.isEmpty()) {
            // Windows reported, but all remaining_pct are null (unreported)
            HTMLElement note = add(box, "p", Labels.t("agents.quotaWindowsUnreported", "시간창은 존재하지만 잔여율이 아직 보고되지 않았습니다."));
            note.className = "agent-quota-note";
        }

        // Secondary/multi-window compact breakdown so operators see every window at a glance
        if (windows.size() > 1) {
            HTMLElement list = add(box, "ul", "");
            list.className = "agent-quota-window-list";
            list.setAttribute("aria-label", Labels.t("agents.quotaWindowsListAria", "시간창별 잔여 쿼터"));
            for (int i = 0; i < windows.size(); i++) {
                WindowEntry w = windows.get(i);
                HTMLElement li = add(list, "li", "");
                li.className = "agent-quota-window-item";
                if (i == bottleneckIdx) li.setAttribute("data-bottleneck", "true");
                li.setAttribute("data-window-id", w.id);

                add(li, "span", formatWindowLabel(w)).className = "agent-quota-win-name";
                if (w.remainingPct != null) {
                    double wpct = clampPct(w.remainingPct);
                    HTMLElement wpEl = add(li, "span", formatPct(wpct));
                    wpEl.className = "agent-quota-win-pct";
                    wpEl.setAttribute("data-tone", pctTone(wpct));
                } else {
                    HTMLElement wpEl = add(li, "span", Labels.t("agents.quotaUnknown", "미보고"));
                    wpEl.className = "agent-quota-win-pct";
                    wpEl.setAttribute("data-tone", "neutral");
                }
                if (!w.resetAt.isEmpty()) {
                    add(li, "span", formatCompactReset(w.resetAt, w.resetMs, nowMs)).className = "agent-quota-win-reset";
                }
            }
            if (earliestResetIdx >= 0 && earliestResetIdx != bottleneckIdx) {
                WindowEntry soonest = windows.get(earliestResetIdx);
                HTMLElement soonNote = add(box, "p", Labels.t(
                        "agents.quotaEarliestReset",
                        "가장 빠른 초기화 ({0}): {1}",
                        formatWindowLabel(soonest),
                        formatResetSummary(soonest.resetAt, soonest.resetMs, nowMs)
                ));
                soonNote.className = "agent-quota-earliest";
            }
        }

        // Status / error / retry guidance (live region for screen readers)
        HTMLElement feedback = buildFeedbackElement(status, stale, observedAt, retryAt, retryAtMs, refreshError, nowMs);
        if (feedback != null) {
            box.appendChild(feedback);
        }
    }

    static void renderProviderDetails(HTMLElement metaBody, JSONObject providerQuota) {
        if (providerQuota == null) return;
        double nowMs = JsDate.now();
        String status = str(providerQuota, "status");
        if (status.isEmpty()) status = "unknown";
        String source = str(providerQuota, "source");
        String observedAt = str(providerQuota, "observed_at");
        boolean stale = bool(providerQuota, "stale");
        String retryAt = str(providerQuota, "retry_at");
        List<WindowEntry> windows = parseWindows(providerQuota);
        int bottleneckIdx = findBottleneckIndex(windows);
        WindowEntry bottleneck = bottleneckIdx >= 0 ? windows.get(bottleneckIdx) : null;
        boolean exhausted = bottleneck != null && bottleneck.remainingPct != null && bottleneck.remainingPct <= 0.0;

        HTMLElement section = add(metaBody, "div", "");
        section.className = "agent-quota-detail-section";
        section.setAttribute("data-quota-detail-kind", "provider");
        add(section, "h4", Labels.t("agents.providerQuotaHeading", "공급자 쿼터")).className = "agent-quota-detail-heading";

        field(section, Labels.t("agents.quotaStatusLabel", "조회 상태"), statusLabel(status, bottleneck, exhausted)
                + (stale ? " · " + Labels.t("agents.quotaStale", "오래된 값") : ""));
        if (!source.isEmpty()) {
            field(section, Labels.t("agents.quotaSourceLabel", "공급자 출처"), source);
        }
        field(section, Labels.t("agents.quotaObservedAt", "마지막 조회 시각"),
                observedAt.isEmpty() ? Labels.t("agents.quotaStatusUnknown", "미관측") : formatLocalDateTime(observedAt));
        if (!retryAt.isEmpty()) {
            double retryMs = parseIsoMillis(retryAt);
            String retryText = retryMs > nowMs
                    ? formatLocalDateTime(retryAt) + " (" + formatRelativeDuration(retryMs - nowMs) + ")"
                    : formatLocalDateTime(retryAt);
            field(section, Labels.t("agents.quotaRetryAt", "다음 조회 가능 시각"), retryText);
        }

        if (!windows.isEmpty()) {
            HTMLElement winWrap = add(section, "div", "");
            winWrap.className = "agent-quota-detail-windows";
            for (int i = 0; i < windows.size(); i++) {
                WindowEntry w = windows.get(i);
                HTMLElement row = add(winWrap, "div", "");
                row.className = "agent-quota-detail-win";
                if (i == bottleneckIdx) row.setAttribute("data-bottleneck", "true");

                String wTitle = formatWindowLabel(w);
                if (!w.id.isEmpty() && !wTitle.equals(w.id)) {
                    wTitle = wTitle + " (" + w.id + ")";
                }
                add(row, "div", wTitle).className = "agent-quota-detail-win-title";

                String remText = w.remainingPct == null
                        ? Labels.t("agents.quotaUnknown", "미보고")
                        : formatPct(clampPct(w.remainingPct)) + (w.remainingPct <= 0.0 ? " (" + Labels.t("agents.quotaExhaustedTag", "소진됨") + ")" : "");
                field(row, Labels.t("agents.quotaRemainingLabel", "잔여율"), remText);

                String usageText = formatUsage(w.used, w.limit, w.unit);
                if (!usageText.isEmpty()) {
                    field(row, Labels.t("agents.quotaUsageLabel", "사용량 / 한도"), usageText);
                }
                if (!w.resetAt.isEmpty()) {
                    field(row, Labels.t("agents.quotaResetDetailLabel", "초기화 시각"),
                            formatResetDetail(w.resetAt, w.resetMs, nowMs));
                }
            }
        }
    }

    private static HTMLElement buildFeedbackElement(
            String status,
            boolean stale,
            String observedAt,
            String retryAt,
            double retryAtMs,
            RefreshError refreshError,
            double nowMs
    ) {
        List<String> parts = new ArrayList<>();
        String tone = "neutral";

        if (refreshError != null) {
            tone = refreshError.httpStatus == 429 ? "warn" : "error";
            parts.add(formatHttpError(refreshError, nowMs));
        } else if ("auth_expired".equals(status)) {
            tone = "error";
            parts.add(Labels.t("agents.quotaHintAuthExpired", "공급자 인증이 만료되었습니다. NERV 세션은 유지되며, 공급자 자격 증명을 갱신한 뒤 다시 조회하세요."));
        } else if ("rate_limited".equals(status)) {
            tone = "warn";
            if (retryAtMs > nowMs) {
                parts.add(Labels.t("agents.quotaHintRateLimitedAt", "공급자 조회 제한 중입니다. {0} ({1} 후)부터 재시도할 수 있습니다.",
                        formatLocalTimeShort(retryAt), formatRelativeDuration(retryAtMs - nowMs)));
            } else {
                parts.add(Labels.t("agents.quotaHintRateLimited", "공급자 조회 제한이 발생했습니다. 잠시 후 다시 시도하세요."));
            }
        } else if ("error".equals(status)) {
            tone = "error";
            parts.add(Labels.t("agents.quotaHintError", "쿼터 조회 중 일시 오류가 발생했습니다. 잠시 후 다시 시도할 수 있습니다."));
        } else if ("unsupported".equals(status)) {
            parts.add(Labels.t("agents.quotaHintUnsupported", "이 런타임 공급자는 잔여 쿼터 조회를 지원하지 않습니다."));
        } else if ("unknown".equals(status)) {
            parts.add(Labels.t("agents.quotaHintUnknown", "아직 관측된 공급자 쿼터가 없습니다."));
        }

        if (stale && !observedAt.isEmpty()) {
            parts.add(Labels.t("agents.quotaStaleObserved", "이전 관측 시각: {0}", formatLocalDateTime(observedAt)));
        }

        if (parts.isEmpty()) return null;
        HTMLElement p = (HTMLElement) elemental2.dom.DomGlobal.document.createElement("p");
        p.className = "agent-quota-feedback";
        p.setAttribute("data-tone", tone);
        p.setAttribute("role", "status");
        p.setAttribute("aria-live", "polite");
        p.textContent = String.join(" ", parts);
        return p;
    }

    private static String formatHttpError(RefreshError err, double nowMs) {
        switch (err.httpStatus) {
            case 400:
                return Labels.t("agents.quotaErr400", "잘못된 요청으로 새로고침에 실패했습니다.");
            case 401:
                return Labels.t("agents.quotaErr401", "NERV 세션이 만료되었습니다. 다시 로그인한 뒤 시도하세요.");
            case 403:
                return Labels.t("agents.quotaErr403", "이 런타임 쿼터를 새로고침할 권한이 없습니다.");
            case 404:
                return Labels.t("agents.quotaErr404", "현재 구역·워크스페이스에서 대상 런타임을 찾을 수 없습니다.");
            case 429:
                if (err.retryUntilMs > nowMs) {
                    return Labels.t("agents.quotaErr429Wait", "요청이 너무 많습니다. {0} 후 다시 시도할 수 있습니다.",
                            formatRelativeDuration(err.retryUntilMs - nowMs));
                }
                return Labels.t("agents.quotaErr429", "요청이 너무 많습니다. 잠시 후 다시 시도하세요.");
            case 0:
                return Labels.t("agents.quotaErrNetwork", "네트워크 오류로 새로고침에 실패했습니다. 재시도할 수 있습니다.");
            default:
                return Labels.t("agents.quotaErr5xx", "서버 오류로 새로고침에 실패했습니다. 잠시 후 재시도할 수 있습니다.");
        }
    }

    private static List<WindowEntry> parseWindows(JSONObject pq) {
        List<WindowEntry> out = new ArrayList<>();
        for (JSONValue v : values(pq, "windows")) {
            JSONObject o = v == null ? null : v.isObject();
            if (o == null) continue;
            String id = str(o, "id");
            double dur = num(o, "duration_seconds");
            Double rem = nullableNum(o, "remaining_pct");
            Double used = nullableNum(o, "used");
            Double limit = nullableNum(o, "limit");
            String unit = str(o, "unit");
            String resetAt = str(o, "reset_at");
            double resetMs = parseIsoMillis(resetAt);
            out.add(new WindowEntry(id, dur, rem, used, limit, unit, resetAt, resetMs));
        }
        return out;
    }

    private static Double nullableNum(JSONObject o, String key) {
        if (o == null) return null;
        JSONValue v = o.get(key);
        if (v == null || v.isNull() != null || v.isNumber() == null) return null;
        return v.isNumber().doubleValue();
    }

    /**
     * Contract v1: Select the window with the lowest known remaining_pct; ties broken by response order.
     */
    private static int findBottleneckIndex(List<WindowEntry> windows) {
        int best = -1;
        double minPct = Double.POSITIVE_INFINITY;
        for (int i = 0; i < windows.size(); i++) {
            Double pct = windows.get(i).remainingPct;
            if (pct == null) continue;
            if (pct < minPct) {
                minPct = pct;
                best = i;
            }
        }
        return best;
    }

    private static int findEarliestResetIndex(List<WindowEntry> windows, double nowMs) {
        int best = -1;
        double minMs = Double.POSITIVE_INFINITY;
        for (int i = 0; i < windows.size(); i++) {
            double ms = windows.get(i).resetMs;
            if (ms <= 0) continue;
            if (ms > nowMs && ms < minMs) {
                minMs = ms;
                best = i;
            }
        }
        return best;
    }

    private static String statusTone(String status, WindowEntry bottleneck, boolean exhausted) {
        switch (status) {
            case "ok":
                if (bottleneck == null) return "neutral";
                if (exhausted) return "error";
                return pctTone(clampPct(bottleneck.remainingPct));
            case "rate_limited":
                return "warn";
            case "auth_expired":
            case "error":
                return "error";
            default:
                return "neutral";
        }
    }

    private static Icons.Icon statusIcon(String status, boolean exhausted) {
        switch (status) {
            case "ok":
                return exhausted ? Icons.BAN : Icons.CIRCLE_CHECK_SOLID;
            case "rate_limited":
                return Icons.CLOCK;
            case "auth_expired":
                return Icons.KEY;
            case "error":
                return Icons.TRIANGLE_EXCLAMATION_SOLID;
            default:
                return Icons.CLOCK;
        }
    }

    private static String statusLabel(String status, WindowEntry bottleneck, boolean exhausted) {
        switch (status) {
            case "ok":
                if (bottleneck == null) return Labels.t("agents.quotaUnknown", "미보고");
                if (exhausted) return Labels.t("agents.quotaStatusExhausted", "소진됨 (0%)");
                return Labels.t("agents.quotaStatusOk", "정상");
            case "unknown":
                return Labels.t("agents.quotaStatusUnknown", "미관측");
            case "unsupported":
                return Labels.t("agents.quotaStatusUnsupported", "미지원");
            case "auth_expired":
                return Labels.t("agents.quotaStatusAuthExpired", "인증 만료");
            case "rate_limited":
                return Labels.t("agents.quotaStatusRateLimited", "조회 제한");
            case "error":
                return Labels.t("agents.quotaStatusError", "조회 오류");
            default:
                return Labels.t("agents.quotaStatusUnknown", "미관측");
        }
    }

    private static String pctTone(double pct) {
        if (pct <= 0.0) return "error";
        if (pct <= 20.0) return "warn";
        return "active";
    }

    private static double clampPct(double v) {
        if (v < 0.0) return 0.0;
        if (v > 100.0) return 100.0;
        return v;
    }

    private static String formatPctNumber(double pct) {
        double rounded = Math.round(pct * 10.0) / 10.0;
        if (rounded == Math.floor(rounded)) {
            return String.valueOf((long) rounded);
        }
        return String.valueOf(rounded);
    }

    private static String formatPct(double pct) {
        return formatPctNumber(pct) + "%";
    }

    private static String formatWindowLabel(WindowEntry w) {
        if (w.durationSeconds > 0) {
            long sec = (long) Math.round(w.durationSeconds);
            if (sec == 604800) return Labels.t("agents.quotaWinWeekly", "주간 (7일)");
            if (sec >= 86400 && sec % 86400 == 0) {
                return Labels.t("agents.quotaWinDays", "{0}일", String.valueOf(sec / 86400));
            }
            if (sec >= 3600 && sec % 3600 == 0) {
                return Labels.t("agents.quotaWinHours", "{0}시간", String.valueOf(sec / 3600));
            }
            if (sec >= 60 && sec % 60 == 0) {
                return Labels.t("agents.quotaWinMinutes", "{0}분", String.valueOf(sec / 60));
            }
            return Labels.t("agents.quotaWinSeconds", "{0}초", String.valueOf(sec));
        }
        return w.id.isEmpty() ? Labels.t("agents.quotaWinDefault", "기본 한도") : w.id;
    }

    private static String formatUsage(Double used, Double limit, String unit) {
        if (used == null && limit == null) return "";
        String u = unit == null ? "" : unit.trim().toLowerCase();
        String usedStr = used == null ? "?" : formatAmount(used, u);
        String limitStr = limit == null ? "?" : formatAmount(limit, u);
        if ("usd".equals(u)) {
            return usedStr + " / " + limitStr;
        }
        String unitLabel = formatUnitLabel(u);
        return unitLabel.isEmpty() ? (usedStr + " / " + limitStr) : (usedStr + " / " + limitStr + " " + unitLabel);
    }

    private static String formatAmount(double val, String unit) {
        if ("usd".equals(unit)) {
            double r = Math.round(val * 100.0) / 100.0;
            return "$" + r;
        }
        if (val == Math.floor(val)) {
            return String.valueOf((long) val);
        }
        return String.valueOf(Math.round(val * 10.0) / 10.0);
    }

    private static String formatUnitLabel(String unit) {
        switch (unit) {
            case "tokens": return Labels.t("agents.quotaUnitTokens", "토큰");
            case "requests": return Labels.t("agents.quotaUnitRequests", "요청");
            case "credits": return Labels.t("agents.quotaUnitCredits", "크레딧");
            case "usd": return "USD";
            default: return unit;
        }
    }

    private static String formatResetSummary(String resetAt, double resetMs, double nowMs) {
        if (resetMs <= 0) {
            return Labels.t("agents.quotaResetAt", "초기화: {0}", resetAt);
        }
        if (resetMs <= nowMs) {
            return Labels.t("agents.quotaResetPassed", "초기화 예정 시각 경과 ({0}) · 새로고침 필요", formatLocalTimeShort(resetAt));
        }
        return Labels.t("agents.quotaResetIn", "초기화: {0} ({1} 후)",
                formatLocalTimeShort(resetAt), formatRelativeDuration(resetMs - nowMs));
    }

    private static String formatCompactReset(String resetAt, double resetMs, double nowMs) {
        if (resetMs <= 0) return resetAt;
        if (resetMs <= nowMs) {
            return Labels.t("agents.quotaResetPassedShort", "예정 경과");
        }
        return formatLocalTimeShort(resetAt);
    }

    private static String formatResetDetail(String resetAt, double resetMs, double nowMs) {
        String local = formatLocalDateTime(resetAt);
        if (resetMs <= 0) return local;
        if (resetMs <= nowMs) {
            return Labels.t("agents.quotaResetPassedDetail", "{0} (예정 시각 경과 · 새로고침 필요)", local);
        }
        return Labels.t("agents.quotaResetDetailIn", "{0} ({1} 남음)", local, formatRelativeDuration(resetMs - nowMs));
    }

    private static String formatRelativeDuration(double diffMs) {
        long totalMin = Math.max(1L, (long) Math.ceil(diffMs / 60000.0));
        long days = totalMin / (60L * 24L);
        long hours = (totalMin % (60L * 24L)) / 60L;
        long mins = totalMin % 60L;
        if (days > 0) {
            return hours > 0
                    ? Labels.t("agents.quotaDurDaysHours", "{0}일 {1}시간", String.valueOf(days), String.valueOf(hours))
                    : Labels.t("agents.quotaDurDays", "{0}일", String.valueOf(days));
        }
        if (hours > 0) {
            return mins > 0
                    ? Labels.t("agents.quotaDurHoursMins", "{0}시간 {1}분", String.valueOf(hours), String.valueOf(mins))
                    : Labels.t("agents.quotaDurHours", "{0}시간", String.valueOf(hours));
        }
        return Labels.t("agents.quotaDurMins", "{0}분", String.valueOf(mins));
    }

    private static String formatLocalDateTime(String iso) {
        double ms = parseIsoMillis(iso);
        if (ms <= 0) return iso;
        JsDate d = new JsDate(ms);
        return d.getFullYear() + "-" + pad2(d.getMonth() + 1) + "-" + pad2(d.getDate())
                + " " + pad2(d.getHours()) + ":" + pad2(d.getMinutes());
    }

    private static String formatLocalTimeShort(String iso) {
        double ms = parseIsoMillis(iso);
        if (ms <= 0) return iso;
        JsDate d = new JsDate(ms);
        JsDate now = new JsDate(JsDate.now());
        boolean sameDay = d.getFullYear() == now.getFullYear()
                && d.getMonth() == now.getMonth()
                && d.getDate() == now.getDate();
        if (sameDay) {
            return pad2(d.getHours()) + ":" + pad2(d.getMinutes());
        }
        return pad2(d.getMonth() + 1) + "-" + pad2(d.getDate()) + " " + pad2(d.getHours()) + ":" + pad2(d.getMinutes());
    }

    private static String pad2(int n) {
        return n < 10 ? ("0" + n) : String.valueOf(n);
    }
}
