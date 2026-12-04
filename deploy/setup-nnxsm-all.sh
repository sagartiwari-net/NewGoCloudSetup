#!/usr/bin/env bash
# Setup nnxsm1-5 (same pattern as working nnxsm2). Fixes nginx 404 on those hosts.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BASE="${BASE:-/www/wwwroot/gt4rents.com}"

TOOLS=(nnxsm1 nnxsm2 nnxsm3 nnxsm4 nnxsm5)

echo "=== SQL websites + cookie copy from nxsmN ==="
if [[ ! -f "${BASE}/_secrets/mysql.env" ]]; then
  echo "Missing ${BASE}/_secrets/mysql.env"
  exit 1
fi
# shellcheck disable=SC1091
set -a
source "${BASE}/_secrets/mysql.env"
set +a
mysql -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" \
  -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}" \
  "${GT4RENTS_MYSQL_DB:-gt4rents}" < "${ROOT}/deploy/add-nnxsm-all.sql"

echo "=== nginx Method B for nxsm + nnxsm ==="
chmod +x "${ROOT}/deploy/fix-nox-nxsm-nginx.sh"
"${ROOT}/deploy/fix-nox-nxsm-nginx.sh"

echo "=== build + systemd nnxsm1-5 ==="
chmod +x "${ROOT}/deploy/build-one.sh" "${ROOT}/deploy/install-systemd-tool.sh"
for sub in "${TOOLS[@]}"; do
  echo "---- ${sub} ----"
  "${ROOT}/deploy/build-one.sh" "${sub}"
  "${ROOT}/deploy/install-systemd-tool.sh" "${sub}"
done

echo "=== probe (expect 403 JSON, not nginx 404) ==="
sleep 1
for sub in "${TOOLS[@]}"; do
  h="${sub}.upays.in"
  code="$(curl -sk -o /dev/null -w '%{http_code}' --http1.1 --max-time 8 --resolve "${h}:443:127.0.0.1" "https://${h}/" || true)"
  dbg="$(curl -sk --http1.1 --max-time 5 --resolve "${h}:443:127.0.0.1" "https://${h}/__gt4port" || true)"
  echo "${h} home=${code} [${dbg//$'\n'/}]"
done

echo "OK: open access links for nnxsm1..5 → /analytics/overview/?searchType=domain"
echo "Example: https://nnxsm1.upays.in/analytics/overview/?searchType=domain"
