package dev.sayaya.nerv.inbox;

import dev.sayaya.nerv.inbox.usecase.InboxSource;

import java.util.ArrayList;
import java.util.List;
import java.util.function.Consumer;

/**
 * In-memory test double for {@link InboxSource}, enabling pure JVM unit tests
 * of {@link dev.sayaya.nerv.inbox.usecase.InboxStore} without GWT or DOM runtime.
 */
final class FakeInboxSource implements InboxSource {
    final List<List<BatchCommand>> submittedBatches = new ArrayList<>();
    final List<String> submittedModes = new ArrayList<>();
    final List<Consumer<String>> invalidationListeners = new ArrayList<>();
    String nextSnapshotTokenOnResolve = "snap-next";

    @Override
    public void resolveBatch(List<BatchCommand> commands, String mode, Consumer<BatchResult> onDone) {
        submittedBatches.add(new ArrayList<>(commands));
        submittedModes.add(mode);
        if (onDone != null) {
            onDone.accept(new BatchResult(commands.size(), 0, nextSnapshotTokenOnResolve));
        }
    }

    @Override
    public void subscribeEvidenceInvalidations(Consumer<String> listener) {
        if (listener != null) {
            invalidationListeners.add(listener);
        }
    }

    void fireEvidenceInvalidation(String cardKey) {
        for (Consumer<String> listener : invalidationListeners) {
            listener.accept(cardKey);
        }
    }
}
