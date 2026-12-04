#!/usr/bin/env bash
# Roll latest Nox Semrush fix onto original button URLs: nxsm1-5.upays.in
# Does NOT change panel button code — same hosts, new binary + nginx Method B.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "${ROOT}"

TOOLS=(nxsm1 nxsm2 nxsm3 nxsm4 nxsm5)

echo "=== nginx Method B for nxsm* (keep button hosts) ==="
chmod +x "${ROOT}/deploy/fix-nox-nxsm-nginx.sh"
"${ROOT}/deploy/fix-nox-nxsm-nginx.sh"

echo "=== build + systemd nxsm1-5 ==="
chmod +x "${ROOT}/deploy/build-one.sh" "${ROOT}/deploy/install-systemd-tool.sh"
for sub in "${TOOLS[@]}"; do
  echo "---- ${sub} ----"
  "${ROOT}/deploy/build-one.sh" "${sub}"
  "${ROOT}/deploy/install-systemd-tool.sh" "${sub}"
done

echo "=== public probe ==="
sleep 1
for sub in "${TOOLS[@]}"; do
  h="${sub}.upays.in"
  code="$(curl -sk -o /dev/null -w '%{http_code}' --http1.1 --max-time 8 --resolve "${h}:443:127.0.0.1" "https://${h}/" || true)"
  dbg="$(curl -sk --http1.1 --max-time 5 --resolve "${h}:443:127.0.0.1" "https://${h}/__gt4port" || true)"
  echo "${h} home=${code} port=[${dbg//$'\n'/}]"
done

echo "OK: open existing access links (unchanged buttons) e.g. https://nxsm2.upays.in/analytics/overview/?searchType=domain"
echo "Log: tail -F /www/wwwroot/gt4rents.com/nxsm2/app.log"
