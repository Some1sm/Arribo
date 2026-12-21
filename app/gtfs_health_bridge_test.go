package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDataHealthReleasesWorldLockDuringGtfsFeedHealthQuery(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})

	s := newNetworkVehiclesTestServer(t, func(_ context.Context, op string, args *Obj) (any, error) {
		return []any{}, nil
	})
	s.historyQueryFn = func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
		if op != "getGtfsFeedHealth" {
			return nil, errors.New("unexpected op: " + op)
		}
		var res any
		var err error
		s.w.await(func() {
			close(started)
			select {
			case <-release:
				res = []any{
					O(
						"agencyId", "fgc",
						"name", "FGC",
						"tier", "rail",
						"feedVersion", "v1",
						"importedAt", "2026-12-20T00:00:00Z",
						"feedEndDate", "2027-06-30",
						"calendarEndDate", "2027-06-30",
						"calendarDatesEndDate", nil,
						"effectiveEndDate", "2027-06-30",
						"daysRemaining", 192.0,
						"status", "ok",
					),
				}
			case <-ctx.Done():
				err = ctx.Err()
			}
		})
		return res, err
	}

	healthDone := make(chan *http.Response, 1)
	go func() {
		rec := serveReq(s, http.MethodGet, "/api/data-health", nil)
		healthDone <- rec.Result()
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for getGtfsFeedHealth to start")
	}

	// While /api/data-health is waiting on getGtfsFeedHealth, a concurrent
	// request requiring s.w.mu (/api/lines) must complete without blocking.
	linesDone := make(chan int, 1)
	go func() {
		rec := serveReq(s, http.MethodGet, "/api/lines", nil)
		linesDone <- rec.Code
	}()

	select {
	case code := <-linesDone:
		if code != http.StatusOK {
			t.Fatalf("concurrent GET /api/lines status = %d, want 200", code)
		}
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("concurrent GET /api/lines blocked while getGtfsFeedHealth was in flight; s.w.mu was not released")
	}

	// Unblock /api/data-health and verify it succeeds with Cache-Control: no-store.
	close(release)
	select {
	case resp := <-healthDone:
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/data-health status = %d, want 200", resp.StatusCode)
		}
		if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("GET /api/data-health Cache-Control = %q, want no-store", cc)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for /api/data-health to finish")
	}
}

func TestWorkerExecuteDbOperationGetGtfsFeedHealth(t *testing.T) {
	if !isReadOnlyDbOp("getGtfsFeedHealth") {
		t.Fatal("isReadOnlyDbOp(\"getGtfsFeedHealth\") = false, want true")
	}

	tmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", tmpDir)
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	fgcFeed := baseValidFeed()
	fgcFeed["calendar.txt"] = "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
		"S1,1,1,1,1,1,1,1,20260101,20270630\n"
	fgcFeed["feed_info.txt"] = "feed_publisher_name,feed_publisher_url,feed_lang,feed_start_date,feed_end_date,feed_version\n" +
		"FGC,http://example.com,ca,20260101,20270630,fgc-2026\n"
	importTestTimetableInDir(t, tmpDir, "fgc", fgcFeed)

	gironaFeed := baseValidFeed()
	gironaFeed["calendar.txt"] = "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
		"S1,0,0,0,0,0,0,0,20260101,20991231\n"
	gironaFeed["calendar_dates.txt"] = "service_id,date,exception_type\nS1,20261231,1\n"
	importTestTimetableInDir(t, tmpDir, gironaAgencyID, gironaFeed)

	k := &Worker{
		w:      newWorld("worker-gtfs-health-test"),
		railTT: &railTimetables{},
	}
	t.Cleanup(func() { k.railTT.close() })

	refNow := time.Date(2026, 12, 20, 12, 0, 0, 0, madrid)
	want := gtfsFeedHealthListFrom(context.Background(), &sharedRailTT, refNow)

	k.w.mu.Lock()
	gotRaw, err := k.executeDbOperation(context.Background(), "getGtfsFeedHealth", O("nowMs", float64(refNow.UnixMilli())))
	k.w.mu.Unlock()
	if err != nil {
		t.Fatalf("executeDbOperation(getGtfsFeedHealth) err = %v", err)
	}
	got, ok := gotRaw.([]any)
	if !ok {
		t.Fatalf("executeDbOperation(getGtfsFeedHealth) type = %T, want []any", gotRaw)
	}
	if len(got) != len(want) || len(got) != 2 {
		t.Fatalf("len(got) = %d, want %d (2)", len(got), len(want))
	}

	wantKeys := []string{
		"agencyId", "name", "tier", "feedVersion", "importedAt",
		"feedEndDate", "calendarEndDate", "calendarDatesEndDate",
		"effectiveEndDate", "daysRemaining", "status",
	}
	for i := range want {
		goObj, ok := got[i].(*Obj)
		if !ok {
			t.Fatalf("got[%d] type = %T, want *Obj", i, got[i])
		}
		if !reflect.DeepEqual(goObj.Keys(), wantKeys) {
			t.Fatalf("got[%d] key order = %v, want %v", i, goObj.Keys(), wantKeys)
		}
		if string(toJSON(got[i])) != string(toJSON(want[i])) {
			t.Fatalf("got[%d] JSON = %s, want %s", i, string(toJSON(got[i])), string(toJSON(want[i])))
		}
	}

	// Canceled context must abort cleanly and return context.Canceled.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	k.w.mu.Lock()
	_, cancelErr := k.executeDbOperation(canceledCtx, "getGtfsFeedHealth", O("nowMs", float64(refNow.UnixMilli())))
	k.w.mu.Unlock()
	if !errors.Is(cancelErr, context.Canceled) {
		t.Fatalf("canceled executeDbOperation err = %v, want context.Canceled", cancelErr)
	}
}

func TestDataHealthGtfsCacheSingleflightAndDegradation(t *testing.T) {
	t.Run("TTL cache hit and stale fallback on worker error", func(t *testing.T) {
		var calls atomic.Int32
		var failNext atomic.Bool

		s := newNetworkVehiclesTestServer(t, func(_ context.Context, op string, args *Obj) (any, error) {
			return []any{}, nil
		})
		s.historyQueryFn = func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
			if op != "getGtfsFeedHealth" {
				return nil, errors.New("unexpected op: " + op)
			}
			calls.Add(1)
			if failNext.Load() {
				return nil, errors.New("Worker not running")
			}
			return []any{
				O("agencyId", "fgc", "name", "FGC", "tier", "rail", "effectiveEndDate", "2027-06-30", "daysRemaining", 100.0, "status", "ok"),
			}, nil
		}

		// 1st call: cold miss -> queries bridge.
		rec1 := serveReq(s, http.MethodGet, "/api/data-health", nil)
		if rec1.Code != http.StatusOK {
			t.Fatalf("1st /api/data-health status = %d, want 200", rec1.Code)
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("bridge calls after 1st request = %d, want 1", got)
		}

		// 2nd call within TTL: cache hit -> no second bridge query.
		rec2 := serveReq(s, http.MethodGet, "/api/data-health", nil)
		if rec2.Code != http.StatusOK {
			t.Fatalf("2nd /api/data-health status = %d, want 200", rec2.Code)
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("bridge calls after 2nd request within TTL = %d, want 1", got)
		}

		// Expire cache and simulate worker error -> returns HTTP 200 with stale cached snapshot.
		s.w.mu.Lock()
		s.gtfsHealthCache.fetchedAt = time.Now().Add(-2 * gtfsHealthCacheTTL)
		s.w.mu.Unlock()
		failNext.Store(true)

		rec3 := serveReq(s, http.MethodGet, "/api/data-health", nil)
		if rec3.Code != http.StatusOK {
			t.Fatalf("3rd /api/data-health (worker error) status = %d, want 200", rec3.Code)
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("bridge calls after expired miss = %d, want 2", got)
		}
		var body struct {
			Success   bool `json:"success"`
			GtfsFeeds []struct {
				AgencyID string `json:"agencyId"`
			} `json:"gtfsFeeds"`
		}
		if err := json.Unmarshal(rec3.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal 3rd response: %v", err)
		}
		if !body.Success || len(body.GtfsFeeds) != 1 || body.GtfsFeeds[0].AgencyID != "fgc" {
			t.Fatalf("stale fallback payload = %+v, want 1 cached fgc entry", body)
		}
	})

	t.Run("cold worker error returns HTTP 200 with empty gtfsFeeds array", func(t *testing.T) {
		s := newNetworkVehiclesTestServer(t, func(_ context.Context, op string, args *Obj) (any, error) {
			return []any{}, nil
		})
		s.historyQueryFn = func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
			return nil, errors.New("Worker not running")
		}

		rec := serveReq(s, http.MethodGet, "/api/data-health", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("cold error /api/data-health status = %d, want 200", rec.Code)
		}
		var body struct {
			Success   bool            `json:"success"`
			GtfsFeeds json.RawMessage `json:"gtfsFeeds"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal cold error response: %v", err)
		}
		if !body.Success || string(body.GtfsFeeds) != "[]" {
			t.Fatalf("cold error payload success=%v gtfsFeeds=%s, want true and []", body.Success, string(body.GtfsFeeds))
		}
	})

	t.Run("concurrent cold misses coalesce via singleflight", func(t *testing.T) {
		var calls atomic.Int32
		var startOnce sync.Once
		started := make(chan struct{})
		release := make(chan struct{})

		s := newNetworkVehiclesTestServer(t, func(_ context.Context, op string, args *Obj) (any, error) {
			return []any{}, nil
		})
		s.historyQueryFn = func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
			calls.Add(1)
			var res any
			s.w.await(func() {
				startOnce.Do(func() { close(started) })
				<-release
				res = []any{O("agencyId", "fgc", "status", "ok")}
			})
			return res, nil
		}

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			rec := serveReq(s, http.MethodGet, "/api/data-health", nil)
			if rec.Code != http.StatusOK {
				t.Errorf("req1 status = %d, want 200", rec.Code)
			}
		}()

		<-started
		go func() {
			defer wg.Done()
			rec := serveReq(s, http.MethodGet, "/api/data-health", nil)
			if rec.Code != http.StatusOK {
				t.Errorf("req2 status = %d, want 200", rec.Code)
			}
		}()

		// Wait until req2 has joined req1's in-flight singleflight query (under
		// -race, req2's 8 getLineDetails calls can exceed a fixed 30ms sleep).
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			joined := false
			s.w.mu.Lock()
			for _, f := range s.queryFlights {
				if f.waiters >= 2 {
					joined = true
					break
				}
			}
			s.w.mu.Unlock()
			if joined {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		close(release)
		wg.Wait()

		if got := calls.Load(); got != 1 {
			t.Fatalf("concurrent cold misses triggered %d bridge calls, want 1", got)
		}
	})

	t.Run("Madrid midnight rollover invalidates cache even within 60s TTL", func(t *testing.T) {
		var calls atomic.Int32
		s := newNetworkVehiclesTestServer(t, nil)
		s.historyQueryFn = func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
			n := calls.Add(1)
			return []any{O("agencyId", "fgc", "daysRemaining", float64(10-n), "status", "ok")}, nil
		}

		beforeMidnight := time.Date(2026, 12, 20, 23, 59, 50, 0, madrid)
		afterMidnight := time.Date(2026, 12, 21, 0, 0, 10, 0, madrid) // only 20s later, but new Madrid day

		s.w.mu.Lock()
		first := s.getGtfsFeedHealth(context.Background(), beforeMidnight)
		second := s.getGtfsFeedHealth(context.Background(), afterMidnight)
		s.w.mu.Unlock()

		if calls.Load() != 2 {
			t.Fatalf("bridge calls across Madrid midnight = %d, want 2", calls.Load())
		}
		if first[0].(*Obj).Num("daysRemaining") == second[0].(*Obj).Num("daysRemaining") {
			t.Fatalf("expected refreshed payload after midnight rollover, got identical %v", second[0])
		}
	})
}
