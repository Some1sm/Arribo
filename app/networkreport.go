package main

// /api/analytics/network?hours=24|48|168: the train operators' figures in
// the shapes of the Dades bus report blocks (historydb_report.go), so the
// page can list every mode in the same tables and charts instead of only
// Mataró's buses: the operator comparison (agencyStats), the most delayed
// lines (rankingMostDelayed), the stops with most delay and their per-hour
// heatmap (allStopDelays) and the delay by hour of the day (hourlyDelays).
//
// Each operator keeps its own rules and says so: rail is on time up to
// OnTimeMaxMins (5) and "severely late" beyond railSevereLateMins (15);
// Mataró's buses use 3 and 5 (anomalies.go). The figures come from the
// station visits the operators' trip updates produce; what only exists for
// buses (GPS gaps, the operator-vs-GPS contrast) is not invented here.

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"
)

const (
	railSevereLateMins    = 15 // a train this late is "severely late" (the report's late30 bucket and beyond)
	railBottleneckAvgMins = 5  // a station is a bottleneck from this average delay...
	railBottleneckSevere  = 20 // ...or this share (%) of severely late visits
	railNetworkStops      = 100
	railNetworkMinVisits  = 3
)

type netAgg struct {
	visits   float64
	delaySum float64
	maxDelay float64
	hasMax   bool
	early    float64
	onTime   float64
	late     float64
	severe   float64
}

func addNet(a *netAgg, visits, delaySum, maxDelay, early, onTime, late, severe float64, hasMax bool) {
	a.visits += visits
	a.delaySum += delaySum
	if hasMax && (!a.hasMax || maxDelay > a.maxDelay) {
		a.maxDelay = maxDelay
		a.hasMax = true
	}
	a.early += early
	a.onTime += onTime
	a.late += late
	a.severe += severe
}

type netStopKey struct{ line, stop string }

type netStopAgg struct {
	line   string
	stop   string
	agg    netAgg
	byHour map[int]*netAgg
}

type netOpAgg struct {
	total netAgg
	lines map[string]*netAgg
	stops map[netStopKey]*netStopAgg
	hours [24]*netAgg
}

func addNetLineHour(oa *netOpAgg, line string, hr int, visits, delaySum, maxDelay, early, onTime, late, severe float64, hasMax bool) {
	addNet(&oa.total, visits, delaySum, maxDelay, early, onTime, late, severe, hasMax)
	la := oa.lines[line]
	if la == nil {
		la = &netAgg{}
		oa.lines[line] = la
	}
	addNet(la, visits, delaySum, maxDelay, early, onTime, late, severe, hasMax)
	if hr >= 0 && hr < 24 {
		ha := oa.hours[hr]
		if ha == nil {
			ha = &netAgg{}
			oa.hours[hr] = ha
		}
		addNet(ha, visits, delaySum, maxDelay, early, onTime, late, severe, hasMax)
	}
}

func addNetStopHour(oa *netOpAgg, line, stop string, hr int, visits, delaySum, maxDelay, severe float64, hasMax bool) {
	sk := netStopKey{line, stop}
	sa := oa.stops[sk]
	if sa == nil {
		sa = &netStopAgg{line: line, stop: stop, byHour: map[int]*netAgg{}}
		oa.stops[sk] = sa
	}
	addNet(&sa.agg, visits, delaySum, maxDelay, 0, 0, 0, severe, hasMax)
	if hr >= 0 && hr < 24 {
		sha := sa.byHour[hr]
		if sha == nil {
			sha = &netAgg{}
			sa.byHour[hr] = sha
		}
		addNet(sha, visits, delaySum, maxDelay, 0, 0, 0, severe, hasMax)
	}
}

func classifyNetDelay(delay, onTimeMax float64) (early, onTime, late, severe float64) {
	if delay < -1 {
		early = 1
	} else if delay <= onTimeMax {
		onTime = 1
	} else {
		late = 1
	}
	if delay > railSevereLateMins {
		severe = 1
	}
	return
}

func nullStrJS(s sql.NullString) string {
	if s.Valid {
		return s.String
	}
	return "null"
}

func addNetworkStopVisit(
	opAggs map[string]*netOpAgg,
	opOnTime map[string]float64,
	includeLines, includeStops bool,
	agID, line, stop string,
	delay, ts float64,
) {
	oa := opAggs[agID]
	if oa == nil {
		return
	}
	hr := madridTime(int64(ts)).Hour()
	early, onTime, late, severe := classifyNetDelay(delay, opOnTime[agID])
	if includeLines {
		addNetLineHour(oa, line, hr, 1, delay, delay, early, onTime, late, severe, true)
	}
	if includeStops {
		addNetStopHour(oa, line, stop, hr, 1, delay, delay, severe, true)
	}
}

// scanNetworkStopVisits streams stop_visits rows into opAggs via typed
// queryRows scans. When includeStops is true, rows carry 5 columns
// (agency_id, line_code, stop_name, delay_mins, last_ts); when false, rows
// carry 4 columns (agency_id, line_code, delay_mins, last_ts).
func scanNetworkStopVisits(
	r *dbReader,
	q string,
	args []any,
	opAggs map[string]*netOpAgg,
	opOnTime map[string]float64,
	includeLines, includeStops bool,
) error {
	rows, cancel, err := r.queryRows(q, args...)
	if err != nil {
		return err
	}
	defer cancel()
	defer rows.Close()

	var (
		agIDNS, lineNS, stopNS sql.NullString
		delayVal, tsVal        numScan
	)
	for rows.Next() {
		if includeStops {
			if err := rows.Scan(&agIDNS, &lineNS, &stopNS, &delayVal, &tsVal); err != nil {
				return err
			}
		} else {
			if err := rows.Scan(&agIDNS, &lineNS, &delayVal, &tsVal); err != nil {
				return err
			}
		}
		if !agIDNS.Valid {
			continue
		}
		addNetworkStopVisit(opAggs, opOnTime, includeLines, includeStops,
			agIDNS.String, nullStrJS(lineNS), nullStrJS(stopNS), delayVal.f, tsVal.f)
	}
	return rows.Err()
}

// networkStopVisitScanner returns a row callback for stop_visits rows.
func networkStopVisitScanner(
	opAggs map[string]*netOpAgg,
	opOnTime map[string]float64,
	includeLines, includeStops bool,
) func([]string, []any) bool {
	return func(_ []string, vals []any) bool {
		agID := jsString(vals[0])
		line := jsString(vals[1])
		var stop string
		var delay, ts float64
		if includeStops {
			stop = jsString(vals[2])
			delay = jsNumber(vals[3])
			ts = jsNumber(vals[4])
		} else {
			delay = jsNumber(vals[2])
			ts = jsNumber(vals[3])
		}
		addNetworkStopVisit(opAggs, opOnTime, includeLines, includeStops, agID, line, stop, delay, ts)
		return true
	}
}

// getNetworkReport builds the per-operator blocks for the last `hours`.
// feeds is each poller's live state (gtfsRtFeedStats), for the operator's
// data-status panel.
// sched is each operator's scheduled hours (scheduledHours; missing when its
// timetable is not imported).
func (h *HistoryDB) getNetworkReport(hours float64, feeds map[string]*Obj, sched map[string][]int) (*Obj, error) {
	return h.getNetworkReportCtx(context.Background(), hours, feeds, sched)
}

func (h *HistoryDB) getNetworkReportCtx(ctx context.Context, hours float64, feeds map[string]*Obj, sched map[string][]int) (*Obj, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if !h.ensureOpen() {
		return nil, errors.New("History database unavailable")
	}
	r, err := h.acquireReaderCtx(ctx)
	if err != nil {
		return nil, err
	}
	defer r.close()
	cutoff := float64(nowMs()) - hours*3600000
	round1 := func(v any) any {
		if isNullish(v) {
			return nil
		}
		return jsRound(jsNumber(v)*10) / 10
	}
	pct := func(part, total any) any {
		n := jsNumber(total)
		if !(n > 0) {
			return nil
		}
		return jsRound(jsNumber(part)*1000/n) / 10
	}

	opAggs := map[string]*netOpAgg{}
	opOnTime := map[string]float64{}
	placeholders := make([]string, len(reportOperators))
	opIDs := make([]any, len(reportOperators))
	for i, op := range reportOperators {
		opAggs[op.ID] = &netOpAgg{
			lines: map[string]*netAgg{},
			stops: map[netStopKey]*netStopAgg{},
		}
		opOnTime[op.ID] = op.OnTimeMaxMins
		placeholders[i] = "?"
		opIDs[i] = op.ID
	}
	inPlaceholders := strings.Join(placeholders, ", ")
	parseHour2 := func(s string) int {
		if len(s) == 2 && s[0] >= '0' && s[0] <= '9' && s[1] >= '0' && s[1] <= '9' {
			return int(s[0]-'0')*10 + int(s[1]-'0')
		}
		return -1
	}

	type cancelCounts struct {
		total  float64
		byLine map[string]float64
	}
	opCancels := make(map[string]cancelCounts, len(reportOperators))

	if len(reportOperators) > 0 {
		if err := r.withDeferredTx(func() error {
			lastID, err := r.railRollupLastID()
			if err != nil {
				return err
			}
			stationLastID, err := r.railStationHourlyLastID()
			if err != nil {
				return err
			}

			if lastID == 0 || stationLastID == 0 {
				// Fallback before initial rollup (or on existing databases before
				// the first hourly fold backfills rail_hourly_station_stats):
				// single stop_visits scan across all rail operators, computing hours in Go.
				args := append(append([]any{}, opIDs...), cutoff)
				err := scanNetworkStopVisits(r, `SELECT agency_id, line_code, stop_name, delay_mins, last_ts
				  FROM stop_visits
				  WHERE agency_id IN (`+inPlaceholders+`) AND last_ts >= ? AND `+validDelaySQL,
					args, opAggs, opOnTime, true, true)
				if err != nil {
					return err
				}
			} else {
				maxID, err := r.stopVisitsMaxID()
				if err != nil {
					return err
				}
				cutoffHour, hourBoundaryEnd := railHourCutoff(cutoff)

				// 1. Folded full Madrid hours for lines, totals, and hourlyDelays.
				hourlyArgs := append(append([]any{}, opIDs...), cutoffHour)
				err = func() error {
					rows, cancel, err := r.queryRows(`SELECT agency_id, line_code, substr(date_hour, 12, 2) AS hour,
					    SUM(visits) AS visits, SUM(delay_sum) AS delay_sum, MAX(max_delay) AS max_delay,
					    SUM(early) AS early, SUM(on_time) AS on_time,
					    SUM(late15 + late30 + late60 + late_over60) AS late,
					    SUM(late30 + late60 + late_over60) AS severe
					  FROM rail_hourly_stats INDEXED BY idx_rail_hourly_agency_hour
					  WHERE agency_id IN (`+inPlaceholders+`) AND date_hour > ?
					  GROUP BY agency_id, line_code, substr(date_hour, 12, 2)`, hourlyArgs...)
					if err != nil {
						return err
					}
					defer cancel()
					defer rows.Close()
					var (
						agIDNS, lineNS, hourNS                                  sql.NullString
						visits, delaySum, maxDelay, early, onTime, late, severe numScan
					)
					for rows.Next() {
						if err := rows.Scan(&agIDNS, &lineNS, &hourNS, &visits, &delaySum, &maxDelay, &early, &onTime, &late, &severe); err != nil {
							return err
						}
						if !agIDNS.Valid {
							continue
						}
						oa := opAggs[agIDNS.String]
						if oa == nil || !(visits.f > 0) {
							continue
						}
						addNetLineHour(oa, nullStrJS(lineNS), parseHour2(hourNS.String),
							visits.f, delaySum.f, maxDelay.f, early.f, onTime.f, late.f, severe.f, maxDelay.valid)
					}
					return rows.Err()
				}()
				if err != nil {
					return err
				}

				// 2. Folded full Madrid hours for stations and allStopDelays[].hourly.
				err = func() error {
					rows, cancel, err := r.queryRows(`SELECT agency_id, line_code, stop_name, substr(date_hour, 12, 2) AS hour,
					    SUM(visits) AS visits, SUM(delay_sum) AS delay_sum, MAX(max_delay) AS max_delay,
					    SUM(severe) AS severe
					  FROM rail_hourly_station_stats INDEXED BY idx_rail_hourly_station_agency_hour
					  WHERE agency_id IN (`+inPlaceholders+`) AND date_hour > ?
					  GROUP BY agency_id, line_code, stop_name, substr(date_hour, 12, 2)`, hourlyArgs...)
					if err != nil {
						return err
					}
					defer cancel()
					defer rows.Close()
					var (
						agIDNS, lineNS, stopNS, hourNS     sql.NullString
						visits, delaySum, maxDelay, severe numScan
					)
					for rows.Next() {
						if err := rows.Scan(&agIDNS, &lineNS, &stopNS, &hourNS, &visits, &delaySum, &maxDelay, &severe); err != nil {
							return err
						}
						if !agIDNS.Valid {
							continue
						}
						oa := opAggs[agIDNS.String]
						if oa == nil || !(visits.f > 0) {
							continue
						}
						addNetStopHour(oa, nullStrJS(lineNS), nullStrJS(stopNS), parseHour2(hourNS.String),
							visits.f, delaySum.f, maxDelay.f, severe.f, maxDelay.valid)
					}
					return rows.Err()
				}()
				if err != nil {
					return err
				}

				if lastID == stationLastID {
					// 3. Shared partial cutoff hour boundary (id <= lastID).
					boundaryArgs := append(append([]any{}, opIDs...), cutoff, hourBoundaryEnd, lastID)
					err = scanNetworkStopVisits(r, `SELECT agency_id, line_code, stop_name, delay_mins, last_ts
					  FROM stop_visits
					  WHERE agency_id IN (`+inPlaceholders+`) AND last_ts >= ? AND last_ts < ? AND id <= ? AND `+validDelaySQL,
						boundaryArgs, opAggs, opOnTime, true, true)
					if err != nil {
						return err
					}
					// 4. Shared unrolled tail (id > lastID).
					if maxID > lastID {
						tailArgs := append([]any{lastID}, opIDs...)
						tailArgs = append(tailArgs, cutoff)
						err = scanNetworkStopVisits(r, `SELECT agency_id, line_code, stop_name, delay_mins, last_ts
						  FROM stop_visits
						  WHERE id > ? AND +agency_id IN (`+inPlaceholders+`) AND last_ts >= ? AND `+validDelaySQL,
							tailArgs, opAggs, opOnTime, true, true)
						if err != nil {
							return err
						}
					}
				} else {
					// Divergent cursors: scan boundary and tail separately per rollup watermark.
					lineBoundaryArgs := append(append([]any{}, opIDs...), cutoff, hourBoundaryEnd, lastID)
					err = scanNetworkStopVisits(r, `SELECT agency_id, line_code, delay_mins, last_ts
					  FROM stop_visits
					  WHERE agency_id IN (`+inPlaceholders+`) AND last_ts >= ? AND last_ts < ? AND id <= ? AND `+validDelaySQL,
						lineBoundaryArgs, opAggs, opOnTime, true, false)
					if err != nil {
						return err
					}
					if maxID > lastID {
						lineTailArgs := append([]any{lastID}, opIDs...)
						lineTailArgs = append(lineTailArgs, cutoff)
						err = scanNetworkStopVisits(r, `SELECT agency_id, line_code, delay_mins, last_ts
						  FROM stop_visits
						  WHERE id > ? AND +agency_id IN (`+inPlaceholders+`) AND last_ts >= ? AND `+validDelaySQL,
							lineTailArgs, opAggs, opOnTime, true, false)
						if err != nil {
							return err
						}
					}
					stationBoundaryArgs := append(append([]any{}, opIDs...), cutoff, hourBoundaryEnd, stationLastID)
					err = scanNetworkStopVisits(r, `SELECT agency_id, line_code, stop_name, delay_mins, last_ts
					  FROM stop_visits
					  WHERE agency_id IN (`+inPlaceholders+`) AND last_ts >= ? AND last_ts < ? AND id <= ? AND `+validDelaySQL,
						stationBoundaryArgs, opAggs, opOnTime, false, true)
					if err != nil {
						return err
					}
					if maxID > stationLastID {
						stationTailArgs := append([]any{stationLastID}, opIDs...)
						stationTailArgs = append(stationTailArgs, cutoff)
						err = scanNetworkStopVisits(r, `SELECT agency_id, line_code, stop_name, delay_mins, last_ts
						  FROM stop_visits
						  WHERE id > ? AND +agency_id IN (`+inPlaceholders+`) AND last_ts >= ? AND `+validDelaySQL,
							stationTailArgs, opAggs, opOnTime, false, true)
						if err != nil {
							return err
						}
					}
				}
			}

			cancelTo := float64(nowMs())
			for _, op := range reportOperators {
				cancelled, cancelledByLine := r.railCancelCounts(op.ID, cutoff, cancelTo)
				opCancels[op.ID] = cancelCounts{total: cancelled, byLine: cancelledByLine}
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}

	ops := []any{}
	for _, op := range reportOperators {
		on := op.OnTimeMaxMins
		oa := opAggs[op.ID]
		visits := oa.total.visits
		var totalAvg, totalMax any
		if visits > 0 {
			totalAvg = round1(oa.total.delaySum / visits)
			if oa.total.hasMax {
				totalMax = oa.total.maxDelay
			}
		}
		stats := O(
			"agency", op.Name, "agencyId", op.ID, "mode", op.Mode,
			"totalVisits", visits, "totalSamples", visits,
			"linesCount", float64(len(oa.lines)),
			"avgDelay", totalAvg, "maxDelay", totalMax,
			"onTimePct", pct(oa.total.onTime, visits),
			"earlyPct", pct(oa.total.early, visits),
			"latePct", pct(oa.total.late, visits),
			"severeLatePct", pct(oa.total.severe, visits),
		)

		type lineEntry struct {
			code string
			agg  *netAgg
		}
		lineEntries := make([]lineEntry, 0, len(oa.lines))
		for code, la := range oa.lines {
			lineEntries = append(lineEntries, lineEntry{code: code, agg: la})
		}
		sort.Slice(lineEntries, func(i, j int) bool {
			ai := lineEntries[i].agg.delaySum / lineEntries[i].agg.visits
			aj := lineEntries[j].agg.delaySum / lineEntries[j].agg.visits
			if ai != aj {
				return ai > aj
			}
			return lineEntries[i].code < lineEntries[j].code
		})
		cc := opCancels[op.ID]
		cancelled, cancelledByLine := cc.total, cc.byLine
		stats.Set("cancelled", cancelled)
		lines := make([]any, 0, len(lineEntries))
		for _, le := range lineEntries {
			n := le.agg.visits
			var maxD any
			if le.agg.hasMax {
				maxD = le.agg.maxDelay
			}
			lines = append(lines, O(
				"cancelled", cancelledByLine[le.code],
				"lineCode", le.code, "agency", op.ShortName, "agencyId", op.ID,
				"visitCount", n, "sampleCount", n,
				"avgDelay", round1(le.agg.delaySum/n), "maxDelay", maxD,
				"onTimePercentage", pct(le.agg.onTime, n),
				"earlyPercentage", pct(le.agg.early, n),
				"latePercentage", pct(le.agg.late, n),
			))
		}

		stopEntries := make([]*netStopAgg, 0, len(oa.stops))
		for _, sa := range oa.stops {
			if sa.agg.visits >= railNetworkMinVisits {
				stopEntries = append(stopEntries, sa)
			}
		}
		sort.Slice(stopEntries, func(i, j int) bool {
			ai := stopEntries[i].agg.delaySum / stopEntries[i].agg.visits
			aj := stopEntries[j].agg.delaySum / stopEntries[j].agg.visits
			if ai != aj {
				return ai > aj
			}
			if stopEntries[i].agg.maxDelay != stopEntries[j].agg.maxDelay {
				return stopEntries[i].agg.maxDelay > stopEntries[j].agg.maxDelay
			}
			if stopEntries[i].line != stopEntries[j].line {
				return stopEntries[i].line < stopEntries[j].line
			}
			return stopEntries[i].stop < stopEntries[j].stop
		})
		if len(stopEntries) > railNetworkStops {
			stopEntries = stopEntries[:railNetworkStops]
		}
		stops := make([]any, 0, len(stopEntries))
		for _, sa := range stopEntries {
			n := sa.agg.visits
			avg := round1(sa.agg.delaySum / n)
			severe := pct(sa.agg.severe, n)
			var maxD any
			if sa.agg.hasMax {
				maxD = sa.agg.maxDelay
			}
			row := make([]any, 0, 24)
			for hr := 0; hr < 24; hr++ {
				cell := O("hour", padStart(numToString(float64(hr)), 2, "0"), "sampleCount", 0.0, "avgDelay", nil, "maxDelay", nil, "severeLatePct", nil)
				if c := sa.byHour[hr]; c != nil {
					var cMax any
					if c.hasMax {
						cMax = c.maxDelay
					}
					cell.Set("sampleCount", c.visits)
					cell.Set("avgDelay", round1(c.delaySum/c.visits))
					cell.Set("maxDelay", cMax)
					cell.Set("severeLatePct", pct(c.severe, c.visits))
				}
				row = append(row, cell)
			}
			o := O(
				"stopId", sa.stop, "stopName", sa.stop, "lineCode", sa.line,
				"agency", op.ShortName, "agencyId", op.ID,
				"arrivalCount", n, "visitCount", n, "sampleCount", n,
				"avgDelay", avg, "maxDelay", maxD, "severeLatePct", severe,
				"isBottleneck", jsNumber(avg) >= railBottleneckAvgMins || jsNumber(severe) >= railBottleneckSevere,
				"hourly", row,
			)
			stops = append(stops, o)
		}

		hours24 := make([]any, 0, 24)
		for hr := 0; hr < 24; hr++ {
			hh := padStart(numToString(float64(hr)), 2, "0")
			next := padStart(numToString(float64((hr+1)%24)), 2, "0")
			o := O("hour", hh, "timeWindow", hh+":00 - "+next+":00", "visitCount", 0.0, "sampleCount", 0.0,
				"avgDelay", nil, "maxDelay", nil, "onTimePercentage", nil, "earlyPercentage", nil,
				"latePercentage", nil, "severeLatePercentage", nil)
			if r := oa.hours[hr]; r != nil {
				n := r.visits
				var hMax any
				if r.hasMax {
					hMax = r.maxDelay
				}
				o.Set("visitCount", n)
				o.Set("sampleCount", n)
				o.Set("avgDelay", round1(r.delaySum/n))
				o.Set("maxDelay", hMax)
				o.Set("onTimePercentage", pct(r.onTime, n))
				o.Set("earlyPercentage", pct(r.early, n))
				o.Set("latePercentage", pct(r.late, n))
				o.Set("severeLatePercentage", pct(r.severe, n))
			}
			hours24 = append(hours24, o)
		}

		ops = append(ops, O(
			"agencyId", op.ID, "agency", op.Name, "shortName", op.ShortName, "mode", op.Mode,
			"tier", op.Tier, "method", op.Method,
			"onTimeMaxMins", on, "severeLateMins", float64(railSevereLateMins),
			"bottleneckRule", O("avgDelayMins", float64(railBottleneckAvgMins), "severeLatePct", float64(railBottleneckSevere)),
			"agencyStats", stats,
			"rankingMostDelayed", lines,
			"allStopDelays", stops,
			"hourlyDelays", hours24,
			// Only buses have these: Arribo! measures bus passes from GPS
			// against the operator's own delay, and records GPS losses.
			// Trains are timed from the operator's trip updates alone.
			"delayMeasurementComparison", nil,
			"gpsGaps", nil,
			// The live feed (nil: polling is off) and the bound past which a
			// train's position counts as stale, for the data-status panel.
			"feed", feedOrNil(feeds, op.ID),
			"staleAfterSec", trainStaleAfter(op.ID),
			"scheduledHours", hoursOrNil(sched, op.ID),
		))
	}
	ops = append(ops, liveDelaysLive.networkReports(hours, feeds, time.UnixMilli(nowMs()))...)
	// Operators with no visits in the period come last, in registry order.
	sort.SliceStable(ops, func(i, j int) bool {
		vi := jsNumber(field(field(ops[i], "agencyStats"), "totalVisits"))
		vj := jsNumber(field(field(ops[j], "agencyStats"), "totalVisits"))
		if (vi > 0) != (vj > 0) {
			return vi > 0
		}
		return vi > vj
	})
	return O("hours", hours, "generatedAt", float64(nowMs()), "operators", ops), nil
}

// hNetwork serves /api/analytics/network. Cached 60 s per period.
func (s *Server) hNetwork(q *xreq, res *xres) error {
	hours := clampHours(qv(q, "hours"), 24, 168)
	key := "network:" + numToString(hours)
	now := float64(nowMs())
	if data, ok := cacheGetFresh(s.operatorCache, key, now); ok {
		res.h.Set("X-Cache", "HIT")
		res.json(spreadAny(O("success", true), data))
		return nil
	}
	data, err := s.singleflightQuery(reqContext(q), "net:"+key, "getNetworkReport", O("hours", hours), 20000)
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false, "operators", []any{}))
		return nil
	}
	// Line colours and openable refs from the catalog the server holds.
	opsList, _ := field(data, "operators").([]any)
	for _, o := range opsList {
		agency := jsString(field(o, "agencyId"))
		v, ok := rtCatalog.Load(agency)
		if !ok {
			continue
		}
		colors := map[string]string{}
		for _, r := range v.(*rtCatalogOp).Lines {
			colors[r.Code] = r.Color
		}
		linesList, _ := field(o, "rankingMostDelayed").([]any)
		for _, l := range linesList {
			lo := l.(*Obj)
			code := jsString(lo.Get("lineCode"))
			lo.Set("lineId", agency+":"+code)
			lo.Set("color", strOrNil(colors[code]))
		}
	}
	s.storeOperatorCache(key, data, now)
	res.h.Set("X-Cache", "MISS")
	res.json(spreadAny(O("success", true), data))
	return nil
}

func feedOrNil(feeds map[string]*Obj, id string) any {
	if f, ok := feeds[id]; ok && f != nil {
		return f
	}
	return nil
}

// hoursOrNil is an operator's scheduled hours as JSON values (nil: unknown).
func hoursOrNil(sched map[string][]int, id string) any {
	hs, ok := sched[id]
	if !ok {
		return nil
	}
	out := make([]any, 0, len(hs))
	for _, h := range hs {
		out = append(out, float64(h))
	}
	return out
}
