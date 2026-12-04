package auth

import (
	"testing"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

func TestMatchTOTPStep(t *testing.T) {
	secret, _, err := NewTOTPKey("u@test.local")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_015, 0)
	code := func(at time.Time) string {
		c, err := totp.GenerateCodeCustom(secret, at, totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	step := now.Unix() / 30
	for _, d := range []int64{-1, 0, 1} {
		at := time.Unix((step+d)*30, 0)
		got, ok := MatchTOTPStep(secret, code(at), now)
		if !ok || got != step+d {
			t.Errorf("drift %d: step %d, %v; want %d", d, got, ok, step+d)
		}
	}
	// It accepts what ValidateTOTPCode accepts now.
	wall := time.Now()
	if _, ok := MatchTOTPStep(secret, code(wall), wall); !ok || !ValidateTOTPCode(secret, code(wall)) {
		t.Error("the current code is not accepted by both")
	}
	if _, ok := MatchTOTPStep(secret, code(now.Add(-90*time.Second)), now); ok {
		t.Error("a code three steps old matched")
	}
	for _, bad := range []string{"", "12345", "1234567", "abcdef"} {
		if _, ok := MatchTOTPStep(secret, bad, now); ok {
			t.Errorf("%q matched", bad)
		}
	}
	if _, ok := MatchTOTPStep("", code(now), now); ok {
		t.Error("matched without a secret")
	}
}
