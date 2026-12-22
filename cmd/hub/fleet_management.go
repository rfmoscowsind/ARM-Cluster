package main

import (
	"bytes"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rfmoscowsind/ARM-Cluster/internal/protocol"
	"golang.org/x/crypto/ssh"
)

type fleetKeyInfo struct {
	Node               string `json:"node"`
	HostPin            string `json:"host_pin"`
	PublicKey          string `json:"public_key,omitempty"`
	Fingerprint        string `json:"fingerprint"`
	Status             string `json:"status"`
	Checked            int64  `json:"checked"`
	AgentHash          string `json:"agent_hash"`
	BootstrapAvailable bool   `json:"bootstrap_available"`
}

func (h *Hub) keyInfo(id string) (fleetKeyInfo, error) {
	var k fleetKeyInfo
	e := h.db.QueryRow("SELECT node,host_pin,public_key,fingerprint,status,checked,agent_hash FROM fleet_keys WHERE node=?", id).Scan(&k.Node, &k.HostPin, &k.PublicKey, &k.Fingerprint, &k.Status, &k.Checked, &k.AgentHash)
	return k, e
}
func (h *Hub) managementKeyPath(n Node) string {
	if n.RootSSHKey != "" {
		return n.RootSSHKey
	}
	return filepath.Join(filepath.Dir(h.cfg.DB), "fleet-keys", n.ID+".key")
}
func readBounded(path string, max int64) ([]byte, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() > max {
		return nil, errors.New("invalid file")
	}
	b, e := io.ReadAll(io.LimitReader(f, max+1))
	if e != nil || int64(len(b)) > max {
		return nil, errors.New("invalid file")
	}
	return b, nil
}
func readManagementSigner(path string) (ssh.Signer, error) {
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0027 != 0 {
		return nil, errors.New("management key absent or unsafe permissions")
	}
	key, e := readBounded(path, 65536)
	if e != nil {
		return nil, e
	}
	return ssh.ParsePrivateKey(key)
}
func validHostPin(s string) bool {
	if !strings.HasPrefix(s, "SHA256:") {
		return false
	}
	b, e := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(s, "SHA256:"))
	return e == nil && len(b) == 32
}
func (h *Hub) prepareFleetKey(n Node, requestedPin string) (fleetKeyInfo, error) {
	var zero fleetKeyInfo
	pin := n.RootSSHFingerprint
	if pin == "" {
		pin = n.SSHFingerprint
	}
	if pin != "" && requestedPin != "" && pin != requestedPin {
		return zero, errors.New("host pin differs from operator inventory")
	}
	if pin == "" {
		pin = requestedPin
	}
	if k, e := h.keyInfo(n.ID); e == nil {
		if pin != "" && pin != k.HostPin {
			return zero, errors.New("recorded host pin differs; operator review required")
		}
		signer, e := readManagementSigner(h.managementKeyPath(n))
		if e != nil || ssh.FingerprintSHA256(signer.PublicKey()) != k.Fingerprint {
			return zero, errors.New("management identity differs; operator review required")
		}
		return k, nil
	} else if e != sql.ErrNoRows {
		return zero, errors.New("key storage unavailable")
	}
	if !validHostPin(pin) {
		return zero, errors.New("verified SSH host fingerprint required")
	}
	path := h.managementKeyPath(n)
	created := false
	if n.RootSSHKey == "" {
		if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			return zero, errors.New("key directory unavailable")
		}
		_, priv, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			return zero, e
		}
		block, e := ssh.MarshalPrivateKey(priv, "madn-arm-management-"+n.ID)
		if e != nil {
			return zero, e
		}
		file, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return zero, errors.New("key file already exists; operator reconciliation required")
		}
		_, we := file.Write(pem.EncodeToMemory(block))
		se := file.Sync()
		ce := file.Close()
		if we != nil || se != nil || ce != nil {
			_ = os.Remove(path)
			return zero, errors.New("key storage failed")
		}
		created = true
	}
	signer, e := readManagementSigner(path)
	if e != nil {
		if created {
			_ = os.Remove(path)
		}
		return zero, errors.New("management key not readable")
	}
	pub := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	u, _ := url.Parse(h.cfg.Origin)
	line := "restrict,command=\"/usr/local/sbin/madn-arm-rootctl\" " + pub + " madn-arm-" + n.ID
	if u != nil && net.ParseIP(u.Hostname()) != nil {
		line = "from=\"" + u.Hostname() + "\"," + line
	}
	k := fleetKeyInfo{Node: n.ID, HostPin: pin, PublicKey: line, Fingerprint: ssh.FingerprintSHA256(signer.PublicKey()), Status: "pending"}
	if _, e = h.db.Exec("INSERT INTO fleet_keys(node,host_pin,public_key,fingerprint,status) VALUES(?,?,?,?,?)", k.Node, k.HostPin, k.PublicKey, k.Fingerprint, k.Status); e != nil {
		if created {
			_ = os.Remove(path)
		}
		return zero, errors.New("key record failed")
	}
	h.event("operator", "management public key prepared", n.ID)
	return k, nil
}

func (h *Hub) fleetKey(w http.ResponseWriter, r *http.Request) {
	var b struct {
		fleetAuthRequest
		ID      string `json:"id"`
		HostPin string `json:"host_pin,omitempty"`
		Add     bool   `json:"add,omitempty"`
	}
	if decode(w, r, &b) != nil || !protocol.ID.MatchString(b.ID) {
		fail(w, 400, "invalid key request")
		return
	}
	if !h.fleetAuthorize(w, r, b.fleetAuthRequest, b.ID) {
		return
	}
	n, ok := h.registeredNode(b.ID)
	if !ok {
		fail(w, 404, "registered node required")
		return
	}
	h.fleetMu.Lock()
	defer h.fleetMu.Unlock()
	if b.Add {
		var running int
		if e := h.db.QueryRow("SELECT COUNT(*) FROM fleet_tasks WHERE status='running'").Scan(&running); e != nil || running != 0 {
			fail(w, 409, "another fleet task is running")
			return
		}
	}
	k, e := h.prepareFleetKey(n, b.HostPin)
	if e != nil {
		fail(w, 409, e.Error())
		return
	}
	if !b.Add {
		j(w, 200, k)
		return
	}
	t, e := h.startKeyEnrollment(n)
	if e != nil {
		fail(w, 409, "another fleet task is running")
		return
	}
	go h.finishKeyEnrollment(t, n, k, true)
	j(w, 202, map[string]string{"id": t.ID})
}

func (h *Hub) startKeyEnrollment(n Node) (fleetTask, error) {
	t := fleetTask{ID: random(), Node: n.ID, Action: "add-key", Status: "running", Started: time.Now().UnixMilli()}
	_, e := h.db.Exec("INSERT INTO fleet_tasks(id,node,action,status,detail,started) VALUES(?,?,?,'running','Checking dedicated root key',?)", t.ID, t.Node, t.Action, t.Started)
	return t, e
}
func (h *Hub) finishKeyEnrollment(t fleetTask, n Node, k fleetKeyInfo, allowBootstrap bool) {
	status, detail := "failed", "Initial root authorization required; configure an approved bootstrap identity"
	defer func() {
		if _, e := h.db.Exec("UPDATE fleet_tasks SET status=?,detail=?,finished=? WHERE id=?", status, detail, time.Now().UnixMilli(), t.ID); e != nil {
			h.event("operator", "key enrollment audit write failed", n.ID)
		}
		h.event("operator", "fleet add-key "+status, n.ID)
	}()
	p, e := h.probeRoot(n, k)
	if e != nil && allowBootstrap && n.RootBootstrapKey != "" {
		if e = h.installRootEnrollment(n, k); e != nil {
			detail = "Root enrollment refused or incomplete; check pinned identity and helper"
			h.setKeyState(n, "verification failed", "")
			return
		}
		p, e = h.probeRoot(n, k)
	}
	if e != nil {
		h.setKeyState(n, "verification failed", "")
		return
	}
	h.setKeyState(n, "verified", p.AgentHash)
	status, detail = "succeeded", "Restricted root key and helper verified"
}

// Only local operator-configured management identities are reconciled at boot.
// This never installs keys or invokes a privileged action on a device.
func (h *Hub) reconcileConfiguredKeys() {
	for _, n := range h.cfg.Nodes {
		if n.RootSSHKey == "" || n.RootSSHFingerprint == "" {
			continue
		}
		h.fleetMu.Lock()
		k, e := h.prepareFleetKey(n, "")
		if e != nil {
			h.fleetMu.Unlock()
			h.event("operator", "configured management key needs review", n.ID)
			continue
		}
		t, e := h.startKeyEnrollment(n)
		h.fleetMu.Unlock()
		if e == nil {
			h.finishKeyEnrollment(t, n, k, false)
		}
	}
}

type rootProbe struct {
	UID       int    `json:"uid"`
	Helper    string `json:"helper"`
	BootID    string `json:"boot_id"`
	Arch      string `json:"arch"`
	AgentHash string `json:"agent_sha256"`
	Service   string `json:"service"`
}
type cappedOutput struct {
	buf bytes.Buffer
	max int
}

func (b *cappedOutput) Write(p []byte) (int, error) {
	n := len(p)
	if b.buf.Len()+n > b.max {
		return 0, errors.New("remote output limit")
	}
	return b.buf.Write(p)
}

// Only predeclared operation names can reach SSH. No caller-supplied shell.
func (h *Hub) rootRun(n Node, k fleetKeyInfo, command string, payload []byte, timeout time.Duration) ([]byte, error) {
	switch command {
	case "madn-arm-probe", "madn-arm-reboot", "madn-arm-shutdown", "madn-arm-restart-agent", "madn-arm-update", "madn-arm-rollback":
	default:
		return nil, errors.New("operation denied")
	}
	if !validHostPin(k.HostPin) {
		return nil, errors.New("invalid host pin")
	}
	signer, e := readManagementSigner(h.managementKeyPath(n))
	if e != nil || ssh.FingerprintSHA256(signer.PublicKey()) != k.Fingerprint {
		return nil, errors.New("key unavailable or changed")
	}
	addr := net.JoinHostPort(n.Address, "22")
	tcp, e := h.dialSSH("tcp", addr, 5*time.Second)
	if e != nil {
		return nil, e
	}
	defer tcp.Close()
	if e = tcp.SetDeadline(time.Now().Add(timeout)); e != nil {
		return nil, e
	}
	cfg := &ssh.ClientConfig{User: "root", Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyCallback: pinnedHostKey(k.HostPin), Timeout: 5 * time.Second}
	conn, ch, reqs, e := ssh.NewClientConn(tcp, addr, cfg)
	if e != nil {
		return nil, e
	}
	client := ssh.NewClient(conn, ch, reqs)
	defer client.Close()
	session, e := client.NewSession()
	if e != nil {
		return nil, e
	}
	defer session.Close()
	out, stderr := &cappedOutput{max: 8192}, &cappedOutput{max: 4096}
	session.Stdout, session.Stderr = out, stderr
	session.Stdin = bytes.NewReader(payload)
	e = session.Run(command)
	if e != nil {
		return nil, e
	}
	return out.buf.Bytes(), nil
}
func (h *Hub) probeRoot(n Node, k fleetKeyInfo) (rootProbe, error) {
	var p rootProbe
	b, e := h.rootRun(n, k, "madn-arm-probe", nil, 8*time.Second)
	if e != nil || json.Unmarshal(b, &p) != nil || p.UID != 0 || p.Helper != "1" || !protocol.BootIdentity.MatchString(p.BootID) || p.Arch != "aarch64" || !validHash(p.AgentHash) {
		return rootProbe{}, errors.New("root helper or host verification failed")
	}
	return p, nil
}
func (h *Hub) setKeyState(n Node, status, hash string) {
	if _, e := h.db.Exec("UPDATE fleet_keys SET status=?,checked=?,agent_hash=? WHERE node=?", status, time.Now().UnixMilli(), hash, n.ID); e != nil {
		h.event("admin", "management key status write failed", n.ID)
	}
}

type fleetRelease struct {
	Version string `json:"version,omitempty"`
	Commit  string `json:"commit,omitempty"`
	Hash    string `json:"hash"`
	Ready   bool   `json:"ready"`
}

func (h *Hub) releaseArtifact() (fleetRelease, []byte, []byte, error) {
	var rel fleetRelease
	if h.cfg.FleetReleaseDir == "" {
		return rel, nil, nil, errors.New("release not staged")
	}
	dir := h.cfg.FleetReleaseDir
	manifest, e := readBounded(filepath.Join(dir, "sha256"), 128)
	if e != nil {
		return rel, nil, nil, e
	}
	hash := strings.TrimSpace(string(manifest))
	if !validHash(hash) || string(manifest) != hash+"\n" {
		return rel, nil, nil, errors.New("invalid manifest")
	}
	sig, e := readBounded(filepath.Join(dir, "signature"), 4096)
	if e != nil {
		return rel, nil, nil, e
	}
	pub, e := readBounded(filepath.Join(dir, "release.pub"), 16384)
	if e != nil {
		return rel, nil, nil, e
	}
	block, _ := pem.Decode(pub)
	if block == nil {
		return rel, nil, nil, errors.New("invalid release public key")
	}
	key, e := x509.ParsePKIXPublicKey(block.Bytes)
	if e != nil {
		return rel, nil, nil, e
	}
	rsaKey, ok := key.(*rsa.PublicKey)
	if !ok || rsaKey.N.BitLen() < 2048 {
		return rel, nil, nil, errors.New("invalid release signing key")
	}
	msum := sha256.Sum256(manifest)
	if e = rsa.VerifyPKCS1v15(rsaKey, crypto.SHA256, msum[:], sig); e != nil {
		return rel, nil, nil, e
	}
	binary, e := readBounded(filepath.Join(dir, "agent"), 16<<20)
	if e != nil {
		return rel, nil, nil, e
	}
	sum := sha256.Sum256(binary)
	if hex.EncodeToString(sum[:]) != hash || len(binary) < 64 || !bytes.Equal(binary[:6], []byte{0x7f, 'E', 'L', 'F', 2, 1}) || binary[18] != 183 || binary[19] != 0 {
		return rel, nil, nil, errors.New("artifact digest or architecture mismatch")
	}
	rel = fleetRelease{Hash: hash, Ready: true}
	// The existing binary signature remains compatible with installed helpers.
	// Optional signed metadata binds SemVer and source commit to this artifact.
	metaPath := filepath.Join(dir, "release.json")
	metaSigPath := filepath.Join(dir, "release.json.sig")
	_, metaErr := os.Lstat(metaPath)
	_, sigErr := os.Lstat(metaSigPath)
	if !os.IsNotExist(metaErr) || !os.IsNotExist(sigErr) {
		meta, e := readBounded(metaPath, 4096)
		if e != nil {
			return fleetRelease{}, nil, nil, errors.New("release metadata missing")
		}
		metaSig, e := readBounded(metaSigPath, 4096)
		if e != nil {
			return fleetRelease{}, nil, nil, errors.New("release metadata signature missing")
		}
		versionSum := sha256.Sum256(meta)
		if e = rsa.VerifyPKCS1v15(rsaKey, crypto.SHA256, versionSum[:], metaSig); e != nil {
			return fleetRelease{}, nil, nil, errors.New("release metadata signature invalid")
		}
		var info struct {
			Version string `json:"version"`
			Commit  string `json:"commit"`
			SHA256  string `json:"sha256"`
		}
		if json.Unmarshal(meta, &info) != nil || !protocol.ReleaseVersion.MatchString(info.Version) || len(info.Version) > 32 || !protocol.SourceCommit.MatchString(info.Commit) || info.SHA256 != hash {
			return fleetRelease{}, nil, nil, errors.New("release metadata identity mismatch")
		}
		rel.Version, rel.Commit = info.Version, info.Commit
	}
	return rel, binary, sig, nil
}
func (h *Hub) releaseSummary() fleetRelease {
	h.fleetReleaseMu.Lock()
	defer h.fleetReleaseMu.Unlock()
	if time.Since(h.fleetReleaseAt) > 15*time.Second {
		h.fleetRelease, _, _, _ = h.releaseArtifact()
		h.fleetReleaseAt = time.Now()
	}
	return h.fleetRelease
}

type fleetTask struct {
	ID          string `json:"id"`
	Node        string `json:"node"`
	Action      string `json:"action"`
	Status      string `json:"status"`
	Detail      string `json:"detail"`
	Started     int64  `json:"started"`
	Finished    int64  `json:"finished"`
	ReleaseHash string `json:"release_hash"`
	Canary      bool   `json:"canary"`
}

func (h *Hub) fleetTasks() ([]fleetTask, error) {
	out := []fleetTask{}
	rows, e := h.db.Query("SELECT id,node,action,status,detail,started,finished,release_hash,canary FROM fleet_tasks ORDER BY started DESC LIMIT 100")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var t fleetTask
		if e = rows.Scan(&t.ID, &t.Node, &t.Action, &t.Status, &t.Detail, &t.Started, &t.Finished, &t.ReleaseHash, &t.Canary); e != nil {
			return nil, e
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
func (h *Hub) fleetStatus(w http.ResponseWriter, r *http.Request) {
	_, session, _ := h.session(r)
	nodes, e := h.registeredNodes()
	if e != nil {
		fail(w, 503, "fleet unavailable")
		return
	}
	keys := []fleetKeyInfo{}
	for _, n := range nodes {
		k, e := h.keyInfo(n.ID)
		if e != nil {
			k = fleetKeyInfo{Node: n.ID, Status: "not configured", HostPin: n.SSHFingerprint}
			if n.RootSSHKey != "" {
				k.Status = "operator key pending"
			}
		}
		k.BootstrapAvailable = n.RootBootstrapKey != "" || n.RootSSHKey != ""
		if session.Role != "admin" {
			k.PublicKey = ""
		}
		keys = append(keys, k)
	}
	reservations, e := h.fleetReservations()
	if e != nil {
		fail(w, 503, "fleet unavailable")
		return
	}
	tasks, e := h.fleetTasks()
	if e != nil {
		fail(w, 503, "tasks unavailable")
		return
	}
	rel := h.releaseSummary()
	canary := false
	if rel.Ready {
		_ = h.db.QueryRow("SELECT EXISTS(SELECT 1 FROM fleet_tasks WHERE action='agent-update' AND release_hash=? AND canary=1 AND status='succeeded')", rel.Hash).Scan(&canary)
	}
	j(w, 200, map[string]any{"enabled": h.cfg.FleetEnabled, "keys": keys, "reservations": reservations, "tasks": tasks, "release": rel, "canary_passed": canary, "mfa_required": h.cfg.AdminTOTP != "", "subnet": h.cfg.FleetSubnet, "fingerprints": h.bundleFingerprints()})
}
func (h *Hub) currentSample(id string) (protocol.Sample, int64, bool) {
	var s protocol.Sample
	var b []byte
	var received int64
	e := h.db.QueryRow("SELECT body,received FROM node_latest WHERE node=?", id).Scan(&b, &received)
	if e != nil || json.Unmarshal(b, &s) != nil {
		return protocol.Sample{}, 0, false
	}
	return s, received, true
}
func healthyForUpdate(s protocol.Sample) bool {
	f := strings.Fields(s.Lifetime)
	if len(f) != 2 || s.PreEOL != "0x01" {
		return false
	}
	for _, v := range f {
		if !strings.HasPrefix(v, "0x") {
			return false
		}
		i, e := strconv.ParseUint(v[2:], 16, 8)
		if e != nil || i < 1 || i > 9 {
			return false
		}
	}
	return s.Arch == "arm64"
}
func (h *Hub) fleetAction(w http.ResponseWriter, r *http.Request) {
	var b struct {
		fleetAuthRequest
		ID          string `json:"id"`
		Action      string `json:"action"`
		RequestID   string `json:"request_id"`
		ReleaseHash string `json:"release_hash,omitempty"`
		Canary      bool   `json:"canary,omitempty"`
	}
	if decode(w, r, &b) != nil || !protocol.ID.MatchString(b.ID) || !validHash(b.RequestID) {
		fail(w, 400, "invalid action request")
		return
	}
	switch b.Action {
	case "verify-key", "reboot", "shutdown", "restart-agent", "agent-update", "agent-rollback":
	default:
		fail(w, 400, "action not allowed")
		return
	}
	if !h.fleetAuthorize(w, r, b.fleetAuthRequest, b.ID) {
		return
	}
	n, ok := h.registeredNode(b.ID)
	if !ok {
		fail(w, 404, "registered node required")
		return
	}
	h.fleetMu.Lock()
	defer h.fleetMu.Unlock()
	var existingNode, existingAction string
	if h.db.QueryRow("SELECT node,action FROM fleet_tasks WHERE id=?", b.RequestID).Scan(&existingNode, &existingAction) == nil {
		if existingNode != b.ID || existingAction != b.Action {
			fail(w, 409, "request ID conflict")
			return
		}
		j(w, 202, map[string]string{"id": b.RequestID})
		return
	}
	k, e := h.keyInfo(n.ID)
	if e != nil || (b.Action != "verify-key" && k.Status != "verified") {
		fail(w, 409, "verify a dedicated root management key first")
		return
	}
	if b.Action != "verify-key" {
		var lastStatus string
		if h.db.QueryRow("SELECT status FROM fleet_tasks WHERE node=? ORDER BY started DESC LIMIT 1", n.ID).Scan(&lastStatus) == nil && lastStatus == "uncertain" {
			fail(w, 409, "inspect device and verify root key before any retry")
			return
		}
		s, received, ok := h.currentSample(n.ID)
		if !ok || state(min(s.At, received)) != "fresh" {
			fail(w, 409, "fresh telemetry required before operation")
			return
		}
		if b.Action == "agent-update" && !healthyForUpdate(s) {
			fail(w, 409, "agent update blocked: ARM64 and normal reported eMMC health required")
			return
		}
	}
	var rel fleetRelease
	var artifact, sig []byte
	if b.Action == "agent-update" {
		rel, artifact, sig, e = h.releaseArtifact()
		if e != nil || rel.Hash != b.ReleaseHash {
			fail(w, 409, "approved signed release not available or changed")
			return
		}
		if !b.Canary {
			var passed bool
			e = h.db.QueryRow("SELECT EXISTS(SELECT 1 FROM fleet_tasks WHERE action='agent-update' AND release_hash=? AND canary=1 AND status='succeeded')", rel.Hash).Scan(&passed)
			if e != nil || !passed {
				fail(w, 409, "complete a verified canary update first")
				return
			}
		}
	} else if b.Canary || b.ReleaseHash != "" {
		fail(w, 400, "unexpected release parameters")
		return
	}
	task := fleetTask{ID: b.RequestID, Node: n.ID, Action: b.Action, Status: "running", Started: time.Now().UnixMilli(), ReleaseHash: rel.Hash, Canary: b.Canary}
	if _, e = h.db.Exec("INSERT INTO fleet_tasks(id,node,action,status,detail,started,release_hash,canary) VALUES(?,?,?,'running','Accepted; verifying root access',?,?,?)", task.ID, task.Node, task.Action, task.Started, task.ReleaseHash, task.Canary); e != nil {
		fail(w, 409, "another fleet task is running")
		return
	}
	h.event("admin", "fleet "+task.Action+" accepted", n.ID)
	go h.runFleetTask(task, n, k, artifact, sig)
	j(w, 202, map[string]string{"id": task.ID})
}
func (h *Hub) runFleetTask(t fleetTask, n Node, k fleetKeyInfo, artifact, sig []byte) {
	status, detail := "failed", "Root helper authentication or preflight failed"
	defer func() {
		if _, e := h.db.Exec("UPDATE fleet_tasks SET status=?,detail=?,finished=? WHERE id=?", status, detail, time.Now().UnixMilli(), t.ID); e != nil {
			h.event("admin", "fleet task result write failed", n.ID)
		}
		h.event("admin", "fleet "+t.Action+" "+status, n.ID)
	}()
	before, e := h.probeRoot(n, k)
	if e != nil {
		h.setKeyState(n, "verification failed", "")
		return
	}
	h.setKeyState(n, "verified", before.AgentHash)
	if t.Action == "verify-key" {
		status, detail = "succeeded", "Root identity, pinned host and restricted helper verified"
		return
	}
	previous, received, ok := h.currentSample(n.ID)
	if !ok || state(min(previous.At, received)) != "fresh" {
		detail = "Telemetry became stale during preflight"
		return
	}
	command := "madn-arm-" + t.Action
	var payload []byte
	if t.Action == "agent-update" {
		if before.Service != "active" || !healthyForUpdate(previous) {
			detail = "Agent or eMMC preflight failed"
			return
		}
		if before.AgentHash == t.ReleaseHash && previous.AgentBuild == t.ReleaseHash {
			status, detail = "succeeded", "Release already installed and reporting"
			return
		}
		command = "madn-arm-update"
		payload, _ = json.Marshal(map[string]any{"digest": t.ReleaseHash, "expected": before.AgentHash, "signature": sig, "binary": artifact})
	}
	if t.Action == "agent-rollback" {
		command = "madn-arm-rollback"
		payload, _ = json.Marshal(map[string]string{"expected": before.AgentHash})
	}
	start := time.Now()
	if response, err := h.rootRun(n, k, command, payload, 60*time.Second); err != nil || strings.TrimSpace(string(response)) != "{\"accepted\":true}" {
		status, detail = "uncertain", "Remote acknowledgement failed; inspect task and device before retry"
		return
	}
	deadline := time.Now().Add(100 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(5 * time.Second)
		s, at, available := h.currentSample(n.ID)
		fresh := available && at > start.UnixMilli() && state(min(s.At, at)) == "fresh"
		if t.Action == "shutdown" {
			if available && time.Now().UnixMilli()-at > 60000 {
				status, detail = "offline-observed", "Shutdown accepted; telemetry offline, physical power state not proven"
				return
			}
			continue
		}
		p, err := h.probeRoot(n, k)
		if err != nil {
			continue
		}
		h.setKeyState(n, "verified", p.AgentHash)
		switch t.Action {
		case "reboot":
			if fresh && p.BootID != before.BootID {
				status, detail = "succeeded", "Boot ID changed and fresh telemetry received"
				return
			}
		case "restart-agent":
			if fresh && p.Service == "active" && s.Instance != previous.Instance {
				status, detail = "succeeded", "Agent restarted and new telemetry instance received"
				return
			}
		case "agent-update":
			if fresh && p.Service == "active" && p.AgentHash == t.ReleaseHash && s.AgentBuild == t.ReleaseHash && s.Instance != previous.Instance {
				status, detail = "succeeded", "Signed build and new telemetry instance verified"
				return
			}
		case "agent-rollback":
			if fresh && p.Service == "active" && p.AgentHash != before.AgentHash && s.Instance != previous.Instance {
				status, detail = "succeeded", "Previous binary restored; fresh telemetry verified"
				return
			}
		}
	}
	if t.Action == "agent-update" {
		// Roll back only when the installed hash is the exact release from this task.
		p, err := h.probeRoot(n, k)
		if err == nil && p.AgentHash == t.ReleaseHash {
			body, _ := json.Marshal(map[string]string{"expected": t.ReleaseHash, "restore": before.AgentHash})
			rollbackAt := time.Now()
			if _, err = h.rootRun(n, k, "madn-arm-rollback", body, 45*time.Second); err == nil {
				for i := 0; i < 8; i++ {
					time.Sleep(5 * time.Second)
					s, at, ok := h.currentSample(n.ID)
					p, err = h.probeRoot(n, k)
					if err == nil && p.AgentHash == before.AgentHash && p.Service == "active" && ok && at > rollbackAt.UnixMilli() && state(min(s.At, at)) == "fresh" {
						h.setKeyState(n, "verified", p.AgentHash)
						status, detail = "rolled-back", "New release not verified; previous agent restored and reporting"
						return
					}
				}
			}
		}
	}
	status, detail = "uncertain", "Acknowledged, but post-operation verification timed out; inspect node before retry"
}
