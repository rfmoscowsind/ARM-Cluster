package main

import (
	"database/sql"
	"encoding/json"
	"github.com/rfmoscowsind/ARM-Cluster/internal/protocol"
	"net/http"
	"strconv"
	"time"
)

type Alert struct {
	ID       int64  `json:"id"`
	Node     string `json:"node"`
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Opened   int64  `json:"opened"`
	Updated  int64  `json:"updated"`
	Resolved *int64 `json:"resolved"`
	AckAt    *int64 `json:"ack_at"`
}

func syncAlerts(tx *sql.Tx, node, state string, s *protocol.Sample, now time.Time) error {
	conditions, known := evaluate(state, s)
	active := map[string]bool{}
	for _, c := range conditions {
		if c.Severity == "info" {
			continue
		}
		active[c.Code] = true
		if _, e := tx.Exec(`INSERT INTO alerts(node,code,severity,message,opened,updated) VALUES(?,?,?,?,?,?)
 ON CONFLICT(node,code) WHERE resolved IS NULL DO UPDATE SET
 severity=excluded.severity,message=excluded.message,updated=excluded.updated,
 ack_at=CASE WHEN alerts.severity<>excluded.severity THEN NULL ELSE alerts.ack_at END`, node, c.Code, c.Severity, c.Message, now.UnixMilli(), now.UnixMilli()); e != nil {
			return e
		}
	}
	for code := range known {
		if active[code] {
			continue
		}
		if _, e := tx.Exec("UPDATE alerts SET resolved=?,updated=? WHERE node=? AND code=? AND resolved IS NULL", now.UnixMilli(), now.UnixMilli(), node, code); e != nil {
			return e
		}
	}
	return nil
}
func (h *Hub) refreshAlerts(now time.Time) error {
	nodes, e := h.registeredNodes()
	if e != nil {
		return e
	}
	tx, e := h.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	for _, n := range nodes {
		var body []byte
		var received, at int64
		e = tx.QueryRow("SELECT body,received,at FROM node_latest WHERE node=?", n.ID).Scan(&body, &received, &at)
		if e == sql.ErrNoRows {
			continue
		}
		if e != nil {
			return e
		}
		var s protocol.Sample
		if e = json.Unmarshal(body, &s); e != nil {
			return e
		}
		if e = syncAlerts(tx, n.ID, stateAt(now, min(at, received)), &s, now); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (h *Hub) alertHistory(w http.ResponseWriter, r *http.Request) {
	rows, e := h.db.Query("SELECT id,node,code,severity,message,opened,updated,resolved,ack_at FROM alerts ORDER BY resolved IS NOT NULL,updated DESC,id DESC LIMIT 200")
	if e != nil {
		fail(w, 503, "alerts unavailable")
		return
	}
	defer rows.Close()
	out := []Alert{}
	for rows.Next() {
		var a Alert
		if e = rows.Scan(&a.ID, &a.Node, &a.Code, &a.Severity, &a.Message, &a.Opened, &a.Updated, &a.Resolved, &a.AckAt); e != nil {
			fail(w, 500, "invalid alert")
			return
		}
		out = append(out, a)
	}
	if rows.Err() != nil {
		fail(w, 503, "alerts unavailable")
		return
	}
	j(w, 200, out)
}
func (h *Hub) ackAlert(w http.ResponseWriter, r *http.Request) {
	_, s, ok := h.session(r)
	if !ok || s.Role != "admin" {
		fail(w, 403, "admin required")
		return
	}
	id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if e != nil || id <= 0 {
		fail(w, 400, "invalid alert")
		return
	}
	tx, e := h.db.Begin()
	if e != nil {
		fail(w, 503, "storage unavailable")
		return
	}
	defer tx.Rollback()
	var node string
	var ack *int64
	e = tx.QueryRow("SELECT node,ack_at FROM alerts WHERE id=? AND resolved IS NULL", id).Scan(&node, &ack)
	if e == sql.ErrNoRows {
		fail(w, 404, "active alert not found")
		return
	}
	if e != nil {
		fail(w, 503, "storage unavailable")
		return
	}
	now := time.Now().UnixMilli()
	if ack == nil {
		if _, e = tx.Exec("UPDATE alerts SET ack_at=? WHERE id=?", now, id); e != nil {
			fail(w, 503, "storage unavailable")
			return
		}
		if _, e = tx.Exec("INSERT INTO events(at,actor,kind,node) VALUES(?,?,?,?)", now, s.Role, "alert acknowledged", node); e != nil {
			fail(w, 503, "storage unavailable")
			return
		}
	}
	if e = tx.Commit(); e != nil {
		fail(w, 503, "storage unavailable")
		return
	}
	j(w, 200, map[string]bool{"ok": true})
}
