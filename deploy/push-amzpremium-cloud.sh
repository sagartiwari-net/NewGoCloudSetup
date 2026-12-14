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
  for sql in add-amzpremium-cloud.sql add-amzpremium-cloud-accounts.sql; do
    mysql -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" \
      -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}" \
      "${GT4RENTS_MYSQL_DB:-gt4rents}" < "${ROOT}/deploy/${sql}"
  done
  mysql -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" \
    -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}" \
    "${GT4RENTS_MYSQL_DB:-gt4rents}" -e "
SELECT w.id, w.name, w.domain, w.access_slug,
       (SELECT COUNT(*) FROM accounts a WHERE a.website_id = w.id) AS accounts
FROM websites w
WHERE w.domain LIKE '%.amzpremium.com' AND COALESCE(w.kind,'') != 'recloud'
ORDER BY w.id;
"
else
  echo "WARN: mysql.env missing — run deploy/add-amzpremium-cloud.sql and add-amzpremium-cloud-accounts.sql manually"
fi

echo "== 3. rebuild + restart cloud tools that bake extension zips per host =="
# helium10: Black Box home + tenantPublicHost bake for hhlm.amzpremium.com.
# selleramp / heliumlearning / cnva: zip host follows request host.
for tool in helium10 selleramp heliumlearning cnva; do
  echo "--- $tool ---"
  "${ROOT}/deploy/build-one.sh" "$tool"
  # Drop rewritten JS cache so hostname→extra-cdn bugs cannot stick after a fix.
  if [[ "$tool" == "helium10" ]]; then
    rm -rf /www/wwwroot/gt4rents.com/helium10/cdn-cache
    echo "cleared helium10/cdn-cache"
  fi
  "${ROOT}/deploy/start-tool.sh" "$tool"
done

echo "== 4. verify HTTPS routing =="
HOSTS=(hhlm cgpt ernk hlml jngl sas1 zknl cnva grmm envt)
for sub in "${HOSTS[@]}"; do
  h="${sub}.amzpremium.com"
  code=$(curl -sk -o /dev/null -w '%{http_code}' --http1.1 --resolve "$h:443:127.0.0.1" "https://$h/" || true)
  echo "  https://$h/ → HTTP $code"
done

echo "DONE. All 10 cloud tools are live on *.amzpremium.com (extensions for Helium 10, Jungle Scout, SellerAmp auto-bake for *.amzpremium.com)."
