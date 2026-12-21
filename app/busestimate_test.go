package main

import (
	"math"
	"testing"
	"time"
)

func TestEstimateStopPredictionBusRecordsApproachFilterAndAlignment(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 21, 10, 0, 0, 0, madrid)
	route := rtRoute{Code: "L1", Name: "Origin - Terminus", Color: "#123456"}
	// Linear stops along longitude (~1.0 km spacing at lat 41.40, where 0.012 deg lon ≈ 1.00 km).
	prof := &rtLineProfile{
		Code: "L1",
		Directions: []rtLineDirection{{
			DirectionID: 0,
			Headsign:    "Terminus",
			Stops: []rtLineStop{
				{ID: "S0", Name: "Origin", Lat: 41.400, Lon: 2.100},
				{ID: "S1", Name: "Mid One", Lat: 41.400, Lon: 2.112},
				{ID: "S2", Name: "Mid Two", Lat: 41.400, Lon: 2.124},
				{ID: "S3", Name: "Terminus", Lat: 41.400, Lon: 2.136},
			},
		}},
	}
	cum := tmbCumKm(prof.Directions[0].Stops)
	const speedKmh = 18.0 // 0.005 km/s (200 s/km)

	cfg := stopPredictionEstimateCfg{
		agencyID:            "test_op",
		agencyName:          "Test Operator",
		idPrefix:            "TEST_BUS_",
		defaultColor:        "#000000",
		positionSource:      "test_stop_predictions",
		attribution:         "Test Attribution",
		unofficial:          true,
		commercialKmh:       speedKmh,
		dedupKm:             0.4,
		maxEtaSec:           30 * 60,
		obsMaxAge:           5 * time.Minute,
		stoppedThresholdSec: 15,
	}

	t.Run("rejects_undeparted_below_approach_and_keeps_within_approach", func(t *testing.T) {
		// Undeparted: at S1 (cum[1] ≈ 1.0 km), etaSec = 300 s -> backKm = 1.5 km -> busKm ≈ -0.5 km < -0.3 km -> dropped.
		// Approach: at S0 (cum[0] = 0), etaSec = 40 s -> backKm = 0.2 km -> busKm = -0.2 km in [-0.3, 0) -> kept at S0.
		recs := estimateStopPredictionBusRecords(cfg, route, prof, "0", t0, func(_ *rtLineDirection, _ string) []stopPredictionObs {
			return []stopPredictionObs{
				{stopIdx: 1, obsAt: t0, obsEtaSec: 300},
				{stopIdx: 0, obsAt: t0, obsEtaSec: 40},
			}
		})
		if len(recs) != 1 {
			t.Fatalf("expected 1 bus (approach kept, undeparted dropped), got %d", len(recs))
		}
		o := recs[0].toJSON(t0)
		if o == nil {
			t.Fatal("expected non-nil JSON object")
		}
		if o.Str("stopId") != "S0" || o.Str("stopName") != "Origin" || o.Str("toStop") != "Origin" {
			t.Errorf("expected origin stop S0, got stopId=%q stopName=%q toStop=%q", o.Str("stopId"), o.Str("stopName"), o.Str("toStop"))
		}
		if o.Num("lat") != 41.4 || o.Num("lon") != 2.1 {
			t.Errorf("expected clamped coords at stops[0] (41.4, 2.1), got (%v, %v)", o.Num("lat"), o.Num("lon"))
		}
		if o.Str("currentStatus") != "IN_TRANSIT_TO" || o.Num("nextStopEtaSec") != 40 {
			t.Errorf("expected IN_TRANSIT_TO with approach nextStopEtaSec=40, got status=%q eta=%v", o.Str("currentStatus"), o.Num("nextStopEtaSec"))
		}
	})

	t.Run("multi_stop_back_projection_aligns_next_stop_and_ages_accurately", func(t *testing.T) {
		// Sampled at S3 (cum[3] ≈ 3.0 km) with obsEtaSec=460s observed 10s ago -> remSec=450s -> backKm=2.25 km -> busKm ≈ 0.75 km.
		// Immediate next stop is S1 (cum[1] ≈ 1.0 km), NOT S3!
		obsAt := t0.Add(-10 * time.Second)
		recs := estimateStopPredictionBusRecords(cfg, route, prof, "0", t0, func(_ *rtLineDirection, _ string) []stopPredictionObs {
			return []stopPredictionObs{
				{stopIdx: 3, obsAt: obsAt, obsEtaSec: 460},
			}
		})
		if len(recs) != 1 {
			t.Fatalf("expected 1 bus, got %d", len(recs))
		}
		o := recs[0].toJSON(t0)
		if o == nil {
			t.Fatal("expected non-nil JSON object")
		}
		if o.Str("stopId") != "S1" || o.Str("stopName") != "Mid One" || o.Str("toStop") != "Mid One" {
			t.Fatalf("expected immediate next stop S1/Mid One, got stopId=%q stopName=%q toStop=%q", o.Str("stopId"), o.Str("stopName"), o.Str("toStop"))
		}
		busKm := cum[3] - (450.0/3600.0)*speedKmh
		wantEta := jsRound(((cum[1] - busKm) / speedKmh) * 3600.0)
		if math.Abs(o.Num("nextStopEtaSec")-wantEta) > 1 {
			t.Fatalf("nextStopEtaSec=%v, want ~%v (not distant 450s)", o.Num("nextStopEtaSec"), wantEta)
		}
		if o.Num("predictionAgeSec") != 10 {
			t.Fatalf("predictionAgeSec=%v, want 10", o.Num("predictionAgeSec"))
		}

		// Aging +5s increments predictionAgeSec to 15 and decrements nextStopEtaSec by 5 without mutating base *Obj.
		o5 := recs[0].toJSON(t0.Add(5 * time.Second))
		if o5 == nil {
			t.Fatal("expected non-nil aged JSON at +5s")
		}
		if o5.Num("predictionAgeSec") != 15 || math.Abs(o5.Num("nextStopEtaSec")-(wantEta-5)) > 1 {
			t.Errorf("at +5s: age=%v eta=%v, want 15 / %v", o5.Num("predictionAgeSec"), o5.Num("nextStopEtaSec"), wantEta-5)
		}
		if recs[0].base.Num("predictionAgeSec") != 10 || math.Abs(recs[0].base.Num("nextStopEtaSec")-wantEta) > 1 {
			t.Errorf("base *Obj mutated during read-time aging")
		}

		// Past elapsed grace (-30s below aligned nextStopEtaSec) -> dropped.
		droppedAt := t0.Add(time.Duration(wantEta+35) * time.Second)
		if oDropped := recs[0].toJSON(droppedAt); oDropped != nil {
			t.Errorf("expected nil after elapsed grace, got %s", toJSON(oDropped))
		}
	})

	t.Run("stopped_at_sets_zero_eta_and_keyed_dedup_preserves_metadata", func(t *testing.T) {
		ramp := true
		keyedCfg := cfg
		keyedCfg.unofficial = false
		keyedCfg.dedupKm = 0
		recs := estimateStopPredictionBusRecords(keyedCfg, route, prof, "0", t0, func(_ *rtLineDirection, dirStr string) []stopPredictionObs {
			return []stopPredictionObs{
				{stopIdx: 2, obsAt: t0, obsEtaSec: 10, dedupKey: dirStr + "\x00B2", vehicleID: "B2", dest: "Custom Dest", wheelchair: &ramp},
				{stopIdx: 3, obsAt: t0, obsEtaSec: 210, dedupKey: dirStr + "\x00B2", vehicleID: "B2"},
				{stopIdx: 2, obsAt: t0, obsEtaSec: 120, dedupKey: dirStr + "\x00B1", vehicleID: "B1"},
			}
		})
		if len(recs) != 2 {
			t.Fatalf("expected 2 deduplicated keyed buses, got %d", len(recs))
		}
		b1 := recs[0].toJSON(t0)
		b2 := recs[1].toJSON(t0)
		if b1.Str("vehicleId") != "B1" || b2.Str("vehicleId") != "B2" {
			t.Fatalf("expected sorted keyed order [B1, B2], got [%q, %q]", b1.Str("vehicleId"), b2.Str("vehicleId"))
		}
		if b2.Str("currentStatus") != "STOPPED_AT" || b2.Num("nextStopEtaSec") != 0 || b2.Str("stopId") != "S2" {
			t.Errorf("expected B2 STOPPED_AT S2 with eta 0, got %s", toJSON(b2))
		}
		if b2.Str("destination") != "Custom Dest" || b2.Get("wheelchairAccessible") != true {
			t.Errorf("expected Custom Dest and wheelchairAccessible=true, got %s", toJSON(b2))
		}
		if b2.find("unofficial") >= 0 {
			t.Errorf("expected unofficial omitted when cfg.unofficial=false, got %v", b2.Get("unofficial"))
		}
	})
}
