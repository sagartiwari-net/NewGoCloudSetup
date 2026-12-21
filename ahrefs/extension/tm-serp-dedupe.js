/**
 * tm-serp-dedupe.js — one Ahrefs bar per Google result.
 *
 * Official content.js can mount a second .ah-tb-se-bar inside the same result
 * (retry after an error, or two nested result blocks). We never remove React's
 * nodes; we only hide the extra ones with display:none.
 * Keep the bar that already shows metrics; otherwise keep the first.
 */
(function tmSerpDedupe() {
  if (!/google\./i.test(location.hostname)) return;

  const BAR = ".ah-tb-se-bar";
  const HIDE = "tm-dup-hidden";
  const RESULT = "div.MjjYud, div.g, div.tF2Cxc";
  let scheduled = false;

  function ensureCss() {
    if (document.getElementById("tm-serp-dedupe-css")) return;
    const s = document.createElement("style");
    s.id = "tm-serp-dedupe-css";
    s.textContent = BAR + "." + HIDE + "{display:none!important;}";
    (document.head || document.documentElement).appendChild(s);
  }

  function hasMetrics(bar) {
    const t = bar.textContent || "";
    return /(DR|UR)\s*\d/.test(t);
  }

  function topResult(bar) {
    // Outermost result container, so nested .g / .tF2Cxc inside .MjjYud collapse together.
    let found = null;
    for (let e = bar.parentElement; e && e.id !== "rso" && e !== document.body; e = e.parentElement) {
      if (e.matches(RESULT)) found = e;
    }
    return found;
  }

  function run() {
    scheduled = false;
    ensureCss();
    const groups = new Map();
    document.querySelectorAll(BAR).forEach((bar) => {
      const r = topResult(bar);
      if (!r) return;
      if (!groups.has(r)) groups.set(r, []);
      groups.get(r).push(bar);
    });
    groups.forEach((bars) => {
      const keep = bars.find(hasMetrics) || bars[0];
      bars.forEach((b) => b.classList.toggle(HIDE, b !== keep));
    });
  }

  function schedule() {
    if (scheduled) return;
    scheduled = true;
    setTimeout(run, 150);
  }

  schedule();
  try {
    new MutationObserver(schedule).observe(document.documentElement, { childList: true, subtree: true });
  } catch (_) {}
  setInterval(schedule, 2500);
})();
