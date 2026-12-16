#!/usr/bin/env bash
# Why did a domain not come from the cache?
#   bash deploy/cache-debug.sh on          then open the domain (twice / from two users)
#   bash deploy/cache-debug.sh example.com prints what was asked, then turns the log off
DIR="/www/wwwroot/gt4rents.com/neref"
if [[ "${1:-}" == "on" ]]; then
  touch "$DIR/cache-debug" && echo "Logging for 30 minutes. Now open the domain."
  exit 0
fi
[[ -n "${1:-}" ]] || { echo "Usage: $0 on | <domain>"; exit 1; }
rm -f "$DIR/cache-debug"
for ep in seGetMetrics seGetDomainRating seGetPageInfo; do
  echo "== $ep"
  grep -a '\[CACHE-KEY\]' "$DIR/app.log" | grep -a "/v4/$ep " | grep -aF "$1" | tail -6
done
echo "== counts for $1"
grep -a '\[CACHE-KEY\]' "$DIR/app.log" | grep -aF "$1" | grep -ao 'saved=[a-z]*' | sort | uniq -c
