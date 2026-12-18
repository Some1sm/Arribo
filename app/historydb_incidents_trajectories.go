package main

// Chunked IN trajectory and fallback batch loaders and vehicle trajectory builder.

import (
	"math"
	"sort"
	"strings"
)

type vehicleTrajectory struct {
	progression  []*Obj
	endReason    any
	endStop      any
	endTs        any
	endDelayMins any
	nextTrip     any
}

const sqlInChunkSize = 200

func sqlPlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
}

func (r *dbReader) eachChunkedIn(
	ids []string,
	buildQuery func(placeholders string) string,
	extraArgs []any,
	fn func(cols []string, vals []any) bool,
) error {
	stopped := false
	for start := 0; start < len(ids) && !stopped; start += sqlInChunkSize {
		end := start + sqlInChunkSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		args := make([]any, 0, len(chunk)+len(extraArgs))
		for _, id := range chunk {
			args = append(args, id)
		}
		args = append(args, extraArgs...)
		err := r.each(buildQuery(sqlPlaceholders(len(chunk))), args, func(cols []string, vals []any) bool {
			if !fn(cols, vals) {
				stopped = true
				return false
			}
			return true
		})
		if err != nil {
			return err
		}
	}
	return nil
}

type trajRow struct {
	lineCode  string
	stopName  any
	delayMins any
	direction any
	timestamp any
	ts        float64
}

func (r *dbReader) fetchTrajectoryRowsBatch(clusters []*incTrack) (map[string][]trajRow, error) {
	if len(clusters) == 0 {
		return nil, nil
	}
	seenVeh := make(map[string]bool, len(clusters))
	vehIDs := make([]string, 0, len(clusters))
	minTs := math.Inf(1)
	maxTs := math.Inf(-1)
	for _, c := range clusters {
		vid := jsString(c.vehicleID)
		if vid == "" {
			continue
		}
		if !seenVeh[vid] {
			seenVeh[vid] = true
			vehIDs = append(vehIDs, vid)
		}
		if c.firstTs < minTs {
			minTs = c.firstTs
		}
		if end := c.lastTs + 15*60*1000; end > maxTs {
			maxTs = end
		}
	}
	if len(vehIDs) == 0 || !isFinite(minTs) || !isFinite(maxTs) {
		return nil, nil
	}
	byVeh := make(map[string][]trajRow, len(vehIDs))
	err := r.eachChunkedIn(
		vehIDs,
		func(placeholders string) string {
			return `
        SELECT vehicle_id, line_code, stop_name, delay_mins, direction, timestamp
        FROM delay_logs
        WHERE vehicle_id IN (` + placeholders + `)
          AND timestamp >= ? AND timestamp <= ?
          AND is_telemetry_anomaly(timestamp, delay_mins, stop_name, line_code) = 0
          AND ` + validDelaySQL + `
        ORDER BY vehicle_id ASC, timestamp ASC, id ASC
      `
		},
		[]any{minTs, maxTs},
		func(_ []string, vals []any) bool {
			vid := jsString(vals[0])
			byVeh[vid] = append(byVeh[vid], trajRow{
				lineCode:  jsString(vals[1]),
				stopName:  vals[2],
				delayMins: vals[3],
				direction: vals[4],
				timestamp: vals[5],
				ts:        jsNumber(vals[5]),
			})
			return true
		},
	)
	if err != nil {
		return nil, err
	}
	return byVeh, nil
}

func sliceTrajectoryRows(all []trajRow, fromTs, toTs float64, lineCode string) []trajRow {
	if len(all) == 0 {
		return nil
	}
	lo := sort.Search(len(all), func(i int) bool { return all[i].ts >= fromTs })
	var out []trajRow
	for i := lo; i < len(all); i++ {
		r := all[i]
		if r.ts > toTs {
			break
		}
		if lineCode != "" && r.lineCode != lineCode {
			continue
		}
		out = append(out, r)
		if len(out) >= 2000 {
			break
		}
	}
	return out
}

type fallbackRow struct {
	vehicleID any
	stopName  any
	delayMins any
	timestamp any
	ts        float64
	seq       int
}

func (r *dbReader) fetchFallbackRowsBatch(clusters []*incTrack, minDelay float64) (map[string][]fallbackRow, error) {
	if len(clusters) == 0 {
		return nil, nil
	}
	seenLine := make(map[string]bool, len(clusters)*2)
	lines := make([]string, 0, len(clusters)*2)
	minTs := math.Inf(1)
	maxTs := math.Inf(-1)
	for _, c := range clusters {
		lkStr, ok := c.lineCode.(string)
		if !ok {
			continue
		}
		lkWithL := lkStr
		if !strings.HasPrefix(lkStr, "L") {
			lkWithL = "L" + lkStr
		}
		lkNoL := reLeadingLi.ReplaceAllLiteralString(lkStr, "")
		if !seenLine[lkWithL] {
			seenLine[lkWithL] = true
			lines = append(lines, lkWithL)
		}
		if !seenLine[lkNoL] {
			seenLine[lkNoL] = true
			lines = append(lines, lkNoL)
		}
		if c.lastTs < minTs {
			minTs = c.lastTs
		}
		if end := c.lastTs + 15*60*1000; end > maxTs {
			maxTs = end
		}
	}
	if len(lines) == 0 || !isFinite(minTs) || !isFinite(maxTs) {
		return nil, nil
	}
	byLine := make(map[string][]fallbackRow, len(lines))
	seq := 0
	err := r.eachChunkedIn(
		lines,
		func(placeholders string) string {
			return `
        SELECT line_code, vehicle_id, stop_name, delay_mins, timestamp
        FROM delay_logs
        WHERE line_code IN (` + placeholders + `)
          AND timestamp > ?
          AND timestamp <= ?
          AND delay_mins < ?
          AND is_telemetry_anomaly(timestamp, delay_mins, stop_name, line_code) = 0
          AND ` + validDelaySQL + `
        ORDER BY timestamp ASC, id ASC
      `
		},
		[]any{minTs, maxTs, minDelay},
		func(_ []string, vals []any) bool {
			lc := jsString(vals[0])
			seq++
			byLine[lc] = append(byLine[lc], fallbackRow{
				vehicleID: vals[1],
				stopName:  vals[2],
				delayMins: vals[3],
				timestamp: vals[4],
				ts:        jsNumber(vals[4]),
				seq:       seq,
			})
			return true
		},
	)
	if err != nil {
		return nil, err
	}
	return byLine, nil
}

func selectFallbackCandidates(byLine map[string][]fallbackRow, lkWithL, lkNoL string, afterTs, maxTs float64) []fallbackRow {
	a := byLine[lkWithL]
	var b []fallbackRow
	if lkNoL != lkWithL {
		b = byLine[lkNoL]
	}
	ia := sort.Search(len(a), func(i int) bool { return a[i].ts > afterTs })
	ib := sort.Search(len(b), func(i int) bool { return b[i].ts > afterTs })
	out := make([]fallbackRow, 0, 10)
	for len(out) < 10 {
		hasA := ia < len(a) && a[ia].ts <= maxTs
		hasB := ib < len(b) && b[ib].ts <= maxTs
		if !hasA && !hasB {
			break
		}
		if hasA && (!hasB || a[ia].ts < b[ib].ts || (a[ia].ts == b[ib].ts && a[ia].seq < b[ib].seq)) {
			out = append(out, a[ia])
			ia++
		} else {
			out = append(out, b[ib])
			ib++
		}
	}
	return out
}

func buildVehicleTrajectoryFromRows(c *incTrack, minDelay float64, rows []trajRow, stopIndex StopIndexFn) *vehicleTrajectory {
	type visit struct {
		stopName, delayMins, firstTs, lastTs any
	}
	var visits []*visit
	var endReason, nextTrip any
	for _, row := range rows {
		var last *visit
		if len(visits) > 0 {
			last = visits[len(visits)-1]
		}
		if last != nil && jsNumber(last.firstTs) > c.lastTs && jsNumber(last.delayMins) < minDelay && !strictEq(last.stopName, row.stopName) {
			break
		}
		if truthy(c.direction) && truthy(row.direction) && jsString(row.direction) != jsString(c.direction) {
			endReason = "end_of_line"
			nextTrip = O("stopName", row.stopName, "delayMins", row.delayMins, "ts", row.timestamp)
			break
		}
		if last != nil && strictEq(last.stopName, row.stopName) {
			last.delayMins = row.delayMins
			last.lastTs = row.timestamp
		} else {
			visits = append(visits, &visit{row.stopName, row.delayMins, row.timestamp, row.timestamp})
		}
	}
	if endReason == nil && len(visits) > 0 {
		lastVisit := visits[len(visits)-1]
		if jsNumber(lastVisit.firstTs) > c.lastTs && jsNumber(lastVisit.delayMins) < minDelay {
			var before *visit
			if len(visits) >= 2 {
				before = visits[len(visits)-2]
			}
			if stopIndex == nil {
				stopIndex = scheduleStopIndex()
			}
			var from *StopPos
			if before != nil {
				from = stopIndex(c.lineCode, c.direction, before.stopName)
			}
			to := stopIndex(c.lineCode, c.direction, lastVisit.stopName)
			droppedAtOnce := before != nil && jsNumber(before.delayMins)-jsNumber(lastVisit.delayMins) >= relinkDropMins
			jumpedBack := from != nil && to != nil && minIdx(from.Indexes)-maxIdx(to.Indexes) >= runJumpBackMinStops
			if before != nil && (droppedAtOnce || jumpedBack) {
				endReason = "trip_change"
				nextTrip = O("stopName", lastVisit.stopName, "delayMins", lastVisit.delayMins, "ts", lastVisit.firstTs)
				visits = visits[:len(visits)-1]
			} else {
				endReason = "recovered"
			}
		}
	}
	if endReason == nil && c.closeReason == "end_of_line" {
		endReason = "end_of_line"
	}
	if endReason == nil {
		if float64(nowMs())-c.lastTs < 5*60*1000 {
			endReason = "ongoing"
		} else {
			endReason = "signal_lost"
		}
	}
	for len(visits) > 1 {
		lv := visits[len(visits)-1]
		if jsNumber(lv.firstTs) > c.lastTs && endReason != "recovered" && endReason != "trip_change" && jsNumber(lv.delayMins) >= minDelay {
			visits = visits[:len(visits)-1]
			continue
		}
		break
	}
	progression := make([]*Obj, len(visits))
	for i, v := range visits {
		progression[i] = O("stopName", v.stopName, "delayMins", v.delayMins,
			"isRecovered", endReason == "recovered" && i == len(visits)-1,
			"belowThreshold", jsNumber(v.delayMins) < minDelay)
	}
	t := &vehicleTrajectory{progression: progression, endReason: endReason, nextTrip: nextTrip}
	if len(progression) > 0 {
		t.endStop = progression[len(progression)-1].Get("stopName")
	} else {
		t.endStop = c.lastStop
	}
	if len(visits) > 0 {
		fv := visits[len(visits)-1]
		t.endTs, t.endDelayMins = fv.lastTs, fv.delayMins
	} else {
		t.endTs, t.endDelayMins = c.lastTs, c.lastDelay
	}
	return t
}
