package main

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// outAndBack is a line that goes east along a street and returns west along it,
// like C-10, N80 and 13 more Casas lines do for over half a kilometre.
func outAndBack() movRoute {
	return movRoute{LineID: 53, Trayecto: 1, Dest: "Tornada", Stops: []movStop{
		{ID: 1, Name: "Inici", Lat: 41.500, Lon: 2.400, Km: 0},
		{ID: 2, Name: "Anada", Lat: 41.500, Lon: 2.412, Km: 1},
		{ID: 3, Name: "Punta", Lat: 41.500, Lon: 2.424, Km: 2},
		{ID: 4, Name: "Tornada", Lat: 41.5001, Lon: 2.4122, Km: 3},
		{ID: 5, Name: "Final", Lat: 41.5001, Lon: 2.400, Km: 4},
	}}
}

func TestAmbArrowFollowsTheBusOnTwoWayStreet(t *testing.T) {
	rt := outAndBack()
	s := &movStatic{Routes: map[int][]movRoute{53: {rt}}}
	now := time.Now()
	for _, c := range []struct {
		name    string
		bearing float64
		next    string
	}{{"eastbound", 90, "Punta"}, {"westbound", 270, "Final"}} {
		v := ambVeh{Line: "C-10", Dir: 1, VehID: "7", ObservedAt: now, MoveAt: now, Bearing: c.bearing, HasBearing: true}
		if c.bearing == 90 {
			v.Lat, v.Lon = 41.5001, 2.4123 // GPS on the wrong side: nearest stop is the returning one
		} else {
			v.Lat, v.Lon = 41.5000, 2.4119
		}
		o := ambVehicleJSONWithPreds(s, 53, movLine{ID: 53, Code: "C-10"}, v, nil, now, now)
		if o == nil {
			t.Fatalf("%s: bus dropped", c.name)
		}
		if d := movAngleDiff(o.Num("bearing"), c.bearing); d > 20 {
			t.Errorf("%s: arrow points to %v, bus travels %v", c.name, o.Num("bearing"), c.bearing)
		}
		if o.Str("toStop") != c.next {
			t.Errorf("%s: next stop %q, want %q", c.name, o.Str("toStop"), c.next)
		}
	}

	prof := &rtLineDirection{}
	for _, st := range rt.Stops {
		prof.Geometry = append(prof.Geometry, [2]float64{st.Lat, st.Lon})
	}
	for _, brg := range []float64{90, 270} {
		if got := ambBearingNearProfile(prof, 41.50005, 2.41195, brg, true); movAngleDiff(got, brg) > 20 {
			t.Errorf("catalog line: arrow %v for a bus travelling %v", got, brg)
		}
	}
	// No pass agrees: the road's own direction stays.
	prof.Geometry = prof.Geometry[:3]
	if got := ambBearingNearProfile(prof, 41.500, 2.400, 270, true); movAngleDiff(got, 90) > 20 {
		t.Errorf("arrow at the start = %v, want the road's 90", got)
	}
}

func TestAmbArrivalsUseTheSamePassAsTheMap(t *testing.T) {
	now := time.Now()
	ap := &ambVehPoller{}
	prev := ambVehLive.Swap(ap)
	t.Cleanup(func() { ambVehLive.Store(prev) })
	arrivals := func(stop int, routes []movRoute, v ambVeh) int {
		v.Line, v.VehID, v.SpeedKmh, v.ObservedAt, v.MoveAt, v.HasBearing = "C-10", "7", 30, now, now, true
		ap.snap.Store(&ambVehSnapshot{At: now, ByLine: map[string][]ambVeh{"c10": {v}}})
		deps, _ := movAmbGpsStopDeps(nil, 53, "C-10", stop, routes, nil, nil, now)
		return len(deps)
	}
	// Already on the way back, but its GPS falls nearer the outbound side.
	back := ambVeh{Dir: 1, Lat: 41.50002, Lon: 2.4150, Bearing: 270}
	if n := arrivals(3, []movRoute{outAndBack()}, back); n != 0 {
		t.Errorf("a returning bus was announced again at the far end (%d arrivals)", n)
	}
	if n := arrivals(5, []movRoute{outAndBack()}, back); n != 1 {
		t.Errorf("a returning bus gives %d arrivals at the last stop, want 1", n)
	}
	// Operator's direction number swapped: the map draws the bus on the other
	// direction, so that is where it must be announced.
	east := movRoute{LineID: 53, Trayecto: 1, Stops: []movStop{{ID: 11, Lat: 41.5, Lon: 2.40}, {ID: 12, Lat: 41.5, Lon: 2.45, Km: 4}}}
	west := movRoute{LineID: 53, Trayecto: 2, Stops: []movStop{{ID: 21, Lat: 41.5, Lon: 2.45}, {ID: 22, Lat: 41.5, Lon: 2.40, Km: 4}}}
	swapped := ambVeh{Dir: 1, Lat: 41.5, Lon: 2.425, Bearing: 270}
	if n := arrivals(12, []movRoute{east, west}, swapped); n != 0 {
		t.Errorf("westbound bus announced at the eastbound stop (%d arrivals)", n)
	}
	if n := arrivals(22, []movRoute{east, west}, swapped); n != 1 {
		t.Errorf("westbound bus gives %d arrivals at its own stop, want 1", n)
	}
}

func TestBusesNotDepartedYetAreNotDrawnAtTheFirstStop(t *testing.T) {
	for _, c := range []struct {
		stopKm, backKm, want float64
		ok                   bool
	}{
		{5, 2, 3, true},       // on the way
		{2.4, 3.5, 0, true},   // slow traffic could explain it: drawn at the start
		{0, 0.4, 0, true},     // about to leave
		{0, 2.3, 0, false},    // first stop, ten minutes away: not departed
		{1, 4, 0, false},      // still on its previous trip
		{0.5, 1.59, 0, true},  // just inside the margin
		{0.5, 1.62, 0, false}, // just outside
	} {
		if km, ok := estimatedKmFromOrigin(c.stopKm, c.backKm); ok != c.ok || math.Abs(km-c.want) > 1e-9 {
			t.Errorf("stop at %v km, bus %v km before it: got %v %v, want %v %v", c.stopKm, c.backKm, km, ok, c.want, c.ok)
		}
	}

	now := time.Date(2026, 12, 21, 10, 0, 0, 0, madrid)
	prof := &rtLineProfile{Code: "L10", Directions: []rtLineDirection{{Headsign: "Centre", Stops: []*rtLineStop{
		{ID: "1", Lat: 41.145, Lon: 1.100}, {ID: "2", Lat: 41.155, Lon: 1.105}, {ID: "3", Lat: 41.165, Lon: 1.110},
	}}}}
	route := rtRoute{Code: "L10"}
	if n := len(reusEstimateLineBusRecords(route, prof, "0", map[string]reusStopSample{"1": {mins: 12, at: now}}, now)); n != 0 {
		t.Errorf("Reus: a bus due at the first stop in 12 min is drawn there already (%d)", n)
	}
	tmbProf := &rtLineProfile{Code: "V15", Directions: []rtLineDirection{{Headsign: "Centre", Stops: []*rtLineStop{
		{ID: "2.1001", Lat: 41.380, Lon: 2.180}, {ID: "2.1002", Lat: 41.390, Lon: 2.170},
	}}}}
	sample := func(min int) map[string][]tmbArrival {
		a := []tmbArrival{{Line: "V15", Direction: "0", VehicleID: "9", ArriveMs: now.Add(time.Duration(min) * time.Minute).UnixMilli()}}
		return map[string][]tmbArrival{"1001": a}
	}
	if n := len(tmbEstimateLineBusesFromSamples(rtRoute{Code: "V15"}, tmbProf, "0", sample(12), now)); n != 0 {
		t.Errorf("TMB: a bus due at the first stop in 12 min is drawn there already (%d)", n)
	}
	if n := len(tmbEstimateLineBusesFromSamples(rtRoute{Code: "V15"}, tmbProf, "0", sample(1), now)); n != 1 {
		t.Errorf("TMB: a bus due at the first stop in 1 min should be drawn, got %d", n)
	}
}

func TestSagalesMissingHeadingIsNotNorth(t *testing.T) {
	now := time.Now()
	parse := func(heading string) *float64 {
		body := `{"ruta":{"id":680,"shortName":"N82"},"bus":{"entities":[{"id":"e1","vehicle":{"vehicle":{"id":"1354"},` +
			`"trip":{"tripId":"t1"},"postion":{"latitude":41.53,"longitude":2.44` + heading + `},"timestamp":1}}]}}`
		_, _, _, _, _, buses, _, err := parseSagalesResponse(680, 0, "N82", nil, []byte(body), now)
		if err != nil || len(buses) != 1 {
			t.Fatalf("parse %q: %v, %d buses", heading, err, len(buses))
		}
		return buses[0].Bearing
	}
	for heading, want := range map[string]string{``: "null", `,"bearing":null`: "null", `,"bearing":0`: "0", `,"bearing":271.4`: "271"} {
		if got := string(toJSON(sagalesBearing(parse(heading), true))); got != want {
			t.Errorf("heading %q is sent as %s, want %s", heading, got, want)
		}
	}
}

func TestHeldPositionReachesTheLiveStream(t *testing.T) {
	fr := newFlightRecorder(newWorld("test"))
	fr.setAutoExtrapolation(false)
	snap := func(held bool) *Obj {
		o := O("vehicleId", "2675", "lineId", "3", "lineCode", "L3", "direction", "0", "lat", 41.54, "lon", 2.44,
			"speedKmh", 0.0, "isRealTime", false, "isEstimated", held, "observedAt", float64(nowMs()))
		if held {
			o.Set("isHeldPosition", true)
		}
		return o
	}
	sent := func() string { return string(toJSON(fr.getLineVehicles("L3"))) }
	fr.ingestVehicle(snap(true))
	if !strings.Contains(sent(), `"isHeldPosition":true`) {
		t.Fatalf("held flag missing: %s", sent())
	}
	fr.ingestVehicle(snap(false))
	if strings.Contains(sent(), "isHeldPosition") {
		t.Fatalf("held flag kept after the GPS came back: %s", sent())
	}
	fr.syncFleetFromWorker([]any{snap(true)})
	if !strings.Contains(sent(), `"isHeldPosition":true`) {
		t.Fatalf("held flag lost between worker and server: %s", sent())
	}
}

func TestSagalesBusesAreFiledUnderTheirOwnDirection(t *testing.T) {
	now := time.Now()
	ms := now.UnixMilli()
	entity := func(veh, dir, stop string) string {
		return fmt.Sprintf(`{"id":"%s","vehicle":{"vehicle":{"id":"%s"},"trip":{"tripId":"T%s","directionId":"%s"},"postion":{"latitude":41.5,"longitude":2.4},"timestamp":%d},`+
			`"tripUpdate":{"stopTimeUpdate":[{"stopId":"%s","realTime":true,"arrival":{"time":%d}}]}}`, veh, veh, veh, dir, ms-1000, stop, ms+300_000)
	}
	body := `{"bus":{"entities":[` + entity("OUT", "0", "A") + "," + entity("BACK", "1", "B") + `]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
	defer srv.Close()
	newP := func(circular bool) *sagalesPoller {
		lm := &sagalesLineMeta{RouteID: 324, Code: "e26"}
		lm.Dirs[0] = &sagalesDirMeta{Stops: []sagalesStop{{ID: "A"}}}
		if !circular {
			lm.Dirs[1] = &sagalesDirMeta{DirID: 1, Stops: []sagalesStop{{ID: "B"}}}
		}
		p := &sagalesPoller{lineIDs: []int{324}, baseURL: srv.URL, client: srv.Client(), guard: newUpstreamBackoff(),
			lines: map[int]*sagalesLineMeta{324: lm}, byCode: map[string][]int{"E26": {324}}, buses: map[string][]sagalesBus{},
			stopName: map[string]string{}, lastActive: map[string]time.Time{}, staticTried: map[string]bool{"324:0": true, "324:1": true}}
		prev := sagalesLive.Swap(p)
		t.Cleanup(func() { sagalesLive.Store(prev) })
		return p
	}
	poll := func(p *sagalesPoller, dirs ...int) {
		for _, d := range dirs {
			if err := p.pollOne(context.Background(), 324, d, false); err != nil {
				t.Fatal(err)
			}
		}
	}

	p := newP(false)
	poll(p, 0, 1)
	if n, c := len(sagalesAllVehicles(now, nil)), sagalesVehicleCounts(now, nil).Total; n != 2 || int(c) != 2 {
		t.Fatalf("two buses drawn as %d, counted as %v", n, c)
	}
	for dir, want := range map[string]string{"0": "OUT", "1": "BACK"} {
		got, _ := sagalesLineBuses("e26", dir, now)
		if len(got) != 1 || got[0].(*Obj).Str("vehicleId") != want {
			t.Errorf("direction %s shows %s, want only %s", dir, toJSON(got), want)
		}
	}
	deps := sagalesStopDepartures(rtLineStop{ID: "B"}, "e26", "", now).Arr("departures")
	if len(deps) != 1 || deps[0].(*Obj).Str("direction") != "1" {
		t.Errorf("arrivals at a return stop: %s, want one, direction 1", toJSON(deps))
	}
	// BACK turned around after direction 1 was polled: the newest report wins.
	p.buses["324:0"] = append(p.buses["324:0"], sagalesBus{VehicleID: "BACK", LineCode: "e26", Lat: 41.6, Lon: 2.4, ObservedMs: ms})
	if got, _ := sagalesLineBuses("e26", "1", now); len(got) != 0 {
		t.Errorf("a bus that turned around is still shown going back: %s", toJSON(got))
	}
	if n := len(sagalesAllVehicles(now, nil)); n != 2 {
		t.Errorf("a bus that turned around is drawn %d times in all, want 2 buses", n)
	}

	// Circular line: only one direction is polled, so nothing may be lost.
	p = newP(true)
	poll(p, 0)
	if got, _ := sagalesLineBuses("e26", "0", now); len(got) != 2 {
		t.Errorf("circular line shows %d buses, want 2", len(got))
	}
}
