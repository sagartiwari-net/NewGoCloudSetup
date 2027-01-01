package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type toServer struct{ host string }

func (t toServer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = "http", t.host
	return http.DefaultTransport.RoundTrip(r)
}

// The file store refuses an upload that does not say how long it is, and a big
// file over a slow line takes longer than an ordinary request may.
func TestBigFileUploadReachesTheStore(t *testing.T) {
	file := bytes.Repeat([]byte("0123456789abcdef"), 9507129/16)
	var got int
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength < 0 {
			w.Header().Set("X-Ms-Error-Code", "MissingContentLengthHeader")
			w.WriteHeader(http.StatusLengthRequired)
			return
		}
		b, _ := io.ReadAll(r.Body)
		got = len(b)
		time.Sleep(700 * time.Millisecond)
		w.WriteHeader(http.StatusCreated)
	}))
	defer store.Close()
	u, _ := url.Parse(store.URL)

	cookie := filepath.Join(t.TempDir(), "cookie.txt")
	if err := os.WriteFile(cookie, []byte("a=1"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldClient, oldConfig := httpClient, currentConfig
	httpClient = &http.Client{Transport: toServer{u.Host}}
	currentConfig = Config{TargetURL: "https://chatgpt.com", CDNURL: "https://cdn.oaistatic.com", BypassAuth: true, CookieFile: cookie}
	configModTime = time.Now().Add(time.Hour)
	defer func() { httpClient, currentConfig, configModTime = oldClient, oldConfig, time.Time{} }()

	// The same server as in main, with a limit short enough to test.
	tool := httptest.NewUnstartedServer(http.HandlerFunc(proxyHandler))
	tool.Config.ReadTimeout, tool.Config.WriteTimeout = 400*time.Millisecond, 400*time.Millisecond
	tool.Start()
	defer tool.Close()

	req, _ := http.NewRequest(http.MethodPut, tool.URL+"/extra-cdn-wild/sdmntprtest.oaiusercontent.com/files/x/raw?sig=s", bytes.NewReader(file))
	req.Header.Set("X-Ms-Blob-Type", "BlockBlob")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("upload was cut: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || got != len(file) {
		t.Fatalf("status %d, %d of %d bytes arrived", resp.StatusCode, got, len(file))
	}
}
