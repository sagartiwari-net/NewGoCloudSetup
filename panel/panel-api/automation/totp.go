package automation

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"net/url"
	"strings"
	"time"
)

// ErrBadTOTPSecret means the saved 2FA secret is not valid Base32 (or an otpauth:// link without one).
var ErrBadTOTPSecret = errors.New("invalid 2FA secret")

// TOTPPeriod is the standard authenticator step.
const TOTPPeriod = 30 * time.Second

// CleanTOTPSecret accepts a plain Base32 key, one with spaces or dashes, lower case,
// or a full otpauth:// link, and returns the bare upper-case key.
func CleanTOTPSecret(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToLower(raw), "otpauth://") {
		u, err := url.Parse(raw)
		if err != nil {
			return ""
		}
		raw = u.Query().Get("secret")
	}
	raw = strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, raw)
	return strings.ToUpper(strings.TrimRight(raw, "="))
}

// TOTP returns the current 6-digit RFC 6238 code (SHA-1, 30 s) for the secret.
// This is what authenticator apps and the 2FA page show; use it when an automation
// login hits a "enter the 6-digit code" step.
func TOTP(secret string, at time.Time) (string, error) {
	return TOTPDigits(secret, at, 6)
}

// TOTPDigits is TOTP with a custom digit count (6 for normal use, 8 for RFC test vectors).
func TOTPDigits(secret string, at time.Time, digits int) (string, error) {
	key := CleanTOTPSecret(secret)
	if key == "" || digits < 6 || digits > 8 {
		return "", ErrBadTOTPSecret
	}
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(key)
	if err != nil || len(raw) == 0 {
		return "", ErrBadTOTPSecret
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(at.Unix()/int64(TOTPPeriod/time.Second)))
	mac := hmac.New(sha1.New, raw)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	bin := (uint32(sum[off])&0x7f)<<24 | uint32(sum[off+1])<<16 | uint32(sum[off+2])<<8 | uint32(sum[off+3])
	mod := uint32(1)
	for i := 0; i < digits; i++ {
		mod *= 10
	}
	code := bin % mod
	out := make([]byte, digits)
	for i := digits - 1; i >= 0; i-- {
		out[i] = byte('0' + code%10)
		code /= 10
	}
	return string(out), nil
}

// TOTPSecondsLeft is how long the current code stays valid. Wait for a new code
// when this is very small, so a code is not rejected as it expires.
func TOTPSecondsLeft(at time.Time) int {
	step := int64(TOTPPeriod / time.Second)
	return int(step - at.Unix()%step)
}
