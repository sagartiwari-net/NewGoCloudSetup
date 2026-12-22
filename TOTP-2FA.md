# 2FA code tool (TOTP) — manual + automation

Jis account par 2FA laga ho, uski **secret key** (Base32, jaise `JBSW Y3DP EHPK 3PXP`) paste karo → 6 digit code khud aa jata hai, har 30 second me badalta hai.
Yahi code Google Authenticator / Authy bhi dikhate hain.

## 1. Manual — website `https://2fa.upays.in`

- Code: `tools/totp-2fa-site/` (static site; koi server code, database ya login nahi)
- Key ya poora `otpauth://...` link paste karo → **Generate code** → **Copy code**
- Direct link: `https://2fa.upays.in/#key=SECRETKEY` (key `#` ke baad hai, isliye server ko kabhi nahi jati)
- Key browser ke bahar kahin nahi jati (`connect-src 'none'`). Page band/hide hote hi key clear ho jati hai.
- **Share customer link** = jiske paas link hai wo us key ke codes dekh sakta hai. Sirf authorized insaan ko do.
- Site private rakho: `noindex`, access log off (nginx conf me).

### Live karna (server par, ek baar)
1. DNS: `2fa.upays.in` ka A record server IP par (Cloudflare proxied theek hai).
2. aaPanel me alag site banane ki zarurat nahi (step 3 vhost khud banata hai). Pehle files: `./tools/totp-2fa-site/deploy.sh`
3. Vhost: `./tools/totp-2fa-site/install-nginx.sh` (aaPanel vhost folder me `2fa.upays.in.conf` banata hai, wildcard cert use karta hai, `nginx -t` fail ho to rollback)
4. Publish / update:
   ```bash
   cd /www/wwwroot/gt4rents.com/_repo && git pull origin main && ./tools/totp-2fa-site/deploy.sh
   ```

## 2. Automation — Go helper

File: `panel/panel-api/automation/totp.go` (tests: `totp_test.go`, RFC 6238 vectors).

```go
code, err := automation.TOTP(secret, time.Now())      // "287082"
left := automation.TOTPSecondsLeft(time.Now())        // seconds before the code changes
```

- `secret` plain Base32, spaces/dashes/lower case, ya poora `otpauth://` link — sab chalta hai.
- Agar `TOTPSecondsLeft` 3 se kam ho to 1-2 second ruk kar naya code lo (expire hote code reject hota hai).
- Secret ko credential ki tarah store karo (encrypted, jaise password `automation_credentials.password_enc`). Logs me kabhi print mat karo — `scrubAutomation` ke `secrets` list me add karo.
- **Wired (ChatGPT):** `automation_credentials.totp_enc` (encrypted) me key save hoti hai (API field `totp_key`, clear karne ko `clear_totp:true`). Login me password ke baad "mfa" step aaye to `chatgpt.go` `answerMFA` khud 6-digit code bhejta hai. Key na ho to error `ErrMFARequired`. Fake-OpenAI tests: `go test ./automation/chatgpt -run Login`.
- **Real account test (server par, kuch print/save nahi hota):**
  `CGPT_EMAIL=... CGPT_PASSWORD='...' CGPT_TOTP_KEY='...' go run ./cmd/chatgpt-login-test`
- **Dhyan:** OpenAI ke 2FA endpoints (`mfa/issue_challenge`, `mfa/verify`) yaad se likhe hain, real account par ek baar verify karna baaki hai. Panel UI me abhi key ka field nahi, sirf API.

## Check
- Sahi chal raha hai ya nahi: page par **Try an example** dabao → key `GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ`, aur Go test `go test ./automation -run TOTP`.
- Code galat aaye to server/PC ka time check karo (auto time on).
