package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// rejectingSocks is a SOCKS5 proxy that refuses every username/password.
func rejectingSocks(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				h := make([]byte, 2)
				if _, err := io.ReadFull(c, h); err != nil {
					return
				}
				_, _ = io.ReadFull(c, make([]byte, int(h[1])))
				_, _ = c.Write([]byte{5, 2})
				_, _ = c.Read(make([]byte, 512))
				_, _ = c.Write([]byte{1, 1})
			}()
		}
	}()
	return ln.Addr().String()
}

func TestRejectedProxyShowsProxyProblem(t *testing.T) {
	addr := rejectingSocks(t)
	slot := func(id int, user string) poolSlot {
		return poolSlot{ID: id, SourceType: "account_pool", Cookie: "SSO-JWT=abcdefghijkl", Proxy: "socks5://" + user + ":wrong@" + addr}
	}
	slots := []poolSlot{slot(-1, "u"), slot(-2, "u")}
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"website_id": 7, "slots": slots})
	}))
	defer panel.Close()
	oldURL, oldHub, oldGate := panelAPIURL, hub, gate
	defer func() { panelAPIURL, hub, gate = oldURL, oldHub, oldGate }()
	panelAPIURL, hub, gate = panel.URL, newPoolHub(0), nil

	get := func() string {
		r := httptest.NewRequest("GET", "http://smrspro.example.test/projects/", nil)
		r.Header.Set("Accept", "text/html")
		w := httptest.NewRecorder()
		handleProxy(w, r)
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("status %d", w.Code)
		}
		return w.Body.String()
	}
	for i := 0; i < 2; i++ { // the failing request itself, and one while the accounts are set aside
		body := get()
		if !strings.Contains(body, "<h1>Proxy problem</h1>") || strings.Contains(body, "Refreshing") || strings.Contains(body, addr) {
			t.Fatalf("request %d: wrong page: %s", i, body)
		}
	}

	// One account set aside for another reason: waiting can help, so keep the waiting page.
	st := hub.site(7)
	st.setProxyFailed(st.byID[-1], false)
	if body := get(); !strings.Contains(body, "Refreshing Session") {
		t.Fatal("mixed failures must keep the waiting page")
	}

	// A new proxy saved in the panel is used at once.
	hub.applySlots(7, []poolSlot{slot(-1, "new"), slot(-2, "u")})
	if rt := st.pickSlot(0, nil); rt == nil || rt.slot.ID != -1 {
		t.Fatal("account with a new proxy should be usable immediately")
	}
	if st.byID[-2].downUntil.Before(time.Now()) {
		t.Fatal("account with the old proxy should stay set aside")
	}
}
