package main

import (
	"database/sql"
	"encoding/json"
	"github.com/rfmoscowsind/ARM-Cluster/internal/protocol"
	"path/filepath"
	"testing"
	"time"
)

func insertHistorical(t *testing.T, h *Hub, s protocol.Sample) {
	t.Helper()
	tx, e := h.db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	b, e := json.Marshal(s)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = tx.Exec("INSERT INTO samples VALUES(?,?,?,?,?,?)", s.Node, s.Instance, s.Seq, s.At, s.At, b); e != nil {
		t.Fatal(e)
	}
	if e = recordHistory(tx, s.Node, s.Instance, s.Seq); e != nil {
		t.Fatal(e)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
}
func TestRollupsRetentionAndRestore(t *testing.T) {
	h := testHub(t)
	now := time.Now()
	cpu := 40.0
	s := protocol.Sample{Node: "node1", Instance: "00112233445566778899aabbccddeeff", Seq: 1, At: now.Add(-8 * day).UnixMilli(), Cores: 4, RAMTotal: 1024, RAMUsed: 256, CPU: &cpu}
	insertHistorical(t, h, s)
	s.Seq = 2
	s.At += 1000
	s.CPU = nil
	s.RAMUsed = 768
	insertHistorical(t, h, s)
	s.Seq = 3
	s.At = now.Add(-100 * day).UnixMilli()
	s.RAMUsed = 512
	insertHistorical(t, h, s)
	s.Node = "node2"
	s.Seq = 1
	s.At = now.Add(-366 * day).UnixMilli()
	insertHistorical(t, h, s)
	if e := h.pruneHistory(now); e != nil {
		t.Fatal(e)
	}
	var raw, latest, minute, hour int
	if e := h.db.QueryRow("SELECT COUNT(*) FROM samples").Scan(&raw); e != nil || raw != 0 {
		t.Fatal("raw retention", raw, e)
	}
	if e := h.db.QueryRow("SELECT COUNT(*) FROM node_latest").Scan(&latest); e != nil || latest != 2 {
		t.Fatal("latest retention", latest, e)
	}
	if e := h.db.QueryRow("SELECT COALESCE(SUM(samples),0) FROM metric_rollups WHERE step=?", minuteMs).Scan(&minute); e != nil || minute != 2 {
		t.Fatal("minute retention", minute, e)
	}
	if e := h.db.QueryRow("SELECT COALESCE(SUM(samples),0) FROM metric_rollups WHERE step=?", hourMs).Scan(&hour); e != nil || hour != 3 {
		t.Fatal("hour retention", hour, e)
	}
	var ram, avgCPU float64
	var cpuCount int
	if e := h.db.QueryRow("SELECT SUM(ram_sum)/SUM(ram_n),SUM(cpu_sum)/SUM(cpu_n),SUM(cpu_n) FROM metric_rollups WHERE node='node1' AND step=?", minuteMs).Scan(&ram, &avgCPU, &cpuCount); e != nil || ram != 50 || avgCPU != 40 || cpuCount != 1 {
		t.Fatal("weighted/null average", ram, avgCPU, cpuCount, e)
	}
	// Backup from an active WAL database into a disposable path; open the restored image separately.
	dst := filepath.Join(t.TempDir(), "restored.db")
	if _, e := h.db.Exec("VACUUM INTO ?", dst); e != nil {
		t.Fatal(e)
	}
	restore, e := sql.Open("sqlite", dst)
	if e != nil {
		t.Fatal(e)
	}
	defer restore.Close()
	var integrity string
	var rows int
	if e = restore.QueryRow("PRAGMA integrity_check").Scan(&integrity); e != nil || integrity != "ok" {
		t.Fatal(integrity, e)
	}
	if e = restore.QueryRow("SELECT COALESCE(SUM(samples),0) FROM metric_rollups WHERE step=?", hourMs).Scan(&rows); e != nil || rows != 3 {
		t.Fatal("restored aggregates", rows, e)
	}
	if e = restore.QueryRow("SELECT COUNT(*) FROM node_latest").Scan(&rows); e != nil || rows != 2 {
		t.Fatal("restored latest", rows, e)
	}
}
func TestRollupMigrationIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec("CREATE TABLE samples(node TEXT NOT NULL,instance TEXT NOT NULL,seq INTEGER NOT NULL,at INTEGER NOT NULL,received INTEGER NOT NULL,body BLOB NOT NULL,PRIMARY KEY(node,instance,seq))")
	if e != nil {
		t.Fatal(e)
	}
	s := protocol.Sample{Node: "a", Instance: "00112233445566778899aabbccddeeff", Seq: 1, At: time.Now().UnixMilli(), Cores: 4, RAMTotal: 100, RAMUsed: 25}
	body, _ := json.Marshal(s)
	if _, e = db.Exec("INSERT INTO samples VALUES(?,?,?,?,?,?)", s.Node, s.Instance, s.Seq, s.At, s.At, body); e != nil {
		t.Fatal(e)
	}
	db.Close()
	cfg := Config{Origin: "https://lab.example", AdminHash: digest("synthetic-admin"), DB: path, Nodes: []Node{{ID: "a", Name: "A", Address: "192.168.0.2", TokenHash: digest("synthetic-agent")}}}
	for i := 0; i < 2; i++ {
		h, e := newHub(cfg)
		if e != nil {
			t.Fatal(e)
		}
		var n int
		if e = h.db.QueryRow("SELECT SUM(samples) FROM metric_rollups").Scan(&n); e != nil || n != 2 {
			h.db.Close()
			t.Fatal("migration double counted", n, e)
		}
		h.db.Close()
	}
}
func TestRollupAtomicDuplicate(t *testing.T) {
	h := testHub(t)
	s := protocol.Sample{Node: "node1", Instance: "00112233445566778899aabbccddeeff", Seq: 1, At: time.Now().UnixMilli(), Cores: 4, RAMTotal: 100}
	for i := 0; i < 2; i++ {
		if w := request(h, "POST", "/api/v1/telemetry", s, "synthetic-agent", nil, ""); w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	var total int
	if e := h.db.QueryRow("SELECT SUM(samples) FROM metric_rollups").Scan(&total); e != nil || total != 2 {
		t.Fatal("duplicate affected rollup", total, e)
	}
}

func TestRollupSchemaV1MigrationAddsHardwareColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-v1.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		CREATE TABLE history_meta(id INTEGER PRIMARY KEY CHECK(id=1),version INTEGER NOT NULL);
		INSERT INTO history_meta(id,version) VALUES(1,1);
		CREATE TABLE metric_rollups(
			node TEXT NOT NULL,step INTEGER NOT NULL,bucket INTEGER NOT NULL,samples INTEGER NOT NULL,
			cpu_sum REAL NOT NULL,cpu_n INTEGER NOT NULL,ram_sum REAL NOT NULL,ram_n INTEGER NOT NULL,
			rx_sum REAL NOT NULL,rx_n INTEGER NOT NULL,tx_sum REAL NOT NULL,tx_n INTEGER NOT NULL,
			PRIMARY KEY(node,step,bucket)) WITHOUT ROWID;
		INSERT INTO metric_rollups VALUES('node1',60000,120000,1,20,1,50,1,8,1,4,1);
		INSERT INTO metric_rollups VALUES('node1',3600000,0,1,20,1,50,1,8,1,4,1);
		CREATE TABLE samples(node TEXT NOT NULL,instance TEXT NOT NULL,seq INTEGER NOT NULL,at INTEGER NOT NULL,received INTEGER NOT NULL,body BLOB NOT NULL,PRIMARY KEY(node,instance,seq));
		INSERT INTO samples VALUES('node1','00112233445566778899aabbccddeeff',1,120000,120000,'{"node":"node1","at":120000,"cpu":20,"ram_total":100,"ram_used":50,"rx":8,"tx":4,"temp":48,"cpu_freq_hz":1512000000,"disk_read_bps":0,"disk_write_bps":512}');`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	cfg := Config{Origin: "https://lab.example", AdminHash: digest("synthetic-admin"), DB: path,
		Nodes: []Node{{ID: "node1", Name: "Node 1", Address: "192.168.0.2", TokenHash: digest("synthetic-agent")}}}
	h, err := newHub(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer h.db.Close()
	var version int
	if err = h.db.QueryRow("SELECT version FROM history_meta WHERE id=1").Scan(&version); err != nil || version != 2 {
		t.Fatalf("history schema version=%d err=%v", version, err)
	}
	var samples, tempCount, writeCount int
	var cpuSum, tempSum, writeSum float64
	if err = h.db.QueryRow("SELECT samples,cpu_sum,temp_sum,temp_n,write_sum,write_n FROM metric_rollups WHERE node='node1' AND step=60000 AND bucket=120000").Scan(&samples, &cpuSum, &tempSum, &tempCount, &writeSum, &writeCount); err != nil || samples != 1 || cpuSum != 20 || tempSum != 48 || tempCount != 1 || writeSum != 512 || writeCount != 1 {
		t.Fatalf("migration changed existing counts or lost hardware data: %d %f %f %d %f %d %v", samples, cpuSum, tempSum, tempCount, writeSum, writeCount, err)
	}
	columns := map[string]bool{}
	rows, err := h.db.Query("PRAGMA table_info(metric_rollups)")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var defaultValue any
		if err = rows.Scan(&cid, &name, &typ, &notnull, &defaultValue, &pk); err != nil {
			t.Fatal(err)
		}
		columns[name] = true
	}
	for _, name := range []string{"temp_sum", "temp_n", "freq_sum", "freq_n", "read_sum", "read_n", "write_sum", "write_n"} {
		if !columns[name] {
			t.Fatalf("missing migrated column %s", name)
		}
	}
}

func TestHardwareHistoryPreservesZeroAndNull(t *testing.T) {
	h := testHub(t)
	now := time.Now().UnixMilli()/60000*60000 - 60000
	temp, read, zero := 48.0, 2048.0, 0.0
	freq := uint64(1512000000)
	s := protocol.Sample{Node: "node1", Instance: "00112233445566778899aabbccddeeff", Seq: 1, At: now, Cores: 4, RAMTotal: 1024, Temp: &temp, CPUFreqHz: &freq, DiskReadBps: &read, DiskWriteBps: &zero}
	insertHistorical(t, h, s)
	s.Seq, s.At = 2, now+5000
	s.Temp, s.CPUFreqHz, s.DiskReadBps, s.DiskWriteBps = nil, nil, nil, nil
	insertHistorical(t, h, s)
	var n, tn, wn int
	var ts, ws float64
	if err := h.db.QueryRow("SELECT samples,temp_n,temp_sum,write_n,write_sum FROM metric_rollups WHERE node=? AND step=? AND bucket=?", s.Node, minuteMs, now).Scan(&n, &tn, &ts, &wn, &ws); err != nil || n != 2 || tn != 1 || ts != 48 || wn != 1 || ws != 0 {
		t.Fatalf("hardware rollup: %d %d %f %d %f %v", n, tn, ts, wn, ws, err)
	}
}
