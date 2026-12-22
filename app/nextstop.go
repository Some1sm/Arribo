package main

// The stop a bus comes to next, for the feeds that only say where it is (AMB's
// vehicles, Sagalés, the Generalitat's lines, HIFE). It is read off the line's
// path: the way the bus has been moving tells the direction, and the first
// stop beyond it is the next one. Where that leaves a doubt there is no answer.
//
// The direction AMB's vehicles carry is no help: on half the lines it is the
// other one (35 of 63 buses followed on 2026-12-22), and many have none.

import (
	"math"
	"time"
)

const (
	aheadOffM    = 60.0 // farther from the path the bus is not on it
	aheadMoveM   = 80.0 // a shorter way does not tell where it is heading
	aheadStepM   = 30.0 // between the positions remembered
	aheadSteps   = 6
	aheadForget  = 15 * 60 // s
	aheadPassedM = 25.0    // a stop is behind the bus from here on
	aheadDoubtM  = 15.0    // two readings this alike are both possible
	aheadThereM  = 60.0    // a bus standing this near its stop is at it
)

// busAhead is the way a bus drives and where it is among the stops of its line.
type busAhead struct {
	dir        int // -1: at a terminus, bound for nobody knows where
	headsign   string
	bearing    float64
	prev, next string  // names; prev is "" before the first stop, next when in doubt
	metres     float64 // along the path to the next stop
}

type busTrack struct {
	seen  []busFix // aheadStepM apart, the latest position last
	ahead *busAhead
	at    int64
}

// pathPass is a stretch of a path that runs by a point.
type pathPass struct{ along, off, bearing float64 }

func pathPasses(p LatLon, r *busSpeedRoute) []pathPass {
	var out []pathPass
	for i := 0; i < len(r.coords)-1; i++ {
		_, d, along := segmentProjection(p, r.coords, r.cum, i)
		if d > aheadOffM {
			continue
		}
		pass := pathPass{along, d, bearing(r.coords[i].Lat, r.coords[i].Lon, r.coords[i+1].Lat, r.coords[i+1].Lon)}
		if n := len(out) - 1; n >= 0 && along-out[n].along <= passSeparationM {
			if d < out[n].off {
				out[n] = pass
			}
			continue
		}
		out = append(out, pass)
	}
	return out
}

// aheadAt is the bus at a point of a route.
func (r *busSpeedRoute) aheadAt(at pathPass) *busAhead {
	for i, s := range r.stops {
		if s.along+aheadPassedM < at.along && i < len(r.stops)-1 {
			continue
		}
		if s.gap {
			break // a stop before this one could not be placed
		}
		a := &busAhead{dir: r.dir, headsign: r.headsign, bearing: at.bearing, next: s.name, metres: math.Max(0, s.along-at.along)}
		if i > 0 {
			a.prev = r.stops[i-1].name
		}
		return a
	}
	return nil
}

// standing is a bus that has not moved yet: known only when whichever way it
// goes it is at the same stop.
func standing(here LatLon, routes []*busSpeedRoute) *busAhead {
	var out *busAhead
	for _, r := range routes {
		if len(r.stops) < 2 {
			continue
		}
		for _, pass := range pathPasses(here, r) {
			a := r.aheadAt(pass)
			if a == nil || a.metres > aheadThereM || (out != nil && out.next != a.next) {
				return nil
			}
			if out == nil {
				out = a
			} else if out.dir != a.dir {
				out.dir, out.headsign, out.prev = -1, "", ""
			}
		}
	}
	return out
}

// find places the bus on one of the routes. dir is the direction the feed
// gives, -1 without one: it settles what the movement leaves open.
func (t *busTrack) find(routes []*busSpeedRoute, dir int) *busAhead {
	now := t.seen[len(t.seen)-1]
	here := LatLon{now.lat, now.lon}
	var from *busFix
	moved := 0.0
	for i := len(t.seen) - 2; i >= 0 && from == nil; i-- {
		if moved = distLL(LatLon{t.seen[i].lat, t.seen[i].lon}, here); moved >= aheadMoveM {
			from = &t.seen[i]
		}
	}
	if from == nil {
		return standing(here, routes)
	}
	type reading struct {
		*busAhead
		cost float64
	}
	var all []reading
	best := math.Inf(1)
	for _, r := range routes {
		if len(r.stops) < 2 {
			continue
		}
		starts := pathPasses(LatLon{from.lat, from.lon}, r)
		for _, b := range pathPasses(here, r) {
			cost := math.Inf(1)
			for _, a := range starts {
				// As far along the path as it went, with room for its bends.
				if went := b.along - a.along; went >= 0.7*moved && went <= 3*moved+200 {
					cost = math.Min(cost, a.off+b.off+0.1*math.Abs(went-moved))
				}
			}
			if math.IsInf(cost, 1) {
				continue
			}
			all = append(all, reading{r.aheadAt(b), cost})
			best = math.Min(best, cost)
		}
	}
	var out *busAhead
	for pass := 0; pass < 2; pass++ { // first those the feed's direction agrees with
		for _, c := range all {
			if c.cost > best+aheadDoubtM || (pass == 0 && c.busAhead != nil && c.dir != dir) {
				continue
			}
			if c.busAhead == nil || (out != nil && out.next != c.next) {
				return nil
			}
			if out == nil || c.metres < out.metres {
				out = c.busAhead
			}
		}
		if out != nil {
			return out
		}
	}
	return nil
}

// note takes in a new position.
func (t *busTrack) note(f busFix, routes []*busSpeedRoute) {
	if n := len(t.seen); n > 0 {
		last := t.seen[n-1]
		switch {
		case f.at <= last.at && f.lat == last.lat && f.lon == last.lon:
			return
		case f.at-last.at > aheadForget:
			t.seen = nil
		case n > 1 && distLL(LatLon{t.seen[n-2].lat, t.seen[n-2].lon}, LatLon{last.lat, last.lon}) < aheadStepM:
			t.seen = t.seen[:n-1]
		}
	}
	if len(t.seen) >= aheadSteps {
		t.seen = append(t.seen[:0], t.seen[1:]...)
	}
	t.seen = append(t.seen, f)
	t.at = f.at
	was := t.ahead
	if t.ahead = t.find(routes, f.dir); t.ahead == nil && was != nil && was.dir >= 0 {
		t.ahead = &busAhead{dir: was.dir, headsign: was.headsign, bearing: was.bearing} // it still goes the same way
	}
}

// ---- the buses being followed ----

func (s *busSpeedStore) noteAheadLocked(f busFix) {
	l := s.lines[busSpeedLineKey{f.agencyID, f.line}]
	if l == nil {
		return
	}
	id := f.agencyID + "|" + f.line + "|" + f.vehicle
	t := s.tracks[id]
	if t == nil {
		if len(s.tracks) >= busSpeedMaxBuses {
			return
		}
		t = &busTrack{}
		s.tracks[id] = t
	}
	t.note(f, l.routes)
}

func (s *busSpeedStore) forgetTracksLocked(now int64) {
	for id, t := range s.tracks {
		if now-t.at > aheadForget {
			delete(s.tracks, id)
		}
	}
}

// aheadOf is nil for a bus nothing is known of yet.
func (s *busSpeedStore) aheadOf(agencyID, line, vehicle string, now time.Time) *busAhead {
	if s == nil || vehicle == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.tracks[agencyID+"|"+line+"|"+vehicle]; t != nil && now.Unix()-t.at <= aheadForget {
		return t.ahead
	}
	return nil
}

// tell adds the stops around the bus to its record.
func (a *busAhead) tell(o *Obj) {
	if a == nil || a.next == "" {
		return
	}
	if named := o.Get("stopName"); truthy(named) && named != any(a.next) {
		return // the operator says another
	}
	o.Set("stopName", a.next)
	o.Set("toStop", a.next)
	if a.prev != "" {
		o.Set("fromStop", a.prev)
	}
	o.Set("nextStopMeters", jsRound(a.metres))
}

// tellAhead is tell for Sagalés, whose feed knows the direction.
func (b *sagalesBus) tellAhead(o *Obj, now time.Time) *Obj {
	if a := busSpeedsLive.Load().aheadOf(sagalesAgencyID, b.LineCode, b.VehicleID, now); a != nil && a.dir == b.DirID {
		a.tell(o)
	}
	return o
}
