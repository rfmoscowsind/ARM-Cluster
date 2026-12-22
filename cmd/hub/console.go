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

const (
	consoleScrollbackLimit = 128 * 1024
	consoleDetachedTTL     = 30 * time.Minute
	consoleMaxLifetime     = 60 * time.Minute
)

type ConsoleSession struct {
	id, owner, node string
	client          *ssh.Client
	shell           *ssh.Session
	stdin           io.WriteCloser
	mu              sync.Mutex
	scrollback      []byte
	output          chan []byte
	cancel          chan struct{}
	generation      uint64
	attached        bool
	started         time.Time
	detachedAt      time.Time
	closed          bool
	closeOnce       sync.Once
	done            chan struct{}
}

func (cs *ConsoleSession) push(data []byte) {
	if len(data) == 0 {
		return
	}
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if cs.closed {
		return
	}
	cs.scrollback = append(cs.scrollback, data...)
	if len(cs.scrollback) > consoleScrollbackLimit {
		cs.scrollback = append([]byte(nil), cs.scrollback[len(cs.scrollback)-consoleScrollbackLimit:]...)
	}
	if cs.output != nil {
		chunk := append([]byte(nil), data...)
		select {
		case cs.output <- chunk:
		default:
			if cs.cancel != nil {
				close(cs.cancel)
				cs.cancel = nil
			}
			cs.output = nil
			cs.attached = false
			cs.detachedAt = time.Now()
		}
	}
}

func (cs *ConsoleSession) attach() (uint64, []byte, <-chan []byte, <-chan struct{}, error) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if cs.closed {
		return 0, nil, nil, nil, errors.New("console session closed")
	}
	if cs.cancel != nil {
		close(cs.cancel)
	}
	cs.generation++
	cs.output = make(chan []byte, 128)
	cs.cancel = make(chan struct{})
	cs.attached = true
	cs.detachedAt = time.Time{}
	return cs.generation, append([]byte(nil), cs.scrollback...), cs.output, cs.cancel, nil
}

func (cs *ConsoleSession) detach(generation uint64) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if cs.generation != generation || !cs.attached {
		return
	}
	if cs.cancel != nil {
		close(cs.cancel)
		cs.cancel = nil
	}
	cs.output = nil
	cs.attached = false
	cs.detachedAt = time.Now()
}

func (cs *ConsoleSession) write(generation uint64, data []byte) error {
	cs.mu.Lock()
	if cs.closed || !cs.attached || cs.generation != generation || cs.stdin == nil {
		cs.mu.Unlock()
		return errors.New("console attachment is no longer active")
	}
	in := cs.stdin
	cs.mu.Unlock()
	_, err := in.Write(data)
	return err
}

func (cs *ConsoleSession) resize(generation uint64, rows, cols int) error {
	if rows < 8 || rows > 200 || cols < 20 || cols > 300 {
		return errors.New("invalid terminal size")
	}
	cs.mu.Lock()
	if cs.closed || !cs.attached || cs.generation != generation || cs.shell == nil {
		cs.mu.Unlock()
		return errors.New("console attachment is no longer active")
	}
	sh := cs.shell
	cs.mu.Unlock()
	return sh.WindowChange(rows, cols)
}

func (cs *ConsoleSession) expired(now time.Time) bool {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return cs.closed || now.Sub(cs.started) >= consoleMaxLifetime || (!cs.attached && !cs.detachedAt.IsZero() && now.Sub(cs.detachedAt) >= consoleDetachedTTL)
}

func (h *Hub) getConsole(id string) (*ConsoleSession, bool) {
	h.consoleMu.Lock()
	defer h.consoleMu.Unlock()
	cs, ok := h.consoles[id]
	return cs, ok
}

func (h *Hub) findConsole(owner, node string) *ConsoleSession {
	h.consoleMu.Lock()
	list := make([]*ConsoleSession, 0, len(h.consoles))
	for _, cs := range h.consoles {
		list = append(list, cs)
	}
	h.consoleMu.Unlock()
	now := time.Now()
	for _, cs := range list {
		cs.mu.Lock()
		ok := !cs.closed && cs.owner == owner && cs.node == node &&
			now.Sub(cs.started) < consoleMaxLifetime &&
			(cs.attached || cs.detachedAt.IsZero() || now.Sub(cs.detachedAt) < consoleDetachedTTL)
		cs.mu.Unlock()
		if ok {
			return cs
		}
	}
	return nil
}

func (h *Hub) finishConsole(cs *ConsoleSession) {
	cs.closeOnce.Do(func() {
		cs.mu.Lock()
		cs.closed = true
		cancel := cs.cancel
		cs.cancel = nil
		cs.output = nil
		cs.attached = false
		cs.mu.Unlock()
		if cancel != nil {
			close(cancel)
		}
		close(cs.done)
		if cs.shell != nil {
			_ = cs.shell.Close()
		}
		if cs.client != nil {
			_ = cs.client.Close()
		}
		h.consoleMu.Lock()
		if h.consoles[cs.id] == cs {
			delete(h.consoles, cs.id)
		}
		h.consoleMu.Unlock()
		<-h.active
		h.event("admin", "ssh closed", cs.node)
	})
}

func (h *Hub) closeUserConsoles(owner string) {
	h.consoleMu.Lock()
	list := make([]*ConsoleSession, 0)
	for _, cs := range h.consoles {
		if cs.owner == owner {
			list = append(list, cs)
		}
	}
	h.consoleMu.Unlock()
	for _, cs := range list {
		h.finishConsole(cs)
	}
}

func (h *Hub) createConsole(owner string, n Node) (*ConsoleSession, error) {
	select {
	case h.active <- struct{}{}:
	default:
		return nil, errors.New("console limit reached")
	}
	release := true
	defer func() {
		if release {
			<-h.active
		}
	}()
	key, e := os.ReadFile(n.SSHKey)
	if e != nil {
		return nil, e
	}
	signer, e := ssh.ParsePrivateKey(key)
	if e != nil {
		return nil, e
	}
	cfg := &ssh.ClientConfig{User: n.SSHUser, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyCallback: pinnedHostKey(n.SSHFingerprint), Timeout: 5 * time.Second}
	addr := net.JoinHostPort(n.Address, "22")
	tcp, e := h.dialSSH("tcp", addr, 5*time.Second)
	if e != nil {
		return nil, e
	}
	_ = tcp.SetDeadline(time.Now().Add(5 * time.Second))
	conn, ch, reqs, e := ssh.NewClientConn(tcp, addr, cfg)
	if e != nil {
		_ = tcp.Close()
		return nil, e
	}
	_ = tcp.SetDeadline(time.Time{})
	client := ssh.NewClient(conn, ch, reqs)
	sh, e := client.NewSession()
	if e != nil {
		_ = client.Close()
		return nil, e
	}
	in, e := sh.StdinPipe()
	if e != nil {
		_ = sh.Close()
		_ = client.Close()
		return nil, e
	}
	out, e := sh.StdoutPipe()
	if e != nil {
		_ = sh.Close()
		_ = client.Close()
		return nil, e
	}
	er, e := sh.StderrPipe()
	if e != nil {
		_ = sh.Close()
		_ = client.Close()
		return nil, e
	}
	if sh.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{ssh.ECHO: 1}) != nil || sh.Shell() != nil {
		_ = sh.Close()
		_ = client.Close()
		return nil, errors.New("unable to start remote shell")
	}
	cs := &ConsoleSession{id: random(), owner: owner, node: n.ID, client: client, shell: sh, stdin: in, started: time.Now(), detachedAt: time.Now(), done: make(chan struct{})}
	h.consoleMu.Lock()
	h.consoles[cs.id] = cs
	h.consoleMu.Unlock()
	release = false
	h.event("admin", "ssh opened", n.ID)
	pump := func(rd io.Reader) {
		buf := make([]byte, 8192)
		for {
			count, err := rd.Read(buf)
			if count > 0 {
				cs.push(buf[:count])
			}
			if err != nil {
				return
			}
		}
	}
	var pumps sync.WaitGroup
	pumps.Add(2)
	go func() { defer pumps.Done(); pump(out) }()
	go func() { defer pumps.Done(); pump(er) }()
	go func() { _ = sh.Wait(); pumps.Wait(); h.finishConsole(cs) }()
	go h.monitorConsole(cs)
	return cs, nil
}

func (h *Hub) monitorConsole(cs *ConsoleSession) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-cs.done:
			return
		case now := <-tick.C:
			h.mu.Lock()
			session, ok := h.sessions[cs.owner]
			valid := ok && session.Role == "admin" && now.Before(session.Expires)
			h.mu.Unlock()
			if !valid || cs.expired(now) {
				h.finishConsole(cs)
				return
			}
		}
	}
}

func (h *Hub) issueAttachTicket(owner, node, consoleID string) (string, error) {
	now := time.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	for k, v := range h.tickets {
		if now.After(v.Expires) {
			delete(h.tickets, k)
		}
	}
	if len(h.tickets) >= 32 {
		return "", errors.New("ticket limit")
	}
	s, ok := h.sessions[owner]
	if !ok || s.Role != "admin" || !now.Before(s.Expires) {
		return "", errors.New("session expired")
	}
	code := random()
	h.tickets[code] = Ticket{Session: owner, Node: node, ConsoleID: consoleID, Expires: now.Add(30 * time.Second)}
	return code, nil
}

func (h *Hub) issueTicket(w http.ResponseWriter, r *http.Request) {
	id, s, _ := h.session(r)
	n, ok := h.registeredNode(r.PathValue("id"))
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
	if _, _, ok := h.session(r); !ok {
		fail(w, 401, "session expired")
		return
	}
	cs := h.findConsole(id, n.ID)
	if cs == nil {
		var err error
		cs, err = h.createConsole(id, n)
		if err != nil {
			fail(w, 502, "SSH connection failed")
			return
		}
	}
	ticket, err := h.issueAttachTicket(id, n.ID, cs.id)
	if err != nil {
		fail(w, 429, err.Error())
		return
	}
	j(w, 200, map[string]string{"ticket": ticket, "session_id": cs.id})
}

func (h *Hub) attachTicket(w http.ResponseWriter, r *http.Request) {
	id, s, _ := h.session(r)
	if s.Role != "admin" {
		fail(w, 403, "admin required")
		return
	}
	consoleID := r.PathValue("id")
	cs, ok := h.getConsole(consoleID)
	if !ok || cs.owner != id || cs.expired(time.Now()) {
		fail(w, 404, "console session expired")
		return
	}
	ticket, err := h.issueAttachTicket(id, cs.node, cs.id)
	if err != nil {
		fail(w, 429, err.Error())
		return
	}
	j(w, 200, map[string]string{"ticket": ticket})
}

func (h *Hub) endConsole(w http.ResponseWriter, r *http.Request) {
	id, s, _ := h.session(r)
	if s.Role != "admin" {
		fail(w, 403, "admin required")
		return
	}
	cs, ok := h.getConsole(r.PathValue("id"))
	if !ok {
		j(w, 200, map[string]bool{"ok": true})
		return
	}
	if cs.owner != id {
		fail(w, 404, "console session not found")
		return
	}
	h.finishConsole(cs)
	j(w, 200, map[string]bool{"ok": true})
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
	up := websocket.Upgrader{CheckOrigin: h.origin, ReadBufferSize: 4096, WriteBufferSize: 4096}
	ws, err := up.Upgrade(w, r, nil)
	if err != nil {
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
	cs, ok := h.getConsole(t.ConsoleID)
	if !ok || cs.owner != sid || cs.node != t.Node {
		return
	}
	generation, snapshot, output, cancel, err := cs.attach()
	if err != nil {
		return
	}
	defer cs.detach(generation)
	var writeMu sync.Mutex
	send := func(data []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return ws.WriteMessage(websocket.BinaryMessage, data)
	}
	for len(snapshot) > 0 {
		size := 8192
		if size > len(snapshot) {
			size = len(snapshot)
		}
		if send(snapshot[:size]) != nil {
			return
		}
		snapshot = snapshot[size:]
	}
	go func() {
		for {
			select {
			case <-cancel:
				_ = ws.Close()
				return
			case <-cs.done:
				_ = ws.Close()
				return
			case data := <-output:
				if send(data) != nil {
					_ = ws.Close()
					return
				}
			}
		}
	}()
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(60 * time.Minute)) })
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	go func() {
		for {
			select {
			case <-cancel:
				return
			case <-cs.done:
				return
			case <-ping.C:
				writeMu.Lock()
				_ = ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second))
				writeMu.Unlock()
			}
		}
	}()
	for {
		select {
		case <-cs.done:
			return
		default:
		}
		_ = ws.SetReadDeadline(time.Now().Add(60 * time.Minute))
		typ, data, err := ws.ReadMessage()
		if err != nil {
			return
		}
		if typ == websocket.TextMessage {
			var resize struct {
				Type string `json:"type"`
				Rows int    `json:"rows"`
				Cols int    `json:"cols"`
			}
			if json.Unmarshal(data, &resize) != nil || resize.Type != "resize" {
				return
			}
			if cs.resize(generation, resize.Rows, resize.Cols) != nil {
				return
			}
			continue
		}
		if typ != websocket.BinaryMessage || cs.write(generation, data) != nil {
			return
		}
	}
}
