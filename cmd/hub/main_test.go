package main

import (
	"bytes"
	"encoding/json"
	"github.com/rfmoscowsind/ARM-Cluster/internal/protocol"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestIngestAndAuth(t *testing.T) {
	h, e := newHub(Config{Origin: "https://lab.example", AdminHash: digest("admin-secret"), DB: filepath.Join(t.TempDir(), "test.db"), Nodes: []Node{{ID: "a", Name: "Node A", Address: "192.168.0.2", TokenHash: digest("agent-a")}}})
	if e != nil {
		t.Fatal(e)
	}
	defer h.db.Close()
	mux := h.handler()
	s := protocol.Sample{Node: "a", Instance: "0123456789abcdef0123456789abcdef", Seq: 1, At: time.Now().UnixMilli(), Cores: 4, RAMTotal: 1024}
	call := func(token string, s protocol.Sample) int {
		b, _ := json.Marshal(s)
		r := httptest.NewRequest("POST", "/api/v1/telemetry", bytes.NewReader(b))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	if call("bad", s) != 401 || call("agent-a", s) != 200 || call("agent-a", s) != 200 {
		t.Fatal("auth or duplicate failure")
	}
	s.RAMUsed = 1
	if call("agent-a", s) != 409 {
		t.Fatal("conflict accepted")
	}
	var n int
	if h.db.QueryRow("SELECT count(*) FROM samples").Scan(&n) != nil || n != 1 {
		t.Fatal("duplicate persisted", n)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/nodes", nil))
	if w.Code != 401 {
		t.Fatal("unauthenticated read")
	}
	r := httptest.NewRequest("POST", "/api/v1/login", bytes.NewBufferString("{\"token\":\"admin-secret\"}"))
	r.Header.Set("Origin", "https://evil.example")
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("origin accepted")
	}
}


func TestNodeInventoryIncludesStaticHardwareMetadata(t *testing.T) {
	h, err := newHub(Config{
		Origin:    "https://lab.example",
		AdminHash: digest("admin-secret"),
		DB:        filepath.Join(t.TempDir(), "hardware-inventory.db"),
		Nodes: []Node{{
			ID:          "stb22",
			Name:        "STB22 armbian-server-22",
			Address:     "192.168.0.22",
			TokenHash:   digest("agent-secret"),
			BoardModel:  "ZTE B860H",
			SoCModel:    "Amlogic S905X (Meson GXL)",
			CPUTopology: "4× Cortex-A53",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.db.Close()

	mux := h.handler()
	login := httptest.NewRequest(http.MethodPost, "/api/v1/login", bytes.NewBufferString(`{"token":"admin-secret"}`))
	login.Header.Set("Origin", "https://lab.example")
	loginResponse := httptest.NewRecorder()
	mux.ServeHTTP(loginResponse, login)
	if loginResponse.Code != http.StatusOK {
		t.Fatalf("login status = %d, body=%s", loginResponse.Code, loginResponse.Body.String())
	}
	cookies := loginResponse.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("login did not issue a session cookie")
	}

	request := httptest.NewRequest(http.MethodGet, "/api/v1/nodes", nil)
	request.AddCookie(cookies[0])
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("nodes status = %d, body=%s", response.Code, response.Body.String())
	}
	var nodes []NodeView
	if err := json.Unmarshal(response.Body.Bytes(), &nodes); err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 {
		t.Fatalf("node count = %d", len(nodes))
	}
	got := nodes[0]
	if got.BoardModel != "ZTE B860H" || got.SoCModel != "Amlogic S905X (Meson GXL)" || got.CPUTopology != "4× Cortex-A53" {
		t.Fatalf("hardware metadata not exposed: %+v", got)
	}
}
