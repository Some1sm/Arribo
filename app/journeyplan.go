package main

// The planner's answer from the search over all timetables (journeysearch.go):
// where the trip can start and end, the journeys that leave later, and which of
// them are worth showing.

import (
	"cmp"
	"context"
	"log"
	"math"
	"slices"
	"strings"
	"time"

	"arribo/internal/sqlitec"
)

const (
	journeyWindow     = 12 * 3600 // later journeys leave this soon after the first
	journeyRuns       = 8         // searches for one answer, at most
	journeySameM      = 150       // a walk this much shorter is another option
	journeySpareM     = 100       // and with another change, this much more
	journeyUnsureGain = 1200      // an unsure bus with changes must arrive this much sooner
	journeyNearSec    = 120
	journeyLongSec    = 3600
)

// journeyPlace is one end of the trip.
type journeyPlace struct {
	ends  []journeyEnd
	stops map[int32]railEnd
}

func (p *journeyPlace) add(net *journeyNet, stop int32, metres float64, from railEnd) {
	s := net.stop(stop)
	from.Agency, from.StopID, from.Name, from.Lat, from.Lon, from.WalkM = net.ops[net.opOf[stop]].agency, s.id, s.name, s.lat, s.lon, math.Round(metres)
	if old, seen := p.stops[stop]; seen {
		if old.WalkM <= from.WalkM {
			return
		}
		p.ends = slices.DeleteFunc(p.ends, func(e journeyEnd) bool { return e.stop == stop })
	}
	p.stops[stop] = from
	p.ends = append(p.ends, journeyEnd{stop: stop, metres: int32(from.WalkM)})
}

// journeyPlaceOf finds the stops of one end of a trip (o: typed, name, lat, lon,
// hasPoint, explicitPoint): those of the name typed, and the ones close to them, or
// all one can walk to from the point. The walks measured already are as long as that,
// and only for them more than railEndpointNearM is not too far.
func (k *Worker) journeyPlaceOf(ctx context.Context, net *journeyNet, o *Obj, most float64, now int64, ranOut expiredOps, measured measuredWalks) *journeyPlace {
	p := &journeyPlace{stops: map[int32]railEnd{}}
	limit := min(most, railEndpointNearM)
	if o == nil {
		return p
	}
	lat, lon := jsNumber(o.Get("lat")), jsNumber(o.Get("lon"))
	hasPoint := isFinite(lat) && isFinite(lon) && truthy(o.Get("hasPoint"))
	usable := func(stop int32) bool {
		agency := net.ops[net.opOf[stop]].agency
		gone, known := ranOut[agency]
		if !known {
			gone = k.timetableExpired(ctx, agency, now)
			ranOut[agency] = gone
		}
		return !gone
	}
	if !truthy(o.Get("explicitPoint")) {
		for _, e := range railEndsNamed(ranOut, o.Str("typed"), lat, lon, hasPoint) {
			for _, stop := range net.station(e.Agency, e.StopID) {
				if !usable(stop) {
					continue
				}
				p.add(net, stop, 0, railEnd{})
				// The stops across the square are where one can start too.
				s := net.stop(stop)
				for _, w := range net.walks[net.walkFrom[stop]:net.walkFrom[stop+1]] {
					if m := measured.of(s.lat, s.lon, net.stop(w.to), float64(w.metres)); float64(w.metres) <= limit && m <= most && usable(w.to) {
						p.add(net, w.to, m, railEnd{PointLat: s.lat, PointLon: s.lon, PointName: s.name})
					}
				}
			}
		}
		// A name can be a station's and that of a stop of Mataró's, which is here.
		if len(p.ends) > 0 && !truthy(o.Get("orHere")) {
			return p
		}
	}
	if hasPoint {
		point := railEnd{PointLat: lat, PointLon: lon, PointName: o.Str("name")}
		here := net.foot.place(lat, lon)
		net.around(lat, lon, limit, func(stop int32, m float64) {
			m, ok := net.foot.between(here, net.onFoot[stop], m)
			if real := measured.of(lat, lon, net.stop(stop), m); ok && m <= limit && real <= most && usable(stop) {
				p.add(net, stop, real, point)
			}
		})
	}
	return p
}

// station are the stops of the station a stop is of, itself included.
func (j *journeyNet) station(agency, id string) []int32 {
	for i, n := range j.ops {
		if n.agency != agency {
			continue
		}
		at, ok := n.stops.byID[id]
		if !ok {
			return nil
		}
		var out []int32
		for k := range n.stops.all {
			if s := &n.stops.all[k]; (s.key == n.stops.all[at].key || s.id == id) && j.calls(j.base[i]+int32(k)) {
				out = append(out, j.base[i]+int32(k))
			}
		}
		return out
	}
	return nil
}

func (p *journeyPlace) byStop() map[string]railEnd {
	out := make(map[string]railEnd, len(p.stops))
	for _, e := range p.stops {
		out[e.Agency+"\x00"+e.StopID] = e
	}
	return out
}

// journeyOption is a journey found, its times in seconds after the departure asked.
type journeyOption struct {
	rides         []journeyRide
	leave, arrive int32
	metres        int32
	check         bool
	unsure        bool
}

// beats is whether another option is no reason to show this one.
func (o *journeyOption) beats(c *journeyOption) bool {
	return o.leave >= c.leave && o.arrive <= c.arrive && len(o.rides) <= len(c.rides) && o.metres <= c.metres && (!o.check || c.check)
}

// asGood is whether nobody would take c instead of o, chosen already: what it is
// better in is too little for what it costs.
func (o *journeyOption) asGood(c *journeyOption) bool {
	more := int32(len(c.rides) - len(o.rides))
	return more >= 0 && o.leave >= c.leave-journeyNearSec && o.arrive <= c.arrive+more*journeyGainSec && o.metres <= c.metres+journeySameM+more*journeySpareM
}

type journeyPool struct {
	s        *journeySearch
	from, to *journeyPlace
	list     []journeyOption
	first    *journeyOption  // of those that leave from one moment on, what arrives first
	last     []journeyOption // the sure ones of the latest search
}

// take adds what a search found, each leaving as late as it can.
func (p *journeyPool) take(found []journeyFound) {
	p.last = p.last[:0]
	for _, f := range found {
		o := journeyOption{rides: p.s.legs(f), arrive: f.arrive, metres: f.metres, check: f.check}
		o.unsure = slices.ContainsFunc(o.rides, func(r journeyRide) bool { return r.why == rideUnsure })
		p.s.leaveLater(o.rides)
		o.leave = o.rides[0].leaves - journeyBoardSec - p.s.walk(o.rides[0].metres)
		if !o.check {
			p.last = append(p.last, o)
		}
		if best := p.first; best == nil || best.check && !o.check || best.check == o.check && (o.arrive < best.arrive || o.arrive == best.arrive && o.leave > best.leave) {
			c := o
			p.first = &c
		}
		if slices.ContainsFunc(p.list, func(k journeyOption) bool { return k.beats(&o) }) {
			continue
		}
		p.list = append(slices.DeleteFunc(p.list, func(k journeyOption) bool { return o.beats(&k) }), o)
	}
}

// fewest is how few rides a journey found, and not to check, needs.
func (p *journeyPool) fewest() int {
	n := journeyMaxRides
	for i := range p.list {
		if !p.list[i].check {
			n = min(n, len(p.list[i].rides))
		}
	}
	return n
}

// fairRides is how many rides one takes to walk less, by the fewest there have to be; more
// are only to be there sooner. Where two are enough few would, but a way that needs three
// has a bus at either end.
func fairRides(fewest int) int {
	if fewest < journeyFewRides {
		return journeyFewRides
	}
	return journeyMaxRides
}

// worth is how many of those found would be shown: not a second one that only walks a
// little less. Backwards in time (arriving) leaving late is arriving soon.
func (p *journeyPool) worth(arriving bool) int {
	list := slices.Clone(p.list)
	for i := range list {
		if o := &list[i]; arriving {
			o.leave, o.arrive = -o.arrive, -o.leave
		}
	}
	slices.SortStableFunc(list, journeyOrder(p.s.ask.leastWalking))
	sure, _ := worthShowing(list)
	return len(sure)
}

func journeyOrder(leastWalking bool) func(a, b journeyOption) int {
	return func(a, b journeyOption) int {
		walk, arrive := cmp.Compare(a.metres, b.metres), cmp.Compare(a.arrive, b.arrive)
		if leastWalking {
			return cmp.Or(walk, arrive, len(a.rides)-len(b.rides), cmp.Compare(b.leave, a.leave))
		}
		return cmp.Or(arrive, len(a.rides)-len(b.rides), walk, cmp.Compare(b.leave, a.leave))
	}
}

// worthShowing are the journeys of an ordered list that nobody would change for one
// before them, and those to check before going.
func worthShowing(list []journeyOption) (sure, check []journeyOption) {
	quickest := int32(math.MaxInt32 / 4)
	for i := range list {
		if o := &list[i]; !o.check {
			quickest = min(quickest, o.arrive-o.leave)
		}
	}
	for _, o := range list {
		switch {
		case len(sure) > 0 && o.arrive-o.leave > 2*quickest+journeyLongSec:
			// Not one to spend the night at a station when another is home by then.
		case o.check:
			check = append(check, o)
		case !slices.ContainsFunc(sure, func(k journeyOption) bool { return k.asGood(&o) }):
			sure = append(sure, o)
		}
	}
	return sure, check
}

// leaveLater puts each ride but the last on the latest trip that still makes the
// change, so that nobody leaves home to wait.
func (s *journeySearch) leaveLater(rides []journeyRide) {
	for i := len(rides) - 2; i >= 0; i-- {
		r, next := &rides[i], &rides[i+1]
		n, d := s.ask.net.ops[r.op], s.ask.days[r.op][r.day]
		p, shift := &n.patterns[r.pattern], s.shift[r.op][r.day]
		by := next.leaves - s.ask.net.between(s.stopAt(r, r.alight), s.stopAt(next, next.board)) - s.walk(next.metres-r.metres)
		far := s.instant(s.stopAt(r, r.board), s.stopAt(r, r.alight))
		rule, live := s.ask.rules.of(r.op, n, r.pattern), s.ask.live[r.op].on(d, r.pattern)
		for li := d.from[r.pattern]; li < d.from[r.pattern+1]; li++ {
			trips := d.lanes[li].trips
			for j := len(trips) - 1; j >= 0; j-- {
				t := trips[j]
				late, runs := live.of(t, n.left(t, int(r.board)))
				leaves, arrives := n.left(t, int(r.board))+shift+late, n.reached(t, int(r.alight))+shift+late
				if leaves <= r.leaves && live == nil {
					break
				}
				if !runs || arrives > by || leaves <= r.leaves || far && arrives == leaves || n.left(t, int(r.board)) < 0 || n.reached(t, int(r.alight)) < 0 {
					continue
				}
				if ok, why := rule.ride(d, n, p, t, int(r.board), int(r.alight), d.marks[p.route]); ok && why == r.why {
					r.trip, r.leaves, r.arrive, r.delay = t, leaves, arrives, late
					break
				}
			}
		}
	}
}

// pick chooses what to show: what arrives first, and always the one with the fewest
// changes and the one with the least walking; then a few to check before going.
func (p *journeyPool) pick(preference string) []journeyOption {
	order := journeyOrder(preference == "least_walking")
	slices.SortStableFunc(p.list, order)
	sure, check := worthShowing(p.list)
	out := slices.Clone(sure[:min(len(sure), railPlanMaxResults)])
	if len(sure) > len(out) {
		last := len(out)
		keep := func(better func(a, b *journeyOption) bool) {
			best := &sure[0]
			for i := range sure {
				if better(&sure[i], best) {
					best = &sure[i]
				}
			}
			if !slices.ContainsFunc(out, func(k journeyOption) bool { return !better(best, &k) }) {
				last--
				out[last] = *best
			}
		}
		keep(func(a, b *journeyOption) bool { return len(a.rides) < len(b.rides) })
		keep(func(a, b *journeyOption) bool { return a.metres < b.metres-journeySameM })
	}
	added, unsure := 0, false
	for _, o := range check {
		if added == railAsideMax && len(sure) > 0 || added == railPlanMaxResults {
			break
		}
		if o.unsure {
			// One is enough to know, and only when it would be sooner: with changes,
			// much sooner.
			gain := int32(railUnsureGain)
			if len(o.rides) > 1 {
				gain = max(journeyUnsureGain, (o.arrive-o.leave)/10)
			}
			if unsure || slices.ContainsFunc(sure, func(k journeyOption) bool { return k.arrive <= o.arrive+gain }) {
				continue
			}
			unsure = true
		}
		out = append(out, o)
		added++
	}
	slices.SortStableFunc(out, order)
	return out
}

// oneOfTwins drops the journeys with a bus of a line two companies publish when
// another has the same bus from its operator: the same places, minutes apart.
func (p *journeyPool) oneOfTwins() {
	same := func(a, b *journeyRide) bool {
		net := p.s.ask.net
		near := func(x, y int32) bool { return distM(net.lat[x], net.lon[x], net.lat[y], net.lon[y]) <= railCoverM }
		if a.op == b.op || a.leaves-b.leaves > railSameBusSec || b.leaves-a.leaves > railSameBusSec {
			return false
		}
		return near(p.s.stopAt(a, a.board), p.s.stopAt(b, b.board)) && near(p.s.stopAt(a, a.alight), p.s.stopAt(b, b.alight))
	}
	p.list = slices.DeleteFunc(p.list, func(o journeyOption) bool {
		return slices.ContainsFunc(o.rides, func(r journeyRide) bool {
			if rule := p.s.ask.rules.of(r.op, p.s.ask.net.ops[r.op], r.pattern); rule == nil || !rule.twin {
				return false
			}
			return slices.ContainsFunc(p.list, func(k journeyOption) bool {
				return len(k.rides) <= len(o.rides) && slices.ContainsFunc(k.rides, func(q journeyRide) bool { return same(&r, &q) })
			})
		})
	})
}

func (s *journeySearch) stopAt(r *journeyRide, pos int16) int32 {
	n := s.ask.net.ops[r.op]
	return s.ask.net.base[r.op] + int32(n.stopsOf(&n.patterns[r.pattern])[pos])
}

// search fills the pool.
func (p *journeyPool) search(ctx context.Context, from int32, rides int) {
	next := p.leaving(from, 1, rides)
	first := next
	for run := 1; next >= 0 && run < journeyRuns && next < first+journeyWindow && p.worth(false) < railPlanMaxResults && ctx.Err() == nil; run++ {
		next = p.leaving(next+1, p.fewest(), rides)
	}
	p.oneOfTwins()
}

// longest is how long a journey to show can take, given those found.
func (p *journeyPool) longest() int32 {
	longest := int32(journeyHorizon)
	for i := range p.list {
		if o := &p.list[i]; !o.check {
			longest = min(longest, 2*(o.arrive-o.leave)+journeyLongSec)
		}
	}
	return longest
}

// leaving adds the journeys from a moment on, from so few rides to so many: what
// arrives with few says how far to look with more. It returns when the one that
// arrives first leaves, -1 for none.
func (p *journeyPool) leaving(later int32, few, rides int) int32 {
	s, by := p.s, later+journeyHorizon
	p.first, s.rivals = nil, s.rivals[:0]
	for n := min(few, rides); n <= rides; n++ {
		if n > few && n < rides && n != journeyFewRides && (n > journeyFewRides || by < later+journeyLongSec) {
			continue // not worth a step
		}
		fewest, soonest := journeyMaxRides, by
		for _, f := range s.rivals {
			if !f.check && f.arrive <= by {
				fewest, soonest = min(fewest, int(f.rides)), min(soonest, f.arrive)
			}
		}
		if n > few && n > fairRides(fewest) && !s.ask.leastWalking {
			by = soonest
		}
		s.ask.rides = n
		s.bound(n-1, min(p.longest(), by-later))
		p.take(s.run(later, by))
		s.rivals, by = append(s.rivals, s.found...), s.best
	}
	if p.first == nil {
		return -1
	}
	return p.first.leave
}

// itinerary writes an option with the names of its trips.
func (p *journeyPool) itinerary(ctx context.Context, o *journeyOption) (railItin, error) {
	a := p.s.ask
	it := railItin{From: p.from.stops[p.s.stopAt(&o.rides[0], o.rides[0].board)], Leave: a.depart + int64(o.leave), Arrive: a.depart + int64(o.arrive),
		WalkM: float64(o.metres)}
	last := &o.rides[len(o.rides)-1]
	it.To = p.to.stops[p.s.stopAt(last, last.alight)]
	it.WalkSecs = walkSecsFor(it.WalkM, a.speed)
	for i := range o.rides {
		r := &o.rides[i]
		n, d := a.net.ops[r.op], a.days[r.op][r.day]
		pattern := &n.patterns[r.pattern]
		from, to := a.net.stop(p.s.stopAt(r, r.board)), a.net.stop(p.s.stopAt(r, r.alight))
		l := railLeg{Agency: n.agency, Line: n.routes[pattern.route].line, Dir: int(pattern.dir),
			BoardStop: from.id, AlightStop: to.id, BoardName: from.name, AlightName: to.name,
			BoardKey: n.agency + "\x00" + from.key, AlightKey: n.agency + "\x00" + to.key,
			BoardLat: from.lat, BoardLon: from.lon, AlightLat: to.lat, AlightLon: to.lon,
			Board: d.start + int64(n.left(r.trip, int(r.board))), Alight: d.start + int64(n.reached(r.trip, int(r.alight))),
			Stops: int(r.alight - r.board), Delay: int64(r.delay), Holiday: r.why}
		if a.stepFree {
			stops := n.stopsOf(pattern)
			l.Access = &legAccess{n.stepsAt(stops[r.board]), n.stepsAt(stops[r.alight]), n.stepsOf(r.trip)}
		}
		if l.Holiday == rideUnsure {
			l.Unsure, l.Holiday = true, d.marks[pattern.route]
		}
		if live := a.live[r.op].on(d, r.pattern); live != nil {
			_, l.Live = live.delays[r.trip]
		}
		if err := n.nameTrip(ctx, r, &l); err != nil {
			return it, err
		}
		if !n.city {
			var err error
			if l.Path, err = n.pathOf(ctx, r, &l); err != nil {
				return it, err
			}
		}
		it.Legs = append(it.Legs, l)
		if i > 0 {
			m := float64(r.metres - o.rides[i-1].metres)
			it.ChangeWalks = append(it.ChangeWalks, m)
			it.ChangeWalkM += m
			it.Changes = append(it.Changes, railChange{Need: int64(p.s.need(&o.rides[i-1], r))})
		}
	}
	soon, final := p.s.around(p.s.sameRides(o), rideTime{leaves: o.rides[0].leaves, arrive: o.rides[0].arrive}, last.arrive)
	when := func(t *rideTime) *railAround {
		if t == nil {
			return nil
		}
		return &railAround{a.depart + int64(t.leaves), a.depart + int64(t.arrive+o.arrive-last.arrive)}
	}
	it.Next, it.Last = when(soon), when(final)
	for i := range it.Changes {
		if l := &it.Legs[i]; l.Live && atRisk(l.Delay, it.Legs[i+1].boardAt()-l.alightAt(), it.Changes[i].Need) {
			it.Changes[i].Next = p.ifMissed(o, i)
		}
	}
	return it, nil
}

// nameTrip reads what the packed timetable does not keep of a ride.
func (n *netTimetable) nameTrip(ctx context.Context, r *journeyRide, l *railLeg) error {
	if n.city {
		return nil // written by the server (cityLegs)
	}
	err := eachRow(ctx, n.tt.db, `SELECT trip_id, COALESCE(headsign, '') FROM trips WHERE rowid = ?`, []any{int64(n.trips[r.trip].row)}, func(w *sqlitec.Row) bool {
		l.Trip, l.Headsign = strings.Clone(w.Text(0)), tidyName(strings.Clone(w.Text(1)))
		return true
	})
	if err != nil || !n.guesses {
		return err
	}
	pos := int16(-1)
	return eachRow(ctx, n.tt.db, `SELECT arrival_sec IS NULL AND departure_sec IS NULL FROM stop_times WHERE trip_id = ? ORDER BY stop_sequence`, []any{l.Trip}, func(w *sqlitec.Row) bool {
		if pos++; pos == r.board || pos == r.alight {
			l.Guessed = l.Guessed || w.Int(0) != 0
		}
		return pos < r.alight
	})
}

// railPlanOp answers the planner: args carry both endpoints, the departure in unix
// seconds, walking speed and limit, and the preference.
func (k *Worker) railPlanOp(ctx context.Context, args *Obj) (any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	speed := orF(jsNumber(args.Get("walkingSpeed")), 80)
	if speed <= 0 {
		speed = 80
	}
	limit := effectiveRailMaxWalk(orF(jsNumber(args.Get("maxWalkingDistance")), railDefaultMaxWalkM)) / railWalkDetour
	now := railPlanNow()
	depart := now
	if at := jsNumber(args.Get("departUnix")); isFinite(at) && at > 0 {
		depart = int64(at)
	}
	by, late := int64(0), false
	if truthy(args.Get("arriveBy")) {
		by = depart
		depart = arriveWindow(by, now)
	}
	preference := jsString(or(args.Get("preference"), "fastest"))
	ctx, cancel := context.WithTimeout(ctx, railPlanQueryTimeout)
	defer cancel()
	out := O("itineraries", []any{})
	var itins []railItin
	var broken []error
	var err error
	work := func() {
		var net *journeyNet
		if net, err = k.railTT.journeys.get(ctx, k.railTT); err != nil {
			return
		}
		broken = net.broken
		ranOut, measured := expiredOps{}, measuredWalksOf(args)
		from := k.journeyPlaceOf(ctx, net, args.ObjAt("from"), limit, now, ranOut, measured)
		to := k.journeyPlaceOf(ctx, net, args.ObjAt("to"), limit, now, ranOut, measured)
		if len(from.ends) > 0 && len(to.ends) > 0 && acrossTown(args, from, to, depart) {
			out.Set("near", onFoot(args, from, to))
			return
		}
		out.Set("originFound", len(from.ends) > 0)
		out.Set("destFound", len(to.ends) > 0)
		out.Set("expired", ranOut.names())
		out.Set("missing", k.missingAt(ctx, serviceNoon(time.Unix(max(depart, by), 0)), from.byStop(), to.byStop()))
		if len(from.ends) == 0 || len(to.ends) == 0 {
			return
		}
		ask := &journeyAsk{net: net, origins: from.ends, dests: to.ends, depart: depart, speed: speed, limit: int32(math.Ceil(limit)),
			leastWalking: preference == "least_walking", rules: newRideRules(ctx, net), without: withoutOf(net, strOr(args.Get("without"), "")), stepFree: truthy(args.Get("stepFree"))}
		if ask.stepFree {
			ask.origins, ask.dests = net.level(from.ends), net.level(to.ends)
		}
		city := !truthy(args.Get("wholeSearch")) && inCity(from, to)
		for i, n := range net.ops {
			var days []*netDay
			if gone, known := ranOut[n.agency]; !gone && (ask.without == nil || !ask.without.ops[i]) && (!n.city || !city) && (known || !k.timetableExpired(ctx, n.agency, now)) {
				var failed error
				recoverRun("Planner:days", func() { days, failed = k.railTT.journeys.around(ctx, n, max(depart, by)) })
				if err = ctx.Err(); err != nil {
					return
				}
				if failed != nil {
					log.Printf("[Planner] days of %s not read: %v", n.agency, failed)
					broken = append(slices.Clip(broken), failed)
				}
			}
			if ask.stepFree {
				for i := range days {
					days[i] = n.noSteps(days[i])
				}
			}
			ask.days, ask.live = append(ask.days, days), append(ask.live, n.liveOf(ctx, now))
		}
		s := newJourneySearch(ask)
		defer s.close()
		pool := journeyPool{s: s, from: from, to: to}
		rides := journeyMaxRides
		if preference == "direct_only" {
			rides = 1
		}
		picked := []journeyOption(nil)
		if by > 0 {
			pool.arriving(ctx, 0, int32(by-depart), rides)
			picked = pool.pickArriving(preference)
			// Too late for it: when one gets there at the soonest.
			late = len(picked) == 0 && by > now
		}
		if by == 0 || late {
			pool.search(ctx, 0, rides)
			if late && len(pool.list) == 0 {
				pool.search(ctx, int32(by-depart), rides) // more than a day after the first moment looked at
			}
			picked = pool.pick(preference)
		}
		linked := (*journeyOption)(nil)
		if id := strOr(args.Get("trip"), ""); id != "" && (!late || by == 0) {
			until := int32(0)
			if by > 0 {
				until = int32(by - depart)
			}
			if linked = pool.linked(id, int32(jsNumber(args.Get("tripClock"))), until); linked != nil && !slices.ContainsFunc(picked, linked.sameTrip) {
				picked = append(picked, *linked)
			}
		}
		for _, o := range picked {
			var it railItin
			if it, err = pool.itinerary(ctx, &o); err != nil {
				return
			}
			it.Linked = linked != nil && linked.sameTrip(o)
			itins = append(itins, it)
		}
	}
	if k.w != nil {
		k.w.await(work)
	} else {
		work()
	}
	if err == nil && len(itins) == 0 && len(broken) > 0 {
		err = broken[0] // its trips may be the ones asked for
	}
	if err != nil {
		return nil, err
	}
	list := make([]any, 0, len(itins))
	for _, it := range itins {
		if by == 0 || late {
			from := depart
			if late && depart > now {
				from = it.Leave // where the search began means nothing to who asked
			}
			list = append(list, railItinJSON(it, from, now, speed))
			continue
		}
		// It begins when one has to leave, and there is no waiting before.
		o := railItinJSON(it, it.Leave, now, speed)
		o.Set("requestedArrivalAt", isoString(by*1000))
		list = append(list, o)
	}
	if late && len(list) > 0 {
		out.Set("tooLate", true)
	}
	out.Set("itineraries", list)
	return out, nil
}

// onFootM is how near two places are when nobody waits for a bus between them.
const onFootM = 350.0

// onFoot is whether two places are as near as that.
func onFoot(args *Obj, from, to *journeyPlace) bool {
	f, t := args.ObjAt("from"), args.ObjAt("to")
	for stop, e := range from.stops {
		if o, both := to.stops[stop]; both && e.WalkM == 0 && o.WalkM == 0 && e.Agency != mataroAgency.ID {
			return true // a station and itself
		}
	}
	return distM(jsNumber(f.Get("lat")), jsNumber(f.Get("lon")), jsNumber(t.Get("lat")), jsNumber(t.Get("lon"))) < onFootM
}

// acrossTown is whether a trip between two points is too short for these timetables:
// one inside Mataró by day is its own buses' (planner.go).
func acrossTown(args *Obj, from, to *journeyPlace, depart int64) bool {
	named := false // a stop of these timetables, or a station
	for i, p := range []*journeyPlace{from, to} {
		for stop, e := range p.stops {
			if e.WalkM == 0 && e.Agency != mataroAgency.ID {
				named = true
				if same, both := to.stops[stop]; i == 0 && both && same.WalkM == 0 {
					return true // from a station to itself
				}
			}
		}
	}
	if named || truthy(args.Get("wholeSearch")) {
		return false
	}
	f, t := args.ObjAt("from"), args.ObjAt("to")
	fLat, fLon := jsNumber(f.Get("lat")), jsNumber(f.Get("lon"))
	tLat, tLon := jsNumber(t.Get("lat")), jsNumber(t.Get("lon"))
	least := onFootM
	if mataroAgency.Bounds.contains(fLat, fLon) && mataroAgency.Bounds.contains(tLat, tLon) && cityBusHours(depart) {
		least = railPlanMinTripM
	}
	return distM(fLat, fLon, tLat, tLon) < least
}

// around are the days of a timetable a search from a moment on can use: trips of the
// day before run past midnight.
func (s *journeyStore) around(ctx context.Context, n *netTimetable, depart int64) ([]*netDay, error) {
	noon := serviceNoon(time.Unix(depart, 0))
	var out []*netDay
	for _, add := range []int{-1, 0, 1} {
		day := time.Date(noon.Year(), noon.Month(), noon.Day()+add, 12, 0, 0, 0, madrid)
		d, err := s.day(ctx, n, day)
		if err != nil {
			return nil, err
		}
		if len(d.lanes) > 0 {
			out = append(out, d)
		}
	}
	return out, nil
}

func (s *journeyStore) day(ctx context.Context, n *netTimetable, day time.Time) (*netDay, error) {
	if n.city {
		return n.onCity(day), nil // a notice can end the day earlier at any time
	}
	date := gtfsDay(day)
	s.daysMu.Lock()
	for i, d := range s.days[n] {
		if d.date == date {
			// Last asked for, last to go.
			s.days[n] = append(slices.Delete(s.days[n], i, i+1), d)
			s.daysMu.Unlock()
			return n.reduce(d, day), nil
		}
	}
	s.daysMu.Unlock()
	d, err := n.on(ctx, day)
	if err = cmp.Or(err, ctx.Err()); err != nil { // cut short, a day looks empty
		return nil, err
	}
	s.daysMu.Lock()
	defer s.daysMu.Unlock()
	if s.packed[n.agency] == n {
		s.days[n] = append(s.days[n], d)
		if len(s.days[n]) > journeyDays {
			s.days[n] = slices.Delete(s.days[n], 0, 1)
		}
	}
	return n.reduce(d, day), nil
}

// reduce marks the lines an operator announces fewer trips of that day.
func (n *netTimetable) reduce(d *netDay, day time.Time) *netDay {
	reduced := reducedOn(n.agency, day)
	if reduced.lines == nil {
		return d
	}
	out := *d
	out.marks = slices.Clone(d.marks)
	for i := range n.routes {
		if out.marks[i] == 0 && reduced.notice(n.routes[i].line) != nil {
			out.marks[i] = legHolidayOf(holidayReduced)
		}
	}
	return &out
}
