package main

import (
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
	if jsString(live.Get("scheduledTime")) != "16:28" || live.Num("delayMins") != 20 || jsString(live.Get("delayStatus")) != "delayed" {
		t.Fatalf("expected inferred 16:28 (+20 min, delayed), got: %s", toJSON(live))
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
	if first.Num("minutesAway") != 0 || jsString(first.Get("scheduledTime")) != "08:21" || first.Num("delayMins") != 17 || jsString(first.Get("delayStatus")) != "delayed" {
		t.Fatalf("arriving-now bus expected sched 08:21 (+17 min delayed), got: %s", toJSON(first))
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

	ambDeps, _ := movAmbGpsStopDeps(p, 53, "C-10", 7001, routes, claimed, now)
	if len(ambDeps) != 0 {
		t.Fatalf("expected AMB estimate matching already-claimed 17:15 slot to be suppressed, got %s", toJSON(ambDeps))
	}
}

func TestMovSchedAndPriorInferDSTMidnightRollover(t *testing.T) {
	// Spring-forward night (2026-03-28 -> 2026-03-29):
	// 00:15 rolls to 2026-03-29 00:15 CET; 03:15 rolls to 2026-03-29 03:15 CEST (not 04:15).
	springNow := time.Date(2026, time.March, 28, 23, 50, 0, 0, madrid)
	if got, ok := movSchedTime("00:15", springNow); !ok || got.In(madrid).Day() != 29 || got.In(madrid).Hour() != 0 || got.In(madrid).Minute() != 15 {
		t.Fatalf("spring movSchedTime(00:15) = %v (ok=%v), want 2026-03-29 00:15", got.In(madrid), ok)
	}
	if got, ok := movSchedTime("03:15", springNow); !ok || got.In(madrid).Day() != 29 || got.In(madrid).Hour() != 3 || got.In(madrid).Minute() != 15 {
		t.Fatalf("spring movSchedTime(03:15) = %v (ok=%v), want 2026-03-29 03:15", got.In(madrid), ok)
	}

	// Fall-back night (2026-10-24 -> 2026-10-25):
	// 00:15 rolls to 2026-10-25 00:15 CEST; 01:45 rolls to 2026-10-25 01:45 CEST.
	fallNow := time.Date(2026, time.October, 24, 23, 50, 0, 0, madrid)
	if got, ok := movSchedTime("00:15", fallNow); !ok || got.In(madrid).Day() != 25 || got.In(madrid).Hour() != 0 || got.In(madrid).Minute() != 15 {
		t.Fatalf("fall movSchedTime(00:15) = %v (ok=%v), want 2026-10-25 00:15", got.In(madrid), ok)
	}
	if got, ok := movSchedTime("01:45", fallNow); !ok || got.In(madrid).Day() != 25 || got.In(madrid).Hour() != 1 || got.In(madrid).Minute() != 45 {
		t.Fatalf("fall movSchedTime(01:45) = %v (ok=%v), want 2026-10-25 01:45", got.In(madrid), ok)
	}

	// movInferPriorSched across spring-forward jump:
	// 00:30 CET and 03:15 CEST are 1h45m apart -> prior slot is 22:45 CET on 2026-03-28.
	springInferNow := time.Date(2026, time.March, 28, 23, 20, 0, 0, madrid)
	springExpected := time.Date(2026, time.March, 28, 23, 25, 0, 0, madrid)
	gotSpringPrev, ok := movInferPriorSched([]string{"00:30", "03:15"}, springExpected, springInferNow)
	wantSpringPrev := time.Date(2026, time.March, 28, 22, 45, 0, 0, madrid)
	if !ok || !gotSpringPrev.Equal(wantSpringPrev) {
		t.Fatalf("spring movInferPriorSched = %v (ok=%v), want %v", gotSpringPrev.In(madrid), ok, wantSpringPrev)
	}

	// movInferPriorSched across fall-back jump:
	// 01:30 CEST and 03:15 CET are 2h45m apart -> prior slot is 22:45 CEST on 2026-10-24.
	fallInferNow := time.Date(2026, time.October, 24, 23, 15, 0, 0, madrid)
	fallExpected := time.Date(2026, time.October, 24, 23, 20, 0, 0, madrid)
	gotFallPrev, ok := movInferPriorSched([]string{"01:30", "03:15"}, fallExpected, fallInferNow)
	wantFallPrev := time.Date(2026, time.October, 24, 22, 45, 0, 0, madrid)
	if !ok || !gotFallPrev.Equal(wantFallPrev) {
		t.Fatalf("fall movInferPriorSched = %v (ok=%v), want %v", gotFallPrev.In(madrid), ok, wantFallPrev)
	}
}
