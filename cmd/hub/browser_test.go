package main

import (
	"context"
	"encoding/pem"
	"fmt"
	"github.com/rfmoscowsind/ARM-Cluster/internal/protocol"
	"golang.org/x/crypto/ssh"
	"net"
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
	h.cfg.FleetEnabled = true
	h.cfg.FleetSubnet = "192.168.0.0/24"
	web, e := filepath.Abs("../../web/dist")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(web, "index.html")); e != nil {
		t.Fatal("build frontend before browser QA")
	}
	h.cfg.Web = web
	private, client := keyPair(t)
	_, host := keyPair(t)
	block, e := ssh.MarshalPrivateKey(private, "synthetic-browser-only")
	if e != nil {
		t.Fatal(e)
	}
	keyfile := filepath.Join(t.TempDir(), "test.key")
	if e = os.WriteFile(keyfile, pem.EncodeToMemory(block), 0600); e != nil {
		t.Fatal(e)
	}
	n := h.nodes["node1"]
	n.SSHUser = "lab"
	n.SSHKey = keyfile
	n.SSHFingerprint = ssh.FingerprintSHA256(host.PublicKey())
	h.nodes[n.ID] = n
	h.cfg.Nodes[0] = n
	addr, resize := mockSSH(t, client, host)
	h.dialSSH = func(network, address string, timeout time.Duration) (net.Conn, error) {
		if address != "192.168.0.2:22" {
			return nil, fmt.Errorf("unexpected synthetic target")
		}
		return net.DialTimeout("tcp", addr, timeout)
	}
	for i := 3; i <= 4; i++ {
		n := Node{ID: fmt.Sprintf("node%d", i), Name: fmt.Sprintf("Node %d", i), Address: fmt.Sprintf("192.168.0.%d", i+1), TokenHash: digest(fmt.Sprintf("synthetic-agent%d", i))}
		h.cfg.Nodes = append(h.cfg.Nodes, n)
		h.nodes[n.ID] = n
	}
	server := httptest.NewTLSServer(h.handler())
	defer server.Close()
	h.cfg.Origin = server.URL
	now := time.Now().Add(-2 * time.Second).UnixMilli()
	cpu, temp, rx, tx, up, load, load5, load15 := 12.5, 48.0, 8400000.0, 2700000.0, 93741.0, 0.24, 0.18, 0.12
	processesRunning, processesTotal := uint64(2), uint64(123)
	cpuFreq, cpuMaxFreq := uint64(1512000000), uint64(1512000000)
	diskRead, diskWrite := 524288.0, 262144.0
	s := protocol.Sample{Node: "node1", Instance: "00112233445566778899aabbccddeeff", Seq: 1, At: now, Host: "synthetic-arm-01", Arch: "aarch64", Kernel: "6.1.137-ophub", Cores: 4, RAMTotal: 805306368, RAMUsed: 402653184, CPU: &cpu, Temp: &temp, RX: &rx, TX: &tx, Uptime: &up, Load: &load, Load5: &load5, Load15: &load15, ProcessesRunning: &processesRunning, ProcessesTotal: &processesTotal, CPUFreqHz: &cpuFreq, CPUMaxFreqHz: &cpuMaxFreq, CPUGovernor: "performance", DiskReadBps: &diskRead, DiskWriteBps: &diskWrite, Cooling: []protocol.CoolingDevice{{Name: "cooling_device0", Type: "cpufreq-cpu0", Current: 0, Max: 6}, {Name: "cooling_device1", Type: "devfreq-d00c0000.gpu", Current: 0, Max: 6}}, DiskTotal: 7000000000, DiskUsed: 6790000000, EMMC: "synthetic-emmc", Lifetime: "0x0b 0x0b", PreEOL: "0x01", Services: map[string]string{"ssh.service": "active", "chrony.service": "active", "NetworkManager.service": "active"}, ServicesAt: now}
	for i := 0; i < 180; i++ {
		if i >= 65 && i < 85 {
			continue
		}
		v := 8.0 + float64((i*7)%24)
		p := s
		p.Seq = uint64(i + 1)
		p.At = now - int64(180-i)*5000
		p.CPU = &v
		p.RAMUsed = uint64(340000000 + (i*130000)%50000000)
		p.ServicesAt = p.At
		insertHistorical(t, h, p)
	}
	s.Seq = 181
	if w := request(h, "POST", "/api/v1/telemetry", s, "synthetic-agent", nil, ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	p := s
	p.Node, p.Host, p.Seq = "node2", "synthetic-arm-02", 1
	p.Lifetime, p.DiskUsed = "0x01 0x01", 2800000000
	for i := 0; i < 180; i++ {
		if i >= 65 && i < 85 {
			continue
		}
		q := p
		q.Seq = uint64(i + 1)
		q.At = now - int64(180-i)*5000 + 1200
		q.ServicesAt = q.At
		insertHistorical(t, h, q)
	}
	p.Seq = 181
	if w := request(h, "POST", "/api/v1/telemetry", p, "synthetic-agent2", nil, ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	p.Node, p.Host, p.At = "node3", "synthetic-arm-03", now-120000
	p.ServicesAt = p.At
	insertHistorical(t, h, p)
	if e = h.refreshAlerts(time.Now()); e != nil {
		t.Fatal(e)
	}
	script, e := filepath.Abs("../../web/qa/browser.cjs")
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", script, server.URL)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "NODE_PATH=" + os.Getenv("NODE_PATH"), "ARM_CHROMIUM=" + os.Getenv("ARM_CHROMIUM"), "ARM_UI_EVIDENCE_DIR=" + os.Getenv("ARM_UI_EVIDENCE_DIR"), "TMPDIR=" + os.TempDir()}
	out, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("browser QA: %v\n%s", e, out)
	}
	select {
	case <-resize:
	default:
		t.Fatal("browser PTY resize did not reach mock SSH server")
	}
	t.Log(string(out))
}
