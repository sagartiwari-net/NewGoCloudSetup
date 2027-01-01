package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// siteState holds slots for ONE websites.id only. Never shared across hosts.
type siteState struct {
	mu        sync.RWMutex
	websiteID int
	slots     []*slotRuntime
	byID      map[int]*slotRuntime
	lastErr   string
	fetchedAt time.Time
}

type hostWidCache struct {
	wid int
	at  time.Time
}

// poolHub isolates Semrush cookies/slots by Host → websites.id.
// Public hosts NEVER fall back to defaultWid (owner). That was the Pride leak.
type poolHub struct {
	mu         sync.Mutex
	byWid      map[int]*siteState
	hostMu     sync.Mutex
	hostToWid  map[string]hostWidCache
	defaultWid int // localhost / empty Host only
}

func newPoolHub(defaultWid int) *poolHub {
	return &poolHub{
		byWid:      map[int]*siteState{},
		hostToWid:  map[string]hostWidCache{},
		defaultWid: defaultWid,
	}
}

func normalizeRequestHost(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	if i := strings.Index(h, ":"); i >= 0 {
		h = h[:i]
	}
	return h
}

func (h *poolHub) isLocalHost(host string) bool {
	return host == "" || host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func (h *poolHub) site(wid int) *siteState {
	if wid <= 0 {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.byWid[wid]
	if st == nil {
		st = &siteState{websiteID: wid, byID: map[int]*slotRuntime{}}
		h.byWid[wid] = st
	}
	return st
}

func (h *poolHub) knownWids() []int {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]int, 0, len(h.byWid))
	for wid := range h.byWid {
		out = append(out, wid)
	}
	return out
}

// resolveWebsiteID maps Host → websites.id via panel. No cross-tenant fallback.
func (h *poolHub) resolveWebsiteID(host string) (int, error) {
	host = normalizeRequestHost(host)
	if h.isLocalHost(host) {
		if h.defaultWid > 0 {
			return h.defaultWid, nil
		}
		return 0, fmt.Errorf("no default website_id for localhost")
	}

	h.hostMu.Lock()
	if c, ok := h.hostToWid[host]; ok && time.Since(c.at) < 5*time.Minute && c.wid > 0 {
		wid := c.wid
		h.hostMu.Unlock()
		return wid, nil
	}
	h.hostMu.Unlock()

	q := url.Values{}
	q.Set("host", host)
	endpoint := fmt.Sprintf("%s/api/internal/semrush-official-pool/slots?%s", strings.TrimRight(panelAPIURL, "/"), q.Encode())
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, err
	}
	if panelAPISecret != "" {
		req.Header.Set("X-Panel-Secret", panelAPISecret)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return 0, fmt.Errorf("panel host lookup status %d for %s", resp.StatusCode, host)
	}
	var payload struct {
		WebsiteID int        `json:"website_id"`
		Slots     []poolSlot `json:"slots"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return 0, err
	}
	if payload.WebsiteID <= 0 {
		return 0, fmt.Errorf("no website row for host %s", host)
	}
	h.hostMu.Lock()
	h.hostToWid[host] = hostWidCache{wid: payload.WebsiteID, at: time.Now()}
	h.hostMu.Unlock()
	// Seed this site's slot cache from the same response (empty = isolated empty, not owner).
	h.applySlots(payload.WebsiteID, payload.Slots)
	return payload.WebsiteID, nil
}

func (h *poolHub) applySlots(wid int, slots []poolSlot) {
	st := h.site(wid)
	if st == nil {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	nextList := make([]*slotRuntime, 0, len(slots))
	nextMap := make(map[int]*slotRuntime, len(slots))
	now := time.Now()
	for _, s := range slots {
		s.Cookie = sanitizeSlotCookie(s.Cookie)
		if strings.TrimSpace(s.Cookie) == "" {
			continue
		}
		if prev, exists := st.byID[s.ID]; exists {
			cookieChanged := prev.slot.Cookie != s.Cookie
			proxyChanged := prev.slot.Proxy != s.Proxy
			prev.slot = s
			prev.ssoJWT = extractCookieValue(s.Cookie, "SSO-JWT")
			prev.deviceFP = computeDeviceFP(s.Cookie)
			if cookieChanged || proxyChanged {
				// A new cookie or proxy is used at once, without waiting out the old failure.
				prev.downUntil = time.Time{}
				prev.proxyFailed = false
				prev.activatedAt = time.Time{}
			} else if prev.downUntil.Before(now) {
				prev.downUntil = time.Time{}
			}
			nextList = append(nextList, prev)
			nextMap[s.ID] = prev
		} else {
			rt := &slotRuntime{
				slot:     s,
				ssoJWT:   extractCookieValue(s.Cookie, "SSO-JWT"),
				deviceFP: computeDeviceFP(s.Cookie),
			}
			nextList = append(nextList, rt)
			nextMap[s.ID] = rt
		}
	}
	st.slots = nextList
	st.byID = nextMap
	st.lastErr = ""
	st.fetchedAt = now
}

func (h *poolHub) refreshWid(wid int) {
	st := h.site(wid)
	if st == nil {
		return
	}
	endpoint := fmt.Sprintf("%s/api/internal/semrush-official-pool/slots?website_id=%d", strings.TrimRight(panelAPIURL, "/"), wid)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return
	}
	if panelAPISecret != "" {
		req.Header.Set("X-Panel-Secret", panelAPISecret)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		st.mu.Lock()
		st.lastErr = err.Error()
		st.mu.Unlock()
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		st.mu.Lock()
		st.lastErr = fmt.Sprintf("panel status %d", resp.StatusCode)
		st.mu.Unlock()
		return
	}
	var payload struct {
		WebsiteID int        `json:"website_id"`
		Slots     []poolSlot `json:"slots"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return
	}
	h.applySlots(wid, payload.Slots)
}

// forHost returns the isolated site pool for this request Host (refresh if stale).
func (h *poolHub) forHost(host string) (*siteState, error) {
	wid, err := h.resolveWebsiteID(host)
	if err != nil {
		return nil, err
	}
	st := h.site(wid)
	st.mu.RLock()
	stale := time.Since(st.fetchedAt) > 3*time.Second
	st.mu.RUnlock()
	if stale {
		h.refreshWid(wid)
	}
	return st, nil
}

func (h *poolHub) refreshAllKnown() {
	for _, wid := range h.knownWids() {
		h.refreshWid(wid)
	}
	if h.defaultWid > 0 {
		h.refreshWid(h.defaultWid)
	}
}

func (st *siteState) pickSlot(preferredID int, exclude map[int]bool) *slotRuntime {
	if st == nil {
		return nil
	}
	st.mu.RLock()
	defer st.mu.RUnlock()
	now := time.Now()

	if preferredID != 0 && !exclude[preferredID] {
		if rt, ok := st.byID[preferredID]; ok && rt.downUntil.Before(now) {
			return rt
		}
	}

	var best *slotRuntime
	for _, rt := range st.slots {
		if exclude[rt.slot.ID] || rt.downUntil.After(now) {
			continue
		}
		if best == nil {
			best = rt
			continue
		}
		bFlight := atomic.LoadInt64(&best.inFlight)
		rFlight := atomic.LoadInt64(&rt.inFlight)
		if rFlight < bFlight || (rFlight == bFlight && atomic.LoadInt64(&rt.totalHits) < atomic.LoadInt64(&best.totalHits)) {
			best = rt
		}
	}
	return best
}

func (st *siteState) markSlotDown(rt *slotRuntime, reason, panelUser, panelIP string) {
	if st == nil || rt == nil {
		return
	}
	st.mu.Lock()
	rt.downUntil = time.Now().Add(45 * time.Second)
	rt.proxyFailed = false
	st.mu.Unlock()
	// Transient transport failures: keep trying other slots locally.
	// Do NOT tell panel to mark the mapped/pool cookie logged_out/disabled.
	if isSoftSlotFailure(reason) {
		log.Printf("[SMO] soft slot-down wid=%d slot=%d reason=%s (no panel kill)", st.websiteID, rt.slot.ID, reason)
		return
	}
	notifyPanelFailover(st.websiteID, rt, reason, panelUser, panelIP)
}

// isProxyError reports whether the connection failed at the account's proxy
// (wrong login, expired, switched off), before the site was reached.
func isProxyError(err error) bool {
	if err == nil {
		return false
	}
	e := strings.ToLower(err.Error())
	return strings.Contains(e, "socks connect") ||
		strings.Contains(e, "proxyconnect") ||
		strings.Contains(e, "proxy authentication required")
}

func (st *siteState) setProxyFailed(rt *slotRuntime, failed bool) {
	st.mu.Lock()
	rt.proxyFailed = failed
	st.mu.Unlock()
}

// allProxiesFailed is true when the website has accounts and each one is set aside
// because of its proxy.
func (st *siteState) allProxiesFailed() bool {
	if st == nil {
		return false
	}
	st.mu.RLock()
	defer st.mu.RUnlock()
	now := time.Now()
	for _, rt := range st.slots {
		if !rt.proxyFailed || rt.downUntil.Before(now) {
			return false
		}
	}
	return len(st.slots) > 0
}

func isSoftSlotFailure(reason string) bool {
	r := strings.ToLower(strings.TrimSpace(reason))
	return strings.HasPrefix(r, "network_error") ||
		strings.HasPrefix(r, "multilogin_")
}

func (st *siteState) slotCount() int {
	if st == nil {
		return 0
	}
	st.mu.RLock()
	defer st.mu.RUnlock()
	n := 0
	now := time.Now()
	for _, rt := range st.slots {
		if rt.downUntil.Before(now) {
			n++
		}
	}
	return n
}

func (st *siteState) hasSlot(id int) bool {
	if st == nil {
		return false
	}
	st.mu.RLock()
	defer st.mu.RUnlock()
	_, ok := st.byID[id]
	return ok
}

func (st *siteState) publicSlots(currentID int) []map[string]any {
	if st == nil {
		return nil
	}
	st.mu.RLock()
	defer st.mu.RUnlock()
	now := time.Now()
	out := make([]map[string]any, 0, len(st.slots))
	idx := 1
	for _, rt := range st.slots {
		if rt.downUntil.After(now) {
			continue
		}
		out = append(out, map[string]any{
			"id":      rt.slot.ID,
			"name":    fmt.Sprintf("Server %d", idx),
			"current": rt.slot.ID == currentID,
		})
		idx++
	}
	return out
}

func (st *siteState) showLimitForSlot(sid int) (bool, bool) {
	if st == nil {
		return true, false
	}
	st.mu.RLock()
	defer st.mu.RUnlock()
	rt, ok := st.byID[sid]
	if !ok {
		return true, false
	}
	return rt.slot.ShowLimit, true
}

func (st *siteState) needsActivate(rt *slotRuntime) bool {
	if st == nil || rt == nil {
		return false
	}
	st.mu.RLock()
	defer st.mu.RUnlock()
	return time.Since(rt.activatedAt) > 5*time.Minute
}

func (st *siteState) setActivated(rt *slotRuntime) {
	if st == nil || rt == nil {
		return
	}
	st.mu.Lock()
	rt.activatedAt = time.Now()
	st.mu.Unlock()
}
