package dev.sayaya.nerv.releases;

import dev.sayaya.nerv.bridge.Host;

/**
 * CASE-NERV-1275: Gateway Port interface for releases-ui.
 * Decouples Releases & Deployments presentation from static Host.* calls.
 */
public interface ReleasesGateway {
    void register(String screen, Host.Renderer renderer);
    boolean canManage();
    void backMergeAction(String path, String body, Host.JsonCallback done);
    void go(String path);
    void syncURL(String path, boolean replace);
    void onPageCleanup(Host.CleanupCallback fn);
    void archiveRelease(String releaseId, boolean archived);
    void archiveReleasesBatch(String releaseIdsCsv);
    void deleteProject(String projectId, String label);
    void deployRelease(String releaseId, String label);
    void deployReleaseStage(String releaseId, String label, String stageId);
    void loadConnectorCI(Host.JsonCallback onResult);
    void loadReleaseRetrospective(String releaseId, Host.JsonCallback done);
    void mergePredecessorRelease(String releaseId, String predecessorReleaseId, String label);
    void mergeReleasePRs(String releaseId, int prNumber, String repo, String mergeMethod, String label);
    void planRelease(String releaseJson, Host.JsonCallback done);
    void proposeRelease(String seat, String repo, String session, String version, String date, String scope, Host.JsonCallback onDone);
    void publishReleaseDoc(String releaseId, String provider, String target);
    void recordTestEvidence(String releaseId, String milestoneId, String status, String artifactUri, String waiveDecisionId, String evidenceJson);
    void requestMilestoneWaive(String releaseId, String milestoneId, String caseId, String reason);
    void requestReleaseDeploy(String releaseId, String caseId, String candidateSha);
    void rerunReleaseScript(String releaseId, String stageId, String milestoneId, boolean force);
    void rerunReleaseTest(String releaseId, String stageId, String workflow, boolean force);
    void resolveCaseConflict(String caseId, String label);
    void rollbackRelease(String releaseId, String label);
    void saveMilestoneChecklist(String releaseId, String milestoneId, String checklistJson);
    void saveProject(String projectJson, boolean isUpdate, String projectId, Host.JsonCallback onDone);
    void setMilestoneOwner(String releaseId, String milestoneId, String ownerSeat);
    void startReleaseTests(String releaseId);
    void updateMilestoneMeta(String releaseId, String milestoneId, String patchJson);
    void updateReleaseMilestone(String releaseId, String milestoneId, String status, String artifactUri, String waiveDecisionId);
    void updateReleasePlan(String releaseId, String patchJson, String projectId, Host.JsonCallback done);
    void uploadMilestoneAttachment(String releaseId, String milestoneId, Object file, Host.JsonCallback onDone);
    void validateProject(String projectId, Host.JsonCallback onResult);
    default String sortCompanionIds(String zone, String workspaceId, String seatIdsJson) { return seatIdsJson; }
}
