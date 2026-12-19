# Recloud cleanup — 19 Dec 2026

Live panel: `https://panel.gt4rents.com`  
Repo commit for the first named pass: `1ea6aa4`  
Server script: `deploy/retire-unused-recloud.sh`

Yeh note isliye hai ki baad mein pata rahe ki Recloud section se kya hataya gaya, aur kya jaan-bujhkar rakha gaya.

## Rakha gaya

Recloud section mein sirf AmzToolsConsultant ke classic tools:

- Keepa, Helium10 Diamond, Helium10 Platinum, SellerAmp
- ChatGPT, Freedom Ticket, Niche Scraper, Envato
- Inke `amzc*.upays.in` aur `amzc*.amzpremium.com` hosts

Alag se Semrush Recloud Pool:

- `smrsrcp.upays.in` (`kind=recloud_pool`, service `gt4-smrsrcp`)
- Pool chalane wali automations: Nox Semrush Pool, Azad Home, Azad Semrush Pool, Seoshope Home, Seoshope Semrush Pool, Amz Semrush Pool

AmzToolsConsultant automations bhi rahengi: Home, Shared, Keepa.

## Pehle pass mein hataya gaya

Named automations:

- 5StarSeoTools Home
- Azad Grammarly, Jasper, KWFinder, Leonardo, Quillbot, Rewritify, Semrush 2, Semrush 5, Semrush Audit 1
- Markhor Home, Markhor Semrush 1, Markhor Semrush Pool
- NoxTools Home, NoxTools Semrush 1, NoxTools Site Audit 1
- RankyTools Home, RankyTools Semrush

Unke classic URLs aur services:

- Azad: `azsm2`, `azsm3`, `azsm4`, `azsm5`, `azsmaud1`, `azkwfind`, `azgram`, `azleo`, `azrewritify`, `azjasper`, `azquill`
- Markhor: `markhsm1`, `markhsm2`, `markhenv`, `markhgram`, `markhquill`, `markhgpt`, `markhke`, `markhuber`, `markhanswer`
- 5Star: `fssm1`, `fssm2`
- Nox one-click: `nxsm1`, `nxaud1`
- Ranky Semrush: `ryksm1`

## Doosre pass mein hataya gaya

Recloud list mein jo classic tools bach gaye the, AmzToolsConsultant ke alawa:

- NoxTools Semrush 2–5 aur Test hosts `nnxsm1`–`nnxsm5`
- NoxTools Site Audit 2–3
- RankyTools ChatGPT, Envato, Grammarly, Majestic, Niche Scraper, SimilarWeb, SpamZilla, SpyFu, Storyblocks, Ubersuggest
- SEO Shop Semrush 1–2 (`shsm1`, `shsm2`)
- Toolbaazar Semrush, Toolbaazar Site Audit

In classic URLs ke saath ye automations bhi band kiye, taaki deleted tools ke liye login na chalta rahe:

- NoxTools Semrush 2–5, NoxTools Site Audit 2–3
- Toolbaazar Home, Toolbaazar Semrush, Toolbaazar Site Audit

Seoshope Home aur Seoshope Semrush Pool isliye rakhe, kyunki Semrush Recloud Pool unka use karta hai. Unke purane one-click URLs `shsm1` / `shsm2` Recloud list se hataye gaye.

## Site Audit pool

`gt4-saudrcp` is server par install nahi tha. Service file mili hi nahi. Cleanup ne use delete nahi kiya.

## Server par chalane ka tareeka

```bash
cd /www/wwwroot/gt4rents.com/_repo
git pull origin main
./deploy/build-panel.sh && ./deploy/start-panel-api.sh
bash deploy/retire-unused-recloud.sh
```

Script ke end mein bachi hui automation jobs aur recloud websites print hoti hain. Classic recloud mein sirf `amzc*` rows dikhni chahiye. `smrsrcp` `recloud_pool` mein rehna chahiye.
