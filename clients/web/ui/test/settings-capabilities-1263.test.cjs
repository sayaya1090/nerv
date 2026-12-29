'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const modelSrc = fs.readFileSync(
  path.resolve(__dirname, '../shell-ui/src/main/webapp/js/20b-settings-capabilities-model.js'),
  'utf8'
);

function loadModel() {
  const ctx = vm.createContext({console, URLSearchParams, globalThis: {}});
  ctx.globalThis = ctx;
  vm.runInContext(modelSrc, ctx, {filename: '20b-settings-capabilities-model.js'});
  return ctx.NervSettingsCapabilitiesModel;
}

test('CASE-NERV-1263: buildEndpoints & buildChangePayload align with #1258/#1259/#1261 without cascading', () => {
  const m = loadModel();
  const ep = m.buildEndpoints({zone: 'secure', workspaceId: 'team', mode: 'workspace'});
  assert.equal(ep.catalog, '/api/capabilities?zone=secure&workspace_id=team&mode=workspace');
  assert.equal(ep.preview, '/api/capabilities/preview?zone=secure&workspace_id=team');
  assert.equal(ep.apply, '/api/capabilities?zone=secure&workspace_id=team');

  const payload = m.buildChangePayload({
    revision: 'rev-10',
    draftChanges: {
      repo: {enabled: false},
      connector: {enabled: true, providers: {'pr.provider': 'gitlab-orders'}},
    },
  });
  assert.equal(payload.contract_version, 1);
  assert.equal(payload.expected_revision, 'rev-10');
  assert.equal(payload.changes.repo.enabled, false);
  assert.equal(payload.changes.connector.providers['pr.provider'], 'gitlab-orders');
  assert.equal('stages' in payload.changes, false, 'must NOT cascade-disable stages automatically');
});

test('CASE-NERV-1263: parseCatalog normalizes affected features, diagnostics, candidates, and legacy rejection', () => {
  const m = loadModel();
  assert.equal(m.parseCatalog(null).supported, false);
  assert.equal(m.parseCatalog({contract_version: 2, features: []}).supported, false);

  const parsed = m.parseCatalog({
    contract_version: 1,
    revision: 'rev-22',
    valid: false,
    applied: false,
    affected: ['stages', 'pr'],
    granted_permissions: ['repository.read'],
    diagnostics: [
      {
        code: 'provider_required',
        severity: 'error',
        feature_id: 'connector',
        capability: 'source_host.pull_request',
        candidates: ['github-orders', 'gitlab-orders'],
        message: 'Choose one of the available providers.',
      },
    ],
    features: [
      {id: 'stages', order: 40, effective_state: 'blocked', ui_extension_ids: ['releases'], permissions: []},
      {id: 'repo', order: 10, effective_state: 'enabled', ui_extension_ids: [], permissions: ['repository.read']},
      {id: 'connector', order: 30, effective_state: 'enabled', ui_extension_ids: [], permissions: ['pull_request.write']},
    ],
  });
  assert.equal(parsed.supported, true);
  assert.equal(parsed.valid, false);
  assert.deepEqual(Array.from(parsed.affected), ['stages', 'pr']);
  assert.deepEqual(Array.from(parsed.features, f => f.id), ['repo', 'connector', 'stages']);

  const groups = m.providerGroupsForFeature(parsed.featureById.get('connector'), parsed.diagnostics);
  assert.equal(groups.length, 1);
  assert.equal(groups[0].capability, 'source_host.pull_request');
  assert.deepEqual(Array.from(groups[0].candidates, c => c.id), ['github-orders', 'gitlab-orders']);
});

test('CASE-NERV-1263: computeExtensionSyncPlan enforces multi-owner AND rule and protects core/unknown extensions', () => {
  const m = loadModel();
  const cat = m.parseCatalog({
    contract_version: 1,
    features: [
      {id: 'stages', order: 40, effective_state: 'disabled', ui_extension_ids: ['releases']},
      {id: 'seats', order: 20, effective_state: 'enabled', ui_extension_ids: ['seats']},
      {id: 'core_guard', order: 50, effective_state: 'disabled', ui_extension_ids: ['settings', 'dashboard']},
      {id: 'uneval', order: 60, effective_state: 'unknown', ui_extension_ids: ['hub']},
      {id: 'shared_a', order: 70, effective_state: 'enabled', ui_extension_ids: ['shared_ext']},
      {id: 'shared_b', order: 80, effective_state: 'disabled', ui_extension_ids: ['shared_ext']},
    ],
  });
  const plan = m.computeExtensionSyncPlan(cat);
  const byId = Object.fromEntries(plan.map(p => [p.extensionId, p.enabled]));
  assert.equal(byId.releases, false, 'disabled stages disables releases extension');
  assert.equal(byId.seats, true, 'enabled seats keeps seats extension enabled');
  assert.equal(byId.shared_ext, false, 'multi-owner extension requires ALL owners enabled');
  assert.equal('settings' in byId, false, 'protected settings route must never be disabled');
  assert.equal('dashboard' in byId, false, 'protected dashboard route must never be disabled');
  assert.equal('hub' in byId, false, 'unknown/unevaluated feature must not alter existing menu');
});

test('CASE-NERV-1263: classifyError handles 404 unsupported, 401/403 auth, 409 conflict, and save failures with refetch', () => {
  const m = loadModel();
  assert.equal(m.classifyError({status: 404}).kind, 'unsupported');
  assert.equal(m.classifyError({status: 404}).shouldRefetch, false);
  assert.equal(m.classifyError({status: 401}).kind, 'unauthenticated');
  assert.equal(m.classifyError({status: 401}).shouldRefetch, true);
  assert.equal(m.classifyError({status: 403}).kind, 'forbidden');
  assert.equal(m.classifyError({status: 403}).shouldRefetch, true);
  assert.equal(m.classifyError({status: 409, code: 'revision_conflict'}).kind, 'conflict');
  assert.equal(m.classifyError({status: 409}).shouldRefetch, true);
  assert.equal(m.classifyError({status: 500}).kind, 'save_failed');
  assert.equal(m.classifyError({status: 500}).shouldRefetch, true);
});
