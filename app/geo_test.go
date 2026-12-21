package main

import (
	"math"
	"reflect"
	"testing"
)

func TestNormalizeCoordAny(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want LatLon
	}{
		{name: "nil", in: nil, want: LatLon{0, 0}},
		{name: "undefined", in: Undefined, want: LatLon{0, 0}},
		{name: "LatLon finite", in: LatLon{41.5, 2.4}, want: LatLon{41.5, 2.4}},
		{name: "LatLon NaN coerced to zero", in: LatLon{math.NaN(), math.NaN()}, want: LatLon{0, 0}},
		{name: "float64 slice empty", in: []float64{}, want: LatLon{0, 0}},
		{name: "float64 slice single", in: []float64{41.5}, want: LatLon{41.5, 0}},
		{name: "float64 slice pair", in: []float64{41.5, 2.4}, want: LatLon{41.5, 2.4}},
		{name: "float64 slice with NaN", in: []float64{math.NaN(), 2.4}, want: LatLon{0, 2.4}},
		{name: "any slice empty", in: []any{}, want: LatLon{0, 0}},
		{name: "any slice single", in: []any{41.5}, want: LatLon{41.5, 0}},
		{name: "any slice pair", in: []any{41.5, "2.4"}, want: LatLon{41.5, 2.4}},
		{name: "any slice invalid string", in: []any{"bad", 2.4}, want: LatLon{0, 2.4}},
		{name: "Obj lat and lon", in: O("lat", 41.1, "lon", 2.1), want: LatLon{41.1, 2.1}},
		{name: "Obj latitude and lng", in: O("latitude", 41.2, "lng", 2.2), want: LatLon{41.2, 2.2}},
		{name: "Obj Latitude and longitude", in: O("Latitude", 41.3, "longitude", 2.3), want: LatLon{41.3, 2.3}},
		{name: "Obj y and Longitude", in: O("y", 41.4, "Longitude", 2.4), want: LatLon{41.4, 2.4}},
		{name: "Obj y and x", in: O("y", 41.5, "x", 2.5), want: LatLon{41.5, 2.5}},
		{name: "Obj fallback precedence", in: O("lat", 41.1, "latitude", 99.0, "lon", 2.1, "lng", 88.0), want: LatLon{41.1, 2.1}},
		{name: "Obj empty defaults to zero", in: O(), want: LatLon{0, 0}},
		{name: "unsupported type", in: "not-a-coord", want: LatLon{0, 0}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := normalizeCoordAny(tc.in)
			if got != tc.want {
				t.Errorf("normalizeCoordAny(%#v) = %+v, want %+v", tc.in, got, tc.want)
			}
		})
	}
}

func TestPoissonTail(t *testing.T) {
	// Exact reference: P(X >= n) = 1 - sum_{k=0}^{n-1} e^{-lambda} * lambda^k / k!
	eNeg1 := math.Exp(-1.0)
	eNeg2 := math.Exp(-2.0)

	cases := []struct {
		name   string
		n      int
		lambda float64
		want   float64
		tol    float64
	}{
		{name: "n zero returns 1", n: 0, lambda: 2.5, want: 1, tol: 0},
		{name: "n negative returns 1", n: -4, lambda: 2.5, want: 1, tol: 0},
		{name: "lambda zero returns 0", n: 3, lambda: 0, want: 0, tol: 0},
		{name: "lambda negative returns 0", n: 3, lambda: -1.2, want: 0, tol: 0},
		{name: "lambda NaN returns 0", n: 3, lambda: math.NaN(), want: 0, tol: 0},
		{name: "single term n=1", n: 1, lambda: 1.0, want: 1 - eNeg1, tol: 1e-12},
		{name: "multi-term n=4 lambda=2", n: 4, lambda: 2.0, want: 1 - eNeg2*(1+2+2+4.0/3.0), tol: 1e-12},
		{name: "multi-term n=5 lambda=1", n: 5, lambda: 1.0, want: 1 - eNeg1*(1+1+0.5+1.0/6.0+1.0/24.0), tol: 1e-12},
		{name: "clamped at lower bound 0 for large n", n: 40, lambda: 0.1, want: 0, tol: 1e-12},
		{name: "clamped at upper bound 1 for large lambda", n: 1, lambda: 100.0, want: 1, tol: 1e-12},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := poissonTail(tc.n, tc.lambda)
			if got < 0 || got > 1 {
				t.Fatalf("poissonTail(%d, %v) = %v outside [0, 1]", tc.n, tc.lambda, got)
			}
			if math.Abs(got-tc.want) > tc.tol {
				t.Errorf("poissonTail(%d, %v) = %.15g, want %.15g (tol %g)", tc.n, tc.lambda, got, tc.want, tc.tol)
			}
		})
	}
}

func TestMedianRounded(t *testing.T) {
	t.Run("empty returns nil", func(t *testing.T) {
		if got := medianRounded(nil); got != nil {
			t.Errorf("medianRounded(nil) = %v, want nil", got)
		}
		if got := medianRounded([]float64{}); got != nil {
			t.Errorf("medianRounded([]) = %v, want nil", got)
		}
	})

	cases := []struct {
		name string
		in   []float64
		want float64
	}{
		{name: "single element", in: []float64{120}, want: 120},
		{name: "odd unsorted", in: []float64{300, 90, 180}, want: 180},
		{name: "even exact mean", in: []float64{100, 200, 140, 160}, want: 150},
		{name: "even half rounds up", in: []float64{100, 101}, want: 101},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			orig := append([]float64(nil), tc.in...)
			got := medianRounded(tc.in)
			if got != tc.want {
				t.Errorf("medianRounded(%v) = %v, want %v", tc.in, got, tc.want)
			}
			if !reflect.DeepEqual(tc.in, orig) {
				t.Errorf("medianRounded mutated input slice: got %v, want %v", tc.in, orig)
			}
		})
	}
}

func TestRankBusesVerdictsAndSortOrder(t *testing.T) {
	// Line L1 total visits = 1000, total gaps = 25 -> lineRate = 0.025 gaps/visit.
	// - Bus 1001 ("suspect" higher ratio): 10 gaps on 50 visits -> expected=1.25, ratio=8.0, p << 0.05
	// - Bus 1002 ("suspect" lower ratio):  6 gaps on 50 visits -> expected=1.25, ratio=4.8, p < 0.05
	// - Bus 1003 ("watch" n==3):           3 gaps on 50 visits -> expected=1.25, ratio=2.4 (< minGaps 4)
	// - Bus 1004 ("normal" more gaps):     4 gaps on 200 visits -> expected=5.0, ratio=0.8
	// - Bus 1005 ("normal" fewer gaps):    3 gaps on 200 visits -> expected=5.0, ratio=0.6
	// - Bus 1006 ("few" n<3):              2 gaps on 50 visits -> expected=1.25, ratio=1.6
	// - Bus 1007 ("few" no visits):        4 gaps on 0 visits -> expected=0, ratio=nil
	// - Bus 1008 (no gaps):                0 gaps on 400 visits -> counted in withoutGaps
	// - Non-fleet "Bus" and zero-visit row -> filtered out.
	var gaps []GapRow
	addGaps := func(veh, line string, n int, sec float64, shared bool) {
		for i := 0; i < n; i++ {
			gaps = append(gaps, GapRow{VehicleID: veh, LineCode: line, GapSec: sec, Shared: shared})
		}
	}
	addGaps("Bus", "L1", 5, 120, false) // non-fleet: ignored
	addGaps("1006", "L1", 2, 100, true)
	addGaps("1005", "L1", 3, 120, false)
	addGaps("1004", "L1", 4, 150, true)
	addGaps("1003", "L1", 3, 200, false)
	addGaps("1002", "L1", 6, 180, false)
	addGaps("1001", "L1", 10, 240, true)
	addGaps("1007", "L1", 4, 110, false)

	visits := []VisitRow{
		{VehicleID: "Bus", LineCode: "L1", N: 100}, // non-fleet: ignored
		{VehicleID: "1009", LineCode: "L1", N: 0},  // N <= 0: ignored
		{VehicleID: "1001", LineCode: "L1", N: 50},
		{VehicleID: "1001", LineCode: "L2", N: 10}, // extra line with 0 gaps tests line merge & sort
		{VehicleID: "1002", LineCode: "L1", N: 50},
		{VehicleID: "1003", LineCode: "L1", N: 50},
		{VehicleID: "1004", LineCode: "L1", N: 200},
		{VehicleID: "1005", LineCode: "L1", N: 200},
		{VehicleID: "1006", LineCode: "L1", N: 50},
		{VehicleID: "1008", LineCode: "L1", N: 400},
	}

	res := rankBuses(gaps, visits)
	if res.Num("withoutLoss") != 1 || res.Num("inService") != 7 {
		t.Fatalf("withoutLoss/inService = (%v, %v), want (1, 7)", res.Get("withoutLoss"), res.Get("inService"))
	}

	buses := res.Arr("buses")
	wantOrder := []struct {
		id      string
		verdict string
	}{
		{"1001", "suspect"},
		{"1002", "suspect"},
		{"1003", "watch"},
		{"1004", "normal"},
		{"1005", "normal"},
		{"1007", "few"}, // 4 gaps > 2 gaps within "few"
		{"1006", "few"},
	}
	if len(buses) != len(wantOrder) {
		t.Fatalf("len(buses) = %d, want %d: %s", len(buses), len(wantOrder), toJSON(buses))
	}
	for i, w := range wantOrder {
		b := buses[i].(*Obj)
		if b.Str("vehicleId") != w.id || b.Str("verdict") != w.verdict {
			t.Errorf("buses[%d] = (%s, %s), want (%s, %s)", i, b.Str("vehicleId"), b.Str("verdict"), w.id, w.verdict)
		}
	}

	// Spot-check computed fields on 1001 (suspect, multiple lines) and 1007 (few, no visits).
	b1001 := buses[0].(*Obj)
	if !reflect.DeepEqual(b1001.Arr("lines"), []any{"L1", "L2"}) {
		t.Errorf("1001 lines = %v, want [L1 L2]", b1001.Arr("lines"))
	}
	if b1001.Num("sharedPct") != 100 || b1001.Num("medianGapSec") != 240 {
		t.Errorf("1001 sharedPct/medianGapSec = (%v, %v), want (100, 240)", b1001.Get("sharedPct"), b1001.Get("medianGapSec"))
	}
	b1007 := buses[5].(*Obj)
	if b1007.Get("ratio") != nil || b1007.Get("pValue") != nil || b1007.Get("per100") != nil {
		t.Errorf("1007 expected nil ratio/pValue/per100, got (%v, %v, %v)", b1007.Get("ratio"), b1007.Get("pValue"), b1007.Get("per100"))
	}
}

func TestNewGapSpatialGrid(t *testing.T) {
	cases := []struct {
		name          string
		radius        float64
		maxAbsLat     float64
		wantSingleLat bool
		wantSingleLon bool
		wantMinNLon   int64
	}{
		{
			name:          "infinite radius",
			radius:        math.Inf(1),
			maxAbsLat:     41.5,
			wantSingleLat: true,
			wantSingleLon: true,
		},
		{
			name:          "maxAbsLat over 180",
			radius:        100,
			maxAbsLat:     181.0,
			wantSingleLat: true,
			wantSingleLon: true,
		},
		{
			name:          "large dLatDeg >= 180",
			radius:        earthRadiusMeters * math.Pi,
			maxAbsLat:     41.5,
			wantSingleLat: true,
			wantSingleLon: true,
		},
		{
			name:          "polar maxAbsLat >= 90",
			radius:        100,
			maxAbsLat:     90.0,
			wantSingleLat: false,
			wantSingleLon: true,
		},
		{
			name:          "near-polar cosLat <= minCosLat",
			radius:        100,
			maxAbsLat:     89.99999,
			wantSingleLat: false,
			wantSingleLon: true,
		},
		{
			name:          "wide dLonDeg >= 120",
			radius:        5_000_000,
			maxAbsLat:     70.0,
			wantSingleLat: false,
			wantSingleLon: true,
		},
		{
			name:          "boundary dLonDeg just below 120 yields nLon == 3",
			radius:        119.5 * (math.Pi / 180.0) * earthRadiusMeters,
			maxAbsLat:     0.0,
			wantSingleLat: false,
			wantSingleLon: false,
			wantMinNLon:   3,
		},
		{
			name:          "zero radius clamped to 1m",
			radius:        0,
			maxAbsLat:     41.5,
			wantSingleLat: false,
			wantSingleLon: false,
			wantMinNLon:   3,
		},
		{
			name:          "normal mid-latitude grid",
			radius:        100,
			maxAbsLat:     41.5,
			wantSingleLat: false,
			wantSingleLon: false,
			wantMinNLon:   100,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := newGapSpatialGrid(tc.radius, tc.maxAbsLat)
			if g.singleLatCell != tc.wantSingleLat || g.singleLonCell != tc.wantSingleLon {
				t.Errorf("newGapSpatialGrid(%v, %v) single=(%v, %v), want (%v, %v)",
					tc.radius, tc.maxAbsLat, g.singleLatCell, g.singleLonCell, tc.wantSingleLat, tc.wantSingleLon)
			}
			if !tc.wantSingleLon {
				if g.nLon < tc.wantMinNLon {
					t.Errorf("nLon = %d, want >= %d", g.nLon, tc.wantMinNLon)
				}
				if math.Abs(g.dLonDeg*float64(g.nLon)-360.0) > 1e-9 {
					t.Errorf("dLonDeg*nLon = %v, want 360", g.dLonDeg*float64(g.nLon))
				}
			}
		})
	}

	// Verify cellOf handles negative longitude wrapping cleanly.
	g := newGapSpatialGrid(100, 41.5)
	c := g.cellOf(41.5, -1.5)
	if c.x < 0 || c.x >= g.nLon {
		t.Errorf("cellOf negative lon x=%d out of [0, %d)", c.x, g.nLon)
	}
}

func TestGpsGapDetectorObserveAndEvict(t *testing.T) {
	t.Run("observe non-finite and invalid inputs", func(t *testing.T) {
		det := newGpsGapDetector()
		cases := []struct {
			name string
			bus  *Obj
		}{
			{name: "NaN observedAt", bus: O("vehicleId", "2601", "observedAt", math.NaN(), "lat", 41.0, "lon", 2.0, "lineCode", "L1")},
			{name: "zero observedAt", bus: O("vehicleId", "2601", "observedAt", 0.0, "lat", 41.0, "lon", 2.0, "lineCode", "L1")},
			{name: "negative observedAt", bus: O("vehicleId", "2601", "observedAt", -1000.0, "lat", 41.0, "lon", 2.0, "lineCode", "L1")},
			{name: "NaN lat", bus: O("vehicleId", "2601", "observedAt", 100000.0, "lat", math.NaN(), "lon", 2.0, "lineCode", "L1")},
			{name: "Inf lon", bus: O("vehicleId", "2601", "observedAt", 100000.0, "lat", 41.0, "lon", math.Inf(1), "lineCode", "L1")},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := det.observe(tc.bus); got != nil {
					t.Errorf("observe(%s) = %v, want nil", tc.name, got)
				}
			})
		}
		if len(det.last) != 0 || len(det.fixTimes) != 0 {
			t.Errorf("invalid inputs should not mutate detector state: last=%d fixTimes=%d", len(det.last), len(det.fixTimes))
		}
	})

	t.Run("observe cross-line suppression and empty previous lineCode fallback", func(t *testing.T) {
		det := newGpsGapDetector()
		t0 := 1_000_000.0
		// Cross-line gap (L1 -> L2) must be suppressed.
		if got := det.observe(O("vehicleId", "2602", "observedAt", t0, "lat", 41.0, "lon", 2.0, "lineCode", "L1")); got != nil {
			t.Fatalf("first fix returned unexpected gap: %v", got)
		}
		if got := det.observe(O("vehicleId", "2602", "observedAt", t0+120_000, "lat", 41.001, "lon", 2.001, "lineCode", "L2")); got != nil {
			t.Errorf("cross-line gap should be nil, got %v", got)
		}

		// Empty previous lineCode falls back to current fix lineCode.
		if got := det.observe(O("vehicleId", "2603", "observedAt", t0, "lat", 41.0, "lon", 2.0, "lineCode", "")); got != nil {
			t.Fatalf("first fix returned unexpected gap: %v", got)
		}
		gap := det.observe(O("vehicleId", "2603", "observedAt", t0+180_000, "lat", 41.002, "lon", 2.002, "lineCode", "L3"))
		if gap == nil {
			t.Fatalf("expected gap with fallback lineCode, got nil")
		}
		if gap.Str("lineCode") != "L3" || gap.Num("gapSec") != 180 {
			t.Errorf("gap = (lineCode=%q, gapSec=%v), want (L3, 180)", gap.Str("lineCode"), gap.Get("gapSec"))
		}
	})

	t.Run("evict prunes stale fixTimes and last map entries", func(t *testing.T) {
		cases := []struct {
			name         string
			minMs, maxMs float64
			staleT       float64
			freshT       float64
			wantKept     []string
		}{
			{
				name:     "default bounds evict beyond 20m",
				minMs:    gapMinMs,
				maxMs:    gapMaxMs,
				staleT:   1_000_000,
				freshT:   1_000_000 + 25*60*1000,
				wantKept: []string{"2611"},
			},
			{
				name:     "custom bounds evict beyond maxMs+5m",
				minMs:    60_000,
				maxMs:    120_000,
				staleT:   500_000,
				freshT:   500_000 + 8*60*1000,
				wantKept: []string{"2611"},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				det := newGpsGapDetectorFor(tc.minMs, tc.maxMs)
				det.observe(O("vehicleId", "2610", "observedAt", tc.staleT, "lat", 41.0, "lon", 2.0, "lineCode", "L1"))
				det.observe(O("vehicleId", "2611", "observedAt", tc.freshT, "lat", 41.001, "lon", 2.001, "lineCode", "L1"))

				if _, exists := det.last["2610"]; exists {
					t.Errorf("stale vehicle 2610 was not evicted from last")
				}
				if _, exists := det.last["2611"]; !exists {
					t.Errorf("fresh vehicle 2611 should remain in last")
				}
				if !reflect.DeepEqual(det.order, tc.wantKept) {
					t.Errorf("order = %v, want %v", det.order, tc.wantKept)
				}
				if len(det.fixTimes) != 1 || det.fixTimes[0].v != "2611" {
					t.Errorf("fixTimes = %+v, want single entry for 2611", det.fixTimes)
				}
			})
		}
	})
}

func TestGapCandidatesAndPathCompute(t *testing.T) {
	t.Run("gapCandidates collapses consecutive matching segments to closest", func(t *testing.T) {
		coords := []LatLon{
			{41.0000, 2.0000},
			{41.0000, 2.0005},
			{41.0004, 2.0005},
		}
		cum := buildPolylineDistanceTable(coords).Cum
		// Point is ~22 m from segment 0 endpoint and ~1.7 m from segment 1 midpoint.
		p := LatLon{41.0002, 2.00052}
		cands := gapCandidates(p, coords, cum)
		if len(cands) != 1 {
			t.Fatalf("len(cands) = %d, want 1 (%+v)", len(cands), cands)
		}
		if cands[0].i != 1 {
			t.Errorf("cands[0].i = %d, want 1", cands[0].i)
		}
		if cands[0].d >= 5.0 {
			t.Errorf("cands[0].d = %v, want < 5m", cands[0].d)
		}
	})

	t.Run("gapPathCompute short route and closed-loop wrap-around", func(t *testing.T) {
		// Short route (< 2 finite points) returns ok=false.
		pts, length, ok := gapPathCompute(
			[]LatLon{{41.0, 2.0}, {math.NaN(), 2.001}},
			LatLon{41.0, 2.0},
			LatLon{41.0, 2.001},
			120,
		)
		if ok || pts != nil || length != 0 {
			t.Errorf("short route got (%v, %v, %v), want (nil, 0, false)", pts, length, ok)
		}

		// Closed loop (~880 m perimeter) where lost is near end (seg 3) and regained near start (seg 1).
		loop := []LatLon{
			{41.000, 2.0000},
			{41.000, 2.0025},
			{41.002, 2.0025},
			{41.002, 2.0000},
			{41.000, 2.0000},
		}
		lost := LatLon{41.001, 2.0000}     // midpoint of seg 3
		regained := LatLon{41.001, 2.0025} // midpoint of seg 1
		pts, length, ok = gapPathCompute(loop, lost, regained, 60)
		if !ok {
			t.Fatalf("expected closed-loop wrap path, got ok=false")
		}
		// Expect: lost projection -> loop[4] (seam) -> loop[1] -> regained projection.
		if len(pts) != 4 {
			t.Fatalf("len(pts) = %d, want 4: %v", len(pts), pts)
		}
		if length < 400 || length > 500 {
			t.Errorf("wrapped length = %v, want in [400, 500]", length)
		}
	})
}

func TestGeoPolylineHelpers(t *testing.T) {
	t.Run("bearing identical points", func(t *testing.T) {
		if got := bearing(41.0, 2.0, 41.0, 2.0); got != 0 {
			t.Errorf("bearing identical points = %v, want 0", got)
		}
		if got := bearing(41.0, 2.0, 41.0, 2.01); math.Abs(got-90) > 0.5 {
			t.Errorf("bearing due east = %v, want ~90", got)
		}
	})

	t.Run("snapPointToPolylineWithBearing single point and 60-to-100 degree penalty", func(t *testing.T) {
		single := snapPointToPolylineWithBearing(LatLon{41.0, 2.001}, 0, false, []LatLon{{41.0, 2.0}})
		if single.Lat != 41.0 || single.Lon != 2.0 || single.Dist <= 0 {
			t.Errorf("single-point snap = %+v, want snapped to (41, 2) with positive dist", single)
		}

		// Corner polyline: seg 0 heads East (~90 deg), seg 1 heads North (~0 deg).
		// Point is slightly closer to seg 0 (~5.5 m) than seg 1 (~8.4 m).
		// With bearing 15 deg, seg 0 has angle diff ~75 deg (60 < ad <= 100 -> +80 m penalty),
		// so snapping selects seg 1.
		corner := []LatLon{
			{41.0000, 2.0000},
			{41.0000, 2.0010},
			{41.0010, 2.0010},
		}
		p := LatLon{41.00005, 2.0009}
		got := snapPointToPolylineWithBearing(p, 15, true, corner)
		if got.Index != 1 {
			t.Errorf("60-100 deg penalty snap Index = %d, want 1 (%+v)", got.Index, got)
		}
	})

	t.Run("calculatePolylineDistanceBetweenSnaps short and reversed", func(t *testing.T) {
		sA := SnapResult{Lat: 41.0, Lon: 2.0, Index: 0}
		sB := SnapResult{Lat: 41.0, Lon: 2.002, Index: 1}
		shortDist := calculatePolylineDistanceBetweenSnaps([]LatLon{{41.0, 2.0}}, sA, sB)
		wantDirect := distM(sA.Lat, sA.Lon, sB.Lat, sB.Lon)
		if math.Abs(shortDist-wantDirect) > 1e-6 {
			t.Errorf("short polyline dist = %v, want %v", shortDist, wantDirect)
		}

		line := []LatLon{
			{41.0, 2.000},
			{41.0, 2.001},
			{41.0, 2.002},
			{41.0, 2.003},
		}
		snapEarly := SnapResult{Lat: 41.0, Lon: 2.0005, Index: 0}
		snapLate := SnapResult{Lat: 41.0, Lon: 2.0025, Index: 2}
		fwd := calculatePolylineDistanceBetweenSnaps(line, snapEarly, snapLate)
		rev := calculatePolylineDistanceBetweenSnaps(line, snapLate, snapEarly)
		if fwd <= 0 || fwd != rev {
			t.Errorf("forward=%v reversed=%v, want equal positive distances", fwd, rev)
		}
	})

	t.Run("extrapolatePolylinePosition guards", func(t *testing.T) {
		if _, ok := extrapolatePolylinePosition(LatLon{41.0, 2.0}, 0, 10, 30, []LatLon{{41.0, 2.0}}); ok {
			t.Errorf("expected ok=false for < 2 coords")
		}
		line := []LatLon{{41.0, 2.0}, {41.0, 2.01}}
		rZero, okZero := extrapolatePolylinePosition(LatLon{41.0, 2.0}, 90.0, 12, 0, line)
		rNaN, okNaN := extrapolatePolylinePosition(LatLon{41.0, 2.0}, 90.0, 12, math.NaN(), line)
		rDef, okDef := extrapolatePolylinePosition(LatLon{41.0, 2.0}, 90.0, 12, 30, line)
		if !okZero || !okNaN || !okDef {
			t.Fatalf("expected ok=true for valid line extrapolations")
		}
		if rZero != rDef || rNaN != rDef {
			t.Errorf("zero/NaN speed should default to 30 km/h: zero=%+v nan=%+v def=%+v", rZero, rNaN, rDef)
		}
	})

	t.Run("decodePolyline truncated EOF", func(t *testing.T) {
		// "?" terminates lat=0, leaving EOF for lng; "_" has continuation bit set at EOF.
		cases := []struct {
			name string
			enc  string
			want []LatLon
		}{
			{name: "missing lng chunk", enc: "?", want: []LatLon{{0, 0}}},
			{name: "truncated varint mid-lat", enc: "_", want: []LatLon{{0, 0}}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := decodePolyline(tc.enc)
				if !reflect.DeepEqual(got, tc.want) {
					t.Errorf("decodePolyline(%q) = %+v, want %+v", tc.enc, got, tc.want)
				}
			})
		}
	})

	t.Run("pointAtDistance invalid-input guards", func(t *testing.T) {
		line := []LatLon{{41.0, 2.0}, {41.0, 2.01}}
		tbl := buildPolylineDistanceTable(line)
		badTbl := PolyTable{Cum: []float64{0}, Total: 0}

		if pt, brg, ok := pointAtDistance(nil, &tbl, 10); ok || pt != (LatLon{}) || brg != 0 {
			t.Errorf("empty coords = (%+v, %v, %v), want (zero, 0, false)", pt, brg, ok)
		}
		cases := []struct {
			name   string
			coords []LatLon
			table  *PolyTable
			d      float64
		}{
			{name: "single coord", coords: line[:1], table: &tbl, d: 10},
			{name: "nil table", coords: line, table: nil, d: 10},
			{name: "mismatched table", coords: line, table: &badTbl, d: 10},
			{name: "NaN distance", coords: line, table: &tbl, d: math.NaN()},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				pt, brg, ok := pointAtDistance(tc.coords, tc.table, tc.d)
				if !ok || pt != tc.coords[0] || brg != 0 {
					t.Errorf("pointAtDistance(%s) = (%+v, %v, %v), want (%+v, 0, true)", tc.name, pt, brg, ok, tc.coords[0])
				}
			})
		}
	})
}

func TestGapSpatialGridWrapAndClusterPoints(t *testing.T) {
	t.Run("grid NaN radius fallback and longitude wrap boundaries", func(t *testing.T) {
		gNaN := newGapSpatialGrid(math.NaN(), 41.5)
		if !gNaN.singleLonCell {
			t.Errorf("newGapSpatialGrid(NaN, 41.5).singleLonCell = false, want true")
		}

		g := newGapSpatialGrid(100, 41.5)
		// Tiny negative lon rounds normLon + 360 to 360.0 -> cx == nLon clamped to nLon-1.
		c := g.cellOf(41.5, -1e-20)
		if c.x != g.nLon-1 {
			t.Errorf("cellOf(-1e-20).x = %d, want %d", c.x, g.nLon-1)
		}

		// Rightmost cell (x = nLon-1) must wrap nx == nLon to 0 in forEachNeighbor.
		g.add(gapGridCell{x: 0, y: c.y}, 42)
		var seen []int
		g.forEachNeighbor(gapGridCell{x: g.nLon - 1, y: c.y}, func(idx int) {
			seen = append(seen, idx)
		})
		if !reflect.DeepEqual(seen, []int{42}) {
			t.Errorf("forEachNeighbor wrap seen = %v, want [42]", seen)
		}
	})

	t.Run("clusterPoints invalid coordinates", func(t *testing.T) {
		badPt := O("lat", math.NaN(), "lon", 2.0)
		goodPt := O("lat", 41.0, "lon", 2.0)

		// Negative radius skips non-finite points and keeps finite ones as singletons.
		negClusters := clusterPoints([]*Obj{badPt, goodPt}, -10)
		if len(negClusters) != 1 || negClusters[0].Lat != 41.0 || negClusters[0].Lon != 2.0 {
			t.Errorf("negative radius clusters = %+v, want 1 finite cluster", negClusters)
		}

		// Positive radius with only non-finite points returns nil.
		if got := clusterPoints([]*Obj{badPt, O("lat", 41.0, "lon", math.Inf(1))}, 100); got != nil {
			t.Errorf("all-invalid clusterPoints = %+v, want nil", got)
		}
	})
}

func TestRankBusesRatioTieBreak(t *testing.T) {
	// Two "normal" buses with identical gap counts (3 each) but different ratios:
	// Total gaps = 6, total visits = 400 -> lineRate = 0.015.
	// Bus 2001: 3 gaps / 180 visits -> expected=2.7, ratio=1.1 ("normal", ranks first)
	// Bus 2002: 3 gaps / 220 visits -> expected=3.3, ratio=0.9 ("normal", ranks second)
	var gaps []GapRow
	for i := 0; i < 3; i++ {
		gaps = append(gaps,
			GapRow{VehicleID: "2002", LineCode: "L1", GapSec: 120},
			GapRow{VehicleID: "2001", LineCode: "L1", GapSec: 120},
		)
	}
	visits := []VisitRow{
		{VehicleID: "2001", LineCode: "L1", N: 180},
		{VehicleID: "2002", LineCode: "L1", N: 220},
	}
	res := rankBuses(gaps, visits)
	buses := res.Arr("buses")
	if len(buses) != 2 {
		t.Fatalf("len(buses) = %d, want 2", len(buses))
	}
	b0, b1 := buses[0].(*Obj), buses[1].(*Obj)
	if b0.Str("verdict") != "normal" || b1.Str("verdict") != "normal" {
		t.Fatalf("expected both normal, got (%s, %s)", b0.Str("verdict"), b1.Str("verdict"))
	}
	if b0.Str("vehicleId") != "2001" || b1.Str("vehicleId") != "2002" {
		t.Errorf("tie-break order = (%s, %s), want (2001, 2002)", b0.Str("vehicleId"), b1.Str("vehicleId"))
	}
}

func TestRankBusesVehicleIDTieBreak(t *testing.T) {
	// 1) Tied "normal" buses (same gaps=3, same visits=100, same ratio=1.0) inserted out of order.
	var normalGaps []GapRow
	for _, veh := range []string{"2020", "2010", "2015"} {
		for i := 0; i < 3; i++ {
			normalGaps = append(normalGaps, GapRow{VehicleID: veh, LineCode: "L1", GapSec: 120})
		}
	}
	normalVisits := []VisitRow{
		{VehicleID: "2020", LineCode: "L1", N: 100},
		{VehicleID: "2010", LineCode: "L1", N: 100},
		{VehicleID: "2015", LineCode: "L1", N: 100},
	}
	resNormal := rankBuses(normalGaps, normalVisits)
	gotNormal := resNormal.Arr("buses")
	wantNormal := []string{"2010", "2015", "2020"}
	if len(gotNormal) != len(wantNormal) {
		t.Fatalf("len(normal buses) = %d, want %d", len(gotNormal), len(wantNormal))
	}
	for i, w := range wantNormal {
		b := gotNormal[i].(*Obj)
		if b.Str("verdict") != "normal" || b.Str("vehicleId") != w {
			t.Errorf("normal[%d] = (%s, %s), want (normal, %s)", i, b.Str("verdict"), b.Str("vehicleId"), w)
		}
	}

	// 2) Tied "suspect" buses (same ratio) inserted in descending vehicleId order.
	var suspectGaps []GapRow
	for _, veh := range []string{"2009", "2001", "2005"} {
		for i := 0; i < 10; i++ {
			suspectGaps = append(suspectGaps, GapRow{VehicleID: veh, LineCode: "L1", GapSec: 120})
		}
	}
	suspectVisits := []VisitRow{
		{VehicleID: "2009", LineCode: "L1", N: 10},
		{VehicleID: "2001", LineCode: "L1", N: 10},
		{VehicleID: "2005", LineCode: "L1", N: 10},
		// Large clean fleet to push lineRate down so 2001/2005/2009 are all "suspect".
		{VehicleID: "2900", LineCode: "L1", N: 1000},
	}
	resSuspect := rankBuses(suspectGaps, suspectVisits)
	gotSuspect := resSuspect.Arr("buses")
	wantSuspect := []string{"2001", "2005", "2009"}
	if len(gotSuspect) != len(wantSuspect) {
		t.Fatalf("len(suspect buses) = %d, want %d", len(gotSuspect), len(wantSuspect))
	}
	for i, w := range wantSuspect {
		b := gotSuspect[i].(*Obj)
		if b.Str("verdict") != "suspect" || b.Str("vehicleId") != w {
			t.Errorf("suspect[%d] = (%s, %s), want (suspect, %s)", i, b.Str("verdict"), b.Str("vehicleId"), w)
		}
	}
}
