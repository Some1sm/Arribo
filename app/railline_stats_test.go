package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// rawRailLineStatsForTest computes the reference 24h rail line stats directly
// from raw stop_visits using the original unrolled query for exact parity checks.
func rawRailLineStatsForTest(t *testing.T, h *HistoryDB, agencyID, line string, hours float64, now float64) *Obj {
	t.Helper()
	var op *operatorInfo
	for i := range reportOperators {
		if reportOperators[i].ID == agencyID {
			op = &reportOperators[i]
		}
	}
	if op == nil {
		return nil
	}
	on := op.OnTimeMaxMins
	r, err := h.get(`SELECT COUNT(*) AS n, AVG(delay_mins) AS avgDelay, MAX(delay_mins) AS maxDelay,
	    SUM(CASE WHEN delay_mins > ? THEN 1 ELSE 0 END) AS late,
	    SUM(CASE WHEN delay_mins < -1 THEN 1 ELSE 0 END) AS early,
	    SUM(CASE WHEN delay_mins >= -1 AND delay_mins <= ? THEN 1 ELSE 0 END) AS onTime
	  FROM stop_visits WHERE agency_id = ? AND line_code = ? AND last_ts >= ? AND `+validDelaySQL,
		on, on, agencyID, line, now-hours*3600000)
	if err != nil {
		t.Fatalf("raw query failed: %v", err)
	}
	if r == nil {
		return nil
	}
	n := jsNumber(r.Get("n"))
	if !(n > 0) {
		return nil
	}
	pct := func(v any) any { return jsRound(jsNumber(v)*1000/n) / 10 }
	return O(
		"totalVisits", n,
		"avgDelayMins", jsRound(jsNumber(r.Get("avgDelay"))*10)/10,
		"maxDelayMins", r.Get("maxDelay"),
		"latePct", pct(r.Get("late")),
		"earlyPct", pct(r.Get("early")),
		"onTimePct", pct(r.Get("onTime")),
		"onTimeMaxMins", on,
		"source", "gtfsrt_trip_update",
	)
}

func TestGetRailLineStatsRollupParity(t *testing.T) {
	insertVisit := func(t *testing.T, h *HistoryDB, agency, line, veh string, delay, ts float64) {
		t.Helper()
		if err := h.withTx(func() error {
			return h.recordStopVisitLocked(O(
				"vehicleId", veh, "lineCode", line, "stopName", "Sants",
				"firstTs", ts, "lastTs", ts, "delayMins", delay,
				"sampleCount", 1.0, "isRealTime", true, "source", "live",
				"agencyId", agency, "mode", "rail",
				"measuredMethod", "gtfsrt_trip_update", "timesSource", "gtfsrt",
			))
		}); err != nil {
			t.Fatalf("insert stop_visit: %v", err)
		}
	}

	t.Run("folded hours plus partial cutoff hour plus unfolded tail matches raw stop_visits", func(t *testing.T) {
		h := newOperatorTestDB(t)
		now := float64(nowMs())
		cutoff := now - 24*3600000
		_, hourEnd := railHourCutoff(cutoff)

		// Before cutoff (must be excluded even after folding).
		insertVisit(t, h, "renfe_rodalies", "R1", "old-1", 40, cutoff-3600000)
		insertVisit(t, h, "renfe_rodalies", "R1", "old-2", 25, cutoff-60000)

		// Partial cutoff hour: [cutoff, hourEnd) -> folded into rail_hourly_stats
		// at cutoffHour, so getRailLineStats must read these from stop_visits partial scan.
		if hourEnd-cutoff > 120000 {
			insertVisit(t, h, "renfe_rodalies", "R1", "part-early", -3, cutoff+10000)
			insertVisit(t, h, "renfe_rodalies", "R1", "part-ontime", 5, cutoff+20000)
			insertVisit(t, h, "renfe_rodalies", "R1", "part-late", 18, cutoff+30000)
			insertVisit(t, h, "renfe_rodalies", "R1", "part-sentinel", -15, cutoff+40000)
		}

		// Folded full Madrid hours: cover every late bucket (late15, late30, late60, late_over60),
		// early (< -1), on-time (-1..5), and sentinel (<= -15).
		foldedDelays := []float64{-2, -1, 0, 3, 5, 6, 15, 16, 30, 31, 60, 61, -20}
		for i, d := range foldedDelays {
			ts := hourEnd + float64(i+1)*1800000 // every 30 min after hourEnd
			if ts < now-60000 {
				insertVisit(t, h, "renfe_rodalies", "R1", fmt.Sprintf("fold-%d", i), d, ts)
			}
		}

		// FGC line with OnTimeMaxMins=3 (delay 4 is late for FGC, on-time for Rodalies).
		for i, d := range []float64{-2, -1, 3, 4, 17, 45, 70} {
			ts := hourEnd + float64(i+1)*1800000
			if ts < now-60000 {
				insertVisit(t, h, "fgc", "L6", fmt.Sprintf("fgc-fold-%d", i), d, ts)
			}
		}

		// Other line / agency noise.
		insertVisit(t, h, "renfe_rodalies", "R2S", "noise-1", 99, hourEnd+600000)
		insertVisit(t, h, "fgc", "R1", "noise-2", 99, hourEnd+600000)

		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("aggregateRailHistory: %v", err)
		}

		// Unfolded tail (id > lastID): mix of early, on-time, late, and sentinel.
		insertVisit(t, h, "renfe_rodalies", "R1", "tail-1", -4, now-30000)
		insertVisit(t, h, "renfe_rodalies", "R1", "tail-2", 4, now-20000)
		insertVisit(t, h, "renfe_rodalies", "R1", "tail-3", 75, now-10000)
		insertVisit(t, h, "renfe_rodalies", "R1", "tail-sentinel", -18, now-5000)
		insertVisit(t, h, "fgc", "L6", "fgc-tail-1", 5, now-15000)

		for _, tc := range []struct {
			agency string
			line   string
		}{
			{"renfe_rodalies", "R1"},
			{"fgc", "L6"},
		} {
			got, err := h.getRailLineStats(tc.agency, tc.line, 24)
			if err != nil {
				t.Fatalf("getRailLineStats(%s,%s): %v", tc.agency, tc.line, err)
			}
			want := rawRailLineStatsForTest(t, h, tc.agency, tc.line, 24, now)
			if string(toJSON(got)) != string(toJSON(want)) {
				t.Fatalf("parity mismatch for %s:%s:\ngot:  %s\nwant: %s", tc.agency, tc.line, toJSON(got), toJSON(want))
			}
		}
	})

	t.Run("all negative delays preserve negative maxDelayMins across folded and tail", func(t *testing.T) {
		h := newOperatorTestDB(t)
		now := float64(nowMs())
		_, hourEnd := railHourCutoff(now - 24*3600000)

		insertVisit(t, h, "renfe_rodalies", "R4", "neg-1", -6, hourEnd+3600000)
		insertVisit(t, h, "renfe_rodalies", "R4", "neg-2", -4, hourEnd+7200000)
		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("aggregateRailHistory: %v", err)
		}
		insertVisit(t, h, "renfe_rodalies", "R4", "neg-3", -2, now-10000)

		got, err := h.getRailLineStats("renfe_rodalies", "R4", 24)
		if err != nil || got == nil {
			t.Fatalf("getRailLineStats negative delays: got=%v err=%v", got, err)
		}
		want := rawRailLineStatsForTest(t, h, "renfe_rodalies", "R4", 24, now)
		if string(toJSON(got)) != string(toJSON(want)) {
			t.Fatalf("negative delay parity mismatch:\ngot:  %s\nwant: %s", toJSON(got), toJSON(want))
		}
		if got.Get("maxDelayMins") != -2.0 {
			t.Fatalf("maxDelayMins = %v, want -2", got.Get("maxDelayMins"))
		}
	})

	t.Run("lastID == 0 fallback, empty results, and unknown operator", func(t *testing.T) {
		h := newOperatorTestDB(t)
		now := float64(nowMs())

		// Empty DB (lastID == 0).
		if st, err := h.getRailLineStats("renfe_rodalies", "R1", 24); err != nil || st != nil {
			t.Fatalf("empty DB: st=%v err=%v", st, err)
		}
		// Unknown operator.
		if st, err := h.getRailLineStats("unknown_op", "R1", 24); err != nil || st != nil {
			t.Fatalf("unknown op: st=%v err=%v", st, err)
		}

		// Seed without running aggregateRailHistory -> lastID == 0 fallback path.
		insertVisit(t, h, "renfe_rodalies", "R1", "v1", 0, now-60000)
		insertVisit(t, h, "renfe_rodalies", "R1", "v2", 12, now-120000)
		insertVisit(t, h, "renfe_rodalies", "R1", "v3", -3, now-180000)

		var usedHourly bool
		h.onQuery = func(q string) {
			if strings.Contains(q, "FROM rail_hourly_stats") {
				usedHourly = true
			}
		}
		got, err := h.getRailLineStats("renfe_rodalies", "R1", 24)
		h.onQuery = nil
		if err != nil || got == nil {
			t.Fatalf("fallback getRailLineStats: got=%v err=%v", got, err)
		}
		if usedHourly {
			t.Fatal("expected lastID == 0 fallback to skip rail_hourly_stats")
		}
		want := rawRailLineStatsForTest(t, h, "renfe_rodalies", "R1", 24, now)
		if string(toJSON(got)) != string(toJSON(want)) {
			t.Fatalf("fallback parity mismatch:\ngot:  %s\nwant: %s", toJSON(got), toJSON(want))
		}

		// After folding, an empty line still returns nil.
		if _, err := h.aggregateRailHistory(); err != nil {
			t.Fatalf("aggregateRailHistory: %v", err)
		}
		if st, err := h.getRailLineStats("renfe_rodalies", "R99", 24); err != nil || st != nil {
			t.Fatalf("folded empty line: st=%v err=%v", st, err)
		}
	})
}

func TestGetRailLineStatsWALSnapshotIsolation(t *testing.T) {
	h := newOperatorTestDB(t)
	now := float64(nowMs())
	_, hourEnd := railHourCutoff(now - 24*3600000)
	tsBase := hourEnd + 3600000

	insertVisit := func(veh string, delay, ts float64) {
		if err := h.withTx(func() error {
			return h.recordStopVisitLocked(O(
				"vehicleId", veh, "lineCode", "R1", "stopName", "Sants",
				"firstTs", ts, "lastTs", ts, "delayMins", delay,
				"agencyId", "renfe_rodalies", "mode", "rail",
			))
		}); err != nil {
			t.Fatalf("insert stop_visit: %v", err)
		}
	}

	// 2 folded visits + 3 unfolded visits = 5 total visits.
	insertVisit("v1", 2, tsBase+1000)
	insertVisit("v2", 8, tsBase+2000)
	if _, err := h.aggregateRailHistory(); err != nil {
		t.Fatalf("initial aggregateRailHistory: %v", err)
	}
	insertVisit("v3", 4, tsBase+3000)
	insertVisit("v4", 10, tsBase+4000)
	insertVisit("v5", -2, tsBase+5000)

	// Trigger a concurrent rollup right before rail_hourly_stats is queried.
	// Because getRailLineStats holds a deferred read transaction snapshot, it
	// must see the pre-rollup state consistently (5 visits, not 8).
	var triggered atomic.Bool
	var aggErr error
	h.queryHook = func(q string) {
		if strings.Contains(q, "FROM rail_hourly_stats") && triggered.CompareAndSwap(false, true) {
			_, aggErr = h.aggregateRailHistory()
		}
	}
	defer func() { h.queryHook = nil }()

	got, err := h.getRailLineStats("renfe_rodalies", "R1", 24)
	if err != nil || got == nil {
		t.Fatalf("getRailLineStats: got=%v err=%v", got, err)
	}
	if !triggered.Load() {
		t.Fatal("queryHook did not fire before rail_hourly_stats")
	}
	if aggErr != nil {
		t.Fatalf("concurrent aggregateRailHistory failed: %v", aggErr)
	}
	if got.Get("totalVisits") != 5.0 {
		t.Fatalf("totalVisits = %v, want 5 (snapshot isolation broken: %s)", got.Get("totalVisits"), toJSON(got))
	}
}

func TestGetRailLineStatsExplainQueryPlan(t *testing.T) {
	h := newOperatorTestDB(t)
	now := float64(nowMs())
	cutoff := now - 24*3600000
	cutoffHour, hourEnd := railHourCutoff(cutoff)

	// Seed folded visits + 1 unfolded tail visit so all 3 queries execute.
	if err := h.withTx(func() error {
		for i := 0; i < 40; i++ {
			ts := now - float64(i+1)*1800000
			if err := h.recordStopVisitLocked(O(
				"vehicleId", fmt.Sprintf("v-%d", i), "lineCode", "R1", "stopName", "Sants",
				"firstTs", ts, "lastTs", ts, "delayMins", float64(i%10),
				"agencyId", "renfe_rodalies", "mode", "rail",
			)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if _, err := h.aggregateRailHistory(); err != nil {
		t.Fatalf("aggregateRailHistory: %v", err)
	}
	if err := h.withTx(func() error {
		return h.recordStopVisitLocked(O(
			"vehicleId", "tail-1", "lineCode", "R1", "stopName", "Sants",
			"firstTs", now-1000, "lastTs", now-1000, "delayMins", 6.0,
			"agencyId", "renfe_rodalies", "mode", "rail",
		))
	}); err != nil {
		t.Fatalf("seed tail: %v", err)
	}

	var hourlyQueries, stopVisitsQueries []string
	h.onQuery = func(q string) {
		switch {
		case strings.Contains(q, "FROM rail_hourly_stats"):
			hourlyQueries = append(hourlyQueries, q)
		case strings.Contains(q, "FROM stop_visits"):
			stopVisitsQueries = append(stopVisitsQueries, q)
		}
	}
	st, err := h.getRailLineStats("renfe_rodalies", "R1", 24)
	h.onQuery = nil
	if err != nil || st == nil {
		t.Fatalf("getRailLineStats: st=%v err=%v", st, err)
	}
	if len(hourlyQueries) != 1 {
		t.Fatalf("rail_hourly_stats queries = %d, want 1", len(hourlyQueries))
	}

	// Verify rail_hourly_stats uses PRIMARY KEY index.
	hourlyPlan, err := h.all("EXPLAIN QUERY PLAN "+hourlyQueries[0], "renfe_rodalies", "R1", cutoffHour)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN rail_hourly_stats: %v", err)
	}
	var hourlyDetails []string
	for _, pr := range hourlyPlan {
		d := jsString(pr.Get("detail"))
		hourlyDetails = append(hourlyDetails, d)
		if strings.Contains(strings.ToUpper(d), "SCAN ") {
			t.Errorf("rail_hourly_stats performed full scan: %s", d)
		}
	}
	joinedHourly := strings.ToUpper(strings.Join(hourlyDetails, " | "))
	if !strings.Contains(joinedHourly, "SEARCH RAIL_HOURLY_STATS USING") || !strings.Contains(joinedHourly, "AUTOINDEX") && !strings.Contains(joinedHourly, "PRIMARY KEY") {
		t.Errorf("rail_hourly_stats plan did not use primary key search: %s", joinedHourly)
	}

	// Verify stop_visits queries are strictly partial cutoff hour and unfolded tail.
	lastID, _ := h.railRollupLastID()
	var sawPartial, sawTail bool
	for _, q := range stopVisitsQueries {
		if strings.Contains(q, "MAX(id)") {
			continue
		}
		var planRows []*Obj
		switch {
		case strings.Contains(q, "last_ts < ?") && strings.Contains(q, "id <= ?"):
			sawPartial = true
			planRows, err = h.all("EXPLAIN QUERY PLAN "+q, 5.0, 5.0, "renfe_rodalies", "R1", cutoff, hourEnd, lastID)
		case strings.Contains(q, "id > ?") && strings.Contains(q, "+agency_id = ?"):
			sawTail = true
			planRows, err = h.all("EXPLAIN QUERY PLAN "+q, 5.0, 5.0, lastID, "renfe_rodalies", "R1", cutoff)
		default:
			t.Fatalf("unexpected unbounded stop_visits query: %s", q)
		}
		if err != nil {
			t.Fatalf("EXPLAIN QUERY PLAN stop_visits: %v (%s)", err, q)
		}
		for _, pr := range planRows {
			d := strings.ToUpper(jsString(pr.Get("detail")))
			if strings.Contains(d, "SCAN ") || strings.Contains(d, "TEMP B-TREE") {
				t.Errorf("stop_visits query used scan or temp B-tree: %s (%s)", d, q)
			}
		}
	}
	if !sawPartial || !sawTail {
		t.Fatalf("expected both partial (%v) and tail (%v) stop_visits queries", sawPartial, sawTail)
	}
}

func TestHRailLineStatsCacheAndTTL(t *testing.T) {
	setTestRTCatalogOp(t, "renfe_rodalies", &rtCatalogOp{
		AgencyID: "renfe_rodalies",
		Mode:     "rail",
		Lines:    []rtRoute{{Code: "R1", Name: "R1"}},
		Profiles: map[string]*rtLineProfile{"R1": {Code: "R1"}},
	})

	var calls atomic.Int32
	var failNext atomic.Bool
	var visitsVal atomic.Int64
	visitsVal.Store(42)

	w := &World{}
	s := &Server{
		w:              w,
		railStatsCache: newJSMap(),
		historyQueryFn: func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
			if op != "getRailLineStats" {
				t.Errorf("unexpected op %q", op)
			}
			calls.Add(1)
			if failNext.Load() {
				return nil, errors.New("worker timeout")
			}
			return O("totalVisits", float64(visitsVal.Load()), "onTimePct", 88.5), nil
		},
	}

	// 16 sequential requests within 30s must trigger only 1 IPC call.
	for i := 0; i < 16; i++ {
		handled, res, payload := invokeRailLineHandler(t, s, "renfe_rodalies:R1", "stats", nil, nil)
		if !handled || res.status != 200 || payload["success"] != true {
			t.Fatalf("req %d: handled=%v status=%d payload=%#v", i, handled, res.status, payload)
		}
		st, ok := payload["stats"].(map[string]any)
		if !ok || st["totalVisits"] != 42.0 {
			t.Fatalf("req %d: stats=%#v", i, payload["stats"])
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("16 sequential requests triggered %d IPC calls, want 1", got)
	}

	// Age the cached entry beyond 30s TTL and confirm refresh on next request.
	w.mu.Lock()
	if v, ok := s.railStatsCache.Get("renfe_rodalies:R1"); ok {
		v.(*cachedData).timestamp = float64(nowMs()) - railStatsCacheTTLMs - 1000
	}
	w.mu.Unlock()
	visitsVal.Store(99)

	handled, res, payload := invokeRailLineHandler(t, s, "renfe_rodalies:R1", "stats", nil, nil)
	if !handled || res.status != 200 || payload["stats"].(map[string]any)["totalVisits"] != 99.0 {
		t.Fatalf("post-TTL refresh failed: handled=%v status=%d payload=%#v", handled, res.status, payload)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("post-TTL calls = %d, want 2", got)
	}

	// Failed worker queries must not be cached: expire entry, fail once, then recover.
	w.mu.Lock()
	s.railStatsCache = newJSMap()
	w.mu.Unlock()
	failNext.Store(true)
	handled, res, payload = invokeRailLineHandler(t, s, "renfe_rodalies:R1", "stats", nil, nil)
	if !handled || res.status != 200 || payload["success"] != true || payload["stats"] != nil {
		t.Fatalf("error fallback failed: handled=%v status=%d payload=%#v", handled, res.status, payload)
	}
	w.mu.Lock()
	cacheLenAfterErr := s.railStatsCache.Len()
	w.mu.Unlock()
	if cacheLenAfterErr != 0 {
		t.Fatalf("failed query was cached (len=%d)", cacheLenAfterErr)
	}

	failNext.Store(false)
	visitsVal.Store(105)
	handled, res, payload = invokeRailLineHandler(t, s, "renfe_rodalies:R1", "stats", nil, nil)
	if !handled || res.status != 200 || payload["stats"].(map[string]any)["totalVisits"] != 105.0 {
		t.Fatalf("recovery after error failed: handled=%v status=%d payload=%#v", handled, res.status, payload)
	}
	if got := calls.Load(); got != 4 {
		t.Fatalf("calls after error + recovery = %d, want 4", got)
	}

	// Bounded cache size: inserting > railStatsCacheMaxEntries evicts oldest.
	w.mu.Lock()
	s.railStatsCache = newJSMap()
	now := float64(nowMs())
	for i := 0; i < railStatsCacheMaxEntries+10; i++ {
		s.storeRailStatsCache(fmt.Sprintf("renfe_rodalies:L%d", i), O("totalVisits", float64(i)), now)
	}
	gotLen := s.railStatsCache.Len()
	_, hasEvicted := s.railStatsCache.Get("renfe_rodalies:L0")
	_, hasNewest := s.railStatsCache.Get(fmt.Sprintf("renfe_rodalies:L%d", railStatsCacheMaxEntries+9))
	w.mu.Unlock()
	if gotLen != railStatsCacheMaxEntries {
		t.Fatalf("railStatsCache len = %d, want %d", gotLen, railStatsCacheMaxEntries)
	}
	if hasEvicted || !hasNewest {
		t.Fatalf("LRU/FIFO eviction mismatch: hasEvicted=%v hasNewest=%v", hasEvicted, hasNewest)
	}
}

func TestHRailLineStatsBurst32Coalescing(t *testing.T) {
	setTestRTCatalogOp(t, "renfe_rodalies", &rtCatalogOp{
		AgencyID: "renfe_rodalies",
		Mode:     "rail",
		Lines:    []rtRoute{{Code: "R1", Name: "R1"}},
		Profiles: map[string]*rtLineProfile{"R1": {Code: "R1"}},
	})

	var calls atomic.Int32
	inFlight := make(chan struct{})
	release := make(chan struct{})

	w := &World{}
	s := &Server{
		w:              w,
		railStatsCache: newJSMap(),
		historyQueryFn: func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
			if calls.Add(1) == 1 {
				close(inFlight)
			}
			w.await(func() {
				<-release
			})
			return O("totalVisits", 1234.0, "onTimePct", 91.2), nil
		},
	}

	const burst = 32
	var wg sync.WaitGroup
	errs := make(chan error, burst)
	wg.Add(burst)
	for i := 0; i < burst; i++ {
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/api/line/renfe_rodalies:R1/stats", nil)
			q := &xreq{r: req, method: http.MethodGet, params: O("lineId", "renfe_rodalies:R1"), start: time.Now()}
			res := newXres(httptest.NewRecorder(), q)
			w.mu.Lock()
			handled := s.hRailLine(q, res, "stats")
			w.mu.Unlock()
			if !handled || res.status != 200 {
				errs <- fmt.Errorf("handled=%v status=%d", handled, res.status)
				return
			}
			var payload map[string]any
			if err := json.Unmarshal(res.body, &payload); err != nil {
				errs <- err
				return
			}
			st, ok := payload["stats"].(map[string]any)
			if !ok || st["totalVisits"] != 1234.0 {
				errs <- fmt.Errorf("unexpected stats: %#v", payload["stats"])
			}
		}()
	}

	// Wait until the first request enters historyQueryFn, give all peers time to
	// attach to the singleflight, then release the worker call.
	<-inFlight
	time.Sleep(25 * time.Millisecond)
	close(release)
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Errorf("burst goroutine error: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("32 simultaneous cold requests triggered %d worker calls, want 1", got)
	}
}

func seedRailLineStatsBenchDB(b *testing.B, totalVisits, tailVisits int) *HistoryDB {
	b.Helper()
	dbPath := filepath.Join(b.TempDir(), "bench.db")
	b.Setenv("DB_PATH", dbPath)
	h := newHistoryDB()
	if !h.ensureOpen() {
		b.Fatal("failed to open bench HistoryDB")
	}
	b.Cleanup(func() { h.close() })

	now := float64(nowMs())
	foldedCount := totalVisits - tailVisits
	stepMs := (23.5 * 3600000.0) / float64(totalVisits)

	insertBatch := func(start, end int) {
		if err := h.withTx(func() error {
			for i := start; i < end; i++ {
				ts := now - float64(totalVisits-i)*stepMs
				delay := float64((i % 25) - 3)
				if err := h.recordStopVisitLocked(O(
					"vehicleId", fmt.Sprintf("trip-%d", i%400),
					"lineCode", "R1",
					"stopName", fmt.Sprintf("Station_%02d", i%30),
					"firstTs", ts,
					"lastTs", ts,
					"delayMins", delay,
					"sampleCount", 1.0,
					"isRealTime", true,
					"source", "live",
					"agencyId", "renfe_rodalies",
					"mode", "rail",
					"measuredMethod", "gtfsrt_trip_update",
					"timesSource", "gtfsrt",
				)); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			b.Fatalf("seed batch [%d,%d): %v", start, end, err)
		}
	}

	insertBatch(0, foldedCount)
	if _, err := h.aggregateRailHistory(); err != nil {
		b.Fatalf("aggregateRailHistory: %v", err)
	}
	insertBatch(foldedCount, totalVisits)
	return h
}

func BenchmarkRailLineStatsSingle15k(b *testing.B) {
	h := seedRailLineStatsBenchDB(b, 15000, 150)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st, err := h.getRailLineStats("renfe_rodalies", "R1", 24)
		if err != nil || st == nil {
			b.Fatalf("getRailLineStats: st=%v err=%v", st, err)
		}
	}
}

func BenchmarkRailLineStatsBurst32(b *testing.B) {
	h := seedRailLineStatsBenchDB(b, 15000, 150)

	prev, hadPrev := rtCatalog.Load("renfe_rodalies")
	rtCatalog.Store("renfe_rodalies", &rtCatalogOp{
		AgencyID: "renfe_rodalies",
		Mode:     "rail",
		Lines:    []rtRoute{{Code: "R1", Name: "R1"}},
		Profiles: map[string]*rtLineProfile{"R1": {Code: "R1"}},
	})
	b.Cleanup(func() {
		if hadPrev {
			rtCatalog.Store("renfe_rodalies", prev)
		} else {
			rtCatalog.Delete("renfe_rodalies")
		}
	})

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		w := &World{}
		s := &Server{
			w:              w,
			railStatsCache: newJSMap(),
			historyQueryFn: func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
				o := args.(*Obj)
				var res any
				var err error
				w.await(func() {
					res, err = h.getRailLineStats(jsString(o.Get("agencyId")), jsString(o.Get("line")), jsNumber(o.Get("hours")))
				})
				return res, err
			},
		}
		var wg sync.WaitGroup
		startCh := make(chan struct{})
		wg.Add(32)
		for g := 0; g < 32; g++ {
			go func() {
				defer wg.Done()
				<-startCh
				req := httptest.NewRequest(http.MethodGet, "/api/line/renfe_rodalies:R1/stats", nil)
				q := &xreq{r: req, method: http.MethodGet, params: O("lineId", "renfe_rodalies:R1"), start: time.Now()}
				res := newXres(httptest.NewRecorder(), q)
				w.mu.Lock()
				s.hRailLine(q, res, "stats")
				w.mu.Unlock()
			}()
		}
		b.StartTimer()
		close(startCh)
		wg.Wait()
	}
}

func BenchmarkRailLineStatsCacheHit(b *testing.B) {
	prev, hadPrev := rtCatalog.Load("renfe_rodalies")
	rtCatalog.Store("renfe_rodalies", &rtCatalogOp{
		AgencyID: "renfe_rodalies",
		Mode:     "rail",
		Lines:    []rtRoute{{Code: "R1", Name: "R1"}},
		Profiles: map[string]*rtLineProfile{"R1": {Code: "R1"}},
	})
	b.Cleanup(func() {
		if hadPrev {
			rtCatalog.Store("renfe_rodalies", prev)
		} else {
			rtCatalog.Delete("renfe_rodalies")
		}
	})

	w := &World{}
	s := &Server{
		w:              w,
		railStatsCache: newJSMap(),
		historyQueryFn: func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
			return O("totalVisits", 15000.0, "avgDelayMins", 4.2, "maxDelayMins", 21.0, "latePct", 32.1, "earlyPct", 5.4, "onTimePct", 62.5, "onTimeMaxMins", 5.0, "source", "gtfsrt_trip_update"), nil
		},
	}
	// Prime the cache.
	req0 := httptest.NewRequest(http.MethodGet, "/api/line/renfe_rodalies:R1/stats", nil)
	q0 := &xreq{r: req0, method: http.MethodGet, params: O("lineId", "renfe_rodalies:R1"), start: time.Now()}
	w.mu.Lock()
	s.hRailLine(q0, newXres(httptest.NewRecorder(), q0), "stats")
	w.mu.Unlock()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/line/renfe_rodalies:R1/stats", nil)
		q := &xreq{r: req, method: http.MethodGet, params: O("lineId", "renfe_rodalies:R1"), start: time.Now()}
		res := newXres(httptest.NewRecorder(), q)
		w.mu.Lock()
		s.hRailLine(q, res, "stats")
		w.mu.Unlock()
	}
}
