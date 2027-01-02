package dev.sayaya.nerv.inbox;

import dev.sayaya.nerv.bridge.Host;

/**
 * CASE-NERV-1275: Default Host adapter implementing InboxGateway.
 */
public final class HostInboxGateway implements InboxGateway {
    @Override public void register(String screen, Host.Renderer renderer) { Host.register(screen, renderer); }
    @Override public void go(String path) { Host.go(path); }
    @Override public void ask(String caseId, String decisionId, String targetSeat, String sessionId, String question, Host.JsonCallback onDone) { Host.ask(caseId, decisionId, targetSeat, sessionId, question, onDone); }
    @Override public void decideHandoff(String node, String id, String action, String result) { Host.decideHandoff(node, id, action, result); }
    @Override public void decideOrgProposal(String proposalId, String bodyJson, Host.JsonCallback onDone) { Host.decideOrgProposal(proposalId, bodyJson, onDone); }
    @Override public void inspectEvidence(String caseId, String decisionId, Host.TokenCallback onToken) { Host.inspectEvidence(caseId, decisionId, onToken); }
    @Override public void loadCompanionOrder(String zone, String workspaceId) { Host.loadCompanionOrder(zone, workspaceId); }
    @Override public void onEvidenceInvalidated(Host.InvalidationCallback onInvalidated) { Host.onEvidenceInvalidated(onInvalidated); }
    @Override public void openHandoffCase(String workspaceId, String caseId, boolean focusRunsTab) { Host.openHandoffCase(workspaceId, caseId, focusRunsTab); }
    @Override public void openHandoffDock(String workspaceId, String seatId, String caseId) { Host.openHandoffDock(workspaceId, seatId, caseId); }
    @Override public void provisionOrgProposal(String proposalId, String bodyJson, Host.JsonCallback onDone) { Host.provisionOrgProposal(proposalId, bodyJson, onDone); }
    @Override public void resolve(String caseId, String decisionId, String option, String label, String snapshot, String evidenceToken) { Host.resolve(caseId, decisionId, option, label, snapshot, evidenceToken); }
    @Override public void resolveBatch(String itemsJson, String mode) { Host.resolveBatch(itemsJson, mode); }
    @Override public void resolveCaseProposal(String caseId, String decisionId, String option, String snapshot, String overrideJson) { Host.resolveCaseProposal(caseId, decisionId, option, snapshot, overrideJson); }
    @Override public void resolveCaseProposalWithResult(String caseId, String decisionId, String option, String snapshot, String overrideJson, Host.JsonCallback onDone) { Host.resolveCaseProposalWithResult(caseId, decisionId, option, snapshot, overrideJson, onDone); }
    @Override public void loadProposalDefaults(String decisionId, String workspaceId, String projectId, String caseId, Host.JsonCallback onDone) { Host.loadProposalDefaults(decisionId, workspaceId, projectId, caseId, onDone); }
    @Override public void resolveDirective(String caseId, String decisionId, String option, String snapshot, String answer, String seatId, String sessionId, String directive) { Host.resolveDirective(caseId, decisionId, option, snapshot, answer, seatId, sessionId, directive); }
    @Override public void resolveQuick(String caseId, String decisionId, String option, String snapshot, String answer) { Host.resolveQuick(caseId, decisionId, option, snapshot, answer); }
    @Override public String sortCompanionIds(String zone, String workspaceId, String seatIdsJson) { return Host.sortCompanionIds(zone, workspaceId, seatIdsJson); }
    @Override public void submitOrgProposal(String bodyJson, Host.JsonCallback onDone) { Host.submitOrgProposal(bodyJson, onDone); }
}
