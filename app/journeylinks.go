package main

// The timetables of all operators together: one number for every stop, and the
// stops one can walk to from each to change.

import (
	"context"
	"log"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// railSamePlatformM is how far apart two platforms can be before the change
// between them is a walk of its own.
const railSamePlatformM = 100.0

type journeyNet struct {
	ops    []*netTimetable
	broken []error // of the timetables that could not be read
	base   []int32 // of each operator's stops
	opOf   []uint8
	lat    []float64
	lon    []float64
	place  []int32 // the station of each stop
	foot   *stopWalks
	onFoot []uint32 // the place of each stop in foot
	extra  []int32  // seconds more to change to each operator

	// Where one can go from each stop: walks[walkFrom[s]:walkFrom[s+1]], itself first.
	walks    []netWalk
	rules    atomic.Pointer[rideRules]
	walkFrom []int32
	cells    map[[2]int16][]int32
}

type netWalk struct {
	to     int32
	metres uint16 // in a straight line; 0 within a platform's reach
	secs   uint16 // to change there, the walk not counted
}

func cellOf(lat, lon float64) [2]int16 {
	return [2]int16{int16(math.Floor(lat * 100)), int16(math.Floor(lon * 100))}
}

func (j *journeyNet) stop(s int32) *railStop {
	op := j.opOf[s]
	return &j.ops[op].stops.all[s-j.base[op]]
}

// calls is whether any trip calls at a stop: the file has stations too.
func (j *journeyNet) calls(s int32) bool {
	n, at := j.ops[j.opOf[s]], s-j.base[j.opOf[s]]
	return n.atFrom[at] < n.atFrom[at+1]
}

func newJourneyNet(ops []*netTimetable) *journeyNet {
	j := &journeyNet{ops: ops, cells: map[[2]int16][]int32{}, foot: knownStopWalks()}
	stations := map[string]int32{}
	groups := [][]int32{}
	var inside []bool // of a station
	for i, n := range ops {
		extra := int32(0)
		if n.agency == renfeLDAgencyID {
			extra = bookedExtraSec
		}
		j.extra = append(j.extra, extra)
		j.base = append(j.base, int32(len(j.lat)))
		clear(stations)
		for k := range n.stops.all {
			s, id := &n.stops.all[k], int32(len(j.lat))
			j.lat, j.lon, j.opOf = append(j.lat, s.lat), append(j.lon, s.lon), append(j.opOf, uint8(i))
			g, ok := stations[s.key]
			if !ok {
				g = int32(len(groups))
				stations[s.key] = g
				groups = append(groups, nil)
			}
			j.place = append(j.place, g)
			j.onFoot = append(j.onFoot, j.foot.place(s.lat, s.lon))
			inside = append(inside, n.station(int32(k)))
			if n.atFrom[k] == n.atFrom[k+1] {
				continue
			}
			groups[g] = append(groups[g], id)
			if s.lat != 0 {
				c := cellOf(s.lat, s.lon)
				j.cells[c] = append(j.cells[c], id)
			}
		}
	}
	j.walkFrom = make([]int32, len(j.lat)+1)
	var near []netWalk
	for s := range int32(len(j.lat)) {
		j.walkFrom[s] = int32(len(j.walks))
		if !j.calls(s) {
			continue
		}
		near = near[:0]
		j.around(j.lat[s], j.lon[s], railChangeWalkMaxM, func(to int32, m float64) {
			if m, ok := j.foot.between(j.onFoot[s], j.onFoot[to], m); ok && j.place[to] != j.place[s] {
				near = append(near, netWalk{to: to, metres: uint16(math.Round(m))})
			}
		})
		for _, to := range groups[j.place[s]] {
			if m := distM(j.lat[s], j.lon[s], j.lat[to], j.lon[to]); to != s && m <= railSamePlatformM {
				near = append(near, netWalk{to: to})
			} else if to != s {
				near = append(near, netWalk{to: to, metres: uint16(math.Round(min(m, math.MaxUint16)))})
			}
		}
		for i := range near {
			near[i].secs = j.changeSec(s, near[i].to, inside)
		}
		self := []netWalk{{to: s, secs: j.changeSec(s, s, inside)}}
		if said := j.ops[j.opOf[s]].changes[uint16(s-j.base[j.opOf[s]])]; len(said) > 0 {
			self, near = self[:1], j.saidBy(s, append(near, self[0]))
			i := slices.IndexFunc(near, func(w netWalk) bool { return w.to == s })
			self[0] = near[i] // before Delete, which clears what it leaves behind
			near = slices.Delete(near, i, i+1)
		}
		slices.SortFunc(near, func(a, b netWalk) int {
			if a.metres != b.metres {
				return int(a.metres) - int(b.metres)
			}
			return int(a.to - b.to)
		})
		j.walks = append(append(j.walks, self...), near...)
	}
	j.walkFrom[len(j.lat)] = int32(len(j.walks))
	j.walks = slices.Clone(j.walks)
	return j
}

// around calls fn for every stop with service this near a point.
func (j *journeyNet) around(lat, lon, metres float64, fn func(stop int32, m float64)) {
	if lat == 0 && lon == 0 {
		return
	}
	dLat := metres / 110574 * 1.05
	dLon := metres / (111320 * max(0.1, math.Cos(lat*math.Pi/180))) * 1.05
	lo, hi := cellOf(lat-dLat, lon-dLon), cellOf(lat+dLat, lon+dLon)
	for y := lo[0]; y <= hi[0]; y++ {
		for x := lo[1]; x <= hi[1]; x++ {
			for _, s := range j.cells[[2]int16{y, x}] {
				if m := distM(lat, lon, j.lat[s], j.lon[s]); m <= metres {
					fn(s, m)
				}
			}
		}
	}
}

// ---- kept ready ----

// journeyStore keeps the packed timetables and the days last asked for.
type journeyStore struct {
	net  atomic.Pointer[journeyNet]
	kept atomic.Bool // renewed in the background: searches take the last one

	mu     sync.Mutex
	packed map[string]*netTimetable
	broken map[string]brokenTimetable
	city   *netTimetable // Mataró's

	daysMu sync.Mutex
	days   map[*netTimetable][]*netDay // the last few, oldest first
}

// brokenTimetable is one that could not be read, to be tried again after a while.
type brokenTimetable struct {
	tt  *rtTimetable
	err error
	at  time.Time
}

const journeyRetry = time.Minute

// journeyDays is how many days of each timetable stay worked out: today and its
// neighbours, and as many of another date.
const journeyDays = 6

// get is the net of the timetables on disk.
func (s *journeyStore) get(ctx context.Context, tts *railTimetables) (*journeyNet, error) {
	if s.kept.Load() {
		if net := s.net.Load(); net != nil {
			return net, nil
		}
	}
	return s.renew(ctx, tts)
}

// renew packs the timetables that are new. One that cannot be read does not take the
// others with it.
func (s *journeyStore) renew(ctx context.Context, tts *railTimetables) (*journeyNet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.packed == nil {
		s.packed, s.broken = map[string]*netTimetable{}, map[string]brokenTimetable{}
	}
	var ops []*netTimetable
	var broken []error
	start := time.Now()
	for _, info := range railPlanOperators() {
		tt, err := tts.get(info.ID)
		if err != nil {
			continue // no timetable of it yet
		}
		n := s.packed[info.ID]
		if n == nil || n.tt != tt {
			b := s.broken[info.ID]
			if b.tt != tt || time.Since(b.at) > journeyRetry {
				b = brokenTimetable{tt: tt, at: time.Now()}
				if recoverRun("Planner:pack", func() { n, b.err = packTimetable(ctx, info.ID, tt) }) {
					b.err = errRecoveredPanic
				}
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				if b.err != nil {
					log.Printf("[Planner] timetable of %s not read: %v", info.ID, b.err)
					s.broken[info.ID] = b
				} else {
					delete(s.broken, info.ID)
					s.keep(n)
				}
			}
			if b.err != nil {
				broken = append(broken, b.err)
				continue
			}
		}
		ops = append(ops, n)
	}
	if s.city == nil {
		s.city = packCity()
	}
	if s.city != nil {
		ops = append(ops, s.city)
	}
	if old := s.net.Load(); old != nil && slices.Equal(ops, old.ops) && len(broken) == len(old.broken) {
		return old, nil
	}
	net := newJourneyNet(ops)
	net.broken = broken
	s.net.Store(net)
	log.Printf("[Planner] Timetables of %d operators ready (%d stops, %d trips) in %d ms.", len(ops), len(net.lat), net.trips(), time.Since(start).Milliseconds())
	return net, nil
}

func (j *journeyNet) trips() int {
	count := 0
	for _, n := range j.ops {
		count += len(n.trips)
	}
	return count
}

// keep puts a timetable in the place of the one before it, whose days go.
func (s *journeyStore) keep(n *netTimetable) {
	s.daysMu.Lock()
	defer s.daysMu.Unlock()
	if s.days == nil {
		s.days = map[*netTimetable][]*netDay{}
	}
	delete(s.days, s.packed[n.agency])
	s.packed[n.agency] = n
}
