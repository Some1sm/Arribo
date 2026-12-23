package main

// Published paths that do not fit their line. Renfe's path of the R15 ends at
// Riba-roja d'Ebre although some trains go on to Quinto, the one of the R2
// leaves out both its ends, most of its paths run against the train, and many
// a bus path belongs to a trip that skips some of the stops (Sagalés 250, the
// on-demand stops of Sitges). The stretch to a stop the path misses is taken
// from another line of the operator that goes that way, or from the known track
// or road; where there is neither, the path stays as it was published. A path
// that goes on for kilometres where the line has no stop (the L8 past Plaça
// Espanya) ends with the line.

import (
	"context"
	"database/sql"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

const (
	fillMissM   = 150.0 // a stop farther from the path is not on it
	fillNearM   = 150.0 // a borrowed path runs this near both stops
	fillDetour  = 1.8   // times the straight way
	fillDetourM = 500.0
	fillCutM    = 1000.0 // what a stretch may replace beyond 1.5 times its length
	fillOverM   = 500.0  // a path may go on this far past the last stop
)

var railShapes = sync.OnceValue(func() roadIndex {
	idx, err := readRoadShapes(filepath.Join(srcDataDir(), "rail_shapes.json"))
	if err != nil && !os.IsNotExist(err) {
		log.Printf("[GTFS] Could not load rail_shapes.json: %v", err)
	}
	return idx
})

type measuredPath struct {
	pts   []LatLon
	cum   []float64
	boxes []pathBox // around each pathBoxLen segments
}

const pathBoxLen = 16

type pathBox struct{ minLat, maxLat, minLon, maxLon float64 }

// beyond is a distance no point of the box is nearer than, on the scale of
// segmentProjection (k is the cosine of the latitude).
func (b *pathBox) beyond(lat, lon, k float64) float64 {
	dLat := max(b.minLat-lat, lat-b.maxLat, 0)
	dLon := max(b.minLon-lon, lon-b.maxLon, 0) * k
	return math.Sqrt(dLat*dLat+dLon*dLon)*111320 - 0.001 // less what rounding may take
}

func measurePath(path [][2]float64) measuredPath {
	m := measuredPath{make([]LatLon, len(path)), make([]float64, len(path)), make([]pathBox, 0, len(path)/pathBoxLen+1)}
	for at := 0; at+1 < len(path); at += pathBoxLen {
		b := pathBox{path[at][0], path[at][0], path[at][1], path[at][1]}
		for _, p := range path[at+1 : min(at+pathBoxLen+1, len(path))] {
			b.minLat, b.maxLat = min(b.minLat, p[0]), max(b.maxLat, p[0])
			b.minLon, b.maxLon = min(b.minLon, p[1]), max(b.maxLon, p[1])
		}
		m.boxes = append(m.boxes, b)
	}
	for i, p := range path {
		m.pts[i] = LatLon{p[0], p[1]}
		if i > 0 {
			m.cum[i] = m.cum[i-1] + distM(path[i-1][0], path[i-1][1], p[0], p[1])
		}
	}
	return m
}

// nearest is how far s is from the path, and where along it.
func (m measuredPath) nearest(s *rtLineStop) (off, along float64) {
	return m.nearestWithin(s, math.Inf(1))
}

// nearestWithin is nearest for a stop at most that far; more than that when
// the path does not come so near.
func (m measuredPath) nearestWithin(s *rtLineStop, most float64) (off, along float64) {
	off = math.Nextafter(most, math.Inf(1))
	k := math.Cos(toRad(s.Lat))
	for b := range m.boxes {
		if m.boxes[b].beyond(s.Lat, s.Lon, k) >= off {
			continue
		}
		for i := b * pathBoxLen; i < min((b+1)*pathBoxLen, len(m.pts)-1); i++ {
			if _, d, a := segmentProjection(LatLon{s.Lat, s.Lon}, m.pts, m.cum, i); d < off {
				off, along = d, a
			}
		}
	}
	return off, along
}

func (m measuredPath) at(along float64) [2]float64 {
	for i := 0; i+1 < len(m.pts); i++ {
		if along <= m.cum[i+1] {
			t := 0.0
			if l := m.cum[i+1] - m.cum[i]; l > 0 {
				t = math.Max(0, (along-m.cum[i])/l)
			}
			return [2]float64{m.pts[i].Lat + t*(m.pts[i+1].Lat-m.pts[i].Lat), m.pts[i].Lon + t*(m.pts[i+1].Lon-m.pts[i].Lon)}
		}
	}
	return [2]float64{m.pts[len(m.pts)-1].Lat, m.pts[len(m.pts)-1].Lon}
}

// cut is the path from one point along it to another, backwards if from > to.
func (m measuredPath) cut(from, to float64) [][2]float64 {
	lo, hi := math.Min(from, to), math.Max(from, to)
	out := [][2]float64{m.at(lo)}
	for i, c := range m.cum {
		if c > lo && c < hi {
			out = append(out, [2]float64{m.pts[i].Lat, m.pts[i].Lon})
		}
	}
	if out = append(out, m.at(hi)); from > to {
		return backwards(out)
	}
	return out
}

func backwards(path [][2]float64) [][2]float64 {
	out := make([][2]float64, len(path))
	for i, p := range path {
		out[len(path)-1-i] = p
	}
	return out
}

// pathFiller holds what a missing stretch can be taken from.
type pathFiller struct {
	paths  func() []measuredPath
	tracks []roadIndex
}

// between is the best known way from a to b, nil without one.
func (f *pathFiller) between(a, b *rtLineStop) [][2]float64 {
	straight := distM(a.Lat, a.Lon, b.Lat, b.Lon)
	var best [][2]float64
	bestLen := straight*fillDetour + fillDetourM
	for _, m := range f.paths() {
		offA, from := m.nearestWithin(a, fillNearM)
		if offA > fillNearM {
			continue
		}
		offB, to := m.nearestWithin(b, fillNearM)
		if long := math.Abs(to-from) + offA + offB; offB <= fillNearM && long < bestLen {
			best, bestLen = m.cut(from, to), long
		}
	}
	for i := 0; best == nil && i < len(f.tracks); i++ {
		best = f.tracks[i].between([2]float64{a.Lat, a.Lon}, [2]float64{b.Lat, b.Lon}, roadStopM)
	}
	return best
}

// chain is the known way along d's stops from one to another, nil when a part
// of it is not known.
func (f *pathFiller) chain(d *rtLineDirection, from, to int) [][2]float64 {
	var out [][2]float64
	for i := from; i < to; i++ {
		way := f.between(d.Stops[i], d.Stops[i+1])
		if way == nil {
			return nil
		}
		out = append(out, way...)
	}
	return out
}

// against reports whether m runs the other way than stops: more of them lie on
// it, in their order, when it is turned round.
func (m measuredPath) against(stops []*rtLineStop) bool {
	path, at := make([][2]float64, len(m.pts)), make([]movStop, len(stops))
	for i, p := range m.pts {
		path[i] = [2]float64{p.Lat, p.Lon}
	}
	for i, s := range stops {
		at[i] = movStop{Lat: s.Lat, Lon: s.Lon}
	}
	fits := func(path [][2]float64) (n int) {
		_, off, _ := gcFit(path, at)
		for _, o := range off {
			if o <= fillMissM {
				n++
			}
		}
		return n
	}
	return fits(backwards(path)) > fits(path)+len(stops)/10
}

// passes is where a path first and last goes by a stop.
func (m measuredPath) passes(s *rtLineStop) (first, last float64) {
	near, at := m.nearest(s)
	near = math.Max(near+30, 60)
	first, last = at, at
	k := math.Cos(toRad(s.Lat))
	for b := range m.boxes {
		if m.boxes[b].beyond(s.Lat, s.Lon, k) > near {
			continue
		}
		for i := b * pathBoxLen; i < min((b+1)*pathBoxLen, len(m.pts)-1); i++ {
			if _, d, a := segmentProjection(LatLon{s.Lat, s.Lon}, m.pts, m.cum, i); d <= near {
				first, last = math.Min(first, a), math.Max(last, a)
			}
		}
	}
	return first, last
}

// overhang is the part of a direction's path between its first and last stop,
// ok when the path goes on beyond them.
func overhang(d *rtLineDirection) (m measuredPath, from, to float64, ok bool) {
	n := len(d.Stops)
	if d.GeometryFromStops || n < 2 || d.pathLen() < 2 {
		return m, 0, 0, false
	}
	m = measurePath(d.path())
	from, _ = m.passes(d.Stops[0])
	_, to = m.passes(d.Stops[n-1])
	total := m.cum[len(m.cum)-1]
	if from <= fillOverM {
		from = 0
	}
	if total-to <= fillOverM {
		to = total
	}
	return m, from, to, from < to && (from > 0 || to < total)
}

// trimPaths ends each path with its line: what it goes on beyond the first and
// the last stop goes, unless other trips of the line stop there. stopsOf gives
// all the stops of some lines, not only those of the listed trips.
func trimPaths(profiles []rtLineProfile, stopsOf func(codes []string) map[string][]*rtLineStop) {
	type long struct {
		code     string
		d        *rtLineDirection
		m        measuredPath
		from, to float64
	}
	var found []long
	var codes []string
	for i := range profiles {
		p := &profiles[i]
		for j := range p.Directions {
			if m, from, to, ok := overhang(&p.Directions[j]); ok {
				found = append(found, long{p.Code, &p.Directions[j], m, from, to})
				if len(codes) == 0 || codes[len(codes)-1] != p.Code {
					codes = append(codes, p.Code)
				}
			}
		}
	}
	if len(found) == 0 {
		return
	}
	all := stopsOf(codes)
	for _, l := range found {
		if len(all[l.code]) == 0 {
			continue
		}
		total := l.m.cum[len(l.m.cum)-1]
		from, to := l.from, l.to
		for _, s := range all[l.code] {
			if off, at := l.m.nearest(s); off <= fillMissM {
				if at < l.from-fillMissM {
					from = 0
				}
				if at > l.to+fillMissM {
					to = total
				}
			}
		}
		if from == 0 && to == total {
			continue
		}
		if cut := l.m.cut(from, to); keeps(l.m, measurePath(cut), l.d.Stops) {
			l.d.Geometry = cut
		}
	}
}

// keeps reports whether every stop on the old path is on the new one.
func keeps(old, path measuredPath, stops []*rtLineStop) bool {
	for _, s := range stops {
		if off, _ := old.nearest(s); off > fillMissM {
			continue
		}
		if off, _ := path.nearest(s); off > fillMissM {
			return false
		}
	}
	return true
}

// redraw takes the known way from stop to stop when the path still misses one:
// the path of a trip that goes round another way (Sagalés 250 and 710).
func (f *pathFiller) redraw(d *rtLineDirection) {
	m := measurePath(d.path())
	if !slices.ContainsFunc(d.Stops, func(s *rtLineStop) bool { off, _ := m.nearest(s); return off > fillMissM }) {
		return
	}
	if way := f.chain(d, 0, len(d.Stops)-1); way != nil {
		if len(way) > rtMaxShapePoints {
			way = simplifyPath(way, roadSimplifyTo)
		}
		d.Geometry = way
	}
}

// complete turns the path of a direction the way of its stops and leads it to
// the stops it misses, at its ends and on its way.
func (f *pathFiller) complete(d *rtLineDirection) {
	n := len(d.Stops)
	if d.GeometryFromStops || n < 2 || d.pathLen() < 2 {
		return
	}
	path := d.path() // shared with other directions: never changed in place
	m := measurePath(path)
	on, at := make([]bool, n), make([]movStop, 0, n)
	up, down, before := 0, 0, 0.0
	for i, s := range d.Stops {
		off, a := m.nearest(s)
		if off > fillMissM {
			continue
		}
		if len(at) > 0 && a > before {
			up++
		} else if len(at) > 0 && a < before {
			down++
		}
		on[i], before = true, a
		at = append(at, movStop{Lat: s.Lat, Lon: s.Lon})
	}
	if len(at) == n && down <= up {
		return
	}
	if len(at) < n {
		defer f.redraw(d)
	}
	if len(at) < 2 {
		return
	}
	if down > up && m.against(d.Stops) {
		path = backwards(path)
		m = measurePath(path)
	}
	d.Geometry = path
	if len(at) == n {
		return
	}
	// Where each stop on the path lies along it, in their order if they can be
	// placed so: a path may pass a stop twice.
	placed, off, _ := gcFit(path, at)
	inOrder := slices.Max(off) <= fillMissM
	along := make([]float64, n)
	for i, k := 0, 0; i < n; i++ {
		if on[i] {
			if along[i] = placed[k]; !inOrder {
				_, along[i] = m.nearest(d.Stops[i])
			}
			k++
		}
	}
	first, last := slices.Index(on, true), n-1
	for !on[last] {
		last--
	}
	var head, tail [][2]float64
	for i := first; i > 0; i-- {
		way := f.between(d.Stops[i-1], d.Stops[i])
		if way == nil {
			break
		}
		head = append(way, head...)
	}
	for i := last; i+1 < n; i++ {
		way := f.between(d.Stops[i], d.Stops[i+1])
		if way == nil {
			break
		}
		tail = append(tail, way...)
	}
	from, to := 0.0, m.cum[len(m.cum)-1]
	if head != nil {
		from = along[first]
	}
	if tail != nil {
		to = along[last]
	}
	out, filled := head, head != nil || tail != nil
	for p := first; p < last; p++ {
		if on[p+1] {
			continue
		}
		q := p + 1
		for !on[q] {
			q++
		}
		if way := f.chain(d, p, q); way != nil && along[p] >= from && along[q] > along[p] &&
			along[q]-along[p] <= 1.5*measurePath(way).cum[len(way)-1]+fillCutM {
			out = append(append(out, m.cut(from, along[p])...), way...)
			from, filled = along[q], true
		}
		p = q - 1
	}
	if !filled || from > to {
		return
	}
	out = append(append(out, m.cut(from, to)...), tail...)
	if len(out) > rtMaxShapePoints {
		out = simplifyPath(out, roadSimplifyTo)
	}
	if keeps(m, measurePath(out), d.Stops) {
		d.Geometry = out
	}
}

func newPathFiller(profiles []*rtLineProfile) *pathFiller {
	f := &pathFiller{tracks: []roadIndex{railShapes(), roadShapes()}}
	f.paths = sync.OnceValue(func() (out []measuredPath) { // few timetables need it
		for _, p := range profiles {
			for _, d := range p.Directions {
				if !d.GeometryFromStops && d.pathLen() > 1 {
					out = append(out, measurePath(d.path()))
				}
			}
		}
		return out
	})
	return f
}

// completeOperator does it for the lines of an operator without a timetable.
func completeOperator(op *rtCatalogOp) *rtCatalogOp {
	var profiles []*rtLineProfile
	for _, l := range op.Lines {
		if p := op.Profiles[l.Code]; p != nil {
			profiles = append(profiles, p)
		}
	}
	completeLines(profiles...)
	return op
}

func completeLines(profiles ...*rtLineProfile) {
	f := newPathFiller(profiles)
	for _, p := range profiles {
		for i := range p.Directions {
			f.complete(&p.Directions[i])
		}
	}
}

// completePaths does it for the lines of a timetable.
func completePaths(profiles []rtLineProfile) []rtLineProfile {
	refs := make([]*rtLineProfile, len(profiles))
	for i := range profiles {
		refs[i] = &profiles[i]
	}
	f := newPathFiller(refs)
	for i := range profiles {
		for j := range profiles[i].Directions {
			f.complete(&profiles[i].Directions[j])
		}
	}
	return profiles
}

// fitPaths makes the published paths of a timetable those of its lines.
func (t *rtTimetable) fitPaths(ctx context.Context, profiles []rtLineProfile) []rtLineProfile {
	completePaths(profiles)
	trimPaths(profiles, func(codes []string) map[string][]*rtLineStop { return t.lineStops(ctx, codes) })
	return profiles
}

// lineStops is where any trip of each line stops; empty when it cannot be read.
func (t *rtTimetable) lineStops(ctx context.Context, codes []string) map[string][]*rtLineStop {
	out := map[string][]*rtLineStop{}
	err := t.queryBatchIDs(ctx, codes, func(ph string) string {
		return `SELECT l.code, s.stop_id, s.lat, s.lon FROM (
		  SELECT DISTINCT COALESCE(NULLIF(r.short_name, ''), r.route_id) AS code, st.stop_id AS stop_id
		  FROM routes r JOIN trips tr ON tr.route_id = r.route_id JOIN stop_times st ON st.trip_id = tr.trip_id
		  WHERE COALESCE(NULLIF(r.short_name, ''), r.route_id) IN (` + ph + `)
		) l JOIN stops s ON s.stop_id = l.stop_id WHERE s.lat IS NOT NULL AND s.lon IS NOT NULL`
	}, func(rows *sql.Rows) error {
		var code string
		s := new(rtLineStop)
		if err := rows.Scan(&code, &s.ID, &s.Lat, &s.Lon); err != nil {
			return err
		}
		out[code] = append(out[code], s)
		return nil
	})
	if err != nil {
		return nil // a path is only cut when all the stops are known
	}
	return out
}
