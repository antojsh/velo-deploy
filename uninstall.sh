#!/bin/bash
set -e

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m'

log_info()  { printf '%b\n' "${GREEN}[velo-deploy]${NC} $1"; }
log_warn()  { printf '%b\n' "${YELLOW}[velo-deploy]${NC} $1"; }
log_error() { printf '%b\n' "${RED}[velo-deploy]${NC} $1"; }

if [ "$(id -u)" -ne 0 ]; then
  log_error "Must be run as root (sudo)."
  exit 1
fi

log_warn "This will remove ALL deployed apps and the velo-deploy tool itself."
read -p "Are you sure? (y/N) " -r
if [[ ! $REPLY =~ ^[Yy]$ ]]; then
  log_info "Aborted."
  exit 0
fi

app_names=()
app_aliases=()
inventory_file=$(mktemp)
alias_file=""
hosts_tmp=""

cleanup_uninstall_temps() {
  if [[ -n "$inventory_file" ]]; then
    rm -f -- "$inventory_file"
  fi
  if [[ -n "$alias_file" ]]; then
    rm -f -- "$alias_file"
  fi
  if [[ -n "$hosts_tmp" ]]; then
    rm -f -- "$hosts_tmp"
  fi
}
trap cleanup_uninstall_temps EXIT

collect_config_entries() {
  local config_file="$1"

  if [[ ! -f "$config_file" ]]; then
    return 0
  fi

  if command -v jq >/dev/null 2>&1; then
    if ! jq -e -s 'length == 1 and (.[0] | type == "object") and (.[0].apps == null or (.[0].apps | type == "object"))' "$config_file" >/dev/null 2>&1; then
      log_error "Could not read app inventory from $config_file; no files have been removed."
      exit 1
    fi
    if ! jq -r '(.apps // {}) | to_entries[] | select(.key | test("^[A-Za-z0-9][A-Za-z0-9_-]*$")) | ("N:" + .key), ((if (.value | type) == "object" then .value.alias? else empty end) | select(type == "string") | select(test("^[A-Za-z0-9][A-Za-z0-9.-]*$")) | "A:" + .)' "$config_file" >> "$inventory_file"; then
      log_error "Could not read app inventory from $config_file; no files have been removed."
      exit 1
    fi
    return 0
  fi

  if command -v python3 >/dev/null 2>&1; then
    if ! python3 -c '
import json
import re
import sys

with open(sys.argv[1], encoding="utf-8") as config_file:
    config = json.load(config_file)
if not isinstance(config, dict):
    raise ValueError("config must be an object")
apps = config.get("apps")
if apps is None:
    apps = {}
if not isinstance(apps, dict):
    raise ValueError("apps must be an object")
for name, app in apps.items():
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_-]*", name):
        continue
    print("N:" + name)
    alias = app.get("alias") if isinstance(app, dict) else None
    if isinstance(alias, str) and re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9.-]*", alias):
        print("A:" + alias)
' "$config_file" >> "$inventory_file" 2>/dev/null; then
      log_error "Could not read app inventory from $config_file; no files have been removed."
      exit 1
    fi
    return 0
  fi

  log_error "Neither jq nor python3 is available to safely read $config_file; no files have been removed."
  exit 1
}

collect_config_entries "/etc/velo-deploy/config.json"
collect_config_entries "/etc/deploy/config.json"
if [[ -n "${VELO_CONFIG:-}" && "$VELO_CONFIG" != "/etc/velo-deploy/config.json" && "$VELO_CONFIG" != "/etc/deploy/config.json" ]]; then
  collect_config_entries "$VELO_CONFIG"
fi

while IFS= read -r inventory_entry; do
  case "$inventory_entry" in
    N:*)
      app_names+=("${inventory_entry#N:}")
      ;;
    A:*)
      app_alias="${inventory_entry#A:}"
      case "$app_alias" in
        localhost|localhost.localdomain)
          log_warn "Preserving reserved hosts alias $app_alias."
          ;;
        *)
          app_aliases+=("$app_alias")
          ;;
      esac
      ;;
  esac
done < "$inventory_file"

# 1. Stop and remove all deploy-managed services
for svc in /etc/systemd/system/velo-*.service /etc/systemd/system/deploy-*.service /etc/systemd/system/velo-deploy-watcher.service; do
  if [ -f "$svc" ]; then
    name=$(basename "$svc" .service)
    log_info "Stopping and removing $name..."
    systemctl stop "$name" 2>/dev/null || true
    systemctl disable "$name" 2>/dev/null || true
    rm -f "$svc"
  fi
done
systemctl daemon-reload

# 2. Remove only known velo-deploy Caddy configs
rm -f -- /etc/caddy/conf.d/_shared.conf
for app_name in "${app_names[@]}"; do
  if [[ "$app_name" =~ ^[A-Za-z0-9][A-Za-z0-9_-]*$ ]]; then
    rm -f -- "/etc/caddy/conf.d/${app_name}.conf"
  fi
done
if [ -f /etc/caddy/Caddyfile ]; then
  caddy reload --config /etc/caddy/Caddyfile 2>/dev/null || true
else
  caddy reload 2>/dev/null || true
fi

# 3. Remove only exact registered aliases from /etc/hosts
if [[ -f /etc/hosts && ${#app_aliases[@]} -gt 0 ]]; then
  alias_file=$(mktemp)
  hosts_tmp=$(mktemp /etc/hosts.velo-deploy.XXXXXX)
  for app_alias in "${app_aliases[@]}"; do
    printf '%s\n' "$app_alias" >> "$alias_file"
  done
  if awk -v alias_file="$alias_file" '
    BEGIN {
      while ((getline alias < alias_file) > 0) {
        if (alias != "") {
          aliases[alias] = 1
        }
      }
      close(alias_file)
    }
    {
      original = $0
      body = original
      comment = ""
      comment_index = index(original, "#")
      if (comment_index > 0) {
        body = substr(original, 1, comment_index - 1)
        comment = substr(original, comment_index)
      }

      field_count = split(body, fields, /[[:space:]]+/)
      ip = ""
      matched = 0
      kept_count = 0
      for (i = 1; i <= field_count; i++) {
        if (fields[i] == "") {
          continue
        }
        if (ip == "") {
          ip = fields[i]
          continue
        }
        if (ip == "127.0.0.1") {
          if (fields[i] in aliases) {
            matched = 1
          } else {
            kept[++kept_count] = fields[i]
          }
        }
      }

      if (ip != "127.0.0.1" || !matched) {
        print original
        next
      }
      if (kept_count > 0) {
        output = ip
        for (i = 1; i <= kept_count; i++) {
          output = output " " kept[i]
        }
        if (comment != "") {
          output = output " " comment
        }
        print output
        next
      }
      if (comment != "") {
        print comment
      }
    }
  ' /etc/hosts > "$hosts_tmp"; then
    cat "$hosts_tmp" > /etc/hosts
  else
    log_warn "Could not safely update /etc/hosts; leaving it unchanged."
  fi
fi

# 4. Remove app users
while IFS= read -r username; do
  log_info "Removing user $username..."
  userdel -r "$username" 2>/dev/null || true
done < <(awk -F: '$1 ~ /^(velo-|deploy-)/ {print $1}' /etc/passwd)

# 5. Remove directories
rm -rf /opt/deploy
rm -rf /etc/deploy
rm -rf /etc/velo-deploy
rm -rf /var/log/deploy
rm -rf /var/log/velo-deploy

# 6. Remove binaries
rm -f /usr/local/bin/velo-deploy
rm -f /usr/local/bin/velo-deploy.bak

# 7. Remove daemon service (already handled in step 1, kept for safety)
rm -f /etc/systemd/system/velo-deploy-watcher.service
systemctl daemon-reload

log_info "velo-deploy has been completely removed."
