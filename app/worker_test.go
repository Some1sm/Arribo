package main

import (
	"context"
	"errors"
	"math"
	"strings"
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
