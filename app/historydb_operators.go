package main

// Per-operator punctuality for the Dades "Operadors" view (phase 2, slice 3d
// of docs/catalonia-review/REPORT.md). It summarises the stop_visits rows of
// the GTFS-RT operators (Rodalies, FGC); Mataró keeps its own reports,
// whose filters (phantom stretches, service hours) are bus-specific.

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"time"

	"arribo/internal/sqlitec"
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

// delayTally sums up visits as an operator's report shows them.
type delayTally struct {
	visits, delaySum, maxDelay                        float64
	early, onTime, late15, late30, late60, lateOver60 float64
	firstTs, lastTs                                   float64
}

func (t *delayTally) add(delay, ts, onTimeMax float64) {
	if t.visits == 0 {
		t.maxDelay, t.firstTs, t.lastTs = delay, ts, ts
	} else {
		t.maxDelay, t.firstTs, t.lastTs = max(t.maxDelay, delay), min(t.firstTs, ts), max(t.lastTs, ts)
	}
	t.visits++
	t.delaySum += delay
	switch {
	case delay < -1:
		t.early++
	case delay <= onTimeMax:
		t.onTime++
	case delay <= 15:
		t.late15++
	case delay <= 30:
		t.late30++
	case delay <= 60:
		t.late60++
	default:
		t.lateOver60++
	}
}

func (t *delayTally) merge(o *delayTally) {
	if !(o.visits > 0) {
		return
	}
	if t.visits == 0 {
		*t = *o
		return
	}
	t.maxDelay, t.firstTs, t.lastTs = max(t.maxDelay, o.maxDelay), min(t.firstTs, o.firstTs), max(t.lastTs, o.lastTs)
	t.visits += o.visits
	t.delaySum += o.delaySum
	t.early += o.early
	t.onTime += o.onTime
	t.late15 += o.late15
	t.late30 += o.late30
	t.late60 += o.late60
	t.lateOver60 += o.lateOver60
}

// tallyMap keeps a tally per name.
type tallyMap map[string]*delayTally

func (m tallyMap) merge(name string, o *delayTally) {
	if !(o.visits > 0) {
		return
	}
	t := m[name]
	if t == nil {
		t = &delayTally{}
		m[name] = t
	}
	t.merge(o)
}

type namedTally struct {
	name string
	*delayTally
}

// minRateSamples is the fewest observations a ranking or a punctuality figure
// rests on (web: pages/dades/common/sample.ts).
const minRateSamples = 10

// worstFirst lists the tallies with at least minVisits by average delay, those
// with minRateSamples or more ahead of the rest.
func (m tallyMap) worstFirst(minVisits float64) []namedTally {
	out := make([]namedTally, 0, len(m))
	for name, t := range m {
		if t.visits >= minVisits {
			out = append(out, namedTally{name, t})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if ei, ej := out[i].visits >= minRateSamples, out[j].visits >= minRateSamples; ei != ej {
			return ei
		}
		ai, aj := out[i].delaySum/out[i].visits, out[j].delaySum/out[j].visits
		if ai != aj {
			return ai > aj
		}
		return out[i].name < out[j].name
	})
	return out
}

// kindTallies keeps a tally per kind of visit, by its id.
type kindTallies []delayTally

func (k *kindTallies) at(kind *visitKind) *delayTally {
	for len(*k) <= kind.id {
		*k = append(*k, delayTally{})
	}
	return &(*k)[kind.id]
}

// operatorTally is one operator's part of the report.
type operatorTally struct {
	total          delayTally
	lines          tallyMap
	stations       tallyMap
	trips          float64
	lastTs         float64
	hasLastTs      bool
	tripsNotFolded map[int64]struct{} // vehicles
}

func (o *operatorTally) sawTrip(ts float64) {
	if !o.hasLastTs || ts > o.lastTs {
		o.lastTs, o.hasLastTs = ts, true
	}
}

type operatorLineStationAgg struct {
	station  string
	visits   float64
	delaySum float64
	maxDelay float64
	onTime   float64
}

type operatorHourAgg struct {
	visits   float64
	delaySum float64
	onTime   float64
}

func (h *HistoryDB) railRollupLastID() (float64, error) {
	p, err := h.get("SELECT last_id FROM rail_rollup_progress WHERE singleton = 1")
	if err != nil || p == nil {
		return 0, err
	}
	return jsNumber(p.Get("last_id")), nil
}

func (r *dbReader) railRollupLastID() (float64, error) {
	p, err := r.get("SELECT last_id FROM rail_rollup_progress WHERE singleton = 1")
	if err != nil || p == nil {
		return 0, err
	}
	return jsNumber(p.Get("last_id")), nil
}

func (h *HistoryDB) railStationHourlyLastID() (float64, error) {
	p, err := h.get("SELECT last_id FROM rail_station_hourly_progress WHERE singleton = 1")
	if err != nil || p == nil {
		return 0, err
	}
	return jsNumber(p.Get("last_id")), nil
}

func (r *dbReader) railStationHourlyLastID() (float64, error) {
	p, err := r.get("SELECT last_id FROM rail_station_hourly_progress WHERE singleton = 1")
	if err != nil || p == nil {
		return 0, err
	}
	return jsNumber(p.Get("last_id")), nil
}

func (h *HistoryDB) railTripRollupLastID() (float64, error) {
	p, err := h.get("SELECT last_id FROM rail_trip_rollup_progress WHERE singleton = 1")
	if err != nil || p == nil {
		return 0, err
	}
	return jsNumber(p.Get("last_id")), nil
}

func (r *dbReader) railTripRollupLastID() (float64, error) {
	p, err := r.get("SELECT last_id FROM rail_trip_rollup_progress WHERE singleton = 1")
	if err != nil || p == nil {
		return 0, err
	}
	return jsNumber(p.Get("last_id")), nil
}

func (h *HistoryDB) stopVisitsMaxID() (float64, error) {
	r, err := h.get("SELECT COALESCE(MAX(id), 0) AS id FROM visits")
	if err != nil || r == nil {
		return 0, err
	}
	return jsNumber(r.Get("id")), nil
}

func (r *dbReader) stopVisitsMaxID() (float64, error) {
	row, err := r.get("SELECT COALESCE(MAX(id), 0) AS id FROM visits")
	if err != nil || row == nil {
		return 0, err
	}
	return jsNumber(row.Get("id")), nil
}

// railHourCutoff returns the Madrid hour string ("YYYY-MM-DD HH:00") containing
// cutoff and the exact millisecond timestamp where the Madrid wall-clock hour
// first strictly exceeds cutoffHour. Stepping by whole hours handles both
// spring-forward and repeated fall-back (02:00) DST transitions so folded
// date_hour > cutoffHour rows never include visits before cutoff.
func railHourCutoff(cutoff float64) (cutoffHour string, boundaryEnd float64) {
	ms := int64(cutoff)
	cutoffHour = madridTime(ms).Format("2006-01-02 15") + ":00"
	next := time.UnixMilli(ms).UTC().Truncate(time.Hour)
	for {
		next = next.Add(time.Hour)
		if next.In(madrid).Format("2006-01-02 15")+":00" > cutoffHour {
			return cutoffHour, float64(next.UnixMilli())
		}
	}
}

// railDayCutoff returns the Madrid calendar date ("YYYY-MM-DD") containing cutoff
// and the exact millisecond timestamp of 00:00:00 on the following Madrid day.
func railDayCutoff(cutoff float64) (cutoffDate string, boundaryEnd float64) {
	t := madridTime(int64(cutoff))
	cutoffDate = t.Format("2006-01-02")
	y, m, d := t.Date()
	nextDay := time.Date(y, m, d+1, 0, 0, 0, 0, madrid)
	return cutoffDate, float64(nextDay.UnixMilli())
}

// getOperatorReport summarises the last `hours` of stop visits per
// GTFS-RT operator: totals, punctuality buckets, lines and worst stations.
// feeds is the pollers' live state (nil when they are off).
func (h *HistoryDB) getOperatorReport(hours float64, feeds map[string]*Obj) (*Obj, error) {
	return h.getOperatorReportCtx(context.Background(), hours, feeds)
}

func (h *HistoryDB) getOperatorReportCtx(ctx context.Context, hours float64, feeds map[string]*Obj) (*Obj, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if !h.ensureOpen() {
		return O("hours", hours, "operators", []any{}), nil
	}
	r, err := h.acquireReaderCtx(ctx)
	if err != nil {
		return nil, err
	}
	defer r.close()

	cutoff := float64(nowMs()) - hours*3600000
	ops := []any{}
	if err := r.withDeferredTx(func() error {
		tallies, err := r.operatorTallies(cutoff)
		if err != nil {
			return err
		}
		round1 := func(v float64) float64 {
			return jsRound(v*10) / 10
		}
		for _, op := range reportOperators {
			on := op.OnTimeMaxMins
			o := tallies[op.ID]
			visits := o.total.visits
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
				avgDelayVal = round1(o.total.delaySum / visits)
				maxDelayVal = o.total.maxDelay
				onTimePctVal = jsRound(o.total.onTime*1000/visits) / 10
				earlyPctVal = jsRound(o.total.early*1000/visits) / 10
				firstTsVal = o.total.firstTs
				if o.hasLastTs {
					lastTsVal = o.lastTs
				}
				earlyVal = o.total.early
				onTimeVal = o.total.onTime
				late15Val = o.total.late15
				late30Val = o.total.late30
				late60Val = o.total.late60
				lateOver60Val = o.total.lateOver60
			}

			// Cancellations the operator announced for trips scheduled to start in
			// the window (railcancel.go), per line.
			cancelled, cancelledByLine := r.railCancelCounts(op.ID, cutoff, float64(nowMs()))
			lineRows := make([]any, 0, len(o.lines))
			for _, l := range o.lines.worstFirst(0) {
				lineOnTime := jsRound(l.onTime*1000/l.visits) / 10
				lineRows = append(lineRows, O(
					"line", l.name, "visits", l.visits,
					"avgDelay", round1(l.delaySum/l.visits), "maxDelay", l.maxDelay,
					"onTimePct", lineOnTime,
					"cancelled", cancelledByLine[l.name],
				))
			}
			// A line whose every train in the window was cancelled has no visits.
			var onlyCancelled []string
			for code := range cancelledByLine {
				if _, ok := o.lines[code]; !ok {
					onlyCancelled = append(onlyCancelled, code)
				}
			}
			sort.Strings(onlyCancelled)
			for _, code := range onlyCancelled {
				lineRows = append(lineRows, O("line", code, "visits", 0.0, "avgDelay", nil, "maxDelay", nil, "onTimePct", nil, "cancelled", cancelledByLine[code]))
			}

			stationAggs := o.stations.worstFirst(3)
			if len(stationAggs) > 10 {
				stationAggs = stationAggs[:10]
			}
			stationRows := make([]any, 0, len(stationAggs))
			for _, s := range stationAggs {
				stationRows = append(stationRows, O(
					"station", s.name, "visits", s.visits,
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
				"visits", visits, "trips", o.trips,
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
		return nil
	}); err != nil {
		return nil, err
	}
	ops = append(ops, liveDelaysLive.operatorReports(hours, feeds, time.UnixMilli(nowMs()))...)
	return O("hours", hours, "generatedAt", float64(nowMs()), "operators", ops), nil
}

// operatorTallies reads what getOperatorReport shows since cutoff: whole
// Madrid hours (lines) and days (stations) from the rollups, the rest from the
// visits.
func (r *dbReader) operatorTallies(cutoff float64) (map[string]*operatorTally, error) {
	out := map[string]*operatorTally{}
	onTimeMax := map[string]float64{}
	ids := make([]any, 0, len(reportOperators))
	for _, op := range reportOperators {
		out[op.ID] = &operatorTally{lines: tallyMap{}, stations: tallyMap{}, tripsNotFolded: map[int64]struct{}{}}
		onTimeMax[op.ID] = op.OnTimeMaxMins
		ids = append(ids, op.ID)
	}
	ofOperators := " AND agency_id IN (" + strings.TrimSuffix(strings.Repeat("?, ", len(ids)), ", ") + ")"
	lastID, err := r.railRollupLastID()
	if err != nil {
		return nil, err
	}
	var byLine, byStation kindTallies
	flush := func() error {
		kinds, err := r.visitKinds(ofOperators, ids)
		if err != nil {
			return err
		}
		for _, k := range kinds.byID {
			if k == nil {
				continue
			}
			o := out[k.agencyID]
			o.total.merge(byLine.at(k))
			o.lines.merge(k.lineCode.String, byLine.at(k))
			o.stations.merge(k.stopName.String, byStation.at(k))
		}
		return nil
	}
	scope := func(since, until float64) visitScan {
		return visitScan{rowScope: rowScope{since: since, until: until, untilOpen: true, where: ofOperators, args: ids}}
	}

	if lastID == 0 {
		// Nothing folded yet.
		if err := r.eachVisit(scope(cutoff, endOfTime), func(v *visitRow) error {
			o, on := out[v.kind.agencyID], onTimeMax[v.kind.agencyID]
			byLine.at(v.kind).add(v.delay, v.lastTs, on)
			byStation.at(v.kind).add(v.delay, v.lastTs, on)
			o.tripsNotFolded[v.vehicle] = struct{}{}
			o.sawTrip(v.lastTs)
			return nil
		}); err != nil {
			return nil, err
		}
		for _, o := range out {
			o.trips = float64(len(o.tripsNotFolded))
		}
		return out, flush()
	}

	tripLastID, err := r.railTripRollupLastID()
	if err != nil {
		return nil, err
	}
	maxID, err := r.stopVisitsMaxID()
	if err != nil {
		return nil, err
	}
	cutoffHour, hourBoundaryEnd := railHourCutoff(cutoff)
	cutoffDate, dayBoundaryEnd := railDayCutoff(cutoff)

	// Whole hours and days.
	for _, op := range reportOperators {
		o := out[op.ID]
		if err := r.scan(`SELECT line_code, SUM(visits), SUM(delay_sum), MAX(max_delay), SUM(early), SUM(on_time),
		    SUM(late15), SUM(late30), SUM(late60), SUM(late_over60), MIN(first_ts)
		  FROM rail_hourly_stats WHERE agency_id = ? AND date_hour > ? GROUP BY +line_code`,
			[]any{op.ID, cutoffHour}, func(w *sqlitec.Row) bool {
				t := delayTally{
					visits: w.Float(1), delaySum: w.Float(2), maxDelay: w.Float(3), early: w.Float(4), onTime: w.Float(5),
					late15: w.Float(6), late30: w.Float(7), late60: w.Float(8), lateOver60: w.Float(9), firstTs: w.Float(10),
				}
				o.total.merge(&t)
				o.lines.merge(w.Text(0), &t)
				return true
			}); err != nil {
			return nil, err
		}
		if err := r.scan(`SELECT stop_name, SUM(visits), SUM(delay_sum), MAX(max_delay)
		  FROM rail_daily_station_stats WHERE agency_id = ? AND service_date > ? GROUP BY stop_name`,
			[]any{op.ID, cutoffDate}, func(w *sqlitec.Row) bool {
				o.stations.merge(w.Text(0), &delayTally{visits: w.Float(1), delaySum: w.Float(2), maxDelay: w.Float(3)})
				return true
			}); err != nil {
			return nil, err
		}
	}

	// The hour and the day of the cutoff, then what came after the last fold.
	sc := scope(cutoff, dayBoundaryEnd)
	sc.maxID = int64(lastID)
	if err := r.eachVisit(sc, func(v *visitRow) error {
		on := onTimeMax[v.kind.agencyID]
		if v.lastTs < hourBoundaryEnd {
			byLine.at(v.kind).add(v.delay, v.lastTs, on)
		}
		byStation.at(v.kind).add(v.delay, v.lastTs, on)
		return nil
	}); err != nil {
		return nil, err
	}
	if maxID > lastID {
		sc = scope(cutoff, endOfTime)
		sc.afterID = int64(lastID)
		if err := r.eachVisit(sc, func(v *visitRow) error {
			on := onTimeMax[v.kind.agencyID]
			byLine.at(v.kind).add(v.delay, v.lastTs, on)
			byStation.at(v.kind).add(v.delay, v.lastTs, on)
			return nil
		}); err != nil {
			return nil, err
		}
	}
	if err := flush(); err != nil {
		return nil, err
	}

	// Trips, from rail_trip_last_seen plus the visits it does not cover yet
	// (all of them until it has been filled once).
	if tripLastID > 0 {
		for _, op := range reportOperators {
			o := out[op.ID]
			if err := r.scan("SELECT COUNT(*), MAX(last_ts) FROM rail_trip_last_seen WHERE agency_id = ? AND last_ts >= ?",
				[]any{op.ID, cutoff}, func(w *sqlitec.Row) bool {
					o.trips = w.Float(0)
					if !w.Null(1) {
						o.sawTrip(w.Float(1))
					}
					return true
				}); err != nil {
				return nil, err
			}
		}
	}
	if maxID > tripLastID {
		sc = scope(cutoff, endOfTime)
		sc.afterID = int64(tripLastID)
		if err := r.eachVisit(sc, func(v *visitRow) error {
			o := out[v.kind.agencyID]
			o.tripsNotFolded[v.vehicle] = struct{}{}
			o.sawTrip(v.lastTs)
			return nil
		}); err != nil {
			return nil, err
		}
		for _, op := range reportOperators {
			o := out[op.ID]
			for vehicle := range o.tripsNotFolded {
				counted := false
				if err := r.scan(`SELECT 1 FROM vehicles w JOIN rail_trip_last_seen t ON t.agency_id = ? AND t.vehicle_id = w.vehicle_id
				  WHERE w.id = ? AND t.last_ts >= ?`, []any{op.ID, vehicle, cutoff}, func(*sqlitec.Row) bool {
					counted = true
					return false
				}); err != nil {
					return nil, err
				}
				if !counted {
					o.trips++
				}
			}
		}
	}
	return out, nil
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
			// A source that publishes no positions says what it does give,
			// not "0 vehicles".
			if p.src.vehicleURL == nil && len(s.Vehicles) == 0 {
				o.Set("positions", false)
				o.Set("tripsNow", float64(s.TripUpdates))
			} else {
				o.Set("vehiclesNow", float64(len(s.Vehicles)))
			}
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
	return h.getOperatorLineReportCtx(context.Background(), agencyID, line, hours)
}

// addOperatorLineVisits counts the visits in scope per station and, those
// before hoursUntil, per Madrid hour.
func (r *dbReader) addOperatorLineVisits(sc visitScan, onTimeMax, hoursUntil float64,
	addStation func(stopName string, n, dSum, mDelay, rOnTime float64),
	addHour func(hr int, n, dSum, rOnTime float64),
) error {
	return r.eachVisit(sc, func(v *visitRow) error {
		inOnTime := 0.0
		if v.delay >= -1 && v.delay <= onTimeMax {
			inOnTime = 1
		}
		addStation(v.kind.stopName.String, 1, v.delay, v.delay, inOnTime)
		if v.lastTs < hoursUntil {
			addHour(madridTime(int64(v.lastTs)).Hour(), 1, v.delay, inOnTime)
		}
		return nil
	})
}

func (h *HistoryDB) getOperatorLineReportCtx(ctx context.Context, agencyID, line string, hours float64) (*Obj, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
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
	r, err := h.acquireReaderCtx(ctx)
	if err != nil {
		return nil, err
	}
	defer r.close()

	stationMap := map[string]*operatorLineStationAgg{}
	var hourBuckets [24]operatorHourAgg
	total := 0.0

	addStation := func(stopName string, n, dSum, mDelay, rOnTime float64) {
		sa := stationMap[stopName]
		if sa == nil {
			sa = &operatorLineStationAgg{station: stopName, maxDelay: mDelay}
			stationMap[stopName] = sa
		} else if mDelay > sa.maxDelay {
			sa.maxDelay = mDelay
		}
		sa.visits += n
		sa.delaySum += dSum
		sa.onTime += rOnTime
		total += n
	}
	addHour := func(hr int, n, dSum, rOnTime float64) {
		if hr < 0 || hr >= 24 {
			return
		}
		hourBuckets[hr].visits += n
		hourBuckets[hr].delaySum += dSum
		hourBuckets[hr].onTime += rOnTime
	}

	if err := r.withDeferredTx(func() error {
		lastID, err := r.railRollupLastID()
		if err != nil {
			return err
		}

		sc := visitScan{rowScope: rowScope{since: cutoff, until: endOfTime, where: " AND agency_id = ? AND line_code = ?", args: []any{agencyID, line}}}
		if lastID == 0 {
			if err := r.addOperatorLineVisits(sc, on, endOfTime, addStation, addHour); err != nil {
				return err
			}
		} else {
			maxID, err := r.stopVisitsMaxID()
			if err != nil {
				return err
			}
			cutoffHour, hourBoundaryEnd := railHourCutoff(cutoff)
			cutoffDate, dayBoundaryEnd := railDayCutoff(cutoff)

			// 1. Folded full Madrid hours for byHour.
			foldedHours, err := r.all(`SELECT substr(date_hour, 12, 2) AS hour,
			    SUM(visits) AS visits, SUM(delay_sum) AS delay_sum, SUM(on_time) AS on_time
			  FROM rail_hourly_stats
			  WHERE agency_id = ? AND line_code = ? AND date_hour > ?
			  GROUP BY substr(date_hour, 12, 2)`, agencyID, line, cutoffHour)
			if err != nil {
				return err
			}
			for _, row := range foldedHours {
				hs := jsString(row.Get("hour"))
				if len(hs) == 2 && hs[0] >= '0' && hs[0] <= '9' && hs[1] >= '0' && hs[1] <= '9' {
					hr := int(hs[0]-'0')*10 + int(hs[1]-'0')
					addHour(hr, jsNumber(row.Get("visits")), jsNumber(row.Get("delay_sum")), jsNumber(row.Get("on_time")))
				}
			}

			// 2. Folded full Madrid days for stations.
			foldedStations, err := r.all(`SELECT stop_name,
			    SUM(visits) AS visits, SUM(delay_sum) AS delay_sum,
			    MAX(max_delay) AS max_delay, SUM(on_time) AS on_time
			  FROM rail_daily_station_stats
			  WHERE agency_id = ? AND line_code = ? AND service_date > ?
			  GROUP BY +stop_name`, agencyID, line, cutoffDate)
			if err != nil {
				return err
			}
			for _, row := range foldedStations {
				n := jsNumber(row.Get("visits"))
				if !(n > 0) {
					continue
				}
				addStation(jsString(row.Get("stop_name")), n, jsNumber(row.Get("delay_sum")), jsNumber(row.Get("max_delay")), jsNumber(row.Get("on_time")))
			}

			// 3. The hour and the day of the cutoff (hourBoundaryEnd <=
			// dayBoundaryEnd), then what came after the last fold.
			boundary := sc
			boundary.until, boundary.untilOpen, boundary.maxID = dayBoundaryEnd, true, int64(lastID)
			if err := r.addOperatorLineVisits(boundary, on, hourBoundaryEnd, addStation, addHour); err != nil {
				return err
			}
			if maxID > lastID {
				sc.afterID = int64(lastID)
				if err := r.addOperatorLineVisits(sc, on, endOfTime, addStation, addHour); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}

	round1 := func(v float64) float64 {
		return jsRound(v*10) / 10
	}
	pct := func(part, n float64) any {
		if !(n > 0) {
			return nil
		}
		return jsRound(part*1000/n) / 10
	}

	stationAggs := make([]*operatorLineStationAgg, 0, len(stationMap))
	for _, sa := range stationMap {
		stationAggs = append(stationAggs, sa)
	}
	sort.Slice(stationAggs, func(i, j int) bool {
		return stationAggs[i].station < stationAggs[j].station
	})
	stationRows := make([]any, 0, len(stationAggs))
	for _, s := range stationAggs {
		stationRows = append(stationRows, O(
			"station", s.station, "visits", s.visits,
			"avgDelay", round1(s.delaySum/s.visits), "maxDelay", s.maxDelay,
			"onTimePct", pct(s.onTime, s.visits),
		))
	}

	byHour := []any{}
	for hr := 0; hr < 24; hr++ {
		b := hourBuckets[hr]
		if !(b.visits > 0) {
			continue
		}
		byHour = append(byHour, O(
			"hour", pad2(hr), "visits", b.visits,
			"avgDelay", round1(b.delaySum/b.visits), "onTimePct", pct(b.onTime, b.visits),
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
	return h.getRailLineStatsCtx(context.Background(), agencyID, line, hours)
}

func (h *HistoryDB) getRailLineStatsCtx(ctx context.Context, agencyID, line string, hours float64) (*Obj, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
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
	r, err := h.acquireReaderCtx(ctx)
	if err != nil {
		return nil, err
	}
	defer r.close()
	var t delayTally
	if err := r.eachVisit(visitScan{rowScope: rowScope{
		since: float64(nowMs()) - hours*3600000, until: endOfTime, where: " AND agency_id = ? AND line_code = ?", args: []any{agencyID, line},
	}}, func(v *visitRow) error {
		t.add(v.delay, v.lastTs, on)
		return nil
	}); err != nil {
		return nil, err
	}
	n := t.visits
	if !(n > 0) {
		return nil, nil
	}
	pct := func(v float64) any { return jsRound(v*1000/n) / 10 }
	return O(
		"totalVisits", n,
		"avgDelayMins", jsRound(t.delaySum/n*10)/10,
		"maxDelayMins", t.maxDelay,
		"latePct", pct(n-t.early-t.onTime),
		"earlyPct", pct(t.early),
		"onTimePct", pct(t.onTime),
		"onTimeMaxMins", on,
		"source", "gtfsrt_trip_update",
	), nil
}
