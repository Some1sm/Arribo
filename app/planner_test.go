package main

import (
	"math"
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
	if legacyGrid == nil {
		if err := loadSchedules(
			filepath.Join(srcDataDir(), "mataro_schedules.seasons.json"),
			filepath.Join(srcDataDir(), "mataro_schedules.json"),
		); err != nil {
			tb.Fatalf("loadSchedules failed: %v", err)
		}
	}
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
