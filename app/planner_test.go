package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func newMataroTestRouter(tb testing.TB) *TransitRouter {
	tb.Helper()
	prevRoot := appRoot
	appRoot = filepath.Clean("..")
	tb.Cleanup(func() { appRoot = prevRoot })
	loadTestSchedules(tb)
	trk := newMataroTracker(nil)
	r := newTransitRouter(trk)
	if len(r.routesGraph) == 0 {
		tb.Fatal("expected non-empty Mataró routesGraph")
	}
	return r
}

// referenceBuildCandidates reproduces the pre-optimization brute-force
// buildCandidates (linear stopIndexIn, unindexed haversine scan, eager
// sliceRoutePolyline, and inline walkTo/walkFrom) for exact equivalence checks.
func referenceBuildCandidates(r *TransitRouter, orig, dest []*stopCand, opt planOptions, origin, destination any) ([]*Obj, error) {
	refStopIndexIn := func(stops []*graphStop, id string) int {
		for i, s := range stops {
			if s.id == id || s.sh == id {
				return i
			}
		}
		return -1
	}
	refMakeLeg := func(route *graphRoute, stops []*graphStop, ride float64) *Obj {
		first, last := stops[0], stops[len(stops)-1]
		destName := route.destName
		if destName == "" {
			destName = last.name
			if destName == "" {
				destName = "Destinació"
			}
		}
		n := float64(len(stops) - 1)
		return O(
			"lineId", route.lineID, "lineCode", route.lineCode, "lineColor", route.color, "color", route.color,
			"direction", route.direction, "destination", destName,
			"fromStop", first.obj, "toStop", last.obj, "intermediateStops", stopObjs(stops),
			"polyline", r.sliceRoutePolyline(route.coords, first, last),
			"stopsCount", n, "stopCount", n,
			"durationMinutes", ride, "durationMins", ride, "travelTimeMins", ride,
		)
	}

	var direct, transfer []*Obj
	seenDirect := map[string]bool{}
	seenTransfer := map[string]bool{}
	for _, o := range orig {
		for _, d := range dest {
			if o.id == d.id {
				continue
			}
			for _, route := range r.routesGraph {
				oi := refStopIndexIn(route.stops, o.id)
				if oi == -1 {
					continue
				}
				di := refStopIndexIn(route.stops, d.id)
				if di == -1 || di <= oi {
					continue
				}
				key := route.lineID + "_" + route.direction + "_" + o.id + "_" + d.id
				if seenDirect[key] {
					continue
				}
				seenDirect[key] = true
				inter := route.stops[oi : di+1]
				n := float64(di - oi)
				ride := math.Max(3, jsRound(n*1.8))
				w1, err := walkTo(o, inter[0], opt, origin)
				if err != nil {
					return nil, err
				}
				w2, err := walkFrom(d, inter[len(inter)-1], opt, destination)
				if err != nil {
					return nil, err
				}
				total := walkMins(w1) + ride + walkMins(w2)
				direct = append(direct, O(
					"type", "direct", "transfersCount", 0.0, "stopsCount", n, "stopCount", n,
					"rideMinutes", ride, "totalDurationMinutes", total, "totalDurationMins", total,
					"originStop", o.obj, "destStop", d.obj, "walkToFirstStop", w1, "walkFromLastStop", w2,
					"legs", []any{refMakeLeg(route, inter, ride)},
				))
			}
		}
	}
	for _, o := range orig {
		for _, d := range dest {
			if o.id == d.id {
				continue
			}
			for _, r1 := range r.routesGraph {
				oi := refStopIndexIn(r1.stops, o.id)
				if oi == -1 {
					continue
				}
				for t1 := oi + 1; t1 < len(r1.stops); t1++ {
					ts := r1.stops[t1]
					for _, r2 := range r.routesGraph {
						if r2.lineID == r1.lineID && r2.direction == r1.direction {
							continue
						}
						di := refStopIndexIn(r2.stops, d.id)
						if di == -1 {
							continue
						}
						type pt2 struct {
							idx  int
							stop *graphStop
							dist float64
						}
						var possible []pt2
						for i, s2 := range r2.stops {
							if i >= di {
								continue
							}
							if s2.id == ts.id || s2.sh == ts.id {
								possible = append(possible, pt2{i, s2, 0})
							} else if s2.lname == ts.lname {
								possible = append(possible, pt2{i, s2, distM(ts.lat, ts.lon, s2.lat, s2.lon)})
							} else if dist := distM(ts.lat, ts.lon, s2.lat, s2.lon); dist <= 160 {
								possible = append(possible, pt2{i, s2, dist})
							}
						}
						for _, p := range possible {
							if di <= p.idx {
								continue
							}
							key := r1.lineID + "_" + r2.lineID + "_" + ts.id + "_" + p.stop.id + "_" + o.id + "_" + d.id
							if seenTransfer[key] {
								continue
							}
							seenTransfer[key] = true
							leg1 := r1.stops[oi : t1+1]
							leg2 := r2.stops[p.idx : di+1]
							n1, n2 := float64(t1-oi), float64(di-p.idx)
							ride1 := math.Max(2, jsRound(n1*1.8))
							ride2 := math.Max(2, jsRound(n2*1.8))
							l1last, l2first := leg1[len(leg1)-1], leg2[0]
							tw := O("from", gsLatLon(l1last), "to", gsLatLon(l2first), "fromStop", l1last.obj, "toStop", l2first.obj,
								"distanceMeters", jsRound(p.dist), "walkingMinutes", math.Max(0, jsRound(p.dist/80)))
							w1, err := walkTo(o, leg1[0], opt, origin)
							if err != nil {
								return nil, err
							}
							w2, err := walkFrom(d, leg2[len(leg2)-1], opt, destination)
							if err != nil {
								return nil, err
							}
							total := walkMins(w1) + ride1 + 5 + ride2 + tw.Num("walkingMinutes") + walkMins(w2)
							transfer = append(transfer, O(
								"type", "transfer", "transfersCount", 1.0, "transferStop", ts.obj, "transferWalk", tw,
								"walkToFirstStop", w1, "walkFromLastStop", w2,
								"stopsCount", n1+n2, "stopCount", n1+n2, "rideMinutes", ride1+ride2,
								"transferWaitMinutes", 5.0, "totalDurationMinutes", total, "totalDurationMins", total,
								"originStop", o.obj, "destStop", d.obj,
								"legs", []any{refMakeLeg(r1, leg1, ride1), refMakeLeg(r2, leg2, ride2)},
							))
						}
					}
				}
			}
		}
	}
	m := newJSMap()
	for _, itin := range append(direct, transfer...) {
		m.Set(itinKey(itin), itin)
	}
	out := make([]*Obj, 0, m.Len())
	for _, k := range m.Keys() {
		v, _ := m.Get(k)
		out = append(out, v.(*Obj))
	}
	return out, nil
}

// materializeCandidates hydrates cachedCandidate objects the same way
// planJourney does (walks + lazy polyline slicing) so they can be compared
// byte-for-byte against referenceBuildCandidates.
func materializeCandidates(t *testing.T, r *TransitRouter, cands []cachedCandidate, orig, dest []*stopCand, opt planOptions, origin, destination any) []*Obj {
	t.Helper()
	origByID := make(map[string]*stopCand, len(orig))
	for _, o := range orig {
		if _, ok := origByID[o.id]; !ok {
			origByID[o.id] = o
		}
	}
	destByID := make(map[string]*stopCand, len(dest))
	for _, d := range dest {
		if _, ok := destByID[d.id]; !ok {
			destByID[d.id] = d
		}
	}
	out := make([]*Obj, 0, len(cands))
	for _, cand := range cands {
		o := origByID[cand.origID]
		d := destByID[cand.destID]
		w1, err := walkTo(o, cand.first, opt, origin)
		if err != nil {
			t.Fatalf("walkTo error: %v", err)
		}
		w2, err := walkFrom(d, cand.last, opt, destination)
		if err != nil {
			t.Fatalf("walkFrom error: %v", err)
		}
		total := walkMins(w1) + cand.baseMins + walkMins(w2)
		c := cand.itin.Clone()
		legs := cand.itin.Arr("legs")
		nl := make([]any, len(legs))
		for i, l := range legs {
			leg := l.(*Obj).Clone()
			fromObj := leg.ObjAt("fromStop")
			toObj := leg.ObjAt("toStop")
			route := r.routesByKey[leg.Str("lineId")+":"+leg.Str("direction")]
			var raw [][]float64
			if route != nil {
				raw = route.coords
			}
			leg.Set("polyline", r.sliceRoutePolyline(raw, &graphStop{lat: fromObj.Num("lat"), lon: fromObj.Num("lon")}, &graphStop{lat: toObj.Num("lat"), lon: toObj.Num("lon")}))
			nl[i] = leg
		}
		c.Set("legs", nl)
		c.Set("originStop", o.obj)
		c.Set("destStop", d.obj)
		c.Set("walkToFirstStop", w1)
		if tw, ok := cand.itin.Get("transferWalk").(*Obj); ok {
			c.Set("transferWalk", tw.Clone())
		}
		c.Set("walkFromLastStop", w2)
		c.Set("totalDurationMinutes", total)
		c.Set("totalDurationMins", total)
		out = append(out, c)
	}
	return out
}

func BenchmarkBuildCandidates(b *testing.B) {
	r := newMataroTestRouter(b)
	orig, err := r.resolveStopCandidates("Hospital de Mataró")
	if err != nil || len(orig) == 0 {
		b.Fatalf("resolve origin failed: len=%d err=%v", len(orig), err)
	}
	dest, err := r.resolveStopCandidates("Estació Rodalies")
	if err != nil || len(dest) == 0 {
		b.Fatalf("resolve dest failed: len=%d err=%v", len(dest), err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cands := r.buildCandidates(orig, dest)
		if len(cands) == 0 {
			b.Fatal("buildCandidates returned 0 candidates")
		}
	}
}

func TestBuildCandidatesEquivalence(t *testing.T) {
	r := newMataroTestRouter(t)
	cases := []struct {
		name   string
		origin any
		dest   any
	}{
		{"hospital_to_rodalies", "Hospital de Mataró", "Estació Rodalies"},
		{"rodalies_to_hospital", "Estació Rodalies", "Hospital de Mataró"},
		{"gps_query", O("lat", 41.5535, "lon", 2.4325, "name", "Origin"), O("lat", 41.5345, "lon", 2.4445, "name", "Dest")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			orig, err := r.resolveStopCandidates(tc.origin)
			if err != nil || len(orig) == 0 {
				t.Fatalf("resolve origin failed: len=%d err=%v", len(orig), err)
			}
			dest, err := r.resolveStopCandidates(tc.dest)
			if err != nil || len(dest) == 0 {
				t.Fatalf("resolve dest failed: len=%d err=%v", len(dest), err)
			}
			opt := planOptions{originName: "Origin", destName: "Dest"}
			want, err := referenceBuildCandidates(r, orig, dest, opt, tc.origin, tc.dest)
			if err != nil {
				t.Fatalf("referenceBuildCandidates error: %v", err)
			}
			cands := r.buildCandidates(orig, dest)
			got := materializeCandidates(t, r, cands, orig, dest, opt, tc.origin, tc.dest)
			if len(got) != len(want) {
				t.Fatalf("candidate count mismatch: got %d, want %d", len(got), len(want))
			}
			for i := range want {
				gotJSON := string(toJSON(got[i]))
				wantJSON := string(toJSON(want[i]))
				if gotJSON != wantJSON {
					t.Fatalf("candidate %d JSON mismatch:\n got: %s\nwant: %s", i, gotJSON, wantJSON)
				}
			}
		})
	}
}

func newSyntheticTracker(routes *Obj) *MataroTracker {
	t := &MataroTracker{
		routesData:  routes,
		allStopsMap: newJSMap(),
	}
	for _, lineID := range routes.Keys() {
		dirs, _ := routes.Get(lineID).([]any)
		for _, dr := range dirs {
			route, _ := dr.(*Obj)
			if route == nil {
				continue
			}
			stops, _ := route.Get("stops").([]any)
			for _, sr := range stops {
				s, _ := sr.(*Obj)
				if s == nil {
					continue
				}
				id := jsString(s.Get("id"))
				if !t.allStopsMap.Has(id) {
					t.allStopsMap.Set(id, s)
				}
			}
		}
	}
	return t
}

func TestBuildCandidatesEdgeCases(t *testing.T) {
	// Route 1: stop 1001 ("Alpha") -> stop 1002 ("Hub Plaza") -> stop 1003 ("End1")
	// Route 2: stop 2001 ("Hub Plaza", 500m away from 1002!) -> stop 2002 ("Beta")
	// Route 3: stop 1005 ("ShortTarget") -> stop 2002 ("Beta")
	// Route 4 (shorthand transfer): stop 3001 ("Start4") -> stop 5 ("ShortSrc", id="5")
	routes := O(
		"1", []any{
			O("name", "Line 1", "stops", []any{
				O("id", "1001", "name", "Alpha", "latitude", 41.5400, "longitude", 2.4400),
				O("id", "1002", "name", "Hub Plaza", "latitude", 41.5420, "longitude", 2.4400),
				O("id", "1003", "name", "End1", "latitude", 41.5440, "longitude", 2.4400),
			}, "coords", []any{
				O("lat", 41.5400, "lon", 2.4400),
				O("lat", 41.5410, "lon", 2.4400),
				O("lat", 41.5420, "lon", 2.4400),
				O("lat", 41.5440, "lon", 2.4400),
			}),
		},
		"2", []any{
			O("name", "Line 2", "stops", []any{
				// Same name as 1002 ("Hub Plaza"), but ~550m away (> 160m maxTransferWalkMeters).
				O("id", "2001", "name", "Hub Plaza", "latitude", 41.5470, "longitude", 2.4400),
				O("id", "2002", "name", "Beta", "latitude", 41.5500, "longitude", 2.4400),
			}, "coords", []any{
				O("lat", 41.5470, "lon", 2.4400),
				O("lat", 41.5485, "lon", 2.4400),
				O("lat", 41.5500, "lon", 2.4400),
			}),
		},
		"3", []any{
			O("name", "Line 3", "stops", []any{
				// id="1005" has shorthand "5", matching stop id="5" on Line 4 even though > 160m away.
				O("id", "1005", "name", "ShortTarget", "latitude", 41.5600, "longitude", 2.4600),
				O("id", "2002", "name", "Beta", "latitude", 41.5500, "longitude", 2.4400),
			}, "coords", []any{
				O("lat", 41.5600, "lon", 2.4600),
				O("lat", 41.5500, "lon", 2.4400),
			}),
		},
		"4", []any{
			O("name", "Line 4", "stops", []any{
				O("id", "3001", "name", "Start4", "latitude", 41.5300, "longitude", 2.4300),
				O("id", "5", "name", "ShortSrc", "latitude", 41.5350, "longitude", 2.4350),
			}, "coords", []any{
				O("lat", 41.5300, "lon", 2.4300),
				O("lat", 41.5350, "lon", 2.4350),
			}),
		},
	)
	r := newTransitRouter(newSyntheticTracker(routes))

	t.Run("same_name_transfer_over_160m_and_json_key_order", func(t *testing.T) {
		orig := []*stopCand{{id: "1001", obj: O("id", "1001", "name", "Alpha")}}
		dest := []*stopCand{{id: "2002", obj: O("id", "2002", "name", "Beta")}}
		cands := r.buildCandidates(orig, dest)
		if len(cands) != 1 {
			t.Fatalf("expected 1 transfer candidate via same-name stop >160m, got %d", len(cands))
		}
		tw := cands[0].itin.ObjAt("transferWalk")
		if tw.Num("distanceMeters") <= maxTransferWalkMeters {
			t.Fatalf("expected transfer walk > %dm, got %v", maxTransferWalkMeters, tw.Num("distanceMeters"))
		}
		want, err := referenceBuildCandidates(r, orig, dest, planOptions{}, "1001", "2002")
		if err != nil {
			t.Fatalf("referenceBuildCandidates: %v", err)
		}
		got := materializeCandidates(t, r, cands, orig, dest, planOptions{}, "1001", "2002")
		if string(toJSON(got[0])) != string(toJSON(want[0])) {
			t.Fatalf("JSON mismatch:\n got: %s\nwant: %s", toJSON(got[0]), toJSON(want[0]))
		}
		// Verify leg JSON key order keeps "polyline" between "intermediateStops" and "stopsCount".
		legKeys := got[0].Arr("legs")[0].(*Obj).Keys()
		wantLegKeys := []string{
			"lineId", "lineCode", "lineColor", "color",
			"direction", "destination",
			"fromStop", "toStop", "intermediateStops",
			"polyline",
			"stopsCount", "stopCount",
			"durationMinutes", "durationMins", "travelTimeMins",
		}
		if !reflect.DeepEqual(legKeys, wantLegKeys) {
			t.Fatalf("leg key order mismatch:\n got: %v\nwant: %v", legKeys, wantLegKeys)
		}
	})

	t.Run("shorthand_stop_id_and_transfer", func(t *testing.T) {
		// Lookup by shorthand "1" matches "1001" on Line 1.
		origShort := []*stopCand{{id: "1", obj: O("id", "1", "name", "Alpha")}}
		destShort := []*stopCand{{id: "3", obj: O("id", "3", "name", "End1")}}
		cands := r.buildCandidates(origShort, destShort)
		if len(cands) != 1 || cands[0].itin.Str("type") != "direct" {
			t.Fatalf("expected 1 direct candidate via shorthand IDs, got %d", len(cands))
		}
		// Shorthand transfer: Line 4 stop id="5" -> Line 3 stop id="1005" (sh="5") with dist=0.
		orig4 := []*stopCand{{id: "3001", obj: O("id", "3001", "name", "Start4")}}
		dest2 := []*stopCand{{id: "2002", obj: O("id", "2002", "name", "Beta")}}
		tcands := r.buildCandidates(orig4, dest2)
		if len(tcands) != 1 || tcands[0].itin.Str("type") != "transfer" {
			t.Fatalf("expected 1 transfer via shorthand match, got %d", len(tcands))
		}
		if d := tcands[0].itin.ObjAt("transferWalk").Num("distanceMeters"); d != 0 {
			t.Fatalf("expected distanceMeters=0 for shorthand stop match, got %v", d)
		}
	})
}

func TestLazyPolylineSlicing(t *testing.T) {
	r := newMataroTestRouter(t)
	w := &World{name: "test"}
	w.mu.Lock()
	defer w.mu.Unlock()

	orig, err := r.resolveStopCandidates("Hospital de Mataró")
	if err != nil || len(orig) == 0 {
		t.Fatalf("resolve origin: %v", err)
	}
	dest, err := r.resolveStopCandidates("Estació Rodalies")
	if err != nil || len(dest) == 0 {
		t.Fatalf("resolve dest: %v", err)
	}

	// 1. buildCandidates leaves every leg's polyline as nil while keeping the key slot.
	cands := r.buildCandidates(orig, dest)
	if len(cands) == 0 {
		t.Fatal("expected candidates")
	}
	for _, cand := range cands {
		for _, lr := range cand.itin.Arr("legs") {
			leg := lr.(*Obj)
			if !leg.Has("polyline") {
				t.Fatal("expected leg to preserve polyline key slot")
			}
			if leg.Get("polyline") != nil {
				t.Fatalf("expected nil polyline before selection, got %T", leg.Get("polyline"))
			}
		}
	}

	// 2. planJourney populates polylines on selected itineraries and keeps cache legs nil.
	plan, err := r.planJourney(w, "Hospital de Mataró", "Estació Rodalies", planOptions{
		departureDate: "2026-10-15",
		departureTime: "10:00",
	})
	if err != nil {
		t.Fatalf("planJourney error: %v", err)
	}
	itins := plan.Arr("itineraries")
	if len(itins) == 0 {
		t.Fatal("expected at least 1 selected itinerary")
	}
	for _, ir := range itins {
		itin := ir.(*Obj)
		for _, lr := range itin.Arr("legs") {
			leg := lr.(*Obj)
			pl := leg.Get("polyline")
			if pl == nil {
				t.Fatal("expected selected leg polyline to be sliced")
			}
			switch pl.(type) {
			case *routeSlice, [][]float64:
			default:
				t.Fatalf("unexpected polyline type %T", pl)
			}
			if leg.Num("distanceMeters") <= 0 {
				t.Fatalf("expected positive leg distanceMeters, got %v", leg.Num("distanceMeters"))
			}
			// Ensure "polyline" key stays between "intermediateStops" and "stopsCount".
			keys := leg.Keys()
			interIdx, polyIdx, stopsIdx := -1, -1, -1
			for i, k := range keys {
				switch k {
				case "intermediateStops":
					interIdx = i
				case "polyline":
					polyIdx = i
				case "stopsCount":
					stopsIdx = i
				}
			}
			if !(interIdx >= 0 && polyIdx == interIdx+1 && stopsIdx == polyIdx+1) {
				t.Fatalf("polyline key order shifted: %v", keys)
			}
		}
		if !strings.HasPrefix(itin.Str("co2Formatted"), "~") {
			t.Fatalf("expected co2Formatted to be populated, got %q", itin.Str("co2Formatted"))
		}
	}

	// Verify cached entries were not mutated by selection-time polyline slicing.
	key := candidateCacheKey(orig, dest)
	rawCached, ok := r.candidateCache.Get(key)
	if !ok {
		t.Fatal("expected candidates in cache")
	}
	for _, cand := range rawCached.([]cachedCandidate) {
		for _, lr := range cand.itin.Arr("legs") {
			if lr.(*Obj).Get("polyline") != nil {
				t.Fatal("cached candidate leg polyline should remain nil")
			}
		}
	}
}

func TestCandidateCacheGPSDrift(t *testing.T) {
	r := newMataroTestRouter(t)
	w := &World{name: "test"}
	w.mu.Lock()
	defer w.mu.Unlock()

	// Two GPS origin points ~12m apart near Hospital de Mataró resolving to the same stop IDs.
	o1 := O("lat", 41.55350, "lon", 2.43250, "name", "Punt A")
	o2 := O("lat", 41.55360, "lon", 2.43255, "name", "Punt B")
	d1 := O("lat", 41.53450, "lon", 2.44450, "name", "Dest A")
	d2 := O("lat", 41.53455, "lon", 2.44455, "name", "Dest B")

	orig1, err := r.resolveStopCandidates(o1)
	if err != nil || len(orig1) == 0 {
		t.Fatalf("resolve o1: %v", err)
	}
	orig2, err := r.resolveStopCandidates(o2)
	if err != nil || len(orig2) == 0 {
		t.Fatalf("resolve o2: %v", err)
	}
	dest1, err := r.resolveStopCandidates(d1)
	if err != nil || len(dest1) == 0 {
		t.Fatalf("resolve d1: %v", err)
	}
	dest2, err := r.resolveStopCandidates(d2)
	if err != nil || len(dest2) == 0 {
		t.Fatalf("resolve d2: %v", err)
	}
	if candidateCacheKey(orig1, dest1) != candidateCacheKey(orig2, dest2) {
		t.Fatalf("test fixture coordinates resolved to different stop IDs: %q vs %q",
			candidateCacheKey(orig1, dest1), candidateCacheKey(orig2, dest2))
	}

	opt1 := planOptions{originName: "Punt A", destName: "Dest A", departureDate: "2026-10-15", departureTime: "10:00"}
	plan1, err := r.planJourney(w, o1, d1, opt1)
	if err != nil {
		t.Fatalf("plan1 error: %v", err)
	}
	if r.candidateCache.Len() != 1 {
		t.Fatalf("expected 1 cache entry after first call, got %d", r.candidateCache.Len())
	}

	opt2 := planOptions{originName: "Punt B", destName: "Dest B", departureDate: "2026-10-15", departureTime: "10:00"}
	plan2, err := r.planJourney(w, o2, d2, opt2)
	if err != nil {
		t.Fatalf("plan2 error: %v", err)
	}
	if r.candidateCache.Len() != 1 {
		t.Fatalf("expected cache hit (still 1 entry) under GPS drift, got %d", r.candidateCache.Len())
	}

	itins1 := plan1.Arr("itineraries")
	itins2 := plan2.Arr("itineraries")
	if len(itins1) == 0 || len(itins2) == 0 {
		t.Fatalf("expected itineraries for both plans: len1=%d len2=%d", len(itins1), len(itins2))
	}
	it1 := itins1[0].(*Obj)
	it2 := itins2[0].(*Obj)

	// Verify fresh walking metadata and origin/dest pointCoord on the cache hit.
	pc1 := it1.ObjAt("originStop").ObjAt("pointCoord")
	pc2 := it2.ObjAt("originStop").ObjAt("pointCoord")
	if pc1.Num("lat") == pc2.Num("lat") && pc1.Num("lon") == pc2.Num("lon") {
		t.Fatalf("expected updated originStop.pointCoord on cache hit, both were (%v, %v)", pc1.Num("lat"), pc1.Num("lon"))
	}
	if pc2.Num("lat") != 41.55360 || pc2.Num("lon") != 2.43255 {
		t.Fatalf("unexpected originStop.pointCoord on cache hit: (%v, %v)", pc2.Num("lat"), pc2.Num("lon"))
	}
	if w1 := it1.ObjAt("walkToFirstStop"); w1 != nil {
		w2 := it2.ObjAt("walkToFirstStop")
		if w2 == nil {
			t.Fatal("expected walkToFirstStop on plan2")
		}
		if w1.Str("fromName") != "Punt A" || w2.Str("fromName") != "Punt B" {
			t.Fatalf("expected fresh walkToFirstStop.fromName: got %q and %q", w1.Str("fromName"), w2.Str("fromName"))
		}
	}

	// Verify trimStrict error still fires on cache hit when pointName/originName is non-string.
	badOrigin := O("lat", 41.55360, "lon", 2.43255, "name", 12345.0)
	if _, err := r.planJourney(w, badOrigin, d2, opt2); err == nil {
		t.Fatal("expected trimStrict error on cache hit with non-string origin name")
	}
}

func TestBuildGraphRebuildClearsCacheAndIndexes(t *testing.T) {
	routes := O(
		"1", []any{
			O("name", "Line 1", "stops", []any{
				O("id", "1001", "name", "A", "latitude", 41.5400, "longitude", 2.4400),
				O("id", "1002", "name", "B", "latitude", 41.5410, "longitude", 2.4400),
			}),
		},
	)
	trk := newSyntheticTracker(routes)
	r := newTransitRouter(trk)
	r.candidateCache.Set("dummy", []cachedCandidate{})
	if r.candidateCache.Len() != 1 {
		t.Fatal("expected dummy cache entry")
	}

	// Replace routesData with a new route and rebuild graph.
	trk.routesData = O(
		"9", []any{
			O("name", "Line 9", "stops", []any{
				O("id", "9001", "name", "X", "latitude", 41.5500, "longitude", 2.4500),
				O("id", "9002", "name", "Y", "latitude", 41.5510, "longitude", 2.4500),
			}),
		},
	)
	r.buildGraph()

	if r.candidateCache.Len() != 0 {
		t.Fatalf("expected candidateCache cleared on rebuild, got %d", r.candidateCache.Len())
	}
	if _, ok := r.routesByKey["1:0"]; ok {
		t.Fatal("expected old route 1:0 removed from routesByKey")
	}
	gr := r.routesByKey["9:0"]
	if gr == nil {
		t.Fatal("expected new route 9:0 in routesByKey")
	}
	if gr.indexOf("9002") != 1 || gr.indexOf("1001") != -1 {
		t.Fatalf("unexpected stopIdx after rebuild: 9002=%d 1001=%d", gr.indexOf("9002"), gr.indexOf("1001"))
	}
	if len(r.transfers) != 1 || len(r.transfers[0]) != 2 {
		t.Fatalf("unexpected transfers shape after rebuild: len=%d", len(r.transfers))
	}
}

func TestRequestedInstantDST(t *testing.T) {
	baseNow := float64(time.Date(2026, 3, 28, 12, 0, 0, 0, time.UTC).UnixMilli())

	cases := []struct {
		name    string
		depDate any
		depTime any
		wantUTC time.Time
		wantErr string
	}{
		{
			name:    "empty date and time returns now",
			depDate: "",
			depTime: "",
			wantUTC: time.Date(2026, 3, 28, 12, 0, 0, 0, time.UTC),
		},
		{
			name:    "spring-forward nonexistent 02:30 rejected",
			depDate: "2026-03-29",
			depTime: "02:30",
			wantErr: "Data o hora inexistent a Europe/Madrid",
		},
		{
			name:    "spring-forward before gap 01:30 CET",
			depDate: "2026-03-29",
			depTime: "01:30",
			wantUTC: time.Date(2026, 3, 29, 0, 30, 0, 0, time.UTC),
		},
		{
			name:    "spring-forward after gap 03:30 CEST",
			depDate: "2026-03-29",
			depTime: "03:30",
			wantUTC: time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC),
		},
		{
			name:    "fall-back ambiguous 02:30 picks first CEST instant",
			depDate: "2026-10-25",
			depTime: "02:30",
			wantUTC: time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC),
		},
		{
			name:    "fall-back before overlap 01:30 CEST",
			depDate: "2026-10-25",
			depTime: "01:30",
			wantUTC: time.Date(2026, 10, 24, 23, 30, 0, 0, time.UTC),
		},
		{
			name:    "fall-back after overlap 03:30 CET",
			depDate: "2026-10-25",
			depTime: "03:30",
			wantUTC: time.Date(2026, 10, 25, 2, 30, 0, 0, time.UTC),
		},
		{
			name:    "invalid format rejected",
			depDate: "2026/03/29",
			depTime: "02:30",
			wantErr: "Data o hora no vàlida",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := requestedInstant(tc.depDate, tc.depTime, baseNow)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error %q, got nil (instant=%v)", tc.wantErr, got)
				}
				if err.Error() != tc.wantErr {
					t.Fatalf("error = %q, want %q", err.Error(), tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if want := float64(tc.wantUTC.UnixMilli()); got != want {
				t.Errorf("requestedInstant(%v, %v) = %.0f (%s), want %.0f (%s)",
					tc.depDate, tc.depTime,
					got, time.UnixMilli(int64(got)).UTC().Format(time.RFC3339),
					want, tc.wantUTC.Format(time.RFC3339))
			}
		})
	}
}

func TestEvaluateJourneysDST(t *testing.T) {
	mkStops := func(aID, aName, bID, bName string) []*SchedStop {
		return []*SchedStop{
			{ID: aID, Name: aName, Lat: 41.5000, Lon: 2.4000},
			{ID: bID, Name: bName, Lat: 41.5100, Lon: 2.4100},
		}
	}
	dayTrip := func(h1, m1, s1, h2, m2, s2 int) tripRow {
		return tripRow{S: []float64{
			float64(h1*3600 + m1*60 + s1),
			float64(h2*3600 + m2*60 + s2),
		}}
	}

	cases := []struct {
		name            string
		depDate         string
		depTime         string
		clockUTC        time.Time
		lines           map[string]*SchedLine
		fromID          string
		toID            string
		wantFeasible    bool
		wantBoardAtUTC  time.Time
		wantDepTime     string
		wantWaitMinutes float64
	}{
		{
			name:     "spring_forward_trips_skips_nonexistent_0230",
			depDate:  "2026-03-29",
			depTime:  "01:15",
			clockUTC: time.Date(2026, 3, 28, 12, 0, 0, 0, time.UTC),
			lines: map[string]*SchedLine{
				"1": {
					LineID: "1", Code: "L1", DirKeys: []string{"0"},
					Directions: map[string]*SchedDirection{
						"0": {
							DirID: "D1", PathID: "P1", Direction: "0", DirectionName: "Stop B",
							Stops:       mkStops("9101", "Stop A", "9102", "Stop B"),
							HasDayTrips: true,
							DayTrips: map[string][]tripRow{
								"sunday": {
									dayTrip(2, 30, 0, 2, 40, 0),
									dayTrip(3, 15, 0, 3, 25, 0),
								},
							},
						},
					},
				},
			},
			fromID:          "9101",
			toID:            "9102",
			wantFeasible:    true,
			wantBoardAtUTC:  time.Date(2026, 3, 29, 1, 15, 0, 0, time.UTC),
			wantDepTime:     "03:15",
			wantWaitMinutes: 60,
		},
		{
			name:     "spring_forward_trips_only_nonexistent_0230_infeasible",
			depDate:  "2026-03-29",
			depTime:  "01:15",
			clockUTC: time.Date(2026, 3, 28, 12, 0, 0, 0, time.UTC),
			lines: map[string]*SchedLine{
				"1": {
					LineID: "1", Code: "L1", DirKeys: []string{"0"},
					Directions: map[string]*SchedDirection{
						"0": {
							DirID: "D1", PathID: "P1", Direction: "0", DirectionName: "Stop B",
							Stops:       mkStops("9101", "Stop A", "9102", "Stop B"),
							HasDayTrips: true,
							DayTrips: map[string][]tripRow{
								"sunday": {
									dayTrip(2, 30, 0, 2, 40, 0),
								},
							},
						},
					},
				},
			},
			fromID:       "9101",
			toID:         "9102",
			wantFeasible: false,
		},
		{
			name:     "spring_forward_departures_skips_nonexistent_0230",
			depDate:  "2026-03-29",
			depTime:  "01:15",
			clockUTC: time.Date(2026, 3, 28, 12, 0, 0, 0, time.UTC),
			lines: map[string]*SchedLine{
				"1": {
					LineID: "1", Code: "L1", DirKeys: []string{"0"},
					Directions: map[string]*SchedDirection{
						"0": {
							DirID: "D1", PathID: "P1", Direction: "0", DirectionName: "Stop B",
							Stops:            mkStops("9101", "Stop A", "9102", "Stop B"),
							HasStopTravelMap: true,
							StopTravelSecMap: O("9101", 120.0, "9102", 720.0),
							Schedules: map[string][]string{
								"sunday": {"02:30", "03:15"},
							},
						},
					},
				},
			},
			fromID:          "9101",
			toID:            "9102",
			wantFeasible:    true,
			wantBoardAtUTC:  time.Date(2026, 3, 29, 1, 17, 0, 0, time.UTC),
			wantDepTime:     "03:17",
			wantWaitMinutes: 62,
		},
		{
			name:     "spring_forward_post_midnight_overflow_skips_nonexistent_2630",
			depDate:  "2026-03-29",
			depTime:  "01:15",
			clockUTC: time.Date(2026, 3, 28, 12, 0, 0, 0, time.UTC),
			lines: map[string]*SchedLine{
				"1": {
					LineID: "1", Code: "L1", DirKeys: []string{"0"},
					Directions: map[string]*SchedDirection{
						"0": {
							DirID: "D1", PathID: "P1", Direction: "0", DirectionName: "Stop B",
							Stops:       mkStops("9101", "Stop A", "9102", "Stop B"),
							HasDayTrips: true,
							DayTrips: map[string][]tripRow{
								"saturday": {dayTrip(26, 30, 0, 26, 40, 0)},
								"sunday":   {dayTrip(3, 15, 0, 3, 25, 0)},
							},
						},
					},
				},
			},
			fromID:          "9101",
			toID:            "9102",
			wantFeasible:    true,
			wantBoardAtUTC:  time.Date(2026, 3, 29, 1, 15, 0, 0, time.UTC),
			wantDepTime:     "03:15",
			wantWaitMinutes: 60,
		},
		{
			name:     "fall_back_trips_disambiguates_0215_to_first_cest",
			depDate:  "2026-10-25",
			depTime:  "02:00",
			clockUTC: time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC),
			lines: map[string]*SchedLine{
				"1": {
					LineID: "1", Code: "L1", DirKeys: []string{"0"},
					Directions: map[string]*SchedDirection{
						"0": {
							DirID: "D1", PathID: "P1", Direction: "0", DirectionName: "Stop B",
							Stops:       mkStops("9101", "Stop A", "9102", "Stop B"),
							HasDayTrips: true,
							DayTrips: map[string][]tripRow{
								"sunday": {dayTrip(2, 15, 0, 2, 25, 0)},
							},
						},
					},
				},
			},
			fromID:          "9101",
			toID:            "9102",
			wantFeasible:    true,
			wantBoardAtUTC:  time.Date(2026, 10, 25, 0, 15, 0, 0, time.UTC),
			wantDepTime:     "02:15",
			wantWaitMinutes: 15,
		},
		{
			name:     "fall_back_departures_disambiguates_0215_to_first_cest_with_offset",
			depDate:  "2026-10-25",
			depTime:  "02:00",
			clockUTC: time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC),
			lines: map[string]*SchedLine{
				"1": {
					LineID: "1", Code: "L1", DirKeys: []string{"0"},
					Directions: map[string]*SchedDirection{
						"0": {
							DirID: "D1", PathID: "P1", Direction: "0", DirectionName: "Stop B",
							Stops:            mkStops("9101", "Stop A", "9102", "Stop B"),
							HasStopTravelMap: true,
							StopTravelSecMap: O("9101", 300.0, "9102", 900.0),
							Schedules: map[string][]string{
								"sunday": {"02:15"},
							},
						},
					},
				},
			},
			fromID:          "9101",
			toID:            "9102",
			wantFeasible:    true,
			wantBoardAtUTC:  time.Date(2026, 10, 25, 0, 20, 0, 0, time.UTC),
			wantDepTime:     "02:20",
			wantWaitMinutes: 20,
		},
		{
			name:     "fall_back_departures_additive_offset_across_transition",
			depDate:  "2026-10-25",
			depTime:  "02:50",
			clockUTC: time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC),
			lines: map[string]*SchedLine{
				"1": {
					LineID: "1", Code: "L1", DirKeys: []string{"0"},
					Directions: map[string]*SchedDirection{
						"0": {
							DirID: "D1", PathID: "P1", Direction: "0", DirectionName: "Stop B",
							Stops:            mkStops("9101", "Stop A", "9102", "Stop B"),
							HasStopTravelMap: true,
							StopTravelSecMap: O("9101", 600.0, "9102", 1200.0),
							Schedules: map[string][]string{
								"sunday": {"02:55"},
							},
						},
					},
				},
			},
			fromID:          "9101",
			toID:            "9102",
			wantFeasible:    true,
			wantBoardAtUTC:  time.Date(2026, 10, 25, 1, 5, 0, 0, time.UTC),
			wantDepTime:     "02:05",
			wantWaitMinutes: 15,
		},
		{
			name:     "fall_back_post_midnight_overflow_disambiguates_2615_to_first_cest",
			depDate:  "2026-10-25",
			depTime:  "02:00",
			clockUTC: time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC),
			lines: map[string]*SchedLine{
				"1": {
					LineID: "1", Code: "L1", DirKeys: []string{"0"},
					Directions: map[string]*SchedDirection{
						"0": {
							DirID: "D1", PathID: "P1", Direction: "0", DirectionName: "Stop B",
							Stops:       mkStops("9101", "Stop A", "9102", "Stop B"),
							HasDayTrips: true,
							DayTrips: map[string][]tripRow{
								"saturday": {dayTrip(26, 15, 0, 26, 25, 0)},
							},
						},
					},
				},
			},
			fromID:          "9101",
			toID:            "9102",
			wantFeasible:    true,
			wantBoardAtUTC:  time.Date(2026, 10, 25, 0, 15, 0, 0, time.UTC),
			wantDepTime:     "02:15",
			wantWaitMinutes: 15,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			freezeTestClock(t, tc.clockUTC.UnixMilli())
			withSyntheticScheduleGrid(t, tc.lines)
			resetWalkRouter(t, "")

			leg := makeTestLeg("1", "0", tc.fromID, "Stop A", tc.toID, "Stop B", 10)
			cand := makeTestDirectCandidate(leg, 0, 0)

			got, err := evaluateJourneys(nil, []*Obj{cand}, nil, planOptions{
				departureDate: tc.depDate,
				departureTime: tc.depTime,
				preference:    "fastest",
			})
			if err != nil {
				t.Fatalf("evaluateJourneys returned error: %v", err)
			}
			if !tc.wantFeasible {
				if len(got) != 0 {
					t.Fatalf("expected 0 feasible itineraries, got %d (boardAt=%q)", len(got), got[0].Arr("legs")[0].(*Obj).Str("boardAt"))
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("expected 1 feasible itinerary, got %d", len(got))
			}
			legs := got[0].Arr("legs")
			if len(legs) != 1 {
				t.Fatalf("expected 1 leg, got %d", len(legs))
			}
			gotLeg := legs[0].(*Obj)
			wantBoardAt := isoString(tc.wantBoardAtUTC.UnixMilli())
			if boardAt := gotLeg.Str("boardAt"); boardAt != wantBoardAt {
				t.Errorf("boardAt = %q, want %q", boardAt, wantBoardAt)
			}
			if depTime := gotLeg.Str("departureTime"); depTime != tc.wantDepTime {
				t.Errorf("departureTime = %q, want %q", depTime, tc.wantDepTime)
			}
			if waitMins := jsNumber(gotLeg.Get("waitMinutes")); waitMins != tc.wantWaitMinutes {
				t.Errorf("waitMinutes = %v, want %v", waitMins, tc.wantWaitMinutes)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Offline table-driven planner unit tests
// ---------------------------------------------------------------------------

// freezeTestClock freezes package-level nowMs() at epochMs and restores the
// original clock state on t.Cleanup so tests never depend on wall-clock time.
func freezeTestClock(t testing.TB, epochMs int64) {
	t.Helper()
	_ = nowMs() // ensure clockOnce has completed before mutating clock vars
	origFaked := clockFaked
	origBase := clockBase
	origStart := clockStart
	origRate := clockRate

	clockFaked = true
	clockBase = epochMs
	clockStart = time.Now()
	clockRate = 0

	t.Cleanup(func() {
		clockFaked = origFaked
		clockBase = origBase
		clockStart = origStart
		clockRate = origRate
	})
}

// withSyntheticScheduleGrid installs an isolated synthetic schedule grid for
// both winter and summer seasons and restores the previous globals on cleanup.
func withSyntheticScheduleGrid(t testing.TB, lines map[string]*SchedLine) {
	t.Helper()
	scheduleMu.Lock()
	prevSeasonGrids := seasonGrids
	prevLegacyGrid := legacyGrid
	prevActiveCache := activeCache

	grid := &schedGrid{lines: lines, meta: O()}
	seasonGrids = map[string]*schedGrid{"winter": grid, "summer": grid}
	legacyGrid = grid
	activeCache = nil
	scheduleMu.Unlock()

	t.Cleanup(func() {
		scheduleMu.Lock()
		seasonGrids = prevSeasonGrids
		legacyGrid = prevLegacyGrid
		activeCache = prevActiveCache
		scheduleMu.Unlock()
	})
}

// withSyntheticSeasonalScheduleGrids installs distinct winter and summer
// synthetic schedule grids and restores the previous globals on cleanup.
func withSyntheticSeasonalScheduleGrids(t testing.TB, winterLines, summerLines map[string]*SchedLine) {
	t.Helper()
	scheduleMu.Lock()
	prevSeasonGrids := seasonGrids
	prevLegacyGrid := legacyGrid
	prevActiveCache := activeCache

	winterGrid := &schedGrid{lines: winterLines, meta: O("season", "winter")}
	summerGrid := &schedGrid{lines: summerLines, meta: O("season", "summer")}
	seasonGrids = map[string]*schedGrid{"winter": winterGrid, "summer": summerGrid}
	legacyGrid = winterGrid
	activeCache = nil
	scheduleMu.Unlock()

	t.Cleanup(func() {
		scheduleMu.Lock()
		seasonGrids = prevSeasonGrids
		legacyGrid = prevLegacyGrid
		activeCache = prevActiveCache
		scheduleMu.Unlock()
	})
}

func makeTestSelectionItin(transfers float64, lineIDs ...string) *Obj {
	legs := make([]any, len(lineIDs))
	for i, id := range lineIDs {
		legs[i] = O("lineId", id)
	}
	typ := "direct"
	if transfers > 0 {
		typ = "transfer"
	}
	return O("type", typ, "transfersCount", transfers, "legs", legs)
}

func makeTestWalkObj(distanceMeters, durationSeconds float64) *Obj {
	if durationSeconds <= 0 && distanceMeters <= 0 {
		return nil
	}
	return O(
		"distanceMeters", distanceMeters,
		"durationSeconds", durationSeconds,
		"walkingMinutes", math.Ceil(durationSeconds/60),
	)
}

func makeTestLeg(lineID, direction, fromID, fromName, toID, toName string, fallbackMins float64) *Obj {
	fromStop := O("id", fromID, "name", fromName, "lat", 41.5000, "lon", 2.4000)
	toStop := O("id", toID, "name", toName, "lat", 41.5100, "lon", 2.4100)
	return O(
		"lineId", lineID,
		"lineCode", "L"+lineID,
		"direction", direction,
		"fromStop", fromStop,
		"toStop", toStop,
		"stopsCount", 2.0,
		"durationMinutes", fallbackMins,
		"durationMins", fallbackMins,
		"travelTimeMins", fallbackMins,
	)
}

func makeTestDirectCandidate(leg *Obj, walkToFirstSec, walkFromLastSec float64) *Obj {
	return O(
		"type", "direct",
		"transfersCount", 0.0,
		"stopsCount", 2.0,
		"stopCount", 2.0,
		"rideMinutes", leg.Num("durationMinutes"),
		"totalDurationMinutes", leg.Num("durationMinutes"),
		"totalDurationMins", leg.Num("durationMinutes"),
		"originStop", leg.ObjAt("fromStop"),
		"destStop", leg.ObjAt("toStop"),
		"walkToFirstStop", makeTestWalkObj(walkToFirstSec, walkToFirstSec),
		"walkFromLastStop", makeTestWalkObj(walkFromLastSec, walkFromLastSec),
		"legs", []any{leg},
	)
}

func makeTestTransferCandidate(leg1, leg2 *Obj, walkToFirstSec, transferWalkSec, walkFromLastSec float64) *Obj {
	return O(
		"type", "transfer",
		"transfersCount", 1.0,
		"stopsCount", 4.0,
		"stopCount", 4.0,
		"rideMinutes", leg1.Num("durationMinutes")+leg2.Num("durationMinutes"),
		"totalDurationMinutes", leg1.Num("durationMinutes")+leg2.Num("durationMinutes"),
		"totalDurationMins", leg1.Num("durationMinutes")+leg2.Num("durationMinutes"),
		"originStop", leg1.ObjAt("fromStop"),
		"destStop", leg2.ObjAt("toStop"),
		"transferStop", leg1.ObjAt("toStop"),
		"walkToFirstStop", makeTestWalkObj(walkToFirstSec, walkToFirstSec),
		"transferWalk", makeTestWalkObj(transferWalkSec, transferWalkSec),
		"walkFromLastStop", makeTestWalkObj(walkFromLastSec, walkFromLastSec),
		"legs", []any{leg1, leg2},
	)
}

func seedCachedStopBoard(trk *MataroTracker, stopID, lineID, direction string, nowAt int64, departures []any) {
	sID := trk.normalizeStopId(stopID)
	cleanLineID := trk.normalizeLineId(lineID)
	dirKeyArg := jsString(or(direction, "0"))
	cacheKey := sID + "_" + cleanLineID + "_" + dirKeyArg + "_10_"
	trk.stopDeparturesMemoryCache.Set(cacheKey, &stopDepCacheEntry{
		timestamp: float64(nowAt),
		data:      O("departures", departures),
	})
}

func TestRequestedInstant(t *testing.T) {
	// 2026-10-15 10:35:00 Europe/Madrid (CEST = UTC+2 -> 08:35:00Z)
	fixedNow := float64(time.Date(2026, 10, 15, 8, 35, 0, 0, time.UTC).UnixMilli())

	cases := []struct {
		name    string
		depDate any
		depTime any
		wantMs  float64
		wantErr string
	}{
		{
			name:    "both_omitted_returns_now",
			depDate: "",
			depTime: "",
			wantMs:  fixedNow,
		},
		{
			name:    "date_omitted_defaults_to_now_madrid_date",
			depDate: "",
			depTime: "14:20",
			wantMs:  float64(time.Date(2026, 10, 15, 12, 20, 0, 0, time.UTC).UnixMilli()),
		},
		{
			name:    "time_omitted_defaults_to_now_madrid_clock",
			depDate: "2026-10-16",
			depTime: "",
			wantMs:  float64(time.Date(2026, 10, 16, 8, 35, 0, 0, time.UTC).UnixMilli()),
		},
		{
			name:    "explicit_normal_date_and_time",
			depDate: "2026-10-15",
			depTime: "09:15",
			wantMs:  float64(time.Date(2026, 10, 15, 7, 15, 0, 0, time.UTC).UnixMilli()),
		},
		{
			name:    "invalid_date_format",
			depDate: "15/10/2026",
			depTime: "10:00",
			wantErr: "Data o hora no vàlida",
		},
		{
			name:    "invalid_time_format",
			depDate: "2026-10-15",
			depTime: "25:99",
			wantErr: "Data o hora no vàlida",
		},
		{
			name:    "non_string_date_matching_regex",
			depDate: []string{"2026-10-15"},
			depTime: "10:00",
			wantErr: "date.split is not a function",
		},
		{
			name:    "non_string_time_matching_regex",
			depDate: "2026-10-15",
			depTime: []string{"10:00"},
			wantErr: "clock.split is not a function",
		},
		{
			name:    "madrid_dst_spring_forward_nonexistent_hour",
			depDate: "2026-03-29",
			depTime: "02:30",
			wantErr: "Data o hora inexistent a Europe/Madrid",
		},
		{
			name:    "madrid_dst_fall_back_picks_earlier_cest_instant",
			depDate: "2026-10-25",
			depTime: "02:30",
			// 2026-10-25 02:30 CEST (UTC+2) is 00:30Z; CET (UTC+1) would be 01:30Z.
			wantMs: float64(time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC).UnixMilli()),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := requestedInstant(tc.depDate, tc.depTime, fixedNow)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error %q, got nil (ms=%v)", tc.wantErr, got)
				}
				if err.Error() != tc.wantErr {
					t.Fatalf("error mismatch: got %q, want %q", err.Error(), tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.wantMs {
				t.Fatalf("instant mismatch: got %v (%s), want %v (%s)",
					got, isoString(int64(got)), tc.wantMs, isoString(int64(tc.wantMs)))
			}
		})
	}
}

func TestShortlistCandidates(t *testing.T) {
	cases := []struct {
		name     string
		sorted   []*Obj
		limit    int
		wantSigs []string
	}{
		{
			name:     "empty_input_returns_nil",
			sorted:   nil,
			limit:    8,
			wantSigs: nil,
		},
		{
			name:     "zero_limit_returns_nil",
			sorted:   []*Obj{makeTestSelectionItin(0, "1")},
			limit:    0,
			wantSigs: nil,
		},
		{
			name: "skips_duplicate_signatures_and_honors_limit",
			sorted: []*Obj{
				makeTestSelectionItin(0, "1"),
				makeTestSelectionItin(0, "1"),
				makeTestSelectionItin(1, "1", "2"),
				makeTestSelectionItin(1, "1", "2"),
				makeTestSelectionItin(0, "3"),
			},
			limit:    2,
			wantSigs: []string{"1", "1->2"},
		},
		{
			name: "no_direct_in_top_limit_preserves_up_to_two_distinct_directs",
			sorted: []*Obj{
				makeTestSelectionItin(1, "1", "2"),
				makeTestSelectionItin(1, "2", "3"),
				makeTestSelectionItin(1, "3", "4"),
				makeTestSelectionItin(0, "5"),
				makeTestSelectionItin(0, "5"), // duplicate direct sig skipped in fallback
				makeTestSelectionItin(0, "6"),
				makeTestSelectionItin(0, "7"), // 3rd distinct direct capped at 2
			},
			limit:    2,
			wantSigs: []string{"1->2", "2->3", "5", "6"},
		},
		{
			name: "direct_already_in_top_limit_does_not_trigger_fallback",
			sorted: []*Obj{
				makeTestSelectionItin(1, "1", "2"),
				makeTestSelectionItin(0, "3"),
				makeTestSelectionItin(0, "4"),
			},
			limit:    2,
			wantSigs: []string{"1->2", "3"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := shortlistCandidates(tc.sorted, tc.limit)
			if tc.wantSigs == nil {
				if got != nil {
					t.Fatalf("expected nil, got %d items", len(got))
				}
				return
			}
			gotSigs := make([]string, len(got))
			for i, it := range got {
				gotSigs[i] = itineraryLineSignature(it)
			}
			if !reflect.DeepEqual(gotSigs, tc.wantSigs) {
				t.Fatalf("shortlist signatures mismatch: got %v, want %v", gotSigs, tc.wantSigs)
			}
		})
	}
}

func TestSelectFinalItineraries(t *testing.T) {
	cases := []struct {
		name     string
		sorted   []*Obj
		wantSigs []string
	}{
		{
			name: "skips_duplicate_signatures_and_caps_at_four",
			sorted: []*Obj{
				makeTestSelectionItin(0, "1"),
				makeTestSelectionItin(0, "1"),
				makeTestSelectionItin(0, "2"),
				makeTestSelectionItin(0, "3"),
				makeTestSelectionItin(0, "4"),
				makeTestSelectionItin(0, "5"),
			},
			wantSigs: []string{"1", "2", "3", "4"},
		},
		{
			name: "no_direct_seen_caps_transfers_at_two_until_direct_arrives",
			sorted: []*Obj{
				makeTestSelectionItin(1, "1", "2"),
				makeTestSelectionItin(1, "2", "3"),
				makeTestSelectionItin(1, "3", "4"), // skipped: !sawDirect && len(selected) >= 2
				makeTestSelectionItin(0, "5"),      // accepted: sets sawDirect=true (len=3)
				makeTestSelectionItin(1, "4", "5"), // skipped: sawTransfer && len(selected) >= 3
				makeTestSelectionItin(0, "6"),      // accepted: fills 4th slot
			},
			wantSigs: []string{"1->2", "2->3", "5", "6"},
		},
		{
			name: "saw_transfer_caps_additional_transfers_at_three_selected",
			sorted: []*Obj{
				makeTestSelectionItin(0, "1"),
				makeTestSelectionItin(1, "1", "2"),
				makeTestSelectionItin(0, "3"),
				makeTestSelectionItin(1, "3", "4"), // skipped: sawTransfer && len(selected) >= 3
				makeTestSelectionItin(0, "4"),      // accepted: fills 4th slot
			},
			wantSigs: []string{"1", "1->2", "3", "4"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := selectFinalItineraries(tc.sorted)
			gotSigs := make([]string, len(got))
			for i, it := range got {
				gotSigs[i] = itineraryLineSignature(it)
			}
			if !reflect.DeepEqual(gotSigs, tc.wantSigs) {
				t.Fatalf("selected signatures mismatch: got %v, want %v", gotSigs, tc.wantSigs)
			}
		})
	}
}

func TestMapKeyOf(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want string
	}{
		{name: "string", in: "101", want: "s:101"},
		{name: "float64_integer", in: 101.0, want: "n:101"},
		{name: "nil", in: nil, want: "null"},
		{name: "undefined", in: Undefined, want: "undefined"},
		{name: "bool_true", in: true, want: "b:true"},
		{name: "bool_false", in: false, want: "b:false"},
		{name: "other_int_fallback", in: 42, want: "o:42"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := mapKeyOf(tc.in); got != tc.want {
				t.Fatalf("mapKeyOf(%#v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
	if mapKeyOf("1") == mapKeyOf(1.0) {
		t.Fatal(`expected mapKeyOf("1") and mapKeyOf(1.0) to differ`)
	}
}

func TestEvaluateJourneysMultiLegTiming(t *testing.T) {
	// Fixed weekday: Thursday 2026-10-15 10:00:00 Europe/Madrid (08:00:00Z).
	startMs := time.Date(2026, 10, 15, 8, 0, 0, 0, time.UTC).UnixMilli()

	// Synthetic schedules:
	// - Line 1 dir "0" (DayTrips): stops 9101 -> 9102.
	//   Trip 0: short S slice (guards trip.S bounds check).
	//   Trip 1: 10:01:59 -> 10:11:59 (59s after 10:01:00 cursor -> skipped by 60s buffer).
	//   Trip 2: 10:02:00 -> 10:12:00 (60s after 10:01:00 cursor -> caught, 10 min ride).
	// - Line 2 dir "0" (Departures + StopTravelSecMap offsets): stops 9201 -> 9202.
	//   Offsets: 9201=0s, 9202=480s (8 min ride via hasOffsets branch).
	//   Departures: 10:15:59 (119s after 10:14:00 transfer arrival -> skipped by 120s buffer),
	//               10:16:00 (120s after 10:14:00 transfer arrival -> caught).
	// - Line 3 dir "0" (DayTrips): stops 9301 -> 9302, only departs at 10:10:00 (too early for transfer).
	// - Line 4 dir "0" (DayTrips): stops 9401 -> 9402, only departs next day 09:55:00 -> 10:05:00
	//   (departs before 24h horizon 10:00:00 next day, but arrives 10:05:00 > horizon).
	mkStops := func(aID, aName, bID, bName string) []*SchedStop {
		return []*SchedStop{
			{ID: aID, Name: aName, Lat: 41.5000, Lon: 2.4000},
			{ID: bID, Name: bName, Lat: 41.5100, Lon: 2.4100},
		}
	}
	dayTrip := func(h1, m1, s1, h2, m2, s2 int) tripRow {
		return tripRow{S: []float64{
			float64(h1*3600 + m1*60 + s1),
			float64(h2*3600 + m2*60 + s2),
		}}
	}

	lines := map[string]*SchedLine{
		"1": {
			LineID: "1", Code: "L1", DirKeys: []string{"0"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirID: "D1", PathID: "P1", Direction: "0", DirectionName: "Stop B1",
					Stops:       mkStops("9101", "Stop A1", "9102", "Stop B1"),
					HasDayTrips: true,
					DayTrips: map[string][]tripRow{
						"weekday": {
							{S: []float64{36000}}, // shorter than toIdx=1 -> skipped
							dayTrip(10, 1, 59, 10, 11, 59),
							dayTrip(10, 2, 0, 10, 12, 0),
						},
					},
				},
			},
		},
		"2": {
			LineID: "2", Code: "L2", DirKeys: []string{"0"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirID: "D2", PathID: "P2", Direction: "0", DirectionName: "Stop B2",
					Stops:            mkStops("9201", "Stop A2", "9202", "Stop B2"),
					HasStopTravelMap: true,
					StopTravelSecMap: O("9201", 0.0, "9202", 480.0),
					Schedules: map[string][]string{
						"weekday": {"10:15:59", "10:16:00"},
					},
				},
			},
		},
		"3": {
			LineID: "3", Code: "L3", DirKeys: []string{"0"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirID: "D3", PathID: "P3", Direction: "0", DirectionName: "Stop B3",
					Stops:       mkStops("9301", "Stop A3", "9302", "Stop B3"),
					HasDayTrips: true,
					DayTrips: map[string][]tripRow{
						"weekday": {dayTrip(10, 10, 0, 10, 18, 0)},
					},
				},
			},
		},
		"4": {
			LineID: "4", Code: "L4", DirKeys: []string{"0"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirID: "D4", PathID: "P4", Direction: "0", DirectionName: "Stop B4",
					Stops:       mkStops("9401", "Stop A4", "9402", "Stop B4"),
					HasDayTrips: true,
					DayTrips: map[string][]tripRow{
						"weekday": {dayTrip(9, 55, 0, 10, 5, 0)},
					},
				},
			},
		},
	}

	cases := []struct {
		name            string
		candidate       func() *Obj
		wantFeasible    bool
		wantLeg1DepTime string
		wantLeg2DepTime string
		wantArrivalISO  string
	}{
		{
			name: "enforces_60s_first_leg_and_120s_transfer_buffers",
			candidate: func() *Obj {
				// walkToFirstStop=60s -> cursor=10:01:00 -> ready=10:02:00 (skips 10:01:59, catches 10:02:00 -> alights 10:12:00)
				// transferWalk=120s -> cursor=10:14:00 -> ready=10:16:00 (skips 10:15:59, catches 10:16:00 -> alights 10:24:00)
				// walkFromLastStop=60s -> arrival=10:25:00 CEST (08:25:00Z)
				leg1 := makeTestLeg("1", "0", "9101", "Stop A1", "9102", "Stop B1", 10)
				leg2 := makeTestLeg("2", "0", "9201", "Stop A2", "9202", "Stop B2", 8)
				return makeTestTransferCandidate(leg1, leg2, 60, 120, 60)
			},
			wantFeasible:    true,
			wantLeg1DepTime: "10:02",
			wantLeg2DepTime: "10:16",
			wantArrivalISO:  isoString(time.Date(2026, 10, 15, 8, 25, 0, 0, time.UTC).UnixMilli()),
		},
		{
			name: "rejects_missed_second_leg_connection",
			candidate: func() *Obj {
				// Leg 1 arrives 10:12:00; Line 3's only departure is 10:10:00 -> infeasible.
				leg1 := makeTestLeg("1", "0", "9101", "Stop A1", "9102", "Stop B1", 10)
				leg2 := makeTestLeg("3", "0", "9301", "Stop A3", "9302", "Stop B3", 8)
				return makeTestTransferCandidate(leg1, leg2, 60, 120, 60)
			},
			wantFeasible: false,
		},
		{
			name: "rejects_arrival_past_24h_horizon",
			candidate: func() *Obj {
				// Line 4 departs 09:55:00 next day (before 10:00:00 horizon) but arrives 10:05:00 + 60s walk > horizon.
				leg1 := makeTestLeg("4", "0", "9401", "Stop A4", "9402", "Stop B4", 10)
				return makeTestDirectCandidate(leg1, 0, 60)
			},
			wantFeasible: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Freeze clock far from departureDate so live=false and no SIRI prefetch runs.
			freezeTestClock(t, startMs-3600*1000)
			withSyntheticScheduleGrid(t, lines)
			resetWalkRouter(t, "")

			got, err := evaluateJourneys(nil, []*Obj{tc.candidate()}, nil, planOptions{
				departureDate: "2026-10-15",
				departureTime: "10:00",
				preference:    "fastest",
			})
			if err != nil {
				t.Fatalf("evaluateJourneys returned error: %v", err)
			}
			if !tc.wantFeasible {
				if len(got) != 0 {
					t.Fatalf("expected infeasible itinerary (0 results), got %d", len(got))
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("expected 1 feasible itinerary, got %d", len(got))
			}
			itin := got[0]
			legs := itin.Arr("legs")
			if len(legs) != 2 {
				t.Fatalf("expected 2 legs, got %d", len(legs))
			}
			if dep1 := legs[0].(*Obj).Str("departureTime"); dep1 != tc.wantLeg1DepTime {
				t.Fatalf("leg 1 departureTime = %q, want %q", dep1, tc.wantLeg1DepTime)
			}
			if dep2 := legs[1].(*Obj).Str("departureTime"); dep2 != tc.wantLeg2DepTime {
				t.Fatalf("leg 2 departureTime = %q, want %q", dep2, tc.wantLeg2DepTime)
			}
			if arr := itin.Str("arrivalAt"); arr != tc.wantArrivalISO {
				t.Fatalf("arrivalAt = %q, want %q", arr, tc.wantArrivalISO)
			}
		})
	}
}

func TestEvaluateJourneysSIRIMatchingAndDedup(t *testing.T) {
	// Fixed weekday: Thursday 2026-10-15 10:00:00 Europe/Madrid (08:00:00Z).
	// Freeze clock AT startMs so live == true.
	startMs := time.Date(2026, 10, 15, 8, 0, 0, 0, time.UTC).UnixMilli()

	// Schedule for Line 1 dir "0" has DirID="DIR_OUT", PathID="PATH_10",
	// and scheduled departures at 10:05:00 and 10:10:00 (offsets 9101=0s, 9102=600s).
	lines := map[string]*SchedLine{
		"1": {
			LineID: "1", Code: "L1", DirKeys: []string{"0"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirID: "DIR_OUT", PathID: "PATH_10", Direction: "0", DirectionName: "Stop B",
					Stops: []*SchedStop{
						{ID: "9101", Name: "Stop A", Lat: 41.5000, Lon: 2.4000},
						{ID: "9102", Name: "Stop B", Lat: 41.5100, Lon: 2.4100},
					},
					HasStopTravelMap: true,
					StopTravelSecMap: O("9101", 0.0, "9102", 600.0),
					Schedules: map[string][]string{
						"weekday": {"10:05:00", "10:10:00"},
					},
				},
			},
		},
	}

	atOffset := func(sec int64) string {
		return isoString(startMs + sec*1000)
	}

	cases := []struct {
		name          string
		siriDeps      []any
		wantBoardAt   string
		wantRealTime  bool
		wantTimingSrc string
	}{
		{
			name: "matches_direction_and_deduplicates_within_60s",
			// Live dep at 10:05:30 (30s from scheduled 10:05:00 -> deduplicates 10:05:00 scheduled).
			// Earlier wrong-direction dep at 10:02:00 must be ignored.
			siriDeps: []any{
				nil, // non-*Obj entry safely skipped
				O("direction", "OTHER_DIR", "expectedIso", atOffset(120), "isRealTime", true),
				O("direction", "0", "expectedIso", atOffset(330), "isRealTime", true),
			},
			wantBoardAt:   atOffset(330),
			wantRealTime:  true,
			wantTimingSrc: "live",
		},
		{
			name: "matches_cfg_dirId",
			// Live dep at 10:03:00 matching cfg.DirID ("DIR_OUT") beats scheduled 10:05:00.
			siriDeps: []any{
				O("direction", "DIR_OUT", "expectedIso", atOffset(180), "isRealTime", true),
			},
			wantBoardAt:   atOffset(180),
			wantRealTime:  true,
			wantTimingSrc: "live",
		},
		{
			name: "matches_cfg_pathId",
			// Live dep at 10:03:30 matching cfg.PathID ("PATH_10") beats scheduled 10:05:00.
			siriDeps: []any{
				O("direction", "PATH_10", "expectedIso", atOffset(210), "isRealTime", true),
			},
			wantBoardAt:   atOffset(210),
			wantRealTime:  true,
			wantTimingSrc: "live",
		},
		{
			name: "scheduled_at_60s_boundary_not_deduplicated",
			// Live dep at 10:06:00 is exactly 60s after scheduled 10:05:00 (not < 60000ms),
			// so scheduled 10:05:00 survives and is chosen first.
			siriDeps: []any{
				O("direction", "0", "expectedIso", atOffset(360), "isRealTime", true),
			},
			wantBoardAt:   atOffset(300),
			wantRealTime:  false,
			wantTimingSrc: "timetable",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			freezeTestClock(t, startMs)
			withSyntheticScheduleGrid(t, lines)
			resetWalkRouter(t, "")

			w := newWorld("test-siri-match")
			trk := w.tracker
			trk.allStopsMap.Set("9101", O("id", "9101", "name", "Stop A", "latitude", 41.5000, "longitude", 2.4000))
			seedCachedStopBoard(trk, "9101", "1", "0", startMs, tc.siriDeps)

			leg := makeTestLeg("1", "0", "9101", "Stop A", "9102", "Stop B", 10)
			cand := makeTestDirectCandidate(leg, 0, 0)

			w.mu.Lock()
			got, err := evaluateJourneys(w, []*Obj{cand}, trk, planOptions{preference: "fastest"})
			w.mu.Unlock()
			if err != nil {
				t.Fatalf("evaluateJourneys returned error: %v", err)
			}
			if len(got) != 1 {
				t.Fatalf("expected 1 itinerary, got %d", len(got))
			}
			gotLeg := got[0].Arr("legs")[0].(*Obj)
			if b := gotLeg.Str("boardAt"); b != tc.wantBoardAt {
				t.Fatalf("boardAt = %q, want %q", b, tc.wantBoardAt)
			}
			if rt := truthy(gotLeg.Get("isRealTime")); rt != tc.wantRealTime {
				t.Fatalf("isRealTime = %v, want %v", rt, tc.wantRealTime)
			}
			if src := gotLeg.Str("timingSource"); src != tc.wantTimingSrc {
				t.Fatalf("timingSource = %q, want %q", src, tc.wantTimingSrc)
			}
		})
	}
}

func TestEvaluateJourneysSIRIAimedDedup(t *testing.T) {
	// Fixed weekday: Thursday 2026-10-15 09:58:00 Europe/Madrid (07:58:00Z).
	baseMs := time.Date(2026, 10, 15, 8, 0, 0, 0, time.UTC).UnixMilli() // 10:00:00 Madrid
	atMin := func(mins int64) string {
		return isoString(baseMs + mins*60*1000)
	}
	atSec := func(secs int64) string {
		return isoString(baseMs + secs*1000)
	}

	t.Run("delayed_live_bus_suppresses_scheduled_trip", func(t *testing.T) {
		// Query at 09:58:00 (ready at 09:59:00).
		// Scheduled at 10:00 and 10:15; live bus aimed at 10:00 is 5 min late (10:05).
		// Must suppress 10:00 scheduled and select 10:05 live.
		queryMs := baseMs - 2*60*1000
		freezeTestClock(t, queryMs)
		withSyntheticScheduleGrid(t, map[string]*SchedLine{
			"1": {
				LineID: "1", Code: "L1", DirKeys: []string{"0"},
				Directions: map[string]*SchedDirection{
					"0": {
						DirID: "DIR_OUT", Direction: "0", DirectionName: "Stop B",
						Stops: []*SchedStop{
							{ID: "9101", Name: "Stop A", Lat: 41.5000, Lon: 2.4000},
							{ID: "9102", Name: "Stop B", Lat: 41.5100, Lon: 2.4100},
						},
						HasStopTravelMap: true,
						StopTravelSecMap: O("9101", 0.0, "9102", 600.0),
						Schedules: map[string][]string{
							"weekday": {"10:00:00", "10:15:00"},
						},
					},
				},
			},
		})
		resetWalkRouter(t, "")

		w := newWorld("test-siri-aimed-delayed")
		trk := w.tracker
		trk.allStopsMap.Set("9101", O("id", "9101", "name", "Stop A", "latitude", 41.5000, "longitude", 2.4000))
		seedCachedStopBoard(trk, "9101", "1", "0", queryMs, []any{
			O("direction", "0", "aimedIso", atMin(0), "expectedIso", atMin(5), "isRealTime", true),
		})

		leg := makeTestLeg("1", "0", "9101", "Stop A", "9102", "Stop B", 10)
		cand := makeTestDirectCandidate(leg, 0, 0)

		w.mu.Lock()
		got, err := evaluateJourneys(w, []*Obj{cand}, trk, planOptions{preference: "fastest"})
		w.mu.Unlock()
		if err != nil {
			t.Fatalf("evaluateJourneys returned error: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("expected 1 itinerary, got %d", len(got))
		}
		gotLeg := got[0].Arr("legs")[0].(*Obj)
		if b := gotLeg.Str("boardAt"); b != atMin(5) {
			t.Fatalf("boardAt = %q, want %q", b, atMin(5))
		}
		if rt := truthy(gotLeg.Get("isRealTime")); !rt {
			t.Fatalf("isRealTime = %v, want true", rt)
		}
		if src := gotLeg.Str("timingSource"); src != "live" {
			t.Fatalf("timingSource = %q, want live", src)
		}
	})

	t.Run("early_live_bus_suppresses_scheduled_trip_and_picks_next", func(t *testing.T) {
		// Query at 10:03:00 (ready at 10:04:00).
		// Scheduled at 10:05 and 10:15; live bus aimed at 10:05 departed 3 min early at 10:02.
		// Must suppress 10:05 scheduled so query after 10:02 selects 10:15 scheduled.
		queryMs := baseMs + 3*60*1000
		freezeTestClock(t, queryMs)
		withSyntheticScheduleGrid(t, map[string]*SchedLine{
			"1": {
				LineID: "1", Code: "L1", DirKeys: []string{"0"},
				Directions: map[string]*SchedDirection{
					"0": {
						DirID: "DIR_OUT", Direction: "0", DirectionName: "Stop B",
						Stops: []*SchedStop{
							{ID: "9101", Name: "Stop A", Lat: 41.5000, Lon: 2.4000},
							{ID: "9102", Name: "Stop B", Lat: 41.5100, Lon: 2.4100},
						},
						HasStopTravelMap: true,
						StopTravelSecMap: O("9101", 0.0, "9102", 600.0),
						Schedules: map[string][]string{
							"weekday": {"10:05:00", "10:15:00"},
						},
					},
				},
			},
		})
		resetWalkRouter(t, "")

		w := newWorld("test-siri-aimed-early")
		trk := w.tracker
		trk.allStopsMap.Set("9101", O("id", "9101", "name", "Stop A", "latitude", 41.5000, "longitude", 2.4000))
		seedCachedStopBoard(trk, "9101", "1", "0", queryMs, []any{
			O("direction", "0", "aimedIso", atMin(5), "expectedIso", atMin(2), "isRealTime", true),
		})

		leg := makeTestLeg("1", "0", "9101", "Stop A", "9102", "Stop B", 10)
		cand := makeTestDirectCandidate(leg, 0, 0)

		w.mu.Lock()
		got, err := evaluateJourneys(w, []*Obj{cand}, trk, planOptions{preference: "fastest"})
		w.mu.Unlock()
		if err != nil {
			t.Fatalf("evaluateJourneys returned error: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("expected 1 itinerary, got %d", len(got))
		}
		gotLeg := got[0].Arr("legs")[0].(*Obj)
		if b := gotLeg.Str("boardAt"); b != atMin(15) {
			t.Fatalf("boardAt = %q, want %q", b, atMin(15))
		}
		if rt := truthy(gotLeg.Get("isRealTime")); rt {
			t.Fatalf("isRealTime = %v, want false", rt)
		}
		if src := gotLeg.Str("timingSource"); src != "timetable" {
			t.Fatalf("timingSource = %q, want timetable", src)
		}
	})

	t.Run("aimed_dedup_does_not_suppress_unrelated_neighbor_trip", func(t *testing.T) {
		// Frequent line with scheduled trips at 10:02 and 10:05.
		// Live bus aimed at 10:05 leaves early at 10:01:40 (within 60s of 10:02!).
		// Query at 10:00:50 (ready at 10:01:50, after 10:01:40).
		// Because aimedIso (10:05) is authoritative, the 10:02 scheduled trip must NOT be suppressed.
		queryMs := baseMs + 50*1000
		freezeTestClock(t, queryMs)
		withSyntheticScheduleGrid(t, map[string]*SchedLine{
			"1": {
				LineID: "1", Code: "L1", DirKeys: []string{"0"},
				Directions: map[string]*SchedDirection{
					"0": {
						DirID: "DIR_OUT", Direction: "0", DirectionName: "Stop B",
						Stops: []*SchedStop{
							{ID: "9101", Name: "Stop A", Lat: 41.5000, Lon: 2.4000},
							{ID: "9102", Name: "Stop B", Lat: 41.5100, Lon: 2.4100},
						},
						HasStopTravelMap: true,
						StopTravelSecMap: O("9101", 0.0, "9102", 600.0),
						Schedules: map[string][]string{
							"weekday": {"10:02:00", "10:05:00", "10:15:00"},
						},
					},
				},
			},
		})
		resetWalkRouter(t, "")

		w := newWorld("test-siri-aimed-neighbor")
		trk := w.tracker
		trk.allStopsMap.Set("9101", O("id", "9101", "name", "Stop A", "latitude", 41.5000, "longitude", 2.4000))
		seedCachedStopBoard(trk, "9101", "1", "0", queryMs, []any{
			O("direction", "0", "aimedIso", atMin(5), "expectedIso", atSec(100), "isRealTime", true),
		})

		leg := makeTestLeg("1", "0", "9101", "Stop A", "9102", "Stop B", 10)
		cand := makeTestDirectCandidate(leg, 0, 0)

		w.mu.Lock()
		got, err := evaluateJourneys(w, []*Obj{cand}, trk, planOptions{preference: "fastest"})
		w.mu.Unlock()
		if err != nil {
			t.Fatalf("evaluateJourneys returned error: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("expected 1 itinerary, got %d", len(got))
		}
		gotLeg := got[0].Arr("legs")[0].(*Obj)
		if b := gotLeg.Str("boardAt"); b != atMin(2) {
			t.Fatalf("boardAt = %q, want %q (unrelated 10:02 trip must not be suppressed)", b, atMin(2))
		}
		if src := gotLeg.Str("timingSource"); src != "timetable" {
			t.Fatalf("timingSource = %q, want timetable", src)
		}
	})

	t.Run("missing_or_sentinel_aimedIso_falls_back_strictly_to_60s_expectedIso", func(t *testing.T) {
		queryMs := baseMs - 2*60*1000
		subcases := []struct {
			name          string
			aimedIso      any
			expectedSec   int64
			wantBoardAt   string
			wantRealTime  bool
			wantTimingSrc string
		}{
			{
				name:          "missing_aimedIso_within_60s_dedups",
				aimedIso:      nil,
				expectedSec:   30, // 10:00:30 (<60s from 10:00:00)
				wantBoardAt:   atSec(30),
				wantRealTime:  true,
				wantTimingSrc: "live",
			},
			{
				name:          "missing_aimedIso_at_60s_boundary_does_not_dedup",
				aimedIso:      nil,
				expectedSec:   60, // 10:01:00 (exactly 60s from 10:00:00)
				wantBoardAt:   atMin(0),
				wantRealTime:  false,
				wantTimingSrc: "timetable",
			},
			{
				name:          "sentinel_1970_aimedIso_falls_back_to_expectedIso",
				aimedIso:      "1970-01-01T00:00:00Z",
				expectedSec:   30,
				wantBoardAt:   atSec(30),
				wantRealTime:  true,
				wantTimingSrc: "live",
			},
			{
				name:          "invalid_aimedIso_falls_back_to_expectedIso",
				aimedIso:      "not-a-timestamp",
				expectedSec:   60,
				wantBoardAt:   atMin(0),
				wantRealTime:  false,
				wantTimingSrc: "timetable",
			},
		}

		for _, sc := range subcases {
			t.Run(sc.name, func(t *testing.T) {
				freezeTestClock(t, queryMs)
				withSyntheticScheduleGrid(t, map[string]*SchedLine{
					"1": {
						LineID: "1", Code: "L1", DirKeys: []string{"0"},
						Directions: map[string]*SchedDirection{
							"0": {
								DirID: "DIR_OUT", Direction: "0", DirectionName: "Stop B",
								Stops: []*SchedStop{
									{ID: "9101", Name: "Stop A", Lat: 41.5000, Lon: 2.4000},
									{ID: "9102", Name: "Stop B", Lat: 41.5100, Lon: 2.4100},
								},
								HasStopTravelMap: true,
								StopTravelSecMap: O("9101", 0.0, "9102", 600.0),
								Schedules: map[string][]string{
									"weekday": {"10:00:00", "10:15:00"},
								},
							},
						},
					},
				})
				resetWalkRouter(t, "")

				w := newWorld("test-siri-aimed-fallback")
				trk := w.tracker
				trk.allStopsMap.Set("9101", O("id", "9101", "name", "Stop A", "latitude", 41.5000, "longitude", 2.4000))
				dep := O("direction", "0", "expectedIso", atSec(sc.expectedSec), "isRealTime", true)
				if sc.aimedIso != nil {
					dep.Set("aimedIso", sc.aimedIso)
				}
				seedCachedStopBoard(trk, "9101", "1", "0", queryMs, []any{dep})

				leg := makeTestLeg("1", "0", "9101", "Stop A", "9102", "Stop B", 10)
				cand := makeTestDirectCandidate(leg, 0, 0)

				w.mu.Lock()
				got, err := evaluateJourneys(w, []*Obj{cand}, trk, planOptions{preference: "fastest"})
				w.mu.Unlock()
				if err != nil {
					t.Fatalf("evaluateJourneys returned error: %v", err)
				}
				if len(got) != 1 {
					t.Fatalf("expected 1 itinerary, got %d", len(got))
				}
				gotLeg := got[0].Arr("legs")[0].(*Obj)
				if b := gotLeg.Str("boardAt"); b != sc.wantBoardAt {
					t.Fatalf("boardAt = %q, want %q", b, sc.wantBoardAt)
				}
				if rt := truthy(gotLeg.Get("isRealTime")); rt != sc.wantRealTime {
					t.Fatalf("isRealTime = %v, want %v", rt, sc.wantRealTime)
				}
				if src := gotLeg.Str("timingSource"); src != sc.wantTimingSrc {
					t.Fatalf("timingSource = %q, want %q", src, sc.wantTimingSrc)
				}
			})
		}
	})

	t.Run("transfer_itinerary_computes_readiness_from_delayed_first_leg", func(t *testing.T) {
		// Query at 09:58:00 (ready at 09:59:00).
		// Leg 1 (Line 1, 9101->9102, 10 min ride): scheduled 10:00 (arrives 10:10),
		// live bus aimed at 10:00 delayed 5 min to 10:05 (arrives 10:15).
		// Leg 2 (Line 2, 9102->9103, 10 min ride): scheduled at 10:13 and 10:25.
		// Transfer buffer is 120s: on-time 10:10 -> ready 10:12 (would falsely catch 10:13);
		// delayed 10:15 -> ready 10:17 (must reject 10:13 and catch 10:25).
		queryMs := baseMs - 2*60*1000
		makeTransferLines := func(leg2Sched []string) map[string]*SchedLine {
			return map[string]*SchedLine{
				"1": {
					LineID: "1", Code: "L1", DirKeys: []string{"0"},
					Directions: map[string]*SchedDirection{
						"0": {
							DirID: "DIR_L1", Direction: "0", DirectionName: "Stop B",
							Stops: []*SchedStop{
								{ID: "9101", Name: "Stop A", Lat: 41.5000, Lon: 2.4000},
								{ID: "9102", Name: "Stop B", Lat: 41.5100, Lon: 2.4100},
							},
							HasStopTravelMap: true,
							StopTravelSecMap: O("9101", 0.0, "9102", 600.0),
							Schedules: map[string][]string{
								"weekday": {"10:00:00"},
							},
						},
					},
				},
				"2": {
					LineID: "2", Code: "L2", DirKeys: []string{"0"},
					Directions: map[string]*SchedDirection{
						"0": {
							DirID: "DIR_L2", Direction: "0", DirectionName: "Stop C",
							Stops: []*SchedStop{
								{ID: "9102", Name: "Stop B", Lat: 41.5100, Lon: 2.4100},
								{ID: "9103", Name: "Stop C", Lat: 41.5200, Lon: 2.4200},
							},
							HasStopTravelMap: true,
							StopTravelSecMap: O("9102", 0.0, "9103", 600.0),
							Schedules: map[string][]string{
								"weekday": leg2Sched,
							},
						},
					},
				},
			}
		}

		// Subcase 1: Next Leg 2 departure (10:25) is selected after 10:13 becomes unreachable.
		freezeTestClock(t, queryMs)
		withSyntheticScheduleGrid(t, makeTransferLines([]string{"10:13:00", "10:25:00"}))
		resetWalkRouter(t, "")

		w := newWorld("test-siri-aimed-transfer")
		trk := w.tracker
		trk.allStopsMap.Set("9101", O("id", "9101", "name", "Stop A", "latitude", 41.5000, "longitude", 2.4000))
		trk.allStopsMap.Set("9102", O("id", "9102", "name", "Stop B", "latitude", 41.5100, "longitude", 2.4100))
		seedCachedStopBoard(trk, "9101", "1", "0", queryMs, []any{
			O("direction", "0", "aimedIso", atMin(0), "expectedIso", atMin(5), "isRealTime", true),
		})
		seedCachedStopBoard(trk, "9102", "2", "0", queryMs, []any{})

		leg1 := makeTestLeg("1", "0", "9101", "Stop A", "9102", "Stop B", 10)
		leg2 := makeTestLeg("2", "0", "9102", "Stop B", "9103", "Stop C", 10)
		cand := makeTestTransferCandidate(leg1, leg2, 0, 0, 0)

		w.mu.Lock()
		got, err := evaluateJourneys(w, []*Obj{cand}, trk, planOptions{preference: "fastest"})
		w.mu.Unlock()
		if err != nil {
			t.Fatalf("evaluateJourneys returned error: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("expected 1 transfer itinerary, got %d", len(got))
		}
		gotLegs := got[0].Arr("legs")
		if b1 := gotLegs[0].(*Obj).Str("boardAt"); b1 != atMin(5) {
			t.Fatalf("leg1 boardAt = %q, want %q", b1, atMin(5))
		}
		if a1 := gotLegs[0].(*Obj).Str("alightAt"); a1 != atMin(15) {
			t.Fatalf("leg1 alightAt = %q, want %q", a1, atMin(15))
		}
		if b2 := gotLegs[1].(*Obj).Str("boardAt"); b2 != atMin(25) {
			t.Fatalf("leg2 boardAt = %q, want %q (unreachable 10:13 must be rejected)", b2, atMin(25))
		}

		// Subcase 2: When 10:13 is the only Leg 2 departure, the transfer itinerary becomes infeasible.
		freezeTestClock(t, queryMs)
		withSyntheticScheduleGrid(t, makeTransferLines([]string{"10:13:00"}))
		resetWalkRouter(t, "")

		w2 := newWorld("test-siri-aimed-transfer-infeasible")
		trk2 := w2.tracker
		trk2.allStopsMap.Set("9101", O("id", "9101", "name", "Stop A", "latitude", 41.5000, "longitude", 2.4000))
		trk2.allStopsMap.Set("9102", O("id", "9102", "name", "Stop B", "latitude", 41.5100, "longitude", 2.4100))
		seedCachedStopBoard(trk2, "9101", "1", "0", queryMs, []any{
			O("direction", "0", "aimedIso", atMin(0), "expectedIso", atMin(5), "isRealTime", true),
		})
		seedCachedStopBoard(trk2, "9102", "2", "0", queryMs, []any{})

		cand2 := makeTestTransferCandidate(
			makeTestLeg("1", "0", "9101", "Stop A", "9102", "Stop B", 10),
			makeTestLeg("2", "0", "9102", "Stop B", "9103", "Stop C", 10),
			0, 0, 0,
		)
		w2.mu.Lock()
		got2, err2 := evaluateJourneys(w2, []*Obj{cand2}, trk2, planOptions{preference: "fastest"})
		w2.mu.Unlock()
		if err2 != nil {
			t.Fatalf("evaluateJourneys returned error: %v", err2)
		}
		if len(got2) != 0 {
			t.Fatalf("expected 0 feasible transfer itineraries when only Leg 2 bus is unreachable, got %d", len(got2))
		}
	})
}

func TestEvaluateJourneysStopCancellationsAndNotices(t *testing.T) {
	// Fixed weekday: Thursday 2026-10-15 10:00:00 Europe/Madrid (08:00:00Z).
	startMs := time.Date(2026, 10, 15, 8, 0, 0, 0, time.UTC).UnixMilli()

	// Line 1 (DayTrips): stops 9101 ("Parada Alfa") -> 9102 ("Parada Beta") -> 9103 ("Parada Gamma").
	//   Trip 0: 10:05 -> 10:15 -> 10:25
	//   Trip 1: 10:40 -> 10:50 -> 11:00
	// Line 2 (Departures + StopTravelSecMap): stops 9201 ("Parada Delta") -> 9202 ("Parada Epsilon").
	//   Offsets: 9201=0s, 9202=600s; departures 10:05:00 and 10:40:00.
	// Line 3 (Departures, no destination offset -> exercises legFallbackSec in legDuration):
	//   stops 9301 ("Parada Zeta") -> 9302 ("Parada Eta"); offsets: 9301=0s only; departures 10:05:00, 10:40:00.
	lines := map[string]*SchedLine{
		"1": {
			LineID: "1", Code: "L1", DirKeys: []string{"0"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirID: "D1", PathID: "P1", Direction: "0", DirectionName: "Parada Gamma",
					Stops: []*SchedStop{
						{ID: "9101", Name: "Parada Alfa", Lat: 41.5000, Lon: 2.4000},
						{ID: "9102", Name: "Parada Beta", Lat: 41.5050, Lon: 2.4050},
						{ID: "9103", Name: "Parada Gamma", Lat: 41.5100, Lon: 2.4100},
					},
					HasDayTrips: true,
					DayTrips: map[string][]tripRow{
						"weekday": {
							{S: []float64{10*3600 + 5*60, 10*3600 + 15*60, 10*3600 + 25*60}},
							{S: []float64{10*3600 + 40*60, 10*3600 + 50*60, 11 * 3600}},
						},
					},
				},
			},
		},
		"2": {
			LineID: "2", Code: "L2", DirKeys: []string{"0"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirID: "D2", PathID: "P2", Direction: "0", DirectionName: "Parada Epsilon",
					Stops: []*SchedStop{
						{ID: "9201", Name: "Parada Delta", Lat: 41.5000, Lon: 2.4000},
						{ID: "9202", Name: "Parada Epsilon", Lat: 41.5100, Lon: 2.4100},
					},
					HasStopTravelMap: true,
					StopTravelSecMap: O("9201", 0.0, "9202", 600.0),
					Schedules: map[string][]string{
						"weekday": {"10:05:00", "10:40:00"},
					},
				},
			},
		},
		"3": {
			LineID: "3", Code: "L3", DirKeys: []string{"0"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirID: "D3", PathID: "P3", Direction: "0", DirectionName: "Parada Eta",
					Stops: []*SchedStop{
						{ID: "9301", Name: "Parada Zeta", Lat: 41.5000, Lon: 2.4000},
						{ID: "9302", Name: "Parada Eta", Lat: 41.5100, Lon: 2.4100},
					},
					HasStopTravelMap: true,
					StopTravelSecMap: O("9301", 0.0),
					Schedules: map[string][]string{
						"weekday": {"10:05:00", "10:40:00"},
					},
				},
			},
		},
	}

	cases := []struct {
		name           string
		candidate      func() *Obj
		avisos         []any
		wantFeasible   bool
		wantDepTime    string
		wantNoticeIDs  []any
		wantNoticeURLs map[string]string
	}{
		{
			name: "boarding_stop_cancelled_skips_early_trip_and_attaches_deduped_notices",
			candidate: func() *Obj {
				leg := makeTestLeg("1", "0", "9101", "Parada Alfa", "9102", "Parada Beta", 10)
				return makeTestDirectCandidate(leg, 0, 0)
			},
			avisos: []any{
				// Cancels boarding stop "Parada Alfa" from 10:00 to 10:20 -> skips 10:05 trip, allows 10:40 trip.
				O(
					"id", "N-BOARD",
					"severity", "warning",
					"active", true,
					"title", "Tall matí 15/10/2026 de 10.00 a 10.20",
					"description", "Línia 1\nParades anul·lades: Parada Alfa",
					"url", "https://example.test/aviso/board",
				),
				// Active all morning (09:00-12:00) on another stop (Parada Gamma) + provisional stop,
				// using string id "101" twice (cancellation + provisional) to verify deduplication.
				O(
					"id", "101",
					"severity", "warning",
					"active", true,
					"title", "Obres L1 15/10/2026 de 09.00 a 12.00",
					"description", "Línia 1\nParades anul·lades: Parada Gamma\nParada provisional: Parada Temporal",
					"url", "https://example.test/aviso/str-101",
				),
				// Numeric id 101.0 must remain distinct from string "101" via mapKeyOf.
				O(
					"id", 101.0,
					"severity", "warning",
					"active", true,
					"title", "Desviament numèric 15/10/2026 de 09.00 a 12.00",
					"description", "Línia 1\nParada provisional: Parada Num",
					// Omit url to verify default fallback URL.
				),
			},
			wantFeasible:  true,
			wantDepTime:   "10:40",
			wantNoticeIDs: []any{"101", 101.0},
			wantNoticeURLs: map[string]string{
				"s:101": "https://example.test/aviso/str-101",
				"n:101": "https://mataro.avanzagrupo.com/ca/avisos",
			},
		},
		{
			name: "alighting_stop_cancelled_via_offset_duration_skips_early_trip",
			candidate: func() *Obj {
				// Line 2 has StopTravelSecMap offsets (10 min ride: 10:05->10:15).
				// Alighting stop "Parada Epsilon" is cancelled 10:10-10:20 -> 10:05 trip skipped, 10:40 trip caught.
				leg := makeTestLeg("2", "0", "9201", "Parada Delta", "9202", "Parada Epsilon", 10)
				return makeTestDirectCandidate(leg, 0, 0)
			},
			avisos: []any{
				O(
					"id", "N-ALIGHT",
					"severity", "warning",
					"active", true,
					"title", "Tall destí 15/10/2026 de 10.10 a 10.20",
					"description", "Línia 2\nParades anul·lades: Parada Epsilon",
				),
			},
			wantFeasible: true,
			wantDepTime:  "10:40",
		},
		{
			name: "alighting_stop_cancelled_via_fallback_duration_rejects_when_all_cancelled",
			candidate: func() *Obj {
				// Line 3 has no destination offset -> legDuration falls back to legFallbackSec (10 min).
				// Both 10:05->10:15 and 10:40->10:50 arrive inside 10:00-11:30 cancellation window -> infeasible.
				leg := makeTestLeg("3", "0", "9301", "Parada Zeta", "9302", "Parada Eta", 10)
				return makeTestDirectCandidate(leg, 0, 0)
			},
			avisos: []any{
				O(
					"id", "N-ALL",
					"severity", "warning",
					"active", true,
					"title", "Tall llarg 15/10/2026 de 10.00 a 11.30",
					"description", "Línia 3\nParades anul·lades: Parada Eta",
				),
			},
			wantFeasible: false,
		},
	}

	t.Run("live_siri_departure_cancelled_at_boarding_stop", func(t *testing.T) {
		freezeTestClock(t, startMs)
		withSyntheticScheduleGrid(t, lines)
		resetWalkRouter(t, "")

		w := newWorld("test-siri-cancel")
		trk := w.tracker
		trk.allStopsMap.Set("9201", O("id", "9201", "name", "Parada Delta", "latitude", 41.5000, "longitude", 2.4000))
		seedCachedStopBoard(trk, "9201", "2", "0", startMs, []any{
			// Live departure at 10:03:00 (dep.dayType == "") falls inside 10:00-10:20 cancellation.
			O("direction", "0", "expectedIso", isoString(startMs+180*1000), "isRealTime", true),
		})

		leg := makeTestLeg("2", "0", "9201", "Parada Delta", "9202", "Parada Epsilon", 10)
		cand := makeTestDirectCandidate(leg, 0, 0)
		avisos := []any{
			O(
				"id", "N-LIVE",
				"severity", "warning",
				"active", true,
				"title", "Tall en directe 15/10/2026 de 10.00 a 10.20",
				"description", "Línia 2\nParades anul·lades: Parada Delta",
			),
		}

		w.mu.Lock()
		got, err := evaluateJourneys(w, []*Obj{cand}, trk, planOptions{
			preference: "fastest",
			avisos:     avisos,
		})
		w.mu.Unlock()
		if err != nil {
			t.Fatalf("evaluateJourneys returned error: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("expected 1 feasible itinerary after skipping cancelled live trip, got %d", len(got))
		}
		gotLeg := got[0].Arr("legs")[0].(*Obj)
		if dep := gotLeg.Str("departureTime"); dep != "10:40" {
			t.Fatalf("departureTime = %q, want 10:40", dep)
		}
		if truthy(gotLeg.Get("isRealTime")) {
			t.Fatal("expected cancelled live departure to be skipped in favor of scheduled 10:40")
		}
	})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			freezeTestClock(t, startMs-3600*1000)
			withSyntheticScheduleGrid(t, lines)
			resetWalkRouter(t, "")

			trk := newMataroTracker(nil)
			got, err := evaluateJourneys(nil, []*Obj{tc.candidate()}, trk, planOptions{
				departureDate: "2026-10-15",
				departureTime: "10:00",
				preference:    "fastest",
				avisos:        tc.avisos,
			})
			if err != nil {
				t.Fatalf("evaluateJourneys returned error: %v", err)
			}
			if !tc.wantFeasible {
				if len(got) != 0 {
					t.Fatalf("expected infeasible itinerary (0 results), got %d", len(got))
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("expected 1 feasible itinerary, got %d", len(got))
			}
			gotLeg := got[0].Arr("legs")[0].(*Obj)
			if dep := gotLeg.Str("departureTime"); dep != tc.wantDepTime {
				t.Fatalf("departureTime = %q, want %q", dep, tc.wantDepTime)
			}
			if tc.wantNoticeIDs != nil {
				notices := got[0].Arr("notices")
				if len(notices) != len(tc.wantNoticeIDs) {
					t.Fatalf("notices count = %d, want %d (notices=%s)", len(notices), len(tc.wantNoticeIDs), toJSON(notices))
				}
				for i, wantID := range tc.wantNoticeIDs {
					n := notices[i].(*Obj)
					if !strictEq(n.Get("id"), wantID) {
						t.Fatalf("notice[%d].id = %#v, want %#v", i, n.Get("id"), wantID)
					}
					if wantURL, ok := tc.wantNoticeURLs[mapKeyOf(wantID)]; ok {
						if gotURL := n.Str("url"); gotURL != wantURL {
							t.Fatalf("notice[%d].url = %q, want %q", i, gotURL, wantURL)
						}
					}
				}
			}
		})
	}
}

func TestFindNearestStop(t *testing.T) {
	// Guard exits: nil tracker, nil allStopsMap, non-finite coordinates.
	if s, err := (&TransitRouter{}).findNearestStop(41.54, 2.44, 500); s != nil || err != nil {
		t.Fatalf("nil tracker: got (%v, %v), want (nil, nil)", s, err)
	}
	emptyRouter := &TransitRouter{t: &MataroTracker{}}
	if s, err := emptyRouter.findNearestStop(41.54, 2.44, 500); s != nil || err != nil {
		t.Fatalf("nil allStopsMap: got (%v, %v), want (nil, nil)", s, err)
	}
	stops := newJSMap()
	r := &TransitRouter{t: &MataroTracker{allStopsMap: stops}}
	if s, err := r.findNearestStop(math.NaN(), 2.44, 500); s != nil || err != nil {
		t.Fatalf("NaN lat: got (%v, %v), want (nil, nil)", s, err)
	}
	if s, err := r.findNearestStop(41.54, math.Inf(1), 500); s != nil || err != nil {
		t.Fatalf("+Inf lon: got (%v, %v), want (nil, nil)", s, err)
	}

	// Populate map with nil entry, non-finite stop coords, out-of-range stop, and two in-range stops.
	stops.Set("nil-entry", nil)
	stops.Set("bad-coords", O("id", "bad-coords", "name", "Bad Coords", "latitude", math.NaN(), "longitude", 2.44))
	stops.Set("10099", O("id", "10099", "name", "Far Stop - 99", "latitude", 41.5600, "longitude", 2.4600))
	stops.Set("10042", O("id", "10042", "name", "Plaça Tereses - 42", "latitude", 41.5405, "longitude", 2.4405))
	stops.Set("10007", O("id", "10007", "name", "Parc Central - 7", "latitude", 41.5415, "longitude", 2.4415))

	// Strict maxD excludes all stops.
	if s, err := r.findNearestStop(41.5400, 2.4400, 10); s != nil || err != nil {
		t.Fatalf("maxD=10: got (%v, %v), want (nil, nil)", s, err)
	}

	// Reasonable maxD picks nearest stop (10042), strips " - 42" suffix, and normalizes shorthandId.
	got, err := r.findNearestStop(41.5400, 2.4400, 500)
	if err != nil {
		t.Fatalf("findNearestStop failed: %v", err)
	}
	if got == nil || got.id != "10042" {
		t.Fatalf("got = %v, want stop 10042", got)
	}
	if got.obj.Str("shorthandId") != "42" {
		t.Fatalf("shorthandId = %q, want 42", got.obj.Str("shorthandId"))
	}
	if got.obj.Str("name") != "Plaça Tereses" {
		t.Fatalf("name = %q, want %q", got.obj.Str("name"), "Plaça Tereses")
	}
	if got.obj.Num("distanceMeters") <= 0 || got.obj.Num("walkingMinutes") < 1 {
		t.Fatalf("unexpected distance/walk: %s", toJSON(got.obj))
	}

	// Non-string name on a matching candidate returns errTypeError.
	badNameStops := newJSMap()
	badNameStops.Set("10001", O("id", "10001", "name", 12345.0, "latitude", 41.5400, "longitude", 2.4400))
	rBad := &TransitRouter{t: &MataroTracker{allStopsMap: badNameStops}}
	if _, err := rBad.findNearestStop(41.5400, 2.4400, 100); err != errTypeError {
		t.Fatalf("non-string name err = %v, want %v", err, errTypeError)
	}
}

func TestWalkToAndWalkFromRequestedStop(t *testing.T) {
	reqStop := O("id", "10001", "name", "Plaça Gran", "lat", 41.5400, "lon", 2.4400)
	boardStopObj := O("id", "10002", "name", "La Riera", "lat", 41.5418, "lon", 2.4410)
	boardStop := &graphStop{id: "10002", sh: "2", name: "La Riera", lat: 41.5418, lon: 2.4410, obj: boardStopObj}

	t.Run("walkTo requestedStop with finite distanceMeters", func(t *testing.T) {
		cand := &stopCand{
			id:  "10002",
			obj: O("id", "10002", "requestedStop", reqStop, "distanceMeters", 240.0),
		}
		got, err := walkTo(cand, boardStop, planOptions{}, nil)
		if err != nil {
			t.Fatalf("walkTo failed: %v", err)
		}
		w, ok := got.(*Obj)
		if !ok || w == nil {
			t.Fatalf("expected *Obj walk, got %#v", got)
		}
		if w.Str("fromName") != "Plaça Gran" || w.Str("toName") != "La Riera" {
			t.Fatalf("unexpected names: %s", toJSON(w))
		}
		if w.Num("distanceMeters") != 240 || w.Num("walkingMinutes") != walkMinutesFor(240) {
			t.Fatalf("unexpected distance/mins: %s", toJSON(w))
		}
		if w.Get("fromStop") != reqStop || w.Get("toStop") != boardStopObj {
			t.Fatalf("unexpected fromStop/toStop refs")
		}
	})

	t.Run("walkTo requestedStop computes distance when distanceMeters missing or non-finite", func(t *testing.T) {
		cand := &stopCand{
			id:  "10002",
			obj: O("id", "10002", "requestedStop", reqStop, "distanceMeters", math.NaN()),
		}
		got, err := walkTo(cand, boardStop, planOptions{}, nil)
		if err != nil {
			t.Fatalf("walkTo failed: %v", err)
		}
		w := got.(*Obj)
		wantDist := jsRound(distM(41.5400, 2.4400, 41.5418, 2.4410))
		if w.Num("distanceMeters") != wantDist || w.Num("walkingMinutes") != walkMinutesFor(wantDist) {
			t.Fatalf("got dist=%v mins=%v, want dist=%v mins=%v", w.Num("distanceMeters"), w.Num("walkingMinutes"), wantDist, walkMinutesFor(wantDist))
		}
	})

	t.Run("walkTo returns nil when requestedStop matches candidate id or absent", func(t *testing.T) {
		same := &stopCand{id: "10001", obj: O("id", "10001", "requestedStop", reqStop)}
		if got, err := walkTo(same, boardStop, planOptions{}, nil); got != nil || err != nil {
			t.Fatalf("same id: got (%v, %v), want (nil, nil)", got, err)
		}
		plain := &stopCand{id: "10002", obj: O("id", "10002")}
		if got, err := walkTo(plain, boardStop, planOptions{}, nil); got != nil || err != nil {
			t.Fatalf("no requestedStop: got (%v, %v), want (nil, nil)", got, err)
		}
	})

	t.Run("walkFrom requestedStop with finite distanceMeters", func(t *testing.T) {
		cand := &stopCand{
			id:  "10002",
			obj: O("id", "10002", "requestedStop", reqStop, "distanceMeters", 320.0),
		}
		got, err := walkFrom(cand, boardStop, planOptions{}, nil)
		if err != nil {
			t.Fatalf("walkFrom failed: %v", err)
		}
		w := got.(*Obj)
		if w.Str("fromName") != "La Riera" || w.Str("toName") != "Plaça Gran" {
			t.Fatalf("unexpected names: %s", toJSON(w))
		}
		if w.Num("distanceMeters") != 320 || w.Num("walkingMinutes") != walkMinutesFor(320) {
			t.Fatalf("unexpected distance/mins: %s", toJSON(w))
		}
		if w.Get("fromStop") != boardStopObj || w.Get("toStop") != reqStop {
			t.Fatalf("unexpected fromStop/toStop refs")
		}
	})

	t.Run("walkFrom requestedStop computes distance when distanceMeters missing", func(t *testing.T) {
		cand := &stopCand{
			id:  "10002",
			obj: O("id", "10002", "requestedStop", reqStop),
		}
		got, err := walkFrom(cand, boardStop, planOptions{}, nil)
		if err != nil {
			t.Fatalf("walkFrom failed: %v", err)
		}
		w := got.(*Obj)
		wantDist := jsRound(distM(41.5418, 2.4410, 41.5400, 2.4400))
		if w.Num("distanceMeters") != wantDist || w.Num("walkingMinutes") != walkMinutesFor(wantDist) {
			t.Fatalf("got dist=%v mins=%v, want dist=%v mins=%v", w.Num("distanceMeters"), w.Num("walkingMinutes"), wantDist, walkMinutesFor(wantDist))
		}
	})

	t.Run("walkFrom returns nil when requestedStop matches candidate id or absent", func(t *testing.T) {
		same := &stopCand{id: "10001", obj: O("id", "10001", "requestedStop", reqStop)}
		if got, err := walkFrom(same, boardStop, planOptions{}, nil); got != nil || err != nil {
			t.Fatalf("same id: got (%v, %v), want (nil, nil)", got, err)
		}
		plain := &stopCand{id: "10002", obj: O("id", "10002")}
		if got, err := walkFrom(plain, boardStop, planOptions{}, nil); got != nil || err != nil {
			t.Fatalf("no requestedStop: got (%v, %v), want (nil, nil)", got, err)
		}
	})
}

func TestResolveStopCandidatesBranchesOffline(t *testing.T) {
	// 1. Nil tracker, nil allStopsMap, or nil query returns (nil, nil).
	rNil := &TransitRouter{candidateCache: newJSMap()}
	if cands, err := rNil.resolveStopCandidates("any"); cands != nil || err != nil {
		t.Fatalf("nil tracker = (%v, %v), want (nil, nil)", cands, err)
	}
	rNoMap := &TransitRouter{t: &MataroTracker{}, candidateCache: newJSMap()}
	if cands, err := rNoMap.resolveStopCandidates("any"); cands != nil || err != nil {
		t.Fatalf("nil allStopsMap = (%v, %v), want (nil, nil)", cands, err)
	}

	// Build a synthetic in-memory stop catalog covering all resolution branches.
	all := newJSMap()
	all.Set("nilEntry", nil)
	all.Set("badCoord", O("id", "badCoord", "name", "Broken Coord", "lat", "nan", "lon", 2.44))
	all.Set("1042", O("id", "1042", "name", "Plaça Sintètica - 42", "lat", 41.5400, "lon", 2.4400))
	all.Set("1043", O("id", "1043", "name", "Plaça Sintètica - 43", "lat", 41.5430, "lon", 2.4400)) // same clean name, >150m
	all.Set("1044", O("id", "1044", "name", "Parada Veïna - 44", "lat", 41.5407, "lon", 2.4400))    // ~78m from 1042 (<=150m)
	all.Set("1090", O("id", "1090", "name", "Parada Llunyana - 90", "lat", 41.5460, "lon", 2.4400)) // ~667m from 1042 (500m..800m)

	r := &TransitRouter{
		t:              &MataroTracker{allStopsMap: all},
		candidateCache: newJSMap(),
	}

	if cands, err := r.resolveStopCandidates(nil); cands != nil || err != nil {
		t.Fatalf("nil query = (%v, %v), want (nil, nil)", cands, err)
	}

	// 2. Non-finite coordinates return (nil, nil).
	if cands, err := r.resolveStopCandidates(O("lat", math.NaN(), "lon", 2.44)); cands != nil || err != nil {
		t.Fatalf("NaN coord = (%v, %v), want (nil, nil)", cands, err)
	}
	if cands, err := r.resolveStopCandidates(O("lat", 41.54, "lon", math.Inf(1))); cands != nil || err != nil {
		t.Fatalf("Inf coord = (%v, %v), want (nil, nil)", cands, err)
	}

	// 3. 800m findNearestStop fallback: point ~620m north of 1090 (outside default 500m, inside 800m).
	fbCands, err := r.resolveStopCandidates(O("lat", 41.5516, "lon", 2.4400, "name", "Punt Nord"))
	if err != nil {
		t.Fatalf("800m fallback error: %v", err)
	}
	if len(fbCands) != 1 || fbCands[0].id != "1090" || fbCands[0].obj.Get("isWalkPoint") != true {
		t.Fatalf("800m fallback = %+v, want single stop 1090 with isWalkPoint=true", fbCands)
	}

	// Point >800m from every stop returns (nil, nil).
	farCands, err := r.resolveStopCandidates(O("lat", 41.6000, "lon", 2.5000))
	if err != nil || farCands != nil {
		t.Fatalf("far coord = (%v, %v), want (nil, nil)", farCands, err)
	}

	// 4. Empty / whitespace string query returns (nil, nil).
	if cands, err := r.resolveStopCandidates("   "); cands != nil || err != nil {
		t.Fatalf("whitespace query = (%v, %v), want (nil, nil)", cands, err)
	}

	// 5. Unknown string query returns (nil, nil).
	if cands, err := r.resolveStopCandidates("NoExisteixAquestaParada"); cands != nil || err != nil {
		t.Fatalf("unknown query = (%v, %v), want (nil, nil)", cands, err)
	}

	// 6. Shorthand ID lookup ("42" -> "1042") + same-clean-name expansion ("1043") + <=150m nearby expansion ("1044").
	shortCands, err := r.resolveStopCandidates("42")
	if err != nil {
		t.Fatalf("shorthand lookup error: %v", err)
	}
	gotIDs := map[string]bool{}
	for _, c := range shortCands {
		gotIDs[c.id] = true
	}
	if !gotIDs["1042"] || !gotIDs["1043"] || !gotIDs["1044"] {
		t.Fatalf("shorthand lookup IDs = %v, want 1042, 1043, and 1044", gotIDs)
	}

	// 7. Exact stop ID lookup ("1042") deduplicates against name scan.
	exactCands, err := r.resolveStopCandidates("1042")
	if err != nil || len(exactCands) == 0 || exactCands[0].id != "1042" {
		t.Fatalf("exact ID lookup = (%+v, %v), want 1042 first", exactCands, err)
	}

	// 8. Querying a key mapped to nil triggers errTypeError on base entry.
	if _, err := r.resolveStopCandidates("nilEntry"); err != errTypeError {
		t.Fatalf("nilEntry err = %v, want errTypeError", err)
	}
}

func TestPlanJourneyEdgeBranchesOffline(t *testing.T) {
	r := newMataroTestRouter(t)

	// 1. Lazy graph build: reset isBuilt and verify planJourney rebuilds it.
	r.isBuilt = false
	resMissingOrig, err := r.planJourney(nil, "ParadaInexistentOrigen", "ParadaInexistentDesti", planOptions{})
	if err != nil {
		t.Fatalf("missing origin returned error: %v", err)
	}
	if !r.isBuilt {
		t.Fatal("expected planJourney to lazily build graph when isBuilt=false")
	}
	if truthy(resMissingOrig.Get("success")) || !strings.Contains(resMissingOrig.Str("error"), "origen") {
		t.Fatalf("missing origin response = %s", string(toJSON(resMissingOrig)))
	}

	// 2. Missing destination stop error.
	allKeys := r.t.allStopsMap.Keys()
	if len(allKeys) < 2 {
		t.Fatal("expected at least 2 stops in Mataró router")
	}
	stopA := allKeys[0]
	resMissingDest, err := r.planJourney(nil, stopA, "ParadaInexistentDesti", planOptions{})
	if err != nil {
		t.Fatalf("missing dest returned error: %v", err)
	}
	if truthy(resMissingDest.Get("success")) || !strings.Contains(resMissingDest.Str("error"), "destinació") {
		t.Fatalf("missing dest response = %s", string(toJSON(resMissingDest)))
	}

	// 3. Same-stop shortcut.
	resSame, err := r.planJourney(nil, stopA, stopA, planOptions{})
	if err != nil {
		t.Fatalf("same-stop returned error: %v", err)
	}
	if !truthy(resSame.Get("success")) || !strings.Contains(resSame.Str("message"), "mateixa parada") {
		t.Fatalf("same-stop response = %s", string(toJSON(resSame)))
	}

	// 4. direct_only filtering skips transfer candidates on a pair that has transfer options.
	// Pick two stops from different lines so transfer candidates exist.
	var origStop, destStop string
	for _, k1 := range allKeys {
		for _, k2 := range allKeys {
			if k1 == k2 {
				continue
			}
			o, _ := r.resolveStopCandidates(k1)
			d, _ := r.resolveStopCandidates(k2)
			cands := r.buildCandidates(o, d)
			hasTransfer := false
			for _, c := range cands {
				if c.itin.Str("type") == "transfer" {
					hasTransfer = true
					break
				}
			}
			if hasTransfer {
				origStop, destStop = k1, k2
				break
			}
		}
		if origStop != "" {
			break
		}
	}
	if origStop == "" {
		t.Fatal("could not find a stop pair with transfer candidates")
	}
	resDirectOnly, err := r.planJourney(nil, origStop, destStop, planOptions{
		preference:    "direct_only",
		departureDate: "2026-10-06",
		departureTime: "10:00",
	})
	if err != nil {
		t.Fatalf("direct_only returned error: %v", err)
	}
	for _, raw := range resDirectOnly.Arr("itineraries") {
		it := raw.(*Obj)
		if it.Str("type") != "direct" {
			t.Fatalf("direct_only returned non-direct itinerary: %s", it.Str("type"))
		}
	}

	// 5. Candidate cache eviction when > 32 entries are stored.
	r.candidateCache = newJSMap()
	for i := 0; i < 32; i++ {
		r.candidateCache.Set(strings.Repeat("k", i+1), []cachedCandidate{})
	}
	_, err = r.planJourney(nil, origStop, destStop, planOptions{
		preference:    "fastest",
		departureDate: "2026-10-06",
		departureTime: "10:00",
	})
	if err != nil {
		t.Fatalf("planJourney with full candidateCache failed: %v", err)
	}
	if r.candidateCache.Len() > 32 {
		t.Fatalf("candidateCache len = %d, want <= 32", r.candidateCache.Len())
	}
}

func TestPlannerHelperEdgeCases(t *testing.T) {
	// objectName branches: []any, nil, primitive string.
	if got := objectName([]any{1, 2}); got != Undefined {
		t.Errorf("objectName([]any) = %v, want Undefined", got)
	}
	if got := objectName(nil); got != Undefined {
		t.Errorf("objectName(nil) = %v, want Undefined", got)
	}
	if got := objectName("plain"); got != "" {
		t.Errorf("objectName(string) = %v, want empty string", got)
	}

	// makeLeg fallback when route.destName is empty and last.name is empty.
	r := &TransitRouter{}
	leg1 := r.makeLeg(&graphRoute{lineID: "1", lineCode: "L1"}, []*graphStop{
		{id: "A", name: "Start", obj: O("id", "A")},
		{id: "B", name: "EndStop", obj: O("id", "B")},
	}, 5)
	if leg1.Str("destination") != "EndStop" {
		t.Errorf("makeLeg empty destName = %q, want EndStop", leg1.Str("destination"))
	}
	leg2 := r.makeLeg(&graphRoute{lineID: "1", lineCode: "L1"}, []*graphStop{
		{id: "A", name: "Start", obj: O("id", "A")},
		{id: "B", name: "", obj: O("id", "B")},
	}, 5)
	if leg2.Str("destination") != "Destinació" {
		t.Errorf("makeLeg empty destName+last.name = %q, want Destinació", leg2.Str("destination"))
	}

	// sliceRoutePolyline with <2 coords and reversed indices.
	sA := &graphStop{lat: 41.5400, lon: 2.4400}
	sB := &graphStop{lat: 41.5450, lon: 2.4450}
	if got := r.sliceRoutePolyline(nil, sA, sB); got == nil {
		t.Error("expected fallback 2-point slice for nil coords")
	}
	if got := r.sliceRoutePolyline([][]float64{{41.5450, 2.4450}, {41.5400, 2.4400}}, sA, sB); got == nil {
		t.Error("expected fallback slice for reversed coords")
	}

	// safeStopDepartures with nil tracker.
	if deps := safeStopDepartures(nil, "1", "0", "1001"); deps != nil {
		t.Errorf("safeStopDepartures(nil) = %v, want nil", deps)
	}

	// stringIndexOf and includesStrict.
	if idx := stringIndexOf([]any{"a", "b", "c"}, "b"); idx != 1 {
		t.Errorf("stringIndexOf found = %d, want 1", idx)
	}
	if idx := stringIndexOf([]any{"a", "b"}, "z"); idx != -1 {
		t.Errorf("stringIndexOf missing = %d, want -1", idx)
	}
	if !includesStrict([]any{"x", 1.0}, "x") || includesStrict([]any{"x"}, "y") {
		t.Errorf("includesStrict returned unexpected results")
	}

	// andJS falsy first arg returns first arg.
	if got := andJS("", "second"); got != "" {
		t.Errorf("andJS(\"\", \"second\") = %v, want \"\"", got)
	}
}

func TestEvaluateJourneysCrossSeasonAndCutover(t *testing.T) {
	mkStops := func(aID, aName, bID, bName string) []*SchedStop {
		return []*SchedStop{
			{ID: aID, Name: aName, Lat: 41.5000, Lon: 2.4000},
			{ID: bID, Name: bName, Lat: 41.5100, Lon: 2.4100},
		}
	}
	dayTrip := func(h1, m1, h2, m2 int) tripRow {
		return tripRow{S: []float64{
			float64(h1*3600 + m1*60),
			float64(h2*3600 + m2*60),
		}}
	}

	// Distinct winter and summer grids:
	// - Line 1 (DayTrips):
	//   Winter weekday/sunday: 10:00 -> 10:10 (10 min), 05:10 -> 05:20 (10 min).
	//   Summer weekday/sunday: 10:15 -> 10:29 (14 min), 05:30 -> 05:44 (14 min).
	// - Line 2 (Departures + StopTravelSecMap offsets, exercising legDuration & final lookup):
	//   Winter weekday: 10:20, offset 9201->9202 = 660s (11 min).
	//   Summer weekday: 10:05, offset 9201->9202 = 900s (15 min).
	// - Line 3 (Departures + StopTravelSecMap for live cross-midnight check):
	//   Winter weekday/sunday: 00:05, offset 9301->9302 = 600s (10 min).
	//   Summer weekday/sunday: 00:05, offset 9301->9302 = 780s (13 min).
	winterLines := map[string]*SchedLine{
		"1": {
			LineID: "1", Code: "L1", DirKeys: []string{"0"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirID: "D1", PathID: "P1", Direction: "0", DirectionName: "Stop B1",
					Stops:       mkStops("9101", "Stop A1", "9102", "Stop B1"),
					HasDayTrips: true,
					DayTrips: map[string][]tripRow{
						"weekday": {dayTrip(5, 10, 5, 20), dayTrip(10, 0, 10, 10)},
						"sunday":  {dayTrip(5, 10, 5, 20), dayTrip(10, 0, 10, 10)},
					},
				},
			},
		},
		"2": {
			LineID: "2", Code: "L2", DirKeys: []string{"0"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirID: "D2", PathID: "P2", Direction: "0", DirectionName: "Stop B2",
					Stops:            mkStops("9201", "Stop A2", "9202", "Stop B2"),
					HasStopTravelMap: true,
					StopTravelSecMap: O("9201", 0.0, "9202", 660.0),
					Schedules: map[string][]string{
						"weekday": {"10:20"},
					},
				},
			},
		},
		"3": {
			LineID: "3", Code: "L3", DirKeys: []string{"0"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirID: "D3", PathID: "P3", Direction: "0", DirectionName: "Stop B3",
					Stops:            mkStops("9301", "Stop A3", "9302", "Stop B3"),
					HasStopTravelMap: true,
					StopTravelSecMap: O("9301", 0.0, "9302", 600.0),
					Schedules: map[string][]string{
						"weekday": {"00:05"},
						"sunday":  {"00:05"},
					},
				},
			},
		},
	}

	summerLines := map[string]*SchedLine{
		"1": {
			LineID: "1", Code: "L1", DirKeys: []string{"0"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirID: "D1", PathID: "P1", Direction: "0", DirectionName: "Stop B1",
					Stops:       mkStops("9101", "Stop A1", "9102", "Stop B1"),
					HasDayTrips: true,
					DayTrips: map[string][]tripRow{
						"weekday": {dayTrip(5, 30, 5, 44), dayTrip(10, 15, 10, 29)},
						"sunday":  {dayTrip(5, 30, 5, 44), dayTrip(10, 15, 10, 29)},
					},
				},
			},
		},
		"2": {
			LineID: "2", Code: "L2", DirKeys: []string{"0"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirID: "D2", PathID: "P2", Direction: "0", DirectionName: "Stop B2",
					Stops:            mkStops("9201", "Stop A2", "9202", "Stop B2"),
					HasStopTravelMap: true,
					StopTravelSecMap: O("9201", 0.0, "9202", 900.0),
					Schedules: map[string][]string{
						"weekday": {"10:05"},
					},
				},
			},
		},
		"3": {
			LineID: "3", Code: "L3", DirKeys: []string{"0"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirID: "D3", PathID: "P3", Direction: "0", DirectionName: "Stop B3",
					Stops:            mkStops("9301", "Stop A3", "9302", "Stop B3"),
					HasStopTravelMap: true,
					StopTravelSecMap: O("9301", 0.0, "9302", 780.0),
					Schedules: map[string][]string{
						"weekday": {"00:05"},
						"sunday":  {"00:05"},
					},
				},
			},
		},
	}

	t.Run("future_summer_query_from_winter_now_uses_summer_day_trips", func(t *testing.T) {
		// nowMs is in winter (2026-05-15 09:00 CEST = 07:00Z).
		freezeTestClock(t, time.Date(2026, 5, 15, 7, 0, 0, 0, time.UTC).UnixMilli())
		withSyntheticSeasonalScheduleGrids(t, winterLines, summerLines)
		resetWalkRouter(t, "")

		leg := makeTestLeg("1", "0", "9101", "Stop A1", "9102", "Stop B1", 20)
		cand := makeTestDirectCandidate(leg, 0, 0)
		got, err := evaluateJourneys(nil, []*Obj{cand}, nil, planOptions{
			departureDate: "2026-08-05", // Wednesday inside summer window 2026-07-27..2026-08-23
			departureTime: "09:50",
		})
		if err != nil {
			t.Fatalf("evaluateJourneys returned error: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("got %d itineraries, want 1", len(got))
		}
		outLeg := got[0].Arr("legs")[0].(*Obj)
		if outLeg.Str("departureTime") != "10:15" {
			t.Errorf("departureTime = %q, want summer 10:15", outLeg.Str("departureTime"))
		}
		if outLeg.Num("durationMinutes") != 14 {
			t.Errorf("durationMinutes = %v, want summer 14", outLeg.Num("durationMinutes"))
		}
		if outLeg.Str("timingSource") != "timetable" {
			t.Errorf("timingSource = %q, want timetable", outLeg.Str("timingSource"))
		}
	})

	t.Run("future_winter_query_from_summer_now_uses_winter_offsets", func(t *testing.T) {
		// nowMs is in summer (2026-08-05 09:00 CEST = 07:00Z).
		freezeTestClock(t, time.Date(2026, 8, 5, 7, 0, 0, 0, time.UTC).UnixMilli())
		withSyntheticSeasonalScheduleGrids(t, winterLines, summerLines)
		resetWalkRouter(t, "")

		leg := makeTestLeg("2", "0", "9201", "Stop A2", "9202", "Stop B2", 20)
		cand := makeTestDirectCandidate(leg, 0, 0)
		got, err := evaluateJourneys(nil, []*Obj{cand}, nil, planOptions{
			departureDate: "2026-09-15", // Tuesday in winter
			departureTime: "09:55",
		})
		if err != nil {
			t.Fatalf("evaluateJourneys returned error: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("got %d itineraries, want 1", len(got))
		}
		outLeg := got[0].Arr("legs")[0].(*Obj)
		if outLeg.Str("departureTime") != "10:20" {
			t.Errorf("departureTime = %q, want winter 10:20", outLeg.Str("departureTime"))
		}
		if outLeg.Num("durationMinutes") != 11 {
			t.Errorf("durationMinutes = %v, want winter 11", outLeg.Num("durationMinutes"))
		}
		if outLeg.Str("timingSource") != "timetable" {
			t.Errorf("timingSource = %q, want timetable", outLeg.Str("timingSource"))
		}
	})

	t.Run("cutover_eve_winter_to_summer_rollover_uses_next_day_summer_grid", func(t *testing.T) {
		// 2026-07-26 23:50 CEST (21:50Z) is winter; 2026-07-27 is the first day of summer.
		eveMs := time.Date(2026, 7, 26, 21, 50, 0, 0, time.UTC).UnixMilli()
		freezeTestClock(t, eveMs)
		withSyntheticSeasonalScheduleGrids(t, winterLines, summerLines)
		resetWalkRouter(t, "")

		leg := makeTestLeg("1", "0", "9101", "Stop A1", "9102", "Stop B1", 20)
		cand := makeTestDirectCandidate(leg, 0, 0)
		got, err := evaluateJourneys(nil, []*Obj{cand}, nil, planOptions{
			departureDate: "2026-07-26",
			departureTime: "23:50",
		})
		if err != nil {
			t.Fatalf("evaluateJourneys returned error: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("got %d itineraries, want 1", len(got))
		}
		outLeg := got[0].Arr("legs")[0].(*Obj)
		if outLeg.Str("departureTime") != "05:30" {
			t.Errorf("departureTime = %q, want next-day summer 05:30", outLeg.Str("departureTime"))
		}
		if outLeg.Num("durationMinutes") != 14 {
			t.Errorf("durationMinutes = %v, want next-day summer 14", outLeg.Num("durationMinutes"))
		}
	})

	t.Run("cutover_eve_summer_to_winter_rollover_uses_next_day_winter_grid", func(t *testing.T) {
		// 2026-08-23 23:50 CEST (21:50Z) is the last day of summer; 2026-08-24 is winter.
		eveMs := time.Date(2026, 8, 23, 21, 50, 0, 0, time.UTC).UnixMilli()
		freezeTestClock(t, eveMs)
		withSyntheticSeasonalScheduleGrids(t, winterLines, summerLines)
		resetWalkRouter(t, "")

		leg := makeTestLeg("1", "0", "9101", "Stop A1", "9102", "Stop B1", 20)
		cand := makeTestDirectCandidate(leg, 0, 0)
		got, err := evaluateJourneys(nil, []*Obj{cand}, nil, planOptions{
			departureDate: "2026-08-23",
			departureTime: "23:50",
		})
		if err != nil {
			t.Fatalf("evaluateJourneys returned error: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("got %d itineraries, want 1", len(got))
		}
		outLeg := got[0].Arr("legs")[0].(*Obj)
		if outLeg.Str("departureTime") != "05:10" {
			t.Errorf("departureTime = %q, want next-day winter 05:10", outLeg.Str("departureTime"))
		}
		if outLeg.Num("durationMinutes") != 10 {
			t.Errorf("durationMinutes = %v, want next-day winter 10", outLeg.Num("durationMinutes"))
		}
	})

	t.Run("live_departure_across_midnight_cutover_resolves_season_from_departure_time", func(t *testing.T) {
		// nowMs is 2026-07-26 23:55 CEST (21:55Z, winter). Live SIRI departure is 2026-07-27 00:05 CEST (22:05Z, summer).
		eveMs := time.Date(2026, 7, 26, 21, 55, 0, 0, time.UTC).UnixMilli()
		depMs := time.Date(2026, 7, 26, 22, 5, 0, 0, time.UTC).UnixMilli()
		freezeTestClock(t, eveMs)
		withSyntheticSeasonalScheduleGrids(t, winterLines, summerLines)
		resetWalkRouter(t, "")

		w := newWorld("test-season-live")
		trk := w.tracker
		trk.allStopsMap.Set("9301", O("id", "9301", "name", "Stop A3", "latitude", 41.5000, "longitude", 2.4000))
		seedCachedStopBoard(trk, "9301", "3", "0", eveMs, []any{
			O("direction", "0", "expectedIso", isoString(depMs), "isRealTime", true),
		})

		leg := makeTestLeg("3", "0", "9301", "Stop A3", "9302", "Stop B3", 20)
		cand := makeTestDirectCandidate(leg, 0, 0)
		got, err := evaluateJourneys(nil, []*Obj{cand}, trk, planOptions{})
		if err != nil {
			t.Fatalf("evaluateJourneys returned error: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("got %d itineraries, want 1", len(got))
		}
		outLeg := got[0].Arr("legs")[0].(*Obj)
		if !outLeg.Bool("isRealTime") || outLeg.Str("timingSource") != "live" {
			t.Errorf("expected live timingSource, got isRealTime=%v timingSource=%q", outLeg.Bool("isRealTime"), outLeg.Str("timingSource"))
		}
		if outLeg.Num("durationMinutes") != 13 {
			t.Errorf("durationMinutes = %v, want summer live travel time 13", outLeg.Num("durationMinutes"))
		}
	})

	t.Run("legacy_only_grid_fallback_on_cross_season_query", func(t *testing.T) {
		// nowMs is winter (2026-05-15), seasonGrids is nil, only legacyGrid exists.
		freezeTestClock(t, time.Date(2026, 5, 15, 7, 0, 0, 0, time.UTC).UnixMilli())
		legacyOnly := &schedGrid{lines: winterLines, meta: O()}
		withSyntheticSchedules(t, nil, nil, nil, legacyOnly)
		resetWalkRouter(t, "")

		leg := makeTestLeg("1", "0", "9101", "Stop A1", "9102", "Stop B1", 20)
		cand := makeTestDirectCandidate(leg, 0, 0)
		got, err := evaluateJourneys(nil, []*Obj{cand}, nil, planOptions{
			departureDate: "2026-08-05", // summer date, should fall back cleanly to legacyGrid
			departureTime: "09:50",
		})
		if err != nil {
			t.Fatalf("evaluateJourneys returned error: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("got %d itineraries, want 1 (legacyGrid fallback)", len(got))
		}
		outLeg := got[0].Arr("legs")[0].(*Obj)
		if outLeg.Str("departureTime") != "10:00" {
			t.Errorf("departureTime = %q, want legacyGrid 10:00", outLeg.Str("departureTime"))
		}
	})
}

func TestApproximateWalkDetourAndZeroMinuteShortCircuit(t *testing.T) {
	from := []float64{41.5400, 2.4400}
	dLat320 := 320.0 / (6371000.0 * math.Pi / 180.0)
	to320 := []float64{from[0] + dLat320, from[1]}

	res, err := approximateWalk(from, to320, 80)
	if err != nil {
		t.Fatalf("approximateWalk error: %v", err)
	}
	if !res.approximate || res.source != "approximate" {
		t.Fatalf("expected approximate result, got %+v", res)
	}
	if res.distanceMeters != 400 {
		t.Fatalf("approximateWalk distanceMeters = %v, want 400 (320 * 1.25)", res.distanceMeters)
	}
	if res.durationSeconds != 300 {
		t.Fatalf("approximateWalk durationSeconds = %v, want 300", res.durationSeconds)
	}

	// Same-point leg stays 0m / 0min through applyWalkResult (< 30m rule).
	sameRes, err := approximateWalk(from, from, 80)
	if err != nil {
		t.Fatalf("same-point approximateWalk error: %v", err)
	}
	woSame := O("from", from, "to", from)
	if dm := applyWalkResult(woSame, sameRes); dm != 0 {
		t.Fatalf("same-point applyWalkResult distance = %v, want 0", dm)
	}
	if woSame.Num("durationSeconds") != 0 || woSame.Num("walkingMinutes") != 0 {
		t.Fatalf("same-point walk expected 0s/0m, got %vs/%vm", woSame.Num("durationSeconds"), woSame.Num("walkingMinutes"))
	}

	// 20m straight-line -> 25m after 1.25x detour, still < 30m zero-minute threshold.
	dLat20 := 20.0 / (6371000.0 * math.Pi / 180.0)
	to20 := []float64{from[0] + dLat20, from[1]}
	shortRes, err := approximateWalk(from, to20, 80)
	if err != nil {
		t.Fatalf("short approximateWalk error: %v", err)
	}
	if shortRes.distanceMeters != 25 {
		t.Fatalf("short approximateWalk distanceMeters = %v, want 25", shortRes.distanceMeters)
	}
	woShort := O("from", from, "to", to20)
	applyWalkResult(woShort, shortRes)
	if woShort.Num("durationSeconds") != 0 || woShort.Num("walkingMinutes") != 0 {
		t.Fatalf("sub-30m walk expected 0s/0m, got %vs/%vm", woShort.Num("durationSeconds"), woShort.Num("walkingMinutes"))
	}
}

func TestEvaluateJourneysStage5RankingFairnessAndTransferDetour(t *testing.T) {
	ensurePlannerTestSchedules(t)
	dLat320 := 320.0 / (6371000.0 * math.Pi / 180.0)

	t.Run("equal_corridor_tie_prefers_ors_over_approximate", func(t *testing.T) {
		w := newWorld("test-stage5-tie")
		trk := w.tracker
		for _, id := range []string{"4101", "4102"} {
			trk.allStopsMap.Set(id, O("id", id, "name", "Stop "+id, "latitude", 41.54, "longitude", 2.44))
		}
		baseMs := nowMs()
		depMs := baseMs + 10*60*1000
		w.siri.rpc = func(op string, args *Obj) (any, error) {
			if op == "getMataroStopArrivals" {
				lineRef := args.Str("lineRef")
				return []any{
					O("lineId", lineRef, "direction", "0", "expectedIso", isoString(depMs), "aimedIso", isoString(depMs),
						"departureTime", madridTime(depMs).Format("15:04"), "minutesAway", 10.0, "isRealTime", true),
				}, nil
			}
			return []any{}, nil
		}

		// L1 (placed first): ORS returns 500 -> falls back to 1.25x approximate (400m, 300s = 5 min).
		// L2 (placed second): ORS succeeds -> returns 400m, 300s (5 min), approximate=false.
		from1 := []float64{41.5400, 2.4400}
		to1 := []float64{from1[0] + dLat320, from1[1]}
		from2 := []float64{41.5410, 2.4400}
		to2 := []float64{from2[0] + dLat320, from2[1]}

		orsSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			var payload struct {
				Coordinates [][]float64 `json:"coordinates"`
			}
			_ = json.NewDecoder(r.Body).Decode(&payload)
			fromLat := payload.Coordinates[0][1]
			if math.Abs(fromLat-from1[0]) < 0.0001 {
				rw.WriteHeader(http.StatusInternalServerError)
				return
			}
			c0, c1 := payload.Coordinates[0], payload.Coordinates[1]
			rw.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(rw, `{"features":[{"properties":{"summary":{"distance":400,"duration":300}},"geometry":{"type":"LineString","coordinates":[[%.6f,%.6f],[%.6f,%.6f]]}}]}`, c0[0], c0[1], c1[0], c1[1])
		}))
		t.Cleanup(orsSrv.Close)
		t.Cleanup(func() { upstreamGuard.recordSuccess("ors:" + upstreamHostKey(orsSrv.URL)) })
		resetWalkRouter(t, orsSrv.URL)

		candidates := []*Obj{
			makeSyntheticCandidate("1", "0", "4101", "4199", from1, to1, 10),
			makeSyntheticCandidate("2", "0", "4102", "4199", from2, to2, 10),
		}
		w.mu.Lock()
		got, err := evaluateJourneys(w, candidates, trk, planOptions{preference: "fastest", walkingSpeed: 80.0, maxWalkingDist: 2000.0})
		w.mu.Unlock()
		if err != nil {
			t.Fatalf("evaluateJourneys error: %v", err)
		}
		if len(got) != 2 {
			t.Fatalf("expected 2 itineraries, got %d", len(got))
		}
		firstLine := got[0].Arr("legs")[0].(*Obj).Str("lineId")
		secondLine := got[1].Arr("legs")[0].(*Obj).Str("lineId")
		if firstLine != "2" || secondLine != "1" {
			t.Fatalf("expected ORS-routed L2 ahead of approximate L1, got order [%s, %s]", firstLine, secondLine)
		}
		if truthy(objField(got[0], "walkToFirstStop").Get("approximate")) {
			t.Fatalf("expected top itinerary walkToFirstStop approximate=false")
		}
		if !truthy(objField(got[1], "walkToFirstStop").Get("approximate")) {
			t.Fatalf("expected second itinerary walkToFirstStop approximate=true")
		}
	})

	t.Run("ors_routed_beats_slightly_shorter_approximate_with_same_score_and_arrival", func(t *testing.T) {
		w := newWorld("test-stage5-close-tie")
		trk := w.tracker
		for _, id := range []string{"4201", "4202"} {
			trk.allStopsMap.Set(id, O("id", id, "name", "Stop "+id, "latitude", 41.54, "longitude", 2.44))
		}
		baseMs := nowMs()
		depMs := baseMs + 10*60*1000
		w.siri.rpc = func(op string, args *Obj) (any, error) {
			if op == "getMataroStopArrivals" {
				lineRef := args.Str("lineRef")
				return []any{
					O("lineId", lineRef, "direction", "0", "expectedIso", isoString(depMs), "aimedIso", isoString(depMs),
						"departureTime", madridTime(depMs).Format("15:04"), "minutesAway", 10.0, "isRealTime", true),
				}, nil
			}
			return []any{}, nil
		}

		// 310m straight-line -> approximate detour is 388m (291s, 5 min).
		// ORS returns 395m (300s, 5 min) — same walkingMinutes, same arrivalAt, same score under "fastest".
		dLat310 := 310.0 / (6371000.0 * math.Pi / 180.0)
		from1 := []float64{41.5420, 2.4400}
		to1 := []float64{from1[0] + dLat310, from1[1]}
		from2 := []float64{41.5430, 2.4400}
		to2 := []float64{from2[0] + dLat310, from2[1]}

		orsSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			var payload struct {
				Coordinates [][]float64 `json:"coordinates"`
			}
			_ = json.NewDecoder(r.Body).Decode(&payload)
			fromLat := payload.Coordinates[0][1]
			if math.Abs(fromLat-from1[0]) < 0.0001 {
				rw.WriteHeader(http.StatusInternalServerError)
				return
			}
			c0, c1 := payload.Coordinates[0], payload.Coordinates[1]
			rw.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(rw, `{"features":[{"properties":{"summary":{"distance":395,"duration":300}},"geometry":{"type":"LineString","coordinates":[[%.6f,%.6f],[%.6f,%.6f]]}}]}`, c0[0], c0[1], c1[0], c1[1])
		}))
		t.Cleanup(orsSrv.Close)
		t.Cleanup(func() { upstreamGuard.recordSuccess("ors:" + upstreamHostKey(orsSrv.URL)) })
		resetWalkRouter(t, orsSrv.URL)

		candidates := []*Obj{
			makeSyntheticCandidate("1", "0", "4201", "4299", from1, to1, 10),
			makeSyntheticCandidate("2", "0", "4202", "4299", from2, to2, 10),
		}
		w.mu.Lock()
		got, err := evaluateJourneys(w, candidates, trk, planOptions{preference: "fastest", walkingSpeed: 80.0, maxWalkingDist: 2000.0})
		w.mu.Unlock()
		if err != nil {
			t.Fatalf("evaluateJourneys error: %v", err)
		}
		if len(got) != 2 {
			t.Fatalf("expected 2 itineraries, got %d", len(got))
		}
		if firstLine := got[0].Arr("legs")[0].(*Obj).Str("lineId"); firstLine != "2" {
			t.Fatalf("expected ORS-routed L2 (395m) ahead of approximate L1 (388m), got L%s first", firstLine)
		}
	})

	t.Run("detour_rejects_infeasible_tight_transfer_in_stage5", func(t *testing.T) {
		w := newWorld("test-stage5-transfer-infeasible")
		trk := w.tracker
		for _, id := range []string{"4301", "4302", "4303", "4304"} {
			trk.allStopsMap.Set(id, O("id", id, "name", "Stop "+id, "latitude", 41.54, "longitude", 2.44))
		}

		// Use a fixed future timetable window (non-live) or live SIRI departures with no later trips.
		// Leg 1 departs at +5m, rides 10m -> alights at +15m.
		// Transfer walk is 320m straight-line:
		//   1.0x straight-line = 240s (4m) + 120s buffer = ready at +21m -> would catch +21m30s bus!
		//   1.25x detour       = 300s (5m) + 120s buffer = ready at +22m -> misses +21m30s bus!
		baseMs := nowMs()
		leg1Dep := baseMs + 5*60*1000
		leg2Dep := baseMs + 21*60*1000 + 30*1000 // +21m30s

		w.siri.rpc = func(op string, args *Obj) (any, error) {
			if op == "getMataroStopArrivals" {
				lineRef := args.Str("lineRef")
				if lineRef == "91" {
					return []any{
						O("lineId", lineRef, "direction", "0", "expectedIso", isoString(leg1Dep), "aimedIso", isoString(leg1Dep),
							"departureTime", madridTime(leg1Dep).Format("15:04"), "minutesAway", 5.0, "isRealTime", true),
					}, nil
				}
				if lineRef == "92" {
					return []any{
						O("lineId", lineRef, "direction", "0", "expectedIso", isoString(leg2Dep), "aimedIso", isoString(leg2Dep),
							"departureTime", madridTime(leg2Dep).Format("15:04"), "minutesAway", 21.5, "isRealTime", true),
					}, nil
				}
			}
			return []any{}, nil
		}

		// ORS server returns 500 so Stage 4/5 uses the 1.25x approximate fallback.
		orsSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			rw.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(orsSrv.Close)
		t.Cleanup(func() { upstreamGuard.recordSuccess("ors:" + upstreamHostKey(orsSrv.URL)) })
		resetWalkRouter(t, orsSrv.URL)

		tFrom := []float64{41.5450, 2.4400}
		tTo := []float64{tFrom[0] + dLat320, tFrom[1]}
		stop1 := O("id", "4301", "name", "Origin", "lat", 41.5400, "lon", 2.4400)
		stop2 := O("id", "4302", "name", "TransferA", "lat", tFrom[0], "lon", tFrom[1])
		stop3 := O("id", "4303", "name", "TransferB", "lat", tTo[0], "lon", tTo[1])
		stop4 := O("id", "4304", "name", "Dest", "lat", 41.5520, "lon", 2.4400)

		transferCand := O(
			"type", "transfer",
			"transfersCount", 1.0,
			"stopsCount", 4.0,
			"stopCount", 4.0,
			"rideMinutes", 15.0,
			"totalDurationMinutes", 25.0,
			"totalDurationMins", 25.0,
			"originStop", stop1,
			"destStop", stop4,
			"walkToFirstStop", nil,
			"transferWalk", O("from", tFrom, "to", tTo, "distanceMeters", 320.0, "walkingMinutes", 4.0),
			"walkFromLastStop", nil,
			"legs", []any{
				O("lineId", "91", "lineCode", "L91", "direction", "0", "fromStop", stop1, "toStop", stop2,
					"stopsCount", 2.0, "durationMinutes", 10.0, "durationMins", 10.0, "travelTimeMins", 10.0),
				O("lineId", "92", "lineCode", "L92", "direction", "0", "fromStop", stop3, "toStop", stop4,
					"stopsCount", 2.0, "durationMinutes", 5.0, "durationMins", 5.0, "travelTimeMins", 5.0),
			},
		)

		w.mu.Lock()
		got, err := evaluateJourneys(w, []*Obj{transferCand}, trk, planOptions{preference: "fastest", walkingSpeed: 80.0, maxWalkingDist: 2000.0})
		w.mu.Unlock()
		if err != nil {
			t.Fatalf("evaluateJourneys error: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("expected tight transfer to be rejected after 1.25x detour, got %d itineraries", len(got))
		}
	})
}

func TestEvaluateJourneysRequestClockAndDepartMs(t *testing.T) {
	lines := map[string]*SchedLine{
		"1": {
			LineID: "1", Code: "L1", DirKeys: []string{"0"},
			Directions: map[string]*SchedDirection{
				"0": {
					DirID: "D1", PathID: "P1", Direction: "0", DirectionName: "Stop B",
					Stops: []*SchedStop{
						{ID: "9401", Name: "Stop A", Lat: 41.5400, Lon: 2.4400},
						{ID: "9402", Name: "Stop B", Lat: 41.5450, Lon: 2.4450},
					},
					HasStopTravelMap: true,
					StopTravelSecMap: O("9401", 0.0, "9402", 600.0),
					Schedules: map[string][]string{
						"weekday":  {"10:00"},
						"saturday": {"02:45"},
						"sunday":   {"03:15"},
					},
				},
			},
		},
	}

	t.Run("explicit_requestNowMs_overrides_ambient_clock_for_omitted_date_and_live_window", func(t *testing.T) {
		// Ambient clock has already rolled over to DST spring-forward day (2026-03-29 00:05 CET),
		// where 02:30 does not exist in Europe/Madrid.
		freezeTestClock(t, time.Date(2026, 3, 28, 23, 5, 0, 0, time.UTC).UnixMilli())
		withSyntheticScheduleGrid(t, lines)
		resetWalkRouter(t, "")

		// Captured request timestamp is 2026-03-28 02:25 CET (01:25Z, Saturday).
		reqNowMs := time.Date(2026, 3, 28, 1, 25, 0, 0, time.UTC).UnixMilli()
		liveDepMs := time.Date(2026, 3, 28, 1, 35, 0, 0, time.UTC).UnixMilli() // 02:35 CET

		w := newWorld("test-explicit-req-now")
		trk := w.tracker
		trk.allStopsMap.Set("9401", O("id", "9401", "name", "Stop A", "latitude", 41.5400, "longitude", 2.4400))
		// Cache timestamp uses ambient nowMs() so the cached board is considered fresh by getStopDepartures.
		seedCachedStopBoard(trk, "9401", "1", "0", nowMs(), []any{
			O("direction", "0", "expectedIso", isoString(liveDepMs), "isRealTime", true),
		})

		leg := makeTestLeg("1", "0", "9401", "Stop A", "9402", "Stop B", 10)
		cand := makeTestDirectCandidate(leg, 0, 0)
		got, err := evaluateJourneys(nil, []*Obj{cand}, trk, planOptions{
			departureTime:   "02:30",
			preference:      "fastest",
			requestNowMs:    float64(reqNowMs),
			hasRequestNowMs: true,
		})
		if err != nil {
			t.Fatalf("evaluateJourneys returned error: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("got %d itineraries, want 1", len(got))
		}
		outLeg := got[0].Arr("legs")[0].(*Obj)
		if !outLeg.Bool("isRealTime") || outLeg.Str("timingSource") != "live" {
			t.Errorf("expected live timing from requestNowMs window, got isRealTime=%v timingSource=%q", outLeg.Bool("isRealTime"), outLeg.Str("timingSource"))
		}
		if gotBoard := outLeg.Str("boardAt"); gotBoard != isoString(liveDepMs) {
			t.Errorf("boardAt = %q, want %q", gotBoard, isoString(liveDepMs))
		}
	})

	t.Run("explicit_departMs_and_requestNowMs_preserves_live_when_ambient_clock_advances", func(t *testing.T) {
		// Ambient clock is 31 minutes past the captured request clock (outside 20-min live window).
		reqNowMs := time.Date(2026, 10, 6, 21, 59, 0, 0, time.UTC).UnixMilli()   // 2026-10-06 23:59 CEST
		liveDepMs := time.Date(2026, 10, 6, 22, 4, 0, 0, time.UTC).UnixMilli()   // 2026-10-07 00:04 CEST
		laterNowMs := time.Date(2026, 10, 6, 22, 30, 0, 0, time.UTC).UnixMilli() // 2026-10-07 00:30 CEST
		freezeTestClock(t, laterNowMs)
		withSyntheticScheduleGrid(t, lines)
		resetWalkRouter(t, "")

		w := newWorld("test-explicit-depart-ms")
		trk := w.tracker
		trk.allStopsMap.Set("9401", O("id", "9401", "name", "Stop A", "latitude", 41.5400, "longitude", 2.4400))
		seedCachedStopBoard(trk, "9401", "1", "0", laterNowMs, []any{
			O("direction", "0", "expectedIso", isoString(liveDepMs), "isRealTime", true),
		})

		leg := makeTestLeg("1", "0", "9401", "Stop A", "9402", "Stop B", 10)
		cand := makeTestDirectCandidate(leg, 0, 0)
		got, err := evaluateJourneys(nil, []*Obj{cand}, trk, planOptions{
			preference:      "fastest",
			requestNowMs:    float64(reqNowMs),
			hasRequestNowMs: true,
			departMs:        float64(reqNowMs),
			hasDepartMs:     true,
		})
		if err != nil {
			t.Fatalf("evaluateJourneys returned error: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("got %d itineraries, want 1", len(got))
		}
		outLeg := got[0].Arr("legs")[0].(*Obj)
		if !outLeg.Bool("isRealTime") || outLeg.Str("timingSource") != "live" {
			t.Errorf("expected live timing using captured requestNowMs, got isRealTime=%v timingSource=%q", outLeg.Bool("isRealTime"), outLeg.Str("timingSource"))
		}
		if gotBoard := outLeg.Str("boardAt"); gotBoard != isoString(liveDepMs) {
			t.Errorf("boardAt = %q, want %q", gotBoard, isoString(liveDepMs))
		}
	})

	t.Run("omitted_fields_fallback_uses_ambient_clock_and_validates_departure", func(t *testing.T) {
		withSyntheticScheduleGrid(t, lines)
		resetWalkRouter(t, "")

		// On spring-forward day, omitting requestNowMs/departMs falls back to nowMs() and rejects 02:30.
		freezeTestClock(t, time.Date(2026, 3, 28, 23, 5, 0, 0, time.UTC).UnixMilli()) // 2026-03-29 00:05 CET
		leg := makeTestLeg("1", "0", "9401", "Stop A", "9402", "Stop B", 10)
		cand := makeTestDirectCandidate(leg, 0, 0)
		if _, err := evaluateJourneys(nil, []*Obj{cand}, nil, planOptions{
			departureTime: "02:30",
			preference:    "fastest",
		}); err == nil {
			t.Fatal("expected error for nonexistent Europe/Madrid 02:30 when falling back to ambient clock")
		}

		// On a normal weekday, fallback resolves omitted date against ambient nowMs().
		freezeTestClock(t, time.Date(2026, 10, 6, 7, 50, 0, 0, time.UTC).UnixMilli()) // 2026-10-06 09:50 CEST
		cand2 := makeTestDirectCandidate(makeTestLeg("1", "0", "9401", "Stop A", "9402", "Stop B", 10), 0, 0)
		got, err := evaluateJourneys(nil, []*Obj{cand2}, nil, planOptions{
			departureTime: "09:55",
			preference:    "fastest",
		})
		if err != nil {
			t.Fatalf("evaluateJourneys fallback returned error: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("got %d itineraries, want 1", len(got))
		}
		wantBoard := isoString(time.Date(2026, 10, 6, 8, 0, 0, 0, time.UTC).UnixMilli()) // 2026-10-06 10:00 CEST
		if gotBoard := got[0].Arr("legs")[0].(*Obj).Str("boardAt"); gotBoard != wantBoard {
			t.Errorf("boardAt = %q, want %q", gotBoard, wantBoard)
		}
	})
}
