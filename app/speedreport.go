package main

// /api/analytics/speeds?agency=<id>&line=<code>&days=7|30|90: a line's real
// speed between consecutive stops against the one its timetable needs
// (speeds.go, busspeeds.go). Both count the time from one departure to the next, so the
// stop is in both.

import (
	"context"
	"errors"
	"math"
)

const (
	busSpeedMaxPauseMs = 90000.0
	busSpeedMaxSched   = 1200.0
)

// mataroSpeedLines is each direction of a Mataró line with its stops in
// order, and the distance between consecutive ones along the route.
func mataroSpeedLines(t *MataroTracker, line string) ([]speedLine, map[speedKey]float64) {
	var lines []speedLine
	metres := map[speedKey]float64{}
	for dir, r := range t.routes(reLeadingUpperL.ReplaceAllString(line, "")) {
		stops := objList(r.Get("stops"))
		coords, table := t.routePolyTable(r)
		at := t.stopPositions(stops, coords, table.Cum)
		l := speedLine{dir: dir}
		for i, s := range stops {
			l.stops = append(l.stops, reStopSuffix.ReplaceAllLiteralString(jsString(s.Get("name")), ""))
			l.at = append(l.at, LatLon{jsNumber(stopCoord(s, "latitude", "lat")), jsNumber(stopCoord(s, "longitude", "lon"))})
			if i > 0 && at != nil {
				metres[speedKey{AgencyID: "mataro", Line: line, Dir: dir, From: l.stops[i-1], To: l.stops[i]}] = at[i] - at[i-1]
			}
		}
		if n := len(l.stops); n > 0 {
			l.headsign = l.stops[n-1]
		}
		lines = append(lines, l)
	}
	return lines, metres
}

// busSpeedSections works out Mataró's sections from its stop visits. A visit
// covers the readings in which a bus was heading for a stop, so the bus
// passed it between the last of them and the first of the next visit.
// Sections metres does not list are not between consecutive stops.
func (r *dbReader) busSpeedSections(line string, since float64, metres map[speedKey]float64) (map[speedKey]*speedSum, error) {
	type passage struct { // of a bus at its last stop but one, and its visit under way
		kind, prevKind   *visitKind
		last, prevPassed float64
		sched, prevSched float64
	}
	type section struct {
		sum   speedSum
		sched []float64
	}
	buses := map[int64]*passage{}
	sections := map[speedKey]*section{}
	err := r.eachVisit(visitScan{withDetails: true, rowScope: rowScope{since: since, until: endOfTime,
		where: " AND line_code = ?" + mataroAgencySQL, args: []any{line}}}, func(v *visitRow) error {
		if v.kind.depot || v.kind.isRealtime.f != 1 {
			return nil
		}
		b := buses[v.vehicle]
		if b == nil || b.kind.direction != v.kind.direction || v.firstTs < b.last || v.firstTs-b.last > busSpeedMaxPauseMs {
			buses[v.vehicle] = &passage{kind: v.kind, last: v.lastTs, sched: v.scheduled.daySec()}
			return nil
		}
		passed := (b.last + v.firstTs) / 2
		if b.prevKind != nil {
			dir := int(parseIntOr(b.kind.direction.String, 0))
			key := speedKey{AgencyID: "mataro", Line: line, Dir: dir, From: b.prevKind.stopName.String, To: b.kind.stopName.String}
			sched := circularDiffSec(b.sched, b.prevSched)
			if m, ok := metres[key]; ok && sched >= 0 && sched <= busSpeedMaxSched {
				if sum, ok := speedRun(m, sched, (passed-b.prevPassed)/1000, busSpeedParams.maxMps); ok {
					s := sections[key]
					if s == nil {
						s = &section{}
						sections[key] = s
					}
					s.sum.add(sum)
					s.sched = append(s.sched, sched)
				}
			}
		}
		b.prevKind, b.prevPassed, b.prevSched = b.kind, passed, b.sched
		b.kind, b.last, b.sched = v.kind, v.lastTs, v.scheduled.daySec()
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make(map[speedKey]*speedSum, len(sections))
	for key, s := range sections {
		// The timetable gives a section the same time on nearly every trip; the
		// median leaves out the pairs matched to two different trips.
		s.sum.SchedSec = medianOf(s.sched) * float64(s.sum.Runs)
		out[key] = &s.sum
	}
	return out, nil
}

func medianOf(xs []float64) float64 {
	m, _ := medianOrNull(xs).(float64)
	return m
}

// daySec is the clock time in seconds of the day; NaN if there is none.
func (c clockValue) daySec() float64 {
	switch {
	case c.kind != 1:
		return math.NaN()
	case c.n < 0:
		return float64(-1-c.n) * 60
	}
	return float64(c.n)
}

// speedSectionsOp answers getSpeedSections: one row per section, unordered.
func (k *Worker) speedSectionsOp(ctx context.Context, agencyID, line string, days float64) ([]any, error) {
	var metres map[speedKey]float64
	if agencyID == "mataro" {
		_, metres = mataroSpeedLines(k.w.tracker, line)
	}
	var sums map[speedKey]*speedSum
	var err error
	k.w.await(func() {
		if !k.db.ensureOpen() {
			err = errors.New("database unavailable")
			return
		}
		var r *dbReader
		if r, err = k.db.acquireReaderCtx(ctx); err != nil {
			return
		}
		defer r.close()
		since := speedSince(days)
		if agencyID == "mataro" {
			sums, err = r.busSpeedSections(line, float64(since.UnixMilli()), metres)
		} else {
			sums, err = r.railSpeedSections(agencyID, line, since.Format("2006-01-02"))
		}
	})
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(sums))
	for key, s := range sums {
		out = append(out, O("dir", float64(key.Dir), "from", key.From, "to", key.To, "runs", float64(s.Runs), "held", float64(s.Held),
			"metres", s.Metres, "sched", s.SchedSec, "real", s.RealSec))
	}
	return out, nil
}

func speedDays(q *xreq) float64 {
	switch v := parseIntOr(qv(q, "days"), 7); v {
	case 30, 90:
		return v
	}
	return 7
}

// hSpeeds answers for every operator whose vehicles are followed. basis says
// where the real times come from: gps, or predicted for the TRAM.
func (s *Server) hSpeeds(q *xreq, res *xres) error {
	agency, line := jsTrim(jsString(or(qv(q, "agency"), "mataro"))), jsTrim(jsString(or(qv(q, "line"), "")))
	var lines []speedLine
	if agency == "mataro" {
		line = "L" + reLeadingL.ReplaceAllString(line, "")
		lines, _ = mataroSpeedLines(s.w.tracker, line)
	} else if op, ok := busSpeedAgencies[agency]; ok {
		if lines, ok = busSpeedLines(agency, line); ok {
			first := ""
			since := speedSince(speedDays(q))
			var sums map[speedKey]*speedSum
			sums, first = busSpeedsLive.Load().sections(agency, line, since)
			basis := "gps"
			if op.predicted {
				basis = "predicted"
			}
			res.json(O("success", true, "agencyId", agency, "line", line, "days", speedDays(q), "since", first, "basis", basis,
				"directions", speedDirections(lines, sums, agency, line)))
			return nil
		}
	} else if speedAgencies[agency] && reRailLineCode.MatchString(line) {
		_, prof, ok := validateOperatorCatalogLine(res, agency, line)
		if !ok {
			return nil
		}
		if prof != nil {
			for _, d := range prof.Directions {
				l := speedLine{dir: d.DirectionID, headsign: d.Headsign}
				for _, st := range d.Stops {
					l.stops, l.at = append(l.stops, st.Name), append(l.at, LatLon{st.Lat, st.Lon})
				}
				lines = append(lines, l)
			}
		}
	} else if s.comparedLine(agency+":"+line) != nil {
		// Known, but its vehicles have no position of their own to measure.
		res.json(O("success", true, "agencyId", agency, "line", line, "days", speedDays(q), "since", nil, "basis", nil, "directions", []any{}))
		return nil
	} else {
		res.status = 400
		res.json(O("success", false, "error", "Unknown operator or line"))
		return nil
	}
	if len(lines) == 0 {
		res.status = 404
		res.json(O("success", false, "error", "Unknown line"))
		return nil
	}
	days := speedDays(q)
	key := "speeds:" + agency + ":" + line + ":" + numToString(days)
	now := float64(nowMs())
	if data, ok := cacheGetFresh(s.operatorCache, key, now); ok {
		res.h.Set("X-Cache", "HIT")
		res.json(data)
		return nil
	}
	rows, err := s.singleflightQuery(reqContext(q), key, "getSpeedSections", O("agencyId", agency, "line", line, "days", days), 15000)
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false))
		return nil
	}
	sums := map[speedKey]*speedSum{}
	for _, o := range objList(rows) {
		sums[speedKey{AgencyID: agency, Line: line, Dir: int(o.Num("dir")), From: o.Str("from"), To: o.Str("to")}] = &speedSum{
			Runs: int(o.Num("runs")), Held: int(o.Num("held")), Metres: o.Num("metres"), SchedSec: o.Num("sched"), RealSec: o.Num("real"),
		}
	}
	data := O("success", true, "agencyId", agency, "line", line, "days", days, "since", speedSince(days).Format("2006-01-02"), "basis", railSpeedBasis(agency),
		"directions", speedDirections(lines, sums, agency, line))
	s.storeOperatorCache(key, data, now)
	res.h.Set("X-Cache", "MISS")
	res.json(data)
	return nil
}

// railSpeedBasis says how the figures of an operator in SQLite are measured.
func railSpeedBasis(agencyID string) string {
	if agencyID == "fgc" {
		return "gps_sparse"
	}
	return "gps"
}
