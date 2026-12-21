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

func testHub(t *testing.T) *Hub {
	t.Helper()
	h, e := newHub(Config{Origin: "https://lab.example", AdminHash: digest("synthetic-admin"), ViewerHash: digest("synthetic-viewer"), DB: filepath.Join(t.TempDir(), "db"), Nodes: []Node{{ID: "node1", Name: "Node 1", Address: "192.168.0.2", TokenHash: digest("synthetic-agent")}, {ID: "node2", Name: "Node 2", Address: "192.168.0.3", TokenHash: digest("synthetic-agent2")}}})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { h.db.Close() })
	return h
}

func request(h *Hub, method, path string, body any, token string, cookie *http.Cookie, origin string) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	h.handler().ServeHTTP(w, r)
	return w
}

func TestHistoryAndFreshness(t *testing.T) {
	h := testHub(t)
	now := time.Now().UnixMilli()
	s := protocol.Sample{Node: "node1", Instance: "00112233445566778899aabbccddeeff", Seq: 5, At: now - 20000, Cores: 4, RAMTotal: 1024, RAMUsed: 512}
	if w := request(h, "POST", "/api/v1/telemetry", s, "synthetic-agent2", nil, ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := request(h, "POST", "/api/v1/telemetry", s, "synthetic-agent", nil, ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	s.Seq = 4
	s.At += 5000
	if w := request(h, "POST", "/api/v1/telemetry", s, "synthetic-agent", nil, ""); w.Code != 409 {
		t.Fatal("sequence regression", w.Code)
	}
	s.Seq = 6
	s.At = now - 18000
	if w := request(h, "POST", "/api/v1/telemetry", s, "synthetic-agent", nil, ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	// Simulate a historical record without changing the clock or live device.
	s.Instance = "ffeeddccbbaa99887766554433221100"
	s.Seq = 1
	s.At = now - 12*3600000
	insertHistorical(t, h, s)
	login := request(h, "POST", "/api/v1/login", map[string]string{"token": "synthetic-viewer"}, "", nil, h.cfg.Origin)
	if login.Code != 200 {
		t.Fatal(login.Code)
	}
	cookie := login.Result().Cookies()[0]
	w := request(h, "GET", "/api/v1/nodes", nil, "", cookie, "")
	var views []NodeView
	if e := json.Unmarshal(w.Body.Bytes(), &views); e != nil || len(views) != 2 || views[0].State != "stale" || views[1].State != "never seen" {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, rng := range []string{"1h", "24h", "7d"} {
		w = request(h, "GET", "/api/v1/nodes/node1/history?range="+rng, nil, "", cookie, "")
		var series struct {
			Start, End, Step int64
			Points           []HistoryPoint
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &series) != nil || len(series.Points) == 0 {
			t.Fatal(w.Code, w.Body.String())
		}
		total := 0
		for _, p := range series.Points {
			total += p.Count
			if p.RAM == nil || *p.RAM != 50 || p.CPU != nil {
				t.Fatal("wrong aggregate", p)
			}
		}
		if rng == "1h" && total != 2 || rng != "1h" && total != 3 {
			t.Fatal("wrong history coverage", rng, total)
		}
	}
	if w = request(h, "GET", "/api/v1/nodes/node1/history?range=invalid", nil, "", cookie, ""); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w = request(h, "POST", "/api/v1/nodes/node1/console", map[string]string{"token": "synthetic-admin"}, "", cookie, h.cfg.Origin); w.Code != 403 {
		t.Fatal("viewer console", w.Code)
	}
	if w = request(h, "GET", "/go.mod", nil, "", nil, ""); w.Code != 404 {
		t.Fatal("unexpected static file", w.Code)
	}
}
func TestConfigAndConditions(t *testing.T) {
	h := testHub(t)
	c := h.cfg
	c.Nodes = append([]Node(nil), c.Nodes...)
	c.Nodes[1].TokenHash = c.Nodes[0].TokenHash
	if x, e := newHub(c); e == nil {
		x.db.Close()
		t.Fatal("duplicate token accepted")
	}
	c = h.cfg
	c.Origin = "https://example.invalid/path"
	if x, e := newHub(c); e == nil {
		x.db.Close()
		t.Fatal("invalid origin accepted")
	}
	s := protocol.Sample{Lifetime: "0x0b 0x0b", PreEOL: "0x01"}
	a := conditions("fresh", &s)
	if len(a) != 1 || a[0].Severity != "critical" {
		t.Fatal(a)
	}
	if a := conditions("never seen", nil); len(a) != 1 || a[0].Severity != "info" {
		t.Fatal(a)
	}
}
