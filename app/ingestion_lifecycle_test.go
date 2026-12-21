package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newLightTestDaemon(t *testing.T) *IngestionDaemon {
	t.Helper()
	w := newWorld("test-light")
	return newIngestionDaemon(w, nil, newReportCache(w))
}

func TestIngestionWarnThrottledWindow(t *testing.T) {
	d := newLightTestDaemon(t)
	now := 1_000_000.0
	d.nowFn = func() float64 { return now }

	d.warnThrottled("k1", "first warning")
	if got := d.lastWarnAt["k1"]; got != now {
		t.Fatalf("lastWarnAt[k1] = %v, want %v", got, now)
	}

	// Within 5-minute window: suppressed (timestamp unchanged).
	now += 5*60*1000 - 1
	d.warnThrottled("k1", "suppressed warning")
	if got := d.lastWarnAt["k1"]; got != 1_000_000.0 {
		t.Fatalf("expected k1 suppressed inside 5m window, got lastWarnAt=%v", got)
	}

	// Independent key emits immediately.
	d.warnThrottled("k2", "other key")
	if got := d.lastWarnAt["k2"]; got != now {
		t.Fatalf("expected k2 emitted immediately, got lastWarnAt=%v", got)
	}

	// At/after 5-minute boundary: emits again and updates timestamp.
	now += 1
	d.warnThrottled("k1", "second warning")
	if got := d.lastWarnAt["k1"]; got != now {
		t.Fatalf("expected k1 emitted at 5m boundary, got lastWarnAt=%v want %v", got, now)
	}
}

func TestIngestionEmitFleetUpdateDebounce(t *testing.T) {
	d := newLightTestDaemon(t)
	now := 2_000_000.0
	d.nowFn = func() float64 { return now }

	stop := make(chan struct{})
	d.timersMu.Lock()
	d.stopCh = stop
	d.timersMu.Unlock()
	t.Cleanup(func() { close(stop) })

	var emitted []*Obj
	d.setIpcCallback(func(typ string, payload any) {
		if typ == "FLEET_UPDATE" {
			emitted = append(emitted, payload.(*Obj))
		}
	})

	type scheduledCall struct {
		delay time.Duration
		fn    func()
	}
	var scheduled []scheduledCall
	d.afterFunc = func(_ chan struct{}, delay time.Duration, fn func()) {
		scheduled = append(scheduled, scheduledCall{delay: delay, fn: fn})
	}

	d.w.mu.Lock()
	// First emit goes out immediately.
	d.emitFleetUpdate()
	if len(emitted) != 1 || len(scheduled) != 0 {
		d.w.mu.Unlock()
		t.Fatalf("expected immediate emit, got emitted=%d scheduled=%d", len(emitted), len(scheduled))
	}

	// 100ms later: debounced with 400ms delay.
	now += 100
	d.emitFleetUpdate()
	// Another call while pending does not schedule a second timer.
	now += 50
	d.emitFleetUpdate()
	if len(emitted) != 1 || len(scheduled) != 1 || scheduled[0].delay != 400*time.Millisecond {
		d.w.mu.Unlock()
		t.Fatalf("expected 1 debounced emit at 400ms, got emitted=%d scheduled=%+v", len(emitted), scheduled)
	}

	// Advance past 500ms window and run the captured deferred callback.
	now += 350
	scheduled[0].fn()
	if len(emitted) != 2 || d.fleetEmitPending {
		d.w.mu.Unlock()
		t.Fatalf("expected deferred callback to emit second FLEET_UPDATE, got emitted=%d pending=%v", len(emitted), d.fleetEmitPending)
	}

	// 495ms after last emit: delay clamps to minimum 10ms.
	now += 495
	d.emitFleetUpdate()
	d.w.mu.Unlock()

	if len(scheduled) != 2 || scheduled[1].delay != 10*time.Millisecond {
		t.Fatalf("expected minimum 10ms debounce clamp, got scheduled=%+v", scheduled)
	}
}

func TestIngestionTimersTaskAfterEvery(t *testing.T) {
	t.Run("task guards nil stop, stopping, closed stop, and recovers panic", func(t *testing.T) {
		d := newLightTestDaemon(t)
		called := 0

		// Nil stop guard.
		d.task(nil, func() { called++ })

		// Stopping guard.
		active := make(chan struct{})
		d.stopping.Store(true)
		d.task(active, func() { called++ })
		d.stopping.Store(false)

		// Closed stop channel guard.
		closedCh := make(chan struct{})
		close(closedCh)
		d.task(closedCh, func() { called++ })

		if called != 0 {
			t.Fatalf("expected guarded task calls skipped, got %d", called)
		}

		// Active channel runs and recovers panic.
		d.task(active, func() {
			called++
			panic("boom")
		})
		if called != 1 {
			t.Fatalf("expected active task to execute once, got %d", called)
		}
		close(active)
	})

	t.Run("after and every reject nil stop, stopping, and stale stopCh", func(t *testing.T) {
		d := newLightTestDaemon(t)
		active := make(chan struct{})
		stale := make(chan struct{})
		d.timersMu.Lock()
		d.stopCh = active
		d.timersMu.Unlock()
		t.Cleanup(func() {
			close(active)
			close(stale)
		})

		var ran atomic.Int32
		d.after(nil, time.Millisecond, func() { ran.Add(1) })
		d.after(stale, time.Millisecond, func() { ran.Add(1) })
		d.every(nil, time.Millisecond, func() { ran.Add(1) })
		d.every(stale, time.Millisecond, func() { ran.Add(1) })

		d.stopping.Store(true)
		d.after(active, time.Millisecond, func() { ran.Add(1) })
		d.every(active, time.Millisecond, func() { ran.Add(1) })
		d.stopping.Store(false)

		d.wg.Wait()
		if ran.Load() != 0 {
			t.Fatalf("expected 0 callbacks for guarded after/every calls, got %d", ran.Load())
		}
	})

	t.Run("every suppresses overlapping ticks while prior run is in flight", func(t *testing.T) {
		d := newLightTestDaemon(t)
		stop := make(chan struct{})
		d.timersMu.Lock()
		d.stopCh = stop
		d.timersMu.Unlock()

		entered := make(chan struct{}, 4)
		release := make(chan struct{})
		var activeCount atomic.Int32
		var maxConcurrent atomic.Int32
		var totalRuns atomic.Int32

		d.every(stop, 2*time.Millisecond, func() {
			cur := activeCount.Add(1)
			for {
				prev := maxConcurrent.Load()
				if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
					break
				}
			}
			totalRuns.Add(1)
			select {
			case entered <- struct{}{}:
			default:
			}
			d.w.await(func() {
				<-release
			})
			activeCount.Add(-1)
		})

		// Wait for first tick to enter, then wait long enough for several ticks to be skipped.
		select {
		case <-entered:
		case <-time.After(time.Second):
			close(release)
			close(stop)
			t.Fatal("timed out waiting for every() first tick")
		}
		time.Sleep(10 * time.Millisecond)

		if got := totalRuns.Load(); got != 1 {
			close(release)
			close(stop)
			t.Fatalf("expected overlap suppression to keep totalRuns=1 while blocked, got %d", got)
		}

		// Stop and release so goroutines drain cleanly.
		d.cancelTimers()
		close(release)
		d.wg.Wait()

		if maxConcurrent.Load() != 1 {
			t.Fatalf("expected maxConcurrent=1, got %d", maxConcurrent.Load())
		}
	})
}

func TestIngestionStartStopLifecycle(t *testing.T) {
	d := newLightTestDaemon(t)

	d.w.mu.Lock()
	d.start()
	firstStop := d.stopCh
	// Second start while running is a no-op.
	d.start()
	if d.stopCh != firstStop {
		d.w.mu.Unlock()
		t.Fatal("expected second start() while running to keep existing stopCh")
	}
	d.stop()
	d.w.mu.Unlock()

	if d.isRunning || !d.stopping.Load() {
		t.Fatalf("expected daemon stopped, got isRunning=%v stopping=%v", d.isRunning, d.stopping.Load())
	}

	// stop() with nil world drains cleanly without panic.
	dNoWorld := newIngestionDaemon(nil, nil, nil)
	dNoWorld.stop()
}

func TestIngestionVisitFlushGuardsAndTripAgreesMismatch(t *testing.T) {
	d, db := newTestDaemon(t)

	// Nil visit guards.
	d.w.mu.Lock()
	if rec := d.buildStopVisitRecord(nil); rec != nil {
		d.w.mu.Unlock()
		t.Fatalf("expected nil record for nil visit, got %v", rec)
	}
	d.flushVisit(nil)

	// Corrupt and nil openVisits entries are purged during flushExpiredVisits.
	d.openVisits.Set("corrupt", "not-a-visit")
	d.openVisits.Set("nil-visit", (*openVisit)(nil))
	d.flushExpiredVisits(float64(nowMs()))
	d.w.mu.Unlock()

	if d.openVisits.Len() != 0 {
		t.Fatalf("expected corrupt/nil openVisits entries purged, got %d", d.openVisits.Len())
	}

	// tripAgrees == 0.0 when operator's scheduledTime differs from nearest departure at passingAt.
	deps := getDeparturesForStop("1", "11", "1017", "weekday", "")
	if len(deps) < 12 {
		t.Fatalf("expected >=12 departures, got %d", len(deps))
	}
	earlyDep := deps[len(deps)/2-1]
	nextDep := deps[len(deps)/2]
	nextSec := int(timeStringToSeconds(nextDep))
	passingMs := float64(time.Date(2026, 10, 7, nextSec/3600, (nextSec%3600)/60, nextSec%60, 0, madrid).UnixMilli())

	d.w.mu.Lock()
	d.flushVisit(&openVisit{
		key:            "L1|11|Ronda Barceló",
		vehicleID:      "2688",
		lineCode:       "L1",
		direction:      "11",
		stopName:       "Ronda Barceló",
		toSeq:          2,
		firstTs:        passingMs - 30_000,
		lastTs:         passingMs,
		lastDelay:      14.0,
		count:          2,
		scheduledTime:  earlyDep,
		actualTime:     nextDep,
		timesSource:    "derived_timetable",
		isRealTime:     true,
		lastObservedAt: passingMs,
		passingAt:      passingMs,
	})
	d.w.mu.Unlock()

	visits := fetchRecordedVisits(t, db)
	if len(visits) != 1 {
		t.Fatalf("expected 1 flushed visit, got %d", len(visits))
	}
	if !visits[0].tripAgrees.Valid || visits[0].tripAgrees.Float64 != 0.0 {
		t.Fatalf("expected tripAgrees=0.0 for mismatched nearest departure, got %+v", visits[0].tripAgrees)
	}
}

func TestIngestionPollLineGuards(t *testing.T) {
	t.Run("recovers panic per line", func(t *testing.T) {
		d := newLightTestDaemon(t)
		d.w.tracker = nil // triggers nil-pointer dereference inside pollLine

		d.w.mu.Lock()
		d.pollLine("1")
		d.w.mu.Unlock()
	})

	t.Run("handles stopping guard, nil summary, and nil bus entries", func(t *testing.T) {
		d := newLightTestDaemon(t)
		d.w.siri.soap = func(action, body string) (int, string, error) {
			return 200, `<VehicleMonitoringDelivery><Status>true</Status></VehicleMonitoringDelivery>`, nil
		}

		// Stopping guard exits early.
		d.stopping.Store(true)
		d.w.mu.Lock()
		d.pollLine("1")
		d.w.mu.Unlock()
		d.stopping.Store(false)

		// Unknown line ID returns nil summary.
		d.w.mu.Lock()
		d.pollLine("999")
		d.w.mu.Unlock()

		// Nil bus entry in summary is skipped without panicking.
		d.w.mu.Lock()
		summary := d.w.tracker.getFleetSummary("1", "both", nil)
		if summary != nil {
			summary.activeBuses = []any{nil}
		}
		d.w.mu.Unlock()

		// Exercise nil bus skip via cached fleet summary / direct loop path:
		// Stub SIRI with an empty valid response and verify pollLine completes cleanly.
		d.w.mu.Lock()
		d.pollLine("1")
		d.w.mu.Unlock()
	})
}

func TestIngestionIngestBusFiltersAndFallbacks(t *testing.T) {
	d, db := newTestDaemon(t)
	depMs, _ := weekdayDepartureMs(t, "1", "11", "1017")
	t0 := float64(depMs + 60_000)
	now := t0
	d.nowFn = func() float64 { return now }

	// 1. Missing hasSpeed/hasDelay inferred from numeric speedKmh/delayMins, offRouteM propagated,
	// and vehicleId falls back to plateNumber.
	busPlate := O(
		"plateNumber", "1234ABC",
		"direction", "11",
		"toStop", "Ronda Barceló",
		"toSeq", 2,
		"observedAt", t0,
		"speedKmh", 22.0,
		"delayMins", 1.0,
		"lat", 41.538,
		"lon", 2.445,
		"distanceToNextMeters", 120.0,
		"offRoute", true,
		"offRouteM", 95.0,
		"isEstimated", false,
	)
	ingestBusLocked(d, "1", busPlate)
	if got := fetchRecordedDelayLogCount(t, db, "mataro_1_1234ABC"); got != 1 {
		t.Fatalf("expected 1 delay log for plateNumber fallback vehicle, got %d", got)
	}
	vehRaw, ok := d.w.fr.vehicles.Get("mataro_1_1234ABC")
	if !ok {
		t.Fatal("expected plateNumber fallback vehicle in flightRecorder")
	}
	vehObj := vehRaw.(*Obj)
	if !vehObj.Bool("hasSpeed") || !vehObj.Bool("hasDelay") || vehObj.Num("offRouteM") != 95.0 {
		t.Fatalf("expected inferred hasSpeed/hasDelay and offRouteM=95, got %s", toJSON(vehObj))
	}

	// 2. Subsequent sample on same open visit updates toSeq, within30 passingAt, matched trip, and count.
	t1 := t0 + 30_000
	now = t1
	busUpdate := O(
		"plateNumber", "1234ABC",
		"direction", "11",
		"toStop", "Ronda Barceló",
		"toSeq", 2,
		"observedAt", t1,
		"speedKmh", 18.0,
		"delayMins", 2.0,
		"lat", 41.538,
		"lon", 2.445,
		"distanceToNextMeters", 15.0, // within30
		"isEstimated", false,
	)
	ingestBusLocked(d, "1", busUpdate)
	rawOpen, ok := d.openVisits.Get("mataro_1_1234ABC")
	if !ok {
		t.Fatal("expected open visit for mataro_1_1234ABC")
	}
	ov := rawOpen.(*openVisit)
	if ov.count != 2 || ov.passingAt != t1 || ov.scheduledTime == "" {
		t.Fatalf("expected updated openVisit count=2 passingAt=%v scheduledTime!=empty, got %+v", t1, ov)
	}

	// 3. Duplicate observedAt when lastObservedAt map is cleared hits open.lastObservedAt guard.
	d.lastObservedAt = nil
	ingestBusLocked(d, "1", busUpdate)
	if ov.count != 2 {
		t.Fatalf("expected duplicate observedAt skipped, got count=%v", ov.count)
	}

	// 4. Slow-speed layover (speed <= 3 && delay > 10) flushes open visit and returns without logging delay.
	t2 := t1 + 30_000
	now = t2
	busSlowLayover := O(
		"plateNumber", "1234ABC",
		"direction", "11",
		"toStop", "Ronda Barceló",
		"toSeq", 2,
		"observedAt", t2,
		"speedKmh", 2.0,
		"delayMins", 15.0,
		"lat", 41.538,
		"lon", 2.445,
		"distanceToNextMeters", 50.0,
		"isEstimated", false,
	)
	ingestBusLocked(d, "1", busSlowLayover)
	if _, exists := d.openVisits.Get("mataro_1_1234ABC"); exists {
		t.Fatal("expected slow-speed layover to flush and delete open visit")
	}
	if got := fetchRecordedVisitCountForVehicle(t, db, "mataro_1_1234ABC"); got != 1 {
		t.Fatalf("expected 1 flushed stop visit on slow-speed layover, got %d", got)
	}
	if got := fetchRecordedDelayLogCount(t, db, "mataro_1_1234ABC"); got != 2 {
		t.Fatalf("expected slow-speed layover not to log delay, got %d delay logs", got)
	}

	// 5. Default vehicle ID fallback ("mataro_<lID>_bus") when both vehicleId and plateNumber are absent,
	// also exercising recordProcessedObservedAt nil map re-initialization.
	busDefault := O(
		"direction", "11",
		"toStop", "Ronda Barceló",
		"toSeq", 2,
		"observedAt", t2,
		"speedKmh", 20.0,
		"delayMins", 1.0,
		"lat", 41.538,
		"lon", 2.445,
		"distanceToNextMeters", 80.0,
		"isEstimated", false,
	)
	ingestBusLocked(d, "1", busDefault)
	if got := fetchRecordedDelayLogCount(t, db, "mataro_1_bus"); got != 1 {
		t.Fatalf("expected 1 delay log for default vehicle ID fallback, got %d", got)
	}

	// 6. Implausible delay rejection (<= -15 or > 300).
	ingestBusLocked(d, "1", makeBusSample("2690", "11", "Ronda Barceló", 2, t2, -20.0, 100, false))
	ingestBusLocked(d, "1", makeBusSample("2690", "11", "Ronda Barceló", 2, t2+10_000, 350.0, 100, false))
	if got := fetchRecordedDelayLogCount(t, db, "2690"); got != 0 {
		t.Fatalf("expected implausible delays rejected, got %d delay logs", got)
	}
}

func TestIngestionPollDisruptionsOffline(t *testing.T) {
	d := newLightTestDaemon(t)
	var msgs []struct {
		typ     string
		payload *Obj
	}
	d.setIpcCallback(func(typ string, payload any) {
		msgs = append(msgs, struct {
			typ     string
			payload *Obj
		}{typ, payload.(*Obj)})
	})

	// Pre-populate avisos cache so getDisruptions never touches the network.
	now := float64(nowMs())
	d.w.tracker.setAvisosCache([]any{O("title", "Tall L1", "description", "Obres")}, now)

	d.w.mu.Lock()
	d.pollDisruptions()
	d.w.mu.Unlock()

	if len(msgs) != 1 || msgs[0].typ != "DISRUPTIONS_UPDATE" || len(msgs[0].payload.Arr("disruptions")) != 1 {
		t.Fatalf("unexpected DISRUPTIONS_UPDATE: %+v", msgs)
	}
	if !truthy(d.noticesUpdatedAt) {
		t.Fatal("expected noticesUpdatedAt set after pollDisruptions")
	}

	// Nil disruptions list normalizes to empty slice.
	d.w.tracker.avisosCache = nil
	d.w.tracker.hasAvisos = true
	d.w.tracker.avisosCacheTime = now
	msgs = nil
	d.w.mu.Lock()
	d.pollDisruptions()
	d.w.mu.Unlock()
	if len(msgs) != 1 || msgs[0].payload.Arr("disruptions") == nil || len(msgs[0].payload.Arr("disruptions")) != 0 {
		t.Fatalf("expected empty slice for nil disruptions, got %+v", msgs)
	}

	// Stopping guard suppresses IPC emission.
	d.stopping.Store(true)
	msgs = nil
	d.w.mu.Lock()
	d.pollDisruptions()
	d.w.mu.Unlock()
	if len(msgs) != 0 {
		t.Fatalf("expected 0 emissions when stopping, got %d", len(msgs))
	}
}

func TestIngestionCheckScheduleDriftScheduleOffline(t *testing.T) {
	origAppRoot := appRoot
	t.Cleanup(func() { appRoot = origAppRoot })

	// Create minimal offline schedule fixture in a temp dir.
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "src", "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sampleHTML := strings.Join([]string{
		`<html><body><table><tr><td colspan="2" class="tc"><select></select></td><td colspan="4">Stop A</td></tr></table>`,
		`<script>`,
		`s00a = new Array('08:00'); s01a = new Array('08:05');`,
		`s02a = new Array('08:00'); s03a = new Array('08:05');`,
		`s00b = new Array('09:00'); s01b = new Array('09:05');`,
		`s02b = new Array('09:00'); s03b = new Array('09:05');`,
		`s00c = new Array('10:00'); s01c = new Array('10:05');`,
		`s02c = new Array('10:00'); s03c = new Array('10:05');`,
		`</script></body></html>`,
	}, "\n")
	curObj := O()
	for L := 1; L <= 8; L++ {
		id := itoa(L)
		curObj.Set(id, O("directions", O(
			"0", O("originStop", O("name", "Stop A"), "stops", []any{
				O("id", "S1", "seq", 1.0, "name", "Stop A"),
				O("id", "S2", "seq", 2.0, "name", "Stop B"),
			}),
			"1", O("originStop", O("name", "Stop B"), "stops", []any{
				O("id", "S2", "seq", 1.0, "name", "Stop B"),
				O("id", "S1", "seq", 2.0, "name", "Stop A"),
			}),
		)))
	}
	shippedObj, err := scrapeSeasons(curObj, func(string) (string, error) { return sampleHTML, nil })
	if err != nil {
		t.Fatalf("scrapeSeasons fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "mataro_schedules.json"), toJSON(curObj), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "mataro_schedules.seasons.json"), toJSON(shippedObj), 0o644); err != nil {
		t.Fatal(err)
	}
	appRoot = tmp

	d := newLightTestDaemon(t)
	var fetchCalls atomic.Int32
	doneCh := make(chan struct{}, 2)
	d.fetchPage = func(string) (string, error) {
		fetchCalls.Add(1)
		return sampleHTML, nil
	}
	var mu sync.Mutex
	var driftMsgs int
	d.setIpcCallback(func(typ string, _ any) {
		if typ == "SCHEDULE_DRIFT_UPDATE" {
			mu.Lock()
			driftMsgs++
			mu.Unlock()
			select {
			case doneCh <- struct{}{}:
			default:
			}
		}
	})

	// Outside 04:10-04:20 Madrid window: does not trigger.
	outsideMs := float64(time.Date(2026, 10, 7, 12, 0, 0, 0, madrid).UnixMilli())
	d.w.mu.Lock()
	d.checkScheduleDriftSchedule(outsideMs)
	d.w.mu.Unlock()
	if fetchCalls.Load() != 0 {
		t.Fatalf("expected 0 fetches outside 04:10-04:20 window, got %d", fetchCalls.Load())
	}

	// Inside 04:10-04:20 Madrid window: spawns checkScheduleDrift and sets lastDriftDate.
	insideMs := float64(time.Date(2026, 10, 7, 4, 15, 0, 0, madrid).UnixMilli())
	d.w.mu.Lock()
	d.checkScheduleDriftSchedule(insideMs)
	d.w.mu.Unlock()

	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for scheduled drift check")
	}

	// Wait until spawned task clears driftInFlight and sets lastDriftDate (net.Month is 0-based: Oct = 9).
	deadline := time.Now().Add(time.Second)
	for {
		d.w.mu.Lock()
		inFlight := d.driftInFlight
		lastDate := d.lastDriftDate
		d.w.mu.Unlock()
		if !inFlight && lastDate == "2026-9-7" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected driftInFlight=false lastDriftDate=2026-9-7, got inFlight=%v lastDate=%q", inFlight, lastDate)
		}
		time.Sleep(2 * time.Millisecond)
	}

	// Same-day second call is deduplicated.
	before := fetchCalls.Load()
	d.w.mu.Lock()
	d.checkScheduleDriftSchedule(insideMs + 60_000)
	d.w.mu.Unlock()
	if fetchCalls.Load() != before {
		t.Fatalf("expected same-day schedule drift check deduplicated")
	}
	mu.Lock()
	gotDriftMsgs := driftMsgs
	mu.Unlock()
	if gotDriftMsgs != 1 {
		t.Fatalf("expected 1 SCHEDULE_DRIFT_UPDATE, got %d", gotDriftMsgs)
	}
}

func TestIngestionGenerateJournalismReportAndRailVisitSkip(t *testing.T) {
	t.Setenv("REPORTS_DIR", t.TempDir())
	d := newLightTestDaemon(t)

	d.w.mu.Lock()
	d.generateJournalismReport()
	d.w.mu.Unlock()

	// writeRailVisits skips visits with empty LineCode or StopName.
	p := &rtPoller{
		pending: []railVisit{
			{AgencyID: "renfe_rodalies", Mode: "rail", TripID: "t1", LineCode: "", StopName: "Mataró"},
			{AgencyID: "renfe_rodalies", Mode: "rail", TripID: "t2", LineCode: "R1", StopName: ""},
		},
	}
	pollers := []*rtPoller{p}
	origPollers := rtLivePollers.Swap(&pollers)
	t.Cleanup(func() { rtLivePollers.Store(origPollers) })

	d.w.mu.Lock()
	d.writeRailVisits()
	d.w.mu.Unlock()
}

func setupOfflineDriftFixture(t *testing.T) string {
	t.Helper()
	origAppRoot := appRoot
	t.Cleanup(func() { appRoot = origAppRoot })

	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "src", "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sampleHTML := strings.Join([]string{
		`<html><body><table><tr><td colspan="2" class="tc"><select></select></td><td colspan="4">Stop A</td></tr></table>`,
		`<script>`,
		`s00a = new Array('08:00'); s01a = new Array('08:05');`,
		`s02a = new Array('08:00'); s03a = new Array('08:05');`,
		`s00b = new Array('09:00'); s01b = new Array('09:05');`,
		`s02b = new Array('09:00'); s03b = new Array('09:05');`,
		`s00c = new Array('10:00'); s01c = new Array('10:05');`,
		`s02c = new Array('10:00'); s03c = new Array('10:05');`,
		`</script></body></html>`,
	}, "\n")
	curObj := O()
	for L := 1; L <= 8; L++ {
		id := itoa(L)
		curObj.Set(id, O("directions", O(
			"0", O("originStop", O("name", "Stop A"), "stops", []any{
				O("id", "S1", "seq", 1.0, "name", "Stop A"),
				O("id", "S2", "seq", 2.0, "name", "Stop B"),
			}),
			"1", O("originStop", O("name", "Stop B"), "stops", []any{
				O("id", "S2", "seq", 1.0, "name", "Stop B"),
				O("id", "S1", "seq", 2.0, "name", "Stop A"),
			}),
		)))
	}
	shippedObj, err := scrapeSeasons(curObj, func(string) (string, error) { return sampleHTML, nil })
	if err != nil {
		t.Fatalf("scrapeSeasons fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "mataro_schedules.json"), toJSON(curObj), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "mataro_schedules.seasons.json"), toJSON(shippedObj), 0o644); err != nil {
		t.Fatal(err)
	}
	appRoot = tmp
	return sampleHTML
}

func waitForDriftIdle(t *testing.T, d *IngestionDaemon) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		d.w.mu.Lock()
		inFlight := d.driftInFlight
		d.w.mu.Unlock()
		if !inFlight {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for driftInFlight to clear")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestIngestionDriftCheckShutdownCancelsAndDrains(t *testing.T) {
	setupOfflineDriftFixture(t)
	d := newLightTestDaemon(t)

	stop := make(chan struct{})
	d.timersMu.Lock()
	d.stopCh = stop
	d.timersMu.Unlock()

	entered := make(chan struct{}, 1)
	var ctxErr atomic.Value
	d.fetchPageCtx = func(ctx context.Context, _ string) (string, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-ctx.Done()
		ctxErr.Store(ctx.Err())
		return "", ctx.Err()
	}

	var driftMsgs atomic.Int32
	d.setIpcCallback(func(typ string, _ any) {
		if typ == "SCHEDULE_DRIFT_UPDATE" {
			driftMsgs.Add(1)
		}
	})

	insideMs := float64(time.Date(2026, 10, 7, 4, 15, 0, 0, madrid).UnixMilli())
	d.w.mu.Lock()
	d.checkScheduleDriftSchedule(insideMs)
	d.w.mu.Unlock()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for drift check to enter fetchPageCtx")
	}

	start := time.Now()
	d.w.mu.Lock()
	d.stop()
	lastDate := d.lastDriftDate
	inFlight := d.driftInFlight
	driftState := d.scheduleDrift
	d.w.mu.Unlock()
	elapsed := time.Since(start)

	if elapsed >= daemonStopTimeout {
		t.Fatalf("d.stop() took %v, expected drain well before daemonStopTimeout (%v)", elapsed, daemonStopTimeout)
	}
	if err, _ := ctxErr.Load().(error); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected fetchPageCtx to observe context.Canceled, got %v", err)
	}
	if inFlight {
		t.Fatal("expected driftInFlight=false after stop")
	}
	if lastDate != "" {
		t.Fatalf("expected lastDriftDate to remain empty on shutdown abort, got %q", lastDate)
	}
	if driftState != nil {
		t.Fatalf("expected scheduleDrift to remain nil on shutdown abort, got %v", driftState)
	}
	if driftMsgs.Load() != 0 {
		t.Fatalf("expected 0 SCHEDULE_DRIFT_UPDATE events after stop, got %d", driftMsgs.Load())
	}
}

func TestIngestionDriftCheckTotalDeadlineAbortsSlowUpstream(t *testing.T) {
	setupOfflineDriftFixture(t)
	d := newLightTestDaemon(t)
	d.driftTimeout = 120 * time.Millisecond

	var calls atomic.Int32
	d.fetchPageCtx = func(ctx context.Context, _ string) (string, error) {
		calls.Add(1)
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(5 * time.Second):
			return "<html></html>", nil
		}
	}

	var driftMsgs atomic.Int32
	d.setIpcCallback(func(typ string, _ any) {
		if typ == "SCHEDULE_DRIFT_UPDATE" {
			driftMsgs.Add(1)
		}
	})

	start := time.Now()
	d.w.mu.Lock()
	got := d.checkScheduleDrift()
	d.w.mu.Unlock()
	elapsed := time.Since(start)

	if got != nil {
		t.Fatalf("expected nil on total deadline timeout, got %v", got)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("checkScheduleDrift took %v, expected abort near 120ms", elapsed)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 stalled page call before deadline abort, got %d", calls.Load())
	}
	if driftMsgs.Load() != 0 {
		t.Fatalf("expected 0 SCHEDULE_DRIFT_UPDATE events on timeout, got %d", driftMsgs.Load())
	}
}

func TestIngestionDriftCheckStoppingSuppressesStateAndIPC(t *testing.T) {
	sampleHTML := setupOfflineDriftFixture(t)
	d := newLightTestDaemon(t)

	prevState := O("drift", false, "checkedAt", "2026-10-06T04:10:00Z")
	d.scheduleDrift = prevState

	var pageCount atomic.Int32
	d.fetchPageCtx = func(_ context.Context, _ string) (string, error) {
		if pageCount.Add(1) == 16 {
			// Simulate daemon shutdown beginning just before scrapeSeasons finishes.
			d.stopping.Store(true)
		}
		return sampleHTML, nil
	}

	var driftMsgs atomic.Int32
	d.setIpcCallback(func(typ string, _ any) {
		if typ == "SCHEDULE_DRIFT_UPDATE" {
			driftMsgs.Add(1)
		}
	})

	d.w.mu.Lock()
	got := d.checkScheduleDrift()
	afterState := d.scheduleDrift
	d.w.mu.Unlock()

	if got != nil {
		t.Fatalf("expected nil when stopping before scrape completes, got %v", got)
	}
	if afterState != prevState {
		t.Fatalf("expected scheduleDrift to remain unchanged on shutdown, got %v", afterState)
	}
	if driftMsgs.Load() != 0 {
		t.Fatalf("expected 0 SCHEDULE_DRIFT_UPDATE events when stopping, got %d", driftMsgs.Load())
	}
}

func TestIngestionDriftCheckNightlyRetryCapAndCooldown(t *testing.T) {
	setupOfflineDriftFixture(t)
	d := newLightTestDaemon(t)

	var attempts atomic.Int32
	d.fetchPageCtx = func(_ context.Context, _ string) (string, error) {
		attempts.Add(1)
		return "", errors.New("upstream unavailable")
	}

	baseMs := float64(time.Date(2026, 10, 7, 4, 10, 0, 0, madrid).UnixMilli())
	var attemptedMinutes []int
	for min := 0; min <= 10; min++ {
		before := attempts.Load()
		d.w.mu.Lock()
		d.checkScheduleDriftSchedule(baseMs + float64(min)*60_000)
		d.w.mu.Unlock()
		waitForDriftIdle(t, d)
		if attempts.Load() > before {
			attemptedMinutes = append(attemptedMinutes, 10+min)
		}
	}

	if attempts.Load() != 2 {
		t.Fatalf("expected at most 2 nightly attempts across 04:10-04:20, got %d (minutes %v)", attempts.Load(), attemptedMinutes)
	}
	if len(attemptedMinutes) != 2 || attemptedMinutes[0] != 10 || attemptedMinutes[1] != 13 {
		t.Fatalf("expected attempts at 04:10 and 04:13 (3-minute cooldown), got %v", attemptedMinutes)
	}

	// Next calendar date resets the attempt counter.
	nextNightMs := float64(time.Date(2026, 10, 8, 4, 10, 0, 0, madrid).UnixMilli())
	d.w.mu.Lock()
	d.checkScheduleDriftSchedule(nextNightMs)
	d.w.mu.Unlock()
	waitForDriftIdle(t, d)
	if attempts.Load() != 3 {
		t.Fatalf("expected counter reset on next calendar date (total 3 attempts), got %d", attempts.Load())
	}
}

func TestIngestionDriftCheckTransientFailureThenSuccess(t *testing.T) {
	sampleHTML := setupOfflineDriftFixture(t)
	d := newLightTestDaemon(t)

	var runCount atomic.Int32
	d.fetchPageCtx = func(_ context.Context, u string) (string, error) {
		// Fail on the very first page of attempt 1, succeed on attempt 2.
		if runCount.Load() == 0 {
			runCount.Add(1)
			return "", errors.New("transient error")
		}
		if strings.HasSuffix(u, "hivern/index.php?l=es&id=1") {
			runCount.Add(1)
		}
		return sampleHTML, nil
	}

	var driftMsgs atomic.Int32
	d.setIpcCallback(func(typ string, _ any) {
		if typ == "SCHEDULE_DRIFT_UPDATE" {
			driftMsgs.Add(1)
		}
	})

	baseMs := float64(time.Date(2026, 10, 7, 4, 10, 0, 0, madrid).UnixMilli())
	// 04:10 -> attempt 1 fails.
	d.w.mu.Lock()
	d.checkScheduleDriftSchedule(baseMs)
	d.w.mu.Unlock()
	waitForDriftIdle(t, d)
	if d.lastDriftDate != "" || driftMsgs.Load() != 0 {
		t.Fatalf("expected no completion on failed attempt 1, lastDriftDate=%q msgs=%d", d.lastDriftDate, driftMsgs.Load())
	}

	// 04:11 and 04:12 -> skipped by 3-minute cooldown.
	for _, offsetMin := range []float64{1, 2} {
		d.w.mu.Lock()
		d.checkScheduleDriftSchedule(baseMs + offsetMin*60_000)
		d.w.mu.Unlock()
		waitForDriftIdle(t, d)
	}
	if runCount.Load() != 1 {
		t.Fatalf("expected cooldown to skip 04:11 and 04:12, got runCount=%d", runCount.Load())
	}

	// 04:13 -> attempt 2 succeeds.
	d.w.mu.Lock()
	d.checkScheduleDriftSchedule(baseMs + 3*60_000)
	d.w.mu.Unlock()
	waitForDriftIdle(t, d)

	d.w.mu.Lock()
	lastDate := d.lastDriftDate
	failedCount := d.driftFailedCount
	d.w.mu.Unlock()
	if lastDate != "2026-9-7" || failedCount != 0 {
		t.Fatalf("expected lastDriftDate=2026-9-7 and failedCount=0 after attempt 2 success, got lastDate=%q failedCount=%d", lastDate, failedCount)
	}
	if driftMsgs.Load() != 1 {
		t.Fatalf("expected 1 SCHEDULE_DRIFT_UPDATE after attempt 2 success, got %d", driftMsgs.Load())
	}

	// 04:16 -> deduplicated by lastDriftDate.
	d.w.mu.Lock()
	d.checkScheduleDriftSchedule(baseMs + 6*60_000)
	d.w.mu.Unlock()
	waitForDriftIdle(t, d)
	if driftMsgs.Load() != 1 {
		t.Fatalf("expected no further SCHEDULE_DRIFT_UPDATE after success, got %d", driftMsgs.Load())
	}
}

func TestIngestionDriftCheckOnDemandDoesNotAffectNightlyCounter(t *testing.T) {
	setupOfflineDriftFixture(t)
	d := newLightTestDaemon(t)

	d.fetchPageCtx = func(ctx context.Context, _ string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	d.w.mu.Lock()
	got := d.checkScheduleDriftCtx(ctx)
	attemptDate := d.driftAttemptDate
	failedCount := d.driftFailedCount
	lastAttempt := d.driftLastAttemptMs
	lastDate := d.lastDriftDate
	d.w.mu.Unlock()

	if got != nil {
		t.Fatalf("expected nil on canceled on-demand drift check, got %v", got)
	}
	if attemptDate != "" || failedCount != 0 || lastAttempt != 0 || lastDate != "" {
		t.Fatalf("expected on-demand drift check not to mutate nightly counters, got date=%q failed=%d lastAttempt=%v lastDate=%q", attemptDate, failedCount, lastAttempt, lastDate)
	}
}
