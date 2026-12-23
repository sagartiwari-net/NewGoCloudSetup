#!/usr/bin/env bash
# Adds Tanveer one-click hosts to the live nginx host maps, then seeds panel rows.
# Wildcard *.prideseotools.com already exists — no new aaPanel site.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BASE="/www/wwwroot/gt4rents.com"
MAP_SRC="${ROOT}/deploy/nginx-host-port.map.conf"

MAPS=(
  /www/server/panel/vhost/nginx/gt4rents-host-port.map.conf
  /www/server/panel/vhost/nginx/nginx-host-port.map.conf
  /www/server/panel/vhost/nginx/extension/nginx-host-port.map.conf
  /www/server/nginx/conf/nginx-host-port.map.conf
)

hosts=(
  "nswr.prideseotools.com 4931"
  "cnva.prideseotools.com 4501"
  "cgpt.prideseotools.com 5151"
  "envt.prideseotools.com 5261"
  "grmm.prideseotools.com 4911"
  "hhlm.prideseotools.com 5201"
  "jspr.prideseotools.com 4511"
  "jngl.prideseotools.com 5211"
  "lnrd.prideseotools.com 4601"
  "plct.prideseotools.com 4611"
  "qllb.prideseotools.com 5311"
  "sllr.prideseotools.com 5161"
  "sstc.prideseotools.com 4661"
  "smlr.prideseotools.com 5071"
  "spyf.prideseotools.com 4941"
  "stry.prideseotools.com 4551"
  "wrth.prideseotools.com 5321"
  "zknl.prideseotools.com 5251"
  "sllt.prideseotools.com 4591"
  "brsg.prideseotools.com 5281"
)

if [[ ! -f "${MAP_SRC}" ]]; then
  echo "Missing ${MAP_SRC}"
  exit 1
fi

STAMP="$(date +%Y%m%d%H%M%S)"
BACKUPS="/root/nginx-map-backup-pride-${STAMP}"
mkdir -p "${BACKUPS}"
changed=()
n=0
for f in "${MAPS[@]}"; do
  n=$((n + 1))
  [[ -f "${f}" ]] || continue
  cp -a "${f}" "${BACKUPS}/${n}.conf"
  changed+=("${n}:${f}")
  for row in "${hosts[@]}"; do
    host="${row%% *}"
    port="${row##* }"
    if grep -qE "^[[:space:]]*${host//./\\.}[[:space:]]" "${f}"; then
      continue
    fi
    if grep -qE '^[[:space:]]*smrspro\.prideseotools\.com[[:space:]]' "${f}"; then
      sed -i "/^[[:space:]]*smrspro\.prideseotools\.com[[:space:]]/a\\    ${host}    ${port};" "${f}"
    else
      echo "    ${host}    ${port};" >> "${f}"
    fi
    echo "added ${host} → ${f}"
  done
done

if ! nginx -t; then
  echo "nginx -t failed: putting the old maps back"
  for item in "${changed[@]}"; do cp -a "${BACKUPS}/${item%%:*}.conf" "${item#*:}"; done
  exit 1
fi
/etc/init.d/nginx reload

"${ROOT}/deploy/build-panel.sh"
"${ROOT}/deploy/start-panel-api.sh"

if [[ -f "${BASE}/_secrets/mysql.env" ]]; then
  # shellcheck disable=SC1091
  set -a
  source "${BASE}/_secrets/mysql.env"
  set +a
  MYSQL_BIN="$(command -v mysql || true)"
  if [[ -z "${MYSQL_BIN}" && -x /www/server/mysql/bin/mysql ]]; then
    MYSQL_BIN="/www/server/mysql/bin/mysql"
  fi
  "${MYSQL_BIN}" -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" \
    -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}" \
    "${GT4RENTS_MYSQL_DB:-gt4rents}" < "${ROOT}/deploy/add-prideseotools-tools.sql"
fi

for row in "${hosts[@]}"; do
  host="${row%% *}"
  curl -sk -o /dev/null -w "${host} https %{http_code}\n" --resolve "${host}:443:127.0.0.1" "https://${host}/" || true
done
echo "Old maps: ${BACKUPS}"
echo "OK: Tanveer one-click hosts mapped. Map cookies on each new website in the panel."
