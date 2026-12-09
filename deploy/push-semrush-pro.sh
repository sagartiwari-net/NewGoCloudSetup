#!/usr/bin/env bash
# Deploy Semrush Auto-Pool (semrush-pro-proxy on :5341 + panel-api + update-panel UI).
# Zero impact on existing tools (:5141 etc.), existing recloud ports, or existing DB settings.
#
# Run ON the server:
#   cd /www/wwwroot/gt4rents.com/_repo
#   git pull origin main
#   chmod +x deploy/push-semrush-pro.sh
#   TELEGRAM_BOT_TOKEN='<your-bot-token>' ./deploy/push-semrush-pro.sh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BASE="/www/wwwroot/gt4rents.com"
PRO_DIR="${BASE}/smrspro"
PRO_PORT="5341"
PRO_DOMAIN="smrspro.upays.in"
cd "${ROOT}"

echo "== 1) Build & restart panel-api (creates account_pool + account_pool_events tables) =="
"${ROOT}/deploy/build-panel.sh"
"${ROOT}/deploy/start-panel-api.sh"

echo "== 2) Build & restart update-panel UI (Auto-Pool Tools sidebar + pages) =="
"${ROOT}/deploy/build-panel-ui.sh"
"${ROOT}/deploy/start-panel-ui.sh"

echo "== 3) Build semrush-pro-proxy → ${PRO_DIR}/semrush-pro-proxy (port ${PRO_PORT}) =="
mkdir -p "${PRO_DIR}"
(
  cd "${ROOT}/tools/semrush-pro-proxy"
  go build -o "${PRO_DIR}/semrush-pro-proxy" .
)
chmod +x "${PRO_DIR}/semrush-pro-proxy"

echo "== 4) Install & start systemd service gt4-smrspro.service (127.0.0.1:${PRO_PORT}) =="
cat > /etc/systemd/system/gt4-smrspro.service <<EOF
[Unit]
Description=Semrush Auto-Pool Proxy (${PRO_DOMAIN} on :${PRO_PORT})
After=network-online.target gt4-panel-api.service
Wants=gt4-panel-api.service

[Service]
Type=simple
WorkingDirectory=${PRO_DIR}
Environment=SEMRUSH_PRO_ADDR=127.0.0.1:${PRO_PORT}
Environment=PANEL_API_URL=http://127.0.0.1:18090
Environment=SEMRUSH_PRO_REQUIRE_ACCESS=1
ExecStart=${PRO_DIR}/semrush-pro-proxy
Restart=always
RestartSec=3
StandardOutput=append:${PRO_DIR}/app.log
StandardError=append:${PRO_DIR}/app.log

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable gt4-smrspro.service
systemctl restart gt4-smrspro.service
sleep 1
systemctl --no-pager --lines=8 status gt4-smrspro.service || true

echo "== 5) Sync nginx host-port map (adds ${PRO_DOMAIN} → ${PRO_PORT} only) & reload nginx =="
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

echo "== 6) Seed Semrush Pro website row (only if missing) & Telegram bot_token (only if empty) =="
if [[ -f "${BASE}/_secrets/mysql.env" ]]; then
  set -a
  # shellcheck disable=SC1091
  source "${BASE}/_secrets/mysql.env"
  set +a

  MYSQL_CMD=(mysql -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}" "${GT4RENTS_MYSQL_DB:-gt4rents}")

  # Insert Semrush Pro website ONLY if domain does not exist yet (zero touch on existing websites/settings)
  "${MYSQL_CMD[@]}" -e "
SET @sem_tool_id := (SELECT id FROM tools WHERE LOWER(name) LIKE '%semrush%' ORDER BY id ASC LIMIT 1);
SET @sem_tool_id := COALESCE(@sem_tool_id, 1);
INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, kind, upstream_url, access_slug)
SELECT @sem_tool_id, 'Semrush Pro', '${PRO_DOMAIN}', LOWER(REPLACE(UUID(), '-', '')), 30, '{\"credits\":50,\"per_min_limit\":10}', 1, 'auto_pool', '', 'smrspro'
FROM DUAL
WHERE NOT EXISTS (SELECT 1 FROM websites WHERE LOWER(TRIM(domain)) = LOWER('${PRO_DOMAIN}'));
SELECT id, name, domain, kind, session_duration FROM websites WHERE LOWER(TRIM(domain)) = LOWER('${PRO_DOMAIN}');
"

  # Set Telegram bot_token ONLY if TELEGRAM_BOT_TOKEN is provided AND settings.bot_token is currently empty/missing
  if [[ -n "${TELEGRAM_BOT_TOKEN:-}" ]]; then
    "${MYSQL_CMD[@]}" -e "
INSERT INTO settings (\`key\`, value)
SELECT 'bot_token', '${TELEGRAM_BOT_TOKEN}'
FROM DUAL
WHERE NOT EXISTS (SELECT 1 FROM settings WHERE \`key\`='bot_token' AND TRIM(COALESCE(value,'')) <> '');
UPDATE settings SET value='${TELEGRAM_BOT_TOKEN}' WHERE \`key\`='bot_token' AND TRIM(COALESCE(value,'')) = '';
SELECT \`key\`, CASE WHEN LENGTH(value)>8 THEN CONCAT(LEFT(value,6),'...OK') ELSE 'EMPTY' END AS status FROM settings WHERE \`key\`='bot_token';
"
  else
    echo "INFO: TELEGRAM_BOT_TOKEN not set in env — skipping bot_token seed (existing settings untouched)."
  fi
else
  echo "WARN: ${BASE}/_secrets/mysql.env not found — skipped MySQL seed."
fi

echo "== 7) Verify listening port ${PRO_PORT} =="
ss -lntp | grep ":${PRO_PORT}\b" || true
echo "DONE! Semrush Pro is live at https://${PRO_DOMAIN} (127.0.0.1:${PRO_PORT})."
echo "Existing Semrush (:5141), recloud tools, and all other DB settings were NOT touched."
