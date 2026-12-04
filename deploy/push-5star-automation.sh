#!/usr/bin/env bash
# Deploy 5StarSeoTools automation (Home-only → Storage + fssm1; fssm2 via cookie pool).
# Run ON the gt4rents server:
#   cd /www/wwwroot/gt4rents.com/_repo && git pull && chmod +x deploy/push-5star-automation.sh && ./deploy/push-5star-automation.sh
#
# On panel-api start: credential + single Home session job; drops any leftover Semrush tool jobs.
# Cookie pool fssm2 ← fssm1 is ensured (or keep the one set in the panel).
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "${ROOT}"

echo "== build panel-api =="
"${ROOT}/deploy/build-panel.sh"

echo "== restart panel-api =="
"${ROOT}/deploy/start-panel-api.sh"

echo "== verify 5starseotools jobs (after API boot seed) =="
if [[ -f /www/wwwroot/gt4rents.com/_secrets/mysql.env ]]; then
  # shellcheck disable=SC1091
  set -a
  source /www/wwwroot/gt4rents.com/_secrets/mysql.env
  set +a
  sleep 2
  mysql -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" \
    -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}" \
    "${GT4RENTS_MYSQL_DB:-gt4rents}" -e "
SELECT c.id AS cred_id, c.name AS cred, c.username, j.id AS job_id, j.name, j.job_kind, j.enabled, j.interval_minutes, w.domain
FROM automation_credentials c
LEFT JOIN automation_jobs j ON j.credential_id=c.id
LEFT JOIN websites w ON w.id=j.target_website_id
WHERE c.provider='5starseotools'
ORDER BY j.job_kind DESC, j.id;
SELECT follower.access_slug AS follower, source.access_slug AS source
FROM account_cookie_links l
JOIN accounts follower ON follower.id=l.follower_account_id
JOIN accounts source ON source.id=l.source_account_id
WHERE source.access_slug='fssm1' OR follower.access_slug='fssm2';
" || echo "SQL verify skipped"
else
  echo "mysql.env missing — open panel Automation → Jobs after API restart"
fi

echo "DONE. Panel → Automation → Jobs: Run 5StarSeoTools Home (writes Storage + fssm1)."
