package dev.sayaya.nerv.inbox.interfaces;

import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONString;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.Live;
import dev.sayaya.nerv.inbox.usecase.InboxSource;
import dev.sayaya.rx.Observable;
import elemental2.core.Function;
import elemental2.dom.DomGlobal;
import jsinterop.base.Js;
import jsinterop.base.JsPropertyMap;

import java.util.List;
import java.util.function.Consumer;

/**
 * Production GWT/JS bridge adapter implementing {@link InboxSource}.
 * Encapsulates all {@link Host} and {@link Live} interactions so {@code InboxStore}
 * remains 100% pure Java and JVM-testable.
 */
public final class HostInboxSource implements InboxSource {

    @Override
    public void resolveBatch(List<BatchCommand> commands, String mode, Consumer<BatchResult> onDone) {
        if (commands == null || commands.isEmpty()) {
            if (onDone != null) onDone.accept(new BatchResult(0, 0, ""));
            return;
        }
        Object consoleObj = Js.asPropertyMap(DomGlobal.window).get("NervConsole");
        if (consoleObj != null) {
            JsPropertyMap<Object> consoleMap = Js.asPropertyMap(consoleObj);
            Object batchFn = consoleMap.get("resolveBatch");
            if (batchFn instanceof Function) {
                JSONArray arr = new JSONArray();
                for (int i = 0; i < commands.size(); i++) {
                    BatchCommand c = commands.get(i);
                    JSONObject item = new JSONObject();
                    item.put("case_id", new JSONString(c.caseId));
                    item.put("decision_id", new JSONString(c.decisionId));
                    item.put("option", new JSONString(c.option));
                    item.put("kind", new JSONString(c.kind));
                    item.put("risk_tier", new JSONString(c.riskTier));
                    item.put("snapshot_token", new JSONString(c.snapshotToken));
                    arr.set(i, item);
                }
                ((Function) batchFn).call(consoleObj, arr.toString(), mode == null ? "approve" : mode);
                if (onDone != null) onDone.accept(new BatchResult(commands.size(), 0, ""));
                return;
            }
        }
        // Fallback when shell-ui resolveBatch is unavailable: resolve items sequentially via Host.resolve.
        for (BatchCommand c : commands) {
            Host.resolve(c.caseId, c.decisionId, c.option, c.snapshotToken, "", "");
        }
        if (onDone != null) onDone.accept(new BatchResult(commands.size(), 0, ""));
    }

    @Override
    public void subscribeEvidenceInvalidations(Consumer<String> listener) {
        if (listener == null) return;
        Observable<String> inv$ = Live.evidenceInvalidations();
        if (inv$ != null) {
            inv$.subscribe(listener::accept);
        } else {
            Host.onEvidenceInvalidated(listener::accept);
        }
    }
}
