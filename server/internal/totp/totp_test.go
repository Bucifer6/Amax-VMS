package totp

import (
	"encoding/base32"
	"strings"
	"testing"
	"time"
)

// The RFC 6238 test key for SHA-1, "12345678901234567890".
var rfcSecret = base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))

func TestRFC6238Vectors(t *testing.T) {
	// The RFC gives 8 digits; the last 6 are the 6-digit code.
	for unix, want := range map[int64]string{
		59:          "94287082",
		1111111109:  "07081804",
		1111111111:  "14050471",
		1234567890:  "89005924",
		2000000000:  "69279037",
		20000000000: "65353130",
	} {
		got, err := Code(rfcSecret, StepAt(time.Unix(unix, 0)))
		if err != nil || got != want[2:] {
			t.Errorf("at %d: %s %v, want %s", unix, got, err, want[2:])
		}
	}
}

func TestVerify(t *testing.T) {
	now := time.Unix(1234567890, 0)
	code, _ := Code(rfcSecret, StepAt(now))
	step, ok := Verify(rfcSecret, code[:3]+" "+code[3:], now, 0)
	if !ok || step != StepAt(now) {
		t.Fatal("current code refused")
	}
	if _, ok := Verify(rfcSecret, code, now, step); ok {
		t.Fatal("code used twice")
	}
	if _, ok := Verify(rfcSecret, code, now.Add(Step), 0); !ok {
		t.Fatal("code from 30 s ago refused")
	}
	if _, ok := Verify(rfcSecret, code, now.Add(3*Step), 0); ok {
		t.Fatal("old code accepted")
	}
	if _, ok := Verify(rfcSecret, "12345", now, 0); ok {
		t.Fatal("short code accepted")
	}
}

func TestSecretAndURI(t *testing.T) {
	s, err := NewSecret()
	if err != nil || len(s) != 32 {
		t.Fatalf("secret %q %v", s, err)
	}
	if _, err := Code(s, 1); err != nil {
		t.Fatal(err)
	}
	uri := URI("Amax VMS", "jo@site", s)
	if !strings.HasPrefix(uri, "otpauth://totp/Amax%20VMS:jo@site?") || !strings.Contains(uri, "secret="+s) || !strings.Contains(uri, "issuer=Amax+VMS") {
		t.Fatalf("uri %s", uri)
	}
}
