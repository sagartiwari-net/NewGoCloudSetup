#!/usr/bin/env bash
# Swap sllr.amzpremium.com -> sas1.amzpremium.com in-place (keeps website id, button slug
# ampsllr, accounts, cookie pools, products, and allowed-sites links untouched).
# Run ON the gt4rents server:
#   cd /www/wwwroot/gt4rents.com/_repo && git pull && ./deploy/rename-amzpremium-sllr.sh
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "${ROOT}"

MAP_SRC="${ROOT}/deploy/nginx-host-port.map.conf"
MAP_DSTS=(
  /www/server/panel/vhost/nginx/gt4rents-host-port.map.conf
  /www/server/panel/vhost/nginx/nginx-host-port.map.conf
  /www/server/panel/vhost/nginx/extension/nginx-host-port.map.conf
  /www/server/nginx/conf/nginx-host-port.map.conf
)

echo "== 1. sync nginx host-port map (sllr -> sas1) =="
for dest in "${MAP_DSTS[@]}"; do
  dir=$(dirname "$dest")
  [[ -d "$dir" ]] || continue
  cp -f "$MAP_SRC" "$dest"
  echo "OK → $dest"
done
nginx -t && nginx -s reload

echo "== 2. update domain in MySQL (in-place, same id & slug) =="
SECRETS=/www/wwwroot/gt4rents.com/_secrets/mysql.env
if [[ ! -f "$SECRETS" ]]; then
  echo "ERROR: $SECRETS missing — run UPDATE manually in MySQL"
  exit 1
fi
# shellcheck disable=SC1090
set -a
source "$SECRETS"
set +a

mysql -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" \
  -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}" \
  "${GT4RENTS_MYSQL_DB:-gt4rents}" -e "
UPDATE websites
   SET domain = 'sas1.amzpremium.com'
 WHERE domain = 'sllr.amzpremium.com';

SELECT id, name, domain, access_slug
  FROM websites
 WHERE domain = 'sas1.amzpremium.com';
"

echo "== 3. verify HTTPS routing =="
code=$(curl -sk -o /dev/null -w '%{http_code}' --http1.1 --resolve "sas1.amzpremium.com:443:127.0.0.1" "https://sas1.amzpremium.com/" || true)
echo "  https://sas1.amzpremium.com/ → HTTP $code"
echo "DONE. Button (ampsllr) and all settings are unchanged; subdomain is now sas1.amzpremium.com."
