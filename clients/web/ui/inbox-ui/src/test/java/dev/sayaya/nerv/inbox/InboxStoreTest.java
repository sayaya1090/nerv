package dev.sayaya.nerv.inbox;

import dev.sayaya.nerv.inbox.domain.DecisionCardModel;
import dev.sayaya.nerv.inbox.domain.DecisionFilter;
import dev.sayaya.nerv.inbox.usecase.InboxSource;
import dev.sayaya.nerv.inbox.usecase.InboxStore;
import org.junit.jupiter.api.Test;

import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.*;

class InboxStoreTest {

    private static DecisionCardModel lowCasePropose(String decId, String caseId) {
        return new DecisionCardModel(
                decId, caseId, "case_propose", "low", false, "admit_case",
                Arrays.asList("admit_case", "defer"), "Propose " + caseId
        );
    }

    private static DecisionCardModel deployApprove(String decId, String caseId) {
        return new DecisionCardModel(
                decId, caseId, "deploy_approve", "high", false, "approve_deploy",
                Arrays.asList("approve_deploy", "defer"), "Deploy " + caseId
        );
    }

    @Test
    void filtersByCategoryAndCountsItemsAccurately() {
        FakeInboxSource source = new FakeInboxSource();
        InboxStore store = new InboxStore(source);
        List<DecisionCardModel> items = Arrays.asList(
                lowCasePropose("dec_1", "CASE-1"),
                deployApprove("dec_2", "CASE-2"),
                new DecisionCardModel("dec_3", "CASE-3", "protected_paths", "high", false, "grant_once",
                        Arrays.asList("grant_once", "defer"), "Protected path")
        );
        store.loadSnapshot("snap-1", items);

        Map<String, Integer> counts = DecisionFilter.countByCategory(store.items$.get(), 2);
        assertEquals(5, counts.get(DecisionFilter.ALL));
        assertEquals(1, counts.get(DecisionFilter.CASE_PROPOSE));
        assertEquals(1, counts.get(DecisionFilter.DEPLOY_APPROVE));
        assertEquals(1, counts.get(DecisionFilter.PROTECTED_PATHS));
        assertEquals(2, counts.get(DecisionFilter.HANDOFF));

        store.setFilter(DecisionFilter.CASE_PROPOSE);
        assertEquals(1, store.visibleItems().size());
        assertEquals("dec_1", store.visibleItems().get(0).decisionId());

        store.setFilter("unknown_category");
        assertEquals(DecisionFilter.ALL, store.activeFilter$.get());
        assertEquals(3, store.visibleItems().size());
    }

    @Test
    void toggleSelectAllAndSubmitBatchUpdatesSnapshotTokenAndPrunesSelections() {
        FakeInboxSource source = new FakeInboxSource();
        source.nextSnapshotTokenOnResolve = "snap-2";
        InboxStore store = new InboxStore(source);

        List<String> observedSnapshots = new ArrayList<>();
        store.snapshotToken$.subscribe(observedSnapshots::add);

        store.loadSnapshot("snap-1", Arrays.asList(
                lowCasePropose("dec_1", "CASE-1"),
                lowCasePropose("dec_2", "CASE-2"),
                deployApprove("dec_high", "CASE-3")
        ));

        // High-risk item must not be selectable
        store.setSelected("CASE-3/dec_high", true);
        assertTrue(store.selectedBatchKeys$.get().isEmpty());

        // Select all visible low-risk items (only dec_1 & dec_2)
        store.toggleSelectAllVisible();
        assertEquals(2, store.selectedBatchKeys$.get().size());
        assertTrue(store.selectedBatchKeys$.get().contains("CASE-1/dec_1"));
        assertTrue(store.selectedBatchKeys$.get().contains("CASE-2/dec_2"));

        // Submit batch approve -> delegates to InboxSource, clears selection, updates snapshotToken$
        assertTrue(store.submitBatch("approve"));
        assertEquals(1, source.submittedBatches.size());
        assertEquals("approve", source.submittedModes.get(0));
        List<InboxSource.BatchCommand> cmds = source.submittedBatches.get(0);
        assertEquals(2, cmds.size());
        assertEquals("admit_case", cmds.get(0).option);
        assertEquals("snap-1", cmds.get(0).snapshotToken);
        assertTrue(store.selectedBatchKeys$.get().isEmpty());
        assertEquals("snap-2", store.snapshotToken$.get());
        assertEquals(Arrays.asList("", "snap-1", "snap-2"), observedSnapshots);
    }

    @Test
    void loadSnapshotPrunesRemovedSelections() {
        FakeInboxSource source = new FakeInboxSource();
        InboxStore store = new InboxStore(source);
        store.loadSnapshot("snap-1", Arrays.asList(
                lowCasePropose("dec_1", "CASE-1"),
                lowCasePropose("dec_2", "CASE-2")
        ));
        store.toggleSelectAllVisible();
        assertEquals(2, store.selectedBatchKeys$.get().size());

        // Reload snapshot where dec_1 is gone -> selection automatically pruned to dec_2 only
        store.loadSnapshot("snap-2", Collections.singletonList(lowCasePropose("dec_2", "CASE-2")));
        assertEquals(1, store.selectedBatchKeys$.get().size());
        assertTrue(store.selectedBatchKeys$.get().contains("CASE-2/dec_2"));
    }
}
