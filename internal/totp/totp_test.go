package totp

import (
	"strings"
	"testing"
	"time"
)

func TestTOTP(t *testing.T) {
	sec := NewSecret()
	code, err := hotp(sec, uint64(time.Now().Unix()/30))
	if err != nil || len(code) != 6 {
		t.Fatalf("hotp: %v code=%q", err, code)
	}
	if !Validate(sec, code) {
		t.Fatal("valid code rejected")
	}
	if Validate(sec, "000000") && code != "000000" {
		t.Fatal("wrong code accepted")
	}
	if !strings.HasPrefix(URL("MoorMail", "admin", sec), "otpauth://totp/") {
		t.Fatal("bad otpauth url")
	}
}
