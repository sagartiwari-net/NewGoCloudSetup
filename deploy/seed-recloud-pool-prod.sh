#!/usr/bin/env bash
# Seed Semrush Recloud Pool (website smrsrcp) credentials + force panel ensure slots,
# then kick automation jobs so cookies fill from login.
#
# Run ON the server AFTER git pull + push-recloud-pool.sh:
#   cd /www/wwwroot/gt4rents.com/_repo
#   # once: create /www/wwwroot/gt4rents.com/_secrets/recloud-pool-creds.env (see below)
#   ./deploy/seed-recloud-pool-prod.sh
#
# Optional cookie import (from Mac local export):
#   scp /tmp/rcp_slots_export.json root@SERVER:/tmp/rcp_slots_export.json
#   IMPORT_COOKIES=/tmp/rcp_slots_export.json ./deploy/seed-recloud-pool-prod.sh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BASE="/www/wwwroot/gt4rents.com"
CREDS_ENV="${BASE}/_secrets/recloud-pool-creds.env"
MYSQL_ENV="${BASE}/_secrets/mysql.env"

if [[ ! -f "${MYSQL_ENV}" ]]; then
  echo "Missing ${MYSQL_ENV}"
  exit 1
fi
# shellcheck disable=SC1091
set -a
source "${MYSQL_ENV}"
set +a

if [[ ! -f "${CREDS_ENV}" ]]; then
  cat > "${CREDS_ENV}" <<'EOF'
# Recloud pool automation portal logins (edit then re-run seed script)
export SEOSHOPE_USER='sanatanvaani'
export SEOSHOPE_PASS='sanatanvaani'
export NOX_USER='gebilalge73'
export NOX_PASS='Best@73786'
export AZAD_USER='uzairejaz.seo@gmail.com'
export AZAD_PASS='uzair@123'
# Amz Semrush Pool (sr02) only — do NOT overwrite AmzToolsConsultant Keepa/Home/Shared login.
export AMZ_SR02_USER='SAN_726'
export AMZ_SR02_PASS='7nFMMUcH9'
EOF
  chmod 600 "${CREDS_ENV}"
  echo "Wrote ${CREDS_ENV} — review passwords if needed"
fi
# shellcheck disable=SC1091
set -a
source "${CREDS_ENV}"
set +a
# Back-compat if older env still has AMZ_USER/AMZ_PASS only.
export AMZ_SR02_USER="${AMZ_SR02_USER:-${AMZ_USER:-SAN_726}}"
export AMZ_SR02_PASS="${AMZ_SR02_PASS:-${AMZ_PASS:-}}"

MYSQL=(mysql -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}" \
  -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}" "${GT4RENTS_MYSQL_DB:-gt4rents}")

WID="$("${MYSQL[@]}" -N -e "
SELECT id FROM websites
WHERE LOWER(COALESCE(kind,''))='recloud_pool'
  AND (LOWER(TRIM(COALESCE(access_slug,'')))='smrsrcp' OR LOWER(TRIM(domain)) LIKE '%smrsrcp%')
ORDER BY id ASC LIMIT 1;
" | tr -d '[:space:]')"
if [[ -z "${WID}" ]]; then
  echo "No smrsrcp recloud_pool website — run deploy/push-recloud-pool.sh first"
  exit 1
fi
echo "website_id=${WID}"

echo "== encrypt + upsert automation credentials =="
ENC_BIN="${BASE}/smrsrcp/encrypt-automation-secret"
mkdir -p "${BASE}/smrsrcp"
cat > /tmp/encrypt_automation_secret.go <<'EOF'
package main
import (
  "crypto/aes"
  "crypto/cipher"
  "crypto/rand"
  "crypto/sha256"
  "encoding/base64"
  "fmt"
  "os"
)
func main() {
  plain := ""
  if len(os.Args) > 1 {
    plain = os.Args[1]
  }
  raw := os.Getenv("GT4RENTS_AUTOMATION_KEY")
  if raw == "" {
    raw = "panel-automation-sqlite-test-key"
  }
  sum := sha256.Sum256([]byte(raw))
  block, err := aes.NewCipher(sum[:])
  if err != nil { panic(err) }
  gcm, err := cipher.NewGCM(block)
  if err != nil { panic(err) }
  nonce := make([]byte, gcm.NonceSize())
  if _, err := rand.Read(nonce); err != nil { panic(err) }
  fmt.Print(base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte(plain), nil)))
}
EOF
(
  cd /tmp
  go build -o "${ENC_BIN}" encrypt_automation_secret.go
)

upsert_cred() {
  local name="$1" provider="$2" user="$3" pass="$4"
  local enc
  enc="$(GT4RENTS_AUTOMATION_KEY="${GT4RENTS_AUTOMATION_KEY:-}" "${ENC_BIN}" "${pass}")"
  local now
  now="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  local id
  id="$("${MYSQL[@]}" -N -e "SELECT id FROM automation_credentials WHERE provider='${provider}' ORDER BY id LIMIT 1;" | tr -d '[:space:]')"
  if [[ -n "${id}" ]]; then
    "${MYSQL[@]}" -e "UPDATE automation_credentials SET name='${name}', username='${user}', password_enc='${enc}', updated_at='${now}' WHERE id=${id};"
    echo "updated credential #${id} ${provider} user=${user}"
  else
    "${MYSQL[@]}" -e "INSERT INTO automation_credentials (name, provider, username, password_enc, created_at, updated_at)
      VALUES ('${name}','${provider}','${user}','${enc}','${now}','${now}');"
    echo "inserted credential ${provider} user=${user}"
  fi
}

upsert_cred "Seoshope Main" "seoshope" "${SEOSHOPE_USER}" "${SEOSHOPE_PASS}"
upsert_cred "NoxTools Main" "noxtools" "${NOX_USER}" "${NOX_PASS}"
upsert_cred "Azad Main" "azad" "${AZAD_USER}" "${AZAD_PASS}"
# Separate from AmzToolsConsultant (Keepa/Home/Shared) — never upsert provider amztoolsconsultant here.
upsert_cred "Amz Semrush Pool" "amz_sr02" "${AMZ_SR02_USER}" "${AMZ_SR02_PASS}"

echo "== remove Markhor from recloud pool (slots + disable jobs) =="
"${MYSQL[@]}" -e "
DELETE FROM recloud_pool_slots
WHERE website_id=${WID}
  AND (LOWER(COALESCE(upstream_url,'')) LIKE '%markhorseotool.com%' OR COALESCE(pool_group,'')='markhor_semrush');
UPDATE automation_jobs
SET enabled=0, run_requested=0, queued_cause='', updated_at=UTC_TIMESTAMP()
WHERE provider='markhor' AND enabled=1
  AND LOWER(TRIM(name)) IN ('markhor home','markhor semrush pool','markhor semrush 1');
"

echo "== rebuild/restart panel-api so ensure* seeds all Server URLs =="
"${ROOT}/deploy/build-panel.sh"
"${ROOT}/deploy/start-panel-api.sh"
echo "== rebuild/restart panel UI (Run Auto buttons on Recloud Pool) =="
"${ROOT}/deploy/build-panel-ui.sh"
"${ROOT}/deploy/start-panel-ui.sh"
sleep 2

echo "== slots after ensure =="
"${MYSQL[@]}" -e "
SELECT id, label, COALESCE(pool_group,'') AS g, upstream_url, status, CHAR_LENGTH(cookie) AS cookie_len, automation_job_id
FROM recloud_pool_slots WHERE website_id=${WID}
ORDER BY
  CASE
    WHEN label LIKE 'Server 1%' THEN 1 WHEN label LIKE 'Server 2%' THEN 2 WHEN label LIKE 'Server 3%' THEN 3
    WHEN label LIKE 'Server 4%' THEN 4 WHEN label LIKE 'Server 5%' THEN 5 WHEN label LIKE 'Server 6%' THEN 6
    WHEN label LIKE 'Server 7%' THEN 7 WHEN label LIKE 'Server 8%' THEN 8 WHEN label LIKE 'Server 9%' THEN 9
    WHEN label LIKE 'Server 10%' THEN 10 WHEN label LIKE 'Server 11%' THEN 11 WHEN label LIKE 'Server 12%' THEN 12
    WHEN label LIKE 'Server 13%' THEN 13 WHEN label LIKE 'Server 14%' THEN 14 WHEN label LIKE 'Server 15%' THEN 15
    WHEN label LIKE 'Server 16%' THEN 16 WHEN label LIKE 'Server 17%' THEN 17 WHEN label LIKE 'Server 18%' THEN 18
    ELSE 99 END, id;
"

if [[ -n "${IMPORT_COOKIES:-}" && -f "${IMPORT_COOKIES}" ]]; then
  echo "== import cookies from ${IMPORT_COOKIES} =="
  IMPORT_COOKIES="${IMPORT_COOKIES}" WID="${WID}" \
  GT4RENTS_MYSQL_HOST="${GT4RENTS_MYSQL_HOST:-127.0.0.1}" \
  GT4RENTS_MYSQL_PORT="${GT4RENTS_MYSQL_PORT:-3306}" \
  GT4RENTS_MYSQL_USER="${GT4RENTS_MYSQL_USER:-gt4rents}" \
  GT4RENTS_MYSQL_PASSWORD="${GT4RENTS_MYSQL_PASSWORD}" \
  GT4RENTS_MYSQL_DB="${GT4RENTS_MYSQL_DB:-gt4rents}" \
  python3 - <<'PY'
import json, os, subprocess
path = os.environ["IMPORT_COOKIES"]
wid = os.environ["WID"]
slots = json.load(open(path))
mysql = [
  "mysql",
  f"-h{os.environ['GT4RENTS_MYSQL_HOST']}",
  f"-P{os.environ['GT4RENTS_MYSQL_PORT']}",
  f"-u{os.environ['GT4RENTS_MYSQL_USER']}",
  f"-p{os.environ['GT4RENTS_MYSQL_PASSWORD']}",
  os.environ["GT4RENTS_MYSQL_DB"],
]
def run(sql: str) -> None:
    subprocess.check_call(mysql + ["-e", sql])
for s in slots:
    label = (s.get("label") or "").replace("'", "''")
    up = (s.get("upstream_url") or "").replace("'", "''")
    cookie = (s.get("cookie") or "").replace("\\", "\\\\").replace("'", "''")
    if not up or not cookie.strip():
        continue
    run(
        "UPDATE recloud_pool_slots SET cookie='%s', status='healthy', last_error='', cooldown_until='', last_checked_at=UTC_TIMESTAMP() "
        "WHERE website_id=%s AND (LOWER(upstream_url)=LOWER('%s') OR label='%s');"
        % (cookie, wid, up, label)
    )
    print("imported", label, up[:48], "bytes", len(s.get("cookie") or ""))
PY
fi

echo "== queue automation tool jobs for website ${WID} =="
# queued_cause must stay short (historically VARCHAR(16); 'seed_recloud_pool_prod' caused ERROR 1406)
"${MYSQL[@]}" -e "
UPDATE automation_jobs
SET running=0, run_cause='', run_requested=1, queued_cause='seed', updated_at=UTC_TIMESTAMP()
WHERE enabled=1
  AND COALESCE(job_kind,'tool') IN ('session','tool')
  AND provider IN ('seoshope','noxtools','azad','amz_sr02')
  AND (COALESCE(job_kind,'tool')='session' OR target_website_id=${WID});
SELECT id, name, provider, job_kind, enabled, run_requested, queued_cause, last_result FROM automation_jobs
WHERE provider IN ('seoshope','markhor','noxtools','azad','amz_sr02','amztoolsconsultant')
ORDER BY provider, job_kind, id;
"

echo "DONE. Wait ~1–3 minutes for automation to fill cookies, then:"
echo "  Panel → Recloud Pool → website Semrush Recloud Pool → Refresh"
echo "  Test access link for smrsrcp (direct URL still needs /access?token=)"
echo "Mughal Server 1/5 have no login automation — import cookies with:"
echo "  IMPORT_COOKIES=/tmp/rcp_slots_export.json ./deploy/seed-recloud-pool-prod.sh"
