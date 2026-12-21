package main

import (
	"fmt"
	"github.com/rfmoscowsind/ARM-Cluster/internal/protocol"
	"sort"
	"strconv"
	"strings"
)

type Condition struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

// known identifies only observations that can close a previously opened alert.
// Missing data must never be interpreted as recovery.
func evaluate(state string, s *protocol.Sample) ([]Condition, map[string]bool) {
	out := []Condition{}
	known := map[string]bool{}
	add := func(code, level, msg string) { out = append(out, Condition{code, level, msg}) }
	known["telemetry"] = true
	switch state {
	case "never seen":
		add("telemetry", "info", "Awaiting first telemetry sample")
	case "stale":
		add("telemetry", "warning", "Telemetry delayed")
	case "offline telemetry":
		add("telemetry", "critical", "Telemetry unavailable; device reachability is not established")
	}
	if s == nil {
		return out, known
	}
	maxWear := uint64(0)
	validWear := true
	parts := strings.Fields(s.Lifetime)
	if len(parts) != 2 {
		validWear = false
	}
	for _, part := range parts {
		n, e := strconv.ParseUint(part, 0, 8)
		if e != nil || n < 1 || n > 11 {
			validWear = false
		} else if n > maxWear {
			maxWear = n
		}
	}
	if validWear {
		known["emmc_lifetime"] = true
	}
	switch maxWear {
	case 11:
		add("emmc_lifetime", "critical", "Last reported eMMC endurance exceeds estimated lifetime")
	case 10:
		add("emmc_lifetime", "warning", "Last reported eMMC endurance estimate: 90-100% used")
	}
	pre, e := strconv.ParseUint(strings.TrimSpace(s.PreEOL), 0, 8)
	if e == nil && pre >= 1 && pre <= 3 {
		known["emmc_pre_eol"] = true
		if pre >= 2 {
			add("emmc_pre_eol", "warning", fmt.Sprintf("Last reported eMMC pre-EOL code: 0x%02x", pre))
		}
	}
	if state != "fresh" {
		return out, known
	}
	if s.DiskTotal > 0 {
		known["disk"] = true
		usage := float64(s.DiskUsed) / float64(s.DiskTotal)
		if usage >= .95 {
			add("disk", "critical", "Root filesystem usage >=95%")
		} else if usage >= .85 {
			add("disk", "warning", "Root filesystem usage >=85%")
		}
	}
	if s.RAMTotal > 0 {
		known["memory"] = true
		if float64(s.RAMUsed)/float64(s.RAMTotal) >= .95 {
			add("memory", "warning", "Memory usage >=95%")
		}
	}
	names := []string{}
	for name := range s.Services {
		names = append(names, name)
	}
	sort.Strings(names)
	if s.ServicesAt > 0 && s.At-s.ServicesAt <= 60000 {
		for _, name := range names {
			code := "service:" + name
			status := s.Services[name]
			if status == "failed" {
				add(code, "warning", "Reported failed service: "+name)
				known[code] = true
			} else if status == "active" || status == "inactive" {
				known[code] = true
			}
		}
	}
	return out, known
}
func conditions(state string, s *protocol.Sample) []Condition {
	out, _ := evaluate(state, s)
	return out
}
