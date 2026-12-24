package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// moventisC10 puts the C-10 in the catalog as moventis.es gives it: its stops
// by its own numbers, and its two ways numbered the other way round.
func moventisC10(t *testing.T) *pageLine {
	t.Helper()
	gcOnce.Do(func() {})
	was := gcLoaded
	g, err := readGencat("../src/data/gencat_casas.json")
	if err != nil {
		t.Fatal(err)
	}
	gcLoaded = g
	t.Cleanup(func() { gcLoaded = was })
	var in *gcLine
	for i := range g.Lines {
		if g.Lines[i].Code == "C-10" {
			in = &g.Lines[i]
		}
	}
	own := map[string]string{}
	for id, x := range g.Crosswalk.Stops {
		if old := own[x.Gtfs]; old == "" || id < old {
			own[x.Gtfs] = id
		}
	}
	prof := &rtLineProfile{}
	for _, d := range in.Directions {
		out := rtLineDirection{DirectionID: 1 - d.DirectionID, Headsign: map[int]string{0: "Barcelona", 1: "Mataró"}[d.DirectionID]}
		for _, st := range d.Stops {
			if own[st.ID] != "" {
				out.Stops = append(out.Stops, &rtLineStop{ID: own[st.ID], Name: st.Name, Lat: st.Lat, Lon: st.Lon})
			}
		}
		prof.Directions = append(prof.Directions, out)
	}
	op := &rtCatalogOp{AgencyID: movAgencyID, Mode: "bus", Lines: []rtRoute{{Code: "C-10", Name: "Mataró - Barcelona"}}, Profiles: map[string]*rtLineProfile{"C-10": prof}}
	before, had := rtCatalog.Load(movAgencyID)
	storeRTCatalog(movAgencyID, op)
	pageIndexCache.Store(nil)
	t.Cleanup(func() {
		if had {
			rtCatalog.Store(movAgencyID, before)
		} else {
			rtCatalog.Delete(movAgencyID)
		}
	})
	l := currentPages().byRef["moventis:c-10"]
	if l == nil {
		t.Fatal("the C-10 has no page")
	}
	return l
}

// The stops of the C-10 have other numbers in the timetable: their pages said
// there was none.
func TestStopsOfALineWithABorrowedTimetable(t *testing.T) {
	pagesTestServer(t)
	l := moventisC10(t)
	now := dayAt(2026, 12, 16, 10, 0) // a Wednesday
	for i := range l.Dirs {
		d := &l.Dirs[i]
		days, err := stopDay(t.Context(), d.Stops[3], now)
		if err != nil {
			t.Fatal(err)
		}
		at := slices.IndexFunc(days, func(day *stopLineDay) bool { return day.Dir == d })
		if at < 0 || days[at].Unknown || len(days[at].Secs) < 15 {
			t.Fatalf("toward %s from %s: %+v", d.Name, d.Stops[3].Name, days[at])
		}
	}
}

// A direction shows the times of the buses that go there, whatever its number.
func TestLinePageTimesGoTheSameWay(t *testing.T) {
	s, _ := pagesTestServer(t)
	l := moventisC10(t)
	sched := s.lineTimetable(l, dayAt(2026, 12, 16, 10, 0))
	for i := range l.Dirs {
		d := &l.Dirs[i]
		dir := l.scheduleDir(d, sched)
		if dir == nil || jsString(dir.Get("direction")) == d.ID {
			t.Fatalf("toward %s: %v", d.Name, dir.Get("direction"))
		}
		stops := dir.Arr("stops")
		if last := jsString(field(stops[len(stops)-1], "name")); !strings.HasPrefix(last, map[string]string{"Barcelona": "rbla. Guipúscoa", "Mataró": "Hospital de Mataró"}[d.Name]) {
			t.Errorf("toward %s has the times of the buses to %s", d.Name, last)
		}
	}
}

// The app asks for the timetable of a stop by the number Moventis gives it.
func TestScheduleOfAStopByItsMoventisNumber(t *testing.T) {
	pagesTestServer(t)
	l := moventisC10(t)
	d := &l.Dirs[0]
	info, op, code, ok := railLineRef(l.Ref)
	if !ok {
		t.Fatal("no line")
	}
	out := buildRailLineSchedule(t.Context(), info, op, code, d.stopID(5), dayAt(2026, 12, 16, 10, 0))
	got := jsString(field(l.scheduleDir(d, out).Get("selectedStop"), "name"))
	if got != d.rail.Stops[5].Name {
		t.Errorf("asked for %s, answered of %s", d.rail.Stops[5].Name, got)
	}
}

// What a stop's page says when its timetable could not be read is not kept.
func TestStopDayIsNotKeptAfterAnError(t *testing.T) {
	pagesTestServer(t)
	_, st, _ := findPages(t)
	tt, err := sharedRailTT.get(gencatBusAgencyID)
	if err != nil {
		t.Fatal(err)
	}
	tt.db.Close()
	now := time.UnixMilli(nowMs())
	if _, err := stopDay(t.Context(), st, now); err == nil || errors.Is(err, t.Context().Err()) {
		t.Fatalf("a closed timetable gives no error: %v", err)
	}
	stopDayOf(st, now)
	stopDays.mu.Lock()
	defer stopDays.mu.Unlock()
	if _, kept := stopDays.of[st]; kept {
		t.Error("the failure is kept for the day")
	}
}

func TestARobotIsNotAPhone(t *testing.T) {
	for agent, want := range map[string]bool{
		"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)":                                true,
		"Mozilla/5.0 (Linux; Android 13; CUBOT P80 Build/TP1A; wv) AppleWebKit/537.36 Chrome/120.0 Mobile Safari": false,
		"Mozilla/5.0 (Linux; Android 11; CUBOT) AppleWebKit/537.36 Chrome/120.0 Mobile Safari":                    false,
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/143.0 Safari/537.36":                           false,
		"YouBot/1.0": true,
	} {
		rec := func() bool {
			s, _ := pagesTestServer(t)
			return onSite(s, "/api/lines", agent, "").Code == 403
		}
		if got := rec(); got != want {
			t.Errorf("%s: robot %v", agent, got)
		}
	}
}

func TestAnAddressThatOnlyLooksLikeALineIsNotOne(t *testing.T) {
	s, _ := pagesTestServer(t)
	l := moventisC10(t)
	pageStartedBefore(t)
	for path, want := range map[string]int{
		"/linia/moventis/c":                      404,
		"/linia/moventis/c-10-res":               404,
		"/linia/moventis/c-10-mataro-barcelona":  301, // when several lines had its code
		"/linia/moventis/c-10-barcelona-express": 301,
	} {
		rec := onSite(s, path, "Mozilla/5.0", "")
		if rec.Code != want || want == 301 && rec.Header().Get("Location") != pageCa.path("line", l.Slug) {
			t.Errorf("%s: %d %q", path, rec.Code, rec.Header().Get("Location"))
		}
	}
}

// Of two places of one name in a town, the printed code leads to its own one
// whichever has the plain address.
func TestPrintedAddressOfAPlaceThatSharesItsName(t *testing.T) {
	pagesTestServer(t)
	l := moventisC10(t)
	l.Dirs[0].rail.Stops[1].Name, l.Dirs[0].rail.Stops[6].Name = "Can Repetit", "Can Repetit"
	pageIndexCache.Store(nil)
	x := currentPages()
	shared := 0
	for _, st := range x.stops {
		last := st.lasting()
		if !st.shared {
			if last != st.Slug {
				t.Errorf("%s is printed as %s", st.Slug, last)
			}
			continue
		}
		shared++
		if to := x.stopMoved(strings.ToLower(last)); to != st.Slug {
			t.Errorf("%s is printed as %s, which leads to %s", st.Slug, last, to)
		}
	}
	if shared < 2 {
		t.Error("the two stops of one name are not told apart")
	}
}
