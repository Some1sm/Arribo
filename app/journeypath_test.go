package main

import (
	"fmt"
	"math"
	"math/rand"
	"testing"
)

func TestTheWayBetweenTwoPlacesOfAPath(t *testing.T) {
	// North along a meridian, a loop at the end and back: every place but the loop twice.
	var path [][2]float64
	for i := range 11 {
		path = append(path, [2]float64{41 + float64(i)*0.01, 2})
	}
	path = append(path, [2]float64{41.10, 2.02})
	for i := 10; i >= 0; i-- {
		path = append(path, [2]float64{41 + float64(i)*0.01, 2.0001})
	}
	for _, c := range []struct {
		name     string
		from, to [2]float64
		points   int
		first    float64
	}{
		{"out", [2]float64{41.02, 2}, [2]float64{41.05, 2}, 4, 41.02},
		{"between two of its points", [2]float64{41.023, 2}, [2]float64{41.027, 2}, 2, 41.023},
		{"back", [2]float64{41.05, 2.0001}, [2]float64{41.02, 2.0001}, 4, 41.05},
		{"by the loop", [2]float64{41.08, 2}, [2]float64{41.10, 2.02}, 4, 41.08},
		{"out, though a little nearer on the way back", [2]float64{41.02, 2.0001}, [2]float64{41.05, 2.0001}, 4, 41.02},
		{"from a place it does not go by", [2]float64{41.02, 2.1}, [2]float64{41.05, 2}, 0, 0},
		{"to one", [2]float64{41.02, 2}, [2]float64{42, 2}, 0, 0},
	} {
		got := pathBetween(path, c.from[0], c.from[1], c.to[0], c.to[1])
		if len(got) != c.points || c.points > 0 && math.Abs(got[0][0]-c.first) > 1e-9 {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	if pathBetween(nil, 41, 2, 42, 2) != nil {
		t.Error("something out of no path")
	}
	r := rand.New(rand.NewSource(1))
	for range 200 {
		a, b := r.Intn(10), r.Intn(10)
		if a == b {
			continue
		}
		got := pathBetween(path, path[a][0], 2.00005, path[b][0], 2.00005)
		if len(got) < 2 || distM(got[0][0], got[0][1], path[a][0], 2) > 20 || distM(got[len(got)-1][0], got[len(got)-1][1], path[b][0], 2) > 20 {
			t.Fatalf("from %d to %d: %v", a, b, got)
		}
	}
}

// pathTimetable has one trip, with that path or none.
func pathTimetable(t *testing.T, path [][2]float64) *rtTimetable {
	shapes := "shape_id,shape_pt_lat,shape_pt_lon,shape_pt_sequence\n"
	for i, p := range path {
		shapes += fmt.Sprintf("S,%f,%f,%d\n", p[0], p[1], i)
	}
	tt, _ := importTestTimetable(t, "girona", map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nx,X,http://x.invalid,Europe/Madrid\n",
		"routes.txt":     "route_id,agency_id,route_short_name,route_long_name,route_type\nR,x,1,One,3\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon\nA,A,41.50,2.0\nB,B,41.52,2.0\nC,C,41.54,2.0\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nD,1,1,1,1,1,1,1,20260101,20271231\n",
		"trips.txt":      "route_id,service_id,trip_id,shape_id\nR,D,T,S\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nT,10:00:00,10:00:00,A,1\nT,10:10:00,10:10:00,B,2\nT,10:20:00,10:20:00,C,3\n",
		"shapes.txt":     shapes,
	})
	return tt
}

// A bus that takes another way than the line's usual one is drawn by its own path, with
// its own stops.
func TestARideHasThePathOfItsTrip(t *testing.T) {
	path := [][2]float64{{41.50, 2.00}, {41.51, 2.01}, {41.52, 2.00}, {41.53, 2.01}, {41.54, 2.00}}
	n := &netTimetable{agency: "path_test", stops: &railStops{all: []railStop{
		{id: "A", name: "A", lat: 41.50, lon: 2}, {id: "B", name: "B", lat: 41.52, lon: 2}, {id: "C", name: "C", lat: 41.54, lon: 2}}},
		calls: []uint16{0, 1, 2}, patterns: []netPattern{{n: 3, end: 1}}, routes: []netRoute{{line: "1", kind: 3}}, trips: []netTrip{{row: 1}}}
	n.tt = pathTimetable(t, path)
	l := railLeg{Agency: "path_test", Line: "1", BoardStop: "A", AlightStop: "C", BoardLat: 41.50, BoardLon: 2, AlightLat: 41.54, AlightLon: 2}
	r := &journeyRide{board: 0, alight: 2}
	w, err := n.pathOf(t.Context(), r, &l)
	if err != nil || w.guessed || len(w.points) != len(path)+2 || len(w.stops) != 1 || w.stops[0].id != "B" {
		t.Fatalf("%+v, %v", w, err)
	}
	n.tt = pathTimetable(t, nil)
	w, err = n.pathOf(t.Context(), r, &l)
	if err != nil || !w.guessed || len(w.points) != 3 {
		t.Fatalf("without a path, from stop to stop: %+v, %v", w, err)
	}
	setTestRTCatalogOp(t, "path_test", &rtCatalogOp{AgencyID: "path_test", Profiles: map[string]*rtLineProfile{"1": {Code: "1", Directions: []rtLineDirection{{
		Stops: []*rtLineStop{{ID: "A", Lat: 41.50, Lon: 2}, {ID: "C", Lat: 41.54, Lon: 2}}, Geometry: [][2]float64{{41.50, 2}, {41.54, 2}}}}}}})
	n.tt = pathTimetable(t, path)
	if w, err = n.pathOf(t.Context(), r, &l); err != nil || w.guessed || len(w.points) != len(path)+2 {
		t.Fatalf("the catalogue's trip does not call at B: %+v, %v", w, err)
	}
	usual := func(lat, lon float64) {
		setTestRTCatalogOp(t, "path_test", &rtCatalogOp{AgencyID: "path_test", Profiles: map[string]*rtLineProfile{"1": {Code: "1", Directions: []rtLineDirection{{
			Stops: []*rtLineStop{{ID: "A", Lat: 41.50, Lon: 2}, {ID: "X", Lat: lat, Lon: lon}, {ID: "C", Lat: 41.54, Lon: 2}}, Geometry: [][2]float64{{41.50, 2}, {lat, lon}, {41.54, 2}}}}}}})
	}
	usual(41.52, 2.05)
	if w, err = n.pathOf(t.Context(), r, &l); err != nil || w.guessed || len(w.points) != len(path)+2 {
		t.Fatalf("the usual bus calls at X and not at B: %+v, %v", w, err)
	}
	n.tt = pathTimetable(t, nil)
	if w, err = n.pathOf(t.Context(), r, &l); err != nil || !w.guessed || w.points[1].([]any)[1] != 2.0 {
		t.Fatalf("nor does its path go by B: %+v, %v", w, err)
	}
	usual(41.52, 2.001) // the same stop in another file
	if w, err = n.pathOf(t.Context(), r, &l); err != nil || w.guessed || w.points[2].([]any)[1] != 2.001 {
		t.Fatalf("the usual bus: %+v, %v", w, err)
	}
}

// What is not known before the catalogue is there is not taken to be unknown for ever.
func TestAWayIsLookedForAgainInANewCatalogue(t *testing.T) {
	n := &netTimetable{agency: "path_test", stops: &railStops{all: []railStop{{id: "A", lat: 41.50, lon: 2}, {id: "C", lat: 41.54, lon: 2}}}}
	if way := n.wayBetween(0, 1); way != nil {
		t.Fatal(way)
	}
	setTestRTCatalogOp(t, "path_test", &rtCatalogOp{AgencyID: "path_test", Profiles: map[string]*rtLineProfile{"2": {Code: "2", Directions: []rtLineDirection{{
		Stops: []*rtLineStop{{ID: "Z", Lat: 41.49, Lon: 2}, {ID: "Y", Lat: 41.55, Lon: 2}}, Geometry: [][2]float64{{41.49, 2}, {41.52, 2.004}, {41.55, 2}}}}}}})
	if way := n.wayBetween(0, 1); len(way) < 3 {
		t.Fatal(way)
	}
}
