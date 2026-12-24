package main

import (
	"context"
	"math"
	"time"
)

// Whether a train's delay still holds, and whether the train has already left a
// station.

// delayFresh reports whether the delay kept on v is from now. It comes from
// another feed than the position, and that one can stand still for hours while
// the train goes on moving on the map.
func (s *rtSnapshot) delayFresh(agencyID string, v *rtVehicle, now time.Time) bool {
	fetched, feedTS := s.TripsFetchedAt, s.TripFeedTimestamp
	switch v.Feed {
	case feedLDVisor:
		return s.RenfeMap == nil || s.RenfeMap.ldFresh(now)
	case "ld":
		fetched, feedTS = s.LDTripsFetchedAt, s.LDTripFeedTimestamp
	}
	if fetched.IsZero() && feedTS == 0 {
		return true // the source does not say
	}
	return rtTripFeedFresh(agencyID, fetched, feedTS, now)
}

// trainDelay is a train's delay for a board.
type trainDelay struct {
	sec        int64
	source     string
	unofficial bool
	implausible,
	known bool
}

// boardTrains is what a station's board needs of the trains now running.
type boardTrains struct {
	info    operatorInfo
	snap    *rtSnapshot
	now     time.Time
	running map[string]bool       // trips with a train now, by the trip feed
	trains  map[string]*rtVehicle // the train of each trip
}

func newBoardTrains(info operatorInfo, snap *rtSnapshot, now time.Time) *boardTrains {
	b := &boardTrains{info: info, snap: snap, now: now, running: map[string]bool{}, trains: map[string]*rtVehicle{}}
	if snap == nil {
		return b
	}
	tripsFresh := rtTripsFresh(info.ID, snap, now)
	for i := range snap.Vehicles {
		v := &snap.Vehicles[i]
		if v.TripID == "" || !rtVehicleFresh(info.ID, snap, v, now) {
			continue
		}
		b.trains[v.TripID] = v
		if tripsFresh {
			b.running[v.TripID] = true
		}
	}
	if tripsFresh {
		// A source with no positions feed (AMB): trips whose update names a
		// bus are on the road.
		for id := range snap.TripVehicles {
			b.running[id] = true
		}
	}
	return b
}

// delay is how late a trip runs: by the trip feed, else by the feed its train
// was read from (Renfe's long-distance one), else by Renfe's web map.
func (b *boardTrains) delay(trip string) trainDelay {
	if b.snap == nil {
		return trainDelay{}
	}
	if b.running[trip] {
		if d, ok := b.snap.TripDelays[trip]; ok {
			if int(d) < railMinDelaySec || int(d) > railMaxDelaySec {
				return trainDelay{implausible: true}
			}
			source := "feed"
			if b.snap.ComputedTrips[trip] {
				source = "timetable"
			}
			return trainDelay{sec: int64(d), source: source, known: true}
		}
	}
	if v := b.trains[trip]; v != nil && v.Feed == "ld" && v.DelaySec != nil && b.snap.delayFresh(b.info.ID, v, b.now) {
		if d := int(*v.DelaySec); d >= railMinDelaySec && d <= railMaxDelaySec {
			return trainDelay{sec: int64(d), source: "feed", known: true}
		}
	}
	if dm, ok := renfeMapDelayFor(b.snap.RenfeMap, trip, "", b.now); ok {
		return trainDelay{sec: int64(math.Round(dm * 60)), source: renfeMapSourceTag, unofficial: true, known: true}
	}
	return trainDelay{}
}

// hasLeft reports whether a trip's train is already past a station it leaves
// afterStart seconds after its start: its next stop comes later. Its delay only
// grows while it is held further on, and brought it back to the board.
func (b *boardTrains) hasLeft(trip string, afterStart int64) bool {
	v := b.trains[trip]
	return v != nil && v.nextAfterStart > 0 && afterStart < v.nextAfterStart
}

// describeTrip adds what the timetable says of the vehicle's own trip: where it
// ends, which can be before the end of the line, and when it is due at the stop
// it is heading to.
func (v *rtVehicle) describeTrip(ctx context.Context, tt *rtTimetable) {
	if tt == nil || v.TripID == "" {
		return
	}
	v.headsign = tt.tripHeadsign(ctx, v.TripID)
	if v.StopID == "" {
		return
	}
	next, ok := tt.scheduledSec(ctx, v.TripID, v.StopID)
	if !ok {
		return
	}
	if start, ok := tt.originSec(ctx, v.TripID); ok {
		v.nextAfterStart = next - start
	}
}

// boardWindow cuts a day's departures to what a board can use. Those that have
// left are only there for the ones that run late, and do not take the place of
// the ones to come.
func boardWindow(deps []railDeparture, now time.Time) []railDeparture {
	const most = 150
	first := 0
	for first < len(deps) && deps[first].DepartUnix < now.Unix() {
		first++
	}
	return deps[max(0, first-most):min(len(deps), first+most)]
}
