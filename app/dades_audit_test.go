package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newTestHistoryDB(t *testing.T) *HistoryDB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	t.Setenv("DB_PATH", dbPath)
	return openSeededTestHistoryDB(t, dbPath, defaultSnapshotHours, 30)
}

// newIsolatedTestHistoryDB creates a per-test HistoryDB without mutating
// process env vars (so callers can safely use t.Parallel()).
func newIsolatedTestHistoryDB(t *testing.T) *HistoryDB {
	t.Helper()
	return openSeededTestHistoryDB(t, filepath.Join(t.TempDir(), "test.db"), defaultSnapshotHours, 30)
}

func newTestServer(t *testing.T, queryFn func(op string, args any, timeoutMs float64) (any, error)) *Server {
	t.Helper()
	t.Setenv("REPORTS_DIR", filepath.Join(t.TempDir(), "reports"))
	w := newWorld("test")
	var hq func(ctx context.Context, op string, args any, timeoutMs float64) (any, error)
	if queryFn != nil {
		hq = func(_ context.Context, op string, args any, timeoutMs float64) (any, error) {
			return queryFn(op, args, timeoutMs)
		}
	}
	s := &Server{
		w:               w,
		reports:         newReportCache(w),
		registry:        newTrackerRegistry(w.tracker),
		incidentCache:   newJSMap(),
		incidentRefresh: map[string]bool{},
		inspectCache:    newJSMap(),
		monthlyCache:    newJSMap(),
		monthlyRefresh:  map[string]bool{},
		gpsGapCache:     newJSMap(),
		operatorCache:   newJSMap(),
		historyQueryFn:  hq,
	}
	return s
}

func runHandlerReq(t *testing.T, s *Server, method, target string, headers map[string]string, fn func(*xreq, *xres) error) *xres {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	pathname, rawQuery, _ := splitTarget(target)
	q := &xreq{
		r:        req,
		method:   method,
		url:      target,
		pathname: pathname,
		query:    parseQuery(rawQuery),
		params:   O(),
	}
	res := newXres(httptest.NewRecorder(), q)
	if s != nil && s.w != nil {
		s.w.mu.Lock()
		defer s.w.mu.Unlock()
	}
	if err := fn(q, res); err != nil {
		t.Fatalf("handler %s returned error: %v", target, err)
	}
	return res
}

// ---------------------------------------------------------------- #19 CSV

func TestCsvCleanFormulaInjection(t *testing.T) {
	cases := []struct {
		in   any
		want string
	}{
		{"=SUM(A1:A2)", "'=SUM(A1:A2)"},
		{"+1+1", "'+1+1"},
		{"-2+3", "'-2+3"},
		{"@SUM(1,2)", "'@SUM(1,2)"},
		{"\tcmd", "'\tcmd"},
		{"\rcmd", "'\rcmd"},
		{`=HYPERLINK("http://evil")`, `'=HYPERLINK(""http://evil"")`},
		{"Pl. Santa Anna", "Pl. Santa Anna"},
		{`Stop "Central"`, `Stop ""Central""`},
		{"", ""},
		{nil, ""},
	}
	for _, tc := range cases {
		if got := csvClean(tc.in); got != tc.want {
			t.Errorf("csvClean(%#v) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if got := csvQuotedSrc("=1+1"); got != `"'=1+1"` {
		t.Errorf("csvQuotedSrc(=1+1) = %q, want %q", got, `"'=1+1"`)
	}
	if got := csvQuotedSrc(""); got != `""` {
		t.Errorf("csvQuotedSrc(\"\") = %q, want %q", got, `""`)
	}
}

func TestCsvPagingBounds(t *testing.T) {
	p, lim, off := csvPaging(Undefined, Undefined)
	if p != 1 || lim != 10000 || off != 0 {
		t.Fatalf("defaults: got page=%v limit=%v offset=%v, want 1/10000/0", p, lim, off)
	}
	p, lim, off = csvPaging(2.0, 999999.0)
	if p != 2 || lim != 25000 || off != 25000 {
		t.Fatalf("capped: got page=%v limit=%v offset=%v, want 2/25000/25000", p, lim, off)
	}
	p, lim, off = csvPaging(-3.0, 0.0)
	if p != 1 || lim != 10000 || off != 0 {
		t.Fatalf("clamped: got page=%v limit=%v offset=%v, want 1/10000/0", p, lim, off)
	}
}

func TestCsvExportSanitizesFormulasAndKeepsNumbersUnquoted(t *testing.T) {
	ensureIncidentTestSchedules(t)
	h := newTestHistoryDB(t)
	nowT := madridTime(nowMs())
	anchor := nowT
	if anchor.Hour() < 8 || anchor.Hour() >= 21 {
		anchor = anchor.Add(-12 * 3600 * 1e9)
	}
	ts := float64(anchor.UnixMilli()) - 60000
	_, err := h.run(
		`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_name, delay_mins, scheduled_time, actual_time, times_source, is_realtime)
		 VALUES (?, ?, '1', 'L1', '+Dir', 'Mataró Bus', 'mataro', ?, -2, '10:00', '09:58', '=src', 1)`,
		ts, "=BUS1", `=CMD|'/C calc'!A0`,
	)
	if err != nil {
		t.Fatalf("insert delay_logs: %v", err)
	}
	_, err = h.run(
		`INSERT INTO stop_visits (agency_id, mode, vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, scheduled_time, actual_time, times_source, is_realtime, source)
		 VALUES ('mataro', 'bus', '@BUS2', 'L1', '-In', '+Stop', ?, ?, -3, 2, '10:00', '09:57', '+siri', 1, 'live')`,
		ts, ts,
	)
	if err != nil {
		t.Fatalf("insert stop_visits: %v", err)
	}

	dl := h.exportDelayLogsCsv(24.0, 1.0, 100.0)
	if !dl.IsUndef("error") {
		t.Fatalf("unexpected error: %v", dl.Get("error"))
	}
	dlCsv := dl.Str("csv")
	for _, want := range []string{`"'=BUS1"`, `"'+Dir"`, `"'=CMD|'/C calc'!A0"`, `,-2,`, `"'=src"`} {
		if !strings.Contains(dlCsv, want) {
			t.Errorf("delay_logs CSV missing %q:\n%s", want, dlCsv)
		}
	}

	sv := h.exportStopVisitsCsv(24.0, 1.0, 100.0)
	if !sv.IsUndef("error") {
		t.Fatalf("unexpected error: %v", sv.Get("error"))
	}
	svCsv := sv.Str("csv")
	for _, want := range []string{`"'@BUS2"`, `"'-In"`, `"'+Stop"`, `,-3,`, `"'+siri"`} {
		if !strings.Contains(svCsv, want) {
			t.Errorf("stop_visits CSV missing %q:\n%s", want, svCsv)
		}
	}
}

func TestCsvExportDBErrorSurfacesHTTP500(t *testing.T) {
	h := newTestHistoryDB(t)
	h.close()

	dl := h.exportDelayLogsCsv(24.0, 1.0, 100.0)
	if !truthy(dl.Get("error")) {
		t.Fatalf("closed DB exportDelayLogsCsv should set error field, got %s", toJSON(dl))
	}
	sv := h.exportStopVisitsCsv(24.0, 1.0, 100.0)
	if !truthy(sv.Get("error")) {
		t.Fatalf("closed DB exportStopVisitsCsv should set error field, got %s", toJSON(sv))
	}

	s := newTestServer(t, nil)
	s.w.fr.setHistoryGateway(func(op string, args *Obj) (any, error) {
		return O("csv", "", "total", 0.0, "page", 1.0, "totalPages", 1.0, "error", "CSV export query failed"), nil
	})
	res := runHandlerReq(t, s, http.MethodGet, "/api/analytics/export?hours=24", nil, func(q *xreq, r *xres) error {
		return s.hCsv(q, r, "exportCsv", "transit_delays_")
	})
	if res.status != http.StatusInternalServerError {
		t.Fatalf("hCsv on DB error status=%d, want 500 (body=%s)", res.status, string(res.body))
	}
	if strings.Contains(string(res.body), "Error exporting CSV") {
		t.Fatalf("hCsv should return 500 error JSON, not legacy CSV error text: %s", string(res.body))
	}
}

// ---------------------------------------------------------------- #20 Error surfacing

func TestJournalismAndGpsGapsClosedDBSurfacesErrors(t *testing.T) {
	h := newTestHistoryDB(t)
	h.close()

	jr := h.getJournalismReport(24.0, []any{})
	if !truthy(jr.Get("error")) {
		t.Fatalf("getJournalismReport on closed DB should set error, got %s", toJSON(jr))
	}

	if _, err := h.getGpsGapsByIds([]any{1.0}); err == nil {
		t.Fatal("getGpsGapsByIds on closed DB should return non-nil error")
	}

	gp := h.getGpsGapPasses([]any{1.0}, 7.0, float64(nowMs()))
	if !truthy(gp.Get("error")) {
		t.Fatalf("getGpsGapPasses on closed DB should set error, got %s", toJSON(gp))
	}
}

// ---------------------------------------------------------------- #21 Validation & caching

func TestHInspectValidationClampingAndCaching(t *testing.T) {
	calls := 0
	var lastArgs *Obj
	s := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		calls++
		lastArgs, _ = args.(*Obj)
		return O("found", true, "episode", O("lineCode", lastArgs.Get("lineCode")), "dataQuality", O()), nil
	})

	// Invalid line -> 400
	bad := runHandlerReq(t, s, http.MethodGet, "/api/analytics/incidents/inspect?line=INVALID", nil, s.hInspect)
	if bad.status != http.StatusBadRequest {
		t.Fatalf("invalid line status=%d, want 400", bad.status)
	}
	if calls != 0 {
		t.Fatalf("invalid line should not query DB, calls=%d", calls)
	}

	// Future `at` clamped to <= now; line normalized "3" -> "L3"; cached on 2nd hit
	futureAt := float64(nowMs()) + 86400*1000
	target := "/api/analytics/incidents/inspect?line=3&stop=Pl.%20Santa%20Anna&vehicle=2601&at=" + numToString(futureAt)
	before := float64(nowMs())
	res1 := runHandlerReq(t, s, http.MethodGet, target, nil, s.hInspect)
	after := float64(nowMs())
	if res1.status != http.StatusOK || res1.h.Get("X-Cache") != "MISS" {
		t.Fatalf("first inspect status=%d X-Cache=%q, want 200 MISS", res1.status, res1.h.Get("X-Cache"))
	}
	if lastArgs == nil || lastArgs.Str("lineCode") != "L3" {
		t.Fatalf("expected normalized lineCode=L3, got %v", lastArgs)
	}
	gotAt := lastArgs.Num("at")
	if gotAt < before || gotAt > after {
		t.Fatalf("future at=%v was not clamped to [%v, %v]", gotAt, before, after)
	}

	// Exact same past `at` hits cache on 2nd call
	pastAt := float64(nowMs()) - 3600*1000
	pastURL := "/api/analytics/incidents/inspect?line=totes&at=" + numToString(pastAt)
	calls = 0
	r1 := runHandlerReq(t, s, http.MethodGet, pastURL, nil, s.hInspect)
	r2 := runHandlerReq(t, s, http.MethodGet, pastURL, nil, s.hInspect)
	if r1.h.Get("X-Cache") != "MISS" || r2.h.Get("X-Cache") != "HIT" || calls != 1 {
		t.Fatalf("inspect cache failed: r1=%q r2=%q calls=%d", r1.h.Get("X-Cache"), r2.h.Get("X-Cache"), calls)
	}
}

func TestHGpsGapPathsAndPassesCachingAndCap(t *testing.T) {
	pathCalls := 0
	passCalls := 0
	s := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		switch op {
		case "getGpsGapPaths":
			pathCalls++
			return []any{O("id", 1.0, "lengthM", 120.0)}, nil
		case "getGpsGapPasses":
			passCalls++
			return O("stops", []any{"S1"}, "buses", []any{}, "totals", O("buses", 0.0)), nil
		}
		return nil, nil
	})

	p1 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps/paths?ids=1,2", nil, s.hGpsGapPaths)
	p2 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps/paths?ids=1,2", nil, s.hGpsGapPaths)
	if p1.status != 200 || p1.h.Get("X-Cache") != "MISS" || p1.h.Get("Cache-Control") != "public, max-age=60" {
		t.Fatalf("paths 1st: status=%d X-Cache=%q CC=%q", p1.status, p1.h.Get("X-Cache"), p1.h.Get("Cache-Control"))
	}
	if p2.status != 200 || p2.h.Get("X-Cache") != "HIT" || p2.h.Get("Cache-Control") != "public, max-age=60" || pathCalls != 1 {
		t.Fatalf("paths 2nd: status=%d X-Cache=%q calls=%d", p2.status, p2.h.Get("X-Cache"), pathCalls)
	}

	g1 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps/passes?ids=1,2&days=7", nil, s.hGpsGapPasses)
	g2 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/gps-gaps/passes?ids=1,2&days=7", nil, s.hGpsGapPasses)
	if g1.status != 200 || g1.h.Get("X-Cache") != "MISS" || g1.h.Get("Cache-Control") != "public, max-age=60" {
		t.Fatalf("passes 1st: status=%d X-Cache=%q CC=%q", g1.status, g1.h.Get("X-Cache"), g1.h.Get("Cache-Control"))
	}
	if g2.status != 200 || g2.h.Get("X-Cache") != "HIT" || passCalls != 1 {
		t.Fatalf("passes 2nd: status=%d X-Cache=%q calls=%d", g2.status, g2.h.Get("X-Cache"), passCalls)
	}

	// Unified cache cap enforcement
	now := float64(nowMs())
	for i := 0; i < gpsGapCacheMaxEntries+10; i++ {
		s.storeGpsGapCache("k"+itoa(i), O("ok", true), now)
	}
	if s.gpsGapCache.Len() != gpsGapCacheMaxEntries {
		t.Fatalf("gpsGapCache.Len()=%d, want %d", s.gpsGapCache.Len(), gpsGapCacheMaxEntries)
	}

	// Error payload in hGpsGapPasses returns 500 without Cache-Control and is not cached
	errSrv := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		return O("stops", []any{}, "buses", []any{}, "error", "GPS gap passes query failed"), nil
	})
	er := runHandlerReq(t, errSrv, http.MethodGet, "/api/analytics/gps-gaps/passes?ids=9&days=7", nil, errSrv.hGpsGapPasses)
	if er.status != 500 || er.h.Get("Cache-Control") != "" || errSrv.gpsGapCache.Len() != 0 {
		t.Fatalf("passes error: status=%d CC=%q cacheLen=%d", er.status, er.h.Get("Cache-Control"), errSrv.gpsGapCache.Len())
	}
}

// ---------------------------------------------------------------- #22 ETag & Cache-Control

func TestReportEndpointsCacheControlAndETag304(t *testing.T) {
	s := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		switch op {
		case "generateReport":
			return O("summary", O("totalRecordedArrivals", 10.0), "rankingMostDelayed", []any{}, "agencyStats", []any{}), nil
		case "getMonthlyReport":
			return O("month", "2026-11", "summary", O("totalVisits", 5.0)), nil
		case "getDelayIncidents":
			return O("lineCode", "ALL", "hoursAnalyzed", 168.0, "summary", O(), "topIncidents", []any{}, "incidentTrips", []any{}), nil
		}
		return nil, nil
	})

	checks := []struct {
		name   string
		url    string
		wantCC string
		fn     func(*xreq, *xres) error
	}{
		{"journalism", "/api/analytics/journalism?hours=24", "public, max-age=30", s.hJournalism},
		{"ranking", "/api/analytics/ranking", "public, max-age=30", s.hRanking},
		{"monthly", "/api/analytics/report/monthly?month=2026-11", "public, max-age=60", s.hMonthly},
		{"incidents", "/api/analytics/incidents?hours=168", "public, max-age=30", s.hIncidents},
	}

	for _, tc := range checks {
		r1 := runHandlerReq(t, s, http.MethodGet, tc.url, nil, tc.fn)
		if r1.status != http.StatusOK {
			t.Fatalf("%s 1st status=%d, want 200", tc.name, r1.status)
		}
		if gotCC := r1.h.Get("Cache-Control"); gotCC != tc.wantCC {
			t.Errorf("%s Cache-Control=%q, want %q", tc.name, gotCC, tc.wantCC)
		}
		etag := r1.h.Get("ETag")
		if etag == "" {
			t.Fatalf("%s missing ETag", tc.name)
		}
		r2 := runHandlerReq(t, s, http.MethodGet, tc.url, map[string]string{"If-None-Match": etag}, tc.fn)
		if r2.status != http.StatusNotModified {
			t.Errorf("%s conditional GET status=%d, want 304", tc.name, r2.status)
		}
		if len(r2.body) != 0 {
			t.Errorf("%s 304 body len=%d, want 0", tc.name, len(r2.body))
		}
	}

	// Error responses must NOT emit Cache-Control
	errSrv := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		switch op {
		case "generateReport":
			return emptyJournalism().Set("error", "Journalism report query failed"), nil
		case "getMonthlyReport":
			msg := "Monthly report query failed"
			return monthlyShell(getMadridMonthRange("2026-11"), &msg), nil
		}
		return nil, nil
	})
	ej := runHandlerReq(t, errSrv, http.MethodGet, "/api/analytics/journalism?hours=24", nil, errSrv.hJournalism)
	if ej.status != 500 || ej.h.Get("Cache-Control") != "" {
		t.Fatalf("journalism error: status=%d CC=%q, want 500 and empty CC", ej.status, ej.h.Get("Cache-Control"))
	}
	em := runHandlerReq(t, errSrv, http.MethodGet, "/api/analytics/report/monthly?month=2026-11", nil, errSrv.hMonthly)
	if em.status != http.StatusServiceUnavailable || em.h.Get("Cache-Control") != "no-store" {
		t.Fatalf("monthly error: status=%d CC=%q, want 503 and no-store", em.status, em.h.Get("Cache-Control"))
	}
	var emBody map[string]any
	if err := json.Unmarshal(em.body, &emBody); err != nil {
		t.Fatalf("unmarshal monthly error body: %v", err)
	}
	if emBody["success"] != false || emBody["error"] != "Monthly report query failed" {
		t.Fatalf("monthly error body = %v, want success=false and error message", emBody)
	}
	ei := runHandlerReq(t, errSrv, http.MethodGet, "/api/analytics/incidents?line=BAD", nil, errSrv.hIncidents)
	if ei.status != 400 || ei.h.Get("Cache-Control") != "" {
		t.Fatalf("incidents 400 should not set Cache-Control, got status=%d CC=%q", ei.status, ei.h.Get("Cache-Control"))
	}
}

// ---------------------------------------------------------------- #23 Consolidated SQL

func TestDelayMeasurementComparisonSinglePass(t *testing.T) {
	loadTestSchedules(t)
	h := newTestHistoryDB(t)
	rdr, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer rdr.close()

	// Empty DB -> nil, nil
	emptyScan, err := rdr.scanJournalismReport(0, float64(nowMs()), true, &anomalyIndex{})
	if err != nil {
		t.Fatalf("empty scan: %v", err)
	}
	empty, err := emptyScan.comp.build()
	if err != nil || empty != nil {
		t.Fatalf("empty comparison: got (%v, %v), want (nil, nil)", empty, err)
	}

	// Insert 3 rows across L2 and L1 and 2 distinct hours (10:00 and 12:00 UTC -> 11:00 and 13:00 Madrid in winter)
	baseTs := float64(1763546400000) // 2025-11-19T10:00:00Z (11:00 CET)
	rows := []struct {
		line     string
		ts       float64
		delay    float64
		measured float64
		agrees   any
	}{
		{"L2", baseTs, 2.0, 2.5, 1.0},           // agreed (|0.5|<=1), confirmed
		{"L1", baseTs + 7200000, 4.0, 7.0, 0.0}, // not agreed (|3|>1), checked not confirmed
		{"L1", baseTs + 7260000, 1.0, 1.5, nil}, // agreed (|0.5|<=1), not checked
	}
	for i, r := range rows {
		_, err := h.run(
			`INSERT INTO stop_visits (agency_id, mode, vehicle_id, line_code, stop_name, first_ts, last_ts, delay_mins, measured_delay_mins, measured_method, trip_agrees, sample_count, is_realtime, source)
			 VALUES ('mataro', 'bus', ?, ?, 'Stop', ?, ?, ?, ?, 'operator_trip', ?, 1, 1, 'live')`,
			"260"+itoa(i), r.line, r.ts, r.ts, r.delay, r.measured, r.agrees,
		)
		if err != nil {
			t.Fatalf("insert row %d: %v", i, err)
		}
	}

	scan, err := rdr.scanJournalismReport(baseTs-1000, baseTs+86400000, true, &anomalyIndex{})
	if err != nil {
		t.Fatalf("scanJournalismReport failed: %v", err)
	}
	out, err := scan.comp.build()
	if err != nil || out == nil {
		t.Fatalf("comparison failed: out=%v err=%v", out, err)
	}
	if out.Get("hasData") != true || out.Str("method") != "operator_trip" {
		t.Fatalf("unexpected header: %s", toJSON(out))
	}
	if out.Num("comparedVisits") != 3 || out.Num("agreedVisits") != 2 || out.Num("tripCheckedVisits") != 2 || out.Num("tripConfirmedVisits") != 1 {
		t.Fatalf("unexpected overall counts: %s", toJSON(out))
	}
	// operatorAvg = (2+4+1)/3 = 2.333 -> 2.3; measuredAvg = (2.5+7+1.5)/3 = 3.666 -> 3.7; bias = (0.5+3+0.5)/3 = 1.333 -> 1.3
	if out.Num("operatorAvgDelay") != 2.3 || out.Num("measuredAvgDelay") != 3.7 || out.Num("biasMins") != 1.3 {
		t.Fatalf("unexpected averages: %s", toJSON(out))
	}
	if out.Num("agreementPct") != 66.7 || out.Num("tripConfirmedPct") != 50 {
		t.Fatalf("unexpected pcts: %s", toJSON(out))
	}
	byLine := out.Arr("byLine")
	if len(byLine) != 2 || byLine[0].(*Obj).Str("lineCode") != "L1" || byLine[1].(*Obj).Str("lineCode") != "L2" {
		t.Fatalf("byLine should be sorted [L1, L2], got %s", toJSON(byLine))
	}
	byHour := out.Arr("byHour")
	if len(byHour) != 2 || !(byHour[0].(*Obj).Num("hour") < byHour[1].(*Obj).Num("hour")) {
		t.Fatalf("byHour should be sorted ascending, got %s", toJSON(byHour))
	}
}

func TestGetLineDelayStatsFallbackOrder(t *testing.T) {
	loadTestSchedules(t)
	h := newTestHistoryDB(t)
	// Anchor inside L1 weekday daytime service hours so serviceFilter never excludes our test rows.
	nowT := madridTime(nowMs())
	anchor := nowT
	if anchor.Hour() < 8 || anchor.Hour() >= 21 {
		anchor = anchor.Add(-12 * 3600 * 1e9)
	}
	ts := float64(anchor.UnixMilli()) - 60000
	dateHour, _ := railHourCutoff(ts)
	windowHours := 48.0

	// 0. Empty -> noLineStatsDB
	s0 := h.getLineDelayStats("L1", windowHours, nil)
	if s0.Num("totalVisits") != 0 {
		t.Fatalf("empty stats totalVisits=%v, want 0", s0.Num("totalVisits"))
	}

	// 4. Lowest priority: hourly_line_stats
	if _, err := h.run(
		`INSERT INTO hourly_line_stats (timestamp, date_hour, agency_id, line_code, sample_count, avg_delay_mins, delay_sum, max_delay_mins, on_time_count, early_count, late_count)
		 VALUES (?, ?, 'mataro', 'L1', 10, 2.0, 20.0, 6.0, 7, 1, 2)`,
		ts, dateHour,
	); err != nil {
		t.Fatalf("insert hourly_line_stats: %v", err)
	}
	s4 := h.getLineDelayStats("L1", windowHours, nil)
	if s4.Num("totalSamples") != 10 || s4.Get("severitySplitMeasured") != false || s4.Num("onTimePct") != 70 {
		t.Fatalf("hourly_line_stats fallback mismatch: %s", toJSON(s4))
	}

	// 3. Next priority: hourly_line_visit_stats overrides hourly_line_stats
	if _, err := h.run(
		`INSERT INTO hourly_line_visit_stats (timestamp, date_hour, agency_id, line_code, visit_count, sample_count, delay_sum, max_delay_mins, on_time_count, early_count, late_count)
		 VALUES (?, ?, 'mataro', 'L1', 5, 15, 10.0, 4.0, 4, 0, 1)`,
		ts, dateHour,
	); err != nil {
		t.Fatalf("insert hourly_line_visit_stats: %v", err)
	}
	s3 := h.getLineDelayStats("L1", windowHours, nil)
	if s3.Num("totalVisits") != 5 || s3.Num("totalSamples") != 15 || s3.Num("onTimePct") != 80 {
		t.Fatalf("hourly_line_visit_stats fallback mismatch: %s", toJSON(s3))
	}

	// 2. Next priority: delay_logs overrides hourly_line_visit_stats
	if _, err := h.run(
		`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, agency, agency_id, stop_name, delay_mins, is_realtime)
		 VALUES (?, '2601', '1', 'L1', 'Mataró Bus', 'mataro', 'S1', 6.0, 1)`,
		ts,
	); err != nil {
		t.Fatalf("insert delay_logs: %v", err)
	}
	s2 := h.getLineDelayStats("L1", windowHours, nil)
	if s2.Num("totalSamples") != 1 || s2.Get("severitySplitMeasured") != true || s2.Num("moderateLatePct") != 0 || s2.Num("severeLatePct") != 100 {
		t.Fatalf("delay_logs fallback mismatch: %s", toJSON(s2))
	}
	if _, err := h.run(
		`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, agency, agency_id, stop_name, delay_mins, is_realtime)
		 VALUES (?, '2602', '1', 'L1', 'Mataró Bus', 'mataro', 'S1', 4.0, 1)`,
		ts,
	); err != nil {
		t.Fatalf("insert moderate delay_logs: %v", err)
	}
	s2Mod := h.getLineDelayStats("L1", windowHours, nil)
	if s2Mod.Num("totalSamples") != 2 || s2Mod.Num("moderateLatePct") != 50 || s2Mod.Num("severeLatePct") != 50 {
		t.Fatalf("delay_logs moderate/severe partition mismatch: %s", toJSON(s2Mod))
	}

	// 1. Highest priority: stop_visits overrides delay_logs
	if _, err := h.run(
		`INSERT INTO stop_visits (agency_id, mode, vehicle_id, line_code, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, source)
		 VALUES ('mataro', 'bus', '2601', 'L1', 'S1', ?, ?, 1.0, 4, 1, 'live')`,
		ts, ts,
	); err != nil {
		t.Fatalf("insert stop_visits: %v", err)
	}
	s1 := h.getLineDelayStats("L1", windowHours, nil)
	if s1.Num("totalVisits") != 1 || s1.Num("totalSamples") != 4 || s1.Num("onTimePct") != 100 {
		t.Fatalf("stop_visits priority mismatch: %s", toJSON(s1))
	}
	// Verify stop_visits moderate (3 < d < 5) and severe (d >= 5) partition cleanly at 4.0 and 5.0 min.
	if _, err := h.run(
		`INSERT INTO stop_visits (agency_id, mode, vehicle_id, line_code, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, source)
		 VALUES ('mataro', 'bus', '2602', 'L1', 'S1', ?, ?, 4.0, 1, 1, 'live'),
		        ('mataro', 'bus', '2603', 'L1', 'S1', ?, ?, 5.0, 1, 1, 'live')`,
		ts, ts, ts, ts,
	); err != nil {
		t.Fatalf("insert stop_visits moderate/severe: %v", err)
	}
	s1Split := h.getLineDelayStats("L1", windowHours, nil)
	if s1Split.Num("totalVisits") != 3 || s1Split.Num("moderateLatePct") != 33 || s1Split.Num("severeLatePct") != 33 {
		t.Fatalf("stop_visits moderate/severe partition mismatch: %s", toJSON(s1Split))
	}
}

func TestHMonthlyStaleRefreshErrorsAndEviction(t *testing.T) {
	// 1. X-Cache: STALE background refresh + concurrent monthlyRefresh deduplication.
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	var calls atomic.Int32

	var s *Server
	s = newTestServer(t, func(op string, args any, _ float64) (any, error) {
		if op != "getMonthlyReport" {
			t.Fatalf("unexpected op %q", op)
		}
		calls.Add(1)
		s.w.await(func() {
			started <- struct{}{}
			<-release
		})
		return O("month", "2026-10", "summary", O("totalVisits", 42.0)), nil
	})

	const monthKey = "2026-10"
	staleTs := float64(nowMs()) - (monthlyFreshMs + 60_000)
	s.monthlyCache.Set(monthKey, &cachedData{
		data:      O("month", monthKey, "summary", O("totalVisits", 7.0)),
		timestamp: staleTs,
	})

	// First request serves stale payload immediately and triggers background refresh.
	r1 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/report/monthly?month=2026-10", nil, s.hMonthly)
	if r1.status != http.StatusOK || r1.h.Get("X-Cache") != "STALE" || r1.h.Get("Cache-Control") != "public, max-age=60" {
		t.Fatalf("first stale req: status=%d X-Cache=%q CC=%q", r1.status, r1.h.Get("X-Cache"), r1.h.Get("Cache-Control"))
	}
	var b1 map[string]any
	if err := json.Unmarshal(r1.body, &b1); err != nil {
		t.Fatalf("unmarshal stale body: %v", err)
	}
	if sum := b1["summary"].(map[string]any); sum["totalVisits"] != 7.0 {
		t.Fatalf("expected stale totalVisits=7, got %v", sum["totalVisits"])
	}

	// Wait until background refresh goroutine is in flight.
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for background refresh to start")
	}

	// Second request while refresh is in flight must also return STALE and NOT spawn a second query.
	r2 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/report/monthly?month=2026-10", nil, s.hMonthly)
	if r2.status != http.StatusOK || r2.h.Get("X-Cache") != "STALE" {
		t.Fatalf("second stale req: status=%d X-Cache=%q", r2.status, r2.h.Get("X-Cache"))
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected deduplicated refresh calls=1, got %d", got)
	}

	// Release background refresh and wait for monthlyRefresh flag to clear.
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.refreshMu.Lock()
		busy := s.monthlyRefresh[monthKey]
		s.refreshMu.Unlock()
		if !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for monthlyRefresh to clear")
		}
		runtime.Gosched()
	}

	// Third request should now be a fresh HIT with the updated totalVisits=42.
	r3 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/report/monthly?month=2026-10", nil, s.hMonthly)
	if r3.status != http.StatusOK || r3.h.Get("X-Cache") != "HIT" {
		t.Fatalf("post-refresh req: status=%d X-Cache=%q", r3.status, r3.h.Get("X-Cache"))
	}
	var b3 map[string]any
	if err := json.Unmarshal(r3.body, &b3); err != nil {
		t.Fatalf("unmarshal refreshed body: %v", err)
	}
	if sum := b3["summary"].(map[string]any); sum["totalVisits"] != 42.0 {
		t.Fatalf("expected refreshed totalVisits=42, got %v", sum["totalVisits"])
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("total refresh calls = %d, want 1", got)
	}

	// 2. historyQuery error -> 500 via sendInternalError, no Cache-Control.
	errSrv := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		return nil, errors.New("sqlite unavailable")
	})
	rErr := runHandlerReq(t, errSrv, http.MethodGet, "/api/analytics/report/monthly?month=2026-09", nil, errSrv.hMonthly)
	if rErr.status != http.StatusInternalServerError || rErr.h.Get("Cache-Control") != "" {
		t.Fatalf("query error: status=%d CC=%q, want 500 and empty CC", rErr.status, rErr.h.Get("Cache-Control"))
	}

	// 3. Empty/falsy report -> 503 service unavailable.
	emptySrv := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		return nil, nil
	})
	r503 := runHandlerReq(t, emptySrv, http.MethodGet, "/api/analytics/report/monthly?month=2026-08", nil, emptySrv.hMonthly)
	if r503.status != http.StatusServiceUnavailable {
		t.Fatalf("empty report status = %d, want 503", r503.status)
	}
	var b503 map[string]any
	if err := json.Unmarshal(r503.body, &b503); err != nil {
		t.Fatalf("unmarshal 503 body: %v", err)
	}
	if b503["success"] != false || b503["error"] != "Monthly report service unavailable." {
		t.Fatalf("unexpected 503 body: %v", b503)
	}

	// 4. storeMonthly evicts oldest entries past 24 entries.
	evSrv := newTestServer(t, nil)
	for i := 0; i < 26; i++ {
		k := fmt.Sprintf("2024-%02d", i+1)
		evSrv.storeMonthly(k, O("month", k), float64(1000+i))
	}
	if evSrv.monthlyCache.Len() != 24 {
		t.Fatalf("monthlyCache.Len() = %d, want 24", evSrv.monthlyCache.Len())
	}
	if _, ok := evSrv.monthlyCache.Get("2024-01"); ok {
		t.Errorf("expected oldest key 2024-01 to be evicted")
	}
	if _, ok := evSrv.monthlyCache.Get("2024-02"); ok {
		t.Errorf("expected second oldest key 2024-02 to be evicted")
	}
	if _, ok := evSrv.monthlyCache.Get("2024-03"); !ok {
		t.Errorf("expected 2024-03 to remain in monthlyCache")
	}
	if _, ok := evSrv.monthlyCache.Get("2024-26"); !ok {
		t.Errorf("expected newest key 2024-26 to remain in monthlyCache")
	}
}

func TestJournalismPrecompressedSingleCopyAndEdgeCases(t *testing.T) {
	now := float64(nowMs())
	stops := make([]any, 80)
	for i := range stops {
		stops[i] = O(
			"stopId", fmt.Sprintf("STOP_%03d", i),
			"stopName", fmt.Sprintf("Parada Observatori %d", i),
			"avgDelaySec", float64(i*2),
			"samples", float64(10+i),
		)
	}
	largeEntry := newReportEntry(O(
		"summary", O("totalRecordedArrivals", 123.0, "avgDelaySec", 42.0),
		"meta", O("generatedTimestamp", now, "timeframeHours", 24.0, "isCached", true),
		"allStopDelays", stops,
	))
	if largeEntry == nil || len(largeEntry.respGz) == 0 || largeEntry.respRaw != nil {
		t.Fatalf("expected largeEntry to be precompressed with nil respRaw")
	}
	smallEntry := newReportEntry(O(
		"summary", O("totalRecordedArrivals", 7.0),
		"meta", O("generatedTimestamp", now, "timeframeHours", 48.0, "isCached", true),
	))
	if smallEntry == nil || len(smallEntry.respRaw) == 0 || smallEntry.respGz != nil {
		t.Fatalf("expected smallEntry to keep respRaw without gzip")
	}

	s := newTestServer(t, nil)
	s.limiter = newAPILimiter()
	s.reports.cached["24"] = largeEntry
	s.reports.cached["48"] = smallEntry
	s.buildRoutes()

	assertSingleCopyReport := func(t *testing.T, raw []byte, wantArrivals float64) {
		t.Helper()
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatalf("unmarshal body: %v", err)
		}
		if len(body) != 2 || body["success"] != true {
			t.Fatalf("expected only {success:true, report:{...}} at root, got keys=%v", body)
		}
		for _, dup := range []string{"summary", "meta", "allStopDelays"} {
			if _, exists := body[dup]; exists {
				t.Errorf("unexpected duplicated top-level key %q in journalism response", dup)
			}
		}
		rep, ok := body["report"].(map[string]any)
		if !ok {
			t.Fatalf("expected report object, got %T", body["report"])
		}
		sum, ok := rep["summary"].(map[string]any)
		if !ok || sum["totalRecordedArrivals"] != wantArrivals {
			t.Fatalf("unexpected report.summary: %v", rep["summary"])
		}
	}

	// 1. Gzip client via full ServeHTTP (including res.flush) on /api/analytics/journalism and /api/retards/journalism.
	for _, path := range []string{"/api/analytics/journalism?hours=24", "/api/retards/journalism?hours=24"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status=%d, want 200", path, rec.Code)
		}
		if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
			t.Errorf("%s Content-Encoding=%q, want gzip", path, got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "public, max-age=30" {
			t.Errorf("%s Cache-Control=%q, want public, max-age=30", path, got)
		}
		if got := rec.Header().Get("ETag"); got != largeEntry.respETagGz || !strings.HasPrefix(got, `W/"`) {
			t.Errorf("%s ETag=%q, want %q", path, got, largeEntry.respETagGz)
		}
		if !bytes.Equal(rec.Body.Bytes(), largeEntry.respGz) {
			t.Fatalf("%s response bytes differ from precompressed respGz (possible double compression)", path)
		}
		assertSingleCopyReport(t, gunzipBytes(rec.Body.Bytes()), 123.0)

		// Matching If-None-Match -> 304 Not Modified with empty body.
		req304 := httptest.NewRequest(http.MethodGet, path, nil)
		req304.Header.Set("Accept-Encoding", "gzip")
		req304.Header.Set("If-None-Match", largeEntry.respETagGz)
		rec304 := httptest.NewRecorder()
		s.ServeHTTP(rec304, req304)
		if rec304.Code != http.StatusNotModified || rec304.Body.Len() != 0 {
			t.Fatalf("%s 304: status=%d bodyLen=%d", path, rec304.Code, rec304.Body.Len())
		}
	}

	// 2. Non-gzip client receives gunzipped JSON with respETagRaw and 304 on If-None-Match.
	reqRaw := httptest.NewRequest(http.MethodGet, "/api/analytics/journalism?hours=24", nil)
	recRaw := httptest.NewRecorder()
	s.ServeHTTP(recRaw, reqRaw)
	if recRaw.Code != http.StatusOK || recRaw.Header().Get("Content-Encoding") != "" {
		t.Fatalf("identity GET: status=%d CE=%q", recRaw.Code, recRaw.Header().Get("Content-Encoding"))
	}
	if got := recRaw.Header().Get("ETag"); got != largeEntry.respETagRaw {
		t.Errorf("identity ETag=%q, want %q", got, largeEntry.respETagRaw)
	}
	assertSingleCopyReport(t, recRaw.Body.Bytes(), 123.0)

	reqRaw304 := httptest.NewRequest(http.MethodGet, "/api/analytics/journalism?hours=24", nil)
	reqRaw304.Header.Set("If-None-Match", largeEntry.respETagRaw)
	recRaw304 := httptest.NewRecorder()
	s.ServeHTTP(recRaw304, reqRaw304)
	if recRaw304.Code != http.StatusNotModified || recRaw304.Body.Len() != 0 {
		t.Fatalf("identity 304: status=%d bodyLen=%d", recRaw304.Code, recRaw304.Body.Len())
	}

	reqRawHead := httptest.NewRequest(http.MethodHead, "/api/analytics/journalism?hours=24", nil)
	recRawHead := httptest.NewRecorder()
	s.ServeHTTP(recRawHead, reqRawHead)
	if recRawHead.Code != http.StatusOK || recRawHead.Body.Len() != 0 || recRawHead.Header().Get("Content-Encoding") != "" {
		t.Fatalf("identity HEAD: status=%d bodyLen=%d CE=%q", recRawHead.Code, recRawHead.Body.Len(), recRawHead.Header().Get("Content-Encoding"))
	}
	if got := recRawHead.Header().Get("ETag"); got != largeEntry.respETagRaw {
		t.Errorf("identity HEAD ETag=%q, want %q", got, largeEntry.respETagRaw)
	}

	// 3. Small *reportEntry (< 1024 bytes) skips gzip even when client accepts gzip.
	reqSmall := httptest.NewRequest(http.MethodGet, "/api/analytics/journalism?hours=48", nil)
	reqSmall.Header.Set("Accept-Encoding", "gzip")
	recSmall := httptest.NewRecorder()
	s.ServeHTTP(recSmall, reqSmall)
	if recSmall.Code != http.StatusOK || recSmall.Header().Get("Content-Encoding") != "" {
		t.Fatalf("small report: status=%d CE=%q", recSmall.Code, recSmall.Header().Get("Content-Encoding"))
	}
	if got := recSmall.Header().Get("ETag"); got != smallEntry.respETagRaw {
		t.Errorf("small report ETag=%q, want %q", got, smallEntry.respETagRaw)
	}
	assertSingleCopyReport(t, recSmall.Body.Bytes(), 7.0)

	// 4. Non-*reportEntry fallback (emptyReportSkeleton) emits single-copy JSON with Cache-Control.
	skelSrv := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		return emptyReportSkeleton(), nil
	})
	rSkel := runHandlerReq(t, skelSrv, http.MethodGet, "/api/analytics/journalism?hours=24", nil, skelSrv.hJournalism)
	if rSkel.status != http.StatusOK || rSkel.h.Get("Cache-Control") != "public, max-age=30" {
		t.Fatalf("skeleton fallback: status=%d CC=%q", rSkel.status, rSkel.h.Get("Cache-Control"))
	}
	var skelBody map[string]any
	if err := json.Unmarshal(rSkel.body, &skelBody); err != nil {
		t.Fatalf("unmarshal skeleton body: %v", err)
	}
	if len(skelBody) != 2 || skelBody["success"] != true || skelBody["report"] == nil {
		t.Fatalf("skeleton fallback should not duplicate root keys, got %v", skelBody)
	}

	// 5. Cached *reportEntry with empty summary triggers singleflight regeneration.
	var regenCalls atomic.Int32
	regenSrv := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		regenCalls.Add(1)
		return largeEntry, nil
	})
	regenSrv.reports.cached["24"] = newReportEntry(O("summary", O(), "meta", O("generatedTimestamp", now)))
	rRegen := runHandlerReq(t, regenSrv, http.MethodGet, "/api/analytics/journalism?hours=24", map[string]string{"Accept-Encoding": "gzip"}, regenSrv.hJournalism)
	if rRegen.status != http.StatusOK || regenCalls.Load() != 1 {
		t.Fatalf("empty summary regeneration: status=%d calls=%d", rRegen.status, regenCalls.Load())
	}
	assertSingleCopyReport(t, gunzipBytes(rRegen.body), 123.0)

	// 6. *reportEntry with error field returns 500 without Cache-Control.
	errEntrySrv := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		return newReportEntry(O("summary", O("totalRecordedArrivals", 1.0), "error", "Report generation failed")), nil
	})
	rErr := runHandlerReq(t, errEntrySrv, http.MethodGet, "/api/analytics/journalism?hours=24", nil, errEntrySrv.hJournalism)
	if rErr.status != http.StatusInternalServerError || rErr.h.Get("Cache-Control") != "" {
		t.Fatalf("error reportEntry: status=%d CC=%q, want 500 and empty CC", rErr.status, rErr.h.Get("Cache-Control"))
	}

	// 7. Missing report (failed singleflight) returns 503 without Cache-Control.
	missSrv := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		return nil, errors.New("worker warming up")
	})
	r503 := runHandlerReq(t, missSrv, http.MethodGet, "/api/analytics/journalism?hours=24", nil, missSrv.hJournalism)
	if r503.status != http.StatusServiceUnavailable || r503.h.Get("Cache-Control") != "" {
		t.Fatalf("warming up 503: status=%d CC=%q, want 503 and empty CC", r503.status, r503.h.Get("Cache-Control"))
	}
}

func BenchmarkJournalismHandler(b *testing.B) {
	b.Setenv("REPORTS_DIR", filepath.Join(b.TempDir(), "reports"))
	w := newWorld("test")
	s := &Server{
		w:               w,
		reports:         newReportCache(w),
		registry:        newTrackerRegistry(w.tracker),
		incidentCache:   newJSMap(),
		incidentRefresh: map[string]bool{},
		inspectCache:    newJSMap(),
		monthlyCache:    newJSMap(),
		monthlyRefresh:  map[string]bool{},
		gpsGapCache:     newJSMap(),
		operatorCache:   newJSMap(),
	}
	s.buildRoutes()
	s.limiter = nil

	// Build a ~1.3 MB realistic journalism report fixture.
	stops := make([]any, 7700)
	for i := range stops {
		stops[i] = O(
			"stopId", fmt.Sprintf("MAT_%04d", i),
			"stopName", fmt.Sprintf("Parada de prova Observatori %04d - Carrer de la Riera", i),
			"lineCode", fmt.Sprintf("L%d", (i%8)+1),
			"avgDelaySec", float64(i%180),
			"maxDelaySec", float64(180+(i%300)),
			"samples", float64(25+(i%50)),
			"onTimePct", 82.5,
		)
	}
	entry := newReportEntry(O(
		"summary", O("totalRecordedArrivals", 45000.0, "avgDelaySec", 38.4, "onTimePct", 84.2),
		"meta", O("generatedTimestamp", float64(nowMs()), "timeframeHours", 24.0, "isCached", true),
		"allStopDelays", stops,
	))
	if entry == nil || len(entry.respGz) == 0 {
		b.Fatal("failed to build precompressed benchmark reportEntry")
	}
	rawLen := float64(len(gunzipBytes(entry.respGz)))
	gzLen := float64(len(entry.respGz))
	s.reports.cached["24"] = entry

	runBench := func(b *testing.B, headers map[string]string) {
		b.ReportAllocs()
		b.ResetTimer()
		var totalLockNs int64
		for i := 0; i < b.N; i++ {
			req := httptest.NewRequest(http.MethodGet, "/api/analytics/journalism?hours=24", nil)
			for k, v := range headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			pathname, rawQuery, _ := splitTarget("/api/analytics/journalism?hours=24")
			q := &xreq{
				r:        req,
				method:   req.Method,
				url:      "/api/analytics/journalism?hours=24",
				pathname: pathname,
				query:    parseQuery(rawQuery),
				params:   O(),
			}
			res := newXres(rec, q)
			res.compress = true

			t0 := time.Now()
			s.w.mu.Lock()
			s.dispatch(q, res, true)
			s.w.mu.Unlock()
			totalLockNs += time.Since(t0).Nanoseconds()

			if err := res.flush(); err != nil && res.status != http.StatusNotModified {
				b.Fatalf("flush: %v", err)
			}
		}
		b.StopTimer()
		b.ReportMetric(rawLen, "raw_bytes")
		b.ReportMetric(gzLen, "gz_bytes")
		b.ReportMetric(float64(totalLockNs)/float64(b.N), "lock_ns/op")
	}

	b.Run("gzip", func(b *testing.B) {
		runBench(b, map[string]string{"Accept-Encoding": "gzip"})
	})
	b.Run("gzip_304", func(b *testing.B) {
		runBench(b, map[string]string{"Accept-Encoding": "gzip", "If-None-Match": entry.respETagGz})
	})
	b.Run("identity", func(b *testing.B) {
		runBench(b, nil)
	})
	b.Run("identity_304", func(b *testing.B) {
		runBench(b, map[string]string{"If-None-Match": entry.respETagRaw})
	})
}
