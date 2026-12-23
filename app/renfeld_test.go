package main

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A tiny long-distance file and commuter file in the shape of Renfe's: padded
// fields, one route per pair of ends, weekday letters in commuter trip ids.
func renfeTestZips(t *testing.T) (cer, ld string) {
	t.Helper()
	dir := t.TempDir()
	cer, ld = filepath.Join(dir, "cer.zip"), filepath.Join(dir, "ld.zip")
	stops := "stop_id,stop_name,stop_lat,stop_lon\n" +
		"71801,Barcelona-Sants,41.38,2.14\n79300,Girona,41.98,2.82\n79315,Portbou,42.43,3.16\n" +
		"78400,Lleida-Pirineus,41.62,0.63\n78500,Cervera,41.67,1.28\n78600,Manresa,41.73,1.83\n"
	writeTestZip(t, cer, map[string]string{
		"stops.txt": stops,
		"routes.txt": "route_id,route_short_name,route_long_name,route_type\n" +
			"51T01R11  ,R11 ,Barcelona-Portbou,2\n51T02RL3  ,RL3 ,Lleida-Cervera,2\n51T03RL4  ,RL4 ,Lleida-Manresa,2\n",
		"trips.txt": "route_id,service_id,trip_id,shape_id\n" +
			"51T01R11,wed,5156X15800R11,sh11\n51T02RL3,wed,5156X33542RL3,sh3\n51T03RL4,wed,5156X33522RL4,sh4\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"5156X15800R11,07:00:00,07:00:00,71801,1\n5156X15800R11,08:30:00,08:31:00,79300,2\n5156X15800R11,09:30:00,09:30:00,79315,3\n" +
			"5156X33542RL3,06:21:00,06:21:00,78400,1\n5156X33542RL3,07:12:00,07:12:00,78500,2\n" +
			"5156X33522RL4,08:42:00,08:42:00,78400,1\n5156X33522RL4,09:30:00,09:31:00,78500,2\n5156X33522RL4,10:44:00,10:44:00,78600,3\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nwed,0,0,1,0,0,0,0,20261223,20261223\n",
	})
	// 15800 is already a commuter train; 15630 is commuter train 33542 under
	// another number; 15802 is missing from R11; 14018 belongs to no line;
	// 03060 is a train to Madrid with a shorter copy; 00621 splits at Lleida.
	pad := func(s string) string { return strings.ReplaceAll(s, ",", "  ,") }
	writeTestZip(t, ld, map[string]string{
		"stops.txt": pad(stops + "60000,Madrid-Atocha,40.40,-3.69\n65400,Tortosa,40.81,0.52\n99000,Valencia,39.47,-0.38\n" +
			"70600,Caspe,41.23,-0.04\n04040,Zaragoza,41.65,-0.91\n20000,León,42.60,-5.57\n10000,Vigo,42.23,-8.72\n"),
		"routes.txt": pad("route_id,route_short_name\nreg,Regional\nave,AVE\nic,Intercity\n"),
		"trips.txt": pad("route_id,service_id,trip_id,trip_short_name\n" +
			"reg,a,1580012026-12-22,15800\nreg,a,1563012026-12-22,15630\nreg,a,1580212026-12-22,15802\nreg,a,1401812026-12-22,14018\n" +
			"ave,a,0306012026-12-22,03060\nave,a,0306022026-12-22,03060\nave,a,3406012026-12-22,34060\nave,a,0307012026-12-22,03070\n" +
			"ic,a,0062112026-12-22,00621\nic,a,0062122026-12-22,00621\n"),
		"stop_times.txt": pad("trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"1580012026-12-22,7:00:00,7:00:00,71801,01\n1580012026-12-22,9:30:00,9:30:00,79315,02\n" +
			"1563012026-12-22,6:21:00,6:21:00,78400,01\n1563012026-12-22,7:12:00,7:12:00,78500,02\n" +
			"1580212026-12-22,12:00:00,12:00:00,71801,01\n1580212026-12-22,13:30:00,13:31:00,79300,02\n1580212026-12-22,14:30:00,14:30:00,79315,03\n" +
			"1401812026-12-22,6:30:00,6:30:00,65400,01\n1401812026-12-22,8:30:00,8:30:00,99000,02\n" +
			"0306012026-12-22,8:00:00,8:00:00,79300,01\n0306012026-12-22,9:00:00,9:05:00,71801,02\n0306012026-12-22,12:00:00,12:00:00,60000,03\n" +
			"0306022026-12-22,9:05:00,9:05:00,71801,01\n0306022026-12-22,12:00:00,12:00:00,60000,02\n" +
			"3406012026-12-22,8:00:00,8:00:00,79300,01\n3406012026-12-22,9:00:00,9:00:00,71801,02\n" +
			"0307012026-12-22,9:00:00,9:00:00,70600,01\n0307012026-12-22,10:00:00,10:00:00,04040,02\n" +
			"0062112026-12-22,9:00:00,9:00:00,71801,01\n0062112026-12-22,11:00:00,11:05:00,78400,02\n0062112026-12-22,13:00:00,13:05:00,04040,03\n0062112026-12-22,18:00:00,18:00:00,10000,04\n" +
			"0062122026-12-22,9:00:00,9:00:00,71801,01\n0062122026-12-22,11:00:00,11:05:00,78400,02\n0062122026-12-22,13:00:00,13:15:00,04040,03\n0062122026-12-22,17:00:00,17:00:00,20000,04\n"),
		"calendar.txt": pad("service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\na,1,1,1,1,1,1,1,20261223,20261224\n"),
	})
	return cer, ld
}

func TestRenfeLongDistancePreparation(t *testing.T) {
	cer, ld := renfeTestZips(t)
	ctx := context.Background()
	dir := t.TempDir()
	merged, n, err := writePrepared(cer, func(f *os.File) (int, error) { return renfeRodaliesZip(ctx, cer, ld, f) })
	// Only 15802: 15800 by number, 15630 by station and time, 14018 has no line.
	if err != nil || n != 1 {
		t.Fatalf("added %d, %v; want 1", n, err)
	}
	rod := filepath.Join(dir, "renfe_rodalies.db")
	if err := importGTFS("renfe_rodalies", merged, rod, nil, ""); err != nil {
		t.Fatal(err)
	}
	if !renfePrepared(rod) {
		t.Fatal("the merged timetable is not marked as prepared")
	}
	taken, until, err := importedRuns(ctx, rod)
	if err != nil || until != "20261223" {
		t.Fatalf("until %q, %v", until, err)
	}
	added := slices.IndexFunc(taken, func(r *ldRun) bool { return r.number == "15802" })
	if added < 0 || taken[added].line != "R11" {
		t.Fatalf("15802 is not an R11 trip")
	}

	out, _, err := writePrepared(ld, func(f *os.File) (int, error) { return renfeLDZip(ctx, ld, taken, until, f) })
	if err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "renfe_ld.db")
	if err := importGTFS("renfe_ld", out, db, nil, ""); err != nil {
		t.Fatal(err)
	}
	tt, err := openRtTimetable(db)
	if err != nil {
		t.Fatal(err)
	}
	defer tt.db.Close()
	rows, err := tt.db.Query(`SELECT t.trip_id, t.route_id, t.headsign, COUNT(*) FROM trips t JOIN stop_times s ON s.trip_id = t.trip_id GROUP BY 1 ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var id, route, head string
		var stops int
		if err := rows.Scan(&id, &route, &head, &stops); err != nil {
			t.Fatal(err)
		}
		got = append(got, strings.Join([]string{id[:5], route, head}, " "))
		if strings.HasPrefix(id, "03060") && stops != 3 {
			t.Errorf("the shorter copy of 03060 was kept (%d stops)", stops)
		}
	}
	// 34060 is 03060 under its Avant number; 03070 stays in Aragon; the second portion of 00621 starts where it splits.
	want := []string{"00621 ICN Vigo / León", "00621 ICN León", "03060 AVEM Madrid-Atocha", "14018 MDV Valencia"}
	if !slices.Equal(got, want) {
		t.Errorf("trips = %q, want %q", got, want)
	}

	// The live feed's ids carry a date a day behind; other trains are dropped.
	fm := &FeedMessage{Header: FeedHeader{Timestamp: uint64(time.Date(2026, 12, 23, 9, 0, 0, 0, madrid).Unix())}, Entities: []Entity{
		{Vehicle: &VehiclePosition{Trip: &TripDescriptor{TripID: "0306012026-12-21"}, Vehicle: &VehicleDescriptor{Label: "03060"}}},
		{Vehicle: &VehiclePosition{Trip: &TripDescriptor{TripID: "0999912026-12-22"}}},
		{TripUpdate: &TripUpdate{Trip: TripDescriptor{TripID: "0062112026-12-22"}}},
	}}
	remapRenfeLD(ctx, tt, fm)
	if len(fm.Entities) != 2 || fm.Entities[0].Vehicle.Trip.TripID != "0306012026-12-22" || fm.Entities[1].TripUpdate.Trip.TripID != "0062112026-12-22" {
		t.Errorf("remapped = %+v", fm.Entities)
	}
}

// Without the long-distance file a timetable that has its regional trains stays
// for some days; one without them, or too old, gives way to the commuter one.
func TestRenfeRodaliesKeepsRegionalTrainsWithoutTheFile(t *testing.T) {
	cer, ld := renfeTestZips(t)
	ctx := context.Background()
	t.Setenv("ARRIBO_GTFS_DIR", t.TempDir())
	gone := httptest.NewServer(http.NotFoundHandler())
	defer gone.Close()
	prepare := prepareRenfeRodalies(gone.URL)

	if got, err := prepare(ctx, cer); err != nil || got != cer {
		t.Fatalf("first start: %q, %v; want the commuter file", got, err)
	}
	merged, _, err := writePrepared(cer, func(f *os.File) (int, error) { return renfeRodaliesZip(ctx, cer, ld, f) })
	if err != nil {
		t.Fatal(err)
	}
	if err := importGTFS("renfe_rodalies", merged, gtfsTimetablePath("renfe_rodalies"), nil, ""); err != nil {
		t.Fatal(err)
	}
	now := gtfsRefreshNow
	t.Cleanup(func() { gtfsRefreshNow = now })
	// The timetable of the test ends on 23 December 2026.
	at := func(day int) {
		gtfsRefreshNow = func() time.Time { return time.Date(2026, 12, day, 12, 0, 0, 0, madrid) }
	}
	at(23)
	setImportedAt(t, gtfsTimetablePath("renfe_rodalies"), "2026-12-22T03:00:00Z")
	if got, err := prepare(ctx, cer); err == nil {
		t.Errorf("a good timetable was replaced by %q", got)
	}
	at(24)
	if got, err := prepare(ctx, cer); err != nil || got != cer {
		t.Errorf("past its last day: %q, %v; want the commuter file", got, err)
	}
	at(23)
	setImportedAt(t, gtfsTimetablePath("renfe_rodalies"), "2026-12-18T03:00:00Z")
	if got, err := prepare(ctx, cer); err != nil || got != cer {
		t.Errorf("five days old: %q, %v; want the commuter file", got, err)
	}
}

func setImportedAt(t *testing.T, path, at string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE gtfs_meta SET value = ? WHERE key = 'imported_at'`, at); err != nil {
		t.Fatal(err)
	}
}

// A train's sign names the end of a portion only when it runs every day the train does.
func TestRenfeSplitTrainNamesOnlyBranchesThatAlwaysRun(t *testing.T) {
	stops := map[string]ldStop{"a": {name: "A"}, "b": {name: "B"}, "d": {name: "D"}, "e": {name: "E"}, "f": {name: "F"}}
	run := func(id string, dates []string, ends ...string) *ldRun {
		r := &ldRun{id: id, number: id[:1], dates: map[string]bool{}}
		for i, s := range append([]string{"a", "b"}, ends...) {
			r.calls = append(r.calls, ldCall{stop: s, arr: (i + 1) * 3600, dep: (i + 1) * 3600})
		}
		for _, d := range dates {
			r.dates[d] = true
		}
		return r
	}
	sign := func(days ...string) string {
		for _, r := range dedupeLDRuns([]*ldRun{run("1x", []string{"20270101", "20270102"}, "f", "e"), run("1y", days, "d")}, stops) {
			if r.id == "1x" {
				return r.headsign
			}
		}
		return "missing"
	}
	if got := sign("20270101", "20270102"); got != "E / D" {
		t.Errorf("both days: %q", got)
	}
	if got := sign("20270102"); got != "" {
		t.Errorf("one of two days: %q, want no sign of its own", got)
	}
}

func TestRenfeTrainNumberOfTripID(t *testing.T) {
	for _, id := range []string{"5156X15916R11", "5155M15916R11", "5159L15916RT2", "1591612026-11-23"} {
		if m := ldNumberOfTripID(id); m == nil || m[1] != "15916" {
			t.Errorf("%s: %q", id, m)
		}
	}
	if m := ldNumberOfTripID("1591612026-11-23" + ldPartSuffix); m != nil {
		t.Errorf("a trimmed portion matched: %q", m)
	}
}

func TestRenfeLongDistanceSources(t *testing.T) {
	base := []rtSource{{AgencyID: "renfe_rodalies"}, {AgencyID: "fgc"}}
	t.Setenv("ARRIBO_RENFE_LD", "0")
	if got := renfeSources(slices.Clone(base)); len(got) != 2 || got[0].prepare != nil {
		t.Fatalf("off: %d sources", len(got))
	}
	t.Setenv("ARRIBO_RENFE_LD", "1")
	got := renfeSources(slices.Clone(base))
	if len(got) != 3 || got[2].AgencyID != renfeLDAgencyID || got[0].prepare == nil || !got[2].noHistory {
		t.Fatalf("on: %+v", got)
	}
}

// AVE, Avant and long-distance trains have fares of their own: none is given.
func TestRenfeLongDistanceHasNoFare(t *testing.T) {
	leg := O("type", "transit", "mode", "rail", "agencyId", renfeLDAgencyID, "from", O("name", "Barcelona-Sants"), "to", O("name", "Girona"))
	if got := itineraryFare(O("legs", []any{leg})); got != nil {
		t.Errorf("fare = %s", toJSON(got))
	}
}
