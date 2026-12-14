package dev.sayaya.nerv.bridge;

import jsinterop.annotations.JsFunction;
import jsinterop.annotations.JsPackage;
import jsinterop.annotations.JsType;

@JsType(isNative = true, namespace = JsPackage.GLOBAL, name = "NervConsole")
public final class Host {
    @JsFunction public interface Renderer { void render(String json, String detail); }
    @JsFunction public interface TokenCallback { void accept(String token); }
    @JsFunction public interface JsonCallback { void accept(String json); }
    @JsFunction public interface InvalidationCallback { void onInvalidated(String cardKey); }
    @JsFunction public interface CleanupCallback { void run(); }
    public static native void register(String screen, Renderer renderer);
    @JsFunction public interface PanelMount { void mount(elemental2.dom.HTMLElement parent); }
    public static native elemental2.dom.HTMLElement renderPanel(elemental2.dom.HTMLElement parent, String key, String inputs, PanelMount mount);
    public static native void onPageCleanup(CleanupCallback fn);
    public static native void start();
    public static native void go(String path);
    public static native void goBack();
    public static native void manageUsers();
    public static native void configureOIDC();
    public static native void decideHandoff(String node,String id,String action,String result);
    public static native void openNodeSettings();
    public static native void loadPeers(JsonCallback onDone);
    public static native void createPeerInvite(String bodyJson, JsonCallback onDone);
    public static native void registerPeerInvite(String bodyJson, JsonCallback onDone);
    public static native void updatePeerPublish(String peerId, String bodyJson, JsonCallback onDone);
    public static native void deletePeer(String peerId, JsonCallback onDone);
    public static native void switchZone(String targetZone);
    public static native boolean canManage();
    public static native boolean canOperate();
    public static native String currentZone();
    public static native String getLang();
    public static native void setLang(String lang);
    public static native String getTheme();
    public static native void toggleTheme();
    public static native boolean getScanline();
    public static native void setScanline(boolean enabled);
    public static native void syncPreferenceControls();
    public static native void inspectEvidence(String caseId, String decisionId, TokenCallback onToken);
    public static native void onEvidenceInvalidated(InvalidationCallback onInvalidated);
    public static native void resolve(String caseId, String decisionId, String option, String label, String snapshot, String evidenceToken);
    public static native void resolveQuick(String caseId, String decisionId, String option, String snapshot, String answer);
    public static native void resolveDirective(String caseId, String decisionId, String option, String snapshot, String answer, String seatId, String sessionId, String directive);
    public static native void prune(String seatId, String seatZone, String entryId, String label);
    public static native void deployRelease(String releaseId, String label);
    public static native void deployReleaseStage(String releaseId, String label, String stageId);
    public static native void mergeReleasePRs(String releaseId, int prNumber, String repo, String mergeMethod, String label);
    public static native void resolveCaseConflict(String caseId, String label);
    public static native void rollbackRelease(String releaseId, String label);
    public static native void archiveRelease(String releaseId, boolean archived);
    public static native void archiveReleasesBatch(String releaseIdsCsv);
    public static native void exportRetro(String caseId, String label);
    public static native void publishCaseReport(String caseId, String provider, String target);
    public static native void publishReleaseDoc(String releaseId, String provider, String target);
    public static native void createCase(String caseId, String goal, String details, String assignedSeat, String sessionId, String zone, String extRef, int maxMinutes, double maxCostUsd, String projectId);
    public static native void archiveCase(String caseId, boolean archived);
    public static native void assignCaseWorkspace(String caseId, String workspaceId);
    public static native void requestProtectedPaths(String caseId, String reason);
    public static native void archiveCompletedCases();
    public static native void solveCase(String caseId, String seatId, String sessionId, String targetBranch, String prompt, boolean resetFresh, JsonCallback onResult);
    public static native void updateCaseSteps(String caseId, String stepsJson, JsonCallback onResult);
    public static native void planCaseSteps(String caseId, String seatId, String sessionId, JsonCallback onResult);
    public static native void investigateCase(String caseId, String seatId, String sessionId, String question, String evidenceRef, JsonCallback onResult);
    public static native void submitCasePact(String caseId, String pactJson, String decisionId);
    public static native void ratifyCasePact(String caseId, String decisionId);
    public static native void runCase(String caseId, String targetBranch, String sessionId, JsonCallback onResult);
    public static native void attachCaseDoc(String caseId, String provider, String decisionId, String source, String docPathOrPage);
    public static native void requestDeclassify(String caseId, String decisionId, String sourceUri, String summary);
    public static native void recordTestEvidence(String releaseId, String milestoneId, String status, String artifactUri, String waiveDecisionId, String evidenceJson);
    public static native void startReleaseTests(String releaseId);
    public static native void rerunReleaseTest(String releaseId, String stageId, String workflow, boolean force);
    public static native void rerunReleaseScript(String releaseId, String stageId, String milestoneId, boolean force);
    public static native void proposeRelease(String seat, String repo, String session, String version, String date, String scope, JsonCallback onDone);
    public static native void planRelease(String releaseJson);
    public static native void updateReleasePlan(String releaseId, String patchJson);
    public static native void saveProject(String projectJson, boolean isUpdate, String projectId, JsonCallback onDone);
    public static native void deleteProject(String projectId, String label);
    public static native void validateProject(String projectId, JsonCallback onResult);
    public static native void loadConnectorCI(JsonCallback onResult);
    public static native void updateReleaseMilestone(String releaseId, String milestoneId, String status, String artifactUri, String waiveDecisionId);
    public static native void setMilestoneOwner(String releaseId, String milestoneId, String ownerSeat);
    public static native void saveMilestoneChecklist(String releaseId, String milestoneId, String checklistJson);
    public static native void updateMilestoneMeta(String releaseId, String milestoneId, String patchJson);
    public static native void uploadMilestoneAttachment(String releaseId, String milestoneId, Object file, JsonCallback onDone);
    public static native void requestReleaseDeploy(String releaseId, String caseId, String candidateSha);
    public static native void requestMilestoneWaive(String releaseId, String milestoneId, String caseId, String reason);
    public static native void inspectSeatFolder(String path, TokenCallback callback);
    public static native void provisionSeat(String seatId, String archetypeId, String zone, String delegate, String endpointProfile, String model, String namespacesCsv, String instructions, String repoId, String requiredCapabilitiesCsv, String responsibility, String startDir, String folder);
    public static native void saveTeamRoles(String zone, double revision, String text);
    public static native void saveJudge(String zone, String delegate, String model, String issueFeaturesCsv, boolean delete);
    public static native void diagnoseRoleGaps(String zone, JsonCallback onDone);
    public static native void loadOrgImpact(String provisionId, int windowDays, JsonCallback onDone);
    public static native void diagnoseOrgOptimization(String bodyJson, JsonCallback onDone);
    public static native void submitOrgProposal(String bodyJson, JsonCallback onDone);
    public static native void decideOrgProposal(String proposalId, String bodyJson, JsonCallback onDone);
    public static native void provisionOrgProposal(String proposalId, String bodyJson, JsonCallback onDone);
    public static native void switchSeat(String seatId, String zone, String newDelegate, String newEndpoint, String newModel, String reason, String instructions, String responsibility, String startDir, String folder, String newSeatId, String newArchetypeId, String newRepoId, String newNamespacesCsv);
    public static native void deleteSeat(String seatId, String zone);
    public static native void loadSeatSessionTranscript(String seatId, String sessionId, JsonCallback onDone);
    public static native void searchSeatSessions(String seatId, String query, JsonCallback onDone);
    public static native void dreamSeat(String seatId, String zone);
    public static native void runSchedulerJob(String job);
    public static native void saveSettings(String settingsJson);
    public static native void runDoctor(JsonCallback onResult);
    public static native void triageIssues(String bodyJson);
    public static native void proposeIssues(String bodyJson);
    public static native void syncWorkspaceIssues();
    public static native void closeIssue(String issueId, String bodyJson);
    public static native void askSeat(String seatId, String sessionId, String question, JsonCallback onDone);
    public static native void steerCase(String caseId, String bodyJson, JsonCallback onDone);
    public static native void openCaseSteer(String caseId);
    public static native String consumeSteerFocusCase();
    public static native void ask(String caseId, String decisionId, String targetSeat, String sessionId, String question, JsonCallback onDone);
    public static native void setContextFocus(String kind, String id, String label);
    public static native void renderMermaid(elemental2.dom.Element parent, String source, String title);
    public static native void renderMarkdown(elemental2.dom.Element container, String markdown);
}
