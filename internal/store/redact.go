package store

import (
	"regexp"
	"strings"
)

var (
	// Matches verification/OTP keyword followed closely by a 4-8 digit code (e.g. "Your OTP is 482910", "login code: 123-456").
	otpAfterKeywordRe = regexp.MustCompile(`(?i)(\b(?:otp|one[\s-]?time(?:\s+pass(?:word|code))?|verification\s+code|security\s+code|login\s+code|auth(?:entication)?\s+code|passcode|2fa\s+code|confirm(?:ation)?\s+code)\b[^0-9\n]{0,24}?)(\b\d{4,8}\b|\b\d{3}[-\s]\d{3}\b)`)
	// Matches a 4-8 digit code immediately before an OTP keyword (e.g. "482910 is your WhatsApp verification code").
	otpBeforeKeywordRe = regexp.MustCompile(`(?i)(\b\d{4,8}\b|\b\d{3}[-\s]\d{3}\b)([^0-9\n]{1,24}\bis\s+your\s+(?:[a-z0-9]+\s+){0,2}(?:otp|verification\s+code|security\s+code|login\s+code|one[\s-]?time\s+pass(?:word|code)|passcode)\b)`)
)

// RedactOTP masks one-time verification codes while leaving ordinary numbers (invoices, dates, amounts) intact.
func RedactOTP(s string) string {
	if len(s) < 6 {
		return s
	}
	lower := strings.ToLower(s)
	if !strings.Contains(lower, "otp") &&
		!strings.Contains(lower, "code") &&
		!strings.Contains(lower, "passcode") &&
		!strings.Contains(lower, "one-time") &&
		!strings.Contains(lower, "one time") {
		return s
	}
	out := otpAfterKeywordRe.ReplaceAllString(s, "${1}[REDACTED_OTP]")
	out = otpBeforeKeywordRe.ReplaceAllString(out, "[REDACTED_OTP]${2}")
	return out
}
