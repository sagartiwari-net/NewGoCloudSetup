#!/usr/bin/env bash
# Read-only health check of the Ahrefs report cache (gt4-neref). Changes nothing and prints no secrets.
BASE="/www/wwwroot/gt4rents.com"
LOG="$BASE/neref/app.log"
PID="$(systemctl show -p MainPID --value gt4-neref 2>/dev/null)"

echo "== service"
systemctl show gt4-neref -p ActiveState -p ActiveEnterTimestamp -p NRestarts 2>/dev/null
echo "pid=$PID"

echo "== cache settings the running process really has"
DIR="disk-cache"
if [[ -n "$PID" && "$PID" != 0 ]]; then
  tr '\0' '\n' <"/proc/$PID/environ" | grep -E '^AHREFS_(CACHE|BROWSER_CACHE|BATCH_MERGE|BARSTORE_URL)' || echo "(no AHREFS_CACHE settings at all)"
  d="$(tr '\0' '\n' <"/proc/$PID/environ" | sed -n 's/^AHREFS_CACHE_DIR=//p')"
  [[ -n "$d" ]] && DIR="$d"
  [[ "$DIR" = /* ]] || DIR="$(readlink "/proc/$PID/cwd")/$DIR"
fi
echo "cache folder: $DIR"

echo "== disk"
df -h "$DIR" /data 2>/dev/null
if t="$(mktemp "$DIR/.write-test.XXXXXX" 2>/dev/null)"; then echo "write test: ok"; rm -f "$t"; else echo "write test: FAILED"; fi

echo "== counters since the last restart"
curl -s -m 5 http://127.0.0.1:5391/api/disk-cache-stats; echo

echo "== saved files (newest last)"
for c in domain keyword; do
  echo "-- $c"
  ls -ltr --time-style='+%d-%m %H:%M' "$DIR/$c" 2>/dev/null | tail -4
done

echo "== cache messages in the log"
grep -a '\[CACHE\]' "$LOG" | tail -15
echo "== crashes"
grep -a -m5 -E '^panic:|^fatal error:' "$LOG" || echo none
