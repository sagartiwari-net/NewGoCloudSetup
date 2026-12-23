// Models picker: show only the image/video models that carry the "Unlimited" tag.
// Leonardo's class names are hashed, so cards are found by what is on screen:
// the "Search models" box, the icon-only heart on each card, and the tag text.
// If nothing is recognised, nothing is hidden.
(function () {
  if (window.__tmUnlimitedModels) return;
  window.__tmUnlimitedModels = true;
  var ATTR = 'data-tm-not-unlimited';
  var css = document.createElement('style');
  css.textContent = '[' + ATTR + ']{display:none!important}';
  (document.head || document.documentElement).appendChild(css);

  function text(el) { return (el.textContent || '').replace(/\s+/g, ' ').trim(); }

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
    try {
      [].forEach.call(document.querySelectorAll('input[placeholder*="Search models" i]'), function (input) {
        var panel = findPanel(input);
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
})();
