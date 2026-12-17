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
