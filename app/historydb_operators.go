package main

// Per-operator punctuality for the Dades "Operadors" view (phase 2, slice 3d
// of docs/catalonia-review/REPORT.md). It summarises the stop_visits rows of
// the GTFS-RT operators (Rodalies, FGC); Mataró keeps its own reports,
// whose filters (phantom stretches, service hours) are bus-specific.

import (
	"errors"
	"math"
	"sort"
	"time"
)

// operatorInfo is what the view says about an operator and its data.
type operatorInfo struct {
	ID, Name, Mode string
	ShortName      string // for filters and pills
	// OnTimeMaxMins is the upper bound of "on time" for this mode, in
	// minutes (trains: 5, the usual rail standard; Mataró buses use 3).
	OnTimeMaxMins float64
	// Source explains how a delay is obtained, in the app's language.
	Source string
	// Tier is the data-quality tier of docs/catalonia-review/REPORT.md,
	// section 3: "measured" (vehicle positions or official per-trip delays
	// or predictions), "predicted" (stop-level ETAs only) or "timetable"
	// (no real-time data: no delay statistics). Method says how a delay is
	// obtained: "gps" (positions matched to the timetable), "operator_delay"
	// (the operator publishes each trip's delay) or "operator_prediction"
	// (the operator publishes predicted times; the delay is computed against
	// its official timetable).
	Tier, Method string
}

var reportOperators = []operatorInfo{
	{
		ID: "renfe_rodalies", Name: "Rodalies de Catalunya (Renfe)", ShortName: "Rodalies", Mode: "rail", OnTimeMaxMins: 5, Tier: "measured", Method: "operator_delay",
		Source: "Retard que Renfe publica en temps real (GTFS-RT) per a cada tren, pres a l'estació just quan el tren hi passa. Els valors impossibles (més de 10 min d'avançament o més de 3 h de retard) es descarten i es compten.",
	},
	{
		ID: "fgc", Name: "Ferrocarrils de la Generalitat (FGC)", ShortName: "FGC", Mode: "rail", OnTimeMaxMins: 5, Tier: "measured", Method: "operator_prediction",
		Source: "Hora prevista que FGC publica en temps real (GTFS-RT), comparada amb l'horari oficial publicat (GTFS) a cada estació, just quan el tren hi passa.",
	},
}

type operatorLineAgg struct {
	line     string
	visits   float64
	delaySum float64
	maxDelay float64
	onTime   float64
}

type operatorStationAgg struct {
	station  string
	visits   float64
	delaySum float64
	maxDelay float64
}

// getOperatorReport summarises the last `hours` of stop visits per
// GTFS-RT operator: totals, punctuality buckets, lines and worst stations.
// feeds is the pollers' live state (nil when they are off).
func (h *HistoryDB) getOperatorReport(hours float64, feeds map[string]*Obj) (*Obj, error) {
	if !h.ensureOpen() {
		return O("hours", hours, "operators", []any{}), nil
	}
	cutoff := float64(nowMs()) - hours*3600000
	ops := []any{}
	for _, op := range reportOperators {
		on := op.OnTimeMaxMins
		var (
			visits     float64
			delaySum   float64
			maxDelay   float64
			early      float64
			onTime     float64
			late15     float64
			late30     float64
			late60     float64
			lateOver60 float64
			firstTs    float64
			lastTs     float64
		)
		trips := map[string]struct{}{}
		lineMap := map[string]*operatorLineAgg{}
		stationMap := map[string]*operatorStationAgg{}

		err := h.each(`SELECT line_code, stop_name, vehicle_id, delay_mins, last_ts
		  FROM stop_visits WHERE agency_id = ? AND last_ts >= ? AND `+validDelaySQL,
			[]any{op.ID, cutoff},
			func(_ []string, vals []any) bool {
				lineCode := jsString(vals[0])
				stopName := jsString(vals[1])
				delay := jsNumber(vals[3])
				ts := jsNumber(vals[4])

				if visits == 0 {
					maxDelay = delay
					firstTs = ts
					lastTs = ts
				} else {
					if delay > maxDelay {
						maxDelay = delay
					}
					if ts < firstTs {
						firstTs = ts
					}
					if ts > lastTs {
						lastTs = ts
					}
				}
				visits++
				delaySum += delay
				if !isNullish(vals[2]) {
					trips[jsString(vals[2])] = struct{}{}
				}

				inOnTime := false
				if delay < -1 {
					early++
				} else if delay <= on {
					onTime++
					inOnTime = true
				} else if delay <= 15 {
					late15++
				} else if delay <= 30 {
					late30++
				} else if delay <= 60 {
					late60++
				} else {
					lateOver60++
				}

				la := lineMap[lineCode]
				if la == nil {
					la = &operatorLineAgg{line: lineCode, maxDelay: delay}
					lineMap[lineCode] = la
				} else if delay > la.maxDelay {
					la.maxDelay = delay
				}
				la.visits++
				la.delaySum += delay
				if inOnTime {
					la.onTime++
				}

				sa := stationMap[stopName]
				if sa == nil {
					sa = &operatorStationAgg{station: stopName, maxDelay: delay}
					stationMap[stopName] = sa
				} else if delay > sa.maxDelay {
					sa.maxDelay = delay
				}
				sa.visits++
				sa.delaySum += delay
				return true
			})
		if err != nil {
			return nil, err
		}

		round1 := func(v float64) float64 {
			return jsRound(v*10) / 10
		}
		var (
			avgDelayVal   any
			maxDelayVal   any
			onTimePctVal  any
			earlyPctVal   any
			firstTsVal    any
			lastTsVal     any
			earlyVal      any
			onTimeVal     any
			late15Val     any
			late30Val     any
			late60Val     any
			lateOver60Val any
		)
		if visits > 0 {
			avgDelayVal = round1(delaySum / visits)
			maxDelayVal = maxDelay
			onTimePctVal = jsRound(onTime*1000/visits) / 10
			earlyPctVal = jsRound(early*1000/visits) / 10
			firstTsVal = firstTs
			lastTsVal = lastTs
			earlyVal = early
			onTimeVal = onTime
			late15Val = late15
			late30Val = late30
			late60Val = late60
			lateOver60Val = lateOver60
		}

		lineAggs := make([]*operatorLineAgg, 0, len(lineMap))
		for _, la := range lineMap {
			lineAggs = append(lineAggs, la)
		}
		sort.Slice(lineAggs, func(i, j int) bool {
			ai := lineAggs[i].delaySum / lineAggs[i].visits
			aj := lineAggs[j].delaySum / lineAggs[j].visits
			if ai != aj {
				return ai > aj
			}
			return lineAggs[i].line < lineAggs[j].line
		})

		// Cancellations the operator announced for trips scheduled to start in
		// the window (railcancel.go), per line.
		cancelled, cancelledByLine := h.railCancelCounts(op.ID, cutoff, float64(nowMs()))
		lineRows := make([]any, 0, len(lineAggs))
		for _, l := range lineAggs {
			lineOnTime := jsRound(l.onTime*1000/l.visits) / 10
			lineRows = append(lineRows, O(
				"line", l.line, "visits", l.visits,
				"avgDelay", round1(l.delaySum/l.visits), "maxDelay", l.maxDelay,
				"onTimePct", lineOnTime,
				"cancelled", cancelledByLine[l.line],
			))
		}
		// A line whose every train in the window was cancelled has no visits.
		var onlyCancelled []string
		for code := range cancelledByLine {
			if _, ok := lineMap[code]; !ok {
				onlyCancelled = append(onlyCancelled, code)
			}
		}
		sort.Strings(onlyCancelled)
		for _, code := range onlyCancelled {
			lineRows = append(lineRows, O("line", code, "visits", 0.0, "avgDelay", nil, "maxDelay", nil, "onTimePct", nil, "cancelled", cancelledByLine[code]))
		}

		stationAggs := make([]*operatorStationAgg, 0, len(stationMap))
		for _, sa := range stationMap {
			if sa.visits >= 3 {
				stationAggs = append(stationAggs, sa)
			}
		}
		sort.Slice(stationAggs, func(i, j int) bool {
			ai := stationAggs[i].delaySum / stationAggs[i].visits
			aj := stationAggs[j].delaySum / stationAggs[j].visits
			if ai != aj {
				return ai > aj
			}
			return stationAggs[i].station < stationAggs[j].station
		})
		if len(stationAggs) > 10 {
			stationAggs = stationAggs[:10]
		}
		stationRows := make([]any, 0, len(stationAggs))
		for _, s := range stationAggs {
			stationRows = append(stationRows, O(
				"station", s.station, "visits", s.visits,
				"avgDelay", round1(s.delaySum/s.visits), "maxDelay", s.maxDelay,
			))
		}
		var feed any = nil
		if f := feeds[op.ID]; f != nil {
			feed = f
		}
		ops = append(ops, O(
			"id", op.ID, "name", op.Name, "shortName", op.ShortName, "mode", op.Mode,
			"onTimeMaxMins", on,
			"source", op.Source,
			"tier", op.Tier, "method", op.Method,
			"visits", visits, "trips", float64(len(trips)),
			"cancelled", cancelled,
			"avgDelay", avgDelayVal, "maxDelay", maxDelayVal,
			"onTimePct", onTimePctVal, "earlyPct", earlyPctVal,
			"buckets", O(
				"early", earlyVal, "onTime", onTimeVal,
				"late15", late15Val, "late30", late30Val,
				"late60", late60Val, "lateOver60", lateOver60Val,
			),
			"firstTs", firstTsVal, "lastTs", lastTsVal,
			"lines", lineRows, "worstStations", stationRows,
			"feed", feed,
		))
	}
	ops = append(ops, liveDelaysLive.operatorReports(hours, feeds, time.UnixMilli(nowMs()))...)
	return O("hours", hours, "generatedAt", float64(nowMs()), "operators", ops), nil
}

// gtfsRtFeedStats is the pollers' live state per operator, for the report
// (empty when the pollers are off). Called on the worker, which owns them.
func gtfsRtFeedStats() map[string]*Obj {
	out := map[string]*Obj{}
	for _, p := range gtfsRtPollers {
		s := p.snap.Load()
		p.mu.Lock()
		o := O(
			"live", true,
			"implausibleDropped", float64(p.implausible),
			"visitsClosed", float64(p.closedVisits),
		)
		p.mu.Unlock()
		if s != nil {
			o.Set("vehiclesNow", float64(len(s.Vehicles)))
			o.Set("fetchAgeSec", math.Round(time.Since(s.FetchedAt).Seconds()))
			o.Set("vehiclesError", strOrNil(s.VehiclesErr))
			o.Set("tripUpdatesError", strOrNil(s.TripsErr))
		}
		out[p.src.AgencyID] = o
	}
	return out
}

func strOrNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// getOperatorLineReport is one GTFS-RT line's punctuality in the last
// `hours`: per station and per hour of the day (Europe/Madrid). Stations
// come back unordered; the server puts them in line order.
func (h *HistoryDB) getOperatorLineReport(agencyID, line string, hours float64) (*Obj, error) {
	var op *operatorInfo
	for i := range reportOperators {
		if reportOperators[i].ID == agencyID {
			op = &reportOperators[i]
		}
	}
	if op == nil {
		return nil, errors.New("Unknown operator")
	}
	empty := O("agencyId", agencyID, "line", line, "hours", hours, "visits", 0.0, "stations", []any{}, "byHour", []any{})
	if !h.ensureOpen() {
		return empty, nil
	}
	on := op.OnTimeMaxMins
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
	stations, err := h.all(`SELECT stop_name AS station, COUNT(*) AS visits, AVG(delay_mins) AS avgDelay,
	    MAX(delay_mins) AS maxDelay,
	    SUM(CASE WHEN delay_mins >= -1 AND delay_mins <= ? THEN 1 ELSE 0 END) AS onTime
	  FROM stop_visits WHERE agency_id = ? AND line_code = ? AND last_ts >= ? AND `+validDelaySQL+`
	  GROUP BY stop_name`, on, agencyID, line, cutoff)
	if err != nil {
		return nil, err
	}
	total := 0.0
	stationRows := []any{}
	for _, s := range stations {
		total += jsNumber(s.Get("visits"))
		stationRows = append(stationRows, O(
			"station", s.Get("station"), "visits", s.Get("visits"),
			"avgDelay", round1(s.Get("avgDelay")), "maxDelay", s.Get("maxDelay"),
			"onTimePct", pct(s.Get("onTime"), s.Get("visits")),
		))
	}
	hoursRows, err := h.all(`SELECT madrid_hour(last_ts) AS hour, COUNT(*) AS visits, AVG(delay_mins) AS avgDelay,
	    SUM(CASE WHEN delay_mins >= -1 AND delay_mins <= ? THEN 1 ELSE 0 END) AS onTime
	  FROM stop_visits WHERE agency_id = ? AND line_code = ? AND last_ts >= ? AND `+validDelaySQL+`
	  GROUP BY madrid_hour(last_ts) ORDER BY madrid_hour(last_ts)`, on, agencyID, line, cutoff)
	if err != nil {
		return nil, err
	}
	byHour := []any{}
	for _, r := range hoursRows {
		byHour = append(byHour, O(
			"hour", r.Get("hour"), "visits", r.Get("visits"),
			"avgDelay", round1(r.Get("avgDelay")), "onTimePct", pct(r.Get("onTime"), r.Get("visits")),
		))
	}
	empty.Set("visits", total)
	empty.Set("onTimeMaxMins", on)
	empty.Set("stations", stationRows)
	empty.Set("byHour", byHour)
	return empty, nil
}

// getRailLineStats is the line header's summary for a train line over the
// last hours: the shape the single-line view reads for Mataró's lines
// (totalVisits, avgDelayMins, latePct), with the operator's on-time bound
// (rail: late means more than OnTimeMaxMins). Early is below -1 min, as in
// the Dades train report. nil when the operator is unknown or nothing was
// recorded.
func (h *HistoryDB) getRailLineStats(agencyID, line string, hours float64) (*Obj, error) {
	var op *operatorInfo
	for i := range reportOperators {
		if reportOperators[i].ID == agencyID {
			op = &reportOperators[i]
		}
	}
	if op == nil || !h.ensureOpen() {
		return nil, nil
	}
	on := op.OnTimeMaxMins
	r, err := h.get(`SELECT COUNT(*) AS n, AVG(delay_mins) AS avgDelay, MAX(delay_mins) AS maxDelay,
	    SUM(CASE WHEN delay_mins > ? THEN 1 ELSE 0 END) AS late,
	    SUM(CASE WHEN delay_mins < -1 THEN 1 ELSE 0 END) AS early,
	    SUM(CASE WHEN delay_mins >= -1 AND delay_mins <= ? THEN 1 ELSE 0 END) AS onTime
	  FROM stop_visits WHERE agency_id = ? AND line_code = ? AND last_ts >= ? AND `+validDelaySQL,
		on, on, agencyID, line, float64(nowMs())-hours*3600000)
	if err != nil || r == nil {
		return nil, err
	}
	n := jsNumber(r.Get("n"))
	if !(n > 0) {
		return nil, nil
	}
	pct := func(v any) any { return jsRound(jsNumber(v)*1000/n) / 10 }
	late, early, onTime := pct(r.Get("late")), pct(r.Get("early")), pct(r.Get("onTime"))
	return O(
		"totalVisits", n,
		"avgDelayMins", jsRound(jsNumber(r.Get("avgDelay"))*10)/10,
		"maxDelayMins", r.Get("maxDelay"),
		"latePct", late,
		"earlyPct", early,
		"onTimePct", onTime,
		"onTimeMaxMins", on,
		"source", "gtfsrt_trip_update",
	), nil
}
