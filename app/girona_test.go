package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func resetGironaCachesForTest() {
	gironaCache.mu.Lock()
	gironaCache.entries = map[string]gironaCacheEntry{}
	gironaCache.negUntil = map[string]time.Time{}
	gironaCache.inflight = map[string]chan struct{}{}
	gironaCache.mu.Unlock()
	gironaLineCache.mu.Lock()
	gironaLineCache.entries = map[string]gironaLineCacheEntry{}
	gironaLineCache.mu.Unlock()
	gironaCatalog.mu.Lock()
	gironaCatalog.lines = map[string]*gironaAppBusLineCatalog{}
	gironaCatalog.loaded = false
	gironaCatalog.loadedPath = ""
	gironaCatalog.version++
	gironaCatalog.mu.Unlock()
	gironaResetResolvedStopCache()
}

func TestGironaLineNumberAndHTMLParser(t *testing.T) {
	if got := gironaLineNumber("L10"); got != "10" {
		t.Fatalf("L10 -> %q", got)
	}
	if got := gironaLineNumber("3"); got != "3" {
		t.Fatalf("3 -> %q", got)
	}
	if got := gironaLineNumber("R1"); got != "" {
		t.Fatalf("R1 should be empty, got %q", got)
	}

	now := time.Date(2026, 11, 24, 10, 0, 0, 0, madrid)

	// No info -> empty slice (falls back to GTFS).
	empty, err := parseGironaBusosJSON([]byte(`{"contingut":"<span style=\"color: red\">(sense informació)</span>"}`), "0", now)
	if err != nil || len(empty) != 0 {
		t.Fatalf("expected empty for sense informacio, got %+v err=%v", empty, err)
	}

	// Live minutes + imminent.
	live, err := parseGironaBusosJSON([]byte(`{"contingut":"<div class=\"temps\">Imminent</div><div class=\"temps\">6 min</div><div class=\"temps\">18 min</div>"}`), "0", now)
	if err != nil || len(live) != 3 {
		t.Fatalf("expected 3 live arrivals, got %+v err=%v", live, err)
	}
	if !live[0].RealTime || live[0].MinutesAway != 0 || live[1].MinutesAway != 6 || live[2].MinutesAway != 18 {
		t.Errorf("unexpected live arrivals: %+v", live)
	}

	// Timetable HH:MM only -> RealTime=false.
	sched, err := parseGironaBusosJSON([]byte(`{"contingut":"<p>Pròxim pas: 10:15 i 10:45</p>"}`), "1", now)
	if err != nil || len(sched) != 2 {
		t.Fatalf("expected 2 scheduled arrivals, got %+v err=%v", sched, err)
	}
	if sched[0].RealTime || sched[0].MinutesAway != 15 || sched[0].ClockHHMM != "10:15" || sched[0].Direction != "1" {
		t.Errorf("unexpected scheduled arrival: %+v", sched[0])
	}
}

func TestGironaSourceGateAndNoHistory(t *testing.T) {
	t.Setenv("ARRIBO_GIRONA", "0")
	t.Setenv("NAP_API_KEY", "test-key")
	if _, ok := gironaSource(); ok {
		t.Fatal("expected disabled when ARRIBO_GIRONA=0")
	}
	t.Setenv("ARRIBO_GIRONA", "1")
	t.Setenv("NAP_API_KEY", "")
	if _, ok := gironaSource(); ok {
		t.Fatal("expected disabled without NAP_API_KEY")
	}
	t.Setenv("NAP_API_KEY", "test-key")
	src, ok := gironaSource()
	if !ok {
		t.Fatal("expected enabled with ARRIBO_GIRONA=1 and NAP_API_KEY")
	}
	if !src.noHistory || src.staticHeaders["ApiKey"] != "test-key" {
		t.Errorf("unexpected gironaSource: %+v", src)
	}
}

func TestGironaBusEstimateLinePositions(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, madrid)
	route := rtRoute{Code: "L1", Name: "Montjuïc - Avellaneda", Color: "#E2001A", TextColor: "#FFFFFF"}
	prof := &rtLineProfile{
		Code: "L1",
		Directions: []rtLineDirection{{
			DirectionID: 0,
			Headsign:    "Avellaneda",
			Stops: []rtLineStop{
				{ID: "10", Name: "Montjuïc", Lat: 41.990, Lon: 2.835},
				{ID: "11", Name: "Plaça Independència", Lat: 41.984, Lon: 2.824},
				{ID: "12", Name: "Estació", Lat: 41.979, Lon: 2.817},
				{ID: "13", Name: "Avellaneda", Lat: 41.972, Lon: 2.808},
			},
		}},
	}
	samples := map[string][]gironaArrival{
		// Same bus seen 2 min from stop 11 and ~6 min from stop 12 -> deduplicates to 1 bus;
		// plus an imminent bus at stop 13 -> 2 buses total.
		"0\x0011": {{MinutesAway: 2, RealTime: true, Direction: "0"}},
		"0\x0012": {{MinutesAway: 6, RealTime: true, Direction: "0"}},
		"0\x0013": {{MinutesAway: 0, RealTime: true, Direction: "0"}, {MinutesAway: 12, RealTime: false, Direction: "0"}},
	}
	buses := gironaEstimateLineBusesFromSamples(gironaAgencyID, route, prof, "0", samples, now)
	if len(buses) != 2 {
		t.Fatalf("expected 2 estimated Girona buses, got %d (%s)", len(buses), toJSON(buses))
	}
	b0 := buses[0].(*Obj)
	if b0.Str("agencyId") != gironaAgencyID || b0.Get("isEstimated") != true || b0.Get("isRealTime") != false || b0.Str("positionSource") != "girona_stop_predictions" {
		t.Errorf("unexpected Girona bus: %s", toJSON(b0))
	}
}

func TestGironaTeisaMappingAndStopCodi(t *testing.T) {
	want := map[string]string{
		"L0968": "3",
		"l0968": "3",
		"L1383": "4",
		"L1665": "6",
		"L1800": "9",
		"L2021": "16",
	}
	for code, num := range want {
		if got := gironaAppBusLineNumber(gencatBusAgencyID, code); got != num {
			t.Errorf("gironaAppBusLineNumber(gencat_bus, %q) = %q, want %q", code, got, num)
		}
		if !isGironaAppBusLine(gencatBusAgencyID, code) {
			t.Errorf("isGironaAppBusLine(gencat_bus, %q) = false, want true", code)
		}
	}
	if got := gironaAppBusLineNumber(gencatBusAgencyID, "L0328"); got != "" {
		t.Errorf("unmapped gencat_bus line should be empty, got %q", got)
	}
	if isGironaAppBusLine("fgc", "L6") {
		t.Error("fgc:L6 should not be a Girona appbus line")
	}

	// Stop codi rules: prefer numeric StopCode; never send PF... IDs for gencat_bus.
	if got := gironaStopCodi(gencatBusAgencyID, rtLineStop{ID: "PF17079093", StopCode: "15226"}); got != "15226" {
		t.Errorf("gencat_bus numeric StopCode = %q, want 15226", got)
	}
	if got := gironaStopCodi(gencatBusAgencyID, rtLineStop{ID: "PF17079093", StopCode: ""}); got != "" {
		t.Errorf("gencat_bus empty StopCode = %q, want empty", got)
	}
	if got := gironaStopCodi(gencatBusAgencyID, rtLineStop{ID: "PF17079093", StopCode: "PF17079093"}); got != "" {
		t.Errorf("gencat_bus non-numeric StopCode = %q, want empty", got)
	}
	if got := gironaStopCodi(gironaAgencyID, rtLineStop{ID: "15164"}); got != "15164" {
		t.Errorf("girona numeric ID fallback = %q, want 15164", got)
	}
	if got := gironaStopCodi(gironaAgencyID, rtLineStop{ID: "15164", StopCode: "15999"}); got != "15999" {
		t.Errorf("girona numeric StopCode override = %q, want 15999", got)
	}
}

func TestGironaAppBusDirTornadaAndTeisaDepartures(t *testing.T) {
	t.Setenv("ARRIBO_GIRONA", "1")
	resetGironaCachesForTest()

	var mu sync.Mutex
	var gotQueries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mu.Lock()
		gotQueries = append(gotQueries, q.Get("linia")+"|"+q.Get("dir")+"|"+q.Get("codi"))
		mu.Unlock()
		if q.Get("dir") == "torna" {
			t.Errorf("received legacy dir=torna instead of dir=tornada")
		}
		switch q.Get("codi") {
		case "15226":
			_, _ = w.Write([]byte(`{"contingut":"<div>2 minuts</div><div>12 minuts</div>"}`))
		case "15999":
			_, _ = w.Write([]byte(`{"contingut":"<span>(sense informació)</span>"}`))
		default:
			_, _ = w.Write([]byte(`{"contingut":"<div>5 minuts</div>"}`))
		}
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)

	origURL := gironaAppBusURL
	gironaAppBusURL = srv.URL
	t.Cleanup(func() {
		gironaAppBusURL = origURL
		resetGironaCachesForTest()
	})

	now := time.Date(2026, 12, 16, 10, 30, 0, 0, madrid)
	ctx := context.Background()

	// 1. Return direction ("1") sends dir=tornada and maps TEISA L0968 -> linia=3, codi=15226.
	teisaStop := rtLineStop{ID: "PF17079093", StopCode: "15226", Name: "Santa Eugènia 44", Lat: 41.9791, Lon: 2.8174}
	out := gironaLiveDepartures(ctx, gencatBusAgencyID, teisaStop, "L0968", "1", now)
	if out == nil {
		t.Fatal("expected live departures for TEISA L0968")
	}
	stopObj := out.Get("stop").(*Obj)
	if stopObj.Str("agencyId") != gencatBusAgencyID || stopObj.Str("id") != "PF17079093" {
		t.Errorf("unexpected stop metadata: %s", toJSON(stopObj))
	}
	if out.Get("unofficial") != true || out.Str("attribution") != gironaAttribution {
		t.Errorf("missing unofficial/attribution: %s", toJSON(out))
	}
	deps := out.Get("departures").([]any)
	if len(deps) != 2 || deps[0].(*Obj).Str("direction") != "1" || deps[0].(*Obj).Num("minutesAway") != 2 {
		t.Errorf("unexpected departures: %s", toJSON(deps))
	}
	mu.Lock()
	if len(gotQueries) != 1 || gotQueries[0] != "3|tornada|15226" {
		t.Errorf("got queries %v, want [3|tornada|15226]", gotQueries)
	}
	gotQueries = nil
	mu.Unlock()

	// 2. Missing StopCode on gencat_bus skips appbus completely (0 HTTP calls, returns nil).
	noCodeStop := rtLineStop{ID: "PF17079094", StopCode: "", Name: "Salt", Lat: 41.973, Lon: 2.789}
	if res := gironaLiveDepartures(ctx, gencatBusAgencyID, noCodeStop, "L0968", "", now); res != nil {
		t.Fatalf("expected nil for missing StopCode, got %s", toJSON(res))
	}
	mu.Lock()
	if len(gotQueries) != 0 {
		t.Errorf("expected 0 HTTP calls for missing StopCode, got %v", gotQueries)
	}
	mu.Unlock()

	// 3. "(sense informació)" returns nil so caller falls back to GTFS timetable.
	emptyStop := rtLineStop{ID: "PF17079095", StopCode: "15999", Name: "Girona Estació", Lat: 41.979, Lon: 2.817}
	if res := gironaLiveDepartures(ctx, gencatBusAgencyID, emptyStop, "L1383", "1", now); res != nil {
		t.Fatalf("expected nil for (sense informació), got %s", toJSON(res))
	}
	mu.Lock()
	if len(gotQueries) != 1 || gotQueries[0] != "4|tornada|15999" {
		t.Errorf("got queries %v, want [4|tornada|15999]", gotQueries)
	}
	mu.Unlock()
}

func TestGironaTeisaBusLineBusesAndRailLineDetails(t *testing.T) {
	t.Setenv("ARRIBO_GIRONA", "1")
	resetGironaCachesForTest()

	var mu sync.Mutex
	var gotQueries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mu.Lock()
		gotQueries = append(gotQueries, q.Get("linia")+"|"+q.Get("dir")+"|"+q.Get("codi"))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"contingut":"<div>4 minuts</div>"}`))
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)

	origURL := gironaAppBusURL
	gironaAppBusURL = srv.URL
	t.Cleanup(func() {
		gironaAppBusURL = origURL
		resetGironaCachesForTest()
	})

	now := time.Date(2026, 12, 16, 10, 30, 0, 0, madrid)
	route := rtRoute{Code: "L0968", Name: "L3 Girona - Salt", Color: "#007a5a", TextColor: "#FFFFFF"}
	prof := &rtLineProfile{
		Code: "L0968",
		Directions: []rtLineDirection{{
			DirectionID: 1,
			Headsign:    "Girona",
			Stops: []rtLineStop{
				{ID: "PF1", StopCode: "15225", Name: "Origin Stop", Lat: 41.970, Lon: 2.785},
				{ID: "PF2", StopCode: "", Name: "No Code Mid-Route Stop", Lat: 41.973, Lon: 2.789},
				{ID: "PF3", StopCode: "15226", Name: "Santa Eugènia 44", Lat: 41.979, Lon: 2.817},
				{ID: "PF4", StopCode: "15227", Name: "Pl. Marquès de Camps", Lat: 41.983, Lon: 2.821},
			},
		}},
	}
	op := &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{route},
		Profiles: map[string]*rtLineProfile{"L0968": prof},
	}

	details := railLineDetails(gencatBusOperator, op, "L0968", "1", nil, now)
	railData := details.Get("railData").(*Obj)
	if railData.Str("source") != "girona_bus_predictions" {
		t.Errorf("railData.source = %q, want girona_bus_predictions", railData.Str("source"))
	}
	if railData.Get("positionsEstimated") != true {
		t.Errorf("railData.positionsEstimated = %v, want true", railData.Get("positionsEstimated"))
	}
	if railData.Str("attribution") != gironaAttribution {
		t.Errorf("railData.attribution = %q, want %q", railData.Str("attribution"), gironaAttribution)
	}
	buses := details.Get("activeBuses").([]any)
	if len(buses) == 0 {
		t.Fatal("expected at least 1 estimated TEISA bus")
	}
	b0 := buses[0].(*Obj)
	if b0.Str("agencyId") != gencatBusAgencyID || b0.Str("lineRef") != "gencat_bus:L0968" || b0.Get("isEstimated") != true || b0.Get("unofficial") != true || b0.Str("attribution") != gironaAttribution {
		t.Errorf("unexpected TEISA bus: %s", toJSON(b0))
	}

	mu.Lock()
	defer mu.Unlock()
	if len(gotQueries) != 2 {
		t.Fatalf("expected 2 queries (skipping PF1 without StopCode), got %v", gotQueries)
	}
	for _, q := range gotQueries {
		if q != "3|tornada|15226" && q != "3|tornada|15227" {
			t.Errorf("unexpected query %q", q)
		}
	}
}

func TestFetchGironaAppBusResilienceAndCaching(t *testing.T) {
	resetGironaCachesForTest()
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 13, 0, 0, 0, madrid)

	var calls atomic.Int32
	var mode atomic.Int32 // 0=ok, 1=429+Retry-After, 2=503, 3=404, 4=malformed JSON, 5=coalesce
	started := make(chan struct{}, 1)
	release := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch mode.Load() {
		case 0:
			_, _ = w.Write([]byte(`{"contingut":"<div>5 minuts</div>"}`))
		case 1:
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte("rate limited"))
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("unavailable"))
		case 3:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("not found"))
		case 4:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{malformed-json`))
		case 5:
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			_, _ = w.Write([]byte(`{"contingut":"<div>3 minuts</div>"}`))
		}
	}))
	defer srv.Close()

	origURL := gironaAppBusURL
	origTransport := rtHTTP.Transport
	rtHTTP.Transport = srv.Client().Transport
	gironaAppBusURL = srv.URL
	backoffKey := "girona:" + upstreamHostKey(srv.URL)
	upstreamGuard.reset(backoffKey)
	t.Cleanup(func() {
		rtHTTP.Transport = origTransport
		gironaAppBusURL = origURL
		upstreamGuard.reset(backoffKey)
		resetGironaCachesForTest()
	})

	// 1. HTTP 429 with Retry-After activates upstreamGuard cooldown and negUntil.
	mode.Store(1)
	if _, _, ok := fetchGironaAppBus(ctx, "1", "anada", "101", now); ok {
		t.Fatal("expected false on HTTP 429")
	}
	if !upstreamGuard.inCooldown(backoffKey) {
		t.Fatal("expected upstreamGuard cooldown after HTTP 429")
	}
	// Different stop is also suppressed by host-wide upstreamGuard cooldown.
	if _, _, ok := fetchGironaAppBus(ctx, "1", "anada", "102", now); ok || calls.Load() != 1 {
		t.Fatalf("expected cooldown to suppress 2nd HTTP call (ok=%v calls=%d)", ok, calls.Load())
	}
	upstreamGuard.reset(backoffKey)

	// 2. HTTP 503 activates upstreamGuard cooldown and negUntil.
	calls.Store(0)
	mode.Store(2)
	if _, _, ok := fetchGironaAppBus(ctx, "1", "anada", "103", now); ok {
		t.Fatal("expected false on HTTP 503")
	}
	if !upstreamGuard.inCooldown(backoffKey) {
		t.Fatal("expected upstreamGuard cooldown after HTTP 503")
	}
	upstreamGuard.reset(backoffKey)

	// 3. Non-retryable HTTP 404 sets gironaNegTTL negative cache (without upstreamGuard cooldown).
	calls.Store(0)
	mode.Store(3)
	if _, _, ok := fetchGironaAppBus(ctx, "1", "anada", "104", now); ok {
		t.Fatal("expected false on HTTP 404")
	}
	if upstreamGuard.inCooldown(backoffKey) {
		t.Fatal("did not expect upstreamGuard cooldown on HTTP 404")
	}
	// Retry within gironaNegTTL is suppressed.
	if _, _, ok := fetchGironaAppBus(ctx, "1", "anada", "104", now.Add(5*time.Second)); ok || calls.Load() != 1 {
		t.Fatalf("expected gironaNegTTL suppression (ok=%v calls=%d)", ok, calls.Load())
	}
	// Retry after gironaNegTTL succeeds when server recovers.
	mode.Store(0)
	if arr, _, ok := fetchGironaAppBus(ctx, "1", "anada", "104", now.Add(gironaNegTTL+time.Second)); !ok || len(arr) != 1 || calls.Load() != 2 {
		t.Fatalf("expected recovery after gironaNegTTL (ok=%v len=%d calls=%d)", ok, len(arr), calls.Load())
	}

	// 4. Malformed JSON returns false cleanly.
	calls.Store(0)
	mode.Store(4)
	if _, _, ok := fetchGironaAppBus(ctx, "1", "anada", "105", now); ok {
		t.Fatal("expected false on malformed JSON")
	}

	// 5. Concurrent inflight coalescing: 8 goroutines -> 1 upstream HTTP request.
	calls.Store(0)
	mode.Store(5)
	const callers = 8
	var wg sync.WaitGroup
	var okCount atomic.Int32
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			arr, _, ok := fetchGironaAppBus(ctx, "1", "anada", "200", now)
			if ok && len(arr) == 1 && arr[0].MinutesAway == 3 {
				okCount.Add(1)
			}
		}()
	}
	<-started
	time.Sleep(15 * time.Millisecond)
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("expected inflight coalescing to issue 1 HTTP request, got %d", calls.Load())
	}
	if okCount.Load() != callers {
		t.Fatalf("expected all %d callers to receive shared result, got %d", callers, okCount.Load())
	}

	// 6. Cache eviction at gironaCacheMaxEntries (expired first, then oldest fresh).
	mode.Store(0)
	gironaCache.mu.Lock()
	gironaCache.entries = make(map[string]gironaCacheEntry, gironaCacheMaxEntries)
	for i := 0; i < gironaCacheMaxEntries; i++ {
		ts := now.Add(-time.Duration(gironaCacheMaxEntries-i) * time.Millisecond)
		if i == 0 {
			ts = now.Add(-gironaCacheTTL - time.Minute)
		}
		gironaCache.entries[fmt.Sprintf("9|anada|%d", i)] = gironaCacheEntry{at: ts}
	}
	gironaCache.mu.Unlock()
	if _, _, ok := fetchGironaAppBus(ctx, "1", "anada", "301", now); !ok {
		t.Fatal("expected eviction insert 1 to succeed")
	}
	gironaCache.mu.Lock()
	_, expiredStillThere := gironaCache.entries["9|anada|0"]
	gironaCache.mu.Unlock()
	if expiredStillThere {
		t.Error("expected expired entry 9|anada|0 evicted")
	}
	if _, _, ok := fetchGironaAppBus(ctx, "1", "anada", "302", now); !ok {
		t.Fatal("expected eviction insert 2 to succeed")
	}
	gironaCache.mu.Lock()
	_, oldestStillThere := gironaCache.entries["9|anada|1"]
	cacheLen := len(gironaCache.entries)
	gironaCache.mu.Unlock()
	if oldestStillThere {
		t.Error("expected oldest fresh entry 9|anada|1 evicted")
	}
	if cacheLen > gironaCacheMaxEntries {
		t.Errorf("gironaCache len %d > %d", cacheLen, gironaCacheMaxEntries)
	}

	// 7. Network error after server closes returns false and sets negUntil.
	srv.Close()
	if _, _, ok := fetchGironaAppBus(ctx, "1", "anada", "400", now); ok {
		t.Fatal("expected false on network error")
	}
	gironaCache.mu.Lock()
	_, negSet := gironaCache.negUntil["1|anada|400"]
	gironaCache.mu.Unlock()
	if !negSet {
		t.Error("expected negUntil to be set after network error")
	}
}

func TestGironaAllVehicles(t *testing.T) {
	now := time.Date(2026, 12, 16, 13, 30, 0, 0, madrid)
	prev := gironaFleetLive.Swap(nil)
	t.Cleanup(func() { gironaFleetLive.Store(prev) })

	if got := gironaAllVehicles(now, nil); got != nil {
		t.Fatalf("expected nil when gironaFleetLive is nil, got %v", got)
	}
	v1 := O("id", "GIR_1", "lat", 41.980, "lon", 2.820, "nextStopEtaSec", 300.0, "predictionAgeSec", 0.0)
	v2 := O("id", "GIR_2", "lat", 42.100, "lon", 2.950, "nextStopEtaSec", 300.0, "predictionAgeSec", 0.0)
	staleAt := now.Add(-gironaLineMaxAge - time.Minute)
	gironaFleetLive.Store(&gironaFleetSnap{at: staleAt, vehicles: []estimatedBusRecord{newEstimatedBusRecord(v1, staleAt, 300, true, gironaLineMaxAge)}})
	if got := gironaAllVehicles(now, nil); got != nil {
		t.Fatalf("expected nil for stale snapshot, got %v", got)
	}
	gironaFleetLive.Store(&gironaFleetSnap{at: now, vehicles: []estimatedBusRecord{
		newEstimatedBusRecord(v1, now, 300, true, gironaLineMaxAge),
		newEstimatedBusRecord(v2, now, 300, true, gironaLineMaxAge),
	}})
	if got := gironaAllVehicles(now, nil); len(got) != 2 {
		t.Fatalf("expected 2 vehicles without bbox, got %d", len(got))
	}
	box := &trainBox{minLat: 41.95, maxLat: 42.00, minLon: 2.78, maxLon: 2.85}
	got := gironaAllVehicles(now, box)
	if len(got) != 1 || got[0].(*Obj).Str("id") != "GIR_1" {
		t.Fatalf("expected only GIR_1 inside bbox, got %v", got)
	}
}

func TestGironaNegCacheBoundedAndPruned(t *testing.T) {
	resetGironaCachesForTest()
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 14, 0, 0, 0, madrid)

	// Return HTTP 404 (non-retryable) so each failure records negUntil without tripping host cooldown.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("not found"))
	}))
	defer srv.Close()

	origURL := gironaAppBusURL
	origTransport := rtHTTP.Transport
	rtHTTP.Transport = srv.Client().Transport
	gironaAppBusURL = srv.URL
	backoffKey := "girona:" + upstreamHostKey(srv.URL)
	upstreamGuard.reset(backoffKey)
	t.Cleanup(func() {
		rtHTTP.Transport = origTransport
		gironaAppBusURL = origURL
		upstreamGuard.reset(backoffKey)
		resetGironaCachesForTest()
	})

	// 1. Expired negUntil entry is deleted on read when !now.Before(until).
	gironaCache.mu.Lock()
	gironaCache.negUntil["1|anada|EXPIRED"] = now.Add(-time.Second)
	gironaCache.mu.Unlock()
	// Activate host cooldown so fetchGironaAppBus returns right after reading negUntil
	// without writing a new negUntil entry.
	upstreamGuard.recordFailure(backoffKey, http.StatusServiceUnavailable, "", upstreamBackoffConfig{Base: time.Minute, Min: time.Minute, Max: time.Minute})
	fetchGironaAppBus(ctx, "1", "anada", "EXPIRED", now)
	upstreamGuard.reset(backoffKey)
	gironaCache.mu.Lock()
	_, expiredStillPresent := gironaCache.negUntil["1|anada|EXPIRED"]
	gironaCache.mu.Unlock()
	if expiredStillPresent {
		t.Fatal("expected expired gironaCache.negUntil entry to be deleted on read")
	}

	// 2. Full map sweeps expired entries first, then evicts earliest-expiring entry.
	gironaCache.mu.Lock()
	gironaCache.negUntil = make(map[string]time.Time, gironaCacheMaxEntries)
	for i := 0; i < gironaCacheMaxEntries; i++ {
		exp := now.Add(time.Duration(i+1) * time.Second)
		if i == 0 {
			exp = now.Add(-time.Second) // expired
		}
		gironaCache.negUntil[fmt.Sprintf("9|anada|%d", i)] = exp
	}
	gironaCache.mu.Unlock()

	fetchGironaAppBus(ctx, "1", "anada", "NEW1", now)
	gironaCache.mu.Lock()
	_, neg0Present := gironaCache.negUntil["9|anada|0"]
	_, new1Present := gironaCache.negUntil["1|anada|NEW1"]
	lenAfterSweep := len(gironaCache.negUntil)
	gironaCache.mu.Unlock()
	if neg0Present {
		t.Error("expected expired 9|anada|0 to be swept")
	}
	if !new1Present || lenAfterSweep != gironaCacheMaxEntries {
		t.Fatalf("expected 1|anada|NEW1 present and len=%d, got present=%v len=%d", gironaCacheMaxEntries, new1Present, lenAfterSweep)
	}

	// Map is now full of fresh entries; 9|anada|1 has the earliest expiry (now+2s).
	fetchGironaAppBus(ctx, "1", "anada", "NEW2", now)
	gironaCache.mu.Lock()
	_, neg1Present := gironaCache.negUntil["9|anada|1"]
	lenAfterEvict := len(gironaCache.negUntil)
	gironaCache.mu.Unlock()
	if neg1Present {
		t.Error("expected earliest-expiring 9|anada|1 to be evicted")
	}
	if lenAfterEvict > gironaCacheMaxEntries {
		t.Fatalf("gironaCache.negUntil len %d > %d", lenAfterEvict, gironaCacheMaxEntries)
	}

	// 3. Burst of > gironaCacheMaxEntries distinct failing stops never exceeds 512 keys.
	for i := 0; i < gironaCacheMaxEntries+40; i++ {
		fetchGironaAppBus(ctx, "1", "anada", fmt.Sprintf("BURST_%d", i), now)
	}
	gironaCache.mu.Lock()
	finalLen := len(gironaCache.negUntil)
	gironaCache.mu.Unlock()
	if finalLen > gironaCacheMaxEntries {
		t.Fatalf("gironaCache.negUntil grew to %d, want <= %d", finalLen, gironaCacheMaxEntries)
	}
}

func TestGironaLiveDeparturesGTFSDelayOverlay(t *testing.T) {
	t.Setenv("ARRIBO_GIRONA", "1")
	resetGironaCachesForTest()
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 10, 30, 0, 0, madrid)
	stop := rtLineStop{ID: "15164", Name: "Estació", Lat: 41.600, Lon: 1.500}

	registerSyntheticBusTimetable(t, gironaAgencyID, []syntheticGTFSTrip{
		{RouteCode: "L1", DirectionID: 0, Headsign: "Avellaneda", StopID: "15164", DepartHHMM: "10:35:00"},
		{RouteCode: "L1", DirectionID: 0, Headsign: "Avellaneda", StopID: "15164", DepartHHMM: "11:00:00"},
		{RouteCode: "L1", DirectionID: 1, Headsign: "Montjuïc", StopID: "15164", DepartHHMM: "10:40:00"},
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("dir") {
		case "anada":
			// 3 min (10:33 vs 10:35 = -2m early), 9 min (10:39 vs 10:35 = +4m delayed),
			// 65 min (11:35, >25m after 11:00 -> out-of-window fallback).
			_, _ = w.Write([]byte(`{"contingut":"<div>3 min</div><div>9 min</div><div>65 min</div>"}`))
		case "tornada":
			// 10 min (10:40 vs 10:40 = 0m on_time).
			_, _ = w.Write([]byte(`{"contingut":"<div>10 min</div>"}`))
		default:
			_, _ = w.Write([]byte(`{"contingut":"<span>(sense informació)</span>"}`))
		}
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)

	origURL := gironaAppBusURL
	gironaAppBusURL = srv.URL
	t.Cleanup(func() {
		gironaAppBusURL = origURL
		resetGironaCachesForTest()
	})

	// 1. Direction "0": early (-2m), delayed (+4m), and out-of-window fallback.
	got0 := gironaLiveDepartures(ctx, gironaAgencyID, stop, "L1", "0", now)
	if got0 == nil {
		t.Fatal("expected Girona dir=0 departures, got nil")
	}
	deps0 := got0.Arr("departures")
	if len(deps0) != 3 {
		t.Fatalf("dir=0: expected 3 departures, got %d (%s)", len(deps0), toJSON(deps0))
	}
	early := deps0[0].(*Obj)
	if early.Str("scheduledTime") != "10:35" || early.Num("delayMins") != -2 ||
		early.Str("delayStatus") != "early" || early.Str("delayBadgeText") != "−2 min" ||
		early.Str("delaySource") != "timetable" {
		t.Errorf("dir=0 early dep = %s", toJSON(early))
	}
	delayed := deps0[1].(*Obj)
	if delayed.Str("scheduledTime") != "10:35" || delayed.Num("delayMins") != 4 ||
		delayed.Str("delayStatus") != "delayed" || delayed.Str("delayBadgeText") != "+4 min" ||
		delayed.Str("delaySource") != "timetable" {
		t.Errorf("dir=0 delayed dep = %s", toJSON(delayed))
	}
	fallback := deps0[2].(*Obj)
	if fallback.Get("delayMins") != nil || fallback.Str("delayStatus") != "live" ||
		fallback.Str("delayBadgeText") != "Temps real" || fallback.Str("delaySource") != "girona_appbus_unofficial" {
		t.Errorf("dir=0 out-of-window dep = %s", toJSON(fallback))
	}

	// 2. Direction "1": on-time (0m vs 10:40).
	got1 := gironaLiveDepartures(ctx, gironaAgencyID, stop, "L1", "1", now)
	if got1 == nil {
		t.Fatal("expected Girona dir=1 departures, got nil")
	}
	deps1 := got1.Arr("departures")
	if len(deps1) != 1 {
		t.Fatalf("dir=1: expected 1 departure, got %d (%s)", len(deps1), toJSON(deps1))
	}
	onTime := deps1[0].(*Obj)
	if onTime.Str("scheduledTime") != "10:40" || onTime.Num("delayMins") != 0 ||
		onTime.Str("delayStatus") != "on_time" || onTime.Str("delayBadgeText") != "A l'hora" ||
		onTime.Str("delaySource") != "timetable" {
		t.Errorf("dir=1 on-time dep = %s", toJSON(onTime))
	}

	// 3. Direction "" (both directions queried concurrently, dirInt = -1).
	gotBoth := gironaLiveDepartures(ctx, "", stop, "L1", "", now)
	if gotBoth == nil {
		t.Fatal("expected Girona dir='' departures, got nil")
	}
	depsBoth := gotBoth.Arr("departures")
	if len(depsBoth) != 4 {
		t.Fatalf("dir='': expected 4 departures (3 anada + 1 tornada), got %d (%s)", len(depsBoth), toJSON(depsBoth))
	}
	// The 4th departure is tornada (10:40 -> 0m on_time, "timetable").
	tornada := depsBoth[3].(*Obj)
	if tornada.Str("scheduledTime") != "10:40" || tornada.Num("delayMins") != 0 ||
		tornada.Str("delayStatus") != "on_time" || tornada.Str("delayBadgeText") != "A l'hora" ||
		tornada.Str("delaySource") != "timetable" {
		t.Errorf("dir='' tornada dep = %s", toJSON(tornada))
	}
}

func TestGironaReadTimeAgingAndExpiration(t *testing.T) {
	resetGironaCachesForTest()
	t.Setenv("ARRIBO_GIRONA", "1")
	prev := gironaFleetLive.Swap(nil)
	t.Cleanup(func() {
		gironaFleetLive.Store(prev)
		resetGironaCachesForTest()
	})

	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)
	route := rtRoute{Code: "L1", Name: "Montjuïc - Avellaneda", Color: "#E2001A", TextColor: "#FFFFFF"}
	prof := &rtLineProfile{
		Code: "L1",
		Directions: []rtLineDirection{{
			DirectionID: 0,
			Headsign:    "Avellaneda",
			Stops: []rtLineStop{
				{ID: "10", Name: "Montjuïc", Lat: 41.990, Lon: 2.835},
				{ID: "11", Name: "Plaça Independència", Lat: 41.984, Lon: 2.824},
				{ID: "12", Name: "Estació", Lat: 41.979, Lon: 2.817},
				{ID: "13", Name: "Avellaneda", Lat: 41.972, Lon: 2.808},
			},
		}},
	}
	samples := map[string][]gironaArrival{
		"0\x0011": {{MinutesAway: 1, RealTime: true, Direction: "0", FetchedAt: t0}}, // 60s ETA -> expires past +90s
		"0\x0013": {{MinutesAway: 5, RealTime: true, Direction: "0", FetchedAt: t0}}, // 300s ETA -> expires past 4m maxAge
	}
	recs := gironaEstimateLineBusRecords(gironaAgencyID, route, prof, "0", samples, t0)
	if len(recs) != 2 {
		t.Fatalf("expected 2 Girona records, got %d", len(recs))
	}
	snap := &gironaFleetSnap{at: t0, vehicles: recs}
	gironaFleetLive.Store(snap)

	// At t0+75s: bus 1 has rem=-15s (clamped to 0), bus 2 has rem=225s; both have predictionAgeSec=75.
	t75 := t0.Add(75 * time.Second)
	got75 := gironaAllVehicles(t75, nil)
	if len(got75) != 2 {
		t.Fatalf("at +75s: expected 2 vehicles, got %d", len(got75))
	}
	for _, item := range got75 {
		o := item.(*Obj)
		if o.Num("predictionAgeSec") != 75 {
			t.Errorf("at +75s: predictionAgeSec = %v, want 75", o.Num("predictionAgeSec"))
		}
	}
	if got75[0].(*Obj).Num("nextStopEtaSec") != 0 || got75[1].(*Obj).Num("nextStopEtaSec") != 225 {
		t.Errorf("at +75s: etas = (%v, %v), want (0, 225)", got75[0].(*Obj).Num("nextStopEtaSec"), got75[1].(*Obj).Num("nextStopEtaSec"))
	}
	if c := gironaVehicleCounts(t75, nil); c != legacyCountSlice(got75) {
		t.Fatalf("at +75s: counts=%+v want %+v", c, legacyCountSlice(got75))
	}

	// Base *Obj inside shared snapshot must never be mutated.
	if snap.vehicles[0].base.Num("predictionAgeSec") != 0 || snap.vehicles[1].base.Num("nextStopEtaSec") != 300 {
		t.Errorf("shared snapshot base *Obj mutated: age=%v eta=%v", snap.vehicles[0].base.Num("predictionAgeSec"), snap.vehicles[1].base.Num("nextStopEtaSec"))
	}

	// At t0+95s: bus 1 (base 60s -> rem -35s < -30s) is dropped; only bus 2 remains.
	t95 := t0.Add(95 * time.Second)
	got95 := gironaAllVehicles(t95, nil)
	if len(got95) != 1 || got95[0].(*Obj).Num("predictionAgeSec") != 95 || got95[0].(*Obj).Num("nextStopEtaSec") != 205 {
		t.Fatalf("at +95s: got %s, want 1 vehicle with age=95 eta=205", toJSON(got95))
	}
	if c := gironaVehicleCounts(t95, nil); c != legacyCountSlice(got95) {
		t.Fatalf("at +95s: counts=%+v want %+v", c, legacyCountSlice(got95))
	}

	// At t0+4m1s (> gironaLineMaxAge): all vehicles dropped.
	tExpired := t0.Add(gironaLineMaxAge + time.Second)
	if got := gironaAllVehicles(tExpired, nil); got != nil {
		t.Fatalf("at +4m1s: expected nil, got %d vehicles", len(got))
	}
	if c := gironaVehicleCounts(tExpired, nil); c != (feedVehicleCounts{}) {
		t.Fatalf("at +4m1s: counts=%+v want zero", c)
	}

	// Line cache hit in gironaBusLineBuses ages predictionAgeSec and decrements nextStopEtaSec.
	gironaLineCache.mu.Lock()
	gironaLineCache.entries[gironaAgencyID+"\x00L1\x000"] = gironaLineCacheEntry{at: t0, buses: recs}
	gironaLineCache.mu.Unlock()
	op := &rtCatalogOp{AgencyID: gironaAgencyID, Lines: []rtRoute{route}, Profiles: map[string]*rtLineProfile{"L1": prof}}
	cached15 := gironaBusLineBuses(context.Background(), gironaAgencyID, op, "L1", "0", t0.Add(15*time.Second))
	if len(cached15) != 2 {
		t.Fatalf("line cache at +15s: expected 2 buses, got %d", len(cached15))
	}
	if cached15[0].(*Obj).Num("predictionAgeSec") != 15 || cached15[0].(*Obj).Num("nextStopEtaSec") != 45 {
		t.Errorf("line cache bus 0 at +15s: age=%v eta=%v, want 15/45", cached15[0].(*Obj).Num("predictionAgeSec"), cached15[0].(*Obj).Num("nextStopEtaSec"))
	}
	if cached15[1].(*Obj).Num("predictionAgeSec") != 15 || cached15[1].(*Obj).Num("nextStopEtaSec") != 285 {
		t.Errorf("line cache bus 1 at +15s: age=%v eta=%v, want 15/285", cached15[1].(*Obj).Num("predictionAgeSec"), cached15[1].(*Obj).Num("nextStopEtaSec"))
	}
}

func TestGironaLiveDeparturesMonotonicCountdown(t *testing.T) {
	resetGironaCachesForTest()
	t.Setenv("ARRIBO_GIRONA", "1")
	t.Cleanup(resetGironaCachesForTest)

	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)
	stop := rtLineStop{ID: "15164", StopCode: "15164", Name: "Plaça Independència", Lat: 41.984, Lon: 2.824}

	// Seed gironaCache directly so gironaLiveDepartures serves from cache at t0 and t0+15s.
	gironaCache.mu.Lock()
	gironaCache.entries["1|anada|15164"] = gironaCacheEntry{
		at: t0,
		arrivals: []gironaArrival{
			{MinutesAway: 0, RealTime: true, Direction: "0", FetchedAt: t0},
			{MinutesAway: 5, RealTime: true, Direction: "0", FetchedAt: t0},
		},
	}
	gironaCache.mu.Unlock()

	ctx := context.Background()
	res0 := gironaLiveDepartures(ctx, gironaAgencyID, stop, "L1", "0", t0)
	res15 := gironaLiveDepartures(ctx, gironaAgencyID, stop, "L1", "0", t0.Add(15*time.Second))
	if res0 == nil || res15 == nil {
		t.Fatalf("expected non-nil Girona departures: res0=%v res15=%v", res0, res15)
	}
	d0 := res0.Arr("departures")
	d15 := res15.Arr("departures")
	if len(d0) != 2 || len(d15) != 2 {
		t.Fatalf("expected 2 departures at t0 and t0+15s, got %d and %d", len(d0), len(d15))
	}
	if d0[1].(*Obj).Str("expectedIso") != d15[1].(*Obj).Str("expectedIso") {
		t.Errorf("expectedIso drifted: t0=%q t15=%q", d0[1].(*Obj).Str("expectedIso"), d15[1].(*Obj).Str("expectedIso"))
	}
	if d0[1].(*Obj).Num("minutesAway") != 5 || d15[1].(*Obj).Num("minutesAway") != 4 {
		t.Errorf("minutesAway = (%v -> %v), want (5 -> 4)", d0[1].(*Obj).Num("minutesAway"), d15[1].(*Obj).Num("minutesAway"))
	}
	if d15[0].(*Obj).Num("minutesAway") != 0 {
		t.Errorf("imminent bus at +15s minutesAway = %v, want 0", d15[0].(*Obj).Num("minutesAway"))
	}

	// Prediction elapsed past -30s is filtered out; if no live predictions remain, return nil.
	gironaCache.mu.Lock()
	gironaCache.entries["1|anada|15164"] = gironaCacheEntry{
		at:       t0.Add(-35 * time.Second),
		arrivals: []gironaArrival{{MinutesAway: 0, RealTime: true, Direction: "0", FetchedAt: t0.Add(-35 * time.Second)}},
	}
	gironaCache.mu.Unlock()
	// Use a now within gironaCacheTTL of cache entry? Cache entry is 35s old > 20s TTL,
	// so test with fetchedAt 35s earlier while entry.at is within TTL (simulating stale arrival timestamp).
	gironaCache.mu.Lock()
	gironaCache.entries["1|anada|15164"] = gironaCacheEntry{
		at:       t0,
		arrivals: []gironaArrival{{MinutesAway: 0, RealTime: true, Direction: "0", FetchedAt: t0.Add(-35 * time.Second)}},
	}
	gironaCache.mu.Unlock()
	if got := gironaLiveDepartures(ctx, gironaAgencyID, stop, "L1", "0", t0); got != nil {
		t.Fatalf("expected nil when only live arrival elapsed past -30s, got %s", toJSON(got))
	}
}

func TestGironaInvertedInferredDirectionFallback(t *testing.T) {
	t.Setenv("ARRIBO_GIRONA", "1")
	resetGironaCachesForTest()
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 10, 30, 0, 0, madrid)

	// Model Girona L1 where inferRouteDirections assigned direction_id=0 to
	// appbus "tornada" (stops 15014, 15015) and direction_id=1 to appbus "anada"
	// (stops 15001, 15002).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		dir, codi := q.Get("dir"), q.Get("codi")
		switch {
		case dir == "tornada" && (codi == "15014" || codi == "15015"):
			_, _ = w.Write([]byte(`{"contingut":"<div>4 minuts</div>"}`))
		case dir == "anada" && (codi == "15001" || codi == "15002"):
			_, _ = w.Write([]byte(`{"contingut":"<div>7 minuts</div>"}`))
		default:
			_, _ = w.Write([]byte(`{"contingut":"<span>(sense informació)</span>"}`))
		}
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)

	origURL := gironaAppBusURL
	gironaAppBusURL = srv.URL
	t.Cleanup(func() {
		gironaAppBusURL = origURL
		resetGironaCachesForTest()
	})

	// 1. gironaLiveDepartures for direction="0" at stop 15014 tries anada (empty),
	// falls back to tornada, and returns live departures tagged with direction="0".
	stop0 := rtLineStop{ID: "15014", StopCode: "15014", Name: "Avellaneda", Lat: 41.972, Lon: 2.808}
	got0 := gironaLiveDepartures(ctx, gironaAgencyID, stop0, "L1", "0", now)
	if got0 == nil {
		t.Fatal("expected live departures for inverted dir=0 stop 15014, got nil")
	}
	deps0 := got0.Arr("departures")
	if len(deps0) != 1 || deps0[0].(*Obj).Str("direction") != "0" || deps0[0].(*Obj).Num("minutesAway") != 4 {
		t.Fatalf("unexpected inverted dir=0 departures: %s", toJSON(deps0))
	}

	// 2. gironaLiveDepartures for direction="1" at stop 15001 tries tornada (empty),
	// falls back to anada, and returns live departures tagged with direction="1".
	stop1 := rtLineStop{ID: "15001", StopCode: "15001", Name: "Montjuïc", Lat: 41.990, Lon: 2.835}
	got1 := gironaLiveDepartures(ctx, gironaAgencyID, stop1, "L1", "1", now)
	if got1 == nil {
		t.Fatal("expected live departures for inverted dir=1 stop 15001, got nil")
	}
	deps1 := got1.Arr("departures")
	if len(deps1) != 1 || deps1[0].(*Obj).Str("direction") != "1" || deps1[0].(*Obj).Num("minutesAway") != 7 {
		t.Fatalf("unexpected inverted dir=1 departures: %s", toJSON(deps1))
	}

	// 3. gironaBusLineBuses estimates buses for both inverted directions.
	resetGironaCachesForTest()
	route := rtRoute{Code: "L1", Name: "Montjuïc - Avellaneda", Color: "#E2001A", TextColor: "#FFFFFF"}
	prof := &rtLineProfile{
		Code: "L1",
		Directions: []rtLineDirection{
			{
				DirectionID: 0,
				Headsign:    "Montjuïc",
				Stops: []rtLineStop{
					{ID: "15014", StopCode: "15014", Name: "Avellaneda", Lat: 41.972, Lon: 2.808},
					{ID: "15015", StopCode: "15015", Name: "Estació", Lat: 41.979, Lon: 2.817},
				},
			},
			{
				DirectionID: 1,
				Headsign:    "Avellaneda",
				Stops: []rtLineStop{
					{ID: "15001", StopCode: "15001", Name: "Montjuïc", Lat: 41.990, Lon: 2.835},
					{ID: "15002", StopCode: "15002", Name: "Centre", Lat: 41.984, Lon: 2.824},
				},
			},
		},
	}
	op := &rtCatalogOp{
		AgencyID: gironaAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{route},
		Profiles: map[string]*rtLineProfile{"L1": prof},
	}
	buses := gironaBusLineBuses(ctx, gironaAgencyID, op, "L1", "both", now)
	if len(buses) != 2 {
		t.Fatalf("expected 2 estimated buses across both inverted directions, got %d (%s)", len(buses), toJSON(buses))
	}
	seenDir := map[string]bool{}
	for _, b := range buses {
		seenDir[b.(*Obj).Str("direction")] = true
	}
	if !seenDir["0"] || !seenDir["1"] {
		t.Errorf("expected buses in both directions 0 and 1, got %v (%s)", seenDir, toJSON(buses))
	}
}

func TestGironaAppIndexHTMLParser(t *testing.T) {
	fixture := `<!DOCTYPE html><html><body>
		<div class="col-sm-6 destinacio"><a href="javascript: activar_anada();" id="boto_anada" class="actiu">Destinació Girona</a></div>
		<div class="col-sm-6 destinacio"><a href="javascript: activar_tornada();" id="boto_tornada">Destinació Salt</a></div>
		<ul class="parades" id="parades_anada">
			<li id="stop_15248_anada" class="stop_info" data-codi="15248" data-dir="anada">
				<div class="stop_name"><p class="nom"><span>15248 |</span> Espai Giron&egrave;s (Salt)</p></div>
			</li>
			<li id="stop_15244_anada" class="stop_info" data-dir="anada" data-codi="15244">
				<div class="stop_name"><p class="nom"><span>15244 |</span> C. Major - C. Merc&egrave; Rodoreda (Salt)</p></div>
			</li>
			<li id="stop_bad" class="stop_info" data-codi="invalid" data-dir="anada">
				<div class="stop_name"><p class="nom">Ignored non-numeric</p></div>
			</li>
		</ul>
		<ul class="parades" id="parades_tornada" style="display:none">
			<li id="stop_15226_tornada" class="stop_info" data-codi="15226" data-dir="tornada">
				<div class="stop_name"><p class="nom"><span>15226 |</span> Santa Eug&egrave;nia 44</p></div>
			</li>
			<li id="stop_15248_tornada" class="stop_info" data-codi="15248" data-dir="tornada">
				<div class="stop_name"><p class="nom"><span>15248 |</span> Espai Giron&egrave;s (Salt)</p></div>
			</li>
		</ul>
	</body></html>`

	cat, err := parseGironaAppIndexHTML("3", []byte(fixture))
	if err != nil {
		t.Fatalf("parseGironaAppIndexHTML failed: %v", err)
	}
	if cat.AnadaLabel != "Destinació Girona" || cat.TornadaLabel != "Destinació Salt" {
		t.Errorf("unexpected labels: anada=%q tornada=%q", cat.AnadaLabel, cat.TornadaLabel)
	}
	if len(cat.AnadaStops) != 2 || cat.AnadaStops[0].Codi != "15248" || cat.AnadaStops[0].Name != "Espai Gironès (Salt)" ||
		cat.AnadaStops[1].Codi != "15244" || cat.AnadaStops[1].Name != "C. Major - C. Mercè Rodoreda (Salt)" {
		t.Errorf("unexpected anada stops: %+v", cat.AnadaStops)
	}
	if len(cat.TornadaStops) != 2 || cat.TornadaStops[0].Codi != "15226" || cat.TornadaStops[0].Name != "Santa Eugènia 44" {
		t.Errorf("unexpected tornada stops: %+v", cat.TornadaStops)
	}

	// Empty or changed markup fails safely without panicking.
	if _, err := parseGironaAppIndexHTML("3", []byte(`<html><body><p>Maintenance</p></body></html>`)); err == nil {
		t.Fatal("expected error for HTML without stops")
	}
}

func TestGironaCatalogAtomicDiskCacheAndFallback(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("DATA_DIR", tmpDir)
	resetGironaCachesForTest()

	var failMode atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failMode.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		linia := r.URL.Query().Get("linia")
		_, _ = fmt.Fprintf(w, `<html>
			<a id="boto_anada">Destinació A%s</a>
			<a id="boto_tornada">Destinació B%s</a>
			<ul id="parades_anada">
				<li data-codi="10%s" data-dir="anada"><p class="nom"><span>10%s |</span> Stop A%s</p></li>
			</ul>
			<ul id="parades_tornada">
				<li data-codi="20%s" data-dir="tornada"><p class="nom"><span>20%s |</span> Stop B%s</p></li>
			</ul>
		</html>`, linia, linia, linia, linia, linia, linia, linia, linia)
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)

	origIdxURL := gironaAppIndexURL
	origDelay := gironaCatalogFetchDelay
	gironaAppIndexURL = srv.URL
	gironaCatalogFetchDelay = 0
	backoffKey := "girona:" + upstreamHostKey(srv.URL)
	upstreamGuard.reset(backoffKey)
	t.Cleanup(func() {
		gironaAppIndexURL = origIdxURL
		gironaCatalogFetchDelay = origDelay
		upstreamGuard.reset(backoffKey)
		resetGironaCachesForTest()
	})

	now := time.Date(2026, 12, 17, 9, 0, 0, 0, madrid)
	n := syncGironaAppBusCatalog(context.Background(), now)
	if n != len(gironaAppBusAllLines) {
		t.Fatalf("syncGironaAppBusCatalog synced %d lines, want %d", n, len(gironaAppBusAllLines))
	}

	// Verify atomic file exists at DATA_DIR/girona/appbus_catalog.json without .tmp residue.
	catPath := filepath.Join(tmpDir, "girona", "appbus_catalog.json")
	raw, err := os.ReadFile(catPath)
	if err != nil {
		t.Fatalf("expected catalog file at %s: %v", catPath, err)
	}
	if _, err := os.Stat(catPath + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("unexpected leftover temp file %s.tmp", catPath)
	}
	var disk gironaAppBusCatalogFile
	if err := json.Unmarshal(raw, &disk); err != nil || len(disk.Lines) != 13 {
		t.Fatalf("invalid catalog JSON on disk: len=%d err=%v", len(disk.Lines), err)
	}

	// Clear in-memory state and verify lazy load from disk works immediately.
	gironaCatalog.mu.Lock()
	gironaCatalog.lines = map[string]*gironaAppBusLineCatalog{}
	gironaCatalog.loaded = false
	gironaCatalog.loadedPath = ""
	gironaCatalog.mu.Unlock()

	if l16 := gironaCatalogGetLine("16"); l16 == nil || l16.AnadaLabel != "Destinació A16" || len(l16.AnadaStops) != 1 {
		t.Fatalf("expected line 16 loaded from disk cache, got %+v", l16)
	}

	// Upstream failure must preserve cached disk/memory catalog cleanly.
	failMode.Store(true)
	if synced := syncGironaAppBusCatalog(context.Background(), now.Add(25*time.Hour)); synced != 0 {
		t.Fatalf("expected 0 synced lines during 503 outage, got %d", synced)
	}
	if l3 := gironaCatalogGetLine("3"); l3 == nil || l3.TornadaStops[0].Codi != "203" {
		t.Fatalf("expected cached line 3 preserved after upstream failure, got %+v", l3)
	}
}

func TestGironaDynamicDirectionResolutionAll13Lines(t *testing.T) {
	type lineCase struct {
		agency       string
		code         string
		lineNum      string
		anadaLabel   string
		tornadaLabel string
		gtfs0Head    string
		gtfs1Head    string
		wantDir0     string
		wantDir1     string
		teisaNulls   bool
	}
	cases := []lineCase{
		// Inverted TMG lines: L1, L8, L12
		{gironaAgencyID, "L1", "1", "Destinació Montjuïc", "Destinació Avellaneda", "Avellaneda", "Montjuïc", "tornada", "anada", false},
		{gironaAgencyID, "L8", "8", "Destinació Estació d'Autobusos / Renfe", "Destinació UdG Montilivi", "UdG Montilivi", "Estació d'Autobusos / Renfe", "tornada", "anada", false},
		{gironaAgencyID, "L12", "12", "Destinació Sant Daniel", "Destinació Puig d'en Roca", "Puig d'en Roca", "Sant Daniel", "tornada", "anada", false},
		// Normal TMG lines: L2, L5, L7, L10, L11
		{gironaAgencyID, "L2", "2", "Destinació Hospital Josep Trueta", "Destinació Avellaneda", "Hospital Josep Trueta", "Avellaneda", "anada", "tornada", false},
		{gironaAgencyID, "L5", "5", "Destinació Germans Sàbat", "Destinació Aiguaviva", "Germans Sàbat", "Aiguaviva", "anada", "tornada", false},
		{gironaAgencyID, "L7", "7", "Destinació Torre Gironella", "Destinació Can Gibert del Pla", "Torre Gironella", "Can Gibert del Pla", "anada", "tornada", false},
		{gironaAgencyID, "L10", "10", "Destinació Fornells de la Selva", "Destinació Estació d'Autobusos / Renfe", "Fornells de la Selva", "Estació d'Autobusos / Renfe", "anada", "tornada", false},
		{gironaAgencyID, "L11", "11", "Destinació CAP Güell", "Destinació UdG - Montilivi", "CAP Güell", "UdG - Montilivi", "anada", "tornada", false},
		// Inverted TEISA lines: L0968/L3, L1383/L4, L1665/L6, L1800/L9, L2021/L16
		{gencatBusAgencyID, "L0968", "3", "Destinació Girona", "Destinació Salt", "Salt", "Girona", "tornada", "anada", true},
		{gencatBusAgencyID, "L1383", "4", "Destinació Girona", "Destinació Salt", "Salt", "Girona", "tornada", "anada", true},
		{gencatBusAgencyID, "L1665", "6", "Destinació Vila-roja (per Pedret)", "Destinació Sant Julià de Ramis (per Pedret)", "Sant Julià de Ramis", "Vila-roja", "tornada", "anada", true},
		{gencatBusAgencyID, "L1800", "9", "Destinació UdG Montilivi (per c. Emili Grahit)", "Destinació Salt (per c. Emili Grahit)", "Salt", "UdG Montilivi", "tornada", "anada", true},
		{gencatBusAgencyID, "L2021", "16", "Destinació Girona (per Sarrià de Ter)", "Destinació Sant Julià de Ramis (per Sarrià de Ter)", "Sant Julià de Ramis", "Girona", "tornada", "anada", true},
	}

	for _, tc := range cases {
		cat := &gironaAppBusLineCatalog{
			LineNum:      tc.lineNum,
			AnadaLabel:   tc.anadaLabel,
			TornadaLabel: tc.tornadaLabel,
			AnadaStops: []gironaAppBusStop{
				{Codi: "1001", Name: "Origen " + tc.tornadaLabel},
				{Codi: "1002", Name: "Centre Rambla"},
				{Codi: "1003", Name: strings.TrimPrefix(tc.anadaLabel, "Destinació ")},
			},
			TornadaStops: []gironaAppBusStop{
				{Codi: "2001", Name: "Origen " + tc.anadaLabel},
				{Codi: "2002", Name: "Centre Rambla"},
				{Codi: "2003", Name: strings.TrimPrefix(tc.tornadaLabel, "Destinació ")},
			},
		}

		makeStops := func(wantWord string) []rtLineStop {
			src := cat.AnadaStops
			if wantWord == "tornada" {
				src = cat.TornadaStops
			}
			out := make([]rtLineStop, len(src))
			for i, s := range src {
				sc := s.Codi
				id := s.Codi
				if tc.teisaNulls {
					id = fmt.Sprintf("PF%s%d", tc.lineNum, i)
					if i == 0 {
						sc = "null"
					} else if i == 1 {
						sc = "1707907" // invalid Generalitat code
					}
				}
				out[i] = rtLineStop{ID: id, StopCode: sc, Name: s.Name}
			}
			return out
		}

		prof := &rtLineProfile{
			Code: tc.code,
			Directions: []rtLineDirection{
				{DirectionID: 0, Headsign: tc.gtfs0Head, Stops: makeStops(tc.wantDir0)},
				{DirectionID: 1, Headsign: tc.gtfs1Head, Stops: makeStops(tc.wantDir1)},
			},
		}
		got := gironaResolveDirectionMap(tc.agency, prof, cat)
		if got["0"] != tc.wantDir0 || got["1"] != tc.wantDir1 {
			t.Errorf("%s:%s (%s) dirMap = %v, want 0->%s 1->%s", tc.agency, tc.code, tc.lineNum, got, tc.wantDir0, tc.wantDir1)
		}
	}
}

func TestGironaInvertedLiveDeparturesAndTeisaStopFallback(t *testing.T) {
	t.Setenv("ARRIBO_GIRONA", "1")
	t.Setenv("DATA_DIR", t.TempDir())
	resetGironaCachesForTest()
	t.Cleanup(resetGironaCachesForTest)

	// Seed app_index.php catalogs for L1 (inverted TMG) and L3 (inverted TEISA L0968).
	gironaCatalog.mu.Lock()
	gironaCatalog.lines["1"] = &gironaAppBusLineCatalog{
		LineNum:      "1",
		AnadaLabel:   "Destinació Montjuïc",
		TornadaLabel: "Destinació Avellaneda",
		AnadaStops: []gironaAppBusStop{
			{Codi: "15014", Name: "L'Avellaneda"},
			{Codi: "15059", Name: "Tennis Palau"},
			{Codi: "15099", Name: "Montjuïc"},
		},
		TornadaStops: []gironaAppBusStop{
			{Codi: "15099", Name: "Montjuïc"},
			{Codi: "15060", Name: "Tennis Palau"},
			{Codi: "15014", Name: "L'Avellaneda"},
		},
	}
	gironaCatalog.lines["3"] = &gironaAppBusLineCatalog{
		LineNum:      "3",
		AnadaLabel:   "Destinació Girona",
		TornadaLabel: "Destinació Salt",
		AnadaStops: []gironaAppBusStop{
			{Codi: "15248", Name: "Espai Gironès (Salt)"},
			{Codi: "15244", Name: "C. Major - C. Mercè Rodoreda (Salt)"},
			{Codi: "15226", Name: "Santa Eugènia 44"},
		},
		TornadaStops: []gironaAppBusStop{
			{Codi: "15227", Name: "Pl. Marquès de Camps"},
			{Codi: "15245", Name: "C. Major - C. Mercè Rodoreda (Salt)"},
			{Codi: "15249", Name: "Espai Gironès (Salt)"},
		},
	}
	gironaCatalog.mu.Unlock()

	// Seed rtCatalog profiles with inverted GTFS directions.
	prevGirona, hadGirona := rtCatalog.Load(gironaAgencyID)
	prevGencat, hadGencat := rtCatalog.Load(gencatBusAgencyID)
	rtCatalog.Store(gironaAgencyID, &rtCatalogOp{
		AgencyID: gironaAgencyID,
		Profiles: map[string]*rtLineProfile{
			"L1": {
				Code: "L1",
				Directions: []rtLineDirection{
					{DirectionID: 0, Headsign: "Avellaneda", Stops: []rtLineStop{
						{ID: "15099", Name: "Montjuïc"},
						{ID: "15060", Name: "Tennis Palau"},
						{ID: "15014", Name: "L'Avellaneda"},
					}},
					{DirectionID: 1, Headsign: "Montjuïc", Stops: []rtLineStop{
						{ID: "15014", Name: "L'Avellaneda"},
						{ID: "15059", Name: "Tennis Palau"},
						{ID: "15099", Name: "Montjuïc"},
					}},
				},
			},
		},
	})
	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Profiles: map[string]*rtLineProfile{
			"L0968": {
				Code: "L0968",
				Directions: []rtLineDirection{
					{DirectionID: 0, Headsign: "Salt", Stops: []rtLineStop{
						{ID: "PF1", StopCode: "null", Name: "Girona - Pl. Marquès de Camps"},
						{ID: "PF2", StopCode: "1707907", Name: "Salt - C. Major - C. Mercè Rodoreda"},
						{ID: "PF3", StopCode: "null", Name: "Salt - Espai Gironès"},
					}},
					{DirectionID: 1, Headsign: "Girona", Stops: []rtLineStop{
						{ID: "PF4", StopCode: "null", Name: "Salt - Espai Gironès"},
						{ID: "PF5", StopCode: "1707907", Name: "Salt - C. Major - C. Mercè Rodoreda"},
						{ID: "PF6", StopCode: "15226", Name: "Santa Eugènia 44"},
					}},
				},
			},
		},
	})
	t.Cleanup(func() {
		if hadGirona {
			rtCatalog.Store(gironaAgencyID, prevGirona)
		} else {
			rtCatalog.Delete(gironaAgencyID)
		}
		if hadGencat {
			rtCatalog.Store(gencatBusAgencyID, prevGencat)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
		resetGironaCachesForTest()
	})

	var mu sync.Mutex
	var gotQueries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mu.Lock()
		gotQueries = append(gotQueries, q.Get("linia")+"|"+q.Get("dir")+"|"+q.Get("codi"))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"contingut":"<div>4 minuts</div>"}`))
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)
	origURL := gironaAppBusURL
	gironaAppBusURL = srv.URL
	t.Cleanup(func() { gironaAppBusURL = origURL })

	now := time.Date(2026, 12, 16, 10, 30, 0, 0, madrid)
	ctx := context.Background()

	// 1. Inverted TMG L1 dir=0 queries appbus dir=tornada and emits GTFS direction "0".
	out0 := gironaLiveDepartures(ctx, gironaAgencyID, rtLineStop{ID: "15060", Name: "Tennis Palau"}, "L1", "0", now)
	if out0 == nil {
		t.Fatal("expected live departures for inverted L1 dir=0")
	}
	deps0 := out0.Arr("departures")
	if len(deps0) != 1 || deps0[0].(*Obj).Str("direction") != "0" {
		t.Errorf("expected GTFS direction '0', got %s", toJSON(deps0))
	}
	// 2. Inverted TMG L1 dir=1 queries appbus dir=anada and emits GTFS direction "1".
	out1 := gironaLiveDepartures(ctx, gironaAgencyID, rtLineStop{ID: "15059", Name: "Tennis Palau"}, "L1", "1", now)
	if out1 == nil {
		t.Fatal("expected live departures for inverted L1 dir=1")
	}
	deps1 := out1.Arr("departures")
	if len(deps1) != 1 || deps1[0].(*Obj).Str("direction") != "1" {
		t.Errorf("expected GTFS direction '1', got %s", toJSON(deps1))
	}

	// 3. TEISA L0968 dir=1 with literal "null" stop_code resolves to 15248 (anada).
	teisaNull := rtLineStop{ID: "PF4", StopCode: "null", Name: "Salt - Espai Gironès"}
	outT1 := gironaLiveDepartures(ctx, gencatBusAgencyID, teisaNull, "L0968", "1", now)
	if outT1 == nil || outT1.Arr("departures")[0].(*Obj).Str("direction") != "1" {
		t.Fatalf("expected TEISA L0968 dir=1 live departure with GTFS direction '1', got %v", outT1)
	}

	// 4. TEISA L0968 dir=0 with invalid Generalitat stop_code "1707907" resolves to 15245 (tornada).
	teisaBadCode := rtLineStop{ID: "PF2", StopCode: "1707907", Name: "Salt - C. Major - C. Mercè Rodoreda"}
	outT0 := gironaLiveDepartures(ctx, gencatBusAgencyID, teisaBadCode, "L0968", "0", now)
	if outT0 == nil || outT0.Arr("departures")[0].(*Obj).Str("direction") != "0" {
		t.Fatalf("expected TEISA L0968 dir=0 live departure with GTFS direction '0', got %v", outT0)
	}

	// 5. Unmatched stop with non-appbus code "16915" returns nil without querying appbus.
	unmatched := rtLineStop{ID: "PF99", StopCode: "16915", Name: "Parada Inexistent XYZ"}
	if res := gironaLiveDepartures(ctx, gencatBusAgencyID, unmatched, "L0968", "0", now); res != nil {
		t.Fatalf("expected nil for unmatched stop with invalid code 16915, got %s", toJSON(res))
	}

	mu.Lock()
	defer mu.Unlock()
	want := []string{"1|tornada|15060", "1|anada|15059", "3|anada|15248", "3|tornada|15245"}
	if len(gotQueries) != len(want) {
		t.Fatalf("got queries %v, want %v", gotQueries, want)
	}
	for i := range want {
		if gotQueries[i] != want[i] {
			t.Errorf("query[%d] = %q, want %q", i, gotQueries[i], want[i])
		}
	}
}

func TestGironaBusLineBusesPreFilterSamplingAndWeekendExclusion(t *testing.T) {
	t.Setenv("ARRIBO_GIRONA", "1")
	t.Setenv("DATA_DIR", t.TempDir())
	resetGironaCachesForTest()
	t.Cleanup(resetGironaCachesForTest)

	gironaCatalog.mu.Lock()
	gironaCatalog.lines["6"] = &gironaAppBusLineCatalog{
		LineNum:      "6",
		AnadaLabel:   "Destinació Vila-roja",
		TornadaLabel: "Destinació Sant Julià de Ramis",
		AnadaStops: []gironaAppBusStop{
			{Codi: "15601", Name: "Sant Julià de Ramis"},
			{Codi: "15602", Name: "Hospital Trueta"},
			{Codi: "15603", Name: "Vila-roja"},
		},
		TornadaStops: []gironaAppBusStop{
			{Codi: "15610", Name: "Vila-roja"},
			{Codi: "15611", Name: "Ramon Folc"},
			{Codi: "15612", Name: "Cementiri (només dissabtes i festius)"},
			{Codi: "15613", Name: "Hospital Trueta"},
			{Codi: "15614", Name: "Sant Julià de Ramis"},
		},
	}
	gironaCatalog.mu.Unlock()

	var mu sync.Mutex
	var gotQueries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mu.Lock()
		gotQueries = append(gotQueries, q.Get("linia")+"|"+q.Get("dir")+"|"+q.Get("codi"))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"contingut":"<div>5 minuts</div>"}`))
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)
	origURL := gironaAppBusURL
	gironaAppBusURL = srv.URL
	t.Cleanup(func() {
		gironaAppBusURL = origURL
		resetGironaCachesForTest()
	})

	route := rtRoute{Code: "L1665", Name: "L6 Vila-roja - Sant Julià", Color: "#007a5a", TextColor: "#FFFFFF"}
	prof := &rtLineProfile{
		Code: "L1665",
		Directions: []rtLineDirection{{
			DirectionID: 0,
			Headsign:    "Sant Julià de Ramis",
			Stops: []rtLineStop{
				{ID: "PF1", StopCode: "null", Name: "Vila-roja", Lat: 41.970, Lon: 2.830},
				{ID: "PF2", StopCode: "1707907", Name: "Unknown Stop A", Lat: 41.972, Lon: 2.828},
				{ID: "PF3", StopCode: "16915", Name: "Unknown Stop B", Lat: 41.974, Lon: 2.826},
				{ID: "PF4", StopCode: "null", Name: "Unknown Stop C", Lat: 41.976, Lon: 2.824},
				{ID: "PF5", StopCode: "1707907", Name: "Ramon Folc", Lat: 41.984, Lon: 2.823},
				{ID: "PF6", StopCode: "15612", Name: "Cementiri (només dissabtes i festius)", Lat: 41.988, Lon: 2.822},
				{ID: "PF7", StopCode: "null", Name: "Hospital Trueta", Lat: 41.995, Lon: 2.820},
				{ID: "PF8", StopCode: "15614", Name: "Sant Julià de Ramis", Lat: 42.020, Lon: 2.835},
			},
		}},
	}
	op := &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{route},
		Profiles: map[string]*rtLineProfile{"L1665": prof},
	}

	// Wednesday: weekend-only stop 15612 and invalid codes 1707907/16915 are filtered out BEFORE sampling.
	wednesday := time.Date(2026, 12, 16, 11, 0, 0, 0, madrid)
	buses := gironaBusLineBuses(context.Background(), gencatBusAgencyID, op, "L1665", "0", wednesday)
	if len(buses) == 0 {
		t.Fatal("expected estimated TEISA buses on weekday")
	}
	if b0 := buses[0].(*Obj); b0.Str("direction") != "0" || b0.Get("isEstimated") != true || b0.Get("isRealTime") != false || b0.Get("unofficial") != true {
		t.Errorf("unexpected estimated bus metadata: %s", toJSON(b0))
	}

	mu.Lock()
	for _, q := range gotQueries {
		if strings.Contains(q, "1707907") || strings.Contains(q, "16915") {
			t.Errorf("sent non-appbus Generalitat stop code: %q", q)
		}
		if strings.Contains(q, "15612") {
			t.Errorf("sampled weekend-only stop 15612 on weekday: %q", q)
		}
		if !strings.HasPrefix(q, "6|tornada|") {
			t.Errorf("expected inverted dir=tornada for L1665 dir=0, got %q", q)
		}
	}
	// Eligible on weekday: [15610, 15611, 15613, 15614] -> tmbSampleStopIndices(4, 6) picks indices [1, 2, 3].
	if len(gotQueries) != 3 {
		t.Errorf("expected 3 pre-filtered sampled stops on weekday, got %v", gotQueries)
	}
	gotQueries = nil
	mu.Unlock()

	// Saturday: weekend-only stop 15612 IS included in eligible stops.
	resetGironaCachesForTest()
	gironaCatalog.mu.Lock()
	gironaCatalog.lines["6"] = &gironaAppBusLineCatalog{
		LineNum:      "6",
		AnadaLabel:   "Destinació Vila-roja",
		TornadaLabel: "Destinació Sant Julià de Ramis",
		TornadaStops: []gironaAppBusStop{
			{Codi: "15610", Name: "Vila-roja"},
			{Codi: "15611", Name: "Ramon Folc"},
			{Codi: "15612", Name: "Cementiri (només dissabtes i festius)"},
			{Codi: "15613", Name: "Hospital Trueta"},
			{Codi: "15614", Name: "Sant Julià de Ramis"},
		},
	}
	gironaCatalog.mu.Unlock()
	saturday := time.Date(2026, 12, 19, 11, 0, 0, 0, madrid)
	_ = gironaBusLineBuses(context.Background(), gencatBusAgencyID, op, "L1665", "0", saturday)
	mu.Lock()
	foundWeekend := false
	for _, q := range gotQueries {
		if q == "6|tornada|15612" {
			foundWeekend = true
		}
	}
	if !foundWeekend {
		t.Errorf("expected weekend-only stop 15612 to be sampled on Saturday, got %v", gotQueries)
	}
	mu.Unlock()
}

func TestGironaPollerBackoffIsolationAndInterleaving(t *testing.T) {
	tmg := []gironaPollTarget{
		{agencyID: gironaAgencyID, code: "L1"},
		{agencyID: gironaAgencyID, code: "L2"},
		{agencyID: gironaAgencyID, code: "L5"},
	}
	teisa := []gironaPollTarget{
		{agencyID: gencatBusAgencyID, code: "L0968"},
		{agencyID: gencatBusAgencyID, code: "L1383"},
	}
	targets := gironaInterleavePollTargets(tmg, teisa)
	wantOrder := []string{"girona:L1", "gencat_bus:L0968", "girona:L2", "gencat_bus:L1383", "girona:L5"}
	if len(targets) != len(wantOrder) {
		t.Fatalf("interleaved len = %d, want %d", len(targets), len(wantOrder))
	}
	for i, w := range wantOrder {
		if got := targets[i].agencyID + ":" + targets[i].code; got != w {
			t.Errorf("targets[%d] = %q, want %q", i, got, w)
		}
	}

	b := newGironaPollerBackoff()
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, madrid)

	// 5 consecutive empty TEISA polls put gencat_bus into backoff, NOT girona.
	for i := 0; i < 5; i++ {
		b.recordResult(gencatBusAgencyID, "gencat_bus:L0968", 0, now)
	}
	if b.agencyReady(gencatBusAgencyID, now) {
		t.Fatal("expected gencat_bus to be in backoff after 5 consecutive empty polls")
	}
	if !b.agencyReady(gironaAgencyID, now) {
		t.Fatal("expected girona TMG to remain unaffected by gencat_bus backoff")
	}

	// pickNext skips backed-off gencat_bus targets and keeps polling girona at normal 12 s cadence.
	cursor := 0
	for i := 0; i < 3; i++ {
		tgt, ok, wait := b.pickNext(targets, &cursor, now)
		if !ok || tgt.agencyID != gironaAgencyID || wait != gironaPollStep {
			t.Fatalf("step %d: got (%+v, ok=%v, wait=%v), want girona target at %v", i, tgt, ok, wait, gironaPollStep)
		}
	}

	// When both agencies are in backoff, pickNext returns ok=false with backoff wait > gironaPollStep.
	for i := 0; i < 5; i++ {
		b.recordResult(gironaAgencyID, "girona:L1", 0, now)
	}
	if _, ok, wait := b.pickNext(targets, &cursor, now); ok || wait <= gironaPollStep {
		t.Fatalf("expected all-backed-off wait > %v, got ok=%v wait=%v", gironaPollStep, ok, wait)
	}

	// A single non-empty poll clears backoff for that agency only.
	b.recordResult(gironaAgencyID, "girona:L1", 2, now)
	if !b.agencyReady(gironaAgencyID, now) || b.agencyReady(gencatBusAgencyID, now) {
		t.Fatal("expected only girona backoff cleared after live buses returned")
	}
}

func TestGironaMultiStageStopNameNormalizationAndLandmarkSeparation(t *testing.T) {
	// 1. Selective parenthetical filtering preserves landmarks and strips boilerplate.
	if got := gironaNormStopName("Santa Eugènia (Plaça Rodona) 1"); !strings.Contains(got, "rodona") {
		t.Errorf("expected landmark 'rodona' preserved, got %q", got)
	}
	if got := gironaNormStopName("Passeig dels Països Catalans (Mercadona)"); !strings.Contains(got, "mercadona") {
		t.Errorf("expected landmark 'mercadona' preserved, got %q", got)
	}
	if got := gironaNormStopName("Passeig d'Olot (pavelló Santa Eugènia)"); !strings.Contains(got, "pavello") {
		t.Errorf("expected landmark 'pavello' preserved, got %q", got)
	}
	if got := gironaNormStopName("Sarrià de Ter (Ajuntament)"); got != "ajuntament" {
		t.Errorf("expected 'ajuntament', got %q", got)
	}
	if got := gironaNormStopName("c. Riu Güell (direcció Salt)"); got != "riu guell" {
		t.Errorf("expected boilerplate '(direcció Salt)' stripped, got %q", got)
	}
	if got := gironaNormStopName("avinguda Capellades (parada bus)"); got != "capellades" {
		t.Errorf("expected boilerplate '(parada bus)' stripped, got %q", got)
	}
	if got := gironaNormStopName("Destinació Vila-roja (per Pedret)"); got != "vila roja" {
		t.Errorf("expected route-via '(per Pedret)' stripped, got %q", got)
	}

	// 2. Catalan abbreviation canonicalization & compound splits.
	if sim := gironaNameSimilarity("Salt - TERM.BUS", "Terminal Bus (Salt)"); sim < 0.90 {
		t.Errorf("TERM.BUS vs Terminal Bus similarity = %.2f, want >= 0.90", sim)
	}
	if sim := gironaNameSimilarity("Santa Eugènia - ROVIRA V.", "C. Sta. Eugènia - C. Rovira i Virgili"); sim < 0.80 {
		t.Errorf("ROVIRA V. vs Rovira i Virgili similarity = %.2f, want >= 0.80", sim)
	}
	if sim := gironaNameSimilarity("Salt - FR.MACIÀ", "EUSES - C. F. Macià (Salt)"); sim < 0.70 {
		t.Errorf("FR.MACIÀ vs EUSES - C. F. Macià similarity = %.2f, want >= 0.70", sim)
	}
	if sim := gironaNameSimilarity("Salt (Major) - DR.FERRAN", "C. Major - C. Doctor Ferran (Salt)"); sim < 0.90 {
		t.Errorf("DR.FERRAN vs Doctor Ferran similarity = %.2f, want >= 0.90", sim)
	}
	if sim := gironaNameSimilarity("Salt - ESTACIÓJOVE 2", "Av. P. Catalans - Estació Jove (Salt)"); sim < 0.65 {
		t.Errorf("ESTACIÓJOVE 2 vs Estació Jove similarity = %.2f, want >= 0.65", sim)
	}
	if sim := gironaNameSimilarity("crtra. Barcelona (direcció UdG)", "C. Barcelona"); sim < 0.90 {
		t.Errorf("crtra. Barcelona vs C. Barcelona similarity = %.2f, want >= 0.90", sim)
	}

	// 3. Landmark conflict prevents false same-avenue matches.
	if sim := gironaNameSimilarity("Passeig dels Països Catalans (Mercadona)", "Pg. Països Catalans - Estació Jove (Salt)"); sim >= 0.60 {
		t.Errorf("Mercadona vs Estació Jove must be suppressed (< 0.60), got %.2f", sim)
	}
	if sim := gironaNameSimilarity("Passeig dels Països Catalans (Mercadona)", "Pg. Països Catalans - Pg. M. de Camps (Salt)"); sim >= 0.60 {
		t.Errorf("Mercadona vs Pg. M. de Camps must be suppressed (< 0.60), got %.2f", sim)
	}
	if sim := gironaNameSimilarity("Passeig d'Olot (pavelló Santa Eugènia)", "Pg. d'Olot - c. del Turó"); sim >= 0.60 {
		t.Errorf("pavelló Santa Eugènia vs c. del Turó must be suppressed (< 0.60), got %.2f", sim)
	}
	if sim := gironaNameSimilarity("Passeig d'Olot (pavelló Santa Eugènia)", "Pg. d'Olot, 41 - Pavelló"); sim < 0.60 {
		t.Errorf("pavelló Santa Eugènia vs Pg. d'Olot, 41 - Pavelló must match (>= 0.60), got %.2f", sim)
	}
}

func TestGironaTeisaAcceptanceStopResolutions(t *testing.T) {
	resetGironaCachesForTest()
	t.Cleanup(resetGironaCachesForTest)

	// L3 tornada (dir=0): Mercadona must NOT map to 15249 (Estació Jove);
	// TERM.BUS -> 16212, ROVIRA V. -> 15229.
	l3TornadaCat := []gironaAppBusStop{
		{Codi: "15181", Name: "Pl. de Joan Brossa"},
		{Codi: "15226", Name: "C. Sta. Eugènia, 44 (La Punxa)"},
		{Codi: "15225", Name: "Pl. La Rodona"},
		{Codi: "15229", Name: "C. Sta. Eugènia - C. Rovira i Virgili"},
		{Codi: "15228", Name: "C. Sta. Eugènia - C. Monar"},
		{Codi: "15088", Name: "C. Agudes, 14"},
		{Codi: "17002", Name: "C. del Turó"},
		{Codi: "15255", Name: "Pg. Països Catalans - Pl. Catalunya (Salt)"},
		{Codi: "15249", Name: "Pg. Països Catalans - Estació Jove (Salt)"},
		{Codi: "15260", Name: "Pg. Països Catalans - C. Sambola (Salt)"},
		{Codi: "15254", Name: "Pg. Països Catalans - Pl. Mercat (Salt)"},
		{Codi: "15258", Name: "Pg. Països Catalans - Pg. M. de Camps (Salt)"},
		{Codi: "16335", Name: "Pavelló de Salt (Salt)"},
		{Codi: "16212", Name: "Terminal Bus (Salt)"},
		{Codi: "15248", Name: "Espai Gironès (Salt)"},
	}
	l3Dir0GTFS := []rtLineStop{
		{ID: "PF1", StopCode: "null", Name: "Plaça Joan Brossa", Lat: 41.98144, Lon: 2.81717},
		{ID: "PF2", StopCode: "15226", Name: "Santa Eugènia  44 (Parc Central)", Lat: 41.98105, Lon: 2.81567},
		{ID: "PF3", StopCode: "15027", Name: "Santa Eugènia (Plaça Rodona) 1", Lat: 41.98003, Lon: 2.81345},
		{ID: "PF4", StopCode: "null", Name: "Santa Eugènia - ROVIRA V.", Lat: 41.97871, Lon: 2.80995},
		{ID: "PF5", StopCode: "15228", Name: "Santa Eugènia - MONAR", Lat: 41.97720, Lon: 2.80552},
		{ID: "PF6", StopCode: "15088", Name: "Santa Eugènia - AGUDES 1", Lat: 41.97663, Lon: 2.80230},
		{ID: "PF7", StopCode: "null", Name: "Salt - P.CATALUNYA", Lat: 41.97399, Lon: 2.79928},
		{ID: "PF8", StopCode: "null", Name: "Passeig dels Països Catalans (Mercadona)", Lat: 41.97383, Lon: 2.79926},
		{ID: "PF9", StopCode: "null", Name: "Salt - Plaça Tres de Març", Lat: 41.97250, Lon: 2.79128},
		{ID: "PF10", StopCode: "null", Name: "Mercat Municipal (parada bus)", Lat: 41.97211, Lon: 2.78829},
		{ID: "PF11", StopCode: "null", Name: "Salt - Av. Països Catalans-Marquès de Camps", Lat: 41.97173, Lon: 2.78591},
		{ID: "PF12", StopCode: "null", Name: "Salt - TERM.BUS", Lat: 41.97047, Lon: 2.78184},
		{ID: "PF13", StopCode: "16951", Name: "Espai Gironès", Lat: 41.96741, Lon: 2.78093},
	}
	resL3D0 := gironaAlignDirectionStops(gencatBusAgencyID, l3Dir0GTFS, l3TornadaCat, nil)
	if resL3D0[3] != "15229" {
		t.Errorf("Santa Eugènia - ROVIRA V. = %q, want 15229", resL3D0[3])
	}
	if resL3D0[11] != "16212" {
		t.Errorf("Salt - TERM.BUS = %q, want 16212", resL3D0[11])
	}
	if resL3D0[7] == "15249" || resL3D0[7] == "15247" {
		t.Errorf("Passeig dels Països Catalans (Mercadona) wrongly mapped to %q", resL3D0[7])
	}

	// L3 anada (dir=1): Salt (Major) - DR.FERRAN -> 15241.
	l3AnadaCat := []gironaAppBusStop{
		{Codi: "15248", Name: "Espai Gironès (Salt)"},
		{Codi: "16212", Name: "Terminal Bus (Salt)"},
		{Codi: "15244", Name: "C. Major - C. Mercè Rodoreda (Salt)"},
		{Codi: "15242", Name: "C. Major - Pl. Verdaguer (Salt)"},
		{Codi: "15241", Name: "C. Major - C. Doctor Ferran (Salt)"},
	}
	l3Dir1GTFS := []rtLineStop{
		{ID: "PA1", StopCode: "16951", Name: "Espai Gironès", Lat: 41.96741, Lon: 2.78093},
		{ID: "PA2", StopCode: "null", Name: "Salt - TERM.BUS", Lat: 41.97047, Lon: 2.78184},
		{ID: "PA3", StopCode: "null", Name: "Salt (Major) - RUYRA", Lat: 41.97245, Lon: 2.78154},
		{ID: "PA4", StopCode: "null", Name: "Salt (Major) - J.VERDAGUER", Lat: 41.97346, Lon: 2.78501},
		{ID: "PA5", StopCode: "null", Name: "Salt (Major) - DR.FERRAN", Lat: 41.97444, Lon: 2.78828},
	}
	resL3D1 := gironaAlignDirectionStops(gencatBusAgencyID, l3Dir1GTFS, l3AnadaCat, nil)
	if resL3D1[1] != "16212" {
		t.Errorf("L3 anada Salt - TERM.BUS = %q, want 16212", resL3D1[1])
	}
	if resL3D1[4] != "15241" {
		t.Errorf("Salt (Major) - DR.FERRAN = %q, want 15241", resL3D1[4])
	}

	// L4 tornada (dir=0): Salt - FR.MACIÀ -> 15250.
	l4TornadaCat := []gironaAppBusStop{
		{Codi: "16213", Name: "Hospital Sta. Caterina (Salt)"},
		{Codi: "15250", Name: "EUSES - C. F. Macià (Salt)"},
		{Codi: "15248", Name: "Espai Gironès (Salt)"},
	}
	l4Dir0GTFS := []rtLineStop{
		{ID: "PB1", StopCode: "16213", Name: "Salt (Hospital) 1"},
		{ID: "PB2", StopCode: "null", Name: "Salt - FR.MACIÀ"},
		{ID: "PB3", StopCode: "16951", Name: "Espai Gironès"},
	}
	resL4D0 := gironaAlignDirectionStops(gencatBusAgencyID, l4Dir0GTFS, l4TornadaCat, nil)
	if resL4D0[1] != "15250" {
		t.Errorf("Salt - FR.MACIÀ = %q, want 15250", resL4D0[1])
	}

	// L9 anada (dir=1): Passeig d'Olot (pavelló Santa Eugènia) -> 15156 (NOT 15155).
	l9AnadaCat := []gironaAppBusStop{
		{Codi: "15155", Name: "Pg. d'Olot - c. del Turó"},
		{Codi: "15156", Name: "Pg. d'Olot, 41 - Pavelló"},
		{Codi: "15153", Name: "Riu Güell"},
	}
	l9Dir1GTFS := []rtLineStop{
		{ID: "PC1", StopCode: "null", Name: "GIRO-c.DEL TURÓ/AGUDES"},
		{ID: "PC2", StopCode: "null", Name: "Passeig d'Olot (pavelló Santa Eugènia)"},
		{ID: "PC3", StopCode: "null", Name: "c. Riu Güell (direcció Girona)"},
	}
	resL9D1 := gironaAlignDirectionStops(gencatBusAgencyID, l9Dir1GTFS, l9AnadaCat, nil)
	if resL9D1[1] != "15156" {
		t.Errorf("Passeig d'Olot (pavelló Santa Eugènia) = %q, want 15156 (must not map to 15155)", resL9D1[1])
	}
}

func TestGironaNAP1570CoordinateFallback(t *testing.T) {
	resetGironaCachesForTest()
	prevGirona, hadGirona := rtCatalog.Load(gironaAgencyID)
	t.Cleanup(func() {
		if hadGirona {
			rtCatalog.Store(gironaAgencyID, prevGirona)
		} else {
			rtCatalog.Delete(gironaAgencyID)
		}
		resetGironaCachesForTest()
	})

	// Seed TMG Girona NAP 1570 catalog with coordinates for appbus stop codes.
	rtCatalog.Store(gironaAgencyID, &rtCatalogOp{
		AgencyID: gironaAgencyID,
		Profiles: map[string]*rtLineProfile{
			"L1": {
				Code: "L1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []rtLineStop{
						{ID: "15116", StopCode: "15116", Name: "Pl. U d'Octubre de 2017", Lat: 41.98300, Lon: 2.81990},
						{ID: "15249", StopCode: "15249", Name: "Pg. Països Catalans - Estació Jove (Salt)", Lat: 41.97385, Lon: 2.79930},
						{ID: "15999", StopCode: "15999", Name: "Parada Llunyana", Lat: 41.99500, Lon: 2.84000},
					},
				}},
			},
		},
	})

	gironaCatalog.mu.Lock()
	gironaCatalog.lines["6"] = &gironaAppBusLineCatalog{
		LineNum: "6",
		AnadaStops: []gironaAppBusStop{
			{Codi: "15116", Name: "Pl. U d'Octubre de 2017"},
			{Codi: "15249", Name: "Pg. Països Catalans - Estació Jove (Salt)"},
			{Codi: "15999", Name: "Parada Llunyana"},
		},
	}
	gironaCatalog.mu.Unlock()

	// 1. Divergent GTFS name within 150 m resolves via NAP 1570 coordinates.
	nearStop := rtLineStop{
		ID:       "PF17079062",
		StopCode: "null",
		Name:     "Gran Via Jaume I 38 (Pl. Constitució)",
		Lat:      41.98296,
		Lon:      2.81986,
	}
	if got := gironaStopCodiForLine(gencatBusAgencyID, "6", "anada", nearStop, 0, 3); got != "15116" {
		t.Errorf("NAP 1570 coordinate fallback = %q, want 15116", got)
	}

	// 2. Stop > 150 m away with non-appbus code stays unmatched ("").
	farStop := rtLineStop{
		ID:       "PF999",
		StopCode: "1707907",
		Name:     "Parada Totalment Diferent",
		Lat:      41.99200, // ~330 m from 15999
		Lon:      2.84000,
	}
	if got := gironaStopCodiForLine(gencatBusAgencyID, "6", "anada", farStop, 2, 3); got != "" {
		t.Errorf("stop > 150 m away should remain unmatched, got %q", got)
	}

	// 3. Landmark conflict on same base street blocks spatial fallback even within 150 m.
	conflictStop := rtLineStop{
		ID:       "PF888",
		StopCode: "null",
		Name:     "Passeig dels Països Catalans (Mercadona)",
		Lat:      41.97383,
		Lon:      2.79926,
	}
	if got := gironaStopCodiForLine(gencatBusAgencyID, "6", "anada", conflictStop, 1, 3); got != "" {
		t.Errorf("landmark conflict must block spatial fallback, got %q", got)
	}
}

func TestGironaMonotonicAlignmentAndCacheInvalidation(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	resetGironaCachesForTest()
	prevGirona, hadGirona := rtCatalog.Load(gironaAgencyID)
	t.Cleanup(func() {
		if hadGirona {
			rtCatalog.Store(gironaAgencyID, prevGirona)
		} else {
			rtCatalog.Delete(gironaAgencyID)
		}
		resetGironaCachesForTest()
	})

	prof := &rtLineProfile{
		Code: "L1800",
		Directions: []rtLineDirection{{
			DirectionID: 1,
			Stops: []rtLineStop{
				{ID: "G0", StopCode: "null", Name: "Espai Gironès", Lat: 41.9674, Lon: 2.7809},
				{ID: "G1", StopCode: "null", Name: "Salt - CONSUM", Lat: 41.9710, Lon: 2.7828},
				{ID: "G2", StopCode: "null", Name: "Salt - P.ST.CUGAT", Lat: 41.9719, Lon: 2.7882},
				{ID: "G3", StopCode: "16207", Name: "Salt - ESTACIÓJOVE 2", Lat: 41.9732, Lon: 2.7948},
			},
		}},
	}
	catV1 := &gironaAppBusLineCatalog{
		LineNum: "9",
		AnadaStops: []gironaAppBusStop{
			{Codi: "15248", Name: "Espai Gironès (Salt)"},
			{Codi: "17030", Name: "Pavelló de Salt (Salt)"},
			{Codi: "15256", Name: "Av. P. Catalans - Pl. Mercat (Salt)"},
			{Codi: "16955", Name: "Pg. P. Catalans / Estació Jove (Salt)"},
		},
	}

	tbl1 := gironaResolveDirectionStops(gencatBusAgencyID, "L1800", "9", "1", "anada", prof, catV1, 1)
	if tbl1 == nil || len(tbl1.byIndex) != 4 {
		t.Fatalf("expected 4 resolved stops, got %+v", tbl1)
	}
	wantV1 := []string{"15248", "17030", "15256", "16955"}
	for i, w := range wantV1 {
		if tbl1.byIndex[i] != w {
			t.Errorf("tbl1[%d] = %q, want %q", i, tbl1.byIndex[i], w)
		}
	}

	// Second call with same catalog/profile pointers hits the cache.
	tbl1Cached := gironaResolveDirectionStops(gencatBusAgencyID, "L1800", "9", "1", "anada", prof, catV1, 1)
	if tbl1Cached != tbl1 {
		t.Error("expected second call to return cached gironaResolvedDirTable pointer")
	}

	// Updating catalog version / catalog pointer invalidates the cache.
	catV2 := &gironaAppBusLineCatalog{
		LineNum: "9",
		AnadaStops: []gironaAppBusStop{
			{Codi: "15248", Name: "Espai Gironès (Salt)"},
			{Codi: "17031", Name: "Pavelló de Salt Nou (Salt)"},
			{Codi: "15256", Name: "Av. P. Catalans - Pl. Mercat (Salt)"},
			{Codi: "16955", Name: "Pg. P. Catalans / Estació Jove (Salt)"},
		},
	}
	tbl2 := gironaResolveDirectionStops(gencatBusAgencyID, "L1800", "9", "1", "anada", prof, catV2, 2)
	if tbl2 == tbl1 || tbl2.byIndex[1] != "17031" {
		t.Errorf("expected cache invalidation on catalog update, got tbl2[1]=%q", tbl2.byIndex[1])
	}

	// Reloading rtCatalog for gironaAgencyID also invalidates the cache.
	rtCatalog.Store(gironaAgencyID, &rtCatalogOp{
		AgencyID: gironaAgencyID,
		Profiles: map[string]*rtLineProfile{
			"L1": {
				Code:       "L1",
				Directions: []rtLineDirection{{DirectionID: 0, Stops: []rtLineStop{{ID: "15248", Lat: 41.9674, Lon: 2.7809}}}},
			},
		},
	})
	tbl3 := gironaResolveDirectionStops(gencatBusAgencyID, "L1800", "9", "1", "anada", prof, catV2, 2)
	if tbl3 == tbl2 {
		t.Error("expected cache invalidation when rtCatalog for gironaAgencyID reloads")
	}
}
