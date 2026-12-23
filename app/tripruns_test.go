package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// The book keeps the trips, so their names stay out of the timetable's cache.
func TestTripBookLeavesNoNames(t *testing.T) {
	tt := speedTestTimetable(t)
	var c tripBook
	c.use(tt)
	p, err := c.trip(context.Background(), "t")
	if err != nil || p == nil || p.line != "T1" || p.dir != 0 || p.dest != "" {
		t.Fatalf("%+v %v", p, err)
	}
	if p, err := c.trip(context.Background(), "nothing"); err != nil || p != nil {
		t.Fatalf("%+v %v", p, err)
	}
	if len(tt.names) != 0 {
		t.Errorf("cached %v", tt.names)
	}
}

func TestTripBookDropsUnusedPatterns(t *testing.T) {
	var c tripBook
	c.use(speedTestTimetable(t))
	if p, err := c.trip(context.Background(), "t"); err != nil || p == nil {
		t.Fatalf("%+v %v", p, err)
	}
	c.keep(nil) // just asked for: it may be asked for again
	if len(c.patterns) != 1 {
		t.Fatalf("%d patterns of a trip just asked for, want 1", len(c.patterns))
	}
	if p, err := c.trip(context.Background(), "t"); err != nil || p == nil {
		t.Fatalf("%+v %v", p, err)
	}
	c.keep(map[string]bool{"t": true})
	if len(c.patterns) != 1 {
		t.Fatalf("%d patterns of a kept trip, want 1", len(c.patterns))
	}
	c.keep(nil)
	if len(c.patterns) != 0 {
		t.Errorf("%d patterns of no trip", len(c.patterns))
	}
}

// Trip t1 calls at A, B and C, trip t2 only at A and B; both follow one shape.
func sharedShapeTimetable(t *testing.T) *rtTimetable {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tt.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(gtfsSchema)
	exec(`INSERT INTO routes (route_id, short_name) VALUES ('r', 'H1')`)
	for i, p := range northLine(3) {
		exec(`INSERT INTO shapes (shape_id, seq, lat, lon) VALUES ('p', ?, ?, ?)`, i, p[0], p[1])
	}
	for i, id := range []string{"A", "B", "C"} {
		p := atMetre(float64(200 + 1000*i))
		exec(`INSERT INTO stops (stop_id, name, lat, lon) VALUES (?, ?, ?, ?)`, id, "Stop "+id, p.Lat, p.Lon)
	}
	for trip, stops := range map[string][]string{"t1": {"A", "B", "C"}, "t2": {"A", "B"}} {
		exec(`INSERT INTO trips (trip_id, route_id, headsign, direction_id, shape_id) VALUES (?, 'r', 'HOSPITAL', 1, 'p')`, trip)
		for i, id := range stops {
			exec(`INSERT INTO stop_times (trip_id, stop_sequence, stop_id, arrival_sec) VALUES (?, ?, ?, ?)`, trip, i, id, 28800+100*i)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	tt, err := openRtTimetable(path)
	if err != nil || tt == nil {
		t.Fatalf("timetable: %v", err)
	}
	t.Cleanup(func() { tt.db.Close() })
	return tt
}

func TestTripPatternsShareOnePath(t *testing.T) {
	var c tripBook
	c.use(sharedShapeTimetable(t))
	one, err := c.trip(context.Background(), "t1")
	if err != nil || one == nil {
		t.Fatal(one, err)
	}
	two, err := c.trip(context.Background(), "t2")
	if err != nil || two == nil {
		t.Fatal(two, err)
	}
	if one.pat == two.pat || &one.pat.path[0] != &two.pat.path[0] || &one.pat.cum[0] != &two.pat.cum[0] {
		t.Error("two patterns on one shape: want two patterns and one path")
	}
}

func TestSpeedTrackerSharesPaths(t *testing.T) {
	k := newSpeedTracker("fgc")
	k.observe(context.Background(), sharedShapeTimetable(t), []rtVehicle{
		{TripID: "t1", LineCode: "H1", ObservedAt: 1000}, {TripID: "t2", LineCode: "H1", ObservedAt: 1000},
	}, 1000)
	one, two := k.trips["t1"], k.trips["t2"]
	if one == nil || two == nil || len(one.coords) < 2 || &one.coords[0] != &two.coords[0] || &one.cum[0] != &two.cum[0] {
		t.Fatalf("want two trips on one path: %+v %+v", one, two)
	}
}
