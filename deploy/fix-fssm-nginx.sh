#!/usr/bin/env bash
# Method B dedicated vhosts for fssm1/fssm2 (5StarSeoTools Semrush).
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
MAP_SRC="${ROOT}/deploy/nginx-host-port.map.conf"
UPAYS_VHOST="${UPAYS_VHOST:-/www/server/panel/vhost/nginx/upays.in.conf}"
VHOST_DIR="/www/server/panel/vhost/nginx"

declare -A PORTS=([fssm1]=6600 [fssm2]=6601)
HOSTS=(fssm1 fssm2)

echo "=== sync map copies ==="
grep -E 'fssm[12]\.upays' "$MAP_SRC" || true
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

SSL_CERT=$(grep -E '^\s*ssl_certificate\s+' "${UPAYS_VHOST}" | head -1 | awk '{print $2}' | tr -d ';' || true)
SSL_KEY=$(grep -E '^\s*ssl_certificate_key\s+' "${UPAYS_VHOST}" | head -1 | awk '{print $2}' | tr -d ';' || true)

echo "=== Method B dedicated vhosts ==="
for sub in "${HOSTS[@]}"; do
  port="${PORTS[$sub]}"
  conf="${VHOST_DIR}/${sub}.upays.in.conf"
  {
    cat <<EOF
# ${sub} — Method B exact name → :${port}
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

echo "== probe =="
for sub in "${HOSTS[@]}"; do
  h="${sub}.upays.in"
  port="${PORTS[$sub]}"
  dbg="$(curl -sk --http1.1 --max-time 5 --resolve "${h}:443:127.0.0.1" "https://${h}/__gt4port" || true)"
  code="$(curl -sk -o /dev/null -w '%{http_code}' --http1.1 --max-time 5 --resolve "${h}:443:127.0.0.1" "https://${h}/" || true)"
  echo "${h} :${port} __gt4port=[${dbg//$'\n'/}] home=${code}"
done
