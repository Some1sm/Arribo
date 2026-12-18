package main

// Live write ingestion paths (vehicle snapshots, delay logs, stop visits, GPS
// gaps), stop distance lookup, and recent vehicle trail query.

import (
	"errors"
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
)

func finiteOr(v any, def any) any {
	if n := jsNumber(v); isFinite(n) {
		return n
	}
	return def
}

func (h *HistoryDB) recordVehicleSnapshot(snap *Obj) {
	if snap == nil || !truthy(snap.Get("vehicleId")) {
		return
	}
	if !h.ensureOpen() {
		return
	}
	ts := snap.Get("timestamp")
	if !truthy(ts) {
		ts = float64(nowMs())
	}
	rt := 0.0
	if snap.Get("isRealTime") != false {
		rt = 1
	}
	agencyID, mode := rowAgency(snap)
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if h.conn == nil {
		return
	}
	if _, err := h.run(`
          INSERT INTO vehicle_snapshots
          (vehicle_id, line_id, line_code, agency, lat, lon, speed_kmh, bearing, delay_mins, is_realtime, status, timestamp, agency_id, mode)
          VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
        `,
		jsString(snap.Get("vehicleId")),
		jsString(or(snap.Get("lineId"), "")),
		jsUpper(jsString(or(snap.Get("lineCode"), ""))),
		jsString(or(snap.Get("agency"), "Transit")),
		finiteOr(snap.Get("lat"), 0.0),
		finiteOr(snap.Get("lon"), 0.0),
		finiteOr(snap.Get("speedKmh"), nil),
		finiteOr(snap.Get("bearing"), 0.0),
		finiteOr(snap.Get("delayMins"), nil),
		rt,
		jsString(or(snap.Get("status"), "active")),
		bindNumberish(ts),
		agencyID, mode,
	); err != nil {
		h.logWriteErr("recordSnapshot", err)
	}
}

// rowAgency is the operator and transport mode a history row is stored
// under: the record's agencyId / mode when the caller gives them, else
// Mataró's urban bus, which every caller is today.
func rowAgency(o *Obj) (string, string) {
	return jsString(or(o.Get("agencyId"), "mataro")), jsString(or(o.Get("mode"), "bus"))
}

// bindNumberish binds a value the way the source passes it straight through
// (a number, or whatever the caller put there).
func bindNumberish(v any) any {
	switch x := v.(type) {
	case float64, string, nil:
		return x
	case bool:
		return v // refused by bindArgs, like node:sqlite
	}
	return v
}

func (h *HistoryDB) stopCoordsMap() map[string][2]float64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopCoordsLoaded {
		return h.stopCoords
	}
	b, err := os.ReadFile(filepath.Join(appRoot, "data", "cities", "mataro", "mataro_paradas.json"))
	if err != nil {
		return map[string][2]float64{}
	}
	coords := map[string][2]float64{}
	raw := parseJSONValue(b)
	var list []any
	if a, ok := raw.([]any); ok {
		list = a
	} else if o, ok := raw.(*Obj); ok {
		list, _ = or(o.Get("message"), []any{}).([]any)
	}
	for _, x := range list {
		p, _ := x.(*Obj)
		if p == nil {
			continue
		}
		name, ok := p.Get("name").(string)
		lat, ok1 := p.Get("latitude").(float64)
		lon, ok2 := p.Get("longitude").(float64)
		if !ok || name == "" || !ok1 || !ok2 || !isFinite(lat) || !isFinite(lon) {
			continue
		}
		clean := jsLower(jsTrim(strings.SplitN(name, " - ", 2)[0]))
		coords[clean] = [2]float64{lat, lon}
	}
	h.stopCoords = coords
	h.stopCoordsLoaded = true
	return h.stopCoords
}

func (h *HistoryDB) stopDistance(a, b string) any {
	if a == "" || b == "" {
		return nil
	}
	if jsLower(a) == jsLower(b) {
		return 0.0
	}
	m := h.stopCoordsMap()
	pa, okA := m[jsLower(jsTrim(strings.SplitN(a, " - ", 2)[0]))]
	pb, okB := m[jsLower(jsTrim(strings.SplitN(b, " - ", 2)[0]))]
	if !okA || !okB {
		return nil
	}
	return distM(pa[0], pa[1], pb[0], pb[1])
}

func (h *HistoryDB) recordDelayLog(e *Obj) {
	if e == nil || !truthy(e.Get("lineCode")) {
		return
	}
	if !h.ensureOpen() {
		return
	}
	delay := jsNumber(e.Get("delayMins"))
	if !isFinite(delay) || delay <= -15 || delay > 300 {
		return
	}
	rt, delayed := 0.0, 0.0
	if truthy(e.Get("isRealTime")) {
		rt = 1
	}
	if delay > 3 {
		delayed = 1
	}
	ts := e.Get("timestamp")
	if !truthy(ts) {
		ts = float64(nowMs())
	}
	agencyID, mode := rowAgency(e)
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if h.conn == nil {
		return
	}
	if _, err := h.run(`
          INSERT INTO delay_logs
          (vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, scheduled_time, actual_time, is_realtime, is_delayed, timestamp, direction, times_source, observed_at, agency_id, mode)
          VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
        `,
		jsString(or(e.Get("vehicleId"), "")),
		jsUpper(jsString(or(e.Get("lineId"), ""))),
		jsUpper(jsString(or(e.Get("lineCode"), ""))),
		jsString(or(e.Get("agency"), "Transit")),
		jsString(or(e.Get("stopId"), "")),
		jsString(or(e.Get("stopName"), "")),
		delay,
		jsString(or(e.Get("scheduledTime"), "")),
		jsString(or(e.Get("actualTime"), "")),
		rt, delayed,
		bindNumberish(ts),
		jsString(or(e.Get("direction"), "")),
		jsString(or(e.Get("timesSource"), "")),
		finiteOr(e.Get("observedAt"), nil),
		agencyID, mode,
	); err != nil {
		h.logWriteErr("recordDelayLog", err)
	}
}

func (h *HistoryDB) recordStopVisit(v *Obj) {
	if v == nil || !truthy(v.Get("lineCode")) || !truthy(v.Get("vehicleId")) || !truthy(v.Get("stopName")) {
		return
	}
	if !h.ensureOpen() {
		return
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	_ = h.recordStopVisitLocked(v)
}

func (h *HistoryDB) recordStopVisitLocked(v *Obj) error {
	if v == nil || !truthy(v.Get("lineCode")) || !truthy(v.Get("vehicleId")) || !truthy(v.Get("stopName")) {
		return nil
	}
	if h.conn == nil {
		return errors.New("database unavailable")
	}
	delay := jsNumber(v.Get("delayMins"))
	if !isFinite(delay) || delay <= -15 || delay > 300 {
		return nil
	}
	now := float64(nowMs())
	dir := ""
	if !v.IsUndef("direction") {
		dir = jsString(v.Get("direction"))
	}
	rt := 0.0
	if v.Get("isRealTime") != false {
		rt = 1
	}
	var measured any
	if m := v.Get("measuredDelayMins"); !isNullish(m) {
		measured = jsNumber(m)
	}
	var agrees any
	if a, ok := v.Get("tripAgrees").(float64); ok && (a == 1 || a == 0) {
		agrees = a
	}
	agencyID, mode := rowAgency(v)
	if _, err := h.run(`
          INSERT INTO stop_visits
          (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, scheduled_time, actual_time, times_source, is_realtime, measured_delay_mins, source, measured_method, trip_agrees, agency_id, mode)
          VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
        `,
		jsString(or(v.Get("vehicleId"), "")),
		jsUpper(jsString(or(v.Get("lineCode"), ""))),
		dir,
		jsString(or(v.Get("stopName"), "")),
		jsNumber(or(v.Get("firstTs"), or(v.Get("lastTs"), now))),
		jsNumber(or(v.Get("lastTs"), now)),
		delay,
		jsNumber(or(v.Get("sampleCount"), 1.0)),
		jsString(or(v.Get("scheduledTime"), "")),
		jsString(or(v.Get("actualTime"), "")),
		jsString(or(v.Get("timesSource"), "")),
		rt,
		measured,
		jsString(or(v.Get("source"), "live")),
		jsString(or(v.Get("measuredMethod"), "")),
		agrees,
		agencyID, mode,
	); err != nil {
		h.logWriteErr("recordStopVisit", err)
		return err
	}
	return nil
}

func (h *HistoryDB) recordGpsGap(g *Obj) {
	if g == nil || !truthy(g.Get("vehicleId")) {
		return
	}
	if !h.ensureOpen() {
		return
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	h.recordGpsGapLocked(g)
}

func (h *HistoryDB) recordGpsGapLocked(g *Obj) {
	if g == nil || !truthy(g.Get("vehicleId")) {
		return
	}
	if h.conn == nil {
		return
	}
	b2f := func(v any) float64 {
		if truthy(v) {
			return 1
		}
		return 0
	}
	gap := jsNumber(g.Get("gapSec"))
	if math.IsNaN(gap) || gap == 0 {
		gap = 0
	}
	agencyID, mode := rowAgency(g)
	if _, err := h.run(`
          INSERT INTO gps_gaps
          (vehicle_id, line_code, direction, lost_ts, regained_ts, gap_sec, lost_lat, lost_lon, regained_lat, regained_lon, stop_name, at_terminal, feed_wide, agency_id, mode)
          VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
        `,
		jsString(g.Get("vehicleId")),
		jsUpper(jsString(or(g.Get("lineCode"), ""))),
		jsString(or(g.Get("direction"), "")),
		jsNumber(g.Get("lostTs")),
		jsNumber(g.Get("regainedTs")),
		jsRound(gap),
		jsNumber(g.Get("lostLat")),
		jsNumber(g.Get("lostLon")),
		jsNumber(g.Get("regainedLat")),
		jsNumber(g.Get("regainedLon")),
		jsString(or(g.Get("stopName"), "")),
		b2f(g.Get("atTerminal")),
		b2f(g.Get("feedWide")),
		agencyID, mode,
	); err != nil {
		h.logWriteErr("recordGpsGap", err)
	}
}

func (h *HistoryDB) getVehicleTrail(vehicleID any, minutesBack float64) []any {
	if !h.ensureOpen() {
		return []any{}
	}
	cutoff := float64(nowMs()) - minutesBack*60*1000
	rows, err := h.all(`
        SELECT lat, lon, speed_kmh as speedKmh, bearing, delay_mins as delayMins, timestamp
        FROM vehicle_snapshots
        WHERE vehicle_id = ? AND timestamp >= ?
        ORDER BY timestamp ASC
        LIMIT 100
      `, jsString(vehicleID), cutoff)
	if err != nil {
		log.Printf("[HistoryDB] getVehicleTrail error: %s", err.Error())
		return []any{}
	}
	return objsToAny(rows)
}
