package main

import (
	"encoding/json"
	"fmt"
	"github.com/rfmoscowsind/ARM-Cluster/internal/protocol"
	"testing"
	"time"
)

func TestAlertLifecycle(t *testing.T) {
	h := testHub(t)
	now := time.Now()
	s := protocol.Sample{Node: "node1", Instance: "00112233445566778899aabbccddeeff", Seq: 1, At: now.Add(-10000 * time.Millisecond).UnixMilli(), Cores: 4, RAMTotal: 100, DiskTotal: 100, DiskUsed: 88}
	ingest := func() {
		t.Helper()
		if w := request(h, "POST", "/api/v1/telemetry", s, "synthetic-agent", nil, ""); w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	step := func(used, total uint64) { s.Seq++; s.At += 2000; s.DiskUsed = used; s.DiskTotal = total; ingest() }
	ingest()
	admin := request(h, "POST", "/api/v1/login", map[string]string{"token": "synthetic-admin"}, "", nil, h.cfg.Origin).Result().Cookies()[0]
	viewer := request(h, "POST", "/api/v1/login", map[string]string{"token": "synthetic-viewer"}, "", nil, h.cfg.Origin).Result().Cookies()[0]
	alerts := func() []Alert {
		t.Helper()
		var out []Alert
		w := request(h, "GET", "/api/v1/alerts", nil, "", viewer, "")
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		return out
	}
	a := alerts()
	if len(a) != 1 || a[0].Severity != "warning" {
		t.Fatal(a)
	}
	path := fmt.Sprintf("/api/v1/alerts/%d/ack", a[0].ID)
	if w := request(h, "POST", path, map[string]any{}, "", viewer, h.cfg.Origin); w.Code != 403 {
		t.Fatal("viewer ack", w.Code)
	}
	if w := request(h, "POST", path, map[string]any{}, "", admin, h.cfg.Origin); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if alerts()[0].AckAt == nil {
		t.Fatal("missing ack")
	}
	step(97, 100)
	if a = alerts(); len(a) != 1 || a[0].Severity != "critical" || a[0].AckAt != nil {
		t.Fatal("escalation", a)
	}
	step(0, 0)
	if alerts()[0].Resolved != nil {
		t.Fatal("missing disk data falsely resolved")
	}
	step(50, 100)
	if alerts()[0].Resolved == nil {
		t.Fatal("not resolved")
	}
	step(90, 100)
	if a = alerts(); len(a) != 2 || a[0].Resolved != nil || a[0].ID == a[1].ID {
		t.Fatal("recurrence", a)
	}
	if e := h.refreshAlerts(now.Add(2 * time.Minute)); e != nil {
		t.Fatal(e)
	}
	a = alerts()
	found := false
	for _, x := range a {
		if x.Code == "telemetry" && x.Severity == "critical" && x.Resolved == nil {
			found = true
		}
	}
	if !found {
		t.Fatal("offline not detected", a)
	}
}
