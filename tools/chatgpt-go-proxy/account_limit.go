package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	limitRestDefault = time.Hour
	limitRestMin     = 5 * time.Minute
	limitRestMax     = 6 * time.Hour
	limitBodyMax     = 64 << 10
	accountSwitchHdr = "X-TM-Account-Switch"
)

// usageLimit reads ChatGPT's answer to a refused message. It is true only for
// "you are out of messages". A plain "too many requests" or an unusual-activity
// block has nothing to do with the account's allowance.
func usageLimit(status int, body []byte, now time.Time) (rest time.Duration, code string, hit bool) {
	if status != http.StatusTooManyRequests {
		return 0, "", false
	}
	var root map[string]any
	if json.Unmarshal(body, &root) != nil {
		return 0, "", false
	}
	fields := []map[string]any{root}
	for _, key := range []string{"detail", "error"} {
		switch v := root[key].(type) {
		case map[string]any:
			fields = append(fields, v)
		case string:
			fields = append(fields, map[string]any{"message": v})
		}
	}
	text := ""
	var wait time.Duration
	for _, f := range fields {
		for _, key := range []string{"code", "type"} {
			if s, ok := f[key].(string); ok && s != "" {
				if code == "" {
					code = s
				}
				text += " " + s
			}
		}
		if s, ok := f["message"].(string); ok {
			text += " " + s
		}
		if wait == 0 {
			wait = limitWait(f, now)
		}
	}
	text = strings.ToLower(text)
	for _, other := range []string{"unusual activity", "suspicious", "concurrent", "one message at a time"} {
		if strings.Contains(text, other) {
			return 0, code, false
		}
	}
	hit = wait > 0
	for _, mark := range []string{"usage_limit", "model_cap", "cap_exceeded", "usage cap", "usage limit", "message limit", "hit your limit", "reached your limit", "reached our limit"} {
		hit = hit || strings.Contains(text, mark)
	}
	if !hit {
		return 0, code, false
	}
	if wait == 0 {
		wait = limitRestDefault
	}
	return min(max(wait, limitRestMin), limitRestMax), code, true
}

func limitWait(f map[string]any, now time.Time) time.Duration {
	for _, key := range []string{"clears_in", "resets_in_seconds"} {
		if n, ok := f[key].(float64); ok && n > 0 {
			return time.Duration(min(n, limitRestMax.Seconds())) * time.Second
		}
	}
	for _, key := range []string{"resets_at", "resets_after"} {
		switch v := f[key].(type) {
		case float64:
			if at := time.Unix(int64(v), 0); at.After(now) {
				return at.Sub(now)
			}
		case string:
			if at, err := time.Parse(time.RFC3339, v); err == nil && at.After(now) {
				return at.Sub(now)
			}
		}
	}
	return 0
}

// limitedPages remembers which account a page belonged to when it ran out. The
// page keeps that account's token until it reloads, so a later refusal in
// another tab must not be blamed on the account the customer was moved to.
type limitedPages struct {
	mu    sync.Mutex
	pages map[[32]byte]limitedPage
}

type limitedPage struct {
	accountID int
	at        time.Time
	chosen    bool // the customer changed the server; the account is not out of messages
}

var limitedTabs = &limitedPages{pages: map[[32]byte]limitedPage{}}

func (l *limitedPages) owner(auth string, fallback int) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if page, ok := l.pages[sha256.Sum256([]byte(auth))]; ok && auth != "" && time.Since(page.at) < 2*limitRestMax {
		return page.accountID
	}
	return fallback
}

func (l *limitedPages) add(auth string, accountID int) { l.put(auth, accountID, false) }

func (l *limitedPages) addChosen(auth string, accountID int) { l.put(auth, accountID, true) }

func (l *limitedPages) wasChosen(auth string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.pages[sha256.Sum256([]byte(auth))].chosen
}

func (l *limitedPages) put(auth string, accountID int, chosen bool) {
	if auth == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, page := range l.pages {
		if time.Since(page.at) >= 2*limitRestMax {
			delete(l.pages, key)
		}
	}
	l.pages[sha256.Sum256([]byte(auth))] = limitedPage{accountID, time.Now(), chosen}
}

// moveOnUsageLimit rests an account that ran out of messages and gives the
// customer another one. It answers the request itself only when that worked;
// otherwise ChatGPT's own message is shown as before.
func moveOnUsageLimit(w http.ResponseWriter, r *http.Request, cfg Config, resp *http.Response, acc ToolAccount, sessionToken, username, path string) bool {
	if !usesPanelAccountMode(cfg) || acc.ID <= 0 || sessionToken == "" || resp.StatusCode != http.StatusTooManyRequests || !isBillableChat(r, path) {
		return false
	}
	raw, _ := io.ReadAll(io.LimitReader(upstreamBodyReader(resp), limitBodyMax))
	resp.Body.Close()
	resp.Header.Del("Content-Encoding")
	resp.Body = io.NopCloser(bytes.NewReader(raw))
	rest, code, hit := usageLimit(resp.StatusCode, raw, time.Now())
	if !hit {
		log.Printf("[LIMIT] 429 is not a message limit account=%d code=%q", acc.ID, code)
		return false
	}
	if !moveCustomer(cfg, acc, sessionToken, username, r.Header.Get("Authorization"), rest, code) {
		return false
	}
	writeAccountMoved(w, false)
	return true
}

// moveCustomer rests the account and pins the session to another one that has messages left.
func moveCustomer(cfg Config, acc ToolAccount, sessionToken, username, auth string, rest time.Duration, code string) bool {
	db, err := openPanelDB(cfg)
	if err != nil {
		return false
	}
	restPanelAccount(db, acc.ID, time.Now().Add(rest), code)
	log.Printf("[LIMIT] account '%s' (ID:%d) out of messages code=%q rest=%s user=%s", acc.Name, acc.ID, code, rest, username)
	var websiteID int
	if db.QueryRow(`SELECT website_id FROM live_sessions WHERE session_token=?`, sessionToken).Scan(&websiteID) != nil || websiteID <= 0 {
		return false
	}
	next, err := pickPanelAccount(cfg, websiteID, username, acc.ID, false)
	if err != nil {
		log.Printf("[LIMIT] no other account with messages user=%s: %v", username, err)
		return false
	}
	pinPanelAccount(cfg, sessionToken, next, 0, false, "", "", "")
	limitedTabs.add(auth, acc.ID)
	_, _ = db.Exec(`INSERT INTO switch_events (website_id, username, from_account_name, to_account_name, reason, switched_at) VALUES (?,?,?,?,?,?)`,
		websiteID, username, acc.Name, next.Name, "message limit, resting "+strconv.Itoa(int(rest.Minutes()))+" min", time.Now().UTC().Format(time.RFC3339))
	log.Printf("[LIMIT] moved user=%s '%s' -> '%s'", username, acc.Name, next.Name)
	return true
}

func writeAccountMoved(w http.ResponseWriter, chosen bool) {
	kind, message := "limit", "This account is out of messages. Reload to continue on another account."
	if chosen {
		kind, message = "chosen", "The server was changed. Reload to continue."
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set(accountSwitchHdr, kind)
	w.WriteHeader(http.StatusTooManyRequests)
	_, _ = w.Write([]byte(`{"detail":{"message":"` + message + `","code":"account_switched"}}`))
}

// accountMovedScript tells the customer what happened. The page still belongs to
// the old account, so it has to be opened again before writing. It reloads by
// itself only on an empty new chat; anywhere else text or an open chat would be lost.
func accountMovedScript() string {
	return `<script data-tm-account-switch="1">(function(){
if(window.__tmAccountSwitch)return;window.__tmAccountSwitch=true;
function sent(input,init){
  try{
    if(init&&typeof init.body==="string")return Promise.resolve(init.body);
    if(input&&input.clone)return input.clone().text();
  }catch(e){}
  return Promise.resolve("");
}
function words(raw){
  try{
    var list=(JSON.parse(raw).messages)||[],out=[];
    list.forEach(function(m){((m.content&&m.content.parts)||[]).forEach(function(p){if(typeof p==="string"&&p)out.push(p);});});
    return out.join("\n\n");
  }catch(e){return "";}
}
function card(text,unsent,chosen){
  if(document.getElementById("tm-account-moved"))return;
  var el=document.createElement("div");el.id="tm-account-moved";
  el.style.cssText="position:fixed;inset:0;z-index:2147483647;background:rgba(15,23,42,.45);display:flex;align-items:center;justify-content:center;padding:24px;font-family:system-ui,-apple-system,Segoe UI,sans-serif;";
  var box=document.createElement("div");
  box.style.cssText="width:min(460px,92vw);background:#fff;color:#0f172a;border-radius:20px;box-shadow:0 24px 60px rgba(15,23,42,.18);padding:28px;";
  var h=document.createElement("h1");h.textContent=chosen?"Server changed":"Moved to another account";h.style.cssText="font-size:21px;line-height:1.3;font-weight:700;margin:0 0 10px;color:#0f172a;";
  var p=document.createElement("p");p.textContent=chosen?"You changed the server in another tab. Your last message was not sent. Start a new chat to continue.":"This ChatGPT account has reached its message limit. "+(unsent?"Your last message was not sent. ":"")+"Start a new chat to continue. Your chats here will be back when the limit resets.";p.style.cssText="font-size:15px;line-height:1.55;margin:0 0 16px;color:#475569;";
  box.appendChild(h);box.appendChild(p);
  if(text){
    var t=document.createElement("textarea");t.readOnly=true;t.value=text;t.setAttribute("aria-label","Your unsent message");
    t.style.cssText="width:100%;box-sizing:border-box;height:96px;border:1px solid #cbd5e1;border-radius:10px;padding:10px;font-size:14px;color:#0f172a;background:#f8fafc;margin:0 0 16px;resize:vertical;";
    box.appendChild(t);
  }
  var row=document.createElement("div");row.style.cssText="display:flex;gap:10px;justify-content:flex-end;";
  function button(label,main){var b=document.createElement("button");b.type="button";b.textContent=label;b.style.cssText="border-radius:999px;padding:10px 18px;font-size:14px;font-weight:600;cursor:pointer;"+(main?"background:#0f172a;color:#fff;border:1px solid #0f172a;":"background:#fff;color:#0f172a;border:1px solid #cbd5e1;");row.appendChild(b);return b;}
  if(text){var c=button("Copy message",false);c.onclick=function(){var ok=function(){c.textContent="Copied";};if(navigator.clipboard&&navigator.clipboard.writeText){navigator.clipboard.writeText(text).then(ok).catch(function(){t.select();});}else{t.select();try{document.execCommand("copy");ok();}catch(e){}}};}
  if(!unsent)button("Keep reading",false).onclick=function(){el.remove();};
  button("Start new chat",true).onclick=function(){location.href="/";};
  box.appendChild(row);el.appendChild(box);(document.body||document.documentElement).appendChild(el);
}
function draft(){
  var c=document.querySelector("#prompt-textarea")||document.querySelector("main textarea");
  return c?String(c.value||c.innerText||"").trim():"";
}
var told=false;
function usedUp(){
  if(told)return;told=true;
  var text=draft(),last=0;
  try{last=Number(sessionStorage.getItem("tm-account-moved")||0);}catch(e){}
  if(location.pathname==="/"&&!text&&Date.now()-last>120000){
    try{sessionStorage.setItem("tm-account-moved",String(Date.now()));}catch(e){}
    location.replace("/");return;
  }
  card(text,false);
}
var orig=window.fetch;
window.fetch=function(input,init){
  var url=String(typeof input==="string"?input:(input&&input.url)||input||"");
  if(url.indexOf("/backend-api/f/conversation")===-1||url.indexOf("prepare")!==-1)return orig.apply(this,arguments).then(function(res){
    try{if(res&&res.headers&&res.headers.get("` + accountSwitchHdr + `")==="usage")usedUp();}catch(e){}
    return res;
  });
  var body=sent(input,init);
  return orig.apply(this,arguments).then(function(res){
    var kind=res&&res.headers&&res.headers.get("` + accountSwitchHdr + `");
    if(kind)body.catch(function(){return "";}).then(function(raw){card(words(raw),true,kind==="chosen");});
    return res;
  });
};
})();</script>`
}
