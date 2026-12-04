#!/usr/bin/env bash
# Deploy 5StarSeoTools Semrush fssm1 + fssm2 (recloud, product id 5).
# Run on server after git pull:
#   cd /www/wwwroot/gt4rents.com/_repo && chmod +x deploy/setup-fssm.sh && ./deploy/setup-fssm.sh
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BASE="${BASE:-/www/wwwroot/gt4rents.com}"
TOOLS=(fssm1 fssm2)

echo "=== SQL websites + product 5 ==="
if [[ ! -f "${BASE}/_secrets/mysql.env" ]]; then
  echo "Missing ${BASE}/_secrets/mysql.env"
  exit 1
fi
# shellcheck disable=SC1091
set -a
source "${BASE}/_secrets/mysql.env"
set +a
export TOOL_PUBLIC_SCHEME="${TOOL_PUBLIC_SCHEME:-https}"
mysql -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" \
  -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}" \
  "${GT4RENTS_MYSQL_DB:-gt4rents}" < "${ROOT}/deploy/add-fssm.sql"

echo "=== nginx Method B ==="
chmod +x "${ROOT}/deploy/fix-fssm-nginx.sh"
"${ROOT}/deploy/fix-fssm-nginx.sh"

echo "=== build + systemd ==="
chmod +x "${ROOT}/deploy/build-one.sh" "${ROOT}/deploy/install-systemd-tool.sh"
for sub in "${TOOLS[@]}"; do
  echo "---- ${sub} ----"
  "${ROOT}/deploy/build-one.sh" "${sub}"
  "${ROOT}/deploy/install-systemd-tool.sh" "${sub}"
done

echo "=== probe (expect 403 access_denied JSON, not nginx 404) ==="
sleep 1
for sub in "${TOOLS[@]}"; do
  h="${sub}.upays.in"
  code="$(curl -sk -o /dev/null -w '%{http_code}' --http1.1 --max-time 8 --resolve "${h}:443:127.0.0.1" "https://${h}/" || true)"
  dbg="$(curl -sk --http1.1 --max-time 5 --resolve "${h}:443:127.0.0.1" "https://${h}/__gt4port" || true)"
  echo "${h} home=${code} [${dbg//$'\n'/}]"
  ss -lptn "sport = :$( [[ $sub == fssm1 ]] && echo 6600 || echo 6601 )" || true
done

echo "OK: panel Recloud → paste PHPSESSID cookie on fssm1 + fssm2 accounts if empty."
echo "Access buttons: fssm1 / fssm2 → https://fssm1.upays.in/home/  https://fssm2.upays.in/home/"
echo "Log: tail -F ${BASE}/fssm1/app.log ${BASE}/fssm2/app.log"
