// chatgpt-login-test: logs in to ChatGPT with email + password (+ optional 2FA key).
//
// Behaviour:
//   - CGPT_TOTP_KEY empty → login without 2FA
//   - CGPT_TOTP_KEY set  → use the key to answer the 2FA step
//   - Single workspace   → use it, return cookies
//   - Multiple workspaces → try each, check for a paid plan, pick the paid one
//
// Output: JSON array of cookies on success (to stdout).
// Debug:  CGPT_DEBUG=1 prints every step's status (never credentials/cookies).
//
//	CGPT_EMAIL=... CGPT_PASSWORD='...' [CGPT_TOTP_KEY='...'] go run ./cmd/chatgpt-login-test
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"panel-api/automation"
	"strings"
	"time"
)

var debug = os.Getenv("CGPT_DEBUG") == "1"

func dbg(label string, status int, body []byte) {
	if !debug {
		return
	}
	b := string(body)
	if len(b) > 600 {
		b = b[:600] + "..."
	}
	fmt.Fprintf(os.Stderr, "[DEBUG] %s status=%d body=%s\n", label, status, b)
}

func main() {
	email, password, key := os.Getenv("CGPT_EMAIL"), os.Getenv("CGPT_PASSWORD"), os.Getenv("CGPT_TOTP_KEY")
	if email == "" || password == "" {
		fmt.Fprintln(os.Stderr, "Set CGPT_EMAIL and CGPT_PASSWORD (and optionally CGPT_TOTP_KEY). Set CGPT_DEBUG=1 for verbose.")
		os.Exit(2)
	}
	hasTOTP := false
	if key != "" {
		if _, err := automation.TOTP(key, time.Now()); err != nil {
			fmt.Fprintln(os.Stderr, "FAIL: 2FA key is not valid Base32 / otpauth link")
			os.Exit(1)
		}
		hasTOTP = true
		fmt.Fprintln(os.Stderr, "2FA key: loaded (not printed)")
	} else {
		fmt.Fprintln(os.Stderr, "No 2FA key — will login without MFA")
	}

	agent := "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{
		Timeout: 60 * time.Second,
		Jar:     jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 12 {
				return http.ErrUseLastResponse
			}
			req.Header.Set("User-Agent", agent)
			return nil
		},
	}

	doJSON := func(method, rawURL string, body []byte, contentType, origin, referer, sentinelToken string) (int, []byte, error) {
		var rdr io.Reader
		if len(body) > 0 {
			rdr = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, rawURL, rdr)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("User-Agent", agent)
		req.Header.Set("Accept", "*/*")
		req.Header.Set("Accept-Language", "en-US,en;q=0.9")
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if referer != "" {
			req.Header.Set("Referer", referer)
		}
		if sentinelToken != "" {
			req.Header.Set("openai-sentinel-token", sentinelToken)
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, nil, err
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()
		return resp.StatusCode, b, nil
	}

	// --- Step 1: CSRF ---
	st, b, err := doJSON(http.MethodGet, "https://chatgpt.com/api/auth/csrf", nil, "", "", "https://chatgpt.com/", "")
	dbg("csrf", st, b)
	if err != nil || st != 200 {
		fmt.Fprintf(os.Stderr, "FAIL: csrf (status=%d): %v\n", st, err)
		os.Exit(1)
	}
	var csrf struct{ CSRFToken string `json:"csrfToken"` }
	json.Unmarshal(b, &csrf)
	fmt.Fprintln(os.Stderr, "✓ csrf")

	// --- Step 2: Signin init ---
	form := url.Values{"callbackUrl": {"https://chatgpt.com/"}, "csrfToken": {csrf.CSRFToken}, "json": {"true"}}.Encode()
	st, b, err = doJSON(http.MethodPost, "https://chatgpt.com/api/auth/signin/openai", []byte(form), "application/x-www-form-urlencoded", "https://chatgpt.com", "https://chatgpt.com/", "")
	dbg("signin", st, b)
	if err != nil || st != 200 {
		fmt.Fprintf(os.Stderr, "FAIL: signin (status=%d)\n", st)
		os.Exit(1)
	}
	var signin struct{ URL string `json:"url"` }
	json.Unmarshal(b, &signin)
	fmt.Fprintln(os.Stderr, "✓ signin")

	// --- Step 3: Authorize ---
	st, b, err = doJSON(http.MethodGet, signin.URL, nil, "", "", "https://chatgpt.com/", "")
	dbg("authorize", st, b)
	fmt.Fprintln(os.Stderr, "✓ authorize")

	// oai-did
	did := ""
	for _, rawU := range []string{"https://auth.openai.com/", "https://chatgpt.com/"} {
		if pu, perr := url.Parse(rawU); perr == nil {
			for _, c := range jar.Cookies(pu) {
				if c.Name == "oai-did" && c.Value != "" {
					did = c.Value
					break
				}
			}
		}
		if did != "" {
			break
		}
	}
	if did == "" {
		did = fmt.Sprintf("oai-%d", time.Now().UnixNano())
	}

	getSentinel := func(flow string) (string, error) {
		p, _ := json.Marshal(map[string]string{"p": "", "id": did, "flow": flow})
		sst, sb, serr := doJSON(http.MethodPost, "https://sentinel.openai.com/backend-api/sentinel/req", p, "text/plain;charset=UTF-8", "https://sentinel.openai.com", "https://sentinel.openai.com/backend-api/sentinel/frame.html", "")
		dbg("sentinel-"+flow, sst, sb)
		if serr != nil || sst != 200 {
			return "", fmt.Errorf("sentinel %s failed (status=%d)", flow, sst)
		}
		var sres struct{ Token string `json:"token"` }
		json.Unmarshal(sb, &sres)
		hdr, _ := json.Marshal(map[string]string{"p": "", "t": "", "c": sres.Token, "id": did, "flow": flow})
		return string(hdr), nil
	}

	// --- Step 4: Email ---
	s1, err := getSentinel("authorize_continue")
	if err != nil {
		fmt.Fprintln(os.Stderr, "FAIL:", err)
		os.Exit(1)
	}
	emailBody, _ := json.Marshal(map[string]any{"username": map[string]string{"value": email, "kind": "email"}})
	st, b, err = doJSON(http.MethodPost, "https://auth.openai.com/api/accounts/authorize/continue", emailBody, "application/json", "https://auth.openai.com", "https://auth.openai.com/log-in", s1)
	dbg("email", st, b)
	fmt.Fprintln(os.Stderr, "✓ email")

	// --- Step 5: Password ---
	doJSON(http.MethodGet, "https://auth.openai.com/log-in/password", nil, "", "", "https://auth.openai.com/log-in", "")
	s2, _ := getSentinel("password_verify")
	pwBody, _ := json.Marshal(map[string]string{"password": password})
	st, b, err = doJSON(http.MethodPost, "https://auth.openai.com/api/accounts/password/verify", pwBody, "application/json", "https://auth.openai.com", "https://auth.openai.com/log-in/password", s2)
	dbg("password", st, b)
	if err != nil || st != 200 {
		fmt.Fprintf(os.Stderr, "FAIL: password (status=%d)\n", st)
		os.Exit(1)
	}
	fmt.Fprintln(os.Stderr, "✓ password")

	var pwRes pageResponse
	json.Unmarshal(b, &pwRes)
	fmt.Fprintf(os.Stderr, "  page.type=%q workspaces=%d\n", pwRes.Page.Type, len(pwRes.Page.Payload.Workspaces))

	// --- Step 5b: MFA (if needed) ---
	if strings.Contains(pwRes.Page.Type, "mfa") || strings.Contains(pwRes.ContinueURL, "mfa") {
		if !hasTOTP {
			fmt.Fprintln(os.Stderr, "FAIL: account has 2FA but CGPT_TOTP_KEY was not set")
			os.Exit(1)
		}
		// Find totp factor id
		factorID := ""
		for _, f := range pwRes.Page.Payload.Factors {
			if f.FactorType == "totp" && f.ID != "" {
				factorID = f.ID
				break
			}
		}
		if factorID == "" {
			if u, perr := url.Parse(pwRes.ContinueURL); perr == nil {
				parts := strings.Split(strings.Trim(u.Path, "/"), "/")
				if n := len(parts); n > 1 {
					factorID = parts[n-1]
				}
			}
		}
		fmt.Fprintf(os.Stderr, "  factor_id=%q\n", factorID)

		s3, _ := getSentinel("authorize_continue")

		// Issue challenge
		issue, _ := json.Marshal(map[string]any{"id": factorID, "type": "totp", "force_fresh_challenge": false})
		st, b, err = doJSON(http.MethodPost, "https://auth.openai.com/api/accounts/mfa/issue_challenge", issue, "application/json", "https://auth.openai.com", pwRes.ContinueURL, s3)
		dbg("mfa-issue", st, b)
		fmt.Fprintf(os.Stderr, "  mfa issue: status=%d\n", st)

		// Generate TOTP
		if automation.TOTPSecondsLeft(time.Now()) <= 2 {
			time.Sleep(3 * time.Second)
		}
		code, _ := automation.TOTP(key, time.Now())
		fmt.Fprintf(os.Stderr, "  TOTP generated, seconds_left=%d\n", automation.TOTPSecondsLeft(time.Now()))

		// Verify
		s4, _ := getSentinel("authorize_continue")
		verifyBody, _ := json.Marshal(map[string]string{"id": factorID, "type": "totp", "code": code})
		st, b, err = doJSON(http.MethodPost, "https://auth.openai.com/api/accounts/mfa/verify", verifyBody, "application/json", "https://auth.openai.com", pwRes.ContinueURL, s4)
		dbg("mfa-verify", st, b)
		if err != nil || st != 200 {
			fmt.Fprintf(os.Stderr, "FAIL: mfa verify (status=%d)\n", st)
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "✓ mfa")

		// Re-parse for workspace
		json.Unmarshal(b, &pwRes)
	}

	// --- Step 5c: Workspace chooser ---
	type cookieResult struct {
		Cookies   []cookieOut `json:"cookies"`
		Workspace string     `json:"workspace"`
		Plan      string     `json:"plan"`
		Email     string     `json:"email"`
	}

	// If the workspace data came inline (page.type=="workspace"), but method is GET,
	// we need to actually GET the workspace page to get a POST-able continue_url.
	if pwRes.Page.Type == "workspace" || (pwRes.Page.Type == "" && strings.Contains(pwRes.ContinueURL, "/workspace")) {
		// GET the workspace page to get the actual form with workspaces + POST continue_url
		fmt.Fprintln(os.Stderr, "  fetching workspace page...")
		st, b, err = doJSON(http.MethodGet, pwRes.ContinueURL, nil, "", "", "https://auth.openai.com/", "")
		dbg("workspace-get", st, b)
		// Try to parse the page as JSON (API may return JSON or HTML)
		var wsPage pageResponse
		if json.Unmarshal(b, &wsPage) == nil && len(wsPage.Page.Payload.Workspaces) > 0 {
			pwRes = wsPage
			fmt.Fprintf(os.Stderr, "  workspace page returned %d workspace(s)\n", len(pwRes.Page.Payload.Workspaces))
		}
	}

	if len(pwRes.Page.Payload.Workspaces) > 0 {
		fmt.Fprintf(os.Stderr, "  %d workspace(s) found, trying each for paid plan...\n", len(pwRes.Page.Payload.Workspaces))

		// The workspace POST URL: OpenAI returns a continue_url from the workspace GET page.
		// Often it's the same /workspace URL but needs a POST with workspace_id.
		wsPostURL := pwRes.ContinueURL
		// OpenAI might provide an explicit continue_url for POST in the workspace page response
		if wsPostURL == "" {
			wsPostURL = "https://auth.openai.com/workspace"
		}

		var bestResult *cookieResult
		for i, ws := range pwRes.Page.Payload.Workspaces {
			label := ws.Kind
			if ws.Name != "" {
				label = ws.Name
			}
			fmt.Fprintf(os.Stderr, "  [%d] trying workspace %q (kind=%s)...\n", i+1, label, ws.Kind)

			// Need a fresh jar for each workspace attempt after the first
			if i > 0 {
				jar2, _ := cookiejar.New(nil)
				client.Jar = jar2
				jar = jar2
				replayRes, replayErr := replayLogin(ctx, client, agent, email, password, key, hasTOTP, did, doJSON, getSentinel)
				if replayErr != nil {
					fmt.Fprintf(os.Stderr, "    replay failed: %v\n", replayErr)
					continue
				}
				pwRes = *replayRes
				// GET the workspace page again for the new session
				st, b, err = doJSON(http.MethodGet, pwRes.ContinueURL, nil, "", "", "https://auth.openai.com/", "")
				dbg("workspace-get-replay", st, b)
				var wsPage pageResponse
				if json.Unmarshal(b, &wsPage) == nil && wsPage.ContinueURL != "" {
					wsPostURL = wsPage.ContinueURL
				}
			}

			// POST workspace selection — try multiple possible endpoints
			s5, _ := getSentinel("authorize_continue")
			wsBody, _ := json.Marshal(map[string]string{"workspace_id": ws.ID})

			// Try 1: POST to authorize/continue (same endpoint used for email step)
			authContinue := "https://auth.openai.com/api/accounts/authorize/continue"
			st, b, err = doJSON(http.MethodPost, authContinue, wsBody, "application/json", "https://auth.openai.com", "https://auth.openai.com/workspace", s5)
			dbg("workspace-auth-continue-"+ws.Kind, st, b)
			if st != 200 {
				// Try 2: POST to the workspace URL itself
				st, b, err = doJSON(http.MethodPost, wsPostURL, wsBody, "application/json", "https://auth.openai.com", wsPostURL, s5)
				dbg("workspace-post-"+ws.Kind, st, b)
			}
			if st != 200 {
				// Try 3: POST to /api/accounts/workspace/select
				st, b, err = doJSON(http.MethodPost, "https://auth.openai.com/api/accounts/workspace/select", wsBody, "application/json", "https://auth.openai.com", "https://auth.openai.com/workspace", s5)
				dbg("workspace-api-select-"+ws.Kind, st, b)
			}
			if st != 200 {
				fmt.Fprintf(os.Stderr, "    workspace select failed (status=%d)\n", st)
				continue
			}
			var wsRes struct{ ContinueURL string `json:"continue_url"` }
			json.Unmarshal(b, &wsRes)

			// Follow callback
			callbackURL := wsRes.ContinueURL
			if callbackURL == "" {
				fmt.Fprintln(os.Stderr, "    no continue_url after workspace select, skipping")
				continue
			}
			st, _, err = doJSON(http.MethodGet, callbackURL, nil, "", "", "https://auth.openai.com/", "")
			dbg("callback-"+ws.Kind, st, nil)

			// Check session + plan
			plan, sessEmail := checkPlan(ctx, client, agent)
			fmt.Fprintf(os.Stderr, "    plan=%q email=%q\n", plan, sessEmail)

			cookies := exportCookies(jar)
			result := &cookieResult{
				Cookies:   cookies,
				Workspace: label,
				Plan:      plan,
				Email:     sessEmail,
			}

			isPaid := plan != "" && plan != "free" && !strings.Contains(strings.ToLower(plan), "free")
			if isPaid {
				fmt.Fprintf(os.Stderr, "  ✓ found paid plan: %q\n", plan)
				bestResult = result
				break
			}
			if bestResult == nil {
				bestResult = result // keep first as fallback
			}
		}

		if bestResult == nil || len(bestResult.Cookies) == 0 {
			fmt.Fprintln(os.Stderr, "FAIL: no workspace produced valid cookies")
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "RESULT: login OK, workspace=%q plan=%q cookies=%d\n", bestResult.Workspace, bestResult.Plan, len(bestResult.Cookies))
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(bestResult)
		return
	}

	// --- Single workspace / no chooser ---
	fmt.Fprintln(os.Stderr, "  no workspace chooser, following callback directly")
	st, _, err = doJSON(http.MethodGet, pwRes.ContinueURL, nil, "", "", "https://auth.openai.com/", "")
	dbg("callback", st, nil)

	plan, sessEmail := checkPlan(ctx, client, agent)
	cookies := exportCookies(jar)
	if len(cookies) == 0 {
		fmt.Fprintln(os.Stderr, "FAIL: no session cookies after login")
		os.Exit(1)
	}

	result := cookieResult{Cookies: cookies, Plan: plan, Email: sessEmail}
	fmt.Fprintf(os.Stderr, "RESULT: login OK, plan=%q cookies=%d\n", plan, len(cookies))
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.Encode(result)
}

type workspace struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type cookieOut struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Domain   string `json:"domain"`
	Path     string `json:"path"`
	Secure   bool   `json:"secure"`
	HTTPOnly bool   `json:"httpOnly"`
}

func exportCookies(jar *cookiejar.Jar) []cookieOut {
	uChat, _ := url.Parse("https://chatgpt.com/")
	jarCookies := jar.Cookies(uChat)
	out := make([]cookieOut, 0, len(jarCookies))
	for _, hc := range jarCookies {
		if hc == nil || hc.Name == "" || hc.Value == "" {
			continue
		}
		out = append(out, cookieOut{
			Name:     hc.Name,
			Value:    hc.Value,
			Domain:   ".chatgpt.com",
			Path:     "/",
			Secure:   true,
			HTTPOnly: strings.HasPrefix(hc.Name, "__Secure-") || strings.HasPrefix(hc.Name, "__Host-") || hc.Name == "__cf_bm" || hc.Name == "_cfuvid",
		})
	}
	return out
}

func checkPlan(ctx context.Context, client *http.Client, agent string) (plan, email string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://chatgpt.com/api/auth/session", nil)
	if err != nil {
		return "", ""
	}
	req.Header.Set("User-Agent", agent)
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode != 200 {
		return "", ""
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	resp.Body.Close()

	var sess struct {
		AccessToken string `json:"accessToken"`
		User        struct {
			Email string   `json:"email"`
			Groups []string `json:"groups"`
		} `json:"user"`
		AccountPlan struct {
			PlanType string `json:"plan_type"`
		} `json:"account_plan"`
	}
	json.Unmarshal(b, &sess)

	plan = sess.AccountPlan.PlanType
	if plan == "" {
		// Try to infer from groups
		for _, g := range sess.User.Groups {
			gl := strings.ToLower(g)
			if strings.Contains(gl, "plus") || strings.Contains(gl, "pro") || strings.Contains(gl, "team") || strings.Contains(gl, "enterprise") {
				plan = g
				break
			}
		}
	}
	if plan == "" && sess.AccessToken != "" {
		plan = "unknown-has-token"
	}
	return plan, sess.User.Email
}

type pageResponse struct {
	ContinueURL string `json:"continue_url"`
	Page        struct {
		Type    string `json:"type"`
		Payload struct {
			Workspaces []workspace `json:"workspaces"`
			Factors    []struct {
				FactorType string `json:"factor_type"`
				ID         string `json:"id"`
			} `json:"factors"`
		} `json:"payload"`
	} `json:"page"`
}

// replayLogin replays the full login flow up to the workspace chooser (for trying a different workspace).
func replayLogin(ctx context.Context, client *http.Client, agent, email, password, key string, hasTOTP bool, did string,
	doJSON func(string, string, []byte, string, string, string, string) (int, []byte, error),
	getSentinel func(string) (string, error)) (*pageResponse, error) {

	// CSRF
	st, b, err := doJSON(http.MethodGet, "https://chatgpt.com/api/auth/csrf", nil, "", "", "https://chatgpt.com/", "")
	if err != nil || st != 200 {
		return nil, fmt.Errorf("csrf %d", st)
	}
	var csrf struct{ CSRFToken string `json:"csrfToken"` }
	json.Unmarshal(b, &csrf)

	// Signin
	form := url.Values{"callbackUrl": {"https://chatgpt.com/"}, "csrfToken": {csrf.CSRFToken}, "json": {"true"}}.Encode()
	st, b, _ = doJSON(http.MethodPost, "https://chatgpt.com/api/auth/signin/openai", []byte(form), "application/x-www-form-urlencoded", "https://chatgpt.com", "https://chatgpt.com/", "")
	if st != 200 {
		return nil, fmt.Errorf("signin %d", st)
	}
	var signin struct{ URL string `json:"url"` }
	json.Unmarshal(b, &signin)

	// Authorize
	doJSON(http.MethodGet, signin.URL, nil, "", "", "https://chatgpt.com/", "")

	// Email
	s1, _ := getSentinel("authorize_continue")
	emailBody, _ := json.Marshal(map[string]any{"username": map[string]string{"value": email, "kind": "email"}})
	doJSON(http.MethodPost, "https://auth.openai.com/api/accounts/authorize/continue", emailBody, "application/json", "https://auth.openai.com", "https://auth.openai.com/log-in", s1)

	// Password
	doJSON(http.MethodGet, "https://auth.openai.com/log-in/password", nil, "", "", "https://auth.openai.com/log-in", "")
	s2, _ := getSentinel("password_verify")
	pwBody, _ := json.Marshal(map[string]string{"password": password})
	st, b, err = doJSON(http.MethodPost, "https://auth.openai.com/api/accounts/password/verify", pwBody, "application/json", "https://auth.openai.com", "https://auth.openai.com/log-in/password", s2)
	if err != nil || st != 200 {
		return nil, fmt.Errorf("password %d", st)
	}

	var res pageResponse
	json.Unmarshal(b, &res)

	// MFA if needed
	if (strings.Contains(res.Page.Type, "mfa") || strings.Contains(res.ContinueURL, "mfa")) && hasTOTP {
		factorID := ""
		for _, f := range res.Page.Payload.Factors {
			if f.FactorType == "totp" {
				factorID = f.ID
				break
			}
		}
		s3, _ := getSentinel("authorize_continue")
		issue, _ := json.Marshal(map[string]any{"id": factorID, "type": "totp", "force_fresh_challenge": false})
		doJSON(http.MethodPost, "https://auth.openai.com/api/accounts/mfa/issue_challenge", issue, "application/json", "https://auth.openai.com", res.ContinueURL, s3)

		if automation.TOTPSecondsLeft(time.Now()) <= 2 {
			time.Sleep(3 * time.Second)
		}
		code, _ := automation.TOTP(key, time.Now())
		s4, _ := getSentinel("authorize_continue")
		verifyBody, _ := json.Marshal(map[string]string{"id": factorID, "type": "totp", "code": code})
		st, b, err = doJSON(http.MethodPost, "https://auth.openai.com/api/accounts/mfa/verify", verifyBody, "application/json", "https://auth.openai.com", res.ContinueURL, s4)
		if err != nil || st != 200 {
			return nil, fmt.Errorf("mfa %d", st)
		}
		json.Unmarshal(b, &res)
	}

	return &res, nil
}
