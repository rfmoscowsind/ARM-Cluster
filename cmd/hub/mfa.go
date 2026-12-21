package main

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
)

func totpSecret(secret string) ([]byte, error) {
	b, e := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.TrimRight(strings.ToUpper(strings.TrimSpace(secret)), "="))
	if e != nil || len(b) < 20 || len(b) > 128 {
		return nil, errors.New("invalid TOTP secret")
	}
	return b, nil
}
func totpCode(secret []byte, step int64) string {
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, secret)
	mac.Write(counter[:])
	b := mac.Sum(nil)
	offset := int(b[len(b)-1] & 15)
	value := binary.BigEndian.Uint32(b[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", value%1000000)
}
func (h *Hub) acceptOTP(code string, now time.Time) bool {
	if len(code) != 6 {
		return false
	}
	secret, e := totpSecret(h.cfg.AdminTOTP)
	if e != nil {
		return false
	}
	current := now.Unix() / 30
	matched := int64(-1)
	for _, step := range []int64{current - 1, current, current + 1} {
		if subtle.ConstantTimeCompare([]byte(code), []byte(totpCode(secret, step))) == 1 && step > matched {
			matched = step
		}
	}
	if matched < 0 {
		return false
	}
	result, e := h.db.Exec("INSERT INTO mfa_steps(secret_id,last_step) VALUES(?,?) ON CONFLICT(secret_id) DO UPDATE SET last_step=excluded.last_step WHERE excluded.last_step>mfa_steps.last_step", digest(string(secret)), matched)
	if e != nil {
		return false
	}
	n, e := result.RowsAffected()
	return e == nil && n == 1
}
