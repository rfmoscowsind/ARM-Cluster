package protocol

import (
	"testing"
	"time"
)

func TestValidate(t *testing.T) {
	now := time.Now()
	s := Sample{Node: "node-a", Instance: "0123456789abcdef0123456789abcdef", Seq: 1, At: now.UnixMilli(), Cores: 4, RAMTotal: 1024, RAMUsed: 512}
	if err := s.Validate(now); err != nil {
		t.Fatal(err)
	}
	s.At = now.Add(-31 * time.Second).UnixMilli()
	if s.Validate(now) == nil {
		t.Fatal("accepted stale sample")
	}
	s.At = now.UnixMilli()
	s.RAMUsed = 2048
	if s.Validate(now) == nil {
		t.Fatal("accepted impossible RAM")
	}
	s.RAMUsed = 512
	load5 := -1.0
	s.Load5 = &load5
	if s.Validate(now) == nil {
		t.Fatal("accepted negative load average")
	}
	s.Load5 = nil
	running, total := uint64(5), uint64(4)
	s.ProcessesRunning, s.ProcessesTotal = &running, &total
	if s.Validate(now) == nil {
		t.Fatal("accepted impossible process counts")
	}
	s.ProcessesRunning, s.ProcessesTotal = nil, nil
	s.Cooling = []CoolingDevice{{Name: "cooling_device0", Type: "cpu", Current: 7, Max: 6}}
	if s.Validate(now) == nil {
		t.Fatal("accepted cooling state above max")
	}
}

func TestOptionalVersionAndCapacity(t *testing.T) {
	now := time.Now()
	avail, physical := uint64(300), uint64(2048)
	s := Sample{Node: "node-a", Instance: "0123456789abcdef0123456789abcdef", Seq: 1, At: now.UnixMilli(), Cores: 4, RAMTotal: 1024, DiskTotal: 1000, DiskUsed: 600, DiskAvailable: &avail, EMMCBytes: &physical, AgentVersion: "0.2.1", AgentCommit: "0123456789abcdef0123456789abcdef01234567"}
	if err := s.Validate(now); err != nil {
		t.Fatal(err)
	}
	avail = 401
	if s.Validate(now) == nil {
		t.Fatal("accepted free space beyond unallocated blocks")
	}
	avail = 0
	if err := s.Validate(now); err != nil {
		t.Fatal("zero available is valid", err)
	}
	s.AgentCommit = "not-a-commit"
	if s.Validate(now) == nil {
		t.Fatal("invalid commit")
	}
}
