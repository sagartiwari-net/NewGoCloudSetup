// chatgpt-login-test logs in to ChatGPT once with email + password (+ 2FA key) and prints only
// whether it worked. Nothing secret is printed or saved: no cookies, no codes, no password.
//
//	CGPT_EMAIL=you@x.com CGPT_PASSWORD='...' CGPT_TOTP_KEY='BASE32KEY' go run ./cmd/chatgpt-login-test
//
// Values come from environment variables so they stay out of shell history and `ps`.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"panel-api/automation"
	"panel-api/automation/chatgpt"
	"time"
)

func main() {
	email, password, key := os.Getenv("CGPT_EMAIL"), os.Getenv("CGPT_PASSWORD"), os.Getenv("CGPT_TOTP_KEY")
	if email == "" || password == "" {
		fmt.Println("Set CGPT_EMAIL and CGPT_PASSWORD (and CGPT_TOTP_KEY if the account has 2FA).")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if key != "" {
		if _, err := automation.TOTP(key, time.Now()); err != nil {
			fmt.Println("RESULT: the 2FA key is not valid Base32 / otpauth link")
			os.Exit(1)
		}
		ctx = chatgpt.WithLoginTOTP(ctx, key)
		fmt.Println("2FA key: loaded (not printed)")
	}
	cookies, err := chatgpt.Recipe{}.Login(ctx, email, password)
	switch {
	case err == nil:
		fmt.Printf("RESULT: login OK, session cookie received (%d cookies, values not printed)\n", len(cookies))
	case errors.Is(err, chatgpt.ErrMFARequired):
		fmt.Println("RESULT: account has 2FA but CGPT_TOTP_KEY was not set")
		os.Exit(1)
	default:
		fmt.Println("RESULT: login failed:", err)
		os.Exit(1)
	}
}
