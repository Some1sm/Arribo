package main

// Planner trips on small cuts of the operators' own timetables
// (testdata/planner, made by scripts/planner_fixtures.js). One case for each
// fault the 290-trip check found (scripts/planner_check.js).

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func plannerFixtureFeeds(t *testing.T) map[string]map[string]string {
	t.Helper()
	paths, err := filepath.Glob("testdata/planner/*/*.txt")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no planner fixtures: %v", err)
	}
	feeds := map[string]map[string]string{}
	for _, p := range paths {
		body, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		agency := filepath.Base(filepath.Dir(p))
		if feeds[agency] == nil {
			feeds[agency] = map[string]string{}
		}
		feeds[agency][filepath.Base(p)] = string(body)
	}
	return feeds
}

// plannedRoute is a route as a traveller reads it: "L5 09:31-09:36", with the
// walk in metres and the changes.
type plannedRoute struct {
	lines, board, arrive string
	changes              int
	walked               float64
	changeWalk           *Obj
}

func (p plannedRoute) String() string { return p.lines + " " + p.board + "-" + p.arrive }

func TestPlannerTripsOnRealTimetables(t *testing.T) {
	k, _ := setupMultiAgencyRailPlanEnv(t, plannerFixtureFeeds(t))
	prev := railPlanNow
	railPlanNow = func() int64 { return time.Date(2026, 12, 22, 9, 30, 0, 0, madrid).Unix() }
	t.Cleanup(func() { railPlanNow = prev })

	clock := func(s string) string {
		ms, ok := parseDateJS(s)
		if !ok {
			t.Fatalf("bad time %q", s)
		}
		return time.UnixMilli(ms).In(madrid).Format("15:04")
	}
	plan := func(t *testing.T, at string, fromLat, fromLon, toLat, toLon float64) ([]plannedRoute, []any) {
		t.Helper()
		when, err := time.ParseInLocation("2006-01-02 15:04", at, madrid)
		if err != nil {
			t.Fatal(err)
		}
		end := func(lat, lon float64) *Obj {
			return O("name", "point", "lat", lat, "lon", lon, "hasPoint", true, "explicitPoint", true)
		}
		res, err := k.railPlanOp(context.Background(), O("from", end(fromLat, fromLon), "to", end(toLat, toLon),
			"departUnix", float64(when.Unix()), "walkingSpeed", 80.0, "maxWalkingDistance", 2000.0, "preference", "fastest"))
		if err != nil {
			t.Fatalf("railPlanOp: %v", err)
		}
		var out []plannedRoute
		for _, x := range res.(*Obj).Arr("itineraries") {
			it := x.(*Obj)
			var lines []string
			legs := it.Arr("legs")
			for _, l := range legs {
				lines = append(lines, l.(*Obj).Str("lineCode"))
			}
			walk, _ := it.Get("transferWalk").(*Obj)
			out = append(out, plannedRoute{lines: strings.Join(lines, "+"),
				board: clock(legs[0].(*Obj).Str("boardAt")), arrive: clock(it.Str("arrivalAt")),
				changes: int(it.Num("transfersCount")), walked: it.Num("walkingDistanceMeters"), changeWalk: walk})
		}
		expired, _ := res.(*Obj).Get("expired").([]any)
		return out, expired
	}
	has := func(t *testing.T, routes []plannedRoute, want string) {
		t.Helper()
		if !slices.ContainsFunc(routes, func(p plannedRoute) bool { return p.String() == want }) {
			t.Errorf("no route %q in %v", want, routes)
		}
	}

	t.Run("the metro behind the nearer bus stops", func(t *testing.T) {
		routes, _ := plan(t, "2026-12-22 09:30", 41.38016, 2.14190, 41.38861, 2.15108)
		has(t, routes, "L5 09:34-09:36")
	})
	t.Run("a change between platforms far apart is a walk", func(t *testing.T) {
		routes, _ := plan(t, "2026-12-22 13:00", 41.38413, 2.17853, 41.38412, 2.11118)
		has(t, routes, "L4+L3 13:16-13:49")
		has(t, routes, "L3 13:28-13:45") // leaves later, arrives sooner, without the change
		for _, r := range routes {
			if r.changes > 0 && r.changeWalk == nil {
				t.Errorf("%v changes between two platforms without a walk", r)
			}
		}
	})
	t.Run("the hospital stop only some trips call at", func(t *testing.T) {
		routes, _ := plan(t, "2026-12-22 17:45", 42.43387, 1.92759, 42.44344, 1.93094)
		has(t, routes, "L0576 17:56-17:58")
	})
	t.Run("the pole across the street", func(t *testing.T) {
		routes, _ := plan(t, "2026-12-22 22:00", 41.54713, 2.11527, 41.55656, 2.10914)
		has(t, routes, "L80 22:05-22:10")
	})
	t.Run("late at night inside Mataro the night bus is found", func(t *testing.T) {
		routes, _ := plan(t, "2026-12-22 23:30", 41.5333, 2.44474, 41.5553, 2.42927)
		has(t, routes, "N80 23:50-00:02")
	})
	t.Run("the night the clocks go forward", func(t *testing.T) {
		routes, _ := plan(t, "2027-03-28 01:30", 41.37986, 2.14102, 41.38861, 2.15108)
		has(t, routes, "L5 01:33-01:35")
	})
	for day, first := range map[string]string{"2026-12-25": "L5 09:36-09:38", "2026-12-27": "L5 09:36-09:38"} {
		t.Run("Christmas and a Sunday "+day, func(t *testing.T) {
			routes, _ := plan(t, day+" 09:30", 41.37986, 2.14102, 41.38861, 2.15108)
			has(t, routes, first)
		})
	}
	t.Run("two stops next to each other", func(t *testing.T) {
		routes, _ := plan(t, "2026-12-22 09:30", 41.37573, 2.13516, 41.37986, 2.14102)
		has(t, routes, "L5 09:32-09:34")
	})
	t.Run("a timetable that ran out is not planned with", func(t *testing.T) {
		routes, expired := plan(t, "2026-12-22 09:30", 41.56978, 2.01435, 41.56314, 2.01718)
		if len(routes) != 0 || len(expired) != 1 {
			t.Fatalf("want no routes and the operator named, got %v and %v", routes, expired)
		}
	})
	t.Run("a name only a timetable that ran out has does not hide the stops by the point", func(t *testing.T) {
		when := time.Date(2026, 12, 22, 9, 30, 0, 0, madrid)
		res, err := k.railPlanOp(context.Background(), O(
			"from", O("typed", "Joaquim Sagrera", "name", "point", "lat", 41.37573, "lon", 2.13516, "hasPoint", true),
			"to", O("name", "point", "lat", 41.37986, "lon", 2.14102, "hasPoint", true, "explicitPoint", true),
			"departUnix", float64(when.Unix()), "walkingSpeed", 80.0, "maxWalkingDistance", 2000.0, "preference", "fastest"))
		if err != nil {
			t.Fatal(err)
		}
		if ends := railEndsNamed(nil, "Joaquim Sagrera", 0, 0, false); len(ends) != 1 {
			t.Fatalf("the name stands for %d stops, want the one of Terrassa", len(ends))
		}
		if len(res.(*Obj).Arr("itineraries")) == 0 {
			t.Error("no route from the point")
		}
	})
	t.Run("a route another one beats is not shown", func(t *testing.T) {
		route := func(leave, arrive string, changes, walked float64) *Obj {
			return O("arrivalAt", "2026-12-22T"+arrive+":00+01:00", "legs", []any{O("boardAt", "2026-12-22T"+leave+":00+01:00")},
				"transfersCount", changes, "walkingDistanceMeters", walked)
		}
		best := route("09:10", "09:30", 0, 200)
		worse := route("09:05", "09:35", 1, 300)
		lessWalk := route("09:05", "09:35", 0, 20)
		plan := O("itineraries", []any{worse, best, lessWalk}, "count", 3.0)
		dropBeatenItineraries(plan)
		if got := plan.Arr("itineraries"); len(got) != 2 || got[0] != any(best) || got[1] != any(lessWalk) {
			t.Fatalf("kept %s", toJSON(plan))
		}
	})
	t.Run("a mountain top has no route", func(t *testing.T) {
		routes, _ := plan(t, "2026-12-22 10:00", 42.6669, 1.3978, 41.37986, 2.14102)
		if len(routes) != 0 {
			t.Fatalf("got %v", routes)
		}
	})
}

// "Girona" is a city with a railway station and a metro station of Barcelona.
func TestANameStandsForOnePlace(t *testing.T) {
	metro := railEnd{Agency: tmbAgencyID, StopID: "m", Lat: 41.3950, Lon: 2.1706}
	train := railEnd{Agency: "renfe_rodalies", StopID: "79300", Lat: 41.9793, Lon: 2.8166}
	far := railEnd{Agency: "gencat_bus", StopID: "b", Lat: 41.3960, Lon: 2.1700}
	near := railEnd{Agency: "gencat_bus", StopID: "g", Lat: 41.9781, Lon: 2.8170}
	amb := railEnd{Agency: ambAgencyID, StopID: "a", Lat: 41.3200, Lon: 2.0200}
	six := []railEnd{near}
	for _, ag := range []string{"a1", "a2", "a3", "a4", "a5"} {
		six = append([]railEnd{{Agency: ag, StopID: "x", Lat: metro.Lat, Lon: metro.Lon}}, six...)
	}
	for _, c := range []struct {
		name     string
		found    []railEnd
		lat, lon float64
		hasPoint bool
		want     string
	}{
		{"no address: the railway's town", []railEnd{metro, train, near}, 0, 0, false, "79300 g"},
		{"address in the city", []railEnd{metro, train, near}, 41.98, 2.82, true, "79300 g"},
		{"address in Barcelona", []railEnd{metro, train, near}, 41.39, 2.17, true, "m"},
		{"an operator with a stop of that name in both", []railEnd{far, metro, near, train}, 41.98, 2.82, true, "79300 g"},
		{"five others elsewhere do not hide the one there", six, 41.98, 2.82, true, "g"},
		{"no address, no railway: the best match", []railEnd{metro, amb}, 0, 0, false, "m"},
		{"no stop", nil, 0, 0, false, ""},
	} {
		var ids []string
		for _, e := range onePlace(c.found, c.lat, c.lon, c.hasPoint) {
			ids = append(ids, e.StopID)
		}
		slices.Sort(ids)
		if got := strings.Join(ids, " "); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
