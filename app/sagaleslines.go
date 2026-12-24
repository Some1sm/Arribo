package main

// Sagalés' buses, boards and notices, as the website shows them.

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// sagalesLineBuses builds the live GPS vehicle objects for /api/line/sagales:<code>.
func sagalesLineBuses(code, direction string, now time.Time) (buses []any, stale int) {
	buses = []any{}
	p := sagalesLive.Load()
	if p == nil {
		return buses, 0
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	routeIDs := p.routesForCodeLocked(code)
	if len(routeIDs) == 0 {
		return buses, 0
	}
	nowMs := now.UnixMilli()
	ref := sagalesAgencyID + ":" + code
	seenVeh := map[string]bool{}
	for _, routeID := range routeIDs {
		for d := 0; d < 2; d++ {
			dirStr := strconv.Itoa(d)
			if direction != "both" && direction != "" && direction != dirStr {
				continue
			}
			for _, b := range p.dirBusesLocked(routeID, d) {
				if b.VehicleID != "" && seenVeh[b.VehicleID] {
					continue
				}
				if b.ObservedMs <= 0 {
					stale++
					continue
				}
				ageSec := math.Max(0, float64(nowMs-b.ObservedMs)/1000)
				if ageSec > sagalesStaleSec {
					stale++
					continue
				}
				if b.VehicleID != "" {
					seenVeh[b.VehicleID] = true
				}
				var delayMins any = nil
				var delaySec any = nil
				if b.DelaySec != nil {
					delaySec = float64(*b.DelaySec)
					delayMins = math.Round(float64(*b.DelaySec) / 60)
				}
				status, badge := busDelayLabelAny(delayMins)
				buses = append(buses, b.tellAhead(O(
					"id", sagalesAgencyID+":"+b.VehicleID,
					"agencyId", sagalesAgencyID,
					"agency", sagalesOperator.Name,
					"mode", "bus",
					"vehicleId", b.VehicleID,
					"label", b.LineCode+"-"+b.VehicleID,
					"lineId", ref,
					"lineCode", b.LineCode,
					"direction", dirStr,
					"destination", strOrNil(b.Headsign),
					"tripId", strOrNil(b.TripID),
					"lat", b.Lat,
					"lon", b.Lon,
					"latitude", b.Lat,
					"longitude", b.Lon,
					"bearing", sagalesBearing(b.Bearing, false),
					"speed", b.Speed,
					"stopId", strOrNil(b.StopID),
					"stopName", strOrNil(b.StopName),
					"toStop", strOrNil(b.StopName),
					"currentStatus", strOrNil(b.Status),
					"observedAt", float64(b.ObservedMs),
					"ageSec", math.Round(ageSec),
					"stale", false,
					"isRealTime", true,
					"isEstimated", false,
					"isTheoretical", false,
					"isGhostVehicle", false,
					"positionSource", "sagales_gps_unofficial",
					"unofficial", true,
					"delaySec", delaySec,
					"delayMins", delayMins,
					"delayMinutes", delayMins,
					"delayStatus", status,
					"delayBadgeText", badge,
					"delayFormatted", badge,
					"delaySource", "sagales_unofficial",
					"delayDiscarded", false,
					"attribution", sagalesAttribution,
				), now))
			}
		}
	}
	return buses, stale
}

// sagalesAllVehicles returns all live GPS Sagalés buses across all followed
// lines for the homepage network map, optionally filtered to box.
func sagalesAllVehicles(now time.Time, box *trainBox) []any {
	p := sagalesLive.Load()
	if p == nil {
		return nil
	}
	prec := cachedBusCatalogPrecedence()
	p.mu.RLock()
	defer p.mu.RUnlock()
	nowMs := now.UnixMilli()
	var out []any
	for _, routeID := range p.lineIDs {
		lm := p.lines[routeID]
		if lm != nil && prec.isSuppressed(sagalesAgencyID, lm.Code) {
			continue
		}
		color := "#007a5a"
		textColor := "#ffffff"
		lineName := ""
		if lm != nil {
			if lm.Color != "" {
				color = lm.Color
			}
			if lm.TextColor != "" {
				textColor = lm.TextColor
			}
			lineName = lm.Name
		}
		for d := 0; d < 2; d++ {
			dirStr := strconv.Itoa(d)
			for _, b := range p.dirBusesLocked(routeID, d) {
				if b.LineCode != "" && prec.isSuppressed(sagalesAgencyID, b.LineCode) {
					continue
				}
				if !box.has(b.Lat, b.Lon) {
					continue
				}
				if b.ObservedMs <= 0 {
					continue
				}
				ageSec := math.Max(0, float64(nowMs-b.ObservedMs)/1000)
				if ageSec > sagalesStaleSec {
					continue
				}
				ref := sagalesAgencyID + ":" + b.LineCode
				out = append(out, b.tellAhead(O(
					"id", sagalesAgencyID+":"+b.VehicleID,
					"agencyId", sagalesAgencyID,
					"agency", sagalesOperator.Name,
					"mode", "bus",
					"vehicleId", b.VehicleID,
					"vehicleRef", b.VehicleID,
					"label", b.LineCode+"-"+b.VehicleID,
					"lineId", ref,
					"lineCode", b.LineCode,
					"lineRef", ref,
					"lineName", strOrNil(lineName),
					"color", color,
					"textColor", textColor,
					"direction", dirStr,
					"directionId", dirStr,
					"destination", strOrNil(b.Headsign),
					"lat", jsRound(b.Lat*1e6)/1e6, "lon", jsRound(b.Lon*1e6)/1e6,
					"latitude", jsRound(b.Lat*1e6)/1e6, "longitude", jsRound(b.Lon*1e6)/1e6,
					"bearing", sagalesBearing(b.Bearing, true),
					"stopName", strOrNil(b.StopName),
					"currentStatus", strOrNil(b.Status),
					"isEstimated", false,
					"isRealTime", true,
					"isTheoretical", false,
					"isGhostVehicle", false,
					"positionSource", "sagales_gps_unofficial",
					"predictionAgeSec", math.Round(ageSec),
					"ageSec", math.Round(ageSec),
					"delayMins", nil,
					"stale", false,
					"attribution", sagalesAttribution,
				), now))
			}
		}
	}
	return out
}

// sagalesVehicleCounts counts live GPS Sagalés buses across all followed lines
// without allocating per-vehicle *Obj maps.
func sagalesVehicleCounts(now time.Time, box *trainBox) feedVehicleCounts {
	p := sagalesLive.Load()
	if p == nil {
		return feedVehicleCounts{}
	}
	prec := cachedBusCatalogPrecedence()
	p.mu.RLock()
	defer p.mu.RUnlock()
	nowMs := now.UnixMilli()
	var c feedVehicleCounts
	for _, routeID := range p.lineIDs {
		if lm := p.lines[routeID]; lm != nil && prec.isSuppressed(sagalesAgencyID, lm.Code) {
			continue
		}
		for d := 0; d < 2; d++ {
			for _, b := range p.dirBusesLocked(routeID, d) {
				if b.LineCode != "" && prec.isSuppressed(sagalesAgencyID, b.LineCode) {
					continue
				}
				if !box.has(b.Lat, b.Lon) {
					continue
				}
				if b.ObservedMs <= 0 {
					continue
				}
				ageSec := math.Max(0, float64(nowMs-b.ObservedMs)/1000)
				if ageSec > sagalesStaleSec {
					continue
				}
				c.Total++
				c.LiveGps++
			}
		}
	}
	return c
}

// sagalesStopDepartures builds the stop departure board for a Sagalés stop.
func sagalesStopDepartures(stop rtLineStop, code, direction string, now time.Time) *Obj {
	deps := []any{}
	p := sagalesLive.Load()
	if p != nil {
		p.mu.RLock()
		routeIDs := p.routesForCodeLocked(code)
		var list []sagalesStopPred
		for _, routeID := range routeIDs {
			list = append(list, p.preds[routeID][stop.ID]...)
		}
		p.mu.RUnlock()
		nowMs := now.UnixMilli()
		for i := range list {
			list[i] = list[i].at(nowMs)
		}
		sort.SliceStable(list, func(i, j int) bool { return list[i].ArriveMs < list[j].ArriveMs })
		for _, pr := range list {
			dirStr := strconv.Itoa(pr.DirID)
			if direction != "" && direction != "both" && dirStr != direction {
				continue
			}
			mins := math.Floor(float64(pr.ArriveMs-nowMs) / 60000)
			if mins < 0 {
				continue
			}
			var delayMins any = nil
			if pr.DelaySec != nil {
				delayMins = math.Round(float64(*pr.DelaySec) / 60)
			}
			status, badge := busDelayLabelAny(delayMins)
			if !pr.RealTime {
				status, badge = "scheduled", "Horari"
			}
			hhmm := time.UnixMilli(pr.ArriveMs).In(madrid).Format("15:04")
			deps = append(deps, O(
				"tripId", strOrNil(pr.TripID),
				"vehicleId", strOrNil(pr.VehicleID),
				"destination", strOrNil(pr.Headsign),
				"direction", dirStr,
				"departureTime", hhmm,
				"scheduledTime", time.UnixMilli(pr.aimedMs()).In(madrid).Format("15:04"),
				"aimedIso", isoString(pr.aimedMs()),
				"expectedIso", isoString(pr.ArriveMs),
				"minutesAway", mins,
				"delayMins", delayMins,
				"delayMinutes", delayMins,
				"delayStatus", status,
				"delayBadgeText", badge,
				"delaySource", "sagales_unofficial",
				"delayDiscarded", false,
				"isRealTime", pr.RealTime,
				"isEstimated", false,
				"isTheoretical", !pr.RealTime,
				"isCancelled", false,
				"unofficial", true,
				"platform", nil,
				"platformSource", nil,
				"platformChanged", false,
				"scheduledPlatform", nil,
			))
			if len(deps) >= railDepShown {
				break
			}
		}
	}
	return O(
		"stop", O("id", stop.ID, "name", stop.Name, "lat", stop.Lat, "lon", stop.Lon, "agencyId", sagalesAgencyID),
		"departures", deps,
		"windowMinutes", float64(railDepWindowSec/60),
		"source", "sagales_unofficial",
		"unofficial", true,
		"attribution", sagalesAttribution,
	)
}

// sagalesAlertsFor adds the active alerts parsed from Sagalés real-time-bus
// schedule.incidencies.
func sagalesAlertsFor(list *noticeList, agencyID, line string) {
	if agencyID != "" && agencyID != sagalesAgencyID {
		return
	}
	p := sagalesLive.Load()
	if p == nil {
		return
	}
	want := strings.ToUpper(strings.TrimSpace(line))
	p.mu.RLock()
	defer p.mu.RUnlock()
	seen := map[string]bool{}
	var targets []*sagalesLineMeta
	if want != "" {
		for _, id := range p.routesForCodeLocked(want) {
			if lm := p.lines[id]; lm != nil {
				targets = append(targets, lm)
			}
		}
	} else {
		for _, id := range p.lineIDs {
			if lm := p.lines[id]; lm != nil && sagalesLineStopCount(lm) > 0 {
				targets = append(targets, lm)
			}
		}
	}
	for _, lm := range targets {
		for d := 0; d < 2; d++ {
			dm := lm.Dirs[d]
			if dm == nil {
				continue
			}
			for _, a := range dm.Alerts {
				if seen[a.ID] {
					continue
				}
				seen[a.ID] = true
				list.add(&a, sagalesAgencyID)
			}
		}
	}
}
