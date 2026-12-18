package main

// Port of src/core/geo/gapClusters.js, gapPath.js, gpsGapDetector.js and gapBuses.js.

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ---------------------------------------------------------------------------
// gapClusters

const gapRadiusM = 100.0

func gapDistanceM(lat1, lon1, lat2, lon2 float64) float64 {
	return distM(lat1, lon1, lat2, lon2)
}

type gapCluster struct {
	Lat, Lon float64
	Members  []*Obj
}

type gapGridCell struct {
	x, y int64
}

type gapSpatialGrid struct {
	dLatDeg       float64
	dLonDeg       float64
	nLon          int64
	singleLatCell bool
	singleLonCell bool
	cells         map[gapGridCell][]int
}

func newGapSpatialGrid(radius, maxAbsLat float64) *gapSpatialGrid {
	g := &gapSpatialGrid{
		cells: make(map[gapGridCell][]int),
	}
	if math.IsInf(radius, 1) || maxAbsLat > 180.0 {
		g.singleLatCell = true
		g.singleLonCell = true
		return g
	}
	// Use a safe positive cell size >= radius so zero or tiny radii never
	// divide by zero or overflow int64 grid indices.
	cellRadius := radius
	if cellRadius < 1.0 {
		cellRadius = 1.0
	}
	// Small safety margin prevents 1-ULP rounding at exact cell boundaries from
	// placing two points within radius more than one cell apart.
	g.dLatDeg = toDeg(cellRadius/earthRadiusMeters) * (1 + 1e-9)
	if g.dLatDeg >= 180.0 {
		g.singleLatCell = true
		g.singleLonCell = true
		return g
	}
	const minCosLat = 1e-6
	if maxAbsLat >= 90.0 {
		g.singleLonCell = true
		return g
	}
	cosLat := math.Cos(toRad(maxAbsLat))
	if cosLat <= minCosLat {
		g.singleLonCell = true
		return g
	}
	dLonDeg := g.dLatDeg / cosLat
	if dLonDeg >= 120.0 {
		g.singleLonCell = true
		return g
	}
	nLon := int64(math.Floor(360.0 / dLonDeg))
	if nLon < 3 {
		g.singleLonCell = true
		return g
	}
	g.nLon = nLon
	g.dLonDeg = 360.0 / float64(nLon)
	return g
}

func (g *gapSpatialGrid) cellOf(lat, lon float64) gapGridCell {
	var cx, cy int64
	if !g.singleLatCell {
		cy = int64(math.Floor(lat / g.dLatDeg))
	}
	if !g.singleLonCell {
		normLon := math.Mod(lon, 360.0)
		if normLon < 0 {
			normLon += 360.0
		}
		cx = int64(math.Floor(normLon / g.dLonDeg))
		if cx >= g.nLon {
			cx = g.nLon - 1
		}
	}
	return gapGridCell{x: cx, y: cy}
}

func (g *gapSpatialGrid) add(cell gapGridCell, idx int) {
	g.cells[cell] = append(g.cells[cell], idx)
}

func (g *gapSpatialGrid) remove(cell gapGridCell, idx int) {
	bucket := g.cells[cell]
	for k, v := range bucket {
		if v == idx {
			last := len(bucket) - 1
			bucket[k] = bucket[last]
			bucket = bucket[:last]
			if len(bucket) == 0 {
				delete(g.cells, cell)
			} else {
				g.cells[cell] = bucket
			}
			return
		}
	}
}

func (g *gapSpatialGrid) forEachNeighbor(cell gapGridCell, fn func(idx int)) {
	dyMin, dyMax := int64(-1), int64(1)
	if g.singleLatCell {
		dyMin, dyMax = 0, 0
	}
	dxMin, dxMax := int64(-1), int64(1)
	if g.singleLonCell {
		dxMin, dxMax = 0, 0
	}
	for dy := dyMin; dy <= dyMax; dy++ {
		ny := cell.y + dy
		for dx := dxMin; dx <= dxMax; dx++ {
			var nx int64
			if !g.singleLonCell {
				nx = cell.x + dx
				if nx < 0 {
					nx += g.nLon
				} else if nx >= g.nLon {
					nx -= g.nLon
				}
			}
			for _, idx := range g.cells[gapGridCell{x: nx, y: ny}] {
				fn(idx)
			}
		}
	}
}

func clusterPoints(points []*Obj, radius float64) []*gapCluster {
	if len(points) == 0 {
		return nil
	}
	if math.IsNaN(radius) || radius < 0 {
		var clusters []*gapCluster
		for _, p := range points {
			lat, lon := p.Get("lat"), p.Get("lon")
			if !numberIsFinite(lat) || !numberIsFinite(lon) {
				continue
			}
			clusters = append(clusters, &gapCluster{Lat: jsNumber(lat), Lon: jsNumber(lon), Members: []*Obj{p}})
		}
		return clusters
	}

	type finitePoint struct {
		obj      *Obj
		lat, lon float64
	}
	valid := make([]finitePoint, 0, len(points))
	maxAbsLat := 0.0
	for _, p := range points {
		lat, lon := p.Get("lat"), p.Get("lon")
		if !numberIsFinite(lat) || !numberIsFinite(lon) {
			continue
		}
		pl, pn := jsNumber(lat), jsNumber(lon)
		if a := math.Abs(pl); a > maxAbsLat {
			maxAbsLat = a
		}
		valid = append(valid, finitePoint{obj: p, lat: pl, lon: pn})
	}
	if len(valid) == 0 {
		return nil
	}

	add := func(c *gapCluster, p *Obj) {
		c.Members = append(c.Members, p)
		n := float64(len(c.Members))
		c.Lat += (p.Num("lat") - c.Lat) / n
		c.Lon += (p.Num("lon") - c.Lon) / n
	}

	grid := newGapSpatialGrid(radius, maxAbsLat)
	var clusters []*gapCluster
	var clusterCells []gapGridCell

	for _, vp := range valid {
		pCell := grid.cellOf(vp.lat, vp.lon)
		bestIdx := -1
		bestD := math.Inf(1)
		grid.forEachNeighbor(pCell, func(idx int) {
			c := clusters[idx]
			d := gapDistanceM(vp.lat, vp.lon, c.Lat, c.Lon)
			if d <= radius && (d < bestD || (d == bestD && idx < bestIdx)) {
				bestIdx = idx
				bestD = d
			}
		})
		if bestIdx >= 0 {
			c := clusters[bestIdx]
			add(c, vp.obj)
			newCell := grid.cellOf(c.Lat, c.Lon)
			if newCell != clusterCells[bestIdx] {
				grid.remove(clusterCells[bestIdx], bestIdx)
				grid.add(newCell, bestIdx)
				clusterCells[bestIdx] = newCell
			}
		} else {
			idx := len(clusters)
			clusters = append(clusters, &gapCluster{Lat: vp.lat, Lon: vp.lon, Members: []*Obj{vp.obj}})
			clusterCells = append(clusterCells, pCell)
			grid.add(pCell, idx)
		}
	}

	if len(clusters) <= 1 {
		return clusters
	}

	active := make([]bool, len(clusters))
	inQueue := make([]bool, len(clusters))
	queue := make([]int, len(clusters))
	for i := range clusters {
		active[i] = true
		inQueue[i] = true
		queue[i] = i
	}

	for head := 0; head < len(queue); head++ {
		i := queue[head]
		inQueue[i] = false
		if !active[i] {
			continue
		}
		ci := clusters[i]
		mergeJ := -1
		grid.forEachNeighbor(clusterCells[i], func(j int) {
			if j == i || !active[j] {
				return
			}
			if mergeJ >= 0 && j >= mergeJ {
				return
			}
			cj := clusters[j]
			if gapDistanceM(ci.Lat, ci.Lon, cj.Lat, cj.Lon) <= radius {
				mergeJ = j
			}
		})
		if mergeJ < 0 {
			continue
		}
		keep, gone := i, mergeJ
		if len(clusters[mergeJ].Members) > len(clusters[i].Members) ||
			(len(clusters[mergeJ].Members) == len(clusters[i].Members) && mergeJ < i) {
			keep, gone = mergeJ, i
		}
		for _, p := range clusters[gone].Members {
			add(clusters[keep], p)
		}
		active[gone] = false
		grid.remove(clusterCells[gone], gone)

		newCell := grid.cellOf(clusters[keep].Lat, clusters[keep].Lon)
		if newCell != clusterCells[keep] {
			grid.remove(clusterCells[keep], keep)
			grid.add(newCell, keep)
			clusterCells[keep] = newCell
		}
		if !inQueue[keep] {
			inQueue[keep] = true
			queue = append(queue, keep)
		}
	}

	out := make([]*gapCluster, 0, len(clusters))
	for i, c := range clusters {
		if active[i] {
			out = append(out, c)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// gapPath

const (
	gapSnapM       = 60.0
	gapMaxSpeedMps = 16.7
	gapMinReachM   = 400.0
)

type gapProj struct {
	t float64
	q LatLon
	d float64
}

func gapProject(p, a, b LatLon) gapProj {
	kx := jsCos((p.Lat * math.Pi) / 180)
	ax, ay, bx, by, px, py := a.Lon*kx, a.Lat, b.Lon*kx, b.Lat, p.Lon*kx, p.Lat
	dx, dy := bx-ax, by-ay
	len2 := dx*dx + dy*dy
	t := 0.0
	if len2 > 0 {
		t = math.Max(0, math.Min(1, ((px-ax)*dx+(py-ay)*dy)/len2))
	}
	q := LatLon{ay + t*dy, (ax + t*dx) / kx}
	return gapProj{t, q, gapDistanceM(p.Lat, p.Lon, q.Lat, q.Lon)}
}

type gapCand struct {
	i     int
	along float64
	q     LatLon
	d     float64
}

func gapCandidates(p LatLon, coords []LatLon, cum []float64) []gapCand {
	var out []gapCand
	var run *struct {
		best gapCand
		last int
	}
	for i := 0; i < len(coords)-1; i++ {
		pr := gapProject(p, coords[i], coords[i+1])
		if pr.d <= gapSnapM {
			along := cum[i] + gapDistanceM(coords[i].Lat, coords[i].Lon, pr.q.Lat, pr.q.Lon)
			c := gapCand{i, along, pr.q, pr.d}
			if run != nil && i == run.last+1 {
				if c.d < run.best.d {
					run.best = c
				}
				run.last = i
			} else {
				if run != nil {
					out = append(out, run.best)
				}
				run = &struct {
					best gapCand
					last int
				}{c, i}
			}
		} else if run != nil {
			out = append(out, run.best)
			run = nil
		}
	}
	if run != nil {
		out = append(out, run.best)
	}
	return out
}

// gapPathCompute returns path [[lat,lon]...] and lengthM, or ok=false.
func gapPathCompute(route []LatLon, lost, regained LatLon, gapSec float64) ([][]float64, float64, bool) {
	var coords []LatLon
	for _, c := range route {
		if isFinite(c.Lat) && isFinite(c.Lon) {
			coords = append(coords, c)
		}
	}
	if len(coords) < 2 {
		return nil, 0, false
	}
	cum := []float64{0}
	for i := 1; i < len(coords); i++ {
		cum = append(cum, cum[i-1]+gapDistanceM(coords[i-1].Lat, coords[i-1].Lon, coords[i].Lat, coords[i].Lon))
	}
	total := cum[len(cum)-1]
	closed := gapDistanceM(coords[0].Lat, coords[0].Lon, coords[len(coords)-1].Lat, coords[len(coords)-1].Lon) < 80
	from := gapCandidates(lost, coords, cum)
	to := gapCandidates(regained, coords, cum)
	if len(from) == 0 || len(to) == 0 {
		return nil, 0, false
	}
	straight := gapDistanceM(lost.Lat, lost.Lon, regained.Lat, regained.Lon)
	reach := math.Max(gapMinReachM, n0(gapSec)*gapMaxSpeedMps)
	type bestT struct {
		a, b  gapCand
		len   float64
		wraps bool
	}
	var best *bestT
	for _, a := range from {
		for _, b := range to {
			l := b.along - a.along
			wraps := false
			if l < 0 && closed {
				l += total
				wraps = true
			}
			if l < 0 || l > reach || l < straight*0.8-2*gapSnapM {
				continue
			}
			if best == nil || l < best.len {
				best = &bestT{a, b, l, wraps}
			}
		}
	}
	if best == nil {
		return nil, 0, false
	}
	pts := [][]float64{{best.a.q.Lat, best.a.q.Lon}}
	push := func(i int) { pts = append(pts, []float64{coords[i].Lat, coords[i].Lon}) }
	if !best.wraps {
		for i := best.a.i + 1; i <= best.b.i; i++ {
			push(i)
		}
	} else {
		for i := best.a.i + 1; i < len(coords); i++ {
			push(i)
		}
		for i := 1; i <= best.b.i; i++ {
			push(i)
		}
	}
	pts = append(pts, []float64{best.b.q.Lat, best.b.q.Lon})
	for _, p := range pts {
		p[0] = round6(p[0])
		p[1] = round6(p[1])
	}
	return pts, jsRound(best.len), true
}

// ---------------------------------------------------------------------------
// gpsGapDetector

const (
	gapMinMs        = 90 * 1000
	gapMaxMs        = 15 * 60 * 1000
	gapEdgeMarginMs = 15 * 1000
)

var reHasDigit = regexp.MustCompile(`\d`)

func isFleetId(id string) bool { return reHasDigit.MatchString(id) }

type gapFix struct {
	t          float64
	lat, lon   float64
	lineCode   string
	direction  string
	stopName   string
	atTerminal bool
}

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

// ---------------------------------------------------------------------------
// gapBuses

const (
	gapBusMinGaps  = 4
	gapBusMinRatio = 1.5
	gapBusMaxP     = 0.05
)

func poissonTail(n int, lambda float64) float64 {
	if n <= 0 {
		return 1
	}
	if !(lambda > 0) {
		return 0
	}
	term := jsExp(-lambda)
	below := term
	for k := 1; k < n; k++ {
		term *= lambda / float64(k)
		below += term
	}
	return math.Max(0, math.Min(1, 1-below))
}

func medianRounded(xs []float64) any {
	if len(xs) == 0 {
		return nil
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	m := len(s) / 2
	if len(s)%2 == 1 {
		return s[m]
	}
	return jsRound((s[m-1] + s[m]) / 2)
}

// GapRow / VisitRow are rankBuses inputs.
type GapRow struct {
	ID        any
	VehicleID string
	LineCode  string
	GapSec    float64
	Shared    bool
}

type VisitRow struct {
	VehicleID string
	LineCode  string
	N         float64
}

func rankBuses(gaps []GapRow, visits []VisitRow) *Obj {
	isFleet := func(id string) bool { return reHasDigit.MatchString(id) }
	var gs []GapRow
	for _, g := range gaps {
		if isFleet(g.VehicleID) {
			gs = append(gs, g)
		}
	}
	var vs []VisitRow
	for _, v := range visits {
		if isFleet(v.VehicleID) && v.N > 0 {
			vs = append(vs, v)
		}
	}
	lineGaps := map[string]float64{}
	lineVisits := map[string]float64{}
	for _, g := range gs {
		lineGaps[g.LineCode]++
	}
	for _, v := range vs {
		lineVisits[v.LineCode] += v.N
	}
	lineRate := func(l string) float64 {
		if lineVisits[l] != 0 {
			return lineGaps[l] / lineVisits[l]
		}
		return 0
	}
	type busAgg struct {
		gaps       []GapRow
		visits     map[string]float64
		visitOrder []string
	}
	byBus := map[string]*busAgg{}
	var busOrder []string
	bus := func(id string) *busAgg {
		b := byBus[id]
		if b == nil {
			b = &busAgg{visits: map[string]float64{}}
			byBus[id] = b
			busOrder = append(busOrder, id)
		}
		return b
	}
	for _, g := range gs {
		b := bus(g.VehicleID)
		b.gaps = append(b.gaps, g)
	}
	for _, v := range vs {
		b := bus(v.VehicleID)
		if _, ok := b.visits[v.LineCode]; !ok {
			b.visitOrder = append(b.visitOrder, v.LineCode)
		}
		b.visits[v.LineCode] += v.N
	}
	type busOut struct {
		obj     *Obj
		verdict string
		ratio   float64
		ratioOK bool
		gaps    int
	}
	var buses []busOut
	for _, id := range busOrder {
		b := byBus[id]
		if len(b.gaps) == 0 {
			continue
		}
		visitCount := 0.0
		for _, l := range b.visitOrder {
			visitCount += b.visits[l]
		}
		expected := 0.0
		for _, l := range b.visitOrder {
			expected += b.visits[l] * lineRate(l)
		}
		n := len(b.gaps)
		var ratio any = nil
		var pValue any = nil
		rf, pf := 0.0, 0.0
		if expected > 0 {
			rf = float64(n) / expected
			pf = poissonTail(n, expected)
			ratio, pValue = rf, pf
		}
		verdict := "normal"
		switch {
		case n < 3 || ratio == nil:
			verdict = "few"
		case n >= gapBusMinGaps && rf >= gapBusMinRatio && pf < gapBusMaxP:
			verdict = "suspect"
		case rf >= gapBusMinRatio:
			verdict = "watch"
		}
		lineSet := map[string]bool{}
		var lines []string
		for _, g := range b.gaps {
			if !lineSet[g.LineCode] {
				lineSet[g.LineCode] = true
				lines = append(lines, g.LineCode)
			}
		}
		for _, l := range b.visitOrder {
			if !lineSet[l] {
				lineSet[l] = true
				lines = append(lines, l)
			}
		}
		sort.Strings(lines) // default Array sort: UTF-16 code unit order (ASCII codes here)
		shared := 0
		var secs []float64
		for _, g := range b.gaps {
			if g.Shared {
				shared++
			}
			secs = append(secs, g.GapSec)
		}
		var per100 any = nil
		if visitCount != 0 {
			per100 = jsRound((1000*float64(n))/visitCount) / 10
		}
		var ratioOut, pOut any = nil, nil
		if ratio != nil {
			ratioOut = jsRound(rf*10) / 10
		}
		if pValue != nil {
			pOut = jsRound(pf*1000) / 1000
		}
		linesAny := make([]any, len(lines))
		for i, l := range lines {
			linesAny[i] = l
		}
		o := O(
			"vehicleId", id,
			"lines", linesAny,
			"gaps", n,
			"visits", visitCount,
			"per100", per100,
			"expected", jsRound(expected*10)/10,
			"ratio", ratioOut,
			"pValue", pOut,
			"sharedPct", jsRound((100*float64(shared))/float64(n)),
			"medianGapSec", medianRounded(secs),
			"verdict", verdict,
		)
		ro := 0.0
		if ratioOut != nil {
			ro = ratioOut.(float64)
		}
		buses = append(buses, busOut{o, verdict, ro, ratioOut != nil, n})
	}
	rank := map[string]int{"suspect": 0, "watch": 1, "normal": 2, "few": 3}
	sort.SliceStable(buses, func(i, j int) bool {
		a, b := buses[i], buses[j]
		if d := rank[a.verdict] - rank[b.verdict]; d != 0 {
			return d < 0
		}
		// (b.ratio || 0) - (a.ratio || 0) on the rounded ratios
		if a.verdict == "suspect" {
			return b.ratio-a.ratio < 0
		}
		if d := b.gaps - a.gaps; d != 0 {
			return d < 0
		}
		return b.ratio-a.ratio < 0
	})
	out := make([]any, len(buses))
	for i, b := range buses {
		out[i] = b.obj
	}
	inService := map[string]bool{}
	var inOrder []string
	for _, v := range vs {
		if !inService[v.VehicleID] {
			inService[v.VehicleID] = true
			inOrder = append(inOrder, v.VehicleID)
		}
	}
	without := 0
	for _, id := range inOrder {
		if b := byBus[id]; b == nil || len(b.gaps) == 0 {
			without++
		}
	}
	return O("buses", out, "inService", len(inOrder), "withoutLoss", without)
}

var _ = strconv.Itoa
