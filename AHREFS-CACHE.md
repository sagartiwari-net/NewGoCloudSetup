# Ahrefs with cache (`neref.upays.in`, port 5391)

Second Ahrefs tool next to the old one. The old **Ahrefs** (`refs.*`, port 5291, `tools/ahrefs-go-proxy`) is unchanged.
First rollout: owner only, on `neref.upays.in`. Status: built and tested locally, **not yet verified on the server**.

## Pieces
| Piece | Where |
|---|---|
| Proxy | `tools/ahrefs-cache-go-proxy` (copy of `ahrefs-go-proxy` plus cache, exports, limits, logs) |
| Panel tool | **Ahrefs with cache** (created by panel-api on start, with website `neref.upays.in`, slug `neref`) |
| Panel page | **Ahrefs cache**: Overview, Reports, Users, Logs, Storage (`panel-api/ahrefs_cache_stats.go`, table `cache_events`) |
| Bar change | `ahrefs/server/internal_store.go` + one line in `ahrefs/server/main.go` |
| Server setup | `deploy/setup-ahrefs-cache.sh`, settings in `_secrets/neref.env` |

## How data is saved
1. **Report cache** (the proxy's own): `/data/ahrefs-cache` on the second SSD, 350 GB domain + 50 GB keyword reports.
   The same request from anyone (any user, any reseller of this tool) is answered from disk. No time expiry; only rows that
   Ahrefs signs expire with their signature. Full disk cap: oldest entries go first. A user can press Refresh (10 per hour).
2. **Bar store** (shared): `/var/lib/toolsmandi/ahrefs-cache` on the system disk, 80 GB + 20 GB, lifetime.
   **Only the Bar API opens this folder.** The proxy reads and writes through `http://127.0.0.1:8088/internal/store/get|put`
   (Batch Analysis rows). Batch feeds the Bar (DR, AR, traffic and so on); the reverse does **not** work: a domain that
   only the Bar has seen holds a few toolbar numbers, not the full Batch row, so Batch asks Ahrefs once and then saves it. Two processes must never open the folder directly:
   each keeps whole shards in memory and would overwrite the other's entries.
3. Batch full rows also live in the Bar store, so its 80 GB fills somewhat faster than before.

## Compression (report cache only)
`ahrefs_cache_pack.go` writes each new report in the background: column layout (for lists of same-shaped objects) plus
Brotli 11, or Brotli 11 alone, whichever is smaller, checked byte for byte; until written it is served from memory. On 215
saved reports (mostly ahrefs.com) it needed **1.79x less space** than the earlier zstd. Older records stay readable and are
not rewritten. Cost: CPU only (up to 4 cores, about 1 MB/s of raw data each). A restart drops reports not yet written.
`AHREFS_CACHE_PACK=0` returns to fast zstd; packed records stay readable. The Bar store is not affected.

## Bar change (for future Bar work)
- `internal_store.go`: two loopback-only endpoints, off unless `AHREFS_BAR_STORE_SECRET` (16+ chars) is set. Requests with
  `X-Forwarded-For` / `X-Real-IP` are refused. Never expose `/internal/` in nginx. Extension and Bar behaviour are unchanged.
- The proxy has its own copy of `ahrefs/server/filecache` in `barstore/` (record format and keys). **If the filecache format
  or key normalisation changes in the Bar, update that copy too.**
- Bar down: Batch treats the store as empty and uses official Ahrefs; nothing else breaks.

## Browser cache (user's own PC)
`ahrefs_browser_cache.go`: report answers are also kept in the browser (IndexedDB `tm-reports`, about 30 MB, 72 hours, per
user). A repeat or Back does not reach the server, so it is instant, uses **no credit**, and does **not** appear in the
panel logs or cache share. Refresh skips it; signed data expires with its signature. Static JS/CSS caching is unchanged.
Off: `AHREFS_BROWSER_CACHE=0` in `_secrets/neref.env`, then restart `gt4-neref`.

## Exports
Batch Analysis: the page's **Export** button is replaced by ours (whole list, CSV, no export limit, no Ahrefs call).
Other reports keep Ahrefs' Export; the floating **Unlimited export** button (current page only) is added next to it.

## Limits (per website, per user)
Daily credits, weekly exports, **daily exports**, **credits per minute** (website form; -1 unlimited, 0 blocked).
Credits count even when the answer comes from the server cache (not from the browser cache below). "Unlimited export" (current page only) uses no export limit.
Accounts are assigned by least load (fewest running sessions). Security, switching and credit refund are as in the old proxy.

## Deploy
```bash
cd /www/wwwroot/gt4rents.com/_repo && git pull origin main
./deploy/setup-ahrefs-cache.sh          # Bar API + new tool (needs /data mounted)
./deploy/build-panel.sh && ./deploy/build-panel-ui.sh && ./deploy/install-systemd-panel.sh
cp deploy/nginx-host-port.map.conf /www/server/panel/vhost/nginx/gt4rents-host-port.map.conf && nginx -t && nginx -s reload
```
DNS and SSL: covered by the `*.upays.in` wildcard. Later updates of the tool: `./deploy/build-one.sh neref && systemctl restart gt4-neref` (systemd starts it again after a reboot).

### Panel, owner-only test
1. Websites → **Ahrefs with cache** (`neref.upays.in`): set limits and credits per minute. Add an account (cookie + user agent).
2. Product Mapping: map a product id that only your own member account has.
3. Access page: allow this website for the ToolsMandi member site. Member button slug: `neref`.
Without steps 2 and 3 nobody can open it.

### ToolWaly (`neref.toolwaly.com`, slug `twneref`)
Website row and reseller assignment are seeded by panel-api; wildcard DNS and SSL already exist. After deploy: copy the nginx
map, then in the panel add ToolWaly's cookie and user agent, map their product id and allow it on the Access page.

### Another reseller
Same process and port: DNS A record, aaPanel site proxying to `127.0.0.1:5391` (see `RESELLERS.md`), then in the panel a new
website with tool **Ahrefs with cache**, the reseller assigned, its own cookie, product id and limits. The report cache is shared.

### Tanveer (`neref.prideseotools.com`, slug `pdneref`) and T4 Toolz (`neref.t4toolz.com`, slug `t4neref`)

panel-api creates both websites on start (`ahrefs_cache_resellers.go`) and never edits them again. Tanveer's goes to the
reseller `Tanveer`; T4 Toolz's goes to whoever manages `ah2.t4toolz.com`. Their old Ahrefs websites stay as they are.
DNS and SSL already answer for both names. On the server:

```bash
cd /www/wwwroot/gt4rents.com/_repo && git pull origin main && ./deploy/build-panel.sh && systemctl restart gt4-panel-api && bash deploy/add-ahrefs-cache-resellers.sh
```

Then in the panel, for each: add the cookie and user agent, map the product id and allow it on the Access page.

## Check on the server
- [ ] Login from the member area, device lock, session length, a copied cookie in a second browser is refused
- [ ] Account assignment (least load) and switching when an account is logged out; credit refunded
- [ ] Same report twice: second comes from cache (panel Logs)
- [ ] Batch: the same list a second time is answered from cache; a domain run in Batch shows numbers in the Bar
- [ ] Batch Export opens our own CSV dialog (never Google Sheets / Ahrefs export)
- [ ] Limits: per minute, daily export
- [ ] `df -h /data`, `neref/app.log`, `ahrefs-bar-api.log`

## Rollback
```bash
systemctl disable --now gt4-neref
cp /www/wwwroot/gt4rents.com/ahrefs-bar-api/ahrefs-bar-api.prev /www/wwwroot/gt4rents.com/ahrefs-bar-api/ahrefs-bar-api
systemctl restart ahrefs-bar-api
```
The old Ahrefs and the Bar extension keep working throughout.

## Not done
- Panel cookie automation works only for the tool named "Ahrefs"; here cookies are pasted.
- Least load counts every unexpired session, idle ones too.

## Panel: request logs and how long numbers are kept

- **Single requests** (`cache_events`): today and yesterday (IST). The panel's cleanup (every 2 minutes) removes older ones.
- **Daily totals** (`cache_daily`): 90 days. A row is added to the totals in the same transaction that removes it from
  the log, so Overview, Reports and Users never count twice and do not change when logs are removed.
- **Clear logs** (Logs tab, master only): empties the log for the chosen website, or one user from "View logs".
  The cleared users also leave the Users list; Overview and Reports keep their numbers.
- Code: `panel/panel-api/ahrefs_cache_retention.go`.


## Same view settings for everyone

Each Ahrefs account saves its own view settings (compare with, volume mode, chart range) and the page
puts them into report requests. Different accounts therefore made different cache keys. The proxy now
answers `/v4/tkGetSeSettings` with one fixed set (`ahrefs_view_settings.go`; overview compares with the
previous week). Changing a setting on the page works until reload. Check with `deploy/cache-debug.sh`.

## Limits: batch export, daily exports, card

- Batch Analysis: viewing a batch costs credits (1 per 200 targets); our own export download adds the rows in the file
  to the weekly and daily export limits and is refused if it would pass them. Other free exports stay free.
- The daily export number is rebuilt by the panel's reset job from the weekly export events (it has no event of its
  own). Before, a row created by the first export had no stored period and was wiped to 0 within 2 minutes.
  The reset job now also logs `meter rebuilt from usage events` if it ever changes a meter without a stored period.
- Limit card: username next to the title, every meter reads `used / limit` with a bar that fills as it is used.
