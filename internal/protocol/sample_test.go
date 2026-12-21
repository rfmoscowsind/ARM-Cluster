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
}
