#!/usr/bin/env bash
# Clean test host nnxsm2.upays.in (port 6318) — same code/upstream as nxsm2.
# Run on server:
#   cd /www/wwwroot/gt4rents.com/_repo && git pull && chmod +x deploy/setup-nnxsm2.sh && ./deploy/setup-nnxsm2.sh
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BASE="${BASE:-/www/wwwroot/gt4rents.com}"

echo "=== SQL website + cookie copy from nxsm2 ==="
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
  "${GT4RENTS_MYSQL_DB:-gt4rents}" < "${ROOT}/deploy/add-nnxsm2.sql"

echo "=== nginx map sync ==="
chmod +x "${ROOT}/deploy/fix-nox-nginx-map.sh"
# fix-nox also runs product SQL for all nox — fine
"${ROOT}/deploy/fix-nox-nginx-map.sh" || true

if ! grep -q 'nnxsm2.upays.in' "${ROOT}/deploy/nginx-host-port.map.conf"; then
  echo "ERROR: map missing nnxsm2 — git pull first"
  exit 1
fi
# ensure live copies have nnxsm2 (fix script may have run before pull on old logic)
for dest in \
  /www/server/panel/vhost/nginx/gt4rents-host-port.map.conf \
  /www/server/nginx/conf/nginx-host-port.map.conf
do
  [[ -d "$(dirname "$dest")" ]] || continue
  cp -f "${ROOT}/deploy/nginx-host-port.map.conf" "$dest"
  echo "map → $dest"
done
nginx -t
nginx -s reload

echo "=== build + systemd nnxsm2 only ==="
chmod +x "${ROOT}/deploy/build-one.sh" "${ROOT}/deploy/install-systemd-tool.sh"
"${ROOT}/deploy/build-one.sh" nnxsm2
"${ROOT}/deploy/install-systemd-tool.sh" nnxsm2

echo "=== probe ==="
sleep 1
echo -n "map: "
grep -E 'nnxsm2\.upays\.in' /www/server/panel/vhost/nginx/gt4rents-host-port.map.conf || true
curl -skI --resolve nnxsm2.upays.in:443:127.0.0.1 "https://nnxsm2.upays.in/" | head -12
code="$(curl -sk -o /dev/null -w '%{http_code}' --resolve nnxsm2.upays.in:443:127.0.0.1 "https://nnxsm2.upays.in/" || true)"
echo "public_home_http=$code (expect 403 access_denied JSON, not nginx 404)"
ss -lptn 'sport = :6318' || true
echo "OK: open access link for website nnxsm2.upays.in (slug nnxsm2) → https://nnxsm2.upays.in/analytics/overview/?searchType=domain"
echo "Log: tail -F ${BASE}/nnxsm2/app.log"
