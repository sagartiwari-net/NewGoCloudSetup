#!/usr/bin/env bash
# Local Site Audit recloud pool (Nox siteaudit1–3) — no server push.
#
#   export NOX_PORTAL_JSON='[{"name":"PHPSESSID","value":"...","domain":".noxtools.com"},{"name":"amember_nr","value":"...","domain":".noxtools.com"}]'
#   ./tools/recloud-pool-proxy/run-local-siteaudit.sh
#
# Open: http://127.0.0.1:5356/siteaudit/
#
# Note: this Nox account currently enrolls Site Audit 1 only (2/3 return Semrush
# unlogged). Mock marks failed slots cooldown so failover lands on Audit 1.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
export PATH="/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin:${PATH}"

PORT="${SAUDRCP_PORT:-5356}"
MOCK_PORT="${SAUDRCP_MOCK_PORT:-18092}"
COOKIE_DIR="${SAUDRCP_COOKIE_DIR:-/tmp}"
MOCK_PY="/tmp/rcp_saud_mock_panel.py"
PROXY_BIN="/tmp/recloud-pool-proxy-saud-local"
KEEP_SH="/tmp/rcp_saud_local_keep.sh"

if [[ -z "${NOX_PORTAL_JSON:-}" ]]; then
  echo "ERROR: set NOX_PORTAL_JSON to Nox portal cookie JSON (PHPSESSID + amember_nr)"
  exit 1
fi

echo "== 1) Capture siteaudit1–3 tool cookies =="
cd "${ROOT}/panel/panel-api"
COOKIE_DIR="${COOKIE_DIR}" go run ./cmd/capture-siteaudit

echo "== 2) Build proxy =="
cd "${ROOT}/tools/recloud-pool-proxy"
go build -o "${PROXY_BIN}" .

echo "== 3) Write mock panel (cooldown-aware failover) =="
cat > "${MOCK_PY}" <<EOF
# SAUDRCP mock panel — Audit 1–3; failover skips cooldown slots
import json
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.parse import urlparse, parse_qs

def load(path):
  return open(path).read()

c1 = load("${COOKIE_DIR}/nox_aud1_cookies.json")
c2 = load("${COOKIE_DIR}/nox_aud2_cookies.json")
c3 = load("${COOKIE_DIR}/nox_aud3_cookies.json")
slots = [
  {"id": 101, "label": "Audit 1", "upstream_url": "https://siteaudit1.semrush.com.in", "cookie": c1, "proxy": "", "status": "healthy", "active_users": 0},
  {"id": 102, "label": "Audit 2", "upstream_url": "https://siteaudit2.semrush.com.in", "cookie": c2, "proxy": "", "status": "healthy", "active_users": 0},
  {"id": 103, "label": "Audit 3", "upstream_url": "https://siteaudit3.semrush.com.in", "cookie": c3, "proxy": "", "status": "healthy", "active_users": 0},
]

def by_id(sid):
  for s in slots:
    if s["id"] == sid:
      return s
  return None

def healthy_slots():
  return [s for s in slots if s.get("status") == "healthy"]

class H(BaseHTTPRequestHandler):
  def log_message(self, fmt, *args):
    print("[saud-mock]", fmt % args, flush=True)
  def _json(self, code, obj):
    b = json.dumps(obj).encode()
    self.send_response(code)
    self.send_header("Content-Type", "application/json")
    self.send_header("Content-Length", str(len(b)))
    self.end_headers()
    self.wfile.write(b)
  def do_GET(self):
    if "slots" in self.path:
      return self._json(200, {"ok": True, "slots": healthy_slots() or slots[:1]})
    if "slot" in self.path:
      q = parse_qs(urlparse(self.path).query)
      sid = int((q.get("id") or ["0"])[0])
      s = by_id(sid)
      if s:
        return self._json(200, {"ok": True, "slot": s})
      return self._json(404, {"ok": False, "error": "missing"})
    self._json(404, {"ok": False})
  def do_POST(self):
    n = int(self.headers.get("Content-Length") or 0)
    body = self.rfile.read(n)
    data = {}
    try:
      data = json.loads(body or b"{}")
    except Exception:
      pass
    if "failover" in self.path:
      cur = int(data.get("slot_id") or 0)
      failed = by_id(cur)
      if failed:
        failed["status"] = "cooldown"
        print("[saud-mock] cooldown slot", cur, data.get("reason",""), flush=True)
      healthy = healthy_slots()
      if not healthy:
        return self._json(503, {"ok": False, "error": "none"})
      # prefer next id after current among healthy
      nxt = None
      for s in healthy:
        if s["id"] > cur:
          nxt = s
          break
      if nxt is None:
        nxt = healthy[0]
      return self._json(200, {"ok": True, "slot": nxt})
    self._json(200, {"ok": True})

print("Site Audit mock panel on 127.0.0.1:${MOCK_PORT}", flush=True)
HTTPServer(("127.0.0.1", ${MOCK_PORT}), H).serve_forever()
EOF

cat > "${KEEP_SH}" <<EOF
#!/usr/bin/env bash
set -euo pipefail
export PATH="/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin:\${PATH}"
PORT=${PORT}
MOCK_PORT=${MOCK_PORT}
MOCK_PY=${MOCK_PY}
PROXY_BIN=${PROXY_BIN}
while true; do
  if ! lsof -nP -iTCP:"\$MOCK_PORT" -sTCP:LISTEN >/dev/null 2>&1; then
    nohup python3 "\$MOCK_PY" >/tmp/rcp-saud-mock.log 2>&1 &
    echo "\$(date -u +%H:%M:%S) started mock :\$MOCK_PORT" >>/tmp/rcp-saud-keep.log
  fi
  if ! lsof -nP -iTCP:"\$PORT" -sTCP:LISTEN >/dev/null 2>&1; then
    nohup env REQUIRE_ACCESS_GATE=false \\
      PANEL_API_URL="http://127.0.0.1:\$MOCK_PORT" \\
      RECLOUD_POOL_ADDR="127.0.0.1:\$PORT" \\
      RECLOUD_POOL_WEBSITE_ID=901 \\
      "\$PROXY_BIN" >/tmp/rcp-saud-local.log 2>&1 &
    echo "\$(date -u +%H:%M:%S) started proxy :\$PORT" >>/tmp/rcp-saud-keep.log
  fi
  sleep 3
done
EOF
chmod +x "${KEEP_SH}"

echo "== 4) Restart mock + proxy =="
pkill -f 'rcp_saud_mock_panel.py' 2>/dev/null || true
pkill -f 'recloud-pool-proxy-saud-local' 2>/dev/null || true
pkill -f 'rcp_saud_local_keep.sh' 2>/dev/null || true
sleep 0.5
: >/tmp/rcp-saud-keep.log
nohup bash "${KEEP_SH}" >/tmp/rcp-saud-keep.out 2>&1 &
sleep 2

echo "== 5) Smoke =="
UA='Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36'
# default → Audit 1
curl -sS -o /tmp/saud_b_101.html -w "default=%{http_code} bytes=%{size_download}\n" \
  -H 'Accept: text/html' -H 'Sec-Fetch-Mode: navigate' -H 'Sec-Fetch-Dest: document' \
  -H "User-Agent: ${UA}" \
  "http://127.0.0.1:${PORT}/siteaudit/" || echo default=FAIL

# sticky Audit 2 → cooldown → Audit 3 → Audit 1 (cookie jar so Set-Cookie hops work)
rm -f /tmp/saud_cj.txt
printf '%s\n' '# Netscape HTTP Cookie File' \
  '127.0.0.1	FALSE	/	FALSE	0	rcp_slot	102' \
  '127.0.0.1	FALSE	/	FALSE	0	rcp_sticky	1' > /tmp/saud_cj.txt
curl -sS -c /tmp/saud_cj.txt -b /tmp/saud_cj.txt \
  -o /tmp/saud_b_102.html -w "sticky102=%{http_code} bytes=%{size_download}\n" \
  -L --max-redirs 5 \
  -H 'Accept: text/html' -H 'Sec-Fetch-Mode: navigate' -H 'Sec-Fetch-Dest: document' \
  -H "User-Agent: ${UA}" \
  "http://127.0.0.1:${PORT}/siteaudit/" || echo sticky102=FAIL
echo -n "jar_rcp_slot="; awk '$6=="rcp_slot"{print $7}' /tmp/saud_cj.txt

python3 - <<'PY'
from pathlib import Path
for name in ['saud_b_101.html','saud_b_102.html']:
  p=Path('/tmp/'+name)
  b=p.read_bytes() if p.exists() else b''
  low=b.lower()
  print(name, 'bytes', len(b),
        'cookie_problem', b'cookie problem' in low,
        'busy', b'server busy' in low,
        'switcher', b'tm-rcp-switcher' in low,
        'okish', b'site audit' in low or b'siteaudit' in low or b'campaign' in low,
        'trial', b'"trial"' in low)
PY

lsof -nP -iTCP:"${PORT}" -sTCP:LISTEN || true
echo
echo "Local Site Audit pool:"
echo "  http://127.0.0.1:${PORT}/siteaudit/"
echo "  logs: /tmp/rcp-saud-local.log  mock: /tmp/rcp-saud-mock.log"
echo "  stop: pkill -f rcp_saud_local_keep.sh; pkill -f recloud-pool-proxy-saud-local; pkill -f rcp_saud_mock_panel.py"
