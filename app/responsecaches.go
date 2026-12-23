package main

// The server's caches of finished analytics answers: reports, incidents, GPS
// gaps, vehicle inspections. Each is a JSMap of *cachedData, guarded by the
// server world's lock, and keeps an answer for as long as it may still be
// served and no longer. An answer can hold several MB (a week of network
// punctuality), and one is made per value of a parameter such as `hours`, so
// a limit on their number alone let forgotten ones pile up.

import "time"

const (
	responseCacheFreshMs  = 60 * 1000
	responseCacheMaxBytes = 8 << 20 // per cache, as estimated by approxBytes

	operatorCacheMaxEntries = 64
	gpsGapCacheMaxEntries   = 32
	inspectCacheTTLMs       = 30 * 1000
	inspectCacheMaxEntries  = 64
	incidentCacheMaxEntries = 40
	monthlyCacheMaxEntries  = 24
)

// incidentStaleMs: how old a cached incidents result may be and still be
// served (marked X-Cache: STALE) while a background query refreshes it.
const incidentStaleMs = 10 * 60 * 1000

type cachedData struct {
	data      any
	timestamp float64
	bytes     int
}

func cacheGetFreshTTL(c *JSMap, key string, now, ttlMs float64) (any, bool) {
	if c == nil {
		return nil, false
	}
	if v, ok := c.Get(key); ok {
		e := v.(*cachedData)
		if now-e.timestamp < ttlMs {
			return e.data, true
		}
	}
	return nil, false
}

func cacheGetFresh(c *JSMap, key string, now float64) (any, bool) {
	return cacheGetFreshTTL(c, key, now, responseCacheFreshMs)
}

// storeResponse keeps an answer as the newest one, then forgets those too old
// to be served and, from the oldest, those over the limits. The newest always
// stays, whatever its size.
func storeResponse(cache **JSMap, key string, data any, at, keepMs float64, maxEntries int) {
	if *cache == nil {
		*cache = newJSMap()
	}
	c := *cache
	c.Delete(key)
	dropExpiredResponses(c, at, keepMs)
	e := &cachedData{data: data, timestamp: at, bytes: approxBytes(data)}
	c.Set(key, e)
	total := 0
	for _, v := range c.vals {
		total += v.(*cachedData).bytes
	}
	for c.Len() > 1 && (c.Len() > maxEntries || total > responseCacheMaxBytes) {
		oldest, _ := c.Get(c.keys[c.head])
		total -= oldest.(*cachedData).bytes
		c.DeleteOldest()
	}
}

func dropExpiredResponses(c *JSMap, now, keepMs float64) {
	if c == nil {
		return
	}
	for _, k := range c.Keys() {
		if v, _ := c.Get(k); now-v.(*cachedData).timestamp >= keepMs {
			c.Delete(k)
		}
	}
}

func (s *Server) storeOperatorCache(key string, data any, at float64) {
	storeResponse(&s.operatorCache, key, data, at, responseCacheFreshMs, operatorCacheMaxEntries)
}

func (s *Server) storeGpsGapCache(key string, data any, at float64) {
	storeResponse(&s.gpsGapCache, key, data, at, responseCacheFreshMs, gpsGapCacheMaxEntries)
}

func (s *Server) storeInspectCache(key string, data any, at float64) {
	storeResponse(&s.inspectCache, key, data, at, inspectCacheTTLMs, inspectCacheMaxEntries)
}

func (s *Server) storeIncidents(key string, data any, at float64) {
	storeResponse(&s.incidentCache, key, data, at, incidentStaleMs, incidentCacheMaxEntries)
}

func (s *Server) storeMonthly(key string, data any, at float64) {
	storeResponse(&s.monthlyCache, key, data, at, monthlyStaleMs, monthlyCacheMaxEntries)
}

// sweepResponseCaches forgets the answers nobody asked for again, which no
// later insert would drop.
func (s *Server) sweepResponseCaches(now time.Time) {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	ms := float64(now.UnixMilli())
	dropExpiredResponses(s.operatorCache, ms, responseCacheFreshMs)
	dropExpiredResponses(s.gpsGapCache, ms, responseCacheFreshMs)
	dropExpiredResponses(s.inspectCache, ms, inspectCacheTTLMs)
	dropExpiredResponses(s.incidentCache, ms, incidentStaleMs)
	dropExpiredResponses(s.monthlyCache, ms, monthlyStaleMs)
	s.w.siri.dropExpired()
	s.w.fr.dropExpiredStats(ms)
	s.w.tracker.dropExpiredStopBoards(ms)
	if s.router != nil {
		s.router.dropVagueSearch(now)
	}
}

// dropExpired forgets the provider answers too old to be served even as a
// fallback. setCache only does that when there is no room left.
func (c *SiriClient) dropExpired() {
	now := float64(nowMs())
	for k, v := range c.cache {
		if now-v.ts >= c.staleFallbackTtlMs {
			delete(c.cache, k)
		}
	}
}

// approxBytes estimates the memory an answer holds. Texts are counted each
// time they appear although many are shared, so it errs on the high side.
func approxBytes(v any) int {
	switch x := v.(type) {
	case nil, undefinedT, bool:
		return 0
	case string:
		return 16 + len(x)
	case *Obj:
		if x == nil {
			return 0
		}
		n := 64
		x.each(func(k string, val any) { n += 32 + approxBytes(val) })
		return n
	case []any:
		n := 24
		for _, e := range x {
			n += 16 + approxBytes(e)
		}
		return n
	case []*Obj:
		n := 24
		for _, e := range x {
			n += 8 + approxBytes(e)
		}
		return n
	case []string:
		n := 24
		for _, e := range x {
			n += 16 + len(e)
		}
		return n
	case []float64:
		return 24 + 8*len(x)
	case []byte:
		return 24 + len(x)
	}
	return 8
}
