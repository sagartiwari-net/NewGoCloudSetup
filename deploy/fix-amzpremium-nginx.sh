#!/usr/bin/env bash
# Fix broken CSS/JS/images (404) on *.amzpremium.com.
# Root cause: aaPanel's default vhost adds regex blocks like:
#   location ~ .*\.(js|css)?$ { expires 12h; ... }
#   location ~ .*\.(gif|jpg|jpeg|png|bmp|swf)$ { expires 30d; ... }
# In nginx, regex locations override `location /` (proxy_pass), so every .js/.css/image
# request gets served from disk (404) instead of proxying to the Go tool.
#
# Run ON the gt4rents server:
#   cd /www/wwwroot/gt4rents.com/_repo && git pull && ./deploy/fix-amzpremium-nginx.sh
set -euo pipefail

VHOST="/www/server/panel/vhost/nginx/amzpremium.com.conf"
if [[ ! -f "$VHOST" ]]; then
  echo "ERROR: $VHOST not found"
  exit 1
fi

BAK="${VHOST}.bak-staticfix-$(date +%Y%m%d%H%M%S)"
cp -a "$VHOST" "$BAK"
echo "Backup saved: $BAK"

python3 - "$VHOST" <<'PY'
import pathlib, re, sys

path = pathlib.Path(sys.argv[1])
txt = path.read_text()

def brace_block_end(src: str, open_brace_idx: int) -> int:
    depth = 0
    j = open_brace_idx
    while j < len(src):
        if src[j] == "{":
            depth += 1
        elif src[j] == "}":
            depth -= 1
            if depth == 0:
                return j + 1
        j += 1
    raise SystemExit("unbalanced brace in vhost")

# Match aaPanel static-asset regex location blocks (js/css/images/fonts) —
# NOT .well-known and NOT .user.ini/.git/.env security block.
STATIC_LOC_RE = re.compile(
    r"(?m)^[ \t]*location[ \t]+~[*]?[ \t]+[^\n{]*\.(?:\([^)\n]*\b(?:js|css|gif|jpg|jpeg|png|bmp|swf|ico|svg|webp|woff2?|ttf|eot|otf)\b[^)\n]*\)|(?:js|css|gif|jpg|jpeg|png|bmp|swf))[^\n{]*(?:\n[ \t]*)?\{"
)

removed = []
while True:
    m = STATIC_LOC_RE.search(txt)
    if not m:
        break
    open_b = txt.find("{", m.start())
    end = brace_block_end(txt, open_b)
    # Eat trailing newline if present
    if end < len(txt) and txt[end] == "\n":
        end += 1
    removed.append(txt[m.start():open_b].strip())
    txt = txt[:m.start()] + txt[end:]

path.write_text(txt)
print(f"Removed {len(removed)} static regex location block(s):")
for r in removed:
    print("  -", r)
PY

echo "== nginx -t && reload =="
if ! nginx -t; then
  echo "ERROR: nginx -t failed — restoring backup $BAK"
  cp -a "$BAK" "$VHOST"
  exit 1
fi
nginx -s reload

echo "== remaining location blocks in $VHOST =="
grep -nE 'location|proxy_pass' "$VHOST" || true

echo "== verify .js / .css / .png reach Go proxy (should NOT be nginx 404) =="
for test_url in \
  "https://amzccg.amzpremium.com/assets/test.js" \
  "https://amzccg.amzpremium.com/assets/test.css" \
  "https://cnva.amzpremium.com/cdn-proxy/web/test.js" \
  "https://grmm.amzpremium.com/index.js" \
  "https://amzcenv.amzpremium.com/test.png"; do
  host="${test_url#https://}"
  host="${host%%/*}"
  code=$(curl -sk -o /dev/null -w '%{http_code}' --http1.1 --resolve "$host:443:127.0.0.1" "$test_url" || true)
  echo "  $test_url → HTTP $code"
done

echo "DONE. Hard-refresh browser (Cmd+Shift+R / Ctrl+Shift+R) on *.amzpremium.com."
