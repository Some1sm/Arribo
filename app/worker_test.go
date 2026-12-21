package main

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newTestWorkerWithDB(t *testing.T) (*Worker, *HistoryDB) {
	t.Helper()
	t.Setenv("REPORTS_DIR", t.TempDir())
	loadTestMataroSchedules(t)
	db := newTestHistoryDB(t)
	k := newWorker(func(serverMsg) {})
	k.db = db
	k.daemon.db = db
	k.reports.setDatabase(db)
	// Isolate railTimetables to an empty temp dir so no external files or network are touched.
	k.railTT = &railTimetables{
		open: map[string]*rtTimetable{},
		mod:  map[string]time.Time{},
	}
	return k, db
}

func execOpLocked(k *Worker, ctx context.Context, op string, args any) (any, error) {
	k.w.mu.Lock()
	defer k.w.mu.Unlock()
	return k.executeDbOperation(ctx, op, args)
}

func TestWorkerGapNorm(t *testing.T) {
	// nil / non-*Obj returns NaN coordinates.
	llNil := gapNorm(nil)
	if !math.IsNaN(llNil.Lat) || !math.IsNaN(llNil.Lon) {
		t.Fatalf("expected NaN for nil, got %+v", llNil)
	}
	llBad := gapNorm("not-an-obj")
	if !math.IsNaN(llBad.Lat) || !math.IsNaN(llBad.Lon) {
		t.Fatalf("expected NaN for string, got %+v", llBad)
	}

	// Lowercase lat/lon.
	llLower := gapNorm(O("lat", 41.538, "lon", 2.445))
	if llLower.Lat != 41.538 || llLower.Lon != 2.445 {
		t.Fatalf("unexpected lowercase gapNorm: %+v", llLower)
	}

	// Uppercase Latitude/Longitude fallback.
	llUpper := gapNorm(O("Latitude", 41.540, "Longitude", 2.448))
	if llUpper.Lat != 41.540 || llUpper.Lon != 2.448 {
		t.Fatalf("unexpected uppercase gapNorm: %+v", llUpper)
	}
}

func TestWorkerGpsGapPaths(t *testing.T) {
	k, db := newTestWorkerWithDB(t)

	// Synthetic straight line route for L1:
	// dir 0 goes west -> east; dir 1 goes east -> west.
	dir0Coords := []any{
		O("lat", 41.5380, "lon", 2.4400),
		O("lat", 41.5380, "lon", 2.4430),
		O("lat", 41.5380, "lon", 2.4460),
		O("lat", 41.5380, "lon", 2.4490),
	}
	dir1Coords := []any{
		O("Latitude", 41.5380, "Longitude", 2.4490),
		O("Latitude", 41.5380, "Longitude", 2.4460),
		O("Latitude", 41.5380, "Longitude", 2.4430),
		O("Latitude", 41.5380, "Longitude", 2.4400),
	}
	k.w.tracker.routesByID["1"] = []*Obj{
		O("coords", dir0Coords),
		O("coords", dir1Coords),
	}

	now := float64(time.Date(2026, 10, 7, 12, 0, 0, 0, madrid).UnixMilli())

	// Gap 1: matches preferred direction 0 (west -> east).
	db.recordGpsGap(O(
		"vehicleId", "2670",
		"lineCode", "L1",
		"direction", "0",
		"lostTs", now-300_000,
		"regainedTs", now-120_000,
		"gapSec", 180.0,
		"lostLat", 41.5380,
		"lostLon", 2.4410,
		"regainedLat", 41.5380,
		"regainedLon", 2.4480,
		"atTerminal", false,
		"feedWide", false,
	))

	// Gap 2: direction says 0, but travel is east -> west (matches fallback direction 1).
	db.recordGpsGap(O(
		"vehicleId", "2671",
		"lineCode", "L1",
		"direction", "0",
		"lostTs", now-250_000,
		"regainedTs", now-70_000,
		"gapSec", 180.0,
		"lostLat", 41.5380,
		"lostLon", 2.4480,
		"regainedLat", 41.5380,
		"regainedLon", 2.4410,
		"atTerminal", false,
		"feedWide", false,
	))

	// Gap 3: coordinates far from any route -> no match (path: nil, lengthM: nil).
	db.recordGpsGap(O(
		"vehicleId", "2672",
		"lineCode", "L1",
		"direction", "bad",
		"lostTs", now-200_000,
		"regainedTs", now-20_000,
		"gapSec", 180.0,
		"lostLat", 42.1000,
		"lostLon", 3.1000,
		"regainedLat", 42.1050,
		"regainedLon", 3.1050,
		"atTerminal", false,
		"feedWide", false,
	))

	res, err := execOpLocked(k, context.Background(), "getGpsGapPaths", O("ids", []any{1.0, 2.0, 3.0}))
	if err != nil {
		t.Fatalf("getGpsGapPaths failed: %v", err)
	}
	list, ok := res.([]any)
	if !ok || len(list) != 3 {
		t.Fatalf("expected 3 gap path entries, got %#v", res)
	}

	byVeh := map[string]*Obj{}
	for _, raw := range list {
		o := raw.(*Obj)
		byVeh[o.Str("vehicleId")] = o
	}
	if byVeh["2670"] == nil || byVeh["2670"].Get("path") == nil || byVeh["2670"].Num("lengthM") <= 0 {
		t.Fatalf("expected matched path for 2670, got %s", toJSON(byVeh["2670"]))
	}
	if byVeh["2671"] == nil || byVeh["2671"].Get("path") == nil || byVeh["2671"].Num("lengthM") <= 0 {
		t.Fatalf("expected fallback direction path for 2671, got %s", toJSON(byVeh["2671"]))
	}
	if byVeh["2672"] == nil || byVeh["2672"].Get("path") != nil || byVeh["2672"].Get("lengthM") != nil {
		t.Fatalf("expected nil path/lengthM for off-route 2672, got %s", toJSON(byVeh["2672"]))
	}
}

func TestWorkerExecuteDbOperationBranches(t *testing.T) {
	k, db := newTestWorkerWithDB(t)

	// Seed a small set of history records so read ops exercise real rows.
	now := float64(time.Now().UnixMilli())
	db.recordDelayLog(O(
		"vehicleId", "2670",
		"lineId", "1",
		"lineCode", "L1",
		"agency", "Mataró Bus (Avanza)",
		"stopId", "1017",
		"stopName", "Ronda Barceló",
		"delayMins", 4.0,
		"scheduledTime", "12:00:00",
		"actualTime", "12:04:00",
		"direction", "11",
		"timesSource", "derived_timetable",
		"isRealTime", true,
		"observedAt", now-60_000,
	))
	db.recordStopVisit(O(
		"vehicleId", "2670",
		"lineCode", "L1",
		"direction", "11",
		"stopName", "Ronda Barceló",
		"firstTs", now-120_000,
		"lastTs", now-60_000,
		"delayMins", 4.0,
		"sampleCount", 2.0,
		"scheduledTime", "12:00:00",
		"actualTime", "12:04:00",
		"timesSource", "derived_timetable",
		"isRealTime", true,
	))
	db.recordStopVisit(O(
		"vehicleId", "trip-r1-1",
		"lineCode", "R1",
		"stopName", "Mataró",
		"firstTs", now-180_000,
		"lastTs", now-120_000,
		"delayMins", 2.0,
		"sampleCount", 2.0,
		"scheduledTime", "12:00",
		"actualTime", "12:02",
		"timesSource", "gtfsrt",
		"isRealTime", true,
		"measuredDelayMins", 2.0,
		"source", "live",
		"measuredMethod", "gtfsrt_trip_update",
		"agencyId", "renfe_rodalies",
		"mode", "rail",
	))

	// Pre-populate avisos cache so getMataroAvisos never hits the network.
	k.w.tracker.setAvisosCache([]any{O("title", "Avís test")}, now)

	// Stub SIRI SOAP offline for getMataroLiveVehicles and getMataroStopArrivals.
	k.w.siri.soap = func(action, body string) (int, string, error) {
		if strings.Contains(action, "VehicleMonitoring") {
			return 200, `<VehicleMonitoringDelivery><Status>true</Status></VehicleMonitoringDelivery>`, nil
		}
		return 200, `<StopMonitoringDelivery><Status>true</Status></StopMonitoringDelivery>`, nil
	}

	// Stub fetchPage offline for checkScheduleDrift.
	k.daemon.fetchPage = func(u string) (string, error) {
		return "", errors.New("offline")
	}

	ctx := context.Background()
	catalog := []any{O("id", "1", "code", "L1", "name", "Línia 1")}

	// 1. getVehicleTrail
	if res, err := execOpLocked(k, ctx, "getVehicleTrail", O("vehicleId", "2670", "minutesBack", 60.0)); err != nil || res == nil {
		t.Fatalf("getVehicleTrail: res=%v err=%v", res, err)
	}

	// 2. getLineDelayStats
	if res, err := execOpLocked(k, ctx, "getLineDelayStats", O("lineCode", "L1", "hours", 24.0, "lineId", "1")); err != nil || res == nil {
		t.Fatalf("getLineDelayStats: res=%v err=%v", res, err)
	}

	// 3. getMataroAvisos
	avRes, err := execOpLocked(k, ctx, "getMataroAvisos", nil)
	if err != nil {
		t.Fatalf("getMataroAvisos err=%v", err)
	}
	if avObj, _ := avRes.(*Obj); avObj == nil || len(avObj.Arr("avisos")) != 1 {
		t.Fatalf("getMataroAvisos unexpected: %s", toJSON(avRes))
	}

	// 4. getMataroLiveVehicles (success + lastError + invalid ref error)
	if res, err := execOpLocked(k, ctx, "getMataroLiveVehicles", O("lineRef", "1")); err != nil || res == nil {
		t.Fatalf("getMataroLiveVehicles success: res=%v err=%v", res, err)
	}
	if _, err := execOpLocked(k, ctx, "getMataroLiveVehicles", O("lineRef", "bad/ref")); err == nil {
		t.Fatal("expected error for invalid lineRef in getMataroLiveVehicles")
	}
	k.w.siri.soap = func(action, body string) (int, string, error) {
		return 503, "", errors.New("siri down")
	}
	k.w.siri.cache = map[string]*siriCacheEntry{}
	if _, err := execOpLocked(k, ctx, "getMataroLiveVehicles", O("lineRef", "1")); err == nil || !strings.Contains(err.Error(), "SIRI ") {
		t.Fatalf("expected SIRI lastError from getMataroLiveVehicles, got %v", err)
	}

	// 5. getMataroStopArrivals (error via lastError + invalid stopId + success)
	if _, err := execOpLocked(k, ctx, "getMataroStopArrivals", O("stopId", "bad/stop")); err == nil {
		t.Fatal("expected error for invalid stopId in getMataroStopArrivals")
	}
	if _, err := execOpLocked(k, ctx, "getMataroStopArrivals", O("stopId", "1016", "bypassCache", true)); err == nil || !strings.Contains(err.Error(), "SIRI ") {
		t.Fatalf("expected SIRI lastError from getMataroStopArrivals, got %v", err)
	}
	k.w.siri.soap = func(action, body string) (int, string, error) {
		return 200, `<StopMonitoringDelivery><Status>true</Status></StopMonitoringDelivery>`, nil
	}
	k.w.siri.circuitOpenUntil = 0
	k.w.siri.consecutiveFailures = 0
	if res, err := execOpLocked(k, ctx, "getMataroStopArrivals", O("stopId", "1016", "bypassCache", true)); err != nil || res == nil {
		t.Fatalf("getMataroStopArrivals success: res=%v err=%v", res, err)
	}

	// 6. getJournalismReport (with explicit catalog and default registry fallback)
	if res, err := execOpLocked(k, ctx, "getJournalismReport", O("hours", 24.0, "allLinesCatalog", catalog)); err != nil || res == nil {
		t.Fatalf("getJournalismReport (with catalog): res=%v err=%v", res, err)
	}
	if res, err := execOpLocked(k, ctx, "getJournalismReport", O("hours", 24.0)); err != nil || res == nil {
		t.Fatalf("getJournalismReport (default catalog): res=%v err=%v", res, err)
	}

	// 7. getMonthlyReport
	if res, err := execOpLocked(k, ctx, "getMonthlyReport", O("month", "2026-10", "allLinesCatalog", catalog)); err != nil || res == nil {
		t.Fatalf("getMonthlyReport: res=%v err=%v", res, err)
	}

	// 8. exportDelayLogsCsv
	if res, err := execOpLocked(k, ctx, "exportDelayLogsCsv", O("hours", 24.0, "page", 1.0, "pageSize", 10.0)); err != nil || res == nil {
		t.Fatalf("exportDelayLogsCsv: res=%v err=%v", res, err)
	}

	// 9. exportStopVisitsCsv
	if res, err := execOpLocked(k, ctx, "exportStopVisitsCsv", O("hours", 24.0, "page", 1.0, "pageSize", 10.0)); err != nil || res == nil {
		t.Fatalf("exportStopVisitsCsv: res=%v err=%v", res, err)
	}

	// 10. getDelayIncidents
	if res, err := execOpLocked(k, ctx, "getDelayIncidents", O("hours", 24.0)); err != nil || res == nil {
		t.Fatalf("getDelayIncidents: res=%v err=%v", res, err)
	}

	// 11. inspectDelayIncident
	if res, err := execOpLocked(k, ctx, "inspectDelayIncident", O("lineCode", "L1", "stopName", "Ronda Barceló", "ts", now-60_000)); err != nil || res == nil {
		t.Fatalf("inspectDelayIncident: res=%v err=%v", res, err)
	}

	// 12. getRailLineStats (non-nil for seeded R1, and untyped nil for missing line)
	if res, err := execOpLocked(k, ctx, "getRailLineStats", O("agencyId", "renfe_rodalies", "line", "R1", "hours", 24.0)); err != nil || res == nil {
		t.Fatalf("getRailLineStats R1: res=%v err=%v", res, err)
	}
	if res, err := execOpLocked(k, ctx, "getRailLineStats", O("agencyId", "renfe_rodalies", "line", "R99", "hours", 24.0)); err != nil || res != nil {
		t.Fatalf("getRailLineStats R99 expected untyped nil, got res=%#v err=%v", res, err)
	}

	// 13. getNetworkReport
	if res, err := execOpLocked(k, ctx, "getNetworkReport", O("hours", 24.0)); err != nil || res == nil {
		t.Fatalf("getNetworkReport: res=%v err=%v", res, err)
	}

	// 14. getRailHistory
	if res, err := execOpLocked(k, ctx, "getRailHistory", O("agencyId", "renfe_rodalies", "line", "R1", "days", 7.0)); err != nil || res == nil {
		t.Fatalf("getRailHistory: res=%v err=%v", res, err)
	}

	// 15. getOperatorLineReport
	if res, err := execOpLocked(k, ctx, "getOperatorLineReport", O("agencyId", "renfe_rodalies", "line", "R1", "hours", 24.0)); err != nil || res == nil {
		t.Fatalf("getOperatorLineReport: res=%v err=%v", res, err)
	}

	// 16. planRail (empty endpoints returns empty itineraries without external calls)
	if _, err := execOpLocked(k, ctx, "planRail", O("departUnix", float64(time.Now().Unix()))); err != nil {
		t.Fatalf("planRail: err=%v", err)
	}

	// 17. getRailDepartures (unknown agency returns error cleanly)
	if _, err := execOpLocked(k, ctx, "getRailDepartures", O("agencyId", "unknown_agency", "code", "R1", "stopId", "S1", "direction", "0")); err == nil {
		t.Fatal("expected error for unknown agency in getRailDepartures")
	}

	// 18. getOperatorReport (with trendDays > 0 attaching trends)
	opRep, err := execOpLocked(k, ctx, "getOperatorReport", O("hours", 24.0, "trendDays", 7.0))
	if err != nil || opRep == nil {
		t.Fatalf("getOperatorReport: res=%v err=%v", opRep, err)
	}

	// 19. getGpsGapHotspots
	if res, err := execOpLocked(k, ctx, "getGpsGapHotspots", O("days", 7.0)); err != nil || res == nil {
		t.Fatalf("getGpsGapHotspots: res=%v err=%v", res, err)
	}

	// 20. getGpsGapPasses
	if res, err := execOpLocked(k, ctx, "getGpsGapPasses", O("ids", []any{1.0}, "days", 7.0)); err != nil || res == nil {
		t.Fatalf("getGpsGapPasses: res=%v err=%v", res, err)
	}

	// 21. getGpsGapPaths
	if res, err := execOpLocked(k, ctx, "getGpsGapPaths", O("ids", []any{})); err != nil || res == nil {
		t.Fatalf("getGpsGapPaths: res=%v err=%v", res, err)
	}

	// 22. generateReport (with explicit catalog and default registry fallback)
	if res, err := execOpLocked(k, ctx, "generateReport", O("hours", 24.0, "allLinesCatalog", catalog)); err != nil || res == nil {
		t.Fatalf("generateReport (with catalog): res=%v err=%v", res, err)
	}
	if res, err := execOpLocked(k, ctx, "generateReport", O("hours", 24.0)); err != nil || res == nil {
		t.Fatalf("generateReport (default catalog): res=%v err=%v", res, err)
	}

	// 23. checkScheduleDrift
	if _, err := execOpLocked(k, ctx, "checkScheduleDrift", nil); err != nil {
		t.Fatalf("checkScheduleDrift: err=%v", err)
	}

	// 24. Unknown operation returns descriptive error.
	if _, err := execOpLocked(k, nil, "noSuchOp", nil); err == nil || err.Error() != "Unknown DB operation: noSuchOp" {
		t.Fatalf("expected unknown DB operation error, got %v", err)
	}

	// derefList(nil) helper returns nil.
	if derefList(nil) != nil {
		t.Fatalf("expected derefList(nil) == nil")
	}
}

func TestMsgQueuePushLatestAndPopLocked(t *testing.T) {
	t.Run("pushLatest rejects closed queue and drops superseded frames at max", func(t *testing.T) {
		q := newMsgQueue[int]()
		if !q.pushLatest(1, 2) || !q.pushLatest(2, 2) {
			t.Fatal("expected first two pushLatest calls to succeed")
		}
		// Queue now has 2 items (== max); pushing 3 drops 1 and 2, keeping only 3.
		if !q.pushLatest(3, 2) {
			t.Fatal("expected third pushLatest to succeed after dropping older frames")
		}
		v, ok := q.pop()
		if !ok || v != 3 {
			t.Fatalf("expected latest frame 3, got ok=%v v=%d", ok, v)
		}
		q.close()
		if q.pushLatest(4, 2) {
			t.Fatal("expected pushLatest on closed queue to return false")
		}
		if _, ok := q.pop(); ok {
			t.Fatal("expected closed empty queue pop to return false")
		}
	})

	t.Run("popLocked releases large backing buffer when cap > 1024", func(t *testing.T) {
		q := newMsgQueue[int]()
		const n = 1100
		for i := 0; i < n; i++ {
			q.push(i)
		}
		for i := 0; i < n; i++ {
			v, ok := q.pop()
			if !ok || v != i {
				t.Fatalf("pop %d: got ok=%v v=%d", i, ok, v)
			}
		}
		q.mu.Lock()
		itemsNil := q.items == nil
		itemsCap := cap(q.items)
		head := q.head
		q.mu.Unlock()
		if !itemsNil || itemsCap != 0 || head != 0 {
			t.Fatalf("expected backing slice released (nil, cap=0, head=0), got nil=%v cap=%d head=%d", itemsNil, itemsCap, head)
		}
	})

	t.Run("popLocked compacts slice when head >= 64 while preserving FIFO order", func(t *testing.T) {
		q := newMsgQueue[int]()
		const total = 100
		for i := 0; i < total; i++ {
			q.push(i)
		}
		// Popping 64 items makes head==64 and head*2 (128) >= len (100), triggering compaction.
		for i := 0; i < 64; i++ {
			v, ok := q.pop()
			if !ok || v != i {
				t.Fatalf("pop %d: got ok=%v v=%d", i, ok, v)
			}
		}
		q.mu.Lock()
		headAfterCompact := q.head
		lenAfterCompact := len(q.items)
		q.mu.Unlock()
		if headAfterCompact != 0 || lenAfterCompact != total-64 {
			t.Fatalf("expected compacted head=0 len=%d, got head=%d len=%d", total-64, headAfterCompact, lenAfterCompact)
		}
		for i := 64; i < total; i++ {
			v, ok := q.pop()
			if !ok || v != i {
				t.Fatalf("post-compact pop %d: got ok=%v v=%d", i, ok, v)
			}
		}
	})
}

func TestWorkerSendToMasterReportCacheUpdate(t *testing.T) {
	var sent []serverMsg
	k := newWorker(func(m serverMsg) { sent = append(sent, m) })
	entry := newReportEntry(O("summary", O("totalVisits", 12.0)))
	orig := O("timeframeHours", 24.0, "report", entry, "meta", O("tag", "v1"))

	k.sendToMaster("REPORT_CACHE_UPDATE", orig)
	if len(sent) != 1 {
		t.Fatalf("expected 1 message, got %d", len(sent))
	}
	m := sent[0]
	if m.typ != "REPORT_CACHE_UPDATE" || m.report != entry {
		t.Fatalf("expected report extracted into serverMsg.report, got typ=%q report=%v", m.typ, m.report)
	}
	payload, _ := m.payload.(*Obj)
	if payload == nil || !payload.IsUndef("report") || payload.Num("timeframeHours") != 24.0 {
		t.Fatalf("expected report stripped and timeframeHours preserved, got %s", toJSON(payload))
	}
	// Original object must remain untouched and cloned fields isolated.
	if orig.Get("report") != entry {
		t.Fatal("expected original payload report field untouched")
	}
	orig.ObjAt("meta").Set("tag", "mutated")
	if payload.ObjAt("meta").Str("tag") != "v1" {
		t.Fatalf("expected cloned meta.tag='v1', got %q", payload.ObjAt("meta").Str("tag"))
	}
}

func TestWorkerPongPayloadObservationFallbacks(t *testing.T) {
	k := newWorker(func(serverMsg) {})
	now := float64(nowMs())

	// Empty fleet -> lastObservationAt is nil.
	k.w.mu.Lock()
	emptyPong := k.pongPayload()
	k.w.mu.Unlock()
	if emptyPong.Get("lastObservationAt") != nil || emptyPong.Num("activeVehicles") != 0 {
		t.Fatalf("expected nil lastObservationAt for empty fleet, got %s", toJSON(emptyPong))
	}

	// Inject vehicles directly into flight recorder cache to exercise all fallback branches:
	// 1. observedAt, 2. timestamp fallback, 3. ISO recordedAt fallback, 4. invalid recordedAt.
	isoTime := time.UnixMilli(int64(now) - 5_000).UTC().Format(time.RFC3339)
	isoMs, ok := parseDateJS(isoTime)
	if !ok {
		t.Fatalf("failed to parse isoTime %q", isoTime)
	}

	k.w.mu.Lock()
	k.w.fr.vehicles.Set("v-invalid", O("recordedAt", "not-a-date", "lastSeen", now))
	pInvalid := k.pongPayload()
	k.w.fr.vehicles.Clear()

	k.w.fr.vehicles.Set("v-iso", O("recordedAt", isoTime, "lastSeen", now))
	pISO := k.pongPayload()

	tsVal := now - 2_000
	k.w.fr.vehicles.Set("v-ts", O("timestamp", tsVal, "lastSeen", now))
	pTS := k.pongPayload()

	obsVal := now - 1_000
	k.w.fr.vehicles.Set("v-obs", O("observedAt", obsVal, "timestamp", tsVal, "lastSeen", now))
	pObs := k.pongPayload()
	k.w.mu.Unlock()

	if pInvalid.Get("lastObservationAt") != nil {
		t.Fatalf("expected nil lastObservationAt for invalid recordedAt, got %v", pInvalid.Get("lastObservationAt"))
	}
	if pISO.Num("lastObservationAt") != float64(isoMs) {
		t.Fatalf("expected ISO recordedAt %v, got %v", float64(isoMs), pISO.Get("lastObservationAt"))
	}
	if pTS.Num("lastObservationAt") != tsVal {
		t.Fatalf("expected timestamp fallback %v, got %v", tsVal, pTS.Get("lastObservationAt"))
	}
	if pObs.Num("lastObservationAt") != obsVal || pObs.Num("activeVehicles") != 3 {
		t.Fatalf("expected observedAt %v with 3 activeVehicles, got %v (%v)", obsVal, pObs.Get("lastObservationAt"), pObs.Get("activeVehicles"))
	}
}

func TestWorkerHandleMasterMessageBranches(t *testing.T) {
	t.Run("TRIGGER_POLL, GENERATE_REPORT, DB_REQUEST errors/cancel, and unknown type", func(t *testing.T) {
		t.Setenv("REPORTS_DIR", t.TempDir())
		loadTestMataroSchedules(t)
		var outMsgs []serverMsg
		k := newWorker(func(m serverMsg) { outMsgs = append(outMsgs, m) })
		k.db = nil
		k.daemon.db = nil

		// Stub SIRI SOAP offline and prevent special-service probe from mutating globals.
		prevProbe, prevSeen := specialLastProbe, specialLastSeen
		specialLastProbe = float64(nowMs())
		t.Cleanup(func() {
			specialLastProbe = prevProbe
			specialLastSeen = prevSeen
		})
		k.w.siri.soap = func(action, body string) (int, string, error) {
			return 200, `<VehicleMonitoringDelivery><Status>true</Status></VehicleMonitoringDelivery>`, nil
		}

		// TRIGGER_POLL runs offline and emits FLEET_UPDATE.
		k.w.mu.Lock()
		k.handleMasterMessage(workerMsg{typ: "TRIGGER_POLL"}, nil)
		k.w.mu.Unlock()
		foundFleet := false
		for _, m := range outMsgs {
			if m.typ == "FLEET_UPDATE" {
				foundFleet = true
			}
		}
		if !foundFleet {
			t.Fatalf("expected FLEET_UPDATE from TRIGGER_POLL, got %+v", outMsgs)
		}

		// GENERATE_REPORT emits REPORT_GENERATED.
		outMsgs = nil
		k.w.mu.Lock()
		k.handleMasterMessage(workerMsg{typ: "GENERATE_REPORT"}, nil)
		k.w.mu.Unlock()
		foundReportGen := false
		for _, m := range outMsgs {
			if m.typ == "REPORT_GENERATED" {
				foundReportGen = true
			}
		}
		if !foundReportGen {
			t.Fatalf("expected REPORT_GENERATED from GENERATE_REPORT, got %+v", outMsgs)
		}

		// DB_REQUEST with canceled context returns error response.
		outMsgs = nil
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		replied := false
		k.w.mu.Lock()
		k.handleMasterMessage(workerMsg{typ: "DB_REQUEST", requestID: 10, op: "getLineDelayStats", ctx: ctx}, &replied)
		k.w.mu.Unlock()
		if !replied || len(outMsgs) != 1 || outMsgs[0].ok || !strings.Contains(outMsgs[0].errMsg, "canceled") {
			t.Fatalf("unexpected canceled DB_REQUEST response: replied=%v msgs=%+v", replied, outMsgs)
		}

		// DB_REQUEST with already-replied flag suppresses duplicate send.
		outMsgs = nil
		alreadyReplied := true
		k.w.mu.Lock()
		k.handleMasterMessage(workerMsg{typ: "DB_REQUEST", requestID: 11, op: ""}, &alreadyReplied)
		k.w.mu.Unlock()
		if len(outMsgs) != 0 {
			t.Fatalf("expected 0 messages when already replied, got %+v", outMsgs)
		}

		// DB_REQUEST executing unknown op returns error response.
		outMsgs = nil
		replied = false
		k.w.mu.Lock()
		k.handleMasterMessage(workerMsg{typ: "DB_REQUEST", requestID: 12, op: "unknownOp"}, &replied)
		k.w.mu.Unlock()
		if !replied || len(outMsgs) != 1 || outMsgs[0].ok || !strings.Contains(outMsgs[0].errMsg, "Unknown DB operation") {
			t.Fatalf("unexpected unknownOp DB_REQUEST response: %+v", outMsgs)
		}

		// DB_REQUEST whose error message is empty falls back to "Error".
		outMsgs = nil
		replied = false
		k.w.siri.soap = func(action, body string) (int, string, error) {
			return 200, "", errors.New("")
		}
		k.w.siri.lastError = nil
		k.w.mu.Lock()
		// Panic with empty string inside executeDbOperation -> err = errors.New("") -> fallback "Error".
		prevDB := k.db
		k.db = nil
		k.w.mu.Unlock()
		k.w.mu.Lock()
		k.handleMasterMessage(workerMsg{typ: "DB_REQUEST", requestID: 13, op: "getVehicleTrail", args: O("vehicleId", "2670")}, &replied)
		k.db = prevDB
		k.w.mu.Unlock()
		if !replied || len(outMsgs) != 1 || outMsgs[0].ok {
			t.Fatalf("expected error DB_RESPONSE on nil DB panic, got %+v", outMsgs)
		}

		// Unknown message type is handled safely without output.
		outMsgs = nil
		k.w.mu.Lock()
		k.handleMasterMessage(workerMsg{typ: "UNKNOWN_TYPE"}, nil)
		k.w.mu.Unlock()
		if len(outMsgs) != 0 {
			t.Fatalf("expected 0 messages for unknown type, got %+v", outMsgs)
		}
	})

	t.Run("SHUTDOWN runs store flush hooks and respects short handlerDrainTimeout", func(t *testing.T) {
		k := newWorker(func(serverMsg) {})
		k.db = nil
		k.daemon.db = nil
		k.railTT = &railTimetables{open: map[string]*rtTimetable{}, mod: map[string]time.Time{}}
		var liveFlushed, busGapsFlushed atomic.Bool
		k.stopLiveD = func() { liveFlushed.Store(true) }
		k.stopBusG = func() { busGapsFlushed.Store(true) }
		k.pollerStopTimeout = 10 * time.Millisecond
		k.handlerDrainTimeout = 5 * time.Millisecond

		// Simulate a stuck in-flight handler so handlerDrainTimeout fires deterministically.
		k.handlerWG.Add(1)
		t.Cleanup(func() { k.handlerWG.Done() })

		start := time.Now()
		k.w.mu.Lock()
		k.handleMasterMessage(workerMsg{typ: "SHUTDOWN"}, nil)
		k.w.mu.Unlock()
		elapsed := time.Since(start)

		if !liveFlushed.Load() || !busGapsFlushed.Load() {
			t.Fatalf("expected stopLiveD=%v and stopBusG=%v both invoked", liveFlushed.Load(), busGapsFlushed.Load())
		}
		if elapsed > 200*time.Millisecond {
			t.Fatalf("expected short handlerDrainTimeout (~5ms), took %v", elapsed)
		}
		select {
		case <-k.exited:
		default:
			t.Fatal("expected k.exited closed after SHUTDOWN")
		}
	})
}

func TestWorkerBootFailureAndDbEdgeCases(t *testing.T) {
	t.Run("boot exits cleanly when SQLite initialization fails", func(t *testing.T) {
		tmp := t.TempDir()
		blocker := filepath.Join(tmp, "not-a-dir")
		if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		k := newWorker(func(serverMsg) {})
		k.db.dbPath = filepath.Join(blocker, "history.db")

		k.boot()

		select {
		case <-k.exited:
		default:
			t.Fatal("expected worker exited when db.init fails during boot")
		}
	})

	t.Run("getGtfsFeedHealth with nil railTT and canceled context", func(t *testing.T) {
		k := newWorker(func(serverMsg) {})
		k.railTT = nil
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := execOpLocked(k, ctx, "getGtfsFeedHealth", O()); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled from getGtfsFeedHealth, got %v", err)
		}
	})
}

func TestWorkerShutdownDbQueueWaitGroupRace(t *testing.T) {
	const numReqs = 64
	respCh := make(chan serverMsg, numReqs+8)

	k, db := newTestWorkerWithDB(t)
	k.out = func(m serverMsg) {
		if m.typ == "DB_RESPONSE" {
			respCh <- m
		}
	}

	go k.dispatch()

	for i := 1; i <= numReqs; i++ {
		if !k.inbox.push(workerMsg{
			typ:       "DB_REQUEST",
			requestID: float64(i),
			op:        "getVehicleTrail",
			args:      O("vehicleId", "2670"),
		}) {
			t.Fatalf("failed to enqueue DB_REQUEST %d", i)
		}
	}
	if !k.inbox.push(workerMsg{typ: "SHUTDOWN"}) {
		t.Fatal("failed to enqueue SHUTDOWN")
	}

	select {
	case <-k.exited:
	case <-time.After(10 * time.Second):
		t.Fatal("worker did not exit cleanly after 64 DB_REQUESTs and SHUTDOWN")
	}

	if db.ensureOpen() {
		t.Fatal("expected SQLite DB to be closed after worker exit")
	}

	seen := make(map[float64]serverMsg, numReqs)
	for i := 0; i < numReqs; i++ {
		select {
		case resp := <-respCh:
			if resp.typ != "DB_RESPONSE" {
				t.Fatalf("unexpected message type: %+v", resp)
			}
			if resp.requestID < 1 || resp.requestID > numReqs {
				t.Fatalf("unexpected requestID %v in %+v", resp.requestID, resp)
			}
			if _, dup := seen[resp.requestID]; dup {
				t.Fatalf("duplicate DB_RESPONSE for requestID %v", resp.requestID)
			}
			if !resp.ok && resp.errMsg == "" {
				t.Fatalf("expected non-empty errMsg for failed DB_RESPONSE: %+v", resp)
			}
			seen[resp.requestID] = resp
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for DB_RESPONSE (%d/%d received)", len(seen), numReqs)
		}
	}

	// Late DB_REQUEST after shutdown must be rejected without touching the closed DB.
	replied := false
	k.w.mu.Lock()
	k.handleMasterMessage(workerMsg{
		typ:       "DB_REQUEST",
		requestID: 999,
		op:        "getVehicleTrail",
		args:      O("vehicleId", "2670"),
	}, &replied)
	k.w.mu.Unlock()
	if !replied {
		t.Fatal("expected late post-shutdown DB_REQUEST to reply")
	}
	select {
	case resp := <-respCh:
		if resp.requestID != 999 || resp.ok || !strings.Contains(resp.errMsg, "shutting down") {
			t.Fatalf("unexpected post-shutdown DB_RESPONSE: %+v", resp)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for post-shutdown DB_RESPONSE")
	}
}

func TestWorkerForceStopClosesDBStoreHooksAndExited(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "transit_history.db")
	t.Setenv("DB_PATH", dbPath)

	k := newWorker(func(serverMsg) {})
	if !k.db.init() {
		t.Fatal("expected initial HistoryDB.init() to succeed")
	}

	var liveCalls, busCalls atomic.Int32
	k.pollersMu.Lock()
	k.stopLiveD = func() { liveCalls.Add(1) }
	k.stopBusG = func() { busCalls.Add(1) }
	k.pollersMu.Unlock()

	// Hold k.w.mu to simulate a wedged worker goroutine.
	k.w.mu.Lock()
	k.forceStop()
	// Calling forceStop a second time must be idempotent.
	k.forceStop()
	k.w.mu.Unlock()

	if !k.db.isClosed() {
		t.Fatal("expected k.db.isClosed() == true after forceStop")
	}
	k.db.handleMu.Lock()
	dbNil := k.db.db == nil
	connNil := k.db.conn == nil
	readDBNil := k.db.readDB == nil
	k.db.handleMu.Unlock()
	if !dbNil || !connNil || !readDBNil {
		t.Fatalf("expected all SQLite handles closed and nil after forceStop, got dbNil=%v connNil=%v readDBNil=%v", dbNil, connNil, readDBNil)
	}

	select {
	case <-k.exited:
	default:
		t.Fatal("expected k.exited closed after forceStop")
	}

	if liveCalls.Load() != 1 || busCalls.Load() != 1 {
		t.Fatalf("expected store hooks to run once each, got stopLiveD=%d stopBusG=%d", liveCalls.Load(), busCalls.Load())
	}

	// Verify a replacement HistoryDB on the same path initializes and operates cleanly without SQLITE_BUSY.
	replacement := newHistoryDB()
	t.Cleanup(func() { replacement.close() })
	if !replacement.init() {
		t.Fatal("expected replacement HistoryDB.init() to succeed without SQLITE_BUSY")
	}
	now := float64(time.Now().UnixMilli())
	replacement.recordVehicleSnapshot(O(
		"vehicleId", "2670",
		"lineId", "1",
		"lineCode", "L1",
		"lat", 41.538,
		"lon", 2.445,
		"timestamp", now,
	))
	trail := replacement.getVehicleTrail("2670", 10)
	if len(trail) != 1 {
		t.Fatalf("expected replacement HistoryDB to read back inserted snapshot, got %d rows", len(trail))
	}
}

func TestWorkerForceStopWedgedWriteMuAndStoreTimeout(t *testing.T) {
	t.Run("wedged writeMu does not block forceStop and subsequent close is idempotent", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "transit_history.db")
		t.Setenv("DB_PATH", dbPath)

		k := newWorker(func(serverMsg) {})
		if !k.db.init() {
			t.Fatal("expected HistoryDB.init() to succeed")
		}

		// Simulate a worker wedged while holding both k.w.mu and k.db.writeMu.
		k.w.mu.Lock()
		k.db.writeMu.Lock()

		done := make(chan struct{})
		go func() {
			k.forceStop()
			close(done)
		}()

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			k.db.writeMu.Unlock()
			k.w.mu.Unlock()
			t.Fatal("forceStop blocked while k.db.writeMu was held")
		}

		if !k.db.isClosed() {
			k.db.writeMu.Unlock()
			k.w.mu.Unlock()
			t.Fatal("expected k.db.isClosed() == true after forceStop")
		}
		k.db.handleMu.Lock()
		dbNil := k.db.db == nil
		readDBNil := k.db.readDB == nil
		k.db.handleMu.Unlock()
		if !dbNil || !readDBNil {
			k.db.writeMu.Unlock()
			k.w.mu.Unlock()
			t.Fatalf("expected db and readDB closed even when writeMu is held, got dbNil=%v readDBNil=%v", dbNil, readDBNil)
		}
		select {
		case <-k.exited:
		default:
			k.db.writeMu.Unlock()
			k.w.mu.Unlock()
			t.Fatal("expected k.exited closed after forceStop")
		}

		k.db.writeMu.Unlock()
		k.w.mu.Unlock()

		// Subsequent normal close must be idempotent and clean up the remaining conn reference.
		k.db.close()
		k.db.handleMu.Lock()
		allNil := k.db.db == nil && k.db.conn == nil && k.db.readDB == nil
		k.db.handleMu.Unlock()
		if !allNil {
			t.Fatal("expected all handles nil after subsequent close()")
		}

		replacement := newHistoryDB()
		t.Cleanup(func() { replacement.close() })
		if !replacement.init() {
			t.Fatal("expected replacement HistoryDB.init() to succeed after wedged forceStop")
		}
	})

	t.Run("hanging store hook respects bounded timeout", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "transit_history.db")
		t.Setenv("DB_PATH", dbPath)

		k := newWorker(func(serverMsg) {})
		if !k.db.init() {
			t.Fatal("expected HistoryDB.init() to succeed")
		}
		k.storeStopTimeout = 20 * time.Millisecond

		releaseStore := make(chan struct{})
		t.Cleanup(func() { close(releaseStore) })
		var busCalls atomic.Int32

		k.pollersMu.Lock()
		k.stopLiveD = func() { <-releaseStore }
		k.stopBusG = func() { busCalls.Add(1) }
		k.pollersMu.Unlock()

		start := time.Now()
		k.w.mu.Lock()
		k.forceStop()
		k.w.mu.Unlock()
		elapsed := time.Since(start)

		if elapsed > 500*time.Millisecond {
			t.Fatalf("expected forceStop to respect short storeStopTimeout, took %v", elapsed)
		}
		if busCalls.Load() != 1 {
			t.Fatalf("expected non-hanging store hook stopBusG to run once, got %d", busCalls.Load())
		}
		if !k.db.isClosed() {
			t.Fatal("expected k.db.isClosed() == true after forceStop timeout")
		}
		select {
		case <-k.exited:
		default:
			t.Fatal("expected k.exited closed after forceStop timeout")
		}
	})
}

func TestPlanRailIsReadOnlyAndDoesNotBlockPing(t *testing.T) {
	t.Setenv("REPORTS_DIR", t.TempDir())
	if !isReadOnlyDbOp("planRail") {
		t.Fatal("expected isReadOnlyDbOp(\"planRail\") to be true")
	}

	feeds, _ := buildSyntheticMultiAgencyFeeds(12)
	envK, _ := setupMultiAgencyRailPlanEnv(t, feeds)

	respCh := make(chan serverMsg, 16)
	pongCh := make(chan serverMsg, 16)
	k := newWorker(func(m serverMsg) {
		switch m.typ {
		case "DB_RESPONSE":
			respCh <- m
		case "PONG":
			pongCh <- m
		}
	})
	k.railTT = envK.railTT

	depart := time.Date(2026, 5, 12, 10, 0, 0, 0, madrid).Unix()
	args := O(
		"from", O("name", "Origin Point", "lat", 41.3845, "lon", 2.1700, "hasPoint", true, "explicitPoint", true),
		"to", O("name", "Dest Point", "lat", 41.4295, "lon", 2.1700, "hasPoint", true, "explicitPoint", true),
		"departUnix", float64(depart),
		"walkingSpeed", 80.0,
		"maxWalkingDistance", 2000.0,
		"preference", "fastest",
	)

	// Verify executeDbOperation runs cleanly without nested await / double-unlock panic.
	res, err := execOpLocked(k, context.Background(), "planRail", args)
	if err != nil {
		t.Fatalf("execOpLocked(planRail) failed: %v", err)
	}
	resObj, _ := res.(*Obj)
	if resObj == nil || len(resObj.Arr("itineraries")) == 0 {
		t.Fatalf("expected non-empty itineraries from planRail, got %s", toJSON(res))
	}

	// Verify handleMasterMessage clones the response via passJSON inside k.w.await cleanly.
	replied := false
	k.w.mu.Lock()
	k.handleMasterMessage(workerMsg{
		typ:       "DB_REQUEST",
		requestID: 1,
		op:        "planRail",
		args:      args,
		ctx:       context.Background(),
	}, &replied)
	k.w.mu.Unlock()
	if !replied {
		t.Fatal("expected handleMasterMessage to reply to planRail")
	}
	select {
	case resp := <-respCh:
		if !resp.ok || resp.requestID != 1 {
			t.Fatalf("unexpected planRail DB_RESPONSE: %+v", resp)
		}
		outObj, _ := resp.result.(*Obj)
		if outObj == nil || len(outObj.Arr("itineraries")) == 0 {
			t.Fatalf("expected cloned itineraries in DB_RESPONSE, got %s", toJSON(resp.result))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for planRail DB_RESPONSE")
	}

	// Verify dispatch handles concurrent planRail and PING without stalling PING.
	go k.dispatch()
	t.Cleanup(func() {
		k.inbox.push(workerMsg{typ: "SHUTDOWN"})
		select {
		case <-k.exited:
		case <-time.After(5 * time.Second):
		}
	})

	for i := 2; i <= 5; i++ {
		if !k.inbox.push(workerMsg{
			typ:       "DB_REQUEST",
			requestID: float64(i),
			op:        "planRail",
			args:      args,
			ctx:       context.Background(),
		}) {
			t.Fatalf("failed to enqueue planRail %d", i)
		}
	}
	if !k.inbox.push(workerMsg{typ: "PING"}) {
		t.Fatal("failed to enqueue PING")
	}

	select {
	case pong := <-pongCh:
		if pong.typ != "PONG" {
			t.Fatalf("unexpected pong message: %+v", pong)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for PONG while planRail was running")
	}

	for i := 0; i < 4; i++ {
		select {
		case resp := <-respCh:
			if !resp.ok {
				t.Fatalf("planRail request %v failed: %s", resp.requestID, resp.errMsg)
			}
		case <-time.After(15 * time.Second):
			t.Fatalf("timed out waiting for planRail DB_RESPONSE %d/4", i+1)
		}
	}
}

func TestPlanRailWorkerLockContention(t *testing.T) {
	t.Setenv("REPORTS_DIR", t.TempDir())
	feeds, _ := buildSyntheticMultiAgencyFeeds(30)
	envK, _ := setupMultiAgencyRailPlanEnv(t, feeds)

	respCh := make(chan serverMsg, 64)
	k := newWorker(func(m serverMsg) {
		if m.typ == "DB_RESPONSE" {
			respCh <- m
		}
	})
	k.railTT = envK.railTT

	depart := time.Date(2026, 5, 12, 10, 0, 0, 0, madrid).Unix()
	args := O(
		"from", O("name", "Origin Point", "lat", 41.3845, "lon", 2.1700, "hasPoint", true, "explicitPoint", true),
		"to", O("name", "Dest Point", "lat", 41.4295, "lon", 2.1700, "hasPoint", true, "explicitPoint", true),
		"departUnix", float64(depart),
		"walkingSpeed", 80.0,
		"maxWalkingDistance", 2000.0,
		"preference", "fastest",
	)

	// Warm up SQLite handle pool and catalog snapshot before measuring lock contention.
	k.runMessage(workerMsg{
		typ:       "DB_REQUEST",
		requestID: 1,
		op:        "planRail",
		args:      args,
		ctx:       context.Background(),
	})
	warmResp := <-respCh
	if !warmResp.ok {
		t.Fatalf("warmup planRail failed: %s", warmResp.errMsg)
	}
	if outObj, _ := warmResp.result.(*Obj); outObj == nil || len(outObj.Arr("itineraries")) == 0 {
		t.Fatalf("warmup expected >= 1 itinerary, got %s", toJSON(warmResp.result))
	}

	measureContention := func(name string, concurrency, iters int) (maxWait time.Duration, stalls1ms, stalls5ms, stalls10ms int) {
		stopProbe := make(chan struct{})
		probeDone := make(chan struct{})
		go func() {
			defer close(probeDone)
			for {
				select {
				case <-stopProbe:
					return
				default:
				}
				start := time.Now()
				k.w.mu.Lock()
				wait := time.Since(start)
				k.w.mu.Unlock()
				if wait > maxWait {
					maxWait = wait
				}
				if wait >= time.Millisecond {
					stalls1ms++
				}
				if wait >= 5*time.Millisecond {
					stalls5ms++
				}
				if wait >= 10*time.Millisecond {
					stalls10ms++
				}
				time.Sleep(100 * time.Microsecond)
			}
		}()

		var reqID atomic.Int64
		reqID.Store(10)
		var wg sync.WaitGroup
		for g := 0; g < concurrency; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < iters; i++ {
					id := float64(reqID.Add(1))
					k.runMessage(workerMsg{
						typ:       "DB_REQUEST",
						requestID: id,
						op:        "planRail",
						args:      args,
						ctx:       context.Background(),
					})
				}
			}()
		}
		wg.Wait()
		close(stopProbe)
		<-probeDone

		total := concurrency * iters
		for i := 0; i < total; i++ {
			resp := <-respCh
			if !resp.ok {
				t.Fatalf("%s: planRail request %v failed: %s", name, resp.requestID, resp.errMsg)
			}
		}
		t.Logf("%s (concurrency=%d, iters=%d): maxWait=%v stalls>=1ms=%d stalls>=5ms=%d stalls>=10ms=%d",
			name, concurrency, iters, maxWait, stalls1ms, stalls5ms, stalls10ms)
		return maxWait, stalls1ms, stalls5ms, stalls10ms
	}

	singleMax, single1ms, single5ms, _ := measureContention("single-request", 1, 5)
	if single5ms > 0 {
		t.Fatalf("expected 0 stalls >= 5ms on single-request planRail, got %d (maxWait=%v, stalls>=1ms=%d)", single5ms, singleMax, single1ms)
	}

	concMax, _, _, conc10ms := measureContention("4-way-concurrency", 4, 3)
	if conc10ms > 0 {
		t.Fatalf("expected 0 stalls >= 10ms under 4-way planRail concurrency, got %d (maxWait=%v)", conc10ms, concMax)
	}
}
