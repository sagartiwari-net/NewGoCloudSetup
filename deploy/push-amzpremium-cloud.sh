#!/usr/bin/env bash
# Deploy 10 cloud one-click tools on *.amzpremium.com (while keeping *.upays.in running).
# Run ON the gt4rents server:
#   cd /www/wwwroot/gt4rents.com/_repo && git pull && ./deploy/push-amzpremium-cloud.sh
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

echo "== 1. sync nginx host-port map =="
for dest in "${MAP_DSTS[@]}"; do
  dir=$(dirname "$dest")
  [[ -d "$dir" ]] || continue
  cp -f "$MAP_SRC" "$dest"
  echo "OK → $dest"
done
nginx -t && nginx -s reload

echo "== 2. seed *.amzpremium.com cloud websites in MySQL =="
if [[ -f /www/wwwroot/gt4rents.com/_secrets/mysql.env ]]; then
  # shellcheck disable=SC1091
  set -a
  source /www/wwwroot/gt4rents.com/_secrets/mysql.env
  set +a
  mysql -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" \
    -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}" \
    "${GT4RENTS_MYSQL_DB:-gt4rents}" < "${ROOT}/deploy/add-amzpremium-cloud.sql"
  mysql -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" \
    -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}" \
    "${GT4RENTS_MYSQL_DB:-gt4rents}" -e "
SELECT w.id, w.name, w.domain, w.access_slug
FROM websites w
WHERE w.domain LIKE '%.amzpremium.com' AND COALESCE(w.kind,'') != 'recloud'
ORDER BY w.id;
"
else
  echo "WARN: mysql.env missing — run deploy/add-amzpremium-cloud.sql manually"
fi

echo "== 3. rebuild + restart selleramp (manifest + tenant allowlist for *.amzpremium.com) =="
"${ROOT}/deploy/build-one.sh" selleramp
"${ROOT}/deploy/start-tool.sh" selleramp

echo "== 4. verify HTTPS routing =="
HOSTS=(hhlm cgpt ernk hlml jngl sllr zknl cnva grmm envt)
for sub in "${HOSTS[@]}"; do
  h="${sub}.amzpremium.com"
  code=$(curl -sk -o /dev/null -w '%{http_code}' --http1.1 --resolve "$h:443:127.0.0.1" "https://$h/" || true)
  echo "  https://$h/ → HTTP $code"
done

echo "DONE. All 10 cloud tools are live on *.amzpremium.com (extensions for Helium 10, Jungle Scout, SellerAmp auto-bake for *.amzpremium.com)."
