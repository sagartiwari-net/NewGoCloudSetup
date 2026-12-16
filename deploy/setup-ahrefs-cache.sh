#!/usr/bin/env bash
# "Ahrefs with cache" (neref.upays.in, port 5391). Run on the server, as root, after `git pull`.
# Safe to run again. Does NOT touch the old Ahrefs (refs, 5291) or the Bar extension.
#   1. writes the shared store secret for the Bar API and the new tool
#   2. rebuilds the Bar API (old binary kept as ahrefs-bar-api.prev) and restarts it
#   3. builds the new tool and installs it as service gt4-neref
# The panel is built separately (commands printed at the end).
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BASE="/www/wwwroot/gt4rents.com"
SECRETS="${BASE}/_secrets"
BAR_ENV="${SECRETS}/ahrefs-bar-api.env"
TOOL_ENV="${SECRETS}/neref.env"
BAR_BIN="${BASE}/ahrefs-bar-api/ahrefs-bar-api"
CACHE_DIR="${CACHE_DIR:-/data/ahrefs-cache}"

[[ "$(id -u)" -eq 0 ]] || { echo "Run as root"; exit 1; }
[[ -f "${BAR_ENV}" && -x "${BAR_BIN}" ]] || { echo "Bar API is not installed here (${BAR_ENV}, ${BAR_BIN})"; exit 1; }
mountpoint -q /data || { echo "/data is not mounted; refusing to fill the system disk"; exit 1; }

echo "== shared store secret"
SECRET="$(sed -n 's/^AHREFS_BAR_STORE_SECRET=//p' "${BAR_ENV}" | tail -1)"
if [[ -z "${SECRET}" ]]; then
  SECRET="$(openssl rand -hex 24)"
  printf '\nAHREFS_BAR_STORE_SECRET=%s\n' "${SECRET}" >>"${BAR_ENV}"
fi

echo "== settings for the new tool: ${TOOL_ENV}"
if [[ ! -f "${TOOL_ENV}" ]]; then
  umask 077
  cat >"${TOOL_ENV}" <<ENV
AHREFS_CACHE_DIR=${CACHE_DIR}
AHREFS_CACHE_DOMAIN_GB=350
AHREFS_CACHE_KEYWORD_GB=50
AHREFS_BARSTORE_URL=http://127.0.0.1:8088
AHREFS_BAR_STORE_SECRET=${SECRET}
AHREFS_BATCH_MERGE=1
ENV
fi
mkdir -p "${CACHE_DIR}"

echo "== Bar API"
( cd "${ROOT}/ahrefs/server" && go build -o "${BAR_BIN}.new" . )
cp -p "${BAR_BIN}" "${BAR_BIN}.prev"
mv "${BAR_BIN}.new" "${BAR_BIN}"
chmod 755 "${BAR_BIN}"
systemctl restart ahrefs-bar-api.service
sleep 3
code="$(curl -s -o /dev/null -w '%{http_code}' -X POST -H "X-Store-Secret: ${SECRET}" -d '{}' http://127.0.0.1:8088/internal/store/get || true)"
if [[ "${code}" != "400" ]]; then
  echo "Bar did not come up with the shared store (HTTP ${code}). Roll back:"
  echo "  cp ${BAR_BIN}.prev ${BAR_BIN} && systemctl restart ahrefs-bar-api.service"
  exit 1
fi

echo "== new tool"
"${ROOT}/deploy/build-one.sh" neref
"${ROOT}/deploy/install-systemd-tool.sh" neref
sleep 2
systemctl --no-pager --lines=15 status gt4-neref.service || true

cat <<TXT

Next:
  1. Panel:  ${ROOT}/deploy/build-panel.sh && ${ROOT}/deploy/build-panel-ui.sh && ${ROOT}/deploy/install-systemd-panel.sh
  2. Nginx:  cp ${ROOT}/deploy/nginx-host-port.map.conf /www/server/panel/vhost/nginx/gt4rents-host-port.map.conf
             nginx -t && nginx -s reload
  3. In the panel: cookie + user agent for "Ahrefs with cache", product mapping, Access page permission.
Log: ${BASE}/neref/app.log
TXT
