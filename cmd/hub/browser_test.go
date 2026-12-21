package main

import (
	"context"
	"github.com/rfmoscowsind/ARM-Cluster/internal/protocol"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Browser QA starts a loopback-only synthetic httptest server, never a deployed hub.
func TestBrowserQA(t *testing.T) {
	if os.Getenv("ARM_BROWSER_QA") != "1" {
		t.Skip("optional Chromium/Playwright fixture")
	}
	h := testHub(t)
	web, e := filepath.Abs("../../web/dist")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(web, "index.html")); e != nil {
		t.Fatal("build frontend before browser QA")
	}
	h.cfg.Web = web
	server := httptest.NewTLSServer(h.handler())
	defer server.Close()
	h.cfg.Origin = server.URL
	cpu := 12.5
	now := time.Now().Add(-2 * time.Second).UnixMilli()
	s := protocol.Sample{Node: "node1", Instance: "00112233445566778899aabbccddeeff", Seq: 1, At: now, Cores: 4, RAMTotal: 1024, RAMUsed: 512, CPU: &cpu, DiskTotal: 100, DiskUsed: 97, Lifetime: "0x0b 0x0b", Services: map[string]string{"ssh.service": "active"}, ServicesAt: now}
	if w := request(h, "POST", "/api/v1/telemetry", s, "synthetic-agent", nil, ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	script, e := filepath.Abs("../../web/qa/browser.cjs")
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", script, server.URL)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "NODE_PATH=" + os.Getenv("NODE_PATH"), "ARM_CHROMIUM=" + os.Getenv("ARM_CHROMIUM"), "TMPDIR=" + os.TempDir()}
	out, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("browser QA: %v\n%s", e, out)
	}
	t.Log(string(out))
}
