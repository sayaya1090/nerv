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
    if (typeof NervPackageLoader !== "undefined" && typeof NervPackageLoader.reloadLoadedFeatureI18n === "function") {
      await NervPackageLoader.reloadLoadedFeatureI18n(lang);
    }
    document.documentElement.lang = lang;
    applyStaticLabels();
    if (!zone && typeof syncDocumentTitle === "function") syncDocumentTitle({signedOut: true});
    emitPrefsState();
  }
  async function setLang(next) {
    if (!LOCALES.includes(next) || next === lang) { applyStaticLabels(); return; }
    try { localStorage.setItem("nerv.lang", next); } catch { /* storage blocked */ }
    await loadLabels(next);
    if (zone && typeof workspacePackages !== "undefined") await workspacePackages.sync();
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
    liveEvents.pipe(rx.filter(e => e && e.type === "capability.updated"))
      .subscribe(e => {
        etagCache.clear();
        if (typeof syncHostCapabilitiesManifest === "function") {
          syncHostCapabilitiesManifest({ force: true });
        }
        if (typeof NervSettingsCapabilities !== "undefined") {
          NervSettingsCapabilities.handleCapabilityUpdatedEvent(e.data || e);
        }
      });
  }

  // CASE-NERV-1288: Explicit bridge for lazy-loaded feature JS bundles (same-origin /packages/*)
  if (typeof window !== "undefined") {
    window.__nervPackageBridge = Object.freeze({
      request: (path, options) => request(path, options),
      t: (key, fallback, params) => t(key, fallback, params),
      showToast: (msg, opts) => (typeof showToast === "function" ? showToast(msg, opts) : undefined),
      getZone: () => zone,
      getWorkspaceId: () => workspaceID,
      getLang: () => lang
    });
  }

  let hostCapSyncKey = "";
  async function syncHostCapabilitiesManifest(opts = {}) {
    if (!zone || typeof NervExtensionRegistry === "undefined" || typeof NervExtensionRegistry.applyHostPackageManifest !== "function") return null;
    const key = `${zone}|${workspaceID || ""}`;
    if (!opts.force && hostCapSyncKey === key) return null;
    hostCapSyncKey = key;
    const qs = `?zone=${encodeURIComponent(zone)}` + (workspaceID ? `&workspace_id=${encodeURIComponent(workspaceID)}` : "");
    try {
      const data = await request("/api/capabilities" + qs, { skipEtag: Boolean(opts.force) });
      if (data && typeof data === "object" && Array.isArray(data.features)) {
        return NervExtensionRegistry.applyHostPackageManifest(data);
      }
    } catch (_) {
      // Legacy servers without /api/capabilities stay compatible via /api/menus manifest.
    }
    return null;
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
      err.reason_code = body.reason_code || "";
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
