package main

// Where a vehicle was around a delay, read for many of them at once.

import (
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

const (
	trajRowCap                = 2000
	fallbackCandidateCap      = 10
	maxMergedWindowPredicates = 32
)

type tsWindow struct {
	lo float64
	hi float64
}

// mergeTimeWindows sorts and merges overlapping or touching intervals.
// Merging on w.lo <= cur.hi is exact for both closed [lo, hi] and
// half-open (lo, hi] intervals.
func mergeTimeWindows(windows []tsWindow) []tsWindow {
	if len(windows) <= 1 {
		return windows
	}
	sort.Slice(windows, func(i, j int) bool {
		if windows[i].lo != windows[j].lo {
			return windows[i].lo < windows[j].lo
		}
		return windows[i].hi < windows[j].hi
	})
	merged := windows[:1]
	for _, w := range windows[1:] {
		last := &merged[len(merged)-1]
		if w.lo <= last.hi {
			if w.hi > last.hi {
				last.hi = w.hi
			}
		} else {
			merged = append(merged, w)
		}
	}
	return merged
}

func buildWindowFilterSQL(merged []tsWindow) (string, []any) {
	if len(merged) <= 1 || len(merged) > maxMergedWindowPredicates {
		return "", nil
	}
	var sb strings.Builder
	sb.WriteString(" AND (")
	args := make([]any, 0, len(merged)*2)
	for i, w := range merged {
		if i > 0 {
			sb.WriteString(" OR ")
		}
		sb.WriteString("(timestamp >= ? AND timestamp <= ?)")
		args = append(args, w.lo, w.hi)
	}
	sb.WriteByte(')')
	return sb.String(), args
}

type trajRow struct {
	lineCode  string
	stopName  any
	delayMins any
	direction any
	timestamp any
	ts        float64
}

func (r *dbReader) fetchTrajectoryRowsBatch(clusters []*incTrack) ([][]trajRow, error) {
	if len(clusters) == 0 {
		return nil, nil
	}
	type trajTarget struct {
		idx      int
		fromTs   float64
		toTs     float64
		lineCode string
	}
	seenVeh := make(map[string]bool, len(clusters))
	vehIDs := make([]string, 0, len(clusters))
	targetsByVeh := make(map[string][]trajTarget, len(clusters))
	for i, c := range clusters {
		vid := jsString(c.vehicleID)
		if vid == "" || !isFinite(c.firstTs) || !isFinite(c.lastTs) {
			continue
		}
		if !seenVeh[vid] {
			seenVeh[vid] = true
			vehIDs = append(vehIDs, vid)
		}
		targetsByVeh[vid] = append(targetsByVeh[vid], trajTarget{
			idx:      i,
			fromTs:   c.firstTs,
			toTs:     c.lastTs + 15*60*1000,
			lineCode: jsString(c.lineCode),
		})
	}
	if len(vehIDs) == 0 {
		return make([][]trajRow, len(clusters)), nil
	}
	out := make([][]trajRow, len(clusters))
	for start := 0; start < len(vehIDs); start += sqlInChunkSize {
		end := start + sqlInChunkSize
		if end > len(vehIDs) {
			end = len(vehIDs)
		}
		chunk := vehIDs[start:end]
		windows := make([]tsWindow, 0, len(chunk))
		activeTargets := 0
		for _, vid := range chunk {
			for _, t := range targetsByVeh[vid] {
				windows = append(windows, tsWindow{lo: t.fromTs, hi: t.toTs})
				activeTargets++
			}
		}
		if len(windows) == 0 {
			continue
		}
		merged := mergeTimeWindows(windows)
		minTs := merged[0].lo
		maxTs := merged[len(merged)-1].hi
		winSQL, winArgs := buildWindowFilterSQL(merged)

		args := make([]any, 0, len(chunk)+2+len(winArgs))
		for _, id := range chunk {
			args = append(args, id)
		}
		args = append(args, minTs, maxTs)
		args = append(args, winArgs...)

		query := `
        SELECT vehicle_id, line_code, stop_name, delay_mins, direction, timestamp
        FROM delay_logs
        WHERE vehicle_id IN (` + sqlPlaceholders(len(chunk)) + `)
          AND timestamp >= ? AND timestamp <= ?` + winSQL + `
          AND is_telemetry_anomaly(timestamp, delay_mins, stop_name, line_code) = 0
          AND ` + validDelaySQL + `
        ORDER BY vehicle_id ASC, timestamp ASC, id ASC
      `
		err := r.each(query, args, func(_ []string, vals []any) bool {
			vid := jsString(vals[0])
			targets := targetsByVeh[vid]
			if len(targets) == 0 {
				return true
			}
			lc := jsString(vals[1])
			ts := jsNumber(vals[5])
			for _, t := range targets {
				if len(out[t.idx]) >= trajRowCap {
					continue
				}
				if ts < t.fromTs || ts > t.toTs {
					continue
				}
				if t.lineCode != "" && lc != t.lineCode {
					continue
				}
				out[t.idx] = append(out[t.idx], trajRow{
					lineCode:  lc,
					stopName:  vals[2],
					delayMins: vals[3],
					direction: vals[4],
					timestamp: vals[5],
					ts:        ts,
				})
				if len(out[t.idx]) >= trajRowCap {
					activeTargets--
				}
			}
			return activeTargets > 0
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

type fallbackRow struct {
	vehicleID any
	stopName  any
	delayMins any
	timestamp any
	ts        float64
	seq       int
}

func insertFallbackCandidate(dst []fallbackRow, row fallbackRow) []fallbackRow {
	n := len(dst)
	if n == 0 || row.ts > dst[n-1].ts || (row.ts == dst[n-1].ts && row.seq >= dst[n-1].seq) {
		if n < fallbackCandidateCap {
			return append(dst, row)
		}
		return dst
	}
	pos := sort.Search(n, func(i int) bool {
		return dst[i].ts > row.ts || (dst[i].ts == row.ts && dst[i].seq > row.seq)
	})
	if pos >= fallbackCandidateCap {
		return dst
	}
	if n < fallbackCandidateCap {
		dst = append(dst, fallbackRow{})
	}
	copy(dst[pos+1:], dst[pos:])
	dst[pos] = row
	return dst
}

func (r *dbReader) fetchFallbackRowsBatch(clusters []*incTrack, minDelay float64) ([][]fallbackRow, error) {
	if len(clusters) == 0 {
		return nil, nil
	}
	type fallbackTarget struct {
		idx     int
		lkWithL string
		lkNoL   string
		afterTs float64
		toTs    float64
	}
	targets := make([]fallbackTarget, 0, len(clusters))
	lineChunk := make(map[string]int, len(clusters)*2)
	var chunks [][]string
	var curChunk []string
	for i, c := range clusters {
		lkStr, ok := c.lineCode.(string)
		if !ok || !isFinite(c.lastTs) {
			continue
		}
		lkWithL := lkStr
		if !strings.HasPrefix(lkStr, "L") {
			lkWithL = "L" + lkStr
		}
		lkNoL := reLeadingLi.ReplaceAllLiteralString(lkStr, "")
		targets = append(targets, fallbackTarget{
			idx:     i,
			lkWithL: lkWithL,
			lkNoL:   lkNoL,
			afterTs: c.lastTs,
			toTs:    c.lastTs + 15*60*1000,
		})
		var toAdd [2]string
		nAdd := 0
		if _, seen := lineChunk[lkWithL]; !seen {
			toAdd[nAdd] = lkWithL
			nAdd++
		}
		if lkNoL != lkWithL {
			if _, seen := lineChunk[lkNoL]; !seen {
				toAdd[nAdd] = lkNoL
				nAdd++
			}
		}
		if nAdd > 0 {
			if len(curChunk)+nAdd > sqlInChunkSize && len(curChunk) > 0 {
				chunks = append(chunks, curChunk)
				curChunk = nil
			}
			chunkIdx := len(chunks)
			for k := 0; k < nAdd; k++ {
				lineChunk[toAdd[k]] = chunkIdx
				curChunk = append(curChunk, toAdd[k])
			}
		}
	}
	if len(curChunk) > 0 {
		chunks = append(chunks, curChunk)
	}
	out := make([][]fallbackRow, len(clusters))
	if len(chunks) == 0 {
		return out, nil
	}

	seq := 0
	for chunkIdx, chunk := range chunks {
		type chunkTarget struct {
			localIdx        int
			idx             int
			afterTs         float64
			toTs            float64
			allLinesInChunk bool
		}
		targetsByLine := make(map[string][]int, len(chunk))
		var chunkTargets []chunkTarget
		windows := make([]tsWindow, 0, len(targets))
		for _, t := range targets {
			inWithL := lineChunk[t.lkWithL] == chunkIdx
			inNoL := lineChunk[t.lkNoL] == chunkIdx
			if !inWithL && !inNoL {
				continue
			}
			localIdx := len(chunkTargets)
			chunkTargets = append(chunkTargets, chunkTarget{
				localIdx:        localIdx,
				idx:             t.idx,
				afterTs:         t.afterTs,
				toTs:            t.toTs,
				allLinesInChunk: inWithL && inNoL,
			})
			if inWithL {
				targetsByLine[t.lkWithL] = append(targetsByLine[t.lkWithL], localIdx)
			}
			if inNoL && t.lkNoL != t.lkWithL {
				targetsByLine[t.lkNoL] = append(targetsByLine[t.lkNoL], localIdx)
			}
			windows = append(windows, tsWindow{lo: t.afterTs, hi: t.toTs})
		}
		if len(chunkTargets) == 0 {
			continue
		}

		byExpiry := make([]int, len(chunkTargets))
		for i := range byExpiry {
			byExpiry[i] = i
		}
		sort.Slice(byExpiry, func(i, j int) bool {
			return chunkTargets[byExpiry[i]].toTs < chunkTargets[byExpiry[j]].toTs
		})
		done := make([]bool, len(chunkTargets))
		activeCount := len(chunkTargets)
		nextExpiry := 0

		merged := mergeTimeWindows(windows)
		minTs := merged[0].lo
		maxTs := merged[len(merged)-1].hi
		var winSQL string
		var winArgs []any
		if len(merged) <= maxMergedWindowPredicates {
			winSQL, winArgs = delaysInWindowsSQL(merged)
		}

		args := make([]any, 0, len(chunk)+3+len(winArgs))
		for _, lc := range chunk {
			args = append(args, lc)
		}
		args = append(args, minTs, maxTs, minDelay)
		args = append(args, winArgs...)

		query := `
        SELECT line_code, vehicle_id, stop_name, delay_mins, timestamp
        FROM delay_logs
        WHERE line_code IN (` + sqlPlaceholders(len(chunk)) + `)
          AND timestamp > ?
          AND timestamp <= ?
          AND delay_mins < ?` + winSQL + `
          AND is_telemetry_anomaly(timestamp, delay_mins, stop_name, line_code) = 0
          AND ` + validDelaySQL + `
        ORDER BY timestamp ASC, id ASC
      `
		err := r.each(query, args, func(_ []string, vals []any) bool {
			ts := jsNumber(vals[4])
			for nextExpiry < len(byExpiry) && chunkTargets[byExpiry[nextExpiry]].toTs < ts {
				li := byExpiry[nextExpiry]
				if !done[li] {
					done[li] = true
					activeCount--
				}
				nextExpiry++
			}
			if activeCount == 0 {
				return false
			}
			lc := jsString(vals[0])
			matched := targetsByLine[lc]
			if len(matched) == 0 {
				return true
			}
			seq++
			row := fallbackRow{
				vehicleID: vals[1],
				stopName:  vals[2],
				delayMins: vals[3],
				timestamp: vals[4],
				ts:        ts,
				seq:       seq,
			}
			for _, li := range matched {
				if done[li] {
					continue
				}
				ct := chunkTargets[li]
				if ts <= ct.afterTs {
					continue
				}
				cands := insertFallbackCandidate(out[ct.idx], row)
				out[ct.idx] = cands
				if len(cands) == fallbackCandidateCap && (ct.allLinesInChunk || ts >= cands[fallbackCandidateCap-1].ts) {
					done[li] = true
					activeCount--
				}
			}
			return activeCount > 0
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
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
