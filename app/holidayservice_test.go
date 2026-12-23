package main

import (
	"database/sql"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// holidayFeed has the holes seen in the operators' files in December 2026. TEI
// keeps its weekday service on 25 December and Good Friday, but not on 1 and 6
// January. BUS never has a holiday. RAIL runs its Saturday timetable on holidays.
func holidayFeed() map[string]string {
	trips, times := "route_id,service_id,trip_id,trip_headsign,direction_id\n", "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n"
	add := func(route, service string, hours ...int) {
		for _, h := range hours {
			id := fmt.Sprintf("%s-%s-%d", route, service, h)
			trips += fmt.Sprintf("%s,%s,%s,Centre,0\n", route, service, id)
			times += fmt.Sprintf("%s,%02d:00:00,%02d:00:00,ST1,1\n%s,%02d:30:00,%02d:30:00,ST2,2\n", id, h, h, id, h, h)
		}
	}
	add("R100", "WD", 8, 9, 10, 11, 12)
	add("R100", "SU", 10)
	add("R200", "WD", 9, 13)
	add("R300", "ALL", 9)
	add("R400", "BWD", 9, 10)
	add("R500", "CWD", 9, 10, 11)
	add("R500", "CSA", 9, 11)
	return map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nTEI,TEI,http://example.com,Europe/Madrid\nBUS,BUS,http://example.com,Europe/Madrid\nRAIL,RAIL,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"R100,TEI,100,A - B,3\nR200,TEI,200,A - B,3\nR300,TEI,300,A - B,3\nR400,BUS,400,A - B,3\nR500,RAIL,500,A - B,3\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\nST1,Estació,41.979,2.817,0,\nST2,Centre,42.105,2.824,0,\n",
		"trips.txt":      trips,
		"stop_times.txt": times,
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"WD,1,1,1,1,1,0,0,20261201,20270430\nSU,0,0,0,0,0,0,1,20261201,20270430\nALL,1,1,1,1,1,1,1,20261201,20270430\n" +
			"BWD,1,1,1,1,1,0,0,20261201,20270430\nCWD,1,1,1,1,1,0,0,20261201,20270430\nCSA,0,0,0,0,0,1,0,20261201,20270430\n",
		"calendar_dates.txt": "service_id,date,exception_type\n" +
			"WD,20270101,2\nWD,20270106,2\nWD,20270329,2\nSU,20270101,1\nSU,20270106,1\nSU,20270329,1\n" +
			"CWD,20261225,2\nCSA,20261225,1\nCWD,20270101,2\nCSA,20270101,1\n",
	}
}

func holidayTestTimetable(t *testing.T) (*rtTimetable, string) {
	t.Helper()
	loadHolidays("../src/data/holidays.json")
	return importTestTimetable(t, "gencat_bus", holidayFeed())
}

func dayAt(y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, madrid)
}

func TestHolidaysAreReadFromTheOtherHolidays(t *testing.T) {
	tt, _ := holidayTestTimetable(t)
	for _, c := range []struct {
		day  time.Time
		line string
		kind string
		secs []int
	}{
		{dayAt(2026, 12, 24, 12, 0), "100", "", []int{8, 9, 10, 11, 12}},
		{dayAt(2026, 12, 25, 12, 0), "100", holidayDeduced, []int{10}},
		{dayAt(2026, 12, 25, 12, 0), "200", holidayDeduced, nil},
		{dayAt(2026, 12, 25, 12, 0), "300", "", []int{9}},
		{dayAt(2026, 12, 25, 12, 0), "400", holidayUnsure, []int{9, 10}},
		{dayAt(2026, 12, 25, 12, 0), "500", "", []int{9, 11}},
		{dayAt(2026, 12, 26, 12, 0), "500", "", []int{9, 11}}, // its Saturday timetable is its holiday one
		{dayAt(2027, 1, 1, 12, 0), "100", "", []int{10}},      // as published
		{dayAt(2027, 3, 26, 12, 0), "100", holidayDeduced, []int{10}},
		{dayAt(2027, 3, 26, 12, 0), "200", holidayDeduced, nil},
	} {
		secs, err := tt.dayScheduleSecsStrict(t.Context(), c.line, "ST1", 0, c.day)
		if err != nil {
			t.Fatal(err)
		}
		var hours []int
		for _, s := range secs {
			hours = append(hours, s/3600)
		}
		if kind := tt.holidayOn(t.Context(), c.day).kind(c.line); kind != c.kind || !slices.Equal(hours, c.secs) {
			t.Errorf("%s line %s: %q at %v, want %q at %v", c.day.Format("2 Jan"), c.line, kind, hours, c.kind, c.secs)
		}
	}
}

// Working the holidays out again gives what the operator published plus the same
// changes, and keeps the age of the file.
func TestHolidaysAreWorkedOutAgain(t *testing.T) {
	tt, path := holidayTestTimetable(t)
	dump := func(tt *rtTimetable) (out []string) {
		if err := eachSQLRow(t.Context(), tt.db, `SELECT service_id || date || exception_type FROM calendar_dates
		  UNION ALL SELECT 'mark' || date || route_id || kind FROM holiday_service ORDER BY 1`, func(r *sql.Rows) error {
			var s string
			err := r.Scan(&s)
			out = append(out, s)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	want := dump(tt)
	if !holidaysCurrent(path) {
		t.Fatal("not current after the import")
	}
	// As an import from before there were holidays in it.
	if _, err := tt.db.Exec(`DELETE FROM gtfs_meta WHERE key = 'holidays'`); err == nil {
		t.Fatal("the timetable is open for writing")
	}
	before, _ := os.Stat(path)
	if err := refixHolidays(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(path)
	if d := after.ModTime().Sub(before.ModTime()); d <= 0 || d > time.Second {
		t.Fatalf("its age moved by %v", d)
	}
	again, err := openRtTimetable(path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.db.Close()
	if got := dump(again); !slices.Equal(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

// A line that does not run on a holiday showed the buses of the next Friday.
func TestBoardOfALineThatDoesNotRun(t *testing.T) {
	tt, _ := holidayTestTimetable(t)
	deps, expired, err := tt.departuresWithStatus(t.Context(), "200", "ST1", 0, dayAt(2027, 1, 1, 8, 30))
	if err != nil || expired || len(deps) != 0 {
		t.Fatalf("%v %v %v", deps, expired, err)
	}
	if got := tt.noServiceToday(t.Context(), "200", "ST1", 0, dayAt(2027, 1, 1, 8, 30)); got == nil || got.Str("next") != "2027-01-04" {
		t.Fatalf("no service today: %v", got)
	}
	// Its last bus has gone: that is not the same.
	if got := tt.noServiceToday(t.Context(), "200", "ST1", 0, dayAt(2027, 1, 4, 23, 0)); got != nil {
		t.Fatalf("it ran today: %v", got)
	}
}

func TestStandInForAHoliday(t *testing.T) {
	loadHolidays("../src/data/holidays.json")
	sunday, friday := dayAt(2027, 5, 2, 12, 0), dayAt(2027, 4, 30, 12, 0)
	christmas, newYear, thursday := dayAt(2026, 12, 25, 12, 0), dayAt(2027, 1, 1, 12, 0), dayAt(2027, 4, 29, 12, 0)
	in := func(want, day time.Time) bool {
		return standInDay(want, day.Weekday(), day.UnixMilli(), ordinaryDay(want))
	}
	if !in(newYear, sunday) || !in(newYear, christmas) || in(newYear, friday) || in(newYear, thursday) {
		t.Error("a holiday takes a Sunday or another holiday")
	}
	if !in(friday, dayAt(2027, 5, 7, 12, 0)) || in(friday, christmas) || in(friday, sunday) || in(friday, thursday) {
		t.Error("a Friday takes an ordinary Friday")
	}
}

func TestHolidayRidesAreSetApart(t *testing.T) {
	tt, _ := holidayTestTimetable(t)
	ask := func(day time.Time) map[string]legHoliday {
		from := day.Unix()
		legs, err := tt.railLegsQuery(t.Context(), "gencat_bus", []string{"ST1"}, true, from, from+6*3600)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]legHoliday{}
		for _, l := range legs {
			out[l.Line] = l.Holiday
		}
		return out
	}
	if got := ask(dayAt(2026, 12, 24, 7, 0)); got["100"] != 0 || got["400"] != 0 || len(got) != 5 {
		t.Errorf("24 December: %v", got)
	}
	got := ask(dayAt(2026, 12, 25, 7, 0))
	if got["100"].kind() != holidayDeduced || got["400"].kind() != holidayUnsure || got["300"] != 0 || got["500"] != 0 {
		t.Errorf("25 December: %v", got)
	}
	if _, runs := got["200"]; runs {
		t.Error("a line that has no holiday service runs on 25 December")
	}
	// Both kinds are to be checked, with changes too.
	if !asideRailLeg(railLeg{Holiday: 1}) || !asideRailLeg(railLeg{Holiday: 2}) || asideRailLeg(railLeg{}) {
		t.Error("aside")
	}
	if it := O("legs", []any{O("agencyId", "gencat_bus", "holiday", holidayUnsure)}); !asideItinObj(it) {
		t.Error("the finished route is not set apart")
	}
}

func TestGencatBundleHolidays(t *testing.T) {
	loadHolidays("../src/data/holidays.json")
	g, err := readGencat("../src/data/gencat_casas.json")
	if err != nil {
		t.Fatal(err)
	}
	trips := func(line int, day time.Time) (n int) {
		for _, d := range g.byMovLine[line].Directions {
			for _, tr := range d.Trips {
				if g.runs(tr.Service.String(), gtfsDay(day)) {
					n++
				}
			}
		}
		return n
	}
	// Its weekdays are missing until January: not a holiday for that.
	if c10 := g.Crosswalk.LineIds["C-10"]; c10 == 0 || g.holidayKind(c10, dayAt(2026, 12, 23, 12, 0)) != "" {
		t.Error("an ordinary day is taken for a holiday")
	}
	marked := 0
	for id := range g.byMovLine {
		if kind := g.holidayKind(id, dayAt(2026, 12, 25, 12, 0)); kind != "" {
			marked++
		}
		normal, holiday := trips(id, dayAt(2026, 12, 18, 12, 0)), trips(id, dayAt(2026, 12, 25, 12, 0))
		if normal > 10 && holiday >= normal && g.holidayKind(id, dayAt(2026, 12, 25, 12, 0)) == "" {
			t.Errorf("line %d: %d trips on 25 December as on a Friday (%d), unmarked", id, holiday, normal)
		}
	}
	if marked == 0 {
		t.Error("no line of the bundled file is marked on 25 December")
	}
}

func TestReducedServiceNotices(t *testing.T) {
	now := dayAt(2026, 12, 23, 18, 0)
	for _, c := range []struct {
		header, text string
		days         []string
	}{
		{`REDUCCIÓ HORARIS "NADAL 2026". Dijous 24 i dijous 31 de desembre.`, "", []string{"20261224", "20261231"}},
		{"CERDANYOLA DEL VALLÈS. Reducció d'horaris. Dijous 24 i dijous 31 de desembre de 2026", "", []string{"20261224", "20261231"}},
		{"BARBERÀ DEL VALLÈS. Reducció horari 24 i 31 de desembre.", "", []string{"20261224", "20261231"}},
		{"Horario reducido el 5 de enero", "", []string{"20270105"}},
		{"Servei reduït el 5 de gener", "", []string{"20270105"}},
		{"Desviament provisional. 24 i 31 de desembre", "", nil},              // says nothing of the timetable
		{"Reducció d'horaris del 24 al 31 de desembre", "", nil},              // a span is not read
		{"Reducció d'horaris a partir del 7 de gener", "", nil},               // nor an open one
		{"Reducció de velocitat", "Obres a l'avinguda, 24 de desembre.", nil}, // not of the service
		{"Reducció d'horaris", "Dies 31 de febrer", nil},
		{"Reducció horaris 24 i 31 de desembre", "Consulteu els horaris al web o al telèfon.", []string{"20261224", "20261231"}},
		{"Reducció d'horaris a les línies 1, 2 i els dies 24 i 31 de desembre", "", []string{"20261224", "20261231"}},
		{"Horaris reduïts del 24 de desembre al 7 de gener", "", nil},
		{"Horaris reduïts del 24 de desembre", "", []string{"20261224"}},
		{"Horario reducido entre el 24 y el 31 de diciembre", "", nil},
		{"Servei reduït fins al 6 de gener", "", nil},
	} {
		if got := reducedDays(&railAlert{Header: c.header, Description: c.text}, now); !slices.Equal(got, c.days) {
			t.Errorf("%q: %v, want %v", c.header, got, c.days)
		}
	}
	old := movAlertsLive.Load()
	t.Cleanup(func() { movAlertsLive.Store(old) })
	movAlertsLive.Store(&[]railAlert{{Header: "Reducció horaris. Dijous 24 i dijous 31 de desembre.", Lines: []string{"C-30"}, URL: "https://www.moventis.es/ca/node/1"}})
	eve := dayAt(2026, 12, 24, 12, 0)
	if a := reducedNotice("moventis_valles", "C30", eve); a == nil || a.note(eve).Str("kind") != holidayReduced {
		t.Error("the notice is not found")
	}
	if reducedNotice("moventis", "C-30", now) != nil || reducedNotice("moventis", "C-3", eve) != nil || reducedNotice("amb", "C30", eve) != nil {
		t.Error("another day, line or operator")
	}
}

// Every Catalan holiday until the timetables' last day is looked at, in order.
func TestRegionalHolidaysBetween(t *testing.T) {
	loadHolidays("../src/data/holidays.json")
	var got []string
	for _, d := range regionalHolidaysBetween("20261224", "20270401") {
		if d.Weekday() != time.Sunday { // Easter Sunday is in the computed years only
			got = append(got, gtfsDay(d))
		}
	}
	if want := "20261225 20261226 20270101 20270106 20270326 20270329"; strings.Join(got, " ") != want {
		t.Errorf("%v, want %v", got, want)
	}
	if got := regionalHolidaysBetween("19700101", "20991231"); len(got) == 0 || got[0].Year() != 2025 {
		t.Error("files with dates far away")
	}
}
