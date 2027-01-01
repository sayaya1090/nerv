#!/usr/bin/env bash
# NERV out-of-band self-deploy & independent restart script.
#
# Runs strictly outside the NERV process tree (invoked by macOS launchd WatchPaths
# or Linux systemd --user .path unit) so restarting NERV never kills the updater.
#
# Usage:
#   scripts/nerv-self-deploy.sh check-recovery --bin-dir DIR
#   scripts/nerv-self-deploy.sh run [--dry-run]
#   scripts/nerv-self-deploy.sh --install [--state-dir DIR] [--service-label LABEL]
#   scripts/nerv-self-deploy.sh --uninstall [--state-dir DIR]
#   scripts/nerv-self-deploy.sh --status [--state-dir DIR]

set -euo pipefail

SELF_SCRIPT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/$(basename "${BASH_SOURCE[0]}")"
SELF_DEPLOY_DIR="${NERV_SELF_DEPLOY_DIR:-${NERV_STATE_DIR:-${HOME}/.nerv}/self-deploy}"
LAUNCHD_LABEL="${NERV_SELF_DEPLOY_LABEL:-dev.sayaya.nerv.self-deploy}"
LAUNCHD_PLIST="${HOME}/Library/LaunchAgents/${LAUNCHD_LABEL}.plist"
NERV_SERVICE_LABEL="${NERV_SERVICE_LABEL:-dev.sayaya.nerv}"
NERV_SYSTEMD_UNIT="${NERV_SYSTEMD_UNIT:-nerv.service}"
NERV_HEALTH_TIMEOUT="${NERV_HEALTH_TIMEOUT:-30}"
NERV_BIN_DIR="${NERV_BIN_DIR:-}"
NERV_HEALTH_URL_OPT="${NERV_HEALTH_URL:-}"
NERV_ENV_FILE="${NERV_ENV_FILE:-}"
BACKUP_SHA256=""
guard_pair() (
  # Scope the approved value to the guard. Never source web.env or pass it to builds.
  if [[ "$NERV_SERVICE_LABEL" == io.nerv.magi-nerv-web && "$(uname -s)" == Darwin ]]; then
    local pin
    pin="$(python3 -I "${SELF_SCRIPT%/*}/self_deploy_guard.py" wrapper-pin)" || return 1
    if [[ -n "$pin" ]]; then
      export NERV_LAUNCHD_WRAPPER_SHA256="$pin"
    fi
  fi
  python3 -I "${SELF_SCRIPT%/*}/self_deploy_guard.py" "$1" "$2" "$NERV_SERVICE_LABEL" "$NERV_SYSTEMD_UNIT" "$3" "$4" "$5"
)

CLEANUP_LOCK_DIR=""
CLEANUP_RUNNING_FILE=""

usage() {
  cat <<EOF
Usage:
  $(basename "$0") check-service --bin-dir DIR [--service-label LABEL] [--systemd-unit UNIT]
  $(basename "$0") prepare-baseline --bin-dir DIR [--service-label LABEL] [--systemd-unit UNIT]
    Writes a separate pre-deployment backup. Requires NERV_RELEASE_ID, NERV_CANDIDATE_SHA,
    NERV_INSTALLED_CLI_SHA256 and NERV_INSTALLED_WEB_SHA256 from trusted records.
  $(basename "$0") check-baseline --bin-dir DIR [--service-label LABEL] [--systemd-unit UNIT]
    Requires the same release and candidate plus NERV_BACKUP_MANIFEST_SHA256 from prepare-baseline.
  $(basename "$0") check-recovery --bin-dir DIR [--service-label LABEL] [--systemd-unit UNIT]
    Requires NERV_RELEASE_ID, NERV_CANDIDATE_SHA and NERV_BACKUP_MANIFEST_SHA256 from deployment evidence.
  $(basename "$0") run [--dry-run] [--state-dir DIR] [--service-label LABEL] [--systemd-unit UNIT] [--bin-dir DIR] [--health-url URL] [--env-file FILE]
  $(basename "$0") --install [--state-dir DIR] [--service-label LABEL] [--systemd-unit UNIT]
  $(basename "$0") --uninstall [--state-dir DIR]
  $(basename "$0") --status [--state-dir DIR]

Environment overrides:
  NERV_SELF_DEPLOY_DIR     Directory containing self-deploy.trigger.json & receipt (default: \${NERV_STATE_DIR:-~/.nerv}/self-deploy)
  NERV_SERVICE_LABEL       macOS launchd label of the NERV server (default: dev.sayaya.nerv)
  NERV_LAUNCHD_WRAPPER_SHA256  Trusted digest for io.nerv.magi-nerv-web run-foreground only
  NERV_ARCHIVE_LEGACY_BACKUP   Set to 1 for one approved deployment to archive unreceipted .prev files
  NERV_SYSTEMD_UNIT        Linux systemd --user unit of the NERV server (default: nerv.service)
  NERV_BIN_DIR             Directory holding installed nerv and nerv-web binaries (default: dirname of nerv binary or ~/.local/bin)
  NERV_HEALTH_URL          Healthcheck URL override (default: derived from --env-file or http://127.0.0.1:8080/healthz)
  NERV_ENV_FILE            Optional web.env file used to derive NERV_WEB_ADDR, TLS scheme, and NERV_WEB_BASE_PATH
  NERV_HEALTH_TIMEOUT      Seconds to wait for /healthz after restart (default: 30)
  NERV_SKIP_UI_BUILD       Set to 1 to always skip Gradle assembleConsole during build
  NERV_FORCE_UI_BUILD      Set to 1 to force Gradle assembleConsole even when clients/web/ui/ is unchanged
  NERV_BUILD_CMD           Optional custom build command (must produce BINARY_NEW and WEB_BINARY_NEW)
  NERV_RESTART_CMD         Optional custom restart command (overrides launchctl/systemctl)
EOF
  exit 1
}

json_field() {
  local file="$1"
  local key="$2"
  python3 -c '
import json, sys
try:
    with open(sys.argv[1], "r", encoding="utf-8") as f:
        data = json.load(f)
    val = data.get(sys.argv[2], "")
    print("" if val is None else str(val))
except Exception:
    print("")
' "$file" "$key"
}

write_receipt() {
  local receipt_file="$1"
  local trigger_id="$2"
  local release_id="$3"
  local milestone_id="$4"
  local version="$5"
  local sha="$6"
  local status="$7"
  local rolled_back="$8"
  local err_msg="$9"
  local started_at="${10}"
  local finished_at="${11}"
  local log_file="${12}"
  local target_candidate_sha="${13:-$sha}"

  local tmp="${receipt_file}.tmp.$$"
  # Bash 3.2 may need a writable system temp directory for a heredoc.
  # Pass static code directly and keep receipt data in separate arguments.
  DEPLOY_BRANCH="${target_branch:-}" DEPLOY_FETCHED="${has_origin:-0}" DEPLOY_UI="${console_built:-0}" DEPLOY_DRY="${dry_run:-0}" \
  DEPLOY_HEALTHY="${pair_healthy:-0}" NERV_PAIR_DIGEST="$BACKUP_SHA256" python3 -c '
import json, os, sys
tmp, tid, rid, mid, ver, sha, cand_sha, status, rb, err, st, fn, log_path = sys.argv[1:14]
log_tail = ""
if log_path and os.path.exists(log_path):
    try:
        with open(log_path, "r", encoding="utf-8", errors="replace") as f:
            lines = f.readlines()[-40:]
            log_tail = "".join(lines).strip()
    except Exception:
        pass
payload = {
    "trigger_id": tid,
    "release_id": rid,
    "milestone_id": mid,
    "version": ver,
    "sha": sha,
    "candidate_sha": cand_sha or sha,
    "status": status,
    "summary": err if err else f"self-deploy {status} (version={ver} sha={sha[:12]})",
    "rolled_back": rb == "true",
    "error": err,
    "started_at": st,
    "finished_at": fn,
    "log_tail": log_tail,
}
payload["dry_run"] = os.environ["DEPLOY_DRY"] == "1"
if os.environ["DEPLOY_HEALTHY"] == "1":
    payload["self_deploy"] = {
        "branch": os.environ["DEPLOY_BRANCH"],
        "fetched": os.environ["DEPLOY_FETCHED"] == "1",
        "assembled_console": os.environ["DEPLOY_UI"] == "1",
        "pair_restarted": True,
        "healthz": True,
    }
if os.environ["NERV_PAIR_DIGEST"]:
    payload["backup_manifest_sha256"] = os.environ["NERV_PAIR_DIGEST"]
os.makedirs(os.path.dirname(os.path.abspath(tmp)), exist_ok=True)
with open(tmp, "w", encoding="utf-8") as f:
    json.dump(payload, f, ensure_ascii=False, indent=2)
    f.write("\n")
' "$tmp" "$trigger_id" "$release_id" "$milestone_id" "$version" "$sha" "$target_candidate_sha" "$status" "$rolled_back" "$err_msg" "$started_at" "$finished_at" "$log_file"
  mv -f "$tmp" "$receipt_file"
}

do_restart() {
  guard_pair service "$1" "" "" "" || return 1
  if [[ -n "${NERV_RESTART_CMD:-}" ]]; then
    bash -c "$NERV_RESTART_CMD"
    return $?
  fi
  if [[ "$(uname -s)" == "Darwin" ]]; then
    launchctl kickstart -k "gui/$(id -u)/${NERV_SERVICE_LABEL}"
  elif command -v systemctl >/dev/null 2>&1; then
    systemctl --user restart "${NERV_SYSTEMD_UNIT}"
  else
    echo "[error] no supported service manager found (launchctl/systemctl); set NERV_RESTART_CMD" >&2
    return 1
  fi
}

derive_health_url_from_env_file() {
  local env_file="$1"
  [[ -n "$env_file" && -f "$env_file" ]] || return 1
  (
    set +u
    set -a
    # shellcheck disable=SC1090
    source "$env_file" >/dev/null 2>&1 || exit 1
    set +a
    local addr="${NERV_WEB_ADDR:-127.0.0.1:18180}"
    if [[ "$addr" == :* ]]; then
      addr="127.0.0.1${addr}"
    elif [[ "$addr" == 0.0.0.0:* ]]; then
      addr="127.0.0.1:${addr#0.0.0.0:}"
    elif [[ "$addr" == \[::\]:* ]]; then
      addr="127.0.0.1:${addr#\[::\]:}"
    fi
    local scheme="http"
    if [[ -n "${NERV_WEB_TLS_CERT:-}" && -n "${NERV_WEB_TLS_KEY:-}" ]]; then
      scheme="https"
    fi
    local base="${NERV_WEB_BASE_PATH:-}"
    base="${base%/}"
    if [[ -n "$base" && "$base" != /* ]]; then
      base="/${base}"
    fi
    printf '%s://%s%s/healthz\n' "$scheme" "$addr" "$base"
  )
}

wait_healthz() {
  local url="$1"
  local timeout="${NERV_HEALTH_TIMEOUT}"
  local deadline=$(( $(date +%s) + timeout ))
  local curl_flags=(-fsS --max-time 2)
  if [[ "$url" == https://* ]]; then
    curl_flags=(-fsSk --max-time 2)
  fi
  while (( $(date +%s) <= deadline )); do
    if curl "${curl_flags[@]}" "$url" >/dev/null 2>&1; then
      return 0
    fi
    sleep 1
  done
  return 1
}

run_deploy() {
  local dry_run="$1"
  mkdir -p "$SELF_DEPLOY_DIR"
  local trigger_file="${SELF_DEPLOY_DIR}/self-deploy.trigger.json"
  local running_file="${SELF_DEPLOY_DIR}/self-deploy.running.json"
  local receipt_file="${NERV_RECEIPT_PATH:-${SELF_DEPLOY_DIR}/self-deploy.receipt.json}"
  local lock_dir="${SELF_DEPLOY_DIR}/self-deploy.lock"
  local run_log="${SELF_DEPLOY_DIR}/self-deploy.last.log"

  local env_mode="0"
  if [[ -n "${NERV_RELEASE_ID:-}" || -n "${NERV_RECEIPT_PATH:-}" ]]; then
    env_mode="1"
  fi
  if [[ "$env_mode" != "1" && ! -f "$trigger_file" ]]; then
    exit 0
  fi

  # Atomic mkdir lock with stale PID recovery
  if ! mkdir "$lock_dir" 2>/dev/null; then
    local old_pid=""
    if [[ -f "${lock_dir}/pid" ]]; then
      old_pid="$(cat "${lock_dir}/pid" 2>/dev/null || true)"
    fi
    if [[ -n "$old_pid" ]] && kill -0 "$old_pid" 2>/dev/null; then
      echo "[info] another self-deploy is already running (pid=${old_pid})" >&2
      exit 0
    fi
    rm -rf "$lock_dir"
    mkdir "$lock_dir"
  fi
  echo "$$" > "${lock_dir}/pid"
  CLEANUP_LOCK_DIR="$lock_dir"
  CLEANUP_RUNNING_FILE=""
  if [[ "$env_mode" != "1" ]]; then
    CLEANUP_RUNNING_FILE="$running_file"
  fi
  trap 'rm -rf "${CLEANUP_LOCK_DIR:-}" "${CLEANUP_RUNNING_FILE:-}"' EXIT

  local console_built=0 pair_healthy=0
  local trigger_id release_id milestone_id version candidate_sha rollback_ref release_branch repo_dir binary_path health_url
  if [[ "$env_mode" == "1" ]]; then
    trigger_id="${NERV_RELEASE_ID:-direct}-${NERV_MILESTONE_ID:-post-prod-self-deploy}"
    release_id="${NERV_RELEASE_ID:-}"
    milestone_id="${NERV_MILESTONE_ID:-post-prod-self-deploy}"
    version="${NERV_VERSION:-}"
    candidate_sha="${NERV_CANDIDATE_SHA:-}"
    rollback_ref="${NERV_ROLLBACK_REF:-}"
    release_branch="${NERV_RELEASE_BRANCH:-}"
    repo_dir="${NERV_REPO_DIR:-$(cd "$(dirname "${SELF_SCRIPT}")/.." && pwd)}"
    if [[ -n "$NERV_BIN_DIR" ]]; then
      binary_path="${NERV_BIN_DIR%/}/nerv"
    else
      binary_path="${NERV_BINARY_PATH:-$(command -v nerv 2>/dev/null || echo "${HOME}/.local/bin/nerv")}"
    fi
    health_url="${NERV_HEALTH_URL_OPT:-}"
  else
    # Consume trigger atomically so WatchPaths will not re-fire in a loop
    if ! mv -f "$trigger_file" "$running_file" 2>/dev/null; then
      exit 0
    fi
    trigger_id="$(json_field "$running_file" trigger_id)"
    release_id="$(json_field "$running_file" release_id)"
    milestone_id="$(json_field "$running_file" milestone_id)"
    version="$(json_field "$running_file" version)"
    candidate_sha="$(json_field "$running_file" candidate_sha)"
    rollback_ref="$(json_field "$running_file" rollback_ref)"
    release_branch="$(json_field "$running_file" release_branch)"
    [[ -z "$release_branch" ]] && release_branch="${NERV_RELEASE_BRANCH:-}"
    repo_dir="$(json_field "$running_file" repo_dir)"
    binary_path="$(json_field "$running_file" binary_path)"
    if [[ -n "$NERV_BIN_DIR" ]]; then
      binary_path="${NERV_BIN_DIR%/}/nerv"
    fi
    health_url="${NERV_HEALTH_URL_OPT:-$(json_field "$running_file" health_url)}"
  fi

  local started_at
  started_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  : > "$run_log"

  [[ -z "$milestone_id" ]] && milestone_id="post-prod-self-deploy"
  if [[ -z "$health_url" && -n "$NERV_ENV_FILE" ]]; then
    health_url="$(derive_health_url_from_env_file "$NERV_ENV_FILE" || true)"
  fi
  [[ -z "$health_url" ]] && health_url="http://127.0.0.1:8080/healthz"

  log() {
    printf '[%s] %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*" | tee -a "$run_log"
  }

  fail_deploy() {
    local err_msg="$1"
    local rolled_back="${2:-false}"
    local actual_sha="${3:-$candidate_sha}"
    log "ERROR: ${err_msg}"
    if [[ -n "$BACKUP_SHA256" ]]; then
      log "Recovery evidence release=$release_id candidate=$actual_sha backup_manifest_sha256=$BACKUP_SHA256"
    fi
    write_receipt "$receipt_file" "$trigger_id" "$release_id" "$milestone_id" "$version" "$actual_sha" "failed" "$rolled_back" "$err_msg" "$started_at" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$run_log" "${candidate_sha:-$actual_sha}"
    exit 1
  }

  log "Starting self-deploy trigger=${trigger_id} release=${release_id} version=${version} branch=${release_branch:-${NERV_BASE_BRANCH:-main}} target_sha=${candidate_sha}"

  if [[ -z "$repo_dir" || ! -d "$repo_dir" ]]; then
    fail_deploy "invalid repo_dir: ${repo_dir}" "false" ""
  fi
  if [[ -z "$binary_path" ]]; then
    fail_deploy "missing binary_path in trigger" "false" ""
  fi

  if [[ "$dry_run" != "1" ]]; then
    # Reconciliation consumes the receipt, not the detached process's stderr.
    # Only forward a single guard diagnostic, never a traceback or success output.
    local diagnostic
    if ! diagnostic="$(guard_pair service "$binary_path" "" "" "" 2>&1)"; then
      if [[ "$diagnostic" != "recovery blocked: "* || "$diagnostic" == *$'\n'* || "$diagnostic" == *$'\r'* ]]; then
        diagnostic="check service registration and permissions before deployment"
      fi
      fail_deploy "$diagnostic"
    fi
  fi

  # 1. Git fetch & align HEAD with target branch (release_branch or main) / candidate_sha
  local target_branch="${release_branch:-${NERV_BASE_BRANCH:-main}}"
  [[ -z "$target_branch" ]] && target_branch="main"
  log "Step 1/5: aligning ${repo_dir} with target_branch=${target_branch} candidate_sha=${candidate_sha:-<HEAD>}"
  local has_origin="0"
  if (cd "$repo_dir" && git remote get-url origin >/dev/null 2>&1); then
    has_origin="1"
    if ! (cd "$repo_dir" && git fetch --no-tags origin "$target_branch") >> "$run_log" 2>&1; then
      fail_deploy "git fetch origin ${target_branch} failed" "false" ""
    fi
  fi
  local current_branch=""
  current_branch="$(cd "$repo_dir" && git symbolic-ref --quiet --short HEAD 2>/dev/null || true)"
  local head_before=""
  head_before="$(cd "$repo_dir" && git rev-parse HEAD 2>/dev/null || true)"
  if [[ -n "$candidate_sha" && ( "$head_before" == "$candidate_sha"* || "$candidate_sha" == "$head_before"* ) ]]; then
    log "Worktree HEAD already matches candidate_sha (${head_before}); keeping checked-out revision"
  elif [[ -n "$current_branch" && "$current_branch" == "$target_branch" && "$has_origin" == "1" ]]; then
    if ! (cd "$repo_dir" && git pull --ff-only origin "$target_branch") >> "$run_log" 2>&1; then
      fail_deploy "git pull --ff-only origin ${target_branch} failed" "false" ""
    fi
  elif [[ -n "$candidate_sha" ]]; then
    if ! (cd "$repo_dir" && git checkout --detach "$candidate_sha") >> "$run_log" 2>&1; then
      fail_deploy "git checkout --detach ${candidate_sha} failed" "false" ""
    fi
  elif [[ "$has_origin" == "1" ]]; then
    if ! (cd "$repo_dir" && git checkout --detach FETCH_HEAD) >> "$run_log" 2>&1; then
      fail_deploy "git checkout --detach FETCH_HEAD (origin/${target_branch}) failed" "false" ""
    fi
  fi
  local actual_sha
  actual_sha="$(cd "$repo_dir" && git rev-parse HEAD)"
  log "Local HEAD after align: ${actual_sha}"

  if [[ -n "$candidate_sha" ]]; then
    if [[ "$actual_sha" != "$candidate_sha"* && "$candidate_sha" != "$actual_sha"* ]]; then
      fail_deploy "HEAD (${actual_sha}) does not match candidate_sha (${candidate_sha})" "false" "$actual_sha"
    fi
  fi

  if [[ "$dry_run" == "1" ]]; then
    log "Dry-run mode enabled; skipping build, binary swap, and service restart."
    write_receipt "$receipt_file" "$trigger_id" "$release_id" "$milestone_id" "$version" "$actual_sha" "passed" "false" "" "$started_at" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$run_log"
    exit 0
  fi

  # 2. Build console (when UI changed) + Go binaries (nerv + nerv-web) into temporary paths
  local bin_dir
  bin_dir="$(dirname "$binary_path")"
  mkdir -p "$bin_dir"
  local binary_new="${binary_path}.new"
  local build_web="0"
  local web_binary_path="${bin_dir}/nerv-web"
  local web_binary_new="${web_binary_path}.new"
  if [[ -z "${NERV_BUILD_CMD:-}" && -d "${repo_dir}/cmd/nerv-web" && "$binary_path" != "$web_binary_path" ]]; then
    build_web="1"
  fi
  rm -f "$binary_new" "$web_binary_new"

  log "Step 2/5: building new NERV binaries (nerv -> ${binary_new}$([[ "$build_web" == "1" ]] && printf ', nerv-web -> %s' "$web_binary_new"))"
  if [[ -n "${NERV_BUILD_CMD:-}" ]]; then
    if ! WEB_BINARY_NEW="$web_binary_new" REPO_DIR="$repo_dir" BIN_DIR="$bin_dir" BINARY_PATH="$binary_path" BINARY_NEW="$binary_new" bash -c "$NERV_BUILD_CMD" >> "$run_log" 2>&1; then
      rm -f "$binary_new"
      fail_deploy "custom build command failed" "false" "$actual_sha"
    fi
  else
    local need_ui_build="1"
    if [[ "${NERV_SKIP_UI_BUILD:-0}" == "1" ]]; then
      need_ui_build="0"
      log "Skipping GWT web console build (NERV_SKIP_UI_BUILD=1)"
    elif [[ ! -x "${repo_dir}/clients/web/ui/gradlew" ]]; then
      need_ui_build="0"
    elif [[ "${NERV_FORCE_UI_BUILD:-0}" != "1" && -n "$rollback_ref" ]]; then
      if [[ -f "${repo_dir}/clients/web/ui/build/console/console.js" ]] && (cd "$repo_dir" && git rev-parse --verify "${rollback_ref}^{commit}" >/dev/null 2>&1); then
        if (cd "$repo_dir" && git diff --quiet "${rollback_ref}..HEAD" -- clients/web/ui/); then
          need_ui_build="0"
          log "Skipping GWT web console build (no changes under clients/web/ui/ since ${rollback_ref})"
        fi
      fi
    fi
    if [[ "$need_ui_build" == "1" ]]; then
      log "Building GWT web console (assembleConsole)..."
      if ! (cd "${repo_dir}/clients/web/ui" && ./gradlew --no-daemon assembleConsole) >> "$run_log" 2>&1; then
        fail_deploy "GWT assembleConsole failed" "false" "$actual_sha"
      fi
      console_built=1
    fi
    local build_ver="${version:-}"
    if [[ -z "$build_ver" ]]; then
      build_ver="$(cd "$repo_dir" && git describe --tags --always 2>/dev/null || printf 'dev')"
    fi
    local build_ldflags="-s -w -X main.buildVersion=${build_ver} -X main.buildCommit=${actual_sha} -X main.buildDate=${started_at}"
    if ! (cd "$repo_dir" && go build -ldflags "$build_ldflags" -o "$binary_new" ./cmd/nerv) >> "$run_log" 2>&1; then
      rm -f "$binary_new"
      fail_deploy "go build ./cmd/nerv failed" "false" "$actual_sha"
    fi
    if [[ "$build_web" == "1" ]]; then
      local console_src="${repo_dir}/clients/web/ui/build/console"
      local console_dst="${repo_dir}/cmd/nerv-web/console"
      if [[ ! -f "${console_src}/console.js" || ! -f "${console_src}/index.html" ]]; then
        rm -f "$binary_new"
        fail_deploy "missing assembled web console assets in ${console_src}" "false" "$actual_sha"
      fi
      find "$console_dst" -mindepth 1 ! -name README.md -delete
      cp -R "${console_src}/." "${console_dst}/"
      if ! (cd "$repo_dir" && go build -ldflags "$build_ldflags" -o "$web_binary_new" ./cmd/nerv-web) >> "$run_log" 2>&1; then
        find "$console_dst" -mindepth 1 ! -name README.md -delete
        rm -f "$binary_new" "$web_binary_new"
        fail_deploy "go build ./cmd/nerv-web failed" "false" "$actual_sha"
      fi
      find "$console_dst" -mindepth 1 ! -name README.md -delete
    fi
  fi

  if [[ ! -x "$binary_new" ]]; then
    fail_deploy "built binary not executable: ${binary_new}" "false" "$actual_sha"
  fi
  if [[ -n "${NERV_BUILD_CMD:-}" && -x "$web_binary_new" ]]; then
    build_web="1"
  fi
  if [[ "$build_web" != "1" || ! -x "$web_binary_new" ]]; then
    rm -f "$binary_new" "$web_binary_new"
    fail_deploy "built binary not executable: ${web_binary_new}" "false" "$actual_sha"
  fi

  # 3. Backup previous binaries and atomically swap
  log "Step 3/5: backing up previous binaries and swapping atomically"
  if ! BACKUP_SHA256="$(guard_pair backup "$binary_path" "$release_id" "$actual_sha" "")"; then
    fail_deploy "previous CLI/web pair or service could not be verified" false "$actual_sha"
  fi
  log "Backup receipt release=$release_id candidate=$actual_sha backup_manifest_sha256=$BACKUP_SHA256"

  rollback_binaries() {
    guard_pair restore "$binary_path" "$release_id" "$actual_sha" "$BACKUP_SHA256" >> "$run_log" 2>&1
  }

  if ! mv -f "$binary_new" "$binary_path"; then
    fail_deploy "CLI replacement failed" false "$actual_sha"
  fi
  if [[ "$build_web" == "1" ]] && ! mv -f "$web_binary_new" "$web_binary_path"; then
    if rollback_binaries; then
      fail_deploy "web replacement failed; prior pair restored" true "$actual_sha"
    fi
    fail_deploy "web replacement failed; recovery blocked, inspect pair" false "$actual_sha"
  fi

  # 4. Independent OS service restart
  log "Step 4/5: restarting NERV via independent OS service manager (label=${NERV_SERVICE_LABEL})"
  if ! do_restart "$binary_path" >> "$run_log" 2>&1; then
    if rollback_binaries; then
      do_restart "$binary_path" >> "$run_log" 2>&1 || fail_deploy "previous files restored but restart failed; check service" true "$actual_sha"
      fail_deploy "service restart failed; rolled back to previous binaries" "true" "$actual_sha"
    fi
    fail_deploy "service restart failed; recovery blocked, inspect service and backup pair" "false" "$actual_sha"
  fi

  # 5. Healthcheck + automatic rollback on failure
  log "Step 5/5: waiting for healthcheck ${health_url} (timeout=${NERV_HEALTH_TIMEOUT}s)"
  if ! wait_healthz "$health_url"; then
    log "Healthcheck failed at ${health_url}; rolling back!"
    if rollback_binaries; then
      do_restart "$binary_path" >> "$run_log" 2>&1 || fail_deploy "previous files restored but restart failed; check service" true "$actual_sha"
      fail_deploy "healthcheck failed at ${health_url}; rolled back to previous binaries" "true" "$actual_sha"
    fi
    fail_deploy "healthcheck failed at ${health_url} (recovery blocked, inspect service and backup pair)" "false" "$actual_sha"
  fi

  guard_pair healthy "$binary_path" "$release_id" "$actual_sha" "$BACKUP_SHA256" ||
    fail_deploy "healthcheck passed but deployment pair or receipt could not be verified" false "$actual_sha"
  pair_healthy=1
  log "Self-deploy succeeded! version=${version} sha=${actual_sha} backup_manifest_sha256=$BACKUP_SHA256"
  write_receipt "$receipt_file" "$trigger_id" "$release_id" "$milestone_id" "$version" "$actual_sha" "passed" "false" "" "$started_at" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$run_log"
}

install_watcher() {
  mkdir -p "$SELF_DEPLOY_DIR"
  local trigger_file="${SELF_DEPLOY_DIR}/self-deploy.trigger.json"
  local log_path="${SELF_DEPLOY_DIR}/watcher.log"

  if [[ "$(uname -s)" == "Darwin" ]]; then
    local wrapper_env=""
    if [[ -n "${NERV_LAUNCHD_WRAPPER_SHA256:-}" ]]; then
      [[ "$NERV_LAUNCHD_WRAPPER_SHA256" =~ ^[0-9a-f]{64}$ && "$NERV_SERVICE_LABEL" == io.nerv.magi-nerv-web ]] ||
        { echo "invalid launchd wrapper profile" >&2; return 1; }
      wrapper_env="<key>NERV_LAUNCHD_WRAPPER_SHA256</key><string>$NERV_LAUNCHD_WRAPPER_SHA256</string>"
    fi
    mkdir -p "${HOME}/Library/LaunchAgents"
    cat > "$LAUNCHD_PLIST" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>${LAUNCHD_LABEL}</string>
  <key>ProgramArguments</key>
  <array>
    <string>${SELF_SCRIPT}</string>
    <string>run</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key>
    <string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:${HOME}/.local/bin:${HOME}/go/bin</string>
    <key>NERV_SELF_DEPLOY_DIR</key>
    <string>${SELF_DEPLOY_DIR}</string>
    <key>NERV_SERVICE_LABEL</key>
    <string>${NERV_SERVICE_LABEL}</string>
    ${wrapper_env}
  </dict>
  <key>WatchPaths</key>
  <array>
    <string>${trigger_file}</string>
  </array>
  <key>StandardOutPath</key>
  <string>${log_path}</string>
  <key>StandardErrorPath</key>
  <string>${log_path}</string>
</dict>
</plist>
EOF
    launchctl bootout "gui/$(id -u)" "$LAUNCHD_PLIST" >/dev/null 2>&1 || true
    launchctl bootstrap "gui/$(id -u)" "$LAUNCHD_PLIST"
    printf "[ok] macOS launchd WatchPaths updater installed (%s)\n" "$LAUNCHD_PLIST"
    printf "     watching: %s -> restart %s\n" "$trigger_file" "$NERV_SERVICE_LABEL"
  elif command -v systemctl >/dev/null 2>&1 && systemctl --user status >/dev/null 2>&1; then
    local unit_dir="${HOME}/.config/systemd/user"
    mkdir -p "$unit_dir"
    cat > "${unit_dir}/nerv-self-deploy.service" <<EOF
[Unit]
Description=NERV out-of-band self-deploy updater

[Service]
Type=oneshot
Environment=NERV_SELF_DEPLOY_DIR=${SELF_DEPLOY_DIR}
Environment=NERV_SYSTEMD_UNIT=${NERV_SYSTEMD_UNIT}
ExecStart=${SELF_SCRIPT} run
EOF
    cat > "${unit_dir}/nerv-self-deploy.path" <<EOF
[Unit]
Description=Watch NERV self-deploy trigger file

[Path]
PathExists=${trigger_file}

[Install]
WantedBy=default.target
EOF
    systemctl --user daemon-reload
    systemctl --user enable --now nerv-self-deploy.path
    printf "[ok] systemd --user path watcher installed (watching %s -> restart %s)\n" "$trigger_file" "$NERV_SYSTEMD_UNIT"
  else
    echo "[error] neither macOS launchd nor Linux systemd --user is available" >&2
    exit 1
  fi
}

uninstall_watcher() {
  if [[ "$(uname -s)" == "Darwin" ]]; then
    launchctl bootout "gui/$(id -u)" "$LAUNCHD_PLIST" >/dev/null 2>&1 || true
    rm -f "$LAUNCHD_PLIST"
    echo "[ok] removed launchd self-deploy watcher (${LAUNCHD_PLIST})"
  elif command -v systemctl >/dev/null 2>&1; then
    systemctl --user disable --now nerv-self-deploy.path >/dev/null 2>&1 || true
    rm -f "${HOME}/.config/systemd/user/nerv-self-deploy.path" "${HOME}/.config/systemd/user/nerv-self-deploy.service"
    systemctl --user daemon-reload >/dev/null 2>&1 || true
    echo "[ok] removed systemd --user self-deploy watcher"
  fi
}

show_status() {
  echo "Self-deploy dir : ${SELF_DEPLOY_DIR}"
  echo "Trigger file    : ${SELF_DEPLOY_DIR}/self-deploy.trigger.json"
  echo "Receipt file    : ${SELF_DEPLOY_DIR}/self-deploy.receipt.json"
  if [[ "$(uname -s)" == "Darwin" ]]; then
    if [[ -f "$LAUNCHD_PLIST" ]]; then
      echo "Watcher (launchd): installed (${LAUNCHD_PLIST})"
    else
      echo "Watcher (launchd): not installed"
    fi
  elif command -v systemctl >/dev/null 2>&1; then
    systemctl --user status nerv-self-deploy.path --no-pager 2>/dev/null || echo "Watcher (systemd): not installed"
  fi
  if [[ -f "${SELF_DEPLOY_DIR}/self-deploy.receipt.json" ]]; then
    echo "--- Last receipt ---"
    cat "${SELF_DEPLOY_DIR}/self-deploy.receipt.json"
  fi
}

cmd="${1:-run}"
shift || true
dry_run="0"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --dry-run) dry_run="1"; shift ;;
    --state-dir) SELF_DEPLOY_DIR="${2:-}"; shift 2 ;;
    --service-label) NERV_SERVICE_LABEL="${2:-}"; shift 2 ;;
    --systemd-unit) NERV_SYSTEMD_UNIT="${2:-}"; shift 2 ;;
    --bin-dir) NERV_BIN_DIR="${2:-}"; shift 2 ;;
    --health-url) NERV_HEALTH_URL_OPT="${2:-}"; shift 2 ;;
    --env-file) NERV_ENV_FILE="${2:-}"; shift 2 ;;
    --help|-h) usage ;;
    *) echo "unknown option: $1" >&2; usage ;;
  esac
done

case "$cmd" in
  check-service|check-recovery|prepare-baseline|check-baseline)
    [[ -n "$NERV_BIN_DIR" ]] || { echo "set --bin-dir explicitly" >&2; exit 1; }
    if [[ "$cmd" == "check-service" ]]; then
      guard_pair service "${NERV_BIN_DIR%/}/nerv" "" "" ""
    elif [[ "$cmd" == "prepare-baseline" || "$cmd" == "check-baseline" ]]; then
      [[ "$dry_run" == 0 ]] || { echo "unsupported --dry-run" >&2; exit 1; }
      guard_pair "$cmd" "${NERV_BIN_DIR%/}/nerv" "${NERV_RELEASE_ID:-}" "${NERV_CANDIDATE_SHA:-}" "${NERV_BACKUP_MANIFEST_SHA256:-}"
    else
      guard_pair check "${NERV_BIN_DIR%/}/nerv" "${NERV_RELEASE_ID:-}" "${NERV_CANDIDATE_SHA:-}" "${NERV_BACKUP_MANIFEST_SHA256:-}"
    fi
    ;;
  run) run_deploy "$dry_run" ;;
  --install|install) install_watcher ;;
  --uninstall|uninstall) uninstall_watcher ;;
  --status|status) show_status ;;
  --help|-h) usage ;;
  *) echo "unknown command: $cmd" >&2; usage ;;
esac
