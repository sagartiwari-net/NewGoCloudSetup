package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestPathBlocked(t *testing.T) {
	for _, p := range []string{"/api/files/x/share", "/dashboard/billing", "/dashboard/account", "/dashboard/api/requests",
		"/team/checks", "/login", "/login/code", "/api/auth/sign-out", "/api/auth/list-sessions", "/api/stripe/portal", "/api/v1/checks", "/api/support/identity", "/cms-api/users"} {
		if !pathBlocked("GET", p) {
			t.Errorf("%s should be blocked", p)
		}
	}
	for _, p := range []string{"/", "/dashboard", "/dashboard/humanize", "/dashboard/checks/abc", "/api/checks", "/api/files/x/measure", "/api/humanize", "/api/auth/get-session", "/_next/static/a.js"} {
		if pathBlocked("GET", p) {
			t.Errorf("%s should be open", p)
		}
	}
}

func TestHideSession(t *testing.T) {
	out := string(hideSession([]byte(`{"session":{"token":"tok","ipAddress":"1.2.3.4","id":"s"},"user":{"email":"o@x.y","name":"Owner","id":"u"}}`), "asha"))
	for _, bad := range []string{"tok\"", "1.2.3.4", "o@x.y", "Owner"} {
		if strings.Contains(out, bad) {
			t.Errorf("%s left in %s", bad, out)
		}
	}
	if string(hideSession([]byte("null"), "")) != "null" || string(hideSession([]byte("<html>"), "")) != "null" {
		t.Error("empty session")
	}
}

func TestHideOwnerShowsTheCustomer(t *testing.T) {
	loginMu.Lock()
	loginChecks[7] = loginCheck{email: "owner@example.com", name: "Al Ray"}
	loginMu.Unlock()
	in := `{"email":"owner@example.com","n":"Al Ray"} [\"Al Ray\"] <b>Al Ray</b> mail owner@example.com now <span class="bg-navy text-sm font-semibold text-white">A</span>`
	out := string(hideOwner([]byte(in), 7, `zo"e<`))
	want := `{"email":"Member","n":"zo\"e\u003c"} [\"zo\\\"e\\u003c\"] <b>zo&#34;e&lt;</b> mail xxxxx@xxxxxxxxxxx now <span class="bg-navy text-sm font-semibold text-white">Z</span>`
	if out != want {
		t.Errorf("got  %s\nwant %s", out, want)
	}
}

// Two customers on one login: neither may read, start from, delete or list the other's papers.
func TestCustomersCannotSeeEachOther(t *testing.T) {
	dir, _ := os.Getwd()
	defer func() { _ = os.Chdir(dir) }()
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	owners = map[string]owned{}
	var stored string
	storage := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		stored = string(b)
	}))
	defer storage.Close()
	a, b := ownerKey(1, "Asha"), ownerKey(1, "bina")
	post := httptest.NewRequest(http.MethodPost, "/api/files", nil)
	ans := rememberCreated(a, post, nil, []byte(`{"fileId":"f1","uploadUrl":"`+storage.URL+`/x?sig=1"}`))
	if strings.Contains(string(ans), "sig=1") {
		t.Error("storage address reached the page")
	}
	rememberCreated(a, httptest.NewRequest(http.MethodPost, "/api/checks", nil), nil, []byte(`{"checkId":"c1"}`))

	hum := httptest.NewRequest(http.MethodPost, "/api/humanize/upload", nil)
	if _, ok := ownedByOther(a, hum, []byte(`{"name":"x.docx","sizeBytes":5}`)); !ok {
		t.Error("humanizer upload refused")
	}
	if s := string(rememberCreated(a, hum, nil, []byte(`{"uploadKey":"k1","uploadUrl":"https://storage.example/x?sig=1"}`))); strings.Contains(s, "sig=1") {
		t.Error("humanizer storage address reached the page")
	}
	rememberCreated(a, httptest.NewRequest(http.MethodPost, "/api/humanize", nil), nil, []byte(`{"id":"h1"}`))

	type call struct{ method, url, body string }
	for _, c := range []call{{"GET", "/dashboard/checks/c1", ""}, {"GET", "/api/checks?id=c1", ""}, {"POST", "/api/checks", `{"fileId":"f1"}`},
		{"DELETE", "/api/files", `{"ids":["f1"]}`}, {"POST", "/api/files/f1/measure", ""}, {"POST", "/api/humanize", `{"uploadKey":"k1"}`}, {"GET", "/api/humanize/history/h1?status=1", ""}} {
		r := httptest.NewRequest(c.method, c.url, nil)
		if _, ok := ownedByOther(a, r, []byte(c.body)); !ok {
			t.Errorf("maker refused: %v", c)
		}
		if _, ok := ownedByOther(b, r, []byte(c.body)); ok {
			t.Errorf("other customer allowed: %v", c)
		}
		if _, ok := ownedByOther(ownerKey(2, "asha"), r, []byte(c.body)); ok {
			t.Errorf("same name on another website allowed: %v", c)
		}
	}
	for _, u := range []string{"/api/checks", "/api/files", "/api/humanize/history"} {
		if _, ok := ownedByOther(a, httptest.NewRequest("GET", u, nil), nil); ok {
			t.Errorf("list open: %s", u)
		}
	}
	if _, ok := ownedByOther(b, httptest.NewRequest("POST", "/api/checks", nil), []byte(`{"text":"my own paper"}`)); !ok {
		t.Error("new text check refused")
	}

	// the record survives a restart
	owners = map[string]owned{}
	loadOwners()
	if !isOwner("c1", a) {
		t.Error("owner lost after restart")
	}

	var v struct{ UploadURL string }
	_ = json.Unmarshal(ans, &v)
	directClientOnce.Do(func() {})
	directClientValue = storage.Client()
	put := func(owner string) int {
		w := httptest.NewRecorder()
		serveUpload(w, httptest.NewRequest(http.MethodPut, v.UploadURL, strings.NewReader("paper")), Config{}, owner)
		return w.Code
	}
	if put(b) != http.StatusNotFound || put(a) != http.StatusOK || stored != "paper" {
		t.Errorf("upload: stored=%q", stored)
	}
}

func TestWorkAccepted(t *testing.T) {
	if !workAccepted("/api/checks", []byte(`{"checkId":"1"}`)) || workAccepted("/api/checks", []byte(`{"code":"limit"}`)) || workAccepted("/api/humanize", []byte(`{"error":"x"}`)) {
		t.Error("charging rule")
	}
}

func TestOddPathsRefused(t *testing.T) {
	cfgMu.Lock()
	cfg = Config{BypassAuth: true, TargetURL: "http://127.0.0.1:1", HomePath: "/dashboard"}
	cfgMu.Unlock()
	for _, p := range []string{"/dashboard/./checks", "/dashboard//checks", "/x/../dashboard/checks"} {
		r := httptest.NewRequest("GET", "/", nil)
		r.URL.Path = p
		w := httptest.NewRecorder()
		proxyHandler(w, r)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}

func TestResultsPageShowsOwnItemsOnly(t *testing.T) {
	dir, _ := os.Getwd()
	defer func() { _ = os.Chdir(dir) }()
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	owners = map[string]owned{}
	a, b := ownerKey(1, "asha"), ownerKey(1, "bina")
	rememberCreated(a, httptest.NewRequest("POST", "/api/files", nil), []byte(`{"name":"<my>.docx"}`), []byte(`{"fileId":"paper-one"}`))
	page := func(o string) string {
		w := httptest.NewRecorder()
		serveMyResults(w, false, o)
		return w.Body.String()
	}
	if strings.Contains(page(a), "paper-one") {
		t.Error("a file without a check has no result page yet")
	}
	rememberCreated(a, httptest.NewRequest("POST", "/api/checks", nil), []byte(`{"fileId":"paper-one"}`), []byte(`{"checkId":"paper-one"}`))
	rememberCreated(b, httptest.NewRequest("POST", "/api/checks", nil), nil, []byte(`{"checkId":"paper-one"}`))
	if !strings.Contains(page(a), "&lt;my&gt;.docx") || strings.Contains(page(b), "paper-one") {
		t.Error("results list")
	}
	rememberCreated(a, httptest.NewRequest("PATCH", "/api/files/paper-one", nil), []byte(`{"name":"new"}`), []byte(`{"name":"new"}`))
	if !strings.Contains(page(a), "<b>new</b>") {
		t.Error("rename")
	}
	rememberCreated(b, httptest.NewRequest("DELETE", "/api/files", nil), []byte(`{"ids":["paper-one"]}`), []byte(`{}`))
	if !isOwner("paper-one", a) {
		t.Error("another customer removed it")
	}
}

func TestBilledCalls(t *testing.T) {
	for _, p := range []string{"/api/checks", "/api/humanize", "/api/files/x/similarity", "/api/files/x/humanize"} {
		if !billedCall("POST", p) || billedCall("GET", p) {
			t.Error(p)
		}
	}
	if billedCall("POST", "/api/files/x/measure") || billedCall("POST", "/api/humanize/upload") {
		t.Error("free step billed")
	}
}

func TestStoredReportComesThroughUs(t *testing.T) {
	st := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("%PDF")) }))
	defer st.Close()
	directClientOnce.Do(func() {})
	directClientValue = st.Client()
	resp := &http.Response{StatusCode: 302, Header: http.Header{"Location": {st.URL + "/r.pdf"}}}
	got, ok := followToStorage(httptest.NewRequest("GET", "/api/files/x/report", nil), Config{TargetURL: "https://academi.cx"}, resp)
	if !ok || got.StatusCode != 200 {
		t.Fatal("not fetched")
	}
	got.Body.Close()
	if _, ok := followToStorage(httptest.NewRequest("GET", "/dashboard", nil), Config{}, resp); ok {
		t.Error("only file calls may be followed")
	}
}
