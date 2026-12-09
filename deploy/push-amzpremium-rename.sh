#!/usr/bin/env bash
# Rename OUR amzpremium.com sites with a "[amzpremium.com] " tag so they are not confused
# with amzpremiumsoftware.com sites. Websites, accounts and products only. No cookie/pool/port changes.
# Run ON the gt4rents server:
#   cd /www/wwwroot/gt4rents.com/_repo && git pull && ./deploy/push-amzpremium-rename.sh
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "${ROOT}"

SECRETS=/www/wwwroot/gt4rents.com/_secrets/mysql.env
if [[ ! -f "$SECRETS" ]]; then
  echo "ERROR: $SECRETS missing — run deploy/rename-amzpremium-sites.sql manually in MySQL"
  exit 1
fi

# shellcheck disable=SC1090
set -a
source "$SECRETS"
set +a

mysql_run() {
  mysql -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" \
    -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}" \
    "${GT4RENTS_MYSQL_DB:-gt4rents}" "$@"
}

echo "== 1. BEFORE: amzpremium.com websites =="
mysql_run -e "
SELECT w.id, w.name, w.domain
  FROM websites w
 WHERE w.domain LIKE '%.amzpremium.com'
 ORDER BY w.id;"

echo "== 2. apply rename (websites, accounts, products) =="
mysql_run < "${ROOT}/deploy/rename-amzpremium-sites.sql"

echo "== 3. AFTER: amzpremium.com websites + accounts =="
mysql_run -e "
SELECT w.id, w.name, w.domain,
       (SELECT COUNT(*) FROM accounts a WHERE a.website_id = w.id) AS accounts
  FROM websites w
 WHERE w.domain LIKE '%.amzpremium.com'
 ORDER BY w.id;
SELECT COUNT(*) AS still_unprefixed_websites
  FROM websites
 WHERE domain LIKE '%.amzpremium.com' AND name NOT LIKE '[amzpremium.com]%';
SELECT COUNT(*) AS amzpremiumsoftware_untouched
  FROM websites
 WHERE domain LIKE '%.amzpremiumsoftware.com' AND name LIKE '[amzpremium.com]%';"

echo "DONE. amzpremium.com sites are now tagged [amzpremium.com]. amzpremiumsoftware.com names are unchanged."
