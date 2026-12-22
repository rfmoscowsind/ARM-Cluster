package main

import (
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/rfmoscowsind/ARM-Cluster/internal/protocol"
)

// Static inventory remains authoritative. Enrollment extends it without
// rewriting config or allowing discovery of arbitrary SSH targets.
func (h *Hub) initFleet() error {
	if h.cfg.FleetEnabled {
		ip, network, err := net.ParseCIDR(h.cfg.FleetSubnet)
		if err != nil || ip.To4() == nil || !ip.IsPrivate() || network == nil {
			return errors.New("invalid fleet subnet")
		}
	}
	_, err := h.db.Exec(`CREATE TABLE IF NOT EXISTS fleet_nodes(
 id TEXT PRIMARY KEY, name TEXT NOT NULL, address TEXT NOT NULL UNIQUE,
 state TEXT NOT NULL CHECK(state IN ('reserved','claimed','active')),
 enrollment_hash TEXT NOT NULL, token_hash TEXT NOT NULL, expires INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS fleet_keys(
 node TEXT PRIMARY KEY, host_pin TEXT NOT NULL, public_key TEXT NOT NULL,
 fingerprint TEXT NOT NULL, status TEXT NOT NULL, checked INTEGER NOT NULL DEFAULT 0,
 agent_hash TEXT NOT NULL DEFAULT '');
 CREATE TABLE IF NOT EXISTS fleet_tasks(
 id TEXT PRIMARY KEY, node TEXT NOT NULL, action TEXT NOT NULL, status TEXT NOT NULL,
 detail TEXT NOT NULL, started INTEGER NOT NULL, finished INTEGER NOT NULL DEFAULT 0,
 release_hash TEXT NOT NULL DEFAULT '', canary INTEGER NOT NULL DEFAULT 0);
 CREATE UNIQUE INDEX IF NOT EXISTS fleet_one_running ON fleet_tasks((1)) WHERE status='running';
 UPDATE fleet_tasks SET status='uncertain',detail='Hub restarted during task; inspect device before retry',finished=CAST(strftime('%s','now') AS INTEGER)*1000 WHERE status='running';`)
	if err != nil {
		return err
	}
	rows, err := h.db.Query("SELECT id,address,token_hash FROM fleet_nodes")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, address, token string
		if err = rows.Scan(&id, &address, &token); err != nil {
			return err
		}
		for _, n := range h.cfg.Nodes {
			if n.ID == id || n.Address == address || (token != "" && n.TokenHash == token) {
				return errors.New("fleet/static inventory conflict")
			}
		}
	}
	return rows.Err()
}

func (h *Hub) registeredNodes() ([]Node, error) {
	out := append([]Node(nil), h.cfg.Nodes...)
	rows, err := h.db.Query("SELECT id,name,address,token_hash FROM fleet_nodes WHERE state='active' ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n Node
		if err = rows.Scan(&n.ID, &n.Name, &n.Address, &n.TokenHash); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
func (h *Hub) registeredNode(id string) (Node, bool) {
	if n, ok := h.nodes[id]; ok {
		return n, true
	}
	var n Node
	err := h.db.QueryRow("SELECT id,name,address,token_hash FROM fleet_nodes WHERE id=? AND state='active'", id).Scan(&n.ID, &n.Name, &n.Address, &n.TokenHash)
	return n, err == nil
}
func (h *Hub) ingestNode(id string) (Node, bool) {
	if n, ok := h.nodes[id]; ok {
		return n, true
	}
	var n Node
	err := h.db.QueryRow("SELECT id,name,address,token_hash FROM fleet_nodes WHERE id=? AND token_hash<>'' AND (state='active' OR (state='claimed' AND expires>?))", id, time.Now().UnixMilli()).Scan(&n.ID, &n.Name, &n.Address, &n.TokenHash)
	return n, err == nil
}

type fleetAuthRequest struct {
	Password string `json:"password"`
	OTP      string `json:"otp,omitempty"`
	Confirm  string `json:"confirm"`
}

func (h *Hub) fleetAuthorize(w http.ResponseWriter, r *http.Request, a fleetAuthRequest, id string) bool {
	_, session, ok := h.session(r)
	if !ok || session.Role != "admin" {
		fail(w, 403, "admin required")
		return false
	}
	if !h.cfg.FleetEnabled {
		fail(w, 409, "fleet management disabled by operator")
		return false
	}
	if a.Confirm != id || id == "" {
		fail(w, 400, "confirm the exact node ID")
		return false
	}
	h.mu.Lock()
	now := time.Now()
	if now.Sub(h.fleetAttemptWindow) > time.Minute {
		h.fleetAttemptWindow = now
		h.fleetAttempts = 0
	}
	h.fleetAttempts++
	limited := h.fleetAttempts > 20
	h.mu.Unlock()
	if limited {
		fail(w, 429, "management rate limit")
		return false
	}
	if a.Password == "" || !h.verifyAdminPassword(a.Password) {
		fail(w, 401, "admin reauthentication required")
		return false
	}
	if h.cfg.AdminTOTP != "" && !h.acceptOTP(a.OTP, now) {
		fail(w, 401, "fresh authenticator code required")
		return false
	}
	if _, _, ok = h.session(r); !ok {
		fail(w, 401, "session expired")
		return false
	}
	return true
}

type fleetReservation struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
	State   string `json:"state"`
	Expires int64  `json:"expires"`
}

func (h *Hub) fleetReservations() ([]fleetReservation, error) {
	out := []fleetReservation{}
	rows, err := h.db.Query("SELECT id,name,address,state,expires FROM fleet_nodes ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var x fleetReservation
		if err = rows.Scan(&x.ID, &x.Name, &x.Address, &x.State, &x.Expires); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
func (h *Hub) fleetEnrollment(w http.ResponseWriter, r *http.Request) {
	var b struct {
		fleetAuthRequest
		Op      string `json:"op"`
		ID      string `json:"id"`
		Name    string `json:"name,omitempty"`
		Address string `json:"address,omitempty"`
	}
	if decode(w, r, &b) != nil || !protocol.ID.MatchString(b.ID) {
		fail(w, 400, "invalid enrollment request")
		return
	}
	if !h.fleetAuthorize(w, r, b.fleetAuthRequest, b.ID) {
		return
	}
	h.fleetMu.Lock()
	defer h.fleetMu.Unlock()
	if b.Op == "cancel" {
		res, err := h.db.Exec("DELETE FROM fleet_nodes WHERE id=? AND state<>'active'", b.ID)
		if err != nil {
			fail(w, 503, "storage unavailable")
			return
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			fail(w, 409, "only pending enrollment can be canceled")
			return
		}
		h.event("admin", "enrollment canceled", b.ID)
		j(w, 200, map[string]bool{"ok": true})
		return
	}
	if b.Op != "reserve" {
		fail(w, 400, "unknown enrollment operation")
		return
	}
	ip := net.ParseIP(b.Address)
	_, subnet, err := net.ParseCIDR(h.cfg.FleetSubnet)
	if err != nil || ip == nil || ip.To4() == nil || !ip.IsPrivate() || !subnet.Contains(ip) || ip.String() != b.Address || strings.TrimSpace(b.Name) == "" || len(b.Name) > 128 {
		fail(w, 400, "use a valid name and approved LAN IPv4 address")
		return
	}
	originIP := net.ParseIP(strings.Split(strings.TrimPrefix(h.cfg.Origin, "https://"), ":")[0])
	if originIP != nil && originIP.Equal(ip) {
		fail(w, 409, "hub address cannot be enrolled")
		return
	}
	for _, n := range h.cfg.Nodes {
		if n.ID == b.ID || n.Address == b.Address {
			fail(w, 409, "node ID or address already registered")
			return
		}
	}
	var count int
	if h.db.QueryRow("SELECT COUNT(*) FROM fleet_nodes").Scan(&count) != nil {
		fail(w, 503, "storage unavailable")
		return
	}
	if len(h.cfg.Nodes)+count >= 64 {
		fail(w, 409, "fleet capacity reached")
		return
	}
	code := random()
	expires := time.Now().Add(15 * time.Minute).UnixMilli()
	if _, err = h.db.Exec("INSERT INTO fleet_nodes(id,name,address,state,enrollment_hash,token_hash,expires) VALUES(?,?,?,'reserved',?,'',?)", b.ID, strings.TrimSpace(b.Name), b.Address, digest(code), expires); err != nil {
		fail(w, 409, "node ID or address reserved")
		return
	}
	h.event("admin", "enrollment reserved", b.ID)
	j(w, 201, map[string]any{"id": b.ID, "origin": h.cfg.Origin, "code": code, "expires": expires})
}

func (h *Hub) enroll(w http.ResponseWriter, r *http.Request) {
	if !h.cfg.FleetEnabled {
		fail(w, 409, "enrollment disabled")
		return
	}
	var b struct {
		ID   string `json:"id"`
		Code string `json:"code"`
	}
	if decode(w, r, &b) != nil || !protocol.ID.MatchString(b.ID) || !validHash(b.Code) {
		fail(w, 400, "invalid enrollment")
		return
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		fail(w, 403, "source not verified")
		return
	}
	var address, hash string
	var expires int64
	err = h.db.QueryRow("SELECT address,enrollment_hash,expires FROM fleet_nodes WHERE id=? AND state='reserved'", b.ID).Scan(&address, &hash, &expires)
	if err != nil || expires <= time.Now().UnixMilli() || !matches(b.Code, hash) || !net.ParseIP(address).Equal(net.ParseIP(host)) {
		fail(w, 403, "enrollment denied")
		return
	}
	token := random()
	result, err := h.db.Exec("UPDATE fleet_nodes SET state='claimed',enrollment_hash='',token_hash=? WHERE id=? AND state='reserved' AND enrollment_hash=? AND expires>?", digest(token), b.ID, hash, time.Now().UnixMilli())
	if err != nil {
		fail(w, 503, "storage unavailable")
		return
	}
	count, err := result.RowsAffected()
	if err != nil || count != 1 {
		fail(w, 403, "enrollment already consumed")
		return
	}
	h.event("agent", "enrollment claimed", b.ID)
	j(w, 201, map[string]string{"node": b.ID, "origin": h.cfg.Origin, "token": token})
}
