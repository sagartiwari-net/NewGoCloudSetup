#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TOOLS_JSON="${ROOT}/tools.json"
BASE="$(python3 -c "import json; print(json.load(open('${TOOLS_JSON}'))['server_root'])")"
OUT="${BASE}/panel"
mkdir -p "${OUT}/data"
cd "${ROOT}/panel/panel-api"
go build -o "${OUT}/panel-api" .
echo "OK: ${OUT}/panel-api"
echo "Live DB: MySQL gt4rents (phpMyAdmin). panel/data/panel.db is a frozen backup — do not scp it."
echo "Start: ${ROOT}/deploy/start-panel-api.sh  → 127.0.0.1:18090 (not :8090)"
echo ""
echo "Panel sidebar / Next.js changes also need:"
echo "  ${ROOT}/deploy/build-panel-ui.sh && ${ROOT}/deploy/start-panel-ui.sh"
