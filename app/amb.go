package main

// AMB "Bus Metropolità" (plan step 6.3): the Àrea Metropolitana de
// Barcelona's open GTFS-RT trip updates and alerts (no key) with its static
// GTFS, through the same poller as the trains. AMB publishes no vehicle
// positions, so its lines have stops, paths and predicted departures but no
// buses on the map. Its stop visits are not stored (noHistory): about
// 30 000 trips a day would add some 750 000 rows a day to the history
// database. Opt-in with ARRIBO_AMB=1 (on in compose), and only with the
// pollers (ARRIBO_GTFSRT=1).

import (
	"context"
	"database/sql"
	"html"
	"os"
	"strings"
	"time"
)

const ambAgencyID = "amb"

var ambOperator = operatorInfo{ID: ambAgencyID, Name: "AMB Bus Metropolità", ShortName: "AMB", Mode: "bus", Tier: "predicted", Method: "operator_prediction",
	Source: "Hora prevista a cada parada que l'AMB publica en obert (GTFS-RT), comparada amb l'horari. Quan sabem quin viatge fa un bus, el retard és el del seu GPS. Les dades obertes no porten la posició dels busos: la del mapa és el GPS de l'app de l'AMB (font no oficial)."}

const ambAttribution = "Àrea Metropolitana de Barcelona (dades obertes)"

// ambGpsAttribution credits a measured position: it comes from the AMB's app, not its open data.
const ambGpsAttribution = "GPS de l'app de l'AMB (font no oficial)"

// ambSource is AMB's feeds, when ARRIBO_AMB=1.
func ambSource() (rtSource, bool) {
	if os.Getenv("ARRIBO_AMB") != "1" {
		return rtSource{}, false
	}
	return rtSource{
		AgencyID: ambAgencyID, Mode: "bus",
		tripURL:      fixedURL("https://www.ambmobilitat.cat/transit/trips-updates/trips.bin"),
		alertURL:     fixedURL("https://www.ambmobilitat.cat/transit/alerts/alerts.bin"),
		vehicleEvery: time.Minute, tripEvery: time.Minute, // no vehicle feed: the tick only refreshes the snapshot
		// A six-day window, published every day: the daily refresh keeps it current.
		staticURL: "https://www.ambmobilitat.cat/OpenData/google_transit.zip",
		noHistory: true,
	}, true
}

// liveLineFeeds is the running pollers' snapshots for every operator the
// line view opens (lineOperators), AMB included; /api/trains keeps to the
// train operators (liveTrainFeeds).
func liveLineFeeds() []trainFeed {
	pp := rtLivePollers.Load()
	if pp == nil {
		return nil
	}
	var feeds []trainFeed
	for _, info := range lineOperators() {
		for _, p := range *pp {
			if p.src.AgencyID == info.ID {
				feeds = append(feeds, trainFeed{info: info, snap: p.snap.Load()})
			}
		}
	}
	return feeds
}

// rtNoFeedRunningWindow: without a positions feed, a trip counts as running
// (its predicted times shown as live) only when its next predicted stop is
// this close. AMB also lists trips that have not started, with a bus
// assigned, up to two hours ahead (2026-11-24: median 15 min, max 115 min).
const rtNoFeedRunningWindow = 30 * time.Minute

// tripUpdateSoon says whether the first predicted stop time of tu is at most
// rtNoFeedRunningWindow after the feed time ts (unix seconds).
func tripUpdateSoon(tu *TripUpdate, ts uint64) bool {
	for _, s := range tu.StopTimeUpdates {
		ev := s.Arrival
		if ev == nil || !ev.hasTime {
			ev = s.Departure
		}
		if ev == nil || !ev.hasTime {
			continue
		}
		return ts == 0 || ev.Time <= int64(ts)+int64(rtNoFeedRunningWindow/time.Second)
	}
	return false
}

// ambAlertText is an AMB alert text as plain text: tags dropped, entities
// decoded (&agrave;, &#39;, &nbsp;...), runs of spaces folded.
func ambAlertText(s string) string {
	s = reTag.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, " ", " ")
	return strings.Join(strings.Fields(s), " ")
}

// Which AMB delays count for the punctuality figures (/dades).
//
// The feed names a bus on its present trip and on its next ones, and keeps
// trips that lost their bus. A delay counts only for a bus on the trip it is
// running, and not when the prediction sits in the slot of the line's next
// bus. Measured on 2026-12-22 on every kind of line, from one bus every 5
// minutes to one an hour: delays thin out up to about 60 % of the headway,
// then a third of all trips pile up between 90 and 100 % of it and not one
// goes past. That is the next bus's time under the lost trip's name, not a
// delay. Such trips are dropped and counted ("implausibleDropped"); a bus
// that really is that late is dropped with them, so the figures lean to the
// good side.
const (
	ambSlotShare    = 0.8      // of the headway: from here on a delay is the next bus's slot
	ambSlotMinDelay = 3 * 60   // seconds; below it the delay is "on time" whatever the headway
	ambSlotLookout  = 3 * 3600 // seconds ahead in which the next bus is looked for
)

// ambRunningTrips is, for each bus the feed names, the trip whose next
// prediction comes first: the one it is running now.
func ambRunningTrips(fm *FeedMessage) map[string]bool {
	type first struct {
		trip string
		at   int64
	}
	byBus := map[string]first{}
	for _, e := range fm.Entities {
		tu := e.TripUpdate
		if e.IsDeleted || tu == nil || tu.Vehicle == nil || !tripUpdateSoon(tu, fm.Header.Timestamp) {
			continue
		}
		bus := tu.Vehicle.Label
		if bus == "" {
			bus = tu.Vehicle.ID
		}
		if bus == "" {
			continue
		}
		for _, s := range tu.StopTimeUpdates {
			ev := s.Arrival
			if ev == nil || !ev.hasTime {
				ev = s.Departure
			}
			if ev == nil || !ev.hasTime {
				continue
			}
			if f, ok := byBus[bus]; !ok || ev.Time < f.at {
				byBus[bus] = first{tu.Trip.TripID, ev.Time}
			}
			break
		}
	}
	out := make(map[string]bool, len(byBus))
	for _, f := range byBus {
		out[f.trip] = true
	}
	return out
}

// ambDelayCounts reports whether a trip's delay goes into the figures.
func (p *rtPoller) ambDelayCounts(ctx context.Context, tu *TripUpdate, delaySec int32, running map[string]bool, now time.Time) bool {
	if !running[tu.Trip.TripID] || p.tt == nil || !liveDelaysLive.due(ambAgencyID, tu.Trip.TripID, now) {
		return false
	}
	if p.inNextSlot(ctx, tu, delaySec) {
		liveDelaysLive.discard(ambAgencyID, tu.Trip.TripID, now)
		return false
	}
	return true
}

// inNextSlot tells a trip about as late as the line's next bus is due.
func (p *rtPoller) inNextSlot(ctx context.Context, tu *TripUpdate, delaySec int32) bool {
	if delaySec < ambSlotMinDelay || p.tt == nil {
		return false
	}
	headway, known := p.ambHeadways[tu.Trip.TripID]
	if !known {
		for _, s := range tu.StopTimeUpdates {
			if sched, ok := p.tt.scheduledSec(ctx, tu.Trip.TripID, s.StopID); ok {
				headway, _ = p.tt.headwaySec(ctx, tu, s.StopID, sched)
				break
			}
		}
		if p.ambHeadways != nil {
			p.ambHeadways[tu.Trip.TripID] = headway
		}
	}
	return headway > 0 && float64(delaySec) >= ambSlotShare*float64(headway)
}

// lostTrip tells a trip that lost its bus, unless GPS shows one on it.
func (p *rtPoller) lostTrip(ctx context.Context, tu *TripUpdate, delaySec int32, now time.Time) bool {
	return p.inNextSlot(ctx, tu, delaySec) && gpsTripsLive.Load().onTrip(ambAgencyID, tu.Trip.TripID, now) == nil
}

// keepHeadways forgets the headways of the trips the feed no longer has.
func (p *rtPoller) keepHeadways(fm *FeedMessage) {
	kept := make(map[string]int64, len(fm.Entities))
	for _, e := range fm.Entities {
		if e.TripUpdate != nil {
			if h, ok := p.ambHeadways[e.TripUpdate.Trip.TripID]; ok {
				kept[e.TripUpdate.Trip.TripID] = h
			}
		}
	}
	p.ambHeadways = kept
}

// headwaySec is how long after sched (a trip's scheduled second at a stop)
// the next trip of the same line and direction is due there; ok is false when
// none follows within ambSlotLookout.
func (t *rtTimetable) headwaySec(ctx context.Context, tu *TripUpdate, stopID string, sched int64) (int64, bool) {
	day, err := time.ParseInLocation("20060102", tu.Trip.StartDate, madrid)
	if err != nil {
		return 0, false
	}
	var next sql.NullInt64
	err = t.db.QueryRowContext(ctx, `SELECT MIN(st.departure_sec) FROM stop_times st
		  JOIN trips me ON me.trip_id = ?1 JOIN trips tr ON tr.trip_id = st.trip_id
		 WHERE st.stop_id = ?2 AND st.departure_sec > ?3 AND st.departure_sec <= ?4 AND tr.trip_id <> me.trip_id
		   AND tr.route_id = me.route_id AND tr.direction_id IS me.direction_id
		   AND tr.service_id IN (
		    SELECT service_id FROM calendar WHERE start_date <= ?5 AND end_date >= ?5 AND `+gtfsWeekdayColumn[day.Weekday()]+` = 1
		    UNION SELECT service_id FROM calendar_dates WHERE date = ?5 AND exception_type = 1
		    EXCEPT SELECT service_id FROM calendar_dates WHERE date = ?5 AND exception_type = 2)`,
		tu.Trip.TripID, stopID, sched, sched+ambSlotLookout, tu.Trip.StartDate).Scan(&next)
	if err != nil || !next.Valid {
		return 0, false
	}
	return next.Int64 - sched, true
}

// recordTripDelay counts a trip's delay under its line and next stop.
func (p *rtPoller) recordTripDelay(ctx context.Context, tu *TripUpdate, delaySec int32) {
	if gpsTripsLive.Load().onTrip(p.src.AgencyID, tu.Trip.TripID, time.Now()) != nil {
		return // measured where the bus passes
	}
	lineCode := ""
	stopName := ""
	if p.tt != nil {
		lineCode = p.tt.tripLine(ctx, tu.Trip.TripID)
		if lineCode == "" && tu.Trip.RouteID != "" {
			lineCode = p.tt.routeLine(ctx, tu.Trip.RouteID)
		}
		if len(tu.StopTimeUpdates) > 0 && tu.StopTimeUpdates[0].StopID != "" {
			stopName = p.tt.stopName(ctx, tu.StopTimeUpdates[0].StopID)
		}
	}
	if lineCode != "" {
		liveDelaysLive.record(p.src.AgencyID, lineCode, stopName, tu.Trip.TripID, delaySec, time.Now())
	}
}
