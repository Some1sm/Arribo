package main

// What the saved positions say about one delay.

import (
	"context"
)

func (h *HistoryDB) signalEvidenceCtx(ctx context.Context, vehicleID, fromTs, toTs any) *Obj {
	rdb, err := h.readPool()
	if err != nil {
		return O("signal", "unknown", "gaps", []any{}, "snapshots", 0.0, "fromTs", fromTs, "toTs", toTs)
	}
	stmtCtx, cancel := deriveStmtContext(ctx, h.readContext(), historyDBQueryTimeout)
	defer cancel()
	return signalEvidenceOn(stmtCtx, rdb, vehicleID, fromTs, toTs)
}

func signalEvidenceOn(ctx context.Context, qr sqlQueryer, vehicleID, fromTs, toTs any) *Obj {
	empty := O("signal", "unknown", "gaps", []any{}, "snapshots", 0.0, "fromTs", fromTs, "toTs", toTs)
	f, t := jsNumber(fromTs), jsNumber(toTs)
	if !truthy(vehicleID) || !isFinite(f) || !isFinite(t) || t < f {
		return empty
	}
	rows, err := rowsOn(ctx, qr, `
        SELECT lost_ts AS lostTs, regained_ts AS regainedTs, gap_sec AS gapSec, stop_name AS stopName,
               at_terminal AS atTerminal, feed_wide AS feedWide
        FROM gps_gaps
        WHERE vehicle_id = ? AND lost_ts >= ? AND lost_ts <= ? AND regained_ts >= ?`+mataroAgencySQL+`
        ORDER BY lost_ts ASC
        LIMIT 5
      `, -1, jsString(vehicleID), (f-signalMarginMs)-gapMaxMs, t+signalMarginMs, f-signalMarginMs)
	if err != nil {
		return empty
	}
	gaps := make([]any, len(rows))
	lost, stalled, terminal := false, false, false
	for i, g := range rows {
		at, fw := truthy(g.Get("atTerminal")), truthy(g.Get("feedWide"))
		gaps[i] = g.Clone().Set("atTerminal", at).Set("feedWide", fw)
		if !fw && !at {
			lost = true
		}
		if fw {
			stalled = true
		}
		if at {
			terminal = true
		}
	}
	sn, err := getOn(ctx, qr, "SELECT COUNT(*) AS c FROM vehicle_snapshots WHERE vehicle_id = ? AND is_realtime = 1 AND timestamp >= ? AND timestamp <= ?", jsString(vehicleID), f, t)
	if err != nil || sn == nil {
		return empty
	}
	snapshots := sn.Get("c")
	signal := "unknown"
	switch {
	case lost:
		signal = "lost"
	case stalled:
		signal = "feed_stalled"
	case terminal:
		signal = "terminal"
	case jsNumber(snapshots) >= 2:
		signal = "kept"
	}
	return O("signal", signal, "gaps", gaps, "snapshots", snapshots, "fromTs", fromTs, "toTs", toTs)
}

func (h *HistoryDB) snapshotTrailCtx(ctx context.Context, vehicleID any, from, to float64) []*Obj {
	rdb, err := h.readPool()
	if err != nil {
		return []*Obj{}
	}
	stmtCtx, cancel := deriveStmtContext(ctx, h.readContext(), historyDBQueryTimeout)
	defer cancel()
	return snapshotTrailOn(stmtCtx, rdb, vehicleID, from, to)
}

func snapshotTrailOn(ctx context.Context, qr sqlQueryer, vehicleID any, from, to float64) []*Obj {
	rows, err := rowsOn(ctx, qr, `SELECT lat, lon, speed_kmh as speedKmh, delay_mins as delayMins, timestamp FROM vehicle_snapshots WHERE vehicle_id = ? AND timestamp >= ? AND timestamp <= ? ORDER BY timestamp ASC LIMIT 50`,
		-1, jsString(vehicleID), from, to)
	if err != nil {
		return []*Obj{}
	}
	return rows
}
