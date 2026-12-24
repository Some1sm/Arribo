package main

// Port of src/core/geo/geoEngine.js, gapClusters.js, gapPath.js and
// gapBuses.js. gpsGapDetector.js is in gpsgapdetector.go.

import (
	"math"
	"strconv"
	"unicode/utf16"
)

const earthRadiusMeters = 6371000.0

func toRad(deg float64) float64 { return (deg * math.Pi) / 180 }
func toDeg(rad float64) float64 { return (rad * 180) / math.Pi }

// LatLon is { lat, lon }.
type LatLon struct{ Lat, Lon float64 }

func n0(f float64) float64 {
	if math.IsNaN(f) {
		return 0
	}
	return f
}

// normalizeCoordAny is geoEngine.normalizeCoord for any JS value.
func normalizeCoordAny(p any) LatLon {
	switch x := p.(type) {
	case nil, undefinedT:
		return LatLon{}
	case LatLon:
		return LatLon{n0(x.Lat), n0(x.Lon)}
	case []float64:
		var a, b float64 = math.NaN(), math.NaN()
		if len(x) > 0 {
			a = x[0]
		}
		if len(x) > 1 {
			b = x[1]
		}
		return LatLon{n0(a), n0(b)}
	case []any:
		var a, b any = Undefined, Undefined
		if len(x) > 0 {
			a = x[0]
		}
		if len(x) > 1 {
			b = x[1]
		}
		return LatLon{n0(jsNumber(a)), n0(jsNumber(b))}
	case *Obj:
		lat := coalesce(coalesce(coalesce(coalesce(x.Get("lat"), x.Get("latitude")), x.Get("Latitude")), x.Get("y")), 0.0)
		lon := coalesce(coalesce(coalesce(coalesce(coalesce(x.Get("lon"), x.Get("lng")), x.Get("longitude")), x.Get("Longitude")), x.Get("x")), 0.0)
		return LatLon{n0(jsNumber(lat)), n0(jsNumber(lon))}
	}
	return LatLon{}
}

// distM is calculateDistanceMeters(lat1, lon1, lat2, lon2) (NaN coords are 0).
func distM(lat1, lon1, lat2, lon2 float64) float64 {
	lat1, lon1, lat2, lon2 = n0(lat1), n0(lon1), n0(lat2), n0(lon2)
	if lat1 == lat2 && lon1 == lon2 {
		return 0
	}
	dLat := toRad(lat2 - lat1)
	dLon := toRad(lon2 - lon1)
	a := jsSin(dLat/2)*jsSin(dLat/2) + jsCos(toRad(lat1))*jsCos(toRad(lat2))*jsSin(dLon/2)*jsSin(dLon/2)
	c := 2 * jsAtan2(math.Sqrt(a), math.Sqrt(1-a))
	return earthRadiusMeters * c
}

func distLL(a, b LatLon) float64 { return distM(a.Lat, a.Lon, b.Lat, b.Lon) }

// bearing is calculateBearing (degrees, one decimal).
func bearing(lat1, lon1, lat2, lon2 float64) float64 {
	lat1, lon1, lat2, lon2 = n0(lat1), n0(lon1), n0(lat2), n0(lon2)
	if lat1 == lat2 && lon1 == lon2 {
		return 0
	}
	phi1 := toRad(lat1)
	phi2 := toRad(lat2)
	dl := toRad(lon2 - lon1)
	y := jsSin(dl) * jsCos(phi2)
	x := jsCos(phi1)*jsSin(phi2) - jsSin(phi1)*jsCos(phi2)*jsCos(dl)
	theta := jsAtan2(y, x)
	b := math.Mod(toDeg(theta)+360, 360)
	return jsRound(b*10) / 10
}

var compassDirs = [8][2]string{
	{"N", "Nord (N) ⬆️"}, {"NE", "Nord-Est (NE) ↗️"}, {"E", "Est (E) ➡️"}, {"SE", "Sud-Est (SE) ↘️"},
	{"S", "Sud (S) ⬇️"}, {"SW", "Sud-Oest (SO) ↙️"}, {"W", "Oest (O) ⬅️"}, {"NW", "Nord-Oest (NO) ↖️"},
}

func getCompassDirection(b float64) *Obj {
	norm := math.Mod(math.Mod(n0(b), 360)+360, 360)
	idx := int(jsRound(norm/45)) % 8
	return O("code", compassDirs[idx][0], "label", compassDirs[idx][1])
}

func round6(x float64) float64 { return jsRound(x*1000000) / 1000000 }

func interpolateCoordinate(p1, p2 LatLon, fraction float64) LatLon {
	f := math.Max(0, math.Min(1, n0(fraction)))
	return LatLon{round6(p1.Lat + f*(p2.Lat-p1.Lat)), round6(p1.Lon + f*(p2.Lon-p1.Lon))}
}

// SnapResult is snapPointToPolyline's { lat, lon, index, bearing, dist }.
type SnapResult struct {
	Lat, Lon float64
	Index    int
	Bearing  float64
	Dist     float64
}

func snapPointToPolyline(p LatLon, coords []LatLon) SnapResult {
	return snapPointToPolylineWithBearing(p, 0, false, coords)
}

func snapPointToPolylineWithBearing(p LatLon, brg float64, hasBrg bool, coords []LatLon) SnapResult {
	if len(coords) == 0 {
		return SnapResult{Lat: p.Lat, Lon: p.Lon}
	}
	if len(coords) == 1 {
		d := distM(p.Lat, p.Lon, coords[0].Lat, coords[0].Lon)
		return SnapResult{Lat: coords[0].Lat, Lon: coords[0].Lon, Dist: d}
	}
	minScore := math.Inf(1)
	best := SnapResult{Lat: coords[0].Lat, Lon: coords[0].Lon}
	for i := 0; i < len(coords)-1; i++ {
		p1, p2 := coords[i], coords[i+1]
		x1, y1 := p1.Lon, p1.Lat
		x2, y2 := p2.Lon, p2.Lat
		px, py := p.Lon, p.Lat
		dx := x2 - x1
		dy := y2 - y1
		lenSq := dx*dx + dy*dy
		t := 0.0
		if lenSq > 0 {
			t = math.Max(0, math.Min(1, ((px-x1)*dx+(py-y1)*dy)/lenSq))
		}
		projX := x1 + t*dx
		projY := y1 + t*dy
		d := distM(p.Lat, p.Lon, projY, projX)
		segBrg := bearing(p1.Lat, p1.Lon, p2.Lat, p2.Lon)
		score := d
		if hasBrg {
			if ad := movAngleDiff(brg, segBrg); ad > 100 {
				score += 250
			} else if ad > 60 {
				score += 80
			}
		}
		if score < minScore {
			minScore = score
			best = SnapResult{
				Lat:     round6(projY),
				Lon:     round6(projX),
				Index:   i,
				Bearing: segBrg,
				Dist:    jsRound(d*10) / 10,
			}
		}
	}
	return best
}

func calculatePolylineDistanceBetweenSnaps(coords []LatLon, s1, s2 SnapResult) float64 {
	if len(coords) < 2 {
		return distM(s1.Lat, s1.Lon, s2.Lat, s2.Lon)
	}
	startIdx := s1.Index
	endIdx := s2.Index
	if endIdx < startIdx {
		startIdx, endIdx = endIdx, startIdx
	}
	if startIdx == endIdx {
		return distM(s1.Lat, s1.Lon, s2.Lat, s2.Lon)
	}
	first, second := s1, s2
	if !(s1.Index <= s2.Index) {
		first, second = s2, s1
	}
	total := distM(first.Lat, first.Lon, coords[startIdx+1].Lat, coords[startIdx+1].Lon)
	for i := startIdx + 1; i < endIdx; i++ {
		total += distM(coords[i].Lat, coords[i].Lon, coords[i+1].Lat, coords[i+1].Lon)
	}
	total += distM(coords[endIdx].Lat, coords[endIdx].Lon, second.Lat, second.Lon)
	return math.Max(0, jsRound(total))
}

// ExtrapResult is extrapolatePolylinePosition's result.
type ExtrapResult struct {
	Lat, Lon, Bearing, Progress float64
	BearingRaw                  any // currentPos.bearing || 0 when it came from the input
	Index                       int // final polyline segment index
}

// extrapolatePolylinePosition: posBearing is `currentPos.bearing || 0`.
func extrapolatePolylinePosition(pos LatLon, posBearing any, elapsedSec, speedKmh float64, coords []LatLon) (ExtrapResult, bool) {
	if len(coords) < 2 {
		return ExtrapResult{}, false
	}
	brgVal, hasBrg := 0.0, false
	if posBearing != nil && !isUndef(posBearing) {
		if b := jsNumber(posBearing); isFinite(b) {
			brgVal, hasBrg = b, true
		}
	}
	snap := snapPointToPolylineWithBearing(pos, brgVal, hasBrg, coords)
	sp := speedKmh
	if math.IsNaN(sp) || sp == 0 {
		sp = 30
	}
	speed := math.Max(5, sp/3.6)
	advance := speed * math.Max(0, n0(elapsedSec))
	cur := snap.Index
	lastC := coords[len(coords)-1]
	tail := func() ExtrapResult {
		return ExtrapResult{Lat: lastC.Lat, Lon: lastC.Lon, BearingRaw: or(posBearing, 0.0), Progress: 100, Index: len(coords) - 2}
	}
	if cur >= len(coords)-1 {
		return tail(), true
	}
	toNext := distM(snap.Lat, snap.Lon, coords[cur+1].Lat, coords[cur+1].Lon)
	if toNext >= advance {
		frac := 0.0
		if toNext > 0 {
			frac = advance / toNext
		}
		lat := snap.Lat + frac*(coords[cur+1].Lat-snap.Lat)
		lon := snap.Lon + frac*(coords[cur+1].Lon-snap.Lon)
		b := bearing(snap.Lat, snap.Lon, coords[cur+1].Lat, coords[cur+1].Lon)
		return ExtrapResult{Lat: round6(lat), Lon: round6(lon), BearingRaw: b, Progress: math.Min(100, jsRound((float64(cur)+frac)/float64(len(coords)-1)*100)), Index: cur}, true
	}
	acc := toNext
	cur++
	for cur < len(coords)-1 && acc < advance {
		p1, p2 := coords[cur], coords[cur+1]
		seg := distM(p1.Lat, p1.Lon, p2.Lat, p2.Lon)
		if acc+seg >= advance {
			frac := 0.0
			if seg > 0 {
				frac = (advance - acc) / seg
			}
			lat := p1.Lat + frac*(p2.Lat-p1.Lat)
			lon := p1.Lon + frac*(p2.Lon-p1.Lon)
			b := bearing(p1.Lat, p1.Lon, p2.Lat, p2.Lon)
			return ExtrapResult{Lat: round6(lat), Lon: round6(lon), BearingRaw: b, Progress: math.Min(100, jsRound((float64(cur)+frac)/float64(len(coords)-1)*100)), Index: cur}, true
		}
		acc += seg
		cur++
	}
	return tail(), true
}

// decodePolyline decodes a Google encoded polyline.
func decodePolyline(enc string) []LatLon {
	if enc == "" {
		return []LatLon{}
	}
	u := utf16.Encode([]rune(enc)) // charCodeAt works on UTF-16 code units
	pts := []LatLon{}
	idx, n := 0, len(u)
	// lat/lng are JS numbers (doubles); each delta is an int32 from bitwise ops.
	lat, lng := 0.0, 0.0
	// chunk decodes one varint. Reading past the end gives NaN in JS, which
	// contributes 0 (NaN & 0x1f) and ends the loop (NaN >= 0x20 is false).
	// Shift counts are taken mod 32 as in JS.
	chunk := func() int32 {
		var result int32
		shift := 0
		for {
			if idx >= n {
				idx++
				return result
			}
			b := int32(u[idx]) - 63
			idx++
			result |= (b & 0x1f) << uint(shift&31)
			shift += 5
			if b < 0x20 {
				return result
			}
		}
	}
	delta := func(result int32) float64 {
		if result&1 != 0 {
			return float64(^(result >> 1))
		}
		return float64(result >> 1)
	}
	for idx < n {
		lat += delta(chunk())
		lng += delta(chunk())
		pts = append(pts, LatLon{round6(lat / 1e5), round6(lng / 1e5)})
	}
	return pts
}

// PolyTable is buildPolylineDistanceTable's { cum, total }.
type PolyTable struct {
	Cum   []float64
	Total float64
}

func buildPolylineDistanceTable(coords []LatLon) PolyTable {
	cum := []float64{0}
	for i := 1; i < len(coords); i++ {
		cum = append(cum, cum[i-1]+distM(coords[i-1].Lat, coords[i-1].Lon, coords[i].Lat, coords[i].Lon))
	}
	total := 0.0
	if len(cum) > 0 {
		total = cum[len(cum)-1]
	}
	return PolyTable{Cum: cum, Total: total}
}

// pointAtDistance returns ok=false for an empty polyline (JS null).
func pointAtDistance(coords []LatLon, table *PolyTable, d float64) (LatLon, float64, bool) {
	if len(coords) < 2 || table == nil || len(table.Cum) != len(coords) || !isFinite(d) {
		if len(coords) > 0 {
			return coords[0], 0, true
		}
		return LatLon{}, 0, false
	}
	dd := math.Min(math.Max(0, d), table.Total)
	lo, hi := 0, len(table.Cum)-1
	for lo < hi-1 {
		mid := (lo + hi) >> 1
		if table.Cum[mid] <= dd {
			lo = mid
		} else {
			hi = mid
		}
	}
	seg := table.Cum[hi] - table.Cum[lo]
	frac := 0.0
	if seg > 0 {
		frac = (dd - table.Cum[lo]) / seg
	}
	lat := coords[lo].Lat + (coords[hi].Lat-coords[lo].Lat)*frac
	lon := coords[lo].Lon + (coords[hi].Lon-coords[lo].Lon)*frac
	b := jsRound(n0(bearing(coords[lo].Lat, coords[lo].Lon, coords[hi].Lat, coords[hi].Lon)))
	return LatLon{lat, lon}, b, true
}

// composeRouteWithStops: coords [lat, lon] pairs; returns new coords and the
// number of stops stitched in.
func composeRouteWithStops(coords [][]float64, stops []LatLon, thresholdM, maxSpliceM float64) ([][]float64, int) {
	if len(coords) < 2 || len(stops) == 0 {
		if coords == nil {
			coords = [][]float64{}
		}
		return coords, 0
	}
	type pj struct {
		idx     int
		dist    float64
		covered bool
	}
	proj := make([]pj, len(stops))
	for si, s := range stops {
		bestIdx, bestD := -1, math.Inf(1)
		for i, c := range coords {
			d := distLL(s, normalizeCoordAny(c))
			if d < bestD {
				bestD = d
				bestIdx = i
			}
		}
		proj[si] = pj{bestIdx, bestD, bestD <= thresholdM}
	}
	leadEnd := 0
	for leadEnd < len(stops) && !proj[leadEnd].covered {
		leadEnd++
	}
	tailStart := len(stops) - 1
	for tailStart >= leadEnd && !proj[tailStart].covered {
		tailStart--
	}
	out := [][]float64{}
	stitched := 0
	for i := leadEnd - 1; i >= 0; i-- {
		out = append(out, []float64{stops[i].Lat, stops[i].Lon})
		stitched++
	}
	out = append(out, coords...)
	for i := tailStart + 1; i < len(stops); i++ {
		out = append(out, []float64{stops[i].Lat, stops[i].Lon})
		stitched++
	}
	lead := 0
	if leadEnd > 0 {
		lead = leadEnd
	}
	var insertedIdx []int
	for s := leadEnd; s <= tailStart; s++ {
		if proj[s].covered || proj[s].dist > maxSpliceM || proj[s].idx < 0 {
			continue
		}
		shift := 0
		for _, pi := range insertedIdx {
			if pi <= proj[s].idx {
				shift++
			}
		}
		at := proj[s].idx + 1 + lead + shift
		if at > len(out) {
			at = len(out)
		}
		out = append(out, nil)
		copy(out[at+1:], out[at:])
		out[at] = []float64{stops[s].Lat, stops[s].Lon}
		insertedIdx = append(insertedIdx, proj[s].idx)
		stitched++
	}
	return out, stitched
}

var _ = strconv.Itoa
