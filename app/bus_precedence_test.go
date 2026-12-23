package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func saveAndRestoreCatalogAgencies(t *testing.T, agencies ...string) {
	t.Helper()
	type saved struct {
		val any
		ok  bool
	}
	prev := make(map[string]saved, len(agencies))
	for _, id := range agencies {
		v, ok := rtCatalog.Load(id)
		prev[id] = saved{val: v, ok: ok}
	}
	t.Cleanup(func() {
		for _, id := range agencies {
			if s := prev[id]; s.ok {
				rtCatalog.Store(id, s.val)
			} else {
				rtCatalog.Delete(id)
			}
		}
		busCatalogPrecCache.Store(nil)
		ambCatalogCacheMu.Lock()
		ambCatalogCache = nil
		ambCatalogCacheMu.Unlock()
	})
}

func saveAndRestoreBusPollers(t *testing.T) {
	t.Helper()
	prevMov := movLive.Swap(nil)
	prevAmb := ambVehLive.Swap(nil)
	prevSag := sagalesLive.Swap(nil)
	prevGir := gironaFleetLive.Swap(nil)
	prevLle := lleidaFleetLive.Swap(nil)
	prevNap := movNapFleetLive.Swap(nil)
	prevReus := reusFleetLive.Swap(nil)
	t.Cleanup(func() {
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
}

func mkTestBusProfile(code string, pts ...[2]float64) *rtLineProfile {
	stops := make([]*rtLineStop, 0, len(pts))
	for i, pt := range pts {
		stops = append(stops, &rtLineStop{
			ID:   code + "_S" + numToString(float64(i+1)),
			Name: code + " Stop " + numToString(float64(i+1)),
			Lat:  pt[0],
			Lon:  pt[1],
		})
	}
	return &rtLineProfile{
		Code: code,
		Directions: []rtLineDirection{{
			DirectionID: 0,
			Headsign:    code + " Dest",
			Stops:       stops,
			Geometry:    pts,
		}},
	}
}

func TestBusCatalogPrecedenceCacheAndGeoOverlap(t *testing.T) {
	saveAndRestoreCatalogAgencies(t,
		movAgencyID, ambAgencyID, sagalesAgencyID,
		movSarbusAgencyID, movVallesAgencyID, gencatBusAgencyID,
	)

	rtCatalog.Store(movAgencyID, &rtCatalogOp{
		AgencyID: movAgencyID, Mode: "bus",
		Lines: []rtRoute{{Code: "808", Name: "Mataró - Argentona"}, {Code: "849", Name: "Mataró - Òrrius"}},
		Profiles: map[string]*rtLineProfile{
			"808": mkTestBusProfile("808", [2]float64{41.538, 2.444}, [2]float64{41.555, 2.401}),
			"849": mkTestBusProfile("849", [2]float64{41.540, 2.446}, [2]float64{41.557, 2.356}),
		},
	})
	rtCatalog.Store(ambAgencyID, &rtCatalogOp{
		AgencyID: ambAgencyID, Mode: "bus",
		Lines: []rtRoute{{Code: "A1", Name: "Aerobús T1"}},
		Profiles: map[string]*rtLineProfile{
			"A1": mkTestBusProfile("A1", [2]float64{41.297, 2.078}, [2]float64{41.387, 2.170}),
		},
	})
	rtCatalog.Store(sagalesAgencyID, &rtCatalogOp{
		AgencyID: sagalesAgencyID, Mode: "bus",
		Lines: []rtRoute{{Code: "808", Name: "Sagalés 808"}, {Code: "849", Name: "Sagalés 849"}, {Code: "N82", Name: "Sagalés N82"}},
		Profiles: map[string]*rtLineProfile{
			"808": mkTestBusProfile("808", [2]float64{41.5382, 2.4448}, [2]float64{41.5552, 2.4012}),
			"849": mkTestBusProfile("849", [2]float64{41.5401, 2.4461}, [2]float64{41.5571, 2.3561}),
			"N82": mkTestBusProfile("N82", [2]float64{41.390, 2.170}, [2]float64{41.540, 2.440}),
		},
	})
	rtCatalog.Store(movSarbusAgencyID, &rtCatalogOp{
		AgencyID: movSarbusAgencyID, Mode: "bus",
		Lines: []rtRoute{{Code: "A1", Name: "Sabadell - BCN"}, {Code: "B1", Name: "Sabadell - Badia"}},
		Profiles: map[string]*rtLineProfile{
			// Sabadell A1 is ~25 km from Aerobús A1 -> must NOT be suppressed.
			"A1": mkTestBusProfile("A1", [2]float64{41.546, 2.108}, [2]float64{41.500, 2.125}),
			"B1": mkTestBusProfile("B1", [2]float64{41.546, 2.108}, [2]float64{41.510, 2.115}),
		},
	})
	rtCatalog.Store(movVallesAgencyID, &rtCatalogOp{
		AgencyID: movVallesAgencyID, Mode: "bus",
		Lines: []rtRoute{{Code: "B1", Name: "Vallès B1 dup"}, {Code: "CV1", Name: "Cerdanyola CV1"}},
		Profiles: map[string]*rtLineProfile{
			"B1":  mkTestBusProfile("B1", [2]float64{41.5461, 2.1081}, [2]float64{41.5101, 2.1151}),
			"CV1": mkTestBusProfile("CV1", [2]float64{41.491, 2.141}, [2]float64{41.499, 2.132}),
		},
	})
	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		AgencyID: gencatBusAgencyID, Mode: "bus",
		Lines: []rtRoute{{Code: "CV1", Name: "Gencat CV1 dup"}},
		Profiles: map[string]*rtLineProfile{
			"CV1": mkTestBusProfile("CV1", [2]float64{41.4912, 2.1412}, [2]float64{41.4992, 2.1322}),
		},
	})

	prec1 := cachedBusCatalogPrecedence()
	prec2 := cachedBusCatalogPrecedence()
	if prec1 != prec2 {
		t.Fatalf("expected cachedBusCatalogPrecedence to return cached pointer on repeated calls")
	}

	// Verify lock-free, zero-allocation hot read path.
	allocs := testing.AllocsPerRun(50, func() {
		p := cachedBusCatalogPrecedence()
		_ = p.isSuppressed(sagalesAgencyID, "808")
	})
	if allocs > 0 {
		t.Fatalf("cachedBusCatalogPrecedence hot read allocated %.1f allocs/op, want 0", allocs)
	}

	// Overlapping routes suppressed by higher-precedence operators.
	for _, tc := range []struct {
		agency, code string
		want         bool
	}{
		{movAgencyID, "808", false},
		{sagalesAgencyID, "808", true},
		{sagalesAgencyID, "849", true},
		{sagalesAgencyID, "N82", false},
		{ambAgencyID, "A1", false},
		{movSarbusAgencyID, "A1", false}, // non-overlapping distant town preserved
		{movSarbusAgencyID, "B1", false},
		{movVallesAgencyID, "B1", true}, // shadowed by moventis_sarbus
		{movVallesAgencyID, "CV1", false},
		{gencatBusAgencyID, "CV1", true}, // shadowed by moventis_valles
	} {
		if got := prec1.isSuppressed(tc.agency, tc.code); got != tc.want {
			t.Errorf("isSuppressed(%q, %q) = %v, want %v", tc.agency, tc.code, got, tc.want)
		}
	}

	// Updating rtCatalog invalidates the cache automatically.
	rtCatalog.Delete(movAgencyID)
	prec3 := cachedBusCatalogPrecedence()
	if prec3 == prec1 {
		t.Fatalf("expected cache invalidation after rtCatalog.Delete(moventis)")
	}
	if prec3.isSuppressed(sagalesAgencyID, "808") || prec3.isSuppressed(sagalesAgencyID, "849") {
		t.Fatalf("expected sagales 808/849 to be restored when moventis is absent")
	}
}

func TestBusPrecedenceMoventisVsSagales808And849(t *testing.T) {
	saveAndRestoreCatalogAgencies(t, movAgencyID, sagalesAgencyID)
	saveAndRestoreBusPollers(t)

	now := time.Now()
	nowMs := now.UnixMilli()

	// Publish overlapping 808 and 849 catalogs for both moventis and sagales.
	rtCatalog.Store(movAgencyID, &rtCatalogOp{
		AgencyID: movAgencyID, Mode: "bus",
		Lines: []rtRoute{{Code: "808", Name: "Mataró - Argentona"}, {Code: "849", Name: "Mataró - Òrrius"}},
		Profiles: map[string]*rtLineProfile{
			"808": mkTestBusProfile("808", [2]float64{41.538, 2.444}, [2]float64{41.555, 2.401}),
			"849": mkTestBusProfile("849", [2]float64{41.540, 2.446}, [2]float64{41.557, 2.356}),
		},
	})
	rtCatalog.Store(sagalesAgencyID, &rtCatalogOp{
		AgencyID: sagalesAgencyID, Mode: "bus",
		Lines: []rtRoute{{Code: "808", Name: "Sagalés 808"}, {Code: "849", Name: "Sagalés 849"}, {Code: "N82", Name: "Sagalés N82"}},
		Profiles: map[string]*rtLineProfile{
			"808": mkTestBusProfile("808", [2]float64{41.5382, 2.4448}, [2]float64{41.5552, 2.4012}),
			"849": mkTestBusProfile("849", [2]float64{41.5401, 2.4461}, [2]float64{41.5571, 2.3561}),
			"N82": mkTestBusProfile("N82", [2]float64{41.390, 2.170}, [2]float64{41.540, 2.440}),
		},
	})

	// Populate movLive with active predictions on 808 and 849.
	st := &movStatic{
		Lines: map[int]movLine{
			808: {ID: 808, Code: "808", Name: "Mataró - Argentona", Color: "#007a5a", TextColor: "#ffffff"},
			849: {ID: 849, Code: "849", Name: "Mataró - Òrrius", Color: "#007a5a", TextColor: "#ffffff"},
		},
		Routes: map[int][]movRoute{
			808: {{LineID: 808, Trayecto: 1, Dest: "Argentona", Stops: []movStop{
				{ID: 8081, Name: "Mataró", Lat: 41.538, Lon: 2.444, Km: 0.0},
				{ID: 8082, Name: "Argentona", Lat: 41.555, Lon: 2.401, Km: 4.5},
			}}},
			849: {{LineID: 849, Trayecto: 1, Dest: "Òrrius", Stops: []movStop{
				{ID: 8491, Name: "Mataró", Lat: 41.540, Lon: 2.446, Km: 0.0},
				{ID: 8492, Name: "Òrrius", Lat: 41.557, Lon: 2.356, Km: 7.0},
			}}},
		},
	}
	mp := &movPoller{}
	mp.snap.Store(&movSnapshot{
		Static: st,
		Lines:  []int{808, 849},
		Preds: map[[3]int]movPrediction{
			{808, 1, 8082}: {LineID: 808, Trayecto: 1, StopID: 8082, EtaSec: []float64{240}, At: now.Add(-15 * time.Second)},
			{849, 1, 8492}: {LineID: 849, Trayecto: 1, StopID: 8492, EtaSec: []float64{300}, At: now.Add(-15 * time.Second)},
		},
	})
	movLive.Store(mp)

	// Populate sagalesLive with live GPS buses on 808, 849, and N82.
	sp := &sagalesPoller{
		lineIDs: []int{808, 849, 680},
		lines: map[int]*sagalesLineMeta{
			808: {RouteID: 808, Code: "808", Name: "Sagalés 808"},
			849: {RouteID: 849, Code: "849", Name: "Sagalés 849"},
			680: {RouteID: 680, Code: "N82", Name: "Sagalés N82"},
		},
		byCode: map[string][]int{"808": {808}, "849": {849}, "N82": {680}},
		buses: map[string][]sagalesBus{
			"808:0": {{VehicleID: "S808", LineCode: "808", Lat: 41.545, Lon: 2.420, ObservedMs: nowMs}},
			"849:0": {{VehicleID: "S849", LineCode: "849", Lat: 41.548, Lon: 2.400, ObservedMs: nowMs}},
			"680:0": {{VehicleID: "SN82", LineCode: "N82", Lat: 41.450, Lon: 2.250, ObservedMs: nowMs}},
		},
	}
	sagalesLive.Store(sp)

	// 1. sagalesAllVehicles and sagalesVehicleCounts suppress 808 & 849, keeping only N82.
	sagVehs := sagalesAllVehicles(now, nil)
	if len(sagVehs) != 1 || sagVehs[0].(*Obj).Str("lineCode") != "N82" {
		t.Fatalf("sagalesAllVehicles = %s, want only [N82]", toJSON(sagVehs))
	}
	sagCounts := sagalesVehicleCounts(now, nil)
	if want := (feedVehicleCounts{Total: 1, LiveGps: 1}); sagCounts != want {
		t.Fatalf("sagalesVehicleCounts = %+v, want %+v", sagCounts, want)
	}

	// 2. /api/moventis emits only moventis for 808 & 849 and sagales for N82.
	s := &Server{w: &World{}}
	req := httptest.NewRequest(http.MethodGet, "/api/moventis?includeDelays=false", nil)
	xr := &xreq{r: req, method: http.MethodGet, query: parseQuery("includeDelays=false")}
	res := newXres(httptest.NewRecorder(), xr)
	if err := s.hMoventis(xr, res); err != nil {
		t.Fatalf("hMoventis error: %v", err)
	}
	parsed, err := parseJSON(res.body)
	if err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	vehs, _ := parsed.(*Obj).Get("vehicles").([]any)
	byCodeAgencies := map[string]map[string]int{}
	for _, raw := range vehs {
		o := raw.(*Obj)
		lc := o.Str("lineCode")
		ag := o.Str("agencyId")
		if byCodeAgencies[lc] == nil {
			byCodeAgencies[lc] = map[string]int{}
		}
		byCodeAgencies[lc][ag]++
	}
	for _, code := range []string{"808", "849"} {
		if byCodeAgencies[code][sagalesAgencyID] != 0 {
			t.Errorf("/api/moventis unexpectedly emitted sagales vehicle for route %s", code)
		}
		if byCodeAgencies[code][movAgencyID] == 0 {
			t.Errorf("/api/moventis missing moventis vehicle for route %s", code)
		}
	}
	if byCodeAgencies["N82"][sagalesAgencyID] != 1 {
		t.Errorf("/api/moventis expected 1 sagales N82 vehicle, got %v", byCodeAgencies["N82"])
	}

	// 3. MCP status reports exact deduplicated counts for sagales.
	mcp := s.mcpBuildCataloniaFeedsStatusAt(now)
	busPollers, _ := mcp.Get("busPollers").([]any)
	foundSag := false
	for _, raw := range busPollers {
		o := raw.(*Obj)
		if o.Str("id") == "sagales" {
			foundSag = true
			if o.Num("totalVehicles") != 1 || o.Num("liveGps") != 1 {
				t.Fatalf("MCP sagales poller counts = (total=%v, liveGps=%v), want (1, 1)", o.Num("totalVehicles"), o.Num("liveGps"))
			}
		}
	}
	if !foundSag {
		t.Fatal("MCP status missing sagales busPoller")
	}

	// 4. Disabling moventis catalog restores sagales 808 & 849 automatically.
	rtCatalog.Delete(movAgencyID)
	if got := sagalesVehicleCounts(now, nil); got != (feedVehicleCounts{Total: 3, LiveGps: 3}) {
		t.Fatalf("sagalesVehicleCounts after moventis removed = %+v, want {Total:3 LiveGps:3}", got)
	}
	if got := len(sagalesAllVehicles(now, nil)); got != 3 {
		t.Fatalf("sagalesAllVehicles after moventis removed = %d, want 3", got)
	}
}

func TestBusPrecedenceAmbVsMoventisSarbusAndVallesWithOutageFallback(t *testing.T) {
	saveAndRestoreCatalogAgencies(t, ambAgencyID, movSarbusAgencyID, movVallesAgencyID, gencatBusAgencyID)
	saveAndRestoreBusPollers(t)

	// Confirm ambBusCatalogCandidates includes movVallesOperator before gencatBusOperator.
	cands := ambBusCatalogCandidates()
	vallesIdx, gencatIdx := -1, -1
	for i, c := range cands {
		if c.ID == movVallesAgencyID {
			vallesIdx = i
		}
		if c.ID == gencatBusAgencyID {
			gencatIdx = i
		}
	}
	if vallesIdx < 0 || gencatIdx < 0 || vallesIdx >= gencatIdx {
		t.Fatalf("ambBusCatalogCandidates order invalid: vallesIdx=%d gencatIdx=%d", vallesIdx, gencatIdx)
	}

	now := time.Now()
	rtCatalog.Store(ambAgencyID, &rtCatalogOp{
		AgencyID: ambAgencyID, Mode: "bus",
		Lines: []rtRoute{{Code: "A1", Name: "Aerobús T1"}},
		Profiles: map[string]*rtLineProfile{
			"A1": mkTestBusProfile("A1", [2]float64{41.297, 2.078}, [2]float64{41.387, 2.170}),
		},
	})
	rtCatalog.Store(movSarbusAgencyID, &rtCatalogOp{
		AgencyID: movSarbusAgencyID, Mode: "bus",
		Lines: []rtRoute{
			{Code: "A1", Name: "Sabadell - BCN"},
			{Code: "B2", Name: "Sabadell - Ripollet"},
		},
		Profiles: map[string]*rtLineProfile{
			"A1": mkTestBusProfile("A1", [2]float64{41.546, 2.108}, [2]float64{41.500, 2.125}),
			"B2": mkTestBusProfile("B2", [2]float64{41.546, 2.108}, [2]float64{41.498, 2.155}),
		},
	})
	rtCatalog.Store(movVallesAgencyID, &rtCatalogOp{
		AgencyID: movVallesAgencyID, Mode: "bus",
		Lines: []rtRoute{{Code: "CV1", Name: "Cerdanyola CV1"}},
		Profiles: map[string]*rtLineProfile{
			"CV1": mkTestBusProfile("CV1", [2]float64{41.491, 2.141}, [2]float64{41.499, 2.132}),
		},
	})

	// Moventis NAP + Vallès estimated snapshot has A1 (Sabadell), B2 (Sarbus), CV1 (Vallès).
	obsAt := now.Add(-20 * time.Second)
	movNapFleetLive.Store(&movNapFleetSnap{
		at: obsAt,
		vehicles: []estimatedBusRecord{
			newEstimatedBusRecord(O("id", "SARBUS_BUS_A1_EST_0_1", "agencyId", movSarbusAgencyID, "lineCode", "A1", "lat", 41.546, "lon", 2.108, "isEstimated", true, "isRealTime", false), obsAt, 0, false, 20*time.Minute),
			newEstimatedBusRecord(O("id", "SARBUS_BUS_B2_EST_0_1", "agencyId", movSarbusAgencyID, "lineCode", "B2", "lat", 41.510, "lon", 2.140, "isEstimated", true, "isRealTime", false), obsAt, 0, false, 20*time.Minute),
			newEstimatedBusRecord(O("id", "VALLES_BUS_CV1_EST_0_1", "agencyId", movVallesAgencyID, "lineCode", "CV1", "lat", 41.495, "lon", 2.137, "isEstimated", true, "isRealTime", false), obsAt, 0, false, 20*time.Minute),
		},
	})

	// AMB GPS has fresh vehicles for amb:A1 (airport), moventis_sarbus:B2 (Ripollet), and moventis_valles:CV1 (Cerdanyola).
	// Notice AMB does NOT have a GPS vehicle for moventis_sarbus:A1 in Sabadell.
	ambP := &ambVehPoller{}
	ambP.snap.Store(&ambVehSnapshot{
		At: now,
		ByLine: map[string][]ambVeh{
			"a1":  {{Line: "A1", Dir: 1, Lat: 41.298, Lon: 2.079, VehID: "AERO1", ObservedAt: now}},
			"b2":  {{Line: "B2", Dir: 1, Lat: 41.499, Lon: 2.154, VehID: "SARB2", ObservedAt: now}},
			"cv1": {{Line: "CV1", Dir: 1, Lat: 41.492, Lon: 2.140, VehID: "VALCV1", ObservedAt: now}},
		},
	})
	ambVehLive.Store(ambP)

	// 1. AMB catalog resolves CV1 -> moventis_valles, B2 -> moventis_sarbus, A1 -> amb.
	ambVehs := ambCatalogVehicles(now, nil)
	if len(ambVehs) != 3 {
		t.Fatalf("ambCatalogVehicles = %d, want 3 (%s)", len(ambVehs), toJSON(ambVehs))
	}
	ambAgencyByVeh := map[string]string{}
	for _, raw := range ambVehs {
		o := raw.(*Obj)
		ambAgencyByVeh[o.Str("vehicleId")] = o.Str("agencyId")
	}
	if ambAgencyByVeh["AERO1"] != ambAgencyID || ambAgencyByVeh["SARB2"] != movSarbusAgencyID || ambAgencyByVeh["VALCV1"] != movVallesAgencyID {
		t.Fatalf("unexpected AMB resolved agencies: %+v", ambAgencyByVeh)
	}

	// 2. movNapAllVehicles and movNapVehicleCounts suppress B2 & CV1 (covered by fresh AMB GPS)
	//    while preserving moventis_sarbus:A1 (only Aerobús amb:A1 has AMB GPS 25 km away).
	napVehs := movNapAllVehicles(now, nil)
	if len(napVehs) != 1 || napVehs[0].(*Obj).Str("id") != "SARBUS_BUS_A1_EST_0_1" {
		t.Fatalf("movNapAllVehicles = %s, want only [SARBUS_BUS_A1_EST_0_1]", toJSON(napVehs))
	}
	napCounts := movNapVehicleCounts(now, nil)
	if want := (feedVehicleCounts{Total: 1, Estimated: 1}); napCounts != want {
		t.Fatalf("movNapVehicleCounts = %+v, want %+v", napCounts, want)
	}

	// 3. MCP totals match deduplicated fleet slices (3 liveGps in amb_vehicles, 1 estimated in moventis_nap).
	s := &Server{w: &World{}}
	mcp := s.mcpBuildCataloniaFeedsStatusAt(now)
	busPollers, _ := mcp.Get("busPollers").([]any)
	countsByID := map[string][3]float64{}
	for _, raw := range busPollers {
		o := raw.(*Obj)
		countsByID[o.Str("id")] = [3]float64{o.Num("totalVehicles"), o.Num("liveGps"), o.Num("estimated")}
	}
	if got := countsByID["amb_vehicles"]; got != [3]float64{3, 3, 0} {
		t.Fatalf("MCP amb_vehicles = %v, want [3 3 0]", got)
	}
	if got := countsByID["moventis_nap"]; got != [3]float64{1, 0, 1} {
		t.Fatalf("MCP moventis_nap = %v, want [1 0 1]", got)
	}

	// 4. Outage fallback: stale AMB GPS (> ambVehMaxAge) restores all 3 Moventis estimated vehicles.
	staleNow := now.Add(ambVehMaxAge + time.Minute)
	if got := len(ambCatalogVehicles(staleNow, nil)); got != 0 {
		t.Fatalf("expected 0 AMB vehicles when stale, got %d", got)
	}
	if got := len(movNapAllVehicles(staleNow, nil)); got != 3 {
		t.Fatalf("expected 3 Moventis estimated vehicles on stale AMB fallback, got %d", got)
	}
	if got := movNapVehicleCounts(staleNow, nil); got != (feedVehicleCounts{Total: 3, Estimated: 3}) {
		t.Fatalf("movNapVehicleCounts on stale AMB fallback = %+v, want {Total:3 Estimated:3}", got)
	}

	// 5. Outage fallback: nil ambVehLive restores all 3 Moventis estimated vehicles immediately.
	ambVehLive.Store(nil)
	if got := len(movNapAllVehicles(now, nil)); got != 3 {
		t.Fatalf("expected 3 Moventis estimated vehicles when AMB disabled, got %d", got)
	}
}

func TestBusPrecedenceAmbDoesNotDoubleSkipSuppressedSagales(t *testing.T) {
	saveAndRestoreCatalogAgencies(t, ambAgencyID, sagalesAgencyID)
	saveAndRestoreBusPollers(t)

	now := time.Now()
	nowMs := now.UnixMilli()

	rtCatalog.Store(ambAgencyID, &rtCatalogOp{
		AgencyID: ambAgencyID, Mode: "bus",
		Lines: []rtRoute{{Code: "B25", Name: "Badalona - BCN"}},
		Profiles: map[string]*rtLineProfile{
			"B25": mkTestBusProfile("B25", [2]float64{41.450, 2.250}, [2]float64{41.390, 2.170}),
		},
	})
	rtCatalog.Store(sagalesAgencyID, &rtCatalogOp{
		AgencyID: sagalesAgencyID, Mode: "bus",
		Lines: []rtRoute{
			{Code: "B25", Name: "Sagalés B25 overlap"},
			{Code: "N82", Name: "Sagalés N82"},
		},
		Profiles: map[string]*rtLineProfile{
			"B25": mkTestBusProfile("B25", [2]float64{41.4501, 2.2501}, [2]float64{41.3901, 2.1701}),
			"N82": mkTestBusProfile("N82", [2]float64{41.540, 2.440}, [2]float64{41.390, 2.170}),
		},
	})

	sp := &sagalesPoller{
		lineIDs: []int{25, 680},
		lines: map[int]*sagalesLineMeta{
			25:  {RouteID: 25, Code: "B25", Name: "Sagalés B25 overlap"},
			680: {RouteID: 680, Code: "N82", Name: "Sagalés N82"},
		},
		byCode: map[string][]int{"B25": {25}, "N82": {680}},
		buses: map[string][]sagalesBus{
			"25:0":  {{VehicleID: "SB25", LineCode: "B25", Lat: 41.440, Lon: 2.240, ObservedMs: nowMs}},
			"680:0": {{VehicleID: "SN82", LineCode: "N82", Lat: 41.500, Lon: 2.350, ObservedMs: nowMs}},
		},
	}
	sagalesLive.Store(sp)

	ambP := &ambVehPoller{}
	ambP.snap.Store(&ambVehSnapshot{
		At: now,
		ByLine: map[string][]ambVeh{
			"b25": {{Line: "B25", Dir: 1, Lat: 41.440, Lon: 2.240, VehID: "AMBB25", ObservedAt: now}},
			"n82": {{Line: "N82", Dir: 1, Lat: 41.500, Lon: 2.350, VehID: "AMBN82", ObservedAt: now}},
		},
	})
	ambVehLive.Store(ambP)

	// Sagalés emits only N82 (B25 is suppressed by amb).
	sagVehs := sagalesAllVehicles(now, nil)
	if len(sagVehs) != 1 || sagVehs[0].(*Obj).Str("lineCode") != "N82" {
		t.Fatalf("sagalesAllVehicles = %s, want only [N82]", toJSON(sagVehs))
	}
	// AMB emits B25 (NOT skipped via suppressed Sagalés B25) and skips N82 (owned by Sagalés).
	ambVehs := ambCatalogVehicles(now, nil)
	if len(ambVehs) != 1 || ambVehs[0].(*Obj).Str("lineCode") != "B25" || ambVehs[0].(*Obj).Str("agencyId") != ambAgencyID {
		t.Fatalf("ambCatalogVehicles = %s, want only [amb:B25]", toJSON(ambVehs))
	}
}

func TestMovVallesSingleLinePrefersAmbGpsAndFallsBack(t *testing.T) {
	saveAndRestoreCatalogAgencies(t, movVallesAgencyID)
	saveAndRestoreBusPollers(t)
	t.Setenv("ARRIBO_MOVENTIS_VALLES", "1")

	now := time.Now()
	rtCatalog.Store(movVallesAgencyID, &rtCatalogOp{
		AgencyID: movVallesAgencyID, Mode: "bus",
		Lines: []rtRoute{{Code: "CV1", Name: "Cerdanyola CV1", RouteIDs: []string{"719"}}},
		Profiles: map[string]*rtLineProfile{
			"CV1": {
				Code: "CV1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Can Fatjó",
					Stops: []*rtLineStop{
						{ID: "27358", Name: "Pl. Marconi", Lat: 41.491, Lon: 2.141},
						{ID: "27359", Name: "Av. Catalunya", Lat: 41.495, Lon: 2.136},
						{ID: "27360", Name: "Can Fatjó", Lat: 41.499, Lon: 2.132},
					},
				}},
			},
		},
	})

	// Seed hub observation so movNapBusLineBuses can estimate a vehicle without network calls.
	movNapObsState.mu.Lock()
	prevObs := movNapObsState.byStp
	movNapObsState.byStp = map[string]movNapHubObs{
		"27359": {
			stopID: "27359",
			at:     now.Add(-15 * time.Second),
			arrivals: []movNapArrival{{
				MovLineID: 719, LineCode: "CV1", Headsign: "Can Fatjó", EtaSec: 120, RealTime: true,
			}},
		},
	}
	movNapObsState.mu.Unlock()
	t.Cleanup(func() {
		movNapObsState.mu.Lock()
		movNapObsState.byStp = prevObs
		movNapObsState.mu.Unlock()
	})

	callLine := func() (source string, busCount int, posEstimated bool) {
		t.Helper()
		w := &World{}
		s := &Server{w: w}
		req := httptest.NewRequest(http.MethodGet, "/api/line/moventis_valles:CV1?direction=both", nil)
		q := &xreq{
			r:      req,
			method: http.MethodGet,
			params: O("lineId", "moventis_valles:CV1"),
			query:  O("direction", "both"),
		}
		res := newXres(httptest.NewRecorder(), q)
		w.mu.Lock()
		handled := s.hRailLine(q, res, "line")
		w.mu.Unlock()
		if !handled {
			t.Fatal("hRailLine returned false for moventis_valles:CV1")
		}
		var payload struct {
			Success bool `json:"success"`
			Data    struct {
				ActiveBuses []any `json:"activeBuses"`
				RailData    struct {
					Source             string `json:"source"`
					PositionsEstimated bool   `json:"positionsEstimated"`
				} `json:"railData"`
			} `json:"data"`
		}
		if err := json.Unmarshal(res.body, &payload); err != nil {
			t.Fatalf("invalid JSON response: %v (%s)", err, string(res.body))
		}
		return payload.Data.RailData.Source, len(payload.Data.ActiveBuses), payload.Data.RailData.PositionsEstimated
	}

	// 1. With fresh AMB GPS on CV1, /api/line/moventis_valles:CV1 returns amb_gps_unofficial.
	ambP := &ambVehPoller{}
	ambP.snap.Store(&ambVehSnapshot{
		At: now,
		ByLine: map[string][]ambVeh{
			"cv1": {{Line: "CV1", Dir: 1, Lat: 41.492, Lon: 2.140, VehID: "VALCV1", ObservedAt: now}},
		},
	})
	ambVehLive.Store(ambP)

	src, n, est := callLine()
	if src != "amb_gps_unofficial" || n != 1 || est {
		t.Fatalf("with live AMB GPS: got (source=%q, buses=%d, positionsEstimated=%v), want (\"amb_gps_unofficial\", 1, false)", src, n, est)
	}

	// 2. When AMB GPS is stale, falls back to moventis_valles_predictions.
	ambP.snap.Store(&ambVehSnapshot{
		At: now.Add(-ambVehMaxAge - time.Minute),
		ByLine: map[string][]ambVeh{
			"cv1": {{Line: "CV1", Dir: 1, Lat: 41.492, Lon: 2.140, VehID: "VALCV1", ObservedAt: now.Add(-ambVehMaxAge - time.Minute)}},
		},
	})
	src, n, est = callLine()
	if src != "moventis_valles_predictions" || n == 0 || !est {
		t.Fatalf("with stale AMB GPS: got (source=%q, buses=%d, positionsEstimated=%v), want (\"moventis_valles_predictions\", >0, true)", src, n, est)
	}

	// 3. When AMB GPS is absent/disabled, falls back to moventis_valles_predictions.
	ambVehLive.Store(nil)
	src, n, est = callLine()
	if src != "moventis_valles_predictions" || n == 0 || !est {
		t.Fatalf("without AMB GPS: got (source=%q, buses=%d, positionsEstimated=%v), want (\"moventis_valles_predictions\", >0, true)", src, n, est)
	}
}

func TestBusCatalogDuplicateSupersederSecondaryCodeAndSameAgencySkip(t *testing.T) {
	pts := [][2]float64{{41.538, 2.444}, {41.555, 2.401}}
	idx := newDedicatedBusIndex()
	recordDedicatedBus(idx, movAgencyID, "808", mkTestBusProfile("808", pts...))

	t.Run("same-agency skip in findDedicatedCodeOverlap", func(t *testing.T) {
		sameProf := mkTestBusProfile("808", pts...)
		if w, dup := busCatalogDuplicateSuperseder(movAgencyID, "808", "808", "", sameProf, idx); dup {
			t.Errorf("same-agency code should not self-suppress, got (%q, %v)", w, dup)
		}
		samples := profileSamplePoints(sameProf)
		stops := profileStopPoints(sameProf)
		if w, ok := findDedicatedCodeOverlap(movAgencyID, "808", sameProf, samples, stops, idx); ok {
			t.Errorf("findDedicatedCodeOverlap same-agency: got (%q, %v), want (\"\", false)", w, ok)
		}
		if w, ok := findDedicatedCodeOverlap(sagalesAgencyID, "808", sameProf, samples, stops, idx); !ok || w != movAgencyID {
			t.Errorf("findDedicatedCodeOverlap cross-agency: got (%q, %v), want (%q, true)", w, ok, movAgencyID)
		}
	})

	t.Run("dedicated operator secondary code != displayCode fallback", func(t *testing.T) {
		sagProf := mkTestBusProfile("808", pts...)
		// displayCode "M808" misses, so busCatalogDuplicateSuperseder falls back to code "808".
		if w, dup := busCatalogDuplicateSuperseder(sagalesAgencyID, "808", "M808", "", sagProf, idx); !dup || w != movAgencyID {
			t.Errorf("dedicated secondary code fallback: got (%q, %v), want (%q, true)", w, dup, movAgencyID)
		}
	})
}
