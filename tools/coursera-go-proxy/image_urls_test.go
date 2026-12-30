package main

import (
	"strings"
	"testing"
)

func imageTestConfig() Config {
	return Config{Port: "4701", TargetURL: "https://www.coursera.org", CDNURL: "https://www.coursera.org", ExtraCDNDomains: []string{
		"https://accounts.coursera.org", "https://d3njjcbhbojbot.cloudfront.net", "https://coursera-course-photos.s3.amazonaws.com",
		"https://coursera_assets.s3.amazonaws.com", "https://s3.amazonaws.com", "https://d3c33hcgiwev3.cloudfront.net",
	}}
}

func TestAPIAnswersKeepPublicImageAddresses(t *testing.T) {
	cfg := imageTestConfig()
	for _, scheme := range []string{"http", "https"} {
		base := scheme + "://tool.test"
		fix := func(s string) string {
			b := rewriteBody([]byte(s), buildDomainReplacements(scheme, "tool.test", cfg))
			return string(fixCourseraImageProxyURLs(b, cfg, base))
		}
		for _, keep := range []string{
			`{"photoUrl":"https://coursera-course-photos.s3.amazonaws.com/a/b.png"}`,
			`{"logo":"https://coursera_assets.s3.amazonaws.com/x.png","l2":"https://s3.amazonaws.com/y/z.png"}`,
			`"https://d3njjcbhbojbot.cloudfront.net/api/utilities/v1/imageproxy/https://coursera-course-photos.s3.amazonaws.com/a.png?w=1"`,
		} {
			if got := fix(keep); got != keep {
				t.Errorf("%s changed to %s", keep, got)
			}
		}
		for in, want := range map[string]string{
			"https://www.coursera.org/learn/x":                 base + "/learn/x",
			"https://accounts.coursera.org/a":                  base + "/extra-cdn-0/a",
			"https://d3njjcbhbojbot.cloudfront.net/web/a.js":   base + "/extra-cdn-1/web/a.js",
			"https://d3c33hcgiwev3.cloudfront.net/v/a.mp4?s=1": base + "/extra-cdn-5/v/a.mp4?s=1",
		} {
			if got := fix(in); got != want {
				t.Errorf("%s: got %s, want %s", in, got, want)
			}
		}
	}
}

func TestImageProxyRequestIsRepairedForAnySchemeAndHost(t *testing.T) {
	cfg := imageTestConfig()
	want := imageProxyPath + "https://coursera-course-photos.s3.amazonaws.com/a/b c.png"
	for _, source := range []string{
		"http://tool.test/extra-cdn-2/a/b c.png",
		"https://tool.test/extra-cdn-2/a/b c.png",
		"https:/tool.test/extra-cdn-2/a/b c.png",
		"https://other.test/extra-cdn-2/a/b c.png",
		"http://tool.test/extra-cdn-1/api/utilities/v1/imageproxy/https://coursera-course-photos.s3.amazonaws.com/a/b c.png",
		"https://coursera-course-photos.s3.amazonaws.com/a/b c.png",
	} {
		if got := restoreImageProxyRequestPath(imageProxyPath+source, cfg, "http://tool.test"); got != want {
			t.Errorf("%s: got %s", source, got)
		}
	}
	unknown := imageProxyPath + "https://tool.test/extra-cdn-99/a.png"
	if got := restoreImageProxyRequestPath(unknown, cfg, "http://tool.test"); strings.Contains(got, "amazonaws") {
		t.Errorf("unknown number became %s", got)
	}
}
