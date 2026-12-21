package main

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestFlightRecorderIngestExclusions(t *testing.T) {
	w := &World{name: "test-fr"}
	fr := newFlightRecorder(w)
	fr.setAutoExtrapolation(false)

	now := float64(nowMs())

	// Must reject nil, missing vehicleId, EST_ prefix, isGhostVehicle, and isTheoretical.
	fr.ingestVehicle(nil)
	fr.ingestVehicle(O("lineCode", "L1", "lat", 41.54, "lon", 2.44))
	fr.ingestVehicle(O("vehicleId", "EST_1_0_1000", "lineCode", "L1", "lat", 41.54, "lon", 2.44, "observedAt", now))
	fr.ingestVehicle(O("vehicleId", "2670", "lineCode", "L1", "lat", 41.54, "lon", 2.44, "isGhostVehicle", true, "observedAt", now))
	fr.ingestVehicle(O("vehicleId", "2671", "lineCode", "L1", "lat", 41.54, "lon", 2.44, "isTheoretical", true, "observedAt", now))

	if fr.vehicles.Len() != 0 {
		t.Fatalf("expected 0 vehicles after excluded ingests, got %d", fr.vehicles.Len())
	}
	if got := fr.getLineVehicles("L1"); len(got) != 0 {
		t.Fatalf("expected 0 line vehicles for L1, got %d", len(got))
	}
	if got := fr.getAllVehicles(); len(got) != 0 {
		t.Fatalf("expected 0 all vehicles, got %d", len(got))
	}
}

func TestFlightRecorderRetainsPhysicalAndDeadReckonedMetadata(t *testing.T) {
	w := &World{name: "test-fr-meta"}
	fr := newFlightRecorder(w)
	fr.setAutoExtrapolation(false)

	obsLive := float64(nowMs() - 10000)

	// 1. Physical live bus with offRoute metadata.
	fr.ingestVehicle(O(
		"vehicleId", "2675",
		"lineId", "1",
		"lineCode", "l1",
		"direction", "0",
		"lat", 41.5412,
		"lon", 2.4455,
		"speedKmh", 22.0,
		"bearing", 90.0,
		"delayMins", 3.0,
		"isRealTime", true,
		"isEstimated", false,
		"observedAt", obsLive,
		"offRoute", true,
		"offRouteM", 95.5,
	))

	if fr.vehicles.Len() != 1 {
		t.Fatalf("expected 1 vehicle, got %d", fr.vehicles.Len())
	}
	lineVehs := fr.getLineVehicles("L1")
	if len(lineVehs) != 1 {
		t.Fatalf("getLineVehicles(L1) len = %d, want 1", len(lineVehs))
	}
	v := lineVehs[0].(*Obj)
	if v.Str("vehicleId") != "2675" || v.Str("lineCode") != "L1" {
		t.Fatalf("unexpected vehicle identity: id=%q lineCode=%q", v.Str("vehicleId"), v.Str("lineCode"))
	}
	if !v.Bool("offRoute") || v.Num("offRouteM") != 95.5 {
		t.Fatalf("offRoute metadata mismatch: offRoute=%v offRouteM=%v", v.Get("offRoute"), v.Get("offRouteM"))
	}
	if v.Num("observedAt") != obsLive {
		t.Fatalf("observedAt = %v, want %v", v.Num("observedAt"), obsLive)
	}
	if v.Bool("isEstimated") {
		t.Fatal("fresh live bus should have isEstimated=false")
	}

	// 2. Dead-reckoned update for the same physical bus must be retained,
	//    mark isEstimated=true, keep offRoute metadata, and NOT overwrite observedAt.
	fr.ingestVehicle(O(
		"vehicleId", "2675",
		"lineId", "1",
		"lineCode", "L1",
		"direction", "0",
		"lat", 41.5418,
		"lon", 2.4460,
		"speedKmh", 20.0,
		"isRealTime", false,
		"isDeadReckoned", true,
		"observedAt", float64(nowMs()), // should NOT replace obsLive because !fresh
		"offRoute", true,
		"offRouteM", 110.0,
	))

	vAfterRaw, ok := fr.vehicles.Get("2675")
	if !ok {
		t.Fatal("physical bus 2675 disappeared after dead-reckoned update")
	}
	vAfter := vAfterRaw.(*Obj)
	if !vAfter.Bool("isEstimated") {
		t.Fatal("dead-reckoned bus must have isEstimated=true")
	}
	if vAfter.Num("observedAt") != obsLive {
		t.Fatalf("dead-reckoned update overwrote observedAt: got %v, want original %v", vAfter.Num("observedAt"), obsLive)
	}
	if !vAfter.Bool("offRoute") || vAfter.Num("offRouteM") != 110.0 {
		t.Fatalf("dead-reckoned offRoute metadata mismatch: offRoute=%v offRouteM=%v", vAfter.Get("offRoute"), vAfter.Get("offRouteM"))
	}

	// 3. New dead-reckoned physical bus ingested directly is also retained with its observedAt.
	obsDR := float64(nowMs() - 20000)
	fr.ingestVehicle(O(
		"vehicleId", "2680",
		"lineId", "1",
		"lineCode", "L1",
		"lat", 41.5450,
		"lon", 2.4500,
		"isRealTime", false,
		"isDeadReckoned", true,
		"observedAt", obsDR,
		"offRoute", false,
		"offRouteM", 88.0, // must be cleared to nil when offRoute is false
	))

	vDRRaw, ok := fr.vehicles.Get("2680")
	if !ok {
		t.Fatal("dead-reckoned physical bus 2680 was not retained")
	}
	vDR := vDRRaw.(*Obj)
	if !vDR.Bool("isEstimated") {
		t.Fatal("dead-reckoned bus 2680 must have isEstimated=true")
	}
	if vDR.Num("observedAt") != obsDR {
		t.Fatalf("bus 2680 observedAt = %v, want %v", vDR.Num("observedAt"), obsDR)
	}
	if vDR.Bool("offRoute") || vDR.Get("offRouteM") != nil {
		t.Fatalf("bus 2680 offRoute should be false/nil, got %v/%v", vDR.Get("offRoute"), vDR.Get("offRouteM"))
	}
	if got := fr.getLineVehicles("L1"); len(got) != 2 {
		t.Fatalf("getLineVehicles(L1) len = %d, want 2", len(got))
	}
}

func TestGetLineStatsSharesConcurrentMisses(t *testing.T) {
	w := newWorld("test")
	fr := newFlightRecorder(w)
	var calls atomic.Int32
	release := make(chan struct{})
	fr.setHistoryGateway(func(op string, args *Obj) (any, error) {
		calls.Add(1)
		<-release
		return O("line", args.Get("lineCode")), nil
	})
	const n = 8
	got := make(chan any, n)
	var entered atomic.Int32
	for range n {
		go func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			entered.Add(1)
			got <- fr.getLineStats("L1", "1")
		}()
	}
	// Every caller has released the lock again: one queries, the rest wait.
	for {
		w.mu.Lock()
		in := entered.Load()
		w.mu.Unlock()
		if in == n {
			break
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	for range n {
		if s := string(toJSON(<-got)); s != `{"line":"L1"}` {
			t.Fatalf("stats = %s", s)
		}
	}
	if c := calls.Load(); c != 1 {
		t.Fatalf("%d history queries for %d concurrent requests, want 1", c, n)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(fr.statsInflight) != 0 {
		t.Fatalf("%d flights left behind", len(fr.statsInflight))
	}
}
