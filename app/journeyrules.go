package main

// What a ride of the packed timetable can and cannot be, line by line: a train to
// book, a line two companies publish, a bus where some stops are only to get on, a
// closed section or stop. And what the operators say live of today's trips.

import (
	"context"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"arribo/internal/sqlitec"
)

// routeRule is nil for a line without anything special.
type routeRule struct {
	train  bool // whose seat is booked
	twin   bool // its operator publishes it too
	cover  *railCover
	mov    *movSnapshot // with stops only to get on or off
	line   string
	agency string
	shut   *lineShut
	trips  map[int32]string // ids of its trips, when a closed section asks for them
	seen   *rideMemo
}

// rideMemo keeps what the slow rules said of the rides of a line, while what they
// were worked out from is the same.
type rideMemo struct {
	cover  *rtCatalogOp
	static any
	mu     sync.Mutex
	rides  map[uint64]uint8
}

const (
	rideFine = iota + 1
	rideNever
	rideTwin // its operator goes there too
)

// rideUnsure marks a bus of a line published twice between places its operator joins
// at other times: only one of the two timetables has it.
const rideUnsure = legHoliday(math.MaxUint8)

func (r *routeRule) booked() bool { return r != nil && r.train }

// byStop is whether what one can do depends on the stops.
func (r *routeRule) byStop() bool { return r != nil && (r.twin || r.mov != nil || r.shut != nil) }

// ride says whether one can go from one stop of a trip to another, and why its
// times are not certain.
func (r *routeRule) ride(d *netDay, n *netTimetable, p *netPattern, trip int32, board, alight int, mark legHoliday) (bool, legHoliday) {
	stops := n.stopsOf(p)
	b, e := stops[board], stops[alight]
	if r == nil {
		return true, mark
	}
	if r.twin || r.mov != nil {
		switch r.kind(n, b, e) {
		case rideNever:
			return false, 0
		case rideTwin:
			return true, rideUnsure
		}
	}
	if r.shut != nil {
		if why, _ := r.shut.ride(r.trips[n.trips[trip].row], n.stops.all[b].id, n.stops.all[e].id, d.start+int64(n.left(trip, board))); why != "" {
			return true, legHolidayOf(why)
		}
	}
	return true, mark
}

func (r *routeRule) kind(n *netTimetable, b, e uint16) uint8 {
	key := uint64(b)<<16 | uint64(e)
	r.seen.mu.Lock()
	defer r.seen.mu.Unlock()
	k := r.seen.rides[key]
	if k == 0 {
		from, to := &n.stops.all[b], &n.stops.all[e]
		switch {
		case r.mov != nil && !movLegAllowedInSnapshot(r.mov, r.line, from.lat, from.lon, to.lat, to.lon):
			k = rideNever
		case r.twin && r.cover.joins(r.agency, *from, *to):
			k = rideTwin
		default:
			k = rideFine
		}
		r.seen.rides[key] = k
	}
	return k
}

// rideRules are the rules of every line at the moment of a search.
type rideRules struct {
	ops [][]*routeRule
	// What they were worked out from.
	notes *noticeIndex
	mov   *movSnapshot
	twins *busDedupSnapshot
}

func (r *rideRules) of(op uint8, n *netTimetable, pattern int32) *routeRule {
	if r.ops[op] == nil {
		return nil
	}
	return r.ops[op][n.patterns[pattern].route]
}

// newRideRules looks at the notices, the live lines of Moventis and the lines
// published twice, as they are now.
func newRideRules(ctx context.Context, net *journeyNet) *rideRules {
	notes, twins := notices(), getBusDedupSnapshot()
	var mov *movSnapshot
	if p := movLive.Load(); p != nil {
		if snap := p.snap.Load(); snap != nil && snap.Static != nil {
			mov = snap
		}
	}
	if r := net.rules.Load(); r != nil && r.notes == notes && r.mov == mov && r.twins == twins {
		return r
	}
	r := &rideRules{ops: make([][]*routeRule, len(net.ops)), notes: notes, mov: mov, twins: twins}
	whole := true
	for i, n := range net.ops {
		hidden := plannerSuppressedLinesForAgency(n.agency)
		tracks := notes.tracks(ctx, n.agency, n.tt)
		moves := mov != nil && (n.agency == gencatBusAgencyID || strings.HasPrefix(n.agency, "moventis"))
		for k := range n.routes {
			line := n.routes[k].line
			rule := routeRule{line: line, agency: n.agency, train: reservedTrain(n.agency, line)}
			if operator, twice := hidden[line]; twice {
				rule.twin, rule.cover = true, railCoverOf(operator)
			}
			if moves && mov.hasOneWayStops(line) {
				rule.mov = mov
			}
			if rule.shut = notes.shutLine(n.agency, line, tracks); rule.shut != nil && len(rule.shut.tracks) > 0 {
				rule.trips = n.tripIDs(ctx, int32(k))
				whole = whole && rule.trips != nil
			}
			if !rule.train && !rule.twin && rule.mov == nil && rule.shut == nil {
				continue
			}
			if rule.twin || rule.mov != nil {
				rule.seen = n.memo(int32(k), &rule)
			}
			if r.ops[i] == nil {
				r.ops[i] = make([]*routeRule, len(n.routes))
			}
			r.ops[i][k] = &rule
		}
	}
	if whole && ctx.Err() == nil {
		net.rules.Store(r)
	}
	return r
}

// hasOneWayStops is whether a line has stops only to get on or only to get off.
func (s *movSnapshot) hasOneWayStops(line string) bool {
	return slices.ContainsFunc(s.routesForNormLine(ambNormLine(line)), func(r movRoute) bool {
		return slices.ContainsFunc(r.Stops, func(p movStop) bool {
			return p.SubeBaja == movSubeBajaAlightOnly || p.SubeBaja == movSubeBajaBoardOnly
		})
	})
}

// memo is the line's, new when what it was worked out from changed.
func (n *netTimetable) memo(route int32, r *routeRule) *rideMemo {
	var cover *rtCatalogOp
	var static any
	if r.cover != nil {
		cover = r.cover.op
	}
	if r.mov != nil {
		static = r.mov.Static
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	m := n.memos[route]
	if m == nil || m.cover != cover || m.static != static {
		if n.memos == nil {
			n.memos = map[int32]*rideMemo{}
		}
		m = &rideMemo{cover: cover, static: static, rides: map[uint64]uint8{}}
		n.memos[route] = m
	}
	return m
}

// tripIDs are the ids of a line's trips, by row.
func (n *netTimetable) tripIDs(ctx context.Context, route int32) map[int32]string {
	n.mu.Lock()
	out, known := n.ids[route]
	n.mu.Unlock()
	if known {
		return out
	}
	out = map[int32]string{}
	if eachRow(ctx, n.tt.db, `SELECT t.rowid, t.trip_id FROM routes r JOIN trips t ON t.route_id = r.route_id
	  WHERE COALESCE(NULLIF(r.short_name, ''), r.route_id) = ? AND COALESCE(r.route_type, 3) = ?`, []any{n.routes[route].line, int64(n.routes[route].kind)}, func(w *sqlitec.Row) bool {
		out[int32(w.Int(0))] = strings.Clone(w.Text(1))
		return true
	}) != nil {
		return nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.ids == nil {
		n.ids = map[int32]map[int32]string{}
	}
	n.ids[route] = out
	return out
}

// ---- live ----

// netLive is what an operator says of its trips now.
type netLive struct {
	delays   map[int32]int32 // of the trips with a vehicle, by their place in the timetable
	canceled map[int32]bool
	patterns map[int32]bool // with a trip in either
	now      int64
}

// netLiveLane is netLive for the trips of one pattern on one day.
type netLiveLane struct {
	*netLive
	start int64 // of the day
}

func (l *netLive) on(d *netDay, pattern int32) *netLiveLane {
	if l == nil || !l.patterns[pattern] || d.start > l.now+railPlanLiveWindow || d.start+int64(48*3600) < l.now {
		return nil
	}
	return &netLiveLane{l, d.start}
}

// of is the delay of a trip that leaves at that second, and whether it runs. What
// is said now is of the trips of now, not of the same ones tomorrow.
func (l *netLiveLane) of(trip, left int32) (int32, bool) {
	if l == nil {
		return 0, true
	}
	if at := l.start + int64(left); at < l.now-railMaxDelaySec || at > l.now+railPlanLiveWindow {
		return 0, true
	}
	return l.delays[trip], !l.canceled[trip]
}

// catch is the first trip that really leaves a stop from a moment on.
func (l *netLiveLane) catch(n *netTimetable, lane *netLane, pos int, from int32) (int32, int32) {
	best, delay, leaves := int32(-1), int32(0), int32(math.MaxInt32)
	first, _ := slices.BinarySearchFunc(lane.trips, from-railMaxDelaySec, func(t, at int32) int { return int(n.left(t, pos) - at) })
	for i := first; i < len(lane.trips); i++ {
		t := lane.trips[i]
		left := n.left(t, pos)
		if left < 0 {
			continue
		}
		if left+railMinDelaySec > leaves {
			break
		}
		late, runs := l.of(t, left)
		if runs && left+late >= from && left+late < leaves {
			best, delay, leaves = int32(i), late, left+late
		}
	}
	return best, delay
}

// liveOf reads what is known of today's trips, for trips one can plan with.
func (n *netTimetable) liveOf(ctx context.Context, now int64) *netLive {
	pp := rtLivePollers.Load()
	if pp == nil {
		return nil
	}
	var s *rtSnapshot
	nowTime := time.Unix(now, 0)
	for _, p := range *pp {
		if p.src.AgencyID == n.agency {
			if x := p.snap.Load(); x != nil && rtTripsFresh(n.agency, x, nowTime) {
				s = x
			}
		}
	}
	if s == nil {
		return nil
	}
	n.mu.Lock()
	if n.liveFrom == s {
		out := n.live
		n.mu.Unlock()
		if out != nil {
			at := *out
			at.now = now
			return &at
		}
		return nil
	}
	n.mu.Unlock()
	running := map[string]bool{}
	for i := range s.Vehicles {
		if v := &s.Vehicles[i]; v.TripID != "" && rtVehicleFresh(n.agency, s, v, nowTime) {
			running[v.TripID] = true
		}
	}
	for id := range s.TripVehicles {
		running[id] = id != ""
	}
	out := &netLive{delays: map[int32]int32{}, canceled: map[int32]bool{}, patterns: map[int32]bool{}, now: now}
	for id, on := range running {
		if d, ok := s.TripDelays[id]; on && ok && int(d) >= railMinDelaySec && int(d) <= railMaxDelaySec {
			if t, ok := n.tripOf(ctx, id); ok {
				out.delays[t] = int32(d)
			}
		}
	}
	for id, gone := range s.Canceled {
		if t, ok := n.tripOf(ctx, id); ok && gone {
			out.canceled[t] = true
		}
	}
	for t := range out.delays {
		out.patterns[n.patternOf(t)] = true
	}
	for t := range out.canceled {
		out.patterns[n.patternOf(t)] = true
	}
	if len(out.patterns) == 0 {
		out = nil
	}
	if ctx.Err() == nil {
		n.mu.Lock()
		n.liveFrom, n.live = s, out
		n.mu.Unlock()
	}
	return out
}

// tripOf is the place of a trip in the timetable.
func (n *netTimetable) tripOf(ctx context.Context, id string) (int32, bool) {
	row, ok := n.tt.lookupInt64(ctx, "\x03"+id, `SELECT rowid FROM trips WHERE trip_id = ? LIMIT 1`, id)
	if !ok || row <= 0 || row >= int64(len(n.byRow)) || n.byRow[row] < 0 {
		return 0, false
	}
	return n.byRow[row], true
}

func (n *netTimetable) patternOf(trip int32) int32 {
	i, _ := slices.BinarySearchFunc(n.patterns, trip, func(p netPattern, t int32) int {
		if p.end <= t {
			return -1
		}
		return 1
	})
	return int32(i)
}
