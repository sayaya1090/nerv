package dev.sayaya.nerv.inbox;

import dev.sayaya.nerv.bridge.Host;

/**
 * CASE-NERV-1275: Gateway Port interface for inbox-ui.
 * Decouples Inbox presentation from static Host.* calls.
 */
public interface InboxGateway {
    void register(String screen, Host.Renderer renderer);
    void go(String path);
    void ask(String caseId, String decisionId, String targetSeat, String sessionId, String question, Host.JsonCallback onDone);
    void decideHandoff(String node, String id, String action, String result);
    void decideOrgProposal(String proposalId, String bodyJson, Host.JsonCallback onDone);
    void inspectEvidence(String caseId, String decisionId, Host.TokenCallback onToken);
    void loadCompanionOrder(String zone, String workspaceId);
    void onEvidenceInvalidated(Host.InvalidationCallback onInvalidated);
    void openHandoffCase(String workspaceId, String caseId, boolean focusRunsTab);
    void openHandoffDock(String workspaceId, String seatId, String caseId);
    void provisionOrgProposal(String proposalId, String bodyJson, Host.JsonCallback onDone);
    void resolve(String caseId, String decisionId, String option, String label, String snapshot, String evidenceToken);
    void resolveBatch(String itemsJson, String mode);
    void resolveCaseProposal(String caseId, String decisionId, String option, String snapshot, String overrideJson);
    void resolveCaseProposalWithResult(String caseId, String decisionId, String option, String snapshot, String overrideJson, Host.JsonCallback onDone);
    void loadProposalDefaults(String decisionId, String workspaceId, String projectId, String caseId, Host.JsonCallback onDone);
    void resolveDirective(String caseId, String decisionId, String option, String snapshot, String answer, String seatId, String sessionId, String directive);
    void resolveQuick(String caseId, String decisionId, String option, String snapshot, String answer);
    String sortCompanionIds(String zone, String workspaceId, String seatIdsJson);
    void submitOrgProposal(String bodyJson, Host.JsonCallback onDone);
}
