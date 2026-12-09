#!/usr/bin/env bash
# Deploy ChatGPT cookie-refresh automation (Ahrefs-style, isolated per site).
# Run ON the gt4rents server:
#   cd /www/wwwroot/gt4rents.com/_repo && git pull && chmod +x deploy/push-chatgpt-automation.sh && ./deploy/push-chatgpt-automation.sh
#
# Isolation: create one credential + one tool job per ChatGPT website.
# Do NOT reuse the same credential across AmzPremium / SeoGroupBuy / T4 / own.
# Skip pooled upays hosts (cgpt.upays.in, amzccg.upays.in, …) — their pool already updates followers.
#
# Suggested first four (manual in panel):
#   Credential "ChatGPT AmzPremium"  → job → cht.amzpremiumsoftware.com  (interval 5)
#   Credential "ChatGPT SeoGroupBuy" → job → cgpt.seogbtools.com         (interval 5)
#   Credential "ChatGPT T4"           → job → cgpt.t4toolz.com            (interval 5)
#   Credential "ChatGPT Own"          → job → your own ChatGPT host        (when ready)
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "${ROOT}"

echo "== build panel-api =="
"${ROOT}/deploy/build-panel.sh"

echo "== build panel UI =="
"${ROOT}/deploy/build-panel-ui.sh"

echo "== restart panel-api + panel-ui =="
"${ROOT}/deploy/start-panel-api.sh"
"${ROOT}/deploy/start-panel-ui.sh"

echo "== list ChatGPT websites (create one credential+job each; skip upays pools) =="
if [[ -f /www/wwwroot/gt4rents.com/_secrets/mysql.env ]]; then
  # shellcheck disable=SC1091
  set -a
  source /www/wwwroot/gt4rents.com/_secrets/mysql.env
  set +a
  sleep 2
  mysql -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" \
    -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}" \
    "${GT4RENTS_MYSQL_DB:-gt4rents}" -e "
SELECT w.id, w.name, w.domain, w.access_slug
FROM websites w
JOIN tools t ON t.id=w.tool_id
WHERE t.slug='chatgpt' OR LOWER(t.name)='chatgpt'
ORDER BY w.domain;

SELECT c.id AS cred_id, c.name AS cred, c.username, j.id AS job_id, j.name, j.enabled, j.interval_minutes, w.domain
FROM automation_credentials c
LEFT JOIN automation_jobs j ON j.credential_id=c.id
LEFT JOIN websites w ON w.id=j.target_website_id
WHERE c.provider='chatgpt'
ORDER BY c.id, j.id;
" || echo "SQL verify skipped"
else
  echo "mysql.env missing — open panel Automation after API restart"
fi

echo "DONE."
echo "Panel → Automation → Credentials: add ChatGPT (password blank), one per site."
echo "Panel → Automation → Jobs: ChatGPT → that credential → that website → interval 5 → Enable."
echo "Paste cookie on Storage or the linked account; Run now once to verify."
