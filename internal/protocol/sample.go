package protocol

import (
	"errors"
	"math"
	"regexp"
	"time"
)

var ID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
var Instance = regexp.MustCompile("^[a-f0-9]{32}$")
var SourceCommit = regexp.MustCompile("^[a-f0-9]{40}$")
var ReleaseVersion = regexp.MustCompile("^(0|[1-9][0-9]*)[.](0|[1-9][0-9]*)[.](0|[1-9][0-9]*)$")
var BuildHash = regexp.MustCompile("^[a-f0-9]{64}$")
var BootIdentity = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")
var ServiceName = regexp.MustCompile("^[A-Za-z0-9_.@-]{1,96}[.]service$")

type CoolingDevice struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Current int    `json:"current"`
	Max     int    `json:"max"`
}
type Sample struct {
	Node             string            `json:"node"`
	AgentCommit      string            `json:"agent_commit,omitempty"`
	AgentVersion     string            `json:"agent_version,omitempty"`
	AgentBuild       string            `json:"agent_build,omitempty"`
	BootID           string            `json:"boot_id,omitempty"`
	Instance         string            `json:"instance"`
	Seq              uint64            `json:"seq"`
	At               int64             `json:"at"`
	Host             string            `json:"host"`
	Kernel           string            `json:"kernel"`
	Arch             string            `json:"arch"`
	Cores            int               `json:"cores"`
	CPU              *float64          `json:"cpu"`
	RAMTotal         uint64            `json:"ram_total"`
	RAMUsed          uint64            `json:"ram_used"`
	SwapTotal        uint64            `json:"swap_total"`
	SwapUsed         uint64            `json:"swap_used"`
	Load             *float64          `json:"load"`
	Load5            *float64          `json:"load5,omitempty"`
	Load15           *float64          `json:"load15,omitempty"`
	ProcessesRunning *uint64           `json:"processes_running,omitempty"`
	ProcessesTotal   *uint64           `json:"processes_total,omitempty"`
	CPUFreqHz        *uint64           `json:"cpu_freq_hz,omitempty"`
	CPUMaxFreqHz     *uint64           `json:"cpu_max_freq_hz,omitempty"`
	CPUGovernor      string            `json:"cpu_governor,omitempty"`
	DiskReadBps      *float64          `json:"disk_read_bps,omitempty"`
	DiskWriteBps     *float64          `json:"disk_write_bps,omitempty"`
	Cooling          []CoolingDevice   `json:"cooling,omitempty"`
	Uptime           *float64          `json:"uptime"`
	Temp             *float64          `json:"temp"`
	DiskTotal        uint64            `json:"disk_total"`
	DiskAvailable    *uint64           `json:"disk_available,omitempty"`
	EMMCBytes        *uint64           `json:"emmc_bytes,omitempty"`
	DiskUsed         uint64            `json:"disk_used"`
	RX               *float64          `json:"rx"`
	TX               *float64          `json:"tx"`
	EMMC             string            `json:"emmc"`
	Lifetime         string            `json:"lifetime"`
	PreEOL           string            `json:"pre_eol"`
	Services         map[string]string `json:"services,omitempty"`
	ServicesAt       int64             `json:"services_at,omitempty"`
}

func (s Sample) Validate(now time.Time) error {
	if !ID.MatchString(s.Node) || !Instance.MatchString(s.Instance) || s.Seq == 0 || s.Seq > 1<<53 {
		return errors.New("invalid identity")
	}
	if len(s.AgentVersion) > 64 || (s.AgentCommit != "" && !SourceCommit.MatchString(s.AgentCommit)) || (s.AgentBuild != "" && !BuildHash.MatchString(s.AgentBuild)) || (s.BootID != "" && !BootIdentity.MatchString(s.BootID)) {
		return errors.New("invalid build identity")
	}
	if s.At < now.Add(-30*time.Second).UnixMilli() || s.At > now.Add(30*time.Second).UnixMilli() {
		return errors.New("sample outside clock window")
	}
	if s.Cores < 1 || s.Cores > 4096 || s.RAMTotal == 0 || s.RAMUsed > s.RAMTotal || s.SwapUsed > s.SwapTotal || s.DiskUsed > s.DiskTotal || len(s.Host) > 255 || len(s.Kernel) > 255 || len(s.Arch) > 32 || len(s.EMMC) > 64 || len(s.Lifetime) > 32 || len(s.PreEOL) > 16 {
		return errors.New("invalid measurements")
	}
	if s.DiskAvailable != nil && *s.DiskAvailable > s.DiskTotal-s.DiskUsed {
		return errors.New("invalid filesystem available bytes")
	}
	if s.EMMCBytes != nil && (*s.EMMCBytes == 0 || *s.EMMCBytes > 1<<52) {
		return errors.New("invalid eMMC capacity")
	}
	if len(s.Services) > 32 || (len(s.Services) > 0 && (s.ServicesAt <= 0 || s.ServicesAt > s.At || s.At-s.ServicesAt > 120000)) {
		return errors.New("invalid service snapshot")
	}
	for name, status := range s.Services {
		if !ServiceName.MatchString(name) {
			return errors.New("invalid service name")
		}
		switch status {
		case "active", "inactive", "failed", "activating", "deactivating", "reloading", "unknown", "not-found", "maintenance":
		default:
			return errors.New("invalid service state")
		}
	}
	for _, r := range []struct {
		p        *float64
		min, max float64
	}{{s.CPU, 0, 100}, {s.Load, 0, 100000}, {s.Load5, 0, 100000}, {s.Load15, 0, 100000}, {s.Uptime, 0, 1e10}, {s.Temp, -40, 150}, {s.RX, 0, 1e12}, {s.TX, 0, 1e12}, {s.DiskReadBps, 0, 1e15}, {s.DiskWriteBps, 0, 1e15}} {
		if r.p != nil && (math.IsNaN(*r.p) || math.IsInf(*r.p, 0) || *r.p < r.min || *r.p > r.max) {
			return errors.New("invalid metric")
		}
	}
	if s.CPUFreqHz != nil && (*s.CPUFreqHz == 0 || *s.CPUFreqHz > 1e12) {
		return errors.New("invalid CPU frequency")
	}
	if s.CPUMaxFreqHz != nil && (*s.CPUMaxFreqHz == 0 || *s.CPUMaxFreqHz > 1e12) {
		return errors.New("invalid maximum CPU frequency")
	}
	if s.CPUFreqHz != nil && s.CPUMaxFreqHz != nil && *s.CPUFreqHz > *s.CPUMaxFreqHz {
		return errors.New("CPU frequency exceeds reported maximum")
	}
	if len(s.CPUGovernor) > 64 || (s.ProcessesRunning != nil && s.ProcessesTotal != nil && *s.ProcessesRunning > *s.ProcessesTotal) {
		return errors.New("invalid process or governor data")
	}
	if len(s.Cooling) > 32 {
		return errors.New("too many cooling devices")
	}
	for _, c := range s.Cooling {
		if len(c.Name) > 64 || len(c.Type) > 96 || c.Name == "" || c.Type == "" || c.Current < 0 || c.Max < 0 || c.Current > c.Max || c.Max > 10000 {
			return errors.New("invalid cooling device")
		}
	}
	return nil
}
