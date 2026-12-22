package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// This is a fixed installer, not a caller-controlled shell endpoint. It runs
// only under an explicitly configured, operator-authorized root bootstrap key.
const rootEnrollmentScript = `import base64, hashlib, json, os, pathlib, stat, sys, tempfile
def check(path, directory=False):
    st=path.lstat()
    if st.st_uid!=0 or st.st_mode & 0o022 or not (stat.S_ISDIR(st.st_mode) if directory else stat.S_ISREG(st.st_mode)):
        raise ValueError("unsafe existing path")
def write(path, content, mode):
    fd,tmp=tempfile.mkstemp(prefix=".arm-enroll-",dir=path.parent)
    try:
        with os.fdopen(fd,"wb") as f:
            os.fchmod(f.fileno(),mode)
            f.write(content)
            f.flush()
            os.fsync(f.fileno())
        os.replace(tmp,path)
    finally:
        if os.path.exists(tmp): os.unlink(tmp)
def install(path,content,mode):
    if path.exists() or path.is_symlink():
        check(path)
        if path.read_bytes()!=content: raise ValueError("existing file differs")
    else: write(path,content,mode)
if os.geteuid()!=0: raise ValueError("authorized root required")
raw=sys.stdin.buffer.read(262145)
if len(raw)>262144: raise ValueError("payload too large")
p=json.loads(raw)
key=p["public_key"].encode("ascii")
if b"\n" in key or b"\r" in key or b'restrict,command="/usr/local/sbin/madn-arm-rootctl" ssh-' not in key: raise ValueError("invalid restricted key")
helper=base64.b64decode(p["helper"],validate=True)
pub=base64.b64decode(p["release_public"],validate=True)
if len(helper)>131072 or len(pub)>16384: raise ValueError("invalid release")
home=pathlib.Path("/root/.ssh")
if home.exists() or home.is_symlink(): check(home,True)
else: home.mkdir(mode=0o700)
auth=home/"authorized_keys"
old=b""
if auth.exists() or auth.is_symlink():
    check(auth)
    if auth.stat().st_size>1048576: raise ValueError("key file too large")
    old=auth.read_bytes()
if key not in old.splitlines() and key.split()[-2] in old: raise ValueError("conflicting key options")
d=pathlib.Path("/etc/madn-arm-management")
if d.exists() or d.is_symlink(): check(d,True)
else: d.mkdir(mode=0o700)
install(pathlib.Path("/usr/local/sbin/madn-arm-rootctl"),helper,0o755)
install(d/"release.pub",pub,0o644)
if key not in old.splitlines():
    backup=pathlib.Path(tempfile.mkdtemp(prefix="arm-key-enrollment-backup.",dir="/root"))
    write(backup/"authorized_keys",old,0o600)
    if (backup/"authorized_keys").read_bytes()!=old: raise ValueError("backup mismatch")
    if auth.exists() and auth.read_bytes()!=old: raise ValueError("authorized_keys changed")
    write(auth,old+(b"\n" if old and not old.endswith(b"\n") else b"")+key+b"\n",0o600)
print('{"accepted":true}')
`

func (h *Hub) installRootEnrollment(n Node, k fleetKeyInfo) error {
	if n.RootBootstrapKey == "" || !validHostPin(k.HostPin) {
		return errors.New("operator root bootstrap required")
	}
	signer, e := readManagementSigner(n.RootBootstrapKey)
	if e != nil {
		return e
	}
	if ssh.FingerprintSHA256(signer.PublicKey()) == k.Fingerprint {
		return errors.New("bootstrap and management identities must differ")
	}
	if rel, _, _, e := h.releaseArtifact(); e != nil || !rel.Ready {
		return errors.New("verified release unavailable")
	}
	helper, e := readBounded(filepath.Join(h.cfg.FleetReleaseDir, "madn-arm-rootctl"), 131072)
	if e != nil {
		return e
	}
	pub, e := readBounded(filepath.Join(h.cfg.FleetReleaseDir, "release.pub"), 16384)
	if e != nil {
		return e
	}
	payload, e := json.Marshal(map[string]any{"public_key": k.PublicKey, "helper": helper, "release_public": pub})
	if e != nil || len(payload) > 262144 {
		return errors.New("invalid enrollment payload")
	}
	addr := net.JoinHostPort(n.Address, "22")
	tcp, e := h.dialSSH("tcp", addr, 5*time.Second)
	if e != nil {
		return e
	}
	defer tcp.Close()
	if e = tcp.SetDeadline(time.Now().Add(20 * time.Second)); e != nil {
		return e
	}
	cfg := &ssh.ClientConfig{User: "root", Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyCallback: pinnedHostKey(k.HostPin), Timeout: 5 * time.Second}
	conn, ch, reqs, e := ssh.NewClientConn(tcp, addr, cfg)
	if e != nil {
		return e
	}
	client := ssh.NewClient(conn, ch, reqs)
	defer client.Close()
	s, e := client.NewSession()
	if e != nil {
		return e
	}
	defer s.Close()
	out, stderr := &cappedOutput{max: 8192}, &cappedOutput{max: 4096}
	s.Stdout, s.Stderr = out, stderr
	s.Stdin = bytes.NewReader(payload)
	// Quote a constant script only; all variable data is JSON on stdin.
	command := "/usr/bin/python3 -c '" + strings.ReplaceAll(rootEnrollmentScript, "'", "'\"'\"'") + "'"
	if e = s.Run(command); e != nil {
		return e
	}
	if strings.TrimSpace(out.buf.String()) != "{\"accepted\":true}" {
		return errors.New("installer acknowledgement missing")
	}
	return nil
}
