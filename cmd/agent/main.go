package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/rfmoscowsind/ARM-Cluster/internal/protocol"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type config struct {
	Node      string `json:"node"`
	URL       string `json:"url"`
	TokenFile string `json:"token_file"`
	CAFile    string `json:"ca_file"`
}
type counters struct {
	total, idle, rx, tx  uint64
	diskRead, diskWrite  uint64
	cpuOK, netOK, diskOK bool
	at                   time.Time
	services             map[string]string
	servicesAt           int64
}

func read(p string) string {
	b, e := os.ReadFile(p)
	if e != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
func uintv(s string) uint64 { n, _ := strconv.ParseUint(s, 10, 64); return n }
func fval(s string) *float64 {
	v, e := strconv.ParseFloat(s, 64)
	if e != nil {
		return nil
	}
	return &v
}
func sampleCPU(s string) (uint64, uint64, bool) {
	line := strings.SplitN(s, "\n", 2)[0]
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "cpu" {
		return 0, 0, false
	}
	var total, idle uint64
	// guest and guest_nice are already included in user and nice.
	for i := 1; i < len(f) && i <= 8; i++ {
		v, e := strconv.ParseUint(f[i], 10, 64)
		if e != nil {
			return 0, 0, false
		}
		total += v
		if i == 4 || i == 5 {
			idle += v
		}
	}
	return total, idle, total > 0
}
func sampleNet(s string) (uint64, uint64, bool) {
	var rx, tx uint64
	ok := false
	for _, line := range strings.Split(s, "\n") {
		p := strings.SplitN(line, ":", 2)
		if len(p) != 2 || strings.TrimSpace(p[0]) == "lo" {
			continue
		}
		f := strings.Fields(p[1])
		if len(f) < 16 {
			continue
		}
		a, e := strconv.ParseUint(f[0], 10, 64)
		b, e2 := strconv.ParseUint(f[8], 10, 64)
		if e == nil && e2 == nil {
			rx += a
			tx += b
			ok = true
		}
	}
	return rx, tx, ok
}

func parseLoadAvg(raw string) (load1, load5, load15 *float64, running, total *uint64) {
	f := strings.Fields(raw)
	if len(f) < 4 {
		return nil, nil, nil, nil, nil
	}
	load1, load5, load15 = fval(f[0]), fval(f[1]), fval(f[2])
	p := strings.SplitN(f[3], "/", 2)
	if len(p) == 2 {
		r, e1 := strconv.ParseUint(p[0], 10, 64)
		t, e2 := strconv.ParseUint(p[1], 10, 64)
		if e1 == nil && e2 == nil && r <= t {
			running, total = &r, &t
		}
	}
	return
}
func sampleDiskIO(raw, sysBlock string) (readSectors, writeSectors uint64, ok bool) {
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) < 10 {
			continue
		}
		name := f[2]
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") || strings.HasPrefix(name, "zram") || strings.HasPrefix(name, "dm-") || strings.HasPrefix(name, "md") {
			continue
		}
		if _, err := os.Stat(filepath.Join(sysBlock, name, "partition")); err == nil {
			continue
		}
		r, e1 := strconv.ParseUint(f[5], 10, 64)
		w, e2 := strconv.ParseUint(f[9], 10, 64)
		if e1 != nil || e2 != nil {
			continue
		}
		readSectors += r
		writeSectors += w
		ok = true
	}
	return
}
func readCPUFrequency(root string) (currentHz, maxHz *uint64, governor string) {
	policies, _ := filepath.Glob(filepath.Join(root, "policy*"))
	var currentSum, maxSum, count uint64
	governors := map[string]bool{}
	for _, p := range policies {
		current := read(filepath.Join(p, "scaling_cur_freq"))
		if current == "" {
			current = read(filepath.Join(p, "cpuinfo_cur_freq"))
		}
		maximum := read(filepath.Join(p, "scaling_max_freq"))
		curKHz, e1 := strconv.ParseUint(current, 10, 64)
		maxKHz, e2 := strconv.ParseUint(maximum, 10, 64)
		if e1 != nil || e2 != nil || curKHz == 0 || maxKHz == 0 {
			continue
		}
		currentSum += curKHz * 1000
		maxSum += maxKHz * 1000
		count++
		if g := read(filepath.Join(p, "scaling_governor")); g != "" {
			governors[g] = true
		}
	}
	if count == 0 {
		return nil, nil, ""
	}
	cur, mx := currentSum/count, maxSum/count
	currentHz, maxHz = &cur, &mx
	for g := range governors {
		if governor == "" {
			governor = g
		} else if governor != g {
			governor = "mixed"
			break
		}
	}
	return
}
func readCoolingDevices(root string) []protocol.CoolingDevice {
	paths, _ := filepath.Glob(filepath.Join(root, "cooling_device*"))
	out := make([]protocol.CoolingDevice, 0, len(paths))
	for _, p := range paths {
		typ := read(filepath.Join(p, "type"))
		cur, e1 := strconv.Atoi(read(filepath.Join(p, "cur_state")))
		mx, e2 := strconv.Atoi(read(filepath.Join(p, "max_state")))
		if typ == "" || e1 != nil || e2 != nil || cur < 0 || mx < 0 || cur > mx {
			continue
		}
		out = append(out, protocol.CoolingDevice{Name: filepath.Base(p), Type: typ, Current: cur, Max: mx})
	}
	return out
}

var mmcName = regexp.MustCompile("^mmcblk[0-9]+$")

func serviceStates() map[string]string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	names := []string{"ssh.service", "NetworkManager.service", "chrony.service", "dns-server.service", "madn-arm-agent.service"}
	args := append([]string{"show", "--no-pager", "--property=Id,LoadState,ActiveState"}, names...)
	out, err := exec.CommandContext(ctx, "systemctl", args...).Output()
	if ctx.Err() != nil || len(out) == 0 || len(out) > 65536 {
		return nil
	}
	_ = err
	return parseServices(string(out))
}
func parseServices(raw string) map[string]string {
	out := map[string]string{}
	for _, block := range strings.Split(strings.TrimSpace(raw), "\n\n") {
		v := map[string]string{}
		for _, line := range strings.Split(block, "\n") {
			k, x, ok := strings.Cut(line, "=")
			if ok {
				v[k] = x
			}
		}
		if !protocol.ServiceName.MatchString(v["Id"]) {
			continue
		}
		state := v["ActiveState"]
		if v["LoadState"] == "not-found" {
			state = "not-found"
		}
		switch state {
		case "active", "inactive", "failed", "activating", "deactivating", "reloading", "maintenance", "not-found":
		default:
			state = "unknown"
		}
		out[v["Id"]] = state
	}
	return out
}
func collect(node, instance string, seq uint64, prev counters) (protocol.Sample, counters) {
	now := time.Now()
	s := protocol.Sample{Node: node, Instance: instance, Seq: seq, At: now.UnixMilli(), Arch: runtime.GOARCH, Cores: runtime.NumCPU(), Kernel: read("/proc/sys/kernel/osrelease")}
	s.Host, _ = os.Hostname()
	cur := counters{at: now}
	cur.total, cur.idle, cur.cpuOK = sampleCPU(read("/proc/stat"))
	cur.rx, cur.tx, cur.netOK = sampleNet(read("/proc/net/dev"))
	cur.diskRead, cur.diskWrite, cur.diskOK = sampleDiskIO(read("/proc/diskstats"), "/sys/class/block")
	if cur.cpuOK && prev.cpuOK && cur.total > prev.total && cur.idle >= prev.idle {
		d := cur.total - prev.total
		idle := cur.idle - prev.idle
		if idle <= d {
			v := 100 * float64(d-idle) / float64(d)
			s.CPU = &v
		}
	}
	if dt := now.Sub(prev.at).Seconds(); dt > 0 {
		if cur.netOK && prev.netOK && cur.rx >= prev.rx && cur.tx >= prev.tx {
			rx := float64(cur.rx-prev.rx) * 8 / dt
			tx := float64(cur.tx-prev.tx) * 8 / dt
			s.RX, s.TX = &rx, &tx
		}
		if cur.diskOK && prev.diskOK && cur.diskRead >= prev.diskRead && cur.diskWrite >= prev.diskWrite {
			r := float64(cur.diskRead-prev.diskRead) * 512 / dt
			w := float64(cur.diskWrite-prev.diskWrite) * 512 / dt
			s.DiskReadBps, s.DiskWriteBps = &r, &w
		}
	}
	m := map[string]uint64{}
	for _, l := range strings.Split(read("/proc/meminfo"), "\n") {
		f := strings.Fields(l)
		if len(f) >= 2 {
			m[strings.TrimSuffix(f[0], ":")] = uintv(f[1]) * 1024
		}
	}
	s.RAMTotal = m["MemTotal"]
	if a, ok := m["MemAvailable"]; ok && a <= s.RAMTotal {
		s.RAMUsed = s.RAMTotal - a
	} else {
		s.RAMTotal = 0
	}
	s.SwapTotal = m["SwapTotal"]
	if m["SwapFree"] <= s.SwapTotal {
		s.SwapUsed = s.SwapTotal - m["SwapFree"]
	}
	if l1, l5, l15, running, total := parseLoadAvg(read("/proc/loadavg")); l1 != nil {
		s.Load, s.Load5, s.Load15 = l1, l5, l15
		s.ProcessesRunning, s.ProcessesTotal = running, total
	}
	s.CPUFreqHz, s.CPUMaxFreqHz, s.CPUGovernor = readCPUFrequency("/sys/devices/system/cpu/cpufreq")
	s.Cooling = readCoolingDevices("/sys/class/thermal")
	if f := strings.Fields(read("/proc/uptime")); len(f) > 0 {
		s.Uptime = fval(f[0])
	}
	if v := fval(read("/sys/class/thermal/thermal_zone0/temp")); v != nil {
		t := *v / 1000
		s.Temp = &t
	}
	var fs syscall.Statfs_t
	if syscall.Statfs("/", &fs) == nil {
		s.DiskTotal = fs.Blocks * uint64(fs.Bsize)
		s.DiskUsed = (fs.Blocks - fs.Bfree) * uint64(fs.Bsize)
		available := fs.Bavail * uint64(fs.Bsize)
		s.DiskAvailable = &available
	}
	paths, _ := filepath.Glob("/sys/block/mmcblk*/device")
	for _, p := range paths {
		if mmcName.MatchString(filepath.Base(filepath.Dir(p))) && read(filepath.Join(p, "type")) == "MMC" {
			s.EMMC = read(filepath.Join(p, "name"))
			if sectors, err := strconv.ParseUint(read(filepath.Join(filepath.Dir(p), "size")), 10, 64); err == nil && sectors > 0 && sectors <= 1<<43 {
				capacity := sectors * 512
				s.EMMCBytes = &capacity
			}
			s.Lifetime = read(filepath.Join(p, "life_time"))
			s.PreEOL = read(filepath.Join(p, "pre_eol_info"))
			break
		}
	}
	cur.services, cur.servicesAt = prev.services, prev.servicesAt
	if cur.servicesAt == 0 || s.At-cur.servicesAt >= 30000 || s.At < cur.servicesAt {
		cur.services = serviceStates()
		cur.servicesAt = s.At
	}
	s.Services, s.ServicesAt = cur.services, cur.servicesAt
	return s, cur
}

var agentVersion = "development"
var agentCommit = ""

func ownBuild() string {
	f, err := os.Open("/proc/self/exe")
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}
func main() {
	path := flag.String("config", "/etc/madn-arm-agent/config.json", "config file")
	version := flag.Bool("version", false, "print agent version and build identity")
	flag.Parse()
	if *version {
		fmt.Printf("madn-arm-agent %s commit=%s sha256=%s\n", agentVersion, agentCommit, ownBuild())
		return
	}
	var cfg config
	if err := json.Unmarshal([]byte(read(*path)), &cfg); err != nil {
		log.Fatal("invalid config")
	}
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || !protocol.ID.MatchString(cfg.Node) {
		log.Fatal("invalid URL or node")
	}
	token := read(cfg.TokenFile)
	if len(token) < 32 {
		log.Fatal("invalid token")
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if cfg.CAFile != "" {
		pool = x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(read(cfg.CAFile))) {
			log.Fatal("invalid CA")
		}
	}
	client := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}, MaxIdleConns: 2, IdleConnTimeout: 30 * time.Second}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var rnd [16]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		log.Fatal(err)
	}
	instance := hex.EncodeToString(rnd[:])
	var prev counters
	var seq uint64
	var fails int
	build, bootID := ownBuild(), read("/proc/sys/kernel/random/boot_id")
	if !protocol.BootIdentity.MatchString(bootID) {
		bootID = ""
	}
	log.Print("telemetry agent started")
	for {
		seq++
		s, c := collect(cfg.Node, instance, seq, prev)
		s.AgentVersion, s.AgentBuild, s.BootID = agentVersion, build, bootID
		s.AgentCommit = agentCommit
		prev = c
		data, _ := json.Marshal(s)
		req, err := http.NewRequest("POST", cfg.URL+"/api/v1/telemetry", bytes.NewReader(data))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+token)
			res, e := client.Do(req)
			if e == nil {
				io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
				res.Body.Close()
				if res.StatusCode != http.StatusOK {
					e = fmt.Errorf("status %d", res.StatusCode)
				}
			}
			err = e
		}
		if err != nil {
			fails++
			if fails == 1 || fails%12 == 0 {
				log.Printf("telemetry delivery failed (%d)", fails)
			}
		} else {
			if fails > 0 {
				log.Print("telemetry delivery recovered")
			}
			fails = 0
		}
		delay := 5 * time.Second
		if fails > 0 {
			delay *= time.Duration(1 << min(fails, 4))
			if delay > 60*time.Second {
				delay = 60 * time.Second
			}
		}
		time.Sleep(delay)
	}
}
