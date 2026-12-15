package main

import (
	"math"
	"testing"
	"time"
)

func TestDecodeSagalesPolyline(t *testing.T) {
	// Standard Google polyline example: "_p~iF~ps|U_ulLnnqC_mqNvxq`@"
	// -> (38.5, -120.2), (40.7, -120.95), (43.252, -126.453)
	pts := decodeSagalesPolyline("_p~iF~ps|U_ulLnnqC_mqNvxq`@")
	if len(pts) != 3 {
		t.Fatalf("expected 3 points, got %d", len(pts))
	}
	if math.Abs(pts[0][0]-38.5) > 1e-4 || math.Abs(pts[0][1]-(-120.2)) > 1e-4 {
		t.Errorf("pt0: %v", pts[0])
	}
	if math.Abs(pts[2][0]-43.252) > 1e-4 || math.Abs(pts[2][1]-(-126.453)) > 1e-4 {
		t.Errorf("pt2: %v", pts[2])
	}
}

func TestParseSagalesDeduplicatesVehicleAndReadsPostion(t *testing.T) {
	now := time.UnixMilli(1795555000000)
	// Same bus vehicle.id "0930" appears twice (for current trip and next trip).
	body := []byte(`{
		"linia": {"id":"691","shortName":"691","longName":"Pineda - Calella","color":"c51313","textColor":"ffffff"},
		"ruta": {
			"shapes": "_p~iF~ps|U_ulLnnqC",
			"stops": [
				{"id": 7483, "stopCode": "6801", "stopName": "Pineda", "stopLat": "41.628008", "stopLon": "2.693729", "stopsequence": 1},
				{"id": 280,  "stopCode": "6802", "stopName": "Calella", "stopLat": "41.613000", "stopLon": "2.660000", "stopsequence": 2}
			]
		},
		"bus": {
			"entities": [
				{
					"id": "280",
					"tripUpdate": {"stopTimeUpdate": [{"stopId":"280","realTime":true,"arrival":{"delay":180,"time":1795558000000}}]},
					"vehicle": {
						"currentStatus": "IN_TRANSIT_TO",
						"stopId": "280",
						"timestamp": 1795554990000,
						"postion": {"latitude": 41.625, "longitude": 2.679, "bearing": 279, "speed": 5.2},
						"trip": {"tripId": "LATER_TRIP", "directionId": "0", "headSign": "Calella"},
						"vehicle": {"id": "0930"}
					}
				},
				{
					"id": "280",
					"tripUpdate": {"stopTimeUpdate": [{"stopId":"280","realTime":true,"arrival":{"delay":120,"time":1795555300000}}]},
					"vehicle": {
						"currentStatus": "IN_TRANSIT_TO",
						"stopId": "280",
						"timestamp": 1795554995000,
						"postion": {"latitude": 41.6251, "longitude": 2.6792, "bearing": 280, "speed": 5.5},
						"trip": {"tripId": "ACTIVE_TRIP", "directionId": "0", "headSign": "Calella"},
						"vehicle": {"id": "0930"}
					}
				}
			]
		}
	}`)
	meta, code, name, color, _, buses, preds, err := parseSagalesResponse(691, 0, "", map[string]string{"280": "Calella"}, body, now)
	if err != nil {
		t.Fatal(err)
	}
	if code != "691" || name != "Pineda - Calella" || color != "#C51313" {
		t.Errorf("meta fields: code=%q name=%q color=%q", code, name, color)
	}
	if meta == nil || len(meta.Stops) != 2 || len(meta.Coords) != 2 {
		t.Fatalf("unexpected route meta: %+v", meta)
	}
	if len(buses) != 1 {
		t.Fatalf("expected 1 deduplicated bus for vehicle 0930, got %d", len(buses))
	}
	if buses[0].TripID != "ACTIVE_TRIP" || buses[0].DelaySec == nil || *buses[0].DelaySec != 120 {
		t.Errorf("expected ACTIVE_TRIP with delay 120, got %+v", buses[0])
	}
	if math.Abs(buses[0].Lat-41.6251) > 1e-6 || buses[0].StopName != "Calella" {
		t.Errorf("postion/stopName mismatch: %+v", buses[0])
	}
	if len(preds) != 2 || preds[0].ArriveMs >= preds[1].ArriveMs {
		t.Errorf("expected 2 sorted predictions, got %+v", preds)
	}
}

func TestSagalesDefaultLinesIncludeNightBuses(t *testing.T) {
	have := map[int]bool{}
	for _, id := range sagalesDefaultLines {
		if have[id] {
			t.Errorf("duplicate routeId %d in sagalesDefaultLines", id)
		}
		have[id] = true
	}
	if len(have) < 300 {
		t.Errorf("expected full Sagalés catalog (>=300 unique routeIds), got %d", len(have))
	}
	// Night lines (N70-N73, N82, N83) + exprés.cat (e7, e9, e12, e19, e21, e26)
	for _, want := range []int{280, 380, 381, 480, 580, 581, 680, 683, 218, 321, 324, 326, 446, 640, 642} {
		if !have[want] {
			t.Errorf("sagalesDefaultLines missing routeId %d", want)
		}
	}
	// Verify gencat_bus:N82 is deduplicated once sagales:N82 is registered in the Maresme corridor.
	dedicated := map[string][][2]float64{}
	sagProf := &rtLineProfile{
		Code:       "N82",
		Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.39, Lon: 2.17}, {Lat: 41.54, Lon: 2.44}, {Lat: 41.65, Lon: 2.74}}}},
	}
	recordDedicatedBus(dedicated, sagalesAgencyID, "N82", sagProf)
	gencatProf := &rtLineProfile{
		Code:       "N82",
		Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.39, Lon: 2.17}, {Lat: 41.54, Lon: 2.45}, {Lat: 41.65, Lon: 2.74}}}},
	}
	if !isGencatBusDuplicate("N82", gencatProf, dedicated) {
		t.Fatal("expected gencat_bus:N82 to be deduplicated against sagales:N82")
	}
}

func TestSagalesAdaptivePollingScheduler(t *testing.T) {
	now := time.Now()
	p := &sagalesPoller{
		lines:       map[int]*sagalesLineMeta{},
		lastActive:  map[string]time.Time{},
		staticTried: map[string]bool{},
	}
	// 1. Cold start: must fetch static.
	if poll, wantStatic := p.shouldPollDir(680, 0, 0, now); !poll || !wantStatic {
		t.Fatalf("cold start: expected poll=true wantStatic=true, got %v %v", poll, wantStatic)
	}
	// 2. After static fetch: dir 0 has stops, dir 1 is empty (circular/one-way).
	p.lines[680] = &sagalesLineMeta{
		RouteID:   680,
		Code:      "N82",
		FetchedAt: now,
		Dirs:      [2]*sagalesDirMeta{{DirID: 0, Stops: []sagalesStop{{ID: "1", Name: "Mataró"}}}, nil},
	}
	p.staticTried["680:0"] = true
	p.staticTried["680:1"] = true

	// Empty dir 1 must be skipped on live polls.
	if poll, wantStatic := p.shouldPollDir(680, 1, 0, now); poll || wantStatic {
		t.Fatalf("empty dir 1: expected poll=false wantStatic=false, got %v %v", poll, wantStatic)
	}
	// Idle dir 0 polls only when routeID%sagalesIdleEvery == cycle%sagalesIdleEvery.
	hits := 0
	for c := 0; c < sagalesIdleEvery; c++ {
		if poll, _ := p.shouldPollDir(680, 0, c, now); poll {
			hits++
		}
	}
	if hits != 1 {
		t.Fatalf("idle dir expected 1 poll per %d cycles, got %d", sagalesIdleEvery, hits)
	}
	// Active dir 0 polls every cycle.
	p.lastActive["680:0"] = now.Add(-2 * time.Minute)
	for c := 0; c < sagalesIdleEvery; c++ {
		if poll, wantStatic := p.shouldPollDir(680, 0, c, now); !poll || wantStatic {
			t.Fatalf("active dir cycle %d: expected poll=true wantStatic=false, got %v %v", c, poll, wantStatic)
		}
	}
}

func TestOperatorDedupAndLookupFixes(t *testing.T) {
	// M1: nil-geometry dedicated bus must NOT shadow unrelated gencat_bus lines.
	idx := map[string][][2]float64{}
	recordDedicatedBus(idx, sagalesAgencyID, "L1", nil)
	gencatL1 := &rtLineProfile{
		Code:       "L1",
		Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.22, Lon: 1.53}}}},
	}
	if isGencatBusDuplicate("L1", gencatL1, idx) {
		t.Fatal("nil-geometry dedicated bus must not shadow gencat_bus:L1")
	}

	// L2: ambByLineLookup resolves l-prefix, zero-padding, and dot aliases (ByLine is keyed by ambNormLine).
	v := ambVeh{Lat: 41.4, Lon: 2.1}
	byLine := map[string][]ambVeh{
		"l0256": {v},
		"e112":  {v},
		"10":    {v},
	}
	if got := ambByLineLookup(byLine, "256"); len(got) != 1 {
		t.Fatalf("expected 256 -> l0256 match, got %d", len(got))
	}
	if got := ambByLineLookup(byLine, "e11.2"); len(got) != 1 {
		t.Fatalf("expected e11.2 -> e112 match, got %d", len(got))
	}
	if got := ambByLineLookup(byLine, "010"); len(got) != 1 {
		t.Fatalf("expected 010 -> 10 match, got %d", len(got))
	}
}

func TestSagalesStaticCacheRoundTrip(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Truncate(time.Second)

	writer := &sagalesPoller{
		lineIDs:  []int{680, 550},
		cacheDir: dir,
		lines: map[int]*sagalesLineMeta{
			680: {
				RouteID:   680,
				Code:      "N82",
				Name:      "Barcelona - Malgrat de Mar (nocturn)",
				Color:     "#002F6C",
				TextColor: "#FFFFFF",
				FetchedAt: now,
				Dirs: [2]*sagalesDirMeta{
					{
						DirID:    0,
						Headsign: "Malgrat de Mar",
						Stops:    []sagalesStop{{ID: "7438", Code: "7438", Name: "Pg. de Gràcia 6", Lat: 41.3888, Lon: 2.1691, Seq: 1}},
						Coords:   [][2]float64{{41.3888, 2.1691}, {41.5329, 2.4447}},
						Alerts:   []railAlert{{Header: "stale alert"}},
					},
					nil,
				},
			},
		},
		staticTried: map[string]bool{"680:0": true, "680:1": true},
	}
	writer.saveCache()

	reader := &sagalesPoller{
		lineIDs:     []int{680, 550},
		cacheDir:    dir,
		lines:       map[int]*sagalesLineMeta{},
		byCode:      map[string][]int{},
		stopName:    map[string]string{},
		staticTried: map[string]bool{},
		lastActive:  map[string]time.Time{},
	}
	if n := reader.loadCache(); n != 1 {
		t.Fatalf("expected 1 cached line loaded, got %d", n)
	}
	lm := reader.lines[680]
	if lm == nil || lm.Code != "N82" {
		t.Fatalf("expected N82 restored, got %+v", lm)
	}
	if lm.Dirs[0] == nil || len(lm.Dirs[0].Alerts) != 0 {
		t.Fatalf("expected stale alerts stripped from cache, got %+v", lm.Dirs[0])
	}
	if reader.stopName["7438"] != "Pg. de Gràcia 6" {
		t.Fatalf("expected stopName restored, got %q", reader.stopName["7438"])
	}
	if ids := reader.byCode["N82"]; len(ids) != 1 || ids[0] != 680 {
		t.Fatalf("expected byCode[N82]=[680], got %v", ids)
	}
	// Cached fresh line skips static refetch; uncached line 550 still fetches static.
	if _, wantStatic := reader.shouldPollDir(680, 0, 0, now.Add(time.Minute)); wantStatic {
		t.Fatal("fresh cached line 680 should not require static refetch on startup")
	}
	if poll, wantStatic := reader.shouldPollDir(680, 1, 0, now.Add(time.Minute)); poll || wantStatic {
		t.Fatalf("cached empty dir 680:1 should be skipped, got poll=%v wantStatic=%v", poll, wantStatic)
	}
	if poll, wantStatic := reader.shouldPollDir(550, 0, 0, now.Add(time.Minute)); !poll || !wantStatic {
		t.Fatalf("uncached line 550 should fetch static, got poll=%v wantStatic=%v", poll, wantStatic)
	}
}
