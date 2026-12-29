'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const capModelSrc = fs.readFileSync(
  path.resolve(__dirname, '../shell-ui/src/main/webapp/js/24b-onboarding-capabilities-model.js'),
  'utf8'
);

function loadCapModel() {
  const ctx = vm.createContext({console, URLSearchParams, globalThis: {}});
  ctx.globalThis = ctx;
  vm.runInContext(capModelSrc, ctx, {filename: '24b-onboarding-capabilities-model.js'});
  return ctx.NervOnboardingCapabilities;
}

test('capabilityEndpoints builds #1258 contract URLs for initial, workspace, and join_cluster', () => {
  const cap = loadCapModel();
  const initEp = cap.capabilityEndpoints('initial', {});
  assert.equal(initEp.get, '/api/setup/capabilities?mode=initial');
  assert.equal(initEp.preview, '/api/setup/capabilities/preview');

  const wsEp = cap.capabilityEndpoints('workspace', {zone: 'secure', workspaceId: 'nerv'});
  assert.equal(wsEp.get, '/api/capabilities?zone=secure&workspace_id=nerv&mode=workspace');
  assert.equal(wsEp.preview, '/api/capabilities/preview?zone=secure&workspace_id=nerv');

  const joinEp = cap.capabilityEndpoints('workspace', {zone: 'secure', workspaceId: 'nerv', startMode: 'join_cluster'});
  assert.equal(joinEp.get, '/api/capabilities?zone=secure&workspace_id=nerv&mode=join_cluster');
});

test('parseCapabilitiesEnvelope recognizes contract_version 1 and treats legacy responses as unsupported', () => {
  const cap = loadCapModel();
  assert.equal(cap.parseCapabilitiesEnvelope(null).supported, false);
  assert.equal(cap.parseCapabilitiesEnvelope({features: []}).supported, false);
  assert.equal(cap.parseCapabilitiesEnvelope({contract_version: 2, features: []}).supported, false);

  const parsed = cap.parseCapabilitiesEnvelope({
    contract_version: 1,
    revision: 'rev-1',
    mode: 'workspace',
    zone: 'secure',
    workspace_id: 'nerv',
    valid: false,
    applied: false,
    features: [
      {
        id: 'stages',
        version: '1.0.0',
        effective_state: 'blocked',
        reasons: [{code: 'missing_repo', message: 'Repository required', feature_id: 'repo'}],
        conditional_requires: [{when: 'backmerge', requires: [{capability: 'pr.provider', version: '1'}]}],
      },
    ],
    diagnostics: [{code: 'missing_repo', message: 'Repository required'}],
  });
  assert.equal(parsed.supported, true);
  assert.equal(parsed.valid, false);
  assert.equal(parsed.featureById.get('stages').effective_state, 'blocked');
  assert.equal(parsed.featureById.get('stages').reasons.length, 1);
  assert.equal(parsed.diagnostics.length, 1);
});

test('resolveMultiProviderCapabilities requires explicit provider choice without auto-selecting', () => {
  const cap = loadCapModel();
  const env = cap.parseCapabilitiesEnvelope({
    contract_version: 1,
    features: [
      {
        id: 'connector',
        effective_state: 'enabled',
        providers: [
          {id: 'github-nerv', label: 'GitHub', capabilities: ['pr.provider', 'ci.provider']},
          {id: 'gitlab-nerv', label: 'GitLab', capabilities: ['pr.provider']},
        ],
      },
    ],
  });

  const multiNoneSelected = cap.resolveMultiProviderCapabilities(env, {connector: false});
  assert.equal(multiNoneSelected.length, 0);

  const multi = cap.resolveMultiProviderCapabilities(env, {connector: true});
  assert.equal(multi.length, 1);
  assert.equal(multi[0].capability, 'pr.provider');
  assert.deepEqual(Array.from(multi[0].providers, p => p.id), ['github-nerv', 'gitlab-nerv']);

  assert.deepEqual(Array.from(cap.missingExplicitProviders(multi, {})), ['pr.provider']);
  assert.deepEqual(Array.from(cap.missingExplicitProviders(multi, {'pr.provider': 'invalid-id'})), ['pr.provider']);
  assert.deepEqual(Array.from(cap.missingExplicitProviders(multi, {'pr.provider': 'github-nerv'})), []);
});

test('evaluateStageRepositoryRequirement allows generic stages without Git and blocks software stages without repo', () => {
  const cap = loadCapModel();

  const genericOk = cap.evaluateStageRepositoryRequirement({
    stagesSelected: true,
    stageKind: 'generic',
    repoSelected: false,
    newRepos: [],
    existingRepoIds: [],
  });
  assert.equal(genericOk.blocked, false);
  assert.equal(genericOk.kind, 'generic');

  const softwareBlocked = cap.evaluateStageRepositoryRequirement({
    stagesSelected: true,
    stageKind: 'software',
    repoSelected: false,
    newRepos: [],
    existingRepoIds: [],
  });
  assert.equal(softwareBlocked.blocked, true);
  assert.equal(softwareBlocked.reasonCode, 'connect_new_repo_required');

  const softwareWithExisting = cap.evaluateStageRepositoryRequirement({
    stagesSelected: true,
    stageKind: 'software',
    repoSelected: false,
    newRepos: [],
    existingRepoIds: ['orders-service'],
    selectedRepoId: 'orders-service',
  });
  assert.equal(softwareWithExisting.blocked, false);
  assert.equal(softwareWithExisting.repoSource, 'existing');

  const softwareWithNew = cap.evaluateStageRepositoryRequirement({
    stagesSelected: true,
    stageKind: 'software',
    repoSelected: true,
    newRepos: [{id: 'my-app', path: '/tmp/my-app'}],
    existingRepoIds: [],
  });
  assert.equal(softwareWithNew.blocked, false);
  assert.equal(softwareWithNew.repoSource, 'new');
});

test('summarizeStageConditions distinguishes PR usage, PR automation, back-merge, and CI', () => {
  const cap = loadCapModel();
  const s = cap.summarizeStageConditions(
    {pr_usage: 'allowed', back_merge_mode: 'actions', ci_connector: 'github-nerv', auto_pr: true},
    {
      conditional_requires: [
        {when: 'pr_automation', requires: [{capability: 'pr.provider', version: '1'}]},
        {when: 'backmerge', requires: [{capability: 'pr.provider', version: '1'}]},
        {when: 'ci', requires: [{capability: 'ci.provider', version: '1'}]},
      ],
    }
  );
  assert.equal(s.pr_usage.active, true);
  assert.equal(s.pr_automation.active, true);
  assert.equal(s.backmerge.active, true);
  assert.equal(s.ci.active, true);
  assert.equal(s.backmerge.serverConditions.length, 1);
  assert.equal(s.ci.serverConditions.length, 1);
});

test('attachCapabilitiesToApplyPayload never sends unsupported fields to legacy servers', () => {
  const cap = loadCapModel();
  const base = {onboarding_version: 1, workspace: {workspace_id: 'team'}, stages: [{project_id: 'ops'}]};

  const legacyOut = cap.attachCapabilitiesToApplyPayload(base, {
    serverSupported: false,
    selectedModules: {stages: true},
    providerChoices: {'pr.provider': 'github-nerv'},
    stageKind: 'generic',
  });
  assert.deepEqual(legacyOut, base);
  assert.equal('provider_choices' in legacyOut, false);
  assert.equal('stage_kind' in legacyOut.stages[0], false);

  const v1Out = cap.attachCapabilitiesToApplyPayload(base, {
    serverSupported: true,
    selectedModules: {stages: true},
    providerChoices: {'pr.provider': 'github-nerv'},
    stageKind: 'generic',
  });
  assert.equal(v1Out.provider_choices['pr.provider'], 'github-nerv');
  assert.equal(v1Out.stages[0].stage_kind, 'generic');
});
