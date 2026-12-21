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
	r, err := h.get("SELECT COALESCE(MAX(id), 0) AS id FROM stop_visits")
	if err != nil || r == nil {
		return 0, err
	}
	return jsNumber(r.Get("id")), nil
}

func (r *dbReader) stopVisitsMaxID() (float64, error) {
	row, err := r.get("SELECT COALESCE(MAX(id), 0) AS id FROM stop_visits")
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
		lastID, err := r.railRollupLastID()
		if err != nil {
			return err
		}
		var (
			tripLastID      float64
			maxID           float64
			cutoffHour      string
			hourBoundaryEnd float64
			cutoffDate      string
			dayBoundaryEnd  float64
		)
		if lastID > 0 {
			tripLastID, err = r.railTripRollupLastID()
			if err != nil {
				return err
			}
			maxID, err = r.stopVisitsMaxID()
			if err != nil {
				return err
			}
			cutoffHour, hourBoundaryEnd = railHourCutoff(cutoff)
			cutoffDate, dayBoundaryEnd = railDayCutoff(cutoff)
		}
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
				hasFirstTs bool
				lastTs     float64
				hasLastTs  bool
				tripCount  float64
			)
			lineMap := map[string]*operatorLineAgg{}
			stationMap := map[string]*operatorStationAgg{}

			if lastID == 0 {
				trips := map[string]struct{}{}
				err := r.each(`SELECT line_code, stop_name, vehicle_id, delay_mins, last_ts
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
							hasFirstTs = true
							lastTs = ts
							hasLastTs = true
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
					return err
				}
				tripCount = float64(len(trips))
			} else {
				mergeLineRows := func(rows []*Obj) {
					for _, row := range rows {
						n := jsNumber(row.Get("visits"))
						if !(n > 0) {
							continue
						}
						lineCode := jsString(row.Get("line_code"))
						dSum := jsNumber(row.Get("delay_sum"))
						mDelay := jsNumber(row.Get("max_delay"))
						rOnTime := jsNumber(row.Get("on_time"))

						if visits == 0 {
							maxDelay = mDelay
						} else if mDelay > maxDelay {
							maxDelay = mDelay
						}
						if !isNullish(row.Get("first_ts")) {
							fts := jsNumber(row.Get("first_ts"))
							if !hasFirstTs || fts < firstTs {
								firstTs = fts
								hasFirstTs = true
							}
						}
						visits += n
						delaySum += dSum
						early += jsNumber(row.Get("early"))
						onTime += rOnTime
						late15 += jsNumber(row.Get("late15"))
						late30 += jsNumber(row.Get("late30"))
						late60 += jsNumber(row.Get("late60"))
						lateOver60 += jsNumber(row.Get("late_over60"))

						la := lineMap[lineCode]
						if la == nil {
							la = &operatorLineAgg{line: lineCode, maxDelay: mDelay}
							lineMap[lineCode] = la
						} else if mDelay > la.maxDelay {
							la.maxDelay = mDelay
						}
						la.visits += n
						la.delaySum += dSum
						la.onTime += rOnTime
					}
				}
				mergeStationRows := func(rows []*Obj) {
					for _, row := range rows {
						n := jsNumber(row.Get("visits"))
						if !(n > 0) {
							continue
						}
						stopName := jsString(row.Get("stop_name"))
						dSum := jsNumber(row.Get("delay_sum"))
						mDelay := jsNumber(row.Get("max_delay"))
						sa := stationMap[stopName]
						if sa == nil {
							sa = &operatorStationAgg{station: stopName, maxDelay: mDelay}
							stationMap[stopName] = sa
						} else if mDelay > sa.maxDelay {
							sa.maxDelay = mDelay
						}
						sa.visits += n
						sa.delaySum += dSum
					}
				}

				// 1. Folded full Madrid hours from rail_hourly_stats.
				foldedLines, err := r.all(`SELECT line_code,
				    SUM(visits) AS visits, SUM(delay_sum) AS delay_sum, MAX(max_delay) AS max_delay,
				    SUM(early) AS early, SUM(on_time) AS on_time, SUM(late15) AS late15,
				    SUM(late30) AS late30, SUM(late60) AS late60, SUM(late_over60) AS late_over60,
				    MIN(first_ts) AS first_ts
				  FROM rail_hourly_stats
				  WHERE agency_id = ? AND date_hour > ?
				  GROUP BY +line_code`, op.ID, cutoffHour)
				if err != nil {
					return err
				}
				mergeLineRows(foldedLines)

				// 2. Partial cutoff hour (id <= lastID, cutoff <= last_ts < hourBoundaryEnd).
				rawLineCols := `line_code,
				    COUNT(*) AS visits, SUM(delay_mins) AS delay_sum, MAX(delay_mins) AS max_delay,
				    SUM(CASE WHEN delay_mins < -1 THEN 1 ELSE 0 END) AS early,
				    SUM(CASE WHEN delay_mins >= -1 AND delay_mins <= ? THEN 1 ELSE 0 END) AS on_time,
				    SUM(CASE WHEN delay_mins > ? AND delay_mins <= 15 THEN 1 ELSE 0 END) AS late15,
				    SUM(CASE WHEN delay_mins > 15 AND delay_mins <= 30 THEN 1 ELSE 0 END) AS late30,
				    SUM(CASE WHEN delay_mins > 30 AND delay_mins <= 60 THEN 1 ELSE 0 END) AS late60,
				    SUM(CASE WHEN delay_mins > 60 THEN 1 ELSE 0 END) AS late_over60,
				    MIN(last_ts) AS first_ts`
				boundaryLines, err := r.all(`SELECT `+rawLineCols+`
				  FROM stop_visits
				  WHERE agency_id = ? AND last_ts >= ? AND last_ts < ? AND id <= ? AND `+validDelaySQL+`
				  GROUP BY line_code`, on, on, op.ID, cutoff, hourBoundaryEnd, lastID)
				if err != nil {
					return err
				}
				mergeLineRows(boundaryLines)

				// 3. Folded full Madrid days from rail_daily_station_stats.
				foldedStations, err := r.all(`SELECT stop_name,
				    SUM(visits) AS visits, SUM(delay_sum) AS delay_sum, MAX(max_delay) AS max_delay
				  FROM rail_daily_station_stats
				  WHERE agency_id = ? AND service_date > ?
				  GROUP BY stop_name`, op.ID, cutoffDate)
				if err != nil {
					return err
				}
				mergeStationRows(foldedStations)

				// 4. Partial cutoff day (id <= lastID, cutoff <= last_ts < dayBoundaryEnd).
				boundaryStations, err := r.all(`SELECT stop_name,
				    COUNT(*) AS visits, SUM(delay_mins) AS delay_sum, MAX(delay_mins) AS max_delay
				  FROM stop_visits
				  WHERE agency_id = ? AND last_ts >= ? AND last_ts < ? AND id <= ? AND `+validDelaySQL+`
				  GROUP BY stop_name`, op.ID, cutoff, dayBoundaryEnd, lastID)
				if err != nil {
					return err
				}
				mergeStationRows(boundaryStations)

				// 5. Unfolded tail (id > lastID), if any rows were written after the last fold.
				if maxID > lastID {
					tailLines, err := r.all(`SELECT `+rawLineCols+`
					  FROM stop_visits
					  WHERE id > ? AND +agency_id = ? AND last_ts >= ? AND `+validDelaySQL+`
					  GROUP BY line_code`, on, on, lastID, op.ID, cutoff)
					if err != nil {
						return err
					}
					mergeLineRows(tailLines)

					tailStations, err := r.all(`SELECT stop_name,
					    COUNT(*) AS visits, SUM(delay_mins) AS delay_sum, MAX(delay_mins) AS max_delay
					  FROM stop_visits
					  WHERE id > ? AND +agency_id = ? AND last_ts >= ? AND `+validDelaySQL+`
					  GROUP BY stop_name`, lastID, op.ID, cutoff)
					if err != nil {
						return err
					}
					mergeStationRows(tailStations)
				}

				// 6. Distinct trips and MAX(last_ts) from rail_trip_last_seen (+ bounded tail),
				// falling back to raw stop_visits until rail_trip_rollup_progress is backfilled.
				if tripLastID > 0 {
					meta, err := r.get(`SELECT COUNT(*) AS trips, MAX(last_ts) AS last_ts
					  FROM rail_trip_last_seen WHERE agency_id = ? AND last_ts >= ?`,
						op.ID, cutoff)
					if err != nil {
						return err
					}
					if meta != nil {
						tripCount = jsNumber(meta.Get("trips"))
						if !isNullish(meta.Get("last_ts")) {
							lastTs = jsNumber(meta.Get("last_ts"))
							hasLastTs = true
						}
					}
					if maxID > tripLastID {
						tailMeta, err := r.get(`SELECT
						    COUNT(DISTINCT CASE WHEN NOT EXISTS (
						      SELECT 1 FROM rail_trip_last_seen t
						      WHERE t.agency_id = ? AND t.vehicle_id = stop_visits.vehicle_id AND t.last_ts >= ?
						    ) THEN vehicle_id END) AS trips,
						    MAX(last_ts) AS last_ts
						  FROM stop_visits
						  WHERE id > ? AND +agency_id = ? AND last_ts >= ? AND `+validDelaySQL,
							op.ID, cutoff, tripLastID, op.ID, cutoff)
						if err != nil {
							return err
						}
						if tailMeta != nil {
							tripCount += jsNumber(tailMeta.Get("trips"))
							if !isNullish(tailMeta.Get("last_ts")) {
								tLast := jsNumber(tailMeta.Get("last_ts"))
								if !hasLastTs || tLast > lastTs {
									lastTs = tLast
									hasLastTs = true
								}
							}
						}
					}
				} else {
					meta, err := r.get(`SELECT COUNT(DISTINCT vehicle_id) AS trips, MAX(last_ts) AS last_ts
					  FROM stop_visits WHERE agency_id = ? AND last_ts >= ? AND `+validDelaySQL,
						op.ID, cutoff)
					if err != nil {
						return err
					}
					if meta != nil {
						tripCount = jsNumber(meta.Get("trips"))
						if !isNullish(meta.Get("last_ts")) {
							lastTs = jsNumber(meta.Get("last_ts"))
							hasLastTs = true
						}
					}
				}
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
				if hasFirstTs {
					firstTsVal = firstTs
				}
				if hasLastTs {
					lastTsVal = lastTs
				}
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
			cancelled, cancelledByLine := r.railCancelCounts(op.ID, cutoff, float64(nowMs()))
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
				"visits", visits, "trips", tripCount,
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

// operatorLineStopVisitScanner returns an r.each row callback for stop_visits
// scans in getOperatorLineReport. Stations are always updated; hourly buckets
// are updated unconditionally when hourBoundaryEnd <= 0, or only for rows with
// ts < hourBoundaryEnd when a partial-hour cutoff is provided.
func operatorLineStopVisitScanner(
	onTimeMax, hourBoundaryEnd float64,
	addStation func(stopName string, n, dSum, mDelay, rOnTime float64),
	addHour func(hr int, n, dSum, rOnTime float64),
) func([]string, []any) bool {
	return func(_ []string, vals []any) bool {
		stopName := jsString(vals[0])
		delay := jsNumber(vals[1])
		ts := jsNumber(vals[2])
		inOnTime := 0.0
		if delay >= -1 && delay <= onTimeMax {
			inOnTime = 1
		}
		addStation(stopName, 1, delay, delay, inOnTime)
		if hourBoundaryEnd <= 0 || ts < hourBoundaryEnd {
			addHour(madridTime(int64(ts)).Hour(), 1, delay, inOnTime)
		}
		return true
	}
}

// getOperatorLineReport is one GTFS-RT line's punctuality in the last
// `hours`: per station and per hour of the day (Europe/Madrid). Stations
// come back unordered; the server puts them in line order.
func (h *HistoryDB) getOperatorLineReport(agencyID, line string, hours float64) (*Obj, error) {
	return h.getOperatorLineReportCtx(context.Background(), agencyID, line, hours)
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

		if lastID == 0 {
			err = r.each(`SELECT stop_name, delay_mins, last_ts
			  FROM stop_visits WHERE agency_id = ? AND line_code = ? AND last_ts >= ? AND `+validDelaySQL,
				[]any{agencyID, line, cutoff},
				operatorLineStopVisitScanner(on, 0, addStation, addHour))
			if err != nil {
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

			// 3. Single-pass scan for partial cutoff boundary (id <= lastID).
			// hourBoundaryEnd <= dayBoundaryEnd always holds, so one scan covers
			// both the partial day (for stations) and partial hour (for byHour).
			err = r.each(`SELECT stop_name, delay_mins, last_ts
			  FROM stop_visits
			  WHERE agency_id = ? AND line_code = ? AND last_ts >= ? AND last_ts < ? AND id <= ? AND `+validDelaySQL,
				[]any{agencyID, line, cutoff, dayBoundaryEnd, lastID},
				operatorLineStopVisitScanner(on, hourBoundaryEnd, addStation, addHour))
			if err != nil {
				return err
			}

			// 4. Single-pass scan for unfolded tail (id > lastID), if any.
			if maxID > lastID {
				err = r.each(`SELECT stop_name, delay_mins, last_ts
				  FROM stop_visits
				  WHERE id > ? AND +agency_id = ? AND line_code = ? AND last_ts >= ? AND `+validDelaySQL,
					[]any{lastID, agencyID, line, cutoff},
					operatorLineStopVisitScanner(on, 0, addStation, addHour))
				if err != nil {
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
	r, err := h.getCtx(ctx, `SELECT COUNT(*) AS n, AVG(delay_mins) AS avgDelay, MAX(delay_mins) AS maxDelay,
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
