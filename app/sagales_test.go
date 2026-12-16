package main

import (
	"context"
	"fmt"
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
	if len(have) < 260 {
		t.Errorf("expected full Catalonia Sagalés catalog (>=260 unique routeIds), got %d", len(have))
	}
	// Must exclude Mallorca (14xx/15xx), Dénia (991-995), expired Osona (971-978), and dead 0-stop (302/416/805).
	for _, forbid := range []int{1412, 1501, 991, 995, 971, 978, 302, 416, 805} {
		if have[forbid] {
			t.Errorf("sagalesDefaultLines should not contain non-Catalonia/expired/dead routeId %d", forbid)
		}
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

func TestSagalesGeoFenceAndTimestampFixes(t *testing.T) {
	now := time.Unix(1777000000, 0)
	// Granollers L1 (901) vs Dénia L1 (991) — >300 km apart, must NOT merge.
	p := &sagalesPoller{
		lineIDs: []int{971, 901, 991},
		lines: map[int]*sagalesLineMeta{
			971: {RouteID: 971, Code: "L1", Name: "Expired 0-stop"},
			901: {
				RouteID: 901, Code: "L1", Name: "Granollers L1", Color: "#002F6C",
				Dirs: [2]*sagalesDirMeta{
					{DirID: 0, Stops: []sagalesStop{
						{ID: "g1", Name: "Granollers A", Lat: 41.608, Lon: 2.287},
						{ID: "g2", Name: "Granollers B", Lat: 41.612, Lon: 2.290},
					}},
				},
			},
			991: {
				RouteID: 991, Code: "L1", Name: "Dénia L1", Color: "#EA2423",
				Dirs: [2]*sagalesDirMeta{
					{DirID: 0, Stops: []sagalesStop{{ID: "d1", Name: "Dénia Hospital", Lat: 38.831, Lon: 0.064}}},
				},
			},
		},
		byCode: map[string][]int{"L1": {971, 901, 991}},
		buses: map[string][]sagalesBus{
			"901:0": {
				{VehicleID: "g-live", LineCode: "L1", RouteID: 901, DirID: 0, Lat: 41.61, Lon: 2.28, ObservedMs: now.Add(-30 * time.Second).UnixMilli()},
				{VehicleID: "g-notime", LineCode: "L1", RouteID: 901, DirID: 0, Lat: 41.61, Lon: 2.28, ObservedMs: 0},
			},
			"991:0": {
				{VehicleID: "denia-bus", LineCode: "L1", RouteID: 991, DirID: 0, Lat: 38.83, Lon: 0.06, ObservedMs: now.Add(-10 * time.Second).UnixMilli()},
			},
		},
	}
	routes := p.routesForCodeLocked("L1")
	if len(routes) != 1 || routes[0] != 901 {
		t.Fatalf("expected geo-fenced routesForCodeLocked(L1)=[901], got %v", routes)
	}
	prev := sagalesLive.Swap(p)
	defer sagalesLive.Store(prev)
	buses, stale := sagalesLineBuses("L1", "both", now)
	if len(buses) != 1 || stale != 1 {
		t.Fatalf("expected 1 live Granollers bus and 1 stale undated bus (Dénia excluded), got live=%d stale=%d", len(buses), stale)
	}

	// Delay selection should pick the earliest upcoming stop, not an earlier past stop's delay.
	nowMs := now.UnixMilli()
	raw := []byte(fmt.Sprintf(`{
		"ruta":{"id":680,"shortName":"N82","longName":"Test"},
		"bus":{"entities":[{
			"id":"e1",
			"vehicle":{"vehicle":{"id":"1354"},"trip":{"tripId":"t1"},"postion":{"latitude":41.53,"longitude":2.44},"timestamp":%d},
			"tripUpdate":{"stopTimeUpdate":[
				{"stopId":"s0","arrival":{"time":%d,"delay":600},"realTime":true},
				{"stopId":"s2","arrival":{"time":%d,"delay":300},"realTime":true},
				{"stopId":"s1","arrival":{"time":%d,"delay":120},"realTime":true}
			]}
		}]}
	}`, nowMs-10_000, nowMs-300_000, nowMs+600_000, nowMs+120_000))
	_, _, _, _, _, parsedBuses, _, err := parseSagalesResponse(680, 0, "N82", nil, raw, now)
	if err != nil || len(parsedBuses) != 1 {
		t.Fatalf("parseSagalesResponse failed: err=%v len=%d", err, len(parsedBuses))
	}
	if parsedBuses[0].DelaySec == nil || *parsedBuses[0].DelaySec != 120 {
		t.Fatalf("expected earliest upcoming stop delay 120s, got %v", parsedBuses[0].DelaySec)
	}
}

func TestDefaultRouteColor(t *testing.T) {
	cases := []struct {
		agency, sub, code, name, want string
	}{
		{"emt_tarragona", "", "71", "", "#00A6A6"},
		{"emt_tarragona", "", "72", "", "#D6006E"},
		{"emt_tarragona", "", "73", "", "#F39200"},
		{"gencat_bus", "SA Alsina Graells", "e1", "El Vendrell - Tarragona", "#7CBA07"},
		{"gencat_bus", "Empresa Sagalés, SA", "N1", "Barcelona (SN)", "#003B7A"},
		{"gencat_bus", "SA Alsina Graells de Auto Transportes", "L0008", "Lleida", "#0065B3"},
		{"gencat_bus", "Teresa y José Plana, Empresa Plana, SL", "L0256", "Tarragona", "#E85D04"},
		{"gencat_bus", "Empresa Sagalés, SA", "550", "Mataró", "#002F6C"},
		{"gencat_bus", "Transports Elèctrics Interurbans, SA -TEISA-", "L0100", "Girona", "#C8102E"},
		{"gencat_bus", "La Hispano Igualadina, SL", "L0311", "Igualada", "#D50055"},
		{"gencat_bus", "SARFA SL", "L0400", "Palafrugell", "#FF6B00"},
		{"gencat_bus", "Unknown Small Rural SL", "L0999", "Rural", "#475569"},
	}
	for _, tc := range cases {
		if got := defaultRouteColor(tc.agency, tc.sub, tc.code, tc.name); got != tc.want {
			t.Errorf("defaultRouteColor(%q, %q, %q) = %q, want %q", tc.agency, tc.sub, tc.code, got, tc.want)
		}
	}
}

func TestSagalesOutOfRangeDirIDGuards(t *testing.T) {
	now := time.Now()
	p := &sagalesPoller{
		lines: map[int]*sagalesLineMeta{
			680: {
				RouteID:   680,
				Code:      "N82",
				FetchedAt: now,
				Dirs:      [2]*sagalesDirMeta{{DirID: 0, Stops: []sagalesStop{{ID: "1", Name: "Mataró"}}}, nil},
			},
		},
		byCode:      map[string][]int{},
		stopName:    map[string]string{},
		buses:       map[string][]sagalesBus{},
		lastActive:  map[string]time.Time{},
		staticTried: map[string]bool{"680:-1": true, "680:2": true},
	}

	for _, badDir := range []int{-1, 2, 99} {
		if poll, wantStatic := p.shouldPollDir(680, badDir, 0, now); poll || wantStatic {
			t.Fatalf("shouldPollDir(680, %d) = (%v, %v), want (false, false)", badDir, poll, wantStatic)
		}
		// pollOne must return safely without fetching or panicking.
		p.pollOne(context.Background(), 680, badDir, true)
	}
}
