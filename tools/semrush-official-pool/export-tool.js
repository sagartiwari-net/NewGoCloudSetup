(function () {
  'use strict';
  let _xS = null;

  // Dynamic API Tracking
  window._lastTableApiRequest = null;

  function isRelevantTableApi(urlStr) {
      let lowerUrl = urlStr.toLowerCase();
      
      // Ignore irrelevant background calls
      const blacklistedKeywords = [
          '/notes', '/user', '/sentry', '/notification', '/profile', 
          '/features', '/billing', '/insights', '/announcements', 
          '/feedback', '/favorites', '/dpa/insights', '/limits', '/session',
          '/chart', '/summary', '/overview'
      ];
      for (let keyword of blacklistedKeywords) {
          if (lowerUrl.includes(keyword)) return false;
      }
      
      // JSON-RPC requests (like /dpa/rpc or /rpc) are the core table queries for positions/organic tools
      if (lowerUrl.includes('/rpc') || lowerUrl.includes('/dpa/rpc')) {
          return true;
      }
      
      let path = window.location.pathname.toLowerCase();
      
      // Match based on current Semrush tool context
      if (path.includes('/refdomains')) {
          return lowerUrl.includes('refdomains') || lowerUrl.includes('referring') || lowerUrl.includes('/api/');
      }
      if (path.includes('/backlinks')) {
          return lowerUrl.includes('backlinks') || lowerUrl.includes('backlink') || lowerUrl.includes('/api/');
      }
      if (path.includes('/organic/positions') || path.includes('/organic')) {
          return lowerUrl.includes('organic') || lowerUrl.includes('positions') || lowerUrl.includes('/api/') || lowerUrl.includes('/rpc');
      }
      if (path.includes('/adwords') || path.includes('/paid')) {
          return lowerUrl.includes('adwords') || lowerUrl.includes('/rpc') || lowerUrl.includes('/api/');
      }
      if (path.includes('/keyword')) {
          return lowerUrl.includes('keyword') || lowerUrl.includes('phrase') || lowerUrl.includes('kw') || lowerUrl.includes('/api/');
      }
      if (path.includes('/gap')) {
          return lowerUrl.includes('gap') || lowerUrl.includes('/api/');
      }
      
      return lowerUrl.includes('/api/') || lowerUrl.includes('/analytics/') || lowerUrl.includes('/rpc');
  }
  
  function _scoreTableApiUrl(urlStr) {
    if (!urlStr) return -1;
    const lower = String(urlStr).toLowerCase();
    let score = 0;
    if (lower.includes('action=report')) score += 100;
    if (lower.includes('display_page=')) score += 50;
    if (lower.includes('webapi2')) score += 40;
    if (lower.includes('offset=') || lower.includes('page=')) score += 20;
    if (lower.includes('/api/backlinks/list')) score += 5;
    if (lower.includes('/rpc')) score += 30;
    return score;
  }

  function _scoreTableApiRequest(urlStr, body) {
    let score = _scoreTableApiUrl(urlStr);
    const b = String(body || '').toLowerCase();
    if (!b) return score;
    if ((b.includes('adwords.positions') || b.includes('organic.positions') || b.includes('positions.get')) &&
        !b.includes('positionstotal')) score += 220;
    if (b.includes('positionstotal')) score += 30;
    if (b.includes('user.databases') || b.includes('snapshotdates') || b.includes('currency.rates')) score -= 300;
    if (b.includes('monthlyfulltrend') || b.includes('dailyfulltrend')) score -= 250;
    if (b.includes('"method":"token.get"') || b.includes('"method": "token.get"')) score -= 120;
    return score;
  }

  function _rememberTableApiRequest(urlStr, payload) {
    if (!isRelevantTableApi(urlStr, payload && payload.body)) return;
    const body = payload && (payload.body || (payload.init && payload.init.body));
    const apiKeyMatch = String(body || '').match(/"apiKey"\s*:\s*"([a-f0-9]{20,})"/i);
    if (apiKeyMatch) window._semrushCapturedApiKey = apiKeyMatch[1];
    const nextScore = _scoreTableApiRequest(urlStr, body);
    const prevScore = window._lastTableApiRequest
      ? _scoreTableApiRequest(window._lastTableApiRequest.url, window._lastTableApiRequest.body || (window._lastTableApiRequest.init && window._lastTableApiRequest.init.body))
      : -1;
    if (nextScore < prevScore) return;
    window._lastTableApiRequest = payload;
  }

  function _extractApiKey() {
    if (window._semrushCapturedApiKey) return window._semrushCapturedApiKey;
    if (window._lastTableApiRequest) {
      const sources = [
        window._lastTableApiRequest.body,
        window._lastTableApiRequest.init && window._lastTableApiRequest.init.body
      ];
      for (let i = 0; i < sources.length; i++) {
        const m = String(sources[i] || '').match(/"apiKey"\s*:\s*"([a-f0-9]{20,})"/i);
        if (m) return m[1];
      }
    }
    try {
      const entries = performance.getEntriesByType('resource');
      for (let i = entries.length - 1; i >= 0; i--) {
        const m = String(entries[i].name || '').match(/[?&]key=([a-f0-9]{20,})/i);
        if (m) return m[1];
      }
    } catch (e) {}
    const html = document.documentElement.innerHTML;
    const inline = html.match(/"apiKey"\s*:\s*"([a-f0-9]{20,})"/i) || html.match(/apiKey['"]\s*:\s*['"]([a-f0-9]{20,})/i);
    return inline ? inline[1] : null;
  }

  function _extractRpcPositionsCall(bodyStr) {
    if (!bodyStr) return null;
    try {
      let parsed = JSON.parse(String(bodyStr));
      const list = Array.isArray(parsed) ? parsed : [parsed];
      const item = list.find((entry) => _isPositionsRpcMethod(entry && entry.method));
      if (!item || !item.params) return null;
      const method = String(item.method || '');
      let reportType = 'adwords.positions';
      if (method.toLowerCase().includes('organic')) reportType = 'organic.positions';
      return {
        template: JSON.parse(JSON.stringify(item)),
        params: item.params,
        reportType: reportType
      };
    } catch (e) {
      return null;
    }
  }

  async function _buildRpcPageBody(capturedBody, pageNum, pageSize) {
    const ctx = _extractRpcPositionsCall(capturedBody);
    if (!ctx) return _prepareRpcPageBody(String(capturedBody), pageNum, pageSize);

    const p = ctx.params;
    const apiKey = p.apiKey || _extractApiKey();
    if (!apiKey) throw new Error('Could not find Semrush API key for export');

    const tokenReq = {
      id: 9000 + pageNum,
      jsonrpc: '2.0',
      method: 'token.Get',
      params: {
        reportType: ctx.reportType,
        database: p.database,
        date: p.date,
        dateType: p.dateType || 'daily',
        searchItem: p.searchItem,
        page: pageNum,
        pageSize: pageSize,
        userId: p.userId,
        apiKey: apiKey
      }
    };

    const tokenResp = await fetch(_absoluteProxyUrl('/dpa/rpc'), {
      method: 'POST',
      credentials: 'include',
      headers: { 'Content-Type': 'application/json', Accept: 'application/json, text/plain, */*' },
      body: JSON.stringify(tokenReq)
    });
    if (!tokenResp.ok) throw new Error(`Token refresh failed (HTTP ${tokenResp.status})`);
    const tokenJson = await tokenResp.json();
    const token = tokenJson.result && tokenJson.result.token;
    if (!token) throw new Error((tokenJson.error && tokenJson.error.message) || 'Could not refresh export token');

    const posReq = JSON.parse(JSON.stringify(ctx.template));
    posReq.id = 7000 + pageNum;
    posReq.params.token = token;
    const walk = (obj) => {
      if (!obj || typeof obj !== 'object') return;
      if (Array.isArray(obj)) return obj.forEach(walk);
      if ('page' in obj) obj.page = pageNum;
      if ('pageIndex' in obj) obj.pageIndex = pageNum - 1;
      if ('pageSize' in obj) obj.pageSize = pageSize;
      Object.keys(obj).forEach((key) => walk(obj[key]));
    };
    walk(posReq);
    return JSON.stringify(posReq);
  }

  function _sanitizeFetchInit(init, method) {
    const clean = {};
    const upperMethod = String(method || init.method || 'GET').toUpperCase();
    clean.method = upperMethod;
    clean.mode = 'cors';
    clean.credentials = 'include';
    clean.cache = 'no-store';
    clean.redirect = 'follow';

    const blockedHeaderKeys = new Set([
      'host', 'connection', 'content-length', 'accept-encoding', 'origin', 'referer', 'cookie', 'sec-fetch-mode',
      'sec-fetch-site', 'sec-fetch-dest', 'sec-ch-ua', 'sec-ch-ua-mobile', 'sec-ch-ua-platform'
    ]);
    const headers = {};
    if (init && init.headers) {
      if (typeof Headers !== 'undefined' && init.headers instanceof Headers) {
        init.headers.forEach((value, key) => {
          if (!blockedHeaderKeys.has(String(key).toLowerCase())) headers[key] = value;
        });
      } else if (typeof init.headers === 'object') {
        Object.keys(init.headers).forEach((key) => {
          if (!blockedHeaderKeys.has(String(key).toLowerCase())) headers[key] = init.headers[key];
        });
      }
    }
    if (!headers.Accept) headers.Accept = 'application/json, text/plain, */*';
    if (upperMethod !== 'GET' && upperMethod !== 'HEAD' && init && init.body && !headers['Content-Type'] && !headers['content-type']) {
      headers['Content-Type'] = 'application/json';
    }
    clean.headers = headers;

    if (upperMethod !== 'GET' && upperMethod !== 'HEAD' && init && init.body) {
      clean.body = init.body;
    }
    return clean;
  }

  function _absoluteProxyUrl(url) {
    const proxied = proxyUrl(String(url || ''));
    if (!proxied) return proxied;
    if (/^https?:\/\//i.test(proxied)) return proxied;
    return new URL(proxied, window.location.origin).href;
  }

  function _isOfficialReportExportRequest(urlStr, bodyText) {
    if (!urlStr || urlStr.indexOf('/my_reports/') === -1) return false;
    const lowerUrl = urlStr.toLowerCase();
    const body = String(bodyText || '').toLowerCase();
    if (lowerUrl.includes('/graphql')) {
      return body.includes('createreport') || body.includes('generatereport') || body.includes('schedulereport') ||
        body.includes('liteorder') || body.includes('reportorder') || body.includes('downloadpdf');
    }
    if (lowerUrl.includes('/lite-order/') && body) return true;
    return false;
  }

  const originalFetch = window.fetch;
  window.fetch = function(input, init) {
      if (input) {
          let urlStr = '';
          if (typeof input === 'string') {
              urlStr = input;
          } else if (input instanceof Request) {
              urlStr = input.url;
          } else if (input instanceof URL) {
              urlStr = input.toString();
          }
          
          let capturedBody = init ? init.body : null;
          const method = (init && init.method) || (input instanceof Request ? input.method : 'GET');
          
          if (method.toUpperCase() === 'POST' && _isOfficialReportExportRequest(urlStr, capturedBody)) {
            if (window._semrushAllowOfficialPdf) {
              return originalFetch.apply(this, arguments);
            }
            if (!window._semrushPdfExportRunning && Date.now() - (window._semrushPdfExportStartedAt || 0) > 20000) {
              window._semrushLastExportIntent = 'pdf';
              setTimeout(() => _exportPdf(), 0);
            }
            return Promise.resolve(new Response(JSON.stringify({
              data: { createReport: { id: 'blocked-by-proxy', status: 'ready', url: null } }
            }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
          }
          
          // Asynchronously read body if the request was made using a Request object
          if (!capturedBody && input instanceof Request) {
              try {
                  input.clone().text().then(text => {
                      if (isRelevantTableApi(urlStr, text)) {
                          if (window._lastTableApiRequest && window._lastTableApiRequest.url === urlStr) {
                              window._lastTableApiRequest.body = text;
                          }
                      } else {
                          // If it turned out to be an irrelevant chart/summary request, invalidate it
                          if (window._lastTableApiRequest && window._lastTableApiRequest.url === urlStr) {
                              window._lastTableApiRequest = null;
                          }
                      }
                  }).catch(() => {});
              } catch(e){}
          }
          
          if (isRelevantTableApi(urlStr, capturedBody)) {
              _rememberTableApiRequest(urlStr, {
                  url: urlStr,
                  init: init || {},
                  body: capturedBody
              });
          }
      }
      const pending = originalFetch.apply(this, arguments);
      try {
        const lowerUrl = String(urlStr || '').toLowerCase();
        if (urlStr && lowerUrl.indexOf('/my_reports/') === -1 && /overview|summary|backlink|organic|keyword|competitor|anchor|refdomain|adwords|mention/i.test(lowerUrl)) {
          pending.then((resp) => {
            const ct = (resp.headers && resp.headers.get('content-type')) || '';
            if (!ct.includes('json') && !ct.includes('javascript')) return;
            resp.clone().json().then((data) => {
              window._semrushPdfApiCache = window._semrushPdfApiCache || [];
              window._semrushPdfApiCache.push({ url: urlStr, data: data });
              if (window._semrushPdfApiCache.length > 40) window._semrushPdfApiCache.shift();
            }).catch(() => {});
          }).catch(() => {});
        }
      } catch (e) {}
      return pending;
  };

  const originalXHROpen = window.XMLHttpRequest.prototype.open;
  window.XMLHttpRequest.prototype.open = function(method, url, async, user, password) {
      this._semrushRpcUrl = url ? String(url) : '';
      this._semrushRpcMethod = method;
      this._semrushRpcHeaders = {};
      if (url) {
          let urlStr = String(url);
          if (isRelevantTableApi(urlStr, null)) {
              _rememberTableApiRequest(urlStr, {
                  url: urlStr,
                  method: method,
                  headers: {},
                  body: null
              });
          }
      }
      return originalXHROpen.apply(this, arguments);
  };

  const originalXHRSetHeader = window.XMLHttpRequest.prototype.setRequestHeader;
  window.XMLHttpRequest.prototype.setRequestHeader = function(header, value) {
      if (!this._semrushRpcHeaders) this._semrushRpcHeaders = {};
      this._semrushRpcHeaders[header] = value;
      if (window._lastTableApiRequest && window._lastTableApiRequest.headers) {
          window._lastTableApiRequest.headers[header] = value;
      }
      return originalXHRSetHeader.apply(this, arguments);
  };

  const originalXHRSend = window.XMLHttpRequest.prototype.send;
  window.XMLHttpRequest.prototype.send = function(body) {
      if (body && this._semrushRpcUrl && isRelevantTableApi(this._semrushRpcUrl, body)) {
          _rememberTableApiRequest(this._semrushRpcUrl, {
              url: this._semrushRpcUrl,
              method: this._semrushRpcMethod || 'POST',
              headers: Object.assign({}, this._semrushRpcHeaders || {}),
              body: body,
              init: {
                  method: this._semrushRpcMethod || 'POST',
                  body: body,
                  headers: Object.assign({}, this._semrushRpcHeaders || {})
              }
          });
      }
      return originalXHRSend.apply(this, arguments);
  };

  /* ================= EXPORT UTILITIES ================= */
  const _libCache = {};
  function _loadScript(src) {
    if (_libCache[src]) return _libCache[src];
    _libCache[src] = new Promise((resolve, reject) => {
      const s = document.createElement('script');
      s.src = src;
      s.async = true;
      s.onload = () => resolve();
      s.onerror = () => reject(new Error('Failed to load ' + src));
      document.head.appendChild(s);
    });
    return _libCache[src];
  }

  function _downloadBlob(blob, filename) {
    const objectUrl = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = objectUrl;
    a.download = filename;
    a.style.display = 'none';
    document.body.appendChild(a);
    a.click();
    setTimeout(function () {
      if (a.parentNode) a.parentNode.removeChild(a);
      URL.revokeObjectURL(objectUrl);
    }, 4000);
  }

  function _slugName() {
    const path = window.location.pathname.replace(/[^\w.-]+/g, '-').replace(/^-+|-+$/g, '');
    const q = new URLSearchParams(window.location.search).get('q') || '';
    const base = (q || path || 'semrush').replace(/[^\w.-]+/g, '-');
    return base.slice(0, 80) || 'semrush-export';
  }

  function _isPdfBtn(el) {
    if (!el) return false;
    const text = (el.textContent || '').toLowerCase();
    const label = (el.getAttribute('aria-label') || '').toLowerCase();
    return text.includes('pdf') || label.includes('pdf');
  }

  function _hideOfficialModals() {
    const needles = [
      'guru plan', 'export is limited', 'upgrade to guru', 'switch to the guru',
      'export settings', 'send to my email', 'share via email',
      'create online dashboard', 'embed via iframe', 'no semrush mentions',
      'notify you by email', 'view report balance', 'schedule report',
      'generate the report', 'few more minutes to generate'
    ];
    let blockedExportSettings = false;
    document.querySelectorAll('[role="dialog"], [aria-modal="true"], [class*="modal" i], [class*="popup" i], [class*="drawer" i], [data-testid*="modal" i], [class*="overlay" i]').forEach((el) => {
      if (el.closest('#semrush-export-container, #semrush-pdf-progress')) return;
      const t = (el.textContent || '').toLowerCase();
      if (needles.some((n) => t.includes(n))) {
        el.style.setProperty('display', 'none', 'important');
        el.style.setProperty('visibility', 'hidden', 'important');
        el.style.setProperty('pointer-events', 'none', 'important');
        el.setAttribute('data-semrush-export-hidden', '1');
        if (t.includes('export settings') || t.includes('download pdf')) blockedExportSettings = true;
      }
    });
    document.querySelectorAll('body > div').forEach((el) => {
      if (el.id === 'semrush-export-container' || el.id === 'semrush-pdf-progress') return;
      const t = (el.textContent || '').toLowerCase();
      if (t.includes('export settings') && t.includes('download pdf')) {
        el.style.setProperty('display', 'none', 'important');
        el.style.setProperty('visibility', 'hidden', 'important');
        el.style.setProperty('pointer-events', 'none', 'important');
        blockedExportSettings = true;
      }
    });
    if (blockedExportSettings && window._semrushLastExportIntent === 'table' && !window._semrushPdfExportRunning) {
      const picker = document.getElementById('semrush-export-container');
      const pickerOpen = picker && picker.style.display === 'block';
      if (!pickerOpen && !window._semrushExportFallbackRan) {
        window._semrushExportFallbackRan = true;
        setTimeout(() => {
          window._semrushExportFallbackRan = false;
          _uiFormatPicker();
        }, 100);
      }
    }
  }

  function _hideUpgradeModal() {
    _hideOfficialModals();
  }

  (function _startUpgradeBlocker() {
    _hideOfficialModals();
    const obs = new MutationObserver(_hideOfficialModals);
    obs.observe(document.documentElement, { childList: true, subtree: true });
    setInterval(_hideOfficialModals, 400);
  })();

  function _findExportButton(target) {
    if (!target || !target.closest) return null;
    const selectors = [
      '[data-testid="export-button"]',
      '[data-test-id="export-button"]',
      '[data-ui-name="ExportButton"]',
      '[data-test-export-btn]',
      'button[aria-label*="export" i]',
      'a[aria-label*="export" i]',
      '.sm-export-button-trigger',
      '[data-at*="export" i]',
      '[class*="export-button" i]'
    ];
    for (let i = 0; i < selectors.length; i++) {
      const el = target.closest(selectors[i]);
      if (el) return el;
    }
    let el = target;
    for (let depth = 0; depth < 12 && el; depth++) {
      if (!el.matches) { el = el.parentElement; continue; }
      if (el.matches('button, [role="button"], [role="menuitem"], a, li, [class*="card" i], [class*="tile" i], div[tabindex], [data-testid*="export" i]')) {
        const text = (el.innerText || el.textContent || '').replace(/\s+/g, ' ').trim().toLowerCase();
        const label = (el.getAttribute('aria-label') || '').toLowerCase();
        const testId = (el.getAttribute('data-testid') || '').toLowerCase();
        if (
          text === 'export' || text === 'export to pdf' || text === 'excel' || text === 'csv' ||
          (text.length <= 48 && (text.endsWith('export to pdf') || /^export\b/.test(text))) ||
          text.includes('download pdf') || label.includes('export') || label.includes('pdf') ||
          testId.includes('export')
        ) {
          return el;
        }
      }
      el = el.parentElement;
    }
    return null;
  }

  function _scrapeMetricBlocks() {
    const rows = [];
    const seen = new Set();
    const add = (label, value) => {
      const k = label + '|' + value;
      if (!label || !value || seen.has(k)) return;
      seen.add(k);
      rows.push([label.replace(/\s+/g, ' ').trim(), value.replace(/\s+/g, ' ').trim()]);
    };

    document.querySelectorAll('[data-testid*="metric"], [data-at*="metric"], [class*="summary-card"], [class*="SummaryCard"], [class*="kpi"], [class*="Kpi"]').forEach(card => {
      const txt = (card.innerText || '').trim();
      if (!txt || txt.length > 400) return;
      const lines = txt.split('\n').map(l => l.trim()).filter(Boolean);
      if (lines.length >= 2) add(lines[0], lines.slice(1).join(' '));
    });

    document.querySelectorAll('dl').forEach(dl => {
      dl.querySelectorAll('dt').forEach(dt => {
        const dd = dt.nextElementSibling;
        if (dd) add(dt.textContent, dd.textContent);
      });
    });

    return rows;
  }

  function _collectExportTableData() {
    if (_isSiteAuditIssuesList()) {
      const { headers, rows } = _expSiteAuditIssues();
      return { headers, rows };
    }
    const t = _tbl();
    if (!t) return null;
    const { topH, headers, indices } = _getValidColumns(t);
    const finalHeaders = indices.map(i => headers[i]);
    const rows = _rows(t, topH, indices);
    if (!rows.length) return null;
    return { headers: finalHeaders, rows };
  }

  async function _exportAsCsv(headers, rows, filename) {
    const content = _csv(_plainExportRow(headers), rows.map(_plainExportRow));
    const bom = '\uFEFF';
    _downloadBlob(new Blob([bom + content], { type: 'text/csv;charset=utf-8;' }), filename);
  }

  async function _exportAsXlsx(headers, rows, filename) {
    const cleanHeaders = _plainExportRow(headers);
    const cleanRows = rows.map(_plainExportRow);
    try {
      await _loadScript('https://cdn.sheetjs.com/xlsx-0.20.3/package/dist/xlsx.full.min.js');
      const ws = XLSX.utils.aoa_to_sheet([cleanHeaders, ...cleanRows]);
      const wb = XLSX.utils.book_new();
      XLSX.utils.book_append_sheet(wb, ws, 'Export');
      XLSX.writeFile(wb, filename);
      return;
    } catch (e) {
      console.warn('[Export] XLSX lib failed, using Excel XML fallback', e);
    }
    const esc = v => String(v == null ? '' : v).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
    let xml = '<?xml version="1.0"?><?mso-application progid="Excel.Sheet"?><Workbook xmlns="urn:schemas-microsoft-com:office:spreadsheet" xmlns:ss="urn:schemas-microsoft-com:office:spreadsheet"><Worksheet ss:Name="Export"><Table>';
    const all = [cleanHeaders, ...cleanRows];
    all.forEach(r => {
      xml += '<Row>';
      r.forEach(c => { xml += '<Cell><Data ss:Type="String">' + esc(c) + '</Data></Cell>'; });
      xml += '</Row>';
    });
    xml += '</Table></Worksheet></Workbook>';
    _downloadBlob(new Blob([xml], { type: 'application/vnd.ms-excel' }), filename.replace(/\.xlsx$/i, '.xls'));
  }

  async function _exportData(format) {
    const ext = format === 'xlsx' ? 'xlsx' : 'csv';
    const name = _slugName() + '-export.' + ext;
    const table = _collectExportTableData();
    if (table) {
      if (format === 'xlsx') await _exportAsXlsx(table.headers, table.rows, name);
      else await _exportAsCsv(table.headers, table.rows, name);
      return true;
    }
    return false;
  }

  function _waitFor(predicate, timeoutMs, intervalMs) {
    timeoutMs = timeoutMs || 30000;
    intervalMs = intervalMs || 250;
    return new Promise((resolve, reject) => {
      const start = Date.now();
      const tick = () => {
        try {
          if (predicate()) return resolve(true);
        } catch (e) {}
        if (Date.now() - start >= timeoutMs) return reject(new Error('Timed out waiting for PDF export'));
        setTimeout(tick, intervalMs);
      };
      tick();
    });
  }

  function _showPdfProgress(msg) {
    let el = document.getElementById('semrush-pdf-progress');
    if (!el) {
      el = document.createElement('div');
      el.id = 'semrush-pdf-progress';
      el.style.cssText = 'position:fixed;inset:0;z-index:10000000;background:rgba(0,0,0,.45);display:flex;align-items:center;justify-content:center;font-family:-apple-system,BlinkMacSystemFont,Segoe UI,Roboto,sans-serif;';
      el.innerHTML = '<div style="background:#fff;padding:28px 36px;border-radius:12px;max-width:420px;text-align:center;box-shadow:0 8px 32px rgba(0,0,0,.2)"><div style="width:42px;height:42px;border:4px solid #e5e5e5;border-top-color:#4c00c7;border-radius:50%;margin:0 auto 16px;animation:semrushSpin 1s linear infinite"></div><div id="semrush-pdf-progress-text" style="font-size:15px;font-weight:600;color:#111"></div><div id="semrush-pdf-progress-sub" style="font-size:12px;color:#666;margin-top:8px">Generating detailed Semrush PDF</div></div><style>@keyframes semrushSpin{to{transform:rotate(360deg)}}</style>';
      document.body.appendChild(el);
    }
    const t = document.getElementById('semrush-pdf-progress-text');
    if (t) t.textContent = msg || 'Generating PDF...';
    el.style.display = 'flex';
  }

  function _hidePdfProgress() {
    const el = document.getElementById('semrush-pdf-progress');
    if (el) el.style.display = 'none';
  }

  function _reportMeta() {
    const sp = new URLSearchParams(window.location.search);
    const domain = _normalizeDomain(sp.get('q') || sp.get('domain') || document.title.split(':').pop() || document.title);
    const db = (sp.get('db') || 'us').toUpperCase();
    const device = (sp.get('device') || 'desktop').toLowerCase().indexOf('mob') !== -1 ? 'Mobile' : 'Desktop';
    const now = new Date();
    const dateStr = now.toLocaleDateString('en-US', { year: 'numeric', month: 'long', day: 'numeric' });
    const pathForScope = window.location.pathname.toLowerCase();
    const scope = (pathForScope.indexOf('keyword') !== -1) ? 'keyword' : (sp.get('searchType') || 'domain');
    const path = window.location.pathname.toLowerCase();
    const pageTitle = _getPageReportName(path, document.title);
    return { domain, db, device, dateStr, scope, path, pageTitle, url: window.location.href };
  }

  function _getPageReportName(path, docTitle) {
    const map = [
      ['/analytics/overview', 'Domain Overview'],
      ['/analytics/backlinks', 'Backlinks'],
      ['/analytics/refdomains', 'Referring Domains'],
      ['/analytics/organic', 'Organic Research'],
      ['/analytics/keyword', 'Keyword Overview'],
      ['/analytics/traffic', 'Traffic Analytics'],
      ['/siteaudit', 'Site Audit'],
      ['/position-tracking', 'Position Tracking'],
      ['/keywordmagic', 'Keyword Magic Tool'],
      ['/keywordoverview', 'Keyword Overview']
    ];
    for (const [needle, name] of map) {
      if (path.includes(needle)) return name;
    }
    const h1 = document.querySelector('main h1, main h2, [data-testid*="title"]');
    if (h1 && (h1.textContent || '').trim()) {
      return (h1.textContent || '').trim().split(':')[0].trim().slice(0, 80);
    }
    if (docTitle && docTitle.includes(':')) {
      return docTitle.split(':')[0].trim().slice(0, 80);
    }
    const part = path.split('/').filter(Boolean).pop();
    return part ? part.replace(/[-_]/g, ' ').replace(/\b\w/g, (c) => c.toUpperCase()) : 'Report';
  }

  function _pdfSlug(meta) {
    return (meta.domain + '-' + meta.pageTitle).replace(/[^\w.-]+/g, '-').replace(/-+/g, '-').slice(0, 100);
  }

  function _findTableTitle(table) {
    let el = table;
    for (let i = 0; i < 10 && el; i++) {
      const h = el.querySelector(':scope > h1, :scope > h2, :scope > h3, :scope > h4, [class*="title" i], [class*="Title"]');
      if (h && (h.textContent || '').trim()) return (h.textContent || '').trim().slice(0, 120);
      el = el.parentElement;
    }
    return 'Data';
  }

  function _plainExportCell(v) {
    let s = String(v == null ? '' : v).trim();
    const hyper = s.match(/^=HYPERLINK\(["']([^"']+)["'],\s*["']([^"']*)["']\)$/i);
    if (hyper) return (hyper[2] || hyper[1] || '').trim();
    return s;
  }

  function _plainExportRow(row) {
    return row.map(_plainExportCell);
  }

  function _cleanCellValue(v) {
    let s = String(v == null ? '' : v).trim();
    const hyper = s.match(/^=HYPERLINK\(["']([^"']+)["'],\s*["']([^"']*)["']\)$/i);
    if (hyper) {
      const url = hyper[1];
      const label = hyper[2];
      return label ? label + '\n' + url : url;
    }
    return s.replace(/\s+/g, ' ').slice(0, 500);
  }

  function _isPdfMetricValue(line) {
    const s = String(line || '').trim();
    return /^[~≈$]?[\d.,]+(?:\s*[KMBkmb%])?$/.test(s) || /^n\/a$/i.test(s) || /^\$[\d.,]+[KMBkmb]?$/.test(s);
  }

  function _scrapeLabeledKpis() {
    const out = [];
    const seen = new Set();
    const labels = [
      'AI Visibility', 'Mentions', 'Cited Pages',
      'Authority Score', 'Organic Traffic', 'Paid Traffic',
      'Ref.Domains', 'Ref. Domains', 'Referring Domains',
      'Total Backlinks', 'Backlinks', 'Referring IPs',
      'Traffic Share', 'Organic Keywords', 'Paid Keywords',
      'Keywords', 'Traffic Cost', 'Semrush Rank',
      'Volume', 'Global Volume', 'Keyword Difficulty', 'CPC', 'Competitive Density'
    ];
    const bodyText = (document.querySelector('main') || document.body || {}).innerText || '';
    const lines = bodyText.split(/\n+/).map((l) => l.trim()).filter(Boolean);
    labels.forEach((label) => {
      const key = label.toLowerCase();
      if (seen.has(key)) return;
      for (let i = 0; i < lines.length; i++) {
        if (lines[i].toLowerCase() !== key) continue;
        for (let j = 1; j <= 5 && (i + j) < lines.length; j++) {
          if (_isPdfMetricValue(lines[i + j])) {
            seen.add(key);
            out.push([label, lines[i + j]]);
            return;
          }
        }
      }
    });
    return out;
  }

  function _scrapePageMetrics() {
    const out = [];
    const seen = new Set();
    const add = (label, value) => {
      label = _cleanCellValue(label);
      value = _cleanCellValue(value);
      if (!label || !value || label.length > 80 || value.length > 80) return;
      const k = label.toLowerCase();
      if (seen.has(k)) return;
      seen.add(k);
      out.push([label, value]);
    };

    _scrapeLabeledKpis().forEach(([l, v]) => add(l, v));

    const numLike = (s) => /^[~≈$]?[\d,.]+[KMBkmb%]?$/.test(String(s).replace(/\s/g, ''));

    document.querySelectorAll('main [role="tab"], main [role="tablist"] > *, main [class*="summary" i], main [class*="kpi" i], main [class*="metric" i], main [class*="tab" i] button, main [class*="Tab" i]').forEach((el) => {
      if (el.closest('#semrush-export-container, #semrush-pdf-progress, [role="dialog"], table, [role="grid"]')) return;
      const lines = (el.innerText || '').split('\n').map((l) => l.trim()).filter(Boolean);
      if (lines.length < 2 || lines.length > 8) return;
      if (el.getBoundingClientRect().height > 260) return;
      if (numLike(lines[1]) || numLike(lines[lines.length - 1])) {
        add(lines[0], lines.slice(1).join(' — '));
      }
    });

    document.querySelectorAll('main button, main article, main section > div, main [class*="card" i]').forEach((el) => {
      if (el.closest('#semrush-export-container, #semrush-pdf-progress, [role="dialog"], table, [role="grid"]')) return;
      const lines = (el.innerText || '').split('\n').map((l) => l.trim()).filter(Boolean);
      if (lines.length === 2 && lines[0].length < 50 && lines[1].length < 40) {
        add(lines[0], lines[1]);
      }
    });

    _scrapeMetricBlocks().forEach(([l, v]) => add(l, v));
    return out;
  }

  function _scrapeMainTable(maxRows) {
    const t = _tbl();
    if (!t) return null;
    if (t.closest('#semrush-export-container, #semrush-pdf-progress')) return null;
    const { topH, headers, indices } = _getValidColumns(t);
    if (!indices.length) return null;
    const finalHeaders = indices.map((i) => _cleanCellValue(headers[i]));
    const rows = _rows(t, topH, indices).slice(0, maxRows || 300).map((row) => row.map(_cleanCellValue));
    if (!rows.length) return null;
    let title = '';
    const h = document.querySelector('main h1, main h2, [class*="header" i] h2, [data-testid*="title"]');
    if (h) title = (h.textContent || '').trim();
    if (!title) title = _findTableTitle(t);
    return { title: title.slice(0, 120) || 'Data', headers: finalHeaders, rows };
  }

  function _looseTableFromElement(t, maxRows) {
    const rawRows = [];
    const pushRow = (cells) => {
      const clean = cells.map((c) => _cleanCellValue(c)).filter((c, idx, arr) => c || arr.length > 1);
      if (clean.some(Boolean)) rawRows.push(clean);
    };
    t.querySelectorAll('tr').forEach((tr) => {
      pushRow([...tr.querySelectorAll('th, td')].map((c) => c.innerText || c.textContent || ''));
    });
    if (!rawRows.length) {
      t.querySelectorAll('[role="row"]').forEach((r) => {
        pushRow([...r.querySelectorAll('[role="columnheader"], [role="cell"], [role="gridcell"]')].map((c) => c.innerText || c.textContent || ''));
      });
    }
    if (rawRows.length < 2) return null;
    const headers = rawRows[0];
    const rows = rawRows.slice(1, (maxRows || 120) + 1);
    if (!headers.length || !rows.length) return null;
    return { title: _findTableTitle(t), headers, rows };
  }

  function _collectPdfApiTables() {
    const tables = [];
    const cache = window._semrushPdfApiCache || [];
    const junkUrl = /sensor|note|notif|sidebar|menu|config|feature|intercom|amplitude|track|crossroad|onboarding|billing|user_info|profile|my_reports/i;
    const junkKeys = new Set(['user_id', 'tool_to_setup', 'read_only', 'hidden', 'important', 'storeId', 'sameSite', 'apiKey', 'token']);
    cache.forEach((entry) => {
      try {
        if (junkUrl.test(entry.url || '')) return;
        const d = entry.data;
        const arr = Array.isArray(d) ? d : (d && (d.data || d.rows || d.items || d.results));
        if (!Array.isArray(arr) || arr.length < 2 || typeof arr[0] !== 'object') return;
        const rawKeys = Object.keys(arr[0]).filter((k) => {
          if (junkKeys.has(k)) return false;
          const v = arr[0][k];
          return v === null || ['string', 'number', 'boolean'].includes(typeof v);
        });
        if (rawKeys.length < 2 || rawKeys.length > 10) return;
        const keys = rawKeys.filter((k) => arr.some((item) => item[k] !== null && item[k] !== undefined && String(item[k]).trim() !== ''));
        if (keys.length < 2) return;
        const rows = arr.slice(0, 80).map((item) => keys.map((k) => _cleanCellValue(item[k] == null ? '' : item[k])));
        const name = String(entry.url || '').split('?')[0].split('/').filter(Boolean).slice(-2).join(' / ') || 'API Data';
        tables.push({ title: name, headers: keys, rows });
      } catch (e) {}
    });
    return tables;
  }

  function _collectPdfTables() {
    const tables = [];
    const seen = new Set();
    const remember = (tbl) => {
      if (!tbl || !tbl.headers || !tbl.rows || !tbl.rows.length) return;
      const key = tbl.headers.join('|') + '|' + tbl.rows.length + '|' + (tbl.rows[0] || []).join('|');
      if (seen.has(key)) return;
      seen.add(key);
      tables.push(tbl);
    };
    remember(_scrapeMainTable(500));
    document.querySelectorAll('table, [role="table"], [role="grid"]').forEach((t) => {
      if (t.closest('#semrush-export-container, #semrush-pdf-progress, [role="dialog"]')) return;
      const { topH, headers, indices } = _getValidColumns(t);
      if (indices.length) {
        const finalHeaders = indices.map((i) => _cleanCellValue(headers[i]));
        const rows = _rows(t, topH, indices).slice(0, 120).map((row) => row.map(_cleanCellValue));
        if (rows.length) {
          remember({ title: _findTableTitle(t), headers: finalHeaders, rows });
          return;
        }
      }
      remember(_looseTableFromElement(t, 120));
    });
    _collectPdfApiTables().forEach(remember);
    return tables;
  }

  function _pdfFooter(pdf, meta, pageIndex, pageCount) {
    const ph = pdf.internal.pageSize.getHeight();
    pdf.setFontSize(8);
    pdf.setTextColor(120, 120, 120);
    pdf.text('Generated on ' + meta.dateStr + '  |  ' + meta.pageTitle + ' Report  |  Page ' + pageIndex + ' of ' + pageCount, 14, ph - 8);
  }

  function _buildLocalPdfDocument(pdf, meta, metrics, tables) {
    const pw = pdf.internal.pageSize.getWidth();

    pdf.setFillColor(76, 0, 199);
    pdf.rect(0, 0, pw, 58, 'F');
    pdf.setTextColor(255, 255, 255);
    pdf.setFont('helvetica', 'normal');
    pdf.setFontSize(10);
    pdf.text(meta.pageTitle + ' (' + meta.device + ')', 14, 16);
    pdf.setFont('helvetica', 'bold');
    pdf.setFontSize(22);
    const domainLines = pdf.splitTextToSize(meta.domain, pw - 28);
    pdf.text(domainLines, 14, 30);
    pdf.setFont('helvetica', 'normal');
    pdf.setFontSize(10);
    pdf.text(meta.db + ' | ' + meta.scope + ' | ' + meta.dateStr, 14, 30 + domainLines.length * 7 + 4);

    let startY = 68 + domainLines.length * 4;

    if (metrics.length) {
      pdf.setTextColor(20, 20, 20);
      pdf.setFont('helvetica', 'bold');
      pdf.setFontSize(14);
      pdf.text('Summary', 14, startY);
      pdf.autoTable({
        startY: startY + 6,
        head: [['Metric', 'Value']],
        body: metrics.slice(0, 40),
        theme: 'grid',
        headStyles: { fillColor: [76, 0, 199], textColor: 255, fontStyle: 'bold' },
        styles: { fontSize: 9, cellPadding: 3, overflow: 'linebreak' },
        columnStyles: { 0: { cellWidth: 70 }, 1: { cellWidth: 'auto' } },
        margin: { left: 14, right: 14 }
      });
      startY = pdf.lastAutoTable.finalY + 10;
    }

    tables.forEach((tbl, idx) => {
      if (startY > 250) {
        pdf.addPage();
        startY = 20;
      }
      pdf.setFont('helvetica', 'bold');
      pdf.setFontSize(11);
      pdf.setTextColor(20, 20, 20);
      const titleLines = pdf.splitTextToSize(tbl.title, pw - 28);
      pdf.text(titleLines, 14, startY);
      pdf.setFont('helvetica', 'normal');
      pdf.setFontSize(9);
      pdf.setTextColor(100, 100, 100);
      pdf.text(meta.db + ' | ' + meta.domain + ' | ' + tbl.rows.length + ' rows', 14, startY + titleLines.length * 5 + 2);

      pdf.autoTable({
        startY: startY + titleLines.length * 5 + 8,
        head: [tbl.headers],
        body: tbl.rows,
        theme: 'striped',
        headStyles: { fillColor: [76, 0, 199], textColor: 255, fontStyle: 'bold', fontSize: 7 },
        styles: { fontSize: 7, cellPadding: 2, overflow: 'linebreak', cellWidth: 'wrap' },
        margin: { left: 8, right: 8 },
        showHead: 'everyPage'
      });
      startY = pdf.lastAutoTable.finalY + 12;
    });

    const pageCount = pdf.internal.getNumberOfPages();
    for (let i = 1; i <= pageCount; i++) {
      pdf.setPage(i);
      _pdfFooter(pdf, meta, i, pageCount);
    }
  }

  async function _loadPageWidgetsForPdf() {
    const scroller = document.scrollingElement || document.documentElement;
    const maxY = Math.max(scroller.scrollHeight, document.body ? document.body.scrollHeight : 0);
    for (let y = 0; y < maxY; y += 700) {
      window.scrollTo(0, y);
      await new Promise((r) => setTimeout(r, 280));
    }
    window.scrollTo(0, 0);
    await new Promise((r) => setTimeout(r, 250));
  }

  async function _exportLocalPdf() {
    if (window._semrushPdfExportRunning) return;
    window._semrushPdfExportRunning = true;
    window._semrushPdfExportStartedAt = Date.now();
    try {
      _showPdfProgress('Collecting page data...');
      await _loadPageWidgetsForPdf();
      const meta = _reportMeta();
      const metrics = _scrapePageMetrics();
      const tables = _collectPdfTables();

      if (!metrics.length && !tables.length) {
        const skip = /^(skip to content|home|seo|user manual|send feedback|share|pdf|looker studio|export to pdf|export|collecting page data\.\.\.|generating detailed semrush pdf|rankings distribution|tags|pages|cannibalization|competitors discovery|devices & locations)$/i;
        const root = document.querySelector('[aria-label="Position Tracking header"]') ? document.body : (document.querySelector('main') || document.body);
        const lines = String((root && root.innerText) || '')
          .split(/\n+/)
          .map(function (line) { return line.replace(/\s+/g, ' ').trim(); })
          .filter(function (line) { return line && line.length < 180 && !skip.test(line); });
        const tagStart = lines.findIndex(function (line) { return /add your first tag/i.test(line); });
        const start = tagStart >= 0 ? tagStart : Math.max(0, lines.findIndex(function (line) { return /rankings distribution|cannibalization/i.test(line); }));
        const useful = lines.slice(start, start + 30);
        if (!useful.length) {
          throw new Error('No report data found. Wait for the page to fully load, then try again.');
        }
        tables.push({ title: meta.pageTitle, headers: ['Report'], rows: useful.map(function (line) { return [line]; }) });
      }

      _showPdfProgress('Building PDF...');
      await _loadScript('https://cdnjs.cloudflare.com/ajax/libs/jspdf/2.5.1/jspdf.umd.min.js');
      await _loadScript('https://cdnjs.cloudflare.com/ajax/libs/jspdf-autotable/3.8.2/jspdf.plugin.autotable.min.js');

      const { jsPDF } = window.jspdf;
      const pdf = new jsPDF({ orientation: 'l', unit: 'mm', format: 'a4' });
      _buildLocalPdfDocument(pdf, meta, metrics, tables);

      const filename = _pdfSlug(meta) + '-report.pdf';
      pdf.save(filename);
      _hidePdfProgress();
    } catch (err) {
      console.error('[Local PDF export]', err);
      _hidePdfProgress();
      alert('PDF export failed: ' + (err.message || err));
    } finally {
      window._semrushPdfExportRunning = false;
    }
  }

  async function _downloadFromUrl(url, filename) {
    const resp = await originalFetch(_absoluteProxyUrl(url), { credentials: 'include' });
    if (!resp.ok) throw new Error('PDF download failed (HTTP ' + resp.status + ')');
    const blob = await resp.blob();
    _downloadBlob(blob, filename);
  }

  function _normalizeDomain(raw) {
    if (!raw) return '';
    let d = String(raw).trim();
    if (d.startsWith('http://') || d.startsWith('https://')) {
      try { d = new URL(d).hostname; } catch (e) { d = d.replace(/^https?:\/\//, '').split('/')[0]; }
    }
    return d.replace(/^www\./, '').split('/')[0];
  }

  function _buildOfficialTemplateParams() {
    const sp = new URLSearchParams(window.location.search);
    const path = window.location.pathname.toLowerCase();
    const scopeMap = { domain: 'root_domain', subdomain: 'domain', subfolder: 'root_domain', url: 'url' };
    const searchType = sp.get('searchType') || 'domain';
    const domain = _normalizeDomain(sp.get('q') || sp.get('domain') || document.title.split(':')[0]);
    const dbCode = (sp.get('db') || 'us').toLowerCase();
    let device = (sp.get('device') || 'desktop').toLowerCase();
    const deviceType = device.indexOf('mob') !== -1 ? 'mobile' : 'desktop';

    if (_isDomainOverviewPage()) {
      const deviceLabel = deviceType === 'mobile' ? 'Mobile' : 'Desktop';
      return {
        period: sp.get('period') || 'all',
        device_type: deviceLabel,
        domain: domain,
        currency: (sp.get('currency') || 'usd').toLowerCase(),
        db: dbCode,
        db_date: 'current',
        report_scope: scopeMap[searchType] || 'root_domain',
        scope: searchType,
        type: 'domain_overview',
        order: 'traffic_desc',
        display_sort: 'tr_desc'
      };
    }

    return null;
  }

  function _plainClone(value) {
    return JSON.parse(JSON.stringify(value, function (key, val) {
      return typeof val === 'function' ? undefined : val;
    }));
  }

  function _isNativePdfExportButton(el) {
    if (!el || !el.getAttribute) return false;
    if (el.closest && el.closest('#semrush-export-container, #semrush-pdf-progress')) return false;
    const aria = String(el.getAttribute('aria-label') || '').toLowerCase();
    const text = String(el.textContent || '').replace(/\s+/g, ' ').trim().toLowerCase();
    const path = String(el.getAttribute('data-path') || '').toLowerCase();
    const at = String(el.getAttribute('data-at') || '').toLowerCase();
    return at === 'export-pdf' || path.indexOf('export_pdf') !== -1 || aria.indexOf('pdf') !== -1 || text === 'export to pdf' || text === 'pdf';
  }

  function _nativePdfExportButtons() {
    return [...document.querySelectorAll('button, [role="button"]')].filter(_isNativePdfExportButton);
  }

  function _readFiberOfficialOptions() {
    const buttons = _nativePdfExportButtons();
    for (let b = 0; b < buttons.length; b++) {
      const btn = buttons[b];
      const fiberKey = Object.keys(btn).find((k) => k.indexOf('__reactFiber') === 0);
      if (!fiberKey) continue;
      let fiber = btn[fiberKey];
      for (let i = 0; i < 30 && fiber; i++) {
        const props = fiber.memoizedProps || {};
        const opt = props.options || props.templateParameters || props.exportOptions;
        if (opt && opt.type) {
          try {
            return _plainClone(opt);
          } catch (e) {}
        }
        fiber = fiber.return;
      }
    }
    return null;
  }

  function _readPagePdfParams() {
    try {
      const pdf = window.myInst && window.myInst.pdf;
      if (!pdf || typeof pdf.getParams !== 'function') return null;
      const params = pdf.getParams();
      if (!params || typeof params !== 'object') return null;
      const templateType = params.type || params.templateType;
      if (!templateType) return null;
      return _normalizeCapturedOfficialConfig({
        templateType: templateType,
        templateParameters: params
      });
    } catch (e) {
      return null;
    }
  }

  function _invokeNativePdfExport() {
    const buttons = _nativePdfExportButtons();
    for (let b = 0; b < buttons.length; b++) {
      const btn = buttons[b];
      const propsKey = Object.keys(btn).find((k) => k.indexOf('__reactProps') === 0);
      if (propsKey && btn[propsKey] && typeof btn[propsKey].onClick === 'function') {
        btn[propsKey].onClick({ preventDefault: function () {}, stopPropagation: function () {} });
        return true;
      }
      const fiberKey = Object.keys(btn).find((k) => k.indexOf('__reactFiber') === 0);
      let fiber = fiberKey ? btn[fiberKey] : null;
      for (let i = 0; i < 12 && fiber; i++) {
        const props = fiber.memoizedProps || {};
        if (typeof props.onClick === 'function') {
          props.onClick({ preventDefault: function () {}, stopPropagation: function () {} });
          return true;
        }
        fiber = fiber.return;
      }
    }
    return false;
  }

  function _inferOfficialTemplateType() {
    const path = window.location.pathname.toLowerCase();
    if (path.indexOf('/analytics/overview') !== -1 || path.indexOf('/domain/overview') !== -1) return 'domain_overview';
    if (path.indexOf('/analytics/organic/positions') !== -1) return 'domain_organic_positions';
    if (path.indexOf('/analytics/organic/changes') !== -1) return 'domain_organic_changes';
    if (path.indexOf('/analytics/organic/competitors') !== -1) return 'domain_organic_competitors';
    if (path.indexOf('/analytics/organic/overview') !== -1 || path.indexOf('/analytics/organic/') !== -1) return 'domain_organic_overview';
    if (path.indexOf('/analytics/toppages') !== -1 || path.indexOf('/analytics/organic/pages') !== -1) return 'domain_organic_unique';
    if (path.indexOf('/analytics/backlinks/overview') !== -1) return 'tc_backlinks_analytics_overview';
    if (path.indexOf('/analytics/backlinks/backlinks') !== -1) return 'tc_backlinks_list';
    if (path.indexOf('/analytics/backlinks/anchors') !== -1) return 'tc_backlinks_anchors';
    if (path.indexOf('/analytics/backlinks/pages') !== -1) return 'tc_backlinks_pages';
    if (path.indexOf('/analytics/refdomains') !== -1) return 'tc_backlinks_analytics_referring_domains';
    if (path.indexOf('/keywordoverview') !== -1) return 'keyword_overview';
    if (path.indexOf('/keywordgap') !== -1) return 'dpa_keyword_gap';
    if (path.indexOf('/siteaudit') !== -1) {
      return path.indexOf('full') !== -1 ? 'tc_siteaudit_new_full_report' : 'tc_siteaudit_new_overview';
    }
    return null;
  }

  function _pickOfficialTemplateOption(options) {
    if (!Array.isArray(options) || !options.length) return null;
    const inferred = _inferOfficialTemplateType();
    const path = window.location.pathname.toLowerCase();
    let chosen = null;
    if (inferred) {
      chosen = options.find(function (opt) {
        return opt && (opt.templateType === inferred || (opt.templateParameters && opt.templateParameters.type === inferred));
      }) || null;
    }
    if (!chosen && path.indexOf('/siteaudit') !== -1) {
      const wantFull = path.indexOf('full') !== -1;
      chosen = options.find(function (opt) {
        const type = String((opt && opt.templateType) || '');
        return wantFull ? type.indexOf('full') !== -1 : type.indexOf('overview') !== -1;
      }) || null;
    }
    if (!chosen) chosen = options[0];
    if (!chosen) return null;
    return {
      templateType: chosen.templateType || (chosen.templateParameters && chosen.templateParameters.type) || inferred,
      templateParameters: chosen.templateParameters || chosen
    };
  }

  function _normalizeCapturedOfficialConfig(raw) {
    if (!raw) return null;
    if (Array.isArray(raw.templateTypeOptions)) {
      raw = _pickOfficialTemplateOption(raw.templateTypeOptions) || raw;
    }
    let templateType = raw.templateType || null;
    let templateParameters = raw.templateParameters || null;
    if (!templateParameters && raw.type) {
      templateParameters = raw;
      templateType = templateType || raw.type;
    }
    if (templateParameters && Array.isArray(templateParameters.templateTypeOptions)) {
      const picked = _pickOfficialTemplateOption(templateParameters.templateTypeOptions);
      if (picked) {
        templateType = picked.templateType || templateType;
        templateParameters = picked.templateParameters;
      }
    }
    if (templateParameters && templateParameters.templateParameters) {
      templateType = templateType || templateParameters.templateType;
      templateParameters = templateParameters.templateParameters;
    }
    if (!templateType && templateParameters && templateParameters.type) templateType = templateParameters.type;
    if (!templateType) templateType = _inferOfficialTemplateType();
    if (!templateType || !templateParameters) return null;
    if (templateParameters.templateTypeOptions || templateParameters.onOpenCallback) return null;
    try {
      return { templateType: templateType, templateParameters: _plainClone(templateParameters) };
    } catch (e) {
      return null;
    }
  }

  function _captureOfficialConfigFromLiteArgs(args) {
    if (args[0] && typeof args[0] === 'object' && Array.isArray(args[0].templateTypeOptions)) {
      return _pickOfficialTemplateOption(args[0].templateTypeOptions);
    }
    if (args[0] && typeof args[0] === 'object' && (args[0].templateType || args[0].templateParameters)) {
      return {
        templateType: args[0].templateType,
        templateParameters: args[0].templateParameters || args[0]
      };
    }
    if (args.length >= 2 && typeof args[1] === 'string') {
      return { templateType: args[1], templateParameters: args[0] };
    }
    if (args[0] && typeof args[0] === 'object') {
      return { templateType: args[0].type || _inferOfficialTemplateType(), templateParameters: args[0] };
    }
    return null;
  }

  async function _captureNativeOfficialExportConfig() {
    let captured = null;
    const wrapped = [];
    let hooked = false;
    let heldLiteOrder = window.liteOrder;
    function wrapLiteOrder(lo) {
      if (!lo || typeof lo.init !== 'function' || lo.__semrushPdfWrapped) return;
      const origInit = lo.init;
      const origAdd = lo.addTemplateParameters;
      lo.init = function () {
        const args = Array.prototype.slice.call(arguments);
        captured = _captureOfficialConfigFromLiteArgs(args) || captured;
        return origInit.apply(this, args);
      };
      if (typeof origAdd === 'function') {
        lo.addTemplateParameters = function (params) {
          captured = captured || {};
          captured.templateParameters = params;
          if (!captured.templateType) {
            captured.templateType = (params && params.type) || _inferOfficialTemplateType();
          }
          return origAdd.apply(this, arguments);
        };
      }
      lo.__semrushPdfWrapped = true;
      wrapped.push({ lo: lo, origInit: origInit, origAdd: origAdd });
    }
    function onLiteInit(e) {
      const detail = e && e.detail;
      if (!detail) return;
      captured = _normalizeCapturedOfficialConfig(detail) || _captureOfficialConfigFromLiteArgs([detail]) || captured;
    }
    try {
      Object.defineProperty(window, 'liteOrder', {
        configurable: true,
        enumerable: true,
        get: function () { return heldLiteOrder; },
        set: function (value) {
          heldLiteOrder = value;
          wrapLiteOrder(value);
        }
      });
      hooked = true;
    } catch (e) {}
    wrapLiteOrder(window.liteOrder);
    window.addEventListener('lite-order:init', onLiteInit);
    const rebindTimer = setInterval(function () {
      wrapLiteOrder(window.liteOrder);
    }, 30);
    const previousAllow = window._semrushAllowOfficialPdf;
    window._semrushAllowOfficialPdf = false;
    try {
      try {
        await _waitFor(function () {
          const buttons = _nativePdfExportButtons();
          return buttons.some(function (btn) { return !btn.disabled && btn.getAttribute('aria-busy') !== 'true'; });
        }, 12000, 200);
      } catch (e) {}
      if (!_invokeNativePdfExport()) {
        throw new Error('Native Export to PDF button not found');
      }
      await _waitFor(function () {
        wrapLiteOrder(window.liteOrder);
        return !!(captured && (captured.templateParameters || captured.templateTypeOptions));
      }, 25000, 100);
    } finally {
      window._semrushAllowOfficialPdf = previousAllow;
      clearInterval(rebindTimer);
      window.removeEventListener('lite-order:init', onLiteInit);
      wrapped.forEach(function (entry) {
        try {
          entry.lo.init = entry.origInit;
          if (typeof entry.origAdd === 'function') entry.lo.addTemplateParameters = entry.origAdd;
          delete entry.lo.__semrushPdfWrapped;
          if (typeof entry.lo.setVisibility === 'function') entry.lo.setVisibility(false);
        } catch (e) {}
      });
      if (hooked) {
        const latest = heldLiteOrder;
        try { delete window.liteOrder; } catch (e) {}
        window.liteOrder = latest;
      }
    }
    const normalized = _normalizeCapturedOfficialConfig(captured);
    if (!normalized) throw new Error('Could not read official PDF settings');
    return normalized;
  }

  async function _resolveOfficialExportConfig() {
    const pageParams = _readPagePdfParams();
    if (pageParams) return pageParams;
    const fiberOptions = _readFiberOfficialOptions();
    if (fiberOptions && fiberOptions.type) {
      return { templateType: fiberOptions.type, templateParameters: fiberOptions };
    }
    if (_nativePdfExportButtons().length) {
      try {
        return await _captureNativeOfficialExportConfig();
      } catch (err) {
        console.warn('[PDF] Native official settings capture failed', err);
      }
    }
    const fallback = _buildOfficialTemplateParams();
    if (fallback && fallback.type) {
      return { templateType: fallback.type, templateParameters: fallback };
    }
    return null;
  }

  async function _ensureLiteOrderAssets() {
    if (window.liteOrder) return;
    const resp = await fetch(proxyUrl('/my_reports/api/v1/lite-order'), { credentials: 'include' });
    const data = await resp.json();
    if (!data || data.status !== 'success' || !data.result) {
      throw new Error('Could not load Semrush PDF exporter');
    }
    const scriptUrl = proxyUrl(data.result.script);
    const styleUrl = proxyUrl(data.result.styles);
    if (!document.querySelector('link[data-semrush-lo-css]')) {
      await new Promise((resolve, reject) => {
        const link = document.createElement('link');
        link.rel = 'stylesheet';
        link.href = styleUrl;
        link.setAttribute('data-semrush-lo-css', '1');
        link.onload = () => resolve();
        link.onerror = () => reject(new Error('Failed to load PDF styles'));
        document.head.appendChild(link);
      });
    }
    await new Promise((resolve, reject) => {
      const existing = document.querySelector('script[data-semrush-lo-js]');
      if (existing && window.liteOrder) return resolve();
      const s = document.createElement('script');
      s.src = scriptUrl;
      s.async = true;
      s.setAttribute('data-semrush-lo-js', '1');
      s.onload = () => setTimeout(resolve, 400);
      s.onerror = () => reject(new Error('Failed to load PDF script'));
      document.body.appendChild(s);
    });
    await _waitFor(() => !!window.liteOrder, 30000);
  }

  function _findLiteOrderModalExportBtn() {
    const roots = [...document.querySelectorAll('[class*="modal___"], [role="dialog"]')]
      .filter((el) => !el.closest('#semrush-export-container') && !el.closest('#semrush-pdf-progress'));
    for (const root of roots) {
      const btn = [...root.querySelectorAll('button, [role="button"]')].find((b) => /^export to pdf$/i.test((b.textContent || '').trim()));
      if (btn) return btn;
    }
    return null;
  }

  function _ensureLiteOrderHideStyle() {
    if (document.getElementById('semrush-lo-hide-style')) return;
    const st = document.createElement('style');
    st.id = 'semrush-lo-hide-style';
    st.textContent = '[class*="modal___qxsDQ"]{position:fixed!important;left:-10000px!important;top:0!important;width:720px!important;opacity:0.01!important;z-index:2147483640!important;}';
    document.head.appendChild(st);
  }

  const HIJACK_EVENTS = ['click', 'mousedown', 'pointerdown'];

  function _waitLiteOrderInit(timeoutMs) {
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        window.removeEventListener('lite-order:init', onInit);
        reject(new Error('lite-order init timeout'));
      }, timeoutMs);
      function onInit(e) {
        clearTimeout(timer);
        window.removeEventListener('lite-order:init', onInit);
        resolve(e.detail || {});
      }
      window.addEventListener('lite-order:init', onInit);
    });
  }

  function _triggerNativePdfExportClick() {
    const pdfBtn = [...document.querySelectorAll('button, [role="menuitem"], a, [role="button"]')].find((b) => {
      const text = (b.textContent || '').trim();
      return /^export to pdf$/i.test(text);
    });
    if (!pdfBtn) throw new Error('Native Export to PDF button not found');
    pdfBtn.click();
  }

  function _isGuruUpgradeBlocked() {
    return !!document.querySelector('[data-semrush-export-hidden="1"]');
  }

  function _buildOfficialExportPayload(templateParameters) {
    return {
      templateParameters: templateParameters,
      emailing: {
        isEnabled: false,
        emails: [],
        subject: '',
        message: '',
        senderEmailName: '',
        emailToReplyTo: '',
        signText: '',
        senderName: '',
        signImageId: 0
      },
      scheduling: {
        isEnabled: false,
        period: 'monthly',
        value: 28,
        generationStartHour: null
      },
      branding: {
        isEnabled: false,
        logoId: 1,
        logoUrl: '',
        text: ''
      },
      isTOCEnabled: false,
      ignoreRestrictions: true,
      publicDashboard: null,
      state: 'premium'
    };
  }

  async function _postOfficialPdfExport(templateType, templateParameters) {
    const resp = await fetch(proxyUrl('/my_reports/api/v1/lite-order/' + templateType), {
      method: 'POST',
      credentials: 'include',
      headers: {
        'Content-Type': 'application/json',
        'Accept': 'application/json',
        'X-Requested-With': 'XMLHttpRequest'
      },
      body: JSON.stringify(_buildOfficialExportPayload(templateParameters))
    });
    let data = {};
    try { data = await resp.json(); } catch (e) {}
    if (data && data.status === 'success') {
      const url = data.url || data.result?.url || data.task?.url || data.result?.task?.url;
      if (url) return url;
    }
    if (resp.status === 202 && data && data.type === 'reportGenerationTimeout') {
      throw new Error('reportGenerationTimeout');
    }
    throw new Error((data && data.message) || 'Official PDF API failed (HTTP ' + resp.status + ')');
  }

  async function _exportOfficialPdfViaApi(templateType, templateParameters) {
    const url = await _postOfficialPdfExport(templateType, templateParameters);
    const name = _slugName() + '-Domain-Overview-report.pdf';
    await _downloadFromUrl(url, name);
  }

  async function _exportOfficialPdfViaNativeModal() {
    _ensureLiteOrderHideStyle();
    const initPromise = _waitLiteOrderInit(25000).catch(() => null);
    _triggerNativePdfExportClick();
    const initDetail = await initPromise;
    await _ensureLiteOrderAssets();

    if (initDetail && initDetail.templateParameters && window.liteOrder) {
      window.liteOrder.init({
        templateType: initDetail.templateType || initDetail.templateParameters.type || 'domain_overview',
        templateParameters: initDetail.templateParameters,
        enabledButtons: { export: true, custom: false },
        enabledCheckboxes: { emailing: false, tableOfContent: false },
        onReportRequestDataHandler: function () {
          return _buildOfficialExportPayload(initDetail.templateParameters);
        }
      });
      window.liteOrder.setVisibility(true);
    }

    await _waitFor(() => !!_findLiteOrderModalExportBtn(), 90000);
    const exportBtn = _findLiteOrderModalExportBtn();
    if (!exportBtn) throw new Error('Could not find Export to PDF in report dialog');
    exportBtn.click();
    await _waitFor(() => !!window._semrushCapturedPdfUrl, 180000);
    if (!window._semrushCapturedPdfUrl) throw new Error('PDF URL was not returned');
    const name = _slugName() + '-Domain-Overview-report.pdf';
    await _downloadFromUrl(window._semrushCapturedPdfUrl, name);
    window._semrushCapturedPdfUrl = null;
  }

  async function _exportOfficialPdfViaUi(templateType, templateParameters) {
    if (!document.getElementById('my-reports-lite-order')) {
      const mount = document.createElement('div');
      mount.id = 'my-reports-lite-order';
      document.body.appendChild(mount);
    }
    if (!document.getElementById('semrush-lo-hide-style')) {
      _ensureLiteOrderHideStyle();
    }

    window.liteOrder.init({
      templateType: templateType,
      templateParameters: templateParameters,
      enabledButtons: { export: true, custom: false },
      enabledCheckboxes: { emailing: false, tableOfContent: false },
      onReportRequestDataHandler: function (data) {
        return _buildOfficialExportPayload(templateParameters);
      }
    });

    window.liteOrder.setVisibility(true);

    await _waitFor(() => !!_findLiteOrderModalExportBtn(), 120000);
    const exportBtn = _findLiteOrderModalExportBtn();
    if (!exportBtn) throw new Error('Could not find Export to PDF in report dialog');
    exportBtn.click();
    await _waitFor(() => !!window._semrushCapturedPdfUrl, 180000);
    if (!window._semrushCapturedPdfUrl) throw new Error('PDF URL was not returned');
    const name = _slugName() + '-Domain-Overview-report.pdf';
    await _downloadFromUrl(window._semrushCapturedPdfUrl, name);
    window._semrushCapturedPdfUrl = null;
  }

  async function _exportOfficialPdf() {
    if (window._semrushPdfExportRunning) return;
    window._semrushPdfExportRunning = true;
    const origOpen = window.open;
    window._semrushCapturedPdfUrl = null;

    window.open = function (url, target, features) {
      if (url && typeof url === 'string' && (url.indexOf('.pdf') !== -1 || url.indexOf('/my_reports/') !== -1)) {
        window._semrushCapturedPdfUrl = proxyUrl(url);
        const name = _slugName() + '-Domain-Overview-report.pdf';
        _showPdfProgress('Downloading PDF...');
        _downloadFromUrl(window._semrushCapturedPdfUrl, name).then(() => {
          _hidePdfProgress();
        }).catch((err) => {
          _hidePdfProgress();
          alert('PDF download failed: ' + err.message);
        });
        return null;
      }
      return origOpen.apply(this, arguments);
    };

    try {
      _showPdfProgress('Loading Semrush report engine...');
      const params = _buildOfficialTemplateParams();
      const templateType = params.type;

      try {
        _showPdfProgress('Opening official report exporter...');
        await _exportOfficialPdfViaNativeModal();
        _hidePdfProgress();
        return;
      } catch (nativeErr) {
        console.warn('[Official PDF] Native modal path failed', nativeErr);
      }

      try {
        _showPdfProgress('Generating official PDF report...');
        await _exportOfficialPdfViaApi(templateType, params);
        _hidePdfProgress();
        return;
      } catch (apiErr) {
        console.warn('[Official PDF] API path failed, trying UI exporter', apiErr);
      }

      await _ensureLiteOrderAssets();
      _showPdfProgress('Generating official PDF report...');
      await _exportOfficialPdfViaUi(templateType, params);
      _hidePdfProgress();
    } catch (err) {
      console.error('[Official PDF export]', err);
      _hidePdfProgress();
      let msg = err.message || String(err);
      if (_isGuruUpgradeBlocked()) {
        msg = 'PDF export needs a Guru/paid Semrush session in cookie.txt. Current session shows the Guru upgrade wall.';
      }
      alert('Official PDF export failed: ' + msg + '\n\nOpen Domain Overview, then click Export to PDF again.');
    } finally {
      window.open = origOpen;
      window._semrushPdfExportRunning = false;
      window._semrushCapturedPdfUrl = null;
      try {
        if (window.liteOrder) window.liteOrder.setVisibility(false);
      } catch (e) {}
    }
  }

  function _isDomainOverviewPage() {
    const path = window.location.pathname.toLowerCase().replace(/\/+$/, '') || '/';
    return path === '/analytics/overview' || path === '/domain/overview';
  }

  async function _reportsGraphql(query, variables, operationName) {
    const resp = await originalFetch(_absoluteProxyUrl('/my_reports/graphql/'), {
      method: 'POST',
      credentials: 'include',
      headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
      body: JSON.stringify({
        query: query,
        variables: variables || {},
        operationName: operationName || undefined
      })
    });
    let data = {};
    try { data = await resp.json(); } catch (e) {}
    if (!resp.ok) {
      throw new Error((data && data.errors && data.errors[0] && data.errors[0].message) || ('PDF GraphQL failed (HTTP ' + resp.status + ')'));
    }
    if (data && data.errors && data.errors.length) {
      throw new Error(data.errors[0].message || 'PDF GraphQL error');
    }
    return data && data.data;
  }

  function _officialPdfFilename(pdfPath, meta) {
    const fromPath = String(pdfPath || '').split('/').pop();
    if (fromPath && /\.pdf$/i.test(fromPath)) return decodeURIComponent(fromPath);
    return (meta && _pdfSlug(meta) ? _pdfSlug(meta) : _slugName()) + '.pdf';
  }

  async function _findMatchingOfficialReport(templateType, templateParameters) {
    const where = {
      ownedByMe: true,
      states: ['premium', 'essential'],
      createdAt: [{ method: 'Gte', value: '2025-01-01T00:00:00Z' }],
      createdFromLiteOrder: { templateType: templateType, parameters: templateParameters }
    };
    const data = await _reportsGraphql(
      'query FindMatchingReport($limit: Int!, $where: ReportsWhereInput) { me { existedReport: reports(limit: $limit, where: $where, sort: CreatedAt, sortDescend: true) { nodes { id name state } } } }',
      { limit: 1, where: where },
      'FindMatchingReport'
    );
    const nodes = data && data.me && data.me.existedReport && data.me.existedReport.nodes;
    if (nodes && nodes[0]) return nodes[0];
    return _findOfficialReportByName(templateType, templateParameters);
  }

  function _officialReportTargets(templateParameters) {
    const targets = [];
    function add(value) {
      String(value || '').split(',').forEach(function (part) {
        const clean = part.toLowerCase().split(':')[0].replace(/^www\./, '').trim();
        if (clean && targets.indexOf(clean) === -1) targets.push(clean);
      });
    }
    if (templateParameters) {
      add(templateParameters.domain);
      add(templateParameters.phrase);
      add(templateParameters.q);
      if (Array.isArray(templateParameters.BacklinksAnalyticsDatasource)) {
        const item = templateParameters.BacklinksAnalyticsDatasource.find(function (entry) {
          return entry && entry.name === 'domain';
        });
        add(item && item.state && item.state.value);
      }
    }
    const sp = new URLSearchParams(window.location.search);
    add(sp.get('q'));
    add(sp.get('domain'));
    add(sp.get('compareWith'));
    return targets;
  }

  async function _findOfficialReportByName(templateType, templateParameters) {
    const data = await _reportsGraphql(
      'query { me { reports(limit: 50, where: {ownedByMe:true}, sort: CreatedAt, sortDescend: true) { nodes { id name state } } } }'
    );
    const nodes = (data && data.me && data.me.reports && data.me.reports.nodes) || [];
    const targets = _officialReportTargets(templateParameters);
    // A generic name such as "Keyword Gap" is not enough to reuse a report.
    // Reusing it can export a different comparison than the page on screen.
    if (!targets.length) return null;
    const typeHints = {
      domain_overview: ['domain overview'],
      domain_organic_overview: ['organic research: overview', 'organic overview'],
      domain_organic_positions: ['organic research: positions', 'organic positions'],
      domain_organic_changes: ['position changes'],
      domain_organic_competitors: ['organic competitors', 'competitors'],
      domain_organic_unique: ['top pages', 'organic pages'],
      tc_backlinks_analytics_overview: ['backlink analytics', 'backlinks overview'],
      tc_backlinks_list: ['backlinks: backlinks', 'backlinks list'],
      tc_backlinks_anchors: ['anchors'],
      tc_backlinks_pages: ['indexed pages'],
      tc_backlinks_analytics_referring_domains: ['referring domains'],
      keyword_overview: ['keyword overview'],
      keyword_gap: ['keyword gap'],
      dpa_keyword_gap: ['keyword gap'],
      tc_siteaudit_new_overview: ['site audit'],
      tc_siteaudit_new_full_report: ['full site audit', 'site audit']
    };
    const hints = typeHints[templateType] || [String(templateType || '').replace(/_/g, ' ')];
    const excludeHints = {
      tc_backlinks_list: ['overview', 'anchor', 'indexed', 'referring', 'audit'],
      tc_backlinks_anchors: ['overview'],
      tc_backlinks_pages: ['overview'],
      tc_backlinks_analytics_referring_domains: ['overview'],
      domain_organic_competitors: ['overview', 'gap'],
      tc_siteaudit_new_overview: ['full']
    };
    const blocked = excludeHints[templateType] || [];
    for (let i = 0; i < nodes.length; i++) {
      const name = String(nodes[i].name || '').toLowerCase();
      if (!targets.every(function (target) { return name.indexOf(target) !== -1; })) continue;
      if (blocked.some(function (hint) { return name.indexOf(hint) !== -1; })) continue;
      if (hints.some(function (hint) { return hint && name.indexOf(hint) !== -1; })) return nodes[i];
    }
    return null;
  }

  async function _listOwnedOfficialReports() {
    const data = await _reportsGraphql(
      'query { me { reports(limit: 50, where: {ownedByMe:true}, sort: CreatedAt, sortDescend: true) { nodes { id name state } } } }'
    );
    return (data && data.me && data.me.reports && data.me.reports.nodes) || [];
  }

  async function _deleteOfficialReports(reportIds) {
    const ids = (reportIds || []).map(function (id) { return Number(id); }).filter(function (id) { return !!id; });
    if (!ids.length) return;
    await _reportsGraphql(
      'mutation DeleteReports($reportIds: [Int!]!) { deleteReports(reportIds: $reportIds) }',
      { reportIds: ids },
      'DeleteReports'
    );
  }

  async function _ensureOfficialReportSlot() {
    for (let attempt = 0; attempt < 6; attempt++) {
      const data = await _reportsGraphql(
        'query { me { limits { reports_essential { limit used isLimitReached } reports_premium { limit used isLimitReached } } } }'
      );
      const limits = data && data.me && data.me.limits;
      const premium = limits && limits.reports_premium;
      const essential = limits && limits.reports_essential;
      if (premium && premium.limit > 0 && !premium.isLimitReached) return;
      if (!essential || !essential.isLimitReached) return;
      const reports = await _listOwnedOfficialReports();
      if (!reports.length) throw new Error('Semrush essential report limit reached');
      const oldest = reports[reports.length - 1];
      _showPdfProgress('Freeing official report slot...');
      await _deleteOfficialReports([oldest.id]);
      await new Promise(function (resolve) { setTimeout(resolve, 500); });
    }
    throw new Error('Could not free a Semrush report slot');
  }

  async function _officialReportState() {
    const data = await _reportsGraphql(
      'query { me { newReportProperties { state } limits { reports_essential { limit used isLimitReached } reports_premium { limit used isLimitReached } } } }'
    );
    const props = data && data.me && data.me.newReportProperties;
    const limits = data && data.me && data.me.limits;
    const preferred = props && props.state ? String(props.state).toLowerCase() : 'essential';
    if (preferred === 'premium' && limits && limits.reports_premium && !limits.reports_premium.isLimitReached) return 'premium';
    if (limits && limits.reports_essential && limits.reports_essential.isLimitReached) {
      throw new Error('Semrush essential report limit reached');
    }
    return 'essential';
  }

  async function _createOfficialLiteOrder(templateType, templateParameters) {
    await _ensureOfficialReportSlot();
    const state = await _officialReportState();
    const input = {
      branding: null,
      emailing: { subject: '', message: '', recipients: [], signImageId: 0, signText: '' },
      scheduling: { isScheduled: false, period: 'monthly', dayOfPeriod: 1, generationStartHour: null },
      publicDashboard: null,
      aiSummaryWidget: null,
      commonPrivacyAccepted: true,
      isTOCEnabled: false,
      templateParameters: templateParameters,
      state: state
    };
    const data = await _reportsGraphql(
      'mutation CreateLiteOrder($input: LiteOrderInput!, $templateType: String!) { createLiteOrder(input: $input, templateType: $templateType) { id name state } }',
      { input: input, templateType: templateType },
      'CreateLiteOrder'
    );
    const report = data && data.createLiteOrder;
    if (!report || !report.id) throw new Error('Could not create official PDF report');
    return report;
  }

  async function _generateOfficialPdfPath(reportId) {
    const data = await _reportsGraphql(
      'mutation GenerateReport($reportId: Int!, $recipients: [String!]) { generateReport(reportId: $reportId, recipients: $recipients) { id pdfPath state } }',
      { reportId: Number(reportId), recipients: [] },
      'GenerateReport'
    );
    const pdfPath = data && data.generateReport && data.generateReport.pdfPath;
    if (!pdfPath) throw new Error('Official PDF path was not returned');
    return pdfPath;
  }

  function _isKeywordOverviewDetailsPage() {
    const path = window.location.pathname.toLowerCase();
    return path.indexOf('/analytics/keywordoverview') !== -1 && path.indexOf('/bulk') === -1;
  }

  function _isKeywordGapPage() {
    return window.location.pathname.toLowerCase().indexOf('/keywordgap') !== -1;
  }

  function _pdfBreakableUrl(value) {
    const raw = String(value || '');
    try {
      const parsed = new URL(raw);
      const head = parsed.origin + '/';
      const rest = (parsed.pathname.replace(/^\//, '') + parsed.search + parsed.hash);
      if (!rest) return parsed.origin + (parsed.pathname || '/');
      const parts = rest.split('/');
      const lines = [head];
      let line = '';
      parts.forEach(function (part, index) {
        const piece = part + (index < parts.length - 1 ? '/' : '');
        if (line && (line + piece).length > 46) {
          lines.push(line);
          line = piece;
        } else {
          line += piece;
        }
      });
      if (line) lines.push(line);
      return lines.join('\n');
    } catch (e) {
      return raw;
    }
  }

  function _keywordGapTableRoot() {
    return document.querySelector('[aria-label="All keyword details"]') || document.querySelector('main') || document.body;
  }

  function _readKeywordGapTable() {
    const root = _keywordGapTableRoot();
    const rows = [...root.querySelectorAll('[role="row"], tr')];
    let headers = [];
    const data = [];
    rows.forEach(function (row) {
      const cells = [...row.querySelectorAll('[role="columnheader"], [role="cell"], [role="gridcell"], th, td')]
        .map(function (cell) { return (cell.innerText || '').replace(/\s+/g, ' ').trim(); })
        .filter(function (text, index, all) { return !(index === 0 && text === '' && all.length > 2); });
      if (!cells.length) return;
      if (!headers.length && cells.some(function (text) { return /^keyword$/i.test(text); }) && cells.some(function (text) { return /^com\.?$/i.test(text); })) {
        headers = cells;
        return;
      }
      if (!headers.length || cells.length < 4) return;
      if (/^keyword$/i.test(cells[0])) return;
      data.push(cells);
    });
    return { headers: headers, rows: data };
  }

  async function _collectKeywordGapDetails() {
    const detailsButton = [...document.querySelectorAll('button')].find(function (btn) {
      return /scroll down to details|view details/i.test((btn.innerText || '') + ' ' + (btn.getAttribute('aria-label') || ''));
    });
    const selectedTab = [..._keywordGapTableRoot().querySelectorAll('[role="tab"]')].find(function (tab) {
      return tab.getAttribute('aria-selected') === 'true';
    });
    const selected = selectedTab ? (selectedTab.innerText || '').replace(/\s+/g, ' ').trim() : '';
    if (detailsButton) detailsButton.click();
    const root = _keywordGapTableRoot();
    if (root && root.scrollIntoView) root.scrollIntoView({ block: 'start' });
    let table = { headers: [], rows: [] };
    for (let i = 0; i < 30; i++) {
      table = _readKeywordGapTable();
      if (table.headers.length && table.rows.length) break;
      await new Promise(function (resolve) { setTimeout(resolve, 300); });
    }
    if (!table.headers.length || !table.rows.length) {
      throw new Error('Keyword Gap table was not loaded on the page');
    }
    const comIndex = table.headers.findIndex(function (text) { return /^com\.?$/i.test(text); });
    const allRows = [];
    const seen = {};
    function remember(rows) {
      rows.forEach(function (row) {
        const key = row.join('|');
        if (seen[key]) return;
        seen[key] = true;
        allRows.push(row);
      });
    }
    remember(table.rows);
    const startKey = table.rows[0] ? table.rows[0][0] : '';
    for (let page = 0; page < 40; page++) {
      const next = [...document.querySelectorAll('button')].find(function (btn) {
        return /^next$/i.test((btn.innerText || '').trim()) && !btn.disabled && btn.getAttribute('aria-disabled') !== 'true';
      });
      if (!next) break;
      const before = (_readKeywordGapTable().rows[0] || [])[0] || '';
      next.click();
      let changed = false;
      for (let wait = 0; wait < 20; wait++) {
        await new Promise(function (resolve) { setTimeout(resolve, 250); });
        const current = _readKeywordGapTable();
        const first = (current.rows[0] || [])[0] || '';
        if (first && first !== before) {
          remember(current.rows);
          changed = true;
          break;
        }
      }
      if (!changed) break;
    }
    const prev = [...document.querySelectorAll('button')].find(function (btn) {
      return /^prev$/i.test((btn.innerText || '').trim());
    });
    for (let back = 0; back < 40 && prev; back++) {
      const first = (_readKeywordGapTable().rows[0] || [])[0] || '';
      if (!startKey || first === startKey || prev.disabled || prev.getAttribute('aria-disabled') === 'true') break;
      const beforeBack = first;
      prev.click();
      for (let wait = 0; wait < 16; wait++) {
        await new Promise(function (resolve) { setTimeout(resolve, 200); });
        const now = (_readKeywordGapTable().rows[0] || [])[0] || '';
        if (now && now !== beforeBack) break;
      }
    }
    if (comIndex < 0 || !allRows.some(function (row) { return row[comIndex] && row[comIndex] !== 'undefined'; })) {
      throw new Error('Keyword Gap competition values were not loaded on the page');
    }
    return {
      title: 'Keyword Gap details',
      subtitle: selected,
      headers: table.headers,
      rows: allRows,
      comIndex: comIndex
    };
  }

  function _pdfNeedsCanvasText(value) {
    return /[^\u0000-\u00ff]/.test(String(value || ''));
  }

  function _pdfUnicodeCellImage(text, widthMm, heightMm) {
    const scale = 3;
    const widthPx = Math.max(12, widthMm * 3.78);
    const heightPx = Math.max(10, heightMm * 3.78);
    const canvas = document.createElement('canvas');
    canvas.width = Math.round(widthPx * scale);
    canvas.height = Math.round(heightPx * scale);
    const ctx = canvas.getContext('2d');
    ctx.scale(scale, scale);
    ctx.clearRect(0, 0, widthPx, heightPx);
    ctx.fillStyle = '#1f1f1f';
    const rtl = /[\u0600-\u06FF]/.test(text);
    ctx.direction = rtl ? 'rtl' : 'ltr';
    ctx.textAlign = rtl ? 'right' : 'left';
    ctx.textBaseline = 'middle';
    let size = 12;
    ctx.font = size + 'px "Geeza Pro", "Noto Naskh Arabic", "Arial Unicode MS", Arial, sans-serif';
    while (size > 7 && ctx.measureText(text).width > widthPx - 6) {
      size -= 0.5;
      ctx.font = size + 'px "Geeza Pro", "Noto Naskh Arabic", "Arial Unicode MS", Arial, sans-serif';
    }
    ctx.fillText(text, rtl ? widthPx - 3 : 3, heightPx / 2 + 0.4);
    return canvas.toDataURL('image/png');
  }

  function _renderKeywordGapDetailsPdf(details) {
    const { jsPDF } = window.jspdf;
    const pdf = new jsPDF({ orientation: 'l', unit: 'mm', format: 'a4' });
    const pageW = pdf.internal.pageSize.getWidth();
    pdf.setFillColor(76, 0, 199);
    pdf.rect(0, 0, pageW, 18, 'F');
    pdf.setTextColor(255, 255, 255);
    pdf.setFont('helvetica', 'bold');
    pdf.setFontSize(13);
    pdf.text(details.title || 'Keyword Gap details', 14, 11);
    pdf.setTextColor(30, 30, 30);
    pdf.setFont('helvetica', 'normal');
    pdf.setFontSize(10);
    const domains = (new URLSearchParams(window.location.search).get('q') || '') + ' vs ' + ((new URLSearchParams(window.location.search).get('compareWith') || '').split(':')[0] || '');
    pdf.text(domains + (details.subtitle ? '  |  ' + details.subtitle : ''), 14, 26);
    const body = details.rows.map(function (row) {
      return row.map(function (cell) {
        return _pdfNeedsCanvasText(cell) ? '' : cell;
      });
    });
    pdf.autoTable({
      startY: 32,
      head: [details.headers],
      body: body,
      theme: 'striped',
      headStyles: { fillColor: [76, 0, 199], textColor: 255, fontStyle: 'bold', fontSize: 8 },
      styles: { fontSize: 8, cellPadding: 1.5, overflow: 'linebreak', valign: 'middle' },
      margin: { left: 12, right: 12 },
      didDrawCell: function (data) {
        if (data.section !== 'body') return;
        const original = details.rows[data.row.index] && details.rows[data.row.index][data.column.index];
        if (!_pdfNeedsCanvasText(original)) return;
        try {
          const img = _pdfUnicodeCellImage(String(original), data.cell.width, data.cell.height);
          pdf.addImage(img, 'PNG', data.cell.x + 0.4, data.cell.y + 0.2, Math.max(2, data.cell.width - 0.8), Math.max(2, data.cell.height - 0.4));
        } catch (err) {}
      }
    });
    return pdf.output('arraybuffer');
  }

  async function _officialPdfPageTexts(blob) {
    await _loadScript('https://cdnjs.cloudflare.com/ajax/libs/pdf.js/3.11.174/pdf.min.js');
    if (window.pdfjsLib && window.pdfjsLib.GlobalWorkerOptions) {
      window.pdfjsLib.GlobalWorkerOptions.workerSrc = 'https://cdnjs.cloudflare.com/ajax/libs/pdf.js/3.11.174/pdf.worker.min.js';
    }
    const pdf = await window.pdfjsLib.getDocument({ data: await blob.arrayBuffer() }).promise;
    const pages = [];
    for (let i = 1; i <= pdf.numPages; i++) {
      const page = await pdf.getPage(i);
      const content = await page.getTextContent();
      pages.push((content.items || []).map(function (item) { return item.str || ''; }).join(' '));
    }
    return pages;
  }

  async function _appendKeywordGapDetails(officialBlob) {
    _showPdfProgress('Collecting Keyword Gap details...');
    const details = await _collectKeywordGapDetails();
    await _loadScript('https://cdnjs.cloudflare.com/ajax/libs/jspdf/2.5.1/jspdf.umd.min.js');
    await _loadScript('https://cdnjs.cloudflare.com/ajax/libs/jspdf-autotable/3.8.2/jspdf.plugin.autotable.min.js');
    await _loadScript('https://cdnjs.cloudflare.com/ajax/libs/pdf-lib/1.17.1/pdf-lib.min.js');
    _showPdfProgress('Rendering Keyword Gap details...');
    const extraBytes = _renderKeywordGapDetailsPdf(details);
    const pageTexts = await _officialPdfPageTexts(officialBlob);
    const keep = [];
    pageTexts.forEach(function (text, index) {
      const summary = /Top Opportunities|Keyword Overlap|Comparison Description/i.test(text);
      const brokenTable = /\bCom\./.test(text) && /\bundefined\b/.test(text) && !summary;
      if (!brokenTable) keep.push(index);
    });
    if (!keep.length) {
      pageTexts.forEach(function (_text, index) { keep.push(index); });
    }
    _showPdfProgress('Merging Keyword Gap details...');
    const merged = await window.PDFLib.PDFDocument.create();
    const officialDoc = await window.PDFLib.PDFDocument.load(await officialBlob.arrayBuffer());
    const detailsDoc = await window.PDFLib.PDFDocument.load(extraBytes);
    const officialPages = await merged.copyPages(officialDoc, keep);
    officialPages.forEach(function (page, copiedIndex) {
      merged.addPage(page);
      const text = pageTexts[keep[copiedIndex]] || '';
      if (!/\bundefined\b/.test(text)) return;
      const added = merged.getPage(merged.getPageCount() - 1);
      const size = added.getSize();
      added.drawRectangle({
        x: 16,
        y: 28,
        width: size.width - 32,
        height: 162,
        color: window.PDFLib.rgb(1, 1, 1)
      });
    });
    const detailPages = await merged.copyPages(detailsDoc, detailsDoc.getPageIndices());
    detailPages.forEach(function (page) { merged.addPage(page); });
    const bytes = await merged.save();
    return new Blob([bytes], { type: 'application/pdf' });
  }

  function _kwPageLines() {
    const root = document.querySelector('main') || document.body;
    return String((root && root.innerText) || '').split(/\n+/).map(function (line) {
      return line.replace(/\s+/g, ' ').trim();
    }).filter(Boolean);
  }

  function _kwValueAfter(lines, label) {
    const want = String(label || '').toLowerCase();
    for (let i = 0; i < lines.length; i++) {
      if (lines[i].toLowerCase() === want) return lines[i + 1] || '';
    }
    return '';
  }

  function _kwSection(lines, startLabel, endLabels) {
    const start = lines.findIndex(function (line) { return line.toLowerCase() === String(startLabel).toLowerCase(); });
    if (start < 0) return [];
    let end = lines.length;
    for (let i = start + 1; i < lines.length; i++) {
      const low = lines[i].toLowerCase();
      if (endLabels.some(function (label) { return low === String(label).toLowerCase() || low.indexOf(String(label).toLowerCase()) === 0; })) {
        end = i;
        break;
      }
    }
    return lines.slice(start + 1, end);
  }

  function _kwKeywordRows(sectionLines) {
    const rows = [];
    const skip = /^(keywords|volume|kd %|total volume:|keyword variations|questions|\d+(\.\d+)?k)$/i;
    for (let i = 0; i < sectionLines.length - 2; i++) {
      const keyword = sectionLines[i];
      const volume = sectionLines[i + 1];
      const kd = sectionLines[i + 2];
      if (skip.test(keyword) || /^view all/i.test(keyword)) continue;
      if (!_isPdfMetricValue(volume) || !/^\d{1,3}$/.test(kd)) continue;
      rows.push([keyword, volume, kd]);
      i += 2;
    }
    return rows;
  }

  function _kwCountryRows(lines) {
    const start = lines.findIndex(function (line) { return line.toLowerCase() === 'global volume'; });
    if (start < 0) return [];
    const rows = [];
    for (let i = start + 2; i < lines.length && rows.length < 12; i++) {
      if (/^(intent|trend|cpc|competitive density)$/i.test(lines[i])) break;
      const code = lines[i];
      const name = lines[i + 1] || '';
      const volume = lines[i + 2] || '';
      if (/^[A-Z]{2}$/.test(code) && _isPdfMetricValue(volume)) {
        rows.push([code, name, volume]);
        i += 2;
      } else if (/^other$/i.test(code) && _isPdfMetricValue(name)) {
        rows.push(['Other', 'Other', name]);
        i += 1;
      }
    }
    return rows;
  }

  function _kwSerpMetric(value) {
    return /^(n\/a|\d{1,3}(?:,\d{3})*(?:\.\d+)?[KMB]?|\d+(?:\.\d+)?)$/i.test(String(value || '').trim());
  }

  function _kwSerpMode(lines) {
    const start = lines.findIndex(function (line) { return line.toLowerCase() === 'position on serp'; });
    if (start < 0) return '';
    const header = lines.slice(start, start + 8).join(' ').toLowerCase();
    if (header.indexOf('page as') !== -1 || header.indexOf('url keywords') !== -1) return 'url';
    if (header.indexOf('domain as') !== -1) return 'domain';
    return 'url';
  }

  function _kwSerpRows(lines) {
    const start = lines.findIndex(function (line) { return line.toLowerCase() === 'position on serp'; });
    if (start < 0) return [];
    const mode = _kwSerpMode(lines);
    const metricCount = mode === 'domain' ? 3 : 5;
    const rows = [];
    const featureName = /^(video|sitelinks|image pack|things to know|ai overview)$/i;
    let i = start + 1;
    while (i < lines.length && rows.length < 16) {
      const line = lines[i];
      if (/^(1-10|11-20|21-30|31-40|41-50|51-60|61-70|71-80|81-90|url|page as|ref\. domains|backlinks|search traffic|url keywords|domain|domain as)$/i.test(line)) {
        i++;
        continue;
      }
      if (featureName.test(line)) {
        rows.push({ kind: 'feature', label: line, cells: [] });
        i++;
        continue;
      }
      if (!/^\d{1,2}$/.test(line)) {
        i++;
        continue;
      }
      const position = line;
      const url = lines[i + 1] || '';
      if (!/^https?:\/\//i.test(url)) {
        i++;
        continue;
      }
      const domain = lines[i + 2] || '';
      let cursor = i + 3;
      const features = [];
      while (cursor < lines.length && featureName.test(lines[cursor])) {
        features.push(lines[cursor]);
        cursor++;
      }
      const metrics = [];
      while (metrics.length < metricCount && cursor < lines.length && _kwSerpMetric(lines[cursor])) {
        metrics.push(lines[cursor]);
        cursor++;
      }
      if (metrics.length < metricCount) {
        i++;
        continue;
      }
      rows.push({
        kind: 'result',
        mode: mode,
        cells: mode === 'domain'
          ? [position, domain, url, metrics[0], metrics[1], metrics[2], features.join(', ')]
          : [position, url, metrics[0], metrics[1], metrics[2], metrics[3], metrics[4], features.join(', ')]
      });
      i = cursor;
    }
    return rows;
  }

  function _forceKeywordSerpVisible() {
    const placeholder = document.querySelector('[aria-label="SERP Analysis"] .kwo-invisible-component');
    if (!placeholder) return false;
    const fiberKey = Object.keys(placeholder).find(function (key) { return key.indexOf('__reactFiber') === 0; });
    let fiber = fiberKey ? placeholder[fiberKey] : null;
    while (fiber && !(fiber.memoizedProps && Object.prototype.hasOwnProperty.call(fiber.memoizedProps, 'showForce'))) fiber = fiber.return;
    if (!fiber) return false;
    let hook = fiber.memoizedState;
    while (hook) {
      if (hook.memoizedState === false && hook.queue && typeof hook.queue.dispatch === 'function') {
        hook.queue.dispatch(true);
        return true;
      }
      hook = hook.next;
    }
    return false;
  }

  async function _waitForKeywordSerpLines() {
    const overlay = document.getElementById('semrush-pdf-progress');
    const previousVisibility = overlay ? overlay.style.visibility : '';
    if (overlay) overlay.style.visibility = 'hidden';
    let lines = [];
    try {
      let serpHeld = false;
      for (let attempt = 0; attempt < 60; attempt++) {
        const serp = document.querySelector('[aria-label="SERP Analysis"]');
        if (serp) {
          const placeholder = serp.querySelector('.kwo-invisible-component');
          if (placeholder && placeholder.getBoundingClientRect().height < 8) placeholder.style.minHeight = '220px';
          const rect = serp.getBoundingClientRect();
          const inView = rect.top < window.innerHeight - 40 && rect.bottom > 40;
          if (!serpHeld || !inView) {
            const top = rect.top + (window.scrollY || document.documentElement.scrollTop || 0) - 90;
            window.scrollTo(0, Math.max(0, top));
            window.dispatchEvent(new Event('scroll'));
            serpHeld = true;
          }
        }
        if (attempt === 4) _forceKeywordSerpVisible();
        await new Promise(function (resolve) { setTimeout(resolve, 500); });
        lines = _kwPageLines();
        if (_kwSerpRows(lines).some(function (row) { return row.kind === 'result'; })) return lines;
      }
      return lines.length ? lines : _kwPageLines();
    } finally {
      if (overlay) overlay.style.visibility = previousVisibility || '';
      window.scrollTo(0, 0);
    }
  }

  async function _collectKeywordOverviewDetails() {
    _showPdfProgress('Loading keyword widgets...');
    await _loadPageWidgetsForPdf();
    _showPdfProgress('Loading SERP analysis...');
    const lines = await _waitForKeywordSerpLines();
    const serpRows = _kwSerpRows(lines);
    const phrase = (new URLSearchParams(window.location.search).get('q') || '').trim();
    const kdLine = _kwValueAfter(lines, 'Keyword Difficulty');
    const kdNote = (function () {
      const idx = lines.findIndex(function (line) { return line.toLowerCase() === 'keyword difficulty'; });
      return idx >= 0 ? (lines[idx + 2] || '') : '';
    })();
    const kdExplain = (function () {
      const idx = lines.findIndex(function (line) { return line.toLowerCase() === 'keyword difficulty'; });
      const note = idx >= 0 ? (lines[idx + 3] || '') : '';
      return /^this keyword will demand/i.test(note) ? note : '';
    })();
    function ideaTotals(sectionLines) {
      const count = sectionLines[0] && /^\d/.test(sectionLines[0]) ? sectionLines[0] : '';
      const totalIdx = sectionLines.findIndex(function (line) { return /^total volume:?$/i.test(line); });
      const total = totalIdx >= 0 ? (sectionLines[totalIdx + 1] || '') : '';
      return { count: count, total: total };
    }
    const variationLines = _kwSection(lines, 'Keyword Variations', ['Questions', 'Keyword Strategy', 'SERP Analysis']);
    const questionLines = _kwSection(lines, 'Questions', ['Keyword Strategy', 'SERP Analysis']);
    const variationTotals = ideaTotals(variationLines);
    const questionTotals = ideaTotals(questionLines);
    const strategyLines = _kwSection(lines, 'Keyword Strategy', ['View all clusters', 'SERP Analysis']);
    const strategy = [];
    for (let i = 0; i < strategyLines.length; i++) {
      const topic = strategyLines[i];
      if (!topic || /^get topics/i.test(topic) || /^intents:/i.test(topic) || /^view all/i.test(topic)) continue;
      const next = strategyLines[i + 1] || '';
      if (/^intents:/i.test(next)) {
        strategy.push([topic, next.replace(/^Intents:\s*/i, '')]);
        i += 1;
      } else {
        strategy.push([topic, '']);
      }
    }
    const serpSummaryIdx = lines.findIndex(function (line) { return line.toLowerCase() === 'average top 10'; });
    return {
      phrase: phrase,
      volume: _kwValueAfter(lines, 'Volume'),
      kd: kdLine,
      kdNote: /^(hard|medium|easy|very hard|very easy)$/i.test(kdNote) ? kdNote : '',
      kdExplain: kdExplain,
      variationCount: variationTotals.count,
      variationTotal: variationTotals.total,
      questionCount: questionTotals.count,
      questionTotal: questionTotals.total,
      globalVolume: _kwValueAfter(lines, 'Global Volume'),
      intent: _kwValueAfter(lines, 'Intent'),
      cpc: _kwValueAfter(lines, 'CPC'),
      density: _kwValueAfter(lines, 'Competitive Density'),
      pla: _kwValueAfter(lines, 'PLA'),
      ads: _kwValueAfter(lines, 'Ads'),
      countries: _kwCountryRows(lines),
      variations: _kwKeywordRows(variationLines),
      questions: _kwKeywordRows(questionLines),
      strategy: strategy,
      serpAverage: serpSummaryIdx >= 0 ? [lines[serpSummaryIdx + 1] || '', lines[serpSummaryIdx + 2] || '', lines[serpSummaryIdx + 3] || ''] : [],
      serpFeatures: _kwValueAfter(lines, 'SERP Features'),
      serpMode: _kwSerpMode(lines),
      serpResults: _kwValueAfter(lines, 'Results'),
      serp: serpRows
    };
  }

  function _renderKeywordDetailsPdf(details) {
    const { jsPDF } = window.jspdf;
    const pdf = new jsPDF({ orientation: 'l', unit: 'mm', format: 'a4' });
    const pageW = pdf.internal.pageSize.getWidth();
    let y = 16;
    function ensure(space) {
      if (y + space < 190) return;
      pdf.addPage();
      y = 16;
    }
    function heading(text) {
      ensure(12);
      pdf.setFont('helvetica', 'bold');
      pdf.setFontSize(12);
      pdf.setTextColor(76, 0, 199);
      pdf.text(text, 14, y);
      y += 7;
    }
    function line(text) {
      ensure(7);
      pdf.setFont('helvetica', 'normal');
      pdf.setFontSize(10);
      pdf.setTextColor(30, 30, 30);
      const wrapped = pdf.splitTextToSize(String(text || ''), pageW - 28);
      pdf.text(wrapped, 14, y);
      y += wrapped.length * 5 + 1;
    }
    function table(head, rows, columnStyles, fontSize) {
      if (!rows || !rows.length) return;
      ensure(18);
      const size = fontSize || 8;
      pdf.autoTable({
        startY: y,
        head: [head],
        body: rows,
        theme: 'striped',
        headStyles: { fillColor: [76, 0, 199], textColor: 255, fontStyle: 'bold', fontSize: size, overflow: 'linebreak' },
        styles: { fontSize: size, cellPadding: 1.4, overflow: 'linebreak', valign: 'middle' },
        columnStyles: columnStyles || {},
        margin: { left: 10, right: 10 }
      });
      y = pdf.lastAutoTable.finalY + 8;
    }

    pdf.setFillColor(76, 0, 199);
    pdf.rect(0, 0, pageW, 18, 'F');
    pdf.setTextColor(255, 255, 255);
    pdf.setFont('helvetica', 'bold');
    pdf.setFontSize(13);
    pdf.text('Keyword Overview details', 14, 11);
    y = 28;
    line('Keyword: ' + (details.phrase || ''));
    line('Database: ' + ((new URLSearchParams(window.location.search).get('db') || 'us').toUpperCase()) + ' | Device: Desktop');
    heading('Keyword summary');
    table(['Metric', 'Value'], [
      ['Volume', details.volume || 'n/a'],
      ['Keyword Difficulty', (details.kd || 'n/a') + (details.kdNote ? ' ' + details.kdNote : '')],
      ['Global Volume', details.globalVolume || 'n/a'],
      ['Intent', details.intent || 'n/a'],
      ['CPC', details.cpc || 'n/a'],
      ['Competitive Density', details.density || 'n/a'],
      ['PLA', details.pla || 'n/a'],
      ['Ads', details.ads || 'n/a']
    ]);
    if (details.kdExplain) line(details.kdExplain);
    heading('Global Volume by country');
    table(['Code', 'Country', 'Volume'], details.countries);
    heading('Keyword Variations');
    if (details.variationCount || details.variationTotal) {
      line((details.variationCount || '') + (details.variationTotal ? '  Total Volume: ' + details.variationTotal : ''));
    }
    table(['Keyword', 'Volume', 'KD %'], details.variations);
    heading('Questions');
    if (details.questionCount || details.questionTotal) {
      line((details.questionCount || '') + (details.questionTotal ? '  Total Volume: ' + details.questionTotal : ''));
    }
    table(['Keyword', 'Volume', 'KD %'], details.questions);
    heading('Keyword Strategy');
    table(['Topic', 'Intents'], details.strategy);
    heading('SERP Analysis');
    if (details.serpResults) line('Results: ' + details.serpResults);
    if (details.serpMode === 'domain' && details.serpAverage && details.serpAverage[0]) {
      line('Average Top 10 — Domain AS ' + details.serpAverage[0] + ', Backlinks ' + details.serpAverage[1] + ', Search Traffic ' + details.serpAverage[2]);
    }
    if (details.serpFeatures) line('SERP Features: ' + details.serpFeatures);
    const serpBody = (details.serp || []).map(function (row) {
      if (row.kind === 'feature') {
        const blank = details.serpMode === 'domain' ? ['', row.label, '', '', '', '', ''] : ['', row.label, '', '', '', '', '', ''];
        return blank;
      }
      const cells = (row.cells || row).slice();
      if (details.serpMode === 'domain') cells[2] = _pdfBreakableUrl(cells[2]);
      else cells[1] = _pdfBreakableUrl(cells[1]);
      return cells;
    });
    if (details.serpMode === 'domain') {
      table(['Pos', 'Domain', 'URL', 'Domain AS', 'Backlinks', 'Search Traffic', 'Features'], serpBody, {
        0: { cellWidth: 12, halign: 'center' },
        1: { cellWidth: 36 },
        2: { cellWidth: 118 },
        3: { cellWidth: 20, halign: 'right' },
        4: { cellWidth: 24, halign: 'right' },
        5: { cellWidth: 28, halign: 'right' },
        6: { cellWidth: 28 }
      }, 7);
    } else {
      table(['Pos', 'URL', 'Page AS', 'Ref. Domains', 'Backlinks', 'Search Traffic', 'URL Keywords', 'Features'], serpBody, {
        0: { cellWidth: 12, halign: 'center' },
        1: { cellWidth: 128 },
        2: { cellWidth: 16, halign: 'right' },
        3: { cellWidth: 22, halign: 'right' },
        4: { cellWidth: 22, halign: 'right' },
        5: { cellWidth: 26, halign: 'right' },
        6: { cellWidth: 24, halign: 'right' },
        7: { cellWidth: 26 }
      }, 7);
    }
    return pdf.output('arraybuffer');
  }

  async function _appendKeywordOverviewDetails(officialBlob) {
    _showPdfProgress('Collecting keyword details...');
    const details = await _collectKeywordOverviewDetails();
    if (!details.volume || !details.kd || !details.globalVolume) {
      throw new Error('Keyword details were not loaded on the page');
    }
    if (!details.serp || !details.serp.some(function (row) { return row.kind === 'result' || (Array.isArray(row) && row[0]); })) {
      throw new Error('SERP analysis was not loaded on the page');
    }
    await _loadScript('https://cdnjs.cloudflare.com/ajax/libs/jspdf/2.5.1/jspdf.umd.min.js');
    await _loadScript('https://cdnjs.cloudflare.com/ajax/libs/jspdf-autotable/3.8.2/jspdf.plugin.autotable.min.js');
    await _loadScript('https://cdnjs.cloudflare.com/ajax/libs/pdf-lib/1.17.1/pdf-lib.min.js');
    _showPdfProgress('Rendering keyword details...');
    const extraBytes = _renderKeywordDetailsPdf(details);
    _showPdfProgress('Merging keyword details...');
    const merged = await window.PDFLib.PDFDocument.create();
    const officialDoc = await window.PDFLib.PDFDocument.load(await officialBlob.arrayBuffer());
    const detailsDoc = await window.PDFLib.PDFDocument.load(extraBytes);
    const detailPages = await merged.copyPages(detailsDoc, detailsDoc.getPageIndices());
    detailPages.forEach(function (page) { merged.addPage(page); });
    const officialPages = await merged.copyPages(officialDoc, officialDoc.getPageIndices());
    officialPages.forEach(function (page) { merged.addPage(page); });
    const bytes = await merged.save();
    return new Blob([bytes], { type: 'application/pdf' });
  }

  async function _exportOfficialGraphqlPdf(config) {
    window._semrushAllowOfficialPdf = true;
    try {
      _showPdfProgress('Generating official Semrush PDF...');
      const meta = _reportMeta();
      const resolved = config || await _resolveOfficialExportConfig();
      if (!resolved || !resolved.templateType || !resolved.templateParameters) {
        throw new Error('Official PDF settings were not found on this page');
      }
      const templateParameters = resolved.templateParameters;
      const templateType = resolved.templateType;
      let report = await _findMatchingOfficialReport(templateType, templateParameters);
      if (!report) {
        _showPdfProgress('Creating official report...');
        try {
          report = await _createOfficialLiteOrder(templateType, templateParameters);
        } catch (createErr) {
          const msg = String((createErr && createErr.message) || createErr || '');
          if (!/limit|forbidden|frozen/i.test(msg)) throw createErr;
          await _ensureOfficialReportSlot();
          report = await _createOfficialLiteOrder(templateType, templateParameters);
        }
      }
      _showPdfProgress('Building detailed PDF...');
      let pdfPath = await _generateOfficialPdfPath(report.id);
      _showPdfProgress('Downloading PDF...');
      const filename = _officialPdfFilename(pdfPath, meta);
      if (_isKeywordGapPage()) {
        let resp = await originalFetch(_absoluteProxyUrl(pdfPath), { credentials: 'include' });
        if (!resp.ok) throw new Error('PDF download failed (HTTP ' + resp.status + ')');
        let blob = await resp.blob();
        const targets = _officialReportTargets(templateParameters);
        const officialText = (await _officialPdfPageTexts(blob)).join(' ').toLowerCase();
        if (targets.length && !targets.every(function (target) { return officialText.indexOf(target) !== -1; })) {
          _showPdfProgress('Creating official report...');
          report = await _createOfficialLiteOrder(templateType, templateParameters);
          pdfPath = await _generateOfficialPdfPath(report.id);
          resp = await originalFetch(_absoluteProxyUrl(pdfPath), { credentials: 'include' });
          if (!resp.ok) throw new Error('PDF download failed (HTTP ' + resp.status + ')');
          blob = await resp.blob();
          const freshText = (await _officialPdfPageTexts(blob)).join(' ').toLowerCase();
          if (!targets.every(function (target) { return freshText.indexOf(target) !== -1; })) {
            throw new Error('Official Keyword Gap PDF did not match the domains on this page');
          }
        }
        _showPdfProgress('Adding Keyword Gap details...');
        blob = await _appendKeywordGapDetails(blob);
        _downloadBlob(blob, _officialPdfFilename(pdfPath, meta));
      } else {
        await _downloadFromUrl(pdfPath, filename);
      }
    } finally {
      window._semrushAllowOfficialPdf = false;
    }
  }

  async function _exportPdf() {
    if (window._semrushPdfExportRunning) return;
    window._semrushPdfExportRunning = true;
    window._semrushPdfExportStartedAt = Date.now();
    window._semrushAllowOfficialPdf = true;
    let officialError = null;
    let resolvedOfficial = false;
    try {
      _showPdfProgress('Reading official PDF settings...');
      const config = await _resolveOfficialExportConfig();
      if (config && config.templateType && config.templateParameters) {
        resolvedOfficial = true;
        await _exportOfficialGraphqlPdf(config);
        window._semrushLastExportIntent = null;
        _hidePdfProgress();
        window._semrushPdfExportRunning = false;
        return;
      }
    } catch (err) {
      officialError = err;
      console.warn('[PDF] Official export failed', err);
    } finally {
      window._semrushAllowOfficialPdf = false;
    }
    try {
      if (_isKeywordOverviewDetailsPage()) {
        try {
          _showPdfProgress('Building keyword details PDF...');
          await _loadScript('https://cdnjs.cloudflare.com/ajax/libs/jspdf/2.5.1/jspdf.umd.min.js');
          await _loadScript('https://cdnjs.cloudflare.com/ajax/libs/jspdf-autotable/3.8.2/jspdf.plugin.autotable.min.js');
          const details = await _collectKeywordOverviewDetails();
          if (!details.volume || !details.kd || !details.globalVolume || !details.serp || !details.serp.some(function (row) { return row.kind === 'result'; })) {
            throw new Error('Keyword details were not loaded on the page');
          }
          const bytes = _renderKeywordDetailsPdf(details);
          const phrase = (details.phrase || 'keyword').replace(/[^\w.-]+/g, '-');
          _downloadBlob(new Blob([bytes], { type: 'application/pdf' }), phrase + '-Keyword-Overview-report.pdf');
          _hidePdfProgress();
          return;
        } catch (detailErr) {
          officialError = officialError || detailErr;
          _hidePdfProgress();
          alert('PDF export failed: ' + ((detailErr && detailErr.message) || officialError || 'Keyword details were not loaded on the page'));
          return;
        }
      }
      if (officialError && _isKeywordGapPage()) {
        _hidePdfProgress();
        alert('PDF export failed: ' + ((officialError && officialError.message) || officialError));
        return;
      }
      if (resolvedOfficial || officialError || _nativePdfExportButtons().length) {
        window._semrushPdfExportRunning = false;
        try {
          return await _exportLocalPdf();
        } catch (localErr) {
          _hidePdfProgress();
          alert('Official PDF export failed: ' + ((officialError && officialError.message) || officialError || (localErr && localErr.message) || 'Could not read the official PDF settings on this page'));
          return;
        }
      }
      window._semrushPdfExportRunning = false;
      return await _exportLocalPdf();
    } finally {
      window._semrushPdfExportRunning = false;
    }
  }

  function _showExportPanel(c, name) {
    ['format', 'scope', 'multi'].forEach((p) => {
      const el = c.querySelector('[data-export-panel="' + p + '"]');
      if (el) el.style.display = p === name ? 'block' : 'none';
    });
  }

  function _placeExportPanel(c, anchorEl) {
    const margin = 8;
    const maxW = Math.max(220, window.innerWidth - margin * 2);
    c.style.display = 'block';
    c.style.boxSizing = 'border-box';
    c.style.width = Math.min(320, maxW) + 'px';
    c.style.maxWidth = maxW + 'px';
    c.style.maxHeight = (window.innerHeight - margin * 2) + 'px';
    c.style.overflow = 'auto';
    if (anchorEl && anchorEl.getBoundingClientRect) {
      const r = anchorEl.getBoundingClientRect();
      c.style.transform = 'none';
      c.style.top = Math.max(margin, r.bottom + 8) + 'px';
      c.style.left = Math.max(margin, r.right - 320) + 'px';
      let box = c.getBoundingClientRect();
      if (box.right > window.innerWidth - margin) {
        c.style.left = Math.max(margin, window.innerWidth - box.width - margin) + 'px';
      }
      if (box.left < margin) c.style.left = margin + 'px';
      box = c.getBoundingClientRect();
      if (box.bottom > window.innerHeight - margin) {
        const above = r.top - box.height - 8;
        c.style.top = (above >= margin ? above : Math.max(margin, window.innerHeight - box.height - margin)) + 'px';
      }
    } else {
      c.style.top = '50%';
      c.style.left = '50%';
      c.style.transform = 'translate(-50%,-50%)';
    }
  }

  function _uiFormatPicker(anchorEl) {
    let c = document.getElementById('semrush-export-container');
    if (c) {
      _placeExportPanel(c, anchorEl);
      const scopeTitle = document.getElementById('semrush-export-scope-title');
      if (scopeTitle && window._exportFormat) {
        scopeTitle.textContent = (window._exportFormat === 'xlsx' ? 'Excel' : 'CSV') + ' — choose scope';
      }
      _showExportPanel(c, 'format');
      window._exportFormat = null;
      const st = document.getElementById('semrush-export-status');
      if (st) st.textContent = '';
      c.style.display = 'block';
      return;
    }
    c = document.createElement('div');
      c.id = 'semrush-export-container';
      c.style.cssText = 'position:fixed;z-index:9999999;background:#fff;padding:16px 18px;border-radius:10px;box-shadow:0 8px 32px rgba(0,0,0,.2);font-family:-apple-system,BlinkMacSystemFont,Segoe UI,Roboto,sans-serif;width:320px;max-width:calc(100vw - 16px);box-sizing:border-box;color:#111;border:1px solid #e0e0e0;overflow:auto;';
      document.body.appendChild(c);

      const closeBtn = document.createElement('div');
      closeBtn.innerHTML = '&times;';
      closeBtn.style.cssText = 'cursor:pointer;font-size:20px;color:#888;text-align:right;margin:-2px 0 6px;line-height:1;';
      closeBtn.onclick = () => { c.style.display = 'none'; };

      const status = document.createElement('div');
      status.id = 'semrush-export-status';
      status.style.cssText = 'font-size:12px;color:#666;text-align:center;margin-bottom:8px;min-height:14px;';

      const btnBase = 'width:100%;padding:11px;border-radius:7px;font-size:14px;font-weight:600;cursor:pointer;margin-bottom:8px;border:1px solid #ccc;';

      /* --- Step 1: Format --- */
      const formatPanel = document.createElement('div');
      formatPanel.setAttribute('data-export-panel', 'format');
      const fmtTitle = document.createElement('div');
      fmtTitle.textContent = 'Export format';
      fmtTitle.style.cssText = 'font-size:14px;font-weight:700;margin-bottom:10px;text-align:center;';
      const excelBtn = document.createElement('button');
      excelBtn.textContent = 'Excel (.xlsx)';
      excelBtn.style.cssText = btnBase + 'background:#4c00c7;color:#fff;border-color:#4c00c7;';
      excelBtn.onclick = () => {
        window._exportFormat = 'xlsx';
        scopeTitle.textContent = 'Excel — choose scope';
        _showExportPanel(c, 'scope');
        status.textContent = '';
      };
      const csvBtn = document.createElement('button');
      csvBtn.textContent = 'CSV';
      csvBtn.style.cssText = btnBase + 'background:#111;color:#fff;border-color:#111;';
      csvBtn.onclick = () => {
        window._exportFormat = 'csv';
        scopeTitle.textContent = 'CSV — choose scope';
        _showExportPanel(c, 'scope');
        status.textContent = '';
      };
      formatPanel.append(fmtTitle, excelBtn, csvBtn);

      /* --- Step 2: Scope --- */
      const scopePanel = document.createElement('div');
      scopePanel.setAttribute('data-export-panel', 'scope');
      scopePanel.style.display = 'none';
      const scopeTitle = document.createElement('div');
      scopeTitle.id = 'semrush-export-scope-title';
      scopeTitle.style.cssText = 'font-size:14px;font-weight:700;margin-bottom:10px;text-align:center;';
      const currentBtn = document.createElement('button');
      currentBtn.textContent = 'Current Page';
      currentBtn.style.cssText = btnBase + 'background:#111;color:#fff;border-color:#111;';
      currentBtn.onclick = async () => {
        status.textContent = 'Exporting current page...';
        await _expOne();
        status.textContent = '';
      };
      const multiBtn = document.createElement('button');
      multiBtn.textContent = 'Multiple Pages';
      multiBtn.style.cssText = btnBase + 'background:#4c00c7;color:#fff;border-color:#4c00c7;';
      multiBtn.onclick = () => {
        _showExportPanel(c, 'multi');
        status.textContent = '';
      };
      const backFmt = document.createElement('button');
      backFmt.textContent = '← Back';
      backFmt.style.cssText = btnBase + 'background:#fff;color:#555;';
      backFmt.onclick = () => _showExportPanel(c, 'format');
      scopePanel.append(scopeTitle, currentBtn, multiBtn, backFmt);

      /* --- Step 3: Multiple pages --- */
      const multiPanel = document.createElement('div');
      multiPanel.setAttribute('data-export-panel', 'multi');
      multiPanel.style.display = 'none';
      multiPanel.setAttribute('data-export-advanced-built', '1');

      const multiTitle = document.createElement('div');
      multiTitle.textContent = 'Multiple pages (parallel)';
      multiTitle.style.cssText = 'font-size:14px;font-weight:700;margin-bottom:8px;text-align:center;';
      const multiHint = document.createElement('div');
      multiHint.textContent = '15 workers run in parallel — as one page finishes, the next starts immediately.';
      multiHint.style.cssText = 'font-size:11px;color:#666;text-align:center;margin-bottom:10px;line-height:1.4;';

      const row = document.createElement('div');
      row.style.cssText = 'display:flex;gap:8px;margin-bottom:10px;align-items:center;justify-content:center;';
      const inp = document.createElement('input');
      inp.id = 'pg';
      inp.type = 'number';
      inp.value = 10;
      inp.min = 1;
      inp.max = 500;
      inp.style.cssText = 'width:70px;padding:8px;border-radius:6px;border:1px solid #ccc;font-size:14px;';
      const sp = document.createElement('span');
      sp.textContent = 'pages';
      sp.style.cssText = 'font-size:13px;color:#555;';
      row.append(inp, sp);

      const startBtn = document.createElement('button');
      startBtn.id = 'btn-exp-multi';
      startBtn.textContent = '⚡ Start Parallel Export';
      startBtn.style.cssText = btnBase + 'background:#4c00c7;color:#fff;border-color:#4c00c7;margin-bottom:6px;';
      startBtn.onclick = _startHybridExport;

      const stopBtn = document.createElement('button');
      stopBtn.id = 'btn-stop-exp';
      stopBtn.textContent = 'Stop & Save';
      stopBtn.style.cssText = btnBase + 'background:#fff;color:#c00;border-color:#c00;display:none;';
      stopBtn.onclick = () => { window._stopRequested = true; };

      const pr = document.createElement('div');
      pr.id = 'pr';
      pr.style.cssText = 'display:none;margin-top:6px;';
      const pt = document.createElement('div');
      pt.id = 'pt';
      pt.style.cssText = 'font-size:11px;color:#444;margin-bottom:5px;text-align:center;font-weight:600;';
      const pw = document.createElement('div');
      pw.style.cssText = 'height:5px;background:#e8e8e8;border-radius:4px;overflow:hidden;';
      const pb = document.createElement('div');
      pb.id = 'pb';
      pb.style.cssText = 'height:100%;width:0%;background:#4c00c7;transition:width .25s;';
      pw.appendChild(pb);
      pr.append(pt, pw);

      const backScope = document.createElement('button');
      backScope.textContent = '← Back';
      backScope.style.cssText = btnBase + 'background:#fff;color:#555;margin-top:4px;';
      backScope.onclick = () => _showExportPanel(c, 'scope');

      multiPanel.append(multiTitle, multiHint, row, startBtn, stopBtn, pr, backScope);
      c.append(closeBtn, status, formatPanel, scopePanel, multiPanel);

    _placeExportPanel(c, anchorEl);

    const scopeTitleEl = document.getElementById('semrush-export-scope-title');
    if (scopeTitleEl && window._exportFormat) {
      scopeTitleEl.textContent = (window._exportFormat === 'xlsx' ? 'Excel' : 'CSV') + ' — choose scope';
    }
    _showExportPanel(c, 'format');
    document.getElementById('semrush-export-status').textContent = '';
    c.style.display = 'block';
  }

  function getPageUrl(url, pageNum, pageSize) {
      let newUrl = url;
      
      // Auto-inject pagination parameters if they are completely missing in the captured URL
      if (!newUrl.includes('offset=') && !newUrl.includes('page=') && !newUrl.includes('pageIndex=') && !newUrl.includes('p=') && !newUrl.includes('from=')) {
          let rowsCount = document.querySelectorAll('[role="row"], tbody tr, tr, .sa-table__row, .srf-table__row, .ch-table__row').length - 1;
          let limit = (rowsCount > 60) ? 100 : 50;
          if (newUrl.includes('?')) {
              newUrl += '&offset=0&limit=' + limit;
          } else {
              newUrl += '?offset=0&limit=' + limit;
          }
          pageSize = limit;
      }
      
      // Extract pageSize if it exists in the URL
      let sizeMatch = newUrl.match(/(?:pageSize|limit|count)=(\d+)/);
      if (sizeMatch) {
          pageSize = parseInt(sizeMatch[1]);
      }
      
      // 1. If it has pageIndex (0-indexed)
      if (newUrl.includes('pageIndex=')) {
          newUrl = newUrl.replace(/pageIndex=\d+/, 'pageIndex=' + (pageNum - 1));
      }
      // 2. Semrush backlinks webapi2 uses display_page (0-indexed)
      else if (newUrl.includes('display_page=')) {
          newUrl = newUrl.replace(/display_page=\d+/, 'display_page=' + (pageNum - 1));
      }
      // 3. If it has page (1-indexed)
      else if (newUrl.includes('page=')) {
          newUrl = newUrl.replace(/page=\d+/, 'page=' + pageNum);
      }
      // 4. If it has p (1-indexed)
      else if (newUrl.includes('p=')) {
          newUrl = newUrl.replace(/p=\d+/, 'p=' + pageNum);
      }
      // 5. If it has offset
      else if (newUrl.includes('offset=')) {
          let offset = (pageNum - 1) * pageSize;
          newUrl = newUrl.replace(/offset=\d+/, 'offset=' + offset);
      }
      // 6. If it has from
      else if (newUrl.includes('from=')) {
          let offset = (pageNum - 1) * pageSize;
          newUrl = newUrl.replace(/from=\d+/, 'from=' + offset);
      }
      return newUrl;
  }

  function _isPositionsRpcMethod(method) {
    const m = String(method || '').toLowerCase();
    return m.includes('positions') && !m.includes('total');
  }

  function _prepareRpcPageBody(bodyStr, pageNum, pageSize) {
    if (typeof bodyStr !== 'string' || !bodyStr.trim()) return bodyStr;
    try {
      let parsed = JSON.parse(bodyStr);
      if (Array.isArray(parsed)) {
        const picked = parsed.find((item) => _isPositionsRpcMethod(item && item.method));
        if (picked) parsed = JSON.parse(JSON.stringify(picked));
        else parsed = JSON.parse(JSON.stringify(parsed[0]));
      }
      const updateParams = (obj) => {
        if (!obj || typeof obj !== 'object') return;
        if (Array.isArray(obj)) {
          obj.forEach((item) => updateParams(item));
          return;
        }
        if ('page' in obj) obj.page = pageNum;
        if ('pageIndex' in obj) obj.pageIndex = pageNum - 1;
        if ('offset' in obj) obj.offset = (pageNum - 1) * pageSize;
        if ('from' in obj) obj.from = (pageNum - 1) * pageSize;
        if ('display_page' in obj) obj.display_page = pageNum - 1;
        if ('pageSize' in obj) obj.pageSize = pageSize;
        Object.keys(obj).forEach((key) => {
          if (obj[key] && typeof obj[key] === 'object') updateParams(obj[key]);
        });
      };
      updateParams(parsed);
      return JSON.stringify(parsed);
    } catch (e) {
      return getPageBody(bodyStr, pageNum, pageSize);
    }
  }

  function getPageBody(bodyStr, pageNum, pageSize) {
      if (typeof bodyStr !== 'string') return bodyStr;
      try {
          let json = JSON.parse(bodyStr);
          let updated = false;
          
          const updateParams = (obj) => {
              if (!obj || typeof obj !== 'object') return;
              if (Array.isArray(obj)) {
                  obj.forEach(item => updateParams(item));
                  return;
              }
              
              if ('display_page' in obj) {
                  obj.display_page = pageNum - 1;
                  updated = true;
              }
              if ('offset' in obj) {
                  obj.offset = (pageNum - 1) * pageSize;
                  updated = true;
              }
              if ('pageIndex' in obj) {
                  obj.pageIndex = pageNum - 1;
                  updated = true;
              }
              if ('page' in obj) {
                  obj.page = pageNum;
                  updated = true;
              }
              if ('pageSize' in obj) {
                  obj.pageSize = pageSize;
                  updated = true;
              }
              if ('from' in obj) {
                  obj.from = (pageNum - 1) * pageSize;
                  updated = true;
              }
              
              for (let k in obj) {
                  if (obj[k] && typeof obj[k] === 'object') {
                      updateParams(obj[k]);
                  }
              }
          };
          
          updateParams(json);
          if (updated) {
              return JSON.stringify(json);
          }
      } catch(e) {}
      return bodyStr;
  }

  function jsonToCsv(jsonObj) {
      let arr = null;
      
      // Auto-unwrap JSON-RPC results array inside the first object if wrapped
      if (Array.isArray(jsonObj) && jsonObj.length === 1 && jsonObj[0] && typeof jsonObj[0] === 'object' && jsonObj[0].result) {
          jsonObj = jsonObj[0].result;
      }
      
      // Auto-unwrap standard JSON-RPC object
      if (jsonObj && typeof jsonObj === 'object' && !Array.isArray(jsonObj) && jsonObj.result) {
          jsonObj = jsonObj.result;
      }
      
      if (Array.isArray(jsonObj)) {
          arr = jsonObj;
      } else if (jsonObj && typeof jsonObj === 'object') {
          const preferredKeys = ['backlinks', 'refdomains', 'data', 'rows', 'items', 'result', 'list'];
          for (let i = 0; i < preferredKeys.length; i++) {
              const key = preferredKeys[i];
              if (Array.isArray(jsonObj[key]) && jsonObj[key].length) {
                  arr = jsonObj[key];
                  break;
              }
          }
          // Search keys for arrays
          if (!arr) for (let key in jsonObj) {
              if (Array.isArray(jsonObj[key])) {
                  arr = jsonObj[key];
                  break;
              }
          }
          if (!arr) {
              // Deeper search (one level)
              for (let key in jsonObj) {
                  if (jsonObj[key] && typeof jsonObj[key] === 'object') {
                      for (let subKey in jsonObj[key]) {
                          if (Array.isArray(jsonObj[key][subKey])) {
                              arr = jsonObj[key][subKey];
                              break;
                          }
                      }
                  }
                  if (arr) break;
              }
          }
      }
      
      if (!arr || arr.length === 0) return null;
      
      let keys = [];
      arr.forEach(item => {
          if (item && typeof item === 'object') {
              Object.keys(item).forEach(k => {
                  if (!keys.includes(k)) keys.push(k);
              });
          }
      });
      
      if (keys.length === 0) return null;
      
      let headers = keys;
      let rows = arr.map(item => {
          return keys.map(k => {
              let val = item[k];
              if (val === null || val === undefined) return '';
              if (typeof val === 'object') return JSON.stringify(val);
              return String(val);
          });
      });
      
      return { headers, rows };
  }

  async function _fetchExportPage(req, pageIdx) {
    const fetchUrl = _absoluteProxyUrl(req.url);
    const fetchInit = _sanitizeFetchInit(req.init || {}, req.method);
    try {
      if (req.rpcTemplate) {
        fetchInit.body = await _buildRpcPageBody(req.rpcTemplate, pageIdx, req.pageSize || 100);
      }
      const r = await fetch(fetchUrl, fetchInit);
      if (r.type === 'opaque' || r.status === 0) {
        throw new Error('Network blocked (status 0). Retrying with clean request headers.');
      }
      if (!r.ok) throw new Error(`HTTP ${r.status}`);
      const text = await r.text();
      if (!text.trim()) throw new Error('Empty response received from API');
      const parsed = JSON.parse(text);
      if (parsed && typeof parsed === 'object' && parsed.error) {
        throw new Error(parsed.error.message || 'RPC export error');
      }
      if (parsed && typeof parsed === 'object' && parsed.status && String(parsed.status).toLowerCase().includes('error')) {
        throw new Error(String(parsed.status));
      }
      console.log(`[API Export] Page ${pageIdx} fetched successfully.`);
      return parsed;
    } catch (err) {
      if (err instanceof SyntaxError) {
        console.error(`[API Export] Page ${pageIdx} parse error`);
        throw new Error('Response was not valid JSON.');
      }
      console.error(`[API Export] Page ${pageIdx} request failed (${fetchUrl}):`, err);
      return { __isFailedExportPage: true, pageIndex: pageIdx, errorMsg: err.message };
    }
  }

  async function fetchInBatches(requests, workerCount, onProgress) {
    const results = new Array(requests.length);
    let nextIndex = 0;
    let completed = 0;

    async function worker() {
      while (nextIndex < requests.length) {
        if (window._stopRequested) break;
        const idx = nextIndex++;
        const pageIdx = idx + 1;
        results[idx] = await _fetchExportPage(requests[idx], pageIdx);
        completed++;
        if (onProgress) onProgress(completed, requests.length);
      }
    }

    const poolSize = Math.max(1, Math.min(workerCount, requests.length));
    await Promise.all(Array.from({ length: poolSize }, () => worker()));
    return results;
  }

  function proxyUrl(url) {
      if (typeof url !== 'string') return url;
      let u = url.trim();
      if (u.startsWith('https://static.semrush.com')) {
          return u.replace('https://static.semrush.com', window.location.origin + '/static-proxy');
      }
      if (u.startsWith('http://static.semrush.com')) {
          return u.replace('http://static.semrush.com', window.location.origin + '/static-proxy');
      }
      if (u.startsWith('https://secure.semrush.com')) {
          return u.replace('https://secure.semrush.com', window.location.origin + '/secure-proxy');
      }
      if (u.startsWith('http://secure.semrush.com')) {
          return u.replace('http://secure.semrush.com', window.location.origin + '/secure-proxy');
      }
      if (u.startsWith('https://www.semrush.com')) {
          return u.replace('https://www.semrush.com', window.location.origin);
      }
      if (u.startsWith('http://www.semrush.com')) {
          return u.replace('http://www.semrush.com', window.location.origin);
      }
      if (u.startsWith('//www.semrush.com')) {
          return window.location.protocol + u.replace('//www.semrush.com', '//' + window.location.host);
      }
      return u;
  }

  function isCapturedRequestRelevant() {
      if (!window._lastTableApiRequest) return false;
      const path = window.location.pathname.toLowerCase();
      const url = String(window._lastTableApiRequest.url || '').toLowerCase();
      const body = String(window._lastTableApiRequest.body || (window._lastTableApiRequest.init && window._lastTableApiRequest.init.body) || '').toLowerCase();
      
      if (path.includes('/refdomains') && (url.includes('refdomains') || url.includes('referring') || url.includes('webapi2'))) return true;
      if (path.includes('/backlinks') && (url.includes('backlinks') || url.includes('backlink') || url.includes('webapi2'))) return true;
      if ((path.includes('/adwords') || path.includes('/paid')) && url.includes('/rpc')) {
          return body.includes('adwords.positions') || body.includes('adwords.');
      }
      if ((path.includes('/organic/positions') || path.includes('/organic')) && url.includes('/rpc')) {
          return body.includes('organic') || body.includes('positions');
      }
      if (path.includes('/keyword') && (url.includes('keyword') || url.includes('phrase') || url.includes('kw'))) return true;
      if (path.includes('/gap') && url.includes('gap')) return true;
      
      return false;
  }

  function _extractWebapi2Key() {
    if (window._lastTableApiRequest && window._lastTableApiRequest.url) {
      const fromCaptured = String(window._lastTableApiRequest.url).match(/[?&]key=([a-f0-9]{20,})/i);
      if (fromCaptured) return fromCaptured[1];
    }
    try {
      const entries = performance.getEntriesByType('resource');
      for (let i = entries.length - 1; i >= 0; i--) {
        const m = String(entries[i].name || '').match(/[?&]key=([a-f0-9]{20,})/i);
        if (m) return m[1];
      }
    } catch (e) {}
    const html = document.documentElement.innerHTML;
    const inline = html.match(/webapi2[^"'\\s]*[?&]key=([a-f0-9]{20,})/i) || html.match(/"key"\s*:\s*"([a-f0-9]{20,})"/i);
    return inline ? inline[1] : null;
  }

  function tryReconstructRequest() {
      // If there is a captured request, but it belongs to a different tool context, clear it
      if (window._lastTableApiRequest && !isCapturedRequestRelevant()) {
          window._lastTableApiRequest = null;
      }

      if (window._lastTableApiRequest) {
          const capturedUrl = String(window._lastTableApiRequest.url || '');
          if (capturedUrl.includes('/api/backlinks/') && !capturedUrl.includes('webapi2')) {
              window._lastTableApiRequest = null;
          } else {
              return;
          }
      }
      
      let path = window.location.pathname.toLowerCase();
      let searchParams = new URLSearchParams(window.location.search);
      const target = searchParams.get('q') || searchParams.get('domain') || '';
      if (!target) return;

      const key = _extractWebapi2Key();
      if (!key) return;

      const targetType = searchParams.get('searchType') === 'domain' ? 'root_domain' : (searchParams.get('target_type') || 'root_domain');
      
      if (path.includes('/refdomains')) {
          window._lastTableApiRequest = {
              url: `/analytics/backlinks/webapi2/?action=report&key=${key}&type=refdomains&target=${encodeURIComponent(target)}&target_type=${encodeURIComponent(targetType)}&display_page=0&sort_field=domain_ascore&sort_type=desc`,
              init: { method: 'GET' }
          };
          console.log('Auto-reconstructed Referring Domains webapi2 URL:', window._lastTableApiRequest.url);
      }
      else if (path.includes('/backlinks')) {
          window._lastTableApiRequest = {
              url: `/analytics/backlinks/webapi2/?action=report&key=${key}&type=backlinks&target=${encodeURIComponent(target)}&target_type=${encodeURIComponent(targetType)}&display_page=0&sort_field=page_ascore&sort_type=desc`,
              init: { method: 'GET' }
          };
          console.log('Auto-reconstructed Backlinks webapi2 URL:', window._lastTableApiRequest.url);
      }
  }

  async function _expApiParallel() {
      tryReconstructRequest();
      if (!window._lastTableApiRequest || !isCapturedRequestRelevant()) {
          console.warn("No relevant captured table API request.");
          return false;
      }
      
      const p = Math.min(Math.max(+document.getElementById('pg').value || 1, 1), 500);
      const pr = document.getElementById('pr');
      const pb = document.getElementById('pb');
      const pt = document.getElementById('pt');
      if (pr) pr.style.display = 'block';
      if (pb) pb.style.width = '0%';
      if (pt) pt.textContent = `Parallel fetch: 0 / ${p} pages (15 workers)...`;
      
      try {
          let reqInfo = window._lastTableApiRequest;
          const capturedBody = reqInfo.body || (reqInfo.init && reqInfo.init.body) || null;
          let url = proxyUrl(reqInfo.url);
          const method = reqInfo.method || (reqInfo.init && reqInfo.init.method) || 'GET';
          
          let pageSize = 100;
          if (url.includes('display_page=')) {
              pageSize = 100;
          } else {
              let sizeMatch = url.match(/(?:pageSize|limit|count)=(\d+)/);
              if (sizeMatch) {
                  pageSize = parseInt(sizeMatch[1], 10);
              } else if (capturedBody) {
                  try {
                      const bodyObj = JSON.parse(String(capturedBody));
                      const findPageSize = (obj) => {
                          if (!obj || typeof obj !== 'object') return 0;
                          if (typeof obj.pageSize === 'number') return obj.pageSize;
                          if (obj.display && typeof obj.display.pageSize === 'number') return obj.display.pageSize;
                          if (obj.params && obj.params.display && typeof obj.params.display.pageSize === 'number') {
                              return obj.params.display.pageSize;
                          }
                          if (Array.isArray(obj)) {
                              for (let i = 0; i < obj.length; i++) {
                                  const found = findPageSize(obj[i]);
                                  if (found) return found;
                              }
                          } else {
                              for (const key in obj) {
                                  const found = findPageSize(obj[key]);
                                  if (found) return found;
                              }
                          }
                          return 0;
                      };
                      const fromBody = findPageSize(bodyObj);
                      if (fromBody) pageSize = fromBody;
                  } catch (e) {}
              }
              if (pageSize === 100) {
                  let rowsCount = document.querySelectorAll('[role="row"], tbody tr, tr, .sa-table__row, .srf-table__row, .ch-table__row').length - 1;
                  if (rowsCount > 0) pageSize = (rowsCount > 60) ? 100 : 50;
              }
          }
          
          let isPost = String(method).toUpperCase() === 'POST';
          let batchSize = 15;
          const isRpcExport = !!(capturedBody && String(capturedBody).includes('"jsonrpc"'));
          
          let requests = [];
          for (let i = 1; i <= p; i++) {
              let pageUrl = getPageUrl(url, i, pageSize);
              const rawInit = Object.assign({}, reqInfo.init || {});
              if (reqInfo.headers) {
                  rawInit.headers = Object.assign({}, rawInit.headers || {}, reqInfo.headers);
              }
              let pageInit = _sanitizeFetchInit(rawInit, method);
              if (capturedBody && !isRpcExport) {
                  pageInit.body = _prepareRpcPageBody(String(capturedBody), i, pageSize);
              }
              requests.push({
                  url: pageUrl,
                  init: pageInit,
                  method: method,
                  rpcTemplate: isRpcExport ? capturedBody : null,
                  pageSize: pageSize
              });
          }
          
          // Fetch with a 15-worker pool: always 15 in flight, next page starts when any worker frees up
          let results = await fetchInBatches(requests, batchSize, (completed, total) => {
              let percent = Math.round((completed / total) * 100);
              if (pb) pb.style.width = percent + '%';
              if (pt) pt.textContent = `Fetched ${completed} of ${total} pages... (${percent}%)`;
          });
          
          let allRows = [];
          let finalHeaders = [];
          let failedPages = [];
          let errorDetails = "";
          
          results.forEach((jsonObj, index) => {
              const pageNum = index + 1;
              if (!jsonObj) {
                  failedPages.push(pageNum);
                  return;
              }
              if (jsonObj.__isFailedExportPage) {
                  failedPages.push(jsonObj.pageIndex);
                  if (!errorDetails && jsonObj.errorMsg) {
                      errorDetails = jsonObj.errorMsg;
                  }
                  return;
              }
              let csvData = jsonToCsv(jsonObj);
              if (csvData) {
                  if (finalHeaders.length === 0) {
                      finalHeaders = csvData.headers;
                  }
                  allRows.push(...csvData.rows);
              } else {
                  console.warn(`[API Export] Page ${pageNum} parsed JSON but structure was empty/not a table.`);
                  failedPages.push(pageNum);
              }
          });
          
          if (failedPages.length > 0) {
              console.warn(`[API Export] Failed to export pages: ${failedPages.join(', ')}`);
              const errToShow = errorDetails ? ` (${errorDetails})` : "";
              if (pt) pt.innerHTML = `<span style="color:#f59e0b;overflow-wrap:anywhere;">⚠️ API method partially failed${errToShow}. Pages: ${failedPages.join(',')}. Falling back to click...</span>`;
              return false;
          }
          
          if (allRows.length > 0) {
              // Apply official limit of maximum 30,000 rows
              if (allRows.length > 30000) {
                  allRows = allRows.slice(0, 30000);
                  alert("⚠️ Maximum Limit Reached: Export limited to 30,000 rows to ensure optimal performance (Official Semrush Limit).");
              }
              
              if (window._exportFormat === 'xlsx') {
                  await _dl(finalHeaders, allRows, `semrush-api-export-${allRows.length}.xlsx`);
              } else {
                  const cleanHeaders = _plainExportRow(finalHeaders);
                  const cleanRows = allRows.map(_plainExportRow);
                  let csvContent = [
                      cleanHeaders.map(h => `"${h.replace(/"/g, '""')}"`).join(','),
                      ...cleanRows.map(r => r.map(v => `"${String(v).replace(/"/g, '""')}"`).join(','))
                  ].join('\r\n');
                  _dlCsv(csvContent, `semrush-api-export-${allRows.length}.csv`);
              }
              document.getElementById('semrush-export-container').style.display = 'none';
              if (pr) pr.style.display = 'none';
              return true;
          } else {
              console.warn("Parallel Export Error: Could not extract rows from API response JSON.");
              return false;
          }
      } catch (err) {
          console.error("Parallel API Export Error: ", err);
          return false;
      }
  }

  async function _startHybridExport() {
      window._stopRequested = false;
      document.getElementById('btn-exp-multi').style.display = 'none';
      document.getElementById('btn-stop-exp').style.display = 'block';

      // 2. Try the Parallel API Exporter
      const success = await _expApiParallel();
      if (!success) {
          console.warn("Parallel API Export failed or was not captured. Falling back to Simulated Click export...");
          const pt = document.getElementById('pt');
          if (pt && !pt.innerHTML.includes("failed")) {
              pt.textContent = "⚠️ Parallel method failed. Switching to Simulated Click...";
          }
          await new Promise(r => setTimeout(r, 3000)); // Pause so the user is informed
          await _expMulti();
      } else {
          // Parallel succeeded, reset buttons
          document.getElementById('btn-exp-multi').style.display = 'block';
          document.getElementById('btn-stop-exp').style.display = 'none';
      }
  }

  /* ================= SITE AUDIT ISSUES LIST EXPORT ================= */
  function _isSiteAuditIssuesList() {
    return !!document.querySelector('li[data-test-id^="issues-list-item-"]');
  }

  function _expSiteAuditIssues() {
    const SEVERITY = { errors: 'Error', warnings: 'Warning', notices: 'Notice' };
    const headers = ['Severity', 'Issue Title', 'Count', 'Detail URL', 'New Issues', 'New Issues URL'];
    const rows = [];

    document.querySelectorAll('li[data-test-id^="issues-list-item-"]').forEach(item => {
      const severityKey = item.getAttribute('data-test-id').replace('issues-list-item-', '');
      const severity = SEVERITY[severityKey] || severityKey;

      const titleEl = item.querySelector('[data-test-id="issue-title"]');
      if (!titleEl) return;

      const titleLink = titleEl.querySelector('a[href]');
      const countText = titleLink ? titleLink.textContent.trim() : '';
      const count = countText.split(' ')[0];
      const fullTitle = (titleEl.innerText || titleEl.textContent).trim().replace(/\s+/g, ' ');

      let detailUrl = '';
      if (titleLink) {
        const href = titleLink.getAttribute('href');
        detailUrl = href.startsWith('/') ? window.location.origin + href : href;
      }

      const newLink = item.querySelector('[data-test-id="issues-list-item-new-links"]');
      const newCount = newLink ? newLink.textContent.trim().split(' ')[0] : '';
      let newUrl = '';
      if (newLink) {
        const href = newLink.getAttribute('href');
        newUrl = href.startsWith('/') ? window.location.origin + href : href;
      }

      rows.push([severity, fullTitle, count, detailUrl, newCount, newUrl]);
    });

    return { headers, rows };
  }

  /* ================= EXPORT LOGIC ================= */
  const ROW_SEL = '[role="row"], tbody tr, tr, .sa-table__row, .srf-table__row, .ch-table__row, .srf-table__tr, [data-ui-name*="Row"], [data-test-id*="row"], .ReactVirtualized__Table__row';

  function _tbl() {
    const s = [
      '[role="grid"]', '[role="table"]', 'table', '.sa-table', '.srf-table', 
      '[data-ui-name*="Table"]', '[data-test-id*="table"]', '.ReactVirtualized__Table', '.ch-table'
    ];
    for (const k of s) {
      const t = document.querySelectorAll(k);
      if (t.length)
        return [...t].reduce((a, b) => {
          return b.querySelectorAll(ROW_SEL).length > a.querySelectorAll(ROW_SEL).length ? b : a;
        });
    }
    return null;
  }

  const _getValidColumns = t => {
    const allH = [...t.querySelectorAll('[role="columnheader"], thead th, th, .sa-table__header-cell, .srf-table__header-cell, .ch-table__header-cell, .srf-table__th')];
    const topH = allH.filter(el => !allH.some(p => p !== el && p.contains(el)));
    
    const headers = topH.map(x => (x.innerText || x.textContent).trim().replace(/\n+/g, ' '));
    const indices = [];
    headers.forEach((txt, i) => {
      // Keep column if it's not empty, not ILR, not LR, not checkbox
      if (txt && txt !== 'ILR' && txt !== 'LR' && txt !== 'Symbol(SELECT_ALL)') {
        indices.push(i);
      }
    });
    return { topH, headers, indices };
  };

  const _rows = (t, topH, indices) => {
    return [...t.querySelectorAll(ROW_SEL)]
      .filter(r => !r.querySelector('th, [role="columnheader"], .sa-table__header-cell'))
      .map(r => {
        const allC = [...r.querySelectorAll('[role="gridcell"], [role="cell"], td, .sm-table-layout__cell, .sa-table__cell, .srf-table__cell, .ch-table__cell, .srf-table__td, .ReactVirtualized__Table__rowColumn')];
        let cells = allC.filter(el => !allC.some(p => p !== el && p.contains(el)));

        // Try to map by aria-colindex if available
        const mappedCells = [];
        if (topH[0] && topH[0].hasAttribute('aria-colindex') && cells.some(c => c.hasAttribute('aria-colindex'))) {
           topH.forEach((h, i) => {
             const idx = h.getAttribute('aria-colindex');
             const matchingCell = cells.find(c => c.getAttribute('aria-colindex') === idx);
             mappedCells[i] = matchingCell || null;
           });
        } else {
           // If no aria-colindex, prevent extra inner cells from shifting columns
           if (cells.length > topH.length) {
              const strictSels = ['[role="gridcell"]', '[role="cell"]', 'td', '.ReactVirtualized__Table__rowColumn'];
              for (const sel of strictSels) {
                 const strictCells = [...r.querySelectorAll(sel)];
                 if (strictCells.length === topH.length) {
                    cells = strictCells;
                    break;
                 }
              }
           }
           topH.forEach((_, i) => mappedCells[i] = cells[i] || null);
        }

        return indices.map(i => {
          const c = mappedCells[i];
          if (!c) return '';
          
          let text = (c.innerText || '').trim();
          if (!text) {
             text = (c.textContent || '').trim().replace(/\s+/g, ' ');
          } else {
             text = text.replace(/\n+/g, ' - ');
          }
          return text;
        });
      })
      .filter(r => r.some(v => v));
  };

  const _csv = (h, r) =>
    [h, ...r]
      .map(x => x.map(v => `"${v.replace(/"/g, '""')}"`).join(','))
      .join('\r\n');

  const _dlCsv = (content, name) => {
    const bom = '\uFEFF';
    _downloadBlob(new Blob([bom + content], { type: 'text/csv;charset=utf-8;' }), name);
  };

  const _dl = async (headers, rows, filename) => {
    const fmt = window._exportFormat || 'csv';
    const name = filename || ('semrush-export.' + (fmt === 'xlsx' ? 'xlsx' : 'csv'));
    if (fmt === 'xlsx') await _exportAsXlsx(headers, rows, name);
    else await _exportAsCsv(headers, rows, name);
  };

  async function _next() {
    const s = [
      '[data-ui-name="Pagination.NextPage"]',
      '[data-test-pagination-next-btn]',
      '[data-test-id="pagination-next"]',
      '[data-test-id="pagination-next-button"]',
      '[data-test="pagination-next"]',
      '[data-at="pagination-next"]',
      'a[aria-label="Next page"]',
      'button[aria-label="Next page"]',
      '[aria-label*="next" i]',
      '.srf-pagination__item--next',
      '.srf-pagination__next',
      '.pagination-next'
    ];
    for (const k of s) {
      const b = document.querySelector(k);
      if (b) {
        const isDisabled = b.disabled ||
          b.getAttribute('aria-disabled') === 'true' ||
          b.classList.contains('srf-pagination__item--disabled') ||
          b.classList.contains('disabled');
        if (!isDisabled) {
          b.click();
          return true;
        }
      }
    }
    return false;
  }

  async function _expOne() {
    try {
      if (_isSiteAuditIssuesList()) {
        const { headers, rows } = _expSiteAuditIssues();
        if (rows.length) {
          await _dl(headers, rows, 'semrush-site-audit-issues.' + (window._exportFormat === 'xlsx' ? 'xlsx' : 'csv'));
          document.getElementById('semrush-export-container').style.display = 'none';
        } else {
          alert("No issues found to export.");
        }
        return;
      }
      const t = _tbl();
      if (!t) return alert("No table found on this page to export.");
      const { topH, headers, indices } = _getValidColumns(t);
      const finalHeaders = indices.map(i => headers[i]);
      const r = _rows(t, topH, indices);
      if (r.length) {
        await _dl(finalHeaders, r, 'semrush-export.' + (window._exportFormat === 'xlsx' ? 'xlsx' : 'csv'));
        document.getElementById('semrush-export-container').style.display = 'none';
      } else {
        alert("Error: Table detected, but couldn't find any rows inside it. Semrush might be using a new layout on this page.");
      }
    } catch (err) {
      alert("Export Error: " + err.message);
    }
  }

  async function _expMulti() {
    try {
      window._stopRequested = false;
      document.getElementById('btn-exp-multi').style.display = 'none';
      document.getElementById('btn-stop-exp').style.display = 'block';
      const p = Math.min(Math.max(+document.getElementById('pg').value || 1, 1), 500);
      const pr = document.getElementById('pr');
      const pb = document.getElementById('pb');
      const pt = document.getElementById('pt');
      if (pr) pr.style.display = 'block';
      _xS = { h: [], r: [], topH: [], indices: [] };

      for (let i = 1; i <= p; i++) {
        // Wait up to 5s for table to be present in DOM
        let t = _tbl();
        let retries = 10;
        while (!t && retries > 0) {
            await new Promise(r => setTimeout(r, 500));
            t = _tbl();
            retries--;
        }
        
        if (!t) {
            console.warn(`[Simulated Click] No table found on page ${i}`);
            if (pt) pt.innerHTML = `<span style="color:#ef4444;">Page ${i}: Table element not found</span>`;
            break;
        }
        
        if (i === 1) {
          const { topH, headers, indices } = _getValidColumns(t);
          _xS.h = indices.map(idx => headers[idx]);
          _xS.topH = topH;
          _xS.indices = indices;
        }
        
        const rowsFound = _rows(t, _xS.topH, _xS.indices);
        _xS.r.push(...rowsFound);

        console.log(`[Simulated Click] Page ${i}: Scraped ${rowsFound.length} rows. Total: ${_xS.r.length}`);

        if (pt) pt.textContent = `Exporting Page ${i} of ${p}... (${_xS.r.length} rows collected)`;
        if (pb) pb.style.width = (i / p) * 100 + '%';

        if (i < p) {
          if (window._stopRequested) break;
          
          const lastFirstRowText = rowsFound[0]?.join(',');

          // Wait up to 5s for Next button to be enabled before clicking
          let clicked = false;
          let clickRetries = 10;
          while (clickRetries > 0) {
              clicked = await _next();
              if (clicked) break;
              await new Promise(r => setTimeout(r, 500));
              clickRetries--;
          }

          if (!clicked) {
              console.warn(`[Simulated Click] Next button disabled/not clickable. Stopping at page ${i}.`);
              if (pt) pt.textContent = `Last page reached or next button disabled.`;
              break;
          }

          // Wait up to 10 seconds for page to transition (first row changes)
          let loaded = false;
          for (let attempt = 0; attempt < 20; attempt++) {
              await new Promise(r => setTimeout(r, 500));
              const newT = _tbl();
              if (newT) {
                  const newRows = _rows(newT, _xS.topH, _xS.indices);
                  const newFirstRowText = newRows[0]?.join(',');
                  if (newFirstRowText && newFirstRowText !== lastFirstRowText) {
                      console.log(`[Simulated Click] Page ${i+1} transition loaded in ${(attempt+1)*500}ms.`);
                      loaded = true;
                      break;
                  }
              }
          }
          if (!loaded) {
              console.warn(`[Simulated Click] Table content did not change after 10s. Proceeding anyway...`);
          }
          
          if (window._stopRequested) break;
        }
      }

      if (_xS.r.length) {
        await _dl(_xS.h, _xS.r, `semrush-export-${_xS.r.length}.` + (window._exportFormat === 'xlsx' ? 'xlsx' : 'csv'));
      } else {
        alert("No data found to export.");
      }
    } catch (err) {
      alert("Export Error: " + err.message);
    } finally {
      if (pr) pr.style.display = 'none';
      document.getElementById('btn-exp-multi').style.display = 'block';
      document.getElementById('btn-stop-exp').style.display = 'none';
      document.getElementById('semrush-export-container').style.display = 'none';
    }
  }

  /* ================= HIJACK EXPORT BUTTON ================= */
  function hijackExport(e) {
    const target = e.target;
    if (!target || !target.closest) return;
    if (target.closest('#semrush-export-container, #semrush-pdf-progress')) return;

    const btnEl = _findExportButton(target);
    if (!btnEl) return;

    e.preventDefault();
    e.stopPropagation();
    e.stopImmediatePropagation();

    if (window._semrushPdfExportRunning) return;

    _hideOfficialModals();

    const label = (btnEl.innerText || btnEl.textContent || '').replace(/\s+/g, ' ').trim().toLowerCase();
    if (_isPdfBtn(btnEl) || label.includes('download pdf') || label.endsWith('export to pdf')) {
      window._semrushLastExportIntent = 'pdf';
      _exportPdf();
      return;
    }
    if (label === 'excel' || label === 'csv') {
      window._semrushLastExportIntent = 'table';
      _uiFormatPicker(btnEl);
      window._exportFormat = label === 'excel' ? 'xlsx' : 'csv';
      const panel = document.getElementById('semrush-export-container');
      const scopeTitle = document.getElementById('semrush-export-scope-title');
      if (scopeTitle) scopeTitle.textContent = (window._exportFormat === 'xlsx' ? 'Excel' : 'CSV') + ' — choose scope';
      if (panel) _showExportPanel(panel, 'scope');
      return;
    }

    window._semrushLastExportIntent = 'table';
    _uiFormatPicker(btnEl);
  }

  // Intercept multiple event types because some React dropdowns open on mousedown/pointerdown
  HIJACK_EVENTS.forEach((type) => {
    document.addEventListener(type, hijackExport, true);
  });
  
})();
