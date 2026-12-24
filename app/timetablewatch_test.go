package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// watchFeed is a network of lines, each with trips every given weekday between
// two dates. The dates of a service can be listed instead of its weekdays.
type watchFeed struct {
	lines, trips int
	weekdays     string // calendar.txt's seven columns
	from, to     string
	company      string
}

func (f watchFeed) files() map[string]string {
	routes, trips, times := "route_id,agency_id,route_short_name,route_type\n", "route_id,service_id,trip_id,direction_id\n", "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n"
	for l := range f.lines {
		routes += fmt.Sprintf("R%d,%s,L%d,3\n", l, f.company, l)
		for n := range f.trips {
			trips += fmt.Sprintf("R%d,S,T%d_%d,0\n", l, l, n)
			times += fmt.Sprintf("T%d_%d,%02d:00:00,%02d:00:00,A,1\nT%d_%d,%02d:30:00,%02d:30:00,B,2\n", l, n, 8+n, 8+n, l, n, 8+n, 8+n)
		}
	}
	return map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\n" + f.company + ",Company,https://example.org,Europe/Madrid\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon\nA,A,41.5,2.4\nB,B,41.6,2.5\n",
		"routes.txt":     routes,
		"trips.txt":      trips,
		"stop_times.txt": times,
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS," + f.weekdays + "," + f.from + "," + f.to + "\n",
	}
}

func atNoon(t *testing.T, date string) time.Time {
	t.Helper()
	d, err := time.ParseInLocation("20060102", date, madrid)
	if err != nil {
		t.Fatal(err)
	}
	return d.Add(12 * time.Hour)
}

func freezeRefresh(t *testing.T, at time.Time) {
	t.Helper()
	real := gtfsRefreshNow
	gtfsRefreshNow = func() time.Time { return at }
	t.Cleanup(func() { gtfsRefreshNow = real })
}

func services(rows ...serviceWeek) map[string]*serviceDays {
	out := map[string]*serviceDays{}
	for i, w := range rows {
		out[fmt.Sprintf("S%d", i)] = &serviceDays{weeks: []serviceWeek{w}, added: map[string]bool{}, removed: map[string]bool{}}
	}
	return out
}

func networkLines(service, company string, mode, lines, trips int) (out []routeService) {
	for i := range lines {
		r := fmt.Sprintf("%s-%d-%d", company, mode, i)
		out = append(out, routeService{route: r, name: r, company: company, service: service, trips: trips, mode: mode})
	}
	return out
}

var (
	everyDay   = [7]bool{true, true, true, true, true, true, true}
	workdays   = [7]bool{false, true, true, true, true, true, false}
	sundayOnly = [7]bool{true}
)

func holeDates(holes []timetableHole) (out []string) {
	for _, h := range holes {
		out = append(out, h.date)
	}
	return out
}

// TMB's file of 21 December 2026: the metro runs every day, the buses have a
// weekday and a Sunday service and no Saturday one until August.
func TestTimetableHoleOnEverySaturday(t *testing.T) {
	loadHolidays("../src/data/holidays.json")
	from, to := "20261221", "20270817"
	s := services(serviceWeek{everyDay, from, to}, serviceWeek{workdays, from, to}, serviceWeek{sundayOnly, from, to})
	s["S2"].added["20261226"] = true
	lines := slices.Concat(networkLines("S0", "", 1, 10, 300), networkLines("S1", "", 3, 97, 120), networkLines("S2", "", 3, 97, 70))
	got := findTimetableHoles(s, lines, from, to)
	if len(got) != 32 {
		t.Fatalf("%d holes, want the 32 ordinary Saturdays: %v", len(got), holeDates(got))
	}
	first := got[0]
	if first.date != "20270102" || first.kind != holeNone || first.mode != 3 || first.lines != 97 || first.normal != 97*70 {
		t.Fatalf("first hole = %+v, want no buses on 2 January", first)
	}
	for _, h := range got {
		if atNoon(t, h.date).Weekday() != time.Saturday {
			t.Fatalf("%s is no Saturday", h.date)
		}
	}
}

func TestTimetableHoleOfAWeek(t *testing.T) {
	loadHolidays("../src/data/holidays.json")
	from, to := "20270201", "20270430"
	s := services(serviceWeek{workdays, from, to}, serviceWeek{workdays, from, to})
	for _, d := range []string{"20270308", "20270309", "20270310"} {
		s["S0"].removed[d] = true
	}
	// Two companies: the hole of one is found though the other runs.
	got := findTimetableHoles(s, append(networkLines("S0", "a", 3, 8, 10), networkLines("S1", "b", 3, 40, 10)...), from, to)
	if want := []string{"20270308", "20270309", "20270310"}; !slices.Equal(holeDates(got), want) || got[0].company != "a" {
		t.Fatalf("holes = %+v, want company a on %v", got, want)
	}
}

func TestWhatIsNoTimetableHole(t *testing.T) {
	loadHolidays("../src/data/holidays.json")
	from, to := "20261201", "20270430"
	t.Run("a network of working days", func(t *testing.T) {
		if got := findTimetableHoles(services(serviceWeek{workdays, from, to}), networkLines("S0", "", 3, 30, 10), from, to); len(got) > 0 {
			t.Fatalf("holes = %v", holeDates(got))
		}
	})
	t.Run("public holidays", func(t *testing.T) {
		s := services(serviceWeek{everyDay, from, to})
		for _, d := range []string{"20261225", "20270101"} {
			s["S0"].removed[d] = true
		}
		if got := findTimetableHoles(s, networkLines("S0", "", 3, 30, 10), from, to); len(got) > 0 {
			t.Fatalf("holes = %v", holeDates(got))
		}
	})
	t.Run("a line or two that stop", func(t *testing.T) {
		s := services(serviceWeek{everyDay, from, to}, serviceWeek{everyDay, from, "20270131"})
		lines := append(networkLines("S0", "", 3, 30, 10), networkLines("S1", "x", 3, 2, 10)...)
		if got := findTimetableHoles(s, lines, from, to); len(got) > 0 {
			t.Fatalf("holes = %v", holeDates(got))
		}
	})
}

func TestWatchIsReadBack(t *testing.T) {
	freezeTrackerClock(t, atNoon(t, "20261224").UnixMilli())
	loadHolidays("../src/data/holidays.json")
	dir := t.TempDir()
	f := watchFeed{lines: 6, trips: 4, weekdays: "1,1,1,1,1,1,1", from: "20261201", to: "20270430", company: "C"}
	files := f.files()
	files["calendar_dates.txt"] = "service_id,date,exception_type\nS,20270210,2\n"
	files["routes.txt"] += "OLD,C,Old,3\n"
	files["trips.txt"] += "OLD,O,T_old,0\n"
	files["stop_times.txt"] += "T_old,08:00:00,08:00:00,A,1\nT_old,08:30:00,08:30:00,B,2\n"
	files["calendar.txt"] += "O,1,1,1,1,1,0,0,20261201,20261220\n"
	tt, _ := importRailPlanTestTimetable(t, dir, "watch", files)
	ctx := context.Background()
	w := tt.watch(ctx)
	if !w.missing("l3", atNoon(t, "20270210")) || w.missing("L3", atNoon(t, "20270211")) {
		t.Fatalf("holes = %+v, want 10 February only", w.holes)
	}
	// Its last day is the last one it runs, a Friday, not the end of the file.
	if got := w.ended("Old", atNoon(t, "20270115")); got != "20261218" {
		t.Fatalf("Old ended %q, want 20261218", got)
	}
	if got := w.ended("L1", atNoon(t, "20270115")); got != "" {
		t.Fatalf("L1 ended %q, want it running", got)
	}
	entry := O("agencyId", "watch")
	tt.addWatch(ctx, entry, atNoon(t, "20270105"), "20270430")
	if got := toJSON(entry.Get("holes")); string(got) != `[{"kind":"none","mode":"bus","company":"Company","lines":6,"trips":0,"normalTrips":24,"dates":["2027-02-10"]}]` {
		t.Fatalf("holes on the health page = %s", got)
	}
	entry = O("agencyId", "watch")
	tt.addWatch(ctx, entry, atNoon(t, "20261210"), "20270430")
	if got := toJSON(entry.Get("linesEnding")); string(got) != `[{"date":"2026-12-18","lines":["Old"]}]` {
		t.Fatalf("lines ending = %s", got)
	}
	if got := timetableWarning(ctx, tt, atNoon(t, "20261212")); !strings.Contains(got, "no bus trips on 1 days from 20270210") || !strings.Contains(got, "1 lines end on 20261218") {
		t.Fatalf("warning = %q", got)
	}
}

// A new timetable that is much worse is not used, and says so; a good one is.
func TestMuchWorseTimetableIsNotUsed(t *testing.T) {
	loadHolidays("../src/data/holidays.json")
	day := atNoon(t, "20270201")
	good := watchFeed{lines: 28, trips: 4, weekdays: "1,1,1,1,1,1,1", from: "20270101", to: "20270630", company: "C"}
	half := good
	half.lines = 14
	few := good
	few.trips = 2
	later := good
	later.from = "20270209"
	last := good
	last.to = "20270203"
	for _, c := range []struct {
		name      string
		ours, new watchFeed
		since     time.Duration // how long it has been kept already
		reason    string
	}{
		{"half the lines", good, half, 0, "lines"},
		{"half the trips", good, few, 0, "trips"},
		{"a week without trips", good, later, 0, "days"},
		{"the same", good, good, 0, ""},
		{"better", half, good, 0, ""},
		{"ours is about to end", last, good, 0, ""},
		{"half the lines, day 13", good, half, 13 * 24 * time.Hour, "lines"},
		{"half the lines, day 15", good, half, 15 * 24 * time.Hour, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("ARRIBO_GTFS_DIR", t.TempDir())
			freezeRefresh(t, day)
			zips := t.TempDir()
			for name, f := range map[string]watchFeed{"ours": c.ours, "new": c.new} {
				writeTestZip(t, filepath.Join(zips, name), f.files())
			}
			src := rtSource{AgencyID: "guarded"}
			db := gtfsTimetablePath(src.AgencyID)
			if err := refreshTimetableWithZip(context.Background(), src, filepath.Join(zips, "ours")); err != nil {
				t.Fatal(err)
			}
			if c.since > 0 {
				if err := keepTimetable(db, nil, keptTimetable{Since: day.Add(-c.since)}); err == nil {
					t.Fatal("kept without an error")
				}
			}
			err := refreshTimetableWithZip(context.Background(), src, filepath.Join(zips, "new"))
			var kept errTimetableKept
			if errors.As(err, &kept) != (c.reason != "") || kept.Reason != c.reason || err != nil && c.reason == "" {
				t.Fatalf("err = %v, want reason %q", err, c.reason)
			}
			have, err := loadAhead(context.Background(), db, day)
			if err != nil {
				t.Fatal(err)
			}
			want := c.new
			if c.reason != "" {
				want = c.ours
			}
			if have.lines != want.lines {
				t.Fatalf("%d lines in use, want %d", have.lines, want.lines)
			}
			entry := O()
			addKept(entry, src.AgencyID)
			if _, marked := entry.Get("kept").(*Obj); marked != (c.reason != "") {
				t.Fatalf("health entry = %s", toJSON(entry))
			}
			if left, _ := filepath.Glob(filepath.Join(gtfsDir(), "*.tmp-*")); len(left) > 0 {
				t.Fatalf("files left behind: %v", left)
			}
			if c.reason != "" {
				if k := readKept(db); c.since > 0 && !k.Since.Equal(day.Add(-c.since)) {
					t.Fatalf("kept since %v, want the first day", k.Since)
				}
				if fi, err := os.Stat(db); err != nil || time.Since(fi.ModTime()) > time.Minute {
					t.Fatal("it is asked for again every hour")
				}
			}
		})
	}
}

// The planner says which operator it has nothing of, and rides on another day's
// times are never sure ones.
func TestPlannerSaysWhatTheTimetableLacks(t *testing.T) {
	freezeTrackerClock(t, atNoon(t, "20261224").UnixMilli())
	loadHolidays("../src/data/holidays.json")
	files := watchFeed{lines: 6, trips: 4, weekdays: "1,1,1,1,1,1,1", from: "20261201", to: "20270430", company: "C"}.files()
	files["calendar_dates.txt"] = "service_id,date,exception_type\nS,20270210,2\n"
	k := setupRailPlanTestEnv(t, "fgc", files)
	ask := func(date string) *Obj {
		res, err := k.railPlanOp(t.Context(), O(
			"from", O("name", "A", "lat", 41.5005, "lon", 2.4, "hasPoint", true, "explicitPoint", true),
			"to", O("name", "B", "lat", 41.6005, "lon", 2.5, "hasPoint", true, "explicitPoint", true),
			"departUnix", float64(atNoon(t, date).Add(-5*time.Hour).Unix()),
			"walkingSpeed", 80.0, "maxWalkingDistance", 2000.0, "preference", "fastest"))
		if err != nil {
			t.Fatal(err)
		}
		return res.(*Obj)
	}
	marks := func(plan *Obj) (out []string) {
		for _, it := range plan.Arr("itineraries") {
			for _, l := range it.(*Obj).Arr("legs") {
				mark := ""
				if leg := l.(*Obj); leg.Has("holiday") {
					mark = leg.Str("holiday")
				}
				if !slices.Contains(out, mark) {
					out = append(out, mark)
				}
			}
		}
		return out
	}
	for _, c := range []struct {
		name, date      string
		marks           []string
		expired, absent int
	}{
		{"an ordinary day", "20270209", []string{""}, 0, 0},
		{"a day it lacks", "20270210", nil, 0, 1},
		{"it ended last week", "20270505", []string{rideEnded}, 0, 0},
		{"months after its end", "20270615", []string{rideEnded}, 0, 0},
	} {
		plan := ask(c.date)
		if got := marks(plan); !slices.Equal(got, c.marks) || len(plan.Arr("expired")) != c.expired || len(plan.Arr("missing")) != c.absent {
			t.Errorf("%s: marks %q, expired %v, missing %v", c.name, got, plan.Arr("expired"), plan.Arr("missing"))
		}
	}
	plan := O("error", "none", "itineraries", []any{})
	sayLeftOut(plan, railAnswer{missing: []any{"TMB (bus)"}})
	if plan.Str("message") != railMissingText+": TMB (bus)." || plan.Has("error") {
		t.Errorf("with no route: %s", toJSON(plan))
	}
	plan = O("itineraries", []any{O()})
	sayLeftOut(plan, railAnswer{expired: []any{"X"}, missing: []any{"Y"}})
	if got := string(toJSON(plan.Get("leftOut"))); got != `[{"reason":"expired","names":["X"]},{"reason":"missing","names":["Y"]}]` {
		t.Errorf("leftOut = %s", got)
	}
}

// Sant Cugat's lines are missing from the ATM's file since 22 December 2026: the
// one of the day before, which comes with Arribo, is used until it ends.
func TestBundledTimetableIsUsedWhileTheFileLacksItsLines(t *testing.T) {
	loadHolidays("../src/data/holidays.json")
	oldRoot := appRoot
	appRoot = ".."
	t.Cleanup(func() { appRoot = oldRoot })
	src := rtSource{AgencyID: movSarbusAgencyID, staticRouteFilter: movSarbusFilter, bundle: movSarbusBundle}
	small := watchFeed{lines: 1, trips: 4, weekdays: "1,1,1,1,1,1,1", from: "20261201", to: "20270630", company: "SAB_1"}
	whole := small
	whole.lines, whole.trips = 28, 40
	others := small
	others.company = "XYZ_1"
	for _, c := range []struct {
		name, day string
		file      watchFeed
		bundled   bool
	}{
		{"one line in the file", "20261224", small, true},
		{"no line in the file", "20261224", others, true},
		{"the file is whole again", "20261224", whole, false},
		{"the bundled one has ended", "20270401", small, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("ARRIBO_GTFS_DIR", t.TempDir())
			freezeRefresh(t, atNoon(t, c.day))
			zip := filepath.Join(t.TempDir(), "file")
			writeTestZip(t, zip, c.file.files())
			for range 2 { // the second time it takes the place of itself
				if err := refreshTimetableWithZip(t.Context(), src, zip); err != nil {
					t.Fatal(err)
				}
			}
			db := gtfsTimetablePath(src.AgencyID)
			tt, err := openRtTimetable(db)
			if err != nil {
				t.Fatal(err)
			}
			defer tt.db.Close()
			var lines int
			var valldoreix string
			_ = tt.db.QueryRow(`SELECT COUNT(*) FROM routes`).Scan(&lines)
			_ = tt.db.QueryRow(`SELECT route_id FROM routes WHERE short_name LIKE '%V1'`).Scan(&valldoreix)
			if want := map[bool]int{true: 25, false: c.file.lines}[c.bundled]; lines != want {
				t.Errorf("%d lines, want %d", lines, want)
			}
			if c.bundled && valldoreix != "441" {
				t.Errorf("V1 has the id %q, want Moventis' own number", valldoreix)
			}
			if kept := readKept(db); (kept != nil) != c.bundled {
				t.Errorf("kept = %+v", kept)
			}
			// Not asked for every hour while it is not used.
			if _, hourly := gtfsConditionalValidators(t.Context(), src.AgencyID, db, gtfsRefreshNow()); hourly && c.bundled {
				t.Error("a file that is not used is asked for every hour")
			}
			if left, _ := filepath.Glob(filepath.Join(gtfsDir(), "*.tmp-*")); len(left) > 0 {
				t.Errorf("files left behind: %v", left)
			}
		})
	}
}
