#!/usr/bin/env bash
# Usage: ./deploy/add-map-host.sh <host>      e.g. udmy.upays.in
# Adds one host (port taken from the repo map) to every live copy of the nginx host map.
# Only that line is added, other hosts stay as they are. A failed nginx -t restores the old files.
set -euo pipefail

HOST="${1:-}"
[[ "${HOST}" =~ ^[a-z0-9.-]+$ ]] || { echo "Usage: $0 <host>"; exit 1; }
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SRC="${ROOT}/deploy/nginx-host-port.map.conf"
PORT="$(awk -v h="${HOST}" '$1==h {sub(/;.*/,"",$2); print $2; exit}' "${SRC}")"
[[ -n "${PORT}" ]] || { echo "${HOST} is not in ${SRC}. Add it there first."; exit 1; }

# nginx can load several copies, and the last one loaded wins, so all of them need the host.
MAPS=(
  /www/server/panel/vhost/nginx/gt4rents-host-port.map.conf
  /www/server/panel/vhost/nginx/nginx-host-port.map.conf
  /www/server/panel/vhost/nginx/extension/nginx-host-port.map.conf
  /www/server/nginx/conf/nginx-host-port.map.conf
)
if [[ -n "${MAP_FILES:-}" ]]; then read -r -a MAPS <<<"${MAP_FILES}"; fi

BACKUPS="$(mktemp -d "${TMPDIR:-/tmp}/nginx-map-backup.XXXXXX")"
restore() {
  for i in "${!MAPS[@]}"; do
    if [[ -f "${BACKUPS}/${i}" ]]; then cat "${BACKUPS}/${i}" >"${MAPS[$i]}"; fi
  done
}

for i in "${!MAPS[@]}"; do
  f="${MAPS[$i]}"
  [[ -f "${f}" ]] || continue
  current="$(awk -v h="${HOST}" '$1==h {sub(/;.*/,"",$2); print $2; exit}' "${f}")"
  if [[ "${current}" == "${PORT}" ]]; then echo "already there: ${f}"; continue; fi
  if [[ -n "${current}" ]]; then
    echo "STOP: ${f} already sends ${HOST} to ${current}, not ${PORT}. Nothing changed in it."
    restore
    exit 1
  fi
  if ! grep -q '^map \$host \$tool_port {' "${f}"; then echo "skipped (no host map inside): ${f}"; continue; fi
  cp -p "${f}" "${BACKUPS}/${i}"
  awk -v line="    ${HOST}    ${PORT};" '{print} /^map \$host \$tool_port \{/ {print line}' "${BACKUPS}/${i}" >"${f}"
  echo "added: ${f}"
done

if ! nginx -t; then
  echo "nginx -t failed: old maps restored, nginx not reloaded"
  restore
  exit 1
fi
if [[ -x /etc/init.d/nginx ]]; then /etc/init.d/nginx reload; else nginx -s reload; fi
sleep 2

answer="$(curl -sk --max-time 5 --resolve "${HOST}:443:127.0.0.1" "https://${HOST}/__gt4port" || true)"
echo "Old maps: ${BACKUPS}"
# Some sites (*.prideseotools.com) have no /__gt4port block, so the tool itself answers.
# Then the site must give the same status as the tool asked directly. An unmapped host gives 404.
via_site="$(curl -sk -o /dev/null -w '%{http_code}' --max-time 10 --resolve "${HOST}:443:127.0.0.1" "https://${HOST}/__gt4port" || true)"
direct="$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 -H "Host: ${HOST}" -H "X-Forwarded-Proto: https" "http://127.0.0.1:${PORT}/__gt4port" || true)"
if grep -q "tool_port=${PORT}\b" <<<"${answer}"; then
  echo "OK: ${HOST} -> ${PORT}"
elif ! grep -q "tool_port=" <<<"${answer}" && [[ "${via_site}" == "${direct}" && "${direct}" != "000" && "${direct}" != "404" ]]; then
  echo "OK: ${HOST} -> ${PORT} (tool answered ${direct})"
elif [[ "${direct}" == "000" ]]; then
  echo "TOOL NOT RUNNING on port ${PORT}: the map is fine, build and start the tool."
  exit 1
else
  echo "NOT ROUTING YET: ${answer:0:200}"
  echo "Files that define the map, in load order (last one wins):"
  nginx -T 2>/dev/null | awk '/^# configuration file/ {f=$4} /^[[:space:]]*map \$host \$tool_port/ {print "  " f}'
  tail -5 /www/wwwlogs/nginx_error.log 2>/dev/null || true
  exit 1
fi
