package dev.sayaya.nerv.cases;

import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.Element;

/**
 * CASE-NERV-1275: Default Host adapter implementing CasesGateway.
 */
public final class HostCasesGateway implements CasesGateway {
    @Override public void register(String screen, Host.Renderer renderer) { Host.register(screen, renderer); }
    @Override public boolean canManage() { return Host.canManage(); }
    @Override public boolean canOperate() { return Host.canOperate(); }
    @Override public void go(String path) { Host.go(path); }
    @Override public void syncURL(String path, boolean replace) { Host.syncURL(path, replace); }
    @Override public void onPageCleanup(Host.CleanupCallback fn) { Host.onPageCleanup(fn); }
    @Override public void archiveCase(String caseId, boolean archived) { Host.archiveCase(caseId, archived); }
    @Override public void assignCaseWorkspace(String caseId, String workspaceId) { Host.assignCaseWorkspace(caseId, workspaceId); }
    @Override public void attachCaseDoc(String caseId, String provider, String decisionId, String source, String docPathOrPage) { Host.attachCaseDoc(caseId, provider, decisionId, source, docPathOrPage); }
    @Override public void closeIssue(String issueId, String bodyJson) { Host.closeIssue(issueId, bodyJson); }
    @Override public String consumePreferredCaseTab(String caseId) { return Host.consumePreferredCaseTab(caseId); }
    @Override public String consumeSteerFocusCase() { return Host.consumeSteerFocusCase(); }
    @Override public void createCase(String caseId, String goal, String details, String assignedSeat, String sessionId, String zone, String extRef, int maxMinutes, double maxCostUsd, String projectId, String targetReleaseId, boolean autoMergeOnVerify) {
        Host.createCase(caseId, goal, details, assignedSeat, sessionId, zone, extRef, maxMinutes, maxCostUsd, projectId, targetReleaseId, autoMergeOnVerify);
    }
    @Override public void extendCaseBudget(String caseId, int addMinutes) { Host.extendCaseBudget(caseId, addMinutes); }
    @Override public void investigateCase(String caseId, String seatId, String sessionId, String question, String evidenceRef, Host.JsonCallback onResult) { Host.investigateCase(caseId, seatId, sessionId, question, evidenceRef, onResult); }
    @Override public void loadCompanionOrder(String zone, String workspaceId) { Host.loadCompanionOrder(zone, workspaceId); }
    @Override public void onCompanionOrderChange(Host.CleanupCallback onChanged) { Host.onCompanionOrderChange(onChanged); }
    @Override public void openCaseSteer(String caseId) { Host.openCaseSteer(caseId); }
    @Override public void patchStageStrip(Element container, String stepsJson, String caseState) { Host.patchStageStrip(container, stepsJson, caseState); }
    @Override public void planCaseSteps(String caseId, String seatId, String sessionId, Host.JsonCallback onResult) { Host.planCaseSteps(caseId, seatId, sessionId, onResult); }
    @Override public void proposeIssues(String bodyJson) { Host.proposeIssues(bodyJson); }
    @Override public void publishCaseReport(String caseId, String provider, String target) { Host.publishCaseReport(caseId, provider, target); }
    @Override public void ratifyCasePact(String caseId, String decisionId) { Host.ratifyCasePact(caseId, decisionId); }
    @Override public void renderLiveActivity(Element container, String rawOutput, boolean isLive, String startedAtIso) { Host.renderLiveActivity(container, rawOutput, isLive, startedAtIso); }
    @Override public void requestProtectedPaths(String caseId, String reason) { Host.requestProtectedPaths(caseId, reason); }
    @Override public void requestStopRun(String runId, String caseId, String seatId, String seatLabel, String phase, String startedAtIso) { Host.requestStopRun(runId, caseId, seatId, seatLabel, phase, startedAtIso); }
    @Override public void resolve(String caseId, String decisionId, String option, String label, String snapshot, String evidenceToken) { Host.resolve(caseId, decisionId, option, label, snapshot, evidenceToken); }
    @Override public void confirmApproval(String caseId, String decisionId, String option, String label, String snapshot) {
        Host.inspectEvidence(caseId, decisionId, token -> {
            if (token != null && !token.isEmpty()) Host.resolve(caseId, decisionId, option, label, snapshot, token);
        });
    }
    @Override public void resolveQuick(String caseId, String decisionId, String option, String snapshot, String answer) { Host.resolveQuick(caseId, decisionId, option, snapshot, answer); }
    @Override public void runCase(String caseId, String targetBranch, String sessionId, Host.JsonCallback onResult) { Host.runCase(caseId, targetBranch, sessionId, onResult); }
    @Override public void setCaseTurnActive(boolean active) { Host.setCaseTurnActive(active); }
    @Override public void reassignCase(String caseId, String seatId, String sessionId, String expectedAssignedSeat, Host.JsonCallback onResult) { Host.reassignCase(caseId, seatId, sessionId, expectedAssignedSeat, onResult); }
    @Override public void solveCase(String caseId, String seatId, String sessionId, String targetBranch, String prompt, boolean resetFresh, Host.JsonCallback onResult) { Host.solveCase(caseId, seatId, sessionId, targetBranch, prompt, resetFresh, onResult); }
    @Override public String sortCompanionIds(String zone, String workspaceId, String seatIdsJson) { return Host.sortCompanionIds(zone, workspaceId, seatIdsJson); }
    @Override public void steerCase(String caseId, String bodyJson, Host.JsonCallback onDone) { Host.steerCase(caseId, bodyJson, onDone); }
    @Override public void submitCasePact(String caseId, String pactJson, String decisionId) { Host.submitCasePact(caseId, pactJson, decisionId); }
    @Override public void syncWorkspaceIssues() { Host.syncWorkspaceIssues(); }
    @Override public void triageIssues(String bodyJson) { Host.triageIssues(bodyJson); }
    @Override public void updateCaseReleaseOptions(String caseId, String targetReleaseId, boolean autoMergeOnVerify) { Host.updateCaseReleaseOptions(caseId, targetReleaseId, autoMergeOnVerify); }
    @Override public void updateCaseSteps(String caseId, String stepsJson, Host.JsonCallback onResult) { Host.updateCaseSteps(caseId, stepsJson, onResult); }
    @Override public void animateHeightChange(elemental2.dom.HTMLElement el, Host.CleanupCallback mutate) { Host.animateHeightChange(el, mutate); }
}
