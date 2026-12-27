#!/bin/bash
set -e
cd "$(dirname "$0")"
cp config.local.json config.json

echo "Building Udemy proxy..."
go build -o udemy-go-proxy .

PORT=$(python3 -c "import json; print(json.load(open('config.local.json')).get('port','4850'))")
if lsof -tiTCP:"$PORT" -sTCP:LISTEN >/dev/null 2>&1; then
  echo "Killing old process on :$PORT ..."
  lsof -tiTCP:"$PORT" -sTCP:LISTEN | xargs kill -9 2>/dev/null || true
  sleep 1
fi

if [ ! -s cookie.txt ]; then
  echo "WARNING: cookie.txt is empty. Paste your Udemy cookie export (JSON array) into tools/udemy-go-proxy/cookie.txt"
fi

echo "=========================================="
echo "  Udemy LOCAL (DRM-friendly: localhost = secure context)"
echo "  Open:   http://localhost:$PORT/personal/home/"
echo "  Target: https://www.udemy.com"
echo "  Cookies: cookie.txt (JSON array export from browser)"
echo "=========================================="
export UDEMY_REQLOG=1
exec ./udemy-go-proxy
