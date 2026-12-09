package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"
)

const semrushDefaultUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

type semrushLoginResult struct {
	Cookie      string
	UserID      int
	StatusCode  int
	MessageCode string
	Message     string
	NextStatus  string // "active", "disabled", "bad_creds", "cooldown"
}

func semrushHTTPLogin(email, password, proxyRaw string) (semrushLoginResult, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return semrushLoginResult{NextStatus: "cooldown"}, err
	}
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
	}
	if p := strings.TrimSpace(proxyRaw); p != "" {
		p = normalizeProxyURL("", p)
		if pu, perr := url.Parse(p); perr == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	}
	client := &http.Client{
		Jar:       jar,
		Transport: tr,
		Timeout:   20 * time.Second,
	}

	// 1. GET /login/ to initialize site_csrftoken and base cookies.
	req1, err := http.NewRequest(http.MethodGet, "https://www.semrush.com/login/", nil)
	if err != nil {
		return semrushLoginResult{NextStatus: "cooldown"}, err
	}
	req1.Header.Set("User-Agent", semrushDefaultUA)
	req1.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req1.Header.Set("Accept-Language", "en-US,en;q=0.9")

	resp1, err := client.Do(req1)
	if err != nil {
		return semrushLoginResult{NextStatus: "cooldown", Message: err.Error()}, err
	}
	_, _ = io.Copy(io.Discard, resp1.Body)
	resp1.Body.Close()

	baseURL, _ := url.Parse("https://www.semrush.com/")
	csrf := ""
	for _, c := range jar.Cookies(baseURL) {
		if c.Name == "site_csrftoken" {
			csrf = c.Value
			break
		}
	}

	// 2. POST /sso/authorize
	bodyBytes, _ := json.Marshal(map[string]string{
		"email":                strings.TrimSpace(email),
		"password":             password,
		"locale":               "en",
		"source":               "semrush",
		"g-recaptcha-response": "",
		"user-agent-hash":      "",
	})
	req2, err := http.NewRequest(http.MethodPost, "https://www.semrush.com/sso/authorize", bytes.NewReader(bodyBytes))
	if err != nil {
		return semrushLoginResult{NextStatus: "cooldown"}, err
	}
	req2.Header.Set("User-Agent", semrushDefaultUA)
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("Accept", "application/json, text/plain, */*")
	req2.Header.Set("Origin", "https://www.semrush.com")
	req2.Header.Set("Referer", "https://www.semrush.com/login/")
	if csrf != "" {
		req2.Header.Set("X-CSRFToken", csrf)
	}

	resp2, err := client.Do(req2)
	if err != nil {
		return semrushLoginResult{NextStatus: "cooldown", Message: err.Error()}, err
	}
	defer resp2.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp2.Body, 64*1024))

	if resp2.StatusCode == http.StatusCreated || resp2.StatusCode == http.StatusOK {
		var okBody struct {
			Token     string `json:"token"`
			ExpiresAt int64  `json:"expires_at"`
			UserID    int    `json:"user_id"`
		}
		_ = json.Unmarshal(raw, &okBody)
		cookies := jar.Cookies(baseURL)
		parts := make([]string, 0, len(cookies))
		for _, c := range cookies {
			parts = append(parts, c.Name+"="+c.Value)
		}
		cookieHeader := strings.Join(parts, "; ")
		if cookieHeader == "" {
			return semrushLoginResult{
				StatusCode: resp2.StatusCode,
				Message:    "login succeeded but no cookies returned",
				NextStatus: "cooldown",
			}, fmt.Errorf("empty cookies after login")
		}
		return semrushLoginResult{
			Cookie:     cookieHeader,
			UserID:     okBody.UserID,
			StatusCode: resp2.StatusCode,
			NextStatus: "active",
		}, nil
	}

	var errBody struct {
		Code        int    `json:"code"`
		Message     string `json:"message"`
		MessageCode string `json:"message_code"`
	}
	_ = json.Unmarshal(raw, &errBody)
	msg := strings.TrimSpace(errBody.Message)
	if msg == "" {
		msg = fmt.Sprintf("HTTP %d: %s", resp2.StatusCode, strings.TrimSpace(string(raw)))
	}
	nextStatus := classifySemrushError(resp2.StatusCode, errBody.MessageCode, msg)
	return semrushLoginResult{
		StatusCode:  resp2.StatusCode,
		MessageCode: errBody.MessageCode,
		Message:     msg,
		NextStatus:  nextStatus,
	}, fmt.Errorf("%s (%s)", msg, errBody.MessageCode)
}

func classifySemrushError(statusCode int, messageCode, message string) string {
	mc := strings.ToUpper(strings.TrimSpace(messageCode))
	low := strings.ToLower(message)
	switch {
	case strings.Contains(mc, "DISABLED"), strings.Contains(mc, "BLOCKED"), strings.Contains(mc, "SUSPENDED"),
		strings.Contains(low, "account has been disabled"), strings.Contains(low, "suspended"):
		return "disabled"
	case strings.Contains(mc, "INVALID_CREDENTIALS"), strings.Contains(mc, "WRONG_PASSWORD"),
		strings.Contains(mc, "INVALID_EMAIL"), strings.Contains(low, "incorrect email or password"),
		strings.Contains(low, "invalid email or password"):
		return "bad_creds"
	default:
		if statusCode == http.StatusUnauthorized {
			return "bad_creds"
		}
		return "cooldown"
	}
}

func normalizeProxyURL(proxyType, endpoint string) string {
	ep := strings.TrimSpace(endpoint)
	if ep == "" {
		return ""
	}
	if strings.Contains(ep, "://") {
		return ep
	}
	scheme := "http"
	if strings.Contains(strings.ToLower(proxyType), "socks5") {
		scheme = "socks5"
	} else if strings.Contains(strings.ToLower(proxyType), "https") {
		scheme = "https"
	}
	// Support host:port:user:pass shorthand
	if !strings.Contains(ep, "@") {
		parts := strings.Split(ep, ":")
		if len(parts) == 4 {
			return fmt.Sprintf("%s://%s:%s@%s:%s", scheme, url.QueryEscape(parts[2]), url.QueryEscape(parts[3]), parts[0], parts[1])
		}
	}
	return scheme + "://" + ep
}

func isIPOrProxyError(res semrushLoginResult, err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(res.Message + " " + err.Error())
	return strings.Contains(low, "recaptcha") ||
		strings.Contains(low, "captcha") ||
		strings.Contains(low, "timeout") ||
		strings.Contains(low, "proxyconnect") ||
		strings.Contains(low, "connection refused") ||
		strings.Contains(low, "eof") ||
		strings.Contains(low, "reset by peer") ||
		res.StatusCode == 0 || res.StatusCode == 429 || res.StatusCode >= 500
}
