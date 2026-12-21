package main

import (
	"database/sql"
	"sort"
	"strings"
)

const (
	phantomSampleCap      = 3000
	phantomBatchMaxRanges = 32
	phantomBatchRangeCap  = 15000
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
}

func (rdr *dbReader) loadVehicleSampleCache(windows []vehicleTimeWindow, needSchedTime bool) (*vehicleSampleCache, error) {
	cache := &vehicleSampleCache{
		byVehicle:    map[string][]mergedVehicleRange{},
		hasSchedTime: needSchedTime,
	}
	if len(windows) == 0 {
		return cache, nil
	}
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

	colsSQL := "vehicle_id AS vehicleId, line_code AS lineCode, direction, delay_mins AS delayMins, timestamp, stop_name AS stopName"
	if needSchedTime {
		colsSQL += ", scheduled_time AS scheduledTime"
	}
	const unionSep = "\nUNION ALL\n"
	rangeSQL := "SELECT * FROM (SELECT ? AS _rangeIdx, " + colsSQL + " FROM delay_logs WHERE vehicle_id = ? AND timestamp >= ? AND timestamp <= ? AND " + validDelaySQL + " ORDER BY timestamp ASC LIMIT ?)"

	for start := 0; start < len(allRanges); start += phantomBatchMaxRanges {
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
		rows, cancel, err := rdr.queryRows(b.String(), args...)
		if err != nil {
			return nil, err
		}
		var (
			idxF      float64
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
			scanDest = []any{&idxF, &vehID, &lineCode, &direction, &delayMins, &timestamp, &stopName, &schedTime}
		} else {
			scanDest = []any{&idxF, &vehID, &lineCode, &direction, &delayMins, &timestamp, &stopName}
		}
		for rows.Next() {
			if scanErr := rows.Scan(scanDest...); scanErr != nil {
				rows.Close()
				cancel()
				return nil, scanErr
			}
			idx := int(idxF)
			if idx < 0 || idx >= len(chunk) {
				continue
			}
			chunk[idx].rows = append(chunk[idx].rows, vehicleSample{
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
		err = rows.Err()
		rows.Close()
		cancel()
		if err != nil {
			return nil, err
		}
		for i := range chunk {
			if chunk[i].count > 1 && len(chunk[i].rows) >= limits[i] {
				chunk[i].truncated = true
			}
			cache.byVehicle[chunk[i].vehicleID] = append(cache.byVehicle[chunk[i].vehicleID], chunk[i])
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
