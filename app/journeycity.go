package main

// Mataró's own buses in the search over all timetables. Their timetable is a file
// of the project, not a GTFS one, and their live times are the tracker's, which the
// server has: the legs are written there. A trip inside the city is planner.go's.

import (
	"math"
	"slices"
	"time"
)

// cityService is a season and a kind of day of Mataró's timetable.
func cityService(season, dayType string) string { return season + "\x00" + dayType }

var cityDayTypes = []string{"weekday", "saturday", "sunday"}

// packCity packs Mataró's timetable; nil when it is not loaded.
func packCity() *netTimetable {
	p := netPacker{n: &netTimetable{agency: mataroAgency.ID, city: true, services: map[string]int32{}, stops: &railStops{byID: map[string]int32{}}},
		patterns: map[string]int32{}, profiles: map[string]int32{}, info: map[string]packedTripInfo{}}
	for r, line := range mataroLineIDList {
		p.n.routes = append(p.n.routes, netRoute{line: line, kind: 3})
		for _, season := range []string{"winter", "summer"} {
			for _, dayType := range cityDayTypes {
				for dir := range int8(2) {
					if d := getDirectionSchedule(line, itoa(int(dir)), dayType, season); d != nil {
						p.addCity(int32(r), dir, cityService(season, dayType), d)
					}
				}
			}
		}
	}
	if len(p.n.trips) == 0 {
		return nil
	}
	return p.finish()
}

func (p *netPacker) addCity(route int32, dir int8, service string, d *DirSchedule) {
	id, ok := p.n.services[service]
	if !ok {
		id = int32(len(p.n.services))
		p.n.services[service] = id
	}
	stops := make([]uint16, len(d.Stops))
	for i, s := range d.Stops {
		at, ok := p.n.stops.byID[s.ID]
		if !ok {
			at = int32(len(p.n.stops.all))
			p.n.stops.byID[s.ID] = at
			p.n.stops.all = append(p.n.stops.all, railStop{id: s.ID, name: cleanName(s.Name), key: s.ID, lat: s.Lat, lon: s.Lon})
		}
		stops[i] = uint16(at)
	}
	for _, trip := range d.Trips {
		var t packedTrip
		for i, at := range trip.S {
			if i < len(stops) && !math.IsNaN(at) {
				sec := int64(math.Round(at))
				t.stops, t.left, t.reached = append(t.stops, stops[i]), append(t.left, sec), append(t.reached, sec)
			}
		}
		row := int32(len(p.n.trips))
		p.info[""] = packedTripInfo{route: route, service: id, row: row, dir: dir}
		p.add("", &t)
	}
}

// onCity is on for Mataró: the season and kind of day of its calendar, and the
// evenings its notices end earlier.
func (n *netTimetable) onCity(day time.Time) *netDay {
	ms := day.UnixMilli()
	date := gtfsDay(day)
	d := &netDay{date: date, marks: make([]legHoliday, len(n.routes))}
	if ref, err := gtfsServiceDayRef(date); err == nil {
		d.start = ref.Unix()
	}
	active := make([]bool, len(n.services))
	service, ok := n.services[cityService(resolveSeason(ms).Season, normalizeDayType(resolveDayType(ms).DayType))]
	if !ok {
		d.from = make([]int32, len(n.patterns)+1)
		return d
	}
	active[service] = true
	n.fill(d, [][]bool{active}, nil)
	for i := range n.patterns {
		p := &n.patterns[i]
		line := n.routes[p.route].line
		cut := getDirectionSchedule(line, itoa(int(p.dir)), "weekday", "")
		if cut == nil {
			continue
		}
		key := cut.PathID
		if key == "" {
			key = cut.DirID
		}
		last, ok := calendarLastDeparture(cut.LineID, key, ms)
		if !ok {
			continue
		}
		for li := d.from[i]; li < d.from[i+1]; li++ {
			lane := &d.lanes[li]
			end := slices.IndexFunc(lane.trips, func(t int32) bool { return float64(n.trips[t].start) > last })
			if end >= 0 {
				lane.trips = lane.trips[:end]
			}
		}
	}
	return d
}

// inCity is whether Mataró's own planner answers a trip: its buses stop at both ends.
func inCity(ends ...*journeyPlace) bool {
	for _, p := range ends {
		found := false
		for _, e := range p.stops {
			found = found || e.Agency == mataroAgency.ID
		}
		if !found {
			return false
		}
	}
	return true
}

// cityLegs writes the rides by Mataró's buses of the journeys found as its planner
// does, with the tracker's live times. A journey whose stop a notice closes goes.
func (s *Server) cityLegs(itins []any, wish *planWish) []any {
	if s.router == nil || !slices.ContainsFunc(itins, func(x any) bool { return len(cityLegsOf(x)) > 0 }) {
		return itins
	}
	if !s.router.isBuilt {
		s.router.buildGraph()
	}
	now := float64(nowMs())
	var times *journeyTimes
	return slices.DeleteFunc(itins, func(x any) bool {
		itin, _ := x.(*Obj)
		legs := cityLegsOf(x)
		departMs := wish.at
		if wish.arrive {
			if leave, ok := parseDateJS(itin.Str("requestedDepartureAt")); ok {
				departMs = float64(leave)
			}
		}
		if live := math.Abs(departMs-now) < 1200000; len(legs) > 0 && (times == nil || times.start != departMs) {
			times = newJourneyTimes(s.w.tracker, listOf(s.w.tracker.avisosList()), departMs, live)
		}
		for _, leg := range legs {
			if !s.cityLeg(times, leg) {
				return true
			}
		}
		if len(legs) == 0 {
			return false
		}
		if !settleItinTimes(itin, departMs) {
			return true
		}
		// Late today, and so too late.
		by, asked := parseDateJS(itin.Str("requestedArrivalAt"))
		arrive, _ := parseDateJS(itin.Str("arrivalAt"))
		return asked && truthy(itin.Get("isRealTime")) && arrive > by
	})
}

func cityLegsOf(x any) []*Obj {
	itin, _ := x.(*Obj)
	if itin == nil {
		return nil
	}
	var out []*Obj
	for _, y := range itin.Arr("legs") {
		if leg, _ := y.(*Obj); leg != nil && leg.Str("agencyId") == mataroAgency.ID {
			out = append(out, leg)
		}
	}
	return out
}

func (s *Server) cityLeg(times *journeyTimes, leg *Obj) bool {
	route := s.router.routesByKey[reLeadingL.ReplaceAllString(leg.Str("lineCode"), "")+":"+leg.Str("direction")]
	if route == nil {
		return false
	}
	from, to := route.indexOf(leg.ObjAt("fromStop").Str("id")), route.indexOf(leg.ObjAt("toStop").Str("id"))
	board, ok := parseDateJS(leg.Str("boardAt"))
	alight, okA := parseDateJS(leg.Str("alightAt"))
	if from < 0 || to <= from || !ok || !okA {
		return false
	}
	ride := float64(alight-board) / 60000
	shown := s.router.makeLeg(route, route.stops[from:to+1], ride)
	shown.Set("polyline", s.router.sliceRoutePolyline(route.coords, route.stops[from], route.stops[to]))
	shown.each(func(k string, v any) { leg.Set(k, v) })
	l := &journeyLeg{lineID: route.lineID, direction: route.direction, fromID: route.stops[from].id, toID: route.stops[to].id}
	if times.stopCancelled(l, float64(board), l.fromID) || times.stopCancelled(l, float64(alight), l.toID) {
		return false
	}
	if _, exact := times.ride(l, float64(board), -1, plannedDep{ride: ride * 60, hasRide: true}); !exact {
		leg.Set("timingSource", "heuristic")
	}
	if !times.live {
		return true
	}
	key := boardKey{l.lineID, l.direction, l.fromID}
	if _, asked := times.boards[key]; !asked {
		times.boards[key] = safeStopDepartures(times.trk, l.fromID, l.lineID, l.direction)
	}
	for _, o := range times.observedDeps(key) {
		if o.live && o.hasAimed && math.Abs(o.aimedAt-float64(board)) < 60000 {
			late := int64(o.at) - board
			leg.Set("boardAt", isoString(board+late))
			leg.Set("alightAt", isoString(alight+late))
			leg.Set("departureTime", madridTime(board+late).Format("15:04"))
			setLate(leg, late/1000)
			leg.Set("isRealTime", true)
			if leg.Str("timingSource") != "heuristic" {
				leg.Set("timingSource", "live")
			}
			break
		}
	}
	return true
}

// settleItinTimes works an itinerary's totals out again from the times of its legs.
// false when a live time breaks a change: another journey has to take its place.
func settleItinTimes(itin *Obj, departMs float64) bool {
	legs := listOf(itin.Get("legs"))
	mins := func(ms float64) float64 { return math.Max(0, math.Round(ms/60000)) }
	at := departMs + durationSecondsOf(objField(itin, "walkToFirstStop"))*1000
	ride, live, source := 0.0, true, "timetable"
	changes, ready := listOf(itin.Get("connections")), at
	for i, y := range legs {
		leg, _ := y.(*Obj)
		if leg == nil {
			return false
		}
		board, ok := parseDateJS(leg.Str("boardAt"))
		alight, okA := parseDateJS(leg.Str("alightAt"))
		if !ok || !okA || float64(board) < ready {
			return false
		}
		next := mins(float64(board) - departMs)
		wait := mins(float64(board) - at)
		leg.Set("waitMinutes", wait)
		leg.Set("nextDepartureMinutes", next)
		leg.Set("nextDepartureMins", next)
		if i == 0 {
			itin.Set("initialWaitMinutes", wait)
			itin.Set("departureTime", leg.Get("departureTime"))
			itin.Set("nextDepartureMinutes", next)
			itin.Set("nextDepartureMins", next)
		}
		ride += float64(alight - board)
		live = live && truthy(leg.Get("isRealTime"))
		if leg.Str("timingSource") == "heuristic" {
			source = "heuristic"
		}
		at = float64(alight)
		ready = at
		if i < len(changes) && i+1 < len(legs) {
			c, _ := changes[i].(*Obj)
			after, _ := legs[i+1].(*Obj)
			if c == nil || after == nil {
				return false
			}
			ready += (durationSecondsOf(objField(c, "walk")) + journeyBoardSec) * 1000 // a live time can break it
			if leg.Str("agencyId") == mataroAgency.ID || after.Str("agencyId") == mataroAgency.ID {
				then, _ := parseDateJS(after.Str("boardAt"))
				o := connection(c.Get("walk"), (then-alight)/1000, int64(c.Num("needSeconds")), lateOf(leg), notSought)
				if c.Has("next") && truthy(o.Get("atRisk")) {
					o.Set("next", c.Get("next"))
				}
				changes[i] = o
			}
		}
	}
	at += durationSecondsOf(objField(itin, "walkFromLastStop")) * 1000
	if live && source == "timetable" {
		source = "live"
	}
	total := mins(at - departMs)
	itin.Set("rideMinutes", mins(ride))
	itin.Set("totalDurationMinutes", total)
	itin.Set("totalDurationMins", total)
	itin.Set("arrivalAt", isoString(int64(at)))
	itin.Set("waitMinutes", math.Max(0, total-mins(ride)-itin.Num("walkingMinutes")))
	itin.Set("isRealTime", live)
	itin.Set("timingSource", source)
	return true
}
