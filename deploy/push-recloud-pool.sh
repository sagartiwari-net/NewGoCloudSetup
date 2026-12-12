#!/usr/bin/env bash
# Deploy Semrush Recloud Pool (recloud-pool-proxy on :5351 + panel-api + panel UI).
# Security gate ON (REQUIRE_ACCESS_GATE=true). Panel Access tab → /access?token=...
#
# Run ON the gt4rents server AFTER git pull:
#   cd /www/wwwroot/gt4rents.com/_repo
#   git pull origin main
#   chmod +x deploy/push-recloud-pool.sh
#   ./deploy/push-recloud-pool.sh
#
# Optional env overrides:
#   RCP_DOMAIN=smrsrcp.upays.in RCP_PORT=5351 ./deploy/push-recloud-pool.sh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BASE="/www/wwwroot/gt4rents.com"
RCP_DIR="${BASE}/smrsrcp"
RCP_PORT="${RCP_PORT:-5351}"
RCP_DOMAIN="${RCP_DOMAIN:-smrsrcp.upays.in}"
RCP_SLUG="${RCP_SLUG:-smrsrcp}"
cd "${ROOT}"

echo "== 1) Build & restart panel-api (recloud_pool + Markhor/Seoshope cookie-first) =="
"${ROOT}/deploy/build-panel.sh"
"${ROOT}/deploy/start-panel-api.sh"

echo "== 2) Build & restart panel UI (Recloud Pool page) =="
"${ROOT}/deploy/build-panel-ui.sh"
"${ROOT}/deploy/start-panel-ui.sh"

echo "== 3) Build recloud-pool-proxy → ${RCP_DIR}/recloud-pool-proxy (port ${RCP_PORT}) =="
mkdir -p "${RCP_DIR}/cdn-cache"
(
  cd "${ROOT}/tools/recloud-pool-proxy"
  go build -o "${RCP_DIR}/recloud-pool-proxy" .
)
chmod +x "${RCP_DIR}/recloud-pool-proxy"

WEBSITE_ID=""
if [[ -f "${BASE}/_secrets/mysql.env" ]]; then
  # shellcheck disable=SC1091
  set -a
  source "${BASE}/_secrets/mysql.env"
  set +a
  WEBSITE_ID="$(mysql -N -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" \
    -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}" \
    "${GT4RENTS_MYSQL_DB:-gt4rents}" -e "
SELECT id FROM websites
WHERE LOWER(TRIM(domain)) = LOWER('${RCP_DOMAIN}')
   OR (LOWER(COALESCE(kind,'')) = 'recloud_pool' AND LOWER(TRIM(COALESCE(access_slug,''))) = LOWER('${RCP_SLUG}'))
ORDER BY CASE WHEN LOWER(TRIM(domain)) = LOWER('${RCP_DOMAIN}') THEN 0 ELSE 1 END, id ASC
LIMIT 1;
" 2>/dev/null | tr -d '[:space:]' || true)"
fi

echo "== 4) Install & start systemd service gt4-smrsrcp.service (127.0.0.1:${RCP_PORT}) =="
cat > /etc/systemd/system/gt4-smrsrcp.service <<EOF
[Unit]
Description=Semrush Recloud Pool Proxy (${RCP_DOMAIN} on :${RCP_PORT})
After=network-online.target gt4-panel-api.service
Wants=gt4-panel-api.service

[Service]
Type=simple
WorkingDirectory=${RCP_DIR}
Environment=RECLOUD_POOL_ADDR=127.0.0.1:${RCP_PORT}
Environment=PANEL_API_URL=http://127.0.0.1:18090
Environment=REQUIRE_ACCESS_GATE=true
Environment=RECLOUD_POOL_WEBSITE_ID=${WEBSITE_ID}
ExecStart=${RCP_DIR}/recloud-pool-proxy
Restart=always
RestartSec=3
StandardOutput=append:${RCP_DIR}/app.log
StandardError=append:${RCP_DIR}/app.log

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable gt4-smrsrcp.service
systemctl restart gt4-smrsrcp.service
sleep 1
systemctl --no-pager --lines=12 status gt4-smrsrcp.service || true

echo "== 5) Sync nginx host-port map & reload nginx =="
MAP_SRC="${ROOT}/deploy/nginx-host-port.map.conf"
for dst in \
  /www/server/panel/vhost/nginx/nginx-host-port.map.conf \
  /www/server/panel/vhost/nginx/extension/nginx-host-port.map.conf \
  /www/server/nginx/conf/nginx-host-port.map.conf; do
  if [[ -f "${dst}" ]]; then
    cp "${MAP_SRC}" "${dst}"
    echo "Updated ${dst}"
  fi
done
nginx -t && nginx -s reload

echo "== 6) Seed recloud_pool website row (only if missing) =="
if [[ -f "${BASE}/_secrets/mysql.env" ]]; then
  MYSQL_CMD=(mysql -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}" "${GT4RENTS_MYSQL_DB:-gt4rents}")

  "${MYSQL_CMD[@]}" -e "
SET @sem_tool_id := (SELECT id FROM tools WHERE LOWER(name) LIKE '%semrush%' ORDER BY id ASC LIMIT 1);
SET @sem_tool_id := COALESCE(@sem_tool_id, 1);
INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, kind, upstream_url, access_slug)
SELECT @sem_tool_id, 'Semrush Recloud Pool', '${RCP_DOMAIN}', LOWER(REPLACE(UUID(), '-', '')), 30,
       '{\"credits\":50,\"per_min_limit\":10}', 1, 'recloud_pool', '', '${RCP_SLUG}'
FROM DUAL
WHERE NOT EXISTS (
  SELECT 1 FROM websites
  WHERE LOWER(TRIM(domain)) = LOWER('${RCP_DOMAIN}')
     OR (LOWER(COALESCE(kind,'')) = 'recloud_pool' AND LOWER(TRIM(COALESCE(access_slug,''))) = LOWER('${RCP_SLUG}'))
);
UPDATE websites
SET kind='recloud_pool',
    domain='${RCP_DOMAIN}',
    access_slug='${RCP_SLUG}',
    session_security_enabled=1,
    name=CASE WHEN TRIM(COALESCE(name,''))='' THEN 'Semrush Recloud Pool' ELSE name END
WHERE LOWER(TRIM(domain)) = LOWER('${RCP_DOMAIN}')
   OR (LOWER(COALESCE(kind,'')) = 'recloud_pool' AND LOWER(TRIM(COALESCE(access_slug,''))) = LOWER('${RCP_SLUG}'));
SELECT id, name, domain, kind, access_slug, session_security_enabled
FROM websites
WHERE LOWER(TRIM(domain)) = LOWER('${RCP_DOMAIN}')
   OR (LOWER(COALESCE(kind,'')) = 'recloud_pool' AND LOWER(TRIM(COALESCE(access_slug,''))) = LOWER('${RCP_SLUG}'))
ORDER BY id ASC LIMIT 3;
"

  WEBSITE_ID="$(mysql -N -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" \
    -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}" \
    "${GT4RENTS_MYSQL_DB:-gt4rents}" -e "
SELECT id FROM websites WHERE LOWER(TRIM(domain)) = LOWER('${RCP_DOMAIN}') ORDER BY id ASC LIMIT 1;
" 2>/dev/null | tr -d '[:space:]' || true)"

  if [[ -n "${WEBSITE_ID}" ]]; then
    # Rewrite systemd unit with concrete website_id, then restart once.
    sed -i "s|^Environment=RECLOUD_POOL_WEBSITE_ID=.*|Environment=RECLOUD_POOL_WEBSITE_ID=${WEBSITE_ID}|" /etc/systemd/system/gt4-smrsrcp.service
    systemctl daemon-reload
    systemctl restart gt4-smrsrcp.service
    echo "Bound RECLOUD_POOL_WEBSITE_ID=${WEBSITE_ID}"
  fi
else
  echo "WARN: ${BASE}/_secrets/mysql.env not found — skipped MySQL seed."
fi

echo "== 7) Verify listening port ${RCP_PORT} =="
ss -lntp | grep ":${RCP_PORT}\b" || true
echo
echo "DONE!"
echo "  Public URL : https://${RCP_DOMAIN}"
echo "  Local bind : 127.0.0.1:${RCP_PORT}"
echo "  Access     : Panel → Access Sites → Semrush Recloud Pool (slug ${RCP_SLUG})"
echo "  Slots UI   : Panel → Recloud Pool"
echo "  Automation : Seoshope / Nox / Markhor / Azad / Amz jobs auto-seed on panel-api start"
echo "  DNS/CF     : point ${RCP_DOMAIN} at this server (aaPanel site already proxied via host-port map)"
