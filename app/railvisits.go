package main

// Station visits for trains, from GTFS-RT trip updates (phase 2, slice 3c of
// docs/catalonia-review/REPORT.md). A bus visit is detected from GPS near a
// stop; a train at 100 km/h polled every 30 s can skip a 30 m radius, so a
// rail visit comes from the operator's own per-stop predictions instead:
// while a stop is listed in its trip's update, its latest predicted and
// scheduled times are kept; when the stop leaves the list (the train has
// passed it) or its predicted time is well past, it closes as one visit
// with its last delay. Pure logic: the caller decides where visits go.

import (
	"context"
	"time"
)

// railVisit is one closed station visit.
type railVisit struct {
	AgencyID, Mode string
	TripID, StopID string
	LineCode       string // route short name from the timetable (R2S, S1, ...)
	StopName       string // station name from the timetable
	ScheduledUnix  int64  // scheduled arrival (else departure)
	ActualUnix     int64  // last predicted time before the train passed
	DelaySec       int32
}

type openRailVisit struct {
	railVisit
	seen time.Time // last poll that listed this stop for this trip
}

// Plausibility bounds: outside them a delay is dropped (and counted), not
// recorded. Renfe's feed has been seen reporting -3240 s.
const (
	railMinDelaySec = -10 * 60
	railMaxDelaySec = 180 * 60 // Rodalies disruptions of an hour or more are real
	// A stop still listed but predicted this long ago is taken as passed.
	railPastGrace = 2 * time.Minute
	// A trip missing from the feed this long is forgotten; its stops close
	// only if their predicted time had already passed.
	railTripGone = 10 * time.Minute
	// Closed trip+stop keys are remembered this long so past stops that stay
	// in successive feeds do not re-open, while expired entries release memory.
	railClosedRetention = 24 * time.Hour
	// A closed trip+stop key suppresses re-opening only when the incoming
	// stop's scheduled time is within this tolerance (seconds) of the closed
	// visit's scheduled time. Absorbs feed rounding when falling back to
	// ev.Time - ev.Delay while staying far below a 23-hour DST day.
	railClosedSchedTolerance = 60 * 60
)

type closedRailVisit struct {
	closedAt time.Time
	sched    int64
}

// railVisitTracker turns successive trip-update feeds into closed visits.
// Not safe for concurrent use; each poller owns one.
type railVisitTracker struct {
	agencyID, mode string
	open           map[string]*openRailVisit  // trip_id + "\x00" + stop_id
	closed         map[string]closedRailVisit // trip_id + "\x00" + stop_id -> close time & scheduled time
	Implausible    int                        // delays dropped by the bounds, since start
	started        bool                       // a feed was seen since the start
	frozenAt       int64                      // the feed's own time while it stands still, else 0
}

// feedFrozen notes that the operator keeps answering with an old file.
func (t *railVisitTracker) feedFrozen(feedTS int64) {
	if t != nil && t.frozenAt == 0 {
		t.frozenAt = feedTS
	}
}

func newRailVisitTracker(agencyID, mode string) *railVisitTracker {
	return &railVisitTracker{
		agencyID: agencyID,
		mode:     mode,
		open:     map[string]*openRailVisit{},
		closed:   map[string]closedRailVisit{},
	}
}

// railOriginSlack: how much earlier than the trip's scheduled departure from
// its origin a prediction for a later stop may be before it is rejected.
// railFeedDisagree: how far a feed's own delay may differ from its predicted
// time against the timetable before the update is dropped as contradictory.
const (
	railOriginSlack  = 60     // seconds
	railFeedDisagree = 5 * 60 // seconds
)

// stuTimes is the scheduled and predicted unix time of one stop update.
//
// With the stop in the imported timetable, the scheduled time is the
// timetable's and the delay is predicted minus scheduled. Renfe sends both a
// time and a delay, but its delay has been seen disagreeing with its own
// time against the timetable. Small differences are its rounding (it sends
// whole minutes), so the timetable's second-precise delay is kept; beyond
// railFeedDisagree the two contradict each other (seen: "6 min early" by its
// delay, 14 min late by its time) and the update is dropped, since nothing
// says which one is right. Without a start_date (Renfe sends none) the
// service day is the one the feed's own scheduled time (time minus delay)
// falls in, or, for a time alone, the nearest one (tripServiceDayRef): since
// December 2026 Renfe's commuter feed sends no delays either. FGC sends times
// only and a start_date. Without the stop in the
// timetable, a feed that sends time and delay is taken as it is.
//
// A prediction for a later stop that is earlier than the trip's scheduled
// departure from its first stop is rejected: the train cannot get there
// before it leaves, and trains do not leave their origin early. Renfe sends
// such predictions while a train waits at its origin (seen 2026-11-21: 10
// of the 13 trains waiting at their origin were predicted 9 to 73 minutes
// "early" at the next stop), and the small ones used to pass the −10 min
// bound and be recorded as early arrivals.
func stuTimes(ctx context.Context, tt *rtTimetable, tu *TripUpdate, s StopTimeUpdate) (sched, pred int64, ok bool) {
	ev := s.Arrival
	if ev == nil || (!ev.hasTime && !ev.hasDelay) {
		ev = s.Departure
	}
	if d := s.Departure; d != nil && (d.hasTime || d.hasDelay) && tt != nil && tt.originStop(ctx, tu.Trip.TripID) == s.StopID {
		ev = d // at the trip's first stop: its departure (see originStop)
	}
	if ev == nil || (!ev.hasTime && !ev.hasDelay) || s.StopID == "" {
		return 0, 0, false
	}
	feedTimes := ev.hasTime && ev.hasDelay
	var sec int64
	found := false
	if tt != nil {
		sec, found = tt.scheduledSec(ctx, tu.Trip.TripID, s.StopID)
	}
	if !found {
		if feedTimes {
			return ev.Time - int64(ev.Delay), ev.Time, true
		}
		return 0, 0, false
	}
	dayStart := ev.Time - sec
	switch {
	case feedTimes:
		dayStart -= int64(ev.Delay)
	case !ev.hasTime && tu.Trip.StartDate == "":
		return 0, 0, false // a delay alone does not say which day
	}
	ref, err := tripServiceDayRef(tu, dayStart)
	if err != nil {
		return 0, 0, false
	}
	sched = ref.Unix() + sec
	switch {
	case ev.hasTime:
		pred = ev.Time
	default:
		pred = sched + int64(ev.Delay)
	}
	if feedTimes {
		if diff := (pred - sched) - int64(ev.Delay); diff > railFeedDisagree || diff < -railFeedDisagree {
			return 0, 0, false
		}
	}
	if beforeOrigin(ctx, tt, tu.Trip.TripID, ref, sec, pred) {
		return 0, 0, false
	}
	return sched, pred, true
}

// observe folds one trip-update feed in and returns the visits that closed.
func (t *railVisitTracker) observe(ctx context.Context, now time.Time, tt *rtTimetable, fm *FeedMessage) []railVisit {
	if t.closed == nil {
		t.closed = map[string]closedRailVisit{}
	}
	cutoff := now.Add(-railClosedRetention)
	for key, c := range t.closed {
		if !c.closedAt.After(cutoff) {
			delete(t.closed, key)
		}
	}
	if t.frozenAt > 0 {
		// What was predicted for the time without news is not known to have
		// happened then.
		for key, v := range t.open {
			if v.ActualUnix >= t.frozenAt && v.ActualUnix <= now.Unix() {
				delete(t.open, key)
			}
		}
		t.frozenAt = 0
	}
	first := !t.started
	t.started = true
	canceled := map[string]bool{}
	listed := map[string]bool{}    // keys listed in this feed
	tripsSeen := map[string]bool{} // trips present in this feed
	for _, e := range fm.Entities {
		tu := e.TripUpdate
		if e.IsDeleted || tu == nil || tu.Trip.TripID == "" {
			continue
		}
		// A cancelled trip makes no station visits.
		if tu.Trip.ScheduleRelationship == gtfsTripCanceled {
			canceled[tu.Trip.TripID] = true
			continue
		}
		tripsSeen[tu.Trip.TripID] = true
		for _, s := range tu.StopTimeUpdates {
			if s.StopID == "" {
				continue
			}
			key := tu.Trip.TripID + "\x00" + s.StopID
			listed[key] = true
			sched, pred, ok := stuTimes(ctx, tt, tu, s)
			if !ok {
				continue
			}
			if c, ok := t.closed[key]; ok {
				if diff := sched - c.sched; diff >= -railClosedSchedTolerance && diff <= railClosedSchedTolerance {
					continue
				}
			}
			if first && time.Unix(pred, 0).Before(now.Add(-railPastGrace)) {
				// Passed before this process started: the one before it, if any,
				// has recorded it.
				t.closed[key] = closedRailVisit{closedAt: now, sched: sched}
				continue
			}
			v := t.open[key]
			if v == nil {
				v = &openRailVisit{railVisit: railVisit{AgencyID: t.agencyID, Mode: t.mode, TripID: tu.Trip.TripID, StopID: s.StopID}}
				t.open[key] = v
			}
			v.ScheduledUnix, v.ActualUnix, v.DelaySec, v.seen = sched, pred, int32(pred-sched), now
		}
	}
	var closed []railVisit
	for key, v := range t.open {
		if canceled[v.TripID] {
			delete(t.open, key) // it never got there
			continue
		}
		passedByList := !listed[key] && tripsSeen[v.TripID]
		passedByTime := time.Unix(v.ActualUnix, 0).Before(now.Add(-railPastGrace))
		tripGone := !tripsSeen[v.TripID] && now.Sub(v.seen) > railTripGone
		switch {
		case passedByList || passedByTime || (tripGone && time.Unix(v.ActualUnix, 0).Before(now)):
			delete(t.open, key)
			t.closed[key] = closedRailVisit{closedAt: now, sched: v.ScheduledUnix}
			if v.DelaySec < railMinDelaySec || v.DelaySec > railMaxDelaySec {
				t.Implausible++
				continue
			}
			closed = append(closed, v.railVisit)
		case tripGone:
			delete(t.open, key) // never reached as far as we know: no visit
		}
	}
	return closed
}

// trackVisits folds a trip-update feed into the station-visit tracker and
// queues the visits that closed. With bounds set (Renfe's feed covers all
// of Spain) only trips in the area count: trips in the imported timetable,
// else trips of vehicles last seen inside the bounds.
func (p *rtPoller) trackVisits(ctx context.Context, fm *FeedMessage) {
	if p.visits == nil {
		p.visits = newRailVisitTracker(p.src.AgencyID, p.src.Mode)
	}
	if p.src.bounds != nil {
		var inArea map[string]bool
		if p.tt == nil {
			inArea = map[string]bool{}
			if s := p.snap.Load(); s != nil {
				for _, v := range s.Vehicles {
					inArea[v.TripID] = true
				}
			}
		}
		kept := make([]Entity, 0, len(fm.Entities))
		for _, e := range fm.Entities {
			if e.TripUpdate == nil {
				continue
			}
			id := e.TripUpdate.Trip.TripID
			if (p.tt != nil && p.tt.hasTrip(ctx, id)) || (p.tt == nil && inArea[id]) {
				kept = append(kept, e)
			}
		}
		fm = &FeedMessage{Header: fm.Header, Entities: kept}
	}
	closed := p.visits.observe(ctx, time.Now(), p.tt, fm)
	if p.tt != nil {
		for i := range closed {
			closed[i].LineCode = p.tt.tripLine(ctx, closed[i].TripID)
			closed[i].StopName = p.tt.stopName(ctx, closed[i].StopID)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pending = append(p.pending, closed...)
	if over := len(p.pending) - rtMaxPending; over > 0 {
		p.pending = append([]railVisit(nil), p.pending[over:]...)
		p.droppedVisits += over
	}
	p.closedVisits += len(closed)
	p.implausible = p.visits.Implausible
}
