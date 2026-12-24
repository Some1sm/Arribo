package main

// One bus seen by AMB and by Moventis is shown once.

import (
	"time"
)

type movLineDirKey struct {
	code  string
	dirID int
}

type ambDedupPt struct {
	lat, lon float64
	km       float64
	hasKm    bool
}

func movIsDupOfAMB(elat, elon float64, rt *movRoute, pts []ambDedupPt) bool {
	if len(pts) == 0 {
		return false
	}
	estKm, hasEstKm := 0.0, false
	if rt != nil {
		estKm, hasEstKm = movKmNear(*rt, elat, elon)
	}
	for _, pt := range pts {
		if haversineKm(elat, elon, pt.lat, pt.lon) <= ambDedupKm {
			return true
		}
		// Stop-prediction estimates use a conservative cruise speed and
		// age between poll cycles, which can place them several km ahead
		// of the real GPS bus on interurban corridors like C-10.
		if hasEstKm && pt.hasKm && estKm >= pt.km && estKm-pt.km <= ambDedupAheadKm {
			return true
		}
	}
	return false
}

// movVehiclesWithAMBSummary counts followed-line Moventis + AMB buses using
// the same staleness, route-matching, bounding-box, and AMB deduplication
// rules as movVehiclesWithAMB without allocating per-vehicle *Obj maps or
// running delay estimation.
func movVehiclesWithAMBSummary(s *movStatic, lineIDs []int, preds map[[3]int]movPrediction, now time.Time, box *trainBox, countsByLine map[string]int) feedVehicleCounts {
	var counts feedVehicleCounts
	if s == nil {
		return counts
	}

	var ambCoords map[movLineDirKey][]ambDedupPt
	var routeByLineDir map[movLineDirKey]*movRoute
	if p := ambVehLive.Load(); p != nil {
		if snap := p.snap.Load(); snap != nil && now.Sub(snap.At) <= ambVehMaxAge {
			for _, id := range lineIDs {
				line := s.Lines[id]
				if line.Code == "" {
					continue
				}
				vs := snap.ByLine[ambNormLine(line.Code)]
				if len(vs) == 0 {
					continue
				}
				if routeByLineDir == nil {
					routeByLineDir = make(map[movLineDirKey]*movRoute, len(lineIDs)*2)
					ambCoords = make(map[movLineDirKey][]ambDedupPt, len(lineIDs)*2)
					for _, rid := range lineIDs {
						rcode := s.Lines[rid].Code
						if rcode == "" {
							continue
						}
						routes := s.Routes[rid]
						for i := range routes {
							rt := &routes[i]
							dirKey := movLineDirKey{code: rcode, dirID: movDirectionOf(routes, rt.Trayecto)}
							if _, exists := routeByLineDir[dirKey]; !exists {
								routeByLineDir[dirKey] = rt
							}
						}
					}
				}
				for _, v := range vs {
					res, ok := ambResolveVeh(s, id, line, v, preds, snap.At, now)
					if !ok {
						continue
					}
					key := movLineDirKey{code: line.Code, dirID: res.dirID}
					pt := ambDedupPt{lat: res.lat, lon: res.lon}
					if rt := routeByLineDir[key]; rt != nil {
						if km, hasKm := movKmNear(*rt, pt.lat, pt.lon); hasKm {
							pt.km = km
							pt.hasKm = true
						}
					}
					ambCoords[key] = append(ambCoords[key], pt)
					if box != nil && !box.has(res.lat, res.lon) {
						continue
					}
					counts.Total++
					if res.isLive {
						counts.LiveGps++
					} else {
						counts.Estimated++
					}
					if countsByLine != nil && res.code != "" {
						countsByLine[res.code]++
					}
				}
			}
		}
	}

	movEstimateWalk(s, lineIDs, preds, now, func(c *movEstCandidate) {
		if len(ambCoords) > 0 {
			key := movLineDirKey{code: c.lineCode, dirID: c.dirID}
			if pts := ambCoords[key]; len(pts) > 0 && movIsDupOfAMB(c.lat, c.lon, routeByLineDir[key], pts) {
				return
			}
		}
		if box != nil && !box.has(c.lat, c.lon) {
			return
		}
		counts.Total++
		counts.Estimated++
		if countsByLine != nil && c.lineCode != "" {
			countsByLine[c.lineCode]++
		}
	})

	return counts
}

// movVehiclesWithAMB returns the followed lines' buses: AMB's real GPS (or
// route-snapped dead-reckoning continuation from its last GPS) per
// (line, direction), falling back to moventis.es estimated buses for any
// line or direction AMB does not cover.
func movVehiclesWithAMB(s *movStatic, lineIDs []int, preds map[[3]int]movPrediction, now time.Time) []any {
	est := movEstimate(s, lineIDs, preds, now)
	if s == nil {
		return est
	}
	p := ambVehLive.Load()
	if p == nil {
		return est
	}
	snap := p.snap.Load()
	if snap == nil || now.Sub(snap.At) > ambVehMaxAge {
		return est
	}
	ambCoords := map[[2]string][]ambDedupPt{}
	routeByLineDir := map[[2]string]*movRoute{}
	for _, id := range lineIDs {
		code := s.Lines[id].Code
		if code == "" {
			continue
		}
		for i := range s.Routes[id] {
			rt := &s.Routes[id][i]
			dirKey := [2]string{code, numToString(float64(movDirectionOf(s.Routes[id], rt.Trayecto)))}
			if _, exists := routeByLineDir[dirKey]; !exists {
				routeByLineDir[dirKey] = rt
			}
		}
	}
	var ambOut []any
	for _, id := range lineIDs {
		line := s.Lines[id]
		if line.Code == "" {
			continue
		}
		vs := snap.ByLine[ambNormLine(line.Code)]
		if len(vs) == 0 {
			continue
		}
		for _, v := range vs {
			obj := ambVehicleJSONWithPreds(s, id, line, v, preds, snap.At, now)
			if obj == nil {
				continue
			}
			key := [2]string{line.Code, jsString(obj.Get("directionId"))}
			pt := ambDedupPt{lat: obj.Num("lat"), lon: obj.Num("lon")}
			if rt := routeByLineDir[key]; rt != nil {
				if km, ok := movKmNear(*rt, pt.lat, pt.lon); ok {
					pt.km = km
					pt.hasKm = true
				}
			}
			ambCoords[key] = append(ambCoords[key], pt)
			ambOut = append(ambOut, obj)
		}
	}
	if len(ambOut) == 0 {
		return est
	}
	out := make([]any, 0, len(est)+len(ambOut))
	for _, e := range est {
		o, _ := e.(*Obj)
		if o == nil {
			out = append(out, e)
			continue
		}
		key := [2]string{jsString(o.Get("lineCode")), jsString(o.Get("directionId"))}
		pts := ambCoords[key]
		if !movIsDupOfAMB(o.Num("lat"), o.Num("lon"), routeByLineDir[key], pts) {
			out = append(out, e)
		}
	}
	return append(out, ambOut...)
}
