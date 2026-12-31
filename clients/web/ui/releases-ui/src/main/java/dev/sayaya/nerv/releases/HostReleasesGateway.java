package dev.sayaya.nerv.releases;

import dev.sayaya.nerv.bridge.Host;

/**
 * CASE-NERV-1275: Default Host adapter implementing ReleasesGateway.
 */
public final class HostReleasesGateway implements ReleasesGateway {
    @Override public void register(String screen, Host.Renderer renderer) { Host.register(screen, renderer); }
    @Override public boolean canManage() { return Host.canManage(); }
    @Override public void backMergeAction(String path, String body, Host.JsonCallback done) {
        Host.apiRequest("POST", path, body, done);
    }
    @Override public void go(String path) { Host.go(path); }
    @Override public void syncURL(String path, boolean replace) { Host.syncURL(path, replace); }
    @Override public void onPageCleanup(Host.CleanupCallback fn) { Host.onPageCleanup(fn); }
    @Override public void archiveRelease(String releaseId, boolean archived) { Host.archiveRelease(releaseId, archived); }
    @Override public void archiveReleasesBatch(String releaseIdsCsv) { Host.archiveReleasesBatch(releaseIdsCsv); }
    @Override public void deleteProject(String projectId, String label) { Host.deleteProject(projectId, label); }
    @Override public void deployRelease(String releaseId, String label) { Host.deployRelease(releaseId, label); }
    @Override public void deployReleaseStage(String releaseId, String label, String stageId) { Host.deployReleaseStage(releaseId, label, stageId); }
    @Override public void loadConnectorCI(Host.JsonCallback onResult) { Host.loadConnectorCI(onResult); }
    @Override public void loadReleaseRetrospective(String releaseId, Host.JsonCallback done) { Host.loadReleaseRetrospective(releaseId, done); }
    @Override public void mergePredecessorRelease(String releaseId, String predecessorReleaseId, String label) { Host.mergePredecessorRelease(releaseId, predecessorReleaseId, label); }
    @Override public void mergeReleasePRs(String releaseId, int prNumber, String repo, String mergeMethod, String label) { Host.mergeReleasePRs(releaseId, prNumber, repo, mergeMethod, label); }
    @Override public void planRelease(String releaseJson, Host.JsonCallback done) { Host.planRelease(releaseJson, done); }
    @Override public void proposeRelease(String seat, String repo, String session, String version, String date, String scope, Host.JsonCallback onDone) { Host.proposeRelease(seat, repo, session, version, date, scope, onDone); }
    @Override public void publishReleaseDoc(String releaseId, String provider, String target) { Host.publishReleaseDoc(releaseId, provider, target); }
    @Override public void recordTestEvidence(String releaseId, String milestoneId, String status, String artifactUri, String waiveDecisionId, String evidenceJson) { Host.recordTestEvidence(releaseId, milestoneId, status, artifactUri, waiveDecisionId, evidenceJson); }
    @Override public void requestMilestoneWaive(String releaseId, String milestoneId, String caseId, String reason) { Host.requestMilestoneWaive(releaseId, milestoneId, caseId, reason); }
    @Override public void requestReleaseDeploy(String releaseId, String caseId, String candidateSha) { Host.requestReleaseDeploy(releaseId, caseId, candidateSha); }
    @Override public void rerunReleaseScript(String releaseId, String stageId, String milestoneId, boolean force) { Host.rerunReleaseScript(releaseId, stageId, milestoneId, force); }
    @Override public void rerunReleaseTest(String releaseId, String stageId, String workflow, boolean force) { Host.rerunReleaseTest(releaseId, stageId, workflow, force); }
    @Override public void resolveCaseConflict(String caseId, String label) { Host.resolveCaseConflict(caseId, label); }
    @Override public void rollbackRelease(String releaseId, String label) { Host.rollbackRelease(releaseId, label); }
    @Override public void saveMilestoneChecklist(String releaseId, String milestoneId, String checklistJson) { Host.saveMilestoneChecklist(releaseId, milestoneId, checklistJson); }
    @Override public void saveProject(String projectJson, boolean isUpdate, String projectId, Host.JsonCallback onDone) { Host.saveProject(projectJson, isUpdate, projectId, onDone); }
    @Override public void setMilestoneOwner(String releaseId, String milestoneId, String ownerSeat) { Host.setMilestoneOwner(releaseId, milestoneId, ownerSeat); }
    @Override public void startReleaseTests(String releaseId) { Host.startReleaseTests(releaseId); }
    @Override public void updateMilestoneMeta(String releaseId, String milestoneId, String patchJson) { Host.updateMilestoneMeta(releaseId, milestoneId, patchJson); }
    @Override public void updateReleaseMilestone(String releaseId, String milestoneId, String status, String artifactUri, String waiveDecisionId) { Host.updateReleaseMilestone(releaseId, milestoneId, status, artifactUri, waiveDecisionId); }
    @Override public void updateReleasePlan(String releaseId, String patchJson, String projectId, Host.JsonCallback done) { Host.updateReleasePlan(releaseId, patchJson, projectId, done); }
    @Override public void uploadMilestoneAttachment(String releaseId, String milestoneId, Object file, Host.JsonCallback onDone) { Host.uploadMilestoneAttachment(releaseId, milestoneId, file, onDone); }
    @Override public void validateProject(String projectId, Host.JsonCallback onResult) { Host.validateProject(projectId, onResult); }
    @Override public String sortCompanionIds(String zone, String workspaceId, String seatIdsJson) { return Host.sortCompanionIds(zone, workspaceId, seatIdsJson); }
}
