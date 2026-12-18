package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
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
