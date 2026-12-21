package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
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
	dedicated := newDedicatedBusIndex()
	sagProf := &rtLineProfile{
		Code:       "N82",
		Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.39, Lon: 2.17}, {Lat: 41.54, Lon: 2.44}, {Lat: 41.65, Lon: 2.74}}}},
	}
	recordDedicatedBus(dedicated, sagalesAgencyID, "N82", sagProf)
	gencatProf := &rtLineProfile{
		Code:       "N82",
		Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.39, Lon: 2.17}, {Lat: 41.54, Lon: 2.45}, {Lat: 41.65, Lon: 2.74}}}},
	}
	if !isGencatBusDuplicate("N82", "Empresa Sagalés, SA", gencatProf, dedicated) {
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
	idx := newDedicatedBusIndex()
	recordDedicatedBus(idx, sagalesAgencyID, "L1", nil)
	gencatL1 := &rtLineProfile{
		Code:       "L1",
		Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.22, Lon: 1.53}}}},
	}
	if isGencatBusDuplicate("L1", "Empresa Sagalés, SA", gencatL1, idx) {
		t.Fatal("nil-geometry dedicated bus must not shadow gencat_bus:L1")
	}

	// Sagalés sub-agency stop-overlap: all four Sagalés group sub-agencies suppress
	// overlapping differing-code routes, while uncovered L1516 (sharing only Girona +
	// Airport = 2/5 stops) and unrelated operators stay visible.
	sagCorridor := &rtLineProfile{
		Code: "607",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.9790, Lon: 2.8170}, // Girona Bus Station
			{Lat: 41.9350, Lon: 2.8110}, // Fornells de la Selva
			{Lat: 41.8980, Lon: 2.7610}, // Girona Airport
			{Lat: 41.7000, Lon: 2.8460}, // Lloret de Mar
			{Lat: 41.7200, Lon: 2.9310}, // Tossa de Mar
		}}},
	}
	recordDedicatedBus(idx, sagalesAgencyID, "607", sagCorridor)

	for _, subAg := range []string{"Barcelona Bus, SL", "Barcelona Bus SL i SARFA", "Eix-Bus, SA", "Empresa Sagalés, SA"} {
		dupProf := &rtLineProfile{
			Code: "L0328",
			Directions: []rtLineDirection{{Stops: []rtLineStop{
				{Lat: 41.9791, Lon: 2.8171},
				{Lat: 41.9351, Lon: 2.8111},
				{Lat: 41.8981, Lon: 2.7611},
			}}},
		}
		if !isGencatBusDuplicate("L0328", subAg, dupProf, idx) {
			t.Errorf("expected sub-agency %q overlapping sagales:607 to be suppressed", subAg)
		}
	}

	// Uncovered Barcelona Bus, SL route L1516 (Roses - Aeroport de Girona): shares
	// only 2 of 5 stops (40% < 50%) with sagales:607 -> must stay visible.
	l1516 := &rtLineProfile{
		Code: "L1516",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 42.2620, Lon: 3.1760}, // Roses
			{Lat: 42.2660, Lon: 2.9610}, // Figueres
			{Lat: 42.1190, Lon: 2.8510}, // Bàscara
			{Lat: 41.9791, Lon: 2.8171}, // Girona Bus Station
			{Lat: 41.8981, Lon: 2.7611}, // Girona Airport
		}}},
	}
	if isGencatBusDuplicate("L1516", "Barcelona Bus, SL", l1516, idx) {
		t.Error("expected uncovered Barcelona Bus, SL L1516 NOT to be suppressed")
	}

	// Unrelated operator sharing Girona + Fornells + Airport with sagales:607 -> must NOT be suppressed.
	if isGencatBusDuplicate("L9999", "TEISA", &rtLineProfile{
		Code: "L9999",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.9791, Lon: 2.8171},
			{Lat: 41.9351, Lon: 2.8111},
			{Lat: 41.8981, Lon: 2.7611},
		}}},
	}, idx) {
		t.Error("expected unrelated operator TEISA NOT to be suppressed against sagales")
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

func TestSagalesFetchAndPollOneOffline(t *testing.T) {
	ctx := context.Background()
	nowMs := time.Now().UnixMilli()

	var mode atomic.Int32 // 0=static+live, 1=live-only, 2=429+Retry-After, 3=503, 4=malformed JSON
	var lastQuery atomic.Value
	lastQuery.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastQuery.Store(r.URL.RequestURI())
		switch mode.Load() {
		case 0:
			fmt.Fprintf(w, `{
				"linia": {"id":"691","shortName":"691","longName":"Pineda - Calella","color":"c51313","textColor":"ffffff"},
				"ruta": {
					"shapes": "_p~iF~ps|U_ulLnnqC",
					"stops": [
						{"id": 7483, "stopCode": "6801", "stopName": "Pineda", "stopLat": "41.628008", "stopLon": "2.693729", "stopsequence": 1},
						{"id": 280,  "stopCode": "6802", "stopName": "Calella", "stopLat": "41.613000", "stopLon": "2.660000", "stopsequence": 2}
					]
				},
				"bus": {
					"entities": [{
						"id": "280",
						"tripUpdate": {"stopTimeUpdate": [{"stopId":"280","realTime":true,"arrival":{"delay":240,"time":%d}}]},
						"vehicle": {
							"currentStatus": "IN_TRANSIT_TO",
							"stopId": "280",
							"timestamp": %d,
							"postion": {"latitude": 41.625, "longitude": 2.679, "bearing": 279, "speed": 5.2},
							"trip": {"tripId": "TRIP_0", "directionId": "0", "headSign": "Calella"},
							"vehicle": {"id": "0930"}
						}
					}]
				}
			}`, nowMs+300_000, nowMs-5_000)
		case 1:
			fmt.Fprintf(w, `{
				"bus": {
					"entities": [{
						"id": "280",
						"tripUpdate": {"stopTimeUpdate": [{"stopId":"280","realTime":true,"arrival":{"delay":180,"time":%d}}]},
						"vehicle": {
							"currentStatus": "IN_TRANSIT_TO",
							"stopId": "280",
							"timestamp": %d,
							"postion": {"latitude": 41.620, "longitude": 2.670, "bearing": 270, "speed": 4.0},
							"trip": {"tripId": "TRIP_0_UPDATED", "directionId": "0", "headSign": "Calella"},
							"vehicle": {"id": "0930"}
						}
					}]
				}
			}`, nowMs+420_000, nowMs-2_000)
		case 2:
			w.Header().Set("Retry-After", "45")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte("rate limited"))
		case 3:
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("service unavailable"))
		case 4:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{malformed-json`))
		}
	}))
	defer srv.Close()

	p := &sagalesPoller{
		lineIDs:     []int{691},
		baseURL:     srv.URL,
		client:      srv.Client(),
		guard:       newUpstreamBackoff(),
		lines:       map[int]*sagalesLineMeta{},
		byCode:      map[string][]int{},
		buses:       map[string][]sagalesBus{},
		preds:       map[string][]sagalesStopPred{},
		stopName:    map[string]string{},
		lastActive:  map[string]time.Time{},
		staticTried: map[string]bool{},
	}

	// 1. fetch HTTP 429 with Retry-After returns *upstreamHTTPError.
	mode.Store(2)
	_, err := p.fetch(ctx, 691, 0, true)
	var httpErr *upstreamHTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusTooManyRequests || !httpErr.HasRetry || httpErr.RetryAfter != 45*time.Second {
		t.Fatalf("fetch 429 err = %v, want *upstreamHTTPError(429, RetryAfter=45s)", err)
	}
	if got := lastQuery.Load().(string); got != "/691/0?bus=true" {
		t.Errorf("busOnly request URI = %q, want /691/0?bus=true", got)
	}

	// 2. pollOne with wantStatic=true hydrates static metadata, buses, preds, and records live delay.
	mode.Store(0)
	if err := p.pollOne(ctx, 691, 0, true); err != nil {
		t.Fatalf("pollOne static failed: %v", err)
	}
	if got := lastQuery.Load().(string); got != "/691/0" {
		t.Errorf("wantStatic request URI = %q, want /691/0", got)
	}
	p.mu.RLock()
	lm := p.lines[691]
	stopName280 := p.stopName["280"]
	byCode691 := append([]int(nil), p.byCode["691"]...)
	busesDir0 := append([]sagalesBus(nil), p.buses["691:0"]...)
	preds280 := append([]sagalesStopPred(nil), p.preds["691:280"]...)
	ver1 := p.catalogVer
	p.mu.RUnlock()
	if lm == nil || lm.Code != "691" || lm.Name != "Pineda - Calella" || lm.Dirs[0] == nil || len(lm.Dirs[0].Stops) != 2 {
		t.Fatalf("static metadata not hydrated: %+v", lm)
	}
	if stopName280 != "Calella" || len(byCode691) != 1 || byCode691[0] != 691 || ver1 != 1 {
		t.Fatalf("unexpected static state: stopName=%q byCode=%v ver=%d", stopName280, byCode691, ver1)
	}
	if len(busesDir0) != 1 || busesDir0[0].TripID != "TRIP_0" || len(preds280) != 1 {
		t.Fatalf("unexpected live state: buses=%+v preds=%+v", busesDir0, preds280)
	}
	if st := liveDelaysLive.lineStats24h(sagalesAgencyID, "691", time.Now()); st == nil {
		t.Error("expected liveDelaysLive to record delay from pollOne")
	}

	// 3. Seed dir 1 fresh prediction + stale dir 1 prediction; live-only pollOne(dir=0) must
	//    replace dir 0 prediction, keep fresh dir 1 prediction, and prune stale dir 1 prediction.
	p.mu.Lock()
	p.preds["691:280"] = append(p.preds["691:280"],
		sagalesStopPred{LineCode: "691", DirID: 1, StopID: "280", ArriveMs: nowMs + 600_000, FetchedAtMs: nowMs, RealTime: true},
		sagalesStopPred{LineCode: "691", DirID: 1, StopID: "280", ArriveMs: nowMs - 120_000, FetchedAtMs: nowMs, RealTime: true}, // stale
	)
	p.mu.Unlock()

	mode.Store(1)
	if err := p.pollOne(ctx, 691, 0, false); err != nil {
		t.Fatalf("pollOne live-only failed: %v", err)
	}
	p.mu.RLock()
	merged := append([]sagalesStopPred(nil), p.preds["691:280"]...)
	busesUpdated := append([]sagalesBus(nil), p.buses["691:0"]...)
	p.mu.RUnlock()
	if len(merged) != 2 || merged[0].DirID != 0 || merged[1].DirID != 1 {
		t.Fatalf("expected 2 merged sorted predictions (dir 0 updated + dir 1 fresh), got %+v", merged)
	}
	if len(busesUpdated) != 1 || busesUpdated[0].TripID != "TRIP_0_UPDATED" {
		t.Fatalf("expected updated bus TRIP_0_UPDATED, got %+v", busesUpdated)
	}

	// 4. HTTP 503 records lastErr without wiping hydrated metadata.
	mode.Store(3)
	if err := p.pollOne(ctx, 691, 0, false); err == nil {
		t.Fatal("expected error on HTTP 503")
	}
	p.mu.RLock()
	lastErr503 := p.lastErr
	stillHydrated := p.lines[691] != nil
	p.mu.RUnlock()
	if lastErr503 == "" || !stillHydrated {
		t.Errorf("expected lastErr set and lines preserved, lastErr=%q hydrated=%v", lastErr503, stillHydrated)
	}

	// 5. Malformed JSON records lastErr and returns error.
	mode.Store(4)
	if err := p.pollOne(ctx, 691, 0, false); err == nil {
		t.Fatal("expected error on malformed JSON")
	}
	p.mu.RLock()
	lastErrJSON := p.lastErr
	p.mu.RUnlock()
	if lastErrJSON == "" {
		t.Error("expected lastErr set after malformed JSON")
	}

	// 6. Transport error after server close returns error cleanly.
	srv.Close()
	if _, err := p.fetch(ctx, 691, 0, false); err == nil {
		t.Fatal("expected transport error after server closed")
	}
}

func TestSagalesStopDeparturesAndAlertsFor(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)
	nowMs := now.UnixMilli()
	stop := rtLineStop{ID: "280", Name: "Calella", Lat: 41.613, Lon: 2.660}

	prev := sagalesLive.Swap(nil)
	t.Cleanup(func() { sagalesLive.Store(prev) })

	// 1. When sagalesLive is nil: empty departures and nil alerts.
	empty := sagalesStopDepartures(stop, "691", "", now)
	if empty.Str("source") != "sagales_unofficial" || len(empty.Arr("departures")) != 0 {
		t.Fatalf("expected empty departures when sagalesLive is nil, got %s", toJSON(empty))
	}
	if alerts := sagalesAlertsFor(sagalesAgencyID, "691"); alerts != nil {
		t.Fatalf("expected nil alerts when sagalesLive is nil, got %v", alerts)
	}

	delay180 := int32(180)
	p := &sagalesPoller{
		lineIDs: []int{691, 692},
		lines: map[int]*sagalesLineMeta{
			691: {
				RouteID: 691, Code: "691", Name: "Pineda - Calella",
				Dirs: [2]*sagalesDirMeta{
					{
						DirID: 0,
						Stops: []sagalesStop{{ID: "280", Name: "Calella", Lat: 41.613, Lon: 2.660}},
						Alerts: []railAlert{
							{ID: "A1", Header: "Obres a Pineda", Description: "Desviament", Lang: "ca", Cause: "CONSTRUCTION", Effect: "DETOUR", Lines: []string{"691"}},
						},
					},
					{
						DirID: 1,
						Stops: []sagalesStop{{ID: "280", Name: "Calella", Lat: 41.613, Lon: 2.660}},
						Alerts: []railAlert{
							{ID: "A1", Header: "Obres a Pineda", Description: "Desviament", Lang: "ca", Cause: "CONSTRUCTION", Effect: "DETOUR", Lines: []string{"691"}}, // duplicate ID
							{ID: "A2", Header: "Tall puntual", Description: "Festa major", Lang: "ca", Cause: "OTHER_CAUSE", Effect: "MODIFIED_SERVICE", Lines: []string{"691"}},
						},
					},
				},
			},
			692: {
				RouteID: 692, Code: "691", Name: "Pineda - Calella Variant",
				Dirs: [2]*sagalesDirMeta{
					{DirID: 0, Stops: []sagalesStop{{ID: "280", Name: "Calella", Lat: 41.613, Lon: 2.660}}},
				},
			},
		},
		byCode: map[string][]int{"691": {691, 692}},
		preds: map[string][]sagalesStopPred{
			"691:280": {
				{LineCode: "691", DirID: 0, Headsign: "Calella", VehicleID: "0930", TripID: "T_PAST", StopID: "280", ArriveMs: nowMs - 120_000, FetchedAtMs: nowMs, RealTime: true},
				{LineCode: "691", DirID: 0, Headsign: "Calella", VehicleID: "0930", TripID: "T_SCHED", StopID: "280", ArriveMs: nowMs + 900_000, FetchedAtMs: nowMs, RealTime: false},
				{LineCode: "691", DirID: 1, Headsign: "Pineda", VehicleID: "0931", TripID: "T_DIR1", StopID: "280", ArriveMs: nowMs + 600_000, FetchedAtMs: nowMs, RealTime: true},
			},
			"692:280": {
				{LineCode: "691", DirID: 0, Headsign: "Calella", VehicleID: "0932", TripID: "T_LIVE", StopID: "280", ArriveMs: nowMs + 240_000, FetchedAtMs: nowMs, DelaySec: &delay180, RealTime: true},
			},
		},
	}
	sagalesLive.Store(p)

	// 2. All directions merges routes 691 + 692, sorts by ArriveMs, drops past prediction.
	allDeps := sagalesStopDepartures(stop, "691", "", now).Arr("departures")
	if len(allDeps) != 3 {
		t.Fatalf("expected 3 upcoming departures across variants, got %d (%s)", len(allDeps), toJSON(allDeps))
	}
	d0 := allDeps[0].(*Obj)
	if d0.Str("tripId") != "T_LIVE" || d0.Num("minutesAway") != 4 || d0.Num("delayMins") != 3 || d0.Get("isRealTime") != true {
		t.Errorf("unexpected first departure: %s", toJSON(d0))
	}
	d2 := allDeps[2].(*Obj)
	if d2.Str("tripId") != "T_SCHED" || d2.Get("isTheoretical") != true || d2.Str("delayStatus") != "scheduled" {
		t.Errorf("unexpected scheduled departure: %s", toJSON(d2))
	}

	// 3. Direction filter returns only direction "0".
	dir0Deps := sagalesStopDepartures(stop, "691", "0", now).Arr("departures")
	if len(dir0Deps) != 2 {
		t.Fatalf("expected 2 dir=0 departures, got %d", len(dir0Deps))
	}

	// 4. sagalesAlertsFor: wrong agency -> nil; line filter and unfiltered deduplicate A1.
	if got := sagalesAlertsFor("other_agency", "691"); got != nil {
		t.Fatalf("expected nil for non-sagales agency, got %v", got)
	}
	lineAlerts := sagalesAlertsFor(sagalesAgencyID, "691")
	if len(lineAlerts) != 2 {
		t.Fatalf("expected 2 deduplicated alerts for line 691, got %d (%s)", len(lineAlerts), toJSON(lineAlerts))
	}
	if lineAlerts[0].(*Obj).Str("id") != "A1" || lineAlerts[1].(*Obj).Str("id") != "A2" {
		t.Errorf("unexpected alert IDs: %s", toJSON(lineAlerts))
	}
	allAlerts := sagalesAlertsFor("", "")
	if len(allAlerts) != 2 {
		t.Fatalf("expected 2 deduplicated alerts across all lines, got %d", len(allAlerts))
	}
}

func TestSagalesPublishCatalogAndProfileStopCount(t *testing.T) {
	prevCat, hadCat := rtCatalog.Load(sagalesAgencyID)
	rtCatalog.Delete(sagalesAgencyID)
	t.Cleanup(func() {
		if hadCat {
			rtCatalog.Store(sagalesAgencyID, prevCat)
		} else {
			rtCatalog.Delete(sagalesAgencyID)
		}
	})

	// 1. Empty lines map -> early exit without touching rtCatalog.
	emptyPoller := &sagalesPoller{lines: map[int]*sagalesLineMeta{}}
	emptyPoller.publishCatalog()
	if _, ok := rtCatalog.Load(sagalesAgencyID); ok {
		t.Fatal("expected publishCatalog with empty lines not to store into rtCatalog")
	}

	// 2. Multi-route catalog:
	//    - nil line, empty-code line, and 0-stop line are skipped.
	//    - "e9" (route 300, 1 stop) and "E9" (route 301, 3 stops) deduplicate case-insensitively
	//      and pick route 301 as primary via primaryRouteForCodeLocked.
	//    - route 301 has dir 0 with explicit Coords (GeometryFromStops=false) and dir 1 without Coords
	//      (GeometryFromStops=true), empty Color -> defaults to "#002F6C", and ClicCat=true.
	//    - route 400 has no byCode entry (falls back to win=lm), nil dir 0, populated dir 1, explicit Color.
	p := &sagalesPoller{
		lineIDs: []int{100, 101, 102, 300, 301, 400},
		lines: map[int]*sagalesLineMeta{
			101: {RouteID: 101, Code: "", Name: "Nameless", Dirs: [2]*sagalesDirMeta{{DirID: 0, Stops: []sagalesStop{{ID: "x1", Name: "X"}}}}},
			102: {RouteID: 102, Code: "ZERO", Name: "Zero stops"},
			300: {
				RouteID: 300, Code: "e9", Name: "Short Variant", Color: "#111111",
				Dirs: [2]*sagalesDirMeta{
					{DirID: 0, Headsign: "Short", Stops: []sagalesStop{{ID: "s0", Name: "Stop 0", Lat: 41.60, Lon: 2.20}}},
				},
			},
			301: {
				RouteID: 301, Code: "E9", Name: "Caldes - Barcelona", Color: "", TextColor: "#FFFFFF", ClicCat: true,
				Dirs: [2]*sagalesDirMeta{
					{
						DirID: 0, Headsign: "Barcelona",
						Coords: [][2]float64{{41.63, 2.16}, {41.40, 2.18}},
						Stops: []sagalesStop{
							{ID: "s1", Name: "Caldes", Lat: 41.63, Lon: 2.16},
							{ID: "s2", Name: "Sagrera", Lat: 41.42, Lon: 2.18},
						},
					},
					{
						DirID: 1, Headsign: "Caldes",
						Stops: []sagalesStop{
							{ID: "s3", Name: "Fabra i Puig", Lat: 41.43, Lon: 2.18},
						},
					},
				},
			},
			400: {
				RouteID: 400, Code: "691", Name: "Pineda - Calella", Color: "#C51313", TextColor: "#FFFFFF",
				Dirs: [2]*sagalesDirMeta{
					nil,
					{
						DirID: 1, Headsign: "Pineda",
						Stops: []sagalesStop{
							{ID: "p1", Name: "Calella", Lat: 41.61, Lon: 2.66},
							{ID: "p2", Name: "Pineda", Lat: 41.63, Lon: 2.69},
						},
					},
				},
			},
		},
		byCode: map[string][]int{
			"E9": {300, 301},
		},
	}
	p.publishCatalog()

	raw, ok := rtCatalog.Load(sagalesAgencyID)
	if !ok {
		t.Fatal("expected publishCatalog to store catalog in rtCatalog")
	}
	op := raw.(*rtCatalogOp)
	if op.AgencyID != sagalesAgencyID || op.Mode != "bus" {
		t.Fatalf("unexpected catalog op header: agency=%q mode=%q", op.AgencyID, op.Mode)
	}
	if len(op.Lines) != 2 {
		t.Fatalf("expected 2 deduplicated lines (E9, 691), got %d (%+v)", len(op.Lines), op.Lines)
	}
	if op.Lines[0].Code != "E9" || op.Lines[0].Name != "Caldes - Barcelona" || op.Lines[0].Color != "#002F6C" {
		t.Errorf("unexpected primary line[0]: %+v", op.Lines[0])
	}
	if op.Lines[1].Code != "691" || op.Lines[1].Color != "#C51313" {
		t.Errorf("unexpected fallback line[1]: %+v", op.Lines[1])
	}

	profE9 := op.Profiles["E9"]
	if profE9 == nil || !profE9.IsOnDemandService || len(profE9.Directions) != 2 {
		t.Fatalf("unexpected E9 profile: %+v", profE9)
	}
	if profE9.Directions[0].GeometryFromStops || len(profE9.Directions[0].Geometry) != 2 || len(profE9.Directions[0].Stops) != 2 {
		t.Errorf("unexpected E9 dir 0: %+v", profE9.Directions[0])
	}
	if !profE9.Directions[1].GeometryFromStops || len(profE9.Directions[1].Stops) != 1 {
		t.Errorf("unexpected E9 dir 1: %+v", profE9.Directions[1])
	}

	prof691 := op.Profiles["691"]
	if prof691 == nil || len(prof691.Directions) != 1 || prof691.Directions[0].DirectionID != 1 || !prof691.Directions[0].GeometryFromStops {
		t.Fatalf("unexpected 691 profile: %+v", prof691)
	}

	// 3. profileStopCount: nil, empty, and multi-direction profiles.
	if got := profileStopCount(nil); got != 0 {
		t.Errorf("profileStopCount(nil) = %d, want 0", got)
	}
	if got := profileStopCount(&rtLineProfile{Code: "EMPTY"}); got != 0 {
		t.Errorf("profileStopCount(empty) = %d, want 0", got)
	}
	if got := profileStopCount(profE9); got != 3 {
		t.Errorf("profileStopCount(E9) = %d, want 3", got)
	}
	if got := profileStopCount(prof691); got != 2 {
		t.Errorf("profileStopCount(691) = %d, want 2", got)
	}
}

func TestParseSagalesIncidencies(t *testing.T) {
	t.Parallel()

	// 1. Empty / null / invalid payloads return nil.
	for _, raw := range []json.RawMessage{nil, json.RawMessage(``), json.RawMessage(`null`), json.RawMessage(`123`), json.RawMessage(`{bad`)} {
		if got := parseSagalesIncidencies("E9", raw); got != nil {
			t.Errorf("parseSagalesIncidencies(%q) = %+v, want nil", string(raw), got)
		}
	}

	// 2. Array of objects: standard, empty skipped, description-to-header promotion,
	//    duplicate header/description stripped, and fallback <lineCode>:<index> ID.
	arrPayload := json.RawMessage(`[
		{"id":"42","title":"Obres al centre","description":"Parada anul·lada"},
		{"title":"   ","description":"  "},
		{"descripcio":"Només descripció"},
		{"nid":"77","titol":"Mateix text","missatge":"Mateix text"}
	]`)
	arrAlerts := parseSagalesIncidencies("E9", arrPayload)
	if len(arrAlerts) != 3 {
		t.Fatalf("expected 3 alerts from array payload, got %d (%+v)", len(arrAlerts), arrAlerts)
	}
	if arrAlerts[0].ID != "sagales:42" || arrAlerts[0].Header != "Obres al centre" || arrAlerts[0].Description != "Parada anul·lada" ||
		arrAlerts[0].AgencyID != sagalesAgencyID || len(arrAlerts[0].Lines) != 1 || arrAlerts[0].Lines[0] != "E9" {
		t.Errorf("arrAlerts[0] = %+v", arrAlerts[0])
	}
	// Index 2 (0-based) -> fallback ID "sagales:E9:3", description promoted to Header.
	if arrAlerts[1].ID != "sagales:E9:3" || arrAlerts[1].Header != "Només descripció" || arrAlerts[1].Description != "" {
		t.Errorf("arrAlerts[1] = %+v, want fallback ID sagales:E9:3 and promoted header", arrAlerts[1])
	}
	// Duplicate header == description -> Description cleared.
	if arrAlerts[2].ID != "sagales:77" || arrAlerts[2].Header != "Mateix text" || arrAlerts[2].Description != "" {
		t.Errorf("arrAlerts[2] = %+v, want duplicate description cleared", arrAlerts[2])
	}

	// 3. Single-object JSON fallback.
	singlePayload := json.RawMessage(`{"code":"SINGLE1","asunto":"Tall puntual","resum":"Festa local"}`)
	singleAlerts := parseSagalesIncidencies("691", singlePayload)
	if len(singleAlerts) != 1 || singleAlerts[0].ID != "sagales:SINGLE1" ||
		singleAlerts[0].Header != "Tall puntual" || singleAlerts[0].Description != "Festa local" {
		t.Fatalf("single-object fallback = %+v", singleAlerts)
	}

	// 4. String-slice fallback (blank items skipped, 1-based string index IDs).
	strSlicePayload := json.RawMessage(`["Servei especial","   ","Canvi de parada"]`)
	strAlerts := parseSagalesIncidencies("N82", strSlicePayload)
	if len(strAlerts) != 2 {
		t.Fatalf("expected 2 alerts from string slice, got %d (%+v)", len(strAlerts), strAlerts)
	}
	if strAlerts[0].ID != "sagales:1" || strAlerts[0].Header != "Servei especial" || strAlerts[0].Description != "" {
		t.Errorf("strAlerts[0] = %+v", strAlerts[0])
	}
	if strAlerts[1].ID != "sagales:3" || strAlerts[1].Header != "Canvi de parada" || strAlerts[1].Description != "" {
		t.Errorf("strAlerts[1] = %+v", strAlerts[1])
	}
}

func TestCrossAgencyBusDedupMoventisVsSagales(t *testing.T) {
	mkProf := func(code string, pts ...[2]float64) *rtLineProfile {
		stops := make([]rtLineStop, len(pts))
		geom := make([][2]float64, len(pts))
		for i, p := range pts {
			stops[i] = rtLineStop{ID: fmt.Sprintf("%s-S%d", code, i+1), Name: fmt.Sprintf("Maresme %d", i+1), Lat: p[0], Lon: p[1]}
			geom[i] = p
		}
		return &rtLineProfile{
			Code: code,
			Directions: []rtLineDirection{{
				DirectionID: 0,
				Stops:       stops,
				Geometry:    geom,
			}},
		}
	}

	movOp := &rtCatalogOp{
		AgencyID: movAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "808", Name: "Moventis 808"},
			{Code: "849", Name: "Moventis 849"},
		},
		Profiles: map[string]*rtLineProfile{
			"808": mkProf("808", [2]float64{41.5381, 2.4447}, [2]float64{41.4820, 2.3180}),
			"849": mkProf("849", [2]float64{41.5400, 2.4460}, [2]float64{41.4950, 2.3550}),
		},
	}
	sagOp := &rtCatalogOp{
		AgencyID: sagalesAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "808", Name: "Sagalés 808"},
			{Code: "849", Name: "Sagalés 849"},
			{Code: "N82", Name: "Sagalés N82"},
		},
		Profiles: map[string]*rtLineProfile{
			"808": mkProf("808", [2]float64{41.5382, 2.4448}, [2]float64{41.4821, 2.3181}),
			"849": mkProf("849", [2]float64{41.5401, 2.4461}, [2]float64{41.4951, 2.3551}),
			"N82": mkProf("N82", [2]float64{41.3900, 2.1700}, [2]float64{41.5400, 2.4400}),
		},
	}

	prevMov, hadMov := rtCatalog.Load(movAgencyID)
	prevSag, hadSag := rtCatalog.Load(sagalesAgencyID)
	t.Cleanup(func() {
		if hadMov {
			rtCatalog.Store(movAgencyID, prevMov)
		} else {
			rtCatalog.Delete(movAgencyID)
		}
		if hadSag {
			rtCatalog.Store(sagalesAgencyID, prevSag)
		} else {
			rtCatalog.Delete(sagalesAgencyID)
		}
	})

	rtCatalog.Store(movAgencyID, movOp)
	rtCatalog.Store(sagalesAgencyID, sagOp)

	// 1. railCatalog (/api/lines): moventis:808 & 849 kept, sagales:808 & 849 suppressed, sagales:N82 kept.
	catLines, catOps := railCatalog()
	seenRefs := map[string]bool{}
	for _, raw := range catLines {
		seenRefs[raw.(*Obj).Str("lineRef")] = true
	}
	for _, want := range []string{"moventis:808", "moventis:849", "sagales:N82"} {
		if !seenRefs[want] {
			t.Errorf("railCatalog missing expected %s", want)
		}
	}
	for _, forbid := range []string{"sagales:808", "sagales:849"} {
		if seenRefs[forbid] {
			t.Errorf("railCatalog unexpectedly emitted duplicate %s", forbid)
		}
	}
	var sagLineCount float64 = -1
	for _, raw := range catOps {
		o := raw.(*Obj)
		if o.Str("id") == sagalesAgencyID {
			sagLineCount = o.Num("lineCount")
		}
	}
	if sagLineCount != 1 {
		t.Errorf("sagales operator lineCount = %v, want 1", sagLineCount)
	}

	// 2. buildRailRoutesJSONMode (/api/network/rail-routes?mode=bus&enc=1)
	ops := lineOperators()
	_, loaded := railRoutesCatalogKey(ops)
	rawRoutes := buildRailRoutesJSONMode(ops, loaded, true)
	var parsedRoutes struct {
		Lines []struct {
			LineRef string `json:"lineRef"`
		} `json:"lines"`
	}
	if err := json.Unmarshal(rawRoutes, &parsedRoutes); err != nil {
		t.Fatalf("unmarshal rail routes: %v", err)
	}
	routeRefs := map[string]bool{}
	for _, l := range parsedRoutes.Lines {
		routeRefs[l.LineRef] = true
	}
	for _, want := range []string{"moventis:808", "moventis:849", "sagales:N82"} {
		if !routeRefs[want] {
			t.Errorf("buildRailRoutesJSONMode missing expected %s", want)
		}
	}
	for _, forbid := range []string{"sagales:808", "sagales:849"} {
		if routeRefs[forbid] {
			t.Errorf("buildRailRoutesJSONMode unexpectedly emitted duplicate %s", forbid)
		}
	}

	// 3. buildCatalogSearchSnapshot (/api/search/stops)
	snap := buildCatalogSearchSnapshot("test-mov-sag", ops, loaded)
	searchRefs := map[string]bool{}
	for _, l := range snap.lines {
		searchRefs[l.info.ID+":"+l.r.Code] = true
	}
	for _, want := range []string{"moventis:808", "moventis:849", "sagales:N82"} {
		if !searchRefs[want] {
			t.Errorf("buildCatalogSearchSnapshot missing expected %s", want)
		}
	}
	for _, forbid := range []string{"sagales:808", "sagales:849"} {
		if searchRefs[forbid] {
			t.Errorf("buildCatalogSearchSnapshot unexpectedly indexed duplicate %s", forbid)
		}
	}

	// 4. Direct railLineRef bookmark lookup still resolves hidden sagales:808 and sagales:849.
	for _, code := range []string{"808", "849"} {
		if info, _, got, ok := railLineRef("sagales:" + code); !ok || info.ID != sagalesAgencyID || got != code {
			t.Errorf("railLineRef(sagales:%s) = (%s, %q, %v), want (sagales, %s, true)", code, info.ID, got, ok, code)
		}
	}

	// 5. Disabling Moventis (ARRIBO_MOVENTIS_MARESME=0) automatically restores sagales:808 and sagales:849.
	rtCatalog.Delete(movAgencyID)
	catLinesFB, _ := railCatalog()
	fbRefs := map[string]bool{}
	for _, raw := range catLinesFB {
		fbRefs[raw.(*Obj).Str("lineRef")] = true
	}
	for _, want := range []string{"sagales:808", "sagales:849", "sagales:N82"} {
		if !fbRefs[want] {
			t.Errorf("expected fallback %s when moventis is absent", want)
		}
	}
}

func TestSagalesEmptyPollClearsCachedBuses(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	nowMs := now.UnixMilli()

	// 1. parseSagalesResponse must return non-nil empty slice for empty/null bus payloads.
	for _, body := range []string{`{"bus":{"entities":[]}}`, `{"bus":null}`} {
		_, _, _, _, _, buses, _, err := parseSagalesResponse(680, 0, "N82", nil, []byte(body), now)
		if err != nil {
			t.Fatalf("parseSagalesResponse(%s) err = %v", body, err)
		}
		if buses == nil || len(buses) != 0 {
			t.Fatalf("parseSagalesResponse(%s) buses = %#v, want non-nil empty slice", body, buses)
		}
	}

	var mode atomic.Int32 // 0=active bus, 1=503 error, 2=malformed JSON, 3=empty entities
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 0:
			fmt.Fprintf(w, `{
				"bus": {"entities": [{
					"id": "e1",
					"vehicle": {
						"currentStatus": "IN_TRANSIT_TO",
						"stopId": "s1",
						"timestamp": %d,
						"postion": {"latitude": 41.54, "longitude": 2.44, "bearing": 90, "speed": 6.0},
						"trip": {"tripId": "T1", "directionId": "0", "headSign": "Malgrat"},
						"vehicle": {"id": "V100"}
					}
				}]}
			}`, nowMs-5_000)
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
		case 2:
			_, _ = w.Write([]byte(`{bad-json`))
		case 3:
			_, _ = w.Write([]byte(`{"bus":{"entities":[]}}`))
		}
	}))
	defer srv.Close()

	p := &sagalesPoller{
		lineIDs: []int{680},
		baseURL: srv.URL,
		client:  srv.Client(),
		guard:   newUpstreamBackoff(),
		lines: map[int]*sagalesLineMeta{
			680: {
				RouteID: 680, Code: "N82", Name: "Barcelona - Malgrat",
				Dirs: [2]*sagalesDirMeta{
					{DirID: 0, Stops: []sagalesStop{{ID: "s1", Name: "Mataró", Lat: 41.54, Lon: 2.44}}},
				},
			},
		},
		byCode:      map[string][]int{"N82": {680}},
		buses:       map[string][]sagalesBus{},
		preds:       map[string][]sagalesStopPred{},
		stopName:    map[string]string{"s1": "Mataró"},
		lastActive:  map[string]time.Time{},
		staticTried: map[string]bool{"680:0": true},
	}

	prev := sagalesLive.Swap(p)
	t.Cleanup(func() { sagalesLive.Store(prev) })

	// Poll active bus.
	mode.Store(0)
	if err := p.pollOne(ctx, 680, 0, false); err != nil {
		t.Fatalf("pollOne active failed: %v", err)
	}
	checkNow := time.Now()
	if lineBuses, _ := sagalesLineBuses("N82", "0", checkNow); len(lineBuses) != 1 {
		t.Fatalf("expected 1 live line bus, got %d", len(lineBuses))
	}
	if allVeh := sagalesAllVehicles(checkNow, nil); len(allVeh) != 1 {
		t.Fatalf("expected 1 vehicle in sagalesAllVehicles, got %d", len(allVeh))
	}
	if cnt := sagalesVehicleCounts(checkNow, nil); cnt.Total != 1 || cnt.LiveGps != 1 {
		t.Fatalf("expected counts (1,1), got %+v", cnt)
	}

	// Transient HTTP 503 and JSON parse errors must preserve cached buses.
	mode.Store(1)
	if err := p.pollOne(ctx, 680, 0, false); err == nil {
		t.Fatal("expected HTTP 503 error")
	}
	mode.Store(2)
	if err := p.pollOne(ctx, 680, 0, false); err == nil {
		t.Fatal("expected JSON parse error")
	}
	if lineBuses, _ := sagalesLineBuses("N82", "0", checkNow); len(lineBuses) != 1 {
		t.Fatalf("transient errors must preserve cached bus, got %d", len(lineBuses))
	}

	// Valid empty payload must clear cached buses immediately across all endpoints.
	mode.Store(3)
	if err := p.pollOne(ctx, 680, 0, false); err != nil {
		t.Fatalf("pollOne empty failed: %v", err)
	}
	if lineBuses, stale := sagalesLineBuses("N82", "0", checkNow); len(lineBuses) != 0 || stale != 0 {
		t.Fatalf("expected empty sagalesLineBuses after empty poll, got live=%d stale=%d", len(lineBuses), stale)
	}
	if allVeh := sagalesAllVehicles(checkNow, nil); len(allVeh) != 0 {
		t.Fatalf("expected empty sagalesAllVehicles after empty poll, got %d", len(allVeh))
	}
	if cnt := sagalesVehicleCounts(checkNow, nil); cnt.Total != 0 || cnt.LiveGps != 0 {
		t.Fatalf("expected zero sagalesVehicleCounts after empty poll, got %+v", cnt)
	}
}

func TestSagalesStopPredictionsFreshnessCutoff(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)
	nowMs := now.UnixMilli()

	// 1. parseSagalesResponse stamps FetchedAtMs and ObservedMs.
	raw := []byte(fmt.Sprintf(`{
		"bus": {"entities": [{
			"id": "e1",
			"tripUpdate": {"stopTimeUpdate": [{"stopId":"280","realTime":true,"arrival":{"delay":60,"time":%d}}]},
			"vehicle": {
				"timestamp": %d,
				"postion": {"latitude": 41.62, "longitude": 2.68},
				"trip": {"tripId": "T_PARSED", "headSign": "Calella"},
				"vehicle": {"id": "0930"}
			}
		}]}
	}`, nowMs+300_000, nowMs-15_000))
	_, _, _, _, _, _, preds, err := parseSagalesResponse(691, 0, "691", nil, raw, now)
	if err != nil || len(preds) != 1 {
		t.Fatalf("parseSagalesResponse preds = %+v, err = %v", preds, err)
	}
	if preds[0].FetchedAtMs != nowMs || preds[0].ObservedMs != nowMs-15_000 {
		t.Fatalf("expected FetchedAtMs=%d ObservedMs=%d, got %+v", nowMs, nowMs-15_000, preds[0])
	}

	// 2. sagalesStopDepartures drops stale FetchedAtMs, stale ObservedMs, and zero FetchedAtMs
	//    while serving fresh real-time and scheduled departures.
	prev := sagalesLive.Swap(nil)
	t.Cleanup(func() { sagalesLive.Store(prev) })

	stop := rtLineStop{ID: "280", Name: "Calella", Lat: 41.613, Lon: 2.660}
	staleFetchMs := nowMs - (sagalesStaleSec+1)*1000
	freshFetchMs := nowMs - 30_000
	p := &sagalesPoller{
		lineIDs: []int{691},
		lines: map[int]*sagalesLineMeta{
			691: {RouteID: 691, Code: "691", Dirs: [2]*sagalesDirMeta{{DirID: 0, Stops: []sagalesStop{{ID: "280", Name: "Calella"}}}}},
		},
		byCode: map[string][]int{"691": {691}},
		preds: map[string][]sagalesStopPred{
			"691:280": {
				{LineCode: "691", DirID: 0, TripID: "T_FRESH", StopID: "280", ArriveMs: nowMs + 180_000, FetchedAtMs: freshFetchMs, ObservedMs: freshFetchMs, RealTime: true},
				{LineCode: "691", DirID: 0, TripID: "T_STALE_FETCH", StopID: "280", ArriveMs: nowMs + 240_000, FetchedAtMs: staleFetchMs, RealTime: true},
				{LineCode: "691", DirID: 0, TripID: "T_STALE_OBS", StopID: "280", ArriveMs: nowMs + 300_000, FetchedAtMs: freshFetchMs, ObservedMs: staleFetchMs, RealTime: true},
				{LineCode: "691", DirID: 0, TripID: "T_ZERO_FETCH", StopID: "280", ArriveMs: nowMs + 360_000, FetchedAtMs: 0, RealTime: true},
				{LineCode: "691", DirID: 0, TripID: "T_SCHED", StopID: "280", ArriveMs: nowMs + 420_000, FetchedAtMs: staleFetchMs, RealTime: false},
			},
		},
	}
	sagalesLive.Store(p)

	deps := sagalesStopDepartures(stop, "691", "0", now).Arr("departures")
	if len(deps) != 2 {
		t.Fatalf("expected 2 departures (T_FRESH + T_SCHED), got %d: %s", len(deps), toJSON(deps))
	}
	if deps[0].(*Obj).Str("tripId") != "T_FRESH" || deps[0].(*Obj).Get("isRealTime") != true {
		t.Errorf("expected fresh real-time first, got %s", toJSON(deps[0]))
	}
	if deps[1].(*Obj).Str("tripId") != "T_SCHED" || deps[1].(*Obj).Get("isRealTime") != false {
		t.Errorf("expected scheduled second, got %s", toJSON(deps[1]))
	}

	// 3. pollOne cache pruning drops other-direction predictions whose FetchedAtMs exceeds sagalesStaleSec.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"bus":{"entities":[]}}`))
	}))
	defer srv.Close()

	realNowMs := time.Now().UnixMilli()
	p.baseURL = srv.URL
	p.client = srv.Client()
	p.guard = newUpstreamBackoff()
	p.buses = map[string][]sagalesBus{}
	p.preds["691:280"] = []sagalesStopPred{
		{LineCode: "691", DirID: 1, TripID: "DIR1_FRESH", StopID: "280", ArriveMs: realNowMs + 600_000, FetchedAtMs: realNowMs - 10_000, RealTime: true},
		{LineCode: "691", DirID: 1, TripID: "DIR1_EXPIRED", StopID: "280", ArriveMs: realNowMs + 900_000, FetchedAtMs: realNowMs - (sagalesStaleSec+60)*1000, RealTime: true},
	}
	if err := p.pollOne(context.Background(), 691, 0, false); err != nil {
		t.Fatalf("pollOne prune failed: %v", err)
	}
	p.mu.RLock()
	kept := append([]sagalesStopPred(nil), p.preds["691:280"]...)
	p.mu.RUnlock()
	if len(kept) != 1 || kept[0].TripID != "DIR1_FRESH" {
		t.Fatalf("expected only DIR1_FRESH retained after pollOne pruning, got %+v", kept)
	}
}

func TestSagalesAnalyticsSuppressionFreshnessAndGapLines(t *testing.T) {
	mkProf := func(code string, pts ...[2]float64) *rtLineProfile {
		stops := make([]rtLineStop, len(pts))
		geom := make([][2]float64, len(pts))
		for i, pt := range pts {
			stops[i] = rtLineStop{ID: fmt.Sprintf("%s-S%d", code, i+1), Name: fmt.Sprintf("Stop %d", i+1), Lat: pt[0], Lon: pt[1]}
			geom[i] = pt
		}
		return &rtLineProfile{
			Code:       code,
			Directions: []rtLineDirection{{DirectionID: 0, Stops: stops, Geometry: geom}},
		}
	}

	prevMov, hadMov := rtCatalog.Load(movAgencyID)
	prevSag, hadSag := rtCatalog.Load(sagalesAgencyID)
	prevBG := busGapsLive.Load()
	liveDelaysLive.mu.Lock()
	prevDelayBucket := liveDelaysLive.byAgency[sagalesAgencyID]
	delete(liveDelaysLive.byAgency, sagalesAgencyID)
	liveDelaysLive.mu.Unlock()
	t.Cleanup(func() {
		if hadMov {
			rtCatalog.Store(movAgencyID, prevMov)
		} else {
			rtCatalog.Delete(movAgencyID)
		}
		if hadSag {
			rtCatalog.Store(sagalesAgencyID, prevSag)
		} else {
			rtCatalog.Delete(sagalesAgencyID)
		}
		busGapsLive.Store(prevBG)
		liveDelaysLive.mu.Lock()
		if prevDelayBucket != nil {
			liveDelaysLive.byAgency[sagalesAgencyID] = prevDelayBucket
		} else {
			delete(liveDelaysLive.byAgency, sagalesAgencyID)
		}
		liveDelaysLive.mu.Unlock()
	})

	rtCatalog.Store(movAgencyID, &rtCatalogOp{
		AgencyID: movAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "808", Name: "Moventis 808"}, {Code: "849", Name: "Moventis 849"}},
		Profiles: map[string]*rtLineProfile{
			"808": mkProf("808", [2]float64{41.5381, 2.4447}, [2]float64{41.4820, 2.3180}),
			"849": mkProf("849", [2]float64{41.5400, 2.4460}, [2]float64{41.4950, 2.3550}),
		},
	})
	rtCatalog.Store(sagalesAgencyID, &rtCatalogOp{
		AgencyID: sagalesAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "808", Name: "Sagalés 808"},
			{Code: "849", Name: "Sagalés 849"},
			{Code: "N82", Name: "Sagalés N82"},
		},
		Profiles: map[string]*rtLineProfile{
			"808": mkProf("808", [2]float64{41.5382, 2.4448}, [2]float64{41.4821, 2.3181}),
			"849": mkProf("849", [2]float64{41.5401, 2.4461}, [2]float64{41.4951, 2.3551}),
			"N82": mkProf("N82", [2]float64{41.3900, 2.1700}, [2]float64{41.5400, 2.4400}),
		},
	})

	// 1. gapLinesForAgency("sagales") omits suppressed 808 and 849 while keeping N82.
	gotLines := gapLinesForAgency(sagalesAgencyID)
	if string(toJSON(gotLines)) != `["N82"]` {
		t.Fatalf("gapLinesForAgency(sagales) = %s, want [\"N82\"]", toJSON(gotLines))
	}

	// 2. pollOne skips liveDelaysLive and busGapsLive for suppressed lines (808, 849),
	//    zero timestamps, and stale observations; records fresh active line N82.
	bg := newBusGapStore("")
	busGapsLive.Store(bg)

	nowMs := time.Now().UnixMilli()
	freshObs := nowMs - 10_000
	staleObs := nowMs - (sagalesStaleSec+60)*1000

	var nextBody atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(nextBody.Load().(string)))
	}))
	defer srv.Close()

	mkBusBody := func(code, vehID, tripID string, obsMs int64) string {
		return fmt.Sprintf(`{
			"linia": {"id":%q,"shortName":%q},
			"bus": {"entities": [{
				"id": "e1",
				"tripUpdate": {"stopTimeUpdate": [{"stopId":"s1","realTime":true,"arrival":{"delay":240,"time":%d}}]},
				"vehicle": {
					"currentStatus": "IN_TRANSIT_TO",
					"stopId": "s1",
					"timestamp": %d,
					"postion": {"latitude": 41.54, "longitude": 2.44, "bearing": 90, "speed": 5.0},
					"trip": {"tripId": %q, "directionId": "0", "headSign": "Dest"},
					"vehicle": {"id": %q}
				}
			}]}
		}`, code, code, nowMs+300_000, obsMs, tripID, vehID)
	}

	p := &sagalesPoller{
		lineIDs:     []int{808, 849, 680},
		baseURL:     srv.URL,
		client:      srv.Client(),
		guard:       newUpstreamBackoff(),
		lines:       map[int]*sagalesLineMeta{808: {RouteID: 808, Code: "808"}, 849: {RouteID: 849, Code: "849"}, 680: {RouteID: 680, Code: "N82"}},
		byCode:      map[string][]int{"808": {808}, "849": {849}, "N82": {680}},
		buses:       map[string][]sagalesBus{},
		preds:       map[string][]sagalesStopPred{},
		stopName:    map[string]string{"s1": "Mataró"},
		lastActive:  map[string]time.Time{},
		staticTried: map[string]bool{},
	}

	ctx := context.Background()
	for _, tc := range []struct {
		routeID int
		code    string
		vehID   string
		tripID  string
		obsMs   int64
	}{
		{808, "808", "V808", "T808", freshObs},
		{849, "849", "V849", "T849", freshObs},
		{680, "N82", "VZERO", "TZERO", 0},
		{680, "N82", "VSTALE", "TSTALE", staleObs},
	} {
		nextBody.Store(mkBusBody(tc.code, tc.vehID, tc.tripID, tc.obsMs))
		if err := p.pollOne(ctx, tc.routeID, 0, false); err != nil {
			t.Fatalf("pollOne(%s/%s) failed: %v", tc.code, tc.vehID, err)
		}
	}

	liveDelaysLive.mu.RLock()
	bucketAfterSkipped := liveDelaysLive.byAgency[sagalesAgencyID]
	var sampleCount int
	if bucketAfterSkipped != nil {
		sampleCount = len(bucketAfterSkipped.samples)
	}
	liveDelaysLive.mu.RUnlock()
	if sampleCount != 0 {
		t.Fatalf("expected 0 liveDelaysLive samples for suppressed/zero/stale buses, got %d", sampleCount)
	}
	bg.mu.Lock()
	detAfterSkipped := bg.gpsDet[sagalesAgencyID]
	bg.mu.Unlock()
	if detAfterSkipped != nil {
		t.Fatalf("expected busGapsLive detector not initialized for suppressed/zero/stale buses, got %+v", detAfterSkipped)
	}

	// Fresh active N82 bus must be recorded by both liveDelaysLive and busGapsLive.
	nextBody.Store(mkBusBody("N82", "VN82", "TN82", freshObs))
	if err := p.pollOne(ctx, 680, 0, false); err != nil {
		t.Fatalf("pollOne(N82/fresh) failed: %v", err)
	}
	if st := liveDelaysLive.lineStats24h(sagalesAgencyID, "N82", time.Now()); st == nil {
		t.Fatal("expected liveDelaysLive to record fresh active N82 bus")
	}
	bg.mu.Lock()
	det := bg.gpsDet[sagalesAgencyID]
	var tracked bool
	if det != nil {
		_, tracked = det.last["VN82"]
	}
	bg.mu.Unlock()
	if !tracked {
		t.Fatal("expected busGapsLive to observe fresh active N82 bus VN82")
	}
}
