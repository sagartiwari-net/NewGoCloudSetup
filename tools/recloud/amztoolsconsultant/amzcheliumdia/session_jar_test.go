package main

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// The provider starts one Helium session per browser. Two customers on the same
// panel account must each keep their own, or one is refused what the other opened.
func TestEachCustomerKeepsTheirOwnProviderSession(t *testing.T) {
	made := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sid := ""
		if c, err := r.Cookie("dsik"); err == nil {
			sid = c.Value
		}
		if sid == "" {
			made++
			sid = "s" + strconv.Itoa(made)
			http.SetCookie(w, &http.Cookie{Name: "dsik", Value: sid, Path: "/"})
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"session":"` + sid + `"}`))
	}))
	defer upstream.Close()

	cfg := Config{TargetURL: upstream.URL}
	acc := ToolAccount{ID: 987654, Cookie: "PHPSESSID=saved"}
	ask := func(customer string) string {
		req := httptest.NewRequest(http.MethodGet, "http://amzchelium.upays.in/api/v1/x", nil)
		req.AddCookie(&http.Cookie{Name: "ct_session", Value: customer})
		rr := httptest.NewRecorder()
		proxyUpstream(rr, req, cfg, acc)
		return strings.TrimSpace(rr.Body.String())
	}
	first, second := ask("customer-a"), ask("customer-b")
	if first == second {
		t.Fatalf("two customers shared one provider session: %s", first)
	}
	if again := ask("customer-a"); again != first {
		t.Fatalf("customer lost their session: %s then %s", first, again)
	}
}
