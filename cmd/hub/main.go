package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/rfmoscowsind/ARM-Cluster/internal/protocol"
	"golang.org/x/crypto/bcrypt"
	"io"
	"log"
	_ "modernc.org/sqlite"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type Node struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Address            string `json:"address"`
	BoardModel         string `json:"board_model,omitempty"`
	SoCModel           string `json:"soc_model,omitempty"`
	CPUTopology        string `json:"cpu_topology,omitempty"`
	TokenHash          string `json:"token_hash"`
	SSHUser            string `json:"ssh_user"`
	RootSSHKey         string `json:"root_ssh_key,omitempty"`
	RootBootstrapKey   string `json:"root_bootstrap_key,omitempty"`
	RootSSHFingerprint string `json:"root_ssh_fingerprint,omitempty"`
	SSHKey             string `json:"ssh_key"`
	SSHFingerprint     string `json:"ssh_fingerprint"`
}
type Config struct {
	Listen                string `json:"listen"`
	Origin                string `json:"origin"`
	Cert                  string `json:"cert"`
	Key                   string `json:"key"`
	DB                    string `json:"db"`
	Web                   string `json:"web"`
	AdminHash             string `json:"admin_hash,omitempty"`
	AdminPasswordHash     string `json:"admin_password_hash,omitempty"`
	AdminTOTP             string `json:"admin_totp,omitempty"`
	ViewerHash            string `json:"viewer_hash,omitempty"`
	ViewerPasswordHash    string `json:"viewer_password_hash,omitempty"`
	Nodes                 []Node `json:"nodes"`
	FleetEnabled          bool   `json:"fleet_enabled,omitempty"`
	FleetAutoRegisterKeys bool   `json:"fleet_auto_register_keys,omitempty"`
	FleetSubnet           string `json:"fleet_subnet,omitempty"`
	FleetReleaseDir       string `json:"fleet_release_dir,omitempty"`
}
type Session struct {
	Role    string
	Expires time.Time
}
type Ticket struct {
	Session, Node, ConsoleID string
	Expires                  time.Time
}
type Hub struct {
	cfg                Config
	db                 *sql.DB
	nodes              map[string]Node
	mu                 sync.Mutex
	sessions           map[string]Session
	tickets            map[string]Ticket
	active             chan struct{}
	consoleMu          sync.Mutex
	consoles           map[string]*ConsoleSession
	fleetAttempts      int
	fleetAttemptWindow time.Time
	fleetMu            sync.Mutex
	fleetReleaseMu     sync.Mutex
	fleetReleaseAt     time.Time
	fleetRelease       fleetRelease
	attempts           int
	attemptWindow      time.Time
	dialSSH            func(string, string, time.Duration) (net.Conn, error)
}
type NodeView struct {
	ID                  string           `json:"id"`
	Name                string           `json:"name"`
	Address             string           `json:"address"`
	BoardModel          string           `json:"board_model,omitempty"`
	SoCModel            string           `json:"soc_model,omitempty"`
	CPUTopology         string           `json:"cpu_topology,omitempty"`
	State               string           `json:"state"`
	Received            int64            `json:"received"`
	AgentRelease        fleetRelease     `json:"agent_release"`
	AgentCheckedHash    string           `json:"agent_checked_hash,omitempty"`
	AgentCheckedAt      int64            `json:"agent_checked_at,omitempty"`
	RootManagementReady bool             `json:"root_management_ready"`
	Sample              *protocol.Sample `json:"sample"`
	Console             bool             `json:"console"`
	Alerts              []Condition      `json:"alerts"`
}

func digest(v string) string { x := sha256.Sum256([]byte(v)); return hex.EncodeToString(x[:]) }
func matches(v, hash string) bool {
	return len(hash) == 64 && subtle.ConstantTimeCompare([]byte(digest(v)), []byte(hash)) == 1
}
func validPasswordHash(hash string) bool {
	_, err := bcrypt.Cost([]byte(hash))
	return err == nil
}
func passwordMatches(password, passwordHash, legacyHash string) bool {
	if passwordHash != "" {
		return bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(password)) == nil
	}
	return matches(password, legacyHash)
}
func (h *Hub) verifyAdminPassword(password string) bool {
	return passwordMatches(password, h.cfg.AdminPasswordHash, h.cfg.AdminHash)
}
func (h *Hub) verifyViewerPassword(password string) bool {
	return passwordMatches(password, h.cfg.ViewerPasswordHash, h.cfg.ViewerHash)
}
func random() string {
	var b [32]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b[:])
}
func j(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, msg string) {
	j(w, status, map[string]string{"error": msg})
}
func decode(w http.ResponseWriter, r *http.Request, d any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if e := dec.Decode(d); e != nil {
		return e
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("trailing data")
	}
	return nil
}
func validHash(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && s == strings.ToLower(s)
}
func newHub(c Config) (*Hub, error) {
	u, e := url.Parse(c.Origin)
	adminAuthOK := (c.AdminPasswordHash != "" && validPasswordHash(c.AdminPasswordHash) && c.AdminHash == "") || (c.AdminPasswordHash == "" && validHash(c.AdminHash))
	viewerAuthOK := (c.ViewerPasswordHash == "" && (c.ViewerHash == "" || validHash(c.ViewerHash))) || (c.ViewerPasswordHash != "" && validPasswordHash(c.ViewerPasswordHash) && c.ViewerHash == "")
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || !adminAuthOK || !viewerAuthOK || len(c.Nodes) == 0 || len(c.Nodes) > 64 || c.DB == "" {
		return nil, errors.New("invalid config")
	}
	h := &Hub{cfg: c, nodes: map[string]Node{}, sessions: map[string]Session{}, tickets: map[string]Ticket{}, consoles: map[string]*ConsoleSession{}, active: make(chan struct{}, 4), dialSSH: net.DialTimeout}
	if c.AdminTOTP != "" {
		if _, e := totpSecret(c.AdminTOTP); e != nil {
			return nil, errors.New("invalid admin TOTP configuration")
		}
	}
	addresses, hashes := map[string]bool{}, map[string]bool{}
	if c.AdminHash != "" {
		hashes[c.AdminHash] = true
	}
	if c.ViewerHash != "" {
		hashes[c.ViewerHash] = true
	}
	for _, n := range c.Nodes {
		ip := net.ParseIP(n.Address)
		if !protocol.ID.MatchString(n.ID) || ip == nil || !ip.IsPrivate() || !validHash(n.TokenHash) || n.Name == "" || len(n.Name) > 128 || len(n.BoardModel) > 128 || len(n.SoCModel) > 128 || len(n.CPUTopology) > 128 || addresses[ip.String()] || hashes[n.TokenHash] {
			return nil, errors.New("invalid node")
		}
		if _, ok := h.nodes[n.ID]; ok {
			return nil, errors.New("duplicate node")
		}
		if n.SSHUser == "root" {
			return nil, errors.New("root console disabled in lab")
		}
		addresses[ip.String()] = true
		hashes[n.TokenHash] = true
		h.nodes[n.ID] = n
	}
	db, e := sql.Open("sqlite", c.DB)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	h.db = db
	if _, e = db.Exec(`PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000;
 CREATE TABLE IF NOT EXISTS samples(node TEXT NOT NULL,instance TEXT NOT NULL,seq INTEGER NOT NULL,at INTEGER NOT NULL,received INTEGER NOT NULL,body BLOB NOT NULL,PRIMARY KEY(node,instance,seq));
 CREATE INDEX IF NOT EXISTS sample_time ON samples(node,at DESC);
 CREATE TABLE IF NOT EXISTS events(id INTEGER PRIMARY KEY,at INTEGER NOT NULL,actor TEXT NOT NULL,kind TEXT NOT NULL,node TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS mfa_steps(secret_id TEXT PRIMARY KEY,last_step INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS alerts(id INTEGER PRIMARY KEY,node TEXT NOT NULL,code TEXT NOT NULL,severity TEXT NOT NULL,message TEXT NOT NULL,opened INTEGER NOT NULL,updated INTEGER NOT NULL,resolved INTEGER,ack_at INTEGER);
 CREATE UNIQUE INDEX IF NOT EXISTS one_active_alert ON alerts(node,code) WHERE resolved IS NULL;
 `); e != nil {
		db.Close()
		return nil, e
	}
	if e = h.initHistory(); e != nil {
		db.Close()
		return nil, e
	}
	if e = h.initFleet(); e != nil {
		db.Close()
		return nil, e
	}
	return h, nil
}
func (h *Hub) event(role, kind, node string) {
	if _, e := h.db.Exec("INSERT INTO events(at,actor,kind,node) VALUES(?,?,?,?)", time.Now().UnixMilli(), role, kind, node); e != nil {
		log.Print("audit write failed")
	}
}
func (h *Hub) session(r *http.Request) (string, Session, bool) {
	c, e := r.Cookie("arm_session")
	if e != nil {
		return "", Session{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s, ok := h.sessions[c.Value]
	if !ok || time.Now().After(s.Expires) {
		delete(h.sessions, c.Value)
		return "", Session{}, false
	}
	return c.Value, s, true
}
func (h *Hub) origin(r *http.Request) bool { return r.Header.Get("Origin") == h.cfg.Origin }
func (h *Hub) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := h.session(r); !ok {
			fail(w, 401, "login required")
			return
		}
		if r.Method != "GET" && !h.origin(r) {
			fail(w, 403, "origin denied")
			return
		}
		next(w, r)
	}
}
func (h *Hub) login(w http.ResponseWriter, r *http.Request) {
	if !h.origin(r) {
		fail(w, 403, "origin denied")
		return
	}
	var body struct {
		Username string `json:"username,omitempty"`
		Password string `json:"password,omitempty"`
		Token    string `json:"token,omitempty"`
		OTP      string `json:"otp,omitempty"`
	}
	if decode(w, r, &body) != nil {
		fail(w, 400, "invalid request")
		return
	}
	h.mu.Lock()
	now := time.Now()
	if now.Sub(h.attemptWindow) > time.Minute {
		h.attemptWindow = now
		h.attempts = 0
	}
	h.attempts++
	limited := h.attempts > 30
	h.mu.Unlock()
	if limited {
		fail(w, 429, "try later")
		return
	}
	role := ""
	if body.Username != "" || body.Password != "" {
		if body.Username == "admin" && h.verifyAdminPassword(body.Password) {
			role = "admin"
		} else if body.Username == "viewer" && h.verifyViewerPassword(body.Password) {
			role = "viewer"
		}
	} else if h.cfg.AdminPasswordHash == "" && h.cfg.ViewerPasswordHash == "" {
		// Backward compatibility for installations not yet migrated from access tokens.
		if matches(body.Token, h.cfg.AdminHash) {
			role = "admin"
		} else if matches(body.Token, h.cfg.ViewerHash) {
			role = "viewer"
		}
	}
	if role == "" {
		fail(w, 401, "invalid credential")
		return
	}
	if role == "admin" && h.cfg.AdminTOTP != "" {
		if !h.acceptOTP(body.OTP, now) {
			fail(w, 401, "invalid or reused authenticator code")
			return
		}
	}
	id := random()
	h.mu.Lock()
	for k, s := range h.sessions {
		if now.After(s.Expires) {
			delete(h.sessions, k)
		}
	}
	if len(h.sessions) >= 64 {
		h.mu.Unlock()
		fail(w, 503, "session limit")
		return
	}
	h.sessions[id] = Session{role, now.Add(8 * time.Hour)}
	h.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "arm_session", Value: id, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 28800})
	h.event(role, "login", "")
	j(w, 200, map[string]string{"role": role})
}
func (h *Hub) logout(w http.ResponseWriter, r *http.Request) {
	id, s, _ := h.session(r)
	h.mu.Lock()
	delete(h.sessions, id)
	h.mu.Unlock()
	h.closeUserConsoles(id)
	http.SetCookie(w, &http.Cookie{Name: "arm_session", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	h.event(s.Role, "logout", "")
	j(w, 200, map[string]bool{"ok": true})
}
func (h *Hub) ingest(w http.ResponseWriter, r *http.Request) {
	var s protocol.Sample
	if decode(w, r, &s) != nil {
		fail(w, 400, "invalid sample")
		return
	}
	n, ok := h.ingestNode(s.Node)
	if !ok || !matches(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), n.TokenHash) || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		fail(w, 401, "agent denied")
		return
	}
	if _, static := h.nodes[s.Node]; !static {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || !net.ParseIP(n.Address).Equal(net.ParseIP(host)) {
			fail(w, 403, "enrolled node address differs")
			return
		}
	}
	if e := s.Validate(time.Now()); e != nil {
		fail(w, 400, e.Error())
		return
	}
	data, _ := json.Marshal(s)
	tx, e := h.db.Begin()
	if e != nil {
		fail(w, 503, "storage unavailable")
		return
	}
	defer tx.Rollback()
	if _, static := h.nodes[s.Node]; !static {
		result, err := tx.Exec("UPDATE fleet_nodes SET state='active', enrollment_hash='' WHERE id=? AND token_hash=? AND (state='active' OR (state='claimed' AND expires>?))", s.Node, n.TokenHash, time.Now().UnixMilli())
		if err != nil {
			fail(w, 503, "registration unavailable")
			return
		}
		count, err := result.RowsAffected()
		if err != nil || count != 1 {
			fail(w, 401, "registration expired")
			return
		}
	}
	var old []byte
	e = tx.QueryRow("SELECT body FROM samples WHERE node=? AND instance=? AND seq=?", s.Node, s.Instance, s.Seq).Scan(&old)
	if e == nil {
		if !bytes.Equal(old, data) {
			fail(w, 409, "sample conflict")
			return
		}
		j(w, 200, map[string]bool{"duplicate": true})
		return
	}
	if e != sql.ErrNoRows {
		fail(w, 503, "storage unavailable")
		return
	}
	var newest int64
	var lastSeq uint64
	if e = tx.QueryRow("SELECT COALESCE(MAX(seq),0) FROM samples WHERE node=? AND instance=?", s.Node, s.Instance).Scan(&lastSeq); e != nil {
		fail(w, 503, "storage unavailable")
		return
	}
	if s.Seq <= lastSeq {
		fail(w, 409, "sequence regression")
		return
	}
	var latestInstance string
	var latestSeq uint64
	e = tx.QueryRow("SELECT at,instance,seq FROM node_latest WHERE node=?", s.Node).Scan(&newest, &latestInstance, &latestSeq)
	if e != nil && e != sql.ErrNoRows {
		fail(w, 503, "storage unavailable")
		return
	}
	if e == nil && latestInstance == s.Instance && s.Seq <= latestSeq {
		fail(w, 409, "sequence regression")
		return
	}
	if e == nil && s.At <= newest {
		fail(w, 409, "out of order sample")
		return
	}
	if e == nil && s.At-newest < 1000 {
		fail(w, 429, "sample rate exceeded")
		return
	}
	if _, e = tx.Exec("INSERT INTO samples(node,instance,seq,at,received,body) VALUES(?,?,?,?,?,?)", s.Node, s.Instance, s.Seq, s.At, time.Now().UnixMilli(), data); e != nil {
		fail(w, 503, "storage unavailable")
		return
	}
	if e = recordHistory(tx, s.Node, s.Instance, s.Seq); e != nil {
		fail(w, 503, "storage unavailable")
		return
	}
	now := time.Now()
	if e = syncAlerts(tx, s.Node, stateAt(now, min(now.UnixMilli(), s.At)), &s, now); e != nil || tx.Commit() != nil {
		fail(w, 503, "storage unavailable")
		return
	}
	j(w, 200, map[string]bool{"ok": true})
}
func state(at int64) string { return stateAt(time.Now(), at) }
func stateAt(now time.Time, at int64) string {
	if at == 0 {
		return "never seen"
	}
	age := now.UnixMilli() - at
	if age <= 15000 {
		return "fresh"
	}
	if age <= 60000 {
		return "stale"
	}
	return "offline telemetry"
}
func (h *Hub) list(w http.ResponseWriter, r *http.Request) {
	out := []NodeView{}
	registered, err := h.registeredNodes()
	if err != nil {
		fail(w, 503, "inventory unavailable")
		return
	}
	release := h.releaseSummary()
	for _, n := range registered {
		v := NodeView{ID: n.ID, Name: n.Name, Address: n.Address, BoardModel: n.BoardModel, SoCModel: n.SoCModel, CPUTopology: n.CPUTopology, Console: n.SSHUser != "" && n.SSHKey != "" && n.SSHFingerprint != ""}
		var data []byte
		e := h.db.QueryRow("SELECT body,received FROM node_latest WHERE node=?", n.ID).Scan(&data, &v.Received)
		if e == nil {
			var s protocol.Sample
			if json.Unmarshal(data, &s) != nil {
				fail(w, 500, "invalid stored sample")
				return
			}
			v.Sample = &s
		} else if e != sql.ErrNoRows {
			fail(w, 503, "storage unavailable")
			return
		}
		freshAt := v.Received
		if v.Sample != nil && v.Sample.At < freshAt {
			freshAt = v.Sample.At
		}
		v.State = state(freshAt)
		v.AgentRelease = release
		if k, e := h.keyInfo(n.ID); e == nil && k.Status == "verified" {
			v.RootManagementReady = true
			v.AgentCheckedHash = k.AgentHash
			v.AgentCheckedAt = k.Checked
		}
		v.Alerts = conditions(v.State, v.Sample)
		out = append(out, v)
	}
	j(w, 200, out)
}
func (h *Hub) events(w http.ResponseWriter, r *http.Request) {
	rows, e := h.db.Query("SELECT at,actor,kind,node FROM events ORDER BY id DESC LIMIT 100")
	if e != nil {
		fail(w, 503, "storage unavailable")
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var at int64
		var a, k, n string
		if rows.Scan(&at, &a, &k, &n) != nil {
			fail(w, 500, "event error")
			return
		}
		out = append(out, map[string]any{"at": at, "actor": a, "kind": k, "node": n})
	}
	if rows.Err() != nil {
		fail(w, 503, "event error")
		return
	}
	j(w, 200, out)
}
func (h *Hub) handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if h.db.Ping() != nil {
			fail(w, 503, "db unavailable")
			return
		}
		j(w, 200, map[string]bool{"ok": true})
	})
	m.HandleFunc("POST /api/v1/login", h.login)
	m.HandleFunc("POST /api/v1/logout", h.auth(h.logout))
	m.HandleFunc("GET /api/v1/me", h.auth(func(w http.ResponseWriter, r *http.Request) {
		_, s, _ := h.session(r)
		j(w, 200, map[string]string{"role": s.Role})
	}))
	m.HandleFunc("POST /api/v1/telemetry", h.ingest)
	m.HandleFunc("GET /api/v1/nodes", h.auth(h.list))
	m.HandleFunc("GET /api/v1/nodes/{id}/history", h.auth(h.history))
	m.HandleFunc("GET /api/v1/events", h.auth(h.events))
	m.HandleFunc("GET /api/v1/alerts", h.auth(h.alertHistory))
	m.HandleFunc("POST /api/v1/alerts/{id}/ack", h.auth(h.ackAlert))
	m.HandleFunc("POST /api/v1/nodes/{id}/console", h.auth(h.issueTicket))
	m.HandleFunc("POST /api/v1/console/{id}/attach", h.auth(h.attachTicket))
	m.HandleFunc("POST /api/v1/console/{id}/end", h.auth(h.endConsole))
	m.HandleFunc("GET /api/v1/console", h.auth(h.console))
	m.HandleFunc("GET /api/v1/fleet", h.auth(h.fleetStatus))
	m.HandleFunc("GET /api/v1/fleet/bundle", h.auth(h.fleetBundle))
	m.HandleFunc("POST /api/v1/fleet/enrollment", h.auth(h.fleetEnrollment))
	m.HandleFunc("POST /api/v1/enroll", h.enroll)
	m.HandleFunc("POST /api/v1/fleet/key", h.auth(h.fleetKey))
	m.HandleFunc("POST /api/v1/fleet/action", h.auth(h.fleetAction))
	if h.cfg.Web != "" {
		static := http.FileServer(http.Dir(h.cfg.Web))
		m.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/" {
				http.ServeFile(w, r, h.cfg.Web+"/index.html")
				return
			}
			if !strings.HasPrefix(r.URL.Path, "/assets/") || strings.HasSuffix(r.URL.Path, "/") {
				http.NotFound(w, r)
				return
			}
			static.ServeHTTP(w, r)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'")
		m.ServeHTTP(w, r)
	})
}
func main() {
	p := flag.String("config", "/etc/madn-arm-manager/config.json", "config path")
	flag.Parse()
	b, e := os.ReadFile(*p)
	if e != nil {
		log.Fatal(e)
	}
	var c Config
	if e = json.Unmarshal(b, &c); e != nil {
		log.Fatal("invalid config")
	}
	h, e := newHub(c)
	if e != nil {
		log.Fatal(e)
	}
	defer h.db.Close()
	if c.FleetEnabled && c.FleetAutoRegisterKeys {
		go h.reconcileConfiguredKeys()
	}
	go func() {
		for {
			time.Sleep(time.Hour)
			if e := h.pruneHistory(time.Now()); e != nil {
				log.Print("retention failed")
			}
		}
	}()
	go func() {
		for {
			if e := h.refreshAlerts(time.Now()); e != nil {
				log.Print("alert refresh failed")
			}
			time.Sleep(15 * time.Second)
		}
	}()
	srv := http.Server{Addr: c.Listen, Handler: h.handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
	log.Print(fmt.Sprintf("lab hub listening on %s", c.Listen))
	log.Fatal(srv.ListenAndServeTLS(c.Cert, c.Key))
}
