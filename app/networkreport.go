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

// getNetworkReport builds the per-operator blocks for the last `hours`.
// feeds is each poller's live state (gtfsRtFeedStats), for the operator's
// data-status panel.
// sched is each operator's scheduled hours (scheduledHours; missing when its
// timetable is not imported).
func (h *HistoryDB) getNetworkReport(hours float64, feeds map[string]*Obj, sched map[string][]int) (*Obj, error) {
	if !h.ensureOpen() {
		return nil, errors.New("History database unavailable")
	}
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
	addNet := func(a *netAgg, visits, delaySum, maxDelay, early, onTime, late, severe float64, hasMax bool) {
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
	type stopKey struct{ line, stop string }
	type netStopAgg struct {
		line   string
		stop   string
		agg    netAgg
		byHour map[int]*netAgg
	}
	type netOpAgg struct {
		total netAgg
		lines map[string]*netAgg
		stops map[stopKey]*netStopAgg
		hours [24]*netAgg
	}

	opAggs := map[string]*netOpAgg{}
	if len(reportOperators) > 0 {
		var onTimeCases, lateCases strings.Builder
		var args []any
		placeholders := make([]string, len(reportOperators))
		for _, op := range reportOperators {
			onTimeCases.WriteString(" WHEN ? THEN (CASE WHEN delay_mins >= -1 AND delay_mins <= ? THEN 1 ELSE 0 END)")
			args = append(args, op.ID, op.OnTimeMaxMins)
		}
		for _, op := range reportOperators {
			lateCases.WriteString(" WHEN ? THEN (CASE WHEN delay_mins > ? THEN 1 ELSE 0 END)")
			args = append(args, op.ID, op.OnTimeMaxMins)
		}
		args = append(args, railSevereLateMins)
		for i, op := range reportOperators {
			placeholders[i] = "?"
			args = append(args, op.ID)
			opAggs[op.ID] = &netOpAgg{
				lines: map[string]*netAgg{},
				stops: map[stopKey]*netStopAgg{},
			}
		}
		args = append(args, cutoff)

		q := `SELECT agency_id, line_code, stop_name, madrid_hour(last_ts) AS hour,
		    COUNT(*) AS visits, SUM(delay_mins) AS delaySum, MAX(delay_mins) AS maxDelay,
		    SUM(CASE WHEN delay_mins < -1 THEN 1 ELSE 0 END) AS early,
		    SUM(CASE agency_id` + onTimeCases.String() + ` ELSE 0 END) AS onTime,
		    SUM(CASE agency_id` + lateCases.String() + ` ELSE 0 END) AS late,
		    SUM(CASE WHEN delay_mins > ? THEN 1 ELSE 0 END) AS severe
		  FROM stop_visits
		  WHERE agency_id IN (` + strings.Join(placeholders, ", ") + `) AND last_ts >= ? AND ` + validDelaySQL + `
		  GROUP BY agency_id, line_code, stop_name, hour`
		err := h.each(q, args, func(_ []string, vals []any) bool {
			agID := jsString(vals[0])
			oa := opAggs[agID]
			if oa == nil {
				return true
			}
			line := jsString(vals[1])
			stop := jsString(vals[2])
			hr := int(jsNumber(vals[3]))
			visits := jsNumber(or(vals[4], 0.0))
			delaySum := jsNumber(or(vals[5], 0.0))
			hasMax := !isNullish(vals[6])
			maxDelay := jsNumber(or(vals[6], 0.0))
			early := jsNumber(or(vals[7], 0.0))
			onTime := jsNumber(or(vals[8], 0.0))
			late := jsNumber(or(vals[9], 0.0))
			severe := jsNumber(or(vals[10], 0.0))

			addNet(&oa.total, visits, delaySum, maxDelay, early, onTime, late, severe, hasMax)

			la := oa.lines[line]
			if la == nil {
				la = &netAgg{}
				oa.lines[line] = la
			}
			addNet(la, visits, delaySum, maxDelay, early, onTime, late, severe, hasMax)

			sk := stopKey{line, stop}
			sa := oa.stops[sk]
			if sa == nil {
				sa = &netStopAgg{line: line, stop: stop, byHour: map[int]*netAgg{}}
				oa.stops[sk] = sa
			}
			addNet(&sa.agg, visits, delaySum, maxDelay, early, onTime, late, severe, hasMax)
			if hr >= 0 && hr < 24 {
				sha := sa.byHour[hr]
				if sha == nil {
					sha = &netAgg{}
					sa.byHour[hr] = sha
				}
				addNet(sha, visits, delaySum, maxDelay, early, onTime, late, severe, hasMax)

				ha := oa.hours[hr]
				if ha == nil {
					ha = &netAgg{}
					oa.hours[hr] = ha
				}
				addNet(ha, visits, delaySum, maxDelay, early, onTime, late, severe, hasMax)
			}
			return true
		})
		if err != nil {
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
		cancelled, cancelledByLine := h.railCancelCounts(op.ID, cutoff, float64(nowMs()))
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
