package main

import "testing"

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
