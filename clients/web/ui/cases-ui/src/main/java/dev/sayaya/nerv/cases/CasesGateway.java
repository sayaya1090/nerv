package dev.sayaya.nerv.cases;

import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.Element;

/**
 * CASE-NERV-1275: Gateway Port interface for cases-ui.
 * Decouples Cases & Issues presentation from static Host.* calls.
 */
public interface CasesGateway {
    void register(String screen, Host.Renderer renderer);
    boolean canManage();
    boolean canOperate();
    void go(String path);
    void syncURL(String path, boolean replace);
    void onPageCleanup(Host.CleanupCallback fn);
    void archiveCase(String caseId, boolean archived);
    void assignCaseWorkspace(String caseId, String workspaceId);
    void attachCaseDoc(String caseId, String provider, String decisionId, String source, String docPathOrPage);
    void closeIssue(String issueId, String bodyJson);
    String consumePreferredCaseTab(String caseId);
    String consumeSteerFocusCase();
    void createCase(String caseId, String goal, String details, String assignedSeat, String sessionId, String zone, String extRef, int maxMinutes, double maxCostUsd, String projectId, String targetReleaseId, boolean autoMergeOnVerify);
    void extendCaseBudget(String caseId, int addMinutes);
    void investigateCase(String caseId, String seatId, String sessionId, String question, String evidenceRef, Host.JsonCallback onResult);
    void loadCompanionOrder(String zone, String workspaceId);
    void onCompanionOrderChange(Host.CleanupCallback onChanged);
    void openCaseSteer(String caseId);
    void patchStageStrip(Element container, String stepsJson, String caseState);
    void planCaseSteps(String caseId, String seatId, String sessionId, Host.JsonCallback onResult);
    void proposeIssues(String bodyJson);
    void publishCaseReport(String caseId, String provider, String target);
    void ratifyCasePact(String caseId, String decisionId);
    void renderLiveActivity(Element container, String rawOutput, boolean isLive, String startedAtIso);
    void requestProtectedPaths(String caseId, String reason);
    void requestStopRun(String runId, String caseId, String seatId, String seatLabel, String phase, String startedAtIso);
    void resolve(String caseId, String decisionId, String option, String label, String snapshot, String evidenceToken);
    void confirmApproval(String caseId, String decisionId, String option, String label, String snapshot);
    void resolveQuick(String caseId, String decisionId, String option, String snapshot, String answer);
    void runCase(String caseId, String targetBranch, String sessionId, Host.JsonCallback onResult);
    void setCaseTurnActive(boolean active);
    void reassignCase(String caseId, String seatId, String sessionId, String expectedAssignedSeat, Host.JsonCallback onResult);
    void solveCase(String caseId, String seatId, String sessionId, String targetBranch, String prompt, boolean resetFresh, Host.JsonCallback onResult);
    String sortCompanionIds(String zone, String workspaceId, String seatIdsJson);
    void steerCase(String caseId, String bodyJson, Host.JsonCallback onDone);
    void submitCasePact(String caseId, String pactJson, String decisionId);
    void syncWorkspaceIssues();
    void triageIssues(String bodyJson);
    void updateCaseReleaseOptions(String caseId, String targetReleaseId, boolean autoMergeOnVerify);
    void updateCaseSteps(String caseId, String stepsJson, Host.JsonCallback onResult);
    default void animateHeightChange(elemental2.dom.HTMLElement el, Host.CleanupCallback mutate) {
        if (mutate != null) mutate.run();
    }
}
