package main

// Reading the rides at both ends of a journey. Around a big station they are
// tens of thousands, and nearly none of them meets a ride of the other end: the
// smaller end is read first, and then only the rides that can meet it.

import (
	"context"
	"maps"
	"math"
	"slices"
	"sync"
)

const railPruneRatio = 2 // the larger end waits for the other when it is that much larger

// railSide is one end of a journey: its stops and the rides read there.
type railSide struct {
	leaving   bool
	agencies  []string
	stops     map[string][]string
	groups    map[string]map[string][]string // operator -> stop -> platforms of its station
	platforms map[string][]string            // operator -> all of those
	looks     []*railLook                    // by operator, as in agencies
	pruned    bool                           // the looks hold only rides that meet the other end
}

func newRailSide(ends map[string]railEnd, leaving bool) *railSide {
	s := &railSide{leaving: leaving, stops: map[string][]string{}, groups: map[string]map[string][]string{}, platforms: map[string][]string{}}
	for _, e := range ends {
		s.stops[e.Agency] = append(s.stops[e.Agency], e.StopID)
	}
	for _, ids := range s.stops {
		slices.Sort(ids)
	}
	s.agencies = slices.Sorted(maps.Keys(s.stops))
	s.looks = make([]*railLook, len(s.agencies))
	return s
}

// size is how much there is to read, by what an earlier look found.
func (s *railSide) size() (rows, stops int) {
	for _, l := range s.looks {
		if l != nil {
			rows += len(l.legs)
		}
	}
	for _, ids := range s.stops {
		stops += len(ids)
	}
	return rows, stops
}

// railReader runs the queries of one look, a few at a time; the first error
// stops the others.
type railReader struct {
	k      *Worker
	ctx    context.Context
	cancel context.CancelFunc
	sem    chan struct{}
	wg     sync.WaitGroup
	mu     sync.Mutex
	err    error
}

func (r *railReader) fail(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err == nil {
		r.err = err
		r.cancel()
	}
}

func (r *railReader) spawn(fn func()) bool {
	select {
	case r.sem <- struct{}{}:
	case <-r.ctx.Done():
		return false
	}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer func() { <-r.sem }()
		if recoverRun("RailPlan:query", fn) {
			r.fail(errRecoveredPanic)
		}
	}()
	return true
}

// read starts reading the rides of [from, to] at one end. only: just those that
// get off (or on) at these stops of each operator (nil: all). Without rides it
// only looks the platforms up, and a timetable that fails is left out.
func (r *railReader) read(s *railSide, from, to int64, only map[string][]string, rides bool) {
	s.pruned = only != nil
	var mu sync.Mutex // of the platforms, while the first operators are still read
	for i, ag := range s.agencies {
		mu.Lock()
		ids, known := s.platforms[ag]
		mu.Unlock()
		prev := takeLook(s.looks, i)
		if only != nil && len(only[ag]) == 0 {
			continue
		}
		if !r.spawn(func() {
			tt, err := r.k.railTT.get(ag)
			if err != nil {
				return
			}
			if !known {
				groups, err := tt.stationPlatformGroups(r.ctx, s.stops[ag])
				if err != nil {
					if rides || r.ctx.Err() != nil {
						r.fail(err)
					}
					return
				}
				ids = flattenPlatformGroups(groups)
				mu.Lock()
				s.groups[ag], s.platforms[ag] = groups, ids
				mu.Unlock()
			}
			if !rides {
				return
			}
			look, err := tt.railLegsLook(r.ctx, ag, ids, s.leaving, from, to, prev, only[ag]...)
			if err != nil {
				r.fail(err)
				return
			}
			s.looks[i] = look
		}) {
			break
		}
	}
}

// readRailSides reads the rides that leave the origin and those that reach the
// destination. With prune, the larger end only has the rides that meet the other.
func (k *Worker) readRailSides(ctx context.Context, orig, dest *railSide, from, leaveTo, arriveTo int64, directOnly, prune bool) error {
	r := &railReader{k: k, sem: make(chan struct{}, railPlanMaxConcurrency)}
	r.ctx, r.cancel = context.WithCancel(ctx)
	defer r.cancel()
	done := func() error {
		r.wg.Wait()
		if r.err == nil {
			r.err = ctx.Err()
		}
		return r.err
	}
	small, smallTo, big, bigTo := orig, leaveTo, dest, arriveTo
	smallRows, smallStops := small.size()
	bigRows, bigStops := big.size()
	if bigRows < smallRows || (bigRows == smallRows && bigStops < smallStops) {
		small, smallTo, big, bigTo = big, bigTo, small, smallTo
		smallRows, smallStops, bigRows, bigStops = bigRows, bigStops, smallRows, smallStops
	}
	if smallRows+bigRows == 0 {
		smallRows, bigRows = smallStops, bigStops
	}
	if !prune || directOnly || bigRows < railPruneRatio*smallRows {
		r.read(orig, from, leaveTo, nil, true)
		r.read(dest, from, arriveTo, nil, !directOnly)
		return done()
	}
	r.read(small, from, smallTo, nil, true)
	if err := done(); err != nil {
		return err
	}
	only, err := k.stopsMeeting(r.ctx, small, big)
	if err != nil {
		return err
	}
	r.read(big, from, bigTo, only, true)
	return done()
}

// stopsMeeting are the stops, of each operator of the larger end, where one of
// its rides can meet one of the smaller end: those a change can reach, and the
// platforms of the smaller end itself, for a ride without changes.
func (k *Worker) stopsMeeting(ctx context.Context, small, big *railSide) (map[string][]string, error) {
	type place struct{ lat, lon float64 }
	cell := func(lat, lon float64) [2]int { return [2]int{int(math.Floor(lat * 200)), int(math.Floor(lon * 150))} }
	places := map[[2]int][]place{}
	stations, seen := map[string]bool{}, map[string]bool{}
	for _, look := range small.looks {
		if look == nil {
			continue
		}
		for i := range look.legs {
			l := &look.legs[i]
			id, station, at := l.BoardStop, l.BoardKey, place{l.BoardLat, l.BoardLon}
			if small.leaving {
				id, station, at = l.AlightStop, l.AlightKey, place{l.AlightLat, l.AlightLon}
			}
			if key := l.Agency + "\x00" + id; !seen[key] {
				seen[key], stations[station] = true, true
				c := cell(at.lat, at.lon)
				places[c] = append(places[c], at)
			}
		}
	}
	meets := func(s *railStop) bool {
		c := cell(s.lat, s.lon)
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				for _, p := range places[[2]int{c[0] + dy, c[1] + dx}] {
					if distM(p.lat, p.lon, s.lat, s.lon) <= railChangeWalkMaxM {
						return true
					}
				}
			}
		}
		return false
	}
	out := make(map[string][]string, len(big.agencies))
	for _, ag := range big.agencies {
		t, err := k.railTT.get(ag)
		if err != nil {
			continue
		}
		stops, err := railStopsOf(ctx, ag, t)
		if err != nil {
			return nil, err
		}
		ids := slices.Clone(small.platforms[ag])
		for i := range stops.all {
			if s := &stops.all[i]; stations[ag+":"+s.key] || meets(s) {
				ids = append(ids, s.id)
			}
		}
		out[ag] = ids
	}
	return out, nil
}

// laterDirects are the rides of [from, to] from one end to the other without
// changes.
func (k *Worker) laterDirects(ctx context.Context, orig, dest *railSide, from, to int64) ([]railLeg, error) {
	r := &railReader{k: k, sem: make(chan struct{}, railPlanMaxConcurrency)}
	r.ctx, r.cancel = context.WithCancel(ctx)
	defer r.cancel()
	straight := *orig
	straight.looks = make([]*railLook, len(orig.agencies))
	r.read(&straight, from, to, dest.platforms, true)
	r.wg.Wait()
	if r.err == nil {
		r.err = ctx.Err()
	}
	return mergeRailLooks(straight.looks, false, railBufsOf(ctx)), r.err
}

// railQuickEnough is whether the first, short look already holds the answer:
// every journey arriving by until was seen, so a full list of them is the list
// the whole window would give. Only the last place is kept for a later journey
// without changes, when none of them is (direct).
func railQuickEnough(itins []railItin, until int64, preference string) (enough, direct bool) {
	if preference == "least_walking" || len(itins) < railPlanMaxResults {
		return false, false
	}
	for _, it := range itins {
		if it.Arrive > until {
			return false, false
		}
		direct = direct || len(it.Legs) == 1
	}
	return true, direct
}

// addLaterDirect gives the last place of a full list to the first later journey
// without changes, as pickRailItins would with all the rides at hand.
func (k *Worker) addLaterDirect(ctx context.Context, itins []railItin, orig, dest *railSide, origins, dests map[string]railEnd, depart, now int64, speed, maxWalk float64) ([]railItin, error) {
	var legs []railLeg
	var err error
	read := func() {
		legs, err = k.laterDirects(ctx, orig, dest, depart+railPlanQuickWindow+1, depart+railPlanLeaveWindow)
	}
	if k.w != nil {
		k.w.await(read)
	} else {
		read()
	}
	if err != nil || len(legs) == 0 {
		return itins, err
	}
	legs = sureRailLegs(settleTwins(applyLiveRailDelays(legs, now), dests))
	sure := sureRailItins(itins)
	for _, d := range combineRailLegs(legs, nil, origins, dests, depart, speed, maxWalk, "fastest") {
		if !slices.ContainsFunc(sure, func(s railItin) bool {
			return s.Leave >= d.Leave && s.Arrive <= d.Arrive && s.WalkM <= d.WalkM
		}) {
			aside := slices.DeleteFunc(itins, func(it railItin) bool { return !asideRailItin(it) })
			return addAside(append(sure[:len(sure)-1], d), aside, "fastest"), nil
		}
	}
	return itins, nil
}
