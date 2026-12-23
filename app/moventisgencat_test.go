package main

import (
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"strings"
	"testing"
	"time"
)

func loadTestGencat(t *testing.T) *gcData {
	t.Helper()
	g, err := readGencat("../src/data/gencat_casas.json")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return g
}

func TestGencatTimetable(t *testing.T) {
	g := loadTestGencat(t)
	if len(g.byMovLine) != 24 {
		t.Fatalf("lines joined to moventis ids: %d, want 24", len(g.byMovLine))
	}
	// Saturday 28 Nov 2026, 10:00 in Madrid; stop 7001 (Camí Ral, Premià de
	// Mar) is served by the C-10 (53) and the night N-80 (68).
	now := time.UnixMilli(localTimeToUtcDate(2026, 10, 28, 10, 0, 0))
	if next, ok := g.nextDeparture(53, 7001, now); !ok || next.IsZero() || next.Before(now) || next.Sub(now) > 90*time.Minute {
		t.Errorf("C-10 at 7001 after 10:00: %v ok=%v, want within 90 min", next, ok)
	}
	if next, ok := g.nextDeparture(68, 7001, now); !ok || (!next.IsZero() && next.Sub(now) < 6*time.Hour) {
		t.Errorf("N-80 at 7001 after 10:00: %v ok=%v, want nothing until the night", next, ok)
	}
	// Past midnight the night bus is due again (service day of the 24th or 25th).
	night := time.UnixMilli(localTimeToUtcDate(2026, 10, 25, 0, 30, 0))
	if next, ok := g.nextDeparture(68, 7001, night); !ok || next.IsZero() || next.Sub(night) > 70*time.Minute {
		t.Errorf("N-80 at 7001 after 00:30: %v ok=%v, want within 70 min", next, ok)
	}
	if _, ok := g.nextDeparture(53, 999999, now); ok {
		t.Errorf("an unknown stop must say the timetable does not know it")
	}
	if _, ok := g.nextDeparture(1, 7001, now); ok {
		t.Errorf("an unknown line must say the timetable does not know it")
	}
}

func TestGencatServiceRuns(t *testing.T) {
	g := &gcData{Services: map[string]gcService{
		"W": {Days: [7]int{1, 1, 1, 1, 1, 0, 0}, Start: "20260101", End: "20261231", Removed: []string{"20261208"}},
		"X": {Start: "20260101", End: "20261231", Added: []string{"20261206"}},
	}}
	g.index()
	for _, c := range []struct {
		svc, date string
		want      bool
	}{
		{"W", "20261124", true},  // Tuesday
		{"W", "20261129", false}, // Sunday
		{"W", "20261208", false}, // removed
		{"W", "20270104", false}, // after the end
		{"X", "20261206", true},  // added
		{"X", "20261207", false},
	} {
		if got := g.runs(c.svc, c.date); got != c.want {
			t.Errorf("runs(%s, %s) = %v, want %v", c.svc, c.date, got, c.want)
		}
	}
	if gcClock("25:10:05") != 25*3600+10*60+5 || gcClock("7:5") != -1 {
		t.Errorf("gcClock")
	}
}

// On an out-and-back street the stops of the way back belong to the second
// pass, not to the nearer point of the first.
func TestGencatFitFollowsOrder(t *testing.T) {
	shape := [][2]float64{{41.5, 2.40}, {41.5, 2.41}, {41.5003, 2.41}, {41.5003, 2.40}}
	stops := []movStop{
		{ID: 1, Lat: 41.5, Lon: 2.402},
		{ID: 2, Lat: 41.5, Lon: 2.408},
		{ID: 3, Lat: 41.5003, Lon: 2.408}, // way back, 33 m from the way out
		{ID: 4, Lat: 41.5003, Lon: 2.402},
	}
	along, off, cum := gcFit(shape, stops)
	for i := 1; i < len(along); i++ {
		if along[i] < along[i-1] {
			t.Fatalf("along goes back: %v", along)
		}
	}
	if along[2] < cum[2] || along[3] < along[2]+400 {
		t.Errorf("stops 3 and 4 must lie on the way back: along %v, cum %v", along, cum)
	}
	for i, o := range off {
		if o > 5 {
			t.Errorf("stop %d off by %.1f m", i+1, o)
		}
	}
}

// A bus halfway between two stops on an L-shaped road sits at the corner,
// not on the diagonal.
func TestMovAtFollowsShape(t *testing.T) {
	shape := [][2]float64{{41.50, 2.40}, {41.50, 2.41}, {41.51, 2.41}}
	stops := []movStop{{ID: 1, Lat: 41.50, Lon: 2.40, Km: 0}, {ID: 2, Lat: 41.51, Lon: 2.41, Km: 2}}
	rt := movRoute{LineID: 53, Stops: stops, Shape: shape}
	rt.ShapeAlong, _, rt.ShapeCum = gcFit(shape, stops)
	legA, legB := rt.ShapeCum[1], rt.ShapeCum[2]-rt.ShapeCum[1]
	km := 2 * legA / (legA + legB) // the corner's share of the way
	lat, lon, _ := movAt(rt, km)
	if math.Abs(lat-41.50) > 1e-4 || math.Abs(lon-2.41) > 1e-4 {
		t.Errorf("at the corner's share: %.5f, %.5f, want 41.50000, 2.41000", lat, lon)
	}
	plain := movRoute{LineID: 53, Stops: stops}
	if lat, lon, _ := movAt(plain, 1); math.Abs(lat-41.505) > 1e-6 || math.Abs(lon-2.405) > 1e-6 {
		t.Errorf("without a shape the straight line is kept: %.5f, %.5f", lat, lon)
	}
	trim := movShapeTrim(rt)
	if len(trim) != 3 {
		t.Errorf("trimmed shape: %v", trim)
	}
}

// Every direction of every line fits one of its own shapes.
func TestGencatRealRoutesFit(t *testing.T) {
	g := loadTestGencat(t)
	for id, line := range g.byMovLine {
		for _, d := range line.Directions {
			if len(d.Patterns) == 0 {
				continue
			}
			var stops []movStop
			for _, si := range d.Patterns[0].Stops {
				s := d.Stops[si]
				stops = append(stops, movStop{Name: s.Name, Lat: s.Lat, Lon: s.Lon})
			}
			shape, along, cum := g.routeShape(movRoute{LineID: id, Stops: stops})
			if shape == nil {
				t.Errorf("%s direction %d: no shape fits its own main pattern", line.Code, d.DirectionID)
				continue
			}
			if along[len(along)-1] <= along[0] || cum[len(cum)-1] < along[len(along)-1] {
				t.Errorf("%s direction %d: along %v..%v of %v", line.Code, d.DirectionID, along[0], along[len(along)-1], cum[len(cum)-1])
			}
		}
	}
}

func TestMovShouldAskUsesTimetable(t *testing.T) {
	now := time.UnixMilli(localTimeToUtcDate(2026, 10, 24, 12, 0, 0))
	idle := movStopObs{At: now.Add(-40 * time.Minute), Lines: map[int]movLineObs{}}
	followed := []int{68}
	none := func(int) (time.Time, bool) { return time.Time{}, true }
	if movShouldAsk(now, idle, true, followed, none) {
		t.Errorf("nothing due by the timetable: the 30-min re-ask waits")
	}
	old := idle
	old.At = now.Add(-2*time.Hour - time.Minute)
	if !movShouldAsk(now, old, true, followed, none) {
		t.Errorf("asked again after movIdleAskGap even with nothing due")
	}
	soon := func(int) (time.Time, bool) { return now.Add(20 * time.Minute), true }
	fresh := movStopObs{At: now.Add(-time.Minute), Lines: map[int]movLineObs{}}
	if !movShouldAsk(now, fresh, true, followed, soon) {
		t.Errorf("a departure due in 20 min by the timetable is asked")
	}
	unknown := func(int) (time.Time, bool) { return time.Time{}, false }
	if !movShouldAsk(now, idle, true, followed, unknown) {
		t.Errorf("an unknown line keeps the 30-min re-ask")
	}
	later := func(int) (time.Time, bool) { return now.Add(90 * time.Minute), true }
	if !movShouldAsk(now, idle, true, followed, later) {
		t.Errorf("a departure due within movIdleAskGap keeps the 30-min re-ask")
	}
}

// A day on which the file has no trip of a line at all is a gap in the feed
// (the C-10's weekday service had no 2026 dates), not a day without buses.
func TestGencatDayWithoutTripsIsUnknown(t *testing.T) {
	g := &gcData{
		Lines: []gcLine{{Code: "C-10", Directions: []gcDir{{
			Stops:    []gcStop{{ID: "S1"}},
			Patterns: []gcPattern{{Stops: []int{0}}},
			Trips:    []gcTrip{{Service: "SAT", Pattern: 0, Times: []string{"10:15:00"}}},
		}}}},
		Services: map[string]gcService{"SAT": {Start: "20260101", End: "20271231", Added: []string{"20261128"}}},
	}
	g.Crosswalk.LineIds = map[string]int{"C-10": 53}
	g.Crosswalk.Stops = map[string]struct {
		Gtfs string `json:"gtfs"`
		Code string `json:"code"`
	}{"7001": {Gtfs: "S1"}}
	g.index()
	sat := time.UnixMilli(localTimeToUtcDate(2026, 10, 28, 10, 0, 0))
	if next, ok := g.nextDeparture(53, 7001, sat); !ok || next.Sub(sat) != 15*time.Minute {
		t.Errorf("Saturday: %v ok=%v, want 10:15", next, ok)
	}
	tue := time.UnixMilli(localTimeToUtcDate(2026, 10, 24, 10, 0, 0))
	if _, ok := g.nextDeparture(53, 7001, tue); ok {
		t.Errorf("a day with no trip of the line must read as unknown")
	}
}

// On a weekday inside the Generalitat GTFS calendar gap (C-10 weekday service
// 184910 only lists added dates starting Jan 2027), effectiveDate must fall
// back to a representative matching weekday so stop delay matching works on
// stops 7205, 7206 (Camping Hispano), and 7001.
func TestGencatCalendarGapWeekdayFallback(t *testing.T) {
	g := loadTestGencat(t)
	thu := func(h, m int) time.Time {
		return time.UnixMilli(localTimeToUtcDate(2026, 10, 26, h, m, 0))
	}
	cases := []struct {
		stopID int
		h, m   int
		wantHH string
	}{
		{7205, 8, 38, "08:25"},
		{7206, 8, 40, "08:27"},
		{7206, 9, 15, "09:12"},
		{7001, 8, 42, "08:29"},
	}
	for _, tc := range cases {
		matched, ok := g.nearestDepartureForDir(53, tc.stopID, -1, thu(tc.h, tc.m), movDelayMaxEarly, movDelayMaxLate)
		if !ok {
			t.Errorf("C-10 stop %d at %02d:%02d: expected fallback match, got ok=false", tc.stopID, tc.h, tc.m)
			continue
		}
		if got := matched.In(madrid).Format("15:04"); got != tc.wantHH {
			t.Errorf("C-10 stop %d at %02d:%02d: matched %s, want %s", tc.stopID, tc.h, tc.m, got, tc.wantHH)
		}
	}
}

func TestGencatC10DirectionTerminusCrosswalkAndHolidayFallback(t *testing.T) {
	g := loadTestGencat(t)

	// 1. Hospital de Mataró (7340) Dir 0 after last 20:15 bus must NOT leak Dir 1 arrivals (21:00/22:00).
	afterLast := time.UnixMilli(localTimeToUtcDate(2026, 11, 7, 20, 25, 0)) // Mon 2026-12-07 20:25
	if deps := g.upcomingDeparturesForDir(53, 7340, 0, afterLast, 180*time.Minute); len(deps) != 0 {
		t.Errorf("7340 dir 0 at 20:25 should have 0 departures, got %v", deps)
	}
	// And Dir 1 at 7340 (drop-off terminus) must have 0 boardable departures.
	midDay := time.UnixMilli(localTimeToUtcDate(2026, 11, 7, 12, 0, 0))
	if deps := g.upcomingDeparturesForDir(53, 7340, 1, midDay, 180*time.Minute); len(deps) != 0 {
		t.Errorf("7340 dir 1 (drop-off terminus) should have 0 boardable departures, got %v", deps)
	}

	// 2. Metro La Pau (19946) Dir 1 must resolve to PF08019210 (boardable Dir 1 origin),
	//    while Dir 0 (drop-off terminus) must return 0 boardable departures.
	if deps := g.upcomingDeparturesForDir(53, 19946, 1, midDay, 180*time.Minute); len(deps) == 0 {
		t.Errorf("19946 dir 1 (Metro La Pau) should return boardable departures via spatial fallback")
	}
	if deps := g.upcomingDeparturesForDir(53, 19946, 0, midDay, 180*time.Minute); len(deps) != 0 {
		t.Errorf("19946 dir 0 (drop-off terminus) should return 0 boardable departures, got %v", deps)
	}

	// 3. Montgat opposite-direction crosswalk stops (7198 Dir 1, 14353 Dir 0) and
	//    Badalona relocated stops (7189, 7190 Dir 1) must resolve in their own direction.
	for _, tc := range []struct {
		stopID int
		dirID  int
	}{
		{7198, 1},
		{14353, 0},
		{7189, 1},
		{7190, 1},
	} {
		if deps := g.upcomingDeparturesForDir(53, tc.stopID, tc.dirID, midDay, 180*time.Minute); len(deps) == 0 {
			t.Errorf("stop %d dir %d should resolve departures in its own direction", tc.stopID, tc.dirID)
		}
	}

	// 4. Weekday public holiday (Tue 2026-12-08 La Immaculada) must use Sunday/holiday
	//    service (5 trips: 08:15, 11:15, 14:15, 17:15, 20:15), NOT 20-trip weekday grid.
	loadHolidays("../src/data/holidays.json")
	t.Cleanup(func() {
		holidaysData = nil
		holidayCacheM.Lock()
		holidayCache = map[int]map[string]bool{}
		regionalHolidayCache = map[int]map[string]bool{}
		holidayCacheM.Unlock()
	})
	dec8Morning := time.UnixMilli(localTimeToUtcDate(2026, 11, 8, 8, 0, 0)) // Tue 2026-12-08 08:00
	holDeps := g.upcomingDeparturesForDir(53, 7340, 0, dec8Morning, 240*time.Minute)
	if len(holDeps) != 2 || holDeps[0].In(madrid).Format("15:04") != "08:15" || holDeps[1].In(madrid).Format("15:04") != "11:15" {
		t.Errorf("2026-12-08 (public holiday) expected [08:15, 11:15], got %v", holDeps)
	}
	// Mataró local holiday (Mon 2026-07-27 Les Santes) must NOT demote C-10 to Sunday service.
	jul27Morning := time.UnixMilli(localTimeToUtcDate(2026, 6, 27, 8, 0, 0))
	locHolDeps := g.upcomingDeparturesForDir(53, 7340, 0, jul27Morning, 180*time.Minute)
	if len(locHolDeps) < 3 {
		t.Errorf("2026-07-27 (Mataró-only local holiday) should keep weekday frequency, got %d deps", len(locHolDeps))
	}
}

func TestMovAtAndMovShapeAtGuards(t *testing.T) {
	// Empty stops in movAt returns 0, 0, 0 without panicking.
	if lat, lon, brg := movAt(movRoute{}, 1.0); lat != 0 || lon != 0 || brg != 0 {
		t.Fatalf("movAt(empty) = (%v, %v, %v), want (0, 0, 0)", lat, lon, brg)
	}

	// Mismatched ShapeCum length falls back to straight-line interpolation instead of panicking.
	stops := []movStop{{ID: 1, Lat: 41.50, Lon: 2.40, Km: 0}, {ID: 2, Lat: 41.52, Lon: 2.42, Km: 2}}
	badShapeRt := movRoute{
		Stops:      stops,
		Shape:      [][2]float64{{41.50, 2.40}, {41.51, 2.41}, {41.52, 2.42}},
		ShapeCum:   []float64{0}, // mismatched length
		ShapeAlong: []float64{0, 1000},
	}
	lat, lon, _ := movAt(badShapeRt, 1.0)
	if math.Abs(lat-41.51) > 1e-6 || math.Abs(lon-2.41) > 1e-6 {
		t.Fatalf("movAt with mismatched ShapeCum = (%v, %v), want (41.51, 2.41)", lat, lon)
	}

	// movShapeAt with empty shape returns 0, 0, 0.
	if lat, lon, brg := movShapeAt(nil, nil, 50); lat != 0 || lon != 0 || brg != 0 {
		t.Fatalf("movShapeAt(empty) = (%v, %v, %v), want (0, 0, 0)", lat, lon, brg)
	}

	// movShapeAt with single-point shape returns that point with bearing 0.
	if lat, lon, brg := movShapeAt([][2]float64{{41.53, 2.44}}, []float64{0}, 50); lat != 41.53 || lon != 2.44 || brg != 0 {
		t.Fatalf("movShapeAt(single) = (%v, %v, %v), want (41.53, 2.44, 0)", lat, lon, brg)
	}

	// movShapeAt with short cum returns first point with bearing 0.
	if lat, lon, brg := movShapeAt([][2]float64{{41.53, 2.44}, {41.54, 2.45}}, []float64{0}, 50); lat != 41.53 || lon != 2.44 || brg != 0 {
		t.Fatalf("movShapeAt(short cum) = (%v, %v, %v), want (41.53, 2.44, 0)", lat, lon, brg)
	}
}

func TestMovErrTextNilGuards(t *testing.T) {
	if got := movErrText(nil); got != "" {
		t.Fatalf("movErrText(nil) = %q, want empty string", got)
	}
	nilInner := &url.Error{Op: "Get", URL: "https://example.com", Err: nil}
	if got := movErrText(nilInner); got != nilInner.Error() {
		t.Fatalf("movErrText(url.Error{Err: nil}) = %q, want %q", got, nilInner.Error())
	}
	withInner := &url.Error{Op: "Get", URL: "https://example.com", Err: errors.New("timeout")}
	if got := movErrText(withInner); got != "timeout" {
		t.Fatalf("movErrText(url.Error{Err: timeout}) = %q, want %q", got, "timeout")
	}
	plain := errors.New("plain error")
	if got := movErrText(plain); got != "plain error" {
		t.Fatalf("movErrText(plain) = %q, want %q", got, "plain error")
	}
}

func TestGencatDSTAnchorAndDelayObservation(t *testing.T) {
	// Verify gtfsServiceDayRefDate on spring-forward, fall-back, and normal days.
	refCases := []struct {
		name string
		y    int
		m    time.Month
		d    int
		want time.Time
	}{
		{"spring-forward", 2026, time.March, 29, time.Date(2026, 3, 28, 22, 0, 0, 0, time.UTC)},
		{"fall-back", 2026, time.October, 25, time.Date(2026, 10, 24, 23, 0, 0, 0, time.UTC)},
		{"normal-summer", 2026, time.June, 14, time.Date(2026, 6, 13, 22, 0, 0, 0, time.UTC)},
	}
	for _, tc := range refCases {
		if got := gtfsServiceDayRefDate(tc.y, tc.m, tc.d); !got.Equal(tc.want) {
			t.Errorf("gtfsServiceDayRefDate(%s) = %v, want %v", tc.name, got.UTC(), tc.want)
		}
	}

	g := &gcData{
		Lines: []gcLine{{Code: "C-10", Directions: []gcDir{{
			DirectionID: 0,
			Stops:       []gcStop{{ID: "S1"}, {ID: "S2"}},
			Patterns:    []gcPattern{{Stops: []int{0, 1}}},
			Trips: []gcTrip{
				{Service: "ALL", Pattern: 0, Times: []string{"08:30:45", "09:00:00"}},
				{Service: "ALL", Pattern: 0, Times: []string{"09:15:00", "09:45:00"}},
				{Service: "ALL", Pattern: 0, Times: []string{"10:00:00", "10:30:00"}},
				{Service: "ALL", Pattern: 0, Times: []string{"25:15:30", "25:45:00"}},
				{Service: "ALL", Pattern: 0, Times: []string{"26:30:00", "27:00:00"}},
			},
		}}}},
		Services: map[string]gcService{
			"ALL": {Days: [7]int{1, 1, 1, 1, 1, 1, 1}, Start: "20260101", End: "20261231"},
		},
	}
	g.Crosswalk.LineIds = map[string]int{"C-10": 53}
	g.Crosswalk.Stops = map[string]struct {
		Gtfs string `json:"gtfs"`
		Code string `json:"code"`
	}{
		"7001": {Gtfs: "S1"},
		"7002": {Gtfs: "S2"},
	}
	g.index()

	dayCases := []struct {
		name string
		y    int
		m    time.Month
		d    int
	}{
		{"spring-forward 2026-03-29", 2026, time.March, 29},
		{"fall-back 2026-10-25", 2026, time.October, 25},
		{"normal control 2026-06-14", 2026, time.June, 14},
	}
	for _, tc := range dayCases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(tc.y, tc.m, tc.d, 8, 25, 0, 0, madrid)
			wantNext := time.Date(tc.y, tc.m, tc.d, 8, 30, 45, 0, madrid)
			gotNext, ok := g.nextDeparture(53, 7001, now)
			if !ok || !gotNext.Equal(wantNext) {
				t.Fatalf("nextDeparture = (%v, %v), want (%v, true)", gotNext.In(madrid), ok, wantNext)
			}

			// upcomingDeparturesForDir truncates st.sec to whole minutes.
			deps := g.upcomingDeparturesForDir(53, 7001, 0, now, 120*time.Minute)
			wantDeps := []time.Time{
				time.Date(tc.y, tc.m, tc.d, 8, 30, 0, 0, madrid),
				time.Date(tc.y, tc.m, tc.d, 9, 15, 0, 0, madrid),
				time.Date(tc.y, tc.m, tc.d, 10, 0, 0, 0, madrid),
			}
			if len(deps) != len(wantDeps) {
				t.Fatalf("upcomingDeparturesForDir len=%d (%v), want %d (%v)", len(deps), deps, len(wantDeps), wantDeps)
			}
			for i, w := range wantDeps {
				if !deps[i].Equal(w) {
					t.Errorf("upcomingDeparturesForDir[%d] = %v, want %v", i, deps[i].In(madrid), w)
				}
			}

			// nearestDepartureForDir matches the 09:15 trip (not a +/-60m shifted neighbor).
			expected := time.Date(tc.y, tc.m, tc.d, 9, 17, 0, 0, madrid)
			wantSched := time.Date(tc.y, tc.m, tc.d, 9, 15, 0, 0, madrid)
			matched, ok := g.nearestDepartureForDir(53, 7001, 0, expected, movDelayMaxEarly, movDelayMaxLate)
			if !ok || !matched.Equal(wantSched) {
				t.Fatalf("nearestDepartureForDir = (%v, %v), want (%v, true)", matched.In(madrid), ok, wantSched)
			}

			// observeDir records +120s against 09:15 (no phantom delay from adjacent trips).
			tr := newMovDelayTracker(t.TempDir())
			at := time.Date(tc.y, tc.m, tc.d, 9, 12, 0, 0, madrid)
			tr.observeDir(53, "C-10", 7001, 0, []float64{300}, nil, at, g)
			key := [3]int64{53, 7001, wantSched.Unix()}
			obs, ok := tr.byKey[key]
			if !ok {
				t.Fatalf("observeDir did not record observation for %v; got keys=%v", wantSched, tr.byKey)
			}
			if obs.Source != "gencat_gtfs" || obs.DelaySec != 120 {
				t.Fatalf("observeDir recorded Source=%q DelaySec=%d, want gencat_gtfs / 120", obs.Source, obs.DelaySec)
			}
		})
	}

	// Post-midnight (>= 24:00:00) service trips across DST transitions.
	nightCases := []struct {
		name         string
		queryUTC     time.Time
		wantNextUTC  time.Time
		wantTruncUTC time.Time
		expectedUTC  time.Time
		wantDelaySec int
	}{
		{
			// Service day 2026-03-28 (ref 2026-03-27T23:00:00Z): 26:30:00 -> 2026-03-29T01:30:00Z (03:30 CEST).
			name:         "spring-forward eve 26:30",
			queryUTC:     time.Date(2026, 3, 29, 1, 25, 0, 0, time.UTC),
			wantNextUTC:  time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC),
			wantTruncUTC: time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC),
			expectedUTC:  time.Date(2026, 3, 29, 1, 32, 0, 0, time.UTC),
			wantDelaySec: 120,
		},
		{
			// Service day 2026-03-29 (ref 2026-03-28T22:00:00Z): 25:15:30 -> 2026-03-29T23:15:30Z (2026-03-30 01:15:30 CEST).
			name:         "spring-forward day 25:15:30",
			queryUTC:     time.Date(2026, 3, 29, 23, 10, 0, 0, time.UTC),
			wantNextUTC:  time.Date(2026, 3, 29, 23, 15, 30, 0, time.UTC),
			wantTruncUTC: time.Date(2026, 3, 29, 23, 15, 0, 0, time.UTC),
			expectedUTC:  time.Date(2026, 3, 29, 23, 18, 0, 0, time.UTC),
			wantDelaySec: 180,
		},
		{
			// Service day 2026-10-24 (ref 2026-10-23T22:00:00Z): 26:30:00 -> 2026-10-25T00:30:00Z (first 02:30 CEST).
			name:         "fall-back eve 26:30",
			queryUTC:     time.Date(2026, 10, 25, 0, 25, 0, 0, time.UTC),
			wantNextUTC:  time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC),
			wantTruncUTC: time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC),
			expectedUTC:  time.Date(2026, 10, 25, 0, 31, 0, 0, time.UTC),
			wantDelaySec: 60,
		},
		{
			// Service day 2026-10-25 (ref 2026-10-24T23:00:00Z): 25:15:30 -> 2026-10-26T00:15:30Z (2026-10-26 01:15:30 CET).
			name:         "fall-back day 25:15:30",
			queryUTC:     time.Date(2026, 10, 26, 0, 10, 0, 0, time.UTC),
			wantNextUTC:  time.Date(2026, 10, 26, 0, 15, 30, 0, time.UTC),
			wantTruncUTC: time.Date(2026, 10, 26, 0, 15, 0, 0, time.UTC),
			expectedUTC:  time.Date(2026, 10, 26, 0, 17, 0, 0, time.UTC),
			wantDelaySec: 120,
		},
	}
	for _, tc := range nightCases {
		t.Run(tc.name, func(t *testing.T) {
			gotNext, ok := g.nextDeparture(53, 7001, tc.queryUTC)
			if !ok || !gotNext.Equal(tc.wantNextUTC) {
				t.Fatalf("nextDeparture = (%v, %v), want (%v, true)", gotNext.UTC(), ok, tc.wantNextUTC)
			}
			deps := g.upcomingDeparturesForDir(53, 7001, 0, tc.queryUTC, 30*time.Minute)
			if len(deps) != 1 || !deps[0].Equal(tc.wantTruncUTC) {
				t.Fatalf("upcomingDeparturesForDir = %v, want [%v]", deps, tc.wantTruncUTC)
			}
			matched, ok := g.nearestDepartureForDir(53, 7001, 0, tc.expectedUTC, movDelayMaxEarly, movDelayMaxLate)
			if !ok || !matched.Equal(tc.wantTruncUTC) {
				t.Fatalf("nearestDepartureForDir = (%v, %v), want (%v, true)", matched.UTC(), ok, tc.wantTruncUTC)
			}
			tr := newMovDelayTracker(t.TempDir())
			tr.observeDir(53, "C-10", 7001, 0, []float64{120}, nil, tc.expectedUTC.Add(-2*time.Minute), g)
			obs, ok := tr.byKey[[3]int64{53, 7001, tc.wantTruncUTC.Unix()}]
			if !ok || obs.DelaySec != tc.wantDelaySec {
				t.Fatalf("observeDir = (%+v, %v), want DelaySec=%d", obs, ok, tc.wantDelaySec)
			}
		})
	}
}

func TestGencatBundledC10DSTTransitions(t *testing.T) {
	g := loadTestGencat(t)
	// Hospital de Mataró (7340) Dir 0 Sunday C-10 departures: 08:15, 11:15, ...
	sundays := []struct {
		name string
		y    int
		m    time.Month
		d    int
	}{
		{"spring-forward Sunday 2026-03-29", 2026, time.March, 29},
		{"fall-back Sunday 2026-10-25", 2026, time.October, 25},
		{"normal Sunday 2026-06-14", 2026, time.June, 14},
	}
	for _, tc := range sundays {
		t.Run(tc.name, func(t *testing.T) {
			morning := time.Date(tc.y, tc.m, tc.d, 8, 0, 0, 0, madrid)
			wantNext0815 := time.Date(tc.y, tc.m, tc.d, 8, 15, 34, 0, madrid)
			want0815 := time.Date(tc.y, tc.m, tc.d, 8, 15, 0, 0, madrid)
			want1115 := time.Date(tc.y, tc.m, tc.d, 11, 15, 0, 0, madrid)

			next, ok := g.nextDeparture(53, 7340, morning)
			if !ok || !next.Equal(wantNext0815) {
				t.Fatalf("nextDeparture = (%v, %v), want (%v, true)", next.In(madrid), ok, wantNext0815)
			}

			deps := g.upcomingDeparturesForDir(53, 7340, 0, morning, 240*time.Minute)
			if len(deps) != 2 || !deps[0].Equal(want0815) || !deps[1].Equal(want1115) {
				t.Fatalf("upcomingDeparturesForDir = %v, want [%v, %v]", deps, want0815, want1115)
			}

			expected := time.Date(tc.y, tc.m, tc.d, 8, 17, 0, 0, madrid)
			matched, ok := g.nearestDepartureForDir(53, 7340, 0, expected, movDelayMaxEarly, movDelayMaxLate)
			if !ok || !matched.Equal(want0815) {
				t.Fatalf("nearestDepartureForDir = (%v, %v), want (%v, true)", matched.In(madrid), ok, want0815)
			}

			tr := newMovDelayTracker(t.TempDir())
			tr.observeDir(53, "C-10", 7340, 0, []float64{300}, nil, time.Date(tc.y, tc.m, tc.d, 8, 12, 0, 0, madrid), g)
			obs, ok := tr.byKey[[3]int64{53, 7340, want0815.Unix()}]
			if !ok || obs.Source != "gencat_gtfs" || obs.DelaySec != 120 {
				t.Fatalf("observeDir = (%+v, %v), want gencat_gtfs DelaySec=120", obs, ok)
			}
		})
	}
}

func TestGencatFindRepresentativeDateCalendarWalkAndPastFallback(t *testing.T) {
	newSyntheticGC := func(services map[string]gcService, trips []gcTrip) *gcData {
		g := &gcData{
			Services: services,
			Lines: []gcLine{
				{
					Code: "C-10",
					Directions: []gcDir{
						{
							DirectionID: 0,
							Trips:       trips,
						},
					},
				},
			},
			added:   map[string]map[string]bool{},
			removed: map[string]map[string]bool{},
			times:   map[[4]int][]gcStopTime{},
			lineSvc: map[int]map[string]bool{53: {}},
			effDate: map[[2]string]string{},
		}
		g.byMovLine = map[int]*gcLine{53: &g.Lines[0]}
		for id, s := range g.Services {
			g.lineSvc[53][id] = true
			if len(s.Added) > 0 {
				m := map[string]bool{}
				for _, d := range s.Added {
					m[d] = true
				}
				g.added[id] = m
			}
			if len(s.Removed) > 0 {
				m := map[string]bool{}
				for _, d := range s.Removed {
					m[d] = true
				}
				g.removed[id] = m
			}
		}
		return g
	}

	t.Run("unknown_line_returns_empty", func(t *testing.T) {
		g := newSyntheticGC(nil, nil)
		if got := g.findRepresentativeDate(999, time.Date(2026, 3, 2, 10, 0, 0, 0, madrid)); got != "" {
			t.Fatalf("expected empty for unknown line, got %q", got)
		}
	})

	t.Run("calendar_range_before_start_forward_walk", func(t *testing.T) {
		// Target: Monday 2026-01-05 (before Start=20260110).
		// Anchor starts at 20260110 (Sat) and walks forward (+1) to Monday 20260112.
		g := newSyntheticGC(map[string]gcService{
			"S1": {Days: [7]int{1, 0, 0, 0, 0, 0, 0}, Start: "20260110", End: "20260125"},
		}, []gcTrip{
			{Service: json.Number("S1")},
		})
		want := time.Date(2026, 1, 5, 10, 0, 0, 0, madrid)
		if got := g.findRepresentativeDate(53, want); got != "20260112" {
			t.Fatalf("forward calendar walk = %q, want 20260112", got)
		}
	})

	t.Run("calendar_range_after_end_backward_walk_and_past_only_fallback", func(t *testing.T) {
		// Target: Wednesday 2026-06-10 (after all service End dates -> past-only fallback).
		// S1 has 1 trip (last Wed 20260429); S2 has 3 trips (last Wed 20260527);
		// S3 adds 4 older Wednesdays so >4 past candidates test the reverse top-4 slice.
		g := newSyntheticGC(map[string]gcService{
			"S1": {Days: [7]int{0, 0, 1, 0, 0, 0, 0}, Start: "20260401", End: "20260430"},
			"S2": {Days: [7]int{0, 0, 1, 0, 0, 0, 0}, Start: "20260501", End: "20260531"},
			"S3": {Added: []string{"20260304", "20260311", "20260318", "20260325"}},
		}, []gcTrip{
			{Service: json.Number("S1")},
			{Service: json.Number("S2")},
			{Service: json.Number("S2")},
			{Service: json.Number("S2")},
			{Service: json.Number("S3")},
		})
		want := time.Date(2026, 6, 10, 10, 0, 0, 0, madrid)
		if got := g.findRepresentativeDate(53, want); got != "20260527" {
			t.Fatalf("backward calendar walk + past-only fallback = %q, want 20260527", got)
		}
	})

	t.Run("future_more_than_four_candidates_capped", func(t *testing.T) {
		// 5 future Mondays in Added: ordered[:4] should be evaluated and pick the one with most trips.
		g := newSyntheticGC(map[string]gcService{
			"S1": {Added: []string{"20260209", "20260216", "20260223", "20260302", "20260309"}},
			"S2": {Added: []string{"20260216"}},
		}, []gcTrip{
			{Service: json.Number("S1")},
			{Service: json.Number("S2")},
			{Service: json.Number("S2")},
		})
		want := time.Date(2026, 2, 2, 10, 0, 0, 0, madrid)
		if got := g.findRepresentativeDate(53, want); got != "20260216" {
			t.Fatalf("future >4 candidates = %q, want 20260216", got)
		}
	})
}

func TestGencatDirIDForRoute(t *testing.T) {
	g := &gcData{
		Lines: []gcLine{
			{
				Code: "C-10",
				Directions: []gcDir{
					{DirectionID: 9, Stops: []gcStop{{Lat: 41.54, Lon: 2.44}}}, // <2 stops, ignored
					{
						DirectionID: 0,
						Stops: []gcStop{
							{Lat: 41.5400, Lon: 2.4400},
							{Lat: 41.4500, Lon: 2.2500},
						},
					},
					{
						DirectionID: 1,
						Stops: []gcStop{
							{Lat: 41.4500, Lon: 2.2500},
							{Lat: 41.5400, Lon: 2.4400},
						},
					},
				},
			},
			{
				Code: "C-20",
				Directions: []gcDir{
					{
						DirectionID: 1,
						Stops: []gcStop{
							{Lat: 41.4500, Lon: 2.2500},
							{Lat: 41.5400, Lon: 2.4400},
						},
					},
				},
			},
		},
	}
	g.byMovLine = map[int]*gcLine{53: &g.Lines[0], 57: &g.Lines[1]}

	fwd := movRoute{LineID: 53, Stops: []movStop{{Lat: 41.5401, Lon: 2.4401}, {Lat: 41.4501, Lon: 2.2501}}}
	rev := movRoute{LineID: 53, Stops: []movStop{{Lat: 41.4501, Lon: 2.2501}, {Lat: 41.5401, Lon: 2.4401}}}
	oneStop := movRoute{LineID: 53, Stops: []movStop{{Lat: 41.5401, Lon: 2.4401}}}

	if got := g.dirIDForRoute(999, fwd); got != -1 {
		t.Fatalf("unknown line: got %d, want -1", got)
	}
	if got := g.dirIDForRoute(53, oneStop); got != -1 {
		t.Fatalf("<2 stops: got %d, want -1", got)
	}
	if got := g.dirIDForRoute(53, fwd); got != 0 {
		t.Fatalf("forward route: got %d, want 0", got)
	}
	if got := g.dirIDForRoute(53, rev); got != 1 {
		t.Fatalf("reverse route: got %d, want 1", got)
	}
	// Line 57 only has reverse direction -> forward route has no same-direction match (-2).
	if got := g.dirIDForRoute(57, fwd); got != -2 {
		t.Fatalf("opposite-only line: got %d, want -2", got)
	}
}

func TestGencatMovDueFuncAndEnrich(t *testing.T) {
	gcOnce.Do(func() {})
	prevLoaded := gcLoaded
	t.Cleanup(func() {
		gcLoaded = prevLoaded
	})

	now := time.UnixMilli(localTimeToUtcDate(2026, 10, 28, 10, 0, 0))
	shape := [][2]float64{{41.5400, 2.4400}, {41.5300, 2.4300}, {41.5200, 2.4200}}
	static := &movStatic{
		FetchedAt: now,
		Lines:     map[int]movLine{53: {ID: 53, Code: "C-10"}},
		Routes: map[int][]movRoute{
			53: {{
				LineID:   53,
				Trayecto: 1,
				Stops: []movStop{
					{ID: 7001, Lat: 41.5400, Lon: 2.4400, Km: 0},
					{ID: 7002, Lat: 41.5200, Lon: 2.4200, Km: 2.5},
				},
			}},
		},
	}

	// 1. When gencat is not loaded: movDueFunc returns nil, gencatEnrich returns input unchanged.
	gcLoaded = nil
	if fn := movDueFunc(7001, now); fn != nil {
		t.Fatalf("expected nil movDueFunc when gcLoaded == nil")
	}
	if got := gencatEnrich(static); got != static {
		t.Fatalf("expected gencatEnrich to return original static when gcLoaded == nil")
	}
	if attr := movAttributionText(); attr != movAttribution {
		t.Fatalf("expected plain movAttribution when gcLoaded == nil, got %q", attr)
	}

	// 2. When gencat is loaded: movDueFunc returns lookup closure and gencatEnrich populates shapes on a copy.
	g := loadTestGencat(t)
	g.byMovLine[53].Directions = append(g.byMovLine[53].Directions, gcDir{
		DirectionID: 99,
		Shapes:      [][][2]float64{shape},
	})
	gcLoaded = g

	if gencatEnrich(nil) != nil {
		t.Fatalf("expected gencatEnrich(nil) == nil")
	}
	fn := movDueFunc(7001, now)
	if fn == nil {
		t.Fatalf("expected non-nil movDueFunc when gcLoaded != nil")
	}
	next, ok := fn(53)
	if !ok || next.IsZero() || next.Before(now) {
		t.Fatalf("movDueFunc(7001)(53) = (%v, %v), want upcoming departure", next, ok)
	}
	if attr := movAttributionText(); !strings.Contains(attr, "Generalitat de Catalunya") {
		t.Fatalf("expected Generalitat credit in movAttributionText, got %q", attr)
	}

	enriched := gencatEnrich(static)
	if enriched == static {
		t.Fatalf("expected gencatEnrich to return a new *movStatic copy")
	}
	if len(static.Routes[53][0].Shape) != 0 {
		t.Fatalf("gencatEnrich mutated original static in place")
	}
	if len(enriched.Routes[53][0].Shape) != 3 || len(enriched.Routes[53][0].ShapeAlong) != 2 || len(enriched.Routes[53][0].ShapeCum) != 3 {
		t.Fatalf("expected enriched route shape/along/cum, got shape=%d along=%d cum=%d",
			len(enriched.Routes[53][0].Shape), len(enriched.Routes[53][0].ShapeAlong), len(enriched.Routes[53][0].ShapeCum))
	}
}

// gcTestTrip is a trip of one service, for a departure put in the cache by hand.
func gcTestTrip(service string) *gcTrip { return &gcTrip{Service: json.Number(service)} }

// A departure cached for a stop follows its trip's notes: a date added runs
// although the service does not, a date removed does not although it does.
func TestGencatStopTimeNotes(t *testing.T) {
	g := &gcData{Services: map[string]gcService{"7": {Days: [7]int{1, 1, 1, 1, 1, 1, 1}, Start: "20260101", End: "20261231"}}}
	st := gcStopTime{trip: &gcTrip{Service: "7", NoteAdded: []string{"20270102"}, NoteRemoved: []string{"20261224"}}}
	for date, want := range map[string]bool{"20261223": true, "20261224": false, "20270102": true, "20270103": false} {
		if st.runsOn(g, date) != want {
			t.Errorf("%s: %v, want %v", date, !want, want)
		}
	}
}
