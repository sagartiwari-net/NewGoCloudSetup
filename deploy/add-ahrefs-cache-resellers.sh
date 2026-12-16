#!/usr/bin/env bash
# Adds neref.prideseotools.com and neref.t4toolz.com (port 5391) to the live nginx host maps.
# Only inserts the missing lines after "neref.upays.in"; every other line stays as it is.
set -euo pipefail

MAPS=(
  /www/server/panel/vhost/nginx/gt4rents-host-port.map.conf
  /www/server/panel/vhost/nginx/nginx-host-port.map.conf
  /www/server/panel/vhost/nginx/extension/nginx-host-port.map.conf
  /www/server/nginx/conf/nginx-host-port.map.conf
)
STAMP="$(date +%Y%m%d%H%M%S)"
BACKUPS="/root/nginx-map-backup-$STAMP"
mkdir -p "$BACKUPS"
changed=()

n=0
for f in "${MAPS[@]}"; do
  n=$((n + 1))
  [[ -f "$f" ]] || continue
  if ! grep -qE '^[[:space:]]*neref\.upays\.in[[:space:]]' "$f"; then
    echo "skip (no neref.upays.in line): $f"
    continue
  fi
  cp -a "$f" "$BACKUPS/$n.conf"
  changed+=("$n:$f")
  for host in neref.prideseotools.com neref.t4toolz.com; do
    grep -qE "^[[:space:]]*${host//./\\.}[[:space:]]" "$f" && continue
    sed -i "/^[[:space:]]*neref\.upays\.in[[:space:]]/a\\    ${host}    5391;" "$f"
    echo "added $host → $f"
  done
done

if ! nginx -t; then
  echo "nginx -t failed: putting the old maps back"
  for item in "${changed[@]}"; do cp -a "$BACKUPS/${item%%:*}.conf" "${item#*:}"; done
  exit 1
fi
/etc/init.d/nginx reload

for host in neref.prideseotools.com neref.t4toolz.com; do
  curl -sk -o /dev/null -w "$host https %{http_code}\n" --resolve "$host:443:127.0.0.1" "https://$host/"
done
echo "Old maps: $BACKUPS"
