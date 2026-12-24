package main

// Timetable departures at a rail station (bit 4 of the GUI scalability
// plan in docs/catalonia-review/REPORT.md). The imported timetable is a
// SQLite file, so it is read on the worker, the only side that opens
// SQLite; the server asks through the bridge (op "getRailDepartures") and
// then adds the live trip delays it already holds in memory.

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"math"
	"os"
	"sort"
	"sync"
	"time"
)

// railDepWindowSec is how far ahead departures are listed, as the bus board.
const railDepWindowSec = 120 * 60

// railDepLookbackSec: scheduled departures this far back are still read, for
// late trains (the same bound as the largest delay kept, railMaxDelaySec).
const railDepLookbackSec = railMaxDelaySec

// railDepShown is how many departures a board lists.
const railDepShown = 30

// sharedRailTT is the single process-wide read-only GTFS timetable handle pool
// shared by the worker (station departures, journey planner) and live delay
// estimators (Lleida, Girona), avoiding duplicate SQLite handles in memory.
var sharedRailTT railTimetables

// railTimetables is the worker's own read-only handles, one per operator,
// reopened when a refresh replaces the file. Safe for concurrent readers.
type railTimetables struct {
	journeys journeyStore
	mu       sync.Mutex
	open     map[string]*rtTimetable
	mod      map[string]time.Time
}

func (r *railTimetables) get(agencyID string) (*rtTimetable, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.open == nil {
		r.open, r.mod = map[string]*rtTimetable{}, map[string]time.Time{}
	}
	path := gtfsTimetablePath(agencyID)
	fi, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("no timetable for %s", agencyID)
	}
	if tt := r.open[agencyID]; tt != nil && fi.ModTime().Equal(r.mod[agencyID]) {
		return tt, nil
	}
	tt, err := openRtTimetable(path)
	if err != nil || tt == nil {
		return nil, fmt.Errorf("timetable for %s not opened", agencyID)
	}
	if old := r.open[agencyID]; old != nil {
		// Grace period so concurrent readers mid-query on old.db never hit
		// "sql: database is closed" when daily GTFS refresh replaces the file.
		time.AfterFunc(30*time.Second, func() { _ = old.db.Close() })
	}
	r.open[agencyID], r.mod[agencyID] = tt, fi.ModTime()
	return tt, nil
}

func (r *railTimetables) close() {
	r.closeWithContext(context.Background())
}

func (r *railTimetables) closeWithContext(ctx context.Context) {
	if !tryLockMutexCtx(ctx, &r.mu) {
		log.Printf("[RailTimetables] closeWithContext timed out acquiring lock; continuing")
		return
	}
	open := r.open
	r.open = nil
	r.mod = nil
	r.mu.Unlock()
	if len(open) == 0 {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, tt := range open {
			if tt != nil && tt.db != nil {
				_ = tt.db.Close()
			}
		}
	}()
	if ctx == nil {
		<-done
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
		log.Printf("[RailTimetables] closeWithContext timed out closing handles; continuing")
	}
}

// railDeparture is one scheduled departure of a line from a station.
type railDeparture struct {
	TripID, Headsign string
	DirectionID      int
	DepartUnix       int64  // scheduled, absolute
	StopID           string // the platform (or station) the timetable sends it from
	Platform         string // that stop's platform_code ("" when the operator gives none)
	StartUnix        int64  // when the trip leaves its first stop; 0 when unknown
}

var gtfsWeekdayColumn = [...]string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}

// departures lists the line's scheduled departures from stopID (or any
// platform of the same parent station) in the next railDepWindowSec, for
// direction dir (-1 = both). A trip's last stop is not a departure. Trips
// after midnight are found on the previous service day (GTFS times above
// 24:00) and, late in the evening, on the next one. Service days follow calendar and calendar_dates.
func (t *rtTimetable) departures(ctx context.Context, code, stopID string, dir int, now time.Time) ([]railDeparture, error) {
	deps, _, err := t.departuresWithStatus(ctx, code, stopID, dir, now)
	return deps, err
}

// departuresWithStatus lists the line's scheduled departures using the same
// horizon-gating contract as dayScheduleSecs and the journey planner, also
// reporting whether expired-calendar fallback data was used.
func (t *rtTimetable) departuresWithStatus(ctx context.Context, code, stopID string, dir int, now time.Time) ([]railDeparture, bool, error) {
	notLastCond := `st.stop_sequence < (SELECT MAX(stop_sequence) FROM stop_times s2 WHERE s2.trip_id = st.trip_id)`
	if t.hasMaxStopSeq(ctx) {
		notLastCond = `st.stop_sequence < tr.max_stop_sequence`
	}
	var horizon gtfsFeedHorizon
	var horizonLoaded bool
	getHorizon := func() gtfsFeedHorizon {
		if !horizonLoaded {
			horizon = t.feedHorizon(ctx)
			horizonLoaded = true
		}
		return horizon
	}
	runPass := func(mode int, days ...int) ([]railDeparture, bool, error) {
		var out []railDeparture
		usedExpired := false
		today := now.In(madrid)
		var h gtfsFeedHorizon
		var endDate string
		if mode != 1 {
			h = getHorizon()
			endDate = h.scheduleEndDate()
		}
		for _, back := range days {
			day := time.Date(today.Year(), today.Month(), today.Day()-back, 12, 0, 0, 0, madrid)
			date := day.Format("20060102")
			ref, err := gtfsServiceDayRef(date)
			if err != nil {
				return nil, false, err
			}
			from := now.Unix() - ref.Unix() - railDepLookbackSec
			to := now.Unix() - ref.Unix() + railDepWindowSec
			if to < 0 {
				continue
			}

			queryDate := date
			dayExpired := false
			isPast := false
			if mode != 1 {
				_, status := classifyGtfsFeedHorizon(endDate, day, gtfsExpiringSoonDays)
				dayExpired = status == "expired"
			}
			if mode == 2 && !dayExpired {
				continue
			}
			if mode == 3 {
				if !dayExpired && t.hasDay(ctx, day) {
					continue // the line does not run
				}
				repDate, past := t.findNearestMatchingCalendarDateOpts(ctx, code, stopID, dir, day, ordinaryDay(day), dayExpired)
				if repDate == "" || repDate == date {
					continue
				}
				queryDate = repDate
				isPast = past
			}

			col := gtfsDateColumn(queryDate)
			activeCTE := `SELECT service_id FROM calendar WHERE start_date <= ?1 AND end_date >= ?1 AND ` + col + ` = 1
		    UNION SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 1
		    EXCEPT SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 2`
			if mode == 2 {
				activeCTE = `SELECT service_id FROM calendar WHERE ` + standInColumn(day) + ` = 1`
			}
			q := `WITH active(service_id) AS (
		    ` + activeCTE + `
		  ), here(stop_id) AS (
		    SELECT stop_id FROM stops WHERE stop_id = ?2
		    UNION SELECT s.stop_id FROM stops s JOIN stops p ON p.stop_id = ?2
		      WHERE COALESCE(p.parent_station, '') != '' AND s.parent_station = p.parent_station
		  )
		  SELECT st.trip_id, COALESCE(tr.headsign, ''), COALESCE(tr.direction_id, -1),
		      st.departure_sec AS sec, st.stop_id, ` + t.platformSQL("st.stop_id") + `,
		      (SELECT first.departure_sec FROM stop_times first WHERE first.trip_id = st.trip_id ORDER BY first.stop_sequence LIMIT 1)
		    FROM stop_times st
		    JOIN trips tr ON tr.trip_id = st.trip_id
		    JOIN routes r ON r.route_id = tr.route_id
		   WHERE st.stop_id IN (SELECT stop_id FROM here)
		     AND (COALESCE(NULLIF(r.short_name, ''), r.route_id) = ?3 OR r.route_id = ?3)
		     AND tr.service_id IN (SELECT service_id FROM active)
		     AND st.departure_sec BETWEEN ?4 AND ?5
		     AND (?6 < 0 OR tr.direction_id = ?6)
		     AND ` + notLastCond + `
		   ORDER BY st.departure_sec LIMIT 200`
			rows, err := t.db.QueryContext(ctx, q, queryDate, stopID, code, from, to, dir)
			if err != nil {
				return nil, false, err
			}
			added := 0
			for rows.Next() {
				var d railDeparture
				var sec, start sql.NullInt64
				if err := rows.Scan(&d.TripID, &d.Headsign, &d.DirectionID, &sec, &d.StopID, &d.Platform, &start); err != nil {
					rows.Close()
					return nil, false, err
				}
				if !sec.Valid {
					continue
				}
				d.DepartUnix = ref.Unix() + sec.Int64
				if start.Valid {
					d.StartUnix = ref.Unix() + start.Int64
				}
				d.Headsign = tidyName(d.Headsign)
				out = append(out, d)
				added++
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return nil, false, err
			}
			if added > 0 && (mode == 2 || (mode == 3 && (isPast || dayExpired))) {
				usedExpired = true
			}
		}
		return out, usedExpired, nil
	}

	out, calendarExpired, err := runPass(1, 1, 0)
	if err != nil {
		return nil, false, err
	}
	// Pass 2: if a GTFS feed's calendar range expired (e.g. TMESA Terrassa NAP 1175),
	// fall back to the weekday bitmask only on expired service days.
	if len(out) == 0 && getHorizon().CalendarEndDate != "" {
		if fb, exp, ferr := runPass(2, 1, 0); ferr == nil && len(fb) > 0 {
			out = fb
			calendarExpired = exp
		}
	}
	// Pass 3: if a calendar_dates-only feed expired (e.g. TMG Girona NAP 1570) or
	// has nothing at all for a day, fall back to the nearest day that can stand in
	// for it (standInDay) while keeping departure timestamps anchored to today's
	// service day.
	if len(out) == 0 {
		if fb3, exp3, ferr3 := runPass(3, 1, 0); ferr3 == nil && len(fb3) > 0 {
			out = fb3
			calendarExpired = exp3
		}
	}
	// The first ones of tomorrow, near midnight. They say nothing of today, so they
	// come after what stands in for it.
	if next, _, nerr := runPass(1, -1); nerr == nil {
		out = append(out, next...)
	}
	// Merge the service days in time order (each is already sorted).
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].DepartUnix < out[j-1].DepartUnix; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	// Generous: past departures without a live delay are dropped later, by the
	// response, which keeps the first railDepShown.
	if len(out) > 150 {
		out = out[:150]
	}
	return out, calendarExpired, nil
}

// railDeparturesOp is the worker op: args agencyId, code, stopId,
// direction ("0", "1", anything else = both). The answer crosses the
// bridge as plain JSON values.
func (k *Worker) railDeparturesOp(ctx context.Context, args *Obj) (any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	agency, code, stop := jsString(args.Get("agencyId")), jsString(args.Get("code")), jsString(args.Get("stopId"))
	dir := -1
	switch jsString(args.Get("direction")) {
	case "0":
		dir = 0
	case "1":
		dir = 1
	}
	tt, err := k.railTT.get(agency)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	deps, calendarExpired, err := tt.departuresWithStatus(ctx, code, stop, dir, time.UnixMilli(nowMs()))
	if err != nil {
		return nil, err
	}
	list, ahead := make([]any, 0, len(deps)), 0
	for _, d := range deps {
		if d.DepartUnix*1000 >= nowMs()-60_000 {
			ahead++
		}
		list = append(list, O("tripId", d.TripID, "headsign", d.Headsign, "directionId", float64(d.DirectionID), "departUnix", float64(d.DepartUnix),
			"stopId", d.StopID, "platform", d.Platform, "startUnix", float64(d.StartUnix)))
	}
	// The station's platforms (stop id -> platform code), to name the
	// platform a live trip update sends a train to.
	platforms := O()
	if codes, err := tt.platformCodes(ctx, stop); err == nil {
		for _, p := range codes {
			platforms.Set(p[0], p[1])
		}
	}
	out := O("departures", list, "platforms", platforms, "usualPlatforms", k.usualPlatformsFor(ctx, agency, stop, code), "calendarExpired", calendarExpired)
	today := serviceNoon(time.UnixMilli(nowMs()))
	if len(list) > 0 && !calendarExpired && !tt.hasDay(ctx, today) {
		out.Set("timetableGap", true)
	}
	// Those that have left are only there for the ones that run late.
	if ahead == 0 {
		if none := tt.noServiceToday(ctx, code, stop, dir, time.UnixMilli(nowMs())); none != nil {
			out.Set("noServiceToday", none)
		} else if !tt.lineHasDay(ctx, code, today) {
			out.Set("timetableMissing", true)
		}
	}
	return out, nil
}

// railDeparturesResponse turns the worker's scheduled departures into the
// stop board's departures (the fields renderModalDepartures reads), adding
// a live delay where the operator's feed has one for that trip. A trip
// with no live delay is shown as timetable only, never as on time.
// platforms maps the station's platform stop ids to their codes (nil: none).
// usual maps a direction ("0", "1") to the platform Renfe usually announces
// for this line there (nil: none known).
func railDeparturesResponse(info operatorInfo, stop rtLineStop, sched []any, snap *rtSnapshot, platforms, usual *Obj, now time.Time, calendarExpired ...bool) *Obj {
	calExpired := len(calendarExpired) > 0 && calendarExpired[0]
	deps := []any{}
	official := trainAttribution[info.ID]
	attribution := official
	// Trips the operator reports a train for. Renfe's trip updates also list
	// trips that have not started, with a delay of 0: shown as live, a train
	// two hours away read "real time, on time". A delay counts as a live
	// forecast only for a trip with a train in the positions feed.
	running := map[string]bool{}
	tripsFresh := snap != nil && rtTripsFresh(info.ID, snap, now)
	if tripsFresh {
		for i := range snap.Vehicles {
			v := &snap.Vehicles[i]
			if id := v.TripID; id != "" && rtVehicleFresh(info.ID, snap, v, now) {
				running[id] = true
			}
		}
		// A source with no positions feed (AMB): trips whose update names a
		// bus are on the road.
		for id := range snap.TripVehicles {
			running[id] = true
		}
	}
	// Platforms Renfe announces in the labels of trains approaching a
	// station: trip -> (that station, platform).
	type labelPlat struct{ stop, code string }
	labelPlatforms := map[string]labelPlat{}
	gps, timetable := gpsTripsLive.Load(), gpsTimetableOf(info.ID)
	if snap != nil {
		for i := range snap.Vehicles {
			v := &snap.Vehicles[i]
			if _, code := labelPlatform(v.Label); code != "" && v.TripID != "" && v.StopID != "" {
				labelPlatforms[v.TripID] = labelPlat{v.StopID, code}
			}
		}
	}
	unseen := newUnseenTrips(now)
	for _, raw := range sched {
		o, ok := raw.(*Obj)
		if !ok {
			continue
		}
		trip := jsString(o.Get("tripId"))
		aimed := int64(jsNumber(o.Get("departUnix")))
		expected := aimed
		var delayMins any
		delaySource := any(nil)
		discarded := false
		isRT := false
		if snap != nil && running[trip] {
			if d, ok := snap.TripDelays[trip]; ok {
				if int(d) < railMinDelaySec || int(d) > railMaxDelaySec {
					discarded = true
				} else {
					expected = aimed + int64(d)
					delayMins = math.Round(float64(d) / 60)
					isRT = true
					if snap.ComputedTrips[trip] {
						delaySource = "timetable"
					} else {
						delaySource = "feed"
					}
				}
			}
		}
		if running[trip] {
			unseen.saw(o)
		}
		// The operator cancelled this trip: shown as cancelled, never as running.
		cancelled := tripsFresh && snap.Canceled[trip]
		if cancelled {
			delayMins, isRT, discarded, delaySource = nil, false, false, nil
			expected = aimed
		}
		// A bus that GPS shows on this trip: from where it is, by the times the
		// road usually takes.
		var bus *gpsClock
		if !cancelled {
			if bus = gps.onTrip(timetable, trip, now); bus != nil {
				unseen.saw(o)
				at, ok := bus.arrivalAimed(stop.ID, aimed)
				if !ok {
					continue // it is past this stop
				}
				expected, isRT, discarded, delaySource = max(at, now.Unix()), true, false, "gps"
				delayMins = math.Round(float64(expected-aimed) / 60)
			}
		}
		minutes := math.Floor(float64(expected-now.Unix()) / 60)
		if minutes < 0 {
			continue // already left (by its live time)
		}
		status, badge := railDelayLabel(delayMins, discarded)
		if cancelled {
			status, badge = "cancelled", "Cancel·lat"
		} else if !isRT && !discarded {
			status, badge = "scheduled", "Horari"
		}
		// Renfe: unofficial visor delay fallback when official GTFS-RT gave none.
		unofficialDelay := false
		if !isRT && !discarded && !cancelled && snap != nil && snap.RenfeMap != nil {
			if dm, ok := renfeMapDelayFor(snap.RenfeMap, trip, "", now); ok {
				delayMins = dm
				expected = aimed + int64(math.Round(dm*60))
				minutes = math.Floor(float64(expected-now.Unix()) / 60)
				if minutes < 0 {
					continue
				}
				isRT = true
				unofficialDelay = true
				delaySource = renfeMapSourceTag
				status, badge = railDelayLabel(delayMins, false)
			}
		}
		hhmm := func(u int64) string { return time.Unix(u, 0).In(madrid).Format("15:04") }
		// The platform: the timetable's, unless the operator's live trip
		// update sends the train to another platform of this station (FGC
		// names platforms in both; Renfe in neither, so its trains get none).
		scheduledPlatform := jsString(o.Get("platform"))
		platform, platformSource := scheduledPlatform, ""
		if platform != "" {
			platformSource = "timetable"
		}
		// Renfe: the platform in the label of a train approaching this station.
		if p, ok := labelPlatforms[trip]; ok && !cancelled && (p.stop == stop.ID || p.stop == jsString(o.Get("stopId"))) {
			platform, platformSource = p.code, "live"
		}
		if snap != nil && platforms != nil && !cancelled {
			for _, sid := range snap.TripStops[trip] {
				if platforms.Has(sid) && jsString(platforms.Get(sid)) != "" {
					code := platforms.Get(sid)
					platform, platformSource = jsString(code), "live"
					break
				}
			}
		}
		// Renfe: unofficial visor nextVia/via platform when official GTFS-RT gave none.
		if platform == "" && snap != nil && snap.RenfeMap != nil && !cancelled {
			if p := renfeMapPlatformFor(snap.RenfeMap, trip, "", stop.ID, "", now); p != "" {
				platform, platformSource = p, "unofficial"
			}
		}
		// Renfe, before the train announces one: the platform this line
		// usually uses here in this direction, labelled as usual.
		if platform == "" && usual != nil && !cancelled {
			if d := numToString(jsNumber(o.Get("directionId"))); usual.Has(d) && jsString(usual.Get(d)) != "" {
				u := jsString(usual.Get(d))
				platform, platformSource = u, "usual"
			}
		}
		depObj := O(
			"tripId", trip,
			"vehicleId", nil,
			"destination", strOrNil(jsString(o.Get("headsign"))),
			"direction", numToString(jsNumber(o.Get("directionId"))),
			"departureTime", hhmm(expected),
			"scheduledTime", hhmm(aimed),
			"aimedIso", isoString(aimed*1000),
			"expectedIso", isoString(expected*1000),
			"minutesAway", minutes,
			"delayMins", delayMins,
			"delayMinutes", delayMins,
			"delayStatus", status,
			"delayBadgeText", badge,
			"delaySource", delaySource,
			"delayDiscarded", discarded,
			"isRealTime", isRT,
			"isEstimated", false,
			"isTheoretical", !isRT && !cancelled,
			"isCancelled", cancelled,
			"platform", strOrNil(platform),
			"platformSource", strOrNil(platformSource),
			"platformChanged", platformSource == "live" && scheduledPlatform != "" && platform != scheduledPlatform,
			"scheduledPlatform", strOrNil(scheduledPlatform),
		)
		if bus != nil {
			depObj.Set("vehicleId", bus.vehicle)
			depObj.Set("isRealTime", false)
			depObj.Set("isEstimated", true)
			depObj.Set("etaSource", "gps")
		}
		if snap != nil && isRT && bus == nil && snap.UnofficialDelays != "" {
			attribution = snap.UnofficialDelays + " · " + official
			unofficialDelay = true
		}
		if unofficialDelay {
			depObj.Set("unofficial", true)
		}
		if snap != nil && snap.RenfeMap != nil && !cancelled {
			if acc := renfeMapAccessible(snap.RenfeMap, trip, "", now); acc != nil {
				depObj.Set("accessible", *acc)
			}
		}
		if !isRT && !cancelled && !running[trip] {
			unseen.missing(o, depObj)
		}
		deps = append(deps, depObj)
	}
	unseen.mark()
	// In the order trains are expected (a late train may now come after a
	// later scheduled one), then the first railDepShown.
	sortRailDepartures(deps)
	if len(deps) > railDepShown {
		deps = deps[:railDepShown]
	}
	return O(
		"stop", O("id", stop.ID, "name", stop.Name, "lat", stop.Lat, "lon", stop.Lon, "agencyId", info.ID),
		"departures", deps,
		"windowMinutes", float64(railDepWindowSec/60),
		"source", "gtfs",
		"calendarExpired", calExpired,
		"attribution", attribution,
	)
}

func sortRailDepartures(deps []any) {
	sort.SliceStable(deps, func(i, j int) bool {
		oi, oj := deps[i].(*Obj), deps[j].(*Obj)
		a := jsString(oi.Get("expectedIso"))
		b := jsString(oj.Get("expectedIso"))
		if a != b {
			if a == "" || b == "" {
				return a != "" && b == "" // missing timestamps sort last
			}
			return a < b
		}
		ai := jsString(oi.Get("aimedIso"))
		aj := jsString(oj.Get("aimedIso"))
		if ai != aj {
			if ai == "" || aj == "" {
				return ai != "" && aj == ""
			}
			return ai < aj
		}
		return jsString(oi.Get("tripId")) < jsString(oj.Get("tripId"))
	})
}

// lineStop finds a station of the line's profile by id.
func lineStop(op *rtCatalogOp, code, stopID string) (rtLineStop, bool) {
	if op.Profiles == nil || op.Profiles[code] == nil {
		return rtLineStop{}, false
	}
	for _, d := range op.Profiles[code].Directions {
		for _, s := range d.Stops {
			if s.ID == stopID {
				return *s, true
			}
		}
	}
	return rtLineStop{}, false
}

// railScheduledHours is, per train operator with an imported timetable,
// the clock hours (0-23) in which trains are scheduled within the last
// `hours`: each service day from the one before the period (its trips run
// past midnight) to today, keeping only the hours inside the period.
func (k *Worker) railScheduledHours(ctx context.Context, hours float64) map[string][]int {
	return k.railScheduledHoursAt(ctx, hours, time.UnixMilli(nowMs()))
}

func (k *Worker) railScheduledHoursAt(ctx context.Context, hours float64, now time.Time) map[string][]int {
	if ctx == nil {
		ctx = context.Background()
	}
	out := map[string][]int{}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	now = now.In(madrid)
	start := now.Add(-time.Duration(hours * float64(time.Hour)))
	first := start.AddDate(0, 0, -1)
	end := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, madrid)
	for _, op := range reportOperators {
		tt, err := k.railTT.get(op.ID)
		if err != nil || tt == nil {
			continue
		}
		seen := map[int]bool{}
		ok := true
		for d := time.Date(first.Year(), first.Month(), first.Day(), 12, 0, 0, 0, madrid); !d.After(end); d = d.AddDate(0, 0, 1) {
			hs, err := tt.scheduledHoursOn(ctx, d)
			if err == nil {
				var ref time.Time
				ref, err = gtfsServiceDayRef(d.Format("20060102"))
				for _, h := range hs {
					from := ref.Add(time.Duration(h) * time.Hour)
					if err == nil && from.Add(time.Hour).After(start) && !from.After(now) {
						seen[from.In(madrid).Hour()] = true
					}
				}
			}
			if err != nil {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		list := []int{}
		for h := 0; h < 24; h++ {
			if seen[h] {
				list = append(list, h)
			}
		}
		out[op.ID] = list
	}
	return out
}
