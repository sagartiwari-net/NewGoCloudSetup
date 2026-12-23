package main

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testFileData = `[{"_1":2},"data","https:\/\/downloads.example.com\/a\/b\/file.jpg?response-content-disposition=attachment%3B%20filename%3D%22jaguar.jpg%22\u0026X-Amz-Signature=abc"]`

func gzipped(s string) io.ReadCloser {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return io.NopCloser(&b)
}

func TestResponseFileReadsGzippedRouterDataAndKeepsBody(t *testing.T) {
	resp := &http.Response{Header: http.Header{"Content-Encoding": {"gzip"}, "Content-Type": {"text/x-script"}}, Body: gzipped(testFileData)}
	u, name := envatoResponseFile(resp)
	if u == nil || name != "jaguar.jpg" {
		t.Fatalf("got %v %q", u, name)
	}
	zr, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(zr); string(got) != testFileData {
		t.Fatalf("client body changed: %q", got)
	}
	for _, page := range []string{`["redirect","https://app.envato.com/sign-in"]`, `["https://elements-resized.envatousercontent.com/x.jpg?Signature=1"]`, ``} {
		if u, _ := envatoResponseFile(&http.Response{Header: http.Header{}, Body: io.NopCloser(strings.NewReader(page))}); u != nil {
			t.Fatalf("%q is not a download, got %v", page, u)
		}
	}
}

func TestDownloadRequestIDSeparatesItemsAndKeepsBody(t *testing.T) {
	id := func(query, body string) string {
		r := httptest.NewRequest(http.MethodPost, "/download.data"+query, strings.NewReader(body))
		got := envatoDownloadRequestID(r)
		if left, _ := io.ReadAll(r.Body); string(left) != body {
			t.Fatalf("request body changed: %q", left)
		}
		return got
	}
	if got := id("?itemUuid=AB", ""); got != "item:ab" {
		t.Fatalf("got %q", got)
	}
	if id("", "item=1") == id("", "item=2") || id("?x=1", "") == id("?x=2", "") || id("", "item=1") != id("", "item=1") {
		t.Fatal("request ids do not follow the item")
	}
	if id("", "") != "" {
		t.Fatal("an empty request has no id")
	}
}
