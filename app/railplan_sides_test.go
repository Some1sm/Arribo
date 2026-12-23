package main

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestRailBufsKeepRidesApart(t *testing.T) {
	for round := range 3 { // the second search gets the room of the first
		_, bufs := withRailBufs(context.Background())
		var a, b []railLeg
		for i := range 3000 {
			a = bufs.add(a, railLeg{Trip: fmt.Sprint("a", i), Stops: round})
			b = bufs.add(b, railLeg{Trip: fmt.Sprint("b", i), Stops: round})
		}
		both := mergeRailLegSlices([][]railLeg{a, b}, bufs)
		if len(both) != 6000 {
			t.Fatalf("%d rides, want 6000", len(both))
		}
		for i, l := range both {
			want := fmt.Sprint("a", i)
			if i >= 3000 {
				want = fmt.Sprint("b", i-3000)
			}
			if l.Trip != want || l.Stops != round {
				t.Fatalf("round %d, ride %d is %s of round %d", round, i, l.Trip, l.Stops)
			}
		}
		bufs.giveBack()
	}
}

func TestRailStopsCalledAt(t *testing.T) {
	tt, _ := importRailPlanTestTimetable(t, t.TempDir(), "rubibus", map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nRUBI,RubiBus,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\nRL1,RUBI,L1,A - B,3,E30613,FFFFFF\n",
		"trips.txt":  "route_id,service_id,trip_id,trip_headsign,direction_id\nRL1,S,t1,B,0\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"A,A,41.4920,2.0320,0,\nB,B,41.4950,2.0350,0,\nC,C,41.4960,2.0360,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nt1,09:00:00,09:00:00,A,1\nt1,25:15:00,25:15:00,B,2\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,1,1,1,1,1,1,1,20260101,20261231\n",
	})
	stops, err := railStopsOf(t.Context(), "rubibus-called-at", tt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { railStopCache.Delete("rubibus-called-at") })
	at := func(h, m int) int64 {
		return int64((time.Duration(h)*time.Hour + time.Duration(m)*time.Minute).Seconds())
	}
	for _, c := range []struct {
		lo, hi int64
		want   []string
	}{
		{0, at(8, 59), nil},
		{at(8, 0), at(9, 0), []string{"A"}},
		{at(9, 1), at(25, 14), nil},
		{at(25, 0), at(26, 0), []string{"B"}},
		{0, at(30, 0), []string{"A", "B"}},
	} {
		for range 2 { // read, then remembered
			got, err := stops.calledAt(t.Context(), []string{"A", "B", "C"}, true, c.lo, c.hi)
			if err != nil || !slices.Equal(got, c.want) {
				t.Errorf("%d to %d: %v, %v, want %v", c.lo, c.hi, got, err, c.want)
			}
		}
	}
}

// A look that skips an operator does not know its platforms; the next one does.
func TestRailSideExpandAfterAPrunedLook(t *testing.T) {
	ends := map[string]railEnd{"a": {Agency: "a", StopID: "1"}, "b": {Agency: "b", StopID: "2"}}
	s := newRailSide(ends, false)
	s.groups["a"] = map[string][]string{"1": {"1", "1A"}}
	if got := s.expand(ends); len(got) != 3 {
		t.Fatalf("first look: %d stops, want 3", len(got))
	}
	s.groups["b"] = map[string][]string{"2": {"2", "2A", "2B"}}
	if got := s.expand(ends); len(got) != 5 || got["b\x002B"].StopID != "2" {
		t.Errorf("second look: %v", got)
	}
}

func TestQuickLookPays(t *testing.T) {
	ends := func(lat float64, stops int) map[string]railEnd {
		out := map[string]railEnd{}
		for i := range stops {
			out[fmt.Sprint(i)] = railEnd{Lat: lat, Lon: 2}
		}
		return out
	}
	for _, c := range []struct {
		apart float64 // degrees of latitude, 111 km each
		stops int
		want  bool
	}{{0.03, 5, true}, {0.2, 5, false}, {0.2, 30, true}, {0.6, 30, false}} {
		if got := quickLookPays(ends(41, c.stops), ends(41+c.apart, c.stops)); got != c.want {
			t.Errorf("%v degrees, %d stops each: %v", c.apart, c.stops, got)
		}
	}
}
