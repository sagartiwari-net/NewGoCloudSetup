#!/usr/bin/env bash
# Force nnxsm2.upays.in → 6318 on upays wildcard (map alone returned nginx 404).
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
MAP_SRC="${ROOT}/deploy/nginx-host-port.map.conf"
UPAYS_VHOST="${UPAYS_VHOST:-/www/server/panel/vhost/nginx/upays.in.conf}"

echo "=== live map include ==="
grep -n 'host-port\.map\|tool_port' /www/server/nginx/conf/nginx.conf | head -20 || true
nginx -T 2>/dev/null | grep -E 'nnxsm2\.upays\.in|nxsm2\.upays\.in' | sort -u || true

echo "=== sync map copies ==="
grep -E 'nnxsm2\.upays' "$MAP_SRC"
for dest in \
  /www/server/panel/vhost/nginx/gt4rents-host-port.map.conf \
  /www/server/panel/vhost/nginx/nginx-host-port.map.conf \
  /www/server/panel/vhost/nginx/extension/nginx-host-port.map.conf \
  /www/server/nginx/conf/nginx-host-port.map.conf \
  "$MAP_SRC"
do
  dir=$(dirname "$dest")
  [[ -d "$dir" ]] || continue
  [[ "$dest" == "$MAP_SRC" ]] && continue
  cp -f "$MAP_SRC" "$dest"
  echo "OK → $dest"
done

if [[ ! -f "$UPAYS_VHOST" ]]; then
  echo "ERROR: missing $UPAYS_VHOST"
  exit 1
fi
cp -a "$UPAYS_VHOST" "${UPAYS_VHOST}.bak-nnxsm2-$(date +%Y%m%d%H%M%S)"

python3 - "$UPAYS_VHOST" <<'PY'
import pathlib, re, sys
path = pathlib.Path(sys.argv[1])
txt = path.read_text()

PIN = """    # gt4 nnxsm2 pin — test host :6318
    set $gt4_port $tool_port;
    if ($host = nnxsm2.upays.in) { set $gt4_port 6318; }
    if ($host = nnxsm2.gt4rents.com) { set $gt4_port 6318; }
"""
DEBUG = """    location = /__gt4port {
        default_type text/plain;
        return 200 "host=$host tool_port=$tool_port gt4_port=$gt4_port\\n";
    }
"""

def brace_end(src, i):
    depth = 0
    while i < len(src):
        if src[i] == "{":
            depth += 1
        elif src[i] == "}":
            depth -= 1
            if depth == 0:
                return i + 1
        i += 1
    raise SystemExit("unbalanced")

def find_servers(src):
    for m in re.finditer(r"(?m)^[ \t]*server\b", src):
        open_b = src.find("{", m.start())
        if open_b < 0:
            continue
        mid = src[m.end():open_b]
        if re.match(r"^[ \t\r\n]*$", mid):
            yield m.start(), brace_end(src, open_b)

out = txt
patched = 0
for start, end in sorted(find_servers(txt), reverse=True):
    block = out[start:end]
    if "server_name" not in block or "upays.in" not in block:
        continue
    if "proxy_pass http://127.0.0.1:$tool_port" not in block and "proxy_pass http://127.0.0.1:$gt4_port" not in block:
        continue
    block = re.sub(r"(?m)^[ \t]*# gt4 nnxsm2 pin[^\n]*\n", "", block)
    block = re.sub(r"(?m)^[ \t]*set \$gt4_port \$tool_port;[ \t]*\n", "", block)
    block = re.sub(
        r"(?m)^[ \t]*if \(\$host = nnxsm2\.(?:upays\.in|gt4rents\.com)\) \{ set \$gt4_port \d+; \}[ \t]*\n",
        "",
        block,
    )
    while True:
        m = re.search(r"(?m)^[ \t]*location[ \t]+=[ \t]*/__gt4port[ \t]*(?:\{|\n[ \t]*\{)", block)
        if not m:
            break
        open_b = block.find("{", m.start())
        block = block[: m.start()] + block[brace_end(block, open_b) :]

    m = re.search(r"(?m)^[ \t]*location[ \t]+/", block)
    if not m:
        continue
    block = block[: m.start()] + PIN + "\n" + DEBUG + "\n" + block[m.start() :]
    block = block.replace("if ($tool_port = 0)", "if ($gt4_port = 0)")
    block = block.replace(
        "proxy_pass http://127.0.0.1:$tool_port",
        "proxy_pass http://127.0.0.1:$gt4_port",
    )
    out = out[:start] + block + out[end:]
    patched += 1
    print(f"patched server@{start}")

if patched == 0:
    raise SystemExit("no upays wildcard proxy_pass $tool_port/$gt4_port found")
path.write_text(out)
print("PATCHED", path, "servers=", patched)
PY

# Method B: exact-name vhost beats empty aaPanel site / wrong default
NNX_VHOST="/www/server/panel/vhost/nginx/nnxsm2.upays.in.conf"
SSL_CERT=$(grep -E '^\s*ssl_certificate\s+' "${UPAYS_VHOST}" | head -1 | awk '{print $2}' | tr -d ';' || true)
SSL_KEY=$(grep -E '^\s*ssl_certificate_key\s+' "${UPAYS_VHOST}" | head -1 | awk '{print $2}' | tr -d ';' || true)
{
  cat <<EOF
# nnxsm2 test host — Method B exact name → :6318
server {
    listen 80;
    listen [::]:80;
    server_name nnxsm2.upays.in nnxsm2.gt4rents.com;
    return 301 https://\$host\$request_uri;
}
server {
    listen 443 ssl;
    listen [::]:443 ssl;
    http2 on;
    server_name nnxsm2.upays.in nnxsm2.gt4rents.com;
EOF
  if [[ -n "${SSL_CERT}" && -n "${SSL_KEY}" ]]; then
    echo "    ssl_certificate ${SSL_CERT};"
    echo "    ssl_certificate_key ${SSL_KEY};"
  fi
  cat <<'EOF'
    client_max_body_size 50m;
    location = /__gt4port {
        default_type text/plain;
        return 200 "nnxsm2-dedicated gt4_port=6318\n";
    }
    location / {
        proxy_pass http://127.0.0.1:6318;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Host $host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        proxy_connect_timeout 10s;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
    }
}
EOF
} > "${NNX_VHOST}"
echo "wrote ${NNX_VHOST} cert=${SSL_CERT:-none}"

echo "== nginx -t && reload =="
nginx -t
nginx -s reload

echo "== /__gt4port + home =="
for h in nxsm2.upays.in nnxsm2.upays.in; do
  echo "--- $h ---"
  curl -sk --http1.1 --resolve "$h:443:127.0.0.1" "https://$h/__gt4port" || true
  echo
  curl -skI --http1.1 --resolve "$h:443:127.0.0.1" "https://$h/" | head -8
  echo
done
code="$(curl -sk -o /tmp/nnxsm2-home.body -w '%{http_code}' --http1.1 --resolve nnxsm2.upays.in:443:127.0.0.1 "https://nnxsm2.upays.in/" || true)"
echo "nnxsm2 home http=$code body=$(head -c 120 /tmp/nnxsm2-home.body | tr '\n' ' ')"
echo "expect: /__gt4port shows nnxsm2-dedicated; home 403 JSON (not nginx 404)"
