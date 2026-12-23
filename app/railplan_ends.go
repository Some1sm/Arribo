package main

// Which stations and stops stand for each end of a journey.

import (
	"context"
	"math"
	"sort"
	"strings"
)

// railEndsFor resolves one end of the journey to stations/stops: confident
// named matches across operators when there is no point (so hubs like
// "Plaça Catalunya" match Rodalies + FGC + TMB Metro together), else the
// nearest stops per operator within railEndpointNearM via the O(1) spatial grid.
func railEndsFor(name string, lat, lon float64, hasPoint bool, maxWalk float64) map[string]railEnd {
	return railEndsWithout(nil, name, lat, lon, hasPoint, maxWalk)
}

// railEndsWithout is railEndsFor among the operators whose timetable has not
// run out: the others must not take the place of one that can be planned with.
func railEndsWithout(ranOut expiredOps, name string, lat, lon float64, hasPoint bool, maxWalk float64) map[string]railEnd {
	if !hasPoint {
		return railEndsNamed(ranOut, name, 0, 0, false)
	}
	ends := map[string]railEnd{}
	maxWalk = effectiveRailMaxWalk(maxWalk)
	limit := math.Min(railEndpointNearM, maxWalk/railWalkDetour)
	snap := getCatalogSearchSnapshot()
	dLat := (limit / 110574.0) * 1.05
	cosLat := math.Cos(lat * math.Pi / 180)
	if cosLat < 0.1 {
		cosLat = 0.1
	}
	dLon := (limit / (111320.0 * cosLat)) * 1.05
	minCLat := int(math.Floor((lat - dLat) * 100))
	maxCLat := int(math.Floor((lat + dLat) * 100))
	minCLon := int(math.Floor((lon - dLon) * 100))
	maxCLon := int(math.Floor((lon + dLon) * 100))

	allowed := currentCatalog().planIDs
	type nearEnd struct {
		end       railEnd
		lineCount int
		mode      string
		poles     []string
		lines     []catalogStopLine
	}
	byOp := map[string][]nearEnd{}
	seenStop := map[string]bool{}
	for cLat := minCLat; cLat <= maxCLat; cLat++ {
		for cLon := minCLon; cLon <= maxCLon; cLon++ {
			for _, st := range snap.spatialMap[[2]int{cLat, cLon}] {
				if !allowed[st.agency.ID] || ranOut[st.agency.ID] {
					continue
				}
				k := st.agency.ID + "\x00" + st.stopID
				if seenStop[k] {
					continue
				}
				seenStop[k] = true
				m := distM(lat, lon, st.lat, st.lon)
				walkM := math.Round(m)
				if m > limit || railWalkExceedsMax(m, maxWalk) || railWalkExceedsMax(walkM, maxWalk) {
					continue
				}
				byOp[st.agency.ID] = append(byOp[st.agency.ID], nearEnd{
					end: railEnd{
						Agency: st.agency.ID, StopID: st.stopID, Name: st.name,
						Lat: st.lat, Lon: st.lon,
						PointLat: lat, PointLon: lon, PointName: name,
						WalkM: walkM,
					},
					lineCount: len(st.lines), mode: st.mode, lines: st.lines, poles: st.poles,
				})
			}
		}
	}
	type opPick struct {
		agency  string
		minWalk float64
		rank    int
		list    []nearEnd
	}
	var picks []opPick
	for ag, near := range byOp {
		sort.Slice(near, func(i, j int) bool {
			if near[i].end.WalkM != near[j].end.WalkM {
				return near[i].end.WalkM < near[j].end.WalkM
			}
			if near[i].lineCount != near[j].lineCount {
				return near[i].lineCount > near[j].lineCount
			}
			return near[i].end.StopID < near[j].end.StopID
		})
		r := 3
		switch ag {
		case "renfe_rodalies", "fgc":
			r = 0
		case tmbAgencyID:
			r = 1
		case tramTbxAgencyID, tramTbsAgencyID:
			r = 2
		}
		picks = append(picks, opPick{agency: ag, minWalk: near[0].end.WalkM, rank: r, list: near})
	}
	sort.Slice(picks, func(i, j int) bool {
		if picks[i].rank != picks[j].rank {
			return picks[i].rank < picks[j].rank
		}
		if picks[i].minWalk != picks[j].minWalk {
			return picks[i].minWalk < picks[j].minWalk
		}
		return picks[i].agency < picks[j].agency
	})
	if len(picks) > railEndpointMaxOps {
		picks = picks[:railEndpointMaxOps]
	}
	for _, pk := range picks {
		perOp := railEndpointPerOp
		if pk.rank >= 3 {
			perOp = 2 // keep bus endpoints lean so SQLite queries stay fast
		}
		// The nearest stops, then every further one that brings a line the chosen
		// ones lack: several bus stops at the door must not hide the metro station
		// or the other line round the corner.
		served := map[string]int{}
		// A stop stands for every pole of its name: both directions of its lines.
		use := func(ne nearEnd) {
			ends[ne.end.Agency+"\x00"+ne.end.StopID] = ne.end
			for _, id := range ne.poles {
				end := ne.end
				end.StopID = id
				ends[end.Agency+"\x00"+id] = end
			}
		}
		taken := 0
		for i, ne := range pk.list {
			station := ne.mode != "bus"
			add := i < perOp
			if !add && taken < railEndpointMaxPerOp && (station || ne.end.WalkM <= pk.minWalk+railEndpointNewLineM) {
				wanted := 2 // both sides of the street
				if station {
					wanted = 1
				}
				for _, l := range ne.lines {
					if served[l.Code] < wanted {
						add = true
						break
					}
				}
			}
			if !add {
				continue
			}
			taken++
			for _, l := range ne.lines {
				served[l.Code]++
			}
			use(ne)
		}
		// And the busiest stop within walking range (a town's bus station with many
		// regional lines), even when smaller local stops are closer.
		hub := -1
		for i := perOp; i < len(pk.list); i++ {
			if pk.list[i].lineCount > 1 && (hub < 0 || pk.list[i].lineCount > pk.list[hub].lineCount) {
				hub = i
			}
		}
		if hub >= 0 {
			use(pk.list[hub])
		}
	}
	return ends
}

// railEndsOf is where one end of a journey (o: typed, name, lat, lon, hasPoint,
// explicitPoint) gets on or off. Operators whose timetable has run out are left
// out and noted in ranOut. It reads the timetables: not under the World lock.
func (k *Worker) railEndsOf(ctx context.Context, o *Obj, maxWalk float64, now int64, ranOut expiredOps) map[string]railEnd {
	if o == nil {
		return nil
	}
	lat, lon := jsNumber(o.Get("lat")), jsNumber(o.Get("lon"))
	hasPoint := isFinite(lat) && isFinite(lon) && truthy(o.Get("hasPoint"))
	// Without the ones that ran out others may fit in: look again.
	find := func(look func() map[string]railEnd) map[string]railEnd {
		for {
			ends := look()
			if !k.noteExpired(ctx, ends, now, ranOut) {
				return ends
			}
		}
	}
	// Coordinates the visitor sent win; then the text as typed, when it
	// names a station; then the point the street geocoder found.
	if !truthy(o.Get("explicitPoint")) {
		named := find(func() map[string]railEnd { return railEndsNamed(ranOut, o.Str("typed"), lat, lon, hasPoint) })
		if len(named) > 0 {
			return named
		}
	}
	if !hasPoint {
		return nil
	}
	return find(func() map[string]railEnd {
		ends := railEndsWithout(ranOut, o.Str("name"), lat, lon, true, maxWalk)
		k.addDoorStops(ctx, ends, lat, lon, o.Str("name"), maxWalk, ranOut)
		return ends
	})
}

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

// at is the end as seen from the platform really used: the walk from the
// visitor's point to it, not to the stop of the station that was found first.
func (e railEnd) at(lat, lon float64) railEnd {
	if e.PointLat != 0 || e.PointLon != 0 {
		e.WalkM = math.Round(distM(e.PointLat, e.PointLon, lat, lon))
	}
	return e
}
