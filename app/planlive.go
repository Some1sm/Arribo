package main

// How a trip the page has open is going: the delays and cancellations of its rides
// now, and whether its changes still work. It reads the latest live data in memory,
// no timetable.

import (
	"math"
	"net/http"
	"slices"
	"time"
)

const (
	planLiveMaxLegs  = 5
	planLiveMaxQuery = 4000
	planLiveMatchMS  = 5 * 60000 // a live time this close to a planned one is of the same bus
)

// tripNow is what an operator says now of one of its trips.
func tripNow(agency, trip string, now time.Time) (late int64, live, canceled bool) {
	pp := rtLivePollers.Load()
	if pp == nil || trip == "" {
		return 0, false, false
	}
	for _, p := range *pp {
		s := p.snap.Load()
		if p.src.AgencyID != agency || s == nil || !rtTripsFresh(agency, s, now) {
			continue
		}
		if s.Canceled[trip] {
			return 0, false, true
		}
		d, ok := s.TripDelays[trip]
		if !ok || int(d) < railMinDelaySec || int(d) > railMaxDelaySec {
			continue
		}
		// A trip followed by its predicted times has no vehicle's name (tripruns.go).
		if _, on := s.TripVehicles[trip]; on || slices.ContainsFunc(s.Vehicles, func(v rtVehicle) bool { return v.TripID == trip && rtVehicleFresh(agency, s, &v, now) }) {
			return int64(d), true, false
		}
	}
	return 0, false, false
}

// cityRideNow is tripNow for a bus of Mataró's that is to leave a stop at that time.
func (s *Server) cityRideNow(times *journeyTimes, line, direction, from, to string, boardMs, alightMs int64) (late int64, live, canceled bool) {
	l := &journeyLeg{lineID: line, direction: direction, fromID: from, toID: to}
	if times.stopCancelled(l, float64(boardMs), from) || times.stopCancelled(l, float64(alightMs), to) {
		return 0, false, true
	}
	key := boardKey{line, direction, from}
	if _, asked := times.boards[key]; !asked {
		times.boards[key] = safeStopDepartures(times.trk, from, line, direction)
	}
	best := float64(planLiveMatchMS)
	for _, o := range times.observedDeps(key) {
		if !o.live || math.IsNaN(o.at) {
			continue
		}
		planned := o.at
		if o.hasAimed {
			planned = o.aimedAt
		}
		if gap := math.Abs(planned - float64(boardMs)); gap < best {
			best, late, live = gap, (int64(o.at)-boardMs)/1000, true
		}
	}
	return late, live, false
}

// hPlanLive answers ?trip=[…]: of each ride, in order, its operator, trip, line,
// direction, stops and timetable times, and the walk and the least time to the next.
func (s *Server) hPlanLive(q *xreq, res *xres) error {
	res.h.Set("Cache-Control", "no-store")
	bad := func() error {
		res.status = http.StatusBadRequest
		res.json(O("success", false, "error", "Els paràmetres del trajecte no són vàlids."))
		return nil
	}
	raw := jsString(or(qv(q, "trip"), ""))
	if raw == "" || len(raw) > planLiveMaxQuery {
		return bad()
	}
	v, err := parseJSON([]byte(raw))
	rides, _ := v.([]any)
	if err != nil || len(rides) == 0 || len(rides) > planLiveMaxLegs {
		return bad()
	}
	nowMillis := nowMs()
	now := time.UnixMilli(nowMillis)
	var times *journeyTimes
	legs, connections := make([]any, len(rides)), []any{}
	type ride struct{ board, alight, late, walk, need int64 }
	var before ride
	canceled, missed := false, false
	for i, x := range rides {
		o, _ := x.(*Obj)
		if o == nil {
			return bad()
		}
		board, okB := parseDateJS(o.Str("boardAt"))
		alight, okA := parseDateJS(o.Str("alightAt"))
		if !okB || !okA || alight < board || o.Str("agencyId") == "" {
			return bad()
		}
		var late int64
		var live, gone bool
		if o.Str("agencyId") == mataroAgency.ID {
			if times == nil {
				times = newJourneyTimes(s.w.tracker, listOf(s.w.tracker.avisosList()), float64(nowMillis), true)
			}
			if !s.router.isBuilt {
				s.router.buildGraph()
			}
			route := s.router.routesByKey[reLeadingL.ReplaceAllString(o.Str("lineCode"), "")+":"+o.Str("direction")]
			if route == nil {
				return bad()
			}
			late, live, gone = s.cityRideNow(times, route.lineID, route.direction, o.Str("fromStop"), o.Str("toStop"), board, alight)
		} else {
			late, live, gone = tripNow(o.Str("agencyId"), o.Str("tripId"), now)
		}
		r := ride{board: board/1000 + late, alight: alight/1000 + late, late: late, walk: seconds(o, "walkSeconds"), need: seconds(o, "needSeconds")}
		stays := i > 0 && truthy(o.Get("staysOn"))
		if early := before.alight - r.board; stays && early > 0 {
			// The bus one is on: it goes on when it gets there.
			r.board, r.alight, r.late = r.board+early, r.alight+early, r.late+early
			late = r.late
		}
		legs[i] = O("boardAt", isoString(r.board*1000), "alightAt", isoString(r.alight*1000), "isRealTime", live, "delayMinutes", math.Round(float64(late)/60), "canceled", gone)
		canceled = canceled || gone
		if i > 0 {
			due := before.late
			if stays {
				due = 0
			}
			c := connection(nil, r.board-before.alight, before.need, due, notSought)
			gone := !stays && r.board-before.alight < before.walk
			c.Set("missed", gone)
			missed = missed || gone
			connections = append(connections, c)
		}
		before = r
	}
	res.json(O("success", true, "now", isoString(nowMillis), "legs", legs, "connections", connections, "canceled", canceled, "missed", missed))
	return nil
}

func seconds(o *Obj, key string) int64 {
	n := jsNumber(o.Get(key))
	if !isFinite(n) || n < 0 || n > 86400 {
		return 0
	}
	return int64(n)
}
