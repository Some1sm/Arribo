package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func legacyCountSlice(vehicles []any) feedVehicleCounts {
	var c feedVehicleCounts
	c.Total = len(vehicles)
	for _, item := range vehicles {
		o, _ := item.(*Obj)
		if o == nil {
			continue
		}
		if truthy(o.Get("isRealTime")) && !truthy(o.Get("isEstimated")) {
			c.LiveGps++
		} else {
			c.Estimated++
		}
	}
	return c
}

func setupFeedSummaryTestEnv(t testing.TB, now time.Time, scale int) (*Server, *movSnapshot) {
	t.Helper()
	if scale < 1 {
		scale = 1
	}

	prevRT := rtLivePollers.Load()
	prevMov := movLive.Load()
	prevAmb := ambVehLive.Load()
	prevSag := sagalesLive.Load()
	prevGir := gironaFleetLive.Load()
	prevLle := lleidaFleetLive.Load()
	prevNap := movNapFleetLive.Load()
	prevReus := reusFleetLive.Load()

	t.Cleanup(func() {
		rtLivePollers.Store(prevRT)
		movLive.Store(prevMov)
		ambVehLive.Store(prevAmb)
		sagalesLive.Store(prevSag)
		gironaFleetLive.Store(prevGir)
		lleidaFleetLive.Store(prevLle)
		movNapFleetLive.Store(prevNap)
		reusFleetLive.Store(prevReus)
		ambCatalogCacheMu.Lock()
		ambCatalogCache = nil
		ambCatalogCacheMu.Unlock()
	})

	// 1. Rail feeds (Rodalies + FGC): 120 * scale vehicles total
	rodaliesVehs := make([]rtVehicle, 0, 80*scale)
	for i := 0; i < 80*scale; i++ {
		d := int32((i % 7) * 60)
		rodaliesVehs = append(rodaliesVehs, rtVehicle{
			VehicleID:              fmt.Sprintf("R-%d", i),
			LineCode:               fmt.Sprintf("R%d", (i%4)+1),
			Lat:                    41.38 + float64(i%40)*0.005,
			Lon:                    2.15 + float64(i%40)*0.005,
			ObservedAt:             now.Add(-20 * time.Second).Unix(),
			HasDelayFromTripUpdate: true,
			DelaySec:               &d,
		})
	}
	fgcVehs := make([]rtVehicle, 0, 40*scale)
	for i := 0; i < 40*scale; i++ {
		fgcVehs = append(fgcVehs, rtVehicle{
			VehicleID:  fmt.Sprintf("FGC-%d", i),
			LineCode:   "S1",
			Lat:        41.40 + float64(i%20)*0.004,
			Lon:        2.10 + float64(i%20)*0.004,
			ObservedAt: now.Add(-45 * time.Second).Unix(),
		})
	}
	pRod := &rtPoller{src: rtSource{AgencyID: "renfe_rodalies"}}
	pRod.snap.Store(&rtSnapshot{
		FetchedAt:     now.Add(-10 * time.Second),
		FeedTimestamp: uint64(now.Add(-15 * time.Second).Unix()),
		Vehicles:      rodaliesVehs,
	})
	pFgc := &rtPoller{src: rtSource{AgencyID: "fgc"}}
	pFgc.snap.Store(&rtSnapshot{
		FetchedAt:     now.Add(-25 * time.Second),
		FeedTimestamp: uint64(now.Add(-30 * time.Second).Unix()),
		Vehicles:      fgcVehs,
	})
	pollers := []*rtPoller{pRod, pFgc}
	rtLivePollers.Store(&pollers)

	// 2. Moventis static + predictions (7 lines, 2 directions each)
	lineIDs := []int{53, 59, 60, 61, 62, 63, 64}
	lineCodes := []string{"C-10", "C-30", "E11.1", "E11.2", "551", "553", ""}
	movSt := &movStatic{
		FetchedAt: now.Add(-10 * time.Minute),
		Lines:     map[int]movLine{},
		Routes:    map[int][]movRoute{},
	}
	preds := map[[3]int]movPrediction{}
	for idx, id := range lineIDs {
		code := lineCodes[idx]
		movSt.Lines[id] = movLine{ID: id, Code: code, Name: "Line " + code}
		baseLat := 41.50 + float64(idx)*0.01
		baseLon := 2.40 + float64(idx)*0.01
		for tr := 1; tr <= 2; tr++ {
			stops := make([]movStop, 0, 6)
			for sIdx := 0; sIdx < 6; sIdx++ {
				stops = append(stops, movStop{
					ID:   sIdx + 1,
					Name: fmt.Sprintf("Stop %d", sIdx+1),
					Lat:  baseLat + float64(sIdx)*0.005 + float64(tr-1)*0.0005,
					Lon:  baseLon + float64(sIdx)*0.005,
					Km:   float64(sIdx) * 0.8,
				})
			}
			movSt.Routes[id] = append(movSt.Routes[id], movRoute{
				LineID:   id,
				Trayecto: tr,
				Desc:     fmt.Sprintf("Dir %d", tr),
				Dest:     fmt.Sprintf("Dest %d", tr),
				Stops:    stops,
			})
			// Create 2 distinct buses per route via countdown drop
			preds[[3]int{id, tr, 2}] = movPrediction{LineID: id, Trayecto: tr, StopID: 2, EtaSec: []float64{90}, At: now.Add(-10 * time.Second)}
			preds[[3]int{id, tr, 3}] = movPrediction{LineID: id, Trayecto: tr, StopID: 3, EtaSec: []float64{240}, At: now.Add(-10 * time.Second)}
			preds[[3]int{id, tr, 4}] = movPrediction{LineID: id, Trayecto: tr, StopID: 4, EtaSec: []float64{60}, At: now.Add(-10 * time.Second)}
			preds[[3]int{id, tr, 5}] = movPrediction{LineID: id, Trayecto: tr, StopID: 5, EtaSec: []float64{180}, At: now.Add(-10 * time.Second)}
		}
	}
	movP := &movPoller{}
	movSnap := &movSnapshot{
		Static: movSt,
		Preds:  preds,
		Lines:  lineIDs,
		Stats:  movStats{Requests: 42, LastOK: now.Add(-5 * time.Second)},
	}
	movP.snap.Store(movSnap)
	movLive.Store(movP)

	// 3. AMB poller: Moventis-followed lines (including live, extrapolated, expired, stationary layover, stationary drop)
	// plus 180 * scale catalog buses
	ambByLine := map[string][]ambVeh{
		"c10": {
			// Live GPS matching stop 2 (dedups estimated bus)
			{Line: "C-10", Dir: 1, Lat: 41.504, Lon: 2.404, VehID: "M1", ObservedAt: now.Add(-15 * time.Second), SpeedKmh: 30},
			// Extrapolated carry-over (age between ambVehMaxAge and ambVehCarryMax)
			{Line: "C-10", Dir: 2, Lat: 41.5105, Lon: 2.410, VehID: "M2", ObservedAt: now.Add(-ambVehMaxAge - 30*time.Second), MoveAt: now.Add(-ambVehMaxAge - 40*time.Second), SpeedKmh: 28},
			// Expired (> ambVehCarryMax) -> dropped
			{Line: "C-10", Dir: 1, Lat: 41.515, Lon: 2.415, VehID: "M3", ObservedAt: now.Add(-ambVehCarryMax - 30*time.Second)},
			// Stationary at terminal layover (> 2 min at stop 1) -> kept as live
			{Line: "C-10", Dir: 1, Lat: 41.500, Lon: 2.400, VehID: "M4", ObservedAt: now.Add(-10 * time.Second), MoveAt: now.Add(-5 * time.Minute)},
			// Stationary mid-route (> 12 min) -> dropped
			{Line: "C-10", Dir: 1, Lat: 41.515, Lon: 2.415, VehID: "M5", ObservedAt: now.Add(-10 * time.Second), MoveAt: now.Add(-15 * time.Minute)},
		},
		"c30": {
			// Live GPS behind an ahead estimated bus on C-30 (triggers ahead-km dedup)
			{Line: "C-30", Dir: 1, Lat: 41.512, Lon: 2.412, VehID: "M6", ObservedAt: now.Add(-20 * time.Second), SpeedKmh: 25},
		},
	}
	// Catalog AMB buses: 180 * scale fresh + 10 stale
	catVehs := make([]ambVeh, 0, 180*scale+10)
	for i := 0; i < 180*scale; i++ {
		catVehs = append(catVehs, ambVeh{
			Line:       "L80",
			Dir:        (i % 2) + 1,
			Lat:        41.35 + float64(i%50)*0.003,
			Lon:        2.05 + float64(i%50)*0.003,
			VehID:      fmt.Sprintf("AMB-%d", i),
			ObservedAt: now.Add(-time.Duration(i%60) * time.Second),
		})
	}
	for i := 0; i < 10; i++ {
		catVehs = append(catVehs, ambVeh{
			Line:       "L80",
			Dir:        1,
			Lat:        41.36,
			Lon:        2.06,
			VehID:      fmt.Sprintf("AMB-STALE-%d", i),
			ObservedAt: now.Add(-ambVehMaxAge - 30*time.Second),
		})
	}
	ambByLine["l80"] = catVehs
	ambP := &ambVehPoller{}
	ambP.snap.Store(&ambVehSnapshot{At: now.Add(-5 * time.Second), ByLine: ambByLine})
	ambVehLive.Store(ambP)

	// 4. Sagalés: 80 * scale fresh + 5 stale + 2 zero-ObservedMs
	sagP := &sagalesPoller{
		lineIDs: []int{101, 102},
		lines: map[int]*sagalesLineMeta{
			101: {Name: "Sag 101", Color: "#007a5a", TextColor: "#ffffff"},
			102: {Name: "Sag 102", Color: "#007a5a", TextColor: "#ffffff"},
		},
		buses: map[string][]sagalesBus{},
	}
	for i := 0; i < 80*scale; i++ {
		rid := 101 + (i % 2)
		dir := (i / 2) % 2
		key := fmt.Sprintf("%d:%d", rid, dir)
		sagP.buses[key] = append(sagP.buses[key], sagalesBus{
			VehicleID:  fmt.Sprintf("SAG-%d", i),
			LineCode:   fmt.Sprintf("S%d", rid),
			RouteID:    rid,
			DirID:      dir,
			Lat:        41.55 + float64(i%30)*0.004,
			Lon:        2.25 + float64(i%30)*0.004,
			ObservedMs: now.Add(-time.Duration(i%90) * time.Second).UnixMilli(),
		})
	}
	for i := 0; i < 5; i++ {
		sagP.buses["101:0"] = append(sagP.buses["101:0"], sagalesBus{
			VehicleID:  fmt.Sprintf("SAG-STALE-%d", i),
			LineCode:   "S101",
			Lat:        41.56,
			Lon:        2.26,
			ObservedMs: now.Add(-time.Duration(sagalesStaleSec+60) * time.Second).UnixMilli(),
		})
	}
	sagP.buses["102:1"] = append(sagP.buses["102:1"],
		sagalesBus{VehicleID: "SAG-ZERO-1", LineCode: "S102", Lat: 41.57, Lon: 2.27, ObservedMs: 0},
		sagalesBus{VehicleID: "SAG-ZERO-2", LineCode: "S102", Lat: 41.57, Lon: 2.27, ObservedMs: -1},
	)
	sagalesLive.Store(sagP)

	// 5. Regional snapshot fleets: Girona (30*scale), Lleida (30*scale), MovNap (40*scale), Reus (20*scale)
	mkSnapVehs := func(prefix string, n int, baseLat, baseLon float64, obsAt time.Time, maxAge time.Duration) []estimatedBusRecord {
		out := make([]estimatedBusRecord, 0, n)
		for i := 0; i < n; i++ {
			isRT := i%3 == 0
			etaSec := float64(60 + (i%12)*60)
			o := O(
				"id", fmt.Sprintf("%s-%d", prefix, i),
				"lat", baseLat+float64(i%20)*0.002,
				"lon", baseLon+float64(i%20)*0.002,
				"isRealTime", isRT,
				"isEstimated", !isRT,
				"nextStopEtaSec", etaSec,
				"predictionAgeSec", 0.0,
			)
			recMaxAge := maxAge
			if prefix == "NAP" {
				switch i % 3 {
				case 0:
					recMaxAge = movNapLiveCfgs[movCostaAgencyID].obsMaxAge
				case 1:
					recMaxAge = movNapLiveCfgs[movVallesAgencyID].obsMaxAge
				default:
					recMaxAge = movNapLiveCfgs[movSarfaAgencyID].obsMaxAge
				}
			}
			out = append(out, newEstimatedBusRecord(o, obsAt, etaSec, true, recMaxAge))
		}
		return out
	}
	snapAt := now.Add(-30 * time.Second)
	gironaFleetLive.Store(&gironaFleetSnap{at: snapAt, vehicles: mkSnapVehs("GIR", 30*scale, 41.98, 2.82, snapAt, gironaLineMaxAge)})
	lleidaFleetLive.Store(&lleidaFleetSnap{at: snapAt, vehicles: mkSnapVehs("LLE", 30*scale, 41.61, 0.62, snapAt, lleidaObsMaxAge)})
	movNapFleetLive.Store(&movNapFleetSnap{at: snapAt, vehicles: mkSnapVehs("NAP", 40*scale, 41.80, 2.60, snapAt, movNapLiveCfgs[movSarfaAgencyID].obsMaxAge)})
	reusFleetLive.Store(&reusFleetSnap{at: snapAt, vehicles: mkSnapVehs("REU", 20*scale, 41.15, 1.10, snapAt, reusLineMaxAge)})

	// Warm AMB catalog precomputed cache so both full and summary paths measure steady-state request cost
	ambPrecomputedVehicles(ambP.snap.Load())

	s := &Server{}
	return s, movSnap
}

func TestFeedsSummaryDifferentialParity(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	s, movSnap := setupFeedSummaryTestEnv(t, now, 1)

	// 1. Rail operators parity (all, filtered by agency, nil feeds)
	feeds := liveTrainFeeds()
	for _, agency := range []string{"", "renfe_rodalies", "fgc", "unknown"} {
		full := trainsResponse(feeds, now, agency, "", nil).Get("operators")
		summary := trainOperatorsSummary(feeds, now, agency)
		if !bytes.Equal(toJSON(summary), toJSON(full)) {
			t.Fatalf("rail operators mismatch for agency=%q:\nsummary=%s\nfull=%s", agency, toJSON(summary), toJSON(full))
		}
	}
	if got, want := toJSON(trainOperatorsSummary(nil, now, "")), toJSON(trainsResponse(nil, now, "", "", nil).Get("operators")); !bytes.Equal(got, want) {
		t.Fatalf("nil feeds rail operators mismatch: got %s want %s", got, want)
	}

	// 2. Moventis + AMB differential parity (no bbox, partial bbox, miss bbox, stale AMB)
	boxes := []*trainBox{
		nil,
		{minLat: 41.505, minLon: 2.405, maxLat: 41.545, maxLon: 2.445},
		{minLat: 41.500, minLon: 2.400, maxLat: 41.506, maxLon: 2.406}, // includes AMB M1/M4 area only
		{minLat: 40.0, minLon: 0.0, maxLat: 40.1, maxLon: 0.1},         // miss
	}
	for bi, box := range boxes {
		fullVehs := movVehiclesWithAMB(movSnap.Static, movSnap.Lines, movSnap.Preds, now)
		var filteredFull []any
		wantByLine := map[string]int{}
		for _, v := range fullVehs {
			o := v.(*Obj)
			if box != nil && !box.has(o.Num("lat"), o.Num("lon")) {
				continue
			}
			filteredFull = append(filteredFull, o)
			if code := jsString(o.Get("lineCode")); code != "" {
				wantByLine[code]++
			}
		}
		want := legacyCountSlice(filteredFull)

		gotByLine := map[string]int{}
		got := movVehiclesWithAMBSummary(movSnap.Static, movSnap.Lines, movSnap.Preds, now, box, gotByLine)
		if got != want {
			t.Fatalf("movVehiclesWithAMBSummary box[%d] = %+v, want %+v", bi, got, want)
		}
		if len(gotByLine) != len(wantByLine) {
			t.Fatalf("countsByLine len box[%d] = %v, want %v", bi, gotByLine, wantByLine)
		}
		for k, wv := range wantByLine {
			if gotByLine[k] != wv {
				t.Fatalf("countsByLine[%q] box[%d] = %d, want %d", k, bi, gotByLine[k], wv)
			}
		}
	}

	// 3. AMB catalog, Sagalés, Girona, Lleida, MovNap, Reus differential parity across boxes and staleness
	allBoxes := []*trainBox{
		nil,
		{minLat: 41.35, minLon: 2.05, maxLat: 41.60, maxLon: 2.30},
		{minLat: 41.00, minLon: 0.50, maxLat: 42.00, maxLon: 3.00},
		{minLat: 39.00, minLon: -1.0, maxLat: 39.50, maxLon: -0.5},
	}
	times := []time.Time{
		now,
		now.Add(2 * time.Minute),
		now.Add(ambVehMaxAge + time.Minute),
		now.Add(5 * time.Minute),
		now.Add(15 * time.Minute),
		now.Add(17 * time.Minute),
		now.Add(25 * time.Minute),
		now.Add(2 * time.Hour),
	}
	for _, ts := range times {
		for _, box := range allBoxes {
			if got, want := ambCatalogVehicleCounts(ts, box), legacyCountSlice(ambCatalogVehicles(ts, box)); got != want {
				t.Fatalf("ambCatalogVehicleCounts(ts=%v, box=%v) = %+v, want %+v", ts.Sub(now), box, got, want)
			}
			if got, want := sagalesVehicleCounts(ts, box), legacyCountSlice(sagalesAllVehicles(ts, box)); got != want {
				t.Fatalf("sagalesVehicleCounts(ts=%v, box=%v) = %+v, want %+v", ts.Sub(now), box, got, want)
			}
			if got, want := gironaVehicleCounts(ts, box), legacyCountSlice(gironaAllVehicles(ts, box)); got != want {
				t.Fatalf("gironaVehicleCounts(ts=%v, box=%v) = %+v, want %+v", ts.Sub(now), box, got, want)
			}
			if got, want := lleidaVehicleCounts(ts, box), legacyCountSlice(lleidaAllVehicles(ts, box)); got != want {
				t.Fatalf("lleidaVehicleCounts(ts=%v, box=%v) = %+v, want %+v", ts.Sub(now), box, got, want)
			}
			if got, want := movNapVehicleCounts(ts, box), legacyCountSlice(movNapAllVehicles(ts, box)); got != want {
				t.Fatalf("movNapVehicleCounts(ts=%v, box=%v) = %+v, want %+v", ts.Sub(now), box, got, want)
			}
			if got, want := reusVehicleCounts(ts, box), legacyCountSlice(reusAllVehicles(ts, box)); got != want {
				t.Fatalf("reusVehicleCounts(ts=%v, box=%v) = %+v, want %+v", ts.Sub(now), box, got, want)
			}
		}
	}

	// 4. End-to-end mcpBuildCataloniaFeedsStatusAt JSON parity vs legacy full-materialization reference
	gotMCP := s.mcpBuildCataloniaFeedsStatusAt(now)
	legacyMCP := func(at time.Time) *Obj {
		tr := trainsResponse(liveTrainFeeds(), at, "", "", nil)
		busFeeds := []any{}
		countSnap := func(id, name string, enabled bool, vehicles []any, extra *Obj) {
			c := legacyCountSlice(vehicles)
			entry := O(
				"id", id, "name", name, "enabled", enabled,
				"totalVehicles", float64(c.Total), "liveGps", float64(c.LiveGps), "estimated", float64(c.Estimated),
			)
			if extra != nil {
				for _, k := range extra.Keys() {
					entry.Set(k, extra.Get(k))
				}
			}
			busFeeds = append(busFeeds, entry)
		}
		movP := movLive.Load()
		var movVehs []any
		var movExtra *Obj
		if movP != nil {
			if snap := movP.snap.Load(); snap != nil && snap.Static != nil {
				movVehs = movVehiclesWithAMB(snap.Static, snap.Lines, snap.Preds, at)
				movExtra = O("configuredLines", float64(len(snap.Lines)))
			}
		}
		countSnap("moventis_mataro", "Moventis Mataró & Maresme", movP != nil, movVehs, movExtra)
		countSnap("amb_vehicles", "AMB Bus GPS (app API)", ambVehiclesActive(), ambCatalogVehicles(at, nil), nil)
		countSnap("sagales", "Sagalés Live GPS", sagalesLive.Load() != nil, sagalesAllVehicles(at, nil), nil)
		countSnap("girona", "TMG Girona", gironaEnabled(), gironaAllVehicles(at, nil), nil)
		countSnap("lleida", "Moventis Autobusos de Lleida", lleidaEnabled(), lleidaAllVehicles(at, nil), nil)
		countSnap("moventis_nap", "Moventis Sarfa / Costa / TCC / Sarbus / Vallès", movNapEnabled(), movNapAllVehicles(at, nil), nil)
		countSnap("reus", "Reus Transport", reusEnabled(), reusAllVehicles(at, nil), nil)
		return O("timestamp", float64(at.UnixMilli()), "gtfsRtAndRail", tr.Get("operators"), "busPollers", busFeeds)
	}(now)
	if !bytes.Equal(toJSON(gotMCP), toJSON(legacyMCP)) {
		t.Fatalf("mcpBuildCataloniaFeedsStatusAt JSON mismatch:\ngot =%s\nwant=%s", toJSON(gotMCP), toJSON(legacyMCP))
	}
	for _, rawOp := range gotMCP.Arr("gtfsRtAndRail") {
		op := rawOp.(*Obj)
		id := op.Str("id")
		if id == "renfe_rodalies" || id == "fgc" {
			if op.Str("positionMode") != catalogPositionsPositions || op.Num("livePositions") != op.Num("vehicles") || op.Num("estimatedPositions") != 0 {
				t.Fatalf("unexpected measured rail provenance for %q: %s", id, toJSON(op))
			}
		}
	}

	// 4b. Verify measured (Rodalies, FGC) vs projected (TRAM, TMB Metro) separation
	//     and exact parity between trainOperatorsSummary and trainsResponse().operators.
	mixedFeeds := []trainFeed{
		{
			info: reportOperators[0], // renfe_rodalies
			snap: &rtSnapshot{
				FetchedAt:     now.Add(-10 * time.Second),
				FeedTimestamp: uint64(now.Add(-15 * time.Second).Unix()),
				Vehicles:      []rtVehicle{{VehicleID: "R1-1", LineCode: "R1", ObservedAt: now.Add(-15 * time.Second).Unix()}},
			},
		},
		{
			info: reportOperators[1], // fgc
			snap: &rtSnapshot{
				FetchedAt:     now.Add(-10 * time.Second),
				FeedTimestamp: uint64(now.Add(-15 * time.Second).Unix()),
				Vehicles:      []rtVehicle{{VehicleID: "S1-1", LineCode: "S1", ObservedAt: now.Add(-15 * time.Second).Unix()}, {VehicleID: "S1-2", LineCode: "S1", ObservedAt: now.Add(-15 * time.Second).Unix()}},
			},
		},
		{
			info: tramTbxOperator,
			snap: &rtSnapshot{
				FetchedAt:     now.Add(-5 * time.Second),
				FeedTimestamp: uint64(now.Add(-5 * time.Second).Unix()),
				Vehicles:      []rtVehicle{{VehicleID: "T1-1", LineCode: "T1", ObservedAt: now.Add(-5 * time.Second).Unix()}, {VehicleID: "T2-1", LineCode: "T2", ObservedAt: now.Add(-5 * time.Second).Unix()}, {VehicleID: "T3-1", LineCode: "T3", ObservedAt: now.Add(-5 * time.Second).Unix()}},
			},
		},
		{
			info: tramTbsOperator,
			snap: &rtSnapshot{
				FetchedAt:     now.Add(-5 * time.Second),
				FeedTimestamp: uint64(now.Add(-5 * time.Second).Unix()),
				Vehicles:      []rtVehicle{{VehicleID: "T4-1", LineCode: "T4", ObservedAt: now.Add(-5 * time.Second).Unix()}},
			},
		},
		{
			info: tmbOperator,
			snap: &rtSnapshot{
				FetchedAt:     now.Add(-5 * time.Second),
				FeedTimestamp: uint64(now.Add(-5 * time.Second).Unix()),
				Vehicles:      []rtVehicle{{VehicleID: "L1-1", LineCode: "L1", ObservedAt: now.Add(-5 * time.Second).Unix()}, {VehicleID: "L3-1", LineCode: "L3", ObservedAt: now.Add(-5 * time.Second).Unix()}},
			},
		},
	}
	mixedSummary := trainOperatorsSummary(mixedFeeds, now, "")
	mixedFull := trainsResponse(mixedFeeds, now, "", "", nil)
	if !bytes.Equal(toJSON(mixedSummary), toJSON(mixedFull.Get("operators"))) {
		t.Fatalf("mixed rail operators mismatch:\nsummary=%s\nfull=%s", toJSON(mixedSummary), toJSON(mixedFull.Get("operators")))
	}
	wantMixed := map[string]struct {
		mode      string
		vehicles  float64
		live      float64
		estimated float64
	}{
		"renfe_rodalies": {catalogPositionsPositions, 1, 1, 0},
		"fgc":            {catalogPositionsPositions, 2, 2, 0},
		tramTbxAgencyID:  {catalogPositionsEstimated, 3, 0, 3},
		tramTbsAgencyID:  {catalogPositionsEstimated, 1, 0, 1},
		tmbAgencyID:      {catalogPositionsEstimated, 2, 0, 2},
	}
	for _, rawOp := range mixedSummary {
		op := rawOp.(*Obj)
		id := op.Str("id")
		want, ok := wantMixed[id]
		if !ok {
			t.Fatalf("unexpected operator in mixedSummary: %q", id)
		}
		if op.Str("positionMode") != want.mode || op.Num("vehicles") != want.vehicles || op.Num("livePositions") != want.live || op.Num("estimatedPositions") != want.estimated {
			t.Fatalf("operator %q provenance = %s, want mode=%q vehicles=%v live=%v estimated=%v", id, toJSON(op), want.mode, want.vehicles, want.live, want.estimated)
		}
	}

	// 5. End-to-end hMoventis?includeVehicles=false parity vs includeVehicles=true (with and without bbox)
	for _, rawQuery := range []string{
		"includeDelays=false",
		"includeDelays=false&bbox=41.505,2.405,41.545,2.445",
		"includeDelays=false&bbox=40.0,0.0,40.1,0.1",
	} {
		callH := func(qstr string) *Obj {
			req := httptest.NewRequest(http.MethodGet, "/api/moventis?"+qstr, nil)
			xr := &xreq{r: req, method: http.MethodGet, query: parseQuery(qstr)}
			res := newXres(httptest.NewRecorder(), xr)
			if err := s.hMoventis(xr, res); err != nil {
				t.Fatalf("hMoventis(%q) error: %v", qstr, err)
			}
			v, err := parseJSON(res.body)
			if err != nil {
				t.Fatalf("hMoventis(%q) invalid json: %v", qstr, err)
			}
			return v.(*Obj)
		}

		// Compare using fixed-time snapshots (predictions are fresh relative to time.Now() too; re-anchor to time.Now())
		nowLive := time.Now()
		setupFeedSummaryTestEnv(t, nowLive, 1)

		summaryResp := callH(rawQuery + "&includeVehicles=false")
		fullResp := callH(rawQuery + "&includeVehicles=true")

		if vehs, _ := summaryResp.Get("vehicles").([]any); len(vehs) != 0 {
			t.Fatalf("includeVehicles=false returned %d vehicles, want 0", len(vehs))
		}
		fullVehs, _ := fullResp.Get("vehicles").([]any)
		wantCount := 0
		wantByLine := map[string]float64{}
		for _, item := range fullVehs {
			o, _ := item.(*Obj)
			if o == nil || jsString(o.Get("agencyId")) != movAgencyID {
				continue
			}
			wantCount++
			if code := jsString(o.Get("lineCode")); code != "" {
				wantByLine[code]++
			}
		}
		if gotCount := summaryResp.Num("vehicleCount"); gotCount != float64(wantCount) {
			t.Fatalf("hMoventis(%q) vehicleCount = %v, want %d", rawQuery, gotCount, wantCount)
		}
		gotCountsObj, _ := summaryResp.Get("vehicleCountsByLine").(*Obj)
		if gotCountsObj == nil {
			t.Fatalf("hMoventis(%q) missing vehicleCountsByLine", rawQuery)
		}
		if len(gotCountsObj.Keys()) != len(wantByLine) {
			t.Fatalf("hMoventis(%q) vehicleCountsByLine = %s, want %v", rawQuery, toJSON(gotCountsObj), wantByLine)
		}
		for code, wantN := range wantByLine {
			if gotN := gotCountsObj.Num(code); gotN != wantN {
				t.Fatalf("hMoventis(%q) vehicleCountsByLine[%q] = %v, want %v", rawQuery, code, gotN, wantN)
			}
		}
	}
}

// TestFeedsSummaryNoVehicleOverfetch is a regression guard that fails if
// mcpBuildCataloniaFeedsStatusAt or hMoventis?includeVehicles=false regresses
// to allocating per-vehicle *Obj maps.
func TestFeedsSummaryNoVehicleOverfetch(t *testing.T) {
	now := time.Now()

	// Measure MCP allocations at scale=1 (530 vehicles) vs scale=2 (1060 vehicles).
	// Because summary helpers allocate zero per-vehicle *Obj maps, doubling rail,
	// AMB catalog, Sagalés, and regional snapshot fleets must not increase allocs.
	s1, _ := setupFeedSummaryTestEnv(t, now, 1)
	allocs1 := testing.AllocsPerRun(50, func() {
		_ = s1.mcpBuildCataloniaFeedsStatusAt(now)
	})

	s2, _ := setupFeedSummaryTestEnv(t, now, 2)
	allocs2 := testing.AllocsPerRun(50, func() {
		_ = s2.mcpBuildCataloniaFeedsStatusAt(now)
	})

	if allocs2 > allocs1+5 {
		t.Fatalf("mcpBuildCataloniaFeedsStatusAt allocations scaled with fleet size: scale1=%.1f, scale2=%.1f (expected constant, zero per-vehicle *Obj allocs)", allocs1, allocs2)
	}
	if allocs1 > 400 {
		t.Fatalf("mcpBuildCataloniaFeedsStatusAt allocated %.1f allocs/op (budget <= 400; possible vehicle overfetch regression)", allocs1)
	}

	// Verify hMoventis?includeVehicles=false allocates far fewer objects than full
	// vehicle materialization (movVehiclesWithAMB) and does not scale with non-Moventis fleets.
	sMov, movSnap := setupFeedSummaryTestEnv(t, now, 1)
	qstr := "includeVehicles=false&includeDelays=false"
	req := httptest.NewRequest(http.MethodGet, "/api/moventis?"+qstr, nil)
	xr := &xreq{r: req, method: http.MethodGet, query: parseQuery(qstr)}
	hMovAllocs := testing.AllocsPerRun(50, func() {
		res := newXres(httptest.NewRecorder(), xr)
		if err := sMov.hMoventis(xr, res); err != nil {
			t.Fatalf("hMoventis failed: %v", err)
		}
	})
	fullMovAllocs := testing.AllocsPerRun(50, func() {
		_ = movVehiclesWithAMB(movSnap.Static, movSnap.Lines, movSnap.Preds, now)
	})
	if hMovAllocs > 650 || hMovAllocs >= fullMovAllocs*0.5 {
		t.Fatalf("hMoventis?includeVehicles=false allocated %.1f allocs/op (budget <= 650 and < 50%% of full movVehiclesWithAMB %.1f)", hMovAllocs, fullMovAllocs)
	}
}

func BenchmarkFeedsOverfetch_McpCataloniaFeedsStatus(b *testing.B) {
	now := time.Now()
	s, _ := setupFeedSummaryTestEnv(b, now, 1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = s.mcpBuildCataloniaFeedsStatusAt(now)
	}
}

func BenchmarkFeedsOverfetch_McpCataloniaFeedsStatus_LegacyRef(b *testing.B) {
	now := time.Now()
	_, _ = setupFeedSummaryTestEnv(b, now, 1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tr := trainsResponse(liveTrainFeeds(), now, "", "", nil)
		_ = tr.Get("operators")
		movP := movLive.Load()
		if snap := movP.snap.Load(); snap != nil && snap.Static != nil {
			_ = legacyCountSlice(movVehiclesWithAMB(snap.Static, snap.Lines, snap.Preds, now))
		}
		_ = legacyCountSlice(ambCatalogVehicles(now, nil))
		_ = legacyCountSlice(sagalesAllVehicles(now, nil))
		_ = legacyCountSlice(gironaAllVehicles(now, nil))
		_ = legacyCountSlice(lleidaAllVehicles(now, nil))
		_ = legacyCountSlice(movNapAllVehicles(now, nil))
		_ = legacyCountSlice(reusAllVehicles(now, nil))
	}
}

func BenchmarkFeedsOverfetch_HMoventisIncludeVehiclesFalse(b *testing.B) {
	now := time.Now()
	s, _ := setupFeedSummaryTestEnv(b, now, 1)
	qstr := "includeVehicles=false&includeDelays=false"
	req := httptest.NewRequest(http.MethodGet, "/api/moventis?"+qstr, nil)
	xr := &xreq{r: req, method: http.MethodGet, query: parseQuery(qstr)}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res := newXres(httptest.NewRecorder(), xr)
		if err := s.hMoventis(xr, res); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFeedsOverfetch_HMoventisIncludeVehiclesFalse_LegacyRef(b *testing.B) {
	now := time.Now()
	_, movSnap := setupFeedSummaryTestEnv(b, now, 1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		countsByLine := map[string]int{}
		count := 0
		for _, v := range movVehiclesWithAMB(movSnap.Static, movSnap.Lines, movSnap.Preds, now) {
			o, _ := v.(*Obj)
			count++
			if o != nil {
				if code := jsString(o.Get("lineCode")); code != "" {
					countsByLine[code]++
				}
			}
		}
		_ = count
	}
}

func TestMCPCataloniaFeedsStatusStartupEnablementAndLabels(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

	prevRT := rtLivePollers.Load()
	prevMov := movLive.Load()
	prevAmb := ambVehLive.Load()
	prevSag := sagalesLive.Load()
	prevGir := gironaFleetLive.Load()
	prevLle := lleidaFleetLive.Load()
	prevNap := movNapFleetLive.Load()
	prevReus := reusFleetLive.Load()
	t.Cleanup(func() {
		rtLivePollers.Store(prevRT)
		movLive.Store(prevMov)
		ambVehLive.Store(prevAmb)
		sagalesLive.Store(prevSag)
		gironaFleetLive.Store(prevGir)
		lleidaFleetLive.Store(prevLle)
		movNapFleetLive.Store(prevNap)
		reusFleetLive.Store(prevReus)
	})

	// Simulate startup before any bus poller has stored its first snapshot.
	rtLivePollers.Store(nil)
	movLive.Store(nil)
	ambVehLive.Store(nil)
	sagalesLive.Store(nil)
	gironaFleetLive.Store(nil)
	lleidaFleetLive.Store(nil)
	movNapFleetLive.Store(nil)
	reusFleetLive.Store(nil)

	s := &Server{}
	busByID := func() map[string]*Obj {
		res := s.mcpBuildCataloniaFeedsStatusAt(now)
		out := map[string]*Obj{}
		for _, raw := range res.Arr("busPollers") {
			o := raw.(*Obj)
			out[o.Str("id")] = o
		}
		return out
	}

	// 1. All env flags off -> enabled=false, moventis_nap label includes Vallès.
	t.Setenv("ARRIBO_GIRONA", "0")
	t.Setenv("ARRIBO_MOVENTIS_ALL", "0")
	t.Setenv("ARRIBO_MOVENTIS_VALLES", "0")
	t.Setenv("ARRIBO_REUS", "0")
	off := busByID()
	for _, id := range []string{"girona", "lleida", "moventis_nap", "reus"} {
		e := off[id]
		if e == nil {
			t.Fatalf("missing busPoller entry %q", id)
		}
		if e.Get("enabled") != false {
			t.Errorf("flags off: %s enabled = %v, want false", id, e.Get("enabled"))
		}
		if e.Num("totalVehicles") != 0 {
			t.Errorf("flags off: %s totalVehicles = %v, want 0", id, e.Num("totalVehicles"))
		}
	}
	if got := off["moventis_nap"].Str("name"); got != "Moventis Sarfa / Costa / TCC / Sarbus / Vallès" {
		t.Fatalf("moventis_nap name = %q, want %q", got, "Moventis Sarfa / Costa / TCC / Sarbus / Vallès")
	}

	// 2. All env flags on with nil *FleetLive pointers (startup window) -> enabled=true with 0 vehicles.
	t.Setenv("ARRIBO_GIRONA", "1")
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
	t.Setenv("ARRIBO_REUS", "1")
	on := busByID()
	for _, id := range []string{"girona", "lleida", "moventis_nap", "reus"} {
		e := on[id]
		if e.Get("enabled") != true {
			t.Errorf("startup flags on: %s enabled = %v, want true", id, e.Get("enabled"))
		}
		if e.Num("totalVehicles") != 0 || e.Num("liveGps") != 0 || e.Num("estimated") != 0 {
			t.Errorf("startup flags on: %s counts = %s, want all 0", id, toJSON(e))
		}
	}

	// 3. ARRIBO_MOVENTIS_VALLES=1 alone enables moventis_nap while leaving lleida disabled.
	t.Setenv("ARRIBO_MOVENTIS_ALL", "0")
	t.Setenv("ARRIBO_MOVENTIS_VALLES", "1")
	vallesOnly := busByID()
	if vallesOnly["moventis_nap"].Get("enabled") != true {
		t.Errorf("valles-only: moventis_nap enabled = %v, want true", vallesOnly["moventis_nap"].Get("enabled"))
	}
	if vallesOnly["lleida"].Get("enabled") != false {
		t.Errorf("valles-only: lleida enabled = %v, want false", vallesOnly["lleida"].Get("enabled"))
	}
}
