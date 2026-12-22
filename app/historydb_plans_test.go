package main

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	bigTableQueryRe = regexp.MustCompile(`(?i)\b(stop_visits|delay_logs|visits|delays)\b`)
	bigTableScanRe  = regexp.MustCompile(`(?m)^SCAN (d|v|delays|visits)\b.*$`)
)

// TestBigTableQueriesDoNotScan runs every production path that reads or deletes
// visits and delays and fails on any statement whose plan walks a whole table.
func TestBigTableQueriesDoNotScan(t *testing.T) {
	loadTestSchedules(t)
	h := newTestHistoryDB(t)
	monthStr, _ := seedRichFixtureDB(t, h, 3, true)
	if _, err := h.run(`
		INSERT INTO stop_visits (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, agency_id, mode)
		VALUES ('t1', 'R1', '', 'Mataró', ?, ?, 2, 1, 'renfe_rodalies', 'rail')`, nowMs()-3600*1000, nowMs()-3600*1000); err != nil {
		t.Fatalf("seed rail visit: %v", err)
	}
	// Samples without a vehicle take the incident fallback path.
	for i := 0; i < 3; i++ {
		insertDelayRow(t, h, float64(nowMs())-float64(20-i)*60*1000, "", "1", "L1", "0", "Rodalies", 12)
	}

	var queries []string
	capture := func() {
		h.queryHook = func(q string) {
			q = strings.TrimSpace(q)
			if bigTableQueryRe.MatchString(q) && !strings.HasPrefix(q, "CREATE") && !strings.HasPrefix(q, "INSERT INTO stop_visits") && !slices.Contains(queries, q) {
				queries = append(queries, q)
			}
		}
	}
	check := func(path string) {
		t.Helper()
		h.queryHook = nil
		if len(queries) == 0 {
			t.Errorf("%s: no query on visits or delays was seen", path)
		}
		r, err := h.acquireReader()
		if err != nil {
			t.Fatalf("acquireReader: %v", err)
		}
		defer r.close()
		for _, q := range queries {
			plan := explainPlanLines(t, r, q, make([]any, strings.Count(q, "?"))...)
			// pruneVehicles asks, once a day, which vehicles any visit still
			// names: it needs every row, and visits has no vehicle index.
			if scan := bigTableScanRe.FindString(plan); scan != "" && q != "SELECT vehicle FROM visits" {
				t.Errorf("%s: %q in the plan of\n%s\nplan:\n%s", path, scan, strings.Join(strings.Fields(q), " "), plan)
			}
		}
		queries = queries[:0]
	}

	for _, p := range []struct {
		name string
		run  func()
	}{
		{"incidents L1", func() { h.getDelayIncidents(O("lineCode", "L1", "hours", 168.0, "minDelay", 5.0)) }},
		{"incidents ALL", func() { h.getDelayIncidents(O("lineCode", "ALL", "hours", 168.0, "minDelay", 5.0)) }},
		{"journalism", func() { h.getJournalismReport(48.0, nil) }},
		{"monthly", func() { h.getMonthlyReport(monthStr, nil) }},
		{"line stats", func() { h.getLineDelayStats("L1", 48.0, "1") }},
		{"delay CSV", func() { h.exportDelayLogsCsv(48.0, 1.0, 10.0) }},
		{"visit CSV", func() { h.exportStopVisitsCsv(48.0, 1.0, 10.0) }},
		{"inspect line", func() {
			h.inspectDelayIncident(O("lineCode", "L1", "at", float64(nowMs()), "windowMins", 60.0))
		}},
		{"inspect vehicle", func() {
			h.inspectDelayIncident(O("lineCode", "ALL", "vehicleId", "2601", "at", float64(nowMs()), "windowMins", 60.0))
		}},
		{"network report", func() { _, _ = h.getNetworkReport(24.0, nil, nil) }},
		{"operator report", func() { _, _ = h.getOperatorReport(24.0, nil) }},
		{"operator line report", func() { _, _ = h.getOperatorLineReport("renfe_rodalies", "R1", 24.0) }},
		{"rail line stats", func() { _, _ = h.getRailLineStats("renfe_rodalies", "R1", 24.0) }},
		{"rail history", func() { _, _ = h.getRailHistory("renfe_rodalies", "R1", 7.0) }},
		{"incident trajectories and fallback", func() {
			r, err := h.acquireReader()
			if err != nil {
				t.Fatalf("acquireReader: %v", err)
			}
			defer r.close()
			now := float64(nowMs())
			_, _ = r.fetchTrajectoryRowsBatch([]*incTrack{{vehicleID: "2601", lineCode: "L1", firstTs: now - 3600*1000, lastTs: now}})
			_, _ = r.fetchFallbackRowsBatch([]*incTrack{{lineCode: "L1", lastTs: now - 3600*1000}}, 5.0)
		}},
		{"prune", h.pruneOldRecords},
		{"rail fold", func() {
			if _, err := h.aggregateRailHistory(); err != nil {
				t.Fatalf("aggregateRailHistory: %v", err)
			}
		}},
		{"folded reports", func() {
			// A visit after the fold, so that the tail is read too.
			h.recordStopVisit(O("vehicleId", "t2", "lineCode", "R1", "stopName", "Mataró", "delayMins", 3.0,
				"firstTs", float64(nowMs())-1000, "lastTs", float64(nowMs())-1000, "agencyId", "renfe_rodalies", "mode", "rail"))
			_, _ = h.getNetworkReport(24.0, nil, nil)
			_, _ = h.getOperatorReport(24.0, nil)
			_, _ = h.getOperatorLineReport("renfe_rodalies", "R1", 24.0)
		}},
	} {
		capture()
		p.run()
		check(p.name)
	}
}
