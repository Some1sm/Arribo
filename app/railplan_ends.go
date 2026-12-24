package main

// Which stations and stops stand for each end of a journey.

import (
	"math"
	"strings"
)

const (
	railNamedHits  = 120    // stops looked at for a typed name
	railNamedOps   = 5      // operators a typed name stands for
	railSamePlaceM = 5000.0 // stops of one name this close are one place
)

// railEndsNamed is where a typed name gets on or off: the best match of each
// operator. The point is the address found for it, when there is one.
func railEndsNamed(ranOut expiredOps, name string, lat, lon float64, hasPoint bool) map[string]railEnd {
	fq := foldStationName(name)
	var found []railEnd
	for _, raw := range searchOperatorStops(railPlanOperators(), name, railNamedHits) {
		h, _ := raw.(*Obj)
		if h == nil || ranOut[h.Str("agencyId")] {
			continue
		}
		fn := foldStationName(h.Str("stopName"))
		if fn != fq && !strings.HasPrefix(fn, fq) && !strings.HasSuffix(fn, fq) {
			continue
		}
		found = append(found, railEnd{Agency: h.Str("agencyId"), StopID: h.Str("stopId"), Name: h.Str("stopName"), Lat: h.Num("lat"), Lon: h.Num("lon")})
	}
	return onePlace(found, lat, lon, hasPoint)
}

// onePlace keeps the stops around one of those a name stands for, best matches
// first: Girona is a city and a metro station of Barcelona. The one nearest the
// address found counts; without an address, the railway's, then the best match.
func onePlace(found []railEnd, lat, lon float64, hasPoint bool) map[string]railEnd {
	var main railEnd
	best := math.Inf(1)
	for _, e := range found {
		d := 2.0
		switch {
		case hasPoint:
			d = distM(lat, lon, e.Lat, e.Lon)
		case e.Agency == "renfe_rodalies":
			d = 0
		case e.Agency == "fgc" || e.Agency == renfeLDAgencyID:
			d = 1
		}
		if d < best {
			main, best = e, d
		}
	}
	ends, seen := map[string]railEnd{}, map[string]bool{}
	for _, e := range found {
		if len(seen) == railNamedOps {
			break
		}
		if !seen[e.Agency] && distM(main.Lat, main.Lon, e.Lat, e.Lon) <= railSamePlaceM {
			seen[e.Agency] = true
			ends[e.Agency+"\x00"+e.StopID] = e
		}
	}
	return ends
}
