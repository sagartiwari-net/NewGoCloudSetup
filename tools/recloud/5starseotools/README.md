# 5StarSeoTools (recloud)

Brand folder for [5starseotools](https://5starseotools.com/) group-buy tools.

## Agreed flow

1. **Local proxy only** — cookie + rewrite until the tool opens clean on `127.0.0.1`
2. **Security** — panel gate / device bind (same as Nox / Ranky) — only after local is green
3. **Server** — GitHub → `build-one` / systemd / nginx Method B / panel website row

Do **not** add panel auth or deploy until local is green for that tool.

## Layout

```
tools/recloud/5starseotools/
  README.md          ← this file
  URLS.md            ← fill as URLs arrive (one tool at a time)
  <tool>/            ← one Go proxy per tool (e.g. fssm1)
```

Slug prefix: **`fs`** (Five Star). Example: Semrush 1 → `fssm1`.

## Tools

| Slug | Tool | Upstream | Local |
|------|------|----------|-------|
| `fssm1` | Semrush 1 | https://sem1.5starseotools.com/ | `http://127.0.0.1:6600/home/` |
| `fssm2` | Semrush 2 | https://sem2.5starseotools.com/ | `http://127.0.0.1:6601/home/` |

```bash
cd tools/recloud/5starseotools/fssm1 && ./start-local.sh
# other terminal:
cd tools/recloud/5starseotools/fssm2 && ./start-local.sh
```
