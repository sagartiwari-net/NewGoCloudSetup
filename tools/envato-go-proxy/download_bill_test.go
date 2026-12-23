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
	u, name, _ := envatoResponseFile(resp)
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
		if u, _, _ := envatoResponseFile(&http.Response{Header: http.Header{}, Body: io.NopCloser(strings.NewReader(page))}); u != nil {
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

// The shape Envato really sends (values shortened).
func TestRealEnvatoDownloadShape(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/download.data", strings.NewReader("itemUuid=054ACD9B-5fd8&itemType=photos&projectName=p&title=Tire+tracks&thumbnailUrl=https%3A%2F%2Fx%3Fs%3D1"))
	if got := envatoDownloadRequestID(r); got != "item:054acd9b-5fd8" {
		t.Fatalf("got %q", got)
	}
	body := `[{"_1":2},"data",{"_3":4,"_5":6},"downloadUrl","https://dam-assets.envatousercontent.com/EVA/v1_E10/E108B934.jpg?item_id=054acd9b&response-content-disposition=attachment%3B+filename%2A%3DUTF-8%27%27tire-tracks-utc.jpg&Expires=1&Signature=a&Key-Pair-Id=b","skipRevalidation",true]`
	if u, name, refused := envatoResponseFile(&http.Response{Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}); u == nil || refused || name != "tire-tracks-utc.jpg" {
		t.Fatalf("got %v %q", u, name)
	}
}

func TestGalleryPreviewsAreNotDownloads(t *testing.T) {
	if _, _, ok := envatoIncomingDownload("/__domain__/public-assets.content-platform.envatousercontent.com/a/b/downloaded-file20261126-7-x.mp4"); ok {
		t.Fatal("playing a preview must not count")
	}
	if _, _, ok := envatoIncomingDownload("/__domain__/elements-downloads.envatousercontent.com/a/b/files.zip"); !ok {
		t.Fatal("a real file must count")
	}
}

func TestRefusedDownloadIsRecognised(t *testing.T) {
	body := `[{"_1":2},"data",{"_3":4,"_5":6,"_7":-5,"_8":9},"error","This item can't be downloaded right now","errorCode","download_unavailable","downloadUrl","skipRevalidation",true]`
	if u, _, refused := envatoResponseFile(&http.Response{Header: http.Header{"Content-Encoding": {"gzip"}}, Body: gzipped(body)}); u != nil || !refused {
		t.Fatalf("got %v refused=%t", u, refused)
	}
}
