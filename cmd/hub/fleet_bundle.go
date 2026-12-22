package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"path/filepath"
)

func (h *Hub) fleetBundle(w http.ResponseWriter, r *http.Request) {
	_, s, _ := h.session(r)
	if s.Role != "admin" {
		fail(w, 403, "admin required")
		return
	}
	if !h.cfg.FleetEnabled {
		fail(w, 409, "fleet management disabled")
		return
	}
	rel, artifact, sig, err := h.releaseArtifact()
	if err != nil {
		fail(w, 409, "signed release unavailable")
		return
	}
	files := map[string][]byte{"agent": artifact, "signature": sig, "sha256": []byte(rel.Hash + "\n")}
	names := []string{"release.pub", "ca.crt", "madn-arm-agent.service", "madn-arm-rootctl", "provision-arm-node.py"}
	if rel.Version != "" {
		names = append(names, "release.json", "release.json.sig")
	}
	for _, name := range names {
		data, e := readBounded(filepath.Join(h.cfg.FleetReleaseDir, name), 131072)
		if e != nil {
			fail(w, 409, "incomplete provisioning bundle")
			return
		}
		files[name] = data
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range append([]string{"agent", "sha256", "signature"}, names...) {
		f, e := zw.Create(name)
		if e != nil {
			fail(w, 503, "bundle unavailable")
			return
		}
		if _, e = f.Write(files[name]); e != nil {
			fail(w, 503, "bundle unavailable")
			return
		}
	}
	if zw.Close() != nil {
		fail(w, 503, "bundle unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment; filename=madn-arm-provision.zip")
	w.WriteHeader(200)
	_, _ = w.Write(buf.Bytes())
}
func (h *Hub) bundleFingerprints() map[string]string {
	out := map[string]string{}
	if h.cfg.FleetReleaseDir == "" {
		return out
	}
	for _, name := range []string{"release.pub", "ca.crt"} {
		b, e := readBounded(filepath.Join(h.cfg.FleetReleaseDir, name), 131072)
		if e != nil {
			continue
		}
		sum := sha256.Sum256(b)
		out[name] = hex.EncodeToString(sum[:])
	}
	return out
}
