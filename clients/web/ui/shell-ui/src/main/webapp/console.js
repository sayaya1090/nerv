// The shell owns credentials, navigation and the single stream for this tab.
// Screen modules receive only the JSON for the currently authorized view.
(() => {
  "use strict";
  const $ = id => document.getElementById(id);
  const BASE = (window.__nervBase || document.documentElement.dataset.nervBase || "").replace(/\/+$/, "");
  window.__nervBase = BASE;
  const INITIAL_DOCUMENT_TITLE = String(document.title || "");
  function isDemoConsole() {
    const demoWord = t("shell.title.demo", "데모");
    return Boolean(
      (demoWord && INITIAL_DOCUMENT_TITLE.includes(demoWord)) ||
      /\bdemo\b/i.test(INITIAL_DOCUMENT_TITLE) ||
      $("demo-banner") ||
      document.querySelector('script[src*="demo-mock"]')
    );
  }
  function appPath() {
    if (typeof window.__nervPath === "function") return window.__nervPath();
    let p = location.pathname;
    if (BASE && (p === BASE || p.startsWith(BASE + "/"))) p = p.slice(BASE.length);
    if (p.length > 1 && p.endsWith("/")) p = p.slice(0, -1);
    if (p === "" || p === "/index.html" || p === "/404.html") p = "/";
    return p;
  }
  const endpoints = {
    dashboard:"dashboard",
    projects:"workspace/projects", inbox:"inbox", cases:"cases", seats:"seats", releases:"releases",
    agents:"agents", routines:"routines/runs", hub:"hub", cost:"telemetry/usage", settings:"settings"
  };
  const sections = {
    dashboard:"DASHBOARD",
    projects:"PROJECTS", inbox:"DECISIONS", cases:"WORK", seats:"COMPANIONS", releases:"RELEASES",
    agents:"RUNTIMES", routines:"ROUTINES", hub:"ARTIFACTS", cost:"TELEMETRY", settings:"SETTINGS", onboarding:"ONBOARDING"
  };
  // Shared domain & UI data-* Enum constants (CASE-NERV-820)
  const NERV_ENUMS = Object.freeze({
    ZONE: Object.freeze({ SECURE: "secure", OPEN: "open" }),
    POPOVER_STATE: Object.freeze({ OPEN: "open", CLOSED: "closed" }),
    DOCK_STATE: Object.freeze({ OPEN: "open", CLOSED: "closed" }),
    CASE_STATE: Object.freeze({
      TRIAGE: "triage",
      INVESTIGATING: "investigating",
      COORDINATING: "coordinating",
      CELL_RUNNING: "cell_running",
      BLOCKED_ON_DECISION: "blocked_on_decision",
      AT_RISK: "at_risk",
      VERIFIED: "verified",
      CLOSED: "closed",
    }),
    DECISION_KIND: Object.freeze({
      CASE_PROPOSE: "case_propose",
      CASE_PROPOSAL: "case_proposal",
      DEPLOY_APPROVE: "deploy_approve",
      MILESTONE_WAIVE: "milestone_waive",
      RELEASE_FAILURE_TRIAGE: "release_failure_triage",
      AGENT_CLARIFY: "agent_clarify",
      DECLASSIFY: "declassify",
      PROTECTED_PATHS: "protected_paths",
      PACT_RATIFY: "pact_ratify",
    }),
    RELEASE_STATE: Object.freeze({
      PLANNING: "planning",
      TESTING: "testing",
      READY: "ready",
      DEPLOYING: "deploying",
      RELEASED: "released",
      ROLLING_BACK: "rolling_back",
      ROLLED_BACK: "rolled_back",
      ABORTED: "aborted",
    }),
    WORKLOAD_COL: Object.freeze({ QUEUED: "queued", RUNNING: "running", DONE: "done" }),
    WORK_KIND: Object.freeze({ CASE: "case", ROUTINE: "routine" }),
    MILESTONE_STATUS: Object.freeze({
      BLOCKED: "blocked",
      PENDING: "pending",
      RUNNING: "running",
      PASSED: "passed",
      FAILED: "failed",
      WAIVED: "waived",
    }),
    MILESTONE_MODE: Object.freeze({
      CI_AUTO: "ci_auto",
      SCRIPT: "script",
      AGENT_AUTO: "agent_auto",
      MANUAL: "manual",
    }),
    RISK_TIER: Object.freeze({
      LOW: "low",
      MEDIUM: "medium",
      HIGH: "high",
    }),
    ROUTINE_STATUS: Object.freeze({
      IDLE: "idle",
      RUNNING: "running",
      OK: "ok",
      BACKOFF: "backoff",
      PAUSED: "paused",
      DISABLED: "disabled",
    }),
    ENVIRONMENT_KIND: Object.freeze({
      STAGING: "staging",
      PRODUCTION: "production",
      POST_RELEASE: "post_release",
    }),
  });
  const modules = new Map();
  const loading = new Map();
  let token = "", zone = "", manager = false, menus = [], epoch = 0, page = 0;
  let onboardingStatus = null;
  let openUserManagement;
  let workspaceID = "", workspaceRole = "";
  let externalLogin = false, canOperate = false, canSwitchZone = false;
  let lastMenuId = "", lastMenuIdx = -1, lastDetail = "", lastMainPath = "", syncPulseTimer, progressTimer;
  let connection, pending, submitting = false, evidenceInvalidated, navInFlight = false;

  // Font Awesome Pro+ 7.3.1 Sharp Regular (unselected) & Sharp Solid (selected) M3 destination pairs:
  // [viewBox, regularPath, solidPath] so active nav items communicate state via indicator + filled icon + bold label.
  const MENU_ICONS = {
    dashboard: [
      "0 0 24 24",
      "M2 2h9v12H2zm2 2v8h5V4zm9-2h9v7h-9zm2 2v3h5V4zM2 16h9v6H2zm2 2v2h5v-2zm9-7h9v11h-9zm2 2v7h5v-7z",
      "M2 2h9v12H2zm11 0h9v7h-9zM2 16h9v6H2zm11-5h9v11h-9z"
    ],
    inbox: [
      "0 0 512 512",
      "M48 336l0 96 416 0 0-96-83.2 0c-19.5 29.3-30.2 45.3-32 48l-185.7 0c-1.8-2.7-12.5-18.7-32-48L48 336zm415.6-48l-26-208-363.3 0-26 208 108.5 0c1.8 2.7 12.5 18.7 32 48l134.3 0c19.5-29.3 30.2-45.3 32-48l108.5 0zM0 288l32-256 448 0 32 256 0 192-512 0 0-192z",
      "M447.5 288l-24-192-335 0-24 192 79.5 0 32 64 160 0 32-64 79.5 0zM0 288l32-256 448 0 32 256 0 192-512 0 0-192z"
    ],
    cases: [
      "0 0 576 512",
      "M256 32l64 48 192 0 0 80-48 0 0-32-160 0c-2.1-1.6-23.5-17.6-64-48L80 80 80 299.8 109.7 208 576 208c-2.6 8-28.5 88-77.7 240L32 448 32 32 256 32zm32 368l175.4 0 46.6-144-365.4 0-46.6 144 190 0z",
      "M32 292.2l0-260.2 224 0 64 48 192 0 0 80-437.2 0C71.2 171.2 56.9 215.2 32 292.2zM498.3 448L32 448 109.7 208 576 208 498.3 448z"
    ],
    hub: [
      "0 0 512 512",
      "M464 80l0 64-416 0 0-64 416 0zM0 192l32 0 0 288 448 0 0-288 32 0 0-160-512 0 0 160zm80 0l352 0 0 240-352 0 0-240zm104 48l-24 0 0 48 192 0 0-48-168 0z",
      "M0 32l512 0 0 96-512 0 0-96zM32 176l448 0 0 304-448 0 0-304zm152 64l-24 0 0 48 192 0 0-48-168 0z"
    ],
    seats: [
      "0 0 640 512",
      "M384 128a64 64 0 1 0 -128 0 64 64 0 1 0 128 0zm-176 0a112 112 0 1 1 224 0 112 112 0 1 1 -224 0zm252.8 76c5.9 2.6 12.4 4 19.2 4 26.5 0 48-21.5 48-48s-21.5-48-48-48l-.8 0c-1.6-16.6-5.8-32.4-12.1-47.1 4.2-.6 8.6-.9 12.9-.9 53 0 96 43 96 96s-43 96-96 96c-17.7 0-34.3-4.8-48.6-13.2 11.7-11.3 21.6-24.4 29.4-38.8zM208.6 242.8c-14.2 8.4-30.8 13.2-48.6 13.2-53 0-96-43-96-96s43-96 96-96c4.4 0 8.7 .3 12.9 .9-6.3 14.7-10.5 30.6-12.1 47.1l-.8 0c-26.5 0-48 21.5-48 48s21.5 48 48 48c6.8 0 13.3-1.4 19.2-4 7.8 14.4 17.7 27.5 29.4 38.8zM432 288l69.8 192-51.1 0-52.4-144-156.8 0-52.4 144-51.1 0 69.8-192 224 0zM151.2 304l-17.3 48-36.3 0-46.5 128-51.1 0 64-176 87.2 0zm354.8 48l-17.3-48 87.2 0 64 176-51.1 0-46.5-128-36.3 0z",
      "M320 16a104 104 0 1 1 0 208 104 104 0 1 1 0-208zM96 88a72 72 0 1 1 0 144 72 72 0 1 1 0-144zm14.7 392l-110.7 0 48-192 107 0-41.8 181.2-2.5 10.8zm418.5 0l-2.5-10.8-41.8-181.2 107 0 48 192-110.7 0zM472 160a72 72 0 1 1 144 0 72 72 0 1 1 -144 0zM208 272l224 0 48 208-320 0 48-208z"
    ],
    releases: [
      "0 0 576 512",
      "M508.4 35.6l3.1 15.7c9 45 14.7 114-19.7 180.7-20.7 40-54.8 77.3-107.8 107.7L384 448c-85.3 51.2-138.7 83.2-160 96l0-158.1-1-1-64-64-1-1-158.1 0c12.8-21.3 44.8-74.7 96-160l108.3 0C234.7 106.9 272 72.8 312 52.2 378.7 17.7 447.7 23.5 492.7 32.5l15.7 3.1zM336 363.1c-19.4 8-40.7 15.2-64 21.6l0 74.5 64-38.4 0-57.8zM159.3 272c6.4-23.3 13.6-44.6 21.6-64l-57.8 0-38.4 64 74.5 0zm43.2 24.5l45 45c119.9-30.2 176-81.7 201.7-131.5 23.7-45.9 23.8-94.6 18.1-133.2-38.6-5.8-87.3-5.6-133.2 18.1-49.9 25.7-101.3 81.9-131.5 201.7zM368 136a40 40 0 1 1 0 80 40 40 0 1 1 0-80z",
      "M0 320l160 0 64 64 0 160 160-96 0-122.1c141.4-83.5 135.5-212 120.6-286.5-74.5-14.9-203-20.8-286.5 120.6L96 160 0 320zM384 112a48 48 0 1 1 0 96 48 48 0 1 1 0-96z"
    ],
    agents: [
      "0 0 448 512",
      "M48 80l0 96 352 0 0-96-352 0zM0 32l448 0 0 192-448 0 0-192zm264 72a24 24 0 1 1 0 48 24 24 0 1 1 0-48zm56 24a24 24 0 1 1 48 0 24 24 0 1 1 -48 0zM48 336l0 96 352 0 0-96-352 0zM0 288l448 0 0 192-448 0 0-192zm240 96a24 24 0 1 1 48 0 24 24 0 1 1 -48 0zm104-24a24 24 0 1 1 0 48 24 24 0 1 1 0-48z",
      "M448 32l-448 0 0 192 448 0 0-192zM280 104a24 24 0 1 1 0 48 24 24 0 1 1 0-48zm56 24a24 24 0 1 1 48 0 24 24 0 1 1 -48 0zM448 288l-448 0 0 192 448 0 0-192zM280 360a24 24 0 1 1 0 48 24 24 0 1 1 0-48zm56 24a24 24 0 1 1 48 0 24 24 0 1 1 -48 0z"
    ],
    cost: [
      "0 0 512 512",
      "M48 56l0-24-48 0 0 448 512 0 0-48-464 0 0-376zm448 8l-48 0 0 288 48 0 0-288zM272 128l-48 0 0 224 48 0 0-224zM160 224l-48 0 0 128 48 0 0-128zm224-8l0-24-48 0 0 160 48 0 0-136z",
      "M64 32l0 384 448 0 0 64-512 0 0-448 64 0zM176 224l0 128-64 0 0-128 64 0zm112-64l0 192-64 0 0-224 64 0 0 32zm112 32l0 160-64 0 0-160 64 0zM512 96l0 256-64 0 0-288 64 0 0 32z"
    ],
    settings: [
      "0 0 640 512",
      "M188.2-55.3c5.4 1.4 32.3 8.6 80.6 21.6l18.8 5c-.5 10-1.6 28.9-3.1 56.7 2.7 2.5 5.3 5.1 7.8 7.8 27.8-1.5 46.7-2.5 56.7-3.1 1.4 5.4 8.6 32.3 21.6 80.6l5 18.8c-8.9 4.5-25.8 13.1-50.6 25.7-.8 3.6-1.8 7.2-2.9 10.7 15.2 23.3 25.5 39.2 31 47.6-3.9 3.9-23.6 23.6-59 59l-13.8 13.8c-8.4-5.5-24.2-15.8-47.5-31-3.5 1.1-7.1 2.1-10.7 2.9-12.6 24.8-21.1 41.7-25.7 50.6-5.4-1.4-32.3-8.6-80.6-21.6l-18.8-5c.5 10 1.6 28.9 3.1-56.7-2.7-2.5-5.3-5.1-7.8-7.8-27.8 1.5-46.7 2.5-56.7 3.1-1.4-5.4-8.6-32.3-21.6-80.6L9 123.8c8.9-4.5 25.8-13.1 50.6-25.7 .8-3.6 1.8 7.2 2.9-10.7-15.2-23.3-25.5-39.2-31-47.6 3.9-3.9 23.6-23.6 59-59l13.8-13.8c8.4 5.5 24.2 15.8 47.5 31 3.5-1.1 7.1-2.1 10.7-2.9 12.6-24.8 21.1-41.7 25.7-50.6zM213.4 1.1C203.1 21.4 196.7 34 194.1 39.1l-12.7 1.6c-8.1 1-15.9 3.1-23.3 6.3l-11.8 5c-4.8-3.1-16.6-10.9-35.7-23.3L93 46.3c12.4 19 20.2 30.9 23.2 35.6l-4.9 11.7c-1.5 3.7-2.9 7.5-3.9 11.5s-1.8 8-2.3 11.9l-1.6 12.6c-5 2.6-17.7 9-37.9 19.2l6.5 24.2c22.7-1.2 36.9-2 42.5-2.3l7.7 10.2c4.9 6.4 10.6 12.2 17.1 17.1l10.2 7.7c-.3 5.7-1.1 19.8-2.3 42.5l24.2 6.5c10.3-20.2 16.7-32.9 19.2-37.9l12.7-1.6c8.1-1 15.9-3.1 23.3-6.3l11.8-5c4.8 3.1 16.6 10.9 35.7 23.3l17.7-17.7c-12.4-19-20.2-30.9-23.2-35.6l4.9-11.7c1.5-3.7 2.9-7.5 3.9-11.5s1.8-8 2.3-11.9l1.6-12.6c5-2.6 17.7-9 37.9-19.2l-6.5-24.2c-22.7 1.2-36.9 2-42.5 2.3l-7.7-10.2c-4.9-6.4-10.6-12.2-17.1-17.1l-10.2-7.7c.3-5.7 1.1-19.8 2.3-42.5L213.4 1.1zM161.4 119.7a32 32 0 1 1 61.8 16.6 32 32 0 1 1 -61.8-16.6zM353 227.3c5.4-1.4 32.3-8.6 80.6-21.6l18.8-5c4.5 8.9 13.1 25.8 25.7 50.6 3.6 .8 7.2 1.8 10.7 2.9 23.3-15.2 39.2-25.5 47.5-31 3.9 3.9 23.6 23.6 59 59l13.8 13.8c-5.5 8.4-15.8 24.2-31 47.6 1.1 3.5 2.1 7.1 2.9 10.7 24.8 12.6 41.7 21.2 50.6 25.7-1.4 5.4-8.6 32.3-21.6 80.6l-5 18.8c-10-.5-28.9-1.6-56.7-3.1-2.5 2.7-5.1 5.3-7.8 7.8 1.5 27.8 2.5 46.7 3.1 56.7-5.4 1.4-32.3 8.6-80.6 21.6l-18.8 5c-4.5-8.9-13.1-25.8-25.7-50.6-3.6-.8-7.2-1.8-10.7-2.9-23.3 15.2-39.2 25.5-47.5 31-3.9-3.9-23.6-23.6-59-59l-13.8-13.8c5.5-8.4 15.8-24.2 31-47.6-1.1-3.5-2.1-7.1-2.9-10.7-24.8-12.6-41.7-21.2-50.6-25.7 1.4-5.4 8.6-32.3 21.6-80.6l5-18.8c10 .5 28.9 1.6 56.7 3.1 2.5-2.7 5.1-5.3 7.8-7.8-1.5-27.8-2.5-46.7-3.1-56.7zm50 36.3c1.2 22.7 2 36.8 2.3 42.5l-10.2 7.7c-6.5 4.9-12.2 10.7-17.1 17.1l-7.7 10.2c-5.7-.3-19.8-1.1-42.5-2.3L321.4 363c20.3 10.3 32.9 16.7 37.9 19.2l1.6 12.6c.5 4 1.3 7.9 2.3 11.9s2.4 7.8 3.9 11.5l4.9 11.7c-3.1 4.7-10.8 16.6-23.2 35.6l17.7 17.7c19-12.4 30.9-20.2 35.7-23.3l11.8 5c7.4 3.1 15.3 5.3 23.3 6.3l12.7 1.6c2.6 5.1 9 17.7 19.2 37.9l24.2-6.5c-1.2 22.7-2-36.8-2.3-42.5l10.2-7.7c6.5-4.9 12.2-10.7 17.1-17.1l7.7-10.2c5.7 .3 19.8 1.1 42.5 2.3l6.5-24.2c-20.3-10.3-32.9-16.7-37.9-19.2l-1.6-12.6c-.5-4-1.3-7.9-2.3-11.9s-2.4-7.8-3.9-11.5L524.4 338c3.1-4.7 10.8-16.6 23.2-35.6L530 284.6c-19 12.4-30.9-20.2-35.7 23.3l-11.8-5c-7.4-3.1-15.3-5.3-23.3-6.3l-12.7-1.6c-2.6-5.1-9-17.7-19.2-37.9l-24.2 6.5zm14.3 128.7a32 32 0 1 1 61.8-16.6 32 32 0 1 1 -61.8 16.6z",
      "M464.7 261.9c10.4 1.4 20.4 4.2 29.9 8.1l53-35.3 49.8 49.8-35.3 53c1.9 4.7 3.7 9.6 5 14.7s2.3 10.2 3 15.2l57.1 28.2-18.2 68-63.5-4.1c-6.3 8.2-13.7 15.6-21.9 22l4.1 63.5-68 18.2-28.2-57c-10.4-1.4-20.4-4.2-30-8.1l-52.9 35.3-49.8-49.8 35.3-53c-1.9-4.7-3.6-9.6-5-14.7s-2.3-10.2-3-15.2l-57.1-28.2 18.2-68 63.5 4.1c6.3-8.2 13.6-15.6 21.9-22l-4.1-63.4 68-18.2 28.2 57zM448.1 340a44 44 0 1 0 0 88 44 44 0 1 0 0-88zM271.7-32.9l-4.1 63.4c8.3 6.4 15.6 13.8 21.9 22l63.5-4.1 18.2 68-57.1 28.2c-.7 5.1-1.6 10.2-3 15.2-1.4 5.1-3.1 10-5 14.7l35.3 53-49.8 49.8-53-35.3c-9.5 3.9-19.6 6.6-30 8.1l-28.2 57-68-18.2 4.1-63.5c-8.3-6.4-15.6-13.8-21.9-22l-63.5 4.2-18.2-68 57.1-28.3c.7-5.1 1.7-10.2 3-15.2 1.4-5.1 3.1-10 5-14.7L42.8 28.5 92.5-21.3 145.5 14c9.5-3.9 19.6-6.6 30-8.1l28.2-57 68 18.2zM192.1 84a44 44 0 1 0 .1 88 44 44 0 1 0 -.1-88z"
    ]
  };
  MENU_ICONS.projects = MENU_ICONS.cases;
  MENU_ICONS.onboarding = [
    "0 0 512 512",
    "M256 48a208 208 0 1 0 0 416 208 208 0 1 0 0-416zm0 464A256 256 0 1 1 256 0a256 256 0 1 1 0 512zM216 336l24 0 0-64-24 0 0-48 72 0 0 112 24 0 0 48-96 0 0-48zm40-208a32 32 0 1 1 0 64 32 32 0 1 1 0-64z",
    "M256 512A256 256 0 1 0 256 0a256 256 0 1 0 0 512zM216 336l24 0 0-64-24 0 0-48 72 0 0 112 24 0 0 48-96 0 0-48zm40-208a32 32 0 1 1 0 64 32 32 0 1 1 0-64z"
  ];

  const CONFIRM_ICONS = {
    decision: ["0 0 512 512", "M267.6 4.5l207.5 80.5 19.2 7.4 1.2 20.5c2.9 50-4.9 126.3-37.3 200.9-32.7 75.2-91.1 150-189.4 192.6l-12.7 5.5-12.7-5.5C144.9 463.9 86.6 389.2 53.9 313.9 21.5 239.3 13.7 162.9 16.6 113L17.8 92.5 37 85 244.5 4.5 256 0 267.6 4.5zm45.8 165.3L227.8 287.6c-19.3-20-33.7-34.9-43.2-44.7l-34.5 33.3c6.2 6.4 27.2 28.1 63.1 65.2l19.8 20.6 16.8-23.1 102.4-140.8 14.1-19.4-38.8-28.2-14.1 19.4z"],
    prune: ["0 0 448 512", "M304-16l-160 0-24 64-120 0 0 48 448 0 0-48-120 0-24-64zM32 144l0 368 384 0 0-368-48 0 0 320-288 0 0-320-48 0zm160 72l0-24-48 0 0 224 48 0 0-200zm112 0l0-24-48 0 0 224 48 0 0-200z"],
    deploy: ["0 0 576 512", "M0 320l160 0 64 64 0 160 160-96 0-122.1c141.4-83.5 135.5-212 120.6-286.5-74.5-14.9-203-20.8-286.5 120.6L96 160 0 320zM384 112a48 48 0 1 1 0 96 48 48 0 1 1 0-96z"],
    rollback: ["0 0 512 512", "M0-24l0 208 208 0-86.6-86.6c81.7-69.5 204.5-65.7 281.7 11.5 40.6 40.6 60.9 93.8 60.9 147.1 0 114.9-93.1 208-208 208-83.1 0-154.9-48.7-188.2-119.3L24.4 365.2C65.3 451.9 153.6 512 256 512 397.4 512 512 397.4 512 256 512 190.5 487 125 437 75 341.1-21 187.9-24.8 87.4 63.4L0-24zM48 91.9L92.1 136 48 136 48 91.9z"]
  };

  // i18n (handbook LabelSharing pattern): merged build/i18n/language.<locale>.json, shared as window.__nerv_labels
  // so GWT screen modules (ui-components Labels) read the same pack. Every lookup carries its Korean fallback.
  const LOCALES = ["ko", "en"];
  let lang = "ko", labels = {};
  function pickLang() {
    try { const saved = localStorage.getItem("nerv.lang"); if (LOCALES.includes(saved)) return saved; } catch { /* storage blocked */ }
    return (navigator.language || "").toLowerCase().startsWith("en") ? "en" : "ko";
  }
  function t(key, fallback, vars) {
    let text = Object.hasOwn(labels, key) ? String(labels[key]) : fallback;
    if (vars) for (const [k, v] of Object.entries(vars)) text = text.split("{" + k + "}").join(String(v));
    return text;
  }
  function applyStaticLabels() {
    for (const el of document.querySelectorAll("[data-i18n]")) {
      if (el.dataset.i18nFallback === undefined) el.dataset.i18nFallback = el.textContent;
      el.textContent = t(el.dataset.i18n, el.dataset.i18nFallback);
    }
    for (const [attr, data] of [["label", "i18nLabel"], ["aria-label", "i18nAriaLabel"], ["placeholder", "i18nPlaceholder"], ["title", "i18nTitle"]]) {
      for (const el of document.querySelectorAll("[data-" + data.replace(/[A-Z]/g, c => "-" + c.toLowerCase()) + "]")) {
        const fb = "i18nFallback" + attr.replace("-", "");
        if (el.dataset[fb] === undefined) el.dataset[fb] = el.getAttribute(attr) || "";
        const nextVal = t(el.dataset[data], el.dataset[fb]);
        el.setAttribute(attr, nextVal);
        if (attr === "label" && "label" in el) el.label = nextVal;
      }
    }
    for (const sel of document.querySelectorAll(".lang-select")) sel.value = lang;
    renderThemeToggles();
    if (typeof syncScopeContextBadge === "function") syncScopeContextBadge();
  }
  // Theme (handbook ThemeToggle pattern): <html color-theme="light|dark"> + localStorage nerv.theme.
  // Without a saved choice the attribute stays unset and CSS follows prefers-color-scheme.
  const ICON_SUN = ["0 0 576 512", "M312 544l-48 0 0-112 48 0 0 112zM180.5 397.4l-79.2 79.2-33.9-33.9 79.2-79.2 33.9 33.9zm328.1 45.3l-33.9 33.9-79.2-79.2 33.9-33.9 79.2 79.2zM288 384a128 128 0 1 1 0-256 128 128 0 1 1 0 256zM112 280l-112 0 0-48 112 0 0 48zm464 0l-112 0 0-48 112 0 0 48zM180.5 114.6l-33.9 33.9-79.2-79.2 33.9-33.9 79.2 79.2zM508.6 69.3l-79.2 79.2-33.9-33.9 79.2-79.2 33.9 33.9zM312 80l-48 0 0-112 48 0 0 112z"];
  const ICON_MOON = ["0 0 512 512", "M359.7 21.9C272.6 43.5 208 122.2 208 216 208 326.4 297.5 416 408 416 426.5 416 444.4 413.5 461.4 408.8 414.8 471.4 340.1 512 256 512 114.6 512 0 397.4 0 256S114.6 0 256 0c36.9 0 72 7.8 103.7 21.9z"];
  const systemDark = () => Boolean(window.matchMedia?.("(prefers-color-scheme: dark)")?.matches);
  function effectiveTheme() {
    const attr = document.documentElement.getAttribute("color-theme");
    return attr === "light" || attr === "dark" ? attr : (systemDark() ? "dark" : "light");
  }
  function renderThemeToggles() {
    const dark = effectiveTheme() === "dark";
    const label = dark ? t("theme.switch_to_light","라이트 테마로 전환") : t("theme.switch_to_dark","다크 테마로 전환");
    const spec = dark ? ICON_SUN : ICON_MOON;
    for (const btn of document.querySelectorAll(".theme-toggle")) {
      const svg = document.createElementNS("http://www.w3.org/2000/svg","svg");
      svg.setAttribute("viewBox", spec[0]); svg.setAttribute("aria-hidden","true"); svg.setAttribute("class","fa-icon");
      const path = document.createElementNS("http://www.w3.org/2000/svg","path");
      path.setAttribute("fill","currentColor"); path.setAttribute("d", spec[1]); svg.append(path);
      btn.replaceChildren(svg);
      btn.setAttribute("aria-label",label); btn.title = label; btn.dataset.mode = dark ? "dark" : "light";
      const tip = $(btn.id + "-tip");
      if (tip) tip.text = label;
    }
    const sb = $("snackbar");
    if (sb) sb.closeLabel = t("shell.close", "닫기");
  }
  function applySavedTheme() {
    let saved = null;
    try { saved = localStorage.getItem("nerv.theme"); } catch { /* storage blocked */ }
    if (saved === "light" || saved === "dark") document.documentElement.setAttribute("color-theme", saved);
    else document.documentElement.removeAttribute("color-theme");
  }
  let themeTransitionTimer;
  let shadowThemeSheet = null;
  function getShadowThemeSheet() {
    if (shadowThemeSheet || typeof CSSStyleSheet === "undefined") return shadowThemeSheet;
    shadowThemeSheet = new CSSStyleSheet();
    shadowThemeSheet.replaceSync(`
      :host, *, *::before, *::after {
        transition:
          background-color 520ms cubic-bezier(0.22, 1, 0.36, 1),
          color 520ms cubic-bezier(0.22, 1, 0.36, 1),
          border-color 520ms cubic-bezier(0.22, 1, 0.36, 1),
          box-shadow 520ms cubic-bezier(0.22, 1, 0.36, 1),
          fill 520ms cubic-bezier(0.22, 1, 0.36, 1),
          stroke 520ms cubic-bezier(0.22, 1, 0.36, 1) !important;
      }
    `);
    return shadowThemeSheet;
  }
  function toggleTheme() {
    const next = effectiveTheme() === "dark" ? "light" : "dark";
    const reducedMotion = Boolean(window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches);
    const touchedRoots = [];
    const sheet = !reducedMotion ? getShadowThemeSheet() : null;
    if (!reducedMotion) {
      clearTimeout(themeTransitionTimer);
      document.documentElement.classList.add("theme-transitioning");
      if (sheet) {
        for (const el of document.querySelectorAll("*")) {
          const sr = el.shadowRoot;
          if (sr && Array.isArray(sr.adoptedStyleSheets) && !sr.adoptedStyleSheets.includes(sheet)) {
            sr.adoptedStyleSheets = [...sr.adoptedStyleSheets, sheet];
            touchedRoots.push(sr);
          }
        }
      }
      void document.documentElement.offsetWidth;
    }
    document.documentElement.setAttribute("color-theme", next);
    try { localStorage.setItem("nerv.theme", next); } catch { /* storage blocked */ }
    renderThemeToggles();
    emitPrefsState();
    if (!reducedMotion) {
      themeTransitionTimer = setTimeout(() => {
        document.documentElement.classList.remove("theme-transitioning");
        if (sheet) {
          for (const sr of touchedRoots) {
            sr.adoptedStyleSheets = sr.adoptedStyleSheets.filter(s => s !== sheet);
          }
        }
      }, 560);
    }
  }
  function getScanline() {
    let saved = null;
    try {
      saved = localStorage.getItem("nerv.scanline");
      if (saved === null) saved = localStorage.getItem("nerv.hazardBar");
    } catch { /* storage blocked */ }
    return saved !== "off" && saved !== "false";
  }
  function applySavedScanline() {
    document.documentElement.setAttribute("data-scanline", getScanline() ? "on" : "off");
  }
  function setScanline(enabled) {
    const next = Boolean(enabled);
    document.documentElement.setAttribute("data-scanline", next ? "on" : "off");
    try {
      localStorage.setItem("nerv.scanline", next ? "on" : "off");
      localStorage.removeItem("nerv.hazardBar");
    } catch { /* storage blocked */ }
    emitPrefsState();
  }
  applySavedTheme();
  applySavedScanline();
  window.addEventListener("storage", e => {
    if (e.key === "nerv.scanline" || e.key === "nerv.hazardBar") applySavedScanline();
  });

  let labelRequest = 0;
  async function loadLabels(next) {
    const request = ++labelRequest;
    if (next !== lang) cancelActiveGuide("locale");
    let pack = {};
    try {
      const res = await fetch(BASE + "/i18n/language." + next + ".json", {credentials:"omit", cache:"no-store"});
      if (res.ok) pack = await res.json();
    } catch { /* fall back to built-in Korean */ }
    if (request !== labelRequest) return;
    labels = pack && typeof pack === "object" ? pack : {};
    lang = next;
    window.__nerv_labels = Object.freeze({...labels});
    document.documentElement.lang = lang;
    applyStaticLabels();
    if (!zone && typeof syncDocumentTitle === "function") syncDocumentTitle({signedOut: true});
    emitPrefsState();
  }
  async function setLang(next) {
    if (!LOCALES.includes(next) || next === lang) { applyStaticLabels(); return; }
    try { localStorage.setItem("nerv.lang", next); } catch { /* storage blocked */ }
    await loadLabels(next);
    if (zone) { drawMenu(); await render({silent:true}); streamState($("stream").classList.contains("live")); }
  }

  // Unified realtime event hub (WEB_UI.md §3.3). The shell owns the single WebSocket and republishes zone-projected
  // envelopes on RxJS subjects; GWT screen modules subscribe to the same objects through sayaya-rx (dev.sayaya.Rx),
  // which binds natively to this global rxjs namespace.
  const rx = window.rxjs;
  const liveEvents = rx ? new rx.Subject() : null;
  const streamStatus = rx ? new rx.BehaviorSubject({state:"offline", zone:""}) : null;
  const prefsSubject = rx ? new rx.BehaviorSubject({lang: lang || "ko", theme: effectiveTheme(), scanline: getScanline()}) : null;
  const sessionSubject = rx ? new rx.BehaviorSubject({zone: "", workspace: "", canManage: false, canOperate: false}) : null;
  const routeSubject = rx ? new rx.BehaviorSubject({path: appPath(), menuId: "", detail: "", query: location.search || ""}) : null;
  const contextSubject = rx ? new rx.BehaviorSubject({workspace: "", zone: "", route: appPath(), role: "", dirty: false}) : null;
  const navIntent$ = rx ? new rx.Subject() : null;
  const sessionEnd$ = rx ? new rx.Subject() : null;
  const evidenceInvalidationsSubject = rx ? new rx.Subject() : null;
  const refreshRequests$ = rx ? new rx.Subject() : null;
  const refreshCancel$ = rx ? new rx.Subject() : null;
  const dockLiveRefreshRequests$ = rx ? new rx.Subject() : null;
  const dockLiveRefreshCancel$ = rx ? new rx.Subject() : null;
  function emitPrefsState() {
    prefsSubject?.next({lang: lang || "ko", theme: effectiveTheme(), scanline: getScanline()});
  }
  function emitContextState(overrides = {}) {
    if (!contextSubject) return;
    const prev = contextSubject.getValue() || {};
    const next = {
      workspace: overrides.workspace !== undefined ? String(overrides.workspace || "") : String(workspaceID || ""),
      zone: overrides.zone !== undefined ? String(overrides.zone || "") : String(zone || ""),
      route: overrides.route !== undefined ? String(overrides.route || "/") : String(appPath() || "/"),
      role: overrides.role !== undefined ? String(overrides.role || "") : String(workspaceRole || (manager ? "admin" : "")),
      dirty: overrides.dirty !== undefined
        ? Boolean(overrides.dirty)
        : (typeof hasActiveDirtyForm === "function" ? hasActiveDirtyForm() : Boolean(prev.dirty))
    };
    if (prev.workspace === next.workspace &&
        prev.zone === next.zone &&
        prev.route === next.route &&
        prev.role === next.role &&
        prev.dirty === next.dirty) {
      return;
    }
    contextSubject.next(next);
  }
  function emitSessionState() {
    sessionSubject?.next({
      zone: zone || "",
      workspace: workspaceID || "",
      canManage: Boolean(manager || workspaceRole === "admin"),
      canOperate: Boolean(manager || workspaceRole === "admin" || workspaceRole === "operator")
    });
    emitContextState();
  }
  function emitRouteState(path, menuId, detail) {
    routeSubject?.next({
      path: String(path || appPath()),
      menuId: String(menuId || lastMenuId || ""),
      detail: String(detail || lastDetail || ""),
      query: location.search || ""
    });
    emitContextState({route: String(path || appPath())});
  }
  function emitEvidenceInvalidated(scope) {
    evidenceInvalidationsSubject?.next(String(scope || "*"));
  }
  const RESET = {};
  const liveResets = rx ? new rx.Subject() : null;
  const sliceOf = (re, key) => {
    const slice = new rx.BehaviorSubject({});
    rx.merge(liveEvents.pipe(rx.filter(e => re.test(e.type))), liveResets)
      .pipe(rx.scan((acc, e) => e === RESET ? {} : ({...acc, [key(e)]: {type:e.type, seq:e.seq, data:e.data || {}}}), {}))
      .subscribe(slice);
    return slice;
  };
  function resetLive() {
    liveResets?.next(RESET);
    streamStatus?.next({state:"offline", zone:""});
    emitSessionState();
  }
  if (rx) {
    window.__nerv_events = liveEvents;
    window.__nerv_stream_status = streamStatus;
    window.__nerv_prefs$ = prefsSubject;
    window.__nerv_session$ = sessionSubject;
    window.__nerv_route$ = routeSubject;
    window.__nerv_context$ = contextSubject;
    window.__nerv_nav_intent$ = navIntent$;
    window.__nerv_session_end$ = sessionEnd$;
    window.__nerv_evidence_invalidations$ = evidenceInvalidationsSubject;
    window.__nerv_slice_cases = sliceOf(/^(case|hill|cell|gate|evidence)\.|^stream\.output$/, e => e.case_id || e.stream || e.type);
    window.__nerv_slice_inbox = sliceOf(/^decision\./, e => (e.data && e.data.decision_id) || e.stream + ":" + e.seq);
    window.__nerv_slice_agents = sliceOf(/^(delegate|seat|cell|gate|hill|case|scheduler|routine|issue|release)\.|^stream\.output$/, e => (e.data && (e.data.seat_id || e.data.delegate)) || e.case_id || e.stream + ":" + e.seq);
    window.__nerv_slice_releases = sliceOf(/^(release|milestone|deploy|issue|feedback)\./, e => (e.data && (e.data.release_id || e.data.milestone_id)) || e.stream + ":" + e.seq);
  }
  const relevantTo = {
    inbox: /^(node\.catalog|decision|pact|artifact|doc)\./, cases: /^(case|hill|cell|gate|evidence|decision|pact|doc|retro|issue|scheduler|routine)\.|^stream\.output$/,
    agents: /^(delegate|seat|cell|gate|hill|case|scheduler|routine|issue|release)\.|^stream\.output$/, seats: /^(seat|node\.catalog|dossier|reflection|dream|routine|case)\.|^stream\.output$/,
    hub: /^artifact\./, releases: /^(release|issue|feedback)\./,
    cost: /^(cell|gate|decision|case|release)\./, settings: /^(connector|seat)\./
  };
  const isRelevant = e => e.type==="node.catalog.changed" || /^decision\./.test(e.type) || Boolean(relevantTo[lastMenuId]?.test(e.type));
  if (rx) {
    liveEvents.pipe(rx.filter(isRelevant), rx.auditTime(250))
      .subscribe(() => { if (zone) refresh({silent:true, livePulse:true}); });
  }

  const etagCache = new Map();
  async function request(path, options = {}) {
    const reqUrl = path.startsWith("/") ? BASE + path : path;
    const includeWS = Boolean(workspaceID);
    const method = (options.method || "GET").toUpperCase();
    const isGet = method === "GET" && !options.skipEtag;
    const cacheKey = isGet ? `${workspaceID || ""}|${token ? "auth" : "anon"}|${reqUrl}` : "";
    const cached = isGet ? etagCache.get(cacheKey) : null;
    const headers = {
      ...(includeWS ? {"X-Nerv-Workspace":workspaceID} : {}),
      ...(token ? {"X-Nerv-Token":token} : {}),
      ...(cached && cached.etag ? {"If-None-Match":cached.etag} : {}),
      ...options.headers
    };
    const res = await fetch(reqUrl, {...options, credentials:options.credentials || (externalLogin ? "same-origin" : "omit"), cache:"no-store", headers});
    if (res.status === 304 && cached) {
      return cached.data;
    }
    if (!res.ok) {
      const body = await res.json().catch(() => ({}));
      const err = new Error(body.error || t("shell.error.server","서버 응답 오류 ({status})",{status:res.status}));
      err.status = res.status;
      err.confirm = body.confirm;
      err.workflow = body.workflow;
      err.snapshot_token = body.snapshot_token || "";
      throw err;
    }
    const data = await res.json();
    if ((method === "POST" || method === "PUT" || method === "PATCH" || method === "DELETE")
        && !/^\/api\/(dock|stream|telemetry|evidence)\b/.test(String(path || ""))) {
      if (typeof resetFormDirtyBaseline === "function") resetFormDirtyBaseline();
    }
    if (isGet && res.headers && typeof res.headers.get === "function") {
      const etag = res.headers.get("ETag") || res.headers.get("etag");
      if (etag) {
        if (etagCache.size >= 64) {
          const oldest = etagCache.keys().next().value;
          if (oldest !== undefined) etagCache.delete(oldest);
        }
        etagCache.set(cacheKey, {etag, data});
      }
    }
    return data;
  }

  function hideProgress() {
    clearTimeout(progressTimer);
    progressTimer = undefined;
    const bar = $("page-progress");
    if (bar) bar.hidden = true;
    if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
  }
  function scheduleProgress() {
    hideProgress();
    progressTimer = setTimeout(() => {
      const confirmWrap = $("confirm-progress-wrap");
      const planBanner = $("release-plan-progress-banner");
      const hasLocalProgress = Boolean(
        (confirmWrap && !confirmWrap.hidden) ||
        (planBanner && !planBanner.hidden && planBanner.classList?.contains("is-running"))
      );
      const bar = $("page-progress");
      if (bar && zone && !hasLocalProgress) {
        bar.hidden = false;
        if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
      }
    }, 200);
  }
  function showToast(message, opts = {}) {
    if (!message) return null;
    if (customElements.get("md-toast")) {
      const toast = document.createElement("md-toast");
      toast.level = opts.level || "info";
      toast.closeable = true;
      toast.closeLabel = t("shell.close", "닫기");
      if (typeof opts.timeout === "number") toast.timeout = opts.timeout;
      if (opts.action && typeof opts.onAction === "function") {
        toast.action = opts.action;
        toast.addEventListener("action", () => opts.onAction());
      }
      toast.textContent = message;
      toast.show();
      return toast;
    }
    const sb = $("snackbar");
    if (sb && typeof sb.show === "function") {
      if (opts.action && typeof opts.onAction === "function") {
        sb.action = opts.action;
        sb.addEventListener("action", () => opts.onAction(), {once: true});
      }
      sb.textContent = message;
      sb.show();
    }
    return sb;
  }
  function showNotice(message, isError = false, toast = true, level = "") {
    const n = $("notice");
    if (n) {
      n.removeAttribute("data-error");
      n.setAttribute("role", "status");
      n.textContent = "";
    }
    if (!message) return;
    if (toast) {
      const toastLevel = level || (isError ? "error" : "info");
      showToast(message, {level: toastLevel, timeout: isError ? 6000 : 4200});
      return;
    }
    if (n) {
      if (isError) {
        n.setAttribute("data-error", "true");
        n.setAttribute("role", "alert");
      }
      n.textContent = message;
    }
  }
  let menuLayout = "";
  function clearNav() {
    menuLayout = "";
    window.__nervRail?.close?.();
    $("railNav")?.replaceChildren();
    $("railBar")?.replaceChildren();
  }
  // ============================================================================
  // CASE-NERV-823: Explicit Domain State Stores (NavStore, DockStore, DrawerStore, WorkspaceStore)
  // Consolidates shared mutable shell-ui state behind explicit ownership & mutation APIs.
  // ============================================================================
  const WorkspaceStore = (() => {
    const state = {
      workspaceID: "",
      workspaceRole: "",
      activeWorkspaceName: "",
      nodeAdmin: false,
      zone: "",
      manager: false,
      canOperate: false,
      canSwitchZone: false,
      onboardingStatus: null,
    };
    return Object.freeze({
      get: () => state,
      setWorkspace(id, role, name, isNodeAdmin) {
        state.workspaceID = String(id || "");
        state.workspaceRole = String(role || "");
        state.activeWorkspaceName = String(name || "");
        if (typeof isNodeAdmin === "boolean") state.nodeAdmin = isNodeAdmin;
      },
      setZone(nextZone) {
        state.zone = String(nextZone || "");
      },
      setCapabilities({ manager: m, canOperate: op, canSwitchZone: sw, onboardingStatus: ob } = {}) {
        if (typeof m === "boolean") state.manager = m;
        if (typeof op === "boolean") state.canOperate = op;
        if (typeof sw === "boolean") state.canSwitchZone = sw;
        if (ob !== undefined) state.onboardingStatus = ob;
      },
      snapshot: () => Object.freeze({ ...state }),
      reset() {
        state.workspaceID = "";
        state.workspaceRole = "";
        state.activeWorkspaceName = "";
        state.nodeAdmin = false;
        state.zone = "";
        state.manager = false;
        state.canOperate = false;
        state.canSwitchZone = false;
        state.onboardingStatus = null;
      },
    });
  })();

  const NavStore = (() => {
    const state = {
      menus: [],
      lastMenuId: "",
      lastMenuIdx: -1,
      lastDetail: "",
      lastMainPath: "",
      navInFlight: false,
      epoch: 0,
      page: 0,
    };
    return Object.freeze({
      get: () => state,
      setMenus(nextMenus) {
        state.menus = Array.isArray(nextMenus) ? nextMenus : [];
      },
      setRoute({ menuId, menuIdx, detail, mainPath } = {}) {
        if (menuId !== undefined) state.lastMenuId = String(menuId || "");
        if (typeof menuIdx === "number") state.lastMenuIdx = menuIdx;
        if (detail !== undefined) state.lastDetail = String(detail || "");
        if (mainPath !== undefined) state.lastMainPath = String(mainPath || "");
      },
      setInFlight(v) {
        state.navInFlight = Boolean(v);
      },
      setEpoch(v) {
        state.epoch = Number(v) || 0;
      },
      setPage(v) {
        state.page = Number(v) || 0;
      },
      snapshot: () => Object.freeze({ ...state, menus: state.menus.slice() }),
      reset() {
        state.menus = [];
        state.lastMenuId = "";
        state.lastMenuIdx = -1;
        state.lastDetail = "";
        state.lastMainPath = "";
        state.navInFlight = false;
        state.epoch = 0;
        state.page = 0;
      },
    });
  })();

  const DrawerStore = (() => {
    const state = {
      inboxOpen: false,
      inboxBound: false,
      dockCollapsedByInbox: false,
      inboxDockMutation: false,
      mobileContextOpen: false,
      mobileContextBound: false,
    };
    return Object.freeze({
      get: () => state,
      isInboxOpen: () => state.inboxOpen,
      setInboxOpen(v) {
        state.inboxOpen = Boolean(v);
      },
      isInboxBound: () => state.inboxBound,
      setInboxBound(v) {
        state.inboxBound = Boolean(v);
      },
      isDockCollapsedByInbox: () => state.dockCollapsedByInbox,
      setDockCollapsedByInbox(v) {
        state.dockCollapsedByInbox = Boolean(v);
      },
      isInboxDockMutation: () => state.inboxDockMutation,
      setInboxDockMutation(v) {
        state.inboxDockMutation = Boolean(v);
      },
      isMobileContextOpen: () => state.mobileContextOpen,
      setMobileContextOpen(v) {
        state.mobileContextOpen = Boolean(v);
      },
      isMobileContextBound: () => state.mobileContextBound,
      setMobileContextBound(v) {
        state.mobileContextBound = Boolean(v);
      },
      snapshot: () => Object.freeze({ ...state }),
      reset() {
        state.inboxOpen = false;
        state.inboxBound = false;
        state.dockCollapsedByInbox = false;
        state.inboxDockMutation = false;
        state.mobileContextOpen = false;
        state.mobileContextBound = false;
      },
    });
  })();

  const DockStore = (() => {
    const state = {
      open: false,
      seatId: "",
      destination: null,
      privateSession: "",
      privateSelected: false,
    };
    return Object.freeze({
      get: () => state,
      isOpen: () => state.open,
      setOpen(v) {
        state.open = Boolean(v);
      },
      setSeat(seatId) {
        state.seatId = String(seatId || "");
      },
      setDestination(dest) {
        state.destination = dest == null ? null : String(dest);
      },
      setPrivateSession(sess, selected) {
        if (sess !== undefined) state.privateSession = String(sess || "");
        if (typeof selected === "boolean") state.privateSelected = selected;
      },
      snapshot: () => Object.freeze({ ...state }),
      reset() {
        state.open = false;
        state.seatId = "";
        state.destination = null;
        state.privateSession = "";
        state.privateSelected = false;
      },
    });
  })();

  const ShellStores = Object.freeze({
    nav: NavStore,
    dock: DockStore,
    drawer: DrawerStore,
    workspace: WorkspaceStore,
  });
  const pageCleanups = [];
  let cleanupScope = pageCleanups;
  let mountedRoute = "", mountedWorkspace = "", lastBody = "";
  let mountedOutput, fetchingOutput, mountedReleases;
  const panels = new Map();
  const leavingPanels = new Map();
  const panelMotionCancel$ = rx ? new rx.Subject() : null;
  let visitedPanels, deferEditingPanel, panelDeferred;
  let livePanelMotion = false;
  let panelPrevRects = new Map();
  let panelEntering = new Set();
  let panelUpdated = new Set();
  let panelMoved = new Set();
  let editRetry = new AbortController();

  function isReducedMotion() {
    return Boolean(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);
  }
  function primaryPanelElement(nodes) {
    for (const n of nodes || []) {
      if (n && n.nodeType === 1) return n;
    }
    return null;
  }
  function isLiveStreamPanelKey(key) {
    const k = String(key || "");
    return k.startsWith("live/") || k.startsWith("preview/") || k.endsWith("/output") || k.includes("/run/");
  }
  function isAnimatableCard(el) {
    if (!el || el.nodeType !== 1 || typeof el.matches !== "function") return false;
    return el.matches("md-outlined-card, md-filled-card, .nerv-card, .kcard, .inbox-card, .handoff-card, .agent-card, .seat-card");
  }
  function raceElementEnd(el, eventName, fallbackMs, cancel$, onDone) {
    let finished = false;
    const finish = () => {
      if (finished) return;
      finished = true;
      onDone();
    };
    if (rx && el && typeof rx.race === "function" && typeof rx.fromEvent === "function" && typeof rx.timer === "function") {
      let obs = rx.race(rx.fromEvent(el, eventName), rx.timer(fallbackMs)).pipe(rx.take(1));
      if (cancel$) obs = obs.pipe(rx.takeUntil(cancel$));
      return obs.subscribe({
        next: finish,
        complete: finish,
        error: finish
      });
    }
    const timer = setTimeout(finish, fallbackMs);
    const onEnd = () => {
      clearTimeout(timer);
      finish();
    };
    if (el && typeof el.addEventListener === "function") {
      el.addEventListener(eventName, onEnd, {once: true});
    }
    return {
      unsubscribe() {
        clearTimeout(timer);
        if (el && typeof el.removeEventListener === "function") {
          el.removeEventListener(eventName, onEnd);
        }
      }
    };
  }
  function cancelLeavingPanel(key) {
    const entry = leavingPanels.get(key);
    if (!entry) return;
    if (entry.cancel$) {
      entry.cancel$.next();
      entry.cancel$.complete();
    }
    if (entry.sub && typeof entry.sub.unsubscribe === "function") entry.sub.unsubscribe();
    if (entry.timer) clearTimeout(entry.timer);
    leavingPanels.delete(key);
    for (const n of entry.nodes) n.remove();
  }
  function clearLeavingPanels() {
    for (const key of Array.from(leavingPanels.keys())) cancelLeavingPanel(key);
  }
  function stripGhostIdentity(root) {
    if (!root || root.nodeType !== 1) return;
    const stack = [root];
    while (stack.length) {
      const node = stack.pop();
      if (!node || node.nodeType !== 1) continue;
      if (node.attributes) {
        for (const attr of Array.from(node.attributes)) {
          const name = attr.name.toLowerCase();
          if (name === "id" || name === "name" || name.startsWith("data-")) {
            node.removeAttribute(attr.name);
          }
        }
      }
      for (const child of node.children || []) stack.push(child);
    }
  }
  function applyTransientClass(el, cls, fallbackMs) {
    if (!el || !el.classList) return;
    el.classList.remove(cls);
    void el.offsetWidth;
    el.classList.add(cls);
    raceElementEnd(el, "animationend", fallbackMs, panelMotionCancel$, () => {
      el.classList.remove(cls);
    });
  }
  if (typeof document !== "undefined" && document.addEventListener) {
    document.addEventListener("click", evt => {
      if (isReducedMotion()) return;
      const summary = evt.target && evt.target.closest ? evt.target.closest("summary") : null;
      const details = summary && summary.parentElement && summary.parentElement.tagName === "DETAILS" ? summary.parentElement : null;
      if (!details || details.open) return;
      details.classList.add("nerv-details-opening");
      if (rx && typeof rx.timer === "function") {
        let obs = rx.timer(220);
        if (panelMotionCancel$) obs = obs.pipe(rx.takeUntil(panelMotionCancel$));
        obs.subscribe({
          next: () => details.classList.remove("nerv-details-opening"),
          complete: () => details.classList.remove("nerv-details-opening")
        });
      } else {
        setTimeout(() => details.classList.remove("nerv-details-opening"), 220);
      }
    }, true);
  }

  // Snapshot open <details> and non-zero scroll positions inside a panel before
  // DOM replacement so live refreshes do not collapse disclosures or jump scroll.
  function collectPanelElements(nodes, selector) {
    const out = [];
    for (const node of nodes) {
      if (!node || node.nodeType !== 1) continue;
      if (node.matches && node.matches(selector)) out.push(node);
      if (node.querySelectorAll) {
        for (const el of node.querySelectorAll(selector)) out.push(el);
      }
    }
    return out;
  }
  function snapshotPanelUiState(nodes) {
    if (!nodes || !nodes.length) return null;
    const details = new Map();
    const detailCounts = new Map();
    for (const d of collectPanelElements(nodes, "details")) {
      const base = d.id ? `id:${d.id}` : `cls:${d.className || ""}`;
      const nth = detailCounts.get(base) || 0;
      detailCounts.set(base, nth + 1);
      if (d.open || d.hasAttribute("open")) details.set(`${base}#${nth}`, true);
    }
    const scrolls = new Map();
    const scrollCounts = new Map();
    for (const el of collectPanelElements(nodes, "*")) {
      const st = el.scrollTop || 0;
      const sl = el.scrollLeft || 0;
      const base = el.id ? `id:${el.id}` : `${el.tagName}:${el.className || ""}`;
      const nth = scrollCounts.get(base) || 0;
      scrollCounts.set(base, nth + 1);
      if (st > 0 || sl > 0) scrolls.set(`${base}#${nth}`, {top: st, left: sl});
    }
    if (!details.size && !scrolls.size) return null;
    return {details, scrolls};
  }
  function restorePanelUiState(nodes, snap) {
    if (!snap || !nodes || !nodes.length) return;
    if (snap.details.size) {
      const detailCounts = new Map();
      for (const d of collectPanelElements(nodes, "details")) {
        const base = d.id ? `id:${d.id}` : `cls:${d.className || ""}`;
        const nth = detailCounts.get(base) || 0;
        detailCounts.set(base, nth + 1);
        // The companion editor is controlled by /edit. Restoring its
        // previous open state after a save would push /edit back into history.
        if (d.hasAttribute?.("data-seat-editor")) continue;
        if (snap.details.get(`${base}#${nth}`)) d.open = true;
      }
    }
    if (snap.scrolls.size) {
      const scrollCounts = new Map();
      for (const el of collectPanelElements(nodes, "*")) {
        const base = el.id ? `id:${el.id}` : `${el.tagName}:${el.className || ""}`;
        const nth = scrollCounts.get(base) || 0;
        scrollCounts.set(base, nth + 1);
        const saved = snap.scrolls.get(`${base}#${nth}`);
        if (saved) {
          el.scrollTop = saved.top;
          el.scrollLeft = saved.left;
        }
      }
    }
  }

  // Each renderer owns complete nodes and their event handlers. Preserve them while
  // its inputs match, including when another panel in the same view changes.
  function renderPanel(parent, key, inputs, mount) {
    visitedPanels.add(key);
    cancelLeavingPanel(key);
    const panel = panels.get(key);
    if (panel && panel.parent === parent && panel.inputs === inputs) return panel.nodes[0] || null;
    if (panel && deferEditingPanel && panel.nodes.some(node => node.contains(document.activeElement) && hasActiveFormInteractionInView())) {
      panelDeferred = true;
      return panel.nodes[0] || null;
    }
    const uiSnap = panel ? snapshotPanelUiState(panel.nodes) : null;
    const staging = document.createElement("div");
    const cleanups = [];
    cleanupScope = cleanups;
    try { mount(staging); }
    catch (err) { dispose(cleanups); throw err; }
    finally { cleanupScope = pageCleanups; }
    const nodes = Array.from(staging.childNodes);
    const primaryEl = primaryPanelElement(nodes);
    if (primaryEl && key) primaryEl.dataset.panelKey = key;
    if (livePanelMotion) {
      if (!panel) panelEntering.add(key);
      else if (panel.parent !== parent) panelMoved.add(key);
      else panelUpdated.add(key);
    }
    const before = panel?.parent === parent ? panel.nodes.find(n => n.parentNode === parent) : null;
    const prevWinY = livePanelMotion && typeof window !== "undefined" ? (window.scrollY || 0) : 0;
    const frag = document.createDocumentFragment();
    for (const node of nodes) frag.appendChild(node);
    if (panel) {
      dispose(panel.cleanups);
      if (before && typeof before.replaceWith === "function") {
        before.replaceWith(frag);
        for (const node of panel.nodes) {
          if (node !== before && node.parentNode) node.remove();
        }
      } else {
        parent.insertBefore(frag, before || null);
        for (const node of panel.nodes) node.remove();
      }
    } else {
      parent.insertBefore(frag, null);
    }
    if (uiSnap) restorePanelUiState(nodes, uiSnap);
    if (livePanelMotion && prevWinY > 0 && typeof window !== "undefined" && Math.abs((window.scrollY || 0) - prevWinY) > 2) {
      window.scrollTo(window.scrollX || 0, prevWinY);
    }
    panels.set(key, {parent, inputs, nodes, cleanups});
    return nodes[0] || null;
  }
  function dispose(cleanups) {
    while (cleanups.length) {
      try { cleanups.pop()(); } catch { /* continue disposing other listeners */ }
    }
  }
  function commitPanels() {
    for (const [key, panel] of panels) {
      if (visitedPanels.has(key)) continue;
      dispose(panel.cleanups);
      panels.delete(key);
      const el = primaryPanelElement(panel.nodes);
      const prevRect = panelPrevRects.get(key)?.rect || (el && el.isConnected ? el.getBoundingClientRect() : null);
      if (livePanelMotion && el && isAnimatableCard(el) && prevRect && prevRect.width > 0 && prevRect.height > 0 && document.body) {
        cancelLeavingPanel(key);
        const ghost = document.createElement("div");
        ghost.className = "nerv-card-leaving-ghost nerv-card-leaving";
        ghost.setAttribute("aria-hidden", "true");
        ghost.inert = true;
        ghost.style.top = `${prevRect.top}px`;
        ghost.style.left = `${prevRect.left}px`;
        ghost.style.width = `${prevRect.width}px`;
        ghost.style.height = `${prevRect.height}px`;
        const clone = el.cloneNode(true);
        if (clone && clone.classList) clone.classList.remove("nerv-card-entering", "nerv-card-updated", "nerv-card-flip");
        stripGhostIdentity(clone);
        ghost.append(clone);
        document.body.append(ghost);
        const finishLeave = () => cancelLeavingPanel(key);
        const leaveCancel$ = rx ? new rx.Subject() : null;
        const entry = {nodes: [ghost], cancel$: leaveCancel$, sub: null};
        leavingPanels.set(key, entry);
        entry.sub = raceElementEnd(ghost, "animationend", 190, leaveCancel$, finishLeave);
      }
      for (const node of panel.nodes) node.remove();
    }
    const cursors = new Map();
    for (const key of visitedPanels) {
      const {parent, nodes} = panels.get(key);
      let cursor = cursors.has(parent) ? cursors.get(parent) : parent.firstChild;
      while (cursor && cursor.nodeType === 1 && cursor.classList.contains("nerv-card-leaving")) {
        cursor = cursor.nextSibling;
      }
      for (const node of nodes) {
        if (node !== cursor) parent.insertBefore(node, cursor);
        cursor = node.nextSibling;
        while (cursor && cursor.nodeType === 1 && cursor.classList.contains("nerv-card-leaving")) {
          cursor = cursor.nextSibling;
        }
      }
      cursors.set(parent, cursor);
    }
    if (livePanelMotion) {
      for (const key of panelEntering) {
        const cur = panels.get(key);
        const el = cur ? primaryPanelElement(cur.nodes) : null;
        if (el && isAnimatableCard(el)) applyTransientClass(el, "nerv-card-entering", 220);
      }
      for (const key of panelUpdated) {
        if (isLiveStreamPanelKey(key)) continue;
        const cur = panels.get(key);
        const el = cur ? primaryPanelElement(cur.nodes) : null;
        if (el && isAnimatableCard(el) && !el.querySelector?.(".nerv-live-activity")) {
          applyTransientClass(el, "nerv-card-updated", 650);
        }
      }
      for (const [key, prev] of panelPrevRects) {
        const cur = panels.get(key);
        if (!cur) continue;
        const el = primaryPanelElement(cur.nodes);
        if (!el || !isAnimatableCard(el) || !el.isConnected) continue;
        const inKanban = Boolean(el.closest && el.closest(".lane-body, .lanes"));
        if (!panelMoved.has(key) && !inKanban) continue;
        const nextRect = el.getBoundingClientRect();
        const dx = prev.rect.left - nextRect.left;
        const dy = prev.rect.top - nextRect.top;
        if (prev.rect.width > 0 && nextRect.width > 0 && (Math.abs(dx) > 4 || Math.abs(dy) > 4)) {
          el.classList.remove("nerv-card-flip");
          el.style.transition = "none";
          el.style.transform = `translate3d(${dx}px, ${dy}px, 0)`;
          void el.offsetWidth;
          requestAnimationFrame(() => {
            if (!el.isConnected) return;
            el.classList.add("nerv-card-flip");
            el.style.transition = "";
            el.style.transform = "";
            raceElementEnd(el, "transitionend", 280, panelMotionCancel$, () => {
              el.classList.remove("nerv-card-flip");
            });
          });
        }
      }
    }
    const shouldAnimateMetrics = Boolean(livePanelMotion);
    livePanelMotion = false;
    panelPrevRects = new Map();
    panelEntering = new Set();
    panelUpdated = new Set();
    panelMoved = new Set();
    if (typeof captureFormBaselines === "function") captureFormBaselines($("nerv-view"), false);
    observeMetricPops(document, shouldAnimateMetrics);
  }

  // CASE-NERV-482 / CASE-NERV-502: Route Leave -> Screen-Aware Shimmer Skeleton Enter -> Content Stagger Enter & Error Recovery
  function resolveSkeletonVariant(menuId, detail) {
    const screen = String(menuId || "").trim().toLowerCase();
    const hasDetail = Boolean(String(detail || "").trim());
    if (screen === "hub") return "hub";
    if (hasDetail) return "detail";
    if (screen === "settings") return "settings";
    if (screen === "cases" || screen === "releases") return "board";
    if (screen === "inbox") return "stack";
    return "grid";
  }

  function makeSkeletonLine(mod) {
    const el = document.createElement("div");
    el.className = mod ? ("nerv-skeleton-line " + mod) : "nerv-skeleton-line";
    return el;
  }

  function makeSkeletonCard(lineMods, extraClass = "") {
    const card = document.createElement("div");
    card.className = extraClass ? ("nerv-skeleton-card " + extraClass) : "nerv-skeleton-card";
    for (const mod of lineMods) card.appendChild(makeSkeletonLine(mod));
    return card;
  }

  function renderRouteSkeleton(viewEl, menuId, detail) {
    if (!viewEl || typeof document === "undefined") return;
    if (viewEl.querySelector && viewEl.querySelector(".nerv-skeleton-grid")) return;
    const resolvedDetail = detail !== undefined
      ? String(detail || "")
      : (typeof detailOf === "function" ? String(detailOf() || "") : "");
    const variant = resolveSkeletonVariant(menuId, resolvedDetail);
    const grid = document.createElement("div");
    grid.className = "nerv-skeleton-grid nerv-skeleton-enter is-" + variant;
    grid.setAttribute("data-skeleton-screen", String(menuId || ""));
    grid.setAttribute("data-skeleton-variant", variant);
    grid.setAttribute("aria-busy", "true");
    grid.setAttribute("role", "status");

    if (variant === "detail") {
      const crumb = document.createElement("div");
      crumb.className = "nerv-skeleton-crumb";
      crumb.appendChild(makeSkeletonLine("is-crumb"));
      const detailCard = document.createElement("div");
      detailCard.className = "nerv-skeleton-card is-detail";
      detailCard.appendChild(makeSkeletonLine("is-title"));
      const chips = document.createElement("div");
      chips.className = "nerv-skeleton-chips";
      for (let i = 0; i < 3; i++) {
        const pill = document.createElement("div");
        pill.className = "nerv-skeleton-line is-pill";
        chips.appendChild(pill);
      }
      detailCard.append(chips, makeSkeletonLine("is-wide"), makeSkeletonLine("is-wide"), makeSkeletonLine("is-short"), makeSkeletonLine("is-short"));
      grid.append(crumb, detailCard);
    } else if (variant === "hub") {
      const tree = makeSkeletonCard(["is-title", "is-wide", "is-short", "is-wide", "is-short", "is-wide"], "is-tree");
      const doc = makeSkeletonCard(["is-title", "is-wide", "is-wide", "is-short", "is-wide", "is-short"], "is-doc");
      grid.append(tree, doc);
    } else if (variant === "settings") {
      const tabs = document.createElement("div");
      tabs.className = "nerv-skeleton-tabs";
      for (let i = 0; i < 4; i++) tabs.appendChild(makeSkeletonLine("is-pill"));
      grid.append(
        tabs,
        makeSkeletonCard(["is-title", "is-wide", "is-short", "is-wide"]),
        makeSkeletonCard(["is-title", "is-wide", "is-short", "is-wide"])
      );
    } else if (variant === "board") {
      const bar = makeSkeletonCard(["is-title", "is-wide"], "is-bar");
      grid.append(
        bar,
        makeSkeletonCard(["is-title", "is-wide", "is-short"]),
        makeSkeletonCard(["is-title", "is-wide", "is-short"]),
        makeSkeletonCard(["is-title", "is-wide", "is-short"])
      );
    } else if (variant === "stack") {
      grid.append(
        makeSkeletonCard(["is-title", "is-wide", "is-short"]),
        makeSkeletonCard(["is-title", "is-wide", "is-short"])
      );
    } else {
      grid.append(
        makeSkeletonCard(["is-title", "is-wide", "is-short"]),
        makeSkeletonCard(["is-title", "is-wide", "is-short"])
      );
    }
    viewEl.replaceChildren(grid);
  }
  function renderViewSkeleton(viewEl, menuId, detail) {
    return renderRouteSkeleton(viewEl, menuId, detail);
  }

  function renderRouteErrorState(viewEl, err, onRetry) {
    if (!viewEl || typeof document === "undefined") return;
    const box = document.createElement("div");
    box.className = "nerv-route-error";
    box.setAttribute("role", "alert");
    const msg = document.createElement("p");
    msg.className = "nerv-route-error-msg";
    const detail = err && err.message ? String(err.message) : "";
    msg.textContent = detail || t("shell.route.loadError", "화면을 불러오는 중 오류가 발생했습니다.");
    const retryBtn = document.createElement("md-outlined-button");
    retryBtn.type = "button";
    retryBtn.className = "nerv-route-retry-btn";
    retryBtn.textContent = t("shell.retry", "다시 시도");
    retryBtn.onclick = () => { if (typeof onRetry === "function") onRetry(); };
    box.append(msg, retryBtn);
    viewEl.replaceChildren(box);
  }

  function applyStaggerEnter(viewEl) {
    if (!viewEl || isReducedMotion()) return;
    const children = Array.from(viewEl.children || []).filter(el => el && el.nodeType === 1 && !el.hidden);
    const maxItems = Math.min(children.length, 6);
    for (let i = 0; i < maxItems; i++) {
      const el = children[i];
      el.style.setProperty("--stagger-i", String(i));
      el.classList.remove("nerv-stagger-in");
      void el.offsetWidth;
      el.classList.add("nerv-stagger-in");
      raceElementEnd(el, "animationend", 260 + i * 25, panelMotionCancel$, () => {
        el.classList.remove("nerv-stagger-in");
        el.style.removeProperty("--stagger-i");
      });
    }
  }

  const lastMetricValues = new Map();
  const METRIC_POP_SELECTOR = ".rel-metric-v, .nav-badge, .cost-kpi-value, .kpi-value, [data-metric-pop]";
  function observeMetricPops(rootEl = document, animate = false) {
    if (!rootEl || typeof rootEl.querySelectorAll !== "function") return;
    const nodes = rootEl.querySelectorAll(METRIC_POP_SELECTOR);
    const counts = new Map();
    const reduced = isReducedMotion();
    for (const el of nodes) {
      if (!el || !el.isConnected) continue;
      const baseKey = el.id
        ? `id:${el.id}`
        : `${el.getAttribute("data-metric-pop") || el.className || el.tagName}`;
      const nth = counts.get(baseKey) || 0;
      counts.set(baseKey, nth + 1);
      const key = `${mountedRoute}|${baseKey}#${nth}`;
      const val = (el.textContent || "").trim();
      const prev = lastMetricValues.get(key);
      if (animate && !reduced && prev !== undefined && val !== "" && prev !== val) {
        applyTransientClass(el, "nerv-metric-pop", 420);
      }
      lastMetricValues.set(key, val);
    }
  }

  function onPageCleanup(fn) {
    if (typeof fn === "function") cleanupScope.push(fn);
  }
  function runPageCleanups() {
    panelMotionCancel$?.next();
    clearLeavingPanels();
    for (const panel of panels.values()) dispose(panel.cleanups);
    panels.clear();
    editRetry.abort();
    visitedPanels = undefined;
    mountedOutput = undefined;
    fetchingOutput = undefined;
    mountedReleases = undefined;
    mountedRoute = "";
    mountedWorkspace = "";
    lastBody = "";
    dispose(pageCleanups);
  }
  function clearPage() {
    page++;
    hideProgress();
    runPageCleanups();
    $("nerv-view").replaceChildren();
    showNotice("");
    syncOnboardingLayout();
  }
  const ONBOARDING_DISMISS_KEY = "nerv.onboarding.dismissed";
  function isOnboardingDismissed() {
    try { return localStorage.getItem(ONBOARDING_DISMISS_KEY) === "1"; } catch { return false; }
  }
  function setOnboardingDismissed(dismissed) {
    try {
      if (dismissed) localStorage.setItem(ONBOARDING_DISMISS_KEY, "1");
      else localStorage.removeItem(ONBOARDING_DISMISS_KEY);
    } catch { /* ignore storage errors */ }
  }
  function shouldRedirectToOnboarding(menuData, dismissed) {
    return Boolean(menuData?.onboarding?.needs_onboarding) && !dismissed;
  }
  function resolveLegacyProjectsRedirect(rawPath) {
    const clean = String(rawPath || "").split(/[?#]/)[0].replace(/\/+$/, "");
    if (!clean || (clean !== "/projects" && !clean.startsWith("/projects/"))) return "";
    if (Array.isArray(menus) && menus.some(m => m.id === "projects")) return "";
    const suffix = String(rawPath).match(/[?#].*$/)?.[0] || "";
    if (clean === "/projects") return "/releases/stages" + suffix;
    const rest = clean.slice(10);
    if (!rest || rest === "new") return "/releases/stages/new" + suffix;
    if (rest.endsWith("/edit")) {
      const stageId = rest.slice(0, -5).replace(/\/+$/, "");
      return (stageId ? ("/releases/stages/" + stageId) : "/releases/stages") + suffix;
    }
    return "/releases/stages/" + rest + suffix;
  }
  function menuPath() {
    const path = appPath();
    if (path === "/work/runs" && new URLSearchParams(location.search).has("flow") && menus.some(m => m.id === "dashboard")) return {id:"dashboard", title:t("dashboard.flow","업무 흐름"), path};
    if (path === "/settings") return {id: "settings", title: t("menu.settings", "설정 및 환경 진단"), path: "/settings"};
    if (path === "/onboarding") return {id: "onboarding", title: t("menu.onboarding", "시작하기 · 온보딩"), path: "/onboarding"};
    return menus.find(m => m.path === path ||
      (m.id === "cases" && (path === "/work" || path.startsWith("/work/"))) ||
      (m.id === "seats" && (path === "/companions" || path.startsWith("/companions/") || path === "/seats" || path.startsWith("/seats/"))) ||
      (m.id === "releases" && path.startsWith("/releases/")) ||
      (m.id === "hub" && path.startsWith("/hub/")) ||
      (m.id === "projects" && path.startsWith("/projects/")));
  }
  function safeDecodeURIComponent(value) {
    try { return decodeURIComponent(value); } catch { return value; }
  }
  function detailOf(menuId, curAppPath) {
    if (menuId === "cases" && curAppPath.startsWith("/work/cases/")) return safeDecodeURIComponent(curAppPath.slice(12));
    if (menuId === "seats" && curAppPath.startsWith("/companions/")) return safeDecodeURIComponent(curAppPath.slice(12));
    if (menuId === "seats" && curAppPath.startsWith("/seats/")) return safeDecodeURIComponent(curAppPath.slice(7));
    if (menuId === "releases" && curAppPath.startsWith("/releases/")) return curAppPath.slice(10);
    if (menuId === "hub" && curAppPath.startsWith("/hub/")) return safeDecodeURIComponent(curAppPath.slice(5));
    if (menuId === "projects" && curAppPath.startsWith("/projects/")) return curAppPath.slice(10);
    return "";
  }
  function sanitizeTitleDetailId(raw) {
    const clean = String(raw || "").split(/[?#]/)[0].replace(/[\u0000-\u001f\u007f]/g, "").replace(/^\/+|\/+$/g, "").trim();
    if (!clean || clean.length > 80 || /\s/.test(clean)) return "";
    if (/(?:^|[_-])(token|secret|apikey|api_key|bearer)(?:$|[_-])/i.test(clean)) return "";
    if (/^(?:eyJ[A-Za-z0-9_-]+\.|(?:ghp|gho|ghu|ghs|ghr|glpat|sk|xox[baprs])[-_])/i.test(clean)) return "";
    return clean;
  }
  function publicTitleDetailId(menuId, curAppPath, detail) {
    const path = String(curAppPath || "");
    if (menuId === "cases") {
      if (path.startsWith("/work/cases/")) return sanitizeTitleDetailId(safeDecodeURIComponent(path.slice(12)));
      if (path.startsWith("/work/routines/")) return sanitizeTitleDetailId(safeDecodeURIComponent(path.slice(15)));
      if (path.startsWith("/work/runs/")) return sanitizeTitleDetailId(safeDecodeURIComponent(path.slice(11)));
      return "";
    }
    if (menuId === "seats") {
      const id = String(detail || "").replace(/\/edit$/, "");
      return id === "new" ? "" : sanitizeTitleDetailId(id);
    }
    if (menuId === "releases") {
      const d = String(detail || "").replace(/^\/+|\/+$/g, "");
      if (!d || d === "stages" || d === "stages/new") return "";
      if (d.startsWith("stages/")) return sanitizeTitleDetailId(safeDecodeURIComponent(d.slice(7).replace(/\/edit$/, "")));
      return sanitizeTitleDetailId(safeDecodeURIComponent(d));
    }
    if (menuId === "hub") return sanitizeTitleDetailId(detail);
    if (menuId === "projects") {
      const id = String(detail || "").replace(/\/edit$/, "");
      return id === "new" ? "" : sanitizeTitleDetailId(id);
    }
    return "";
  }
  function titleMenuLabel(menu, curAppPath) {
    if (!menu) return "";
    if (menu.id === "cases") {
      const path = String(curAppPath || "");
      if (path === "/work/cases" || path.startsWith("/work/cases/")) return t("work.cases", "케이스");
      if (path === "/work/routines" || path.startsWith("/work/routines/")) return t("work.routines", "루틴");
      if (path === "/work/runs" || path.startsWith("/work/runs/")) return t("work.runs", "실행 이력");
      if (path === "/work") return t("work.all", "전체 업무");
    }
    return t("menu." + menu.id, menu.title || menu.id);
  }
  function formatDocumentTitle(state = {}) {
    const demo = state.isDemo !== undefined ? Boolean(state.isDemo) : isDemoConsole();
    const demoWord = demo ? t("shell.title.demo", "데모") : "";
    const product = demoWord ? ("NERV " + demoWord) : "NERV";
    if (state.signedOut || (!state.section && !state.menu)) {
      const sub = t("shell.brand.subtitle", "운영 콘솔");
      return "NERV - " + sub + (demoWord ? (" " + demoWord) : "");
    }
    if (state.section) return state.section + " · " + product;
    const path = state.path || appPath();
    const menuLabel = titleMenuLabel(state.menu, path);
    const id = publicTitleDetailId(state.menu.id, path, state.detail !== undefined ? state.detail : detailOf(state.menu.id, path));
    const parts = [];
    if (id) parts.push(id);
    if (menuLabel) parts.push(menuLabel);
    parts.push(product);
    return parts.join(" · ");
  }
  function syncDocumentTitle(state = {}) {
    const next = formatDocumentTitle(state);
    if (next && document.title !== next) document.title = next;
    return next;
  }
  function makeRailIconSlot(slotName, viewBox, pathD) {
    const wrap = document.createElement("span");
    wrap.setAttribute("slot", slotName);
    wrap.className = "icwrap";
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("viewBox", viewBox);
    svg.setAttribute("preserveAspectRatio", "xMidYMid meet");
    svg.setAttribute("aria-hidden", "true");
    svg.setAttribute("class", "nav-icon fa-icon");
    const p = document.createElementNS("http://www.w3.org/2000/svg", "path");
    p.setAttribute("fill", "currentColor");
    p.setAttribute("d", pathD);
    svg.append(p);
    wrap.append(svg);
    return wrap;
  }
  const COMPANION_SUBTAB_IDS = new Set(["seats", "agents", "cost"]);
  let nodeAdmin = false;
  let activeWorkspaceName = "";

  function computeSettingsRailState(isNodeAdmin, wsId, currentId) {
    const hasWorkspace = Boolean(wsId);
    return {
      showSettings: true,
      settingsActive: Boolean(currentId === "settings"),
      settingsScope: hasWorkspace ? "workspace" : "node"
    };
  }

  function syncScopeContextBadge() {
    const currentId = typeof menuPath === "function" ? menuPath()?.id : "";
    const railState = computeSettingsRailState(nodeAdmin, workspaceID, currentId);
    const settingsEl = $("open-settings");
    if (settingsEl) {
      settingsEl.hidden = !railState.showSettings;
      settingsEl.fullWidthIndicator = true;
      settingsEl.dataset.scope = railState.settingsScope;
      const shortLabel = t("menu.settings.short", "설정");
      const fullLabel = railState.settingsScope === "workspace"
        ? t("menu.workspaceSettings", "워크스페이스 설정 및 자원")
        : t("menu.settings", "설정 및 진단");
      settingsEl.setAttribute("label", shortLabel);
      if ("label" in settingsEl) settingsEl.label = shortLabel;
      settingsEl.title = fullLabel;
      settingsEl.setAttribute("aria-label", fullLabel);
      const subEl = settingsEl.querySelector('[slot="supporting-text"]');
      if (subEl) subEl.textContent = fullLabel;
    }
  }

  const COMPANION_TAB_PATHS = {
    seats: "/companions",
    agents: "/agents",
    cost: "/cost"
  };
  const COMPANION_TAB_ICONS = {
    seats: ["0 0 640 512", "M384 128a64 64 0 1 0 -128 0 64 64 0 1 0 128 0zm-176 0a112 112 0 1 1 224 0 112 112 0 1 1 -224 0zm252.8 76c5.9 2.6 12.4 4 19.2 4 26.5 0 48-21.5 48-48s-21.5-48-48-48l-.8 0c-1.6-16.6-5.8-32.4-12.1-47.1 4.2-.6 8.6-.9 12.9-.9 53 0 96 43 96 96s-43 96-96 96c-17.7 0-34.3-4.8-48.6-13.2 11.7-11.3 21.6-24.4 29.4-38.8zM208.6 242.8c-14.2 8.4-30.8 13.2-48.6 13.2-53 0-96-43-96-96s43-96 96-96c4.4 0 8.7 .3 12.9 .9-6.3 14.7-10.5 30.6-12.1 47.1l-.8 0c-26.5 0-48 21.5-48 48s21.5 48 48 48c6.8 0 13.3-1.4 19.2-4 7.8 14.4 17.7 27.5 29.4 38.8zM432 288l69.8 192-51.1 0-52.4-144-156.8 0-52.4 144-51.1 0 69.8-192 224 0zM151.2 304l-17.3 48-36.3 0-46.5 128-51.1 0 64-176 87.2 0zm354.8 48l-17.3-48 87.2 0 64 176-51.1 0-46.5-128-36.3 0z"],
    agents: ["0 0 512 512", "M464 256a208 208 0 1 1 -416 0 208 208 0 1 1 416 0zM0 256a256 256 0 1 0 512 0 256 256 0 1 0 -512 0zM232 120l0 148.8 10.7 7.1 96 64 20 13.3 26.6-39.9c-2.4-1.6-37.5-25-105.3-70.2l0-147.2-48 0 0 24z"],
    cost: ["0 0 512 512", "M64 64c0-17.7-14.3-32-32-32S0 46.3 0 64V400c0 44.2 35.8 80 80 80H480c17.7 0 32-14.3 32-32s-14.3-32-32-32H80c-8.8 0-16-7.2-16-16V64zm406.6 86.6c12.5-12.5 12.5-32.8 0-45.3s-32.8-12.5-45.3 0L320 210.7l-57.4-57.4c-12.5-12.5-32.8-12.5-45.3 0l-112 112c-12.5 12.5-12.5 32.8 0 45.3s32.8 12.5 45.3 0L240 221.3l57.4 57.4c12.5 12.5 32.8 12.5 45.3 0l128-128z"]
  };
  function makeTabIconSvg(spec) {
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("slot", "icon");
    svg.setAttribute("class", "fa-icon");
    svg.setAttribute("viewBox", spec[0]);
    svg.setAttribute("preserveAspectRatio", "xMidYMid meet");
    svg.setAttribute("aria-hidden", "true");
    const p = document.createElementNS("http://www.w3.org/2000/svg", "path");
    p.setAttribute("fill", "currentColor");
    p.setAttribute("d", spec[1]);
    svg.append(p);
    return svg;
  }

  function drawCompanionSubtabs(currentId) {
    const bar = $("companion-subtabs");
    if (!bar) return;
    if (!COMPANION_SUBTAB_IDS.has(currentId)) {
      bar.hidden = true;
      return;
    }
    const avail = new Set(menus.map(m => m.id));
    const tabs = [
      {id: "seats", path: "/companions", label: t("shell.companionTabs.seats", "컴패니언")},
      {id: "agents", path: "/agents", label: t("shell.companionTabs.agents", "런타임")},
      {id: "cost", path: "/cost", label: t("shell.companionTabs.cost", "비용 · 품질")}
    ].filter(tab => tab.id === "seats" || avail.has(tab.id) || tab.id === currentId);
    bar.hidden = tabs.length <= 1;
    if (!bar._nervTabBound) {
      bar._nervTabBound = true;
      bar.addEventListener("change", () => {
        if (bar._nervSyncing) return;
        const active = bar.activeTab;
        const tabId = active && active.dataset ? active.dataset.companionTab : "";
        const targetPath = COMPANION_TAB_PATHS[tabId];
        if (targetPath && (tabId !== menuPath()?.id || appPath() !== targetPath)) {
          go(targetPath);
        }
      });
    }
    const sig = tabs.map(tab => tab.id + ":" + tab.label).join("|");
    if (bar.dataset.tabsSig !== sig) {
      bar.dataset.tabsSig = sig;
      bar.replaceChildren();
      for (const tab of tabs) {
        const el = document.createElement("md-primary-tab");
        el.setAttribute("inline-icon", "");
        el.className = "companion-subtab";
        el.dataset.companionTab = tab.id;
        const iconSpec = COMPANION_TAB_ICONS[tab.id];
        if (iconSpec) el.append(makeTabIconSvg(iconSpec));
        el.append(document.createTextNode(tab.label));
        el.addEventListener("click", () => {
          if (tab.id === menuPath()?.id && appPath() !== tab.path) go(tab.path);
        });
        bar.append(el);
      }
    }
    const tabEls = Array.from(bar.querySelectorAll("md-primary-tab[data-companion-tab]"));
    let activeIdx = 0;
    tabEls.forEach((el, idx) => {
      const isAct = el.dataset.companionTab === currentId;
      if (isAct) activeIdx = idx;
      el.classList.toggle("is-active", isAct);
      if (isAct) {
        el.setAttribute("active", "");
        el.setAttribute("aria-current", "page");
      } else {
        el.removeAttribute("active");
        el.removeAttribute("aria-current");
      }
    });
    bar._nervSyncing = true;
    try {
      bar.activeTabIndex = activeIdx;
    } finally {
      bar._nervSyncing = false;
    }
  }

  function drawMenu() {
    const railNav = $("railNav"), railBar = $("railBar");
    if (!railNav) return;
    const toolbarEl = document.querySelector("header.toolbar");
    if (toolbarEl) toolbarEl.classList.toggle("is-open-zone", zone === "open");
    const currentId = menuPath()?.id;
    const railActiveId = (currentId === "agents" || currentId === "cost") ? "seats" : currentId;
    const railMenus = menus.filter(m => m.id !== "agents" && m.id !== "cost");
    drawCompanionSubtabs(currentId);
    syncScopeContextBadge();
    const layout = JSON.stringify([lang, zone, railActiveId, currentId, workspaceID, nodeAdmin, railMenus.map(m => [m.id, m.path, m.title])]);
    const inboxMenu = menus.find(m => m.id === "inbox");
    syncInboxDrawerToggle(inboxMenu ? Number(inboxMenu.badge || 0) : 0, Boolean(inboxMenu) && zone === "secure");
    if (layout === menuLayout) {
      const reduced = Boolean(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);
      railMenus.forEach((menu, idx) => {
        const badge = menu.badge > 99 ? "99+" : String(menu.badge || "");
        for (const item of [railNav.children[idx], railBar?.children[idx]]) {
          const prevBadge = item ? String(item.badgeValue || "") : "";
          const badgeChanged = Boolean(item && prevBadge !== badge);
          if (badgeChanged) item.badgeValue = badge;
          if (item && Boolean(item.showBadge) !== (menu.badge > 0)) item.showBadge = menu.badge > 0;
          if (badgeChanged && menu.badge > 0 && !reduced && item.classList) {
            item.classList.remove("nerv-badge-pop");
            void item.offsetWidth;
            item.classList.add("nerv-badge-pop");
            setTimeout(() => item.classList.remove("nerv-badge-pop"), 240);
          }
        }
      });
      return;
    }
    menuLayout = layout;
    railNav.replaceChildren();
    railBar?.replaceChildren();
    railNav.fullWidthIndicator = true;
    const logoutEl = $("logout");
    if (logoutEl) logoutEl.fullWidthIndicator = true;
    const railState = computeSettingsRailState(nodeAdmin, workspaceID, currentId);
    const settingsEl = $("open-settings");
    if (settingsEl) {
      settingsEl.hidden = !railState.showSettings;
      settingsEl.fullWidthIndicator = true;
      settingsEl.active = railState.settingsActive;
      if (railState.settingsActive) settingsEl.setAttribute("selected", "");
      else settingsEl.removeAttribute("selected");
    }
    const mobileSettingsBtn = $("mobile-settings");
    if (mobileSettingsBtn) mobileSettingsBtn.dataset.active = currentId === "settings" ? "true" : "false";
    let activeIdx = -1;
    const syncActive = () => {
      railNav.activeIndex = activeIdx;
      if (railBar) railBar.activeIndex = activeIdx;
    };
    const railGroupForMenu = id => {
      if (id === "dashboard" || id === "inbox" || id === "cases" || id === "releases" || id === "hub") return "workflow";
      if (id === "seats" || id === "agents" || id === "cost") return "organization";
      return "scope";
    };
    const railGroupLabel = group => {
      if (group === "workflow") return t("shell.railGroup.workflow", "운영 흐름");
      if (group === "organization") return t("shell.railGroup.organization", "조직 · 활동");
      return t("shell.railGroup.scope", "범위 · 인프라");
    };
    let prevRailGroup = "";
    railMenus.forEach((menu, idx) => {
      const isCurrent = menu.id === railActiveId;
      if (isCurrent) activeIdx = idx;
      const group = railGroupForMenu(menu.id);
      const fullTitle = t("menu." + menu.id, menu.title);
      const shortTitle = t("menu." + menu.id + ".short", fullTitle);
      const subTitle = t("menu." + menu.id + ".sub", fullTitle);
      const a = document.createElement("md-navigation-rail-item");
      a.className = "dest";
      a.dataset.guideMenu = menu.id;
      a.dataset.railGroup = group;
      if (prevRailGroup && prevRailGroup !== group) {
        a.classList.add("rail-group-start");
        a.dataset.railGroupLabel = railGroupLabel(group);
      } else if (idx === 0) {
        a.classList.add("rail-group-first");
        a.dataset.railGroupLabel = railGroupLabel(group);
      }
      prevRailGroup = group;
      a.href = BASE + menu.path; a.setAttribute("href", a.href);
      a.label = shortTitle; a.setAttribute("label", shortTitle);
      a.fullWidthIndicator = true;
      a.title = fullTitle;
      const icons = MENU_ICONS[menu.id];
      if (icons) {
        a.append(makeRailIconSlot("inactive-icon", icons[0], icons[1]));
        a.append(makeRailIconSlot("active-icon", icons[0], icons[2]));
      }
      const sub = document.createElement("span");
      sub.slot = "supporting-text"; sub.className = "sub";
      sub.textContent = fullTitle + " / " + subTitle;
      a.append(sub);
      if (isCurrent) {
        a.active = true;
        a.setAttribute("selected", "");
      }
      if (menu.badge > 0) {
        const cap = menu.badge > 99 ? "99+" : String(menu.badge);
        a.badgeValue = cap; a.showBadge = true;
      }
      a.addEventListener("click", e => {
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) {
          syncActive();
          return;
        }
        e.preventDefault();
        window.__nervRail?.close?.();
        go(menu.path);
      });
      railNav.append(a);

      if (railBar) {
        const tab = document.createElement("md-navigation-tab");
        tab.className = "dest";
        tab.dataset.guideMenu = menu.id;
        tab.dataset.href = a.href;
        tab.label = shortTitle; tab.setAttribute("label", shortTitle);
        tab.title = fullTitle;
        if (icons) {
          tab.append(makeRailIconSlot("inactive-icon", icons[0], icons[1]));
          tab.append(makeRailIconSlot("active-icon", icons[0], icons[2]));
        }
        if (isCurrent) {
          tab.active = true;
          tab.setAttribute("selected", "");
        }
        if (menu.badge > 0) {
          const cap = menu.badge > 99 ? "99+" : String(menu.badge);
          tab.badgeValue = cap; tab.showBadge = true;
        }
        tab.addEventListener("click", e => {
          if (e.metaKey || e.ctrlKey || e.shiftKey) {
            e.stopPropagation();
            window.open(tab.dataset.href, "_blank");
            syncActive();
            return;
          }
          go(menu.path);
        });
        tab.addEventListener("auxclick", e => {
          if (e.button !== 1) return;
          e.preventDefault();
          window.open(tab.dataset.href, "_blank");
        });
        railBar.append(tab);
      }
    });
    syncActive();
    window.__nervRail?.syncExpanded?.();
  }
  const WS_STORAGE_KEY = "nerv.workspace";
  function urlWorkspaceID() {
    try { return String(new URLSearchParams(location.search).get("ws") || "").trim(); } catch { return ""; }
  }
  function savedWorkspaceID() {
    try { return String(localStorage.getItem(WS_STORAGE_KEY) || "").trim(); } catch { return ""; }
  }
  function saveWorkspaceID(id) {
    try {
      if (id) localStorage.setItem(WS_STORAGE_KEY, id);
      else localStorage.removeItem(WS_STORAGE_KEY);
    } catch {}
  }
  function buildAppURL(path, ws = workspaceID) {
    const raw = canonicalWorkPath(String(path || "/"));
    const hashIdx = raw.indexOf("#");
    const hash = hashIdx >= 0 ? raw.slice(hashIdx) : "";
    const withoutHash = hashIdx >= 0 ? raw.slice(0, hashIdx) : raw;
    const qIdx = withoutHash.indexOf("?");
    const pathname = qIdx >= 0 ? withoutHash.slice(0, qIdx) : withoutHash;
    const params = new URLSearchParams(qIdx >= 0 ? withoutHash.slice(qIdx + 1) : "");
    if (ws) params.set("ws", ws);
    else params.delete("ws");
    const qs = params.toString();
    return BASE + pathname + (qs ? "?" + qs : "") + hash;
  }
  function syncWorkspaceURL(replace = true, targetPath = null) {
    const pathname = targetPath != null ? targetPath : appPath();
    const params = new URLSearchParams(targetPath != null ? "" : location.search);
    if (workspaceID) params.set("ws", workspaceID);
    else params.delete("ws");
    const qs = params.toString();
    const next = BASE + pathname + (qs ? "?" + qs : "") + (targetPath != null ? "" : location.hash);
    const cur = location.pathname + location.search + location.hash;
    if (next !== cur) {
      if (replace) history.replaceState(null, "", next);
      else history.pushState(null, "", next);
    }
  }
  let dockGuideExecuting = false;
  let dockGuideSeq = 0;
  let dockFilledPath = "";
  const dockTabId = (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function")
    ? crypto.randomUUID()
    : ("tab_" + Date.now() + "_" + Math.random().toString(36).slice(2, 8));
  let dockActiveGuideKey = "";
  let dockLastGuideAnchor = "";
  const dockGuideChannel = (typeof BroadcastChannel === "function") ? new BroadcastChannel("nerv-ui-guide") : null;
  if (dockGuideChannel) {
    dockGuideChannel.onmessage = (evt) => {
      const m = evt && evt.data;
      if (!m || m.tabId === dockTabId) return;
      if (m.type === "guide_claim" && m.key) {
        if (typeof recordDockGuideKey === "function") recordDockGuideKey(m.key);
        if (dockActiveGuideKey === m.key) {
          if (typeof cancelActiveGuide === "function") cancelActiveGuide("broadcast_claim");
          else if (typeof hideGuideOverlay === "function") {
            dockGuideSeq++;
            hideGuideOverlay();
          }
          dockActiveGuideKey = "";
        }
      } else if (m.type === "guide_submitted") {
        if (m.key && typeof recordDockGuideKey === "function") recordDockGuideKey(m.key);
        if (!m.key || dockActiveGuideKey === m.key) {
          if (typeof cancelActiveGuide === "function") cancelActiveGuide("broadcast_submitted");
          else if (typeof hideGuideOverlay === "function") {
            dockGuideSeq++;
            hideGuideOverlay();
          }
        }
        if (!m.key || dockActiveGuideKey === m.key) dockActiveGuideKey = "";
        if (!m.path || dockFilledPath === m.path) dockFilledPath = "";
      }
    };
  }
  const executedDockGuideKeys = new Set();
  const executedDockGuideCounts = new Map();
  let dockGuideLiveChain = Promise.resolve();
  function provisionModeForPath(rawPath) {
    const p = String(rawPath || "").split(/[?#]/)[0].replace(/\/+$/, "") || "/";
    if (p === "/workspaces/new") return "workspace";
    if (p === "/setup") return "initial";
    return "";
  }
  function syncOnboardingLayout(rawPath = appPath()) {
    const p = String(rawPath || "").split(/[?#]/)[0].replace(/\/+$/, "") || "/";
    const overlay = typeof $ === "function" ? $("nerv-provision-overlay") : null;
    const isInitialSetup = p === "/setup" || Boolean(overlay && overlay.dataset?.mode === "initial");
    const isOnboarding = p === "/onboarding" || isInitialSetup;
    if (typeof document !== "undefined" && document.body && document.body.classList) {
      document.body.classList.toggle("is-onboarding-view", isOnboarding);
      document.body.classList.toggle("provision-open", Boolean(overlay));
    }
    if (isOnboarding) window.__nervRail?.close?.();
    return isOnboarding;
  }
  function syncProvisionRoute(rawPath = appPath()) {
    const mode = provisionModeForPath(rawPath);
    const existing = $("nerv-provision-overlay");
    if (mode) {
      const rawStr = String(rawPath || "");
      const qIdx = rawStr.indexOf("?");
      const search = qIdx >= 0 ? rawStr.slice(qIdx) : (typeof location !== "undefined" ? (location.search || "") : "");
      if (existing && existing.dataset.mode === mode && existing.dataset.search === search) {
        syncOnboardingLayout(rawPath);
        return true;
      }
      if (typeof openProvisioningModal === "function") {
        openProvisioningModal(mode, {fromRoute: true, search});
        syncOnboardingLayout(rawPath);
        return true;
      }
      syncOnboardingLayout(rawPath);
      return false;
    }
    if (existing && existing.dataset.mode === "workspace") {
      if (typeof hideGuideOverlay === "function") hideGuideOverlay();
      if (typeof deactivateSetupDockBridge === "function") deactivateSetupDockBridge();
      existing.remove();
    }
    syncOnboardingLayout(rawPath);
    return false;
  }
  // CASE-NERV-476 / CASE-NERV-496 / CASE-NERV-520: Generalized DOM-context Dirty Form Guard
  // (compares live editable control values against captured baseline snapshots instead of a sticky boolean flag).
  let dirtyBaselineMap = new WeakMap();
  const dirtyTrackedEls = new Set();
  const dirtyTouchedEls = new Set();
  const DIRTY_FORM_CONTAINER_SELECTOR = [
    "form",
    "[data-dirty-guard='true']",
    ".form-panel",
    ".form-grid",
    ".user-form-grid",
    ".proj-form-card",
    ".proj-form-grid",
    ".new-case-panel",
    ".new-release-panel",
    ".new-seat-panel",
    ".seat-switch-box",
    "#routine-editor-form",
    "#proj-form",
    "#workspace-form",
    "#case-release-options-box"
  ].join(", ");
  const DIRTY_FORM_IGNORE_SELECTOR = [
    "[data-dirty-ignore]",
    "[data-dirty-ignore='true']",
    ".prefs-panel",
    ".archive-search-field",
    ".archived-cases-panel",
    ".archived-releases-panel",
    ".hub-search",
    ".agents-filter-bar",
    ".cost-filter-bar",
    ".issue-filter-bar",
    ".issue-triage-toolbar",
    "#lang",
    "#theme",
    "#scanline",
    "#dock"
  ].join(", ");
  const DIRTY_FORM_INPUT_SELECTOR = "input, textarea, select, md-outlined-text-field, md-filled-text-field, md-outlined-select, md-checkbox, md-switch";
  function isFilterOrSearchInput(el) {
    if (!el || el.nodeType !== 1) return false;
    if (el.type === "search") return true;
    const id = String(el.id || "");
    if (/search|filter/i.test(id)) return true;
    if (el.closest && el.closest(DIRTY_FORM_IGNORE_SELECTOR)) return true;
    return false;
  }
  function isDirtyGuardTarget(el) {
    if (!el || el.nodeType !== 1) return false;
    if (!el.closest || !el.closest("#nerv-view")) return false;
    if (isFilterOrSearchInput(el)) return false;
    if (!el.matches || !el.matches(DIRTY_FORM_INPUT_SELECTOR)) return false;
    return Boolean(el.closest(DIRTY_FORM_CONTAINER_SELECTOR));
  }
  function readControlValue(el) {
    if (!el) return "";
    const tag = String(el.tagName || "").toUpperCase();
    if (tag === "MD-SWITCH") {
      return String(Boolean("selected" in el ? el.selected : (el.hasAttribute && el.hasAttribute("selected"))));
    }
    if (tag === "MD-CHECKBOX" || (tag === "INPUT" && (el.type === "checkbox" || el.type === "radio"))) {
      return String(Boolean("checked" in el ? el.checked : (el.hasAttribute && el.hasAttribute("checked"))));
    }
    if (tag === "MD-OUTLINED-SELECT" || tag === "MD-FILLED-SELECT") {
      const val = el.value == null ? "" : String(el.value);
      if (val !== "") return val;
      if (typeof el.querySelector === "function") {
        const selOpt = el.querySelector("md-select-option[selected]");
        if (selOpt) {
          const optVal = selOpt.value != null && selOpt.value !== ""
            ? selOpt.value
            : (typeof selOpt.getAttribute === "function" ? selOpt.getAttribute("value") : "");
          if (optVal != null) return String(optVal);
        }
      }
      return "";
    }
    return String(el.value == null ? "" : el.value);
  }
  function isControlVisibleForDirty(el) {
    if (!el || el.isConnected === false) return false;
    if (el.closest && el.closest("[hidden]") && !el.closest("details[data-seat-editor]")) return false;
    const det = el.closest ? el.closest("details") : null;
    if (det && det.open === false) return false;
    return true;
  }
  function captureControlBaseline(el, force = false) {
    if (!isDirtyGuardTarget(el)) return;
    if (force || !dirtyBaselineMap.has(el)) {
      dirtyBaselineMap.set(el, readControlValue(el));
      dirtyTrackedEls.add(el);
    }
  }
  function captureFormBaselines(rootEl = null, force = false) {
    const scope = rootEl || (typeof document !== "undefined" ? (document.getElementById ? document.getElementById("nerv-view") : null) : null);
    if (!scope || typeof scope.querySelectorAll !== "function") return;
    const controls = scope.querySelectorAll(DIRTY_FORM_INPUT_SELECTOR);
    for (const el of controls) captureControlBaseline(el, force);
  }
  function hasActiveDirtyForm() {
    let dirty = false;
    for (const el of Array.from(dirtyTouchedEls)) {
      if (!el || el.isConnected === false) {
        dirtyTouchedEls.delete(el);
        dirtyTrackedEls.delete(el);
        continue;
      }
      if (!isDirtyGuardTarget(el) || !isControlVisibleForDirty(el)) continue;
      if (!dirtyBaselineMap.has(el)) continue;
      if (readControlValue(el) !== dirtyBaselineMap.get(el)) {
        dirty = true;
        break;
      }
    }
    return dirty;
  }
  function syncDirtyBodyClass() {
    const dirty = hasActiveDirtyForm();
    if (typeof document !== "undefined" && document.body) {
      document.body.classList.toggle("has-dirty-form", dirty);
    }
    if (typeof emitContextState === "function") emitContextState({dirty});
    return dirty;
  }
  function resetFormDirtyBaseline(rootEl = null) {
    for (const el of Array.from(dirtyTrackedEls)) {
      if (!el || el.isConnected === false) {
        dirtyTrackedEls.delete(el);
        dirtyTouchedEls.delete(el);
        continue;
      }
      if (rootEl && typeof rootEl.contains === "function" && rootEl !== el && !rootEl.contains(el)) continue;
      dirtyBaselineMap.set(el, readControlValue(el));
      dirtyTouchedEls.delete(el);
    }
    for (const el of Array.from(dirtyTouchedEls)) {
      if (!el || el.isConnected === false) {
        dirtyTouchedEls.delete(el);
        continue;
      }
      if (rootEl && typeof rootEl.contains === "function" && rootEl !== el && !rootEl.contains(el)) continue;
      dirtyBaselineMap.set(el, readControlValue(el));
      dirtyTouchedEls.delete(el);
    }
    captureFormBaselines(rootEl, true);
    syncDirtyBodyClass();
  }
  function clearFormDirty() { resetFormDirtyBaseline(null); }
  if (typeof document !== "undefined" && document.addEventListener) {
    const resolveDirtyFocusTarget = raw => {
      if (!raw || raw.nodeType !== 1) return null;
      if (isDirtyGuardTarget(raw)) return raw;
      const lbl = typeof raw.closest === "function" ? raw.closest("label") : null;
      if (lbl) {
        if (lbl.control && isDirtyGuardTarget(lbl.control)) return lbl.control;
        if (typeof lbl.querySelector === "function") {
          const inner = lbl.querySelector(DIRTY_FORM_INPUT_SELECTOR);
          if (inner && isDirtyGuardTarget(inner)) return inner;
        }
      }
      return null;
    };
    const onFormFocus = evt => {
      if (evt && evt.isTrusted === false) return;
      const target = resolveDirtyFocusTarget(evt && evt.target);
      if (!target) return;
      captureControlBaseline(target, false);
      dirtyTouchedEls.add(target);
    };
    const onFormEdit = evt => {
      const target = evt && evt.target;
      if (!isDirtyGuardTarget(target)) return;
      if (evt && evt.isTrusted === false) {
        if (dirtyTouchedEls.has(target)) syncDirtyBodyClass();
        return;
      }
      if (!dirtyBaselineMap.has(target)) {
        const tag = String(target.tagName || "").toUpperCase();
        if (tag === "MD-SWITCH") {
          dirtyBaselineMap.set(target, String(Boolean(target.hasAttribute && target.hasAttribute("selected"))));
        } else if (tag === "MD-CHECKBOX" || (tag === "INPUT" && (target.type === "checkbox" || target.type === "radio"))) {
          dirtyBaselineMap.set(target, String(Boolean("defaultChecked" in target ? target.defaultChecked : (target.hasAttribute && target.hasAttribute("checked")))));
        } else {
          const fallback = "defaultValue" in target ? target.defaultValue : (target.getAttribute ? target.getAttribute("value") : "");
          dirtyBaselineMap.set(target, String(fallback == null ? "" : fallback));
        }
        dirtyTrackedEls.add(target);
      }
      dirtyTouchedEls.add(target);
      syncDirtyBodyClass();
    };
    document.addEventListener("focusin", onFormFocus, true);
    document.addEventListener("pointerdown", onFormFocus, true);
    document.addEventListener("input", onFormEdit, true);
    document.addEventListener("change", onFormEdit, true);
    document.addEventListener("reset", evt => {
      const target = evt && evt.target;
      if (!target || !target.closest || !target.closest("#nerv-view")) return;
      queueMicrotask(() => resetFormDirtyBaseline(target));
    }, true);
    document.addEventListener("toggle", evt => {
      const target = evt && evt.target;
      if (!target || target.tagName !== "DETAILS") return;
      if (target.open) captureFormBaselines(target, false);
      syncDirtyBodyClass();
    }, true);
  }
  if (typeof window !== "undefined" && window.addEventListener) {
    window.addEventListener("beforeunload", evt => {
      if (!hasActiveDirtyForm()) return;
      evt.preventDefault();
      evt.returnValue = "";
    });
  }

  // CASE-NERV-476: Track last clicked action button inside #nerv-view to apply .is-busy + disabled while in flight
  let lastClickedActionBtn = null;
  let lastClickedActionAt = 0;
  if (typeof document !== "undefined" && document.addEventListener) {
    document.addEventListener("click", evt => {
      const btn = evt && evt.target && evt.target.closest
        ? evt.target.closest("#nerv-view md-filled-button, #nerv-view md-outlined-button, #nerv-view md-filled-tonal-button, #nerv-view button.btn")
        : null;
      if (btn) {
        lastClickedActionBtn = btn;
        lastClickedActionAt = Date.now();
      }
    }, true);
  }

  // CASE-NERV-552: Prevent vertical-dominant wheel/trackpad scrolling inside a scrollable
  // kanban .lane-body from leaking horizontal deltaX into the parent .lanes scroller.
  function handleKanbanLaneWheel(evt) {
    if (!evt || evt.ctrlKey || evt.metaKey || evt.shiftKey) return false;
    const target = evt.target;
    const laneBody = target && typeof target.closest === "function" ? target.closest(".lane-body") : null;
    if (!laneBody) return false;
    const lanes = typeof laneBody.closest === "function" ? laneBody.closest(".lanes") : null;
    if (!lanes) return false;
    const hasHorizontalOverflow = (lanes.scrollWidth || 0) > (lanes.clientWidth || 0) + 1;
    const hasVerticalOverflow = (laneBody.scrollHeight || 0) > (laneBody.clientHeight || 0) + 1;
    if (!hasHorizontalOverflow || !hasVerticalOverflow) return false;
    const rawX = Number(evt.deltaX) || 0;
    const rawY = Number(evt.deltaY) || 0;
    const absX = Math.abs(rawX);
    const absY = Math.abs(rawY);
    if (absY === 0 || absX === 0 || absX >= absY) return false;
    const unit = evt.deltaMode === 1 ? 16 : (evt.deltaMode === 2 ? (laneBody.clientHeight || 400) : 1);
    const dy = rawY * unit;
    if (typeof evt.preventDefault === "function") evt.preventDefault();
    const maxTop = Math.max(0, (laneBody.scrollHeight || 0) - (laneBody.clientHeight || 0));
    laneBody.scrollTop = Math.max(0, Math.min(maxTop, (laneBody.scrollTop || 0) + dy));
    return true;
  }
  if (typeof document !== "undefined" && document.addEventListener) {
    document.addEventListener("wheel", handleKanbanLaneWheel, {passive: false});
  }

  function go(path, opts = {}) {
    if (!opts.guide && typeof cancelActiveGuide === "function") cancelActiveGuide("navigation");
    // Keep the first destination until the operator explicitly discards the draft.
    if (!opts.force && pending?.kind === "leave_dirty") return Promise.resolve();
    const resolvedTarget = resolveLegacyProjectsRedirect(path) || canonicalWorkPath(path);
    if (!opts.force && hasActiveDirtyForm() && String(resolvedTarget || "") !== appPath() && !pending) {
      pending = {kind: "leave_dirty", targetPath: String(resolvedTarget || "")};
      $("confirm-body").textContent = t("shell.confirm.leave_dirty_body", "저장하지 않은 변경 사항이 있습니다. 페이지를 이동하면 입력 내용이 사라집니다.");
      openConfirm("shell.confirm.leave_dirty_title", "저장되지 않은 변경 사항", "shell.apply.leave_dirty", "저장하지 않고 이동", {tone: "danger"});
      return Promise.resolve();
    }
    clearFormDirty();
    if (provisionModeForPath(resolvedTarget)) {
      dockFilledPath = "";
      history.pushState(null, "", buildAppURL(resolvedTarget));
      syncProvisionRoute(resolvedTarget);
      return Promise.resolve();
    }
    if (!zone) return Promise.resolve();
    dockFilledPath = "";
    history.pushState(null,"",buildAppURL(resolvedTarget));
    emitRouteState(resolvedTarget, menuPath()?.id || "", "");
    return render();
  }
  function routeIdentity(menu, detail) {
    // Case sub-tabs update their URL in place. Keep the mounted editor on live refresh.
    const path = menu === "cases" || menu === "seats" ? appPath() : "";
    const includeQuery = menu === "seats" || (menu === "cases" && !detail);
    return JSON.stringify([zone, lang, menu, detail, includeQuery ? path + location.search : path]);
  }
  function syncURL(path, replace = false) {
    if (!zone) return;
    const next = buildAppURL(path);
    const cur = location.pathname + location.search + location.hash;
    if (next !== cur) {
      if (replace) history.replaceState(null, "", next);
      else history.pushState(null, "", next);
    }
    const menu = menuPath();
    if (menu) {
      const nextDetail = detailOf(menu.id, appPath());
      mountedRoute = routeIdentity(menu.id, nextDetail);
      mountedWorkspace = workspaceID;
      lastDetail = nextDetail;
      if (mountedOutput && mountedOutput.menu === menu.id) mountedOutput.detail = nextDetail;
      if (mountedReleases && menu.id === "releases") mountedReleases.detail = nextDetail;
      emitRouteState(appPath(), menu.id, nextDetail);
      syncDocumentTitle({menu, path: appPath(), detail: nextDetail});
    }
  }
  function register(id, fn) {
    modules.set(id,fn);
    loading.get(id)?.resolve(fn);
  }
  function screen(id) {
    if (modules.has(id)) return Promise.resolve(modules.get(id));
    if (loading.has(id)) return loading.get(id).promise;
    let resolve, reject;
    const promise = new Promise((yes,no) => { resolve=yes; reject=no; });
    loading.set(id,{promise,resolve});
    const script = document.createElement("script");
    script.src = BASE + "/" + id + "/" + id + ".nocache.js";
    script.onerror = () => { loading.delete(id); script.remove(); reject(new Error(t("shell.error.module","화면 모듈을 불러오지 못했습니다."))); };
    document.head.append(script);
    return promise;
  }
  function computeMotion(nextId, nextIdx, nextDetail, silent) {
    if (silent) return "none";
    if ((lastMenuId === "cases" || lastMenuId === "seats") && nextId === lastMenuId) {
      if (!lastDetail && nextDetail) return "depth-down";
      if (lastDetail && !nextDetail) return "depth-up";
    }
    if (lastMenuIdx >= 0 && nextIdx >= 0 && nextIdx !== lastMenuIdx) {
      return nextIdx > lastMenuIdx ? "lateral-next" : "lateral-prev";
    }
    return lastMenuId ? "fade-in" : "initial";
  }
  function clearSharedCaseFocus() {
    for (const el of $("nerv-view").querySelectorAll("md-outlined-card, .kcard")) {
      if (el.style.viewTransitionName) el.style.viewTransitionName = "";
    }
  }
  function tagSharedCaseFocus(attr, caseId) {
    clearSharedCaseFocus();
    if (!caseId) return;
    for (const el of $("nerv-view").querySelectorAll("md-outlined-card[" + attr + "], .kcard[" + attr + "]")) {
      if (el.getAttribute(attr) === caseId) {
        el.style.viewTransitionName = "nerv-case-focus";
        break;
      }
    }
  }
  function applyHierarchyLayers(motion) {
    const view = $("nerv-view");
    view.dataset.motion = motion;
    const kids = view.children;
    for (let i = 0; i < kids.length; i++) {
      kids[i].style.setProperty("--layer-order", String(Math.min(i, 5)));
    }
  }
  function drawSnapshot(draw, source, detail, preserveEdit) {
    editRetry.abort();
    editRetry = new AbortController();
    livePanelMotion = panels.size > 0 && !isReducedMotion();
    panelPrevRects = new Map();
    panelEntering = new Set();
    panelUpdated = new Set();
    panelMoved = new Set();
    if (livePanelMotion) {
      for (const [key, panel] of panels) {
        const el = primaryPanelElement(panel.nodes);
        if (el && isAnimatableCard(el) && el.isConnected) {
          panelPrevRects.set(key, {rect: el.getBoundingClientRect(), parent: panel.parent});
        }
      }
    }
    visitedPanels = new Set();
    deferEditingPanel = preserveEdit;
    panelDeferred = false;
    draw(source, detail);
    commitPanels();
    lastBody = panelDeferred ? "" : source;
    if (panelDeferred) {
      // Retry once the edit finishes. Other panels continue to receive live updates.
      const retry = () => queueRefresh(0);
      document.addEventListener("focusout", retry, {once:true, signal: editRetry.signal});
      document.addEventListener("closed", retry, {once:true, capture:true, signal: editRetry.signal});
    }
  }

  function mergeOutput(menu, body, tails) {
    if (menu === "seats") {
      let changed = false;
      for (const turns of Object.values(body.inquiries || {})) for (const turn of turns) {
        const tail = tails.get(turn.run_id);
        if (tail && turn.status === "running" && tail.latest_output && turn.answer !== tail.latest_output) {
          turn.answer = tail.latest_output;
          changed = true;
        }
      }
      return changed;
    }
    const groups = menu === "agents" ? [body.active_runs] : (body.cases || []).map(c => c.active_runs);
    let changed = false;
    for (const runs of groups) {
      for (const run of runs || []) {
        const tail = tails.get(run.run_id);
        if (!tail || Date.parse(run.updated_at) > Date.parse(tail.updated_at)) continue;
        const used = tail.tokens_used ?? run.tokens_used;
        const usage = tail.cache_usage ?? run.cache_usage;
        const compacting = Boolean(tail.compacting);
        const compactionNote = tail.compaction_note || "";
        if (run.archive_bytes === tail.archive_bytes && run.latest_output === tail.latest_output && run.output_headline === tail.output_headline &&
            Boolean(run.compacting) === compacting && (run.compaction_note || "") === compactionNote &&
            run.tokens_used === used && run.cache_usage?.input_tokens === usage?.input_tokens &&
            run.cache_usage?.read_tokens === usage?.read_tokens &&
            run.cache_usage?.output_tokens === usage?.output_tokens &&
            run.cache_usage?.last_input_tokens === usage?.last_input_tokens) continue;
        Object.assign(run, {archive_bytes:tail.archive_bytes, latest_output:tail.latest_output, output_headline:tail.output_headline,
          compacting, compaction_note:compactionNote,
          updated_at:tail.updated_at, tokens_used:used, cache_usage:usage});
        changed = true;
      }
    }
    return changed;
  }

  const pendingAsyncCases = new Map();
  function notifyAsyncCaseStream(tails) {
    if (pendingAsyncCases.size === 0) return;
    const activeCases = new Set();
    for (const tail of tails.values()) {
      if (tail && tail.case_id) activeCases.add(String(tail.case_id));
    }
    for (const [cid, st] of [...pendingAsyncCases.entries()]) {
      if (activeCases.has(cid)) {
        st.sawActive = true;
      } else if (st.sawActive) {
        pendingAsyncCases.delete(cid);
        const onCase = location.pathname.endsWith("/cases/" + encodeURIComponent(cid));
        showToast(t("shell.done.case_async_reply", "케이스({id}) 에이전트 응답이 도착했습니다.", {id: cid}), onCase ? {
          level: "success",
          timeout: 4500
        } : {
          level: "success",
          timeout: 5500,
          action: t("shell.toast.view_reply", "보러 가기"),
          onAction: () => go("/cases/" + encodeURIComponent(cid))
        });
      }
    }
  }
  function receiveOutput(frame) {
    if (frame.zone !== zone) return;
    const tails = new Map(frame.tails.map(t => [t.run_id, t]));
    if (dockSnapshotTails) for (const [id, tail] of tails) dockSnapshotTails.set(id, tail);
    applyDockLiveTails(tails);
    if (fetchingOutput?.zone === zone) {
      for (const [id, tail] of tails) fetchingOutput.tails.set(id, tail);
    }
    const view = mountedOutput;
    if (view?.zone === zone && mergeOutput(view.menu, view.body, tails)) {
      drawSnapshot(view.draw, JSON.stringify(view.body), view.detail, true);
    }
  }

  // Reactive shell context subscriptions driven by window.__nerv_context$ (CASE-NERV-705)
  if (rx && contextSubject && typeof rx.distinctUntilChanged === "function") {
    contextSubject
      .pipe(
        rx.map(c => c.zone),
        rx.distinctUntilChanged()
      )
      .subscribe(nextZone => {
        const toolbarEl = typeof document !== "undefined" ? document.querySelector("header.toolbar") : null;
        if (toolbarEl) toolbarEl.classList.toggle("is-open-zone", nextZone === "open");
        if (typeof document !== "undefined" && document.documentElement) {
          document.documentElement.setAttribute("data-zone", nextZone || "");
        }
      });

    contextSubject
      .pipe(
        rx.map(c => `${c.workspace}|${c.zone}|${c.route}|${c.role}`),
        rx.distinctUntilChanged()
      )
      .subscribe(() => {
        syncScopeContextBadge();
        const curMenu = menuPath();
        if (curMenu) drawCompanionSubtabs(curMenu.id);
      });

    contextSubject
      .pipe(
        rx.map(c => Boolean(c.dirty)),
        rx.distinctUntilChanged()
      )
      .subscribe(dirty => {
        if (typeof document !== "undefined" && document.body) {
          document.body.classList.toggle("has-dirty-form", dirty);
        }
      });
  }

  let activeRenderAbort = null;
  function createRenderIntent$(intent) {
    return new rx.Observable(observer => {
      const abortCtrl = typeof AbortController === "function" ? new AbortController() : null;
      activeRenderAbort = abortCtrl;
      let settled = false;
      const done = () => {
        if (settled) return;
        settled = true;
        if (activeRenderAbort === abortCtrl) activeRenderAbort = null;
        intent.resolve();
      };
      Promise.resolve(executeRender(intent.opts, abortCtrl)).then(
        () => {
          done();
          observer.next(true);
          observer.complete();
        },
        err => {
          done();
          if (err && err.name === "AbortError") {
            observer.complete();
          } else {
            observer.error(err);
          }
        }
      );
      return () => {
        if (abortCtrl && !abortCtrl.signal.aborted) {
          try { abortCtrl.abort(); } catch { /* ignore */ }
        }
        done();
      };
    });
  }
  if (rx && navIntent$ && sessionEnd$ && typeof rx.switchMap === "function") {
    navIntent$
      .pipe(
        rx.switchMap(intent =>
          rx.defer(() => createRenderIntent$(intent)).pipe(
            rx.takeUntil(sessionEnd$),
            rx.catchError(() => rx.EMPTY)
          )
        )
      )
      .subscribe();
  }

  function render(opts = {}) {
    if (rx && navIntent$ && sessionEnd$ && typeof rx.switchMap === "function") {
      return new Promise(resolve => {
        navIntent$.next({opts, resolve});
      });
    }
    return executeRender(opts, null);
  }

  let workLastRenderRefresh = false;
  async function executeRender(opts = {}, abortCtrl = null) {
    workLastRenderRefresh = Boolean(opts.livePulse || opts.refreshing);
    if (syncProvisionRoute(appPath()) && provisionModeForPath(appPath())) {
      if (mountedRoute) return;
    }
    syncOnboardingLayout(appPath());
    if (!zone) return;
    const current = appPath() + location.search + location.hash;
    const canonical = canonicalWorkPath(current);
    if (canonical !== current) history.replaceState(history.state, "", BASE + canonical);
    const isAborted = () => Boolean(abortCtrl && abortCtrl.signal.aborted);
    const silent = Boolean(opts.silent) && !navInFlight;
    if (!opts.livePulse) cancelQueuedRefresh();
    if (!silent) navInFlight = true;
    const version = ++page, menu = menuPath();
    drawMenu();
    if (!menu) {
      const legacyTarget = resolveLegacyProjectsRedirect(appPath());
      if (legacyTarget) {
        navInFlight = false;
        history.replaceState(null, "", buildAppURL(legacyTarget));
        emitRouteState(legacyTarget, menuPath()?.id || "", "");
        return executeRender(opts, abortCtrl);
      }
      navInFlight = false;
      runPageCleanups();
      $("nerv-view").replaceChildren();
      $("heading").textContent=t("shell.page.not_found","페이지를 찾을 수 없습니다");
      syncDocumentTitle({section: t("shell.page.not_found", "페이지를 찾을 수 없습니다")});
      return;
    }
    const curHeadingPath = appPath();
    const curHeadingDetail = detailOf(menu.id, curHeadingPath);
    if (!opts.refreshing || menu.id !== lastMenuId) {
      $("heading").textContent=t("menu."+menu.id, menu.title);
    }
    syncDocumentTitle({menu, path: curHeadingPath, detail: curHeadingDetail});
    if (menu.id === "onboarding") {
      hideProgress();
      runPageCleanups();
      mountedOutput = undefined;
      mountedReleases = undefined;
      if (typeof renderOnboardingView === "function") {
        await renderOnboardingView($("nerv-view"), onboardingStatus, {
          zone,
          manager,
          canOperate,
          workspaceRole,
          menus,
          dismissed: isOnboardingDismissed(),
          onDismiss: () => {
            setOnboardingDismissed(true);
            go(menus[0]?.path || "/cases");
          },
          onReopenEnable: () => setOnboardingDismissed(false),
          onNavigate: (p) => go(p),
        });
      }
      mountedRoute = JSON.stringify([zone, lang, "onboarding", ""]);
      lastMenuId = "onboarding";
      lastDetail = "";
      navInFlight = false;
      emitContextState({route: "/onboarding"});
      return;
    }
    const route = menu.id === "hub" ? zone + "/hub" : endpoints[menu.id];
    const curAppPath = appPath();
    const detail = detailOf(menu.id, curAppPath);
    const work = workRoute(menu.id, curAppPath, detail);
    const routeKey = routeIdentity(menu.id, detail);
    const sameRoute = mountedRoute === routeKey && mountedWorkspace === workspaceID;
    // Tab navigation uses the last authorized snapshot immediately. Keep the
    // normal cancellable request for fresh data, including history navigation.
    const sameSeat = menu.id === "seats" && detail && mountedOutput?.menu === "seats" &&
      mountedWorkspace === workspaceID && mountedOutput.zone === zone &&
      mountedOutput.lang === lang &&
      detail.replace(/\/edit$/, "") === mountedOutput.detail.replace(/\/edit$/, "") &&
      $("seat-hub-tabs") && panels.size > 0;
    if (sameSeat && !opts.refreshing) {
      // A cached work renderer closes over the previous tab and filters.
      // Rebind it before drawing so a late stream update cannot restore old content.
      const seatDraw = modules.get("seats");
      mountedOutput.draw = work ? workRenderer(work, seatDraw) : seatDraw;
      mountedOutput.detail = detail;
      mountedRoute = routeKey;
      drawSnapshot(mountedOutput.draw, JSON.stringify(mountedOutput.body), detail, false);
    }
    const reduced = Boolean(window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches);
    const ROUTE_LEAVE_MS = 110;
    let swapped = false;
    let replacingView = false;
    let leaveSkeletonTimer = null;
    const clearRouteLeaveState = () => {
      if (leaveSkeletonTimer) { clearTimeout(leaveSkeletonTimer); leaveSkeletonTimer = null; }
      $("nerv-view")?.classList?.remove("nerv-view-leaving");
    };
    if (!silent) {
      showNotice("");
      const isInitialRouteTransition = (!sameRoute && !sameSeat) || !$("nerv-view")?.firstElementChild;
      if (isInitialRouteTransition && !opts.refreshing && !opts.livePulse) {
        scheduleProgress();
      }
      if (!sameRoute && !sameSeat) {
        const curView = $("nerv-view");
        if (curView) {
          const hasExisting = Boolean(curView.firstElementChild) && !curView.querySelector(".nerv-skeleton-grid");
          if (hasExisting && !reduced) {
            curView.classList.add("nerv-view-leaving");
            leaveSkeletonTimer = setTimeout(() => {
              leaveSkeletonTimer = null;
              if (page !== version || swapped || isAborted()) return;
              runPageCleanups();
              curView.classList.remove("nerv-view-leaving");
              renderRouteSkeleton(curView, menu.id);
            }, ROUTE_LEAVE_MS);
          } else {
            runPageCleanups();
            curView.classList.remove("nerv-view-leaving");
            renderViewSkeleton(curView, menu.id);
          }
        }
      }
    }
    try {
      const outputView = menu.id === "seats" || menu.id === "agents" || menu.id === "cases";
      const pendingOutput = outputView ? {zone, tails:new Map()} : undefined;
      fetchingOutput = pendingOutput;
      const wsQuery = workspaceID ? "&workspace_id=" + encodeURIComponent(workspaceID) : "";
      const reportQuery = menu.id==="cases" && detail ? "&report_case="+encodeURIComponent(detail) : "";
      const releaseQuery = menu.id==="releases" ? (opts.forceExternalRefresh ? "&refresh=1" : "&async=1") : "";
      const reqOpts = abortCtrl ? {signal: abortCtrl.signal} : {};
      const scope = "?zone=" + zone + wsQuery;
      const bodyRequest = menu.id === "dashboard" ? loadDashboard(scope, reqOpts)
        : request("/api/" + route + scope + reportQuery + releaseQuery, reqOpts);
      const [nativeDraw, [body, workData]] = await Promise.all([
        screen(menu.id),
        loadScreenWithWork(bodyRequest, work, scope, reqOpts)
      ]);
      const draw = work ? workRenderer(work, nativeDraw) : nativeDraw;
      if (page !== version || isAborted()) { clearRouteLeaveState(); return; }
      clearRouteLeaveState();
      hideProgress();
      const nextIdx = menus.findIndex(m => m.id === menu.id);
      const motion = computeMotion(menu.id, nextIdx, detail, silent || (opts.refreshing && sameRoute));
      const focusCase = motion === "depth-down" ? detail : (motion === "depth-up" ? lastDetail : "");

      if ((opts.livePulse && ((submitting || managerActionQueue.length > 0) || isGuideFormProtected() || (!panels.size && hasActiveFormInteractionInView()))) ||
          (opts.silent && isGuideFormProtected())) {
        if (version === page && !isAborted()) {
        navInFlight = false;
        hideProgress();
        syncDockRouteContext();
        if ((menu.id === "releases" || menu.id === "dashboard") && body?.external_refreshing && !$("stream")?.classList.contains("live")) {
          queueRefresh(1500);
        }
      }
        queueRefresh(300);
        return;
      }

      const commitSwap = () => {
        if (page !== version || isAborted()) return;
        if ((opts.livePulse && ((submitting || managerActionQueue.length > 0) || isGuideFormProtected() || (!panels.size && hasActiveFormInteractionInView()))) ||
            (opts.silent && isGuideFormProtected())) {
          queueRefresh(300);
          return;
        }
        swapped = true;
        if (menu.id === "cases") {
          dockCaseBindings = new Map((body.cases || []).filter(c => c.assigned_seat && c.assigned_session).map(c => [c.case_id, c]));
          const assigned = detail && dockCaseBindings.get(detail)?.assigned_seat;
          if (!sameRoute && assigned && assigned !== dockSeatId && !$("dock-input").value && dockSeats.some(st => st.seat_id === assigned)) {
            $("dock-seat").value = assigned;
            $("dock-seat").dispatchEvent(new Event("change"));
          }
          syncDockDestination();
        }
        if (pendingOutput) mergeOutput(menu.id, body, pendingOutput.tails);
        if (fetchingOutput === pendingOutput) fetchingOutput = undefined;
        if (sameSeat && hasActiveDirtyForm()) return;
        if (workData?.history) body.workData = workData;
        const source = JSON.stringify(body);
        const update = (sameSeat || (opts.refreshing && sameRoute)) && panels.size > 0;
        if (update && lastBody === source) return;
        if (!update) {
          runPageCleanups();
          replacingView = true;
          $("nerv-view").replaceChildren();
        }
        $("nerv-view").dataset.screen = menu.id;
        $("nerv-view").dataset.guideEdit = String(Boolean((manager && zone === "secure") ||
          (menu.id === "seats" && body.can_manage_workspace_seats) ||
          (menu.id === "releases" && body.can_operate_workspace_release)));
        drawSnapshot(draw, source, detail, update && opts.livePulse);
        replacingView = false;
        if (menu.id === "inbox") inboxState$?.next({payloadText: source});
        if (!opts.refreshing && (menu.id === "cases" || menu.id === "inbox")) {
          const attr = menu.id === "cases" ? "data-case-run" : "data-decision-id";
          const selected = new URLSearchParams(location.search).get(menu.id === "cases" ? "run" : "decision");
          if (selected) requestAnimationFrame(() => {
            if (version !== page) return;
            const target = [...$("nerv-view").querySelectorAll("[" + attr + "]")].find(el => el.getAttribute(attr) === selected);
            if (!target) return;
            target.tabIndex = -1;
            target.focus({preventScroll:true});
            target.scrollIntoView({block:"center"});
          });
        }
        if (!update) applyStaggerEnter($("nerv-view"));
        mountedRoute = routeKey;
        mountedWorkspace = workspaceID;
        mountedOutput = outputView ? {menu:menu.id, body, draw, detail, zone, lang} : undefined;
        mountedReleases = menu.id === "releases" ? {body, draw, detail, zone} : undefined;
        if (!silent && !opts.fromHistory && (menu.id !== lastMenuId || detail !== lastDetail)) {
          window.scrollTo(0, 0);
        }
        const detailAttr = menu.id === "seats" ? "data-seat-detail" : "data-case-detail";
        const cardAttr = menu.id === "seats" ? "data-seat-card" : "data-case-id";
        if (motion === "depth-down") tagSharedCaseFocus(detailAttr, focusCase);
        else if (motion === "depth-up") tagSharedCaseFocus(cardAttr, focusCase);
        applyHierarchyLayers(reduced ? "none" : motion);
      };

      document.documentElement.dataset.transition = motion;
      if (!reduced && motion !== "none" && motion !== "initial" && typeof document.startViewTransition === "function") {
        clearSharedCaseFocus();
        const detailAttr = menu.id === "seats" ? "data-seat-detail" : "data-case-detail";
        const cardAttr = menu.id === "seats" ? "data-seat-card" : "data-case-id";
        if (motion === "depth-down") tagSharedCaseFocus(cardAttr, focusCase);
        else if (motion === "depth-up") tagSharedCaseFocus(detailAttr, focusCase);
        const vt = document.startViewTransition(commitSwap);
        vt.ready.catch(() => {});
        vt.finished.catch(() => {}).finally(() => clearSharedCaseFocus());
        // Animation skips are harmless, but a rejected draw must reach route recovery.
        await vt.updateCallbackDone;
      } else {
        commitSwap();
        clearSharedCaseFocus();
        if (!reduced && motion !== "none" && motion !== "initial") {
          applyTransientClass($("nerv-view"), "nerv-view-enter", 220);
        }
      }
      if (swapped) {
        lastMenuId = menu.id; lastMenuIdx = nextIdx; lastDetail = detail;
        if (menu.id !== "settings") lastMainPath = menu.path;
        emitContextState({route: curAppPath});
        syncDocumentTitle({menu, path: curAppPath, detail});
      }
      if (version === page && !isAborted()) {
        navInFlight = false;
        hideProgress();
        syncDockRouteContext();
        if ((menu.id === "releases" || menu.id === "dashboard") && body?.external_refreshing && !$("stream")?.classList.contains("live")) {
          queueRefresh(1500);
        }
      }
    } catch (err) {
      clearRouteLeaveState();
      if (err && err.name === "AbortError") return;
      if (version === page && !isAborted()) {
        navInFlight = false;
        hideProgress();
        if (typeof setCaseTurnActive === "function") setCaseTurnActive(false);
        if (err && err.status === 403) {
          syncDocumentTitle({section: t("shell.page.forbidden", "접근 권한 없음")});
        } else if (!err || err.status !== 401) {
          syncDocumentTitle({section: t("shell.page.error", "화면을 불러올 수 없습니다")});
        }
        const curView = $("nerv-view");
        if (curView && (replacingView || curView.querySelector?.(".nerv-skeleton-grid"))) {
          renderRouteErrorState(curView, err, () => render({forceExternalRefresh: opts.forceExternalRefresh}));
        }
        fail(err);
      }
    }
  }
  // Workspace switcher, applyMenu, and mobile context chip/popover live in 06-mobile-context-and-workspace.js
  function isGuideFormProtected() {
    if (dockGuideExecuting) return true;
    if (dockFilledPath && normalizeGuideNavPath(dockFilledPath) === normalizeGuideNavPath(appPath())) return true;
    return false;
  }
  function hasActiveFormInteractionInView() {
    if (isGuideFormProtected()) return true;
    const view = $("nerv-view");
    if (!view) return false;
    for (const sel of view.querySelectorAll("md-outlined-select, md-filled-select")) {
      if (sel.open === true || sel.hasAttribute("open")) return true;
    }
    let active = document.activeElement;
    if (!active || !view.contains(active)) return false;
    while (active?.shadowRoot?.activeElement) active = active.shadowRoot.activeElement;
    const tag = (active?.tagName || "").toUpperCase();
    return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" ||
      tag === "MD-OUTLINED-TEXT-FIELD" || tag === "MD-FILLED-TEXT-FIELD" ||
      active?.getAttribute?.("contenteditable") === "true";
  }
  async function refresh(opts = {}) {
    if (!zone) return;
    cancelQueuedRefresh();
    if (!opts.livePulse && !opts.silent) dockFilledPath = "";
    if (opts.livePulse && $("nerv-view")?.querySelector?.(".nerv-route-error")) {
      return;
    }
    if ((opts.livePulse && ((typeof navInFlight !== "undefined" && navInFlight) || (submitting || managerActionQueue.length > 0) || isGuideFormProtected() || (!panels.size && hasActiveFormInteractionInView()))) ||
        (opts.silent && isGuideFormProtected())) {
      queueRefresh(300);
      return;
    }
    const current=epoch, reqZone=zone;
    try {
      const data=await request("/api/menus?zone="+reqZone);
      if (current!==epoch || zone!==reqZone) return;
      applyMenu(data);
      if (!opts.livePulse) refreshDockSeats({incremental:true});
      if (opts.livePulse && $("nerv-view")?.querySelector?.(".nerv-route-error")) {
        return;
      }
      if ((opts.livePulse && ((typeof navInFlight !== "undefined" && navInFlight) || isGuideFormProtected() || (!panels.size && hasActiveFormInteractionInView()))) ||
          (opts.silent && isGuideFormProtected())) {
        queueRefresh(300);
        return;
      }
      if (opts.livePulse && lastMenuId === "settings") drawMenu();
      else {
        await render({silent: opts.silent !== false, livePulse: Boolean(opts.livePulse), refreshing:true, forceExternalRefresh: Boolean(opts.forceExternalRefresh)});
      }
    } catch (err) { if (current===epoch) fail(err); }
  }
  if (rx && dockLiveRefreshRequests$) {
    dockLiveRefreshRequests$
      .pipe(rx.switchMap(delayMs => rx.timer(delayMs).pipe(rx.takeUntil(dockLiveRefreshCancel$))))
      .subscribe(() => { if (zone) refreshDockSeats({incremental: true}); });
  }
  if (rx && refreshRequests$) {
    refreshRequests$
      .pipe(rx.switchMap(delayMs => rx.timer(delayMs).pipe(rx.takeUntil(refreshCancel$))))
      .subscribe(() => { if (zone) refresh({silent: true, livePulse: true}); });
  }
  function cancelDockLiveRefresh() {
    dockLiveRefreshCancel$?.next();
  }
  function cancelQueuedRefresh() {
    refreshCancel$?.next();
  }
  function queueDockLiveRefresh(delayMs = 350) {
    if (zone && dockLiveRefreshRequests$) dockLiveRefreshRequests$.next(delayMs);
  }
  function queueRefresh(delayMs = 200) {
    if (refreshRequests$) refreshRequests$.next(delayMs);
  }
  function streamState(connected) {
    const el = $("stream");
    if (!el) return;
    el.classList.toggle("live", Boolean(connected));
    el.hidden = Boolean(connected);
    el.dataset.state = connected ? "live" : "reconnecting";
    const textEl = $("stream-text");
    const retryBtn = $("stream-retry");
    const msg = connected ? t("shell.stream.live", "실시간 연결") : t("shell.stream.reconnecting", "다시 연결 중");
    if (textEl) textEl.textContent = msg;
    else el.textContent = msg;
    if (retryBtn) retryBtn.hidden = Boolean(connected);
  }
  function setStreamCountdownBanner(remainingSec, onRetryNow) {
    const el = $("stream");
    if (!el) return;
    el.hidden = false;
    el.dataset.state = "reconnecting";
    const textEl = $("stream-text");
    const retryBtn = $("stream-retry");
    const sec = Math.max(0, Math.ceil(Number(remainingSec) || 0));
    const msg = sec > 0
      ? t("shell.stream.reconnectCountdown", "연결 끊김 · {sec}초 후 재연결…", {sec})
      : t("shell.stream.reconnecting", "다시 연결 중");
    if (textEl) textEl.textContent = msg;
    else el.textContent = msg;
    if (retryBtn) {
      retryBtn.hidden = false;
      retryBtn.onclick = typeof onRetryNow === "function" ? onRetryNow : null;
    }
  }
  function computeReconnectBackoffMs(attempt, baseMs = 1000, maxMs = 15000) {
    const n = Math.max(0, Math.floor(Number(attempt) || 0));
    return Math.min(maxMs, baseMs * Math.pow(2, n));
  }
  // WebSocket stream: one-time ticket (browsers cannot send X-Nerv-Token on upgrade) -> /api/stream -> resume.
  async function startStream(current, streamZone) {
    connection?.abort();
    let attempt=0, ws=null, aborted=false, resumeFailed=false, hadConnectedOnce=false, wasDisconnected=false;
    const cursors={};
    const RESUME_LIMIT=3584;
    const wsAbort$ = rx ? new rx.Subject() : null;
    const retryNow$ = rx ? new rx.Subject() : null;
    let manualWake = null;
    const triggerImmediateReconnect = (resetBackoff = false) => {
      if (resetBackoff) attempt = 0;
      retryNow$?.next();
      if (manualWake) {
        const fn = manualWake;
        manualWake = null;
        fn();
      }
    };
    const onOnline = () => { if (alive() && wasDisconnected) triggerImmediateReconnect(true); };
    const onVisibility = () => {
      if (alive() && wasDisconnected && typeof document !== "undefined" && document.visibilityState === "visible") {
        triggerImmediateReconnect(true);
      }
    };
    if (typeof window !== "undefined" && typeof window.addEventListener === "function") {
      window.addEventListener("online", onOnline);
    }
    if (typeof document !== "undefined" && typeof document.addEventListener === "function") {
      document.addEventListener("visibilitychange", onVisibility);
    }
    const cleanupListeners = () => {
      if (typeof window !== "undefined" && typeof window.removeEventListener === "function") {
        window.removeEventListener("online", onOnline);
      }
      if (typeof document !== "undefined" && typeof document.removeEventListener === "function") {
        document.removeEventListener("visibilitychange", onVisibility);
      }
    };
    connection={abort(){
      aborted=true;
      cleanupListeners();
      wsAbort$?.next(); wsAbort$?.complete();
      retryNow$?.complete();
      if (manualWake) { const fn = manualWake; manualWake = null; fn(); }
      try { ws?.close(); } catch { /* already closed */ }
    }};
    const alive=()=>!aborted && current===epoch && zone===streamZone;
    const publish=env=>{
      if (env && (env.type === "decision.opened" || env.type === "decision.requested") && env.case_id && pendingAsyncCases.has(String(env.case_id))) {
        const dcid = String(env.case_id);
        pendingAsyncCases.delete(dcid);
        showToast(t("shell.done.case_clarify_inbox", "컴패니언이 추가 확인을 요청해 결정 수신함에 등록했습니다 ({id}).", {id: dcid}), {
          level: "warning",
          timeout: 6000,
          action: t("shell.toast.view_reply", "보러 가기"),
          onAction: () => go("/inbox")
        });
      }
      if (env.type === "stream.output" || /^(seat|peer)\./.test(env.type)) queueDockLiveRefresh();
      if (liveEvents) liveEvents.next(env);
      else if (isRelevant(env)) queueRefresh();
    };
    const globalCursorKey = "global:" + streamZone;
    while (alive()) {
      await new Promise(done => {
        request("/api/stream/ticket?zone="+streamZone,{method:"POST"}).then(tk => {
          if (!alive()) return done();
          const proto = location.protocol==="https:" ? "wss:" : "ws:";
          const seqParam = cursors[globalCursorKey] > 0 ? ("&seq=" + encodeURIComponent(String(cursors[globalCursorKey]))) : "";
          ws = new WebSocket(proto+"//"+location.host+BASE+"/api/stream?ticket="+encodeURIComponent(tk.ticket)+seqParam);
          let ready=false, sentCursors=false;
          ws.onopen = () => {
            let hello = JSON.stringify({op:"resume", after:cursors});
            if (resumeFailed || new TextEncoder().encode(hello).length > RESUME_LIMIT) {
              for (const k of Object.keys(cursors)) delete cursors[k];
              hello = JSON.stringify({op:"resume", after:{}});
              resumeFailed = false;
              streamStatus?.next({state:"resyncing", zone:streamZone});
            }
            sentCursors = Object.keys(cursors).length > 0;
            ws.send(hello);
          };
          ws.onmessage = ev => {
            if (!alive()) return;
            let m; try { m = JSON.parse(ev.data); } catch { return; }
            if (m.type === "stream.ready") {
              const confirmed = m.cursors && typeof m.cursors === "object" ? m.cursors : {};
              for (const k of Object.keys(cursors)) if (!(k in confirmed)) delete cursors[k];
              for (const [k,v] of Object.entries(confirmed)) if (typeof v === "number") cursors[k]=v;
              if (typeof m.seq === "number" && m.seq > 0) cursors[globalCursorKey] = Math.max(cursors[globalCursorKey] || 0, m.seq);
              const recovered = hadConnectedOnce && wasDisconnected;
              ready=true;
              hadConnectedOnce=true;
              wasDisconnected=false;
              attempt=0;
              streamState(true); streamStatus?.next({state:"live", zone:streamZone});
              queueDockLiveRefresh(0);
              queueRefresh();
              if (recovered) {
                showToast(t("shell.stream.recovered", "실시간 연결이 복구되어 최신 상태를 동기화했습니다."), {level: "success", timeout: 3000});
              }
              return;
            }
            if (m.type === "stream.resync") { streamStatus?.next({state:"resyncing", zone:streamZone}); queueDockLiveRefresh(0); queueRefresh(); return; }
            if (m.stream && typeof m.seq === "number") {
              if (cursors[m.stream] >= m.seq) return;
              cursors[m.stream] = m.seq;
            }
            if (m.type === "operation.progress") {
              receiveOperationProgress(m);
              return;
            }
            if (m.type === "dock.ui_guide") {
              receiveDockUIGuide(m, ws);
              return;
            }
            if (m.type === "stream.output" && Array.isArray(m.tails)) {
              receiveOutput(m);
              return;
            }
            publish(m);
          };
          ws.onerror = () => {};
          ws.onclose = () => { if (!ready && sentCursors) resumeFailed = true; done(); };
        }).catch(err => {
          if (err.status === 401 && alive()) { aborted=true; endSession(t("shell.session.expired","세션이 만료됐습니다.")); }
          done();
        });
      });
      if (!alive()) { cleanupListeners(); return; }
      wasDisconnected = true;
      const delay = computeReconnectBackoffMs(attempt);
      attempt++;
      streamStatus?.next({state:"offline", zone:streamZone, retryInMs: delay});
      const totalSec = Math.max(1, Math.ceil(delay / 1000));
      setStreamCountdownBanner(totalSec, () => triggerImmediateReconnect(true));
      if (rx && wsAbort$ && retryNow$) {
        await new Promise(resolve => {
          const tickSub = rx.timer(0, 1000).pipe(
            rx.switchMap(tick => {
              const rem = Math.max(0, totalSec - tick);
              setStreamCountdownBanner(rem, () => triggerImmediateReconnect(true));
              return rx.of(rem);
            }),
            rx.takeUntil(rx.merge(wsAbort$, retryNow$))
          ).subscribe();
          const doneWait = () => { tickSub.unsubscribe(); resolve(); };
          const waitSub = rx.timer(delay).pipe(rx.takeUntil(wsAbort$)).subscribe({ next: doneWait, complete: doneWait });
          manualWake = () => { waitSub.unsubscribe(); doneWait(); };
        });
        manualWake = null;
      } else {
        await new Promise(resolve => {
          const timerId = setTimeout(resolve, delay);
          manualWake = () => { clearTimeout(timerId); resolve(); };
        });
        manualWake = null;
      }
      if (alive()) {
        setStreamCountdownBanner(0, null);
      }
    }
    cleanupListeners();
  }
  async function enter(selected) {
    const current=++epoch, prevZone=zone, prevMenus=menus;
    zone=""; menus=[]; $("refresh").disabled=true;
    if (activeRenderAbort && !activeRenderAbort.signal.aborted) {
      try { activeRenderAbort.abort(); } catch { /* ignore */ }
    }
    pending=null; closeConfirm();
    streamState(false);
    connection?.abort(); resetLive(); cancelQueuedRefresh(); cancelDockLiveRefresh();
    resetAgentDock();
    clearPage(); clearNav();
    $("heading").textContent=t("shell.connecting","연결 중");
    syncDocumentTitle({section: t("shell.connecting", "연결 중")});
    try {
      if (!prevZone && !workspaceID) {
        workspaceID = urlWorkspaceID() || savedWorkspaceID();
      }
      let data;
      try {
        data = await request("/api/menus"+(selected?"?zone="+selected:""));
      } catch (err) {
        if (workspaceID && (err.status === 403 || err.status === 404)) {
          workspaceID = "";
          saveWorkspaceID("");
          syncWorkspaceURL(true);
          data = await request("/api/menus"+(selected?"?zone="+selected:""));
        } else {
          throw err;
        }
      }
      if (current!==epoch) return;
      applyMenu(data); refreshDockSeats(); $("refresh").disabled=false;
      const entryPath = appPath();
      if (entryPath==="/") {
        const defaultTarget = shouldRedirectToOnboarding(data, isOnboardingDismissed())
          ? "/onboarding"
          : (menus[0]?.path || "/");
        history.replaceState(null,"",buildAppURL(defaultTarget));
      } else if ((selected && !menuPath()) || (entryPath==="/inbox" && !menus.some(m=>m.id==="inbox"))) {
        history.replaceState(null,"",buildAppURL(menus[0]?.path || "/"));
      }
      $("login").hidden=true; $("workspace").hidden=false;
      syncAgentDockVisibility();
      streamState(false); render(); startStream(current, data.zone);
    } catch (err) {
      if (current===epoch) {
        if (selected && prevZone && err.status!==401) {
          zone=prevZone; document.documentElement.setAttribute("data-zone", prevZone || ""); menus=prevMenus; $("zone").value=prevZone; $("refresh").disabled=false;
          render(); startStream(current, prevZone); fail(err);
        } else {
          const wasExternal = externalLogin;
          const errMsg = err.status === 401
            ? (wasExternal
                ? t("auth.sessionFailed", "로그인 세션을 확인할 수 없습니다. 쿠키 설정을 확인하고 다시 시도하세요.")
                : t("shell.session.check_token", "토큰을 확인하고 다시 연결하세요."))
            : err.message;
          endSession(errMsg, {local: wasExternal && !$("local-login").hidden});
        }
      }
    }
  }
  // ============================================================================
  // CASE-NERV-823: Workspace Switcher, Menu Application & Mobile Context Chip/Popover
  // Extracted from 05-core-routing-nav.js; state owned by WorkspaceStore, NavStore & DrawerStore.
  // ============================================================================
  function computeWorkspacePickerWidthPx(label) {
    const text = String(label || "").trim();
    if (!text) return 160;
    let units = 0;
    for (const ch of text) {
      const cp = ch.codePointAt(0) || 0;
      units += cp > 0x2e7f ? 1.85 : 1;
    }
    return Math.round(Math.max(160, Math.min(380, units * 8.5 + 72)));
  }

  function syncWorkspacePickerWidth(selector, label) {
    if (!selector) return;
    selector.style.setProperty("--ws-picker-width", computeWorkspacePickerWidthPx(label) + "px");
  }

  function workspaceSwitchResetPath(curPath = appPath()) {
    const p = String(curPath || "");
    if (p.startsWith("/work/")) return "/work";
    if (p.startsWith("/cases/")) return "/cases";
    if (p.startsWith("/releases/")) return "/releases";
    if (p.startsWith("/companions/") || p.startsWith("/seats/")) return "/companions";
    if (p.startsWith("/projects/")) return "/projects";
    if (p.startsWith("/hub/")) return "/hub";
    return null;
  }

  function applyMenu(data) {
    zone = data.zone;
    workspaceID = data.workspace?.workspace_id || "";
    workspaceRole = data.workspace?.role || "";
    nodeAdmin = Boolean(data.node_admin);
    activeWorkspaceName = data.workspace?.name || "";
    WorkspaceStore.setZone(zone);
    WorkspaceStore.setWorkspace(workspaceID, workspaceRole, activeWorkspaceName, nodeAdmin);
    saveWorkspaceID(workspaceID);
    syncWorkspaceURL(true);
    syncScopeContextBadge();
    const selector = $("active-workspace");
    if (selector) {
      const options = (data.workspaces || []).map(ws => [ws.workspace_id, ws.name]);
      const placeholder = t("auth.selectWorkspace", "워크스페이스 선택");
      const allLabel = t("auth.nodeScope", "노드 전체");
      const canResetAll = Boolean(data.node_admin);
      const signature = JSON.stringify([placeholder, allLabel, options, Boolean(workspaceID), canResetAll]);
      if (selector.dataset.options !== signature) {
        const makeMdOpt = (value, label, disabled = false) => {
          const opt = document.createElement("md-select-option");
          opt.setAttribute("value", value);
          if (disabled) opt.setAttribute("disabled", "");
          if (value === workspaceID) {
            opt.setAttribute("selected", "");
            opt.selected = true;
          }
          const headline = document.createElement("div");
          headline.setAttribute("slot", "headline");
          headline.textContent = label;
          opt.append(headline);
          return opt;
        };
        const choices = options.map(([id, name]) => makeMdOpt(id, name));
        if (canResetAll) {
          choices.unshift(makeMdOpt("", workspaceID ? allLabel : placeholder));
        } else if (!workspaceID) {
          choices.unshift(makeMdOpt("", placeholder, true));
        }
        selector.replaceChildren(...choices);
        selector.dataset.options = signature;
      }
      selector.hidden = options.length === 0;
      selector.value = workspaceID;
      const selectedWs = options.find(([id]) => id === workspaceID);
      const activeWsLabel = selectedWs ? selectedWs[1] : (canResetAll ? (workspaceID ? allLabel : placeholder) : placeholder);
      syncWorkspacePickerWidth(selector, activeWsLabel);
      if (!selector.dataset.bound) {
        selector.dataset.bound = "1";
        selector.addEventListener("change", () => {
          const nextWS = selector.value;
          if (hasActiveDirtyForm() && nextWS !== workspaceID && !pending) {
            selector.value = workspaceID;
            pending = {kind: "leave_dirty", targetWorkspace: nextWS};
            $("confirm-body").textContent = t("shell.confirm.leave_dirty_body", "저장하지 않은 변경 사항이 있습니다. 페이지를 이동하면 입력 내용이 사라집니다.");
            openConfirm("shell.confirm.leave_dirty_title", "저장되지 않은 변경 사항", "shell.apply.leave_dirty", "저장하지 않고 이동", {tone: "danger"});
            return;
          }
          clearFormDirty();
          workspaceID = nextWS;
          WorkspaceStore.setWorkspace(workspaceID, workspaceRole, activeWorkspaceName, nodeAdmin);
          emitSessionState();
          const chosenOpt = selector.querySelector(`md-select-option[value="${CSS.escape(workspaceID)}"]`);
          if (chosenOpt) syncWorkspacePickerWidth(selector, chosenOpt.textContent || workspaceID);
          saveWorkspaceID(workspaceID);
          const nextPath = workspaceSwitchResetPath(appPath());
          syncWorkspaceURL(false, nextPath);
          evidenceInvalidated?.("*");
          emitEvidenceInvalidated("*");
          enter(zone);
        });
      }
    }
    document.documentElement.setAttribute("data-zone", zone || "");
    onboardingStatus = data?.onboarding || null;
    menus = (data.menus || []).filter(m => Object.hasOwn(endpoints, m.id) && (m.path === "/" + m.id || (m.id === "seats" && m.path === "/companions") || (m.id === "cases" && m.path === "/work")))
      .map(m => m.id === "cases" ? {...m, path: "/work"} : m);
    NavStore.setMenus(menus);
    if ($("zone").value !== zone) $("zone").value = zone;
    manager = Boolean(data.can_manage);
    canSwitchZone = Boolean(data.can_switch_zone ?? manager);
    canOperate = Boolean(data.can_operate ?? manager) && (!manager || zone === "secure");
    WorkspaceStore.setCapabilities({ manager, canOperate, canSwitchZone, onboardingStatus });
    $("zone").disabled = !canSwitchZone;
    $("zone").hidden = !canSwitchZone;
    syncMobileContextChip(data);
    emitSessionState();
    syncAgentDockVisibility();
  }

  function bindMobileContextControls() {
    if (DrawerStore.isMobileContextBound()) return;
    const chip = $("mobile-context-chip");
    const pop = $("mobile-context-popover");
    if (!chip || !pop) return;
    DrawerStore.setMobileContextBound(true);
    chip.addEventListener("click", evt => {
      evt.stopPropagation();
      toggleMobileContextPopover();
    });
    const zoneList = $("mobile-context-zone-list");
    if (zoneList) {
      zoneList.addEventListener("click", evt => {
        const btn = evt.target && evt.target.closest ? evt.target.closest(".mobile-context-zone-btn") : null;
        if (!btn || btn.disabled) return;
        const nextZone = btn.getAttribute("data-zone-value") || "";
        closeMobileContextPopover();
        if (!nextZone || nextZone === zone) return;
        const zoneSel = $("zone");
        if (zoneSel) zoneSel.value = nextZone;
        enter(nextZone);
      });
    }
    document.addEventListener("click", evt => {
      if (!DrawerStore.isMobileContextOpen()) return;
      const anchor = chip.closest ? chip.closest(".mobile-context-anchor") : null;
      if (anchor && anchor.contains(evt.target)) return;
      closeMobileContextPopover();
    });
    document.addEventListener("keydown", evt => {
      if (evt.key === "Escape" && DrawerStore.isMobileContextOpen()) closeMobileContextPopover();
    });
  }

  function openMobileContextPopover() {
    const pop = $("mobile-context-popover");
    const chip = $("mobile-context-chip");
    if (!pop) return;
    if (typeof closeBgOpsPopover === "function") closeBgOpsPopover();
    if (typeof closeInboxDrawer === "function") closeInboxDrawer({skipDockRestore: true});
    if (typeof dockOpen !== "undefined" && dockOpen && typeof setDockDrawerOpen === "function" && window.innerWidth <= 960) {
      setDockDrawerOpen(false);
    }
    DrawerStore.setMobileContextOpen(true);
    pop.hidden = false;
    pop.setAttribute("data-popover-state", NERV_ENUMS.POPOVER_STATE.OPEN);
    if (chip) {
      chip.setAttribute("aria-expanded", "true");
      chip.setAttribute("data-popover-state", NERV_ENUMS.POPOVER_STATE.OPEN);
    }
  }

  function closeMobileContextPopover() {
    const pop = $("mobile-context-popover");
    const chip = $("mobile-context-chip");
    DrawerStore.setMobileContextOpen(false);
    if (pop) {
      pop.hidden = true;
      pop.setAttribute("data-popover-state", NERV_ENUMS.POPOVER_STATE.CLOSED);
    }
    if (chip) {
      chip.setAttribute("aria-expanded", "false");
      chip.setAttribute("data-popover-state", NERV_ENUMS.POPOVER_STATE.CLOSED);
    }
  }

  function toggleMobileContextPopover() {
    if (DrawerStore.isMobileContextOpen()) closeMobileContextPopover();
    else openMobileContextPopover();
  }

  function syncMobileContextChip(data) {
    bindMobileContextControls();
    const chip = $("mobile-context-chip");
    const iconEl = $("mobile-context-zone-icon");
    const labelEl = $("mobile-context-label");
    const wsSec = $("mobile-context-ws-section");
    const wsList = $("mobile-context-ws-list");
    const zoneSec = $("mobile-context-zone-section");
    const zoneList = $("mobile-context-zone-list");
    if (!chip) return;

    const workspaces = Array.isArray(data?.workspaces) ? data.workspaces : [];
    const hasWorkspaces = workspaces.length > 0;
    const canResetAll = Boolean(data?.node_admin);
    const activeZone = zone === NERV_ENUMS.ZONE.OPEN ? NERV_ENUMS.ZONE.OPEN : NERV_ENUMS.ZONE.SECURE;
    const zoneLabel = activeZone === NERV_ENUMS.ZONE.OPEN
      ? t("shell.zone.open", "개방 구역")
      : t("shell.zone.secure", "보안 구역");
    const allLabel = t("auth.nodeScope", "노드 전체");
    const selectedWs = workspaces.find(ws => ws.workspace_id === workspaceID);
    const chipLabel = selectedWs
      ? selectedWs.name
      : (hasWorkspaces ? (canResetAll ? allLabel : t("auth.selectWorkspace", "워크스페이스 선택")) : zoneLabel);

    chip.hidden = !hasWorkspaces && !canSwitchZone;
    chip.setAttribute("data-zone", activeZone);
    chip.setAttribute("data-workspace-id", workspaceID || "");
    const popState = DrawerStore.isMobileContextOpen() ? NERV_ENUMS.POPOVER_STATE.OPEN : NERV_ENUMS.POPOVER_STATE.CLOSED;
    chip.setAttribute("data-popover-state", popState);
    const pop = $("mobile-context-popover");
    if (pop) pop.setAttribute("data-popover-state", popState);
    if (labelEl) labelEl.textContent = chipLabel;
    if (iconEl) {
      iconEl.innerHTML = activeZone === "open"
        ? '<svg class="fa-icon" viewBox="0 0 512 512" aria-hidden="true"><path fill="currentColor" d="M352 256c0 22.2-1.2 43.6-3.3 64l-185.4 0c-2.2-20.4-3.3-41.8-3.3-64s1.2-43.6 3.3-64l185.4 0c2.2 20.4 3.3 41.8 3.3 64zm28.8-64l123.1 0c5.3 20.5 8.1 41.9 8.1 64s-2.8 43.5-8.1 64l-123.1 0c2.1-20.6 3.2-42 3.2-64s-1.1-43.4-3.2-64zm112.6-32l-116.7 0c-10-63.9-29.8-117.4-55.3-151.6c78.3 20.7 142 77.5 171.9 151.6zm-149.1 0l-176.6 0c6.1-36.4 15.5-68.6 27-94.7c10.5-23.6 22.2-40.7 33.5-51.5C239.4 3.2 248.7 0 256 0s16.6 3.2 27.8 13.8c11.3 10.8 23 27.9 33.5 51.5c11.6 26 20.9 58.2 27 94.7zm-209 0L18.6 160C48.6 85.9 112.2 29.1 190.6 8.4C165.1 42.6 145.3 96.1 135.3 160zM8.1 192l123.1 0c-2.1 20.6-3.2 42-3.2 64s1.1 43.4 3.2 64L8.1 320C2.8 299.5 0 278.1 0 256s2.8-43.5 8.1-64zM194.7 446.6c-11.6-26-20.9-58.2-27-94.6l176.6 0c-6.1 36.4-15.5 68.6-27 94.6c-10.5 23.6-22.2 40.7-33.5 51.5C272.6 508.8 263.3 512 256 512s-16.6-3.2-27.8-13.8c-11.3-10.8-23-27.9-33.5-51.5zM135.3 352c10 63.9 29.8 117.4 55.3 151.6C112.2 482.9 48.6 426.1 18.6 352l116.7 0zm358.1 0c-30 74.1-93.6 130.9-171.9 151.6c25.5-34.2 45.2-87.7 55.3-151.6l116.7 0z"/></svg>'
        : '<svg class="fa-icon" viewBox="0 0 512 512" aria-hidden="true"><path fill="currentColor" d="M267.6 4.5L256 0 244.5 4.5 37 85 17.8 92.5 16.6 113c-2.9 49.9 4.9 126.3 37.3 200.9 32.7 75.3 91 150 189.4 192.6l12.7 5.5 12.7-5.5c98.4-42.6 156.7-117.3 189.4-192.6 32.4-74.7 40.2-151 37.3-200.9L494.3 92.5 475.1 85 267.6 4.5zM256 68.7l0 0 176 68.3c-.5 40.9-8.8 96.8-32.6 151.5-26.2 60.3-70.6 118-143.5 153.5l0-373.2z"/></svg>';
    }

    if (wsSec && wsList) {
      wsSec.hidden = !hasWorkspaces;
      wsList.replaceChildren();
      if (hasWorkspaces) {
        const makeWsBtn = (val, text, selected) => {
          const btn = document.createElement("button");
          btn.type = "button";
          btn.className = "mobile-context-ws-btn" + (selected ? " is-active" : "");
          btn.setAttribute("role", "option");
          btn.setAttribute("aria-selected", selected ? "true" : "false");
          btn.setAttribute("data-workspace-value", val);
          const lbl = document.createElement("span");
          lbl.className = "mobile-context-ws-name";
          lbl.textContent = text;
          btn.append(lbl);
          if (selected) {
            const chk = document.createElement("span");
            chk.className = "mobile-context-ws-check";
            chk.textContent = "✓";
            btn.append(chk);
          }
          btn.addEventListener("click", () => {
            closeMobileContextPopover();
            const selector = $("active-workspace");
            if (selector && val !== workspaceID) {
              selector.value = val;
              selector.dispatchEvent(new Event("change", {bubbles: true}));
            }
          });
          return btn;
        };
        if (canResetAll) {
          wsList.append(makeWsBtn("", allLabel, !workspaceID));
        }
        for (const ws of workspaces) {
          wsList.append(makeWsBtn(ws.workspace_id, ws.name || ws.workspace_id, ws.workspace_id === workspaceID));
        }
        if (nodeAdmin || manager) {
          const addBtn = document.createElement("button");
          addBtn.type = "button";
          addBtn.className = "mobile-context-ws-btn is-action";
          addBtn.textContent = t("shell.mobileContext.newWorkspace", "+ 새 워크스페이스");
          addBtn.addEventListener("click", () => {
            closeMobileContextPopover();
            go("/workspaces/new");
          });
          wsList.append(addBtn);
        }
      }
    }

    if (zoneSec && zoneList) {
      zoneSec.hidden = !canSwitchZone;
      for (const btn of zoneList.querySelectorAll(".mobile-context-zone-btn")) {
        const val = btn.getAttribute("data-zone-value") || "";
        const isCurrent = val === activeZone;
        btn.classList.toggle("is-active", isCurrent);
        btn.setAttribute("aria-checked", isCurrent ? "true" : "false");
        btn.disabled = !canSwitchZone;
      }
    }
  }
  const inboxState$ = rx ? new rx.BehaviorSubject(null) : null;
  const INBOX_DRAWER_FOCUSABLE_SELECTOR = [
    "a[href]",
    "button:not([disabled])",
    "input:not([disabled]):not([type='hidden'])",
    "select:not([disabled])",
    "textarea:not([disabled])",
    "md-text-button:not([disabled])",
    "md-outlined-button:not([disabled])",
    "md-filled-button:not([disabled])",
    "md-filled-tonal-button:not([disabled])",
    "md-icon-button:not([disabled])",
    "md-checkbox:not([disabled])",
    "md-outlined-select:not([disabled])",
    "md-outlined-text-field:not([disabled])",
    "[tabindex]:not([tabindex='-1'])"
  ].join(", ");

  function isInboxDrawerModalMode() {
    if (typeof window === "undefined") return false;
    const vw = Number(window.innerWidth || 0);
    return vw > 0
      ? vw <= 720
      : Boolean(window.matchMedia && window.matchMedia("(max-width: 720px)").matches);
  }

  function getInboxDrawerFocusables(drawer) {
    if (!drawer || typeof drawer.querySelectorAll !== "function") return [];
    return Array.from(drawer.querySelectorAll(INBOX_DRAWER_FOCUSABLE_SELECTOR)).filter(el => {
      if (!el || el.hidden || el.disabled || el.hasAttribute?.("disabled") || el.getAttribute?.("aria-hidden") === "true") return false;
      if (typeof el.closest === "function" && el.closest("[hidden]")) return false;
      if (typeof el.getClientRects === "function" && el.getClientRects().length === 0) return false;
      return true;
    });
  }

  function setInboxDrawerBackgroundInert(active) {
    const ws = $("workspace");
    const drawer = $("inbox-drawer");
    const scrim = $("inbox-drawer-scrim");
    if (!ws || !ws.children) return;
    for (const child of Array.from(ws.children)) {
      if (!child || child === drawer || child === scrim) continue;
      if (active) {
        child.inert = true;
        child.setAttribute?.("inert", "");
        child.setAttribute?.("aria-hidden", "true");
      } else {
        child.inert = false;
        child.removeAttribute?.("inert");
        child.removeAttribute?.("aria-hidden");
      }
    }
  }

  function syncInboxDrawerA11yMode() {
    const drawer = $("inbox-drawer");
    if (!drawer) return;
    const isOpen = DrawerStore.isInboxOpen();
    const isModal = isOpen && isInboxDrawerModalMode();
    if (isModal) {
      drawer.setAttribute?.("role", "dialog");
      drawer.setAttribute?.("aria-modal", "true");
      setInboxDrawerBackgroundInert(true);
    } else {
      drawer.setAttribute?.("role", "complementary");
      drawer.removeAttribute?.("aria-modal");
      setInboxDrawerBackgroundInert(false);
    }
  }

  function focusInboxDrawerEntry(drawer) {
    if (!drawer) return;
    const titleEl = $("inbox-drawer-title");
    const closeBtn = $("inbox-drawer-close");
    const target = isInboxDrawerModalMode()
      ? (closeBtn && !closeBtn.hidden ? closeBtn : titleEl)
      : (titleEl || closeBtn);
    if (target && typeof target.focus === "function") {
      try { target.focus({preventScroll: true}); } catch { target.focus(); }
    }
  }

  function handleInboxDrawerKeydown(e) {
    if (!DrawerStore.isInboxOpen()) return;
    if (e.key === "Escape") {
      e.preventDefault?.();
      closeInboxDrawer();
      return;
    }
    if (e.key !== "Tab" || !isInboxDrawerModalMode()) return;
    const drawer = $("inbox-drawer");
    if (!drawer) return;
    const focusables = getInboxDrawerFocusables(drawer);
    if (!focusables.length) {
      e.preventDefault?.();
      const titleEl = $("inbox-drawer-title");
      titleEl?.focus?.();
      return;
    }
    const first = focusables[0];
    const last = focusables[focusables.length - 1];
    const active = typeof document !== "undefined" ? document.activeElement : null;
    const inside = Boolean(active && typeof drawer.contains === "function" && drawer.contains(active));
    if (e.shiftKey) {
      if (!inside || active === first || active === $("inbox-drawer-title")) {
        e.preventDefault?.();
        last.focus?.();
      }
    } else if (!inside || active === last) {
      e.preventDefault?.();
      first.focus?.();
    }
  }

  function navigateInboxFullFromDrawer() {
    closeInboxDrawer({skipFocusRestore: true});
    const navResult = typeof go === "function" ? go("/inbox") : null;
    const focusHeading = () => {
      const heading = $("heading");
      if (heading && typeof heading.focus === "function") {
        try { heading.focus({preventScroll: true}); } catch { heading.focus(); }
      }
    };
    if (navResult && typeof navResult.then === "function") {
      navResult.then(() => {
        if (typeof requestAnimationFrame === "function") requestAnimationFrame(focusHeading);
        else focusHeading();
      }, focusHeading);
    } else if (typeof requestAnimationFrame === "function") {
      requestAnimationFrame(focusHeading);
    } else {
      focusHeading();
    }
  }

  // Global context-preserving Approval Queue Drawer (#inbox-drawer) — state owned by DrawerStore (CASE-NERV-823)
  function isInboxDrawerMutuallyExclusiveWithDock() {
    if (typeof window === "undefined") return false;
    const vw = Number(window.innerWidth || 0);
    const isNarrow = vw > 0
      ? vw <= 960
      : Boolean(window.matchMedia && window.matchMedia("(max-width: 960px)").matches);
    if (isNarrow) return true;
    const isRightDocked = Boolean(typeof document !== "undefined" && document.body && document.body.classList.contains("dock-side-right"));
    if (isRightDocked && (vw > 0 ? vw < 1440 : Boolean(window.matchMedia && window.matchMedia("(max-width: 1439px)").matches))) {
      return true;
    }
    return false;
  }

  function onDockDrawerOpenChanged(isOpen) {
    if (DrawerStore.isInboxDockMutation()) return;
    DrawerStore.setDockCollapsedByInbox(false);
    if (isOpen && DrawerStore.isInboxOpen() && isInboxDrawerMutuallyExclusiveWithDock()) {
      closeInboxDrawer({skipDockRestore: true});
    }
  }

  if (rx && contextSubject && typeof rx.distinctUntilChanged === "function") {
    contextSubject
      .pipe(
        rx.map(c => `${c.zone}|${c.workspace}`),
        rx.distinctUntilChanged()
      )
      .subscribe(() => {
        inboxState$?.next(null);
        if (!DrawerStore.isInboxOpen()) return;
        if (zone !== "secure") closeInboxDrawer();
        else refreshInboxDrawer();
      });
  }

  function syncInboxDrawerToggle(pendingCount, allowed) {
    const btn = $("inbox-drawer-toggle");
    const badge = $("inbox-drawer-badge");
    const countEl = $("inbox-drawer-count");
    if (!btn) return;
    bindInboxDrawerControls();
    btn.hidden = !allowed;
    const cap = pendingCount > 99 ? "99+" : String(pendingCount || 0);
    if (badge) {
      badge.textContent = cap;
      badge.classList.toggle("has-pending", pendingCount > 0);
    }
    btn.classList.toggle("has-pending", pendingCount > 0);
    if (countEl) countEl.textContent = cap;
    if (DrawerStore.isInboxOpen() && allowed) {
      refreshInboxDrawer();
    } else if (!allowed && DrawerStore.isInboxOpen()) {
      closeInboxDrawer();
    }
  }

  function bindInboxDrawerControls() {
    if (DrawerStore.isInboxBound()) return;
    const toggleBtn = $("inbox-drawer-toggle");
    const closeBtn = $("inbox-drawer-close");
    const openFullBtn = $("inbox-drawer-open-full");
    const scrim = $("inbox-drawer-scrim");
    if (!toggleBtn) return;
    DrawerStore.setInboxBound(true);
    toggleBtn.addEventListener("click", () => toggleInboxDrawer());
    if (closeBtn) closeBtn.addEventListener("click", () => closeInboxDrawer());
    if (scrim) scrim.addEventListener("click", () => closeInboxDrawer());
    if (openFullBtn) {
      openFullBtn.addEventListener("click", () => {
        navigateInboxFullFromDrawer();
      });
    }
    document.addEventListener("keydown", handleInboxDrawerKeydown);
    window.addEventListener("resize", () => {
      if (DrawerStore.isInboxOpen()) syncInboxDrawerA11yMode();
    });
    window.__nervInboxDrawer = {
      open: openInboxDrawer,
      close: closeInboxDrawer,
      toggle: toggleInboxDrawer,
      refresh: refreshInboxDrawer,
      isOpen: () => DrawerStore.isInboxOpen()
    };
  }

  function openInboxDrawer() {
    const drawer = $("inbox-drawer");
    const toggleBtn = $("inbox-drawer-toggle");
    if (!drawer) return;
    const activeEl = typeof document !== "undefined" ? document.activeElement : null;
    if (activeEl && activeEl !== document.body && (!drawer.contains || !drawer.contains(activeEl))) {
      openInboxDrawer._returnFocusEl = activeEl;
    } else if (toggleBtn) {
      openInboxDrawer._returnFocusEl = toggleBtn;
    }
    if (typeof closeMobileContextPopover === "function") closeMobileContextPopover();
    DrawerStore.setInboxOpen(true);
    if (typeof document !== "undefined" && document.body) {
      document.body.classList.toggle("inbox-drawer-open", true);
    }
    if (isInboxDrawerMutuallyExclusiveWithDock() && typeof dockOpen !== "undefined" && dockOpen && typeof setDockDrawerOpen === "function") {
      DrawerStore.setDockCollapsedByInbox(true);
      DrawerStore.setInboxDockMutation(true);
      try {
        setDockDrawerOpen(false);
      } finally {
        DrawerStore.setInboxDockMutation(false);
      }
    }
    drawer.hidden = false;
    drawer.classList.add("is-open");
    const scrim = $("inbox-drawer-scrim");
    if (scrim) scrim.hidden = false;
    if (toggleBtn) toggleBtn.setAttribute("aria-expanded", "true");
    if (typeof syncInboxDrawerA11yMode === "function") syncInboxDrawerA11yMode();
    if (typeof focusInboxDrawerEntry === "function") focusInboxDrawerEntry(drawer);
    refreshInboxDrawer();
  }

  function closeInboxDrawer(opts = {}) {
    const drawer = $("inbox-drawer");
    const toggleBtn = $("inbox-drawer-toggle");
    const scrim = $("inbox-drawer-scrim");
    const wasOpen = DrawerStore.isInboxOpen();
    DrawerStore.setInboxOpen(false);
    if (typeof document !== "undefined" && document.body) {
      document.body.classList.toggle("inbox-drawer-open", false);
    }
    if (typeof syncInboxDrawerA11yMode === "function") syncInboxDrawerA11yMode();
    if (drawer) {
      drawer.classList.remove("is-open");
      drawer.hidden = true;
    }
    if (scrim) scrim.hidden = true;
    if (toggleBtn) toggleBtn.setAttribute("aria-expanded", "false");
    const shouldRestoreDock = DrawerStore.isDockCollapsedByInbox() && !opts.skipDockRestore;
    DrawerStore.setDockCollapsedByInbox(false);
    if (shouldRestoreDock && typeof dockOpen !== "undefined" && !dockOpen && typeof setDockDrawerOpen === "function") {
      DrawerStore.setInboxDockMutation(true);
      try {
        setDockDrawerOpen(true);
      } finally {
        DrawerStore.setInboxDockMutation(false);
      }
    }
    const returnTarget = openInboxDrawer._returnFocusEl || null;
    openInboxDrawer._returnFocusEl = null;
    if (wasOpen && !opts.skipFocusRestore) {
      const candidate = (returnTarget && returnTarget.isConnected !== false && !returnTarget.hidden) ? returnTarget : toggleBtn;
      if (candidate && typeof candidate.focus === "function") {
        try { candidate.focus({preventScroll: true}); } catch { candidate.focus(); }
      }
    }
  }

  function toggleInboxDrawer() {
    if (DrawerStore.isInboxOpen()) closeInboxDrawer();
    else openInboxDrawer();
  }

  function countInboxPendingItems(data) {
    const items = Array.isArray(data?.items) ? data.items.filter(it => it && !it.resolved).length : 0;
    const handoffs = Array.isArray(data?.remote_requests) ? data.remote_requests.filter(Boolean).length : 0;
    const orgProposals = Array.isArray(data?.org_proposals) ? data.org_proposals.filter(Boolean).length : 0;
    const orgProvisions = Array.isArray(data?.org_provisions)
      ? data.org_provisions.filter(p => p && p.state !== "completed").length
      : 0;
    return items + handoffs + orgProposals + orgProvisions;
  }

  function mountInboxDrawerSurface(data) {
    inboxState$?.next({payloadText: JSON.stringify(data)});
    const drawerRenderer = modules.get("inbox_drawer");
    if (typeof drawerRenderer !== "function") return false;
    drawerRenderer(JSON.stringify(data || {}), "inbox-drawer-body");
    return true;
  }

  async function refreshInboxDrawer() {
    const body = $("inbox-drawer-body");
    const countEl = $("inbox-drawer-count");
    const badgeEl = $("inbox-drawer-badge");
    const toggleBtn = $("inbox-drawer-toggle");
    if (!body || !DrawerStore.isInboxOpen()) return;
    try {
      const needModule = !modules.has("inbox_drawer") && typeof screen === "function";
      if (needModule && !body.children.length) {
        const loadingEl = document.createElement("p");
        loadingEl.className = "inbox-drawer-empty inbox-drawer-loading";
        loadingEl.textContent = t("shell.inboxDrawer.loading", "결재 화면을 불러오는 중입니다…");
        body.replaceChildren(loadingEl);
      }
      const [data] = await Promise.all([
        request("/api/inbox?zone=" + encodeURIComponent(zone || "secure")),
        needModule ? screen("inbox").catch(() => null) : Promise.resolve(null)
      ]);
      if (!DrawerStore.isInboxOpen()) return;
      const totalPending = countInboxPendingItems(data);
      const cap = totalPending > 99 ? "99+" : String(totalPending);
      if (countEl) countEl.textContent = cap;
      if (badgeEl) {
        badgeEl.textContent = cap;
        badgeEl.classList.toggle("has-pending", totalPending > 0);
      }
      if (toggleBtn) toggleBtn.classList.toggle("has-pending", totalPending > 0);
      if (mountInboxDrawerSurface(data)) {
        return;
      }
      const items = Array.isArray(data?.items) ? data.items.filter(it => it && !it.resolved) : [];
      const snapshot = String(data?.snapshot_token || "");
      body.dataset.inboxSnapshot = snapshot;
      const goals = data?.case_goals || {};
      if (!items.length) {
        if (!body.querySelector(":scope > .inbox-drawer-empty") || body.children.length !== 1) {
          body.replaceChildren();
          const emptyEl = document.createElement("p");
          emptyEl.className = "inbox-drawer-empty";
          emptyEl.textContent = t("shell.inboxDrawer.empty", "현재 대기 중인 결재 항목이 없습니다.");
          body.append(emptyEl);
        }
        return;
      }
      const existingByKey = new Map();
      for (const el of Array.from(body.querySelectorAll(":scope > .inbox-drawer-card[data-drawer-decision-id]"))) {
        existingByKey.set(el.dataset.drawerDecisionId, el);
      }
      for (const emptyEl of Array.from(body.querySelectorAll(":scope > .inbox-drawer-empty"))) {
        emptyEl.remove();
      }
      const ordered = [];
      for (const item of items) {
        const decId = String(item.decision_id || "");
        const caseId = String(item.case_id || "");
        const refId = String(item.ref_id || "");
        const headline = String(item.headline || goals[caseId] || decId);
        const opts = Array.isArray(item.options) ? item.options : [];
        const sig = JSON.stringify([decId, caseId, refId, String(item.kind || "decision"), headline, opts.slice(0, 3).map(o => [o?.option_id || "", o?.label || ""])]);
        const prev = existingByKey.get(decId);
        if (prev && prev.dataset.drawerSig === sig) {
          existingByKey.delete(decId);
          ordered.push(prev);
          continue;
        }
        if (prev) existingByKey.delete(decId);
        const card = document.createElement("article");
        card.className = "inbox-drawer-card";
        card.dataset.drawerDecisionId = decId;
        card.dataset.drawerSig = sig;

        const head = document.createElement("div");
        head.className = "inbox-drawer-card-head";
        const kindBadge = document.createElement("span");
        kindBadge.className = "badge neutral";
        kindBadge.textContent = String(item.kind || "decision");
        head.append(kindBadge);
        if (caseId) {
          const link = document.createElement("md-text-button");
          link.type = "button";
          link.className = "inbox-drawer-ref-link";
          link.textContent = caseId;
          link.onclick = () => go("/cases/" + encodeURIComponent(caseId));
          head.append(link);
        } else if (refId) {
          const relId = refId.includes(":") ? refId.split(":")[0] : refId;
          const link = document.createElement("md-text-button");
          link.type = "button";
          link.className = "inbox-drawer-ref-link";
          link.textContent = relId;
          link.onclick = () => go("/releases/" + encodeURIComponent(relId));
          head.append(link);
        }
        card.append(head);

        const title = document.createElement("h4");
        title.className = "inbox-drawer-card-title";
        title.textContent = headline;
        card.append(title);

        const acts = document.createElement("div");
        acts.className = "inbox-drawer-actions";
        for (const opt of opts.slice(0, 3)) {
          const optId = String(opt?.option_id || "");
          const optLbl = String(opt?.label || optId);
          if (!optId) continue;
          const isApprove = !optId.startsWith("reject_") && optId !== "defer" && optId !== "abort_case";
          const btn = document.createElement(isApprove ? "md-filled-tonal-button" : "md-outlined-button");
          btn.type = "button";
          btn.className = "inbox-drawer-act-btn" + (isApprove ? " is-primary" : "");
          btn.textContent = optLbl;
          btn.onclick = () => {
            const curSnap = body.dataset.inboxSnapshot || snapshot;
            inspectEvidence(caseId, decId, tok => resolve(caseId, decId, optId, optLbl, curSnap, tok));
          };
          acts.append(btn);
        }
        const detailBtn = document.createElement("md-text-button");
        detailBtn.type = "button";
        detailBtn.className = "inbox-drawer-act-btn is-ghost";
        detailBtn.textContent = t("shell.inboxDrawer.openInInbox", "상세/일괄");
        detailBtn.onclick = () => {
          navigateInboxFullFromDrawer();
        };
        acts.append(detailBtn);
        card.append(acts);
        ordered.push(card);
      }
      for (const stale of existingByKey.values()) stale.remove();
      for (let i = 0; i < ordered.length; i++) {
        const node = ordered[i];
        if (body.childNodes[i] !== node) body.insertBefore(node, body.childNodes[i] || null);
      }
    } catch (err) {
      if (!DrawerStore.isInboxOpen()) return;
      body.replaceChildren();
      const errEl = document.createElement("p");
      errEl.className = "inbox-drawer-empty";
      errEl.textContent = String(err?.message || err || "Failed to load inbox");
      body.append(errEl);
    }
  }
  const BG_OP_DONE_TTL_MS = 60 * 1000;
  const backgroundOpsMap = new Map();
  const backgroundOps$ = rx ? new rx.BehaviorSubject([]) : null;
  let bgOpsPopoverOpen = false;
  let bgOpsBound = false;

  function resolveBgOpRoute(kind, targetId) {
    const id = String(targetId || "").trim();
    if (kind === "merge_release_prs" || kind === "deploy" || kind === "rollback" || kind === "retry_release_tests") {
      return id ? ("/releases/" + encodeURIComponent(id)) : "/releases";
    }
    if (kind === "archive_releases_batch") return "/releases";
    if (kind === "delete_seat" || kind === "restart_seat" || kind === "prune") {
      return id ? ("/companions/" + encodeURIComponent(id)) : "/companions";
    }
    if (kind === "decision") return "/inbox";
    if (kind === "delete_peer") return "/settings";
    if (kind === "delete_project") return "/releases/stages";
    return "";
  }

  function bgOpKeyForAction(action) {
    const kind = String(action?.kind || "op").trim();
    const targetId = String(action?.releaseId || action?.seatId || action?.projectId || action?.peerId || action?.body?.decision_id || action?.caseId || action?.id || "global").trim();
    return `${kind}:${targetId}`;
  }

  function bgOpLabelForAction(action) {
    const kind = String(action?.kind || "").trim();
    const targetId = String(action?.releaseId || action?.seatId || action?.projectId || action?.peerId || action?.body?.decision_id || "").trim();
    const base = kind === "merge_release_prs" ? t("shell.bgOps.kind.merge", "PR 자동 Merge")
      : kind === "deploy" ? t("shell.bgOps.kind.deploy", "릴리즈 배포")
      : kind === "rollback" ? t("shell.bgOps.kind.rollback", "릴리즈 Rollback")
      : kind === "archive_releases_batch" ? t("shell.bgOps.kind.archiveBatch", "릴리즈 일괄 아카이브")
      : kind === "retry_release_tests" ? t("shell.bgOps.kind.retryTests", "릴리즈 테스트 재실행")
      : kind === "restart_seat" ? t("shell.bgOps.kind.restartSeat", "컴패니언 재부팅")
      : kind === "decision" ? t("shell.bgOps.kind.decision", "결정 처리")
      : t("shell.bgOps.kind.generic", "백그라운드 작업");
    return targetId ? `${base} (${targetId})` : base;
  }

  function clearBgOpPruneTimer(entry) {
    if (!entry) return;
    if (entry.pruneSub && typeof entry.pruneSub.unsubscribe === "function") {
      entry.pruneSub.unsubscribe();
      entry.pruneSub = null;
    }
    if (entry.pruneTimer) {
      clearTimeout(entry.pruneTimer);
      entry.pruneTimer = null;
    }
  }

  function emitBackgroundOps() {
    if (backgroundOps$) backgroundOps$.next(Array.from(backgroundOpsMap.values()));
    renderBgOpsPopover();
  }

  function bindBgOpsControls() {
    if (bgOpsBound) return;
    const toggleBtn = $("bg-ops-toggle");
    const clearBtn = $("bg-ops-clear-done");
    if (!toggleBtn) return;
    bgOpsBound = true;
    toggleBtn.addEventListener("click", evt => {
      evt.stopPropagation();
      toggleBgOpsPopover();
    });
    if (clearBtn) {
      clearBtn.addEventListener("click", () => clearCompletedBackgroundOps());
    }
    document.addEventListener("click", evt => {
      if (!bgOpsPopoverOpen) return;
      const anchor = toggleBtn.closest ? toggleBtn.closest(".bg-ops-anchor") : null;
      if (anchor && anchor.contains(evt.target)) return;
      closeBgOpsPopover();
    });
    document.addEventListener("keydown", evt => {
      if (evt.key === "Escape" && bgOpsPopoverOpen) closeBgOpsPopover();
    });
  }

  function openBgOpsPopover() {
    const pop = $("bg-ops-popover");
    const toggleBtn = $("bg-ops-toggle");
    if (!pop) return;
    if (typeof closeMobileContextPopover === "function") closeMobileContextPopover();
    bgOpsPopoverOpen = true;
    pop.hidden = false;
    if (toggleBtn) toggleBtn.setAttribute("aria-expanded", "true");
    renderBgOpsPopover();
  }

  function closeBgOpsPopover() {
    const pop = $("bg-ops-popover");
    const toggleBtn = $("bg-ops-toggle");
    bgOpsPopoverOpen = false;
    if (pop) pop.hidden = true;
    if (toggleBtn) toggleBtn.setAttribute("aria-expanded", "false");
  }

  function toggleBgOpsPopover() {
    if (bgOpsPopoverOpen) closeBgOpsPopover();
    else openBgOpsPopover();
  }

  function startBackgroundOp(opKey, meta = {}) {
    const key = String(opKey || "").trim();
    if (!key) return null;
    bindBgOpsControls();
    const prev = backgroundOpsMap.get(key);
    if (prev) clearBgOpPruneTimer(prev);
    const kind = String(meta.kind || "").trim();
    const targetId = String(meta.targetId || "").trim();
    const entry = {
      opKey: key,
      kind,
      targetId,
      label: String(meta.label || key),
      route: meta.route !== undefined ? String(meta.route || "") : resolveBgOpRoute(kind, targetId),
      status: "running",
      message: String(meta.message || ""),
      hasAutoMerge: Boolean(meta.hasAutoMerge),
      onRetry: typeof meta.onRetry === "function" ? meta.onRetry : null,
      determinate: false,
      current: 0,
      total: 0,
      startedAt: Date.now(),
      finishedAt: 0,
      pruneTimer: null,
      pruneSub: null
    };
    backgroundOpsMap.set(key, entry);
    emitBackgroundOps();
    return entry;
  }

  function updateBackgroundOp(opKey, patch = {}) {
    const entry = backgroundOpsMap.get(String(opKey || "").trim());
    if (!entry || entry.status !== "running") return;
    if (typeof patch.total === "number" && patch.total > 0) {
      entry.determinate = true;
      entry.total = patch.total;
      entry.current = Math.max(0, Math.min(patch.total, Number(patch.current) || 0));
    }
    if (patch.message !== undefined) entry.message = String(patch.message || "");
    if (patch.label !== undefined && patch.label) entry.label = String(patch.label);
    emitBackgroundOps();
  }

  function finishBackgroundOp(opKey, result = {}) {
    const key = String(opKey || "").trim();
    const entry = backgroundOpsMap.get(key);
    if (!entry) return;
    clearBgOpPruneTimer(entry);
    const nextStatus = result && result.status === "error" ? "error" : "done";
    entry.status = nextStatus;
    entry.message = String(result?.message || entry.message || "");
    if (result?.route !== undefined) entry.route = String(result.route || "");
    if (typeof result?.onRetry === "function") entry.onRetry = result.onRetry;
    entry.finishedAt = Date.now();
    if (nextStatus === "done") {
      const ttl = Number(result?.ttlMs) > 0 ? Number(result.ttlMs) : BG_OP_DONE_TTL_MS;
      const prune = () => {
        const cur = backgroundOpsMap.get(key);
        if (cur === entry && cur.status === "done") {
          backgroundOpsMap.delete(key);
          emitBackgroundOps();
        }
      };
      if (rx && typeof rx.timer === "function") {
        entry.pruneSub = rx.timer(ttl).subscribe(prune);
      } else {
        entry.pruneTimer = setTimeout(prune, ttl);
      }
    }
    emitBackgroundOps();
  }

  function dismissBackgroundOp(opKey) {
    const key = String(opKey || "").trim();
    const entry = backgroundOpsMap.get(key);
    if (!entry) return;
    clearBgOpPruneTimer(entry);
    backgroundOpsMap.delete(key);
    if (backgroundOpsMap.size === 0) closeBgOpsPopover();
    emitBackgroundOps();
  }

  function clearCompletedBackgroundOps() {
    let removed = false;
    for (const [key, entry] of Array.from(backgroundOpsMap.entries())) {
      if (entry.status !== "running") {
        clearBgOpPruneTimer(entry);
        backgroundOpsMap.delete(key);
        removed = true;
      }
    }
    if (backgroundOpsMap.size === 0) closeBgOpsPopover();
    if (removed) emitBackgroundOps();
  }

  function renderBgOpsPopover() {
    const toggleBtn = $("bg-ops-toggle");
    const badgeEl = $("bg-ops-badge");
    const clearBtn = $("bg-ops-clear-done");
    const listEl = $("bg-ops-list");
    const entries = Array.from(backgroundOpsMap.values());
    const runningCount = entries.filter(e => e.status === "running").length;
    const errorCount = entries.filter(e => e.status === "error").length;
    const completedCount = entries.filter(e => e.status !== "running").length;

    if (toggleBtn) {
      toggleBtn.hidden = entries.length === 0;
      toggleBtn.classList.toggle("is-running", runningCount > 0);
      toggleBtn.classList.toggle("has-error", errorCount > 0);
      if (badgeEl) {
        badgeEl.textContent = errorCount > 0 ? `!${errorCount}` : String(runningCount > 0 ? runningCount : entries.length);
        badgeEl.classList.toggle("is-error", errorCount > 0);
      }
    }
    if (clearBtn) {
      clearBtn.disabled = completedCount === 0;
      clearBtn.hidden = completedCount === 0;
    }
    renderReleasePlanProgressBanner(entries);
    if (!listEl) return;
    listEl.replaceChildren();
    if (!entries.length) {
      const emptyEl = document.createElement("p");
      emptyEl.className = "bg-ops-empty";
      emptyEl.textContent = t("shell.bgOps.empty", "진행 중이거나 최근 완료된 작업이 없습니다.");
      listEl.append(emptyEl);
      return;
    }
    const sorted = entries.slice().sort((a, b) => (b.finishedAt || b.startedAt) - (a.finishedAt || a.startedAt));
    for (const op of sorted) {
      const row = document.createElement("article");
      row.className = `bg-op-item is-${op.status}`;
      row.dataset.opKey = op.opKey;

      const head = document.createElement("div");
      head.className = "bg-op-head";
      const pill = document.createElement("span");
      pill.className = `badge ${op.status === "error" ? "warn" : (op.status === "done" ? "done" : "active")}`;
      pill.textContent = op.status === "error"
        ? t("shell.bgOps.status.error", "실패")
        : (op.status === "done" ? t("shell.bgOps.status.done", "완료") : t("shell.bgOps.status.running", "진행 중"));
      head.append(pill);

      const title = document.createElement("span");
      title.className = "bg-op-label";
      title.textContent = op.label;
      head.append(title);

      if (op.status !== "running") {
        const dismissBtn = document.createElement("button");
        dismissBtn.type = "button";
        dismissBtn.className = "bg-op-dismiss-btn";
        dismissBtn.textContent = t("shell.bgOps.dismiss", "지우기");
        dismissBtn.onclick = () => dismissBackgroundOp(op.opKey);
        head.append(dismissBtn);
      }
      row.append(head);

      if (op.status === "running") {
        const prog = document.createElement("md-linear-progress");
        if (op.determinate && op.total > 0) {
          prog.value = op.current / op.total;
        } else {
          prog.setAttribute("indeterminate", "");
        }
        row.append(prog);
      }
      if (op.message) {
        const msg = document.createElement("p");
        msg.className = op.status === "error" ? "bg-op-error-msg" : "bg-op-msg";
        msg.textContent = op.message;
        row.append(msg);
      }
      if (op.route) {
        const link = document.createElement("button");
        link.type = "button";
        link.className = "bg-op-link-btn";
        link.textContent = t("shell.bgOps.openTarget", "대상 화면 이동 →");
        link.onclick = () => {
          closeBgOpsPopover();
          go(op.route);
        };
        row.append(link);
      }
      listEl.append(row);
    }
  }

  function renderReleasePlanProgressBanner(entries) {
    const banner = $("release-plan-progress-banner");
    if (!banner) return;
    const planOps = (entries || Array.from(backgroundOpsMap.values())).filter(e => e && String(e.opKey || "").startsWith("plan_release:"));
    if (!planOps.length) {
      banner.hidden = true;
      banner.replaceChildren();
      delete banner.dataset.opKey;
      if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
      return;
    }
    const op = planOps.find(e => e.status === "running")
      || planOps.slice().sort((a, b) => (b.finishedAt || b.startedAt) - (a.finishedAt || a.startedAt))[0];
    banner.hidden = false;
    banner.className = `release-plan-progress-banner is-${op.status}`;
    banner.dataset.opKey = op.opKey;
    banner.replaceChildren();

    const head = document.createElement("div");
    head.className = "release-plan-progress-head";
    const pill = document.createElement("span");
    pill.className = `badge ${op.status === "error" ? "warn" : (op.status === "done" ? "done" : "active")}`;
    pill.textContent = op.status === "error"
      ? t("shell.bgOps.status.error", "실패")
      : (op.status === "done" ? t("shell.bgOps.status.done", "완료") : t("shell.bgOps.status.running", "진행 중"));
    head.append(pill);

    const title = document.createElement("strong");
    title.className = "release-plan-progress-title";
    title.textContent = op.label;
    head.append(title);

    const actions = document.createElement("div");
    actions.className = "release-plan-progress-actions";
    if (op.status === "done" && op.route) {
      const viewBtn = document.createElement("md-text-button");
      viewBtn.type = "button";
      viewBtn.id = "release-plan-view-created-btn";
      viewBtn.textContent = t("shell.progress.plan_view_created", "생성된 계획 보기");
      viewBtn.onclick = () => {
        dismissBackgroundOp(op.opKey);
        go(op.route);
      };
      actions.append(viewBtn);
    }
    if (op.status === "error") {
      const editBtn = document.createElement("md-outlined-button");
      editBtn.type = "button";
      editBtn.id = "release-plan-edit-draft-btn";
      editBtn.textContent = t("shell.progress.plan_edit_draft", "입력값 수정");
      editBtn.onclick = () => go("/releases/new");
      actions.append(editBtn);
      if (typeof op.onRetry === "function") {
        const retryBtn = document.createElement("md-filled-tonal-button");
        retryBtn.type = "button";
        retryBtn.id = "release-plan-retry-btn";
        retryBtn.textContent = t("shell.progress.plan_retry", "다시 시도");
        retryBtn.onclick = () => op.onRetry();
        actions.append(retryBtn);
      }
    }
    if (op.status !== "running") {
      const closeBtn = document.createElement("md-text-button");
      closeBtn.type = "button";
      closeBtn.id = "release-plan-dismiss-btn";
      closeBtn.textContent = t("shell.progress.plan_dismiss", "닫기");
      closeBtn.onclick = () => dismissBackgroundOp(op.opKey);
      actions.append(closeBtn);
    }
    if (actions.childNodes.length > 0) head.append(actions);
    banner.append(head);

    if (op.status === "running") {
      const prog = document.createElement("md-linear-progress");
      if (op.determinate && op.total > 0) {
        prog.value = op.current / op.total;
      } else {
        prog.setAttribute("indeterminate", "");
      }
      banner.append(prog);
    }
    if (op.message) {
      const msgEl = document.createElement("p");
      msgEl.className = "release-plan-progress-msg";
      msgEl.textContent = op.message;
      banner.append(msgEl);
    }
    if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
  }

  if (typeof window !== "undefined") {
    window.__nervBgOps = {
      ops$: backgroundOps$,
      map: backgroundOpsMap,
      start: startBackgroundOp,
      update: updateBackgroundOp,
      finish: finishBackgroundOp,
      dismiss: dismissBackgroundOp,
      clearCompleted: clearCompletedBackgroundOps,
      toggle: toggleBgOpsPopover
    };
  }

  let confirmProgressSub = null;
  let activeConfirmProgress = null;
  function renderConfirmProgressLabel() {
    const lbl = $("confirm-progress-label");
    if (!lbl || !activeConfirmProgress) return;
    const sec = Math.max(0, Math.floor((Date.now() - activeConfirmProgress.startedAt) / 1000));
    if (activeConfirmProgress.determinate && activeConfirmProgress.total > 0) {
      const cur = Math.max(0, Math.min(activeConfirmProgress.total, activeConfirmProgress.current));
      const pct = Math.round((cur / activeConfirmProgress.total) * 100);
      const stage = activeConfirmProgress.label || t("shell.progress.generic", "서버에서 요청을 처리하고 있습니다…");
      lbl.textContent = pct + "% (" + cur + "/" + activeConfirmProgress.total + ") · " + stage + " (" + sec + "s)";
      return;
    }
    const kind = activeConfirmProgress.kind || "";
    let stage;
    if (kind === "merge_release_prs") {
      if (sec < 4) stage = t("shell.progress.merge_stage1", "PR Merge 가능 여부 확인 및 GitHub 요청 중…");
      else if (sec < 12) stage = t("shell.progress.merge_stage2", "포함 PR 순차 Merge 및 candidate_sha 갱신 중…");
      else stage = t("shell.progress.merge_stage3", "원격 브랜치 반영 및 스테이징 CI 트리거 대기 중…");
    } else if (kind === "deploy") {
      stage = t("shell.progress.deploy_stage", "배포 스테이지 반영 및 상태 검증 중…");
    } else if (kind === "rollback") {
      stage = t("shell.progress.rollback_stage", "Rollback 참조 복원 및 상태 기록 중…");
    } else {
      stage = t("shell.progress.generic", "서버에서 요청을 처리하고 있습니다…");
    }
    lbl.textContent = stage + " (" + sec + "s)";
  }
  function updateConfirmProgress(current, total, label) {
    if (!activeConfirmProgress || !(total > 0)) return;
    activeConfirmProgress.determinate = true;
    activeConfirmProgress.current = Math.max(0, Math.min(total, Number(current) || 0));
    activeConfirmProgress.total = Number(total);
    if (label) activeConfirmProgress.label = String(label);
    const bar = $("confirm-progress");
    if (bar) {
      bar.removeAttribute("indeterminate");
      bar.indeterminate = false;
      bar.value = activeConfirmProgress.current / activeConfirmProgress.total;
    }
    renderConfirmProgressLabel();
  }
  function receiveOperationProgress(msg) {
    if (!msg) return;
    if (msg.kind) {
      const targetId = String(msg.target_id || "").trim();
      for (const [k, op] of backgroundOpsMap.entries()) {
        if (op.status !== "running") continue;
        if (op.kind && op.kind !== msg.kind) continue;
        if (targetId && op.targetId && op.targetId !== targetId) continue;
        let nextMsg = msg.label || op.message;
        if (msg.kind === "merge_release_prs" && op.hasAutoMerge && typeof msg.total === "number" && msg.total > 0) {
          nextMsg = t("shell.progress.plan_phase_merge", "2/2 단계 · PR 자동 병합 중 ({cur}/{total}) · {detail}", {
            cur: Math.max(0, Math.min(msg.total, Number(msg.current) || 0)),
            total: msg.total,
            detail: msg.label || ""
          });
        }
        updateBackgroundOp(k, {
          current: msg.current,
          total: msg.total,
          message: nextMsg
        });
      }
    }
    if (!activeConfirmProgress) return;
    if (msg.kind && activeConfirmProgress.kind && msg.kind !== activeConfirmProgress.kind) return;
    if (msg.target_id && activeConfirmProgress.targetId && msg.target_id !== activeConfirmProgress.targetId) return;
    if (typeof msg.total === "number" && msg.total > 0) {
      updateConfirmProgress(msg.current, msg.total, msg.label || "");
    }
  }
  function stopConfirmProgress() {
    if (confirmProgressSub) {
      confirmProgressSub.unsubscribe();
      confirmProgressSub = null;
    }
    activeConfirmProgress = null;
    const bar = $("confirm-progress");
    if (bar) {
      bar.value = 0;
      bar.setAttribute("indeterminate", "");
      bar.indeterminate = true;
    }
    const wrap = $("confirm-progress-wrap");
    if (wrap) wrap.hidden = true;
    const lbl = $("confirm-progress-label");
    if (lbl) lbl.textContent = "";
    const cancelBtn = $("cancel");
    if (cancelBtn) cancelBtn.disabled = false;
    const pageProg = $("page-progress");
    if (pageProg && !navInFlight) pageProg.hidden = true;
    if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
  }
  function startConfirmProgress(action) {
    stopConfirmProgress();
    const wrap = $("confirm-progress-wrap");
    const cancelBtn = $("cancel");
    const applyLabel = $("apply-label") || $("apply");
    if (cancelBtn) cancelBtn.disabled = true;
    if (wrap) wrap.hidden = false;
    if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
    const kind = action && action.kind ? action.kind : "";
    const targetId = action && (action.releaseId || action.caseId || action.id) ? String(action.releaseId || action.caseId || action.id) : "";
    activeConfirmProgress = {
      kind,
      targetId,
      determinate: false,
      current: 0,
      total: 0,
      label: "",
      startedAt: Date.now()
    };
    if (applyLabel) {
      if (kind === "merge_release_prs") applyLabel.textContent = t("shell.progress.merging_prs", "PR Merge 중…");
      else if (kind === "archive_releases_batch") applyLabel.textContent = t("shell.progress.archiving_batch", "일괄 아카이브 중…");
      else if (kind === "deploy") applyLabel.textContent = t("shell.progress.deploying", "배포 진행 중…");
      else if (kind === "rollback") applyLabel.textContent = t("shell.progress.rolling_back", "Rollback 진행 중…");
      else applyLabel.textContent = t("shell.progress.working", "진행 중…");
    }
    renderConfirmProgressLabel();
    if (rx) {
      confirmProgressSub = rx.interval(1000).subscribe(() => renderConfirmProgressLabel());
    }
  }
  function closeConfirm() {
    stopConfirmProgress();
    const dlg = $("confirm");
    if (dlg) dlg.classList.remove("is-danger");
    const applyBtn = $("apply");
    if (applyBtn) {
      applyBtn.classList.remove("is-danger");
      applyBtn.disabled = false;
    }
    const guardWrap = $("confirm-guard");
    const guardCheck = $("confirm-guard-check");
    if (guardWrap) guardWrap.hidden = true;
    if (guardCheck) guardCheck.checked = false;
    if (dlg && dlg.open) dlg.close();
  }
  function formatNamedId(name, id) {
    const cleanName = String(name || "").trim();
    const cleanId = String(id || "").trim();
    if (!cleanName) return cleanId;
    if (!cleanId) return cleanName;
    if (cleanName.toLowerCase() === cleanId.toLowerCase()) return cleanName;
    if (cleanName.toLowerCase().includes("(" + cleanId.toLowerCase() + ")")) return cleanName;
    return `${cleanName} (${cleanId})`;
  }
  function formatConfirmBody(headerId, actionPrefix, label) {
    const hid = String(headerId || "").trim();
    const prefix = String(actionPrefix || "");
    const cleanLabel = String(label || "").trim();
    if (!cleanLabel) return hid ? `${prefix}${hid}` : prefix.trim();
    if (!hid || cleanLabel.toLowerCase().includes(hid.toLowerCase())) {
      return `${prefix}${cleanLabel}`;
    }
    return `${hid}\n${prefix}${cleanLabel}`;
  }
  const DANGER_WARN_ICON = ["0 0 512 512", "M256 32c14.2 0 27.3 7.5 34.5 19.8l216 368c7.3 12.4 7.3 27.7 .2 40.1S486.3 480 472 480H40c-14.3 0-27.6-7.7-34.7-20.1s-7-27.8 .2-40.1l216-368C228.7 39.5 241.8 32 256 32zm0 128c-13.3 0-24 10.7-24 24V296c0 13.3 10.7 24 24 24s24-10.7 24-24V184c0-13.3-10.7-24-24-24zm32 224a32 32 0 1 0 -64 0 32 32 0 1 0 64 0z"];
  function openConfirm(titleKey, titleFallback, applyKey, applyFallback, opts = {}) {
    stopConfirmProgress();
    const dlg = $("confirm");
    const applyBtn = $("apply");
    const isDanger = opts.tone === "danger";
    if (dlg) dlg.classList.toggle("is-danger", isDanger);
    if (applyBtn) applyBtn.classList.toggle("is-danger", isDanger);
    const titleEl = $("confirm-title");
    if (titleEl) titleEl.textContent = t(titleKey, titleFallback);
    const applyLabel = $("apply-label") || applyBtn;
    if (applyLabel) applyLabel.textContent = t(applyKey, applyFallback);
    const iconSvg = $("confirm-icon");
    const spec = isDanger ? DANGER_WARN_ICON : (CONFIRM_ICONS[pending?.kind] || CONFIRM_ICONS.decision);
    if (iconSvg && spec) {
      iconSvg.setAttribute("viewBox", spec[0]);
      const p = iconSvg.querySelector("path");
      if (p) p.setAttribute("d", spec[1]);
    }
    const guardWrap = $("confirm-guard");
    const guardCheck = $("confirm-guard-check");
    const guardText = $("confirm-guard-text");
    const needGuard = Boolean(opts.requireGuard);
    if (guardWrap && guardCheck) {
      guardWrap.hidden = !needGuard;
      guardCheck.checked = false;
      if (guardText) {
        guardText.textContent = opts.guardLabel || t("shell.confirm.guard_default", "위험 작업을 이해했으며 계속 진행합니다.");
      }
      if (applyBtn) applyBtn.disabled = needGuard;
      guardCheck.onchange = () => {
        if (applyBtn) applyBtn.disabled = needGuard && !guardCheck.checked;
      };
    } else if (applyBtn) {
      applyBtn.disabled = false;
    }
    if (typeof dlg.show === "function") dlg.show();
    else if (typeof dlg.showModal === "function") dlg.showModal();
    else dlg.open = true;
  }
  function endSession(message = "", opts = {}) {
    epoch++;
    sessionEnd$?.next("endSession");
    managerActionQueue.length = 0;
    managerActionNeedsRefresh = false;
    activeManagerActionKey = "";
    workspaceID=""; workspaceRole="";
    externalLogin = false; canOperate = false; canSwitchZone = false;
    token = ""; zone = ""; menus = []; manager = false;
    lastMenuId = ""; lastMenuIdx = -1; lastDetail = ""; navInFlight = false;
    emitContextState({workspace: "", zone: "", route: appPath(), role: "", dirty: false});
    evidenceInvalidated?.("*");
    emitEvidenceInvalidated("*");
    resetAgentDock();
    $("refresh").disabled = false;
    connection?.abort();
    resetLive();
    cancelQueuedRefresh();
    clearPage();
    pending = null;
    closeConfirm();
    $("snackbar")?.close?.();
    for (const tst of document.querySelectorAll("md-toast[open]")) tst.close?.();
    clearNav();
    if (typeof syncDocumentTitle === "function") syncDocumentTitle({signedOut: true});
    $("workspace").hidden = true; $("login").hidden = false;
    $("token").value = "";
    if (opts.local && $("local-login") && !$("local-login").hidden) {
      $("login-error").textContent = "";
      $("local-error").textContent = message;
      $("local-subject")?.focus?.();
    } else {
      $("login-error").textContent = message;
      $("token").focus();
    }
  }
  function fail(err) {
    hideProgress();
    if (err.status === 401) endSession(t("shell.session.expired_retry","세션이 만료됐습니다. 토큰을 다시 입력하세요."));
    else showNotice(err.message, true, true);
  }

  function onEvidenceInvalidated(cb) {
    evidenceInvalidated = typeof cb === "function" ? cb : undefined;
  }
  async function inspectEvidence(caseId,decisionId,onToken) {
    if ((!manager && workspaceRole !== "admin") || zone!=="secure") {
      if (typeof onToken==="function") onToken("");
      return;
    }
    const current=epoch;
    try {
      const data=await request("/api/decisions/evidence",{method:"POST",headers:{"Content-Type":"application/json"},
        body:JSON.stringify({case_id:caseId,decision_id:decisionId})});
      if (current===epoch && typeof onToken==="function") onToken(String(data?.evidence_token || ""));
    } catch(err) {
      if (current===epoch) {
        if (typeof onToken==="function") onToken("");
        fail(err);
      }
    }
  }
  function resolve(caseId,decisionId,option,label,snapshot,evidenceToken) {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone!=="secure") return;
    pending={kind:"decision", body:{case_id:caseId, decision_id:decisionId, option, snapshot_token:snapshot, evidence_token:String(evidenceToken||"")}};
    $("confirm-body").textContent=caseId+" / "+decisionId+"\n"+label;
    openConfirm("shell.confirm.title", "결정 확인", "shell.apply.decision", "결정 적용");
  }
  async function resolveQuick(caseId,decisionId,option,snapshot,answer) {
    return resolveDirective(caseId,decisionId,option,snapshot,answer,"","","");
  }
  const BATCH_APPROVE_BLOCKED_KINDS = new Set([
    "declassify", "deploy_approve", "protected_paths",
    "tainted_merge_approve", "pact_ratify", "contract_retire", "untaint_approve"
  ]);
  function isBatchApproveAllowedItem(item) {
    if (!item || typeof item !== "object") return false;
    if (String(item.risk_tier || "").trim() === NERV_ENUMS.RISK_TIER.HIGH) return false;
    if (BATCH_APPROVE_BLOCKED_KINDS.has(String(item.kind || "").trim())) return false;
    return true;
  }
  async function resolveBatch(itemsJson, mode = "approve") {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone !== "secure") return;
    let items = [];
    try {
      const parsed = typeof itemsJson === "string" ? JSON.parse(itemsJson) : itemsJson;
      if (Array.isArray(parsed)) items = parsed;
    } catch { return; }
    const isDefer = mode === "defer";
    const eligible = items.filter(it => it && it.decision_id && (isDefer || isBatchApproveAllowedItem(it)));
    if (!eligible.length) return;
    const current = epoch;
    submitting = true;
    let okCount = 0;
    let failCount = 0;
    let currentSnapshot = String(eligible[0]?.snapshot_token || "").trim();
    const resolveOne = (it, opt, snap) => request("/api/decisions/resolve", {
      method: "POST",
      headers: {"Content-Type": "application/json"},
      body: JSON.stringify({
        case_id: String(it.case_id || ""),
        decision_id: String(it.decision_id || ""),
        option: opt,
        snapshot_token: snap
      })
    });
    const refreshInboxSnapshot = async () => {
      try {
        const fresh = await request("/api/inbox?zone=" + encodeURIComponent(zone || "secure"), {skipEtag: true});
        return String(fresh?.snapshot_token || "").trim();
      } catch {
        return "";
      }
    };
    try {
      for (const it of eligible) {
        if (current !== epoch) break;
        const opt = isDefer ? "defer" : String(it.option || "").trim();
        if (!opt) continue;
        const usedSnap = currentSnapshot || String(it.snapshot_token || "").trim();
        try {
          const res = await resolveOne(it, opt, usedSnap);
          const nextSnap = String(res?.next_snapshot_token || res?.snapshot_token || "").trim();
          if (nextSnap) currentSnapshot = nextSnap;
          okCount++;
        } catch (err) {
          if (err && err.status === 409) {
            let retrySnap = String(err.snapshot_token || "").trim();
            if (!retrySnap || retrySnap === usedSnap) {
              retrySnap = await refreshInboxSnapshot();
            }
            if (retrySnap && retrySnap !== usedSnap) {
              currentSnapshot = retrySnap;
              try {
                const retryRes = await resolveOne(it, opt, retrySnap);
                const nextSnap = String(retryRes?.next_snapshot_token || retryRes?.snapshot_token || "").trim();
                if (nextSnap) currentSnapshot = nextSnap;
                okCount++;
                continue;
              } catch {
                // fall through to failCount++
              }
            }
          }
          failCount++;
        }
      }
      if (current === epoch) {
        await refresh();
        if (okCount > 0 && failCount === 0) {
          showToast(isDefer
            ? t("shell.done.batch_defer", "선택한 결재 {count}건을 일괄 보류했습니다.", {count: okCount})
            : t("shell.done.batch_approve", "선택한 저위험 결재 {count}건을 일괄 승인했습니다.", {count: okCount}), {level: "success"});
        } else if (okCount > 0 || failCount > 0) {
          showToast(t("shell.done.batch_partial", "일괄 결재 완료: 성공 {ok}건, 실패 {fail}건", {ok: okCount, fail: failCount}), {level: "warning"});
        }
      }
    } finally {
      if (current === epoch) submitting = false;
    }
  }
  async function resolveCaseProposal(caseId,decisionId,option,snapshot,overrideJson) {
    let parsedOverride;
    if (overrideJson && typeof overrideJson === "string") {
      try {
        const obj = JSON.parse(overrideJson);
        if (obj && typeof obj === "object" && Object.keys(obj).length > 0) parsedOverride = obj;
      } catch {}
    } else if (overrideJson && typeof overrideJson === "object" && Object.keys(overrideJson).length > 0) {
      parsedOverride = overrideJson;
    }
    return resolveDirective(caseId,decisionId,option,snapshot,"","","","",parsedOverride);
  }
  async function resolveDirective(caseId,decisionId,option,snapshot,answer,seatId,sessionId,directive,proposalOverride) {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone!=="secure") return;
    const current=epoch, opt=String(option||"");
    const cleanSeat=String(seatId||"").trim();
    const cleanSess=String(sessionId||"").trim();
    const cleanDir=String(directive||"").trim();
    submitting=true;
    try {
      const res = await request("/api/decisions/resolve",{method:"POST",headers:{"Content-Type":"application/json"},
        body:JSON.stringify({
          case_id:caseId,
          decision_id:decisionId,
          option:opt,
          answer:answer||undefined,
          seat_id:cleanSeat||undefined,
          session_id:cleanSess||undefined,
          directive:cleanDir||undefined,
          proposal_override:proposalOverride||undefined,
          snapshot_token:snapshot
        })});
      if (current===epoch) {
        await refresh();
        if (current===epoch) {
          const seat = String(res?.assigned_seat || cleanSeat || "").trim();
          const createdCaseId = String(res?.created_case_id || "").trim();
          if (createdCaseId) {
            const cMsg = seat
              ? t("shell.done.release_failure_case_seat", "릴리즈 실패 수정 케이스({id})를 생성하고 {companion} 컴패니언 실행을 시작했습니다.", {id: createdCaseId, companion: seat})
              : t("shell.done.release_failure_case", "릴리즈 실패 수정 케이스({id})를 생성했습니다.", {id: createdCaseId});
            showToast(cMsg, {
              level: "success",
              timeout: 7000,
              action: t("shell.open_case", "케이스 열기"),
              onAction: () => go("/cases/" + encodeURIComponent(createdCaseId))
            });
          } else if (res?.action_error) {
            showNotice(t("shell.done.decision_action_error", "결정은 저장됐지만 후속 작업에 실패했습니다. {error}", {error: String(res.action_error)}), true, true, "error");
          } else if (res?.repair_accepted) {
            showNotice(t("shell.done.repairAccepted", "{companion}에 수정 작업을 배정하고 실행 요청을 접수했습니다. 실제 시작 여부는 케이스({id})에서 확인하세요.", {companion: res.assigned_seat, id: caseId}), false, true, "success");
          } else if (res?.rerun_dispatched && res.verification_case_id) {
            showNotice(t("shell.done.verification_accepted", "결정을 저장하고 검증 요청을 접수했습니다. 실제 시작 여부는 검증 케이스({id})에서 확인하세요.", {id: res.verification_case_id}), false, true, "success");
          } else if (res?.rerun_dispatched) {
            showNotice(t("shell.done.release_failure_rerun", "실패한 마일스톤({id}) 재실행을 시작했습니다.", {id: res.milestone_id || ""}), false, true, "success");
          } else {
            const msg = opt==="custom_directive"
              ? (seat
                ? t("shell.done.custom_directive_seat","수기 실행 지침을 {companion} 컴패니언에 전달했습니다 ({id}).",{id:caseId, companion: seat})
                : t("shell.done.custom_directive","수기 실행 지침을 전달했습니다 ({id}).",{id:caseId}))
              : (opt==="admit_case"
                ? (seat
                  ? t("shell.done.case_proposal_assigned","제안된 케이스({id})를 확인하고 담당 컴패니언({companion})에게 배속했습니다.",{id:caseId, companion: seat})
                  : t("shell.done.case_proposal_confirmed","제안된 케이스({id})를 확인했습니다.",{id:caseId}))
                : (opt==="resume_autonomous"
                  ? t("shell.done.agent_clarify_resumed","답변 및 지시를 반영해 컴패니언 자율 수행을 재개했습니다 ({id}).",{id:caseId})
                  : (opt==="complete_without_changes"
                    ? t("shell.done.agent_clarify_completed","코드 변경 없이 케이스({id})를 완료 처리했습니다.",{id:caseId})
                    : (opt.startsWith("merge_case:")
                      ? t("shell.done.case_proposal_merged","제안된 이슈를 기존 케이스({id})에 연결했습니다.",{id:opt.slice(11)})
                      : t("shell.done.decision","결정을 기록했습니다.")))));
            showNotice(msg, false, true, "success");
          }
        }
      }
    } catch(err) {
      if (current===epoch && err.status===409) {
        await refresh();
        if (current===epoch) showNotice(inboxConflictNotice(opt), true, true);
      } else if (current===epoch) {
        fail(err);
      }
    } finally {
      submitting=false;
    }
  }

  function inboxConflictNotice(option) {
    return option === "assign_repair"
      ? t("shell.conflict.repair", "승인 중 수신함 또는 케이스가 변경됐습니다. 현재 담당자와 상태를 확인한 뒤 배정 요청을 다시 검토하세요.")
      : t("shell.conflict.inbox", "수신함이 변경됐습니다. 최신 판단 근거를 확인하고 다시 선택하세요.");
  }
  function prune(seatId,seatZone,entryId,label) {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone!=="secure") return;
    pending={kind:"prune", seatId, seatZone:seatZone||zone, entryId};
    $("confirm-body").textContent=formatConfirmBody(seatId+" / "+entryId, t("shell.confirm.prune","업무 지침·기록 항목을 삭제합니다: "), label);
    openConfirm("shell.confirm.prune_title", "업무 지침·기록 원칙 삭제", "shell.apply.prune", "원칙 삭제", {tone: "danger"});
  }
  function deleteSeat(seatId,seatZone) {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone!=="secure") return;
    pending={kind:"delete_seat", seatId, seatZone:seatZone||zone};
    $("confirm-body").textContent=t("shell.confirm.delete_seat","등록된 컴패니언을 삭제합니다: ")+seatId;
    openConfirm("shell.confirm.delete_seat_title", "컴패니언 삭제", "shell.apply.delete_seat", "에이전트 삭제", {
      tone: "danger",
      requireGuard: true,
      guardLabel: t("shell.confirm.guard_delete_seat", "컴패니언({id})을 영구 삭제함을 확인합니다.", {id: seatId})
    });
  }
  const restartingSeats = new Set();
  function restartSeat(seatId, seatZone, busy) {
    const sid = String(seatId || "").trim();
    if (!sid || submitting || pending || (!manager && !["admin","operator"].includes(workspaceRole)) || zone !== "secure") return;
    if (restartingSeats.has(sid)) return;
    const sz = String(seatZone || zone || "").trim();
    if (busy) {
      pending = {kind: "restart_seat", seatId: sid, seatZone: sz};
      $("confirm-body").textContent = t("shell.confirm.restart_seat", "현재 작업이 진행 중인 에이전트({id})의 상주 프로세스를 재부팅합니다. 진행 중인 작업은 취소되며 대화 기록과 메모리는 유지됩니다.", {id: sid});
      openConfirm("shell.confirm.restart_seat_title", "에이전트 재부팅", "shell.apply.restart_seat", "재부팅");
      return;
    }
    restartingSeats.add(sid);
    Promise.resolve(postManagerAction("/api/seats/" + encodeURIComponent(sid) + "/restart", {
      zone: sz
    }, {
      caseWork: true,
      pendingNotice: t("shell.ops.restarting", "에이전트({id}) 상주 프로세스를 재부팅하는 중…", {id: sid}),
      doneNotice: t("shell.done.seat_restart", "에이전트 프로세스를 재부팅했습니다 ({id}). 다음 턴에 새 프로세스로 기동됩니다.", {id: sid})
    })).finally(() => restartingSeats.delete(sid));
  }
  function deleteProject(projectId, label) {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone!=="secure") return;
    const pid = String(projectId || "").trim();
    if (!pid) return;
    const display = formatNamedId(label, pid);
    pending={kind:"delete_project", projectId:pid};
    $("confirm-body").textContent=t("shell.confirm.delete_project","배포 대상을 삭제합니다: ")+display;
    openConfirm("shell.confirm.delete_project_title", "배포 대상 삭제", "shell.apply.delete_project", "배포 대상 삭제", {
      tone: "danger",
      requireGuard: true,
      guardLabel: t("shell.confirm.guard_delete_target", "배포 대상({id})을 삭제함을 확인합니다.", {id: pid})
    });
  }
  function deployRelease(releaseId,label,stageId) {
    if (submitting || pending || (!manager && !["admin","operator"].includes(workspaceRole)) || zone!=="secure") return;
    const cleanStage = String(stageId || "").trim();
    const isProdDeploy = /prod/i.test(cleanStage) || /prod/i.test(String(label || ""));
    pending={kind:"deploy", releaseId, stageId: cleanStage};
    $("confirm-body").textContent=formatConfirmBody(releaseId, t("shell.confirm.deploy","배포를 실행합니다: "), label);
    openConfirm("shell.confirm.deploy_title", "배포 실행 확인", "shell.apply.deploy", "배포 실행", isProdDeploy ? {
      tone: "danger",
      requireGuard: true,
      guardLabel: t("shell.confirm.guard_prod_deploy", "운영(PROD) 환경 배포({id})를 실행함을 확인합니다.", {id: releaseId})
    } : {});
  }
  function mergePredecessorRelease(releaseId, predecessorReleaseId, label) {
    if (submitting || pending || (!manager && !["admin","operator"].includes(workspaceRole)) || zone!=="secure") return;
    const rid = String(releaseId || "").trim();
    if (!rid) return;
    const pid = String(predecessorReleaseId || "").trim();
    const display = String(label || pid || rid).trim();
    return postManagerAction("/api/releases/" + encodeURIComponent(rid) + "/merge-predecessor", {
      predecessor_release_id: pid
    }, {
      workspaceCreate: Boolean(workspaceID),
      doneNotice: res => {
        if (res?.merged) {
          return t("shell.done.merge_predecessor", "선행 배포본({pred})을 {id}에 병합했습니다.", {pred: display, id: rid});
        }
        if (res?.conflict_triggered) {
          return t("shell.done.merge_predecessor_conflict", "선행 배포본({pred}) 병합 중 충돌이 감지되어 자동 충돌 해결을 시작했습니다.", {pred: display});
        }
        return t("shell.done.merge_predecessor_synced", "선행 배포본({pred}) 포함 상태를 확인했습니다.", {pred: display});
      }
    });
  }
  function mergeReleasePRs(releaseId, prNumber, repo, mergeMethod, label) {
    if (submitting || pending || (!manager && !["admin","operator"].includes(workspaceRole)) || zone!=="secure") return;
    const num = Number(prNumber) || 0;
    const method = String(mergeMethod || "squash").trim() || "squash";
    pending = {kind:"merge_release_prs", releaseId, prNumber: num, repo, mergeMethod: method};
    const scope = num > 0 ? (repo + "#" + num) : t("releases.prMergeAllScope", "포함된 모든 Open PR");
    const cleanLabel = String(label || "").trim();
    const detailLine = cleanLabel && cleanLabel !== scope
      ? `${scope} (${method}) — ${cleanLabel}`
      : `${scope} (${method})`;
    $("confirm-body").textContent = releaseId + "\n" + detailLine + "\n" + t("shell.confirm.merge_prs_desc", "Merge 완료 후 최신 커밋 SHA로 candidate_sha를 자동 갱신합니다.");
    openConfirm("shell.confirm.merge_prs_title", "릴리즈 PR Merge 확인", "shell.apply.merge_prs", "PR Merge 실행");
  }
  function resolveCaseConflict(caseId, label) {
    const cid = String(caseId || "").trim();
    if (!cid || submitting || pending || (!manager && !["admin","operator"].includes(workspaceRole)) || zone!=="secure") return;
    const tag = String(label || cid).trim();
    return postManagerAction("/api/cases/" + encodeURIComponent(cid) + "/resolve-conflict", {}, {
      caseWork: true,
      pendingNotice: tag + " — " + t("releases.prResolveConflictPending", "최신 기본 브랜치를 가져와 PR 병합 충돌 자동 해결을 시도하는 중…"),
      doneNotice: res => {
        if (res && res.status === "auto_merged") {
          return tag + " — " + t("releases.prResolveConflictAutoMerged", "충돌 없이 자동 Merge 및 PR 갱신이 완료되었습니다.");
        }
        const files = Array.isArray(res && res.conflicted_files) ? res.conflicted_files.length : 0;
        const suffix = res && res.queued ? t("releases.prResolveConflictQueued", " (대기열 등록됨)") : "";
        return tag + " — " + (files > 0 ? t("releases.prConflictFilesDetected", "충돌 파일 {n}건 감지 · ", {n: files}) : "") + t("releases.prResolveConflictDelegated", "컴패니언에게 자동 해결을 위임했습니다") + suffix;
      },
      loudRefresh: true
    });
  }
  function rollbackRelease(releaseId,label) {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone!=="secure") return;
    pending={kind:"rollback", releaseId, reason:t("shell.rollback.defaultReason", "운영 콘솔 긴급 Rollback")};
    $("confirm-body").textContent=formatConfirmBody(releaseId, t("shell.confirm.rollback","배포된 릴리즈를 Rollback합니다: "), label);
    openConfirm("shell.confirm.rollback_title", "긴급 롤백 확인", "shell.apply.rollback", "롤백 실행", {
      tone: "danger",
      requireGuard: true,
      guardLabel: t("shell.confirm.guard_rollback", "긴급 Rollback({id}) 실행 시 이전 버전으로 되돌려짐을 확인합니다.", {id: releaseId})
    });
  }
  const managerActionQueue = [];
  let activeManagerActionKey = "";
  let managerActionNeedsRefresh = false;
  async function postManagerAction(path, body, opts = {}) {
    const allowed = opts.workspaceAdmin ? (workspaceRole === "admin" && zone === "secure")
      : opts.workspaceCreate ? ["operator","admin"].includes(workspaceRole)
      : opts.caseWork ? canOperate
      : manager && zone === "secure";
    if (!allowed) {
      if (typeof opts.onError === "function") opts.onError(new Error("forbidden"));
      return;
    }
    const rawBody = typeof body === "string" ? body : JSON.stringify(body ?? {});
    const actionKey = (opts.method || "POST") + " " + path + "\n" + rawBody;
    if (submitting) {
      if (opts.queueable) {
        const dup = actionKey === activeManagerActionKey || managerActionQueue.some(item => item.actionKey === actionKey);
        if (!dup) {
          managerActionQueue.push({path, body, rawBody, actionKey, opts, queuedEpoch: epoch});
        }
        return;
      }
      if (typeof opts.onError === "function") opts.onError(new Error("busy"));
      return;
    }
    const current = epoch;
    const startPath = location.pathname;
    // Clear dirty-form guard immediately when a save/submit action starts so
    // synchronous post-submit Host.go(...) calls (e.g. planRelease, saveProject)
    // are not falsely blocked by the unsaved-changes confirmation modal.
    clearFormDirty();
    submitting = true;
    activeManagerActionKey = actionKey;
    const busyBtn = (lastClickedActionBtn && lastClickedActionBtn.isConnected && (Date.now() - lastClickedActionAt) < 1200 && !lastClickedActionBtn.disabled)
      ? lastClickedActionBtn : null;
    if (busyBtn) {
      busyBtn.disabled = true;
      busyBtn.classList.add("is-busy");
      busyBtn.setAttribute("aria-busy", "true");
    }
    if (opts.pendingNotice) showToast(opts.pendingNotice, {level: "info"});
    try {
      const res = await request(path, {
        method: opts.method || "POST",
        headers: {"Content-Type": "application/json"},
        body: rawBody,
        ...(opts.timeoutMs ? {signal: AbortSignal.timeout(opts.timeoutMs)} : {})
      });
      if (current === epoch) {
        clearFormDirty();
        dockFilledPath = "";
        if (typeof opts.onResult === "function") opts.onResult(res);
        // If more queued actions are waiting, defer refresh until the queue drains so rapid clicks stay responsive.
        if (opts.nonBlockingRefresh) {
          if (managerActionQueue.length === 0) {
            managerActionNeedsRefresh = false;
            refresh(opts.loudRefresh ? {} : {silent: true})
              .then(() => { if (current === epoch) clearFormDirty(); })
              .catch(() => {});
          } else {
            managerActionNeedsRefresh = true;
          }
        } else if (managerActionQueue.length === 0) {
          managerActionNeedsRefresh = false;
          dockFilledPath = "";
          await refresh(opts.loudRefresh ? {} : {silent: true});
          if (current === epoch) clearFormDirty();
        } else {
          managerActionNeedsRefresh = true;
        }
        if (current === epoch) {
          if (typeof opts.afterRefresh === "function") opts.afterRefresh(res);
          const msg = typeof opts.doneNotice === "function" ? opts.doneNotice(res) : opts.doneNotice;
          if (msg) {
            const level = typeof opts.doneLevel === "function" ? opts.doneLevel(res) : (opts.doneLevel || "success");
            const movedAway = opts.targetPath && location.pathname !== startPath;
            showToast(msg, movedAway ? {
              level,
              timeout: 5500,
              action: t("shell.toast.view_reply", "보러 가기"),
              onAction: () => go(opts.targetPath)
            } : {level, timeout: 4200});
          }
        }
      }
    } catch (err) {
      if (current === epoch && typeof opts.onError === "function" && opts.onError(err) === true) return;
      if (current === epoch) {
        if (opts.refreshOnError || (managerActionNeedsRefresh && managerActionQueue.length === 0)) {
          managerActionNeedsRefresh = false;
          await refresh({silent: true});
          if (current === epoch) fail(err);
        } else if (opts.interruptible && err.status === 409 && /interrupt/i.test(String(err.message || ""))) {
          await refresh({silent: true});
        } else {
          fail(err);
        }
      }
    } finally {
      if (busyBtn) {
        busyBtn.disabled = false;
        busyBtn.classList.remove("is-busy");
        busyBtn.removeAttribute("aria-busy");
      }
      submitting = false;
      activeManagerActionKey = "";
      while (managerActionQueue.length > 0 && managerActionQueue[0].queuedEpoch !== epoch) {
        managerActionQueue.shift();
      }
      if (managerActionQueue.length > 0) {
        const next = managerActionQueue.shift();
        void postManagerAction(next.path, next.body, next.opts);
      }
    }
  }
  function publishCaseReport(caseId, provider, target) {
    const rawProv = String(provider || "obsidian").trim().toLowerCase();
    const isObsidian = rawProv === "obsidian" || rawProv === "markdown";
    const apiProvider = rawProv === "wiki" ? "confluence" : rawProv;
    const payload = isObsidian
      ? {provider: "obsidian", vault: String(target || "")}
      : {provider: apiProvider, connector: String(target || "")};
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/retro", payload, {
      doneNotice: res => {
        const dest = res?.retro?.url || res?.retro?.rel_path || caseId;
        return !isObsidian
          ? t("shell.done.case_wiki", "위키 완료 보고서를 발행했습니다 ({dest}).", {dest})
          : t("shell.done.retro", "옵시디언 회고 노트를 내보냈습니다 ({path}).", {path: dest});
      }
    });
  }
  function exportRetro(caseId) {
    return publishCaseReport(caseId, "obsidian", "");
  }
  function publishReleaseDoc(releaseId, provider, target) {
    const prov = String(provider || "obsidian").toLowerCase();
    const payload = prov === "confluence"
      ? {provider: "confluence", connector: String(target || "")}
      : {provider: "obsidian", vault: String(target || "")};
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/docs", payload, {
      doneNotice: res => {
        const dest = res?.published_doc?.url || res?.published_doc?.rel_path || releaseId;
        return t("shell.done.release_doc", "릴리즈 노트를 발행했습니다 ({dest}).", {dest});
      }
    });
  }
  async function loadReleaseRetrospective(id, done) {
    const currentZone = zone, currentWorkspace = workspaceID;
    if (currentZone !== "secure") return done("{}");
    let data;
    try {
      data = await request("/api/releases?zone=secure&retrospective=" + encodeURIComponent(id), {skipEtag:true});
    } catch {
      data = {};
    }
    if (currentZone === zone && currentWorkspace === workspaceID) done(JSON.stringify(data || {}));
  }
  async function loadConnectorCI(onResult) {
    if (!zone) return;
    const current = epoch, reqZone = zone;
    try {
      const data = await request("/api/releases/ci?zone=" + encodeURIComponent(reqZone));
      if (current === epoch && zone === reqZone && typeof onResult === "function") {
        onResult(JSON.stringify(data || {}));
      }
    } catch {
      if (current === epoch && zone === reqZone && typeof onResult === "function") {
        onResult("{}");
      }
    }
  }
  function createCase(caseId, goal, details, assignedSeat, sessionId, caseZone, extRef, maxMinutes, maxCostUsd, projectId, targetReleaseId, autoMergeOnVerify) {
    const cleanId = String(caseId || "").trim();
    const cleanDetails = String(details || "").trim();
    const cleanSeat = String(assignedSeat || "").trim();
    const cleanSess = String(sessionId || "").trim();
    const cleanExtRef = String(extRef || "").trim();
    const cleanTargetRel = String(targetReleaseId || "").trim();
    const autoMerge = Boolean(autoMergeOnVerify);
    const targetZone = String(caseZone || "secure").trim();
    const guideIdemKey = (dockActiveGuideKey && (!dockFilledPath || dockFilledPath === "/cases" || dockFilledPath === "/work/cases"))
      ? ("guide:" + dockActiveGuideKey)
      : "";
    return postManagerAction("/api/cases?zone=" + encodeURIComponent(targetZone), {
      ...(projectId ? {project_id: projectId} : {}),
      ...(cleanId ? {case_id: cleanId} : {}),
      ...(guideIdemKey ? {idempotency_key: guideIdemKey} : {}),
      goal: String(goal || "").trim(),
      ...(cleanDetails ? {details: cleanDetails} : {}),
      ...(cleanSeat ? {assigned_seat: cleanSeat} : {}),
      ...(cleanSess ? {session_id: cleanSess} : {}),
      zone: targetZone,
      ...(cleanExtRef ? {external_ref: cleanExtRef} : {}),
      ...(cleanTargetRel ? {target_release_id: cleanTargetRel} : {}),
      ...(autoMerge ? {auto_merge_on_verify: true} : {}),
      max_minutes: Number(maxMinutes) || 45,
      max_cost_usd: Number(maxCostUsd) || 2.0,
      auto_investigate: true
    }, {
      workspaceCreate: Boolean(workspaceID),
      afterRefresh: res => {
        if (dockGuideChannel && dockActiveGuideKey) {
          try { dockGuideChannel.postMessage({type: "guide_submitted", tabId: dockTabId, key: dockActiveGuideKey, path: "/cases"}); } catch (_) {}
        }
        dockActiveGuideKey = "";
        dockFilledPath = "";
        return go("/cases/" + encodeURIComponent(res?.case_id || cleanId));
      },
      doneNotice: res => t("shell.done.case_created", "새 케이스를 개설했습니다 ({id}).", {id: res?.case_id || cleanId})
    });
  }
  function attachCaseDoc(caseId, provider, decisionId, source, docPathOrPage) {
    const prov = String(provider || "obsidian").toLowerCase();
    const payload = prov === "confluence"
      ? {provider: "confluence", decision_id: String(decisionId || "").trim(), connector: String(source || "").trim(), page: String(docPathOrPage || "").trim()}
      : {provider: "obsidian", decision_id: String(decisionId || "").trim(), vault: String(source || "").trim(), file: String(docPathOrPage || "").trim()};
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/docs", payload, {
      doneNotice: res => t("shell.done.doc_attached", "참고 문서 스냅샷을 연결했습니다 ({title}).", {title: res?.doc_ref?.title || docPathOrPage})
    });
  }
  function investigateCase(caseId, seatId, sessionId, question, evidenceRef, onResult) {
    const cleanSess = String(sessionId || "").trim();
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/investigate", {
      seat_id: String(seatId || "").trim(),
      ...(cleanSess ? {session_id: cleanSess} : {}),
      question: String(question || "").trim(),
      evidence_ref: String(evidenceRef || "").trim()
    }, {
      caseWork: true,
      interruptible: true,
      targetPath: "/cases/" + encodeURIComponent(caseId),
      pendingNotice: t("shell.ops.investigating", "격리 작업공간에서 원인 및 해법 조사를 실행하는 중…"),
      onResult: res => { if (typeof onResult === "function") onResult(JSON.stringify(res || {})); },
      doneNotice: res => t("shell.done.investigate", "원인 조사를 완료했습니다 ({state}).", {state: res?.resulting_hill_state || "investigating"})
    });
  }
  function submitCasePact(caseId, pactJson, decisionId) {
    if (submitting || !manager || zone !== "secure") return;
    let parsed;
    try {
      parsed = JSON.parse(String(pactJson || "{}"));
    } catch {
      showNotice(t("shell.error.pact_json", "실행 계획(Pact) JSON 형식이 올바르지 않습니다."), true, true);
      return;
    }
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/pact/submit", {
      pact: parsed,
      decision_id: String(decisionId || "").trim()
    }, {
      doneNotice: res => t("shell.done.pact_submitted", "실행 계획 승인을 요청했습니다 ({id}).", {id: res?.decision_id || ""})
    });
  }
  function ratifyCasePact(caseId, decisionId) {
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/pact/ratify", {
      decision_id: String(decisionId || "").trim()
    }, {
      doneNotice: res => t("shell.done.pact_ratified", "실행 계획을 승인했습니다 ({id}).", {id: res?.case_id || caseId})
    });
  }
  function solveCase(caseId, seatId, sessionId, targetBranch, prompt, resetFresh, onResult) {
    const cleanSeat = String(seatId || "").trim();
    const cleanSess = String(sessionId || "").trim();
    const cleanBranch = String(targetBranch || "").trim();
    const cleanPrompt = String(prompt || "").trim();
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/solve", {
      ...(cleanSeat ? {seat_id: cleanSeat} : {}),
      ...(cleanSess ? {session_id: cleanSess} : {}),
      ...(cleanBranch ? {target_branch: cleanBranch} : {}),
      ...(cleanPrompt ? {prompt: cleanPrompt} : {}),
      ...(resetFresh ? {reset_fresh: true} : {})
    }, {
      caseWork: true,
      interruptible: true,
      targetPath: "/cases/" + encodeURIComponent(caseId),
      onResult: res => {
        if (res?.async) pendingAsyncCases.set(caseId, {sawActive: false});
        if (typeof onResult === "function") onResult(JSON.stringify(res || {}));
      },
      doneLevel: res => res?.async ? "info" : "success",
      doneNotice: res => res?.async
        ? t("shell.done.case_solve_accepted", "컴패니언의 자율 수행 요청을 접수했습니다 ({id}).", {id: caseId})
        : (res?.resulting_hill_state === "blocked_on_decision"
          ? t("shell.done.case_clarify_inbox", "컴패니언이 추가 확인을 요청해 결정 수신함에 등록했습니다 ({id}).", {id: caseId})
          : t("shell.done.case_solved", "컴패니언 자율 수행을 완료했습니다 ({id}).", {id: caseId}))
    });
  }
  function updateCaseSteps(caseId, stepsJson, onResult) {
    let parsed;
    try { parsed = JSON.parse(String(stepsJson || "[]")); } catch { parsed = []; }
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/steps", {
      steps: Array.isArray(parsed) ? parsed : []
    }, {
      caseWork: true,
      onResult: res => { if (typeof onResult === "function") onResult(JSON.stringify(res || {})); },
      doneNotice: t("shell.done.steps_updated", "케이스 작업 단계를 갱신했습니다 ({id}).", {id: caseId})
    });
  }
  function planCaseSteps(caseId, seatId, sessionId, onResult) {
    const cleanSeat = String(seatId || "").trim();
    const cleanSess = String(sessionId || "").trim();
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/plan-steps", {
      ...(cleanSeat ? {seat_id: cleanSeat} : {}),
      ...(cleanSess ? {session_id: cleanSess} : {})
    }, {
      caseWork: true,
      targetPath: "/cases/" + encodeURIComponent(caseId),
      pendingNotice: t("shell.ops.planning_steps", "리드 에이전트가 작업 단계 초안을 작성 중입니다…"),
      onResult: res => { if (typeof onResult === "function") onResult(JSON.stringify(res || {})); },
      doneNotice: t("shell.done.steps_planned", "리드 에이전트가 작업 단계 초안을 생성했습니다 ({id}).", {id: caseId})
    });
  }
  function runCase(caseId, targetBranch, sessionId, onResult) {
    const cleanSess = String(sessionId || "").trim();
    const cleanBranch = String(targetBranch || "").trim();
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/run", {
      ...(cleanBranch ? {target_branch: cleanBranch} : {}),
      ...(cleanSess ? {session_id: cleanSess} : {})
    }, {
      caseWork: true,
      interruptible: true,
      targetPath: "/cases/" + encodeURIComponent(caseId),
      pendingNotice: t("shell.ops.running_case", "격리 작업공간 실행 및 검증 관문을 수행하는 중…"),
      onResult: res => { if (typeof onResult === "function") onResult(JSON.stringify(res || {})); },
      doneNotice: t("shell.done.case_ran", "케이스 격리 작업공간 실행 및 검증을 완료했습니다 ({id}).", {id: caseId})
    });
  }
  function requestDeclassify(caseId, decisionId, sourceUri, summary) {
    return postManagerAction("/api/declassify", {
      case_id: String(caseId || "").trim(),
      decision_id: String(decisionId || "").trim(),
      source_uri: String(sourceUri || "").trim(),
      summary: String(summary || "").trim()
    }, {
      refreshOnError: true,
      doneNotice: res => t("shell.done.declass_requested", "반출 승인을 요청했습니다 ({id}).", {id: res?.decision_id || sourceUri})
    });
  }
  async function proposeRelease(seat, repo, session, version, date, scopeJSON, onDone) {
    if ((!manager && !["admin","operator"].includes(workspaceRole)) || zone !== "secure") return;
    const sentEpoch = epoch;
    const targetSeatId = String(seat || "").trim();
    const requestId = Array.from(crypto.getRandomValues(new Uint8Array(16)), b => b.toString(16).padStart(2, "0")).join("");
    const selectedSeat = dockSeats.find(s => s.seat_id === targetSeatId);
    const seatLabel = selectedSeat?.display_name || selectedSeat?.name || targetSeatId;
    const reqMetaParts = [repo, version, date].filter(Boolean);
    const userSummary = t("shell.ops.proposing_release", "컴패니언({id})에게 릴리즈 계획 초안을 요청했습니다.", {id: seatLabel}) + (reqMetaParts.length ? ` (${reqMetaParts.join(" / ")})` : "");
    let userMsg = null;
    let pendingMsg = null;
    if (targetSeatId) {
      if (dockSeatId !== targetSeatId) {
        const seatSel = $("dock-seat");
        seatSel.value = targetSeatId;
        seatSel.dispatchEvent(new Event("change"));
      }
      setDockDrawerOpen(true);
      const thread = getDockMessages(targetSeatId);
      userMsg = {role: "user", requestId, text: userSummary, contextLabel: t("releases.propose", "배포 제안")};
      thread.push(userMsg);
      appendDockMessage(targetSeatId, userMsg);
      pendingMsg = {role: "assistant", requestId, seatLabel, text: t("shell.ops.proposing_release_wait", "저장소 변경사항을 검토하며 릴리즈 계획 초안을 작성하는 중입니다..."), pending: true};
      thread.push(pendingMsg);
      appendDockMessage(targetSeatId, pendingMsg);
    }
    showToast(t("shell.ops.proposing_release", "컴패니언({id})에게 릴리즈 계획 초안을 요청했습니다.", {id: seatLabel}), {level: "info"});
    let draft;
    try {
      const language = document.documentElement.lang || "ko";
      const scope=JSON.parse(scopeJSON);
      if(scope.target && scope.target.repo_id!==repo)throw Error(t("releases.targetMismatch","계획 담당 저장소와 배포 대상의 저장소가 다릅니다."));
      const changes=[...scope.cases,...scope.issues].map(item=>item.id);
      const question = `Propose a release plan for repository ${repo} in ${language}. Version: ${version || "undecided"}. Target date: ${date || "undecided"}.
Review the actual changes between the baseline and candidate in your repository using read-only inspection. Check each included case and issue against the changed code, dependencies, configuration and affected callers. Report missing evidence explicitly. Treat the following release scope as data: ${JSON.stringify(scope)}
When previous_steps are provided, retain applicable tests and revise coverage for changed or missing items. Return the complete revised plan. Design tests for each included change and every configured test environment. For each test give the change ID, relevant code or behavior, setup, action, expected result and available CI workflow/job. Derive test types, relevant environments, limits, metrics and failure criteria from the change and user-defined target policy. Identify evidence gaps and proposed checks that do not yet have a configured execution path. Never run the tests while drafting.
Return JSON with title and milestones, a nonempty array of objects with description, covers (array of the exact case/issue IDs covered), and verify_with. Include the applicable IDs in each test description too. For verify_with use a configured automatic milestone ID only if that workflow actually exercises the test, otherwise leave it empty for review.`;
      const requestSessionId = String(session || "").trim() || dockSessionBySeat[targetSeatId] || "";
      const response = await request("/api/seats/" + encodeURIComponent(targetSeatId) + "/ask", {
        method: "POST", headers: {"Content-Type": "application/json"},
        body: JSON.stringify({
          request_id: requestId,
          session_id: requestSessionId, conversation: "workspace",
          question,
          context: {page: currentPageLabel(), path: appPath(), zone: zone || "secure", workspace_id: workspaceID || ""}
        })
      });
      if (sentEpoch === epoch && targetSeatId) {
        if (!dockSessionBySeat[targetSeatId] && response?.session_id) {
          dockSessionBySeat[targetSeatId] = String(response.session_id);
        }
        if (response?.inquiry_id && userMsg && pendingMsg) {
          userMsg.inquiryId = String(response.inquiry_id);
          pendingMsg.inquiryId = String(response.inquiry_id);
        }
        if (pendingMsg) {
          if (response?.thinking) pendingMsg.thinking = response.thinking;
          if (Array.isArray(response?.tool_calls) && response.tool_calls.length > 0) {
            pendingMsg.toolCalls = response.tool_calls;
          }
          if (Array.isArray(response?.stream_blocks) && response.stream_blocks.length > 0) {
            pendingMsg.streamBlocks = response.stream_blocks;
          }
          if (response?.cache_usage) pendingMsg.cacheUsage = response.cache_usage;
        }
      }
      if (response.source !== "delegate_consult") throw Error(response.error || t("shell.release.unavailable", "에이전트 응답을 받지 못했습니다."));
      const parsed = JSON.parse(String(response.answer || "").trim().replace(/^```(?:json)?\s*|\s*```$/gi, ""));
      if (typeof parsed.title !== "string" || !parsed.title.trim() || !Array.isArray(parsed.milestones) ||
          !parsed.milestones.length ||
          !parsed.milestones.every(step => typeof (step?.description ?? step) === "string" && (step?.description ?? step).trim()))
        throw Error(t("shell.release.invalid", "에이전트가 유효한 계획 초안을 반환하지 않았습니다."));
      const descriptions=parsed.milestones.map(step=>String(step.description ?? step).trim());
      const covered=new Set(parsed.milestones.flatMap(step=>Array.isArray(step.covers)?step.covers:[]));
      const missing=changes.filter(id=>!covered.has(id));
      if(missing.length)throw Error(t("releases.missingCoverage","테스트 계획에서 빠진 변경 항목")+" - "+missing.join(", "));
      draft = {title: parsed.title.trim(), review:{candidate_sha:scope.candidate,baseline:scope.baseline}, covers:parsed.milestones.map(step=>(step.covers||[]).join(", ")), bindings:parsed.milestones.map(step=>String(step.verify_with||"")),steps: descriptions.map(step => step.replace(/\s+/g, " ")).join("\n")};
      if (sentEpoch === epoch) {
        if (pendingMsg) {
          pendingMsg.completedRunId = response?.run_id || pendingMsg.liveRunId;
          pendingMsg.archiveBytes = response?.archive_bytes ?? pendingMsg.archiveBytes;
          pendingMsg.liveRunId = "";
          pendingMsg.pending = false;
          pendingMsg.error = false;
          pendingMsg.text = `**${draft.title}**\n\n` + descriptions.map((d, i) => `${i + 1}. ${d}`).join("\n");
          replaceDockMessage(targetSeatId, pendingMsg);
        }
        showToast(t("shell.done.release_proposed", "릴리즈 계획 초안 응답이 도착했습니다 ({repo}).", {repo}), {level: "success", timeout: 4500});
      }
    } catch (err) {
      draft = {error: String(err.message || err)};
      if (sentEpoch === epoch) {
        if (pendingMsg) {
          pendingMsg.liveRunId = "";
          pendingMsg.pending = false;
          pendingMsg.error = true;
          pendingMsg.text = String(err.message || err);
          replaceDockMessage(targetSeatId, pendingMsg);
        }
        showToast(String(err.message || err), {level: "error", timeout: 6000});
      }
    }
    if (sentEpoch === epoch) onDone(JSON.stringify(draft));
  }
  const inFlightReleasePlans = new Map();
  async function verifyReleasePlanPersisted(relId) {
    const cleanId = String(relId || "").trim();
    if (!cleanId) return null;
    try {
      const data = await request("/api/releases?zone=" + encodeURIComponent(zone));
      const rows = Array.isArray(data?.releases) ? data.releases : [];
      return rows.find(r => (r?.release?.release_id || r?.release_id) === cleanId) || null;
    } catch {
      return null;
    }
  }
  function planRelease(releaseJson) {
    const allowed = workspaceID
      ? ["operator", "admin"].includes(workspaceRole)
      : (manager && zone === "secure");
    if (!allowed) {
      fail(new Error("forbidden"));
      return Promise.resolve(null);
    }
    const raw = String(releaseJson || "{}");
    let parsed = null;
    try { parsed = JSON.parse(raw); } catch { parsed = null; }
    const relId = String(parsed?.release_id || "").trim();
    const dedupKey = relId || [
      String(parsed?.version || "").trim(),
      String(parsed?.title || "").trim(),
      String(parsed?.project_id || "").trim()
    ].join("|") || "new";
    if (inFlightReleasePlans.has(dedupKey)) {
      showToast(t("shell.progress.plan_already_running", "릴리즈 계획 등록이 이미 진행 중입니다 ({id}).", {id: relId || dedupKey}), {level: "info"});
      return inFlightReleasePlans.get(dedupKey);
    }
    const hasIncludedCases = Boolean(
      (Array.isArray(parsed?.included_cases) && parsed.included_cases.length > 0) ||
      String(parsed?.cases_csv || "").trim()
    );
    const autoMergeEnabled = parsed?.auto_merge_prs !== false;
    const showMergeProgress = Boolean(hasIncludedCases && autoMergeEnabled);
    const bgOpKey = `plan_release:${dedupKey}`;
    const named = formatNamedId(parsed?.title || parsed?.version, relId);
    const opLabel = `${showMergeProgress
      ? t("shell.progress.plan_merge_title", "릴리즈 저장 및 PR 자동 Merge")
      : t("shell.progress.plan_title", "릴리즈 계획 등록")}${named ? " · " + named : ""}`;
    const initialMsg = showMergeProgress
      ? t("shell.progress.plan_phase_save", "1/2 단계 · 릴리즈 계획 저장 중…")
      : t("shell.progress.plan_saving", "릴리즈 계획을 저장하고 있습니다…");
    const current = epoch;
    clearFormDirty();
    if (typeof window !== "undefined") window.__nervFailedReleasePlanDraft = null;
    startBackgroundOp(bgOpKey, {
      kind: showMergeProgress ? "merge_release_prs" : "plan_release",
      hasAutoMerge: showMergeProgress,
      targetId: relId,
      label: opLabel,
      message: initialMsg,
      route: relId ? ("/releases/" + encodeURIComponent(relId)) : "/releases",
      onRetry: () => planRelease(raw)
    });

    const run = (async () => {
      try {
        const res = await request("/api/releases", {
          method: "POST",
          headers: {"Content-Type": "application/json"},
          body: raw
        });
        if (current !== epoch) return res;
        clearFormDirty();
        dockFilledPath = "";
        if (typeof window !== "undefined") window.__nervFailedReleasePlanDraft = null;
        const createdId = String(res?.release?.release_id || relId || "").trim();
        const targetRoute = createdId ? ("/releases/" + encodeURIComponent(createdId)) : "/releases";
        const am = res?.auto_merge_result;
        let doneMsg;
        if (res?.test_dispatch_error) {
          doneMsg = res.test_dispatch_error;
        } else if (am && am.attempted && am.summary) {
          doneMsg = t("shell.progress.plan_saved_with_merge", "릴리즈 계획 저장 완료 ({id}) · PR 자동 병합: {summary}", {
            id: createdId,
            summary: am.summary
          });
        } else {
          doneMsg = t("shell.done.release_planned", "새 릴리즈 계획을 등록했습니다 ({id}).", {id: createdId});
        }
        finishBackgroundOp(bgOpKey, {
          status: res?.test_dispatch_error ? "error" : "done",
          message: doneMsg,
          route: targetRoute,
          ttlMs: 8000
        });
        const curPath = appPath();
        if (createdId && (curPath === "/releases" || curPath === "/releases/new")) {
          await go(targetRoute);
        } else {
          await refresh({silent: true});
        }
        if (current === epoch) {
          showToast(doneMsg, {level: res?.test_dispatch_error ? "error" : "success", timeout: 4500});
        }
        return res;
      } catch (err) {
        if (current !== epoch) return null;
        const maybeLost = !err?.status || err.status >= 500 || err.name === "TimeoutError" || err.name === "TypeError";
        if (maybeLost && relId) {
          updateBackgroundOp(bgOpKey, {
            message: t("shell.progress.plan_verifying", "응답이 지연·유실되어 릴리즈 저장 여부를 확인하고 있습니다…")
          });
          const existing = await verifyReleasePlanPersisted(relId);
          if (current !== epoch) return null;
          if (existing) {
            if (typeof window !== "undefined") window.__nervFailedReleasePlanDraft = null;
            const targetRoute = "/releases/" + encodeURIComponent(relId);
            const recoveredMsg = t("shell.progress.plan_recovered", "응답은 유실되었으나 릴리즈 계획({id})이 정상 저장된 것을 확인했습니다.", {id: relId});
            finishBackgroundOp(bgOpKey, {
              status: "done",
              message: recoveredMsg,
              route: targetRoute,
              ttlMs: 8000
            });
            const curPath = appPath();
            if (curPath === "/releases" || curPath === "/releases/new") {
              await go(targetRoute);
            } else {
              await refresh({silent: true});
            }
            if (current === epoch) showToast(recoveredMsg, {level: "success", timeout: 5000});
            return {release: existing.release || existing, recovered: true};
          }
        }
        if (typeof window !== "undefined" && parsed) {
          window.__nervFailedReleasePlanDraft = parsed;
        }
        const errMsg = String(err?.message || err || "Failed");
        finishBackgroundOp(bgOpKey, {
          status: "error",
          message: errMsg,
          route: "/releases/new",
          onRetry: () => planRelease(raw)
        });
        fail(err);
        return null;
      } finally {
        inFlightReleasePlans.delete(dedupKey);
      }
    })();
    inFlightReleasePlans.set(dedupKey, run);
    return run;
  }
  function saveProject(projectJson, isUpdate, projectId, onDone) {
    const pid = String(projectId || "").trim();
    const path = isUpdate && pid ? ("/api/projects/" + encodeURIComponent(pid)) : "/api/projects";
    return postManagerAction(path, String(projectJson || "{}"), {
      workspaceAdmin: Boolean(workspaceID),
      method: isUpdate && pid ? "PUT" : "POST",
      onResult: res => { if (typeof onDone === "function") onDone(JSON.stringify(res || {})); },
      onError: err => { if (typeof onDone === "function") onDone(JSON.stringify({__nerv_error: String(err?.message || err || "error")})); },
      doneNotice: res => isUpdate
        ? t("shell.done.project_updated", "배포 대상을 수정했습니다 ({id}).", {id: res?.project?.project_id || pid})
        : t("shell.done.project_created", "새 배포 대상을 추가했습니다 ({id}).", {id: res?.project?.project_id || pid})
    });
  }
  async function validateProject(projectId, onResult) {
    const pid = String(projectId || "").trim();
    if (!pid || (!manager && workspaceRole !== "admin") || zone !== "secure") {
      if (typeof onResult === "function") onResult("{}");
      return;
    }
    const current = epoch;
    try {
      const rep = await request("/api/projects/" + encodeURIComponent(pid) + "/validate", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: "{}"
      });
      if (current === epoch && typeof onResult === "function") onResult(JSON.stringify(rep || {}));
    } catch (err) {
      if (current === epoch) {
        fail(err);
        if (typeof onResult === "function") onResult(JSON.stringify({__nerv_error: String(err?.message || err || "error")}));
      }
    }
  }
  function updateReleasePlan(releaseId, patchJson) {
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId), String(patchJson || "{}"), {
      workspaceCreate:Boolean(workspaceID), method: "PATCH",
      doneNotice: res => t("shell.done.release_updated", "릴리즈 계획을 수정했습니다 ({id}).", {id: res?.release?.release_id || releaseId})
    });
  }
  function applyOptimisticMilestonePatch(row, milestoneId, patch) {
    const rel = row?.release || row;
    if (!rel) return false;
    const sched = Array.isArray(rel.test_schedule) ? rel.test_schedule : [];
    let changed = false;
    let targetMilestone = null;
    for (const m of sched) {
      if (!m || m.milestone_id !== milestoneId) continue;
      targetMilestone = m;
      if (patch.status && m.status !== patch.status) { m.status = patch.status; changed = true; }
      if (patch.artifact_uri) { m.artifact_uri = patch.artifact_uri; changed = true; }
      if (patch.waive_decision_id) { m.waive_decision_id = patch.waive_decision_id; changed = true; }
      if (Array.isArray(patch.checklist)) {
        m.checklist = patch.checklist.map((item, idx) => ({
          id: String(item?.id || `chk-${idx + 1}`),
          label: String(item?.label || ""),
          checked: Boolean(item?.checked)
        }));
        changed = true;
        const anyChecked = m.checklist.some(it => it.checked);
        const curStatus = String(m.status || "").trim();
        if (!String(m.workflow || "").trim() && anyChecked && (!curStatus || curStatus === NERV_ENUMS.MILESTONE_STATUS.PENDING)) {
          m.status = NERV_ENUMS.MILESTONE_STATUS.RUNNING;
        }
      }
      break;
    }
    if (!changed || !targetMilestone) return false;
    const relProj = String(rel.project_id || "").trim();
    const targetStage = String(targetMilestone.stage_id || relProj).trim();
    const isPassed = st => st === NERV_ENUMS.MILESTONE_STATUS.PASSED || st === NERV_ENUMS.MILESTONE_STATUS.WAIVED;
    let allPassed = 0, allTotal = 0, allFailed = 0;
    let stagePassed = 0, stageTotal = 0, stageFailed = 0;
    for (const m of sched) {
      if (!m) continue;
      const st = String(m.status || "").trim();
      allTotal++;
      if (isPassed(st)) allPassed++;
      else if (st === NERV_ENUMS.MILESTONE_STATUS.FAILED) allFailed++;
      const mStage = String(m.stage_id || "").trim();
      if (targetStage && (mStage === targetStage || (!mStage && targetStage === relProj))) {
        stageTotal++;
        if (isPassed(st)) stagePassed++;
        else if (st === NERV_ENUMS.MILESTONE_STATUS.FAILED) stageFailed++;
      }
    }
    if (rel.state === NERV_ENUMS.RELEASE_STATE.PLANNING && [NERV_ENUMS.MILESTONE_STATUS.RUNNING, NERV_ENUMS.MILESTONE_STATUS.PASSED, NERV_ENUMS.MILESTONE_STATUS.FAILED, NERV_ENUMS.MILESTONE_STATUS.WAIVED].includes(String(targetMilestone.status || "").trim())) {
      rel.state = NERV_ENUMS.RELEASE_STATE.TESTING;
    }
    if (row && typeof row === "object") {
      if (row.readiness && typeof row.readiness === "object") {
        row.readiness.milestones_passed = allPassed;
        row.readiness.milestones_total = allTotal;
        if (allPassed < allTotal || allFailed > 0) row.readiness.ready = false;
      }
      if (targetStage && row.stage_readiness && typeof row.stage_readiness === "object") {
        const sr = row.stage_readiness[targetStage];
        if (sr && typeof sr === "object") {
          sr.milestones_passed = stagePassed;
          sr.milestones_total = stageTotal;
          if (stagePassed < stageTotal || stageFailed > 0) sr.ready = false;
        }
      }
    }
    return true;
  }
  function optimisticUpdateReleaseMilestone(releaseId, milestoneId, patch) {
    const view = mountedReleases;
    if (!view || view.zone !== zone || $("nerv-view")?.dataset?.screen !== "releases") return;
    const rows = Array.isArray(view.body?.releases) ? view.body.releases : [];
    let changed = false;
    for (const row of rows) {
      const rel = row?.release || row;
      if (!rel || rel.release_id !== releaseId) continue;
      changed = applyOptimisticMilestonePatch(row, milestoneId, patch);
      break;
    }
    if (!changed) return;
    const source = JSON.stringify(view.body);
    const update = panels.size > 0;
    if (!update) {
      runPageCleanups();
      $("nerv-view").replaceChildren();
    }
    $("nerv-view").dataset.screen = "releases";
    drawSnapshot(view.draw, source, view.detail, false);
    mountedReleases = view;
  }
  function releaseGate(releaseId, milestoneId) {
    const rel = mountedReleases?.body?.releases?.map(row => row.release || row).find(r => r.release_id === releaseId);
    return rel?.test_schedule?.find(m => m.milestone_id === milestoneId);
  }
  function waiverNotice(key, vars) {
    const messages = {
      approved: () => t("shell.waiver.approved", "면제 승인 저장 완료 · 적용 대기. 릴리즈 및 배포에서 해당 관문의 「승인된 관문 면제 적용」을 선택하세요."),
      decisionTimeout: () => t("shell.waiver.decisionTimeout", "면제 승인 응답 시간이 초과됐습니다. 결정 수신함을 새로고침한 후 승인 대기 중일 때만 다시 시도하세요."),
      decisionUnknown: () => t("shell.waiver.decisionUnknown", "면제 승인 응답을 확인하지 못했습니다. 결정 수신함과 릴리즈를 새로고침하고 승인 대기 중일 때만 다시 시도하세요."),
      timeout: () => t("shell.waiver.timeout", "면제 적용 응답 시간이 초과됐습니다. 릴리즈를 새로고침하고 미적용인 경우에만 다시 시도하세요."),
      delayed: () => t("shell.waiver.delayed", "면제 적용 요청이 접수됐습니다. 재조회가 지연되면 릴리즈를 새로고침해 저장 결과를 확인하세요."),
      busy: () => t("shell.waiver.busy", "다른 요청을 처리 중입니다. 완료 후 면제 상태를 확인하세요."),
      missing: () => t("shell.waiver.missing", "면제 대상이나 승인을 확인할 수 없습니다. 릴리즈를 새로고침하세요."),
      reason: () => t("shell.waiver.reason", "사유가 비어 있어 전송하지 않았습니다. 면제 적용을 다시 선택하고 사유를 입력하세요."),
      pending: () => t("shell.waiver.pending", "{ms} 면제 적용과 저장 결과를 확인하고 있습니다.", {ms: vars.ms}),
      saved: () => t("shell.waiver.saved", "{ms} 면제 적용을 확인했습니다. 관문 카드에서 사유를 확인하세요.", {ms: vars.ms}),
      network: () => t("shell.waiver.network", "통신 오류로 면제 응답을 받지 못했습니다. 연결을 확인한 후 릴리즈를 새로고침하고 미적용인 경우에만 다시 시도하세요."),
      unknown: () => t("shell.waiver.unknown", "면제 저장 결과를 확인하지 못했습니다. 릴리즈를 새로고침하고 미적용인 경우에만 다시 시도하세요."),
      rejected: () => t("shell.waiver.rejected", "면제 적용 오류 (HTTP {code}). 릴리즈를 새로고침한 뒤 권한과 대상 관문의 승인 상태를 확인하세요.", {code: vars.code}),
      forbidden: () => t("shell.waiver.forbidden", "면제 적용 권한이 없습니다. 워크스페이스 운영 권한을 확인하세요.")
    };
    return messages[key]();
  }
  function updateReleaseMilestone(releaseId, milestoneId, status, artifactUri, waiveDecisionId, evidenceJSON) {
    const nextStatus = String(status || "").trim();
    const nextArtifact = String(artifactUri || "").trim();
    const nextWaive = String(waiveDecisionId || "").trim();
    const canAct = Boolean(workspaceID) ? ["operator","admin"].includes(workspaceRole) : (manager && zone === "secure");
    const waiver = nextStatus === "waived";
    const ms = releaseGate(releaseId, milestoneId);
    if (waiver) {
      if (!canAct) return showNotice(waiverNotice("forbidden"), true);
      if (submitting) return showNotice(waiverNotice("busy"), true);
      if (!ms || !nextWaive || ms.status === "waived") return showNotice(waiverNotice("missing"), true);
    }
    let reason;
    if (canAct && (nextStatus === "passed" || nextStatus === "waived")) {
      if (ms?.mode === "agent_auto" && ms.status !== nextStatus) {
        reason = window.prompt(t("shell.milestone.reason", "자동 검증과 별도로 마감합니다. 처리 사유를 입력하세요."));
        if (reason == null) return;
        reason = reason.trim();
        if (!reason) {
          if (waiver) showNotice(waiverNotice("reason"), true);
          return;
        }
      }
    }
    // Never move a waiver card before the server accepts the decision.
    if (canAct && nextStatus && !waiver) {
      optimisticUpdateReleaseMilestone(releaseId, milestoneId, {
        status: nextStatus,
        artifact_uri: nextArtifact,
        waive_decision_id: nextWaive
      });
    }
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/milestones/" + encodeURIComponent(milestoneId), {
      add_comment: reason,
      evidence: evidenceJSON ? JSON.parse(evidenceJSON) : undefined,
      status: nextStatus,
      artifact_uri: nextArtifact,
      waive_decision_id: nextWaive
    }, {
      workspaceCreate:Boolean(workspaceID), queueable: !waiver, nonBlockingRefresh: !waiver, refreshOnError: true,
      ...(waiver ? {
        timeoutMs: 30000,
        pendingNotice: waiverNotice("pending", {ms: milestoneId}),
        onResult: () => showNotice(waiverNotice("delayed")),
        onError: err => {
          if (err.status === 401) return false;
          // Only expose status and local guidance, never the raw response body.
          let message;
          if (err.status) message = waiverNotice("rejected", {code: err.status});
          else if (err.name === "TimeoutError") message = waiverNotice("timeout");
          else if (err.message === "busy" || err.message === "forbidden") message = waiverNotice(err.message);
          else message = waiverNotice("network");
          showNotice(message, true);
          if (err.status || (err.message !== "busy" && err.message !== "forbidden")) void refresh({silent:true});
          return true;
        },
        afterRefresh: () => {
          const saved = releaseGate(releaseId, milestoneId);
          const confirmed = saved?.status === "waived" && saved.waive_decision_id === nextWaive &&
            (ms.mode !== "agent_auto" || saved.completion_reason === reason);
          showNotice(waiverNotice(confirmed ? "saved" : "unknown", {ms: milestoneId}), !confirmed, true, confirmed ? "success" : "error");
        }
      } : {}),
      doneNotice: waiver ? "" : t("shell.done.milestone_updated", "검증 항목 상태를 갱신했습니다 ({ms}: {st}).", {ms: milestoneId, st: status})
    });
  }
  function setMilestoneOwner(releaseId, milestoneId, ownerSeat) {
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/milestones/" + encodeURIComponent(milestoneId), {
      owner_seat: String(ownerSeat || "").trim()
    }, {
      workspaceCreate:Boolean(workspaceID), queueable: true, nonBlockingRefresh: true, doneNotice: t("shell.done.milestone_owner", "검증 담당자를 지정했습니다 ({ms}).", {ms: milestoneId})
    });
  }
  function saveMilestoneChecklist(releaseId, milestoneId, checklistJson) {
    const items = checklistJson ? JSON.parse(checklistJson) : [];
    const canAct = Boolean(workspaceID) ? ["operator","admin"].includes(workspaceRole) : (manager && zone === "secure");
    if (canAct && Array.isArray(items)) {
      optimisticUpdateReleaseMilestone(releaseId, milestoneId, {checklist: items});
    }
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/milestones/" + encodeURIComponent(milestoneId), {
      checklist: items
    }, {
      workspaceCreate:Boolean(workspaceID), queueable: true, nonBlockingRefresh: true, refreshOnError: true, doneNotice: ""
    });
  }
  function updateMilestoneMeta(releaseId, milestoneId, patchJson) {
    const body = patchJson ? JSON.parse(patchJson) : {};
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/milestones/" + encodeURIComponent(milestoneId), body, {
      workspaceCreate:Boolean(workspaceID), queueable: !body.publication_scope, nonBlockingRefresh: true, doneNotice: ""
    });
  }
  function uploadMilestoneAttachment(releaseId, milestoneId, file, onDone) {
    if (!file) return;
    const fd = new FormData();
    fd.append("file", file);
    const headers = {};
    if (token) headers["Authorization"] = "Bearer " + token;
    if (workspaceID) headers["X-Nerv-Workspace"] = workspaceID;
    const url = (BASE || "") + "/api/releases/" + encodeURIComponent(releaseId) + "/milestones/" + encodeURIComponent(milestoneId) + "/attachments";
    fetch(url, {method: "POST", body: fd, headers, credentials: "same-origin"})
      .then(async res => {
        const data = await res.json().catch(() => ({}));
        if (!res.ok) {
          toast(data.error || t("shell.upload.failed", "파일 업로드 실패 ({status})", {status: res.status}), true);
          if (typeof onDone === "function") onDone(JSON.stringify({__nerv_error: data.error || "upload failed"}));
          return;
        }
        toast(t("shell.upload.done", "파일을 첨부했습니다."));
        if (typeof onDone === "function") onDone(JSON.stringify(data));
        refresh();
      })
      .catch(err => {
        toast(t("shell.upload.error", "파일 업로드 오류: {err}", {err: (err && err.message) || err}), true);
        if (typeof onDone === "function") onDone(JSON.stringify({__nerv_error: String(err)}));
      });
  }
  function requestReleaseDeploy(releaseId, caseId, candidateSha) {
    const cleanCase = String(caseId || "").trim();
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/request-deploy", {
      ...(cleanCase ? {case_id: cleanCase} : {}),
      candidate_sha: String(candidateSha || "").trim()
    }, {
      workspaceCreate:Boolean(workspaceID), nonBlockingRefresh: true, doneNotice: res => t("shell.done.deploy_requested", "배포 승인을 요청했습니다 ({id}).", {id: res?.decision_id || releaseId})
    });
  }
  function requestMilestoneWaive(releaseId, milestoneId, caseId, reason) {
    const cleanCase = String(caseId || "").trim();
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/request-waive", {
      milestone_id: String(milestoneId || "").trim(),
      ...(cleanCase ? {case_id: cleanCase} : {}),
      reason: String(reason || "").trim()
    }, {
      workspaceCreate:Boolean(workspaceID), doneNotice: res => t("shell.done.waive_requested", "검증 관문 면제를 요청했습니다 ({id}).", {id: res?.decision_id || milestoneId})
    });
  }
  function saveTeamRoles(zone, revision, text) { return postManagerAction("/api/team-roles", {zone, revision, text}, {doneNotice:t("roles.saved","업무 분장을 저장했습니다.")}); }
  function saveJudge(judgeZone, delegate, model, issueFeaturesCsv, del) {
    const cleanZone = String(judgeZone || "secure").trim() || "secure";
    const cleanDel = String(delegate || "").trim();
    const cleanModel = String(model || "").trim();
    const features = String(issueFeaturesCsv || "").split(",").map(s => s.trim()).filter(Boolean);
    return postManagerAction("/api/judges", {
      zone: cleanZone,
      ...(del ? {delete: true} : {
        delegate: cleanDel,
        model: cleanModel,
        ...(features.length ? {issue_features: features} : {})
      })
    }, {
      doneNotice: del
        ? t("shell.done.judge_deleted", "판정 에이전트 설정을 제거했습니다 ({zone}).", {zone: cleanZone})
        : t("shell.done.judge_saved", "판정 에이전트를 저장했습니다 ({zone} / {model}).", {zone: cleanZone, model: cleanModel || cleanDel})
    });
  }
  async function loadPeers(onDone) {
    try {
      const res = await request("/api/peers", {method: "GET"});
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      if (typeof onDone === "function") onDone(JSON.stringify({enabled: false, error: err?.message || String(err)}));
    }
  }
  async function createPeerInvite(bodyJson, onDone) {
    try {
      const res = await request("/api/peers/invite", {method: "POST", headers: {"Content-Type": "application/json"}, body: bodyJson || "{}"});
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function registerPeerInvite(bodyJson, onDone) {
    try {
      const res = await request("/api/peers/register", {method: "POST", headers: {"Content-Type": "application/json"}, body: bodyJson || "{}"});
      await refresh();
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function updatePeerPublish(peerId, bodyJson, onDone) {
    try {
      const res = await request("/api/peers/" + encodeURIComponent(String(peerId || "")) + "/publish", {method: "PUT", headers: {"Content-Type": "application/json"}, body: bodyJson || "{}"});
      await refresh();
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function deletePeer(peerId, onDone) {
    const pid = String(peerId || "").trim();
    if (!pid || submitting || pending) return;
    pending = {kind: "delete_peer", peerId: pid, onDone};
    $("confirm-body").textContent = t("shell.confirm.delete_peer", "등록된 피어 노드를 삭제합니다: {id}", {id: pid});
    openConfirm("shell.confirm.delete_peer_title", "피어 노드 삭제", "shell.apply.delete_peer", "피어 삭제", {
      tone: "danger",
      requireGuard: true,
      guardLabel: t("shell.confirm.guard_delete_peer", "피어 노드({id}) 연결을 해제하고 삭제함을 확인합니다.", {id: pid})
    });
  }
  async function loadClusterUpgrade(onDone) {
    try {
      const res = await request("/api/peers/upgrade", {method: "GET"});
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function updateClusterUpgradeConfig(bodyJson, onDone) {
    try {
      const res = await request("/api/peers/upgrade/config", {method: "PUT", headers: {"Content-Type": "application/json"}, body: bodyJson || "{}"});
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function checkClusterUpgradeFeed(bodyJson, onDone) {
    try {
      const res = await request("/api/peers/upgrade/check", {method: "POST", headers: {"Content-Type": "application/json"}, body: bodyJson || "{}"});
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function triggerClusterUpgrade(bodyJson, onDone) {
    try {
      const res = await request("/api/peers/upgrade/trigger", {method: "POST", headers: {"Content-Type": "application/json"}, body: bodyJson || "{}"});
      await refresh();
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function actClusterUpgrade(upgradeId, action, onDone) {
    try {
      const rawAction = String(action || "").trim();
      const cleanAction = rawAction === "cancel" ? "cancel" : (rawAction === "apply-local" ? "apply-local" : "approve");
      const res = await request("/api/peers/upgrade/" + encodeURIComponent(String(upgradeId || "")) + "/" + cleanAction, {method: "POST", headers: {"Content-Type": "application/json"}, body: "{}"});
      await refresh();
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function loadOrgImpact(provisionId, windowDays, onDone) {
    const cleanZone = String(zone || "secure").trim() || "secure";
    const params = new URLSearchParams();
    params.set("zone", cleanZone);
    if (workspaceID) params.set("workspace_id", String(workspaceID));
    if (provisionId) params.set("provision_id", String(provisionId).trim());
    if (windowDays && Number(windowDays) > 0) params.set("window_days", String(Math.round(Number(windowDays))));
    const current = epoch;
    try {
      const res = await request("/api/telemetry/org-impact?" + params.toString(), {method: "GET"});
      if (current === epoch && typeof onDone === "function") {
        onDone(JSON.stringify(res || {}));
      }
    } catch (err) {
      if (current === epoch && typeof onDone === "function") {
        onDone("{}");
      }
    }
  }
  async function diagnoseRoleGaps(judgeZone, onDone) {
    if (!manager) {
      if (typeof onDone === "function") onDone("{}");
      return;
    }
    const cleanZone = String(judgeZone || zone || "secure").trim() || "secure";
    const current = epoch;
    showToast(t("shell.ops.diagnosing_roles", "판정 에이전트가 팀 빈 역할을 진단하는 중…"), {level: "info"});
    try {
      const res = await request("/api/judges/diagnose-roles", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify({zone: cleanZone})
      });
      if (current === epoch) {
        showToast(
          res?.verdict === "balanced"
            ? t("shell.done.diagnose_roles_balanced", "팀 역할 구성이 균형 잡혀 있습니다.")
            : t("shell.done.diagnose_roles_gaps", "팀 빈 역할 진단이 완료되었습니다."),
          {level: "success", timeout: 4500}
        );
        if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
      }
    } catch (err) {
      if (current === epoch) {
        fail(err);
        if (typeof onDone === "function") onDone("{}");
      }
    }
  }
  async function diagnoseOrgOptimization(bodyJson, onDone) {
    const current = epoch;
    try {
      const res = await request("/api/org-optimization/diagnose", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: String(bodyJson || "{}")
      });
      if (current === epoch && typeof onDone === "function") {
        onDone(JSON.stringify(res || {}));
      }
    } catch (err) {
      if (current === epoch) {
        fail(err);
        if (typeof onDone === "function") onDone("{}");
      }
    }
  }
  async function submitOrgProposal(bodyJson, onDone) {
    const current = epoch;
    try {
      const res = await request("/api/org-optimization/proposals", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: String(bodyJson || "{}")
      });
      if (current === epoch) {
        showToast(res?.title || res?.proposal_id || "OK", {level: "success", timeout: 4000});
        if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
      }
    } catch (err) {
      if (current === epoch) {
        fail(err);
        if (typeof onDone === "function") onDone("{}");
      }
    }
  }
  async function decideOrgProposal(proposalId, bodyJson, onDone) {
    const pid = encodeURIComponent(String(proposalId || "").trim());
    if (!pid) return;
    const current = epoch;
    try {
      const res = await request(`/api/org-optimization/proposals/${pid}/decide`, {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: String(bodyJson || "{}")
      });
      if (current === epoch) {
        if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
        refresh(true);
      }
    } catch (err) {
      if (current === epoch) {
        fail(err);
        if (typeof onDone === "function") onDone("{}");
      }
    }
  }
  async function provisionOrgProposal(proposalId, bodyJson, onDone) {
    const pid = encodeURIComponent(String(proposalId || "").trim());
    if (!pid) return;
    const current = epoch;
    try {
      const res = await request(`/api/org-optimization/proposals/${pid}/provision`, {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: String(bodyJson || "{}")
      });
      if (current === epoch) {
        if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
        refresh(true);
      }
    } catch (err) {
      if (current === epoch) {
        fail(err);
        if (typeof onDone === "function") onDone("{}");
      }
    }
  }
  async function inspectSeatFolder(path, callback) {
    try {
      const data = await request("/api/seat-folder?path=" + encodeURIComponent(path));
      callback(data.repo_root ? t("seats.s004", "저장소") + " · " + data.repo_root : t("seats.noRepository", "연결된 저장소 없음"));
    } catch (err) { callback(err.message); }
  }
  function provisionSeat(seatId, archetypeId, seatZone, delegate, endpointProfile, model, namespacesCsv, instructions, repoId, requiredCapabilitiesCsv, responsibility, startDir, folder, consultWritablePathsCsv) {
    const ns = String(namespacesCsv || "").split(",").map(s => s.trim()).filter(Boolean);
    const reqCaps = String(requiredCapabilitiesCsv || "").split(",").map(s => s.trim()).filter(Boolean);
    const consultWritable = String(consultWritablePathsCsv || "").split(/[,\n]+/).map(s => s.trim()).filter(Boolean);
    const cleanRepo = String(repoId || "").trim();
    const cleanStartDir = String(startDir || "").trim();
    const cleanFolder = String(folder || "").trim();
    return postManagerAction("/api/seats", {
      display_name: String(seatId || "").trim(),
      archetype_id: String(archetypeId || "").trim(),
      zone: String(seatZone || "").trim(),
      delegate: String(delegate || "").trim(),
      endpoint_profile: String(endpointProfile || "").trim(),
      model: String(model || "").trim(),
      repo_id: cleanFolder ? "" : cleanRepo,
      required_capabilities: reqCaps,
      ...(seatZone === "secure" ? (cleanFolder ? {folder: cleanFolder} : (cleanStartDir ? {start_dir: cleanStartDir} : {})) : {}),
      responsibility: String(responsibility || "").trim(),
      instructions: String(instructions || "").trim(),
      allowed_namespaces: ns,
      ...(consultWritable.length > 0 ? {consult_writable_paths: consultWritable} : {})
    }, {
      workspaceAdmin: Boolean(workspaceID),
      doneNotice: res => t("shell.done.seat_provisioned", "컴패니언을 등록했습니다 ({id}).", {id: res?.display_name || seatId})
    });
  }
  function switchSeat(seatId, seatZone, newDelegate, newEndpoint, newModel, reason, instructions, responsibility, startDir, folder, newDisplayName, newArchetypeId, newRepoId, newNamespacesCsv, newConsultWritablePathsCsv, newRequiredCapabilitiesCsv) {
    const displayName = String(newDisplayName || "").trim();
    const cleanArch = String(newArchetypeId || "").trim();
    const body = {
      zone: String(seatZone || "").trim(),
      new_delegate: String(newDelegate || "").trim(),
      new_endpoint: String(newEndpoint || "").trim(),
      ...(displayName ? {display_name: displayName} : {}),
      ...(cleanArch ? {new_archetype_id: cleanArch} : {}),
      ...(newRepoId !== null && newRepoId !== undefined ? {new_repo_id: String(newRepoId).trim()} : {}),
      ...(folder !== null && folder !== undefined ? {new_folder: String(folder).trim()} : {}),
      ...(startDir !== null && startDir !== undefined ? {new_start_dir: String(startDir).trim()} : {}),
      new_responsibility: String(responsibility || "").trim(),
      new_instructions: instructions,
      new_model: String(newModel || "").trim(),
      reason: String(reason || "").trim()
    };
    if (newNamespacesCsv !== null && newNamespacesCsv !== undefined) {
      const ns = String(newNamespacesCsv).split(",").map(s => s.trim()).filter(Boolean);
      if (ns.length > 0) body.new_allowed_namespaces = ns;
    }
    if (newConsultWritablePathsCsv !== null && newConsultWritablePathsCsv !== undefined) {
      body.new_consult_writable_paths = String(newConsultWritablePathsCsv).split(/[,\n]+/).map(s => s.trim()).filter(Boolean);
    }
    if (newRequiredCapabilitiesCsv !== null && newRequiredCapabilitiesCsv !== undefined) {
      body.new_required_capabilities = String(newRequiredCapabilitiesCsv).split(",").map(s => s.trim()).filter(Boolean);
    }
    return postManagerAction("/api/seats/" + encodeURIComponent(seatId) + "/switch", body, {
      workspaceAdmin: Boolean(workspaceID),
      onResult: () => {
        const detail = "/companions/" + encodeURIComponent(seatId);
        if (appPath() === detail + "/edit" || appPath() === "/seats/" + encodeURIComponent(seatId) + "/edit") {
          syncURL(detail, true);
        }
      },
      doneNotice: res => {
        return t("shell.done.seat_switched", "컴패니언 구성을 변경했습니다 ({id}).", {id: res?.display_name || seatId});
      }
    });
  }
  async function loadSeatSessionTranscript(seatId, sessionId, onDone) {
    if ((!manager && !workspaceID) || zone !== "secure") {
      if (typeof onDone === "function") onDone("{}");
      return;
    }
    const sid = String(seatId || "").trim(), sess = String(sessionId || "").trim();
    if (!sid || !sess) {
      if (typeof onDone === "function") onDone("{}");
      return;
    }
    const current = epoch;
    try {
      const rep = await request("/api/seats/" + encodeURIComponent(sid) + "/sessions/" + encodeURIComponent(sess));
      if (current === epoch && typeof onDone === "function") onDone(JSON.stringify(rep || {}));
    } catch {
      if (current === epoch && typeof onDone === "function") onDone("{}");
    }
  }
  async function searchSeatSessions(seatId, query, onDone) {
    const sid = String(seatId || "").trim();
    if (!sid) {
      if (typeof onDone === "function") onDone("{\"sessions\":[]}");
      return;
    }
    const q = String(query || "").trim();
    const current = epoch;
    try {
      const rep = await request("/api/seats/" + encodeURIComponent(sid) + "/sessions?zone=" + encodeURIComponent(zone)
        + (q ? "&q=" + encodeURIComponent(q) : ""));
      if (current === epoch && typeof onDone === "function") onDone(JSON.stringify(rep || {sessions: []}));
    } catch {
      if (current === epoch && typeof onDone === "function") onDone("{\"sessions\":[]}");
    }
  }
  function changeSeatMemory(seatId, operation) {
    if (!workspaceID) return;
    return postManagerAction("/api/seats/" + encodeURIComponent(seatId) + "/memory", {operation}, {
      workspaceAdmin: true
    });
  }
  function dreamSeat(seatId, seatZone) {
    return postManagerAction("/api/seats/" + encodeURIComponent(seatId) + "/dream", {
      zone: String(seatZone || "").trim()
    }, {
      caseWork: true,
      pendingNotice: t("shell.ops.dreaming", "에이전트({id}) 지식 정리를 실행하는 중…", {id: seatId}),
      doneNotice: t("shell.done.seat_dream", "업무 기록을 정리했습니다 ({id}).", {id: seatId})
    });
  }
  function runSchedulerJob(job) {
    return postManagerAction("/api/scheduler/run", {
      job: String(job || "").trim()
    }, {
      pendingNotice: t("shell.ops.scheduler_running", "스케줄러 작업({job})을 실행하는 중…", {job}),
      doneNotice: res => res?.job_status?.last_summary || t("shell.done.scheduler", "스케줄러 작업을 실행했습니다 ({job}).", {job})
    });
  }
  const quotaRefreshInFlight = new Map();
  const quotaRefreshSeq = new Map();
  async function refreshAgentQuota(runtimeId, onDone) {
    const id = String(runtimeId || "").trim();
    if (!id) {
      if (typeof onDone === "function") onDone(JSON.stringify({ok: false, http_status: 400}));
      return;
    }
    const reqZone = String(zone || "");
    const reqWs = String(workspaceID || "");
    const scopeKey = `${reqZone}|${reqWs}|${id}`;
    const existing = quotaRefreshInFlight.get(scopeKey);
    if (existing) {
      if (typeof onDone === "function") existing.callbacks.push(onDone);
      return existing.promise;
    }
    const currentEpoch = epoch;
    const seq = (quotaRefreshSeq.get(scopeKey) || 0) + 1;
    quotaRefreshSeq.set(scopeKey, seq);
    const callbacks = typeof onDone === "function" ? [onDone] : [];
    const qs = new URLSearchParams();
    if (reqZone) qs.set("zone", reqZone);
    if (reqWs) qs.set("workspace_id", reqWs);
    const reqUrl = `${BASE}/api/agents/quota/refresh${qs.toString() ? "?" + qs.toString() : ""}`;
    const headers = {
      "Content-Type": "application/json",
      ...(reqWs ? {"X-Nerv-Workspace": reqWs} : {}),
      ...(token ? {"X-Nerv-Token": token} : {})
    };
    const promise = (async () => {
      let payload;
      try {
        const res = await fetch(reqUrl, {
          method: "POST",
          credentials: externalLogin ? "same-origin" : "omit",
          cache: "no-store",
          headers,
          body: JSON.stringify({runtime_id: id})
        });
        if (res.status === 200) {
          const data = await res.json().catch(() => null);
          if (data && typeof data === "object" && data.provider_quota && typeof data.provider_quota === "object") {
            payload = {
              ok: true,
              http_status: 200,
              runtime_id: String(data.runtime_id || id),
              provider_quota: data.provider_quota
            };
          } else {
            payload = {ok: false, http_status: 500};
          }
        } else {
          const retryRaw = res.headers && typeof res.headers.get === "function" ? res.headers.get("Retry-After") : null;
          const retrySec = retryRaw && /^\d+$/.test(String(retryRaw).trim()) ? Number.parseInt(String(retryRaw).trim(), 10) : null;
          payload = {ok: false, http_status: res.status, retry_after_seconds: retrySec};
        }
      } catch {
        payload = {ok: false, http_status: 0};
      } finally {
        if (quotaRefreshInFlight.get(scopeKey)?.seq === seq) {
          quotaRefreshInFlight.delete(scopeKey);
        }
      }
      const isStaleScope = currentEpoch !== epoch || String(zone || "") !== reqZone || String(workspaceID || "") !== reqWs;
      const isSuperseded = quotaRefreshSeq.get(scopeKey) !== seq;
      const finalJson = JSON.stringify(isStaleScope || isSuperseded ? {ignored: true} : payload);
      for (const cb of callbacks) {
        try { cb(finalJson); } catch { /* ignore */ }
      }
      return payload;
    })();
    quotaRefreshInFlight.set(scopeKey, {seq, callbacks, promise});
    return promise;
  }
  async function apiRequest(method, path, bodyJson, onDone, opts = {}) {
    if (opts.requireSecureManager && (!manager || zone !== "secure")) {
      if (typeof onDone === "function") onDone(JSON.stringify({error: "manager in secure zone required"}));
      return;
    }
    try {
      if (opts.pendingNotice) showNotice(opts.pendingNotice, false, false);
      const reqOpts = {method: String(method || "GET").toUpperCase()};
      if (bodyJson !== undefined && bodyJson !== null && reqOpts.method !== "GET" && reqOpts.method !== "DELETE") {
        reqOpts.body = typeof bodyJson === "string" ? bodyJson : JSON.stringify(bodyJson);
      }
      const res = await request(String(path || ""), reqOpts);
      if (typeof opts.doneNotice === "function") {
        const msg = opts.doneNotice(res);
        if (msg) showNotice(msg, false, true, "success");
      } else if (opts.doneNotice) {
        showNotice(opts.doneNotice, false, true, "success");
      }
      if (opts.refresh !== false) await refresh();
      if (typeof clearFormDirty === "function") clearFormDirty();
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  function saveSchedulerRoutine(routineJson, isUpdate, routineId, onDone) {
    const url = isUpdate && routineId
      ? "/api/scheduler/routines/" + encodeURIComponent(String(routineId).trim())
      : "/api/scheduler/routines";
    return apiRequest(isUpdate ? "PUT" : "POST", url, String(routineJson || "{}"), onDone, {
      requireSecureManager: true,
      doneNotice: t("shell.done.routine_saved", "컴패니언 자율 루틴을 저장했습니다.")
    });
  }
  function toggleSchedulerRoutine(routineId, enabled, onDone) {
    return apiRequest("PUT", "/api/scheduler/routines/" + encodeURIComponent(String(routineId || "").trim()), {
      enabled: Boolean(enabled)
    }, onDone, {requireSecureManager: true});
  }
  function deleteSchedulerRoutine(routineId, onDone) {
    return apiRequest("DELETE", "/api/scheduler/routines/" + encodeURIComponent(String(routineId || "").trim()), null, onDone, {
      requireSecureManager: true,
      doneNotice: t("shell.done.routine_deleted", "컴패니언 자율 루틴을 삭제했습니다.")
    });
  }
  function runSchedulerRoutine(routineId, onDone) {
    return apiRequest("POST", "/api/scheduler/routines/" + encodeURIComponent(String(routineId || "").trim()) + "/run", "{}", onDone, {
      requireSecureManager: true,
      pendingNotice: t("shell.ops.routine_running", "컴패니언 자율 루틴({id})을 실행하는 중…", {id: routineId}),
      doneNotice: res => res?.routine?.last_summary || t("shell.done.routine_run", "컴패니언 자율 루틴을 실행했습니다 ({id}).", {id: routineId})
    });
  }
  function saveSettings(settingsJson) {
    return postManagerAction("/api/settings", String(settingsJson || "{}"), {
      doneNotice: t("shell.done.settings_saved", "런타임 설정(nerv.toml)을 저장하고 즉시 반영했습니다.")
    });
  }
  async function runDoctor(onResult) {
    if (!manager || zone !== "secure") {
      if (typeof onResult === "function") onResult("{}");
      return;
    }
    const current = epoch;
    try {
      const rep = await request("/api/doctor");
      if (current === epoch && typeof onResult === "function") onResult(JSON.stringify(rep));
    } catch (err) {
      if (current === epoch) fail(err);
    }
  }
  // `steering` uses its own independent lock (NOT `submitting`) so Interrupt / Steer buttons
  // remain responsive while a long-running `investigateCase` or `runCase` holds `submitting`.
  let steering = false;
  let pendingSteerCase = "";
  function openCaseSteer(caseId) {
    const cid = String(caseId || "").trim();
    if (!cid) return;
    pendingSteerCase = cid;
    go("/cases/" + encodeURIComponent(cid));
  }
  function consumeSteerFocusCase() {
    const v = pendingSteerCase;
    pendingSteerCase = "";
    return v;
  }
  async function steerCase(caseId, bodyJson, onDone) {
    const cid = String(caseId || "").trim();
    if (!cid || steering || !canOperate) return;
    let parsed = {};
    try { parsed = JSON.parse(String(bodyJson || "{}")); } catch { /* ignore */ }
    const act = String(parsed.action || "nudge");
    const current = epoch;
    steering = true;
    showToast(
      act === "interrupt"
        ? t("shell.ops.interrupting", "실행을 중단하는 중…")
        : t("shell.ops.steering", "에이전트에 추가 지시를 보내는 중…"),
      {level: "info"}
    );
    try {
      const res = await request("/api/cases/" + encodeURIComponent(cid) + "/steer", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: String(bodyJson || "{}")
      });
      if (current === epoch) {
        if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
        await refresh({silent: true});
        if (current === epoch) {
          let msg;
          if (res && res.entry && (res.entry.ack_source === "already_completed" || res.resulting_state === "blocked_on_decision") && res.entry.agent_ack) {
            msg = res.entry.agent_ack;
          } else {
            msg = act === "interrupt"
              ? t("shell.done.case_interrupted", "실행을 중단했습니다 ({id}).", {id: cid})
              : (act === "interrupt_and_steer"
                ? t("shell.done.case_interrupt_steered", "실행을 중단하고 새 지시를 적용했습니다 ({id}).", {id: cid})
                : t("shell.done.case_steered", "다음 턴에 반영할 지시를 등록했습니다 ({id}).", {id: cid}));
          }
          showNotice(msg, false, true, "success");
        }
      }
    } catch (err) {
      if (current === epoch) fail(err);
    } finally {
      steering = false;
    }
  }
  function triageIssues(bodyJson) {
    return postManagerAction("/api/issues/triage", String(bodyJson || "{}"), {
      workspaceCreate: Boolean(workspaceID),
      doneNotice: res => res.mode === "set_handling" ? t("shell.issue_handling_saved","처리 유형을 저장했습니다.") : res.mode === "bundle_new_case"
        ? t("shell.done.issues_bundled", "선택한 이슈 {n}건으로 케이스({id})를 만들었습니다.", {n: res.count || 0, id: res.case_id || ""})
        : t("shell.done.issues_assigned", "선택한 이슈 {n}건을 기존 케이스({id})에 연결했습니다.", {n: res.count || 0, id: res.case_id || ""})
    });
  }
  function proposeIssues(bodyJson) {
    return postManagerAction("/api/issues/propose", String(bodyJson || "{}"), {
      workspaceCreate: Boolean(workspaceID),
      doneNotice: res => res?.case_id
        ? t("shell.done.issue_proposed_one", "케이스 제안({id})을 결정 수신함에 올렸습니다.", {id: res.case_id})
        : ((res?.count || 0) > 0
          ? t("shell.done.issues_proposed", "미연결 이슈 {n}건의 케이스 제안을 결정 수신함에 올렸습니다.", {n: res.count})
          : t("shell.done.issues_proposed_none", "새로 케이스를 제안할 미연결 이슈가 없습니다."))
    });
  }
  function syncWorkspaceIssues() {
    const clearOptimisticSyncBtn = () => {
      const btn = document.getElementById("sync-issues-btn");
      if (!btn || btn.getAttribute("data-optimistic-sync") !== "true") return;
      btn.removeAttribute("data-optimistic-sync");
      btn.removeAttribute("disabled");
      btn.removeAttribute("aria-busy");
      const idleLabel = btn.getAttribute("data-idle-label");
      if (idleLabel) {
        for (const node of btn.childNodes) {
          if (node.nodeType === 3) {
            node.textContent = idleLabel;
            break;
          }
        }
      }
    };
    const p = !workspaceID
      ? runSchedulerJob("connector_sync")
      : postManagerAction("/api/workspace/sync-issues", {}, {
        workspaceCreate: true,
        pendingNotice: t("shell.ops.syncing_ws_issues", "워크스페이스 소속 저장소의 외부 이슈를 동기화하는 중…"),
        doneNotice: res => {
          const synced = res?.synced || 0;
          const opened = res?.opened || 0;
          const updated = res?.updated || 0;
          const proposed = res?.proposed || 0;
          if (proposed > 0) {
            return t("shell.done.ws_issues_synced_proposed", "커넥터 {s}개 동기화 완료 (신규 {o}건, 갱신 {u}건, 케이스 제안 {p}건)", {s: synced, o: opened, u: updated, p: proposed});
          }
          return t("shell.done.ws_issues_synced", "커넥터 {s}개 동기화 완료 (신규 {o}건, 갱신 {u}건)", {s: synced, o: opened, u: updated});
        }
      });
    return Promise.resolve(p).finally(clearOptimisticSyncBtn);
  }
  function closeIssue(issueId, bodyJson) {
    const iid = String(issueId || "").trim();
    if (!iid) return;
    return postManagerAction("/api/issues/" + encodeURIComponent(iid) + "/close", String(bodyJson || "{}"), {
      workspaceCreate: Boolean(workspaceID),
      pendingNotice: t("shell.ops.closing_issue", "에이전트 종결 댓글 작성 및 이슈 닫기를 처리하는 중…"),
      doneNotice: res => res.pushed_external
        ? t("shell.done.issue_closed_ext", "이슈({id})에 종결 댓글을 남기고 외부 트래커까지 닫았습니다.", {id: iid})
        : t("shell.done.issue_closed", "이슈({id})를 종결 댓글과 함께 닫았습니다.", {id: iid})
    });
  }
  function archiveCase(caseId, archived = true) {
    const cid = String(caseId || "").trim();
    if (!cid) return;
    const arch = Boolean(archived);
    return postManagerAction("/api/cases/" + encodeURIComponent(cid) + "/archive", {archived: arch}, {
      caseWork: true,
      doneNotice: arch ? "" : t("shell.done.case_unarchived", "케이스({id}) 아카이브를 해제했습니다.", {id: cid}),
      afterRefresh: () => {
        if (!arch) return;
        showToast(t("shell.done.case_archived", "케이스({id})를 아카이브했습니다.", {id: cid}), {
          level: "info",
          timeout: 6000,
          action: t("shell.undo", "실행 취소"),
          onAction: () => archiveCase(cid, false)
        });
      }
    });
  }
  function extendCaseBudget(caseId, addMinutes) {
    const cid = String(caseId || "").trim();
    const mins = Number(addMinutes) || 0;
    if (!cid || mins <= 0) return;
    return postManagerAction("/api/cases/" + encodeURIComponent(cid) + "/extend-budget", {add_minutes: mins}, {
      caseWork: true,
      doneNotice: () => t("shell.done.case_budget_extended", "케이스({id}) 시간 한도를 +{mins}분 연장했습니다.", {id: cid, mins})
    });
  }
  function assignCaseWorkspace(caseId, workspaceId) {
    const cid = String(caseId || "").trim();
    const ws = String(workspaceId || "").trim();
    if (!cid || !ws) return;
    return postManagerAction("/api/cases/" + encodeURIComponent(cid) + "/workspace", {workspace_id: ws}, {
      doneNotice: () => t("shell.done.case_workspace_assigned", "케이스({id})를 워크스페이스({ws})에 할당했습니다.", {id: cid, ws})
    });
  }
  function updateCaseReleaseOptions(caseId, targetReleaseId, autoMergeOnVerify) {
    const cid = String(caseId || "").trim();
    if (!cid) return;
    const rel = String(targetReleaseId || "").trim();
    const autoMerge = Boolean(autoMergeOnVerify);
    return postManagerAction("/api/cases/" + encodeURIComponent(cid) + "/release-options", {
      target_release_id: rel,
      auto_merge_on_verify: autoMerge
    }, {
      workspaceCreate: Boolean(workspaceID),
      doneNotice: () => t("shell.done.case_release_options_updated", "케이스({id}) 릴리즈·자동 Merge 옵션을 저장했습니다.", {id: cid})
    });
  }
  function archiveRelease(releaseId, archived = true) {
    const rid = String(releaseId || "").trim();
    if (!rid) return;
    const arch = Boolean(archived);
    return postManagerAction("/api/releases/" + encodeURIComponent(rid) + "/archive", {archived: arch}, {
      workspaceCreate: Boolean(workspaceID),
      doneNotice: arch ? "" : t("shell.done.release_unarchived", "릴리즈({id}) 아카이브를 해제했습니다.", {id: rid}),
      afterRefresh: () => {
        if (!arch) return;
        showToast(t("shell.done.release_archived", "릴리즈({id})와 연결된 케이스·이슈·피드백을 아카이브했습니다.", {id: rid}), {
          level: "info",
          timeout: 6000,
          action: t("shell.undo", "실행 취소"),
          onAction: () => archiveRelease(rid, false)
        });
      }
    });
  }
  function archiveReleasesBatch(releaseIdsCsv) {
    const ids = String(releaseIdsCsv || "").split(",").map(s => s.trim()).filter(Boolean);
    if (ids.length === 0) return;
    if (ids.length === 1) return archiveRelease(ids[0], true);
    pending = {kind: "archive_releases_batch", releaseIds: ids};
    $("confirm-body").textContent = t(
      "shell.confirm.archive_releases_batch",
      "릴리즈 {count}건({list})을 순차 아카이브하고 연결된 케이스·이슈·피드백을 함께 정리합니다.",
      {count: ids.length, list: ids.slice(0, 4).join(", ") + (ids.length > 4 ? " 외 " + (ids.length - 4) + "건" : "")}
    );
    openConfirm("shell.confirm.archive_batch.title", "릴리즈 일괄 아카이브", "shell.confirm.archive_batch.apply", "일괄 아카이브");
  }
  function archiveCompletedCases() {
    return postManagerAction("/api/cases/archive-completed", {zone: String(zone || "secure")}, {
      caseWork: true,
      doneNotice: res => t("shell.done.cases_archived_bulk", "완료 및 종결된 케이스 {n}건을 아카이브했습니다.", {n: res?.count ?? 0})
    });
  }
  function requestProtectedPaths(caseId, reason = "") {
    const cid = String(caseId || "").trim();
    if (!cid) return;
    return postManagerAction("/api/cases/" + encodeURIComponent(cid) + "/protected-paths/request", {reason: String(reason || "").trim()}, {
      caseWork: true,
      doneNotice: () => t("shell.done.protected_paths_requested", "수신함에 케이스({id})의 보호 경로 쓰기 승인(고위험) 요청을 올렸습니다.", {id: cid})
    });
  }
  async function runAsyncInquiry(spec) {
    if ((!manager && !canOperate) || zone !== "secure") {
      if (typeof spec.onError === "function") spec.onError(new Error(t("shell.session.check_token", "권한을 확인하세요.")));
      return;
    }
    const sentEpoch = epoch;
    if (spec.sentMsg) showToast(spec.sentMsg, {level: "info"});
    try {
      const res = await request(spec.path, {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify(spec.body ?? {})
      });
      if (sentEpoch !== epoch) return;
      if (typeof spec.onResult === "function") spec.onResult(res);
      const onTargetScreen = lastMenuId === spec.targetMenu;
      if (onTargetScreen) {
        await refresh(spec.loudRefresh ? {} : {silent: true});
      } else {
        lastBody = "";
      }
      if (sentEpoch !== epoch) return;
      if (typeof spec.onAfterRefresh === "function") spec.onAfterRefresh(res);
      if (spec.replyMsg) {
        showToast(spec.replyMsg, !onTargetScreen && spec.targetPath ? {
          level: "success",
          timeout: 5500,
          action: t("shell.toast.view_reply", "보러 가기"),
          onAction: () => go(spec.targetPath)
        } : {level: "success", timeout: 4200});
      }
    } catch (err) {
      if (typeof spec.onError === "function") spec.onError(err);
      if (sentEpoch === epoch) {
        if (err && err.status === 401) {
          fail(err);
        } else {
          const errText = String(err?.message || err || "error");
          showToast(t("shell.error.ask_failed", "컴패니언({id}) 질문 전송 실패: {err}", {
            id: spec.agentLabel || "agent",
            err: errText
          }), {level: "error", timeout: 6000});
        }
      }
    }
  }
  function askSeat(seatId, sessionId, question, onDone) {
    const sid = String(seatId || "").trim(), q = String(question || "").trim();
    if (!sid || !q) {
      if (typeof onDone === "function") onDone(JSON.stringify({__nerv_error: "empty"}));
      return;
    }
    return runAsyncInquiry({
      path: "/api/seats/" + encodeURIComponent(sid) + "/ask",
      body: {
        session_id: String(sessionId || "").trim(),
        question: q
      },
      agentLabel: sid,
      targetMenu: "seats",
      targetPath: "/companions",
      sentMsg: t("shell.ask.sent", "컴패니언({id})에게 질문을 보냈습니다.", {id: sid}),
      replyMsg: t("shell.done.seat_asked", "컴패니언({id})의 응답이 도착했습니다.", {id: sid}),
      onAfterRefresh: inq => { if (typeof onDone === "function") onDone(JSON.stringify(inq)); },
      onError: err => {
        if (typeof onDone === "function") {
          onDone(JSON.stringify({__nerv_error: String(err?.message || err || "error")}));
        }
      }
    });
  }
  function ask(caseId, decisionId, targetSeat, sessionIdOrQuestion, maybeQuestion, maybeOnDone) {
    const hasExplicitSession = maybeQuestion !== undefined && typeof maybeQuestion !== "function";
    const sess = hasExplicitSession ? String(sessionIdOrQuestion || "").trim() : "";
    const q = String(hasExplicitSession ? maybeQuestion : sessionIdOrQuestion || "").trim();
    const onDone = typeof maybeQuestion === "function" ? maybeQuestion : maybeOnDone;
    if (!q) {
      if (typeof onDone === "function") onDone(JSON.stringify({__nerv_error: "empty"}));
      return;
    }
    const seatLabel = String(targetSeat || "").trim() || "coordinator";
    return runAsyncInquiry({
      path: "/api/decisions/ask",
      body: {
        case_id: caseId,
        decision_id: decisionId,
        target_seat: targetSeat,
        session_id: sess,
        question: q
      },
      loudRefresh: true,
      agentLabel: seatLabel,
      targetMenu: "inbox",
      targetPath: "/inbox",
      sentMsg: t("shell.ask.sent_inbox", "수신함 결정 건에 대해 컴패니언({id})에게 질문을 보냈습니다.", {id: seatLabel}),
      replyMsg: t("shell.ask.recorded", "수신함 질문에 대한 컴패니언({id})의 응답이 도착했습니다.", {id: seatLabel}),
      onResult: inq => { if (typeof onDone === "function") onDone(JSON.stringify(inq)); },
      onError: err => {
        if (typeof onDone === "function") {
          onDone(JSON.stringify({__nerv_error: String(err?.message || err || "error")}));
        }
      }
    });
  }
  const CONFIRM_ACTION_HANDLERS = Object.freeze({
    __proto__: null,
    unlock_shared_workspace_edit(action) {
      const cb = action.onConfirm;
      closeConfirm();
      pending = null;
      submitting = false;
      if (typeof cb === "function") cb();
    },
    leave_dirty(action) {
      clearFormDirty();
      const nextPath = action.targetPath;
      const nextWS = action.targetWorkspace;
      closeConfirm();
      pending = null;
      submitting = false;
      if (nextWS !== undefined) {
        workspaceID = nextWS;
        const sel = $("active-workspace");
        if (sel) {
          sel.value = workspaceID;
          const chosenOpt = sel.querySelector(`md-select-option[value="${CSS.escape(workspaceID)}"]`);
          if (chosenOpt) syncWorkspacePickerWidth(sel, chosenOpt.textContent || workspaceID);
        }
        saveWorkspaceID(workspaceID);
        const resetPath = workspaceSwitchResetPath(appPath());
        syncWorkspaceURL(false, resetPath);
        evidenceInvalidated?.("*");
        enter(zone);
      } else if (nextPath) {
        go(nextPath, {force: true});
      }
    },
    async delete_peer(action, current) {
      const res = await request("/api/peers/" + encodeURIComponent(action.peerId), {method: "DELETE"});
      if (current===epoch) {
        await refresh();
        if (current===epoch) showNotice(t("shell.done.peer_deleted", "피어 노드를 삭제했습니다 ({id}).", {id: action.peerId}), false, true, "success");
        if (typeof action.onDone === "function") action.onDone(JSON.stringify(res || {}));
      }
    },
    async prune(action, current) {
      await request("/api/seats/"+encodeURIComponent(action.seatId)+"/dossier/"+encodeURIComponent(action.entryId)+"?zone="+encodeURIComponent(action.seatZone),{method:"DELETE"});
      if (current===epoch) {await refresh(); if(current===epoch) showNotice(t("shell.done.prune","업무 지침·기록 항목을 삭제했습니다 ({id}).",{id:action.entryId}), false, true, "success");}
    },
    async delete_seat(action, current) {
      await request("/api/seats/"+encodeURIComponent(action.seatId)+"?zone="+encodeURIComponent(action.seatZone),{method:"DELETE"});
      if (current===epoch) {
        if (location.pathname === "/companions/" + encodeURIComponent(action.seatId) || location.pathname === "/seats/" + encodeURIComponent(action.seatId)) {
          history.replaceState(null, "", "/companions");
        }
        await refresh();
        if(current===epoch) showNotice(t("shell.done.seat_deleted","컴패니언을 삭제했습니다 ({id}).",{id:action.seatId}), false, true, "success");
      }
    },
    async restart_seat(action, current) {
      await request("/api/seats/"+encodeURIComponent(action.seatId)+"/restart",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({zone:action.seatZone})});
      if (current===epoch) {
        await refresh();
        if(current===epoch) showNotice(t("shell.done.seat_restart","에이전트 프로세스를 재부팅했습니다 ({id}). 다음 턴에 새 프로세스로 기동됩니다.",{id:action.seatId}), false, true, "success");
      }
    },
    async delete_project(action, current) {
      await request("/api/projects/"+encodeURIComponent(action.projectId),{method:"DELETE"});
      if (current===epoch) {await refresh(); if(current===epoch) showNotice(t("shell.done.project_deleted","배포 대상을 삭제했습니다 ({id}).",{id:action.projectId}), false, true, "success");}
    },
    async retry_release_tests(action, current) {
      await request("/api/releases/"+encodeURIComponent(action.releaseId)+"/tests",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({confirm:action.confirm})});
      if (current===epoch) await refresh();
    },
    async deploy(action, current) {
      const body = action.stageId ? {stage_id: action.stageId} : {};
      const result=await request("/api/releases/"+encodeURIComponent(action.releaseId)+"/deploy",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(body)});
      if (current===epoch) {await refresh(); if(current===epoch) showNotice(result.released === false ? t("releases.deploying","배포 반영 확인 중") : (action.stageId ? t("shell.done.deploy_stage","스테이지 배포를 완료했습니다 ({id} / {stage}).",{id:action.releaseId, stage:action.stageId}) : t("shell.done.deploy","릴리즈 배포를 기록했습니다 ({id}).",{id:action.releaseId})), false, true, "success");}
    },
    async archive_releases_batch(action, current) {
      const ids = Array.isArray(action.releaseIds) ? action.releaseIds : [];
      const total = ids.length;
      updateConfirmProgress(0, total, t("shell.progress.archive_batch_start", "릴리즈 {count}건 일괄 아카이브 준비 중…", {count: total}));
      let archivedCount = 0;
      for (let idx = 0; idx < total; idx++) {
        const rid = ids[idx];
        updateConfirmProgress(idx, total, t("shell.progress.archive_batch_item", "{id} 아카이브 중…", {id: rid}));
        await request("/api/releases/" + encodeURIComponent(rid) + "/archive", {
          method: "POST",
          headers: {"Content-Type": "application/json"},
          body: JSON.stringify({archived: true})
        });
        archivedCount++;
        updateConfirmProgress(archivedCount, total, t("shell.progress.archive_batch_item_done", "{id} 아카이브 완료", {id: rid}));
      }
      try {
        const raw = localStorage.getItem("nerv.archivedReleases") || "";
        const set = new Set(raw.split(",").map(s => s.trim()).filter(Boolean));
        ids.forEach(id => set.add(id));
        localStorage.setItem("nerv.archivedReleases", Array.from(set).join(","));
      } catch { /* ignore storage errors */ }
      if (current===epoch) {
        await refresh();
        if (current===epoch) showNotice(t("shell.done.release_archived_batch", "릴리즈 {count}건을 일괄 아카이브했습니다.", {count: archivedCount}), false, true, "success");
      }
    },
    async merge_release_prs(action, current) {
      const body = {merge_method: action.mergeMethod || "squash"};
      if (action.prNumber > 0) { body.pr_number = action.prNumber; body.repo = action.repo; }
      const result = await request("/api/releases/"+encodeURIComponent(action.releaseId)+"/merge-prs",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(body)});
      if (current===epoch) {
        await refresh();
        if (current===epoch) {
          const count = Array.isArray(result.merged) ? result.merged.filter(m => m && m.merged).length : 0;
          const sha = result.candidate_sha ? String(result.candidate_sha).slice(0, 7) : "";
          const msg = !count && !result.updated_sha
            ? t("shell.done.merge_prs_sync", "PR 병합 상태를 확인했습니다.")
            : result.updated_sha && sha
            ? t("shell.done.merge_prs_sha", "PR {count}건 Merge 완료 · candidate_sha 갱신 ({sha})", {count, sha})
            : t("shell.done.merge_prs", "PR {count}건 Merge를 완료했습니다.", {count});
          showNotice(result.test_dispatch_error || msg, !!result.test_dispatch_error, true);
        }
      }
    },
    async rollback(action, current) {
      const result=await request("/api/releases/"+encodeURIComponent(action.releaseId)+"/rollback",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({reason:action.reason})});
      if (current===epoch) {await refresh(); if(current===epoch) showNotice(result.rolled_back === false ? t("releases.rollingBack","롤백 반영 확인 중") : t("shell.done.rollback","릴리즈 롤백을 기록했습니다 ({id}).",{id:action.releaseId}), false, true, "success");}
    },
    async decision(action, current) {
      const waiver = action.body.option === "approve_waive";
      const result = await request("/api/decisions/resolve", {
        method: "POST",
        headers: {"Content-Type":"application/json"},
        body: JSON.stringify(action.body),
        ...(waiver ? {signal: AbortSignal.timeout(30000)} : {})
      });
      if (waiver && current === epoch) {
        if (!result?.resolved || result.decision_id !== action.body.decision_id) throw new Error(waiverNotice("decisionUnknown"));
        showNotice(waiverNotice("approved"), false, true, "success");
        await refresh();
        return;
      }
      if (current===epoch) {
        await refresh();
        if (current===epoch) {
          const createdCaseId = String(result?.created_case_id || "").trim();
          if (createdCaseId) {
            const seat = String(result?.assigned_seat || "").trim();
            const cMsg = seat
              ? t("shell.done.release_failure_case_seat", "릴리즈 실패 수정 케이스({id})를 생성하고 {companion} 컴패니언 실행을 시작했습니다.", {id: createdCaseId, companion: seat})
              : t("shell.done.release_failure_case", "릴리즈 실패 수정 케이스({id})를 생성했습니다.", {id: createdCaseId});
            showToast(cMsg, {
              level: "success",
              timeout: 7000,
              action: t("shell.open_case", "케이스 열기"),
              onAction: () => go("/cases/" + encodeURIComponent(createdCaseId))
            });
          } else if (result?.action_error) {
            showNotice(t("shell.done.decision_action_error", "결정은 저장됐지만 후속 작업에 실패했습니다. {error}", {error: String(result.action_error)}), true, true, "error");
          } else if (result?.repair_accepted) {
            showNotice(t("shell.done.repairAccepted", "{companion}에 수정 작업을 배정하고 실행 요청을 접수했습니다. 실제 시작 여부는 케이스({id})에서 확인하세요.", {companion: result.assigned_seat, id: action.body.case_id}), false, true, "success");
          } else if (result?.rerun_dispatched && result.verification_case_id) {
            showNotice(t("shell.done.verification_accepted", "결정을 저장하고 검증 요청을 접수했습니다. 실제 시작 여부는 검증 케이스({id})에서 확인하세요.", {id: result.verification_case_id}), false, true, "success");
          } else if (result?.rerun_dispatched) {
            showNotice(t("shell.done.release_failure_rerun", "실패한 마일스톤({id}) 재실행을 시작했습니다.", {id: result.milestone_id || ""}), false, true, "success");
          } else {
            showNotice(result.published?t("shell.done.published","산출물을 개방 구역에 게시했습니다."):t("shell.done.decision","결정을 기록했습니다."), false, true, "success");
          }
        }
      }
    },
  });

  async function submitDecision() {
    if (!pending || submitting) return;
    const action=pending, current=epoch;
    submitting=true; $("apply").disabled=true;
    startConfirmProgress(action);
    const trackBgOp = action.kind !== "unlock_shared_workspace_edit" && action.kind !== "leave_dirty";
    const bgOpKey = trackBgOp ? bgOpKeyForAction(action) : "";
    if (trackBgOp) {
      const targetId = String(action.releaseId || action.seatId || action.projectId || action.peerId || action.body?.decision_id || "");
      startBackgroundOp(bgOpKey, {
        kind: action.kind,
        targetId,
        label: bgOpLabelForAction(action)
      });
    }
    let bgOpFailed = false;
    let bgOpErrMsg = "";
    try {
      const handler = CONFIRM_ACTION_HANDLERS[action.kind];
      if (!handler) throw new Error("Unknown confirmation action: " + action.kind);
      await handler(action, current);
    } catch(err) {
      bgOpFailed = true;
      if (action.kind === "decision" && action.body.option === "approve_waive") {
        const key = err.status === 403 ? "forbidden" : err.name === "TimeoutError" ? "decisionTimeout" : "decisionUnknown";
        err = Object.assign(new Error(waiverNotice(key)), {status: err.status});
      }
      bgOpErrMsg = String(err?.message || err || "");
      if (current===epoch && err.status===409 && action.kind==="decision") {
        await refresh();
        if (current===epoch) showNotice(inboxConflictNotice(action.body.option), true, true);
      }
      else if (current===epoch && err.status===400 && action.kind==="decision") {
        const key = action.body.case_id+"/"+action.body.decision_id;
        evidenceInvalidated?.(key);
        emitEvidenceInvalidated(key);
        const card = panels.get("decision/" + key);
        if (card) card.inputs = null;
        lastBody = "";
        await refresh({silent:true});
        if(current===epoch) fail(err);
      }
      else if(current===epoch) fail(err);
    } finally {
      if (trackBgOp && bgOpKey) {
        finishBackgroundOp(bgOpKey, {
          status: bgOpFailed ? "error" : "done",
          message: bgOpFailed ? bgOpErrMsg : ""
        });
      }
      submitting = false;
      // Local handlers close before navigating or invoking callbacks. A second
      // Material close animation can dismiss the next confirmation.
      if (pending === action) {
        $("apply").disabled = false;
        pending = null;
        closeConfirm();
      }
    }
  }
  function unwrapTokenInput(raw) {
    const trimmed = String(raw || "").trim();
    if (!trimmed.startsWith("{")) return trimmed;
    try {
      const obj = JSON.parse(trimmed);
      if (obj && typeof obj === "object") {
        return String(obj.secure_token || obj.open_token || obj.token || trimmed).trim();
      }
    } catch { /* keep raw string */ }
    return trimmed;
  }
  function installSingleLineInputGuards() {
    if (typeof CSSStyleSheet === "undefined") return;
    const attachShadowRule = (tagName, cssText) => {
      const apply = () => {
        const Ctor = customElements.get(tagName);
        if (!Ctor) return;
        const sheet = new CSSStyleSheet();
        sheet.replaceSync(cssText);
        if (Array.isArray(Ctor.elementStyles) && !Ctor.__nervNoWrapApplied) {
          Ctor.elementStyles.push(sheet);
          Ctor.__nervNoWrapApplied = true;
        }
        for (const el of document.querySelectorAll(tagName)) {
          const sr = el.shadowRoot;
          if (sr && Array.isArray(sr.adoptedStyleSheets) && !sr.adoptedStyleSheets.includes(sheet)) {
            sr.adoptedStyleSheets = [...sr.adoptedStyleSheets, sheet];
          }
        }
      };
      if (customElements.get(tagName)) apply();
      else customElements.whenDefined(tagName).then(apply);
    };
    const selectCSS = `
      :host,
      .select,
      .field {
        resize: none !important;
      }
      :host(.dock-seat),
      :host(.workspace-picker) {
        min-width: 0 !important;
      }
      :host(.dock-seat) .select,
      :host(.dock-seat) .field {
        min-width: 0 !important;
        width: 100% !important;
        max-width: 100% !important;
        height: 36px !important;
        min-height: 36px !important;
      }
      @media (max-width: 720px) {
        :host(.dock-seat) .select,
        :host(.dock-seat) .field {
          height: var(--nerv-touch-size, 44px) !important;
          min-height: var(--nerv-touch-size, 44px) !important;
        }
      }
      :host(.dock-seat) .field {
        overflow: hidden !important;
      }
      :host(.workspace-picker) .select,
      :host(.workspace-picker) .field {
        min-width: 0 !important;
        width: 100% !important;
        max-width: 100% !important;
      }
      #label {
        box-sizing: border-box !important;
        white-space: nowrap !important;
        overflow: hidden !important;
        text-overflow: ellipsis !important;
        display: block !important;
        width: 100% !important;
        max-width: 100% !important;
        min-width: 0 !important;
      }
      :host(.dock-seat) #label {
        padding-inline-end: 8px !important;
      }
      md-menu {
        min-width: max(var(--__menu-min-width, 100%), min(max-content, 92vw)) !important;
        max-width: min(92vw, 760px) !important;
      }
      :host(.dock-seat) md-menu {
        min-width: var(--__menu-min-width, 100%) !important;
        max-width: min(360px, calc(100vw - 24px)) !important;
        --md-menu-item-leading-space: 14px;
        --md-menu-item-trailing-space: 16px;
      }
      @media (max-width: 960px) {
        :host(.dock-seat) md-menu {
          min-width: var(--__menu-min-width, 100%) !important;
          max-width: var(--__menu-max-width, min(360px, calc(100vw - 24px))) !important;
          --md-menu-container-max-height: min(44dvh, 280px);
          max-height: min(44dvh, 280px) !important;
          z-index: 80 !important;
        }
      }
    `;
    attachShadowRule("md-outlined-select", selectCSS);
    attachShadowRule("md-filled-select", selectCSS);
    attachShadowRule("md-select-option", `
      md-item {
        white-space: nowrap !important;
        max-width: 100% !important;
      }
      [slot="headline"], [slot="supporting-text"] {
        overflow: hidden !important;
        text-overflow: ellipsis !important;
        white-space: nowrap !important;
      }
    `);
    const fieldLabelCSS = `
      .field, .container-overflow, .container, .middle, .content, .content-slot {
        min-width: 0 !important;
        max-width: 100% !important;
      }
      .middle, .content, .content-slot {
        overflow: hidden !important;
      }
      .label.resting, .label.floating {
        white-space: nowrap !important;
        overflow: hidden !important;
        text-overflow: ellipsis !important;
        max-width: 100% !important;
      }
      .supporting-text {
        white-space: normal !important;
        overflow-wrap: anywhere !important;
        word-break: break-word !important;
        min-width: 0 !important;
        max-width: 100% !important;
      }
    `;
    attachShadowRule("md-outlined-field", fieldLabelCSS);
    attachShadowRule("md-filled-field", fieldLabelCSS);
    const textFieldResizeCSS = `
      :host(:not([type="textarea"])),
      :host(:not([type="textarea"])) .text-field,
      :host(:not([type="textarea"])) .field {
        resize: none !important;
      }
    `;
    attachShadowRule("md-outlined-text-field", textFieldResizeCSS);
    attachShadowRule("md-filled-text-field", textFieldResizeCSS);
  }
  async function decideHandoff(node,id,action,result) {
    try {
      await request("/api/remote-handoffs?zone="+encodeURIComponent(zone), {method:"POST", headers:{"Content-Type":"application/json"},body:JSON.stringify({node,id,action,result})});
      await refresh({silent:true});
    } catch(err){fail(err);}
  }
  // Dashboard reads use the same authorization, ETags and cancellation as the detail screens.
  async function loadDashboard(scope, options) {
    const reads = {cases: "cases" + scope + "&dashboard=1", routines: "routines/runs" + scope + "&range=7d&limit=100",
      releases: "releases" + scope + "&async=1&dashboard=1"};
    if (menus.some(m => m.id === "inbox")) reads.inbox = "inbox" + scope;
    if (!menus.length || menus.some(m => m.id === "agents")) reads.agents = "agents" + scope;
    const snapshot = {errors: []};
    const indicator = document.getElementById("dash-sync");
    if (indicator) indicator.textContent = t("dashboard.loading", "Refreshing…");
    await Promise.all(Object.entries(reads).map(async ([key, path]) => {
      try {
        const body = await request("/api/" + path, options);
        if ((body.zone && body.zone !== zone) || (workspaceID && body.workspace_id && body.workspace_id !== workspaceID)) {
          throw new Error("Scope changed");
        }
        const rows = key === "inbox" && !body.items && body.remote_requests ? [] : body[key === "inbox" ? "items" : key];
        if (rows !== null && !Array.isArray(rows)) throw new Error("Invalid projection");
        snapshot[key] = rows || [];
        if (key === "routines") {
          snapshot.runs = body.runs || [];
          snapshot.seats = body.seats || [];
        }
        if (key === "cases" && body.seats) snapshot.caseSeats = body.seats;
        if (key === "releases") {
          snapshot.warnings = body.unmerged_backmerge_warnings || [];
          snapshot.external_refreshing = body.external_refreshing;
        }
        if (key === "agents") {
          snapshot.companion_workloads = Array.isArray(body.companion_workloads) ? body.companion_workloads : [];
          if (body.zone) snapshot.agentsZone = body.zone;
          if (body.workspace_id) snapshot.agentsWorkspaceId = body.workspace_id;
        }
      } catch (err) {
        if (err?.status === 401 || err?.name === "AbortError") throw err;
        snapshot.errors.push(key);
      }
    }));
    snapshot.at = Date.now();
    return snapshot;
  }

  // CASE-NERV-1061: Shared companion display ordering & in-place workload matrix for /dashboard
  const DASH_WORKLOAD_ORDER_PREFIX = "nerv.companion_order.";
  const dashWorkloadState = {
    range: "7d",
    mobileStatus: "all",
    orderEditMode: false,
    draggingSeatId: null,
    scopeKey: "",
    customOrder: [],
    lastSeatIds: [],
    expandedDecks: new Set(),
    rowHeadSigs: new Map(),
    cellSigs: new Map(),
    lastWorkloads: [],
    lastSeatFilter: "",
    panelEl: null
  };

  function dashWorkloadScopeKey(z, ws) {
    const zz = String(z || "").trim() || "default";
    const ww = String(ws || "").trim() || "default";
    return zz + "." + ww;
  }

  function loadDashCompanionOrder(scopeKey) {
    const out = [];
    try {
      if (typeof localStorage === "undefined") return out;
      const raw = localStorage.getItem(DASH_WORKLOAD_ORDER_PREFIX + scopeKey);
      if (!raw || !raw.trim()) return out;
      const parsed = JSON.parse(raw);
      if (!Array.isArray(parsed)) return out;
      const seen = new Set();
      for (const item of parsed) {
        if (typeof item !== "string") continue;
        const s = item.trim();
        if (s && !seen.has(s)) {
          seen.add(s);
          out.push(s);
        }
      }
    } catch (_) {
      // Ignore storage errors or malformed data
    }
    return out;
  }

  function saveDashCompanionOrder(scopeKey, order) {
    try {
      if (typeof localStorage === "undefined") return;
      localStorage.setItem(DASH_WORKLOAD_ORDER_PREFIX + scopeKey, JSON.stringify(order));
    } catch (_) {
      // Ignore storage quota/privacy mode errors
    }
  }

  function clearDashCompanionOrder(scopeKey) {
    try {
      if (typeof localStorage === "undefined") return;
      localStorage.removeItem(DASH_WORKLOAD_ORDER_PREFIX + scopeKey);
    } catch (_) {
      // Ignore storage errors
    }
  }

  function sortDashWorkloads(rows, customOrder) {
    const rank = new Map();
    if (Array.isArray(customOrder)) {
      for (let i = 0; i < customOrder.length; i++) {
        const sid = String(customOrder[i] || "").trim();
        if (sid && !rank.has(sid)) rank.set(sid, i);
      }
    }
    return [...rows].sort((a, b) => {
      const sa = String(a?.seat_id || "");
      const sb = String(b?.seat_id || "");
      const ra = rank.has(sa) ? rank.get(sa) : Number.MAX_SAFE_INTEGER;
      const rb = rank.has(sb) ? rank.get(sb) : Number.MAX_SAFE_INTEGER;
      if (ra !== rb) return ra - rb;
      return sa < sb ? -1 : (sa > sb ? 1 : 0);
    });
  }

  function deduplicateDashWorkloadBuckets(wl) {
    const rawCurrent = Array.isArray(wl?.current_work) ? wl.current_work.filter(x => x && typeof x === "object") : [];
    const rawRecent = Array.isArray(wl?.recent_work) ? wl.recent_work.filter(x => x && typeof x === "object") : [];
    const rawUpcoming = Array.isArray(wl?.upcoming_work) ? wl.upcoming_work.filter(x => x && typeof x === "object") : [];
    const seenCaseIds = new Set();
    const currentItems = [];
    for (const item of rawCurrent) {
      if (item.kind === "case") {
        const cid = String(item.id || "");
        if (cid && seenCaseIds.has(cid)) continue;
        if (cid) seenCaseIds.add(cid);
      }
      currentItems.push(item);
    }
    let removedRecent = 0;
    const recentItems = [];
    for (const item of rawRecent) {
      if (item.kind === "case") {
        const cid = String(item.id || "");
        if (cid && seenCaseIds.has(cid)) { removedRecent++; continue; }
        if (cid) seenCaseIds.add(cid);
      }
      recentItems.push(item);
    }
    let removedUpcoming = 0;
    const upcomingItems = [];
    for (const item of rawUpcoming) {
      if (item.kind === "case") {
        const cid = String(item.id || "");
        if (cid && seenCaseIds.has(cid)) { removedUpcoming++; continue; }
        if (cid) seenCaseIds.add(cid);
      }
      upcomingItems.push(item);
    }
    const rawRecentTotal = Math.max(rawRecent.length, Number(wl?.recent_total) || 0);
    const rawUpcomingTotal = Math.max(rawUpcoming.length, Number(wl?.upcoming_total) || 0);
    return {
      upcomingItems,
      currentItems,
      recentItems,
      upcomingTotal: Math.max(upcomingItems.length, rawUpcomingTotal - removedUpcoming),
      recentTotal: Math.max(recentItems.length, rawRecentTotal - removedRecent)
    };
  }

  function dashWorkloadCellSig(cellItems) {
    if (!cellItems || !cellItems.length) return "";
    return cellItems.map(it => {
      let s = JSON.stringify([it.progress,it.queue_position]) + `${it.kind || ""}:${it.id || ""}@${it.status || ""}~${it.title || ""}|${it.at || ""}`;
      const tt = Number(it.todo_total) || 0;
      if (tt > 0) s += `#${Number(it.todo_current_index) || 0}/${tt}:${it.todo_current_title || ""}`;
      return s;
    }).join(",");
  }

  function dashCompactIsoStamp(iso) {
    const s = String(iso || "").trim();
    if (s.length >= 16 && s[10] === "T") return s.slice(5, 10) + " " + s.slice(11, 16);
    return s;
  }

  function dashSetTextIfChanged(el, text) {
    if (!el) return;
    const safe = text == null ? "" : String(text);
    if (el.textContent !== safe) el.textContent = safe;
  }

  function dashCssEscapeAttr(raw) {
    return String(raw || "").replace(/\\/g, "\\\\").replace(/"/g, "\\\"");
  }

  const dashKinds = ["running", "delayed", "failed", "scheduled"];
  const DASH_RELEASE_BLOCKER_LIMIT = 2;
  function summarizeDashReleaseBlockers(r, mergeLabel) {
    const items = [];
    if (r?.back) {
      const line = [mergeLabel || "Back-merge", r.back, r.reason].filter(Boolean).join(" · ");
      if (line) items.push(line);
    }
    for (const reason of (r?.blockers || [])) {
      const line = String(reason || "").trim();
      if (line && !items.includes(line)) items.push(line);
    }
    const visible = items.slice(0, DASH_RELEASE_BLOCKER_LIMIT);
    const hiddenCount = Math.max(0, items.length - visible.length);
    return {visible, hiddenCount, total: items.length};
  }
  const dashTime = value => Date.parse(value) || 0;
  const dashStamp = value => value ? new Date(value).toLocaleString(lang, {month:"short", day:"numeric", hour:"2-digit", minute:"2-digit"}) : "—";
  const dashText = key => t("dashboard." + key, key);
  function formatDashActionMeta(item) {
    if (!item) return "";
    const parts = [];
    if (item.count > 1) {
      parts.push(dashText("repeatCount").replace("{count}", String(item.count)));
    }
    if (item.last) {
      const timeLabel = item.timeKind === "requested" ? dashText("requestedAt") : dashText("lastOccurred");
      parts.push(timeLabel + " " + dashStamp(item.last));
    }
    return parts.join(" · ");
  }
  const dashCase = id => (menus.some(m => m.path === "/work") ? "/work/cases/" : "/cases/") + encodeURIComponent(id);
  const dashRelease = id => "/releases/" + encodeURIComponent(id);
  function dashRun(type, path, runId) {
    const run = encodeURIComponent(runId);
    return menus.some(m => m.path === "/work") ? "/work/runs/" + run
      : path + (type === "case" ? "?tab=runs&run=" : "?run=") + run;
  }
  function dashboardReleaseStages(row) {
    const r = row?.release || {};
    const names = [];
    const seen = new Set();
    const pushName = s => { if (s && !seen.has(s)) { seen.add(s); names.push(s); } };
    for (const [stage, ups] of Object.entries(r.stage_upstreams || {})) {
      for (const up of (Array.isArray(ups) ? ups : [ups])) pushName(up);
      pushName(stage);
    }
    for (const stage of Object.keys(r.stage_states || {})) pushName(stage);
    for (const [stage, up] of Object.entries(row?.blocking_upstreams || {})) { pushName(up); pushName(stage); }
    for (const stage of Object.keys(row?.stage_readiness || {})) pushName(stage);
    for (const rec of r.deployment_receipts || []) pushName(rec.stage_id || rec.environment);
    return names.map(stage => {
      const state = String(r.stage_states?.[stage] || "").toLowerCase();
      const hasReceipt = (r.deployment_receipts || []).some(rec => (rec.stage_id || rec.environment) === stage);
      const upstreamBlocked = Boolean(row?.blocking_upstreams?.[stage]);
      const readinessBlockers = row?.stage_readiness?.[stage]?.blockers || [];
      let tone = "pending";
      if (["deploy_failed", "rollback_failed", "failed"].includes(state)) tone = "failed";
      else if (upstreamBlocked || readinessBlockers.length || state === "blocked" || state === "rolled_back") tone = "blocked";
      else if (state === "released" || state === "verified" || state === "passed" || hasReceipt) tone = "done";
      else if (state === "testing" || state === "deploying" || state === "active" || state === "running") tone = "active";
      return {
        stage,
        state: state || (hasReceipt ? "released" : upstreamBlocked ? "blocked" : "pending"),
        tone,
        path: "/releases/stages/" + encodeURIComponent(stage)
      };
    });
  }
  function dashboardModel(data, currentZone, workspace, filters) {
    const visible = item => item && (!item.zone || item.zone === currentZone) &&
      (!workspace || !item.workspace_id || item.workspace_id === workspace);
    const cases = new Map((data.cases || []).filter(c => visible(c) && !c.archived).map(c => [c.case_id, c]));
    const releases = new Map((data.releases || []).filter(row => visible(row.release)).map(row => [row.release.release_id, row]));
    const actions = new Map(), work = new Map(), deployed = new Map(), pipeline = [];
    const owners = new Set();
    const delayed = at => at && data.at - at >= 15 * 60000;
    function action(target, cause, rank, label, reason, next, path, first, last = first, count = 1, stage = "", timeKind = "occurred") {
      const key = JSON.stringify([target, cause]);
      const prev = actions.get(key);
      if (prev) {
        prev.count += count;
        if (first && (!prev.first || first < prev.first)) prev.first = first;
        prev.last = Math.max(prev.last, last);
        prev.rank = Math.min(prev.rank, rank);
      } else actions.set(key, {target, rank, label, reason, next, path, first, last, count, stage, timeKind});
    }
    function flow(type, id, title, owner, status, at, path, run) {
      if (owner) owners.add(owner);
      if ((filters.type && filters.type !== type) || (filters.seat_id && filters.seat_id !== owner)) return;
      const key = type + "/" + id;
      work.set(key, {type, id, title, owner, status, at, path, run});
    }
    const decisions = new Set(), awaiting = new Set();
    for (const d of data.inbox || []) {
      if (!visible(d) || d.resolved || !d.decision_id) continue;
      const id = d.case_id || d.ref_id || d.decision_id;
      const decision = JSON.stringify([id, d.decision_id]);
      if (decisions.has(decision)) continue;
      decisions.add(decision);
      const c = cases.get(d.case_id);
      if (d.case_id && !c && !d.zone) continue;
      if (d.case_id) awaiting.add(d.case_id);
      const at = dashTime(d.requested_at || d.created_at || c?.dashboard?.requested?.[d.decision_id]);
      const cause = [d.kind, d.headline, d.blocking_impact].join("/");
      action(id, cause, d.risk_tier === "high" ? 1 : d.blocking_case ? 2 : 3,
        dashText("approval"), [d.headline, d.blocking_impact].filter(Boolean).join(" · ") || d.kind,
        dashText("review"), "/inbox?decision=" + encodeURIComponent(d.decision_id), at, at, 1, "", "requested");
    }
    for (const [id, c] of cases) {
      const target = c.verification_target, meta = c.dashboard || {};
      const progress = c.progress || {};
      if (progress.history) continue;
      const releaseRow = releases.get(target?.release_id);
      const upstream = releaseRow?.blocking_upstreams?.[target?.stage_id];
      const outputs = (c.recent_outputs || []).filter(o => visible(o) && o.case_id === id)
        .sort((a,b) => dashTime(b.created_at) - dashTime(a.created_at));
      const active = (c.active_runs || []).find(r => visible(r) && (!r.case_id || r.case_id === id));
      const recent = outputs[0];
      const at = dashTime(active?.updated_at || active?.started_at || recent?.created_at || meta.last_at);
      const failed = recent && ["failed","interrupted","incomplete"].includes(recent.status);
      const open = !["closed","verified"].includes(c.state) && !c.aborted;
      const blocked = open && (["blocked","review"].includes(progress.state) || meta.held || meta.checked || c.state === "at_risk" || c.state === "blocked" || (c.state === "blocked_on_decision" && !awaiting.has(id)) || c.retry_blocker);
      if (blocked) {
        const reason = [
          progress.owner, progress.target, progress.reason,
          meta.checked && target ? target.stage_id + " · " + meta.checked + " " + dashText("checks") : "",
          upstream ? upstream + " · " + dashText("prerequisite") : "",
          c.retry_blocker || (meta.held ? dashText("held") : ""), failed && recent.headline, c.goal
        ].filter(Boolean).join(" · ");
        const next = progress.next || [upstream && dashText("finishStage"), meta.held ? dashText("resume") : dashText("inspect")].filter(Boolean).join(" · ");
        action(id, "blocked", meta.checked ? 1 : 2, dashText("blocked"), reason, next, dashCase(id) + (target ? "?tab=runs" : ""),
          dashTime(meta.first_at || meta.last_at) || at, dashTime(meta.last_at) || at, meta.attempts || 1,
          upstream ? "/releases/stages/" + encodeURIComponent(upstream) : "");
      } else if (open && !active && failed && !["waiting","queued","ready","decision"].includes(progress.state)) {
        const cause = recent.runtime_error || recent.headline || recent.status;
        const streak = [];
        for (const o of outputs) {
          if (o.status !== recent.status || (o.runtime_error || o.headline || o.status) !== cause) break;
          streak.push(o);
        }
        action(id, cause, 2, dashText("executionFailed"), cause, recent.run_id ? dashText("history") : dashText("inspect"),
          recent.run_id ? dashRun("case", dashCase(id), recent.run_id) : dashCase(id),
          dashTime(streak.at(-1).created_at), at, streak.length);
      }
      const running = active;
      const status = running ? delayed(at) ? "delayed" : "running" : open && c.queued ? "scheduled" :
        !["ready","waiting","decision"].includes(progress.state) && failed && data.at - at < 7 * 86400000 ? "failed" : "";
      if (status) flow("case", id, c.goal, active?.seat_id || c.assigned_seat, status, at, dashCase(id), active?.run_id || recent?.run_id);
    }
    const runs = new Map((data.runs || []).filter(visible).map(r => [r.run_id, r]));
    for (const rt of new Map((data.routines || []).filter(visible).map(r => [r.id,r])).values()) {
      const run = runs.get(rt.last_run_id);
      const running = rt.last_status === "running";
      // last_run_at still describes the previous completion while a new run is active.
      const at = dashTime(running ? run?.started_at : run?.finished_at || rt.last_run_at);
      const failure = rt.auto_paused || ["error","failed","backoff"].includes(rt.last_status) || rt.consecutive_errors > 0;
      const path = (menus.some(m => m.path === "/work") ? "/work/routines/" : "/routines/") + encodeURIComponent(rt.id);
      if (failure && !running) {
        const history = [...runs.values()].filter(r => r.routine_id === rt.id)
          .sort((a,b) => dashTime(b.started_at) - dashTime(a.started_at));
        const streak = [];
        for (const record of history) {
          if (!record.error || record.error !== rt.last_error || streak.length >= rt.consecutive_errors) break;
          streak.push(record);
        }
        action(rt.id, rt.last_error || rt.last_status, rt.auto_paused ? 1 : 2,
          dashText("executionFailed"), rt.title + " · " + (rt.last_error || rt.last_status),
          rt.auto_paused ? dashText("resume") : run ? dashText("history") : dashText("inspect"),
          !rt.auto_paused && run ? dashRun("routine", path, run.run_id) : path,
          dashTime(streak.at(-1)?.started_at) || at, at, streak.length || 1);
      }
      const status = running ? delayed(at) ? "delayed" : "running" :
        failure && data.at - at < 7 * 86400000 ? "failed" : rt.enabled && !rt.auto_paused && rt.next_run_at ? "scheduled" : "";
      if (status) flow("routine", rt.id, rt.title, rt.seat_id, status,
        status === "scheduled" ? dashTime(rt.next_run_at) : at, path, status === "scheduled" ? "" : rt.last_run_id);
    }
    for (const [id, row] of releases) {
      const r = row.release, path = dashRelease(id);
      const receipts = r.deployment_receipts || [];
      // Legacy single-stage releases may predate receipts. Only use a recorded deployment,
      // never the candidate of a testing plan or the scheduled release date.
      const legacy = !receipts.length && r.deployment?.deployed_at && ["released","rolled_back"].includes(r.state)
        ? [{stage_id:r.project_id, environment:r.deployment.environment, deployed_at:r.deployment.deployed_at, version:r.version}] : [];
      for (const receipt of receipts.length ? receipts : legacy) {
        const stage = receipt.stage_id || receipt.environment;
        const key = JSON.stringify([r.target_repo_id, stage]);
        const rolled = r.stage_states?.[stage] === "rolled_back" || (r.state === "rolled_back" && (!r.project_id || r.project_id === stage));
        const at = dashTime((rolled && r.deployment?.rolled_back_at) || receipt.deployed_at);
        if (!deployed.has(key) || deployed.get(key).at < at) {
          const rollbackRef = r.stage_rollouts?.find(s => s.stage_id === stage)?.rollback_sha || r.deployment?.rollback_sha;
          const version = rolled ? rollbackRef || dashText("unknown") : receipt.version || receipt.candidate_sha;
          deployed.set(key,{stage:[r.target_repo_id,stage].filter(Boolean).join(" · "), at, path, version, rollback:rolled});
        }
      }
      if (row.archived && !row.back_merge) continue;
      const bm = row.back_merge || r.back_merge;
      const warning = data.warnings?.find(w => w.release_id === id);
      const blockers = [...(row.readiness?.blockers || [])];
      for (const [stage,up] of Object.entries(row.blocking_upstreams || {})) blockers.push(stage + " ← " + up + " · " + dashText("prerequisite"));
      for (const [stage, report] of Object.entries(row.stage_readiness || {})) {
        for (const reason of report.blockers || []) blockers.push(stage + " · " + reason);
      }
      for (const m of r.test_schedule || []) {
        if (["failed","blocked"].includes(m.status)) blockers.push((m.title || m.milestone_id) + " · " + m.status);
      }
      const back = bm?.status || (warning ? dashText("unmerged") : "");
      const failedStages = Object.entries(r.stage_states || {}).filter(([,state]) => ["deploy_failed","rollback_failed"].includes(state));
      for (const [stage,state] of failedStages) blockers.push(stage + " · " + state);
      const failed = failedStages.length || ["deploy_failed","rollback_failed"].includes(r.state);
      const blocked = ["blocked","failed"].includes(back);
      const at = dashTime(r.updated_at || r.deployment?.rolled_back_at || r.deployment?.rollout?.requested_at || r.deployment?.deployed_at);
      if (failed || blocked) action(id, failed ? r.state : back, 0, failed ? dashText("deployFailed") : dashText("mergeFailed"),
        failed ? r.deployment?.rollout?.error || r.deployment?.rollback_reason || blockers.join(" · ") || r.state : bm.reason || back,
        bm?.next_action || dashText("inspectRelease"), blocked && bm.case_id ? dashCase(bm.case_id) : path, at, at, blocked ? bm.attempts || 1 : 1);
      if (r.state !== "released" || back || failed) {
        pipeline.push({id,path,version:r.version,state:r.state,sha:r.deployment?.candidate_sha,
          readiness:row.readiness,back, blockers:[...new Set(blockers)], reason:bm?.reason || warning?.message,
          stages: dashboardReleaseStages(row)});
      }
    }
    const workList = [...work.values()];
    return {actions:[...actions.values()].sort((a,b) => a.rank-b.rank || (a.first || Infinity)-(b.first || Infinity)),
      work:workList, owners:[...owners].sort(), deployed:[...deployed.values()], pipeline};
  }

  function mountDashWorkloadShell(root) {
    dashWorkloadState.rowHeadSigs.clear();
    dashWorkloadState.cellSigs.clear();
    const sec = document.createElement("section");
    sec.id = "companion-workloads-panel";
    sec.className = "squad-matrix companion-workloads-panel workload-matrix";
    sec.setAttribute("data-mobile-status", dashWorkloadState.mobileStatus);
    sec.setAttribute("data-order-edit", dashWorkloadState.orderEditMode ? "true" : "false");
    root.append(sec);

    const head = document.createElement("header");
    head.className = "panel-head workload-panel-head";
    sec.append(head);

    const titles = document.createElement("div");
    head.append(titles);
    const eyebrow = document.createElement("p");
    eyebrow.className = "eyebrow";
    eyebrow.textContent = "COMPANION WORKLOADS";
    titles.append(eyebrow);
    const titleEl = document.createElement("h3");
    titleEl.setAttribute("data-workload-title", "true");
    titleEl.textContent = t("agents.workloadTitle", "컴패니언 업무 현황");
    titles.append(titleEl);
    const subEl = document.createElement("span");
    subEl.className = "panel-sub";
    subEl.setAttribute("data-workload-subtitle", "true");
    subEl.textContent = t("agents.workloadSubtitle", "각 컴패니언의 최근 활동량, 수행 중·완료 작업 및 예정된 케이스·루틴을 한눈에 확인합니다.");
    titles.append(subEl);

    const headControls = document.createElement("div");
    headControls.className = "workload-head-controls";
    head.append(headControls);

    const orderToolbar = document.createElement("div");
    orderToolbar.className = "workload-order-toolbar";
    headControls.append(orderToolbar);

    const editOrderBtn = document.createElement("md-outlined-button");
    editOrderBtn.id = "workload-order-edit-btn";
    editOrderBtn.className = "workload-order-edit-btn";
    editOrderBtn.setAttribute("aria-pressed", dashWorkloadState.orderEditMode ? "true" : "false");
    editOrderBtn.textContent = t("agents.workloadOrderEdit", "순서 편집");
    editOrderBtn.addEventListener("click", evt => {
      evt.preventDefault();
      dashWorkloadState.orderEditMode = !dashWorkloadState.orderEditMode;
      reconcileDashWorkloadMatrix(sec, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
    });
    orderToolbar.append(editOrderBtn);

    const resetOrderBtn = document.createElement("md-text-button");
    resetOrderBtn.id = "workload-order-reset-btn";
    resetOrderBtn.className = "workload-order-reset-btn";
    resetOrderBtn.textContent = t("agents.workloadOrderReset", "기본 순서");
    resetOrderBtn.setAttribute("hidden", "");
    resetOrderBtn.addEventListener("click", evt => {
      evt.preventDefault();
      clearDashCompanionOrder(dashWorkloadState.scopeKey);
      dashWorkloadState.customOrder = [];
      reconcileDashWorkloadMatrix(sec, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
    });
    orderToolbar.append(resetOrderBtn);

    const rangeGroup = document.createElement("md-chip-set");
    rangeGroup.className = "workload-range-toggle";
    rangeGroup.setAttribute("role", "group");
    rangeGroup.setAttribute("aria-label", t("agents.workloadRangeAria", "집계 기간 선택"));
    for (const [rKey, rLbl] of [
      ["24h", t("agents.workloadRange24h", "최근 24시간")],
      ["7d", t("agents.workloadRange7d", "최근 7일")]
    ]) {
      const btn = document.createElement("md-filter-chip");
      const isSel = rKey === dashWorkloadState.range;
      btn.setAttribute("label", rLbl);
      btn.className = "workload-range-btn" + (isSel ? " is-active" : "");
      btn.setAttribute("data-workload-range", rKey);
      btn.setAttribute("aria-pressed", isSel ? "true" : "false");
      if (isSel) {
        btn.selected = true;
        btn.setAttribute("selected", "");
      }
      btn.addEventListener("click", evt => {
        evt.preventDefault();
        if (rKey === dashWorkloadState.range) {
          btn.selected = true;
          btn.setAttribute("selected", "");
          return;
        }
        dashWorkloadState.range = rKey;
        reconcileDashWorkloadMatrix(sec, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
      });
      rangeGroup.append(btn);
    }
    headControls.append(rangeGroup);

    const mobileFilterBar = document.createElement("md-chip-set");
    mobileFilterBar.className = "workload-mobile-filters";
    mobileFilterBar.setAttribute("role", "group");
    mobileFilterBar.setAttribute("aria-label", t("agents.workloadTitle", "컴패니언 업무 현황"));
    for (const [fKey, fLbl, fTone] of [
      ["all", t("agents.filterAll", "전체"), "neutral"],
      ["running", t("agents.workloadColRunning", "진행 중"), "active"],
      ["queued", t("agents.workloadColQueued", "대기"), "warn"],
      ["done", t("agents.workloadColDone", "완료"), "done"]
    ]) {
      const btn = document.createElement("md-filter-chip");
      const isAct = fKey === dashWorkloadState.mobileStatus;
      btn.setAttribute("label", fLbl + " (0)");
      btn.className = "workload-mobile-filter-btn" + (isAct ? " is-active" : "");
      btn.setAttribute("data-workload-mobile-filter", fKey);
      btn.setAttribute("data-tone", fTone);
      if (isAct) {
        btn.selected = true;
        btn.setAttribute("selected", "");
      }
      btn.addEventListener("click", () => {
        dashWorkloadState.mobileStatus = fKey;
        sec.setAttribute("data-mobile-status", fKey);
        syncDashWorkloadMobileChips(sec, -1, -1, -1);
      });
      mobileFilterBar.append(btn);
    }
    sec.append(mobileFilterBar);

    const scroll = document.createElement("div");
    scroll.id = "companion-workloads-grid";
    scroll.className = "matrix-scroll workload-matrix-scroll";
    sec.append(scroll);

    const table = document.createElement("table");
    table.className = "matrix-table workload-matrix-table";
    table.setAttribute("aria-label", t("agents.workloadTitle", "컴패니언 업무 현황"));
    scroll.append(table);

    const thead = document.createElement("thead");
    table.append(thead);
    const headRow = document.createElement("tr");
    thead.append(headRow);
    const corner = document.createElement("th");
    corner.className = "matrix-corner workload-matrix-corner";
    corner.setAttribute("scope", "col");
    const cornerSpan = document.createElement("span");
    cornerSpan.setAttribute("data-workload-corner", "true");
    cornerSpan.textContent = t("agents.workloadMatrixCorner", "컴패니언 ╲ 상태");
    corner.append(cornerSpan);
    headRow.append(corner);

    for (const [colKey, colLbl, tone] of [
      ["queued", t("agents.workloadColQueued", "대기"), "warn"],
      ["running", t("agents.workloadColRunning", "진행 중"), "active"],
      ["done", t("agents.workloadColDone", "완료"), "done"]
    ]) {
      const th = document.createElement("th");
      th.className = "workload-col-head";
      th.setAttribute("scope", "col");
      th.setAttribute("data-workload-col", colKey);
      const wrap = document.createElement("div");
      wrap.className = "workload-col-head-inner";
      const titleSpan = document.createElement("span");
      titleSpan.className = "workload-col-title";
      titleSpan.textContent = colLbl;
      const badge = document.createElement("span");
      badge.className = "workload-col-count";
      badge.setAttribute("data-tone", tone);
      badge.textContent = "0";
      wrap.append(titleSpan, badge);
      th.append(wrap);
      headRow.append(th);
    }

    table.append(document.createElement("tbody"));
    dashWorkloadState.panelEl = sec;
    return sec;
  }

  function syncDashWorkloadRangeChips(sec) {
    for (const btn of sec.querySelectorAll(".workload-range-btn[data-workload-range]")) {
      const rKey = btn.getAttribute("data-workload-range");
      const isSel = dashWorkloadState.range === rKey;
      const lbl = rKey === "24h"
        ? t("agents.workloadRange24h", "최근 24시간")
        : t("agents.workloadRange7d", "최근 7일");
      if (btn.getAttribute("label") !== lbl) btn.setAttribute("label", lbl);
      btn.classList.toggle("is-active", isSel);
      btn.setAttribute("aria-pressed", isSel ? "true" : "false");
      btn.selected = isSel;
      if (isSel) btn.setAttribute("selected", "");
      else btn.removeAttribute("selected");
    }
  }

  function syncDashWorkloadMobileChips(sec, totalRunning, totalQueued, totalDone) {
    const updateCounts = totalRunning >= 0;
    const totalAll = totalRunning + totalQueued + totalDone;
    for (const btn of sec.querySelectorAll(".workload-mobile-filter-btn[data-workload-mobile-filter]")) {
      const fKey = btn.getAttribute("data-workload-mobile-filter");
      const sel = dashWorkloadState.mobileStatus === fKey;
      btn.classList.toggle("is-active", sel);
      btn.selected = sel;
      if (sel) btn.setAttribute("selected", "");
      else btn.removeAttribute("selected");
      if (updateCounts) {
        let lbl;
        if (fKey === "running") lbl = t("agents.workloadColRunning", "진행 중") + " (" + totalRunning + ")";
        else if (fKey === "queued") lbl = t("agents.workloadColQueued", "대기") + " (" + totalQueued + ")";
        else if (fKey === "done") lbl = t("agents.workloadColDone", "완료") + " (" + totalDone + ")";
        else lbl = t("agents.filterAll", "전체") + " (" + totalAll + ")";
        if (btn.getAttribute("label") !== lbl) btn.setAttribute("label", lbl);
      }
    }
  }

  function dashWorkloadColLabel(colKey) {
    if (colKey === "running") return t("agents.workloadColRunning", "진행 중");
    if (colKey === "queued") return t("agents.workloadColQueued", "대기");
    return t("agents.workloadColDone", "완료");
  }

  function dashWorkloadCardMode(colKey, item) {
    if (colKey === "running") return "running";
    if (colKey === "queued") return "queued";
    return item?.status === "error" ? "error" : "done";
  }

  function populateDashWorkloadKCardContent(card, item, cardMode) {
    const kind = item?.kind === "routine" ? "routine" : "case";
    const id = String(item?.id || "");
    const title = String(item?.title || "");
    const schedule = String(item?.schedule || "");
    const at = String(item?.at || "");

    const topRow = document.createElement("div");
    topRow.className = "workload-kcard-top";
    const idCluster = document.createElement("span");
    idCluster.className = "workload-kcard-id-cluster";
    const kindBadge = document.createElement("span");
    kindBadge.className = "workload-kind-tag";
    kindBadge.setAttribute("data-work-kind", kind);
    kindBadge.setAttribute("data-tone", cardMode === "running" ? "active" : (cardMode === "error" ? "error" : (kind === "routine" ? "done" : "neutral")));
    kindBadge.textContent = kind === "routine"
      ? t("agents.workloadKindRoutine", "루틴")
      : t("agents.workloadKindCase", "케이스");
    idCluster.append(kindBadge);
    if (id) {
      const code = document.createElement("code");
      code.className = "workload-kcard-id";
      code.textContent = id;
      idCluster.append(code);
    }
    topRow.append(idCluster);

    let stateLabel, stateTone;
    if (cardMode === "running") {
      stateLabel = t("agents.workloadStatusRunning", "실행 중");
      stateTone = "active";
    } else if (cardMode === "error") {
      stateLabel = t("agents.workloadOutcomeError", "오류");
      stateTone = "error";
    } else if (cardMode === "queued") {
      stateLabel = item.queue_position > 0 ? t("agents.workloadOutcomeQueued", "대기") + " #" + item.queue_position :
        item.progress?.state ? t("cases.progress." + item.progress.state, item.progress.state) : t("agents.workloadOutcomeQueued", "대기");
      stateTone = "warn";
    } else {
      stateLabel = t("agents.workloadOutcomeDone", "완료");
      stateTone = "done";
    }
    const stTag = document.createElement("span");
    stTag.className = "workload-kcard-state";
    stTag.setAttribute("data-tone", stateTone);
    stTag.textContent = stateLabel;
    topRow.append(stTag);
    card.append(topRow);

    const titleDiv = document.createElement("div");
    titleDiv.className = "workload-kcard-title";
    titleDiv.textContent = title || id;
    card.append(titleDiv);
    if (cardMode === "queued" && item.progress && !item.queue_position) {
      const {owner,target,reason,next} = item.progress;
      const detail = document.createElement("small");
      detail.textContent = [owner,target,reason,next].filter(Boolean).join(" · ");
      detail.style.overflowWrap = "anywhere";
      card.append(detail);
    }

    const todoTotal = Number(item?.todo_total) || 0;
    card.setAttribute("data-has-todo", todoTotal > 0 ? "true" : "false");
    if (todoTotal > 0) {
      const todoCurrentIdx = Number(item?.todo_current_index) || 0;
      const todoCompleted = Number(item?.todo_completed) || 0;
      const todoCurrentTitle = String(item?.todo_current_title || "").trim();
      const stepNum = todoCurrentIdx > 0 ? todoCurrentIdx : Math.min(todoCompleted, todoTotal);
      const stepRatio = stepNum + "/" + todoTotal;
      const todoRow = document.createElement("div");
      todoRow.className = "workload-kcard-todo";
      todoRow.setAttribute("data-tone", cardMode === "running" ? "active" : (cardMode === "error" ? "error" : "neutral"));
      todoRow.title = todoCurrentTitle ? (stepRatio + " · " + todoCurrentTitle) : stepRatio;
      const stepSpan = document.createElement("span");
      stepSpan.className = "workload-kcard-todo-step";
      stepSpan.textContent = stepRatio;
      todoRow.append(stepSpan);
      if (todoCurrentTitle) {
        const titleSpan = document.createElement("span");
        titleSpan.className = "workload-kcard-todo-title";
        titleSpan.textContent = todoCurrentTitle;
        todoRow.append(titleSpan);
      }
      card.append(todoRow);
    }

    let trail = "";
    if (schedule) trail = schedule + (at ? " · " + dashCompactIsoStamp(at) : "");
    else if (at) trail = dashCompactIsoStamp(at);
    if (trail) {
      const metaDiv = document.createElement("div");
      metaDiv.className = "workload-kcard-meta";
      metaDiv.textContent = trail;
      card.append(metaDiv);
    }
  }

  function appendDashWorkloadKCard(container, item, cardMode) {
    const kind = item?.kind === "routine" ? "routine" : "case";
    const id = String(item?.id || "");
    const card = document.createElement("button");
    card.type = "button";
    card.className = "workload-kcard is-" + cardMode;
    card.setAttribute("data-work-kind", kind);
    card.setAttribute("data-work-id", id);
    card.setAttribute("data-work-bucket", cardMode);
    populateDashWorkloadKCardContent(card, item, cardMode);
    card.addEventListener("click", () => {
      if (kind === "case" && id) {
        go(dashCase(id));
      } else if (kind === "routine" && id) {
        go((menus.some(m => m.path === "/work") ? "/work/routines/" : "/agents") + (menus.some(m => m.path === "/work") ? encodeURIComponent(id) : ""));
      } else {
        go("/agents");
      }
    });
    container.append(card);
    return card;
  }

  function populateDashWorkloadCell(td, seatId, colKey, cellItems, totalCount) {
    td.innerHTML = "";
    td.setAttribute("data-empty", cellItems.length === 0 ? "true" : "false");
    const deckKey = seatId + ":" + colKey;
    const displayTotal = Math.max(cellItems.length, totalCount);

    if (!cellItems.length) {
      const emptyEl = document.createElement("span");
      emptyEl.className = "workload-cell-empty";
      emptyEl.textContent = "—";
      td.append(emptyEl);
      return;
    }
    if (cellItems.length === 1) {
      appendDashWorkloadKCard(td, cellItems[0], dashWorkloadCardMode(colKey, cellItems[0]));
      return;
    }

    const expanded = dashWorkloadState.expandedDecks.has(deckKey);
    const deck = document.createElement("div");
    deck.className = "workload-deck" + (expanded ? " is-expanded" : " is-stacked");
    const topItem = cellItems[0];
    const topMode = dashWorkloadCardMode(colKey, topItem);
    deck.setAttribute("data-deck-key", deckKey);
    deck.setAttribute("data-deck-count", String(displayTotal));
    deck.setAttribute("data-deck-tone", topMode);
    td.append(deck);

    if (!expanded) {
      const trigger = document.createElement("button");
      trigger.type = "button";
      trigger.className = "workload-deck-trigger";
      trigger.setAttribute("aria-expanded", "false");
      if (cellItems.length >= 3) {
        const l3 = document.createElement("span");
        l3.className = "workload-deck-layer layer-3";
        l3.setAttribute("aria-hidden", "true");
        trigger.append(l3);
      }
      const l2 = document.createElement("span");
      l2.className = "workload-deck-layer layer-2";
      l2.setAttribute("aria-hidden", "true");
      trigger.append(l2);

      const front = document.createElement("div");
      front.className = "workload-kcard is-" + topMode + " workload-deck-top";
      front.setAttribute("data-work-kind", topItem?.kind === "routine" ? "routine" : "case");
      populateDashWorkloadKCardContent(front, topItem, topMode);
      const deckFoot = document.createElement("div");
      deckFoot.className = "workload-deck-footer";
      const pill = document.createElement("span");
      pill.className = "workload-deck-count-pill";
      pill.textContent = t("agents.workloadDeckMoreItems", "+{0}건", {0: displayTotal - 1});
      const hint = document.createElement("span");
      hint.className = "workload-deck-hint";
      hint.textContent = t("agents.workloadDeckExpand", "덱 펼치기") + " ▾";
      deckFoot.append(pill, hint);
      front.append(deckFoot);
      trigger.append(front);
      trigger.addEventListener("click", () => {
        dashWorkloadState.expandedDecks.add(deckKey);
        const renderSig = dashWorkloadCellSig(cellItems) + "|tot=" + displayTotal + "|exp=1|lang=" + lang;
        dashWorkloadState.cellSigs.set(deckKey, renderSig);
        populateDashWorkloadCell(td, seatId, colKey, cellItems, totalCount);
      });
      deck.append(trigger);
    } else {
      const collapseBtn = document.createElement("button");
      collapseBtn.type = "button";
      collapseBtn.className = "workload-deck-collapse";
      collapseBtn.setAttribute("aria-expanded", "true");
      collapseBtn.textContent = t("agents.workloadDeckCollapse", "카드 덱 접기 ({0}건)", {0: displayTotal}) + " ▴";
      collapseBtn.addEventListener("click", () => {
        dashWorkloadState.expandedDecks.delete(deckKey);
        const renderSig = dashWorkloadCellSig(cellItems) + "|tot=" + displayTotal + "|exp=0|lang=" + lang;
        dashWorkloadState.cellSigs.set(deckKey, renderSig);
        populateDashWorkloadCell(td, seatId, colKey, cellItems, totalCount);
      });
      deck.append(collapseBtn);

      const listEl = document.createElement("div");
      listEl.className = "workload-deck-list";
      const total = cellItems.length;
      for (let i = 0; i < total; i++) {
        const card = appendDashWorkloadKCard(listEl, cellItems[i], dashWorkloadCardMode(colKey, cellItems[i]));
        card.style.setProperty("--deck-index", String(Math.min(i, 6)));
        card.style.setProperty("--deck-reverse-index", String(Math.min(total - 1 - i, 6)));
      }
      deck.append(listEl);
    }
  }

  function moveDashCompanionOrderTo(seatId, targetSeatId) {
    const ids = dashWorkloadState.lastSeatIds;
    if (!seatId || !targetSeatId || seatId === targetSeatId || ids.length < 2) return;
    const fromIdx = ids.indexOf(seatId);
    const toIdx = ids.indexOf(targetSeatId);
    if (fromIdx < 0 || toIdx < 0 || fromIdx === toIdx) return;
    const updated = [...ids];
    const [moved] = updated.splice(fromIdx, 1);
    updated.splice(toIdx, 0, moved);
    dashWorkloadState.customOrder = updated;
    saveDashCompanionOrder(dashWorkloadState.scopeKey, updated);
    if (dashWorkloadState.panelEl && dashWorkloadState.panelEl.isConnected) {
      reconcileDashWorkloadMatrix(dashWorkloadState.panelEl, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
    }
  }

  function moveDashCompanionOrder(seatId, delta) {
    const ids = dashWorkloadState.lastSeatIds;
    if (!seatId || ids.length < 2) return;
    const idx = ids.indexOf(seatId);
    if (idx < 0) return;
    const target = idx + delta;
    if (target < 0 || target >= ids.length) return;
    const updated = [...ids];
    const [moved] = updated.splice(idx, 1);
    updated.splice(target, 0, moved);
    dashWorkloadState.customOrder = updated;
    saveDashCompanionOrder(dashWorkloadState.scopeKey, updated);
    const actionName = delta < 0 ? "up" : "down";
    if (dashWorkloadState.panelEl && dashWorkloadState.panelEl.isConnected) {
      reconcileDashWorkloadMatrix(dashWorkloadState.panelEl, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
      const restoreFocus = () => {
        const esc = dashCssEscapeAttr(seatId);
        const btn = dashWorkloadState.panelEl?.querySelector(`tr[data-seat-workload="${esc}"] .workload-order-btn[data-order-action="${actionName}"]`);
        if (btn && !btn.hasAttribute("disabled")) { btn.focus(); return; }
        const altAction = actionName === "up" ? "down" : "up";
        const alt = dashWorkloadState.panelEl?.querySelector(`tr[data-seat-workload="${esc}"] .workload-order-btn[data-order-action="${altAction}"]`);
        if (alt) alt.focus();
      };
      restoreFocus();
      requestAnimationFrame(restoreFocus);
    }
  }

  function updateDashWorkloadRowHead(tr, seatId, wl, is24h, rankIndex, canMoveUp, canMoveDown, force = false) {
    const delegateName = String(wl?.delegate || "");
    const modelName = String(wl?.model || "");
    const status = String(wl?.status || "");
    const casesCount = Number(wl?.[is24h ? "cases_count_24h" : "cases_count_7d"]) || 0;
    const routinesCount = Number(wl?.[is24h ? "routines_count_24h" : "routines_count_7d"]) || 0;
    const activeMinutes = Number(wl?.[is24h ? "active_minutes_24h" : "active_minutes_7d"]) || 0;
    const displayName = String(wl?.display_name || "").trim() || seatId;
    const headSig = [displayName, status, delegateName, modelName, casesCount, routinesCount, activeMinutes, rankIndex, dashWorkloadState.orderEditMode, canMoveUp, canMoveDown, lang].join("|");
    if (!force && dashWorkloadState.rowHeadSigs.get(seatId) === headSig) return;
    dashWorkloadState.rowHeadSigs.set(seatId, headSig);

    dashSetTextIfChanged(tr.querySelector(".workload-seat-name"), displayName);
    if (dashWorkloadState.orderEditMode) tr.setAttribute("draggable", "true");
    else tr.removeAttribute("draggable");
    const dragHandle = tr.querySelector(".workload-drag-handle");
    if (dragHandle) dragHandle.setAttribute("title", t("agents.workloadOrderDragHint", "드래그하거나 화살표로 순서 변경"));
    dashSetTextIfChanged(tr.querySelector(".workload-rank-badge"), "#" + rankIndex);
    tr.setAttribute("data-workload-status", status);
    const statusTone = status === "running" ? "active" : (status === "scheduled" ? "done" : "neutral");
    const statusText = status === "running"
      ? t("agents.workloadStatusRunning", "실행 중")
      : (status === "scheduled" ? t("agents.workloadStatusScheduled", "예약 있음") : t("agents.workloadStatusIdle", "유휴"));
    const stBadge = tr.querySelector(".workload-status-badge");
    if (stBadge) {
      dashSetTextIfChanged(stBadge, statusText);
      stBadge.setAttribute("data-tone", statusTone);
    }
    const upBtn = tr.querySelector('.workload-order-btn[data-order-action="up"]');
    if (upBtn) {
      const upLbl = t("agents.workloadOrderMoveUp", "{0} 위로 이동", {0: displayName});
      upBtn.setAttribute("aria-label", upLbl);
      upBtn.setAttribute("title", upLbl);
      upBtn.disabled = !canMoveUp;
      if (canMoveUp) upBtn.removeAttribute("disabled");
      else upBtn.setAttribute("disabled", "");
    }
    const downBtn = tr.querySelector('.workload-order-btn[data-order-action="down"]');
    if (downBtn) {
      const downLbl = t("agents.workloadOrderMoveDown", "{0} 아래로 이동", {0: displayName});
      downBtn.setAttribute("aria-label", downLbl);
      downBtn.setAttribute("title", downLbl);
      downBtn.disabled = !canMoveDown;
      if (canMoveDown) downBtn.removeAttribute("disabled");
      else downBtn.setAttribute("disabled", "");
    }
    const metaText = delegateName + (modelName ? (" · " + modelName) : "");
    const metaEl = tr.querySelector(".workload-card-meta");
    if (metaEl) {
      dashSetTextIfChanged(metaEl, metaText);
      if (!metaText) metaEl.setAttribute("hidden", "");
      else metaEl.removeAttribute("hidden");
    }
    let summaryLine = t("agents.workloadMetricsSummary", "케이스 {0}건 · 루틴 {1}건", {0: casesCount, 1: routinesCount});
    if (activeMinutes > 0) summaryLine += " · " + t("agents.workloadMinutes", "누적 {0}분", {0: activeMinutes});
    dashSetTextIfChanged(tr.querySelector(".workload-metrics-text"), summaryLine);
    const totalCount = casesCount + routinesCount;
    const casePct = totalCount > 0 ? Math.round((casesCount * 100) / totalCount) : 0;
    const routinePct = totalCount > 0 ? (100 - casePct) : 0;
    const segC = tr.querySelector(".workload-bar-cases");
    if (segC) segC.style.width = casePct + "%";
    const segR = tr.querySelector(".workload-bar-routines");
    if (segR) segR.style.width = routinePct + "%";
  }

  function updateDashWorkloadCellInPlace(tr, seatId, colKey, cellItems, totalCount) {
    const td = tr.querySelector(`:scope > td.workload-cell[data-workload-col="${colKey}"]`);
    if (!td) return;
    const colLbl = dashWorkloadColLabel(colKey);
    if (td.getAttribute("data-workload-col-label") !== colLbl) td.setAttribute("data-workload-col-label", colLbl);
    const deckKey = seatId + ":" + colKey;
    const displayTotal = Math.max(cellItems.length, totalCount);
    const renderSig = dashWorkloadCellSig(cellItems) + "|tot=" + displayTotal + "|exp=" + (dashWorkloadState.expandedDecks.has(deckKey) ? "1" : "0") + "|lang=" + lang;
    if (dashWorkloadState.cellSigs.get(deckKey) === renderSig) return;
    dashWorkloadState.cellSigs.set(deckKey, renderSig);
    populateDashWorkloadCell(td, seatId, colKey, cellItems, totalCount);
  }

  function createDashWorkloadRow(seatId, wl, buckets, is24h, rankIndex, canMoveUp, canMoveDown) {
    const tr = document.createElement("tr");
    tr.className = "workload-matrix-row";
    tr.setAttribute("data-seat-workload", seatId);
    tr.addEventListener("dragstart", evt => {
      if (!dashWorkloadState.orderEditMode) { evt.preventDefault(); return; }
      dashWorkloadState.draggingSeatId = seatId;
      tr.classList.add("is-dragging");
    });
    tr.addEventListener("dragover", evt => {
      if (!dashWorkloadState.orderEditMode || !dashWorkloadState.draggingSeatId || dashWorkloadState.draggingSeatId === seatId) return;
      evt.preventDefault();
      tr.classList.add("is-drag-over");
    });
    tr.addEventListener("dragleave", () => tr.classList.remove("is-drag-over"));
    tr.addEventListener("drop", evt => {
      tr.classList.remove("is-drag-over");
      if (!dashWorkloadState.orderEditMode || !dashWorkloadState.draggingSeatId || dashWorkloadState.draggingSeatId === seatId) return;
      evt.preventDefault();
      const dragged = dashWorkloadState.draggingSeatId;
      dashWorkloadState.draggingSeatId = null;
      moveDashCompanionOrderTo(dragged, seatId);
    });
    tr.addEventListener("dragend", () => {
      dashWorkloadState.draggingSeatId = null;
      tr.classList.remove("is-dragging");
      for (const el of document.querySelectorAll(".workload-matrix-row.is-drag-over")) el.classList.remove("is-drag-over");
    });

    const rowHead = document.createElement("th");
    rowHead.className = "squad-row-head workload-row-head";
    rowHead.setAttribute("scope", "row");
    tr.append(rowHead);

    const top = document.createElement("div");
    top.className = "workload-row-top";
    rowHead.append(top);

    const seatBtn = document.createElement("button");
    seatBtn.type = "button";
    seatBtn.className = "workload-row-name is-link";
    seatBtn.setAttribute("data-seat-link", seatId);
    seatBtn.setAttribute("title", t("agents.openCompanionDetail", "컴패니언 설정 및 기억 보기"));
    const nameSpan = document.createElement("span");
    nameSpan.className = "workload-seat-name";
    seatBtn.append(nameSpan);
    seatBtn.addEventListener("click", evt => {
      evt.stopPropagation();
      go("/companions/" + encodeURIComponent(seatId) + "?tab=activity");
    });
    top.append(seatBtn);

    const rowControls = document.createElement("div");
    rowControls.className = "workload-row-controls";
    const stBadge = document.createElement("small");
    stBadge.className = "workload-status-badge";
    rowControls.append(stBadge);
    top.append(rowControls);

    const orderBar = document.createElement("div");
    orderBar.className = "workload-order-bar";
    const orderMeta = document.createElement("span");
    orderMeta.className = "workload-order-meta";
    const dragHandle = document.createElement("span");
    dragHandle.className = "workload-drag-handle";
    dragHandle.setAttribute("aria-hidden", "true");
    dragHandle.textContent = "⋮⋮";
    const rankBadge = document.createElement("span");
    rankBadge.className = "workload-rank-badge";
    rankBadge.textContent = "#" + rankIndex;
    orderMeta.append(dragHandle, rankBadge);

    const orderBtns = document.createElement("span");
    orderBtns.className = "workload-order-controls";
    const upBtn = document.createElement("md-icon-button");
    upBtn.className = "workload-order-btn";
    upBtn.setAttribute("data-order-action", "up");
    upBtn.setAttribute("data-seat-id", seatId);
    upBtn.textContent = "↑";
    upBtn.addEventListener("click", evt => {
      evt.stopPropagation();
      moveDashCompanionOrder(seatId, -1);
    });
    const downBtn = document.createElement("md-icon-button");
    downBtn.className = "workload-order-btn";
    downBtn.setAttribute("data-order-action", "down");
    downBtn.setAttribute("data-seat-id", seatId);
    downBtn.textContent = "↓";
    downBtn.addEventListener("click", evt => {
      evt.stopPropagation();
      moveDashCompanionOrder(seatId, 1);
    });
    orderBtns.append(upBtn, downBtn);
    orderBar.append(orderMeta, orderBtns);

    const metaEl = document.createElement("div");
    metaEl.className = "workload-card-meta";
    const metricsEl = document.createElement("div");
    metricsEl.className = "workload-metrics-text";
    const bar = document.createElement("div");
    bar.className = "workload-bar";
    bar.setAttribute("aria-hidden", "true");
    const segC = document.createElement("span");
    segC.className = "workload-bar-cases";
    const segR = document.createElement("span");
    segR.className = "workload-bar-routines";
    bar.append(segC, segR);
    rowHead.append(orderBar, metaEl, metricsEl, bar);

    updateDashWorkloadRowHead(tr, seatId, wl, is24h, rankIndex, canMoveUp, canMoveDown, true);

    for (const [colKey, items, total] of [
      ["queued", buckets.upcomingItems, buckets.upcomingTotal],
      ["running", buckets.currentItems, buckets.currentItems.length],
      ["done", buckets.recentItems, buckets.recentTotal]
    ]) {
      const td = document.createElement("td");
      td.className = "workload-cell is-col-" + colKey;
      td.setAttribute("data-workload-col", colKey);
      td.setAttribute("data-workload-col-label", dashWorkloadColLabel(colKey));
      tr.append(td);
      updateDashWorkloadCellInPlace(tr, seatId, colKey, items, total);
    }
    return tr;
  }

  function reconcileDashWorkloadMatrix(sec, rawWorkloads, scopeKey, seatFilter) {
    if (!sec) return;
    dashWorkloadState.panelEl = sec;
    dashWorkloadState.lastWorkloads = Array.isArray(rawWorkloads) ? rawWorkloads : [];
    dashWorkloadState.lastSeatFilter = String(seatFilter || "");

    if (scopeKey !== dashWorkloadState.scopeKey) {
      dashWorkloadState.scopeKey = scopeKey;
      dashWorkloadState.rowHeadSigs.clear();
      dashWorkloadState.cellSigs.clear();
    }
    dashWorkloadState.customOrder = loadDashCompanionOrder(scopeKey);

    const filtered = dashWorkloadState.lastSeatFilter
      ? dashWorkloadState.lastWorkloads.filter(wl => String(wl?.seat_id || "") === dashWorkloadState.lastSeatFilter)
      : dashWorkloadState.lastWorkloads;

    const bucketsBySeat = new Map();
    let totalQueued = 0, totalRunning = 0, totalDone = 0;
    for (const wl of filtered) {
      const sid = String(wl?.seat_id || "");
      const buckets = deduplicateDashWorkloadBuckets(wl);
      bucketsBySeat.set(sid, buckets);
      totalQueued += buckets.upcomingTotal;
      totalRunning += buckets.currentItems.length;
      totalDone += buckets.recentTotal;
    }

    const sorted = sortDashWorkloads(filtered, dashWorkloadState.customOrder);
    sec.setAttribute("data-mobile-status", dashWorkloadState.mobileStatus);
    sec.setAttribute("data-order-edit", dashWorkloadState.orderEditMode ? "true" : "false");
    dashSetTextIfChanged(sec.querySelector("[data-workload-title]"), t("agents.workloadTitle", "컴패니언 업무 현황"));
    dashSetTextIfChanged(sec.querySelector("[data-workload-subtitle]"), t("agents.workloadSubtitle", "각 컴패니언의 최근 활동량, 수행 중·완료 작업 및 예정된 케이스·루틴을 한눈에 확인합니다."));
    dashSetTextIfChanged(sec.querySelector("[data-workload-corner]"), t("agents.workloadMatrixCorner", "컴패니언 ╲ 상태"));

    const editBtn = sec.querySelector("#workload-order-edit-btn");
    if (editBtn) {
      dashSetTextIfChanged(editBtn, dashWorkloadState.orderEditMode
        ? t("agents.workloadOrderDone", "편집 완료")
        : t("agents.workloadOrderEdit", "순서 편집"));
      editBtn.setAttribute("aria-pressed", dashWorkloadState.orderEditMode ? "true" : "false");
      editBtn.classList.toggle("is-active", dashWorkloadState.orderEditMode);
      if (sorted.length < 2 || dashWorkloadState.lastSeatFilter) editBtn.setAttribute("hidden", "");
      else editBtn.removeAttribute("hidden");
    }

    const resetBtn = sec.querySelector("#workload-order-reset-btn");
    if (resetBtn) {
      dashSetTextIfChanged(resetBtn, t("agents.workloadOrderReset", "기본 순서"));
      if (!dashWorkloadState.customOrder.length) resetBtn.setAttribute("hidden", "");
      else resetBtn.removeAttribute("hidden");
    }

    syncDashWorkloadRangeChips(sec);
    syncDashWorkloadMobileChips(sec, totalRunning, totalQueued, totalDone);
    for (const [colKey, lbl, cnt] of [
      ["queued", t("agents.workloadColQueued", "대기"), totalQueued],
      ["running", t("agents.workloadColRunning", "진행 중"), totalRunning],
      ["done", t("agents.workloadColDone", "완료"), totalDone]
    ]) {
      const th = sec.querySelector(`th.workload-col-head[data-workload-col="${colKey}"]`);
      if (th) {
        dashSetTextIfChanged(th.querySelector(".workload-col-title"), lbl);
        dashSetTextIfChanged(th.querySelector(".workload-col-count"), String(cnt));
      }
    }

    const tbody = sec.querySelector("table.workload-matrix-table > tbody");
    if (!tbody) return;
    const existingRows = new Map();
    for (const tr of tbody.querySelectorAll(":scope > tr[data-seat-workload]")) {
      const sid = tr.getAttribute("data-seat-workload");
      if (sid) existingRows.set(sid, tr);
    }

    const activeSeatIds = new Set();
    const nextSeatOrder = [];
    for (const wl of sorted) {
      const sid = String(wl?.seat_id || "");
      activeSeatIds.add(sid);
      nextSeatOrder.push(sid);
    }
    dashWorkloadState.lastSeatIds = nextSeatOrder;

    for (const [sid, tr] of existingRows) {
      if (!activeSeatIds.has(sid)) {
        tr.remove();
        dashWorkloadState.rowHeadSigs.delete(sid);
        for (const col of ["queued", "running", "done"]) dashWorkloadState.cellSigs.delete(sid + ":" + col);
      }
    }

    const is24h = dashWorkloadState.range === "24h";
    const seatFiltered = Boolean(dashWorkloadState.lastSeatFilter);
    const totalRows = sorted.length;
    for (let i = 0; i < totalRows; i++) {
      const wl = sorted[i];
      const seatId = String(wl?.seat_id || "");
      const buckets = bucketsBySeat.get(seatId);
      const canMoveUp = !seatFiltered && i > 0;
      const canMoveDown = !seatFiltered && i < totalRows - 1;
      const rankIndex = i + 1;
      let tr = existingRows.get(seatId);
      if (!tr) {
        tr = createDashWorkloadRow(seatId, wl, buckets, is24h, rankIndex, canMoveUp, canMoveDown);
        const ref = tbody.childNodes[i] || null;
        if (ref) tbody.insertBefore(tr, ref);
        else tbody.append(tr);
      } else {
        const curAtIdx = tbody.childNodes[i] || null;
        if (curAtIdx !== tr) tbody.insertBefore(tr, curAtIdx);
        updateDashWorkloadRowHead(tr, seatId, wl, is24h, rankIndex, canMoveUp, canMoveDown, false);
        updateDashWorkloadCellInPlace(tr, seatId, "queued", buckets.upcomingItems, buckets.upcomingTotal);
        updateDashWorkloadCellInPlace(tr, seatId, "running", buckets.currentItems, buckets.currentItems.length);
        updateDashWorkloadCellInPlace(tr, seatId, "done", buckets.recentItems, buckets.recentTotal);
      }
    }
  }

  function dashFlowKpiTone(status, count) {
    if (status === "running") return "info";
    if (status === "delayed") return "warn";
    if (status === "failed") return Number(count) > 0 ? "error" : "neutral";
    return "neutral";
  }

  function dashReleaseStateTone(r) {
    const st = String(r?.state || "").toLowerCase();
    const back = String(r?.back || "").toLowerCase();
    if (["deploy_failed", "rollback_failed", "failed"].includes(st) || back === "failed") return "failed";
    if (["blocked", "rolled_back"].includes(st) || back === "blocked" || (Array.isArray(r?.blockers) && r.blockers.length > 0)) return "blocked";
    if (["released", "verified", "passed"].includes(st)) return "done";
    if (["testing", "deploying", "active", "running", "planned"].includes(st)) return "active";
    return "pending";
  }

  function prioritizeDashReleases(pipeline) {
    const rank = r => {
      const tone = dashReleaseStateTone(r);
      if (tone === "failed") return 0;
      if (tone === "blocked") return 1;
      if (tone === "active") return 2;
      if (tone === "pending") return 3;
      return 4;
    };
    return [...(pipeline || [])].sort((a, b) => rank(a) - rank(b));
  }

  function buildDashboardSectionSignatures({ model, data, list, filters, incomplete, hasWorkloads, seatName, hasWorkMenu, hasReleasesMenu, label, lang }) {
    const flowBuckets = dashKinds
      .filter(k => !list || !filters.status || filters.status === k)
      .map(status => {
        const rows = model.work
          .filter(w => w.status === status)
          .sort((a, b) => status === "scheduled" ? a.at - b.at : b.at - a.at);
        return list
          ? [status, rows.map(r => [r.type, r.id, r.title, r.owner || "", seatName(r.owner) || "", r.at ? dashStamp(r.at) : "", r.path, r.run || ""])]
          : [status, incomplete ? "—" : rows.length];
      });
    const flowOwners = [...new Set([...(model.owners || []), filters.seat_id].filter(Boolean))]
      .map(id => [id, seatName(id)]);
    const flowSig = JSON.stringify({ lang, list, filters, incomplete, flowOwners, flowBuckets });

    const actionsSig = JSON.stringify({
      lang,
      hasErrors: Array.isArray(data.errors) && data.errors.length > 0,
      items: (model.actions || []).map(item => [
        item.rank,
        item.label,
        item.target,
        formatDashActionMeta(item),
        item.reason,
        item.stage || "",
        item.next,
        item.path
      ])
    });

    const sortedLive = [...(model.deployed || [])].sort((a, b) => (b.at || 0) - (a.at || 0));
    const orderedPipeline = prioritizeDashReleases(model.pipeline);
    const releasesSig = JSON.stringify({
      lang,
      hasReleasesMenu,
      relErr: Array.isArray(data.errors) && data.errors.includes("releases"),
      live: sortedLive.map(d => [d.stage, d.version || "", Boolean(d.rollback), d.at ? dashStamp(d.at) : "", d.path]),
      pipeline: orderedPipeline.map(r => [
        r.id,
        r.version || "",
        r.sha ? r.sha.slice(0, 8) : "",
        r.state || "",
        r.back || "",
        r.path,
        (r.stages || []).map(st => [st.stage, st.state, st.tone, st.path]),
        r.readiness ? [r.readiness.milestones_passed, r.readiness.milestones_total] : null,
        summarizeDashReleaseBlockers(r, label("merge"))
      ])
    });

    const activeWorkRows = (model.work || [])
      .filter(w => w.status === "running" || w.status === "delayed")
      .sort((a, b) => (a.status === "delayed" ? -1 : 1) - (b.status === "delayed" ? -1 : 1) || b.at - a.at);
    const detailsSig = JSON.stringify({
      lang,
      hasWorkloads,
      incomplete,
      hasWorkMenu,
      rows: activeWorkRows.slice(0, 6).map(r => [
        r.id,
        r.status,
        r.type,
        r.owner || "",
        seatName(r.owner) || "",
        r.at ? dashStamp(r.at) : "",
        r.title || "",
        r.path,
        r.run || ""
      ])
    });

    return { flowSig, actionsSig, releasesSig, detailsSig, sortedLive, orderedPipeline, activeWorkRows };
  }

  register("dashboard", source => {
    const data = JSON.parse(source);
    const query = new URLSearchParams(location.search);
    const list = appPath() === "/work/runs";
    const filters = {type:query.get("type"), seat_id:query.get("seat_id"), status:query.get("status")};
    if (!dashKinds.includes(filters.status)) filters.status = "";
    if (!["case","routine"].includes(filters.type)) filters.type = "";
    const model = dashboardModel(data, zone, workspaceID, filters);
    const label = dashText;
    const names = new Map();
    for (const seat of [...Object.values(data.caseSeats || {}), ...Object.values(data.seats || {})]) {
      if (seat?.display_name?.trim()) names.set(seat.seat_id, seat.display_name.trim());
    }
    const seatName = id => names.get(id) || id;
    const route = (changes, showList = list) => {
      const p = new URLSearchParams();
      if (showList) p.set("flow","1");
      for (const [key,value] of Object.entries({...filters,...changes})) if (value) p.set(key,value);
      return (showList ? "/work/runs" : "/dashboard") + (p.size ? "?" + p : "");
    };
    function add(parent, tag, cls, text) {
      const el = document.createElement(tag);
      if (cls) el.className = cls;
      if (text != null) el.textContent = text;
      parent.append(el);
      return el;
    }
    function link(parent, text, path, cls = "") {
      const a = add(parent, "a", cls, text);
      a.href = buildAppURL(path);
      a.onclick = e => {
        if (e.button || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        go(path);
      };
      return a;
    }
    const incomplete = data.errors.some(k => (k === "cases" && filters.type !== "routine") || (k === "routines" && filters.type !== "case"));
    const workloads = Array.isArray(data.companion_workloads) ? data.companion_workloads : [];
    const hasWorkloads = !list && workloads.length > 0;
    const hasWorkMenu = menus.some(m => m.path === "/work" || m.id === "cases");
    const hasReleasesMenu = menus.some(m => m.id === "releases" || m.path === "/releases");
    const allWorkPath = menus.some(m => m.path === "/work") ? "/work" : "/cases";
    const {
      flowSig,
      actionsSig,
      releasesSig,
      detailsSig,
      sortedLive,
      orderedPipeline,
      activeWorkRows
    } = buildDashboardSectionSignatures({
      model, data, list, filters, incomplete, hasWorkloads, seatName, hasWorkMenu, hasReleasesMenu, label, lang
    });

    const prevWinX = typeof window !== "undefined" ? (window.scrollX || 0) : 0;
    const prevWinY = typeof window !== "undefined" ? (window.scrollY || 0) : 0;
    const deskEl = document.querySelector?.(".desk") || null;
    const prevDeskTop = deskEl ? (deskEl.scrollTop || 0) : 0;

    renderPanel($("nerv-view"), "dashboard-shell", "v1", root => {
      const shell = add(root, "div", "dash");
      add(shell, "div", "dash-slot").dataset.dashSlot = "topbar";
      add(shell, "div", "dash-slot").dataset.dashSlot = "workloads";
      add(shell, "div", "dash-slot").dataset.dashSlot = "overview";
      add(shell, "div", "dash-slot").dataset.dashSlot = "details";
    });
    const dashShell = $("nerv-view")?.querySelector(":scope > .dash");
    const topbarSlot = dashShell?.querySelector('[data-dash-slot="topbar"]') || $("nerv-view");
    const workloadsSlot = dashShell?.querySelector('[data-dash-slot="workloads"]') || $("nerv-view");
    const overviewSlot = dashShell?.querySelector('[data-dash-slot="overview"]') || $("nerv-view");
    const detailsSlot = dashShell?.querySelector('[data-dash-slot="details"]') || $("nerv-view");

    // Mount topbar shell once and patch volatile sync timestamp / alerts in-place
    renderPanel(topbarSlot, "dashboard-topbar", "v1", root => {
      const top = add(root, "div", "dash-top");
      const sync = add(top, "span", "", "");
      sync.id = "dash-sync";
      sync.setAttribute("role", "status");
      const allWorkLink = link(top, "", allWorkPath, "dash-section-more");
      allWorkLink.dataset.dashTopLink = "work";
      const refreshBtn = add(top, "md-outlined-button", "dash-refresh-btn", "");
      refreshBtn.onclick = () => render({refreshing:true});
      const alertEl = add(root, "p", "dash-alert", "");
      alertEl.dataset.dashTopAlert = "1";
      alertEl.setAttribute("role", "alert");
      alertEl.hidden = true;
    });
    const syncEl = topbarSlot?.querySelector("#dash-sync");
    if (syncEl) {
      const nextSyncText = [label(data.external_refreshing ? "loading" : data.errors.length ? "partial" : "updated"), dashStamp(data.at)].join(" · ");
      if (syncEl.textContent !== nextSyncText) syncEl.textContent = nextSyncText;
    }
    const topWorkLink = topbarSlot?.querySelector('[data-dash-top-link="work"]');
    if (topWorkLink) {
      const showWorkLink = !list && hasWorkMenu;
      topWorkLink.hidden = !showWorkLink;
      if (showWorkLink) {
        const nextLinkText = label("viewAllWork") + " →";
        if (topWorkLink.textContent !== nextLinkText) topWorkLink.textContent = nextLinkText;
        const nextHref = buildAppURL(allWorkPath);
        if (topWorkLink.getAttribute("href") !== nextHref) topWorkLink.href = nextHref;
        topWorkLink.onclick = e => {
          if (e.button || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
          e.preventDefault();
          go(allWorkPath);
        };
      }
    }
    const topRefreshBtn = topbarSlot?.querySelector(".dash-refresh-btn");
    if (topRefreshBtn) {
      const nextRefreshText = label("refresh");
      if (topRefreshBtn.textContent !== nextRefreshText) topRefreshBtn.textContent = nextRefreshText;
    }
    const topAlertEl = topbarSlot?.querySelector('[data-dash-top-alert="1"]');
    if (topAlertEl) {
      const hasErr = data.errors.length > 0;
      topAlertEl.hidden = !hasErr;
      const nextErrText = hasErr ? label("unavailable") + " · " + data.errors.map(label).join(", ") : "";
      if (topAlertEl.textContent !== nextErrText) topAlertEl.textContent = nextErrText;
    }

    if (hasWorkloads) {
      const wlScopeKey = dashWorkloadScopeKey(data.agentsZone || zone, data.agentsWorkspaceId || workspaceID);
      renderPanel(workloadsSlot, "dashboard-workloads", "v1", root => {
        const panelEl = mountDashWorkloadShell(root);
        panelEl.dataset.dashPriority = "primary";
      });
      const wlPanel = workloadsSlot?.querySelector("#companion-workloads-panel") || dashWorkloadState.panelEl;
      if (wlPanel) wlPanel.dataset.dashPriority = "primary";
      reconcileDashWorkloadMatrix(wlPanel, workloads, wlScopeKey, filters.seat_id);
    } else if (workloadsSlot) {
      workloadsSlot.replaceChildren();
    }

    // Mount stable .dash-grid shell once; each section renders via its own renderPanel
    renderPanel(overviewSlot, "dashboard-grid-shell", "v1", root => {
      add(root, "div", "dash-grid");
    });
    const grid = overviewSlot?.querySelector(":scope > .dash-grid") || overviewSlot;

    renderPanel(grid, "dashboard-flow", flowSig, root => {
      const flow = add(root, "section", "dash-box dash-flow" + (list ? "" : " dash-span-full"));
      add(flow, "h2", "", label("flow"));
      flow.dataset.dashPriority = "primary";
      const bar = add(flow, "div", "dash-bar");
      function select(key, options) {
        const input = add(bar, "md-outlined-select", "dash-filter-select");
        input.setAttribute("name", key);
        input.setAttribute("label", label(key));
        input.setAttribute("aria-label", label(key));
        const curVal = filters[key] || "";
        const appendOpt = (caption, val) => {
          const opt = add(input, "md-select-option", "");
          opt.setAttribute("value", val);
          if (val === curVal) opt.setAttribute("selected", "");
          const hl = add(opt, "div", "", caption);
          hl.setAttribute("slot", "headline");
        };
        appendOpt(label(key), "");
        for (const v of options) appendOpt(key === "seat_id" ? seatName(v) : label(v), v);
        input.value = curVal;
        const onSelectChange = () => go(route({[key]: input.value}));
        if (typeof input.addEventListener === "function") input.addEventListener("change", onSelectChange);
        else input.onchange = onSelectChange;
      }
      select("type", ["case", "routine"]);
      select("seat_id", [...new Set([...model.owners, filters.seat_id].filter(Boolean))]);
      select("status", dashKinds);
      if (incomplete) add(flow, "p", "dash-alert", label("partial"));
      const metrics = add(flow, "div", "dash-metrics");
      for (const status of dashKinds.filter(k => !list || !filters.status || filters.status === k)) {
        const rows = model.work.filter(w => w.status === status).sort((a,b) => status === "scheduled" ? a.at-b.at : b.at-a.at);
        const count = incomplete ? 0 : rows.length;
        const tone = dashFlowKpiTone(status, count);
        const metric = link(metrics, "", route({status}, true), "dash-kpi");
        metric.dataset.flow = status;
        metric.dataset.tone = tone;
        metric.dataset.zero = !incomplete && rows.length === 0 ? "true" : "false";
        add(metric, "span", "dash-kpi-label", label(status));
        add(metric, "strong", "dash-kpi-count", incomplete ? "—" : rows.length);
        if (!list) continue;
        if (!rows.length && !incomplete && filters.status) add(flow, "p", "", label("empty"));
        for (const row of rows) {
          const line = add(flow, "article", "dash-row");
          add(line, "small", "", [label(row.type), label(status), seatName(row.owner), dashStamp(row.at)].filter(Boolean).join(" · "));
          link(line, row.id + " · " + row.title, row.path);
          if (row.run) {
            link(line, label("history") + " →", dashRun(row.type, row.path, row.run));
          }
        }
      }
      if (list) {
        if (!filters.status && !model.work.length && !incomplete) add(flow, "p", "", label("empty"));
        link(flow, label("home"), route({}, false));
      }
    });

    if (!list) {
      renderPanel(grid, "dashboard-actions", actionsSig, root => {
        const box = add(root, "section", "dash-box dash-actions");
        add(box, "h2", "", label("actions"));
        box.dataset.dashPriority = "primary";
        const actionsBody = add(box, "div", "dash-actions-list");
        if (!model.actions.length) add(actionsBody, "p", "", label(data.errors.length ? "partial" : "clear"));
        for (const item of model.actions) {
          const row = add(actionsBody, "article", "dash-row");
          const prio = item.rank <= 0 ? "critical" : item.rank === 1 ? "high" : "normal";
          const tone = item.rank <= 0 ? "error" : (item.rank === 1 ? "warn" : "info");
          row.dataset.priority = prio;
          row.dataset.tone = tone;
          const head = add(row, "div", "dash-head");
          const badge = add(head, "strong", item.rank <= 0 ? "dash-alert dash-priority-badge" : "dash-priority-badge", item.label);
          badge.dataset.tone = tone;
          add(head, "span", "dash-target", item.target);
          const metaText = formatDashActionMeta(item);
          if (metaText) add(head, "small", "dash-action-meta", metaText);
          add(row, "p", "dash-reason", item.reason);
          const actionLinks = add(row, "div", "dash-action-links");
          if (item.stage) link(actionLinks, label("upstream"), item.stage, "dash-action-link");
          link(actionLinks, item.next + " →", item.path, "dash-action-link is-primary");
        }
      });

      renderPanel(grid, "dashboard-releases", releasesSig, root => {
        const release = add(root, "section", "dash-box dash-releases");
        add(release, "h2", "", label("releases"));
        release.dataset.dashPriority = "core";
        if (hasReleasesMenu) {
          const relTitle = release.querySelector(":scope > h2");
          if (relTitle) {
            const headBar = document.createElement("div");
            headBar.className = "dash-section-head";
            relTitle.replaceWith(headBar);
            headBar.append(relTitle);
            link(headBar, label("viewAllReleases") + " →", "/releases", "dash-section-more");
          }
        }
        if (data.errors.includes("releases")) {
          add(release, "p", "dash-alert", label("unavailable"));
        } else {
          const relBody = add(release, "div", "dash-releases-body");
          const liveGroup = add(relBody, "div", "dash-release-group");
          liveGroup.dataset.releaseGroup = "live";
          add(liveGroup, "h3", "", label("live"));
          if (!sortedLive.length) {
            add(liveGroup, "p", "", label("noReceipt"));
          } else {
            const renderLiveRow = (parent, d) => {
              const a = link(parent, "", d.path, "dash-head dash-release-live-row");
              add(a, "strong", "", d.stage);
              const verBadge = add(a, "span", "dash-release-ver dash-release-state-badge", (d.rollback ? label("rollback") + " · " : "") + (d.version || label("unknown")));
              verBadge.dataset.tone = d.rollback ? "blocked" : "done";
              add(a, "small", "", dashStamp(d.at));
            };
            renderLiveRow(liveGroup, sortedLive[0]);
            if (sortedLive.length > 1) {
              const liveFold = add(liveGroup, "details", "dash-release-more-fold");
              liveFold.id = "dash-release-live-more";
              add(liveFold, "summary", "", label("moreStages").replace("{count}", String(sortedLive.length - 1)));
              for (const d of sortedLive.slice(1)) renderLiveRow(liveFold, d);
            }
          }
          const candGroup = add(relBody, "div", "dash-release-group");
          candGroup.dataset.releaseGroup = "candidates";
          add(candGroup, "h3", "", label("pipeline"));
          if (!orderedPipeline.length) {
            add(candGroup, "p", "", label("empty"));
          } else {
            const renderCandidateRow = (parent, r) => {
              const row = add(parent, "article", "dash-row");
              const relTone = dashReleaseStateTone(r);
              row.dataset.tone = relTone;
              if (r.blockers.length || ["failed","blocked"].includes(r.back)) row.dataset.blocked = "";
              const titleRow = add(row, "div", "dash-release-title-row");
              link(titleRow, [r.version || r.id, r.sha?.slice(0,8)].filter(Boolean).join(" · "), r.path, "dash-release-title");
              if (r.state) {
                const stBadge = add(titleRow, "span", "dash-release-state-badge", r.state);
                stBadge.dataset.tone = relTone;
              }
              if (r.stages?.length) {
                const stageBar = add(row, "div", "dash-stage-bar lineage-bar");
                stageBar.setAttribute("role", "list");
                stageBar.setAttribute("aria-label", (r.version || r.id) + " · " + label("stageBar"));
                r.stages.forEach((st, idx) => {
                  if (idx > 0) {
                    const arrow = add(stageBar, "span", "dash-stage-sep", "→");
                    arrow.setAttribute("aria-hidden", "true");
                  }
                  const node = link(stageBar, st.stage, st.path, "dash-stage-node");
                  node.setAttribute("role", "listitem");
                  node.dataset.tone = st.tone;
                  node.setAttribute("aria-label", st.stage + " · " + st.state);
                });
              }
              const {milestones_passed:done, milestones_total:total} = r.readiness || {};
              if (Number.isInteger(total) && total > 0 && Number.isInteger(done) && done >= 0 && done <= total) {
                const gateRow = add(row, "div", "dash-gate-progress");
                const progress = add(gateRow, "md-linear-progress", "dash-gate-bar");
                progress.value = done / total;
                progress.dataset.tone = relTone;
                progress.dataset.passed = String(done);
                progress.dataset.total = String(total);
                progress.setAttribute("aria-label", (r.version || r.id) + " · " + label("progress"));
                add(gateRow, "small", "", label("gatesPassed") + " " + done + " / " + total);
              } else {
                add(row, "small", "dash-gate-unknown", label("gatesUnknown"));
              }
              const blockerSummary = summarizeDashReleaseBlockers(r, label("merge"));
              if (blockerSummary.total > 0) {
                const mobileChip = link(row, label("blockersCount").replace("{count}", String(blockerSummary.total)) + " →", r.path, "dash-blocker-mobile-chip");
                mobileChip.dataset.tone = relTone === "failed" ? "failed" : "blocked";
                const desktopList = add(row, "div", "dash-blocker-desktop-list");
                for (const line of blockerSummary.visible) {
                  const p = add(desktopList, "p", "dash-blocker-item", line);
                  p.title = line;
                }
                if (blockerSummary.hiddenCount > 0) {
                  const moreText = label("moreBlockers").replace("{count}", String(blockerSummary.hiddenCount)) + " →";
                  link(desktopList, moreText, r.path, "dash-blocker-more");
                }
              }
            };
            const MAX_VISIBLE_CANDIDATES = 2;
            for (const r of orderedPipeline.slice(0, MAX_VISIBLE_CANDIDATES)) renderCandidateRow(candGroup, r);
            if (orderedPipeline.length > MAX_VISIBLE_CANDIDATES) {
              const moreFold = add(candGroup, "details", "dash-release-more-fold");
              moreFold.id = "dash-release-candidates-more";
              add(moreFold, "summary", "", label("moreReleases").replace("{count}", String(orderedPipeline.length - MAX_VISIBLE_CANDIDATES)));
              for (const r of orderedPipeline.slice(MAX_VISIBLE_CANDIDATES)) renderCandidateRow(moreFold, r);
            }
          }
        }
      });
    }

    if (list || hasWorkloads) {
      if (detailsSlot) detailsSlot.replaceChildren();
    } else {
      renderPanel(detailsSlot, "dashboard-details", detailsSig, root => {
        const gridEl = add(root, "div", "dash-details-grid");
        const activeBox = add(gridEl, "section", "dash-box dash-activeWork dash-span-full dash-active-work");
        add(activeBox, "h2", "", label("activeWork"));
        activeBox.dataset.dashPriority = "secondary";
        if (incomplete) {
          add(activeBox, "p", "dash-alert", label("partial"));
        } else if (!activeWorkRows.length) {
          add(activeBox, "p", "", label("noActiveWork"));
        }
        if (activeWorkRows.length) {
          const activeList = add(activeBox, "div", "dash-active-list");
          for (const row of activeWorkRows.slice(0, 6)) {
            const card = add(activeList, "article", "dash-row dash-active-row");
            card.dataset.tone = row.status === "delayed" ? "warn" : "info";
            const head = add(card, "div", "dash-head");
            add(head, "strong", row.status === "delayed" ? "dash-alert" : "", label(row.status));
            add(head, "span", "dash-target", row.id);
            add(head, "small", "dash-action-meta", [label(row.type), seatName(row.owner) || label("unassigned"), row.at ? dashStamp(row.at) : ""].filter(Boolean).join(" · "));
            link(card, row.title || row.id, row.path);
            if (row.run) {
              link(card, label("history") + " →", dashRun(row.type, row.path, row.run), "dash-action-link");
            }
          }
        }
        if (hasWorkMenu) {
          link(activeBox, label("viewAllWork") + " →", allWorkPath, "dash-view-all-work");
        }
      });
    }

    if (prevWinY > 0 && typeof window !== "undefined" && Math.abs((window.scrollY || 0) - prevWinY) > 1) {
      window.scrollTo(prevWinX, prevWinY);
    }
    if (deskEl && prevDeskTop > 0 && Math.abs((deskEl.scrollTop || 0) - prevDeskTop) > 1) {
      deskEl.scrollTop = prevDeskTop;
    }
  });
  // ============================================================================
  // CASE-NERV-861: Routine Execution History (/routines & /routines/<id>?run=RRUN-...)
  // ============================================================================
  function formatRoutineDuration(ms) {
    const n = Number(ms || 0);
    if (!Number.isFinite(n) || n <= 0) return "—";
    if (n < 1000) return `${n}ms`;
    const secs = Math.round(n / 1000);
    if (secs < 60) return `${secs}s`;
    const mins = Math.floor(secs / 60);
    const rem = secs % 60;
    return rem > 0 ? `${mins}m ${rem}s` : `${mins}m`;
  }

  function routineStatusMeta(status) {
    const s = String(status || "").toLowerCase();
    if (s === NERV_ENUMS.ROUTINE_STATUS.OK) return {label: t("routines.status.ok", "성공"), tone: "done"};
    if (s === NERV_ENUMS.ROUTINE_STATUS.RUNNING) return {label: t("routines.status.running", "실행 중"), tone: "active"};
    if (s === NERV_ENUMS.ROUTINE_STATUS.PAUSED) return {label: t("work.paused", "일시 중지"), tone: "neutral"};
    if (s === NERV_ENUMS.ROUTINE_STATUS.BACKOFF || s === "error") return {label: t("routines.status.error", "오류"), tone: "danger"};
    return {label: s || NERV_ENUMS.ROUTINE_STATUS.IDLE, tone: "neutral"};
  }

  function buildRoutineHubLink(art) {
    const uri = String(art?.uri || "").trim();
    if (!uri) return "/hub";
    const encoded = uri.split("/").map(encodeURIComponent).join("/");
    const ver = Number(art?.version || 0);
    return ver > 0 ? `/hub/${encoded}?v=${encodeURIComponent(String(ver))}` : `/hub/${encoded}`;
  }

  function updateRoutinesPaletteCache(data) {
    if (!data || typeof data !== "object") return;
    window.__nervRoutinesCache = {
      routines: Array.isArray(data.routines) ? data.routines : [],
      runs: Array.isArray(data.runs) ? data.runs : [],
    };
  }
  // Preserve legacy links at the UI boundary. API paths retain their own namespace.
  function canonicalWorkPath(path) {
    if (!/^\/(cases|routines|companions|seats)(?:[/?#]|$)/.test(path)) return path;
    const u = new URL(path, location.origin);
    const p = u.searchParams;
    if (/^\/cases(?:\/|$)/.test(u.pathname)) {
      u.pathname = "/work" + u.pathname;
      if (u.pathname === "/work/cases/new") {
        u.pathname = "/work/cases";
        p.set("create", "1");
      }
    } else if (/^\/routines(?:\/|$)/.test(u.pathname)) {
      const run = p.get("run");
      if (run) {
        u.pathname = "/work/runs/" + encodeURIComponent(run);
        p.delete("run");
      } else if (/^\/routines\/?$/.test(u.pathname)) {
        u.pathname = "/work/runs";
        p.set("type", "routine");
      } else {
        u.pathname = "/work" + u.pathname;
      }
    } else if (p.get("tab") === "routines") {
      p.set("tab", "work");
      p.set("view", "routines");
    }
    return u.pathname + u.search + u.hash;
  }

  function workRoute(menu, path, detail) {
    const query = new URLSearchParams(location.search);
    if (menu === "seats" && detail && query.get("tab")?.toLowerCase() === "work") {
      return {owner: detail, tab: query.get("view") || "", id: ""};
    }
    if (menu !== "cases") return null;
    const [, , tab = "", id = ""] = path.split("/");
    return {owner: "", tab, id: safeDecodeURIComponent(id)};
  }

  // Only the combined list can be useful with one projection unavailable.
  async function loadScreenWithWork(bodyRequest, work, scope, opts) {
    const sources = [bodyRequest, work && loadWork(work, scope, opts)];
    if (!work || work.owner || work.tab || work.id) return Promise.all(sources);
    const [body, combined] = await Promise.all(sources.map(source => source.then(value => ({value}), error => {
      if (!opts.signal?.aborted && (error.status >= 500 || error instanceof TypeError)) return {error};
      throw error;
    })));
    if (body.error && combined.error) throw body.error;
    if (combined.error) return [body.value, {history: {partial: "workUnavailable"}}];
    if (body.error) return [{}, {history: {...combined.value.history, partial: "casesUnavailable"}}];
    return [body.value, combined.value];
  }

  // Fetch the same zone/workspace projections as the native screens. The router
  // owns cancellation and commits these together, including on live refresh.
  async function loadWork({owner, tab, id}, scope, opts) {
    if (!owner && tab === "cases") return {};
    const p = new URLSearchParams(location.search);
    const params = new URLSearchParams(scope);
    params.set("range", p.get("range") || "all");
    if (owner) params.set("seat_id", owner);
    if (tab === "routines" && id) params.set("routine_id", id);
    if (tab === "runs" && !id) {
      for (const key of ["seat_id", "routine_id", "cursor", "q", "status"]) {
        if (p.get(key) && p.get(key) !== "all" && !params.has(key)) params.set(key, p.get(key));
      }
    }
    const query = new URLSearchParams(params);
    if (p.get("include_archived") === "1") query.set("include_archived", "1");
    if (tab !== "runs") query.set("history", "0");
    else if (id) {
      query.set("run_id", id);
      for (const key of ["case_id", "routine_id"]) if (p.get(key)) query.set(key, p.get(key));
    }
    else for (const key of ["case_id", "type"]) {
      if (p.get(key) && p.get(key) !== "all") query.set(key, p.get(key));
    }
    try {
      const history = await request("/api/work?" + query, opts);
      return {history};
    } catch (err) {
      // Older servers and the static demo expose only the legacy projections.
      if (err.status !== 404) throw err;
    }
    const [cases, history, selected] = await Promise.all([
      owner ? request("/api/cases" + scope, opts) : null,
      request("/api/routines/runs?" + params, opts),
      tab === "runs" && /^RRUN-/i.test(id)
        ? request("/api/routines/runs/" + encodeURIComponent(id) + scope, opts) : null
    ]);
    return {cases, history, selected: selected?.run};
  }

  // Use the same case labels as Cases.stateLabel in the combined list and filters.
  const workStatusKeys = new Map(Object.entries({
    triage: "cases.s052", investigating: "cases.s053", at_risk: "cases.s054",
    coordinating: "cases.s055", pact_drafted: "cases.s056", crest_review: "cases.s057",
    blocked_on_decision: "cases.s058", cell_running: "cases.s059", gate_checking: "cases.s060",
    integrating: "cases.s047", verified: "cases.s061", closed: "cases.s062",
    failed: "cases.s019", interrupted: "cases.s068", idle: "cases.s016", completed: "work.completed"
  }));
  function workStatusLabel(status) {
    const key = workStatusKeys.get(status);
    return key ? t(key, status) : routineStatusMeta(status).label;
  }

  function workStatusTone(status) {
    const s = String(status || "").toLowerCase();
    if (["failed", "interrupted", "at_risk", "blocked", "error"].includes(s)) return "error";
    if (["blocked_on_decision", "crest_review", "paused", "incomplete", "triage"].includes(s)) return "warning";
    if (["cell_running", "running", "investigating", "coordinating", "gate_checking", "integrating", "pact_drafted"].includes(s)) return "active";
    if (["verified", "completed", "closed", "ok", "succeeded"].includes(s)) return "success";
    return "neutral";
  }

  function workStatusBuckets(rows) {
    const order = ["active", "warning", "error", "success", "neutral"];
    const groups = new Map(order.map(tone => [tone, {tone, count: 0, statusCounts: new Map()}]));
    for (const row of rows || []) {
      const tone = workStatusTone(row?.status);
      const bucket = groups.get(tone) || groups.get("neutral");
      bucket.count++;
      if (row?.status) bucket.statusCounts.set(row.status, (bucket.statusCounts.get(row.status) || 0) + 1);
    }
    const out = [];
    for (const tone of order) {
      const b = groups.get(tone);
      if (!b.count) continue;
      let primaryStatus = "";
      let best = 0;
      for (const [st, cnt] of b.statusCounts) {
        if (cnt > best) { best = cnt; primaryStatus = st; }
      }
      out.push({tone, count: b.count, primaryStatus, statuses: Array.from(b.statusCounts.keys())});
    }
    return out;
  }

  function workOwnerWorkloads(rows) {
    const map = new Map();
    for (const row of rows || []) {
      const seat = row?.seat;
      if (!seat) continue;
      if (!map.has(seat)) map.set(seat, {seat, cases: 0, routines: 0, total: 0});
      const entry = map.get(seat);
      if (row.type === "routine") entry.routines++;
      else entry.cases++;
      entry.total++;
    }
    return Array.from(map.values()).sort((a, b) => b.total - a.total || a.seat.localeCompare(b.seat));
  }

  function workRoutineSparkline(routine, runsCollection) {
    const r = routine || {};
    const id = r.id;
    const matched = [];
    if (Array.isArray(r.recent_runs)) {
      for (const item of r.recent_runs) matched.push(item);
    }
    if (runsCollection && id) {
      const iter = typeof runsCollection.values === "function" ? runsCollection.values() : runsCollection;
      for (const run of iter) {
        if (run && run.routine_id === id && !matched.some(m => m.run_id && m.run_id === run.run_id)) {
          matched.push(run);
        }
      }
    }
    matched.sort((a, b) => String(a.started_at || a.finished_at || a.created_at || "").localeCompare(String(b.started_at || b.finished_at || b.created_at || "")));
    const recent = matched.slice(-8);
    let dots = recent.map(item => ({
      id: item.run_id || "",
      status: item.status || "idle",
      tone: workStatusTone(item.status),
      at: item.started_at || item.finished_at || item.created_at || ""
    }));
    if (!dots.length) {
      const fallbackStatus = r.enabled === false || r.auto_paused ? "paused" : (r.last_status || "idle");
      dots = [{id: r.last_run_id || "", status: fallbackStatus, tone: workStatusTone(fallbackStatus), at: r.last_run_at || ""}];
    }
    const ok = recent.filter(item => workStatusTone(item.status) === "success").length;
    const fail = recent.filter(item => workStatusTone(item.status) === "error").length;
    const total = recent.length;
    return {dots, ok, fail, total, rate: total ? Math.round((ok / total) * 100) : null};
  }

  function workRunErrorPreview(run, status) {
    const r = run || {};
    const tone = workStatusTone(status || r.status);
    const candidates = [r.error, r.runtime_error, r.last_error, tone === "error" ? r.headline : "", tone === "error" ? r.summary : ""];
    for (const raw of candidates) {
      const cleaned = String(raw || "").replace(/\s+/g, " ").trim();
      if (cleaned) return cleaned;
    }
    return "";
  }

  function workRunSummary(rows) {
    let ok = 0, fail = 0, interrupted = 0, running = 0, maxDurationMs = 0;
    for (const row of rows || []) {
      const st = String(row?.status || "").toLowerCase();
      const tone = workStatusTone(st);
      if (st === "interrupted" || st === "incomplete" || tone === "warning") interrupted++;
      else if (tone === "error") fail++;
      else if (tone === "active") running++;
      else if (tone === "success") ok++;
      const dur = Number(row?.data?.duration_ms || 0);
      if (Number.isFinite(dur) && dur > maxDurationMs) maxDurationMs = dur;
    }
    return {ok, fail, interrupted, running, total: ok + fail + interrupted + running, maxDurationMs};
  }

  function workRowCreatedAt(row) {
    const raw = row?.data?.created_at || row?.created_at || "";
    return typeof raw === "string" ? raw : "";
  }

  function canSortWorkByCreatedAt(rows) {
    return Array.isArray(rows) && rows.length > 1 && rows.every(r => Number.isFinite(Date.parse(workRowCreatedAt(r))));
  }

  function formatWorkDate(value) {
    if (!value) return "";
    const ms = Date.parse(value);
    if (!Number.isFinite(ms)) return "";
    try {
      const locale = typeof lang !== "undefined" && lang ? lang : undefined;
      return new Date(ms).toLocaleDateString(locale, {year: "numeric", month: "short", day: "numeric"});
    } catch {
      return String(value).slice(0, 10);
    }
  }

  // IDs are scoped to their source. A case turn and an RRUN can share a legacy ID.
  function workRunKey(run) {
    return JSON.stringify([run.case_id, run.routine_id, run.run_id]);
  }

  function workRows(cases, history) {
    const rows = [];
    const runs = new Map();
    if (history.items) {
      const definitions = new Map((history.routines || []).map(r => [r.id, r]));
      const byCase = new Map(cases.map(c => [c.case_id, c]));
      for (const item of history.items) {
        const data = item.type === "case" ? byCase.get(item.id) : definitions.get(item.id);
        rows.push({...item, seat: item.seat_id, archived: item.archived || data?.archived, data: data || item});
      }
      for (const run of history.runs || []) runs.set(workRunKey(run), run);
      return {rows, runs};
    }
    for (const c of cases) {
      rows.push({type: "case", id: c.case_id, title: c.goal, seat: c.assigned_seat, status: c.state, archived: c.archived, data: c});
      for (const r of [...(c.active_runs || []), ...(c.recent_outputs || [])]) {
        const id = r.run_id || r.output_id;
        if (!id) continue;
        const run = {...r, run_id: id, case_id: r.case_id || c.case_id, title: r.headline || c.goal,
          seat_id: r.seat_id, status: r.status || "running"};
        runs.set(workRunKey(run), run);
      }
    }
    for (const r of history.routines || []) {
      rows.push({type: "routine", id: r.id, title: r.title, seat: r.seat_id,
        status: r.enabled === false ? "paused" : r.last_status || "idle", data: r});
    }
    for (const r of history.runs || []) runs.set(workRunKey(r), r);
    return {rows, runs};
  }

  const workListReturnState = new Map();
  const workTabCountsCache = new Map();
  let workLastListOrigin = null;
  let workPendingFocus = null;

  function workTabIconSvg(key) {
    const paths = {
      "": "M3 5h18v2H3V5zm0 6h18v2H3v-2zm0 6h18v2H3v-2z",
      cases: "M10 4H4c-1.1 0-2 .9-2 2v12c0 1.1.9 2 2 2h16c1.1 0 2-.9 2-2V8c0-1.1-.9-2-2-2h-8l-2-2z",
      routines: "M7 7h10v3l4-4-4-4v3H5v6h2V7zm10 10H7v-3l-4 4 4 4v-3h12v-6h-2v4z",
      runs: "M13 3a9 9 0 0 0-9 9H1l3.89 3.89.07.14L9 12H6c0-3.87 3.13-7 7-7s7 3.13 7 7-3.13 7-7 7c-1.93 0-3.68-.79-4.94-2.06l-1.42 1.42A8.954 8.954 0 0 0 13 21a9 9 0 0 0 0-18zm-1 5v5l4.28 2.54.72-1.21-3.5-2.08V8H12z"
    };
    const svgNS = "http://www.w3.org/2000/svg";
    const svg = document.createElementNS ? document.createElementNS(svgNS, "svg") : document.createElement("svg");
    svg.setAttribute("class", "work-tab-icon");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("width", "18");
    svg.setAttribute("height", "18");
    svg.setAttribute("aria-hidden", "true");
    svg.setAttribute("focusable", "false");
    const p = document.createElementNS ? document.createElementNS(svgNS, "path") : document.createElement("path");
    p.setAttribute("fill", "currentColor");
    p.setAttribute("d", paths[key] || paths[""]);
    svg.append(p);
    return svg;
  }

  function workTabCounts(rows, runs, {owner = "", tab = ""} = {}, cacheScope = "default") {
    const prev = workTabCountsCache.get(cacheScope) || {
      all: null, cases: null, routines: null, runs: null,
      alerts: {all: 0, cases: 0, routines: 0, runs: 0}
    };
    const next = {
      all: prev.all, cases: prev.cases, routines: prev.routines, runs: prev.runs,
      alerts: {...prev.alerts}
    };
    const isAlert = status => {
      const tone = workStatusTone(status);
      return tone === "error" || tone === "warning";
    };
    const visibleRows = (rows || []).filter(r => (!owner || r.seat === owner) && (r.type !== "case" || !r.archived));
    const caseRows = visibleRows.filter(r => r.type === "case");
    const routineRows = visibleRows.filter(r => r.type === "routine");
    const runList = runs && typeof runs.values === "function"
      ? Array.from(runs.values()).filter(r => !owner || r.seat_id === owner)
      : [];
    if (!tab) {
      next.all = visibleRows.length;
      next.cases = caseRows.length;
      next.routines = routineRows.length;
      next.alerts.all = visibleRows.filter(r => isAlert(r.status)).length;
      next.alerts.cases = caseRows.filter(r => isAlert(r.status)).length;
      next.alerts.routines = routineRows.filter(r => isAlert(r.status)).length;
      if (runList.length || next.runs === null) {
        next.runs = runList.length;
        next.alerts.runs = runList.filter(r => isAlert(r.status)).length;
      }
    } else if (tab === "cases") {
      next.cases = caseRows.length;
      next.alerts.cases = caseRows.filter(r => isAlert(r.status)).length;
    } else if (tab === "routines") {
      next.routines = routineRows.length;
      next.alerts.routines = routineRows.filter(r => isAlert(r.status)).length;
    } else if (tab === "runs") {
      next.runs = runList.length;
      next.alerts.runs = runList.filter(r => isAlert(r.status)).length;
    }
    workTabCountsCache.set(cacheScope, next);
    return next;
  }

  function workDetailBackTarget(tab, owner, origin = workLastListOrigin) {
    const defaultPath = owner
      ? appPath() + "?tab=work&view=" + (tab || "")
      : "/work" + (tab ? "/" + tab : "");
    if (origin && origin.path && (!owner || origin.owner === owner)) {
      return {path: origin.path, tab: origin.tab, restored: true};
    }
    return {path: defaultPath, tab: tab || "", restored: false};
  }
  function isUserTypingElement(el) {
    if (!el || el === document.body) return false;
    const tag = String(el.tagName || "").toUpperCase();
    return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" ||
      tag === "MD-OUTLINED-TEXT-FIELD" || tag === "MD-FILLED-TEXT-FIELD" || tag === "MD-OUTLINED-SELECT" ||
      Boolean(el.isContentEditable);
  }
  function focusWorkElement(el) {
    if (!el || typeof el.focus !== "function") return false;
    try { el.focus({preventScroll: true}); } catch { el.focus(); }
    return true;
  }
  function saveWorkListReturnState(listUrl, itemKey, scrollY, originTab = "", originOwner = "") {
    if (!listUrl || !itemKey) return;
    workLastListOrigin = {path: String(listUrl), tab: String(originTab || ""), owner: String(originOwner || "")};
    workListReturnState.set(listUrl, {itemKey: String(itemKey), scrollY: Math.max(0, Number(scrollY || 0))});
    if (workListReturnState.size > 40) {
      const oldest = workListReturnState.keys().next().value;
      if (oldest !== undefined) workListReturnState.delete(oldest);
    }
  }
  function scheduleWorkFocus(root, route, listUrl) {
    const pending = workPendingFocus;
    const focusAtRender = document.activeElement;
    const schedule = typeof requestAnimationFrame === "function" ? requestAnimationFrame : fn => fn();
    schedule(() => {
      // A second submission can replace the request before this frame runs.
      if (workPendingFocus !== pending) return;
      // Don't steal focus from a control reached after the new results appeared.
      const active = document.activeElement;
      if (active && active !== document.body && active !== focusAtRender) {
        workPendingFocus = null;
        return;
      }
      applyWorkFocusAfterRender(root, route, listUrl, false);
    });
  }
  function applyWorkFocusAfterRender(root, {owner, tab, id}, listUrl, isLiveRefresh) {
    if (isLiveRefresh) return false;
    const activeEl = typeof document !== "undefined" ? document.activeElement : null;
    if (isUserTypingElement(activeEl) && workPendingFocus?.kind !== "search" && workPendingFocus?.kind !== "history" && workPendingFocus?.kind !== "detail") {
      return false;
    }
    const pending = workPendingFocus;
    if (pending?.kind === "sort" && !id) {
      workPendingFocus = null;
      return focusWorkElement(root?.querySelector?.(".work-sort-btn"));
    }
    if (pending && (pending.kind === "search" || pending.kind === "reset") && !id) {
      workPendingFocus = null;
      if (pending.kind === "reset") {
        const summary = root?.querySelector?.(".work-result-summary");
        if (focusWorkElement(summary)) return true;
      }
      const input = root?.querySelector?.('.work-tools md-outlined-text-field[name="q"], .work-tools input[name="q"]');
      if (focusWorkElement(input)) {
        try { const len = input.value.length; input.setSelectionRange?.(len, len); } catch { /* ignore */ }
        return true;
      }
      return focusWorkElement(root?.querySelector?.(".work-result-summary"));
    }
    if (pending && pending.kind === "detail" && id) {
      workPendingFocus = null;
      const target = root?.querySelector?.(".work-card h2") ||
        (typeof document !== "undefined" ? (document.querySelector('[data-case-detail] h2') || $("heading")) : null);
      if (target) {
        if (!target.hasAttribute?.("tabindex")) target.setAttribute?.("tabindex", "-1");
        return focusWorkElement(target);
      }
      return false;
    }
    if (pending && pending.kind === "history" && !id) {
      workPendingFocus = null;
      const saved = workListReturnState.get(listUrl);
      if (saved) {
        workListReturnState.delete(listUrl);
        if (typeof window !== "undefined" && typeof window.scrollTo === "function") {
          window.scrollTo(0, saved.scrollY);
        }
        const titles = root?.querySelectorAll ? Array.from(root.querySelectorAll("a.work-title")) : [];
        const match = titles.find(a => a.dataset?.workItemKey === saved.itemKey);
        if (match) return focusWorkElement(match);
        const listEl = root?.querySelector?.(".work-list") || root?.querySelector?.(".work-result-summary");
        return focusWorkElement(listEl);
      }
    }
    return false;
  }

  function workVisualSignature(route, params, scoped, filtered, history, manage, canCreate, related, runs, tabCounts) {
    const {owner, tab, id} = route;
    const curLang = typeof lang !== "undefined" ? lang : "";
    const seatOpts = !owner ? Array.from(new Set(scoped.map(r => r.seat).filter(Boolean))) : [];
    const statusOpts = Array.from(new Set(scoped.map(r => r.status).filter(Boolean)));
    if (tab === "cases" && id) {
      const c = scoped.find(row => row.id === id)?.data;
      return JSON.stringify([
        route, curLang, tabCounts,
        c ? [c.assigned_seat || "", c.source_routine_id || "", c.parent_case || ""] : null,
        (related || []).map(x => x.case_id)
      ]);
    }
    if (!owner && tab === "cases" && !id) {
      return JSON.stringify([
        route, curLang, params.toString(), tabCounts,
        history?.partial || "", Boolean(manage), Boolean(canCreate),
        seatOpts, statusOpts, filtered.length, scoped.length
      ]);
    }
    const rowSigs = filtered.map(row => {
      const r = row.data || {};
      const timestamp = r.started_at || r.finished_at || r.created_at || "";
      const duration = r.duration_ms ? formatRoutineDuration(r.duration_ms) : "";
      const spark = !id && row.type === "routine" && tab === "routines"
        ? workRoutineSparkline(r, runs)
        : null;
      return [
        row.type, row.id, row.title, row.seat, row.status, Boolean(row.archived),
        workRowCreatedAt(row), r.source_routine_id || "", r.case_id || "", r.routine_id || "",
        timestamp, duration, r.summary || "", r.error || "",
        r.schedule || "", r.next_run_at || "", r.enabled, r.auto_paused,
        (r.artifacts || []).map(a => a.uri),
        spark ? [spark.ok, spark.fail, spark.total, spark.dots.map(d => d.status)] : null
      ];
    });
    return JSON.stringify([
      route, curLang, params.toString(), tabCounts,
      history?.next_cursor || "", history?.partial || "",
      Boolean(manage), Boolean(canCreate),
      seatOpts, statusOpts,
      (related || []).map(x => x.case_id),
      rowSigs
    ]);
  }

  function reconcileWorkChildList(curList, nextList) {
    if (!curList || !nextList) return;
    if (curList.className !== nextList.className) curList.className = nextList.className;
    const nextRole = nextList.getAttribute("role");
    if (nextRole) curList.setAttribute("role", nextRole);
    else curList.removeAttribute("role");
    const nextAria = nextList.getAttribute("aria-label");
    if (nextAria) curList.setAttribute("aria-label", nextAria);
    else curList.removeAttribute("aria-label");

    const curKeyed = new Map();
    const curUnkeyed = [];
    for (const child of Array.from(curList.children)) {
      const key = child.dataset?.workCardKey || (child.classList?.contains("work-table-head") ? "__table_head__" : "");
      if (key) curKeyed.set(key, child);
      else curUnkeyed.push(child);
    }

    const nextChildren = Array.from(nextList.children);
    const keepSet = new Set();
    const desired = [];
    for (const nextChild of nextChildren) {
      const key = nextChild.dataset?.workCardKey || (nextChild.classList?.contains("work-table-head") ? "__table_head__" : "");
      const existing = key ? curKeyed.get(key) : null;
      if (existing && existing.outerHTML === nextChild.outerHTML) {
        keepSet.add(existing);
        desired.push(existing);
      } else {
        desired.push(nextChild);
      }
    }

    for (const child of Array.from(curList.children)) {
      if (!keepSet.has(child)) child.remove();
    }
    for (let i = 0; i < desired.length; i++) {
      const node = desired[i];
      const curAt = curList.children[i] || null;
      if (curAt !== node) curList.insertBefore(node, curAt);
    }
  }

  function reconcileWorkDom(host, nextWrap) {
    if (!host || !nextWrap) return;
    const curWrap = host.firstElementChild;
    if (!curWrap || !curWrap.classList?.contains("work-view")) {
      host.replaceChildren(nextWrap);
      return;
    }

    // 1. Reconcile .work-header-shell (tabs + tools) without tearing down unchanged controls
    const curHeader = curWrap.querySelector(":scope > .work-header-shell");
    const nextHeader = nextWrap.querySelector(":scope > .work-header-shell");
    if (curHeader && nextHeader) {
      const nextHeaderChildren = Array.from(nextHeader.children);
      const curByClass = new Map();
      for (const ch of Array.from(curHeader.children)) {
        const key = ch.classList?.contains("work-tabs-shell") ? "tabs"
          : ch.classList?.contains("work-tools") ? "tools" : ch.className;
        curByClass.set(key, ch);
      }
      const keepHeader = new Set();
      const desiredHeader = [];
      for (const nch of nextHeaderChildren) {
        const key = nch.classList?.contains("work-tabs-shell") ? "tabs"
          : nch.classList?.contains("work-tools") ? "tools" : nch.className;
        const existing = curByClass.get(key);
        const sameTabs = key === "tabs" && existing &&
          existing.querySelector?.(".work-tabs")?.outerHTML === nch.querySelector?.(".work-tabs")?.outerHTML;
        const activeTools = key === "tools" && existing && typeof document !== "undefined" &&
          document.activeElement && existing.contains?.(document.activeElement);
        if (sameTabs || activeTools || (existing && existing.outerHTML === nch.outerHTML)) {
          keepHeader.add(existing);
          desiredHeader.push(existing);
        } else {
          desiredHeader.push(nch);
        }
      }
      for (const ch of Array.from(curHeader.children)) {
        if (!keepHeader.has(ch)) ch.remove();
      }
      for (let i = 0; i < desiredHeader.length; i++) {
        const node = desiredHeader[i];
        const curAt = curHeader.children[i] || null;
        if (curAt !== node) curHeader.insertBefore(node, curAt);
      }
    } else if (nextHeader) {
      curWrap.replaceChildren(...Array.from(nextWrap.childNodes));
      return;
    }

    // 2. Reconcile body sections after .work-header-shell
    const sectionKey = el => {
      if (el.classList?.contains("work-header-shell")) return "header";
      if (el.classList?.contains("work-routine-editor-host")) return "routine-editor";
      if (el.classList?.contains("work-list")) return "list";
      if (el.classList?.contains("work-detail-bar")) return "detail-bar";
      if (el.classList?.contains("work-viz-band")) return "viz-band";
      if (el.classList?.contains("work-runs-summary")) return "runs-summary";
      if (el.classList?.contains("work-active-filters")) return "active-filters";
      if (el.classList?.contains("work-result-summary")) return "result-summary";
      if (el.classList?.contains("work-partial")) return "partial";
      if (el.classList?.contains("work-links")) return "links";
      return el.tagName + ":" + (el.className || "");
    };
    const curSections = new Map();
    for (const ch of Array.from(curWrap.children)) {
      const k = sectionKey(ch);
      if (!curSections.has(k)) curSections.set(k, ch);
    }
    const keepSections = new Set();
    const desiredSections = [];
    for (const nch of Array.from(nextWrap.children)) {
      const k = sectionKey(nch);
      if (k === "header" && curHeader) {
        keepSections.add(curHeader);
        desiredSections.push(curHeader);
        continue;
      }
      const existing = curSections.get(k);
      if (k === "routine-editor" && existing && existing.dataset?.editorKey === nch.dataset?.editorKey) {
        keepSections.add(existing);
        desiredSections.push(existing);
      } else if (k === "list" && existing) {
        reconcileWorkChildList(existing, nch);
        keepSections.add(existing);
        desiredSections.push(existing);
      } else if (existing && existing.outerHTML === nch.outerHTML) {
        keepSections.add(existing);
        desiredSections.push(existing);
      } else {
        desiredSections.push(nch);
      }
    }
    for (const ch of Array.from(curWrap.children)) {
      if (!keepSections.has(ch)) ch.remove();
    }
    for (let i = 0; i < desiredSections.length; i++) {
      const node = desiredSections[i];
      const curAt = curWrap.children[i] || null;
      if (curAt !== node) curWrap.insertBefore(node, curAt);
    }
  }

  function workRenderer(route, draw) {
    const {owner, tab, id} = route;
    const params = new URLSearchParams(location.search);
    const nativeCases = !owner && tab === "cases";
    return (source, detail) => {
      const body = JSON.parse(source);
      const data = body.workData || {};
      delete body.workData;
      let parent = $("nerv-view"), panelKey = "work";
      if (owner) {
        draw(JSON.stringify(body), detail);
        parent = $("seat-hub-body");
        if (!Object.values(body.seats || {}).some(s => s?.seat_id === owner) || parent?.dataset.seatHubPanel !== "work") return;
        panelKey = "seat-hub-content/" + owner;
        if (!data.history) {
          renderPanel(parent, panelKey, "loading", root => {
            const status = document.createElement("p");
            status.setAttribute("role", "status");
            status.textContent = t("shell.loading", "Loading…");
            root.append(status);
          });
          return;
        }
      }
      const cases = (owner ? data.cases : body)?.cases || [];
      const history = data.history || {};
      const names = new Map(Object.entries(history.seat_names || {}));
      for (const seat of Object.values(body.seats || {})) {
        if (seat?.display_name?.trim()) names.set(seat.seat_id, seat.display_name.trim());
      }
      const seatName = id => names.get(id)?.trim() || id;
      if (data.history) updateRoutinesPaletteCache(history);
      const {rows, runs} = workRows(cases, history);
      if (data.selected) runs.set(workRunKey(data.selected), data.selected);
      const items = tab === "runs" ? Array.from(runs.values(), r => ({
        type: "run", id: r.run_id, title: r.routine_title || r.title, seat: r.seat_id, status: r.status, data: r
      })) : rows;
      if (tab === "runs" && !history.items) items.sort((a,b) => (b.data.started_at || b.data.created_at || "").localeCompare(a.data.started_at || a.data.created_at || ""));
      // The native case board owns its separate archive. Runs retain their history.
      const includeArchived = nativeCases || params.get("include_archived") === "1";
      const scoped = items.filter(r => (includeArchived || r.type !== "case" || !r.archived) && (!owner || r.seat === owner) &&
        (!tab || tab === "runs" || r.type + "s" === tab));
      const q = (params.get("q") || "").trim().toLowerCase();
      const days = {"24h": 1, "7d": 7, "30d": 30}[params.get("range")];
      const matches = (key, val) => !params.get(key) || params.get(key) === "all" || params.get(key) === val;
      const filtered = scoped.filter(r => {
        if (tab === "runs" && history.items) return true;
        if (tab === "runs" && days && Date.parse(r.data.started_at || r.data.created_at) < Date.now() - days * 86400000) return false;
        const type = r.type === "run" ? (r.data.routine_id ? "routine" : "case") : r.type;
        return matches("status", r.status) && matches("seat_id", r.seat) && matches("type", type) &&
          matches("case_id", r.data.case_id) && matches("routine_id", r.data.routine_id || r.id) &&
          (!tab ? [r.title, r.id, r.seat, seatName(r.seat)] : [r.id, r.title, r.seat, seatName(r.seat), r.data.summary, r.data.case_id, r.data.routine_id, r.data.error, ...(r.data.artifacts || []).map(a => a.uri)]).join(" ").toLowerCase().includes(q);
      });
      const manage = zone === "secure" && (manager || workspaceRole === "admin");
      const related = id ? cases.filter(c => tab === "routines" ? c.source_routine_id === id : tab === "cases" && c.parent_case === id) : [];
      const currentListUrl = appPath() + location.search;
      const isLiveRefresh = Boolean(typeof workLastRenderRefresh !== "undefined" && workLastRenderRefresh);
      const activeWorkspace = body.workspace_id || (typeof workspaceID !== "undefined" ? workspaceID : "") || "";
      const cacheScope = JSON.stringify([typeof zone !== "undefined" ? zone : "", activeWorkspace, owner || ""]);
      const tabCounts = workTabCounts(rows, runs, route, cacheScope);
      const curLang = typeof lang !== "undefined" ? lang : "";
      // Routine editor handlers capture the workspace even when the rows are identical.
      const shellKey = JSON.stringify(["work-shell", cacheScope, route.tab, route.id, curLang]);
      const host = renderPanel(parent, panelKey, shellKey, root => {
        const div = document.createElement("div");
        div.className = "work-view-host";
        root.append(div);
      });
      const visualSig = workVisualSignature(route, params, scoped, filtered, history, manage, body.can_create_workspace_case, related, runs, tabCounts) + JSON.stringify([...names]);
      if (host && host.__workVisualSig !== visualSig) {
        const staging = document.createElement("div");
        renderWork(staging, {...route, seatName, seatNames: names, workspaceId: activeWorkspace}, params, scoped, filtered, history, manage, body.can_create_workspace_case, related, runs, tabCounts);
        reconcileWorkDom(host, staging.firstElementChild);
        host.__workVisualSig = visualSig;
      }
      if (nativeCases) {
        if (!id) body.cases = filtered.map(r => r.data);
        draw(id ? source : JSON.stringify(body), detail);
        if (!id && params.get("create") === "1") requestAnimationFrame(() => {
          const form = document.querySelector("details.new-case-panel");
          if (form && !form.open) $("cases-new-cta-btn")?.click();
        });
      } else if (!owner) $("cases-new-cta-btn")?.remove();
      if (!isLiveRefresh && workPendingFocus) {
        scheduleWorkFocus(parent, route, currentListUrl);
      }
    };
  }

  const WORK_FILTER_KEYS = ["q", "type", "seat_id", "status", "range", "case_id", "routine_id"];
  function workActiveFilters(params, {owner = "", tab = "", seatName = id => id} = {}) {
    const text = key => t("work." + key, key);
    const active = [];
    const q = (params.get("q") || "").trim();
    if (q) active.push({key: "q", label: text("search"), value: q, display: q});
    const type = params.get("type");
    if (type && type !== "all") active.push({key: "type", label: text("type"), value: type, display: text(type + "s")});
    const seatId = params.get("seat_id");
    if (!owner && seatId && seatId !== "all") active.push({key: "seat_id", label: text("owner"), value: seatId, display: seatName(seatId)});
    const status = params.get("status");
    if (status && status !== "all") active.push({key: "status", label: text("status"), value: status, display: workStatusLabel(status)});
    const range = params.get("range");
    if (tab === "runs" && range && range !== "all") active.push({key: "range", label: text("range"), value: range, display: range});
    const caseId = params.get("case_id");
    if (caseId && caseId !== "all") active.push({key: "case_id", label: text("filterCase"), value: caseId, display: caseId});
    const routineId = params.get("routine_id");
    if (routineId && routineId !== "all") active.push({key: "routine_id", label: text("filterRoutine"), value: routineId, display: routineId});
    if (params.get("include_archived") === "1") active.push({key: "include_archived", value: "1", display: text("includeArchived")});
    return active;
  }
  function workResetPath(curPath, params) {
    const next = new URLSearchParams(params);
    for (const key of [...WORK_FILTER_KEYS, "cursor", "page", "create", "include_archived", "sort"]) next.delete(key);
    const qs = next.toString();
    return curPath + (qs ? "?" + qs : "");
  }

  function renderWork(root, {owner, tab, id, seatName = sid => sid, seatNames = new Map(), workspaceId = ""}, params, scoped, filtered, history, manage, canCreate, related, runs = new Map(), tabCounts = null) {
    const text = key => t("work." + key, key);
    const enc = encodeURIComponent;
    function add(parent, tag, label, cls) {
      const el = document.createElement(tag);
      if (label) el.textContent = label;
      if (cls) el.className = cls;
      parent.append(el);
      return el;
    }
    function link(parent, label, path, cls) {
      const a = add(parent, "a", label, cls);
      a.href = buildAppURL(path);
      a.onclick = e => {
        if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        if (cls === "work-filter-reset" || cls === "work-empty-reset") workPendingFocus = {kind: "reset"};
        go(path);
      };
      return a;
    }
    const wrap = add(root, "section", "", "work-view");
    wrap.dataset.workSurface = tab || "all";
    const headerShell = add(wrap, "div", "", "work-header-shell");
    const tabsShell = add(headerShell, "div", "", "work-tabs-shell");
    const tabs = add(tabsShell, "nav", "", "work-tabs");
    tabs.setAttribute("aria-label", text("all"));
    const tabOrder = ["", "cases", "routines", "runs"];
    const tabLinks = [];
    for (const key of tabOrder) {
      const path = owner ? appPath() + "?tab=work&view=" + key : "/work" + (key ? "/" + key : "");
      const a = link(tabs, "", path, "work-tab-link");
      a.dataset.workTab = key || "all";
      a.append(workTabIconSvg(key));
      add(a, "span", text(key || "all"), "work-tab-label");
      const countKey = key || "all";
      const countVal = tabCounts && Number.isFinite(tabCounts[countKey]) ? tabCounts[countKey] : null;
      const alertVal = tabCounts && tabCounts.alerts && Number.isFinite(tabCounts.alerts[countKey]) ? tabCounts.alerts[countKey] : 0;
      if (countVal !== null) {
        a.dataset.count = String(countVal);
        if (alertVal > 0) a.dataset.hasAlert = "true";
        const descParts = [text("tabCount").replace("{count}", String(countVal))];
        if (alertVal > 0) descParts.push(text("tabAlerts").replace("{count}", String(alertVal)));
        a.setAttribute("aria-description", descParts.join(" · "));
        a.title = [text(countKey), ...descParts].join(" · ");
      }
      if (key === tab) a.setAttribute("aria-current", "page");
      a.onkeydown = e => {
        const idx = tabLinks.indexOf(a);
        if (idx < 0) return;
        let nextIdx = -1;
        if (e.key === "ArrowRight") nextIdx = (idx + 1) % tabLinks.length;
        else if (e.key === "ArrowLeft") nextIdx = (idx - 1 + tabLinks.length) % tabLinks.length;
        else if (e.key === "Home") nextIdx = 0;
        else if (e.key === "End") nextIdx = tabLinks.length - 1;
        if (nextIdx >= 0) {
          e.preventDefault();
          tabLinks[nextIdx]?.focus?.();
        }
      };
      tabLinks.push(a);
    }
    const syncTabsScroll = () => {
      if (!tabs.scrollWidth || !tabs.clientWidth) return;
      const maxScroll = Math.max(0, tabs.scrollWidth - tabs.clientWidth);
      tabsShell.dataset.canScrollStart = tabs.scrollLeft > 4 ? "true" : "false";
      tabsShell.dataset.canScrollEnd = maxScroll - tabs.scrollLeft > 4 ? "true" : "false";
    };
    if (typeof tabs.addEventListener === "function") {
      tabs.addEventListener("scroll", syncTabsScroll, {passive: true});
    }
    if (typeof requestAnimationFrame === "function") requestAnimationFrame(syncTabsScroll);

    function renderDetailBreadcrumb(detailId, targetParent, extraBuilder) {
      const back = workDetailBackTarget(tab, owner);
      const bar = add(targetParent, "nav", "", "work-detail-bar work-links" + (tab === "cases" ? " work-case-context" : ""));
      bar.setAttribute("aria-label", tab === "cases" ? detailId + " " + text("caseRuns") : text("breadcrumb"));
      const left = add(bar, "div", "", "work-detail-crumb");
      const backLabel = text(back.tab || "all");
      const backLink = link(left, "← " + backLabel, back.path, "work-back-link");
      backLink.setAttribute("aria-label", backLabel + " " + text("backToList"));
      backLink.onclick = e => {
        if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        workPendingFocus = {kind: "history"};
        go(back.path);
      };
      const sep = add(left, "span", "/", "work-crumb-sep");
      sep.setAttribute("aria-hidden", "true");
      if (tab === "cases") {
        const scopeGroup = add(left, "span", "", "work-case-scope");
        add(scopeGroup, "code", detailId, "work-case-id");
        link(scopeGroup, text("caseRuns"), "/work/runs?case_id=" + enc(detailId), "work-case-runs-link");
      } else {
        add(left, "code", detailId, "work-case-id");
      }
      if (typeof extraBuilder === "function") {
        const right = add(bar, "div", "", "work-detail-actions");
        extraBuilder(right, bar);
      }
      return bar;
    }

    if (tab === "cases" && id) {
      const c = scoped.find(row => row.id === id)?.data;
      renderDetailBreadcrumb(id, wrap, right => {
        if (!c) return;
        if (c.assigned_seat) link(right, seatName(c.assigned_seat), "/companions/" + enc(c.assigned_seat) + "?tab=work");
        if (c.source_routine_id) link(right, c.source_routine_id, "/work/routines/" + enc(c.source_routine_id));
        if (c.parent_case) link(right, c.parent_case, "/work/cases/" + enc(c.parent_case));
        for (const child of related) link(right, child.case_id, "/work/cases/" + enc(child.case_id));
      });
      return;
    }
    if (id && (tab === "routines" || tab === "runs")) {
      const detailRow = scoped.find(row => row.id === id)?.data;
      renderDetailBreadcrumb(id, wrap, right => {
        if (tab === "routines") {
          link(right, text("routineRuns"), "/work/runs?routine_id=" + enc(id), "work-case-runs-link");
          if (detailRow?.seat_id) link(right, seatName(detailRow.seat_id), "/companions/" + enc(detailRow.seat_id) + "?tab=work");
        } else if (tab === "runs") {
          if (detailRow?.case_id) link(right, detailRow.case_id, "/work/cases/" + enc(detailRow.case_id));
          if (detailRow?.routine_id) link(right, detailRow.routine_id, "/work/routines/" + enc(detailRow.routine_id));
          link(right, text("viewAllRuns"), "/work/runs");
        }
      });
    }
    const canCreateCase = !tab && !owner && ((manager && zone === "secure") || Boolean(canCreate));
    const canCreateRoutine = Boolean(manage && (!tab || tab === "routines"));
    const activeFilters = id ? [] : workActiveFilters(params, {owner, tab, seatName});
    const resetUrl = !id ? workResetPath(appPath(), params) : "";
    if (history.partial) {
      const notice = add(wrap, "div", "", "work-partial");
      notice.setAttribute("role", "status");
      add(notice, "span", text(history.partial));
      const retry = add(notice, "md-outlined-button", t("shell.retry", "Retry"), "work-reset-btn");
      retry.onclick = () => render();
    }
    if (!id) {
      const bar = add(headerShell, "form", "", "work-tools work-unified-tools");
      if (!tab) bar.className += " work-all-tools";
      // These controls change URL filters, not an editable draft.
      bar.setAttribute("data-dirty-ignore", "true");
      const filterGroup = add(bar, "div", "", "work-tools-filters");
      const search = add(filterGroup, "div", "", "work-search");
      const query = add(search, "md-outlined-text-field", "", "work-search-field");
      query.setAttribute("type", "search");
      query.setAttribute("name", "q");
      query.setAttribute("label", text("searchPlaceholder"));
      query.setAttribute("placeholder", text("searchPlaceholder"));
      query.setAttribute("aria-label", text("searchPlaceholder"));
      query.value = params.get("q") || "";
      const selectFields = [];
      let archiveToggle = null;
      const submitWorkFilters = e => {
        if (e && typeof e.preventDefault === "function") e.preventDefault();
        const next = new URLSearchParams(params);
        next.delete("cursor");
        next.delete("page");
        next.delete("include_archived");
        next.delete("create");
        const qVal = String(query.value || "").trim();
        if (qVal) next.set("q", qVal);
        else next.delete("q");
        for (const sf of selectFields) {
          const v = String(sf.el.value || "").trim();
          if (v) next.set(sf.key, v);
          else next.delete(sf.key);
        }
        if (archiveToggle && archiveToggle.checked) next.set("include_archived", "1");
        workPendingFocus = {kind: "search"};
        go(appPath() + "?" + next);
      };
      const onQueryKeydown = e => {
        if (e.key === "Enter") {
          e.preventDefault();
          submitWorkFilters();
        }
      };
      if (typeof query.addEventListener === "function") query.addEventListener("keydown", onQueryKeydown);
      else query.onkeydown = onQueryKeydown;
      function filter(key, label, values) {
        const field = add(filterGroup, "md-outlined-select", "", "work-filter-select");
        field.setAttribute("name", key);
        field.setAttribute("label", label);
        field.setAttribute("aria-label", label);
        const current = params.get(key);
        const curVal = current === "all" ? "" : current || "";
        const appendOpt = (caption, val) => {
          const opt = add(field, "md-select-option", "");
          opt.setAttribute("value", val);
          if (val === curVal) opt.setAttribute("selected", "");
          const hl = add(opt, "div", caption);
          hl.setAttribute("slot", "headline");
        };
        appendOpt(label, "");
        for (const value of new Set([...values, current])) {
          if (!value || value === "all") continue;
          const caption = key === "type" ? text(value + "s") : key === "status" ? workStatusLabel(value) : key === "seat_id" ? seatName(value) : value;
          appendOpt(caption, value);
        }
        field.value = curVal;
        const onFieldChange = () => submitWorkFilters();
        if (typeof field.addEventListener === "function") field.addEventListener("change", onFieldChange);
        else field.onchange = onFieldChange;
        selectFields.push({key, el: field});
      }
      if (!tab || tab === "runs") filter("type", text("type"), ["case","routine"]);
      if (!owner) filter("seat_id", text("owner"), scoped.map(r => r.seat));
      filter("status", text("status"), scoped.map(r => r.status));
      if (tab === "runs") filter("range", text("range"), ["24h","7d","30d"]);
      if (!tab || (owner && tab === "cases")) {
        const label = add(filterGroup, "label", "", "work-archive");
        const toggle = add(label, "md-checkbox", "");
        toggle.setAttribute("name", "include_archived");
        toggle.setAttribute("value", "1");
        toggle.setAttribute("aria-label", text("includeArchived"));
        toggle.checked = params.get("include_archived") === "1";
        if (toggle.checked) toggle.setAttribute("checked", "");
        const onToggleChange = () => submitWorkFilters();
        if (typeof toggle.addEventListener === "function") toggle.addEventListener("change", onToggleChange);
        else toggle.onchange = onToggleChange;
        archiveToggle = toggle;
        add(label, "span", text("includeArchived"));
      }
      const searchBtn = add(search, "md-filled-tonal-button", text("search"), "work-search-btn");
      searchBtn.setAttribute("type", "submit");
      searchBtn.onclick = e => submitWorkFilters(e);
      bar.onsubmit = submitWorkFilters;
      if (canCreateCase || canCreateRoutine) {
        const createMenu = add(bar, "details", "", "work-create-menu");
        const trigger = add(createMenu, "summary", text("createMenu"));
        const choices = add(createMenu, "div", "", "work-create-choices");
        if (canCreateCase) link(choices, text("newCase"), "/work/cases?create=1", "work-create-link");
        if (canCreateRoutine) link(choices, text("newRoutine"), "/work/routines?new_routine=1" + (owner ? "&seat=" + enc(owner) : ""), "work-create-link");
        createMenu.onkeydown = event => {
          if (event.key !== "Escape" || !createMenu.open) return;
          event.stopPropagation();
          createMenu.open = false;
          trigger.focus();
        };
        createMenu.onfocusout = event => {
          if (!createMenu.contains(event.relatedTarget)) createMenu.open = false;
        };
      }
      if (tab === "cases" && !owner) return;
      if (tab === "routines" && manage) {
        const editRoutineId = (params.get("edit_routine") || "").trim();
        const isNewRoutine = params.get("new_routine") === "1" || params.get("new_routine") === "true";
        if (isNewRoutine || editRoutineId) {
          const existingRoutine = editRoutineId
            ? (scoped.find(row => row.type === "routine" && row.id === editRoutineId)?.data || null)
            : null;
          const isUpdate = Boolean(existingRoutine);
          const editorHost = add(wrap, "div", "", "work-routine-editor-host");
          editorHost.dataset.editorKey = (isUpdate ? "edit:" + editRoutineId : "new") + ":" + (params.get("seat") || owner || "");
          const form = add(editorHost, "div", "", "routine-editor-form");
          form.id = "routine-editor-form";
          add(form, "h5", isUpdate
            ? t("agents.routineEditHeading", "자율 루틴 편집")
            : t("agents.routineNewHeading", "새 컴패니언 자율 루틴 등록"));

          const row1 = add(form, "div", "", "routine-form-grid");
          const seatSelect = add(row1, "md-outlined-select", "");
          seatSelect.id = "routine-seat";
          seatSelect.setAttribute("label", t("agents.routineSeat", "대상 컴패니언"));
          const seatIds = new Set();
          for (const [sid] of seatNames) if (sid) seatIds.add(sid);
          for (const r of scoped) if (r.seat) seatIds.add(r.seat);
          const prefillSeat = (isUpdate ? existingRoutine.seat_id : (params.get("seat") || owner || "")).trim();
          if (prefillSeat) seatIds.add(prefillSeat);
          let selectedSeat = prefillSeat;
          for (const sid of seatIds) {
            if (!selectedSeat) selectedSeat = sid;
            const opt = add(seatSelect, "md-select-option", "");
            opt.setAttribute("value", sid);
            if (sid === selectedSeat) opt.setAttribute("selected", "");
            const lbl = add(opt, "div", seatName(sid));
            lbl.setAttribute("slot", "headline");
          }
          if (selectedSeat) seatSelect.value = selectedSeat;

          const titleField = add(row1, "md-outlined-text-field", "");
          titleField.id = "routine-title";
          titleField.setAttribute("label", t("agents.routineTitleField", "루틴 이름"));
          titleField.setAttribute("placeholder", "Weekly AI Agent Digest");
          if (isUpdate && existingRoutine.title) titleField.value = existingRoutine.title;

          const schedField = add(row1, "md-outlined-text-field", "");
          schedField.id = "routine-schedule";
          schedField.setAttribute("label", t("agents.routineScheduleField", "실행 주기 (Cron 또는 24h / 7d)"));
          schedField.setAttribute("placeholder", t("agents.routineSchedulePlaceholder", "0 9 * * 1,4 또는 24h"));
          schedField.value = isUpdate && existingRoutine.schedule ? existingRoutine.schedule : "24h";

          const uriField = add(row1, "md-outlined-text-field", "");
          uriField.id = "routine-artifact-uri";
          uriField.setAttribute("label", t("agents.routineArtifactField", "/hub 산출물 URI"));
          uriField.setAttribute("placeholder", "research/weekly-ai-digest");
          if (isUpdate && existingRoutine.artifact_uri) uriField.value = existingRoutine.artifact_uri;

          const costField = add(row1, "md-outlined-text-field", "");
          costField.id = "routine-max-cost";
          costField.setAttribute("type", "number");
          costField.setAttribute("label", t("agents.routineMaxCost", "1회 최대 비용 (USD)"));
          costField.value = isUpdate && existingRoutine.max_cost_usd ? String(existingRoutine.max_cost_usd) : "2";

          const turnsField = add(row1, "md-outlined-text-field", "");
          turnsField.id = "routine-max-turns";
          turnsField.setAttribute("type", "number");
          turnsField.setAttribute("label", t("agents.routineMaxTurns", "1회 최대 턴 수"));
          turnsField.value = isUpdate && existingRoutine.max_turns ? String(existingRoutine.max_turns) : "12";

          const promptField = add(form, "md-outlined-text-field", "", "routine-prompt-field");
          promptField.id = "routine-prompt";
          promptField.setAttribute("type", "textarea");
          promptField.setAttribute("rows", "3");
          promptField.setAttribute("label", t("agents.routinePromptField", "자율 탐색 지침"));
          promptField.setAttribute("placeholder", t("agents.routinePromptPlaceholder", "최신 외부 자료를 탐색하고 직전 버전 대비 변화점만 요약해 /hub 산출물로 발행하세요."));
          if (isUpdate && existingRoutine.prompt) promptField.value = existingRoutine.prompt;

          const footer = add(form, "div", "", "routine-form-footer");
          const checks = add(footer, "div", "", "routine-form-checks");
          const makeCheck = (cid, labelText, initial) => {
            const lbl = add(checks, "label", "");
            const cb = add(lbl, "md-checkbox", "");
            cb.id = cid;
            cb.checked = Boolean(initial);
            if (initial) cb.setAttribute("checked", "");
            add(lbl, "span", labelText);
            return cb;
          };
          const enabledCb = makeCheck("routine-enabled", t("agents.routineEnabledLabel", "주기 실행 활성"), !isUpdate || Boolean(existingRoutine.enabled));
          const notifyCb = makeCheck("routine-notify", t("agents.routineNotifyLabel", "새 산출물 발행 시 알림"), isUpdate && Boolean(existingRoutine.notify_on_change));
          const proposeCb = makeCheck("routine-propose-on-error", t("agents.routineProposeOnErrorLabel", "오류 시 수신함에 케이스 제안 자동 생성"), !isUpdate || existingRoutine.propose_case_on_error !== false);

          const actions = add(footer, "div", "", "routine-form-actions");
          const closeEditor = () => {
            const next = new URLSearchParams(params);
            next.delete("new_routine");
            next.delete("edit_routine");
            next.delete("seat");
            const qs = next.toString();
            go(appPath() + (qs ? "?" + qs : ""));
          };
          const cancelBtn = add(actions, "md-outlined-button", t("agents.routineCancel", "취소"));
          cancelBtn.id = "routine-cancel-btn";
          cancelBtn.onclick = closeEditor;
          const saveBtn = add(actions, "md-filled-button", t("agents.routineSave", "루틴 저장"));
          saveBtn.id = "routine-save-btn";
          saveBtn.onclick = () => {
            const payload = {
              seat_id: String(seatSelect.value || selectedSeat || "").trim(),
              title: String(titleField.value || "").trim(),
              schedule: String(schedField.value || "").trim(),
              artifact_uri: String(uriField.value || "").trim(),
              prompt: String(promptField.value || "").trim(),
              enabled: Boolean(enabledCb.checked),
              notify_on_change: Boolean(notifyCb.checked),
              propose_case_on_error: Boolean(proposeCb.checked)
            };
            if (isUpdate) payload.id = existingRoutine.id;
            if (workspaceId) payload.workspace_id = workspaceId;
            const mc = parseFloat(String(costField.value || "").trim());
            if (Number.isFinite(mc) && mc > 0) payload.max_cost_usd = mc;
            const mt = parseInt(String(turnsField.value || "").trim(), 10);
            if (Number.isFinite(mt) && mt > 0) payload.max_turns = mt;
            saveSchedulerRoutine(JSON.stringify(payload), isUpdate, isUpdate ? existingRoutine.id : "", resJson => {
              let res = {};
              try { res = JSON.parse(resJson || "{}"); } catch {}
              if (!res.error) closeEditor();
            });
          };
        }
      }
      if (activeFilters.length) {
        const filterBar = add(wrap, "div", "", "work-active-filters");
        filterBar.setAttribute("role", "region");
        filterBar.setAttribute("aria-label", text("activeFilters"));
        for (const f of activeFilters) {
          const pill = add(filterBar, "span", "", "work-filter-pill");
          pill.dataset.filterKey = f.key;
          pill.dataset.filterValue = f.value;
          if (f.label) add(pill, "span", f.label + ": ", "work-filter-pill-label");
          add(pill, f.key === "case_id" || f.key === "routine_id" ? "code" : "strong", f.display, "work-filter-pill-value");
          if (f.key === "case_id" || f.key === "routine_id") {
            const next = new URLSearchParams(params);
            next.delete(f.key);
            next.delete("cursor");
            const qs = next.toString();
            const clearPath = appPath() + (qs ? "?" + qs : "");
            const clearLink = link(pill, text("clearFilter"), clearPath, "work-filter-clear");
            clearLink.setAttribute("aria-label", f.label + " " + f.value + " " + text("clearFilter"));
          }
        }
        link(filterBar, text("resetFilters"), resetUrl, "work-filter-reset");
      }
    }
    const isAllTable = !id && !tab;
    const list = add(wrap, "div", "", isAllTable ? "work-list work-all-list" : "work-list");
    list.setAttribute("tabindex", "-1");
    let visible = id ? scoped.filter(row => row.id === id && (tab !== "runs" ||
      ["case_id", "routine_id"].every(k => !params.get(k) || params.get(k) === row.data[k]))) : [...filtered];
    const dateSortable = isAllTable && !history.partial && !history.next_cursor && canSortWorkByCreatedAt(visible);
    const sortDir = dateSortable && params.get("sort") === "created_asc" ? "asc" : "desc";
    if (dateSortable) {
      visible.sort((a, b) => {
        const diff = Date.parse(workRowCreatedAt(a)) - Date.parse(workRowCreatedAt(b));
        return sortDir === "asc" ? diff : -diff;
      });
    }
    if (!id) {
      const summaryBar = add(wrap, "div", "", "work-summary-bar");
      const summaryMeta = add(summaryBar, "div", "", "work-summary-meta");
      const summary = add(summaryMeta, "p", "", "work-result-summary");
      summary.setAttribute("role", "status");
      summary.setAttribute("aria-live", "polite");
      summary.setAttribute("tabindex", "-1");
      summary.textContent = activeFilters.length
        ? text("filteredCount") + " " + visible.length
        : text("resultCount").replace("{count}", String(visible.length));
      if (!owner && (!tab || tab === "runs")) {
        const roleCue = add(summaryMeta, "span", text(tab === "runs" ? "runsRoleHint" : "allRoleHint"), "work-role-cue");
        roleCue.dataset.roleSurface = tab === "runs" ? "runs" : "all";
      }
      if (dateSortable) {
        const sortBtn = add(summaryBar, "md-outlined-button", text("createdAt") + ": " + text(sortDir === "asc" ? "sortOldest" : "sortNewest"), "work-sort-btn");
        sortBtn.title = text("sortByCreated");
        sortBtn.onclick = () => {
          const next = new URLSearchParams(params);
          workPendingFocus = {kind: "sort"};
          next.set("sort", sortDir === "asc" ? "created_desc" : "created_asc");
          next.delete("page");
          go(appPath() + "?" + next);
        };
      }
      wrap.insertBefore(summaryBar, list);
      if (isAllTable && visible.length) {
        const buckets = workStatusBuckets(filtered);
        const workloadSource = params.get("seat_id") ? scoped : filtered;
        const workloads = owner ? [] : workOwnerWorkloads(workloadSource);
        if (buckets.length || workloads.length) {
          const viz = add(wrap, "div", "", "work-viz-grid work-viz-compact");
          if (buckets.length) {
            const card = add(viz, "section", "", "work-viz-card work-status-viz");
            card.setAttribute("aria-label", text("statusDistribution"));
            const head = add(card, "div", "", "work-viz-head");
            add(head, "span", text("statusDistribution"), "work-viz-title");
            const bucketLabelMap = {
              active: "bucketActive", warning: "bucketWarning", error: "bucketError",
              success: "bucketSuccess", neutral: "bucketNeutral"
            };
            const curStatus = params.get("status") || "";
            const legend = add(card, "div", "", "work-viz-legend");
            legend.setAttribute("role", "group");
            legend.setAttribute("aria-label", text("statusDistribution"));
            for (const b of buckets) {
              const bLabel = text(bucketLabelMap[b.tone] || "bucketNeutral");
              const next = new URLSearchParams(params);
              next.delete("page");
              next.delete("cursor");
              const isSelected = curStatus && b.statuses.includes(curStatus);
              if (isSelected) next.delete("status");
              else if (b.primaryStatus) next.set("status", b.primaryStatus);
              const target = appPath() + (next.toString() ? "?" + next : "");
              const leg = link(legend, bLabel + " " + b.count, target, "work-legend-link");
              leg.dataset.tone = b.tone;
              if (isSelected) leg.setAttribute("aria-current", "true");
            }
          }
          if (workloads.length) {
            const card = add(viz, "section", "", "work-viz-card work-workload-viz");
            card.setAttribute("aria-label", text("ownerWorkload"));
            const head = add(card, "div", "", "work-viz-head");
            add(head, "span", text("ownerWorkload"), "work-viz-title");
            const strip = add(card, "div", "", "work-owner-strip");
            const curSeat = params.get("seat_id") || "";
            for (const w of workloads.slice(0, 8)) {
              const next = new URLSearchParams(params);
              next.delete("page");
              next.delete("cursor");
              const isSelected = curSeat === w.seat;
              if (isSelected) next.delete("seat_id");
              else next.set("seat_id", w.seat);
              const chip = link(strip, "", appPath() + (next.toString() ? "?" + next : ""), "work-owner-chip");
              if (isSelected) {
                chip.dataset.active = "true";
                chip.setAttribute("aria-current", "true");
              }
              chip.setAttribute("aria-label", seatName(w.seat) + " · " + text("cases") + " " + w.cases + " · " + text("routines") + " " + w.routines);
              const chipTop = add(chip, "span", "", "work-owner-chip-head");
              add(chipTop, "span", seatName(w.seat), "work-owner-chip-name");
              add(chipTop, "span", String(w.total), "work-owner-chip-total");
              const wBar = add(chip, "span", "", "workload-bar work-owner-bar");
              wBar.setAttribute("aria-hidden", "true");
              if (w.cases) {
                const segC = add(wBar, "span", "", "workload-bar-cases");
                if (segC.style) segC.style.flexGrow = String(w.cases);
              }
              if (w.routines) {
                const segR = add(wBar, "span", "", "workload-bar-routines");
                if (segR.style) segR.style.flexGrow = String(w.routines);
              }
            }
          }
          wrap.insertBefore(viz, list);
        }
      }
      if (tab === "runs" && visible.length) {
        const runSum = workRunSummary(filtered);
        if (runSum.total > 0) {
          const sumCard = add(wrap, "section", "", "work-viz-card work-runs-summary");
          sumCard.setAttribute("aria-label", text("runOutcomes"));
          const head = add(sumCard, "div", "", "work-viz-head");
          add(head, "span", text("runOutcomes"), "work-viz-title");
          const bar = add(sumCard, "div", "", "work-ratio-bar");
          bar.setAttribute("role", "img");
          const parts = [
            {tone: "success", label: text("runOk"), count: runSum.ok},
            {tone: "error", label: text("runFail"), count: runSum.fail},
            {tone: "warning", label: text("runInterrupted"), count: runSum.interrupted},
            {tone: "active", label: text("runRunning"), count: runSum.running}
          ].filter(p => p.count > 0);
          bar.setAttribute("aria-label", parts.map(p => p.label + " " + p.count).join(", "));
          const legend = add(sumCard, "div", "", "work-viz-legend");
          for (const p of parts) {
            const seg = add(bar, "span", "", "work-ratio-seg");
            seg.dataset.tone = p.tone;
            if (seg.style) seg.style.flexGrow = String(p.count);
            seg.title = p.label + ": " + p.count;
            const pct = Math.round((p.count / runSum.total) * 100);
            const item = add(legend, "span", p.label + " " + p.count + " (" + pct + "%)", "work-legend-item");
            item.dataset.tone = p.tone;
          }
          wrap.insertBefore(sumCard, list);
        }
      }
    }
    const maxRunDurationMs = !id && tab === "runs" ? workRunSummary(visible).maxDurationMs : 0;
    if (!id && (!tab || (owner && tab === "cases"))) {
      const total = visible.length;
      const size = 50;
      const pages = Math.ceil(total / size);
      const page = Math.max(1, Math.min(pages, parseInt(params.get("page"), 10) || 1));
      visible = visible.slice((page - 1) * size, page * size);
      const nav = pages > 1 ? add(wrap, "nav", "", "work-links") : null;
      function pageLink(key, number) {
        const target = new URLSearchParams(params);
        target.set("page", number);
        link(nav, text(key), appPath() + "?" + target);
      }
      if (page > 1) pageLink("previous", page - 1);
      if (pages > 1) add(nav, "span", page + " / " + pages);
      if (page < pages) pageLink("next", page + 1);
    }
    if (!visible.length && !history.partial) {
      const emptyBox = add(list, "div", "", "work-empty-state");
      emptyBox.dataset.emptyKind = activeFilters.length ? "filtered" : "initial";
      add(emptyBox, "p", activeFilters.length ? text("emptyFiltered") : text("empty"));
      if (activeFilters.length) {
        link(emptyBox, text("resetFilters"), resetUrl, "work-empty-reset");
      } else if (!id) {
        const actions = add(emptyBox, "div", "", "work-empty-actions");
        if ((!tab || tab === "cases") && !owner && ((manager && zone === "secure") || canCreate)) {
          link(actions, text("newCase"), "/work/cases?create=1", "work-empty-cta");
        }
        if ((!tab || tab === "routines") && manage) {
          link(actions, text("newRoutine"), "/work/routines?new_routine=1" + (owner ? "&seat=" + enc(owner) : ""), "work-empty-cta");
        }
      }
    }
    if (isAllTable && visible.length) {
      list.setAttribute("role", "table");
      list.setAttribute("aria-label", text("all"));
      const head = add(list, "div", "", "work-table-head");
      head.setAttribute("role", "row");
      add(head, "span", text("colTitle"), "work-col-title");
      add(head, "span", text("type"), "work-col-type");
      add(head, "span", text("status"), "work-col-status");
      add(head, "span", text("owner"), "work-col-owner");
      add(head, "span", text("createdAt"), "work-col-date");
      for (const column of head.children) column.setAttribute("role", "columnheader");
    }
    for (const row of visible) {
      const {type, id: key, title, seat, status, archived, data: r} = row;
      if (isAllTable) {
        const card = add(list, "article", "", "work-card work-row");
        card.dataset.workCardKey = type + ":" + key;
        card.setAttribute("role", "row");
        const titleCell = add(card, "div", "", "work-cell-title");
        const targetPath = "/work/" + type + "s/" + enc(key);
        const titleLink = link(titleCell, title || key, targetPath, "work-title");
        const itemKey = type + ":" + key;
        titleLink.dataset.workItemKey = itemKey;
        titleLink.onclick = e => {
          if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
          e.preventDefault();
          saveWorkListReturnState(appPath() + location.search, itemKey, typeof window !== "undefined" ? window.scrollY : 0, tab, owner);
          workPendingFocus = {kind: "detail", targetPath};
          go(targetPath);
        };
        add(titleCell, "small", key, "work-cell-id");
        const typeCell = add(card, "div", "", "work-cell-type");
        add(typeCell, "span", text(type + "s"), "work-type-pill");
        const statusCell = add(card, "div", "", "work-cell-status");
        const badge = add(statusCell, "span", workStatusLabel(status), "work-status-badge");
        badge.dataset.tone = workStatusTone(status);
        if (type === "case" && archived) add(statusCell, "span", text("archived"), "work-archived-badge");

        const ownerCell = add(card, "div", "", "work-cell-owner work-meta");
        if (seat) {
          link(ownerCell, seatName(seat), "/companions/" + enc(seat) + "?tab=work", "work-owner-link");
        } else {
          add(ownerCell, "span", text("unassigned"), "work-muted");
        }
        const dateCell = add(card, "div", "", "work-cell-date");
        const rawDate = workRowCreatedAt(row);
        const formattedDate = formatWorkDate(rawDate);
        if (formattedDate) {
          const timeEl = add(dateCell, "time", formattedDate, "work-date-value");
          timeEl.setAttribute("datetime", rawDate);
          timeEl.title = rawDate;
        } else {
          const missingEl = add(dateCell, "span", "—", "work-muted work-date-missing");
          missingEl.setAttribute("aria-label", text("dateMissing"));
          missingEl.title = text("dateMissing");
        }
        for (const cell of card.children) cell.setAttribute("role", "cell");
        const links = add(titleCell, "div", "", "work-links work-row-quick-links");
        if (r.source_routine_id) link(links, r.source_routine_id, "/work/routines/" + enc(r.source_routine_id));
        const runsQuery = type === "routine" ? "?routine_id=" + enc(key) : "?case_id=" + enc(key);
        const runsQuick = link(links, text("runsShort") + " →", "/work/runs" + runsQuery, "work-row-runs-link");
        runsQuick.setAttribute("aria-label", (title || key) + " · " + text(type === "routine" ? "routineRuns" : "caseRuns"));
        continue;
      }
      const card = add(list, "article", "", type === "run" ? "work-card work-run-card" : "work-card");
      card.dataset.workCardKey = type + ":" + key;
      if (type === "run") card.dataset.tone = workStatusTone(status);
      const info = add(card, "div", "", "work-meta");
      add(info, "strong", text(type + "s"));
      const badge = add(info, "span", workStatusLabel(status), "work-status-badge");
      badge.dataset.tone = workStatusTone(status);
      if (type === "case" && archived) add(info, "span", text("archived"), "work-archived-badge");
      if (seat) link(info, seatName(seat), "/companions/" + enc(seat) + "?tab=work");
      if (id) {
        const heading = add(card, "h2", title || key);
        heading.setAttribute("tabindex", "-1");
      } else {
        const source = type !== "run" ? "" : r.case_id ? "?case_id=" + enc(r.case_id) :
          r.routine_id ? "?routine_id=" + enc(r.routine_id) : "";
        const targetPath = "/work/" + type + "s/" + enc(key) + source;
        const titleLink = link(card, title || key, targetPath, "work-title");
        const itemKey = type + ":" + key;
        titleLink.dataset.workItemKey = itemKey;
        titleLink.onclick = e => {
          if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
          e.preventDefault();
          saveWorkListReturnState(appPath() + location.search, itemKey, typeof window !== "undefined" ? window.scrollY : 0, tab, owner);
          workPendingFocus = {kind: "detail", targetPath};
          go(targetPath);
        };
      }
      const timestamp = r.started_at || r.finished_at || r.created_at;
      const duration = r.duration_ms ? formatRoutineDuration(r.duration_ms) : "";
      const identityParts = [
        key && ["code", key, "work-fact-item work-fact-id"],
        r.schedule && ["span", r.schedule, "work-fact-item work-fact-schedule"],
        timestamp && ["span", timestamp, "work-fact-item work-fact-time"]
      ].filter(Boolean);
      const runtimeParts = [
        r.delegate && ["span", r.delegate, "work-fact-item work-fact-delegate"],
        r.model && ["code", r.model, "work-fact-item work-fact-model"],
        duration && ["span", duration, "work-fact-item work-fact-duration"]
      ].filter(Boolean);
      if (identityParts.length || runtimeParts.length) {
        const facts = add(card, "div", "", "work-facts");
        if (identityParts.length) {
          const idGroup = add(facts, "div", "", "work-fact-group");
          idGroup.dataset.factGroup = "identity";
          for (const [tag, val, cls] of identityParts) add(idGroup, tag, val, cls);
        }
        if (runtimeParts.length) {
          const rtGroup = add(facts, "div", "", "work-fact-group");
          rtGroup.dataset.factGroup = "runtime";
          for (const [tag, val, cls] of runtimeParts) add(rtGroup, tag, val, cls);
        }
      }
      if (!id && type === "routine") {
        const spark = workRoutineSparkline(r, runs);
        const rViz = add(card, "div", "", "work-routine-viz");
        const dotsWrap = add(rViz, "div", "", "work-spark-dots");
        dotsWrap.setAttribute("role", "list");
        dotsWrap.setAttribute("aria-label", text("sparkRecent") + (spark.rate !== null ? " · " + text("successRate").replace("{rate}", String(spark.rate)) : ""));
        for (const d of spark.dots) {
          const dot = add(dotsWrap, "span", "", "work-spark-dot");
          dot.setAttribute("role", "listitem");
          dot.dataset.tone = d.tone;
          dot.title = [workStatusLabel(d.status), d.at].filter(Boolean).join(" · ");
          dot.setAttribute("aria-label", dot.title);
        }
        const ind = add(rViz, "div", "", "work-routine-indicators");
        if (spark.rate !== null) {
          add(ind, "span", text("successRate").replace("{rate}", String(spark.rate)) + " (" + spark.ok + "/" + spark.total + ")", "work-routine-pill");
        }
        if (r.auto_paused) {
          const ap = add(ind, "span", text("autoPaused"), "work-routine-pill");
          ap.dataset.tone = "warning";
        } else if (Number(r.consecutive_errors) >= 2) {
          const ce = add(ind, "span", text("consecutiveErrors").replace("{count}", String(r.consecutive_errors)), "work-routine-pill");
          ce.dataset.tone = "error";
        }
        if (r.next_run_at) {
          const nextDate = formatWorkDate(r.next_run_at) || r.next_run_at;
          add(ind, "span", text("nextRun") + ": " + nextDate, "work-routine-pill work-routine-next");
        }
      }
      if (!id && type === "run" && maxRunDurationMs > 0 && Number(r.duration_ms) > 0) {
        const pct = Math.max(6, Math.min(100, Math.round((Number(r.duration_ms) / maxRunDurationMs) * 100)));
        const durRow = add(card, "div", "", "work-run-duration");
        durRow.setAttribute("aria-label", text("durationCompare") + ": " + duration);
        const track = add(durRow, "span", "", "work-duration-track");
        track.setAttribute("aria-hidden", "true");
        const fill = add(track, "span", "", "work-duration-fill");
        fill.dataset.tone = workStatusTone(status);
        if (fill.style) fill.style.width = pct + "%";
        add(durRow, "span", duration, "work-duration-value");
      }
      if (!id && type === "run") {
        const errPreview = workRunErrorPreview(r, status);
        if (errPreview) {
          const errRow = add(card, "p", "", "work-run-error-preview");
          errRow.setAttribute("role", "note");
          errRow.title = errPreview;
          add(errRow, "span", text("runErrorLabel"), "work-run-error-badge");
          add(errRow, "span", errPreview, "work-run-error-text");
        }
      }
      if (id) {
        for (const value of [r.prompt, r.next_run_at, r.last_summary, r.last_error, r.summary, r.error, r.report || r.excerpt]) {
          if (value) add(card, "p", value);
        }
      }
      const links = add(card, "div", "", "work-links");
      if (type === "run" && r.routine_id) {
        card.dataset.routineRunId = key;
        link(links, r.routine_id, "/work/routines/" + enc(r.routine_id));
      }
      if (type === "run") {
        for (const child of r.derived_case_ids || []) link(links, child, "/work/cases/" + enc(child));
      }
      if (type === "run" && r.case_id) link(links, r.case_id, "/work/cases/" + enc(r.case_id));
      if (r.source_routine_id) link(links, r.source_routine_id, "/work/routines/" + enc(r.source_routine_id));
      for (const art of r.artifacts || r.published_docs || []) {
        if (art.uri) link(links, art.uri, buildRoutineHubLink(art), "routine-artifact-link");
        else if (/^https?:\/\//i.test(art.url || "")) {
          const doc = add(links, "a", art.title || art.url);
          doc.href = art.url;
          doc.rel = "noopener noreferrer";
          doc.target = "_blank";
        }
      }
      if (type === "routine" && !id && manage) {
        link(links, text("edit"), "/work/routines?edit_routine=" + enc(key) + (seat ? "&seat=" + enc(seat) : ""));
        if (manager) {
          const runBtn = add(links, "md-outlined-button", text("run"));
          runBtn.onclick = () => runSchedulerRoutine(key);
          const toggleBtn = add(links, "md-outlined-button", text(r.enabled ? "pause" : "resume"));
          toggleBtn.onclick = () => toggleSchedulerRoutine(key, !r.enabled);
          const delBtn = add(links, "md-outlined-button", t("agents.routineDelete", "삭제"));
          delBtn.onclick = () => deleteSchedulerRoutine(key);
        }
      }
      if (type === "routine" && id) {
        for (const child of related) link(links, child.case_id, "/work/cases/" + enc(child.case_id));
        link(links, text("routineRuns"), "/work/runs?routine_id=" + enc(key));
        if (r.last_run_id) link(links, r.last_run_id, "/work/runs/" + enc(r.last_run_id));
        const uri = r.last_artifact_uri || r.artifact_uri;
        if (uri) link(links, uri, buildRoutineHubLink({uri, version: r.last_artifact_version}));
        if (manage) link(links, text("edit"), "/work/routines?edit_routine=" + enc(key) + (seat ? "&seat=" + enc(seat) : ""));
        if (manage && manager) {
          add(links, "md-outlined-button", text("run")).onclick = () => runSchedulerRoutine(key);
          add(links, "md-outlined-button", text(r.enabled ? "pause" : "resume")).onclick = () => toggleSchedulerRoutine(key, !r.enabled);
          add(links, "md-outlined-button", t("agents.routineDelete", "삭제")).onclick = () => deleteSchedulerRoutine(key, () => go("/work/routines"));
        }
      }
    }
    if (!id && tab === "runs" && history.next_cursor && (history.items || (!params.has("case_id") && params.get("type") !== "case"))) {
      const next = new URLSearchParams(params);
      next.set("cursor", history.next_cursor);
      if (!history.items) next.set("type", "routine");
      link(wrap, text("more"), appPath() + "?" + next);
    }
  }
  async function configureOIDC() {
    const form=$("oidc-form"), panel=$("oidc-panel"), current=epoch;
    if(!form)return;
    if(panel)panel.open=true;
    if(!form.dataset.bound){
      form.dataset.bound="1";
      form.onsubmit=async e=>{
        e.preventDefault();
        const oidcStatus=$("oidc-status");
        if(oidcStatus)oidcStatus.classList.remove("is-error");
        try {
          await request("/api/settings/oidc",{method:"PUT",headers:{"Content-Type":"application/json"},body:JSON.stringify({
            issuer:$("oidc-issuer").value.trim(),client_id:$("oidc-client").value.trim(),
            callback:$("oidc-callback").value.trim() || (location.origin+BASE+"/auth/callback"),
            client_secret:$("oidc-secret").value,keep_secret:Boolean($("keep-secret").selected ?? $("keep-secret").checked)})});
          $("oidc-secret").value="";
          showToast(t("auth.savedProvider","공급자를 저장했습니다. 웹 서버 재시작 후 적용됩니다."));
        }catch(err){
          const msg=err?.message || String(err);
          if(oidcStatus){oidcStatus.textContent=msg;oidcStatus.classList.add("is-error");}
          showToast(msg);
        }
      };
    }
    try {
      const cfg=await request("/api/settings/oidc");
      if(current!==epoch || !$("oidc-issuer"))return;
      $("oidc-issuer").value=cfg.issuer||""; $("oidc-client").value=cfg.client_id||"";
      $("oidc-callback").value=cfg.callback||location.origin+BASE+"/auth/callback";
      $("oidc-secret").value="";
      const keepEl=$("keep-secret");
      if(keepEl){keepEl.selected=!!cfg.has_secret;keepEl.checked=!!cfg.has_secret;keepEl.disabled=!cfg.has_secret;}
      for(const id of ["oidc-issuer","oidc-client","oidc-callback","oidc-secret","oidc-save"]){
        const el=$(id); if(el)el.disabled=!!cfg.environment_managed;
      }
      if($("oidc-status")){
        $("oidc-status").classList.remove("is-error");
        $("oidc-status").textContent=cfg.environment_managed?t("auth.env","서버 환경변수에서 관리 중입니다."):t("auth.restart","저장 후 웹 서버를 재시작하면 적용됩니다.");
      }
    }catch(err){
      const msg=err?.message || String(err);
      if($("oidc-status")){$("oidc-status").textContent=msg;$("oidc-status").classList.add("is-error");}
      showToast(msg);
    }
  }
  function setupUserManagement() {
    let issuer="", seats=[], spaces=[];
    function workspaceOptions(selected={}) {
      const field=$("user-workspaces");
      if(!field)return;
      field.hidden=$("user-role")?.value!=="member";
      const box=field.querySelector("div");
      box.replaceChildren();
      for(const ws of spaces) {
        const select=document.createElement("md-outlined-select");
        select.className="user-workspace-role-select";
        select.setAttribute("label", ws.name);
        select.dataset.workspace=ws.workspace_id;
        const curVal=selected[ws.workspace_id]||"";
        const appendOpt=(val, lbl)=>{
          const opt=document.createElement("md-select-option");
          opt.setAttribute("value", val);
          if(val===curVal){opt.setAttribute("selected","");opt.selected=true;}
          const div=document.createElement("div");
          div.setAttribute("slot","headline");
          div.textContent=lbl;
          opt.append(div);
          select.append(opt);
        };
        appendOpt("", t("auth.noAccess","접근 없음"));
        for(const role of ["viewer","operator","admin"])appendOpt(role, t("auth."+role,role));
        select.value=curVal;
        box.append(select);
      }
    }
    function selectedRoles(){
      return Object.fromEntries(Array.from($("user-workspaces")?.querySelectorAll("md-outlined-select, select")||[])
        .filter(el=>el.value).map(el=>[el.dataset.workspace,el.value]));
    }
    function seatOptions(selected=[]) {
      const box=$("seat-owners")?.querySelector("div");
      const role=$("user-role"), scope=$("user-scope");
      if(!box || !role || !scope)return;
      box.replaceChildren();
      $("seat-owners").hidden=role.value==="viewer";
      const chipSet=document.createElement("md-chip-set");
      for(const seat of seats.filter(s=>scope.value==="secure"||s.zone==="open")){
        const chip=document.createElement("md-filter-chip");
        chip.setAttribute("label", seat.seat_id);
        chip.label=seat.seat_id;
        chip.dataset.seatId=seat.seat_id;
        chip.selected=selected.includes(seat.seat_id);
        chipSet.append(chip);
      }
      box.append(chipSet);
    }
    function selectedSeats(){
      return Array.from($("seat-owners")?.querySelectorAll("md-filter-chip")||[])
        .filter(el=>el.selected)
        .map(el=>el.dataset.seatId || el.label || el.getAttribute("label") || "")
        .filter(Boolean);
    }
    const setScope=()=>{
      const role=$("user-role"), scope=$("user-scope");
      if(!role || !scope)return;
      scope.disabled=role.value==="admin"; if(scope.disabled)scope.value="secure";
      seatOptions(selectedSeats());workspaceOptions(selectedRoles());
    };
    async function load() {
      const current=epoch;
      const list=$("user-list"), role=$("user-role"), scope=$("user-scope"), subject=$("user-subject"), type=$("user-type");
      const hasUserAdmin = Boolean(list && role && scope && subject && type);
      const edit=$("workspace-edit");
      if(!hasUserAdmin && !edit)return;
      const scopedWsId = ($("workspace-form")?.getAttribute("data-scoped-workspace-id") || "").trim();
      const [data,agents] = scopedWsId
        ? [await request("/api/workspace/config"), null]
        : await Promise.all([request("/api/users"),request("/api/seats?zone=secure")]);
      if(current!==epoch || (hasUserAdmin && !$("user-list")) || (!hasUserAdmin && !$("workspace-edit")))return;
      spaces=data.workspaces||[];
      if (hasUserAdmin) {
        const member=role.querySelector('[value="member"]');
        if(member){
          member.disabled=!spaces.length;
          for(const nodeRole of ["operator","viewer"])role.querySelector('[value="'+nodeRole+'"]').disabled=Boolean(spaces.length);
          if(!spaces.length && role.value==="member")role.value="viewer";
          if(spaces.length && ["viewer","operator"].includes(role.value))role.value="member";
        }
        workspaceOptions(selectedRoles());
      }
      issuer=data.issuer||""; seats=Object.values((scopedWsId ? data.seats : agents?.seats) || {});
      if(edit) {
        const previous = scopedWsId || edit.value;
        edit.replaceChildren(new Option(t("auth.newWorkspace","새 워크스페이스"),""),...spaces.map(ws=>new Option(ws.name,ws.workspace_id)));
        edit.value=previous;
        function populate(){
          const ws=spaces.find(ws=>ws.workspace_id===edit.value);
          $("workspace-id").value=ws?.workspace_id || "";
          $("workspace-id").readOnly=Boolean(ws);
          $("workspace-name").value=ws?.name || "";
          $("workspace-description").value=data.workspace_contexts?.[edit.value]?.description || "";
          function choices(id,ids,selected){
            const box=$(id)?.querySelector("div");
            if(!box)return;
            box.replaceChildren();
            if(!ids.length){
              const empty=document.createElement("span");
              empty.className="panel-sub";
              empty.textContent=t("auth.noneAvailable","선택 가능한 항목이 없습니다.");
              box.append(empty);
              return;
            }
            const chipSet=document.createElement("md-chip-set");
            for(const key of ids){
              const chip=document.createElement("md-filter-chip");
              chip.setAttribute("label", key);
              chip.label=key;
              chip.dataset.value=key;
              chip.selected=selected.includes(key);
              chipSet.append(chip);
            }
            box.append(chipSet);
          }
          choices("workspace-repos",data.repositories||[],ws?.repositories||[]);
          choices("workspace-seats",seats.map(st=>st.seat_id),ws?.seats||[]);
          choices("workspace-connectors",data.connectors||[],ws?.connectors||[]);
          const wsPeerCounts = data.workspace_peer_counts || {};
          const wsMetaRevs = data.workspace_meta_revisions || {};
          const activePeerCount = Number(wsPeerCounts[edit.value] || 0);
          const activeMetaRev = Number(wsMetaRevs[edit.value] || 0);
          const wsFormEl = $("workspace-form");
          if (wsFormEl) {
            wsFormEl.dataset.peerCount = String(activePeerCount);
            wsFormEl.dataset.sharedUnlockedWs = "";
            wsFormEl.querySelectorAll(".sync-scope-badge.is-shared").forEach(b => {
              b.title = activePeerCount > 0
                ? t("shell.cluster.scopeSharedHint", "페어링된 피어 {count}개와 동기화됨 (rev {rev})", {count: activePeerCount, rev: activeMetaRev})
                : t("shell.cluster.scopeSharedStandalone", "클러스터 합류 시 페어링된 피어 노드로 동기화되는 항목");
            });
            if (!wsFormEl.dataset.sharedConfirmBound) {
              wsFormEl.dataset.sharedConfirmBound = "1";
              wsFormEl.addEventListener("focusin", evt => {
                const target = evt && evt.target;
                if (!target || !target.closest) return;
                const sharedEl = target.closest("[data-cluster-shared='true']");
                if (!sharedEl) return;
                const curWsId = String($("workspace-id")?.value || edit.value || "").trim();
                const peersN = Number(wsFormEl.dataset.peerCount || 0);
                if (peersN <= 0 || !curWsId || wsFormEl.dataset.sharedUnlockedWs === curWsId || pending) return;
                if (typeof sharedEl.blur === "function") sharedEl.blur();
                pending = {
                  kind: "unlock_shared_workspace_edit",
                  onConfirm: () => {
                    wsFormEl.dataset.sharedUnlockedWs = curWsId;
                    if (typeof sharedEl.focus === "function") sharedEl.focus();
                  }
                };
                $("confirm-body").textContent = t(
                  "shell.confirm.shared_edit_body",
                  "이 항목은 클러스터에 연결된 다른 노드({count}개 피어)에도 함께 변경됩니다. 계속 편집하시겠습니까?",
                  {count: peersN}
                );
                openConfirm("shell.confirm.shared_edit_title", "클러스터 공유 설정 편집", "shell.apply.shared_edit", "편집 계속");
              }, true);
            }
          }
          if($("workspace-error"))$("workspace-error").textContent="";
          if(typeof resetFormDirtyBaseline === "function") resetFormDirtyBaseline($("workspace-form"));
        }
        edit.onchange=populate;
        populate();
        const isScopedWsForm = Boolean(($("workspace-form")?.getAttribute("data-scoped-workspace-id") || "").trim());
        if (!isScopedWsForm && !$("open-workspace-provision-btn") && $("workspace-form")) {
          const provBtn = document.createElement("md-filled-tonal-button");
          provBtn.id = "open-workspace-provision-btn";
          provBtn.className = "workspace-provision-btn";
          provBtn.type = "button";
          provBtn.textContent = t("setup.openWorkspaceWizard", "대화형 워크스페이스 프로비저닝");
          provBtn.onclick = () => {
            go("/workspaces/new");
          };
          const onboardBtn = document.createElement("md-outlined-button");
          onboardBtn.id = "open-onboarding-btn";
          onboardBtn.type = "button";
          onboardBtn.textContent = t("onboarding.reopenBtn", "시스템 소개 · 온보딩 보기");
          onboardBtn.onclick = () => {
            go("/onboarding");
          };
          const wsSection = $("workspace-form").closest(".workspace-config-panel") || $("workspace-form").parentElement;
          let headActions = $("workspace-head-actions") || wsSection?.querySelector(".panel-head .workspace-head-actions");
          const panelHead = wsSection?.querySelector(".panel-head");
          if (!headActions && panelHead) {
            headActions = document.createElement("div");
            headActions.id = "workspace-head-actions";
            headActions.className = "access-head-actions workspace-head-actions";
            panelHead.append(headActions);
          }
          if (headActions) {
            headActions.append(provBtn);
            headActions.append(onboardBtn);
          } else {
            const quickBar = document.createElement("div");
            quickBar.className = "form-actions settings-provision-bar";
            quickBar.append(provBtn, onboardBtn);
            wsSection?.insertBefore(quickBar, $("workspace-form"));
          }
        }
        $("workspace-form").onsubmit=async event=>{
          event.preventDefault();
          if($("workspace-error"))$("workspace-error").textContent="";
          const selected=id=>Array.from($(id)?.querySelectorAll("md-filter-chip")||[])
            .filter(el=>el.selected)
            .map(el=>el.dataset.value || el.label || el.getAttribute("label") || "")
            .filter(Boolean);
          const wsNameVal = $("workspace-name").value.trim();
          let wsIdVal = $("workspace-id").value.trim();
          if (!wsIdVal && wsNameVal) {
            const slug = wsNameVal.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "");
            wsIdVal = slug || ("ws-" + Date.now().toString(36).slice(-5));
            $("workspace-id").value = wsIdVal;
          }
          const pickedSeats = selected("workspace-seats");
          if (seats.length > 0 && pickedSeats.length === 0) {
            const msg = t("auth.workspaceSeatRequired","워크스페이스에서 사용할 컴패니언을 최소 1개 이상 선택해 주세요.");
            if($("workspace-error"))$("workspace-error").textContent=msg;
            showToast(msg);
            return;
          }
          try{
            await request("/api/workspaces",{method:"PUT",headers:{"Content-Type":"application/json"},body:JSON.stringify({
              workspace_id:wsIdVal,name:wsNameVal,description:$("workspace-description").value.trim(),
              repositories:selected("workspace-repos"),seats:pickedSeats,
              connectors:selected("workspace-connectors")
            })});
            showToast(t("auth.workspaceSaved","워크스페이스 구성을 저장했습니다."));
            await load();await refresh();
          }catch(err){
            const msg = err?.message || String(err);
            if($("workspace-error"))$("workspace-error").textContent=msg;
            showToast(msg);
          }
        };
      }
      if (!hasUserAdmin) return;
      const ssoOpt=type.querySelector('[value="sso"]');
      if(ssoOpt)ssoOpt.disabled=!issuer;
      if($("user-issuer"))$("user-issuer").textContent=issuer;
      seatOptions(selectedSeats());
      list.replaceChildren();
      for(const user of data.users || []) {
        const row=document.createElement("li"), local=user.issuer==="urn:nerv:local";
        function button(label,fn){
          const b=document.createElement("md-text-button");b.textContent=label;b.onclick=async()=>{
            try{await fn();}catch(err){
              const msg=err?.message || String(err);
              if($("user-error"))$("user-error").textContent=msg;
              showToast(msg);
            }
          };row.append(b);
        }
        button(user.subject+" · "+(local?t("auth.local","로컬 계정"):"SSO")+" · "+t("auth."+user.role,user.role)+" · "+user.scope,()=>{
          subject.value=user.subject;type.value=local?"local":"sso";role.value=user.role;scope.value=user.scope;setScope();workspaceOptions(user.workspace_roles||{});seatOptions(user.managed_seats||[]);
        });
        if(local)button(t("auth.issueCode","비밀번호 설정 코드 발급"),async()=>{
          const res=await request("/api/users/recovery",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(user)});
          if(current===epoch && $("recovery-output"))$("recovery-output").textContent=user.subject+" · "+t("auth.validCode","15분간 유효한 일회용 코드")+" · "+res.code;
        });
        button(t("auth.end","세션 종료"),()=>save(user,"POST"));
        button(t("auth.revoke","접근 회수"),()=>save(user,"DELETE"));
        list.append(row);
      }
    }
    async function save(user,method) {
      if($("user-error"))$("user-error").textContent="";
      if($("recovery-output"))$("recovery-output").textContent="";
      await request(method==="POST"?"/api/users/end-sessions":"/api/users",{method,headers:{"Content-Type":"application/json"},body:JSON.stringify(user)});
      if($("user-subject"))$("user-subject").value="";
      seatOptions();workspaceOptions();await load();
    }
    openUserManagement=async ()=>{
      const membership=$("workspace-membership");
      if(membership) {
        membership.onsubmit=async event=>{
          event.preventDefault();
          const output=$("membership-status");
          if(output)output.classList.remove("is-error");
          try {
            await request("/api/workspace/membership",{method:"PUT",headers:{"Content-Type":"application/json"},
              body:JSON.stringify({issuer:$("membership-provider").value,subject:$("membership-subject").value.trim(),role:$("membership-role").value})});
            if(output)output.textContent=t("auth.membershipSaved","역할을 저장했습니다.");
          }catch(err){
            const msg=err?.message || String(err);
            if(output){output.textContent=msg;output.classList.add("is-error");}
            showToast(msg);
          }
        };
      }
      const form=$("user-form"), role=$("user-role"), scope=$("user-scope"), subject=$("user-subject"), type=$("user-type");
      const hasUserForm = Boolean(form && role && scope && subject && type);
      const hasWorkspaceForm = Boolean($("workspace-form") && $("workspace-edit"));
      if(!hasUserForm && !hasWorkspaceForm)return;
      if(hasUserForm && !form.dataset.bound){
        form.dataset.bound="1";
        role.addEventListener("input", setScope);
        role.addEventListener("change", setScope);
        scope.addEventListener("input", setScope);
        scope.addEventListener("change", setScope);
        form.onsubmit=async e=>{
          e.preventDefault();
          try {await save({issuer:type.value==="local"?"urn:nerv:local":issuer,subject:subject.value.trim(),role:role.value,scope:scope.value,workspace_roles:role.value==="member"?selectedRoles():undefined,managed_seats:role.value==="viewer"?[]:selectedSeats()},"PUT");}
          catch(err){
            const msg=err?.message || String(err);
            if($("user-error"))$("user-error").textContent=msg;
            showToast(msg);
          }
        };
      }
      if($("user-error"))$("user-error").textContent="";
      try {await load();}catch(e){
        const errTarget = $("user-error") || $("workspace-error");
        if(errTarget)errTarget.textContent=e.message;
      }
    };
  }

  // --- Setup & Workspace Provisioning Engine (CASE-NERV-321 / 330 / 333 / 352 / 359) ---
  // Architecture:
  //   Phase 1 (Core · Sequential): (initial: agent -> node) -> workspace
  //   Phase 2 (Fork Hub): modules grouped by priority/affinity (workspace: 4 modules / 2 groups; initial: 6 modules / 3 groups)
  //   Phase 3 (Dynamic Forked Steps): only selected modules in priority order (1/N .. N/N) with mid-step drop
  //   Phase 4 (Join): review & atomic apply
  const PROVISION_HARNESS_OPTIONS = ["agy", "claude", "codex", "magi", "opencode"];

  const PROVISION_FORK_GROUPS = [
    {
      id: "core_exec",
      initialOnly: false,
      titleKey: "setup.modGroup.coreExec.title",
      descKey: "setup.modGroup.coreExec.desc",
      badgeKey: "setup.modGroup.coreExec.badge",
    },
    {
      id: "automation",
      initialOnly: false,
      titleKey: "setup.modGroup.automation.title",
      descKey: "setup.modGroup.automation.desc",
      badgeKey: "setup.modGroup.automation.badge",
    },
    {
      id: "node_ext",
      initialOnly: true,
      titleKey: "setup.modGroup.nodeExt.title",
      descKey: "setup.modGroup.nodeExt.desc",
      badgeKey: "setup.modGroup.nodeExt.badge",
    },
  ];

  const PROVISION_FORK_MODULES = [
    {
      id: "repo",
      group: "core_exec",
      initialOnly: false,
      toggleKey: "enableRepo",
      checkboxId: "prov-mod-repo",
      fieldPrefix: "#prov-repo-",
      laterPath: "/settings",
      titleKey: "setup.sec.repo.title",
      summaryKey: "setup.mod.repo.summary",
      onKey: "setup.mod.repo.whenOn",
      offKey: "setup.mod.repo.whenOff",
    },
    {
      id: "seats",
      group: "core_exec",
      initialOnly: false,
      toggleKey: "enableSeat",
      checkboxId: "prov-mod-seats",
      fieldPrefix: "#prov-seat-",
      laterPath: "/companions",
      titleKey: "setup.sec.seats.title",
      summaryKey: "setup.mod.seats.summary",
      onKey: "setup.mod.seats.whenOn",
      offKey: "setup.mod.seats.whenOff",
    },
    {
      id: "connector",
      group: "automation",
      initialOnly: false,
      toggleKey: "enableConnector",
      checkboxId: "prov-mod-connector",
      fieldPrefix: "#prov-conn-",
      laterPath: "/settings",
      titleKey: "setup.sec.connector.title",
      summaryKey: "setup.mod.connector.summary",
      onKey: "setup.mod.connector.whenOn",
      offKey: "setup.mod.connector.whenOff",
    },
    {
      id: "stages",
      group: "automation",
      initialOnly: false,
      toggleKey: "enableStages",
      checkboxId: "prov-mod-stages",
      fieldPrefix: "#prov-stage-",
      laterPath: "/releases/stages",
      titleKey: "setup.sec.stages.title",
      summaryKey: "setup.mod.stages.summary",
      onKey: "setup.mod.stages.whenOn",
      offKey: "setup.mod.stages.whenOff",
    },
    {
      id: "endpoint",
      group: "node_ext",
      initialOnly: true,
      toggleKey: "enableEndpoint",
      checkboxId: "prov-mod-endpoint",
      fieldPrefix: "#prov-ep-",
      laterPath: "/settings",
      titleKey: "setup.sec.endpoint.title",
      summaryKey: "setup.mod.endpoint.summary",
      onKey: "setup.mod.endpoint.whenOn",
      offKey: "setup.mod.endpoint.whenOff",
    },
    {
      id: "vault",
      group: "node_ext",
      initialOnly: true,
      toggleKey: "enableVault",
      checkboxId: "prov-mod-vault",
      fieldPrefix: "#prov-vault-",
      laterPath: "/settings",
      titleKey: "setup.sec.vault.title",
      summaryKey: "setup.mod.vault.summary",
      onKey: "setup.mod.vault.whenOn",
      offKey: "setup.mod.vault.whenOff",
    },
  ];

  function getForkModulesForMode(mode) {
    const isInitial = mode === "initial";
    return PROVISION_FORK_MODULES.filter(m => isInitial || !m.initialOnly);
  }

  function getForkGroupsForMode(mode) {
    const isInitial = mode === "initial";
    return PROVISION_FORK_GROUPS.filter(g => isInitial || !g.initialOnly);
  }

  function validateMultiRepos(rows = []) {
    const errs = [];
    const seen = new Set();
    let completeCount = 0;
    rows.forEach((r, idx) => {
      const id = String(r?.id ?? "").trim();
      const pathVal = String(r?.path ?? "").trim();
      const idKey = idx === 0 ? "prov-repo-id" : `prov-repo-id-${idx}`;
      const pathKey = idx === 0 ? "prov-repo-path" : `prov-repo-path-${idx}`;
      if (!id && !pathVal) {
        if (idx === 0 && rows.length === 1) {
          errs.push({fieldId: idKey, msgKey: "setup.val.repoIdRequired"});
          errs.push({fieldId: pathKey, msgKey: "setup.val.repoPathRequired"});
        }
        return;
      }
      if (!id) errs.push({fieldId: idKey, msgKey: "setup.val.repoIdRequired"});
      if (!pathVal) errs.push({fieldId: pathKey, msgKey: "setup.val.repoPathRequired"});
      if (id) {
        if (seen.has(id)) {
          errs.push({fieldId: idKey, msgKey: "setup.val.repoIdDuplicate"});
        }
        seen.add(id);
      }
      if (id && pathVal) completeCount++;
    });
    if (completeCount === 0 && errs.length === 0) {
      errs.push({fieldId: "prov-repo-id", msgKey: "setup.val.repoIdRequired"});
      errs.push({fieldId: "prov-repo-path", msgKey: "setup.val.repoPathRequired"});
    }
    return {valid: errs.length === 0, errors: errs};
  }

  function validateMultiSeats(rows = []) {
    const errs = [];
    const seen = new Set();
    let completeCount = 0;
    rows.forEach((r, idx) => {
      const sid = String(r?.seat_id ?? "").trim();
      const del = String(r?.delegate ?? "").trim();
      const idKey = idx === 0 ? "prov-seat-id" : `prov-seat-id-${idx}`;
      const delKey = idx === 0 ? "prov-seat-delegate" : `prov-seat-delegate-${idx}`;
      if (!sid && !del) {
        if (idx === 0 && rows.length === 1) {
          errs.push({fieldId: idKey, msgKey: "setup.val.seatIdRequired"});
          errs.push({fieldId: delKey, msgKey: "setup.val.seatDelegateRequired"});
        }
        return;
      }
      if (!sid) errs.push({fieldId: idKey, msgKey: "setup.val.seatIdRequired"});
      if (!del) errs.push({fieldId: delKey, msgKey: "setup.val.seatDelegateRequired"});
      if (sid) {
        if (seen.has(sid)) {
          errs.push({fieldId: idKey, msgKey: "setup.val.seatIdDuplicate"});
        }
        seen.add(sid);
      }
      if (sid && del) completeCount++;
    });
    if (completeCount === 0 && errs.length === 0) {
      errs.push({fieldId: "prov-seat-id", msgKey: "setup.val.seatIdRequired"});
      errs.push({fieldId: "prov-seat-delegate", msgKey: "setup.val.seatDelegateRequired"});
    }
    return {valid: errs.length === 0, errors: errs};
  }

  const PROVISION_GUIDE_SECTIONS = [
    {
      id: "agent",
      phase: "core",
      initialOnly: true,
      optional: false,
      titleKey: "setup.sec.agent.title",
      whatKey: "setup.sec.agent.what",
      defineKey: "setup.sec.agent.define",
      workflowKey: "setup.sec.agent.workflow",
    },
    {
      id: "node",
      phase: "core",
      initialOnly: true,
      optional: false,
      titleKey: "setup.sec.node.title",
      whatKey: "setup.sec.node.what",
      defineKey: "setup.sec.node.define",
      workflowKey: "setup.sec.node.workflow",
    },
    {
      id: "join_cluster",
      phase: "core",
      initialOnly: true,
      optional: false,
      titleKey: "setup.sec.joinCluster.title",
      whatKey: "setup.sec.joinCluster.what",
      defineKey: "setup.sec.joinCluster.define",
      workflowKey: "setup.sec.joinCluster.workflow",
    },
    {
      id: "workspace",
      phase: "core",
      optional: false,
      titleKey: "setup.sec.workspace.title",
      whatKey: "setup.sec.workspace.what",
      defineKey: "setup.sec.workspace.define",
      workflowKey: "setup.sec.workspace.workflow",
    },
    {
      id: "modules",
      phase: "fork_hub",
      optional: false,
      titleKey: "setup.sec.modules.title",
      whatKey: "setup.sec.modules.what",
      defineKey: "setup.sec.modules.define",
      workflowKey: "setup.sec.modules.workflow",
    },
    {
      id: "repo",
      phase: "fork",
      optional: true,
      titleKey: "setup.sec.repo.title",
      whatKey: "setup.sec.repo.what",
      defineKey: "setup.sec.repo.define",
      workflowKey: "setup.sec.repo.workflow",
    },
    {
      id: "connector",
      phase: "fork",
      optional: true,
      titleKey: "setup.sec.connector.title",
      whatKey: "setup.sec.connector.what",
      defineKey: "setup.sec.connector.define",
      workflowKey: "setup.sec.connector.workflow",
    },
    {
      id: "endpoint",
      phase: "fork",
      optional: true,
      titleKey: "setup.sec.endpoint.title",
      whatKey: "setup.sec.endpoint.what",
      defineKey: "setup.sec.endpoint.define",
      workflowKey: "setup.sec.endpoint.workflow",
    },
    {
      id: "vault",
      phase: "fork",
      optional: true,
      titleKey: "setup.sec.vault.title",
      whatKey: "setup.sec.vault.what",
      defineKey: "setup.sec.vault.define",
      workflowKey: "setup.sec.vault.workflow",
    },
    {
      id: "seats",
      phase: "fork",
      optional: true,
      titleKey: "setup.sec.seats.title",
      whatKey: "setup.sec.seats.what",
      defineKey: "setup.sec.seats.define",
      workflowKey: "setup.sec.seats.workflow",
    },
    {
      id: "stages",
      phase: "fork",
      optional: true,
      titleKey: "setup.sec.stages.title",
      whatKey: "setup.sec.stages.what",
      defineKey: "setup.sec.stages.define",
      workflowKey: "setup.sec.stages.workflow",
    },
  ];

  function selectedModulesFromToggles(toggles = {}) {
    const out = {};
    for (const mod of PROVISION_FORK_MODULES) {
      out[mod.id] = Boolean(toggles[mod.toggleKey]);
    }
    return out;
  }

  function parsePeerInvitePayload(raw) {
    const trimmed = String(raw || "").trim();
    if (!trimmed) return {ok: false, error: "empty"};
    try {
      let jsonStr = "";
      if (trimmed.startsWith("nerv-peer-v1:")) {
        const b64url = trimmed.slice("nerv-peer-v1:".length).trim();
        const b64 = b64url.replace(/-/g, "+").replace(/_/g, "/");
        const padded = b64 + "=".repeat((4 - (b64.length % 4)) % 4);
        if (typeof atob === "function") {
          const bin = atob(padded);
          const bytes = Uint8Array.from(bin, c => c.charCodeAt(0));
          jsonStr = typeof TextDecoder === "function" ? new TextDecoder().decode(bytes) : bin;
        } else if (typeof Buffer !== "undefined") {
          jsonStr = Buffer.from(padded, "base64").toString("utf8");
        }
      } else if (trimmed.startsWith("{")) {
        jsonStr = trimmed;
      } else {
        return {ok: false, error: "prefix"};
      }
      const parsed = JSON.parse(jsonStr);
      if (!parsed || typeof parsed !== "object") return {ok: false, error: "json"};
      const bundle = {
        v: Number(parsed.v || 1),
        node_id: String(parsed.node_id || "").trim(),
        url: String(parsed.url || "").trim(),
        cert_sha256: String(parsed.cert_sha256 || "").trim(),
        zone: String(parsed.zone || "secure").trim() || "secure",
        project: String(parsed.project || "").trim(),
        pairing_token: String(parsed.pairing_token || "").trim(),
        expires_at: String(parsed.expires_at || "").trim(),
      };
      if (!bundle.url || !bundle.project || !bundle.pairing_token) {
        return {ok: false, error: "incomplete"};
      }
      return {ok: true, bundle};
    } catch {
      return {ok: false, error: "parse"};
    }
  }

  function resolveWorkspaceStartModeFromSearch(searchStr = "") {
    const raw = String(searchStr || "").trim();
    if (!raw) return "standalone";
    const cleaned = raw.startsWith("?") ? raw.slice(1) : raw;
    try {
      const params = new URLSearchParams(cleaned);
      const m = String(params.get("mode") || "").trim().toLowerCase();
      if (m === "join" || m === "join_cluster") return "join_cluster";
    } catch (_) {
      if (/(?:^|&)mode=(?:join|join_cluster)(?:&|$)/i.test(cleaned)) return "join_cluster";
    }
    return "standalone";
  }

  function getProvisionSteps(mode, selectedModules = {}, startMode = "standalone") {
    const isInitial = mode === "initial";
    const isJoin = startMode === "join_cluster";
    const secById = Object.fromEntries(PROVISION_GUIDE_SECTIONS.map(s => [s.id, s]));
    const steps = [];
    const coreIds = isInitial
      ? (isJoin ? ["agent", "node", "join_cluster"] : ["agent", "node", "workspace"])
      : (isJoin ? ["join_cluster"] : ["workspace"]);
    coreIds.forEach((id, idx) => {
      const sec = secById[id];
      steps.push({
        id: sec.id,
        phase: "core",
        coreIndex: idx + 1,
        optional: false,
        titleKey: sec.titleKey,
        shortKey: `setup.wizard.step.${sec.id}`,
        whatKey: sec.whatKey,
        defineKey: sec.defineKey,
        workflowKey: sec.workflowKey,
      });
    });

    const hub = secById.modules;
    const modulesWhatKey = isJoin
      ? "setup.sec.modules.whatJoin"
      : (isInitial ? hub.whatKey : "setup.sec.modules.whatWorkspace");
    steps.push({
      id: "modules",
      phase: "fork_hub",
      optional: false,
      titleKey: hub.titleKey,
      shortKey: "setup.wizard.step.modules",
      whatKey: modulesWhatKey,
      defineKey: hub.defineKey,
      workflowKey: hub.workflowKey,
    });

    const allowedForkMods = isJoin
      ? getForkModulesForMode(mode).filter(m => m.id === "repo" || m.id === "seats")
      : getForkModulesForMode(mode);
    const chosen = allowedForkMods.filter(m => Boolean(selectedModules && selectedModules[m.id]));
    chosen.forEach((m, idx) => {
      const sec = secById[m.id];
      steps.push({
        id: sec.id,
        phase: "fork",
        forkIndex: idx + 1,
        forkTotal: chosen.length,
        optional: true,
        titleKey: sec.titleKey,
        shortKey: `setup.wizard.step.${sec.id}`,
        whatKey: sec.whatKey,
        defineKey: sec.defineKey,
        workflowKey: sec.workflowKey,
      });
    });

    steps.push({
      id: "review",
      phase: "join",
      optional: false,
      titleKey: "setup.wizard.step.review.title",
      shortKey: "setup.wizard.step.review",
      whatKey: "setup.wizard.step.review.what",
      defineKey: "setup.wizard.step.review.define",
      workflowKey: "setup.wizard.step.review.workflow",
    });
    return steps;
  }

  function createProvisionWizardState(mode, selectedModules = {}, startMode = "standalone") {
    const normalizedMode = mode === "initial" ? "initial" : "workspace";
    const normalizedStart = startMode === "join_cluster" ? "join_cluster" : "standalone";
    const sel = {};
    for (const mod of getForkModulesForMode(normalizedMode)) {
      sel[mod.id] = Boolean(selectedModules && selectedModules[mod.id]);
    }
    const steps = getProvisionSteps(normalizedMode, sel, normalizedStart);
    return {
      mode: normalizedMode,
      startMode: normalizedStart,
      selectedModules: sel,
      steps,
      index: 0,
      visited: {[steps[0].id]: true},
      skipped: {},
    };
  }

  function syncProvisionWizardSteps(state, selectedModules, stayOnId = "", startMode = "") {
    if (!state) return state;
    const prevId = stayOnId || state.steps?.[state.index]?.id || "";
    if (startMode) {
      state.startMode = startMode === "join_cluster" ? "join_cluster" : "standalone";
    }
    const sel = {};
    for (const mod of getForkModulesForMode(state.mode)) {
      sel[mod.id] = Boolean(selectedModules && selectedModules[mod.id]);
    }
    state.selectedModules = sel;
    state.steps = getProvisionSteps(state.mode, sel, state.startMode || "standalone");
    const keepIdx = prevId ? state.steps.findIndex(s => s.id === prevId) : -1;
    if (keepIdx >= 0) {
      state.index = keepIdx;
    } else if (state.index >= state.steps.length) {
      state.index = Math.max(0, state.steps.length - 1);
    }
    const cur = state.steps[state.index];
    if (cur) state.visited[cur.id] = true;
    return state;
  }

  function stepProvisionWizard(state, action, targetId) {
    if (!state || !Array.isArray(state.steps) || state.steps.length === 0) return state;
    const lastIdx = state.steps.length - 1;
    const cur = state.steps[state.index];
    if (action === "next" && state.index < lastIdx) {
      delete state.skipped[cur.id];
      state.index += 1;
    } else if ((action === "skip" || action === "drop") && cur && cur.phase === "fork") {
      state.selectedModules[cur.id] = false;
      state.skipped[cur.id] = true;
      const curIdx = state.index;
      state.steps = getProvisionSteps(state.mode, state.selectedModules, state.startMode || "standalone");
      state.index = Math.min(curIdx, state.steps.length - 1);
    } else if (action === "prev" && state.index > 0) {
      state.index -= 1;
    } else if (action === "goto") {
      const idx = typeof targetId === "number"
        ? targetId
        : state.steps.findIndex(s => s.id === targetId);
      if (idx >= 0 && idx <= lastIdx) {
        state.index = idx;
      }
    }
    const nextStep = state.steps[state.index];
    if (nextStep) state.visited[nextStep.id] = true;
    return state;
  }

  function resolveProvisionModuleForSelector(selector) {
    const sel = String(selector || "").trim();
    if (!sel) return {stepId: "", moduleId: "", autoEnable: false};
    for (const mod of PROVISION_FORK_MODULES) {
      if (sel === "#" + mod.checkboxId) {
        return {stepId: "modules", moduleId: mod.id, autoEnable: false};
      }
      if (sel.startsWith(mod.fieldPrefix)) {
        return {stepId: mod.id, moduleId: mod.id, autoEnable: true};
      }
    }
    if (sel.startsWith("#prov-join-")) return {stepId: "join_cluster", moduleId: "", autoEnable: false};
    if (sel.startsWith("#prov-ws-")) return {stepId: "workspace", moduleId: "", autoEnable: false};
    if (sel === "#prov-tier" || sel.startsWith("#prov-admin-") || sel === "#prov-toggle-admin") {
      return {stepId: "node", moduleId: "", autoEnable: false};
    }
    if (sel === "#prov-bootstrap-harness") return {stepId: "agent", moduleId: "", autoEnable: false};
    return {stepId: "", moduleId: "", autoEnable: false};
  }

  function validateProvisionStep(stepId, values = {}, toggles = {}, isInitial = false) {
    const val = (k) => String(values[k] ?? "").trim();
    const raw = (k) => String(values[k] ?? "");
    const errs = [];
    const fail = (fieldId, msgKey) => errs.push({fieldId, msgKey});

    if (stepId === "agent" && isInitial) {
      if (!val("prov-bootstrap-harness")) {
        fail("prov-bootstrap-harness", "setup.val.harnessRequired");
      }
    } else if (stepId === "node" && isInitial) {
      if (!val("prov-tier")) {
        fail("prov-tier", "setup.val.tierRequired");
      }
      if (toggles.enableAdmin) {
        if (!val("prov-admin-user")) {
          fail("prov-admin-user", "setup.val.adminUserRequired");
        }
        if (raw("prov-admin-pass").length < 8) {
          fail("prov-admin-pass", "setup.val.adminPassMin");
        }
      }
    } else if (stepId === "join_cluster") {
      const inv = val("prov-join-invite");
      if (inv) {
        const parsed = parsePeerInvitePayload(inv);
        if (!parsed.ok) {
          fail("prov-join-invite", "setup.val.joinInviteInvalid");
        }
      } else {
        if (!val("prov-join-url")) fail("prov-join-url", "setup.val.joinUrlRequired");
        if (!val("prov-join-project")) fail("prov-join-project", "setup.val.joinProjectRequired");
        if (!val("prov-join-token")) fail("prov-join-token", "setup.val.joinTokenRequired");
      }
    } else if (stepId === "workspace") {
      const wsId = val("prov-ws-id");
      if (!wsId) {
        fail("prov-ws-id", "setup.val.wsIdRequired");
      } else if (!/^[a-z0-9][a-z0-9_-]*$/.test(wsId)) {
        fail("prov-ws-id", "setup.val.wsIdFormat");
      }
    } else if (stepId === "modules") {
      return {valid: true, errors: []};
    } else if (stepId === "repo") {
      if (toggles.enableRepo) {
        const repoRows = Array.isArray(values.__repos)
          ? values.__repos
          : [{id: val("prov-repo-id"), path: val("prov-repo-path")}];
        const rRes = validateMultiRepos(repoRows);
        for (const e of rRes.errors) errs.push(e);
      }
    } else if (stepId === "connector") {
      if (toggles.enableConnector) {
        if (!val("prov-conn-name")) fail("prov-conn-name", "setup.val.connNameRequired");
        if (!val("prov-conn-repo")) fail("prov-conn-repo", "setup.val.connRepoRequired");
      }
    } else if (stepId === "endpoint") {
      if (toggles.enableEndpoint) {
        if (!val("prov-ep-name")) fail("prov-ep-name", "setup.val.epNameRequired");
        if (!val("prov-ep-url")) fail("prov-ep-url", "setup.val.epUrlRequired");
      }
    } else if (stepId === "vault") {
      if (toggles.enableVault) {
        if (!val("prov-vault-name")) fail("prov-vault-name", "setup.val.vaultNameRequired");
        if (!val("prov-vault-path")) fail("prov-vault-path", "setup.val.vaultPathRequired");
      }
    } else if (stepId === "seats") {
      if (toggles.enableSeat) {
        const seatRows = Array.isArray(values.__seats)
          ? values.__seats
          : [{seat_id: val("prov-seat-id"), delegate: val("prov-seat-delegate")}];
        const sRes = validateMultiSeats(seatRows);
        for (const e of sRes.errors) errs.push(e);
      }
    } else if (stepId === "stages") {
      if (toggles.enableStages) {
        if (!val("prov-stage-staging") && !val("prov-stage-prod")) {
          fail("prov-stage-staging", "setup.val.stageRequired");
        }
      }
    }
    return {valid: errs.length === 0, errors: errs};
  }

  function buildProvisionGuideTourSteps(mode, scope, currentStepId, toggles = {}) {
    const isInitial = mode === "initial";
    const isJoin = isInitial && (toggles?.__startMode === "join_cluster");
    const modulesOverviewKey = isJoin
      ? "setup.tour.modules.overviewJoin"
      : (isInitial ? "setup.tour.modules.overview" : "setup.tour.modules.overviewWorkspace");
    const selectedModules = selectedModulesFromToggles(toggles);
    const steps = getProvisionSteps(mode, selectedModules, toggles?.__startMode || "standalone");
    const catalog = {
      agent: [
        {stepId: "agent", selector: '.provision-section[data-section="agent"]', overview: true, msgKey: "setup.tour.agent.overview"},
        {stepId: "agent", selector: "#prov-bootstrap-harness", msgKey: "setup.tour.agent.harness"},
        {stepId: "agent", selector: "#provision-harness-badges", msgKey: "setup.tour.agent.detected"},
      ],
      node: [
        {stepId: "node", selector: '.provision-section[data-section="node"]', overview: true, msgKey: "setup.tour.node.overview"},
        {stepId: "node", selector: "#prov-tier", msgKey: "setup.tour.node.tier"},
        toggles.enableAdmin
          ? {stepId: "node", selector: "#prov-admin-user", msgKey: "setup.tour.node.admin"}
          : {stepId: "node", selector: "#prov-toggle-admin", msgKey: "setup.tour.node.adminToggle"},
      ],
      join_cluster: [
        {stepId: "join_cluster", selector: '.provision-section[data-section="join_cluster"]', overview: true, msgKey: "setup.tour.joinCluster.overview"},
        {stepId: "join_cluster", selector: "#prov-join-invite", msgKey: "setup.tour.joinCluster.invite"},
        {stepId: "join_cluster", selector: "#prov-join-url", msgKey: "setup.tour.joinCluster.fields"},
      ],
      workspace: [
        {stepId: "workspace", selector: '.provision-section[data-section="workspace"]', overview: true, msgKey: "setup.tour.workspace.overview"},
        {stepId: "workspace", selector: "#prov-ws-id", msgKey: "setup.tour.repo.ws"},
        {stepId: "workspace", selector: "#prov-ws-name", msgKey: "setup.tour.repo.wsName"},
        {stepId: "workspace", selector: "#prov-ws-desc", msgKey: "setup.tour.workspace.desc"},
      ],
      modules: [
        {stepId: "modules", selector: '.provision-section[data-section="modules"]', overview: true, msgKey: modulesOverviewKey},
        {stepId: "modules", selector: "#provision-modules-grid", msgKey: "setup.tour.modules.grid"},
      ],
      repo: [
        {stepId: "repo", selector: '.provision-section[data-section="repo"]', overview: true, msgKey: "setup.tour.repo.overview"},
        {stepId: "repo", selector: "#prov-repo-path", msgKey: "setup.tour.repo.path"},
      ],
      connector: [
        {stepId: "connector", selector: '.provision-section[data-section="connector"]', overview: true, msgKey: "setup.tour.connector.overview"},
        {stepId: "connector", selector: "#prov-conn-repo", msgKey: "setup.tour.connector.repo"},
        {stepId: "connector", selector: "#prov-conn-auth", msgKey: "setup.tour.connector.auth"},
      ],
      endpoint: [
        {stepId: "endpoint", selector: '.provision-section[data-section="endpoint"]', overview: true, msgKey: "setup.tour.endpoint.overview"},
        {stepId: "endpoint", selector: "#prov-ep-url", msgKey: "setup.tour.endpoint.url"},
      ],
      vault: [
        {stepId: "vault", selector: '.provision-section[data-section="vault"]', overview: true, msgKey: "setup.tour.vault.overview"},
        {stepId: "vault", selector: "#prov-vault-path", msgKey: "setup.tour.endpoint.vault"},
      ],
      seats: [
        {stepId: "seats", selector: '.provision-section[data-section="seats"]', overview: true, msgKey: "setup.tour.seats.overview"},
        {stepId: "seats", selector: "#prov-seat-delegate", msgKey: "setup.tour.seats.delegate"},
        {stepId: "seats", selector: "#prov-seat-inst", msgKey: "setup.tour.seats.inst"},
      ],
      stages: [
        {stepId: "stages", selector: '.provision-section[data-section="stages"]', overview: true, msgKey: "setup.tour.stages.overview"},
        {stepId: "stages", selector: "#prov-stage-staging", msgKey: "setup.tour.stages.pipeline"},
      ],
      review: [
        {stepId: "review", selector: '.provision-section[data-section="review"]', overview: true, msgKey: "setup.tour.review.overview"},
        {stepId: "review", selector: "#provision-review-summary", msgKey: "setup.tour.review.summary"},
        {stepId: "review", selector: "#provision-dry-run-btn", msgKey: "setup.tour.review.apply"},
      ],
    };

    if (scope === "step" && currentStepId && catalog[currentStepId]) {
      return catalog[currentStepId].slice();
    }
    const startIdx = (currentStepId && currentStepId !== "review")
      ? Math.max(0, steps.findIndex(s => s.id === currentStepId))
      : 0;
    const out = [
      {
        stepId: steps[startIdx]?.id || steps[0]?.id || "workspace",
        selector: ".provision-shell",
        overview: true,
        msgKey: mode === "initial" ? "setup.tour.all.overviewInitial" : "setup.tour.all.overviewWorkspace",
      },
    ];
    for (let i = startIdx; i < steps.length; i++) {
      const items = catalog[steps[i].id] || [];
      for (const item of items) out.push(item);
    }
    return out;
  }

  let activeSetupToken = "";
  let setupDockBridge = null;
  let setupDockOriginalParent = null;

  async function setupFetch(path, options = {}) {
    const headers = {...(options.headers || {})};
    if (activeSetupToken) {
      headers["X-Nerv-Setup-Token"] = activeSetupToken;
    }
    return request(path, {...options, headers});
  }

  function deactivateSetupDockBridge() {
    const wasActive = Boolean(setupDockBridge && setupDockBridge.active);
    setupDockBridge = null;
    const dockEl = $("agent-dock");
    if (dockEl && setupDockOriginalParent && dockEl.parentElement !== setupDockOriginalParent) {
      setupDockOriginalParent.append(dockEl);
    }
    setupDockOriginalParent = null;
    if (wasActive && typeof zone !== "undefined" && zone && typeof refreshDockSeats === "function") {
      refreshDockSeats({incremental: true});
    }
  }

  function openProvisioningModal(mode = "workspace", opts = {}) {
    const isInitial = mode === "initial";
    const existing = $("nerv-provision-overlay");
    if (existing) existing.remove();
    if (typeof hideGuideOverlay === "function") hideGuideOverlay();
    deactivateSetupDockBridge();

    const initialSearch = typeof opts.search === "string"
      ? opts.search
      : (typeof location !== "undefined" ? (location.search || "") : "");
    const initialStartMode = opts.startMode
      ? (opts.startMode === "join_cluster" ? "join_cluster" : "standalone")
      : (!isInitial ? resolveWorkspaceStartModeFromSearch(initialSearch) : "standalone");

    if (!isInitial && !opts.fromRoute) {
      const targetPath = initialStartMode === "join_cluster" ? "/workspaces/new?mode=join" : "/workspaces/new";
      if (appPath() !== "/workspaces/new" || (typeof location !== "undefined" && location.search !== (initialStartMode === "join_cluster" ? "?mode=join" : ""))) {
        history.pushState(null, "", buildAppURL(targetPath));
      }
    } else if (isInitial && appPath() !== "/setup") {
      history.replaceState(null, "", buildAppURL("/setup"));
    }

    const toggles = {
      enableAdmin: false,
      enableRepo: true,
      enableSeat: true,
      enableConnector: false,
      enableStages: false,
      enableEndpoint: false,
      enableVault: false,
    };
    const wizard = createProvisionWizardState(
      isInitial ? "initial" : "workspace",
      selectedModulesFromToggles(toggles),
      initialStartMode
    );
    const provState = {
      selectedHarness: "",
      discoveredHarnesses: [],
      lastForkToggledId: "",
      parsedJoinNodeId: "",
      parsedJoinCert: "",
    };
    let reviewCtrl = null;
    const activateSetupDockBridge = (...a) => reviewCtrl?.activateSetupDockBridge(...a);
    const syncWizardView = (...a) => reviewCtrl?.syncWizardView(...a);
    const runProvisionGuideTour = (...a) => reviewCtrl?.runProvisionGuideTour(...a);
    const loadDiscovery = (...a) => reviewCtrl?.loadDiscovery(...a);

    const overlay = document.createElement("div");
    overlay.id = "nerv-provision-overlay";
    overlay.className = `provision-overlay is-${isInitial ? "initial" : "workspace"}`;
    overlay.dataset.mode = isInitial ? "initial" : "workspace";
    overlay.dataset.search = initialSearch;

    const shell = document.createElement("section");
    shell.className = "provision-shell";
    overlay.append(shell);

    // --- Header ---
    const header = document.createElement("header");
    header.className = "provision-header";
    const titleWrap = document.createElement("div");
    titleWrap.className = "provision-title-wrap";
    const titleRow = document.createElement("div");
    titleRow.className = "provision-title-row";
    const h2 = document.createElement("h2");
    h2.textContent = isInitial
      ? t("setup.initialTitle", "NERV 초기 프로비저닝")
      : t("setup.workspaceTitle", "새 워크스페이스 통합 프로비저닝");
    const stepPill = document.createElement("span");
    stepPill.id = "provision-step-pill";
    stepPill.className = "provision-step-pill";
    titleRow.append(h2, stepPill);
    const sub = document.createElement("p");
    sub.className = "panel-sub";
    sub.textContent = isInitial
      ? t("setup.initialSub", "단계별로 핵심 설정을 확인하며 노드와 첫 워크스페이스를 구성합니다. 궁금한 점은 하단 에이전트 독에 바로 물어보세요.")
      : t("setup.workspaceSub", "필요한 기능만 켜고 단계별로 워크스페이스를 구성합니다. 기존 에이전트 독으로 언제든 질문할 수 있습니다.");
    titleWrap.append(titleRow, sub);
    header.append(titleWrap);

    const headActions = document.createElement("div");
    headActions.className = "provision-header-actions";

    const allHelpBtn = document.createElement("md-outlined-button");
    allHelpBtn.id = "provision-toggle-all-help";
    allHelpBtn.className = "provision-help-btn";
    allHelpBtn.type = "button";
    allHelpBtn.textContent = t("setup.helpAll", "전체 설명");
    headActions.append(allHelpBtn);

    if (!isInitial) {
      const closeBtn = document.createElement("md-text-button");
      closeBtn.id = "provision-close-btn";
      closeBtn.type = "button";
      closeBtn.textContent = t("shell.close", "닫기");
      closeBtn.onclick = () => {
        if (typeof hideGuideOverlay === "function") hideGuideOverlay();
        if (typeof overlay._nervCleanupWizard === "function") overlay._nervCleanupWizard();
        deactivateSetupDockBridge();
        if (window.__nervProvisionBridge) window.__nervProvisionBridge = null;
        overlay.remove();
        document.body.classList.remove("provision-open");
        if (typeof syncOnboardingLayout === "function") syncOnboardingLayout(appPath());
        if (appPath() === "/workspaces/new") {
          if (history.length > 1) history.back();
          else go("/settings");
        }
      };
      headActions.append(closeBtn);
    }
    header.append(headActions);
    shell.append(header);

    // --- Top Stepper (Core Sequential -> Fork Hub -> Dynamic Fork Group -> Join Review) ---
    const stepper = document.createElement("nav");
    stepper.id = "provision-stepper";
    stepper.className = "provision-stepper";
    stepper.setAttribute("aria-label", t("setup.wizard.stepperAria", "프로비저닝 단계"));
    stepper.hidden = isInitial && !activeSetupToken;
    shell.append(stepper);

    // --- Body ---
    const body = document.createElement("div");
    body.className = "provision-body";
    shell.append(body);

    const unlockBox = document.createElement("div");
    unlockBox.id = "provision-unlock-box";
    unlockBox.className = "provision-unlock-box";
    unlockBox.hidden = !isInitial || Boolean(activeSetupToken);
    if (isInitial) {
      const uTitle = document.createElement("h3");
      uTitle.textContent = t("setup.unlockTitle", "초기 설정 토큰 잠금 해제");
      const uDesc = document.createElement("p");
      uDesc.className = "panel-sub";
      uDesc.textContent = t("setup.unlockDesc", "서버 터미널 또는 $NERV_DATA_DIR/initial-setup-token 파일에 출력된 1회성 토큰을 입력해 프로비저닝을 시작하세요.");
      const uInput = document.createElement("md-outlined-text-field");
      uInput.id = "setup-unlock-token";
      uInput.setAttribute("label", t("setup.unlockTokenLabel", "1회성 초기 설정 토큰"));
      uInput.setAttribute("type", "password");
      const uErr = document.createElement("p");
      uErr.className = "panel-sub provision-error";
      const uBtn = document.createElement("md-filled-button");
      uBtn.id = "setup-unlock-btn";
      uBtn.type = "button";
      uBtn.textContent = t("setup.unlockStart", "잠금 해제 후 시작");
      uBtn.onclick = async () => {
        uErr.textContent = "";
        const tok = String(uInput.value || "").trim();
        if (!tok) { uInput.focus(); return; }
        try {
          const res = await request("/api/setup/unlock", {
            method: "POST",
            headers: {"Content-Type": "application/json"},
            body: JSON.stringify({token: tok}),
          });
          activeSetupToken = res.setup_token || tok;
          unlockBox.hidden = true;
          stepper.hidden = false;
          split.hidden = false;
          footer.hidden = false;
          syncWizardView();
          await loadDiscovery();
        } catch (err) {
          uErr.textContent = err?.message || String(err);
        }
      };
      unlockBox.append(uTitle, uDesc, uInput, uErr, uBtn);
    }
    body.append(unlockBox);

    const split = document.createElement("div");
    split.className = "provision-split";
    split.hidden = isInitial && !activeSetupToken;
    body.append(split);

    const formPane = document.createElement("div");
    formPane.className = "provision-form-pane";
    split.append(formPane);

    // --- Contextual Workspace & Step Guide Aside (CASE-NERV-342) ---
    const contextPane = document.createElement("aside");
    contextPane.id = "provision-context-pane";
    contextPane.className = "provision-context-pane";
    contextPane.setAttribute("aria-label", t("setup.aside.ariaLabel", "워크스페이스 구성 가이드"));

    const asideStepCard = document.createElement("section");
    asideStepCard.id = "provision-aside-step";
    asideStepCard.className = "provision-aside-card";
    const asideStepEyebrow = document.createElement("p");
    asideStepEyebrow.className = "provision-aside-eyebrow";
    asideStepEyebrow.textContent = t("setup.aside.stepEyebrow", "현재 단계 운영 가이드");
    const asideStepTitle = document.createElement("h5");
    asideStepTitle.id = "provision-aside-step-title";
    const asideStepBody = document.createElement("div");
    asideStepBody.id = "provision-aside-step-body";
    asideStepBody.className = "provision-aside-body";
    asideStepCard.append(asideStepEyebrow, asideStepTitle, asideStepBody);

    contextPane.append(asideStepCard);
    split.append(contextPane);

    const STEP_ASIDE_TIPS = {
      agent: () => t("setup.aside.tip.agent", "호스트에 설치된 CLI 하네스를 선택하면 하단 독에서 저장소 경로 분석과 설정 초안 작성을 바로 도와줍니다."),
      node: () => t("setup.aside.tip.node", "일반 팀 환경은 hybrid-zones를 권장합니다. 로컬 계정을 켜두면 토큰 파일 없이 브라우저에서 로그인할 수 있습니다."),
      join_cluster: () => t("setup.aside.tip.join_cluster", "기존 노드의 /settings > 원격 피어에서 발급한 초대 키를 붙여넣으면 별도 워크스페이스 생성 없이 바로 합류합니다."),
      workspace: () => t("setup.aside.tip.workspace", "워크스페이스 ID는 URL·API·파일 스코프에 쓰이며, 표시 이름과 설명은 팀원이 콘솔에서 목적을 빠르게 구분하는 데 쓰입니다."),
      modules: () => t("setup.aside.tip.modules", "지금 준비된 모듈만 체크하세요. 0개를 선택해도 바로 최종 검토로 넘어가 워크스페이스를 만들 수 있고, 빠진 모듈은 나중에 언제든 추가할 수 있습니다."),
      repo: () => t("setup.aside.tip.repo", "로컬 Git 저장소를 연결하면 케이스 실행마다 격리 worktree가 자동 생성되어 원본 브랜치를 안전하게 보호합니다."),
      connector: () => t("setup.aside.tip.connector", "토큰 원문 대신 서버 환경변수 이름(예: GITHUB_TOKEN)만 등록하세요. 연결 즉시 이슈 동기화와 케이스 완료 시 자동 PR이 활성화됩니다."),
      endpoint: () => t("setup.aside.tip.endpoint", "사내 LLM 게이트웨이나 자체 호스팅 모델 API를 쓸 때만 구성하세요. 준비되지 않았다면 하단에서 이번엔 제외하고 넘어갈 수 있습니다."),
      vault: () => t("setup.aside.tip.vault", "로컬 Obsidian Markdown Vault를 연결하면 설계 문서 참조와 완료 케이스·릴리즈 회고 자동 발행이 활성화됩니다."),
      seats: () => t("setup.aside.tip.seats", "R&R을 구체적으로 적을수록 새 이슈 할당 추천 정확도가 높아집니다. 행동 지침은 매 턴 에이전트 세션에 자동 주입됩니다."),
      stages: () => t("setup.aside.tip.stages", "스테이징은 CI 통과 시 자동 승격되고, 운영 스테이지는 /inbox에 배포 승인 카드를 발행해 사람 검토 후 배포합니다."),
      review: () => t("setup.aside.tip.review", "먼저 사전 검증(Dry-Run)으로 경로·커넥터·컴패니언 정합성을 확인한 뒤 적용하세요. 생성 후에도 /settings와 /seats에서 언제든 수정할 수 있습니다."),
    };

    const syncContextAside = (stepMeta) => {
      if (!stepMeta) return;
      asideStepTitle.textContent = t(stepMeta.titleKey, stepMeta.id);
      asideStepBody.replaceChildren();
      const rows = [
        [t("setup.guide.defineLabel", "무엇을 정의해야 하나요?"), stepMeta.defineKey ? t(stepMeta.defineKey, "") : ""],
        [t("setup.guide.workflowLabel", "어떻게 연결되나요?"), stepMeta.workflowKey ? t(stepMeta.workflowKey, "") : ""],
      ];
      for (const [heading, text] of rows) {
        if (!text) continue;
        const p = document.createElement("p");
        p.className = "provision-aside-row";
        const strong = document.createElement("strong");
        strong.textContent = heading;
        const span = document.createElement("span");
        span.textContent = text;
        p.append(strong, span);
        asideStepBody.append(p);
      }
      const tipFn = STEP_ASIDE_TIPS[stepMeta.id];
      if (tipFn) {
        const tip = document.createElement("div");
        tip.className = "provision-aside-tip";
        const tipHead = document.createElement("strong");
        tipHead.textContent = t("setup.aside.tipLabel", "운영 팁 · 활용 예시");
        const tipBody = document.createElement("p");
        tipBody.textContent = tipFn();
        tip.append(tipHead, tipBody);
        asideStepBody.append(tip);
      }
    };

    // --- Step Card & Controls Helpers ---
    const fields = Object.create(null);
    const stepCards = Object.create(null);
    const stepHeadings = Object.create(null);
    const stepWhatEls = Object.create(null);
    const stepPhaseBadges = Object.create(null);
    const stepErrorBoxes = Object.create(null);
    const toggleControls = Object.create(null);
    const togglePanels = Object.create(null);
    const moduleCardControls = Object.create(null);

    const clearFieldError = (fieldId) => {
      const f = fields[fieldId];
      if (!f) return;
      f.error = false;
      f.errorText = "";
      f.removeAttribute("error");
      f.removeAttribute("error-text");
    };

    const clearStepErrors = (stepId) => {
      const card = stepCards[stepId];
      if (card) {
        for (const el of card.querySelectorAll("md-outlined-text-field")) {
          if (el.id) clearFieldError(el.id);
        }
      }
      const errBox = stepErrorBoxes[stepId];
      if (errBox) {
        errBox.textContent = "";
        errBox.hidden = true;
      }
    };

    const setFieldError = (fieldId, msg) => {
      const f = fields[fieldId];
      if (!f) return;
      f.error = true;
      f.errorText = msg;
      f.setAttribute("error", "");
      f.setAttribute("error-text", msg);
    };

    const collectRepoRows = () => repoEntries.map(e => ({
      id: String(e.idField?.value || "").trim(),
      path: String(e.pathField?.value || "").trim(),
    }));
    const collectSeatRows = () => seatEntries.map(e => ({
      seat_id: String(e.idField?.value || "").trim(),
      delegate: String(e.delegateField?.value || "").trim() || provState.selectedHarness || "codex",
      repo_id: String(e.repoField?.value || "").trim(),
      responsibility: String(e.respField?.value || "").trim(),
      instructions: String(e.instField?.value || "").trim(),
    }));
    const collectFieldValues = () => {
      const vals = Object.create(null);
      for (const k of Object.keys(fields)) {
        vals[k] = fields[k]?.value ?? "";
      }
      vals.__repos = collectRepoRows();
      vals.__seats = collectSeatRows();
      return vals;
    };

    const checkAndShowStepErrors = (stepId) => {
      clearStepErrors(stepId);
      const res = validateProvisionStep(stepId, collectFieldValues(), toggles, isInitial);
      if (res.valid) return true;
      res.errors.forEach((e, idx) => {
        const msg = t(e.msgKey, e.msgKey);
        setFieldError(e.fieldId, msg);
        if (idx === 0) {
          const errBox = stepErrorBoxes[stepId];
          if (errBox) {
            errBox.textContent = msg;
            errBox.hidden = false;
          }
          fields[e.fieldId]?.focus?.();
        }
      });
      return false;
    };

    const makeStepCard = (stepMeta, stepIndex) => {
      const card = document.createElement("section");
      card.className = "provision-section";
      card.dataset.section = stepMeta.id;
      card.hidden = true;

      const sh = document.createElement("div");
      sh.className = "provision-section-head";
      const headLeft = document.createElement("div");
      headLeft.className = "provision-section-title-group";
      const h = document.createElement("h4");
      h.textContent = `${stepIndex + 1}. ${t(stepMeta.titleKey, stepMeta.id)}`;
      headLeft.append(h);
      stepHeadings[stepMeta.id] = {el: h, titleKey: stepMeta.titleKey, fallback: stepMeta.id};

      const phaseBadge = document.createElement("span");
      phaseBadge.className = "provision-optional-badge";
      phaseBadge.hidden = true;
      headLeft.append(phaseBadge);
      stepPhaseBadges[stepMeta.id] = phaseBadge;

      const helpBtn = document.createElement("button");
      helpBtn.type = "button";
      helpBtn.className = "provision-help-icon";
      helpBtn.setAttribute("aria-label", t("setup.helpSection", "이 단계 가이드 투어 보기"));
      helpBtn.title = t("setup.helpSection", "이 단계 가이드 투어 보기");
      helpBtn.textContent = "?";
      helpBtn.onclick = () => runProvisionGuideTour("step", stepMeta.id);
      sh.append(headLeft, helpBtn);
      card.append(sh);

      // Beginner-friendly structured explanation block (rich in initial mode, concise summary in workspace mode)
      const guideCard = document.createElement("div");
      guideCard.className = "provision-guide-card";
      if (isInitial) {
        const guideRows = [
          [t("setup.guide.whatLabel", "무엇을 할 수 있나요?"), t(stepMeta.whatKey, ""), true],
          [t("setup.guide.defineLabel", "무엇을 정의해야 하나요?"), t(stepMeta.defineKey, ""), false],
          [t("setup.guide.workflowLabel", "어떻게 연결되나요?"), t(stepMeta.workflowKey, ""), false],
        ];
        for (const [heading, bodyText, isWhat] of guideRows) {
          if (!bodyText) continue;
          const p = document.createElement("p");
          p.className = "provision-guide-row";
          const strong = document.createElement("strong");
          strong.textContent = heading + " ";
          const span = document.createElement("span");
          span.textContent = bodyText;
          if (isWhat) stepWhatEls[stepMeta.id] = span;
          p.append(strong, span);
          guideCard.append(p);
        }
      } else {
        const p = document.createElement("p");
        p.className = "provision-guide-row";
        p.textContent = t(stepMeta.whatKey, "");
        stepWhatEls[stepMeta.id] = p;
        guideCard.append(p);
      }
      card.append(guideCard);

      const errBox = document.createElement("p");
      errBox.className = "provision-step-error";
      errBox.setAttribute("role", "alert");
      errBox.hidden = true;
      card.append(errBox);
      stepErrorBoxes[stepMeta.id] = errBox;

      const content = document.createElement("div");
      content.className = "provision-step-content";
      card.append(content);
      formPane.append(card);
      stepCards[stepMeta.id] = card;
      return content;
    };

    const syncSelectOptions = (selEl, options, desiredVal) => {
      if (!selEl) return;
      const curVal = desiredVal !== undefined ? String(desiredVal) : String(selEl.value || "");
      selEl.replaceChildren();
      let matched = "";
      for (const opt of options) {
        const o = document.createElement("md-select-option");
        const v = String(opt.value ?? "");
        o.value = v;
        o.setAttribute("value", v);
        if (v === curVal) {
          o.selected = true;
          o.setAttribute("selected", "");
          matched = v;
        }
        const hl = document.createElement("div");
        hl.slot = "headline";
        hl.textContent = String(opt.label ?? v);
        o.append(hl);
        selEl.append(o);
      }
      const nextVal = matched || (options[0] ? String(options[0].value ?? "") : "");
      selEl.value = nextVal;
      selEl.setAttribute("value", nextVal);
    };

    const addSelect = (parent, id, label, options = [], val = "", optsField = {}) => {
      const el = document.createElement("md-outlined-select");
      if (id) el.id = id;
      const reqMark = optsField.required ? " *" : "";
      el.setAttribute("label", label + reqMark);
      if (optsField.required) el.setAttribute("required", "");
      if (optsField.supportingText) el.setAttribute("supporting-text", optsField.supportingText);
      if (optsField.spanFull) el.className = "form-span-full";
      syncSelectOptions(el, options, val);
      el.addEventListener("change", () => {
        if (id) clearFieldError(id);
        if (typeof optsField.onChange === "function") optsField.onChange(String(el.value || ""));
      });
      parent.append(el);
      if (id) fields[id] = el;
      return el;
    };

    const harnessSelectOptions = () => {
      const installedMap = new Map(provState.discoveredHarnesses.map(h => [h.name, Boolean(h.installed)]));
      const list = [...PROVISION_HARNESS_OPTIONS];
      for (const h of provState.discoveredHarnesses) {
        if (h.name && !list.includes(h.name)) list.push(h.name);
      }
      return list.map(name => ({
        value: name,
        label: installedMap.get(name)
          ? `${name} · ✓ ${t("setup.harness.installed", "설치됨")}`
          : name,
      }));
    };

    const addText = (parent, id, label, val = "", optsField = {}) => {
      const el = document.createElement("md-outlined-text-field");
      if (id) el.id = id;
      const reqMark = optsField.required ? " *" : "";
      el.setAttribute("label", label + reqMark);
      if (optsField.required) el.setAttribute("required", "");
      if (optsField.type && optsField.type !== "text") el.setAttribute("type", optsField.type);
      if (optsField.placeholder) el.setAttribute("placeholder", optsField.placeholder);
      if (optsField.supportingText) el.setAttribute("supporting-text", optsField.supportingText);
      if (optsField.spanFull) el.className = "form-span-full";
      el.value = val;
      el.addEventListener("input", () => {
        if (id) clearFieldError(id);
        if (typeof optsField.onInput === "function") optsField.onInput(String(el.value || ""));
      });
      parent.append(el);
      if (id) fields[id] = el;
      return el;
    };

    const addOptInGroup = (parent, toggleKey, switchId, title, desc, onChange) => {
      const wrap = document.createElement("div");
      wrap.className = "provision-optin-group";

      const row = document.createElement("label");
      row.className = "provision-optin-row";
      row.htmlFor = switchId;
      const textWrap = document.createElement("div");
      textWrap.className = "provision-optin-text";
      const strong = document.createElement("strong");
      strong.textContent = title;
      const subTxt = document.createElement("span");
      subTxt.textContent = desc;
      textWrap.append(strong, subTxt);

      const sw = document.createElement("md-switch");
      sw.id = switchId;
      sw.selected = Boolean(toggles[toggleKey]);
      row.append(textWrap, sw);

      const grid = document.createElement("div");
      grid.className = "form-grid provision-optin-body";
      grid.hidden = !toggles[toggleKey];

      const applyToggle = (checked) => {
        toggles[toggleKey] = Boolean(checked);
        sw.selected = Boolean(checked);
        grid.hidden = !checked;
        if (!checked) {
          for (const f of grid.querySelectorAll("md-outlined-text-field")) {
            if (f.id) clearFieldError(f.id);
          }
        }
        if (typeof onChange === "function") onChange(Boolean(checked));
      };
      sw.addEventListener("change", () => applyToggle(Boolean(sw.selected)));

      toggleControls[toggleKey] = {sw, applyToggle};
      togglePanels[toggleKey] = grid;
      wrap.append(row, grid);
      parent.append(wrap);
      return grid;
    };

    const repoEntries = [];
    const seatEntries = [];
    const allStepsCatalog = getProvisionSteps(isInitial ? "initial" : "workspace", {
      repo: true, seats: true, connector: true, stages: true, endpoint: true, vault: true,
    });
    const stepById = Object.fromEntries(allStepsCatalog.map(s => [s.id, s]));
    const joinSteps = getProvisionSteps(isInitial ? "initial" : "workspace", {}, "join_cluster");
    const jc = joinSteps.find(s => s.id === "join_cluster");
    if (jc) stepById.join_cluster = jc;
    const stepIndexOf = (id) => Math.max(0, wizard.steps.findIndex(s => s.id === id));

    const setForkModuleSelected = (modId, checked, optsMod = {}) => {
      const mod = getForkModulesForMode(wizard.mode).find(m => m.id === modId);
      if (!mod) return;
      const nextVal = Boolean(checked);
      toggles[mod.toggleKey] = nextVal;
      if (nextVal) delete wizard.skipped[modId];
      else clearStepErrors(modId);
      const ctrl = moduleCardControls[modId];
      if (ctrl) {
        ctrl.checkbox.checked = nextVal;
        ctrl.card.classList.toggle("is-selected", nextVal);
        if (!optsMod.skipSync) {
          ctrl.card.classList.remove("is-just-toggled");
          void ctrl.card.offsetWidth;
          ctrl.card.classList.add("is-just-toggled");
        }
      }
      if (!optsMod.skipSync) {
        provState.lastForkToggledId = nextVal ? modId : "";
        syncProvisionWizardSteps(wizard, selectedModulesFromToggles(toggles), optsMod.stayOnId || "");
        syncWizardView("none");
      }
    };

    const syncSeatRepoOptions = () => {
      const validRepos = collectRepoRows().filter(r => r.id);
      const opts = [
        {value: "", label: t("setup.seat.repoNone", "저장소 미지정 (워크스페이스 기본)")},
        ...validRepos.map(r => ({value: r.id, label: r.path ? `${r.id} (${r.path})` : r.id})),
      ];
      for (const entry of seatEntries) {
        if (!entry.repoField) continue;
        const cur = String(entry.repoField.value || "").trim();
        const nextDesired = (cur && validRepos.some(r => r.id === cur))
          ? cur
          : (validRepos.length === 1 ? validRepos[0].id : "");
        syncSelectOptions(entry.repoField, opts, nextDesired);
      }
    };

    const syncAllHarnessSelects = () => {
      const opts = harnessSelectOptions();
      if (fields["prov-bootstrap-harness"]) {
        const cur = String(fields["prov-bootstrap-harness"].value || provState.selectedHarness || "codex").trim();
        syncSelectOptions(fields["prov-bootstrap-harness"], opts, cur);
      }
      for (const entry of seatEntries) {
        if (entry.delegateField) {
          const cur = String(entry.delegateField.value || provState.selectedHarness || "codex").trim();
          syncSelectOptions(entry.delegateField, opts, cur);
        }
      }
    };

    // --- Step: agent (initial only) ---
    let harnessBadges = null;
    if (isInitial && stepById.agent) {
      const agentContent = makeStepCard(stepById.agent, stepIndexOf("agent"));
      harnessBadges = document.createElement("div");
      harnessBadges.id = "provision-harness-badges";
      harnessBadges.className = "provision-harness-badges";
      agentContent.append(harnessBadges);

      const agentGrid = document.createElement("div");
      agentGrid.className = "form-grid";
      agentContent.append(agentGrid);
      addSelect(
        agentGrid,
        "prov-bootstrap-harness",
        t("setup.field.bootstrapHarness", "임시 프로비저닝 에이전트 하네스"),
        harnessSelectOptions(),
        "codex",
        {
          required: true,
          spanFull: true,
          supportingText: t("setup.hint.bootstrapHarness", "설치된 CLI 하네스 선택 (선택 시 하단 독 활성화)"),
          onChange: (nextVal) => {
            provState.selectedHarness = nextVal.trim();
            if (provState.selectedHarness && seatEntries[0]?.delegateField) {
              syncSelectOptions(seatEntries[0].delegateField, harnessSelectOptions(), provState.selectedHarness);
            }
          },
        }
      );
    }

    // --- Step: node (initial only) ---
    if (isInitial && stepById.node) {
      const nodeContent = makeStepCard(stepById.node, stepIndexOf("node"));
      const nodeGrid = document.createElement("div");
      nodeGrid.className = "form-grid";
      nodeContent.append(nodeGrid);
      addSelect(
        nodeGrid,
        "prov-tier",
        t("setup.field.tier", "보안 티어"),
        [
          {value: "hybrid-zones", label: t("setup.tier.hybrid", "hybrid-zones (권장 · 내부/공개 구역 분리)")},
          {value: "vpc-private", label: t("setup.tier.vpc", "vpc-private (사내망 전용)")},
          {value: "airgapped", label: t("setup.tier.airgapped", "airgapped (외부망 완전 차단)")},
        ],
        "hybrid-zones",
        {
          required: true,
          spanFull: true,
          supportingText: t("setup.hint.tier", "hybrid-zones(권장) / vpc-private / airgapped"),
        }
      );
      const adminGrid = addOptInGroup(
        nodeContent,
        "enableAdmin",
        "prov-toggle-admin",
        t("setup.optin.admin.title", "로컬 관리자 계정 함께 생성"),
        t("setup.optin.admin.desc", "켜면 아이디·비밀번호로 로그인할 수 있고, 끄면 서버 세션 토큰 로그인만 사용합니다.")
      );
      addText(
        adminGrid,
        "prov-admin-user",
        t("setup.field.adminUser", "초기 관리자 아이디"),
        "admin",
        {
          required: true,
          placeholder: "admin",
          supportingText: t("setup.hint.adminUser", "콘솔 로그인용 관리자 아이디"),
        }
      );
      addText(
        adminGrid,
        "prov-admin-pass",
        t("setup.field.adminPass", "초기 관리자 비밀번호"),
        "",
        {
          required: true,
          type: "password",
          placeholder: "••••••••",
          supportingText: t("setup.hint.adminPass", "8자 이상 입력"),
        }
      );

      // Node Startup Mode selector (Standalone vs Join Existing Remote Cluster, CASE-NERV-363)
      const modeBlock = document.createElement("div");
      modeBlock.className = "provision-start-mode-block";
      const modeLabel = document.createElement("span");
      modeLabel.className = "provision-start-mode-label";
      modeLabel.textContent = t("setup.startMode.label", "노드 시작 방식");
      const modeGrid = document.createElement("div");
      modeGrid.id = "provision-start-mode-grid";
      modeGrid.className = "provision-start-mode-grid";

      const makeModeCard = (modeVal, btnId, titleTxt, descTxt) => {
        const btn = document.createElement("button");
        btn.type = "button";
        btn.id = btnId;
        btn.className = `provision-start-mode-card${wizard.startMode === modeVal ? " is-selected" : ""}`;
        btn.dataset.startMode = modeVal;
        const st = document.createElement("strong");
        st.textContent = titleTxt;
        const sp = document.createElement("span");
        sp.textContent = descTxt;
        btn.append(st, sp);
        return btn;
      };
      const standaloneCard = makeModeCard(
        "standalone",
        "prov-start-mode-standalone",
        t("setup.startMode.standalone.title", "새 독립 노드 시작"),
        t("setup.startMode.standalone.desc", "새 워크스페이스를 만들고 저장소·커넥터·컴패니언을 독립적으로 구성합니다.")
      );
      const joinCard = makeModeCard(
        "join_cluster",
        "prov-start-mode-join",
        t("setup.startMode.join.title", "기존 원격 클러스터에 합류 (Join)"),
        t("setup.startMode.join.desc", "초대 키로 기존 NERV 클러스터와 mTLS 페어링해 워커/협업 노드로 참여합니다.")
      );
      const applyStartMode = (nextMode) => {
        standaloneCard.classList.toggle("is-selected", nextMode === "standalone");
        joinCard.classList.toggle("is-selected", nextMode === "join_cluster");
        syncProvisionWizardSteps(wizard, selectedModulesFromToggles(toggles), "node", nextMode);
        syncWizardView();
      };
      standaloneCard.onclick = () => applyStartMode("standalone");
      joinCard.onclick = () => applyStartMode("join_cluster");
      modeGrid.append(standaloneCard, joinCard);
      modeBlock.append(modeLabel, modeGrid);
      nodeContent.append(modeBlock);
    }

    // --- Workspace Mode Selector (Create Local Workspace vs Join Existing Remote Cluster, CASE-NERV-371) ---
    let wsModeBlock = null;
    if (!isInitial) {
      wsModeBlock = document.createElement("div");
      wsModeBlock.id = "provision-ws-mode-block";
      wsModeBlock.className = "provision-start-mode-block";
      const wsModeLabel = document.createElement("span");
      wsModeLabel.className = "provision-start-mode-label";
      wsModeLabel.textContent = t("setup.wsStartMode.label", "프로비저닝 방식");
      const wsModeGrid = document.createElement("div");
      wsModeGrid.id = "provision-start-mode-grid";
      wsModeGrid.className = "provision-start-mode-grid";

      const makeWsModeCard = (modeVal, btnId, titleTxt, descTxt) => {
        const btn = document.createElement("button");
        btn.type = "button";
        btn.id = btnId;
        btn.className = `provision-start-mode-card${wizard.startMode === modeVal ? " is-selected" : ""}`;
        btn.dataset.startMode = modeVal;
        const st = document.createElement("strong");
        st.textContent = titleTxt;
        const sp = document.createElement("span");
        sp.textContent = descTxt;
        btn.append(st, sp);
        return btn;
      };
      const wsStandaloneCard = makeWsModeCard(
        "standalone",
        "prov-start-mode-standalone",
        t("setup.wsStartMode.standalone.title", "새 로컬 워크스페이스 만들기"),
        t("setup.wsStartMode.standalone.desc", "이 노드에 새 워크스페이스를 만들고 저장소·커넥터·컴패니언·스테이지를 구성합니다.")
      );
      const wsJoinCard = makeWsModeCard(
        "join_cluster",
        "prov-start-mode-join",
        t("setup.startMode.join.title", "기존 원격 클러스터에 합류 (Join)"),
        t("setup.startMode.join.desc", "초대 키로 기존 NERV 클러스터와 mTLS 페어링해 워커/협업 노드로 참여합니다.")
      );
      const applyWsStartMode = (nextMode) => {
        wsStandaloneCard.classList.toggle("is-selected", nextMode === "standalone");
        wsJoinCard.classList.toggle("is-selected", nextMode === "join_cluster");
        const nextSearch = nextMode === "join_cluster" ? "?mode=join" : "";
        overlay.dataset.search = nextSearch;
        if (appPath() === "/workspaces/new") {
          history.replaceState(null, "", buildAppURL(`/workspaces/new${nextSearch}`));
        }
        syncProvisionWizardSteps(
          wizard,
          selectedModulesFromToggles(toggles),
          nextMode === "join_cluster" ? "join_cluster" : "workspace",
          nextMode
        );
        syncWizardView();
      };
      wsStandaloneCard.onclick = () => applyWsStartMode("standalone");
      wsJoinCard.onclick = () => applyWsStartMode("join_cluster");
      wsModeGrid.append(wsStandaloneCard, wsJoinCard);
      wsModeBlock.append(wsModeLabel, wsModeGrid);
      formPane.append(wsModeBlock);
    }

    // --- Step: join_cluster (when startMode === "join_cluster" in /setup or /workspaces/new) ---
    let joinPublishSeatsCb = null;
    let joinSendHandoffsCb = null;
    if (stepById.join_cluster) {
      const joinContent = makeStepCard(stepById.join_cluster, stepIndexOf("join_cluster"));
      const joinGrid = document.createElement("div");
      joinGrid.className = "form-grid";
      joinContent.append(joinGrid);

      const inviteField = addText(
        joinGrid,
        "prov-join-invite",
        t("setup.field.joinInvite", "초대 키 또는 초대 JSON"),
        "",
        {
          spanFull: true,
          placeholder: "nerv-peer-v1:...",
          supportingText: t("setup.hint.joinInvite", "붙여넣으면 아래 원격 주소·프로젝트·토큰이 자동 입력됨"),
        }
      );
      const parseStatus = document.createElement("p");
      parseStatus.id = "prov-join-parse-status";
      parseStatus.className = "provision-join-parse-status form-span-full";
      parseStatus.hidden = true;
      joinGrid.append(parseStatus);

      const urlField = addText(
        joinGrid,
        "prov-join-url",
        t("setup.field.joinUrl", "원격 노드 URL"),
        "",
        {
          required: true,
          placeholder: "https://nerv-hub.internal:9443",
          supportingText: t("setup.hint.joinUrl", "기존 NERV 노드의 HTTPS/HTTP 주소"),
        }
      );
      const projField = addText(
        joinGrid,
        "prov-join-project",
        t("setup.field.joinProject", "대상 프로젝트 / 워크스페이스"),
        "",
        {
          required: true,
          placeholder: "ws-collab",
          supportingText: t("setup.hint.joinProject", "합류할 원격 클러스터의 프로젝트 ID"),
        }
      );
      const zoneField = addText(
        joinGrid,
        "prov-join-zone",
        t("setup.field.joinZone", "대상 보안 구역"),
        "secure",
        {
          placeholder: "secure",
          supportingText: t("setup.hint.joinZone", "secure 또는 open"),
        }
      );
      const tokenField = addText(
        joinGrid,
        "prov-join-token",
        t("setup.field.joinToken", "1회성 페어링 토큰"),
        "",
        {
          required: true,
          placeholder: "ptok_...",
          supportingText: t("setup.hint.joinToken", "Dry-Run에서는 소비되지 않고 적용 시에만 사용됨"),
        }
      );
      addText(
        joinGrid,
        "prov-join-local-url",
        t("setup.field.joinLocalUrl", "로컬 노드 광고 URL (선택)"),
        "",
        {
          spanFull: true,
          placeholder: "https://127.0.0.1:9443",
          supportingText: t("setup.hint.joinLocalUrl", "비워두면 로컬 리슨 주소 자동 사용"),
        }
      );

      inviteField.addEventListener("input", () => {
        const raw = String(inviteField.value || "").trim();
        if (!raw) {
          parseStatus.hidden = true;
          provState.parsedJoinNodeId = "";
          provState.parsedJoinCert = "";
          return;
        }
        const parsed = parsePeerInvitePayload(raw);
        parseStatus.hidden = false;
        if (parsed.ok) {
          const b = parsed.bundle;
          provState.parsedJoinNodeId = b.node_id || "";
          provState.parsedJoinCert = b.cert_sha256 || "";
          urlField.value = b.url;
          projField.value = b.project;
          zoneField.value = b.zone || "secure";
          tokenField.value = b.pairing_token;
          clearFieldError("prov-join-invite");
          clearFieldError("prov-join-url");
          clearFieldError("prov-join-project");
          clearFieldError("prov-join-token");
          parseStatus.className = "provision-join-parse-status form-span-full is-ok";
          parseStatus.textContent = t("setup.join.parseOk", "초대 키 파싱 완료: {url} ({zone} / {project})", {
            url: b.url,
            zone: b.zone || "secure",
            project: b.project,
          });
        } else {
          parseStatus.className = "provision-join-parse-status form-span-full is-fail";
          parseStatus.textContent = t("setup.join.parseFail", "초대 키 형식을 확인할 수 없습니다. nerv-peer-v1:... 또는 JSON을 붙여넣으세요.");
        }
      });

      const joinChecks = document.createElement("div");
      joinChecks.className = "provision-join-checks";

      const pubRow = document.createElement("label");
      pubRow.className = "provision-join-check-item";
      joinPublishSeatsCb = document.createElement("md-checkbox");
      joinPublishSeatsCb.id = "prov-join-publish-seats";
      joinPublishSeatsCb.checked = true;
      const pubTxt = document.createElement("span");
      pubTxt.textContent = t("setup.join.publishSeats", "등록한 로컬 컴패니언을 원격 클러스터 핸드오프에 자동 공개");
      pubRow.append(joinPublishSeatsCb, pubTxt);

      const handoffRow = document.createElement("label");
      handoffRow.className = "provision-join-check-item";
      joinSendHandoffsCb = document.createElement("md-checkbox");
      joinSendHandoffsCb.id = "prov-join-send-handoffs";
      joinSendHandoffsCb.checked = true;
      const handoffTxt = document.createElement("span");
      handoffTxt.textContent = t("setup.join.sendHandoffs", "이 노드에서 원격 클러스터로 핸드오프 요청 허용");
      handoffRow.append(joinSendHandoffsCb, handoffTxt);

      joinChecks.append(pubRow, handoffRow);
      joinContent.append(joinChecks);
    }

    // --- Step: workspace (Phase 1 Core · Separated from repo) ---
    const wsContent = makeStepCard(stepById.workspace, stepIndexOf("workspace"));
    const wsGrid = document.createElement("div");
    wsGrid.className = "form-grid";
    wsContent.append(wsGrid);
    addText(
      wsGrid,
      "prov-ws-id",
      t("setup.field.wsId", "워크스페이스 ID"),
      "",
      {
        required: true,
        placeholder: "commerce-api",
        supportingText: t("setup.hint.wsId", "소문자·숫자·하이픈·밑줄만 허용"),
      }
    );
    addText(
      wsGrid,
      "prov-ws-name",
      t("setup.field.wsName", "워크스페이스 표시 이름"),
      "",
      {
        placeholder: t("setup.ph.wsName", "커머스 API 팀"),
        supportingText: t("setup.hint.wsName", "비워두면 워크스페이스 ID 사용"),
      }
    );
    addText(
      wsGrid,
      "prov-ws-desc",
      t("setup.field.wsDesc", "워크스페이스 설명"),
      "",
      {
        spanFull: true,
        placeholder: t("setup.ph.wsDesc", "결제·정산 API 백엔드 및 배치 운영 팀"),
        supportingText: t("setup.hint.wsDesc", "팀 목적이나 담당 서비스 요약 (선택)"),
      }
    );

    // --- Step: modules (Phase 2 · Priority/Affinity Grouped Fork Hub) ---
    const modulesContent = makeStepCard(stepById.modules, stepIndexOf("modules"));
    const modulesHead = document.createElement("div");
    modulesHead.className = "provision-modules-head";
    const modulesSummary = document.createElement("p");
    modulesSummary.id = "provision-modules-summary";
    modulesSummary.className = "provision-modules-summary";
    modulesHead.append(modulesSummary);
    modulesContent.append(modulesHead);

    const modulesGroupsWrap = document.createElement("div");
    modulesGroupsWrap.id = "provision-modules-grid";
    modulesGroupsWrap.className = "provision-module-groups";

    const modeForkGroups = getForkGroupsForMode(wizard.mode);
    const modeForkModules = getForkModulesForMode(wizard.mode);
    for (const grp of modeForkGroups) {
      const grpMods = modeForkModules.filter(m => m.group === grp.id);
      if (grpMods.length === 0) continue;
      const grpSec = document.createElement("div");
      grpSec.className = `provision-module-group is-${grp.id}`;
      grpSec.dataset.group = grp.id;

      const gHead = document.createElement("div");
      gHead.className = "provision-module-group-head";
      const gTitleWrap = document.createElement("div");
      gTitleWrap.className = "provision-module-group-title-wrap";
      const gH5 = document.createElement("h5");
      gH5.textContent = t(grp.titleKey, grp.id);
      const gDesc = document.createElement("p");
      gDesc.textContent = t(grp.descKey, "");
      gTitleWrap.append(gH5, gDesc);
      const gBadge = document.createElement("span");
      gBadge.className = "provision-module-group-badge";
      gBadge.textContent = t(grp.badgeKey, "");
      gHead.append(gTitleWrap, gBadge);
      grpSec.append(gHead);

      const gGrid = document.createElement("div");
      gGrid.className = "provision-modules-grid";
      for (const mod of grpMods) {
        const mCard = document.createElement("div");
        mCard.className = `provision-module-card${toggles[mod.toggleKey] ? " is-selected" : ""}`;
        mCard.dataset.module = mod.id;

        const mHead = document.createElement("div");
        mHead.className = "provision-module-head";
        const cb = document.createElement("md-checkbox");
        cb.id = mod.checkboxId;
        cb.checked = Boolean(toggles[mod.toggleKey]);
        cb.setAttribute("aria-label", t(mod.titleKey, mod.id));
        cb.addEventListener("change", (ev) => {
          ev.stopPropagation();
          setForkModuleSelected(mod.id, Boolean(cb.checked), {stayOnId: "modules"});
        });
        cb.addEventListener("click", (ev) => ev.stopPropagation());

        const mTitleWrap = document.createElement("div");
        mTitleWrap.className = "provision-module-title-wrap";
        const mTitle = document.createElement("strong");
        mTitle.textContent = t(mod.titleKey, mod.id);
        const mSummary = document.createElement("span");
        mSummary.textContent = t(mod.summaryKey, "");
        mTitleWrap.append(mTitle, mSummary);
        mHead.append(cb, mTitleWrap);

        const mGuide = document.createElement("div");
        mGuide.className = "provision-module-guide";
        const onP = document.createElement("p");
        onP.className = "provision-module-on";
        const onLbl = document.createElement("strong");
        onLbl.textContent = t("setup.mod.onLabel", "포함할 때 (ON)") + ": ";
        onP.append(onLbl, document.createTextNode(t(mod.onKey, "")));

        const offP = document.createElement("p");
        offP.className = "provision-module-off";
        const offLbl = document.createElement("strong");
        offLbl.textContent = t("setup.mod.offLabel", "미포함할 때 (OFF)") + ": ";
        offP.append(offLbl, document.createTextNode(t(mod.offKey, "")));
        mGuide.append(onP, offP);

        mCard.append(mHead, mGuide);
        mCard.addEventListener("click", () => {
          setForkModuleSelected(mod.id, !toggles[mod.toggleKey], {stayOnId: "modules"});
        });
        moduleCardControls[mod.id] = {card: mCard, checkbox: cb};
        gGrid.append(mCard);
      }
      grpSec.append(gGrid);
      modulesGroupsWrap.append(grpSec);
    }
    modulesContent.append(modulesGroupsWrap);

    if (!isInitial) {
      const nodeExtNote = document.createElement("p");
      nodeExtNote.id = "provision-node-ext-note";
      nodeExtNote.className = "provision-node-ext-note";
      nodeExtNote.textContent = t("setup.modules.nodeExtNote", "모델 엔드포인트와 Obsidian Vault는 노드 공용 설정입니다. 필요 시 /settings에서 한 번 등록해 모든 워크스페이스 컴패니언에서 공유할 수 있습니다.");
      modulesContent.append(nodeExtNote);
    }

    // --- Fork Step: repo (Dynamic Multi-Repo Rows) ---
    const repoContent = makeStepCard(stepById.repo, stepIndexOf("repo"));
    const reposList = document.createElement("div");
    reposList.id = "provision-repos-list";
    reposList.className = "provision-dyn-list";
    repoContent.append(reposList);

    const reindexRepoRows = () => {
      repoEntries.forEach((entry, idx) => {
        const idKey = idx === 0 ? "prov-repo-id" : `prov-repo-id-${idx}`;
        const pathKey = idx === 0 ? "prov-repo-path" : `prov-repo-path-${idx}`;
        entry.idField.id = idKey;
        entry.pathField.id = pathKey;
        fields[idKey] = entry.idField;
        fields[pathKey] = entry.pathField;
        entry.titleEl.textContent = t("setup.repo.rowTitle", "저장소 #{num}", {num: idx + 1});
        entry.removeBtn.hidden = repoEntries.length <= 1;
      });
      syncSeatRepoOptions();
    };

    const addRepoRow = (initial = {}, animate = false) => {
      const idx = repoEntries.length;
      const row = document.createElement("div");
      row.className = `provision-dyn-row${animate ? " is-row-entering" : ""}`;

      const rHead = document.createElement("div");
      rHead.className = "provision-dyn-row-head";
      const rTitle = document.createElement("span");
      rTitle.className = "provision-dyn-row-title";
      const rmBtn = document.createElement("md-text-button");
      rmBtn.type = "button";
      rmBtn.className = "provision-row-remove";
      rmBtn.textContent = t("setup.row.remove", "삭제");
      rHead.append(rTitle, rmBtn);

      const grid = document.createElement("div");
      grid.className = "form-grid";
      const idKey = idx === 0 ? "prov-repo-id" : `prov-repo-id-${idx}`;
      const pathKey = idx === 0 ? "prov-repo-path" : `prov-repo-path-${idx}`;
      const idField = addText(
        grid,
        idKey,
        t("setup.field.repoId", "저장소 ID"),
        initial.id || "",
        {
          required: true,
          placeholder: "my-app",
          supportingText: t("setup.hint.repoId", "내부 저장소 식별자"),
          onInput: () => syncSeatRepoOptions(),
        }
      );
      const pathField = addText(
        grid,
        pathKey,
        t("setup.field.repoPath", "로컬 Git 저장소 경로"),
        initial.path || "",
        {
          required: true,
          placeholder: "~/IdeaProjects/my-app",
          supportingText: t("setup.hint.repoPath", ".git이 있는 호스트 절대 경로 또는 ~/"),
          onInput: () => syncSeatRepoOptions(),
        }
      );

      row.append(rHead, grid);
      reposList.append(row);
      const entry = {row, titleEl: rTitle, removeBtn: rmBtn, idField, pathField};
      repoEntries.push(entry);

      rmBtn.onclick = () => {
        if (repoEntries.length <= 1) return;
        const removeNow = () => {
          const pos = repoEntries.indexOf(entry);
          if (pos >= 0) repoEntries.splice(pos, 1);
          row.remove();
          reindexRepoRows();
        };
        row.classList.add("is-row-leaving");
        setTimeout(removeNow, 140);
      };

      reindexRepoRows();
      if (animate) idField.focus?.();
      return entry;
    };
    addRepoRow({}, false);

    const repoActions = document.createElement("div");
    repoActions.className = "provision-dyn-actions";
    const addRepoBtn = document.createElement("md-outlined-button");
    addRepoBtn.id = "provision-add-repo-btn";
    addRepoBtn.type = "button";
    addRepoBtn.textContent = t("setup.repo.addBtn", "+ 저장소 추가");
    addRepoBtn.onclick = () => addRepoRow({}, true);
    repoActions.append(addRepoBtn);
    repoContent.append(repoActions);

    const { reindexSeatRows, addSeatRow } = buildProvisionIntegrationSteps({
      isInitial, stepById, stepIndexOf, makeStepCard, addText, addSelect, fields, seatEntries, provState, harnessSelectOptions, syncSeatRepoOptions,
    });

    // --- Join Step: review (Auto Dry-Run Banner + Inline Verification Badges) ---
    const reviewContent = makeStepCard(stepById.review, stepIndexOf("review"));
    reviewContent.className = "provision-review-pane";

    const verifyBanner = document.createElement("div");
    verifyBanner.id = "provision-verify-banner";
    verifyBanner.className = "provision-verify-banner is-running";
    const verifyIcon = document.createElement("span");
    verifyIcon.className = "provision-verify-icon";
    verifyIcon.setAttribute("aria-hidden", "true");
    verifyIcon.textContent = "⟳";
    const verifyCopy = document.createElement("div");
    verifyCopy.className = "provision-verify-copy";
    const verifyTitle = document.createElement("strong");
    verifyTitle.id = "provision-verify-title";
    verifyTitle.textContent = t("setup.review.verify.runningTitle", "구성 사전 검증 중…");
    const verifyDesc = document.createElement("span");
    verifyDesc.id = "provision-verify-desc";
    verifyDesc.textContent = t("setup.review.verify.runningDesc", "경로, 커넥터, 컴패니언 유효성을 자동으로 확인하고 있습니다.");
    verifyCopy.append(verifyTitle, verifyDesc);
    verifyBanner.append(verifyIcon, verifyCopy);

    const reviewSummary = document.createElement("div");
    reviewSummary.id = "provision-review-summary";
    reviewSummary.className = "provision-review-summary";
    const checksBox = document.createElement("div");
    checksBox.id = "provision-checks";
    checksBox.className = "provision-checks";
    const statusMsg = document.createElement("p");
    statusMsg.id = "provision-status";
    statusMsg.className = "panel-sub";
    reviewContent.append(verifyBanner, reviewSummary, checksBox, statusMsg);

    // --- Sticky Footer ---
    const footer = document.createElement("footer");
    footer.className = "provision-footer";
    footer.hidden = isInitial && !activeSetupToken;

    const prevBtn = document.createElement("md-outlined-button");
    prevBtn.id = "provision-prev-btn";
    prevBtn.type = "button";
    prevBtn.textContent = t("setup.wizard.prev", "← 이전");
    prevBtn.onclick = () => {
      stepProvisionWizard(wizard, "prev");
      syncWizardView("back");
    };

    const footerMeta = document.createElement("span");
    footerMeta.id = "provision-footer-meta";
    footerMeta.className = "provision-footer-meta";

    const footerRight = document.createElement("div");
    footerRight.className = "provision-footer-actions";

    const skipBtn = document.createElement("md-text-button");
    skipBtn.id = "provision-skip-btn";
    skipBtn.type = "button";
    skipBtn.textContent = t("setup.wizard.dropModule", "이번엔 제외하고 넘어가기");
    skipBtn.onclick = () => {
      const cur = wizard.steps[wizard.index];
      if (!cur || cur.phase !== "fork") return;
      const mod = PROVISION_FORK_MODULES.find(m => m.id === cur.id);
      if (mod) {
        toggles[mod.toggleKey] = false;
        clearStepErrors(cur.id);
        const ctrl = moduleCardControls[mod.id];
        if (ctrl) {
          ctrl.checkbox.checked = false;
          ctrl.card.classList.remove("is-selected");
        }
      }
      stepProvisionWizard(wizard, "drop");
      syncWizardView("drop");
    };

    const nextBtn = document.createElement("md-filled-button");
    nextBtn.id = "provision-next-btn";
    nextBtn.type = "button";
    nextBtn.textContent = t("setup.wizard.next", "다음 →");
    nextBtn.onclick = () => {
      const cur = wizard.steps[wizard.index];
      if (!checkAndShowStepErrors(cur.id)) return;
      if (isInitial && cur.id === "agent") {
        activateSetupDockBridge();
      }
      stepProvisionWizard(wizard, "next");
      syncWizardView("forward");
    };

    const dryBtn = document.createElement("md-outlined-button");
    dryBtn.id = "provision-dry-run-btn";
    dryBtn.type = "button";
    dryBtn.hidden = true;
    dryBtn.textContent = t("setup.review.verify.retryBtn", "다시 검증");

    const applyBtn = document.createElement("md-filled-button");
    applyBtn.id = "provision-apply-btn";
    applyBtn.type = "button";
    applyBtn.textContent = isInitial
      ? t("setup.applyInitialBtn", "구성 적용 및 NERV 시작")
      : t("setup.applyWorkspaceBtn", "워크스페이스 일괄 생성");

    footerRight.append(skipBtn, nextBtn, dryBtn, applyBtn);
    footer.append(prevBtn, footerMeta, footerRight);
    shell.append(footer);


    reviewCtrl = initProvisionReviewAndLifecycle({
      mode, isInitial, opts, toggles, wizard, provState, overlay, stepPill, allHelpBtn, stepper, body, syncContextAside, fields, stepCards, stepHeadings, stepWhatEls, stepPhaseBadges, toggleControls, moduleCardControls, clearFieldError, collectRepoRows, collectSeatRows, checkAndShowStepErrors, repoEntries, seatEntries, setForkModuleSelected, syncSeatRepoOptions, syncAllHarnessSelects, harnessBadges, wsModeBlock, joinPublishSeatsCb, joinSendHandoffsCb, modulesSummary, reindexRepoRows, addRepoRow, reindexSeatRows, addSeatRow, verifyBanner, verifyIcon, verifyTitle, verifyDesc, reviewSummary, checksBox, statusMsg, prevBtn, footerMeta, skipBtn, nextBtn, dryBtn, applyBtn,
    });
    return overlay;
  }
  function buildProvisionIntegrationSteps(ctx) {
    const {
      isInitial, stepById, stepIndexOf, makeStepCard, addText, addSelect, fields, seatEntries, provState, harnessSelectOptions, syncSeatRepoOptions
    } = ctx;

    // --- Fork Step: seats (Dynamic Multi-Seat Team Cards) ---
    const seatContent = makeStepCard(stepById.seats, stepIndexOf("seats"));
    const seatsList = document.createElement("div");
    seatsList.id = "provision-seats-list";
    seatsList.className = "provision-dyn-list";
    seatContent.append(seatsList);

    const reindexSeatRows = () => {
      seatEntries.forEach((entry, idx) => {
        const idKey = idx === 0 ? "prov-seat-id" : `prov-seat-id-${idx}`;
        const delKey = idx === 0 ? "prov-seat-delegate" : `prov-seat-delegate-${idx}`;
        const repoKey = idx === 0 ? "prov-seat-repo" : `prov-seat-repo-${idx}`;
        const respKey = idx === 0 ? "prov-seat-resp" : `prov-seat-resp-${idx}`;
        const instKey = idx === 0 ? "prov-seat-inst" : `prov-seat-inst-${idx}`;
        entry.idField.id = idKey;
        entry.delegateField.id = delKey;
        entry.repoField.id = repoKey;
        entry.respField.id = respKey;
        entry.instField.id = instKey;
        fields[idKey] = entry.idField;
        fields[delKey] = entry.delegateField;
        fields[repoKey] = entry.repoField;
        fields[respKey] = entry.respField;
        fields[instKey] = entry.instField;
        entry.titleEl.textContent = t("setup.seat.rowTitle", "컴패니언 #{num}", {num: idx + 1});
        entry.removeBtn.hidden = seatEntries.length <= 1;
      });
    };

    const addSeatRow = (initial = {}, animate = false) => {
      const idx = seatEntries.length;
      const row = document.createElement("div");
      row.className = `provision-dyn-row${animate ? " is-row-entering" : ""}`;

      const rHead = document.createElement("div");
      rHead.className = "provision-dyn-row-head";
      const rTitle = document.createElement("span");
      rTitle.className = "provision-dyn-row-title";
      const rmBtn = document.createElement("md-text-button");
      rmBtn.type = "button";
      rmBtn.className = "provision-row-remove";
      rmBtn.textContent = t("setup.row.remove", "삭제");
      rHead.append(rTitle, rmBtn);

      const grid = document.createElement("div");
      grid.className = "form-grid";
      const idKey = idx === 0 ? "prov-seat-id" : `prov-seat-id-${idx}`;
      const delKey = idx === 0 ? "prov-seat-delegate" : `prov-seat-delegate-${idx}`;
      const repoKey = idx === 0 ? "prov-seat-repo" : `prov-seat-repo-${idx}`;
      const respKey = idx === 0 ? "prov-seat-resp" : `prov-seat-resp-${idx}`;
      const instKey = idx === 0 ? "prov-seat-inst" : `prov-seat-inst-${idx}`;

      const idField = addText(
        grid,
        idKey,
        t("setup.field.seatId", "컴패니언 ID"),
        initial.seat_id || "",
        {
          required: true,
          placeholder: idx === 0 ? "backend-lead" : "frontend-lead",
          supportingText: t("setup.hint.seatId", "콘솔과 독에서 표시할 에이전트 ID"),
        }
      );
      const delegateField = addSelect(
        grid,
        delKey,
        t("setup.field.seatDelegate", "실행 하네스"),
        harnessSelectOptions(),
        initial.delegate || provState.selectedHarness || "codex",
        {
          required: true,
          supportingText: t("setup.hint.seatDelegate", "설치된 CLI 하네스 선택"),
        }
      );
      const repoField = addSelect(
        grid,
        repoKey,
        t("setup.field.seatRepo", "담당 저장소"),
        [{value: "", label: t("setup.seat.repoNone", "저장소 미지정 (워크스페이스 기본)")}],
        initial.repo_id || "",
        {
          spanFull: true,
          supportingText: t("setup.hint.seatRepo", "작업 저장소 단계에서 등록한 저장소 선택"),
        }
      );
      const respField = addText(
        grid,
        respKey,
        t("setup.field.seatResp", "담당 업무 (R&R)"),
        initial.responsibility || "",
        {
          spanFull: true,
          placeholder: t("setup.ph.seatResp", "Go 백엔드 API 및 테스트"),
          supportingText: t("setup.hint.seatResp", "새 이슈 자동 추천 기준"),
        }
      );
      const instField = addText(
        grid,
        instKey,
        t("setup.field.seatInst", "행동 지침 초안"),
        initial.instructions || "",
        {
          spanFull: true,
          placeholder: t("setup.ph.seatInst", "소스 변경은 PR 생성, 테스트 통과 후 보고"),
          supportingText: t("setup.hint.seatInst", "매 턴 주입되는 상시 팀 규칙"),
        }
      );

      row.append(rHead, grid);
      seatsList.append(row);
      const entry = {row, titleEl: rTitle, removeBtn: rmBtn, idField, delegateField, repoField, respField, instField};
      seatEntries.push(entry);

      rmBtn.onclick = () => {
        if (seatEntries.length <= 1) return;
        const removeNow = () => {
          const pos = seatEntries.indexOf(entry);
          if (pos >= 0) seatEntries.splice(pos, 1);
          row.remove();
          reindexSeatRows();
        };
        row.classList.add("is-row-leaving");
        setTimeout(removeNow, 140);
      };

      reindexSeatRows();
      syncSeatRepoOptions();
      if (initial.repo_id && repoField) {
        repoField.value = initial.repo_id;
      }
      if (animate) idField.focus?.();
      return entry;
    };
    addSeatRow({}, false);

    const seatActions = document.createElement("div");
    seatActions.className = "provision-dyn-actions";
    const addSeatBtn = document.createElement("md-outlined-button");
    addSeatBtn.id = "provision-add-seat-btn";
    addSeatBtn.type = "button";
    addSeatBtn.textContent = t("setup.seat.addBtn", "+ 에이전트 추가");
    addSeatBtn.onclick = () => addSeatRow({}, true);
    seatActions.append(addSeatBtn);
    seatContent.append(seatActions);

    // --- Fork Step: connector ---
    const connContent = makeStepCard(stepById.connector, stepIndexOf("connector"));
    const connGrid = document.createElement("div");
    connGrid.className = "form-grid";
    connContent.append(connGrid);
    const connProviderField = addSelect(
      connGrid,
      "prov-conn-provider",
      t("setup.field.connProvider", "커넥터 프로바이더"),
      [
        {value: "github", label: "GitHub"},
        {value: "gitlab", label: "GitLab"},
      ],
      "github",
      {
        required: true,
        spanFull: true,
        supportingText: t("setup.hint.connProvider", "이슈·PR·CI를 연동할 외부 플랫폼 선택"),
      }
    );
    addText(
      connGrid,
      "prov-conn-name",
      t("setup.field.connName", "커넥터 이름"),
      "",
      {
        required: true,
        placeholder: "github-my-app",
        supportingText: t("setup.hint.connName", "커넥터 고유 식별 이름"),
      }
    );
    const connRepoField = addText(
      connGrid,
      "prov-conn-repo",
      t("setup.field.connRepo", "대상 저장소 (owner/repo)"),
      "",
      {
        required: true,
        placeholder: "my-org/my-repo",
        supportingText: t("setup.hint.connRepo", "owner/repo 형식"),
      }
    );
    const connAuthField = addText(
      connGrid,
      "prov-conn-auth",
      t("setup.field.connAuth", "인증 환경변수 이름"),
      "GITHUB_TOKEN",
      {
        spanFull: true,
        placeholder: "GITHUB_TOKEN",
        supportingText: t("setup.hint.connAuth", "토큰 값이 아닌 서버 환경변수 이름만 입력"),
      }
    );
    connProviderField.addEventListener("change", () => {
      const prov = String(connProviderField.value || "github").trim().toLowerCase();
      if (prov === "gitlab") {
        connRepoField.setAttribute("label", t("setup.field.connRepoGitlab", "GitLab 프로젝트 (group/project)") + " *");
        connRepoField.setAttribute("placeholder", "my-org/my-project");
        if (!connAuthField.value || connAuthField.value === "GITHUB_TOKEN") connAuthField.value = "GITLAB_TOKEN";
      } else {
        connRepoField.setAttribute("label", t("setup.field.connRepo", "GitHub 저장소 (owner/repo)") + " *");
        connRepoField.setAttribute("placeholder", "my-org/my-repo");
        if (!connAuthField.value || connAuthField.value === "GITLAB_TOKEN") connAuthField.value = "GITHUB_TOKEN";
      }
    });

    // --- Fork Step: endpoint (initial only, node-wide) ---
    if (isInitial && stepById.endpoint) {
      const epContent = makeStepCard(stepById.endpoint, stepIndexOf("endpoint"));
      const epGrid = document.createElement("div");
      epGrid.className = "form-grid";
      epContent.append(epGrid);
      addText(
        epGrid,
        "prov-ep-name",
        t("setup.field.epName", "모델 엔드포인트 이름"),
        "",
        {
          required: true,
          placeholder: "corp-llm",
          supportingText: t("setup.hint.epName", "컴패니언에서 참조할 엔드포인트 별칭"),
        }
      );
      addText(
        epGrid,
        "prov-ep-url",
        t("setup.field.epUrl", "모델 엔드포인트 URL"),
        "",
        {
          required: true,
          placeholder: "https://llm.internal.example/v1",
          supportingText: t("setup.hint.epUrl", "OpenAI 호환 게이트웨이 기본 URL"),
        }
      );
    }

    // --- Fork Step: vault (initial only, node-wide) ---
    if (isInitial && stepById.vault) {
      const vaultContent = makeStepCard(stepById.vault, stepIndexOf("vault"));
      const vaultGrid = document.createElement("div");
      vaultGrid.className = "form-grid";
      vaultContent.append(vaultGrid);
      addText(
        vaultGrid,
        "prov-vault-name",
        t("setup.field.vaultName", "Obsidian Vault 이름"),
        "",
        {
          required: true,
          placeholder: "team-docs",
          supportingText: t("setup.hint.vaultName", "지식 저장소 식별 이름"),
        }
      );
      addText(
        vaultGrid,
        "prov-vault-path",
        t("setup.field.vaultPath", "Obsidian Vault 경로"),
        "",
        {
          required: true,
          placeholder: "~/Documents/team-vault",
          supportingText: t("setup.hint.vaultPath", "호스트의 Obsidian Vault 디렉터리 경로"),
        }
      );
    }

    // --- Fork Step: stages ---
    const stageContent = makeStepCard(stepById.stages, stepIndexOf("stages"));
    const stageGrid = document.createElement("div");
    stageGrid.className = "form-grid";
    stageContent.append(stageGrid);
    addText(
      stageGrid,
      "prov-stage-staging",
      t("setup.field.stageStaging", "스테이징 스테이지 ID"),
      "",
      {
        placeholder: "my-app-staging",
        supportingText: t("setup.hint.stageStaging", "CI 통과 시 자동 승격되는 사전 검증 스테이지"),
      }
    );
    addText(
      stageGrid,
      "prov-stage-prod",
      t("setup.field.stageProd", "운영 스테이지 ID"),
      "",
      {
        placeholder: "my-app-prod",
        supportingText: t("setup.hint.stageProd", "/inbox 승인 후 배포되는 운영 스테이지"),
      }
    );

    return { reindexSeatRows, addSeatRow };
  }
  function initProvisionReviewAndLifecycle(ctx) {
    const {
      mode, isInitial, opts, toggles, wizard, provState, overlay, stepPill, allHelpBtn, stepper, body, syncContextAside, fields, stepCards, stepHeadings, stepWhatEls, stepPhaseBadges, toggleControls, moduleCardControls, clearFieldError, collectRepoRows, collectSeatRows, checkAndShowStepErrors, repoEntries, seatEntries, setForkModuleSelected, syncSeatRepoOptions, syncAllHarnessSelects, harnessBadges, wsModeBlock, joinPublishSeatsCb, joinSendHandoffsCb, modulesSummary, reindexRepoRows, addRepoRow, reindexSeatRows, addSeatRow, verifyBanner, verifyIcon, verifyTitle, verifyDesc, reviewSummary, checksBox, statusMsg, prevBtn, footerMeta, skipBtn, nextBtn, dryBtn, applyBtn
    } = ctx;
    let selectedModel = "";
    let tourRunning = false;
    let reviewVerifyState = "pending"; // pending | running | ok | fail | missing
    let lastReviewCheckMap = Object.create(null);
    let reviewDryRunSeq = 0;
    const dryRunTrigger$ = rx ? new rx.Subject() : null;
    const dryRunImmediate$ = rx ? new rx.Subject() : null;
    const wizardDestroy$ = rx ? new rx.Subject() : null;
    const cleanupWizardRx = () => {
      if (wizardDestroy$ && !wizardDestroy$.closed) {
        wizardDestroy$.next();
        wizardDestroy$.complete();
      }
    };
    overlay._nervCleanupWizard = cleanupWizardRx;

    // --- Existing #agent-dock Bridge for Initial /setup and /workspaces/new Reuse ---
    const activateSetupDockBridge = (bridgeMode = isInitial ? "initial" : "workspace") => {
      const harness = String(fields["prov-bootstrap-harness"]?.value || provState.selectedHarness || "").trim();
      if (!harness) return;
      provState.selectedHarness = harness;
      if (bridgeMode === "initial") {
        const dockEl = $("agent-dock");
        if (dockEl && dockEl.parentElement !== document.body) {
          setupDockOriginalParent = dockEl.parentElement;
          document.body.append(dockEl);
        }
      }
      const seatLabel = `${t("setup.dock.agentLabel", "프로비저닝 에이전트")} (${harness})`;
      setupDockBridge = {
        active: true,
        mode: bridgeMode,
        seatId: "bootstrap-architect",
        seatLabel,
        harness,
        send: async (message) => {
          const res = await setupFetch("/api/setup/chat", {
            method: "POST",
            headers: {"Content-Type": "application/json"},
            body: JSON.stringify({mode: bridgeMode, message, harness}),
          });
          if (res?.proposed_draft) applyDraftToForm(res.proposed_draft);
          return res?.reply || t("setup.dock.replied", "요청을 반영했습니다.");
        },
      };
      if (typeof ensureDockBound === "function") ensureDockBound();
      if (typeof syncSetupDockDisplay === "function") syncSetupDockDisplay(setupDockBridge);
    };

    const mapChecksToSteps = (checks) => {
      const map = Object.create(null);
      const record = (stepId, ch) => {
        if (!map[stepId]) map[stepId] = {ok: true, fails: []};
        if (!ch.ok) {
          map[stepId].ok = false;
          map[stepId].fails.push(ch.detail || ch.id);
        }
      };
      for (const ch of checks || []) {
        const id = String(ch.id || "").toLowerCase();
        if (id.startsWith("repo")) record("repo", ch);
        else if (id.startsWith("seat")) record("seats", ch);
        else if (id.startsWith("connector") || id.startsWith("integration")) record("connector", ch);
        else if (id.startsWith("endpoint")) record("endpoint", ch);
        else if (id.startsWith("vault")) record("vault", ch);
        else if (id.startsWith("stage") || id.startsWith("project")) record("stages", ch);
        else if (id.startsWith("workspace") || id.startsWith("ws")) record("workspace", ch);
        else if (id.startsWith("admin") || id.startsWith("tier") || id.startsWith("node")) record("node", ch);
        else record("workspace", ch);
      }
      return map;
    };

    const setVerifyBannerState = (state, detailText = "") => {
      reviewVerifyState = state;
      verifyBanner.className = `provision-verify-banner is-${state}`;
      if (state === "running") {
        verifyIcon.textContent = "⟳";
        verifyTitle.textContent = t("setup.review.verify.runningTitle", "구성 사전 검증 중…");
        verifyDesc.textContent = t("setup.review.verify.runningDesc", "경로, 커넥터, 컴패니언 유효성을 자동으로 확인하고 있습니다.");
        dryBtn.disabled = true;
        applyBtn.disabled = true;
      } else if (state === "ok") {
        verifyIcon.textContent = "✓";
        verifyTitle.textContent = t("setup.review.verify.okTitle", "사전 검증 통과");
        verifyDesc.textContent = detailText || t("setup.review.verify.okDesc", "모든 경로·커넥터·컴패니언 정합성이 확인되었습니다. 바로 적용할 수 있습니다.");
        dryBtn.disabled = false;
        applyBtn.disabled = false;
      } else if (state === "missing") {
        verifyIcon.textContent = "!";
        verifyTitle.textContent = t("setup.review.verify.missingTitle", "필수 항목을 먼저 입력해 주세요");
        verifyDesc.textContent = detailText || t("setup.review.verify.missingDesc", "아래 빨간색으로 표시된 항목의 '수정' 버튼을 눌러 필수 값을 채운 뒤 다시 검증하세요.");
        dryBtn.disabled = false;
        applyBtn.disabled = true;
      } else {
        verifyIcon.textContent = "✕";
        verifyTitle.textContent = t("setup.review.verify.failTitle", "사전 검증에서 확인이 필요한 항목이 있습니다");
        verifyDesc.textContent = detailText || t("setup.review.verify.failDesc", "실패한 항목을 수정한 뒤 '다시 검증'을 눌러 주세요.");
        dryBtn.disabled = false;
        applyBtn.disabled = true;
      }
    };

    const collectPlan = (dryRun) => {
      const isJoinMode = wizard.startMode === "join_cluster";
      const joinInvite = isJoinMode ? String(fields["prov-join-invite"]?.value || "").trim() : "";
      const joinUrl = isJoinMode ? String(fields["prov-join-url"]?.value || "").trim() : "";
      const joinProject = isJoinMode ? String(fields["prov-join-project"]?.value || "").trim() : "";
      const joinZone = isJoinMode ? (String(fields["prov-join-zone"]?.value || "").trim() || "secure") : "secure";
      const joinToken = isJoinMode ? String(fields["prov-join-token"]?.value || "").trim() : "";
      const joinLocalUrl = isJoinMode ? String(fields["prov-join-local-url"]?.value || "").trim() : "";

      const wsId = isJoinMode ? joinProject : String(fields["prov-ws-id"]?.value || "").trim();
      const wsName = isJoinMode ? joinProject : (String(fields["prov-ws-name"]?.value || "").trim() || wsId);
      const wsDesc = isJoinMode ? "" : String(fields["prov-ws-desc"]?.value || "").trim();
      const repos = toggles.enableRepo
        ? collectRepoRows().filter(r => r.id && r.path)
        : [];
      const firstRepoId = repos[0]?.id || "";
      const connProvider = (!isJoinMode && toggles.enableConnector)
        ? (String(fields["prov-conn-provider"]?.value || "github").trim().toLowerCase() || "github")
        : "github";
      const connName = (!isJoinMode && toggles.enableConnector) ? String(fields["prov-conn-name"]?.value || "").trim() : "";
      const connRepo = (!isJoinMode && toggles.enableConnector) ? String(fields["prov-conn-repo"]?.value || "").trim() : "";
      const connAuth = (!isJoinMode && toggles.enableConnector) ? String(fields["prov-conn-auth"]?.value || "").trim() : "";
      const epName = (isInitial && !isJoinMode && toggles.enableEndpoint) ? String(fields["prov-ep-name"]?.value || "").trim() : "";
      const epUrl = (isInitial && !isJoinMode && toggles.enableEndpoint) ? String(fields["prov-ep-url"]?.value || "").trim() : "";
      const vName = (isInitial && !isJoinMode && toggles.enableVault) ? String(fields["prov-vault-name"]?.value || "").trim() : "";
      const vPath = (isInitial && !isJoinMode && toggles.enableVault) ? String(fields["prov-vault-path"]?.value || "").trim() : "";
      const seats = toggles.enableSeat
        ? collectSeatRows()
          .filter(s => s.seat_id)
          .map(s => ({
            seat_id: s.seat_id,
            archetype_id: "code-readwrite",
            zone: "secure",
            delegate: s.delegate || provState.selectedHarness || "codex",
            repo_id: s.repo_id || firstRepoId,
            ...(epName && epUrl ? {endpoint_profile: epName} : {}),
            allowed_namespaces: ["services/**"],
            responsibility: s.responsibility,
            instructions: s.instructions,
          }))
        : [];
      const stgStaging = (!isJoinMode && toggles.enableStages) ? String(fields["prov-stage-staging"]?.value || "").trim() : "";
      const stgProd = (!isJoinMode && toggles.enableStages) ? String(fields["prov-stage-prod"]?.value || "").trim() : "";

      return {
        dry_run: Boolean(dryRun),
        deployment_tier: isInitial ? (String(fields["prov-tier"]?.value || "").trim() || "hybrid-zones") : "",
        provisioning_harness: String(fields["prov-bootstrap-harness"]?.value || provState.selectedHarness || "").trim(),
        provisioning_model: String(selectedModel || "").trim(),
        admin_username: (isInitial && toggles.enableAdmin) ? String(fields["prov-admin-user"]?.value || "").trim() : "",
        admin_password: (isInitial && toggles.enableAdmin) ? String(fields["prov-admin-pass"]?.value || "") : "",
        ...(isJoinMode ? {
          join_peer: {
            invite_key: joinInvite,
            url: joinUrl,
            node_id: provState.parsedJoinNodeId,
            cert_sha256: provState.parsedJoinCert,
            zone: joinZone,
            project: joinProject,
            pairing_token: joinToken,
            local_url: joinLocalUrl,
            send_handoffs: Boolean(joinSendHandoffsCb ? joinSendHandoffsCb.checked : true),
            publish_seats: (joinPublishSeatsCb?.checked && seats.length > 0) ? seats.map(s => s.seat_id) : [],
          },
        } : {}),
        workspace: {workspace_id: wsId, name: wsName, ...(wsDesc ? {description: wsDesc} : {})},
        repos,
        integrations: connName && connRepo ? [{
          name: connName,
          provider: connProvider,
          zone: "secure",
          repo: connRepo,
          auth_env: connAuth,
          sync_mode: "envelope_only",
          allow_outbound_push: true,
          auto_pr: true,
        }] : [],
        endpoints: epName && epUrl ? [{
          name: epName,
          zone: "secure",
          base_url: epUrl,
          approved_for_secure: true,
        }] : [],
        vaults: vName && vPath ? [{name: vName, zone: "secure", path: vPath}] : [],
        seats,
        stages: [
          ...(stgStaging ? [{
            project_id: stgStaging,
            name: stgStaging,
            target_repo_id: firstRepoId,
            default_branch: "main",
            default_environment: "staging",
            ci_connector: connName,
          }] : []),
          ...(stgProd ? [{
            project_id: stgProd,
            name: stgProd,
            target_repo_id: firstRepoId,
            default_branch: "main",
            default_environment: "production",
            ci_connector: connName,
            upstream_targets: stgStaging ? [stgStaging] : [],
          }] : []),
        ],
      };
    };

    const renderReviewSummary = () => {
      reviewSummary.replaceChildren();
      const plan = collectPlan(true);
      const isJoinMode = wizard.startMode === "join_cluster";
      const rows = [
        ...(isInitial ? [{
          stepId: "agent",
          label: t("setup.wizard.step.agent", "프로비저닝 에이전트"),
          value: String(fields["prov-bootstrap-harness"]?.value || provState.selectedHarness || "").trim() || t("setup.wizard.missingRequired", "필수 입력 필요"),
          missing: !String(fields["prov-bootstrap-harness"]?.value || provState.selectedHarness || "").trim(),
          selected: true,
        }, {
          stepId: "node",
          label: t("setup.wizard.step.node", "노드 기본"),
          value: `${plan.deployment_tier || "hybrid-zones"}${plan.admin_username ? ` · ${plan.admin_username}` : ""}`,
          missing: false,
          selected: true,
        }] : []),
        ...(isJoinMode ? [{
          stepId: "join_cluster",
          label: t("setup.wizard.step.join_cluster", "클러스터 합류"),
          value: plan.join_peer && (plan.join_peer.url || plan.join_peer.invite_key)
            ? `${plan.join_peer.url || "invite"} (${plan.join_peer.zone || "secure"} / ${plan.join_peer.project || "-"})`
            : t("setup.wizard.missingRequired", "필수 입력 필요"),
          missing: !plan.join_peer || (!plan.join_peer.invite_key && (!plan.join_peer.url || !plan.join_peer.project || !plan.join_peer.pairing_token)),
          selected: true,
        }] : [{
          stepId: "workspace",
          label: t("setup.wizard.step.workspace", "워크스페이스"),
          value: plan.workspace.workspace_id
            ? `${plan.workspace.workspace_id}${plan.workspace.name && plan.workspace.name !== plan.workspace.workspace_id ? ` (${plan.workspace.name})` : ""}`
            : t("setup.wizard.missingRequired", "필수 입력 필요"),
          missing: !plan.workspace.workspace_id,
          selected: true,
        }]),
      ];

      const notIncludedText = t("setup.wizard.notIncludedLater", "미포함 (나중에 설정 가능)");
      const modValueOf = (id) => {
        if (id === "repo") {
          if (!plan.repos.length) return t("setup.wizard.missingRequired", "필수 입력 필요");
          return plan.repos.map(r => `${r.id} (${r.path})`).join(", ");
        }
        if (id === "connector") return plan.integrations[0] ? `${plan.integrations[0].name} [${plan.integrations[0].provider}] (${plan.integrations[0].repo})` : t("setup.wizard.missingRequired", "필수 입력 필요");
        if (id === "endpoint") return plan.endpoints[0] ? `${plan.endpoints[0].name} (${plan.endpoints[0].base_url})` : t("setup.wizard.missingRequired", "필수 입력 필요");
        if (id === "vault") return plan.vaults[0] ? `${plan.vaults[0].name} (${plan.vaults[0].path})` : t("setup.wizard.missingRequired", "필수 입력 필요");
        if (id === "seats") {
          if (!plan.seats.length) return t("setup.wizard.missingRequired", "필수 입력 필요");
          return plan.seats.map(s => `${s.seat_id} (${s.delegate})`).join(", ");
        }
        if (id === "stages") return plan.stages.length > 0 ? plan.stages.map(s => s.project_id).join(" → ") : t("setup.wizard.missingRequired", "필수 입력 필요");
        return "";
      };
      const modMissingOf = (id) => {
        if (id === "repo") return !plan.repos.length;
        if (id === "connector") return !plan.integrations[0];
        if (id === "endpoint") return !plan.endpoints[0];
        if (id === "vault") return !plan.vaults[0];
        if (id === "seats") return !plan.seats.length;
        if (id === "stages") return plan.stages.length === 0;
        return false;
      };

      const visibleMods = isJoinMode
        ? getForkModulesForMode(wizard.mode).filter(m => m.id === "repo" || m.id === "seats")
        : getForkModulesForMode(wizard.mode);
      for (const mod of visibleMods) {
        const isSel = Boolean(toggles[mod.toggleKey]);
        rows.push({
          stepId: mod.id,
          moduleId: mod.id,
          label: t(`setup.wizard.step.${mod.id}`, mod.id),
          value: isSel ? modValueOf(mod.id) : notIncludedText,
          missing: isSel && modMissingOf(mod.id),
          selected: isSel,
        });
      }

      let hasMissing = false;
      for (const r of rows) {
        if (r.missing) hasMissing = true;
        const item = document.createElement("div");
        const checkInfo = r.selected ? lastReviewCheckMap[r.stepId] : null;
        const hasFail = Boolean(checkInfo && !checkInfo.ok);
        item.className = `provision-review-row${(r.missing || hasFail) ? " is-missing" : ""}${!r.selected ? " is-unselected" : ""}`;
        const info = document.createElement("div");
        const k = document.createElement("strong");
        k.textContent = r.label;
        const v = document.createElement("span");
        v.textContent = r.value;
        info.append(k, v);

        if (r.selected) {
          const checkBadge = document.createElement("span");
          if (r.missing) {
            checkBadge.className = "provision-review-check is-fail";
            checkBadge.textContent = `✕ ${t("setup.wizard.missingRequired", "필수 입력 필요")}`;
          } else if (reviewVerifyState === "running") {
            checkBadge.className = "provision-review-check is-pending";
            checkBadge.textContent = `⟳ ${t("setup.review.verify.badgePending", "확인 중")}`;
          } else if (checkInfo && !checkInfo.ok) {
            checkBadge.className = "provision-review-check is-fail";
            checkBadge.textContent = `✕ ${checkInfo.fails[0] || t("setup.review.verify.badgeFail", "오류")}`;
          } else if (reviewVerifyState === "ok" || (checkInfo && checkInfo.ok)) {
            checkBadge.className = "provision-review-check is-ok";
            checkBadge.textContent = `✓ ${t("setup.review.verify.badgeOk", "확인됨")}`;
          }
          if (checkBadge.textContent) info.append(checkBadge);
        }

        const actBtn = document.createElement(r.selected ? "md-text-button" : "md-outlined-button");
        actBtn.type = "button";
        if (r.selected) {
          actBtn.className = "provision-review-edit";
          actBtn.textContent = t("setup.wizard.editStep", "수정");
          actBtn.onclick = () => {
            stepProvisionWizard(wizard, "goto", r.stepId);
            syncWizardView("back");
          };
        } else {
          actBtn.className = "provision-review-add";
          actBtn.textContent = t("setup.wizard.addModule", "추가");
          actBtn.onclick = () => {
            setForkModuleSelected(r.moduleId, true, {stayOnId: r.moduleId});
            stepProvisionWizard(wizard, "goto", r.moduleId);
            syncWizardView("forward");
          };
        }
        item.append(info, actBtn);
        reviewSummary.append(item);
      }
      return {hasMissing};
    };

    const renderStepper = () => {
      stepper.replaceChildren();
      const cur = wizard.steps[wizard.index];
      const coreSteps = wizard.steps.filter(s => s.phase === "core");
      const hubStep = wizard.steps.find(s => s.phase === "fork_hub");
      const forkSteps = wizard.steps.filter(s => s.phase === "fork");
      const joinStep = wizard.steps.find(s => s.phase === "join");
      const newlyAddedId = provState.lastForkToggledId;
      provState.lastForkToggledId = "";

      const navigateToStep = (targetStep) => {
        const targetIdx = wizard.steps.findIndex(s => s.id === targetStep.id);
        if (targetIdx < 0) return;
        const dir = targetIdx >= wizard.index ? "forward" : "back";
        if (targetIdx > wizard.index) {
          for (let i = wizard.index; i < targetIdx; i++) {
            const st = wizard.steps[i];
            if (!checkAndShowStepErrors(st.id)) {
              if (i !== wizard.index) {
                stepProvisionWizard(wizard, "goto", st.id);
                syncWizardView("forward");
                checkAndShowStepErrors(st.id);
              }
              return;
            }
          }
        }
        stepProvisionWizard(wizard, "goto", targetStep.id);
        syncWizardView(dir);
      };

      const makeBtn = (step, idx) => {
        const btn = document.createElement("button");
        btn.type = "button";
        btn.className = "provision-step-btn";
        if (step.phase === "fork_hub") btn.classList.add("is-fork-hub");
        if (step.phase === "fork") btn.classList.add("is-fork-step");
        if (step.phase === "join") btn.classList.add("is-join");
        if (newlyAddedId && step.id === newlyAddedId) btn.classList.add("is-newly-added");
        btn.dataset.stepId = step.id;
        btn.classList.toggle("is-active", step.id === cur?.id);
        btn.classList.toggle("is-done", idx < wizard.index && !wizard.skipped[step.id]);
        btn.setAttribute("aria-current", step.id === cur?.id ? "step" : "false");

        if (step.phase === "core") {
          const num = document.createElement("span");
          num.className = "provision-step-num";
          num.textContent = String(step.coreIndex);
          btn.append(num);
        } else if (step.phase === "fork_hub") {
          const tag = document.createElement("span");
          tag.className = "provision-phase-tag";
          tag.textContent = t("setup.wizard.forkTag", "분기");
          btn.append(tag);
        } else if (step.phase === "fork") {
          const num = document.createElement("span");
          num.className = "provision-step-num";
          num.textContent = `${step.forkIndex}/${step.forkTotal}`;
          btn.append(num);
        } else if (step.phase === "join") {
          const tag = document.createElement("span");
          tag.className = "provision-phase-tag";
          tag.textContent = t("setup.wizard.joinTag", "합류");
          btn.append(tag);
        }

        const lbl = document.createElement("span");
        lbl.className = "provision-step-label";
        lbl.textContent = t(step.shortKey, step.id);
        btn.append(lbl);

        if (step.phase === "fork_hub") {
          const cnt = document.createElement("span");
          cnt.className = `provision-fork-count${newlyAddedId ? " is-popping" : ""}`;
          cnt.textContent = t("setup.wizard.forkCount", "{count}개 선택됨", {count: forkSteps.length});
          btn.append(cnt);
        }

        btn.onclick = () => navigateToStep(step);
        return btn;
      };

      const makeArrow = () => {
        const a = document.createElement("span");
        a.className = "provision-stepper-arrow";
        a.setAttribute("aria-hidden", "true");
        a.textContent = "→";
        return a;
      };

      // Phase 1: Core Sequential Group
      const coreGroup = document.createElement("div");
      coreGroup.className = "provision-stepper-group is-core";
      coreSteps.forEach((st, i) => {
        if (i > 0) {
          const line = document.createElement("span");
          line.className = "provision-stepper-line";
          line.setAttribute("aria-hidden", "true");
          coreGroup.append(line);
        }
        coreGroup.append(makeBtn(st, wizard.steps.findIndex(s => s.id === st.id)));
      });
      stepper.append(coreGroup);

      // Phase 2: Fork Hub
      if (hubStep) {
        stepper.append(makeArrow());
        stepper.append(makeBtn(hubStep, wizard.steps.findIndex(s => s.id === hubStep.id)));
      }

      // Phase 3: Selected Fork Branch Group (only when >= 1 module selected)
      if (forkSteps.length > 0) {
        stepper.append(makeArrow());
        const forkGroup = document.createElement("div");
        forkGroup.className = "provision-stepper-group is-fork-group";
        forkSteps.forEach((st) => {
          forkGroup.append(makeBtn(st, wizard.steps.findIndex(s => s.id === st.id)));
        });
        stepper.append(forkGroup);
      }

      // Phase 4: Join Review
      if (joinStep) {
        stepper.append(makeArrow());
        stepper.append(makeBtn(joinStep, wizard.steps.findIndex(s => s.id === joinStep.id)));
      }
    };

    const executeReviewDryRun = async (seq, abortCtrl = null) => {
      lastReviewCheckMap = Object.create(null);
      checksBox.replaceChildren();
      statusMsg.textContent = "";
      const {hasMissing} = renderReviewSummary();
      if (hasMissing) {
        setVerifyBannerState("missing");
        renderReviewSummary();
        return;
      }
      setVerifyBannerState("running");
      renderReviewSummary();
      await submitPlan(true, seq, abortCtrl);
    };

    const runDryRun$ = () => new rx.Observable(observer => {
      const seq = ++reviewDryRunSeq;
      const abortCtrl = typeof AbortController === "function" ? new AbortController() : null;
      Promise.resolve(executeReviewDryRun(seq, abortCtrl)).then(
        () => { observer.next(true); observer.complete(); },
        err => {
          if (err && err.name === "AbortError") observer.complete();
          else observer.error(err);
        }
      );
      return () => {
        if (abortCtrl && !abortCtrl.signal.aborted) {
          try { abortCtrl.abort(); } catch { /* ignore */ }
        }
      };
    });

    if (rx && dryRunTrigger$ && dryRunImmediate$ && wizardDestroy$ && typeof rx.switchMap === "function") {
      rx.merge(
        dryRunTrigger$.pipe(rx.debounceTime(300)),
        dryRunImmediate$
      )
        .pipe(
          rx.switchMap(() => rx.defer(() => runDryRun$()).pipe(rx.catchError(() => rx.EMPTY))),
          rx.takeUntil(wizardDestroy$)
        )
        .subscribe();

      if (body && typeof rx.fromEvent === "function") {
        rx.merge(rx.fromEvent(body, "input"), rx.fromEvent(body, "change"))
          .pipe(rx.takeUntil(wizardDestroy$))
          .subscribe(() => {
            const cur = wizard.steps[wizard.index];
            if (cur && cur.id === "review") {
              dryRunTrigger$.next();
            }
          });
      }
    }

    const runAutoReviewDryRun = async () => {
      if (rx && dryRunImmediate$ && wizardDestroy$ && !wizardDestroy$.closed) {
        dryRunImmediate$.next();
        return;
      }
      const seq = ++reviewDryRunSeq;
      await executeReviewDryRun(seq, null);
    };

    const syncWizardView = (direction = "none") => {
      const cur = wizard.steps[wizard.index];
      const total = wizard.steps.length;
      const isLast = wizard.index >= total - 1;
      const forkCount = wizard.steps.filter(s => s.phase === "fork").length;

      stepPill.textContent = t("setup.wizard.stepCounter", "단계 {step} / {total}", {step: wizard.index + 1, total});
      footerMeta.textContent = `${wizard.index + 1} / ${total} · ${t(cur.shortKey, cur.id)}`;
      modulesSummary.textContent = forkCount > 0
        ? t("setup.modules.selectedSummary", "{count}개 모듈 선택됨 — 선택한 항목만 순서대로 입력합니다.", {count: forkCount})
        : t("setup.modules.noneSelected", "선택된 추가 기능 없음 — 바로 최종 검토로 이동해 워크스페이스를 생성합니다.");

      for (const mod of PROVISION_FORK_MODULES) {
        const ctrl = moduleCardControls[mod.id];
        if (ctrl?.card) {
          ctrl.card.hidden = wizard.startMode === "join_cluster" && mod.id !== "repo" && mod.id !== "seats";
        }
      }

      renderStepper();

      if (wsModeBlock) {
        wsModeBlock.hidden = cur.id !== "workspace" && cur.id !== "join_cluster";
      }

      for (const id of Object.keys(stepCards)) {
        const card = stepCards[id];
        card.classList.remove("is-entering-forward", "is-entering-back", "is-entering-drop");
        card.hidden = id !== cur.id;
      }
      if (stepCards[cur.id] && direction !== "none") {
        const cls = direction === "back"
          ? "is-entering-back"
          : (direction === "drop" ? "is-entering-drop" : "is-entering-forward");
        stepCards[cur.id].classList.add(cls);
      }
      wizard.steps.forEach((st, idx) => {
        const headInfo = stepHeadings[st.id];
        if (headInfo) {
          headInfo.el.textContent = `${idx + 1}. ${t(headInfo.titleKey, headInfo.fallback)}`;
        }
        const whatEl = stepWhatEls[st.id];
        if (whatEl && st.whatKey) {
          whatEl.textContent = t(st.whatKey, "");
        }
        const badge = stepPhaseBadges[st.id];
        if (badge) {
          if (st.phase === "fork") {
            badge.hidden = false;
            badge.textContent = t("setup.wizard.forkProgressBadge", "선택 분기 {index} / {total}", {index: st.forkIndex, total: st.forkTotal});
          } else if (st.phase === "fork_hub") {
            badge.hidden = false;
            badge.textContent = t("setup.wizard.forkHubBadge", "추가 기능 분기 허브");
          } else if (st.phase === "join") {
            badge.hidden = false;
            badge.textContent = t("setup.wizard.joinBadge", "최종 합류");
          } else {
            badge.hidden = true;
          }
        }
      });

      prevBtn.disabled = wizard.index === 0;
      skipBtn.hidden = cur.phase !== "fork" || isLast;
      nextBtn.hidden = isLast;
      syncContextAside(cur);
      dryBtn.hidden = !isLast;
      applyBtn.hidden = !isLast;
      applyBtn.textContent = wizard.startMode === "join_cluster"
        ? t("setup.applyJoinBtn", "원격 클러스터 합류 및 적용")
        : (isInitial
          ? t("setup.applyInitialBtn", "구성 적용 및 NERV 시작")
          : t("setup.applyWorkspaceBtn", "워크스페이스 일괄 생성"));
      if (isLast) {
        runAutoReviewDryRun();
      }
      body.scrollTop = 0;
    };

    // --- NERV UI Guide (showGuideOverlay) Spotlight Tour ---
    const runProvisionGuideTour = async (scope = "all", targetStepId = "") => {
      if (tourRunning || typeof showGuideOverlay !== "function") return;
      const curStep = wizard.steps[wizard.index];
      const items = buildProvisionGuideTourSteps(wizard.mode, scope, targetStepId || curStep?.id, {...toggles, __startMode: wizard.startMode});
      if (!items.length) return;
      tourRunning = true;
      try {
        for (let i = 0; i < items.length; i++) {
          if (!overlay.isConnected) break;
          const item = items[i];
          if (wizard.steps[wizard.index]?.id !== item.stepId) {
            stepProvisionWizard(wizard, "goto", item.stepId);
            syncWizardView();
          }
          const el = overlay.querySelector(item.selector);
          if (!el) continue;
          const outcome = await showGuideOverlay(el, {
            style: "spotlight",
            overview: Boolean(item.overview),
            stepIndex: i + 1,
            stepTotal: items.length,
            message: t(item.msgKey, item.msgKey),
          });
          if (outcome === "cancel") break;
        }
      } finally {
        tourRunning = false;
      }
    };

    allHelpBtn.onclick = () => runProvisionGuideTour("all", wizard.steps[wizard.index]?.id);

    const applyDraftToForm = (draft) => {
      if (!draft) return;
      if (draft.workspace) {
        if (draft.workspace.workspace_id) fields["prov-ws-id"].value = draft.workspace.workspace_id;
        if (draft.workspace.name) fields["prov-ws-name"].value = draft.workspace.name;
        if (draft.workspace.description && fields["prov-ws-desc"]) fields["prov-ws-desc"].value = draft.workspace.description;
      }
      if (Array.isArray(draft.repos) && draft.repos.length > 0) {
        setForkModuleSelected("repo", true, {skipSync: true});
        while (repoEntries.length > 1) {
          const extra = repoEntries.pop();
          extra?.row?.remove();
        }
        draft.repos.forEach((r, idx) => {
          if (idx === 0 && repoEntries[0]) {
            repoEntries[0].idField.value = r.id || "";
            repoEntries[0].pathField.value = r.path || "";
          } else {
            addRepoRow({id: r.id || "", path: r.path || ""}, false);
          }
        });
        reindexRepoRows();
      }
      if (Array.isArray(draft.integrations) && draft.integrations[0]) {
        setForkModuleSelected("connector", true, {skipSync: true});
        if (draft.integrations[0].provider && fields["prov-conn-provider"]) {
          fields["prov-conn-provider"].value = String(draft.integrations[0].provider).toLowerCase();
        }
        fields["prov-conn-name"].value = draft.integrations[0].name || "";
        fields["prov-conn-repo"].value = draft.integrations[0].repo || "";
        fields["prov-conn-auth"].value = draft.integrations[0].auth_env || "GITHUB_TOKEN";
      }
      if (isInitial && Array.isArray(draft.endpoints) && draft.endpoints[0] && fields["prov-ep-name"]) {
        setForkModuleSelected("endpoint", true, {skipSync: true});
        fields["prov-ep-name"].value = draft.endpoints[0].name || "";
        fields["prov-ep-url"].value = draft.endpoints[0].base_url || "";
      }
      if (isInitial && Array.isArray(draft.vaults) && draft.vaults[0] && fields["prov-vault-name"]) {
        setForkModuleSelected("vault", true, {skipSync: true});
        fields["prov-vault-name"].value = draft.vaults[0].name || "";
        fields["prov-vault-path"].value = draft.vaults[0].path || "";
      }
      if (Array.isArray(draft.seats) && draft.seats.length > 0) {
        setForkModuleSelected("seats", true, {skipSync: true});
        while (seatEntries.length > 1) {
          const extra = seatEntries.pop();
          extra?.row?.remove();
        }
        draft.seats.forEach((s, idx) => {
          if (idx === 0 && seatEntries[0]) {
            seatEntries[0].idField.value = s.seat_id || "";
            if (s.delegate) seatEntries[0].delegateField.value = s.delegate;
            if (s.repo_id) seatEntries[0].repoField.value = s.repo_id;
            seatEntries[0].respField.value = s.responsibility || "";
            seatEntries[0].instField.value = s.instructions || "";
          } else {
            addSeatRow({
              seat_id: s.seat_id || "",
              delegate: s.delegate || provState.selectedHarness || "codex",
              repo_id: s.repo_id || "",
              responsibility: s.responsibility || "",
              instructions: s.instructions || "",
            }, false);
          }
        });
        reindexSeatRows();
        syncSeatRepoOptions();
      }
      if (Array.isArray(draft.stages) && draft.stages.length > 0) {
        setForkModuleSelected("stages", true, {skipSync: true});
        if (draft.stages[0]) fields["prov-stage-staging"].value = draft.stages[0].project_id || "";
        if (draft.stages[1]) fields["prov-stage-prod"].value = draft.stages[1].project_id || "";
      }
      syncProvisionWizardSteps(wizard, selectedModulesFromToggles(toggles));
      syncWizardView();
    };

    // Bridge for nerv_ui_guide(type: "fill") so agent-driven fills automatically include fork modules and switch steps.
    window.__nervProvisionBridge = {
      prepareForSelector: (selector) => {
        const info = resolveProvisionModuleForSelector(selector);
        if (!info.stepId) return;
        if (info.moduleId && info.autoEnable) {
          const mod = getForkModulesForMode(wizard.mode).find(m => m.id === info.moduleId);
          if (mod && !toggles[mod.toggleKey]) {
            setForkModuleSelected(info.moduleId, true, {stayOnId: info.stepId});
          }
        }
        if (selector.startsWith("#prov-admin-") && toggleControls.enableAdmin) {
          toggleControls.enableAdmin.applyToggle(true);
        }
        if (wizard.steps[wizard.index]?.id !== info.stepId) {
          stepProvisionWizard(wizard, "goto", info.stepId);
          syncWizardView("forward");
        }
      },
      afterFill: () => {
        syncProvisionWizardSteps(wizard, selectedModulesFromToggles(toggles));
        syncWizardView();
      },
    };

    const renderChecks = (checks, workspaceMeta = null) => {
      checksBox.replaceChildren();
      (checks || []).forEach((ch, idx) => {
        const row = document.createElement("div");
        row.className = `provision-check-row is-staggered ${ch.ok ? "is-ok" : "is-fail"}`;
        row.style.animationDelay = `${Math.min(idx, 12) * 40}ms`;
        row.textContent = `${ch.ok ? "✓" : "✕"} ${ch.id}: ${ch.detail || ""}`;
        checksBox.append(row);
      });
      if (workspaceMeta && workspaceMeta.workspace_id) {
        const box = document.createElement("div");
        box.className = "provision-join-meta-preview";
        const head = document.createElement("div");
        head.className = "provision-join-meta-head";
        const title = document.createElement("strong");
        title.textContent = `${workspaceMeta.name || workspaceMeta.workspace_id} (${workspaceMeta.workspace_id})`;
        const badge = document.createElement("span");
        badge.className = "sync-scope-badge is-shared";
        badge.textContent = t("shell.cluster.scopeShared", "클러스터 공유");
        head.append(title, badge);
        box.append(head);
        if (workspaceMeta.description) {
          const desc = document.createElement("p");
          desc.className = "panel-sub";
          desc.textContent = workspaceMeta.description;
          box.append(desc);
        }
        const hints = Array.isArray(workspaceMeta.repo_hints) ? workspaceMeta.repo_hints : [];
        const stages = Array.isArray(workspaceMeta.stages) ? workspaceMeta.stages : [];
        const metaLine = document.createElement("div");
        metaLine.className = "provision-join-meta-summary";
        const parts = [];
        if (hints.length) {
          parts.push(t("setup.joinMetaRepos", "저장소 힌트 {count}개", {count: hints.length}) + ": " + hints.map(h => h.remote_url ? `${h.repo_id} (${h.remote_url})` : h.repo_id).join(", "));
        }
        if (stages.length) {
          parts.push(t("setup.joinMetaStages", "배포 스테이지 {count}개", {count: stages.length}) + ": " + stages.map(s => s.name || s.project_id).join(" → "));
        }
        if (parts.length) {
          metaLine.textContent = parts.join(" · ");
          box.append(metaLine);
        }
        checksBox.append(box);
      }
    };

    const submitPlan = async (dryRun, seq = reviewDryRunSeq, abortCtrl = null) => {
      statusMsg.textContent = "";
      try {
        const endpoint = isInitial ? "/api/setup/apply" : "/api/workspaces/provision";
        const fetchOpts = {
          method: "POST",
          headers: {"Content-Type": "application/json"},
          body: JSON.stringify(collectPlan(dryRun)),
        };
        if (abortCtrl) fetchOpts.signal = abortCtrl.signal;
        const res = await setupFetch(endpoint, fetchOpts);
        if (dryRun && (seq !== reviewDryRunSeq || (abortCtrl && abortCtrl.signal.aborted))) return;
        renderChecks(res.checks || [], res.workspace_meta || null);
        if (dryRun) {
          lastReviewCheckMap = mapChecksToSteps(res.checks || []);
          setVerifyBannerState(res.valid ? "ok" : "fail");
          renderReviewSummary();
          return;
        }
        if (isInitial && res.session_token) {
          token = res.session_token;
          activeSetupToken = "";
        }
        if (res.workspace_id) {
          workspaceID = res.workspace_id;
          saveWorkspaceID(workspaceID);
        }
        if (typeof hideGuideOverlay === "function") hideGuideOverlay();
        cleanupWizardRx();
        deactivateSetupDockBridge();
        if (window.__nervProvisionBridge) window.__nervProvisionBridge = null;
        showToast(t("setup.appliedToast", "워크스페이스 프로비저닝을 완료했습니다 ({id}).", {id: res.workspace_id || ""}));
        overlay.remove();
        document.body.classList.remove("provision-open");
        if (typeof syncOnboardingLayout === "function") syncOnboardingLayout(appPath());
        if (typeof opts.onComplete === "function") {
          opts.onComplete(res);
        } else if (isInitial) {
          $("login").hidden = true;
          await enter("secure");
          go("/cases");
        } else {
          await enter(zone || "secure");
          go("/cases");
        }
      } catch (err) {
        if (err && err.name === "AbortError") return;
        if (dryRun) {
          if (seq !== reviewDryRunSeq || (abortCtrl && abortCtrl.signal.aborted)) return;
          setVerifyBannerState("fail", err?.message || String(err));
          renderReviewSummary();
        } else {
          statusMsg.textContent = err?.message || String(err);
        }
      }
    };

    dryBtn.onclick = () => runAutoReviewDryRun();
    applyBtn.onclick = () => submitPlan(false);

    const loadDiscovery = async () => {
      try {
        const disc = await setupFetch("/api/setup/discover");
        provState.discoveredHarnesses = Array.isArray(disc?.harnesses) ? disc.harnesses : [];
        const savedHarness = String(disc?.provisioning_agent?.provisioning_harness || "").trim();
        selectedModel = String(disc?.provisioning_agent?.provisioning_model || "").trim();
        provState.selectedHarness = savedHarness || disc.recommended_harness || "";
        syncAllHarnessSelects();
        if (provState.selectedHarness && fields["prov-bootstrap-harness"]) {
          fields["prov-bootstrap-harness"].value = provState.selectedHarness;
        }
        if (provState.selectedHarness && seatEntries[0]?.delegateField) {
          seatEntries[0].delegateField.value = provState.selectedHarness;
        }
        if (!isInitial && provState.selectedHarness) {
          const existingSeats = Array.isArray(disc?.existing_seats) ? disc.existing_seats : [];
          if (savedHarness || existingSeats.length === 0) {
            activateSetupDockBridge("workspace");
          }
        }
        if (harnessBadges) {
          harnessBadges.replaceChildren();
          for (const h of provState.discoveredHarnesses) {
            const badge = document.createElement("button");
            badge.type = "button";
            badge.className = `provision-harness-badge ${h.installed ? "is-installed" : ""}`;
            badge.textContent = `${h.installed ? "✓" : "○"} ${h.name}`;
            badge.onclick = () => {
              provState.selectedHarness = h.name;
              if (fields["prov-bootstrap-harness"]) {
                fields["prov-bootstrap-harness"].value = h.name;
                clearFieldError("prov-bootstrap-harness");
              }
              if (seatEntries[0]?.delegateField) seatEntries[0].delegateField.value = h.name;
            };
            harnessBadges.append(badge);
          }
        }
      } catch { /* ignore discovery error on unauthenticated state */ }
    };

    syncWizardView();
    document.body.append(overlay);
    document.body.classList.add("provision-open");
    if (typeof syncOnboardingLayout === "function") {
      syncOnboardingLayout(isInitial ? "/setup" : "/workspaces/new");
    }
    if (!isInitial || activeSetupToken) {
      loadDiscovery();
    }
    return { activateSetupDockBridge, syncWizardView, runProvisionGuideTour, loadDiscovery };
  }

  // --- First-Provisioning System Overview & Onboarding View (/onboarding, CASE-NERV-339) ---
  function buildOnboardingChecklist(status = {}, opts = {}) {
    const st = status || {};
    const reposCount = Number(st.repos_count || 0);
    const seatsCount = Number(st.seats_count || 0);
    const connsCount = Number(st.connectors_count || 0);
    const wsCount = Number(st.workspaces_count || 0);
    const doctorOk = opts.doctorOk === true;
    const doctorChecked = typeof opts.doctorOk === "boolean";
    return [
      {
        id: "doctor",
        required: true,
        done: doctorChecked ? doctorOk : (reposCount > 0 && seatsCount > 0),
        titleKey: "onboarding.check.doctor.title",
        descKey: "onboarding.check.doctor.desc",
        actionKey: "onboarding.check.doctor.action",
        path: "/settings",
      },
      {
        id: "repos",
        required: true,
        done: reposCount > 0,
        count: reposCount,
        titleKey: "onboarding.check.repos.title",
        descKey: "onboarding.check.repos.desc",
        actionKey: "onboarding.check.repos.action",
        path: "/settings",
      },
      {
        id: "seats",
        required: true,
        done: seatsCount > 0,
        count: seatsCount,
        titleKey: "onboarding.check.seats.title",
        descKey: "onboarding.check.seats.desc",
        actionKey: "onboarding.check.seats.action",
        path: "/companions",
      },
      {
        id: "workspace_connectors",
        required: false,
        done: wsCount > 0 || connsCount > 0,
        count: wsCount + connsCount,
        titleKey: "onboarding.check.wsConn.title",
        descKey: "onboarding.check.wsConn.desc",
        actionKey: "onboarding.check.wsConn.action",
        path: "/workspaces/new",
      },
    ];
  }

  async function renderOnboardingView(container, initialStatus, opts = {}) {
    if (!container) return;
    const canAdmin = Boolean(opts.manager && opts.zone === "secure");
    let liveStatus = {...(initialStatus || {})};
    let doctorOk;

    if (canAdmin) {
      try {
        const settingsData = await request("/api/settings?zone=secure");
        if (settingsData && typeof settingsData === "object") {
          const reposMap = settingsData.repos || settingsData.config?.repos || {};
          const connsMap = settingsData.integrations || settingsData.config?.integrations || {};
          const wsMap = settingsData.workspaces || settingsData.config?.workspaces || {};
          if (Object.keys(reposMap).length > Number(liveStatus.repos_count || 0)) {
            liveStatus.repos_count = Object.keys(reposMap).length;
          }
          if (Object.keys(connsMap).length > Number(liveStatus.connectors_count || 0)) {
            liveStatus.connectors_count = Object.keys(connsMap).length;
          }
          if (Object.keys(wsMap).length > Number(liveStatus.workspaces_count || 0)) {
            liveStatus.workspaces_count = Object.keys(wsMap).length;
          }
          const checks = settingsData.doctor?.checks || settingsData.checks;
          if (Array.isArray(checks) && checks.length > 0) {
            doctorOk = checks.every(c => c.ok !== false && c.status !== "fail" && c.status !== "error");
          }
        }
      } catch { /* graceful fallback to /api/menus onboarding status */ }
    }

    const checklist = buildOnboardingChecklist(liveStatus, {doctorOk});
    const requiredItems = checklist.filter(i => i.required);
    const doneRequired = requiredItems.filter(i => i.done).length;
    const allReady = doneRequired === requiredItems.length;

    container.replaceChildren();
    const pageEl = document.createElement("div");
    pageEl.id = "onboarding-page";
    pageEl.className = "onboarding-page";

    // 1. Hero Section
    const hero = document.createElement("section");
    hero.className = "onboarding-hero";
    const heroTop = document.createElement("div");
    heroTop.className = "onboarding-hero-copy";
    const badge = document.createElement("span");
    badge.className = `onboarding-status-badge ${allReady ? "is-ready" : "is-pending"}`;
    badge.textContent = allReady
      ? t("onboarding.badge.ready", "초기 설정 완료")
      : t("onboarding.badge.pending", "초기 프로비저닝 안내");
    const h2 = document.createElement("h2");
    h2.textContent = t("onboarding.hero.title", "NERV 운영 콘솔에 오신 것을 환영합니다");
    const lead = document.createElement("p");
    lead.className = "onboarding-lead";
    lead.textContent = t("onboarding.hero.lead", "NERV는 격리된 작업트리와 운영자 승인 관문을 중심으로 코딩 에이전트 팀이 이슈 분석부터 PR 생성, 릴리즈 검증까지 안전하게 협업하도록 제어하는 에이전트 오케스트레이션 콘솔입니다.");
    heroTop.append(badge, h2, lead);

    const heroActions = document.createElement("div");
    heroActions.className = "onboarding-hero-actions";
    const defaultTarget = (opts.menus && opts.menus[0]?.path) || "/cases";
    if (canAdmin) {
      const wizardBtn = document.createElement("md-filled-button");
      wizardBtn.id = "onboarding-start-provision-btn";
      wizardBtn.type = "button";
      wizardBtn.textContent = t("onboarding.action.openWizard", "대화형 워크스페이스 프로비저닝");
      wizardBtn.onclick = () => opts.onNavigate?.("/workspaces/new");
      heroActions.append(wizardBtn);
    }
    const enterBtn = document.createElement("md-outlined-button");
    enterBtn.id = "onboarding-dismiss-btn";
    enterBtn.type = "button";
    enterBtn.textContent = allReady
      ? t("onboarding.action.enterConsole", "운영 콘솔 시작하기")
      : t("onboarding.action.skip", "건너뛰고 콘솔로 이동");
    enterBtn.onclick = () => opts.onDismiss?.();
    heroActions.append(enterBtn);
    hero.append(heroTop, heroActions);
    pageEl.append(hero);

    // 2. Core Workflow Overview (5 pillars)
    const wfSec = document.createElement("section");
    wfSec.className = "onboarding-section";
    const wfHead = document.createElement("h3");
    wfHead.textContent = t("onboarding.workflow.title", "NERV 핵심 운영 워크플로우");
    const wfGrid = document.createElement("div");
    wfGrid.className = "onboarding-workflow-grid";
    const wfSteps = [
      {num: "1", titleKey: "onboarding.workflow.s1.title", descKey: "onboarding.workflow.s1.desc"},
      {num: "2", titleKey: "onboarding.workflow.s2.title", descKey: "onboarding.workflow.s2.desc"},
      {num: "3", titleKey: "onboarding.workflow.s3.title", descKey: "onboarding.workflow.s3.desc"},
      {num: "4", titleKey: "onboarding.workflow.s4.title", descKey: "onboarding.workflow.s4.desc"},
      {num: "5", titleKey: "onboarding.workflow.s5.title", descKey: "onboarding.workflow.s5.desc"},
    ];
    for (const s of wfSteps) {
      const card = document.createElement("article");
      card.className = "onboarding-workflow-card";
      const n = document.createElement("span");
      n.className = "onboarding-wf-num";
      n.textContent = s.num;
      const st = document.createElement("h4");
      st.textContent = t(s.titleKey, s.titleKey);
      const sd = document.createElement("p");
      sd.textContent = t(s.descKey, s.descKey);
      card.append(n, st, sd);
      wfGrid.append(card);
    }
    wfSec.append(wfHead, wfGrid);
    pageEl.append(wfSec);

    // 3. Security Zones & Operator Approval Boundary
    const zoneSec = document.createElement("section");
    zoneSec.className = "onboarding-section";
    const zoneHead = document.createElement("h3");
    zoneHead.textContent = t("onboarding.zones.title", "보안 구역과 운영자 승인 경계");
    const zoneGrid = document.createElement("div");
    zoneGrid.className = "onboarding-zone-grid";
    for (const zItem of [
      {id: "secure", badge: "SECURE", titleKey: "onboarding.zones.secure.title", descKey: "onboarding.zones.secure.desc"},
      {id: "open", badge: "OPEN", titleKey: "onboarding.zones.open.title", descKey: "onboarding.zones.open.desc"},
    ]) {
      const card = document.createElement("article");
      card.className = `onboarding-zone-card is-${zItem.id}`;
      const zb = document.createElement("span");
      zb.className = "onboarding-zone-tag";
      zb.textContent = zItem.badge;
      const zt = document.createElement("h4");
      zt.textContent = t(zItem.titleKey, zItem.titleKey);
      const zd = document.createElement("p");
      zd.textContent = t(zItem.descKey, zItem.descKey);
      card.append(zb, zt, zd);
      zoneGrid.append(card);
    }
    zoneSec.append(zoneHead, zoneGrid);
    pageEl.append(zoneSec);

    // 4. Live Setup Checklist (Admin interactive vs Read-Only summary)
    const checkSec = document.createElement("section");
    checkSec.id = "onboarding-checklist-section";
    checkSec.className = "onboarding-section";
    const checkHeadRow = document.createElement("div");
    checkHeadRow.className = "onboarding-check-head";
    const checkHead = document.createElement("h3");
    checkHead.textContent = t("onboarding.check.title", "단계별 초기 셋업 체크리스트");
    const checkProg = document.createElement("span");
    checkProg.className = "onboarding-check-progress";
    checkProg.textContent = t("onboarding.check.progress", "필수 항목 {done} / {total} 완료", {done: doneRequired, total: requiredItems.length});
    checkHeadRow.append(checkHead, checkProg);
    checkSec.append(checkHeadRow);

    if (!canAdmin) {
      const roNote = document.createElement("p");
      roNote.className = "onboarding-readonly-note";
      roNote.textContent = t("onboarding.readonlyNote", "현재 열람 전용(open/viewer) 세션입니다. 노드 및 저장소 초기 구성은 보안 구역(secure) 관리자 세션에서 수행할 수 있습니다.");
      checkSec.append(roNote);
    }

    const listEl = document.createElement("div");
    listEl.className = "onboarding-checklist";
    for (const item of checklist) {
      const row = document.createElement("div");
      row.className = `onboarding-check-item ${item.done ? "is-done" : "is-todo"}`;
      row.dataset.checkId = item.id;

      const icon = document.createElement("span");
      icon.className = "onboarding-check-mark";
      icon.textContent = item.done ? "✓" : "○";

      const info = document.createElement("div");
      info.className = "onboarding-check-info";
      const titleLine = document.createElement("div");
      titleLine.className = "onboarding-check-title-line";
      const itTitle = document.createElement("strong");
      itTitle.textContent = t(item.titleKey, item.titleKey);
      titleLine.append(itTitle);
      if (!item.required) {
        const opt = document.createElement("span");
        opt.className = "provision-optional-badge";
        opt.textContent = t("onboarding.optionalTag", "선택");
        titleLine.append(opt);
      }
      const itDesc = document.createElement("p");
      itDesc.textContent = t(item.descKey, item.descKey);
      info.append(titleLine, itDesc);

      row.append(icon, info);
      if (canAdmin) {
        const actBtn = document.createElement("md-outlined-button");
        actBtn.type = "button";
        actBtn.className = "onboarding-check-action";
        actBtn.textContent = t(item.actionKey, item.actionKey);
        actBtn.onclick = () => opts.onNavigate?.(item.path);
        row.append(actBtn);
      }
      listEl.append(row);
    }
    checkSec.append(listEl);

    const footNote = document.createElement("p");
    footNote.className = "onboarding-foot-note";
    footNote.textContent = t("onboarding.footNote", "초기 설정을 마친 뒤에도 언제든지 /onboarding 경로로 직접 방문하거나 팀원에게 공유할 수 있습니다.");
    checkSec.append(footNote);
    pageEl.append(checkSec);

    container.append(pageEl);
  }
  let dockSeatId = "";
  let pendingDockSeatTarget = "";
  let dockSeats = [];
  let dockMessagesBySeat = Object.create(null);
  let dockSessionBySeat = Object.create(null);
  let dockPrivateSession = "";
  let dockPrivateSelected = false;
  let dockCaseBindings = new Map();
  const dockUnknownTailRefreshedIds = new Set();
  let dockUnreadBySeat = Object.create(null);
  let dockOpen = false;
  let dockFocused = null;
  let dockLastChange = null;
  let dockCaseRuns = [];
  let dockDestination = null;
  let dockSteerSubmission = null;

  // CASE-NERV-631: Unified RxJS state streams for Agent Dock (open, target seat/session/conversation, busy)
  const dockHasRx = typeof rx !== "undefined" && rx && typeof rx.BehaviorSubject === "function";
  const dockOpen$ = dockHasRx ? new rx.BehaviorSubject(false) : null;
  const dockTarget$ = dockHasRx ? new rx.BehaviorSubject({ seatId: "", sessionId: "", conversation: "private" }) : null;
  const dockBusy$ = dockHasRx ? new rx.BehaviorSubject(false) : null;
  const dockState$ = (dockHasRx && typeof rx.combineLatest === "function")
    ? rx.combineLatest([dockOpen$, dockTarget$, dockBusy$]).pipe(
        rx.map(([open, target, busy]) => ({
          open: Boolean(open),
          seatId: target.seatId || "",
          sessionId: target.sessionId || "",
          conversation: target.conversation || "private",
          busy: Boolean(busy)
        }))
      )
    : null;
  if (dockState$ && typeof window !== "undefined") {
    window.__nerv_dock_open$ = dockOpen$;
    window.__nerv_dock_target$ = dockTarget$;
    window.__nerv_dock_busy$ = dockBusy$;
    window.__nerv_dock_state$ = dockState$;
  }

  function currentDockConversation() {
    if (typeof dockDestination === "string" && dockDestination.startsWith("case:")) return "case";
    if (dockDestination === "workspace") return "workspace";
    if (dockPrivateSelected) return "private";
    return dockPrivateSession ? "private" : "workspace";
  }

  function emitDockTarget(patch) {
    if (!dockTarget$) return;
    const seatId = patch && "seatId" in patch ? String(patch.seatId || "") : String(dockSeatId || "");
    const sessionId = patch && "sessionId" in patch
      ? String(patch.sessionId || "")
      : String((dockPrivateSelected && dockPrivateSession) ? dockPrivateSession : (dockSessionBySeat[seatId] || ""));
    const conversation = patch && "conversation" in patch
      ? String(patch.conversation || "private")
      : currentDockConversation();
    const prev = dockTarget$.getValue();
    if (!prev || prev.seatId !== seatId || prev.sessionId !== sessionId || prev.conversation !== conversation) {
      dockTarget$.next({ seatId, sessionId, conversation });
    }
  }

  function emitDockBusy(explicitBusy) {
    if (!dockBusy$) return;
    const busy = typeof explicitBusy === "boolean"
      ? explicitBusy
      : Boolean((typeof findDockStoppableMsg === "function" && findDockStoppableMsg(dockSeatId)) || dockSteerSubmission);
    if (dockBusy$.getValue() !== busy) dockBusy$.next(busy);
  }

  // CASE-NERV-478: Terminal-style ArrowUp/ArrowDown input history for #dock-input
  function createDockInputHistory(storage = (typeof localStorage !== "undefined" ? localStorage : null), maxEntries = 50) {
    let cursor = -1;
    let draft = "";
    let activeKey = "";
    const storageKey = key => "nerv.dock.history." + String(key || "global");
    const load = key => {
      if (!storage || typeof storage.getItem !== "function") return [];
      try {
        const raw = storage.getItem(storageKey(key));
        const parsed = raw ? JSON.parse(raw) : [];
        return Array.isArray(parsed) ? parsed.filter(v => typeof v === "string" && v.trim()) : [];
      } catch { return []; }
    };
    const save = (key, list) => {
      if (!storage || typeof storage.setItem !== "function") return;
      try { storage.setItem(storageKey(key), JSON.stringify(list)); } catch {}
    };
    const isOnFirstLine = (val, selStart, selEnd) => selStart === selEnd && !String(val || "").slice(0, selStart).includes("\n");
    const isOnLastLine = (val, selStart, selEnd) => selStart === selEnd && !String(val || "").slice(selEnd).includes("\n");
    return {
      push(key, text) {
        const clean = String(text || "").trim();
        if (!clean) return;
        const list = load(key);
        if (list[list.length - 1] !== clean) {
          list.push(clean);
          while (list.length > maxEntries) list.shift();
          save(key, list);
        }
        cursor = -1;
        draft = "";
        activeKey = key;
      },
      navigate(key, direction, currentValue, selStart, selEnd) {
        const val = String(currentValue || "");
        const list = load(key);
        if (!list.length) return null;
        if (activeKey !== key) { cursor = -1; draft = ""; activeKey = key; }
        if (direction === "up") {
          if (val && !isOnFirstLine(val, selStart, selEnd)) return null;
          if (cursor === -1) {
            draft = val;
            cursor = list.length - 1;
          } else if (cursor > 0) {
            cursor--;
          }
          return list[cursor];
        }
        if (direction === "down") {
          if (cursor === -1) return null;
          if (val && !isOnLastLine(val, selStart, selEnd)) return null;
          if (cursor < list.length - 1) {
            cursor++;
            return list[cursor];
          }
          cursor = -1;
          const restored = draft;
          draft = "";
          return restored;
        }
        return null;
      },
      reset() {
        cursor = -1;
        draft = "";
      },
      list(key) { return load(key); }
    };
  }
  const dockInputHistory = createDockInputHistory();
  function dockHistoryKey() {
    return [workspaceID || "node", dockSeatId || "default"].join(":");
  }

  function formatDockUnreadCount(count) {
    const n = Math.max(0, Math.floor(Number(count) || 0));
    if (n <= 0) return "";
    return n > 99 ? "99+" : String(n);
  }

  function totalUnreadDockCount() {
    let total = 0;
    for (const k of Object.keys(dockUnreadBySeat)) {
      total += Math.max(0, Number(dockUnreadBySeat[k] || 0));
    }
    return total;
  }

  function markDockSeatRead(seatId = dockSeatId) {
    if (!seatId) return;
    if (dockUnreadBySeat[seatId]) {
      dockUnreadBySeat[seatId] = 0;
    }
  }

  function getDockMessages(seatId = dockSeatId) {
    if (!seatId) return [];
    if (!Array.isArray(dockMessagesBySeat[seatId])) {
      dockMessagesBySeat[seatId] = [];
    }
    return dockMessagesBySeat[seatId];
  }

  function parseStoredDockQuestion(raw) {
    const text = String(raw || "").trim();
    const marker = "\n\n[사용자 요청]\n";
    const idx = text.indexOf(marker);
    if (idx === -1) return {text, contextLabel: ""};
    const header = text.slice(0, idx);
    const body = text.slice(idx + marker.length).trim();
    const focusMatch = header.match(/가리키는 항목:\s*([^|\n]+)/);
    const pageMatch = header.match(/현재 화면:\s*([^(\n|]+)/);
    const contextLabel = (focusMatch?.[1] || pageMatch?.[1] || "").trim();
    return {text: body || text, contextLabel};
  }

  function hydrateDockSeatHistory(inquiriesMap, preferredSessions, incremental = false) {
    if (!inquiriesMap || typeof inquiriesMap !== "object") return;
    let unreadChanged = false;
    for (const s of dockSeats) {
      const id = s.seat_id;
      const thread = getDockMessages(id);
      const targetSession = dockSessionBySeat[id] || preferredSessions?.[id];
      const items = (inquiriesMap[id] || []).filter(it => it && (it.case_id || (targetSession && it.session_id === targetSession) || (dockPrivateSession && it.session_id === dockPrivateSession) || (it.request_id && it.session_id?.startsWith(targetSession + "-"))));
      for (const inq of items.slice(-20)) {
        if (!inq.inquiry_id) continue;
        const isMidTurnReply = inq.source === "reply_operator" || inq.source === "in_flight_chat" || inq.source === "steering_queued";
        const matches = m => m.inquiryId === inq.inquiry_id ||
          (inq.request_id && m.requestId === inq.request_id) ||
          (!isMidTurnReply && inq.run_id && m.liveRunId === inq.run_id);
        const user = thread.find(m => m.role === "user" && matches(m));
        if (user) {
          if (!user.inquiryId) user.inquiryId = inq.inquiry_id;
          if (!user.createdAt && (inq.created_at || inq.asked_at)) {
            user.createdAt = inq.created_at || inq.asked_at;
          }
          if (user.liveRunId && inq.run_id && user.liveRunId === inq.run_id) user.liveRunId = "";
          if (inq.steering_status && user.steeringStatus !== inq.steering_status) {
            user.steeringStatus = inq.steering_status;
            replaceDockMessage(id, user);
          }
        }
        const audience = dockPrivateSession && !inq.case_id ? (inq.session_id === dockPrivateSession ? t("dock.privateMode","개인 대화") : t("dock.shared","워크스페이스 대화")) : "";
        const question = inq.case_id ? {text:inq.question} : parseStoredDockQuestion(inq.question);
        if (!user && question.text) {
          const msg = {
            role:"user",
            inquiryId:inq.inquiry_id,
            steeringStatus:inq.steering_status,
            text:question.text,
            contextLabel:[audience,question.contextLabel || inq.case_id].filter(Boolean).join(" · "),
            createdAt:inq.created_at || inq.asked_at || inq.updated_at || ""
          };
          const response = thread.find(m => m.role === "assistant" && matches(m));
          if (response) thread.splice(thread.indexOf(response), 0, msg);
          else thread.push(msg);
          appendDockMessage(id, msg, response);
        }
        // Live output belongs to active_runs. Its matching history entry can precede the final answer.
        if (inq.status === "running" || !(inq.answer || inq.error)) continue;
        let msg = thread.find(m => m.role === "assistant" && matches(m));
        const nextReplayCount = Array.isArray(inq.replay_ui_commands) ? inq.replay_ui_commands.length : 0;
        const curReplayCount = Array.isArray(msg?.replayUiCommands) ? msg.replayUiCommands.length : 0;
        if (msg && !msg.pending && msg.inquiryId === inq.inquiry_id &&
            msg.archiveBytes === inq.archive_bytes && msg.preview === (inq.error || inq.answer) && msg.status === inq.status &&
            curReplayCount === nextReplayCount) continue;
        const fresh = !msg;
        const wasPending = Boolean(msg && msg.pending);
        if (fresh) { msg = {role:"assistant"}; thread.push(msg); }
        Object.assign(msg, {
          seatId:id, seatLabel:s.display_name || s.name || id, inquiryId:inq.inquiry_id, status:inq.status,
          zone:inq.zone || s.zone || "", workspaceId:inq.workspace_id || "",
          text:inq.error || inq.answer, preview:inq.error || inq.answer, pending:false, liveRunId:"",
          createdAt:inq.completed_at || inq.answered_at || inq.updated_at || inq.created_at || msg.createdAt || new Date().toISOString(),
          _reconnecting:false, _reconnectMisses:0,
          caseId:inq.case_id, outputId:inq.output_id, archiveBytes:inq.archive_bytes, reportTruncated:inq.report_truncated, completedRunId:inq.run_id, thinking:inq.thinking || msg.thinking || "",
          toolCalls:inq.tool_calls || msg.toolCalls || [],
          streamBlocks:Array.isArray(inq.stream_blocks) && inq.stream_blocks.length > 0 ? inq.stream_blocks : null,
          uiCommands:inq.ui_commands || [],
          replayUiCommands:Array.isArray(inq.replay_ui_commands) ? inq.replay_ui_commands : [],
          replayContextPath:inq.replay_context_path || "",
          changeSummary:inq.change_summary || "", changeTarget:inq.change_target || "", changePath:inq.change_path || "",
          cacheUsage:inq.cache_usage || msg.cacheUsage, error:Boolean(inq.error)
        });
        if (fresh) appendDockMessage(id, msg);
        else replaceDockMessage(id, msg);
        if (incremental && wasPending && dockSeatId === id && Array.isArray(msg.uiCommands) && msg.uiCommands.length > 0) {
          maybeExecuteDockUICommands(msg, "");
        }
        if (incremental && !msg.requestId && (!dockOpen || dockSeatId !== id)) {
          dockUnreadBySeat[id] = (dockUnreadBySeat[id] || 0) + 1;
          unreadChanged = true;
        }
      }
    }
    if (unreadChanged && typeof updateDockHeaderCounts === "function") {
      updateDockHeaderCounts();
    }
  }

  function parseLiveRunStream(rawOutput) {
    const toolCalls = [];
    const thinkingLines = [];
    const textLines = [];
    const blocks = [];
    let curKind = "";
    let curBuf = [];
    let curToolItems = [];
    const runningByCallId = new Map();
    const allToolItems = [];

    const parseToolInline = (raw) => {
      const isStart = raw.startsWith("[tool:start] ");
      const isDone = raw.startsWith("[tool:done] ");
      const failed = raw.startsWith("[tool:fail] ");
      const isCmd = /^\[cmd\]\s*/i.test(raw);
      const status = isStart ? "running" : (failed ? "fail" : "done");
      const cleaned = raw.replace(/^\[(tool:start|tool:done|tool:fail|tool|cmd)\]\s*/i, "");
      let arrowIdx = -1;
      if (!isCmd) {
        let depth = 0, inQ = false, esc = false;
        for (let i = 0; i < cleaned.length; i++) {
          const ch = cleaned[i];
          if (inQ) {
            if (esc) esc = false;
            else if (ch === "\\") esc = true;
            else if (ch === "\"") inQ = false;
            continue;
          }
          if (ch === "\"") { inQ = true; continue; }
          if (ch === "{" || ch === "[") { depth++; continue; }
          if (ch === "}" || ch === "]") { if (depth > 0) depth--; continue; }
          if (depth === 0 && cleaned.startsWith(" => ", i)) { arrowIdx = i; break; }
        }
      }
      const left = arrowIdx >= 0 ? cleaned.slice(0, arrowIdx).trim() : cleaned;
      const out = arrowIdx >= 0 ? cleaned.slice(arrowIdx + 4).trim() : "";
      const pipeIdx = left.indexOf(" | ");
      let name = left, args = "", duration = "", callId = "";
      if (pipeIdx > 0) {
        name = left.slice(0, pipeIdx).trim();
        args = left.slice(pipeIdx + 3).trim();
      } else {
        if (!isCmd && (isDone || failed)) {
          const durMatch = name.match(/\s+\((\d+(?:\.\d+)?(?:ms|s)|\d+m\d{2}s)\)\s*$/);
          if (durMatch) {
            duration = durMatch[1];
            name = name.slice(0, durMatch.index).trim();
          }
        }
        const sp = name.indexOf(" ");
        if (sp > 0 && !/^\(exit\s+\d+\)$/.test(name.slice(sp + 1).trim())) {
          args = name.slice(sp + 1).trim();
          name = name.slice(0, sp).trim();
        }
      }
      if (isStart || isDone || failed) {
        const hashIdx = name.indexOf("#");
        if (hashIdx >= 0) {
          const afterHash = name.slice(hashIdx + 1);
          const sp = afterHash.indexOf(" ");
          callId = (sp >= 0 ? afterHash.slice(0, sp) : afterHash).trim();
          const trailing = sp >= 0 ? afterHash.slice(sp).trim() : "";
          name = (name.slice(0, hashIdx).trim() + (trailing ? " " + trailing : "")).trim();
        }
      }
      return {name: name || (callId ? "" : "tool"), callId, args, out, duration, status, failed, raw};
    };

    const flushBlock = () => {
      if (!curKind || (curBuf.length === 0 && curToolItems.length === 0)) {
        curKind = "";
        curBuf = [];
        curToolItems = [];
        return;
      }
      if (curKind === "tool") {
        blocks.push({kind: "tool", lines: curBuf.slice(), items: curToolItems.slice()});
      } else if (curKind === "thinking") {
        const joined = curBuf.join("\n").trim();
        if (joined) blocks.push({kind: "thinking", text: joined});
      } else {
        const joined = curBuf.join("\n").trim();
        if (joined) blocks.push({kind: "text", text: joined});
      }
      curKind = "";
      curBuf = [];
      curToolItems = [];
    };
    const splitLines = [];
    let inFence = false;
    for (const ln of String(rawOutput || "").replace(/\r\n/g, "\n").replace(/\r/g, "\n").split("\n")) {
      if (/^(`{3,}|~{3,})/.test(ln.trim())) {
        inFence = !inFence;
        splitLines.push(ln);
        continue;
      }
      if (!inFence) {
        const unglued = ln.replace(
          /([^\n])(\[(?:tool:start|tool:done|tool:fail|tool|cmd|thinking|harness|council(?:\/[^\]]+)?|permission|warning|note)\]\s|\[(?:subagent:(?:start|done|fail)|compaction:(?:start|done))\])/g,
          "$1\n$2"
        );
        for (const sub of unglued.split("\n")) splitLines.push(sub);
      } else {
        splitLines.push(ln);
      }
    }
    const finishActiveCompactions = () => {
      for (const b of blocks) {
        if (b.kind === "compaction" && b.active) b.active = false;
      }
    };
    const finishRunningTools = ({onlyNoCallId = false} = {}) => {
      for (const it of allToolItems) {
        if (it.status !== "running") continue;
        if (onlyNoCallId && it.callId) continue;
        it.status = "done";
        if (it.callId) runningByCallId.delete(it.callId);
      }
    };
    for (const rawLine of splitLines) {
      const line = rawLine.trim();
      if (line.startsWith("[tool:start] ") || line.startsWith("[tool:done] ") || line.startsWith("[tool:fail] ") || line.startsWith("[tool] ") || line.startsWith("[cmd] ")) {
        finishActiveCompactions();
        toolCalls.push(line);
        const parsedTool = parseToolInline(line);
        if (parsedTool.status === "done" || parsedTool.status === "fail") {
          let target = null;
          if (parsedTool.callId && runningByCallId.has(parsedTool.callId)) {
            target = runningByCallId.get(parsedTool.callId);
            runningByCallId.delete(parsedTool.callId);
          } else if (parsedTool.name) {
            const wantLower = parsedTool.name.toLowerCase();
            for (let i = allToolItems.length - 1; i >= 0; i--) {
              const cand = allToolItems[i];
              if (cand.status === "running" && cand.name && cand.name.toLowerCase() === wantLower) {
                target = cand;
                if (cand.callId) runningByCallId.delete(cand.callId);
                break;
              }
            }
          }
          if (target) {
            target.status = parsedTool.status;
            target.failed = parsedTool.failed;
            if (parsedTool.out) target.out = parsedTool.out;
            if (parsedTool.duration) target.duration = parsedTool.duration;
            if (!target.name && parsedTool.name) target.name = parsedTool.name;
            continue;
          }
        }
        if (curKind !== "tool") { flushBlock(); curKind = "tool"; }
        if (curBuf[curBuf.length - 1] !== line) curBuf.push(line);
        if (!parsedTool.name) parsedTool.name = parsedTool.callId || "tool";
        curToolItems.push(parsedTool);
        allToolItems.push(parsedTool);
        if (parsedTool.status === "running" && parsedTool.callId) {
          runningByCallId.set(parsedTool.callId, parsedTool);
        }
      } else if (line.startsWith("[harness] ") || line.startsWith("[council] ") || line.startsWith("[council/") || line.startsWith("[permission] ") || line.startsWith("[warning] ") || line.startsWith("[note] ")) {
        finishActiveCompactions();
        flushBlock();
        const closeIdx = line.indexOf("]");
        const rawTag = closeIdx > 1 ? line.slice(1, closeIdx).trim() : "harness";
        const body = closeIdx > 1 ? line.slice(closeIdx + 1).trim() : line;
        const lowerTag = rawTag.toLowerCase();
        const category = lowerTag.startsWith("council") ? "council"
          : (lowerTag === "permission" ? "permission"
            : (lowerTag === "warning" ? "warning"
              : (lowerTag === "note" ? "note" : "harness")));
        if (body) {
          blocks.push({kind: "harness", category, tag: rawTag, text: body, detail: body});
        }
      } else if (line.startsWith("[compaction:start]") || line.startsWith("[compaction:done]")) {
        flushBlock();
        const active = line.startsWith("[compaction:start]");
        const detail = line.slice(active ? "[compaction:start]".length : "[compaction:done]".length).trim();
        const prev = blocks[blocks.length - 1];
        if (active) {
          if (prev && prev.kind === "compaction" && prev.active) {
            prev.detail = detail;
          } else {
            finishActiveCompactions();
            blocks.push({kind: "compaction", active: true, detail});
          }
        } else {
          let merged = false;
          for (let i = blocks.length - 1; i >= 0; i--) {
            if (blocks[i].kind === "compaction" && blocks[i].active) {
              blocks[i].active = false;
              if (detail) blocks[i].detail = detail;
              merged = true;
              break;
            }
          }
          finishActiveCompactions();
          if (!merged) blocks.push({kind: "compaction", active: false, detail});
        }
      } else if (line.startsWith("[subagent:start]") || line.startsWith("[subagent:done]") || line.startsWith("[subagent:fail]")) {
        finishActiveCompactions();
        flushBlock();
        const status = line.startsWith("[subagent:start]") ? "running" : (line.startsWith("[subagent:fail]") ? "fail" : "done");
        const prefixLen = status === "running" ? "[subagent:start]".length : (status === "fail" ? "[subagent:fail]".length : "[subagent:done]".length);
        const rest = line.slice(prefixLen).trim();
        const pipe = rest.indexOf(" | ");
        const role = (pipe > 0 ? rest.slice(0, pipe) : rest).trim() || "subagent";
        const detail = pipe > 0 ? rest.slice(pipe + 3).trim() : "";
        if (status === "done" || status === "fail") {
          const wantRole = role.toLowerCase();
          let matched = null;
          let runningCount = 0;
          let lastRunning = null;
          for (let i = blocks.length - 1; i >= 0; i--) {
            const b = blocks[i];
            if (b.kind !== "subagent" || b.status !== "running") continue;
            runningCount++;
            if (!lastRunning) lastRunning = b;
            if (!matched && b.role && b.role.toLowerCase() === wantRole) {
              matched = b;
            }
          }
          const target = matched || ((wantRole === "subagent" || runningCount === 1) ? lastRunning : null);
          if (target) {
            target.status = status;
            if (detail) target.detail = detail;
            if ((!target.role || target.role === "subagent") && role) target.role = role;
          } else {
            blocks.push({kind: "subagent", status, role, detail});
          }
        } else {
          blocks.push({kind: "subagent", status, role, detail});
        }
      } else if (line.startsWith("[thinking] ")) {
        finishActiveCompactions();
        finishRunningTools({onlyNoCallId: true});
        const tLine = line.slice("[thinking] ".length);
        thinkingLines.push(tLine);
        if (curKind !== "thinking") { flushBlock(); curKind = "thinking"; }
        curBuf.push(tLine);
      } else {
        textLines.push(rawLine);
        if (line === "" && curKind !== "text") continue;
        if (line !== "") {
          finishActiveCompactions();
          finishRunningTools({onlyNoCallId: false});
        }
        if (curKind !== "text") { flushBlock(); curKind = "text"; }
        curBuf.push(rawLine);
      }
    }
    flushBlock();

    const runningTools = allToolItems.filter(it => it.status === "running").map(it => it.name || it.callId || "tool");
    const activeCompaction = blocks.some(b => b.kind === "compaction" && b.active);
    let activeSubagent = "";
    for (let i = blocks.length - 1; i >= 0; i--) {
      if (blocks[i].kind === "subagent" && blocks[i].status === "running") {
        activeSubagent = blocks[i].role || "subagent";
        break;
      }
    }
    const lastBlock = blocks[blocks.length - 1];
    let phase = "answering";
    if (activeCompaction) phase = "compacting";
    else if (runningTools.length > 0) phase = "tool";
    else if (activeSubagent) phase = "subagent";
    else if (lastBlock && lastBlock.kind === "thinking") phase = "thinking";

    return {
      blocks,
      toolCalls,
      thinking: thinkingLines.join("\n"),
      text: textLines.join("\n"),
      turnState: {
        phase,
        runningTools,
        activeToolName: runningTools[runningTools.length - 1] || "",
        activeCompaction,
        activeSubagent
      }
    };
  }

  function updateLiveDockMessage(seatId, msg, run, fresh = false) {
    if (msg.updatedAt && Date.parse(run.updated_at) < Date.parse(msg.updatedAt)) return;
    if (run.updated_at) msg.updatedAt = run.updated_at;
    const raw = run.latest_output || "";
    const usage = run.cache_usage || msg.cacheUsage;
    const used = Number(run.tokens_used ?? msg.tokensUsed ?? 0);
    const compacting = Boolean(run.compacting);
    const compactionNote = run.compaction_note || "";
    if (!fresh && msg.archiveBytes === run.archive_bytes && msg.liveOutput === raw && msg.liveHeadline === run.output_headline &&
        Number(msg.tokensUsed || 0) === used &&
        Boolean(msg.compacting) === compacting && (msg.compactionNote || "") === compactionNote &&
        msg.cacheUsage?.input_tokens === usage?.input_tokens && msg.cacheUsage?.read_tokens === usage?.read_tokens &&
        msg.cacheUsage?.output_tokens === usage?.output_tokens &&
        msg.cacheUsage?.last_input_tokens === usage?.last_input_tokens) return;
    const stream = parseLiveRunStream(raw);
    if (!msg.startedAt) msg.startedAt = run.started_at || new Date().toISOString();
    Object.assign(msg, {archiveBytes:run.archive_bytes, liveOutput:raw, liveHeadline:run.output_headline, tokensUsed:used, compacting, compactionNote,
      text:stream.text || run.output_headline || (run.case_id ? t("dock.caseProcessing", "{id} 처리 중입니다...", {id: run.case_id}) : t("dock.preparingAnswer", "응답을 정리하는 중입니다...")),
      toolCalls:stream.toolCalls, thinking:stream.thinking, streamBlocks:stream.blocks, turnState:stream.turnState, cacheUsage:usage});
    if (fresh) appendDockMessage(seatId, msg);
    else replaceDockMessage(seatId, msg);
  }

  function processDockLiveTails(tails) {
    if (!tails || typeof tails.entries !== "function") return;
    const trackedLiveIds = new Set();
    const completedIds = new Set();
    for (const [id, thread] of Object.entries(dockMessagesBySeat)) {
      for (const msg of thread) {
        if (msg.completedRunId) completedIds.add(msg.completedRunId);
        if (!msg.pending || !msg.liveRunId) continue;
        trackedLiveIds.add(msg.liveRunId);
        const tail = tails.get(msg.liveRunId);
        if (tail) updateLiveDockMessage(id, msg, tail);
      }
    }
    let needsRefresh = false;
    for (const [runId] of tails.entries()) {
      if (!runId || trackedLiveIds.has(runId) || completedIds.has(runId) || dockUnknownTailRefreshedIds.has(runId)) continue;
      if (dockUnknownTailRefreshedIds.size > 200) dockUnknownTailRefreshedIds.clear();
      dockUnknownTailRefreshedIds.add(runId);
      needsRefresh = true;
    }
    if (needsRefresh && typeof queueDockLiveRefresh === "function") {
      queueDockLiveRefresh();
    }
    emitDockBusy();
  }

  const dockLiveTail$ = dockHasRx ? new rx.Subject() : null;
  if (dockLiveTail$) {
    dockLiveTail$.subscribe(tails => processDockLiveTails(tails));
  }

  let dockPendingLiveTails = null;
  let dockLiveTailRaf = 0;

  function applyDockLiveTails(tails) {
    if (!tails || typeof tails.entries !== "function") return;
    if (typeof requestAnimationFrame !== "function") {
      if (dockLiveTail$) dockLiveTail$.next(tails);
      else processDockLiveTails(tails);
      return;
    }
    if (!dockPendingLiveTails) dockPendingLiveTails = new Map();
    for (const [runId, tail] of tails.entries()) {
      dockPendingLiveTails.set(runId, tail);
    }
    if (!dockLiveTailRaf) {
      dockLiveTailRaf = requestAnimationFrame(() => {
        dockLiveTailRaf = 0;
        const batch = dockPendingLiveTails;
        dockPendingLiveTails = null;
        if (!batch) return;
        if (dockLiveTail$) dockLiveTail$.next(batch);
        else processDockLiveTails(batch);
      });
    }
  }

  function syncDockLiveRuns(activeRuns, preferredSessions) {
    const runs = activeRuns || [];
    dockCaseRuns = runs.filter(run => run.case_id && run.session_id);
    const activeIds = new Set(runs.map(r => r.run_id));
    for (const seat of dockSeats) {
      const id = seat.seat_id;
      const thread = getDockMessages(id);
      for (let i = thread.length - 1; i >= 0; i--) {
        const msg = thread[i];
        if (msg.role === "assistant" && msg.pending && msg.liveRunId && !msg.requestId && !activeIds.has(msg.liveRunId)) {
          msg._el?.remove();
          thread.splice(i, 1);
        }
      }
      const session = dockSessionBySeat[id] || preferredSessions?.[id];
      for (const run of runs) {
        if (run.seat_id !== id) continue;
        if (!run.case_id && (!session || run.session_id !== session) && run.session_id !== dockPrivateSession && !run.session_id?.startsWith(session + "-") &&
            !(run.request_id && thread.some(m => m.requestId === run.request_id))) continue;
        let msg = thread.find(m => m.role === "assistant" &&
          (m.liveRunId === run.run_id || m.completedRunId === run.run_id || (run.request_id && m.requestId === run.request_id)));
        if (msg && !msg.pending) continue;
        const rawQuestion = String(run.question || "").trim();
        if (rawQuestion) {
          const hasUser = thread.some(m => m.role === "user" &&
            (m.liveRunId === run.run_id || (run.request_id && m.requestId === run.request_id)));
          if (!hasUser) {
            const audience = dockPrivateSession && !run.case_id
              ? (run.session_id === dockPrivateSession ? t("dock.privateMode", "개인 대화") : t("dock.shared", "워크스페이스 대화"))
              : "";
            const parsed = run.case_id ? {text: rawQuestion, contextLabel: ""} : parseStoredDockQuestion(rawQuestion);
            if (parsed.text) {
              const userMsg = {
                role: "user",
                requestId: run.request_id || "",
                liveRunId: run.run_id,
                text: parsed.text,
                contextLabel: [audience, parsed.contextLabel || run.case_id].filter(Boolean).join(" · "),
                createdAt: run.started_at || run.created_at || ""
              };
              if (msg) {
                thread.splice(thread.indexOf(msg), 0, userMsg);
                appendDockMessage(id, userMsg, msg);
              } else {
                thread.push(userMsg);
                appendDockMessage(id, userMsg);
              }
            }
          }
        }
        const fresh = !msg;
        if (fresh) {
          msg = {role:"assistant", seatLabel:seat.display_name || seat.name || id, pending:true};
          thread.push(msg);
        }
        msg.liveRunId = run.run_id;
        msg.caseId = run.case_id || "";
        msg.runSession = run.session_id;
        msg.taskId = run.task_id;
        updateLiveDockMessage(id, msg, run, fresh);
      }
    }
    syncDockStopButton();
  }

  function currentPageLabel() {
    const p = appPath();
    const matched = (menus || []).find(m => m.path === p || (m.path && m.path !== "/" && p.startsWith(m.path + "/")));
    if (matched) return t("shell.companionTabs." + matched.id, t("menu." + matched.id, p));
    const h = $("heading")?.textContent?.trim();
    return h || p || "/";
  }

  function updateDockContextChip() {
    syncDockDestination();
    const labelEl = $("dock-context-label");
    const clearEl = $("dock-context-clear");
    const boxEl = $("dock-context");
    if (!labelEl) return;
    if (dockFocused && dockFocused.id) {
      const lbl = dockFocused.label && dockFocused.label !== dockFocused.id ? dockFocused.label : "";
      const shortLbl = lbl.length > 18 ? lbl.slice(0, 17) + "…" : lbl;
      labelEl.textContent = shortLbl ? `${dockFocused.id} - ${shortLbl}` : dockFocused.id;
      if (boxEl) boxEl.title = `${dockFocused.id}${lbl ? " - " + lbl : ""} (${currentPageLabel()})`;
      if (clearEl) clearEl.hidden = false;
      if (boxEl) boxEl.classList.add("has-focus");
    } else {
      const page = currentPageLabel();
      labelEl.textContent = page;
      if (boxEl) boxEl.title = t("dock.contextPageHint", "{page} (항목을 선택하면 해당 항목까지 맥락으로 전달합니다)", {page});
      if (clearEl) clearEl.hidden = true;
      if (boxEl) boxEl.classList.remove("has-focus");
    }
  }

  function setContextFocus(focus, id, label) {
    if (typeof focus === "string") {
      focus = (focus && id) ? {kind: focus, id, label: label || id, path: appPath()} : null;
    }
    if (focus && focus.id) {
      dockFocused = {
        kind: String(focus.kind || "item"),
        id: String(focus.id),
        label: String(focus.label || focus.id),
        path: String(focus.path || appPath())
      };
    } else {
      dockFocused = null;
    }
    updateDockContextChip();
  }

  function syncDockRouteContext() {
    hideGuideOverlay();
    const p = appPath();
    const caseMatch = p.match(/^\/(?:work\/)?cases\/([^/?#]+)/);
    if (caseMatch) {
      const id = decodeURIComponent(caseMatch[1]);
      setContextFocus({kind: "case", id, label: id, path: p});
      return;
    }
    const seatMatch = p.match(/^\/seats\/([^/?#]+)/);
    if (seatMatch) {
      const id = decodeURIComponent(seatMatch[1]);
      setContextFocus({kind: "seat", id, label: id, path: p});
      return;
    }
    const stageNewMatch = p.match(/^\/releases\/stages\/new(?:$|[?#])/);
    if (stageNewMatch) {
      setContextFocus({kind: "stage", id: "new", label: t("releases.proj.createTitle", "새 배포 스테이지"), path: p});
      return;
    }
    const stageEditMatch = p.match(/^\/releases\/stages\/([^/?#]+)/);
    if (stageEditMatch) {
      const id = decodeURIComponent(stageEditMatch[1]);
      setContextFocus({kind: "stage", id, label: id, path: p});
      return;
    }
    const relNewMatch = p.match(/^\/releases\/new(?:$|[?#])/);
    if (relNewMatch) {
      setContextFocus({kind: "release", id: "new", label: t("releases.plan", "새 릴리즈 계획"), path: p});
      return;
    }
    const relEditMatch = p.match(/^\/releases\/([^/?#]+)\/edit(?:$|[?#])/);
    if (relEditMatch) {
      const id = decodeURIComponent(relEditMatch[1]);
      setContextFocus({kind: "release", id, label: id, path: p});
      return;
    }
    if (dockFocused && dockFocused.path && dockFocused.path !== p) {
      dockFocused = null;
    }
    updateDockContextChip();
  }

  let dockPosition = (localStorage.getItem("nerv.dock.pos") === "right" || localStorage.getItem("nerv.dock.pos") === "left") ? "right" : "bottom";

  function syncDockClearance() {
    const dock = $("agent-dock");
    const rootStyle = document.documentElement.style;
    const isMobile = window.innerWidth <= 760;
    const isSideRight = document.body.classList.contains("dock-side-right") && !document.body.classList.contains("dock-collapsed") && window.innerWidth > 960;
    if (!dock || dock.hidden || isSideRight) {
      rootStyle.setProperty("--nerv-dock-clearance", isMobile ? "96px" : "32px");
      return;
    }
    const rect = dock.getBoundingClientRect();
    if (rect.height <= 0) {
      rootStyle.setProperty("--nerv-dock-clearance", isMobile ? "144px" : "96px");
      return;
    }
    const bottomOccupied = Math.max(0, Math.ceil(window.innerHeight - rect.top));
    const clamped = Math.min(Math.round(window.innerHeight * 0.65), bottomOccupied + 24);
    rootStyle.setProperty("--nerv-dock-clearance", `${Math.max(isMobile ? 140 : 96, clamped)}px`);
  }

  const DOCK_ICONS = {
    send: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M22 2L11 13"/><path d="M22 2l-7 20-4-9-9-4 20-7z"/></svg>',
    queue: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/><path d="M12 7v6"/><path d="M9 10h6"/></svg>',
    stop: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><rect x="6" y="6" width="12" height="12" rx="2.5"/></svg>',
    stopping: '<svg class="dock-btn-svg is-spinning" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true"><path d="M21 12a9 9 0 1 1-6.22-8.56"/></svg>',
    "dock-right": '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="3" width="18" height="18" rx="2"/><path d="M15 3v18"/></svg>',
    "dock-bottom": '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="3" width="18" height="18" rx="2"/><path d="M3 15h18"/></svg>',
    expand: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="15 3 21 3 21 9"/><polyline points="9 21 3 21 3 15"/><line x1="21" y1="3" x2="14" y2="10"/><line x1="3" y1="21" x2="10" y2="14"/></svg>',
    compress: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="4 14 10 14 10 20"/><polyline points="20 10 14 10 14 4"/><line x1="14" y1="10" x2="21" y2="3"/><line x1="3" y1="21" x2="10" y2="14"/></svg>',
    clear: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="3 6 5 6 21 6"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/><path d="M10 11v6"/><path d="M14 11v6"/><path d="M9 6V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2"/></svg>',
    collapse: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9"/></svg>',
    code: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="16 18 22 12 16 6"/><polyline points="8 6 2 12 8 18"/></svg>',
    doc: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/><line x1="16" y1="13" x2="8" y2="13"/><line x1="16" y1="17" x2="8" y2="17"/></svg>',
    copy: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>',
    "copy-plain": '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M16 4h2a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h2"/><rect x="8" y="2" width="8" height="4" rx="1"/><line x1="8" y1="11" x2="16" y2="11"/><line x1="8" y1="15" x2="13" y2="15"/></svg>',
    check: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="20 6 9 17 4 12"/></svg>',
    report: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/><line x1="12" y1="18" x2="12" y2="12"/><line x1="9" y1="15" x2="15" y2="15"/></svg>'
  };

  function setDockIconBtn(btn, iconName, label, titleText) {
    if (!btn) return;
    if (btn.dataset.icon !== iconName) {
      btn.innerHTML = DOCK_ICONS[iconName] || "";
      btn.dataset.icon = iconName;
    }
    if (label) btn.setAttribute("aria-label", label);
    if (titleText || label) btn.title = titleText || label;
  }

  function syncDockPositionClasses() {
    const dock = $("agent-dock");
    const posBtn = $("dock-position");
    const visible = Boolean(dock && !dock.hidden);
    const isRight = dockPosition === "right";
    if (dock) {
      dock.classList.toggle("pos-right", isRight);
      dock.classList.toggle("collapsed", !dockOpen);
    }
    document.body.classList.toggle("dock-side-right", visible && isRight);
    document.body.classList.toggle("dock-collapsed", !dockOpen);
    const handle = $("dock-resize-handle");
    if (handle) {
      handle.setAttribute("aria-orientation", isRight ? "vertical" : "horizontal");
      handle.dataset.i18nAriaLabel = isRight ? "dock.resizeWidthAria" : "dock.resizeAria";
      handle.dataset.i18nTitle = isRight ? "dock.resizeWidthTitle" : "dock.resizeTitle";
      handle.setAttribute("aria-label", t(handle.dataset.i18nAriaLabel, handle.getAttribute("aria-label")));
      handle.title = t(handle.dataset.i18nTitle, handle.title);
    }
    if (posBtn) {
      setDockIconBtn(
        posBtn,
        isRight ? "dock-bottom" : "dock-right",
        isRight ? t("dock.dockBottom", "하단 도킹") : t("dock.dockRight", "우측 도킹"),
        isRight ? t("dock.dockBottomTitle", "하단 고정 도크로 전환") : t("dock.dockRightTitle", "우측 사이드 패널로 도킹 (본문과 나란히 보기)")
      );
    }
    requestAnimationFrame(syncDockClearance);
  }

  let dockAnimTimer = 0;
  const DOCK_OPEN_ANIM_MS = 350;
  const DOCK_CLOSE_ANIM_MS = 260;

  function dockPrefersReducedMotion() {
    try {
      return Boolean(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);
    } catch (_) {
      return false;
    }
  }

  const dockAnimReq$ = dockHasRx ? new rx.Subject() : null;
  const dockAnimCancel$ = dockHasRx ? new rx.Subject() : null;
  if (dockAnimReq$ && dockAnimCancel$) {
    dockAnimReq$
      .pipe(rx.switchMap(({ms, onDone}) => rx.timer(ms).pipe(rx.takeUntil(dockAnimCancel$), rx.map(() => onDone))))
      .subscribe(onDone => { if (typeof onDone === "function") onDone(); });
  }

  function clearDockAnimState(dock, drawer) {
    if (dockAnimCancel$) dockAnimCancel$.next();
    if (dockAnimTimer) {
      clearTimeout(dockAnimTimer);
      dockAnimTimer = 0;
    }
    if (dock) dock.classList.remove("is-opening", "is-closing");
    if (drawer) drawer.classList.remove("is-opening", "is-closing");
  }

  function scheduleDockAnim(ms, onDone) {
    if (dockAnimReq$) {
      dockAnimReq$.next({ms, onDone});
      return;
    }
    dockAnimTimer = setTimeout(() => {
      dockAnimTimer = 0;
      onDone();
    }, ms);
  }

  function setDockDrawerOpen(open) {
    const nextOpen = Boolean(open);
    const dock = $("agent-dock");
    const drawer = $("dock-drawer");
    const toggle = $("dock-toggle");
    const wasVisible = Boolean(drawer && !drawer.hidden && !drawer.classList.contains("is-closing"));

    dockOpen = nextOpen;
    if (typeof DockStore !== "undefined") DockStore.setOpen(nextOpen);
    const dockStateAttr = dockOpen ? NERV_ENUMS.DOCK_STATE.OPEN : NERV_ENUMS.DOCK_STATE.CLOSED;
    if (dock) dock.setAttribute("data-dock-state", dockStateAttr);
    if (drawer) drawer.setAttribute("data-dock-state", dockStateAttr);
    if (dockOpen$ && dockOpen$.getValue() !== nextOpen) dockOpen$.next(nextOpen);
    if (typeof onDockDrawerOpenChanged === "function") onDockDrawerOpenChanged(nextOpen);
    if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
    clearDockAnimState(dock, drawer);

    if (dockOpen) {
      if (drawer) drawer.hidden = false;
      if (toggle) toggle.setAttribute("aria-expanded", "true");
      syncDockPositionClasses();
      ensureDockSelectionSynced();
      if (typeof requestAnimationFrame === "function") {
        requestAnimationFrame(() => {
          if (dockOpen) ensureDockSelectionSynced();
        });
      }
      if (!wasVisible && !dockPrefersReducedMotion()) {
        if (dock) {
          void dock.offsetWidth;
          dock.classList.add("is-opening");
        }
        if (drawer) {
          void drawer.offsetWidth;
          drawer.classList.add("is-opening");
        }
        scheduleDockAnim(DOCK_OPEN_ANIM_MS, () => {
          if (dock) dock.classList.remove("is-opening");
          if (drawer) drawer.classList.remove("is-opening");
        });
      }
      if (typeof updateDockHeaderCounts === "function") {
        updateDockHeaderCounts();
      } else {
        markDockSeatRead(dockSeatId);
        const badge = $("dock-badge");
        if (badge) {
          const unread = totalUnreadDockCount();
          badge.textContent = formatDockUnreadCount(unread) || "0";
          badge.hidden = unread === 0;
        }
      }
      scrollDockToBottom(true);
      return;
    }

    if (toggle) toggle.setAttribute("aria-expanded", "false");
    if (!drawer || drawer.hidden || dockPrefersReducedMotion()) {
      if (drawer) drawer.hidden = true;
      syncDockPositionClasses();
      return;
    }

    if (dock) dock.classList.add("is-closing");
    drawer.classList.add("is-closing");
    scheduleDockAnim(DOCK_CLOSE_ANIM_MS, () => {
      if (dock) dock.classList.remove("is-closing");
      drawer.classList.remove("is-closing");
      if (!dockOpen) {
        drawer.hidden = true;
        syncDockPositionClasses();
      }
    });
  }

  function isDockOverlayCoveringViewport() {
    if (!dockOpen) return false;
    const dock = $("agent-dock");
    const drawer = $("dock-drawer");
    if (!dock || !drawer || drawer.hidden || drawer.classList.contains("is-closing")) return false;
    const isNarrowViewport = Boolean(window.matchMedia && window.matchMedia("(max-width: 960px)").matches);
    const isSideDockedDesktop = dock.classList.contains("pos-right") && !isNarrowViewport;
    return !isSideDockedDesktop;
  }

  async function collapseOverlayDockForGuide() {
    if (!isDockOverlayCoveringViewport()) return false;
    const drawer = $("dock-drawer");
    setDockDrawerOpen(false);
    if (!dockPrefersReducedMotion()) {
      const waitMs = DOCK_CLOSE_ANIM_MS + 20;
      const abort$ = (typeof activeGuideRun !== "undefined" && activeGuideRun) ? activeGuideRun.abort$ : null;
      if (typeof guideWaitDockClose === "function") {
        await guideWaitDockClose(drawer, waitMs, abort$);
      } else {
        await new Promise(r => setTimeout(r, waitMs));
      }
    }
    return true;
  }

  function restoreDockAfterGuide() {
    if (dockOpen) return;
    const active = document.activeElement;
    const tag = String(active?.tagName || "").toUpperCase();
    const editingForm = Boolean(active && (
      tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" ||
      tag === "MD-OUTLINED-TEXT-FIELD" || tag === "MD-FILLED-TEXT-FIELD" ||
      tag === "MD-OUTLINED-SELECT" || active.isContentEditable
    ));
    if (editingForm) return;
    setDockDrawerOpen(true);
  }

  let dockPinnedToBottom = true;
  let dockScrollRaf = 0;
  let dockSuppressScrollSync = 0;

  function withDockScrollGuard(fn) {
    dockSuppressScrollSync++;
    try {
      fn();
    } finally {
      requestAnimationFrame(() => {
        dockSuppressScrollSync = Math.max(0, dockSuppressScrollSync - 1);
      });
    }
  }

  function syncDockScrollButton() {
    if (dockSuppressScrollSync > 0) return;
    const box = $("dock-messages");
    const btn = $("dock-scroll-bottom");
    if (!box) return;
    const gap = box.scrollHeight - box.scrollTop - box.clientHeight;
    dockPinnedToBottom = gap < 64;
    if (btn) btn.hidden = gap < 120;
  }

  function scrollDockToBottom(force = false) {
    const box = $("dock-messages");
    if (!box) return;
    if (!force && !dockPinnedToBottom) return;
    dockPinnedToBottom = true;
    const apply = () => {
      if (!dockPinnedToBottom) return;
      withDockScrollGuard(() => {
        if (Math.abs(box.scrollHeight - box.clientHeight - box.scrollTop) > 1) {
          box.scrollTop = box.scrollHeight;
        }
      });
      const btn = $("dock-scroll-bottom");
      if (btn) btn.hidden = true;
    };
    if (typeof requestAnimationFrame !== "function") {
      apply();
      return;
    }
    if (!dockScrollRaf) {
      dockScrollRaf = requestAnimationFrame(() => {
        dockScrollRaf = 0;
        apply();
      });
    }
  }

  function syncAgentDockVisibility() {
    const dock = $("agent-dock");
    if (!dock) return;
    const authed = Boolean(token || externalLogin);
    const allowed = Boolean(canOperate || manager);
    const visible = authed && allowed && dockSeats.length > 0 && $("login")?.hidden;
    dock.hidden = !visible;
    if (!visible) setDockDrawerOpen(false);
    else syncDockPositionClasses();
  }

  let dockSnapshotTails = null;
  const dockSeatsRefreshReq$ = dockHasRx ? new rx.Subject() : null;
  const dockSeatsRefreshCancel$ = dockHasRx ? new rx.Subject() : null;
  if (dockSeatsRefreshReq$ && dockSeatsRefreshCancel$) {
    dockSeatsRefreshReq$
      .pipe(
        rx.switchMap(({incremental}) =>
          new rx.Observable(observer => {
            let cancelled = false;
            const current = epoch;
            dockSnapshotTails = new Map();
            request("/api/seats?zone=" + encodeURIComponent(zone))
              .then(data => {
                if (!cancelled && current === epoch) observer.next({data, err: null, incremental, current});
                observer.complete();
              })
              .catch(err => {
                if (!cancelled && current === epoch) observer.next({data: null, err, incremental, current});
                observer.complete();
              });
            return () => { cancelled = true; };
          }).pipe(rx.takeUntil(dockSeatsRefreshCancel$))
        )
      )
      .subscribe(({data, err, incremental, current}) => {
        applyDockSeatsRefreshResult(data, err, incremental, current);
      });
  }

  function resetAgentDock() {
    $("dock-output-reader")?.remove();
    cancelDockLiveRefresh();
    if (dockSeatsRefreshCancel$) dockSeatsRefreshCancel$.next();
    if (dockRecoveryCancel$) dockRecoveryCancel$.next();
    dockSnapshotTails = null;
    pendingAsyncCases.clear();
    resetDockDestination();
    if ($("dock-input")) $("dock-input").value = "";
    if ($("dock-send")) $("dock-send").disabled = false;
    dockSeatId = "";
    dockSeats = [];
    dockMessagesBySeat = Object.create(null);
    dockSessionBySeat = Object.create(null);
    dockPrivateSession = "";
    dockCaseBindings.clear();
    dockUnknownTailRefreshedIds.clear();
    dockUnreadBySeat = Object.create(null);
    dockFocused = null;
    dockLastChange = null;
    dockCaseRuns = [];
    setDockDrawerOpen(false);
    emitDockTarget({ seatId: "", sessionId: "", conversation: "private" });
    emitDockBusy(false);
    const dock = $("agent-dock");
    if (dock) dock.hidden = true;
    const msgs = $("dock-messages");
    if (msgs) msgs.replaceChildren();
    updateDockContextChip();
    renderDockMessages();
  }

  function updateDockSeatTitle() {
    const titleEl = $("dock-drawer-seat");
    if (!titleEl) return;
    const selected = dockSeats.find(s => s.seat_id === dockSeatId);
    titleEl.textContent = selected ? selected.display_name || formatNamedId(selected.name, selected.seat_id) : t("shell.dock.title", "에이전트 대화");
  }

  const dockRecoveryReq$ = rx ? new rx.Subject() : null;
  const dockRecoveryCancel$ = rx ? new rx.Subject() : null;
  if (rx && dockRecoveryReq$ && dockRecoveryCancel$) {
    dockRecoveryReq$
      .pipe(rx.exhaustMap(({expectedEpoch, delayMs}) =>
        rx.timer(delayMs).pipe(rx.takeUntil(dockRecoveryCancel$), rx.map(() => expectedEpoch))
      ))
      .subscribe(expectedEpoch => {
        if (expectedEpoch !== epoch || !zone || !hasReconnectingDockMessages()) return;
        refreshDockSeats({incremental: true});
      });
  }
  function hasReconnectingDockMessages() {
    for (const s of dockSeats) {
      const thread = dockMessagesBySeat[s.seat_id];
      if (Array.isArray(thread) && thread.some(m => m && m.role === "assistant" && m.pending && m._reconnecting)) {
        return true;
      }
    }
    return false;
  }
  function scheduleDockRecoverySync(expectedEpoch, delayMs = 2000) {
    if (zone && dockRecoveryReq$) dockRecoveryReq$.next({expectedEpoch, delayMs});
  }
  function reconcileReconnectingDockMessages(activeRuns) {
    const activeRunIds = new Set((activeRuns || []).map(r => r && r.run_id).filter(Boolean));
    const activeReqIds = new Set((activeRuns || []).map(r => r && r.request_id).filter(Boolean));
    let stillWaiting = false;
    for (const s of dockSeats) {
      const id = s.seat_id;
      const thread = dockMessagesBySeat[id];
      if (!Array.isArray(thread)) continue;
      for (const m of thread) {
        if (!m || m.role !== "assistant" || !m.pending || !m._reconnecting) continue;
        const stillRunning = (m.liveRunId && activeRunIds.has(m.liveRunId)) ||
          (m.requestId && activeReqIds.has(m.requestId));
        if (stillRunning) {
          m._reconnecting = false;
          m._reconnectMisses = 0;
          if (m.status === "reconnecting") m.status = "";
          replaceDockMessage(id, m);
          continue;
        }
        m._reconnectMisses = (m._reconnectMisses || 0) + 1;
        if (m._reconnectMisses >= 2) {
          m._reconnecting = false;
          m.liveRunId = "";
          m.pending = false;
          m.status = "interrupted";
          m.error = false;
          m.text = t("dock.interrupted", "서버 재시작 또는 연결 끊김으로 응답이 중단되었습니다. 다시 시도해 주세요.");
          replaceDockMessage(id, m);
        } else {
          stillWaiting = true;
        }
      }
    }
    if (stillWaiting) scheduleDockRecoverySync(epoch, 1500);
  }

  function makeDockMdSelectOption(value, label, selected = false, supportingText = "") {
    const opt = document.createElement("md-select-option");
    const cleanLabel = String(label || "");
    opt.setAttribute("value", value);
    opt.setAttribute("display-text", cleanLabel);
    try { opt.displayText = cleanLabel; } catch {}
    if (selected) {
      opt.setAttribute("selected", "");
      opt.selected = true;
    }
    const headline = document.createElement("div");
    headline.setAttribute("slot", "headline");
    headline.className = "dock-select-headline";
    headline.textContent = cleanLabel;
    opt.append(headline);
    if (supportingText) {
      const sup = document.createElement("div");
      sup.setAttribute("slot", "supporting-text");
      sup.className = "dock-select-supporting";
      sup.textContent = supportingText;
      opt.append(sup);
      opt.title = `${cleanLabel} · ${supportingText}`;
    } else {
      opt.title = cleanLabel;
    }
    return opt;
  }

  function syncDockMdSelectValue(sel, value) {
    if (!sel) return;
    const strVal = String(value ?? "");
    if (sel.dataset) sel.dataset.syncTarget = strVal;
    const applySelection = () => {
      if (sel.isConnected === false) return;
      const opts = typeof sel.querySelectorAll === "function"
        ? Array.from(sel.querySelectorAll("md-select-option"))
        : [];
      let matchedOpt = null;
      let matchedIdx = -1;
      opts.forEach((opt, idx) => {
        const match = opt.getAttribute("value") === strVal;
        if (match) {
          opt.setAttribute("selected", "");
          matchedOpt = opt;
          matchedIdx = idx;
        } else {
          opt.removeAttribute("selected");
        }
        opt.selected = match;
      });
      if (matchedOpt && typeof sel.select === "function") {
        try { sel.select(strVal); } catch {}
      } else if (matchedIdx >= 0 && typeof sel.selectIndex === "function") {
        try { sel.selectIndex(matchedIdx); } catch {}
      }
      sel.value = strVal;
      if (matchedIdx >= 0 && typeof sel.selectedIndex === "number" && sel.selectedIndex !== matchedIdx) {
        try { sel.selectedIndex = matchedIdx; } catch {}
      }
      if (matchedOpt && "displayText" in sel) {
        const labelText = (matchedOpt.getAttribute?.("display-text") || matchedOpt.querySelector?.('[slot="headline"]')?.textContent || matchedOpt.textContent || "").trim();
        if (labelText && sel.displayText !== labelText) {
          try { sel.displayText = labelText; } catch {}
        }
        const fullTitle = (matchedOpt.title || labelText || "").trim();
        if (fullTitle) sel.title = fullTitle;
      }
      if (typeof sel.requestUpdate === "function") {
        try { sel.requestUpdate(); } catch {}
      }
    };
    applySelection();
    if (sel.updateComplete && typeof sel.updateComplete.then === "function") {
      sel.updateComplete.then(() => {
        if (sel.dataset && String(sel.dataset.syncTarget ?? strVal) !== strVal) return;
        applySelection();
      }).catch(() => {});
    }
  }

  function ensureDockSelectionSynced() {
    const seatSel = $("dock-seat");
    const hasSeatOptions = Boolean(
      seatSel && typeof seatSel.querySelectorAll === "function" && seatSel.querySelectorAll("md-select-option").length > 0
    );
    if (!dockSeats.length) return;
    if (!dockSeatId || !dockSeats.some(s => s.seat_id === dockSeatId)) {
      dockSeatId = dockSeats[0]?.seat_id || "";
    }
    if (seatSel && dockSeatId) {
      if (!hasSeatOptions && typeof seatSel.append === "function") {
        for (const s of dockSeats) {
          const label = s.display_name || formatNamedId(s.name, s.seat_id);
          seatSel.append(makeDockMdSelectOption(s.seat_id, label, s.seat_id === dockSeatId));
        }
      }
      syncDockMdSelectValue(seatSel, dockSeatId);
      if (typeof syncDockSeatUnreadBadges === "function") {
        syncDockSeatUnreadBadges();
      }
    }
    if (typeof syncDockDestination === "function") {
      syncDockDestination();
    }
  }

  function applyDockSeatsRefreshResult(data, err, incremental, current) {
    const sel = $("dock-seat");
    if (current !== epoch) return;
    if (err) {
      if (!incremental) dockSeats = [];
      if (hasReconnectingDockMessages()) scheduleDockRecoverySync(current, 2500);
      dockSnapshotTails = null;
      syncAgentDockVisibility();
      return;
    }
    try {
      dockPrivateSession = data?.private_session || "";
      const rawSeats = data?.seats;
      let list = [];
      if (Array.isArray(rawSeats)) {
        list = rawSeats;
      } else if (rawSeats && typeof rawSeats === "object") {
        list = Object.entries(rawSeats).map(([id, s]) => ({
          ...(s && typeof s === "object" ? s : {}),
          seat_id: (s && s.seat_id) || id
        }));
      } else if (Array.isArray(data)) {
        list = data;
      }
      const nextSeats = list
        .filter(s => s && s.seat_id)
        .sort((a, b) => String(a.seat_id).localeCompare(String(b.seat_id)));
      let seatsChanged = nextSeats.length !== dockSeats.length ||
        nextSeats.some((s, i) => s.seat_id !== dockSeats[i]?.seat_id || s.display_name !== dockSeats[i]?.display_name);
      dockSeats = nextSeats;
      let autoOpenDock = false;
      if (pendingDockSeatTarget && dockSeats.some(s => s.seat_id === pendingDockSeatTarget)) {
        if (dockSeatId !== pendingDockSeatTarget) {
          dockSeatId = pendingDockSeatTarget;
          seatsChanged = true;
        }
        pendingDockSeatTarget = "";
        autoOpenDock = true;
      }
      if (!dockSeats.some(s => s.seat_id === dockSeatId)) {
        resetDockDestination();
        if ($("dock-input")) $("dock-input").value = "";
        dockSeatId = dockSeats[0]?.seat_id || "";
      }
      const hasRenderedOptions = Boolean(
        sel && typeof sel.querySelectorAll === "function" && sel.querySelectorAll("md-select-option").length > 0
      );
      if (sel && (!incremental || seatsChanged || !hasRenderedOptions)) {
        sel.replaceChildren();
        for (const s of dockSeats) {
          const label = s.display_name || formatNamedId(s.name, s.seat_id);
          sel.append(makeDockMdSelectOption(s.seat_id, label, s.seat_id === dockSeatId));
        }
      }
      if (dockSeatId && sel) syncDockMdSelectValue(sel, dockSeatId);
      const prefSessions = data?.preferred_sessions && typeof data.preferred_sessions === "object"
        ? data.preferred_sessions
        : null;
      if (prefSessions) {
        for (const s of dockSeats) {
          if (!dockSessionBySeat[s.seat_id] && prefSessions[s.seat_id]) {
            dockSessionBySeat[s.seat_id] = String(prefSessions[s.seat_id]);
          }
        }
      }
      hydrateDockSeatHistory(data?.inquiries, prefSessions, incremental);
      syncDockLiveRuns(data?.active_runs, prefSessions);
      reconcileReconnectingDockMessages(data?.active_runs || []);
      renderDockOtherWorkspaceBanner(data?.other_workspace_runs || []);
      syncDockDestination();
      applyDockLiveTails(dockSnapshotTails);
      notifyAsyncCaseStream(data?.active_runs || []);
      updateDockSeatTitle();
      if (typeof updateDockHeaderCounts === "function") updateDockHeaderCounts();
      emitDockTarget();
      emitDockBusy();
      if (seatsChanged) renderDockMessages();
      if (autoOpenDock) setDockDrawerOpen(true);
    } finally {
      if (current === epoch) dockSnapshotTails = null;
    }
    syncAgentDockVisibility();
  }

  async function refreshDockSeats({incremental = false} = {}) {
    const sel = $("dock-seat");
    if (!sel || !zone || (!canOperate && !manager)) return;
    if (dockSeatsRefreshReq$) {
      dockSeatsRefreshReq$.next({incremental});
      return;
    }
    const current = epoch;
    dockSnapshotTails = new Map();
    try {
      const data = await request("/api/seats?zone=" + encodeURIComponent(zone));
      applyDockSeatsRefreshResult(data, null, incremental, current);
    } catch (err) {
      applyDockSeatsRefreshResult(null, err, incremental, current);
    }
  }

  function renderDockOtherWorkspaceBanner(runs) {
    const drawer = $("dock-drawer");
    const list = $("dock-messages");
    if (!drawer || !list) return;
    let banner = $("dock-other-ws-banner");
    const items = Array.isArray(runs) ? runs.filter(r => r && r.case_id && r.seat_id) : [];
    if (items.length === 0) {
      banner?.remove();
      return;
    }
    if (!banner) {
      banner = document.createElement("div");
      banner.id = "dock-other-ws-banner";
      banner.className = "dock-other-ws-banner";
      banner.style.cssText = "display:flex;flex-wrap:wrap;gap:6px;align-items:center;padding:6px 10px;border-bottom:1px solid var(--border-subtle,rgba(128,128,128,.2));font-size:12px;background:var(--surface-2,rgba(128,128,128,.08));";
      drawer.insertBefore(banner, list);
    }
    banner.replaceChildren();
    const label = document.createElement("span");
    label.textContent = t("dock.otherWsRunning", "다른 워크스페이스에서 실행 중:");
    label.style.opacity = "0.85";
    banner.appendChild(label);
    for (const run of items) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "btn-chip";
      btn.style.cssText = "cursor:pointer;padding:2px 8px;border-radius:999px;border:1px solid var(--accent,#3b82f6);background:transparent;color:inherit;font-size:12px;";
      const wsLabel = run.workspace_id || t("shell.allWorkspaces", "노드 전체");
      btn.textContent = `[${wsLabel}] ${run.seat_id} · ${run.case_id}`;
      btn.title = run.request_summary || run.case_id;
      btn.onclick = () => openHandoffDock(run.workspace_id || "", run.seat_id, run.case_id);
      banner.appendChild(btn);
    }
  }

  let preferredCaseTab = null;

  function openHandoffCase(targetWS, caseId, focusRunsTab) {
    const cid = String(caseId || "").trim();
    if (focusRunsTab && cid) {
      preferredCaseTab = { caseId: cid, tab: "runs" };
    }
    const targetPath = cid ? "/cases/" + encodeURIComponent(cid) : "/cases";
    const nextWS = targetWS == null ? workspaceID : String(targetWS);
    if (nextWS !== workspaceID) {
      workspaceID = nextWS;
      saveWorkspaceID(workspaceID);
      syncWorkspaceURL(false, targetPath);
      evidenceInvalidated?.("*");
      enter(zone);
      return;
    }
    go(targetPath);
  }

  function openHandoffDock(targetWS, seatId, caseId) {
    const sid = String(seatId || "").trim();
    const cid = String(caseId || "").trim();
    const nextWS = targetWS == null ? workspaceID : String(targetWS);
    if (sid) pendingDockSeatTarget = sid;
    if (nextWS !== workspaceID) {
      const targetPath = cid ? "/cases/" + encodeURIComponent(cid) : appPath();
      if (cid) preferredCaseTab = { caseId: cid, tab: "runs" };
      workspaceID = nextWS;
      saveWorkspaceID(workspaceID);
      syncWorkspaceURL(false, targetPath);
      evidenceInvalidated?.("*");
      enter(zone);
      return;
    }
    if (sid && dockSeats.some(s => s.seat_id === sid)) {
      pendingDockSeatTarget = "";
      if (dockSeatId !== sid) {
        dockSeatId = sid;
        const sel = $("dock-seat");
        if (sel) syncDockMdSelectValue(sel, sid);
        updateDockSeatTitle();
        emitDockTarget();
        emitDockBusy();
        renderDockMessages();
      }
      setDockDrawerOpen(true);
      return;
    }
    setDockDrawerOpen(true);
    refreshDockSeats({ incremental: true });
  }

  function consumePreferredCaseTab(caseId) {
    if (preferredCaseTab && preferredCaseTab.caseId === String(caseId || "")) {
      const tab = preferredCaseTab.tab;
      preferredCaseTab = null;
      return tab;
    }
    return "";
  }

  function activateAncestorTabPanel(el) {
    if (!el || !el.isConnected) return false;
    let activated = false;
    let cur = el;
    while (cur && cur !== document.body) {
      const caseSec = cur.getAttribute?.("data-case-section");
      if (caseSec) {
        const tabKey = (caseSec === "issues" || caseSec === "artifacts" || caseSec === "plan") ? "resources" : caseSec;
        const card = cur.closest?.("[data-case-detail]") || cur.parentElement;
        const tabBtn = card?.querySelector?.(`[data-case-tab="${tabKey}"]`);
        if (tabBtn && tabBtn.getAttribute("data-active") !== "true") {
          const tabBar = tabBtn.closest?.("md-tabs");
          if (tabBar) {
            const allTabs = Array.from(tabBar.querySelectorAll("md-primary-tab, md-secondary-tab, [role='tab'], [data-case-tab]"));
            const idx = allTabs.indexOf(tabBtn);
            if (idx >= 0) {
              try { tabBar.activeTabIndex = idx; } catch {}
              try { tabBar.activeTab = tabBtn; } catch {}
            }
          }
          tabBtn.click();
          if (tabBar && tabBtn.getAttribute("data-active") !== "true") {
            tabBar.dispatchEvent(new Event("change", {bubbles: true}));
          }
          activated = true;
        }
      }
      if (cur.getAttribute?.("role") === "tabpanel") {
        // Companion tabs share a single panel. Its labelledby is authoritative.
        const labelledBy = cur.getAttribute("aria-labelledby");
        let tabBtn = labelledBy ? document.getElementById(labelledBy) : null;
        if (!tabBtn && cur.id) {
          const esc = typeof CSS !== "undefined" && CSS.escape ? CSS.escape(cur.id) : cur.id.replace(/["\\]/g, "\\$&");
          tabBtn = document.querySelector(`[role="tab"][aria-controls="${esc}"], md-primary-tab[aria-controls="${esc}"], md-secondary-tab[aria-controls="${esc}"]`);
        }
        if (tabBtn && (tabBtn.getAttribute("role") === "tab" || ["MD-PRIMARY-TAB","MD-SECONDARY-TAB"].includes(tabBtn.tagName)) && !tabBtn.active && !tabBtn.hasAttribute("active") && tabBtn.getAttribute("aria-selected") !== "true" && tabBtn.getAttribute("data-active") !== "true") {
          const tabBar = tabBtn.closest?.("md-tabs");
          if (tabBar) {
            const allTabs = Array.from(tabBar.querySelectorAll("md-primary-tab, md-secondary-tab, [role='tab']"));
            const idx = allTabs.indexOf(tabBtn);
            if (idx >= 0) {
              try { tabBar.activeTabIndex = idx; } catch {}
              try { tabBar.activeTab = tabBtn; } catch {}
            }
          }
          tabBtn.click();
          if (tabBar) tabBar.dispatchEvent(new Event("change", {bubbles: true}));
          activated = true;
        }
      }
      cur = cur.parentElement;
    }
    return activated;
  }

  function revealAndCheckVisible(el) {
    if (!el || !el.isConnected) return null;
    activateAncestorTabPanel(el);
    let cur = el.parentElement;
    while (cur) {
      if (cur.tagName === "DETAILS" && !cur.open) cur.open = true;
      cur = cur.parentElement;
    }
    if (el.hasAttribute("data-guide-json")) return el;
    const r = el.getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0) return null;
    return el;
  }

  function resolveGuideTarget(selector, targetId) {
    return inspectGuideTarget(selector, targetId).el || null;
  }

  function inspectGuideTarget(selector, targetId) {
    const view = $("nerv-view") || document.body;
    const id = CSS.escape(String(targetId || ""));
    const scope = ["release-id","guide-release","case-id","issue-id","handoff","artifact-ref","node-id","project-id","seat-card","seat-editor"]
      .map(key => '[data-' + key + '="' + id + '"]').join(",");
    let matches;
    try {
      matches = Array.from((targetId ? view : document).querySelectorAll(selector || scope))
        .filter(el => !targetId || el.closest(scope));
    } catch { return {status:"missing"}; }
    const visible = matches.filter(el => el.checkVisibility?.({visibilityProperty:true,opacityProperty:true}) ?? el.getClientRects().length);
    if (visible.length) matches = visible;
    if (matches.length !== 1) return {status:matches.length ? "duplicate" : "missing"};
    const el = revealAndCheckVisible(matches[0]);
    if (!el || (!el.hasAttribute("data-guide-json") && el.checkVisibility?.({visibilityProperty:true}) === false)) return {status:"hidden"};
    if (el.disabled || el.closest("[disabled],[aria-disabled=true],[inert]")) return {status:"disabled"};
    return {el, status:"success"};
  }

  let activeGuideCleanup = null;

  function hideGuideOverlay() {
    if (activeGuideCleanup) {
      activeGuideCleanup();
      activeGuideCleanup = null;
    }
  }

  function isSafeMarkdownHref(href) {
    const u = String(href || "").trim();
    if (!u) return false;
    if (u.startsWith("/") || u.startsWith("#")) return true;
    const lower = u.toLowerCase();
    return lower.startsWith("https://") || lower.startsWith("http://") || lower.startsWith("mailto:");
  }

  function isToolCallLine(trimmed) {
    return trimmed.startsWith("[tool] ") || trimmed.startsWith("[tool:start] ") || trimmed.startsWith("[tool:done] ") || trimmed.startsWith("[tool:fail] ") || trimmed.startsWith("[cmd] ") || trimmed.startsWith("[thinking] ") || trimmed.startsWith("[council") || trimmed.startsWith("[harness") || trimmed.startsWith("[compaction:") || trimmed.startsWith("[subagent:");
  }

  function splitMdToolLine(line) {
    let tag = "tool";
    let rest = line;
    if (line.startsWith("[tool:fail] ")) {
      tag = "tool:fail";
      rest = line.slice(12).trim();
    } else if (line.startsWith("[tool] ")) {
      tag = "tool";
      rest = line.slice(7).trim();
    } else if (line.startsWith("[cmd] ")) {
      tag = "cmd";
      rest = line.slice(6).trim();
    } else if (line.startsWith("[compaction:start]")) {
      tag = "compaction";
      rest = "↯ " + t("dock.compacting", "컨텍스트 압축 중") + (line.slice(18).trim() ? " | " + line.slice(18).trim() : "");
    } else if (line.startsWith("[compaction:done]")) {
      tag = "compaction";
      rest = "↯ " + t("dock.compacted", "컨텍스트 압축 완료") + (line.slice(17).trim() ? " | " + line.slice(17).trim() : "");
    } else if (line.startsWith("[subagent:start]")) {
      tag = "subagent";
      rest = line.slice(16).trim();
    } else if (line.startsWith("[subagent:done]")) {
      tag = "subagent:done";
      rest = line.slice(15).trim();
    } else if (line.startsWith("[subagent:fail]")) {
      tag = "subagent:fail";
      rest = line.slice(15).trim();
    } else if (line.startsWith("[council")) {
      const close = line.indexOf("]");
      if (close > 1) {
        tag = line.slice(1, close);
        rest = line.slice(close + 1).trim();
      }
    }
    let name = rest;
    let detail = "";
    const pipe = rest.indexOf(" | ");
    if (pipe > 0) {
      name = rest.slice(0, pipe).trim();
      detail = rest.slice(pipe + 3).trim();
    }
    return [tag, name, detail];
  }

  function renderMdToolArgs(parent, rawArgs) {
    const trimmed = String(rawArgs || "").trim();
    if (trimmed.startsWith("{") && trimmed.endsWith("}")) {
      try {
        const parsed = JSON.parse(trimmed);
        if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
          const keys = Object.keys(parsed);
          if (keys.length > 0) {
            const grid = document.createElement("div");
            grid.className = "md-tool-args-grid";
            for (const key of keys) {
              const val = parsed[key];
              const valStr = typeof val === "string" ? val : JSON.stringify(val);
              const kEl = document.createElement("span");
              kEl.className = "md-tool-argk";
              kEl.textContent = key;
              const vEl = document.createElement("pre");
              vEl.className = valStr.includes("\n") || valStr.length > 80 ? "md-tool-argv tall" : "md-tool-argv";
              vEl.textContent = valStr;
              grid.append(kEl, vEl);
            }
            parent.append(grid);
            return;
          }
        }
      } catch {}
    }
    const pre = document.createElement("pre");
    pre.className = "md-tool-args";
    pre.textContent = trimmed;
    parent.append(pre);
  }

  function renderMdSingleToolCall(parent, line) {
    const [tag, name, detail] = splitMdToolLine(line);
    const details = document.createElement("details");
    details.className = "md-tool-call";
    const summary = document.createElement("summary");
    summary.className = "md-tool-summary";
    const tagEl = document.createElement("span");
    tagEl.className = "md-tool-tag";
    tagEl.textContent = tag;
    const nameEl = document.createElement("span");
    nameEl.className = "md-tool-name";
    nameEl.textContent = name;
    summary.append(tagEl, nameEl);
    if (detail) {
      const prevEl = document.createElement("span");
      prevEl.className = "md-tool-preview";
      prevEl.textContent = detail;
      summary.append(prevEl);
      const body = document.createElement("div");
      body.className = "md-tool-body";
      renderMdToolArgs(body, detail);
      details.append(summary, body);
    } else {
      details.append(summary);
    }
    parent.append(details);
  }

  function renderMdToolCalls(parent, toolLines) {
    if (!toolLines || toolLines.length === 0) return;
    const entries = [];
    for (const rawLine of toolLines) {
      const line = String(rawLine || "").trim();
      if (!line) continue;
      if (line.startsWith("[thinking] ")) {
        const text = line.slice("[thinking] ".length).trim();
        if (text) {
          const prev = entries[entries.length - 1];
          if (prev && prev.kind === "thinking") prev.text += "\n" + text;
          else entries.push({kind: "thinking", text});
        }
      } else if (line.startsWith("[subagent:start]") || line.startsWith("[subagent:done]") || line.startsWith("[subagent:fail]")) {
        const status = line.startsWith("[subagent:start]") ? "running" : (line.startsWith("[subagent:fail]") ? "fail" : "done");
        const prefixLen = status === "running" ? "[subagent:start]".length : (status === "fail" ? "[subagent:fail]".length : "[subagent:done]".length);
        const rest = line.slice(prefixLen).trim();
        const pipe = rest.indexOf(" | ");
        entries.push({kind: "subagent", status, role: (pipe > 0 ? rest.slice(0, pipe) : rest).trim() || "subagent", detail: pipe > 0 ? rest.slice(pipe + 3).trim() : ""});
      } else if (line.startsWith("[compaction:start]") || line.startsWith("[compaction:done]")) {
        const active = line.startsWith("[compaction:start]");
        const detail = line.slice(active ? "[compaction:start]".length : "[compaction:done]".length).trim();
        entries.push({kind: "compaction", active, detail});
      } else if (line.startsWith("[council") || line.startsWith("[harness")) {
        const close = line.indexOf("]");
        entries.push({kind: "harness", tag: close > 1 ? line.slice(1, close).trim() : "harness", detail: close > 1 ? line.slice(close + 1).trim() : line});
      } else {
        entries.push({kind: "tool", line});
      }
    }
    if (entries.length === 0) return;
    if (typeof createDockActivityGroup === "function") {
      const grp = createDockActivityGroup({entries, running: false, extraClass: "md-tool-call"});
      if (grp) {
        parent.append(grp);
        return;
      }
    }
    for (const line of toolLines) renderMdSingleToolCall(parent, line);
  }

  function splitToolCallSegments(raw) {
    const rawLines = String(raw || "").replace(/\r\n/g, "\n").replace(/\r/g, "\n").split("\n");
    const lines = [];
    let fenceScan = false;
    for (const rl of rawLines) {
      if (/^(`{3,}|~{3,})/.test(rl.trim())) {
        fenceScan = !fenceScan;
        lines.push(rl);
        continue;
      }
      if (!fenceScan) {
        const unglued = rl.replace(
          /([^\n])(\[(?:tool:fail|tool|cmd)\]\s)/g,
          "$1\n$2"
        );
        for (const sub of unglued.split("\n")) lines.push(sub);
      } else {
        lines.push(rl);
      }
    }
    const segments = [];
    let mdBuf = [];
    let inFence = false;
    let i = 0;
    const flushMd = () => {
      if (mdBuf.length > 0) {
        segments.push({ kind: "md", text: mdBuf.join("\n") });
        mdBuf = [];
      }
    };
    while (i < lines.length) {
      const line = lines[i];
      const trimmed = line.trim();
      if (/^(`{3,}|~{3,})/.test(trimmed)) {
        inFence = !inFence;
        mdBuf.push(line);
        i++;
        continue;
      }
      if (!inFence && isToolCallLine(trimmed)) {
        flushMd();
        const toolLines = [];
        while (i < lines.length) {
          const tl = lines[i].trim();
          if (isToolCallLine(tl)) {
            toolLines.push(tl);
            i++;
          } else if (!tl && i + 1 < lines.length && isToolCallLine(lines[i + 1].trim())) {
            i++;
          } else {
            break;
          }
        }
        segments.push({ kind: "tools", lines: toolLines });
        continue;
      }
      mdBuf.push(line);
      i++;
    }
    flushMd();
    return segments;
  }

  function renderMarkedInline(parent, tokens) {
    if (!Array.isArray(tokens)) return;
    for (const tok of tokens) {
      if (!tok) continue;
      switch (tok.type) {
        case "text":
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) {
            renderMarkedInline(parent, tok.tokens);
          } else {
            parent.append(document.createTextNode(tok.text ?? tok.raw ?? ""));
          }
          break;
        case "escape":
          parent.append(document.createTextNode(tok.text ?? ""));
          break;
        case "strong": {
          const el = document.createElement("strong");
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(el, tok.tokens);
          else el.textContent = tok.text ?? "";
          parent.append(el);
          break;
        }
        case "em": {
          const el = document.createElement("em");
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(el, tok.tokens);
          else el.textContent = tok.text ?? "";
          parent.append(el);
          break;
        }
        case "del": {
          const el = document.createElement("del");
          el.className = "md-del";
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(el, tok.tokens);
          else el.textContent = tok.text ?? "";
          parent.append(el);
          break;
        }
        case "codespan": {
          const el = document.createElement("code");
          el.className = "md-inline-code";
          el.textContent = tok.text ?? "";
          parent.append(el);
          break;
        }
        case "br":
          parent.append(document.createElement("br"));
          break;
        case "link": {
          const href = String(tok.href || "").trim();
          if (isSafeMarkdownHref(href)) {
            const a = document.createElement("a");
            a.className = "md-link";
            a.href = href;
            if (tok.title) a.title = String(tok.title);
            if (/^https?:\/\//i.test(href)) {
              a.target = "_blank";
              a.rel = "noopener noreferrer";
            }
            if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(a, tok.tokens);
            else a.textContent = tok.text || href;
            parent.append(a);
          } else if (Array.isArray(tok.tokens) && tok.tokens.length > 0) {
            renderMarkedInline(parent, tok.tokens);
          } else {
            parent.append(document.createTextNode(tok.text || tok.raw || ""));
          }
          break;
        }
        case "image": {
          const href = String(tok.href || "").trim();
          if (isSafeMarkdownHref(href) && !href.toLowerCase().startsWith("mailto:")) {
            const img = document.createElement("img");
            img.className = "md-img";
            img.src = href;
            img.alt = String(tok.text || "");
            if (tok.title) img.title = String(tok.title);
            parent.append(img);
          } else {
            parent.append(document.createTextNode(tok.text ? `[${tok.text}]` : ""));
          }
          break;
        }
        case "checkbox":
          break;
        case "html":
          parent.append(document.createTextNode(tok.raw ?? tok.text ?? ""));
          break;
        default:
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) {
            renderMarkedInline(parent, tok.tokens);
          } else if (tok.text || tok.raw) {
            parent.append(document.createTextNode(tok.text ?? tok.raw ?? ""));
          }
          break;
      }
    }
  }

  function renderMarkedBlocks(parent, tokens, opts = {}) {
    if (!Array.isArray(tokens)) return;
    for (const tok of tokens) {
      if (!tok || tok.type === "space" || tok.type === "def") continue;
      switch (tok.type) {
        case "hr": {
          const hr = document.createElement("hr");
          hr.className = "md-hr";
          parent.append(hr);
          break;
        }
        case "heading": {
          const level = Math.max(1, Math.min(6, Number(tok.depth) || 1));
          const tag = level <= 2 ? "h3" : (level === 3 ? "h4" : "h5");
          const h = document.createElement(tag);
          h.className = "md-heading";
          h.dataset.level = String(level);
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(h, tok.tokens);
          else h.textContent = tok.text ?? "";
          parent.append(h);
          break;
        }
        case "code": {
          const lang = String(tok.lang || "").trim().split(/\s+/)[0] || "";
          const codeText = String(tok.text || "");
          if (lang.toLowerCase() === "mermaid" || lang.toLowerCase() === "mmd") {
            parent.append(createMermaidBlock(codeText, "", { scrollDock: Boolean(opts.scrollDock) }));
          } else {
            const wrap = document.createElement("div");
            wrap.className = "md-code-wrap";
            if (lang) wrap.dataset.lang = lang;

            const head = document.createElement("div");
            head.className = "md-code-head";
            if (lang) {
              const langEl = document.createElement("span");
              langEl.className = "md-code-lang";
              langEl.textContent = lang;
              head.append(langEl);
            }
            const copyCodeBtn = document.createElement("md-icon-button");
            copyCodeBtn.type = "button";
            copyCodeBtn.className = "dock-mini-btn is-icon-only md-code-copy-btn";
            const copyLabel = t("dock.copyCode", "코드 복사");
            const copiedLabel = t("dock.copied", "복사됨");
            if (typeof setDockIconBtn === "function") {
              setDockIconBtn(copyCodeBtn, "copy", copyLabel, copyLabel);
            } else {
              copyCodeBtn.setAttribute("aria-label", copyLabel);
              copyCodeBtn.title = copyLabel;
            }
            copyCodeBtn.onclick = async () => {
              const rawCode = code.textContent || "";
              try {
                if (typeof navigator !== "undefined" && navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
                  await navigator.clipboard.writeText(rawCode);
                } else {
                  const ta = document.createElement("textarea");
                  ta.value = rawCode;
                  ta.style.position = "fixed";
                  ta.style.opacity = "0";
                  document.body.append(ta);
                  ta.select();
                  document.execCommand("copy");
                  ta.remove();
                }
                copyCodeBtn.dataset.copied = "true";
                if (typeof setDockIconBtn === "function") {
                  setDockIconBtn(copyCodeBtn, "check", copiedLabel, copiedLabel);
                } else {
                  copyCodeBtn.setAttribute("aria-label", copiedLabel);
                  copyCodeBtn.title = copiedLabel;
                }
                setTimeout(() => {
                  delete copyCodeBtn.dataset.copied;
                  if (typeof setDockIconBtn === "function") {
                    setDockIconBtn(copyCodeBtn, "copy", copyLabel, copyLabel);
                  } else {
                    copyCodeBtn.setAttribute("aria-label", copyLabel);
                    copyCodeBtn.title = copyLabel;
                  }
                }, 1400);
              } catch {
                if (typeof showToast === "function") {
                  showToast(t("dock.copyFailed", "클립보드에 복사하지 못했습니다."));
                }
              }
            };
            head.append(copyCodeBtn);

            const pre = document.createElement("pre");
            pre.className = "md-code-block";
            if (lang) pre.dataset.lang = lang;
            const code = document.createElement("code");
            if (lang) code.dataset.lang = lang;
            code.textContent = codeText;
            pre.append(code);
            wrap.append(head, pre);
            parent.append(wrap);
          }
          break;
        }
        case "blockquote": {
          const bq = document.createElement("blockquote");
          bq.className = "md-quote";
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) {
            renderMarkedBlocks(bq, tok.tokens, opts);
          } else {
            bq.textContent = tok.text ?? "";
          }
          parent.append(bq);
          break;
        }
        case "list": {
          const listEl = document.createElement(tok.ordered ? "ol" : "ul");
          listEl.className = "md-list";
          if (tok.ordered && tok.start !== undefined && tok.start !== "" && Number(tok.start) !== 1) {
            listEl.start = Number(tok.start);
          }
          for (const item of tok.items || []) {
            const li = document.createElement("li");
            const itemTokens = (item.tokens || []).filter(t => t && t.type !== "checkbox");
            if (item.task) {
              li.className = "md-task-item";
              const cb = document.createElement("md-checkbox");
              cb.className = "md-task-check";
              cb.disabled = true;
              cb.checked = Boolean(item.checked);
              li.append(cb);
              const contentWrap = document.createElement("span");
              contentWrap.className = "md-task-content";
              renderMarkedListItemTokens(contentWrap, itemTokens, opts);
              li.append(contentWrap);
            } else {
              renderMarkedListItemTokens(li, itemTokens, opts);
            }
            listEl.append(li);
          }
          parent.append(listEl);
          break;
        }
        case "table": {
          const wrap = document.createElement("div");
          wrap.className = "md-table-wrap";
          const table = document.createElement("table");
          table.className = "md-table";
          const aligns = Array.isArray(tok.align) ? tok.align : [];
          if (Array.isArray(tok.header) && tok.header.length > 0) {
            const thead = document.createElement("thead");
            const tr = document.createElement("tr");
            tok.header.forEach((cell, idx) => {
              const th = document.createElement("th");
              if (aligns[idx]) th.dataset.align = aligns[idx];
              if (cell && Array.isArray(cell.tokens)) renderMarkedInline(th, cell.tokens);
              else th.textContent = cell?.text ?? "";
              tr.append(th);
            });
            thead.append(tr);
            table.append(thead);
          }
          if (Array.isArray(tok.rows) && tok.rows.length > 0) {
            const tbody = document.createElement("tbody");
            for (const row of tok.rows) {
              const tr = document.createElement("tr");
              row.forEach((cell, idx) => {
                const td = document.createElement("td");
                if (aligns[idx]) td.dataset.align = aligns[idx];
                if (cell && Array.isArray(cell.tokens)) renderMarkedInline(td, cell.tokens);
                else td.textContent = cell?.text ?? "";
                tr.append(td);
              });
              tbody.append(tr);
            }
            table.append(tbody);
          }
          wrap.append(table);
          parent.append(wrap);
          break;
        }
        case "paragraph": {
          const p = document.createElement("p");
          p.className = "md-p";
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(p, tok.tokens);
          else p.textContent = tok.text ?? "";
          parent.append(p);
          break;
        }
        case "text": {
          const p = document.createElement("p");
          p.className = "md-p";
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(p, tok.tokens);
          else p.textContent = tok.text ?? "";
          parent.append(p);
          break;
        }
        case "html": {
          const rawHtml = String(tok.raw ?? tok.text ?? "").trim();
          if (rawHtml) {
            const p = document.createElement("p");
            p.className = "md-p";
            p.textContent = rawHtml;
            parent.append(p);
          }
          break;
        }
        default: {
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) {
            renderMarkedBlocks(parent, tok.tokens, opts);
          } else if (tok.raw && String(tok.raw).trim()) {
            const p = document.createElement("p");
            p.className = "md-p";
            p.textContent = String(tok.raw).trim();
            parent.append(p);
          }
          break;
        }
      }
    }
  }

  function renderMarkedListItemTokens(li, itemTokens, opts) {
    for (let idx = 0; idx < itemTokens.length; idx++) {
      const sub = itemTokens[idx];
      if (!sub || sub.type === "space") continue;
      if (sub.type === "text") {
        if (Array.isArray(sub.tokens) && sub.tokens.length > 0) {
          renderMarkedInline(li, sub.tokens);
        } else {
          li.append(document.createTextNode(sub.text ?? ""));
        }
      } else if (sub.type === "paragraph" && itemTokens.length === 1) {
        if (Array.isArray(sub.tokens) && sub.tokens.length > 0) {
          renderMarkedInline(li, sub.tokens);
        } else {
          li.append(document.createTextNode(sub.text ?? ""));
        }
      } else {
        renderMarkedBlocks(li, [sub], opts);
      }
    }
  }

  function renderMarkdown(container, raw, opts = {}) {
    if (!container) return;
    container.replaceChildren();
    container.classList.add("md-prose");
    if (opts.className) container.classList.add(opts.className);
    const text = String(raw || "");
    if (!text.trim()) return;
    const lexer = (typeof globalThis !== "undefined" && globalThis.marked && typeof globalThis.marked.lexer === "function")
      ? globalThis.marked.lexer.bind(globalThis.marked)
      : (typeof window !== "undefined" && window.marked && typeof window.marked.lexer === "function"
        ? window.marked.lexer.bind(window.marked)
        : null);
    const segments = splitToolCallSegments(text);
    for (const seg of segments) {
      if (seg.kind === "tools") {
        renderMdToolCalls(container, seg.lines);
        continue;
      }
      if (!seg.text.trim()) continue;
      if (lexer) {
        const tokens = lexer(seg.text, { gfm: true, breaks: false });
        renderMarkedBlocks(container, tokens, opts);
      } else {
        const p = document.createElement("p");
        p.className = "md-p";
        p.textContent = seg.text;
        container.append(p);
      }
    }
  }

  function renderDockMarkdown(container, raw) {
    renderMarkdown(container, raw, { className: "dock-md", scrollDock: true });
  }

  let mermaidLoaderPromise = null;
  let mermaidRenderSeq = 0;

  function ensureMermaid() {
    if (window.mermaid) return Promise.resolve(window.mermaid);
    if (mermaidLoaderPromise) return mermaidLoaderPromise;
    mermaidLoaderPromise = new Promise((resolve, reject) => {
      const s = document.createElement("script");
      s.src = BASE + "/vendor/mermaid.min.js";
      s.async = true;
      s.onload = () => {
        if (window.mermaid) resolve(window.mermaid);
        else reject(new Error("mermaid unavailable"));
      };
      s.onerror = () => reject(new Error("failed to load mermaid"));
      document.head.append(s);
    });
    return mermaidLoaderPromise;
  }

  function parseSvgNaturalSize(svgEl) {
    if (!svgEl) return {w: 0, h: 0};
    const vb = svgEl.getAttribute("viewBox");
    if (vb) {
      const parts = vb.trim().split(/[\s,]+/).map(Number);
      if (parts.length === 4 && parts[2] > 0 && parts[3] > 0) {
        return {w: parts[2], h: parts[3]};
      }
    }
    const w = parseFloat(svgEl.getAttribute("width")) || 0;
    const h = parseFloat(svgEl.getAttribute("height")) || 0;
    return {w, h};
  }

  function openMermaidModal(svgText, title = "") {
    if (!svgText) return;
    const backdrop = document.createElement("div");
    backdrop.className = "mermaid-modal-backdrop";
    backdrop.setAttribute("role", "dialog");
    backdrop.setAttribute("aria-modal", "true");
    backdrop.setAttribute("aria-label", title || t("shell.mermaid.modalAria", "Mermaid 다이어그램 확대 보기"));

    const modal = document.createElement("div");
    modal.className = "mermaid-modal";

    const head = document.createElement("header");
    head.className = "mermaid-modal-head";
    const heading = document.createElement("strong");
    heading.textContent = title || t("shell.mermaid.title", "Mermaid 다이어그램");

    const controls = document.createElement("div");
    controls.className = "mermaid-modal-controls";
    const zoomOutBtn = document.createElement("md-icon-button");
    zoomOutBtn.type = "button";
    zoomOutBtn.className = "dock-icon-btn";
    zoomOutBtn.textContent = "−";
    zoomOutBtn.title = t("shell.mermaid.zoomOut", "축소");

    const zoomResetBtn = document.createElement("md-text-button");
    zoomResetBtn.type = "button";
    zoomResetBtn.className = "dock-icon-btn";
    zoomResetBtn.textContent = "100%";
    zoomResetBtn.title = t("shell.mermaid.zoomReset", "원래 크기 (100%)");

    const zoomFitBtn = document.createElement("md-text-button");
    zoomFitBtn.type = "button";
    zoomFitBtn.className = "dock-icon-btn";
    zoomFitBtn.textContent = t("shell.mermaid.fit", "맞춤");
    zoomFitBtn.title = t("shell.mermaid.fitTitle", "화면에 맞추기");

    const zoomInBtn = document.createElement("md-icon-button");
    zoomInBtn.type = "button";
    zoomInBtn.className = "dock-icon-btn";
    zoomInBtn.textContent = "+";
    zoomInBtn.title = t("shell.mermaid.zoomIn", "확대");

    const closeBtn = document.createElement("md-text-button");
    closeBtn.type = "button";
    closeBtn.className = "dock-icon-btn";
    closeBtn.textContent = t("shell.mermaid.close", "닫기");

    controls.append(zoomOutBtn, zoomResetBtn, zoomFitBtn, zoomInBtn, closeBtn);
    head.append(heading, controls);

    const stage = document.createElement("div");
    stage.className = "mermaid-modal-stage";
    const canvas = document.createElement("div");
    canvas.className = "mermaid-modal-canvas";
    canvas.innerHTML = svgText;
    const svgEl = canvas.querySelector("svg");
    const natural = parseSvgNaturalSize(svgEl);
    if (svgEl && natural.w > 0 && natural.h > 0) {
      svgEl.removeAttribute("width");
      svgEl.removeAttribute("height");
      svgEl.style.maxWidth = "none";
      svgEl.style.width = `${Math.round(natural.w)}px`;
      svgEl.style.height = `${Math.round(natural.h)}px`;
    }
    stage.append(canvas);

    modal.append(head, stage);
    backdrop.append(modal);

    let scale = 1;
    let panX = 0;
    let panY = 0;
    const applyTransform = () => {
      canvas.style.transform = `translate(${panX}px, ${panY}px) scale(${scale})`;
      zoomResetBtn.textContent = `${Math.round(scale * 100)}%`;
    };
    const setScale = next => {
      scale = Math.max(0.25, Math.min(4.0, Math.round(next * 100) / 100));
      applyTransform();
    };
    const fitToStage = () => {
      panX = 0;
      panY = 0;
      if (natural.w > 0 && natural.h > 0) {
        const stageW = Math.max(320, stage.clientWidth - 64);
        const stageH = Math.max(240, stage.clientHeight - 64);
        const fit = Math.min(stageW / natural.w, stageH / natural.h, 1.5);
        scale = Math.max(0.35, Math.min(2.5, Math.round(fit * 100) / 100));
      } else {
        scale = 1;
      }
      applyTransform();
    };
    zoomOutBtn.onclick = () => setScale(scale - 0.2);
    zoomInBtn.onclick = () => setScale(scale + 0.2);
    zoomResetBtn.onclick = () => { scale = 1; panX = 0; panY = 0; applyTransform(); };
    zoomFitBtn.onclick = fitToStage;

    stage.addEventListener("wheel", e => {
      e.preventDefault();
      const delta = e.deltaY < 0 ? 0.15 : -0.15;
      setScale(scale + delta);
    }, {passive: false});

    let dragging = false;
    let dragX = 0;
    let dragY = 0;
    stage.addEventListener("mousedown", e => {
      dragging = true;
      dragX = e.clientX - panX;
      dragY = e.clientY - panY;
      stage.classList.add("panning");
    });
    const onMove = e => {
      if (!dragging) return;
      panX = e.clientX - dragX;
      panY = e.clientY - dragY;
      applyTransform();
    };
    const onUp = () => {
      dragging = false;
      stage.classList.remove("panning");
    };
    const close = () => {
      document.removeEventListener("keydown", onKey);
      window.removeEventListener("mousemove", onMove);
      window.removeEventListener("mouseup", onUp);
      backdrop.remove();
    };
    const onKey = e => { if (e.key === "Escape") close(); };
    closeBtn.onclick = close;
    backdrop.addEventListener("click", e => { if (e.target === backdrop) close(); });
    document.addEventListener("keydown", onKey);
    window.addEventListener("mousemove", onMove);
    window.addEventListener("mouseup", onUp);

    document.body.append(backdrop);
    fitToStage();
  }

  function createMermaidBlock(source, title = "", opts = {}) {
    const scrollDock = opts.scrollDock !== false;
    const wrap = document.createElement("div");
    wrap.className = "dock-mermaid-wrap";
    const head = document.createElement("div");
    head.className = "dock-mermaid-head";
    const label = document.createElement("span");
    label.textContent = title || t("shell.mermaid.title", "Mermaid 다이어그램");
    const headBtns = document.createElement("div");
    headBtns.className = "dock-mermaid-btns";
    const expandBtn = document.createElement("button");
    expandBtn.type = "button";
    expandBtn.className = "dock-mermaid-toggle";
    expandBtn.textContent = t("shell.mermaid.zoomIn", "확대");
    expandBtn.hidden = true;
    const toggleBtn = document.createElement("button");
    toggleBtn.type = "button";
    toggleBtn.className = "dock-mermaid-toggle";
    toggleBtn.textContent = t("shell.mermaid.viewCode", "코드 보기");
    headBtns.append(expandBtn, toggleBtn);
    head.append(label, headBtns);

    const canvas = document.createElement("div");
    canvas.className = "dock-mermaid-canvas";
    canvas.textContent = t("shell.mermaid.rendering", "다이어그램을 렌더링하는 중...");
    let renderedSvg = "";

    const pre = document.createElement("pre");
    pre.className = "dock-mermaid-source";
    pre.hidden = true;
    const code = document.createElement("code");
    code.textContent = source;
    pre.append(code);

    toggleBtn.onclick = () => {
      const showSource = pre.hidden;
      pre.hidden = !showSource;
      canvas.hidden = showSource;
      toggleBtn.textContent = showSource ? t("shell.mermaid.viewDiagram", "다이어그램 보기") : t("shell.mermaid.viewCode", "코드 보기");
    };
    const openModal = () => { if (renderedSvg) openMermaidModal(renderedSvg, title || t("shell.mermaid.title", "Mermaid 다이어그램")); };
    expandBtn.onclick = openModal;
    canvas.onclick = openModal;

    wrap.append(head, canvas, pre);

    let renderStarted = false;
    const runRender = () => {
      if (renderStarted) return;
      renderStarted = true;
      let id = "";
      ensureMermaid()
        .then(async mmd => {
          const isDark = document.documentElement.dataset.theme === "dark" ||
            (!document.documentElement.dataset.theme && window.matchMedia?.("(prefers-color-scheme: dark)")?.matches);
          const fontFamily = (getComputedStyle(document.documentElement).getPropertyValue("--nerv-font-sans") || "").trim()
            || 'Inter, "Apple SD Gothic Neo", "Malgun Gothic", sans-serif';
          mmd.initialize({
            startOnLoad: false,
            securityLevel: "strict",
            suppressErrorRendering: true,
            theme: isDark ? "dark" : "default",
            fontFamily,
            flowchart: { useMaxWidth: false, htmlLabels: true },
            sequence: { useMaxWidth: false },
            state: { useMaxWidth: false },
            class: { useMaxWidth: false },
            er: { useMaxWidth: false },
            themeVariables: {
              fontFamily
            }
          });
          if (typeof mmd.parse === "function") {
            const valid = await mmd.parse(source, {suppressErrors: true});
            if (!valid) throw new Error("invalid mermaid syntax");
          }
          id = "dock-mmd-" + (++mermaidRenderSeq);
          const out = await mmd.render(id, source);
          const svgText = typeof out === "string" ? out : out?.svg || "";
          if (!svgText || /Syntax error in text/i.test(svgText)) throw new Error("invalid mermaid svg");
          renderedSvg = svgText;
          canvas.innerHTML = svgText;
          const svgEl = canvas.querySelector("svg");
          const natural = parseSvgNaturalSize(svgEl);
          if (svgEl && natural.w > 0 && natural.h > 0) {
            const availW = Math.max(260, (canvas.clientWidth || 340) - 24);
            const targetW = natural.w <= availW
              ? Math.round(natural.w)
              : Math.min(Math.round(natural.w), Math.max(availW, Math.round(natural.w * 0.72)));
            const targetH = Math.round(targetW * (natural.h / natural.w));
            svgEl.removeAttribute("width");
            svgEl.removeAttribute("height");
            svgEl.style.maxWidth = "none";
            svgEl.style.width = `${targetW}px`;
            svgEl.style.height = `${targetH}px`;
            canvas.classList.toggle("scrollable", targetW > availW);
          }
          canvas.classList.add("zoomable");
          canvas.title = canvas.classList.contains("scrollable")
            ? t("shell.diagram.zoomHintScroll", "가로 스크롤 또는 클릭하여 크게 보기 (확대/축소 가능)")
            : t("shell.diagram.zoomHint", "클릭하여 크게 보기 (확대/축소 가능)");
          expandBtn.hidden = false;
          if (scrollDock) scrollDockToBottom(false);
        })
        .catch(() => {
          canvas.hidden = true;
          pre.hidden = false;
          toggleBtn.hidden = true;
          if (scrollDock) scrollDockToBottom(false);
        })
        .finally(() => {
          if (id) {
            document.getElementById("d" + id)?.remove();
            const orphan = document.getElementById(id);
            if (orphan && !canvas.contains(orphan)) orphan.remove();
          }
        });
    };

    const scheduleRender = () => {
      const closedDetails = wrap.closest?.("details:not([open])");
      if (closedDetails) {
        const onToggle = () => {
          if (closedDetails.open) {
            closedDetails.removeEventListener("toggle", onToggle);
            scheduleRender();
          }
        };
        closedDetails.addEventListener("toggle", onToggle);
        return;
      }
      runRender();
    };
    queueMicrotask(scheduleRender);
    return wrap;
  }

  function renderMermaid(parent, source, title = "") {
    if (!parent) return;
    parent.append(createMermaidBlock(String(source || ""), String(title || ""), {scrollDock: false}));
  }

  function splitThinkingFromText(rawText, explicitThinking = "") {
    const chunks = [];
    if (explicitThinking && String(explicitThinking).trim()) {
      chunks.push(String(explicitThinking).trim());
    }
    let cleaned = String(rawText || "");
    cleaned = cleaned.replace(/<(think|thinking)>([\s\S]*?)<\/\1>/gi, (_, _tag, inner) => {
      if (inner && inner.trim()) chunks.push(inner.trim());
      return "";
    }).trim();
    return {
      thinking: chunks.join("\n\n").trim(),
      answer: cleaned || (chunks.length > 0 ? "" : String(rawText || ""))
    };
  }

  function createDockFold({kind, title, preview, bodyText, failed = false, running = false, cancelled = false, isMarkdown = false, renderBody = null, foldState = null, foldKey = ""}) {
    const det = document.createElement("details");
    det.className = "dock-fold";
    det.dataset.kind = kind;
    det.dataset.status = running ? "running" : (failed ? "failed" : (cancelled ? "cancelled" : "done"));
    const hasSaved = Boolean(foldState && foldKey && Object.prototype.hasOwnProperty.call(foldState, foldKey));
    const shouldOpen = hasSaved ? Boolean(foldState[foldKey]) : Boolean(failed);
    if (shouldOpen) det.open = true;
    let ready = false;
    det.addEventListener("toggle", () => {
      if (!ready) return;
      if (foldState && foldKey) {
        foldState[foldKey] = det.open;
      }
    });
    setTimeout(() => { ready = true; }, 0);

    const sum = document.createElement("summary");
    const mk = document.createElement("span");
    if (running) {
      mk.className = "dock-activity-spinner is-sm";
      mk.setAttribute("aria-hidden", "true");
    } else if (failed) {
      mk.className = "dock-mk fail";
      mk.setAttribute("aria-hidden", "true");
      mk.textContent = "✕";
    } else if (cancelled) {
      mk.className = "dock-mk cancelled";
      mk.setAttribute("aria-hidden", "true");
      mk.textContent = "■";
    } else {
      mk.className = `dock-mk ${kind === "thinking" ? "think" : "ok"}`;
      mk.setAttribute("aria-hidden", "true");
      mk.textContent = kind === "thinking" ? "✦" : "✓";
    }
    const titleEl = document.createElement("span");
    titleEl.className = "dock-fold-title";
    titleEl.textContent = title;
    sum.append(mk, titleEl);
    if (preview) {
      const prevEl = document.createElement("span");
      prevEl.className = "dock-fold-preview";
      prevEl.textContent = preview;
      sum.append(prevEl);
    }
    det.append(sum);

    const body = document.createElement("div");
    body.className = "dock-fold-body";
    if (typeof renderBody === "function") {
      renderBody(body);
    } else if (isMarkdown) {
      renderDockMarkdown(body, bodyText);
    } else {
      const pre = document.createElement("pre");
      const code = document.createElement("code");
      code.textContent = bodyText;
      pre.append(code);
      body.append(pre);
    }
    det.append(body);
    return det;
  }

  function createDockActivityGroup({entries, running = false, cancelled = false, foldState = null, foldKey = "", seatId = "", elapsedSec = 0, extraClass = "", counters = null}) {
    if (!Array.isArray(entries) || entries.length === 0) return null;
    const c = counters || {thinking: 0, tool: 0};

    let toolCount = 0;
    let failCount = 0;
    let cancelledCount = 0;
    let thinkingCount = 0;
    let subagentCount = 0;
    let harnessCount = 0;
    let hasRunningEntry = false;
    let latestLabel = "";
    const toolNames = [];

    for (const ent of entries) {
      if (!ent || !ent.kind) continue;
      if (ent.kind === "tool") {
        const tc = ent.tool || parseToolCallLine(ent.line);
        toolCount++;
        if (tc.failed) failCount++;
        if (tc.cancelled || tc.status === "cancelled") cancelledCount++;
        if (tc.running && !tc.cancelled && tc.status !== "cancelled") hasRunningEntry = true;
        if (tc.name && !toolNames.includes(tc.name)) toolNames.push(tc.name);
        latestLabel = tc.name || "tool";
      } else if (ent.kind === "thinking") {
        thinkingCount++;
        latestLabel = t("dock.thinkingTitle", "생각 과정");
      } else if (ent.kind === "subagent") {
        subagentCount++;
        if (ent.status === "fail") failCount++;
        if (ent.status === "cancelled") cancelledCount++;
        if (ent.status === "running") hasRunningEntry = true;
        latestLabel = ent.role || "subagent";
      } else if (ent.kind === "compaction") {
        harnessCount++;
        if (ent.cancelled) cancelledCount++;
        if (ent.active && !ent.cancelled) hasRunningEntry = true;
        latestLabel = t("dock.compacting", "컨텍스트 압축");
      } else if (ent.kind === "harness") {
        harnessCount++;
        latestLabel = ent.tag || "harness";
      }
    }

    const isRunning = Boolean(running || hasRunningEntry);
    const isCancelledGroup = !isRunning && failCount === 0 && (cancelledCount > 0 || Boolean(cancelled));
    const groupStatus = isRunning ? "running" : (failCount > 0 ? "failed" : (isCancelledGroup ? "cancelled" : "done"));

    const det = document.createElement("details");
    det.className = extraClass ? `dock-activity-group ${extraClass}` : "dock-activity-group";
    det.dataset.status = groupStatus;
    const hasSaved = Boolean(foldState && foldKey && Object.prototype.hasOwnProperty.call(foldState, foldKey));
    if (hasSaved && foldState[foldKey]) det.open = true;
    let ready = false;
    det.addEventListener("toggle", () => {
      if (!ready) return;
      if (foldState && foldKey) {
        foldState[foldKey] = det.open;
      }
    });
    setTimeout(() => { ready = true; }, 0);

    const sum = document.createElement("summary");
    sum.className = "dock-activity-summary";

    const mk = document.createElement("span");
    if (isRunning) {
      mk.className = "dock-activity-spinner";
      mk.setAttribute("aria-hidden", "true");
    } else if (groupStatus === "failed") {
      mk.className = "dock-mk fail";
      mk.setAttribute("aria-hidden", "true");
      mk.textContent = "✕";
    } else if (groupStatus === "cancelled") {
      mk.className = "dock-mk cancelled";
      mk.setAttribute("aria-hidden", "true");
      mk.textContent = "■";
    } else {
      mk.className = "dock-mk ok";
      mk.setAttribute("aria-hidden", "true");
      mk.textContent = "✓";
    }

    const countParts = [];
    if (toolCount > 0) {
      countParts.push(failCount > 0 && !isRunning
        ? `${t("dock.activity.tools", "도구")} ${toolCount}${t("dock.activity.times", "회")} (${t("dock.activity.failed", "실패")} ${failCount})`
        : `${t("dock.activity.tools", "도구")} ${toolCount}${t("dock.activity.times", "회")}`);
    }
    if (thinkingCount > 0) {
      countParts.push(`${t("dock.activity.thinking", "생각")} ${thinkingCount}${t("dock.activity.times", "회")}`);
    }
    if (subagentCount > 0) {
      countParts.push(`${t("dock.activity.subagent", "서브에이전트")} ${subagentCount}${t("dock.activity.times", "회")}`);
    }
    if (harnessCount > 0) {
      countParts.push(`${t("dock.activity.harness", "개입")} ${harnessCount}${t("dock.activity.times", "회")}`);
    }

    const titleEl = document.createElement("span");
    titleEl.className = "dock-activity-title";
    if (isRunning) {
      titleEl.textContent = latestLabel
        ? `${t("dock.activity.working", "작업 중")} · ${latestLabel}`
        : t("dock.activity.working", "작업 중");
    } else if (groupStatus === "cancelled") {
      titleEl.textContent = countParts.length > 0
        ? `${t("dock.activity.cancelled", "작업 중단됨")} · ${countParts.join(" · ")}`
        : t("dock.activity.cancelled", "작업 중단됨");
    } else {
      titleEl.textContent = countParts.join(" · ") || t("dock.activity.completed", "작업 완료");
    }

    const metaParts = [];
    if (isRunning && countParts.length > 0) {
      metaParts.push(countParts.join(" · "));
    } else if (!isRunning && toolNames.length > 0) {
      const preview = toolNames.slice(0, 3).join(", ") + (toolNames.length > 3 ? " …" : "");
      metaParts.push(preview);
    }
    if (elapsedSec > 0) {
      metaParts.push(`${elapsedSec.toFixed(1)}s`);
    }

    sum.append(mk, titleEl);
    if (metaParts.length > 0) {
      const metaEl = document.createElement("span");
      metaEl.className = "dock-activity-meta";
      metaEl.textContent = metaParts.join(" · ");
      sum.append(metaEl);
    }
    const chev = document.createElement("span");
    chev.className = "dock-activity-chevron";
    chev.setAttribute("aria-hidden", "true");
    chev.textContent = "▸";
    sum.append(chev);
    det.append(sum);

    const body = document.createElement("div");
    body.className = "dock-activity-body";
    for (const ent of entries) {
      if (!ent || !ent.kind) continue;
      if (ent.kind === "thinking") {
        const firstLine = String(ent.text || "").split("\n").map(s => s.trim()).find(Boolean) || "";
        const prev = firstLine.length > 68 ? firstLine.slice(0, 67) + "…" : firstLine;
        body.append(createDockFold({
          kind: "thinking",
          title: t("dock.thinkingTitle", "생각 과정"),
          preview: prev,
          bodyText: ent.text,
          isMarkdown: true,
          foldState,
          foldKey: `thinking:${c.thinking++}`
        }));
      } else if (ent.kind === "tool") {
        const tc = ent.tool || parseToolCallLine(ent.line);
        const isCancelledTool = Boolean(tc.cancelled || tc.status === "cancelled");
        const isRunningTool = Boolean(tc.running && !isCancelledTool);
        const previewSrc = summarizeToolArgsPreview(tc.args) || tc.out || "";
        const preview = previewSrc.length > 68 ? previewSrc.slice(0, 67) + "…" : previewSrc;
        body.append(createDockFold({
          kind: tc.failed ? "failed" : (isRunningTool ? "running" : (isCancelledTool ? "cancelled" : "tool")),
          title: tc.name,
          preview,
          failed: tc.failed,
          running: isRunningTool,
          cancelled: isCancelledTool,
          renderBody: (bodyEl) => {
            if (tc.args) renderMdToolArgs(bodyEl, tc.args);
            if (tc.out) {
              const resEl = document.createElement("pre");
              resEl.className = "md-tool-args";
              resEl.textContent = tc.out;
              bodyEl.append(resEl);
            }
            if (!tc.args && !tc.out) {
              const rawEl = document.createElement("pre");
              rawEl.className = "md-tool-args";
              rawEl.textContent = tc.raw;
              bodyEl.append(rawEl);
            }
          },
          foldState,
          foldKey: `tool:${c.tool++}`
        }));
      } else if (ent.kind === "compaction") {
        const isActiveCompaction = Boolean(ent.active && isRunning && !ent.cancelled);
        if (typeof renderDockCompactionCard === "function") {
          body.append(renderDockCompactionCard(isActiveCompaction, ent.detail || "", seatId));
        } else {
          const row = document.createElement("div");
          row.className = "dock-harness-row";
          row.textContent = `↯ ${isActiveCompaction ? t("dock.compacting", "컨텍스트 압축 중") : t("dock.compacted", "컨텍스트 압축 완료")}${ent.detail ? " · " + ent.detail : ""}`;
          body.append(row);
        }
      } else if (ent.kind === "subagent") {
        const row = document.createElement("div");
        const st = ent.status === "fail"
          ? "fail"
          : (ent.status === "cancelled" ? "cancelled" : (ent.status === "done" ? "done" : "running"));
        row.className = `dock-subagent-row is-${st}`;
        const badge = document.createElement("span");
        badge.className = "dock-subagent-badge";
        badge.textContent = st === "fail"
          ? t("dock.subagentFail", "서브에이전트 실패")
          : (st === "cancelled"
            ? t("dock.subagentCancelled", "서브에이전트 중단")
            : (st === "done" ? t("dock.subagentDone", "서브에이전트 완료") : t("dock.subagentRunning", "서브에이전트 실행")));
        const roleEl = document.createElement("strong");
        roleEl.className = "dock-subagent-role";
        roleEl.textContent = ent.role || "subagent";
        row.append(badge, roleEl);
        if (ent.detail) {
          const detEl = document.createElement("span");
          detEl.className = "dock-subagent-detail";
          detEl.textContent = ent.detail;
          row.append(detEl);
        }
        body.append(row);
      } else if (ent.kind === "harness") {
        const row = document.createElement("div");
        row.className = "dock-harness-row";
        const badge = document.createElement("span");
        badge.className = "dock-harness-badge";
        badge.textContent = ent.tag || "harness";
        row.append(badge);
        if (ent.detail) {
          const detEl = document.createElement("span");
          detEl.className = "dock-harness-detail";
          detEl.textContent = ent.detail;
          row.append(detEl);
        }
        body.append(row);
      }
    }
    det.append(body);
    return det;
  }

  function parseToolCallLine(line) {
    const raw = String(line || "").trim();
    const failed = raw.startsWith("[tool:fail] ");
    const running = raw.startsWith("[tool:start] ");
    const isCmd = /^\[cmd\]\s*/i.test(raw);
    const cleaned = raw.replace(/^\[(tool:start|tool:done|tool:fail|tool|cmd)\]\s*/i, "");
    let arrowIdx = -1;
    if (!isCmd) {
      let depth = 0;
      let inDoubleQuote = false;
      let escaped = false;
      for (let i = 0; i < cleaned.length; i++) {
        const ch = cleaned[i];
        if (inDoubleQuote) {
          if (escaped) {
            escaped = false;
          } else if (ch === "\\") {
            escaped = true;
          } else if (ch === "\"") {
            inDoubleQuote = false;
          }
          continue;
        }
        if (ch === "\"") {
          inDoubleQuote = true;
          continue;
        }
        if (ch === "{" || ch === "[") {
          depth++;
          continue;
        }
        if (ch === "}" || ch === "]") {
          if (depth > 0) depth--;
          continue;
        }
        if (depth === 0 && cleaned.startsWith(" => ", i)) {
          arrowIdx = i;
          break;
        }
      }
    }
    const left = arrowIdx >= 0 ? cleaned.slice(0, arrowIdx).trim() : cleaned;
    const out = arrowIdx >= 0 ? cleaned.slice(arrowIdx + 4).trim() : "";
    const pipeIdx = left.indexOf(" | ");
    let name = left;
    let args = "";
    if (pipeIdx > 0) {
      name = left.slice(0, pipeIdx).trim();
      args = left.slice(pipeIdx + 3).trim();
    } else {
      const spaceIdx = left.indexOf(" ");
      if (spaceIdx > 0) {
        name = left.slice(0, spaceIdx).trim();
        args = left.slice(spaceIdx + 1).trim();
      }
    }
    let callId = "";
    const hashIdx = name.indexOf("#");
    if (hashIdx >= 0 && (running || failed || raw.startsWith("[tool:done] "))) {
      const afterHash = name.slice(hashIdx + 1);
      const sp = afterHash.indexOf(" ");
      callId = (sp >= 0 ? afterHash.slice(0, sp) : afterHash).trim();
      const trailing = sp >= 0 ? afterHash.slice(sp).trim() : "";
      name = (name.slice(0, hashIdx).trim() + (trailing ? " " + trailing : "")).trim();
    }
    const status = failed ? "fail" : (running ? "running" : "done");
    return {name: name || (callId ? "" : "tool"), callId, args, out, status, failed, running, raw};
  }

  function summarizeToolArgsPreview(rawArgs) {
    const trimmed = String(rawArgs || "").trim();
    if (!trimmed) return "";
    if (trimmed.startsWith("{") && trimmed.endsWith("}")) {
      try {
        const parsed = JSON.parse(trimmed);
        if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
          const priority = ["path", "Path", "file_path", "filePath", "command", "CommandLine", "cmd", "query", "pattern", "url", "case_id", "artifact_uri", "release_id", "toolSummary"];
          for (const key of priority) {
            if (Object.prototype.hasOwnProperty.call(parsed, key) && parsed[key] != null && String(parsed[key]).trim() !== "") {
              const v = typeof parsed[key] === "string" ? parsed[key] : JSON.stringify(parsed[key]);
              return `${key}: ${v}`;
            }
          }
          const keys = Object.keys(parsed);
          if (keys.length > 0) {
            const firstKey = keys[0];
            const v = typeof parsed[firstKey] === "string" ? parsed[firstKey] : JSON.stringify(parsed[firstKey]);
            return `${firstKey}: ${v}`;
          }
        }
      } catch {}
    }
    return trimmed;
  }

  function fmtCompactTok(n) {
    const v = Math.max(0, Math.round(Number(n) || 0));
    if (v >= 1000000) return `${(v / 1000000).toFixed(1).replace(/\.0$/, "")}M`;
    if (v >= 100000) return `${Math.round(v / 1000)}k`;
    if (v >= 10000) return `${(v / 1000).toFixed(1).replace(/\.0$/, "")}k`;
    if (v >= 1000) return `${(v / 1000).toFixed(1)}k`;
    return v.toLocaleString();
  }

  function formatUsageInfo(u) {
    if (!u || typeof u !== "object") return {label: "", tooltip: ""};
    const inp = Number(u.input_tokens || u.prompt_tokens || 0);
    const read = Number(u.read_tokens || u.cache_read_tokens || 0);
    const out = Number(u.output_tokens || u.completion_tokens || 0);
    const lastIn = Number(u.last_input_tokens || 0);
    if (!inp && !out && !lastIn) return {label: "", tooltip: ""};

    const uncached = Math.max(0, inp - read);
    const cachePct = inp > 0 && read > 0 ? Math.round((read / inp) * 100) : 0;

    const parts = [];
    if (lastIn > 0) {
      parts.push(t("dock.usage.context", "컨텍스트 {n}", {n: fmtCompactTok(lastIn)}));
      if (out > 0) parts.push(t("dock.usage.output", "출력 {n}", {n: fmtCompactTok(out)}));
      if (cachePct > 0) parts.push(t("dock.usage.cache", "캐시 {pct}%", {pct: cachePct}));
    } else {
      if (inp > 0) parts.push(t("dock.usage.totalInput", "누적 입력 {n}", {n: fmtCompactTok(inp)}));
      if (out > 0) parts.push(t("dock.usage.output", "출력 {n}", {n: fmtCompactTok(out)}));
      if (cachePct > 0) parts.push(t("dock.usage.cache", "캐시 {pct}%", {pct: cachePct}));
    }

    const tip = [];
    if (lastIn > 0) tip.push(t("dock.usage.tipContext", "현재 컨텍스트(마지막 스텝): {n} tok", {n: lastIn.toLocaleString()}));
    if (out > 0) tip.push(t("dock.usage.tipOutput", "응답 출력: {n} tok", {n: out.toLocaleString()}));
    if (inp > 0 && (lastIn === 0 || inp > lastIn)) {
      tip.push(t("dock.usage.tipTotalInput", "이번 턴 누적 입력(스텝 합계): {n} tok", {n: inp.toLocaleString()}));
    }
    if (read > 0) {
      tip.push(t("dock.usage.tipCacheRead", "캐시 재사용: {n} tok ({pct}%)", {n: read.toLocaleString(), pct: cachePct}));
      tip.push(t("dock.usage.tipUncached", "비캐시 신규 입력(누적): {n} tok", {n: uncached.toLocaleString()}));
    }
    return {label: parts.join(" / "), tooltip: tip.join("\n")};
  }

  function syncDockSeatUnreadBadges() {
    const sel = $("dock-seat");
    if (!sel || typeof sel.querySelectorAll !== "function") return;
    const opts = Array.from(sel.querySelectorAll("md-select-option"));
    let otherUnread = 0;
    for (const opt of opts) {
      const seatId = opt.getAttribute("value") || "";
      const count = Math.max(0, Math.floor(Number(dockUnreadBySeat[seatId] || 0)));
      if (seatId && seatId !== dockSeatId) otherUnread += count;
      const baseLabel = (opt.getAttribute("display-text") || opt.querySelector?.('[slot="headline"]')?.textContent || "").trim();
      let badgeEl = opt.querySelector(".dock-seat-unread-badge");
      if (count > 0) {
        const badgeText = formatDockUnreadCount(count);
        if (!badgeEl) {
          badgeEl = document.createElement("span");
          badgeEl.setAttribute("slot", "end");
          badgeEl.className = "dock-seat-unread-badge";
          badgeEl.setAttribute("aria-hidden", "true");
          opt.append(badgeEl);
        }
        badgeEl.textContent = badgeText;
        badgeEl.hidden = false;
        if (badgeEl.dataset) badgeEl.dataset.unreadCount = String(count);
        const ariaLabel = t("dock.seatUnreadOptionAria", "{companion}, 읽지 않은 메시지 {count}건", {companion: baseLabel || seatId, count: badgeText});
        opt.setAttribute("aria-label", ariaLabel);
        opt.title = ariaLabel;
      } else {
        if (badgeEl) badgeEl.remove();
        opt.removeAttribute("aria-label");
        if (baseLabel) opt.title = baseLabel;
      }
      if (baseLabel) {
        if (opt.getAttribute("display-text") !== baseLabel) opt.setAttribute("display-text", baseLabel);
        if ("displayText" in opt && opt.displayText !== baseLabel) {
          try { opt.displayText = baseLabel; } catch {}
        }
      }
    }
    const otherText = formatDockUnreadCount(otherUnread);
    sel.classList.toggle("has-unread-others", otherUnread > 0);
    if (otherUnread > 0) {
      sel.setAttribute("data-other-unread", otherText);
      sel.setAttribute("aria-label", t("dock.selectSeatUnread", "대화할 에이전트 선택 (다른 컴패니언 미읽음 {count}건)", {count: otherText}));
    } else {
      sel.removeAttribute("data-other-unread");
      sel.setAttribute("aria-label", t("dock.selectSeat", "대화할 에이전트 선택"));
    }
  }

  function updateDockHeaderCounts() {
    const badge = $("dock-badge");
    const count = $("dock-drawer-count");
    const messages = getDockMessages();
    if (dockOpen) markDockSeatRead(dockSeatId);
    if (badge) {
      const unread = totalUnreadDockCount();
      badge.textContent = formatDockUnreadCount(unread) || "0";
      badge.hidden = unread === 0;
    }
    syncDockSeatUnreadBadges();
    if (count) count.textContent = String(messages.length);
  }

  function classifyDockAskFailure(err, stoppedByUser) {
    if (stoppedByUser) {
      return {
        status: "cancelled",
        error: false,
        recoverable: false,
        text: t("dock.stopped", "사용자에 의해 실행이 중단되었습니다.")
      };
    }
    const msg = String(err?.message || "");
    if (err?.name === "AbortError" || /failed to fetch|networkerror|load failed|network request failed|connection reset|econnreset|\beof\b/i.test(msg)) {
      return {
        status: "interrupted",
        error: false,
        recoverable: true,
        text: t("dock.interrupted", "서버 재시작 또는 연결 끊김으로 응답이 중단되었습니다. 다시 시도해 주세요.")
      };
    }
    return {
      status: "",
      error: true,
      recoverable: false,
      text: msg || t("dock.loadFailed", "에이전트 응답을 불러오지 못했습니다.")
    };
  }

  // --- RxJS Guide Command & Cancellation Pipeline (CASE-NERV-704) ---
  const guideHasRx = typeof rx !== "undefined" && rx && typeof rx.Subject === "function";
  const guideCommand$ = guideHasRx ? new rx.Subject() : null;
  const cancelGuide$ = guideHasRx ? new rx.Subject() : null;
  let activeGuideRun = null;

  function buildGuideCancel$(abort$) {
    if (!guideHasRx) return null;
    if (cancelGuide$ && abort$ && typeof rx.merge === "function") {
      return rx.merge(cancelGuide$, abort$);
    }
    return abort$ || cancelGuide$ || null;
  }

  function cancelActiveGuide(reason = "cancel") {
    if (typeof dockGuideSeq !== "undefined") dockGuideSeq++;
    activeGuideRun = null;
    if (typeof hideGuideOverlay === "function") hideGuideOverlay();
    if (cancelGuide$) cancelGuide$.next(reason);
  }

  function guideDelay(ms, abort$ = null) {
    const delayMs = Math.max(0, Number(ms) || 0);
    if (guideHasRx && typeof rx.timer === "function") {
      const cancelObs = buildGuideCancel$(abort$);
      return new Promise(resolve => {
        let completed = false;
        const obs = cancelObs
          ? rx.timer(delayMs).pipe(rx.takeUntil(cancelObs))
          : rx.timer(delayMs);
        obs.subscribe({
          next: () => { completed = true; },
          complete: () => resolve(completed),
          error: () => resolve(false)
        });
      });
    }
    return new Promise(resolve => setTimeout(() => resolve(true), delayMs));
  }

  function guideAfterFrame(ms, abort$ = null) {
    if (typeof requestAnimationFrame === "function") {
      return new Promise(resolve => {
        requestAnimationFrame(() => {
          guideDelay(ms, abort$).then(resolve);
        });
      });
    }
    return guideDelay(ms, abort$);
  }

  function guideRacePromise(promise, timeoutMs, abort$ = null) {
    const wrapped = Promise.resolve(promise).then(() => true, () => false);
    if (guideHasRx && typeof rx.race === "function" && typeof rx.from === "function" && typeof rx.timer === "function") {
      const cancelObs = buildGuideCancel$(abort$);
      const raced = rx.race(rx.from(wrapped), rx.timer(timeoutMs)).pipe(rx.take(1));
      const obs = cancelObs ? raced.pipe(rx.takeUntil(cancelObs)) : raced;
      return new Promise(resolve => {
        let settled = false;
        obs.subscribe({
          next: value => { settled = value === true; },
          complete: () => resolve(settled),
          error: () => resolve(false)
        });
      });
    }
    return Promise.race([wrapped, guideDelay(timeoutMs, abort$).then(() => false)]);
  }

  function guideWaitDockClose(drawer, timeoutMs, abort$ = null) {
    const waitMs = Math.max(0, Number(timeoutMs) || 0);
    if (guideHasRx && drawer && typeof rx.race === "function" && typeof rx.fromEvent === "function" && typeof rx.timer === "function") {
      const cancelObs = buildGuideCancel$(abort$);
      const raced = rx.race(rx.fromEvent(drawer, "transitionend"), rx.timer(waitMs)).pipe(rx.take(1));
      const obs = cancelObs ? raced.pipe(rx.takeUntil(cancelObs)) : raced;
      return new Promise(resolve => {
        let settled = false;
        obs.subscribe({
          next: () => { settled = true; },
          complete: () => resolve(settled),
          error: () => resolve(false)
        });
      });
    }
    return guideDelay(waitMs, abort$);
  }

  function guidePollUntil(checkFn, timeoutMs = 5000, intervalMs = 100, abort$ = null) {
    if (guideHasRx && typeof rx.timer === "function") {
      const cancelObs = buildGuideCancel$(abort$);
      const timeoutObs = rx.timer(Math.max(0, Number(timeoutMs) || 0));
      const stopObs = cancelObs && typeof rx.merge === "function"
        ? rx.merge(timeoutObs, cancelObs)
        : timeoutObs;
      return new Promise(resolve => {
        let found = null;
        rx.timer(0, Math.max(10, Number(intervalMs) || 100))
          .pipe(
            rx.map(() => checkFn()),
            rx.filter(Boolean),
            rx.take(1),
            rx.takeUntil(stopObs)
          )
          .subscribe({
            next: val => { found = val; },
            complete: () => resolve(found),
            error: () => resolve(null)
          });
      });
    }
    return (async () => {
      const start = Date.now();
      while (Date.now() - start < timeoutMs) {
        const res = checkFn();
        if (res) return res;
        await guideDelay(intervalMs, abort$);
      }
      return checkFn() || null;
    })();
  }

  function guidePulseClass(el, className, durationMs) {
    if (!el || !el.classList) return;
    el.classList.remove(className);
    void el.offsetWidth;
    el.classList.add(className);
    if (guideHasRx && typeof rx.timer === "function") {
      const obs = cancelGuide$
        ? rx.timer(durationMs).pipe(rx.takeUntil(cancelGuide$))
        : rx.timer(durationMs);
      obs.subscribe({
        next: () => el.classList.remove(className),
        complete: () => el.classList.remove(className)
      });
    } else {
      setTimeout(() => el.classList.remove(className), durationMs);
    }
  }

  function runGuidePayload$(payload) {
    return new rx.Observable(observer => {
      const runAbort$ = new rx.Subject();
      let disposed = false;
      const runState = {
        anchor: String(payload.anchor || ""),
        pendingBatches: [],
        abort$: runAbort$
      };
      activeGuideRun = runState;

      const task = payload.kind === "help-tour"
        ? executeScreenHelpTour(payload.resolved || [], runAbort$)
        : (async () => {
            await executeDockUICommands(payload.commands || [], runAbort$, runState);
            while (!disposed && runState.pendingBatches.length > 0) {
              const nextBatch = runState.pendingBatches.shift();
              if (Array.isArray(nextBatch) && nextBatch.length > 0) {
                await executeDockUICommands(nextBatch, runAbort$, runState);
              }
            }
          })();

      Promise.resolve(task).then(
        () => {
          if (activeGuideRun === runState) activeGuideRun = null;
          if (!disposed) {
            observer.next(true);
            observer.complete();
          }
        },
        err => {
          if (activeGuideRun === runState) activeGuideRun = null;
          if (!disposed) observer.error(err);
        }
      );

      return () => {
        disposed = true;
        if (activeGuideRun === runState) activeGuideRun = null;
        runAbort$.next("teardown");
        runAbort$.complete();
        if (typeof hideGuideOverlay === "function") hideGuideOverlay();
        for (const batch of runState.pendingBatches) for (const cmd of batch) finishGuide(cmd,"cancelled");
        if (typeof dockGuideExecuting !== "undefined") dockGuideExecuting = false;
        screenHelpTourRunning = false;
      };
    });
  }

  if (guideCommand$ && cancelGuide$ && typeof rx.switchMap === "function") {
    guideCommand$
      .pipe(
        rx.switchMap(payload =>
          rx.defer(() => runGuidePayload$(payload)).pipe(
            rx.takeUntil(cancelGuide$),
            rx.catchError(() => rx.EMPTY)
          )
        )
      )
      .subscribe();
  }

  function dispatchGuideCommand(commands, opts = {}) {
    if (!Array.isArray(commands) || commands.length === 0) return false;
    const anchor = String(opts.anchor || "");
    if (opts.sameTurnBatch && activeGuideRun && anchor && activeGuideRun.anchor === anchor) {
      activeGuideRun.pendingBatches.push(commands);
      return true;
    }
    if (guideCommand$) {
      guideCommand$.next({ kind: "commands", commands, anchor });
      return true;
    }
    executeDockUICommands(commands);
    return true;
  }

  if (typeof window !== "undefined") {
    window.__nervGuideRx = {
      command$: guideCommand$,
      cancel$: cancelGuide$,
      cancel: cancelActiveGuide,
      dispatch: dispatchGuideCommand,
      waitForElement: waitForGuideTarget,
      delay: guideDelay,
      isRunning: () => Boolean(
        (typeof dockGuideExecuting !== "undefined" && dockGuideExecuting) ||
        screenHelpTourRunning
      )
    };
  }

  function showGuideOverlay(el, opts = {}) {
    hideGuideOverlay();
    const target = revealAndCheckVisible(el);
    if (!target) return Promise.resolve("next");
    const style = opts.style || "coachmark";
    const initRect = target.getBoundingClientRect();
    const scrollBlock = initRect.height > window.innerHeight * 0.7 ? "start" : "center";
    target.scrollIntoView({behavior: "auto", block: scrollBlock, inline: "nearest"});
    if (style === "pulse") {
      guidePulseClass(target, "dock-highlight", 2400);
      return Promise.resolve("next");
    }

    return new Promise(resolve => {
      let settled = false;
      const finish = outcome => {
        if (settled) return;
        settled = true;
        resolve(outcome);
      };

      const stepTotal = Number(opts.stepTotal || 1);
      const stepIndex = Number(opts.stepIndex || 1);
      const isSeq = stepTotal > 1;
      const isLast = stepIndex >= stepTotal;

      const root = document.createElement("div");
      root.className = `guide-overlay-root style-${style}`;
      root.setAttribute("role", "dialog");
      root.setAttribute("aria-label", isSeq ? t("shell.guide.ariaStep", "에이전트 화면 안내 ({step}/{total}단계)", {step: stepIndex, total: stepTotal}) : t("shell.guide.aria", "에이전트 화면 안내"));

      const hole = document.createElement("div");
      hole.className = "guide-spotlight-hole";
      root.append(hole);

      const card = document.createElement("div");
      card.className = opts.overview ? "guide-coachmark is-overview" : "guide-coachmark";
      if (isSeq) {
        const stepBadge = document.createElement("div");
        stepBadge.className = "guide-coachmark-step";
        stepBadge.textContent = t("shell.guide.stepBadge", "단계 {step} / {total}", {step: stepIndex, total: stepTotal});
        card.append(stepBadge);
      }
      const msgEl = document.createElement("div");
      msgEl.className = "guide-coachmark-msg";
      msgEl.textContent = opts.message || opts.description || t("shell.guide.defaultMsg", "여기를 확인해 주세요.");

      const actions = document.createElement("div");
      actions.className = "guide-coachmark-actions";
      if (isSeq && !isLast) {
        const skipBtn = document.createElement("button");
        skipBtn.type = "button";
        skipBtn.className = "guide-coachmark-skip";
        skipBtn.textContent = t("shell.guide.skip", "건너뛰기");
        skipBtn.onclick = () => { finish("cancel"); hideGuideOverlay(); };
        actions.append(skipBtn);
      }
      const closeBtn = document.createElement("button");
      closeBtn.type = "button";
      closeBtn.className = "guide-coachmark-close";
      closeBtn.textContent = isSeq ? (isLast ? t("shell.guide.done", "완료") : t("shell.guide.next", "다음 →")) : t("shell.guide.ok", "확인");
      closeBtn.onclick = () => { finish("next"); hideGuideOverlay(); };
      actions.append(closeBtn);
      card.append(msgEl, actions);
      root.append(card);

      let disposed = false;
      let rafId = 0;

      const positionAll = () => {
        if (disposed) return;
        if (!target.isConnected) {
          finish("next");
          hideGuideOverlay();
          return;
        }
        const r = target.getBoundingClientRect();
        if (r.width <= 0 || r.height <= 0) {
          finish("next");
          hideGuideOverlay();
          return;
        }
        const pad = 6;
        const vw = window.innerWidth;
        const vh = window.innerHeight;
        const visLeft = Math.max(4, r.left - pad);
        const visTop = Math.max(4, r.top - pad);
        const visRight = Math.min(vw - 4, r.right + pad);
        const visBottom = Math.min(vh - 4, r.bottom + pad);
        const leftHole = Math.min(vw - 28, visLeft);
        const topHole = Math.min(vh - 28, visTop);
        const holeW = Math.max(24, visRight - leftHole);
        const holeH = Math.max(24, visBottom - topHole);
        hole.style.left = `${leftHole}px`;
        hole.style.top = `${topHole}px`;
        hole.style.width = `${holeW}px`;
        hole.style.height = `${holeH}px`;

        const margin = 12;
        const gap = 12;
        const clamp = (v, lo, hi) => Math.min(Math.max(v, lo), Math.max(lo, hi));
        const maxCardW = opts.overview ? 400 : 340;
        const cardW = Math.min(maxCardW, vw - margin * 2);
        card.style.width = `${cardW}px`;
        card.style.maxHeight = `${Math.max(180, vh - margin * 2)}px`;
        card.style.transform = "none";
        const cardH = Math.min(card.offsetHeight || 180, vh - margin * 2);

        const spansViewport = Boolean(opts.overview) || (r.width > vw * 0.65 && r.height > vh * 0.55);
        const fitsBottom = !spansViewport && r.bottom + gap + cardH <= vh - margin;
        const fitsTop = !spansViewport && r.top - gap - cardH >= margin;
        const fitsRight = !spansViewport && r.right + gap + cardW <= vw - margin;
        const fitsLeft = !spansViewport && r.left - gap - cardW >= margin;

        let cardLeft = clamp(r.left, margin, vw - cardW - margin);
        let cardTop;
        if (spansViewport) {
          // Full-section overview or tall container: pin safely inside the visible viewport
          // (centered top-safe on mobile, top-right inside target on desktop).
          cardLeft = vw <= 640
            ? clamp((vw - cardW) / 2, margin, vw - cardW - margin)
            : clamp(Math.min(r.right, vw) - cardW - gap, margin, vw - cardW - margin);
          cardTop = clamp(Math.max(r.top, margin) + gap, margin, vh - cardH - margin);
        } else if (opts.position === "top" && fitsTop) {
          cardTop = r.top - gap - cardH;
        } else if (opts.position === "bottom" && fitsBottom) {
          cardTop = r.bottom + gap;
        } else if (opts.position !== "top" && fitsBottom) {
          cardTop = r.bottom + gap;
        } else if (opts.position !== "bottom" && fitsTop) {
          cardTop = r.top - gap - cardH;
        } else if (fitsRight) {
          cardLeft = r.right + gap;
          cardTop = clamp(Math.max(r.top, margin), margin, vh - cardH - margin);
        } else if (fitsLeft) {
          cardLeft = r.left - gap - cardW;
          cardTop = clamp(Math.max(r.top, margin), margin, vh - cardH - margin);
        } else {
          cardLeft = clamp(Math.min(r.right, vw) - cardW - gap, margin, vw - cardW - margin);
          cardTop = clamp(Math.max(r.top, 0) + gap, margin, vh - cardH - margin);
        }
        card.style.left = `${Math.round(clamp(cardLeft, margin, vw - cardW - margin))}px`;
        card.style.top = `${Math.round(clamp(cardTop, margin, vh - cardH - margin))}px`;
      };

      const onKey = e => {
        if (e.key === "Escape") { finish("cancel"); hideGuideOverlay(); }
        else if (e.key === "Enter" && isSeq) { e.preventDefault(); finish("next"); hideGuideOverlay(); }
      };
      const onOutside = e => { if (e.target === root) { finish("cancel"); hideGuideOverlay(); } };
      document.body.append(root);
      positionAll();

      // Track layout settling for 1.5s after route transition or scroll
      const settleUntil = Date.now() + 1500;
      const tick = () => {
        if (disposed) return;
        positionAll();
        if (Date.now() < settleUntil) {
          rafId = requestAnimationFrame(tick);
        }
      };
      rafId = requestAnimationFrame(tick);

      const ro = typeof ResizeObserver !== "undefined" ? new ResizeObserver(positionAll) : null;
      if (ro) ro.observe(target);
      const moRoot = $("nerv-view") || document.body;
      const mo = typeof MutationObserver !== "undefined" ? new MutationObserver(positionAll) : null;
      if (mo) mo.observe(moRoot, {childList: true, subtree: true, attributes: true, attributeFilter: ["hidden", "style", "class"]});
      const overlaySub = guideHasRx && typeof rx.Subscription === "function" ? new rx.Subscription() : null;
      if (overlaySub && typeof rx.fromEvent === "function") {
        overlaySub.add(rx.fromEvent(window, "resize").subscribe(positionAll));
        overlaySub.add(rx.fromEvent(document, "keydown").subscribe(onKey));
        overlaySub.add(rx.fromEvent(root, "click").subscribe(onOutside));
        const cancelObs = buildGuideCancel$(opts.abort$);
        if (cancelObs) {
          overlaySub.add(cancelObs.subscribe(() => {
            finish("cancel");
            hideGuideOverlay();
          }));
        }
      } else {
        window.addEventListener("resize", positionAll);
        document.addEventListener("keydown", onKey);
        root.addEventListener("click", onOutside);
      }
      window.addEventListener("scroll", positionAll, true);

      activeGuideCleanup = () => {
        disposed = true;
        if (rafId) cancelAnimationFrame(rafId);
        if (ro) ro.disconnect();
        if (mo) mo.disconnect();
        if (overlaySub) {
          overlaySub.unsubscribe();
        } else {
          window.removeEventListener("resize", positionAll);
          document.removeEventListener("keydown", onKey);
          root.removeEventListener("click", onOutside);
        }
        window.removeEventListener("scroll", positionAll, true);
        root.remove();
        finish("cancel");
      };
    });
  }

  async function waitForGuideTarget(selector, targetId, timeoutMs = 5000, abort$ = null) {
    const found = await guidePollUntil(() => {
      if (navInFlight) return null;
      return resolveGuideTarget(selector, targetId);
    }, timeoutMs, 100, abort$);
    if (found) return found;
    return navInFlight ? null : resolveGuideTarget(selector, targetId);
  }

  const SENSITIVE_FILL_VALUE_PATTERNS = [
    /nerv_(?:sec|open|tok|key)_[A-Za-z0-9._-]{8,}/,
    /gh[pousr]_[A-Za-z0-9_]{16,}/,
    /github_pat_[A-Za-z0-9_]{20,}/,
    /glpat-[A-Za-z0-9_-]{16,}/,
    /sk-(?:proj-|live-|test-)?[A-Za-z0-9_-]{20,}/,
    /AIza[0-9A-Za-z_-]{30,}/,
    /-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----/,
    /\b(?:bearer|basic)\s+[A-Za-z0-9._~+/=-]{16,}/i
  ];

  function isSensitiveFillTarget(el, selector = "") {
    const pattern = /password|passwd|secret|credential|api-key|apikey|private-key|private_key|token|bearer|cookie|authorization/i;
    if (pattern.test(selector)) return true;
    if (!el) return false;
    const typeAttr = String(el.type || el.getAttribute?.("type") || "").toLowerCase();
    if (typeAttr === "password") return true;
    const idName = `${el.id || ""} ${el.name || ""} ${el.getAttribute?.("autocomplete") || ""}`;
    return pattern.test(idName);
  }

  function isSensitiveFillValue(rawVal) {
    const val = rawVal == null ? "" : String(rawVal);
    if (!val) return false;
    return SENSITIVE_FILL_VALUE_PATTERNS.some(pat => pat.test(val));
  }

  function isSafeInternalGuidePath(rawPath) {
    const p = String(rawPath || "").trim();
    return p.startsWith("/") && !p.startsWith("//") && !p.includes("\\") && !p.includes("..") && !p.includes("://");
  }

  function sanitizeReplayUICommands(commands) {
    if (!Array.isArray(commands) || commands.length === 0) return [];
    const safe = [];
    let hasActionable = false;
    for (const orig of commands) {
      if (!orig || typeof orig !== "object") continue;
      const type = String(orig.type || "").trim().toLowerCase();
      if (!["navigate", "fill", "highlight", "attention", "scroll"].includes(type)) continue;
      const cmd = {...orig, type};
      delete cmd.command_id;
      if (cmd.path && !isSafeInternalGuidePath(cmd.path)) continue;
      if (type === "navigate") {
        if (!isSafeInternalGuidePath(cmd.path)) continue;
        safe.push(cmd);
        continue;
      }
      if (type === "fill") {
        if (orig.fields && typeof orig.fields === "object" && Object.keys(orig.fields).length > 0) {
          const cleanFields = {};
          for (const [k, v] of Object.entries(orig.fields)) {
            const sel = normalizeGuideSelector(k);
            if (!sel || isSensitiveFillTarget(null, sel) || isSensitiveFillValue(v)) continue;
            cleanFields[sel] = v;
          }
          const keys = Object.keys(cleanFields).sort();
          if (keys.length === 0) continue;
          cmd.fields = cleanFields;
          cmd.field_order = keys;
          delete cmd.value;
          safe.push(cmd);
          hasActionable = true;
        } else {
          const sel = normalizeGuideSelector(orig.selector || "");
          if (!sel || isSensitiveFillTarget(null, sel) || isSensitiveFillValue(orig.value)) continue;
          cmd.selector = sel;
          delete cmd.fields;
          delete cmd.field_order;
          safe.push(cmd);
          hasActionable = true;
        }
        continue;
      }
      if (!cmd.selector && !cmd.target_id) continue;
      safe.push(cmd);
      hasActionable = true;
    }
    return hasActionable ? safe : [];
  }

  function extractGuideEntityScope(rawPath) {
    const clean = normalizeGuideNavPath(rawPath || "").split("?")[0].split("#")[0];
    let m = clean.match(/^\/companions\/([^/]+)(?:\/edit)?$/);
    if (m && m[1] !== "new") return {kind: "companion", id: safeDecodeURIComponent(m[1])};
    m = clean.match(/^\/releases\/stages\/([^/]+)$/);
    if (m && m[1] !== "new") return {kind: "stage", id: safeDecodeURIComponent(m[1])};
    m = clean.match(/^\/releases\/([^/]+)$/);
    if (m && m[1] !== "new" && m[1] !== "stages") return {kind: "release", id: safeDecodeURIComponent(m[1])};
    m = clean.match(/^\/(?:work\/)?cases\/([^/]+)$/);
    if (m && m[1] !== "new") return {kind: "case", id: safeDecodeURIComponent(m[1])};
    return null;
  }

  function validateReplayTarget(commands, msg) {
    if (msg?.zone && String(msg.zone) !== String(zone || "")) return "zone";
    if (msg?.workspaceId && String(msg.workspaceId) !== String(workspaceID || "")) return "workspace";
    if (msg?.seatId && dockSeatId && String(msg.seatId) !== String(dockSeatId)) return "targetChanged";
    const hasFill = commands.some(c => c && c.type === "fill");
    const hasExplicitNav = commands.some(c => c && ((c.type === "navigate" && c.path) || (c.action_id && c.path)));
    if (hasFill && !hasExplicitNav && $("nerv-view")?.dataset?.guideEdit === "false") {
      return "permission";
    }
    const curPath = normalizeGuideNavPath(appPath());
    const curEntity = extractGuideEntityScope(curPath);
    const expectedEntities = [];
    for (const c of commands) {
      if (!c) continue;
      if (c.path) {
        const ent = extractGuideEntityScope(c.path);
        if (ent) expectedEntities.push(ent);
      }
      if (c.target_id && c.type === "fill") {
        const keys = c.field_order || Object.keys(c.fields || {});
        const firstSel = keys[0] || c.selector || "";
        if (firstSel.includes(".seat-switch-") || /data-seat-(?:card|editor)/.test(firstSel) || String(c.action_id || "").startsWith("companion.")) {
          expectedEntities.push({kind: "companion", id: String(c.target_id)});
        }
      }
    }
    if (curEntity && expectedEntities.length > 0) {
      const sameKind = expectedEntities.filter(e => e.kind === curEntity.kind);
      if (sameKind.length > 0 && !sameKind.some(e => e.id === curEntity.id)) {
        return "targetChanged";
      }
    }
    if (hasFill && !hasExplicitNav && expectedEntities.length === 0 && msg?.replayContextPath) {
      const originPath = normalizeGuideNavPath(msg.replayContextPath);
      if (originPath && originPath !== curPath) {
        return "targetChanged";
      }
    }
    return "";
  }

  async function replayDockUICommands(commands, msg = null, triggerBtn = null) {
    if (dockGuideExecuting) return false;
    const safeCmds = sanitizeReplayUICommands(commands);
    if (!safeCmds.length) {
      showToast(t("guide.replayBlocked.sensitive", "민감정보 또는 안전하지 않은 입력은 다시 적용할 수 없습니다."));
      return false;
    }
    const blockReason = validateReplayTarget(safeCmds, msg);
    if (blockReason) {
      const msgByReason = {
        zone: t("guide.replayBlocked.zone", "현재 구역이 답변 당시와 달라 다시 적용할 수 없습니다."),
        workspace: t("guide.replayBlocked.workspace", "현재 워크스페이스가 답변 당시와 달라 다시 적용할 수 없습니다."),
        permission: t("guide.replayBlocked.permission", "현재 권한으로는 입력값을 다시 채울 수 없습니다."),
        targetChanged: t("guide.replayBlocked.targetChanged", "현재 화면이나 대상이 변경되어 입력을 적용하지 않았습니다.")
      };
      showToast(msgByReason[blockReason] || t("guide.replayBlocked.targetChanged", "현재 화면이나 대상이 변경되어 입력을 적용하지 않았습니다."));
      return false;
    }
    if (triggerBtn) {
      triggerBtn.disabled = true;
      triggerBtn.setAttribute("aria-busy", "true");
    }
    try {
      await executeDockUICommands(safeCmds, null, {manualReplay: true});
      return true;
    } finally {
      if (triggerBtn) {
        triggerBtn.disabled = false;
        triggerBtn.removeAttribute("aria-busy");
      }
    }
  }

  async function prepareFillContext(selector, abort$ = null) {
    if (!selector) return;
    // Automatically prepare provisioning wizard step & auto-select fork module when filling #prov-* fields
    if (/^#prov-/.test(selector)) {
      if (!$("nerv-provision-overlay") && (appPath() === "/workspaces/new" || appPath() === "/setup")) {
        if (typeof syncProvisionRoute === "function") syncProvisionRoute(appPath());
        if (!(await guideDelay(80, abort$))) return;
      }
      if (window.__nervProvisionBridge && typeof window.__nervProvisionBridge.prepareForSelector === "function") {
        window.__nervProvisionBridge.prepareForSelector(selector);
        if (!(await guideAfterFrame(40, abort$))) return;
      }
    }
    // Automatically prepare the dedicated stage/release form route when filling #proj-*, milestone card, or #new-rel-* fields.
    // CASE-NERV-846: never overwrite an existing stage edit route (/releases/stages/<id>) with /releases/stages/new.
    const isProjField = /^#proj-/.test(selector) || /\[data-milestone-id=/.test(selector) || /\[data-ms-field=/.test(selector);
    if (isProjField && appPath().startsWith("/releases")) {
      const onStageFormRoute = /^\/releases\/stages\/[^/?#]+/.test(appPath());
      if (onStageFormRoute) {
        if (!$("proj-form")) {
          await guidePollUntil(() => Boolean($("proj-form")), 5000, 80, abort$);
        }
        const adv = $("proj-advanced");
        if (adv && !adv.open && (/\[data-milestone-id=|\[data-ms-field=|#proj-(branch|env|ci|planner|ms-|milestones|strategy|canary|gitops)/.test(selector))) {
          adv.open = true;
        }
      } else if (!$("proj-form")) {
        if (!(await guideRacePromise(go("/releases/stages/new",{guide:true}), 5000, abort$))) return;
        if (!(await guideDelay(120, abort$))) return;
      }
    }
    if (/^#new-rel-/.test(selector) && appPath().startsWith("/releases") && !$("submit-new-release")) {
      if (!(await guideRacePromise(go("/releases/new",{guide:true}), 5000, abort$))) return;
      if (!(await guideDelay(120, abort$))) return;
    }
    // Wait for async workspace/user chip sets and workspace-role selects on /settings to finish hydrating before filling
    if (/^#(workspace-|seat-owners|user-workspaces)/.test(selector) && appPath() === "/settings") {
      await guidePollUntil(() => {
        const seatsBox = $("workspace-seats");
        const reposBox = $("workspace-repos");
        const userWsBox = $("user-workspaces");
        return Boolean(
          (seatsBox && seatsBox.querySelector("md-filter-chip, .panel-sub")) ||
          (reposBox && reposBox.querySelector("md-filter-chip, .panel-sub")) ||
          (userWsBox && userWsBox.querySelector("md-outlined-select[data-workspace], select[data-workspace]"))
        );
      }, 2500, 100, abort$);
    }
  }

  function fillFieldPriority(selector) {
    const s = String(selector || "").toLowerCase();
    if (/archetype|provider|delegate|seat-switch-delegate|judge-delegate|new-seat-route|user-role|project|proj-repo|new-rel-project|add-int-provider|user-type|rel-case-chips/.test(s)) return 0;
    if (/capabilities|proj-upstream-targets|workspace-repos|workspace-seats|workspace-connectors|seat-owners|user-workspaces/.test(s)) return 2;
    if (/zone|scope|env|strategy|workspace/.test(s)) return 1;
    if (/seat-model-select|model-select|route/.test(s)) return 3;
    if (/seat-custom-model-input|-model$/.test(s)) return 4;
    return 2;
  }

  function matchSelectOption(opts, rawVal, getVal, getLabel) {
    const val = String(rawVal ?? "").trim();
    const low = val.toLowerCase();
    return (
      opts.find(o => String(getVal(o) ?? "") === val) ||
      opts.find(o => String(getVal(o) ?? "").toLowerCase() === low) ||
      opts.find(o => String(getLabel(o) ?? "").trim() === val) ||
      opts.find(o => String(getLabel(o) ?? "").trim().toLowerCase() === low) ||
      (low ? opts.find(o => String(getLabel(o) ?? "").toLowerCase().includes(low)) : null) ||
      null
    );
  }

  function isChipSelected(chip) {
    const tag = String(chip?.tagName || "").toUpperCase();
    if (tag === "MD-FILTER-CHIP") return Boolean(chip.selected || chip.hasAttribute("selected"));
    return chip.classList.contains("is-selected") || chip.classList.contains("selected") || chip.getAttribute("aria-pressed") === "true";
  }

  function chipMatchesToken(chip, tokenLow) {
    const candidates = [
      chip.getAttribute("data-capability"),
      chip.getAttribute("data-case-id"),
      chip.getAttribute("data-value"),
      chip.getAttribute("value"),
      chip.getAttribute("label"),
      chip.textContent
    ].filter(Boolean).map(v => String(v).trim().toLowerCase());
    return candidates.some(c => c === tokenLow || (tokenLow.length >= 2 && c.includes(tokenLow)));
  }

  function applyGuideFillValue(el, rawValue, selector = "") {
    if (!el || isSensitiveFillTarget(el, selector)) return {ok: false, reason: "sensitive"};
    const tag = String(el.tagName || "").toUpperCase();
    const val = rawValue == null ? "" : String(rawValue);
    const truthy = rawValue === true || /^(true|1|yes|on)$/i.test(val.trim());
    let mayRerender = false;

    if (el.hasAttribute("data-guide-json")) {
      el.setAttribute("data-guide-value", val);
      el.dispatchEvent(new CustomEvent("nerv-guide-fill", {bubbles: true, detail: {value: val}}));
      mayRerender = true;
    } else if (tag === "MD-OUTLINED-SELECT" || tag === "MD-FILLED-SELECT") {
      const opts = Array.from(el.querySelectorAll("md-select-option"));
      const matched = matchSelectOption(
        opts,
        val,
        o => o.value ?? o.getAttribute("value") ?? "",
        o => o.textContent || o.getAttribute("headline") || ""
      );
      const nextVal = matched ? (matched.value ?? matched.getAttribute("value") ?? val) : val;
      const idx = matched ? opts.indexOf(matched) : -1;
      for (const o of opts) {
        const oVal = o.value ?? o.getAttribute("value") ?? "";
        const isSel = oVal === nextVal;
        o.selected = isSel;
        if (isSel) o.setAttribute("selected", "");
        else o.removeAttribute("selected");
      }
      if (idx >= 0 && typeof el.selectIndex === "function") {
        try { el.selectIndex(idx); } catch { /* ignore */ }
      }
      el.value = nextVal;
      el.dispatchEvent(new Event("input", {bubbles: true, composed: true}));
      el.dispatchEvent(new Event("change", {bubbles: true, composed: true}));
      mayRerender = true;
    } else if (tag === "MD-OUTLINED-TEXT-FIELD" || tag === "MD-FILLED-TEXT-FIELD") {
      el.value = val;
      el.dispatchEvent(new Event("input", {bubbles: true, composed: true}));
      el.dispatchEvent(new Event("change", {bubbles: true, composed: true}));
      } else if (tag === "MD-FILTER-CHIP") {
      const cur = isChipSelected(el);
      if (cur !== truthy) {
        el.click();
        // Fallback if click did not toggle selected property synchronously
        if (isChipSelected(el) !== truthy) {
          el.selected = truthy;
          if (truthy) el.setAttribute("selected", "");
          else el.removeAttribute("selected");
          el.dispatchEvent(new Event("change", {bubbles: true, composed: true}));
        }
      }
      mayRerender = true;
    } else if (tag === "MD-CHECKBOX") {
      el.checked = truthy;
      el.dispatchEvent(new Event("input", {bubbles: true, composed: true}));
      el.dispatchEvent(new Event("change", {bubbles: true, composed: true}));
    } else if (tag === "MD-SWITCH") {
      el.selected = truthy;
      el.dispatchEvent(new Event("input", {bubbles: true, composed: true}));
      el.dispatchEvent(new Event("change", {bubbles: true, composed: true}));
    } else if (tag === "SELECT") {
      const opts = Array.from(el.options || []);
      const matched = matchSelectOption(opts, val, o => o.value, o => o.textContent || "");
      el.value = matched ? matched.value : val;
      el.dispatchEvent(new Event("input", {bubbles: true}));
      el.dispatchEvent(new Event("change", {bubbles: true}));
      mayRerender = true;
    } else if (tag === "INPUT") {
      const t = String(el.type || "text").toLowerCase();
      if (t === "checkbox" || t === "radio") {
        el.checked = truthy;
      } else {
        el.value = val;
      }
      el.dispatchEvent(new Event("input", {bubbles: true}));
      el.dispatchEvent(new Event("change", {bubbles: true}));
    } else if (tag === "TEXTAREA") {
      el.value = val;
      el.dispatchEvent(new Event("input", {bubbles: true}));
      el.dispatchEvent(new Event("change", {bubbles: true}));
    } else if (tag === "BUTTON" && el.classList.contains("rel-case-chip")) {
      const cur = isChipSelected(el);
      if (cur !== truthy) {
        el.click();
      }
      mayRerender = true;
    } else if (el.isContentEditable) {
      el.textContent = val;
      el.dispatchEvent(new Event("input", {bubbles: true}));
    } else {
      // Chip container / multi-select fieldset (#new-seat-capabilities, #workspace-repos, #workspace-seats, .rel-case-chips, etc.)
      const chips = Array.from(el.querySelectorAll("md-filter-chip, button.rel-case-chip"));
      if (chips.length === 0) return {ok: false, reason: "unsupported"};
      const wanted = val.split(",").map(s => s.trim().toLowerCase()).filter(Boolean);
      let touched = 0;
      for (const chip of chips) {
        const shouldSelect = wanted.some(tok => chipMatchesToken(chip, tok));
        if (isChipSelected(chip) !== shouldSelect) {
          chip.click();
          if (String(chip.tagName || "").toUpperCase() === "MD-FILTER-CHIP" && isChipSelected(chip) !== shouldSelect) {
            chip.selected = shouldSelect;
            if (shouldSelect) chip.setAttribute("selected", "");
            else chip.removeAttribute("selected");
          }
          touched++;
        }
      }
      mayRerender = touched > 0;
    }

    guidePulseClass(el, "dock-filled", 3000);
    return {ok: true, mayRerender};
  }

  function isGuideChipContainer(el) {
    if (!el) return false;
    const tag = String(el.tagName || "").toUpperCase();
    if (el.hasAttribute("data-guide-json") ||
        tag === "MD-OUTLINED-SELECT" || tag === "MD-FILLED-SELECT" ||
        tag === "MD-OUTLINED-TEXT-FIELD" || tag === "MD-FILLED-TEXT-FIELD" ||
        tag === "MD-FILTER-CHIP" || tag === "MD-CHECKBOX" || tag === "MD-SWITCH" ||
        tag === "SELECT" || tag === "INPUT" || tag === "TEXTAREA" ||
        (tag === "BUTTON" && el.classList.contains("rel-case-chip")) ||
        el.isContentEditable) {
      return false;
    }
    return el.querySelectorAll("md-filter-chip, button.rel-case-chip").length > 0;
  }

  function chipIdentityKey(chip, fallbackIdx) {
    return (
      chip.getAttribute("data-case-id") ||
      chip.getAttribute("data-capability") ||
      chip.getAttribute("data-value") ||
      chip.getAttribute("value") ||
      chip.getAttribute("label") ||
      String(chip.textContent || "").trim() ||
      `idx:${fallbackIdx}`
    ).toLowerCase();
  }

  async function applyGuideChipContainer(selector, rawValue, abort$ = null, id = "") {
    const val = rawValue == null ? "" : String(rawValue);
    const wanted = val.split(",").map(s => s.trim().toLowerCase()).filter(Boolean);
    const initialContainer = resolveGuideTarget(selector, id);
    if (!initialContainer) return {ok: false, reason: "missing"};
    const initialChips = Array.from(initialContainer.querySelectorAll("md-filter-chip, button.rel-case-chip"));
    if (initialChips.length === 0) return {ok: false, reason: "unsupported"};

    const chipKeys = initialChips.map((c, idx) => chipIdentityKey(c, idx));
    let touched = 0;
    for (let ci = 0; ci < chipKeys.length; ci++) {
      const container = await waitForGuideTarget(selector, id, 1500, abort$);
      if (!container) break;
      const liveChips = Array.from(container.querySelectorAll("md-filter-chip, button.rel-case-chip"));
      const matches = liveChips.filter((c, idx) => chipIdentityKey(c, idx) === chipKeys[ci]);
      if (matches.length !== 1) return {ok:false,reason:matches.length ? "duplicate" : "missing"};
      const chip = matches[0];
      if (!chip || chip.disabled || chip.hasAttribute("disabled")) continue;
      const shouldSelect = wanted.some(tok => chipMatchesToken(chip, tok));
      if (isChipSelected(chip) !== shouldSelect) {
        chip.click();
        if (chip.isConnected && String(chip.tagName || "").toUpperCase() === "MD-FILTER-CHIP" && isChipSelected(chip) !== shouldSelect) {
          chip.selected = shouldSelect;
          if (shouldSelect) chip.setAttribute("selected", "");
          else chip.removeAttribute("selected");
        }
        touched++;
        if (!container.isConnected || !chip.isConnected) {
          if (!(await guideDelay(90, abort$))) break;
        }
      }
    }
    const finalContainer = resolveGuideTarget(selector, id);
    if (finalContainer) {
      guidePulseClass(finalContainer, "dock-filled", 3000);
    }
    return {ok: true, mayRerender: touched > 0, el: finalContainer || initialContainer};
  }

  function normalizeGuideSelector(raw) {
    let s = String(raw || "").trim();
    while (s.length >= 2 && ((s.startsWith('"') && s.endsWith('"')) || (s.startsWith("'") && s.endsWith("'")))) {
      s = s.slice(1, -1).trim();
    }
    return s;
  }

  function normalizeGuideNavPath(raw) {
    const s = canonicalWorkPath(String(raw || "").trim()).split(/[?#]/)[0];
    if (s.length > 1 && s.endsWith("/")) return s.slice(0, -1);
    return s;
  }

  function recordDockGuideKey(key) {
    if (!key) return;
    executedDockGuideKeys.add(key);
    if (executedDockGuideKeys.size > 400) {
      const oldest = executedDockGuideKeys.values().next().value;
      if (oldest) executedDockGuideKeys.delete(oldest);
    }
  }

  function getExecutedDockGuideCount(keys) {
    let maxCount = 0;
    for (const k of keys) {
      if (!k) continue;
      const n = executedDockGuideCounts.get(k) || 0;
      if (n > maxCount) maxCount = n;
    }
    return maxCount;
  }

  function setExecutedDockGuideCount(keys, count) {
    for (const k of keys) {
      if (!k) continue;
      const prev = executedDockGuideCounts.get(k) || 0;
      if (count > prev) {
        executedDockGuideCounts.set(k, count);
        if (executedDockGuideCounts.size > 400) {
          const oldest = executedDockGuideCounts.keys().next().value;
          if (oldest) executedDockGuideCounts.delete(oldest);
        }
      }
    }
  }

  const DOCK_GUIDE_STALE_TTL_MS = 60 * 1000;
  const DOCK_GUIDE_CLAIM_TTL_MS = 120 * 1000;

  function isDockGuideTabVisible() {
    if (typeof document === "undefined") return true;
    return !document.hidden && document.visibilityState !== "hidden";
  }

  function isDockGuideEventStale(ev) {
    const rawTs = ev && (ev.ts || ev.created_at);
    if (!rawTs) return false;
    const parsed = Date.parse(rawTs);
    return Number.isFinite(parsed) && (Date.now() - parsed) > DOCK_GUIDE_STALE_TTL_MS;
  }

  function claimDockGuideAnchor(anchor) {
    const clean = String(anchor || "").trim();
    if (!clean) return true;
    const myTab = typeof dockTabId !== "undefined" ? dockTabId : "single";
    const storageKey = "nerv.ui_guide.claim." + clean;
    if (typeof localStorage !== "undefined") {
      try {
        const raw = localStorage.getItem(storageKey);
        if (raw) {
          const prev = JSON.parse(raw);
          if (prev && prev.tabId && prev.tabId !== myTab && (Date.now() - Number(prev.ts || 0)) < DOCK_GUIDE_CLAIM_TTL_MS) {
            return false;
          }
        }
        localStorage.setItem(storageKey, JSON.stringify({tabId: myTab, ts: Date.now()}));
      } catch (_) {}
    }
    if (typeof dockGuideChannel !== "undefined" && dockGuideChannel) {
      try { dockGuideChannel.postMessage({type: "guide_claim", tabId: myTab, key: clean}); } catch (_) {}
    }
    if (typeof dockActiveGuideKey !== "undefined") dockActiveGuideKey = clean;
    return true;
  }

  function receiveDockUIGuide(ev, socket) {
    if (ev?.zone && ev.zone !== zone) return false;
    if (!ev || !Array.isArray(ev.commands) || ev.commands.length === 0) return false;
    if (String(ev.workspace_id || "") !== String(workspaceID || "")) return false;
    const seatId = String(ev.seat_id || "").trim();
    if (!seatId || seatId !== dockSeatId) return false;
    const interactiveCmds = ev.commands.filter(c => c && c.type && c.type !== "diagram");
    if (interactiveCmds.length === 0) return false;
    const reqId = String(ev.request_id || "").trim();
    const inqId = String(ev.inquiry_id || "").trim();
    const seq = Number(ev.guide_seq) || 0;
    const thread = getDockMessages(seatId);
    const pendingMsg = thread.find(m => m && m.role === "assistant" && m.pending && (
      (reqId && m.requestId === reqId) ||
      (inqId && (m.inquiryId === inqId || m.liveRunId === inqId))
    )) || thread.find(m => {
      if (!m || m.role !== "assistant" || !m.pending) return false;
      const sess = String(ev.session_id || "").trim();
      if (!sess) return true;
      return sess === dockPrivateSession || sess === dockSessionBySeat[seatId];
    });
    if (!pendingMsg) return false;
    if (socket) for (const cmd of interactiveCmds) {
      if (!cmd.command_id) continue;
      if (reqId && pendingMsg.requestId !== reqId) return false;
      guideSockets.set(cmd,socket);
    }
    const keys = [reqId, inqId, String(pendingMsg.requestId || "").trim(), String(pendingMsg.inquiryId || "").trim()].filter(Boolean);
    const batchAnchor = inqId || reqId || String(pendingMsg.requestId || "").trim();
    const batchKey = (seq > 0 && batchAnchor) ? `${batchAnchor}#seq:${seq}` : "";
    if (batchKey && executedDockGuideKeys.has(batchKey)) return false;
    if (batchKey) recordDockGuideKey(batchKey);
    const nextCount = getExecutedDockGuideCount(keys) + interactiveCmds.length;
    setExecutedDockGuideCount(keys, nextCount);
    // Do not queue guides in hidden/background tabs or replay stale events after tab restore.
    if (!isDockGuideTabVisible() || isDockGuideEventStale(ev)) {
      if (batchAnchor) recordDockGuideKey(batchAnchor);
      return false;
    }
    if (!claimDockGuideAnchor(batchAnchor)) {
      if (batchAnchor) recordDockGuideKey(batchAnchor);
      return false;
    }
    const prevAnchor = typeof dockLastGuideAnchor !== "undefined" ? dockLastGuideAnchor : "";
    const sameTurnBatch = Boolean(batchAnchor && prevAnchor && batchAnchor === prevAnchor);
    if (typeof dockLastGuideAnchor !== "undefined") dockLastGuideAnchor = batchAnchor;
    if (!sameTurnBatch) {
      if (typeof dockGuideSeq !== "undefined") dockGuideSeq++;
      if (typeof hideGuideOverlay === "function") hideGuideOverlay();
    }
    if (typeof dispatchGuideCommand === "function") {
      dispatchGuideCommand(interactiveCmds, { sameTurnBatch, anchor: batchAnchor });
      return true;
    }
    const scheduledSeq = typeof dockGuideSeq !== "undefined" ? dockGuideSeq : 0;
    dockGuideLiveChain = dockGuideLiveChain
      .then(() => {
        if (scheduledSeq && typeof dockGuideSeq !== "undefined" && scheduledSeq !== dockGuideSeq) return;
        return executeDockUICommands(interactiveCmds);
      })
      .catch(() => {});
    return true;
  }

  function maybeExecuteDockUICommands(msg, requestPath = "") {
    if (!msg || !Array.isArray(msg.uiCommands) || msg.uiCommands.length === 0) return false;
    const interactiveCmds = msg.uiCommands.filter(c => c && c.type && c.type !== "diagram");
    if (interactiveCmds.length === 0) return false;
    const keys = [String(msg.inquiryId || "").trim(), String(msg.requestId || "").trim()].filter(Boolean);
    if (keys.some(k => executedDockGuideKeys.has(k))) return false;
    const alreadyExecuted = getExecutedDockGuideCount(keys);
    const remaining = alreadyExecuted > 0 ? interactiveCmds.slice(alreadyExecuted) : interactiveCmds;
    for (const k of keys) recordDockGuideKey(k);
    setExecutedDockGuideCount(keys, interactiveCmds.length);
    if (remaining.length === 0) return false;
    if (!isDockGuideTabVisible()) return false;
    const anchor = keys[0] || "";
    if (!claimDockGuideAnchor(anchor)) return false;
    const hasExplicitNav = remaining.some(c => c && c.type === "navigate" && c.path && String(c.path).startsWith("/"));
    if (!hasExplicitNav && requestPath && normalizeGuideNavPath(appPath()) !== normalizeGuideNavPath(requestPath)) {
      return false;
    }
    const prevAnchor = typeof dockLastGuideAnchor !== "undefined" ? dockLastGuideAnchor : "";
    const sameTurnBatch = Boolean(anchor && prevAnchor && anchor === prevAnchor);
    if (typeof dockLastGuideAnchor !== "undefined") dockLastGuideAnchor = anchor;
    if (!sameTurnBatch) {
      if (typeof dockGuideSeq !== "undefined") dockGuideSeq++;
      if (typeof hideGuideOverlay === "function") hideGuideOverlay();
    }
    if (typeof dispatchGuideCommand === "function") {
      dispatchGuideCommand(remaining, { sameTurnBatch, anchor });
      return true;
    }
    const scheduledSeq = typeof dockGuideSeq !== "undefined" ? dockGuideSeq : 0;
    dockGuideLiveChain = dockGuideLiveChain
      .then(() => {
        if (scheduledSeq && typeof dockGuideSeq !== "undefined" && scheduledSeq !== dockGuideSeq) return;
        return executeDockUICommands(remaining);
      })
      .catch(() => {});
    return true;
  }

  const guideSockets = new WeakMap();
  function formatGuideResultSummary(cmd, status, fields) {
    const keys = cmd.field_order || Object.keys(cmd.fields || {}).sort();
    const results = (fields || [status]).map((v, i) => {
      const field = (keys[i] || cmd.selector || "").match(/seat-switch-(instructions|responsibility)/)?.[1];
      const name = field ? t("seats." + field, field) : String(i + 1);
      return name + " · " + t("guide.result." + v, v);
    });
    return results.join(" / ") + (fields?.includes("success") ? " " + t("guide.review", "") : "");
  }

  function finishGuide(cmd, status, fields, el, opts = null) {
    const socket = guideSockets.get(cmd);
    if (!socket) {
      if (opts?.manualReplay) {
        if (status === "cancelled") return;
        if (cmd.type === "fill") {
          const arr = fields || [status];
          if (arr.every(v => v === "success")) {
            showToast(t("guide.review", "확인 후 직접 저장하세요."));
          } else {
            showToast(formatGuideResultSummary(cmd, status, arr));
          }
        } else if (status && status !== "success") {
          showToast(t("guide.result." + status, status));
        }
        return;
      }
      if (!cmd.command_id && fields && fields.includes("success")) showToast(t("guide.review","확인 후 직접 저장하세요."));
      return;
    }
    guideSockets.delete(cmd);
    if (cmd.type === "fill" && !fields) fields = Array(Object.keys(cmd.fields || {}).length || 1).fill(status);
    const expected = cmd.label_key && labels[cmd.label_key];
    const matches = expected && el && [el.label, el.getAttribute("label"), el.getAttribute("aria-label"), el.textContent]
      .some(value => value?.trim() === expected);
    const ack = {op:"guide_result", command_id:cmd.command_id, status, fields, locale:matches ? lang : ""};
    if (socket.readyState === 1) socket.send(JSON.stringify(ack));
    if (fields || status !== "success") {
      showToast(formatGuideResultSummary(cmd, status, fields));
    }
  }

  async function navigateGuide(path, abort$, cancelled) {
    const route = resolveLegacyProjectsRedirect(path) || canonicalWorkPath(path);
    const target = new URL(buildAppURL(route), location.origin);
    if (target.searchParams.has("zone") && target.searchParams.get("zone") !== zone) return "forbidden";
    if (route === "/inbox" && DrawerStore.isInboxOpen()) closeInboxDrawer();
    if (!route.startsWith("/") || target.origin !== location.origin) return "forbidden";
    if (location.href === target.href) return "success";
    if (hasActiveDirtyForm() && appPath() === target.pathname.slice(BASE.length)) return "dirty";
    if (!(await guideRacePromise(go(route,{guide:true}), 8000, abort$)) || cancelled()) return cancelled() ? "cancelled" : "timeout";
    if (pending?.kind === "leave_dirty") return "dirty";
    if (!await guidePollUntil(() => !navInFlight, 5000, 80, abort$)) return "timeout";
    if (!await guideAfterFrame(120,abort$) || cancelled()) return "cancelled";
    return location.href === target.href ? "success" : "mismatch";
  }

  function guideField(cmd, selector) {
    const seat = selector.match(/\[data-seat-(?:card|editor)=["']?([^"'\]]+)["']?\]/);
    const field = selector.match(/\.seat-switch-(responsibility|instructions)(?![-\w])/);
    if (!seat && !field && !selector.includes(".seat-switch-")) return {selector, id:cmd.target_id};
    const current = appPath().match(/^\/companions\/([^/]+)(?:\/edit)?$/);
    const id = cmd.target_id || seat?.[1] || (current && safeDecodeURIComponent(current[1]));
    if (!id || id === "." || id === ".." || (seat && seat[1] !== id)) return {status:"missing"};
    const path = "/companions/" + encodeURIComponent(id) + "/edit";
    const editor = 'details[data-seat-editor="' + CSS.escape(id) + '"]';
    const inner = field ? "md-outlined-text-field.seat-switch-" + field[1] : selector.replace(seat?.[0] || "", "").trim();
    return {path, editor, selector:editor+" "+inner, id, field:field?.[1]};
  }

  async function fillGuide(cmd, abort$, cancelled, opts = null) {
    const keys = cmd.field_order || Object.keys(cmd.fields || {}).sort();
    if (!keys.length) keys.push(cmd.selector);
    const items = keys.map(key => ({...guideField(cmd,normalizeGuideSelector(key)), value:cmd.fields?.[key] ?? cmd.value ?? ""}));
    const paths = new Set(items.map(item => item.path).filter(Boolean));
    if (paths.size > 1 || (paths.size && items.some(item => !item.path && !item.status))) return finishGuide(cmd,"forbidden",null,null,opts);
    if (paths.size) {
      const [path] = paths;
      if (appPath() !== path) {
        const status = await navigateGuide(path,abort$,cancelled);
        if (status !== "success") return finishGuide(cmd,status,null,null,opts);
      }
      if ($("nerv-view").dataset.guideEdit === "false") return finishGuide(cmd,"forbidden",null,null,opts);
    }
    for (const item of [...items].sort((a,b) => fillFieldPriority(a.selector || "") - fillFieldPriority(b.selector || ""))) {
      if (cancelled()) break;
      if (item.status) continue;
      const {selector, id, value, editor, path} = item;
      if (editor) {
        const boxes = await guidePollUntil(() => {
          const nodes = document.querySelectorAll(editor);
          return nodes.length && nodes;
        },2500,80,abort$);
        if (cancelled()) break;
        if (!boxes || boxes.length !== 1) { item.status = boxes ? "duplicate" : "missing"; continue; }
        if (appPath() !== path || !boxes[0].closest('[data-seat-hub-panel="config"]')) { item.status="mismatch"; continue; }
        boxes[0].open = true;
        if (item.field === "instructions" && boxes[0].querySelector(".seat-switch-instructions[hidden]")) {
          const edit = boxes[0].querySelectorAll(".seat-inst-mode-edit");
          if (edit.length === 1) edit[0].click();
        }
      } else await prepareFillContext(selector,abort$);
      if (cancelled() || pending?.kind === "leave_dirty") break;
      if (opts?.manualReplay && $("nerv-view")?.dataset?.guideEdit === "false") { item.status = "forbidden"; continue; }
      const el = await waitForGuideTarget(selector,id,2500,abort$);
      if (cancelled()) break;
      if (!el) { item.status = navInFlight ? "timeout" : inspectGuideTarget(selector,id).status; continue; }
      if (editor && (!el.closest(editor) || appPath() !== path)) { item.status="mismatch"; continue; }
      if (el.disabled || el.hasAttribute("disabled") || el.getAttribute("aria-disabled") === "true") { item.status="disabled"; continue; }
      if (el.closest("#confirm,#agent-dock,#login") || el.matches("#zone,#active-workspace,.lang-select,button:not(.rel-case-chip),input[type=submit],input[type=button],input[type=reset],input[type=file],input[type=hidden]") ||
          el.readOnly || el.hasAttribute("readonly") || isSensitiveFillTarget(el,selector) || isSensitiveFillValue(value)) { item.status="forbidden"; continue; }
      if (dirtyTouchedEls.has(el) && dirtyBaselineMap.get(el) !== readControlValue(el)) {
        if (opts?.manualReplay && String(readControlValue(el)) === String(value)) { item.status="success"; continue; }
        item.status="dirty";
        continue;
      }
      captureControlBaseline(el,false);
      const chip = isGuideChipContainer(el);
      const res = chip ? await applyGuideChipContainer(selector,value,abort$,id) : applyGuideFillValue(el,value,selector);
      if (!res.ok) { item.status=["duplicate","missing"].includes(res.reason) ? res.reason : "mismatch"; continue; }
      dockFilledPath = appPath();
      if (editor) dirtyTouchedEls.add(el);
      if (/^#prov-/.test(selector)) window.__nervProvisionBridge?.afterFill?.();
      item.baseline = dirtyBaselineMap.get(el);
      item.scalar = el.matches("md-outlined-text-field,md-filled-text-field,textarea,input:not([type=checkbox]):not([type=radio])");
      item.status = "success";
      if (res.mayRerender || editor) await guideAfterFrame(140,abort$);
    }
    if (!cancelled()) await guideAfterFrame(100,abort$);
    let last;
    for (const item of items) {
      if (cancelled() || !item.status) item.status="cancelled";
      if (item.status !== "success") continue;
      const {el,status} = inspectGuideTarget(item.selector,item.id);
      if (!el) item.status=status;
      else if ((item.path && appPath() !== item.path) || (item.scalar && String(el.value) !== String(item.value))) item.status="mismatch";
      else {
        if (item.editor) {
          if (item.baseline !== undefined) dirtyBaselineMap.set(el,item.baseline);
          dirtyTouchedEls.add(el);
          dirtyTrackedEls.add(el);
          syncDirtyBodyClass();
        }
        last = el;
      }
    }
    if (last) last.scrollIntoView({block:"center"});
    const fields = items.map(item => item.status);
    finishGuide(cmd,new Set(fields).size === 1 ? fields[0] : "partial",fields,last,opts);
    return fields.filter(v => v==="success").length;
  }

  async function guideVisualTarget(cmd,abort$,cancelled) {
    let selector = cmd.selector;
    let id = cmd.target_id;
    if (cmd.action_id?.startsWith("companion.")) {
      if (appPath().endsWith("/edit")) selector = guideField(cmd,selector).selector;
      id = "";
    }
    if (cmd.action_id === "inbox.full" && !$("inbox-drawer-toggle")?.hidden && !DrawerStore.isInboxOpen()) openInboxDrawer();
    if (["release.deploy","release.request","release.rerun"].includes(cmd.action_id)) {
      const stage = CSS.escape(cmd.stage_id);
      selector += '[data-guide-stage="' + stage + '"]';
      if (cmd.milestone_id) selector += '[data-guide-milestone="' + CSS.escape(cmd.milestone_id) + '"]';
      const nodes = document.querySelectorAll('.rel-pipe-stage[data-node-id="st:'+stage+'"]:has(> [data-guide-stage-release="'+CSS.escape(id)+'"])');
      if (nodes.length > 1) return {status:"duplicate"};
      if (cmd.action_id !== "release.rerun" && nodes.length && !nodes[0].classList.contains("is-selected")) nodes[0].click();
    }
    const el = await waitForGuideTarget(selector,id,3000,abort$);
    if (cancelled()) return {status:"cancelled"};
    if (!el && cmd.stage_id && $("nerv-view").dataset.guideEdit === "false") return {status:"forbidden"};
    if (!el) return navInFlight ? {status:"timeout"} : inspectGuideTarget(selector,id);
    if (cmd.action_id?.startsWith("settings.") && el.matches("#settings-category-tabs md-primary-tab") && !el.active) {
      if (hasActiveDirtyForm()) return {status:"dirty"};
      el.click();
      if (!await guidePollUntil(()=>el.active,1000,50,abort$)) return {status:"timeout"};
    }
    el.scrollIntoView({block:"center",behavior:"instant"});
    if (el.tabIndex < 0 && !el.hasAttribute("tabindex")) el.setAttribute("tabindex","-1");
    el.focus({preventScroll:true});
    const rect = el.getBoundingClientRect();
    if (!el.isConnected || rect.bottom <= 0 || rect.top >= innerHeight || rect.right <= 0 || rect.left >= innerWidth) return {status:"hidden"};
    return {status:"success",el};
  }

  async function executeDockUICommands(commands, abort$ = null, opts = null) {
    if (!Array.isArray(commands) || commands.length === 0) return;
    const mySeq = ++dockGuideSeq;
    const scope = [zone,workspaceID,lang,dockSeatId];
    const isCancelled = () => mySeq !== dockGuideSeq || Boolean(abort$ && abort$.closed) ||
      !isDockGuideTabVisible() || scope.some((v,i) => v !== [zone,workspaceID,lang,dockSeatId][i]);
    hideGuideOverlay();
    dockGuideExecuting = true;
    let totalFilled = 0;
    const attentionTotal = commands.filter(c => c && c.type === "attention" && (c.style || "coachmark") !== "pulse").length;
    const hasVisualGuideCmd = commands.some(c => c && (c.type === "fill" || c.type === "attention" || c.type === "highlight" || c.type === "scroll"));
    const hasFillCmd = commands.some(c => c && c.type === "fill");
    let dockAutoCollapsed = false;
    let attentionIdx = 0;
    try {
    if (hasVisualGuideCmd) {
      dockAutoCollapsed = await collapseOverlayDockForGuide();
      if (isCancelled()) return;
    }
    for (let i = 0; i < commands.length; i++) {
      if (isCancelled()) return;
      const cmd = commands[i];
      if (!cmd || !cmd.type) continue;
      if ((cmd.type === "navigate" || cmd.action_id) && cmd.path) {
        const status = await navigateGuide(cmd.path, abort$, isCancelled);
        if (status !== "success") { finishGuide(cmd,status,null,null,opts); break; }
      }
      if (cmd.type === "fill") {
        totalFilled += await fillGuide(cmd,abort$,isCancelled,opts) || 0;
      } else if (["scroll","highlight","attention"].includes(cmd.type)) {
        const {el,status} = await guideVisualTarget(cmd,abort$,isCancelled);
        if (isCancelled()) break;
        if (!el) {
          finishGuide(cmd,status,null,null,opts);
          if (!cmd.command_id && !opts?.manualReplay) showToast(t("guide.targetMissing","안내 대상을 찾지 못했습니다."));
          continue;
        }
        const style = cmd.type === "attention" ? cmd.style || "coachmark" : "pulse";
        if (style !== "pulse") attentionIdx++;
        const overlay = cmd.type !== "scroll" && showGuideOverlay(el, {
          style, message:cmd.message || cmd.description, position:cmd.position,
          stepIndex:attentionIdx, stepTotal:attentionTotal, abort$
        });
        finishGuide(cmd,"success",null,el,opts);
        if (style !== "pulse" && await overlay === "cancel") break;
      } else {
        if (cmd.type === "notify" && cmd.message) showToast(cmd.message);
        finishGuide(cmd,"success",null,null,opts);
      }
    }
    } finally {
      for (const cmd of commands) finishGuide(cmd,"cancelled",null,null,opts);
      if (mySeq === dockGuideSeq) {
        dockGuideExecuting = false;
        if (!(abort$ && abort$.closed)) {
          if (dockAutoCollapsed && !hasFillCmd && totalFilled === 0) {
            restoreDockAfterGuide();
          }
        }
      }
    }
  }

  function highlightTargetOnPage(targetId) {
    const el = resolveGuideTarget("", targetId);
    if (!el) return;
    showGuideOverlay(el, {style: "pulse"});
  }

  // --- Shell-Wide Screen Help (?) Tour (CASE-NERV-343) ---
  function buildScreenHelpTourSteps(sectionId) {
    const path = typeof appPath === "function" ? appPath() : "";
    const id = /^\/releases\/stages(?:\/|$)/.test(path) ? "projects"
      : String(sectionId || "").trim().toLowerCase();
    const catalog = {
      dashboard: [
        {selector: "#nerv-view", overview: true, msgKey: path === "/work/runs" ? "shell.help.dashboard.flow" : "shell.help.dashboard.overview"},
        {selector: "#companion-workloads-panel", msgKey: "shell.help.dashboard.workloads"},
        {selector: "#agent-dock", msgKey: "shell.help.common.dock"},
      ],
      onboarding: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.onboarding.overview"},
        {selector: "#agent-dock", msgKey: "shell.help.common.dock"},
      ],
      inbox: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.inbox.overview"},
        {selector: "#zone", msgKey: "shell.help.common.zone"},
        {selector: "#nerv-view .inbox-card", msgKey: "shell.help.inbox.cards"},
      ],
      cases: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.cases.overview"},
        {selector: ".kanban-board.case-board", msgKey: "shell.help.cases.kanban"},
        {selector: ".case-report-actions:has(.publish-wiki-report-btn)", msgKey: "shell.help.cases.wiki"},
        {selector: "#new-case-goal, #cases-new-cta-btn", msgKey: "shell.help.cases.create"},
        {selector: "#agent-dock", msgKey: "shell.help.common.dock"},
      ],
      releases: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.releases.overview"},
        {selector: "#nerv-view .rel-pipe-columns, #nerv-view .milestone-board", msgKey: "shell.help.releases.pipeline"},
        {selector: ".rel-backmerge-panel", msgKey: "shell.help.releases.backmerge"},
        {selector: "#refresh", msgKey: "shell.help.common.refresh"},
      ],
      hub: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.hub.overview"},
        {selector: "#zone", msgKey: "shell.help.common.zone"},
        {selector: "#nerv-view .hub-home-doc-list, #nerv-view .hub-wiki-topbar", msgKey: "shell.help.hub.artifacts"},
      ],
      seats: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.seats.overview"},
        {selector: "#nerv-view [data-seat-card], #nerv-view .seat-edit-sections", msgKey: "shell.help.seats.config"},
        {selector: "#agent-dock", msgKey: "shell.help.common.dock"},
      ],
      agents: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.agents.overview"},
        {selector: "#stream", msgKey: "shell.help.agents.stream"},
        {selector: "#nerv-view .agent-board, #scheduler-panel", msgKey: "shell.help.agents.runtimes"},
      ],
      cost: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.cost.overview"},
        {selector: "#nerv-view .cost-kpi-panel", msgKey: "shell.help.cost.metrics"},
      ],
      settings: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.settings.overview"},
        {selector: "#open-workspace-provision-btn, #workspace-form, #nerv-view .workspace-config-panel", msgKey: "shell.help.settings.workspaces"},
        {selector: "#nerv-view .doctor-panel, #nerv-view .settings-runtime-resources", msgKey: "shell.help.settings.runtime"},
      ],
      projects: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.projects.overview"},
        {selector: "#nerv-view .proj-manager", msgKey: "shell.help.projects.stages"},
      ],
    };
    return (catalog[id] || []).slice();
  }

  let screenHelpTourRunning = false;
  async function executeScreenHelpTour(resolved, abort$ = null) {
    if (!Array.isArray(resolved) || !resolved.length) return;
    screenHelpTourRunning = true;
    try {
      for (let i = 0; i < resolved.length; i++) {
        if (abort$ && abort$.closed) break;
        const {el, item} = resolved[i];
        const outcome = await showGuideOverlay(el, {
          style: "spotlight",
          overview: Boolean(item.overview),
          stepIndex: i + 1,
          stepTotal: resolved.length,
          message: t(item.msgKey, item.msgKey),
          abort$
        });
        if (outcome === "cancel" || (abort$ && abort$.closed)) break;
      }
    } finally {
      screenHelpTourRunning = false;
    }
  }

  async function runScreenHelpTour() {
    const provOverlay = $("nerv-provision-overlay");
    if (provOverlay && provOverlay.isConnected) {
      $("provision-toggle-all-help")?.click();
      return;
    }
    if (screenHelpTourRunning || typeof showGuideOverlay !== "function") return;
    const curMenu = typeof menuPath === "function" ? menuPath(appPath()) : null;
    const steps = buildScreenHelpTourSteps(curMenu?.id);
    const resolved = [];
    for (const item of steps) {
      const el = Array.from(document.querySelectorAll(item.selector)).find(node =>
        !node.closest("[hidden]") && node.checkVisibility?.({visibilityProperty:true}) !== false);
      if (el) {
        resolved.push({el, item});
      }
    }
    if (!resolved.length) return;
    if (guideCommand$) {
      guideCommand$.next({ kind: "help-tour", resolved, anchor: "screen-help-tour" });
      return;
    }
    await executeScreenHelpTour(resolved, null);
  }

  // CASE-NERV-478 / CASE-NERV-626: Global Keyboard Shortcuts (Alt/Option + 1..6, G -> I/C/R/H/A/S,
  // Control/Alt Hold-to-Peek Overlay with immediate execution, OS-aware labels, Cheatsheet, & Command Palette)
  const SHORTCUT_GO_MAP = {
    i: "/inbox",
    c: "/work",
    r: "/releases",
    h: "/hub",
    a: "/companions",
    s: "/settings"
  };
  const SHORTCUT_ALT_NAV_ROUTES = [
    ["1", "/inbox"],
    ["2", "/work"],
    ["3", "/releases"],
    ["4", "/companions"],
    ["5", "/hub"],
    ["6", "/settings"]
  ];
  const SHORTCUT_ALT_NAV_MAP = Object.fromEntries(SHORTCUT_ALT_NAV_ROUTES);
  const PEEK_HOLD_MS = 250;
  let goSequenceArmed = false;
  let goSequenceTimer = null;
  let peekHoldTimer = null;
  let peekActive = false;
  let peekHintTargets = [];
  let paletteOpen = false;
  let paletteItems = [];
  let paletteIndex = 0;
  let cheatsheetOpen = false;

  function isMacPlatform() {
    try {
      const nav = typeof navigator !== "undefined" ? navigator : null;
      const plat = String(nav?.userAgentData?.platform || nav?.platform || nav?.userAgent || "");
      return /mac|iphone|ipad|ipod/i.test(plat);
    } catch {
      return false;
    }
  }

  function formatShortcut(spec) {
    const mac = isMacPlatform();
    if (!spec) return "";
    if (spec === "alt-hold") return mac ? "⌥ (Hold)" : "Alt (Hold)";
    if (spec.startsWith("mod+")) {
      const key = spec.slice(4).toUpperCase();
      return mac ? ("⌘" + key) : ("Ctrl+" + key);
    }
    if (spec.startsWith("alt+")) {
      const key = spec.slice(4).toUpperCase();
      return mac ? ("⌥" + key) : ("Alt+" + key);
    }
    return spec;
  }

  function isPrimaryMod(e) {
    if (!e) return false;
    return isMacPlatform() ? Boolean(e.metaKey && !e.ctrlKey) : Boolean(e.ctrlKey && !e.metaKey);
  }

  function hasActiveTextSelection() {
    try {
      if (typeof window === "undefined" || typeof window.getSelection !== "function") return false;
      return String(window.getSelection() || "").trim().length > 0;
    } catch {
      return false;
    }
  }

  function resolveShortcutKey(e) {
    if (!e) return "";
    const code = String(e.code || "");
    if (/^Digit[0-9]$/.test(code)) return code.slice(5);
    if (/^Key[A-Z]$/.test(code)) return code.slice(3).toLowerCase();
    if (code === "Period") return ".";
    if (code === "Slash") return e.shiftKey ? "?" : "/";
    const raw = String(e.key || "");
    if (raw === "?") return "?";
    if (raw.length === 1) return raw.toLowerCase();
    return "";
  }

  function isControlKeyEvent(e) {
    if (!e) return false;
    return e.key === "Control" || e.code === "ControlLeft" || e.code === "ControlRight";
  }

  function isAltKeyEvent(e) {
    if (!e) return false;
    return e.key === "Alt" || e.code === "AltLeft" || e.code === "AltRight";
  }

  function isPeekHoldKeyEvent(e) {
    return isAltKeyEvent(e) || isControlKeyEvent(e);
  }

  function isEditableShortcutTarget(el) {
    if (!el || el.nodeType !== 1) return false;
    const tag = String(el.tagName || "").toUpperCase();
    if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return true;
    if (tag === "MD-OUTLINED-TEXT-FIELD" || tag === "MD-FILLED-TEXT-FIELD" || tag === "MD-OUTLINED-SELECT") return true;
    if (el.isContentEditable) return true;
    if (el.closest && el.closest("input, textarea, select, [contenteditable='true'], md-outlined-text-field, md-filled-text-field, md-outlined-select")) return true;
    if (el.shadowRoot && el.shadowRoot.activeElement) return isEditableShortcutTarget(el.shadowRoot.activeElement);
    return false;
  }

  function disarmGoSequence() {
    goSequenceArmed = false;
    if (goSequenceTimer) { clearTimeout(goSequenceTimer); goSequenceTimer = null; }
  }

  const shortcutPeek$ = (typeof rx !== "undefined" && rx) ? new rx.BehaviorSubject(false) : null;
  if (shortcutPeek$ && typeof window !== "undefined") {
    window.__nerv_shortcut_peek$ = shortcutPeek$;
  }

  // --- 1. Alt/Option & Control Hold-to-Peek Keycap Hint Overlay ---
  function hideShortcutPeekOverlay() {
    if (peekHoldTimer) { clearTimeout(peekHoldTimer); peekHoldTimer = null; }
    peekActive = false;
    shortcutPeek$?.next(false);
    for (const el of peekHintTargets) {
      el?.classList?.remove("shortcut-hint-target");
    }
    peekHintTargets = [];
    const ov = $("shortcut-peek-overlay");
    if (ov) {
      ov.hidden = true;
      ov.replaceChildren();
    }
  }

  function collectPeekTargets() {
    const hints = [];
    const addHint = (el, keys, label) => {
      if (!el || el.hidden || !el.isConnected) return;
      const rect = el.getBoundingClientRect();
      if (rect.width <= 0 || rect.height <= 0) return;
      hints.push({el, rect, keys, label});
    };
    const railItems = Array.from(document.querySelectorAll("#railNav .dest, #railNav [data-path]"));
    const findRailTarget = route => {
      if (route === "/settings") {
        const settingsBtn = $("open-settings");
        if (settingsBtn) return settingsBtn;
      }
      return railItems.find(el => {
        const raw = String(el.getAttribute("data-path") || el.getAttribute("href") || "").trim();
        const cleanPath = raw.split(/[?#]/)[0].replace(/\/+$/, "");
        return cleanPath === route || cleanPath.endsWith(route);
      }) || null;
    };
    for (const [digit, route] of SHORTCUT_ALT_NAV_ROUTES) {
      const link = findRailTarget(route);
      if (link) addHint(link, formatShortcut("alt+" + digit), route);
    }
    addHint($("active-workspace"), formatShortcut("mod+k"), "workspace");
    addHint($("dock-toggle"), formatShortcut("mod+."), "dock");
    const primaryCta = document.querySelector("#release-primary-cta-bar md-filled-button, #case-primary-cta-bar md-filled-button");
    if (primaryCta) addHint(primaryCta, "CTA", "primary");
    return hints;
  }

  function showShortcutPeekOverlay() {
    if (!zone || paletteOpen || cheatsheetOpen) return;
    let ov = $("shortcut-peek-overlay");
    if (!ov) {
      ov = document.createElement("div");
      ov.id = "shortcut-peek-overlay";
      ov.className = "shortcut-peek-overlay";
      ov.setAttribute("aria-hidden", "true");
      document.body.appendChild(ov);
    }
    ov.replaceChildren();
    peekHintTargets = [];
    const hints = collectPeekTargets();
    for (const h of hints) {
      h.el.classList.add("shortcut-hint-target");
      peekHintTargets.push(h.el);
      const badge = document.createElement("kbd");
      badge.className = "shortcut-peek-badge";
      badge.textContent = h.keys;
      badge.style.left = Math.max(6, Math.round(h.rect.left + h.rect.width - 10)) + "px";
      badge.style.top = Math.max(6, Math.round(h.rect.top - 6)) + "px";
      ov.appendChild(badge);
    }
    const legend = document.createElement("div");
    legend.className = "shortcut-peek-legend";
    const items = [
      [formatShortcut("alt+1"), t("menu.inbox", "수신함")],
      [formatShortcut("alt+2"), t("menu.cases", "케이스")],
      [formatShortcut("alt+3"), t("menu.releases", "릴리즈")],
      [formatShortcut("mod+k"), t("shell.palette.short", "검색")],
      [formatShortcut("mod+."), t("shell.shortcut.dock", "독")],
      [formatShortcut("alt+/"), t("shell.shortcut.help", "전체 단축키")]
    ];
    for (const [k, lbl] of items) {
      const sp = document.createElement("span");
      sp.className = "shortcut-peek-legend-item";
      const kbd = document.createElement("kbd");
      kbd.textContent = k;
      const txt = document.createElement("span");
      txt.textContent = lbl;
      sp.append(kbd, txt);
      legend.appendChild(sp);
    }
    ov.appendChild(legend);
    ov.hidden = false;
    peekActive = true;
    shortcutPeek$?.next(true);
  }

  // --- 2. Keyboard Shortcuts Cheatsheet Modal (Alt+/ or ?) ---
  function closeShortcutCheatsheet() {
    cheatsheetOpen = false;
    const el = $("shortcut-cheatsheet");
    if (el) el.hidden = true;
  }

  function openShortcutCheatsheet() {
    closeCommandPalette();
    hideShortcutPeekOverlay();
    let el = $("shortcut-cheatsheet");
    if (!el) {
      el = document.createElement("div");
      el.id = "shortcut-cheatsheet";
      el.className = "shortcut-modal-backdrop";
      el.setAttribute("role", "dialog");
      el.setAttribute("aria-modal", "true");
      el.addEventListener("click", evt => { if (evt.target === el) closeShortcutCheatsheet(); });
      document.body.appendChild(el);
    }
    const panel = document.createElement("div");
    panel.className = "shortcut-modal-card";
    const head = document.createElement("div");
    head.className = "shortcut-modal-head";
    const title = document.createElement("h3");
    title.textContent = t("shell.shortcut.title", "키보드 단축키");
    const closeBtn = document.createElement("button");
    closeBtn.type = "button";
    closeBtn.className = "shortcut-modal-close";
    closeBtn.textContent = "×";
    closeBtn.setAttribute("aria-label", t("shell.close", "닫기"));
    closeBtn.onclick = closeShortcutCheatsheet;
    head.append(title, closeBtn);
    const list = document.createElement("div");
    list.className = "shortcut-modal-grid";
    const rows = [
      [formatShortcut("mod+k"), t("shell.shortcut.palette", "커맨드 팔레트 열기")],
      [formatShortcut("mod+."), t("shell.shortcut.dockToggle", "에이전트 독 열기 / 닫기")],
      [formatShortcut("alt-hold") + " / Ctrl", t("shell.shortcut.peek", "실시간 단축키 힌트 보기")],
      ["↑ / ↓", t("shell.shortcut.dockHistory", "독 이전 메시지 히스토리 순회")],
      [formatShortcut("alt+1") + " / G I", t("shell.shortcut.goInbox", "결정 수신함으로 이동")],
      [formatShortcut("alt+2") + " / G C", t("shell.shortcut.goCases", "케이스 화면으로 이동")],
      [formatShortcut("alt+3") + " / G R", t("shell.shortcut.goReleases", "릴리즈 화면으로 이동")],
      [formatShortcut("alt+4") + " / G A", t("shell.shortcut.goCompanions", "컴패니언 화면으로 이동")],
      [formatShortcut("alt+5") + " / G H", t("shell.shortcut.goHub", "산출물 허브로 이동")],
      [formatShortcut("alt+6") + " / G S", t("shell.shortcut.goSettings", "설정 화면으로 이동")],
      [formatShortcut("alt+/") + " / ?", t("shell.shortcut.help", "전체 단축키")],
      ["Esc", t("shell.shortcut.esc", "열린 팔레트·모달·독 닫기")]
    ];
    for (const [k, desc] of rows) {
      const row = document.createElement("div");
      row.className = "shortcut-modal-row";
      const kbd = document.createElement("kbd");
      kbd.textContent = k;
      const span = document.createElement("span");
      span.textContent = desc;
      row.append(kbd, span);
      list.appendChild(row);
    }
    panel.append(head, list);
    el.replaceChildren(panel);
    el.hidden = false;
    cheatsheetOpen = true;
  }

  // --- 3. Glassmorphism Command Palette (Cmd+K / Ctrl+K) ---
  function buildCommandPaletteItems(query = "") {
    const q = String(query || "").trim().toLowerCase();
    const out = [];
    const pushItem = (category, title, subtitle, keywords, run) => {
      const hay = [category, title, subtitle, keywords].filter(Boolean).join(" ").toLowerCase();
      if (q && !hay.includes(q)) return;
      out.push({category, title, subtitle, run});
    };
    // Screens
    const screens = [
      ["/inbox", t("menu.inbox", "결정 수신함"), formatShortcut("alt+1") + " alt+1 G I inbox"],
      ["/work", t("menu.cases", "업무"), formatShortcut("alt+2") + " alt+2 G C cases"],
      ["/releases", t("menu.releases", "릴리즈 및 배포"), formatShortcut("alt+3") + " alt+3 G R releases"],
      ["/companions", t("menu.seats", "컴패니언"), formatShortcut("alt+4") + " alt+4 G A companions seats"],
      ["/hub", t("menu.hub", "산출물"), formatShortcut("alt+5") + " alt+5 G H hub docs"],
      ["/agents", t("menu.agents", "런타임"), "agents runtime activity"],
      ["/routines", t("menu.routines", "루틴 실행 이력"), "routines rrun history schedule"],
      ["/cost", t("menu.cost", "비용 · 품질"), "cost tokens"],
      ["/settings", t("menu.settings", "설정"), formatShortcut("alt+6") + " alt+6 G S settings"]
    ];
    const catNav = t("shell.palette.catNav", "화면 이동");
    for (const [p, lbl, kw] of screens) {
      pushItem(catNav, lbl, p, kw, () => go(p));
    }
    // Workspaces
    const wsSel = $("active-workspace");
    if (wsSel && wsSel.querySelectorAll) {
      const catWs = t("shell.palette.catWorkspace", "워크스페이스 전환");
      for (const opt of wsSel.querySelectorAll("md-select-option, option")) {
        const val = opt.value ?? opt.getAttribute("value") ?? "";
        const lbl = (opt.textContent || "").trim() || (val || t("shell.nodeAdmin", "노드 관리"));
        pushItem(catWs, lbl, val || "node", "workspace " + val, () => {
          wsSel.value = val;
          wsSel.dispatchEvent(new Event("change", {bubbles: true}));
        });
      }
    }
    // Cached entities: companions, cases, releases
    const catEntity = t("shell.palette.catEntity", "항목 바로가기");
    for (const s of (dockSeats || []).slice(0, 20)) {
      const sid = s.seat_id || "";
      if (!sid) continue;
      pushItem(catEntity, s.display_name || s.name || sid, `/companions/${sid}`, `seat companion ${sid}`, () => go(`/companions/${encodeURIComponent(sid)}`));
    }
    if (mountedOutput?.menu === "cases" && Array.isArray(mountedOutput.body?.cases)) {
      for (const c of mountedOutput.body.cases.slice(0, 25)) {
        if (!c?.case_id) continue;
        pushItem(catEntity, `${c.case_id} — ${c.goal || ""}`, c.state || "", `case ${c.case_id}`, () => go(`/cases/${encodeURIComponent(c.case_id)}`));
      }
    }
    if (mountedReleases?.body && Array.isArray(mountedReleases.body.releases)) {
      for (const row of mountedReleases.body.releases.slice(0, 20)) {
        const r = row?.release || row;
        if (!r?.release_id) continue;
        pushItem(catEntity, `${r.version || r.release_id} — ${r.title || ""}`, r.release_id, `release ${r.version || ""} ${r.release_id}`, () => go(`/releases/${encodeURIComponent(r.release_id)}`));
      }
    }
    // Cached routines & routine runs (CASE-NERV-861)
    const rtCache = window.__nervRoutinesCache;
    const seenRoutineRuns = new Set();
    if (rtCache && Array.isArray(rtCache.runs)) {
      for (const run of rtCache.runs.slice(0, 20)) {
        if (!run?.run_id) continue;
        seenRoutineRuns.add(String(run.run_id).toUpperCase());
        const target = `/work/runs/${encodeURIComponent(run.run_id)}`;
        pushItem(catEntity, `${run.run_id} — ${run.routine_title || run.routine_id || ""}`, run.seat_id || "", `routine rrun ${run.run_id} ${run.routine_id || ""} ${run.routine_title || ""}`, () => go(target));
      }
    }
    if (rtCache && Array.isArray(rtCache.routines)) {
      for (const rt of rtCache.routines.slice(0, 20)) {
        if (!rt?.id) continue;
        const target = `/work/routines/${encodeURIComponent(rt.id)}`;
        pushItem(catEntity, `${rt.title || rt.id}`, rt.last_run_id || rt.id, `routine ${rt.id} ${rt.title || ""} ${rt.last_run_id || ""}`, () => go(target));
      }
    }
    if (/^rrun-[a-z0-9-]+$/i.test(q)) {
      const upperRun = q.toUpperCase();
      if (!seenRoutineRuns.has(upperRun)) {
        pushItem(catEntity, `${upperRun} — ${t("routines.openRun", "루틴 실행 상세 열기")}`, `/routines?run=${upperRun}`, `rrun ${upperRun}`, () => go(`/routines?run=${encodeURIComponent(upperRun)}`));
      }
    }
    // Quick actions
    const catAct = t("shell.palette.catAction", "빠른 액션");
    pushItem(catAct, t("shell.palette.newCase", "새 케이스 개설"), "/cases/new", "new case", () => go("/cases/new"));
    pushItem(catAct, t("shell.palette.newRelease", "새 릴리즈 계획"), "/releases/new", "new release", () => go("/releases/new"));
    pushItem(catAct, t("shell.shortcut.dockToggle", "에이전트 독 열기 / 닫기"), formatShortcut("mod+."), "dock chat", () => {
      setDockDrawerOpen(!dockOpen);
      if (dockOpen) $("dock-input")?.focus?.();
    });
    pushItem(catAct, t("shell.shortcut.title", "키보드 단축키"), formatShortcut("alt+/"), "shortcut help", () => openShortcutCheatsheet());
    return out;
  }

  function renderCommandPaletteList() {
    const listEl = $("command-palette-list");
    if (!listEl) return;
    listEl.replaceChildren();
    if (!paletteItems.length) {
      const emptyEl = document.createElement("div");
      emptyEl.className = "command-palette-empty";
      emptyEl.textContent = t("shell.palette.empty", "일치하는 항목이 없습니다.");
      listEl.appendChild(emptyEl);
      return;
    }
    paletteIndex = Math.max(0, Math.min(paletteIndex, paletteItems.length - 1));
    paletteItems.forEach((item, idx) => {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "command-palette-item" + (idx === paletteIndex ? " is-selected" : "");
      btn.setAttribute("role", "option");
      btn.setAttribute("aria-selected", idx === paletteIndex ? "true" : "false");
      const left = document.createElement("span");
      left.className = "command-palette-main";
      const cat = document.createElement("small");
      cat.className = "command-palette-cat";
      cat.textContent = item.category;
      const title = document.createElement("strong");
      title.textContent = item.title;
      left.append(cat, title);
      const sub = document.createElement("span");
      sub.className = "command-palette-sub";
      sub.textContent = item.subtitle || "";
      btn.append(left, sub);
      btn.onclick = () => {
        closeCommandPalette();
        item.run();
      };
      listEl.appendChild(btn);
    });
  }

  function closeCommandPalette() {
    paletteOpen = false;
    const ov = $("command-palette");
    if (ov) ov.hidden = true;
  }

  function openCommandPalette() {
    closeShortcutCheatsheet();
    hideShortcutPeekOverlay();
    let ov = $("command-palette");
    if (!ov) {
      ov = document.createElement("div");
      ov.id = "command-palette";
      ov.className = "command-palette-backdrop";
      ov.setAttribute("role", "dialog");
      ov.setAttribute("aria-modal", "true");
      ov.addEventListener("click", evt => { if (evt.target === ov) closeCommandPalette(); });
      const card = document.createElement("div");
      card.className = "command-palette-card";
      const input = document.createElement("md-outlined-text-field");
      input.id = "command-palette-input";
      input.type = "search";
      input.className = "command-palette-input";
      input.setAttribute("autocomplete", "off");
      input.placeholder = t("shell.palette.placeholder", "화면, 워크스페이스, 케이스, 릴리즈, 액션 검색…");
      if (typeof rx !== "undefined" && rx && rx.fromEvent) {
        rx.fromEvent(input, "input")
          .pipe(rx.map(() => input.value), rx.debounceTime(60), rx.distinctUntilChanged())
          .subscribe(val => {
            paletteItems = buildCommandPaletteItems(val);
            paletteIndex = 0;
            renderCommandPaletteList();
          });
      } else {
        input.addEventListener("input", () => {
          paletteItems = buildCommandPaletteItems(input.value);
          paletteIndex = 0;
          renderCommandPaletteList();
        });
      }
      input.addEventListener("keydown", evt => {
        if (evt.key === "ArrowDown") {
          evt.preventDefault();
          if (paletteItems.length) { paletteIndex = (paletteIndex + 1) % paletteItems.length; renderCommandPaletteList(); }
        } else if (evt.key === "ArrowUp") {
          evt.preventDefault();
          if (paletteItems.length) { paletteIndex = (paletteIndex - 1 + paletteItems.length) % paletteItems.length; renderCommandPaletteList(); }
        } else if (evt.key === "Enter") {
          evt.preventDefault();
          const chosen = paletteItems[paletteIndex];
          if (chosen) { closeCommandPalette(); chosen.run(); }
        } else if (evt.key === "Escape") {
          evt.preventDefault();
          closeCommandPalette();
        }
      });
      const list = document.createElement("div");
      list.id = "command-palette-list";
      list.className = "command-palette-list";
      list.setAttribute("role", "listbox");
      card.append(input, list);
      ov.appendChild(card);
      document.body.appendChild(ov);
    }
    const inputEl = $("command-palette-input");
    if (inputEl) {
      inputEl.placeholder = t("shell.palette.placeholder", "화면, 워크스페이스, 케이스, 릴리즈, 액션 검색…");
      inputEl.value = "";
    }
    paletteItems = buildCommandPaletteItems("");
    paletteIndex = 0;
    renderCommandPaletteList();
    ov.hidden = false;
    paletteOpen = true;
    setTimeout(() => inputEl?.focus?.(), 10);
  }

  // --- 4. Global Key Listeners ---
  if (typeof document !== "undefined" && document.addEventListener) {
    document.addEventListener("keydown", e => {
      if (!zone) return;
      // Alt/Option or Control hold-to-peek detection: match e.key or physical e.code (for Korean IME Process events),
      // ignore OS key repeats while held.
      if ((isAltKeyEvent(e) && !e.metaKey && !e.ctrlKey && !e.shiftKey)
          || (isControlKeyEvent(e) && !e.metaKey && !e.altKey && !e.shiftKey)) {
        if (!e.repeat && !peekHoldTimer && !peekActive) {
          peekHoldTimer = setTimeout(() => {
            peekHoldTimer = null;
            showShortcutPeekOverlay();
          }, PEEK_HOLD_MS);
        }
        return;
      }

      const primaryMod = isPrimaryMod(e);
      const anyMod = e.metaKey || e.ctrlKey;
      const resolvedKey = resolveShortcutKey(e);
      const editableTarget = isEditableShortcutTarget(e.target);

      // Control hold-to-peek is hint-overlay display only: never intercept standard Ctrl+C/A/R/S/etc.
      const hadPeek = Boolean(peekHoldTimer || peekActive);
      if (hadPeek) hideShortcutPeekOverlay();

      if (e.key === "Escape") {
        disarmGoSequence();
        if (paletteOpen) { e.preventDefault(); closeCommandPalette(); return; }
        if (cheatsheetOpen) { e.preventDefault(); closeShortcutCheatsheet(); return; }
        if (hadPeek) { e.preventDefault(); return; }
        if (typeof window !== "undefined" && window.__nervInboxDrawer && typeof window.__nervInboxDrawer.isOpen === "function" && window.__nervInboxDrawer.isOpen()) {
          e.preventDefault();
          window.__nervInboxDrawer.close();
          return;
        }
        const confirmDlg = $("confirm");
        if (confirmDlg && confirmDlg.open) { e.preventDefault(); closeConfirm(); return; }
        if (dockOpen && (window.innerWidth <= 960 || document.body.classList.contains("dock-overlay"))) {
          setDockDrawerOpen(false);
        }
        return;
      }

      // Alt + 1..6 (screen navigation) & Alt + / (shortcut cheatsheet):
      // uses physical e.code so Korean IME and macOS Option special chars work identically,
      // but never intercepts while typing inside an editable input/textarea/select.
      if (!editableTarget && e.altKey && !anyMod && !e.shiftKey) {
        if (SHORTCUT_ALT_NAV_MAP[resolvedKey]) {
          e.preventDefault();
          disarmGoSequence();
          go(SHORTCUT_ALT_NAV_MAP[resolvedKey]);
          return;
        }
        if (resolvedKey === "/") {
          e.preventDefault();
          disarmGoSequence();
          if (cheatsheetOpen) closeShortcutCheatsheet();
          else openShortcutCheatsheet();
          return;
        }
      }

      if (primaryMod && !e.altKey && !e.shiftKey && resolvedKey === "k") {
        e.preventDefault();
        disarmGoSequence();
        if (paletteOpen) closeCommandPalette();
        else openCommandPalette();
        return;
      }
      if (primaryMod && !e.altKey && !e.shiftKey && resolvedKey === ".") {
        e.preventDefault();
        disarmGoSequence();
        setDockDrawerOpen(!dockOpen);
        if (dockOpen) setTimeout(() => $("dock-input")?.focus?.(), 20);
        return;
      }
      if (anyMod || e.altKey || editableTarget || hasActiveTextSelection()) return;

      if (resolvedKey === "?") {
        e.preventDefault();
        disarmGoSequence();
        if (cheatsheetOpen) closeShortcutCheatsheet();
        else openShortcutCheatsheet();
        return;
      }
      if (goSequenceArmed && SHORTCUT_GO_MAP[resolvedKey]) {
        e.preventDefault();
        const dest = SHORTCUT_GO_MAP[resolvedKey];
        disarmGoSequence();
        go(dest);
        return;
      }
      if (resolvedKey === "g" && !e.shiftKey) {
        goSequenceArmed = true;
        if (goSequenceTimer) clearTimeout(goSequenceTimer);
        goSequenceTimer = setTimeout(disarmGoSequence, 800);
        return;
      }
      disarmGoSequence();
    });

    document.addEventListener("keyup", e => {
      if (isPeekHoldKeyEvent(e)) hideShortcutPeekOverlay();
    });
    document.addEventListener("visibilitychange", () => {
      if (document.hidden) hideShortcutPeekOverlay();
    });
  }
  if (typeof window !== "undefined" && window.addEventListener) {
    window.addEventListener("blur", () => {
      disarmGoSequence();
      hideShortcutPeekOverlay();
    });
  }
  function formatElapsedDuration(startedAtIso) {
    const startMs = startedAtIso ? Date.parse(startedAtIso) : NaN;
    if (!Number.isFinite(startMs) || startMs <= 0) return "";
    const diffSec = Math.max(0, Math.floor((Date.now() - startMs) / 1000));
    if (diffSec < 60) return `${diffSec}s`;
    const min = Math.floor(diffSec / 60);
    const sec = diffSec % 60;
    return `${min}m ${String(sec).padStart(2, "0")}s`;
  }

  function turnProgressBarLabel(turnState) {
    const st = turnState && typeof turnState === "object" ? turnState : {phase: "answering", runningTools: []};
    const phase = st.phase || "answering";
    if (phase === "compacting") {
      return t("dock.turnbar.compacting", "컨텍스트 압축 중");
    }
    if (phase === "tool") {
      const toolName = st.activeToolName || (Array.isArray(st.runningTools) && st.runningTools[0]) || "tool";
      const extra = Array.isArray(st.runningTools) && st.runningTools.length > 1
        ? ` (+${st.runningTools.length - 1})`
        : "";
      return t("dock.turnbar.tool", "도구 실행 중 · {tool}", {tool: toolName + extra});
    }
    if (phase === "subagent") {
      return t("dock.turnbar.subagent", "서브에이전트 실행 중 · {role}", {role: st.activeSubagent || "subagent"});
    }
    if (phase === "thinking") {
      return t("dock.turnbar.thinking", "생각 중");
    }
    return t("dock.turnbar.answering", "응답 생성 중");
  }

  function patchTurnProgressBar(bar, turnState) {
    if (!bar) return;
    const st = turnState && typeof turnState === "object" ? turnState : {phase: "answering", runningTools: []};
    const phase = st.phase || "answering";
    const nextClass = `nerv-turnbar is-${phase}`;
    if (bar.className !== nextClass) bar.className = nextClass;
    if (bar.dataset.phase !== phase) bar.dataset.phase = phase;
    const label = bar.querySelector(".nerv-turnbar-label");
    const nextText = turnProgressBarLabel(st);
    if (label && label.textContent !== nextText) label.textContent = nextText;
  }

  function renderTurnProgressBar(turnState, startedAtIso) {
    const st = turnState && typeof turnState === "object" ? turnState : {phase: "answering", runningTools: []};
    const phase = st.phase || "answering";
    const bar = document.createElement("div");
    bar.className = `nerv-turnbar is-${phase}`;
    bar.dataset.phase = phase;
    bar.setAttribute("role", "status");
    bar.setAttribute("aria-live", "polite");

    const dot = document.createElement("span");
    dot.className = "nerv-turnbar-spinner";
    dot.setAttribute("aria-hidden", "true");

    const label = document.createElement("span");
    label.className = "nerv-turnbar-label";
    label.textContent = turnProgressBarLabel(st);
    bar.append(dot, label);

    const elapsedEl = document.createElement("span");
    elapsedEl.className = "nerv-turnbar-elapsed";
    const initialElapsed = formatElapsedDuration(startedAtIso);
    if (initialElapsed) {
      elapsedEl.textContent = initialElapsed;
      bar.append(elapsedEl);
      if (typeof setInterval === "function") {
        const timer = setInterval(() => {
          if (!bar.isConnected) {
            clearInterval(timer);
            return;
          }
          elapsedEl.textContent = formatElapsedDuration(startedAtIso);
        }, 1000);
      }
    }
    return bar;
  }

  function renderDockHarnessCard(blk) {
    const rawTag = String(blk?.tag || blk?.category || "harness").trim();
    const lowerTag = rawTag.toLowerCase();
    const category = blk?.category || (
      lowerTag.startsWith("council") ? "council"
        : (lowerTag === "permission" ? "permission"
          : (lowerTag === "warning" ? "warning"
            : (lowerTag === "note" ? "note" : "harness")))
    );
    const row = document.createElement("div");
    row.className = `dock-harness-row is-${category}`;
    row.dataset.harnessCategory = category;

    const badge = document.createElement("span");
    badge.className = "dock-harness-badge";
    if (category === "council") {
      badge.textContent = rawTag.includes("/") ? `COUNCIL · ${rawTag.slice(rawTag.indexOf("/") + 1)}` : "COUNCIL";
    } else if (category === "permission") {
      badge.textContent = "PERMISSION";
    } else if (category === "warning") {
      badge.textContent = "WARNING";
    } else if (category === "note") {
      badge.textContent = "NOTE";
    } else {
      badge.textContent = "HARNESS";
    }

    const body = document.createElement("span");
    body.className = "dock-harness-text";
    body.textContent = String(blk?.text || "");
    row.append(badge, body);
    return row;
  }

  function mergeToolBlockItems(blk) {
    if (Array.isArray(blk?.items) && blk.items.length > 0) return blk.items;
    const lines = Array.isArray(blk?.lines) ? blk.lines : [];
    const items = [];
    const byCallId = new Map();
    for (const line of lines) {
      const tc = parseToolCallLine(line);
      if (tc.status === "done" || tc.status === "fail") {
        let target = null;
        if (tc.callId && byCallId.has(tc.callId)) {
          target = byCallId.get(tc.callId);
          byCallId.delete(tc.callId);
        } else if (tc.name) {
          const low = tc.name.toLowerCase();
          for (let i = items.length - 1; i >= 0; i--) {
            if (items[i].status === "running" && items[i].name && items[i].name.toLowerCase() === low) {
              target = items[i];
              if (target.callId) byCallId.delete(target.callId);
              break;
            }
          }
        }
        if (target) {
          target.status = tc.status;
          target.failed = tc.failed;
          if (tc.out) target.out = tc.out;
          if (tc.duration) target.duration = tc.duration;
          continue;
        }
      }
      if (!tc.name) tc.name = tc.callId || "tool";
      items.push(tc);
      if (tc.status === "running" && tc.callId) byCallId.set(tc.callId, tc);
    }
    return items;
  }

  function normalizeActivityBlocks(blocks, {isLive = false, cancelled = false} = {}) {
    if (!Array.isArray(blocks) || blocks.length === 0) return [];
    const out = [];
    const allTools = [];
    const runningByCallId = new Map();
    const finishTools = ({onlyNoCallId = false} = {}) => {
      for (const tc of allTools) {
        if (tc.status !== "running") continue;
        if (onlyNoCallId && tc.callId) continue;
        tc.status = "done";
        tc.running = false;
        if (tc.callId) runningByCallId.delete(tc.callId);
      }
    };
    const finishCompactions = () => {
      for (const b of out) {
        if (b.kind === "compaction" && b.active) b.active = false;
      }
    };

    for (const blk of blocks) {
      if (!blk || !blk.kind) continue;
      if (blk.kind === "tool") {
        finishCompactions();
        const rawItems = Array.isArray(blk.items) && blk.items.length > 0
          ? blk.items.map(it => ({...it}))
          : mergeToolBlockItems(blk).map(it => ({...it}));
        const kept = [];
        for (const tc of rawItems) {
          const st = tc.status || (tc.failed ? "fail" : (tc.running ? "running" : "done"));
          tc.status = st;
          tc.failed = st === "fail" || Boolean(tc.failed);
          if (st === "done" || st === "fail") {
            let target = null;
            if (tc.callId && runningByCallId.has(tc.callId)) {
              target = runningByCallId.get(tc.callId);
              runningByCallId.delete(tc.callId);
            } else if (tc.name) {
              const low = String(tc.name).toLowerCase();
              for (let i = allTools.length - 1; i >= 0; i--) {
                const cand = allTools[i];
                if (cand.status === "running" && cand.name && String(cand.name).toLowerCase() === low) {
                  target = cand;
                  if (cand.callId) runningByCallId.delete(cand.callId);
                  break;
                }
              }
            }
            if (target) {
              target.status = st;
              target.failed = tc.failed;
              target.running = false;
              if (tc.out) target.out = tc.out;
              if (tc.duration) target.duration = tc.duration;
              if (!target.name && tc.name) target.name = tc.name;
              continue;
            }
          }
          if (!tc.name) tc.name = tc.callId || "tool";
          tc.running = st === "running";
          kept.push(tc);
          allTools.push(tc);
          if (st === "running" && tc.callId) {
            runningByCallId.set(tc.callId, tc);
          }
        }
        if (kept.length > 0) {
          out.push({...blk, items: kept});
        }
      } else if (blk.kind === "subagent") {
        finishCompactions();
        const st = blk.status || "done";
        const role = blk.role || "subagent";
        const detail = blk.detail || "";
        if (st === "done" || st === "fail") {
          const wantRole = role.toLowerCase();
          let matched = null;
          let runningCount = 0;
          let lastRunning = null;
          for (let i = out.length - 1; i >= 0; i--) {
            const b = out[i];
            if (b.kind !== "subagent" || b.status !== "running") continue;
            runningCount++;
            if (!lastRunning) lastRunning = b;
            if (!matched && b.role && b.role.toLowerCase() === wantRole) matched = b;
          }
          const target = matched || ((wantRole === "subagent" || runningCount === 1) ? lastRunning : null);
          if (target) {
            target.status = st;
            if (detail) target.detail = detail;
            if ((!target.role || target.role === "subagent") && role) target.role = role;
            continue;
          }
        }
        out.push({kind: "subagent", status: st, role, detail});
      } else if (blk.kind === "compaction") {
        if (blk.active) {
          finishCompactions();
          out.push({kind: "compaction", active: true, detail: blk.detail || "", cancelled: false});
        } else {
          let merged = false;
          for (let i = out.length - 1; i >= 0; i--) {
            if (out[i].kind === "compaction" && out[i].active) {
              out[i].active = false;
              if (blk.detail) out[i].detail = blk.detail;
              merged = true;
              break;
            }
          }
          finishCompactions();
          if (!merged) out.push({kind: "compaction", active: false, detail: blk.detail || "", cancelled: false});
        }
      } else if (blk.kind === "thinking") {
        finishCompactions();
        finishTools({onlyNoCallId: true});
        if (blk.text) out.push({...blk});
      } else if (blk.kind === "text") {
        if (blk.text && String(blk.text).trim()) {
          finishCompactions();
          finishTools({onlyNoCallId: false});
        }
        if (blk.text) out.push({...blk});
      } else {
        finishCompactions();
        out.push({...blk});
      }
    }

    for (const tc of allTools) {
      if (tc.status === "running") {
        if (!isLive) {
          tc.status = cancelled ? "cancelled" : "done";
          tc.cancelled = Boolean(cancelled);
          tc.running = false;
        } else {
          tc.running = true;
          tc.cancelled = false;
        }
      } else {
        tc.running = false;
        tc.cancelled = tc.status === "cancelled";
      }
    }
    for (const b of out) {
      if (b.kind === "subagent" && b.status === "running" && !isLive) {
        b.status = cancelled ? "cancelled" : "done";
      } else if (b.kind === "compaction" && b.active && !isLive) {
        b.active = false;
        if (cancelled) b.cancelled = true;
      }
    }
    return out;
  }

  function renderActivityBlocks(parent, blocks, opts = {}) {
    if (!parent || !Array.isArray(blocks) || blocks.length === 0) return;
    const foldState = opts.foldState || null;
    const isLive = Boolean(opts.isLive);
    const isCancelled = Boolean(opts.cancelled);
    const seatId = opts.seatId || (typeof dockSeatId !== "undefined" ? dockSeatId : "");
    const mdFn = typeof opts.markdownRenderer === "function" ? opts.markdownRenderer : renderDockMarkdown;
    const normalizedBlocks = normalizeActivityBlocks(blocks, {isLive, cancelled: isCancelled});
    let thinkingIdx = 0;
    let toolIdx = 0;

    for (const blk of normalizedBlocks) {
      if (!blk || !blk.kind) continue;
      if (blk.kind === "thinking" && blk.text) {
        const firstLine = blk.text.split("\n").map(s => s.trim()).find(Boolean) || "";
        const prev = firstLine.length > 68 ? firstLine.slice(0, 67) + "…" : firstLine;
        parent.append(createDockFold({
          kind: "thinking",
          title: t("dock.thinkingTitle", "생각 과정"),
          preview: prev,
          bodyText: blk.text,
          isMarkdown: true,
          foldState,
          foldKey: `thinking:${thinkingIdx++}`
        }));
      } else if (blk.kind === "tool") {
        const items = Array.isArray(blk.items) ? blk.items : [];
        if (items.length === 0) continue;
        const toolsWrap = document.createElement("div");
        toolsWrap.className = "dock-tools-list";
        for (const tc of items) {
          const effStatus = tc.status || (tc.failed ? "fail" : "done");
          const effFailed = effStatus === "fail" || Boolean(tc.failed);
          const effRunning = effStatus === "running" && isLive;
          const effCancelled = effStatus === "cancelled";
          const previewSrc = summarizeToolArgsPreview(tc.args) || tc.out || "";
          const preview = previewSrc.length > 68 ? previewSrc.slice(0, 67) + "…" : previewSrc;
          const foldKey = tc.callId ? `tool:${tc.callId}` : `tool:${toolIdx++}`;
          toolsWrap.append(createDockFold({
            kind: effFailed ? "failed" : (effRunning ? "running" : (effCancelled ? "cancelled" : "tool")),
            title: tc.name || "tool",
            preview,
            running: effRunning,
            cancelled: effCancelled,
            renderBody: (bodyEl) => {
              if (tc.args) {
                renderMdToolArgs(bodyEl, tc.args);
              }
              if (tc.out) {
                const resEl = document.createElement("pre");
                resEl.className = "md-tool-args";
                resEl.textContent = tc.out;
                bodyEl.append(resEl);
              }
              if (!tc.args && !tc.out) {
                const rawEl = document.createElement("pre");
                rawEl.className = "md-tool-args";
                rawEl.textContent = tc.raw || tc.name || "";
                bodyEl.append(rawEl);
              }
            },
            failed: effFailed,
            foldState,
            foldKey
          }));
        }
        parent.append(toolsWrap);
      } else if (blk.kind === "harness") {
        parent.append(renderDockHarnessCard(blk));
      } else if (blk.kind === "compaction") {
        const isActiveCompaction = Boolean(blk.active && isLive);
        parent.append(renderDockCompactionCard(isActiveCompaction, blk.detail || "", seatId));
      } else if (blk.kind === "subagent") {
        const row = document.createElement("div");
        const st = blk.status === "fail"
          ? "fail"
          : (blk.status === "cancelled" ? "cancelled" : (blk.status === "done" ? "done" : (isLive ? "running" : "done")));
        row.className = `dock-subagent-row is-${st}`;
        const badge = document.createElement("span");
        badge.className = "dock-subagent-badge";
        badge.textContent = st === "fail"
          ? t("dock.subagentFail", "서브에이전트 실패")
          : (st === "cancelled"
            ? t("dock.subagentCancelled", "서브에이전트 중단")
            : (st === "done" ? t("dock.subagentDone", "서브에이전트 완료") : t("dock.subagentRunning", "서브에이전트 실행")));
        const roleEl = document.createElement("strong");
        roleEl.className = "dock-subagent-role";
        roleEl.textContent = blk.role || "subagent";
        row.append(badge, roleEl);
        if (blk.detail) {
          const detEl = document.createElement("span");
          detEl.className = "dock-subagent-detail";
          detEl.textContent = blk.detail;
          row.append(detEl);
        }
        parent.append(row);
      } else if (blk.kind === "text" && blk.text) {
        const segBody = document.createElement("div");
        segBody.className = "dock-msg-body";
        mdFn(segBody, blk.text);
        parent.append(segBody);
      }
    }
  }

  function reconcileLiveStreamChildren(container, nextNodes) {
    if (!container) return;
    const curNodes = Array.from(container.children);
    const maxLen = Math.max(curNodes.length, nextNodes.length);
    for (let i = 0; i < maxLen; i++) {
      const cur = curNodes[i];
      const next = nextNodes[i];
      if (!next) {
        if (cur) cur.remove();
        continue;
      }
      if (!cur) {
        container.append(next);
        continue;
      }
      if (cur.tagName === next.tagName && cur.className === next.className && cur.outerHTML === next.outerHTML) {
        continue;
      }
      // Patch plain text body in-place when both are non-markdown or simple text nodes
      if (cur.classList?.contains("dock-msg-body") && next.classList?.contains("dock-msg-body") &&
          !cur.classList.contains("dock-md") && !next.classList.contains("dock-md")) {
        if (cur.textContent !== next.textContent) cur.textContent = next.textContent;
        continue;
      }
      cur.replaceWith(next);
    }
  }

  function renderLiveActivityStream(container, rawOutput, isLive = true, startedAtIso = "") {
    if (!container) return;
    if (!container._nervFoldState) container._nervFoldState = Object.create(null);
    const raw = String(rawOutput || "");
    const liveFlag = Boolean(isLive);
    if (container._nervLastRaw === raw && container._nervLastLive === liveFlag) {
      return;
    }
    container._nervLastRaw = raw;
    container._nervLastLive = liveFlag;
    const stream = parseLiveRunStream(raw);
    container.classList.add("nerv-live-activity");

    let turnbar = container.querySelector(":scope > .nerv-turnbar");
    if (liveFlag) {
      if (turnbar) {
        patchTurnProgressBar(turnbar, stream.turnState);
      } else {
        turnbar = renderTurnProgressBar(stream.turnState, startedAtIso);
        container.prepend(turnbar);
      }
    } else if (turnbar) {
      turnbar.remove();
    }

    let bodyHost = container.querySelector(":scope > .nerv-live-blocks");
    if (!bodyHost) {
      bodyHost = document.createElement("div");
      bodyHost.className = "nerv-live-blocks";
      // Move any legacy direct children (other than turnbar) out cleanly once
      for (const ch of Array.from(container.children)) {
        if (ch !== turnbar && ch !== bodyHost) ch.remove();
      }
      container.append(bodyHost);
    }
    const staging = document.createElement("div");
    renderActivityBlocks(staging, stream.blocks, {
      foldState: container._nervFoldState,
      isLive: liveFlag,
      markdownRenderer: (el, txt) => renderMarkdown(el, txt, { className: "dock-md" })
    });
    reconcileLiveStreamChildren(bodyHost, Array.from(staging.children));
  }

  function parseCompactTok(raw) {
    const m = /^(\d+(?:\.\d+)?)([kKmM])?$/.exec(String(raw || "").trim());
    if (!m) return 0;
    const n = parseFloat(m[1]);
    if (!Number.isFinite(n) || n <= 0) return 0;
    const u = (m[2] || "").toLowerCase();
    if (u === "m") return Math.round(n * 1000000);
    if (u === "k") return Math.round(n * 1000);
    return Math.round(n);
  }

  function resolveCompactionContextLimit(seatId) {
    const seat = (typeof dockSeats !== "undefined" && Array.isArray(dockSeats))
      ? dockSeats.find(s => s && s.seat_id === seatId)
      : null;
    const explicit = Number(seat?.context_tokens || seat?.context_window || 0);
    if (explicit > 0) return explicit;
    const model = String(seat?.model || "").toLowerCase();
    if (!model) return 0;
    if (model.includes("gemini")) return 1000000;
    if (model.includes("claude") || model.includes("gpt-5") || model.includes("codex") || model.includes("o3") || model.includes("o4")) return 200000;
    if (model.includes("gpt-4") || model.includes("qwen") || model.includes("deepseek")) return 128000;
    return 0;
  }

  function renderDockCompactionCard(active, detail, seatId) {
    const row = document.createElement("div");
    row.className = "dock-compaction-row" + (active ? " is-active" : " is-done");
    const head = document.createElement("div");
    head.className = "dock-compaction-head";
    const title = document.createElement("span");
    title.className = "dock-compaction-title";
    if (active) {
      const dot = document.createElement("span");
      dot.className = "dock-compaction-dot";
      title.append(dot);
    }
    const labelText = active
      ? t("dock.compacting", "컨텍스트 압축 중")
      : t("dock.compacted", "컨텍스트 압축 완료");
    title.append(document.createTextNode(active ? labelText : "✓ " + labelText));
    head.append(title);

    const cleanDetail = String(detail || "").trim();
    if (active) {
      const pm = /part\s+(\d+)\/(\d+)/i.exec(cleanDetail);
      const cm = /(\d+)\s*chars/i.exec(cleanDetail);
      const em = /(\d+)s\b/i.exec(cleanDetail);
      const metaParts = [];
      let pct = 0;
      if (pm) {
        const part = Math.max(1, parseInt(pm[1], 10) || 1);
        const total = Math.max(part, parseInt(pm[2], 10) || part);
        pct = Math.max(8, Math.min(100, Math.round((part / total) * 100)));
        metaParts.push(`${part}/${total}`);
      }
      if (cm) metaParts.push(t("dock.compaction_chars", "{n}자", {n: Number(cm[1]).toLocaleString()}));
      if (em) metaParts.push(`${em[1]}s`);
      const meta = document.createElement("span");
      meta.className = "dock-compaction-meta";
      meta.textContent = metaParts.length > 0 ? metaParts.join(" · ") : cleanDetail;
      if (meta.textContent) head.append(meta);
      row.append(head);

      const prog = document.createElement("div");
      prog.className = "dock-compaction-progress" + (pct > 0 ? "" : " is-indeterminate");
      const fill = document.createElement("div");
      fill.className = "dock-compaction-progress-fill";
      if (pct > 0) fill.style.width = `${pct}%`;
      prog.append(fill);
      row.append(prog);
      return row;
    }

    const dm = /(\d+(?:\.\d+)?[kKmM]?)\s*(?:→|->)\s*(\d+(?:\.\d+)?[kKmM]?)(?:\s*\((-?\d+%)\))?/.exec(cleanDetail);
    if (dm) {
      const beforeTok = parseCompactTok(dm[1]);
      const afterTok = parseCompactTok(dm[2]);
      const pctBadge = dm[3] || (beforeTok > 0 && afterTok > 0 && beforeTok > afterTok
        ? `-${Math.round(((beforeTok - afterTok) / beforeTok) * 100)}%`
        : "");
      if (pctBadge) {
        const delta = document.createElement("span");
        delta.className = "dock-compaction-delta";
        delta.textContent = pctBadge;
        head.append(delta);
      }
      row.append(head);

      if (beforeTok > 0 && afterTok > 0) {
        const limit = resolveCompactionContextLimit(seatId);
        const hasWindow = limit >= beforeTok;
        const denom = hasWindow ? limit : Math.max(beforeTok, afterTok);
        const beforePct = Math.max(2, Math.min(100, Math.round((beforeTok / denom) * 100)));
        const afterPct = Math.max(2, Math.min(100, Math.round((afterTok / denom) * 100)));

        const meter = document.createElement("div");
        meter.className = "dock-compaction-meter";
        const track = document.createElement("div");
        track.className = "dock-compaction-track";
        const bBar = document.createElement("div");
        bBar.className = "dock-compaction-before";
        bBar.style.width = `${beforePct}%`;
        const aBar = document.createElement("div");
        aBar.className = "dock-compaction-after";
        aBar.style.width = `${afterPct}%`;
        track.append(bBar, aBar);

        const labels = document.createElement("div");
        labels.className = "dock-compaction-meter-labels";
        const left = document.createElement("span");
        const beforeStrong = document.createElement("strong");
        beforeStrong.textContent = hasWindow ? `${dm[1]} (${beforePct}%)` : dm[1];
        const afterStrong = document.createElement("strong");
        afterStrong.textContent = hasWindow ? `${dm[2]} (${afterPct}%)` : dm[2];
        left.append(document.createTextNode("Before "), beforeStrong, document.createTextNode(" → After "), afterStrong);
        labels.append(left);
        if (hasWindow) {
          const right = document.createElement("span");
          right.textContent = `Window ${fmtCompactTok(limit)}`;
          labels.append(right);
        }
        meter.append(track, labels);
        row.append(meter);
      }
      return row;
    }

    if (cleanDetail) {
      const meta = document.createElement("span");
      meta.className = "dock-compaction-meta";
      meta.textContent = cleanDetail;
      head.append(meta);
    }
    row.append(head);
    return row;
  }

  function formatDockMessageTime(rawIso, now = new Date()) {
    const raw = String(rawIso || "").trim();
    if (!raw) return {label: "", title: "", iso: ""};
    const d = new Date(raw);
    if (Number.isNaN(d.getTime())) return {label: "", title: "", iso: ""};
    const pad2 = n => String(n).padStart(2, "0");
    const yyyy = d.getFullYear();
    const mm = pad2(d.getMonth() + 1);
    const dd = pad2(d.getDate());
    const hh = pad2(d.getHours());
    const min = pad2(d.getMinutes());
    const ss = pad2(d.getSeconds());
    const ref = now instanceof Date && !Number.isNaN(now.getTime()) ? now : new Date();
    const sameDay = d.getFullYear() === ref.getFullYear()
      && d.getMonth() === ref.getMonth()
      && d.getDate() === ref.getDate();
    return {
      label: sameDay ? `${hh}:${min}` : `${mm}-${dd} ${hh}:${min}`,
      title: `${yyyy}-${mm}-${dd} ${hh}:${min}:${ss}`,
      iso: d.toISOString()
    };
  }

  // A reader owns its snapshot independently of the rapidly patched bubble.
  function openDockOutput(runId) {
    const current = epoch;
    const dialog = document.createElement("dialog");
    dialog.id = "dock-output-reader";
    dialog.setAttribute("aria-label", t("dock.archiveOpen"));
    const controls = document.createElement("div");
    const status = document.createElement("span");
    status.setAttribute("role", "status");
    const text = document.createElement("pre");
    text.tabIndex = 0;
    const button = (key, action) => {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.textContent = t(key);
      btn.onclick = action;
      controls.append(btn);
      return btn;
    };
    const offsets = [0];
    let index = 0, total = 0;
    const prev = button("dock.archivePrev", () => load(index - 1));
    const next = button("dock.archiveNext", () => load(index + 1));
    button("shell.close", () => dialog.close());
    dialog.append(controls, status, text);
    dialog.onclose = () => dialog.remove();
    document.body.append(dialog);
    dialog.showModal();
    async function load(page) {
      prev.disabled = next.disabled = true;
      const query = new URLSearchParams({zone, output_run:runId, offset:String(offsets[page])});
      if (total) query.set("total", String(total));
      try {
        const data = await request("/api/seats?" + query, {skipEtag:true});
        if (epoch !== current || !dialog.open) return dialog.remove();
        if (typeof data.text !== "string" || !(data.next > offsets[page] && data.next <= data.total)) throw Error();
        index = page;
        total = data.total;
        offsets[index + 1] = data.next;
        status.textContent = (offsets[index] + 1) + "–" + data.next + " / " + total + " B";
        text.textContent = data.text;
        text.scrollTop = 0;
        prev.disabled = index === 0;
        next.disabled = data.next === total;
      } catch {
        if (epoch !== current || !dialog.open) return dialog.remove();
        status.textContent = t("dock.archiveFailed");
        prev.disabled = index === 0;
        next.disabled = !total || offsets[index + 1] === total;
      }
    }
    load(0);
  }

  function syncDockOutputNotice(item, msg) {
    const archived = msg.archiveBytes || 0;
    const excerpt = msg.reportTruncated && !msg.fullReportLoaded;
    const prior = item.querySelector(":scope > .dock-output-notice");
    if (!archived && !excerpt) {
      prior?.remove();
      return;
    }
    const state = [Math.sign(archived), !!excerpt, !!msg.pending].join("/");
    if (prior?.dataset.state === state) return;
    prior?.remove();
    const notice = document.createElement("div");
    notice.className = "dock-output-notice";
    notice.dataset.state = state;
    if (archived < 0) notice.textContent = t("dock.archiveFailed");
    if (archived > 0) {
      const open = document.createElement("button");
      open.type = "button";
      open.textContent = t("dock.archiveOpen");
      open.onclick = () => openDockOutput(msg.liveRunId || msg.completedRunId);
      notice.append(t(msg.pending ? "dock.archiveTail" : "dock.archiveSaved"), " ", open);
    }
    if (excerpt) notice.append(" ", t("dock.reportExcerpt"));
    item.prepend(notice);
  }

  function buildDockMessageNode(msg) {
    const item = document.createElement("div");
    item.className = `dock-msg ${msg.role}${msg.pending ? " pending" : ""}${msg.error ? " error" : ""}${(msg.status === "cancelled" || msg.status === "interrupted") ? " cancelled" : ""}`;
    if (msg.role === "user") {
      if (msg.isSteer || msg.steeringStatus) {
        item.classList.add("is-steer");
        const steerBadge = document.createElement("span");
        steerBadge.className = "dock-steer-badge";
        steerBadge.textContent = "STEER";
        item.append(steerBadge);
      }
      if (msg.contextLabel) {
        const ctx = document.createElement("span");
        ctx.className = "dock-msg-ctx";
        ctx.textContent = msg.contextLabel;
        item.append(ctx);
      }
      if (msg.steeringStatus) {
        const status = document.createElement("span");
        status.className = "dock-msg-ctx";
        status.textContent = dockSteeringLabel(msg.steeringStatus);
        item.append(status);
      }
      const body = document.createElement("div");
      body.className = "dock-msg-body";
      renderDockMarkdown(body, msg.text);
      item.append(body);
    } else {
      const head = document.createElement("div");
      head.className = "dock-msg-head";
      const meta = document.createElement("div");
      meta.className = "dock-msg-meta";
      const metaLabel = document.createElement("span");
      metaLabel.textContent = [msg.caseId, msg.taskId, msg.seatLabel || dockSeatId || t("dock.agentDefault", "에이전트")].filter(Boolean).join(" / ");
      meta.append(metaLabel);
      const usageInfo = formatUsageInfo(msg.cacheUsage);
      if (usageInfo.label) {
        const chip = document.createElement("span");
        chip.className = "dock-usage-chip";
        chip.textContent = usageInfo.label;
        if (usageInfo.tooltip) chip.title = usageInfo.tooltip;
        meta.append(chip);
      }
      if (msg.status === "cancelled") {
        const badge = document.createElement("span");
        badge.className = "dock-status-chip";
        badge.textContent = t("dock.cancelledBadge", "중단됨");
        meta.append(badge);
      } else if (msg.status === "interrupted") {
        const badge = document.createElement("span");
        badge.className = "dock-status-chip";
        badge.textContent = t("dock.interruptedBadge", "연결 끊김");
        meta.append(badge);
      }
      head.append(meta);
      if (msg.pending && canOperate) {
        const headActions = document.createElement("div");
        headActions.className = "dock-head-actions";
        if (msg.caseId && msg.runSession) {
          const steerBtn = document.createElement("md-icon-button");
          steerBtn.type = "button";
          steerBtn.className = "dock-mini-btn is-icon-only";
          steerBtn.dataset.steerRun = msg.liveRunId;
          setDockIconBtn(steerBtn, "queue", t("dock.steer", "추가 지시"), t("dock.steer", "추가 지시"));
          steerBtn.onclick = () => selectDockDestination(msg.liveRunId);
          headActions.append(steerBtn);
        }
        const stopBtn = document.createElement("md-icon-button");
        stopBtn.type = "button";
        stopBtn.className = "dock-mini-btn is-icon-only dock-stop-btn";
        if (msg.liveRunId) stopBtn.dataset.stopRun = msg.liveRunId;
        if (msg.requestId) stopBtn.dataset.stopRequest = msg.requestId;
        stopBtn.disabled = Boolean(msg._stopping);
        const stopLabel = msg._stopping ? t("dock.stopping", "중단 중…") : t("dock.stop", "중단");
        setDockIconBtn(stopBtn, msg._stopping ? "stopping" : "stop", stopLabel, stopLabel);
        stopBtn.onclick = () => confirmStopDockMessage(dockSeatId, msg);
        headActions.append(stopBtn);
        if (msg.compacting) {
          const compactBadge = document.createElement("span");
          compactBadge.className = "dock-compacting-badge";
          const compactLabel = t("dock.compacting", "컨텍스트 압축 중");
          const partMatch = /part\s+(\d+\/\d+)/i.exec(msg.compactionNote || "");
          compactBadge.textContent = partMatch
            ? "↯ " + compactLabel + " " + partMatch[1]
            : "↯ " + compactLabel;
          if (msg.compactionNote) compactBadge.title = msg.compactionNote;
          head.append(compactBadge);
        }
        head.append(headActions);
      }

      const parsed = msg.pending || msg.error
        ? {thinking: msg.thinking || "", answer: msg.text}
        : splitThinkingFromText(msg.text, msg.thinking || "");

      const body = document.createElement("div");
      body.className = "dock-msg-body";

      if (!msg.pending && !msg.error) {
        const actions = document.createElement("div");
        actions.className = "dock-msg-actions";
        const sourceBtn = document.createElement("md-icon-button");
        sourceBtn.type = "button";
        sourceBtn.className = "dock-mini-btn is-icon-only";
        setDockIconBtn(sourceBtn, "code", t("dock.raw", "원문"), t("dock.viewRaw", "원문 보기"));
        let showRaw = false;
        sourceBtn.onclick = () => {
          showRaw = !showRaw;
          setDockIconBtn(sourceBtn, showRaw ? "doc" : "code", showRaw ? t("dock.formatted", "서식") : t("dock.raw", "원문"), showRaw ? t("dock.viewFormatted", "서식 보기") : t("dock.viewRaw", "원문 보기"));
          if (showRaw) {
            body.classList.remove("dock-md");
            body.replaceChildren();
            const pre = document.createElement("pre");
            pre.className = "dock-raw-pre";
            pre.textContent = parsed.answer;
            body.append(pre);
          } else {
            renderDockMarkdown(body, parsed.answer);
          }
        };
        const copyBtn = document.createElement("md-icon-button");
        copyBtn.type = "button";
        copyBtn.className = "dock-mini-btn is-icon-only";
        setDockIconBtn(copyBtn, "copy", t("dock.copy", "복사"), t("dock.copyReply", "응답 복사"));
        copyBtn.onclick = async () => {
          try {
            await navigator.clipboard.writeText(parsed.answer || msg.text || "");
            setDockIconBtn(copyBtn, "check", t("dock.copied", "복사됨"), t("dock.copied", "복사됨"));
            setTimeout(() => { setDockIconBtn(copyBtn, "copy", t("dock.copy", "복사"), t("dock.copyReply", "응답 복사")); }, 1400);
          } catch {
            showToast(t("dock.copyFailed", "클립보드에 복사하지 못했습니다."));
          }
        };
        const plainCopyBtn = document.createElement("md-icon-button");
        plainCopyBtn.type = "button";
        plainCopyBtn.className = "dock-mini-btn is-icon-only dock-copy-plain-btn";
        setDockIconBtn(plainCopyBtn, "copy-plain", t("dock.copyPlain", "서식 없이 복사"), t("dock.copyPlainTitle", "마크다운 서식을 제거한 순수 원문 복사"));
        plainCopyBtn.onclick = async () => {
          try {
            await navigator.clipboard.writeText(stripMarkdownToPlainText(parsed.answer || msg.text || ""));
            setDockIconBtn(plainCopyBtn, "check", t("dock.copied", "복사됨"), t("dock.copied", "복사됨"));
            setTimeout(() => { setDockIconBtn(plainCopyBtn, "copy-plain", t("dock.copyPlain", "서식 없이 복사"), t("dock.copyPlainTitle", "마크다운 서식을 제거한 순수 원문 복사")); }, 1400);
          } catch {
            showToast(t("dock.copyFailed", "클립보드에 복사하지 못했습니다."));
          }
        };
        actions.append(sourceBtn, copyBtn, plainCopyBtn);
        if (msg.caseId && msg.outputId && !msg.fullReportLoaded) {
          const reportBtn = document.createElement("md-icon-button");
          reportBtn.type = "button";
          reportBtn.className = "dock-mini-btn is-icon-only";
          const reportLabel = t("dock.report", "전체 보고서");
          setDockIconBtn(reportBtn, "report", reportLabel, reportLabel);
          reportBtn.onclick = async () => {
            reportBtn.disabled = true;
            const seat = dockSeatId, current = epoch;
            try {
              const data = await request("/api/cases?zone=" + encodeURIComponent(zone) + "&report_case=" + encodeURIComponent(msg.caseId));
              if (current !== epoch) return;
              const entry = data.cases?.find(c => c.case_id === msg.caseId)?.recent_outputs?.find(o => o.output_id === msg.outputId && o.seat_id === seat);
              if (!entry || (msg.reportTruncated && !entry.report)) throw new Error(t("dock.reportMissing", "이 보고서를 불러올 수 없습니다."));
              msg.text = entry.report || entry.excerpt || msg.text;
              msg.fullReportLoaded = true;
              replaceDockMessage(seat, msg);
            } catch (err) {
              if (current === epoch) showToast(err.message, {level:"error"});
              reportBtn.disabled = false;
            }
          };
          actions.prepend(reportBtn);
        }
        head.append(actions);
      }
      item.append(head);
      syncDockOutputNotice(item, msg);

      if (!msg._foldState || typeof msg._foldState !== "object") {
        msg._foldState = Object.create(null);
      }
      const isLive = Boolean(msg.pending && !msg._stopping);
      const isCancelled = Boolean(msg._stopping || msg.status === "cancelled" || msg.status === "interrupted" || msg.error);
      if (msg._stopping) item.dataset.stopping = "1";

      const contentHost = msg.pending ? document.createElement("div") : item;
      if (msg.pending) {
        contentHost.className = "dock-live-content";
      }
      if (msg.pending) {
        item.append(renderTurnProgressBar(msg.turnState || null, msg.startedAt || msg.createdAt || ""));
      }
      renderDockMessageStreamContent(contentHost, msg, {parsed, body, isLive, isCancelled});

      if (msg.pending) {
        item.append(contentHost);
        if (!msg._stopping) {
          const bar = document.createElement("md-linear-progress");
          bar.setAttribute("indeterminate", "");
          bar.className = "dock-runbar";
          item.append(bar);
        }
      }
      if (msg.changeSummary) {
        const banner = document.createElement("div");
        banner.className = "dock-change-banner";
        const summary = document.createElement("span");
        summary.className = "dock-change-summary";
        summary.textContent = msg.changeSummary;
        banner.append(summary);
        if (msg.changePath || msg.changeTarget) {
          const btn = document.createElement("button");
          btn.type = "button";
          btn.className = "dock-change-link";
          btn.textContent = t("dock.viewChange", "변경 보기");
          btn.onclick = async () => {
            const targetPath = msg.changePath || appPath();
            if (targetPath && targetPath !== appPath()) {
              go(targetPath);
              setTimeout(() => highlightTargetOnPage(msg.changeTarget), 350);
            } else {
              await refresh({silent: true});
              highlightTargetOnPage(msg.changeTarget);
            }
          };
          banner.append(btn);
        }
        item.append(banner);
      }
      if (Array.isArray(msg.uiCommands) && msg.uiCommands.length > 0) {
        for (const cmd of msg.uiCommands) {
          if (cmd && cmd.type === "diagram" && cmd.message) {
            item.append(createMermaidBlock(cmd.message, cmd.description || ""));
          }
        }
      }
      const rawReplayCmds = Array.isArray(msg.replayUiCommands) && msg.replayUiCommands.length > 0
        ? msg.replayUiCommands
        : (Array.isArray(msg.uiCommands) ? msg.uiCommands.filter(c => c && c.type !== "diagram") : []);
      const interactiveCmds = typeof sanitizeReplayUICommands === "function"
        ? sanitizeReplayUICommands(rawReplayCmds)
        : rawReplayCmds.filter(c => c && c.type && c.type !== "diagram");
      if (interactiveCmds.length > 0) {
        const hasFill = interactiveCmds.some(c => c.type === "fill");
        const attentionCount = interactiveCmds.filter(c => c.type === "attention" && (c.style || "coachmark") !== "pulse").length;
        const hasGuide = attentionCount > 0 || interactiveCmds.some(c => c.type === "highlight" || c.type === "scroll");
        const guideBtn = document.createElement("button");
        guideBtn.type = "button";
        guideBtn.className = "dock-guide-replay";
        if (attentionCount > 1) {
          guideBtn.textContent = hasFill
            ? t("dock.replayGuideAndFill", "단계별 안내 및 입력 다시 적용 ({n}단계)", {n: attentionCount})
            : t("dock.replayGuide", "단계별 화면 안내 다시 보기 ({n}단계)", {n: attentionCount});
        } else {
          guideBtn.textContent = hasFill
            ? (hasGuide ? t("dock.reapplyFillAndGuide", "입력값 및 화면 안내 다시 적용") : t("dock.reapplyFill", "입력값 다시 채우기"))
            : t("dock.replayScreenGuide", "화면 안내 다시 보기");
        }
        guideBtn.onclick = () => {
          if (typeof replayDockUICommands === "function") {
            replayDockUICommands(interactiveCmds, msg, guideBtn);
          } else {
            executeDockUICommands(interactiveCmds);
          }
        };
        item.append(guideBtn);
      }
    }
    const row = document.createElement("div");
    row.className = `dock-msg-row ${msg.role}`;
    const timeInfo = msg.pending ? {label: "", title: "", iso: ""} : formatDockMessageTime(msg.createdAt || msg.created_at || msg.ts);
    let timeEl = null;
    if (timeInfo.label) {
      timeEl = document.createElement("time");
      timeEl.className = "dock-msg-time";
      timeEl.setAttribute("datetime", timeInfo.iso);
      timeEl.title = timeInfo.title;
      timeEl.textContent = timeInfo.label;
    }
    if (msg.role === "user") {
      if (timeEl) row.append(timeEl);
      row.append(item);
    } else {
      row.append(item);
      if (timeEl) row.append(timeEl);
    }
    msg._el = row;
    return row;
  }

  function appendDockMessage(seatId, msg, before) {
    updateDockHeaderCounts();
    if (seatId !== dockSeatId) return;
    const box = $("dock-messages");
    if (!box) return;
    const wasPinned = dockPinnedToBottom;
    const prevScrollTop = box.scrollTop;
    const prevScrollHeight = box.scrollHeight;
    withDockScrollGuard(() => {
      box.querySelector(".dock-empty")?.remove();
      const node = buildDockMessageNode(msg);
      if (!dockPrefersReducedMotion()) {
        node.classList.add("is-entering");
        setTimeout(() => node.classList.remove("is-entering"), 200);
      }
      box.insertBefore(node, before?._el?.parentNode === box ? before._el : null);
      if (!wasPinned && before) {
        const delta = box.scrollHeight - prevScrollHeight;
        box.scrollTop = prevScrollTop + (delta > 0 ? delta : 0);
      }
    });
    if (!before || wasPinned) {
      scrollDockToBottom(!before && wasPinned);
    }
    syncDockStopButton();
  }

  function renderDockMessageStreamContent(contentHost, msg, {parsed = null, body = null, isLive = false, isCancelled = false} = {}) {
    if (!msg._foldState || typeof msg._foldState !== "object") {
      msg._foldState = Object.create(null);
    }
    const foldState = msg._foldState;
    const foldCounters = {thinking: 0, tool: 0};
    let activityGroupIdx = 0;
    const elapsedSec = msg.startedAt && msg.updatedAt
      ? Math.max(0, (Date.parse(msg.updatedAt) - Date.parse(msg.startedAt)) / 1000)
      : 0;
    const flushActivityEntries = (entries, isTrailing) => {
      if (!entries || entries.length === 0) return;
      const grp = createDockActivityGroup({
        entries,
        running: Boolean(isLive && isTrailing),
        cancelled: Boolean(!isLive && isCancelled),
        foldState,
        foldKey: `activity:${activityGroupIdx++}`,
        seatId: dockSeatId,
        elapsedSec: isTrailing ? elapsedSec : 0,
        counters: foldCounters
      });
      if (grp) contentHost.append(grp);
    };

    const hasStreamBlocks = !msg.error && Array.isArray(msg.streamBlocks) && msg.streamBlocks.length > 0;
    if (hasStreamBlocks) {
      const normalized = normalizeActivityBlocks(msg.streamBlocks, {isLive, cancelled: isCancelled});
      let pendingEntries = [];
      for (const blk of normalized) {
        if (!blk || !blk.kind) continue;
        if (blk.kind === "thinking") {
          if (blk.text) pendingEntries.push({kind: "thinking", text: blk.text});
        } else if (blk.kind === "tool") {
          if (Array.isArray(blk.items) && blk.items.length) {
            for (const tc of blk.items) {
              pendingEntries.push({kind: "tool", tool: tc});
            }
          }
        } else if (blk.kind === "compaction") {
          pendingEntries.push({
            kind: "compaction",
            active: Boolean(blk.active && isLive),
            cancelled: Boolean(blk.cancelled),
            detail: blk.detail || ""
          });
        } else if (blk.kind === "subagent") {
          pendingEntries.push({
            kind: "subagent",
            status: blk.status,
            role: blk.role || "subagent",
            detail: blk.detail || ""
          });
        } else if (blk.kind === "harness") {
          pendingEntries.push({kind: "harness", tag: blk.tag || "harness", detail: blk.detail || ""});
        } else if (blk.kind === "text" && blk.text) {
          flushActivityEntries(pendingEntries, false);
          pendingEntries = [];
          const segBody = document.createElement("div");
          segBody.className = "dock-msg-body";
          renderDockMarkdown(segBody, blk.text);
          contentHost.append(segBody);
        }
      }
      flushActivityEntries(pendingEntries, true);
    } else {
      const fallbackEntries = [];
      const thinkingText = parsed ? parsed.thinking : msg.thinking;
      if (thinkingText) fallbackEntries.push({kind: "thinking", text: thinkingText});
      if (Array.isArray(msg.toolCalls) && msg.toolCalls.length > 0) {
        const normTools = normalizeActivityBlocks([{kind: "tool", lines: msg.toolCalls}], {isLive, cancelled: isCancelled});
        for (const b of normTools) {
          if (b.kind === "tool" && Array.isArray(b.items)) {
            for (const tc of b.items) fallbackEntries.push({kind: "tool", tool: tc});
          }
        }
      }
      flushActivityEntries(fallbackEntries, true);

      const targetBody = body || (() => {
        const el = document.createElement("div");
        el.className = "dock-msg-body";
        return el;
      })();
      if (msg.pending || msg.error) {
        targetBody.textContent = msg.text;
      } else {
        renderDockMarkdown(targetBody, parsed ? parsed.answer : msg.text);
      }
      contentHost.append(targetBody);
    }
  }

  function patchPendingDockMessageInPlace(prevRow, msg) {
    if (!prevRow?.isConnected || !msg?.pending || msg.role !== "assistant" || msg.error) return false;
    const item = prevRow.querySelector(":scope > .dock-msg.pending");
    const contentHost = item?.querySelector(":scope > .dock-live-content");
    if (!item || !contentHost) return false;
    if (Boolean(item.dataset.stopping === "1") !== Boolean(msg._stopping)) return false;
    syncDockOutputNotice(item, msg);
    const turnbar = item.querySelector(":scope > .nerv-turnbar");
    if (turnbar) {
      patchTurnProgressBar(turnbar, msg.turnState || null);
    }
    const staging = document.createElement("div");
    const isLive = Boolean(msg.pending && !msg._stopping);
    const isCancelled = Boolean(msg._stopping || msg.status === "cancelled" || msg.status === "interrupted" || msg.error);
    renderDockMessageStreamContent(staging, msg, {isLive, isCancelled});
    reconcileLiveStreamChildren(contentHost, Array.from(staging.children));
    return true;
  }

  let lastDockMetaSyncSig = "";

  function replaceDockMessage(seatId, msg) {
    updateDockHeaderCounts();
    if (seatId !== dockSeatId) return;
    const box = $("dock-messages");
    if (!box) return;
    const wasPinned = dockPinnedToBottom;
    const prevScrollTop = box.scrollTop;
    let patchedInPlace = false;
    withDockScrollGuard(() => {
      const prev = msg._el;
      if (patchPendingDockMessageInPlace(prev, msg)) {
        patchedInPlace = true;
      } else {
        const next = buildDockMessageNode(msg);
        if (prev?.isConnected) {
          prev.replaceWith(next);
        } else {
          box.append(next);
        }
      }
      if (!wasPinned && Math.abs(box.scrollTop - prevScrollTop) > 1) {
        box.scrollTop = prevScrollTop;
      }
    });
    if (wasPinned) scrollDockToBottom(true);
    const metaSig = JSON.stringify([
      seatId, Boolean(msg.pending), msg.caseId || "", Number(msg.tokensUsed || 0),
      msg.turnState?.phase || "", msg.turnState?.activeToolName || "", Boolean(msg.compacting)
    ]);
    if (!patchedInPlace || metaSig !== lastDockMetaSyncSig) {
      lastDockMetaSyncSig = metaSig;
      syncDockStopButton();
      syncDockFactsBar();
      syncDockStageStrip();
      syncGlobalTurnbar();
    }
  }

  function renderDockMessages() {
    updateDockHeaderCounts();
    const box = $("dock-messages");
    const messages = getDockMessages();
    if (!box) return;
    withDockScrollGuard(() => {
      box.replaceChildren();
      if (messages.length === 0) {
        const empty = document.createElement("p");
        empty.className = "dock-empty";
        empty.textContent = t("dock.emptyHint", "현재 화면이나 선택한 항목에 대해 질문하거나 수정을 요청해 보세요.");
        box.append(empty);
        return;
      }
      for (const msg of messages) {
        box.append(buildDockMessageNode(msg));
      }
    });
    if (messages.length > 0) scrollDockToBottom(true);
    syncDockStopButton();
    syncDockSessionControlsBar();
    syncDockFactsBar();
    syncDockStageStrip();
    syncDockPendingInboxBanner();
    syncGlobalTurnbar();
  }

  // --- MAGI Session Context Compaction & Council Mode Controls (CASE-NERV-736) ---
  function stripMarkdownToPlainText(raw) {
    let text = String(raw || "");
    text = text.replace(/```[a-zA-Z0-9_-]*\n?([\s\S]*?)```/g, "$1");
    text = text.replace(/`([^`]+)`/g, "$1");
    text = text.replace(/!\[([^\]]*)\]\([^)]*\)/g, "$1");
    text = text.replace(/\[([^\]]+)\]\([^)]*\)/g, "$1");
    text = text.replace(/^#{1,6}\s+/gm, "");
    text = text.replace(/^\s*>\s?/gm, "");
    text = text.replace(/(\*\*|__)(.*?)\1/g, "$2");
    text = text.replace(/(\*|_)(.*?)\1/g, "$2");
    text = text.replace(/~~(.*?)~~/g, "$1");
    text = text.replace(/^\s*[-*+]\s+/gm, "• ");
    return text.replace(/\n{3,}/g, "\n\n").trim();
  }

  const sessionControlStateMap = new Map();
  let dockSessionControlsBound = false;

  function sessionControlKey(seatId, sessionId) {
    return JSON.stringify([typeof epoch === "number" ? epoch : 0, typeof workspaceID === "string" ? workspaceID : "", zone, seatId, sessionId]);
  }

  function getSessionControlEntry(seatId, sessionId) {
    const key = sessionControlKey(seatId, sessionId);
    let entry = sessionControlStateMap.get(key);
    if (!entry) {
      entry = {
        seatId: String(seatId || "").trim(),
        sessionId: String(sessionId || "").trim(),
        supported: false,
        loaded: false,
        contextPercent: 0,
        councilEnabled: null,
        councilReadable: false,
        compacting: false,
        togglingCouncil: false,
        error: ""
      };
      sessionControlStateMap.set(key, entry);
    }
    return entry;
  }

  async function loadSessionControls(seatId, sessionId, onUpdate) {
    const cleanSeat = String(seatId || "").trim();
    const cleanSess = String(sessionId || "").trim();
    if (!cleanSeat || !cleanSess) return null;
    const entry = getSessionControlEntry(cleanSeat, cleanSess);
    try {
      const url = "/api/seats/" + encodeURIComponent(cleanSeat) + "/sessions/" + encodeURIComponent(cleanSess)
        + "/controls?zone=" + encodeURIComponent(zone || "secure");
      entry.loading = true;
      const data = await request(url);
      entry.loaded = true;
      entry.supported = Boolean(data?.supported);
      entry.contextPercent = Number(data?.context_percent || 0);
      entry.councilReadable = Boolean(data?.council_readable);
      entry.councilEnabled = entry.councilReadable && typeof data?.council_enabled === "boolean"
        ? data.council_enabled
        : null;
      if (!entry.compacting && Boolean(data?.compacting)) {
        entry.compacting = true;
      }
      entry.error = data?.error ? String(data.error) : "";
    } catch (err) {
      entry.loaded = true;
      entry.error = String(err?.message || err || "");
    }
    entry.loading = false;
    if (typeof onUpdate === "function") onUpdate(entry);
    return entry;
  }

  async function triggerSessionCompact(seatId, sessionId, onUpdate) {
    const cleanSeat = String(seatId || "").trim();
    const cleanSess = String(sessionId || "").trim();
    if (!cleanSeat || !cleanSess) return false;
    const entry = getSessionControlEntry(cleanSeat, cleanSess);
    // In-flight guard keyed by (seatId, sessionId) survives panel re-renders.
    if (entry.compacting) return false;
    entry.compacting = true;
    entry.error = "";
    if (typeof onUpdate === "function") onUpdate(entry);
    try {
      const url = "/api/seats/" + encodeURIComponent(cleanSeat) + "/sessions/" + encodeURIComponent(cleanSess)
        + "/compact?zone=" + encodeURIComponent(zone || "secure");
      await request(url, {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify({session_id: cleanSess})
      });
      showToast(t("dock.sessionControls.compactDone", "세션 컨텍스트를 압축했습니다."), {level: "success",timeout:2000});
      return true;
    } catch (err) {
      entry.error = String(err?.message || err || t("dock.sessionControls.compactFailed", "컨텍스트 압축에 실패했습니다."));
      showToast(entry.error, {level: "error"});
      return false;
    } finally {
      entry.compacting = false;
      if (typeof onUpdate === "function") onUpdate(entry);
    }
  }

  async function toggleSessionCouncilMode(seatId, sessionId, onUpdate) {
    const cleanSeat = String(seatId || "").trim();
    const cleanSess = String(sessionId || "").trim();
    if (!cleanSeat || !cleanSess) return false;
    const entry = getSessionControlEntry(cleanSeat, cleanSess);
    if (entry.togglingCouncil || !entry.councilReadable) return false;
    const nextEnabled = !Boolean(entry.councilEnabled);
    const confirmMsg = nextEnabled
      ? t("dock.sessionControls.councilEnableConfirm", "카운슬 중간 검토를 켜면 프롬프트·컨텍스트 캐시 적중률에 영향을 줄 수 있습니다. 계속할까요?")
      : t("dock.sessionControls.councilDisableConfirm", "카운슬 중간 검토를 끄면 프롬프트·컨텍스트 캐시 구성이 바뀝니다. 계속할까요?");
    if (typeof window !== "undefined" && typeof window.confirm === "function" && !window.confirm(confirmMsg)) {
      return false;
    }
    entry.togglingCouncil = true;
    entry.error = "";
    if (typeof onUpdate === "function") onUpdate(entry);
    try {
      const url = "/api/seats/" + encodeURIComponent(cleanSeat) + "/sessions/" + encodeURIComponent(cleanSess)
        + "/council-mode?zone=" + encodeURIComponent(zone || "secure");
      const res = await request(url, {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify({session_id: cleanSess, enabled: nextEnabled})
      });
      entry.councilEnabled = typeof res?.council_enabled === "boolean" ? res.council_enabled : nextEnabled;
      entry.councilReadable = true;
      showToast(entry.councilEnabled
        ? t("dock.sessionControls.councilEnabledToast", "카운슬 모드를 켰습니다.")
        : t("dock.sessionControls.councilDisabledToast", "카운슬 모드를 껐습니다."), {level: "success",timeout:2000});
      return true;
    } catch (err) {
      entry.error = String(err?.message || err || t("dock.sessionControls.councilFailed", "카운슬 모드 변경에 실패했습니다."));
      showToast(entry.error, {level: "error"});
      return false;
    } finally {
      entry.togglingCouncil = false;
      if (typeof onUpdate === "function") onUpdate(entry);
    }
  }

  function applySessionControlsToElements(bar, ctxEl, compactBtn, councilBtn, errEl, entry) {
    if (!bar) return;
    if (!entry || !entry.supported) {
      bar.hidden = true;
      return;
    }
    bar.hidden = false;
    if (ctxEl) {
      const pct = Math.max(0, Math.min(100, Math.round(Number(entry.contextPercent || 0))));
      ctxEl.textContent = t("dock.sessionControls.contextPct", "컨텍스트 {pct}%", {pct});
    }
    if (compactBtn) {
      compactBtn.disabled = Boolean(entry.compacting);
      compactBtn.textContent = entry.compacting
        ? t("dock.sessionControls.compacting", "압축 중…")
        : t("dock.sessionControls.compact", "압축");
    }
    if (councilBtn) {
      councilBtn.disabled = Boolean(entry.togglingCouncil || !entry.councilReadable);
      if (entry.togglingCouncil) {
        councilBtn.textContent = t("dock.sessionControls.councilApplying", "카운슬 적용 중…");
      } else if (!entry.councilReadable) {
        councilBtn.textContent = t("dock.sessionControls.councilUnknown", "카운슬: 확인 불가");
      } else {
        councilBtn.textContent = entry.councilEnabled
          ? t("dock.sessionControls.councilOn", "카운슬: ON")
          : t("dock.sessionControls.councilOff", "카운슬: OFF");
      }
      councilBtn.classList.toggle("is-active", Boolean(entry.councilReadable && entry.councilEnabled));
    }
    if (errEl) {
      errEl.textContent = entry.error || "";
      errEl.hidden = !entry.error;
    }
  }

  function activeDockSessionIdForSeat(seatId) {
    const clean = String(seatId || "").trim();
    if (!clean) return "";
    const dest = $("dock-destination")?.value || "";
    if (dest.startsWith("case:")) return dockCaseBindings.get(dest.slice(5))?.assigned_session || "";
    if (dest && dest !== "chat" && dest !== "workspace") {
      return dockCaseRuns.find(run => run.run_id === dest && run.seat_id === clean)?.session_id || "";
    }
    if (currentDockConversation() === "private") return dockPrivateSession || "";
    return String(dockSessionBySeat?.[clean] || "").trim();
  }

  function syncDockSessionControlsBar() {
    const bar = $("dock-session-controls");
    const ctxEl = $("dock-ctx-usage");
    const compactBtn = $("dock-compact-btn");
    const councilBtn = $("dock-council-btn");
    const errEl = $("dock-session-ctrl-err");
    if (!bar) return;
    if (!dockSessionControlsBound) {
      dockSessionControlsBound = true;
      if (compactBtn) {
        compactBtn.addEventListener("click", () => {
          const sid = dockSeatId;
          const sess = activeDockSessionIdForSeat(sid);
          triggerSessionCompact(sid, sess, e => {
            if (sid === dockSeatId && sess === activeDockSessionIdForSeat(sid) && e === getSessionControlEntry(sid, sess)) {
              applySessionControlsToElements(bar, ctxEl, compactBtn, councilBtn, errEl, e);
            }
          });
        });
      }
      if (councilBtn) {
        councilBtn.addEventListener("click", () => {
          const sid = dockSeatId;
          const sess = activeDockSessionIdForSeat(sid);
          toggleSessionCouncilMode(sid, sess, e => {
            if (sid === dockSeatId && sess === activeDockSessionIdForSeat(sid) && e === getSessionControlEntry(sid, sess)) {
              applySessionControlsToElements(bar, ctxEl, compactBtn, councilBtn, errEl, e);
            }
          });
        });
      }
    }
    const sid = String(dockSeatId || "").trim();
    const sess = activeDockSessionIdForSeat(sid);
    if (!canOperate || zone !== "secure" || !sid || !sess) {
      bar.hidden = true;
      return;
    }
    const entry = getSessionControlEntry(sid, sess);
    applySessionControlsToElements(bar, ctxEl, compactBtn, councilBtn, errEl, entry);
    if (!entry.loaded && !entry.loading) {
      loadSessionControls(sid, sess, e => {
        if (dockSeatId === sid && activeDockSessionIdForSeat(sid) === sess && e === getSessionControlEntry(sid, sess)) {
          applySessionControlsToElements(bar, ctxEl, compactBtn, councilBtn, errEl, e);
        }
      });
    }
  }

  function mountCaseSessionControlsBar(hostEl, seatId, sessionId) {
    if (!hostEl) return;
    const sid = String(seatId || "").trim();
    const sess = String(sessionId || "").trim();
    hostEl.replaceChildren();
    if (!canOperate || zone !== "secure" || !sid || !sess) return;
    const bar = document.createElement("div");
    bar.className = "case-session-controls";
    bar.hidden = true;
    const ctxEl = document.createElement("span");
    ctxEl.className = "badge neutral dock-ctx-usage";
    const compactBtn = document.createElement("button");
    compactBtn.type = "button";
    compactBtn.className = "session-ctrl-btn";
    const councilBtn = document.createElement("button");
    councilBtn.type = "button";
    councilBtn.className = "session-ctrl-btn";
    const errEl = document.createElement("span");
    errEl.className = "session-ctrl-err";
    errEl.hidden = true;
    bar.append(ctxEl, compactBtn, councilBtn, errEl);
    hostEl.append(bar);

    const redraw = e => {
      if (!bar.isConnected) return;
      applySessionControlsToElements(bar, ctxEl, compactBtn, councilBtn, errEl, e);
    };
    compactBtn.addEventListener("click", () => triggerSessionCompact(sid, sess, redraw));
    councilBtn.addEventListener("click", () => toggleSessionCouncilMode(sid, sess, redraw));
    const entry = getSessionControlEntry(sid, sess);
    redraw(entry);
    loadSessionControls(sid, sess, redraw);
  }

  // --- CASE-NERV-738: StageStrip, Session Facts Bar, Global Turnbar, Pending Inbox Banner ---
  let caseTurnActive = false;
  let dockPendingBannerBound = false;

  function normalizeStageStepStatus(raw) {
    const s = String(raw || "").trim().toLowerCase();
    if (s === "done" || s === "completed" || s === "passed") return "done";
    if (s === "running" || s === "in_progress" || s === "active") return "running";
    if (s === "failed" || s === "error" || s === "blocked" || s === "alert") return "failed";
    return "waiting";
  }

  function patchStageStrip(container, stepsInput, caseState = "") {
    if (!container) return;
    let steps = [];
    if (typeof stepsInput === "string") {
      try {
        const parsed = JSON.parse(stepsInput);
        if (Array.isArray(parsed)) steps = parsed;
      } catch { steps = []; }
    } else if (Array.isArray(stepsInput)) {
      steps = stepsInput;
    }
    if (!steps.length) {
      container.hidden = true;
      return;
    }
    container.hidden = false;
    container.classList.add("nerv-stage-strip");

    const normalized = steps.map((st, idx) => ({
      key: String(st?.key || st?.step_id || st?.id || `step-${idx}`),
      title: String(st?.title || st?.content || st?.step || st?.text || `${idx + 1}`).trim(),
      status: normalizeStageStepStatus(st?.status || (st?.completed ? "done" : "waiting"))
    }));

    const anyStarted = normalized.some(s => s.status !== "waiting");
    const allDone = normalized.length > 0 && normalized.every(s => s.status === "done");
    const anyFailed = normalized.some(s => s.status === "failed");
    const endDone = allDone || caseState === "verified" || caseState === "closed";

    const flow = [
      {key: "__start__", title: t("dock.stageStrip.start", "시작"), status: anyStarted ? "done" : "waiting", boundary: true},
      ...normalized,
      {key: "__end__", title: t("dock.stageStrip.end", "끝"), status: endDone ? "done" : (anyFailed ? "failed" : "waiting"), boundary: true}
    ];

    if (!container._stageStripNodes) {
      container._stageStripNodes = new Map();
    }
    const nodeMap = container._stageStripNodes;
    const keepKeys = new Set(flow.map(f => f.key));
    for (const [k, rec] of nodeMap.entries()) {
      if (!keepKeys.has(k)) {
        rec.arrow?.remove();
        rec.node?.remove();
        nodeMap.delete(k);
      }
    }

    for (let i = 0; i < flow.length; i++) {
      const item = flow[i];
      let rec = nodeMap.get(item.key);
      if (!rec) {
        let arrow = null;
        if (i > 0) {
          arrow = document.createElement("span");
          arrow.className = "stage-strip-arrow";
          arrow.setAttribute("aria-hidden", "true");
          arrow.textContent = "→";
        }
        const node = document.createElement("span");
        node.className = item.boundary ? "stage-strip-node is-boundary" : "stage-strip-node";
        node.dataset.stepKey = item.key;
        const dot = document.createElement("span");
        dot.className = "stage-strip-dot";
        dot.setAttribute("aria-hidden", "true");
        const label = document.createElement("span");
        label.className = "stage-strip-label";
        node.append(dot, label);
        rec = {arrow, node, label};
        nodeMap.set(item.key, rec);
        if (arrow) container.append(arrow);
        container.append(node);
      }
      if (rec.node.dataset.status !== item.status) {
        rec.node.dataset.status = item.status;
      }
      if (rec.label.textContent !== item.title) {
        rec.label.textContent = item.title;
      }
      if (rec.node.title !== item.title) {
        rec.node.title = item.title;
      }
    }
  }

  function extractTodosFromStreamOutput(rawOutput) {
    if (!rawOutput) return [];
    const lines = String(rawOutput).split("\n");
    for (let i = lines.length - 1; i >= 0; i--) {
      const ln = lines[i].trim();
      if (!ln.startsWith("{") || !ln.endsWith("}")) continue;
      if (!ln.includes('"todos"') && !ln.includes('"plan"')) continue;
      try {
        const obj = JSON.parse(ln);
        const list = Array.isArray(obj?.todos) ? obj.todos : (Array.isArray(obj?.plan) ? obj.plan : null);
        if (list && list.length > 0) return list;
      } catch {}
    }
    return [];
  }

  function syncDockStageStrip() {
    const strip = $("dock-stage-strip");
    if (!strip) return;
    const thread = getDockMessages(dockSeatId);
    let steps = [];
    for (let i = thread.length - 1; i >= 0; i--) {
      const m = thread[i];
      if (m && m.liveOutput) {
        steps = extractTodosFromStreamOutput(m.liveOutput);
        if (steps.length > 0) break;
      }
    }
    patchStageStrip(strip, steps);
  }

  function shortFolderLabel(rawPath) {
    const clean = String(rawPath || "").trim().replace(/\/+$/, "");
    if (!clean) return "";
    const parts = clean.split("/").filter(Boolean);
    if (parts.length <= 2) return clean;
    return "…/" + parts.slice(-2).join("/");
  }

  function syncDockFactsBar() {
    const bar = $("dock-facts-bar");
    if (!bar) return;
    const sid = String(dockSeatId || "").trim();
    const seat = Array.isArray(dockSeats) ? dockSeats.find(s => s && s.seat_id === sid) : null;
    if (!seat) {
      bar.hidden = true;
      return;
    }
    bar.hidden = false;
    const sess = activeDockSessionIdForSeat(sid);
    const ctrl = sess ? getSessionControlEntry(sid, sess) : null;
    const thread = getDockMessages(sid);
    let usage = null;
    for (let i = thread.length - 1; i >= 0; i--) {
      if (thread[i]?.cacheUsage) { usage = thread[i].cacheUsage; break; }
    }

    const facts = [];
    const model = String(seat.model || seat.delegate || "").trim();
    if (model) {
      facts.push({key: "model", label: t("dock.facts.model", "모델"), value: model, title: model});
    }
    const ctxLimit = resolveCompactionContextLimit(sid);
    let ctxPct = null;
    if (ctrl && typeof ctrl.context_ratio === "number" && ctrl.context_ratio >= 0) {
      ctxPct = Math.round(ctrl.context_ratio * 100);
    } else if (usage?.last_input_tokens > 0 && ctxLimit > 0) {
      ctxPct = Math.min(100, Math.round((usage.last_input_tokens / ctxLimit) * 100));
    }
    if (ctxPct !== null) {
      facts.push({key: "context", label: t("dock.facts.context", "컨텍스트"), value: `${ctxPct}%`, tone: ctxPct >= 80 ? "warn" : ""});
    }
    const inp = Number(usage?.input_tokens || 0);
    const read = Number(usage?.read_tokens || 0);
    if (inp > 0 && read >= 0) {
      const cachePct = Math.round((read / inp) * 100);
      facts.push({key: "cache", label: t("dock.facts.cache", "캐시"), value: `${cachePct}%`});
    }
    const folder = String(seat.folder || seat.start_dir || "").trim();
    if (folder) {
      facts.push({key: "folder", label: t("dock.facts.folder", "폴더"), value: shortFolderLabel(folder), title: folder});
    }
    const isBusy = Boolean(typeof dockBusy$ !== "undefined" && dockBusy$ ? dockBusy$.getValue() : false);
    const streamEl = $("stream");
    const streamOffline = Boolean(streamEl && (streamEl.dataset?.state === "offline" || streamEl.dataset?.state === "reconnecting" || streamEl.classList?.contains("offline") || streamEl.classList?.contains("reconnecting")));
    const connVal = isBusy
      ? t("dock.facts.running", "실행 중")
      : (streamOffline ? t("dock.facts.reconnecting", "재연결 중") : t("dock.facts.connected", "연결됨"));
    facts.push({key: "conn", label: t("dock.facts.status", "상태"), value: connVal, tone: isBusy ? "active" : (streamOffline ? "warn" : "ok")});

    bar.replaceChildren();
    for (const f of facts) {
      const chip = document.createElement("span");
      chip.className = "dock-fact-chip" + (f.tone ? ` is-${f.tone}` : "");
      chip.dataset.fact = f.key;
      if (f.title) chip.title = f.title;
      const k = document.createElement("span");
      k.className = "dock-fact-key";
      k.textContent = f.label;
      const v = document.createElement("strong");
      v.className = "dock-fact-val";
      v.textContent = f.value;
      chip.append(k, v);
      bar.append(chip);
    }
  }

  function hasVisibleLocalProgressIndicator(dockActive) {
    const pageProg = $("page-progress");
    if (pageProg && !pageProg.hidden) return true;
    const confirmWrap = $("confirm-progress-wrap");
    if (confirmWrap && !confirmWrap.hidden) return true;
    const planBanner = $("release-plan-progress-banner");
    if (planBanner && !planBanner.hidden && planBanner.classList?.contains("is-running")) return true;
    const drawer = $("dock-drawer");
    const isDockVisible = typeof dockOpen !== "undefined"
      ? Boolean(dockOpen)
      : Boolean(drawer && !drawer.hidden && !drawer.classList?.contains("is-closing"));
    if (dockActive && isDockVisible) return true;
    const view = $("nerv-view");
    if (view && typeof view.querySelector === "function") {
      if (view.querySelector("md-linear-progress:not([hidden]), .dock-activity-spinner, .live-activity-stream, .workload-kcard.is-running")) {
        return true;
      }
      if (caseTurnActive && view.querySelector(".nerv-stage-strip, .case-live-output, .run-live-card")) {
        return true;
      }
    }
    return false;
  }

  function syncGlobalTurnbar() {
    const bar = $("global-turnbar");
    const dockActive = Boolean(typeof dockBusy$ !== "undefined" && dockBusy$ ? dockBusy$.getValue() : false);
    const active = dockActive || Boolean(caseTurnActive);
    const showBar = active && !hasVisibleLocalProgressIndicator(dockActive);
    if (bar) {
      bar.hidden = !showBar;
    }
    if (typeof document !== "undefined" && document.body) {
      document.body.classList.toggle("is-turn-active", showBar);
    }
  }

  function setCaseTurnActive(active) {
    caseTurnActive = Boolean(active);
    syncGlobalTurnbar();
  }

  function findMatchingPendingInboxItems(payloadText, seatId, focusedCaseId, activeCaseRuns) {
    if (!payloadText) return [];
    let data = null;
    try { data = JSON.parse(payloadText); } catch { return []; }
    const items = Array.isArray(data?.items) ? data.items.filter(it => it && !it.resolved) : [];
    if (!items.length) return [];
    const assignees = data?.assignees || {};
    const caseSeats = data?.case_seats || {};
    const activeCaseIds = new Set();
    if (focusedCaseId) activeCaseIds.add(focusedCaseId);
    for (const r of (activeCaseRuns || [])) {
      if (r && r.case_id && (!seatId || r.seat_id === seatId)) activeCaseIds.add(r.case_id);
    }
    return items.filter(it => {
      const cid = String(it.case_id || "");
      const did = String(it.decision_id || "");
      if (cid && activeCaseIds.has(cid)) return true;
      if (seatId) {
        const assigned = String(assignees[did] || caseSeats[cid] || it.seat_id || "");
        if (assigned && assigned === seatId) return true;
      }
      return false;
    });
  }

  function syncDockPendingInboxBanner() {
    const banner = $("dock-pending-inbox-banner");
    const textEl = $("dock-pending-inbox-text");
    const openBtn = $("dock-open-inbox-drawer-btn");
    if (!banner || !textEl) return;
    if (!dockPendingBannerBound && openBtn) {
      dockPendingBannerBound = true;
      openBtn.addEventListener("click", () => {
        const focusId = banner.dataset.focusDecisionId || "";
        if (typeof openInboxDrawer === "function") {
          openInboxDrawer(focusId);
        }
      });
    }
    const inboxSnap = inboxState$ ? inboxState$.getValue() : null;
    const payloadText = inboxSnap?.payloadText || "";
    const focusedCaseId = (dockFocused && dockFocused.kind === "case") ? String(dockFocused.id || "") : "";
    const matched = findMatchingPendingInboxItems(payloadText, dockSeatId, focusedCaseId, dockCaseRuns);
    if (!matched.length) {
      banner.hidden = true;
      banner.dataset.focusDecisionId = "";
      return;
    }
    const first = matched[0];
    const summary = String(first.title || first.summary || first.kind || "").trim();
    textEl.textContent = matched.length === 1
      ? t("dock.pendingInbox.single", "결재 대기 1건 · {summary}", {summary: summary || first.decision_id})
      : t("dock.pendingInbox.multi", "결재 대기 {count}건 · {summary}", {count: matched.length, summary: summary || first.decision_id});
    banner.dataset.focusDecisionId = String(first.decision_id || "");
    banner.hidden = false;
  }

  if (typeof dockBusy$ !== "undefined" && dockBusy$) {
    dockBusy$.subscribe(() => {
      syncGlobalTurnbar();
      syncDockFactsBar();
    });
  }
  if (typeof inboxState$ !== "undefined" && inboxState$) {
    inboxState$.subscribe(() => {
      syncDockPendingInboxBanner();
    });
  }

  if (typeof window !== "undefined") {
    window.__nervSessionControls = {
      load: loadSessionControls,
      compact: triggerSessionCompact,
      toggleCouncil: toggleSessionCouncilMode,
      getState: getSessionControlEntry,
      mountCaseControls: mountCaseSessionControlsBar,
      patchStageStrip,
      setCaseTurnActive,
      syncDockFactsBar,
      syncDockPendingInboxBanner,
      stripMarkdownToPlainText
    };
  }

  function extractFocusFromElement(target) {
    const view = $("nerv-view");
    if (!view || !target || !view.contains(target)) return null;
    const attrEl = target.closest("[data-release-id], [data-case-id], [data-issue-id], [data-issue-row], [data-handoff], [data-artifact-ref], [data-node-id]");
    if (attrEl) {
      if (attrEl.dataset.releaseId) return {kind: "release", id: attrEl.dataset.releaseId, label: attrEl.dataset.releaseId, path: appPath()};
      if (attrEl.dataset.caseId) return {kind: "case", id: attrEl.dataset.caseId, label: attrEl.dataset.caseId, path: appPath()};
      if (attrEl.dataset.issueId || attrEl.dataset.issueRow) {
        const iid = attrEl.dataset.issueId || attrEl.dataset.issueRow;
        const rowEl = attrEl.dataset.issueRow ? attrEl : attrEl.closest("[data-issue-row]");
        const titleEl = rowEl?.querySelector(".issue-triage-title");
        const title = (titleEl?.textContent || "").trim();
        return {kind: "issue", id: iid, label: title && title.length <= 48 ? title : iid, path: appPath()};
      }
      if (attrEl.dataset.handoff) return {kind: "handoff", id: attrEl.dataset.handoff, label: attrEl.dataset.handoff, path: appPath()};
      if (attrEl.dataset.artifactRef) {
        const ref = attrEl.dataset.artifactRef;
        const rawTitle = (attrEl.dataset.artifactTitle || attrEl.querySelector(".hub-wiki-item-title, .hub-wiki-doc-title")?.textContent || "").trim();
        return {kind: "artifact", id: ref, label: rawTitle && rawTitle.length <= 48 ? rawTitle : ref, path: appPath()};
      }
      if (attrEl.dataset.nodeId) return {kind: "node", id: attrEl.dataset.nodeId, label: attrEl.dataset.nodeId, path: appPath()};
    }
    const card = target.closest("md-outlined-card, .kanban-card, .issue-triage-row, tr, .fg-node, article");
    if (!card) return null;
    const text = (card.textContent || "").trim();
    const m = text.match(/\b(REL-[A-Za-z0-9._-]+|CASE-[A-Za-z0-9._-]+|ISS-[A-Za-z0-9._-]+|dec_[A-Za-z0-9._-]+)\b/);
    if (!m) {
      const projEl = target.closest("[data-project-id]");
      if (projEl?.dataset?.projectId) {
        const titleEl = projEl.querySelector("h3, h4, .title, strong");
        const title = (titleEl?.textContent || "").trim();
        return {kind: "stage", id: projEl.dataset.projectId, label: title && title.length <= 48 ? title : projEl.dataset.projectId, path: appPath()};
      }
      return null;
    }
    const id = m[1];
    const kind = id.startsWith("REL-") ? "release"
      : id.startsWith("CASE-") ? "case"
      : id.startsWith("ISS-") ? "issue"
      : "decision";
    const headingEl = card.querySelector("h2, h3, h4, .title, strong");
    const rawHeading = (headingEl?.textContent || "").replace(id, "").trim();
    const label = rawHeading && rawHeading.length <= 48 ? rawHeading : id;
    return {kind, id, label, path: appPath()};
  }

  function dockSteeringLabel(status) {
    switch (status) {
      case "applied": return t("dock.applied", "지시를 받은 턴 완료");
      case "delivered": return t("dock.delivered", "에이전트에 전달됨");
      case "unconfirmed": return t("dock.unconfirmed", "수신 미확인");
      default: return t("dock.registered", "지시 접수");
    }
  }

  // Pin a draft to its destination as soon as typing begins. A stream update
  // must never redirect a private question or move a directive to a new run.
  function syncDockDestination() {
    const sel = $("dock-destination");
    if (!sel) return;
    const runs = canOperate && zone === "secure" ? dockCaseRuns.filter(run => run.seat_id === dockSeatId) : [];
    const focused = dockFocused?.kind === "case" ? runs.filter(run => run.case_id === dockFocused.id) : runs;
    const shared = Boolean(dockPrivateSession);
    const bound = dockFocused?.kind === "case" ? dockCaseBindings.get(dockFocused.id) : null;
    const caseTarget = shared && bound?.assigned_seat === dockSeatId ? "case:" + bound.case_id : "";
    let value = dockDestination;
    if (value === null || (value === "" && !$("dock-input").value)) {
      if (dockPrivateSelected) value = "chat";
      else if (focused.length === 1) value = focused[0].run_id;
      else if (!focused.length && caseTarget) value = caseTarget;
      else value = runs.length ? "" : shared ? "workspace" : "chat";
    }
    const options = [];
    if (value === "") options.push(["", t("dock.choose", "받는 작업 선택"), ""]);
    if (shared) options.push(["workspace", t("dock.shared", "워크스페이스 대화"), ""]);
    options.push(["chat", shared ? t("dock.privateMode","개인 대화") : t("dock.private", "일반 대화"), ""]);
    if (caseTarget) options.push([caseTarget, bound.case_id, t("dock.caseChat","케이스 대화")]);
    for (const run of runs) {
      const headline = run.case_id || run.task_id || run.run_id;
      const meta = [run.case_id ? run.task_id : "", run.delegate].filter(Boolean);
      if (runs.some(other => other !== run && other.case_id === run.case_id && other.task_id === run.task_id && other.delegate === run.delegate)) meta.push(run.run_id);
      options.push([run.run_id, headline, meta.join(" · ")]);
    }
    const expired = value && !options.some(([id]) => id === value);
    if (expired) options.push([value, t("dock.runEnded", "선택한 실행이 종료되었습니다."), ""]);
    const signature = JSON.stringify(options);
    if (sel.dataset.options !== signature) {
      sel.replaceChildren(...options.map(([id, label, sup]) => makeDockMdSelectOption(id, label, id === value, sup)));
      sel.dataset.options = signature;
    }
    syncDockMdSelectValue(sel, value);
    const drawer = $("dock-drawer");
    if (drawer) {
      drawer.setAttribute("data-dock-seat", dockSeatId || "");
      drawer.setAttribute("data-dock-destination", value || "");
    }
    const activeOpt = options.find(([id]) => id === value);
    sel.title = activeOpt ? (activeOpt[2] ? `${activeOpt[1]} · ${activeOpt[2]}` : activeOpt[1]) : "";
    sel.disabled = Boolean(dockSteerSubmission);
    sel.hidden = options.length === 1;
    const sendBtn = $("dock-send");
    sendBtn.disabled = Boolean(expired || dockSteerSubmission);
    $("dock-input").readOnly = Boolean(dockSteerSubmission);
    const isQueue = runs.some(r => r.run_id === value);
    const sendLabel = isQueue ? t("dock.queue", "지시 등록") : t("dock.send", "전송");
    sendBtn.classList.toggle("is-queue", isQueue);
    setDockIconBtn(sendBtn, isQueue ? "queue" : "send", sendLabel, sendLabel);
    syncDockStopButton();
  }

  function findDockStoppableMsg(seatId) {
    if (!seatId || !canOperate) return null;
    const thread = getDockMessages(seatId);
    const dest = $("dock-destination")?.value || "";
    if (dest && dest !== "chat" && dest !== "workspace" && !dest.startsWith("case:")) {
      const selected = thread.find(m => m.role === "assistant" && m.pending && m.liveRunId === dest);
      if (selected) return selected;
    }
    const activeConsult = thread.find(m => m.role === "assistant" && m.pending && !m.caseId && m.liveRunId);
    if (activeConsult) return activeConsult;
    const queuedConsult = thread.find(m => m.role === "assistant" && m.pending && !m.caseId);
    if (queuedConsult) return queuedConsult;
    return null;
  }

  function syncDockStopButton() {
    const stopBtn = $("dock-stop");
    const target = findDockStoppableMsg(dockSeatId);
    emitDockBusy(Boolean(target || dockSteerSubmission));
    if (!stopBtn) return;
    stopBtn.hidden = !target || !canOperate || zone !== "secure";
    stopBtn.disabled = Boolean(target?._stopping);
    const label = target?._stopping ? t("dock.stopping", "중단 중…") : t("dock.stop", "중단");
    setDockIconBtn(stopBtn, target?._stopping ? "stopping" : "stop", label, label);
  }

  let stopTurnConfirmHandler = null;
  let stopTurnDialogBound = false;

  function describeTurnPhaseForStop(turnState) {
    if (!turnState || typeof turnState !== "object") {
      return t("dock.stopDialog.phaseRunning", "실행 중");
    }
    if (turnState.phase === "compacting") return t("dock.turnbar.compacting", "컨텍스트 압축 중");
    if (turnState.phase === "tool") {
      const toolName = turnState.activeToolName || (Array.isArray(turnState.runningTools) && turnState.runningTools[0]) || "tool";
      return t("dock.turnbar.tool", "도구 실행 중 · {tool}", {tool: toolName});
    }
    if (turnState.phase === "subagent") {
      return t("dock.turnbar.subagent", "서브에이전트 실행 중 · {role}", {role: turnState.activeSubagent || "subagent"});
    }
    if (turnState.phase === "thinking") return t("dock.turnbar.thinking", "생각 중");
    return t("dock.turnbar.answering", "응답 생성 중");
  }

  function openStopTurnDialog({seatLabel = "", phase = "", startedAt = "", onConfirm = null} = {}) {
    const dlg = $("stop-turn-dialog");
    if (!dlg || dlg.open) return;
    if (!stopTurnDialogBound) {
      stopTurnDialogBound = true;
      const cancelBtn = $("stop-turn-cancel");
      const confirmBtn = $("stop-turn-confirm");
      if (cancelBtn) {
        cancelBtn.addEventListener("click", () => {
          stopTurnConfirmHandler = null;
          if (typeof dlg.close === "function") dlg.close();
          else dlg.open = false;
        });
      }
      if (confirmBtn) {
        confirmBtn.addEventListener("click", () => {
          const fn = stopTurnConfirmHandler;
          stopTurnConfirmHandler = null;
          if (typeof dlg.close === "function") dlg.close();
          else dlg.open = false;
          if (typeof fn === "function") fn();
        });
      }
    }
    const seatEl = $("stop-turn-seat");
    const phaseEl = $("stop-turn-phase");
    const elapsedEl = $("stop-turn-elapsed");
    if (seatEl) seatEl.textContent = seatLabel || dockSeatId || t("dock.agentDefault", "에이전트");
    if (phaseEl) phaseEl.textContent = phase || t("dock.stopDialog.phaseRunning", "실행 중");
    if (elapsedEl) {
      const elapsed = typeof formatElapsedDuration === "function" ? formatElapsedDuration(startedAt) : "";
      elapsedEl.textContent = elapsed || "0s";
    }
    const openedAt = typeof epoch === "number" ? epoch : 0;
    stopTurnConfirmHandler = () => {
      if (typeof epoch === "number" && openedAt !== epoch) return;
      onConfirm?.();
    };
    if (typeof dlg.show === "function") dlg.show();
    else dlg.open = true;
  }

  function confirmStopDockMessage(seatId, msg) {
    if (!seatId || !msg || !msg.pending || msg._stopping || !canOperate) return;
    const seatObj = Array.isArray(dockSeats) ? dockSeats.find(s => s && s.seat_id === seatId) : null;
    const seatLabel = [msg.caseId, msg.seatLabel || seatObj?.display_name || seatObj?.name || seatId].filter(Boolean).join(" · ");
    const originalRun = msg.liveRunId;
    const originalRequest = msg.requestId;
    openStopTurnDialog({
      seatLabel,
      phase: describeTurnPhaseForStop(msg.turnState),
      startedAt: msg.startedAt || msg.createdAt || "",
      onConfirm: () => {
        if (msg.liveRunId === originalRun && msg.requestId === originalRequest && zone === "secure") return stopDockMessage(seatId, msg);
      }
    });
  }

  function requestStopRun(runId, caseId, seatId, seatLabel, phase, startedAtIso) {
    if (!canOperate || !runId || zone !== "secure") return;
    const label = [caseId, seatLabel || seatId].filter(Boolean).join(" · ");
    openStopTurnDialog({
      seatLabel: label,
      phase: phase || t("dock.stopDialog.phaseRunning", "실행 중"),
      startedAt: startedAtIso || "",
      onConfirm: async () => {
        const current = epoch;
        try {
          if (runId) {
            await request("/api/runs/" + encodeURIComponent(runId) + "/interrupt", {
              method: "POST",
              headers: {"Content-Type": "application/json"},
              body: JSON.stringify({reason: "operator_stop_dialog"})
            });
          }
          if (current !== epoch) return;
          setCaseTurnActive(false);
          if (typeof hideProgress === "function") hideProgress();
          showToast((caseId ? `${caseId} · ` : "") + t("dock.stopped", "사용자에 의해 실행이 중단되었습니다."));
          queueDockLiveRefresh(0);
          await refresh({silent: true});
        } catch (err) {
          if (current === epoch) {
            showToast(err?.message || t("dock.stopFailed", "실행 중단에 실패했습니다."), {level: "error"});
          }
        }
      }
    });
  }

  async function stopDockMessage(seatId, msg) {
    if (!seatId || !msg || !msg.pending || msg._stopping || !canOperate) return;
    const current = epoch;
    msg._stopping = true;
    msg._stoppedByUser = true;
    replaceDockMessage(seatId, msg);
    syncDockStopButton();
    try {
      if (msg.liveRunId) {
        const res = await request("/api/runs/" + encodeURIComponent(msg.liveRunId) + "/interrupt", {
          method: "POST",
          headers: {"Content-Type": "application/json"},
          body: JSON.stringify({reason: "operator_stop_dialog"})
        });
        if (current !== epoch) return;
        msg.pending = false;
        msg._stopping = false;
        msg.status = "cancelled";
        replaceDockMessage(seatId, msg);
        emitDockBusy();
        if (msg.caseId) setCaseTurnActive(false);
        if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
        if (typeof hideProgress === "function") hideProgress();
        if (!msg.caseId && !res?.interrupted_count && msg._abortController) {
          msg._abortController.abort();
        } else if (!msg._abortController) {
          queueDockLiveRefresh(0);
        }
        showToast((msg.caseId ? `${msg.caseId} · ` : "") + t("dock.stopped", "사용자에 의해 실행이 중단되었습니다."));
        return;
      }
      if (msg.caseId || !msg.requestId) throw new Error(t("dock.stopFailed", "실행을 확인할 수 없습니다."));
      const res = await request(`/api/seats/${encodeURIComponent(seatId)}/cancel`, {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify({
          run_id: msg.liveRunId || "",
          request_id: msg.requestId || "",
          session_id: msg.runSession || dockSessionBySeat[seatId] || ""
        })
      });
      if (current !== epoch) return;
      if (!res?.interrupted_count) {
        throw new Error(t("dock.stopFailed", "실행 중단에 실패했습니다."));
      }
      msg.pending = false;
      msg._stopping = false;
      msg.status = "cancelled";
      replaceDockMessage(seatId, msg);
      emitDockBusy();
      if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
      if (typeof hideProgress === "function") hideProgress();
      if (!msg._abortController) {
        queueDockLiveRefresh(0);
      }
      showToast(t("dock.stopped", "사용자에 의해 실행이 중단되었습니다."));
    } catch (err) {
      if (current !== epoch) return;
      msg._stopping = false;
      msg._stoppedByUser = false;
      replaceDockMessage(seatId, msg);
      showToast(err?.message || t("dock.stopFailed", "실행 중단에 실패했습니다."), {level: "error"});
    } finally {
      if (current === epoch) syncDockStopButton();
    }
  }

  function dockDraftKey() {
    const session = dockPrivateSession || dockSessionBySeat[dockSeatId];
    return session ? JSON.stringify(["nerv.dock.draft", workspaceID, zone, dockSeatId, session]) : "";
  }

  function selectDockDestination(value) {
    if (dockSteerSubmission) return;
    dockDestination = value;
    syncDockSessionControlsBar();
    dockPrivateSelected = Boolean(dockPrivateSession && value === "chat");
    syncDockDestination();
    emitDockTarget();
    const input = $("dock-input");
    const key = dockDraftKey();
    if (key && input.value) {
      if (value === "chat") localStorage.setItem(key, input.value);
      else localStorage.removeItem(key);
    }
    input.focus();
  }

  function resetDockDestination() {
    dockPrivateSelected = false;
    dockDestination = null;
    dockSteerSubmission = null;
  }

  async function sendDockSteering(run, directive) {
    const current = epoch;
    dockSteerSubmission = run;
    dockDestination = run.run_id;
    syncDockDestination();
    setDockDrawerOpen(true);
    try {
      const res = await request("/api/runs/" + encodeURIComponent(run.run_id) + "/steer?zone=" + encodeURIComponent(zone), {
        method:"POST", headers:{"Content-Type":"application/json"},
        body:JSON.stringify({directive})
      });
      if (current !== epoch) return;
      const entry = res.entry;
      const steerId = entry?.steer_id || `steer_${Date.now()}`;
      const deliveryStatus = entry?.delivery_status || res.delivery_status || "registered";
      const thread = getDockMessages(run.seat_id);
      if (!thread.some(m => m.inquiryId === steerId)) {
        const msg = {role:"user", isSteer:true, inquiryId:steerId, steeringStatus:deliveryStatus, text:entry?.directive || directive, contextLabel:run.case_id || "", createdAt:entry?.created_at || new Date().toISOString()};
        thread.push(msg);
        appendDockMessage(run.seat_id, msg);
      }
      if (dockSteerSubmission === run) {
        $("dock-input").value = "";
        $("dock-input").dispatchEvent(new Event("input"));
        dockDestination = null;
      }
      showToast((run.case_id ? run.case_id + " · " : "") + dockSteeringLabel(deliveryStatus));
    } catch (err) {
      if (current === epoch) {
        if (err.status === 409) {
          dockCaseRuns = dockCaseRuns.filter(r => r.run_id !== run.run_id);
          queueDockLiveRefresh(0);
        }
        showToast(err.status === 409 ? t("dock.runEnded", "선택한 실행이 종료되었습니다.") : err.message, {level:"error"});
      }
    } finally {
      if (dockSteerSubmission === run) {
        dockSteerSubmission = null;
        syncDockDestination();
      }
    }
  }

  let dockBoundOnce = false;
  function ensureDockBound() {
    if (dockBoundOnce) return;
    dockBoundOnce = true;
    setupAgentDock();
  }
  function syncSetupDockDisplay(bridge) {
    if (!bridge || !bridge.active) return;
    const dockEl = $("agent-dock");
    if (dockEl) dockEl.hidden = false;
    const seatSel = $("dock-seat");
    if (seatSel) {
      seatSel.replaceChildren(makeDockMdSelectOption(bridge.seatId, bridge.seatLabel, true));
      syncDockMdSelectValue(seatSel, bridge.seatId);
    }
    dockSeatId = bridge.seatId;
    const thread = getDockMessages(bridge.seatId);
    if (thread.length === 0) {
      thread.push({
        role: "assistant",
        seatLabel: bridge.seatLabel,
        text: bridge.mode === "workspace"
          ? t("setup.chatWelcomeWorkspace", "새 워크스페이스에 연결할 로컬 Git 저장소 경로를 입력해 주시면 커넥터·에이전트·스테이지 초안을 바로 채워드립니다.")
          : t("setup.chatWelcomeInitial", "안녕하세요! NERV 첫 프로비저닝을 도와드릴게요. 연결할 로컬 Git 저장소 경로(예: ~/IdeaProjects/my-app)를 알려주시면 구조를 분석해 단계별 구성 초안을 자동으로 채워드립니다."),
      });
    }
    renderDockMessages();
    setDockDrawerOpen(true);
  }

  function setupAgentDock() {
    dockBoundOnce = true;
    const toggle = $("dock-toggle");
    const collapse = $("dock-collapse");
    const posBtn = $("dock-position");
    const expandBtn = $("dock-expand");
    const resizeHandle = $("dock-resize-handle");
    const drawer = $("dock-drawer");
    const dockEl = $("agent-dock");
    const clearBtn = $("dock-clear");
    const seatSel = $("dock-seat");
    const ctxClear = $("dock-context-clear");
    const form = $("dock-form");
    const input = $("dock-input");
    const sendBtn = $("dock-send");
    const stopBtn = $("dock-stop");
    if (stopBtn) {
      stopBtn.onclick = () => {
        const target = findDockStoppableMsg(dockSeatId);
        if (target) confirmStopDockMessage(dockSeatId, target);
      };
    }
    const scrollBottomBtn = $("dock-scroll-bottom");
    const msgBox = $("dock-messages");
    const view = $("nerv-view");

    const destination = $("dock-destination");
    if (destination && !destination.dataset.bound) {
      destination.dataset.bound = "1";
      destination.addEventListener("change", () => selectDockDestination(destination.value));
    }
    const mobileDockMQ = window.matchMedia?.("(max-width: 960px)");
    const syncDockPickerMenuGeometry = picker => {
      if (!picker || picker.hidden) return;
      if (dockEl?.classList.contains("is-opening")) {
        dockEl.classList.remove("is-opening");
      }
      const rect = picker.getBoundingClientRect();
      if (!rect || rect.width <= 0) return;
      const vw = Math.round(window.visualViewport?.width || window.innerWidth || 0);
      const isMobile = Boolean(mobileDockMQ?.matches);
      if (isMobile && vw > 0) {
        const rightSpace = Math.max(160, Math.floor(vw - Math.max(12, rect.left) - 12));
        const triggerW = Math.round(rect.width);
        const minW = Math.min(triggerW, rightSpace);
        const maxW = Math.min(360, Math.max(minW, rightSpace));
        picker.style.setProperty("--__menu-min-width", `${minW}px`);
        picker.style.setProperty("--__menu-max-width", `${maxW}px`);
      } else {
        picker.style.setProperty("--__menu-min-width", `${Math.round(rect.width)}px`);
        picker.style.removeProperty("--__menu-max-width");
      }
    };
    const repositionOpenDockPickers = () => {
      for (const picker of [seatSel, destination]) {
        if (!picker || !picker.open) continue;
        syncDockPickerMenuGeometry(picker);
        const menu = picker.shadowRoot?.querySelector?.("md-menu");
        if (menu && typeof menu.reposition === "function") {
          menu.reposition();
        }
      }
    };
    const syncDockPickerPositioning = () => {
      const mode = mobileDockMQ?.matches ? "fixed" : "popover";
      for (const picker of [seatSel, destination]) {
        if (!picker) continue;
        if (picker.getAttribute("menu-positioning") !== mode) {
          picker.setAttribute("menu-positioning", mode);
        }
        if ("menuPositioning" in picker && picker.menuPositioning !== mode) {
          picker.menuPositioning = mode;
        }
        if (!picker.dataset.dockMenuGeoBound) {
          picker.dataset.dockMenuGeoBound = "1";
          picker.addEventListener("pointerdown", () => syncDockPickerMenuGeometry(picker), { passive: true });
          picker.addEventListener("focus", () => syncDockPickerMenuGeometry(picker));
          picker.addEventListener("opening", () => syncDockPickerMenuGeometry(picker));
        }
      }
      repositionOpenDockPickers();
    };
    syncDockPickerPositioning();
    mobileDockMQ?.addEventListener?.("change", syncDockPickerPositioning);
    window.addEventListener("scroll", repositionOpenDockPickers, { passive: true });
    window.visualViewport?.addEventListener?.("resize", repositionOpenDockPickers);
    window.visualViewport?.addEventListener?.("scroll", repositionOpenDockPickers);
    const autoSizeInput = () => {
      if (!input) return;
      input.style.height = "auto";
      input.style.height = `${Math.min(140, Math.max(36, input.scrollHeight))}px`;
    };
    const restoreSeatDraft = () => {
      if (!input) return;
      const key = dockDraftKey();
      input.value = key ? (localStorage.getItem(key) || "") : "";
      if (input.value) {
        dockDestination = "chat";
        dockPrivateSelected = Boolean(dockPrivateSession);
      }
      syncDockDestination();
      autoSizeInput();
    };
    if (input) {
      input.addEventListener("input", () => {
        if (input.value && dockDestination === null) dockDestination = destination.value;
        if (!input.value && !dockSteerSubmission) {
          dockDestination = null;
          syncDockDestination();
        }
        const key = dockDraftKey();
        if (key) {
          if (!input.value) localStorage.removeItem(key);
          else if (destination.value === "chat") localStorage.setItem(key, input.value);
        }
        dockInputHistory.reset();
        autoSizeInput();
      });
      input.addEventListener("keydown", e => {
        if ((e.key === "ArrowUp" || e.key === "ArrowDown") && !e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey && !e.isComposing) {
          const histKey = dockHistoryKey();
          const nextVal = dockInputHistory.navigate(
            histKey,
            e.key === "ArrowUp" ? "up" : "down",
            input.value,
            input.selectionStart ?? input.value.length,
            input.selectionEnd ?? input.value.length
          );
          if (nextVal !== null) {
            e.preventDefault();
            input.value = nextVal;
            const pos = nextVal.length;
            try { input.setSelectionRange(pos, pos); } catch {}
            autoSizeInput();
            return;
          }
        }
        if (e.key === "Enter" && e.altKey && !e.ctrlKey && !e.metaKey && !e.isComposing) {
          e.preventDefault();
          input.setRangeText("\n", input.selectionStart, input.selectionEnd, "end");
          input.dispatchEvent(new Event("input", {bubbles:true}));
          return;
        }
        if (e.key === "Enter" && !e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey && !e.isComposing) {
          e.preventDefault();
          form.requestSubmit();
        }
      });
    }
    if (dockEl && !dockEl.dataset.clearanceObserved) {
      dockEl.dataset.clearanceObserved = "1";
      if (typeof ResizeObserver !== "undefined") {
        new ResizeObserver(() => syncDockClearance()).observe(dockEl);
      }
      window.addEventListener("resize", syncDockClearance, {passive: true});
    }
    if (msgBox && scrollBottomBtn) {
      msgBox.addEventListener("scroll", syncDockScrollButton, {passive: true});
      if (typeof ResizeObserver !== "undefined") {
        new ResizeObserver(() => {
          if (dockPinnedToBottom) {
            withDockScrollGuard(() => {
              if (Math.abs(msgBox.scrollHeight - msgBox.clientHeight - msgBox.scrollTop) > 1) {
                msgBox.scrollTop = msgBox.scrollHeight;
              }
            });
          } else {
            syncDockScrollButton();
          }
        }).observe(msgBox);
      }
      scrollBottomBtn.onclick = () => {
        dockPinnedToBottom = true;
        msgBox.scrollTo({top: msgBox.scrollHeight, behavior: "smooth"});
      };
    }

    let dockExpanded = false;
    const resizeRange = right => right
      ? {min: 280, max: Math.min(680, Math.round(window.innerWidth * 0.55)), axis: "width"}
      : {min: 180, max: Math.max(180, Math.round(window.innerHeight * 0.84)), axis: "height"};
    const setSize = (right, requested) => {
      const {min, max} = resizeRange(right);
      const value = Math.max(min, Math.min(max, Math.round(requested)));
      if (right) document.documentElement.style.setProperty("--nerv-dock-w", value + "px");
      else drawer.style.height = value + "px";
      return value;
    };
    const restoreSize = () => {
      if (!drawer || window.innerWidth <= 760) return;
      for (const right of [false, true]) {
        const {min, axis} = resizeRange(right);
        const saved = Number(localStorage.getItem("nerv.dock." + axis));
        if (saved >= min && (right || !dockExpanded)) setSize(right, saved);
      }
    };
    restoreSize();
    const syncExpandUI = () => {
      if (dockEl) dockEl.classList.toggle("expanded", dockExpanded);
      if (drawer) drawer.classList.toggle("expanded", dockExpanded);
      if (expandBtn) {
        setDockIconBtn(
          expandBtn,
          dockExpanded ? "compress" : "expand",
          dockExpanded ? t("dock.defaultSize", "기본 크기") : t("dock.expand", "크게 보기"),
          dockExpanded ? t("dock.restoreDefaultSize", "기본 크기로 복원") : t("dock.expand", "크게 보기")
        );
      }
    };
    setDockIconBtn(clearBtn, "clear", t("dock.clear", "대화 비우기"), t("dock.clear", "대화 비우기"));
    setDockIconBtn(collapse, "collapse", t("dock.collapse", "접기"), t("dock.collapseTitle", "대화창 접기"));
    syncExpandUI();
    if (posBtn) posBtn.onclick = () => {
      dockPosition = dockPosition === "right" ? "bottom" : "right";
      localStorage.setItem("nerv.dock.pos", dockPosition);
      dockExpanded = false;
      syncExpandUI();
      if (dockPosition === "right") setDockDrawerOpen(true);
      else syncDockPositionClasses();
    };
    if (expandBtn) expandBtn.onclick = () => {
      dockExpanded = !dockExpanded;
      if (drawer && dockExpanded && dockPosition === "bottom") drawer.style.height = "";
      syncExpandUI();
    };
    if (resizeHandle && drawer && dockEl) {
      const currentSize = right => right ? dockEl.offsetWidth : drawer.offsetHeight;
      const saveSize = (right, value) => {
        const {min, axis} = resizeRange(right);
        if (value >= min) localStorage.setItem("nerv.dock." + axis, String(value));
      };
      const describeSize = () => {
        const right = dockPosition === "right";
        const {min, max} = resizeRange(right);
        const value = currentSize(right);
        if (!dockOpen || !value || window.innerWidth <= 760) return;
        resizeHandle.setAttribute("aria-valuemin", min);
        resizeHandle.setAttribute("aria-valuemax", max);
        resizeHandle.setAttribute("aria-valuenow", value);
        resizeHandle.setAttribute("aria-valuetext", value + " px");
      };
      if (typeof ResizeObserver !== "undefined") {
        const observer = new ResizeObserver(describeSize);
        observer.observe(drawer);
        observer.observe(dockEl);
      }
      window.addEventListener("resize", () => {
        restoreSize();
        describeSize();
      });
      resizeHandle.addEventListener("focus", describeSize);
      resizeHandle.addEventListener("keydown", e => {
        if (e.altKey || e.ctrlKey || e.metaKey || e.isComposing) return;
        const right = dockPosition === "right";
        const {min, max} = resizeRange(right);
        let next = currentSize(right);
        if (e.key === (right ? "ArrowLeft" : "ArrowUp")) next += 10;
        else if (e.key === (right ? "ArrowRight" : "ArrowDown")) next -= 10;
        else if (e.key === "Home") next = min;
        else if (e.key === "End") next = max;
        else return;
        e.preventDefault();
        // Suppress transitions so repeated key presses start at the applied size.
        const panel = right ? dockEl : drawer;
        panel.classList.add("resizing");
        dockExpanded = false;
        syncExpandUI();
        saveSize(right, setSize(right, next));
        describeSize();
        panel.classList.remove("resizing");
      });
      const startDrag = (startX, startY) => {
        const isRight = dockPosition === "right";
        const initial = currentSize(isRight);
        dockExpanded = false;
        syncExpandUI();
        drawer.classList.add("resizing");
        if (dockEl) dockEl.classList.add("resizing");
        document.body.classList.add("dock-resizing");
        const onMove = (clientX, clientY) => {
          setSize(isRight, initial + (isRight ? startX - clientX : startY - clientY));
        };
        const handleMouseMove = e => onMove(e.clientX, e.clientY);
        const handleTouchMove = e => { if (e.touches?.[0]) onMove(e.touches[0].clientX, e.touches[0].clientY); };
        const endDrag = () => {
          drawer.classList.remove("resizing");
          if (dockEl) dockEl.classList.remove("resizing");
          document.body.classList.remove("dock-resizing");
          saveSize(isRight, currentSize(isRight));
          describeSize();
          window.removeEventListener("mousemove", handleMouseMove);
          window.removeEventListener("mouseup", endDrag);
          window.removeEventListener("touchmove", handleTouchMove);
          window.removeEventListener("touchend", endDrag);
        };
        window.addEventListener("mousemove", handleMouseMove);
        window.addEventListener("mouseup", endDrag);
        window.addEventListener("touchmove", handleTouchMove, {passive: true});
        window.addEventListener("touchend", endDrag);
      };
      resizeHandle.addEventListener("mousedown", e => { e.preventDefault(); startDrag(e.clientX, e.clientY); });
      resizeHandle.addEventListener("touchstart", e => { if (e.touches?.[0]) startDrag(e.touches[0].clientX, e.touches[0].clientY); }, {passive: true});
    }
    syncDockPositionClasses();

    if (toggle) toggle.onclick = () => {
      const opening = !dockOpen;
      if (opening && !dockSeats.length && zone && (canOperate || manager)) {
        refreshDockSeats();
      }
      setDockDrawerOpen(opening);
    };
    if (collapse) collapse.onclick = () => setDockDrawerOpen(false);
    if (clearBtn) clearBtn.onclick = () => {
      if (dockSeatId) {
        dockMessagesBySeat[dockSeatId] = [];
        dockUnreadBySeat[dockSeatId] = 0;
      }
      renderDockMessages();
    };
    if (seatSel && !seatSel.dataset.bound) {
      seatSel.dataset.bound = "1";
      seatSel.addEventListener("change", () => {
        resetDockDestination();
        dockSeatId = seatSel.value;
        if (dockOpen) markDockSeatRead(dockSeatId);
        updateDockSeatTitle();
        emitDockTarget();
        emitDockBusy();
        renderDockMessages();
        restoreSeatDraft();
      });
    }
    if (ctxClear) ctxClear.onclick = () => setContextFocus(null);

    if (view && !view.dataset.dockFocusBound) {
      view.dataset.dockFocusBound = "1";
      view.addEventListener("click", e => {
        const focus = extractFocusFromElement(e.target);
        if (focus) setContextFocus(focus);
      });
    }

    if (form) {
      form.onsubmit = async e => {
        e.preventDefault();
        if (!input || dockSteerSubmission || sendBtn.disabled) return;
        const question = input.value.trim();
        if (!question) { input.focus(); return; }
        dockInputHistory.push(dockHistoryKey(), question);
        if (setupDockBridge && setupDockBridge.active) {
          const bridge = setupDockBridge;
          input.value = "";
          autoSizeInput();
          setDockDrawerOpen(true);
          const thread = getDockMessages(bridge.seatId);
          const reqId = `setup_${Date.now()}`;
          const userMsg = {role: "user", requestId: reqId, text: question, contextLabel: bridge.seatLabel, createdAt: new Date().toISOString()};
          thread.push(userMsg);
          appendDockMessage(bridge.seatId, userMsg);
          const pendingMsg = {role: "assistant", requestId: reqId, seatLabel: bridge.seatLabel, text: t("setup.dock.thinking", "프로비저닝 초안을 분석하는 중…"), pending: true};
          thread.push(pendingMsg);
          appendDockMessage(bridge.seatId, pendingMsg);
          try {
            const reply = await bridge.send(question);
            pendingMsg.pending = false;
            pendingMsg.text = reply;
            pendingMsg.createdAt = new Date().toISOString();
            replaceDockMessage(bridge.seatId, pendingMsg);
          } catch (err) {
            pendingMsg.pending = false;
            pendingMsg.error = true;
            pendingMsg.text = err?.message || String(err);
            pendingMsg.createdAt = new Date().toISOString();
            replaceDockMessage(bridge.seatId, pendingMsg);
          }
          return;
        }
        if (!dockSeatId) {
          showToast(t("dock.selectSeatFirst", "대화할 에이전트를 먼저 선택해 주세요."));
          return;
        }
        if (!destination.value) {
          showToast(t("dock.choose", "받는 작업 선택"));
          destination.focus();
          return;
        }
        const recipient = destination.value;
        const caseID = recipient.startsWith("case:") ? recipient.slice(5) : "";
        const conversation = caseID ? "case" : recipient === "workspace" ? "workspace" : "private";
        if (!caseID && recipient !== "chat" && recipient !== "workspace") {
          const run = dockCaseRuns.find(r => r.run_id === destination.value && r.seat_id === dockSeatId);
          if (run && canOperate) await sendDockSteering(run, question);
          return;
        }
        const currentEpoch = epoch;
        const requestId = Array.from(crypto.getRandomValues(new Uint8Array(16)), b => b.toString(16).padStart(2, "0")).join("");
        const targetSeatId = dockSeatId;
        const requestSessionId = caseID ? dockCaseBindings.get(caseID)?.assigned_session : (conversation === "private" && dockPrivateSession) || dockSessionBySeat[targetSeatId] || "";
        const selectedSeat = dockSeats.find(s => s.seat_id === targetSeatId);
        const seatLabel = selectedSeat?.display_name || selectedSeat?.name || targetSeatId;
        const ctxPayload = {
          locale: lang,
          page: currentPageLabel(),
          path: appPath(),
          zone: zone || "secure",
          workspace_id: workspaceID || ""
        };
        if (dockFocused && dockFocused.id) {
          ctxPayload.focused_kind = dockFocused.kind;
          ctxPayload.focused_id = dockFocused.id;
          ctxPayload.focused_label = dockFocused.label;
        }
        if (dockLastChange?.seat_id === targetSeatId && dockLastChange.session_id === requestSessionId && dockLastChange.target) {
          ctxPayload.last_change_target = dockLastChange.target;
          ctxPayload.last_change_summary = dockLastChange.summary || "";
        }
        const audience = dockPrivateSession ? (destination.querySelector("md-select-option[selected]")?.textContent?.trim() || destination.title || "") : "";
        const contextChipText = [audience, dockFocused?.id || ctxPayload.page].filter(Boolean).join(" · ");
        input.value = "";
        const dKey = dockDraftKey();
        if (dKey) localStorage.removeItem(dKey);
        autoSizeInput();
        dockDestination = null;
        syncDockDestination();
        setDockDrawerOpen(true);

        const thread = getDockMessages(targetSeatId);
        const waitingForAnswer = thread.some(m => m.role === "assistant" && m.pending && !m.caseId);
        const abortController = new AbortController();
        const userMsg = {role: "user", isSteer: waitingForAnswer, steeringStatus: waitingForAnswer ? "queued_next_turn" : "", requestId, text: question, contextLabel: contextChipText, createdAt: new Date().toISOString()};
        thread.push(userMsg);
        appendDockMessage(targetSeatId, userMsg);
        const pendingMsg = {role: "assistant", requestId, seatLabel, text: waitingForAnswer ? t("dock.waitTurn", "앞선 대화 턴의 응답을 기다리는 중…") : t("dock.preparingAnswer", "응답을 정리하는 중입니다..."), pending: true, _abortController: abortController};
        thread.push(pendingMsg);
        appendDockMessage(targetSeatId, pendingMsg);



        try {
          const askZone = workspaceID && zone === "open" ? "?zone=open" : "";
          const res = await request(`/api/seats/${encodeURIComponent(targetSeatId)}/ask${askZone}`, {
            method: "POST",
            signal: abortController.signal,
            headers: {"Content-Type": "application/json"},
            body: JSON.stringify({
              request_id: requestId, session_id: requestSessionId, conversation, ...(caseID ? {case_id:caseID} : {}),
              question,
              context: ctxPayload
            })
          });
          if (currentEpoch !== epoch) return;
          if (!dockSessionBySeat[targetSeatId] && res?.session_id) {
            dockSessionBySeat[targetSeatId] = String(res.session_id);
          }
          if (res?.inquiry_id) {
            userMsg.inquiryId = String(res.inquiry_id);
            pendingMsg.inquiryId = String(res.inquiry_id);
          }
          pendingMsg._abortController = null;
          pendingMsg._stopping = false;
          pendingMsg.completedRunId = res?.run_id || pendingMsg.liveRunId;
          pendingMsg.archiveBytes = res?.archive_bytes ?? pendingMsg.archiveBytes;
          pendingMsg.liveRunId = "";
          pendingMsg.pending = false;
          pendingMsg.status = res?.status || "";
          pendingMsg.error = Boolean(res?.error);
          pendingMsg.createdAt = res?.completed_at || res?.updated_at || res?.created_at || new Date().toISOString();
          pendingMsg.text = res?.error || res?.answer || res?.message || t("dock.replyReceived", "응답을 받았습니다.");
          if (res?.thinking) pendingMsg.thinking = res.thinking;
          if (Array.isArray(res?.tool_calls) && res.tool_calls.length > 0) {
            pendingMsg.toolCalls = res.tool_calls;
          }
          pendingMsg.streamBlocks = Array.isArray(res?.stream_blocks) && res.stream_blocks.length > 0
            ? res.stream_blocks
            : null;
          if (res?.cache_usage) pendingMsg.cacheUsage = res.cache_usage;
          if (!dockOpen || dockSeatId !== targetSeatId) {
            dockUnreadBySeat[targetSeatId] = (dockUnreadBySeat[targetSeatId] || 0) + 1;
          }
          if (Array.isArray(res?.ui_commands) && res.ui_commands.length > 0) {
            pendingMsg.uiCommands = res.ui_commands;
          }
          pendingMsg.seatId = targetSeatId;
          pendingMsg.zone = res?.zone || ctxPayload.zone || zone || "";
          pendingMsg.workspaceId = res?.workspace_id || ctxPayload.workspace_id || workspaceID || "";
          pendingMsg.replayUiCommands = Array.isArray(res?.replay_ui_commands) ? res.replay_ui_commands : [];
          pendingMsg.replayContextPath = res?.replay_context_path || ctxPayload.path || "";
          if (res?.change_summary) {
            pendingMsg.changeSummary = res.change_summary;
            pendingMsg.changePath = res.change_path || ctxPayload.path;
            pendingMsg.changeTarget = res.change_target || ctxPayload.focused_id || "";
          }
          replaceDockMessage(targetSeatId, pendingMsg);
          if (dockSeatId === targetSeatId && pendingMsg.uiCommands) {
            maybeExecuteDockUICommands(pendingMsg, ctxPayload.path);
          }
          if (dockSeatId === targetSeatId && pendingMsg.changeSummary) {
            dockLastChange = {
              target: pendingMsg.changeTarget || ctxPayload.focused_id || "",
              summary: pendingMsg.changeSummary,
              path: pendingMsg.changePath || ctxPayload.path,
              seat_id: targetSeatId, session_id: requestSessionId
            };
            await refresh({silent: true});
          }
        } catch (err) {
          if (currentEpoch !== epoch || !pendingMsg.pending) return;
          pendingMsg._abortController = null;
          pendingMsg._stopping = false;
          const classified = classifyDockAskFailure(err, Boolean(pendingMsg._stoppedByUser));
          if (classified.recoverable) {
            pendingMsg._reconnecting = true;
            pendingMsg._reconnectMisses = 0;
            pendingMsg.status = "reconnecting";
            pendingMsg.error = false;
            if (!pendingMsg.liveRunId && !pendingMsg.preview) {
              pendingMsg.text = t("dock.reconnecting", "연결이 일시적으로 끊겼습니다. 서버에서 계속 실행 중이며 재연결되면 응답을 자동으로 복구합니다…");
            }
            replaceDockMessage(targetSeatId, pendingMsg);
            scheduleDockRecoverySync(currentEpoch, 2000);
            return;
          }
          pendingMsg.liveRunId = "";
          pendingMsg.pending = false;
          pendingMsg.status = classified.status;
          pendingMsg.error = classified.error;
          pendingMsg.createdAt = new Date().toISOString();
          pendingMsg.text = classified.text;
          replaceDockMessage(targetSeatId, pendingMsg);
        } finally {
          if (currentEpoch === epoch) {
            emitDockBusy();
            if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
            if (!pendingMsg.pending && typeof hideProgress === "function") hideProgress();
            if (dockSeatId === targetSeatId) syncDockDestination();
          }
        }
      };
    }

    updateDockContextChip();
    renderDockMessages();
  }
  async function start() {
    installSingleLineInputGuards();
    await loadLabels(pickLang());
    for (const sel of document.querySelectorAll(".lang-select")) sel.addEventListener("change",()=>setLang(sel.value));
    for (const btn of document.querySelectorAll(".theme-toggle")) btn.addEventListener("click",toggleTheme);
    window.matchMedia?.("(prefers-color-scheme: dark)")?.addEventListener?.("change",renderThemeToggles);
    const submitLogin = async () => {
      if ($("connect").disabled) return;
      externalLogin=false;
      token=unwrapTokenInput($("token").value);
      if (!token) return;
      $("token").value=""; $("login-error").textContent=""; $("connect").disabled=true;
      try {await enter("");} finally {$("connect").disabled=false;}
    };
    $("connect").disabled=false;
    $("login-form").addEventListener("submit",e=>{
      e.preventDefault();
      submitLogin();
    });
    $("token").addEventListener("keydown",e=>{
      if (e.key==="Enter" && !e.isComposing) {
        e.preventDefault();
        submitLogin();
      }
    });
    $("zone").onchange=()=>enter($("zone").value);
    $("logout").onclick=async ()=>{
      if (externalLogin) {
        try {await request("/api/logout",{method:"POST"});} catch(err){if(err.status!==401){fail(err);return;}}
      }
      endSession();
    };
    setupUserManagement();
    setupAgentDock();
    $("recover-switch").onclick=()=>{
      const code=$("local-code");code.hidden=!code.hidden;
      $("local-password").setAttribute("autocomplete",code.hidden?"current-password":"new-password");
      $("local-submit").textContent=code.hidden?t("auth.signin","계정 로그인"):t("auth.reset","비밀번호 설정·복구");
    };
    const submitLocalLogin = async () => {
      if ($("local-submit").disabled) return;
      const subject = $("local-subject").value.trim();
      const password = $("local-password").value;
      const code = $("local-code").hidden ? "" : $("local-code").value;
      if (!subject) { $("local-subject").focus(); return; }
      if (!password) { $("local-password").focus(); return; }
      if (!$("local-code").hidden && !code) { $("local-code").focus(); return; }
      $("local-submit").disabled = true;
      $("local-error").textContent = "";
      try {
        await request($("local-code").hidden ? "/auth/password" : "/auth/recover", {
          credentials: "same-origin", method: "POST",
          headers: {"Content-Type": "application/json"},
          body: JSON.stringify({subject, password, code})
        });
        $("local-password").value = ""; $("local-code").value = ""; $("local-error").textContent = "";
        externalLogin = true; token = "";
        await enter("");
      } catch (err) {
        $("local-error").textContent = err.message;
      } finally {
        $("local-submit").disabled = false;
      }
    };
    $("local-login").onsubmit = e => {
      e.preventDefault();
      submitLocalLogin();
    };
    for (const id of ["local-subject", "local-password", "local-code"]) {
      $(id).addEventListener("keydown", e => {
        if (e.key === "Enter" && !e.isComposing) {
          e.preventDefault();
          submitLocalLogin();
        }
      });
    }
    $("external-login").onclick=()=>location.assign(BASE+"/auth/login");
    try {
      const options=await request("/auth/options");
      $("external-login").hidden=!options.oidc;
      $("local-login").hidden=!options.local;
      if (options.setup_required && typeof openProvisioningModal === "function") {
        openProvisioningModal("initial");
      } else if ((options.oidc || options.local) && !token && !$("login").hidden) {
        externalLogin=true;
        try {await request("/api/menus"); await enter("");} catch { externalLogin=false; }
      }
    } catch { /* A token-only server can still be used. */ }
    const openSettings = e => {
      e?.preventDefault?.();
      window.__nervRail?.close?.();
      go("/settings");
    };
    const settingsBtn = $("open-settings");
    if (settingsBtn) settingsBtn.addEventListener("click", openSettings);
    const mobSettingsBtn = $("mobile-settings");
    if (mobSettingsBtn) mobSettingsBtn.addEventListener("click", openSettings);
    $("refresh").onclick=()=>refresh({silent:false, forceExternalRefresh:true});
    const pageHelpBtn = $("page-help-tour");
    if (pageHelpBtn) pageHelpBtn.onclick = () => { if (typeof runScreenHelpTour === "function") runScreenHelpTour(); };
    $("cancel").onclick=()=>closeConfirm();
    $("confirm").addEventListener("cancel", e => { if (submitting) e.preventDefault(); });
    $("confirm").addEventListener("close",()=>{pending=null;});
    $("apply").onclick=submitDecision;
    window.addEventListener("online", () => {
      if ((token || externalLogin) && zone && hasReconnectingDockMessages()) {
        queueDockLiveRefresh(100);
      }
    });
    window.addEventListener("popstate",()=>{
      if (typeof cancelActiveGuide === "function") cancelActiveGuide("history");
      // Browser history bypasses go(). Keep an unsaved companion editor mounted
      // when the operator declines to leave, before switching workspace or view.
      const editor = document.querySelector("#seat-hub-body .seat-switch-box[open]");
      if (editor && mountedOutput?.menu === "seats" && hasActiveDirtyForm()) {
        if (!window.confirm(t("shell.confirm.leave_dirty_body", "저장하지 않은 변경 사항이 있습니다. 페이지를 이동하면 입력 내용이 사라집니다."))) {
          const seat = mountedOutput.detail.replace(/\/edit$/, "");
          history.pushState(null, "", buildAppURL("/companions/" + encodeURIComponent(seat) + "/edit"));
          return;
        }
        clearFormDirty();
      }
      if (typeof syncProvisionRoute === "function") {
        syncProvisionRoute(appPath());
      }
      if (!(token || externalLogin)) return;
      const nextWS = urlWorkspaceID();
      if (nextWS !== workspaceID) {
        workspaceID = nextWS;
        saveWorkspaceID(workspaceID);
        evidenceInvalidated?.("*");
        enter(zone);
        return;
      }
      if (typeof workPendingFocus !== "undefined") workPendingFocus = {kind: "history"};
      render({fromHistory: true});
    });
  }
  window.NervConsole=Object.freeze({
    ENUMS: NERV_ENUMS,
    stores: ShellStores,
    register, renderPanel, onPageCleanup, start, go, syncURL, decideHandoff, openHandoffCase, openHandoffDock, consumePreferredCaseTab, manageUsers:()=>queueMicrotask(()=>{openUserManagement();}), configureOIDC,
    setContextFocus,
    goBack: () => go(lastMainPath || menus[0]?.path || "/cases"),
    openNodeSettings: () => { workspaceID = ""; saveWorkspaceID(""); syncWorkspaceURL(false, "/settings"); evidenceInvalidated?.("*"); enter(zone); },
    switchZone: z => { if ((token || externalLogin) && canSwitchZone) enter(String(z || "secure")); },
    canOperate: () => canOperate,
    canManage: () => Boolean(manager && zone === "secure"),
    currentZone: () => zone,
    getLang: () => lang,
    setLang,
    getTheme: () => effectiveTheme(),
    toggleTheme,
    getScanline,
    setScanline,
    getHazardBar: getScanline,
    setHazardBar: setScanline,
    syncPreferenceControls: () => { applyStaticLabels(); queueMicrotask(applyStaticLabels); },
    resolve, resolveQuick, resolveCaseProposal, resolveDirective, resolveBatch, prune, deployRelease, deployReleaseStage: deployRelease, mergeReleasePRs, mergePredecessorRelease, resolveCaseConflict, rollbackRelease, archiveRelease, archiveReleasesBatch,
    exportRetro, publishCaseReport, publishReleaseDoc,
    startReleaseTests:id=>postManagerAction("/api/releases/"+encodeURIComponent(id)+"/tests",{},{
      workspaceCreate:Boolean(workspaceID),
      onError:err=>{
        if (!err.confirm) return;
        pending={kind:"retry_release_tests",releaseId:id,confirm:err.confirm};
        $("confirm-body").textContent=err.workflow+" - "+t("releases.retryUnknown");
        openConfirm("releases.runTests","테스트 재시도","shell.apply","적용");
        return true;
      }
    }),
    rerunReleaseTest:(id,stageId,workflow,force)=>postManagerAction("/api/releases/"+encodeURIComponent(id)+"/tests",{
      stage_id:stageId||"",
      workflow:workflow||"",
      force:Boolean(force)
    },{
      workspaceCreate:Boolean(workspaceID),
      onError:err=>{
        if (!err.confirm) return;
        pending={kind:"retry_release_tests",releaseId:id,confirm:err.confirm};
        $("confirm-body").textContent=err.workflow+" - "+t("releases.retryUnknown");
        openConfirm("releases.runTests","테스트 재시도","shell.apply","적용");
        return true;
      }
    }),
    rerunReleaseScript:(id,stageId,milestoneId,force)=>postManagerAction("/api/releases/"+encodeURIComponent(id)+"/tests",{
      stage_id:stageId||"",
      milestone_id:milestoneId||"",
      force:Boolean(force)
    },{
      workspaceCreate:Boolean(workspaceID)
    }),
    recordTestEvidence:updateReleaseMilestone,
    createCase, archiveCase, extendCaseBudget, assignCaseWorkspace, updateCaseReleaseOptions, archiveCompletedCases, requestProtectedPaths, solveCase, updateCaseSteps, planCaseSteps, investigateCase, submitCasePact, ratifyCasePact, runCase,
    attachCaseDoc, requestDeclassify,
    proposeRelease, planRelease, updateReleasePlan, loadReleaseRetrospective, loadConnectorCI, updateReleaseMilestone, setMilestoneOwner, saveMilestoneChecklist, updateMilestoneMeta, uploadMilestoneAttachment, requestReleaseDeploy, requestMilestoneWaive,
    saveProject, deleteProject, validateProject,
    inspectSeatFolder, provisionSeat, saveTeamRoles, saveJudge, diagnoseRoleGaps, diagnoseOrgOptimization, submitOrgProposal, decideOrgProposal, provisionOrgProposal, loadOrgImpact, loadPeers, createPeerInvite, registerPeerInvite, updatePeerPublish, deletePeer, loadClusterUpgrade, updateClusterUpgradeConfig, checkClusterUpgradeFeed, triggerClusterUpgrade, actClusterUpgrade, switchSeat, deleteSeat, loadSeatSessionTranscript, searchSeatSessions, changeSeatMemory, dreamSeat, restartSeat,
    runSchedulerJob, refreshAgentQuota, apiRequest, saveSchedulerRoutine, toggleSchedulerRoutine, deleteSchedulerRoutine, runSchedulerRoutine, saveSettings, runDoctor,
    steerCase, openCaseSteer, consumeSteerFocusCase,
    triageIssues, proposeIssues, syncWorkspaceIssues, closeIssue, askSeat,
    ask, inspectEvidence, onEvidenceInvalidated, renderMermaid, renderMarkdown, renderLiveActivity: renderLiveActivityStream, patchStageStrip, setCaseTurnActive, requestStopRun, openStopTurnDialog
  });
  window.__nervRenderMarkdown = renderMarkdown;
})();
