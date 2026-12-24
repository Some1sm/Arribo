package main

import (
	"html"
	"slices"
	"strings"
	"testing"
	"time"
)

// A trip that ends before its line says where, on every page and at night too.
func TestStopDayTellsShortTripsApart(t *testing.T) {
	s, _ := pagesTestServer(t)
	now := time.UnixMilli(nowMs())
	line, st, _ := findPages(t)
	var day *stopLineDay
	days, err := stopDay(t.Context(), st, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range days {
		if d.Line == line && !d.Ends {
			day = d
		}
	}
	if day == nil || len(day.Short) != 1 {
		t.Fatalf("day = %+v", day)
	}
	if !slices.Equal(day.Secs, []int{6*3600 + 300, 14*3600 + 2100, 24*3600 + 900}) {
		t.Errorf("to the end: %v", day.Secs)
	}
	if short := day.Short[0]; short.Toward != "Vilassar de Mar - Estació" || !slices.Equal(short.Secs, []int{9 * 3600}) {
		t.Errorf("before the end: %+v", short)
	}

	body := html.UnescapeString(getPage(t, s, "/linia/"+line.Slug).Body.String())
	if !strings.Contains(body, "Avui acaben abans, a Vilassar de Mar - Estació: 09:00") {
		t.Error("line page says nothing of the trip to Vilassar")
	}
	body = html.UnescapeString(getPage(t, s, "/parada/"+st.Slug).Body.String())
	if !strings.Contains(body, `data-toward="Vilassar de Mar - Estació"`) {
		t.Error("stop page has no list of the trips to Vilassar")
	}
}

func TestNightOfTheDayBefore(t *testing.T) {
	line := &pageLine{Slug: "a/b"}
	today := &stopLineDay{Line: line, Toward: "Blanes", Secs: []int{6 * 3600}}
	today.addNight(&stopLineDay{Line: line, Toward: "Blanes", Secs: []int{23 * 3600, 86400 + 600},
		Short: []*stopLineDay{{Line: line, Toward: "Calella", Secs: []int{86400 + 900}}, {Line: line, Toward: "Pineda", Secs: []int{9 * 3600}}}})
	if !slices.Equal(today.Night, []int{600}) || len(today.Short) != 1 || !slices.Equal(today.Short[0].Night, []int{900}) {
		t.Fatalf("night %v, short %+v", today.Night, today.Short)
	}
	// Today they only go to Calella; yesterday's last one went to the end.
	short := &stopLineDay{Line: line, Toward: "Calella", Secs: []int{6 * 3600}}
	short.addNight(&stopLineDay{Line: line, Toward: "Blanes", Secs: []int{86400 + 600}})
	if len(short.Night) != 0 || len(short.Short) != 1 || short.Short[0].Toward != "Blanes" {
		t.Errorf("a bus to Blanes is said to go to Calella: %+v", short)
	}
	midnight := serviceNoon(time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)).Add(-12 * time.Hour)
	got := nextOf([]*stopLineDay{today, today}, midnight.Add(5*time.Minute), 9)
	var rows []string
	for _, n := range got {
		rows = append(rows, secClock(n.sec)+" "+n.day.Toward)
	}
	if want := []string{"00:10 Blanes", "00:15 Calella", "06:00 Blanes"}; !slices.Equal(rows, want) {
		t.Errorf("rows %v, want %v: in order and each once", rows, want)
	}
}

// The board of a stop has all its lines in one list, each with where it goes.
func TestStopBoardJoinsItsLines(t *testing.T) {
	s, _ := pagesTestServer(t)
	line, st, _ := findPages(t)
	rec := getPage(t, s, "/api/stop/"+st.Slug)
	o := decodeObj(t, rec.Body.Bytes())
	if rec.Code != 200 || o.Get("success") != true || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status %d, %s", rec.Code, rec.Body.String())
	}
	if at := o.ObjAt("stop"); at.Str("slug") != st.Slug || at.Get("lat") != st.Lat {
		t.Errorf("stop = %s", toJSON(at))
	}
	lines, deps := o.Arr("lines"), o.Arr("departures")
	if len(lines) == 0 || lines[0].(*Obj).Str("page") != line.Slug {
		t.Fatalf("lines = %s", toJSON(lines))
	}
	last := int64(0)
	for _, x := range deps {
		d := x.(*Obj)
		at, ok := parseDateJS(d.Str("expectedIso"))
		if n, isNum := d.Get("line").(float64); !isNum || int(n) >= len(lines) || d.Str("destination") == "" || !ok || at < last {
			t.Errorf("departure out of order, or without line or destination: %s", toJSON(d))
		}
		if truthy(d.Get("isRealTime")) {
			t.Errorf("a departure of the timetable said to be live: %s", toJSON(d))
		}
		last = at
	}
	if len(deps) == 0 {
		t.Error("no departures")
	}
}
