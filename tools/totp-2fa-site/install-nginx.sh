#!/usr/bin/env bash
# Install the 2fa.upays.in nginx vhost (aaPanel). Safe: backs up, tests, rolls back on failure.
#   cd /www/wwwroot/gt4rents.com/_repo && git pull origin main && ./tools/totp-2fa-site/install-nginx.sh
set -euo pipefail
SRC="$(cd "$(dirname "$0")" && pwd)/nginx-2fa.upays.in.conf"
DEST="/www/server/panel/vhost/nginx/2fa.upays.in.conf"
CERT="/www/server/panel/vhost/cert/upays.in/fullchain.pem"
[[ -f "$CERT" ]] || { echo "Missing $CERT — fix the ssl_certificate lines in $SRC first"; exit 1; }
[[ -f /www/wwwroot/2fa.upays.in/index.html ]] || { echo "Missing site files — run ./tools/totp-2fa-site/deploy.sh first"; exit 1; }

BAK=""
if [[ -f "$DEST" ]]; then BAK="$DEST.bak-$(date +%Y%m%d%H%M%S)"; cp "$DEST" "$BAK"; fi
install -m 644 "$SRC" "$DEST"

if nginx -t; then
  nginx -s reload
  echo "OK: 2fa.upays.in vhost live (nginx reloaded)"
else
  echo "nginx -t FAILED — rolling back"
  if [[ -n "$BAK" ]]; then mv "$BAK" "$DEST"; else rm -f "$DEST"; fi
  nginx -t || true
  exit 1
fi
echo "Test: curl -sk -o /dev/null -w '%{http_code}\n' --resolve 2fa.upays.in:443:127.0.0.1 https://2fa.upays.in/"
