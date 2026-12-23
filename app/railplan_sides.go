package main

// Reading the rides at both ends of a journey. Around a big station they are
// tens of thousands, and nearly none of them meets a ride of the other end: the
// smaller end is read first, and then only the rides that can meet it.

import (
	"context"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
)

const (
	railPruneRatio = 2   // the larger end waits for the other when it is that much larger
	railPruneRows  = 500 // and has this many rides, when that is known
)

// railSide is one end of a journey: its stops and the rides read there.
type railSide struct {
	leaving   bool
	agencies  []string
	stops     map[string][]string
	groups    map[string]map[string][]string // operator -> stop -> platforms of its station
	platforms map[string][]string            // operator -> all of those
	looks     []*railLook                    // by operator, as in agencies
	pruned    bool                           // the looks hold only rides that meet the other end
	settled   bool                           // a look has answered, but not for sure
	expanded  map[string]railEnd             // the ends by platform, of so many operators
	operators int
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

// expand gives the ends by every platform known. A pruned look skips operators,
// and a later one finds their platforms.
func (s *railSide) expand(ends map[string]railEnd) map[string]railEnd {
	if s.expanded == nil || s.operators != len(s.groups) {
		s.expanded, s.operators = buildExpandedRailEnds(ends, s.groups), len(s.groups)
	}
	return s.expanded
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
	label  string // of a panic in the log
	ctx    context.Context
	cancel context.CancelFunc
	sem    chan struct{}
	wg     sync.WaitGroup
	mu     sync.Mutex
	err    error
}

func (k *Worker) newRailReader(ctx context.Context, label string) *railReader {
	r := &railReader{k: k, label: label, sem: make(chan struct{}, railPlanMaxConcurrency)}
	r.ctx, r.cancel = context.WithCancel(ctx)
	return r
}

// done waits for what was started.
func (r *railReader) done(ctx context.Context) error {
	r.wg.Wait()
	if r.err == nil {
		r.err = ctx.Err()
	}
	return r.err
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
		if recoverRun(r.label, fn) {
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
		if s.settled && prev.standsIn() {
			s.looks[i] = prev // the wider look is for sure rides: it has none
			continue
		}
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
	r := k.newRailReader(ctx, "RailPlan:query")
	defer r.cancel()
	small, smallTo, big, bigTo := orig, leaveTo, dest, arriveTo
	smallRows, smallStops := small.size()
	bigRows, bigStops := big.size()
	if bigRows < smallRows || (bigRows == smallRows && bigStops < smallStops) {
		small, smallTo, big, bigTo = big, bigTo, small, smallTo
		smallRows, smallStops, bigRows, bigStops = bigRows, bigStops, smallRows, smallStops
	}
	if smallRows+bigRows == 0 {
		smallRows, bigRows = smallStops, bigStops
	} else if bigRows < railPruneRows {
		prune = false
	}
	if !prune || directOnly || bigRows < railPruneRatio*smallRows {
		r.read(orig, from, leaveTo, nil, true)
		r.read(dest, from, arriveTo, nil, !directOnly)
		return r.done(ctx)
	}
	r.read(small, from, smallTo, nil, true)
	if err := r.done(ctx); err != nil {
		return err
	}
	only, err := r.stopsMeeting(mergeRailLooks(small.looks, true, railBufsOf(ctx)), small.leaving, small.platforms, big.agencies)
	if err != nil {
		return err
	}
	r.read(big, from, bigTo, only, true)
	return r.done(ctx)
}

// middleRides are the rides of [from, to] that reach a stop of bridges from
// where one of the first rides ends.
func (k *Worker) middleRides(ctx context.Context, first []railLeg, bridges map[string][]string, from, to int64) ([]railLeg, error) {
	mid := &railSide{stops: bridges, agencies: slices.Sorted(maps.Keys(bridges)), groups: map[string]map[string][]string{}, platforms: map[string][]string{}}
	mid.looks = make([]*railLook, len(mid.agencies))
	r := k.newRailReader(ctx, "RailPlan:midQuery")
	defer r.cancel()
	only, err := r.stopsMeeting(first, true, nil, mid.agencies)
	if err != nil {
		return nil, err
	}
	r.read(mid, from, to, only, true)
	err = r.done(ctx)
	return mergeRailLooks(mid.looks, false, railBufsOf(ctx)), err
}

// stopsMeeting are the stops of each operator where a ride can meet one of
// legs, at the end those reach (leaving) or start from: the stops a change can
// reach, and platforms, for a ride without changes.
func (r *railReader) stopsMeeting(legs []railLeg, leaving bool, platforms map[string][]string, agencies []string) (map[string][]string, error) {
	type place struct{ lat, lon float64 }
	cell := func(lat, lon float64) [2]int { return [2]int{int(math.Floor(lat * 200)), int(math.Floor(lon * 150))} }
	places := map[[2]int][]place{} // by the cells around each
	type stopOf struct{ agency, id string }
	stations, seen := map[string]bool{}, map[stopOf]bool{}
	for i := range legs {
		l := &legs[i]
		id, station, at := l.BoardStop, l.BoardKey, place{l.BoardLat, l.BoardLon}
		if leaving {
			id, station, at = l.AlightStop, l.AlightKey, place{l.AlightLat, l.AlightLon}
		}
		if key := (stopOf{l.Agency, id}); !seen[key] {
			seen[key], stations[station] = true, true
			c := cell(at.lat, at.lon)
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					near := [2]int{c[0] + dy, c[1] + dx}
					places[near] = append(places[near], at)
				}
			}
		}
	}
	meets := func(s *railStop) bool {
		return slices.ContainsFunc(places[cell(s.lat, s.lon)], func(p place) bool {
			return distM(p.lat, p.lon, s.lat, s.lon) <= railChangeWalkMaxM
		})
	}
	out := make(map[string][]string, len(agencies))
	for _, ag := range agencies {
		var err error
		if recoverRun(r.label, func() {
			t, missing := r.k.railTT.get(ag)
			if missing != nil {
				return
			}
			var stops *railStops
			if stops, err = railStopsOf(r.ctx, ag, t); err != nil {
				return
			}
			own := map[string]bool{} // this operator's stations, as its stops name them
			for station := range stations {
				if key, ok := strings.CutPrefix(station, ag+":"); ok {
					own[key] = true
				}
			}
			ids := slices.Clone(platforms[ag])
			for i := range stops.all {
				if s := &stops.all[i]; own[s.key] || meets(s) {
					ids = append(ids, s.id)
				}
			}
			out[ag] = ids
		}) {
			err = errRecoveredPanic
		}
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// laterDirects are the rides of [from, to] from one end to the other without
// changes.
func (k *Worker) laterDirects(ctx context.Context, orig, dest *railSide, from, to int64) ([]railLeg, error) {
	r := k.newRailReader(ctx, "RailPlan:query")
	defer r.cancel()
	straight := *orig
	straight.looks = make([]*railLook, len(orig.agencies))
	r.read(&straight, from, to, dest.platforms, true)
	err := r.done(ctx)
	return mergeRailLooks(straight.looks, false, railBufsOf(ctx)), err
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
