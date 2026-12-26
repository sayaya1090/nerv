const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = path.resolve(__dirname, '..', '..', '..', '..');
const planFormPath = path.join(
    root,
    'clients/web/ui/releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePlanForm.java'
);
const projectsPath = path.join(
    root,
    'clients/web/ui/releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseProjects.java'
);
const stageFormPath = path.join(
    root,
    'clients/web/ui/releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseStageForm.java'
);

test('ReleasePlanForm locks activeRepo and case chips strictly to selected stage repo_id', () => {
    const scopeBuilderPath = path.join(
        root,
        'clients/web/ui/releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePlanScopeBuilder.java'
    );
    const src = fs.readFileSync(planFormPath, 'utf8') + '\n' + fs.readFileSync(scopeBuilderPath, 'utf8');

    // Initial resolution: when selectedProj != null, never fall back to host.selectedRepo or case repo
    assert.match(
        src,
        /if \(selectedProj != null\) \{\s*\/\/ When a deployment stage is selected[\s\S]*?activeRepo = str\(selectedProj, "repo_id"\)\.trim\(\);\s*host\.selectedRepo = activeRepo;/,
        'selectedProj must strictly dictate activeRepo without fallback'
    );

    // After enabledTargets auto-selects selectedProj, activeRepo and host.selectedRepo must be re-synced
    assert.match(
        src,
        /stageLockedRepo = lockedRepo;[\s\S]*?if \(selectedProj != null\) \{\s*activeRepo = lockedRepo;\s*host\.selectedRepo = lockedRepo;/,
        'enabledTargets stage auto-selection must re-sync activeRepo and host.selectedRepo'
    );

    // Case chip locking must respect stageLockedRepo via effectiveRepoLock
    assert.match(
        src,
        /final String effectiveRepoLock = !lockedStageRepoFinal\.isEmpty\(\) \? lockedStageRepoFinal : host\.selectedRepo;/,
        'case picker must compute effectiveRepoLock from stageLockedRepo'
    );
    assert.match(
        src,
        /boolean disabled = !effectiveRepoLock\.isEmpty\(\) && !cRepo\.isEmpty\(\) && !effectiveRepoLock\.equals\(cRepo\);/,
        'case chips must be disabled when repo conflicts with effectiveRepoLock'
    );
});

test('ReleaseProjects filters #proj-upstream-targets to same repo_id and deselects cross-repo upstreams', () => {
    const src = fs.readFileSync(projectsPath, 'utf8') + '\n' + fs.readFileSync(stageFormPath, 'utf8');

    assert.match(
        src,
        /final Map<String, String> targetRepoById = new LinkedHashMap<>\(\);/,
        'ReleaseProjects must track each stage repo_id in targetRepoById'
    );
    assert.match(
        src,
        /Runnable syncUpstreamsForRepo = \(\) -> \{[\s\S]*?boolean compatible = curRepo\.isEmpty\(\) \|\| otRepo\.isEmpty\(\) \|\| curRepo\.equals\(otRepo\);[\s\S]*?selectedUpstreams\.remove\(otId\)/,
        'syncUpstreamsForRepo must hide and deselect cross-repo upstream stages'
    );
    assert.match(
        src,
        /(?:repoInput\.addEventListener\("change",\s*|Observable\.fromEvent\(repoInput, "change"\)\.subscribe\()evt -> \{\s*syncUpstreamsForRepo\.run\(\);/,
        'changing #proj-repo must immediately re-filter #proj-upstream-targets'
    );
    assert.match(
        src,
        /(?:repoInput\.addEventListener\("input",\s*|Observable\.fromEvent\(repoInput, "input"\)\.subscribe\()evt -> syncUpstreamsForRepo\.run\(\)\)\)?;/,
        'typing into #proj-repo must immediately re-filter #proj-upstream-targets'
    );
});
