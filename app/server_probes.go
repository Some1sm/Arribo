package main

import (
	"strings"
	"time"
)

// ---------------------------------------------------------------- probes

type probeReportEntry struct {
	hours     int
	metaTs    float64
	hasMetaTs bool
}

const (
	defaultProbeHeartbeatTimeoutMs   = 60_000.0
	startupCrashLoopRestartThreshold = 3.0
)

// probeSnapshot is an immutable snapshot of server/worker/report state published
// via atomic.Pointer so /api/health, /health, /api/ready, and /ready never
// acquire s.w.mu, b.mu, or k.w.mu.
type probeSnapshot struct {
	publishedAt               float64
	heartbeatTimeoutMs        float64
	workerHealthy             bool
	workerRunning             bool
	workerWedged              bool
	pendingReplacement        bool
	pendingReplacementSince   float64
	workerLastHeartbeat       any
	workerRestarts            float64
	workerConsecutiveRestarts float64
	workerMetrics             *Obj
	reports                   []probeReportEntry
	catalogReady              bool
	shuttingDown              bool
	hasBeenReady              bool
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
		publishedAt:        float64(nowMs()),
		heartbeatTimeoutMs: defaultProbeHeartbeatTimeoutMs,
		shuttingDown:       s.shuttingDown,
	}
	if s.bridge != nil {
		snap.workerHealthy = s.bridge.isHealthy
		snap.workerRunning = s.bridge.isRunning()
		snap.workerWedged = s.bridge.wedged
		snap.pendingReplacement = s.bridge.pendingReplacement
		snap.pendingReplacementSince = s.bridge.pendingReplacementSince
		snap.workerLastHeartbeat = s.bridge.lastHeartbeat
		snap.workerRestarts = s.bridge.restarts
		snap.workerConsecutiveRestarts = s.bridge.consecutiveRestarts
		if isFinite(s.bridge.pingTimeout) && s.bridge.pingTimeout > 0 {
			snap.heartbeatTimeoutMs = s.bridge.pingTimeout
		}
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

func (snap *probeSnapshot) stalenessCeilingMs() float64 {
	timeout := snap.heartbeatTimeoutMs
	if !isFinite(timeout) || timeout <= 0 {
		timeout = defaultProbeHeartbeatTimeoutMs
	}
	return timeout * 2
}

func (snap *probeSnapshot) isWedged(now float64) bool {
	if snap == nil {
		return false
	}
	if snap.workerWedged || (snap.pendingReplacement && snap.pendingReplacementSince > 0 && now-snap.pendingReplacementSince > 3*60*1000) {
		return true
	}
	if snap.shuttingDown {
		return false
	}
	if !snap.hasBeenReady && snap.workerConsecutiveRestarts >= startupCrashLoopRestartThreshold {
		return true
	}
	hb, hasHeartbeat := snap.workerLastHeartbeat.(float64)
	hasHeartbeat = hasHeartbeat && isFinite(hb) && hb > 0
	if !snap.hasBeenReady && !hasHeartbeat {
		return false
	}
	ceiling := snap.stalenessCeilingMs()
	if hasHeartbeat && now-hb > ceiling {
		return true
	}
	if isFinite(snap.publishedAt) && snap.publishedAt > 0 && now-snap.publishedAt > ceiling {
		return true
	}
	return false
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
			"isHealthy", snap.workerHealthy && !wedged,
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
	out := O(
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
			"historyWrites", or(field(snap.workerMetrics, "historyWrites"), nil),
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
	)
	if history := field(snap.workerMetrics, "history"); truthy(history) {
		out.Set("history", history)
	}
	res.json(out)
}
