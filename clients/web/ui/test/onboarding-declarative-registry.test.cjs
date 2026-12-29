'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

function loadWizardModel() {
  const src = read('shell-ui/src/main/webapp/js/24-setup-wizard-model.js');
  const ctx = vm.createContext({
    URLSearchParams,
    Buffer,
    TextDecoder,
    atob: (s) => Buffer.from(s, 'base64').toString('binary'),
    $: () => null,
    request: async () => ({}),
  });
  vm.runInContext(
    `${src}
    this.__exports = {
      PROVISION_FORK_GROUPS,
      PROVISION_FORK_MODULES,
      ONBOARDING_FEATURE_CATALOG,
      ONBOARDING_BUILTIN_API_KEYS,
      resolveEffectiveOnboardingMode,
      normalizeOnboardingFeatureCatalog,
      getForkModulesForMode,
      getForkGroupsForMode,
      selectedModulesFromToggles,
      getProvisionSteps,
      createProvisionWizardState,
      syncProvisionWizardSteps,
      stepProvisionWizard,
      buildOnboardingApiPayload,
      evaluateOnboardingDryRunResponse,
      resolveProvisionModuleForSelector,
    };`,
    ctx
  );
  return ctx.__exports;
}

const arr = (x) => Array.from(x);

test('CASE-NERV-1221: built-in declarative catalog preserves 6 initial / 4 workspace / 2 join_cluster features and exact order', () => {
  const m = loadWizardModel();

  const initial = m.getForkModulesForMode('initial', 'standalone');
  assert.deepEqual(arr(initial.map(x => x.id)), ['repo', 'seats', 'connector', 'stages', 'endpoint', 'vault']);
  assert.deepEqual(arr(initial.map(x => x.order)), [10, 20, 30, 40, 50, 60]);
  assert.deepEqual(arr(m.getForkGroupsForMode('initial', 'standalone').map(g => g.id)), ['core_exec', 'automation', 'node_ext']);

  const workspace = m.getForkModulesForMode('workspace', 'standalone');
  assert.deepEqual(arr(workspace.map(x => x.id)), ['repo', 'seats', 'connector', 'stages']);
  assert.deepEqual(arr(m.getForkGroupsForMode('workspace', 'standalone').map(g => g.id)), ['core_exec', 'automation']);

  const joinInitial = m.getForkModulesForMode('initial', 'join_cluster');
  const joinWorkspace = m.getForkModulesForMode('workspace', 'join_cluster');
  assert.deepEqual(arr(joinInitial.map(x => x.id)), ['repo', 'seats']);
  assert.deepEqual(arr(joinWorkspace.map(x => x.id)), ['repo', 'seats']);
  assert.deepEqual(arr(m.getForkGroupsForMode('workspace', 'join_cluster').map(g => g.id)), ['core_exec']);
});

test('CASE-NERV-1221: adding/removing a declarative mock extension item works without changing common wizard flow', () => {
  const m = loadWizardModel();
  const mockExt = {
    contract_version: 1,
    id: 'example.notifications',
    modes: ['initial', 'workspace'],
    order: 70,
    depends_on: ['repo'],
    permissions: [],
    config_schema: {type: 'object'},
    extension_points: ['onboarding'],
  };
  const extendedCatalog = [...m.ONBOARDING_FEATURE_CATALOG, mockExt];

  // Included in initial & workspace, excluded in join_cluster
  assert.deepEqual(
    arr(m.getForkModulesForMode('workspace', 'standalone', extendedCatalog).map(x => x.id)),
    ['repo', 'seats', 'connector', 'stages', 'example.notifications']
  );
  assert.deepEqual(
    arr(m.getForkModulesForMode('workspace', 'join_cluster', extendedCatalog).map(x => x.id)),
    ['repo', 'seats']
  );
  assert.ok(
    m.getForkGroupsForMode('workspace', 'standalone', extendedCatalog).some(g => g.id === 'extensions'),
    'custom extension falls back cleanly to extensions group'
  );

  // Full wizard flow: select repo + mockExt -> next -> prev -> drop repo (auto-drops dependent mockExt!) -> re-enter
  const state = m.createProvisionWizardState('workspace', {repo: true, 'example.notifications': true}, 'standalone', extendedCatalog);
  assert.deepEqual(arr(state.steps.map(s => s.id)), ['workspace', 'modules', 'repo', 'example.notifications', 'review']);

  m.stepProvisionWizard(state, 'goto', 'repo');
  assert.equal(state.steps[state.index].id, 'repo');
  // Dropping repo must also drop example.notifications because it depends_on: ['repo']
  m.stepProvisionWizard(state, 'drop');
  assert.equal(state.selectedModules.repo, false);
  assert.equal(state.selectedModules['example.notifications'], false);
  assert.deepEqual(arr(state.steps.map(s => s.id)), ['workspace', 'modules', 'review']);

  // Removing a built-in item from catalog works without modifying flow
  const reducedCatalog = m.ONBOARDING_FEATURE_CATALOG.filter(x => x.id !== 'stages');
  assert.deepEqual(
    arr(m.getForkModulesForMode('workspace', 'standalone', reducedCatalog).map(x => x.id)),
    ['repo', 'seats', 'connector']
  );
});

test('CASE-NERV-1221: malformed catalog entries (empty, unsupported version, duplicate ID, missing/cyclic deps, missing permissions) protect core flow', () => {
  const m = loadWizardModel();

  // 1. Empty catalog still produces valid core -> modules -> review steps
  const emptyState = m.createProvisionWizardState('workspace', {}, 'standalone', []);
  assert.deepEqual(arr(emptyState.steps.map(s => s.id)), ['workspace', 'modules', 'review']);

  // 2. Malformed entries rejected cleanly while valid entries survive
  const badCatalog = [
    m.ONBOARDING_FEATURE_CATALOG[0], // valid repo
    {...m.ONBOARDING_FEATURE_CATALOG[0]}, // duplicate repo
    {contract_version: 2, id: 'future.v2', modes: ['workspace'], order: 15},
    {contract_version: 1, id: 'bad.dep', modes: ['workspace'], order: 25, depends_on: ['nonexistent']},
    {contract_version: 1, id: 'cycle.a', modes: ['workspace'], order: 30, depends_on: ['cycle.b']},
    {contract_version: 1, id: 'cycle.b', modes: ['workspace'], order: 31, depends_on: ['cycle.a']},
    {contract_version: 1, id: 'perm.gated', modes: ['workspace'], order: 35, permissions: ['admin.ext']},
    {contract_version: 1, id: 'other.surface', modes: ['workspace'], order: 36, extension_points: ['menu']},
  ];
  const norm = m.normalizeOnboardingFeatureCatalog(badCatalog);
  assert.deepEqual(arr(norm.features.map(f => f.id)), ['repo']);
  const reasons = Object.fromEntries(norm.rejected.map(r => [r.id || r.reason, r.reason]));
  assert.equal(reasons.repo, 'duplicate_id');
  assert.equal(reasons['future.v2'], 'unsupported_contract_version');
  assert.equal(reasons['bad.dep'], 'missing_dependency');
  assert.equal(reasons['cycle.a'], 'cyclic_dependency');
  assert.equal(reasons['cycle.b'], 'cyclic_dependency');
  assert.equal(reasons['perm.gated'], 'missing_permission');
  assert.equal(reasons['other.surface'], 'unsupported_extension_point');
});

test('CASE-NERV-1221: v1 API payload omits unselected items, strips verification_runners, and never sends mock extensions', () => {
  const m = loadWizardModel();
  const mockExt = {
    contract_version: 1,
    id: 'example.notifications',
    modes: ['initial', 'workspace'],
    order: 70,
    depends_on: [],
    permissions: [],
    config_schema: {type: 'object'},
    extension_points: ['onboarding'],
  };
  const extendedCatalog = [...m.ONBOARDING_FEATURE_CATALOG, mockExt];

  const draft = {
    dry_run: true,
    workspace: {workspace_id: 'team', name: 'Team'},
    repos: [{id: 'catalog', path: '/srv/catalog'}],
    integrations: [{name: 'gh', provider: 'github', repo: 'acme/catalog'}],
    stages: [{project_id: 'staging', name: 'Staging', target_repo_id: 'catalog', verification_runners: ['bad']}],
    'example.notifications': {webhook: 'https://example.invalid'},
  };

  // Only repo + mockExt selected -> integrations & stages omitted, mockExt NEVER sent!
  const payload = m.buildOnboardingApiPayload(
    draft,
    {repo: true, connector: false, stages: false, 'example.notifications': true},
    'workspace',
    'standalone',
    extendedCatalog
  );
  assert.equal(payload.onboarding_version, 1);
  assert.equal(payload.dry_run, true);
  assert.equal(payload.repos.length, 1);
  assert.equal('integrations' in payload, false, 'unselected connector must be omitted');
  assert.equal('stages' in payload, false, 'unselected stages must be omitted');
  assert.equal('example.notifications' in payload, false, 'mock extension must never be sent to server');

  // Stages selected in workspace -> explicit pr_usage/back_merge_mode, no verification_runners
  const stagePayload = m.buildOnboardingApiPayload(
    draft,
    {repo: true, stages: true},
    'workspace',
    'standalone',
    extendedCatalog
  );
  assert.equal(stagePayload.stages.length, 1);
  assert.equal(stagePayload.stages[0].pr_usage, 'forbidden');
  assert.equal(stagePayload.stages[0].back_merge_mode, 'disabled');
  assert.equal('verification_runners' in stagePayload.stages[0], false);

  // Join cluster -> stages omitted even if selected in draft
  const joinPayload = m.buildOnboardingApiPayload(
    {...draft, join_peer: {invite_key: 'nerv-peer-v1:test'}},
    {repo: true, stages: true},
    'workspace',
    'join_cluster',
    extendedCatalog
  );
  assert.equal('stages' in joinPayload, false, 'join_cluster must never send stages');
  assert.ok(joinPayload.join_peer);
});

test('CASE-NERV-1221: evaluateOnboardingDryRunResponse handles v1 readiness and blocks legacy server policy saves', () => {
  const m = loadWizardModel();

  const stagePayload = {
    onboarding_version: 1,
    dry_run: true,
    stages: [{project_id: 'staging', pr_usage: 'allowed', back_merge_mode: 'actions'}],
  };
  // v1 valid=true with readiness=blocked still allows saving
  const v1Blocked = m.evaluateOnboardingDryRunResponse({
    onboarding_version: 1,
    dry_run: true,
    valid: true,
    readiness: 'blocked',
    stage_results: [{project_id: 'staging', readiness: 'blocked', diagnostics: [{code: 'required_check_missing', status: 'fail'}]}],
  }, stagePayload);
  assert.equal(v1Blocked.isV1, true);
  assert.equal(v1Blocked.canSave, true);
  assert.equal(v1Blocked.legacyBlocked, false);
  assert.equal(v1Blocked.readiness, 'blocked');

  // Legacy server (no onboarding_version) with stage policies -> blocked, no silent strip
  const legacyBlocked = m.evaluateOnboardingDryRunResponse({
    dry_run: true,
    valid: true,
    checks: [],
  }, stagePayload);
  assert.equal(legacyBlocked.isV1, false);
  assert.equal(legacyBlocked.legacyBlocked, true);
  assert.equal(legacyBlocked.canSave, false);

  // Legacy server without v1 stage policies -> compatible
  const legacyPlain = m.evaluateOnboardingDryRunResponse({
    dry_run: true,
    valid: true,
    checks: [],
  }, {onboarding_version: 1, dry_run: true, repos: [{id: 'r', path: '/p'}]});
  assert.equal(legacyPlain.compatible, true);
  assert.equal(legacyPlain.canSave, true);
});

test('CASE-NERV-1221: initial /api/setup/apply v1 payload preserves 6-module scope, blocks legacy v1 stage save, and protects existing draft data under malformed catalogs', () => {
  const m = loadWizardModel();
  const mockExt = {
    contract_version: 1,
    id: 'example.notifications',
    modes: ['initial', 'workspace'],
    order: 70,
    depends_on: ['repo'],
    permissions: [],
    config_schema: {type: 'object'},
    extension_points: ['onboarding'],
  };
  const extendedCatalog = [...m.ONBOARDING_FEATURE_CATALOG, mockExt];

  const initialDraft = {
    dry_run: true,
    deployment_tier: 'hybrid-zones',
    admin_username: 'admin',
    admin_password: 'secret',
    workspace: {workspace_id: 'main', name: 'Main'},
    repos: [{id: 'catalog', path: '/srv/catalog'}],
    seats: [{seat_id: 'dev', delegate: 'codex'}],
    integrations: [{name: 'gh', provider: 'github', repo: 'acme/catalog'}],
    stages: [{project_id: 'staging', name: 'Staging', target_repo_id: 'catalog', ci_connector: 'gh', verification_runners: ['blocked']}],
    endpoints: [{id: 'local-llm', url: 'http://127.0.0.1:11434'}],
    vaults: [{id: 'team-vault', path: '/srv/vault'}],
    'example.notifications': {webhook: 'https://example.invalid'},
  };

  // Initial mode (/api/setup/apply) with subset selected + mock extension selected
  const initialPayload = m.buildOnboardingApiPayload(
    initialDraft,
    {repo: true, seats: false, connector: true, stages: true, endpoint: true, vault: false, 'example.notifications': true},
    'initial',
    'standalone',
    extendedCatalog
  );
  assert.equal(initialPayload.onboarding_version, 1);
  assert.equal(initialPayload.dry_run, true);
  assert.equal(initialPayload.deployment_tier, 'hybrid-zones');
  assert.equal(initialPayload.admin_username, 'admin');
  assert.equal(initialPayload.repos.length, 1);
  assert.equal(initialPayload.integrations.length, 1);
  assert.equal(initialPayload.stages.length, 1);
  assert.equal(initialPayload.endpoints.length, 1);
  assert.equal('seats' in initialPayload, false, 'unselected seats omitted in /api/setup/apply');
  assert.equal('vaults' in initialPayload, false, 'unselected vaults omitted in /api/setup/apply');
  assert.equal('example.notifications' in initialPayload, false, 'mock extension never sent to /api/setup/apply');
  assert.equal('verification_runners' in initialPayload.stages[0], false);

  // Legacy /api/setup/apply response (missing onboarding_version) blocks v1 stage save
  const legacyInitial = m.evaluateOnboardingDryRunResponse({dry_run: true, valid: true, checks: []}, initialPayload);
  assert.equal(legacyInitial.legacyBlocked, true);
  assert.equal(legacyInitial.canSave, false);

  // Malformed catalog protects core/existing user draft data (workspace, deployment_tier, admin, valid repo)
  const badCatalog = [
    m.ONBOARDING_FEATURE_CATALOG[0], // valid repo
    {...m.ONBOARDING_FEATURE_CATALOG[0]}, // duplicate
    {contract_version: 2, id: 'future.v2', modes: ['initial'], order: 15},
    {contract_version: 1, id: 'cycle.a', modes: ['initial'], order: 25, depends_on: ['cycle.b']},
    {contract_version: 1, id: 'cycle.b', modes: ['initial'], order: 26, depends_on: ['cycle.a']},
    {contract_version: 1, id: 'missing.dep', modes: ['initial'], order: 35, depends_on: ['unknown']},
  ];
  const draftBefore = JSON.stringify(initialDraft);
  const protectedPayload = m.buildOnboardingApiPayload(initialDraft, {repo: true, 'future.v2': true, 'cycle.a': true}, 'initial', 'standalone', badCatalog);
  assert.equal(JSON.stringify(initialDraft), draftBefore, 'malformed catalog must never mutate existing user draft data');
  assert.deepEqual(protectedPayload.workspace, {workspace_id: 'main', name: 'Main'});
  assert.equal(protectedPayload.deployment_tier, 'hybrid-zones');
  assert.equal(protectedPayload.admin_username, 'admin');
  assert.equal(protectedPayload.repos.length, 1);
  assert.equal('future.v2' in protectedPayload, false);
  assert.equal('cycle.a' in protectedPayload, false);
});
