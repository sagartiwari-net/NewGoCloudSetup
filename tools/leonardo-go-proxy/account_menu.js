// The account behind the tool is shared, so its profile menu (account name,
// email, team, settings, logout) must not open. The profile button opens a small
// menu with the panel user's own name instead. Also takes out "Try via MCP".
(function () {
  if (window.__tmAccountMenu) return;
  window.__tmAccountMenu = true;
  var USER = window.__tmUser || 'User';
  var INITIAL = (Array.from(USER.trim())[0] || 'U').toUpperCase();
  var TRIGGER = 'button[aria-label="Profile menu"]';
  var GONE = 'data-tm-gone', MENU = 'tm-user-menu';
  var css = document.createElement('style');
  css.textContent = '[' + GONE + ']{display:none!important}' +
    '#' + MENU + '{position:fixed;z-index:2147483000;display:flex;align-items:center;gap:12px;max-width:min(320px,80vw);' +
    'padding:12px 18px 12px 12px;border:1px solid #4a4a4a;border-radius:16px;background:#171717;color:#fff;' +
    'font-size:16px;line-height:1.3;box-shadow:0 12px 32px rgba(0,0,0,.5)}' +
    '#' + MENU + ' i{flex:none;display:grid;place-items:center;width:36px;height:36px;border-radius:50%;background:#f7c948;color:#111;font-style:normal;font-weight:600}' +
    '#' + MENU + ' b{overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-weight:500}';
  (document.head || document.documentElement).appendChild(css);

  function closeMenu() {
    var m = document.getElementById(MENU);
    if (m) m.remove();
  }
  function openMenu(trigger) {
    var m = document.createElement('div'), i = document.createElement('i'), b = document.createElement('b');
    m.id = MENU;
    m.setAttribute('role', 'dialog');
    m.setAttribute('aria-label', 'Signed in as ' + USER);
    i.textContent = INITIAL;
    i.setAttribute('aria-hidden', 'true');
    b.textContent = USER;
    b.title = USER;
    m.append(i, b);
    document.body.appendChild(m);
    var t = trigger.getBoundingClientRect(), r = m.getBoundingClientRect();
    m.style.left = Math.max(8, Math.min(t.right + 10, innerWidth - r.width - 8)) + 'px';
    m.style.top = Math.max(8, Math.min(t.bottom - r.height, innerHeight - r.height - 8)) + 'px';
  }

  function mcpButton(el) {
    return el && /^\s*try via mcp\s*$/i.test(el.textContent || '');
  }
  function stop(e) { e.preventDefault(); e.stopImmediatePropagation(); }

  // Capture on window, added before the app loads: the app never sees these.
  ['pointerdown', 'mousedown', 'pointerup', 'mouseup', 'touchstart', 'touchend', 'click', 'keydown', 'keyup'].forEach(function (type) {
    window.addEventListener(type, function (e) {
      var el = e.target && e.target.closest ? e.target : null;
      if (!el) return;
      var key = type.indexOf('key') === 0;
      if (key && e.key === 'Escape') { closeMenu(); return; }
      if (key && ['Enter', ' ', 'ArrowDown', 'ArrowUp'].indexOf(e.key) < 0) return;
      if (mcpButton(el.closest('a,button'))) { stop(e); return; }
      var trigger = el.closest(TRIGGER);
      if (!trigger) {
        if (type === 'pointerdown' && !el.closest('#' + MENU)) closeMenu();
        return;
      }
      // Cancelling a touch would also cancel the click that follows it.
      if (type.indexOf('touch') === 0) { e.stopImmediatePropagation(); return; }
      stop(e);
      if (type === 'click' || (type === 'keydown' && !e.repeat)) {
        if (document.getElementById(MENU)) closeMenu(); else openMenu(trigger);
      }
    }, { capture: true, passive: false });
  });

  function setText(n, v) { if (n.nodeValue !== v) n.nodeValue = v; }

  function run() {
    [].forEach.call(document.querySelectorAll('a,button'), function (el) {
      var gone = mcpButton(el);
      if (gone !== el.hasAttribute(GONE)) gone ? el.setAttribute(GONE, '') : el.removeAttribute(GONE);
    });
    [].forEach.call(document.querySelectorAll(TRIGGER), function (btn) {
      // Nodes are edited, never removed: the app still owns this button.
      var w = document.createTreeWalker(btn, NodeFilter.SHOW_TEXT, null), n;
      while ((n = w.nextNode())) {
        if (n.nodeValue.trim()) setText(n, n.parentElement.closest('[data-slot="avatar"]') ? INITIAL : USER);
      }
      [].forEach.call(btn.querySelectorAll('[aria-label],[title],[alt]'), function (el) {
        ['aria-label', 'title', 'alt'].forEach(function (a) {
          if (el.hasAttribute(a) && el.getAttribute(a) !== USER) el.setAttribute(a, USER);
        });
      });
      // Safety net: if the app opens its own menu anyway, empty it.
      var menu = btn.id && document.querySelector('[role="menu"][aria-labelledby="' + CSS.escape(btn.id) + '"]');
      if (menu && !menu.hasAttribute('data-tm-user')) {
        menu.setAttribute('data-tm-user', '');
        menu.textContent = USER;
        menu.style.padding = '12px 18px';
      }
    });
  }
  new MutationObserver(function () { try { run(); } catch (e) {} })
    .observe(document.documentElement, { childList: true, subtree: true, characterData: true });
  run();
})();
