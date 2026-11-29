#!/usr/bin/env bash
# nerv-https-renew: Free Let's Encrypt TLS certificate issuance + periodic auto-renewal for NERV.
#
# Supports:
#   1) Let's Encrypt via acme.sh (DNS-01 e.g. Cloudflare/DuckDNS/Route53 without port 80, or HTTP-01 standalone/webroot)
#   2) Let's Encrypt via certbot (HTTP-01 standalone/webroot)
#   3) Tailscale free Let's Encrypt certs (*.ts.net via `tailscale cert`)
#
# Renewed certificates are atomically written into ~/.nerv/tls/<domain>/{fullchain.pem,privkey.pem}.
# Running `nerv-web -tls-cert ... -tls-key ...` instances detect mtime changes and hot-reload TLS with zero downtime.

set -euo pipefail

TLS_ROOT="${NERV_TLS_DIR:-${HOME}/.nerv/tls}"
RENEW_BEFORE_DAYS="${NERV_TLS_RENEW_DAYS:-30}"
LAUNCHD_LABEL="io.nerv.https-renew"
LAUNCHD_PLIST="${HOME}/Library/LaunchAgents/${LAUNCHD_LABEL}.plist"

usage() {
  cat >&2 <<'EOF'
Usage:
  nerv-https-renew init --domain <fqdn> [--email <addr>] [mode options]
  nerv-https-renew renew [--domain <fqdn>] [--force]
  nerv-https-renew install-schedule [--hour 3] [--minute 17]
  nerv-https-renew uninstall-schedule
  nerv-https-renew status [--domain <fqdn>]

Issuance Mode Options (for `init`):
  --dns <provider>      DNS-01 challenge via acme.sh (no port 80 required; e.g. dns_cf, dns_duckdns, dns_aws)
  --webroot <dir>       HTTP-01 webroot challenge via acme.sh or certbot
  --standalone          HTTP-01 standalone port-80 challenge (default when --dns/--webroot/--tailscale omitted)
  --tailscale           Tailscale HTTPS (`tailscale cert <node.tailnet.ts.net>`)
  --tool <acme|certbot> ACME client preference for DNS/HTTP challenges (default: acme)
  --install-tool        Install acme.sh automatically via Homebrew if missing
EOF
  exit 2
}

find_acme() {
  if command -v acme.sh >/dev/null 2>&1; then
    command -v acme.sh
    return 0
  fi
  if [[ -x "${HOME}/.acme.sh/acme.sh" ]]; then
    echo "${HOME}/.acme.sh/acme.sh"
    return 0
  fi
  for cand in /opt/homebrew/bin/acme.sh /usr/local/bin/acme.sh; do
    if [[ -x "$cand" ]]; then
      echo "$cand"
      return 0
    fi
  done
  return 1
}

validate_domain() {
  local d="$1"
  if [[ -z "$d" || ! "$d" =~ ^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$ || "$d" == *".."* ]]; then
    echo "nerv-https-renew: invalid domain '$d'" >&2
    exit 2
  fi
}

atomic_install_pair() {
  local src_cert="$1" src_key="$2" dest_dir="$3"
  if [[ ! -s "$src_cert" || ! -s "$src_key" ]]; then
    echo "nerv-https-renew: staged certificate or key missing/empty (${src_cert}, ${src_key})" >&2
    return 1
  fi
  mkdir -p -m 0700 "$dest_dir" || return 1
  local tmp_cert="${dest_dir}/.fullchain.pem.tmp.$$"
  local tmp_key="${dest_dir}/.privkey.pem.tmp.$$"
  cp "$src_cert" "$tmp_cert" || { rm -f "$tmp_cert" "$tmp_key"; return 1; }
  cp "$src_key" "$tmp_key" || { rm -f "$tmp_cert" "$tmp_key"; return 1; }
  chmod 0644 "$tmp_cert" || { rm -f "$tmp_cert" "$tmp_key"; return 1; }
  chmod 0600 "$tmp_key" || { rm -f "$tmp_cert" "$tmp_key"; return 1; }
  mv -f "$tmp_key" "${dest_dir}/privkey.pem" || { rm -f "$tmp_cert" "$tmp_key"; return 1; }
  mv -f "$tmp_cert" "${dest_dir}/fullchain.pem" || { rm -f "$tmp_cert" "$tmp_key"; return 1; }
}

issue_or_renew_domain() {
  local domain="$1" action="$2" force="$3"
  local dom_dir="${TLS_ROOT}/${domain}"
  local meta_file="${dom_dir}/meta.env"
  if [[ ! -f "$meta_file" ]]; then
    echo "nerv-https-renew: missing ${meta_file} (run 'nerv-https-renew init --domain ${domain} ...' first)" >&2
    return 1
  fi

  local MODE="" TOOL="acme" EMAIL="" DNS_PROVIDER="" WEBROOT="" POST_RENEW_CMD=""
  if [[ -f "${TLS_ROOT}/dns-credentials.env" ]]; then
    set -a
    # shellcheck disable=SC1090
    source "${TLS_ROOT}/dns-credentials.env" || { set +a; return 1; }
    set +a
  fi
  # shellcheck disable=SC1090
  source "$meta_file" || return 1

  local cert_file="${dom_dir}/fullchain.pem"
  local key_file="${dom_dir}/privkey.pem"
  if [[ "$action" == "renew" && "$force" != "1" && -f "$cert_file" ]]; then
    local check_secs=$(( RENEW_BEFORE_DAYS * 86400 ))
    if openssl x509 -checkend "$check_secs" -noout -in "$cert_file" >/dev/null 2>&1; then
      local end_date
      end_date="$(openssl x509 -enddate -noout -in "$cert_file" 2>/dev/null | cut -d= -f2- || true)"
      echo "[skip] ${domain}: certificate valid for >${RENEW_BEFORE_DAYS} days (expires: ${end_date})"
      return 0
    fi
  fi

  mkdir -p -m 0700 "$dom_dir" || return 1
  local stage_cert="${dom_dir}/.stage-fullchain.pem"
  local stage_key="${dom_dir}/.stage-privkey.pem"
  rm -f "$stage_cert" "$stage_key"

  case "$MODE" in
    tailscale)
      if ! command -v tailscale >/dev/null 2>&1; then
        echo "nerv-https-renew: 'tailscale' CLI not found" >&2
        return 1
      fi
      tailscale cert --cert-file "$stage_cert" --key-file "$stage_key" "$domain" || { rm -f "$stage_cert" "$stage_key"; return 1; }
      atomic_install_pair "$stage_cert" "$stage_key" "$dom_dir" || { rm -f "$stage_cert" "$stage_key"; return 1; }
      rm -f "$stage_cert" "$stage_key"
      ;;

    dns|webroot|standalone)
      if [[ "$TOOL" == "certbot" ]]; then
        if ! command -v certbot >/dev/null 2>&1; then
          echo "nerv-https-renew: 'certbot' not found (install via 'brew install certbot' or use --tool acme)" >&2
          return 1
        fi
        local cb_dir="${dom_dir}/certbot"
        mkdir -p -m 0700 "${cb_dir}/config" "${cb_dir}/work" "${cb_dir}/logs" || return 1
        local cb_args=(certonly --non-interactive --agree-tos --config-dir "${cb_dir}/config" --work-dir "${cb_dir}/work" --logs-dir "${cb_dir}/logs" -d "$domain")
        if [[ -n "$EMAIL" ]]; then
          cb_args+=(--email "$EMAIL")
        else
          cb_args+=(--register-unsafely-without-email)
        fi
        [[ "$force" == "1" ]] && cb_args+=(--force-renewal)
        if [[ "$MODE" == "webroot" ]]; then
          cb_args+=(--webroot -w "$WEBROOT")
        elif [[ "$MODE" == "standalone" ]]; then
          cb_args+=(--standalone)
        else
          echo "nerv-https-renew: DNS-01 mode requires --tool acme (acme.sh)" >&2
          return 1
        fi
        certbot "${cb_args[@]}" || return $?
        atomic_install_pair "${cb_dir}/config/live/${domain}/fullchain.pem" "${cb_dir}/config/live/${domain}/privkey.pem" "$dom_dir" || return $?
      else
        local acme_bin
        if ! acme_bin="$(find_acme)"; then
          echo "nerv-https-renew: acme.sh not found. Install with 'brew install acme.sh' (or pass --install-tool on init)." >&2
          return 1
        fi
        if [[ "$action" == "init" ]]; then
          [[ -n "$EMAIL" ]] && "$acme_bin" --register-account -m "$EMAIL" --server letsencrypt >/dev/null 2>&1 || true
          local issue_args=(--issue --server letsencrypt -d "$domain" --keylength ec-256)
          [[ "$force" == "1" ]] && issue_args+=(--force)
          case "$MODE" in
            dns) issue_args+=(--dns "$DNS_PROVIDER") ;;
            webroot) issue_args+=(--webroot "$WEBROOT") ;;
            standalone) issue_args+=(--standalone) ;;
          esac
          "$acme_bin" "${issue_args[@]}" || {
            local rc=$?
            # acme.sh returns 2 when an existing valid cert is skipped without --force
            if [[ $rc -ne 2 ]]; then return $rc; fi
          }
        else
          local renew_args=(--renew -d "$domain" --ecc)
          [[ "$force" == "1" ]] && renew_args+=(--force)
          "$acme_bin" "${renew_args[@]}" || {
            local rc=$?
            if [[ $rc -ne 2 ]]; then return $rc; fi
          }
        fi
        "$acme_bin" --install-cert -d "$domain" --ecc \
          --fullchain-file "$stage_cert" \
          --key-file "$stage_key" || { rm -f "$stage_cert" "$stage_key"; return 1; }
        atomic_install_pair "$stage_cert" "$stage_key" "$dom_dir" || { rm -f "$stage_cert" "$stage_key"; return 1; }
        rm -f "$stage_cert" "$stage_key"
      fi
      ;;

    *)
      echo "nerv-https-renew: unknown MODE='${MODE}' in ${meta_file}" >&2
      return 1
      ;;
  esac

  if [[ ! -s "$cert_file" || ! -s "$key_file" ]]; then
    echo "nerv-https-renew: ${domain}: installed certificate/key missing after renewal" >&2
    return 1
  fi
  if [[ -n "${POST_RENEW_CMD:-}" ]]; then
    bash -c "$POST_RENEW_CMD" || return $?
  fi
  echo "[ok] ${domain}: installed ${cert_file} and ${key_file} (nerv-web auto-reloads on next handshake)"
}

cmd="${1:-}"
[[ -z "$cmd" ]] && usage
shift || true

case "$cmd" in
  init)
    domain=""
    email=""
    mode="standalone"
    tool="acme"
    dns_provider=""
    webroot=""
    install_tool="0"
    force="0"
    while [[ $# -gt 0 ]]; do
      case "$1" in
        --domain|-d) domain="${2:-}"; shift 2 ;;
        --email|-m) email="${2:-}"; shift 2 ;;
        --dns) mode="dns"; dns_provider="${2:-}"; shift 2 ;;
        --webroot|-w) mode="webroot"; webroot="${2:-}"; shift 2 ;;
        --standalone) mode="standalone"; shift ;;
        --tailscale) mode="tailscale"; shift ;;
        --tool) tool="${2:-}"; shift 2 ;;
        --install-tool) install_tool="1"; shift ;;
        --force|-f) force="1"; shift ;;
        *) echo "unknown option: $1" >&2; usage ;;
      esac
    done
    validate_domain "$domain"
    if [[ "$install_tool" == "1" && "$mode" != "tailscale" ]]; then
      if [[ "$tool" == "acme" ]] && ! find_acme >/dev/null 2>&1; then
        if command -v brew >/dev/null 2>&1; then
          brew install acme.sh
        else
          echo "nerv-https-renew: Homebrew not found; install acme.sh from https://github.com/acmesh-official/acme.sh" >&2
          exit 1
        fi
      elif [[ "$tool" == "certbot" ]] && ! command -v certbot >/dev/null 2>&1; then
        if command -v brew >/dev/null 2>&1; then
          brew install certbot
        else
          echo "nerv-https-renew: Homebrew not found; install certbot first" >&2
          exit 1
        fi
      fi
    fi

    dom_dir="${TLS_ROOT}/${domain}"
    mkdir -p -m 0700 "$dom_dir"
    cat > "${dom_dir}/meta.env" <<EOF
MODE=$(printf '%q' "$mode")
TOOL=$(printf '%q' "$tool")
EMAIL=$(printf '%q' "$email")
DNS_PROVIDER=$(printf '%q' "$dns_provider")
WEBROOT=$(printf '%q' "$webroot")
EOF
    chmod 0600 "${dom_dir}/meta.env"
    issue_or_renew_domain "$domain" "init" "$force"
    ;;

  renew)
    domain=""
    force="0"
    while [[ $# -gt 0 ]]; do
      case "$1" in
        --domain|-d) domain="${2:-}"; shift 2 ;;
        --force|-f) force="1"; shift ;;
        *) echo "unknown option: $1" >&2; usage ;;
      esac
    done
    if [[ -n "$domain" ]]; then
      validate_domain "$domain"
      issue_or_renew_domain "$domain" "renew" "$force"
    else
      shopt -s nullglob
      metas=("${TLS_ROOT}"/*/meta.env)
      shopt -u nullglob
      if [[ ${#metas[@]} -eq 0 ]]; then
        echo "nerv-https-renew: no configured domains under ${TLS_ROOT}" >&2
        exit 0
      fi
      rc=0
      for mf in "${metas[@]}"; do
        d="$(basename "$(dirname "$mf")")"
        sub_args=(renew --domain "$d")
        [[ "$force" == "1" ]] && sub_args+=(--force)
        set +e
        "$BASH" "$0" "${sub_args[@]}"
        dom_rc=$?
        set -e
        if [[ $dom_rc -ne 0 ]]; then
          rc=$dom_rc
        fi
      done
      exit "$rc"
    fi
    ;;

  install-schedule)
    hour=3
    minute=17
    while [[ $# -gt 0 ]]; do
      case "$1" in
        --hour) hour="${2:-}"; shift 2 ;;
        --minute) minute="${2:-}"; shift 2 ;;
        *) echo "unknown option: $1" >&2; usage ;;
      esac
    done
    if [[ ! "$hour" =~ ^[0-9]+$ || "$hour" -gt 23 || ! "$minute" =~ ^[0-9]+$ || "$minute" -gt 59 ]]; then
      echo "nerv-https-renew: invalid --hour (0..23) or --minute (0..59)" >&2
      exit 2
    fi
    mkdir -p -m 0700 "$TLS_ROOT"
    self_bin="$(cd "$(dirname "$0")" && pwd)/$(basename "$0")"
    if [[ -x "${HOME}/.local/bin/nerv-https-renew" ]]; then
      self_bin="${HOME}/.local/bin/nerv-https-renew"
    fi
    log_path="${TLS_ROOT}/renew.log"

    if [[ "$(uname -s)" == "Darwin" ]]; then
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
    <string>${self_bin}</string>
    <string>renew</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key>
    <string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:${HOME}/.local/bin</string>
    <key>NERV_TLS_DIR</key>
    <string>${TLS_ROOT}</string>
  </dict>
  <key>StartCalendarInterval</key>
  <dict>
    <key>Hour</key>
    <integer>${hour}</integer>
    <key>Minute</key>
    <integer>${minute}</integer>
  </dict>
  <key>StandardOutPath</key>
  <string>${log_path}</string>
  <key>StandardErrorPath</key>
  <string>${log_path}</string>
</dict>
</plist>
EOF
      launchctl bootout "gui/$(id -u)" "$LAUNCHD_PLIST" >/dev/null 2>&1 || true
      launchctl bootstrap "gui/$(id -u)" "$LAUNCHD_PLIST"
      printf "[ok] macOS launchd daily renewal scheduled at %02d:%02d (%s)\n" "$hour" "$minute" "$LAUNCHD_PLIST"
    elif command -v systemctl >/dev/null 2>&1 && systemctl --user status >/dev/null 2>&1; then
      unit_dir="${HOME}/.config/systemd/user"
      mkdir -p "$unit_dir"
      cat > "${unit_dir}/nerv-https-renew.service" <<EOF
[Unit]
Description=NERV Let's Encrypt certificate renewal

[Service]
Type=oneshot
Environment=NERV_TLS_DIR=${TLS_ROOT}
ExecStart=${self_bin} renew
EOF
      cat > "${unit_dir}/nerv-https-renew.timer" <<EOF
[Unit]
Description=Daily NERV Let's Encrypt certificate renewal check

[Timer]
OnCalendar=*-*-* $(printf '%02d:%02d:00' "$hour" "$minute")
Persistent=true
RandomizedDelaySec=300

[Install]
WantedBy=timers.target
EOF
      systemctl --user daemon-reload
      systemctl --user enable --now nerv-https-renew.timer
      printf "[ok] systemd user timer scheduled daily at %02d:%02d\n" "$hour" "$minute"
    else
      cron_line="$(printf '%d %d * * * NERV_TLS_DIR=%q %q renew >> %q 2>&1 # nerv-https-renew' "$minute" "$hour" "$TLS_ROOT" "$self_bin" "$log_path")"
      (crontab -l 2>/dev/null | grep -v '# nerv-https-renew' || true; echo "$cron_line") | crontab -
      printf "[ok] crontab daily renewal scheduled at %02d:%02d\n" "$hour" "$minute"
    fi
    ;;

  uninstall-schedule)
    if [[ "$(uname -s)" == "Darwin" ]]; then
      launchctl bootout "gui/$(id -u)" "$LAUNCHD_PLIST" >/dev/null 2>&1 || true
      rm -f "$LAUNCHD_PLIST"
      echo "[ok] removed launchd schedule (${LAUNCHD_PLIST})"
    elif command -v systemctl >/dev/null 2>&1 && [[ -f "${HOME}/.config/systemd/user/nerv-https-renew.timer" ]]; then
      systemctl --user disable --now nerv-https-renew.timer >/dev/null 2>&1 || true
      rm -f "${HOME}/.config/systemd/user/nerv-https-renew.timer" "${HOME}/.config/systemd/user/nerv-https-renew.service"
      systemctl --user daemon-reload >/dev/null 2>&1 || true
      echo "[ok] removed systemd user timer"
    else
      (crontab -l 2>/dev/null | grep -v '# nerv-https-renew' || true) | crontab -
      echo "[ok] removed crontab entry"
    fi
    ;;

  status)
    domain=""
    while [[ $# -gt 0 ]]; do
      case "$1" in
        --domain|-d) domain="${2:-}"; shift 2 ;;
        *) echo "unknown option: $1" >&2; usage ;;
      esac
    done
    mkdir -p -m 0700 "$TLS_ROOT"
    shopt -s nullglob
    if [[ -n "$domain" ]]; then
      validate_domain "$domain"
      certs=("${TLS_ROOT}/${domain}/fullchain.pem")
    else
      certs=("${TLS_ROOT}"/*/fullchain.pem)
    fi
    shopt -u nullglob
    if [[ ${#certs[@]} -eq 0 ]]; then
      echo "configured_certificates: 0 (root=${TLS_ROOT})"
    else
      for cf in "${certs[@]}"; do
        if [[ ! -f "$cf" ]]; then
          echo "${cf}: missing"
          continue
        fi
        d="$(basename "$(dirname "$cf")")"
        subj="$(openssl x509 -subject -noout -in "$cf" 2>/dev/null | sed 's/^subject=//')"
        exp="$(openssl x509 -enddate -noout -in "$cf" 2>/dev/null | sed 's/^notAfter=//')"
        echo "domain=${d} | expires=${exp} | subject=${subj} | cert=${cf}"
      done
    fi
    if [[ "$(uname -s)" == "Darwin" ]]; then
      if [[ -f "$LAUNCHD_PLIST" ]]; then
        echo "schedule=launchd (${LAUNCHD_PLIST})"
      else
        echo "schedule=none"
      fi
    fi
    ;;

  *)
    usage
    ;;
esac
