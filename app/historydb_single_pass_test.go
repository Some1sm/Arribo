package main

import (
	"database/sql"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// seedSinglePassParityFixture builds a HistoryDB containing normal rows,
// phantom stretches (relink, delay jump, backward leg), depot/off-hours
// telemetry anomalies, non-Mataró rows, and edge-case NULL columns.
func seedSinglePassParityFixture(t *testing.T, includeVisits bool) (*HistoryDB, string, float64, float64) {
	t.Helper()
	loadTestSchedules(t)
	h := newIsolatedTestHistoryDB(t)

	ds10 := getDirectionSchedule("1", "0", "weekday", "")
	ds80 := getDirectionSchedule("8", "0", "weekday", "")
	if ds10 == nil || len(ds10.Stops) < 6 || ds80 == nil || len(ds80.Stops) < 12 {
		t.Fatalf("unexpected schedules")
	}

	// Anchor inside the current month during daytime hours so 24h/48h/monthly all see the data.
	now := nowMs()
	nowT := madridTime(now)
	anchor := time.Date(nowT.Year(), nowT.Month(), nowT.Day(), 11, 0, 0, 0, madrid)
	if anchor.UnixMilli() > now-2*3600*1000 {
		anchor = anchor.Add(-24 * time.Hour)
	}
	// If moving back 24h crossed into the previous month, anchor to 10:00 today or start of month + 10h.
	if anchor.Month() != nowT.Month() {
		anchor = time.Date(nowT.Year(), nowT.Month(), 1, 10, 0, 0, 0, madrid)
	}
	monthStr := fmt.Sprintf("%04d-%02d", anchor.Year(), int(anchor.Month()))
	base := float64(anchor.UnixMilli())
	nightTs := float64(time.Date(anchor.Year(), anchor.Month(), anchor.Day(), 3, 15, 0, 0, madrid).UnixMilli())

	stopA := strOr(ds10.Stops[1].Raw.Get("name"), "Pl. Tereses")
	stopB := strOr(ds10.Stops[2].Raw.Get("name"), "Parc Central")
	stopC := strOr(ds10.Stops[3].Raw.Get("name"), "Rodalies")
	stopD := strOr(ds10.Stops[4].Raw.Get("name"), "La Coma")

	if err := h.withTx(func() error {
		// 1. Clean rows across L1 and L2 with varied punctuality bands and measurement columns.
		clean := []struct {
			veh, line, lineID, stop string
			ts, delay               float64
			samples, isRt           any
			measDelay, measMethod   any
			tripAgrees              any
		}{
			{"2601", "L1", "1", stopA, base, -2.0, 2.0, 1.0, -1.5, "operator_trip", 1.0},
			{"2601", "L1", "1", stopB, base + 4*60*1000, 0.5, 3.0, 1.0, 1.0, "operator_trip", 1.0},
			{"2602", "L1", "1", stopC, base + 8*60*1000, 4.0, 1.0, 0.0, 6.5, "operator_trip", 0.0},
			{"2602", "L1", "1", stopD, base + 12*60*1000, 7.5, 1.0, 1.0, nil, nil, nil},
			{"2603", "l2", "2", stopA, base + 16*60*1000, 1.5, 2.0, 1.0, nil, "", nil},
			{"2603", "L2", "2", stopB, base + 75*60*1000, 6.0, 2.0, 1.0, 5.5, "operator_trip", nil},
		}
		for _, r := range clean {
			if _, err := h.run(`
				INSERT INTO delay_logs (vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, is_realtime, is_delayed, timestamp, direction, agency_id, mode)
				VALUES (?, ?, ?, 'Mataró Bus', ?, ?, ?, ?, ?, ?, '0', 'mataro', 'bus')`,
				r.veh, r.lineID, r.line, r.stop, r.stop, r.delay, r.isRt, boolToFloat(r.delay > 3), r.ts); err != nil {
				return err
			}
			if includeVisits {
				if _, err := h.run(`
					INSERT INTO stop_visits (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, measured_delay_mins, measured_method, trip_agrees, source, agency_id, mode)
					VALUES (?, ?, '0', ?, ?, ?, ?, ?, ?, ?, ?, ?, 'live', 'mataro', 'bus')`,
					r.veh, r.line, r.stop, r.ts-15000, r.ts, r.delay, r.samples, r.isRt, r.measDelay, r.measMethod, r.tripAgrees); err != nil {
					return err
				}
			}
		}

		// 2. Trip relink stretch on L1 (bus 2675): stale +25 -> +24 -> +1 collapse.
		if _, err := h.run(`
			INSERT INTO delay_logs (vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, is_realtime, is_delayed, timestamp, direction, agency_id, mode)
			VALUES
			  ('2675', '1', 'L1', 'Mataró Bus', ?, ?, 25, 1, 1, ?, '0', 'mataro', 'bus'),
			  ('2675', '1', 'L1', 'Mataró Bus', ?, ?, 24, 1, 1, ?, '0', 'mataro', 'bus'),
			  ('2675', '1', 'L1', 'Mataró Bus', ?, ?, 1,  1, 0, ?, '0', 'mataro', 'bus')`,
			stopA, stopA, base+20*60*1000,
			stopB, stopB, base+22*60*1000,
			stopC, stopC, base+25*60*1000); err != nil {
			return err
		}
		if includeVisits {
			if _, err := h.run(`
				INSERT INTO stop_visits (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, source, agency_id, mode)
				VALUES
				  ('2675', 'L1', '0', ?, ?, ?, 25, 2, 1, 'live', 'mataro', 'bus'),
				  ('2675', 'L1', '0', ?, ?, ?, 1,  1, 1, 'live', 'mataro', 'bus')`,
				stopA, base+20*60*1000-5000, base+20*60*1000+1000,
				stopC, base+25*60*1000-5000, base+25*60*1000+1000); err != nil {
				return err
			}
		}

		// 3. Telemetry anomalies: depot stop and 03:15 off-hours.
		if _, err := h.run(`
			INSERT INTO delay_logs (vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, is_realtime, is_delayed, timestamp, direction, agency_id, mode)
			VALUES
			  ('2680', '1', 'L1', 'Mataró Bus', 'DEP', 'Cotxeres Mataró', 20, 1, 1, ?, '0', 'mataro', 'bus'),
			  ('2681', '1', 'L1', 'Mataró Bus', ?, ?, 18, 1, 1, ?, '0', 'mataro', 'bus')`,
			base+30*60*1000, stopA, stopA, nightTs); err != nil {
			return err
		}
		if includeVisits {
			if _, err := h.run(`
				INSERT INTO stop_visits (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, source, agency_id, mode)
				VALUES
				  ('2680', 'L1', '0', 'Cotxeres Mataró', ?, ?, 20, 1, 1, 'live', 'mataro', 'bus'),
				  ('2681', 'L1', '0', ?, ?, ?, 18, 1, 1, 'live', 'mataro', 'bus')`,
				base+30*60*1000-1000, base+30*60*1000, stopA, nightTs-1000, nightTs); err != nil {
				return err
			}
		}

		// 4. Edge-case NULLs: NULL vehicle_id, NULL stop_name, NULL first_ts.
		if _, err := h.run(`
			INSERT INTO delay_logs (vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, is_realtime, is_delayed, timestamp, direction, agency_id, mode)
			VALUES
			  (NULL, '1', 'L1', 'Mataró Bus', 'SN', NULL, 2.0, 1, 0, ?, NULL, 'mataro', 'bus'),
			  ('2685', 'CAT_GEN_3', 'L3', 'Mataró Bus', 'S3', ?, 5.5, 1, 1, ?, '0', 'mataro', 'bus')`,
			base+35*60*1000, stopB, base+36*60*1000); err != nil {
			return err
		}
		if includeVisits {
			if _, err := h.run(`
				INSERT INTO stop_visits (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, source, agency_id, mode)
				VALUES
				  ('', 'L1', NULL, '', ?, ?, 2.0, 1, 1, 'live', 'mataro', 'bus'),
				  ('2675', 'L1', '0', ?, ?, ?, 6.0, 1, 1, 'live', 'mataro', 'bus')`,
				base+35*60*1000, base+35*60*1000, stopB, base+19*60*1000, base+20*60*1000); err != nil {
				return err
			}
		}

		// 5. Non-Mataró row that must never be included.
		if _, err := h.run(`
			INSERT INTO delay_logs (vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, is_realtime, is_delayed, timestamp, direction, agency_id, mode)
			VALUES ('fgc-1', '1', 'L1', 'FGC', 'S1', 'Sarrià', 30, 1, 1, ?, '0', 'fgc', 'rail')`,
			base+40*60*1000); err != nil {
			return err
		}
		if includeVisits {
			if _, err := h.run(`
				INSERT INTO stop_visits (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, source, agency_id, mode)
				VALUES ('fgc-1', 'L1', '0', 'Sarrià', ?, ?, 30, 1, 1, 'live', 'fgc', 'rail')`,
				base+40*60*1000-1000, base+40*60*1000); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seedSinglePassParityFixture: %v", err)
	}

	return h, monthStr, base - 12*3600*1000, float64(nowMs())
}

// legacyScanJournalismReport runs the pre-optimization serviceFilter + SQL NOT IN
// path for parity verification against the single-pass Go filter.
func legacyScanJournalismReport(r *dbReader, cutoff, until float64, useVisits bool, serviceSQL string) (*journalismScan, error) {
	sc := &journalismScan{
		monitoredLines: map[string]struct{}{},
		lines:          map[sql.NullString]*journalismLineAgg{},
		agencies:       map[sql.NullString]*journalismAgencyAgg{},
		stopHours:      map[journalismStopHourKey]*journalismStopHourAgg{},
		allStops:       map[journalismStopKey]*journalismStopAgg{},
		comp:           newCompAccumulator(),
	}
	var hourCache madridHourCache

	ingest := func(agency, lineCode, recLineID, stopID, stopName sql.NullString, hourOfDay string, hourIdx int,
		delay, onTime, early, late, severe, rawSampleCount, nonRt float64, hasMax bool) {
		sc.totalArrivals++
		sc.delaySum += delay
		if hasMax && (!sc.hasMax || delay > sc.maxDelay) {
			sc.maxDelay = delay
			sc.hasMax = true
		}
		sc.totalOnTime += onTime
		sc.totalEarly += early
		sc.totalLate += late
		sc.totalSevere += severe
		sc.nonRealtimeSamples += nonRt
		sc.rawSampleCount += rawSampleCount
		if lineCode.Valid {
			sc.monitoredLines[lineCode.String] = struct{}{}
		}
		la := sc.lines[lineCode]
		if la == nil {
			la = &journalismLineAgg{
				lineCode: nullStrToAny(lineCode),
				agency:   nullStrToAny(agency),
			}
			sc.lines[lineCode] = la
		}
		la.cnt++
		la.rawSampleCount += rawSampleCount
		la.delaySum += delay
		if hasMax && (!la.hasMax || delay > la.maxDelay) {
			la.maxDelay = delay
			la.hasMax = true
		}
		la.onTime += onTime
		la.early += early
		la.late += late

		aa := sc.agencies[agency]
		if aa == nil {
			aa = &journalismAgencyAgg{agency: nullStrToAny(agency), lines: map[string]struct{}{}}
			sc.agencies[agency] = aa
		}
		aa.cnt++
		aa.rawSampleCount += rawSampleCount
		aa.delaySum += delay
		aa.onTime += onTime
		aa.early += early
		aa.late += late
		if lineCode.Valid {
			aa.lines[lineCode.String] = struct{}{}
		}

		if hourIdx < 5 {
			return
		}

		stopKey := journalismStopKey{agency: agency, recLineID: recLineID, stopID: stopID}
		shk := journalismStopHourKey{hour: uint8(hourIdx), stop: stopKey}
		sha := sc.stopHours[shk]
		if sha == nil {
			sha = &journalismStopHourAgg{
				hourOfDay:      hourOfDay,
				stopId:         nullStrToAny(stopID),
				recordedLineId: nullStrToAny(recLineID),
				stopName:       nullStrToAny(stopName),
				stopNameNS:     stopName,
				lineCode:       nullStrToAny(lineCode),
				lineCodeNS:     lineCode,
				agency:         nullStrToAny(agency),
			}
			sc.stopHours[shk] = sha
		} else {
			if next := nullStrMax(sha.stopNameNS, stopName); next != sha.stopNameNS {
				sha.stopNameNS = next
				sha.stopName = nullStrToAny(next)
			}
			if next := nullStrMax(sha.lineCodeNS, lineCode); next != sha.lineCodeNS {
				sha.lineCodeNS = next
				sha.lineCode = nullStrToAny(next)
			}
		}
		sha.cnt++
		sha.delaySum += delay
		if hasMax && (!sha.hasMax || delay > sha.maxDelay) {
			sha.maxDelay = delay
			sha.hasMax = true
		}
		sha.severe += severe

		asa := sc.allStops[stopKey]
		if asa == nil {
			asa = &journalismStopAgg{
				stopId:         nullStrToAny(stopID),
				recordedLineId: nullStrToAny(recLineID),
				stopName:       nullStrToAny(stopName),
				stopNameNS:     stopName,
				lineCode:       nullStrToAny(lineCode),
				lineCodeNS:     lineCode,
				agency:         nullStrToAny(agency),
			}
			sc.allStops[stopKey] = asa
		} else {
			if next := nullStrMax(asa.stopNameNS, stopName); next != asa.stopNameNS {
				asa.stopNameNS = next
				asa.stopName = nullStrToAny(next)
			}
			if next := nullStrMax(asa.lineCodeNS, lineCode); next != asa.lineCodeNS {
				asa.lineCodeNS = next
				asa.lineCode = nullStrToAny(next)
			}
		}
		asa.cnt++
		asa.rawSampleCount += rawSampleCount
		asa.delaySum += delay
		if hasMax && (!asa.hasMax || delay > asa.maxDelay) {
			asa.maxDelay = delay
			asa.hasMax = true
		}
		asa.severe += severe

		ha := sc.hours[hourIdx]
		if ha == nil {
			ha = &journalismHourAgg{hourOfDay: hourOfDay}
			sc.hours[hourIdx] = ha
		}
		ha.cnt++
		ha.rawSampleCount += rawSampleCount
		ha.delaySum += delay
		if hasMax && (!ha.hasMax || delay > ha.maxDelay) {
			ha.maxDelay = delay
			ha.hasMax = true
		}
		ha.onTime += onTime
		ha.early += early
		ha.late += late
		ha.severe += severe
	}

	if useVisits {
		where := `WHERE last_ts >= ? AND last_ts <= ? AND ` + validDelaySQL + mataroVisitsScopeSQL + serviceSQL
		mataroVisitAgency := sql.NullString{String: "Mataró Bus (Avanza)", Valid: true}
		rows, cancel, err := r.queryRows(`
			SELECT line_code, stop_name, last_ts, delay_mins, sample_count, is_realtime, measured_delay_mins, measured_method, trip_agrees
			FROM stop_visits `+where, cutoff, until)
		if err != nil {
			return nil, err
		}
		defer cancel()
		defer rows.Close()
		var lineCode, stopName, measMethod sql.NullString
		var ts, delayVal, sampleCount, isRt, measDelay, tripAgrees numScan
		for rows.Next() {
			if err := rows.Scan(&lineCode, &stopName, &ts, &delayVal, &sampleCount, &isRt, &measDelay, &measMethod, &tripAgrees); err != nil {
				return nil, err
			}
			_, hourOfDay, hourIdx, err := hourCache.lookupFloat(ts.f, ts.valid)
			if err != nil {
				return nil, err
			}
			delay := delayVal.f
			ot, ea, la, sv := classifyPunctuality(delay)
			var nonRt float64
			if isRt.valid && isRt.f == 0 {
				nonRt = sampleCount.f
			}
			recLineID := lineCode
			if lineCode.Valid && len(lineCode.String) > 0 && (lineCode.String[0] == 'L' || lineCode.String[0] == 'l') {
				recLineID = sql.NullString{String: lineCode.String[1:], Valid: true}
			}
			ingest(mataroVisitAgency, lineCode, recLineID, stopName, stopName, hourOfDay, hourIdx,
				delay, ot, ea, la, sv, sampleCount.f, nonRt, delayVal.valid)
			if measMethod.Valid && measMethod.String == "operator_trip" && measDelay.valid {
				var agreed, checked, confirmed float64
				if math.Abs(delay-measDelay.f) <= 1 {
					agreed = 1
				}
				if tripAgrees.valid {
					checked = 1
					if tripAgrees.f == 1 {
						confirmed = 1
					}
				}
				var compUpper any
				if lineCode.Valid {
					compUpper = jsUpper(lineCode.String)
				}
				sc.comp.add(compUpper, float64(hourIdx), 1, delay, measDelay.f, measDelay.f-delay, agreed, checked, confirmed)
			}
		}
		return sc, rows.Err()
	}

	where := `WHERE timestamp >= ? AND timestamp <= ? AND ` + validDelaySQL + mataroScopeSQL + serviceSQL
	rows, cancel, err := r.queryRows(`
		SELECT agency, line_code, line_id, stop_id, stop_name, timestamp, delay_mins, is_realtime
		FROM delay_logs `+where, cutoff, until)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer rows.Close()
	var agency, lineCode, lineID, stopID, stopName sql.NullString
	var ts, delayVal, isRt numScan
	for rows.Next() {
		if err := rows.Scan(&agency, &lineCode, &lineID, &stopID, &stopName, &ts, &delayVal, &isRt); err != nil {
			return nil, err
		}
		_, hourOfDay, hourIdx, err := hourCache.lookupFloat(ts.f, ts.valid)
		if err != nil {
			return nil, err
		}
		delay := delayVal.f
		ot, ea, la, sv := classifyPunctuality(delay)
		var nonRt float64
		if isRt.valid && isRt.f == 0 {
			nonRt = 1
		}
		ingest(agency, lineCode, lineID, stopID, stopName, hourOfDay, hourIdx,
			delay, ot, ea, la, sv, 1, nonRt, delayVal.valid)
	}
	return sc, rows.Err()
}

// legacyScanMonthlyReport runs the pre-optimization serviceFilter + SQL NOT IN
// path for parity verification against the single-pass Go filter.
func legacyScanMonthlyReport(r *dbReader, tbl, tsCol, where string, startTs, endTs, effectiveEndTs float64) (*monthlyScan, error) {
	sc := &monthlyScan{
		monitoredLines:     map[string]struct{}{},
		lineAggs:           map[sql.NullString]*monthlyLineAgg{},
		stopAggs:           map[sql.NullString]*monthlyStopAgg{},
		activeFeedHourKeys: map[string]struct{}{},
	}
	rows, cancel, err := r.queryRows(`SELECT line_code, stop_name, `+tsCol+`, delay_mins FROM `+tbl+` `+where, startTs, endTs)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer rows.Close()
	var hourCache madridHourCache
	var lineCode, stopName sql.NullString
	var tsVal, delayVal numScan
	for rows.Next() {
		if err := rows.Scan(&lineCode, &stopName, &tsVal, &delayVal); err != nil {
			return nil, err
		}
		hourKey, hourStr, hourIdx, err := hourCache.lookupFloat(tsVal.f, tsVal.valid)
		if err != nil {
			return nil, err
		}
		delay := delayVal.f
		ot, ea, la, sv := classifyPunctuality(delay)
		sc.overall.addRow(delay, ot, ea, la, sv, delayVal.valid)
		if lineCode.Valid {
			sc.monitoredLines[lineCode.String] = struct{}{}
		}
		lineAgg := sc.lineAggs[lineCode]
		if lineAgg == nil {
			lineAgg = &monthlyLineAgg{lineCode: nullStrToAny(lineCode)}
			sc.lineAggs[lineCode] = lineAgg
		}
		lineAgg.agg.addRow(delay, ot, ea, la, sv, delayVal.valid)
		ha := sc.hourAggs[hourIdx]
		if ha == nil {
			ha = &monthlyHourAgg{hourStr: hourStr}
			sc.hourAggs[hourIdx] = ha
		}
		ha.agg.addRow(delay, ot, ea, la, sv, delayVal.valid)
		sa := sc.stopAggs[stopName]
		if sa == nil {
			sa = &monthlyStopAgg{stopName: nullStrToAny(stopName), lines: map[string]struct{}{}}
			sc.stopAggs[stopName] = sa
		}
		sa.agg.addRow(delay, ot, ea, la, sv, delayVal.valid)
		if lineCode.Valid {
			sa.lines[lineCode.String] = struct{}{}
		}
		if tsVal.f < effectiveEndTs && hourKey != "" {
			sc.activeFeedHourKeys[hourKey] = struct{}{}
		}
	}
	return sc, rows.Err()
}

func TestAnalyticsSinglePassZeroTempTablesAndSingleScan(t *testing.T) {
	h, monthStr, _, _ := seedSinglePassParityFixture(t, true)

	checkEndpoint := func(t *testing.T, name string, fn func()) {
		t.Helper()
		var queries []string
		var stopVisitsScans int
		h.queryHook = func(q string) {
			queries = append(queries, q)
			u := strings.ToUpper(strings.Join(strings.Fields(q), " "))
			if strings.Contains(u, "RELINK_WINDOWS") {
				t.Errorf("%s referenced temp.relink_windows: %s", name, q)
			}
			if strings.Contains(u, "EXCLUDED_VISITS") || strings.Contains(u, "EXCLUDED_LOGS") {
				t.Errorf("%s referenced temp.excluded_* table: %s", name, q)
			}
			if strings.HasPrefix(u, "SELECT ") && strings.Contains(u, "FROM STOP_VISITS") &&
				!(strings.HasPrefix(u, "SELECT 1 FROM STOP_VISITS") && strings.HasSuffix(u, "LIMIT 1")) {
				stopVisitsScans++
			}
		}
		fn()
		h.queryHook = nil

		if stopVisitsScans > 1 {
			t.Errorf("%s executed %d full stop_visits scans, want <= 1", name, stopVisitsScans)
		}
		if len(queries) == 0 {
			t.Errorf("%s executed no SQL queries", name)
		}
	}

	t.Run("journalismReport_visits", func(t *testing.T) {
		checkEndpoint(t, "journalismReport(visits)", func() {
			rep, err := h.journalismReport(48.0, nil)
			if err != nil {
				t.Fatalf("journalismReport: %v", err)
			}
			if asObj(rep.Get("summary")).Num("totalRecordedArrivals") <= 0 {
				t.Fatalf("expected non-zero arrivals")
			}
		})
	})

	t.Run("monthlyReport_visits", func(t *testing.T) {
		checkEndpoint(t, "monthlyReport(visits)", func() {
			rep, err := h.monthlyReport(monthStr)
			if err != nil {
				t.Fatalf("monthlyReport: %v", err)
			}
			if asObj(rep.Get("summary")).Num("totalVisits") <= 0 {
				t.Fatalf("expected non-zero visits")
			}
		})
	})

	t.Run("getLineDelayStats_visits", func(t *testing.T) {
		checkEndpoint(t, "getLineDelayStats(visits)", func() {
			res := h.getLineDelayStats("L1", 48.0, "1")
			if res.Num("totalVisits") <= 0 {
				t.Fatalf("expected non-zero line stats")
			}
		})
	})

	t.Run("getDelayIncidents_all_and_single", func(t *testing.T) {
		checkEndpoint(t, "getDelayIncidents(ALL)", func() {
			res := h.getDelayIncidents(O("lineCode", "ALL", "hours", 48.0, "limit", 20.0, "minDelay", 5.0))
			if res == nil {
				t.Fatalf("nil incidents response")
			}
		})
		checkEndpoint(t, "getDelayIncidents(L1)", func() {
			res := h.getDelayIncidents(O("lineCode", "L1", "hours", 48.0, "limit", 20.0, "minDelay", 5.0))
			if res == nil {
				t.Fatalf("nil incidents response")
			}
		})
	})

	// Also verify EXPLAIN QUERY PLAN for single-pass getLineDelayStats scan queries.
	t.Run("getLineDelayStats_explain_plan", func(t *testing.T) {
		rdr, err := h.acquireReader()
		if err != nil {
			t.Fatalf("acquireReader: %v", err)
		}
		defer rdr.close()
		cand := buildLineStatsCandidates("L1", "1")
		until := float64(nowMs())
		cutoff := until - 48*3600*1000

		vq, vargs := lineDelayStatsStopVisitsScanQuery(cand.visitLineCodes, cutoff, until)
		vplan := explainPlanLines(t, rdr, vq, vargs...)
		if strings.Contains(strings.ToUpper(vplan), "EXCLUDED_VISITS") || strings.Contains(strings.ToUpper(vplan), "TEMP B-TREE") {
			t.Errorf("unexpected stop_visits scan plan:\n%s", vplan)
		}
		lq, largs := lineDelayStatsDelayLogsScanQuery("line_code", cand.logLineCodes, cutoff, until)
		lplan := explainPlanLines(t, rdr, lq, largs...)
		if strings.Contains(strings.ToUpper(lplan), "EXCLUDED_LOGS") || strings.Contains(strings.ToUpper(lplan), "TEMP B-TREE") {
			t.Errorf("unexpected delay_logs scan plan:\n%s", lplan)
		}
	})
}

func TestAnalyticsSinglePassParityWithLegacyServiceFilter(t *testing.T) {
	t.Run("journalism_and_monthly_visits_and_logs", func(t *testing.T) {
		for _, includeVisits := range []bool{true, false} {
			mode := "logs"
			if includeVisits {
				mode = "visits"
			}
			t.Run(mode, func(t *testing.T) {
				h, monthStr, cutoff, until := seedSinglePassParityFixture(t, includeVisits)
				mr := getMadridMonthRange(monthStr)
				effectiveEndTs := math.Min(until, mr.EndTs)

				rdr, err := h.acquireReader()
				if err != nil {
					t.Fatalf("acquireReader: %v", err)
				}
				defer rdr.close()

				// Journalism scan parity
				idx, err := rdr.prepareRelinkIndex(serviceFilterOpts{since: cutoff, until: until})
				if err != nil {
					t.Fatalf("prepareRelinkIndex: %v", err)
				}
				gotJ, err := rdr.scanJournalismReport(cutoff, until, includeVisits, idx)
				if err != nil {
					t.Fatalf("scanJournalismReport: %v", err)
				}
				tblOpt := []string{"logs"}
				if includeVisits {
					tblOpt = []string{"visits"}
				}
				sf, err := rdr.serviceFilter(serviceFilterOpts{since: cutoff, until: until, tables: tblOpt})
				if err != nil {
					t.Fatalf("serviceFilter: %v", err)
				}
				svcSQL := sf.logs
				if includeVisits {
					svcSQL = sf.visits
				}
				wantJ, err := legacyScanJournalismReport(rdr, cutoff, until, includeVisits, svcSQL)
				if err != nil {
					t.Fatalf("legacyScanJournalismReport: %v", err)
				}
				if gotJ.totalArrivals != wantJ.totalArrivals ||
					gotJ.delaySum != wantJ.delaySum ||
					gotJ.maxDelay != wantJ.maxDelay ||
					gotJ.hasMax != wantJ.hasMax ||
					gotJ.totalOnTime != wantJ.totalOnTime ||
					gotJ.totalEarly != wantJ.totalEarly ||
					gotJ.totalLate != wantJ.totalLate ||
					gotJ.totalSevere != wantJ.totalSevere ||
					gotJ.nonRealtimeSamples != wantJ.nonRealtimeSamples ||
					gotJ.rawSampleCount != wantJ.rawSampleCount ||
					len(gotJ.lines) != len(wantJ.lines) ||
					len(gotJ.allStops) != len(wantJ.allStops) ||
					len(gotJ.stopHours) != len(wantJ.stopHours) {
					t.Fatalf("journalism scan (%s) parity mismatch:\ngot:  %+v\nwant: %+v", mode, gotJ, wantJ)
				}

				// Monthly scan parity
				tbl, tsCol, scopeSQL := "delay_logs", "timestamp", mataroScopeSQL
				if includeVisits {
					tbl, tsCol, scopeSQL = "stop_visits", "last_ts", mataroVisitsScopeSQL
				}
				idxM, err := rdr.prepareRelinkIndex(serviceFilterOpts{since: mr.StartTs, until: effectiveEndTs})
				if err != nil {
					t.Fatalf("prepareRelinkIndex(monthly): %v", err)
				}
				whereNew := `WHERE ` + tsCol + ` >= ? AND ` + tsCol + ` < ? AND ` + validDelaySQL + scopeSQL
				gotM, err := rdr.scanMonthlyReport(tbl, tsCol, whereNew, mr.StartTs, effectiveEndTs, effectiveEndTs, includeVisits, idxM)
				if err != nil {
					t.Fatalf("scanMonthlyReport: %v", err)
				}
				sfM, err := rdr.serviceFilter(serviceFilterOpts{since: mr.StartTs, until: effectiveEndTs, tables: tblOpt})
				if err != nil {
					t.Fatalf("serviceFilter(monthly): %v", err)
				}
				svcM := sfM.logs
				if includeVisits {
					svcM = sfM.visits
				}
				whereOld := whereNew + svcM
				wantM, err := legacyScanMonthlyReport(rdr, tbl, tsCol, whereOld, mr.StartTs, effectiveEndTs, effectiveEndTs)
				if err != nil {
					t.Fatalf("legacyScanMonthlyReport: %v", err)
				}
				if gotM.overall != wantM.overall ||
					len(gotM.monitoredLines) != len(wantM.monitoredLines) ||
					len(gotM.lineAggs) != len(wantM.lineAggs) ||
					len(gotM.stopAggs) != len(wantM.stopAggs) ||
					len(gotM.activeFeedHourKeys) != len(wantM.activeFeedHourKeys) {
					t.Fatalf("monthly scan (%s) parity mismatch:\ngot:  %+v\nwant: %+v", mode, gotM.overall, wantM.overall)
				}
			})
		}
	})

	t.Run("line_delay_stats_visits_logs_by_code_and_by_id", func(t *testing.T) {
		h, _, cutoff, until := seedSinglePassParityFixture(t, true)
		rdr, err := h.acquireReader()
		if err != nil {
			t.Fatalf("acquireReader: %v", err)
		}
		defer rdr.close()

		for _, tc := range []struct {
			name   string
			code   string
			lineID string
			delVis bool
		}{
			{"L1_visits", "L1", "1", false},
			{"L1_logs_by_code", "L1", "1", true},
			{"L3_logs_by_id", "L3", "CAT_GEN_3", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cand := buildLineStatsCandidates(tc.code, tc.lineID)
				idx, err := rdr.prepareRelinkIndex(serviceFilterOpts{
					since: cutoff, until: until, lineCodes: cand.logLineCodes, lineIDs: cand.logLineIDs,
				})
				if err != nil {
					t.Fatalf("prepareRelinkIndex: %v", err)
				}
				sf, err := rdr.serviceFilter(serviceFilterOpts{
					since: cutoff, until: until, lineCodes: cand.logLineCodes, lineIDs: cand.logLineIDs,
				})
				if err != nil {
					t.Fatalf("serviceFilter: %v", err)
				}

				if !tc.delVis {
					got, err := rdr.scanLineDelayStatsVisits(cand.visitLineCodes, cutoff, until, idx)
					if err != nil {
						t.Fatalf("scanLineDelayStatsVisits: %v", err)
					}
					q, args := lineDelayStatsStopVisitsQuery(cand.visitLineCodes, cutoff, until, sf.visits)
					want, err := rdr.get(q, args...)
					if err != nil {
						t.Fatalf("legacy visits query: %v", err)
					}
					if string(toJSON(got)) != string(toJSON(want)) {
						t.Fatalf("line stats visits parity mismatch:\ngot:  %s\nwant: %s", toJSON(got), toJSON(want))
					}
					return
				}

				gotCode, err := rdr.scanLineDelayStatsLogs("line_code", cand.logLineCodes, cutoff, until, idx)
				if err != nil {
					t.Fatalf("scanLineDelayStatsLogs(code): %v", err)
				}
				qCode, argsCode := lineDelayStatsDelayLogsByCodeQuery(cand.logLineCodes, cutoff, until, sf.logs)
				wantCode, err := rdr.get(qCode, argsCode...)
				if err != nil {
					t.Fatalf("legacy logs by code query: %v", err)
				}
				if string(toJSON(gotCode)) != string(toJSON(wantCode)) {
					t.Fatalf("line stats logs by code parity mismatch:\ngot:  %s\nwant: %s", toJSON(gotCode), toJSON(wantCode))
				}

				gotID, err := rdr.scanLineDelayStatsLogs("line_id", cand.logLineIDs, cutoff, until, idx)
				if err != nil {
					t.Fatalf("scanLineDelayStatsLogs(id): %v", err)
				}
				qID, argsID := lineDelayStatsDelayLogsByIDQuery(cand.logLineIDs, cutoff, until, sf.logs)
				wantID, err := rdr.get(qID, argsID...)
				if err != nil {
					t.Fatalf("legacy logs by id query: %v", err)
				}
				if string(toJSON(gotID)) != string(toJSON(wantID)) {
					t.Fatalf("line stats logs by id parity mismatch:\ngot:  %s\nwant: %s", toJSON(gotID), toJSON(wantID))
				}
			})
		}
	})

	t.Run("all_visits_excluded_fallback_to_logs", func(t *testing.T) {
		h, _, _, _ := seedSinglePassParityFixture(t, false)
		now := float64(nowMs())
		// Insert only a depot stop_visit so the LIMIT 1 probe sees a visit,
		// inline filtering excludes it (totalArrivals == 0), and journalismReport falls back to delay_logs.
		if _, err := h.run(`
			INSERT INTO stop_visits (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, source, agency_id, mode)
			VALUES ('2699', 'L1', '0', 'Cotxeres Mataró', ?, ?, 15, 1, 1, 'live', 'mataro', 'bus')`,
			now-10*60*1000, now-9*60*1000); err != nil {
			t.Fatalf("insert depot visit: %v", err)
		}
		var tempRefs int
		h.queryHook = func(q string) {
			u := strings.ToUpper(q)
			if strings.Contains(u, "EXCLUDED_") || strings.Contains(u, "RELINK_WINDOWS") {
				tempRefs++
			}
		}
		rep, err := h.journalismReport(48.0, nil)
		h.queryHook = nil
		if err != nil {
			t.Fatalf("journalismReport fallback: %v", err)
		}
		if tempRefs != 0 {
			t.Fatalf("fallback path touched temp tables %d times, want 0", tempRefs)
		}
		if asObj(rep.Get("summary")).Num("totalRecordedArrivals") <= 0 {
			t.Fatalf("expected non-zero arrivals after fallback to delay_logs, got %s", toJSON(rep.Get("summary")))
		}
	})

	t.Run("incidents_stop_visits_counts_parity", func(t *testing.T) {
		h, _, cutoff, until := seedSinglePassParityFixture(t, true)
		rdr, err := h.acquireReader()
		if err != nil {
			t.Fatalf("acquireReader: %v", err)
		}
		defer rdr.close()

		sc := lineScope{since: cutoff, until: until, lineWhereSQL: mataroScopeSQL}
		ph, err := rdr.findPhantomStretches(sc)
		if err != nil {
			t.Fatalf("findPhantomStretches: %v", err)
		}
		allWindowsIdx := newAnomalyIndex(ph.windows, "staleFromTs", "staleToTs")
		if err := rdr.setRelinkWindows(ph.windows); err != nil {
			t.Fatalf("setRelinkWindows: %v", err)
		}
		vf, err := rdr.serviceFilter(serviceFilterOpts{since: cutoff, until: until, tables: []string{"visits"}, windowsReady: true})
		if err != nil {
			t.Fatalf("serviceFilter: %v", err)
		}

		const minDelay = 5.0
		// Legacy grouped SQL counts
		legacyTotal := 0.0
		legacyStops := map[string]float64{}
		legacyHours := map[string][2]float64{}
		err = rdr.each(`
			SELECT stop_name, madrid_hour(last_ts) as hourOfDay, COUNT(*) as visits, SUM(CASE WHEN delay_mins >= ? THEN 1 ELSE 0 END) as lateCnt
			FROM stop_visits
			WHERE last_ts >= ? AND last_ts <= ? AND `+validDelaySQL+mataroVisitsScopeSQL+vf.visits+`
			GROUP BY stop_name, hourOfDay`, []any{minDelay, cutoff, until}, func(_ []string, vals []any) bool {
			v := jsNumber(vals[2])
			l := jsNumber(vals[3])
			legacyTotal += v
			if l > 0 {
				legacyStops[valueKey(vals[0])] += l
			}
			hr := jsString(vals[1])
			cur := legacyHours[hr]
			cur[0] += v
			cur[1] += l
			legacyHours[hr] = cur
			return true
		})
		if err != nil {
			t.Fatalf("legacy grouped query: %v", err)
		}

		// Single-pass Go counts
		gotTotal := 0.0
		gotStops := map[string]float64{}
		gotHours := map[string][2]float64{}
		rows, cancel, err := rdr.queryRows(`
			SELECT vehicle_id, line_code, stop_name, first_ts, last_ts, delay_mins
			FROM stop_visits
			WHERE last_ts >= ? AND last_ts <= ? AND `+validDelaySQL+mataroVisitsScopeSQL, cutoff, until)
		if err != nil {
			t.Fatalf("single-pass query: %v", err)
		}
		defer cancel()
		defer rows.Close()
		var hourCache madridHourCache
		var vehicleID, lineCode, stopName sql.NullString
		var firstTs, lastTs, delayVal numScan
		for rows.Next() {
			if err := rows.Scan(&vehicleID, &lineCode, &stopName, &firstTs, &lastTs, &delayVal); err != nil {
				t.Fatalf("scan: %v", err)
			}
			if isVisitRowExcluded(allWindowsIdx, vehicleID, lineCode, stopName, firstTs, lastTs, delayVal) {
				continue
			}
			_, hr, _, err := hourCache.lookupFloat(lastTs.f, lastTs.valid)
			if err != nil {
				t.Fatalf("hourCache: %v", err)
			}
			gotTotal++
			var l float64
			if delayVal.valid && delayVal.f >= minDelay {
				l = 1
				gotStops[valueKey(nullStrToAny(stopName))]++
			}
			cur := gotHours[hr]
			cur[0]++
			cur[1] += l
			gotHours[hr] = cur
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("rows.Err: %v", err)
		}
		if gotTotal != legacyTotal || len(gotStops) != len(legacyStops) || len(gotHours) != len(legacyHours) {
			t.Fatalf("incidents counts parity mismatch: total %v vs %v, stops %v vs %v, hours %v vs %v",
				gotTotal, legacyTotal, gotStops, legacyStops, gotHours, legacyHours)
		}
		for k, v := range legacyStops {
			if gotStops[k] != v {
				t.Fatalf("stop %q count got %v, want %v", k, gotStops[k], v)
			}
		}
		for k, v := range legacyHours {
			if gotHours[k] != v {
				t.Fatalf("hour %q counts got %v, want %v", k, gotHours[k], v)
			}
		}
	})
}

func BenchmarkAnalyticsSinglePass250k(b *testing.B) {
	loadTestSchedules(b)
	h := openSeededTestHistoryDB(b, filepath.Join(b.TempDir(), "single_pass_250k.db"), 6, 30)

	const totalVisits = 250_000
	now := float64(nowMs())
	since := now - 30*24*3600*1000
	lines := []string{"L1", "L2", "L3", "L4", "L5", "L6", "L7", "L8"}
	stops := []string{"Pl. Tereses", "Rodalies", "Parc Central", "La Coma", "Cirera", "Cerdanyola", "Hospital", "Rocafonda"}

	if err := h.withTx(func() error {
		step := (30.0 * 24.0 * 3600.0 * 1000.0) / float64(totalVisits)
		for i := range totalVisits {
			ts := since + float64(i)*step
			line := lines[i%len(lines)]
			veh := fmt.Sprintf("26%02d", i%32)
			stop := stops[i%len(stops)]
			delay := float64((i % 14) - 2)
			if i%500 == 0 {
				stop = "Cotxeres Mataró"
			}
			if _, err := h.run(`
				INSERT INTO stop_visits
				(vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, source, agency_id, mode)
				VALUES (?, ?, '0', ?, ?, ?, ?, 2, 1, 'live', 'mataro', 'bus')`,
				veh, line, stop, ts-15000, ts, delay); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		b.Fatalf("seed 250k stop_visits: %v", err)
	}
	if err := h.exec("ANALYZE"); err != nil {
		b.Fatalf("ANALYZE: %v", err)
	}

	rdr, err := h.acquireReader()
	if err != nil {
		b.Fatalf("acquireReader: %v", err)
	}
	defer rdr.close()

	idx, err := rdr.prepareRelinkIndex(serviceFilterOpts{since: since, until: now})
	if err != nil {
		b.Fatalf("prepareRelinkIndex: %v", err)
	}

	// Verify parity before timing.
	sfVerify, err := rdr.serviceFilter(serviceFilterOpts{since: since, until: now, tables: []string{"visits"}, windowsReady: true})
	if err != nil {
		b.Fatalf("serviceFilter verify: %v", err)
	}
	wantJ, err := legacyScanJournalismReport(rdr, since, now, true, sfVerify.visits)
	if err != nil {
		b.Fatalf("legacy journalism verify: %v", err)
	}
	gotJ, err := rdr.scanJournalismReport(since, now, true, idx)
	if err != nil {
		b.Fatalf("single-pass journalism verify: %v", err)
	}
	if gotJ.totalArrivals != wantJ.totalArrivals || gotJ.delaySum != wantJ.delaySum {
		b.Fatalf("250k journalism parity mismatch: got (%v,%v) want (%v,%v)",
			gotJ.totalArrivals, gotJ.delaySum, wantJ.totalArrivals, wantJ.delaySum)
	}

	whereBase := `WHERE last_ts >= ? AND last_ts < ? AND ` + validDelaySQL + mataroVisitsScopeSQL
	wantM, err := legacyScanMonthlyReport(rdr, "stop_visits", "last_ts", whereBase+sfVerify.visits, since, now, now)
	if err != nil {
		b.Fatalf("legacy monthly verify: %v", err)
	}
	gotM, err := rdr.scanMonthlyReport("stop_visits", "last_ts", whereBase, since, now, now, true, idx)
	if err != nil {
		b.Fatalf("single-pass monthly verify: %v", err)
	}
	if gotM.overall != wantM.overall {
		b.Fatalf("250k monthly parity mismatch: got %+v want %+v", gotM.overall, wantM.overall)
	}

	b.Run("Journalism30d_LegacyServiceFilter", func(b *testing.B) {
		for range b.N {
			sf, err := rdr.serviceFilter(serviceFilterOpts{since: since, until: now, tables: []string{"visits"}, windowsReady: true})
			if err != nil {
				b.Fatal(err)
			}
			if _, err := legacyScanJournalismReport(rdr, since, now, true, sf.visits); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Journalism30d_SinglePass", func(b *testing.B) {
		for range b.N {
			if _, err := rdr.scanJournalismReport(since, now, true, idx); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Monthly30d_LegacyServiceFilter", func(b *testing.B) {
		for range b.N {
			sf, err := rdr.serviceFilter(serviceFilterOpts{since: since, until: now, tables: []string{"visits"}, windowsReady: true})
			if err != nil {
				b.Fatal(err)
			}
			if _, err := legacyScanMonthlyReport(rdr, "stop_visits", "last_ts", whereBase+sf.visits, since, now, now); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Monthly30d_SinglePass", func(b *testing.B) {
		for range b.N {
			if _, err := rdr.scanMonthlyReport("stop_visits", "last_ts", whereBase, since, now, now, true, idx); err != nil {
				b.Fatal(err)
			}
		}
	})
}
