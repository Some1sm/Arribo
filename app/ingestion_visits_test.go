package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func loadTestMataroSchedules(t *testing.T) {
	t.Helper()
	data := filepath.Join("..", "src", "data")
	if err := loadSchedules(
		filepath.Join(data, "mataro_schedules.seasons.json"),
		filepath.Join(data, "mataro_schedules.json"),
	); err != nil {
		t.Fatalf("loadSchedules: %v", err)
	}
}

func newTestDaemon(t *testing.T) (*IngestionDaemon, *HistoryDB) {
	t.Helper()
	loadTestMataroSchedules(t)
	db := newTestHistoryDB(t)
	w := newWorld("test")
	d := newIngestionDaemon(w, db, newReportCache(w))
	return d, db
}

type recordedVisit struct {
	stopName          string
	scheduledTime     string
	measuredDelayMins sql.NullFloat64
	measuredMethod    string
	tripAgrees        sql.NullFloat64
}

func fetchRecordedVisits(t *testing.T, db *HistoryDB) []recordedVisit {
	t.Helper()
	rows, err := db.conn.QueryContext(context.Background(), `
		SELECT stop_name, scheduled_time, measured_delay_mins, measured_method, trip_agrees
		FROM stop_visits
		ORDER BY id ASC
	`)
	if err != nil {
		t.Fatalf("query stop_visits: %v", err)
	}
	defer rows.Close()
	var out []recordedVisit
	for rows.Next() {
		var r recordedVisit
		if err := rows.Scan(&r.stopName, &r.scheduledTime, &r.measuredDelayMins, &r.measuredMethod, &r.tripAgrees); err != nil {
			t.Fatalf("scan stop_visits: %v", err)
		}
		out = append(out, r)
	}
	return out
}

// weekdayDepartureMs returns a Europe/Madrid epoch ms for a Wednesday midday
// departure on the active schedule so the test is season-independent.
func weekdayDepartureMs(t *testing.T, lineID, direction, stopID string) (int64, string) {
	t.Helper()
	deps := getDeparturesForStop(lineID, direction, stopID, "weekday", "")
	if len(deps) < 10 {
		t.Fatalf("expected >=10 weekday departures for L%s dir %s stop %s, got %d", lineID, direction, stopID, len(deps))
	}
	dep := deps[len(deps)/2]
	sec := int(timeStringToSeconds(dep))
	// 2026-10-07 is a Wednesday (non-holiday weekday).
	tm := time.Date(2026, 10, 7, sec/3600, (sec%3600)/60, sec%60, 0, madrid)
	return tm.UnixMilli(), dep
}

func makeBusSample(vehID, dir, toStop string, toSeq any, observedAt float64, delayMins any, distM float64, layover bool) *Obj {
	b := O(
		"vehicleId", vehID,
		"direction", dir,
		"toStop", toStop,
		"toSeq", toSeq,
		"observedAt", observedAt,
		"delayMins", delayMins,
		"hasDelay", delayMins != nil,
		"speedKmh", 20.0,
		"hasSpeed", true,
		"lat", 41.538,
		"lon", 2.445,
		"distanceToNextMeters", distM,
		"isTerminalLayover", layover,
		"isEstimated", false,
		"isRealTime", true,
	)
	return b
}

func ingestBusLocked(d *IngestionDaemon, lineID string, bus *Obj) {
	d.w.mu.Lock()
	defer d.w.mu.Unlock()
	d.ingestBus(lineID, bus)
}

func fetchRecordedDelayLogCount(t *testing.T, db *HistoryDB, vehicleID string) int {
	t.Helper()
	var n int
	if err := db.conn.QueryRowContext(context.Background(), `
		SELECT COUNT(*) FROM delay_logs WHERE vehicle_id = ?
	`, vehicleID).Scan(&n); err != nil {
		t.Fatalf("query delay_logs count: %v", err)
	}
	return n
}

func fetchRecordedVisitCountForVehicle(t *testing.T, db *HistoryDB, vehicleID string) int {
	t.Helper()
	var n int
	if err := db.conn.QueryRowContext(context.Background(), `
		SELECT COUNT(*) FROM stop_visits WHERE vehicle_id = ?
	`, vehicleID).Scan(&n); err != nil {
		t.Fatalf("query stop_visits count: %v", err)
	}
	return n
}

func fetchRecordedGpsGapCount(t *testing.T, db *HistoryDB, vehicleID string) int {
	t.Helper()
	var n int
	if err := db.conn.QueryRowContext(context.Background(), `
		SELECT COUNT(*) FROM gps_gaps WHERE vehicle_id = ?
	`, vehicleID).Scan(&n); err != nil {
		t.Fatalf("query gps_gaps count: %v", err)
	}
	return n
}

func flushExpiredVisitsLocked(d *IngestionDaemon, now float64) {
	d.w.mu.Lock()
	defer d.w.mu.Unlock()
	d.flushExpiredVisits(now)
}

func TestIngestBusTimeoutSplitDoesNotStampSampleTs(t *testing.T) {
	d, db := newTestDaemon(t)
	depMs, _ := weekdayDepartureMs(t, "1", "11", "1017") // Ronda Barceló, seq 2

	t0 := float64(depMs + 60_000) // +1 min after scheduled
	tLate := t0 + 10*60*1000      // +10 min later (> 5 min timeout)

	now := t0
	d.nowFn = func() float64 { return now }

	ingestBusLocked(d, "1", makeBusSample("2670", "11", "Ronda Barceló", 2, t0, 1.0, 120, false))
	now = tLate
	ingestBusLocked(d, "1", makeBusSample("2670", "11", "Pl. Doctor Fleming", 3, tLate, 2.0, 120, false))

	visits := fetchRecordedVisits(t, db)
	if len(visits) != 1 {
		t.Fatalf("expected 1 flushed visit, got %d", len(visits))
	}
	v := visits[0]
	if v.stopName != "Ronda Barceló" {
		t.Fatalf("stopName = %q, want Ronda Barceló", v.stopName)
	}
	if !v.measuredDelayMins.Valid || v.measuredDelayMins.Float64 != 1 {
		t.Fatalf("measured_delay_mins = %+v, want 1 (from lastObservedAt, not timeout sampleTs)", v.measuredDelayMins)
	}
	if v.measuredMethod != "operator_trip" {
		t.Fatalf("measured_method = %q, want operator_trip", v.measuredMethod)
	}
}

func TestIngestBusLayoverEntryFlushesOpenVisit(t *testing.T) {
	d, db := newTestDaemon(t)
	depMs, _ := weekdayDepartureMs(t, "1", "11", "1017")

	t0 := float64(depMs + 2*60_000) // +2 min after scheduled
	tLayover := t0 + 15*60*1000     // 15 min later at terminal layover

	now := t0
	d.nowFn = func() float64 { return now }

	ingestBusLocked(d, "1", makeBusSample("2671", "11", "Ronda Barceló", 2, t0, 2.0, 120, false))
	if d.openVisits.Len() != 1 {
		t.Fatalf("expected 1 open visit before layover, got %d", d.openVisits.Len())
	}

	// Layover entry (even with nil delay) must immediately flush and remove the open visit.
	now = tLayover
	ingestBusLocked(d, "1", makeBusSample("2671", "11", "Rodalies", 1, tLayover, nil, 10, true))
	if d.openVisits.Len() != 0 {
		t.Fatalf("expected 0 open visits after layover, got %d", d.openVisits.Len())
	}

	visits := fetchRecordedVisits(t, db)
	if len(visits) != 1 {
		t.Fatalf("expected 1 flushed visit on layover, got %d", len(visits))
	}
	v := visits[0]
	if !v.measuredDelayMins.Valid || v.measuredDelayMins.Float64 != 2 {
		t.Fatalf("measured_delay_mins = %+v, want 2 (from lastObservedAt, not layover timestamp)", v.measuredDelayMins)
	}
}

func TestIngestBusOutOfOrderSplitDoesNotStampSampleTs(t *testing.T) {
	d, db := newTestDaemon(t)
	depMs, _ := weekdayDepartureMs(t, "1", "11", "1017")

	t0 := float64(depMs + 3*60_000) // +3 min after scheduled
	tOld := t0 - 3*60*1000          // 3 min earlier (< firstTs - 60000)

	d.nowFn = func() float64 { return t0 }

	ingestBusLocked(d, "1", makeBusSample("2672", "11", "Ronda Barceló", 2, t0, 3.0, 120, false))
	ingestBusLocked(d, "1", makeBusSample("2672", "11", "Pl. Doctor Fleming", 3, tOld, 1.0, 120, false))

	visits := fetchRecordedVisits(t, db)
	if len(visits) != 1 {
		t.Fatalf("expected 1 flushed visit, got %d", len(visits))
	}
	v := visits[0]
	if !v.measuredDelayMins.Valid || v.measuredDelayMins.Float64 != 3 {
		t.Fatalf("measured_delay_mins = %+v, want 3 (from lastObservedAt, not out-of-order sampleTs)", v.measuredDelayMins)
	}
}

func TestIngestBusAdjacentTransitionInfersPassingAtFromSampleTs(t *testing.T) {
	d, db := newTestDaemon(t)
	depMs, _ := weekdayDepartureMs(t, "1", "11", "1017")

	t0 := float64(depMs + 60_000) // +1 min after scheduled (not within30)
	tNext := t0 + 2*60*1000       // +3 min after scheduled (adjacent stop within 5 min)

	now := t0
	d.nowFn = func() float64 { return now }

	ingestBusLocked(d, "1", makeBusSample("2673", "11", "Ronda Barceló", 2, t0, 1.0, 120, false))
	now = tNext
	ingestBusLocked(d, "1", makeBusSample("2673", "11", "Pl. Doctor Fleming", 3, tNext, 2.0, 120, false))

	visits := fetchRecordedVisits(t, db)
	if len(visits) != 1 {
		t.Fatalf("expected 1 flushed visit, got %d", len(visits))
	}
	v := visits[0]
	if !v.measuredDelayMins.Valid || v.measuredDelayMins.Float64 != 3 {
		t.Fatalf("measured_delay_mins = %+v, want 3 (inferred passingAt from adjacent sampleTs)", v.measuredDelayMins)
	}
	if v.measuredMethod != "operator_trip" {
		t.Fatalf("measured_method = %q, want operator_trip", v.measuredMethod)
	}
}

func TestFlushVisitPassesToSeqForDuplicateLoopStops(t *testing.T) {
	d, db := newTestDaemon(t)
	// L3 dir "11" visits "TecnoCampus" twice: seq 2 (id 1173) and seq 6 (id 1177).
	depMs, _ := weekdayDepartureMs(t, "3", "11", "1177")
	t0 := float64(depMs + 60_000) // +1 min after seq 6 departure
	d.nowFn = func() float64 { return t0 }

	// Backward compatibility: ToSeq=Undefined still treats duplicate stop name as ambiguous.
	amb := matchTrip(MatchArgs{
		LineID:    "3",
		Direction: "11",
		ToSeq:     Undefined,
		StopName:  "TecnoCampus",
		DelayMins: Undefined,
		At:        t0,
	})
	if amb.Bool("matched") || amb.Str("reason") != "ambiguous stop name in schedule" {
		t.Fatalf("expected ambiguous match without ToSeq, got matched=%v reason=%q", amb.Bool("matched"), amb.Str("reason"))
	}

	ingestBusLocked(d, "3", makeBusSample("2674", "11", "TecnoCampus", 6, t0, 1.0, 20, false))
	d.w.mu.Lock()
	d.flushAllVisits()
	d.w.mu.Unlock()

	visits := fetchRecordedVisits(t, db)
	if len(visits) != 1 {
		t.Fatalf("expected 1 flushed visit, got %d", len(visits))
	}
	v := visits[0]
	if !v.tripAgrees.Valid || v.tripAgrees.Float64 != 1.0 {
		t.Fatalf("trip_agrees = %+v, want 1.0 when toSeq disambiguates loop stop", v.tripAgrees)
	}
	if !v.measuredDelayMins.Valid || v.measuredDelayMins.Float64 != 1 {
		t.Fatalf("measured_delay_mins = %+v, want 1", v.measuredDelayMins)
	}
	if v.measuredMethod != "operator_trip" {
		t.Fatalf("measured_method = %q, want operator_trip", v.measuredMethod)
	}
}

func TestMatchTripPostMidnightCarryover(t *testing.T) {
	scheduleMu.Lock()
	origSeasonGrids := seasonGrids
	origSeasonKeys := seasonKeys
	origLegacyGrid := legacyGrid
	origActiveCache := activeCache
	scheduleMu.Unlock()
	t.Cleanup(func() {
		scheduleMu.Lock()
		seasonGrids = origSeasonGrids
		seasonKeys = origSeasonKeys
		legacyGrid = origLegacyGrid
		activeCache = origActiveCache
		scheduleMu.Unlock()
	})

	stopObj := O("id", "S1", "seq", 1.0, "name", "Stop One")
	stops := []*SchedStop{{ID: "S1", Seq: 1, Name: "Stop One", Raw: stopObj}}
	dir := &SchedDirection{
		DirID:       "0",
		PathID:      "11",
		Direction:   "0",
		Stops:       stops,
		HasDayTrips: true,
		Schedules: map[string][]string{
			"saturday": {"23:45", "23:55", "00:05"},
			"sunday":   {"00:25", "07:00", "07:20"},
		},
		DayTrips: map[string][]tripRow{
			// Saturday runs past midnight (24:05 = 86700s => EndSec = 87900 > 86400).
			"saturday": {
				{S: []float64{23*3600 + 45*60}},
				{S: []float64{23*3600 + 55*60}},
				{S: []float64{24*3600 + 5*60}},
			},
			// Sunday has a 00:25 trip (farther from 00:08) and morning service at 07:00.
			"sunday": {
				{S: []float64{0*3600 + 25*60}},
				{S: []float64{7*3600 + 0*60}},
				{S: []float64{7*3600 + 20*60}},
			},
		},
	}
	line := &SchedLine{
		LineID:     "1",
		Code:       "L1",
		Directions: map[string]*SchedDirection{"0": dir},
		DirKeys:    []string{"0"},
	}
	scheduleMu.Lock()
	seasonGrids = nil
	seasonKeys = nil
	activeCache = nil
	legacyGrid = &schedGrid{
		lines: map[string]*SchedLine{"1": line},
		keys:  []string{"1"},
	}
	scheduleMu.Unlock()

	// 2026-10-11 is a Sunday; previous day 2026-10-10 is Saturday.
	// Case A: Sunday 00:07 with delay +2 min -> matches Saturday's 24:05 (00:05) trip.
	at0007 := time.Date(2026, 10, 11, 0, 7, 0, 0, madrid).UnixMilli()
	m := matchTrip(MatchArgs{
		LineID:    "1",
		Direction: "0",
		ToSeq:     Undefined,
		StopName:  "Stop One",
		DelayMins: 2.0,
		At:        float64(at0007),
	})
	if !m.Bool("matched") {
		t.Fatalf("Case A: expected match, got reason=%q", m.Str("reason"))
	}
	if m.Str("dayType") != "saturday" || m.Str("scheduledTime") != "00:05:00" || m.Num("residualMinutes") != 0 {
		t.Fatalf("Case A: got dayType=%q sched=%q residual=%v, want saturday 00:05:00 0",
			m.Str("dayType"), m.Str("scheduledTime"), m.Get("residualMinutes"))
	}

	// Case B: Sunday 00:08 with no delay (nearest-trip check) -> Saturday 00:05 (+3 min) beats Sunday 00:25 (-17 min).
	at0008 := time.Date(2026, 10, 11, 0, 8, 0, 0, madrid).UnixMilli()
	m = matchTrip(MatchArgs{
		LineID:    "1",
		Direction: "0",
		ToSeq:     Undefined,
		StopName:  "Stop One",
		DelayMins: Undefined,
		At:        float64(at0008),
	})
	if !m.Bool("matched") || m.Str("dayType") != "saturday" || m.Str("scheduledTime") != "00:05:00" {
		t.Fatalf("Case B: expected saturday 00:05:00, got matched=%v dayType=%q sched=%q residual=%v",
			m.Bool("matched"), m.Str("dayType"), m.Str("scheduledTime"), m.Get("residualMinutes"))
	}

	// Case C: Sunday 00:02 with delay +7 min -> matches Saturday's 23:55 trip across midnight.
	at0002 := time.Date(2026, 10, 11, 0, 2, 0, 0, madrid).UnixMilli()
	m = matchTrip(MatchArgs{
		LineID:    "1",
		Direction: "0",
		ToSeq:     Undefined,
		StopName:  "Stop One",
		DelayMins: 7.0,
		At:        float64(at0002),
	})
	if !m.Bool("matched") || m.Str("dayType") != "saturday" || m.Str("scheduledTime") != "23:55:00" || m.Str("actualTime") != "00:02:00" {
		t.Fatalf("Case C: expected saturday 23:55:00 -> 00:02:00, got matched=%v dayType=%q sched=%q actual=%q",
			m.Bool("matched"), m.Str("dayType"), m.Str("scheduledTime"), m.Str("actualTime"))
	}

	// Case D: Sunday 07:02 (outside carryover window) -> matches Sunday's 07:00 trip.
	at0702 := time.Date(2026, 10, 11, 7, 2, 0, 0, madrid).UnixMilli()
	m = matchTrip(MatchArgs{
		LineID:    "1",
		Direction: "0",
		ToSeq:     Undefined,
		StopName:  "Stop One",
		DelayMins: 2.0,
		At:        float64(at0702),
	})
	if !m.Bool("matched") || m.Str("dayType") != "sunday" || m.Str("scheduledTime") != "07:00:00" {
		t.Fatalf("Case D: expected sunday 07:00:00, got matched=%v dayType=%q sched=%q",
			m.Bool("matched"), m.Str("dayType"), m.Str("scheduledTime"))
	}
}

func TestResolveObservedAt(t *testing.T) {
	tsISO := "2026-10-07T12:34:56.000Z"
	parsedISO, ok := parseDateJS(tsISO)
	if !ok || parsedISO <= 0 {
		t.Fatalf("expected parseDateJS(%q) to succeed", tsISO)
	}

	cases := []struct {
		name      string
		bus       *Obj
		isDerived bool
		want      any
	}{
		{
			name:      "direct observedAt wins",
			bus:       O("observedAt", 1700000001000.0, "freshness", O("observedAt", 1700000002000.0), "timestamp", 1700000003000.0),
			isDerived: true,
			want:      1700000001000.0,
		},
		{
			name:      "freshness observedAt used when direct missing",
			bus:       O("observedAt", 0.0, "freshness", O("observedAt", 1700000002000.0)),
			isDerived: true,
			want:      1700000002000.0,
		},
		{
			name:      "non-object freshness falls through to timestamp",
			bus:       O("freshness", "invalid", "timestamp", 1700000003000.0),
			isDerived: false,
			want:      1700000003000.0,
		},
		{
			name:      "isDerived suppresses timestamp and recordedAt",
			bus:       O("freshness", O("observedAt", 0.0), "timestamp", 1700000003000.0, "recordedAt", tsISO),
			isDerived: true,
			want:      nil,
		},
		{
			name:      "timestamp used when not derived",
			bus:       O("timestamp", 1700000004000.0, "recordedAt", tsISO),
			isDerived: false,
			want:      1700000004000.0,
		},
		{
			name:      "recordedAt ISO string parsed when timestamp missing",
			bus:       O("recordedAt", tsISO),
			isDerived: false,
			want:      float64(parsedISO),
		},
		{
			name:      "invalid recordedAt returns nil",
			bus:       O("recordedAt", "not-a-date"),
			isDerived: false,
			want:      nil,
		},
		{
			name:      "all missing returns nil",
			bus:       O(),
			isDerived: false,
			want:      nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveObservedAt(tc.bus, tc.isDerived)
			if got != tc.want {
				t.Fatalf("resolveObservedAt() = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestIngestBusOpenVisitsEvictionOver500(t *testing.T) {
	d, db := newTestDaemon(t)
	depMs, _ := weekdayDepartureMs(t, "1", "11", "1017")
	baseTs := float64(depMs + 60_000)

	// Pre-populate 500 open visits with increasing timestamps; "veh-oldest" is oldest.
	d.openVisits.Set("veh-oldest", &openVisit{
		key:            "L1|11|Ronda Barceló",
		vehicleID:      "veh-oldest",
		lineCode:       "L1",
		direction:      "11",
		stopName:       "Ronda Barceló",
		toSeq:          2,
		firstTs:        baseTs - 120_000,
		lastTs:         baseTs - 120_000,
		lastDelay:      2.0,
		count:          1,
		isRealTime:     true,
		lastObservedAt: baseTs - 120_000,
	})
	for i := 1; i < 500; i++ {
		k := fmt.Sprintf("veh-%03d", i)
		ts := baseTs - float64(100_000-i*100)
		d.openVisits.Set(k, &openVisit{
			key:        "L1|11|Ronda Barceló",
			vehicleID:  k,
			lineCode:   "L1",
			direction:  "11",
			stopName:   "Ronda Barceló",
			toSeq:      2,
			firstTs:    ts,
			lastTs:     ts,
			lastDelay:  1.0,
			count:      1,
			isRealTime: true,
		})
	}
	if d.openVisits.Len() != 500 {
		t.Fatalf("expected 500 pre-seeded openVisits, got %d", d.openVisits.Len())
	}

	// Ingesting a 501st distinct vehicle must evict "veh-oldest" and flush it to DB.
	freezeTestClock(t, int64(baseTs))
	ingestBusLocked(d, "1", makeBusSample("veh-new", "11", "Ronda Barceló", 2, baseTs, 1.0, 120, false))

	if d.openVisits.Len() != 500 {
		t.Fatalf("expected openVisits capped at 500, got %d", d.openVisits.Len())
	}
	if _, exists := d.openVisits.Get("veh-oldest"); exists {
		t.Fatal("expected veh-oldest to be evicted from openVisits")
	}
	if _, exists := d.openVisits.Get("veh-new"); !exists {
		t.Fatal("expected veh-new to remain in openVisits")
	}

	visits := fetchRecordedVisits(t, db)
	if len(visits) != 1 {
		t.Fatalf("expected 1 flushed visit from eviction, got %d", len(visits))
	}
	if visits[0].stopName != "Ronda Barceló" {
		t.Fatalf("evicted visit stopName = %q, want Ronda Barceló", visits[0].stopName)
	}
}

func TestPollCanaryStates(t *testing.T) {
	t.Run("success clears error and emits FLEET_UPDATE", func(t *testing.T) {
		t.Setenv("MATARO_CANARY_STOP_ID", "1016")
		d, _ := newTestDaemon(t)
		var ipcTypes []string
		d.setIpcCallback(func(typ string, payload any) {
			ipcTypes = append(ipcTypes, typ)
		})
		d.w.siri.soap = func(action, body string) (int, string, error) {
			return 200, `<StopMonitoringDelivery><Status>true</Status></StopMonitoringDelivery>`, nil
		}

		d.w.mu.Lock()
		d.pollCanary()
		d.w.mu.Unlock()

		c, _ := d.upstreamCanary.(*Obj)
		if c == nil || !c.Bool("ok") || c.Get("error") != nil {
			t.Fatalf("expected ok=true error=nil, got %s", toJSON(d.upstreamCanary))
		}
		if len(ipcTypes) != 1 || ipcTypes[0] != "FLEET_UPDATE" {
			t.Fatalf("expected 1 FLEET_UPDATE IPC, got %v", ipcTypes)
		}
	})

	t.Run("soap failure sets ok=false via s.lastError", func(t *testing.T) {
		t.Setenv("MATARO_CANARY_STOP_ID", "1016")
		d, _ := newTestDaemon(t)
		d.w.siri.soap = func(action, body string) (int, string, error) {
			return 503, "", errors.New("service unavailable")
		}

		d.w.mu.Lock()
		d.pollCanary()
		d.w.mu.Unlock()

		c, _ := d.upstreamCanary.(*Obj)
		if c == nil || c.Bool("ok") || !truthy(c.Get("error")) {
			t.Fatalf("expected ok=false with error, got %s", toJSON(d.upstreamCanary))
		}
	})

	t.Run("invalid stopId returns err and falls back to upstream_error", func(t *testing.T) {
		t.Setenv("MATARO_CANARY_STOP_ID", "invalid/stop")
		d, _ := newTestDaemon(t)
		d.w.siri.soap = func(action, body string) (int, string, error) {
			t.Fatal("soap should not be called for invalid stopId")
			return 0, "", nil
		}

		d.w.mu.Lock()
		d.pollCanary()
		d.w.mu.Unlock()

		c, _ := d.upstreamCanary.(*Obj)
		if c == nil || c.Bool("ok") || c.Str("error") != "upstream_error" {
			t.Fatalf("expected ok=false error=upstream_error, got %s", toJSON(d.upstreamCanary))
		}
	})

	t.Run("stopping suppresses emitFleetUpdate", func(t *testing.T) {
		t.Setenv("MATARO_CANARY_STOP_ID", "")
		d, _ := newTestDaemon(t)
		emitted := 0
		d.setIpcCallback(func(typ string, payload any) { emitted++ })
		d.w.siri.soap = func(action, body string) (int, string, error) {
			return 200, `<StopMonitoringDelivery><Status>true</Status></StopMonitoringDelivery>`, nil
		}
		d.stopping.Store(true)

		d.w.mu.Lock()
		d.pollCanary()
		d.w.mu.Unlock()

		if emitted != 0 {
			t.Fatalf("expected 0 IPC emissions while stopping, got %d", emitted)
		}
	})
}

func TestCheckFleetAnomalyThresholds(t *testing.T) {
	d, _ := newTestDaemon(t)
	// Wednesday 2026-10-07 12:00 Madrid (peak daytime, scheduled >= 3).
	midday := float64(time.Date(2026, 10, 7, 12, 0, 0, 0, madrid).UnixMilli())

	// First zero-fleet check starts the timer, anomaly still nil.
	res1 := d.checkFleetAnomaly(midday)
	if res1.Num("scheduled") < 3 {
		t.Fatalf("expected scheduled >= 3 at midday, got %v", res1.Num("scheduled"))
	}
	if res1.Get("anomaly") != nil || d.zeroFleetSince != midday {
		t.Fatalf("expected initial zero-fleet check to record zeroFleetSince without anomaly: %s", toJSON(res1))
	}

	// 4 minutes later (< 5 min threshold): still nil.
	res2 := d.checkFleetAnomaly(midday + 4*60*1000)
	if res2.Get("anomaly") != nil {
		t.Fatalf("expected nil anomaly before 5m threshold, got %s", toJSON(res2))
	}

	// 5 minutes later (>= 5 min threshold): fires no_vehicles_during_service.
	res3 := d.checkFleetAnomaly(midday + 5*60*1000)
	if res3.Str("anomaly") != "no_vehicles_during_service" {
		t.Fatalf("expected no_vehicles_during_service after 5m, got %s", toJSON(res3))
	}

	// Overnight (03:00 Madrid, scheduled < 3): anomaly clears even with 0 vehicles.
	night := float64(time.Date(2026, 10, 8, 3, 0, 0, 0, madrid).UnixMilli())
	resNight := d.checkFleetAnomaly(night)
	if resNight.Num("scheduled") >= 3 || resNight.Get("anomaly") != nil {
		t.Fatalf("expected no anomaly overnight when scheduled < 3, got %s", toJSON(resNight))
	}

	// Ingesting a live vehicle resets zeroFleetSince and clears anomaly.
	d.w.fr.ingestVehicle(O(
		"vehicleId", "2670",
		"lineId", "1",
		"lineCode", "L1",
		"agency", "Mataró Bus (Avanza)",
		"lat", 41.538,
		"lon", 2.445,
		"isRealTime", true,
		"observedAt", float64(nowMs()),
		"serviceableMs", 90000.0,
	))
	resLive := d.checkFleetAnomaly(midday + 6*60*1000)
	if resLive.Num("liveCount") < 1 || resLive.Get("anomaly") != nil || d.zeroFleetSince != 0 {
		t.Fatalf("expected live vehicle to clear zeroFleetSince and anomaly, got %s (zeroFleetSince=%v)", toJSON(resLive), d.zeroFleetSince)
	}
}

func TestCheckScheduleDrift(t *testing.T) {
	origAppRoot := appRoot
	t.Cleanup(func() { appRoot = origAppRoot })

	t.Run("missing and invalid shipped or current files return nil", func(t *testing.T) {
		tmp := t.TempDir()
		appRoot = tmp
		d, _ := newTestDaemon(t)

		// Missing shipped file.
		d.w.mu.Lock()
		if got := d.checkScheduleDrift(); got != nil {
			d.w.mu.Unlock()
			t.Fatalf("expected nil when shipped file missing, got %v", got)
		}
		d.w.mu.Unlock()

		dataDir := filepath.Join(tmp, "src", "data")
		if err := os.MkdirAll(dataDir, 0o755); err != nil {
			t.Fatal(err)
		}

		// Corrupt shipped JSON.
		if err := os.WriteFile(filepath.Join(dataDir, "mataro_schedules.seasons.json"), []byte("{bad"), 0o644); err != nil {
			t.Fatal(err)
		}
		d.w.mu.Lock()
		if got := d.checkScheduleDrift(); got != nil {
			d.w.mu.Unlock()
			t.Fatalf("expected nil on corrupt shipped JSON, got %v", got)
		}
		d.w.mu.Unlock()

		// Valid shipped JSON, missing current file.
		if err := os.WriteFile(filepath.Join(dataDir, "mataro_schedules.seasons.json"), []byte(`{"seasons":{}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		d.w.mu.Lock()
		if got := d.checkScheduleDrift(); got != nil {
			d.w.mu.Unlock()
			t.Fatalf("expected nil when current file missing, got %v", got)
		}
		d.w.mu.Unlock()

		// Corrupt current JSON.
		if err := os.WriteFile(filepath.Join(dataDir, "mataro_schedules.json"), []byte("{bad"), 0o644); err != nil {
			t.Fatal(err)
		}
		d.w.mu.Lock()
		if got := d.checkScheduleDrift(); got != nil {
			d.w.mu.Unlock()
			t.Fatalf("expected nil on corrupt current JSON, got %v", got)
		}
		d.w.mu.Unlock()
	})

	sampleHTMLFor := func(depWeekday, arrWeekday string) string {
		return strings.Join([]string{
			`<html><body><table><tr><td colspan="2" class="tc"><select></select></td><td colspan="4">Stop A</td></tr></table>`,
			`<script>`,
			`s00a = new Array('` + depWeekday + `'); s01a = new Array('` + arrWeekday + `');`,
			`s02a = new Array('` + depWeekday + `'); s03a = new Array('` + arrWeekday + `');`,
			`s00b = new Array('09:00'); s01b = new Array('09:05');`,
			`s02b = new Array('09:00'); s03b = new Array('09:05');`,
			`s00c = new Array('10:00'); s01c = new Array('10:05');`,
			`s02c = new Array('10:00'); s03c = new Array('10:05');`,
			`</script></body></html>`,
		}, "\n")
	}

	writeFixtureFiles := func(t *testing.T, depWeekday, arrWeekday string) string {
		t.Helper()
		tmp := t.TempDir()
		dataDir := filepath.Join(tmp, "src", "data")
		if err := os.MkdirAll(dataDir, 0o755); err != nil {
			t.Fatal(err)
		}
		curObj := O()
		for L := 1; L <= 8; L++ {
			id := itoa(L)
			dir0Stops := []any{
				O("id", "S1", "seq", 1.0, "name", "Stop A"),
				O("id", "S2", "seq", 2.0, "name", "Stop B"),
			}
			dir1Stops := []any{
				O("id", "S2", "seq", 1.0, "name", "Stop B"),
				O("id", "S1", "seq", 2.0, "name", "Stop A"),
			}
			curObj.Set(id, O("directions", O(
				"0", O("originStop", O("name", "Stop A"), "stops", dir0Stops),
				"1", O("originStop", O("name", "Stop B"), "stops", dir1Stops),
			)))
		}
		shippedObj, err := scrapeSeasons(curObj, func(u string) (string, error) {
			return sampleHTMLFor(depWeekday, arrWeekday), nil
		})
		if err != nil {
			t.Fatalf("scrapeSeasons fixture: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, "mataro_schedules.json"), toJSON(curObj), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, "mataro_schedules.seasons.json"), toJSON(shippedObj), 0o644); err != nil {
			t.Fatal(err)
		}
		return tmp
	}

	t.Run("fetch error returns nil", func(t *testing.T) {
		appRoot = writeFixtureFiles(t, "08:00", "08:05")
		d, _ := newTestDaemon(t)
		d.fetchPage = func(u string) (string, error) {
			return "", errors.New("offline fetch failure")
		}

		d.w.mu.Lock()
		got := d.checkScheduleDrift()
		d.w.mu.Unlock()
		if got != nil {
			t.Fatalf("expected nil on fetch error, got %v", got)
		}
	})

	t.Run("layoutError sets drift=true and emits SCHEDULE_DRIFT_UPDATE", func(t *testing.T) {
		appRoot = writeFixtureFiles(t, "08:00", "08:05")
		d, _ := newTestDaemon(t)
		var ipcTyp string
		var ipcPayload any
		d.setIpcCallback(func(typ string, payload any) {
			ipcTyp = typ
			ipcPayload = payload
		})
		d.fetchPage = func(u string) (string, error) {
			return "<html><body>no schedule tables here</body></html>", nil
		}

		d.w.mu.Lock()
		got := d.checkScheduleDrift()
		d.w.mu.Unlock()

		res, ok := got.(*Obj)
		if !ok || res == nil {
			t.Fatalf("expected *Obj result on layoutError, got %#v", got)
		}
		if !res.Bool("drift") || !truthy(res.Get("layoutError")) {
			t.Fatalf("expected drift=true and non-empty layoutError, got %s", toJSON(res))
		}
		if ipcTyp != "SCHEDULE_DRIFT_UPDATE" || ipcPayload != res {
			t.Fatalf("expected SCHEDULE_DRIFT_UPDATE IPC with result, got %q %v", ipcTyp, ipcPayload)
		}
	})

	t.Run("diffAgainstShipped detects drift and clean match", func(t *testing.T) {
		appRoot = writeFixtureFiles(t, "08:00", "08:05")
		d, _ := newTestDaemon(t)
		var ipcCount int
		d.setIpcCallback(func(typ string, payload any) {
			if typ == "SCHEDULE_DRIFT_UPDATE" {
				ipcCount++
			}
		})

		// Scraped weekday departure is 08:05 vs shipped 08:00 -> drift detected without layoutError.
		d.fetchPage = func(u string) (string, error) {
			return sampleHTMLFor("08:05", "08:10"), nil
		}
		d.w.mu.Lock()
		gotDrift := d.checkScheduleDrift()
		d.w.mu.Unlock()

		res, ok := gotDrift.(*Obj)
		if !ok || res == nil {
			t.Fatalf("expected *Obj result from checkScheduleDrift, got %#v", gotDrift)
		}
		if !res.Bool("drift") || !res.IsUndef("layoutError") || res.Num("differencesCount") <= 0 {
			t.Fatalf("expected drift=true without layoutError and differencesCount>0, got %s", toJSON(res))
		}

		// Scraped weekday departure matches shipped 08:00 -> drift=false, differencesCount=0.
		d.fetchPage = func(u string) (string, error) {
			return sampleHTMLFor("08:00", "08:05"), nil
		}
		d.w.mu.Lock()
		gotClean := d.checkScheduleDrift()
		d.w.mu.Unlock()

		resClean, _ := gotClean.(*Obj)
		if resClean == nil || resClean.Bool("drift") || resClean.Num("differencesCount") != 0 {
			t.Fatalf("expected drift=false differencesCount=0, got %s", toJSON(resClean))
		}
		if ipcCount != 2 {
			t.Fatalf("expected 2 SCHEDULE_DRIFT_UPDATE IPC calls, got %d", ipcCount)
		}
	})
}
func TestIngestBusStaleFrozenObservedAtDoesNotDuplicateVisitsOrDelays(t *testing.T) {
	d, db := newTestDaemon(t)
	depMs, _ := weekdayDepartureMs(t, "1", "11", "1017")
	t0 := float64(depMs + 60_000)

	now := t0
	d.nowFn = func() float64 { return now }

	// Initial fresh GPS fix.
	ingestBusLocked(d, "1", makeBusSample("2663", "11", "Ronda Barceló", 2, t0, -5.0, 120, false))
	if d.openVisits.Len() != 1 {
		t.Fatalf("expected 1 open visit after initial fix, got %d", d.openVisits.Len())
	}
	if got := fetchRecordedDelayLogCount(t, db, "2663"); got != 1 {
		t.Fatalf("expected 1 delay_logs row after initial fix, got %d", got)
	}

	// Simulate 20-second polls for 10 minutes with a frozen observedAt (aging past 5 min).
	for step := 1; step <= 30; step++ {
		now = t0 + float64(step*20_000)
		flushExpiredVisitsLocked(d, now)

		stale := makeBusSample("2663", "11", "Ronda Barceló", 2, t0, -5.0, 120, false)
		stale.Set("isEstimated", step*20 > 45)
		stale.Set("isRealTime", step*20 <= 45)
		ingestBusLocked(d, "1", stale)

		flushExpiredVisitsLocked(d, now)
	}

	if d.openVisits.Len() != 0 {
		t.Fatalf("expected 0 open visits after stale polls past 5m, got %d", d.openVisits.Len())
	}
	if got := fetchRecordedVisitCountForVehicle(t, db, "2663"); got != 1 {
		t.Fatalf("expected exactly 1 stop_visits row for frozen observedAt, got %d", got)
	}
	if got := fetchRecordedDelayLogCount(t, db, "2663"); got != 1 {
		t.Fatalf("expected exactly 1 delay_logs row for frozen observedAt, got %d", got)
	}
	// Stale samples must still feed the live flight recorder.
	if !d.w.fr.vehicles.Has("2663") {
		t.Fatalf("expected vehicle 2663 to remain in live flight recorder during stale polls")
	}

	// Once a newer fresh GPS fix arrives after the stall, normal tracking, delay
	// logging, and GPS gap detection must resume.
	tResume := t0 + 10*60*1000 + 20_000
	now = tResume
	resumed := makeBusSample("2663", "11", "Pl. Doctor Fleming", 3, tResume, 1.0, 100, false)
	resumed.Set("lat", 41.542)
	resumed.Set("lon", 2.448)
	ingestBusLocked(d, "1", resumed)

	if d.openVisits.Len() != 1 {
		t.Fatalf("expected 1 open visit after fresh fix resumes, got %d", d.openVisits.Len())
	}
	if got := fetchRecordedDelayLogCount(t, db, "2663"); got != 2 {
		t.Fatalf("expected 2 delay_logs rows after fresh fix resumes, got %d", got)
	}
	if got := fetchRecordedGpsGapCount(t, db, "2663"); got != 1 {
		t.Fatalf("expected 1 gps_gaps row recorded by GpsGapDetector across stall, got %d", got)
	}

	d.w.mu.Lock()
	d.flushAllVisits()
	d.w.mu.Unlock()
	if got := fetchRecordedVisitCountForVehicle(t, db, "2663"); got != 2 {
		t.Fatalf("expected 2 stop_visits rows after flushing resumed visit, got %d", got)
	}
}

func TestIngestBusFrozenObservedAtAfterLayoverFlush(t *testing.T) {
	d, db := newTestDaemon(t)
	depMs, _ := weekdayDepartureMs(t, "1", "11", "1017")
	t0 := float64(depMs + 60_000)

	now := t0
	d.nowFn = func() float64 { return now }

	ingestBusLocked(d, "1", makeBusSample("2664", "11", "Ronda Barceló", 2, t0, 2.0, 120, false))

	// Layover flushes the open visit.
	now = t0 + 20_000
	ingestBusLocked(d, "1", makeBusSample("2664", "11", "Rodalies", 1, t0, nil, 10, true))
	if d.openVisits.Len() != 0 {
		t.Fatalf("expected 0 open visits after layover flush, got %d", d.openVisits.Len())
	}

	// Re-emitting the exact same frozen observedAt immediately after layover flush
	// (still within 5 minutes) must not reopen a visit or write another delay_logs row.
	now = t0 + 40_000
	ingestBusLocked(d, "1", makeBusSample("2664", "11", "Ronda Barceló", 2, t0, 2.0, 120, false))

	if d.openVisits.Len() != 0 {
		t.Fatalf("expected 0 open visits after re-emitting frozen observedAt post-layover, got %d", d.openVisits.Len())
	}
	if got := fetchRecordedVisitCountForVehicle(t, db, "2664"); got != 1 {
		t.Fatalf("expected 1 stop_visits row, got %d", got)
	}
	if got := fetchRecordedDelayLogCount(t, db, "2664"); got != 1 {
		t.Fatalf("expected 1 delay_logs row, got %d", got)
	}
}

func TestIngestBusFrozenObservedAtAfterOpenVisitsEviction(t *testing.T) {
	d, db := newTestDaemon(t)
	depMs, _ := weekdayDepartureMs(t, "1", "11", "1017")
	t0 := float64(depMs + 60_000)

	now := t0
	d.nowFn = func() float64 { return now }

	// Seed target vehicle first so it is the oldest entry in openVisits.
	ingestBusLocked(d, "1", makeBusSample("2665", "11", "Ronda Barceló", 2, t0, 1.0, 120, false))

	// Insert 500 other distinct vehicles with slightly newer timestamps to trigger
	// openVisits > 500 eviction of vehicle 2665.
	for i := 1; i <= 500; i++ {
		ts := t0 + float64(i*100)
		now = ts
		ingestBusLocked(d, "1", makeBusSample("evict_"+itoa(i), "11", "Ronda Barceló", 2, ts, 1.0, 120, false))
	}
	if d.openVisits.Has("2665") {
		t.Fatalf("expected vehicle 2665 to be evicted from openVisits")
	}
	if got := fetchRecordedVisitCountForVehicle(t, db, "2665"); got != 1 {
		t.Fatalf("expected 1 flushed stop_visits row for evicted vehicle 2665, got %d", got)
	}

	// Re-emitting the same frozen observedAt for 2665 within 5 minutes must not
	// reopen a visit or write another delay_logs row.
	now = t0 + 60_000
	ingestBusLocked(d, "1", makeBusSample("2665", "11", "Ronda Barceló", 2, t0, 1.0, 120, false))

	if d.openVisits.Has("2665") {
		t.Fatalf("expected vehicle 2665 not to reopen visit after eviction")
	}
	if got := fetchRecordedVisitCountForVehicle(t, db, "2665"); got != 1 {
		t.Fatalf("expected 1 stop_visits row for 2665, got %d", got)
	}
	if got := fetchRecordedDelayLogCount(t, db, "2665"); got != 1 {
		t.Fatalf("expected 1 delay_logs row for 2665, got %d", got)
	}
}

func TestIngestBusFirstSeenStaleObservedAtSkippedForAnalyticsButFeedsFlightRecorder(t *testing.T) {
	d, db := newTestDaemon(t)
	depMs, _ := weekdayDepartureMs(t, "1", "11", "1017")
	t0 := float64(depMs + 60_000)

	// Wall clock is already > 5 minutes after the observation timestamp.
	d.nowFn = func() float64 { return t0 + visitExpiryMs + 20_000 }

	stale := makeBusSample("2699", "11", "Ronda Barceló", 2, t0, -2.0, 120, false)
	stale.Set("isEstimated", true)
	stale.Set("isRealTime", false)
	ingestBusLocked(d, "1", stale)

	if d.openVisits.Len() != 0 {
		t.Fatalf("expected 0 open visits for first-seen stale sample, got %d", d.openVisits.Len())
	}
	if got := fetchRecordedVisitCountForVehicle(t, db, "2699"); got != 0 {
		t.Fatalf("expected 0 stop_visits rows for first-seen stale sample, got %d", got)
	}
	if got := fetchRecordedDelayLogCount(t, db, "2699"); got != 0 {
		t.Fatalf("expected 0 delay_logs rows for first-seen stale sample, got %d", got)
	}
	if !d.w.fr.vehicles.Has("2699") {
		t.Fatalf("expected stale sample to still be passed to live flight recorder")
	}
}

func TestIngestBusLastObservedAtCacheIsBounded(t *testing.T) {
	d, _ := newTestDaemon(t)
	depMs, _ := weekdayDepartureMs(t, "1", "11", "1017")
	t0 := float64(depMs + 60_000)

	now := t0
	d.nowFn = func() float64 { return now }

	total := maxLastObservedEntries + 150
	for i := 0; i < total; i++ {
		ts := t0 + float64(i*10)
		now = ts
		ingestBusLocked(d, "1", makeBusSample("veh_"+itoa(i), "11", "Ronda Barceló", 2, ts, 0.0, 120, false))
	}

	if got := d.lastObservedAt.Len(); got != maxLastObservedEntries {
		t.Fatalf("lastObservedAt.Len() = %d, want %d", got, maxLastObservedEntries)
	}
	if d.lastObservedAt.Has("veh_0") {
		t.Fatalf("expected oldest vehicle veh_0 to be evicted from lastObservedAt cache")
	}
	if !d.lastObservedAt.Has("veh_" + itoa(total-1)) {
		t.Fatalf("expected newest vehicle to remain in lastObservedAt cache")
	}
}
