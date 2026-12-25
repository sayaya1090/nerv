package dev.sayaya.nerv.inbox.usecase;

import java.util.List;
import java.util.function.Consumer;

/**
 * Outbound port for /inbox side effects (batch resolution, evidence invalidation, view refresh).
 * Implemented by {@code HostInboxSource} in production and {@code FakeInboxSource} in JVM tests.
 */
public interface InboxSource {

    final class BatchCommand {
        public final String caseId;
        public final String decisionId;
        public final String option;
        public final String kind;
        public final String riskTier;
        public final String snapshotToken;

        public BatchCommand(
                String caseId,
                String decisionId,
                String option,
                String kind,
                String riskTier,
                String snapshotToken
        ) {
            this.caseId = caseId == null ? "" : caseId;
            this.decisionId = decisionId == null ? "" : decisionId;
            this.option = option == null ? "" : option;
            this.kind = kind == null ? "" : kind;
            this.riskTier = riskTier == null ? "" : riskTier;
            this.snapshotToken = snapshotToken == null ? "" : snapshotToken;
        }
    }

    final class BatchResult {
        public final int succeeded;
        public final int failed;
        public final String nextSnapshotToken;

        public BatchResult(int succeeded, int failed, String nextSnapshotToken) {
            this.succeeded = succeeded;
            this.failed = failed;
            this.nextSnapshotToken = nextSnapshotToken == null ? "" : nextSnapshotToken;
        }
    }

    void resolveBatch(List<BatchCommand> commands, String mode, Consumer<BatchResult> onDone);

    void subscribeEvidenceInvalidations(Consumer<String> listener);
}
