package main

import (
	"fmt"
	"math"
	"testing"
)

func TestSummariseRunPatterns(t *testing.T) {
	mk := func(delays ...float64) []*runStop {
		out := make([]*runStop, len(delays))
		for i, d := range delays {
			out[i] = &runStop{
				stopName:  fmt.Sprintf("Stop %d", i),
				time:      fmt.Sprintf("10:%02d:00", i),
				delayMins: d,
				direction: "0",
				towards:   "Centre",
			}
		}
		return out
	}

	cases := []struct {
		name        string
		seg         []*runStop
		wantPattern string
		wantCount   float64
	}{
		{"none", nil, "none", 0},
		{"isolated", mk(12), "isolated", 1},
		{"sustained", mk(10, 12, 14, 11), "sustained", 4},
		{"building", mk(1, 3, 6, 9), "building", 4},
		{"recovering", mk(12, 8, 4, 2), "recovering", 4},
		{"variable", mk(2, 8, 3, 4), "variable", 4},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := summariseRun(tc.seg)
			if got.Str("pattern") != tc.wantPattern {
				t.Errorf("pattern = %q, want %q (obj=%s)", got.Str("pattern"), tc.wantPattern, toJSON(got))
			}
			if got.Num("stopCount") != tc.wantCount {
				t.Errorf("stopCount = %v, want %v", got.Num("stopCount"), tc.wantCount)
			}
			if len(tc.seg) > 0 {
				if got.Str("fromTime") != tc.seg[0].time || got.Str("toTime") != tc.seg[len(tc.seg)-1].time {
					t.Errorf("unexpected time bounds: %s", toJSON(got))
				}
			}
		})
	}
}

func TestTraceDelayOriginEventsPhantomsAndCap(t *testing.T) {
	t.Run("guard returns nil", func(t *testing.T) {
		stops := []*runStop{
			{stopName: "A", delayMins: 3},
			{stopName: "B", delayMins: 10, phantom: true},
		}
		if o, _ := traceDelayOrigin(stops, -1, 0); o != nil {
			t.Fatalf("expected nil for clickedIdx=-1, got %s", toJSON(o))
		}
		if o, _ := traceDelayOrigin(stops, 0, 0); o != nil {
			t.Fatalf("expected nil for delay < serviceDelayMins, got %s", toJSON(o))
		}
		if o, _ := traceDelayOrigin(stops, 1, 0); o != nil {
			t.Fatalf("expected nil for phantom clicked stop, got %s", toJSON(o))
		}
	})

	t.Run("at_stop between turn and phantom break", func(t *testing.T) {
		stops := []*runStop{
			// idx 0: on-time anchor (<= 3)
			{stopName: "S0", towards: "Nord", time: "10:00:00", lastTime: "10:00:30", firstDelay: 1, delayMins: 2},
			// idx 1: at_stop growth with prev!=nil: prev.delay=2, firstDelay=4 (>3), delayMins=10 -> growth=8, (10-4)*2=12 >= 8 -> at_stop
			{stopName: "S1", time: "10:02:00", lastTime: "10:08:00", firstDelay: 4, delayMins: 10},
			// idx 2: between growth: prev.delay=10, firstDelay=15, delayMins=16 -> growth=6, (16-15)*2=2 < 6 -> between
			{stopName: "S2", time: "10:15:00", lastTime: "10:16:00", firstDelay: 15, delayMins: 16},
			// idx 3: turn growth (newTrip=true): prev.delay=16, delayMins=21 -> growth=5 -> turn
			{stopName: "S3", time: "10:25:00", lastTime: "10:26:00", firstDelay: 20, delayMins: 21, newTrip: true},
			// idx 4: phantom stop resets prev=nil (ignored by origin trace)
			{stopName: "Ghost", time: "10:30:00", lastTime: "10:31:00", firstDelay: 40, delayMins: 40, phantom: true},
			// idx 5: after phantom, prev==nil -> at_stop using firstDelay -> delayMins (21 -> 30, growth=9)
			{stopName: "S4", time: "10:35:00", lastTime: "10:43:00", firstDelay: 21, delayMins: 30, newTrip: true},
		}

		origin, from := traceDelayOrigin(stops, 5, 5)
		if origin == nil || from != 0 {
			t.Fatalf("traceDelayOrigin = (%v, %d), want non-nil and from=0", origin, from)
		}
		if !stops[0].originStart {
			t.Errorf("expected stops[0].originStart = true")
		}
		if origin.Num("tripsBefore") != 2 {
			t.Errorf("tripsBefore = %v, want 2", origin.Num("tripsBefore"))
		}
		onTime := asObj(origin.Get("onTime"))
		if onTime == nil || onTime.Str("stopName") != "S0" || onTime.Num("delayMins") != 1 {
			t.Errorf("unexpected onTime: %s", toJSON(onTime))
		}

		// 4 growth events occurred (S1:+8 at_stop, S2:+6 between, S3:+5 turn, S4:+9 at_stop).
		// maxOriginEvents=3 keeps top 3 by growth: S4(+9), S1(+8), S2(+6),
		// then orders them chronologically: S1, S2, S4.
		evs := listOf(origin.Get("events"))
		if len(evs) != maxOriginEvents {
			t.Fatalf("expected %d events, got %d: %s", maxOriginEvents, len(evs), toJSON(origin))
		}
		want := []struct {
			stop, kind string
			growth     float64
		}{
			{"S1", "at_stop", 8},
			{"S2", "between", 6},
			{"S4", "at_stop", 9},
		}
		for i, w := range want {
			e := asObj(evs[i])
			if e.Str("stopName") != w.stop || e.Str("kind") != w.kind || e.Num("growth") != w.growth {
				t.Errorf("event[%d] = %s, want stop=%s kind=%s growth=%v", i, toJSON(e), w.stop, w.kind, w.growth)
			}
		}
		if stops[1].delayGrowth != 8 || stops[2].delayGrowth != 6 || stops[3].delayGrowth != 0 || stops[5].delayGrowth != 9 {
			t.Errorf("unexpected stop delayGrowth annotations: S1=%v S2=%v S3=%v S4=%v",
				stops[1].delayGrowth, stops[2].delayGrowth, stops[3].delayGrowth, stops[5].delayGrowth)
		}
	})

	t.Run("turn event retained and no onTime fallback", func(t *testing.T) {
		stops := []*runStop{
			// Leading phantom is skipped when finding fallback `from`.
			{stopName: "PhantomLead", time: "09:50:00", lastTime: "09:51:00", firstDelay: 25, delayMins: 25, phantom: true},
			// Already late from the start (no onTimeIdx).
			{stopName: "A", time: "10:00:00", lastTime: "10:01:00", firstDelay: 8, delayMins: 8},
			// Turn event with +7 growth.
			{stopName: "B", time: "10:15:00", lastTime: "10:16:00", firstDelay: 15, delayMins: 15, newTrip: true},
		}
		origin, from := traceDelayOrigin(stops, 2, 2)
		if origin == nil || from != 1 {
			t.Fatalf("traceDelayOrigin = (%v, %d), want non-nil and from=1", origin, from)
		}
		if origin.Get("onTime") != nil {
			t.Errorf("expected nil onTime when bus never on time, got %v", origin.Get("onTime"))
		}
		evs := listOf(origin.Get("events"))
		if len(evs) != 1 {
			t.Fatalf("expected 1 turn event, got %s", toJSON(origin))
		}
		e := asObj(evs[0])
		if e.Str("kind") != "turn" || e.Str("previousStop") != "A" || e.Num("fromDelay") != 8 || e.Num("toDelay") != 15 || e.Num("growth") != 7 {
			t.Errorf("unexpected turn event: %s", toJSON(e))
		}
	})
}

func TestBuildIncidentRunAndHelpers(t *testing.T) {
	// jsSlice ASCII & non-ASCII (UTF-16) edge cases.
	if got := jsSlice("2026-11-10 10:15:00", 11, 19); got != "10:15:00" {
		t.Errorf("jsSlice ASCII = %q, want 10:15:00", got)
	}
	if got := jsSlice("abc", 5, 2); got != "" {
		t.Errorf("jsSlice out-of-bounds = %q, want empty", got)
	}
	if got := jsSlice("Mataró🚌Bus", 5, 8); got != "ó🚌" {
		t.Errorf("jsSlice UTF-16 = %q, want ó🚌", got)
	}
	if got := jsSlice("Mataró", 10, 2); got != "" {
		t.Errorf("jsSlice UTF-16 reversed = %q, want empty", got)
	}

	stopOrder := map[string]int{
		"0|S0": 0, "0|S1": 1, "0|S2": 2, "0|S3": 3, "0|S4": 4, "0|S5": 5,
		"1|R0": 0, "1|R1": 1, "1|R2": 2, "1|R3": 3, "1|R4": 4, "1|R5": 5,
	}
	stopIdxFn := func(lineCode, direction, stopName any) *StopPos {
		k := dirString(direction) + "|" + strOr(stopName, "")
		idx, ok := stopOrder[k]
		if !ok {
			return nil
		}
		return &StopPos{Indexes: []int{idx}, LastIndex: 5}
	}
	dirStopsFn := func(lineCode, direction any) []any {
		if dirString(direction) == "1" {
			return []any{"R0", "R1", "R2", "R3", "R4", "R5"}
		}
		return []any{"S0", "S1", "S2", "S3", "S4", "S5"}
	}
	towardsFn := func(lineCode, direction any) string {
		if dirString(direction) == "1" {
			return "R5"
		}
		return "S5"
	}

	// Build rows out of order + nil/NaN rows + duplicate stop samples + deadhead + jumpedBack + joinedMidRoute.
	rows := []*Obj{
		nil,
		O("timestamp", math.NaN(), "delayMins", 5.0),
		// Trip 1 (dir 0): S1 -> S4 (two samples at S4 merged)
		O("timestamp", 2000.0, "delayMins", 10.0, "lineCode", "L1", "direction", "0", "stopName", "S4",
			"formattedDate", "2026-11-10 10:02:00", "isRealTime", false),
		O("timestamp", 1000.0, "delayMins", 1.0, "lineCode", "L1", "direction", "0", "stopName", "S1",
			"formattedDate", "2026-11-10 10:01:00", "isRealTime", true),
		O("timestamp", 2500.0, "delayMins", 12.0, "lineCode", "L1", "direction", "0", "stopName", "S4",
			"formattedDate", "2026-11-10 10:02:30", "isRealTime", true,
			"scheduledTime", "09:50", "actualTime", "10:02", "timesProvenance", "observed"),
		// Trip 2 (dir 0): jump back >= 3 stops (S4 idx 4 -> S0 idx 0) -> newTrip
		O("timestamp", 3000.0, "delayMins", 14.0, "lineCode", "L1", "direction", "0", "stopName", "S0",
			"formattedDate", "2026-11-10 10:05:00", "isRealTime", true),
		// Trip 3 (dir 1): directionChanged at R4 (idx 4 >= 3) followed by R5 (same trip) -> joinedMidRoute
		O("timestamp", 4000.0, "delayMins", 2.0, "lineCode", "L1", "direction", "1", "stopName", "R4",
			"formattedDate", "2026-11-10 10:10:00", "isRealTime", true),
		O("timestamp", 4500.0, "delayMins", 2.0, "lineCode", "L1", "direction", "1", "stopName", "R5",
			"formattedDate", "2026-11-10 10:11:00", "isRealTime", true),
		// Phantom deadhead stop at ts=5000, followed by real stop at ts=6000
		O("timestamp", 5000.0, "delayMins", 30.0, "lineCode", "L1", "direction", "0", "stopName", "S2",
			"formattedDate", "2026-11-10 10:15:00"),
		O("timestamp", 6000.0, "delayMins", 1.0, "lineCode", "L1", "direction", "0", "stopName", "S0",
			"formattedDate", "2026-11-10 10:20:00"),
	}

	run := buildIncidentRun(rows, IncidentRunOpts{
		ClickedStop:    "s4", // case/accent folded match
		ClickedFrom:    2000.0,
		ClickedTo:      2600.0,
		Towards:        towardsFn,
		StopIndex:      stopIdxFn,
		DirectionStops: dirStopsFn,
		Deadheads: []*Obj{
			O("lineCode", "L1", "phantomFromTs", 4900.0, "phantomToTs", 5100.0, "kind", "deadhead"),
		},
		ShowFrom: 3500.0, // must pull back to preserve clickedIdx / originFrom
	})

	if len(run.Stops) != 7 {
		t.Fatalf("expected 7 consolidated stops, got %d", len(run.Stops))
	}
	// Verify S4 merge
	s4 := run.Stops[1]
	if s4.sampleCount != 2 || !s4.isRealTime || s4.scheduledTime != "09:50" || s4.lastTime != "10:02:30" || !s4.isClicked {
		t.Fatalf("unexpected merged S4 stop: %s", toJSON(s4.toObj()))
	}
	// Verify jumpedBack split on S0 (idx 2)
	if !run.Stops[2].newTrip || run.Stops[2].directionChanged {
		t.Errorf("expected jumpedBack newTrip without directionChanged on stops[2]")
	}
	// Verify joinedMidRoute on R4 (idx 3)
	jm := run.Stops[3].joinedMidRoute
	if jm == nil || jm.Num("skippedCount") != 4 || jm.Str("firstSkipped") != "R0" || jm.Str("lastSkipped") != "R3" {
		t.Fatalf("unexpected joinedMidRoute: %s", toJSON(jm))
	}
	// Verify phantom deadhead stop (idx 5) and post-phantom newTrip (idx 6)
	if !run.Stops[5].phantom || run.Stops[5].phantomKind != "deadhead" || !run.Stops[6].newTrip {
		t.Errorf("unexpected phantom transition: stops[5]=%s stops[6]=%s", toJSON(run.Stops[5].toObj()), toJSON(run.Stops[6].toObj()))
	}
	// Verify toObj() serialization
	obj := run.toObj()
	if len(listOf(obj.Get("stops"))) != 7 || len(listOf(obj.Get("trips"))) == 0 || obj.Get("origin") == nil {
		t.Fatalf("unexpected IncidentRun.toObj(): %s", toJSON(obj))
	}

	// Verify maxRunStops (150) windowing when >150 distinct stops are passed.
	many := make([]*Obj, 170)
	for i := 0; i < 170; i++ {
		many[i] = O(
			"timestamp", float64(i*1000),
			"delayMins", 8.0,
			"lineCode", "L1",
			"direction", "0",
			"stopName", fmt.Sprintf("Stop-%d", i),
			"formattedDate", "2026-11-10 10:00:00",
		)
	}
	capped := buildIncidentRun(many, IncidentRunOpts{
		ClickedStop: "Stop-160",
		ClickedFrom: 160000.0,
		ClickedTo:   160000.0,
	})
	if len(capped.Stops) != maxRunStops {
		t.Fatalf("expected capped stops length %d, got %d", maxRunStops, len(capped.Stops))
	}
}

func TestBuildIncidentRunFiltersSentinelDelays(t *testing.T) {
	t.Run("drops -99 and -15 sentinels and preserves sustained pattern without bogus origin jump", func(t *testing.T) {
		rows := []*Obj{
			O("timestamp", 1000.0, "delayMins", -99.0, "lineCode", "L1", "direction", "0", "stopName", "S0", "formattedDate", "2026-11-10 10:00:00"),
			O("timestamp", 2000.0, "delayMins", -15.0, "lineCode", "L1", "direction", "0", "stopName", "S1", "formattedDate", "2026-11-10 10:02:00"),
			O("timestamp", 3000.0, "delayMins", 8.0, "lineCode", "L1", "direction", "0", "stopName", "S2", "formattedDate", "2026-11-10 10:04:00"),
			O("timestamp", 4000.0, "delayMins", 9.0, "lineCode", "L1", "direction", "0", "stopName", "S3", "formattedDate", "2026-11-10 10:06:00"),
			O("timestamp", 5000.0, "delayMins", 10.0, "lineCode", "L1", "direction", "0", "stopName", "S4", "formattedDate", "2026-11-10 10:08:00"),
			O("timestamp", 6000.0, "delayMins", 10.0, "lineCode", "L1", "direction", "0", "stopName", "S5", "formattedDate", "2026-11-10 10:10:00"),
		}

		run := buildIncidentRun(rows, IncidentRunOpts{
			ClickedStop: "S4",
			ClickedFrom: 5000.0,
			ClickedTo:   5000.0,
		})

		if len(run.Stops) != 4 {
			t.Fatalf("expected 4 stops after dropping sentinels, got %d", len(run.Stops))
		}
		for _, s := range run.Stops {
			if s.delayMins <= validDelayMin {
				t.Errorf("leaked sentinel delay %v at stop %s", s.delayMins, s.stopName)
			}
		}
		if got := run.Summary.Str("pattern"); got != "sustained" {
			t.Errorf("summary.pattern = %q, want sustained", got)
		}
		if got := run.Summary.Num("stopCount"); got != 4 {
			t.Errorf("summary.stopCount = %v, want 4", got)
		}
		if got := run.Summary.Num("minDelay"); got != 8 {
			t.Errorf("summary.minDelay = %v, want 8", got)
		}
		if run.Origin != nil {
			if run.Origin.Get("onTime") != nil {
				t.Errorf("expected nil origin.onTime, got %s", toJSON(run.Origin.Get("onTime")))
			}
			if evs := listOf(run.Origin.Get("events")); len(evs) != 0 {
				t.Errorf("expected 0 origin events, got %d: %s", len(evs), toJSON(evs))
			}
		}
	})

	t.Run("retains valid early arrivals (-14.9 and -2) while dropping <= -15", func(t *testing.T) {
		rows := []*Obj{
			O("timestamp", 1000.0, "delayMins", -99.0, "lineCode", "L1", "direction", "0", "stopName", "S0", "formattedDate", "2026-11-10 10:00:00"),
			O("timestamp", 2000.0, "delayMins", -15.0, "lineCode", "L1", "direction", "0", "stopName", "S1", "formattedDate", "2026-11-10 10:02:00"),
			O("timestamp", 3000.0, "delayMins", -14.9, "lineCode", "L1", "direction", "0", "stopName", "S2", "formattedDate", "2026-11-10 10:04:00"),
			O("timestamp", 4000.0, "delayMins", -2.0, "lineCode", "L1", "direction", "0", "stopName", "S3", "formattedDate", "2026-11-10 10:06:00"),
			O("timestamp", 5000.0, "delayMins", 8.0, "lineCode", "L1", "direction", "0", "stopName", "S4", "formattedDate", "2026-11-10 10:08:00"),
		}

		run := buildIncidentRun(rows, IncidentRunOpts{
			ClickedStop: "S4",
			ClickedFrom: 5000.0,
			ClickedTo:   5000.0,
		})

		if len(run.Stops) != 3 {
			t.Fatalf("expected 3 stops (-14.9, -2, 8), got %d", len(run.Stops))
		}
		wantDelays := []float64{-14.9, -2.0, 8.0}
		for i, want := range wantDelays {
			if run.Stops[i].delayMins != want {
				t.Errorf("stops[%d].delayMins = %v, want %v", i, run.Stops[i].delayMins, want)
			}
		}
	})
}
