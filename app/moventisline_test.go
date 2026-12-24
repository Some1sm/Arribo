package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"
)

func TestMovLateLiveSuppressesClaimedScheduledSlot(t *testing.T) {
	routes := []movRoute{
		{LineID: 53, Trayecto: 1, Dest: "BCN"},
		{LineID: 53, Trayecto: 2, Dest: "MATARÓ"},
	}
	now := time.Date(2026, 11, 25, 16, 27, 0, 0, madrid)
	// Reproduce exact Metro Gorg case:
	// Scheduled departures: 16:55 and 17:40; live bus running +9 min late at 17:04 (37 min away).
	// Put Sched BEFORE EtaSec to verify two-pass order independence.
	etas := []movStopETA{
		{LineID: 53, Dest: "(C10) BCN - MATARÓ (PER LA NII)", Sched: []string{"16:55", "17:40"}},
		{LineID: 53, Dest: "Mataró", EtaSec: []float64{37 * 60}},
	}
	deps, claimed := movBuildLiveAndSchedDeps(nil, 53, 999999, routes, etas, 0, now)
	if len(deps) != 2 {
		t.Fatalf("expected 2 departures (17:04 live + 17:40 sched, 16:55 suppressed), got %d: %s", len(deps), toJSON(deps))
	}
	live := deps[0].(*Obj)
	if !truthy(live.Get("isRealTime")) || jsString(live.Get("departureTime")) != "17:04" || jsString(live.Get("scheduledTime")) != "16:55" {
		t.Fatalf("unexpected live dep: %s", toJSON(live))
	}
	if live.Num("delayMins") != 9 {
		t.Fatalf("expected delayMins=9, got %v", live.Get("delayMins"))
	}
	sched := deps[1].(*Obj)
	if truthy(sched.Get("isRealTime")) || jsString(sched.Get("departureTime")) != "17:40" {
		t.Fatalf("unexpected sched dep: %s", toJSON(sched))
	}
	if jsString(sched.Get("destination")) != "Mataró" || jsString(sched.Get("direction")) != "1" {
		t.Fatalf("expected cleaned destination Mataró / dir 1, got dest=%v dir=%v", sched.Get("destination"), sched.Get("direction"))
	}
	// Verify 16:55 is claimed in dir 1 (so Step 3 won't re-add it), while dir 0 is unaffected.
	slot1655 := time.Date(2026, 11, 25, 16, 55, 0, 0, madrid)
	if !movTimeClaimed("1", slot1655, claimed) {
		t.Fatalf("expected 16:55 slot to be claimed in dir 1")
	}
	if movTimeClaimed("0", slot1655, claimed) {
		t.Fatalf("unexpected claim of 16:55 slot in opposite dir 0")
	}
}

func TestMovDirectionFilterAndSharedTerminus(t *testing.T) {
	// Metro La Pau (19946) is the last drop-off stop of dir 0 (BCN) and first
	// boarding stop of dir 1 (Mataró), matching the official C-10 timetable
	// (45-min headway per direction).
	routes := []movRoute{
		{LineID: 53, Trayecto: 1, Dest: "BCN", Stops: []movStop{{ID: 7340, Name: "Hospital"}, {ID: 19946, Name: "Metro La Pau"}}},
		{LineID: 53, Trayecto: 2, Dest: "MATARÓ", Stops: []movStop{{ID: 19946, Name: "Metro La Pau"}, {ID: 7340, Name: "Hospital"}}},
	}
	now := time.Date(2026, 11, 25, 16, 37, 0, 0, madrid)
	etas := []movStopETA{
		{LineID: 53, Dest: "(C10) MATARÓ - BCN (PER LA NII)", Sched: []string{"16:35", "17:20", "18:05"}},
		{LineID: 53, Dest: "(C10) BCN - MATARÓ (PER LA NII)", Sched: []string{"16:45", "17:30", "18:15"}},
		{LineID: 53, Dest: "Mataró", EtaSec: []float64{15 * 60}}, // 16:52 (+7 min for 16:45)
	}
	allDeps, _ := movBuildLiveAndSchedDeps(nil, 53, 19946, routes, etas, 0, now)

	// Explicit direction=1 (Cap a Mataró): only the 3 Mataró-bound departures (45 min apart).
	dir1 := movFilterDepsByDir(allDeps, "1", routes, 19946)
	if len(dir1) != 3 {
		t.Fatalf("direction=1: want 3 Mataró departures, got %d: %s", len(dir1), toJSON(dir1))
	}
	for _, raw := range dir1 {
		if jsString(raw.(*Obj).Get("direction")) != "1" {
			t.Fatalf("direction=1 leaked non-dir1 row: %s", toJSON(raw))
		}
	}

	// direction=both at shared terminus 19946: drops terminating dir 0 arrivals, keeps boardable dir 1 departures.
	both := movFilterDepsByDir(allDeps, "both", routes, 19946)
	if len(both) != 3 {
		t.Fatalf("direction=both at shared terminus: want 3 boardable departures, got %d: %s", len(both), toJSON(both))
	}

	// Explicit direction=0 (Cap a Barcelona): shows the 3 Barcelona-bound arrivals.
	dir0 := movFilterDepsByDir(allDeps, "0", routes, 19946)
	if len(dir0) != 3 {
		t.Fatalf("direction=0: want 3 Barcelona arrivals, got %d: %s", len(dir0), toJSON(dir0))
	}
}

func TestMovLateBusPastScheduledTimeInfersPriorSlot(t *testing.T) {
	// Stop 14351 (Montgat Nord) at 16:46: live bus predicted at 16:48 (2 min away),
	// while moventis.es has already dropped 16:28 from Sched and only returns 17:13 and 17:58.
	routes := []movRoute{
		{LineID: 53, Trayecto: 1, Dest: "BCN"},
		{LineID: 53, Trayecto: 2, Dest: "MATARÓ"},
	}
	now := time.Date(2026, 11, 25, 16, 46, 0, 0, madrid)
	etas := []movStopETA{
		{LineID: 53, Dest: "Mataró", EtaSec: []float64{2 * 60}},
		{LineID: 53, Dest: "(C10) BCN - MATARÓ (PER LA NII)", Sched: []string{"17:13", "17:58"}},
	}
	deps, _ := movBuildLiveAndSchedDeps(nil, 53, 999999, routes, etas, 0, now)
	if len(deps) != 3 {
		t.Fatalf("expected 3 departures (16:48 live + 17:13 + 17:58), got %d: %s", len(deps), toJSON(deps))
	}
	live := deps[0].(*Obj)
	if live.Get("scheduledTime") != nil || jsString(live.Get("delaySource")) != "inferred" || live.Num("delayMins") != 20 || jsString(live.Get("delayStatus")) != "delayed" {
		t.Fatalf("expected +20 min against an inferred 16:28, without calling it official, got: %s", toJSON(live))
	}
	if jsString(deps[1].(*Obj).Get("departureTime")) != "17:13" || jsString(deps[2].(*Obj).Get("departureTime")) != "17:58" {
		t.Fatalf("expected 17:13 and 17:58 theoretical slots, got: %s", toJSON(deps[1:]))
	}

	// Non-late bus (17:12 for 17:13 slot) matches 17:13 directly (-1 min) and does NOT infer 16:28.
	etasOnTime := []movStopETA{
		{LineID: 53, Dest: "Mataró", EtaSec: []float64{26 * 60}},
		{LineID: 53, Dest: "(C10) BCN - MATARÓ (PER LA NII)", Sched: []string{"17:13", "17:58"}},
	}
	onTimeDeps, _ := movBuildLiveAndSchedDeps(nil, 53, 999999, routes, etasOnTime, 0, now)
	if len(onTimeDeps) != 2 {
		t.Fatalf("expected 2 departures (17:12 live claiming 17:13, plus 17:58), got %d: %s", len(onTimeDeps), toJSON(onTimeDeps))
	}
	onTimeLive := onTimeDeps[0].(*Obj)
	if jsString(onTimeLive.Get("scheduledTime")) != "17:13" || onTimeLive.Num("delayMins") != -1 {
		t.Fatalf("expected direct 17:13 (-1 min) match, got: %s", toJSON(onTimeLive))
	}
}

func TestMovPropagateUpstreamDelay(t *testing.T) {
	routes := []movRoute{
		{LineID: 53, Trayecto: 2, Dest: "MATARÓ", Stops: []movStop{
			{ID: 7192, Name: "Francesc Macià/Maria Cristina", Km: 10.5},
			{ID: 7193, Name: "Francesc Layret/Sant Miquel", Km: 11.2},
			{ID: 7196, Name: "Ctra Mataró-Ptge Cussó", Km: 13.0},
		}},
	}
	now := time.Date(2026, 11, 25, 18, 52, 0, 0, madrid)
	dir := t.TempDir()
	sched := newMovSchedStore(dir)
	// Stop 7192 has official schedule 19:14 and 19:59.
	sched.record(7192, []movStopETA{
		{LineID: 53, Dest: "(C10) BCN - MATARÓ (PER LA NII)", Sched: []string{"19:14", "19:59"}},
	}, now)
	p := &movPoller{sched: sched}

	// Live bus at Stop 7192 is 40 min away (19:32 -> +18 min late).
	preds := map[[3]int]movPrediction{
		{53, 2, 7192}: {LineID: 53, Trayecto: 2, StopID: 7192, EtaSec: []float64{40 * 60}, At: now},
	}

	// Stop 7193 (next stop, beyond Moventis's ~40m real-time horizon) only has theoretical 19:16 and 20:01.
	t1916 := time.Date(2026, 11, 25, 19, 16, 0, 0, madrid)
	t2001 := time.Date(2026, 11, 25, 20, 1, 0, 0, madrid)
	deps := []any{
		movTheoDep("Mataró", "0", t1916, now),
		movTheoDep("Mataró", "0", t2001, now),
	}
	movPropagateUpstreamDelay(p, preds, 53, 7193, routes, deps, now)

	first := deps[0].(*Obj)
	if !truthy(first.Get("isEstimated")) || truthy(first.Get("isRealTime")) || truthy(first.Get("isTheoretical")) {
		t.Fatalf("expected first dep to be estimated (not live, not theoretical): %s", toJSON(first))
	}
	if jsString(first.Get("departureTime")) != "19:34" || jsString(first.Get("scheduledTime")) != "19:16" {
		t.Fatalf("expected 19:34 (sched 19:16), got dep=%v sched=%v", first.Get("departureTime"), first.Get("scheduledTime"))
	}
	if first.Num("delayMins") != 18 || jsString(first.Get("delaySource")) != "upstream_propagated" {
		t.Fatalf("expected delayMins=18 upstream_propagated, got %s", toJSON(first))
	}
	// Second departure (20:01) belongs to the next trip and must remain theoretical.
	second := deps[1].(*Obj)
	if !truthy(second.Get("isTheoretical")) || jsString(second.Get("departureTime")) != "20:01" {
		t.Fatalf("expected second dep 20:01 to stay theoretical, got %s", toJSON(second))
	}

	// Stop 7196 further downstream (19:21) also receives +18 min -> 19:39.
	t1921 := time.Date(2026, 11, 25, 19, 21, 0, 0, madrid)
	deps7196 := []any{movTheoDep("Mataró", "0", t1921, now)}
	movPropagateUpstreamDelay(p, preds, 53, 7196, routes, deps7196, now)
	d7196 := deps7196[0].(*Obj)
	if !truthy(d7196.Get("isEstimated")) || jsString(d7196.Get("departureTime")) != "19:39" || d7196.Num("delayMins") != 18 {
		t.Fatalf("stop 7196 expected 19:39 (+18 min estimated), got %s", toJSON(d7196))
	}
}

func TestMovArrivingNowInfersDelayFromCachedSchedule(t *testing.T) {
	// Reproduces C-10 stop 7205 at 08:38: two live buses (08:38 "Ahora" and 09:14),
	// live Sched only lists 09:51 (1 entry), while rolling cache p.sched also knows 09:06.
	// Combining extraSched + p.sched infers 08:21 (+17 min) for the 08:38 bus.
	routes := []movRoute{
		{LineID: 53, Trayecto: 1, Dest: "BCN"},
		{LineID: 53, Trayecto: 2, Dest: "MATARÓ"},
	}
	now := time.Date(2026, 11, 26, 8, 38, 0, 0, madrid)
	sched := newMovSchedStore(t.TempDir())
	sched.record(999998, []movStopETA{
		{LineID: 53, Dest: "(C10) BCN - MATARÓ (PER LA NII)", Sched: []string{"09:06", "09:51"}},
	}, now.Add(-15*time.Minute))
	p := &movPoller{sched: sched}

	etas := []movStopETA{
		{LineID: 53, Dest: "Mataró", EtaSec: []float64{0, 36 * 60}},
		{LineID: 53, Dest: "(C10) BCN - MATARÓ (PER LA NII)", Sched: []string{"09:51"}},
	}
	deps, _ := movBuildLiveAndSchedDeps(p, 53, 999998, routes, etas, 0, now)
	if len(deps) != 3 {
		t.Fatalf("expected 3 departures (08:38 live, 09:14 live, 09:51 sched), got %d: %s", len(deps), toJSON(deps))
	}
	first := deps[0].(*Obj)
	if first.Num("minutesAway") != 0 || first.Get("scheduledTime") != nil || jsString(first.Get("delaySource")) != "inferred" || first.Num("delayMins") != 17 || jsString(first.Get("delayStatus")) != "delayed" {
		t.Fatalf("arriving-now bus expected +17 min against an inferred 08:21, got: %s", toJSON(first))
	}
	second := deps[1].(*Obj)
	if jsString(second.Get("scheduledTime")) != "09:06" || second.Num("delayMins") != 8 || jsString(second.Get("delayStatus")) != "delayed" {
		t.Fatalf("second bus expected sched 09:06 (+8 min delayed), got: %s", toJSON(second))
	}
}

func TestMovPropagateDoesNotGraftOntoNextTripWhenBusAlreadyLiveDownstream(t *testing.T) {
	routes := []movRoute{
		{LineID: 53, Trayecto: 1, Dest: "BCN", Stops: []movStop{
			{ID: 7340, Name: "Hospital", Km: 0},
			{ID: 7001, Name: "Camí Ral", Km: 10.0},
		}},
	}
	now := time.Date(2026, 12, 7, 19, 0, 0, 0, madrid)
	sched := newMovSchedStore(t.TempDir())
	// Origin 7340 scheduled 18:30; downstream 7001 scheduled 18:55 and next trip 19:40.
	sched.record(7340, []movStopETA{
		{LineID: 53, Dest: "(C10) MATARÓ - BCN (PER LA NII)", Sched: []string{"18:30", "19:15"}},
	}, now)
	p := &movPoller{sched: sched}
	// Upstream bus at 7340 is 15 min late (expected 18:45), observed 2m ago (fresh).
	preds := map[[3]int]movPrediction{
		{53, 1, 7340}: {LineID: 53, Trayecto: 1, StopID: 7340, EtaSec: []float64{0}, At: now.Add(-2 * time.Minute)},
	}
	// At downstream 7001, the 18:55 trip IS ALREADY LIVE (isRealTime: true), while 19:40 is theoretical.
	t1855 := time.Date(2026, 12, 7, 18, 55, 0, 0, madrid)
	t1910 := time.Date(2026, 12, 7, 19, 10, 0, 0, madrid)
	t1940 := time.Date(2026, 12, 7, 19, 40, 0, 0, madrid)
	liveDep := O(
		"direction", "0",
		"isRealTime", true,
		"isTheoretical", false,
		"aimedIso", isoString(t1855.UnixMilli()),
		"expectedIso", isoString(t1910.UnixMilli()),
	)
	nextTheo := movTheoDep("Barcelona", "0", t1940, now)
	deps := []any{liveDep, nextTheo}
	movPropagateUpstreamDelay(p, preds, 53, 7001, routes, deps, now)
	if !truthy(nextTheo.Get("isTheoretical")) || jsString(nextTheo.Get("departureTime")) != "19:40" {
		t.Fatalf("expected next trip 19:40 to stay theoretical (not grafted from 18:30 bus), got %s", toJSON(nextTheo))
	}
}

func TestMovBuildLiveAndSchedDepsDedupesDuplicateTrayectoAndLateSlot(t *testing.T) {
	routes := []movRoute{
		{LineID: 53, Trayecto: 2, Dest: "MATARÓ"},
	}
	now := time.Date(2026, 12, 12, 16, 55, 0, 0, madrid)
	// Same bus reported under both short and long trayectos keys in one response,
	// running +39 min late for 16:55 (predicted at 17:34). Must emit 1 live row
	// and suppress 16:55 theoretical duplicate.
	etas := []movStopETA{
		{LineID: 53, Dest: "Mataró", EtaSec: []float64{39 * 60}},
		{LineID: 53, Dest: "(C10) BCN - MATARÓ (PER LA NII)", EtaSec: []float64{39*60 + 30}, Sched: []string{"16:55", "17:40"}},
	}
	deps, _ := movBuildLiveAndSchedDeps(nil, 53, 999999, routes, etas, 0, now)
	if len(deps) != 2 {
		t.Fatalf("expected 2 departures (1 live 17:34 + 1 theo 17:40), got %d: %s", len(deps), toJSON(deps))
	}
	if jsString(deps[0].(*Obj).Get("scheduledTime")) != "16:55" || deps[0].(*Obj).Num("delayMins") != 39 {
		t.Fatalf("expected +39 min delay matched to 16:55, got %s", toJSON(deps[0]))
	}
}

func TestMovAmbGpsStopDepsSuppressesSameScheduledTripEvenOver3MinGap(t *testing.T) {
	routes := []movRoute{
		{LineID: 53, Trayecto: 1, Dest: "BCN", Stops: []movStop{
			{ID: 7340, Name: "Hospital", Lat: 41.555, Lon: 2.428, Km: 0},
			{ID: 7001, Name: "Camí Ral", Lat: 41.490, Lon: 2.360, Km: 10.0},
		}},
	}
	now := time.Date(2026, 12, 12, 17, 0, 0, 0, madrid)
	sched := newMovSchedStore(t.TempDir())
	sched.record(7001, []movStopETA{
		{LineID: 53, Dest: "(C10) MATARÓ - BCN (PER LA NII)", Sched: []string{"17:15", "18:00"}},
	}, now)
	p := &movPoller{sched: sched}

	// Moventis already predicted a live bus arriving at 17:20 (+5 min vs 17:15).
	etas := []movStopETA{
		{LineID: 53, Dest: "BCN", EtaSec: []float64{20 * 60}, Sched: []string{"17:15", "18:00"}},
	}
	_, claimed := movBuildLiveAndSchedDeps(p, 53, 7001, routes, etas, 0, now)

	// AMB GPS places that same bus near km 0.5 at 22 km/h -> ~26 min out (17:26, +11 min vs 17:15),
	// which is >3 min apart from 17:20, yet still matches the same 17:15 scheduled slot!
	ap := &ambVehPoller{}
	lat, lon, _ := movAt(routes[0], 0.5)
	ap.snap.Store(&ambVehSnapshot{At: now, ByLine: map[string][]ambVeh{
		"c10": {{Line: "C-10", Dir: 1, Lat: lat, Lon: lon, VehID: "1109", ObservedAt: now, SpeedKmh: 22}},
	}})
	ambVehLive.Store(ap)
	t.Cleanup(func() { ambVehLive.Store(nil) })

	ambDeps, _ := movAmbGpsStopDeps(p, 53, "C-10", 7001, routes, nil, claimed, now)
	if len(ambDeps) != 0 {
		t.Fatalf("expected AMB estimate matching already-claimed 17:15 slot to be suppressed, got %s", toJSON(ambDeps))
	}
}

func resetMovOnDemandCache(t *testing.T) {
	t.Helper()
	movOnDemandMu.Lock()
	prev := movOnDemandCache
	movOnDemandCache = map[int]movOnDemandEntry{}
	movOnDemandMu.Unlock()
	t.Cleanup(func() {
		movOnDemandMu.Lock()
		movOnDemandCache = prev
		movOnDemandMu.Unlock()
	})
}

func TestMovFetchStopLiveCacheThrottleAndEviction(t *testing.T) {
	resetMovOnDemandCache(t)

	// Nil poller or nil context returns false without hitting HTTP.
	if etas, at, ok := movFetchStopLive(context.Background(), nil, nil, 53, 7201, time.Now()); ok || etas != nil || !at.IsZero() {
		t.Fatalf("nil poller: got ok=%v etas=%v at=%v", ok, etas, at)
	}
	p := &movPoller{
		lineIDs: []int{53},
		preds:   map[[3]int]movPrediction{},
		obs:     map[int]movStopObs{},
		minGap:  movMinGap,
	}
	if _, _, ok := movFetchStopLive(nil, p, nil, 53, 7201, time.Now()); ok {
		t.Fatalf("nil context should return ok=false")
	}

	// Fresh HTTP 200 fetch caches result, records into poller, and serves 30s cache hit.
	calls := 0
	swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		return movResp(http.StatusOK, movTestTwoBuses, nil), nil
	}))
	s := &movStatic{
		Lines: map[int]movLine{53: {ID: 53, Code: "C-10"}},
		Routes: map[int][]movRoute{
			53: {{LineID: 53, Trayecto: 2, Dest: "MATARÓ", Stops: []movStop{{ID: 7201, Name: "Stop A", Km: 1}}}},
		},
	}
	now := time.Now()
	etas, fetchedAt, ok := movFetchStopLive(context.Background(), p, s, 53, 7201, now)
	if !ok || len(etas) != 1 || fetchedAt.IsZero() || calls != 1 {
		t.Fatalf("fresh fetch: ok=%v len=%d calls=%d", ok, len(etas), calls)
	}
	if p.okStreak != 1 {
		t.Fatalf("expected p.ok() to increment okStreak to 1, got %d", p.okStreak)
	}
	if _, recorded := p.preds[[3]int{53, 2, 7201}]; !recorded {
		t.Fatalf("expected p.record to populate p.preds for stop 7201")
	}

	// Mutate returned slice and verify 30s cache hit returns an unmodified clone without HTTP call.
	etas[0].EtaSec[0] = -999
	etas2, fetchedAt2, ok := movFetchStopLive(context.Background(), p, s, 53, 7201, now)
	if !ok || calls != 1 || !fetchedAt2.Equal(fetchedAt) || etas2[0].EtaSec[0] < 0 {
		t.Fatalf("cache hit: ok=%v calls=%d eta=%v", ok, calls, etas2)
	}

	// Placeholder response escalates throttle via p.throttled().
	swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		return movResp(http.StatusOK, movTestPlaceholder, nil), nil
	}))
	p.interactiveUntil = time.Time{}
	if _, _, ok := movFetchStopLive(context.Background(), p, s, 53, 7202, now); ok {
		t.Fatalf("placeholder should return ok=false")
	}
	if p.stats.Throttled != 1 || p.backoff != movBackoffMin || time.Now().After(p.throttledUntil) {
		t.Fatalf("placeholder did not escalate throttle: throttled=%d backoff=%v throttledUntil=%v", p.stats.Throttled, p.backoff, p.throttledUntil)
	}

	// Subsequent call while throttled fast-fails in getInteractive and calls p.failed().
	callsBefore := calls
	if _, _, ok := movFetchStopLive(context.Background(), p, s, 53, 7203, now); ok {
		t.Fatalf("throttled gate should return ok=false")
	}
	if calls != callsBefore || p.stats.Errors != 1 {
		t.Fatalf("throttled gate: calls=%d (want %d) errors=%d (want 1)", calls, callsBefore, p.stats.Errors)
	}

	// Canceled context error must NOT increment p.stats.Errors.
	p.throttledUntil = time.Time{}
	p.interactiveUntil = time.Now().Add(5 * time.Minute)
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, ok := movFetchStopLive(cctx, p, s, 53, 7204, now); ok {
		t.Fatalf("canceled context should return ok=false")
	}
	if p.stats.Errors != 1 {
		t.Fatalf("canceled context should not call p.failed: errors=%d", p.stats.Errors)
	}

	// Non-placeholder parse error (invalid JSON) calls p.failed().
	p.interactiveUntil = time.Time{}
	swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return movResp(http.StatusOK, `not-json`, nil), nil
	}))
	if _, _, ok := movFetchStopLive(context.Background(), p, s, 53, 7205, now); ok {
		t.Fatalf("invalid JSON should return ok=false")
	}
	if p.stats.Errors != 2 {
		t.Fatalf("invalid JSON should call p.failed: errors=%d, want 2", p.stats.Errors)
	}

	// Cache eviction over 256 entries: expired entries evicted first.
	movOnDemandMu.Lock()
	movOnDemandCache = map[int]movOnDemandEntry{}
	expiredAt := time.Now().Add(-movOnDemandTTL - time.Second)
	for i := 1; i <= 257; i++ {
		at := time.Now()
		if i <= 10 {
			at = expiredAt
		}
		movOnDemandCache[10000+i] = movOnDemandEntry{at: at}
	}
	movOnDemandMu.Unlock()

	p.interactiveUntil, p.clicksDown = time.Time{}, time.Time{}
	swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return movResp(http.StatusOK, movTestTwoBuses, nil), nil
	}))
	if _, _, ok := movFetchStopLive(context.Background(), p, nil, 53, 20001, now); !ok {
		t.Fatalf("eviction (expired) fetch failed")
	}
	movOnDemandMu.Lock()
	if _, stillThere := movOnDemandCache[10001]; stillThere {
		movOnDemandMu.Unlock()
		t.Fatalf("expected expired cache entry 10001 to be evicted")
	}
	// Now fill 257 fresh entries with distinct timestamps to exercise oldest-entry eviction.
	movOnDemandCache = map[int]movOnDemandEntry{}
	baseFresh := time.Now().Add(-10 * time.Second)
	for i := 0; i < 257; i++ {
		movOnDemandCache[30000+i] = movOnDemandEntry{at: baseFresh.Add(time.Duration(i) * time.Millisecond)}
	}
	movOnDemandMu.Unlock()

	p.interactiveUntil = time.Time{}
	if _, _, ok := movFetchStopLive(context.Background(), p, nil, 53, 20002, now); !ok {
		t.Fatalf("eviction (oldest) fetch failed")
	}
	movOnDemandMu.Lock()
	_, oldestPresent := movOnDemandCache[30000]
	_, newPresent := movOnDemandCache[20002]
	movOnDemandMu.Unlock()
	if oldestPresent || !newPresent {
		t.Fatalf("oldest eviction failed: oldestPresent=%v newPresent=%v", oldestPresent, newPresent)
	}
}

func TestMovStopDeparturesLiveAndDegradedFallbacks(t *testing.T) {
	resetMovOnDemandCache(t)
	prevLive := movLive.Load()
	t.Cleanup(func() { movLive.Store(prevLive) })

	// Synthetic line/stops so bundled gencatData does not interfere with fallback assertions.
	const (
		lineID   = 953
		lineCode = "T-10"
		stopA    = 99001
		stopMid  = 99002
		stopB    = 99003
	)
	routes := []movRoute{{
		LineID:   lineID,
		Trayecto: 1,
		Dest:     "MATARÓ",
		Stops: []movStop{
			{ID: stopA, Name: "Origin", Km: 0},
			{ID: stopMid, Name: "Mid", Km: 0.2},
			{ID: stopB, Name: "End", Km: 10.0},
		},
	}}
	static := &movStatic{
		Lines:  map[int]movLine{lineID: {ID: lineID, Code: lineCode}},
		Routes: map[int][]movRoute{lineID: routes},
	}
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid)

	// 1. Live on-demand success returns real-time departure and clears note.
	swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return movResp(http.StatusOK, `[{"idLinea":953,"desc_linea":"T-10","trayectos":{"Mataró":[{"minutos":"05 min 00.0 s","adaptada":null,"real":"S"}]}}]`, nil), nil
	}))
	p := &movPoller{
		lineIDs: []int{lineID},
		preds:   map[[3]int]movPrediction{},
		obs:     map[int]movStopObs{},
		minGap:  movMinGap,
	}
	p.snap.Store(&movSnapshot{Static: static, Lines: []int{lineID}, Preds: map[[3]int]movPrediction{}})
	movLive.Store(p)

	res := movStopDepartures(context.Background(), rtLineStop{ID: "99001", Name: "Origin"}, lineCode, "both", now)
	deps := res.Get("departures").([]any)
	if len(deps) != 1 || res.Get("note") != nil {
		t.Fatalf("live path: want 1 dep and nil note, got len=%d note=%v", len(deps), res.Get("note"))
	}
	if !truthy(deps[0].(*Obj).Get("isRealTime")) {
		t.Fatalf("live path: expected isRealTime=true, got %s", toJSON(deps[0]))
	}

	// 2. Live fetch fails (poller throttled) -> falls back to fresh background snapshot prediction.
	resetMovOnDemandCache(t)
	p.throttledUntil = time.Now().Add(time.Minute)
	p.snap.Store(&movSnapshot{
		Static: static,
		Lines:  []int{lineID},
		Preds: map[[3]int]movPrediction{
			{lineID, 1, stopA}: {LineID: lineID, Trayecto: 1, StopID: stopA, EtaSec: []float64{10 * 60}, At: now.Add(-1 * time.Minute)},
		},
	})
	res = movStopDepartures(context.Background(), rtLineStop{ID: "99001", Name: "Origin"}, lineCode, "both", now)
	deps = res.Get("departures").([]any)
	if len(deps) != 1 || res.Get("note") != nil {
		t.Fatalf("snapshot fallback: want 1 dep and nil note, got len=%d note=%v", len(deps), res.Get("note"))
	}
	if !truthy(deps[0].(*Obj).Get("isRealTime")) || deps[0].(*Obj).Num("minutesAway") != 9 {
		t.Fatalf("snapshot fallback dep mismatch: %s", toJSON(deps[0]))
	}

	// 3. Stale snapshot prediction (> movObsMaxAge) is skipped; sampled stop gets note="no_tracked_bus".
	p.snap.Store(&movSnapshot{
		Static: static,
		Lines:  []int{lineID},
		Preds: map[[3]int]movPrediction{
			{lineID, 1, stopA}: {LineID: lineID, Trayecto: 1, StopID: stopA, EtaSec: []float64{10 * 60}, At: now.Add(-movObsMaxAge - time.Minute)},
		},
	})
	res = movStopDepartures(context.Background(), rtLineStop{ID: "99001", Name: "Origin"}, lineCode, "both", now)
	deps = res.Get("departures").([]any)
	if len(deps) != 0 || jsString(res.Get("note")) != "no_tracked_bus" {
		t.Fatalf("stale snapshot: want 0 deps and note=no_tracked_bus, got len=%d note=%v", len(deps), res.Get("note"))
	}

	// 4. Failed live fetch + no snapshot prediction -> falls back to rolling 24h schedule cache (p.sched).
	sched := newMovSchedStore(t.TempDir())
	sched.record(stopMid, []movStopETA{
		{LineID: lineID, Dest: "MATARÓ", Sched: []string{"10:25"}},
	}, now)
	p.sched = sched
	res = movStopDepartures(context.Background(), rtLineStop{ID: "99002", Name: "Mid"}, lineCode, "both", now)
	deps = res.Get("departures").([]any)
	if len(deps) != 1 || res.Get("note") != nil {
		t.Fatalf("sched fallback: want 1 dep and nil note, got len=%d note=%v", len(deps), res.Get("note"))
	}
	if !truthy(deps[0].(*Obj).Get("isTheoretical")) || jsString(deps[0].(*Obj).Get("departureTime")) != "10:25" {
		t.Fatalf("sched fallback dep mismatch: %s", toJSON(deps[0]))
	}
}

func TestMovBuildLiveAndSchedDepsLateBusSuppressesOnlyMatchedSlot(t *testing.T) {
	routes := []movRoute{
		{LineID: 53, Trayecto: 1, Dest: "BCN"},
		{LineID: 53, Trayecto: 2, Dest: "MATARÓ"},
	}
	now := time.Date(2026, 12, 16, 9, 55, 0, 0, madrid)
	slot1000 := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid)
	slot1010 := time.Date(2026, 12, 16, 10, 10, 0, 0, madrid)

	// 10-minute headway (10:00, 10:10, 10:20): a live bus running +8 min (10:08) or
	// +9 min (10:09) late for 10:00 must claim only 10:00, never the neighbouring 10:10 slot.
	for _, lateMin := range []int{8, 9} {
		etas := []movStopETA{
			{LineID: 53, Dest: "Mataró", EtaSec: []float64{float64((5 + lateMin) * 60)}},
			{LineID: 53, Dest: "(C10) BCN - MATARÓ (PER LA NII)", Sched: []string{"10:00"}},
		}
		deps, claimed := movBuildLiveAndSchedDeps(nil, 53, 999999, routes, etas, 0, now)
		if len(deps) != 1 {
			t.Fatalf("+%dm late: expected 1 dep (10:00 suppressed by live), got %d: %s", lateMin, len(deps), toJSON(deps))
		}
		live := deps[0].(*Obj)
		if jsString(live.Get("scheduledTime")) != "10:00" || live.Num("delayMins") != float64(lateMin) {
			t.Fatalf("+%dm late: expected matched 10:00 (+%d), got %s", lateMin, lateMin, toJSON(live))
		}
		if !movTimeClaimed("1", slot1000, claimed) {
			t.Fatalf("+%dm late: expected matched 10:00 slot to be claimed", lateMin)
		}
		if movTimeClaimed("1", slot1010, claimed) {
			t.Fatalf("+%dm late: neighbouring 10:10 slot must NOT be claimed by observed arrival", lateMin)
		}
	}

	// Neighbouring scheduled slot within 180s of observed arrival (10:02 live matching 10:00,
	// neighbour at 10:05) must remain visible in Pass 2.
	etasTight := []movStopETA{
		{LineID: 53, Dest: "Mataró", EtaSec: []float64{7 * 60}}, // 10:02 (+2 min on 10:00)
		{LineID: 53, Dest: "(C10) BCN - MATARÓ (PER LA NII)", Sched: []string{"10:00", "10:05", "10:10"}},
	}
	tightDeps, _ := movBuildLiveAndSchedDeps(nil, 53, 999999, routes, etasTight, 0, now)
	if len(tightDeps) != 3 {
		t.Fatalf("expected 3 deps (10:02 live + 10:05 theo + 10:10 theo), got %d: %s", len(tightDeps), toJSON(tightDeps))
	}
	if jsString(tightDeps[1].(*Obj).Get("departureTime")) != "10:05" || !truthy(tightDeps[1].(*Obj).Get("isTheoretical")) {
		t.Fatalf("expected 10:05 theoretical neighbour to stay visible, got %s", toJSON(tightDeps[1]))
	}

	// Unmatched live bus (>45m after 10:00 -> hasMatch == false) must still fall back
	// to claiming its observed arrival time (180s proximity window).
	etasUnmatched := []movStopETA{
		{LineID: 53, Dest: "Mataró", EtaSec: []float64{55 * 60}}, // 10:50
		{LineID: 53, Dest: "(C10) BCN - MATARÓ (PER LA NII)", Sched: []string{"10:00"}},
	}
	unmatchedDeps, unmatchedClaimed := movBuildLiveAndSchedDeps(nil, 53, 999999, routes, etasUnmatched, 0, now)
	if len(unmatchedDeps) != 2 {
		t.Fatalf("expected 2 deps (10:50 unmatched live + 10:00 theo), got %d: %s", len(unmatchedDeps), toJSON(unmatchedDeps))
	}
	if unmatchedDeps[0].(*Obj).Get("scheduledTime") != nil {
		t.Fatalf("expected unmatched live bus to have nil scheduledTime, got %s", toJSON(unmatchedDeps[0]))
	}
	slot1052 := time.Date(2026, 12, 16, 10, 52, 0, 0, madrid)
	if !movTimeClaimed("1", slot1052, unmatchedClaimed) {
		t.Fatalf("expected unmatched live bus at 10:50 to claim 10:52 via 180s fallback")
	}
}

func TestMovStopDeparturesPollerFallbackSuppressesOnlyMatchedSlot(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 55, 0, 0, madrid)
	const lineID = 99953
	const stopID = 999997
	routes := []movRoute{
		{LineID: lineID, Trayecto: 1, Dest: "MATARÓ", Stops: []movStop{
			{ID: 999996, Name: "Origin", Lat: 41.50, Lon: 2.35, Km: 0},
			{ID: stopID, Name: "MidStop", Lat: 41.52, Lon: 2.40, Km: 5.0},
			{ID: 999998, Name: "Terminus", Lat: 41.54, Lon: 2.44, Km: 10.0},
		}},
	}
	static := &movStatic{
		Lines:  map[int]movLine{lineID: {ID: lineID, Code: "TEST10", Name: "Test 10m"}},
		Routes: map[int][]movRoute{lineID: routes},
	}

	// Case 1: poller fallback live bus at 10:02 matching 10:00 (+2m) must hide 10:00
	// in Step 3 (p.sched), while keeping the neighbouring 10:05 slot (within 180s of 10:02) visible.
	sched := newMovSchedStore(t.TempDir())
	sched.record(stopID, []movStopETA{
		{LineID: lineID, Dest: "MATARÓ", Sched: []string{"10:00", "10:05", "10:10"}},
	}, now)
	p := &movPoller{sched: sched}
	p.snap.Store(&movSnapshot{
		Static: static,
		Lines:  []int{lineID},
		Preds: map[[3]int]movPrediction{
			{lineID, 1, stopID}: {LineID: lineID, Trayecto: 1, StopID: stopID, EtaSec: []float64{7 * 60}, At: now}, // 10:02
		},
	})
	prevMov := movLive.Swap(p)
	prevAmb := ambVehLive.Swap(nil)
	t.Cleanup(func() {
		movLive.Store(prevMov)
		ambVehLive.Store(prevAmb)
	})

	// Pass nil ctx so movFetchStopLive returns false and exercises the poller fallback path.
	res := movStopDepartures(nil, rtLineStop{ID: "999997", Name: "MidStop"}, "TEST10", "0", now)
	deps := res.Get("departures").([]any)
	if len(deps) != 3 {
		t.Fatalf("poller fallback: expected 3 deps (10:02 live + 10:05 theo + 10:10 theo), got %d: %s", len(deps), toJSON(deps))
	}
	if !truthy(deps[0].(*Obj).Get("isRealTime")) || jsString(deps[0].(*Obj).Get("scheduledTime")) != "10:00" {
		t.Fatalf("poller fallback: expected live dep matched to 10:00, got %s", toJSON(deps[0]))
	}
	if jsString(deps[1].(*Obj).Get("departureTime")) != "10:05" || !truthy(deps[1].(*Obj).Get("isTheoretical")) {
		t.Fatalf("poller fallback: expected 10:05 neighbour to remain visible, got %s", toJSON(deps[1]))
	}
	if jsString(deps[2].(*Obj).Get("departureTime")) != "10:10" || !truthy(deps[2].(*Obj).Get("isTheoretical")) {
		t.Fatalf("poller fallback: expected 10:10 slot to remain visible, got %s", toJSON(deps[2]))
	}

	// Case 2: 10-minute headway with 10:08 and 10:09 arrivals matching 10:10 (-2m / -1m)
	// alongside a neighbouring slot within 180s of observed arrival (>180s from 10:10):
	// only 10:10 is suppressed while the neighbour remains visible.
	for _, tc := range []struct {
		etaMin    int
		neighbour string
	}{
		{13, "10:05"}, // 10:08 (-2m on 10:10); 10:05 is 180s from 10:08, 300s from 10:10
		{14, "10:06"}, // 10:09 (-1m on 10:10); 10:06 is 180s from 10:09, 240s from 10:10
	} {
		sched2 := newMovSchedStore(t.TempDir())
		sched2.record(stopID, []movStopETA{
			{LineID: lineID, Dest: "MATARÓ", Sched: []string{"10:00", tc.neighbour, "10:10", "10:20"}},
		}, now)
		p2 := &movPoller{sched: sched2}
		p2.snap.Store(&movSnapshot{
			Static: static,
			Lines:  []int{lineID},
			Preds: map[[3]int]movPrediction{
				{lineID, 1, stopID}: {LineID: lineID, Trayecto: 1, StopID: stopID, EtaSec: []float64{float64(tc.etaMin * 60)}, At: now},
			},
		})
		movLive.Store(p2)
		res2 := movStopDepartures(nil, rtLineStop{ID: "999997", Name: "MidStop"}, "TEST10", "0", now)
		deps2 := res2.Get("departures").([]any)
		// 10:00 theo, neighbour theo, live (10:08 or 10:09 matching 10:10 -> hides 10:10), 10:20 theo.
		if len(deps2) != 4 {
			t.Fatalf("eta +%dm: expected 4 deps (10:00, %s, live, 10:20; only 10:10 suppressed), got %d: %s", tc.etaMin, tc.neighbour, len(deps2), toJSON(deps2))
		}
		foundNeighbour := false
		for _, raw := range deps2 {
			o := raw.(*Obj)
			if truthy(o.Get("isTheoretical")) && jsString(o.Get("departureTime")) == tc.neighbour {
				foundNeighbour = true
			}
		}
		if !foundNeighbour {
			t.Fatalf("eta +%dm: expected neighbouring %s theoretical slot to remain visible: %s", tc.etaMin, tc.neighbour, toJSON(deps2))
		}
	}
}

func TestMovAmbGpsStopDepsSuppressesOnlyMatchedSlot(t *testing.T) {
	const lineID = 99954
	const stopID = 999995
	routes := []movRoute{
		{LineID: lineID, Trayecto: 1, Dest: "BCN", Stops: []movStop{
			{ID: 999994, Name: "Origin", Lat: 41.555, Lon: 2.428, Km: 0},
			{ID: stopID, Name: "Target", Lat: 41.490, Lon: 2.360, Km: 10.0},
		}},
	}
	now := time.Date(2026, 12, 16, 9, 55, 0, 0, madrid)
	slot1000 := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid)
	slot1010 := time.Date(2026, 12, 16, 10, 10, 0, 0, madrid)

	// Bus at km 3.5 (6.5 km remaining) at 30 km/h -> 13 min ETA = 10:08 (+8m late for 10:00),
	// and at km 3.0 (7.0 km remaining) at 30 km/h -> 14 min ETA = 10:09 (+9m late for 10:00).
	sched := newMovSchedStore(t.TempDir())
	sched.record(stopID, []movStopETA{
		{LineID: lineID, Dest: "BCN", Sched: []string{"10:00"}},
	}, now)
	p := &movPoller{sched: sched}

	for _, tc := range []struct {
		name  string
		busKm float64
	}{
		{"8m_late", 3.5}, // 6.5 km @ 30 km/h = 13m -> 10:08
		{"9m_late", 3.0}, // 7.0 km @ 30 km/h = 14m -> 10:09
	} {
		lat, lon, _ := movAt(routes[0], tc.busKm)
		ap := &ambVehPoller{}
		ap.snap.Store(&ambVehSnapshot{At: now, ByLine: map[string][]ambVeh{
			"testamb": {{Line: "TESTAMB", Dir: 1, Lat: lat, Lon: lon, VehID: "9001", ObservedAt: now, SpeedKmh: 30}},
		}})
		ambVehLive.Store(ap)
		t.Cleanup(func() { ambVehLive.Store(nil) })

		// Even when neighbouring 10:10 is already in claimed (e.g. from Pass 2),
		// the late AMB GPS bus matching 10:00 must NOT be suppressed and must claim only 10:00.
		existingClaimed := []movClaimed{{dir: "0", at: slot1010}}
		ambDeps, newClaimed := movAmbGpsStopDeps(p, lineID, "TESTAMB", stopID, routes, nil, existingClaimed, now)
		if len(ambDeps) != 1 {
			t.Fatalf("%s: expected 1 AMB dep (not suppressed by 10:10 neighbour), got %d: %s", tc.name, len(ambDeps), toJSON(ambDeps))
		}
		if jsString(ambDeps[0].(*Obj).Get("scheduledTime")) != "10:00" {
			t.Fatalf("%s: expected AMB dep matched to 10:00, got %s", tc.name, toJSON(ambDeps[0]))
		}
		if !movTimeClaimed("0", slot1000, newClaimed) {
			t.Fatalf("%s: expected matched 10:00 slot to be in newClaimed", tc.name)
		}
		if movTimeClaimed("0", slot1010, newClaimed) {
			t.Fatalf("%s: neighbouring 10:10 slot must NOT be claimed by late AMB GPS arrival", tc.name)
		}
	}

	// Unmatched AMB GPS bus (no schedule -> hasMatch == false) still falls back to claiming observed at.
	lat, lon, _ := movAt(routes[0], 3.5) // ~10:08
	ap := &ambVehPoller{}
	ap.snap.Store(&ambVehSnapshot{At: now, ByLine: map[string][]ambVeh{
		"testamb": {{Line: "TESTAMB", Dir: 1, Lat: lat, Lon: lon, VehID: "9001", ObservedAt: now, SpeedKmh: 30}},
	}})
	ambVehLive.Store(ap)
	unmatchedDeps, unmatchedClaimed := movAmbGpsStopDeps(nil, lineID, "TESTAMB", stopID, routes, nil, nil, now)
	if len(unmatchedDeps) != 1 {
		t.Fatalf("unmatched AMB: expected 1 dep, got %d", len(unmatchedDeps))
	}
	if !movTimeClaimed("0", slot1010, unmatchedClaimed) {
		t.Fatalf("unmatched AMB: expected 10:08 observed arrival to claim 10:10 via 180s fallback")
	}
	if dupDeps, _ := movAmbGpsStopDeps(nil, lineID, "TESTAMB", stopID, routes, nil, []movClaimed{{dir: "0", at: slot1010}}, now); len(dupDeps) != 0 {
		t.Fatalf("unmatched AMB: expected existing claim within 180s of observed at to suppress duplicate, got %s", toJSON(dupDeps))
	}
}

func TestMovTurnaroundHint(t *testing.T) {
	prevMov := movLive.Load()
	prevAmb := ambVehLive.Load()
	t.Cleanup(func() {
		movLive.Store(prevMov)
		ambVehLive.Store(prevAmb)
	})

	now := time.Date(2026, 12, 16, 14, 0, 0, 0, madrid)
	const (
		lineID   = 9955
		lineCode = "T-TURN"
	)

	// Guard exits: invalid args and nil movLive.
	movLive.Store(nil)
	ambVehLive.Store(nil)
	if h := movTurnaroundHint("", "0", now); h != nil {
		t.Fatalf("empty code: want nil, got %s", toJSON(h))
	}
	if h := movTurnaroundHint(lineCode, "", now); h != nil {
		t.Fatalf("empty dir: want nil, got %s", toJSON(h))
	}
	if h := movTurnaroundHint(lineCode, "both", now); h != nil {
		t.Fatalf("both dir: want nil, got %s", toJSON(h))
	}
	if h := movTurnaroundHint(lineCode, "0", now); h != nil {
		t.Fatalf("nil movLive: want nil, got %s", toJSON(h))
	}

	// Build two opposite directions (11 km each -> 30 min end-to-end at default 22 km/h).
	routes := []movRoute{
		{LineID: lineID, Trayecto: 1, Dest: "BARCELONA", Stops: []movStop{
			{ID: 88001, Name: "Hospital Mataró", Lat: 41.555, Lon: 2.428, Km: 0},
			{ID: 88002, Name: "Estació Nord", Lat: 41.455, Lon: 2.300, Km: 11.0},
		}},
		{LineID: lineID, Trayecto: 2, Dest: "MATARÓ", Stops: []movStop{
			{ID: 88002, Name: "Estació Nord", Lat: 41.455, Lon: 2.300, Km: 0},
			{ID: 88001, Name: "Hospital Mataró", Lat: 41.555, Lon: 2.428, Km: 11.0},
		}},
	}
	static := &movStatic{
		Lines:  map[int]movLine{lineID: {ID: lineID, Code: lineCode, Name: "Turnaround Test"}},
		Routes: map[int][]movRoute{lineID: routes},
	}
	p := &movPoller{}
	p.snap.Store(&movSnapshot{
		Static: static,
		Lines:  []int{lineID},
		Preds:  map[[3]int]movPrediction{},
	})
	movLive.Store(p)

	// Opposite-direction vehicle selection: single bus on dir 1 at km 5.5 -> 5.5 km left @ 22 km/h = 15 min.
	latMid, lonMid, _ := movAt(routes[1], 5.5)
	ap := &ambVehPoller{}
	ap.snap.Store(&ambVehSnapshot{
		At: now,
		ByLine: map[string][]ambVeh{
			ambNormLine(lineCode): {
				{Line: lineCode, Dir: 2, Lat: latMid, Lon: lonMid, VehID: "V1", ObservedAt: now, SpeedKmh: 22},
			},
		},
	})
	ambVehLive.Store(ap)

	hint := movTurnaroundHint(lineCode, "0", now)
	if hint == nil {
		t.Fatal("expected turnaround hint for dir 0 from opposite-direction bus on dir 1, got nil")
	}
	if jsString(hint.Get("fromDirection")) != "1" {
		t.Fatalf("fromDirection = %q, want 1", jsString(hint.Get("fromDirection")))
	}
	if hint.Num("etaMinutes") != 15 {
		t.Fatalf("etaMinutes = %v, want 15 (%s)", hint.Get("etaMinutes"), toJSON(hint))
	}
	if hint.Num("remainingKm") != 5.5 {
		t.Fatalf("remainingKm = %v, want 5.5", hint.Get("remainingKm"))
	}
	if jsString(hint.Get("etaTime")) != "14:15" {
		t.Fatalf("etaTime = %q, want 14:15", jsString(hint.Get("etaTime")))
	}
	if !truthy(hint.Get("isRealTime")) {
		t.Fatalf("expected isRealTime=true, got %s", toJSON(hint))
	}
	if jsString(hint.Get("terminusName")) != "Hospital Mataró" {
		t.Fatalf("terminusName = %q, want Hospital Mataró", jsString(hint.Get("terminusName")))
	}

	// Earliest ETA selection: two buses on dir 1 (km 2.2 -> 24 min; km 7.7 -> 9 min) selects the 9-min bus.
	latFar, lonFar, _ := movAt(routes[1], 2.2)
	latNear, lonNear, _ := movAt(routes[1], 7.7)
	ap.snap.Store(&ambVehSnapshot{
		At: now,
		ByLine: map[string][]ambVeh{
			ambNormLine(lineCode): {
				{Line: lineCode, Dir: 2, Lat: latFar, Lon: lonFar, VehID: "V-FAR", ObservedAt: now, SpeedKmh: 22},
				{Line: lineCode, Dir: 2, Lat: latNear, Lon: lonNear, VehID: "V-NEAR", ObservedAt: now, SpeedKmh: 22},
			},
		},
	})
	hint = movTurnaroundHint(lineCode, "0", now)
	if hint == nil {
		t.Fatal("expected earliest turnaround hint, got nil")
	}
	if hint.Num("etaMinutes") != 9 || jsString(hint.Get("etaTime")) != "14:09" {
		t.Fatalf("expected 9-min bus (14:09), got %s", toJSON(hint))
	}

	// Active-direction suppression: adding a bus on selected dir 0 suppresses turnaround hint.
	latDir0, lonDir0, _ := movAt(routes[0], 3.0)
	ap.snap.Store(&ambVehSnapshot{
		At: now,
		ByLine: map[string][]ambVeh{
			ambNormLine(lineCode): {
				{Line: lineCode, Dir: 2, Lat: latNear, Lon: lonNear, VehID: "V-NEAR", ObservedAt: now, SpeedKmh: 22},
				{Line: lineCode, Dir: 1, Lat: latDir0, Lon: lonDir0, VehID: "V-ACTIVE", ObservedAt: now, SpeedKmh: 22},
			},
		},
	})
	if h := movTurnaroundHint(lineCode, "0", now); h != nil {
		t.Fatalf("expected nil hint when selected direction has an active bus, got %s", toJSON(h))
	}

	// 45-minute cutoff: 25 km route with bus at km 5.0 -> 20 km left @ 22 km/h = ~54.5 min > 45 min -> nil.
	longRoutes := []movRoute{
		{LineID: lineID, Trayecto: 1, Dest: "BARCELONA", Stops: []movStop{
			{ID: 88001, Name: "Origin", Lat: 41.555, Lon: 2.428, Km: 0},
			{ID: 88002, Name: "End", Lat: 41.355, Lon: 2.200, Km: 25.0},
		}},
		{LineID: lineID, Trayecto: 2, Dest: "MATARÓ", Stops: []movStop{
			{ID: 88002, Name: "End", Lat: 41.355, Lon: 2.200, Km: 0},
			{ID: 88001, Name: "Origin", Lat: 41.555, Lon: 2.428, Km: 25.0},
		}},
	}
	p.snap.Store(&movSnapshot{
		Static: &movStatic{
			Lines:  map[int]movLine{lineID: {ID: lineID, Code: lineCode}},
			Routes: map[int][]movRoute{lineID: longRoutes},
		},
		Lines: []int{lineID},
		Preds: map[[3]int]movPrediction{},
	})
	latTooFar, lonTooFar, _ := movAt(longRoutes[1], 5.0)
	ap.snap.Store(&ambVehSnapshot{
		At: now,
		ByLine: map[string][]ambVeh{
			ambNormLine(lineCode): {
				{Line: lineCode, Dir: 2, Lat: latTooFar, Lon: lonTooFar, VehID: "V-SLOW", ObservedAt: now, SpeedKmh: 22},
			},
		},
	})
	if h := movTurnaroundHint(lineCode, "0", now); h != nil {
		t.Fatalf("expected nil hint beyond 45-min cutoff, got %s", toJSON(h))
	}
}

func TestMovAnnotateTurnaroundDelay(t *testing.T) {
	now := time.Date(2026, 12, 16, 14, 0, 0, 0, madrid)
	const lineID = 9956 // uses movDefaultSpeedKmh (22 km/h)
	routes := []movRoute{
		{LineID: lineID, Trayecto: 1, Dest: "BCN", Stops: []movStop{
			{ID: 89001, Name: "Origin", Km: 0},
			{ID: 89002, Name: "MidStop", Km: 1.1}, // 1.1 km @ 22 km/h = 3 min travel
		}},
		{LineID: lineID, Trayecto: 2, Dest: "MATARÓ", Stops: []movStop{
			{ID: 89002, Name: "MidStop", Km: 0},
			{ID: 89001, Name: "Origin", Km: 1.1},
		}},
	}
	// Incoming bus reaches terminus at 14:15; + 2m dwell + 3m travel to stop 89002 = earliestAtStop 14:20.
	etaAt := time.Date(2026, 12, 16, 14, 15, 0, 0, madrid)
	turnaround := O("etaUnixMs", float64(etaAt.UnixMilli()), "isRealTime", true)

	// 1. Invalid inputs are safe no-ops.
	dep := movTheoDep("Barcelona", "0", time.Date(2026, 12, 16, 14, 10, 0, 0, madrid), now)
	movAnnotateTurnaroundDelay(lineID, 89002, routes, "0", []any{dep}, nil, now)
	movAnnotateTurnaroundDelay(lineID, 89002, routes, "", []any{dep}, turnaround, now)
	movAnnotateTurnaroundDelay(lineID, 89002, routes, "both", []any{dep}, turnaround, now)
	movAnnotateTurnaroundDelay(lineID, 89002, routes, "0", nil, turnaround, now)
	movAnnotateTurnaroundDelay(lineID, 89002, routes, "0", []any{dep}, O("etaUnixMs", 0.0), now)
	movAnnotateTurnaroundDelay(lineID, 89002, routes, "bad", []any{dep}, turnaround, now)
	movAnnotateTurnaroundDelay(lineID, 89002, routes, "9", []any{dep}, turnaround, now)
	movAnnotateTurnaroundDelay(lineID, 99999, routes, "0", []any{dep}, turnaround, now)
	if dep.Get("turnaroundDelayMins") != Undefined {
		t.Fatalf("expected invalid calls to leave dep unannotated, got %s", toJSON(dep))
	}

	// 2. Real-time departure in the same direction suppresses turnaround annotation on later theoretical deps.
	liveDep := O(
		"direction", "0",
		"isRealTime", true,
		"isTheoretical", false,
		"expectedIso", isoString(time.Date(2026, 12, 16, 14, 5, 0, 0, madrid).UnixMilli()),
	)
	theoAfterLive := movTheoDep("Barcelona", "0", time.Date(2026, 12, 16, 14, 10, 0, 0, madrid), now)
	movAnnotateTurnaroundDelay(lineID, 89002, routes, "0", []any{liveDep, theoAfterLive}, turnaround, now)
	if theoAfterLive.Get("turnaroundDelayMins") != Undefined {
		t.Fatalf("expected real-time dep in same direction to suppress annotation, got %s", toJSON(theoAfterLive))
	}

	// 3. Delay bounds: <2 min (1 min late) -> not annotated; 2..45 min -> annotated; >45 min (46 min late) -> not annotated.
	for _, tc := range []struct {
		name         string
		schedAt      time.Time
		wantAnnotate bool
		wantLateMin  float64
	}{
		{"below_min_bound_1m", time.Date(2026, 12, 16, 14, 19, 0, 0, madrid), false, 0},
		{"at_min_bound_2m", time.Date(2026, 12, 16, 14, 18, 0, 0, madrid), true, 2},
		{"mid_range_10m", time.Date(2026, 12, 16, 14, 10, 0, 0, madrid), true, 10},
		{"at_max_bound_45m", time.Date(2026, 12, 16, 13, 35, 0, 0, madrid), true, 45},
		{"above_max_bound_46m", time.Date(2026, 12, 16, 13, 34, 0, 0, madrid), false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			otherDir := movTheoDep("Mataró", "1", tc.schedAt, now)
			nonTheo := O("direction", "0", "isRealTime", false, "isTheoretical", false, "expectedIso", isoString(tc.schedAt.UnixMilli()))
			badIso := O("direction", "0", "isRealTime", false, "isTheoretical", true, "expectedIso", "not-a-timestamp")
			first := movTheoDep("Barcelona", "0", tc.schedAt, now)
			second := movTheoDep("Barcelona", "0", tc.schedAt.Add(30*time.Minute), now)
			movAnnotateTurnaroundDelay(lineID, 89002, routes, "0", []any{"ignored", otherDir, nonTheo, badIso, first, second}, turnaround, now)
			if tc.wantAnnotate {
				if first.Num("turnaroundDelayMins") != tc.wantLateMin || jsString(first.Get("turnaroundSource")) != "opposite_direction_gps" {
					t.Fatalf("expected turnaroundDelayMins=%v opposite_direction_gps, got %s", tc.wantLateMin, toJSON(first))
				}
				if !truthy(first.Get("isTheoretical")) {
					t.Fatalf("expected isTheoretical to remain true, got %s", toJSON(first))
				}
			} else if first.Get("turnaroundDelayMins") != Undefined {
				t.Fatalf("expected no annotation for %s, got %s", tc.name, toJSON(first))
			}
			if second.Get("turnaroundDelayMins") != Undefined {
				t.Fatalf("expected second theoretical dep to stay untouched, got %s", toJSON(second))
			}
		})
	}

	// 4. turnaroundSource reflects whether the opposite-direction turnaround hint is real-time GPS or estimated.
	for _, tc := range []struct {
		name       string
		turnaround *Obj
		wantSource string
	}{
		{"realtime_gps", O("etaUnixMs", float64(etaAt.UnixMilli()), "isRealTime", true), "opposite_direction_gps"},
		{"estimated_false", O("etaUnixMs", float64(etaAt.UnixMilli()), "isRealTime", false), "opposite_direction_estimated"},
		{"estimated_absent", O("etaUnixMs", float64(etaAt.UnixMilli())), "opposite_direction_estimated"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dep := movTheoDep("Barcelona", "0", time.Date(2026, 12, 16, 14, 10, 0, 0, madrid), now)
			movAnnotateTurnaroundDelay(lineID, 89002, routes, "0", []any{dep}, tc.turnaround, now)
			if dep.Num("turnaroundDelayMins") != 10 || jsString(dep.Get("turnaroundSource")) != tc.wantSource {
				t.Fatalf("expected turnaroundDelayMins=10 %s, got %s", tc.wantSource, toJSON(dep))
			}
		})
	}
}

func TestMovLegAllowed(t *testing.T) {
	t.Run("nil_poller_or_snapshot_allows", func(t *testing.T) {
		prev := movLive.Swap(nil)
		defer movLive.Store(prev)
		if !movLegAllowed("C-10", 41.55, 2.43, 41.42, 2.20) {
			t.Fatal("expected nil movLive to allow leg")
		}
		p := &movPoller{}
		movLive.Store(p)
		if !movLegAllowed("C-10", 41.55, 2.43, 41.42, 2.20) {
			t.Fatal("expected nil snapshot to allow leg")
		}
		p.snap.Store(&movSnapshot{})
		if !movLegAllowed("C-10", 41.55, 2.43, 41.42, 2.20) {
			t.Fatal("expected nil static snapshot to allow leg")
		}
	})

	t.Run("matching_nonmatching_subebaja_and_multiroute", func(t *testing.T) {
		p := &movPoller{}
		p.snap.Store(&movSnapshot{
			Lines: []int{53, 54},
			Static: &movStatic{
				Lines: map[int]movLine{
					53: {ID: 53, Code: "C-10"},
					54: {ID: 54, Code: "e11.1"},
				},
				Routes: map[int][]movRoute{
					53: {
						{
							LineID:   53,
							Trayecto: 1,
							Stops: []movStop{
								{ID: 1, Lat: 41.5500, Lon: 2.4300, SubeBaja: movSubeBajaBoardOnly},
								{ID: 2, Lat: 41.5400, Lon: 2.4400, SubeBaja: movSubeBajaBoardOnly},
								{ID: 3, Lat: 41.5000, Lon: 2.3900, SubeBaja: movSubeBajaBoth},
								{ID: 4, Lat: 41.4200, Lon: 2.2000, SubeBaja: movSubeBajaAlightOnly},
								{ID: 5, Lat: 41.4100, Lon: 2.1900, SubeBaja: movSubeBajaAlightOnly},
							},
						},
						{
							LineID:   53,
							Trayecto: 2, // Return direction: Barcelona -> Mataró
							Stops: []movStop{
								{ID: 5, Lat: 41.4100, Lon: 2.1900, SubeBaja: movSubeBajaBoardOnly},
								{ID: 4, Lat: 41.4200, Lon: 2.2000, SubeBaja: movSubeBajaBoardOnly},
								{ID: 3, Lat: 41.5000, Lon: 2.3900, SubeBaja: movSubeBajaBoth},
								{ID: 2, Lat: 41.5400, Lon: 2.4400, SubeBaja: movSubeBajaAlightOnly},
								{ID: 1, Lat: 41.5500, Lon: 2.4300, SubeBaja: movSubeBajaAlightOnly},
							},
						},
					},
					54: {
						{
							LineID:   54,
							Trayecto: 1,
							Stops: []movStop{
								{ID: 10, Lat: 41.5600, Lon: 2.4500, SubeBaja: movSubeBajaBoth},
								{ID: 11, Lat: 41.4000, Lon: 2.1800, SubeBaja: movSubeBajaAlightOnly},
							},
						},
					},
				},
			},
		})
		prev := movLive.Swap(p)
		defer movLive.Store(prev)

		// Matching allowed legs (case/hyphen-insensitive normalization).
		if !movLegAllowed("c10", 41.5500, 2.4300, 41.5000, 2.3900) {
			t.Fatal("expected board-only -> both on C-10 to be allowed")
		}
		if !movLegAllowed(" C-10 ", 41.5500, 2.4300, 41.4200, 2.2000) {
			t.Fatal("expected board-only -> alight-only on C-10 to be allowed")
		}
		// Non-matching line code and empty line code return true.
		if !movLegAllowed("N80", 41.5500, 2.4300, 41.5400, 2.4400) {
			t.Fatal("expected non-matching line code to be allowed")
		}
		if !movLegAllowed("   ", 41.5500, 2.4300, 41.5400, 2.4400) {
			t.Fatal("expected empty line code to be allowed")
		}
		// Board-only alighting restriction on direction 1.
		if movLegAllowed("C-10", 41.5500, 2.4300, 41.5400, 2.4400) {
			t.Fatal("expected alighting at board-only stop to be denied")
		}
		// Alight-only boarding restriction on direction 1.
		if movLegAllowed("C-10", 41.4200, 2.2000, 41.4100, 2.1900) {
			t.Fatal("expected boarding at alight-only stop to be denied")
		}
		// Multi-route direction 2 (reverse order of direction 1):
		// 41.41 -> 41.42 is board-only -> board-only on direction 2 -> denied.
		if movLegAllowed("C-10", 41.4100, 2.1900, 41.4200, 2.2000) {
			t.Fatal("expected direction 2 alighting at board-only stop to be denied")
		}
		// 41.41 -> 41.55 is board-only -> alight-only on direction 2 -> allowed.
		if !movLegAllowed("C-10", 41.4100, 2.1900, 41.5500, 2.4300) {
			t.Fatal("expected direction 2 board-only -> alight-only to be allowed")
		}
		// Distance boundary within 140m (~100m lat offset = 0.0009 deg) still enforces SUBE_BAJA.
		if movLegAllowed("C-10", 41.5509, 2.4300, 41.5400, 2.4400) {
			t.Fatal("expected stop ~100m away to match and enforce board-only denial")
		}
		// Distance boundary beyond 140m (~178m lat offset = 0.0016 deg, still inside 0.002 bounding box)
		// must fail exact distM check and not match the restricted stop.
		if !movLegAllowed("C-10", 41.5516, 2.4300, 41.5400, 2.4400) {
			t.Fatal("expected stop ~178m away to miss exact 140m threshold and return true")
		}
	})

	t.Run("duplicate_norm_code_preserves_lines_order_and_race_safety", func(t *testing.T) {
		snap := &movSnapshot{
			Lines: []int{101, 102},
			Static: &movStatic{
				Lines: map[int]movLine{
					101: {ID: 101, Code: "C-10"},
					102: {ID: 102, Code: "c10"},
				},
				Routes: map[int][]movRoute{
					101: {{
						LineID: 101,
						Stops: []movStop{
							{ID: 1, Lat: 41.5500, Lon: 2.4300, SubeBaja: movSubeBajaBoardOnly},
							{ID: 2, Lat: 41.5400, Lon: 2.4400, SubeBaja: movSubeBajaBoardOnly}, // denies
						},
					}},
					102: {{
						LineID: 102,
						Stops: []movStop{
							{ID: 1, Lat: 41.5500, Lon: 2.4300, SubeBaja: movSubeBajaBoth},
							{ID: 2, Lat: 41.5400, Lon: 2.4400, SubeBaja: movSubeBajaBoth}, // would allow if checked first
						},
					}},
				},
			},
		}
		p := &movPoller{}
		p.snap.Store(snap)
		prev := movLive.Swap(p)
		defer movLive.Store(prev)

		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 50 {
					if movLegAllowed("C-10", 41.5500, 2.4300, 41.5400, 2.4400) {
						t.Errorf("expected line 101 (first in snap.Lines) to match first and deny")
						return
					}
				}
			}()
		}
		wg.Wait()
	})
}

func BenchmarkMovLegAllowed_20kLegs(b *testing.B) {
	buildSnap := func(numLines int) *movSnapshot {
		lines := make([]int, 0, numLines)
		lineMap := make(map[int]movLine, numLines)
		routeMap := make(map[int][]movRoute, numLines)
		for li := range numLines {
			id := 100 + li
			code := fmt.Sprintf("C-%d", li+1)
			lines = append(lines, id)
			lineMap[id] = movLine{ID: id, Code: code}
			stopsFwd := make([]movStop, 35)
			stopsRev := make([]movStop, 35)
			for si := range stopsFwd {
				lat := 41.40 + float64(si)*0.005
				lon := 2.18 + float64(si)*0.008
				sb := movSubeBajaBoth
				if si < 4 {
					sb = movSubeBajaBoardOnly
				} else if si > 30 {
					sb = movSubeBajaAlightOnly
				}
				stopsFwd[si] = movStop{ID: id*100 + si, Lat: lat, Lon: lon, SubeBaja: sb}
				stopsRev[len(stopsFwd)-1-si] = movStop{ID: id*100 + si, Lat: lat, Lon: lon, SubeBaja: sb}
			}
			routeMap[id] = []movRoute{
				{LineID: id, Trayecto: 1, Stops: stopsFwd},
				{LineID: id, Trayecto: 2, Stops: stopsRev},
			}
		}
		return &movSnapshot{
			Lines:  lines,
			Static: &movStatic{Lines: lineMap, Routes: routeMap},
		}
	}

	const legsPerRun = 20000
	for _, numLines := range []int{7, 24} {
		snap := buildSnap(numLines)
		p := &movPoller{}
		p.snap.Store(snap)
		prev := movLive.Swap(p)

		b.Run(fmt.Sprintf("%d_lines_matching", numLines), func(b *testing.B) {
			b.ReportAllocs()
			code := fmt.Sprintf("C-%d", numLines)
			for b.Loop() {
				for range legsPerRun {
					_ = movLegAllowed(code, 41.40, 2.18, 41.56, 2.436)
				}
			}
		})

		b.Run(fmt.Sprintf("%d_lines_nonmatching", numLines), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				for range legsPerRun {
					_ = movLegAllowed("E99", 41.40, 2.18, 41.56, 2.436)
				}
			}
		})

		movLive.Store(prev)
	}
}

func TestMovPropagateUpstreamDelayGuards(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid)
	const lineID = 53 // speed = movDefaultSpeedKmh = 20 km/h (3 min/km)

	mkPollerWithSched := func(t *testing.T, upStop int, hhmm []string) *movPoller {
		t.Helper()
		p := &movPoller{
			dir:   t.TempDir(),
			sched: newMovSchedStore(t.TempDir()),
		}
		p.sched.record(upStop, []movStopETA{{LineID: lineID, Dest: "BCN", Sched: hhmm}}, now)
		return p
	}

	t.Run("live_expectedIso_fallback_blocks_cross_trip_graft", func(t *testing.T) {
		// Stop 200 at km 10, Stop 300 at km 20 -> distKm=10 -> estTravelMin=30.
		routes := []movRoute{{
			LineID: lineID, Trayecto: 1, Dest: "BCN",
			Stops: []movStop{
				{ID: 100, Name: "Stop A", Km: 0},
				{ID: 200, Name: "Stop B", Km: 10},
				{ID: 300, Name: "Stop C", Km: 20},
			},
		}}
		// Upstream bus scheduled 10:10 at Stop 200, arriving 10:18 (+8m).
		// estTargetSched at Stop 300 = 10:40.
		// Already-live dep at Stop 300 has NO aimedIso, only expectedIso=10:42 (dist 2m from 10:40).
		// Theoretical candidate is at 10:50 (bestErr=10m > 2m), so ownedByLive must block grafting.
		p := mkPollerWithSched(t, 200, []string{"10:10"})
		preds := map[[3]int]movPrediction{
			{lineID, 1, 200}: {LineID: lineID, Trayecto: 1, StopID: 200, EtaSec: []float64{18 * 60}, At: now},
		}
		liveNoAimed := O(
			"direction", "0",
			"isRealTime", true,
			"isTheoretical", false,
			"expectedIso", isoString(time.Date(2026, 12, 16, 10, 42, 0, 0, madrid).UnixMilli()),
		)
		theoNext := movTheoDep("BCN", "0", time.Date(2026, 12, 16, 10, 50, 0, 0, madrid), now)
		movPropagateUpstreamDelay(p, preds, lineID, 300, routes, []any{liveNoAimed, theoNext}, now)
		if !truthy(theoNext.Get("isTheoretical")) || jsString(theoNext.Get("delaySource")) == "upstream_propagated" {
			t.Fatalf("expected ownedByLive (via expectedIso fallback) to block grafting, got %s", toJSON(theoNext))
		}
	})

	t.Run("theoretical_movSchedTime_fallback_and_invalid_skip", func(t *testing.T) {
		routes := []movRoute{{
			LineID: lineID, Trayecto: 1, Dest: "BCN",
			Stops: []movStop{
				{ID: 100, Name: "Stop A", Km: 0},
				{ID: 200, Name: "Stop B", Km: 10},
				{ID: 300, Name: "Stop C", Km: 20},
			},
		}}
		p := mkPollerWithSched(t, 200, []string{"10:10"})
		preds := map[[3]int]movPrediction{
			{lineID, 1, 200}: {LineID: lineID, Trayecto: 1, StopID: 200, EtaSec: []float64{18 * 60}, At: now},
		}
		// Empty expectedIso -> falls back to movSchedTime("10:40", now).
		theoSchedOnly := O(
			"direction", "0",
			"isRealTime", false,
			"isTheoretical", true,
			"scheduledTime", "10:40",
		)
		theoBadSched := O(
			"direction", "0",
			"isRealTime", false,
			"isTheoretical", true,
			"scheduledTime", "not-a-time",
		)
		movPropagateUpstreamDelay(p, preds, lineID, 300, routes, []any{theoBadSched, theoSchedOnly}, now)
		if jsString(theoSchedOnly.Get("delaySource")) != "upstream_propagated" || theoSchedOnly.Num("delayMins") != 8 {
			t.Fatalf("expected movSchedTime fallback candidate to be upgraded with +8m, got %s", toJSON(theoSchedOnly))
		}
		if !truthy(theoBadSched.Get("isTheoretical")) {
			t.Fatalf("expected invalid scheduledTime candidate to remain untouched, got %s", toJSON(theoBadSched))
		}
	})

	t.Run("bestErr_guard_blocks_distant_trip_graft", func(t *testing.T) {
		routes := []movRoute{{
			LineID: lineID, Trayecto: 1, Dest: "BCN",
			Stops: []movStop{
				{ID: 100, Name: "Stop A", Km: 0},
				{ID: 200, Name: "Stop B", Km: 10},
				{ID: 300, Name: "Stop C", Km: 20},
			},
		}}
		// estTravelMin = 30 -> maxErr = max(15, 30*0.45) = 15m, maxSchedMin = 78m.
		// Candidate at 11:00 has schedDiffMin=50 (inside maxSchedMin), bestErr=20 > 15 -> blocked.
		p := mkPollerWithSched(t, 200, []string{"10:10"})
		preds := map[[3]int]movPrediction{
			{lineID, 1, 200}: {LineID: lineID, Trayecto: 1, StopID: 200, EtaSec: []float64{18 * 60}, At: now},
		}
		theoFar := movTheoDep("BCN", "0", time.Date(2026, 12, 16, 11, 0, 0, 0, madrid), now)
		movPropagateUpstreamDelay(p, preds, lineID, 300, routes, []any{theoFar}, now)
		if !truthy(theoFar.Get("isTheoretical")) || jsString(theoFar.Get("delaySource")) == "upstream_propagated" {
			t.Fatalf("expected bestErr guard to block grafting onto distant trip, got %s", toJSON(theoFar))
		}
	})

	t.Run("downstream_monotonicity_floor_clamps_arrival", func(t *testing.T) {
		// distKm = movDefaultSpeedKmh * 0.35 -> estTravelMin = 21m -> minTravel = 504s (8m24s).
		// upSched = 10:10, upAt = 10:15 (upDelay = +5m).
		// Target scheduled at 10:16 (schedDiffMin = 6m >= minSchedMin=2.35m, bestErr = 15m <= 15m).
		// Raw estAt = 10:16 + 5m = 10:21, which is before floorAt = upAt + 8m24s = 10:23:24.
		routes := []movRoute{{
			LineID: lineID, Trayecto: 1, Dest: "BCN",
			Stops: []movStop{
				{ID: 100, Name: "Stop A", Km: 0},
				{ID: 200, Name: "Stop B", Km: 10},
				{ID: 300, Name: "Stop C", Km: 10 + movDefaultSpeedKmh*0.35},
			},
		}}
		p := mkPollerWithSched(t, 200, []string{"10:10"})
		preds := map[[3]int]movPrediction{
			{lineID, 1, 200}: {LineID: lineID, Trayecto: 1, StopID: 200, EtaSec: []float64{15 * 60}, At: now},
		}
		theoClose := movTheoDep("BCN", "0", time.Date(2026, 12, 16, 10, 16, 0, 0, madrid), now)
		movPropagateUpstreamDelay(p, preds, lineID, 300, routes, []any{theoClose}, now)
		if jsString(theoClose.Get("delaySource")) != "upstream_propagated" {
			t.Fatalf("expected candidate to be upgraded, got %s", toJSON(theoClose))
		}
		if got := jsString(theoClose.Get("departureTime")); got != "10:23" {
			t.Fatalf("expected monotonicity floor departureTime=10:23, got %q (%s)", got, toJSON(theoClose))
		}
		if theoClose.Num("delayMins") != 7 {
			t.Fatalf("expected floored delayMins=7, got %v", theoClose.Get("delayMins"))
		}
	})
}

func TestMovStopDeparturesAndAmbGpsBranches(t *testing.T) {
	prevMov := movLive.Load()
	prevAmb := ambVehLive.Load()
	gcOnce.Do(func() {})
	prevGC := gcLoaded
	t.Cleanup(func() {
		movLive.Store(prevMov)
		ambVehLive.Store(prevAmb)
		gcLoaded = prevGC
	})

	now := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid)
	routes := []movRoute{
		{
			LineID: 53, Trayecto: 1, Dest: "BARCELONA",
			Stops: []movStop{
				{ID: 7100, Name: "Mataró Nord", Lat: 41.5400, Lon: 2.4400, Km: 0.0},
				{ID: 7101, Name: "Mataró Centre", Lat: 41.5300, Lon: 2.4300, Km: 2.0},
				{ID: 7102, Name: "Barcelona Nord", Lat: 41.5100, Lon: 2.4100, Km: 5.0, SubeBaja: movSubeBajaAlightOnly},
			},
		},
	}

	t.Run("amb_gps_stop_deps_branches", func(t *testing.T) {
		// nil ambVehLive -> nil
		ambVehLive.Store(nil)
		if deps, _ := movAmbGpsStopDeps(nil, 53, "C-10", 7101, routes, nil, nil, now); len(deps) != 0 {
			t.Fatalf("expected nil when ambVehLive is nil")
		}

		// Stale snapshot -> nil
		ap := &ambVehPoller{}
		ap.snap.Store(&ambVehSnapshot{At: now.Add(-ambVehMaxAge - time.Minute)})
		ambVehLive.Store(ap)
		if deps, _ := movAmbGpsStopDeps(nil, 53, "C-10", 7101, routes, nil, nil, now); len(deps) != 0 {
			t.Fatalf("expected nil for stale ambVeh snapshot")
		}

		// Mix of vehicles: stale obs, origin layover, passed stop, valid with Dir mismatch (nearest-route fallback), duplicate claimed.
		ap.snap.Store(&ambVehSnapshot{
			At: now,
			ByLine: map[string][]ambVeh{
				ambNormLine("C-10"): {
					{VehID: "V_STALE", Dir: 1, Lat: 41.535, Lon: 2.435, ObservedAt: now.Add(-ambVehMaxAge - time.Second)},
					{VehID: "V_LAYOVER", Dir: 1, Lat: 41.5400, Lon: 2.4400, ObservedAt: now, MoveAt: now.Add(-5 * time.Minute)},
					{VehID: "V_PASSED", Dir: 1, Lat: 41.5150, Lon: 2.4150, ObservedAt: now},
					{VehID: "V_VALID", Dir: 99, Lat: 41.5350, Lon: 2.4350, SpeedKmh: 5, ObservedAt: now}, // Dir 99 -> nearest-route fallback, speed clamped to default
				},
			},
		})
		deps, claimed := movAmbGpsStopDeps(nil, 53, "C-10", 7101, routes, nil, nil, now)
		if len(deps) != 1 || len(claimed) != 1 {
			t.Fatalf("expected 1 AMB GPS departure, got deps=%d claimed=%d (%s)", len(deps), len(claimed), toJSON(deps))
		}
		d0 := deps[0].(*Obj)
		if jsString(d0.Get("vehicleId")) != "V_VALID" || jsString(d0.Get("etaSource")) != "amb_gps" || truthy(d0.Get("isRealTime")) || !truthy(d0.Get("isEstimated")) || truthy(d0.Get("isTheoretical")) {
			t.Fatalf("unexpected AMB GPS dep: %s", toJSON(d0))
		}
		// Calling again with claimed suppresses duplicate.
		deps2, _ := movAmbGpsStopDeps(nil, 53, "C-10", 7101, routes, nil, claimed, now)
		if len(deps2) != 0 {
			t.Fatalf("expected already-claimed AMB GPS dep to be suppressed, got %d", len(deps2))
		}
	})

	t.Run("stop_departures_snapshot_sched_and_drop_only", func(t *testing.T) {
		ambVehLive.Store(nil)
		gcLoaded = nil
		// Poller whose client returns 500 so movFetchStopLive fails and falls back to snapshot + sched.
		p := &movPoller{
			lineIDs: []int{53},
			dir:     t.TempDir(),
			baseURL: "http://127.0.0.1:1",
			client: &http.Client{Transport: movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				return movResp(http.StatusInternalServerError, "", nil), nil
			})},
			guard:          newUpstreamBackoff(),
			sched:          newMovSchedStore(t.TempDir()),
			preds:          map[[3]int]movPrediction{},
			throttledUntil: time.Now().Add(time.Minute),
		}
		p.sched.record(7101, []movStopETA{{LineID: 53, Dest: "BARCELONA", Sched: []string{"10:25"}}}, now)
		static := &movStatic{
			FetchedAt: now,
			Lines:     map[int]movLine{53: {ID: 53, Code: "C-10"}},
			Routes:    map[int][]movRoute{53: routes},
		}
		p.snap.Store(&movSnapshot{
			Lines:  []int{53},
			Static: static,
			Preds: map[[3]int]movPrediction{
				{53, 1, 7101}: {LineID: 53, Trayecto: 1, StopID: 7101, EtaSec: []float64{-120, 300}, At: now.Add(-10 * time.Second)},
			},
		})
		movLive.Store(p)

		// Stop 7101: gets snapshot live dep (300s-10s = 290s) + sched 10:25 theoretical dep.
		res := movStopDepartures(context.Background(), rtLineStop{ID: "7101", Name: "Mataró Centre"}, "C-10", "0", now)
		deps := res.Arr("departures")
		if len(deps) != 2 {
			t.Fatalf("expected 2 departures (1 snapshot live + 1 sched), got %d: %s", len(deps), toJSON(res))
		}
		if !truthy(deps[0].(*Obj).Get("isRealTime")) || !truthy(deps[1].(*Obj).Get("isTheoretical")) {
			t.Fatalf("expected [live, theoretical], got %s", toJSON(deps))
		}

		// Drop-off-only terminus 7102 for direction "0": no departures fabricated.
		resDrop := movStopDepartures(context.Background(), rtLineStop{ID: "7102", Name: "Barcelona Nord"}, "C-10", "0", now)
		if len(resDrop.Arr("departures")) != 0 {
			t.Fatalf("expected 0 departures at drop-off-only terminus, got %s", toJSON(resDrop))
		}
	})
}

func makeSyntheticMovGencat(lineCode string, movLineID, movStopA, movStopB int, depHHMMSS []string) *gcData {
	g := &gcData{
		Lines: []gcLine{{
			Code:     lineCode,
			GtfsCode: lineCode,
			Name:     "Synthetic " + lineCode,
			Directions: []gcDir{{
				DirectionID: 0,
				Headsign:    "Barcelona",
				Stops: []gcStop{
					{ID: "GTFS_A", Code: fmt.Sprintf("%d", movStopA), Name: "Origin A", Lat: 41.5400, Lon: 2.4400},
					{ID: "GTFS_B", Code: fmt.Sprintf("%d", movStopB), Name: "Mid B", Lat: 41.5300, Lon: 2.4300},
					{ID: "GTFS_C", Code: "9990", Name: "Terminus C", Lat: 41.5100, Lon: 2.4100},
				},
				Patterns: []gcPattern{{Trips: len(depHHMMSS), Stops: []int{0, 1, 2}}},
				Trips:    make([]gcTrip, 0, len(depHHMMSS)),
			}},
		}},
		Services: map[string]gcService{
			"1": {Days: [7]int{1, 1, 1, 1, 1, 1, 1}, Start: "20260101", End: "20271231"},
		},
	}
	g.Crosswalk.LineIds = map[string]int{lineCode: movLineID}
	g.Crosswalk.Stops = map[string]struct {
		Gtfs string `json:"gtfs"`
		Code string `json:"code"`
	}{
		fmt.Sprintf("%d", movStopA): {Gtfs: "GTFS_A", Code: fmt.Sprintf("%d", movStopA)},
		fmt.Sprintf("%d", movStopB): {Gtfs: "GTFS_B", Code: fmt.Sprintf("%d", movStopB)},
	}
	for _, ts := range depHHMMSS {
		g.Lines[0].Directions[0].Trips = append(g.Lines[0].Directions[0].Trips, gcTrip{
			Service: json.Number("1"),
			Pattern: 0,
			Times:   []string{ts, ts, "23:59:00"},
		})
	}
	g.index()
	return g
}

func TestMovLineBusesAttributionAndFormatting(t *testing.T) {
	prevMov := movLive.Load()
	prevAmb := ambVehLive.Load()
	gcOnce.Do(func() {})
	prevGC := gcLoaded
	t.Cleanup(func() {
		movLive.Store(prevMov)
		ambVehLive.Store(prevAmb)
		gcLoaded = prevGC
	})
	gcLoaded = nil

	now := time.Date(2026, 12, 16, 11, 0, 0, 0, madrid)

	// Nil movLive -> empty slice.
	movLive.Store(nil)
	if got := movLineBuses("C-10", "both", now); len(got) != 0 {
		t.Fatalf("nil movLive: got %d buses, want 0", len(got))
	}

	// Non-nil poller with nil snap -> empty slice.
	pEmpty := &movPoller{}
	movLive.Store(pEmpty)
	if got := movLineBuses("C-10", "both", now); len(got) != 0 {
		t.Fatalf("nil snap: got %d buses, want 0", len(got))
	}

	rtC10Dir0 := movRoute{
		LineID: 53, Trayecto: 1, Dest: "BARCELONA",
		Stops: []movStop{
			{ID: 7100, Name: "Mataró", Lat: 41.5400, Lon: 2.4400, Km: 0.0},
			{ID: 7101, Name: "Premià", Lat: 41.4900, Lon: 2.3600, Km: 10.0},
			{ID: 7102, Name: "Barcelona", Lat: 41.4400, Lon: 2.2500, Km: 20.0},
		},
	}
	rtC10Dir1 := movRoute{
		LineID: 53, Trayecto: 2, Dest: "MATARÓ",
		Stops: []movStop{
			{ID: 7102, Name: "Barcelona", Lat: 41.4400, Lon: 2.2500, Km: 0.0},
			{ID: 7101, Name: "Premià", Lat: 41.4900, Lon: 2.3600, Km: 10.0},
			{ID: 7100, Name: "Mataró", Lat: 41.5400, Lon: 2.4400, Km: 20.0},
		},
	}
	rtC30Dir0 := movRoute{
		LineID: 59, Trayecto: 1, Dest: "VILASSAR",
		Stops: []movStop{
			{ID: 8100, Name: "Mataró", Lat: 41.5400, Lon: 2.4400, Km: 0.0},
			{ID: 8101, Name: "Vilassar", Lat: 41.5000, Lon: 2.3900, Km: 6.0},
		},
	}
	static := &movStatic{
		FetchedAt: now,
		Lines: map[int]movLine{
			53: {ID: 53, Code: "C-10"},
			59: {ID: 59, Code: "C-30"},
		},
		Routes: map[int][]movRoute{
			53: {rtC10Dir0, rtC10Dir1},
			59: {rtC30Dir0},
		},
	}

	// Set up poller with predictions for C-10 dir1 (estimated moventis.es bus) and C-30 (to test lineCode skip).
	p := &movPoller{
		lineIDs: []int{53, 59},
		preds: map[[3]int]movPrediction{
			{53, 2, 7100}: {LineID: 53, Trayecto: 2, StopID: 7100, EtaSec: []float64{300}, At: now},
			{59, 1, 8101}: {LineID: 59, Trayecto: 1, StopID: 8101, EtaSec: []float64{180}, At: now},
		},
	}
	p.snap.Store(&movSnapshot{Lines: []int{53, 59}, Static: static, Preds: p.preds})
	movLive.Store(p)

	latLive, lonLive, _ := movAt(rtC10Dir0, 4.0)
	latExtrap, lonExtrap, _ := movAt(rtC10Dir0, 14.0)
	ap := &ambVehPoller{}
	ap.snap.Store(&ambVehSnapshot{
		At: now,
		ByLine: map[string][]ambVeh{
			"c10": {
				// Measured GPS bus whose VehID has trailing line code " C-10" to verify suffix stripping.
				{Line: "C-10", Dir: 1, Lat: latLive, Lon: lonLive, VehID: "1102 C-10", ObservedAt: now, SpeedKmh: 30},
				// Extrapolated GPS bus (observed 3m ago, > ambVehMaxAge but <= ambVehCarryMax).
				{Line: "C-10", Dir: 1, Lat: latExtrap, Lon: lonExtrap, VehID: "1103c-10", ObservedAt: now.Add(-3 * time.Minute), MoveAt: now.Add(-3 * time.Minute), SpeedKmh: 28},
			},
		},
	})
	ambVehLive.Store(ap)

	// Query both directions of C-10: should return 3 buses (1 measured GPS, 1 extrapolated GPS, 1 moventis.es estimated) and skip C-30.
	allBuses := movLineBuses("C-10", "both", now)
	if len(allBuses) != 3 {
		t.Fatalf("movLineBuses(C-10, both): want 3 buses, got %d: %s", len(allBuses), toJSON(allBuses))
	}

	bySource := map[string]*Obj{}
	for _, raw := range allBuses {
		o := raw.(*Obj)
		if jsString(o.Get("lineId")) != movAgencyID+":C-10" {
			t.Fatalf("unexpected lineId: %v", o.Get("lineId"))
		}
		if truthy(o.Get("isGhostVehicle")) {
			t.Fatalf("isGhostVehicle must be false: %s", toJSON(o))
		}
		bySource[jsString(o.Get("positionSource"))] = o
	}

	// Table-driven verification of all three attribution/badge/formatting branches.
	cases := []struct {
		src           string
		wantRef       string
		wantDir       string
		wantBadge     string
		wantFormatted string
		wantAgency    string
		wantAttr      string
	}{
		{
			src:           "operator_gps",
			wantRef:       "1102",
			wantDir:       "0",
			wantBadge:     "Posició GPS",
			wantFormatted: "Posició en temps real",
			wantAgency:    movOperator.Name,
			wantAttr:      movAttributionText() + " · " + ambGpsAttribution,
		},
		{
			src:           "gps_extrapolated",
			wantRef:       "1103",
			wantDir:       "0",
			wantBadge:     "Posició estimada (GPS)",
			wantFormatted: "Posició estimada (últim GPS)",
			wantAgency:    movOperator.Name,
			wantAttr:      movAttributionText() + " · " + ambGpsAttribution,
		},
		{
			src:           "stop_predictions",
			wantRef:       "",
			wantDir:       "1",
			wantBadge:     "Posició estimada",
			wantFormatted: "Posició estimada",
			wantAgency:    movOperator.Name,
			wantAttr:      movAttributionText(),
		},
	}
	for _, tc := range cases {
		t.Run(tc.src, func(t *testing.T) {
			o := bySource[tc.src]
			if o == nil {
				t.Fatalf("missing bus for positionSource=%q in %s", tc.src, toJSON(allBuses))
			}
			if tc.wantRef == "" {
				if o.Has("vehicleRef") && o.Get("vehicleRef") != nil {
					t.Errorf("vehicleRef = %v, want absent/nil", o.Get("vehicleRef"))
				}
			} else if got := jsString(o.Get("vehicleRef")); got != tc.wantRef {
				t.Errorf("vehicleRef = %q, want %q", got, tc.wantRef)
			}
			if got := jsString(o.Get("direction")); got != tc.wantDir {
				t.Errorf("direction = %q, want %q", got, tc.wantDir)
			}
			if got := jsString(o.Get("delayStatus")); got != "unknown" {
				t.Errorf("delayStatus = %q, want unknown", got)
			}
			if o.Get("delayMinutes") != nil {
				t.Errorf("delayMinutes = %v, want nil", o.Get("delayMinutes"))
			}
			if got := jsString(o.Get("delayBadgeText")); got != tc.wantBadge {
				t.Errorf("delayBadgeText = %q, want %q", got, tc.wantBadge)
			}
			if got := jsString(o.Get("delayFormatted")); got != tc.wantFormatted {
				t.Errorf("delayFormatted = %q, want %q", got, tc.wantFormatted)
			}
			if got := jsString(o.Get("agency")); got != tc.wantAgency {
				t.Errorf("agency = %q, want %q", got, tc.wantAgency)
			}
			if got := jsString(o.Get("attribution")); got != tc.wantAttr {
				t.Errorf("attribution = %q, want %q", got, tc.wantAttr)
			}
		})
	}

	// Direction filter: direction="1" returns only the dir 1 moventis.es estimated bus (filters out dir 0 buses).
	dir1Only := movLineBuses("C-10", "1", now)
	if len(dir1Only) != 1 || jsString(dir1Only[0].(*Obj).Get("direction")) != "1" {
		t.Fatalf("movLineBuses(C-10, 1): want 1 dir-1 bus, got %s", toJSON(dir1Only))
	}

	// Verify cloneMovStopETAs empty slice and non-nil Accessible deep copy.
	if got := cloneMovStopETAs(nil); got != nil {
		t.Fatalf("cloneMovStopETAs(nil) = %v, want nil", got)
	}
	accTrue := true
	cloned := cloneMovStopETAs([]movStopETA{{LineID: 53, EtaSec: []float64{60}, Accessible: []*bool{&accTrue, nil}}})
	accTrue = false
	if len(cloned) != 1 || len(cloned[0].Accessible) != 2 || cloned[0].Accessible[0] == nil || !*cloned[0].Accessible[0] || cloned[0].Accessible[1] != nil {
		t.Fatalf("cloneMovStopETAs did not deep-copy Accessible: %+v", cloned)
	}
}

func TestMovMatchRouteSchedTimeInferAndDelayEdgeCases(t *testing.T) {
	gcOnce.Do(func() {})
	prevGC := gcLoaded
	t.Cleanup(func() { gcLoaded = prevGC })

	t.Run("movMatchRoute_edge_cases", func(t *testing.T) {
		routes := []movRoute{
			{LineID: 53, Trayecto: 1, Dest: ""},
			{LineID: 53, Trayecto: 2, Dest: "BCN"},
			{LineID: 53, Trayecto: 3, Dest: "MATARÓ"},
		}
		// Empty destination -> default "0".
		if dir, label := movMatchRoute(routes, ""); dir != "0" || label != "" {
			t.Errorf("empty dest: got (%q, %q), want (0, \"\")", dir, label)
		}
		// "ORIGIN - DEST" where destSide ("DESCONEGUT") misses but full string contains "BCN" -> fallback hits full dest.
		if dir, _ := movMatchRoute(routes, "BCN - DESCONEGUT"); dir != "1" {
			t.Errorf("full-string fallback: got dir=%q, want 1", dir)
		}
		// Completely unmatched destination -> returns ("0", movCleanDest(dest, nil)).
		if dir, label := movMatchRoute(routes, "SABADELL"); dir != "0" || label != "Sabadell" {
			t.Errorf("unmatched dest: got (%q, %q), want (0, Sabadell)", dir, label)
		}
	})

	t.Run("movSchedTime_rollover_and_window", func(t *testing.T) {
		lateNight := time.Date(2026, 12, 16, 23, 50, 0, 0, madrid)
		// Invalid HH:MM format.
		if _, ok := movSchedTime("invalid", lateNight); ok {
			t.Errorf("expected invalid string to fail")
		}
		// Midnight rollover: 00:15 is 25m after 23:50 on the next day.
		got, ok := movSchedTime("00:15", lateNight)
		want := time.Date(2026, 12, 17, 0, 15, 0, 0, madrid)
		if !ok || !got.Equal(want) {
			t.Errorf("midnight rollover: got (%v, %v), want (%v, true)", got, ok, want)
		}
		// Out of window (> 180m ahead and < -2m behind).
		if _, ok := movSchedTime("03:30", lateNight); ok {
			t.Errorf("expected >180m ahead to return false")
		}
		if _, ok := movSchedTime("23:40", lateNight); ok {
			t.Errorf("expected <-2m behind to return false")
		}
	})

	t.Run("movInferPriorSched_guards", func(t *testing.T) {
		now := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)
		// Unparseable + out-of-window (< -2m and > 6h) leaves < 2 valid times -> false.
		if _, ok := movInferPriorSched([]string{"bad", "11:50", "19:00", "12:30"}, now.Add(5*time.Minute), now); ok {
			t.Errorf("expected <2 valid times to fail")
		}
		// Duplicate times collapse to < 2 unique -> false.
		if _, ok := movInferPriorSched([]string{"12:30", "12:30"}, now.Add(5*time.Minute), now); ok {
			t.Errorf("expected duplicate times to fail")
		}
		// Headway < 10m -> false; headway > 185m -> false.
		if _, ok := movInferPriorSched([]string{"12:30", "12:35"}, now.Add(5*time.Minute), now); ok {
			t.Errorf("expected headway < 10m to fail")
		}
		if _, ok := movInferPriorSched([]string{"12:30", "15:40"}, now.Add(5*time.Minute), now); ok {
			t.Errorf("expected headway > 185m to fail")
		}
		// expected not before t0 - movDelayMaxEarly -> false.
		if _, ok := movInferPriorSched([]string{"12:30", "13:00"}, time.Date(2026, 12, 16, 12, 28, 0, 0, madrid), now); ok {
			t.Errorf("expected expected >= t0-movDelayMaxEarly to fail")
		}
		// prev after now (t0=12:40, t1=13:00 -> h=20m, prev=12:20 > 12:00) -> false.
		if _, ok := movInferPriorSched([]string{"12:40", "13:00"}, now.Add(5*time.Minute), now); ok {
			t.Errorf("expected prev > now to fail")
		}
		// delay < 1m (t0=12:20, t1=12:50 -> prev=11:50, expected=11:50:30 -> delay=30s < 1m) -> false.
		if _, ok := movInferPriorSched([]string{"12:20", "12:50"}, time.Date(2026, 12, 16, 11, 50, 30, 0, madrid), now); ok {
			t.Errorf("expected delay < 1m to fail")
		}
		// delay > movStopMatchLate (t0=12:10, t1=13:10 -> prev=11:10, expected=12:00 -> delay=50m > 45m) -> false.
		if _, ok := movInferPriorSched([]string{"12:10", "13:10"}, now, now); ok {
			t.Errorf("expected delay > movStopMatchLate to fail")
		}
		// Midnight rollover in movInferPriorSched: now=23:50, sched=["00:10", "00:40"] -> prev=23:40, expected=23:55 -> +15m.
		lateNow := time.Date(2026, 12, 16, 23, 50, 0, 0, madrid)
		prev, ok := movInferPriorSched([]string{"00:10", "00:40"}, lateNow.Add(5*time.Minute), lateNow)
		wantPrev := time.Date(2026, 12, 16, 23, 40, 0, 0, madrid)
		if !ok || !prev.Equal(wantPrev) {
			t.Errorf("midnight rollover infer: got (%v, %v), want (%v, true)", prev, ok, wantPrev)
		}
	})

	t.Run("movEstimateDelay_gencat_gtfs_lookup", func(t *testing.T) {
		now := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid)
		routes := []movRoute{{
			LineID: 53, Trayecto: 1, Dest: "BARCELONA",
			Stops: []movStop{
				{ID: 7100, Name: "Origin A", Lat: 41.5400, Lon: 2.4400, Km: 0},
				{ID: 7101, Name: "Mid B", Lat: 41.5300, Lon: 2.4300, Km: 2},
			},
		}}
		gcLoaded = makeSyntheticMovGencat("C-10", 53, 7100, 7101, []string{"10:05:00", "10:50:00"})
		expected := time.Date(2026, 12, 16, 10, 12, 0, 0, madrid) // +7 min late vs 10:05
		matched, hasMatch, schedTime, aimedIso, delayMins, delayStatus, _, delaySource := movEstimateDelay(nil, 53, 7101, "0", routes, expected, now, nil)
		if !hasMatch || matched.IsZero() {
			t.Fatalf("expected gencat GTFS delay match, got hasMatch=%v", hasMatch)
		}
		if schedTime != "10:05" || aimedIso == nil || jsNumber(delayMins) != 7 || delayStatus != "delayed" || delaySource != "timetable" {
			t.Fatalf("unexpected gencat delay result: sched=%v aimed=%v mins=%v status=%s src=%s", schedTime, aimedIso, delayMins, delayStatus, delaySource)
		}
	})

	t.Run("movSnapshotPreds_fallback", func(t *testing.T) {
		snapPreds := map[[3]int]movPrediction{
			{53, 1, 7100}: {LineID: 53, Trayecto: 1, StopID: 7100, EtaSec: []float64{120}},
		}
		if got := movSnapshotPreds(nil, &movSnapshot{Preds: snapPreds}); len(got) != 1 || got[[3]int{53, 1, 7100}].EtaSec[0] != 120 {
			t.Fatalf("nil poller with snap: got %+v", got)
		}
		if got := movSnapshotPreds(nil, nil); got != nil {
			t.Fatalf("nil poller and nil snap: got %+v, want nil", got)
		}
	})
}

func TestMovStopDeparturesFallbacksAndAmbGpsEdgeCases(t *testing.T) {
	prevMov := movLive.Load()
	prevAmb := ambVehLive.Load()
	gcOnce.Do(func() {})
	prevGC := gcLoaded
	t.Cleanup(func() {
		movLive.Store(prevMov)
		ambVehLive.Store(prevAmb)
		gcLoaded = prevGC
	})
	resetMovOnDemandCache(t)

	now := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid)
	rtDir0 := movRoute{
		LineID: 53, Trayecto: 1, Dest: "BARCELONA",
		Stops: []movStop{
			{ID: 7100, Name: "Origin A", Lat: 41.5400, Lon: 2.4400, Km: 0.0},
			{ID: 7101, Name: "Mid B", Lat: 41.5300, Lon: 2.4300, Km: 2.0},
			{ID: 7102, Name: "Terminus C", Lat: 41.5100, Lon: 2.4100, Km: 5.0, SubeBaja: movSubeBajaAlightOnly},
		},
	}
	rtDir1 := movRoute{
		LineID: 53, Trayecto: 2, Dest: "MATARÓ",
		Stops: []movStop{
			{ID: 7102, Name: "Terminus C", Lat: 41.5100, Lon: 2.4100, Km: 0.0},
			{ID: 7101, Name: "Mid B", Lat: 41.5300, Lon: 2.4300, Km: 3.0},
			{ID: 7100, Name: "Origin A", Lat: 41.5400, Lon: 2.4400, Km: 5.0},
		},
	}
	routes := []movRoute{rtDir0, rtDir1}

	newOfflinePoller := func(static *movStatic, preds map[[3]int]movPrediction) *movPoller {
		p := &movPoller{
			lineIDs: []int{59, 53},
			dir:     t.TempDir(),
			baseURL: "http://127.0.0.1:1",
			client: &http.Client{Transport: movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				return movResp(http.StatusInternalServerError, "", nil), nil
			})},
			guard:          newUpstreamBackoff(),
			sched:          newMovSchedStore(t.TempDir()),
			preds:          preds,
			throttledUntil: time.Now().Add(time.Minute),
		}
		p.snap.Store(&movSnapshot{Lines: []int{59, 53}, Static: static, Preds: preds})
		return p
	}

	static := &movStatic{
		FetchedAt: now,
		Lines: map[int]movLine{
			59: {ID: 59, Code: "C-30"},
			53: {ID: 53, Code: "C-10"},
		},
		Routes: map[int][]movRoute{
			59: {{LineID: 59, Trayecto: 1, Dest: "OTHER", Stops: []movStop{{ID: 8888, Name: "Other", Km: 0}}}},
			53: routes,
		},
	}

	t.Run("gencat_timetable_fallback_boardable_vs_drop_only", func(t *testing.T) {
		ambVehLive.Store(nil)
		gcLoaded = makeSyntheticMovGencat("C-10", 53, 7100, 7101, []string{"10:15:00", "11:00:00"})
		p := newOfflinePoller(static, map[[3]int]movPrediction{})
		movLive.Store(p)

		// Unknown stop ID on C-10 -> empty departures.
		resUnknown := movStopDepartures(context.Background(), rtLineStop{ID: "999999", Name: "Unknown"}, "C-10", "0", now)
		if len(resUnknown.Arr("departures")) != 0 {
			t.Fatalf("expected 0 departures for unknown stop, got %s", toJSON(resUnknown))
		}

		// Boardable stop 7101 in dir "0" gets Generalitat theoretical departures and clears note.
		resBoard := movStopDepartures(context.Background(), rtLineStop{ID: "7101", Name: "Mid B"}, "C-10", "0", now)
		deps := resBoard.Arr("departures")
		if len(deps) != 2 {
			t.Fatalf("expected 2 gencat fallback departures at boardable stop 7101, got %d: %s", len(deps), toJSON(resBoard))
		}
		if resBoard.Get("note") != nil {
			t.Fatalf("expected note=nil when gencat fallback supplies departures, got %v", resBoard.Get("note"))
		}
		if !truthy(deps[0].(*Obj).Get("isTheoretical")) || jsString(deps[0].(*Obj).Get("departureTime")) != "10:15" {
			t.Fatalf("unexpected first gencat dep: %s", toJSON(deps[0]))
		}

		// Drop-off-only terminus 7102 in dir "0" suppresses Generalitat fallback.
		resDrop := movStopDepartures(context.Background(), rtLineStop{ID: "7102", Name: "Terminus C"}, "C-10", "0", now)
		if len(resDrop.Arr("departures")) != 0 {
			t.Fatalf("expected 0 departures at drop-off-only terminus 7102, got %s", toJSON(resDrop))
		}
	})

	t.Run("amb_gps_fallback_and_turnaround_delay_annotation", func(t *testing.T) {
		gcLoaded = nil
		p := newOfflinePoller(static, map[[3]int]movPrediction{})
		// Record scheduled return departure at 10:05 on dir "1" (from Terminus C 7102 -> Mataró).
		p.sched.record(7102, []movStopETA{{LineID: 53, Dest: "MATARÓ", Sched: []string{"10:05"}}}, now)
		movLive.Store(p)

		// Place an AMB GPS bus on dir 0 (Trayecto 1) at km 1.0 heading to Terminus C (km 5.0).
		// At 30 km/h (default speed), remaining 4.0 km -> ~8 min to terminus (10:08) + 2 min dwell = 10:10 -> +5 min turnaround delay on 10:05!
		latBus, lonBus, _ := movAt(rtDir0, 1.0)
		ap := &ambVehPoller{}
		ap.snap.Store(&ambVehSnapshot{
			At: now,
			ByLine: map[string][]ambVeh{
				"c10": {{Line: "C-10", Dir: 1, Lat: latBus, Lon: lonBus, VehID: "1108", ObservedAt: now, SpeedKmh: 30}},
			},
		})
		ambVehLive.Store(ap)

		// 1. At Mid B (7101) in dir "0": AMB GPS fallback injects an estimated amb_gps departure.
		resGps := movStopDepartures(context.Background(), rtLineStop{ID: "7101", Name: "Mid B"}, "C-10", "0", now)
		gpsDeps := resGps.Arr("departures")
		if len(gpsDeps) != 1 || jsString(gpsDeps[0].(*Obj).Get("etaSource")) != "amb_gps" || truthy(gpsDeps[0].(*Obj).Get("isRealTime")) || !truthy(gpsDeps[0].(*Obj).Get("isEstimated")) || truthy(gpsDeps[0].(*Obj).Get("isTheoretical")) || resGps.Get("note") != nil {
			t.Fatalf("expected 1 estimated amb_gps departure with cleared note, got %s", toJSON(resGps))
		}

		// 2. At Terminus C (7102) in dir "1": no dir-1 bus, incoming dir-0 bus annotates 10:05 with turnaroundDelayMins.
		resTurn := movStopDepartures(context.Background(), rtLineStop{ID: "7102", Name: "Terminus C"}, "C-10", "1", now)
		turnDeps := resTurn.Arr("departures")
		if len(turnDeps) != 1 {
			t.Fatalf("expected 1 theoretical dep at 7102 dir 1, got %s", toJSON(resTurn))
		}
		d0 := turnDeps[0].(*Obj)
		if !truthy(d0.Get("isTheoretical")) || jsString(d0.Get("turnaroundSource")) != "opposite_direction_gps" || d0.Num("turnaroundDelayMins") < 2 {
			t.Fatalf("expected turnaround delay annotation on theoretical dep, got %s", toJSON(d0))
		}
	})

	t.Run("movAmbGpsStopDeps_zero_obs_speed_clamp_and_skips", func(t *testing.T) {
		gcLoaded = nil
		ap := &ambVehPoller{}
		// Empty line lookup -> nil.
		ap.snap.Store(&ambVehSnapshot{At: now, ByLine: map[string][]ambVeh{"c30": {{Line: "C-30", Dir: 1}}}})
		ambVehLive.Store(ap)
		if deps, _ := movAmbGpsStopDeps(nil, 53, "C-10", 7102, routes, nil, nil, now); len(deps) != 0 {
			t.Fatalf("expected nil when line absent from ByLine")
		}

		// Route with < 2 stops and stop not on route.
		shortRoute := movRoute{LineID: 53, Trayecto: 3, Dest: "SHORT", Stops: []movStop{{ID: 7102, Lat: 41.51, Lon: 2.41, Km: 0}}}
		noStopRoute := movRoute{LineID: 53, Trayecto: 4, Dest: "NOSTOP", Stops: []movStop{
			{ID: 9001, Lat: 41.60, Lon: 2.50, Km: 0},
			{ID: 9002, Lat: 41.61, Lon: 2.51, Km: 2},
		}}
		longRoute := movRoute{LineID: 53, Trayecto: 5, Dest: "LONG", Stops: []movStop{
			{ID: 7100, Lat: 41.5400, Lon: 2.4400, Km: 0},
			{ID: 7101, Lat: 41.5300, Lon: 2.4300, Km: 2},
			{ID: 7102, Lat: 41.5100, Lon: 2.4100, Km: 60}, // > 90 min at 18 km/h
		}}
		allRoutes := []movRoute{rtDir0, shortRoute, noStopRoute, longRoute}

		latMid, lonMid, _ := movAt(rtDir0, 0.5)
		latAtStop, lonAtStop, _ := movAt(rtDir0, 5.0)
		ap.snap.Store(&ambVehSnapshot{
			At: now.Add(-15 * time.Second),
			ByLine: map[string][]ambVeh{
				"c10": {
					// Short route (< 2 stops) -> skipped.
					{Line: "C-10", Dir: 3, Lat: 41.51, Lon: 2.41, VehID: "V_SHORT", ObservedAt: now},
					// Route without target stop 7102 -> skipped.
					{Line: "C-10", Dir: 4, Lat: 41.60, Lon: 2.50, VehID: "V_NOSTOP", ObservedAt: now},
					// Off-route (> 2 km from rtDir0) -> movKmNear fails -> skipped.
					{Line: "C-10", Dir: 1, Lat: 42.10, Lon: 3.10, VehID: "V_OFF", ObservedAt: now},
					// Long route: remKm=59.5 km at 18 km/h -> etaSec > 90*60 -> skipped.
					{Line: "C-10", Dir: 5, Lat: 41.5400, Lon: 2.4400, VehID: "V_FAR_ETA", SpeedKmh: 15, ObservedAt: now},
					// Zero ObservedAt (falls back to asnap.At), stopsBetween > 0 (passes 7101), speed 60 clamped to 50.
					{Line: "C-10", Dir: 1, Lat: latMid, Lon: lonMid, VehID: "V_ZERO_OBS", SpeedKmh: 60},
					// At stop with age=15s -> raw etaSec < 0 clamped to 0.
					{Line: "C-10", Dir: 1, Lat: latAtStop, Lon: lonAtStop, VehID: "V_CLAMP0", SpeedKmh: 25},
				},
			},
		})
		deps, _ := movAmbGpsStopDeps(nil, 53, "C-10", 7102, allRoutes, nil, nil, now)
		if len(deps) != 2 {
			t.Fatalf("expected 2 valid AMB GPS deps (V_ZERO_OBS + V_CLAMP0), got %d: %s", len(deps), toJSON(deps))
		}
		var sawZeroObs, sawClamp0 bool
		for _, raw := range deps {
			o := raw.(*Obj)
			switch jsString(o.Get("vehicleId")) {
			case "V_ZERO_OBS":
				sawZeroObs = true
				if o.Num("predictionAgeSec") != 15 {
					t.Errorf("V_ZERO_OBS predictionAgeSec = %v, want 15 (from asnap.At)", o.Get("predictionAgeSec"))
				}
			case "V_CLAMP0":
				sawClamp0 = true
				if o.Num("minutesAway") != 0 {
					t.Errorf("V_CLAMP0 minutesAway = %v, want 0", o.Get("minutesAway"))
				}
			}
		}
		if !sawZeroObs || !sawClamp0 {
			t.Fatalf("expected both V_ZERO_OBS and V_CLAMP0 in %s", toJSON(deps))
		}
	})

	t.Run("movDropOnlyDirs_and_accessible_live_dep", func(t *testing.T) {
		dropRoutes := []movRoute{
			{LineID: 53, Trayecto: 1, Dest: "SHORT", Stops: []movStop{{ID: 7101}}},
			{LineID: 53, Trayecto: 2, Dest: "BCN", Stops: []movStop{
				{ID: 7100, SubeBaja: 1},
				{ID: 7101, SubeBaja: movSubeBajaAlightOnly},
				{ID: 7102, SubeBaja: 1},
			}},
		}
		dropDirs, hasBoard := movDropOnlyDirs(dropRoutes, 7101)
		if !dropDirs["1"] || hasBoard {
			t.Fatalf("expected dir 1 alight-only at mid-route stop 7101, got dropDirs=%v hasBoard=%v", dropDirs, hasBoard)
		}

		acc := true
		etas := []movStopETA{{LineID: 53, Dest: "BCN", EtaSec: []float64{120}, Accessible: []*bool{&acc}}}
		deps, _ := movBuildLiveAndSchedDeps(nil, 53, 7100, dropRoutes, etas, 0, now)
		if len(deps) != 1 || !truthy(deps[0].(*Obj).Get("accessible")) {
			t.Fatalf("expected accessible=true on movLiveDep, got %s", toJSON(deps))
		}
	})
}

func buildMovMultiLineFixture(numLines int, now time.Time) (*movPoller, *ambVehPoller, []string) {
	lines := make(map[int]movLine, numLines)
	routes := make(map[int][]movRoute, numLines)
	lineIDs := make([]int, 0, numLines)
	codes := make([]string, 0, numLines)
	preds := make(map[[3]int]movPrediction, numLines*16)
	ambByLine := make(map[string][]ambVeh, numLines/2)

	for i := 0; i < numLines; i++ {
		id := 5001 + i
		code := fmt.Sprintf("M-%d", i+1)
		lineIDs = append(lineIDs, id)
		codes = append(codes, code)
		lines[id] = movLine{ID: id, Code: code, Name: "Maresme " + code}

		baseLat := 41.520 + float64(i)*0.004
		baseLon := 2.400 + float64(i%4)*0.005
		const stopsPerDir = 8
		stops0 := make([]movStop, stopsPerDir)
		stops1 := make([]movStop, stopsPerDir)
		for s := 0; s < stopsPerDir; s++ {
			km := float64(s) * 1.4
			lat := baseLat + float64(s)*0.009
			lon := baseLon + float64(s)*0.008
			stops0[s] = movStop{
				ID:   id*100 + s + 1,
				Name: fmt.Sprintf("%s Stop %d", code, s+1),
				Lat:  lat,
				Lon:  lon,
				Km:   km,
			}
			rev := stopsPerDir - 1 - s
			stops1[rev] = movStop{
				ID:   id*100 + s + 1,
				Name: fmt.Sprintf("%s Stop %d", code, s+1),
				Lat:  lat,
				Lon:  lon,
				Km:   float64(rev) * 1.4,
			}
		}
		rt0 := movRoute{LineID: id, Trayecto: 1, Dest: "BARCELONA", Stops: stops0}
		rt1 := movRoute{LineID: id, Trayecto: 2, Dest: "MATARÓ", Stops: stops1}
		routes[id] = []movRoute{rt0, rt1}

		// Line M-2 (i == 1) leaves direction 0 empty so turnaround hints trigger from direction 1.
		if i != 1 {
			for s := 2; s < stopsPerDir; s++ {
				eta := float64((s-2)*180 + 120)
				preds[[3]int{id, 1, stops0[s].ID}] = movPrediction{
					LineID: id, Trayecto: 1, StopID: stops0[s].ID,
					EtaSec: []float64{eta, eta + 900},
					At:     now.Add(-15 * time.Second),
				}
			}
		}
		for s := 2; s < stopsPerDir; s++ {
			eta := float64((s-2)*180 + 150)
			preds[[3]int{id, 2, stops1[s].ID}] = movPrediction{
				LineID: id, Trayecto: 2, StopID: stops1[s].ID,
				EtaSec: []float64{eta, eta + 900},
				At:     now.Add(-15 * time.Second),
			}
		}

		// Overlay AMB GPS on even-indexed lines plus the turnaround line (i == 1).
		if i%2 == 0 {
			lat0, lon0, _ := movAt(rt0, 4.2)
			lat1, lon1, _ := movAt(rt1, 5.6)
			ambByLine[ambNormLine(code)] = []ambVeh{
				{Line: code, Dir: 1, Lat: lat0, Lon: lon0, VehID: fmt.Sprintf("AMB-%d-0", id), SpeedKmh: 28, ObservedAt: now},
				{Line: code, Dir: 2, Lat: lat1, Lon: lon1, VehID: fmt.Sprintf("AMB-%d-1", id), SpeedKmh: 26, ObservedAt: now},
			}
		} else if i == 1 {
			lat1, lon1, _ := movAt(rt1, 6.0)
			ambByLine[ambNormLine(code)] = []ambVeh{
				{Line: code, Dir: 2, Lat: lat1, Lon: lon1, VehID: fmt.Sprintf("AMB-%d-1", id), SpeedKmh: 24, ObservedAt: now},
			}
		}
	}

	static := &movStatic{
		FetchedAt: now,
		Lines:     lines,
		Routes:    routes,
	}
	snapPreds := make(map[[3]int]movPrediction, len(preds))
	for k, v := range preds {
		snapPreds[k] = v
	}
	mp := &movPoller{
		lineIDs: lineIDs,
		preds:   preds,
	}
	mp.snap.Store(&movSnapshot{
		Static: static,
		Lines:  lineIDs,
		Preds:  snapPreds,
	})
	ap := &ambVehPoller{}
	ap.snap.Store(&ambVehSnapshot{
		At:     now,
		ByLine: ambByLine,
	})
	return mp, ap, codes
}

func TestMovLineBusesAndTurnaroundParity(t *testing.T) {
	prevMov := movLive.Load()
	prevAmb := ambVehLive.Load()
	t.Cleanup(func() {
		movLive.Store(prevMov)
		ambVehLive.Store(prevAmb)
	})

	now := time.Date(2026, 12, 16, 14, 0, 0, 0, madrid)
	mp, ap, _ := buildMovMultiLineFixture(24, now)
	movLive.Store(mp)
	ambVehLive.Store(ap)

	snap := mp.snap.Load()
	fullPreds := movSnapshotPreds(mp, snap)

	// Verify exact JSON parity between full-network estimation and single-line scoped estimation
	// across AMB-overlaid (M-1), empty-direction turnaround (M-2), and prediction-only (M-3) lines.
	for _, code := range []string{"M-1", "M-2", "M-3"} {
		lineID, ok := movLineIDForCode(snap, code)
		if !ok {
			t.Fatalf("missing lineID for %s", code)
		}
		for _, dir := range []string{"both", "0", "1"} {
			fullVehs := movVehiclesWithAMB(snap.Static, snap.Lines, fullPreds, now)
			wantBuses := movFormatLineBuses(fullVehs, code, dir)
			gotBuses := movLineBuses(code, dir, now)
			if string(toJSON(gotBuses)) != string(toJSON(wantBuses)) {
				t.Fatalf("movLineBuses(%s, %s) mismatch:\ngot:  %s\nwant: %s", code, dir, toJSON(gotBuses), toJSON(wantBuses))
			}

			var wantHint *Obj
			if dir != "both" {
				fullVehsTurn := movVehiclesWithAMB(snap.Static, snap.Lines, fullPreds, now)
				wantHint = movTurnaroundHintFromVehicles(snap.Static, lineID, code, dir, fullVehsTurn, now)
			}
			gotHint := movTurnaroundHint(code, dir, now)
			if string(toJSON(gotHint)) != string(toJSON(wantHint)) {
				t.Fatalf("movTurnaroundHint(%s, %s) mismatch:\ngot:  %s\nwant: %s", code, dir, toJSON(gotHint), toJSON(wantHint))
			}

			comboBuses, comboHint := movLineBusesAndTurnaround(code, dir, now)
			if string(toJSON(comboBuses)) != string(toJSON(wantBuses)) {
				t.Fatalf("movLineBusesAndTurnaround(%s, %s) buses mismatch:\ngot:  %s\nwant: %s", code, dir, toJSON(comboBuses), toJSON(wantBuses))
			}
			if string(toJSON(comboHint)) != string(toJSON(wantHint)) {
				t.Fatalf("movLineBusesAndTurnaround(%s, %s) turnaround mismatch:\ngot:  %s\nwant: %s", code, dir, toJSON(comboHint), toJSON(wantHint))
			}
		}
	}

	// Confirm M-2 dir 0 actually produced a non-nil turnaround hint from AMB bus on dir 1.
	buses, hint := movLineBusesAndTurnaround("M-2", "0", now)
	if len(buses) != 0 || hint == nil || !truthy(hint.Get("isRealTime")) || jsString(hint.Get("fromDirection")) != "1" {
		t.Fatalf("expected M-2 dir 0 empty buses + real-time dir 1 turnaround hint, got buses=%s hint=%s", toJSON(buses), toJSON(hint))
	}

	// Empty and unknown line codes return empty slice / nil hint immediately.
	for _, bad := range []string{"", "NO-SUCH-LINE"} {
		if b := movLineBuses(bad, "0", now); len(b) != 0 {
			t.Fatalf("movLineBuses(%q): want empty, got %s", bad, toJSON(b))
		}
		if h := movTurnaroundHint(bad, "0", now); h != nil {
			t.Fatalf("movTurnaroundHint(%q): want nil, got %s", bad, toJSON(h))
		}
		if b, h := movLineBusesAndTurnaround(bad, "0", now); len(b) != 0 || h != nil {
			t.Fatalf("movLineBusesAndTurnaround(%q): want empty/nil, got %s / %s", bad, toJSON(b), toJSON(h))
		}
	}

	// When p.preds is empty (as in unit tests that populate snap.Preds directly),
	// scoped estimation still reads snap.Preds and matches full-network output.
	mpSnapOnly := &movPoller{lineIDs: mp.lineIDs}
	mpSnapOnly.snap.Store(snap)
	movLive.Store(mpSnapOnly)
	wantM3 := movFormatLineBuses(movVehiclesWithAMB(snap.Static, snap.Lines, snap.Preds, now), "M-3", "both")
	gotM3 := movLineBuses("M-3", "both", now)
	if len(gotM3) == 0 || string(toJSON(gotM3)) != string(toJSON(wantM3)) {
		t.Fatalf("snap.Preds fallback mismatch for M-3:\ngot:  %s\nwant: %s", toJSON(gotM3), toJSON(wantM3))
	}
	gotM2Hint := movTurnaroundHint("M-2", "0", now)
	if string(toJSON(gotM2Hint)) != string(toJSON(hint)) {
		t.Fatalf("snap.Preds fallback turnaround mismatch for M-2:\ngot:  %s\nwant: %s", toJSON(gotM2Hint), toJSON(hint))
	}
}

func TestMovLineScopedEstimationAllocs(t *testing.T) {
	prevMov := movLive.Load()
	prevAmb := ambVehLive.Load()
	t.Cleanup(func() {
		movLive.Store(prevMov)
		ambVehLive.Store(prevAmb)
	})

	now := time.Date(2026, 12, 16, 14, 0, 0, 0, madrid)
	mp, ap, _ := buildMovMultiLineFixture(24, now)
	movLive.Store(mp)
	ambVehLive.Store(ap)
	snap := mp.snap.Load()

	fullAllocs := testing.AllocsPerRun(10, func() {
		preds := movSnapshotPreds(mp, snap)
		_ = movFormatLineBuses(movVehiclesWithAMB(snap.Static, snap.Lines, preds, now), "M-1", "both")
	})
	scopedLineAllocs := testing.AllocsPerRun(10, func() {
		_ = movLineBuses("M-1", "both", now)
	})
	scopedTurnAllocs := testing.AllocsPerRun(10, func() {
		_, _ = movLineBusesAndTurnaround("M-2", "0", now)
	})
	unknownAllocs := testing.AllocsPerRun(10, func() {
		_ = movLineBuses("UNKNOWN", "0", now)
	})

	if scopedLineAllocs >= fullAllocs*0.25 {
		t.Fatalf("scoped movLineBuses allocs/op = %.1f, expected < 25%% of full-network %.1f", scopedLineAllocs, fullAllocs)
	}
	if scopedTurnAllocs >= fullAllocs*0.25 {
		t.Fatalf("scoped movLineBusesAndTurnaround allocs/op = %.1f, expected < 25%% of full-network %.1f", scopedTurnAllocs, fullAllocs)
	}
	if unknownAllocs > 2 {
		t.Fatalf("unknown code movLineBuses allocated %.1f allocs/op, expected <= 2", unknownAllocs)
	}
}

func BenchmarkMovLineBuses24Lines(b *testing.B) {
	prevMov := movLive.Load()
	prevAmb := ambVehLive.Load()
	b.Cleanup(func() {
		movLive.Store(prevMov)
		ambVehLive.Store(prevAmb)
	})

	now := time.Date(2026, 12, 16, 14, 0, 0, 0, madrid)
	mp, ap, _ := buildMovMultiLineFixture(24, now)
	movLive.Store(mp)
	ambVehLive.Store(ap)
	snap := mp.snap.Load()

	b.Run("FullNetwork", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			preds := movSnapshotPreds(mp, snap)
			_ = movFormatLineBuses(movVehiclesWithAMB(snap.Static, snap.Lines, preds, now), "M-1", "both")
		}
	})

	b.Run("Scoped", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = movLineBuses("M-1", "both", now)
		}
	})
}

func BenchmarkMovTurnaround24Lines(b *testing.B) {
	prevMov := movLive.Load()
	prevAmb := ambVehLive.Load()
	b.Cleanup(func() {
		movLive.Store(prevMov)
		ambVehLive.Store(prevAmb)
	})

	now := time.Date(2026, 12, 16, 14, 0, 0, 0, madrid)
	mp, ap, _ := buildMovMultiLineFixture(24, now)
	movLive.Store(mp)
	ambVehLive.Store(ap)
	snap := mp.snap.Load()
	lineID, _ := movLineIDForCode(snap, "M-2")

	b.Run("FullNetworkDoublePass", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			preds := movSnapshotPreds(mp, snap)
			buses := movFormatLineBuses(movVehiclesWithAMB(snap.Static, snap.Lines, preds, now), "M-2", "0")
			if len(buses) == 0 {
				vehs := movVehiclesWithAMB(snap.Static, snap.Lines, snap.Preds, now)
				_ = movTurnaroundHintFromVehicles(snap.Static, lineID, "M-2", "0", vehs, now)
			}
		}
	})

	b.Run("ScopedSinglePass", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, _ = movLineBusesAndTurnaround("M-2", "0", now)
		}
	})
}

func TestMovMatchRouteStrictEstimateDelayAndStopDepartures(t *testing.T) {
	gcOnce.Do(func() {})
	prevGC := gcLoaded
	gcLoaded = nil
	prevMov := movLive.Load()
	prevAmb := ambVehLive.Load()
	t.Cleanup(func() {
		gcLoaded = prevGC
		movLive.Store(prevMov)
		ambVehLive.Store(prevAmb)
	})

	routes := []movRoute{
		{
			LineID: 53, Trayecto: 1, Dest: "MATARÓ",
			Stops: []movStop{
				{ID: 7101, Name: "Origin", Km: 0},
				{ID: 7102, Name: "Terminus", Km: 5},
			},
		},
		{
			LineID: 53, Trayecto: 2, Dest: "BCN",
			Stops: []movStop{
				{ID: 7102, Name: "Terminus", Km: 0},
				{ID: 7101, Name: "Origin", Km: 5},
			},
		},
	}

	t.Run("movMatchRouteStrict_vs_movMatchRoute", func(t *testing.T) {
		if dir, clean, ok := movMatchRouteStrict(routes, "ESTACIO DEL NORD"); ok || dir != "" || clean != "Estacio del Nord" {
			t.Fatalf("movMatchRouteStrict(unmatched) = (%q, %q, %v), want (\"\", \"Estacio del Nord\", false)", dir, clean, ok)
		}
		if dir, clean, ok := movMatchRouteStrict(routes, ""); ok || dir != "" || clean != "" {
			t.Fatalf("movMatchRouteStrict(empty) = (%q, %q, %v), want (\"\", \"\", false)", dir, clean, ok)
		}
		if dir, _, ok := movMatchRouteStrict(routes, "(C10) BCN - MATARÓ"); !ok || dir != "0" {
			t.Fatalf("movMatchRouteStrict(MATARÓ) = (%q, %v), want (\"0\", true)", dir, ok)
		}
		if dir, _ := movMatchRoute(routes, "ESTACIO DEL NORD"); dir != "0" {
			t.Fatalf("movMatchRoute wrapper must preserve \"0\" fallback, got %q", dir)
		}
	})

	t.Run("movEstimateDelay_rollover_and_strict_filter", func(t *testing.T) {
		fri := time.Date(2026, 11, 27, 23, 0, 0, 0, madrid)
		sat := time.Date(2026, 11, 28, 0, 2, 0, 0, madrid)
		expected := sat.Add(3 * time.Minute) // Saturday 00:05
		wantSched := time.Date(2026, 11, 27, 23, 55, 0, 0, madrid)

		p := &movPoller{sched: newMovSchedStore("")}
		p.sched.record(7101, []movStopETA{
			{LineID: 53, Dest: "Mataró", Sched: []string{"23:55"}},
		}, fri)
		p.sched.record(7101, []movStopETA{
			{LineID: 53, Dest: "Mataró", Sched: []string{"23:40"}},
		}, sat)

		// Live extraSched from Saturday ("23:40") must not be applied to Friday;
		// cached Friday wkd ("23:55") should match with +10 min.
		matched, hasMatch, _, _, delayMins, _, _, _ := movEstimateDelay(p, 53, 7101, "0", routes, expected, sat, []string{"23:40"})
		if !hasMatch || !matched.Equal(wantSched) || delayMins != 10.0 {
			t.Fatalf("movEstimateDelay rollover = (%v, %v, %v), want (%v, true, 10)", matched.In(madrid), hasMatch, delayMins, wantSched)
		}

		// Unrecognized cached destination must not match direction "0".
		pLeak := &movPoller{sched: newMovSchedStore("")}
		now := time.Date(2026, 11, 25, 18, 0, 0, 0, madrid)
		pLeak.sched.record(7101, []movStopETA{
			{LineID: 53, Dest: "ESTACIO DEL NORD", Sched: []string{"18:04"}},
		}, now)
		if _, hasMatch, _, _, _, _, _, _ := movEstimateDelay(pLeak, 53, 7101, "0", routes, now.Add(10*time.Minute), now, nil); hasMatch {
			t.Fatalf("movEstimateDelay matched unrecognized cached destination into dir 0")
		}
	})

	t.Run("movStopDepartures_skips_unmatched_cached_destinations", func(t *testing.T) {
		now := time.Date(2026, 11, 25, 18, 0, 0, 0, madrid)
		p := &movPoller{
			lineIDs: []int{53},
			sched:   newMovSchedStore(""),
			preds:   map[[3]int]movPrediction{},
		}
		p.snap.Store(&movSnapshot{
			Lines: []int{53},
			Static: &movStatic{
				Lines:  map[int]movLine{53: {ID: 53, Code: "C-10", Name: "MATARÓ - BARCELONA"}},
				Routes: map[int][]movRoute{53: routes},
			},
		})
		p.sched.record(7101, []movStopETA{
			{LineID: 53, Dest: "ESTACIO DEL NORD", Sched: []string{"18:10"}},
			{LineID: 53, Dest: "Mataró", Sched: []string{"18:20"}},
		}, now)
		movLive.Store(p)
		ambVehLive.Store(nil)

		res := movStopDepartures(nil, rtLineStop{ID: "7101", Name: "Origin"}, "C-10", "0", now)
		deps := res.Arr("departures")
		if len(deps) != 1 {
			t.Fatalf("expected 1 matched dir 0 cached departure (skipping ESTACIO DEL NORD), got %d: %s", len(deps), toJSON(res))
		}
		dep := deps[0].(*Obj)
		if dep.Str("destination") != "Mataró" || dep.Str("scheduledTime") != "18:20" {
			t.Fatalf("unexpected cached departure: %s", toJSON(dep))
		}
	})
}
