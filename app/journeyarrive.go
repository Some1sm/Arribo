package main

// To be somewhere by a time: the journeys that leave as late as they can and still
// arrive. The search itself goes forward (journeysearch.go), so the last moment to
// leave is looked for. That is quick: what arrives too late is left out at once, and
// close to the hour asked little is left to look at.

import (
	"context"
	"math"
	"slices"
)

const (
	arriveTries  = 8         // searches to find when the last one leaves
	arriveExact  = 60        // seconds: near enough
	arriveStep   = 10 * 60   // the first guess, before the last moment there can be
	arriveBackIn = 20 * 3600 // how long before the hour asked one may have to leave
)

// lastBy finds the journeys that leave last of those that arrive by a time, from so few
// rides to so many, and none that leaves before from. Those with few rides say from
// when on more are of any use. It returns when the last one leaves and when that one
// arrives; false when there is none.
func (p *journeyPool) lastBy(ctx context.Context, from, by int32, few, rides int) (leave, arrive int32, ok bool) {
	s := p.s
	s.rivals = s.rivals[:0]
	// try looks for one that leaves from a moment on.
	try := func(later int32) bool {
		p.take(s.run(later, by))
		hit := false
		for i := range p.last {
			if o := &p.last[i]; !hit || o.leave > leave || o.leave == leave && o.arrive < arrive {
				leave, arrive, hit = o.leave, o.arrive, true
			}
		}
		return hit
	}
	for n := few; n <= rides && ctx.Err() == nil; n++ {
		if ok && n > few+1 && n < rides {
			continue // not worth a step
		}
		s.ask.rides = n
		longest := p.longest()
		if ok {
			longest = min(longest, by-leave) // only those that leave later are of use
		}
		late := int32(0) // who leaves later than this never gets there
		if ok {
			late = s.lastLeave(leave+1, by, n)
		} else {
			late = s.lastLeave(from, by, n)
		}
		if late < from || ok && late <= leave {
			continue
		}
		s.bound(n-1, longest)
		had, then := leave, arrive
		if ok {
			if !try(late) {
				if leave = had + 1; leave == late || !try(leave) {
					leave, arrive = had, then
					continue
				}
			}
		} else {
			at := late
			for step := int32(arriveStep); !try(at) && at > from && ctx.Err() == nil; step *= 2 {
				late, at = at, max(from, at-step)
			}
			if len(p.last) == 0 {
				continue
			}
			ok = true
		}
		for i := 0; i < arriveTries && late-leave > arriveExact && ctx.Err() == nil; i++ {
			next := leave + 1
			if i > 0 {
				next = (leave + late) / 2
			}
			had, then = leave, arrive
			if !try(next) {
				late, leave, arrive = next, had, then
			}
		}
	}
	return leave, arrive, ok
}

// arriving fills the pool with the journeys that arrive by a time, the last ones to
// leave first.
func (p *journeyPool) arriving(ctx context.Context, from, by int32, rides int) {
	leave, arrive, ok := p.lastBy(ctx, from, by, 1, rides)
	if ok && ctx.Err() == nil {
		// And who leaves somewhat earlier to walk or to change less.
		s, later := p.s, max(from, leave-journeySlackSec)
		few := journeyMaxRides
		for i := range p.list {
			if o := &p.list[i]; !o.check && o.leave >= later {
				few = min(few, len(o.rides))
			}
		}
		if few = min(rides, fairRides(few)); s.ask.leastWalking {
			few = rides
		}
		s.rivals, s.ask.rides, s.later = s.rivals[:0], few, later
		s.lateness(by, few-1)
		s.bound(few-1, by-later)
		p.take(s.run(later, by))
	}
	for n := 1; ok && n < railPlanMaxResults && p.worth(true) < railPlanMaxResults && ctx.Err() == nil; n++ {
		leave, arrive, ok = p.lastBy(ctx, max(from, leave-journeyWindow), arrive-arriveExact, p.fewest(), rides)
	}
	p.oneOfTwins()
}

// pickArriving is pick for them: the one that leaves last goes first.
func (p *journeyPool) pickArriving(preference string) []journeyOption {
	// Backwards in time leaving late is arriving soon.
	turn := func(list []journeyOption) {
		for i := range list {
			o := &list[i]
			o.leave, o.arrive = -o.arrive, -o.leave
		}
	}
	turn(p.list)
	defer turn(p.list)
	out := p.pick(preference)
	turn(out)
	return out
}

// arriveWindow is the first and the last moment of a search for a time to arrive by,
// both in Unix seconds. Nobody can leave before now, unless the hour asked is past.
func arriveWindow(by, now int64) int64 {
	from := by - arriveBackIn
	if by > now {
		from = max(from, now)
	}
	return from
}

// byClock puts the itineraries of a trip to arrive by a time in order: the last to
// leave first.
func byClock(list []any) {
	slices.SortStableFunc(list, func(a, b any) int {
		at := func(x any) int64 {
			o, _ := x.(*Obj)
			if o == nil {
				return math.MinInt64
			}
			ms, _ := itinLeaveMs(o)
			return ms
		}
		x, y := at(a), at(b)
		switch {
		case x > y:
			return -1
		case x < y:
			return 1
		}
		return 0
	})
}
