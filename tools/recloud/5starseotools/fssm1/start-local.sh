#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
go test ./...
go build -o fssm1 .
echo "5StarSeoTools Semrush 1 local → http://127.0.0.1:6600/home/"
echo "cookie: cookie.json (PHPSESSID)"
exec ./fssm1
