package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Customers can pick the ChatGPT account themselves. They see "Server 1", "Server 2", never an
// account name. The choice becomes their home, so it is kept on the next visit, and the automatic
// move on a logout or a message limit works from there as before.

type serverChoice struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Current bool   `json:"current"`
	State   string `json:"state"` // "", "limit" or "down"
}

// websiteServers lists the accounts of one website in a fixed order, so a server keeps its number.
func websiteServers(cfg Config, websiteID int) ([]ToolAccount, map[int]string, error) {
	accounts, err := listActivePanelAccounts(cfg, websiteID, 0)
	if err != nil {
		return nil, nil, err
	}
	sort.Slice(accounts, func(i, j int) bool { return accounts[i].ID < accounts[j].ID })
	db, err := openPanelDB(cfg)
	if err != nil {
		return nil, nil, err
	}
	resting := map[int]string{}
	if ensureAssignTables(db) == nil {
		resting = restingAccounts(db, accounts, time.Now())
	}
	return accounts, resting, nil
}

// knownDown uses only the last answer. Listing the servers never asks ChatGPT.
func knownDown(acc ToolAccount) bool {
	ok, _, at := sessionCheckFor(acc).read()
	return !at.IsZero() && !ok && time.Since(at) < sessionCheckStale
}

func serversHandler(w http.ResponseWriter, r *http.Request) {
	cfg := loadConfig()
	if rejectIfIPBlocked(w, r, cfg) {
		return
	}
	answer := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	refuse := func(status int, code string) { answer(status, map[string]string{"error": code}) }
	if !usesPanelAccountMode(cfg) {
		answer(http.StatusOK, map[string]any{"servers": []serverChoice{}})
		return
	}
	username, err := panelSessionUsername(r)
	if err != nil {
		refuse(http.StatusUnauthorized, "session_expired")
		return
	}
	if rejectPanelDevice(w, r, cfg) {
		return
	}
	cookie, _ := r.Cookie("ct_session")
	db, err := openPanelDB(cfg)
	if err != nil {
		refuse(http.StatusServiceUnavailable, "try_again")
		return
	}
	var websiteID, current int
	if db.QueryRow(`SELECT website_id, assigned_account_id FROM live_sessions WHERE session_token=?`, cookie.Value).Scan(&websiteID, &current) != nil ||
		websiteID <= 0 || !panelWebsiteSameTool(db, cfg.PublicHost, websiteID) {
		refuse(http.StatusForbidden, "session_expired")
		return
	}
	accounts, resting, err := websiteServers(cfg, websiteID)
	if err != nil {
		refuse(http.StatusServiceUnavailable, "try_again")
		return
	}

	if r.Method == http.MethodGet {
		servers := []serverChoice{}
		for i, acc := range accounts {
			s := serverChoice{ID: acc.ID, Name: fmt.Sprintf("Server %d", i+1), Current: acc.ID == current}
			if resting[acc.ID] != "" {
				s.State = "limit"
			} else if knownDown(acc) {
				s.State = "down"
			}
			servers = append(servers, s)
		}
		answer(http.StatusOK, map[string]any{"servers": servers})
		return
	}
	if r.Method != http.MethodPost {
		refuse(http.StatusMethodNotAllowed, "method")
		return
	}

	wanted, _ := strconv.Atoi(r.URL.Query().Get("id"))
	var from string
	var next ToolAccount
	for _, acc := range accounts {
		if acc.ID == wanted {
			next = acc
		}
		if acc.ID == current {
			from = acc.Name
		}
	}
	switch {
	case next.ID == 0:
		refuse(http.StatusNotFound, "down")
		return
	case next.ID == current:
		answer(http.StatusOK, map[string]bool{"ok": true})
		return
	case resting[next.ID] != "":
		refuse(http.StatusConflict, "limit")
		return
	}
	// An account whose proxy does not answer counts as alive elsewhere; here it would be a bad choice.
	if ok, reason := sessionAliveWithin(cfg, next, sessionCheckFailed); !ok || strings.HasPrefix(reason, "probe_dial_soft") {
		log.Printf("[SERVER] refused user=%s '%s' (ID:%d): %s", username, next.Name, next.ID, strings.SplitN(reason, ":", 2)[0])
		refuse(http.StatusConflict, "down")
		return
	}
	pinPanelAccount(cfg, cookie.Value, next, 0, false, "", "", "")
	now := time.Now()
	if ensureAssignTables(db) == nil {
		saveUserAccount(db, websiteID, username, userAccount{found: true, home: next.ID}, now)
	}
	limitedTabs.addChosen(r.Header.Get("Authorization"), current)
	_, _ = db.Exec(`INSERT INTO switch_events (website_id, username, from_account_name, to_account_name, reason, switched_at) VALUES (?,?,?,?,?,?)`,
		websiteID, username, from, next.Name, "customer changed server", now.UTC().Format(time.RFC3339))
	log.Printf("[SERVER] user=%s chose '%s' -> '%s'", username, from, next.Name)
	answer(http.StatusOK, map[string]bool{"ok": true})
}

// serverSwitchScript shows the button only when there is something to choose.
func serverSwitchScript() string {
	return `<script data-tm-servers="1">(function(){
if(window.__tmServers||window.top!==window)return;window.__tmServers=true;
var servers=[],busy=false,ui=null;
var CSS=':host{all:initial}'
+'.dock{position:fixed;top:11px;right:170px;z-index:2147483640;font:600 12px/1.2 system-ui,-apple-system,Segoe UI,Roboto,sans-serif}'
+'.row{display:flex;align-items:center;gap:8px}'
+'button{font:inherit;cursor:pointer}button:focus-visible{outline:2px solid #10b981;outline-offset:2px}'
+'.hint{background:#fff;color:#111827;border:1px solid #d1d5db;border-radius:999px;padding:7px 12px;white-space:nowrap}'
+'.btn{display:flex;align-items:center;gap:6px;background:#111827;color:#f9fafb;border:1px solid #374151;border-radius:999px;padding:7px 12px;white-space:nowrap}'
+'.dot{width:7px;height:7px;border-radius:50%;background:#10b981}'
+'.menu{position:absolute;right:0;top:38px;width:230px;box-sizing:border-box;background:#111827;color:#f9fafb;border:1px solid #374151;border-radius:12px;padding:5px;box-shadow:0 10px 28px rgba(0,0,0,.38)}'
+'.menu[hidden]{display:none}.list{max-height:50vh;overflow:auto}'
+'.item{width:100%;display:flex;justify-content:space-between;gap:8px;background:transparent;color:inherit;border:0;border-radius:8px;padding:9px 10px;text-align:left}'
+'.item:hover:not(:disabled),.item.cur{background:#1f2937}.item:disabled{cursor:default}.item:disabled:not(.cur){opacity:.6}'
+'.tag{color:#9ca3af;font-weight:500}.cur .tag{color:#34d399}.warn{color:#fbbf24}'
+'.note{margin:5px 10px 7px;color:#9ca3af;font-weight:500;line-height:1.45}.note.bad{color:#fbbf24}'
+'@media(max-width:900px){.dock{top:60px;right:10px}}';
var NOTE="Each server has its own chats. Changing it opens a new chat.";
function build(){
  var el=document.createElement("div");el.id="tm-servers";
  var root=el.attachShadow({mode:"open"});
  root.innerHTML="<style>"+CSS+"</"+"style><div class='dock'><div class='row'><button type='button' class='hint'>Change Server 👉🏻</button><button type='button' class='btn' aria-haspopup='true'><span class='dot'></span><span class='now'></span><span>▾</span></button></div><div class='menu' hidden><div class='list'></div><p class='note' role='status'></p></div></div>";
  var q=function(s){return root.querySelector(s);};
  ui={el:el,menu:q(".menu"),list:q(".list"),note:q(".note"),now:q(".now"),btn:q(".btn")};
  var toggle=function(){var show=ui.menu.hidden;if(busy)return;open(show);if(show){say(NOTE,false);load();}};
  q(".hint").onclick=toggle;ui.btn.onclick=toggle;
}
function open(show){ui.menu.hidden=!show;ui.btn.setAttribute("aria-expanded",String(show));}
function say(text,bad){ui.note.textContent=text;ui.note.className="note"+(bad?" bad":"");}
function paint(){
  if(servers.length<2){if(ui&&ui.el.isConnected)ui.el.remove();return;}
  if(!ui)build();
  if(!ui.el.isConnected)document.documentElement.appendChild(ui.el);
  ui.now.textContent="Server";ui.list.textContent="";
  servers.forEach(function(s){
    if(s.current)ui.now.textContent=s.name;
    var b=document.createElement("button"),n=document.createElement("span"),t=document.createElement("span");
    b.type="button";b.className="item"+(s.current?" cur":"");b.disabled=busy||s.current||s.state==="limit";
    n.textContent=s.name;t.className="tag"+(s.state&&!s.current?" warn":"");
    t.textContent=s.current?"Active":s.state==="limit"?"Limit reached":s.state==="down"?"Not working":"Switch";
    b.appendChild(n);b.appendChild(t);b.onclick=function(){choose(s);};ui.list.appendChild(b);
  });
}
function load(){
  return window.fetch("/api/servers",{credentials:"same-origin",cache:"no-store"}).then(function(r){return r.ok?r.json():null;})
    .then(function(d){if(d&&Array.isArray(d.servers)&&!busy){servers=d.servers;paint();}}).catch(function(){});
}
function draft(){var c=document.querySelector("#prompt-textarea");return c?String(c.value||c.innerText||"").trim():"";}
function choose(s){
  if(busy||(draft()&&!window.confirm("Your unsent message will be lost. Change server?")))return;
  busy=true;paint();say("Changing to "+s.name+"…",false);
  // The token tells the proxy which account this page, and other open tabs, belong to.
  var token=window.fetch("/api/auth/session",{credentials:"same-origin",cache:"no-store"}).then(function(r){return r.json();})
    .then(function(d){return d&&d.accessToken||"";}).catch(function(){return "";});
  Promise.race([token,new Promise(function(done){setTimeout(function(){done("");},4000);})]).then(function(t){
    return window.fetch("/api/servers?id="+encodeURIComponent(s.id),{method:"POST",credentials:"same-origin",headers:t?{Authorization:"Bearer "+t}:{}});
  }).then(function(r){return r.json();}).then(function(d){
    if(d&&d.ok){location.href="/";return;}
    fail(d&&d.error==="limit"?s.name+" has reached its message limit. Choose another server.":d&&d.error==="down"?s.name+" is not working right now. Choose another server.":"Could not change the server. Try again.");
  }).catch(function(){fail("Could not change the server. Try again.");});
}
function fail(text){busy=false;load();paint();say(text,true);}
document.addEventListener("click",function(e){if(ui&&!busy&&e.target!==ui.el)open(false);},true);
document.addEventListener("keydown",function(e){if(e.key==="Escape"&&ui&&!busy)open(false);});
// ChatGPT's page can replace everything on it while it starts.
setInterval(function(){if(servers.length>1&&ui&&!ui.el.isConnected)document.documentElement.appendChild(ui.el);},1500);
if(document.readyState==="loading")document.addEventListener("DOMContentLoaded",load);else load();
})();</script>`
}
