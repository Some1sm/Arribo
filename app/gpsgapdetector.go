package main

// Finding the stretches where a vehicle stopped reporting its position.

import "strings"

type gapFix struct {
	t          float64
	lat, lon   float64
	lineCode   string
	direction  string
	stopName   string
	atTerminal bool
}

// fixTime is one instant with a fix: of vehicle v, or of several when v is
// empty (a feed that stamps all its vehicles with one time per poll).
type fixTime struct {
	t float64
	v string
}

type GpsGapDetector struct {
	minMs, maxMs float64 // a gap is at least minMs and at most maxMs (buses: gapMinMs, gapMaxMs)
	last         map[string]*gapFix
	order        []string // insertion order of last (Map iteration)
	fixTimes     []fixTime
}

func newGpsGapDetector() *GpsGapDetector {
	return &GpsGapDetector{minMs: gapMinMs, maxMs: gapMaxMs, last: map[string]*gapFix{}}
}

// newGpsGapDetectorFor is a detector with other bounds (trains: from the
// operator's own staleness bound, see railgaps.go).
func newGpsGapDetectorFor(minMs, maxMs float64) *GpsGapDetector {
	return &GpsGapDetector{minMs: minMs, maxMs: maxMs, last: map[string]*gapFix{}}
}

// observe feeds one tracker emission (a vehicle object); returns a gap or nil.
func (g *GpsGapDetector) observe(bus *Obj) *Obj {
	vID := ""
	if bus != nil && truthy(bus.Get("vehicleId")) {
		vID = strings.TrimFunc(bus.Str("vehicleId"), isJSWhite)
	}
	if !isFleetId(vID) {
		return nil
	}
	t := jsNumber(bus.Get("observedAt"))
	lat := jsNumber(bus.Get("lat"))
	lon := jsNumber(bus.Get("lon"))
	if vID == "" || !isFinite(t) || t <= 0 || !isFinite(lat) || !isFinite(lon) {
		return nil
	}
	prev := g.last[vID]
	if prev != nil && t <= prev.t {
		return nil
	}
	dir := ""
	if !bus.IsNullish("direction") {
		dir = bus.Str("direction")
	}
	fix := &gapFix{t: t, lat: lat, lon: lon, lineCode: strOr(bus.Get("lineCode"), ""), direction: dir,
		stopName: strOr(bus.Get("toStop"), ""), atTerminal: bus.Bool("isTerminalLayover")}
	if prev == nil {
		g.order = append(g.order, vID)
	}
	g.last[vID] = fix
	g.addFixTime(t, vID)
	g.evict(t)
	if prev == nil {
		return nil
	}
	gapMs := t - prev.t
	if gapMs < g.minMs || gapMs > g.maxMs {
		return nil
	}
	if prev.lineCode != "" && fix.lineCode != "" && prev.lineCode != fix.lineCode {
		return nil
	}
	lc := prev.lineCode
	if lc == "" {
		lc = fix.lineCode
	}
	return O(
		"vehicleId", vID,
		"lineCode", lc,
		"direction", prev.direction,
		"lostTs", prev.t,
		"regainedTs", t,
		"gapSec", jsRound(gapMs/1000),
		"lostLat", prev.lat,
		"lostLon", prev.lon,
		"regainedLat", lat,
		"regainedLon", lon,
		"stopName", prev.stopName,
		"atTerminal", prev.atTerminal || fix.atTerminal,
		"feedWide", !g.othersReported(vID, prev.t, t),
	)
}

func (g *GpsGapDetector) addFixTime(t float64, v string) {
	i := len(g.fixTimes)
	for i > 0 && g.fixTimes[i-1].t > t {
		i--
	}
	if i > 0 && g.fixTimes[i-1].t == t {
		if g.fixTimes[i-1].v != v {
			g.fixTimes[i-1].v = "" // several vehicles
		}
		return
	}
	g.fixTimes = append(g.fixTimes, fixTime{})
	copy(g.fixTimes[i+1:], g.fixTimes[i:])
	g.fixTimes[i] = fixTime{t, v}
}

func (g *GpsGapDetector) othersReported(vID string, from, to float64) bool {
	lo := from + gapEdgeMarginMs
	hi := to - gapEdgeMarginMs
	for _, f := range g.fixTimes {
		if f.t <= lo {
			continue
		}
		if f.t >= hi {
			break
		}
		if f.v != vID {
			return true
		}
	}
	return false
}

func (g *GpsGapDetector) evict(now float64) {
	cutoff := now - (g.maxMs + 5*60*1000)
	k := 0
	for k < len(g.fixTimes) && g.fixTimes[k].t < cutoff {
		k++
	}
	if k > 0 {
		g.fixTimes = append(g.fixTimes[:0], g.fixTimes[k:]...)
	}
	kept := g.order[:0]
	for _, v := range g.order {
		if f := g.last[v]; f != nil && f.t < cutoff {
			delete(g.last, v)
			continue
		}
		kept = append(kept, v)
	}
	g.order = kept
}
