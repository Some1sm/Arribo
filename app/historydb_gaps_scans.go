package main

import (
	"context"
	"database/sql"
	"math"
)

// Line delay-stat scans (stop_visits / delay_logs) used by getLineDelayStatsCtx.

func lineDelayStatsStopVisitsScanQuery(codes []string, cutoff, until float64) (string, []any) {
	q := `
        SELECT
          vehicle_id,
          line_code,
          stop_name,
          first_ts,
          last_ts,
          delay_mins,
          sample_count
        FROM stop_visits
        WHERE line_code IN (` + sqlPlaceholders(len(codes)) + `) AND last_ts >= ? AND last_ts <= ? AND ` + validDelaySQL + mataroAgencySQL
	args := append(stringsToAny(codes), cutoff, until)
	return q, args
}

func lineDelayStatsDelayLogsScanQuery(filterCol string, values []string, cutoff, until float64) (string, []any) {
	q := `
        SELECT
          vehicle_id,
          line_code,
          stop_name,
          timestamp,
          delay_mins
        FROM delay_logs
        WHERE ` + filterCol + ` IN (` + sqlPlaceholders(len(values)) + `) AND timestamp >= ? AND timestamp <= ? AND ` + validDelaySQL + mataroAgencySQL
	args := append(stringsToAny(values), cutoff, until)
	return q, args
}

func (r *dbReader) scanLineDelayStatsVisits(codes []string, cutoff, until float64, idx *anomalyIndex) (*Obj, error) {
	q, args := lineDelayStatsStopVisitsScanQuery(codes, cutoff, until)
	rows, cancel, err := r.queryRows(q, args...)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer rows.Close()

	var (
		vehicleID, lineCode, stopName             sql.NullString
		firstTs, lastTs, delayVal, sampleCountVal numScan
		cnt, delaySum, maxDelay                   float64
		sampleSum                                 float64
		hasMax, hasSampleSum                      bool
		onTime, early, late, moderateLate, severe float64
	)
	for rows.Next() {
		if err := rows.Scan(&vehicleID, &lineCode, &stopName, &firstTs, &lastTs, &delayVal, &sampleCountVal); err != nil {
			return nil, err
		}
		if isVisitRowExcluded(idx, vehicleID, lineCode, stopName, firstTs, lastTs, delayVal) {
			continue
		}
		cnt++
		if sampleCountVal.valid {
			sampleSum += sampleCountVal.f
			hasSampleSum = true
		}
		d := delayVal.f
		delaySum += d
		if delayVal.valid && (!hasMax || d > maxDelay) {
			maxDelay = d
			hasMax = true
		}
		ot, ea, la, sv := classifyPunctuality(d)
		onTime += ot
		early += ea
		late += la
		severe += sv
		if la > 0 && sv == 0 {
			moderateLate++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if cnt == 0 {
		return nil, nil
	}
	var totalSamples any
	if hasSampleSum {
		totalSamples = sampleSum
	}
	var maxDelayAny any
	if hasMax {
		maxDelayAny = maxDelay
	}
	return O(
		"src", "stop_visits",
		"totalVisits", cnt,
		"totalSamples", totalSamples,
		"avgDelayMins", delaySum/cnt,
		"maxDelayMins", maxDelayAny,
		"onTimeCount", onTime,
		"earlyCount", early,
		"lateCount", late,
		"moderateLateCount", moderateLate,
		"severeLateCount", severe,
		"legacyHours", 0.0,
	), nil
}

func (r *dbReader) scanLineDelayStatsLogs(filterCol string, values []string, cutoff, until float64, idx *anomalyIndex) (*Obj, error) {
	q, args := lineDelayStatsDelayLogsScanQuery(filterCol, values, cutoff, until)
	rows, cancel, err := r.queryRows(q, args...)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer rows.Close()

	var (
		vehicleID, lineCode, stopName             sql.NullString
		tsVal, delayVal                           numScan
		cnt, delaySum, maxDelay                   float64
		hasMax                                    bool
		onTime, early, late, moderateLate, severe float64
	)
	for rows.Next() {
		if err := rows.Scan(&vehicleID, &lineCode, &stopName, &tsVal, &delayVal); err != nil {
			return nil, err
		}
		if isLogRowExcluded(idx, vehicleID, lineCode, stopName, tsVal, delayVal) {
			continue
		}
		cnt++
		d := delayVal.f
		delaySum += d
		if delayVal.valid && (!hasMax || d > maxDelay) {
			maxDelay = d
			hasMax = true
		}
		ot, ea, la, sv := classifyPunctuality(d)
		onTime += ot
		early += ea
		late += la
		severe += sv
		if la > 0 && sv == 0 {
			moderateLate++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if cnt == 0 {
		return nil, nil
	}
	var maxDelayAny any
	if hasMax {
		maxDelayAny = maxDelay
	}
	return O(
		"src", "delay_logs",
		"totalVisits", cnt,
		"totalSamples", cnt,
		"avgDelayMins", delaySum/cnt,
		"maxDelayMins", maxDelayAny,
		"onTimeCount", onTime,
		"earlyCount", early,
		"lateCount", late,
		"moderateLateCount", moderateLate,
		"severeLateCount", severe,
		"legacyHours", 0.0,
	), nil
}

// gapHotspotRow is the compact typed representation of a gps_gaps row scanned
// by getGpsGapHotspotsCtx, avoiding per-row *Obj allocations and Clone() copies.
type gapHotspotRow struct {
	id          int64
	vehicleID   sql.NullString
	lineCode    sql.NullString
	stopName    sql.NullString
	lostTs      numScan
	gapSec      numScan
	lostLat     numScan
	lostLon     numScan
	regainedLat numScan
	regainedLon numScan
	atTerminal  bool
	feedWide    bool
}

type gapHotspotCluster struct {
	lat, lon float64
	members  []int
}

func gapRowsFromHotspots(rows []gapHotspotRow, shared map[int64]bool) []GapRow {
	out := make([]GapRow, len(rows))
	for i := range rows {
		r := &rows[i]
		out[i] = GapRow{
			ID:        boxNumber(float64(r.id)),
			VehicleID: r.vehicleID.String,
			LineCode:  r.lineCode.String,
			GapSec:    r.gapSec.f,
			Shared:    shared[r.id],
		}
	}
	return out
}

// clusterGapHotspotRows clusters gapHotspotRow records in reverse order
// (oldest first, matching clusterInput) using the exact same spatial grid,
// running-centroid updates, and merge tie-breakers as clusterPoints in geo.go.
func clusterGapHotspotRows(rows []gapHotspotRow, radius float64) []*gapHotspotCluster {
	if len(rows) == 0 {
		return nil
	}
	if math.IsNaN(radius) || radius < 0 {
		var clusters []*gapHotspotCluster
		for i := len(rows) - 1; i >= 0; i-- {
			r := &rows[i]
			if !r.lostLat.valid || !isFinite(r.lostLat.f) || !r.lostLon.valid || !isFinite(r.lostLon.f) {
				continue
			}
			clusters = append(clusters, &gapHotspotCluster{
				lat:     r.lostLat.f,
				lon:     r.lostLon.f,
				members: []int{i},
			})
		}
		return clusters
	}

	valid := make([]int, 0, len(rows))
	maxAbsLat := 0.0
	for i := len(rows) - 1; i >= 0; i-- {
		r := &rows[i]
		if !r.lostLat.valid || !isFinite(r.lostLat.f) || !r.lostLon.valid || !isFinite(r.lostLon.f) {
			continue
		}
		if a := math.Abs(r.lostLat.f); a > maxAbsLat {
			maxAbsLat = a
		}
		valid = append(valid, i)
	}
	if len(valid) == 0 {
		return nil
	}

	add := func(c *gapHotspotCluster, rowIdx int) {
		c.members = append(c.members, rowIdx)
		n := float64(len(c.members))
		c.lat += (rows[rowIdx].lostLat.f - c.lat) / n
		c.lon += (rows[rowIdx].lostLon.f - c.lon) / n
	}

	grid := newGapSpatialGrid(radius, maxAbsLat)
	var clusters []*gapHotspotCluster
	var clusterCells []gapGridCell

	for _, rowIdx := range valid {
		pl, pn := rows[rowIdx].lostLat.f, rows[rowIdx].lostLon.f
		pCell := grid.cellOf(pl, pn)
		bestIdx := -1
		bestD := math.Inf(1)
		grid.forEachNeighbor(pCell, func(idx int) {
			c := clusters[idx]
			d := gapDistanceM(pl, pn, c.lat, c.lon)
			if d <= radius && (d < bestD || (d == bestD && idx < bestIdx)) {
				bestIdx = idx
				bestD = d
			}
		})
		if bestIdx >= 0 {
			c := clusters[bestIdx]
			add(c, rowIdx)
			newCell := grid.cellOf(c.lat, c.lon)
			if newCell != clusterCells[bestIdx] {
				grid.remove(clusterCells[bestIdx], bestIdx)
				grid.add(newCell, bestIdx)
				clusterCells[bestIdx] = newCell
			}
		} else {
			idx := len(clusters)
			clusters = append(clusters, &gapHotspotCluster{lat: pl, lon: pn, members: []int{rowIdx}})
			clusterCells = append(clusterCells, pCell)
			grid.add(pCell, idx)
		}
	}

	if len(clusters) <= 1 {
		return clusters
	}

	active := make([]bool, len(clusters))
	inQueue := make([]bool, len(clusters))
	queue := make([]int, len(clusters))
	for i := range clusters {
		active[i] = true
		inQueue[i] = true
		queue[i] = i
	}

	for head := 0; head < len(queue); head++ {
		i := queue[head]
		inQueue[i] = false
		if !active[i] {
			continue
		}
		ci := clusters[i]
		mergeJ := -1
		grid.forEachNeighbor(clusterCells[i], func(j int) {
			if j == i || !active[j] {
				return
			}
			if mergeJ >= 0 && j >= mergeJ {
				return
			}
			cj := clusters[j]
			if gapDistanceM(ci.lat, ci.lon, cj.lat, cj.lon) <= radius {
				mergeJ = j
			}
		})
		if mergeJ < 0 {
			continue
		}
		keep, gone := i, mergeJ
		if len(clusters[mergeJ].members) > len(clusters[i].members) ||
			(len(clusters[mergeJ].members) == len(clusters[i].members) && mergeJ < i) {
			keep, gone = mergeJ, i
		}
		for _, rowIdx := range clusters[gone].members {
			add(clusters[keep], rowIdx)
		}
		active[gone] = false
		grid.remove(clusterCells[gone], gone)

		newCell := grid.cellOf(clusters[keep].lat, clusters[keep].lon)
		if newCell != clusterCells[keep] {
			grid.remove(clusterCells[keep], keep)
			grid.add(newCell, keep)
			clusterCells[keep] = newCell
		}
		if !inQueue[keep] {
			inQueue[keep] = true
			queue = append(queue, keep)
		}
	}

	out := make([]*gapHotspotCluster, 0, len(clusters))
	for i, c := range clusters {
		if active[i] {
			out = append(out, c)
		}
	}
	return out
}

func (h *HistoryDB) scanGapHotspotRowsCtx(ctx context.Context, lineSQL string, params []any) ([]gapHotspotRow, []gapHotspotRow, error) {
	rows, cancel, err := h.queryRowsCtx(ctx, `
        SELECT id, vehicle_id AS vehicleId, line_code AS lineCode, lost_ts AS lostTs, gap_sec AS gapSec,
               lost_lat AS lostLat, lost_lon AS lostLon, regained_lat AS regainedLat, regained_lon AS regainedLon,
               stop_name AS stopName, at_terminal AS atTerminal, feed_wide AS feedWide
        FROM gps_gaps
        WHERE lost_ts >= ? AND lost_ts < ?`+lineSQL+`
        ORDER BY lost_ts DESC
      `, params...)
	if err != nil {
		return nil, nil, err
	}
	defer cancel()
	defer rows.Close()

	var (
		all        []gapHotspotRow
		lineMapped []gapHotspotRow
		idVal      int64
		vehNS      sql.NullString
		lineNS     sql.NullString
		stopNS     sql.NullString
		lostTs     numScan
		gapSec     numScan
		lostLat    numScan
		lostLon    numScan
		regLat     numScan
		regLon     numScan
		atTermVal  numScan
		feedVal    numScan
	)
	for rows.Next() {
		if err := rows.Scan(
			&idVal, &vehNS, &lineNS, &lostTs, &gapSec,
			&lostLat, &lostLon, &regLat, &regLon,
			&stopNS, &atTermVal, &feedVal,
		); err != nil {
			return nil, nil, normalizeCtxErr(ctx, err)
		}
		rec := gapHotspotRow{
			id:          idVal,
			vehicleID:   vehNS,
			lineCode:    lineNS,
			stopName:    stopNS,
			lostTs:      lostTs,
			gapSec:      gapSec,
			lostLat:     lostLat,
			lostLon:     lostLon,
			regainedLat: regLat,
			regainedLon: regLon,
			atTerminal:  atTermVal.valid && atTermVal.f != 0,
			feedWide:    feedVal.valid && feedVal.f != 0,
		}
		all = append(all, rec)
		if !rec.atTerminal && !rec.feedWide {
			lineMapped = append(lineMapped, rec)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, normalizeCtxErr(ctx, err)
	}
	return all, lineMapped, nil
}

func (h *HistoryDB) scanGapVisitCountsCtx(ctx context.Context, lineSQL string, params []any) ([]VisitRow, error) {
	rows, cancel, err := h.queryRowsCtx(ctx, `
        SELECT vehicle_id AS vehicleId, line_code AS lineCode, COUNT(*) AS n
        FROM stop_visits
        WHERE last_ts >= ? AND last_ts < ?`+lineSQL+`
        GROUP BY vehicle_id, line_code
      `, params...)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer rows.Close()

	var (
		visits []VisitRow
		vehNS  sql.NullString
		lineNS sql.NullString
		nVal   numScan
	)
	for rows.Next() {
		if err := rows.Scan(&vehNS, &lineNS, &nVal); err != nil {
			return nil, normalizeCtxErr(ctx, err)
		}
		visits = append(visits, VisitRow{
			VehicleID: vehNS.String,
			LineCode:  lineNS.String,
			N:         nVal.f,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, normalizeCtxErr(ctx, err)
	}
	return visits, nil
}
