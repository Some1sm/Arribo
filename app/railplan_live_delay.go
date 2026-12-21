package main

import (
	"context"
	"sort"
	"strings"
	"time"
)

const (
	railDelayedTripChunkSize = 200
	railDelayedStopChunkSize = 500
)

type railDelayedAgencyTrips struct {
	tripIDs  []string
	maxDelay int64
}

// buildRailDelayedLegsSQL builds a targeted per-service-day SQL query filtered
// to specific delayed trip_ids and target stop_ids, driving from trips/stop_times
// via idx_trips_trip and idx_stop_times_trip so expired hub departures cannot
// starve the 20,000-row cap.
func buildRailDelayedLegsSQL(activeCTE string, activeArgs []any, ids, tripIDs []string, leaving bool, lo, hi int64) (string, []any) {
	anchor, other, timeCol, cmp := "a", "b", "a.departure_sec", "b.stop_sequence > a.stop_sequence"
	boardTimeExpr, alightTimeExpr := "a.departure_sec", "COALESCE(b.arrival_sec, b.departure_sec)"
	if !leaving {
		anchor, other, timeCol, cmp = "b", "a", "b.arrival_sec", "a.stop_sequence < b.stop_sequence"
		boardTimeExpr, alightTimeExpr = "COALESCE(a.departure_sec, a.arrival_sec)", "b.arrival_sec"
	}

	tripMarks := strings.TrimSuffix(strings.Repeat("?,", len(tripIDs)), ",")
	stopMarks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")

	args := make([]any, 0, len(activeArgs)+len(tripIDs)+len(ids)+2)
	args = append(args, activeArgs...)
	for _, tid := range tripIDs {
		args = append(args, tid)
	}
	for _, id := range ids {
		args = append(args, id)
	}
	args = append(args, lo, hi)

	var qb strings.Builder
	qb.WriteString("WITH active(service_id) AS (\n\t\t    ")
	qb.WriteString(activeCTE)
	qb.WriteString("\n\t\t  )\n\t\t  SELECT ")
	qb.WriteString(anchor)
	qb.WriteString(`.trip_id, COALESCE(NULLIF(r.short_name, ''), r.route_id), COALESCE(tr.headsign, ''), COALESCE(tr.direction_id, -1),
		      a.stop_id, COALESCE(sa.name, a.stop_id), COALESCE(NULLIF(sa.parent_station, ''), a.stop_id), COALESCE(sa.lat, 0), COALESCE(sa.lon, 0),
		      ` + boardTimeExpr + `,
		      b.stop_id, COALESCE(sb.name, b.stop_id), COALESCE(NULLIF(sb.parent_station, ''), b.stop_id), COALESCE(sb.lat, 0), COALESCE(sb.lon, 0),
		      ` + alightTimeExpr + `,
		      b.stop_sequence - a.stop_sequence
		    FROM trips tr
		    JOIN routes r ON r.route_id = tr.route_id
		    JOIN stop_times ` + anchor + ` ON ` + anchor + `.trip_id = tr.trip_id
		    JOIN stop_times ` + other + ` ON ` + other + `.trip_id = ` + anchor + `.trip_id AND ` + cmp + `
		    LEFT JOIN stops sa ON sa.stop_id = a.stop_id
		    LEFT JOIN stops sb ON sb.stop_id = b.stop_id
		   WHERE tr.trip_id IN (` + tripMarks + `)
		     AND tr.service_id IN (SELECT service_id FROM active)
		     AND ` + anchor + `.stop_id IN (` + stopMarks + `)
		     AND ` + timeCol + ` BETWEEN ? AND ?
		   ORDER BY ` + timeCol + ` ASC
		   LIMIT 20000`)
	return qb.String(), args
}

// railPlanLookbackSec returns the SQLite lower-bound lookback for live-window
// queries so delayed trains scheduled before depart are still read before
// applyLiveRailDelays runs. Future-date (and distant past) queries use 0.
func railPlanLookbackSec(depart, now int64) int64 {
	if depart < now-railDepLookbackSec || depart > now+railDepLookbackSec {
		return 0
	}
	return int64(railDepLookbackSec)
}

// railLegsWithLiveDelays queries forward legs over [from, to] and, when agency
// has fresh positive-delayed running trips, appends targeted pre-bound legs
// over [from - maxDelay, from - 1].
func (t *rtTimetable) railLegsWithLiveDelays(ctx context.Context, agency string, ids []string, leaving bool, from, to int64, delayedByAgency map[string]railDelayedAgencyTrips) ([]railLeg, error) {
	ls, err := t.railLegsQueryWithPlatforms(ctx, agency, ids, leaving, from, to)
	if err != nil {
		return nil, err
	}
	if dt, ok := delayedByAgency[agency]; ok {
		delayed, err := t.railDelayedLegsQueryWithPlatforms(ctx, agency, ids, leaving, from-dt.maxDelay, from-1, dt.tripIDs)
		if err != nil {
			return nil, err
		}
		ls = append(ls, delayed...)
	}
	return ls, nil
}

// railDelayedLegsQueryWithPlatforms executes a targeted pre-bound lookup for
// specific delayed trip IDs over [from, to], reusing the same active calendar
// passes, suppressed-line filters, and Moventis snapshot filters.
func (t *rtTimetable) railDelayedLegsQueryWithPlatforms(ctx context.Context, agency string, ids []string, leaving bool, from, to int64, tripIDs []string) ([]railLeg, error) {
	if len(ids) == 0 || len(tripIDs) == 0 || from > to {
		return nil, nil
	}
	return t.railLegsQueryWithSQL(ctx, agency, ids, leaving, from, to, tripIDs)
}

// loadLiveRailSnapshots extracts the current live snapshot per agency and the
// set of fresh running trip IDs per agency from rtLivePollers.
func loadLiveRailSnapshots(now int64) (map[string]*rtSnapshot, map[string]map[string]struct{}) {
	pp := rtLivePollers.Load()
	if pp == nil {
		return nil, nil
	}
	nowTime := time.Unix(now, 0)
	snaps := map[string]*rtSnapshot{}
	running := map[string]map[string]struct{}{}
	addRunning := func(agency, tripID string) {
		m := running[agency]
		if m == nil {
			m = map[string]struct{}{}
			running[agency] = m
		}
		m[tripID] = struct{}{}
	}
	for _, p := range *pp {
		if s := p.snap.Load(); s != nil {
			snaps[p.src.AgencyID] = s
			if rtTripsFresh(p.src.AgencyID, s, nowTime) {
				for i := range s.Vehicles {
					v := &s.Vehicles[i]
					if v.TripID != "" && rtVehicleFresh(p.src.AgencyID, s, v, nowTime) {
						addRunning(p.src.AgencyID, v.TripID)
					}
				}
				for id := range s.TripVehicles {
					if id != "" {
						addRunning(p.src.AgencyID, id)
					}
				}
			}
		}
	}
	return snaps, running
}

// collectLiveDelayedRailTrips returns, per agency, the sorted non-canceled
// fresh running trip IDs that currently report a positive plausible live delay
// (0 < delay <= railMaxDelaySec) along with that agency's maximum delay.
func collectLiveDelayedRailTrips(now int64) map[string]railDelayedAgencyTrips {
	snaps, running := loadLiveRailSnapshots(now)
	if len(snaps) == 0 {
		return nil
	}
	var out map[string]railDelayedAgencyTrips
	for agency, s := range snaps {
		agRunning := running[agency]
		if len(agRunning) == 0 || len(s.TripDelays) == 0 {
			continue
		}
		var tripIDs []string
		var maxDelay int64
		for tripID := range agRunning {
			if s.Canceled[tripID] {
				continue
			}
			d, ok := s.TripDelays[tripID]
			if !ok || d <= 0 || int(d) > railMaxDelaySec {
				continue
			}
			tripIDs = append(tripIDs, tripID)
			if int64(d) > maxDelay {
				maxDelay = int64(d)
			}
		}
		if len(tripIDs) == 0 {
			continue
		}
		sort.Strings(tripIDs)
		if out == nil {
			out = make(map[string]railDelayedAgencyTrips, len(snaps))
		}
		out[agency] = railDelayedAgencyTrips{
			tripIDs:  tripIDs,
			maxDelay: maxDelay,
		}
	}
	return out
}

// applyLiveRailDelays drops the legs of trips the operator has cancelled
// and shifts those of trips it reports a vehicle for by that trip's delay
// (when plausible), gated per leg to scheduled departures within
// [now - railMaxDelaySec, now + railPlanLiveWindow]; others stay timetable.
func applyLiveRailDelays(legs []railLeg, now int64) []railLeg {
	snaps, running := loadLiveRailSnapshots(now)
	if snaps == nil {
		return legs
	}
	liveMin := now - railMaxDelaySec
	liveMax := now + railPlanLiveWindow
	kept := legs[:0]
	for _, l := range legs {
		if l.Board < liveMin || l.Board > liveMax {
			kept = append(kept, l)
			continue
		}
		s := snaps[l.Agency]
		if s != nil && s.Canceled[l.Trip] {
			continue
		}
		if s != nil {
			if _, ok := running[l.Agency][l.Trip]; ok {
				if d, ok := s.TripDelays[l.Trip]; ok && int(d) >= railMinDelaySec && int(d) <= railMaxDelaySec {
					l.Delay, l.Live = int64(d), true
				}
			}
		}
		kept = append(kept, l)
	}
	return kept
}
