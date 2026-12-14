#!/usr/bin/env bash
# Probe whether Helium mapped cookie works from THIS server (members + pacvue /me).
# Usage:
#   ./deploy/probe-helium10-cookie.sh              # account for hhlm.amzpremium.com
#   ./deploy/probe-helium10-cookie.sh 359          # by account id
#   PROXY='http://user:pass@host:port' ./deploy/probe-helium10-cookie.sh
set -euo pipefail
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
  "${GT4RENTS_MYSQL_DB:-gt4rents}" -N -B --raw)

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
       COALESCE(a.proxy_id, 0),
       TRIM(COALESCE(NULLIF(TRIM(p.endpoint),''), a.proxy, ''))
FROM accounts a
LEFT JOIN proxies p ON p.id=a.proxy_id
WHERE a.id=${ACC_ID};")"
echo "account_id name cookie_len proxy_id proxy_endpoint:"
echo "$ROW"

COOKIE_FILE="$(mktemp)"
trap 'rm -f "$COOKIE_FILE" "$COOKIE_FILE.b64"' EXIT

# Base64 avoids mysql CLI mangling newlines/tabs inside JSON cookie blobs.
"${MYSQL[@]}" -e "SELECT TO_BASE64(cookie) FROM accounts WHERE id=${ACC_ID};" >"$COOKIE_FILE.b64"
python3 - "$COOKIE_FILE.b64" "$COOKIE_FILE" <<'PY'
import base64, json, re, sys
from urllib.parse import unquote
b64 = open(sys.argv[1]).read().strip().replace("\n", "").replace("\r", "")
out = sys.argv[2]
if not b64:
    raise SystemExit("empty cookie")
raw = base64.b64decode(b64).decode("utf-8", "replace").strip()
if raw.startswith("\ufeff"):
    raw = raw.lstrip("\ufeff")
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
  # redact password in URL for display
  safe="$(python3 - "$PROXY_URL" <<'PY'
import sys
from urllib.parse import urlsplit, urlunsplit
u = urlsplit(sys.argv[1])
netloc = u.hostname or ""
if u.port:
    netloc += f":{u.port}"
if u.username:
    netloc = f"{u.username}:***@{netloc}"
print(urlunsplit((u.scheme, netloc, u.path, u.query, u.fragment)))
PY
)"
  echo "using proxy: $safe"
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
if grep -qiE 'Log In to Helium|/user/signin|Forgot password' /tmp/h10-probe-body 2>/dev/null; then
  echo "WARN: members body looks like LOGIN WALL (HTTP 200 alone is not enough)"
fi
echo "== members check-login =="
probe check_login "https://members.helium10.com/extension/check-login"
echo "== pacvue /customers/me =="
probe pacvue_me "https://h10api.pacvue.com/customer-api/api/v1/customers/me"
echo "== done =="
echo "Expect: check_login JSON logged:true + pacvue_me HTTP 200."
echo "If pacvue 401: cookie is dead OR IP-bound. Capture a NEW cookie while browsing"
echo "through the SAME proxy as accounts.proxy (amzpremium uses proxy_id=1)."
echo "Cookie _identity IP must match that proxy's egress IP."
