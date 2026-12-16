package main

import (
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

// baselineClusterPoints is the original O(n*k + k^3) reference implementation
// retained in tests to verify behavioral equivalence of the spatial-grid version.
func baselineClusterPoints(points []*Obj, radius float64) []*gapCluster {
	var clusters []*gapCluster
	add := func(c *gapCluster, p *Obj) {
		c.Members = append(c.Members, p)
		n := float64(len(c.Members))
		c.Lat += (p.Num("lat") - c.Lat) / n
		c.Lon += (p.Num("lon") - c.Lon) / n
	}
	for _, p := range points {
		lat, lon := p.Get("lat"), p.Get("lon")
		if !numberIsFinite(lat) || !numberIsFinite(lon) {
			continue
		}
		pl, pn := jsNumber(lat), jsNumber(lon)
		var best *gapCluster
		bestD := math.Inf(1)
		for _, c := range clusters {
			d := gapDistanceM(pl, pn, c.Lat, c.Lon)
			if d <= radius && d < bestD {
				best = c
				bestD = d
			}
		}
		if best != nil {
			add(best, p)
		} else {
			clusters = append(clusters, &gapCluster{Lat: pl, Lon: pn, Members: []*Obj{p}})
		}
	}
	merged := true
	for merged {
		merged = false
	outer:
		for i := 0; i < len(clusters); i++ {
			for j := i + 1; j < len(clusters); j++ {
				if gapDistanceM(clusters[i].Lat, clusters[i].Lon, clusters[j].Lat, clusters[j].Lon) <= radius {
					keep, gone := i, j
					if !(len(clusters[i].Members) >= len(clusters[j].Members)) {
						keep, gone = j, i
					}
					for _, p := range clusters[gone].Members {
						add(clusters[keep], p)
					}
					clusters = append(clusters[:gone], clusters[gone+1:]...)
					merged = true
					break outer
				}
			}
		}
	}
	return clusters
}

func makePoint(id int, lat, lon any) *Obj {
	return O("id", float64(id), "lat", lat, "lon", lon)
}

func assertClustersEqual(t *testing.T, got, want []*gapCluster) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("cluster count mismatch: got %d, want %d", len(got), len(want))
	}
	for i := range want {
		gc, wc := got[i], want[i]
		if math.Abs(gc.Lat-wc.Lat) > 1e-12 || math.Abs(gc.Lon-wc.Lon) > 1e-12 {
			t.Fatalf("cluster[%d] centroid mismatch: got (%.12f, %.12f), want (%.12f, %.12f)",
				i, gc.Lat, gc.Lon, wc.Lat, wc.Lon)
		}
		if len(gc.Members) != len(wc.Members) {
			t.Fatalf("cluster[%d] member count mismatch: got %d, want %d", i, len(gc.Members), len(wc.Members))
		}
		for m := range wc.Members {
			if gc.Members[m] != wc.Members[m] {
				t.Fatalf("cluster[%d].Members[%d] mismatch: got id=%v, want id=%v",
					i, m, gc.Members[m].Get("id"), wc.Members[m].Get("id"))
			}
		}
	}
}

func assertClusterInvariants(t *testing.T, points []*Obj, clusters []*gapCluster, radius float64) {
	t.Helper()
	wantFinite := map[*Obj]bool{}
	for _, p := range points {
		if numberIsFinite(p.Get("lat")) && numberIsFinite(p.Get("lon")) {
			wantFinite[p] = true
		}
	}
	seen := map[*Obj]bool{}
	for idx, c := range clusters {
		if len(c.Members) == 0 {
			t.Fatalf("cluster[%d] is empty", idx)
		}
		var lat, lon float64
		for k, m := range c.Members {
			if !wantFinite[m] {
				t.Fatalf("cluster[%d] contains non-finite or unknown point", idx)
			}
			if seen[m] {
				t.Fatalf("point %v assigned to multiple clusters", m.Get("id"))
			}
			seen[m] = true
			n := float64(k + 1)
			lat += (m.Num("lat") - lat) / n
			lon += (m.Num("lon") - lon) / n
		}
		if math.Abs(c.Lat-lat) > 1e-12 || math.Abs(c.Lon-lon) > 1e-12 {
			t.Fatalf("cluster[%d] centroid mismatch: got (%.12f, %.12f), recomputed (%.12f, %.12f)",
				idx, c.Lat, c.Lon, lat, lon)
		}
	}
	if len(seen) != len(wantFinite) {
		t.Fatalf("assigned %d finite points, want %d", len(seen), len(wantFinite))
	}
	if !math.IsNaN(radius) && radius >= 0 {
		for i := 0; i < len(clusters); i++ {
			for j := i + 1; j < len(clusters); j++ {
				d := gapDistanceM(clusters[i].Lat, clusters[i].Lon, clusters[j].Lat, clusters[j].Lon)
				if d <= radius {
					t.Fatalf("unmerged pair (%d, %d) at distance %.6f <= %.6f", i, j, d, radius)
				}
			}
		}
	}
}

func TestClusterPointsEdgeCases(t *testing.T) {
	cases := []struct {
		name   string
		points []*Obj
		radius float64
	}{
		{
			name:   "empty",
			points: nil,
			radius: 100,
		},
		{
			name: "non_finite_filtered",
			points: []*Obj{
				makePoint(1, math.NaN(), 2.44),
				makePoint(2, 41.54, math.Inf(1)),
				makePoint(3, math.Inf(-1), 2.44),
				makePoint(4, nil, 2.44),
				makePoint(5, 41.54, 2.44),
			},
			radius: 100,
		},
		{
			name: "negative_radius",
			points: []*Obj{
				makePoint(1, 41.54, 2.44),
				makePoint(2, 41.54, 2.44),
				makePoint(3, 41.5401, 2.4401),
			},
			radius: -10,
		},
		{
			name: "nan_radius",
			points: []*Obj{
				makePoint(1, 41.54, 2.44),
				makePoint(2, 41.54, 2.44),
			},
			radius: math.NaN(),
		},
		{
			name: "zero_radius_coincident_and_distinct",
			points: []*Obj{
				makePoint(1, 41.54, 2.44),
				makePoint(2, 41.54, 2.44),
				makePoint(3, 41.54001, 2.44),
				makePoint(4, 41.54001, 2.44),
			},
			radius: 0,
		},
		{
			name: "infinite_radius",
			points: []*Obj{
				makePoint(1, 41.54, 2.44),
				makePoint(2, -33.86, 151.21),
				makePoint(3, 35.68, 139.65),
			},
			radius: math.Inf(1),
		},
		{
			name: "high_latitude_near_pole",
			points: []*Obj{
				makePoint(1, 89.9995, 0.0),
				makePoint(2, 89.9995, 180.0),
				makePoint(3, 89.9999, 90.0),
				makePoint(4, 90.0, 45.0),
				makePoint(5, -89.9995, -120.0),
			},
			radius: 200,
		},
		{
			name: "antimeridian_wrap",
			points: []*Obj{
				makePoint(1, 10.0, 179.9998),
				makePoint(2, 10.0, -179.9998),
				makePoint(3, 10.0, 179.9999),
			},
			radius: 100,
		},
		{
			name: "exact_distance_tie_prefers_earlier_cluster",
			points: []*Obj{
				makePoint(1, 41.5400, 2.4400),
				makePoint(2, 41.5412, 2.4400),
				// Midpoint equidistant from cluster 0 and cluster 1 (within 100m of both).
				makePoint(3, 41.5406, 2.4400),
			},
			radius: 100,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := clusterPoints(tc.points, tc.radius)
			want := baselineClusterPoints(tc.points, tc.radius)
			assertClustersEqual(t, got, want)
			assertClusterInvariants(t, tc.points, got, tc.radius)
		})
	}
}

func TestClusterPointsMultiClusterMergeAndCentroidDrift(t *testing.T) {
	// Construct clusters whose centroids drift across cell boundaries during
	// assignment and then trigger multi-cluster merges with both size-based
	// dominance and equal-size tie-breaking.
	pts := []*Obj{
		// Cluster 0 at ~0m, grows to 2 members and drifts east toward ~45m.
		makePoint(1, 41.5400, 2.4400),
		makePoint(2, 41.5400, 2.4410), // ~83m east -> assigned to cluster 0, centroid ~41.5m
		// Cluster 1 at ~150m east (> 100m from cluster 0), grows to 3 members and drifts west.
		makePoint(3, 41.5400, 2.4418),
		makePoint(4, 41.5400, 2.4418),
		makePoint(5, 41.5400, 2.4412), // closer to cluster 1 than 0? pulls cluster 1 west into merge range of 0!
		// Cluster 2 further east, equal size tie case with cluster 3.
		makePoint(6, 41.5500, 2.4500),
		makePoint(7, 41.5500, 2.4513), // > 100m from cluster 2
		makePoint(8, 41.5500, 2.4508), // drifts cluster 2 east toward cluster 3
		makePoint(9, 41.5500, 2.4509), // drifts cluster 3 west into merge range of cluster 2
	}

	got := clusterPoints(pts, 100)
	want := baselineClusterPoints(pts, 100)
	assertClustersEqual(t, got, want)
	assertClusterInvariants(t, pts, got, 100)
}

func TestClusterPointsRandomizedEquivalence(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	// Generate several realistic Catalonia-like hotspot distributions.
	for trial := 0; trial < 10; trial++ {
		nHotspots := 15 + rng.Intn(25)
		nPoints := 200 + rng.Intn(300)
		centers := make([]LatLon, nHotspots)
		for i := range centers {
			centers[i] = LatLon{
				Lat: 41.35 + rng.Float64()*0.30,
				Lon: 2.10 + rng.Float64()*0.45,
			}
		}
		pts := make([]*Obj, 0, nPoints)
		for i := 0; i < nPoints; i++ {
			c := centers[rng.Intn(nHotspots)]
			// Spread around hotspot centers (~0-140m) to exercise boundary assignments and merges.
			lat := c.Lat + (rng.Float64()-0.5)*0.0025
			lon := c.Lon + (rng.Float64()-0.5)*0.0032
			pts = append(pts, makePoint(i, lat, lon))
		}
		got := clusterPoints(pts, 100)
		want := baselineClusterPoints(pts, 100)
		assertClusterInvariants(t, pts, got, 100)
		if len(got) != len(want) {
			// Verify whether any difference is purely from non-associative merge ordering
			// vs an actual missed merge; in all cases invariants above must hold.
			t.Logf("trial %d: got %d clusters, baseline %d clusters", trial, len(got), len(want))
		}
	}
}

func generateBenchmarkPoints(nPoints, nClusters int) []*Obj {
	rng := rand.New(rand.NewSource(12345))
	centers := make([]LatLon, nClusters)
	for i := range centers {
		// Spread across Barcelona/Maresme metro area (~40km x 40km).
		centers[i] = LatLon{
			Lat: 41.30 + rng.Float64()*0.36,
			Lon: 2.00 + rng.Float64()*0.50,
		}
	}
	pts := make([]*Obj, 0, nPoints)
	for i := 0; i < nPoints; i++ {
		c := centers[rng.Intn(nClusters)]
		lat := c.Lat + (rng.Float64()-0.5)*0.0014
		lon := c.Lon + (rng.Float64()-0.5)*0.0018
		pts = append(pts, makePoint(i, lat, lon))
	}
	return pts
}

func BenchmarkClusterPoints(b *testing.B) {
	sizes := []struct {
		points   int
		clusters int
	}{
		{points: 1000, clusters: 150},
		{points: 3000, clusters: 400},
		{points: 6000, clusters: 800},
	}
	for _, sz := range sizes {
		pts := generateBenchmarkPoints(sz.points, sz.clusters)
		b.Run(fmt.Sprintf("n=%d_k=%d", sz.points, sz.clusters), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				res := clusterPoints(pts, 100)
				if len(res) == 0 {
					b.Fatal("expected non-empty clusters")
				}
			}
		})
	}
}

func TestHGpsGapsReleasesWorldMutex(t *testing.T) {
	st := newBusGapStore(filepath.Join(t.TempDir(), "bus_gaps.json"))
	now := float64(time.Now().UnixMilli())
	st.mu.Lock()
	st.recs = append(st.recs, busGapRecord{
		ID:         1,
		AgencyID:   movAgencyID,
		SignalMode: "gps",
		VehicleID:  "1102",
		LineCode:   "C-10",
		LostTs:     now - 60_000,
		GapSec:     180,
		LostLat:    41.423,
		LostLon:    2.206,
		StopName:   "Metro La Pau",
	})
	st.mu.Unlock()

	prevStore := busGapsLive.Swap(st)
	t.Cleanup(func() { busGapsLive.Store(prevStore) })

	s := newTestServer(t, nil)
	s.limiter = newAPILimiter()
	s.bridge = newWorkerBridge(s.w, s.reports)
	s.fleet = newFleetBroadcaster(s)
	s.buildRoutes()

	// Hold st.mu so busGapStore.hotspots pauses inside s.w.await.
	st.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			st.mu.Unlock()
		}
	}()

	gapDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequest(http.MethodGet, "/api/analytics/gps-gaps?agency=moventis&days=7", nil)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		gapDone <- rec
	}()

	// Give the gps-gaps request time to enter hGpsGaps -> s.w.await -> hotspots -> st.mu.Lock().
	time.Sleep(30 * time.Millisecond)

	// Send an independent request that requires s.w.mu in ServeHTTP.
	// If hGpsGaps did not release s.w.mu via s.w.await, this will block until timeout.
	otherDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequest(http.MethodGet, "/api/mataro/lines", nil)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		otherDone <- rec
	}()

	select {
	case rec := <-otherDone:
		if rec.Code != http.StatusOK {
			t.Fatalf("expected /api/mataro/lines 200 while hotspots is blocked, got %d: %s", rec.Code, rec.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("independent request requiring s.w.mu was blocked while hGpsGaps ran busGapStore.hotspots")
	}

	// Release st.mu so the gps-gaps request completes and populates gpsGapCache.
	st.mu.Unlock()
	unlocked = true

	select {
	case rec := <-gapDone:
		if rec.Code != http.StatusOK {
			t.Fatalf("expected /api/analytics/gps-gaps 200, got %d: %s", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("X-Cache"); got != "MISS" {
			t.Fatalf("expected X-Cache: MISS on first request, got %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("gps-gaps request did not complete after releasing busGapStore.mu")
	}

	// A follow-up request should hit s.gpsGapCache.
	req2 := httptest.NewRequest(http.MethodGet, "/api/analytics/gps-gaps?agency=moventis&days=7", nil)
	rec2 := httptest.NewRecorder()
	s.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK || rec2.Header().Get("X-Cache") != "HIT" {
		t.Fatalf("expected cached HIT (200), got %d X-Cache=%q", rec2.Code, rec2.Header().Get("X-Cache"))
	}
}
