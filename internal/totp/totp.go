// Package totp implements RFC 6238 time-based one-time passwords (SHA-1, 6 digits, 30 s).
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"io"
	"net/url"
	"strings"
)

const Period = 30

var enc = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewSecret returns a random 160-bit secret, base32 encoded. A failing random source is an error, not a panic.
func NewSecret() (string, error) {
	b := make([]byte, 20)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", err
	}
	return enc.EncodeToString(b), nil
}

// Code computes the code for a counter value (unix time / 30).
func Code(secret string, counter int64) (string, error) {
	key, err := enc.DecodeString(strings.ToUpper(strings.ReplaceAll(secret, " ", "")))
	if err != nil {
		return "", err
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(counter))
	m := hmac.New(sha1.New, key)
	m.Write(msg[:])
	sum := m.Sum(nil)
	o := sum[len(sum)-1] & 0x0f
	v := (binary.BigEndian.Uint32(sum[o:o+4]) & 0x7fffffff) % 1000000
	return fmt.Sprintf("%06d", v), nil
}

// Verify accepts the code for the current step or one step either side (clock drift).
// It returns the matched step so callers can refuse to accept it twice. last is the
// last step already used; steps <= last are rejected (replay protection).
func Verify(secret, code string, unix, last int64) (step int64, ok bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != 6 {
		return 0, false
	}
	cur := unix / Period
	for _, s := range []int64{cur, cur - 1, cur + 1} {
		if s <= last {
			continue
		}
		c, err := Code(secret, s)
		if err == nil && hmac.Equal([]byte(c), []byte(code)) {
			return s, true
		}
	}
	return 0, false
}

// URI is the otpauth:// link authenticator apps import.
func URI(issuer, account, secret string) string {
	return fmt.Sprintf("otpauth://totp/%s:%s?secret=%s&issuer=%s&algorithm=SHA1&digits=6&period=30",
		url.PathEscape(issuer), url.PathEscape(account), secret, url.QueryEscape(issuer))
}
