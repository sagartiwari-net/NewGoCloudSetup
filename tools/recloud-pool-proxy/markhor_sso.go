package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Markhor Semrush (sm01/sm02) needs the same path as markhsm1/markhsm2:
// 1) warm portal /member/ + tool root from this IP (SSO)
// 2) complete /__mh/b/c + /__mh/b/e to get short-lived mh_bp
// Without that, upstream serves "One moment" then "You have been signed out".

var markhorSlotJars sync.Map // slotID -> extra Cookie header (mh_bp, SSO crumbs)

// markhorSpentSessions tracks PHPSESSID|site (sm01/sm02) pairs that completed one
// successful /__mh/b/e enroll. Markhor rejects a second enroll on the same site with {"out":1}.
var markhorSpentSessions sync.Map // sid|site -> true

func markhorSpentSessionKey(sid, toolOrigin string) string {
	sid = strings.TrimSpace(sid)
	if sid == "" {
		return ""
	}
	return sid + "|" + markhorSiteCode(toolOrigin)
}

func markhorClearSpentForSession(sid string) {
	sid = strings.TrimSpace(sid)
	if sid == "" {
		return
	}
	prefix := sid + "|"
	markhorSpentSessions.Range(func(key, _ any) bool {
		if k, ok := key.(string); ok && strings.HasPrefix(k, prefix) {
			markhorSpentSessions.Delete(k)
		}
		return true
	})
}

func markhorBLBodySpent(raw []byte) bool {
	low := strings.ToLower(string(raw))
	return strings.Contains(low, `"out":1`) ||
		strings.Contains(low, `"out": 1`) ||
		strings.Contains(low, `"error":"signed_out"`) ||
		strings.Contains(low, "signed_out")
}

func isMarkhorUpstream(upstreamURL string) bool {
	return strings.Contains(strings.ToLower(upstreamURL), "markhorseotool.com")
}

func markhorCookieHeaderHas(header, name string) bool {
	name = strings.ToLower(strings.TrimSpace(name)) + "="
	for _, part := range strings.Split(header, ";") {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(part)), name) {
			return true
		}
	}
	return false
}

func mergeMarkhorCookieHeaders(base, overlay string) string {
	order := []string{}
	vals := map[string]string{}
	add := func(hdr string) {
		for _, part := range strings.Split(hdr, ";") {
			part = strings.TrimSpace(part)
			if part == "" || !strings.Contains(part, "=") {
				continue
			}
			name, value, _ := strings.Cut(part, "=")
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			if _, ok := vals[name]; !ok {
				order = append(order, name)
			}
			vals[name] = strings.TrimSpace(value)
		}
	}
	add(base)
	add(overlay)
	parts := make([]string, 0, len(order))
	for _, name := range order {
		parts = append(parts, name+"="+vals[name])
	}
	return strings.Join(parts, "; ")
}

func absorbMarkhorSetCookies(existing string, header http.Header) string {
	if header == nil {
		return existing
	}
	order := []string{}
	vals := map[string]string{}
	addHdr := func(hdr string) {
		for _, part := range strings.Split(hdr, ";") {
			part = strings.TrimSpace(part)
			if part == "" || !strings.Contains(part, "=") {
				continue
			}
			name, value, _ := strings.Cut(part, "=")
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			if _, ok := vals[name]; !ok {
				order = append(order, name)
			}
			vals[name] = strings.TrimSpace(value)
		}
	}
	addHdr(existing)
	for _, raw := range header.Values("Set-Cookie") {
		parts := strings.Split(raw, ";")
		if len(parts) == 0 || !strings.Contains(parts[0], "=") {
			continue
		}
		name, value, _ := strings.Cut(parts[0], "=")
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		if name == "" {
			continue
		}
		expired := false
		for _, attr := range parts[1:] {
			attr = strings.TrimSpace(attr)
			if strings.EqualFold(attr, "Max-Age=0") || strings.HasPrefix(strings.ToLower(attr), "max-age=0") {
				expired = true
			}
			if len(attr) >= 8 && strings.EqualFold(attr[:8], "Expires=") {
				// treat past expires loosely — Max-Age=0 is the common clear
			}
		}
		if expired {
			delete(vals, name)
			next := order[:0]
			for _, item := range order {
				if item != name {
					next = append(next, item)
				}
			}
			order = next
			continue
		}
		if _, ok := vals[name]; !ok {
			order = append(order, name)
		}
		vals[name] = value
	}
	parts := make([]string, 0, len(order))
	for _, name := range order {
		parts = append(parts, name+"="+vals[name])
	}
	return strings.Join(parts, "; ")
}

func markhorCookieValue(header, name string) string {
	name = strings.ToLower(strings.TrimSpace(name)) + "="
	for _, part := range strings.Split(header, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(strings.ToLower(part), name) {
			_, val, _ := strings.Cut(part, "=")
			return strings.TrimSpace(val)
		}
	}
	return ""
}

func markhorSlotCookie(slot poolSlot) string {
	// Panel cookies own PHPSESSID/mht_session. Memory may only contribute mh_bp,
	// and only while it still matches the current panel session. A full overlay
	// used to keep a burned session after automation refreshed the DB cookie.
	base := clearMarkhorBrowserProof(parseCookieHeader(slot.Cookie))
	v, ok := markhorSlotJars.Load(slot.ID)
	if !ok {
		return base
	}
	overlay, _ := v.(string)
	mh := markhorCookieValue(overlay, "mh_bp")
	if mh == "" {
		return base
	}
	baseSID := markhorCookieValue(base, "PHPSESSID")
	overSID := markhorCookieValue(overlay, "PHPSESSID")
	if baseSID != "" && overSID != "" && baseSID != overSID {
		markhorSlotJars.Delete(slot.ID)
		return base
	}
	return mergeMarkhorCookieHeaders(base, "mh_bp="+mh)
}

func rememberMarkhorSlotCookie(slotID int, jar string) {
	if slotID <= 0 {
		return
	}
	// Keep session+mh_bp so we can detect PHPSESSID drift on the next request.
	markhorSlotJars.Store(slotID, jar)
}

func clearMarkhorMemoryJars() {
	markhorSlotJars.Range(func(key, _ any) bool {
		markhorSlotJars.Delete(key)
		return true
	})
}

// recoverMarkhorPreferredSlot triggers provider re-login, waits for the same Markhor
// slot to become healthy again, and re-mints mh_bp. Avoids bouncing the user to Server 1
// when sm01/sm02 enroll was one-shot-burned.
func (sm *slotManager) recoverMarkhorPreferredSlot(ctx context.Context, r *http.Request, host string, slot poolSlot, bodyBytes []byte) (poolSlot, *http.Response, []byte, bool) {
	wantID := slot.ID
	oldSID := markhorCookieValue(parseCookieHeader(slot.Cookie), "PHPSESSID")
	clearMarkhorMemoryJars()
	_, _ = sm.failover(host, slot.ID, "provider_expired", "markhor_proof_failed")

	deadline := time.Now().Add(28 * time.Second)
	var fresh poolSlot
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return poolSlot{}, nil, nil, false
		default:
		}
		time.Sleep(900 * time.Millisecond)
		slots, err := sm.refresh(host, true)
		if err != nil {
			continue
		}
		for _, s := range slots {
			if s.ID != wantID || strings.TrimSpace(s.Cookie) == "" {
				continue
			}
			newSID := markhorCookieValue(parseCookieHeader(s.Cookie), "PHPSESSID")
			if newSID == "" {
				continue
			}
			// Prefer a rotated session; accept same id only after a few seconds if panel kept it.
			if newSID != oldSID || time.Now().After(deadline.Add(-8*time.Second)) {
				fresh = s
				break
			}
		}
		if fresh.ID == wantID {
			break
		}
	}
	if fresh.ID != wantID {
		log.Printf("[RCP] Markhor recover slot=%d timed out waiting for fresh session", wantID)
		return poolSlot{}, nil, nil, false
	}

	// New PHPSESSID must be allowed to enroll once.
	if ns := markhorCookieValue(parseCookieHeader(fresh.Cookie), "PHPSESSID"); ns != "" {
		markhorClearSpentForSession(ns)
	}
	clearMarkhorMemoryJars()
	jar := refreshMarkhorProof(ctx, r, fresh)
	if !markhorCookieHeaderHas(jar, "mh_bp") {
		log.Printf("[RCP] Markhor recover slot=%d enroll still failed after refresh", wantID)
		return fresh, nil, nil, false
	}
	resp, err := forwardToSlot(r, bodyBytes, fresh)
	if err != nil || resp == nil {
		return fresh, nil, nil, false
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	rememberMarkhorSlotCookie(fresh.ID, absorbMarkhorSetCookies(markhorSlotCookie(fresh), resp.Header))
	if isMarkhorOneMomentHTML(raw) || isMarkhorSignedOutHTML(raw) || isMarkhorSignedOutJSON(raw) {
		log.Printf("[RCP] Markhor recover slot=%d still blocked after enroll", wantID)
		return fresh, nil, nil, false
	}
	log.Printf("[RCP] Markhor recover slot=%d (%s) ok — staying on preferred server", fresh.ID, fresh.Label)
	return fresh, resp, raw, true
}

func prepareMarkhorUpstreamCookie(ctx context.Context, r *http.Request, slot poolSlot) string {
	jar := markhorSlotCookie(slot)
	if !isDocumentNav(r) || strings.TrimSpace(jar) == "" {
		return jar
	}
	toolOrigin := strings.TrimRight(slot.UpstreamURL, "/")
	if toolOrigin == "" {
		return jar
	}
	// Fresh mh_bp (~3 min TTL) is enough — skip warm (same as markhsm1).
	if markhorCookieHeaderHas(jar, "mh_bp") {
		return jar
	}
	jar = warmMarkhorPortalSSO(ctx, r, jar, toolOrigin)
	jar = warmMarkhorBrowserProof(ctx, r, jar, toolOrigin)
	rememberMarkhorSlotCookie(slot.ID, jar)
	return jar
}

func clearMarkhorBrowserProof(jar string) string {
	parts := []string{}
	for _, part := range strings.Split(jar, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, _, _ := strings.Cut(part, "=")
		if strings.EqualFold(strings.TrimSpace(name), "mh_bp") {
			continue
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, "; ")
}

func refreshMarkhorProof(ctx context.Context, r *http.Request, slot poolSlot) string {
	jar := markhorSlotCookie(slot)
	// Keep a live mh_bp — clearing it and re-enrolling the same PHPSESSID always
	// returns {"out":1} and leaves the user on One moment / signed out.
	if markhorCookieHeaderHas(jar, "mh_bp") {
		return jar
	}
	toolOrigin := strings.TrimRight(slot.UpstreamURL, "/")
	jar = clearMarkhorBrowserProof(jar)
	jar = warmMarkhorPortalSSO(ctx, r, jar, toolOrigin)
	jar = warmMarkhorBrowserProof(ctx, r, jar, toolOrigin)
	rememberMarkhorSlotCookie(slot.ID, jar)
	return jar
}

func isMarkhorSignedOutJSON(body []byte) bool {
	s := strings.TrimSpace(string(body))
	if s == "" || s[0] != '{' {
		return false
	}
	low := strings.ToLower(s)
	return strings.Contains(low, `"error":"signed_out"`) ||
		strings.Contains(low, `"error": "signed_out"`) ||
		strings.Contains(low, `"out":1`) ||
		strings.Contains(low, `"out": 1`)
}

func warmMarkhorPortalSSO(ctx context.Context, r *http.Request, jar, toolOrigin string) string {
	jar = markhorWarmGET(ctx, r, jar, "https://markhorseotool.com/member/", "markhorseotool.com", "")
	toolOrigin = strings.TrimRight(strings.TrimSpace(toolOrigin), "/")
	if toolOrigin != "" {
		jar = markhorWarmGET(ctx, r, jar, toolOrigin+"/", "", "https://markhorseotool.com/member/")
	}
	return jar
}

func markhorWarmGET(ctx context.Context, r *http.Request, jar, rawURL, host, referer string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return jar
	}
	if ua := r.Header.Get("User-Agent"); ua != "" {
		req.Header.Set("User-Agent", ua)
	} else {
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36")
	}
	if lang := r.Header.Get("Accept-Language"); lang != "" {
		req.Header.Set("Accept-Language", lang)
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	if host == "" {
		if u, err := url.Parse(rawURL); err == nil {
			host = u.Host
		}
	}
	if host != "" {
		req.Host = host
		req.Header.Set("Host", host)
	}
	req.Header.Set("Cookie", jar)
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Printf("[RCP] markhor warm %s failed: %v", rawURL, err)
		return jar
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	return absorbMarkhorSetCookies(jar, resp.Header)
}

func markhorSiteCode(toolOrigin string) string {
	u, err := url.Parse(strings.TrimSpace(toolOrigin))
	if err != nil || u.Host == "" {
		return "sm01"
	}
	host := strings.ToLower(u.Hostname())
	if i := strings.Index(host, "."); i > 0 {
		return host[:i]
	}
	return host
}

func warmMarkhorBrowserProof(ctx context.Context, r *http.Request, jar, toolOrigin string) string {
	toolOrigin = strings.TrimRight(strings.TrimSpace(toolOrigin), "/")
	if toolOrigin == "" || strings.TrimSpace(jar) == "" {
		return jar
	}
	if markhorCookieHeaderHas(jar, "mh_bp") {
		return jar
	}
	sid := markhorCookieValue(jar, "PHPSESSID")
	spentKey := markhorSpentSessionKey(sid, toolOrigin)
	if spentKey != "" {
		if _, spent := markhorSpentSessions.Load(spentKey); spent {
			log.Printf("[RCP] markhor skip enroll — session already spent site=%s", markhorSiteCode(toolOrigin))
			return jar
		}
	}
	site := markhorSiteCode(toolOrigin)
	chal, ok, chalSpent := markhorBLChallenge(ctx, r, jar, toolOrigin)
	if chalSpent && spentKey != "" {
		markhorSpentSessions.Store(spentKey, true)
	}
	if !ok {
		return jar
	}
	next, ok, enrollSpent := markhorBLEnroll(ctx, r, jar, toolOrigin, site, chal)
	if enrollSpent && spentKey != "" {
		markhorSpentSessions.Store(spentKey, true)
	}
	if !ok {
		log.Printf("[RCP] markhor mh_bp enroll failed site=%s", site)
		return jar
	}
	if spentKey != "" {
		markhorSpentSessions.Store(spentKey, true)
	}
	return next
}

func markhorBLChallenge(ctx context.Context, r *http.Request, jar, toolOrigin string) (string, bool, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, toolOrigin+"/__mh/b/c", nil)
	if err != nil {
		return "", false, false
	}
	if u, err := url.Parse(toolOrigin); err == nil {
		req.Host = u.Host
		req.Header.Set("Host", u.Host)
	}
	if ua := r.Header.Get("User-Agent"); ua != "" {
		req.Header.Set("User-Agent", ua)
	} else {
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36")
	}
	req.Header.Set("Cookie", jar)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", toolOrigin)
	req.Header.Set("Referer", toolOrigin+"/")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Printf("[RCP] markhor /__mh/b/c failed: %v", err)
		return "", false, false
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	var out struct {
		C   string `json:"c"`
		Off bool   `json:"off"`
	}
	if json.Unmarshal(raw, &out) != nil || strings.TrimSpace(out.C) == "" || out.Off {
		spent := markhorBLBodySpent(raw)
		log.Printf("[RCP] markhor /__mh/b/c bad body=%q spent=%t", truncateMarkhorLog(raw, 120), spent)
		return "", false, spent
	}
	return out.C, true, false
}

func markhorBLEnroll(ctx context.Context, r *http.Request, jar, toolOrigin, site, chal string) (string, bool, bool) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return jar, false, false
	}
	x := markhorB64u(markhorPad32(priv.PublicKey.X.Bytes()))
	y := markhorB64u(markhorPad32(priv.PublicKey.Y.Bytes()))
	jwk := map[string]string{"kty": "EC", "crv": "P-256", "x": x, "y": y}
	sum := sha256.Sum256([]byte("P-256|" + x + "|" + y))
	kid := markhorB64u(sum[:])
	if len(kid) > 22 {
		kid = kid[:22]
	}
	msg := []byte("mhbl1|" + chal + "|" + site + "|" + kid)
	hash := sha256.Sum256(msg)
	rr, ss, err := ecdsa.Sign(rand.Reader, priv, hash[:])
	if err != nil {
		return jar, false, false
	}
	sig := markhorB64u(append(markhorPad32(rr.Bytes()), markhorPad32(ss.Bytes())...))
	body, _ := json.Marshal(map[string]any{"j": jwk, "c": chal, "s": sig})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, toolOrigin+"/__mh/b/e", bytes.NewReader(body))
	if err != nil {
		return jar, false, false
	}
	if u, err := url.Parse(toolOrigin); err == nil {
		req.Host = u.Host
		req.Header.Set("Host", u.Host)
	}
	if ua := r.Header.Get("User-Agent"); ua != "" {
		req.Header.Set("User-Agent", ua)
	} else {
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36")
	}
	req.Header.Set("Cookie", jar)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", toolOrigin)
	req.Header.Set("Referer", toolOrigin+"/")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Printf("[RCP] markhor /__mh/b/e failed: %v", err)
		return jar, false, false
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	jar = absorbMarkhorSetCookies(jar, resp.Header)
	var out struct {
		OK  any `json:"ok"`
		Out any `json:"out"`
		Err any `json:"err"`
	}
	_ = json.Unmarshal(raw, &out)
	if out.Out != nil || out.Err != nil {
		log.Printf("[RCP] markhor /__mh/b/e rejected body=%q", truncateMarkhorLog(raw, 160))
		return jar, false, true
	}
	if out.OK == nil && !markhorCookieHeaderHas(jar, "mh_bp") {
		spent := markhorBLBodySpent(raw)
		log.Printf("[RCP] markhor /__mh/b/e no mh_bp body=%q spent=%t", truncateMarkhorLog(raw, 160), spent)
		return jar, false, spent
	}
	log.Printf("[RCP] markhor mh_bp enroll ok site=%s", site)
	return jar, true, false
}

func markhorB64u(b []byte) string {
	return strings.TrimRight(base64.URLEncoding.EncodeToString(b), "=")
}

func markhorPad32(b []byte) []byte {
	if len(b) > 32 {
		return b[len(b)-32:]
	}
	if len(b) == 32 {
		return b
	}
	out := make([]byte, 32)
	copy(out[32-len(b):], b)
	return out
}

func truncateMarkhorLog(b []byte, n int) string {
	s := string(b)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func isMarkhorSignedOutHTML(body []byte) bool {
	if isMarkhorOneMomentHTML(body) {
		return false
	}
	// Short Markhor shell only — large Semrush HTML can embed the same strings in JS.
	if len(body) > 64<<10 {
		return false
	}
	low := strings.ToLower(string(body))
	return strings.Contains(low, "you have been signed out") ||
		strings.Contains(low, "markhor session has ended")
}
