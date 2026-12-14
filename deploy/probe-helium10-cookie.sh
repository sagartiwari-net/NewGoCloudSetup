#!/usr/bin/env bash
# Probe whether Helium mapped cookie works from THIS server (members + pacvue /me).
# Usage:
#   ./deploy/probe-helium10-cookie.sh              # account for hhlm.amzpremium.com
#   ./deploy/probe-helium10-cookie.sh 359          # by account id
#   PROXY='http://user:pass@host:port' ./deploy/probe-helium10-cookie.sh
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
ACC_ID="${1:-}"
SECRETS="/www/wwwroot/gt4rents.com/_secrets/mysql.env"
if [[ -f "$SECRETS" ]]; then
  # shellcheck disable=SC1090
  set -a
  source "$SECRETS"
  set +a
fi
MYSQL=(mysql -h"${GT4RENTS_MYSQL_HOST:-127.0.0.1}" -P"${GT4RENTS_MYSQL_PORT:-3306}"
  -u"${GT4RENTS_MYSQL_USER:-gt4rents}" -p"${GT4RENTS_MYSQL_PASSWORD}"
  "${GT4RENTS_MYSQL_DB:-gt4rents}" -N -B)

if [[ -z "$ACC_ID" ]]; then
  ACC_ID="$("${MYSQL[@]}" -e "
SELECT a.id FROM accounts a
JOIN websites w ON w.id=a.website_id
WHERE w.domain='hhlm.amzpremium.com' AND TRIM(COALESCE(a.cookie,''))<>''
ORDER BY a.id ASC LIMIT 1;")"
fi
if [[ -z "$ACC_ID" ]]; then
  echo "ERROR: no Helium amzpremium account with cookie"
  exit 1
fi

ROW="$("${MYSQL[@]}" -e "
SELECT a.id, a.name,
       LENGTH(TRIM(COALESCE(a.cookie,''))),
       TRIM(COALESCE(NULLIF(TRIM(p.endpoint),''), a.proxy, '')),
       LEFT(a.cookie, 1)
FROM accounts a
LEFT JOIN proxies p ON p.id=a.proxy_id
WHERE a.id=${ACC_ID};")"
echo "account: $ROW"

COOKIE_FILE="$(mktemp)"
HEADER_FILE="$(mktemp)"
trap 'rm -f "$COOKIE_FILE" "$HEADER_FILE"' EXIT

"${MYSQL[@]}" -e "SELECT cookie FROM accounts WHERE id=${ACC_ID};" >"$COOKIE_FILE.raw"
python3 - "$COOKIE_FILE.raw" "$COOKIE_FILE" <<'PY'
import json, re, sys
from urllib.parse import unquote
raw = open(sys.argv[1]).read().strip()
out = sys.argv[2]
if raw.startswith("["):
    arr = json.loads(raw)
elif raw.startswith("{"):
    obj = json.loads(raw)
    arr = obj.get("cookies") or []
else:
    open(out, "w").write(raw)
    print(f"cookie_header_bytes={len(raw)}", flush=True)
    raise SystemExit
best = {}
order = []
def score(c):
    d = (c.get("domain") or "").lstrip(".").lower()
    host_only = bool(c.get("hostOnly"))
    name = c.get("name") or ""
    s = 10
    if d == "members.helium10.com" and host_only:
        s = 100
    elif d == "members.helium10.com":
        s = 90
    elif d.endswith("members.helium10.com"):
        s = 80
    elif d == "helium10.com":
        s = 40
    if name in ("_identity", "sid", "dsik", "_csrf", "securityUpgradeSignedIn") and s >= 80:
        s += 20
    if host_only:
        s += 5
    return s
for c in arr:
    name = (c.get("name") or "").strip()
    val = (c.get("value") or "").strip()
    if not name or not val:
        continue
    s = score(c)
    prev = best.get(name)
    if prev is None or s > prev[0] or (s == prev[0] and float(c.get("expirationDate") or 0) > prev[1]):
        if name not in best:
            order.append(name)
        best[name] = (s, float(c.get("expirationDate") or 0), val)
hdr = "; ".join(f"{n}={best[n][2]}" for n in order)
open(out, "w").write(hdr)
ident = best.get("_identity", (0, 0, ""))[2]
if ident:
    m = re.search(r"(\d{1,3}(?:\.\d{1,3}){3})", unquote(ident))
    if m:
        print(f"_identity embeds IP: {m.group(1)}", flush=True)
print(f"cookie_header_bytes={len(hdr)}", flush=True)
PY

PROXY_ARGS=()
PROXY_URL="${PROXY:-}"
if [[ -z "$PROXY_URL" ]]; then
  PROXY_URL="$("${MYSQL[@]}" -e "
SELECT TRIM(COALESCE(NULLIF(TRIM(p.endpoint),''), a.proxy, ''))
FROM accounts a LEFT JOIN proxies p ON p.id=a.proxy_id
WHERE a.id=${ACC_ID};" | head -1)"
fi
if [[ -n "${PROXY_URL// }" ]]; then
  echo "using proxy: ${PROXY_URL%%@*}@***"
  PROXY_ARGS=(-x "$PROXY_URL")
else
  echo "using proxy: (none — direct server egress)"
fi

UA='Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36'
COOKIE_HDR="$(cat "$COOKIE_FILE")"

probe() {
  local label="$1" url="$2"
  local code
  code="$(curl -sS -o /tmp/h10-probe-body -w '%{http_code}' --max-time 25 \
    "${PROXY_ARGS[@]}" \
    -H "User-Agent: $UA" \
    -H "Cookie: $COOKIE_HDR" \
    -H "Origin: https://members.helium10.com" \
    -H "Referer: https://members.helium10.com/" \
    "$url" || echo "000")"
  local snip
  snip="$(python3 - <<'PY'
import re
b=open('/tmp/h10-probe-body','rb').read()[:400].decode('utf-8','replace')
b=re.sub(r'\s+',' ',b)
print(b[:180])
PY
)"
  echo "$label → HTTP $code | $snip"
}

echo "== members dashboard =="
probe members "https://members.helium10.com/dashboard"
echo "== pacvue /customers/me =="
probe pacvue_me "https://h10api.pacvue.com/customer-api/api/v1/customers/me"
echo "== done =="
echo "If members shows login wall / pacvue is 401 with proxy=(none): attach a residential proxy to this account,"
echo "then capture a fresh cookie WHILE using that same proxy (panel paste after proxy login)."
