package main

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func resetMovDelayReportCacheForTest(t *testing.T) {
	t.Helper()
	movDelayReportCacheMu.Lock()
	prev := movDelayReportCache
	movDelayReportCache = map[float64]movDelayReportCacheEnt{}
	movDelayReportCacheMu.Unlock()
	t.Cleanup(func() {
		movDelayReportCacheMu.Lock()
		movDelayReportCache = prev
		movDelayReportCacheMu.Unlock()
	})
}

func TestCachedMovDelayReportTTLAndKeys(t *testing.T) {
	resetMovDelayReportCacheForTest(t)

	now := time.Date(2026, 11, 25, 12, 0, 0, 0, madrid)
	tr := newMovDelayTracker("")
	tr.byKey[[3]int64{53, 7340, now.Add(-10 * time.Minute).Unix()}] = movDelayObs{
		LineID:     53,
		LineCode:   "C-10",
		StopID:     7340,
		SchedUnix:  now.Add(-10 * time.Minute).Unix(),
		ObservedAt: now.Add(-10 * time.Minute).Unix(),
		EtaSec:     120,
		DelaySec:   120,
		Source:     "moventis_sched",
	}
	st := &movStatic{
		Lines: map[int]movLine{53: {ID: 53, Code: "C-10", Name: "Mataró - BCN"}},
	}

	// First call populates cache for hours=24.
	got1, ok := cachedMovDelayReport(tr, 24, now, st).(*Obj)
	if !ok || got1 == nil {
		t.Fatalf("expected *Obj from cachedMovDelayReport, got %T", got1)
	}
	if got1.ObjAt("summary").Num("observations") != 1 {
		t.Fatalf("observations = %v, want 1", got1.ObjAt("summary").Num("observations"))
	}

	// Mutate tracker with a second observation (30h ago -> visible in 48h, not 24h)
	// and a third observation (5m ago -> visible in both).
	tr.mu.Lock()
	tr.byKey[[3]int64{53, 7340, now.Add(-5 * time.Minute).Unix()}] = movDelayObs{
		LineID:     53,
		LineCode:   "C-10",
		StopID:     7340,
		SchedUnix:  now.Add(-5 * time.Minute).Unix(),
		ObservedAt: now.Add(-5 * time.Minute).Unix(),
		EtaSec:     60,
		DelaySec:   240,
		Source:     "moventis_sched",
	}
	tr.byKey[[3]int64{53, 7340, now.Add(-30 * time.Hour).Unix()}] = movDelayObs{
		LineID:     53,
		LineCode:   "C-10",
		StopID:     7340,
		SchedUnix:  now.Add(-30 * time.Hour).Unix(),
		ObservedAt: now.Add(-30 * time.Hour).Unix(),
		EtaSec:     60,
		DelaySec:   300,
		Source:     "moventis_sched",
	}
	tr.mu.Unlock()

	// Within 60s TTL: must return cached report (still 1 observation, same pointer).
	hit, ok := cachedMovDelayReport(tr, 24, now.Add(59*time.Second), st).(*Obj)
	if !ok || hit != got1 {
		t.Fatalf("expected cache hit within 60s TTL")
	}
	if hit.ObjAt("summary").Num("observations") != 1 {
		t.Fatalf("cached observations = %v, want 1", hit.ObjAt("summary").Num("observations"))
	}

	// Separate hours key (48) must compute independently and include the 30h-old obs.
	got48, ok := cachedMovDelayReport(tr, 48, now.Add(59*time.Second), st).(*Obj)
	if !ok || got48 == nil || got48 == got1 {
		t.Fatalf("expected independent cache entry for hours=48")
	}
	if got48.ObjAt("summary").Num("observations") != 3 {
		t.Fatalf("hours=48 observations = %v, want 3", got48.ObjAt("summary").Num("observations"))
	}

	// At/after 60s TTL: hours=24 entry expires and recomputes (now 2 observations).
	expired, ok := cachedMovDelayReport(tr, 24, now.Add(60*time.Second), st).(*Obj)
	if !ok || expired == nil || expired == got1 {
		t.Fatalf("expected cache expiry at 60s for hours=24")
	}
	if expired.ObjAt("summary").Num("observations") != 2 {
		t.Fatalf("recomputed hours=24 observations = %v, want 2", expired.ObjAt("summary").Num("observations"))
	}

	// hours=48 entry cached at now+59s is still fresh at now+60s.
	hit48, ok := cachedMovDelayReport(tr, 48, now.Add(60*time.Second), st).(*Obj)
	if !ok || hit48 != got48 {
		t.Fatalf("expected hours=48 cache entry to remain cached independently")
	}
}

func TestCachedMovDelayReportSweepsExpiredEntries(t *testing.T) {
	resetMovDelayReportCacheForTest(t)

	now := time.Date(2026, 11, 25, 12, 0, 0, 0, madrid)
	tr := newMovDelayTracker("")
	st := &movStatic{}

	cachedMovDelayReport(tr, 12, now, st)
	cachedMovDelayReport(tr, 24, now.Add(10*time.Second), st)
	cachedMovDelayReport(tr, 48, now.Add(40*time.Second), st)

	// At now+60s, hours=12 is expired while hours=24 and hours=48 are still fresh.
	// Writing a new key (hours=168) must sweep expired hours=12 without removing fresh keys.
	cachedMovDelayReport(tr, 168, now.Add(movDelayReportCacheTTL), st)

	movDelayReportCacheMu.Lock()
	_, has12 := movDelayReportCache[12]
	_, has24 := movDelayReportCache[24]
	_, has48 := movDelayReportCache[48]
	_, has168 := movDelayReportCache[168]
	size := len(movDelayReportCache)
	movDelayReportCacheMu.Unlock()

	if has12 {
		t.Fatalf("expected expired hours=12 to be swept")
	}
	if !has24 || !has48 || !has168 || size != 3 {
		t.Fatalf("cache keys after first sweep: has24=%v has48=%v has168=%v size=%d, want all true and size=3", has24, has48, has168, size)
	}

	// At now+120s, all previous entries except the newly written hours=6 are expired and swept.
	cachedMovDelayReport(tr, 6, now.Add(2*movDelayReportCacheTTL), st)

	movDelayReportCacheMu.Lock()
	size = len(movDelayReportCache)
	_, has6 := movDelayReportCache[6]
	movDelayReportCacheMu.Unlock()

	if !has6 || size != 1 {
		t.Fatalf("expected only fresh hours=6 to remain after full expiry sweep, got has6=%v size=%d", has6, size)
	}
}

func TestCachedMovDelayReportEvictsOldestAboveCap(t *testing.T) {
	resetMovDelayReportCacheForTest(t)

	now := time.Date(2026, 11, 25, 12, 0, 0, 0, madrid)
	tr := newMovDelayTracker("")
	st := &movStatic{}

	// Fill cache to capacity with distinct timestamps: key 10 is oldest, key 80 is newest.
	for i := 1; i <= movDelayReportCacheMaxEntries; i++ {
		cachedMovDelayReport(tr, float64(i*10), now.Add(time.Duration(i)*time.Second), st)
	}

	// Inserting a 9th key must evict the oldest key (10).
	cachedMovDelayReport(tr, 90, now.Add(20*time.Second), st)

	movDelayReportCacheMu.Lock()
	if len(movDelayReportCache) != movDelayReportCacheMaxEntries {
		movDelayReportCacheMu.Unlock()
		t.Fatalf("cache size = %d, want %d", len(movDelayReportCache), movDelayReportCacheMaxEntries)
	}
	if _, has10 := movDelayReportCache[10]; has10 {
		movDelayReportCacheMu.Unlock()
		t.Fatalf("expected oldest key 10 to be evicted")
	}
	if _, has90 := movDelayReportCache[90]; !has90 {
		movDelayReportCacheMu.Unlock()
		t.Fatalf("expected newly inserted key 90 to be retained")
	}
	movDelayReportCacheMu.Unlock()

	// Non-monotonic now: inserting key 5 with an earlier timestamp than all existing entries
	// must never evict key 5 itself; it must evict the oldest other key (20).
	cachedMovDelayReport(tr, 5, now, st)

	movDelayReportCacheMu.Lock()
	_, has5 := movDelayReportCache[5]
	_, has20 := movDelayReportCache[20]
	size := len(movDelayReportCache)
	movDelayReportCacheMu.Unlock()

	if !has5 || has20 || size != movDelayReportCacheMaxEntries {
		t.Fatalf("non-monotonic write: has5=%v has20=%v size=%d, want has5=true has20=false size=%d", has5, has20, size, movDelayReportCacheMaxEntries)
	}

	// Deterministic tie-breaking: reset and fill with identical timestamps.
	resetMovDelayReportCacheForTest(t)
	keys := []float64{50, 10, 40, 20, 80, 30, 70, 60}
	for _, k := range keys {
		cachedMovDelayReport(tr, k, now, st)
	}
	// Inserting 90 at the same timestamp must evict the smallest tied key (10).
	cachedMovDelayReport(tr, 90, now, st)

	movDelayReportCacheMu.Lock()
	_, hasTied10 := movDelayReportCache[10]
	_, hasTied20 := movDelayReportCache[20]
	_, hasTied90 := movDelayReportCache[90]
	tiedSize := len(movDelayReportCache)
	movDelayReportCacheMu.Unlock()

	if hasTied10 || !hasTied20 || !hasTied90 || tiedSize != movDelayReportCacheMaxEntries {
		t.Fatalf("tie-break eviction: has10=%v has20=%v has90=%v size=%d, want has10=false has20=true has90=true size=%d", hasTied10, hasTied20, hasTied90, tiedSize, movDelayReportCacheMaxEntries)
	}
}

func TestCachedMovDelayReportBoundedAcross168HoursKeys(t *testing.T) {
	resetMovDelayReportCacheForTest(t)

	now := time.Date(2026, 11, 25, 12, 0, 0, 0, madrid)
	tr := newMovDelayTracker("")
	st := &movStatic{}

	for h := 1; h <= 168; h++ {
		cachedMovDelayReport(tr, float64(h), now, st)
		movDelayReportCacheMu.Lock()
		n := len(movDelayReportCache)
		movDelayReportCacheMu.Unlock()
		if n > movDelayReportCacheMaxEntries {
			t.Fatalf("after hours=%d, cache size = %d exceeds cap %d", h, n, movDelayReportCacheMaxEntries)
		}
	}

	movDelayReportCacheMu.Lock()
	finalSize := len(movDelayReportCache)
	for h := 168 - movDelayReportCacheMaxEntries + 1; h <= 168; h++ {
		if _, ok := movDelayReportCache[float64(h)]; !ok {
			movDelayReportCacheMu.Unlock()
			t.Fatalf("expected recent hours=%d to remain in cache", h)
		}
	}
	movDelayReportCacheMu.Unlock()

	if finalSize != movDelayReportCacheMaxEntries {
		t.Fatalf("final cache size = %d, want %d", finalSize, movDelayReportCacheMaxEntries)
	}
}

func TestHMoventisDisabledBackoffAndDelays(t *testing.T) {
	resetMovDelayReportCacheForTest(t)

	prevMov := movLive.Swap(nil)
	prevAmb := ambVehLive.Swap(nil)
	prevSag := sagalesLive.Swap(nil)
	prevGir := gironaFleetLive.Swap(nil)
	prevLle := lleidaFleetLive.Swap(nil)
	prevNap := movNapFleetLive.Swap(nil)
	prevReu := reusFleetLive.Swap(nil)
	t.Cleanup(func() {
		movLive.Store(prevMov)
		ambVehLive.Store(prevAmb)
		sagalesLive.Store(prevSag)
		gironaFleetLive.Store(prevGir)
		lleidaFleetLive.Store(prevLle)
		movNapFleetLive.Store(prevNap)
		reusFleetLive.Store(prevReu)
	})

	s := newTestServer(t, nil)

	// 1. Disabled feed with default includeVehicles=true.
	res1 := runHandlerReq(t, s, http.MethodGet, "/api/moventis", nil, s.hMoventis)
	if res1.status != http.StatusOK {
		t.Fatalf("disabled /api/moventis status = %d", res1.status)
	}
	var body1 map[string]any
	if err := json.Unmarshal(res1.body, &body1); err != nil {
		t.Fatalf("unmarshal disabled response: %v", err)
	}
	if body1["enabled"] != false {
		t.Fatalf("disabled enabled = %#v, want false", body1["enabled"])
	}
	if _, hasVC := body1["vehicleCount"]; hasVC {
		t.Fatalf("disabled default response should not set vehicleCount")
	}

	// 2. Disabled feed with includeVehicles=false sets vehicleCount=0 and vehicleCountsByLine={}.
	res2 := runHandlerReq(t, s, http.MethodGet, "/api/moventis?includeVehicles=false", nil, s.hMoventis)
	if res2.status != http.StatusOK {
		t.Fatalf("disabled summary status = %d", res2.status)
	}
	var body2 map[string]any
	if err := json.Unmarshal(res2.body, &body2); err != nil {
		t.Fatalf("unmarshal disabled summary response: %v", err)
	}
	if body2["enabled"] != false || body2["vehicleCount"] != float64(0) {
		t.Fatalf("disabled summary = %#v, want enabled=false vehicleCount=0", body2)
	}
	if byLine, ok := body2["vehicleCountsByLine"].(map[string]any); !ok || len(byLine) != 0 {
		t.Fatalf("disabled summary vehicleCountsByLine = %#v, want empty object", body2["vehicleCountsByLine"])
	}

	// 3. Enabled feed with active backoffSec, nil Static snapshot (covers movStaticAt(nil)
	// and snap.Static == nil break), and includeDelays dispatch to cachedMovDelayReport.
	now := time.Now()
	tr := newMovDelayTracker("")
	tr.byKey[[3]int64{53, 7340, now.Add(-5 * time.Minute).Unix()}] = movDelayObs{
		LineID:     53,
		LineCode:   "C-10",
		StopID:     7340,
		SchedUnix:  now.Add(-5 * time.Minute).Unix(),
		ObservedAt: now.Add(-5 * time.Minute).Unix(),
		EtaSec:     90,
		DelaySec:   180,
		Source:     "moventis_sched",
	}
	p := &movPoller{
		lineIDs: []int{53},
		delays:  tr,
		backoff: 2 * time.Minute,
		until:   now.Add(45 * time.Second),
		stats:   movStats{Requests: 7, LastOK: now.Add(-10 * time.Second)},
	}
	p.snap.Store(&movSnapshot{
		Static: nil,
		Lines:  []int{53},
	})
	movLive.Store(p)

	res3 := runHandlerReq(t, s, http.MethodGet, "/api/moventis?hours=24", nil, s.hMoventis)
	if res3.status != http.StatusOK {
		t.Fatalf("backoff/delays status = %d", res3.status)
	}
	var body3 map[string]any
	if err := json.Unmarshal(res3.body, &body3); err != nil {
		t.Fatalf("unmarshal backoff/delays response: %v", err)
	}
	statusObj, _ := body3["status"].(map[string]any)
	backoffSec, _ := statusObj["backoffSec"].(float64)
	if backoffSec <= 0 {
		t.Fatalf("status.backoffSec = %v, want > 0", backoffSec)
	}
	if statusObj["staticAt"] != nil {
		t.Fatalf("status.staticAt = %#v, want nil when Static is nil", statusObj["staticAt"])
	}
	delaysObj, ok := body3["delays"].(map[string]any)
	if !ok || delaysObj == nil {
		t.Fatalf("expected delays payload from cachedMovDelayReport, got %#v", body3["delays"])
	}
	sumObj, _ := delaysObj["summary"].(map[string]any)
	if sumObj["observations"] != float64(1) {
		t.Fatalf("delays.summary.observations = %#v, want 1", sumObj["observations"])
	}

	// 4. includeDelays=false omits delays payload (returns null).
	res4 := runHandlerReq(t, s, http.MethodGet, "/api/moventis?hours=24&includeDelays=false", nil, s.hMoventis)
	if res4.status != http.StatusOK {
		t.Fatalf("includeDelays=false status = %d", res4.status)
	}
	var body4 map[string]any
	if err := json.Unmarshal(res4.body, &body4); err != nil {
		t.Fatalf("unmarshal includeDelays=false response: %v", err)
	}
	if body4["delays"] != nil {
		t.Fatalf("expected nil delays when includeDelays=false, got %#v", body4["delays"])
	}
}

func TestRoutesForNormLineAndCountSnapshotVehicles(t *testing.T) {
	// routesForNormLine: nil receiver, nil Static, empty want, empty Lines.
	var nilSnap *movSnapshot
	if got := nilSnap.routesForNormLine("c10"); got != nil {
		t.Fatalf("nil receiver returned %v, want nil", got)
	}
	if got := (&movSnapshot{}).routesForNormLine("c10"); got != nil {
		t.Fatalf("nil Static returned %v, want nil", got)
	}
	emptyLinesSnap := &movSnapshot{Static: &movStatic{}}
	if got := emptyLinesSnap.routesForNormLine(""); got != nil {
		t.Fatalf("empty want returned %v, want nil", got)
	}
	if got := emptyLinesSnap.routesForNormLine("c10"); got != nil {
		t.Fatalf("empty Lines returned %v, want nil", got)
	}

	// routesForNormLine: skips empty code and empty routes, merges normalized codes in Lines order.
	snap := &movSnapshot{
		Lines: []int{10, 20, 30, 40},
		Static: &movStatic{
			Lines: map[int]movLine{
				10: {ID: 10, Code: ""},     // empty code -> skipped
				20: {ID: 20, Code: "C-10"}, // no routes -> skipped
				30: {ID: 30, Code: "C-10"}, // matches "c10"
				40: {ID: 40, Code: "c10"},  // also matches "c10"
			},
			Routes: map[int][]movRoute{
				30: {{LineID: 30, Trayecto: 1}},
				40: {{LineID: 40, Trayecto: 2}},
			},
		},
	}
	gotRoutes := snap.routesForNormLine("c10")
	if len(gotRoutes) != 2 || gotRoutes[0].LineID != 30 || gotRoutes[1].LineID != 40 {
		t.Fatalf("routesForNormLine(c10) = %+v, want LineIDs [30, 40]", gotRoutes)
	}
	// Second call hits sync.Once cached index.
	gotRoutes2 := snap.routesForNormLine("c10")
	if len(gotRoutes2) != 2 {
		t.Fatalf("cached routesForNormLine(c10) len = %d, want 2", len(gotRoutes2))
	}

	// countSnapshotVehicles: empty slice.
	if c := countSnapshotVehicles(nil, nil); c != (feedVehicleCounts{}) {
		t.Fatalf("empty slice counts = %+v, want zero", c)
	}

	// countSnapshotVehicles: nil element, live GPS, estimated, and bbox filtering.
	vehicles := []*Obj{
		nil,
		O("lat", 41.54, "lon", 2.44, "isRealTime", true, "isEstimated", false), // live GPS inside box
		O("lat", 41.55, "lon", 2.45, "isRealTime", false, "isEstimated", true), // estimated inside box
		O("lat", 41.56, "lon", 2.46, "isRealTime", true, "isEstimated", true),  // estimated inside box
		O("lat", 42.10, "lon", 3.10, "isRealTime", true, "isEstimated", false), // live GPS outside box
	}
	noBox := countSnapshotVehicles(vehicles, nil)
	if noBox.Total != 5 || noBox.LiveGps != 2 || noBox.Estimated != 2 {
		t.Fatalf("countSnapshotVehicles(noBox) = %+v, want {Total:5 LiveGps:2 Estimated:2}", noBox)
	}
	box := &trainBox{minLat: 41.50, minLon: 2.40, maxLat: 41.60, maxLon: 2.50}
	inBox := countSnapshotVehicles(vehicles, box)
	if inBox.Total != 3 || inBox.LiveGps != 1 || inBox.Estimated != 2 {
		t.Fatalf("countSnapshotVehicles(inBox) = %+v, want {Total:3 LiveGps:1 Estimated:2}", inBox)
	}
}

func TestMovEstimateGuardsAndEdgeCases(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, madrid)

	// movEstimateWalk with nil static must be a no-op.
	called := false
	movEstimateWalk(nil, []int{53}, nil, now, func(*movEstCandidate) { called = true })
	if called {
		t.Fatalf("movEstimateWalk(nil) invoked callback")
	}

	// movRoutePoints skips predictions whose ETAs have all passed beyond movPassedTolSec.
	rt := movRoute{
		LineID:   53,
		Trayecto: 1,
		Stops: []movStop{
			{ID: 1, Name: "Start", Lat: 41.54, Lon: 2.44, Km: 0},
			{ID: 2, Name: "End", Lat: 41.55, Lon: 2.45, Km: 2},
		},
	}
	preds := map[[3]int]movPrediction{
		{53, 1, 1}: {LineID: 53, Trayecto: 1, StopID: 1, EtaSec: []float64{10}, At: now.Add(-120 * time.Second)},
	}
	if pts := movRoutePoints(rt, preds, now); len(pts) != 0 {
		t.Fatalf("expected 0 points when ETA passed beyond tolerance, got %+v", pts)
	}

	// movAt with 0 stops and 1 stop.
	if lat, lon, bearing := movAt(movRoute{}, 0); lat != 0 || lon != 0 || bearing != 0 {
		t.Fatalf("movAt(empty) = (%v,%v,%v), want (0,0,0)", lat, lon, bearing)
	}
	singleStop := movRoute{Stops: []movStop{{ID: 1, Lat: 41.54, Lon: 2.44, Km: 0}}}
	if lat, lon, bearing := movAt(singleStop, 0); lat != 41.54 || lon != 2.44 || bearing != 0 {
		t.Fatalf("movAt(single) = (%v,%v,%v), want (41.54,2.44,0)", lat, lon, bearing)
	}

	// movVehicleJSON at first stop clamps fromSeq to 1.
	pt := &movPoint{stop: rt.Stops[0], t: 30, age: 5}
	obj := movVehicleJSON(nil, movLine{ID: 53, Code: "C-10"}, rt, pt, 0, now)
	if obj.Num("fromSeq") != 1 {
		t.Fatalf("fromSeq at first stop = %v, want 1", obj.Num("fromSeq"))
	}
}

func TestHMoventisPositionsEstimated(t *testing.T) {
	resetMovDelayReportCacheForTest(t)

	prevMov := movLive.Swap(nil)
	prevAmb := ambVehLive.Swap(nil)
	prevSag := sagalesLive.Swap(nil)
	prevGir := gironaFleetLive.Swap(nil)
	prevLle := lleidaFleetLive.Swap(nil)
	prevNap := movNapFleetLive.Swap(nil)
	prevReu := reusFleetLive.Swap(nil)
	t.Cleanup(func() {
		movLive.Store(prevMov)
		ambVehLive.Store(prevAmb)
		sagalesLive.Store(prevSag)
		gironaFleetLive.Store(prevGir)
		lleidaFleetLive.Store(prevLle)
		movNapFleetLive.Store(prevNap)
		reusFleetLive.Store(prevReu)
	})

	now := time.Now()
	st := &movStatic{
		Lines: map[int]movLine{53: {ID: 53, Code: "C-10", Name: "Mataró - Barcelona"}},
		Routes: map[int][]movRoute{
			53: {
				{
					LineID: 53, Trayecto: 1, Dest: "Barcelona",
					Stops: []movStop{
						{ID: 1001, Name: "Mataró", Lat: 41.536, Lon: 2.441, Km: 0},
						{ID: 1002, Name: "Vilassar", Lat: 41.505, Lon: 2.398, Km: 5.0},
						{ID: 1003, Name: "Barcelona", Lat: 41.423, Lon: 2.206, Km: 25.0},
					},
				},
			},
		},
	}

	p := &movPoller{lineIDs: []int{53}}
	movLive.Store(p)
	s := newTestServer(t, nil)

	fetchPositionsEstimated := func(path string) (bool, map[string]any) {
		t.Helper()
		res := runHandlerReq(t, s, http.MethodGet, path, nil, s.hMoventis)
		if res.status != http.StatusOK {
			t.Fatalf("%s status = %d", path, res.status)
		}
		var body map[string]any
		if err := json.Unmarshal(res.body, &body); err != nil {
			t.Fatalf("unmarshal %s: %v", path, err)
		}
		v, ok := body["positionsEstimated"].(bool)
		if !ok {
			t.Fatalf("%s missing bool positionsEstimated: %#v", path, body["positionsEstimated"])
		}
		return v, body
	}

	// 1. Zero vehicles -> positionsEstimated=true for both includeVehicles=true and false.
	p.snap.Store(&movSnapshot{Static: st, Lines: []int{53}, Preds: map[[3]int]movPrediction{}})
	if got, _ := fetchPositionsEstimated("/api/moventis?includeDelays=false"); !got {
		t.Fatalf("zero vehicles includeVehicles=true: positionsEstimated = false, want true")
	}
	if got, _ := fetchPositionsEstimated("/api/moventis?includeVehicles=false&includeDelays=false"); !got {
		t.Fatalf("zero vehicles includeVehicles=false: positionsEstimated = false, want true")
	}

	// 2. Prediction-derived estimated bus only -> positionsEstimated=true for both modes.
	p.snap.Store(&movSnapshot{
		Static: st,
		Lines:  []int{53},
		Preds: map[[3]int]movPrediction{
			{53, 1, 1002}: {LineID: 53, Trayecto: 1, StopID: 1002, EtaSec: []float64{300}, At: now},
		},
	})
	if got, body := fetchPositionsEstimated("/api/moventis?includeDelays=false"); !got {
		t.Fatalf("estimated-only includeVehicles=true: positionsEstimated = false, want true (body=%v)", body)
	}
	if got, body := fetchPositionsEstimated("/api/moventis?includeVehicles=false&includeDelays=false"); !got {
		t.Fatalf("estimated-only includeVehicles=false: positionsEstimated = false, want true (body=%v)", body)
	}

	// 3. Measured AMB GPS bus present -> positionsEstimated=false for both includeVehicles=true and false.
	ap := &ambVehPoller{}
	ap.snap.Store(&ambVehSnapshot{
		At: now,
		ByLine: map[string][]ambVeh{
			"c10": {{Line: "C-10", Dir: 1, Lat: 41.505, Lon: 2.398, VehID: "1306", SpeedKmh: 30, ObservedAt: now}},
		},
	})
	ambVehLive.Store(ap)

	if got, body := fetchPositionsEstimated("/api/moventis?includeDelays=false"); got {
		t.Fatalf("measured GPS includeVehicles=true: positionsEstimated = true, want false (vehicles=%v)", body["vehicles"])
	}
	if got, body := fetchPositionsEstimated("/api/moventis?includeVehicles=false&includeDelays=false"); got {
		t.Fatalf("measured GPS includeVehicles=false: positionsEstimated = true, want false (body=%v)", body)
	}

	// 4. Measured AMB GPS bus outside bbox -> positionsEstimated=true for both modes.
	if got, _ := fetchPositionsEstimated("/api/moventis?bbox=40.0,0.0,40.5,0.5&includeDelays=false"); !got {
		t.Fatalf("outside bbox includeVehicles=true: positionsEstimated = false, want true")
	}
	if got, _ := fetchPositionsEstimated("/api/moventis?includeVehicles=false&bbox=40.0,0.0,40.5,0.5&includeDelays=false"); !got {
		t.Fatalf("outside bbox includeVehicles=false: positionsEstimated = false, want true")
	}
}
