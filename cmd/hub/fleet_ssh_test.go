package main

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"errors"
	"golang.org/x/crypto/ssh"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRestrictedRootSSH(t *testing.T) {
	h := testHub(t)
	priv, signer := keyPair(t)
	_, host := keyPair(t)
	_, wrongHost := keyPair(t)
	block, e := ssh.MarshalPrivateKey(priv, "synthetic-management-only")
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(t.TempDir(), "root.key")
	if e = os.WriteFile(path, pem.EncodeToMemory(block), 0600); e != nil {
		t.Fatal(e)
	}
	n := h.nodes["node1"]
	n.RootSSHKey = path
	k := fleetKeyInfo{Node: n.ID, HostPin: ssh.FingerprintSHA256(host.PublicKey()), Fingerprint: ssh.FingerprintSHA256(signer.PublicKey())}
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(c ssh.ConnMetadata, p ssh.PublicKey) (*ssh.Permissions, error) {
		if c.User() == "root" && bytes.Equal(p.Marshal(), signer.PublicKey().Marshal()) {
			return nil, nil
		}
		return nil, errors.New("denied")
	}}
	cfg.AddHostKey(host)
	commands := make(chan string, 8)
	go func() {
		for {
			tcp, e := listener.Accept()
			if e != nil {
				return
			}
			go func(tcp net.Conn) {
				defer tcp.Close()
				_ = tcp.SetDeadline(time.Now().Add(10 * time.Second))
				conn, channels, requests, e := ssh.NewServerConn(tcp, cfg)
				if e != nil {
					return
				}
				defer conn.Close()
				go ssh.DiscardRequests(requests)
				for incoming := range channels {
					if incoming.ChannelType() != "session" {
						incoming.Reject(ssh.UnknownChannelType, "session only")
						continue
					}
					ch, requests, e := incoming.Accept()
					if e != nil {
						continue
					}
					func() {
						defer ch.Close()
						for r := range requests {
							if r.Type != "exec" {
								r.Reply(false, nil)
								continue
							}
							var cmd struct{ Command string }
							if ssh.Unmarshal(r.Payload, &cmd) != nil {
								r.Reply(false, nil)
								return
							}
							commands <- cmd.Command
							switch cmd.Command {
							case "madn-arm-probe":
								r.Reply(true, nil)
								payload, _ := json.Marshal(rootProbe{UID: 0, Helper: "1", BootID: "01234567-89ab-cdef-0123-456789abcdef", Arch: "aarch64", AgentHash: digest("synthetic-agent"), Service: "active"})
								ch.Write(payload)
							case "madn-arm-reboot", "madn-arm-shutdown":
								r.Reply(true, nil)
								ch.Write([]byte("{\"accepted\":true}"))
							default:
								r.Reply(false, nil)
								return
							}
							ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
							return
						}
					}()
				}
			}(tcp)
		}
	}()
	h.dialSSH = func(network, address string, timeout time.Duration) (net.Conn, error) {
		if address != "192.168.0.2:22" {
			return nil, errors.New("wrong target")
		}
		return net.DialTimeout("tcp", listener.Addr().String(), timeout)
	}
	p, e := h.probeRoot(n, k)
	if e != nil || p.UID != 0 || p.AgentHash != digest("synthetic-agent") {
		t.Fatal("root probe", p, e)
	}
	for _, cmd := range []string{"madn-arm-reboot", "madn-arm-shutdown"} {
		out, e := h.rootRun(n, k, cmd, nil, 5*time.Second)
		if e != nil || string(out) != "{\"accepted\":true}" {
			t.Fatal(cmd, e)
		}
	}
	wrong := k
	wrong.HostPin = ssh.FingerprintSHA256(wrongHost.PublicKey())
	if _, e = h.probeRoot(n, wrong); e == nil {
		t.Fatal("wrong host accepted")
	}
	wrong = k
	wrong.Fingerprint = ssh.FingerprintSHA256(wrongHost.PublicKey())
	if _, e = h.probeRoot(n, wrong); e == nil {
		t.Fatal("wrong identity accepted")
	}
	if _, e = h.rootRun(n, k, "madn-arm-reboot;id", nil, time.Second); e == nil {
		t.Fatal("command injection accepted")
	}
	// A configured operator key can be registered and verified in one API action.
	h.cfg.FleetEnabled = true
	n.RootSSHFingerprint = k.HostPin
	h.nodes[n.ID] = n
	admin := request(h, "POST", "/api/v1/login", map[string]string{"token": "synthetic-admin"}, "", nil, h.cfg.Origin).Result().Cookies()[0]
	w := request(h, "POST", "/api/v1/fleet/key", map[string]any{"id": n.ID, "confirm": n.ID, "password": "synthetic-admin", "add": true}, "", admin, h.cfg.Origin)
	if w.Code != 202 {
		t.Fatal("add key", w.Code, w.Body.String())
	}
	var accepted map[string]string
	if e = json.Unmarshal(w.Body.Bytes(), &accepted); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var status string
		if e = h.db.QueryRow("SELECT status FROM fleet_tasks WHERE id=?", accepted["id"]).Scan(&status); e != nil {
			t.Fatal(e)
		}
		if status == "succeeded" {
			break
		}
		if status != "running" || time.Now().After(deadline) {
			t.Fatal("add task", status)
		}
		time.Sleep(20 * time.Millisecond)
	}
	registered, e := h.keyInfo(n.ID)
	if e != nil || registered.Status != "verified" || registered.Fingerprint != k.Fingerprint {
		t.Fatal("key status", registered.Status, e)
	}
	for _, want := range []string{"madn-arm-probe", "madn-arm-reboot", "madn-arm-shutdown", "madn-arm-probe"} {
		select {
		case got := <-commands:
			if got != want {
				t.Fatal(got, want)
			}
		default:
			t.Fatal("missing mock operation")
		}
	}
	select {
	case cmd := <-commands:
		t.Fatal("unexpected operation", cmd)
	default:
	}
}
