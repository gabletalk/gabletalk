package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238 default algorithm
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// TOTP parameters per RFC 6238 (HMAC-SHA1, 30 s step, 6 digits).
const (
	TOTPStepSeconds = 30
	totpDigits      = 6
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret returns a random 160-bit secret.
func NewTOTPSecret() []byte {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	return b
}

// EncodeSecret renders the secret as Base32 for authenticator apps.
func EncodeSecret(s []byte) string { return b32.EncodeToString(s) }

// OTPAuthURI builds the provisioning URI.
func OTPAuthURI(issuer, account string, secret []byte) string {
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{}
	q.Set("secret", EncodeSecret(secret))
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// TOTPCode computes the code for a counter value (RFC 4226 dynamic truncation).
func TOTPCode(secret []byte, step int64) string {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(step))
	m := hmac.New(sha1.New, secret)
	m.Write(buf[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", v%1000000)
}

// TOTPStep returns the time step for t.
func TOTPStep(t time.Time) int64 { return t.Unix() / TOTPStepSeconds }

// VerifyTOTP checks code within +-1 step of now and returns the matching step.
// Callers must additionally reject steps <= the last used step (replay protection).
func VerifyTOTP(secret []byte, code string, now time.Time) (int64, bool) {
	code = strings.TrimSpace(code)
	if len(code) != totpDigits {
		return 0, false
	}
	cur := TOTPStep(now)
	found := int64(-1)
	for d := int64(-1); d <= 1; d++ {
		if subtle.ConstantTimeCompare([]byte(TOTPCode(secret, cur+d)), []byte(code)) == 1 {
			found = cur + d
		}
	}
	return found, found >= 0
}

// NewRecoveryCode returns a code like "k3x9a-p2m7q".
func NewRecoveryCode() string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	const alpha = "abcdefghjkmnpqrstuvwxyz23456789"
	out := make([]byte, 0, 11)
	for i, x := range b {
		if i == 5 {
			out = append(out, '-')
		}
		out = append(out, alpha[int(x)%len(alpha)])
	}
	return string(out)
}

// NormalizeRecoveryCode lower-cases and trims user input.
func NormalizeRecoveryCode(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
