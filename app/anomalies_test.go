package main

import (
	"math"
	"reflect"
	"testing"
)

func TestCollationAndDirHelpers(t *testing.T) {
	t.Run("primaryOf non-ASCII runes", func(t *testing.T) {
		if got, want := primaryOf('é'), 1000+int('é'); got != want {
			t.Errorf("primaryOf('é') = %d, want %d", got, want)
		}
		if localeCompareJS("z", "à", false) >= 0 {
			t.Errorf("expected ASCII 'z' to sort before non-ASCII 'à'")
		}
		if localeCompareJS("à", "é", false) >= 0 {
			t.Errorf("expected 'à' to sort before 'é' by code point")
		}
	})

	t.Run("collationWeightsInto zero-only numeric runs and ignorable chars", func(t *testing.T) {
		// Zero-only numeric runs ("000" vs "0") collapse to single "0".
		if got := localeCompareJS("L000", "L0", true); got != 0 {
			t.Errorf("localeCompareJS(L000, L0, numeric=true) = %d, want 0", got)
		}
		// Control chars with asciiPrimary == 0 are ignored.
		if got := localeCompareJS("A\x00B\x7f", "AB", false); got != 0 {
			t.Errorf("localeCompareJS with ignorable chars = %d, want 0", got)
		}
	})

	t.Run("cmpInts length tie-breaks", func(t *testing.T) {
		cases := []struct {
			name string
			a, b []int
			want int
		}{
			{name: "shorter prefix returns -1", a: []int{1, 2}, b: []int{1, 2, 3}, want: -1},
			{name: "longer prefix returns 1", a: []int{1, 2, 3}, b: []int{1, 2}, want: 1},
			{name: "equal returns 0", a: []int{1, 2}, b: []int{1, 2}, want: 0},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := cmpInts(tc.a, tc.b); got != tc.want {
					t.Errorf("cmpInts(%v, %v) = %d, want %d", tc.a, tc.b, got, tc.want)
				}
			})
		}
	})

	t.Run("dirString nullish values", func(t *testing.T) {
		cases := []struct {
			name string
			in   any
			want string
		}{
			{name: "nil", in: nil, want: ""},
			{name: "Undefined", in: Undefined, want: ""},
			{name: "numeric direction", in: 0, want: "0"},
			{name: "string direction", in: "1", want: "1"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := dirString(tc.in); got != tc.want {
					t.Errorf("dirString(%#v) = %q, want %q", tc.in, got, tc.want)
				}
			})
		}
	})

	t.Run("groupSamples skips nil and falsy vehicleId", func(t *testing.T) {
		samples := []*Obj{
			nil,
			O("vehicleId", "", "timestamp", 1000.0, "delayMins", 5.0),
			O("vehicleId", "2601", "timestamp", 2000.0, "delayMins", 5.0),
		}
		groups := groupSamples(samples, func(s *Obj, ts, delay float64) *Obj {
			return s.Clone()
		})
		if len(groups) != 1 || groups[0].id != "2601" || len(groups[0].list) != 1 {
			t.Fatalf("groupSamples = %+v, want single group for 2601", groups)
		}
	})
}

func TestFindTripRelinksAndBackwardLegs(t *testing.T) {
	t.Run("findTripRelinks with nil stopIndex", func(t *testing.T) {
		t0 := 1_000_000.0
		samples := []*Obj{
			O("vehicleId", "2601", "lineCode", "L1", "direction", "0", "stopName", "S1", "timestamp", t0, "delayMins", 20.0),
			O("vehicleId", "2601", "lineCode", "L1", "direction", "0", "stopName", "S2", "timestamp", t0+120_000, "delayMins", 2.0),
		}
		relinks := findTripRelinks(samples, nil)
		if len(relinks) != 1 || relinks[0].Str("relinkStop") != "S2" {
			t.Fatalf("findTripRelinks(nil stopIndex) = %+v, want 1 relink at S2", relinks)
		}
	})

	t.Run("findBackwardLegs nil stopIndex", func(t *testing.T) {
		if got := findBackwardLegs([]*Obj{O("vehicleId", "2601", "timestamp", 1000.0, "delayMins", 20.0)}, nil); len(got) != 0 {
			t.Errorf("findBackwardLegs(nil) = %+v, want empty", got)
		}
	})

	t.Run("findBackwardLegs return closure discards returned leg and emits broken leg", func(t *testing.T) {
		stopIdx := func(lineCode, direction, stopName any) *StopPos {
			idxMap := map[string]int{
				"S0": 0, "S1": 1, "S2": 2, "S3": 3, "S4": 4, "S5": 5, "S6": 6,
				"S7": 7, "S8": 8, "S9": 9, "S10": 10,
			}
			idx, ok := idxMap[jsString(stopName)]
			if !ok {
				return nil
			}
			return &StopPos{Indexes: []int{idx}, LastIndex: 10}
		}

		t0 := 1_000_000.0
		min := 60_000.0
		// Vehicle 2601: reaches S10 (+25), drifts back to S5, S4, S3 (+25), then RETURNS to S9 (+25) -> closed with returned=true (discarded).
		returnedSamples := []*Obj{
			O("vehicleId", "2601", "lineCode", "L1", "direction", "0", "stopName", "S10", "timestamp", t0, "delayMins", 25.0),
			O("vehicleId", "2601", "lineCode", "L1", "direction", "0", "stopName", "S5", "timestamp", t0+2*min, "delayMins", 25.0),
			O("vehicleId", "2601", "lineCode", "L1", "direction", "0", "stopName", "S4", "timestamp", t0+4*min, "delayMins", 25.0),
			O("vehicleId", "2601", "lineCode", "L1", "direction", "0", "stopName", "S3", "timestamp", t0+6*min, "delayMins", 25.0),
			O("vehicleId", "2601", "lineCode", "L1", "direction", "0", "stopName", "S9", "timestamp", t0+8*min, "delayMins", 25.0),
		}
		if got := findBackwardLegs(returnedSamples, stopIdx); len(got) != 0 {
			t.Errorf("returned backward leg should be discarded, got %d", len(got))
		}

		// Vehicle 2602: reaches S10 (+25), drifts back to S5, S4, S3 (+25), then delay shifts outside tolerance at S2 (+16) -> closed with returned=false (emitted).
		brokenSamples := []*Obj{
			O("vehicleId", "2602", "lineCode", "L1", "direction", "0", "stopName", "S10", "timestamp", t0, "delayMins", 25.0),
			O("vehicleId", "2602", "lineCode", "L1", "direction", "0", "stopName", "S5", "timestamp", t0+2*min, "delayMins", 25.0),
			O("vehicleId", "2602", "lineCode", "L1", "direction", "0", "stopName", "S4", "timestamp", t0+4*min, "delayMins", 25.0),
			O("vehicleId", "2602", "lineCode", "L1", "direction", "0", "stopName", "S3", "timestamp", t0+6*min, "delayMins", 25.0),
			O("vehicleId", "2602", "lineCode", "L1", "direction", "0", "stopName", "S2", "timestamp", t0+8*min, "delayMins", 16.0),
		}
		got := findBackwardLegs(brokenSamples, stopIdx)
		if len(got) != 1 || got[0].Str("lowestStop") != "S3" || got[0].Num("visitCount") != 3 {
			t.Fatalf("broken backward leg = %+v, want 1 leg with lowestStop=S3 visitCount=3", got)
		}
	})
}

func TestFindDeadheadReturns(t *testing.T) {
	// Synthetic 12-stop route (indices 0..11) for L1 and L2, directions "0" and "1".
	stopIdx := func(lineCode, direction, stopName any) *StopPos {
		stops := map[string]int{
			"S0": 0, "S1": 1, "S2": 2, "S3": 3, "S4": 4, "S5": 5,
			"S6": 6, "S7": 7, "S8": 8, "S9": 9, "S10": 10, "S11": 11,
		}
		if idx, ok := stops[jsString(stopName)]; ok {
			return &StopPos{Indexes: []int{idx}, LastIndex: 11}
		}
		return nil
	}
	defaultTripMin := func(lineCode, direction string) any { return 20.0 }

	min := 60_000.0
	t0 := 10_000_000.0
	mkSample := func(line, dir, stop string, offsetMin, delay float64) *Obj {
		return O(
			"vehicleId", "2669",
			"lineCode", line,
			"direction", dir,
			"stopName", stop,
			"timestamp", t0+offsetMin*min,
			"delayMins", delay,
		)
	}

	t.Run("nil callbacks return empty", func(t *testing.T) {
		if got := findDeadheadReturns(nil, nil, defaultTripMin); len(got) != 0 {
			t.Errorf("nil stopIndex = %v, want empty", got)
		}
		if got := findDeadheadReturns(nil, stopIdx, nil); len(got) != 0 {
			t.Errorf("nil tripMinutes = %v, want empty", got)
		}
	})

	cases := []struct {
		name         string
		samples      []*Obj
		tripMinutes  func(lineCode, direction string) any
		wantCount    int
		wantPhantoms int
		wantMaxDelay float64
		wantLastTs   float64
	}{
		{
			name: "nullish and empty directions skipped while valid deadhead coalesces consecutive phantoms",
			samples: []*Obj{
				O("vehicleId", "2669", "lineCode", "L1", "direction", nil, "stopName", "S0", "timestamp", t0-1*min, "delayMins", 1.0),
				O("vehicleId", "2669", "lineCode", "L1", "direction", "", "stopName", "S1", "timestamp", t0-0.5*min, "delayMins", 1.0),
				// First served run (dir 0, stops S7..S9)
				mkSample("L1", "0", "S7", 0, 20),
				mkSample("L1", "0", "S8", 2, 22),
				mkSample("L1", "0", "S9", 4, 24),
				// Two consecutive phantom samples at the same opposite stop (dir 1, S0) -> should coalesce
				mkSample("L1", "1", "S0", 6, 10),
				mkSample("L1", "1", "S0", 7, 15),
				// Second served run (dir 0, stops S0..S2, returnMs = 8-4 = 4 min < 0.6*20 = 12 min)
				mkSample("L1", "0", "S0", 8, 2),
				mkSample("L1", "0", "S1", 10, 2),
				mkSample("L1", "0", "S2", 12, 2),
			},
			tripMinutes:  defaultTripMin,
			wantCount:    1,
			wantPhantoms: 1,
			wantMaxDelay: 15,
			wantLastTs:   t0 + 7*min,
		},
		{
			name: "mismatched line or direction between served runs rejected",
			samples: []*Obj{
				mkSample("L1", "0", "S7", 0, 10),
				mkSample("L1", "0", "S8", 2, 10),
				mkSample("L1", "0", "S9", 4, 10),
				mkSample("L2", "0", "S0", 8, 2),
				mkSample("L2", "0", "S1", 10, 2),
				mkSample("L2", "0", "S2", 12, 2),
			},
			tripMinutes: defaultTripMin,
			wantCount:   0,
		},
		{
			name: "high restart index > 3 rejected",
			samples: []*Obj{
				mkSample("L1", "0", "S8", 0, 10),
				mkSample("L1", "0", "S9", 2, 10),
				mkSample("L1", "0", "S10", 4, 10),
				mkSample("L1", "1", "S0", 6, 10),
				mkSample("L1", "0", "S4", 8, 2),
				mkSample("L1", "0", "S5", 10, 2),
				mkSample("L1", "0", "S6", 12, 2),
			},
			tripMinutes: defaultTripMin,
			wantCount:   0,
		},
		{
			name: "small jump-back rejected",
			samples: []*Obj{
				mkSample("L1", "0", "S2", 0, 10),
				mkSample("L1", "0", "S3", 2, 10),
				mkSample("L1", "0", "S4", 4, 10),
				mkSample("L1", "1", "S0", 6, 10),
				mkSample("L1", "0", "S1", 8, 2),
				mkSample("L1", "0", "S2", 10, 2),
				mkSample("L1", "0", "S3", 12, 2),
			},
			tripMinutes: defaultTripMin,
			wantCount:   0,
		},
		{
			name: "multi-stop opposite leg rejected",
			samples: []*Obj{
				mkSample("L1", "0", "S7", 0, 10),
				mkSample("L1", "0", "S8", 2, 10),
				mkSample("L1", "0", "S9", 4, 10),
				mkSample("L1", "1", "S0", 5, 10),
				mkSample("L1", "1", "S1", 6, 10),
				mkSample("L1", "0", "S0", 8, 2),
				mkSample("L1", "0", "S1", 10, 2),
				mkSample("L1", "0", "S2", 12, 2),
			},
			tripMinutes: defaultTripMin,
			wantCount:   0,
		},
		{
			name: "invalid trip minutes rejected",
			samples: []*Obj{
				mkSample("L1", "0", "S7", 0, 10),
				mkSample("L1", "0", "S8", 2, 10),
				mkSample("L1", "0", "S9", 4, 10),
				mkSample("L1", "1", "S0", 6, 10),
				mkSample("L1", "0", "S0", 8, 2),
				mkSample("L1", "0", "S1", 10, 2),
				mkSample("L1", "0", "S2", 12, 2),
			},
			tripMinutes: func(lineCode, direction string) any { return 0.0 },
			wantCount:   0,
		},
		{
			name: "slow return rejected",
			samples: []*Obj{
				mkSample("L1", "0", "S7", 0, 10),
				mkSample("L1", "0", "S8", 2, 10),
				mkSample("L1", "0", "S9", 4, 10),
				mkSample("L1", "1", "S0", 10, 10),
				// returnMs = 19 - 4 = 15 min >= 0.6 * 20 = 12 min
				mkSample("L1", "0", "S0", 19, 2),
				mkSample("L1", "0", "S1", 21, 2),
				mkSample("L1", "0", "S2", 23, 2),
			},
			tripMinutes: defaultTripMin,
			wantCount:   0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := findDeadheadReturns(tc.samples, stopIdx, tc.tripMinutes)
			if len(got) != tc.wantCount {
				t.Fatalf("len(findDeadheadReturns) = %d, want %d", len(got), tc.wantCount)
			}
			if tc.wantCount == 1 {
				ph := got[0].Arr("phantoms")
				if len(ph) != tc.wantPhantoms {
					t.Fatalf("len(phantoms) = %d, want %d", len(ph), tc.wantPhantoms)
				}
				p0 := ph[0].(*Obj)
				if p0.Num("delayMins") != tc.wantMaxDelay || p0.Num("lastTs") != tc.wantLastTs {
					t.Errorf("coalesced phantom = (delay=%v, lastTs=%v), want (%v, %v)",
						p0.Get("delayMins"), p0.Get("lastTs"), tc.wantMaxDelay, tc.wantLastTs)
				}
			}
		})
	}
}

func TestAnomalyAndDeadheadIndex(t *testing.T) {
	t.Run("deadheadTouching falsy vehicleId and non-matching entries", func(t *testing.T) {
		dh := O("vehicleId", "2601", "lineCode", "L1", "lastServedTs", 1000.0, "phantomFromTs", 1100.0, "phantomToTs", 1200.0)
		other := O("vehicleId", "2602", "lineCode", "L2", "lastServedTs", 1000.0, "phantomFromTs", 1100.0, "phantomToTs", 1200.0)
		if got := deadheadTouching([]*Obj{dh}, "", "L1", 900.0, 1300.0); got != nil {
			t.Errorf("falsy vehicleId should return nil, got %v", got)
		}
		if got := deadheadTouching([]*Obj{other, dh}, "2601", "L1", 950.0, 1050.0); got != dh {
			t.Errorf("deadheadTouching = %v, want matching dh", got)
		}
	})

	t.Run("newAnomalyIndex skips NaN bounds and overlapping guards NaN", func(t *testing.T) {
		valid := O("vehicleId", "2601", "lineCode", "L1", "staleFromTs", 1000.0, "staleToTs", 2000.0)
		bad := O("vehicleId", "2601", "lineCode", "L1", "staleFromTs", math.NaN(), "staleToTs", 2000.0)
		idx := newAnomalyIndex([]*Obj{bad, valid}, "staleFromTs", "staleToTs")

		if got := idx.overlapping("2601", "L1", math.NaN(), 1500.0); got != nil {
			t.Errorf("overlapping(NaN from) = %v, want nil", got)
		}
		if got := idx.overlapping("2601", "L1", 1500.0, math.NaN()); got != nil {
			t.Errorf("overlapping(NaN to) = %v, want nil", got)
		}
		if got := idx.overlapping("2601", "L1", 1500.0, 1600.0); got != valid {
			t.Errorf("overlapping valid = %v, want valid entry", got)
		}
	})

	t.Run("newDeadheadIndex partial timestamps, origIdx tie-break, and touching NaN guards", func(t *testing.T) {
		neither := O("vehicleId", "2601", "lineCode", "L1", "phantomFromTs", math.NaN(), "phantomToTs", math.NaN(), "lastServedTs", math.NaN())
		spanOnly := O("vehicleId", "2601", "lineCode", "L1", "phantomFromTs", 1000.0, "phantomToTs", 1200.0, "lastServedTs", math.NaN())
		lsOnly := O("vehicleId", "2601", "lineCode", "L1", "phantomFromTs", math.NaN(), "phantomToTs", math.NaN(), "lastServedTs", 1000.0)
		// spanOnly and lsOnly share minStart == 1000.0, exercising origIdx tie-break.
		idx := newDeadheadIndex([]*Obj{neither, spanOnly, lsOnly})

		if got := idx.touching("2601", "L1", math.NaN(), 1100.0); got != nil {
			t.Errorf("touching(NaN from) = %v, want nil", got)
		}
		if got := idx.touching("2601", "L1", 900.0, math.NaN()); got != nil {
			t.Errorf("touching(NaN to) = %v, want nil", got)
		}
		// Both spanOnly (origIdx=1) and lsOnly (origIdx=2) touch [950, 1050]; spanOnly wins by origIdx.
		if got := idx.touching("2601", "L1", 950.0, 1050.0); got != spanOnly {
			t.Errorf("touching tie-break = %v, want spanOnly", got)
		}
		// Only spanOnly covers [1150, 1250].
		if got := idx.touching("2601", "L1", 1150.0, 1250.0); got != spanOnly {
			t.Errorf("touching spanOnly = %v, want spanOnly", got)
		}
		// Verify lsOnly alone is also findable.
		lsIdx := newDeadheadIndex([]*Obj{lsOnly})
		if got := lsIdx.touching("2601", "L1", 1000.0, 1000.0); got != lsOnly {
			t.Errorf("touching lsOnly = %v, want lsOnly", got)
		}
	})
}

func TestScheduleFallbackHelpers(t *testing.T) {
	t.Run("missing schedule fallbacks", func(t *testing.T) {
		stopIdx := scheduleStopIndex()
		if got := stopIdx("L999", "0", "Nonexistent"); got != nil {
			t.Errorf("scheduleStopIndex(missing) = %+v, want nil", got)
		}
		if got := directionTerminus("L999", "0"); got != "" {
			t.Errorf("directionTerminus(missing) = %q, want empty", got)
		}
		if got := directionStopNames("L999", "0"); !reflect.DeepEqual(got, []any{}) {
			t.Errorf("directionStopNames(missing) = %v, want []", got)
		}
		if got := scheduleTripMinutes("L999", "0"); got != nil {
			t.Errorf("scheduleTripMinutes(missing) = %v, want nil", got)
		}
	})

	t.Run("scheduleTripMinutes non-positive travel minutes returns nil", func(t *testing.T) {
		const synthDir = "test-zero-minutes"
		zeroDir := &SchedDirection{
			Schedules:          map[string][]string{},
			DayTravelSec:       map[string]float64{},
			TotalTravelSec:     0,
			TotalTravelMinutes: 0,
		}
		if line := getLineSchedule("1", ""); line != nil && line.Directions != nil {
			line.Directions[synthDir] = zeroDir
			defer delete(line.Directions, synthDir)
		} else {
			prevLegacy := legacyGrid
			prevCache := activeCache
			legacyGrid = &schedGrid{
				lines: map[string]*SchedLine{
					"1": {Directions: map[string]*SchedDirection{synthDir: zeroDir}},
				},
			}
			activeCache = nil
			defer func() {
				legacyGrid = prevLegacy
				activeCache = prevCache
			}()
		}

		if got := scheduleTripMinutes("L1", synthDir); got != nil {
			t.Errorf("scheduleTripMinutes(zero) = %v, want nil", got)
		}
	})
}

func testSamplesToObjs(samples []vehicleSample) []*Obj {
	out := make([]*Obj, len(samples))
	for i, s := range samples {
		o := O(
			"vehicleId", s.vehicleID,
			"lineCode", s.lineCode,
			"direction", s.direction,
			"delayMins", s.delayMins,
			"timestamp", s.timestamp,
			"stopName", s.stopName,
		)
		if s.hasSchedTime {
			o.Set("scheduledTime", s.scheduledTime)
		}
		out[i] = o
	}
	return out
}

func TestTypedAnomalyDetectorsParity(t *testing.T) {
	base := 1700000000000.0
	min := 60000.0

	t.Run("delayJumps parity and input immutability", func(t *testing.T) {
		// Deliberately unsorted, multi-vehicle, includes sentinel delay <= -15, NaN, empty vehicleId, and lowercase lineCode.
		samples := []vehicleSample{
			{vehicleID: "2602", lineCode: "l2", direction: "1", delayMins: 16, timestamp: base + 5*min, stopName: "StopY"},
			{vehicleID: "2601", lineCode: "l1", direction: "0", delayMins: 15, timestamp: base + 6*min, stopName: "StopB"},
			{vehicleID: "2601", lineCode: "L1", direction: "0", delayMins: -15, timestamp: base + 1*min, stopName: "Sentinel"},
			{vehicleID: "", lineCode: "L1", direction: "0", delayMins: 20, timestamp: base + 2*min, stopName: "NoVeh"},
			{vehicleID: "2601", lineCode: "L1", direction: "0", delayMins: 2, timestamp: base + 0*min, stopName: "StopA"},
			{vehicleID: "2601", lineCode: "l1", direction: "0", delayMins: 14, timestamp: base + 3*min, stopName: "StopB"},
			{vehicleID: "2601", lineCode: "L1", direction: "0", delayMins: 16, timestamp: base + 9*min, stopName: "StopC"},
			{vehicleID: "2602", lineCode: "L2", direction: "1", delayMins: 1, timestamp: base + 0*min, stopName: "StopX"},
			{vehicleID: "2601", lineCode: "L1", direction: "0", delayMins: math.NaN(), timestamp: base + 4*min, stopName: "NaNDelay"},
		}
		orig := append([]vehicleSample(nil), samples...)

		got := findDelayJumpsSamples(samples)
		want := findDelayJumps(testSamplesToObjs(samples))
		if string(toJSON(got)) != string(toJSON(want)) {
			t.Fatalf("findDelayJumpsSamples mismatch:\ngot:  %s\nwant: %s", toJSON(got), toJSON(want))
		}
		if len(got) != 2 {
			t.Fatalf("expected 2 delay jumps, got %d: %s", len(got), toJSON(got))
		}
		// Verify input slice was not mutated in place.
		for i := range samples {
			if math.IsNaN(orig[i].delayMins) {
				if !math.IsNaN(samples[i].delayMins) {
					t.Fatalf("sample[%d].delayMins mutated", i)
				}
				continue
			}
			if samples[i] != orig[i] {
				t.Fatalf("sample[%d] mutated: got %+v, want %+v", i, samples[i], orig[i])
			}
		}
	})

	t.Run("tripRelinks parity and input immutability", func(t *testing.T) {
		stopIdx := func(lineCode, direction, stopName any) *StopPos {
			switch strOr(stopName, "") {
			case "Origin":
				return &StopPos{Indexes: []int{0}, LastIndex: 5}
			case "Mid1":
				return &StopPos{Indexes: []int{2}, LastIndex: 5}
			case "Mid2":
				return &StopPos{Indexes: []int{3}, LastIndex: 5}
			case "Mid3":
				return &StopPos{Indexes: []int{4}, LastIndex: 5}
			case "End":
				return &StopPos{Indexes: []int{5}, LastIndex: 5}
			default:
				return nil
			}
		}
		samples := []vehicleSample{
			// Bus 2601: valid mid-route relink (unsorted order).
			{vehicleID: "2601", lineCode: "L1", direction: "0", delayMins: 1, timestamp: base + 6*min, stopName: "Mid3"},
			{vehicleID: "2601", lineCode: "l1", direction: "0", delayMins: 22, timestamp: base + 0*min, stopName: "Mid1"},
			{vehicleID: "2601", lineCode: "L1", direction: "0", delayMins: -18, timestamp: base + 1*min, stopName: "Mid1"},
			{vehicleID: "2601", lineCode: "L1", direction: "0", delayMins: 21, timestamp: base + 2*min, stopName: "Mid2"},
			// Bus 2602: drop at Origin -> excluded when stopIndex != nil.
			{vehicleID: "2602", lineCode: "L1", direction: "0", delayMins: 20, timestamp: base + 0*min, stopName: "Origin"},
			{vehicleID: "2602", lineCode: "L1", direction: "0", delayMins: 1, timestamp: base + 3*min, stopName: "Mid1"},
		}
		orig := append([]vehicleSample(nil), samples...)

		got := findTripRelinksSamples(samples, stopIdx)
		want := findTripRelinks(testSamplesToObjs(samples), stopIdx)
		if string(toJSON(got)) != string(toJSON(want)) {
			t.Fatalf("findTripRelinksSamples mismatch:\ngot:  %s\nwant: %s", toJSON(got), toJSON(want))
		}
		if len(got) != 1 {
			t.Fatalf("expected 1 relink with stopIndex, got %d: %s", len(got), toJSON(got))
		}

		// Also verify nil stopIndex parity.
		gotNil := findTripRelinksSamples(samples, nil)
		wantNil := findTripRelinks(testSamplesToObjs(samples), nil)
		if string(toJSON(gotNil)) != string(toJSON(wantNil)) {
			t.Fatalf("findTripRelinksSamples(nil) mismatch:\ngot:  %s\nwant: %s", toJSON(gotNil), toJSON(wantNil))
		}
		if !reflect.DeepEqual(samples, orig) {
			t.Fatalf("findTripRelinksSamples mutated input slice")
		}
	})

	t.Run("deadheadReturns parity and input immutability", func(t *testing.T) {
		stopIdx := func(lineCode, direction, stopName any) *StopPos {
			dir := jsString(direction)
			if dir == "0" {
				switch strOr(stopName, "") {
				case "S0":
					return &StopPos{Indexes: []int{0}, LastIndex: 10}
				case "S1":
					return &StopPos{Indexes: []int{1}, LastIndex: 10}
				case "S2":
					return &StopPos{Indexes: []int{2}, LastIndex: 10}
				case "S7":
					return &StopPos{Indexes: []int{7}, LastIndex: 10}
				case "S8":
					return &StopPos{Indexes: []int{8}, LastIndex: 10}
				case "S9":
					return &StopPos{Indexes: []int{9}, LastIndex: 10}
				}
			}
			if dir == "1" && strOr(stopName, "") == "Opp1" {
				return &StopPos{Indexes: []int{1}, LastIndex: 10}
			}
			return nil
		}
		tripMins := func(lineCode, direction string) any { return 30.0 }

		// Unsorted, includes empty direction and sentinel delay.
		samples := []vehicleSample{
			{vehicleID: "2669", lineCode: "L8", direction: "0", delayMins: 2, timestamp: base + 14*min, stopName: "S2", hasSchedTime: true},
			{vehicleID: "2669", lineCode: "l8", direction: "0", delayMins: 18, timestamp: base + 0*min, stopName: "S7", hasSchedTime: true},
			{vehicleID: "2669", lineCode: "L8", direction: "", delayMins: 5, timestamp: base + 1*min, stopName: "S8", hasSchedTime: true},
			{vehicleID: "2669", lineCode: "L8", direction: "0", delayMins: -20, timestamp: base + 1*min, stopName: "S8", hasSchedTime: true},
			{vehicleID: "2669", lineCode: "L8", direction: "0", delayMins: 20, timestamp: base + 2*min, stopName: "S8", hasSchedTime: true},
			{vehicleID: "2669", lineCode: "L8", direction: "0", delayMins: 24, timestamp: base + 4*min, stopName: "S9", hasSchedTime: true},
			{vehicleID: "2669", lineCode: "L8", direction: "1", delayMins: 32, timestamp: base + 6*min, stopName: "Opp1", scheduledTime: "10:15", hasSchedTime: true},
			{vehicleID: "2669", lineCode: "L8", direction: "1", delayMins: 35, timestamp: base + 8*min, stopName: "Opp1", scheduledTime: "10:15", hasSchedTime: true},
			{vehicleID: "2669", lineCode: "L8", direction: "0", delayMins: 2, timestamp: base + 10*min, stopName: "S0", hasSchedTime: true},
			{vehicleID: "2669", lineCode: "L8", direction: "0", delayMins: 2, timestamp: base + 12*min, stopName: "S1", hasSchedTime: true},
		}
		orig := append([]vehicleSample(nil), samples...)

		got := findDeadheadReturnsSamples(samples, stopIdx, tripMins)
		want := findDeadheadReturns(testSamplesToObjs(samples), stopIdx, tripMins)
		if string(toJSON(got)) != string(toJSON(want)) {
			t.Fatalf("findDeadheadReturnsSamples mismatch:\ngot:  %s\nwant: %s", toJSON(got), toJSON(want))
		}
		if len(got) != 1 {
			t.Fatalf("expected 1 deadhead return, got %d: %s", len(got), toJSON(got))
		}
		if !reflect.DeepEqual(samples, orig) {
			t.Fatalf("findDeadheadReturnsSamples mutated input slice")
		}
	})
}

func TestScheduleStopIndexMemoization(t *testing.T) {
	ensureIncidentTestSchedules(t)
	ds := getDirectionSchedule("1", "0", "weekday", "")
	if ds == nil || len(ds.Stops) < 3 {
		t.Fatalf("unexpected L1 dir 0 schedule: %v", ds)
	}
	stopName := strOr(ds.Stops[2].Raw.Get("name"), "")

	cache := newStopIndexCache()
	idx := cache.lookup
	first := idx("L1", "0", stopName)
	if first == nil || len(first.Indexes) == 0 {
		t.Fatalf("expected non-nil StopPos for %q", stopName)
	}
	second := idx("L1", "0", stopName)
	if first != second {
		t.Fatalf("expected cached *StopPos pointer reuse, got %p vs %p", first, second)
	}
	// Missing line/direction is cached as nil without panicking.
	if got := idx("L999", "0", stopName); got != nil {
		t.Fatalf("expected nil for missing line, got %+v", got)
	}
	if _, loaded := cache.byDir[stopIndexDirKey{lineCode: "L999", direction: "0"}]; !loaded {
		t.Fatalf("expected missing direction lookup to be cached")
	}
}
