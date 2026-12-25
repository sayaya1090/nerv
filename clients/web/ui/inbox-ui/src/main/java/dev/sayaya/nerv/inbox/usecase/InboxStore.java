package dev.sayaya.nerv.inbox.usecase;

import dev.sayaya.nerv.components.StateValue;
import dev.sayaya.nerv.inbox.domain.BatchPolicy;
import dev.sayaya.nerv.inbox.domain.DecisionCardModel;
import dev.sayaya.nerv.inbox.domain.DecisionFilter;

import java.util.ArrayList;
import java.util.Collections;
import java.util.HashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

/**
 * Pure-Java reactive state store for /inbox (filter, batch selection, snapshot token, items).
 * Zero GWT/DOM dependencies so all state transitions can be unit-tested on the JVM.
 */
public final class InboxStore {
    private final InboxSource source;
    public final StateValue<String> activeFilter$ = StateValue.of(DecisionFilter.ALL);
    public final StateValue<Set<String>> selectedBatchKeys$ = StateValue.of(Collections.emptySet());
    public final StateValue<String> snapshotToken$ = StateValue.of("");
    public final StateValue<List<DecisionCardModel>> items$ = StateValue.of(Collections.emptyList());

    private final Map<String, DecisionCardModel> byKey = new HashMap<>();

    public InboxStore(InboxSource source) {
        this.source = source;
    }

    public void loadSnapshot(String snapshotToken, List<DecisionCardModel> items) {
        String cleanSnap = snapshotToken == null ? "" : snapshotToken.trim();
        List<DecisionCardModel> safeItems = items == null
                ? Collections.emptyList()
                : Collections.unmodifiableList(new ArrayList<>(items));

        byKey.clear();
        Set<String> eligibleKeys = new LinkedHashSet<>();
        for (DecisionCardModel item : safeItems) {
            if (item == null) continue;
            byKey.put(item.cardKey(), item);
            if (BatchPolicy.isBatchApproveEligible(item)) {
                eligibleKeys.add(item.cardKey());
            }
        }

        snapshotToken$.next(cleanSnap);
        items$.next(safeItems);

        // Prune stale or no-longer-eligible selections
        Set<String> retained = new LinkedHashSet<>();
        for (String k : selectedBatchKeys$.get()) {
            if (eligibleKeys.contains(k)) retained.add(k);
        }
        selectedBatchKeys$.next(Collections.unmodifiableSet(retained));
    }

    public void setFilter(String filterKey) {
        activeFilter$.next(DecisionFilter.normalize(filterKey));
    }

    public List<DecisionCardModel> visibleItems() {
        return DecisionFilter.filter(items$.get(), activeFilter$.get());
    }

    public List<String> visibleBatchEligibleKeys() {
        List<String> out = new ArrayList<>();
        for (DecisionCardModel item : visibleItems()) {
            if (BatchPolicy.isBatchApproveEligible(item)) {
                out.add(item.cardKey());
            }
        }
        return out;
    }

    public void setSelected(String cardKey, boolean selected) {
        if (cardKey == null || cardKey.trim().isEmpty()) return;
        DecisionCardModel item = byKey.get(cardKey);
        if (selected && !BatchPolicy.isBatchApproveEligible(item)) return;
        Set<String> next = new LinkedHashSet<>(selectedBatchKeys$.get());
        if (selected) next.add(cardKey);
        else next.remove(cardKey);
        selectedBatchKeys$.next(Collections.unmodifiableSet(next));
    }

    public void toggleSelectAllVisible() {
        List<String> visibleEligible = visibleBatchEligibleKeys();
        if (visibleEligible.isEmpty()) return;
        Set<String> current = selectedBatchKeys$.get();
        int selectedVisible = 0;
        for (String k : visibleEligible) {
            if (current.contains(k)) selectedVisible++;
        }
        Set<String> next = new LinkedHashSet<>(current);
        if (selectedVisible == visibleEligible.size()) {
            next.removeAll(visibleEligible);
        } else {
            next.addAll(visibleEligible);
        }
        selectedBatchKeys$.next(Collections.unmodifiableSet(next));
    }

    public void clearSelection() {
        if (!selectedBatchKeys$.get().isEmpty()) {
            selectedBatchKeys$.next(Collections.emptySet());
        }
    }

    public List<InboxSource.BatchCommand> buildBatchCommands(String mode) {
        boolean isDefer = "defer".equals(mode);
        String snap = snapshotToken$.get();
        Set<String> selected = selectedBatchKeys$.get();
        List<InboxSource.BatchCommand> cmds = new ArrayList<>();
        for (String key : visibleBatchEligibleKeys()) {
            if (!selected.contains(key)) continue;
            DecisionCardModel item = byKey.get(key);
            if (!BatchPolicy.isBatchApproveEligible(item)) continue;
            String opt = isDefer ? "defer" : BatchPolicy.resolveApproveOption(item);
            if (opt.isEmpty()) continue;
            cmds.add(new InboxSource.BatchCommand(
                    item.caseId(),
                    item.decisionId(),
                    opt,
                    item.kind(),
                    item.riskTier(),
                    snap
            ));
        }
        return cmds;
    }

    public boolean submitBatch(String mode) {
        List<InboxSource.BatchCommand> cmds = buildBatchCommands(mode);
        if (cmds.isEmpty()) return false;

        Set<String> nextSel = new LinkedHashSet<>(selectedBatchKeys$.get());
        for (InboxSource.BatchCommand c : cmds) {
            nextSel.remove(c.caseId + "/" + c.decisionId);
        }
        selectedBatchKeys$.next(Collections.unmodifiableSet(nextSel));

        if (source != null) {
            source.resolveBatch(cmds, mode, result -> {
                if (result != null && result.nextSnapshotToken != null && !result.nextSnapshotToken.isEmpty()) {
                    snapshotToken$.next(result.nextSnapshotToken);
                }
            });
        }
        return true;
    }
}
