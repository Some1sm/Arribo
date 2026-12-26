package main

import (
	"database/sql"
	"slices"
	"strings"
	"testing"
	"time"
)

// On Saturday 26 December 2026 the board of the C-10 had a bus at 18:50 that did
// not exist: the file has its Saturday timetable, moventis.es the Sunday one.
func TestC10RunsAsOnASundayOnASaturdayHoliday(t *testing.T) {
	loadHolidays("../src/data/holidays.json")
	g, err := readGencat("../src/data/gencat_casas.json")
	if err != nil {
		t.Fatal(err)
	}
	c10, n81 := g.Crosswalk.LineIds["C-10"], g.Crosswalk.LineIds["N-81"]
	board := func(day time.Time, stop int) string {
		var out []string
		for _, d := range g.upcomingDeparturesForDir(c10, stop, 0, day, 18*time.Hour) {
			out = append(out, d.In(madrid).Format("15:04"))
		}
		return strings.Join(out, " ")
	}
	const sunday = "08:15 11:15 14:15 17:15 20:15"
	const saturday = "06:45 08:15 09:45 11:15 12:45 14:15 15:45 17:15 18:45 20:15"
	for _, c := range []struct {
		day  time.Time
		want string
	}{
		{dayAt(2026, 12, 19, 5, 0), saturday},
		{dayAt(2026, 12, 25, 5, 0), sunday},
		{dayAt(2026, 12, 26, 5, 0), sunday},
		{dayAt(2026, 12, 27, 5, 0), sunday},
		{dayAt(2027, 1, 2, 5, 0), saturday},
		{dayAt(2027, 5, 1, 5, 0), sunday}, // as published
	} {
		if got := board(c.day, 7340); got != c.want {
			t.Errorf("%s: %s, want %s", c.day.Format("2006-01-02"), got, c.want)
		}
	}
	if got := board(dayAt(2026, 12, 26, 18, 25), 7045); strings.Contains(got, "18:50") || !strings.HasPrefix(got, "20:2") {
		t.Errorf("Pl. d'Itàlia on the 26th at 18:25: %s", got)
	}
	if kind := g.holidayKind(c10, dayAt(2026, 12, 26, 12, 0)); kind != holidayDeduced {
		t.Errorf("the C-10 is marked %q", kind)
	}
	// moventis.es had the Saturday timetable of the N-81 on that day.
	trips := func(day string) (n int) {
		for _, d := range g.byMovLine[n81].Directions {
			for _, tr := range d.Trips {
				if g.runs(tr.Service.String(), day) {
					n++
				}
			}
		}
		return n
	}
	if sat, holiday := trips("20261219"), trips("20261226"); sat == 0 || sat != holiday {
		t.Errorf("N-81: %d trips on a Saturday, %d on the 26th", sat, holiday)
	}
}

// The other lines of a shared service keep it, and doing it again changes nothing.
func TestSaturdayHolidayInAnImportedTimetable(t *testing.T) {
	loadHolidays("../src/data/holidays.json")
	feed := holidayFeed()
	feed["routes.txt"] += "0498,TEI,L0498,(C10) Mataró - Barcelona per la N-II,3\nR700,TEI,700,A - B,3\n"
	for _, r := range []string{"0498", "R700"} {
		for _, s := range []struct{ service, hour string }{{"SAT", "07"}, {"SAT", "08"}, {"SU", "09"}} {
			id := r + "-" + s.service + "-" + s.hour
			feed["trips.txt"] += r + "," + s.service + "," + id + ",Centre,0\n"
			feed["stop_times.txt"] += id + "," + s.hour + ":00:00," + s.hour + ":00:00,ST1,1\n" + id + "," + s.hour + ":30:00," + s.hour + ":30:00,ST2,2\n"
		}
	}
	feed["calendar.txt"] += "SAT,0,0,0,0,0,1,0,20261201,20270430\n"
	tt, path := importTestTimetable(t, "gencat_bus", feed)
	check := func(tt *rtTimetable) {
		t.Helper()
		for _, c := range []struct {
			code string
			day  int
			want []int
		}{
			{"L0498", 19, []int{7, 8}}, {"L0498", 26, []int{9}}, {"L0498", 27, []int{9}},
			{"700", 19, []int{7, 8}}, {"700", 26, []int{7, 8}}, {"700", 27, []int{9}},
		} {
			secs, err := tt.dayScheduleSecsStrict(t.Context(), c.code, "ST1", 0, dayAt(2026, 12, c.day, 12, 0))
			if err != nil {
				t.Fatal(err)
			}
			var hours []int
			for _, s := range secs {
				hours = append(hours, s/3600)
			}
			if !slices.Equal(hours, c.want) {
				t.Errorf("line %s on the %d: %v, want %v", c.code, c.day, hours, c.want)
			}
		}
	}
	check(tt)
	if err := refixHolidays(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	again, err := openRtTimetable(path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.db.Close()
	check(again)
	var services int
	if err := again.db.QueryRow(`SELECT COUNT(DISTINCT service_id) FROM trips WHERE route_id = '0498'`).Scan(&services); err != nil || services != 2 {
		t.Errorf("%d services of its own (%v), want 2", services, err)
	}
	var n sql.NullInt64
	if err := again.db.QueryRow(`SELECT COUNT(*) FROM calendar WHERE service_id = 'SAT@C-10'`).Scan(&n); err != nil || n.Int64 != 1 {
		t.Errorf("%d rows of its Saturdays (%v), want 1", n.Int64, err)
	}
}
