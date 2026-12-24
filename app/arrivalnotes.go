package main

// What each operator's feed says of the arrivals ahead, for arrivalcheck.go.
// Everything here is read off answers that were being polled anyway.
//
// Lleida, Girona and Reus are not compared: their buses have no position, and
// each stop is asked about too seldom for its last prediction to stand for the
// moment the bus passed.

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// arrivalLongest is how far ahead a time is worth handing over.
const arrivalLongest = 35 * 60

// noteFeedArrivals takes in the predictions of a GTFS-RT trip feed: AMB's by the
// bus, whose GPS tells when it passed; the trains' and trams' by the trip.
func (p *rtPoller) noteFeedArrivals(ctx context.Context, fm *FeedMessage, delays map[string]int32, vehicles map[string]string, running map[string]bool, now time.Time) {
	c := arrivalsLive.Load()
	if c == nil {
		return
	}
	id := p.src.AgencyID
	for _, e := range fm.Entities {
		tu := e.TripUpdate
		if e.IsDeleted || tu == nil || tu.Trip.ScheduleRelationship == gtfsTripCanceled || p.tt == nil || !p.tt.hasTrip(ctx, tu.Trip.TripID) {
			continue // Renfe's feed covers all of Spain
		}
		trip, run := tu.Trip.TripID, tu.Trip.TripID
		if id == ambAgencyID {
			if run = vehicles[trip]; run == "" || !running[trip] {
				continue
			}
		}
		delay, known := delays[trip]
		bus := gpsTripsLive.Load().onTrip(id, trip, now)
		for _, s := range tu.StopTimeUpdates {
			if at := s.time(); at != 0 && (at < now.Unix()-arrivalGone || at > now.Unix()+arrivalLongest) || !c.wants(id, run, s.StopID) {
				continue
			}
			sched, pred, ok := stuTimes(ctx, p.tt, tu, s)
			if !ok || pred > now.Unix()+arrivalLongest {
				continue
			}
			t := arrivalTimes{operator: pred, timetable: sched}
			if known {
				t.shown = sched + int64(delay) // as the board does
			}
			if bus != nil {
				if at, ahead := bus.arrivalAimed(s.StopID, sched); ahead {
					t.shown, t.ours = at, at
				}
			}
			c.note(id, run, s.StopID, t, now)
		}
	}
}

// time is the moment an update gives for a stop, 0 when it only gives a delay.
func (s *StopTimeUpdate) time() int64 {
	switch {
	case s.Arrival != nil && s.Arrival.hasTime:
		return s.Arrival.Time
	case s.Departure != nil && s.Departure.hasTime:
		return s.Departure.Time
	}
	return 0
}

// notePassedStops tells when a train's position passes the stops of its trip.
func (k *speedTracker) notePassedStops() {
	k.passed = func(tr *speedTrip, stop int, at float64) {
		arrivalsLive.Load().passed(k.agencyID, tr.id, tr.stops[stop].id, at)
	}
}

// noteClocks takes in when the buses matched to a trip by GPS get to its stops.
// Where the operator says nothing itself, that is what the board shows.
// Moventis' and Sagalés' boards have their own stops and times (below).
func noteClocks(clocks []*gpsClock, now time.Time) {
	c := arrivalsLive.Load()
	if c == nil {
		return
	}
	var noted []string
	for _, g := range clocks {
		if g.agencyID == movAgencyID || g.agencyID == sagalesAgencyID {
			continue
		}
		p := g.trip.pat
		noted = noted[:0]
		for i, s := range p.stops {
			if p.alongM[i] < g.along || !c.wants(g.agencyID, g.vehicle, s.ID) || slices.Contains(noted, s.ID) {
				continue // or a stop it passes twice
			}
			noted = append(noted, s.ID)
			at, ok := g.arrival(i)
			if !ok || at > now.Unix()+arrivalLongest {
				continue
			}
			t := arrivalTimes{ours: at, timetable: g.trip.ref + int64(g.trip.secs[i])}
			if g.agencyID != rubibusAgencyID { // its boards show the operator's own times
				t.shown = at
			}
			c.note(g.agencyID, g.vehicle, s.ID, t, now)
		}
	}
}

// noteSagalesArrivals takes in the predictions of a line's answer.
func noteSagalesArrivals(preds []sagalesStopPred, now time.Time) {
	c, speeds := arrivalsLive.Load(), busSpeedsLive.Load()
	if c == nil {
		return
	}
	for _, p := range preds {
		at := p.ArriveMs / 1000
		if !p.RealTime || p.VehicleID == "" || at > now.Unix()+arrivalLongest || !c.wants(sagalesAgencyID, p.VehicleID, p.StopID) {
			continue
		}
		t := arrivalTimes{shown: at, operator: at}
		if p.DelaySec != nil {
			t.timetable = at - int64(*p.DelaySec)
		}
		if sec, from, ok := speeds.secsTo(sagalesAgencyID, p.LineCode, p.VehicleID, p.DirID, p.StopID, now); ok {
			t.ours = from + int64(sec)
		}
		c.note(sagalesAgencyID, p.VehicleID, p.StopID, t, now)
	}
}

// noteMovArrivals takes in Moventis' answer for a stop. It does not say which bus
// it means: the one that AMB's app has nearest before the stop.
func noteMovArrivals(s *movStatic, stopID int, etas []movStopETA, now time.Time) {
	c, ap := arrivalsLive.Load(), ambVehLive.Load()
	if c == nil || ap == nil || s == nil {
		return
	}
	snap := ap.snap.Load()
	if snap == nil || now.Sub(snap.At) > ambVehMaxAge {
		return
	}
	for _, e := range etas {
		rt, ok := s.routeFor(e.LineID, stopID, e.Dest)
		if !ok || len(e.EtaSec) == 0 {
			continue
		}
		code := s.Lines[e.LineID].Code
		run, nearest := "", 0.0
		for _, v := range ambByLineLookup(snap.ByLine, code) {
			if sec, ok := movGpsEta(code, v, rt.Trayecto, stopID, now); ok && (run == "" || sec < nearest) {
				run, nearest = v.VehID, sec
			}
		}
		at := now.Unix() + int64(e.EtaSec[0])
		if run != "" {
			c.note(movAgencyID, run, strconv.Itoa(stopID), arrivalTimes{shown: at, operator: at, ours: now.Unix() + int64(nearest)}, now)
		}
	}
}

// noteRunArrivals takes in the trips a feed without positions predicts.
func noteRunArrivals(agencyID string, runs []tripRun, now time.Time) {
	c := arrivalsLive.Load()
	if c == nil {
		return
	}
	for i := range runs {
		r := &runs[i]
		if r.doubtful {
			continue
		}
		for _, call := range r.calls {
			stop := r.trip.pat.stops[call.stop].ID
			if call.at < now.Unix()-arrivalGone || call.at > now.Unix()+arrivalLongest || !c.wants(agencyID, r.trip.id, stop) {
				continue
			}
			c.noteHinted(agencyID, r.trip.id, stop, arrivalTimes{shown: call.at, operator: call.at, timetable: r.dayRef + int64(r.trip.secs[call.stop])}, now)
		}
	}
	c.closeHinted(agencyID, now)
}

// A bus with a number, not one made up from the timetable.
var mataroVehicleRe = regexp.MustCompile(`^[0-9]+$`)

// noteMataroBoard takes in the board of a stop somebody opened: Avanza is asked
// stop by stop, so only those stops are compared.
func noteMataroBoard(stopName any, deps []any, nowMs int64) {
	c := arrivalsLive.Load()
	if c == nil {
		return
	}
	for _, v := range deps {
		d := asObj(v)
		if d == nil || d.Get("isRealTime") != true || truthy(d.Get("isRegulating")) {
			continue
		}
		run := jsTrim(jsString(d.Get("vehicleId")))
		at, err := time.Parse(time.RFC3339, jsString(d.Get("expectedIso")))
		if err != nil || !mataroVehicleRe.MatchString(run) {
			continue
		}
		t := arrivalTimes{shown: at.Unix(), operator: at.Unix()}
		if aimed, err := time.Parse(time.RFC3339, jsString(d.Get("aimedIso"))); err == nil {
			t.timetable = aimed.Unix()
		}
		c.note("mataro", run, normName(jsString(stopName)), t, time.UnixMilli(nowMs))
	}
}

// noteMataroPass is a bus of Mataró seen at a stop.
func noteMataroPass(v *openVisit) {
	if at, ok := v.passingAt.(float64); ok && at > 0 {
		arrivalsLive.Load().passed("mataro", jsTrim(jsString(v.vehicleID)), normName(jsString(v.stopName)), at/1000)
	}
}
