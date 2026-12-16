package main

// Browser cache (IndexedDB) for report answers. A report the same user already received in this browser is
// shown again for up to 72 hours without any request to us, so it is instant and uses no credit.
// Cap about 30 MB (gzip), oldest used goes first. Signed Ahrefs data expires with its signature, the Refresh
// button skips the stored copy, and any IndexedDB problem falls back to the normal request.
// Static JS/CSS caching is not touched. AHREFS_BROWSER_CACHE=0 switches this off.
//
// It must be injected BEFORE tmFreshScript so that script's fetch hook stays outside and still sees
// every report call (the export buttons depend on it).

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
)

func tmBrowserCacheScript() string {
	if acInst == nil || os.Getenv("AHREFS_BROWSER_CACHE") == "0" {
		return ""
	}
	deny := make([]string, 0, len(acDeny))
	for name := range acDeny {
		deny = append(deny, name)
	}
	sort.Strings(deny)
	list, _ := json.Marshal(deny)
	return "<script>" + strings.Replace(tmBrowserCacheJS, "__DENY__", string(list), 1) + "</script>"
}

const tmBrowserCacheJS = `(function(){
if(window.__tmIdb||!window.indexedDB||!window.crypto||!crypto.subtle)return;window.__tmIdb=1;
var TTL=72*3600*1000,MAX=30*1024*1024,ONE=3*1024*1024,DENY=__DENY__;
var real=window.fetch,dbp=null,whop=null;
function db(){if(!dbp){dbp=new Promise(function(ok,no){var q=indexedDB.open("tm-reports",1);q.onupgradeneeded=function(){q.result.createObjectStore("meta",{keyPath:"k"});q.result.createObjectStore("body",{keyPath:"k"});};q.onsuccess=function(){ok(q.result);};q.onerror=function(){no(q.error);};});}return dbp;}
function ask(q){return new Promise(function(ok,no){q.onsuccess=function(){ok(q.result);};q.onerror=function(){no(q.error);};});}
function store(d,n,m){return d.transaction(n,m||"readonly").objectStore(n);}
function who(){if(!whop){whop=real.call(window,"/api/user-limits",{credentials:"same-origin",cache:"no-store"}).then(function(r){return r.ok?r.json():null;}).then(function(j){return j&&j.username?String(j.username):"";}).catch(function(){return "";});}return whop;}
function report(path){var m=/^\/v4\/([A-Za-z0-9]+)$/.exec(path);if(!m)return false;var n=m[1];if(DENY.indexOf(n)!==-1||/(Save|Add|Delete|Remove|Update|Create|Rename|Export)/.test(n))return false;return /^(se|ke)[A-Z]/.test(n)||n==="tkGetSerpDates"||n==="baTable";}
function stable(v){if(Array.isArray(v))return "["+v.map(stable).join(",")+"]";if(v&&typeof v==="object")return "{"+Object.keys(v).sort().map(function(k){return JSON.stringify(k)+":"+stable(v[k]);}).join(",")+"}";return JSON.stringify(v);}
function hex(s){return crypto.subtle.digest("SHA-256",new TextEncoder().encode(s)).then(function(b){return Array.prototype.map.call(new Uint8Array(b),function(x){return ("0"+x.toString(16)).slice(-2);}).join("");});}
function pipe(data,T){return new Response(new Blob([data]).stream().pipeThrough(new T("gzip"))).arrayBuffer();}
function expiry(text){var e=Date.now()+TTL,re=/notAfter\\*"\s*:\s*\\*"(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})/g,m;while((m=re.exec(text))){e=Math.min(e,Date.parse(m[1]+"Z")-30*60*1000);}return e;}
function get(k){return db().then(function(d){return ask(store(d,"meta").get(k)).then(function(m){if(!m||m.exp<=Date.now())return null;return ask(store(d,"body").get(k)).then(function(b){if(!b)return null;m.used=Date.now();store(d,"meta","readwrite").put(m);return b.gz?pipe(b.buf,DecompressionStream):b.buf;});});});}
function trim(d){return ask(store(d,"meta").getAll()).then(function(all){var now=Date.now(),total=0;all.sort(function(a,b){return b.used-a.used;});all.forEach(function(m){total+=m.size;if(m.exp<=now||total>MAX){store(d,"meta","readwrite").delete(m.k);store(d,"body","readwrite").delete(m.k);}});});}
function put(k,text){var exp=expiry(text);if(text.indexOf('["Ok"')!==0||exp<=Date.now())return Promise.resolve();var gz=!!window.CompressionStream,raw=new TextEncoder().encode(text);
return (gz?pipe(raw,CompressionStream):Promise.resolve(raw.buffer)).then(function(buf){if(buf.byteLength>ONE)return;return db().then(function(d){store(d,"body","readwrite").put({k:k,buf:buf,gz:gz});return ask(store(d,"meta","readwrite").put({k:k,size:buf.byteLength,exp:exp,used:Date.now()})).then(function(){return trim(d);});});});}
function soon(p){return Promise.race([p,new Promise(function(ok){setTimeout(function(){ok(null);},1500);})]).catch(function(){return null;});}
who();// ask once while the page is still loading, so the first report does not wait for it
window.fetch=function(input,init){var self=this,args=arguments,url,method,body;
function net(){return real.apply(self,args);}
try{url=new URL(typeof input==="string"?input:(input.url||String(input)),location.href);method=((init&&init.method)||(input&&input.method)||"GET").toUpperCase();
if(!report(url.pathname)||(method!=="GET"&&method!=="POST"))return net();
if(method==="GET")body=Promise.resolve("");else if(init&&typeof init.body==="string")body=Promise.resolve(init.body);else if(!(init&&init.body)&&input&&input.clone)body=input.clone().text();else return net();}catch(e){return net();}
return soon(Promise.all([who(),body]).then(function(x){if(!x[0])return null;var b=x[1];try{b=stable(JSON.parse(b));}catch(e){}url.searchParams.sort();return hex([x[0],method,url.pathname,url.searchParams.toString(),b].join("\n"));})).then(function(key){
if(!key)return net();
var fresh=document.cookie.indexOf("tm_fresh=1")!==-1;
return (fresh?Promise.resolve(null):soon(get(key))).then(function(buf){
var sig=(init&&init.signal)||(input&&input.signal);if(sig&&sig.aborted)return net();
if(buf)return new Response(buf,{status:200,headers:{"content-type":"application/json","x-tm-cache":"BROWSER"}});
return net().then(function(r){if(r.status===200){r.clone().text().then(function(t){return put(key,t);}).catch(function(){});}return r;});});});};
})();`
