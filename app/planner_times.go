package main

import (
	"math"
	"strings"
	"sync"
)

// The timeline of a journey (journeyTimeline.js): which departure each leg
// catches and when it arrives. Hundreds of candidates are timed for the four
// that are shown, so they are plain structs here and only the shown ones
// become JSON objects.

const (
	walkToStop = iota
	walkTransfer
	walkFromStop
)

var walkFields = [3]string{"walkToFirstStop", "transferWalk", "walkFromLastStop"}

// journeyWalk is one walk of a journey.
type journeyWalk struct {
	from, to []float64 // nil when the walk has no coordinates to route between
	present  bool
	meters   float64
	seconds  float64
	approx   bool
	speed    float64     // of the estimate; 0 when there is none
	routed   *walkResult // nil unless a router answered
}

func (wk *journeyWalk) routable() bool { return len(wk.from) >= 2 && len(wk.to) >= 2 }

// set takes a walk's length and time; under 30 m is no walk at all.
func (wk *journeyWalk) set(meters, seconds float64, approx bool) {
	if meters < 30 {
		seconds = 0
	}
	wk.meters, wk.seconds, wk.approx = meters, seconds, approx
}

// journeyLeg is one ride of a journey, and the departure it catches.
type journeyLeg struct {
	lineID, direction, fromID, toID string
	fallbackSec                     float64 // ride time without a timetable

	departAt, rideSec, waitSec float64
	realTime                   bool
	lateSec                    float64
	hasLate                    bool // the board says when it was due
	source                     string
}

type journey struct {
	legs      []journeyLeg
	legsBuf   [2]journeyLeg
	walks     [3]journeyWalk
	transfers float64
	sig       string

	walkMeters, walkSeconds float64
	rideSeconds             float64
	waitSeconds             float64
	arriveAt                float64

	// object builds the journey's JSON object, without its times.
	object func() *Obj
}

// signature is the lines taken, in order.
func (j *journey) signature() string {
	if j.sig == "" {
		if len(j.legs) == 1 {
			j.sig = j.legs[0].lineID
		} else {
			ids := make([]string, len(j.legs))
			for i := range j.legs {
				ids[i] = j.legs[i].lineID
			}
			j.sig = strings.Join(ids, "->")
		}
	}
	return j.sig
}

// approximateWalks estimates every walk in a straight line. ok is false when
// they are longer than maxWalk together.
func (j *journey) approximateWalks(speed, maxWalk float64) (ok bool, err error) {
	j.walkMeters = 0
	for i := range j.walks {
		wk := &j.walks[i]
		if wk.routable() {
			if !validLatLon(wk.from) || !validLatLon(wk.to) || !isFinite(speed) || speed <= 0 {
				return false, errInvalidWalk
			}
			meters, seconds := approximateWalkLength(straightWalkM(wk.from, wk.to), speed)
			wk.set(meters, seconds, true)
			wk.speed = speed
		}
		if wk.present && isFinite(wk.meters) && wk.meters > 0 {
			j.walkMeters += wk.meters
		}
	}
	return j.walkMeters <= maxWalk, nil
}

// journeyOf reads a journey back from its JSON object.
func journeyOf(itin *Obj) *journey {
	j := &journey{object: func() *Obj { return itin }}
	legs := itin.Arr("legs")
	j.legs = make([]journeyLeg, len(legs))
	for i, lr := range legs {
		leg := lr.(*Obj)
		j.legs[i] = journeyLeg{
			lineID: leg.Str("lineId"), direction: leg.Str("direction"),
			fromID: leg.ObjAt("fromStop").Str("id"), toID: leg.ObjAt("toStop").Str("id"),
			fallbackSec: fallbackRideSec(leg),
		}
	}
	j.transfers = math.Max(0, float64(len(legs)-1))
	if v, ok := itin.Get("transfersCount").(float64); ok && isFinite(v) {
		j.transfers = v
	}
	for i, field := range walkFields {
		wo := objField(itin, field)
		if wo == nil {
			continue
		}
		wk := &j.walks[i]
		wk.present = true
		wk.from, _ = wo.Get("from").([]float64)
		wk.to, _ = wo.Get("to").([]float64)
		wk.meters = jsNumber(wo.Get("distanceMeters"))
		wk.seconds = durationSecondsOf(wo)
		wk.approx = truthy(wo.Get("approximate"))
	}
	return j
}

// plannedDep is a departure of the timetable.
type plannedDep struct {
	at, ride float64
	day      int8 // which of the plan's service days
	hasRide  bool
}

// observedDep is a departure on the live board of a stop.
type observedDep struct {
	at, aimedAt float64
	hasAimed    bool
	live        bool
}

type planDay struct {
	date            DateComponents
	middayMs        int64
	dayType, season string
	clocks          [2]*madridDay // of the day and the one after
}

type (
	boardKey     struct{ lineID, direction, fromID string }
	rideKey      struct{ lineID, direction, fromID, toID string }
	directionKey struct{ lineID, direction, dayType, season string }
	timetableKey struct {
		lineID, direction string
		day               int
	}
	minuteKey struct {
		lineID string
		minute float64
	}
)

// journeyTimes works out the times of one plan's journeys. What several of
// them share is looked up once.
type journeyTimes struct {
	trk            *MataroTracker
	activeAvisos   []any
	start, horizon float64
	live           bool
	startSeason    string
	days           [3]planDay

	boards        map[boardKey]*Obj
	observed      map[boardKey][]observedDep
	planned       map[rideKey][]plannedDep
	directions    map[directionKey]*DirSchedule
	timetables    map[timetableKey]*DirSchedule
	dirKeys       map[[2]string]string
	cancellations map[minuteKey]*Obj
}

func newJourneyTimes(trk *MataroTracker, activeAvisos []any, start float64, live bool) *journeyTimes {
	x := &journeyTimes{
		trk: trk, activeAvisos: activeAvisos, start: start, horizon: start + 86400000, live: live,
		boards: map[boardKey]*Obj{}, observed: map[boardKey][]observedDep{},
		planned: map[rideKey][]plannedDep{}, directions: map[directionKey]*DirSchedule{},
		timetables: map[timetableKey]*DirSchedule{},
		dirKeys:    map[[2]string]string{}, cancellations: map[minuteKey]*Obj{},
	}
	startDay := getDateComponents(int64(start))
	for i, off := range [3]int{-1, 0, 1} {
		day := getDateComponents(dateUTC(startDay.Year, startDay.Month-1, startDay.Day+off, 12, 0, 0))
		midday := dateUTC(day.Year, day.Month-1, day.Day, 12, 0, 0)
		x.days[i] = planDay{
			date:     day,
			middayMs: localTimeToUtcDate(day.Year, day.Month-1, day.Day, 12, 0, 0),
			dayType:  resolveDayType(midday).DayType, season: resolveSeason(midday).Season,
		}
		if day.DateStr == startDay.DateStr {
			x.startSeason = x.days[i].season
		}
	}
	return x
}

func (x *journeyTimes) cancellationsAt(lineID string, atMs float64) *Obj {
	key := minuteKey{lineID, math.Floor(atMs/60000) * 60000}
	v, ok := x.cancellations[key]
	if !ok {
		v = x.trk.getStopCancellations(lineID, x.activeAvisos, key.minute)
		x.cancellations[key] = v
	}
	return v
}

func (x *journeyTimes) directionSchedule(lineID, direction, dayType, season string) *DirSchedule {
	key := directionKey{lineID, direction, dayType, season}
	ds, ok := x.directions[key]
	if !ok {
		ds = getDirectionSchedule(lineID, direction, dayType, season)
		x.directions[key] = ds
	}
	return ds
}

// clockAt is the instant sec seconds after the start of the service day,
// which may be past midnight.
func (d *planDay) clockAt(sec float64) (float64, bool) {
	days := int(math.Floor(sec / 86400))
	clock := func() *madridDay {
		t := msUTC(dateUTC(d.date.Year, d.date.Month-1, d.date.Day+days, 0, 0, 0))
		md := newMadridDay(t.Year(), int(t.Month()), t.Day())
		return &md
	}
	if sec < 0 {
		return clock().at(int(math.Floor(sec/3600))%24, int(math.Floor(math.Mod(sec, 3600)/60)), int(math.Mod(sec, 60)))
	}
	var md *madridDay
	if days >= len(d.clocks) {
		md = clock()
	} else {
		if d.clocks[days] == nil {
			d.clocks[days] = clock()
		}
		md = d.clocks[days]
	}
	n := int(sec)
	return md.at(n/3600%24, n%3600/60, n%60)
}

// observedDeps is the live board of a stop for one direction of a line.
func (x *journeyTimes) observedDeps(key boardKey) []observedDep {
	if deps, ok := x.observed[key]; ok {
		return deps
	}
	var deps []observedDep
	var list []any
	if board := x.boards[key]; board != nil {
		list, _ = board.Get("departures").([]any)
	}
	for _, dr := range list {
		dep, _ := dr.(*Obj)
		if dep == nil {
			continue
		}
		if dd := dep.Get("direction"); !isNullish(dd) {
			ds := jsString(dd)
			// String(cfg?.dirId): "undefined" when there is no config or the
			// field is absent (the Go struct holds "").
			dirID, pathID := "undefined", "undefined"
			if cfg := x.directionSchedule(key.lineID, key.direction, "", x.startSeason); cfg != nil {
				if cfg.DirID != "" {
					dirID = cfg.DirID
				}
				if cfg.PathID != "" {
					pathID = cfg.PathID
				}
			}
			if key.direction != ds && dirID != ds && pathID != ds {
				continue
			}
		}
		o := observedDep{at: nan, live: truthy(dep.Get("isRealTime"))}
		if ms, ok := parseDateJS(jsString(or(dep.Get("expectedIso"), dep.Get("aimedIso")))); ok {
			o.at = float64(ms)
		}
		if raw := dep.Get("aimedIso"); !isNullish(raw) {
			aimed := strings.TrimSpace(jsString(raw))
			if aimed != "" && !strings.HasPrefix(aimed, "0001-") && !strings.HasPrefix(aimed, "1970-") {
				if ms, ok := parseDateJS(aimed); ok {
					o.aimedAt, o.hasAimed = float64(ms), true
				}
			}
		}
		deps = append(deps, o)
	}
	x.observed[key] = deps
	return deps
}

// dayTimetable is the timetable of a direction on the plan's day di.
func (x *journeyTimes) dayTimetable(lineID, direction string, di int) *DirSchedule {
	key := timetableKey{lineID, direction, di}
	ds, ok := x.timetables[key]
	if !ok {
		day := &x.days[di]
		ds = getDirectionScheduleOn(lineID, direction, day.dayType, day.season, day.middayMs)
		x.timetables[key] = ds
	}
	return ds
}

// plannedDeps are the timetable's departures from one stop that go on to
// another, on the day of the trip and the days around it.
func (x *journeyTimes) plannedDeps(key rideKey) []plannedDep {
	if deps, ok := x.planned[key]; ok {
		return deps
	}
	var deps []plannedDep
	for di := range x.days {
		day := &x.days[di]
		sch := x.dayTimetable(key.lineID, key.direction, di)
		if sch == nil {
			continue
		}
		fromIdx, toIdx := -1, -1
		for idx, st := range sch.Stops {
			if fromIdx < 0 && st.ID == key.fromID {
				fromIdx = idx
			}
			if toIdx < 0 && st.ID == key.toID {
				toIdx = idx
			}
		}
		if len(sch.Trips) > 0 && fromIdx >= 0 && toIdx > fromIdx {
			if deps == nil {
				deps = make([]plannedDep, 0, len(x.days)*len(sch.Trips))
			}
			for _, trip := range sch.Trips {
				if fromIdx >= len(trip.S) || toIdx >= len(trip.S) {
					continue
				}
				fs, ts := trip.S[fromIdx], trip.S[toIdx]
				if math.IsNaN(fs) || math.IsNaN(ts) || ts < fs {
					continue
				}
				if at, ok := day.clockAt(fs); ok {
					deps = append(deps, plannedDep{at: at, ride: ts - fs, hasRide: true, day: int8(di)})
				}
			}
			continue
		}
		off, ok := finiteOffset(sch.StopTravelSecMap, key.fromID)
		if !ok {
			continue
		}
		for _, clk := range sch.Departures {
			// Only hours and minutes count.
			if base, ok := day.clockAt(math.Floor(timeStringToSeconds(clk)/60) * 60); ok {
				deps = append(deps, plannedDep{at: base + off*1000, day: int8(di)})
			}
		}
	}
	x.planned[key] = deps
	return deps
}

// ride is how long leg takes when it leaves at, and whether the timetable
// says so. day is the service day, or -1 for a live departure.
func (x *journeyTimes) ride(leg *journeyLeg, at float64, day int8, planned plannedDep) (sec float64, exact bool) {
	var dayType, season string
	if day >= 0 {
		dayType, season = x.days[day].dayType, x.days[day].season
	} else {
		dayType, season = resolveDayType(int64(at)).DayType, resolveSeason(int64(at)).Season
	}
	dc := x.directionSchedule(leg.lineID, leg.direction, dayType, season)
	var offs *Obj
	var estimated []any
	if dc != nil {
		offs, estimated = dc.StopTravelSecMap, dc.EstimatedStopIDs
	}
	touches := includesStrict(estimated, leg.fromID) || includesStrict(estimated, leg.toID)
	if planned.hasRide {
		return planned.ride, !touches
	}
	from, okFrom := finiteOffset(offs, leg.fromID)
	to, okTo := finiteOffset(offs, leg.toID)
	if okFrom && okTo && to > from {
		return to - from, !touches
	}
	return leg.fallbackSec, false
}

func (x *journeyTimes) stopCancelled(leg *journeyLeg, at float64, stopID string) bool {
	canc := x.cancellationsAt(leg.lineID, at)
	if canc == nil {
		return false
	}
	key := [2]string{leg.lineID, leg.direction}
	dir, ok := x.dirKeys[key]
	if !ok {
		if dir = resolveDirectionKey(getLineSchedule(leg.lineID, x.startSeason), leg.direction); dir == "" {
			dir = "null"
		}
		x.dirKeys[key] = dir
	}
	list, _ := canc.Get("cancellations").([]any)
	for _, cr := range list {
		c, _ := cr.(*Obj)
		if c == nil {
			continue
		}
		dk := c.Get("dirKey")
		if jsString(c.Get("stopId")) == stopID && (isNullish(dk) || jsString(dk) == dir) {
			return true
		}
	}
	return false
}

func observedDuplicate(observed []observedDep, at float64) bool {
	for i := range observed {
		ref := observed[i].at
		if observed[i].hasAimed {
			ref = observed[i].aimedAt
		}
		if math.Abs(ref-at) < 60000 {
			return true
		}
	}
	return false
}

// board finds the first departure leg can catch from ready on: a live one
// before a planned one of the same time, and none whose stop is cancelled.
func (x *journeyTimes) board(leg *journeyLeg, ready float64) bool {
	var observed []observedDep
	if x.live && x.trk != nil {
		observed = x.observedDeps(boardKey{leg.lineID, leg.direction, leg.fromID})
	}
	planned := x.plannedDeps(rideKey{leg.lineID, leg.direction, leg.fromID, leg.toID})
	lastAt, last := math.Inf(-1), -1 // the one refused last
	for {
		best, bestAt := -1, 0.0
		better := func(i int, at float64) bool {
			return at >= ready && at <= x.horizon && (best < 0 || at < bestAt) && (at > lastAt || (at == lastAt && i > last))
		}
		for i := range observed {
			if at := observed[i].at; better(i, at) {
				best, bestAt = i, at
			}
		}
		for i := range planned {
			if at := planned[i].at; better(len(observed)+i, at) && !observedDuplicate(observed, at) {
				best, bestAt = len(observed)+i, at
			}
		}
		if best < 0 {
			return false
		}
		day, live, dep := int8(-1), false, plannedDep{}
		if best < len(observed) {
			live = observed[best].live
		} else {
			dep = planned[best-len(observed)]
			day = dep.day
		}
		ride, exact := x.ride(leg, bestAt, day, dep)
		if len(x.activeAvisos) > 0 && x.trk != nil &&
			(x.stopCancelled(leg, bestAt, leg.fromID) || x.stopCancelled(leg, bestAt+ride*1000, leg.toID)) {
			lastAt, last = bestAt, best
			continue
		}
		leg.departAt, leg.rideSec, leg.realTime = bestAt, ride, live
		if leg.hasLate = live && observed[best].hasAimed; leg.hasLate {
			leg.lateSec = (bestAt - observed[best].aimedAt) / 1000
		}
		switch {
		case !exact:
			leg.source = "heuristic"
		case live:
			leg.source = "live"
		default:
			leg.source = "timetable"
		}
		return true
	}
}

// time finds the journey's departures. false when it cannot be made, or
// takes more than a day.
func (x *journeyTimes) time(j *journey) bool {
	cursor := x.start + j.walks[walkToStop].seconds*1000
	j.rideSeconds, j.waitSeconds = 0, 0
	for i := range j.legs {
		leg := &j.legs[i]
		ready := cursor + 60000
		if i > 0 {
			cursor += j.walks[walkTransfer].seconds * 1000
			ready = cursor + 120000
		}
		if !x.board(leg, ready) {
			return false
		}
		leg.waitSec = (leg.departAt - cursor) / 1000
		j.waitSeconds += leg.waitSec
		j.rideSeconds += leg.rideSec
		cursor = leg.departAt + leg.rideSec*1000
	}
	cursor += j.walks[walkFromStop].seconds * 1000
	if cursor > x.horizon {
		return false
	}
	j.arriveAt = cursor
	j.walkSeconds = 0
	for i := range j.walks {
		j.walkSeconds += j.walks[i].seconds
	}
	return true
}

// notices are the operator's warnings about stops and lines of the journey.
func (x *journeyTimes) notices(j *journey) []any {
	out := []any{}
	if len(x.activeAvisos) == 0 || x.trk == nil {
		return out
	}
	found := newJSMap()
	for i := range j.legs {
		leg := &j.legs[i]
		board, alight := int64(leg.departAt), int64(leg.departAt+leg.rideSec*1000)
		canc := x.cancellationsAt(leg.lineID, float64(board+alight)/2)
		if canc == nil {
			continue
		}
		items := append(append([]any{}, listOf(canc.Get("cancellations"))...), listOf(canc.Get("provisional"))...)
		for _, ir := range items {
			item, _ := ir.(*Obj)
			if item == nil {
				continue
			}
			nid := item.Get("noticeId")
			key := mapKeyOf(nid)
			if found.Has(key) {
				continue
			}
			var mTitle, mURL any = Undefined, Undefined
			for _, ar := range x.activeAvisos {
				if a, ok := ar.(*Obj); ok && strictEq(a.Get("id"), nid) {
					mTitle, mURL = a.Get("title"), a.Get("url")
					break
				}
			}
			found.Set(key, O("id", nid, "title", or(or(item.Get("title"), mTitle), ""),
				"url", or(mURL, "https://mataro.avanzagrupo.com/ca/avisos")))
		}
	}
	for _, k := range found.Keys() {
		v, _ := found.Get(k)
		out = append(out, v)
	}
	return out
}

// itinerary is the journey's JSON object with its times.
func (x *journeyTimes) itinerary(j *journey, opt planOptions) *Obj {
	itin := j.object()
	for i, field := range walkFields {
		wk := &j.walks[i]
		if wk.speed > 0 {
			applyWalkResult(objField(itin, field), buildApproximateWalk(wk.from, wk.to, straightWalkM(wk.from, wk.to), wk.speed))
		}
		if wk.routed != nil {
			applyWalkResult(objField(itin, field), wk.routed)
		}
	}
	legs := itin.Arr("legs")
	ids := make([]string, len(legs))
	anyHeuristic, anyLive := false, false
	for i, lr := range legs {
		leg, t := lr.(*Obj), &j.legs[i]
		next := math.Ceil((t.departAt - x.start) / 60000)
		wait := math.Ceil(t.waitSec / 60)
		leg.Set("boardAt", isoString(int64(t.departAt)))
		leg.Set("alightAt", isoString(int64(t.departAt+t.rideSec*1000)))
		leg.Set("departureTime", madridTime(int64(t.departAt)).Format("15:04"))
		leg.Set("isRealTime", t.realTime)
		if t.realTime && t.hasLate {
			setLate(leg, int64(t.lateSec))
		}
		leg.Set("timingSource", t.source)
		leg.Set("waitMinutes", wait)
		leg.Set("nextDepartureMinutes", next)
		leg.Set("nextDepartureMins", next)
		leg.Set("durationMinutes", t.rideSec/60)
		leg.Set("durationMins", t.rideSec/60)
		leg.Set("travelTimeMins", t.rideSec/60)
		if i == 0 {
			itin.Set("initialWaitMinutes", wait)
		} else {
			itin.Set("transferWaitMinutes", wait)
		}
		ids[i] = t.lineID + ":" + t.direction + ":" + t.fromID + ":" + t.toID
		anyHeuristic = anyHeuristic || t.source == "heuristic"
		anyLive = anyLive || t.realTime
	}
	source := "timetable"
	if anyHeuristic {
		source = "heuristic"
	} else if anyLive {
		source = "live"
	}
	first := legs[0].(*Obj)
	total := math.Ceil((j.arriveAt - x.start) / 60000)
	itin.Set("id", strings.Join(ids, "|"))
	itin.Set("requestedDepartureAt", isoString(int64(x.start)))
	itin.Set("arrivalAt", isoString(int64(j.arriveAt)))
	itin.Set("notices", x.notices(j))
	itin.Set("timesBasis", "published_trip")
	itin.Set("totalDurationMinutes", total)
	itin.Set("totalDurationMins", total)
	itin.Set("walkingMinutes", math.Ceil(j.walkSeconds/60))
	itin.Set("walkingDistanceMeters", j.walkMeters)
	itin.Set("rideMinutes", j.rideSeconds/60)
	itin.Set("waitMinutes", math.Ceil(j.waitSeconds/60))
	itin.Set("departureTime", first.Get("departureTime"))
	itin.Set("nextDepartureMinutes", first.Get("nextDepartureMinutes"))
	itin.Set("nextDepartureMins", first.Get("nextDepartureMinutes"))
	itin.Set("isRealTime", first.Get("isRealTime"))
	itin.Set("isFutureSchedule", !x.live)
	itin.Set("plannedDepartureTime", or(opt.departureTime, nil))
	itin.Set("plannedDepartureDate", or(opt.departureDate, nil))
	itin.Set("timingSource", source)
	return itin
}

// fetchBoards asks for the live board of every stop a journey boards at.
func (x *journeyTimes) fetchBoards(w *World, js []*journey) {
	var reqs []boardKey
	seen := map[boardKey]bool{}
	for _, j := range js {
		for i := range j.legs {
			key := boardKey{j.legs[i].lineID, j.legs[i].direction, j.legs[i].fromID}
			if !seen[key] {
				seen[key] = true
				reqs = append(reqs, key)
			}
		}
	}
	if w == nil {
		for _, req := range reqs {
			x.boards[req] = safeStopDepartures(x.trk, req.fromID, req.lineID, req.direction)
		}
		return
	}
	next := 0
	var wg sync.WaitGroup
	workers := min(len(reqs), plannerBoardConcurrency)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		w.spawn(func() {
			defer wg.Done()
			for next < len(reqs) {
				req := reqs[next]
				next++
				x.boards[req] = safeStopDepartures(x.trk, req.fromID, req.lineID, req.direction)
			}
		})
	}
	w.await(wg.Wait)
}

// routeWalks replaces the estimated walks of js by routed ones. It reports
// false when there is none to route.
func routeWalks(w *World, js []*journey, speed float64, opt planOptions) (bool, error) {
	type walkReq struct {
		from, to []float64
		res      *walkResult
		err      error
	}
	var reqs []*walkReq
	byKey := map[string]*walkReq{}
	for _, j := range js {
		for i := range j.walks {
			wk := &j.walks[i]
			if !wk.routable() {
				continue
			}
			key := walkLegKey(wk.from, wk.to)
			if byKey[key] == nil {
				byKey[key] = &walkReq{from: wk.from, to: wk.to}
				reqs = append(reqs, byKey[key])
			}
		}
	}
	if len(reqs) == 0 {
		return false, nil
	}
	budget := &walkBudget{remaining: 12}
	run := func() {
		jobs := make(chan *walkReq, len(reqs))
		for _, req := range reqs {
			jobs <- req
		}
		close(jobs)
		var wg sync.WaitGroup
		for i := 0; i < min(len(reqs), plannerWalkConcurrency); i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for req := range jobs {
					if opt.ctx != nil && opt.ctx.Err() != nil {
						req.err = opt.ctx.Err()
						continue
					}
					if recoverRun("Planner:walkRoute", func() {
						req.res, req.err = walkRouter.route(opt.ctx, req.from, req.to, speed, budget)
					}) {
						req.err = errRecoveredPanic
					}
				}
			}()
		}
		wg.Wait()
	}
	if w != nil {
		w.await(run)
	} else {
		run()
	}
	for _, req := range reqs {
		if req.err != nil {
			return false, req.err
		}
	}
	for _, j := range js {
		j.walkMeters = 0
		for i := range j.walks {
			wk := &j.walks[i]
			if wk.routable() {
				if res := byKey[walkLegKey(wk.from, wk.to)].res; res != nil {
					wk.set(res.distanceMeters, res.durationSeconds, res.approximate)
					wk.routed = res
				}
			}
			if wk.present && isFinite(wk.meters) && wk.meters > 0 {
				j.walkMeters += wk.meters
			}
		}
	}
	return true, nil
}

// timeJourneys times the candidates and returns the best few, in order.
func timeJourneys(w *World, candidates []*journey, trk *MataroTracker, opt planOptions) (*journeyTimes, []*journey, error) {
	var activeAvisos []any
	if l, ok := opt.avisos.([]any); ok {
		activeAvisos = l
	} else if trk != nil && trk.hasAvisos {
		activeAvisos = trk.avisosCache
	}
	now := float64(nowMs())
	start, err := requestedInstant(opt.departureDate, opt.departureTime, now)
	if err != nil {
		return nil, nil, err
	}
	speed := jsNumber(opt.walkingSpeed)
	if !truthyNum(speed) {
		speed = 80
	}
	maxWalk := jsNumber(opt.maxWalkingDist)
	if !truthyNum(maxWalk) {
		maxWalk = 2000
	}
	x := newJourneyTimes(trk, activeAvisos, start, math.Abs(start-float64(nowMs())) < 1200000)

	// 1. Estimated walks, and no more than maxWalk of them.
	js := make([]*journey, 0, len(candidates))
	for _, j := range candidates {
		ok, err := j.approximateWalks(speed, maxWalk)
		if err != nil {
			return nil, nil, err
		}
		if ok {
			js = append(js, j)
		}
	}
	// 2. Live boards, and the times with them.
	if x.live && trk != nil && len(js) > 0 {
		x.fetchBoards(w, js)
	}
	keepTimed := func(js []*journey) []*journey {
		out := js[:0]
		for _, j := range js {
			if j.walkMeters <= maxWalk && x.time(j) {
				out = append(out, j)
			}
		}
		return out
	}
	js = keepTimed(js)
	rankJourneys(js, opt.preference, false)

	// 3. Street walks for the best ones, which can change times and order.
	if shortlist := shortlistCandidates(js, plannerShortlistLimit); walkRouter.url != "" && len(shortlist) > 0 {
		routed, err := routeWalks(w, shortlist, speed, opt)
		if err != nil {
			return nil, nil, err
		}
		if routed {
			js = keepTimed(shortlist)
			rankJourneys(js, opt.preference, true)
		}
	}
	return x, selectFinalItineraries(js), nil
}

// evaluateJourneys times candidates given as JSON objects.
func evaluateJourneys(w *World, candidates []*Obj, trk *MataroTracker, opt planOptions) ([]*Obj, error) {
	js := make([]*journey, len(candidates))
	for i, itin := range candidates {
		js[i] = journeyOf(itin)
	}
	x, js, err := timeJourneys(w, js, trk, opt)
	if err != nil {
		return nil, err
	}
	return x.itineraries(js, opt), nil
}

func (x *journeyTimes) itineraries(js []*journey, opt planOptions) []*Obj {
	var out []*Obj
	for _, j := range js {
		out = append(out, x.itinerary(j, opt))
	}
	return out
}
