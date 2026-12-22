package main

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
)

const minuteMs int64 = 60000
const hourMs int64 = 3600000
const day = 24 * time.Hour

// Raw samples and both aggregate levels are committed together. Separate sums and
// non-null counts preserve weighted averages when aggregating minute/hour buckets.
const rollupSchema = `
 CREATE TABLE IF NOT EXISTS history_meta(id INTEGER PRIMARY KEY CHECK(id=1),version INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS node_latest(node TEXT PRIMARY KEY,instance TEXT NOT NULL,seq INTEGER NOT NULL,at INTEGER NOT NULL,received INTEGER NOT NULL,body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS metric_rollups(
 node TEXT NOT NULL,step INTEGER NOT NULL,bucket INTEGER NOT NULL,samples INTEGER NOT NULL,
 cpu_sum REAL NOT NULL,cpu_n INTEGER NOT NULL,ram_sum REAL NOT NULL,ram_n INTEGER NOT NULL,
 rx_sum REAL NOT NULL,rx_n INTEGER NOT NULL,tx_sum REAL NOT NULL,tx_n INTEGER NOT NULL,
 temp_sum REAL NOT NULL DEFAULT 0,temp_n INTEGER NOT NULL DEFAULT 0,
 freq_sum REAL NOT NULL DEFAULT 0,freq_n INTEGER NOT NULL DEFAULT 0,
 read_sum REAL NOT NULL DEFAULT 0,read_n INTEGER NOT NULL DEFAULT 0,
 write_sum REAL NOT NULL DEFAULT 0,write_n INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(node,step,bucket)) WITHOUT ROWID;`

const rollupSelect = `INSERT INTO metric_rollups(node,step,bucket,samples,cpu_sum,cpu_n,ram_sum,ram_n,rx_sum,rx_n,tx_sum,tx_n,temp_sum,temp_n,freq_sum,freq_n,read_sum,read_n,write_sum,write_n)
 SELECT node,?,(at / ?) * ? AS bucket,COUNT(*),
 COALESCE(SUM(json_extract(CAST(body AS TEXT),'$.cpu')),0),COUNT(json_extract(CAST(body AS TEXT),'$.cpu')),
 COALESCE(SUM(100.0*json_extract(CAST(body AS TEXT),'$.ram_used')/NULLIF(json_extract(CAST(body AS TEXT),'$.ram_total'),0)),0),
 COUNT(100.0*json_extract(CAST(body AS TEXT),'$.ram_used')/NULLIF(json_extract(CAST(body AS TEXT),'$.ram_total'),0)),
 COALESCE(SUM(json_extract(CAST(body AS TEXT),'$.rx')),0),COUNT(json_extract(CAST(body AS TEXT),'$.rx')),
 COALESCE(SUM(json_extract(CAST(body AS TEXT),'$.tx')),0),COUNT(json_extract(CAST(body AS TEXT),'$.tx')),
 COALESCE(SUM(json_extract(CAST(body AS TEXT),'$.temp')),0),COUNT(json_extract(CAST(body AS TEXT),'$.temp')),
 COALESCE(SUM(json_extract(CAST(body AS TEXT),'$.cpu_freq_hz')),0),COUNT(json_extract(CAST(body AS TEXT),'$.cpu_freq_hz')),
 COALESCE(SUM(json_extract(CAST(body AS TEXT),'$.disk_read_bps')),0),COUNT(json_extract(CAST(body AS TEXT),'$.disk_read_bps')),
 COALESCE(SUM(json_extract(CAST(body AS TEXT),'$.disk_write_bps')),0),COUNT(json_extract(CAST(body AS TEXT),'$.disk_write_bps'))
 FROM samples WHERE `
const rollupGroup = ` GROUP BY node,bucket
 ON CONFLICT(node,step,bucket) DO UPDATE SET
 samples=samples+excluded.samples,cpu_sum=cpu_sum+excluded.cpu_sum,cpu_n=cpu_n+excluded.cpu_n,
 ram_sum=ram_sum+excluded.ram_sum,ram_n=ram_n+excluded.ram_n,
 rx_sum=rx_sum+excluded.rx_sum,rx_n=rx_n+excluded.rx_n,tx_sum=tx_sum+excluded.tx_sum,tx_n=tx_n+excluded.tx_n,
 temp_sum=temp_sum+excluded.temp_sum,temp_n=temp_n+excluded.temp_n,
 freq_sum=freq_sum+excluded.freq_sum,freq_n=freq_n+excluded.freq_n,
 read_sum=read_sum+excluded.read_sum,read_n=read_n+excluded.read_n,
 write_sum=write_sum+excluded.write_sum,write_n=write_n+excluded.write_n`

func (h *Hub) initHistory() error {
	tx, e := h.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec(rollupSchema); e != nil {
		return e
	}
	var version int
	e = tx.QueryRow("SELECT version FROM history_meta WHERE id=1").Scan(&version)
	if e == nil {
		if version == 1 {
			// A rollback to a v1 binary can retain the additive columns.
			// Probe their presence before altering the table again.
			for _, statement := range []string{
				"ALTER TABLE metric_rollups ADD COLUMN temp_sum REAL NOT NULL DEFAULT 0",
				"ALTER TABLE metric_rollups ADD COLUMN temp_n INTEGER NOT NULL DEFAULT 0",
				"ALTER TABLE metric_rollups ADD COLUMN freq_sum REAL NOT NULL DEFAULT 0",
				"ALTER TABLE metric_rollups ADD COLUMN freq_n INTEGER NOT NULL DEFAULT 0",
				"ALTER TABLE metric_rollups ADD COLUMN read_sum REAL NOT NULL DEFAULT 0",
				"ALTER TABLE metric_rollups ADD COLUMN read_n INTEGER NOT NULL DEFAULT 0",
				"ALTER TABLE metric_rollups ADD COLUMN write_sum REAL NOT NULL DEFAULT 0",
				"ALTER TABLE metric_rollups ADD COLUMN write_n INTEGER NOT NULL DEFAULT 0",
			} {
				column := strings.Fields(statement)[5]
				var present int
				if e = tx.QueryRow("SELECT COUNT(*) FROM pragma_table_info('metric_rollups') WHERE name=?", column).Scan(&present); e != nil {
					return e
				}
				if present == 0 {
					if _, e = tx.Exec(statement); e != nil {
						return e
					}
				}
			}
			// Populate only new metrics from retained raw data, preserving existing rollup counts.
			for _, step := range []int64{minuteMs, hourMs} {
				if _, e = tx.Exec(rollupSelect+"1=1"+` GROUP BY node,bucket
 ON CONFLICT(node,step,bucket) DO UPDATE SET
 temp_sum=excluded.temp_sum,temp_n=excluded.temp_n,
 freq_sum=excluded.freq_sum,freq_n=excluded.freq_n,
 read_sum=excluded.read_sum,read_n=excluded.read_n,
 write_sum=excluded.write_sum,write_n=excluded.write_n`, step, step, step); e != nil {
					return e
				}
			}
			if _, e = tx.Exec("UPDATE history_meta SET version=2 WHERE id=1"); e != nil {
				return e
			}
		} else if version != 2 {
			return errors.New("unsupported history schema")
		}
		return tx.Commit()
	}
	if e != sql.ErrNoRows {
		return e
	}
	var count int
	if e = tx.QueryRow("SELECT COUNT(*) FROM metric_rollups").Scan(&count); e != nil {
		return e
	}
	if count != 0 {
		return errors.New("unversioned rollup data")
	}
	// One-time migration of any pre-existing raw telemetry. Never re-add it on restart.
	for _, step := range []int64{minuteMs, hourMs} {
		if _, e = tx.Exec(rollupSelect+"1=1"+rollupGroup, step, step, step); e != nil {
			return e
		}
	}
	if _, e = tx.Exec(`INSERT INTO node_latest(node,instance,seq,at,received,body)
 SELECT node,instance,seq,at,received,body FROM (
 SELECT *,ROW_NUMBER() OVER(PARTITION BY node ORDER BY at DESC,received DESC,instance DESC,seq DESC) AS rn FROM samples
 ) WHERE rn=1`); e != nil {
		return e
	}
	if _, e = tx.Exec("INSERT INTO history_meta(id,version) VALUES(1,2)"); e != nil {
		return e
	}
	return tx.Commit()
}

func recordHistory(tx *sql.Tx, node, instance string, seq uint64) error {
	for _, step := range []int64{minuteMs, hourMs} {
		if _, e := tx.Exec(rollupSelect+"node=? AND instance=? AND seq=?"+rollupGroup, step, step, step, node, instance, seq); e != nil {
			return e
		}
	}
	_, e := tx.Exec(`INSERT INTO node_latest(node,instance,seq,at,received,body)
 SELECT node,instance,seq,at,received,body FROM samples WHERE node=? AND instance=? AND seq=?
 ON CONFLICT(node) DO UPDATE SET instance=excluded.instance,seq=excluded.seq,at=excluded.at,received=excluded.received,body=excluded.body
 WHERE excluded.at>node_latest.at`, node, instance, seq)
	return e
}

func (h *Hub) pruneHistory(now time.Time) error {
	tx, e := h.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("DELETE FROM samples WHERE at<?", now.Add(-7*day).UnixMilli()); e != nil {
		return e
	}
	if _, e = tx.Exec("DELETE FROM metric_rollups WHERE (step=? AND bucket<?) OR (step=? AND bucket<?)", minuteMs, now.Add(-90*day).UnixMilli()/minuteMs*minuteMs, hourMs, now.Add(-365*day).UnixMilli()/hourMs*hourMs); e != nil {
		return e
	}
	if _, e = tx.Exec("DELETE FROM alerts WHERE resolved IS NOT NULL AND resolved<?", now.Add(-365*day).UnixMilli()); e != nil {
		return e
	}
	// node_latest is intentionally retained, so a long-offline node stays offline rather than 'never seen'.
	return tx.Commit()
}

type HistoryPoint struct {
	At           int64    `json:"at"`
	CPU          *float64 `json:"cpu"`
	RAM          *float64 `json:"ram"`
	RX           *float64 `json:"rx"`
	TX           *float64 `json:"tx"`
	Count        int      `json:"count"`
	Temp         *float64 `json:"temp"`
	CPUFreqHz    *float64 `json:"cpu_freq_hz"`
	DiskReadBps  *float64 `json:"disk_read_bps"`
	DiskWriteBps *float64 `json:"disk_write_bps"`
}

func (h *Hub) history(w http.ResponseWriter, r *http.Request) {
	node := r.PathValue("id")
	if _, ok := h.registeredNode(node); !ok {
		fail(w, 404, "node not found")
		return
	}
	dur, step, source := time.Hour, int64(5000), int64(0)
	switch r.URL.Query().Get("range") {
	case "", "1h":
	case "24h":
		dur, step, source = day, minuteMs, minuteMs
	case "7d":
		dur, step, source = 7*day, 10*minuteMs, minuteMs
	case "30d":
		dur, step, source = 30*day, hourMs, minuteMs
	case "90d":
		dur, step, source = 90*day, 2*hourMs, hourMs
	case "1y":
		dur, step, source = 365*day, 24*hourMs, hourMs
	default:
		fail(w, 400, "invalid range")
		return
	}
	end := time.Now().UnixMilli()
	start := (end - dur.Milliseconds()) / step * step
	var rows *sql.Rows
	var e error
	if source == 0 {
		rows, e = h.db.Query(`SELECT (at / ?) * ? AS bucket,
 AVG(json_extract(CAST(body AS TEXT),'$.cpu')),
 AVG(100.0*json_extract(CAST(body AS TEXT),'$.ram_used')/NULLIF(json_extract(CAST(body AS TEXT),'$.ram_total'),0)),
 AVG(json_extract(CAST(body AS TEXT),'$.rx')),AVG(json_extract(CAST(body AS TEXT),'$.tx')),COUNT(*),
 AVG(json_extract(CAST(body AS TEXT),'$.temp')),AVG(json_extract(CAST(body AS TEXT),'$.cpu_freq_hz')),
 AVG(json_extract(CAST(body AS TEXT),'$.disk_read_bps')),AVG(json_extract(CAST(body AS TEXT),'$.disk_write_bps'))
 FROM samples WHERE node=? AND at>=? AND at<=? GROUP BY bucket ORDER BY bucket`, step, step, node, start, end)
	} else {
		rows, e = h.db.Query(`SELECT (bucket / ?) * ? AS display_bucket,
 SUM(cpu_sum)/NULLIF(SUM(cpu_n),0),SUM(ram_sum)/NULLIF(SUM(ram_n),0),
 SUM(rx_sum)/NULLIF(SUM(rx_n),0),SUM(tx_sum)/NULLIF(SUM(tx_n),0),SUM(samples),
 SUM(temp_sum)/NULLIF(SUM(temp_n),0),SUM(freq_sum)/NULLIF(SUM(freq_n),0),
 SUM(read_sum)/NULLIF(SUM(read_n),0),SUM(write_sum)/NULLIF(SUM(write_n),0)
 FROM metric_rollups WHERE node=? AND step=? AND bucket>=? AND bucket<=? GROUP BY display_bucket ORDER BY display_bucket`, step, step, node, source, start, end)
	}
	if e != nil {
		fail(w, 503, "history unavailable")
		return
	}
	defer rows.Close()
	out := []HistoryPoint{}
	for rows.Next() {
		var p HistoryPoint
		if e = rows.Scan(&p.At, &p.CPU, &p.RAM, &p.RX, &p.TX, &p.Count, &p.Temp, &p.CPUFreqHz, &p.DiskReadBps, &p.DiskWriteBps); e != nil {
			fail(w, 500, "invalid history")
			return
		}
		out = append(out, p)
	}
	if rows.Err() != nil {
		fail(w, 503, "history unavailable")
		return
	}
	j(w, 200, map[string]any{"start": start, "end": end, "step": step, "points": out})
}
