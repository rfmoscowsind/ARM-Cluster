package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCPU(t *testing.T) {
	total, idle, ok := sampleCPU("cpu 100 10 20 300 5 2 3 1 99 88\ncpu0 1")
	if !ok || total != 441 || idle != 305 {
		t.Fatalf("%d %d %v", total, idle, ok)
	}
	_, _, ok = sampleCPU("bad")
	if ok {
		t.Fatal("bad accepted")
	}
}
func TestNet(t *testing.T) {
	r, x, ok := sampleNet("lo: 100 0 0 0 0 0 0 0 100 0 0 0 0 0 0 0\neth0: 42 0 0 0 0 0 0 0 17 0 0 0 0 0 0 0")
	if !ok || r != 42 || x != 17 {
		t.Fatal(r, x, ok)
	}
}
func TestLoadAverageAndProcessCounts(t *testing.T) {
	l1, l5, l15, r, total := parseLoadAvg("1.25 0.75 0.50 3/245 1234")
	if l1 == nil || l5 == nil || l15 == nil || *l1 != 1.25 || *l5 != 0.75 || *l15 != 0.50 || r == nil || total == nil || *r != 3 || *total != 245 {
		t.Fatal("load/process parse failed")
	}
	_, _, _, r, total = parseLoadAvg("bad")
	if r != nil || total != nil {
		t.Fatal("bad process counts accepted")
	}
}
func TestDiskIOIgnoresPartitionsAndVirtualDevices(t *testing.T) {
	root := t.TempDir()
	if e := os.MkdirAll(filepath.Join(root, "mmcblk0p1"), 0755); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(root, "mmcblk0p1", "partition"), []byte("1"), 0644); e != nil {
		t.Fatal(e)
	}
	raw := "179 0 mmcblk0 10 0 100 0 20 0 200 0 0 0 0 0\n179 1 mmcblk0p1 5 0 40 0 8 0 60 0 0 0 0 0\n7 0 loop0 1 0 900 0 1 0 800 0 0 0 0 0\n"
	r, w, ok := sampleDiskIO(raw, root)
	if !ok || r != 100 || w != 200 {
		t.Fatalf("got %d %d %v", r, w, ok)
	}
}
func TestCPUFrequencyAndGovernor(t *testing.T) {
	root := t.TempDir()
	for name, values := range map[string]map[string]string{"policy0": {"scaling_cur_freq": "1512000", "scaling_max_freq": "1512000", "scaling_governor": "performance"}, "policy4": {"scaling_cur_freq": "1200000", "scaling_max_freq": "1512000", "scaling_governor": "performance"}} {
		dir := filepath.Join(root, name)
		if e := os.MkdirAll(dir, 0755); e != nil {
			t.Fatal(e)
		}
		for file, value := range values {
			if e := os.WriteFile(filepath.Join(dir, file), []byte(value), 0644); e != nil {
				t.Fatal(e)
			}
		}
	}
	cur, mx, gov := readCPUFrequency(root)
	if cur == nil || mx == nil || *cur != 1356000000 || *mx != 1512000000 || gov != "performance" {
		t.Fatalf("%v %v %q", cur, mx, gov)
	}
}
func TestCoolingDevices(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "cooling_device0")
	if e := os.MkdirAll(dir, 0755); e != nil {
		t.Fatal(e)
	}
	for file, value := range map[string]string{"type": "cpufreq-cpu0", "cur_state": "2", "max_state": "6"} {
		if e := os.WriteFile(filepath.Join(dir, file), []byte(value), 0644); e != nil {
			t.Fatal(e)
		}
	}
	got := readCoolingDevices(root)
	if len(got) != 1 || got[0].Name != "cooling_device0" || got[0].Type != "cpufreq-cpu0" || got[0].Current != 2 || got[0].Max != 6 {
		t.Fatalf("%+v", got)
	}
}
