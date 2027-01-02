# Reseller tools inventory

Living list: kis reseller ko kaun sa tool / URL diya hai, aur kaise add hua.  
Naya tool / extra link add karo to **isi file mein row update karo**.

Server IP: `65.109.16.196`  
Owner public hosts: `*.upays.in` (legacy `*.gt4rents.com` same ports)  
Panel DB: MySQL `gt4rents`

## Model (sab resellers same rule)

| Share (ek process) | Alag (har website row) |
|--------------------|-------------------------|
| Go binary, port, systemd `gt4-<sub>` | Domain, cookie/account, limits, users, sessions, logs, Telegram, access button (`access_slug`) |

Ek tool = ek port. Reseller ka host usi port pe reverse-proxy hota hai; panel mein **alag website** + **apna mapped account**.

---

## Kaise add hota hai (methods)

| Method | Kab use | Repo pieces |
|--------|---------|-------------|
| **A. Friend wildcard / one vhost** | Poora domain `*.friend.com` isi box pe (SeoGroupBuy) | `deploy/nginx-seogbtools.server.conf` + `deploy/nginx-host-port.map.conf` + SQL |
| **B. Per-host aaPanel site** | Har subdomain alag site (ToolWaly, T4, AmzPremium) | DNS A → IP, aaPanel Static site → `127.0.0.1:<port>`, SSL LE |
| **C. Panel seed (auto)** | Panel API start pe rows ensure | `panel/panel-api/seed.go` (`ensureToolWalySites`, `ensureSeoGroupBuyExtraSites`, `ensureAmzPremiumSoftwareSites`, `ensureAmzPremiumExtraSellerAmp`, `ensureT4ToolzAhrefs`) |
| **D. One-shot SQL** | Pehli baar / seed se pehle live DB | `deploy/add-seogbtools-reseller.sql`, `deploy/add-seogbtools-extra-smrs-cgpt.sql`, `deploy/add-amzpremiumsoftware-reseller.sql`, `deploy/add-amzpremium-extra-selleramp.sql`, `deploy/add-prideseotools-ahrefs.sql`, `deploy/add-prideseotools-smrspro.sql`, `deploy/add-prideseotools-tools.sql` |

Nginx map (host → port) hamesha update: `deploy/nginx-host-port.map.conf` mein line → push → server pe `git pull` → `./deploy/add-map-host.sh <host>`.
Server par is map ki 4 copies hain aur nginx mein **aakhri load hui copy** chalti hai. Sirf ek copy update karne se `404 Not Found` aata hai (`https://<host>/__gt4port` par `tool_port=0`). Script har copy mein sirf wahi ek host jodti hai, baaki lines nahi chhedti.

---

## Semrush Pro (`:5341`) — server deploy (owner + har reseller)

**Ek hi process:** `gt4-smrspro` / `tools/semrush-official-pool` on `127.0.0.1:5341`.  
**Host → `websites.id`** — owner `smrspro.upays.in`, Pride `smrspro.prideseotools.com`, kal ka naya reseller host **sab isi binary** se chalenge; alag deploy per friend **nahi** (sirf map line + panel website + accounts).

**Is deploy mein kya aata hai (Dec 2026+):**

- Reseller isolation (owner cookies kabhi doosre host pe nahi)
- Mapped Account cookie support jab Auto-Pool empty ho
- Hourly report limit → account switch + `cooldown` + panel **30s** silent HTTP probe se auto-recover

**Jab bhi repo me Semrush Pro / panel pool changes pull karo, server pe yeh chalao:**

```bash
cd /www/wwwroot/gt4rents.com/_repo
git pull origin main
./deploy/build-panel.sh && ./deploy/start-panel-api.sh   # 30s cooldown recovery + pool APIs
./deploy/push-semrush-pro.sh                              # :5341 official-pool binary + nginx map + restart gt4-smrspro
```

Optional UI: `./deploy/build-panel-ui.sh && ./deploy/start-panel-ui.sh` (e.g. Mapped Accounts `cooldown` badge).

**Naya reseller Semrush Pro add:** map host → `5341`, SQL/seed row, **us website ke** Mapped / Official / Auto-Pool accounts — upar wala deploy **same**; extra script nahi.

**Classic Semrush (`:5141`, e.g. `smrs.upays.in`, `psem.*`)** alag tool hai — hourly limit wahan `semrush-new-go-proxy` me hai:

```bash
cd /www/wwwroot/gt4rents.com/_repo
git pull origin main
./deploy/build-one.sh smrs && systemctl restart gt4-smrs.service
```

---

## 1. SeoGroupBuy

| Field | Value |
|-------|--------|
| Panel username | `SeoGroupBuy` |
| Domain | `seogbtools.com` |
| Routing | **Method A** — ek aaPanel site `*.seogbtools.com` → host-port map |
| Base catalog | **Method D** — `deploy/add-seogbtools-reseller.sql`: har `*.upays.in` website → `*.seogbtools.com` copy (`SeoGroupBuy <name>`), product `["seogbtools"]`, slug `sgb` + owner slug |
| Slug fix | `deploy/fix-seogbtools-access-slugs.sql` |
| Name fix | `deploy/fix-seogbtools-website-names.sql` |
| Assign | `operator_websites` → username `SeoGroupBuy` |

### Extra links (Nov 2026) — Semrush ×5, ChatGPT ×3

**Method C+D:** `deploy/add-seogbtools-extra-smrs-cgpt.sql` + `ensureSeoGroupBuyExtraSites` in `seed.go`.  
Product id abhi: **`5`**. Mapped account: **none** (jab ready ho tab panel se).  
Same ports as owner: Semrush `5141`, ChatGPT `5151`.

| Panel name | URL | Access slug | Port | Notes |
|------------|-----|-------------|------|-------|
| SeoGroupBuy Semrush | `https://smrs.seogbtools.com` | `sgbsmrs` | 5141 | Base copy from upays |
| SeoGroupBuy Semrush 2 | `https://smrs2.seogbtools.com` | `sgbsmrs2` | 5141 | Extra |
| SeoGroupBuy Semrush 3 | `https://smrs3.seogbtools.com` | `sgbsmrs3` | 5141 | Extra |
| SeoGroupBuy Semrush 4 | `https://smrs4.seogbtools.com` | `sgbsmrs4` | 5141 | Extra |
| SeoGroupBuy Semrush 5 | `https://smrs5.seogbtools.com` | `sgbsmrs5` | 5141 | Extra |
| SeoGroupBuy ChatGPT | `https://cgpt.seogbtools.com` | `sgbcgpt` | 5151 | Base copy from upays |
| SeoGroupBuy ChatGPT 2 | `https://cgpt2.seogbtools.com` | `sgbcgpt2` | 5151 | Extra |
| SeoGroupBuy ChatGPT 3 | `https://cgpt3.seogbtools.com` | `sgbcgpt3` | 5151 | Extra |

Baaki tools: same short subdomain as upays, e.g. Envato `https://envt.seogbtools.com` → port `5261`, slug `sgbenvt`. Full list = nginx map entries `*.seogbtools.com`.

**Isolation note (2026-11-03):** Envato cookie pehle owner `envt.upays.in` pe gir rahi thi; fix `envato-go-proxy` session `website_id` se load karta hai (`a0a27e4`). Deploy: `./deploy/build-one.sh envt && ./deploy/start-tool.sh envt` (git pull pehle successful hona chahiye).

---

## 2. ToolWaly

| Field | Value |
|-------|--------|
| Panel username | `ToolWaly` |
| Domain | `toolwaly.com` |
| How added | **Method B + C** — alag aaPanel sites; `ensureToolWalySites` in `seed.go` |
| Product placeholder | `["toolwaly"]` (aMember pe asli id badlo) |

| Panel name | URL | Port | Shares process with |
|------------|-----|------|---------------------|
| ToolWaly Ahrefs | `https://refs.toolwaly.com` | 5291 | `refs.upays.in` |
| ToolWaly Semrush | `https://smrs.toolwaly.com` | 5141 | `smrs.upays.in` |
| ToolWaly Canva | `https://cnva.toolwaly.com` | 4501 | `cnva.upays.in` |
| ToolWaly Grammarly | `https://grammarly.toolwaly.com` | 4911 | `grmm.upays.in` |
| ToolWaly Envato | `https://envt.toolwaly.com` | 5261 | `envt.upays.in` |

DNS: grey A records for `refs`, `smrs`, `cnva`, `grammarly`, `envt` → `65.109.16.196`.  
Is reseller ko owner (`upays`/`gt4rents`) websites assign mat rakho — sirf in ToolWaly rows.

---

## 3. AmzPremiumToolz (`amzpremiumsoftware.com`)

| Field | Value |
|-------|--------|
| Panel username | `AmzPremiumToolz` |
| Domain | `amzpremiumsoftware.com` |
| How added | **Method A-style wildcard + C + D** — `deploy/add-amzpremiumsoftware-reseller.sql`, `ensureAmzPremiumSoftwareSites` / `ensureAmzPremiumExtraSellerAmp`, nginx map + `nginx-amzpremiumsoftware.server.conf` |
| Product | default `["amzpremium"]`; **SellerAmp (all 10)** → `["5"]` |
| Accounts | SQL **does not** insert accounts — panel se cookie map karo |

| Panel name | URL | Access slug | Port | Owner twin |
|------------|-----|-------------|------|------------|
| AmzPremium ChatGPT | `https://cht.amzpremiumsoftware.com` | `amzcgpt` | 5151 | `cgpt.upays.in` |
| AmzPremium Claude | `https://cld.amzpremiumsoftware.com` | `amzclud` | 5171 | `clud.upays.in` |
| AmzPremium Jungle Scout | `https://jngl.amzpremiumsoftware.com` | `amzjngl` | 5211 | `jngl.upays.in` |
| AmzPremium eRank | `https://ernk.amzpremiumsoftware.com` | `amzernk` | 5191 | `ernk.upays.in` |
| AmzPremium SellerAmp | `https://seller.amzpremiumsoftware.com` | `amzsllr` | 5161 | `sllr.upays.in` |
| AmzPremium Helium Learning | `https://hlearn.amzpremiumsoftware.com` | `amzhlml` | 5221 | `hlml.upays.in` |
| AmzPremium Zik Analytics | `https://zik.amzpremiumsoftware.com` | `amzzik` | 5251 | `zknl.upays.in` |
| AmzPremium EHunt | `https://eht.amzpremiumsoftware.com` | `amzeht` | 6611 | `eht.upays.in` |

### Extra SellerAmp (Nov 2026) — ×10 total

**Method C+D:** `deploy/add-amzpremium-extra-selleramp.sql` + `ensureAmzPremiumExtraSellerAmp`.  
Product: **`5`** (base `seller` + `seller2`–`seller10`). Port `5161`. Mapped account: none until panel se.

| Panel name | URL | Access slug |
|------------|-----|-------------|
| AmzPremium SellerAmp 2 | `https://seller2.amzpremiumsoftware.com` | `amzsllr2` |
| AmzPremium SellerAmp 3 | `https://seller3.amzpremiumsoftware.com` | `amzsllr3` |
| AmzPremium SellerAmp 4 | `https://seller4.amzpremiumsoftware.com` | `amzsllr4` |
| AmzPremium SellerAmp 5 | `https://seller5.amzpremiumsoftware.com` | `amzsllr5` |
| AmzPremium SellerAmp 6 | `https://seller6.amzpremiumsoftware.com` | `amzsllr6` |
| AmzPremium SellerAmp 7 | `https://seller7.amzpremiumsoftware.com` | `amzsllr7` |
| AmzPremium SellerAmp 8 | `https://seller8.amzpremiumsoftware.com` | `amzsllr8` |
| AmzPremium SellerAmp 9 | `https://seller9.amzpremiumsoftware.com` | `amzsllr9` |
| AmzPremium SellerAmp 10 | `https://seller10.amzpremiumsoftware.com` | `amzsllr10` |

Seed is reseller ko **sirf** `*.amzpremiumsoftware.com` websites pe rakhta hai (purani shared upays rows hata deta hai).

---

## 4. AmzToolsConsultant (automation)

Keepa / Home / Shared tools and Semrush pool use **different** credentials — do not mix.

### 4a. Keepa + Home + Shared tools

| Field | Value |
|-------|--------|
| Credential | `Amz Tools Consultant` / provider `amztoolsconsultant` (panel password = portal login for tools) |
| Homepage job | `AmzToolsConsultant Home` (`job_kind=session`) — portal login → Storage + Diamond/shared tools |
| Shared update job | **`AmzToolsConsultant Shared`** — Helium10 Diamond; Platinum / SellerAmp / ChatGPT / Freedom Ticket / Niche Scraper / Envato follow via Shared cookies |
| Separate job | **`AmzToolsConsultant Keepa`** — browseanywhere cookie (not shared with the others) |
| Seed | `ensureAmzToolsConsultantJobs` — Home + Shared + Keepa; never touches Semrush pool |

### 4b. Semrush recloud pool (sr02) — separate login

| Field | Value |
|-------|--------|
| Credential | `Amz Semrush Pool` / provider `amz_sr02` |
| Jobs | `Amz Semrush Pool Home` + `Amz Semrush Pool (sr02)` |
| Seed | `ensureAmzRecloudPoolJob` + `deploy/seed-recloud-pool-prod.sh` (`AMZ_SR02_USER` / `AMZ_SR02_PASS`) |
| Note | Pool seed must **not** upsert `amztoolsconsultant` |

Restart panel-api after deploy. Interval copies Home (default 22 min).

---

## 5. T4 Toolz

| Field | Value |
|-------|--------|
| Domain | `t4toolz.com` |
| How added | **Method A-style wildcard + C** — aaPanel `t4toolz.com` / `*.t4toolz.com` + map `ah2.t4toolz.com`→5291; `ensureT4ToolzAhrefs` in `seed.go` |
| Product | `["t4toolz"]` |

| Panel name | URL | Access slug | Port | Shares |
|------------|-----|-------------|------|--------|
| T4 Toolz Ahrefs | `https://ah2.t4toolz.com` | `t4refs` | 5291 | Ahrefs / `refs.upays.in` |
| T4 Toolz Ahrefs with cache | `https://neref.t4toolz.com` | `t4neref` | 5391 | `AHREFS-CACHE.md` |
| T4 Toolz ChatGPT | `https://cgpt.t4toolz.com` | `t4cgpt` | 5151 | ChatGPT / `cgpt.upays.in` |
| T4 Toolz Claude AI | `https://clud.t4toolz.com` | `t4clud` | 5171 | Claude / `clud.upays.in` |
| T4 Toolz Semrush | `https://smrs.t4toolz.com` | `t4smrs` | 5141 | Semrush / `smrs.upays.in` |

SQL: `deploy/add-t4toolz-cgpt-clud.sql` · seed: `ensureT4ToolzCgptClud`. Map lines `cgpt.t4toolz.com` / `clud.t4toolz.com`.  
Semrush: `deploy/add-t4toolz-smrs.sql` · seed: `ensureT4ToolzSmrs` · product **`["5"]`** · map `smrs.t4toolz.com`→5141. No new aaPanel site when `*` DNS + wildcard vhost already exist.  
**Mapped Accounts are per website** — T4 Toolz Semrush must have its own Semrush cookie; the shared `:5141` process must not fall back to `smrs.upays.in` / `cookie.txt`.

**Nginx 404 on cgpt/clud (DB+map OK):** map alone is not enough — `t4toolz.com.conf` must proxy `$tool_port` (Method A). ah2 may be a separate hardcoded site; cgpt/clud need the wildcard vhost.

```bash
cd /www/wwwroot/gt4rents.com/_repo
git pull origin main
chmod +x deploy/fix-t4toolz-nginx.sh
./deploy/fix-t4toolz-nginx.sh
# expect Access Denied / tool HTML — not nginx "404 Not Found"
```

---

## 5b. Tanveer / PrideSeoTools (`prideseotools.com`)

| Field | Value |
|-------|--------|
| Panel username | `Tanveer` |
| Domain | `prideseotools.com` |
| Prefix | `pd` + tool short (e.g. Ahrefs → `pdrefs`) |
| How added | **Method A + C + D** — aaPanel site `prideseotools.com` / `*.prideseotools.com` + `deploy/nginx-prideseotools.server.conf` + host-port map; `ensurePrideSeoToolsAhrefs`; `deploy/add-prideseotools-ahrefs.sql` |
| Product | `["prideseotools"]` (aMember pe asli id badlo) |
| Accounts | SQL/seed **does not** insert cookies — panel se map karo |

| Panel name | URL | Access slug | Port | Shares |
|------------|-----|-------------|------|--------|
| Tanveer Ahrefs | `https://refs.prideseotools.com` | `pdrefs` | 5291 | Ahrefs / `refs.upays.in` |
| Tanveer Ahrefs with cache | `https://neref.prideseotools.com` | `pdneref` | 5391 | `AHREFS-CACHE.md` |
| Tanveer Semrush Pro | `https://smrspro.prideseotools.com` | `pdsmrspro` | 5341 | Semrush Pro / `smrspro.upays.in` (`auto_pool`) |
| Tanveer AnswerThePublic | `https://nswr.prideseotools.com` | `pdnswr` | 4931 | `nswr.upays.in` · product `2` |
| Tanveer Canva | `https://cnva.prideseotools.com` | `pdcnva` | 4501 | `cnva.upays.in` · product `4` |
| Tanveer ChatGPT | `https://cgpt.prideseotools.com` | `pdcgpt` | 5151 | `cgpt.upays.in` · product `5` |
| Tanveer Envato | `https://envt.prideseotools.com` | `pdenvt` | 5261 | `envt.upays.in` · product `14` |
| Tanveer Grammarly | `https://grmm.prideseotools.com` | `pdgrmm` | 4911 | `grmm.upays.in` · product `21` |
| Tanveer Helium 10 | `https://hhlm.prideseotools.com` | `pdhhlm` | 5201 | `hhlm.upays.in` · product `22` |
| Tanveer Jasper | `https://jspr.prideseotools.com` | `pdjspr` | 4511 | `jspr.upays.in` · product `25` |
| Tanveer Jungle Scout | `https://jngl.prideseotools.com` | `pdjngl` | 5211 | `jngl.upays.in` · product `27` |
| Tanveer Leonardo | `https://lnrd.prideseotools.com` | `pdlnrd` | 4601 | `lnrd.upays.in` · product `28` |
| Tanveer Placeit | `https://plct.prideseotools.com` | `pdplct` | 4611 | `plct.upays.in` · product `35` |
| Tanveer Prezi | `https://pprz.prideseotools.com` | `pdpprz` | 4751 | `pprz.upays.in` · product `5` |
| Tanveer Academi | `https://acdm.prideseotools.com` | `pdacdm` | 6614 | `acdm.upays.in` · product `5` |
| Tanveer QuillBot | `https://qllb.prideseotools.com` | `pdqllb` | 5311 | `qllb.upays.in` · product `38` |
| Tanveer SellerAmp | `https://sllr.prideseotools.com` | `pdsllr` | 5161 | `sllr.upays.in` · product `44` |
| Tanveer SEO Site Checkup | `https://sstc.prideseotools.com` | `pdsstc` | 4661 | `sstc.upays.in` · product `46` |
| Tanveer Similarweb | `https://smlr.prideseotools.com` | `pdsmlr` | 5071 | `smlr.upays.in` · product `50` |
| Tanveer SpyFu | `https://spyf.prideseotools.com` | `pdspyf` | 4941 | `spyf.upays.in` · product `53` |
| Tanveer Storybase | `https://stry.prideseotools.com` | `pdstry` | 4551 | `stry.upays.in` · product `54` |
| Tanveer WriteHuman | `https://wrth.prideseotools.com` | `pdwrth` | 5321 | `wrth.upays.in` · product `60` |
| Tanveer Zik Analytics | `https://zknl.prideseotools.com` | `pdzknl` | 5251 | `zknl.upays.in` · product `61` |
| Tanveer Sell The Trend | `https://sllt.prideseotools.com` | `pdsllt` | 4591 | `sllt.upays.in` · product: panel Product Mapping me asli aMember id |
| Tanveer Ubersuggest | `https://brsg.prideseotools.com` | `pdbrsg` | 5281 | `brsg.upays.in` · product: panel Product Mapping me asli aMember id |
| Tanveer Coursera | `https://crsr.prideseotools.com` | `pdcrsr` | 4701 | `crsr.upays.in` · product: panel Product Mapping me asli aMember id |
| Tanveer Udemy | `https://udmy.prideseotools.com` | `pdudmy` | 4800 | `udmy.upays.in` · product: panel Product Mapping me asli aMember id |
| Tanveer TradingView | `https://trdv.prideseotools.com` | `pdtrdv` | 5401 | `trdv.upays.in` · product: panel Product Mapping me asli aMember id |
| Tanveer EHunt | `https://eht.prideseotools.com` | `pdeht` | 6611 | `eht.upays.in` · product: panel Product Mapping me asli aMember id |
| Tanveer WordHero | `https://wh.prideseotools.com` | `pdwh` | 5322 | `wh.upays.in` · product: panel Product Mapping me asli aMember id |
| Tanveer Scite | `https://ssct.prideseotools.com` | `pdssct` | 4761 | `ssct.upays.in` · product: panel Product Mapping me asli aMember id |
| Tanveer ClosersCopy | `https://clsr.prideseotools.com` | `pdclsr` | 5241 | `clsr.upays.in` · product: panel Product Mapping me asli aMember id |
| Tanveer Wordtune | `https://wrdt.prideseotools.com` | `pdwrdt` | 4631 | `wrdt.upays.in` · product: panel Product Mapping me asli aMember id |

**One-click tools (Dec 2026):** Method A+C+D — `deploy/add-prideseotools-tools.sql` + `ensurePrideSeoToolsTools` + `deploy/add-prideseotools-tools.sh`.  
Coursera, Udemy, TradingView, EHunt, WordHero, Scite, ClosersCopy, Wordtune: sirf seed + map. SQL nahi chalana: `build-panel.sh` + `start-panel-api.sh` website bana deta hai, phir `./deploy/add-map-host.sh <host>`.  
Same owner ports. No new aaPanel site. Cookies are **not** copied from `upays.in` — map each Tanveer website in the panel.  
Product ids are the numbers from Tanveer’s aMember list. ChatGPT uses `5`, same id already used by Tanveer Semrush Pro.

**Semrush Pro (Dec 2026):** Method C+D — `deploy/add-prideseotools-smrspro.sql` + `ensurePrideSeoToolsSmrsPro`.  
Product **`["5"]`**. Kind **`auto_pool`**. Limits: daily `credits` + `per_min_limit` (copy from `smrspro.upays.in`, fallback `50` / `10`).  
Accounts: panel **Mapped Accounts** / **Official Pool** / **Auto-Pool Accounts** for **Tanveer Semrush Pro only** — **RankyTools sync mat chalao** is website pe.  
`:5341` is **host-isolated** (`Host` → `websites.id`). Empty Tanveer pool = unavailable — **owner `smrspro.upays.in` cookies are never shared**.  
Map: `smrspro.prideseotools.com` → `5341`. Naya aaPanel site nahi — wildcard `*.prideseotools.com` already.  
Deploy isolation fix: `./deploy/push-semrush-pro.sh` (builds `tools/semrush-official-pool`).

**Method A scale (kal naya tool = no new aaPanel site):**

1. Cloudflare DNS grey: `@` + `*` A → `65.109.16.196` (same as `upays.in` / `seogbtools.com`)
2. One aaPanel site primary = `prideseotools.com` (never `*.…` as primary)
3. Conf: `server_name *.prideseotools.com prideseotools.com;` + `location /` → `$tool_port` (`deploy/nginx-prideseotools.server.conf`)
4. **Wildcard SSL** (setup.md §4d / DOMAIN-MIGRATE Phase 3) — HTTP-01 wildcard nahi chalega:
   - Site SSL → Let’s Encrypt
   - Domains: `prideseotools.com` **and** `*.prideseotools.com`
   - Verify: **DNS** + Cloudflare API token (Zone DNS Edit) — manual TXT bhi OK
   - Apply → Force HTTPS → Auto Renew
   - Cloudflare SSL/TLS → **Full**
5. Naya tool baad mein: sirf map line + panel/SQL row (`pd` + short). **Naya aaPanel site mat banao.**

Nginx: paste `deploy/nginx-prideseotools.server.conf` into aaPanel **Conf**; keep SSL/443 cert lines.

---

## 6. SemrushToolz / AmzPremiumToolz (legacy shared rows)

Purana seed kabhi-kabhi reseller ko **owner** websites pe assign karta tha (alag domain se pehle). Ab preferred: alag friend domain (upar sections).

| Reseller | Seed-linked tool names (legacy) | Prefer instead |
|----------|----------------------------------|----------------|
| SemrushToolz | Semrush, ChatGPT, Envato, Ubersuggest, Helium 10 | Apna domain + Method B jab ready ho |
| AmzPremiumToolz | Helium 10, ChatGPT, Claude AI | Section 3 `amzpremiumsoftware.com` |

---

## WordHero (owner)

| Field | Value |
|-------|--------|
| Tool | WordHero |
| Public host | `wh.upays.in` (keyword **wh**) |
| Legacy | `wordhero.gt4rents.com` |
| Port | `5322` |
| Upstream | `https://wordhero.aivolut.com/dashboard` |
| Login cookie | GoAuto cookies — `sb-raclhlkqknriixxxbwvv-auth-token` (Supabase) |
| Access slug | `wh` |
| Folder | `tools/wordhero-go-proxy` |
| SQL | `deploy/add-wordhero.sql` |
| Overlay | `deploy/configs/wordhero.config.overlay.json` |

Reseller model: same port `5322`, alag website row + mapped account (owner cookie share mat karo). Logout → account switch + Analytics logout events (Telegram later). Device fingerprint / cookie-share lock WriteHuman shell jaisa.

Deploy sketch:

```bash
cd /www/wwwroot/gt4rents.com/_repo && git pull
cp deploy/nginx-host-port.map.conf /path/to/nginx/include/   # then nginx -t && reload
./deploy/build-one.sh wordhero && ./deploy/install-systemd-tool.sh wordhero
./deploy/build-panel.sh && ./deploy/start-panel-api.sh
# optional if seed miss:
mysql -ugt4rents -p gt4rents < deploy/add-wordhero.sql
```

DNS: `wh.upays.in` → `65.109.16.196`. aaPanel site → `127.0.0.1:5322`.

---

## Udemy (owner)

| Field | Value |
|-------|--------|
| Tool | Udemy |
| Public host | `udmy.upays.in` (keyword **udmy**) |
| Port | `4800` |
| Upstream | `https://www.udemy.com` |
| Home | `/home/my-courses/` |
| Login cookie | Chrome cookie array (`csrftoken`, `client_id`, `access_token`) |
| Folder | `tools/udemy-go-proxy` |
| Overlay | `deploy/configs/udemy.config.overlay.json` |
| Extra CDN | `*.udemycdn.com`, `frontends.udemycdn.com` |
| Access slug | `udmy` |
| Blocked | `/user/edit-account/`, `/user/edit-profile/`, `/setting/`, `/payment/` |

Reseller model: same port `4800`, alag website row + mapped account (owner cookie share mat karo). Logout detect: `/join/login`, `/join/signup`, `/logout`, API "Authentication credentials were not provided". CSRF token browser mein inject hota hai, `window.fetch` patch `X-CSRFToken` header add karta hai.

Naya official tool add karne ka pura order (Udemy jaisa):

```bash
cd /www/wwwroot/gt4rents.com/_repo && git pull origin main
./deploy/build-one.sh udemy && ./deploy/install-systemd-tool.sh udemy   # reboot par bhi chalega
./deploy/build-panel.sh && ./deploy/start-panel-api.sh                  # website row: ensureUdemy in seed.go
./deploy/add-map-host.sh udmy.upays.in                                  # nginx map, sab copies
```

Phir panel: Mapped Accounts mein cookie + user agent, Product Mapping mein asli aMember id (seed ka `udemy` sirf placeholder hai), Access se naya link.

DNS, SSL aur aaPanel site: `*.upays.in` wildcard se ho jaata hai, kuch naya nahi banana. SQL se website row mat banao, seed banata hai.

Reseller ko dena ho: map mein `udmy.<reseller domain>` → `4800`, panel mein tool **Udemy** ki nayi website + uska apna account, phir `./deploy/add-map-host.sh udmy.<reseller domain>`.

---

## TradingView (owner)

| Field | Value |
|-------|--------|
| Tool | TradingView |
| Public host | `trdv.upays.in` (keyword **trdv**) |
| Port | `5401` |
| Upstream | `https://www.tradingview.com` (API hosts `/ext-host/<host>/` se) |
| Home | `/chart/` |
| Login cookie | Chrome cookie array (`sessionid` aur `sessionid_sign` dono zaroori) + usi browser ka user agent |
| Folder | `tools/tradingview-go-proxy` |
| Overlay | `deploy/configs/tradingview.config.overlay.json` |
| Access slug | `trdv` |
| Blocked | account, settings, billing, pricing, support, refer, publish, logout, broker trading |

```bash
cd /www/wwwroot/gt4rents.com/_repo && git pull origin main
./deploy/build-one.sh tradingview && ./deploy/install-systemd-tool.sh tradingview
./deploy/build-panel.sh && ./deploy/start-panel-api.sh                  # website row: ensureTradingView in seed.go
./deploy/add-map-host.sh trdv.upays.in                                  # nginx map, sab copies
```

Phir panel: Mapped Accounts mein cookie + user agent, Product Mapping mein asli aMember id (seed ka `tradingview` sirf placeholder hai), Access se naya link.

Dhyan rahe:

- Price WebSocket se aata hai, isliye nginx mein `Upgrade` / `Connection $connection_upgrade` headers zaroori hain (wildcard template mein hain).
- TradingView khud ginta hai ki account kitni jagah khula hai. Zyada users ke liye zyada accounts jodo.
- Ek account ke sab users ko wahi layouts, drawings, watchlist aur alerts dikhte hain, aur koi bhi unhe badal ya delete kar sakta hai. Account sirf apne paas ka ho.
- NSE ka real-time data tab milega jab account owner asli TradingView par exchange agreement bharega.

Reseller ko dena ho: map mein `trdv.<reseller domain>` → `5401`, panel mein tool **TradingView** ki nayi website + uska apna account, phir `./deploy/add-map-host.sh trdv.<reseller domain>`.

---

## RankyTools (owner) — ChatGPT offline

| Tool | Host | Port | Status |
|------|------|------|--------|
| RankyTools Semrush | `ryksm1.upays.in` | 6500 | Live — cookie source for other Ranky tools |
| RankyTools ChatGPT | `rykcp.upays.in` | 6502 | **OFF** (Nov 2026) — Ranky ChatGPT gateway kept hanging (inject/CDN/SPA). Code kept; Access product `5` unmapped. Re-enable only after stable. SQL: `deploy/disable-rankytools-chatgpt.sql` |

Baaki `ryk*` tools product `5` pe mapped rahte hain (`deploy/map-rankytools-product-5.sql`).

---

## Academi (owner)

| Field | Value |
|-------|--------|
| Tool | Academi (academi.cx) |
| Public host | `acdm.upays.in` (keyword **acdm**) |
| Legacy | `academi.gt4rents.com` |
| Port | `6614` |
| Upstream | `https://academi.cx/dashboard` |
| Login cookie | Poora cookie export (better-auth session token) |
| Access slug | `acdm` |
| Folder | `tools/academi-go-proxy` |
| Overlay | `deploy/configs/acdm.config.overlay.json` |
| Limit | `checks` (har check, humanize ya report page se mangayi Turnitin report = 1) |

Ek login par kai customer hote hain, isliye har check/file ka malik app folder ki `owners.json` mein likha jata hai. Customer sirf apna result khol sakta hai. Ye file delete mat karna. Billing, account, API aur share link band hain. "Check Results" aur "Humanizer Results" site ke apne page hain, par server doosre customers ki rows hata deta hai (na ho paaye to hamari saadi list khulti hai). Upar customer ka apna username dikhta hai.

Deploy:

```bash
cd /www/wwwroot/gt4rents.com/_repo && git pull
./deploy/build-one.sh acdm && ./deploy/install-systemd-tool.sh acdm
./deploy/build-panel.sh && ./deploy/start-panel-api.sh
./deploy/add-map-host.sh acdm.upays.in
```

Terms (dhyan rahe): academi.cx ka website plan sirf personal use ke liye hai. Commercial use sirf unke API se allowed hai.

---

## HIX Bypass (owner) — server par test

Humanize captcha maangta hai jo HIX ki apni site se bandha hai, isliye proxy par ruk sakta hai. AI Detector local par chala tha.

```bash
cd /www/wwwroot/gt4rents.com/_repo && git pull origin main
./deploy/build-one.sh hixb && ./deploy/install-systemd-tool.sh hixb
./deploy/build-panel.sh && ./deploy/start-panel-api.sh
./deploy/add-map-host.sh hixb.upays.in
```

| Field | Value |
|-------|--------|
| Tool | HIX Bypass |
| Public host | `hixb.upays.in` (keyword **hixb**) |
| Legacy | `hixbypass.gt4rents.com` |
| Port | `6612` |
| Upstream | `https://hixbypass.com` + `https://cdn.hixbypass.com` |
| Login cookie | Poora cookie export, zaroori: `__Secure-next-auth.session-token` |
| Access slug | `hixb` |
| Folder | `tools/hixbypass-go-proxy` |
| Overlay | `deploy/configs/hixb.config.overlay.json` |
| Limit | `words` (humanize + AI detector), site ke accept karne par hi katti hai |

Account, billing, history, pricing aur sign-in pages band hain. Shared account ka email aur history customer ko nahi dikhte. HIX kabhi captcha maange to wo proxy par nahi chalega (captcha unke domain se bandha hai); log mein `the site asks for a captcha` aata hai.

---

## EHunt (owner)

| Field | Value |
|-------|--------|
| Tool | EHunt |
| Public host | `eht.upays.in` (keyword **eht**) |
| Legacy | `eht.gt4rents.com` |
| Port | `6611` |
| Upstream | `https://ehunt.ai` + `https://api.ehunt.ai` |
| Home | `/dashboard-v2` |
| Login cookie | EHunt web session (`sbox-guid`, `_csrf`, `SERVERID`) + any auth cookies after sign-in |
| Access slug | `eht` |
| Folder | `tools/ehunt-go-proxy` |
| Overlay | `deploy/configs/eht.config.overlay.json` |
| Extensions | Two custom-baked Chrome extensions served from the proxy: |
|  | · `/ext-install-rank` + `/extension-rank.zip` — EHunt — Etsy Rank Tool |
|  | · `/ext-install-tags` + `/extension-tags.zip` — Etsy Tags Tool for EHunt |
| Extra CDN | `static-global.zingfront.com`, `zbase-global.zingfront.com`, `ai.ehunt.ai`, `etsyhunt.com`, `api.etsyhunt.com` |

EHunt page has a hard-coded domain allowList (obfuscated via `atob`) that redirects away from unknown hosts. The proxy neutralises the one line that reads `window.location.hostname` (in `tools/ehunt-go-proxy/ehunt_ext.go` → `patchEHuntAllowList`) so the SPA runs from `eht.upays.in` without touching the obfuscated allowList itself.

Both extensions are repackaged on the fly per request origin so dashboard-under-proxy can still `postMessage` to them (`externally_connectable.matches` and `host_permissions` get our origin appended; original Etsy and EHunt entries stay). Background `fetch`s to `api.ehunt.ai` / `ehunt.ai` / `etsyhunt.com` are rewritten to the proxy origin.

Reseller model: same port `6611`, alag website row + mapped account (owner cookie share mat karo). Har user ek device wali EHunt limit todne par unka account flag ho sakta hai — pool rakhte waqt yahi risk hai.

Tanveer: `eht.prideseotools.com` → `6611`, slug `pdeht`. Wildcard pehle se hai, naya aaPanel site nahi. Cookie panel mein isi website par map karo. Session sirf usi host par chalti hai jis website se access link khula ho.

AmzPremium: `eht.amzpremiumsoftware.com` → `6611`, slug `amzeht`. Wildcard pehle se hai. Seed `ensureAmzPremiumSoftwareSites` website bana deta hai. Cookie isi website par map karo, owner cookie share mat karo.

Deploy sketch (after local test):

```bash
cd /www/wwwroot/gt4rents.com/_repo && git pull origin main
./deploy/build-one.sh eht && ./deploy/install-systemd-tool.sh eht
./deploy/build-panel.sh && ./deploy/start-panel-api.sh
./deploy/add-map-host.sh eht.upays.in
```

Panel: Mapped Accounts mein EHunt login cookie + user agent, Product Mapping mein asli aMember product id, Access se naya link.

---

## Checklist — naya reseller tool add karte waqt

1. `tools.json` / owner port confirm  
2. `deploy/nginx-host-port.map.conf` mein friend host → same port, phir server pe `./deploy/add-map-host.sh <host>`  
3. DNS grey + aaPanel (Method A ya B) + SSL  
4. Panel website row: unique `domain`, unique `access_slug`, product ids, reseller `operator_websites`  
5. Seed ya SQL idempotent rakho (dobara run safe)  
6. **Mapped account** isi website pe — owner cookie mat share karo  
7. Is file mein table update  
8. `git pull` conflict (local nginx map) pehle stash/commit, phir build tool  
9. **Semrush Pro (`5341`)** ho to deploy runbook (section **Semrush Pro server deploy**) — panel-api + `push-semrush-pro.sh`

Related how-to (older, ToolWaly-focused): `RESELLERS.md`

## Ahrefs with cache (`:5391`)

| Website | Reseller | Added by | Status |
|---|---|---|---|
| `neref.upays.in` | owner (ToolsMandi) | panel-api seed (`ensureAhrefsCacheTool`) + nginx map | testing |
| `neref.toolwaly.com` | ToolWaly (slug `twneref`) | panel-api seed (`ensureToolWalyAhrefsCache`) + nginx map | cookie + product mapping pending; old `refs.toolwaly.com` stays |
