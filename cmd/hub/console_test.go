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
	resize := make(chan struct{}, 8)
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(c ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if c.User() == "lab" && bytes.Equal(k.Marshal(), client.PublicKey().Marshal()) {
			return nil, nil
		}
		return nil, io.ErrUnexpectedEOF
	}}
	cfg.AddHostKey(host)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				sc, channels, requests, err := ssh.NewServerConn(conn, cfg)
				if err != nil {
					return
				}
				defer sc.Close()
				go ssh.DiscardRequests(requests)
				for incoming := range channels {
					if incoming.ChannelType() != "session" {
						incoming.Reject(ssh.UnknownChannelType, "session only")
						continue
					}
					ch, req, err := incoming.Accept()
					if err != nil {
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
								_, _ = ch.Write([]byte("mock-ready\n"))
								go func() { _, _ = io.Copy(ch, ch) }()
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
			}(conn)
		}
	}()
	return ln.Addr().String(), resize
}

func consoleWS(t *testing.T, server *httptest.Server, cookie *http.Cookie, ticket string) *websocket.Conn {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/api/v1/console"
	headers := http.Header{"Origin": []string{server.URL}, "Cookie": []string{cookie.Name + "=" + cookie.Value}}
	ws, _, err := websocket.DefaultDialer.Dial(wsURL, headers)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err = ws.WriteJSON(map[string]string{"ticket": ticket}); err != nil {
		t.Fatal(err)
	}
	return ws
}

func readConsoleContains(t *testing.T, ws *websocket.Conn, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	_ = ws.SetReadDeadline(deadline)
	var all []byte
	for time.Now().Before(deadline) {
		_, b, err := ws.ReadMessage()
		if err != nil {
			t.Fatalf("waiting for %q: %v; got %q", want, err, string(all))
		}
		all = append(all, b...)
		if bytes.Contains(all, []byte(want)) {
			return
		}
	}
	t.Fatalf("console output missing %q: %q", want, string(all))
}

func TestConsoleMockRoundTripAndResume(t *testing.T) {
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
	server := httptest.NewServer(h.handler())
	defer server.Close()
	h.cfg.Origin = server.URL
	login := request(h, "POST", "/api/v1/login", map[string]string{"token": "synthetic-admin"}, "", nil, h.cfg.Origin)
	if login.Code != 200 {
		t.Fatal(login.Code)
	}
	cookie := login.Result().Cookies()[0]
	bad := http.Header{"Origin": []string{"https://invalid.example"}, "Cookie": []string{cookie.Name + "=" + cookie.Value}}
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/api/v1/console"
	if badWS, resp, err := websocket.DefaultDialer.Dial(wsURL, bad); err == nil {
		badWS.Close()
		t.Fatal("wrong origin accepted")
	} else if resp == nil || resp.StatusCode != 403 {
		t.Fatal("wrong origin status")
	}
	firstResp := request(h, "POST", "/api/v1/nodes/node1/console", map[string]string{"token": "synthetic-admin"}, "", cookie, h.cfg.Origin)
	var first struct {
		Ticket    string `json:"ticket"`
		SessionID string `json:"session_id"`
	}
	if firstResp.Code != 200 || json.Unmarshal(firstResp.Body.Bytes(), &first) != nil || first.Ticket == "" || first.SessionID == "" {
		t.Fatal("initial ticket", firstResp.Code, firstResp.Body.String())
	}
	ws := consoleWS(t, server, cookie, first.Ticket)
	readConsoleContains(t, ws, "mock-ready")
	if e = ws.WriteMessage(websocket.BinaryMessage, []byte("synthetic-echo\n")); e != nil {
		t.Fatal(e)
	}
	readConsoleContains(t, ws, "synthetic-echo\n")
	if e = ws.WriteJSON(map[string]any{"type": "resize", "rows": 30, "cols": 100}); e != nil {
		t.Fatal(e)
	}
	select {
	case <-resize:
	case <-time.After(3 * time.Second):
		t.Fatal("resize not forwarded")
	}
	_ = ws.Close()
	time.Sleep(100 * time.Millisecond)
	if _, ok := h.getConsole(first.SessionID); !ok {
		t.Fatal("SSH PTY closed when WebSocket disconnected")
	}
	attachResp := request(h, "POST", "/api/v1/console/"+first.SessionID+"/attach", map[string]any{}, "", cookie, h.cfg.Origin)
	var resumed struct {
		Ticket string `json:"ticket"`
	}
	if attachResp.Code != 200 || json.Unmarshal(attachResp.Body.Bytes(), &resumed) != nil || resumed.Ticket == "" {
		t.Fatal("resume ticket", attachResp.Code, attachResp.Body.String())
	}
	ws2 := consoleWS(t, server, cookie, resumed.Ticket)
	readConsoleContains(t, ws2, "synthetic-echo\n")
	if e = ws2.WriteMessage(websocket.BinaryMessage, []byte("after-resume\n")); e != nil {
		t.Fatal(e)
	}
	readConsoleContains(t, ws2, "after-resume\n")
	if w := request(h, "POST", "/api/v1/console/"+first.SessionID+"/end", map[string]any{}, "", cookie, h.cfg.Origin); w.Code != 200 {
		t.Fatal("end", w.Code, w.Body.String())
	}
	if _, ok := h.getConsole(first.SessionID); ok {
		t.Fatal("explicit end did not close SSH session")
	}
	// A fresh session is also revoked immediately when the browser logs out.
	logoutTicket := request(h, "POST", "/api/v1/nodes/node1/console", map[string]string{"token": "synthetic-admin"}, "", cookie, h.cfg.Origin)
	var logoutSession struct {
		Ticket    string `json:"ticket"`
		SessionID string `json:"session_id"`
	}
	if logoutTicket.Code != 200 || json.Unmarshal(logoutTicket.Body.Bytes(), &logoutSession) != nil {
		t.Fatal("logout session create", logoutTicket.Code, logoutTicket.Body.String())
	}
	ws3 := consoleWS(t, server, cookie, logoutSession.Ticket)
	readConsoleContains(t, ws3, "mock-ready")
	if w := request(h, "POST", "/api/v1/logout", map[string]any{}, "", cookie, h.cfg.Origin); w.Code != 200 {
		t.Fatal(w.Code)
	}
	_ = ws3.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, _, err := ws3.ReadMessage(); err == nil {
		t.Fatal("logout did not revoke detached SSH session")
	}
	if _, ok := h.getConsole(logoutSession.SessionID); ok {
		t.Fatal("logout left server-side SSH session alive")
	}
	_, other := keyPair(t)
	if pinnedHostKey(n.SSHFingerprint)("", nil, other.PublicKey()) == nil {
		t.Fatal("wrong host key accepted")
	}
	if pinnedHostKey(n.SSHFingerprint)("", nil, host.PublicKey()) != nil {
		t.Fatal("correct host key refused")
	}
}

func TestConsoleScrollbackBoundedAndAttachGeneration(t *testing.T) {
	cs := &ConsoleSession{id: "session", owner: "owner", node: "node", started: time.Now(), detachedAt: time.Now(), done: make(chan struct{})}
	cs.push(bytes.Repeat([]byte("a"), consoleScrollbackLimit+100))
	gen, snapshot, _, cancel, err := cs.attach()
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot) != consoleScrollbackLimit || !bytes.Equal(snapshot, bytes.Repeat([]byte("a"), consoleScrollbackLimit)) {
		t.Fatal("scrollback not bounded")
	}
	gen2, _, _, cancel2, err := cs.attach()
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-cancel:
	default:
		t.Fatal("old attach not canceled")
	}
	if cs.write(gen, []byte("stale")) == nil {
		t.Fatal("stale attach accepted input")
	}
	if cs.write(gen2, []byte("ok")) == nil {
		t.Fatal("nil stdin should reject")
	}
	cs.detach(gen2)
	select {
	case <-cancel2:
	default:
		t.Fatal("detach did not cancel")
	}
}
