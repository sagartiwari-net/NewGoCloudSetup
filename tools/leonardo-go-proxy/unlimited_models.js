// Models picker: show only the image/video models that carry the "Unlimited" tag.
// Leonardo's class names are hashed, so cards are found by what is on screen:
// the "Search models" box, the icon-only heart on each card, and the tag text.
// If nothing is recognised, nothing is hidden.
// When the chosen model is not one of them (Auto Image on a fresh page), the
// first Unlimited model is selected instead.
(function () {
  if (window.__tmUnlimitedModels) return;
  window.__tmUnlimitedModels = true;
  var ATTR = 'data-tm-not-unlimited';
  var css = document.createElement('style');
  var BUSY = 'data-tm-auto-picking';
  css.textContent = '[' + ATTR + ']{display:none!important}[' + BUSY + ']{opacity:0!important}';
  (document.head || document.documentElement).appendChild(css);

  function text(el) { return (el.textContent || '').replace(/\s+/g, ' ').trim(); }

  function texts(el) {
    var w = document.createTreeWalker(el, NodeFilter.SHOW_TEXT, null), n, out = [];
    while ((n = w.nextNode())) if (n.nodeValue.trim()) out.push(n);
    return out;
  }

  // Names seen on Unlimited cards, so a reload does not have to open the picker
  // to know that the chosen model is fine. Kept for 12 hours.
  var STORE = 'tm-unlimited-models', unlimitedCards = [], picking = false, names = {};
  try { names = JSON.parse(localStorage.getItem(STORE)) || {}; } catch (e) {}
  function known(name) { return names[name] > Date.now() - 12 * 3600 * 1000; }
  function remember(name) {
    names[name] = Date.now();
    try { localStorage.setItem(STORE, JSON.stringify(names)); } catch (e) {}
  }
  function learn(tagged, others) {
    function each(cards, fn) {
      cards.forEach(function (c) {
        texts(c).forEach(function (n) {
          var t = n.nodeValue.trim();
          if (t.length <= 40) fn(t);
        });
      });
    }
    var changed = false;
    each(tagged, function (t) { if (!known(t)) changed = true, names[t] = Date.now(); });
    each(others, function (t) { if (names[t]) changed = true, delete names[t]; });
    if (changed) try { localStorage.setItem(STORE, JSON.stringify(names)); } catch (e) {}
  }

  function hasTag(el) {
    var w = document.createTreeWalker(el, NodeFilter.SHOW_TEXT, null), n;
    while ((n = w.nextNode())) if (/^\s*unlimited\s*$/i.test(n.nodeValue)) return true;
    return false;
  }

  // The panel is the nearest box around the search field that has the type tabs.
  function findPanel(input) {
    for (var el = input.parentElement; el && el !== document.body; el = el.parentElement) {
      var tabs = [].filter.call(el.querySelectorAll('button,[role="tab"],a'), function (b) {
        return /^(All|Image|Video|Audio|3D)$/.test(text(b));
      });
      if (tabs.length >= 3) return { el: el, tabs: tabs };
    }
    return null;
  }

  // Audio and 3D have their own lists; only image and video are filtered.
  function otherTypeActive(tabs) {
    return tabs.some(function (t) {
      var on = t.getAttribute('aria-selected') === 'true' || t.getAttribute('data-state') === 'active' ||
        t.getAttribute('aria-pressed') === 'true' || t.hasAttribute('data-selected') ||
        (t.hasAttribute('aria-current') && t.getAttribute('aria-current') !== 'false');
      return on && /^(Audio|3D)$/.test(text(t));
    });
  }

  function isHeart(b, input) {
    if (text(b) || !b.querySelector('svg,img')) return false;
    if (!(input.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING)) return false;
    // Not the search box's clear button, and not the "Pin your go-to models" notice.
    for (var p = b.parentElement, i = 0; p && i < 5; p = p.parentElement, i++) {
      if (p.contains(input)) return false;
      var t = text(p);
      if (t) return !/^Pin your go-to/i.test(t);
    }
    return true;
  }

  function collect(input, panel) {
    var hearts = [].filter.call(panel.querySelectorAll('button,[role="button"]'), function (b) {
      return isHeart(b, input);
    });
    function count(el) { return hearts.filter(function (h) { return el.contains(h); }).length; }
    var cards = [];
    hearts.forEach(function (h) {
      var card = h;
      while (card.parentElement && card.parentElement !== panel &&
        !card.parentElement.contains(input) && count(card.parentElement) === 1) card = card.parentElement;
      if (text(card) && cards.indexOf(card) < 0) cards.push(card);
    });
    var keep = cards.filter(hasTag);
    var hide = cards.filter(function (c) { return keep.indexOf(c) < 0; });
    learn(keep, hide);
    unlimitedCards = unlimitedCards.concat(keep);
    // With no tagged card yet, hide cards only: hiding their list could stop
    // the page from loading the rest.
    if (!keep.length) return hide;

    // A group with no tagged card goes away together with its heading.
    hide = hide.map(function (c) {
      while (c.parentElement && c.parentElement !== panel && !c.parentElement.contains(input) &&
        !keep.some(function (k) { return c.parentElement.contains(k); }) &&
        !/Pin your go-to/i.test(text(c.parentElement))) c = c.parentElement;
      return c;
    }).filter(function (c, i, all) { return all.indexOf(c) === i; });

    // Headings that sit beside the cards: hide one when only hidden cards follow it.
    var parents = hide.map(function (c) { return c.parentElement; })
      .filter(function (p, i, all) { return p && all.indexOf(p) === i; });
    parents.forEach(function (p) {
      var heading = null, hidden = 0, shown = 0;
      function close() { if (heading && hidden && !shown) hide.push(heading); }
      [].forEach.call(p.children, function (c) {
        if (hide.indexOf(c) >= 0) { hidden++; return; }
        if (count(c)) { shown++; return; }
        if (!text(c) || c.contains(input) || /Pin your go-to/i.test(text(c))) return;
        // Two headings in a row ("Other Models", "Alibaba"): keep the outer one.
        close();
        heading = c; hidden = 0; shown = 0;
      });
      close();
    });
    return hide;
  }

  function run() {
    var hide = [];
    unlimitedCards = [];
    try {
      [].forEach.call(document.querySelectorAll('input[placeholder*="Search models" i]'), function (input) {
        var panel = findPanel(input);
        if (panel && picking) panel.el.setAttribute(BUSY, '');
        if (panel && !otherTypeActive(panel.tabs)) hide = hide.concat(collect(input, panel.el));
      });
    } catch (e) { hide = []; }
    [].forEach.call(document.querySelectorAll('[' + ATTR + ']'), function (el) {
      if (hide.indexOf(el) < 0) el.removeAttribute(ATTR);
    });
    hide.forEach(function (el) { if (!el.hasAttribute(ATTR)) el.setAttribute(ATTR, ''); });
  }

  // Runs before paint, so hidden models do not flash. A tab switch may change
  // only attributes, so those are watched too (never our own).
  new MutationObserver(run).observe(document.documentElement, {
    childList: true, subtree: true, characterData: true, attributes: true,
    attributeFilter: ['aria-selected', 'data-state', 'aria-pressed', 'aria-current', 'data-selected']
  });
  run();

  // ── Select the first Unlimited model when a paid one is chosen ──
  function searchBox() { return document.querySelector('input[placeholder*="Search models" i]'); }

  // The sidebar button reads "Model" with the chosen model's name under it.
  function current() {
    var found = document.evaluate("//*[normalize-space(text())='Model']", document, null, 7, null);
    for (var i = 0; i < found.snapshotLength; i++) {
      var label = found.snapshotItem(i);
      if (!label.getClientRects().length) continue;
      for (var el = label, d = 0; el && el !== document.body && d < 5; el = el.parentElement, d++) {
        var t = texts(el);
        if (t.length < 2) continue;
        if (t.length > 3 || t[0].nodeValue.trim() !== 'Model') break;
        return { label: label, name: t[1].nodeValue.trim() };
      }
    }
    return null;
  }

  // full: also send the pointer events some menus open on.
  function press(el, full) {
    (full ? ['pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click'] : ['click']).forEach(function (type) {
      var E = type.indexOf('pointer') === 0 ? PointerEvent : MouseEvent;
      el.dispatchEvent(new E(type, { bubbles: true, cancelable: true, composed: true, button: 0, view: window }));
    });
  }

  function until(fn, ms) {
    return new Promise(function (done) {
      var end = Date.now() + ms;
      (function look() {
        var v = fn();
        if (v || Date.now() > end) return done(v);
        setTimeout(look, 50);
      })();
    });
  }

  function chosen(old) {
    var c = current();
    return c && c.name !== old ? c.name : '';
  }

  async function pick(old) {
    for (var full = 0; full < 2 && !searchBox(); full++) {
      var c = current();
      if (!c) return false;
      press(c.label, full);
      await until(searchBox, 1500);
    }
    var ok = await until(function () { return unlimitedCards.length || known(old); }, 5000);
    if (!ok) return false;
    if (known(old)) return true;
    var card = unlimitedCards[0], targets = [texts(card)[0].parentElement];
    [].forEach.call(card.querySelectorAll('button,[role="button"],[role="option"],[role="radio"],input'), function (b) {
      if (text(b) || !b.querySelector('svg,img')) targets.push(b); // never the heart
    });
    for (var i = 0; i < targets.length; i++) {
      if (!targets[i].isConnected) break;
      press(targets[i], i > 0);
      var name = await until(function () { return chosen(old); }, 1200);
      if (name) { remember(name); return true; }
    }
    return false;
  }

  async function closePicker() {
    if (!(await until(function () { return !searchBox(); }, 400)) && current()) press(current().label);
    if (!(await until(function () { return !searchBox(); }, 400)) && searchBox()) {
      searchBox().dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', code: 'Escape', bubbles: true }));
      await until(function () { return !searchBox(); }, 400);
    }
  }

  var fails = {}, last = '', since = 0;
  async function check() {
    // An open picker belongs to the user; paid models are not listed in it.
    if (picking || document.hidden || searchBox()) return;
    var c = current();
    if (!c || known(c.name)) { last = ''; return; }
    // Let the page settle first: it restores the last used model after load.
    if (c.name !== last) { last = c.name; since = Date.now(); return; }
    var key = location.pathname + '|' + c.name;
    if (Date.now() - since < 700 || fails[key] >= 3) return;
    picking = true;
    var focus = document.activeElement;
    try {
      fails[key] = (await pick(c.name)) ? 0 : (fails[key] || 0) + 1;
      await closePicker();
    } catch (e) { fails[key] = (fails[key] || 0) + 1; }
    picking = false;
    last = '';
    [].forEach.call(document.querySelectorAll('[' + BUSY + ']'), function (el) { el.removeAttribute(BUSY); });
    if (focus && focus !== document.body && focus.isConnected && focus.focus) focus.focus();
  }
  setInterval(check, 350);
})();
