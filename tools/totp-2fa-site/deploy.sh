#!/usr/bin/env bash
# Publish the 2FA code page. Run on the server from the repo:
#   cd /www/wwwroot/gt4rents.com/_repo && git pull origin main && ./tools/totp-2fa-site/deploy.sh
set -euo pipefail
SRC="$(cd "$(dirname "$0")" && pwd)"
DEST="${DEST:-/www/wwwroot/2fa.upays.in}"
mkdir -p "$DEST"
rsync -a --delete \
  --exclude 'deploy.sh' --exclude 'install-nginx.sh' --exclude 'nginx-*.conf' --exclude 'README.md' --exclude '.DS_Store' \
  "$SRC/" "$DEST/"
chown -R www:www "$DEST" 2>/dev/null || true
echo "OK: $DEST"
ls -1 "$DEST"
