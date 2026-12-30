package main

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

const imageProxyPath = "/api/utilities/v1/imageproxy/"

// Coursera's page scripts put these addresses inside an image proxy address and send that straight to
// Coursera's CDN, which answers 400 "Invalid image URL" for an address on our own domain. The files are
// public, so pages and API answers keep the original address.
var publicImageHosts = []string{
	"coursera-course-photos.s3.amazonaws.com",
	"coursera-university-assets.s3.amazonaws.com",
	"coursera_assets.s3.amazonaws.com",
	"s3.amazonaws.com",
}

var nestedExtraCDN = regexp.MustCompile(`^https?:/{1,2}[^/]+/extra-cdn-(\d+)(/.*)?$`)

func extraCDNHost(entry string) string {
	host := strings.TrimPrefix(strings.TrimPrefix(entry, "https://"), "http://")
	host, _, _ = strings.Cut(host, "/")
	return host
}

func isPublicImageHost(host string) bool {
	for _, h := range publicImageHosts {
		if h == host {
			return true
		}
	}
	return false
}

// restorePublicImageURLs undoes rewriteBody for public images.
func restorePublicImageURLs(body []byte, cfg Config, publicBase string) []byte {
	publicBase = strings.TrimRight(publicBase, "/")
	if publicBase == "" || !bytes.Contains(body, []byte("/extra-cdn-")) {
		return body
	}
	for i, extra := range cfg.ExtraCDNDomains {
		host := extraCDNHost(extra)
		if host == "" {
			continue
		}
		ours, original := publicBase+"/extra-cdn-"+strconv.Itoa(i), "https://"+host
		if isPublicImageHost(host) {
			body = bytes.ReplaceAll(body, []byte(ours+"/"), []byte(original+"/"))
			continue
		}
		body = bytes.ReplaceAll(body, []byte(ours+imageProxyPath), []byte(original+imageProxyPath))
	}
	return body
}

// restoreNestedImageSource turns our own address inside an image proxy path back into the original one.
// Neither http/https nor the domain matters: a page can be stored under either.
func restoreNestedImageSource(source string, cfg Config) (string, bool) {
	if i := strings.LastIndex(source, imageProxyPath); i >= 0 {
		source = source[i+len(imageProxyPath):]
	}
	m := nestedExtraCDN.FindStringSubmatch(source)
	if m == nil {
		return source, false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n >= len(cfg.ExtraCDNDomains) || extraCDNHost(cfg.ExtraCDNDomains[n]) == "" {
		return source, false
	}
	return "https://" + extraCDNHost(cfg.ExtraCDNDomains[n]) + m[2], true
}

// publicImageHostsJS is the same list for the browser script.
func publicImageHostsJS() string {
	out, _ := json.Marshal(publicImageHosts)
	return string(out)
}
