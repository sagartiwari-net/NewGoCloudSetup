#!/bin/bash
# Keep local Site Audit recloud pool up (same pattern as Semrush rcp_local_keep.sh).
# Open: http://127.0.0.1:5356/siteaudit/
set -u
export PATH="/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin:${PATH}"

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
PROXY_BIN="/tmp/recloud-pool-proxy-saud-local"
MOCK_PY="/tmp/rcp_saud_mock_panel.py"
COOKIE_FILE="/tmp/nox_aud1_cookies.json"
PORT=5356
MOCK_PORT=18092

cd "${ROOT}/tools/recloud-pool-proxy"
go build -o "${PROXY_BIN}" . || exit 1

if [[ ! -f "${COOKIE_FILE}" ]]; then
  echo "missing ${COOKIE_FILE} — run ./run-local-siteaudit.sh once with NOX_PORTAL_JSON first"
  exit 1
fi

# Ensure mock panel exists (Audit 1 only — 2/3 unlogged on current Nox account)
if [[ ! -f "${MOCK_PY}" ]]; then
  cat > "${MOCK_PY}" <<'PY'
import json
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.parse import urlparse, parse_qs

cookie = open("/tmp/nox_aud1_cookies.json").read()
slots = [
  {"id": 101, "label": "Audit 1", "upstream_url": "https://siteaudit1.semrush.com.in", "cookie": cookie, "proxy": "", "status": "healthy", "active_users": 0},
]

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
      return self._json(200, {"ok": True, "slots": slots})
    if "slot" in self.path:
      return self._json(200, {"ok": True, "slot": slots[0]})
    self._json(404, {"ok": False})
  def do_POST(self):
    n = int(self.headers.get("Content-Length") or 0)
    self.rfile.read(n)
    if "failover" in self.path:
      return self._json(200, {"ok": True, "slot": slots[0]})
    self._json(200, {"ok": True})

print("Site Audit mock on 127.0.0.1:18092", flush=True)
HTTPServer(("127.0.0.1", 18092), H).serve_forever()
PY
fi

# Free ports if something stale is bound
for p in "${MOCK_PORT}" "${PORT}"; do
  pid=$(lsof -tiTCP:"${p}" -sTCP:LISTEN 2>/dev/null || true)
  if [[ -n "${pid}" ]]; then
    kill ${pid} 2>/dev/null || true
  fi
done
sleep 0.4

python3 "${MOCK_PY}" >>/tmp/rcp-saud-mock.log 2>&1 &
MOCK_PID=$!
echo "mock started ${MOCK_PID}"

cleanup() { kill ${MOCK_PID} ${PROXY_PID:-} 2>/dev/null; }
trap cleanup EXIT

while true; do
  REQUIRE_ACCESS_GATE=false \
  PANEL_API_URL="http://127.0.0.1:${MOCK_PORT}" \
  RECLOUD_POOL_ADDR="127.0.0.1:${PORT}" \
  RECLOUD_POOL_WEBSITE_ID=901 \
  "${PROXY_BIN}" >>/tmp/rcp-saud-local.log 2>>/tmp/rcp-saud-local.err &
  PROXY_PID=$!
  echo "$(date) proxy started ${PROXY_PID}" | tee -a /tmp/rcp-saud-local.err
  wait ${PROXY_PID}
  code=$?
  echo "$(date) proxy exited code=${code} — restarting in 1s" | tee -a /tmp/rcp-saud-local.err
  sleep 1
done
