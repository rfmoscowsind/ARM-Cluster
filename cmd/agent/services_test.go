package main

import "testing"

func TestParseServicesAndEMMCNames(t *testing.T) {
	m := parseServices("Id=ssh.service\nLoadState=loaded\nActiveState=active\n\nId=dns-server.service\nLoadState=not-found\nActiveState=inactive\n\nId=bad/path.service\nLoadState=loaded\nActiveState=active\n")
	if len(m) != 2 || m["ssh.service"] != "active" || m["dns-server.service"] != "not-found" {
		t.Fatal(m)
	}
	if !mmcName.MatchString("mmcblk2") || mmcName.MatchString("mmcblk2boot0") {
		t.Fatal("boot partition accepted")
	}
}
