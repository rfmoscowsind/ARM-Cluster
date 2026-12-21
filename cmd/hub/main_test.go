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
