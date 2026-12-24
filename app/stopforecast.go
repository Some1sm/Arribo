package main

import (
	"context"
	"math"
	"sort"
	"time"
)

// A forecast belongs to a timetable departure at most this early or late.
const (
	forecastMaxEarlySec = 5 * 60
	forecastMaxLateSec  = 25 * 60
)

// matchForecasts pairs the predicted arrivals of a stop with its timetable. The
// operator does not say which trip each one is, so each takes the nearest
// departure. Two buses are never the same trip: the closer one keeps it and the
// other has no known delay. The result holds an index into deps, or -1; a zero
// time (nothing predicted) matches nothing.
func matchForecasts(expected []time.Time, deps []railDeparture) []int {
	type pair struct {
		forecast, dep int
		off           int64
	}
	matched := make([]int, len(expected))
	var pairs []pair
	for f, exp := range expected {
		matched[f] = -1
		if exp.IsZero() {
			continue
		}
		nearest := int64(forecastMaxLateSec)
		from := len(pairs)
		for i, d := range deps {
			late := exp.Unix() - d.DepartUnix
			if late < -forecastMaxEarlySec || late > forecastMaxLateSec {
				continue
			}
			off := max(late, -late)
			if off < nearest {
				nearest = off
				pairs = pairs[:from]
			}
			if off == nearest && off < forecastMaxLateSec {
				pairs = append(pairs, pair{f, i, off})
			}
		}
	}
	sort.SliceStable(pairs, func(a, b int) bool { return pairs[a].off < pairs[b].off })
	taken := map[int]bool{}
	for _, p := range pairs {
		if matched[p.forecast] < 0 && !taken[p.dep] {
			matched[p.forecast] = p.dep
			taken[p.dep] = true
		}
	}
	return matched
}

// predictedDeparture is one row of the board of a stop whose operator predicts
// its buses; a zero expected time is a trip of
// the timetable nothing is predicted for.
func predictedDeparture(source string, expected time.Time, trip *railDeparture, dest, direction string, bus any, now time.Time) *Obj {
	live := !expected.IsZero()
	aimed := expected
	var tripID, delay any
	status, badge := "live", "Previsió"
	if trip != nil {
		aimed, tripID, source = time.Unix(trip.DepartUnix, 0), strOrNil(trip.TripID), "timetable"
		if live {
			mins := math.Round(expected.Sub(aimed).Minutes())
			delay = mins
			status, badge = busDelayLabel(mins)
		} else {
			expected, status, badge = aimed, "unknown", "Horari teòric"
		}
	}
	return O(
		"tripId", tripID,
		"vehicleId", bus,
		"destination", strOrNil(dest),
		"direction", strOrNil(direction),
		"departureTime", expected.In(madrid).Format("15:04"),
		"scheduledTime", aimed.In(madrid).Format("15:04"),
		"aimedIso", isoString(aimed.UnixMilli()),
		"expectedIso", isoString(expected.UnixMilli()),
		"minutesAway", math.Floor(math.Max(0, expected.Sub(now).Seconds())/60),
		"delayMins", delay,
		"delayMinutes", delay,
		"delayStatus", status,
		"delayBadgeText", badge,
		"delaySource", source,
		"delayDiscarded", false,
		"isRealTime", live,
		"isEstimated", false,
		"isTheoretical", !live,
		"isCancelled", false,
		"unofficial", live,
		"platform", nil,
		"platformSource", nil,
		"platformChanged", false,
		"scheduledPlatform", nil,
	)
}

// boardTimetable is what a stop's timetable says for a board of predictions:
// nothing when it has none for today.
func boardTimetable(ctx context.Context, agencyID, code, stopID, direction string, now time.Time) []railDeparture {
	tt, err := sharedRailTT.get(agencyID)
	if err != nil || tt == nil {
		return nil
	}
	dir := -1
	if direction == "0" || direction == "1" {
		dir = int(direction[0] - '0')
	}
	list, expired, err := tt.departuresWithStatus(ctx, code, stopID, dir, now)
	if err != nil || expired {
		return nil
	}
	return list
}

// forecastBoard is a stop's board made of when buses are expected (in order), each
// with the trip of the timetable it runs, and the timetable after them. nil when
// none is expected, which leaves the caller with the timetable alone.
func forecastBoard(ctx context.Context, agencyID, code, direction string, stop rtLineStop, expected []time.Time, source, attribution string, now time.Time) *Obj {
	if len(expected) == 0 {
		return nil
	}
	timetable := boardTimetable(ctx, agencyID, code, stop.ID, direction, now)
	known := timetable
	if lineHoliday(ctx, agencyID, code, serviceNoon(now)) != "" {
		known = nil
	}
	trips := matchForecasts(expected, known)
	deps := make([]any, 0, railDepShown)
	last := expected[len(expected)-1].Unix()
	for i, at := range expected {
		var trip *railDeparture
		dest := ""
		if trips[i] >= 0 {
			trip = &timetable[trips[i]]
			dest = trip.Headsign
			last = max(last, trip.DepartUnix)
		}
		deps = append(deps, predictedDeparture(source, at, trip, dest, direction, nil, now))
	}
	for i := range timetable {
		if d := &timetable[i]; d.DepartUnix > last+120 && len(deps) < railDepShown {
			deps = append(deps, predictedDeparture(source, time.Time{}, d, d.Headsign, direction, nil, now))
		}
	}
	return O(
		"stop", O("id", stop.ID, "name", stop.Name, "lat", stop.Lat, "lon", stop.Lon, "agencyId", agencyID),
		"departures", deps,
		"windowMinutes", float64(railDepWindowSec/60),
		"source", source,
		"unofficial", true,
		"attribution", attribution,
	)
}
