package main

import (
	"regexp"
	"strings"
)

// The provider's page names the Helium account in use, but the app also takes an
// account id from its saved tokens and from ?accountId=. When the provider moves
// to another account, a browser still holding the old id asks for a token for it,
// gets 403, goes to sign-in, is sent back, and reloads forever.
var activeAccountPattern = regexp.MustCompile(`setItem\(\\?"CURRENT_ACCOUNT_ID\\?",\s*\\?"(\d{3,20})\\?"\)`)

// dropOldAccountScript forgets saved tokens and a URL id that belong to another
// account than the one this page was made for. It must run before the app.
func dropOldAccountScript(page []byte) string {
	m := activeAccountPattern.FindSubmatch(page)
	if m == nil {
		return ""
	}
	return strings.ReplaceAll(dropOldAccountJS, "__ACTIVE_ID__", string(m[1]))
}

const dropOldAccountJS = `<script data-tm-h10-account="1">
(function(){
  var id = "__ACTIVE_ID__";
  function clean(store){
    ["CORE_BEARER_TOKEN","PACVUE_TOKENS"].forEach(function(key){
      try {
        var raw = store.getItem(key);
        if (!raw) return;
        var saved = null;
        try { saved = JSON.parse(raw); } catch (e) {}
        if (!saved || typeof saved !== "object" || Array.isArray(saved)) return;
        var keep = {}, dropped = false, kept = false;
        Object.keys(saved).forEach(function(k){
          if (/^\d+$/.test(k) && k !== id) { dropped = true; return; }
          keep[k] = saved[k]; kept = true;
        });
        if (!dropped) return;
        if (kept) store.setItem(key, JSON.stringify(keep));
        else store.removeItem(key);
      } catch (e) {}
    });
    try {
      var cur = store.getItem("CURRENT_ACCOUNT_ID");
      if (cur && cur !== id) store.setItem("CURRENT_ACCOUNT_ID", id);
    } catch (e) {}
  }
  try { clean(window.localStorage); } catch (e) {}
  try { clean(window.sessionStorage); } catch (e) {}
  try {
    var u = new URL(window.location.href), had = u.searchParams.get("accountId");
    if (had && had !== id) {
      u.searchParams.set("accountId", id);
      window.history.replaceState(window.history.state, "", u.toString());
    }
  } catch (e) {}
})();
</script>`
