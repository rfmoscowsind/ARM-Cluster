package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rfmoscowsind/ARM-Cluster/internal/protocol"
)

func TestFleetEnrollmentAndAuthorization(t *testing.T) {
	h := testHub(t)
	h.cfg.FleetEnabled = true
	h.cfg.FleetSubnet = "192.168.0.0/24"
	login := func(token string) *http.Cookie {
		r := request(h, "POST", "/api/v1/login", map[string]string{"token": token}, "", nil, h.cfg.Origin)
		if r.Code != 200 {
			t.Fatal(r.Code)
		}
		return r.Result().Cookies()[0]
	}
	admin, viewer := login("synthetic-admin"), login("synthetic-viewer")
	body := map[string]string{"op": "reserve", "id": "node3", "name": "Node 3", "address": "192.168.0.10", "password": "synthetic-admin", "confirm": "node3"}
	call := func(cookie *http.Cookie, origin string) *httptest.ResponseRecorder {
		return request(h, "POST", "/api/v1/fleet/enrollment", body, "", cookie, origin)
	}
	if w := call(viewer, h.cfg.Origin); w.Code != 403 {
		t.Fatal("viewer", w.Code)
	}
	if w := call(admin, "https://wrong.example"); w.Code != 403 {
		t.Fatal("origin", w.Code)
	}
	body["confirm"] = "wrong"
	if w := call(admin, h.cfg.Origin); w.Code != 400 {
		t.Fatal("confirmation", w.Code)
	}
	body["confirm"] = "node3"
	body["address"] = "10.1.1.1"
	if w := call(admin, h.cfg.Origin); w.Code != 400 {
		t.Fatal("subnet", w.Code)
	}
	body["address"] = "192.168.0.10"
	w := call(admin, h.cfg.Origin)
	var reserve map[string]any
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &reserve) != nil {
		t.Fatal("reserve", w.Code, w.Body.String())
	}
	code := reserve["code"].(string)
	claim := func(source string, code string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(map[string]string{"id": "node3", "code": code})
		r := httptest.NewRequest("POST", "/api/v1/enroll", bytes.NewReader(b))
		r.RemoteAddr = source + ":12345"
		w := httptest.NewRecorder()
		h.handler().ServeHTTP(w, r)
		return w
	}
	if w = claim("192.168.0.11", code); w.Code != 403 {
		t.Fatal("source", w.Code)
	}
	if w = claim("192.168.0.10", strings.Repeat("a", 64)); w.Code != 403 {
		t.Fatal("wrong code", w.Code)
	}
	w = claim("192.168.0.10", code)
	var claimed map[string]string
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &claimed) != nil {
		t.Fatal("claim", w.Code, w.Body.String())
	}
	if w = claim("192.168.0.10", code); w.Code != 403 {
		t.Fatal("replay", w.Code)
	}
	token := claimed["token"]
	if token == code || !validHash(token) {
		t.Fatal("credential separation")
	}
	if _, ok := h.registeredNode("node3"); ok {
		t.Fatal("premature registration")
	}
	sample := protocol.Sample{Node: "node3", Instance: "00112233445566778899aabbccddeeff", Seq: 1, At: time.Now().UnixMilli(), Cores: 4, RAMTotal: 1024}
	// A claimed node appears in the tree only after a valid telemetry sample.
	ingest := func(source string) *httptest.ResponseRecorder {
		data, _ := json.Marshal(sample)
		r := httptest.NewRequest("POST", "/api/v1/telemetry", bytes.NewReader(data))
		r.RemoteAddr = source + ":12345"
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.handler().ServeHTTP(w, r)
		return w
	}
	if w = ingest("192.168.0.11"); w.Code != 403 {
		t.Fatal("wrong telemetry source", w.Code)
	}
	if w = ingest("192.168.0.10"); w.Code != 200 {
		t.Fatal("telemetry", w.Code, w.Body.String())
	}
	if _, ok := h.registeredNode("node3"); !ok {
		t.Fatal("missing registered node")
	}
	w = request(h, "GET", "/api/v1/fleet", nil, "", admin, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), code) || strings.Contains(w.Body.String(), token) {
		t.Fatal("credential exposure")
	}
	body["op"] = "cancel"
	if w = call(admin, h.cfg.Origin); w.Code != 409 {
		t.Fatal("active node canceled", w.Code)
	}
}
func TestFleetActionsFailClosed(t *testing.T) {
	h := testHub(t)
	h.cfg.FleetEnabled = true
	h.cfg.FleetSubnet = "192.168.0.0/24"
	admin := request(h, "POST", "/api/v1/login", map[string]string{"token": "synthetic-admin"}, "", nil, h.cfg.Origin).Result().Cookies()[0]
	viewer := request(h, "POST", "/api/v1/login", map[string]string{"token": "synthetic-viewer"}, "", nil, h.cfg.Origin).Result().Cookies()[0]
	b := map[string]string{"id": "node1", "action": "reboot", "request_id": strings.Repeat("a", 64), "confirm": "node1", "password": "synthetic-admin"}
	do := func(c *http.Cookie) *httptest.ResponseRecorder {
		return request(h, "POST", "/api/v1/fleet/action", b, "", c, h.cfg.Origin)
	}
	if w := do(viewer); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := do(admin); w.Code != 409 {
		t.Fatal("power without root key", w.Code)
	}
	b["action"] = "arbitrary shell"
	if w := do(admin); w.Code != 400 {
		t.Fatal("allowlist", w.Code)
	}
	b["action"] = "reboot"
	b["password"] = "wrong"
	if w := do(admin); w.Code != 401 {
		t.Fatal("reauth", w.Code)
	}
	if _, e := h.rootRun(h.nodes["node1"], fleetKeyInfo{}, "arbitrary shell", nil, time.Second); e == nil {
		t.Fatal("arbitrary SSH command allowed")
	}
}
