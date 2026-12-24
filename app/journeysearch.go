package main

// The search over the timetables of all operators (journeynet.go): RAPTOR, in
// rounds. The first finds everywhere one gets to with one ride, the next with one
// change, and so on. Of each stop it keeps the ways to be there that no other
// beats in time, walking and certainty, so its answers are the best by any mix of
// arriving sooner, changing less and walking less.

import (
	"math/bits"
	"slices"
	"sync"
)

const (
	journeyMaxRides = 5         // four changes
	journeyFewRides = 3         // as many as one takes to walk less (fair)
	journeyBoardSec = 60        // to be at the first stop before it leaves
	journeyHorizon  = 20 * 3600 // seconds looked ahead
	journeyGainSec  = 120       // an extra change that wins less is not worth it
	journeySlackSec = 1800      // and arriving this much later is not made good by less walking or changes
	journeyLazyM    = 150       // walking this much less is no reason to go on looking
)

// instantRideM is the longest ride of no seconds, between stops with the same minute.
// Above it the trip has one time for all its stops: a bus on request that goes only
// where it was booked (l'Alta Anoia's, 48 villages at 11:00).
const instantRideM = 700

// goesBackM is how near to where it began a ride has to end to be of no use.
const goesBackM = 100

// journeyEnd is a stop at one end of the trip and the walk to it.
type journeyEnd struct {
	stop   int32
	metres int32
	wait   int32 // seconds more to be able to board there
}

type journeyAsk struct {
	net            *journeyNet
	days           [][]*netDay // of each operator
	origins, dests []journeyEnd
	depart         int64
	speed          float64 // metres a minute
	limit          int32   // metres on foot in a straight line, all walks together
	rides          int     // at most
	leastWalking   bool
	rules          *rideRules
	live           []*netLive
	without        *without // nil when everything can be taken
	stepFree       bool     // for who cannot take steps
}

// ready is being able to board at a stop from a moment on.
type journeyReady struct {
	at     int32 // seconds after the departure asked for
	next   int32 // of the same stop
	ride   int32 // that brought here, -1 for the first
	metres int32
	round  int8
	check  bool // with a ride to check before going
	walked bool // from the stop where the ride ended, or from the start
	gone   bool // beaten by another since
	past   bool // and there is no reason to walk on from here either
}

type journeyRide struct {
	trip          int32
	pattern       int32
	ready         int32 // from which it was boarded
	arrive        int32
	metres        int32 // walked until it was boarded
	leaves, delay int32
	board, alight int16
	op            uint8
	day           uint8
	check         bool
	why           legHoliday
}

type journeyFound struct {
	ride   int32
	arrive int32
	metres int32
	rides  int8
	check  bool
}

// riding is a trip one can be on while its pattern is looked along.
type riding struct {
	trip, place int32 // in the timetable, in the lane
	ready       int32
	metres      int32
	board       int16
	check       bool
	delay       int32
	leaves      int32
	until       int32 // of no use for stops reached after this: another beats it
}

// journeySearch is the room a search needs, kept for the next one.
type journeySearch struct {
	ask     *journeyAsk
	bags    []int32 // the first ready of each stop, -1 for none
	used    []int32 // the stops with one
	readies []journeyReady
	rides   []journeyRide
	found   []journeyFound
	rivals  []journeyFound // found with fewer changes
	marked  []int32        // stops with new readies
	isMark  []bool
	egress  []int32 // metres from each stop to the destination, -1 for none
	least   journeyBound
	late    journeyLate
	secs    [2048]int32 // to walk so many metres, for the changes
	speed   float64
	first   []int16 // of each operator's patterns, one after the other: where to begin
	base    []int32
	queued  []uint64 // a bit for each pattern to look along
	queue   []int32  // and those, in order
	on      []riding
	arrived []int32 // rides of this round to walk on from
	shift   [][]int32
	later   int32
	best    int32
	busy    bool // looking: one that broke off is not used again
}

var journeyRooms sync.Pool

func newJourneySearch(ask *journeyAsk) *journeySearch {
	s, _ := journeyRooms.Get().(*journeySearch)
	if s == nil {
		s = &journeySearch{}
	}
	stops, patterns := len(ask.net.lat), 0
	s.base = s.base[:0]
	for _, n := range ask.net.ops {
		s.base = append(s.base, int32(patterns))
		patterns += len(n.patterns)
	}
	if len(s.bags) != stops || len(s.first) != patterns {
		s.bags, s.isMark, s.egress = make([]int32, stops), make([]bool, stops), make([]int32, stops)
		s.first, s.queued = make([]int16, patterns), make([]uint64, patterns/64+1)
		for i := range s.bags {
			s.bags[i], s.egress[i] = -1, -1
		}
		for i := range s.first {
			s.first[i] = -1
		}
		s.used = s.used[:0]
	}
	s.ask = ask
	for _, e := range ask.dests {
		s.egress[e.stop] = e.metres
	}
	if s.speed != ask.speed {
		s.speed = ask.speed
		for m := range s.secs {
			s.secs[m] = int32(walkSecsFor(float64(m), s.speed))
		}
	}
	s.shift = s.shift[:0]
	for i := range ask.net.ops {
		var of []int32
		for _, d := range ask.days[i] {
			of = append(of, int32(d.start-ask.depart))
		}
		s.shift = append(s.shift, of)
	}
	s.boundStart()
	s.late.rides = 0
	return s
}

// close clears what was written and gives the room back, but for one whose search
// broke off.
func (s *journeySearch) close() {
	if s.busy {
		return
	}
	s.reset()
	for _, e := range s.ask.dests {
		s.egress[e.stop] = -1
	}
	s.ask, s.rivals = nil, s.rivals[:0]
	journeyRooms.Put(s)
}

func (s *journeySearch) reset() {
	for _, stop := range s.used {
		s.bags[stop] = -1
	}
	s.used, s.readies, s.rides, s.found = s.used[:0], s.readies[:0], s.rides[:0], s.found[:0]
}

func (s *journeySearch) walk(metres int32) int32 {
	if metres >= 0 && metres < int32(len(s.secs)) {
		return s.secs[metres]
	}
	return int32(walkSecsFor(float64(metres), s.speed))
}

// hopeless is whether a way that arrives at that time at best cannot be one to show.
func (s *journeySearch) hopeless(arrive, metres int32, rides int8, check bool) bool {
	if arrive > s.best {
		return true
	}
	return outdone(s.found, arrive, metres, rides, check) || outdone(s.rivals, arrive, metres, rides, check)
}

func outdone(found []journeyFound, arrive, metres int32, rides int8, check bool) bool {
	for i := range found {
		f := &found[i]
		if f.check && !check || f.rides > rides || f.metres > metres+journeyLazyM {
			continue
		}
		if f.arrive <= arrive+journeyGainSec*int32(rides-f.rides) && (f.metres <= metres || f.arrive+60 < arrive) {
			return true
		}
	}
	return false
}

// addReady notes that one can board at a stop, unless that was known. Who got there
// on foot does not walk on, so never takes away that who rode there does.
func (s *journeySearch) addReady(stop int32, r journeyReady) bool {
	if s.ask.stepFree && s.ask.net.climb(stop) {
		return false
	}
	if s.bags[stop] < 0 {
		s.used = append(s.used, stop)
	}
	for i := s.bags[stop]; i >= 0; i = s.readies[i].next {
		o := &s.readies[i]
		if o.at <= r.at && o.metres <= r.metres && (!o.check || r.check) {
			if r.walked || !o.walked {
				return false
			}
			r.gone = true
		}
	}
	for i := s.bags[stop]; i >= 0; i = s.readies[i].next {
		o := &s.readies[i]
		if o.round == r.round && r.at <= o.at && r.metres <= o.metres && (!r.check || o.check) {
			o.gone = true
			o.past = o.past || !r.walked
		}
	}
	r.next = s.bags[stop]
	s.bags[stop] = int32(len(s.readies))
	s.readies = append(s.readies, r)
	if !r.gone && !s.isMark[stop] {
		s.isMark[stop] = true
		s.marked = append(s.marked, stop)
	}
	return true
}

// run looks for the ways to leave from the moment asked, plus later seconds, that
// arrive by a time.
func (s *journeySearch) run(later, by int32) []journeyFound {
	a := s.ask
	s.busy = true
	s.reset()
	s.later, s.best = later, by
	s.late.on = s.late.holds(by, later, a.rides-1)
	for _, e := range a.origins {
		s.addReady(e.stop, journeyReady{at: later + s.walk(e.metres) + journeyBoardSec + e.wait, ride: -1, metres: e.metres, walked: true})
	}
	for round := int8(0); int(round) < a.rides && len(s.marked) > 0; round++ {
		if !s.late.on && a.rides-int(round)-1 == journeyLateRides && len(s.marked) > journeyLateStops {
			s.lateness(s.best, journeyLateRides)
			s.late.on = true
		}
		s.look(round)
		if int(round)+1 < a.rides {
			s.change(round + 1)
		}
	}
	for _, stop := range s.marked {
		s.isMark[stop] = false
	}
	s.marked = s.marked[:0]
	s.busy = false
	return s.found
}

// inOrder puts in the queue the patterns noted.
func (s *journeySearch) inOrder() {
	s.queue = s.queue[:0]
	for i, w := range s.queued {
		for ; w != 0; w &= w - 1 {
			s.queue = append(s.queue, int32(i<<6+bits.TrailingZeros64(w)))
		}
		s.queued[i] = 0
	}
}

// look takes the rides from the stops reached last.
func (s *journeySearch) look(round int8) {
	net := s.ask.net
	s.arrived = s.arrived[:0]
	for _, stop := range s.marked {
		s.isMark[stop] = false
		op := net.opOf[stop]
		n, at := net.ops[op], stop-net.base[op]
		for _, c := range n.at[n.atFrom[at]:n.atFrom[at+1]] {
			k := s.base[op] + c.pattern
			if s.first[k] < 0 {
				s.queued[k>>6] |= 1 << (k & 63)
				s.first[k] = c.pos
			} else {
				s.first[k] = min(s.first[k], c.pos)
			}
		}
	}
	s.marked = s.marked[:0]
	op := 0
	s.inOrder()
	for _, k := range s.queue {
		for op+1 < len(s.base) && k >= s.base[op+1] {
			op++
		}
		pattern, from := k-s.base[op], int(s.first[k])
		s.first[k] = -1
		if s.ask.without.line(uint8(op), net.ops[op].patterns[pattern].route) {
			continue
		}
		s.along(uint8(op), pattern, from, round)
	}
}

// along looks along a pattern: where one can get on, and where that leads.
func (s *journeySearch) along(op uint8, pattern int32, from int, round int8) {
	a := s.ask
	net := a.net
	n := net.ops[op]
	p := &n.patterns[pattern]
	stops, base := n.stopsOf(p), net.base[op]
	rule := a.rules.of(op, n, pattern)
	left := a.rides - int(round) - 1 // rides after this one
	if s.late.on && !s.stillOf(n, p, base, from, left) {
		return
	}
	for day, d := range a.days[op] {
		shift := s.shift[op][day]
		mark := d.marks[p.route]
		live := a.live[op].on(d, pattern)
		for li := d.from[pattern]; li < d.from[pattern+1]; li++ {
			lane := &d.lanes[li]
			on := s.on[:0]
			for pos := from; pos < len(stops); pos++ {
				stop := base + int32(stops[pos])
				for i := range on {
					o := &on[i]
					at := n.reached(o.trip, pos)
					if at < 0 {
						continue
					}
					at += shift + o.delay
					if o.until != 0 && at > o.until {
						continue
					}
					if at == o.leaves && s.instant(stop, base+int32(stops[o.board])) {
						continue
					}
					check, why, ok := o.check, mark, true
					if rule != nil {
						if ok, why = rule.ride(d, n, p, o.trip, int(o.board), pos, mark); !ok {
							continue
						}
						check = check || why != 0
					}
					if egress := s.egress[stop]; egress >= 0 {
						s.arrive(o, op, uint8(day), pattern, pos, at, egress, round, check, why)
					}
					if int(round)+1 < a.rides && (!s.late.on || at <= s.late.off[left][stop]) && !s.hopeless(at+s.least.off[left][stop], o.metres, round+2, check) {
						ride := int32(len(s.rides))
						if s.addReady(stop, journeyReady{at: at + net.again(stop), ride: ride, metres: o.metres, round: round + 1, check: check}) {
							s.rides = append(s.rides, journeyRide{trip: o.trip, pattern: pattern, ready: o.ready, arrive: at, metres: o.metres,
								leaves: o.leaves, delay: o.delay, board: o.board, alight: int16(pos), op: op, day: uint8(day), check: check, why: why})
							s.arrived = append(s.arrived, int32(len(s.readies)-1))
						}
					}
				}
				if pos == len(stops)-1 || s.bags[stop] < 0 || s.late.on && s.late.board[pos] == journeyNever {
					continue
				}
				for i := s.bags[stop]; i >= 0; i = s.readies[i].next {
					r := &s.readies[i]
					if r.round != round || r.gone || r.at > lane.last+shift && live == nil || s.late.on && r.at > s.late.board[pos] {
						continue
					}
					place, delay := s.catch(n, lane, pos, r.at-shift, live)
					if place < 0 {
						continue
					}
					next := riding{trip: lane.trips[place], place: place, ready: i, metres: r.metres, board: int16(pos), check: r.check || mark != 0 || rule.booked(), delay: delay}
					if next.leaves = n.left(next.trip, pos) + shift + delay; next.leaves > s.best {
						continue
					}
					if live != nil {
						// Delays change the order: by when each leaves here.
						next.place = next.leaves
						for j := range on {
							on[j].place = n.left(on[j].trip, pos) + shift + on[j].delay
						}
					}
					on = boardNext(on, next, rule.byStop())
				}
			}
			s.on = on
		}
	}
}

// instant is a ride of no time between places too far apart for it: a bus on request
// has one time for all its stops and goes only where it was booked.
func (s *journeySearch) instant(a, b int32) bool {
	n := s.ask.net
	return distM(n.lat[a], n.lon[a], n.lat[b], n.lon[b]) > instantRideM
}

// boardNext adds a trip to those one can be on, without the ones it beats. Where the
// rides allowed depend on the stop one gets on at, none beats another's.
func boardNext(on []riding, next riding, byStop bool) []riding {
	keep := 0
	next.until = 0
	for _, o := range on {
		if byStop && o.board != next.board {
			on[keep] = o
			keep++
			continue
		}
		if o.until == 0 && o.place <= next.place && o.metres <= next.metres && (!o.check || next.check) {
			return on
		}
		if next.place <= o.place && next.metres <= o.metres && (!next.check || o.check) {
			if o.until != 0 || o.leaves == next.leaves {
				continue
			}
			// But for the stops the timetable has in this same minute, where who
			// gets on here cannot go (instant).
			o.until = next.leaves
		}
		on[keep] = o
		keep++
	}
	return append(on[:keep], next)
}

// catch is the place in a lane of the first trip that leaves a stop from a moment on.
func (s *journeySearch) catch(n *netTimetable, lane *netLane, pos int, from int32, live *netLiveLane) (int32, int32) {
	if live != nil {
		return live.catch(n, lane, pos, from)
	}
	lo, hi := 0, len(lane.trips)
	for lo < hi {
		mid := (lo + hi) / 2
		if n.left(lane.trips[mid], pos) < from {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo == len(lane.trips) {
		return -1, 0
	}
	return int32(lo), 0
}

// arrive notes a way to the destination.
func (s *journeySearch) arrive(o *riding, op, day uint8, pattern int32, pos int, at, egress int32, round int8, check bool, why legHoliday) {
	metres, arrive := o.metres+egress, at+s.walk(egress)
	if metres > s.ask.limit || s.hopeless(arrive, metres, round+1, check) || s.goesBack(o, op, pattern, pos) {
		return
	}
	f := journeyFound{ride: int32(len(s.rides)), arrive: arrive, metres: metres, rides: round + 1, check: check}
	keep := 0
	for _, k := range s.found {
		if !(f.arrive <= k.arrive && f.metres <= k.metres && f.rides <= k.rides && (!f.check || k.check)) {
			s.found[keep] = k
			keep++
		}
	}
	s.found = append(s.found[:keep], f)
	s.rides = append(s.rides, journeyRide{trip: o.trip, pattern: pattern, ready: o.ready, arrive: at, metres: o.metres,
		leaves: o.leaves, delay: o.delay, board: o.board, alight: int16(pos), op: op, day: day, check: check, why: why})
	if !check {
		// Much later than the best one is no answer, however little one walks or changes.
		takes := arrive - s.later
		slack := min(max(journeySlackSec, takes/4), 2*journeySlackSec)
		if s.ask.leastWalking {
			slack = max(4*journeySlackSec, takes)
		}
		s.best = min(s.best, arrive+slack)
	}
}

// sameSpot is whether two stops are one place. Some timetables have stops with no place.
func (j *journeyNet) sameSpot(a, b int32) bool {
	return a == b || (j.lat[a] != 0 || j.lon[a] != 0) && distM(j.lat[a], j.lon[a], j.lat[b], j.lon[b]) < goesBackM
}

// goesBack is whether a way ends where one of its rides began: it goes nowhere. Seen
// where the other platform of the same station is a few metres nearer.
func (s *journeySearch) goesBack(o *riding, op uint8, pattern int32, pos int) bool {
	net := s.ask.net
	stops := net.ops[op].stopsOf(&net.ops[op].patterns[pattern])
	end := net.base[op] + int32(stops[pos])
	for board, ready := net.base[op]+int32(stops[o.board]), o.ready; ; {
		if net.sameSpot(board, end) {
			return true
		}
		ride := s.readies[ready].ride
		if ride < 0 {
			return false
		}
		r := &s.rides[ride]
		board, ready = s.stopAt(r, r.board), r.ready
	}
}

// change walks from the stops just reached to those near them.
func (s *journeySearch) change(round int8) {
	net := s.ask.net
	for _, i := range s.arrived {
		r := s.readies[i]
		if r.past {
			continue
		}
		ride := &s.rides[r.ride]
		stop := net.base[ride.op] + int32(net.ops[ride.op].stopsOf(&net.ops[ride.op].patterns[ride.pattern])[ride.alight])
		for _, w := range net.walks[net.walkFrom[stop]:net.walkFrom[stop+1]] {
			metres := r.metres + int32(w.metres)
			if w.to == stop || s.ask.stepFree && net.stairs(stop, w.to) {
				continue
			}
			if metres > s.ask.limit {
				break
			}
			at := ride.arrive + int32(w.secs) + net.extra[net.opOf[w.to]] + s.walk(int32(w.metres))
			left := s.ask.rides - int(round)
			if s.late.on && at > s.late.ready[left][w.to] || s.hopeless(at+s.least.ready[left][w.to], metres, round+1, r.check) {
				continue
			}
			s.addReady(w.to, journeyReady{at: at, ride: r.ride, metres: metres, round: round, check: r.check, walked: true})
		}
	}
}

// legs are the rides of an answer, in order.
func (s *journeySearch) legs(f journeyFound) []journeyRide {
	var out []journeyRide
	for i := f.ride; i >= 0; {
		r := s.rides[i]
		out = append(out, r)
		i = s.readies[r.ready].ride
	}
	slices.Reverse(out)
	return out
}
