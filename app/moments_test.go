package main

// The days and hours a timetable goes wrong on: midnight, the nights the clocks
// change, holidays, the ends of the timetables. The answers are compared with the
// timetable files, read here again without the server's code.

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

var hardMoments = []string{
	"2026-08-12T09:30:00+02:00",                              // Mataró's summer timetable
	"2026-12-22T23:58:00+01:00", "2026-12-23T00:03:00+01:00", // midnight
	"2026-12-23T04:30:00+01:00", "2026-12-23T05:45:00+01:00", // before and at the first departure
	"2026-12-23T22:20:00+01:00", "2026-12-23T23:30:00+01:00", // the last ones
	"2026-12-24T07:30:00+01:00", "2026-12-24T19:40:00+01:00", "2026-12-24T20:30:00+01:00", "2026-12-24T23:59:00+01:00",
	"2026-12-25T00:10:00+01:00", "2026-12-25T09:00:00+01:00", "2026-12-25T18:00:00+01:00", "2026-12-26T10:00:00+01:00",
	"2026-12-27T12:00:00+01:00", "2026-12-28T08:00:00+01:00", "2026-12-31T19:30:00+01:00", "2026-12-31T23:55:00+01:00",
	"2027-01-01T00:20:00+01:00", "2027-01-01T11:00:00+01:00", "2027-01-02T10:00:00+01:00", "2027-01-05T18:30:00+01:00",
	"2027-01-05T23:50:00+01:00", "2027-01-06T09:30:00+01:00", "2027-01-07T07:45:00+01:00",
	"2027-03-26T10:00:00+01:00",                                                           // Good Friday
	"2027-03-27T23:45:00+01:00", "2027-03-28T01:30:00+01:00", "2027-03-28T03:15:00+02:00", // an hour less
	"2027-03-29T09:00:00+02:00", "2027-05-01T12:00:00+02:00", "2027-06-24T10:00:00+02:00",
	"2027-07-27T10:00:00+02:00", // a holiday of Mataró only
	"2027-08-18T11:00:00+02:00", // a summer whose dates are not known
	"2027-09-11T10:00:00+02:00",
	"2027-10-30T23:50:00+02:00", "2027-10-31T01:45:00+02:00", "2027-10-31T02:30:00+02:00", "2027-10-31T02:30:00+01:00", // an hour more
	"2027-12-08T10:00:00+01:00", "2028-02-28T23:50:00+01:00", "2028-02-29T09:00:00+01:00",
}

func eachHardMoment(t *testing.T, check func(t *testing.T, now time.Time)) {
	t.Helper()
	for _, s := range hardMoments {
		now, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		t.Run(s[:16]+s[19:], func(t *testing.T) {
			freezeTestClock(t, now.UnixMilli())
			check(t, now.In(madrid))
		})
	}
}

// useMataroCalendar is the real holidays, seasons and events, whatever the tests
// before it left, and no notice.
func useMataroCalendar(t *testing.T) {
	t.Helper()
	saveCalendarAndScheduleGlobals(t)
	loadHolidays("../src/data/holidays.json")
	noticeWindowsMu.Lock()
	noticeWindows = nil
	noticeWindowsMu.Unlock()
	events, err := readMataroEvents("../src/data/mataro_events.json")
	if err != nil {
		t.Fatal(err)
	}
	mataroEventsOnce.Do(func() {})
	savedEvents := mataroEventList
	mataroEventList = events
	liveCutoffsM.Lock()
	savedLive := liveLastDepByDate
	liveLastDepByDate = nil
	liveCutoffsM.Unlock()
	t.Cleanup(func() {
		mataroEventList = savedEvents
		liveCutoffsM.Lock()
		liveLastDepByDate = savedLive
		liveCutoffsM.Unlock()
	})
}

func readTestJSON(t *testing.T, path string, into any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, into)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// serviceClock is the instant of a time of a service day: seconds after noon less
// twelve hours, so that it holds on the days the clocks change.
func serviceClock(day time.Time, sec float64) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), 12, 0, 0, 0, madrid).Add(time.Duration(sec-43200) * time.Second)
}

// mataroFile is the timetable of Mataró Bus as it is in the repository.
type mataroFile struct {
	Seasons map[string]map[string]struct {
		Directions map[string]struct {
			Stops []struct {
				ID string `json:"id"`
			} `json:"stops"`
			DayTrips map[string][]struct {
				S []*float64 `json:"s"`
			} `json:"dayTrips"`
		} `json:"directions"`
	} `json:"seasons"`
	holidays struct {
		Years map[string]struct {
			Regional, Local []struct{ Date string }
			SummerWindows   []struct{ From, To string }
		}
	}
	events struct {
		Events []struct {
			Start, End     string
			LastDepartures map[string]map[string]string
		}
	}
}

func readMataroFile(t *testing.T) *mataroFile {
	f := &mataroFile{}
	readTestJSON(t, "../src/data/mataro_schedules.seasons.json", f)
	readTestJSON(t, "../src/data/holidays.json", &f.holidays)
	readTestJSON(t, "../src/data/mataro_events.json", &f.events)
	return f
}

func (f *mataroFile) dayType(day time.Time) string {
	key, y := day.Format("2006-01-02"), f.holidays.Years[day.Format("2006")]
	for _, h := range append(slices.Clone(y.Regional), y.Local...) {
		if h.Date == key {
			return "sunday"
		}
	}
	switch day.Weekday() {
	case time.Sunday:
		return "sunday"
	case time.Saturday:
		return "saturday"
	}
	return "weekday"
}

func (f *mataroFile) season(day time.Time) string {
	key := day.Format("2006-01-02")
	for _, w := range f.holidays.Years[key[:4]].SummerWindows {
		if key >= w.From && key <= w.To {
			return "summer"
		}
	}
	return "winter"
}

// calls are the departures of a line from a stop on a day, in both directions.
func (f *mataroFile) calls(line, stop string, day time.Time) []time.Time {
	var out []time.Time
	for path, d := range f.Seasons[f.season(day)][line].Directions {
		lastOut := math.Inf(1)
		for _, e := range f.events.Events {
			if key := day.Format("2006-01-02 15:04"); key >= e.Start && key < e.End && e.LastDepartures[line][path] != "" {
				lastOut = timeStringToSeconds(e.LastDepartures[line][path])
			}
		}
		for i, s := range d.Stops {
			if s.ID != stop || i == len(d.Stops)-1 {
				continue
			}
			for _, trip := range d.DayTrips[f.dayType(day)] {
				first := slices.IndexFunc(trip.S, func(v *float64) bool { return v != nil })
				if trip.S[i] != nil && *trip.S[first] <= lastOut {
					out = append(out, serviceClock(day, *trip.S[i]))
				}
			}
		}
	}
	slices.SortFunc(out, time.Time.Compare)
	return out
}

func nearTime(list []time.Time, at time.Time) bool {
	return slices.ContainsFunc(list, func(x time.Time) bool { return x.Sub(at).Abs() <= time.Minute })
}

func TestMataroBoardsAtHardMoments(t *testing.T) {
	useMataroCalendar(t)
	router := newMataroTestRouter(t)
	file := readMataroFile(t)
	eachHardMoment(t, func(t *testing.T, now time.Time) {
		trk := newBenchWorldWithSoap(t, now.UnixMilli(), true, nil).tracker // no live buses
		for line := range file.Seasons["winter"] {
			for _, d := range file.Seasons["winter"][line].Directions {
				for _, i := range []int{0, len(d.Stops) / 2, len(d.Stops) - 2} {
					stop := d.Stops[i].ID
					checkMataroBoard(t, trk, file, line, stop, now)
				}
			}
		}
		if now.Year() < 2028 {
			checkMataroPlan(t, router, file, now)
		}
	})
}

func checkMataroBoard(t *testing.T, trk *MataroTracker, file *mataroFile, line, stop string, now time.Time) {
	t.Helper()
	board := trk.getStopDepartures(stop, line, Undefined, O("skipSiri", true))
	addMataroDay(board)
	due := append(file.calls(line, stop, now), file.calls(line, stop, now.AddDate(0, 0, 1))...)
	shown, evening, timetable := []time.Time{}, false, false
	for _, x := range board.Arr("departures") {
		d := asObj(x)
		at, ok := isoMs(d.Get("expectedIso"))
		if !ok {
			t.Fatalf("L%s stop %s: no time in %v", line, stop, d)
		}
		when := time.UnixMilli(at).In(madrid)
		shown = append(shown, when)
		evening = evening || when.Hour() >= 20 && when.Format("01-02") == "12-24"
		timetable = true
		switch {
		case !nearTime(due, when):
			t.Errorf("L%s stop %s shows %s, which is not in the timetable", line, stop, when.Format("2 Jan 15:04"))
		case when.Before(now.Add(-time.Minute)):
			t.Errorf("L%s stop %s shows %s, which has left", line, stop, when.Format("15:04"))
		case d.Get("departureTime") != any(when.Format("15:04")):
			t.Errorf("L%s stop %s says %v for %s", line, stop, d.Get("departureTime"), when.Format("15:04"))
		case d.Bool("isToday") != (when.YearDay() == now.YearDay()):
			t.Errorf("L%s stop %s: %s today: %v", line, stop, when.Format("2 Jan 15:04"), d.Get("isToday"))
		case truthy(d.Get("delayMinutes")) || truthy(d.Get("isRealTime")):
			t.Errorf("L%s stop %s: a bus nobody saw is late: %v", line, stop, d)
		case strings.TrimPrefix(jsString(or(d.Get("lineCode"), line)), "L") != line:
			t.Errorf("L%s stop %s: code %v", line, stop, d.Get("lineCode"))
		}
	}
	for _, at := range due {
		if at.After(now.Add(90*time.Second)) && at.Before(now.Add(2*time.Hour)) && (len(shown) == 0 || at.Before(shown[len(shown)-1])) && !nearTime(shown, at) {
			t.Errorf("L%s stop %s lacks %s", line, stop, at.Format("2 Jan 15:04"))
		}
	}
	want := ""
	switch {
	case evening && now.Format("01-02") == "12-24":
		want = doubtEarly // no notice in this test
	case timetable && now.Format("2006-01") == "2027-08":
		want = doubtSeason
	}
	if got := field(board.Get("holiday"), "kind"); want != "" && got != any(want) {
		t.Errorf("L%s stop %s: note %v, want %s", line, stop, got, want)
	}
}

// checkMataroPlan is whether each ride of a journey across Mataró is in the
// timetable, at a time after the one asked for.
func checkMataroPlan(t *testing.T, router *TransitRouter, file *mataroFile, now time.Time) {
	t.Helper()
	w := newWorld("server")
	w.mu.Lock()
	defer w.mu.Unlock()
	plan, err := router.planJourney(w, "Hospital de Mataró", "Estació Rodalies", planOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Arr("itineraries")) == 0 {
		t.Errorf("no way from the hospital to the station")
	}
	for _, x := range plan.Arr("itineraries") {
		last := now.Add(-time.Minute)
		for _, y := range asObj(x).Arr("legs") {
			leg := asObj(y)
			from, okFrom := isoMs(leg.Get("boardAt"))
			to, okTo := isoMs(leg.Get("alightAt"))
			board, alight := time.UnixMilli(from).In(madrid), time.UnixMilli(to).In(madrid)
			if !okFrom || !okTo || board.Before(last) || !alight.After(board) {
				t.Errorf("L%v from %v to %v, after %v", leg.Get("lineId"), board, alight, last)
			}
			last = alight
			line, stop := jsString(leg.Get("lineId")), jsString(field(leg.Get("fromStop"), "id"))
			if !nearTime(append(file.calls(line, stop, board), file.calls(line, stop, board.AddDate(0, 0, -1))...), board) {
				t.Errorf("L%s at %s from stop %s is not in the timetable", line, board.Format("2 Jan 15:04"), stop)
			}
		}
	}
}

// momentService is a service of the timetable below, and its trips' departures.
type momentService struct {
	id   string
	runs func(d time.Time) bool
	secs []int
}

// momentFeed has a line by day (N1 is by night, after midnight as hours above 24;
// E1 begins after midnight; X1's timetable ends with the year).
func momentFeed() (map[string]string, map[string][]momentService) {
	between := func(from, to string) func(time.Time) bool {
		return func(d time.Time) bool { k := d.Format("20060102"); return k >= from && k <= to }
	}
	every := func(from, to, step int) (out []int) {
		for s := from; s <= to; s += step {
			out = append(out, s*60)
		}
		return out
	}
	holiday := func(d time.Time) bool { return isRegionalHoliday(serviceNoon(d).UnixMilli()) }
	all := between("20261201", "20281231")
	lines := map[string][]momentService{
		"D1": {
			{"WD", func(d time.Time) bool {
				return all(d) && d.Weekday() != time.Sunday && d.Weekday() != time.Saturday && !holiday(d)
			}, every(300, 1430, 17)},
			{"WE", func(d time.Time) bool {
				return all(d) && (d.Weekday() == time.Sunday || d.Weekday() == time.Saturday || holiday(d))
			}, every(420, 1380, 41)},
		},
		"N1": {{"NIGHT", all, every(1360, 1740, 20)}},
		"E1": {{"EARLY", all, every(3, 330, 23)}},
	}
	trips, times := "route_id,service_id,trip_id,trip_headsign,direction_id\n", "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n"
	dates := "service_id,date,exception_type\n"
	seen := map[string]bool{}
	for code, services := range lines {
		for _, s := range services {
			for _, sec := range s.secs {
				id := fmt.Sprintf("%s-%s-%d", code, s.id, sec)
				trips += fmt.Sprintf("%s,%s,%s,Centre,0\n", code, s.id, id)
				times += fmt.Sprintf("%s,%s,%s,ST1,1\n%s,%s,%s,ST2,2\n", id, formatGTFSClock(int64(sec)), formatGTFSClock(int64(sec)), id, formatGTFSClock(int64(sec+600)), formatGTFSClock(int64(sec+600)))
			}
			for d := dayAt(2026, 12, 1, 12, 0); !seen[s.id] && d.Year() < 2029; d = d.AddDate(0, 0, 1) {
				if s.runs(d) {
					dates += s.id + "," + d.Format("20060102") + ",1\n"
				}
			}
			seen[s.id] = true
		}
	}
	return map[string]string{
		"agency.txt":         "agency_id,agency_name,agency_url,agency_timezone\nA,A,http://example.invalid,Europe/Madrid\n",
		"routes.txt":         "route_id,agency_id,route_short_name,route_long_name,route_type\nD1,A,D1,A - B,3\nN1,A,N1,A - B,3\nE1,A,E1,A - B,3\n",
		"stops.txt":          "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\nST1,Estació,41.979,2.817,0,\nST2,Centre,42.105,2.824,0,\n",
		"trips.txt":          trips,
		"stop_times.txt":     times,
		"calendar_dates.txt": dates,
	}, lines
}

func TestBoardsAtHardMoments(t *testing.T) {
	loadHolidays("../src/data/holidays.json")
	feed, lines := momentFeed()
	writeSynthTimetableToDataDir(t, "renfe_rodalies", feed)
	k := &Worker{w: newWorld("worker-moments"), railTT: &railTimetables{}}
	t.Cleanup(func() { k.railTT.close() })
	eachHardMoment(t, func(t *testing.T, now time.Time) {
		if now.Year() == 2026 && now.Month() < 12 {
			return
		}
		for code, services := range lines {
			var due []int64
			for _, back := range []int{-1, 0, 1} {
				day := serviceNoon(now).AddDate(0, 0, back)
				for _, s := range services {
					if !s.runs(day) {
						continue
					}
					for _, sec := range s.secs {
						if at := serviceClock(day, float64(sec)); at.After(now) && !at.After(now.Add(railDepWindowSec*time.Second)) {
							due = append(due, at.Unix())
						}
					}
				}
			}
			slices.Sort(due)
			res, err := k.railDeparturesOp(t.Context(), O("agencyId", "renfe_rodalies", "code", code, "stopId", "ST1", "direction", "0"))
			if err != nil {
				t.Fatal(err)
			}
			var got []int64
			for _, x := range listOf(field(res, "departures")) {
				if at := int64(asObj(x).Num("departUnix")); at > now.Unix() {
					got = append(got, at)
				}
			}
			if !slices.Equal(got, due) || truthy(field(res, "calendarExpired")) {
				t.Errorf("%s: %v\nwant %v (expired %v)", code, clocksOf(got), clocksOf(due), field(res, "calendarExpired"))
			}
		}
	})
}

func clocksOf(list []int64) (out []string) {
	for _, u := range list {
		out = append(out, time.Unix(u, 0).In(madrid).Format("2 15:04"))
	}
	return out
}

// The buses of the last night of a timetable are still in the answer when it is
// over, for the ones that run late: the board said nothing.
func TestTimetableThatEndedLastNight(t *testing.T) {
	feed := holidayFeed()
	for _, name := range []string{"calendar.txt", "calendar_dates.txt"} {
		feed[name] = strings.ReplaceAll(feed[name], "20270430", "20261231")
	}
	feed["calendar_dates.txt"] = "service_id,date,exception_type\nWD,20261225,2\n"
	feed["stop_times.txt"] = strings.ReplaceAll(feed["stop_times.txt"], ",12:00:00,12:00:00,", ",23:40:00,23:40:00,")
	feed["stop_times.txt"] = strings.ReplaceAll(feed["stop_times.txt"], ",12:30:00,12:30:00,", ",24:10:00,24:10:00,")
	loadHolidays("../src/data/holidays.json")
	writeSynthTimetableToDataDir(t, "renfe_rodalies", feed)
	k := &Worker{w: newWorld("worker-ended"), railTT: &railTimetables{}}
	t.Cleanup(func() { k.railTT.close() })
	freezeTestClock(t, dayAt(2027, 1, 1, 0, 20).UnixMilli())
	res, err := k.railDeparturesOp(t.Context(), O("agencyId", "renfe_rodalies", "code", "100", "stopId", "ST1", "direction", "0"))
	if err != nil {
		t.Fatal(err)
	}
	if len(listOf(field(res, "departures"))) == 0 || field(field(res, "noServiceToday"), "ended") != any("2026-12-31") {
		t.Fatalf("got %s", toJSON(res))
	}
}

func TestWhatMataroCannotKnow(t *testing.T) {
	useMataroCalendar(t)
	loadTestSchedules(t)
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{dayAt(2026, 8, 12, 10, 0), ""},
		{dayAt(2027, 7, 1, 10, 0), ""},
		{dayAt(2027, 8, 18, 10, 0), doubtSeason},
		{dayAt(2027, 8, 21, 10, 0), ""}, // Saturdays have one timetable all year
		{dayAt(2027, 12, 24, 19, 0), ""},
		{dayAt(2027, 12, 24, 21, 0), doubtEarly},
		{dayAt(2027, 12, 31, 21, 0), doubtEarly},
		{dayAt(2027, 12, 30, 21, 0), ""},
	} {
		if got := mataroDoubt("1", c.at.UnixMilli()); got != c.want {
			t.Errorf("%v: %q, want %q", c.at, got, c.want)
		}
	}
	liveCutoffsM.Lock()
	saved := liveLastDepByDate
	liveLastDepByDate = map[string]map[string]map[string]float64{"2027-12-24": {"1": {"11": 73860, "12": 74400}}}
	liveCutoffsM.Unlock()
	defer func() { liveCutoffsM.Lock(); liveLastDepByDate = saved; liveCutoffsM.Unlock() }()
	eve := dayAt(2027, 12, 24, 21, 0)
	if got := mataroDoubt("1", eve.UnixMilli()); got != "" {
		t.Errorf("with the notice: %q", got)
	}
	if got := mataroDoubt("2", eve.UnixMilli()); got != doubtEarly {
		t.Errorf("a line the notice does not name: %q", got)
	}
	if got := field(mataroScheduleNote("1", eve, O()).Get("holiday"), "kind"); got != any(endsEarly) {
		t.Errorf("timetable page: %v", got)
	}
}

// FGC's R60 runs on weekdays. On one Saturday of September, a holiday, it has
// trains, and its timetable page had them for every Saturday of the year.
func TestScheduleColumnOfAnotherSeason(t *testing.T) {
	dates := "service_id,date,exception_type\nFAR,20270911,1\nSUMMER,20270717,1\nHOL,20261226,1\nHOL,20270109,1\n"
	for d := dayAt(2026, 12, 14, 12, 0); d.Year() < 2028; d = d.AddDate(0, 0, 1) {
		if isRegularWeekday(d) && (d.Before(dayAt(2026, 12, 23, 0, 0)) || d.After(dayAt(2027, 1, 8, 0, 0))) {
			dates += "TERM," + d.Format("20060102") + ",1\n"
		}
	}
	trips, times := "route_id,service_id,trip_id,trip_headsign,direction_id\n", "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n"
	for i, x := range [][2]string{{"W", "TERM"}, {"W", "FAR"}, {"H", "TERM"}, {"H", "HOL"}, {"S", "SUMMER"}} {
		id := fmt.Sprint("T", i)
		trips += fmt.Sprintf("%s,%s,%s,Centre,0\n", x[0], x[1], id)
		times += fmt.Sprintf("%s,%02d:00:00,%02d:00:00,ST1,1\n%s,%02d:30:00,%02d:30:00,ST2,2\n", id, 8+i, 8+i, id, 8+i, 8+i)
	}
	loadHolidays("../src/data/holidays.json")
	tt, _ := importTestTimetable(t, "renfe_rodalies", map[string]string{
		"agency.txt":         "agency_id,agency_name,agency_url,agency_timezone\nA,A,http://example.invalid,Europe/Madrid\n",
		"routes.txt":         "route_id,agency_id,route_short_name,route_long_name,route_type\nW,A,W,A - B,3\nH,A,H,A - B,3\nS,A,S,A - B,3\n",
		"stops.txt":          "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\nST1,Estació,41.979,2.817,0,\nST2,Centre,42.105,2.824,0,\n",
		"trips.txt":          trips,
		"stop_times.txt":     times,
		"calendar_dates.txt": dates,
	})
	for _, c := range []struct {
		line string
		day  time.Time
		want []int
	}{
		{"W", dayAt(2027, 1, 2, 12, 0), nil},                // its only Saturday is in September
		{"W", dayAt(2026, 12, 28, 12, 0), []int{8 * 3600}},  // back after the school holidays
		{"H", dayAt(2026, 12, 19, 12, 0), []int{11 * 3600}}, // 9 January, not the holiday of 26 December
		{"S", dayAt(2027, 1, 2, 12, 0), []int{12 * 3600}},   // it only runs in summer: that is said beside it
		{"S", dayAt(2027, 7, 17, 12, 0), []int{12 * 3600}},
		{"W", dayAt(2027, 9, 11, 12, 0), []int{9 * 3600}},
	} {
		b, err := tt.loadStopScheduleBatch(t.Context(), c.line, "ST1", 0)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := b.daySecsForHorizon(c.day, false); !slices.Equal(got, c.want) {
			t.Errorf("%s on %s: %v, want %v", c.line, c.day.Format("2 Jan 2006"), got, c.want)
		}
	}
}

// Arrivals at the last stop of a line waited in its board as departures.
func TestLastStopHasNoDepartures(t *testing.T) {
	useMataroCalendar(t)
	trk := newBenchWorldWithSoap(t, dayAt(2026, 12, 23, 22, 19).UnixMilli(), true, nil).tracker
	for _, x := range trk.getStopDepartures("1073", "5", Undefined, O("skipSiri", true)).Arr("departures") {
		if d := asObj(x); d.Get("directionId") == any("11") {
			t.Errorf("it ends here: %v", d)
		}
	}
}

// A bus on request has one time for all its villages: it was offered as a ride of
// 15 km that takes no time.
func TestRideOfNoTime(t *testing.T) {
	tt, _ := importRailPlanTestTimetable(t, t.TempDir(), "rubibus", map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nX,X,http://example.invalid,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR,X,R1,R,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"A,A,41.4920,2.0320,0,\nB,B,41.4950,2.0350,0,\nC,C,41.5820,2.0520,0,\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,1,1,1,1,1,1,1,20260101,20261231\n",
		"trips.txt":      "route_id,service_id,trip_id,trip_headsign,direction_id\nR,S,t1,C,0\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nt1,11:00:05,11:00:05,A,1\nt1,11:00:05,11:00:05,B,2\nt1,11:00:05,11:00:05,C,3\n",
	})
	from := dayAt(2026, 12, 23, 10, 0).Unix()
	legs, err := tt.railLegsQueryWithPlatforms(t.Context(), "rubibus", []string{"A"}, true, from, from+7200)
	if err != nil || len(legs) != 1 || legs[0].AlightStop != "B" { // 420 m, in the same minute
		t.Fatalf("%v, %+v", err, legs)
	}
}

// A town bus that may have stopped running does not take a sure train's place.
func TestDoubtfulTownBusBesideASureTrain(t *testing.T) {
	useMataroCalendar(t)
	loadTestSchedules(t)
	journey := func(agency, line, board, alight string) *Obj {
		return O("departureAt", board, "arrivalAt", alight, "transfersCount", 0.0, "walkingDistanceMeters", 100.0,
			"legs", []any{O("agencyId", agency, "lineId", line, "lineCode", line, "boardAt", board, "alightAt", alight)})
	}
	bus := journey("mataro", "1", "2027-12-24T20:10:00.000Z", "2027-12-24T20:30:00.000Z")
	train := journey("fgc", "fgc:S1", "2027-12-24T20:05:00.000Z", "2027-12-24T20:50:00.000Z")
	plan := O("success", true, "itineraries", []any{bus})
	(&Server{}).finalizePlanWithRail(t.Context(), plan, []any{train}, nil, railAnswer{}, nil, nil, nil, nil, nil, nil, false, false, 0, nil, nil, "fastest", nil, nil)
	sure, check := plan.Arr("itineraries"), plan.Arr("toCheck")
	if len(sure) != 1 || sure[0] != any(train) || len(check) != 1 || asObj(asObj(check[0]).Arr("legs")[0]).Str("holiday") != doubtEarly {
		t.Fatalf("got %s", toJSON(plan))
	}
}

// Late in the evening of a day the timetable lacks, what stands in for it stays
// beside tomorrow's first buses.
func TestStandInAndTomorrow(t *testing.T) {
	loadHolidays("../src/data/holidays.json")
	dates := "service_id,date,exception_type\n"
	for d := dayAt(2026, 11, 2, 12, 0); d.Year() < 2027; d = d.AddDate(0, 0, 1) {
		if isRegularWeekday(d) && gtfsDay(d) != "20261215" {
			dates += "WD," + gtfsDay(d) + ",1\n"
		}
	}
	tt, _ := importTestTimetable(t, "renfe_rodalies", map[string]string{
		"agency.txt":         "agency_id,agency_name,agency_url,agency_timezone\nA,A,http://example.invalid,Europe/Madrid\n",
		"routes.txt":         "route_id,agency_id,route_short_name,route_long_name,route_type\nW,A,W,A - B,3\n",
		"stops.txt":          "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\nST1,Estació,41.979,2.817,0,\nST2,Centre,42.105,2.824,0,\n",
		"trips.txt":          "route_id,service_id,trip_id,trip_headsign,direction_id\nW,WD,E,Centre,0\nW,WD,L,Centre,0\n",
		"stop_times.txt":     "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nE,00:15:00,00:15:00,ST1,1\nE,00:45:00,00:45:00,ST2,2\nL,23:10:00,23:10:00,ST1,1\nL,23:40:00,23:40:00,ST2,2\n",
		"calendar_dates.txt": dates,
	})
	deps, _, err := tt.departuresWithStatus(t.Context(), "W", "ST1", 0, dayAt(2026, 12, 15, 22, 45))
	var got []int64
	for _, d := range deps {
		got = append(got, d.DepartUnix)
	}
	if want := []string{"15 23:10", "16 00:15"}; err != nil || !slices.Equal(clocksOf(got), want) {
		t.Fatalf("%v, %v, want %v", err, clocksOf(got), want)
	}
}

func TestAssistantsHearTheNotes(t *testing.T) {
	for want, board := range map[string]*Obj{
		"": O("departures", []any{}),
		"The published timetable of this line ended on 2026-12-31":                    O("noServiceToday", O("ended", "2026-12-31")),
		"This line does not call at this stop today: it does again on 2027-01-07":     O("noServiceToday", O("next", "2027-01-07")),
		"This line does not call at this stop today":                                  O("noServiceToday", O("next", nil)),
		"The published timetable has no data for this day: it is not known what runs": O("timetableMissing", true),
		mcpHolidayNotes[doubtEarly]:                                                   O("holiday", O("kind", doubtEarly)),
		mcpHolidayNotes[rideEnded]:                                                    O("calendarExpired", true),
	} {
		if got := mcpBoardNote(board); got != want {
			t.Errorf("%s: %q, want %q", toJSON(board), got, want)
		}
	}
}
