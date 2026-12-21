package main

import "math"

// ambBearingNearProfile estimates the road heading near (lat, lon) using the
// AMB GTFS line profile's geometry (or stop sequence). When the bus's own
// direction of travel is known (hasBrg) and the line passes here more than once
// (out and back along the same street, loops), it picks the pass that agrees.
func ambBearingNearProfile(d *rtLineDirection, lat, lon, brg float64, hasBrg bool) float64 {
	ambBearingScanCalls.Add(1)
	if d == nil {
		return 0
	}
	n := len(d.Geometry)
	at := func(i int) (float64, float64) { return d.Geometry[i][0], d.Geometry[i][1] }
	if n < 2 {
		n = len(d.Stops)
		at = func(i int) (float64, float64) { return d.Stops[i].Lat, d.Stops[i].Lon }
	}
	if n < 2 {
		return 0
	}
	headingAt := func(i int) float64 {
		if i+1 >= n {
			i = n - 2
		}
		aLat, aLon := at(i)
		bLat, bLon := at(i + 1)
		return bearing(aLat, aLon, bLat, bLon)
	}
	cosLat := math.Cos(lat * math.Pi / 180)
	distM := func(i int) float64 {
		pLat, pLon := at(i)
		return math.Hypot((pLat-lat)*110570, (pLon-lon)*cosLat*111320)
	}
	best, bd := 0, math.Inf(1)
	for i := 0; i < n; i++ {
		if dist := distM(i); dist < bd {
			bd, best = dist, i
		}
	}
	nearest := headingAt(best)
	if !hasBrg || movAngleDiff(brg, nearest) <= 90 {
		return nearest
	}
	// The nearest point runs against the bus: look for another pass beside it.
	alt, altD := -1, bd+ambOtherPassM
	for i := 0; i < n; i++ {
		if dist := distM(i); dist < altD && movAngleDiff(brg, headingAt(i)) <= 90 {
			altD, alt = dist, i
		}
	}
	if alt >= 0 {
		return headingAt(alt)
	}
	return nearest
}

// ambOtherPassM is how much farther than the nearest point of the line another
// pass may be and still be taken as the one the bus is on.
const ambOtherPassM = 60.0

// estimatedKmFromOrigin places a bus backKm before a stop that is stopKm from
// the start of the line. backKm comes from an arrival time and an average
// speed, so it can easily be too long in slow traffic: the bus is only taken as
// not departed yet (ok false: parked, or finishing its previous trip) when it
// would still be before the first stop at half that speed. Drawing those at the
// first stop showed buses waiting there that did not exist.
func estimatedKmFromOrigin(stopKm, backKm float64) (km float64, ok bool) {
	if stopKm-backKm/2 < -movMaxApproachKm {
		return 0, false
	}
	return math.Max(0, stopKm-backKm), true
}

// sagalesBearing is the reported heading, or null when the operator sent none,
// so that the map uses the road's direction instead of pointing north.
func sagalesBearing(b *float64, rounded bool) any {
	switch {
	case b == nil:
		return nil
	case rounded:
		return jsRound(*b)
	}
	return *b
}
