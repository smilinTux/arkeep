package auth

import (
	"crypto/subtle"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

// totpPeriod is the TOTP time step, the Google Authenticator default that
// ValidateTOTPCode uses too.
const totpPeriod = 30

// MatchTOTPStep checks code against secret like ValidateTOTPCode (six digits,
// SHA-1, 30 second steps, one step of clock drift either side of now) and
// returns the time step it matched: Unix time divided by 30. A caller that
// stores the last step it accepted can refuse the same code, or an older one,
// a second time.
func MatchTOTPStep(secret, code string, now time.Time) (int64, bool) {
	if secret == "" || len(code) != 6 {
		return 0, false
	}
	opts := totp.ValidateOpts{Period: totpPeriod, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1}
	step := now.Unix() / totpPeriod
	for _, s := range []int64{step - 1, step, step + 1} {
		want, err := totp.GenerateCodeCustom(secret, time.Unix(s*totpPeriod, 0).UTC(), opts)
		if err != nil {
			return 0, false
		}
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return s, true
		}
	}
	return 0, false
}
