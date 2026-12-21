package protocol

import (
	"errors"
	"math"
	"regexp"
	"time"
)

var ID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
var Instance = regexp.MustCompile("^[a-f0-9]{32}$")
var ServiceName = regexp.MustCompile("^[A-Za-z0-9_.@-]{1,96}[.]service$")

type Sample struct {
	Node       string            `json:"node"`
	Instance   string            `json:"instance"`
	Seq        uint64            `json:"seq"`
	At         int64             `json:"at"`
	Host       string            `json:"host"`
	Kernel     string            `json:"kernel"`
	Arch       string            `json:"arch"`
	Cores      int               `json:"cores"`
	CPU        *float64          `json:"cpu"`
	RAMTotal   uint64            `json:"ram_total"`
	RAMUsed    uint64            `json:"ram_used"`
	SwapTotal  uint64            `json:"swap_total"`
	SwapUsed   uint64            `json:"swap_used"`
	Load       *float64          `json:"load"`
	Uptime     *float64          `json:"uptime"`
	Temp       *float64          `json:"temp"`
	DiskTotal  uint64            `json:"disk_total"`
	DiskUsed   uint64            `json:"disk_used"`
	RX         *float64          `json:"rx"`
	TX         *float64          `json:"tx"`
	EMMC       string            `json:"emmc"`
	Lifetime   string            `json:"lifetime"`
	PreEOL     string            `json:"pre_eol"`
	Services   map[string]string `json:"services,omitempty"`
	ServicesAt int64             `json:"services_at,omitempty"`
}

func (s Sample) Validate(now time.Time) error {
	if !ID.MatchString(s.Node) || !Instance.MatchString(s.Instance) || s.Seq == 0 || s.Seq > 1<<53 {
		return errors.New("invalid identity")
	}
	if s.At < now.Add(-30*time.Second).UnixMilli() || s.At > now.Add(30*time.Second).UnixMilli() {
		return errors.New("sample outside clock window")
	}
	if s.Cores < 1 || s.Cores > 4096 || s.RAMTotal == 0 || s.RAMUsed > s.RAMTotal || s.SwapUsed > s.SwapTotal || s.DiskUsed > s.DiskTotal || len(s.Host) > 255 || len(s.Kernel) > 255 || len(s.Arch) > 32 || len(s.EMMC) > 64 || len(s.Lifetime) > 32 || len(s.PreEOL) > 16 {
		return errors.New("invalid measurements")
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
	}{{s.CPU, 0, 100}, {s.Load, 0, 100000}, {s.Uptime, 0, 1e10}, {s.Temp, -40, 150}, {s.RX, 0, 1e12}, {s.TX, 0, 1e12}} {
		if r.p != nil && (math.IsNaN(*r.p) || math.IsInf(*r.p, 0) || *r.p < r.min || *r.p > r.max) {
			return errors.New("invalid metric")
		}
	}
	return nil
}
