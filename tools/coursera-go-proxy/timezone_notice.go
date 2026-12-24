package main

// Coursera compares the timezone saved in the account with the visitor's own. An account shared by people in
// several countries can never match all of them, and "Update" would change it for everyone else. The notice
// is hidden for every account. Only the notice: the box that holds it may show other messages later.
const timezoneNoticeScript = `<script data-tm-timezone="1">
(function(){
  var TITLE = 'Timezone mismatch', MARK = 'data-tm-timezone-hidden';
  function sweep(){
    document.querySelectorAll('[' + MARK + ']').forEach(function(el){
      if (el.textContent.indexOf(TITLE) !== -1) return;
      el.removeAttribute(MARK);
      el.style.removeProperty('display');
    });
    var found = document.evaluate("//*[not(self::script)][text()[normalize-space()='" + TITLE + "']]", document, null, XPathResult.ORDERED_NODE_SNAPSHOT_TYPE, null);
    for (var i = 0; i < found.snapshotLength; i++) {
      var box = found.snapshotItem(i);
      if (box.closest('[' + MARK + ']')) continue;
      while (box && box !== document.body && box.querySelectorAll('button').length < 2) box = box.parentElement;
      if (!box || box === document.body || box.textContent.length > 400) continue;
      while (box.parentElement && box.parentElement !== document.body && box.parentElement.textContent === box.textContent) box = box.parentElement;
      box.setAttribute(MARK, '1');
      box.style.setProperty('display', 'none', 'important');
    }
  }
  var hidden = false;
  new MutationObserver(function(changes){
    var look = hidden;
    for (var i = 0; !look && i < changes.length; i++) {
      var added = changes[i].addedNodes;
      for (var j = 0; j < added.length; j++) {
        if ((added[j].textContent || '').indexOf(TITLE) !== -1) { look = true; break; }
      }
    }
    if (!look) return;
    sweep();
    hidden = !!document.querySelector('[' + MARK + ']');
  }).observe(document.documentElement, {childList: true, subtree: true});
})();
</script>`
