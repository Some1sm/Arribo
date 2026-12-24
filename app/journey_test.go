package main

// The search over all timetables (journeysearch.go) against every way there is, on
// small networks made at random, and what it does with the odd cases of real ones.

import (
	"fmt"
	"math"
	"math/rand"
	"slices"
	"testing"
	"time"
)

// randomRides are trips of a few lines among stops of a small area, some close
// enough to walk between.
func randomRides(r *rand.Rand, base int64) ([]railLeg, []string) {
	type stop struct {
		id       string
		lat, lon float64
	}
	stops := make([]stop, 14)
	var ids []string
	for i := range stops {
		stops[i] = stop{fmt.Sprintf("S%02d", i), 41.40 + r.Float64()*0.02, 2.10 + r.Float64()*0.03}
		if i%3 > 0 { // some in a row, each near the one before
			stops[i].lat, stops[i].lon = stops[i-1].lat+r.Float64()*0.003, stops[i-1].lon+r.Float64()*0.003
		}
		ids = append(ids, stops[i].id)
	}
	var rides []railLeg
	for line := range 9 {
		agency := []string{"fgc", "tmb", "amb"}[line%3]
		path := r.Perm(len(stops))[:3+r.Intn(4)]
		if r.Intn(4) == 0 {
			path = append(path, path[0]) // a loop
		}
		for trip := range 8 {
			at := base + int64(r.Intn(3*3600))
			for i := range len(path) - 1 {
				a, b := stops[path[i]], stops[path[i+1]]
				next := at + 60 + int64(r.Intn(900))
				rides = append(rides, railLeg{Agency: agency, Line: fmt.Sprint("L", line), Trip: fmt.Sprintf("t%d-%d", line, trip), BoardStop: a.id, AlightStop: b.id,
					BoardLat: a.lat, BoardLon: a.lon, AlightLat: b.lat, AlightLon: b.lon, Board: at, Alight: next})
				at = next + int64(r.Intn(2)*30)
			}
		}
	}
	return rides, ids
}

// everyWay is the soonest one can arrive with up to so many rides and so many
// metres on foot, trying all of them.
func everyWay(net *journeyNet, days [][]*netDay, from, to []journeyEnd, depart, limit int64, rides int, speed float64) []int64 {
	type here struct{ at, metres int64 }
	best := make([]int64, rides+1)
	for i := range best {
		best[i] = math.MaxInt64
	}
	ready := map[int32][]here{}
	add := func(m map[int32][]here, stop int32, h here) {
		for _, o := range m[stop] {
			if o.at <= h.at && o.metres <= h.metres {
				return
			}
		}
		m[stop] = append(slices.DeleteFunc(m[stop], func(o here) bool { return h.at <= o.at && h.metres <= o.metres }), h)
	}
	walk := func(m int64) int64 { return int64(walkSecsFor(float64(m), speed)) }
	for _, e := range from {
		add(ready, e.stop, here{depart + walk(int64(e.metres)) + journeyBoardSec, int64(e.metres)})
	}
	for k := 1; k <= rides; k++ {
		best[k] = best[k-1]
		next := map[int32][]here{}
		for op, n := range net.ops {
			for _, d := range days[op] {
				for pattern := range n.patterns {
					p := &n.patterns[pattern]
					stops := n.stopsOf(p)
					for _, lane := range d.lanes[d.from[pattern]:d.from[pattern+1]] {
						for _, t := range lane.trips {
							for b := range stops {
								for _, h := range ready[net.base[op]+int32(stops[b])] {
									if d.start+int64(n.left(t, b)) < h.at {
										continue
									}
									for e := b + 1; e < len(stops); e++ {
										at, stop := d.start+int64(n.reached(t, e)), net.base[op]+int32(stops[e])
										for _, x := range to {
											if m := h.metres + int64(x.metres); x.stop == stop && m <= limit {
												best[k] = min(best[k], at+walk(int64(x.metres)))
											}
										}
										for _, w := range net.walks[net.walkFrom[stop]:net.walkFrom[stop+1]] {
											if m := h.metres + int64(w.metres); m <= limit {
												add(next, w.to, here{at + int64(net.between(stop, w.to)) + walk(int64(w.metres)), m})
											}
										}
									}
								}
							}
						}
					}
				}
			}
		}
		ready = next
	}
	return best
}

func TestJourneysAgainstEveryWay(t *testing.T) {
	base := dayAt(2026, 12, 22, 9, 0).Unix()
	const speed = 80.0
	answers := 0
	for _, seed := range append(slices.Collect(seq64(40)), 628) { // 628: who gets there on foot does not walk on
		r := rand.New(rand.NewSource(seed))
		rides, ids := randomRides(r, base)
		dir, feeds := t.TempDir(), feedsOfRides(rides)
		var ops []*netTimetable
		for _, agency := range []string{"amb", "fgc", "tmb"} {
			tt, _ := importRailPlanTB(t, dir, agency, feeds[agency])
			n, err := packTimetable(t.Context(), agency, tt)
			if err != nil {
				t.Fatal(err)
			}
			ops = append(ops, n)
		}
		net, store := newJourneyNet(ops), &journeyStore{}
		var days [][]*netDay
		for _, n := range ops {
			d, err := store.around(t.Context(), n, base)
			if err != nil {
				t.Fatal(err)
			}
			days = append(days, d)
		}
		at := func(id string, metres int32) (out []journeyEnd) {
			for _, n := range ops {
				for _, stop := range net.station(n.agency, id) {
					for _, w := range net.walks[net.walkFrom[stop]:net.walkFrom[stop+1]] {
						i := slices.IndexFunc(out, func(e journeyEnd) bool { return e.stop == w.to })
						if i < 0 {
							out = append(out, journeyEnd{stop: w.to, metres: metres + int32(w.metres)})
						} else {
							out[i].metres = min(out[i].metres, metres+int32(w.metres))
						}
					}
				}
			}
			return out
		}
		for range 6 {
			a, b := ids[r.Intn(len(ids))], ids[r.Intn(len(ids))]
			if a == b {
				continue
			}
			from, to := at(a, int32(r.Intn(300))), at(b, int32(r.Intn(300)))
			if len(from) == 0 || len(to) == 0 {
				continue
			}
			depart, limit := base+int64(r.Intn(3600)), int32(400+r.Intn(1200))
			ask := &journeyAsk{net: net, days: days, origins: from, dests: to, depart: depart, speed: speed, limit: limit,
				rules: &rideRules{ops: make([][]*routeRule, len(ops))}, live: make([]*netLive, len(ops))}
			want := everyWay(net, days, from, to, depart, int64(limit), journeyMaxRides, speed)
			s := newJourneySearch(ask)
			pool := journeyPool{s: s, from: &journeyPlace{ends: from}, to: &journeyPlace{ends: to}}
			for k := 1; k <= journeyMaxRides; k++ {
				ask.rides = k
				s.bound(k, journeyHorizon)
				got := int64(math.MaxInt64)
				for _, f := range s.run(0, journeyHorizon) {
					got = min(got, depart+int64(f.arrive))
				}
				if want[k] > depart+journeyHorizon {
					want[k] = math.MaxInt64 // tomorrow, too far ahead
				}
				// An extra change that wins less than two minutes is left out.
				if got < want[k] || got-journeyGainSec*int64(k-1) > want[k] {
					t.Fatalf("seed %d, %s to %s with %d rides: arrives %d, the soonest is %d", seed, a, b, k, got-base, want[k]-base)
				}
			}
			pool.search(t.Context(), journeyMaxRides)
			for _, o := range pool.list {
				answers++
				ready := int64(o.leave) + depart + int64(s.walk(o.rides[0].metres)) + journeyBoardSec
				for i, ride := range o.rides {
					n, d := ops[ride.op], days[ride.op][ride.day]
					board, alight := d.start+int64(n.left(ride.trip, int(ride.board))), d.start+int64(n.reached(ride.trip, int(ride.alight)))
					if board < ready || alight < board || ride.board >= ride.alight || board != depart+int64(ride.leaves) {
						t.Fatalf("seed %d: ride %d of %+v cannot be taken", seed, i, o)
					}
					if i+1 < len(o.rides) {
						next := &o.rides[i+1]
						ready = alight + int64(net.between(s.stopAt(&ride, ride.alight), s.stopAt(next, next.board))) + int64(s.walk(next.metres-ride.metres))
					}
				}
			}
			// Who leaves later finds the best way too, though the search knows of the first.
			later := int32(1800 + r.Intn(3600))
			longest := pool.longest()
			pool.leaving(later, min(pool.fewest(), journeyMaxRides), journeyMaxRides)
			want = everyWay(net, days, from, to, depart+int64(later), int64(limit), journeyMaxRides, speed)
			if soonest := want[journeyMaxRides]; soonest <= depart+int64(later+min(longest, journeyHorizon)) &&
				(pool.first == nil || depart+int64(pool.first.arrive)-journeyGainSec*(journeyMaxRides-1) > soonest) {
				t.Fatalf("seed %d, %s to %s, leaving %d later: %+v, the soonest arrives %d", seed, a, b, later, pool.first, soonest-base)
			}
			for i := range pool.list {
				for j := range pool.list {
					if i != j && pool.list[i].beats(&pool.list[j]) {
						t.Fatalf("seed %d: a journey another one beats", seed)
					}
				}
			}
			s.close()
		}
	}
	if answers < 200 {
		t.Fatalf("only %d journeys to compare", answers)
	}
}

func rideOf(agency, trip, line, from, to string, board, alight int64) railLeg {
	at := map[string][2]float64{"A": {41.40, 2.10}, "B": {41.42, 2.12}, "C": {41.45, 2.15}, "D": {41.50, 2.20}}
	return railLeg{Agency: agency, Trip: trip, Line: line, BoardStop: from, AlightStop: to, Board: board, Alight: alight,
		BoardLat: at[from][0], BoardLon: at[from][1], AlightLat: at[to][0], AlightLon: at[to][1]}
}

func endsAt(agency, stop string) map[string]railEnd {
	return map[string]railEnd{agency + "\x00" + stop: {Agency: agency, StopID: stop}}
}

func tripsOf(itins []railItin) (out []string) {
	for _, it := range itins {
		s := ""
		for _, l := range it.Legs {
			s += " " + l.Trip
		}
		out = append(out, s[1:])
	}
	return out
}

// Nobody leaves home for the first bus when the third one makes the same train.
func TestJourneysLeaveAsLateAsTheyCan(t *testing.T) {
	t0 := dayAt(2026, 12, 22, 9, 0).Unix()
	var rides []railLeg
	for i := range int64(4) { // the last one arrives too late for the train
		rides = append(rides, rideOf("tmb", fmt.Sprint("bus", i), "H1", "A", "B", t0+600+600*i, t0+1200+600*i))
	}
	rides = append(rides, rideOf("tmb", "train", "R1", "B", "C", t0+2400+railChangeSec, t0+4000))
	got := journeysOfRides(t, [][]railLeg{rides}, endsAt("tmb", "A"), endsAt("tmb", "C"), t0, 80, 2000, "fastest")
	if want := []string{"bus2 train"}; !slices.Equal(tripsOf(got), want) {
		t.Fatalf("got %v, want %v", tripsOf(got), want)
	}
}

// A circular bus passes the stop again: who gets on at the end of the loop goes the
// short way, who gets on at its start is not taken around for nothing.
func TestJourneysOnALoop(t *testing.T) {
	t0 := dayAt(2026, 12, 22, 9, 0).Unix()
	var rides []railLeg
	for i, stops := range []string{"AB", "BC", "CA", "AD"} {
		rides = append(rides, rideOf("tmb", "loop", "C1", stops[:1], stops[1:], t0+600+600*int64(i), t0+1200+600*int64(i)))
	}
	got := journeysOfRides(t, [][]railLeg{rides}, endsAt("tmb", "A"), endsAt("tmb", "D"), t0, 80, 2000, "fastest")
	if len(got) != 1 || len(got[0].Legs) != 1 || got[0].Legs[0].Board != t0+2400 || got[0].Legs[0].Stops != 1 {
		t.Fatalf("got %+v", got)
	}
}

// Each line of a file that lacks the day has the times of the nearest day like it
// with that line, and says so.
func TestJourneysOnADayTheFileLacks(t *testing.T) {
	feed := map[string]string{
		"agency.txt":         "agency_id,agency_name,agency_url,agency_timezone\nX,X,http://example.com,Europe/Madrid\n",
		"routes.txt":         "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,X,L1,L1,3\nR2,X,L2,L2,3\n",
		"trips.txt":          "route_id,service_id,trip_id,trip_headsign,direction_id\nR1,S1,early,B,0\nR1,S2,late,B,0\nR2,S1,other,C,0\n",
		"stops.txt":          "stop_id,stop_name,stop_lat,stop_lon\nA,A,41.40,2.10\nB,B,41.42,2.12\nC,C,41.45,2.15\n",
		"stop_times.txt":     "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nearly,09:00:00,09:00:00,A,1\nearly,09:10:00,09:10:00,B,2\nlate,10:00:00,10:00:00,A,1\nlate,10:10:00,10:10:00,B,2\nother,09:30:00,09:30:00,B,1\nother,09:40:00,09:40:00,C,2\n",
		"calendar_dates.txt": "service_id,date,exception_type\nS1,20260505,1\nS2,20260512,1\n",
	}
	tt, _ := importRailPlanTB(t, t.TempDir(), "rubibus", feed)
	n, err := packTimetable(t.Context(), "rubibus", tt)
	if err != nil {
		t.Fatal(err)
	}
	d, err := n.on(t.Context(), time.Date(2026, 5, 19, 12, 0, 0, 0, madrid))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for i := range n.patterns {
		for _, lane := range d.lanes[d.from[i]:d.from[i+1]] {
			for _, trip := range lane.trips {
				got = append(got, fmt.Sprintf("%s %s %s", n.routes[n.patterns[i].route].line, clockOf(d.start+int64(n.left(trip, 0))), d.marks[n.patterns[i].route].kind()))
			}
		}
	}
	slices.Sort(got)
	if want := []string{"L1 10:00 " + rideEnded, "L2 09:30 " + rideEnded}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func clockOf(at int64) string { return time.Unix(at, 0).In(madrid).Format("15:04") }

// Between two stops of Mataró's own buses its planner answers alone by day, and
// nobody is taken by bus from a station to itself.
func TestJourneysNotAcrossTown(t *testing.T) {
	at := func(lat, lon float64, stops ...railEnd) (*Obj, *journeyPlace) {
		p := &journeyPlace{stops: map[int32]railEnd{}}
		for _, e := range stops {
			p.stops[int32(len(e.StopID))] = e
		}
		return O("lat", lat, "lon", lon), p
	}
	noon := time.Date(2026, 12, 22, 12, 0, 0, 0, madrid).Unix()
	city, train := railEnd{Agency: mataroAgency.ID, StopID: "1"}, railEnd{Agency: "renfe_rodalies", StopID: "22"}
	for _, c := range []struct {
		name     string
		from, to railEnd
		toLat    float64
		want     bool
	}{
		{"two of its stops", city, railEnd{Agency: mataroAgency.ID, StopID: "333"}, 41.5493, true},
		{"from a station", train, city, 41.5493, false},
		{"a station to itself", train, train, 41.5553, true},
		{"far", city, railEnd{Agency: "gencat_bus", StopID: "4444"}, 41.3, false},
	} {
		f, from := at(41.5553, 2.42927, c.from)
		o, to := at(c.toLat, 2.42929, c.to)
		if got := acrossTown(O("from", f, "to", o), from, to, noon); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
