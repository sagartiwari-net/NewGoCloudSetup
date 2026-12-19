#!/usr/bin/env bash
# Stop unused classic recloud proxies and remove those panel rows.
# Keeps AmzToolsConsultant classic recloud (amzc*) and the Semrush recloud pool.
# Also keeps pool automations that still feed smrsrcp, including Seoshope Home.
set -euo pipefail

BASE="/www/wwwroot/gt4rents.com"
MYSQL_ENV="${BASE}/_secrets/mysql.env"
if [[ ! -f "${MYSQL_ENV}" ]]; then
  echo "Missing ${MYSQL_ENV}"
  exit 1
fi
# shellcheck disable=SC1091
set -a
source "${MYSQL_ENV}"
set +a

MYSQL_BIN="$(command -v mysql || true)"
if [[ -z "${MYSQL_BIN}" && -x /www/server/mysql/bin/mysql ]]; then
  MYSQL_BIN="/www/server/mysql/bin/mysql"
fi
if [[ -z "${MYSQL_BIN}" ]]; then
  echo "mysql client not found"
  exit 1
fi

mysql_cmd() {
  "${MYSQL_BIN}" -N -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" \
    -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}" "${GT4RENTS_MYSQL_DB:-gt4rents}" "$@"
}

units=(
  azsm2 azsm3 azsm4 azsm5 azsmaud1 azkwfind azgram azleo azrewritify azjasper azquill
  markhsm1 markhsm2 markhenv markhgram markhquill markhgpt markhke markhuber markhanswer
  fssm1 fssm2
  nxsm1 nxsm2 nxsm3 nxsm4 nxsm5
  nnxsm1 nnxsm2 nnxsm3 nnxsm4 nnxsm5
  nxaud1 nxaud2 nxaud3
  shsm1 shsm2
  tbaazarsm tbaazaraudit
  ryksm1 rykmj rykcp rykus rykgm ryken ryksb ryksf rykns ryksz02 ryksw
)

echo "== stop unused recloud services =="
for sub in "${units[@]}"; do
  unit="gt4-${sub}.service"
  if systemctl list-unit-files "${unit}" --no-legend 2>/dev/null | grep -q "${unit}"; then
    systemctl disable --now "${unit}" >/dev/null 2>&1 || systemctl stop "${unit}" >/dev/null 2>&1 || true
    echo "stopped ${unit}"
  else
    echo "skip ${unit} (not installed)"
  fi
done

echo "== retire unused automation jobs =="
mysql_cmd -e "
DELETE FROM automation_job_sites
 WHERE job_id IN (
   SELECT id FROM automation_jobs
    WHERE LOWER(TRIM(name)) IN (
      '5starseotools home','azad grammarly','azad jasper','azad kwfinder','azad leonardo',
      'azad quillbot','azad rewritify','azad semrush 2','azad semrush 5','azad semrush audit 1',
      'markhor home','markhor semrush 1','markhor semrush pool','noxtools home',
      'noxtools semrush 1','noxtools semrush 2','noxtools semrush 3','noxtools semrush 4','noxtools semrush 5',
      'noxtools site audit 1','noxtools site audit 2','noxtools site audit 3',
      'rankytools home','rankytools semrush',
      'toolbaazar home','toolbaazar semrush','toolbaazar site audit'
    )
 );
DELETE FROM automation_jobs
 WHERE LOWER(TRIM(name)) IN (
   '5starseotools home','azad grammarly','azad jasper','azad kwfinder','azad leonardo',
   'azad quillbot','azad rewritify','azad semrush 2','azad semrush 5','azad semrush audit 1',
   'markhor home','markhor semrush 1','markhor semrush pool','noxtools home',
   'noxtools semrush 1','noxtools semrush 2','noxtools semrush 3','noxtools semrush 4','noxtools semrush 5',
   'noxtools site audit 1','noxtools site audit 2','noxtools site audit 3',
   'rankytools home','rankytools semrush',
   'toolbaazar home','toolbaazar semrush','toolbaazar site audit'
 );
"

echo "== remove unused classic recloud websites =="
mysql_cmd -e "
CREATE TEMPORARY TABLE retire_recloud_ids AS
SELECT id FROM websites
 WHERE kind='recloud'
   AND LOWER(domain) NOT LIKE 'amzc%';

DELETE FROM automation_job_sites
 WHERE website_id IN (SELECT id FROM retire_recloud_ids);
DELETE FROM automation_jobs
 WHERE target_website_id IN (SELECT id FROM retire_recloud_ids)
   AND LOWER(TRIM(name)) NOT IN (
     'nox semrush pool','nox site audit pool','azad semrush pool',
     'seoshope semrush pool','seoshope site audit pool','amz semrush pool (sr02)'
   );
DELETE FROM account_cookie_links
 WHERE follower_account_id IN (SELECT id FROM accounts WHERE website_id IN (SELECT id FROM retire_recloud_ids))
    OR source_account_id IN (SELECT id FROM accounts WHERE website_id IN (SELECT id FROM retire_recloud_ids));
DELETE FROM accounts WHERE website_id IN (SELECT id FROM retire_recloud_ids);
DELETE FROM products WHERE website_id IN (SELECT id FROM retire_recloud_ids);
DELETE FROM operator_websites WHERE website_id IN (SELECT id FROM retire_recloud_ids);
DELETE FROM panel_users WHERE website_id IN (SELECT id FROM retire_recloud_ids);
DELETE FROM websites WHERE id IN (SELECT id FROM retire_recloud_ids);
"

echo "== remaining automation jobs =="
mysql_cmd -e "SELECT id, name, provider, enabled FROM automation_jobs ORDER BY provider, id;"
echo "== remaining recloud websites =="
mysql_cmd -e "SELECT id, name, domain, kind FROM websites WHERE kind IN ('recloud','recloud_pool') ORDER BY kind, domain;"
echo "OK: classic recloud now keeps only AmzToolsConsultant. Semrush recloud pool stays."
