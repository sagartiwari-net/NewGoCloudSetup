package automation

import (
	"testing"
	"time"
)

func TestTOTPRFC6238Vectors(t *testing.T) {
	// RFC 6238 appendix B, SHA-1, secret "12345678901234567890".
	const secret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	for _, c := range []struct {
		unix int64
		want string
	}{
		{59, "94287082"},
		{1111111109, "07081804"},
		{1111111111, "14050471"},
		{1234567890, "89005924"},
		{2000000000, "69279037"},
	} {
		got, err := TOTPDigits(secret, time.Unix(c.unix, 0), 8)
		if err != nil || got != c.want {
			t.Fatalf("t=%d got %q err %v want %q", c.unix, got, err, c.want)
		}
	}
	six, err := TOTP(secret, time.Unix(59, 0))
	if err != nil || six != "287082" {
		t.Fatalf("6 digit got %q err %v", six, err)
	}
}

func TestTOTPSecretFormats(t *testing.T) {
	at := time.Unix(1234567890, 0)
	want, _ := TOTP("GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ", at)
	for _, in := range []string{
		"gezd gnbv gy3t qojq gezd gnbv gy3t qojq",
		"GEZDGNBV-GY3TQOJQ-GEZDGNBV-GY3TQOJQ",
		"otpauth://totp/Site:me?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&issuer=Site",
	} {
		got, err := TOTP(in, at)
		if err != nil || got != want {
			t.Fatalf("%q got %q err %v want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "not base32!", "otpauth://totp/x?issuer=y"} {
		if _, err := TOTP(bad, at); err == nil {
			t.Fatalf("%q should fail", bad)
		}
	}
}

func TestTOTPSecondsLeft(t *testing.T) {
	if got := TOTPSecondsLeft(time.Unix(60, 0)); got != 30 {
		t.Fatalf("got %d", got)
	}
	if got := TOTPSecondsLeft(time.Unix(89, 0)); got != 1 {
		t.Fatalf("got %d", got)
	}
}
