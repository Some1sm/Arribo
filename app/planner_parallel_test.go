package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func ensurePlannerTestSchedules(t testing.TB) {
	t.Helper()
	loadTestSchedules(t)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func setupMinimalRouterWorld(t testing.TB) (*World, *TransitRouter) {
	t.Helper()
	ensurePlannerTestSchedules(t)
	w := newWorld("test-planner")
	trk := w.tracker
	// Build a minimal synthetic Mataró stop + route graph so tests never depend on external I/O.
	stops := []*Obj{
		O("id", "1001", "name", "Plaça Gran", "latitude", 41.5390, "longitude", 2.4440, "lat", 41.5390, "lon", 2.4440),
		O("id", "1002", "name", "Estació Rodalies", "latitude", 41.5335, "longitude", 2.4470, "lat", 41.5335, "lon", 2.4470),
		O("id", "1003", "name", "Hospital Mataró", "latitude", 41.5520, "longitude", 2.4310, "lat", 41.5520, "lon", 2.4310),
	}
	for _, s := range stops {
		trk.allStopsMap.Set(s.Str("id"), s)
	}
	trk.linesData = []*Obj{
		O("id", "1", "code", "L1", "color", "#e11d48"),
	}
	route := O(
		"name", "Circular",
		"stops", []any{stops[0], stops[1], stops[2]},
		"coords", []any{
			O("lat", 41.5390, "lon", 2.4440),
			O("lat", 41.5335, "lon", 2.4470),
			O("lat", 41.5520, "lon", 2.4310),
		},
	)
	trk.routesData = O("1", []any{route})
	trk.routesByID = map[string][]*Obj{"1": {route}}
	router := newTransitRouter(trk)
	return w, router
}

func resetWalkRouter(t testing.TB, baseURL string) {
	t.Helper()
	walkRouter.mu.Lock()
	origURL := walkRouter.url
	origKey := walkRouter.key
	origTimeout := walkRouter.timeout
	origCache := walkRouter.cache
	origOrder := walkRouter.order
	origPending := walkRouter.pending
	walkRouter.url = baseURL
	walkRouter.key = ""
	walkRouter.timeout = 2500 * time.Millisecond
	walkRouter.cache = map[string]*walkCacheEntry{}
	walkRouter.order = nil
	walkRouter.pending = map[string]*walkFlight{}
	walkRouter.mu.Unlock()
	t.Cleanup(func() {
		walkRouter.mu.Lock()
		walkRouter.url = origURL
		walkRouter.key = origKey
		walkRouter.timeout = origTimeout
		walkRouter.cache = origCache
		walkRouter.order = origOrder
		walkRouter.pending = origPending
		walkRouter.mu.Unlock()
	})
}

func TestHPlanParallelGeocoding(t *testing.T) { onAMonday(t, planParallelGeocoding) }

func planParallelGeocoding(t *testing.T) {
	w, router := setupMinimalRouterWorld(t)
	resetWalkRouter(t, "")

	// Clear streetGeocoder cache and mock Photon HTTP responses with 120ms delay.
	streetGeocoder.mu.Lock()
	origCache := streetGeocoder.cache
	origOrder := streetGeocoder.order
	streetGeocoder.cache = map[string]*geocodeEntry{}
	streetGeocoder.order = nil
	streetGeocoder.mu.Unlock()
	t.Cleanup(func() {
		streetGeocoder.mu.Lock()
		streetGeocoder.cache = origCache
		streetGeocoder.order = origOrder
		streetGeocoder.mu.Unlock()
	})

	const geocodeDelay = 120 * time.Millisecond
	var inFlight, maxInFlight, totalCalls atomic.Int32

	origClient := defaultHTTPClient
	defaultHTTPClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			totalCalls.Add(1)
			time.Sleep(geocodeDelay)
			inFlight.Add(-1)

			q := req.URL.Query().Get("q")
			lon, lat, name := 2.4441, 41.5391, "Carrer Origen"
			if q == "Carrer Desti Parallel" {
				lon, lat, name = 2.4311, 41.5521, "Carrer Desti"
			}
			body := fmt.Sprintf(`{"features":[{"geometry":{"coordinates":[%.5f,%.5f]},"properties":{"osm_id":123,"name":%q,"city":"Mataró"}}]}`, lon, lat, name)
			return &http.Response{
				StatusCode: 200,
				Header:     make(http.Header),
				Body:       io.NopCloser(bytes.NewBufferString(body)),
			}, nil
		}),
	}
	t.Cleanup(func() { defaultHTTPClient = origClient })

	s := &Server{
		w:        w,
		router:   router,
		registry: newTrackerRegistry(w.tracker),
		historyQueryFn: func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
			return O("itineraries", []any{}, "originFound", false, "destFound", false), nil
		},
	}

	start := time.Now()
	res := runHandlerReq(t, s, "GET", "/api/plan?from=Carrer+Origen+Parallel&to=Carrer+Desti+Parallel&departureDate=2026-06-15&departureTime=12:00", nil, s.hPlan)
	elapsed := time.Since(start)

	if res.status != 200 && res.status != 0 {
		t.Fatalf("unexpected HTTP status: %d", res.status)
	}
	if totalCalls.Load() != 2 {
		t.Fatalf("expected 2 geocoding calls, got %d", totalCalls.Load())
	}
	if maxInFlight.Load() < 2 {
		t.Fatalf("expected origin and destination geocoding to overlap concurrently, maxInFlight=%d", maxInFlight.Load())
	}
	if elapsed >= 2*geocodeDelay-20*time.Millisecond {
		t.Fatalf("expected parallel geocoding elapsed (%v) < sequential (%v)", elapsed, 2*geocodeDelay)
	}
}

func TestHPlanParallelRailAndBus(t *testing.T) { onAMonday(t, planParallelRailAndBus) }

func planParallelRailAndBus(t *testing.T) {
	w, router := setupMinimalRouterWorld(t)

	const stageDelay = 150 * time.Millisecond
	var walkInFlight, railInFlight, overlapCount atomic.Int32

	orsClient := defaultHTTPClient
	defaultHTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		walkInFlight.Add(1)
		if railInFlight.Load() > 0 {
			overlapCount.Add(1)
		}
		time.Sleep(stageDelay)
		if railInFlight.Load() > 0 {
			overlapCount.Add(1)
		}
		walkInFlight.Add(-1)

		var payload struct {
			Coordinates [][]float64 `json:"coordinates"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		c0, c1 := []float64{2.4440, 41.5390}, []float64{2.4445, 41.5392}
		if len(payload.Coordinates) >= 2 {
			c0, c1 = payload.Coordinates[0], payload.Coordinates[1]
		}
		body := fmt.Sprintf(`{"features":[{"properties":{"summary":{"distance":120,"duration":90}},"geometry":{"type":"LineString","coordinates":[[%.6f,%.6f],[%.6f,%.6f]]}}]}`, c0[0], c0[1], c1[0], c1[1])
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	t.Cleanup(func() { defaultHTTPClient = orsClient })
	resetWalkRouter(t, "https://ors.test")

	s := &Server{
		w:        w,
		router:   router,
		registry: newTrackerRegistry(w.tracker),
		historyQueryFn: func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
			if op != "planRail" {
				return nil, nil
			}
			w.await(func() {
				railInFlight.Add(1)
				if walkInFlight.Load() > 0 {
					overlapCount.Add(1)
				}
				time.Sleep(stageDelay)
				if walkInFlight.Load() > 0 {
					overlapCount.Add(1)
				}
				railInFlight.Add(-1)
			})
			railItin := O(
				"type", "direct",
				"mode", "rail",
				"transfersCount", 0.0,
				"id", "rail:R1:MAT:BCN",
				"arrivalAt", "2026-06-15T10:45:00.000Z",
				"walkingMinutes", 2.0,
				"walkingDistanceMeters", 150.0,
				"legs", []any{O("lineId", "R1")},
			)
			return O("itineraries", []any{railItin}, "originFound", true, "destFound", true), nil
		},
	}

	target := "/api/plan?from=Origen&to=Desti&fromLat=41.5392&fromLon=2.4442&toLat=41.5518&toLon=2.4312&departureDate=2026-06-15&departureTime=12:00"
	start := time.Now()
	res := runHandlerReq(t, s, "GET", target, nil, s.hPlan)
	elapsed := time.Since(start)

	if elapsed >= 2*stageDelay-30*time.Millisecond {
		t.Fatalf("expected parallel rail+bus latency (%v) near max(rail,bus) rather than sum (%v)", elapsed, 2*stageDelay)
	}
	if overlapCount.Load() == 0 {
		t.Fatalf("expected railPlanFor and planJourney to overlap in time")
	}

	var parsed map[string]any
	if err := json.Unmarshal(res.body, &parsed); err != nil {
		t.Fatalf("invalid JSON response: %v", err)
	}
	if ok, _ := parsed["success"].(bool); !ok {
		t.Fatalf("expected success=true, got %v", parsed)
	}
	itins, _ := parsed["itineraries"].([]any)
	foundRail := false
	for _, raw := range itins {
		if m, ok := raw.(map[string]any); ok && m["mode"] == "rail" {
			foundRail = true
		}
	}
	if !foundRail {
		t.Fatalf("expected merged rail itinerary in response, got %d itineraries", len(itins))
	}
}

func makeSyntheticCandidate(lineID, dir, fromStopID, toStopID string, walkFrom, walkTo []float64, rideMin float64) *Obj {
	fromStop := O("id", fromStopID, "name", "Stop "+fromStopID, "lat", walkTo[0], "lon", walkTo[1])
	toStop := O("id", toStopID, "name", "Stop "+toStopID, "lat", 41.5520, "lon", 2.4310)
	leg := O(
		"lineId", lineID,
		"lineCode", "L"+lineID,
		"direction", dir,
		"fromStop", fromStop,
		"toStop", toStop,
		"stopsCount", 3.0,
		"durationMinutes", rideMin,
		"durationMins", rideMin,
		"travelTimeMins", rideMin,
	)
	dist := jsRound(distM(walkFrom[0], walkFrom[1], walkTo[0], walkTo[1]))
	w1 := O(
		"from", walkFrom,
		"to", walkTo,
		"fromName", "Origen",
		"toName", "Stop "+fromStopID,
		"distanceMeters", dist,
		"walkingMinutes", walkMinutesFor(dist),
	)
	return O(
		"type", "direct",
		"transfersCount", 0.0,
		"stopsCount", 3.0,
		"stopCount", 3.0,
		"rideMinutes", rideMin,
		"totalDurationMinutes", rideMin+walkMinutesFor(dist),
		"totalDurationMins", rideMin+walkMinutesFor(dist),
		"originStop", fromStop,
		"destStop", toStop,
		"walkToFirstStop", w1,
		"walkFromLastStop", nil,
		"legs", []any{leg},
	)
}

func TestEvaluateJourneysConcurrentSIRIBoardPrefetch(t *testing.T) {
	onAMonday(t, concurrentSIRIBoardPrefetch)
}

func concurrentSIRIBoardPrefetch(t *testing.T) {
	ensurePlannerTestSchedules(t)
	w := newWorld("test-siri-prefetch")
	resetWalkRouter(t, "")
	trk := w.tracker

	// Register 4 stops in tracker so getStopDepartures treats them as known stops.
	for _, id := range []string{"1011", "1012", "1013", "1014"} {
		trk.allStopsMap.Set(id, O("id", id, "name", "Parada "+id, "latitude", 41.539, "longitude", 2.444))
	}

	const siriDelay = 80 * time.Millisecond
	var (
		mu          sync.Mutex
		callsByKey  = map[string]int{}
		inFlight    atomic.Int32
		maxInFlight atomic.Int32
	)
	futureISO := isoString(nowMs() + 5*60*1000)

	w.siri.rpc = func(op string, args *Obj) (any, error) {
		if op == "getMataroStopArrivals" {
			stopID := args.Str("stopId")
			lineRef := args.Str("lineRef")
			key := lineRef + "/" + stopID

			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			mu.Lock()
			callsByKey[key]++
			mu.Unlock()

			time.Sleep(siriDelay)
			inFlight.Add(-1)

			return []any{
				O(
					"lineId", lineRef,
					"direction", "0",
					"expectedIso", futureISO,
					"aimedIso", futureISO,
					"departureTime", madridTime(nowMs()+5*60*1000).Format("15:04"),
					"minutesAway", 5.0,
					"isRealTime", true,
				),
			}, nil
		}
		return []any{}, nil
	}

	// 6 candidates across 4 unique boardKeys (1/0/1011 repeated 3 times).
	walkA := []float64{41.5390, 2.4440}
	walkB := []float64{41.5395, 2.4445}
	candidates := []*Obj{
		makeSyntheticCandidate("1", "0", "1011", "1099", walkA, walkB, 10),
		makeSyntheticCandidate("1", "0", "1011", "1098", walkA, walkB, 11),
		makeSyntheticCandidate("1", "0", "1011", "1097", walkA, walkB, 12),
		makeSyntheticCandidate("2", "0", "1012", "1099", walkA, walkB, 10),
		makeSyntheticCandidate("3", "0", "1013", "1099", walkA, walkB, 10),
		makeSyntheticCandidate("4", "0", "1014", "1099", walkA, walkB, 10),
	}

	w.mu.Lock()
	start := time.Now()
	got, err := evaluateJourneys(w, candidates, trk, planOptions{preference: "fastest"})
	elapsed := time.Since(start)
	w.mu.Unlock()

	if err != nil {
		t.Fatalf("evaluateJourneys failed: %v", err)
	}
	if len(got) == 0 {
		t.Fatalf("expected feasible itineraries, got 0")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(callsByKey) != 4 {
		t.Fatalf("expected 4 unique boardKey SIRI fetches, got %d (%v)", len(callsByKey), callsByKey)
	}
	for k, n := range callsByKey {
		if n != 1 {
			t.Errorf("expected boardKey %s to be fetched once, got %d", k, n)
		}
	}
	if maxInFlight.Load() < 2 {
		t.Fatalf("expected concurrent SIRI board prefetch, maxInFlight=%d", maxInFlight.Load())
	}
	// 4 serial calls would take >= 320ms; concurrent should be close to 80ms.
	if elapsed >= 3*siriDelay {
		t.Fatalf("expected concurrent SIRI prefetch elapsed (%v) << serial (%v)", elapsed, 4*siriDelay)
	}
}

func TestEvaluateJourneysDeferredWalkRoutingAndMaxWalk(t *testing.T) {
	ensurePlannerTestSchedules(t)
	w := newWorld("test-deferred-walk")
	trk := w.tracker

	// Populate live SIRI boards in cache/mock so all 12 lines have deterministic departures.
	for i := 1; i <= 12; i++ {
		id := fmt.Sprintf("20%02d", i)
		trk.allStopsMap.Set(id, O("id", id, "name", "Stop "+id, "latitude", 41.539, "longitude", 2.444))
	}
	baseMs := nowMs()
	w.siri.rpc = func(op string, args *Obj) (any, error) {
		if op == "getMataroStopArrivals" {
			lineRef := args.Str("lineRef")
			// Earlier lines depart sooner so L1..L8 rank ahead of L9..L12.
			var lineNum int
			_, _ = fmt.Sscanf(lineRef, "%d", &lineNum)
			if lineNum == 2 {
				// L2 has a +5m bus (catchable with 3m straight-line walk + 1m buffer)
				// and a +12m bus (needed once ORS returns a 6m street walk + 1m buffer).
				dEarly := baseMs + 5*60*1000
				dLate := baseMs + 12*60*1000
				return []any{
					O("lineId", lineRef, "direction", "0", "expectedIso", isoString(dEarly), "aimedIso", isoString(dEarly),
						"departureTime", madridTime(dEarly).Format("15:04"), "minutesAway", 5.0, "isRealTime", true),
					O("lineId", lineRef, "direction", "0", "expectedIso", isoString(dLate), "aimedIso", isoString(dLate),
						"departureTime", madridTime(dLate).Format("15:04"), "minutesAway", 12.0, "isRealTime", true),
				}, nil
			}
			d1 := baseMs + int64(10+lineNum*2)*60*1000
			return []any{
				O("lineId", lineRef, "direction", "0", "expectedIso", isoString(d1), "aimedIso", isoString(d1),
					"departureTime", madridTime(d1).Format("15:04"), "minutesAway", float64(10+lineNum*2), "isRealTime", true),
			}, nil
		}
		return []any{}, nil
	}

	const orsDelay = 60 * time.Millisecond
	var (
		mu          sync.Mutex
		routedLats  []float64
		inFlight    atomic.Int32
		maxInFlight atomic.Int32
		totalCalls  atomic.Int32
	)

	orsServer := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		totalCalls.Add(1)

		var payload struct {
			Coordinates [][]float64 `json:"coordinates"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		fromLat := payload.Coordinates[0][1]
		fromLon := payload.Coordinates[0][0]
		toLat := payload.Coordinates[1][1]
		toLon := payload.Coordinates[1][0]

		mu.Lock()
		routedLats = append(routedLats, fromLat)
		mu.Unlock()

		time.Sleep(orsDelay)
		inFlight.Add(-1)

		// Candidate 1 (fromLat ~ 41.5301): street route detours to 2500m (> maxWalk 2000m).
		// Candidate 2 (fromLat ~ 41.5302): street route is 480m, 360s (6 min) with 3-point polyline.
		// Other shortlisted candidates: street route is 300m, 240s (4 min).
		distMeters := 300.0
		durSec := 240.0
		if fromLat > 41.53005 && fromLat < 41.53015 {
			distMeters = 2500.0
			durSec = 1800.0
		} else if fromLat > 41.53015 && fromLat < 41.53025 {
			distMeters = 480.0
			durSec = 360.0
		}
		midLon := (fromLon + toLon) / 2
		midLat := (fromLat+toLat)/2 + 0.0005
		rw.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(rw, `{"features":[{"properties":{"summary":{"distance":%.1f,"duration":%.1f}},"geometry":{"type":"LineString","coordinates":[[%.6f,%.6f],[%.6f,%.6f],[%.6f,%.6f]]}}]}`,
			distMeters, durSec, fromLon, fromLat, midLon, midLat, toLon, toLat)
	}))
	t.Cleanup(orsServer.Close)
	resetWalkRouter(t, orsServer.URL)

	// Build 12 distinct-signature candidates (L1..L12), each with a distinct origin lat 41.5301..41.5312.
	candidates := make([]*Obj, 0, 12)
	for i := 1; i <= 12; i++ {
		fromPt := []float64{41.5300 + float64(i)*0.0001, 2.4440}
		toPt := []float64{41.5320 + float64(i)*0.0001, 2.4440} // ~222m straight-line
		candidates = append(candidates, makeSyntheticCandidate(
			itoa(i), "0", fmt.Sprintf("20%02d", i), "2099", fromPt, toPt, 10,
		))
	}

	w.mu.Lock()
	got, err := evaluateJourneys(w, candidates, trk, planOptions{
		preference:     "fastest",
		walkingSpeed:   80.0,
		maxWalkingDist: 2000.0,
	})
	w.mu.Unlock()

	if err != nil {
		t.Fatalf("evaluateJourneys failed: %v", err)
	}
	// Only top-8 shortlist should have been sent to ORS (not all 12).
	if calls := totalCalls.Load(); calls != plannerShortlistLimit {
		t.Fatalf("expected ORS calls only for top-%d shortlist, got %d", plannerShortlistLimit, calls)
	}
	if peak := maxInFlight.Load(); peak < 2 || peak > plannerWalkConcurrency {
		t.Fatalf("expected ORS concurrency in [2, %d], got %d", plannerWalkConcurrency, peak)
	}
	// Verify discarded candidates (9..12, lat >= 41.53085) were never sent to ORS.
	mu.Lock()
	for _, lat := range routedLats {
		if lat >= 41.53085 {
			t.Errorf("discarded candidate with lat=%.5f was unexpectedly routed via ORS", lat)
		}
	}
	mu.Unlock()

	if len(got) != 4 {
		t.Fatalf("expected 4 final itineraries, got %d", len(got))
	}
	// Candidate 1 (L1) had routed walk 2500m > maxWalk 2000m and must be excluded.
	foundL2 := false
	wantL2Board := isoString(baseMs + 12*60*1000)
	for _, it := range got {
		leg0 := it.Arr("legs")[0].(*Obj)
		lineID := leg0.Str("lineId")
		if lineID == "1" {
			t.Errorf("candidate L1 exceeded maxWalk after ORS routing (2500m > 2000m) and should have been filtered out")
		}
		if it.Num("walkingDistanceMeters") > 2000 {
			t.Errorf("returned itinerary line %s exceeds maxWalk: %.0fm", lineID, it.Num("walkingDistanceMeters"))
		}
		if lineID == "2" {
			foundL2 = true
			if it.Num("walkingDistanceMeters") != 480 {
				t.Errorf("expected L2 routed walkingDistanceMeters=480, got %.0f", it.Num("walkingDistanceMeters"))
			}
			if it.Num("walkingMinutes") != 6 {
				t.Errorf("expected L2 routed walkingMinutes=6, got %.0f", it.Num("walkingMinutes"))
			}
			if leg0.Str("boardAt") != wantL2Board {
				t.Errorf("expected L2 boardAt to be recomputed to %s after 6m street walk, got %s", wantL2Board, leg0.Str("boardAt"))
			}
			w1 := objField(it, "walkToFirstStop")
			if w1 == nil || w1.Str("source") != "openrouteservice" || len(w1.Arr("polyline")) != 3 {
				t.Errorf("expected L2 walkToFirstStop to carry routed ORS polyline and source, got %v", w1)
			}
		}
	}
	if !foundL2 {
		t.Errorf("expected candidate L2 to be in final itineraries")
	}
}

func BenchmarkEvaluateJourneysParallelDeferredWalk(b *testing.B) {
	ensurePlannerTestSchedules(b)
	w := newWorld("bench-planner")
	trk := w.tracker
	for i := 1; i <= 12; i++ {
		id := fmt.Sprintf("30%02d", i)
		trk.allStopsMap.Set(id, O("id", id, "name", "Stop "+id, "latitude", 41.539, "longitude", 2.444))
	}
	baseMs := nowMs()
	w.siri.rpc = func(op string, args *Obj) (any, error) {
		if op == "getMataroStopArrivals" {
			lineRef := args.Str("lineRef")
			var lineNum int
			_, _ = fmt.Sscanf(lineRef, "%d", &lineNum)
			d1 := baseMs + int64(10+lineNum)*60*1000
			return []any{
				O("lineId", lineRef, "direction", "0", "expectedIso", isoString(d1), "aimedIso", isoString(d1),
					"departureTime", madridTime(d1).Format("15:04"), "minutesAway", float64(10+lineNum), "isRealTime", true),
			}, nil
		}
		return []any{}, nil
	}

	var totalORSCalls atomic.Int64
	orsServer := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		totalORSCalls.Add(1)
		time.Sleep(20 * time.Millisecond)
		var payload struct {
			Coordinates [][]float64 `json:"coordinates"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		c0, c1 := payload.Coordinates[0], payload.Coordinates[1]
		rw.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(rw, `{"features":[{"properties":{"summary":{"distance":260,"duration":210}},"geometry":{"type":"LineString","coordinates":[[%.6f,%.6f],[%.6f,%.6f]]}}]}`, c0[0], c0[1], c1[0], c1[1])
	}))
	b.Cleanup(orsServer.Close)
	resetWalkRouter(b, orsServer.URL)

	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		// Clear walkRouter cache each iteration to measure uncached routing batch.
		walkRouter.mu.Lock()
		walkRouter.cache = map[string]*walkCacheEntry{}
		walkRouter.order = nil
		walkRouter.mu.Unlock()

		candidates := make([]*Obj, 0, 12)
		for i := 1; i <= 12; i++ {
			fromPt := []float64{41.5300 + float64(i)*0.0001, 2.4440}
			toPt := []float64{41.5320 + float64(i)*0.0001, 2.4440}
			candidates = append(candidates, makeSyntheticCandidate(
				itoa(i), "0", fmt.Sprintf("30%02d", i), "3099", fromPt, toPt, 10,
			))
		}
		w.mu.Lock()
		_, err := evaluateJourneys(w, candidates, trk, planOptions{
			preference:     "fastest",
			walkingSpeed:   80.0,
			maxWalkingDist: 2000.0,
		})
		w.mu.Unlock()
		if err != nil {
			b.Fatalf("evaluateJourneys failed: %v", err)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(totalORSCalls.Load())/float64(b.N), "ors_calls/op")
}

func TestHPlanReportsAccurateOriginOrDestNotFound(t *testing.T) {
	w, router := setupMinimalRouterWorld(t)

	cases := []struct {
		name        string
		originFound bool
		destFound   bool
		wantErr     string
		wantOK      bool
	}{
		{
			name:        "origin_missing_dest_found",
			originFound: false,
			destFound:   true,
			wantErr:     "No hem trobat cap parada de connexió a prop de l'origen.",
			wantOK:      false,
		},
		{
			name:        "origin_found_dest_missing",
			originFound: true,
			destFound:   false,
			wantErr:     "No hem trobat cap parada de connexió a prop de la destinació.",
			wantOK:      false,
		},
		{
			name:        "both_found_empty_itins",
			originFound: true,
			destFound:   true,
			wantOK:      true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{
				w:        w,
				router:   router,
				registry: newTrackerRegistry(w.tracker),
				historyQueryFn: func(ctx context.Context, op string, args any, timeoutMs float64) (any, error) {
					return O("itineraries", []any{}, "originFound", tc.originFound, "destFound", tc.destFound), nil
				},
			}
			// Both points far outside Mataró so bridgeMataroRail does not fire.
			target := "/api/plan?from=OriginPlace&to=DestPlace&fromLat=41.98&fromLon=2.82&toLat=41.12&toLon=1.24&departureDate=2026-06-15&departureTime=12:00"
			res := runHandlerReq(t, s, "GET", target, nil, s.hPlan)
			var parsed map[string]any
			if err := json.Unmarshal(res.body, &parsed); err != nil {
				t.Fatalf("invalid JSON: %v (%s)", err, string(res.body))
			}
			if ok, _ := parsed["success"].(bool); ok != tc.wantOK {
				t.Fatalf("success=%v, want %v (body=%s)", ok, tc.wantOK, string(res.body))
			}
			if !tc.wantOK {
				if gotErr, _ := parsed["error"].(string); gotErr != tc.wantErr {
					t.Fatalf("error=%q, want %q", gotErr, tc.wantErr)
				}
			}
		})
	}
}
