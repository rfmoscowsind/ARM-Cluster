package main

import (
	"encoding/json"
	"errors"
	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

func (h *Hub) issueTicket(w http.ResponseWriter, r *http.Request) {
	id, s, _ := h.session(r)
	n, ok := h.nodes[r.PathValue("id")]
	if s.Role != "admin" {
		fail(w, 403, "admin required")
		return
	}
	if !ok || n.SSHUser == "" || n.SSHKey == "" || n.SSHFingerprint == "" {
		fail(w, 409, "console not configured")
		return
	}
	var b struct {
		Password string `json:"password,omitempty"`
		Token    string `json:"token,omitempty"`
	}
	valid := decode(w, r, &b) == nil && ((b.Password != "" && h.verifyAdminPassword(b.Password)) || (b.Password == "" && h.cfg.AdminPasswordHash == "" && matches(b.Token, h.cfg.AdminHash)))
	if !valid {
		fail(w, 401, "reauthentication required")
		return
	}
	t := random()
	now := time.Now()
	h.mu.Lock()
	for k, v := range h.tickets {
		if now.After(v.Expires) {
			delete(h.tickets, k)
		}
	}
	if len(h.tickets) >= 32 {
		h.mu.Unlock()
		fail(w, 429, "ticket limit")
		return
	}
	if session, ok := h.sessions[id]; !ok || session.Role != "admin" || !now.Before(session.Expires) {
		h.mu.Unlock()
		fail(w, 401, "session expired")
		return
	}
	h.tickets[t] = Ticket{id, n.ID, now.Add(30 * time.Second)}
	h.mu.Unlock()
	j(w, 200, map[string]string{"ticket": t})
}
func (h *Hub) consumeTicket(sid, code string) (Ticket, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, ok := h.tickets[code]
	now := time.Now()
	if !ok || t.Session != sid {
		return Ticket{}, false
	}
	delete(h.tickets, code)
	s, ok := h.sessions[sid]
	return t, ok && s.Role == "admin" && now.Before(s.Expires) && now.Before(t.Expires)
}
func pinnedHostKey(expected string) ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, k ssh.PublicKey) error {
		if ssh.FingerprintSHA256(k) != expected {
			return errors.New("host key mismatch")
		}
		return nil
	}
}
func (h *Hub) console(w http.ResponseWriter, r *http.Request) {
	sid, s, _ := h.session(r)
	if s.Role != "admin" || !h.origin(r) {
		fail(w, 403, "console denied")
		return
	}
	select {
	case h.active <- struct{}{}:
		defer func() { <-h.active }()
	default:
		fail(w, 429, "console limit")
		return
	}
	up := websocket.Upgrader{CheckOrigin: h.origin, ReadBufferSize: 4096, WriteBufferSize: 4096}
	ws, e := up.Upgrade(w, r, nil)
	if e != nil {
		return
	}
	defer ws.Close()
	ws.SetReadLimit(65536)
	ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	var req struct {
		Ticket string `json:"ticket"`
	}
	if ws.ReadJSON(&req) != nil {
		return
	}
	t, ok := h.consumeTicket(sid, req.Ticket)
	if !ok {
		return
	}
	n := h.nodes[t.Node]
	key, e := os.ReadFile(n.SSHKey)
	if e != nil {
		return
	}
	signer, e := ssh.ParsePrivateKey(key)
	if e != nil {
		return
	}
	cfg := &ssh.ClientConfig{User: n.SSHUser, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyCallback: pinnedHostKey(n.SSHFingerprint), Timeout: 5 * time.Second}
	addr := net.JoinHostPort(n.Address, "22")
	tcp, e := h.dialSSH("tcp", addr, 5*time.Second)
	if e != nil {
		return
	}
	defer tcp.Close()
	tcp.SetDeadline(time.Now().Add(5 * time.Second))
	conn, ch, reqs, e := ssh.NewClientConn(tcp, addr, cfg)
	if e != nil {
		return
	}
	client := ssh.NewClient(conn, ch, reqs)
	defer client.Close()
	sh, e := client.NewSession()
	if e != nil {
		return
	}
	defer sh.Close()
	in, e := sh.StdinPipe()
	if e != nil {
		return
	}
	out, e := sh.StdoutPipe()
	if e != nil {
		return
	}
	er, e := sh.StderrPipe()
	if e != nil {
		return
	}
	if sh.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{ssh.ECHO: 1}) != nil || sh.Shell() != nil {
		return
	}
	tcp.SetDeadline(time.Now().Add(time.Hour))
	h.event("admin", "ssh opened", n.ID)
	defer h.event("admin", "ssh closed", n.ID)
	var mu sync.Mutex
	send := func(typ int, b []byte) error {
		mu.Lock()
		defer mu.Unlock()
		ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return ws.WriteMessage(typ, b)
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		expiry := time.NewTimer(time.Hour)
		defer expiry.Stop()
		for {
			select {
			case <-done:
				return
			case <-expiry.C:
				tcp.Close()
				ws.Close()
				return
			case <-tick.C:
				h.mu.Lock()
				ss, ok := h.sessions[sid]
				h.mu.Unlock()
				if !ok || time.Now().After(ss.Expires) {
					tcp.Close()
					ws.Close()
					return
				}
			}
		}
	}()
	var pumps sync.WaitGroup
	pump := func(rd io.Reader) {
		defer pumps.Done()
		buf := make([]byte, 8192)
		for {
			n, e := rd.Read(buf)
			if n > 0 && send(websocket.BinaryMessage, buf[:n]) != nil {
				ws.Close()
				return
			}
			if e != nil {
				return
			}
		}
	}
	pumps.Add(2)
	go pump(out)
	go pump(er)
	go func() { _ = sh.Wait(); pumps.Wait(); ws.Close() }()
	for {
		ws.SetReadDeadline(time.Now().Add(10 * time.Minute))
		typ, b, e := ws.ReadMessage()
		if e != nil {
			return
		}
		if typ == websocket.TextMessage {
			var resize struct {
				Type string `json:"type"`
				Rows int    `json:"rows"`
				Cols int    `json:"cols"`
			}
			if json.Unmarshal(b, &resize) != nil || resize.Type != "resize" || resize.Rows < 8 || resize.Rows > 200 || resize.Cols < 20 || resize.Cols > 300 {
				return
			}
			if e = tcp.SetWriteDeadline(time.Now().Add(5 * time.Second)); e != nil {
				return
			}
			if e = sh.WindowChange(resize.Rows, resize.Cols); e != nil {
				return
			}
			tcp.SetWriteDeadline(time.Time{})
			continue
		}
		if typ != websocket.BinaryMessage {
			return
		}
		if e = tcp.SetWriteDeadline(time.Now().Add(5 * time.Second)); e != nil {
			return
		}
		if _, e = in.Write(b); e != nil {
			return
		}
		if e = tcp.SetWriteDeadline(time.Time{}); e != nil {
			return
		}
	}
}
