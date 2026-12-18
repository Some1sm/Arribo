package main

import (
	"context"
	"math"
	"strings"
	"time"
)

const (
	gtfsHealthCacheTTL     = 60 * time.Second
	gtfsHealthQueryTimeout = 2 * time.Second
)

type gtfsHealthCacheEntry struct {
	feeds     []any
	fetchedAt time.Time
	madridDay string
}

// getGtfsFeedHealth returns the GTFS feed horizon summary via the worker bridge,
// caching results for 60s (and rolling over on Europe/Madrid midnight) with
// singleflight deduplication and graceful degradation on worker errors.
// Must be called while holding s.w.mu.
func (s *Server) getGtfsFeedHealth(ctx context.Context, now time.Time) []any {
	day := now.In(madrid).Format("20060102")
	if c := s.gtfsHealthCache; c != nil && c.madridDay == day {
		if age := now.Sub(c.fetchedAt); age >= 0 && age < gtfsHealthCacheTTL {
			return c.feeds
		}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	qctx, cancel := context.WithTimeout(ctx, gtfsHealthQueryTimeout)
	defer cancel()
	raw, err := s.singleflightQuery(
		qctx,
		"gtfsFeedHealth:"+day,
		"getGtfsFeedHealth",
		O("nowMs", float64(now.UnixMilli())),
		float64(gtfsHealthQueryTimeout/time.Millisecond),
	)
	if err == nil {
		if feeds, ok := raw.([]any); ok {
			if feeds == nil {
				feeds = []any{}
			}
			s.gtfsHealthCache = &gtfsHealthCacheEntry{
				feeds:     feeds,
				fetchedAt: now,
				madridDay: day,
			}
			return feeds
		}
	}
	if s.gtfsHealthCache != nil && s.gtfsHealthCache.feeds != nil {
		return s.gtfsHealthCache.feeds
	}
	return []any{}
}

// ---------------------------------------------------------------- probes

type probeReportEntry struct {
	hours     int
	metaTs    float64
	hasMetaTs bool
}

// probeSnapshot is an immutable snapshot of server/worker/report state published
// via atomic.Pointer so /api/health, /health, /api/ready, and /ready never
// acquire s.w.mu, b.mu, or k.w.mu.
type probeSnapshot struct {
	workerHealthy           bool
	workerRunning           bool
	workerWedged            bool
	pendingReplacement      bool
	pendingReplacementSince float64
	workerLastHeartbeat     any
	workerRestarts          float64
	workerMetrics           *Obj
	reports                 []probeReportEntry
	catalogReady            bool
	shuttingDown            bool
	hasBeenReady            bool
}

func probeRoute(pathname string) string {
	p := strings.TrimSuffix(strings.ToLower(pathname), "/")
	switch p {
	case "/api/health", "/health":
		return "health"
	case "/api/ready", "/ready":
		return "ready"
	default:
		return ""
	}
}

// publishProbeSnapshot captures an immutable probeSnapshot and stores it
// atomically. Caller must hold s.w.mu.
func (s *Server) publishProbeSnapshot() {
	snap := &probeSnapshot{
		shuttingDown: s.shuttingDown,
	}
	if s.bridge != nil {
		snap.workerHealthy = s.bridge.isHealthy
		snap.workerRunning = s.bridge.isRunning()
		snap.workerWedged = s.bridge.wedged
		snap.pendingReplacement = s.bridge.pendingReplacement
		snap.pendingReplacementSince = s.bridge.pendingReplacementSince
		snap.workerLastHeartbeat = s.bridge.lastHeartbeat
		snap.workerRestarts = s.bridge.restarts
		if s.bridge.workerMetrics != nil {
			if cloned, ok := passJSON(s.bridge.workerMetrics).(*Obj); ok {
				snap.workerMetrics = cloned
			}
		}
	}
	if s.reports != nil {
		entries := make([]probeReportEntry, 0, len(s.reports.supportedHours))
		for _, h := range s.reports.supportedHours {
			e := s.reports.cached[itoa(h)]
			pe := probeReportEntry{hours: h}
			if e != nil && e.hasMetaTs {
				pe.metaTs = e.metaTs
				pe.hasMetaTs = true
			}
			entries = append(entries, pe)
		}
		snap.reports = entries
	}
	if s.registry != nil {
		snap.catalogReady = len(s.registry.getAllLines()) > 0
	}
	if snap.catalogReady && snap.workerHealthy && snap.workerRunning && !snap.shuttingDown {
		s.hasBeenReady = true
	}
	snap.hasBeenReady = s.hasBeenReady
	s.probeSnap.Store(snap)
}

func (snap *probeSnapshot) isWedged(now float64) bool {
	if snap == nil {
		return false
	}
	return snap.workerWedged || (snap.pendingReplacement && snap.pendingReplacementSince > 0 && now-snap.pendingReplacementSince > 3*60*1000)
}

func (snap *probeSnapshot) reportFreshness(now float64) ([]any, bool) {
	if snap == nil || len(snap.reports) == 0 {
		return []any{}, true
	}
	out := make([]any, 0, len(snap.reports))
	allFresh := true
	for _, r := range snap.reports {
		var ts, age any = nil, nil
		fresh := false
		if r.hasMetaTs {
			ts = r.metaTs
			age = maxF(0, now-r.metaTs)
			fresh = now-r.metaTs < reportDefaultTTLMs
		}
		if !fresh {
			allFresh = false
		}
		out = append(out, O(
			"hours", float64(r.hours),
			"generatedTimestamp", ts,
			"ageMs", age,
			"fresh", fresh,
		))
	}
	return out, allFresh
}

func (s *Server) serveProbe(kind string, res *xres) {
	snap := s.probeSnap.Load()
	if snap == nil {
		snap = &probeSnapshot{}
	}
	res.h.Set("Cache-Control", "no-store")
	nowI := nowMs()
	now := float64(nowI)
	reports, allFresh := snap.reportFreshness(now)
	wedged := snap.isWedged(now)

	if kind == "ready" {
		worker := O(
			"isHealthy", snap.workerHealthy,
			"isRunning", snap.workerRunning,
			"isWedged", wedged,
			"metrics", snap.workerMetrics,
		)
		status := serviceStatus(worker, reports, snap.catalogReady, snap.shuttingDown, snap.hasBeenReady, now)
		if truthy(status.Get("ready")) {
			res.status = 200
		} else {
			res.status = 503
		}
		res.json(status)
		return
	}

	v := getScheduleValidity()
	var dataReady any = snap.workerHealthy
	if truthy(dataReady) {
		dataReady = allFresh
	}
	statusStr := "ok"
	if wedged {
		res.status = 503
		statusStr = "unhealthy"
	}
	res.json(O(
		"status", statusStr,
		"uptime", time.Since(processStart).Seconds(),
		"timestamp", now,
		"agency", "Mataró Bus Urbà",
		"worker", O(
			"healthy", snap.workerHealthy,
			"running", snap.workerRunning,
			"lastHeartbeat", snap.workerLastHeartbeat,
			"heartbeatAgeMs", heartbeatAge(now, snap.workerLastHeartbeat),
			"restarts", snap.workerRestarts,
		),
		"reports", reports,
		"schedule", O(
			"season", v.Get("season"),
			"seasonSource", v.Get("seasonSource"),
			"seasonKnown", v.Get("seasonKnown"),
			"seasonsAvailable", v.Get("seasonsAvailable"),
			"usingSeasonsFile", v.Get("usingSeasonsFile"),
			"validUntil", v.Get("validUntil"),
			"expired", v.Get("expired"),
			"source", v.Get("source"),
			"drift", or(field(snap.workerMetrics, "scheduleDrift"), nil),
			"holidaysKnownForYear", isHolidayKnown(nowI),
			"holidayCoverage", getHolidayCoverage(nowI),
			"seasonOutlook", getSeasonOutlook(nowI),
		),
		"dataReady", dataReady,
	))
}

// ---------------------------------------------------------------- handlers

func (s *Server) hReady(q *xreq, res *xres) error {
	s.serveProbe("ready", res)
	return nil
}

func heartbeatAge(now float64, hb any) any {
	if f, ok := hb.(float64); ok && isFinite(f) {
		return math.Max(0, now-f)
	}
	return nil
}

func (s *Server) hHealth(q *xreq, res *xres) error {
	s.serveProbe("health", res)
	return nil
}
