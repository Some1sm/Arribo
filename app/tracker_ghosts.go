package main

// Buses that should be running and nobody sees, from the timetable.

import (
	"math"
	"sort"
	"strings"
)

type activeTrip struct {
	depTime           string
	depSec, arrSec    float64
	elapsedSec        float64
	progress          float64
	isTerminalLayover bool
	paired            bool
}

func travelSecOf(s *DirSchedule) float64 {
	v := s.TotalTravelSec
	if v == 0 || math.IsNaN(v) {
		v = s.TotalTravelMinutes * 60
	}
	if v == 0 || math.IsNaN(v) {
		v = 1800
	}
	return v
}

func totalProgressOr(b *Obj, def float64) float64 {
	if b.IsUndef("totalProgress") {
		return def
	}
	return jsNumber(b.Get("totalProgress"))
}

// synthesizeMissingScheduledBuses draws timetable ghosts for trips no real bus covers.
func (t *MataroTracker) synthesizeMissingScheduledBuses(lID string, direction any, routes []*Obj, allDirections []any, existing []*Obj, dateMs int64, allLineLive []any) ([]*Obj, *Obj) {
	isBoth := direction == "both"
	dayType := resolveDayType(dateMs).DayType
	nowSec := secOfDay(dateMs)
	nowMsF := float64(dateMs)

	known := append([]*Obj{}, existing...)
	idOf := func(b *Obj) string { return jsString(or(b.Get("vehicleId"), b.Get("tripId"))) }
	hasID := func(id string) bool {
		for _, b := range known {
			if idOf(b) == id {
				return true
			}
		}
		return false
	}
	for _, x := range allLineLive {
		lv := asObj(x)
		if !hasID(idOf(lv)) {
			known = append(known, lv)
		}
	}
	if math.Abs(float64(nowMs())-nowMsF) <= 120000 {
		for _, vID := range t.vehicleHistory.Keys() {
			hv, _ := t.vehicleHistory.Get(vID)
			h := hv.(*Obj)
			if jsString(h.Get("lineId")) != lID {
				continue
			}
			if strings.HasPrefix(vID, "EST_") || truthy(h.Get("isGhostVehicle")) || truthy(h.Get("isTheoretical")) {
				continue
			}
			elapsed := (nowMsF - jsNumber(or(h.Get("lastSeen"), nowMsF))) / 1000
			if elapsed >= 0 && elapsed <= 90 && !hasID(vID) {
				known = append(known, O(
					"vehicleId", h.Get("vehicleId"),
					"tripId", "mataro_"+jsString(h.Get("vehicleId")),
					"lineId", h.Get("lineId"),
					"direction", h.Get("direction"),
					"lat", h.Get("lat"),
					"lon", h.Get("lon"),
					"latitude", h.Get("lat"),
					"longitude", h.Get("lon"),
					"isEstimated", true,
					"isRealTime", false,
					"timestamp", h.Get("lastSeen"),
				))
			}
		}
	}
	for _, b := range known {
		if d := b.Get("direction"); (isNullish(d) || d == "") && len(routes) > 1 {
			b.Set("direction", numToString(float64(t.matchVehicleToRouteIndex(b, routes))))
		}
	}

	dirIdx := 0
	if !isBoth {
		dirIdx = int(parseIntOr(direction, 0))
	}
	allDirKeys := []string{"0"}
	if len(routes) > 1 {
		allDirKeys = []string{"0", "1"}
	}
	physicalOn := func(dk string) []*Obj {
		var out []*Obj
		for _, b := range known {
			if jsString(b.Get("direction")) == dk && t.isPhysicalVehicle(b) {
				out = append(out, b)
			}
		}
		return out
	}

	totalScheduled := 0.0
	tripsByDir := map[string][]*activeTrip{"0": {}, "1": {}}
	for _, dk := range allDirKeys {
		s := getDirectionScheduleOn(lID, dk, dayType, "", dateMs)
		if s == nil || s.Departures == nil {
			continue
		}
		travelSec := travelSecOf(s)
		oppKey := "0"
		if dk == "0" {
			oppKey = "1"
		}
		oppS := getDirectionScheduleOn(lID, oppKey, dayType, "", dateMs)
		oppPhysical := physicalOn(oppKey)
		physThis := physicalOn(dk)
		var trips []*activeTrip
		foundLayover := false
		for _, depTime := range s.Departures {
			depSec := timeStringToSeconds(depTime)
			arrSec := depSec + travelSec
			hasDelayedLive := false
			for _, b := range physThis {
				if !b.IsUndef("totalProgress") && jsNumber(b.Get("totalProgress")) >= 60 {
					hasDelayedLive = true
					break
				}
			}
			if nowSec >= depSec && (nowSec < arrSec || (nowSec < arrSec+480 && hasDelayedLive)) {
				el := nowSec - depSec
				trips = append(trips, &activeTrip{depTime: depTime, depSec: depSec, arrSec: arrSec, elapsedSec: el,
					progress: math.Max(0.01, math.Min(0.99, el/travelSec))})
			} else if nowSec < depSec && !foundLayover {
				layoverStart := depSec - 600
				oppInTransit := false
				if oppS != nil && oppS.Departures != nil {
					oppTravel := travelSecOf(oppS)
					prevArr := math.NaN()
					for _, d := range oppS.Departures {
						a := timeStringToSeconds(d) + oppTravel
						if a <= depSec && a >= depSec-1200 {
							prevArr = a
						}
					}
					if prevArr != 0 && !math.IsNaN(prevArr) {
						layoverStart = math.Max(depSec-900, prevArr)
						prevDep := prevArr - oppTravel
						theo := (nowSec - prevDep) / oppTravel
						for _, b := range oppPhysical {
							tp := totalProgressOr(b, 50)
							if theo <= 1.20 && math.Abs(theo-tp/100) <= 0.35 && tp < 85 {
								oppInTransit = true
								break
							}
						}
					}
				}
				if nowSec >= layoverStart && !oppInTransit {
					foundLayover = true
					trips = append(trips, &activeTrip{depTime: depTime, depSec: depSec, arrSec: arrSec, isTerminalLayover: true})
				}
			}
		}
		if trips == nil {
			trips = []*activeTrip{}
		}
		tripsByDir[dk] = trips
		totalScheduled += float64(len(trips))
	}

	lineMaxFleet := getScheduledFleetRequirement(lID, dayType, nowSec, true, "")
	totalScheduled = math.Min(totalScheduled, lineMaxFleet)

	liveCount, drCount := 0.0, 0.0
	for _, b := range known {
		if t.isPhysicalVehicle(b) {
			if truthy(b.Get("isEstimated")) {
				drCount++
			} else {
				liveCount++
			}
		}
	}
	maxSyntheticForLine := math.Max(0, totalScheduled-(liveCount+drCount))

	var nd struct{ terminalBus, terminalGhost, lineCap, dirAllowance, colocated, noPosition float64 }
	unpairedByDir := map[string]float64{"0": 0, "1": 0}

	for _, dk := range allDirKeys {
		di := int(parseIntOr(dk, 0))
		raw, table, ok := t.resolveRoutePoly(routes, di)
		if !ok {
			continue
		}
		active := tripsByDir[dk]
		origin := raw[0]
		unmatched := 0.0
		for _, bus := range physicalOn(dk) {
			bl, bo, ok := validCoordPair(latOf(bus), lonOf(bus))
			if !ok {
				continue
			}
			dOrigin := distM(bl, bo, origin.Lat, origin.Lon)
			var layover *activeTrip
			for _, tr := range active {
				if tr.isTerminalLayover && !tr.paired {
					layover = tr
					break
				}
			}
			if layover != nil && dOrigin < 350 {
				layover.paired = true
				continue
			}
			snap := snapPointToPolyline(ptAny(bl, bo), raw)
			segDist := table.Cum[snap.Index] + distM(raw[snap.Index].Lat, raw[snap.Index].Lon, snap.Lat, snap.Lon)
			busProg := math.Max(0, math.Min(1, segDist/table.Total))
			best := -1
			minDiff := math.Inf(1)
			for i, tr := range active {
				if tr.paired || tr.isTerminalLayover {
					continue
				}
				diff := math.Abs(tr.progress - busProg)
				if diff < minDiff && diff <= 0.40 {
					minDiff = diff
					best = i
				}
			}
			if best != -1 {
				active[best].paired = true
			} else {
				unmatched++
			}
		}
		unpairedByDir[dk] = unmatched

		oppKey := "0"
		if dk == "0" {
			oppKey = "1"
		}
		oppPhysical := physicalOn(oppKey)
		claimed := map[string]bool{}
		sorted := append([]*activeTrip{}, active...)
		sort.SliceStable(sorted, func(i, j int) bool {
			return sorted[i].isTerminalLayover && !sorted[j].isTerminalLayover
		})
		for _, tr := range sorted {
			if tr.paired {
				continue
			}
			if tr.isTerminalLayover || tr.progress <= 0.20 {
				var incoming *Obj
				for _, b := range oppPhysical {
					if claimed[jsString(b.Get("vehicleId"))] {
						continue
					}
					bl, bo, ok := validCoordPair(latOf(b), lonOf(b))
					if !ok {
						continue
					}
					d := distM(origin.Lat, origin.Lon, bl, bo)
					near := d < 400
					atEnd := near
					if !b.IsUndef("totalProgress") {
						atEnd = jsNumber(b.Get("totalProgress")) >= 85
					}
					if atEnd && near {
						incoming = b
						break
					}
				}
				if incoming != nil {
					claimed[jsString(incoming.Get("vehicleId"))] = true
					tr.paired = true
					nd.terminalBus++
				}
			}
		}
	}

	type candidate struct {
		trip      *activeTrip
		dirKey    string
		dirIndex  int
		sched     *DirSchedule
		raw       []LatLon
		table     PolyTable
		maxForDir float64
		origin    LatLon
	}
	var cands []candidate
	for _, dk := range allDirKeys {
		di := int(parseIntOr(dk, 0))
		sched := getDirectionScheduleOn(lID, dk, dayType, "", dateMs)
		if sched == nil || len(sched.Departures) == 0 {
			continue
		}
		raw, table, ok := t.resolveRoutePoly(routes, di)
		if !ok {
			continue
		}
		active := tripsByDir[dk]
		synthable := func(tr *activeTrip) bool { return !tr.paired && (tr.isTerminalLayover || nowSec < tr.arrSec) }
		n := 0.0
		for _, tr := range active {
			if synthable(tr) {
				n++
			}
		}
		maxForDir := math.Max(0, n-unpairedByDir[dk])
		for _, tr := range active {
			if synthable(tr) {
				cands = append(cands, candidate{tr, dk, di, sched, raw, table, maxForDir, raw[0]})
			}
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		pi, pj := 0, 0
		if cands[i].trip.isTerminalLayover {
			pi = 1
		}
		if cands[j].trip.isTerminalLayover {
			pj = 1
		}
		if pi != pj {
			return pi < pj
		}
		return cands[i].trip.depSec < cands[j].trip.depSec
	})

	var synth []*Obj
	for ci, cand := range cands {
		if float64(len(synth)) >= maxSyntheticForLine {
			nd.lineCap += float64(len(cands) - ci)
			break
		}
		onDir := 0.0
		for _, b := range synth {
			if b.Get("direction") == cand.dirKey {
				onDir++
			}
		}
		if onDir >= cand.maxForDir {
			nd.dirAllowance++
			continue
		}
		trip, sched, raw := cand.trip, cand.sched, cand.raw
		var lat, lon, bearingV, totalProgress, speedKmh float64
		var statusText, formattedStatus, delayBadge string
		var fromStop, toStop, fromSeq, toSeq any
		allCurrent := append(append([]*Obj{}, known...), synth...)

		if trip.isTerminalLayover {
			lat = round6(cand.origin.Lat)
			lon = round6(cand.origin.Lon)
			bearingV = 0
			if len(raw) > 1 {
				bearingV = bearing(raw[0].Lat, raw[0].Lon, raw[1].Lat, raw[1].Lon)
				if math.IsNaN(bearingV) {
					bearingV = 0
				}
			}
			totalProgress = 0
			speedKmh = 0
			statusText = "🅿️ Capçalera / Regulació (Sortida: " + trip.depTime + ")"
			formattedStatus = "Sortida " + trip.depTime
			delayBadge = "⚡ Estimat (Regulant)"
			fromStop = or(sched.OriginStop.Get("name"), "Capçalera")
			toStop = "Sortida a les " + trip.depTime
			fromSeq, toSeq = 1.0, 2.0
			var clash *Obj
			for _, b := range allCurrent {
				bl, bo, ok := validCoordPair(latOf(b), lonOf(b))
				if !ok {
					continue
				}
				if distM(lat, lon, bl, bo) < 150 {
					clash = b
					break
				}
			}
			if clash != nil {
				if t.isPhysicalVehicle(clash) {
					nd.terminalBus++
				} else {
					nd.terminalGhost++
				}
				continue
			}
		} else {
			tbl := cand.table
			pt, ptBearing, ok := pointAtDistance(raw, &tbl, trip.progress*cand.table.Total)
			if !ok {
				nd.noPosition++
				continue
			}
			lat = round6(pt.Lat)
			lon = round6(pt.Lon)
			bearingV = ptBearing
			if math.IsNaN(bearingV) {
				bearingV = 0
			}
			totalProgress = jsRound(trip.progress * 100)
			speedKmh = 20
			statusText = "⚡ Posició estimada segons horari (Sortida: " + trip.depTime + ")"
			formattedStatus = "Teòric (" + trip.depTime + ")"
			delayBadge = "⚡ Estimat (sense GPS)"
			var stopsForDir []*Obj
			if cand.dirIndex < len(allDirections) && truthy(asObj(allDirections[cand.dirIndex]).Get("stops")) {
				stopsForDir = stopsList(asObj(allDirections[cand.dirIndex]).Get("stops"))
			} else if sched.StopsRaw != nil {
				stopsForDir = stopsList(any(sched.StopsRaw))
			}
			along := trip.progress * tbl.Total
			seg := t.findSegmentOnPass(lat, lon, stopsForDir, raw, tbl.Cum, along, hasPassBeside(LatLon{lat, lon}, along, raw, tbl.Cum))
			fromStop, toStop = seg.Get("fromStop"), seg.Get("toStop")
			fromSeq, toSeq = seg.Get("fromSeq"), seg.Get("toSeq")

			nearSame, nearCross := math.Inf(1), math.Inf(1)
			for _, ex := range allCurrent {
				el, eo, ok := validCoordPair(latOf(ex), lonOf(ex))
				if !ok {
					continue
				}
				d := distM(lat, lon, el, eo)
				if jsString(ex.Get("direction")) == cand.dirKey {
					if d < nearSame {
						nearSame = d
					}
				} else if d < nearCross {
					nearCross = d
				}
			}
			if nearSame < ghostOverlapSameDirM || nearCross < ghostOverlapCrossDirM {
				held := t.wasGhostDrawnRecently(lID+"|"+cand.dirKey+"|"+trip.depTime) &&
					(nearSame < ghostReleaseSameDirM || nearCross < ghostReleaseCrossDirM)
				if !held {
					nd.colocated++
					continue
				}
			}
		}

		depClean := strings.Replace(trip.depTime, ":", "", 1)
		vID := "EST_" + lID + "_" + cand.dirKey + "_" + depClean
		t.markGhostDrawn(lID + "|" + cand.dirKey + "|" + trip.depTime)
		lineName := any(sched.LineName)
		if sched.LineName == "" {
			lineName = "Línia " + lID
		}
		delayFmt := "Horari teòric"
		if trip.isTerminalLayover {
			delayFmt = "A l'hora"
		}
		synth = append(synth, O(
			"tripId", "mataro_ghost_"+lID+"_"+cand.dirKey+"_"+depClean,
			"vehicleId", vID,
			"lineId", lID,
			"lineName", lineName,
			"direction", cand.dirKey,
			"directionName", sched.DirectionName,
			"origin", or(sched.OriginStop.Get("name"), ""),
			"destination", or(sched.TerminalStop.Get("name"), sched.DirectionName),
			"lat", lat,
			"lon", lon,
			"latitude", lat,
			"longitude", lon,
			"bearing", bearingV,
			"compass", getCompassDirection(bearingV),
			"speedKmh", speedKmh,
			"delayMins", 0.0,
			"delayFormatted", delayFmt,
			"delayBadgeText", delayBadge,
			"departureTime", trip.depTime,
			"isEstimated", true,
			"isRealTime", false,
			"isGhostVehicle", true,
			"isTerminalLayover", trip.isTerminalLayover,
			"statusText", statusText,
			"formattedStatus", formattedStatus,
			"recordedAt", isoString(dateMs),
			"timestamp", nowMsF,
			"fromStop", fromStop,
			"toStop", toStop,
			"fromSeq", fromSeq,
			"toSeq", toSeq,
			"totalProgress", totalProgress,
			"propulsion", nil,
			"isElectric", false,
			"isHybrid", false,
			"propulsionBadge", "🕒 Horari Teòric",
			"propulsionIcon", "⚡",
			"propulsionClass", "estimated",
			"modelName", "Flota Mataró Bus (Sense GPS)",
		))
	}

	var synthetic []*Obj
	if isBoth {
		synthetic = synth
	} else {
		want := numToString(float64(dirIdx))
		for _, b := range synth {
			if jsString(b.Get("direction")) == want {
				synthetic = append(synthetic, b)
			}
		}
	}
	notDrawn := func() *Obj {
		return O("terminal_bus", nd.terminalBus, "terminal_ghost", nd.terminalGhost, "line_cap", nd.lineCap,
			"direction_allowance", nd.dirAllowance, "colocated", nd.colocated, "no_position", nd.noPosition)
	}
	coverage := func(live, eff float64) float64 {
		if eff > 0 {
			return math.Min(100, jsRound(live/eff*100))
		}
		return 100
	}
	var fleetStatus *Obj
	if isBoth {
		eff := math.Min(lineMaxFleet, totalScheduled)
		fleetStatus = O(
			"scheduledVehicles", eff,
			"scheduledBuses", math.Max(0, eff-nd.terminalBus),
			"notDrawn", notDrawn(),
			"liveGpsVehicles", liveCount,
			"estimatedVehicles", float64(len(synth))+drCount,
			"deadReckonedVehicles", drCount,
			"fleetCoveragePct", coverage(liveCount, eff),
		)
	} else {
		dk := numToString(float64(dirIdx))
		phys := physicalOn(dk)
		liveOn := 0.0
		for _, b := range phys {
			if !truthy(b.Get("isEstimated")) {
				liveOn++
			}
		}
		dr := float64(len(phys)) - liveOn
		eff := float64(len(tripsByDir[dk]))
		fleetStatus = O(
			"scheduledVehicles", eff,
			"scheduledBuses", math.Max(0, eff-nd.terminalBus),
			"notDrawn", notDrawn(),
			"liveGpsVehicles", liveOn,
			"estimatedVehicles", float64(len(synthetic))+dr,
			"deadReckonedVehicles", dr,
			"fleetCoveragePct", coverage(liveOn, eff),
		)
	}
	return synthetic, fleetStatus
}
