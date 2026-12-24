#!/usr/bin/env bash
# Adds the 10 minute refresh job to a Sell The Trend website. Safe to run again.
#   ./deploy/add-sellthetrend-refresh.sh sllt.prideseotools.com
# The job follows the account whose cookie was saved last in Mapped Accounts.
set -euo pipefail

DOMAIN="${1:-}"
if [[ ! "${DOMAIN}" =~ ^[A-Za-z0-9.:-]+$ ]]; then
  echo "Usage: $0 <website domain as shown in the panel>"
  exit 1
fi
ENV_FILE="${MYSQL_ENV_FILE:-/www/wwwroot/gt4rents.com/_secrets/mysql.env}"
if [[ -f "${ENV_FILE}" ]]; then
  set -a
  # shellcheck disable=SC1090
  source "${ENV_FILE}"
  set +a
fi
MYSQL_BIN="${MYSQL_BIN:-$(command -v mysql || echo /www/server/mysql/bin/mysql)}"
export MYSQL_PWD="${GT4RENTS_MYSQL_PASSWORD:-}"

"${MYSQL_BIN}" -N -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" \
  -u"${GT4RENTS_MYSQL_USER:-gt4rents}" "${GT4RENTS_MYSQL_DB:-gt4rents}" <<SQL
SET @site := (SELECT w.id FROM websites w JOIN tools t ON t.id=w.tool_id
  WHERE LOWER(w.domain)=LOWER('${DOMAIN}') AND LOWER(t.name) LIKE '%sell%trend%' ORDER BY w.id LIMIT 1);
SET @name := (SELECT CONCAT(name, ' refresh') FROM websites WHERE id=@site);
SET @job := (SELECT id FROM automation_jobs WHERE provider='sellthetrend' AND target_website_id=@site ORDER BY id LIMIT 1);
SET @now := DATE_FORMAT(UTC_TIMESTAMP(), '%Y-%m-%dT%H:%i:%sZ');
START TRANSACTION;
INSERT INTO automation_credentials (name, provider, username, password_enc, created_at, updated_at)
  SELECT @name, 'sellthetrend', 'cookie only', '', @now, @now FROM DUAL WHERE @site IS NOT NULL AND @job IS NULL;
INSERT INTO automation_jobs (name, provider, credential_id, target_website_id, target_account_id, interval_minutes, enabled, run_requested, next_run_at, last_run_at, last_result, last_reason, created_at, updated_at, job_kind)
  SELECT @name, 'sellthetrend', LAST_INSERT_ID(), @site, 0, 10, 1, 0, @now, '', '', '', @now, @now, 'tool' FROM DUAL WHERE @site IS NOT NULL AND @job IS NULL;
COMMIT;
SELECT CASE WHEN @site IS NULL THEN 'No Sell The Trend website with this domain in the panel'
            WHEN @job IS NOT NULL THEN CONCAT('Already there: job ', @job)
            ELSE CONCAT('Added: ', @name) END;
SELECT CONCAT('Accounts on this website: ', COUNT(*)) FROM accounts WHERE website_id=@site;
SQL
