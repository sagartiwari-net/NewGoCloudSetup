#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
go test ./...
go build -o fssm2 .
echo "5StarSeoTools Semrush 2 local → http://127.0.0.1:6601/home/"
echo "cookie: cookie.json (PHPSESSID)"
exec ./fssm2
