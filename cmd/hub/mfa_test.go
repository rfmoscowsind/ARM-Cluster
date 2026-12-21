package main

import (
	"encoding/base32"
	"testing"
	"time"
)

func TestTOTPReplayAndLogin(t *testing.T) {
	h := testHub(t)
	secret := []byte("12345678901234567890")
	h.cfg.AdminTOTP = base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret)
	if totpCode(secret, 1) != "287082" {
		t.Fatal("RFC 6238 value mismatch")
	}
	now := time.Now()
	step := now.Unix() / 30
	code := totpCode(secret, step)
	r := request(h, "POST", "/api/v1/login", map[string]string{"token": "synthetic-admin"}, "", nil, h.cfg.Origin)
	if r.Code != 401 {
		t.Fatal("MFA bypass", r.Code)
	}
	r = request(h, "POST", "/api/v1/login", map[string]string{"token": "synthetic-admin", "otp": code}, "", nil, h.cfg.Origin)
	if r.Code != 200 {
		t.Fatal("valid OTP rejected", r.Code)
	}
	r = request(h, "POST", "/api/v1/login", map[string]string{"token": "synthetic-admin", "otp": code}, "", nil, h.cfg.Origin)
	if r.Code != 401 {
		t.Fatal("replayed OTP accepted", r.Code)
	}
	if h.acceptOTP(totpCode(secret, step-1), now) {
		t.Fatal("older OTP accepted")
	}
}
