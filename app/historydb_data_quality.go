package main

import (
	"context"
	"database/sql"
	"math"
	"sort"
	"strings"
)

func emptyDataQuality() *Obj {
	return O("totalRawRows", 0.0, "distinctEpisodes", 0.0, "episodeGapMinutes", float64(episodeGapMs)/60000, "episodesNote", "",
		"rowsWithoutVehicleId", 0.0, "rowsWithoutProvenance", 0.0, "feedTailCap", "")
}

// episodeSpan is one maximal run of a key's samples whose consecutive gaps are
// all <= episodeGapMs. A key's spans are kept sorted and pairwise more than
// episodeGapMs apart, so their count is exactly what the former SQL
// (LAG(timestamp) OVER (PARTITION BY epKey ORDER BY timestamp), counting
// rows with no predecessor or a gap > episodeGapMs) returned, whatever order
// the incidents scan delivers rows in. Memory is O(episodes), not O(rows).
type episodeSpan struct {
	start float64
	end   float64
}

type delayDataQualityAcc struct {
	totalRawRows          int
	rowsWithoutVehicleId  int
	rowsWithoutProvenance int
	byKey                 map[string]*[]episodeSpan
	keyBuf                []byte
	lastSpans             *[]episodeSpan // of lastVehicle on lastLine (addDelay)
	lastVehicle           int64
	lastLine              sql.NullString
}

func (a *delayDataQualityAcc) add(lineCode, stopName, vehicleID sql.NullString, ts float64, scheduledTime, actualTime sql.NullString) {
	a.totalRawRows++
	if vehicleID.String == "" {
		a.rowsWithoutVehicleId++
	}
	if scheduledTime.String == "" || actualTime.String == "" {
		a.rowsWithoutProvenance++
	}
	spans := a.spansOf(lineCode, stopName, vehicleID)
	*spans = insertEpisodeSample(*spans, ts)
}

// addDelay is add for a row of eachDelay, whose neighbours usually belong to
// the same vehicle and line.
func (a *delayDataQualityAcc) addDelay(d *delayRow) {
	a.totalRawRows++
	if d.vehicleID == "" {
		a.rowsWithoutVehicleId++
	}
	if d.scheduled.empty() || d.actual.empty() {
		a.rowsWithoutProvenance++
	}
	k := d.kind
	if a.lastSpans == nil || d.vehicleID == "" || d.vehicle != a.lastVehicle || k.lineCode != a.lastLine {
		a.lastSpans = a.spansOf(k.lineCode, k.stopName, sql.NullString{String: d.vehicleID, Valid: true})
		a.lastVehicle, a.lastLine = d.vehicle, k.lineCode
	}
	*a.lastSpans = insertEpisodeSample(*a.lastSpans, d.ts)
}

func (a *delayDataQualityAcc) spansOf(lineCode, stopName, vehicleID sql.NullString) *[]episodeSpan {
	hasVeh := vehicleID.String != ""
	// Same epKey as the former SQL; built in a reused buffer so the map lookup
	// does not allocate per row (only a new key's first sample does).
	a.keyBuf = append(a.keyBuf[:0], lineCode.String...)
	if hasVeh {
		a.keyBuf = append(a.keyBuf, "|veh:"...)
		a.keyBuf = append(a.keyBuf, vehicleID.String...)
	} else {
		a.keyBuf = append(a.keyBuf, "|__novehicle__:"...)
		a.keyBuf = append(a.keyBuf, stopName.String...)
	}
	if a.byKey == nil {
		a.byKey = make(map[string]*[]episodeSpan)
	}
	spans := a.byKey[string(a.keyBuf)]
	if spans == nil {
		spans = new([]episodeSpan)
		a.byKey[string(a.keyBuf)] = spans
	}
	return spans
}

// insertEpisodeSample adds one timestamp to a key's sorted, gap-separated span
// list. The common ascending scan only touches the last span (O(1)); an
// out-of-order sample binary-searches its place and merges every neighbouring
// span it now bridges.
func insertEpisodeSample(spans []episodeSpan, ts float64) []episodeSpan {
	gap := float64(episodeGapMs)
	n := len(spans)
	if n == 0 || ts > spans[n-1].end {
		if n > 0 && ts-spans[n-1].end <= gap {
			spans[n-1].end = ts
			return spans
		}
		return append(spans, episodeSpan{start: ts, end: ts})
	}
	// First span whose end >= ts - gap: every earlier span is too far below.
	i := sort.Search(n, func(k int) bool { return spans[k].end >= ts-gap })
	// Spans i..j-1 start within ts + gap and therefore join ts.
	j := i
	for j < n && spans[j].start <= ts+gap {
		j++
	}
	if i == j {
		spans = append(spans, episodeSpan{})
		copy(spans[i+1:], spans[i:])
		spans[i] = episodeSpan{start: ts, end: ts}
		return spans
	}
	merged := episodeSpan{start: math.Min(spans[i].start, ts), end: math.Max(spans[j-1].end, ts)}
	spans[i] = merged
	return append(spans[:i+1], spans[j:]...)
}

func (a *delayDataQualityAcc) distinctEpisodes() int {
	total := 0
	for _, spans := range a.byKey {
		total += len(*spans)
	}
	return total
}

func (a *delayDataQualityAcc) build() *Obj {
	return O(
		"totalRawRows", float64(a.totalRawRows),
		"rowsWithoutVehicleId", float64(a.rowsWithoutVehicleId),
		"rowsWithoutProvenance", float64(a.rowsWithoutProvenance),
		"distinctEpisodes", float64(a.distinctEpisodes()),
		"episodeGapMinutes", float64(episodeGapMs)/60000,
		"episodesNote", "distinctEpisodes counts groups of consecutive samples that are ≤ 5 min apart, grouped by line+vehicle — the same key and the same boundary inspectDelayIncident uses, so this figure and the drill-down table agree. Rows with no stored vehicle_id (before the 2026-09-19 column existed) fall back to line+stop. It is NOT a count of delay causes.",
		"feedTailCap", "Delays ≥ 25 min appear to be the upstream SIRI feed tail cap, not real-world outliers",
	)
}

type hookedSQLQueryer struct {
	h  *HistoryDB
	qr sqlQueryer
}

func (q hookedSQLQueryer) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	q.h.fireQueryHooks(query)
	return q.qr.QueryContext(ctx, query, args...)
}

func (r *dbReader) delayDataQuality(hours, lineCode, minDelay any) *Obj {
	ctx, cancel := r.stmtContext()
	defer cancel()
	return delayDataQualityOn(ctx, hookedSQLQueryer{h: r.h, qr: r.conn}, hours, lineCode, minDelay)
}

func delayDataQualityOn(ctx context.Context, qr sqlQueryer, hours, lineCode, minDelay any) *Obj {
	res, err := func() (*Obj, error) {
		cutoff := float64(nowMs()) - math.Max(1, math.Min(720, orF(jsNumber(hours), 168)))*3600*1000
		minDelayNum := math.Max(1, orF(jsNumber(minDelay), 5))
		cleanCode := jsTrim(jsUpper(jsString(or(lineCode, ""))))
		isAll := cleanCode == "" || cleanCode == "ALL" || cleanCode == "TOTES"
		codeWithL := cleanCode
		if !strings.HasPrefix(cleanCode, "L") {
			codeWithL = "L" + cleanCode
		}
		codeWithoutL := reLeadingUpperL.ReplaceAllLiteralString(cleanCode, "")
		wh := "timestamp >= ? AND " + validDelaySQL + " AND delay_mins >= ?"
		wp := []any{cutoff, minDelayNum}
		if !isAll {
			wh += mataroAgencySQL + " AND line_code IN (?, ?)"
			wp = append(wp, codeWithL, codeWithoutL)
		}
		wh = appendMataroScope(wh, isAll)
		q := `SELECT line_code, stop_name, vehicle_id, timestamp, scheduled_time, actual_time FROM delay_logs WHERE ` + wh
		b, err := bindArgs(wp)
		if err != nil {
			return nil, err
		}
		stmtCtx, cancel := deriveStmtContext(ctx, nil, historyDBQueryTimeout)
		defer cancel()
		rows, err := qr.QueryContext(stmtCtx, q, b...)
		if err != nil {
			return nil, normalizeCtxErr(stmtCtx, err)
		}
		defer rows.Close()
		var (
			acc                                                      delayDataQualityAcc
			lineCodeNS, stopNameNS, vehNS, schedTimeNS, actualTimeNS sql.NullString
			tsVal                                                    numScan
		)
		for rows.Next() {
			if err := rows.Scan(&lineCodeNS, &stopNameNS, &vehNS, &tsVal, &schedTimeNS, &actualTimeNS); err != nil {
				return nil, normalizeCtxErr(stmtCtx, err)
			}
			acc.add(lineCodeNS, stopNameNS, vehNS, tsVal.f, schedTimeNS, actualTimeNS)
		}
		if err := rows.Err(); err != nil {
			return nil, normalizeCtxErr(stmtCtx, err)
		}
		return acc.build(), nil
	}()
	if err != nil {
		return emptyDataQuality()
	}
	return res
}
