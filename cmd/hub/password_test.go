package main

import (
	"path/filepath"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestPasswordLoginAndConsoleReauthentication(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("admin"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	h, err := newHub(Config{
		Origin:            "https://lab.example",
		AdminPasswordHash: string(hash),
		DB:                filepath.Join(t.TempDir(), "password.db"),
		Nodes: []Node{{
			ID: "node1", Name: "Node 1", Address: "192.168.0.2",
			TokenHash: digest("agent"), SSHUser: "madnops",
			SSHKey: "/tmp/mock-key", SSHFingerprint: "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.db.Close()

	if got := request(h, "POST", "/api/v1/login", map[string]string{"username": "root", "password": "admin"}, "", nil, h.cfg.Origin); got.Code != 401 {
		t.Fatalf("unexpected username accepted: %d", got.Code)
	}
	if got := request(h, "POST", "/api/v1/login", map[string]string{"username": "admin", "password": "wrong"}, "", nil, h.cfg.Origin); got.Code != 401 {
		t.Fatalf("wrong password accepted: %d", got.Code)
	}
	if got := request(h, "POST", "/api/v1/login", map[string]string{"token": "admin"}, "", nil, h.cfg.Origin); got.Code != 401 {
		t.Fatalf("legacy token accepted after password migration: %d", got.Code)
	}
	login := request(h, "POST", "/api/v1/login", map[string]string{"username": "admin", "password": "admin"}, "", nil, h.cfg.Origin)
	if login.Code != 200 || len(login.Result().Cookies()) != 1 {
		t.Fatalf("password login failed: %d %s", login.Code, login.Body.String())
	}
	cookie := login.Result().Cookies()[0]
	if got := request(h, "POST", "/api/v1/nodes/node1/console", map[string]string{"password": "wrong"}, "", cookie, h.cfg.Origin); got.Code != 401 {
		t.Fatalf("wrong console password accepted: %d", got.Code)
	}
	if got := request(h, "POST", "/api/v1/nodes/node1/console", map[string]string{"password": "admin"}, "", cookie, h.cfg.Origin); got.Code != 502 {
		t.Fatalf("valid password passed reauthentication but synthetic SSH key path is unavailable: %d %s", got.Code, got.Body.String())
	}
}
