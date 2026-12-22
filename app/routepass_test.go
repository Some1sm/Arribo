package main

import (
	"math"
	"math/rand"
	"path/filepath"
	"strings"
	"testing"
)

// realMataroTracker holds the checked-in routes, not a fixture.
func realMataroTracker(t *testing.T) *MataroTracker {
	t.Helper()
	prev := appRoot
	appRoot = filepath.Clean("..")
	t.Cleanup(func() { appRoot = prev })
	tr := newMataroTrackerWithStatic(newWorld("pass"), loadMataroStaticData())
	if n := len(tr.routes("3")); n != 2 {
		t.Fatalf("L3 has %d routes, want 2", n)
	}
	return tr
}

// driveRoute reports a bus every 100 m with GPS noise and the operator's
// headings, which are rounded to 45 degrees.
func driveRoute(coords []LatLon, table PolyTable, rng *rand.Rand, visit func(p LatLon, heading any, along float64)) {
	for along := 60.0; along < table.Total-60; along += 100 {
		at, brg, _ := pointAtDistance(coords, &table, along)
		p := LatLon{at.Lat + rng.NormFloat64()*8/111320, at.Lon + rng.NormFloat64()*8/83300}
		visit(p, math.Mod(math.Round(brg/45)*45, 360), along)
	}
}

func TestRoutePassOnMataroLines(t *testing.T) {
	tr := realMataroTracker(t)
	rng := rand.New(rand.NewSource(1))
	const wrong = 150.0
	for _, line := range []string{"1", "2", "3", "4", "5", "6", "7", "8"} {
		for dir, route := range tr.routes(line) {
			coords, table := tr.routePolyTable(route)
			stops := objList(route.Get("stops"))
			pos := stopsAlongRoute(stops, coords, table.Cum)
			if pos == nil {
				t.Fatalf("L%s dir %d: stops could not be placed in order", line, dir)
			}
			for i := 1; i < len(pos); i++ {
				if pos[i] < pos[i-1]-1 {
					t.Fatalf("L%s dir %d: stop %d placed before stop %d", line, dir, i+1, i)
				}
			}
			n, oldPass, newPass, oldStop, newStop := 0, 0, 0, 0, 0
			for range 20 {
				driveRoute(coords, table, rng, func(p LatLon, heading any, along float64) {
					n++
					stopOff := func(seg *Obj) float64 {
						return math.Abs(pos[int(seg.Num("fromSeq"))-1] - along)
					}
					// A stop on the wrong pass is much farther along the route than the right one.
					nearest := math.Inf(1)
					for _, s := range pos[:len(pos)-1] { // the last stop is always reported as "previous -> last"
						nearest = math.Min(nearest, math.Abs(s-along))
					}
					old := snapPointToPolyline(p, coords)
					_, _, oldAlong := segmentProjection(p, coords, table.Cum, old.Index)
					got := snapToRoutePass(p, heading, coords, table.Cum)
					if math.Abs(oldAlong-along) > wrong {
						oldPass++
					}
					if math.Abs(got.Along-along) > wrong {
						newPass++
					}
					if stopOff(tr.findNearestSegment(old.Lat, old.Lon, stops)) > nearest+2*wrong {
						oldStop++
					}
					if stopOff(tr.findSegmentOnPass(got.Lat, got.Lon, stops, coords, table.Cum, got.Along, got.Ambiguous)) > nearest+2*wrong {
						newStop++
					}
				})
			}
			pct := func(k int) float64 { return 100 * float64(k) / float64(n) }
			t.Logf("L%s dir %d: wrong pass %.1f%% -> %.1f%%, wrong stop %.1f%% -> %.1f%%", line, dir, pct(oldPass), pct(newPass), pct(oldStop), pct(newStop))
			if pct(newPass) > 3 || pct(newStop) > 3 || newPass > oldPass+n/200 || newStop > oldStop+n/200 {
				t.Errorf("L%s dir %d: too many buses on the wrong pass", line, dir)
			}
		}
	}
}

func TestSnapToRoutePassWithoutHeadingIsNearest(t *testing.T) {
	tr := realMataroTracker(t)
	route := tr.routes("3")[0]
	coords, table := tr.routePolyTable(route)
	driveRoute(coords, table, rand.New(rand.NewSource(2)), func(p LatLon, _ any, _ float64) {
		for _, heading := range []any{nil, Undefined, 0.0, math.NaN()} {
			if got, want := snapToRoutePass(p, heading, coords, table.Cum).SnapResult, snapPointToPolyline(p, coords); got != want {
				t.Fatalf("heading %v: %+v, want the nearest point %+v", heading, got, want)
			}
		}
	})
}

func TestBusLostWhileStoppedIsHeld(t *testing.T) {
	baseMs := localTimeToUtcDate(2026, 2, 18, 12, 30, 0)
	now := float64(baseMs)
	lost := func(speed float64) (seen, after *Obj) {
		w, routes, _ := newSyntheticLine1World(t, baseMs, []string{"12:10"}, []string{"12:10"}, 40*60, 40*60, 0.01)
		stops := objList(routes[0].Get("stops"))
		bus := makeSyntheticVehicle("2690", "1", "0", 41.5400, 2.4650, speed, 2, now-1000, now-1000, "bearing", 90.0)
		seen = w.tracker.processBusesWithDeadReckoning([]any{bus}, routes[0], stops, "0", []any{bus}, now, routes)[0]
		out := w.tracker.processBusesWithDeadReckoning(nil, routes[0], stops, "0", nil, now+60000, routes)
		if len(out) != 1 {
			t.Fatalf("speed %v: %d buses after losing the signal, want 1", speed, len(out))
		}
		return seen, out[0]
	}

	seen, held := lost(0)
	if d := distM(seen.Num("lat"), seen.Num("lon"), held.Num("lat"), held.Num("lon")); d > 1 {
		t.Fatalf("a bus lost while stopped moved %.0f m", d)
	}
	if !truthy(held.Get("isEstimated")) || !truthy(held.Get("isHeldPosition")) || held.Num("speedKmh") != 0 || !strings.Contains(held.Str("statusText"), "aturat") {
		t.Fatalf("held bus must be marked as estimated and stopped: %s", toJSON(held))
	}
	seen, moved := lost(18)
	if d := distM(seen.Num("lat"), seen.Num("lon"), moved.Num("lat"), moved.Num("lon")); d < 200 || truthy(moved.Get("isHeldPosition")) {
		t.Fatalf("a moving bus must still be advanced (moved %.0f m)", d)
	}

	// The operator can also keep listing the bus with its old fix.
	w, routes, _ := newSyntheticLine1World(t, baseMs, []string{"12:10"}, []string{"12:10"}, 40*60, 40*60, 0.01)
	for speed, want := range map[float64]bool{0: true, 22: false} {
		old := makeSyntheticVehicle("2691", "1", "0", 41.5400, 2.4650, speed, 2, now-70000, now-70000)
		got := w.tracker.processBusesWithDeadReckoning([]any{old}, routes[0], objList(routes[0].Get("stops")), "0", []any{old}, now, routes)[0]
		if !truthy(got.Get("isEstimated")) || truthy(got.Get("isHeldPosition")) != want || strings.Contains(got.Str("statusText"), "aturat") != want {
			t.Errorf("old fix at %v km/h: %s, want held=%v", speed, toJSON(got), want)
		}
	}
}

// L1 on 22 Dec 2026: the bus had left the hospital and stood at the roundabout
// 255 m on, and the map showed it parked at the terminus.
func TestBusStoppedAfterLeavingIsNotAtTheTerminus(t *testing.T) {
	tr := realMataroTracker(t)
	const now = 1797958567000.0
	for _, line := range []string{"1", "2", "3", "4", "5", "6", "7", "8"} {
		routes := tr.routes(line)
		for dir, route := range routes {
			coords, table := tr.routePolyTable(route)
			stops := objList(route.Get("stops"))
			parked := func(along float64) bool {
				at, brg, _ := pointAtDistance(coords, &table, along)
				bus := makeSyntheticVehicle("2662", line, jsString(float64(dir)), at.Lat, at.Lon, 0, 2, now-60000, now-60000, "bearing", brg)
				tr.vehicleHistory.Clear()
				out := tr.processBusesWithDeadReckoning([]any{bus}, route, stops, jsString(float64(dir)), []any{bus}, now, routes)
				if len(out) != 1 {
					t.Fatalf("L%s dir %d: got %d buses, want 1", line, dir, len(out))
				}
				return truthy(out[0].Get("isTerminalLayover"))
			}
			start := stopsAlongRoute(stops, coords, table.Cum)[0]
			if !parked(start) {
				t.Errorf("L%s dir %d: a bus stopped at its first stop is not shown waiting", line, dir)
			}
			for along := start; along < table.Total/2; along += 20 {
				at, _, _ := pointAtDistance(coords, &table, along)
				if !atTerminus(at.Lat, at.Lon, stops[0]) && parked(along) {
					t.Errorf("L%s dir %d: shown waiting %.0f m into the route", line, dir, along-start)
					break
				}
			}
		}
	}
}

// Only a bus standing at the first stop waits for the next departure: one that
// has left and stands at a junction reaches the stops ahead without that wait.
func TestArrivalsOfABusStoppedAfterLeaving(t *testing.T) {
	baseMs := localTimeToUtcDate(2026, 2, 18, 12, 30, 0)
	w, routes, _ := newSyntheticLine1World(t, baseMs, []string{"12:55"}, []string{}, 20*60, 20*60, 0.01)
	stops := objList(routes[0].Get("stops"))
	origin, target := stops[0], stops[1]
	now := float64(baseMs)
	minutes := func(ahead float64) float64 {
		at := func(key string) float64 {
			return origin.Num(key) + ahead*(target.Num(key)-origin.Num(key))
		}
		bus := makeSyntheticVehicle("2662", "1", "0", at("latitude"), at("longitude"), 0, 2, now-5000, now-5000)
		fleet := []any{bus}
		entry := &siriCacheEntry{ts: now, data: &fleet}
		w.tracker.w.siri.setCache("veh_1", entry)
		w.tracker.lineDetailsCache.Set("1_both", &lineDetailsEntry{result: O("activeBuses", fleet), source: entry,
			bucket: int64(now / 1000), generation: w.tracker.lineCacheGen})
		w.mu.Lock()
		defer w.mu.Unlock()
		est, ok := w.tracker.estimateArrivalsForStop(target.Str("id"), "1", nil, O())
		if !ok || len(est) != 1 {
			t.Fatalf("estimates = %s", toJSON(est))
		}
		return asObj(est[0]).Num("minutesAway")
	}
	gap := distM(origin.Num("latitude"), origin.Num("longitude"), target.Num("latitude"), target.Num("longitude"))
	if got := minutes(0); got < 25 {
		t.Errorf("a bus at the first stop arrives in %v min, before its departure in 25", got)
	}
	if got := minutes(200 / gap); got > 10 {
		t.Errorf("a bus 200 m into the route arrives in %v min: it was made to wait for the next departure", got)
	}
}
