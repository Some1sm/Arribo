package main

import (
	"bytes"
	"io"
	"runtime/metrics"
	"strings"
	"testing"
	"time"
)

func TestStoreResponseForgetsWhatCanNoLongerBeServed(t *testing.T) {
	var c *JSMap
	storeResponse(&c, "old", O("a", 1.0), 1000, 60000, 10)
	storeResponse(&c, "recent", O("a", 2.0), 50000, 60000, 10)
	storeResponse(&c, "new", O("a", 3.0), 61000, 60000, 10)
	if got := strings.Join(c.Keys(), " "); got != "recent new" {
		t.Fatalf("kept %q", got)
	}
	// What is dropped is what cacheGetFreshTTL would refuse.
	if _, ok := cacheGetFreshTTL(c, "recent", 61000, 60000); !ok {
		t.Fatal("an answer still fresh was not served")
	}
	// Storing again makes an answer the newest.
	storeResponse(&c, "recent", O("a", 4.0), 62000, 60000, 1)
	if got := strings.Join(c.Keys(), " "); got != "recent" {
		t.Fatalf("over the limit of entries kept %q", got)
	}
}

func TestStoreResponseIsBoundedInBytes(t *testing.T) {
	var c *JSMap
	big := func() any { return O("text", strings.Repeat("x", responseCacheMaxBytes/3)) }
	for _, k := range []string{"1", "2", "3", "4"} {
		storeResponse(&c, k, big(), 1000, 60000, 10)
	}
	if got := strings.Join(c.Keys(), " "); got != "3 4" {
		t.Fatalf("kept %q", got)
	}
	// One answer over the limit is kept until the next: it was just asked for.
	storeResponse(&c, "huge", O("text", strings.Repeat("x", 2*responseCacheMaxBytes)), 1000, 60000, 10)
	if got := strings.Join(c.Keys(), " "); got != "huge" {
		t.Fatalf("kept %q", got)
	}
}

func TestSweepResponseCachesKeepsEachForItsOwnTime(t *testing.T) {
	s := newTestServer(t, nil)
	s.monthlyCache = newJSMap()
	now := time.Now()
	at := float64(now.UnixMilli())
	fill := func() {
		s.storeOperatorCache("k", O(), at)
		s.storeGpsGapCache("k", O(), at)
		s.storeInspectCache("k", O(), at)
		s.storeIncidents("k", O(), at)
		s.storeMonthly("k", O(), at)
	}
	fill()
	for _, step := range []struct {
		after time.Duration
		want  [5]int // operator, gaps, inspect, incidents, monthly
	}{
		{29 * time.Second, [5]int{1, 1, 1, 1, 1}},
		{30 * time.Second, [5]int{1, 1, 0, 1, 1}},
		{time.Minute, [5]int{0, 0, 0, 1, 1}},
		{10 * time.Minute, [5]int{0, 0, 0, 0, 1}},
		{30 * time.Minute, [5]int{0, 0, 0, 0, 0}},
	} {
		s.sweepResponseCaches(now.Add(step.after))
		got := [5]int{s.operatorCache.Len(), s.gpsGapCache.Len(), s.inspectCache.Len(), s.incidentCache.Len(), s.monthlyCache.Len()}
		if got != step.want {
			t.Fatalf("after %v: %v entries, want %v", step.after, got, step.want)
		}
	}
}

func TestLineStatsOfUnknownLinesAreForgotten(t *testing.T) {
	s := newTestServer(t, nil)
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	for _, id := range []string{"x1", "x2", "x3"} {
		s.w.fr.getLineStats(id, id)
	}
	if s.w.fr.statsCache.Len() != 3 {
		t.Fatalf("%d kept", s.w.fr.statsCache.Len())
	}
	s.w.fr.dropExpiredStats(float64(nowMs()) + s.w.fr.statsCacheTtlMs)
	if s.w.fr.statsCache.Len() != 0 {
		t.Fatalf("%d kept", s.w.fr.statsCache.Len())
	}
}

func TestSiriDropExpired(t *testing.T) {
	_, c := newTestSiriClient(t)
	now := float64(nowMs())
	c.setCache("old", &siriCacheEntry{ts: now - c.staleFallbackTtlMs - 1000, data: emptyArr()})
	c.setCache("fallback", &siriCacheEntry{ts: now - c.staleFallbackTtlMs + 60000, data: emptyArr()})
	c.dropExpired()
	if c.cacheEntry("old") != nil || c.cacheEntry("fallback") == nil {
		t.Fatalf("kept %d answers", len(c.cache))
	}
}

func TestIdleCompressorsAreDropped(t *testing.T) {
	built := 0
	p := newIdleCompressors(2, func() compressor { built++; return nopCompressor{} })
	a, b, c := p.get(io.Discard), p.get(io.Discard), p.get(io.Discard)
	p.put(a)
	p.put(b)
	p.put(c)
	if len(p.free) != 2 || built != 3 {
		t.Fatalf("%d kept of %d built", len(p.free), built)
	}
	p.dropIdle(time.Now().Add(-time.Minute))
	p.put(p.get(io.Discard))
	if len(p.free) != 2 || built != 3 {
		t.Fatalf("%d kept, %d built: a compressor in use was dropped", len(p.free), built)
	}
	// The one used last stays when the other has waited too long.
	p.free[0].used = time.Now().Add(-2 * time.Minute)
	p.dropIdle(time.Now().Add(-time.Minute))
	if len(p.free) != 1 {
		t.Fatalf("%d kept, want 1", len(p.free))
	}
	p.dropIdle(time.Now().Add(time.Second))
	p.get(io.Discard)
	if len(p.free) != 0 || built != 4 {
		t.Fatalf("%d kept, %d built", len(p.free), built)
	}
}

type nopCompressor struct{}

func (nopCompressor) Write(p []byte) (int, error) { return len(p), nil }
func (nopCompressor) Close() error                { return nil }
func (nopCompressor) Reset(io.Writer)             {}

func TestCompressedCacheForgetsWhatIsNotAskedFor(t *testing.T) {
	c := newCompressedCache()
	for _, k := range []string{"a", "b"} {
		c.lookup(k)
		c.store(k, bytes.Repeat([]byte(k), 100))
	}
	c.entries["a"].Value.(*compressedEntry).used = time.Now().Add(-time.Hour)
	c.dropIdle(time.Now().Add(-compressedCacheIdle))
	if data, _ := c.lookup("b"); len(data) != 100 || c.bytes != 100 || c.order.Len() != 1 || len(c.entries) != 1 {
		t.Fatalf("%d bytes in %d entries", c.bytes, c.order.Len())
	}
}

func TestMemTrimDueCountsGarbage(t *testing.T) {
	samples := memTrimSamples()
	metrics.Read(samples)
	for _, s := range samples {
		if s.Value.Kind() != metrics.KindUint64 {
			t.Fatalf("the runtime has no %s", s.Name)
		}
	}
	if memTrimDue([]metrics.Sample{{Name: "x"}}) {
		t.Fatal("an unknown figure must not cause a collection")
	}
}

func TestGapDetectorKeepsOneEntryPerTime(t *testing.T) {
	g := newGpsGapDetector()
	for i := 0; i < 10; i++ {
		at := float64(i) * 30000
		g.addFixTime(at, "100")
		g.addFixTime(at, "200")
		g.addFixTime(at, "100")
	}
	g.addFixTime(15000, "300") // late, between two others
	g.addFixTime(15000, "300")
	if len(g.fixTimes) != 11 {
		t.Fatalf("%d entries for 11 times", len(g.fixTimes))
	}
	if !g.othersReported("100", 30000, 120000) || !g.othersReported("300", 30000, 120000) {
		t.Fatal("several vehicles reported meanwhile")
	}
	// Between 0 and 30 s, away from the margins, only vehicle 300 reported.
	if g.othersReported("300", -1, 30000) || !g.othersReported("100", -1, 30001) {
		t.Fatal("a time with one vehicle must keep its name")
	}
}

func TestOnlyTheLastVagueSearchIsKept(t *testing.T) {
	r := newMataroTestRouter(t)
	w := &World{name: "test"}
	w.mu.Lock()
	defer w.mu.Unlock()
	first, err := r.planJourney(w, "a", "n", planOptions{departureDate: "2026-10-15", departureTime: "10:00"})
	if err != nil {
		t.Fatal(err)
	}
	if r.candidateCache.Len() != 0 || len(r.vague.candidates) <= vagueSearchSize {
		t.Fatalf("%d searches kept, %d vague candidates", r.candidateCache.Len(), len(r.vague.candidates))
	}
	again, err := r.planJourney(w, "a", "n", planOptions{departureDate: "2026-10-15", departureTime: "10:00"})
	if err != nil {
		t.Fatal(err)
	}
	if string(toJSON(first)) != string(toJSON(again)) {
		t.Fatal("the same search gave another answer")
	}
	r.dropVagueSearch(r.vague.at.Add(vagueSearchKeep - time.Second))
	if r.vague.candidates == nil {
		t.Fatal("dropped too soon")
	}
	r.dropVagueSearch(r.vague.at.Add(vagueSearchKeep))
	if r.vague.candidates != nil || r.vague.key != "" {
		t.Fatal("not dropped")
	}
}

func BenchmarkVagueSearch(b *testing.B) {
	r := newMataroTestRouter(b)
	w := &World{name: "test"}
	w.mu.Lock()
	defer w.mu.Unlock()
	orig, _ := r.resolveStopCandidates("a")
	dest, _ := r.resolveStopCandidates("n")
	b.Run("candidates", func(b *testing.B) {
		for b.Loop() {
			r.buildCandidates(orig, dest)
		}
	})
	b.Run("whole", func(b *testing.B) {
		for b.Loop() {
			if _, err := r.planJourney(w, "a", "n", planOptions{departureDate: "2026-10-15", departureTime: "10:00"}); err != nil {
				b.Fatal(err)
			}
		}
	})
}
