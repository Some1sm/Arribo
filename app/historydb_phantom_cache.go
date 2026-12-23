package main

import (
	"database/sql"
	"slices"
	"sort"
	"strings"
)

const (
	phantomSampleCap         = 3000
	phantomBatchMaxRanges    = 32
	phantomBatchRangeCap     = 15000
	phantomCacheMaxTotalRows = 100000
)

const samplesByVehicleSQL = `
      SELECT vehicle_id AS vehicleId, line_code AS lineCode, direction, delay_mins AS delayMins, timestamp, stop_name AS stopName
      FROM delay_logs
      WHERE vehicle_id = ? AND timestamp >= ? AND timestamp <= ? AND ` + validDelaySQL + `
      ORDER BY timestamp ASC
      LIMIT 3000
    `

const samplesByVehicleWithSchedSQL = `
      SELECT vehicle_id AS vehicleId, line_code AS lineCode, direction, delay_mins AS delayMins, timestamp,
        stop_name AS stopName, scheduled_time AS scheduledTime
      FROM delay_logs
      WHERE vehicle_id = ? AND timestamp >= ? AND timestamp <= ? AND ` + validDelaySQL + `
      ORDER BY timestamp ASC
      LIMIT 3000
    `

type vehicleTimeWindow struct {
	vehicleID string
	fromTs    float64
	toTs      float64
}

type vehicleSample struct {
	vehicleID     string
	lineCode      string
	direction     string
	delayMins     float64
	timestamp     float64
	stopName      string
	scheduledTime string
	hasSchedTime  bool
}

type mergedVehicleRange struct {
	vehicleID string
	fromTs    float64
	toTs      float64
	count     int
	rows      []vehicleSample
	truncated bool
}

type vehicleSampleCache struct {
	byVehicle    map[string][]mergedVehicleRange
	hasSchedTime bool
	totalRows    int
}

func (rdr *dbReader) loadVehicleSampleCache(windows []vehicleTimeWindow, needSchedTime bool) (*vehicleSampleCache, error) {
	return rdr.loadVehicleSampleCacheWithCap(windows, needSchedTime, phantomCacheMaxTotalRows)
}

func (rdr *dbReader) loadVehicleSampleCacheWithCap(windows []vehicleTimeWindow, needSchedTime bool, maxTotalRows int) (*vehicleSampleCache, error) {
	return rdr.loadVehicleRanges(mergeVehicleWindows(windows), needSchedTime, maxTotalRows)
}

// mergeVehicleWindows joins the windows of each vehicle that overlap, sorted
// by vehicle and start.
func mergeVehicleWindows(windows []vehicleTimeWindow) []mergedVehicleRange {
	byVeh := map[string][]vehicleTimeWindow{}
	for _, w := range windows {
		byVeh[w.vehicleID] = append(byVeh[w.vehicleID], w)
	}
	vehs := make([]string, 0, len(byVeh))
	for v := range byVeh {
		vehs = append(vehs, v)
	}
	sort.Strings(vehs)

	var allRanges []mergedVehicleRange
	for _, v := range vehs {
		ws := byVeh[v]
		sort.Slice(ws, func(i, j int) bool {
			if ws[i].fromTs != ws[j].fromTs {
				return ws[i].fromTs < ws[j].fromTs
			}
			return ws[i].toTs < ws[j].toTs
		})
		cur := mergedVehicleRange{vehicleID: v, fromTs: ws[0].fromTs, toTs: ws[0].toTs, count: 1}
		for _, w := range ws[1:] {
			if w.fromTs <= cur.toTs {
				if w.toTs > cur.toTs {
					cur.toTs = w.toTs
				}
				cur.count++
			} else {
				allRanges = append(allRanges, cur)
				cur = mergedVehicleRange{vehicleID: v, fromTs: w.fromTs, toTs: w.toTs, count: 1}
			}
		}
		allRanges = append(allRanges, cur)
	}
	return allRanges
}

// loadVehicleRanges reads the samples of the ranges, up to maxTotalRows. A
// range that does not fit is left out and read on its own when it is asked for.
func (rdr *dbReader) loadVehicleRanges(allRanges []mergedVehicleRange, needSchedTime bool, maxTotalRows int) (*vehicleSampleCache, error) {
	cache := &vehicleSampleCache{
		byVehicle:    map[string][]mergedVehicleRange{},
		hasSchedTime: needSchedTime,
	}

	colsSQL := "vehicle_id AS vehicleId, line_code AS lineCode, direction, delay_mins AS delayMins, timestamp, stop_name AS stopName"
	if needSchedTime {
		colsSQL += ", scheduled_time AS scheduledTime"
	}
	const unionSep = "\nUNION ALL\n"
	rangeSQL := "SELECT * FROM (SELECT ? AS _rangeIdx, " + colsSQL + " FROM delay_logs WHERE vehicle_id = ? AND timestamp >= ? AND timestamp <= ? AND " + validDelaySQL + " ORDER BY timestamp ASC LIMIT ?)"

	for start := 0; start < len(allRanges); start += phantomBatchMaxRanges {
		remaining := maxTotalRows - cache.totalRows
		if remaining <= 0 {
			break
		}
		end := start + phantomBatchMaxRanges
		if end > len(allRanges) {
			end = len(allRanges)
		}
		chunk := allRanges[start:end]
		limits := make([]int, len(chunk))
		var b strings.Builder
		b.Grow(len(chunk)*len(rangeSQL) + (len(chunk)-1)*len(unionSep))
		args := make([]any, 0, len(chunk)*5)
		for i, r := range chunk {
			lim := phantomSampleCap
			if r.count > 1 {
				lim = r.count * phantomSampleCap
				if lim > phantomBatchRangeCap {
					lim = phantomBatchRangeCap
				}
			}
			limits[i] = lim
			if i > 0 {
				b.WriteString(unionSep)
			}
			b.WriteString(rangeSQL)
			args = append(args, float64(i), r.vehicleID, r.fromTs, r.toTs, float64(lim))
		}
		completed, budgetHit, err := scanVehicleSampleChunk(rdr, b.String(), args, chunk, needSchedTime, remaining)
		if err != nil {
			return nil, err
		}
		for i := 0; i < completed; i++ {
			if chunk[i].count > 1 && len(chunk[i].rows) >= limits[i] {
				chunk[i].truncated = true
			}
			cache.byVehicle[chunk[i].vehicleID] = append(cache.byVehicle[chunk[i].vehicleID], chunk[i])
			cache.totalRows += len(chunk[i].rows)
		}
		if budgetHit {
			break
		}
	}
	return cache, nil
}

func (c *vehicleSampleCache) sliceSamples(rdr *dbReader, vehicleID string, fromTs, toTs float64, needSchedTime bool) ([]vehicleSample, error) {
	if c != nil && (!needSchedTime || c.hasSchedTime) {
		for i := range c.byVehicle[vehicleID] {
			r := &c.byVehicle[vehicleID][i]
			if fromTs >= r.fromTs && toTs <= r.toTs {
				if r.truncated {
					break
				}
				start := sort.Search(len(r.rows), func(j int) bool {
					return r.rows[j].timestamp >= fromTs
				})
				end := start
				for end < len(r.rows) && r.rows[end].timestamp <= toTs && end-start < phantomSampleCap {
					end++
				}
				return r.rows[start:end:end], nil
			}
		}
	}
	q := samplesByVehicleSQL
	if needSchedTime {
		q = samplesByVehicleWithSchedSQL
	}
	rows, cancel, err := rdr.queryRows(q, vehicleID, fromTs, toTs)
	if err != nil {
		return nil, err
	}
	defer func() {
		rows.Close()
		cancel()
	}()
	var (
		out       []vehicleSample
		vehID     sql.NullString
		lineCode  sql.NullString
		direction sql.NullString
		delayMins sql.NullFloat64
		timestamp sql.NullFloat64
		stopName  sql.NullString
		schedTime sql.NullString
	)
	var scanDest []any
	if needSchedTime {
		scanDest = []any{&vehID, &lineCode, &direction, &delayMins, &timestamp, &stopName, &schedTime}
	} else {
		scanDest = []any{&vehID, &lineCode, &direction, &delayMins, &timestamp, &stopName}
	}
	for rows.Next() {
		if scanErr := rows.Scan(scanDest...); scanErr != nil {
			return nil, scanErr
		}
		out = append(out, vehicleSample{
			vehicleID:     vehID.String,
			lineCode:      lineCode.String,
			direction:     direction.String,
			delayMins:     delayMins.Float64,
			timestamp:     timestamp.Float64,
			stopName:      stopName.String,
			scheduledTime: schedTime.String,
			hasSchedTime:  needSchedTime,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *vehicleSampleCache) slice(rdr *dbReader, vehicleID string, fromTs, toTs float64, needSchedTime bool) ([]*Obj, error) {
	samples, err := c.sliceSamples(rdr, vehicleID, fromTs, toTs, needSchedTime)
	if err != nil {
		return nil, err
	}
	out := make([]*Obj, len(samples))
	for k, s := range samples {
		if s.hasSchedTime {
			out[k] = O(
				"vehicleId", s.vehicleID,
				"lineCode", s.lineCode,
				"direction", s.direction,
				"delayMins", s.delayMins,
				"timestamp", s.timestamp,
				"stopName", s.stopName,
				"scheduledTime", s.scheduledTime,
			)
		} else {
			out[k] = O(
				"vehicleId", s.vehicleID,
				"lineCode", s.lineCode,
				"direction", s.direction,
				"delayMins", s.delayMins,
				"timestamp", s.timestamp,
				"stopName", s.stopName,
			)
		}
	}
	return out, nil
}

// eachWindowSamples calls fn with the samples of every window, reading and
// keeping one batch of vehicles at a time. The rows are only valid inside fn,
// which sees the windows in the batches' order, not in their own.
func (rdr *dbReader) eachWindowSamples(windows []vehicleTimeWindow, needSchedTime func(i int) bool, fn func(i int, rows []vehicleSample)) error {
	ranges := mergeVehicleWindows(windows)
	var spare [phantomBatchMaxRanges][]vehicleSample // the lists of the batch before, to fill again
	inRange := make([][]int, len(ranges))
	for i, w := range windows {
		at := sort.Search(len(ranges), func(j int) bool {
			r := &ranges[j]
			return r.vehicleID > w.vehicleID || (r.vehicleID == w.vehicleID && r.toTs >= w.toTs)
		})
		inRange[at] = append(inRange[at], i)
	}
	for start := 0; start < len(ranges); start += phantomBatchMaxRanges {
		end := min(start+phantomBatchMaxRanges, len(ranges))
		sched := slices.ContainsFunc(inRange[start:end], func(is []int) bool { return slices.ContainsFunc(is, needSchedTime) })
		for i := range ranges[start:end] {
			ranges[start+i].rows = spare[i]
		}
		cache, err := rdr.loadVehicleRanges(ranges[start:end], sched, phantomCacheMaxTotalRows)
		if err != nil {
			return err
		}
		for _, is := range inRange[start:end] {
			for _, i := range is {
				w := &windows[i]
				rows, err := cache.sliceSamples(rdr, w.vehicleID, w.fromTs, w.toTs, needSchedTime(i))
				if err != nil {
					return err
				}
				fn(i, rows)
			}
		}
		for i := range ranges[start:end] {
			spare[i] = ranges[start+i].rows[:0]
		}
		clear(ranges[start:end])
	}
	return nil
}
