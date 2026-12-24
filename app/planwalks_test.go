package main

// Walks as long as the streets make them: between stops (stop_walks.json) and at the
// ends of a trip (the walking service).

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestStopWalksGoRoundTheRiver(t *testing.T) {
	file := filepath.Join(t.TempDir(), "w.json")
	if err := os.WriteFile(file, []byte(`{"about":"x","walks":[[41.4,2.1008,41.4,2.1044,1500],[41.4,2.1044,41.4,2.1,null]]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := readStopWalks(file)
	if err != nil {
		t.Fatal(err)
	}
	s, far, a := w.place(41.40001, 2.10081), w.place(41.4, 2.1044), w.place(41.4001, 2.1001)
	if s == 0 || far == 0 || a == 0 || w.place(41.4, 2.1015) != 0 {
		t.Fatalf("places: %d %d %d, %d", s, far, a, w.place(41.4, 2.1015))
	}
	if m, ok := w.between(far, s, 300); !ok || m != 1200 {
		t.Errorf("round the river: %v %v", m, ok)
	}
	if _, ok := w.between(a, far, 370); ok {
		t.Error("no way there, and one was given")
	}
	if m, ok := w.between(a, s, 60); !ok || m != 60 {
		t.Errorf("a pair the file does not have: %v %v", m, ok)
	}

	old := knownStopWalks
	t.Cleanup(func() { knownStopWalks = old })
	knownStopWalks = func() *stopWalks { return w }
	net := packOne(t, "gencat_bus", changeFeed(nil))
	n := net.ops[0]
	from := n.stops.byID["S"]
	for _, w := range net.walks[net.walkFrom[from]:net.walkFrom[from+1]] {
		if w.to == n.stops.byID["T"] && w.metres != 1200 {
			t.Errorf("S to T is %d m", w.metres)
		}
	}
}

func TestStopWalksFile(t *testing.T) {
	w, err := readStopWalks(filepath.Join("..", "src", "data", "stop_walks.json"))
	if err != nil || len(w.metres) < 5000 {
		t.Fatalf("%v", err)
	}
	// Reus: the railway is between the station and Barri Gaudí.
	if m, ok := w.between(w.place(41.1605, 1.1001), w.place(41.1615, 1.0959), 369); !ok || m < 600 {
		t.Errorf("Reus station to Barri Gaudí: %v m, %v", m, ok)
	}
	// Figueres-Vilafant's own bus stop is at its door, whatever the map says.
	if m, _ := w.between(w.place(42.2629, 2.9428), w.place(42.2648, 2.9435), 219); m != 219 {
		t.Errorf("Figueres-Vilafant to its bus stop: %v m", m)
	}
}

// riverFeed has two stops near the point 41.4000, 2.1000: R, 200 m north beyond a
// river, and B, 330 m east on this side.
var riverFeed = map[string]string{
	"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nX,X,http://example.com,Europe/Madrid\n",
	"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20260101,20301231\n",
	"routes.txt":     "route_id,agency_id,route_short_name,route_long_name,route_type\nL1,X,L1,L1,3\nL2,X,L2,L2,3\n",
	"trips.txt":      "route_id,service_id,trip_id,trip_headsign,direction_id\nL1,ALL,r1,Z,0\nL1,ALL,r2,Z,0\nL2,ALL,b1,Z,0\n",
	"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\nR,River,41.4018,2.1000,0,\nB,Bank,41.4000,2.1040,0,\nZ,End,41.5000,2.2000,0,\n",
	"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nr1,09:08:00,09:08:00,R,1\nr1,09:30:00,09:30:00,Z,2\nr2,09:40:00,09:40:00,R,1\nr2,10:02:00,10:02:00,Z,2\nb1,09:14:00,09:14:00,B,1\nb1,09:40:00,09:40:00,Z,2\n",
}

func TestThePlannerWalksAlongTheStreets(t *testing.T) {
	var asked atomic.Int32
	var slow, far atomic.Bool
	ors := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		body, _ := io.ReadAll(r.Body)
		if slow.Load() {
			time.Sleep(planWalkWait + 300*time.Millisecond)
		}
		to, metres, secs := `[2.104,41.4]`, "420", "320"
		if strings.Contains(string(body), "41.4018") {
			to, metres, secs = `[2.1,41.4018]`, "1700", "1300"
		}
		if far.Load() {
			metres, secs = "9000", "6800"
		}
		io.WriteString(w, `{"features":[{"geometry":{"type":"LineString","coordinates":[[2.1,41.4],[2.101,41.401],`+to+`]},"properties":{"summary":{"distance":`+metres+`,"duration":`+secs+`}}}]}`)
	}))
	defer ors.Close()
	oldRouter := walkRouter
	defer func() { walkRouter = oldRouter }()
	router := func(url string) {
		walkRouter = &pedestrianRouter{url: url, timeout: 2500 * time.Millisecond, maxEntry: 256, cache: map[string]*walkCacheEntry{}, pending: map[string]*walkFlight{}}
	}

	k, _ := setupMultiAgencyRailPlanEnv(t, map[string]map[string]string{"gencat_bus": riverFeed})
	w := newWorld("planwalks")
	w.mu.Lock()
	defer w.mu.Unlock()
	searches := 0
	s := &Server{w: w, historyQueryFn: func(ctx context.Context, op string, args any, _ float64) (any, error) {
		searches++
		return k.railPlanOp(ctx, args.(*Obj))
	}}
	day := time.Date(2026, 12, 22, 9, 0, 0, 0, madrid)
	plan := func(max float64) []any {
		searches = 0
		asked.Store(0)
		args := O("from", O("typed", "x", "name", "x", "explicitPoint", true, "hasPoint", true, "lat", 41.4, "lon", 2.1),
			"to", O("typed", "z", "name", "z", "explicitPoint", true, "hasPoint", true, "lat", 41.5, "lon", 2.2), "departUnix", float64(day.Unix()), "walkingSpeed", 80.0, "maxWalkingDistance", max, "preference", "fastest")
		list, _ := s.planOnStreets(t.Context(), args)
		return list
	}
	first := func(list []any) (leaves string, walk *Obj) {
		if len(list) == 0 {
			t.Fatal("no journeys")
		}
		it := list[0].(*Obj)
		return it.Str("departureTime"), it.ObjAt("walkToFirstStop")
	}

	router("")
	if at, walk := first(plan(2000)); at != "09:08" || walk.Get("approximate") != true || searches != 1 {
		t.Errorf("without the service: %s in %d searches, %s", at, searches, toJSON(walk))
	}
	router(ors.URL)
	at, walk := first(plan(2000))
	if at != "09:14" || walk.Get("approximate") != false || walk.Num("distanceMeters") != 420 || walk.Num("durationSeconds") != 320 || len(walk.Arr("polyline")) != 3 {
		t.Errorf("along the streets: %s, %s", at, toJSON(walk))
	}
	if n := asked.Load(); n > planWalkMost || n < 2 {
		t.Errorf("%d walks asked", n)
	}
	if at, _ := first(plan(2000)); at != "09:14" || asked.Load() != 0 {
		t.Errorf("the second time: %s, %d walks asked", at, asked.Load())
	}
	// A walk of 6 km where the straight line is 200 m: not the trip with 200 m, but none.
	far.Store(true)
	router(ors.URL)
	if list := plan(2000); len(list) != 0 {
		t.Errorf("a walk that is not there: %s", toJSON(list))
	}
	far.Store(false)
	slow.Store(true)
	router(ors.URL)
	start := time.Now()
	if at, walk := first(plan(2000)); at != "09:08" || walk.Get("approximate") != true || time.Since(start) > planWalkWait+250*time.Millisecond {
		t.Errorf("with a slow service: %s after %v, %s", at, time.Since(start), toJSON(walk))
	}
}
