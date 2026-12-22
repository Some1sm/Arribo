package main

// Working out the delay of a trip update from its predicted times.

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// gtfsServiceDayRefDate is the reference instant of a GTFS service date in
// Europe/Madrid: "noon minus 12 hours", which is local midnight except on
// DST change days, where GTFS times count from it.
func gtfsServiceDayRefDate(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 12, 0, 0, 0, madrid).Add(-12 * time.Hour)
}

// gtfsServiceDayRef is the reference instant of a GTFS service date
// (YYYYMMDD) in Europe/Madrid: "noon minus 12 hours", which is local
// midnight except on DST change days, where GTFS times count from it.
func gtfsServiceDayRef(date string) (time.Time, error) {
	d, err := time.ParseInLocation("20060102", date, madrid)
	if err != nil {
		return time.Time{}, fmt.Errorf("bad service date %q", date)
	}
	return gtfsServiceDayRefDate(d.Year(), d.Month(), d.Day()), nil
}

// tripUpdateComputedDelay derives a delay from predicted times: at the
// first stop update that has a predicted arrival (else departure) time and
// a scheduled time in the timetable, predicted minus scheduled; nil when
// anything is missing.
func tripUpdateComputedDelay(ctx context.Context, tt *rtTimetable, tu *TripUpdate) *int32 {
	if tt == nil || tu.Trip.TripID == "" {
		return nil
	}
	for _, s := range tu.StopTimeUpdates {
		ev := s.Arrival
		if ev == nil || !ev.hasTime {
			ev = s.Departure
		}
		if d := s.Departure; d != nil && d.hasTime && tt.originStop(ctx, tu.Trip.TripID) == s.StopID {
			ev = d // at the trip's first stop: its departure (see originStop)
		}
		if ev == nil || !ev.hasTime || s.StopID == "" {
			continue
		}
		sched, ok := tt.scheduledSec(ctx, tu.Trip.TripID, s.StopID)
		if !ok {
			continue
		}
		ref, err := tripServiceDayRef(tu, ev.Time-sched)
		if err != nil {
			return nil
		}
		if tu.Trip.StartDate == "" && beforeOrigin(ctx, tt, tu.Trip.TripID, ref, sched, ev.Time) {
			return nil
		}
		d := int32(ev.Time - (ref.Unix() + sched))
		return &d
	}
	return nil
}

// tripServiceDayRef is the reference instant of the service day a trip runs
// on: its start_date, or without one (Renfe sends none) the day that starts
// nearest to dayStart, the unix time of an event minus its offset in the
// timetable. A delay under 12 hours cannot pick the wrong day.
func tripServiceDayRef(tu *TripUpdate, dayStart int64) (time.Time, error) {
	if tu.Trip.StartDate != "" {
		return gtfsServiceDayRef(tu.Trip.StartDate)
	}
	at := time.Unix(dayStart, 0).Add(12 * time.Hour).In(madrid)
	return gtfsServiceDayRefDate(at.Year(), at.Month(), at.Day()), nil
}

// beforeOrigin reports a prediction for a later stop (sec) that is earlier
// than the trip's own scheduled departure: see stuTimes.
func beforeOrigin(ctx context.Context, tt *rtTimetable, tripID string, ref time.Time, sec, pred int64) bool {
	orig, has := tt.originSec(ctx, tripID)
	return has && sec > orig && pred < ref.Unix()+orig-railOriginSlack
}

// notWebPage names what a feed that starts with "<" is: FGC now and then
// sends an error page with status 200.
func notWebPage(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	return errors.New("the server sent a web page instead of the feed")
}
