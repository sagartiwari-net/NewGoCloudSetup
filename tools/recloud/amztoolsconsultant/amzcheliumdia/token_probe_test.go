package main

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestTokenProbeNamesTheCauseWithoutSecrets(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Cookie"), "oldlogin=") {
			http.Error(w, "Access Denied", http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"token":"secret-token"}`))
	}))
	defer upstream.Close()
	tokenProbeGap = 0
	var buf lockedBuffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)

	req := httptest.NewRequest(http.MethodGet, "http://amzcheliumdia.upays.in"+tokenProbePath, nil)
	req.Header.Set("Cookie", "ct_session=secret-panel; oldlogin=secret-old")
	req.Header.Set("Authorization", "Bearer secret-bearer")
	rr := httptest.NewRecorder()
	proxyUpstream(rr, req, Config{TargetURL: upstream.URL}, ToolAccount{Cookie: "PHPSESSID=secret-saved"})
	if rr.Code != http.StatusForbidden {
		t.Fatalf("status %d", rr.Code)
	}
	deadline := time.Now().Add(8 * time.Second)
	for !strings.Contains(buf.String(), "basic headers + saved cookie only ->") && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	out := buf.String()
	for _, want := range []string{"only in browser=oldlogin", "same again -> 403", "saved cookie only -> 200", "basic headers -> 403"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "secret") {
		t.Fatalf("a secret reached the log:\n%s", out)
	}
}
