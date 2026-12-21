package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// railTestFeed: line L6 with a short and a long trip in direction 0 (the
// long one has a shape), one trip in direction 1 without a shape.
func railTestFeed() map[string]string {
	return map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"FGC,FGC,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
			"RL6,FGC,L6,Sarrià   -   Pl. Catalunya,1,7C7CBF,FFFFFF\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"RL6,S,short,Gràcia,0,\n" +
			"RL6,S,long,Pl. Catalunya,0,SH\n" +
			"RL6,S,back,,1,\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"A,Sarrià,41.40,2.12,0,\n" +
			"B,Gràcia,41.39,2.15,0,\n" +
			"C,Pl. Catalunya,41.38,2.17,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"short,08:00:00,08:00:00,A,1\nshort,08:05:00,08:05:00,B,2\n" +
			"long,09:00:00,09:00:00,A,1\nlong,09:05:00,09:05:00,B,2\nlong,09:09:00,09:09:00,C,3\n" +
			"back,10:00:00,10:00:00,C,1\nback,10:09:00,10:09:00,A,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"S,1,1,1,1,1,1,1,20260101,20271231\n",
		"shapes.txt": "shape_id,shape_pt_sequence,shape_pt_lat,shape_pt_lon\n" +
			"SH,1,41.40,2.12\nSH,2,41.395,2.135\nSH,3,41.39,2.15\nSH,4,41.38,2.17\n",
	}
}

func openRailTestTimetable(t *testing.T) *rtTimetable {
	t.Helper()
	dir := t.TempDir()
	zipPath, out := filepath.Join(dir, "fgc.zip"), filepath.Join(dir, "fgc.db")
	writeTestZip(t, zipPath, railTestFeed())
	if code := runGtfsImport([]string{"fgc", zipPath, out}); code != 0 {
		t.Fatalf("import exit %d", code)
	}
	tt, err := openRtTimetable(out)
	if err != nil || tt == nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = tt.db.Close() })
	return tt
}

func TestLineProfiles(t *testing.T) {
	tt := openRailTestTimetable(t)
	ctx := context.Background()
	profs, err := tt.lineProfiles(ctx)
	if err != nil || len(profs) != 1 || profs[0].Code != "L6" || len(profs[0].Directions) != 2 {
		t.Fatalf("profiles: %+v %v", profs, err)
	}
	d0, d1 := profs[0].Directions[0], profs[0].Directions[1]
	if len(d0.Stops) != 3 || d0.Stops[2].Name != "Pl. Catalunya" || d0.Headsign != "Pl. Catalunya" || d0.Trips != 2 {
		t.Errorf("direction 0 should be the longest trip: %+v", d0)
	}
	if d0.GeometryFromStops || len(d0.Geometry) != 4 {
		t.Errorf("direction 0 should use the shape: %+v", d0.Geometry)
	}
	if !d1.GeometryFromStops || len(d1.Geometry) != 2 || d1.Headsign != "Sarrià" {
		t.Errorf("direction 1: stop geometry and headsign from the last stop: %+v", d1)
	}
	if got := tt.tripDirection(ctx, "back"); got != 1 {
		t.Errorf("tripDirection(back) = %d", got)
	}
	if got := tt.tripDirection(ctx, "nope"); got != -1 {
		t.Errorf("tripDirection(unknown) = %d", got)
	}
}

func storeRailTestCatalog(t *testing.T) {
	t.Helper()
	tt := openRailTestTimetable(t)
	ctx := context.Background()
	routes, err := tt.catalogRoutes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	profs, err := tt.lineProfiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	op := &rtCatalogOp{AgencyID: "fgc", Mode: "rail", Lines: routes, Profiles: map[string]*rtLineProfile{}}
	for i := range profs {
		op.Profiles[profs[i].Code] = &profs[i]
	}
	rtCatalog.Store("fgc", op)
	t.Cleanup(func() { rtCatalog.Delete("fgc") })
}

func TestRailLineRef(t *testing.T) {
	storeRailTestCatalog(t)
	for in, want := range map[any]string{"fgc:L6": "L6", "FGC:l6": "L6", "fgc:L7": "", "L6": "", "6": "", "mataro:6": "", "fgc:": "", ":L6": "", 6.0: ""} {
		_, _, code, ok := railLineRef(in)
		if code != want || ok != (want != "") {
			t.Errorf("railLineRef(%v) = %q %v, want %q", in, code, ok, want)
		}
	}
}

func TestRailLineDetails(t *testing.T) {
	storeRailTestCatalog(t)
	info, op, code, ok := railLineRef("fgc:L6")
	if !ok {
		t.Fatal("not resolved")
	}
	now := time.Unix(1_800_000_000, 0)
	snap := &rtSnapshot{AgencyID: "fgc", FetchedAt: now, Vehicles: []rtVehicle{
		{TripID: "long", LineCode: "L6", DirectionID: 0, Lat: 41.39, Lon: 2.15, StopName: "Gràcia", ObservedAt: now.Unix() - 10, DelaySec: i32(120), HasDelayFromTripUpdate: true, DelayComputed: true},
		{TripID: "back", LineCode: "L6", DirectionID: 1, Lat: 41.385, Lon: 2.16, ObservedAt: now.Unix() - 15},
		{TripID: "old", LineCode: "L6", DirectionID: 0, Lat: 41.4, Lon: 2.12, ObservedAt: now.Unix() - 900},
		{TripID: "nodir", LineCode: "L6", DirectionID: -1, Lat: 41.39, Lon: 2.14, ObservedAt: now.Unix() - 5},
		{TripID: "other", LineCode: "S1", DirectionID: 0, Lat: 41.5, Lon: 2.0, ObservedAt: now.Unix() - 5},
	}}
	feeds := []trainFeed{{info: info, snap: snap}}

	d := railLineDetails(info, op, code, "0", feeds, now)
	for k, v := range map[string]any{
		"lineId": "fgc:L6", "code": "L6", "name": "Sarrià - Pl. Catalunya", "color": "#7C7CBF", "agencyId": "fgc",
		"direction": "0", "directionName": "Cap a Pl. Catalunya", "totalStops": 3.0, "geometrySource": "gtfs_shape",
		"geometryEstimated": false, "secondaryCoords": nil,
	} {
		if got := d.Get(k); got != v {
			t.Errorf("%s = %v, want %v", k, got, v)
		}
	}
	buses := d.Get("activeBuses").([]any)
	if len(buses) != 1 {
		t.Fatalf("direction 0 trains: %s", string(toJSON(buses)))
	}
	b := buses[0].(*Obj)
	if b.Get("tripId") != "long" || b.Get("direction") != "0" || b.Get("destination") != "Pl. Catalunya" ||
		b.Get("delayMinutes") != 2.0 || b.Get("delaySource") != "timetable" || b.Get("isRealTime") != true || b.Get("lineId") != "fgc:L6" {
		t.Errorf("train: %s", string(toJSON(b)))
	}
	if rd := d.Get("railData").(*Obj); rd.Get("staleTrains") != 1.0 || rd.Get("profileAvailable") != true {
		t.Errorf("railData: %s", string(toJSON(rd)))
	}
	stop := d.Get("stops").([]any)[0].(*Obj)
	if stop.Get("id") != "A" || stop.Get("lat") != 41.40 || stop.Get("seq") != 1.0 {
		t.Errorf("stop: %s", string(toJSON(stop)))
	}
	if !d.IsUndef("polyline") {
		t.Errorf("single-direction response must not include polyline, got %v", d.Get("polyline"))
	}
	if got := d.Get("allDirections").([]any); len(got) != 0 {
		t.Errorf("single-direction allDirections = %d, want 0", len(got))
	}
	if coords, ok := d.Get("coords").([][2]float64); !ok || len(coords) != 4 {
		t.Errorf("single-direction coords = %T (%v), want [][2]float64 len 4", d.Get("coords"), d.Get("coords"))
	}
	if raw := string(toJSON(d)); strings.Contains(raw, `"polyline"`) {
		t.Errorf("single-direction JSON must not contain polyline key: %s", raw)
	}

	both := railLineDetails(info, op, code, "both", feeds, now)
	if both.Get("direction") != "both" || both.Get("geometrySource") != "gtfs_stops" || both.Get("geometryEstimated") != true {
		t.Errorf("both: %v %v %v", both.Get("direction"), both.Get("geometrySource"), both.Get("geometryEstimated"))
	}
	if n := len(both.Get("activeBuses").([]any)); n != 3 { // long, back, nodir (not old: stale; not other: S1)
		t.Errorf("both trains: %d", n)
	}
	allDirs := both.Get("allDirections").([]any)
	if len(allDirs) != 2 {
		t.Fatalf("allDirections: %d", len(allDirs))
	}
	if !both.IsUndef("polyline") {
		t.Errorf("direction=both response must not include polyline")
	}
	if both.Get("secondaryStops") != nil {
		t.Errorf("direction=both secondaryStops = %v, want nil when allDirections has 2 entries", both.Get("secondaryStops"))
	}
	if secCoords, ok := both.Get("secondaryCoords").([][2]float64); !ok || len(secCoords) != 2 {
		t.Errorf("direction=both secondaryCoords = %T (%v), want [][2]float64 len 2", both.Get("secondaryCoords"), both.Get("secondaryCoords"))
	}
	for i, wantStops := range []int{3, 2} {
		dirObj := allDirs[i].(*Obj)
		if !dirObj.IsUndef("polyline") {
			t.Errorf("allDirections[%d] must not include polyline", i)
		}
		if gotStops := dirObj.Get("stops").([]any); len(gotStops) != wantStops {
			t.Errorf("allDirections[%d].stops = %d, want %d", i, len(gotStops), wantStops)
		}
	}
	if raw := string(toJSON(both)); strings.Contains(raw, `"polyline"`) {
		t.Errorf("direction=both JSON must not contain polyline key: %s", raw)
	}

	// An unknown direction falls back to the first one; no feeds is no trains.
	d9 := railLineDetails(info, op, code, "9", nil, now)
	if d9.Get("direction") != "0" || len(d9.Get("activeBuses").([]any)) != 0 || d9.Get("railData").(*Obj).Get("liveFeed") != false {
		t.Errorf("fallback: %v", string(toJSON(d9)))
	}

	// Edge cases: zero directions and nil geometry must serialize coords as [] (not null),
	// and a single-direction line requested as direction=both must return secondaryCoords: null
	// while keeping stops populated.
	emptyOp := &rtCatalogOp{
		AgencyID: "fgc",
		Mode:     "rail",
		Lines:    []rtRoute{{Code: "EMPTY", Name: "Empty"}},
		Profiles: map[string]*rtLineProfile{"EMPTY": {Code: "EMPTY"}},
	}
	emptyRes := railLineDetails(info, emptyOp, "EMPTY", "0", nil, now)
	var emptyParsed map[string]any
	if err := json.Unmarshal(toJSON(emptyRes), &emptyParsed); err != nil {
		t.Fatalf("unmarshal empty line: %v", err)
	}
	if coords, ok := emptyParsed["coords"].([]any); !ok || len(coords) != 0 {
		t.Errorf("zero-direction coords = %#v, want empty array []", emptyParsed["coords"])
	}

	singleNilGeomOp := &rtCatalogOp{
		AgencyID: "fgc",
		Mode:     "rail",
		Lines:    []rtRoute{{Code: "ONE", Name: "One Dir"}},
		Profiles: map[string]*rtLineProfile{
			"ONE": {
				Code: "ONE",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Dest",
					Stops:       []rtLineStop{{ID: "S1", Name: "Stop 1", Lat: 41.4, Lon: 2.1}},
					Geometry:    nil,
				}},
			},
		},
	}
	oneBoth := railLineDetails(info, singleNilGeomOp, "ONE", "both", nil, now)
	var oneBothParsed map[string]any
	if err := json.Unmarshal(toJSON(oneBoth), &oneBothParsed); err != nil {
		t.Fatalf("unmarshal single-dir both: %v", err)
	}
	if coords, ok := oneBothParsed["coords"].([]any); !ok || len(coords) != 0 {
		t.Errorf("nil-geometry coords = %#v, want empty array []", oneBothParsed["coords"])
	}
	if oneBothParsed["secondaryCoords"] != nil {
		t.Errorf("single-direction direction=both secondaryCoords = %#v, want nil", oneBothParsed["secondaryCoords"])
	}
	if stopsArr, ok := oneBothParsed["stops"].([]any); !ok || len(stopsArr) != 1 {
		t.Errorf("single-direction direction=both stops = %#v, want 1 stop", oneBothParsed["stops"])
	}
}

func TestWriteJSONCoordPairs(t *testing.T) {
	var nilCoords [][2]float64
	if got := string(toJSON(nilCoords)); got != "[]" {
		t.Errorf("nil [][2]float64 = %q, want []", got)
	}
	if got := string(toJSON([][2]float64{})); got != "[]" {
		t.Errorf("empty [][2]float64 = %q, want []", got)
	}
	coords := [][2]float64{{41.4, 2.12}, {41.38, 2.17}}
	if got := string(toJSON(coords)); got != "[[41.4,2.12],[41.38,2.17]]" {
		t.Errorf("coords = %q, want [[41.4,2.12],[41.38,2.17]]", got)
	}
	nanCoords := [][2]float64{{math.NaN(), math.Inf(1)}}
	if got := string(toJSON(nanCoords)); got != "[[null,null]]" {
		t.Errorf("nanCoords = %q, want [[null,null]]", got)
	}
}

func TestHRailLineLockFreeResponse(t *testing.T) {
	storeRailTestCatalog(t)
	w := &World{}
	s := &Server{w: w}
	req := httptest.NewRequest(http.MethodGet, "/api/line/fgc:L6?direction=both", nil)
	q := &xreq{
		r:      req,
		method: http.MethodGet,
		params: O("lineId", "fgc:L6"),
		query:  O("direction", "both"),
	}
	rec := httptest.NewRecorder()
	res := newXres(rec, q)

	// Simulate the Express router holding w.mu while invoking the handler.
	w.mu.Lock()
	handled := s.hRailLine(q, res, "line")
	w.mu.Unlock()

	if !handled {
		t.Fatal("hRailLine returned false for fgc:L6")
	}
	if ct := res.h.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json...", ct)
	}
	var payload struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	if err := json.Unmarshal(res.body, &payload); err != nil {
		t.Fatalf("invalid JSON response: %v (%s)", err, string(res.body))
	}
	if !payload.Success {
		t.Errorf("success = false")
	}
	if _, hasPolyline := payload.Data["polyline"]; hasPolyline {
		t.Errorf("response data must not contain polyline")
	}
	if _, hasAlerts := payload.Data["railAlerts"]; !hasAlerts {
		t.Errorf("response data missing railAlerts")
	}
	if coords, ok := payload.Data["coords"].([]any); !ok || len(coords) != 4 {
		t.Errorf("coords = %#v, want 4 points", payload.Data["coords"])
	}
}

func TestRailDelayLabel(t *testing.T) {
	cases := []struct {
		mins      any
		discarded bool
		status    string
		label     string
	}{
		{nil, false, "unknown", "Sense dada de retard"},
		{3.0, true, "unknown", "Previsió no fiable"},
		{0.0, false, "on_time", "A l'hora"},
		{4.0, false, "on_time", "+4 min"},
		{-1.0, false, "on_time", "−1 min"},
		{6.0, false, "delayed", "+6 min"},
		{-3.0, false, "early", "−3 min"},
	}
	for _, c := range cases {
		if st, lb := railDelayLabel(c.mins, c.discarded); st != c.status || lb != c.label {
			t.Errorf("%v/%v -> %q %q, want %q %q", c.mins, c.discarded, st, lb, c.status, c.label)
		}
	}
}

func openRailTestTimetableWith(t *testing.T, feed map[string]string) *rtTimetable {
	t.Helper()
	dir := t.TempDir()
	zipPath, out := filepath.Join(dir, "fgc.zip"), filepath.Join(dir, "fgc.db")
	writeTestZip(t, zipPath, feed)
	if code := runGtfsImport([]string{"fgc", zipPath, out}); code != 0 {
		t.Fatalf("import exit %d", code)
	}
	tt, err := openRtTimetable(out)
	if err != nil || tt == nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = tt.db.Close() })
	return tt
}

func TestRailDepartures(t *testing.T) {
	feed := railTestFeed()
	feed["trips.txt"] += "RL6,S,late,Pl. Catalunya,0,\nRL6,X,holiday,Pl. Catalunya,0,\n"
	feed["stop_times.txt"] += "late,24:30:00,24:30:00,A,1\nlate,24:40:00,24:40:00,B,2\n" +
		"holiday,09:30:00,09:30:00,A,1\nholiday,09:40:00,09:40:00,B,2\n"
	// Service X runs every day but is removed on Monday 2026-11-23.
	feed["calendar.txt"] += "X,1,1,1,1,1,1,1,20260101,20271231\n"
	feed["calendar_dates.txt"] = "service_id,date,exception_type\nX,20261123,2\n"
	tt := openRailTestTimetableWith(t, feed)
	ctx := context.Background()
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, madrid)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	// The timetable lists departures from railDepLookbackSec ago (for late
	// trains; the response drops those whose expected time has passed), so
	// only those from the asked time on are compared here.
	var since int64
	ids := func(d []railDeparture) []string {
		out := []string{}
		for _, x := range d {
			if x.DepartUnix < since {
				continue
			}
			out = append(out, x.TripID+"@"+time.Unix(x.DepartUnix, 0).In(madrid).Format("15:04"))
		}
		return out
	}

	// Monday 08:50: "long" at 09:00 (the removed "holiday" is not listed;
	// "short" left at 08:00; "back" ends at A, which is not a departure).
	since = at("2026-11-23 08:50").Unix()
	d, err := tt.departures(ctx, "L6", "A", -1, at("2026-11-23 08:50"))
	if got := ids(d); err != nil || len(got) != 1 || got[0] != "long@09:00" {
		t.Errorf("monday: %v %v", ids(d), err)
	}
	// Tuesday the holiday service runs again.
	since = at("2026-11-24 08:50").Unix()
	d, _ = tt.departures(ctx, "L6", "A", -1, at("2026-11-24 08:50"))
	if got := ids(d); len(got) != 2 || got[0] != "long@09:00" || got[1] != "holiday@09:30" {
		t.Errorf("tuesday: %v", got)
	}
	// Tuesday 00:20: Monday's 24:30 trip, found on the previous service day.
	since = at("2026-11-24 00:20").Unix()
	d, _ = tt.departures(ctx, "L6", "A", -1, at("2026-11-24 00:20"))
	if got := ids(d); len(got) != 1 || got[0] != "late@00:30" {
		t.Errorf("after midnight: %v", got)
	}
	// Direction filter, and "back" leaving C in direction 1.
	if d, _ = tt.departures(ctx, "L6", "A", 1, at("2026-11-23 08:50")); len(d) != 0 {
		t.Errorf("direction 1 at A: %v", ids(d))
	}
	if d, _ = tt.departures(ctx, "L6", "C", 1, at("2026-11-23 09:55")); len(d) != 1 || d[0].TripID != "back" || d[0].DirectionID != 1 {
		t.Errorf("back at C: %v", ids(d))
	}
}

func TestRailDeparturesResponse(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	sched := []any{
		O("tripId", "live", "headsign", "Pl. Catalunya", "directionId", 0.0, "departUnix", float64(now.Unix()+300)),
		O("tripId", "plain", "headsign", "Pl. Catalunya", "directionId", 0.0, "departUnix", float64(now.Unix()+600)),
		O("tripId", "gone", "headsign", "Pl. Catalunya", "directionId", 0.0, "departUnix", float64(now.Unix()-600)),
		O("tripId", "weird", "headsign", "", "directionId", 1.0, "departUnix", float64(now.Unix()+900)),
		// In the trip updates with a delay of 0, but no train running yet.
		O("tripId", "notStarted", "headsign", "Pl. Catalunya", "directionId", 0.0, "departUnix", float64(now.Unix()+5400)),
	}
	snap := &rtSnapshot{
		FeedTimestamp:     uint64(now.Unix()),
		TripsFetchedAt:    now,
		TripFeedTimestamp: uint64(now.Unix()),
		Vehicles:          []rtVehicle{{TripID: "live"}, {TripID: "gone"}, {TripID: "weird"}},
		TripDelays:        map[string]int32{"live": 120, "gone": 60, "weird": -40 * 60, "notStarted": 0},
		ComputedTrips:     map[string]bool{"live": true},
	}
	o := railDeparturesResponse(reportOperators[1], rtLineStop{ID: "A", Name: "Sarrià", Lat: 41.4, Lon: 2.12}, sched, snap, nil, nil, now)
	deps := o.Get("departures").([]any)
	if ns := deps[len(deps)-1].(*Obj); ns.Get("tripId") != "notStarted" || ns.Get("isRealTime") != false || ns.Get("delayMins") != nil || ns.Get("delayStatus") != "scheduled" {
		t.Errorf("a trip with no train running is timetable only: %s", string(toJSON(ns)))
	}
	deps = deps[:len(deps)-1]
	if len(deps) != 3 {
		t.Fatalf("departures: %s", string(toJSON(o)))
	}
	live, plain, weird := deps[0].(*Obj), deps[1].(*Obj), deps[2].(*Obj)
	if live.Get("isRealTime") != true || live.Get("delayMins") != 2.0 || live.Get("minutesAway") != 7.0 || live.Get("delaySource") != "timetable" || live.Get("delayBadgeText") != "+2 min" {
		t.Errorf("live: %s", string(toJSON(live)))
	}
	if plain.Get("isRealTime") != false || plain.Get("isTheoretical") != true || plain.Get("delayMins") != nil || plain.Get("delayBadgeText") != "Horari" || plain.Get("delayStatus") != "scheduled" {
		t.Errorf("timetable only: %s", string(toJSON(plain)))
	}
	if weird.Get("delayDiscarded") != true || weird.Get("delayBadgeText") != "Previsió no fiable" || weird.Get("destination") != nil || weird.Get("direction") != "1" {
		t.Errorf("discarded: %s", string(toJSON(weird)))
	}
	if stop := o.Get("stop").(*Obj); stop.Get("name") != "Sarrià" {
		t.Errorf("stop: %s", string(toJSON(stop)))
	}
}

// TestRailDeparturesCancelled: a trip the operator cancelled is listed as
// cancelled, not live and not timetable.
func TestRailDeparturesCancelled(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	sched := []any{
		O("tripId", "gone", "headsign", "Pl. Catalunya", "directionId", 0.0, "departUnix", float64(now.Unix()+600)),
		O("tripId", "past_cancelled", "headsign", "Pl. Catalunya", "directionId", 0.0, "departUnix", float64(now.Unix()-60)),
	}
	snap := &rtSnapshot{
		Vehicles:   []rtVehicle{{TripID: "gone"}, {TripID: "past_cancelled"}},
		TripDelays: map[string]int32{"gone": 120, "past_cancelled": 180},
		Canceled:   map[string]bool{"gone": true, "past_cancelled": true},
	}
	o := railDeparturesResponse(reportOperators[1], rtLineStop{ID: "A", Name: "Sarrià"}, sched, snap, nil, nil, now)
	deps := o.Get("departures").([]any)
	if len(deps) != 1 {
		t.Fatalf("expected 1 cancelled departure (past scheduled one dropped), got %d: %s", len(deps), string(toJSON(o)))
	}
	d := deps[0].(*Obj)
	if d.Get("isCancelled") != true || d.Get("delayStatus") != "cancelled" || d.Get("isRealTime") != false || d.Get("delayMins") != nil || d.Get("isTheoretical") != false || d.Get("minutesAway") != 10.0 {
		t.Errorf("cancelled: %s", string(toJSON(d)))
	}
}

// TestRailDeparturesPlatform: the timetable's platform, replaced by the one
// the live trip update names (marked changed); none when the operator
// gives none.
func TestRailDeparturesPlatform(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	sched := []any{
		O("tripId", "same", "headsign", "X", "directionId", 0.0, "departUnix", float64(now.Unix()+300), "stopId", "GR1", "platform", "1"),
		O("tripId", "moved", "headsign", "X", "directionId", 0.0, "departUnix", float64(now.Unix()+600), "stopId", "GR1", "platform", "1"),
		O("tripId", "plain", "headsign", "X", "directionId", 0.0, "departUnix", float64(now.Unix()+900), "stopId", "GR2", "platform", "2"),
		O("tripId", "renfe", "headsign", "X", "directionId", 0.0, "departUnix", float64(now.Unix()+1200), "stopId", "79500", "platform", ""),
	}
	// Other stations' stops come first: they must not be taken for a platform here.
	snap := &rtSnapshot{TripStops: map[string][]string{"same": {"SR1", "GR1", "PC1"}, "moved": {"SR2", "GR3"}, "plain": {"PC2"}}}
	platforms := O("GR1", "1", "GR2", "2", "GR3", "3")
	deps := railDeparturesResponse(reportOperators[1], rtLineStop{ID: "GR1", Name: "Gràcia"}, sched, snap, platforms, nil, now).Get("departures").([]any)
	get := func(i int, k string) any { return deps[i].(*Obj).Get(k) }
	if get(0, "platform") != "1" || get(0, "platformSource") != "live" || get(0, "platformChanged") != false {
		t.Errorf("confirmed: %s", toJSON(deps[0]))
	}
	if get(1, "platform") != "3" || get(1, "platformChanged") != true || get(1, "scheduledPlatform") != "1" {
		t.Errorf("moved: %s", toJSON(deps[1]))
	}
	if get(2, "platform") != "2" || get(2, "platformSource") != "timetable" {
		t.Errorf("timetable: %s", toJSON(deps[2]))
	}
	if get(3, "platform") != nil || get(3, "platformSource") != nil {
		t.Errorf("no platform: %s", toJSON(deps[3]))
	}
}

// TestRenfeLabelPlatform: Renfe's "-PLATF.(n)" label suffix is the platform
// at the station the train is approaching, nowhere else.
func TestRenfeLabelPlatform(t *testing.T) {
	if l, p := labelPlatform("R2S-25547-PLATF.(11)"); l != "R2S-25547" || p != "11" {
		t.Errorf("parsed %q %q", l, p)
	}
	if l, p := labelPlatform("R4-77558"); l != "R4-77558" || p != "" {
		t.Errorf("plain %q %q", l, p)
	}
	now := time.Unix(1_800_000_000, 0)
	sched := []any{
		O("tripId", "t1", "headsign", "X", "directionId", 0.0, "departUnix", float64(now.Unix()+300), "stopId", "71801", "platform", ""),
		O("tripId", "t2", "headsign", "X", "directionId", 0.0, "departUnix", float64(now.Unix()+600), "stopId", "71801", "platform", ""),
	}
	snap := &rtSnapshot{Vehicles: []rtVehicle{
		{TripID: "t1", StopID: "71801", Label: "R2S-25547-PLATF.(11)"}, // approaching Sants
		{TripID: "t2", StopID: "71802", Label: "R2S-25549-PLATF.(3)"},  // approaching another station
	}}
	deps := railDeparturesResponse(reportOperators[0], rtLineStop{ID: "71801", Name: "Barcelona-Sants"}, sched, snap, nil, nil, now).Get("departures").([]any)
	if p := deps[0].(*Obj); p.Get("platform") != "11" || p.Get("platformSource") != "live" {
		t.Errorf("approaching here: %s", toJSON(p))
	}
	if p := deps[1].(*Obj); p.Get("platform") != nil {
		t.Errorf("platform of another station leaked: %s", toJSON(p))
	}
}

// TestRailDeparturesLateTrain: a train scheduled before now but running
// late is still on the board, in its expected order; one with no live delay
// whose time has passed is not.
func TestRailDeparturesLateTrain(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	sched := []any{
		O("tripId", "late", "headsign", "X", "directionId", 0.0, "departUnix", float64(now.Unix()-300)), // 5 min ago, 12 late
		O("tripId", "gone", "headsign", "X", "directionId", 0.0, "departUnix", float64(now.Unix()-120)), // 2 min ago, no data
		O("tripId", "next", "headsign", "X", "directionId", 0.0, "departUnix", float64(now.Unix()+180)), // in 3 min
	}
	snap := &rtSnapshot{
		FeedTimestamp:     uint64(now.Unix()),
		TripsFetchedAt:    now,
		TripFeedTimestamp: uint64(now.Unix()),
		Vehicles:          []rtVehicle{{TripID: "late"}},
		TripDelays:        map[string]int32{"late": 720},
	}
	deps := railDeparturesResponse(reportOperators[0], rtLineStop{ID: "A"}, sched, snap, nil, nil, now).Get("departures").([]any)
	if len(deps) != 2 || deps[0].(*Obj).Get("tripId") != "next" || deps[1].(*Obj).Get("tripId") != "late" {
		t.Fatalf("board: %s", toJSON(deps))
	}
}

func invokeRailLineHandler(t *testing.T, s *Server, lineID, kind string, params, query *Obj) (bool, *xres, map[string]any) {
	t.Helper()
	if params == nil {
		params = O()
	}
	params.Set("lineId", lineID)
	if query == nil {
		query = O()
	}
	req := httptest.NewRequest(http.MethodGet, "/api/line/"+lineID, nil)
	q := &xreq{
		r:      req,
		method: http.MethodGet,
		params: params,
		query:  query,
	}
	rec := httptest.NewRecorder()
	res := newXres(rec, q)
	if s.w != nil {
		s.w.mu.Lock()
	}
	handled := s.hRailLine(q, res, kind)
	if s.w != nil {
		s.w.mu.Unlock()
	}
	if !handled {
		return false, res, nil
	}
	var payload map[string]any
	if err := json.Unmarshal(res.body, &payload); err != nil {
		t.Fatalf("invalid JSON response for %s/%s: %v (%s)", lineID, kind, err, string(res.body))
	}
	return true, res, payload
}

func TestHRailLineHandlers(t *testing.T) {
	storeRailTestCatalog(t)

	// Register AMB and Moventis synthetic lines in rtCatalog for stats branches.
	rtCatalog.Store(ambAgencyID, &rtCatalogOp{
		AgencyID: ambAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "H10", Name: "AMB H10"}},
		Profiles: map[string]*rtLineProfile{"H10": {Code: "H10"}},
	})
	rtCatalog.Store(movAgencyID, &rtCatalogOp{
		AgencyID: movAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "C-10", Name: "Casas C-10"}},
		Profiles: map[string]*rtLineProfile{"C-10": {Code: "C-10"}},
	})
	prevMov := movLive.Load()
	liveDelaysLive.mu.Lock()
	prevAmbBucket := liveDelaysLive.byAgency[ambAgencyID]
	liveDelaysLive.byAgency[ambAgencyID] = &liveDelayBucket{lastSeen: map[string]int64{}}
	liveDelaysLive.mu.Unlock()
	t.Cleanup(func() {
		rtCatalog.Delete(ambAgencyID)
		rtCatalog.Delete(movAgencyID)
		movLive.Store(prevMov)
		liveDelaysLive.mu.Lock()
		if prevAmbBucket == nil {
			delete(liveDelaysLive.byAgency, ambAgencyID)
		} else {
			liveDelaysLive.byAgency[ambAgencyID] = prevAmbBucket
		}
		liveDelaysLive.mu.Unlock()
	})

	now := time.Now()
	liveDelaysLive.record(ambAgencyID, "H10", "Parada Test", "trip-amb-1", 120, now)

	movTracker := &movDelayTracker{
		byKey: map[[3]int64]movDelayObs{
			{10, 100, now.Unix()}: {
				LineID:     10,
				LineCode:   "C-10",
				StopID:     100,
				SchedUnix:  now.Unix(),
				ObservedAt: now.Unix(),
				EtaSec:     120,
				DelaySec:   60,
				Source:     "gencat_gtfs",
			},
		},
	}
	movLive.Store(&movPoller{delays: movTracker})

	w := &World{}
	s := &Server{
		w: w,
		historyQueryFn: func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
			if op == "getRailLineStats" {
				return O("visits", 12.0, "onTimePct", 91.5), nil
			}
			return O("departures", []any{}), nil
		},
	}

	// Unknown line returns false.
	if handled, _, _ := invokeRailLineHandler(t, s, "unknown:X99", "line", nil, nil); handled {
		t.Fatal("expected handled=false for unknown line")
	}

	// stats: live-delay operator (AMB).
	handled, res, payload := invokeRailLineHandler(t, s, ambAgencyID+":H10", "stats", nil, nil)
	if !handled || res.status != 200 || payload["success"] != true || payload["stats"] == nil {
		t.Fatalf("amb stats = %v %d %#v", handled, res.status, payload)
	}

	// stats: Moventis delay tracker.
	handled, res, payload = invokeRailLineHandler(t, s, movAgencyID+":C-10", "stats", nil, nil)
	if !handled || res.status != 200 || payload["success"] != true || payload["stats"] == nil {
		t.Fatalf("moventis stats = %v %d %#v", handled, res.status, payload)
	}

	// stats: rail operator via historyQueryFn.
	handled, res, payload = invokeRailLineHandler(t, s, "fgc:L6", "stats", nil, nil)
	if !handled || res.status != 200 || payload["success"] != true {
		t.Fatalf("fgc stats = %v %d %#v", handled, res.status, payload)
	}
	statsObj, ok := payload["stats"].(map[string]any)
	if !ok || statsObj["visits"] != 12.0 {
		t.Fatalf("fgc stats payload = %#v", payload["stats"])
	}

	// stats: historyQueryFn error falls back to stats=null while staying success=true.
	sErr := &Server{
		w: w,
		historyQueryFn: func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
			return nil, errors.New("history unavailable")
		},
	}
	handled, res, payload = invokeRailLineHandler(t, sErr, "fgc:L6", "stats", nil, nil)
	if !handled || res.status != 200 || payload["success"] != true || payload["stats"] != nil {
		t.Fatalf("fgc stats error fallback = %v %d %#v", handled, res.status, payload)
	}

	// departures: delegates to railDepartures (unknown stop -> 404).
	handled, res, payload = invokeRailLineHandler(t, s, "fgc:L6", "departures", O("stopId", "NOPE"), nil)
	if !handled || res.status != 404 || payload["success"] != false {
		t.Fatalf("departures unknown stop = %v %d %#v", handled, res.status, payload)
	}

	// eta: returns 404 with success=false matching vehicles.
	handled, res, payload = invokeRailLineHandler(t, s, "fgc:L6", "eta", nil, nil)
	if !handled || res.status != 404 || payload["success"] != false || payload["error"] != "Not available for rail lines yet" {
		t.Fatalf("eta = %v %d %#v", handled, res.status, payload)
	}

	// vehicles (default): returns 404.
	handled, res, payload = invokeRailLineHandler(t, s, "fgc:L6", "vehicles", nil, nil)
	if !handled || res.status != 404 || payload["success"] != false || payload["error"] != "Not available for rail lines yet" {
		t.Fatalf("vehicles = %v %d %#v", handled, res.status, payload)
	}
}

func TestRailDeparturesHandlerAndOperators(t *testing.T) {
	storeRailTestCatalog(t)

	prevPollers := rtLivePollers.Load()
	prevRidership := fgcRidershipLive.Load()
	prevTmb := tmbMetroLive.Load()
	prevMov := movLive.Load()
	prevSag := sagalesLive.Load()
	t.Cleanup(func() {
		rtLivePollers.Store(prevPollers)
		fgcRidershipLive.Store(prevRidership)
		tmbMetroLive.Store(prevTmb)
		movLive.Store(prevMov)
		sagalesLive.Store(prevSag)
		for _, id := range []string{tmbAgencyID, movAgencyID, sagalesAgencyID, gironaAgencyID, movLleidaAgencyID, movSarfaAgencyID, reusAgencyID} {
			rtCatalog.Delete(id)
		}
		gironaCache.mu.Lock()
		delete(gironaCache.entries, "1|anada|100")
		gironaCache.mu.Unlock()
		lleidaStopCache.mu.Lock()
		delete(lleidaStopCache.entries, "LL1")
		lleidaStopCache.mu.Unlock()
		movNapStopCache.mu.Lock()
		delete(movNapStopCache.entries, "SF1")
		movNapStopCache.mu.Unlock()
		reusStopCache.mu.Lock()
		delete(reusStopCache.entries, "L10|100")
		reusStopCache.mu.Unlock()
	})

	now := time.Now()
	w := &World{}

	// 1. Newest snapshot selection from liveLineFeeds + FGC ridership enrichment.
	pOld := &rtPoller{src: rtSource{AgencyID: "fgc"}}
	pOld.snap.Store(&rtSnapshot{
		AgencyID:          "fgc",
		FetchedAt:         now.Add(-2 * time.Minute),
		FeedTimestamp:     uint64(now.Add(-2 * time.Minute).Unix()),
		TripsFetchedAt:    now.Add(-2 * time.Minute),
		TripFeedTimestamp: uint64(now.Add(-2 * time.Minute).Unix()),
		Vehicles:          []rtVehicle{{TripID: "t1"}},
		TripDelays:        map[string]int32{"t1": 60}, // +1 min (older snapshot)
	})
	pNew := &rtPoller{src: rtSource{AgencyID: "fgc"}}
	pNew.snap.Store(&rtSnapshot{
		AgencyID:          "fgc",
		FetchedAt:         now,
		FeedTimestamp:     uint64(now.Unix()),
		TripsFetchedAt:    now,
		TripFeedTimestamp: uint64(now.Unix()),
		Vehicles:          []rtVehicle{{TripID: "t1"}},
		TripDelays:        map[string]int32{"t1": 300}, // +5 min (newest snapshot)
	})
	pollers := []*rtPoller{pOld, pNew}
	rtLivePollers.Store(&pollers)

	fgcRidershipLive.Store(&fgcRidershipCache{
		FetchedAt: now,
		ByStation: map[string]fgcRidership{
			foldStationName("Sarrià"): {Station: "Sarrià", Line: "L6", Year: "2024", Total: 1234567},
		},
	})

	sFGC := &Server{
		w: w,
		historyQueryFn: func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
			return O("departures", []any{
				O("tripId", "t1", "headsign", "Pl. Catalunya", "directionId", 0.0, "departUnix", float64(now.Unix()+300)),
			}), nil
		},
	}
	_, res, payload := invokeRailLineHandler(t, sFGC, "fgc:L6", "departures", O("stopId", "A"), O("direction", "0"))
	if res.status != 200 || payload["success"] != true {
		t.Fatalf("fgc departures = %d %#v", res.status, payload)
	}
	data := payload["data"].(map[string]any)
	if data["annualRidership"] != float64(1234567) || data["ridershipYear"] != "2024" {
		t.Errorf("fgc ridership missing: %#v", data)
	}
	deps := data["departures"].([]any)
	if len(deps) != 1 || deps[0].(map[string]any)["delayMins"] != 5.0 {
		t.Errorf("expected newest snapshot delay +5 min, got %#v", deps)
	}

	// 2. historyQueryFn error returns 500 via sendInternalError.
	sHistErr := &Server{
		w: w,
		historyQueryFn: func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
			return nil, errors.New("worker timeout")
		},
	}
	_, res, payload = invokeRailLineHandler(t, sHistErr, "fgc:L6", "departures", O("stopId", "A"), nil)
	if res.status != 500 || payload["success"] != false {
		t.Fatalf("history error = %d %#v", res.status, payload)
	}

	// Helper to register single-stop catalog operator for dispatch tests.
	regSingleOp := func(agencyID, mode, code string, routeIDs []string, stop rtLineStop) {
		rtCatalog.Store(agencyID, &rtCatalogOp{
			AgencyID: agencyID,
			Mode:     mode,
			Lines:    []rtRoute{{Code: code, Name: code + " Test", RouteIDs: routeIDs}},
			Profiles: map[string]*rtLineProfile{
				code: {
					Code: code,
					Directions: []rtLineDirection{{
						DirectionID: 0,
						Stops:       []rtLineStop{stop},
					}},
				},
			},
		})
	}

	// 3. Moventis dispatch (offline: movLive == nil).
	movLive.Store(nil)
	regSingleOp(movAgencyID, "bus", "C-10", nil, rtLineStop{ID: "1001", Name: "Parada Mov"})
	_, res, payload = invokeRailLineHandler(t, sFGC, movAgencyID+":C-10", "departures", O("stopId", "1001"), nil)
	if res.status != 200 || payload["success"] != true {
		t.Fatalf("moventis departures = %d %#v", res.status, payload)
	}
	if payload["data"].(map[string]any)["note"] != "not_sampled" {
		t.Errorf("moventis offline note = %#v", payload["data"])
	}

	// 4. Sagalés dispatch (offline: in-memory sagalesLive).
	regSingleOp(sagalesAgencyID, "bus", "e11.1", nil, rtLineStop{ID: "SG1", Name: "Parada Sag"})
	delay60 := int32(60)
	sagalesLive.Store(&sagalesPoller{
		byCode: map[string][]int{"E11.1": {7}},
		lines: map[int]*sagalesLineMeta{
			7: {
				RouteID: 7,
				Code:    "e11.1",
				Dirs: [2]*sagalesDirMeta{
					{DirID: 0, Stops: []sagalesStop{{ID: "SG1", Name: "Parada Sag"}}},
				},
			},
		},
		preds: map[string][]sagalesStopPred{
			"7:SG1": {{
				LineCode:  "e11.1",
				DirID:     0,
				Headsign:  "Barcelona",
				VehicleID: "V7",
				TripID:    "ST1",
				StopID:    "SG1",
				ArriveMs:  now.Add(4 * time.Minute).UnixMilli(),
				DelaySec:  &delay60,
				RealTime:  true,
			}},
		},
	})
	_, res, payload = invokeRailLineHandler(t, sFGC, sagalesAgencyID+":e11.1", "departures", O("stopId", "SG1"), O("direction", "0"))
	if res.status != 200 || payload["success"] != true {
		t.Fatalf("sagales departures = %d %#v", res.status, payload)
	}
	sagDeps := payload["data"].(map[string]any)["departures"].([]any)
	if len(sagDeps) != 1 || sagDeps[0].(map[string]any)["isRealTime"] != true {
		t.Errorf("sagales live departures = %#v", sagDeps)
	}

	// 5. TMB dispatch: live Metro cache hit AND GTFS fallback with TMB attribution.
	regSingleOp(tmbAgencyID, "metro", "L1", nil, rtLineStop{ID: "1.101", Name: "Catalunya"})
	tmbMetroLive.Store(&tmbMetroSnapshot{
		At: now,
		ByLineStation: map[string][]tmbArrival{
			"L1\x00101": {{
				Line:      "L1",
				Dest:      "Fondo",
				Direction: "0",
				ArriveMs:  now.Add(3 * time.Minute).UnixMilli(),
				VehicleID: "M101",
			}},
		},
	})
	historyCalled := false
	sTMB := &Server{
		w: w,
		historyQueryFn: func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
			historyCalled = true
			return O("departures", []any{}), nil
		},
	}
	_, res, payload = invokeRailLineHandler(t, sTMB, tmbAgencyID+":L1", "departures", O("stopId", "1.101"), nil)
	if res.status != 200 || payload["success"] != true || historyCalled {
		t.Fatalf("tmb live hit = %d historyCalled=%v %#v", res.status, historyCalled, payload)
	}
	// TMB fallback when tmbMetroLive is nil -> calls historyQueryFn and attaches attribution + dataUpdatedAt.
	tmbMetroLive.Store(nil)
	_, res, payload = invokeRailLineHandler(t, sTMB, tmbAgencyID+":L1", "departures", O("stopId", "1.101"), nil)
	if res.status != 200 || payload["success"] != true || !historyCalled {
		t.Fatalf("tmb fallback = %d historyCalled=%v %#v", res.status, historyCalled, payload)
	}
	tmbData := payload["data"].(map[string]any)
	if attr, _ := tmbData["attribution"].(string); !strings.Contains(attr, tmbAttributionBase) {
		t.Errorf("tmb attribution = %q", attr)
	}
	if upd, _ := tmbData["dataUpdatedAt"].(string); upd == "" {
		t.Errorf("tmb dataUpdatedAt missing")
	}

	// 6. Girona dispatch: live cache hit (direction=0) and disabled fallback.
	regSingleOp(gironaAgencyID, "bus", "L1", nil, rtLineStop{ID: "100", StopCode: "100", Name: "Girona Centre"})
	t.Setenv("ARRIBO_GIRONA", "1")
	gironaCache.mu.Lock()
	gironaCache.entries["1|anada|100"] = gironaCacheEntry{
		at: now,
		arrivals: []gironaArrival{{
			MinutesAway: 3,
			RealTime:    true,
			Direction:   "0",
		}},
	}
	gironaCache.mu.Unlock()
	historyCalled = false
	_, res, payload = invokeRailLineHandler(t, sTMB, gironaAgencyID+":L1", "departures", O("stopId", "100"), O("direction", "0"))
	if res.status != 200 || payload["success"] != true || historyCalled {
		t.Fatalf("girona cache hit = %d historyCalled=%v %#v", res.status, historyCalled, payload)
	}
	t.Setenv("ARRIBO_GIRONA", "0")
	_, res, payload = invokeRailLineHandler(t, sTMB, gironaAgencyID+":L1", "departures", O("stopId", "100"), O("direction", "0"))
	if res.status != 200 || payload["success"] != true || !historyCalled {
		t.Fatalf("girona disabled fallback = %d historyCalled=%v %#v", res.status, historyCalled, payload)
	}

	// 7. Lleida dispatch: live cache hit and disabled fallback.
	regSingleOp(movLleidaAgencyID, "bus", "1", nil, rtLineStop{ID: "LL1", Name: "Ricard Viñes"})
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
	lleidaStopCache.mu.Lock()
	lleidaStopCache.entries["LL1"] = lleidaStopCacheEntry{
		at: now,
		arrivals: []lleidaArrival{{
			LineCode: "1",
			Headsign: "Interior",
			EtaSec:   240,
			RealTime: true,
		}},
	}
	lleidaStopCache.mu.Unlock()
	historyCalled = false
	_, res, payload = invokeRailLineHandler(t, sTMB, movLleidaAgencyID+":1", "departures", O("stopId", "LL1"), nil)
	if res.status != 200 || payload["success"] != true || historyCalled {
		t.Fatalf("lleida cache hit = %d historyCalled=%v %#v", res.status, historyCalled, payload)
	}

	// 8. Moventis NAP (Sarfa) dispatch: live cache hit and disabled fallback.
	regSingleOp(movSarfaAgencyID, "bus", "5", []string{"555"}, rtLineStop{ID: "SF1", Name: "Palafrugell"})
	movNapStopCache.mu.Lock()
	movNapStopCache.entries["SF1"] = movNapStopCacheEntry{
		at: now,
		arrivals: []movNapArrival{{
			MovLineID: 555,
			Headsign:  "Girona",
			EtaSec:    300,
			RealTime:  true,
		}},
	}
	movNapStopCache.mu.Unlock()
	historyCalled = false
	_, res, payload = invokeRailLineHandler(t, sTMB, movSarfaAgencyID+":5", "departures", O("stopId", "SF1"), nil)
	if res.status != 200 || payload["success"] != true || historyCalled {
		t.Fatalf("movNap cache hit = %d historyCalled=%v %#v", res.status, historyCalled, payload)
	}
	t.Setenv("ARRIBO_MOVENTIS_ALL", "0")
	_, res, payload = invokeRailLineHandler(t, sTMB, movSarfaAgencyID+":5", "departures", O("stopId", "SF1"), nil)
	if res.status != 200 || payload["success"] != true || !historyCalled {
		t.Fatalf("movNap disabled fallback = %d historyCalled=%v %#v", res.status, historyCalled, payload)
	}

	// 9. Reus dispatch: live cache hit and disabled fallback.
	regSingleOp(reusAgencyID, "bus", "L10", nil, rtLineStop{ID: "100", Name: "Plaça Llibertat"})
	t.Setenv("ARRIBO_REUS", "1")
	reusStopCache.mu.Lock()
	reusStopCache.entries["L10|100"] = reusCacheEntry{at: now, mins: 4, live: true}
	reusStopCache.mu.Unlock()
	historyCalled = false
	_, res, payload = invokeRailLineHandler(t, sTMB, reusAgencyID+":L10", "departures", O("stopId", "100"), nil)
	if res.status != 200 || payload["success"] != true || historyCalled {
		t.Fatalf("reus cache hit = %d historyCalled=%v %#v", res.status, historyCalled, payload)
	}
	t.Setenv("ARRIBO_REUS", "0")
	_, res, payload = invokeRailLineHandler(t, sTMB, reusAgencyID+":L10", "departures", O("stopId", "100"), nil)
	if res.status != 200 || payload["success"] != true || !historyCalled {
		t.Fatalf("reus disabled fallback = %d historyCalled=%v %#v", res.status, historyCalled, payload)
	}
}

func TestRailAttribution(t *testing.T) {
	prevTmb := tmbMetroLive.Load()
	t.Cleanup(func() { tmbMetroLive.Store(prevTmb) })

	if got, _ := railAttribution(movAgencyID).(string); got != movAttributionText() || got == "" {
		t.Errorf("mov attribution = %q", got)
	}

	tmbMetroLive.Store(nil)
	if got, _ := railAttribution(tmbAgencyID).(string); !strings.Contains(got, tmbAttributionBase) {
		t.Errorf("tmb attribution (nil snap) = %q", got)
	}

	fixedAt := time.Date(2026, 11, 15, 10, 0, 0, 0, madrid)
	tmbMetroLive.Store(&tmbMetroSnapshot{At: fixedAt})
	if got, _ := railAttribution(tmbAgencyID).(string); !strings.Contains(got, "2026-11-15") {
		t.Errorf("tmb attribution (fixed snap) = %q, want date 2026-11-15", got)
	}

	for _, id := range []string{tramTbxAgencyID, tramTbsAgencyID} {
		if got, _ := railAttribution(id).(string); !strings.Contains(got, tramAttribution) {
			t.Errorf("%s attribution = %q", id, got)
		}
	}

	if got := railAttribution("fgc"); got != trainAttribution["fgc"] {
		t.Errorf("fgc attribution = %v, want %v", got, trainAttribution["fgc"])
	}
	if got := railAttribution("nonexistent_agency"); got != "" {
		t.Errorf("unknown agency attribution = %#v, want empty string", got)
	}
}

func benchmarkRailLineFixture() (operatorInfo, *rtCatalogOp, string, time.Time) {
	makeDir := func(dirID int, headsign string) rtLineDirection {
		stops := make([]rtLineStop, 30)
		for i := range stops {
			stops[i] = rtLineStop{
				ID:       "ST_" + numToString(float64(dirID*100+i)),
				StopCode: "C" + numToString(float64(dirID*100+i)),
				Name:     "Estació " + numToString(float64(i+1)),
				Lat:      41.38 + float64(i)*0.004,
				Lon:      2.15 + float64(i)*0.005,
				Zone:     "1",
			}
		}
		geom := make([][2]float64, 800)
		for i := range geom {
			geom[i] = [2]float64{41.38 + float64(i)*0.00015, 2.15 + float64(i)*0.00018}
		}
		return rtLineDirection{
			DirectionID:  dirID,
			Headsign:     headsign,
			Stops:        stops,
			Geometry:     geom,
			FirstService: "05:10",
			LastService:  "23:40",
		}
	}
	info := operatorInfo{ID: "renfe_rodalies", Name: "Rodalies de Catalunya", Mode: "rail"}
	op := &rtCatalogOp{
		AgencyID: "renfe_rodalies",
		Mode:     "rail",
		Lines:    []rtRoute{{Code: "R1", Name: "Molins de Rei - Maçanet-Massanes", Color: "#7DBCEC", TextColor: "#000000"}},
		Profiles: map[string]*rtLineProfile{
			"R1": {
				Code: "R1",
				Directions: []rtLineDirection{
					makeDir(0, "Maçanet-Massanes"),
					makeDir(1, "Molins de Rei"),
				},
			},
		},
	}
	return info, op, "R1", time.Unix(1_800_000_000, 0)
}

func BenchmarkRailLineDetailsJSON(b *testing.B) {
	info, op, code, now := benchmarkRailLineFixture()
	for _, dir := range []string{"0", "both"} {
		b.Run("dir="+dir, func(b *testing.B) {
			b.ReportAllocs()
			var lastLen int
			for i := 0; i < b.N; i++ {
				data := railLineDetails(info, op, code, dir, nil, now)
				raw := toJSON(O("success", true, "data", data))
				lastLen = len(raw)
			}
			b.ReportMetric(float64(lastLen), "bytes/resp")
		})
	}
}

func TestRailLineDetailsFallbacksAndOperatorLiveDispatchOffline(t *testing.T) {
	now := time.Date(2026, 10, 6, 12, 0, 0, 0, madrid)

	// 1. Empty headsign fallback ("Sentit 0"), single-direction fallback ("1" -> "0"),
	// and empty route Code/Name display fallbacks.
	singleDirOp := &rtCatalogOp{
		AgencyID: "fgc",
		Mode:     "rail",
		Lines:    []rtRoute{{Code: "", Name: ""}},
		Profiles: map[string]*rtLineProfile{
			"S9": {
				Code: "S9",
				Directions: []rtLineDirection{
					{
						DirectionID: 0,
						Headsign:    "",
						Stops: []rtLineStop{
							{ID: "A", Name: "Stop A", Lat: 41.40, Lon: 2.12},
							{ID: "B", Name: "Stop B", Lat: 41.41, Lon: 2.13},
						},
						Geometry: [][2]float64{{41.40, 2.12}, {41.41, 2.13}},
					},
				},
			},
		},
	}
	resFallback := railLineDetails(operatorInfo{ID: "fgc", Name: "FGC", Mode: "rail"}, singleDirOp, "S9", "1", nil, now)
	if resFallback.Str("direction") != "0" || resFallback.Str("directionName") != "Sentit 0" {
		t.Fatalf("single-direction / empty headsign fallback = dir=%q name=%q, want 0 / Sentit 0",
			resFallback.Str("direction"), resFallback.Str("directionName"))
	}
	if resFallback.Str("code") != "S9" || resFallback.Str("name") != "S9" {
		t.Fatalf("empty route code/name fallback = code=%q name=%q, want S9 / S9",
			resFallback.Str("code"), resFallback.Str("name"))
	}

	// Helper to build a minimal 1-direction catalog op for a bus operator.
	mkBusOp := func(agencyID, code string) *rtCatalogOp {
		return &rtCatalogOp{
			AgencyID: agencyID,
			Mode:     "bus",
			Lines:    []rtRoute{{Code: code, Name: "Synthetic " + code}},
			Profiles: map[string]*rtLineProfile{
				code: {
					Code: code,
					Directions: []rtLineDirection{{
						DirectionID: 0,
						Headsign:    "Centre",
						Stops: []rtLineStop{
							{ID: "101", Name: "Stop 1", Lat: 41.540, Lon: 2.440},
							{ID: "102", Name: "Stop 2", Lat: 41.545, Lon: 2.445},
						},
						Geometry: [][2]float64{{41.540, 2.440}, {41.545, 2.445}},
					}},
				},
			},
		}
	}

	// 2. Sagalés live dispatch (seeded sagalesLive snapshot).
	origSagales := sagalesLive.Load()
	sp := &sagalesPoller{
		byCode: map[string][]int{"E13": {13}},
		buses: map[string][]sagalesBus{
			"13:0": {{VehicleID: "SAG1", Lat: 41.541, Lon: 2.441, ObservedMs: now.UnixMilli()}},
		},
	}
	sagalesLive.Store(sp)
	t.Cleanup(func() { sagalesLive.Store(origSagales) })
	resSag := railLineDetails(operatorInfo{ID: sagalesAgencyID, Name: "Sagalés", Mode: "bus"}, mkBusOp(sagalesAgencyID, "E13"), "E13", "0", nil, now)
	if got := resSag.ObjAt("railData").Str("source"); got != "sagales_gps_unofficial" {
		t.Fatalf("sagales source = %q, want sagales_gps_unofficial", got)
	}

	// 3. AMB GPS dispatch (seeded ambVehLive snapshot) for ambAgencyID and movSarfaAgencyID.
	origAmb := ambVehLive.Load()
	ap := &ambVehPoller{}
	ap.snap.Store(&ambVehSnapshot{
		At: now,
		ByLine: map[string][]ambVeh{
			ambNormLine("M1"): {{VehID: "AMB1", Line: "M1", Lat: 41.541, Lon: 2.441, ObservedAt: now}},
		},
	})
	ambVehLive.Store(ap)
	t.Cleanup(func() { ambVehLive.Store(origAmb) })

	ambOp := mkBusOp(ambAgencyID, "M1")
	setTestRTCatalogOp(t, ambAgencyID, ambOp)
	resAmb := railLineDetails(operatorInfo{ID: ambAgencyID, Name: "AMB", Mode: "bus"}, ambOp, "M1", "0", nil, now)
	if got := resAmb.ObjAt("railData").Str("source"); got != "amb_gps_unofficial" {
		t.Fatalf("amb source = %q, want amb_gps_unofficial", got)
	}

	sarfaOp := mkBusOp(movSarfaAgencyID, "M1")
	setTestRTCatalogOp(t, movSarfaAgencyID, sarfaOp)
	resSarfa := railLineDetails(operatorInfo{ID: movSarfaAgencyID, Name: "Sarfa", Mode: "bus"}, sarfaOp, "M1", "0", nil, now)
	if got := resSarfa.ObjAt("railData").Str("source"); got != "amb_gps_unofficial" {
		t.Fatalf("movSarfa AMB GPS source = %q, want amb_gps_unofficial", got)
	}

	// 4. Moventis Vallès live dispatch (disabled env -> returns empty slice cleanly with zero network calls).
	t.Setenv("ARRIBO_MOVENTIS_VALLES", "0")
	t.Setenv("ARRIBO_MOVENTIS_ALL", "0")
	resValles := railLineDetails(operatorInfo{ID: movVallesAgencyID, Name: "Moventis Vallès", Mode: "bus"}, mkBusOp(movVallesAgencyID, "A1"), "A1", "0", nil, now)
	if got := resValles.ObjAt("railData").Str("source"); got != "moventis_valles_predictions" {
		t.Fatalf("movValles source = %q, want moventis_valles_predictions", got)
	}

	// 5. TMB bus live dispatch (seeded tmbBusLineCache + credentials -> cache hit, zero network calls).
	t.Setenv("ARRIBO_TMB", "1")
	t.Setenv("TMB_APP_ID", "test-app-id")
	t.Setenv("TMB_APP_KEY", "test-app-key")
	tmbBusLineCache.mu.Lock()
	origTmbEntries := tmbBusLineCache.entries
	tmbBusLineCache.entries = map[string]tmbBusLineCacheEntry{
		"H12\x000": {at: now, buses: []any{O("id", "tmb:H12:1", "lat", 41.39, "lon", 2.17)}},
	}
	tmbBusLineCache.mu.Unlock()
	t.Cleanup(func() {
		tmbBusLineCache.mu.Lock()
		tmbBusLineCache.entries = origTmbEntries
		tmbBusLineCache.mu.Unlock()
	})
	resTmb := railLineDetails(operatorInfo{ID: tmbAgencyID, Name: "TMB", Mode: "bus"}, mkBusOp(tmbAgencyID, "H12"), "H12", "0", nil, now)
	if got := resTmb.ObjAt("railData").Str("source"); got != "tmb_bus_predictions" {
		t.Fatalf("tmb bus source = %q, want tmb_bus_predictions", got)
	}
	if len(resTmb.Arr("activeBuses")) != 1 {
		t.Fatalf("tmb bus activeBuses = %d, want 1", len(resTmb.Arr("activeBuses")))
	}

	// 6. Girona city bus & Generalitat Girona appbus dispatch (seeded gironaLineCache, zero network calls).
	t.Setenv("ARRIBO_GIRONA", "1")
	gironaLineCache.mu.Lock()
	origGironaEntries := gironaLineCache.entries
	gironaLineCache.entries = map[string]gironaLineCacheEntry{
		gironaAgencyID + "\x00L1\x000":    {at: now, buses: []estimatedBusRecord{newEstimatedBusRecord(O("id", "gir:1", "lat", 41.98, "lon", 2.82), now, 180, true, gironaLineMaxAge)}},
		gencatBusAgencyID + "\x00L3\x000": {at: now, buses: []estimatedBusRecord{newEstimatedBusRecord(O("id", "gir:3", "lat", 41.98, "lon", 2.82), now, 180, true, gironaLineMaxAge)}},
	}
	gironaLineCache.mu.Unlock()
	t.Cleanup(func() {
		gironaLineCache.mu.Lock()
		gironaLineCache.entries = origGironaEntries
		gironaLineCache.mu.Unlock()
	})
	resGir := railLineDetails(operatorInfo{ID: gironaAgencyID, Name: "TMG Girona", Mode: "bus"}, mkBusOp(gironaAgencyID, "L1"), "L1", "0", nil, now)
	if got := resGir.ObjAt("railData").Str("source"); got != "girona_bus_predictions" {
		t.Fatalf("girona source = %q, want girona_bus_predictions", got)
	}
	if got := resGir.ObjAt("railData").Str("attribution"); got != gironaAttribution {
		t.Fatalf("girona attribution = %q, want %q", got, gironaAttribution)
	}

	// 7. Lleida bus live dispatch (disabled env -> returns empty slice cleanly with zero network calls).
	resLleida := railLineDetails(operatorInfo{ID: movLleidaAgencyID, Name: "Lleida", Mode: "bus"}, mkBusOp(movLleidaAgencyID, "L1"), "L1", "0", nil, now)
	if got := resLleida.ObjAt("railData").Str("source"); got != "moventis_lleida_predictions" {
		t.Fatalf("lleida source = %q, want moventis_lleida_predictions", got)
	}

	// 8. Reus bus live dispatch (seeded reusLineCache + ARRIBO_REUS=1 -> cache hit, zero network calls).
	t.Setenv("ARRIBO_REUS", "1")
	reusLineCache.mu.Lock()
	origReusEntries := reusLineCache.entries
	reusLineCache.entries = map[string]reusLineCacheEntry{
		"L10\x000": {at: now, buses: []estimatedBusRecord{newEstimatedBusRecord(O("id", "reus:1", "lat", 41.15, "lon", 1.10), now, 180, true, reusLineMaxAge)}},
	}
	reusLineCache.mu.Unlock()
	t.Cleanup(func() {
		reusLineCache.mu.Lock()
		reusLineCache.entries = origReusEntries
		reusLineCache.mu.Unlock()
	})
	resReus := railLineDetails(operatorInfo{ID: reusAgencyID, Name: "Reus", Mode: "bus"}, mkBusOp(reusAgencyID, "L10"), "L10", "0", nil, now)
	if got := resReus.ObjAt("railData").Str("source"); got != "reus_bus_predictions" {
		t.Fatalf("reus source = %q, want reus_bus_predictions", got)
	}
	if len(resReus.Arr("activeBuses")) != 1 {
		t.Fatalf("reus activeBuses = %d, want 1", len(resReus.Arr("activeBuses")))
	}

	// 9. Moventis Casas turnaround hint when direction has 0 buses and opposite direction has an approaching bus.
	origMov := movLive.Load()
	mp := &movPoller{}
	mp.snap.Store(&movSnapshot{
		Lines: []int{55},
		Static: &movStatic{
			Lines: map[int]movLine{55: {ID: 55, Code: "C-10", Name: "Mataró - Barcelona"}},
			Routes: map[int][]movRoute{
				55: {
					{
						LineID:    55,
						Trayecto:  1,
						Desc:      "Mataró -> Barcelona",
						Dest:      "Barcelona",
						Principal: true,
						Stops: []movStop{
							{ID: 1, Name: "Mataró", Lat: 41.538, Lon: 2.444, Km: 0},
							{ID: 3, Name: "Premià", Lat: 41.490, Lon: 2.360, Km: 10},
							{ID: 2, Name: "Barcelona", Lat: 41.390, Lon: 2.180, Km: 20},
						},
					},
					{
						LineID:    55,
						Trayecto:  2,
						Desc:      "Barcelona -> Mataró",
						Dest:      "Mataró",
						Principal: true,
						Stops: []movStop{
							{ID: 2, Name: "Barcelona", Lat: 41.390, Lon: 2.180, Km: 0},
							{ID: 3, Name: "Premià", Lat: 41.490, Lon: 2.360, Km: 10},
							{ID: 1, Name: "Mataró", Lat: 41.538, Lon: 2.444, Km: 20},
						},
					},
				},
			},
		},
		Preds: map[[3]int]movPrediction{
			{55, 2, 1}: {LineID: 55, Trayecto: 2, StopID: 1, EtaSec: []float64{300}, At: now},
		},
	})
	movLive.Store(mp)
	t.Cleanup(func() { movLive.Store(origMov) })
	resMov := railLineDetails(operatorInfo{ID: movAgencyID, Name: "Moventis", Mode: "bus"}, mkBusOp(movAgencyID, "C-10"), "C-10", "0", nil, now)
	if resMov.Get("turnaround") == nil {
		t.Fatalf("expected turnaround hint when dir 0 has 0 buses and dir 1 is approaching terminus")
	}
}

func TestRailLineTrainsRenfeMapEnrichmentAndFindNearestProfileStop(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	delay := 4.0
	feeds := []trainFeed{
		// Different agency and nil snap must be skipped.
		{info: operatorInfo{ID: "fgc"}, snap: &rtSnapshot{}},
		{info: operatorInfo{ID: "renfe_rodalies"}, snap: nil},
		{
			info: operatorInfo{ID: "renfe_rodalies", Name: "Rodalies"},
			snap: &rtSnapshot{
				FetchedAt: now,
				Vehicles: []rtVehicle{
					{
						VehicleID:   "v1",
						Label:       "25101",
						TripID:      "3051X25101",
						LineCode:    "R1",
						DirectionID: 0,
						Lat:         41.538,
						Lon:         2.444,
						ObservedAt:  now.Add(-10 * time.Second).Unix(),
						StopName:    "Mataró",
					},
				},
				RenfeMap: &renfeMapSnapshot{
					CommuterAt: now,
					Commuter: map[string]renfeFlotaTrain{
						"25101": {PorAvanc: "E", DelayMins: &delay},
					},
				},
			},
		},
	}

	buses, stale := railLineTrains(operatorInfo{ID: "renfe_rodalies", Name: "Rodalies"}, "R1", "renfe_rodalies:R1", "0", map[int]string{0: "Maçanet"}, feeds, now)
	if stale != 0 || len(buses) != 1 {
		t.Fatalf("railLineTrains = (len=%d, stale=%d), want (1, 0)", len(buses), stale)
	}
	b := buses[0].(*Obj)
	if b.Str("currentStatus") != "STOPPED_AT" {
		t.Errorf("currentStatus = %q, want STOPPED_AT from RenfeMap", b.Str("currentStatus"))
	}
	if b.Num("delayMins") != 4 || b.Str("delaySource") != renfeMapSourceTag {
		t.Errorf("delayMins=%v delaySource=%q, want 4 / %q", b.Get("delayMins"), b.Str("delaySource"), renfeMapSourceTag)
	}

	// findNearestProfileStop edge cases: nil profile, zero-coord stop, and far stop (> maxKm).
	if _, ok := findNearestProfileStop(nil, rtLineStop{Lat: 41.54, Lon: 2.44}, 0.5); ok {
		t.Errorf("findNearestProfileStop(nil) = true, want false")
	}
	prof := &rtLineProfile{
		Directions: []rtLineDirection{{
			Stops: []rtLineStop{
				{ID: "ZERO", Lat: 0, Lon: 0},
				{ID: "FAR", Lat: 42.00, Lon: 3.00},
			},
		}},
	}
	if _, ok := findNearestProfileStop(prof, rtLineStop{Lat: 41.54, Lon: 2.44}, 0.5); ok {
		t.Errorf("findNearestProfileStop(far) = true, want false")
	}
}

func buildMultiRouteLineProfileFeed(numRoutes, tripsPerDir, stopsPerTrip int) map[string]string {
	var routes, trips, stops, stopTimes, shapes strings.Builder
	routes.WriteString("route_id,agency_id,route_short_name,route_long_name,route_type\n")
	trips.WriteString("route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n")
	stops.WriteString("stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station,stop_code\n")
	stopTimes.WriteString("trip_id,arrival_time,departure_time,stop_id,stop_sequence\n")
	shapes.WriteString("shape_id,shape_pt_sequence,shape_pt_lat,shape_pt_lon\n")

	for s := 0; s < stopsPerTrip; s++ {
		fmt.Fprintf(&stops, "ST_%03d,Stop %03d,%.5f,%.5f,0,,SC%03d\n",
			s, s, 41.35+float64(s)*0.005, 2.10+float64(s)*0.005, s)
	}
	// Shared shape (>40 points to exercise simplifyPath) and a long shape (>600 points to exercise thinning).
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&shapes, "SH_SHARED,%d,%.6f,%.6f\n", i+1, 41.35+float64(i)*0.001, 2.10+float64(i)*0.001)
	}
	for i := 0; i < rtMaxShapePoints+40; i++ {
		fmt.Fprintf(&shapes, "SH_THIN,%d,%.6f,%.6f\n", i+1, 41.35+float64(i)*0.0001, 2.10+float64(i)*0.0001)
	}

	for r := 0; r < numRoutes; r++ {
		rid := fmt.Sprintf("R%04d", r)
		code := fmt.Sprintf("L%04d", r)
		fmt.Fprintf(&routes, "%s,OP,%s,Line %04d,3\n", rid, code, r)
		for dir := 0; dir <= 1; dir++ {
			shapeID := ""
			switch {
			case r == 0 && dir == 0:
				shapeID = "SH_THIN"
			case r%3 == 0:
				shapeID = "SH_SHARED"
			case r%3 == 1:
				shapeID = fmt.Sprintf("SH_%04d_%d", r, dir)
				for pt := 0; pt < 6; pt++ {
					fmt.Fprintf(&shapes, "%s,%d,%.5f,%.5f\n",
						shapeID, pt+1, 41.35+float64(pt)*0.004, 2.10+float64(pt)*0.004)
				}
			}
			for tr := 0; tr < tripsPerDir; tr++ {
				tid := fmt.Sprintf("T_%04d_%d_%d", r, dir, tr)
				headsign := fmt.Sprintf("Dest %04d %d", r, dir)
				if r%5 == 0 && dir == 1 {
					headsign = "" // exercise last-stop headsign fallback
				}
				fmt.Fprintf(&trips, "%s,S,%s,%s,%d,%s\n", rid, tid, headsign, dir, shapeID)
				nStops := stopsPerTrip
				if tr == 0 && stopsPerTrip > 3 {
					nStops = stopsPerTrip - 2 // shorter trip first; later trip should win
				}
				for sq := 0; sq < nStops; sq++ {
					stIdx := sq
					if dir == 1 {
						stIdx = stopsPerTrip - 1 - sq
					}
					mins := 8*60 + tr*15 + sq
					ts := fmt.Sprintf("%02d:%02d:00", mins/60, mins%60)
					fmt.Fprintf(&stopTimes, "%s,%s,%s,ST_%03d,%d\n", tid, ts, ts, stIdx, sq+1)
				}
			}
		}
	}

	return map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nOP,Test Op,http://example.com,Europe/Madrid\n",
		"routes.txt":     routes.String(),
		"trips.txt":      trips.String(),
		"stops.txt":      stops.String(),
		"stop_times.txt": stopTimes.String(),
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"S,1,1,1,1,1,1,1,20260101,20271231\n",
		"shapes.txt": shapes.String(),
	}
}

func TestLineProfilesParityAcrossFormats(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "feed.zip")
	baseDB := filepath.Join(dir, "format6.db")
	writeTestZip(t, zipPath, buildMultiRouteLineProfileFeed(12, 3, 6))
	if err := importGTFS("test_op", zipPath, baseDB, nil, ""); err != nil {
		t.Fatalf("importGTFS: %v", err)
	}

	raw, err := os.ReadFile(baseDB)
	if err != nil {
		t.Fatalf("read baseDB: %v", err)
	}

	// Legacy format-5 DB: drop trips.stop_count so hasStopCount is false while hasMaxStopSeq stays true.
	format5DB := filepath.Join(dir, "format5.db")
	if err := os.WriteFile(format5DB, raw, 0600); err != nil {
		t.Fatalf("write format5DB: %v", err)
	}
	f5db, err := sql.Open("sqlite", format5DB)
	if err != nil {
		t.Fatalf("open format5DB: %v", err)
	}
	if _, err := f5db.Exec(`ALTER TABLE trips DROP COLUMN stop_count`); err != nil {
		f5db.Close()
		t.Fatalf("drop stop_count (format5): %v", err)
	}
	f5db.Close()

	// Legacy format-3 DB: drop both trips.max_stop_sequence and trips.stop_count.
	legacyDB := filepath.Join(dir, "format3.db")
	if err := os.WriteFile(legacyDB, raw, 0600); err != nil {
		t.Fatalf("write legacyDB: %v", err)
	}
	wdb, err := sql.Open("sqlite", legacyDB)
	if err != nil {
		t.Fatalf("open legacyDB: %v", err)
	}
	if _, err := wdb.Exec(`ALTER TABLE trips DROP COLUMN max_stop_sequence`); err != nil {
		wdb.Close()
		t.Fatalf("drop max_stop_sequence: %v", err)
	}
	if _, err := wdb.Exec(`ALTER TABLE trips DROP COLUMN stop_count`); err != nil {
		wdb.Close()
		t.Fatalf("drop stop_count: %v", err)
	}
	wdb.Close()

	// Zeroed stop_count DB: column exists, all values are 0 -> triggers fallback.
	zeroDB := filepath.Join(dir, "zero_stopcount.db")
	if err := os.WriteFile(zeroDB, raw, 0600); err != nil {
		t.Fatalf("write zeroDB: %v", err)
	}
	zdb, err := sql.Open("sqlite", zeroDB)
	if err != nil {
		t.Fatalf("open zeroDB: %v", err)
	}
	if _, err := zdb.Exec(`UPDATE trips SET stop_count = 0`); err != nil {
		zdb.Close()
		t.Fatalf("zero stop_count: %v", err)
	}
	zdb.Close()

	openTT := func(p string) *rtTimetable {
		tt, err := openRtTimetable(p)
		if err != nil || tt == nil {
			t.Fatalf("openRtTimetable(%s): %v", p, err)
		}
		t.Cleanup(func() { _ = tt.db.Close() })
		return tt
	}

	ttFormat6 := openTT(baseDB)
	ttFormat5 := openTT(format5DB)
	ttLegacy := openTT(legacyDB)
	ttZero := openTT(zeroDB)

	if !ttFormat6.hasMaxStopSeq(ctx) || !ttFormat6.hasStopCount(ctx) {
		t.Fatal("expected format-6 DB to have hasMaxStopSeq=true and hasStopCount=true")
	}
	if !ttFormat5.hasMaxStopSeq(ctx) || ttFormat5.hasStopCount(ctx) {
		t.Fatal("expected format-5 DB to have hasMaxStopSeq=true and hasStopCount=false")
	}
	if ttLegacy.hasMaxStopSeq(ctx) || ttLegacy.hasStopCount(ctx) {
		t.Fatal("expected legacy format-3 DB to have hasMaxStopSeq=false and hasStopCount=false")
	}
	if !ttZero.hasStopCount(ctx) {
		t.Fatal("expected zeroed DB to have hasStopCount=true")
	}

	gotFormat6, err := ttFormat6.lineProfiles(ctx)
	if err != nil {
		t.Fatalf("format-6 lineProfiles: %v", err)
	}
	if len(gotFormat6) != 12 {
		t.Fatalf("format-6 profiles = %d, want 12", len(gotFormat6))
	}

	gotFormat5, err := ttFormat5.lineProfiles(ctx)
	if err != nil {
		t.Fatalf("format-5 lineProfiles: %v", err)
	}
	if !reflect.DeepEqual(gotFormat6, gotFormat5) {
		t.Fatalf("format-6 vs format-5 lineProfiles mismatch")
	}

	gotLegacy, err := ttLegacy.lineProfiles(ctx)
	if err != nil {
		t.Fatalf("legacy lineProfiles: %v", err)
	}
	if !reflect.DeepEqual(gotFormat6, gotLegacy) {
		t.Fatalf("format-6 vs legacy format-3 lineProfiles mismatch")
	}

	gotZero, err := ttZero.lineProfiles(ctx)
	if err != nil {
		t.Fatalf("zeroed stop_count lineProfiles: %v", err)
	}
	if !reflect.DeepEqual(gotFormat6, gotZero) {
		t.Fatalf("format-6 vs zeroed stop_count lineProfiles mismatch")
	}
}

func TestLineProfilesQueryCount(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "feed.zip")
	dbPath := filepath.Join(dir, "multi.db")
	// 30 routes x 2 directions = 60 winning trips; unbatched would run 2*60+1 = 121+ queries.
	writeTestZip(t, zipPath, buildMultiRouteLineProfileFeed(30, 3, 5))
	if err := importGTFS("test_op", zipPath, dbPath, nil, ""); err != nil {
		t.Fatalf("importGTFS: %v", err)
	}

	tt, qCount := wrapCountingTimetable(t, dbPath)

	// Cold call: 2 PRAGMAs (hasMaxStopSeq, hasStopCodes) + 1 trips query + 1 tripStopsBatch + 1 shapePointsBatch = 5.
	profs, err := tt.lineProfiles(ctx)
	if err != nil {
		t.Fatalf("lineProfiles (cold): %v", err)
	}
	if len(profs) != 30 {
		t.Fatalf("profiles = %d, want 30", len(profs))
	}
	if got := qCount.Load(); got > 5 {
		t.Errorf("cold lineProfiles ran %d SQLite queries, want <= 5", got)
	}

	// Warm call (PRAGMAs cached): 1 trips query + 1 tripStopsBatch + 1 shapePointsBatch = 3.
	qCount.Store(0)
	profsWarm, err := tt.lineProfiles(ctx)
	if err != nil {
		t.Fatalf("lineProfiles (warm): %v", err)
	}
	if !reflect.DeepEqual(profs, profsWarm) {
		t.Fatalf("cold vs warm lineProfiles mismatch")
	}
	if got := qCount.Load(); got > 3 {
		t.Errorf("warm lineProfiles ran %d SQLite queries, want <= 3", got)
	}

	// Verify chunking across the 500-ID boundary: 260 routes x 2 directions = 520 trips (> 500).
	zipBig := filepath.Join(dir, "big.zip")
	dbBig := filepath.Join(dir, "big.db")
	writeTestZip(t, zipBig, buildMultiRouteLineProfileFeed(260, 1, 3))
	if err := importGTFS("test_op", zipBig, dbBig, nil, ""); err != nil {
		t.Fatalf("importGTFS big: %v", err)
	}
	ttBig, qBig := wrapCountingTimetable(t, dbBig)
	_ = ttBig.hasMaxStopSeq(ctx)
	_ = ttBig.hasStopCodes(ctx)
	qBig.Store(0)
	bigProfs, err := ttBig.lineProfiles(ctx)
	if err != nil {
		t.Fatalf("lineProfiles (520 trips): %v", err)
	}
	if len(bigProfs) != 260 {
		t.Fatalf("big profiles = %d, want 260", len(bigProfs))
	}
	// 1 trips query + 2 tripStopsBatch chunks (520 > 500) + 1 shapePointsBatch chunk = 4 queries.
	if got := qBig.Load(); got > 5 {
		t.Errorf("520-trip lineProfiles ran %d SQLite queries, want <= 5", got)
	}
}

func BenchmarkLineProfiles(b *testing.B) {
	ctx := context.Background()
	dir := b.TempDir()
	zipPath := filepath.Join(dir, "bench.zip")
	dbPath := filepath.Join(dir, "bench.db")
	writeTestZip(b, zipPath, buildMultiRouteLineProfileFeed(150, 4, 15))
	if err := importGTFS("bench_op", zipPath, dbPath, nil, ""); err != nil {
		b.Fatalf("importGTFS: %v", err)
	}
	tt, err := openRtTimetable(dbPath)
	if err != nil || tt == nil {
		b.Fatalf("openRtTimetable: %v", err)
	}
	b.Cleanup(func() { _ = tt.db.Close() })
	// Warm PRAGMA caches outside the timed loop.
	_ = tt.hasMaxStopSeq(ctx)
	_ = tt.hasStopCodes(ctx)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		profs, err := tt.lineProfiles(ctx)
		if err != nil {
			b.Fatalf("lineProfiles: %v", err)
		}
		if len(profs) != 150 {
			b.Fatalf("profiles = %d, want 150", len(profs))
		}
	}
}

func TestMoventisLleida401DelegatesToZeroBasedTwoStopGencatL0755(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", tmpDir)
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	prevGB, hadGB := rtCatalog.Load(gencatBusAgencyID)
	t.Cleanup(func() {
		if hadGB {
			rtCatalog.Store(gencatBusAgencyID, prevGB)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	})

	// Import a real 0-based two-stop gencat_bus:L0755 feed (stop_sequence 0 and 1).
	gencatFeed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"GC,Marfina Bus,http://example.invalid,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"L0755,GC,L0755,Alcarràs - Torres de Segre,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"GL_ALC,Alcarràs,41.5630,0.5240,0,\n" +
			"GL_TDS,Torres de Segre,41.5340,0.5140,0,\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SVC_WD,1,1,1,1,1,0,0,20260101,20261231\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"L0755,SVC_WD,T_L0755_0,Torres de Segre,0,\n" +
			"L0755,SVC_WD,T_L0755_1,Alcarràs,1,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T_L0755_0,11:20:00,11:20:00,GL_ALC,0\n" +
			"T_L0755_0,11:35:00,11:35:00,GL_TDS,1\n" +
			"T_L0755_1,12:00:00,12:00:00,GL_TDS,0\n" +
			"T_L0755_1,12:15:00,12:15:00,GL_ALC,1\n",
	}
	importTestTimetableInDir(t, tmpDir, gencatBusAgencyID, gencatFeed)

	tt, err := sharedRailTT.get(gencatBusAgencyID)
	if err != nil || tt == nil {
		t.Fatalf("sharedRailTT.get(gencat_bus): %v", err)
	}
	routes, err := tt.catalogRoutes(ctx)
	if err != nil {
		t.Fatalf("catalogRoutes: %v", err)
	}
	profs, err := tt.lineProfiles(ctx)
	if err != nil {
		t.Fatalf("lineProfiles: %v", err)
	}
	profMap := make(map[string]*rtLineProfile, len(profs))
	for i := range profs {
		p := profs[i]
		profMap[p.Code] = &p
	}
	if _, ok := profMap["L0755"]; !ok {
		t.Fatal("expected 0-based two-stop gencat_bus:L0755 profile from lineProfiles")
	}

	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Mode:     "bus",
		Lines:    routes,
		Profiles: profMap,
	})

	var lleidaOperator operatorInfo
	for _, op := range moventisNapOperators {
		if op.ID == movLleidaAgencyID {
			lleidaOperator = op
			break
		}
	}
	lleidaOp := &rtCatalogOp{
		AgencyID: movLleidaAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "401", Name: "ALCARRÀS - TORRES DE SEGRE"},
		},
		Profiles: map[string]*rtLineProfile{
			"401": {
				Code: "401",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []rtLineStop{
						{ID: "55001", Name: "Alcarràs", Lat: 41.5630, Lon: 0.5240},
						{ID: "55002", Name: "Torres de Segre", Lat: 41.5340, Lon: 0.5140},
					},
				}},
			},
		},
	}

	wed := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)
	sched := buildRailLineSchedule(ctx, lleidaOperator, lleidaOp, "401", "", wed)
	if sched == nil {
		t.Fatal("expected moventis_lleida:401 schedule to delegate to 0-based two-stop gencat_bus:L0755, got nil")
	}
	dirs, _ := sched.Get("directions").([]any)
	if len(dirs) != 2 {
		t.Fatalf("moventis_lleida:401 directions = %d, want 2", len(dirs))
	}
	days, _ := dirs[0].(*Obj).Get("days").(*Obj)
	wk, _ := days.Get("weekday").(*Obj)
	if got := wk.Str("first"); got != "11:20" {
		t.Fatalf("moventis_lleida:401 first weekday departure = %q, want %q", got, "11:20")
	}
}

func TestMovSarbusHybridLiveTrackingAndOnDemand(t *testing.T) {
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, madrid)

	origAmb := ambVehLive.Load()
	ap := &ambVehPoller{}
	ap.snap.Store(&ambVehSnapshot{
		At: now,
		ByLine: map[string][]ambVeh{
			ambNormLine("A1"): {{VehID: "AMB_A1_1", Line: "A1", Lat: 41.541, Lon: 2.108, ObservedAt: now}},
		},
	})
	ambVehLive.Store(ap)
	t.Cleanup(func() { ambVehLive.Store(origAmb) })

	op := &rtCatalogOp{
		AgencyID: movSarbusAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "A1", Name: "SABADELL - BARCELONA", RouteIDs: []string{"19"}},
			{Code: "L1", Name: "SANT CUGAT L1", RouteIDs: []string{"24"}},
			{Code: "TAD LP", Name: "TRANSPORT A DEMANDA LES PLANES", RouteIDs: []string{"701"}},
			{Code: "Línia V1", Name: "VALLDOREIX V1", RouteIDs: []string{"711"}},
		},
		Profiles: map[string]*rtLineProfile{
			"A1": {
				Code: "A1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Barcelona",
					Stops: []rtLineStop{
						{ID: "12001", Name: "Sabadell", Lat: 41.546, Lon: 2.108},
						{ID: "12002", Name: "Barcelona", Lat: 41.430, Lon: 2.183},
					},
					Geometry: [][2]float64{{41.546, 2.108}, {41.430, 2.183}},
				}},
			},
			"L1": {
				Code: "L1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Nucli",
					Stops: []rtLineStop{
						{ID: "9071", Name: "Mira-sol", Lat: 41.470, Lon: 2.060},
						{ID: "9072", Name: "Sant Cugat Centre", Lat: 41.474, Lon: 2.086},
					},
					Geometry: [][2]float64{{41.470, 2.060}, {41.474, 2.086}},
				}},
			},
			"TAD LP": {
				Code:              "TAD LP",
				IsOnDemandService: true,
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Les Planes",
					Stops: []rtLineStop{
						{ID: "9101", Name: "Les Planes", Lat: 41.430, Lon: 2.090},
						{ID: "9102", Name: "FGC Les Planes", Lat: 41.428, Lon: 2.092},
					},
					Geometry: [][2]float64{{41.430, 2.090}, {41.428, 2.092}},
				}},
			},
			"Línia V1": {
				Code: "Línia V1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Valldoreix",
					Stops: []rtLineStop{
						{ID: "9201", Name: "Estació Valldoreix", Lat: 41.459, Lon: 2.068},
						{ID: "9202", Name: "Can Cadena", Lat: 41.462, Lon: 2.060},
					},
					Geometry: [][2]float64{{41.459, 2.068}, {41.462, 2.060}},
				}},
			},
		},
	}
	setTestRTCatalogOp(t, movSarbusAgencyID, op)

	movNapObsState.mu.Lock()
	origObs := movNapObsState.byStp
	movNapObsState.byStp = map[string]movNapHubObs{
		"12002": {stopID: "12002", at: now, arrivals: []movNapArrival{{MovLineID: 19, EtaSec: 240, RealTime: true}}},
		"9072":  {stopID: "9072", at: now, arrivals: []movNapArrival{{MovLineID: 24, EtaSec: 180, RealTime: true}}},
		"9102":  {stopID: "9102", at: now, arrivals: []movNapArrival{{MovLineID: 701, EtaSec: 180, RealTime: true}}},
		"9202":  {stopID: "9202", at: now, arrivals: []movNapArrival{{MovLineID: 711, EtaSec: 180, RealTime: true}}},
	}
	movNapObsState.mu.Unlock()
	t.Cleanup(func() {
		movNapObsState.mu.Lock()
		movNapObsState.byStp = origObs
		movNapObsState.mu.Unlock()
	})

	// 1. AMB GPS active on A1 -> measured GPS only, positionsEstimated=false, no synthetic mix.
	resA1 := railLineDetails(movSarbusOperator, op, "A1", "0", nil, now)
	if got := resA1.ObjAt("railData").Str("source"); got != "amb_gps_unofficial" {
		t.Fatalf("A1 source = %q, want amb_gps_unofficial", got)
	}
	if resA1.ObjAt("railData").Get("positionsEstimated") != false {
		t.Fatalf("A1 positionsEstimated = %v, want false", resA1.ObjAt("railData").Get("positionsEstimated"))
	}
	a1Buses := resA1.Arr("activeBuses")
	if len(a1Buses) != 1 || a1Buses[0].(*Obj).Get("isRealTime") != true {
		t.Fatalf("expected 1 measured AMB GPS vehicle on A1 without synthetic mix, got %s", toJSON(a1Buses))
	}

	// 2. Non-AMB route L1 -> falls back to moventis_sarbus_predictions with positionsEstimated=true.
	resL1 := railLineDetails(movSarbusOperator, op, "L1", "0", nil, now)
	if got := resL1.ObjAt("railData").Str("source"); got != "moventis_sarbus_predictions" {
		t.Fatalf("L1 source = %q, want moventis_sarbus_predictions", got)
	}
	if resL1.ObjAt("railData").Get("positionsEstimated") != true {
		t.Fatalf("L1 positionsEstimated = %v, want true", resL1.ObjAt("railData").Get("positionsEstimated"))
	}
	l1Buses := resL1.Arr("activeBuses")
	if len(l1Buses) != 1 {
		t.Fatalf("expected 1 predicted vehicle on L1, got %d", len(l1Buses))
	}
	if l1Buses[0].(*Obj).Get("isEstimated") != true || l1Buses[0].(*Obj).Get("isRealTime") != false {
		t.Fatalf("expected estimated non-realtime vehicle on L1, got %s", toJSON(l1Buses[0]))
	}

	// 3. TAD LP reports isOnDemandService=true, gtfs_schedule, positionsEstimated=false, and never emits synthetic vehicles.
	resTad := railLineDetails(movSarbusOperator, op, "TAD LP", "0", nil, now)
	if resTad.Get("isOnDemandService") != true {
		t.Fatalf("expected isOnDemandService=true on TAD LP")
	}
	if got := resTad.ObjAt("railData").Str("source"); got != "gtfs_schedule" {
		t.Fatalf("TAD LP source = %q, want gtfs_schedule", got)
	}
	if resTad.ObjAt("railData").Get("positionsEstimated") != false {
		t.Fatalf("TAD LP positionsEstimated = %v, want false", resTad.ObjAt("railData").Get("positionsEstimated"))
	}
	if len(resTad.Arr("activeBuses")) != 0 {
		t.Fatalf("expected 0 vehicles on TAD LP, got %d", len(resTad.Arr("activeBuses")))
	}

	// 4. Valldoreix Línia V1 reports gtfs_schedule, positionsEstimated=false, and never emits synthetic vehicles.
	resV1 := railLineDetails(movSarbusOperator, op, "Línia V1", "0", nil, now)
	if got := resV1.ObjAt("railData").Str("source"); got != "gtfs_schedule" {
		t.Fatalf("Valldoreix Línia V1 source = %q, want gtfs_schedule", got)
	}
	if resV1.ObjAt("railData").Get("positionsEstimated") != false {
		t.Fatalf("Valldoreix Línia V1 positionsEstimated = %v, want false", resV1.ObjAt("railData").Get("positionsEstimated"))
	}
	if len(resV1.Arr("activeBuses")) != 0 {
		t.Fatalf("expected 0 vehicles on Valldoreix Línia V1, got %d", len(resV1.Arr("activeBuses")))
	}
}

func TestRailLineDetailsGencatAndAmbAttribution(t *testing.T) {
	now := time.Now().Truncate(time.Second)

	origAmb := ambVehLive.Load()
	ap := &ambVehPoller{}
	ap.snap.Store(&ambVehSnapshot{
		At: now,
		ByLine: map[string][]ambVeh{
			// Active metropolitan gencat_bus:221 vehicle within 3.0 km of Caldes de Montbui.
			"221": {{VehID: "AMB221", Line: "221", Dir: 1, Lat: 41.635, Lon: 2.165, ObservedAt: now}},
			// Colliding code "L0999" operating in Barcelona (~131 km from the Lleida rural route).
			"l0999": {{VehID: "AMBFAR", Line: "L0999", Dir: 1, Lat: 41.387, Lon: 2.170, ObservedAt: now}},
		},
	})
	ambVehLive.Store(ap)
	t.Cleanup(func() { ambVehLive.Store(origAmb) })

	gencatOp := &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "L0999", DisplayCode: "L0999", Name: "Lleida - Tremp (rural)"},
			{Code: "221", DisplayCode: "221", Name: "Sabadell - Caldes - Bigues"},
		},
		Profiles: map[string]*rtLineProfile{
			"L0999": {
				Code: "L0999",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Tremp",
					Stops:       []rtLineStop{{ID: "LL1", Name: "Lleida", Lat: 41.617, Lon: 0.620}},
					Geometry:    [][2]float64{{41.617, 0.620}, {42.167, 0.895}},
				}},
			},
			"221": {
				Code: "221",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Bigues",
					Stops:       []rtLineStop{{ID: "CM1", Name: "Caldes de Montbui", Lat: 41.634, Lon: 2.164}},
					Geometry:    [][2]float64{{41.634, 2.164}, {41.675, 2.210}},
				}},
			},
		},
	}
	setTestRTCatalogOp(t, gencatBusAgencyID, gencatOp)

	ambOp := &rtCatalogOp{
		AgencyID: ambAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "H10", DisplayCode: "H10", Name: "Pl. Sants - Olímpic Badalona"}},
		Profiles: map[string]*rtLineProfile{
			"H10": {
				Code: "H10",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Badalona",
					Stops:       []rtLineStop{{ID: "S1", Name: "Pl. Sants", Lat: 41.375, Lon: 2.135}},
					Geometry:    [][2]float64{{41.375, 2.135}, {41.440, 2.230}},
				}},
			},
		},
	}
	setTestRTCatalogOp(t, ambAgencyID, ambOp)

	// 1. Rural non-TEISA gencat_bus route with ambVehLive != nil and zero matching vehicles -> timetable.
	dummyFeeds := []trainFeed{{info: operatorInfo{ID: "fgc", Mode: "rail"}}}
	resRural := railLineDetails(gencatBusOperator, gencatOp, "L0999", "0", dummyFeeds, now)
	rdRural := resRural.ObjAt("railData")
	if got := rdRural.Str("source"); got != "timetable" {
		t.Fatalf("rural gencat_bus source = %q, want timetable", got)
	}
	if rdRural.Get("liveFeed") != false {
		t.Fatalf("rural gencat_bus liveFeed = %v, want false", rdRural.Get("liveFeed"))
	}
	if len(resRural.Arr("activeBuses")) != 0 {
		t.Fatalf("rural gencat_bus activeBuses = %d, want 0", len(resRural.Arr("activeBuses")))
	}

	// 2. Metropolitan gencat_bus route with active matching AMB vehicle -> amb_gps_unofficial, positionsEstimated=false.
	resMetro := railLineDetails(gencatBusOperator, gencatOp, "221", "0", dummyFeeds, now)
	rdMetro := resMetro.ObjAt("railData")
	if got := rdMetro.Str("source"); got != "amb_gps_unofficial" {
		t.Fatalf("active gencat_bus source = %q, want amb_gps_unofficial", got)
	}
	if rdMetro.Get("positionsEstimated") != false {
		t.Fatalf("active gencat_bus positionsEstimated = %v, want false", rdMetro.Get("positionsEstimated"))
	}
	if len(resMetro.Arr("activeBuses")) != 1 {
		t.Fatalf("active gencat_bus activeBuses = %d, want 1", len(resMetro.Arr("activeBuses")))
	}

	// 3. ambAgencyID continues to return amb_gps_unofficial when ambVehLive != nil even with zero active vehicles.
	resAmbEmpty := railLineDetails(ambOperator, ambOp, "H10", "0", dummyFeeds, now)
	rdAmbEmpty := resAmbEmpty.ObjAt("railData")
	if got := rdAmbEmpty.Str("source"); got != "amb_gps_unofficial" {
		t.Fatalf("amb empty-vehicles source = %q, want amb_gps_unofficial", got)
	}
	if len(resAmbEmpty.Arr("activeBuses")) != 0 {
		t.Fatalf("amb empty-vehicles activeBuses = %d, want 0", len(resAmbEmpty.Arr("activeBuses")))
	}
}

func TestRailLineDetailsAMBToggleAndTimetableLiveFeed(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	prevAmb := ambVehLive.Load()
	t.Cleanup(func() { ambVehLive.Store(prevAmb) })

	dummyFeeds := []trainFeed{{info: operatorInfo{ID: "fgc", Mode: "rail"}}}

	mkOp := func(agencyID, code string, onDemand bool) *rtCatalogOp {
		return &rtCatalogOp{
			AgencyID: agencyID,
			Mode:     "bus",
			Lines:    []rtRoute{{Code: code, DisplayCode: code, Name: "Test " + code}},
			Profiles: map[string]*rtLineProfile{
				code: {
					Code:              code,
					IsOnDemandService: onDemand,
					Directions: []rtLineDirection{{
						DirectionID: 0,
						Headsign:    "Dest",
						Stops: []rtLineStop{
							{ID: "S1", Name: "Start", Lat: 41.38, Lon: 2.17},
							{ID: "S2", Name: "End", Lat: 41.39, Lon: 2.18},
						},
						Geometry: [][2]float64{{41.38, 2.17}, {41.39, 2.18}},
					}},
				},
			},
		}
	}

	// 1. AMB with ambVehLive == nil -> source="amb_predictions", positionsEstimated=false, liveFeed=false.
	ambVehLive.Store(nil)
	ambOp := mkOp(ambAgencyID, "H10", false)
	resAmbOff := railLineDetails(ambOperator, ambOp, "H10", "0", dummyFeeds, now)
	rdAmbOff := resAmbOff.ObjAt("railData")
	if got := rdAmbOff.Str("source"); got != "amb_predictions" {
		t.Fatalf("AMB off source = %q, want amb_predictions", got)
	}
	if rdAmbOff.Get("positionsEstimated") != false {
		t.Fatalf("AMB off positionsEstimated = %v, want false", rdAmbOff.Get("positionsEstimated"))
	}
	if rdAmbOff.Get("liveFeed") != false {
		t.Fatalf("AMB off liveFeed = %v, want false", rdAmbOff.Get("liveFeed"))
	}

	// 2. AMB with ambVehLive != nil (even with zero vehicles) -> source="amb_gps_unofficial", positionsEstimated=false, liveFeed=true.
	ambVehLive.Store(&ambVehPoller{})
	resAmbOn := railLineDetails(ambOperator, ambOp, "H10", "0", dummyFeeds, now)
	rdAmbOn := resAmbOn.ObjAt("railData")
	if got := rdAmbOn.Str("source"); got != "amb_gps_unofficial" {
		t.Fatalf("AMB on source = %q, want amb_gps_unofficial", got)
	}
	if rdAmbOn.Get("positionsEstimated") != false {
		t.Fatalf("AMB on positionsEstimated = %v, want false", rdAmbOn.Get("positionsEstimated"))
	}
	if rdAmbOn.Get("liveFeed") != true {
		t.Fatalf("AMB on liveFeed = %v, want true", rdAmbOn.Get("liveFeed"))
	}

	// 3. Timetable-only bus operators -> source="gtfs_schedule", positionsEstimated=false, liveFeed=false.
	timetableOps := []operatorInfo{
		emtTarragonaOperator,
		tusSabadellOperator,
		tmesaTerrassaOperator,
		rubibusOperator,
		atmUrbanOperator,
	}
	for _, info := range timetableOps {
		op := mkOp(info.ID, "L1", false)
		res := railLineDetails(info, op, "L1", "0", dummyFeeds, now)
		rd := res.ObjAt("railData")
		if got := rd.Str("source"); got != "gtfs_schedule" {
			t.Errorf("%s source = %q, want gtfs_schedule", info.ID, got)
		}
		if rd.Get("positionsEstimated") != false {
			t.Errorf("%s positionsEstimated = %v, want false", info.ID, rd.Get("positionsEstimated"))
		}
		if rd.Get("liveFeed") != false {
			t.Errorf("%s liveFeed = %v, want false", info.ID, rd.Get("liveFeed"))
		}
	}

	// 4. Non-live moventis_sarbus route (e.g. on-demand TAD) -> source="gtfs_schedule", positionsEstimated=false, liveFeed=false.
	sarbusOp := mkOp(movSarbusAgencyID, "TAD1", true)
	resSarbus := railLineDetails(movSarbusOperator, sarbusOp, "TAD1", "0", dummyFeeds, now)
	rdSarbus := resSarbus.ObjAt("railData")
	if got := rdSarbus.Str("source"); got != "gtfs_schedule" {
		t.Fatalf("non-live moventis_sarbus source = %q, want gtfs_schedule", got)
	}
	if rdSarbus.Get("positionsEstimated") != false {
		t.Fatalf("non-live moventis_sarbus positionsEstimated = %v, want false", rdSarbus.Get("positionsEstimated"))
	}
	if rdSarbus.Get("liveFeed") != false {
		t.Fatalf("non-live moventis_sarbus liveFeed = %v, want false", rdSarbus.Get("liveFeed"))
	}
}
