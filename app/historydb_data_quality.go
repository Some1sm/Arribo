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

type episodeSpan struct {
	start float64
	end   float64
}

type episodeTrack struct {
	curStart   float64
	lastTs     float64
	prevEnd    float64
	hasPrevEnd bool
	episodes   int
	unordered  []episodeSpan // nil in the common monotonic scan path (O(1) space per key)
}

type delayDataQualityAcc struct {
	totalRawRows          int
	rowsWithoutVehicleId  int
	rowsWithoutProvenance int
	byKey                 map[string]*episodeTrack
}

func (a *delayDataQualityAcc) add(lineCode, stopName, vehicleID sql.NullString, ts float64, scheduledTime, actualTime sql.NullString) {
	a.totalRawRows++
	hasVeh := vehicleID.Valid && vehicleID.String != ""
	if !hasVeh {
		a.rowsWithoutVehicleId++
	}
	if !scheduledTime.Valid || scheduledTime.String == "" || !actualTime.Valid || actualTime.String == "" {
		a.rowsWithoutProvenance++
	}
	var key string
	if hasVeh {
		key = lineCode.String + "|veh:" + vehicleID.String
	} else {
		key = lineCode.String + "|__novehicle__:" + stopName.String
	}
	if a.byKey == nil {
		a.byKey = make(map[string]*episodeTrack)
	}
	st := a.byKey[key]
	if st == nil {
		a.byKey[key] = &episodeTrack{
			curStart: ts,
			lastTs:   ts,
			episodes: 1,
		}
		return
	}
	if st.unordered != nil {
		st.unordered = append(st.unordered, episodeSpan{start: ts, end: ts})
		return
	}
	if ts >= st.lastTs {
		if ts-st.lastTs > episodeGapMs {
			st.prevEnd = st.lastTs
			st.hasPrevEnd = true
			st.curStart = ts
			st.episodes++
		}
		st.lastTs = ts
		return
	}
	// Out-of-order row arrived: switch this key to span sorting while preserving
	// all prior monotonic episodes.
	if st.hasPrevEnd {
		st.episodes -= 2
		st.unordered = []episodeSpan{
			{start: st.prevEnd, end: st.prevEnd},
			{start: st.curStart, end: st.lastTs},
			{start: ts, end: ts},
		}
	} else {
		st.episodes = 0
		st.unordered = []episodeSpan{
			{start: st.curStart, end: st.lastTs},
			{start: ts, end: ts},
		}
	}
}

func (a *delayDataQualityAcc) distinctEpisodes() int {
	total := 0
	for _, st := range a.byKey {
		if st.unordered == nil {
			total += st.episodes
			continue
		}
		spans := st.unordered
		sort.Slice(spans, func(i, j int) bool {
			if spans[i].start != spans[j].start {
				return spans[i].start < spans[j].start
			}
			return spans[i].end < spans[j].end
		})
		eps := 1
		curEnd := spans[0].end
		for _, sp := range spans[1:] {
			if sp.start-curEnd > episodeGapMs {
				eps++
				curEnd = sp.end
			} else if sp.end > curEnd {
				curEnd = sp.end
			}
		}
		total += st.episodes + eps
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
