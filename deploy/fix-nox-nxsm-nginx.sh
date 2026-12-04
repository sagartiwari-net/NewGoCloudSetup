#!/usr/bin/env bash
# Force original nxsm1-5 (+ nnxsm2) hosts → their ports on upays.
# Map alone often left $tool_port=0 → nginx 404. Buttons stay on nxsm*.upays.in.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
MAP_SRC="${ROOT}/deploy/nginx-host-port.map.conf"
UPAYS_VHOST="${UPAYS_VHOST:-/www/server/panel/vhost/nginx/upays.in.conf}"
VHOST_DIR="/www/server/panel/vhost/nginx"

# subdomain → port (original button hosts)
declare -A PORTS=(
  [nxsm1]=6310
  [nxsm2]=6311
  [nxsm3]=6312
  [nxsm4]=6313
  [nxsm5]=6314
  [nnxsm2]=6318
)

echo "=== sync map copies ==="
grep -E 'nxsm[1-5]\.upays|nnxsm2\.upays' "$MAP_SRC" || true
for dest in \
  /www/server/panel/vhost/nginx/gt4rents-host-port.map.conf \
  /www/server/panel/vhost/nginx/nginx-host-port.map.conf \
  /www/server/panel/vhost/nginx/extension/nginx-host-port.map.conf \
  /www/server/nginx/conf/nginx-host-port.map.conf
do
  dir=$(dirname "$dest")
  [[ -d "$dir" ]] || continue
  cp -f "$MAP_SRC" "$dest"
  echo "OK → $dest"
done

if [[ ! -f "$UPAYS_VHOST" ]]; then
  echo "ERROR: missing $UPAYS_VHOST"
  exit 1
fi
cp -a "$UPAYS_VHOST" "${UPAYS_VHOST}.bak-nxsm-$(date +%Y%m%d%H%M%S)"

python3 - "$UPAYS_VHOST" <<'PY'
import pathlib, re, sys
path = pathlib.Path(sys.argv[1])
txt = path.read_text()

HOSTS = [
    ("nxsm1", 6310),
    ("nxsm2", 6311),
    ("nxsm3", 6312),
    ("nxsm4", 6313),
    ("nxsm5", 6314),
    ("nnxsm2", 6318),
]
ifs = "\n".join(
    f"    if ($host = {h}.upays.in) {{ set $gt4_port {p}; }}\n"
    f"    if ($host = {h}.gt4rents.com) {{ set $gt4_port {p}; }}"
    for h, p in HOSTS
)
PIN = f"""    # gt4 nxsm pin — Semrush hosts (buttons keep nxsm*.upays.in)
    set $gt4_port $tool_port;
{ifs}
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
    # strip prior nnxsm2 / nxsm pins
    block = re.sub(r"(?m)^[ \t]*# gt4 nnxsm2 pin[^\n]*\n", "", block)
    block = re.sub(r"(?m)^[ \t]*# gt4 nxsm pin[^\n]*\n", "", block)
    block = re.sub(r"(?m)^[ \t]*set \$gt4_port \$tool_port;[ \t]*\n", "", block)
    block = re.sub(
        r"(?m)^[ \t]*if \(\$host = n+xsm\d*\.(?:upays\.in|gt4rents\.com)\) \{ set \$gt4_port \d+; \}[ \t]*\n",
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
    print("WARN: no wildcard $tool_port/$gt4_port — relying on Method B dedicated vhosts")
else:
    path.write_text(out)
    print("PATCHED", path, "servers=", patched)
PY

SSL_CERT=$(grep -E '^\s*ssl_certificate\s+' "${UPAYS_VHOST}" | head -1 | awk '{print $2}' | tr -d ';' || true)
SSL_KEY=$(grep -E '^\s*ssl_certificate_key\s+' "${UPAYS_VHOST}" | head -1 | awk '{print $2}' | tr -d ';' || true)

echo "=== Method B dedicated vhosts ==="
for sub in nxsm1 nxsm2 nxsm3 nxsm4 nxsm5 nnxsm2; do
  port="${PORTS[$sub]}"
  conf="${VHOST_DIR}/${sub}.upays.in.conf"
  {
    cat <<EOF
# ${sub} — Method B exact name → :${port} (button URL unchanged)
server {
    listen 80;
    listen [::]:80;
    server_name ${sub}.upays.in ${sub}.gt4rents.com;
    return 301 https://\$host\$request_uri;
}
server {
    listen 443 ssl;
    listen [::]:443 ssl;
    http2 on;
    server_name ${sub}.upays.in ${sub}.gt4rents.com;
EOF
    if [[ -n "${SSL_CERT}" && -n "${SSL_KEY}" ]]; then
      echo "    ssl_certificate ${SSL_CERT};"
      echo "    ssl_certificate_key ${SSL_KEY};"
    fi
    cat <<EOF
    client_max_body_size 50m;
    location = /__gt4port {
        default_type text/plain;
        return 200 "${sub}-dedicated gt4_port=${port}\\n";
    }
    location / {
        proxy_pass http://127.0.0.1:${port};
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Forwarded-Host \$host;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header Upgrade \$http_upgrade;
        proxy_set_header Connection \$connection_upgrade;
        proxy_connect_timeout 10s;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
    }
}
EOF
  } > "${conf}"
  echo "wrote ${conf} → :${port}"
done

echo "== nginx -t && reload =="
nginx -t
nginx -s reload

echo "== probe (expect dedicated + home 403, not nginx 404) =="
for sub in nxsm1 nxsm2 nxsm3 nxsm4 nxsm5; do
  h="${sub}.upays.in"
  port="${PORTS[$sub]}"
  dbg="$(curl -sk --http1.1 --max-time 5 --resolve "${h}:443:127.0.0.1" "https://${h}/__gt4port" || true)"
  code="$(curl -sk -o /dev/null -w '%{http_code}' --http1.1 --max-time 5 --resolve "${h}:443:127.0.0.1" "https://${h}/" || true)"
  echo "${h} :${port} __gt4port=[${dbg//$'\n'/}] home=${code}"
done
