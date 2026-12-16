package main

import (
	"context"
	"database/sql"
	"path/filepath"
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

func TestIngestBusTimeoutSplitDoesNotStampSampleTs(t *testing.T) {
	d, db := newTestDaemon(t)
	depMs, _ := weekdayDepartureMs(t, "1", "11", "1017") // Ronda Barceló, seq 2

	t0 := float64(depMs + 60_000) // +1 min after scheduled
	tLate := t0 + 10*60*1000      // +10 min later (> 5 min timeout)

	ingestBusLocked(d, "1", makeBusSample("2670", "11", "Ronda Barceló", 2, t0, 1.0, 120, false))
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

	ingestBusLocked(d, "1", makeBusSample("2671", "11", "Ronda Barceló", 2, t0, 2.0, 120, false))
	if d.openVisits.Len() != 1 {
		t.Fatalf("expected 1 open visit before layover, got %d", d.openVisits.Len())
	}

	// Layover entry (even with nil delay) must immediately flush and remove the open visit.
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

	ingestBusLocked(d, "1", makeBusSample("2673", "11", "Ronda Barceló", 2, t0, 1.0, 120, false))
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
