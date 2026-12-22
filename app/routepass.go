package main

import "math"

// Some routes run beside themselves: Mataró's L3 goes out along the seafront
// and comes back on the same road for 3 km. There the nearest point of the
// line says nothing about which pass a bus is on, so these helpers use its
// heading, and then look for its stops on that pass only. Away from such
// stretches they give the plain nearest answer.

const (
	passSeparationM = 150 // closer along the route it is the same pass
	passBesideM     = 40  // two passes this near each other are ambiguous
	passHeadingM    = 30  // how much farther the pass matching the heading may be
	passStopM       = 40  // slack when placing a stop on one of its passes
	stopDetourM     = 300 // how much farther along the route a nearest stop may be
)

type passSnap struct {
	SnapResult
	Along     float64
	Ambiguous bool // another pass runs beside this point
}

// segmentProjection is the nearest point of segment i, its distance to p and
// its distance along the route.
func segmentProjection(p LatLon, coords []LatLon, cum []float64, i int) (LatLon, float64, float64) {
	a, b := coords[i], coords[i+1]
	k := math.Cos(toRad(p.Lat))
	dx, dy := (b.Lon-a.Lon)*k, b.Lat-a.Lat
	t := 0.0
	if l := dx*dx + dy*dy; l > 0 {
		t = math.Max(0, math.Min(1, ((p.Lon-a.Lon)*k*dx+(p.Lat-a.Lat)*dy)/l))
	}
	q := LatLon{a.Lat + t*(b.Lat-a.Lat), a.Lon + t*(b.Lon-a.Lon)}
	return q, math.Hypot(p.Lat-q.Lat, (p.Lon-q.Lon)*k) * 111320, cum[i] + t*(cum[i+1]-cum[i])
}

// realHeading reads a reported heading. The operator rounds to 45 degrees and
// a missing one arrives as 0, so 0 is not evidence of driving north.
func realHeading(v any) (float64, bool) {
	if isNullish(v) {
		return 0, false
	}
	h := jsNumber(v)
	return h, isFinite(h) && h != 0
}

// snapToRoutePass is snapPointToPolyline, corrected to the pass that goes the
// way the bus is heading when a second one runs beside it.
func snapToRoutePass(p LatLon, heading any, coords []LatLon, cum []float64) passSnap {
	out := passSnap{SnapResult: snapPointToPolyline(p, coords)}
	if len(coords) < 2 || len(cum) != len(coords) {
		return out
	}
	_, dist, along := segmentProjection(p, coords, cum, out.Index)
	out.Along = along

	if h, ok := realHeading(heading); ok && movAngleDiff(h, out.Bearing) > 100 {
		best := -1
		bestDist := dist + passHeadingM
		for i := 0; i < len(coords)-1; i++ {
			if _, d, s := segmentProjection(p, coords, cum, i); d < bestDist && math.Abs(s-along) > passSeparationM &&
				movAngleDiff(h, bearing(coords[i].Lat, coords[i].Lon, coords[i+1].Lat, coords[i+1].Lon)) <= 60 {
				best, bestDist = i, d
			}
		}
		if best >= 0 {
			q, d, s := segmentProjection(p, coords, cum, best)
			out.SnapResult = SnapResult{
				Lat: round6(q.Lat), Lon: round6(q.Lon), Index: best,
				Bearing: bearing(coords[best].Lat, coords[best].Lon, coords[best+1].Lat, coords[best+1].Lon),
				Dist:    jsRound(d*10) / 10,
			}
			out.Along, out.Ambiguous = s, true
			return out
		}
	}
	out.Ambiguous = hasPassBeside(LatLon{out.Lat, out.Lon}, along, coords, cum)
	return out
}

// hasPassBeside tells whether the route passes p again elsewhere along it.
func hasPassBeside(p LatLon, along float64, coords []LatLon, cum []float64) bool {
	for i := 0; i < len(coords)-1; i++ {
		if _, d, s := segmentProjection(p, coords, cum, i); d <= passBesideM && math.Abs(s-along) > passSeparationM {
			return true
		}
	}
	return false
}

// stopsAlongRoute places each stop on the route, in travel order. A stop
// beside two passes goes to the one that keeps the order. nil if none does.
func stopsAlongRoute(stops []*Obj, coords []LatLon, cum []float64) []float64 {
	type cand struct {
		along, cost float64
		prev        int
	}
	if len(stops) == 0 || len(coords) < 2 || len(cum) != len(coords) {
		return nil
	}
	layers := make([][]cand, len(stops))
	for k, s := range stops {
		p := LatLon{jsNumber(stopCoord(s, "latitude", "lat")), jsNumber(stopCoord(s, "longitude", "lon"))}
		var near []cand
		nearest := math.Inf(1)
		for i := 0; i < len(coords)-1; i++ {
			_, d, along := segmentProjection(p, coords, cum, i)
			nearest = math.Min(nearest, d)
			near = append(near, cand{along: along, cost: d, prev: -1})
		}
		for _, c := range near {
			if !(c.cost <= nearest+passStopM) {
				continue
			}
			if k > 0 {
				best := math.Inf(1)
				for j, pc := range layers[k-1] {
					if pc.along <= c.along+1 && pc.cost < best {
						best, c.prev = pc.cost, j
					}
				}
				if c.prev < 0 {
					continue
				}
				c.cost += best
			}
			layers[k] = append(layers[k], c)
		}
		if len(layers[k]) == 0 {
			return nil
		}
	}
	at := 0
	last := layers[len(layers)-1]
	for i, c := range last {
		if c.cost < last[at].cost {
			at = i
		}
	}
	out := make([]float64, len(stops))
	for k := len(stops) - 1; k >= 0; k-- {
		out[k] = layers[k][at].along
		at = layers[k][at].prev
	}
	return out
}

// stopsKey identifies one stop list on one route shape; both are static data.
type stopsKey struct {
	first *Obj
	n     int
	shape *LatLon
}

// stopPositions caches stopsAlongRoute.
func (t *MataroTracker) stopPositions(stops []*Obj, coords []LatLon, cum []float64) []float64 {
	if len(stops) == 0 || len(coords) == 0 {
		return nil
	}
	key := stopsKey{stops[0], len(stops), &coords[0]}
	pos, ok := t.stopPosCache[key]
	if !ok {
		if t.stopPosCache == nil || len(t.stopPosCache) >= 128 {
			t.stopPosCache = map[stopsKey][]float64{}
		}
		pos = stopsAlongRoute(stops, coords, cum)
		t.stopPosCache[key] = pos
	}
	return pos
}

// findSegmentOnPass is findNearestSegment for a position known along the
// route. The nearest stop as the crow flies can be on the other pass, or on
// the far side of a loop: then the nearest one along the route is taken.
func (t *MataroTracker) findSegmentOnPass(lat, lon float64, stops []*Obj, coords []LatLon, cum []float64, along float64, ambiguous bool) *Obj {
	i := nearestStopIndex(lat, lon, stops)
	if pos := t.stopPositions(stops, coords, cum); len(pos) > 0 {
		best := 0
		for k := range pos {
			if math.Abs(pos[k]-along) < math.Abs(pos[best]-along) {
				best = k
			}
		}
		if ambiguous || math.Abs(pos[i]-along) > math.Abs(pos[best]-along)+stopDetourM {
			i = best
		}
	}
	return t.segmentFromStop(lat, lon, stops, i)
}

// terminusWaitM is how far from its terminus stop a bus may wait for its next
// trip. In the recorded positions every wait of 4 minutes or more was closer;
// a bus stopped farther out has left and is at a junction or in traffic.
const terminusWaitM = 150

func atTerminus(lat, lon float64, terminus *Obj) bool {
	return distM(lat, lon, jsNumber(stopCoord(terminus, "latitude", "lat")), jsNumber(stopCoord(terminus, "longitude", "lon"))) <= terminusWaitM
}

// stoppedKmh is the reported speed up to which a bus counts as stopped.
const stoppedKmh = 3

// lostBusPosition is where to show a bus whose signal was lost elapsedSec ago:
// advanced along the route, or held at its last fix if it was stopped.
func lostBusPosition(bus *Obj, elapsedSec, speedKmh float64, coords []LatLon) (ExtrapResult, bool) {
	if speedKmh <= stoppedKmh {
		elapsedSec = 0
	}
	return extrapolatePolylinePosition(normalizeCoordAny(bus), bus.Get("bearing"), elapsedSec, speedKmh, coords)
}

// lostBusLabel is the speed and status shown for a bus without GPS. One lost
// while stopped stays where it stopped: moving it at an assumed speed would
// invent a trip nobody observed.
func lostBusLabel(held bool, speedKmh float64, elapsedText string) (float64, string) {
	if held {
		return speedKmh, "⚠️ Última posició coneguda, aturat (" + elapsedText + " sense GPS)"
	}
	return math.Max(15, math.Min(45, speedKmh)), "⚡ Estimació de posició (" + elapsedText + " sense GPS)"
}

// staleFixLabel is the status of a bus the operator still lists with an old fix.
func staleFixLabel(speedKmh any, elapsedText string) string {
	if heldAtLastFix(true, speedKmh) == true {
		_, text := lostBusLabel(true, 0, elapsedText)
		return text
	}
	return "⚡ Estimació (" + elapsedText + " sense GPS)"
}

// heldAtLastFix is true for a bus without fresh GPS whose last report had it
// stopped. Otherwise it is Undefined, which leaves the key out of the answer.
func heldAtLastFix(isEst bool, speedKmh any) any {
	if kmh, ok := speedKmh.(float64); ok && isEst && kmh <= stoppedKmh {
		return true
	}
	return Undefined
}

// estimatedPass tells which pass of the route an estimated position is on.
func estimatedPass(est ExtrapResult, coords []LatLon, cum []float64) passSnap {
	s := passSnap{SnapResult: SnapResult{Lat: est.Lat, Lon: est.Lon, Index: est.Index}}
	if est.Index < len(coords)-1 && len(cum) == len(coords) {
		at := LatLon{est.Lat, est.Lon}
		_, _, s.Along = segmentProjection(at, coords, cum, est.Index)
		s.Ambiguous = hasPassBeside(at, s.Along, coords, cum)
	}
	return s
}

func (t *MataroTracker) estimatedSegment(est ExtrapResult, stops []*Obj, coords []LatLon, cum []float64) *Obj {
	p := estimatedPass(est, coords, cum)
	return t.findSegmentOnPass(est.Lat, est.Lon, stops, coords, cum, p.Along, p.Ambiguous)
}

// stopAlongOnPass is how far along the route a stop is. Where the route runs
// beside itself, it uses the pass the stop is served on.
func stopAlongOnPass(idx int, along float64, snap SnapResult, stops []*Obj, coords []LatLon, cum []float64) float64 {
	if hasPassBeside(LatLon{snap.Lat, snap.Lon}, along, coords, cum) {
		if pos := stopsAlongRoute(stops, coords, cum); pos != nil {
			return pos[idx]
		}
	}
	return along
}

// reportedSpeedOr is the bus's reported speed (0 included), or def when missing.
func reportedSpeedOr(veh *Obj, def float64) float64 {
	raw := veh.Get("speedKmh")
	if v := jsNumber(raw); !isNullish(raw) && isFinite(v) {
		return v
	}
	return def
}

// offRouteStreakOf is the count of far fixes in a row to keep when a bus's
// record is replaced. The off-route check needs two; once the worker has
// reached that verdict it is trusted.
func (t *MataroTracker) offRouteStreakOf(vID string, v *Obj) (float64, any) {
	streak, fix := 0.0, any(nil)
	if pv, ok := t.vehicleHistory.Get(vID); ok {
		if prev, _ := pv.(*Obj); prev != nil {
			streak = jsNumber(or(prev.Get("offRouteStreak"), 0.0))
			fix = prev.Get("offRouteFixAt")
		}
	}
	if truthy(v.Get("offRoute")) && !(streak >= 2) {
		return 2, fixAtOf(v, true)
	}
	return streak, fix
}

func nearestStopIndex(lat, lon float64, stops []*Obj) int {
	minIdx := 0
	minDist := math.Inf(1)
	for i, s := range stops {
		d := distM(lat, lon, jsNumber(stopCoord(s, "latitude", "lat")), jsNumber(stopCoord(s, "longitude", "lon")))
		if !math.IsNaN(d) && d < minDist {
			minDist = d
			minIdx = i
		}
	}
	return minIdx
}
