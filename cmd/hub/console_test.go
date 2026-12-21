package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func keyPair(t *testing.T) (ed25519.PrivateKey, ssh.Signer) {
	t.Helper()
	_, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	signer, e := ssh.NewSignerFromKey(key)
	if e != nil {
		t.Fatal(e)
	}
	return key, signer
}
func mockSSH(t *testing.T, client ssh.Signer, host ssh.Signer) (string, <-chan struct{}) {
	t.Helper()
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { ln.Close() })
	resize := make(chan struct{}, 1)
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(c ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if c.User() == "lab" && bytes.Equal(k.Marshal(), client.PublicKey().Marshal()) {
			return nil, nil
		}
		return nil, io.ErrUnexpectedEOF
	}}
	cfg.AddHostKey(host)
	go func() {
		conn, e := ln.Accept()
		if e != nil {
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(15 * time.Second))
		sc, channels, requests, e := ssh.NewServerConn(conn, cfg)
		if e != nil {
			return
		}
		defer sc.Close()
		go ssh.DiscardRequests(requests)
		for incoming := range channels {
			if incoming.ChannelType() != "session" {
				incoming.Reject(ssh.UnknownChannelType, "session only")
				continue
			}
			ch, req, e := incoming.Accept()
			if e != nil {
				return
			}
			go func() {
				defer ch.Close()
				for r := range req {
					switch r.Type {
					case "pty-req":
						r.Reply(true, nil)
					case "shell":
						r.Reply(true, nil)
						ch.Write([]byte("mock-ready\n"))
						go func() { io.Copy(ch, ch) }()
					case "window-change":
						select {
						case resize <- struct{}{}:
						default:
						}
						if r.WantReply {
							r.Reply(true, nil)
						}
					default:
						if r.WantReply {
							r.Reply(false, nil)
						}
					}
				}
			}()
		}
	}()
	return ln.Addr().String(), resize
}
func TestConsoleMockRoundTrip(t *testing.T) {
	h := testHub(t)
	private, client := keyPair(t)
	_, host := keyPair(t)
	block, e := ssh.MarshalPrivateKey(private, "synthetic-test-only")
	if e != nil {
		t.Fatal(e)
	}
	keyfile := filepath.Join(t.TempDir(), "test.key")
	if e = os.WriteFile(keyfile, pem.EncodeToMemory(block), 0600); e != nil {
		t.Fatal(e)
	}
	n := h.nodes["node1"]
	n.SSHUser = "lab"
	n.SSHKey = keyfile
	n.SSHFingerprint = ssh.FingerprintSHA256(host.PublicKey())
	h.nodes[n.ID] = n
	addr, resize := mockSSH(t, client, host)
	h.dialSSH = func(network, address string, timeout time.Duration) (net.Conn, error) {
		if address != "192.168.0.2:22" {
			return nil, io.ErrUnexpectedEOF
		}
		return net.DialTimeout("tcp", addr, timeout)
	}
	login := request(h, "POST", "/api/v1/login", map[string]string{"token": "synthetic-admin"}, "", nil, h.cfg.Origin)
	if login.Code != 200 {
		t.Fatal(login.Code)
	}
	cookie := login.Result().Cookies()[0]
	ticketResp := request(h, "POST", "/api/v1/nodes/node1/console", map[string]string{"token": "synthetic-admin"}, "", cookie, h.cfg.Origin)
	var ticket struct{ Ticket string }
	if ticketResp.Code != 200 {
		t.Fatal(ticketResp.Code)
	}
	if e = json.Unmarshal(ticketResp.Body.Bytes(), &ticket); e != nil || ticket.Ticket == "" {
		t.Fatal("ticket response")
	}
	server := httptest.NewServer(h.handler())
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/api/v1/console"
	headers := http.Header{"Origin": []string{h.cfg.Origin}, "Cookie": []string{cookie.Name + "=" + cookie.Value}}
	bad := headers.Clone()
	bad.Set("Origin", "https://invalid.example")
	if ws, resp, e := websocket.DefaultDialer.Dial(wsURL, bad); e == nil {
		ws.Close()
		t.Fatal("wrong origin accepted")
	} else if resp == nil || resp.StatusCode != 403 {
		t.Fatal("wrong origin status")
	}
	ws, _, e := websocket.DefaultDialer.Dial(wsURL, headers)
	if e != nil {
		t.Fatal(e)
	}
	defer ws.Close()
	ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	if e = ws.WriteJSON(map[string]string{"ticket": ticket.Ticket}); e != nil {
		t.Fatal(e)
	}
	_, b, e := ws.ReadMessage()
	if e != nil || !bytes.Contains(b, []byte("mock-ready")) {
		t.Fatal("mock PTY output", e)
	}
	if e = ws.WriteMessage(websocket.BinaryMessage, []byte("synthetic-echo\n")); e != nil {
		t.Fatal(e)
	}
	_, b, e = ws.ReadMessage()
	if e != nil || string(b) != "synthetic-echo\n" {
		t.Fatal("echo", e)
	}
	if e = ws.WriteJSON(map[string]any{"type": "resize", "rows": 30, "cols": 100}); e != nil {
		t.Fatal(e)
	}
	select {
	case <-resize:
	case <-time.After(3 * time.Second):
		t.Fatal("resize not forwarded")
	}
	if _, ok := h.consumeTicket(cookie.Value, ticket.Ticket); ok {
		t.Fatal("ticket reused")
	}
	if w := request(h, "POST", "/api/v1/logout", map[string]any{}, "", cookie, h.cfg.Origin); w.Code != 200 {
		t.Fatal(w.Code)
	}
	ws.SetReadDeadline(time.Now().Add(4 * time.Second))
	if _, _, e = ws.ReadMessage(); e == nil {
		t.Fatal("logout did not close console")
	} else if ne, ok := e.(net.Error); ok && ne.Timeout() {
		t.Fatal("console not revoked")
	}
	_, other := keyPair(t)
	if pinnedHostKey(n.SSHFingerprint)("", nil, other.PublicKey()) == nil {
		t.Fatal("wrong host key accepted")
	}
	if pinnedHostKey(n.SSHFingerprint)("", nil, host.PublicKey()) != nil {
		t.Fatal("correct host key refused")
	}
}
