package main

import (
	"encoding/json"
	"math"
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
	if len(g.byMovLine) != 7 {
		t.Fatalf("lines joined to moventis ids: %d, want 7", len(g.byMovLine))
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
		matched, ok := g.nearestDeparture(53, tc.stopID, thu(tc.h, tc.m), movDelayMaxEarly, movDelayMaxLate)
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

func TestGencatDSTTransitions(t *testing.T) {
	g := &gcData{
		Services: map[string]gcService{
			"1": {Days: [7]int{1, 1, 1, 1, 1, 1, 1}, Start: "20260101", End: "20261231"},
		},
		Lines: []gcLine{
			{
				Code: "C-10",
				Directions: []gcDir{
					{
						DirectionID: 0,
						Stops: []gcStop{
							{ID: "gtfs-7001", Code: "7001", Name: "Stop A"},
							{ID: "gtfs-7002", Code: "7002", Name: "Stop B"},
						},
						Patterns: []gcPattern{{Trips: 3, Stops: []int{0, 1}}},
						Trips: []gcTrip{
							{Service: json.Number("1"), Pattern: 0, Times: []string{"08:15:00", "08:45:00"}},
							{Service: json.Number("1"), Pattern: 0, Times: []string{"09:00:00", "09:30:00"}},
							{Service: json.Number("1"), Pattern: 0, Times: []string{"10:30:00", "11:00:00"}},
						},
					},
				},
			},
		},
	}
	g.Crosswalk.LineIds = map[string]int{"C-10": 53}
	g.Crosswalk.Stops = map[string]struct {
		Gtfs string `json:"gtfs"`
		Code string `json:"code"`
	}{
		"7001": {Gtfs: "gtfs-7001", Code: "7001"},
		"7002": {Gtfs: "gtfs-7002", Code: "7002"},
	}
	g.index()

	for _, tc := range []struct {
		name  string
		year  int
		month time.Month
		day   int
	}{
		{"spring-forward 2026-03-29", 2026, time.March, 29},
		{"fall-back 2026-10-25", 2026, time.October, 25},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(tc.year, tc.month, tc.day, 8, 0, 0, 0, madrid)

			next, ok := g.nextDeparture(53, 7001, now)
			if !ok {
				t.Fatalf("nextDeparture returned ok=false")
			}
			wantNext := time.Date(tc.year, tc.month, tc.day, 8, 15, 0, 0, madrid)
			if !next.Equal(wantNext) {
				t.Fatalf("nextDeparture = %v, want %v", next.In(madrid), wantNext)
			}

			upcoming := g.upcomingDeparturesForDir(53, 7001, 0, now, 3*time.Hour)
			wantTimes := []string{"08:15", "09:00", "10:30"}
			if len(upcoming) != len(wantTimes) {
				t.Fatalf("upcomingDeparturesForDir len = %d (%v), want %d", len(upcoming), upcoming, len(wantTimes))
			}
			for i, want := range wantTimes {
				if got := upcoming[i].In(madrid).Format("15:04"); got != want {
					t.Errorf("upcoming[%d] = %s (%v), want %s", i, got, upcoming[i].In(madrid), want)
				}
			}

			expected := time.Date(tc.year, tc.month, tc.day, 8, 20, 0, 0, madrid)
			nearest, ok := g.nearestDepartureForDir(53, 7001, 0, expected, 10*time.Minute, 15*time.Minute)
			if !ok || !nearest.Equal(wantNext) {
				t.Fatalf("nearestDepartureForDir = %v (ok=%v), want %v", nearest.In(madrid), ok, wantNext)
			}
		})
	}
}
