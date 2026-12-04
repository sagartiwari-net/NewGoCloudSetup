#!/usr/bin/env bash
# Remove old nxsm1-5 panel rows; promote nnxsm1-5 as production (buttons stay nxsm1-5).
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BASE="${BASE:-/www/wwwroot/gt4rents.com}"

if [[ ! -f "${BASE}/_secrets/mysql.env" ]]; then
  echo "Missing ${BASE}/_secrets/mysql.env"
  exit 1
fi
# shellcheck disable=SC1091
set -a
source "${BASE}/_secrets/mysql.env"
set +a

echo "=== ensure nnxsm1-5 exist (SQL + apps) ==="
if ! mysql -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" \
  -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}" \
  "${GT4RENTS_MYSQL_DB:-gt4rents}" -N -e \
  "SELECT COUNT(*) FROM websites WHERE domain='nnxsm2.upays.in'" | grep -qx '1'; then
  echo "nnxsm rows missing — run setup-nnxsm-all.sh first"
  chmod +x "${ROOT}/deploy/setup-nnxsm-all.sh"
  "${ROOT}/deploy/setup-nnxsm-all.sh"
fi

echo "=== promote nnxsm → production buttons; delete old nxsm ==="
mysql -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" \
  -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}" \
  "${GT4RENTS_MYSQL_DB:-gt4rents}" < "${ROOT}/deploy/promote-nnxsm-replace-nxsm.sql"

echo "=== stop old nxsm1-5 systemd (keep nnxsm*) ==="
for sub in nxsm1 nxsm2 nxsm3 nxsm4 nxsm5; do
  systemctl disable --now "gt4-${sub}.service" 2>/dev/null || true
  rm -f "/etc/systemd/system/gt4-${sub}.service" \
        "/etc/systemd/system/multi-user.target.wants/gt4-${sub}.service" 2>/dev/null || true
  echo "stopped ${sub}"
done
systemctl daemon-reload 2>/dev/null || true

echo "=== nginx Method B for nnxsm* only; remove old nxsm vhosts ==="
for sub in nxsm1 nxsm2 nxsm3 nxsm4 nxsm5; do
  rm -f "/www/server/panel/vhost/nginx/${sub}.upays.in.conf" 2>/dev/null || true
done
chmod +x "${ROOT}/deploy/fix-nox-nxsm-nginx.sh"
"${ROOT}/deploy/fix-nox-nxsm-nginx.sh"

echo "=== ensure nnxsm services up ==="
chmod +x "${ROOT}/deploy/build-one.sh" "${ROOT}/deploy/install-systemd-tool.sh"
for sub in nnxsm1 nnxsm2 nnxsm3 nnxsm4 nnxsm5; do
  if [[ ! -x "${BASE}/${sub}/app" ]]; then
    "${ROOT}/deploy/build-one.sh" "${sub}"
  fi
  "${ROOT}/deploy/install-systemd-tool.sh" "${sub}"
done

echo "=== probe nnxsm (expect dedicated + 403) ==="
for sub in nnxsm1 nnxsm2 nnxsm3 nnxsm4 nnxsm5; do
  h="${sub}.upays.in"
  code="$(curl -sk -o /dev/null -w '%{http_code}' --http1.1 --max-time 8 --resolve "${h}:443:127.0.0.1" "https://${h}/" || true)"
  dbg="$(curl -sk --http1.1 --max-time 5 --resolve "${h}:443:127.0.0.1" "https://${h}/__gt4port" || true)"
  echo "${h} home=${code} [${dbg//$'\n'/}]"
done

echo "DONE. Panel: only nnxsm*.upays.in with buttons nxsm1-5 (no Test / no old nxsm rows)."
echo "Access links use button nxsmN → domain nnxsmN.upays.in"
