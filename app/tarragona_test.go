package main

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// tarragonaTimetable is the table made of what EMT publishes, as imported.
func tarragonaTimetable(t *testing.T, day string, file watchFeed) (*sql.DB, *keptTimetable) {
	t.Helper()
	loadHolidays("../src/data/holidays.json")
	cutovers, err := readGtfsCutovers("../src/data/gtfs_cutovers.json")
	if err != nil {
		t.Fatal(err)
	}
	setTestGtfsCutovers(t, cutovers)
	oldRoot := appRoot
	appRoot = ".."
	t.Cleanup(func() { appRoot = oldRoot })
	t.Setenv("ARRIBO_GTFS_DIR", t.TempDir())
	freezeRefresh(t, atNoon(t, day))
	bundlesLookedAt.Clear()
	src := rtSource{AgencyID: emtTarragonaAgencyID, bundle: emtTarragonaBundle}
	zip, files := filepath.Join(t.TempDir(), "file"), file.files()
	writeTestZip(t, zip, files)
	db := gtfsTimetablePath(src.AgencyID)
	for range 2 {
		if err := refreshTimetableWithZip(t.Context(), src, zip); err != nil {
			t.Fatal(err)
		}
	}
	tt, err := openRtTimetable(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tt.db.Close() })
	if awaitsBundle(t.Context(), src, db, gtfsRefreshNow()) {
		t.Error("the file would be downloaded every hour")
	}
	return tt.db, readKept(db)
}

// The official file still had the old network days after the change.
func TestTarragonaUsesItsNewNetworkUntilTheFileHasIt(t *testing.T) {
	old := watchFeed{lines: 24, trips: 60, weekdays: "1,1,1,1,1,1,1", from: "20260907", to: "20261231", company: "EMT"} // no line called 20
	for _, c := range []struct {
		day  string
		kept string
	}{
		{"20261221", ""}, // the old lines still ran
		{"20261225", "cutover"},
		{"20270610", ""}, // ours has ended: the old file is no better, and says that it has expired
	} {
		t.Run(c.day, func(t *testing.T) {
			db, kept := tarragonaTimetable(t, c.day, old)
			var n int
			_ = db.QueryRow(`SELECT COUNT(*) FROM routes WHERE short_name IN ('20', '54', '85')`).Scan(&n)
			if (n == 3) != (c.kept != "") {
				t.Errorf("%d of the new lines", n)
			}
			if got := kept; (got == nil) != (c.kept == "") || got != nil && got.Reason != c.kept {
				t.Errorf("kept = %+v, want %q", got, c.kept)
			}
		})
	}
}

// What the PDFs say, read by eye.
func TestTarragonaTimetableIsWhatItsPDFsSay(t *testing.T) {
	db, _ := tarragonaTimetable(t, "20261225", watchFeed{lines: 24, trips: 9, weekdays: "1,1,1,1,1,1,1", from: "20260907", to: "20261231", company: "EMT"})
	for _, c := range []struct {
		what, line, service, to, stop string
		want                          string
	}{
		{"line 20 on a weekday", "20", "feiners", "Cap Muralles - Estació", "Estació", "07:05 07:35 08:05"},
		{"on a Sunday", "20", "festius", "Cap Muralles - Estació", "Estació", "07:05 07:51 08:41"},
		{"line 55, first buses without the first stops", "55", "feiners", "Mas Pastor", "Jaume I", "07:23 08:24 10:04"},
		{"an hour written as a fraction of the day", "8", "dissabtes", "Vall de l'Arrabassada", "Mozart", "06:57 07:26 08:04"},
		{"line 3 by Buenos Aires", "3", "feiners", "Colom", "Buenos Aires", "07:19 09:18 14:39"},
		{"line 43, when there is school", "43", "lectius", "Barris de Ponent", "Bonavista", "13:57 15:10 15:38"},
		{"night line 71", "71", "nit", "St. Salvador", "Pau Casals", "00:03 01:15 02:55"},
		{"which starts at one on the two feasts", "71", "nit-nadal", "St. Salvador", "Pau Casals", "01:15 02:55 04:30"},
	} {
		rows, err := db.Query(`SELECT MIN(st.departure_sec) FROM trips t JOIN stop_times st USING (trip_id) JOIN routes r USING (route_id) JOIN stops s USING (stop_id)
			WHERE r.short_name = ? AND t.service_id = ? AND t.headsign = ? AND s.name = ? GROUP BY trip_id ORDER BY 1 LIMIT 3`, c.line, c.service, c.to, c.stop)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for rows.Next() {
			var s int
			_ = rows.Scan(&s)
			if got != "" {
				got += " "
			}
			got += secClock(s)
		}
		rows.Close()
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.what, got, c.want)
		}
	}
}
