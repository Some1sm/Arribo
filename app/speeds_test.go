package main

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"
)

// A straight line north, one point every 100 m; 1 km between stops.
func northLine(km int) [][2]float64 {
	var out [][2]float64
	for m := 0; m <= km*1000; m += 100 {
		out = append(out, [2]float64{41.5 + float64(m)/111195, 2.2})
	}
	return out
}

func atMetre(m float64) LatLon { return LatLon{41.5 + m/111195, 2.2} }

func reversedPath(p [][2]float64) [][2]float64 {
	out := make([][2]float64, len(p))
	for i := range p {
		out[len(p)-1-i] = p[i]
	}
	return out
}

func TestPlaceStops(t *testing.T) {
	at := []LatLon{atMetre(0), atMetre(1000), {41.6, 2.9}, atMetre(2000)}
	for name, path := range map[string][][2]float64{"drawn along": northLine(3), "drawn the other way": reversedPath(northLine(3))} {
		_, _, kept, along := placeStops(at, path, 300)
		if len(kept) != 3 || kept[2] != 3 {
			t.Fatalf("%s: kept %v, want the stop far away left out", name, kept)
		}
		if d := along[2] - along[0]; math.Abs(d-2000) > 5 {
			t.Errorf("%s: %0.f m between the ends, want 2000", name, d)
		}
	}
	if _, _, kept, _ := placeStops(at[:1], northLine(3), 300); kept != nil {
		t.Error("one stop is no line")
	}
}

func testTrip(k *speedTracker) *speedTrip {
	coords, cum, _, along := placeStops([]LatLon{atMetre(200), atMetre(1200), atMetre(2200)}, northLine(3), 300)
	tr := &speedTrip{line: "R1", coords: coords, cum: cum}
	for i, name := range []string{"A", "B", "C"} {
		tr.stops = append(tr.stops, speedStop{name: name, along: along[i], arr: float64(i) * 100, dep: float64(i) * 100})
	}
	tr.reset()
	return tr
}

func TestSpeedTrackerSections(t *testing.T) {
	const t0 = 1797900000
	k := &speedTracker{speedParams: busSpeedParams, agencyID: "x"}
	tr, out := testTrip(k), map[speedKey]*speedSum{}
	for i := 0; i <= 30; i++ { // 10 m/s, read every 10 s
		k.advance(tr, atMetre(float64(i)*100), t0+int64(i)*10, out)
	}
	if len(out) != 2 {
		t.Fatalf("%d sections, want A-B and B-C", len(out))
	}
	for key, s := range out {
		if s.Runs != 1 || math.Abs(s.RealSec-100) > 12 || s.SchedSec != 100 {
			t.Errorf("%s-%s: %+v, want one run of about 100 s", key.From, key.To, *s)
		}
	}

	// The other way along the line closes nothing.
	tr, out = testTrip(k), map[speedKey]*speedSum{}
	for i := 0; i <= 30; i++ {
		k.advance(tr, atMetre(3000-float64(i)*100), t0+int64(i)*10, out)
	}
	if len(out) != 0 {
		t.Errorf("a bus going the other way gave %d sections", len(out))
	}

	// Readings that stand still and then jump 2 km in 10 s say nothing.
	tr, out = testTrip(k), map[speedKey]*speedSum{}
	for i, m := range []float64{0, 100, 300, 2500, 2600} {
		k.advance(tr, atMetre(m), t0+int64(i)*10, out)
	}
	if len(out) != 0 {
		t.Errorf("a jump gave %d sections", len(out))
	}

	// A train only shown at stations: from one jump to the next.
	stations := func(metres ...float64) map[speedKey]*speedSum {
		k := &speedTracker{speedParams: railSpeedParams, agencyID: "x"}
		coords, cum, _, along := placeStops([]LatLon{atMetre(200), atMetre(5200), atMetre(10200)}, northLine(11), 300)
		tr, out := &speedTrip{line: "R4", coords: coords, cum: cum}, map[speedKey]*speedSum{}
		for i, name := range []string{"A", "B", "C"} {
			tr.stops = append(tr.stops, speedStop{name: name, along: along[i], arr: float64(i) * 240, dep: float64(i) * 240})
		}
		tr.reset()
		for i, m := range metres {
			k.advance(tr, atMetre(m), t0+int64(i)*60, out)
		}
		return out
	}
	shown := stations(200, 200, 5200, 5200, 5200, 5200, 10200, 10200)
	if s := shown[speedKey{AgencyID: "x", Line: "R4", From: "A", To: "B", Date: "2026-12-22"}]; len(shown) != 1 || s == nil || s.RealSec != 240 {
		t.Errorf("station to station: %v, want A-B in 240 s", shown)
	}
	if mixed := stations(200, 600, 5200, 5200, 10200); len(mixed) != 0 {
		t.Errorf("one end seen moving, the other as a jump: %v", mixed)
	}
	// Trailing behind and snapping to the station on arrival.
	if snap := stations(200, 600, 1500, 5200, 5200, 5700, 6500); len(snap) != 1 {
		t.Errorf("a snap to the next station: %v, want A-B", snap)
	}
	if skipped := stations(200, 600, 1500, 10200); len(skipped) != 0 {
		t.Errorf("a jump past a whole station: %v", skipped)
	}

	// A pause longer than a train's limit hides when it passed.
	rail := &speedTracker{speedParams: railSpeedParams, agencyID: "x"}
	tr, out = testTrip(rail), map[speedKey]*speedSum{}
	for i, m := range []float64{0, 500, 1000, 1500, 2500} {
		rail.advance(tr, atMetre(m), t0+int64(i)*120, out)
	}
	if len(out) != 0 {
		t.Errorf("two minutes between readings gave %d sections", len(out))
	}
}

// FGC's positions are minutes apart: its limit takes them, the usual one does
// not.
func TestSpeedTrackerSparseReadings(t *testing.T) {
	const t0 = 1797900000
	for agency, want := range map[string]int{"fgc": 2, "renfe_rodalies": 0} {
		k := newSpeedTracker(agency)
		tr, out := testTrip(k), map[speedKey]*speedSum{}
		for i := 0; i <= 2; i++ { // 10 m/s, read every 150 s
			k.advance(tr, atMetre(float64(i)*1500), t0+int64(i)*150, out)
		}
		if len(out) != want {
			t.Errorf("%s: %d sections, want %d", agency, len(out), want)
		}
		for key, s := range out {
			if s.Runs != 1 || math.Abs(s.RealSec-100) > 12 {
				t.Errorf("%s %s-%s: %+v, want one run of about 100 s", agency, key.From, key.To, *s)
			}
		}
	}
}

func TestSpeedRun(t *testing.T) {
	if _, ok := speedRun(1000, 60, 10, 45); ok {
		t.Error("360 km/h accepted")
	}
	if s, _ := speedRun(1000, 60, 2000, 45); s.Held != 1 || s.Runs != 0 {
		t.Errorf("a train held for half an hour: %+v", s)
	}
	if s, ok := speedRun(1000, 0, 60, 45); !ok || s.Runs != 1 {
		t.Error("a section without scheduled time does not count")
	}
	if s, ok := speedRun(20000, -1, 1500, 45); !ok || s.Runs != 1 || s.SchedSec != -1 {
		t.Errorf("without a timetable: %+v", s)
	}
}

func TestSpeedDirections(t *testing.T) {
	line := []speedLine{{dir: 0, headsign: "C", stops: []string{"A", "B", "C"}, at: []LatLon{{41.5, 0}, {41.51, 2.1}, {41.52, 2.2}}}}
	key := func(a, b string) speedKey { return speedKey{AgencyID: "x", Line: "1", From: a, To: b} }
	sums := map[speedKey]*speedSum{key("A", "B"): {Runs: 2, Metres: 2000, SchedSec: 200, RealSec: 400}}
	out := speedDirections(line, sums, "x", "1")
	if len(out) != 1 {
		t.Fatal("no direction")
	}
	d := out[0].(*Obj)
	first := d.Get("sections").([]any)[0].(*Obj)
	if first.Num("scheduledKmh") != 36 || first.Num("realKmh") != 18 || d.Num("missing") != 1 {
		t.Errorf("got %s", toJSON(d))
	}
	// Where each section begins and ends, measured or not, for the map.
	second := d.Get("sections").([]any)[1].(*Obj)
	if got := string(toJSON(first.Get("fromAt"))) + string(toJSON(first.Get("toAt"))) + string(toJSON(second.Get("toAt"))); got != "[41.5,0][41.51,2.1][41.52,2.2]" {
		t.Errorf("the ends of the sections = %s", got)
	}
	sums[key("B", "C")] = &speedSum{Runs: 1, Metres: 1000, SchedSec: -1, RealSec: 100}
	total := speedDirections(line, sums, "x", "1")[0].(*Obj).Get("total").(*Obj)
	if total.Get("scheduledKmh") != nil || total.Num("realKmh") != 24 {
		t.Errorf("a section without a timetable leaves the line's scheduled speed unknown: %s", toJSON(total))
	}
}

func busSpeedTestCatalog(t *testing.T) {
	t.Helper()
	line := func(p [][2]float64, dir int, stops ...*rtLineStop) rtLineDirection {
		return rtLineDirection{DirectionID: dir, Headsign: stops[len(stops)-1].Name, Stops: stops, Geometry: p}
	}
	stop := func(name string, m float64) *rtLineStop {
		return &rtLineStop{ID: name, Name: name, Lat: atMetre(m).Lat, Lon: atMetre(m).Lon}
	}
	a, b, c := stop("A", 200), stop("B", 1200), stop("C", 2200)
	prof := &rtLineProfile{Code: "7", Directions: []rtLineDirection{line(northLine(3), 0, a, b, c), line(reversedPath(northLine(3)), 1, c, b, a)}}
	old, had := rtCatalog.Load(sagalesAgencyID)
	rtCatalog.Store(sagalesAgencyID, &rtCatalogOp{AgencyID: sagalesAgencyID, Mode: "bus", Lines: []rtRoute{{Code: "7"}}, Profiles: map[string]*rtLineProfile{"7": prof}})
	t.Cleanup(func() {
		if had {
			rtCatalog.Store(sagalesAgencyID, old)
		} else {
			rtCatalog.Delete(sagalesAgencyID)
		}
	})
}

func TestBusSpeedStore(t *testing.T) {
	busSpeedTestCatalog(t)
	path := filepath.Join(t.TempDir(), "live_speeds.json")
	s := newBusSpeedStore(path)
	start := time.Now().Add(-10 * time.Minute).Unix()
	for i := 0; i <= 60; i++ { // there and back, without saying which way
		m := float64(i) * 100
		if m > 3000 {
			m = 6000 - m
		}
		p := atMetre(m)
		s.observe(context.Background(), []busFix{{sagalesAgencyID, "7", "101", p.Lat, p.Lon, start + int64(i)*10, -1, 0}})
	}
	sums, _ := s.sections(sagalesAgencyID, "7", time.Now().AddDate(0, 0, -7))
	for _, k := range []speedKey{{Dir: 0, From: "A", To: "B"}, {Dir: 0, From: "B", To: "C"}, {Dir: 1, From: "C", To: "B"}, {Dir: 1, From: "B", To: "A"}} {
		k.AgencyID, k.Line = sagalesAgencyID, "7"
		if v := sums[k]; v == nil || v.Runs != 1 || math.Abs(v.RealSec-100) > 12 || v.SchedSec >= 0 {
			t.Errorf("%d %s-%s: %+v, want a run of about 100 s and no timetable", k.Dir, k.From, k.To, v)
		}
	}
	if len(sums) != 4 {
		t.Errorf("%d sections, want 4", len(sums))
	}

	s.save(true)
	again, _ := newBusSpeedStore(path).sections(sagalesAgencyID, "7", time.Now().AddDate(0, 0, -7))
	if len(again) != 4 {
		t.Errorf("%d sections after a restart, want 4", len(again))
	}

	// Weeks too old go.
	s.mu.Lock()
	s.sums.set(speedKey{AgencyID: sagalesAgencyID, Line: "7", From: "A", To: "B", Date: "2020-01-06"}, speedSum{Runs: 1})
	s.dirty = true
	s.mu.Unlock()
	s.save(true)
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.sums.m {
		if s.sums.texts[k.week] < oldestSpeedWeek(time.Now()) {
			t.Errorf("kept %v", k)
		}
	}
}

func TestSpeedWeek(t *testing.T) {
	for in, want := range map[string]string{"2026-12-22T00:30:00+01:00": "2026-12-21", "2026-12-27T23:30:00+01:00": "2026-12-21", "2026-12-28T00:10:00+01:00": "2026-12-28", "2026-10-25T02:30:00+01:00": "2026-10-19"} {
		at, err := time.Parse(time.RFC3339, in)
		if err != nil {
			t.Fatal(err)
		}
		if got := speedWeek(at); got != want {
			t.Errorf("%s: week of %s, want %s", in, got, want)
		}
	}
}
