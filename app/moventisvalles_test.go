package main

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMoventisSarbusMetadataAndCatalogRealtime(t *testing.T) {
	if movSarbusOperator.Tier != "predicted" || movSarbusOperator.Method != "operator_prediction" {
		t.Fatalf("expected moventis_sarbus predicted tier, got tier=%q method=%q", movSarbusOperator.Tier, movSarbusOperator.Method)
	}
	if !strings.Contains(movSarbusOperator.Source, "AMB Sud") || !strings.Contains(movSarbusOperator.Source, "font no oficial") {
		t.Fatalf("unexpected movSarbusOperator.Source: %q", movSarbusOperator.Source)
	}
	if strings.Contains(movSarbusOperator.Source, "Vallès") {
		t.Fatalf("movSarbusOperator.Source should not claim Vallès Occidental: %q", movSarbusOperator.Source)
	}
	if attr := trainAttribution[movSarbusAgencyID]; !strings.Contains(attr, "AMB Sud") || !strings.Contains(attr, "font no oficial") {
		t.Fatalf("unexpected trainAttribution[moventis_sarbus]: %q", attr)
	}
	if !isMovNapLiveAgency(movSarbusAgencyID) {
		t.Fatalf("expected moventis_sarbus to be registered in movNapLiveCfgs")
	}
	if cfg := movNapLiveCfgs[movSarbusAgencyID]; cfg.maxHubs != 0 {
		t.Fatalf("expected moventis_sarbus maxHubs=0 (interactive stop boards only), got %d", cfg.maxHubs)
	}

	prevAmb := ambVehLive.Swap(nil)
	defer ambVehLive.Store(prevAmb)

	if got := catalogRealtime(movSarbusOperator); got != "predicted" {
		t.Fatalf("expected catalogRealtime=predicted when ambVehLive is nil, got %q", got)
	}
	ambVehLive.Store(&ambVehPoller{})
	if got := catalogRealtime(movSarbusOperator); got != "gps" {
		t.Fatalf("expected catalogRealtime=gps when ambVehLive is active, got %q", got)
	}
}

func TestMoventisSarbusLiveDeparturesAndGTFSFallback(t *testing.T) {
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
	prevCat, hadPrev := rtCatalog.Load(movSarbusAgencyID)
	rtCatalog.Store(movSarbusAgencyID, &rtCatalogOp{
		AgencyID: movSarbusAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{{
			RouteIDs: []string{"678"},
			Code:     "L20",
			Name:     "SANT JOAN DESPÍ - EL PRAT DE L.",
		}},
	})
	defer func() {
		if hadPrev {
			rtCatalog.Store(movSarbusAgencyID, prevCat)
		} else {
			rtCatalog.Delete(movSarbusAgencyID)
		}
	}()

	now := time.Now()
	stop := rtLineStop{ID: "24626", Name: "Policia Local", Lat: 41.326, Lon: 2.094}

	// Case 1: real:"S" arrival -> live predicted stop board tagged unofficial + font no oficial.
	movNapStopCache.mu.Lock()
	movNapStopCache.entries[stop.ID] = movNapStopCacheEntry{
		at: now,
		arrivals: []movNapArrival{
			{MovLineID: 678, Headsign: "El Prat", EtaSec: 180, RealTime: true},
		},
	}
	movNapStopCache.mu.Unlock()
	defer func() {
		movNapStopCache.mu.Lock()
		delete(movNapStopCache.entries, stop.ID)
		movNapStopCache.mu.Unlock()
	}()

	out := movNapLiveDepartures(context.Background(), movSarbusAgencyID, stop, "L20", "0", now)
	if out == nil {
		t.Fatalf("expected live departures for moventis_sarbus:L20")
	}
	if out.Get("unofficial") != true {
		t.Fatalf("expected unofficial=true, got %v", out.Get("unofficial"))
	}
	if !strings.Contains(out.Str("attribution"), "font no oficial") {
		t.Fatalf("expected font no oficial attribution, got %q", out.Str("attribution"))
	}
	deps, _ := out.Get("departures").([]any)
	if len(deps) != 1 {
		t.Fatalf("expected 1 departure, got %d", len(deps))
	}
	dep0 := deps[0].(*Obj)
	if dep0.Get("isRealTime") != true || dep0.Get("unofficial") != true {
		t.Fatalf("unexpected departure flags: isRealTime=%v unofficial=%v", dep0.Get("isRealTime"), dep0.Get("unofficial"))
	}

	// Case 2: only real:"N" rows -> returns nil so caller falls back to NAP 1581 GTFS.
	movNapStopCache.mu.Lock()
	movNapStopCache.entries[stop.ID] = movNapStopCacheEntry{
		at: now,
		arrivals: []movNapArrival{
			{MovLineID: 678, Headsign: "El Prat", EtaSec: 900, RealTime: false},
		},
	}
	movNapStopCache.mu.Unlock()

	if fb := movNapLiveDepartures(context.Background(), movSarbusAgencyID, stop, "L20", "0", now); fb != nil {
		t.Fatalf("expected nil fallback to NAP 1581 GTFS when no real:S rows exist, got %s", toJSON(fb))
	}
}

func TestMoventisVallesAndLleidaCatalogCacheAndDedup(t *testing.T) {
	if len(movVallesSeedLines) < 26 {
		t.Fatalf("expected at least 26 Vallès Sarbus seed lines, got %d", len(movVallesSeedLines))
	}
	if len(movLleidaInterurbanSeedLines) != 4 {
		t.Fatalf("expected 4 Lleida interurban seed lines, got %d", len(movLleidaInterurbanSeedLines))
	}
	// Verify out-of-scope Sant Cugat / Valldoreix local lines are excluded.
	for _, l := range movVallesSeedLines {
		if l.Code == "L1" || l.Code == "L7A" || strings.HasPrefix(l.Code, "Línia V") {
			t.Fatalf("unexpected out-of-scope local line in movVallesSeedLines: %+v", l)
		}
	}

	now := time.Now()
	st := &movStatic{
		FetchedAt: now,
		Lines: map[int]movLine{
			297: {ID: 297, Code: "e1", Name: "BARCELONA - SABADELL - CASTELLAR DEL VALLÈS", Color: "#0A8BA0", TextColor: "#FFFFFF"},
			178: {ID: 178, Code: "120", Name: "LLEIDA - L'ALBAGÉS", Color: "#EF0C00", TextColor: "#FFFFFF"},
		},
		Routes: map[int][]movRoute{
			297: {{
				LineID: 297, Trayecto: 1, Desc: "(e1) BARCELONA - SABADELL", Dest: "SABADELL",
				Stops: []movStop{
					{ID: 12839, Name: "Fabra i Puig", Lat: 41.430, Lon: 2.183, Km: 0},
					{ID: 12840, Name: "Sabadell Centre", Lat: 41.546, Lon: 2.108, Km: 16},
				},
			}},
			178: {{
				LineID: 178, Trayecto: 1, Desc: "LLEIDA - L'ALBAGÉS", Dest: "L'ALBAGÉS",
				Stops: []movStop{
					{ID: 55001, Name: "Lleida Estació", Lat: 41.617, Lon: 0.620, Km: 0},
					{ID: 55002, Name: "L'Albagés", Lat: 41.450, Lon: 0.740, Km: 25},
				},
			}},
		},
	}

	// Verify 20-hour disk cache round-trip and staleness check.
	cachePath := filepath.Join(t.TempDir(), "valles_static.json")
	saveMovVallesStaticCache(cachePath, st)
	loaded := loadMovVallesStaticCache(cachePath)
	if loaded == nil || len(loaded.Routes[297]) != 1 || len(loaded.Routes[178]) != 1 {
		t.Fatalf("disk cache round-trip failed: %+v", loaded)
	}
	if !movVallesStaticNeedsRefresh(&movStatic{FetchedAt: now.Add(-21 * time.Hour), Routes: loaded.Routes}, now) {
		t.Fatalf("expected 21h-old cache to need refresh (> 20h movStaticMaxAge)")
	}

	// Seed existing NAP 1579 urban line 1 in moventis_lleida and overlapping gencat_bus lines.
	prevValles, hadValles := rtCatalog.Load(movVallesAgencyID)
	prevLleida, hadLleida := rtCatalog.Load(movLleidaAgencyID)
	prevGencat, hadGencat := rtCatalog.Load(gencatBusAgencyID)
	prevInter := movLleidaInterurbanStatic.Load()
	defer func() {
		movLleidaInterurbanStatic.Store(prevInter)
		if hadValles {
			rtCatalog.Store(movVallesAgencyID, prevValles)
		} else {
			rtCatalog.Delete(movVallesAgencyID)
		}
		if hadLleida {
			rtCatalog.Store(movLleidaAgencyID, prevLleida)
		} else {
			rtCatalog.Delete(movLleidaAgencyID)
		}
		if hadGencat {
			rtCatalog.Store(gencatBusAgencyID, prevGencat)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	}()

	rtCatalog.Store(movLleidaAgencyID, &rtCatalogOp{
		AgencyID: movLleidaAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "1", Name: "INTERIOR"}},
		Profiles: map[string]*rtLineProfile{"1": {Code: "1"}},
	})
	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "e1", Name: "Sabadell - Barcelona (gencat dup)"},
			{Code: "120", Name: "Lleida - L'Albagés (gencat dup)"},
			{Code: "e1", Name: "Tarragona - El Vendrell (unrelated)"},
		},
		Profiles: map[string]*rtLineProfile{
			"e1":  {Directions: []rtLineDirection{{Stops: []rtLineStop{{ID: "g1", Lat: 41.545, Lon: 2.109}}}}},
			"120": {Directions: []rtLineDirection{{Stops: []rtLineStop{{ID: "g2", Lat: 41.618, Lon: 0.621}}}}},
		},
	})

	publishMovVallesAndLleidaStatic(loaded)

	lines, ops := railCatalog()
	var sawVallesOp, sawVallesE1, sawLleida1, sawLleida120, sawGencatE1, sawGencat120 bool
	for _, x := range ops {
		o := x.(*Obj)
		if o.Str("id") == movVallesAgencyID {
			sawVallesOp = true
			if o.Str("realtime") != "predicted" || o.Str("positions") != "estimated" {
				t.Fatalf("unexpected moventis_valles op metadata: realtime=%q positions=%q", o.Str("realtime"), o.Str("positions"))
			}
			if !strings.Contains(o.Str("attribution"), "font no oficial") {
				t.Fatalf("missing font no oficial attribution on moventis_valles: %q", o.Str("attribution"))
			}
		}
	}
	for _, x := range lines {
		l := x.(*Obj)
		switch l.Str("lineRef") {
		case "moventis_valles:e1":
			sawVallesE1 = true
		case "moventis_lleida:1":
			sawLleida1 = true
		case "moventis_lleida:120":
			sawLleida120 = true
		case "gencat_bus:e1":
			sawGencatE1 = true
		case "gencat_bus:120":
			sawGencat120 = true
		}
	}
	if !sawVallesOp || !sawVallesE1 || !sawLleida1 || !sawLleida120 {
		t.Fatalf("missing expected catalog entries: vallesOp=%v vallesE1=%v lleida1=%v lleida120=%v", sawVallesOp, sawVallesE1, sawLleida1, sawLleida120)
	}
	if sawGencatE1 || sawGencat120 {
		t.Fatalf("expected overlapping gencat_bus entries to be deduplicated: gencatE1=%v gencat120=%v", sawGencatE1, sawGencat120)
	}
}

func TestMoventisVallesAndLleidaInterurbanInteractiveStopBoards(t *testing.T) {
	now := time.Now()
	prevValles, hadValles := rtCatalog.Load(movVallesAgencyID)
	rtCatalog.Store(movVallesAgencyID, &rtCatalogOp{
		AgencyID: movVallesAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{RouteIDs: []string{"297"}, Code: "e1", Name: "BARCELONA - SABADELL"}},
		Profiles: map[string]*rtLineProfile{
			"e1": {
				Code: "e1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Sabadell",
					Stops: []rtLineStop{
						{ID: "12839", Name: "Fabra i Puig", Lat: 41.430, Lon: 2.183},
						{ID: "12840", Name: "Sabadell Centre", Lat: 41.546, Lon: 2.108},
					},
				}},
			},
		},
	})
	defer func() {
		if hadValles {
			rtCatalog.Store(movVallesAgencyID, prevValles)
		} else {
			rtCatalog.Delete(movVallesAgencyID)
		}
	}()

	movNapStopCache.mu.Lock()
	movNapStopCache.entries["12839"] = movNapStopCacheEntry{
		at:       now,
		arrivals: []movNapArrival{{MovLineID: 297, Headsign: "SABADELL", EtaSec: 47, RealTime: true}},
	}
	movNapStopCache.entries["55001"] = movNapStopCacheEntry{
		at:       now,
		arrivals: []movNapArrival{{MovLineID: 178, Headsign: "L'ALBAGÉS", EtaSec: 300, RealTime: true}},
	}
	movNapStopCache.mu.Unlock()
	defer func() {
		movNapStopCache.mu.Lock()
		delete(movNapStopCache.entries, "12839")
		delete(movNapStopCache.entries, "55001")
		movNapStopCache.mu.Unlock()
	}()

	// Gated off when ARRIBO_MOVENTIS_VALLES != 1.
	t.Setenv("ARRIBO_MOVENTIS_VALLES", "0")
	t.Setenv("ARRIBO_MOVENTIS_ALL", "0")
	if got := movNapLiveDepartures(context.Background(), movVallesAgencyID, rtLineStop{ID: "12839", Name: "Fabra i Puig"}, "e1", "0", now); got != nil {
		t.Fatalf("expected nil when ARRIBO_MOVENTIS_VALLES=0")
	}
	if got := lleidaLiveDepartures(context.Background(), rtLineStop{ID: "55001", Name: "Lleida Estació"}, "120", "0", now); got != nil {
		t.Fatalf("expected nil for Lleida 120 when flags disabled")
	}

	// Enabled with ARRIBO_MOVENTIS_VALLES=1.
	t.Setenv("ARRIBO_MOVENTIS_VALLES", "1")
	vOut := movNapLiveDepartures(context.Background(), movVallesAgencyID, rtLineStop{ID: "12839", Name: "Fabra i Puig"}, "e1", "0", now)
	if vOut == nil || vOut.Get("unofficial") != true || !strings.Contains(vOut.Str("attribution"), "font no oficial") {
		t.Fatalf("unexpected moventis_valles:e1 departures: %v", vOut)
	}
	lOut := lleidaLiveDepartures(context.Background(), rtLineStop{ID: "55001", Name: "Lleida Estació"}, "120", "0", now)
	if lOut == nil || lOut.Get("unofficial") != true || !strings.Contains(lOut.Str("attribution"), "font no oficial") {
		t.Fatalf("unexpected moventis_lleida:120 departures: %v", lOut)
	}

	// Verify estimated vehicle provenance: isEstimated=true, isRealTime=false, unofficial=true, font no oficial.
	vOpVal, _ := rtCatalog.Load(movVallesAgencyID)
	vOp := vOpVal.(*rtCatalogOp)
	obs := map[string]movNapHubObs{
		"12840": {stopID: "12840", at: now.Add(-10 * time.Second), arrivals: []movNapArrival{{MovLineID: 297, Headsign: "Sabadell", EtaSec: 420, RealTime: true}}},
	}
	buses := movNapEstimateLineBuses(movNapLiveCfgs[movVallesAgencyID], vOp.Lines[0], 297, vOp.Profiles["e1"], "both", obs, now)
	if len(buses) != 1 {
		t.Fatalf("expected 1 estimated Vallès bus, got %d", len(buses))
	}
	b := buses[0]
	if b.Get("isEstimated") != true || b.Get("isRealTime") != false || b.Get("unofficial") != true || !strings.Contains(b.Str("attribution"), "font no oficial") {
		t.Fatalf("unexpected estimated bus provenance: %s", toJSON(b))
	}
}

func TestMovPickVallesLleidaHubsBounded(t *testing.T) {
	vallesOp := &rtCatalogOp{
		AgencyID: movVallesAgencyID,
		Mode:     "bus",
		Profiles: map[string]*rtLineProfile{},
	}
	// Create 26 Vallès lines spread across 12 distinct mid-route hubs.
	for i := 0; i < 26; i++ {
		code := "V" + strconv.Itoa(i+1)
		movID := 1000 + i
		hubID := "VH_" + strconv.Itoa(i%12)
		vallesOp.Lines = append(vallesOp.Lines, rtRoute{RouteIDs: []string{strconv.Itoa(movID)}, Code: code})
		vallesOp.Profiles[code] = &rtLineProfile{
			Code: code,
			Directions: []rtLineDirection{{
				DirectionID: 0,
				Stops: []rtLineStop{
					{ID: "START_" + code, Lat: 41.5, Lon: 2.1},
					{ID: hubID, Name: "Hub " + hubID, Lat: 41.54, Lon: 2.11},
					{ID: "END_" + code, Lat: 41.58, Lon: 2.12},
				},
			}},
		}
	}

	lleidaOp := &rtCatalogOp{
		AgencyID: movLleidaAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "1", Name: "Urban 1"},
			{RouteIDs: []string{"178"}, Code: "120", Name: "Lleida-L'Albagés"},
			{RouteIDs: []string{"177"}, Code: "121", Name: "Lleida-El Cogul"},
			{RouteIDs: []string{"180"}, Code: "122", Name: "Lleida-Torres de Segre"},
			{RouteIDs: []string{"181"}, Code: "401", Name: "Alcarràs-Torres de Segre"},
		},
		Profiles: map[string]*rtLineProfile{
			"1":   {Directions: []rtLineDirection{{Stops: []rtLineStop{{ID: "LU1"}, {ID: "LU2"}, {ID: "LU3"}}}}},
			"120": {Directions: []rtLineDirection{{Stops: []rtLineStop{{ID: "L1"}, {ID: "LH_ESTACIO"}, {ID: "L2"}}}}},
			"121": {Directions: []rtLineDirection{{Stops: []rtLineStop{{ID: "L1"}, {ID: "LH_ESTACIO"}, {ID: "L3"}}}}},
			"122": {Directions: []rtLineDirection{{Stops: []rtLineStop{{ID: "L1"}, {ID: "LH_ESTACIO"}, {ID: "L4"}}}}},
			"401": {Directions: []rtLineDirection{{Stops: []rtLineStop{{ID: "L5"}, {ID: "LH_ALCARRAS"}, {ID: "L4"}}}}},
		},
	}

	// Urban Lleida poller must skip interurban lines (120, 121, 122, 401).
	urbanHubs := lleidaPickHubStops(lleidaOp)
	if len(urbanHubs) != 1 || urbanHubs[0].stopID != "LU2" {
		t.Fatalf("expected lleidaPickHubStops to select only urban hub LU2, got %+v", urbanHubs)
	}

	hubs := movPickVallesLleidaHubs(vallesOp, lleidaOp, movVallesMaxHubs)
	if len(hubs) == 0 || len(hubs) > movVallesMaxHubs {
		t.Fatalf("expected 1..%d combined Vallès+Lleida hubs, got %d", movVallesMaxHubs, len(hubs))
	}
	var vCount, lCount int
	for _, h := range hubs {
		switch h.agencyID {
		case movVallesAgencyID:
			vCount++
		case movLleidaAgencyID:
			lCount++
		default:
			t.Fatalf("unexpected agencyID in hubs: %q", h.agencyID)
		}
	}
	if lCount != 2 || vCount != 6 {
		t.Fatalf("expected 2 Lleida interurban hubs and 6 Vallès hubs (total 8), got lleida=%d valles=%d", lCount, vCount)
	}
}

func TestMovLiveRateLimitAndBackoffHysteresis(t *testing.T) {
	if movMinGap != 11*time.Second {
		t.Fatalf("expected movMinGap=11s for Crawl-delay: 10, got %v", movMinGap)
	}
	if movBackoffMin != time.Minute || movBackoffMax != 10*time.Minute {
		t.Fatalf("unexpected backoff bounds: min=%v max=%v", movBackoffMin, movBackoffMax)
	}

	p := &movPoller{minGap: movMinGap}
	p.throttled()
	if p.backoff != movBackoffMin || p.minGap != 2*movMinGap {
		t.Fatalf("after 1st throttle: backoff=%v minGap=%v", p.backoff, p.minGap)
	}
	// Interactive requests must respect site-level throttledUntil.
	if _, err := p.getInteractive(context.Background(), "/api/json/GetTiemposParada/ca/12839/297/0"); err != errMovThrottled {
		t.Fatalf("expected errMovThrottled during active backoff, got %v", err)
	}

	// Hysteresis: 4 clean responses must not clear backoff/minGap.
	for i := 0; i < 4; i++ {
		p.ok()
	}
	if p.backoff == 0 || p.minGap == movMinGap {
		t.Fatalf("backoff/minGap cleared too early after 4 clean responses")
	}

	// 5th clean response before quiet period (10 * backoff) still must not clear.
	p.ok()
	if p.backoff == 0 || p.minGap == movMinGap {
		t.Fatalf("backoff/minGap cleared before quiet period elapsed")
	}

	// Once quiet period has elapsed AND >= 5 consecutive clean responses, restore movMinGap.
	p.mu.Lock()
	p.lastThrottle = time.Now().Add(-11 * p.backoff)
	p.mu.Unlock()
	p.ok()
	if p.backoff != 0 || p.minGap != movMinGap {
		t.Fatalf("expected backoff=0 and minGap=%v after quiet hysteresis, got backoff=%v minGap=%v", movMinGap, p.backoff, p.minGap)
	}
}
