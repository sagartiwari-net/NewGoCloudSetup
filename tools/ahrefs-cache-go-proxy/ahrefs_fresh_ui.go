package main

// Floating "fresh data" button injected into Ahrefs HTML pages (only when the disk cache is on).
// Click → cookie tm_fresh=1 (25 s) + reload. While the cookie is set, same-origin /v4 requests
// are forced past the browser cache and the proxy bypasses (then overwrites) the disk cache.
// Rate limiting happens in the proxy: when exceeded, the cached copy is simply shown again.

func tmFreshScript() string {
	if acInst == nil {
		return ""
	}
	return `<script>(function(){
if(window.__tmFresh)return;window.__tmFresh=1;
function fr(){return document.cookie.indexOf("tm_fresh=1")!==-1;}
var of=window.fetch;var lastKw=null;
window.fetch=function(i,n){try{var u=typeof i==="string"?i:(i&&i.url)||"";if(u.indexOf("/v4/seGetOrganicKeywords?")!==-1){var uu=new URL(u,location.href);lastKw=uu.pathname+uu.search;window.__tmLastKw=lastKw;}if(/\/v4\/baTable(\?|$)/.test(u)){if(n&&typeof n.body==="string"){window.__tmBatch=n.body;}else if(i&&i.clone){i.clone().text().then(function(s){window.__tmBatch=s;});}}var mm=/\/v4\/(se[A-Za-z0-9]+)(\?|$)/.exec(u);if(mm){window.__tmCalls=window.__tmCalls||{};window.__tmBodies=window.__tmBodies||{};var u2=new URL(u,location.href);window.__tmCalls[mm[1]]=u2.pathname+u2.search;if(n&&typeof n.body==="string"){window.__tmBodies[mm[1]]=n.body;}else{delete window.__tmBodies[mm[1]];}}if(fr()){if(u.indexOf("/v4/")!==-1){n=n||{};n.cache="reload";}}}catch(e){}return of.call(this,i,n);};
var FR=[[/^\/site-explorer\/organic-keywords/,"seGetOrganicKeywords","organic-keywords"],[/^\/site-explorer\/backlinks/,"seBacklinks","backlinks"],[/^\/site-explorer\/refdomains/,"seRefdomains","referring-domains"],[/^\/site-explorer\/top-pages/,"seGetTopPages","top-pages"],[/^\/site-explorer\/anchors/,"seAnchors","anchors"],[/^\/site-explorer\/broken-backlinks/,"seBrokenBacklinks","broken-backlinks"],[/^\/site-explorer\/organic-positions/,"seGetOrganicPositions","organic-positions"],[/^\/site-explorer\/organic-competitors/,"seGetOrganicCompetitors","organic-competitors"],[/^\/site-explorer\/best-by-links/,"seGetTopPagesByLinks","best-by-links"],[/^\/site-explorer\/authors/,"seAuthors","linking-authors"],[/^\/site-explorer\/refips/,"seRefIPs","referring-ips"],[/^\/site-explorer\/outgoing-domains/,"seLinkedDomains","linked-domains"],[/^\/site-explorer\/crawled-pages/,"seCrawledPagesList","crawled-pages"],[/^\/site-explorer\/outgoing-anchors/,"seLinkedAnchors","outgoing-anchors"],[/^\/site-explorer\/outgoing-links/,"seLinks","outgoing-links"],[/^\/site-explorer\/paid-keywords-v3/,"seGetPaidKeywordsV2","paid-keywords"],[/^\/site-explorer\/internal-backlinks/,"seInternalBacklinks","internal-links"],[/^\/site-explorer\/internal-anchors/,"seLinkedAnchors","internal-anchors"],[/^\/site-explorer\/most-linked-pages/,"seGetTopPagesByLinks","most-linked-pages"],[/^\/site-explorer\/ads($|\?)/,"seGetAds","ads"],[/^\/site-explorer\/paid-pages/,"seGetTopLandingPages","paid-pages"]];
function fx(){for(var i=0;i<FR.length;i++){if(FR[i][0].test(location.pathname))return FR[i];}return null;}
function box(msg,fmt,go,label){var o=document.createElement("div");o.setAttribute("data-tm-box","1");o.style.cssText="position:fixed;inset:0;z-index:2147483001;background:rgba(0,0,0,.55);display:flex;align-items:center;justify-content:center;font:14px/1.45 system-ui,sans-serif";
var d=document.createElement("div");d.style.cssText="background:#25272e;color:#eee;border-radius:10px;padding:18px 20px;max-width:380px;box-shadow:0 8px 30px rgba(0,0,0,.5)";
var t=document.createElement("div");t.textContent=msg;t.style.marginBottom="12px";d.appendChild(t);
var sel=null;if(fmt){sel=document.createElement("select");sel.style.cssText="margin-bottom:14px;padding:4px";[["csv-utf8","CSV (UTF-8)"],["csv-utf16","CSV (UTF-16, Excel)"]].forEach(function(x){var op=document.createElement("option");op.value=x[0];op.textContent=x[1];sel.appendChild(op);});d.appendChild(sel);}
var r=document.createElement("div");r.style.cssText="display:flex;gap:8px;justify-content:flex-end";
function bt(l,f,p){var b=document.createElement("button");b.type="button";b.textContent=l;b.style.cssText="padding:6px 12px;border-radius:6px;border:1px solid #555;cursor:pointer;background:"+(p?"#e8832a":"#333")+";color:#fff";b.onclick=function(){o.remove();if(f)f(sel?sel.value:"csv-utf8");};r.appendChild(b);}
if(go){bt("Cancel");bt(label||"Free export",go,1);}else{bt("OK");}
d.appendChild(r);o.appendChild(d);document.body.appendChild(o);}
function freeExp(mode){var r0=fx();var src=r0&&window.__tmCalls?window.__tmCalls[r0[1]]:null;if(!src){box("Open the report first, then try again.");return;}
var sp=new URLSearchParams(location.search);var bd=window.__tmBodies?window.__tmBodies[r0[1]]:null;fetch("/tm-free-csv?mode="+mode+"&vol="+encodeURIComponent(sp.get("volume_type")||"average")+"&titles="+encodeURIComponent(sp.get("showTitles")||"0")+"&hidden="+encodeURIComponent(sp.get("hiddenColumns")||"")+"&src="+encodeURIComponent(src),bd?{method:"POST",body:bd,credentials:"include"}:{credentials:"include"}).then(function(x){if(!x.ok){return x.text().then(function(m){box(m||"Free export is not available for this page.");});}return x.blob().then(function(b){var a=document.createElement("a");a.href=URL.createObjectURL(b);a.download=r0[2]+".csv";a.setAttribute("data-tm-export","1");document.body.appendChild(a);a.click();setTimeout(function(){URL.revokeObjectURL(a.href);a.remove();},1000);});}).catch(function(){box("Free export failed. Use the Export button.");});}
function save(x,name){return x.blob().then(function(b){var a=document.createElement("a");a.href=URL.createObjectURL(b);a.download=name;a.setAttribute("data-tm-export","1");document.body.appendChild(a);a.click();setTimeout(function(){URL.revokeObjectURL(a.href);a.remove();},1000);});}
function batchExp(mode){var bd=window.__tmBatch;if(!bd){box("Run the batch again, then press Export.");return;}
fetch("/tm-free-csv?mode="+mode+"&src="+encodeURIComponent("/v4/baTable"),{method:"POST",body:bd,credentials:"include"}).then(function(x){if(!x.ok){return x.text().then(function(m){box(m||"Export failed.");});}return save(x,"batch-analysis.csv");}).catch(function(){box("Export failed, please try again.");});}
window.addEventListener("click",function(e){if(!/^\/batch-analysis/.test(location.pathname))return;var el=e.target&&e.target.closest?e.target.closest("button,[role=button],a"):null;
if(!el||el.closest("[data-tm-box]")||!/^[^A-Za-z0-9]*Export\s*$/.test(el.textContent||""))return;e.preventDefault();e.stopImmediatePropagation();
box("Export the whole list (all columns). The rows in the file count against your export limit.",true,batchExp,"Export");},true);
function hideHelp(on){var q=document.querySelectorAll('[class*="questionMark"]');for(var i=0;i<q.length;i++){var d=q[i].closest("div");if(d)d.style.display=on?"none":"";}}
function mkFree(){var ex=document.getElementById("tm-free-btn");if(ex){var on=fx();ex.style.display=on?"":"none";hideHelp(on);return;}if(!fx()||!document.body)return;
var b=document.createElement("button");b.id="tm-free-btn";b.type="button";b.title="Unlimited export of the rows on this page (free, no export limit used)";b.innerHTML="&#8681; Unlimited export";
b.style.cssText="position:fixed;right:14px;bottom:24px;z-index:2147483000;height:34px;padding:0 14px;border-radius:17px;border:1px solid rgba(128,128,128,.35);background:rgba(30,32,38,.9);color:#fff;font:600 13px/1 system-ui,sans-serif;white-space:nowrap;cursor:pointer;opacity:.8;transition:opacity .15s";
b.onmouseenter=function(){b.style.opacity="1";};b.onmouseleave=function(){b.style.opacity=".8";};
b.onclick=function(){box("Free export: only the rows shown on this page right now (filters and sort included), no export limit used and no charge. For the next page or more rows, use the report's own Export button (it uses your export limit).",true,freeExp);};
document.body.appendChild(b);}
setInterval(mkFree,1500);
function ok(){return /^\/(site-explorer|keywords-explorer|batch-analysis|traffic-explorer|content-explorer|competitive-analysis)/.test(location.pathname);}
function doFresh(){document.cookie="tm_fresh=1; path=/; max-age=25";setTimeout(function(){location.reload();},150);}
function mkTop(){var L=document.getElementById("ahrefs-agent-launcher"),cl=document.getElementById("tm-fresh-top"),fl=document.getElementById("tm-fresh-btn");
if(!L){if(cl)cl.remove();if(fl)fl.style.display="";return false;}
if(fl)fl.style.display="none";L.style.display="none";
if(!cl||!cl.isConnected){cl=L.cloneNode(true);cl.id="tm-fresh-top";cl.title="Refresh: load fresh data from Ahrefs";cl.setAttribute("aria-label","Refresh");
var sv=cl.querySelector("svg");if(sv){var ic=document.createElement("span");ic.textContent="\u21BB";ic.style.fontSize="15px";ic.style.lineHeight="1";sv.replaceWith(ic);}
var tx=cl.querySelector("div");if(tx)tx.textContent="Refresh";cl.style.display="";cl.onclick=doFresh;L.parentNode.insertBefore(cl,L);}
return true;}
function mk(){
if(!ok()||!document.body)return;if(mkTop())return;if(document.getElementById("tm-fresh-btn"))return;
var b=document.createElement("button");b.id="tm-fresh-btn";b.type="button";b.title="Refresh: load fresh data from Ahrefs";
b.innerHTML="&#8635; Refresh";
b.style.cssText="position:fixed;right:14px;bottom:68px;z-index:2147483000;height:34px;padding:0 14px;border-radius:17px;border:1px solid rgba(128,128,128,.35);background:rgba(30,32,38,.9);color:#fff;font:600 13px/1 system-ui,sans-serif;white-space:nowrap;cursor:pointer;opacity:.8;transition:opacity .15s";
b.onmouseenter=function(){b.style.opacity="1";};b.onmouseleave=function(){b.style.opacity=".8";};
b.onclick=doFresh;
document.body.appendChild(b);}
setInterval(mk,1500);
})();</script>`
}
