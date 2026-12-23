package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

const envatoRequestIDKey contextKey = "envato_download_request_id"

const envatoPeekLimit = 1 << 20

// peekEnvatoBody reads up to envatoPeekLimit bytes and returns them with a body that still yields everything.
func peekEnvatoBody(body io.ReadCloser) ([]byte, io.ReadCloser) {
	if body == nil || body == http.NoBody {
		return nil, body
	}
	head, err := io.ReadAll(io.LimitReader(body, envatoPeekLimit))
	var rest io.Reader = body
	if err != nil {
		rest = envatoErrReader{err}
	}
	return head, struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(head), rest), body}
}

type envatoErrReader struct{ err error }

func (e envatoErrReader) Read([]byte) (int, error) { return 0, e.err }

// envatoDownloadRequestID tells two licence requests apart. The page address cannot do that: a download
// started from a list or search page has no item in its Referer, and one started from the "similar items"
// of an item page has the wrong one.
func envatoDownloadRequestID(r *http.Request) string {
	if id := downloadIdentityKey(r); strings.HasPrefix(id, "item:") {
		return id
	}
	var body []byte
	body, r.Body = peekEnvatoBody(r.Body)
	// Envato posts a form: itemUuid, itemType, projectName, title, thumbnailUrl.
	if form, err := url.ParseQuery(string(body)); err == nil {
		if id := strings.TrimSpace(form.Get("itemUuid")); id != "" {
			return "item:" + strings.ToLower(id)
		}
	}
	if r.URL.RawQuery == "" && len(body) == 0 {
		return ""
	}
	sum := sha256.Sum256([]byte(r.URL.Query().Encode() + "\n" + string(body)))
	return "item:req-" + hex.EncodeToString(sum[:8])
}

// withEnvatoLicense marks a licence request so that its response is billed.
func withEnvatoLicense(ctx context.Context, r *http.Request) context.Context {
	ctx = context.WithValue(ctx, envatoRequestIDKey, envatoDownloadRequestID(r))
	return context.WithValue(ctx, envatoChargeNameKey, envatoItemLabel(r))
}

var envatoURLPattern = regexp.MustCompile(`https?://[^\s"'<>]+`)

// envatoResponseFile finds the link to the licensed file in a licence response. The response is React Router
// data (text/x-script) or JSON, usually gzipped, so it is searched as text. The client still gets it unchanged.
// refused is Envato saying no: it answers 200 with an errorCode and without a link.
func envatoResponseFile(resp *http.Response) (file *url.URL, name string, refused bool) {
	if resp.Body == nil {
		return nil, "", false
	}
	var raw []byte
	raw, resp.Body = peekEnvatoBody(resp.Body)
	if strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, "", false
		}
		raw, _ = io.ReadAll(io.LimitReader(zr, 4*envatoPeekLimit))
	}
	text := strings.NewReplacer(`\u0026`, "&", `\u002F`, "/", `\u002f`, "/", `\/`, "/", "&amp;", "&", `\`, " ").Replace(string(raw))
	for _, link := range envatoURLPattern.FindAllString(text, -1) {
		u, err := url.Parse(link)
		if err != nil || envatoPreviewHost(u.Host) || envatoPreviewPath(u.Path) {
			continue
		}
		name := filenameFromDisposition(getQueryParamCaseInsensitive(u, "response-content-disposition"))
		if name == "" {
			name = extractFilenameFromQuery(u)
		}
		signed := name != "" || getQueryParamCaseInsensitive(u, "X-Amz-Signature") != "" || getQueryParamCaseInsensitive(u, "Signature") != ""
		if !signed {
			continue
		}
		if name == "" {
			name = downloadFileName(u.Path, "")
		}
		if isChargeableEnvatoFileName(name) {
			return u, name, false
		}
	}
	return nil, "", strings.Contains(text, `"errorCode"`)
}

// billEnvatoLicense counts one download for a successful /download.data.
func billEnvatoLicense(resp *http.Response, user string) {
	ctx := resp.Request.Context()
	website, _ := ctx.Value(envatoWebsiteKey).(int)
	requestID, _ := ctx.Value(envatoRequestIDKey).(string)
	label, _ := ctx.Value(envatoChargeNameKey).(string)
	referer := resp.Request.Referer()
	file, name, refused := envatoResponseFile(resp)

	// 202 is a redirect inside React Router data: a download when it leads to a file, otherwise a page.
	if resp.StatusCode == http.StatusAccepted && file == nil {
		log.Printf("[DOWNLOAD] not billed: status=202 without a file link user=%s params=%s", user, envatoParamNames(resp.Request.URL))
		return
	}
	if refused {
		log.Printf("[DOWNLOAD] not billed: Envato refused the download user=%s item=%s", user, requestID)
		return
	}
	dedupe := requestID
	if dedupe == "" {
		dedupe = label
	}
	display := name
	if display == "" {
		display = envatoRefererSlug(referer)
	}
	if display == "" && !isJunkDownloadLabel(label) {
		display = label
	}
	// Without a file name, two items taken from one page would look like one download.
	if short, ok := strings.CutPrefix(dedupe, "item:req-"); ok && name == "" {
		if display == "" {
			display = "Envato item"
		}
		display += " #" + short[:8]
	}
	if display == "" {
		display = dedupe
	}
	log.Printf("[DOWNLOAD] license status=%d file_link=%t params=%s", resp.StatusCode, file != nil, envatoParamNames(resp.Request.URL))
	recordEnvatoDownload(user, website, display, dedupe)
	if file != nil {
		skipEnvatoFile(website, user, downloadIdentityKey(&http.Request{URL: file}))
	}
}

// skipEnvatoFile keeps the file itself from counting again when it is fetched through this proxy.
func skipEnvatoFile(website int, user, key string) {
	envatoDownloadMu.Lock()
	defer envatoDownloadMu.Unlock()
	envatoRecentFiles[envatoRecentKey(website, user, key)] = time.Now().UTC()
}

func envatoRecentKey(website int, user, key string) string {
	return fmt.Sprintf("%d\n%s\n", website, strings.TrimSpace(user)) + strings.ToLower(key)
}

// envatoParamNames lists the names, never the values, of the query parameters.
func envatoParamNames(u *url.URL) string {
	names := []string{}
	for k := range u.Query() {
		names = append(names, k)
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}
