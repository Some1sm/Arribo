package main

import "strings"

// ---------------------------------------------------------------- harmonizers

func standardizeVehicle(raw any) *Obj {
	v := spreadCopy(raw)
	rawDelay := v.Get("delayMinutes")
	if isUndef(rawDelay) {
		rawDelay = v.Get("delayMins")
	}
	delay := 0.0
	if n := jsNumber(rawDelay); isFinite(n) {
		delay = n
	}
	v.Set("delayMinutes", delay)
	v.Set("delayMins", delay)

	var isReal bool
	switch {
	case !v.IsUndef("isRealTime"):
		isReal = truthy(v.Get("isRealTime"))
	case !v.IsUndef("isRealtime"):
		isReal = truthy(v.Get("isRealtime"))
	default:
		isReal = !truthy(v.Get("isEstimated"))
	}
	v.Set("isRealTime", isReal)
	v.Set("isRealtime", isReal)

	rawSpeed := v.Get("speedKmh")
	if isUndef(rawSpeed) {
		rawSpeed = v.Get("speed")
	}
	speed := 0.0
	if n := jsNumber(rawSpeed); isFinite(n) {
		speed = n
	}
	v.Set("speedKmh", speed)
	v.Set("speed", speed)

	if truthy(v.Get("isGhostVehicle")) || (truthy(v.Get("vehicleId")) && strings.HasPrefix(jsString(v.Get("vehicleId")), "EST_")) {
		v.Set("isGhostVehicle", true)
		v.Set("isEstimated", true)
		v.Set("isRealTime", false)
		v.Set("isRealtime", false)
		if !truthy(v.Get("delayBadgeText")) {
			v.Set("delayBadgeText", "⚡ Estimat (sense GPS)")
		}
		if !truthy(v.Get("delayFormatted")) {
			v.Set("delayFormatted", "Horari teòric")
		}
		if !truthy(v.Get("statusText")) {
			v.Set("statusText", "⚡ Vehicle estimat segons horari oficial (sense GPS)")
		}
	}

	if v.IsUndef("lat") {
		if n := jsNumber(v.Get("latitude")); isFinite(n) {
			v.Set("lat", n)
		}
	}
	if v.IsUndef("lon") {
		if n := jsNumber(v.Get("longitude")); isFinite(n) {
			v.Set("lon", n)
		}
	}
	if n := jsNumber(v.Get("lat")); isFinite(n) {
		v.Set("latitude", n)
	}
	if n := jsNumber(v.Get("lon")); isFinite(n) {
		v.Set("longitude", n)
	}

	if !truthy(v.Get("lastUpdate")) {
		lu := v.Get("recordedAt")
		if !truthy(lu) {
			lu = isoString(nowMs())
		}
		v.Set("lastUpdate", lu)
	}

	if v.IsUndef("isElectric") {
		fleet := getVehicleFleetInfo(or(v.Get("vehicleId"), v.Get("tripId")))
		v.Set("propulsion", fleet.Get("propulsion"))
		v.Set("isElectric", fleet.Get("isElectric"))
		v.Set("isHybrid", fleet.Get("isHybrid"))
		v.Set("propulsionBadge", fleet.Get("propulsionBadge"))
		v.Set("propulsionIcon", fleet.Get("badgeIcon"))
		v.Set("propulsionClass", fleet.Get("badgeClass"))
		v.Set("modelName", fleet.Get("modelName"))
		v.Set("isAccessible", fleet.Get("isAccessible"))
	}
	return v
}

func mapStandardize(list []any) []any {
	out := make([]any, len(list))
	for i, x := range list {
		out[i] = standardizeVehicle(x)
	}
	return out
}

func harmonizeDeparture(dep any) *Obj {
	d := spreadCopy(dep)
	rawDelay := d.Get("delayMinutes")
	if isUndef(rawDelay) {
		rawDelay = d.Get("delayMins")
	}
	delay := 0.0
	if n := jsNumber(rawDelay); isFinite(n) {
		delay = jsRound(n)
	}
	d.Set("delayMinutes", delay)
	d.Set("delayMins", delay)

	rt := d.Get("isRealTime")
	if isUndef(rt) {
		rt = d.Get("isRealtime")
	}
	isRealTime := truthy(rt)
	d.Set("isRealTime", isRealTime)
	d.Set("isRealtime", isRealTime)

	if !truthy(d.Get("delayStatus")) {
		ev := computeDelayStatus(delay, isRealTime, O(
			"scheduledTime", or(d.Get("scheduledTime"), d.Get("departureTime")),
			"isFirstOfDay", truthy(d.Get("isFirstOfDay")),
			"isNextService", truthy(d.Get("isNextService")),
			"isPassed", truthy(d.Get("isPassed")),
			"isEstimated", truthy(d.Get("isEstimated")),
			"isRegulating", truthy(d.Get("isRegulating")),
			"isOriginRegulating", truthy(d.Get("isOriginRegulating")),
			"originTerminalName", d.Get("originTerminalName"),
			"originDepartureTime", d.Get("originDepartureTime"),
		))
		d.Set("delayStatus", ev.Get("delayStatus"))
		if !truthy(d.Get("delayBadgeText")) {
			d.Set("delayBadgeText", ev.Get("delayBadgeText"))
		}
		if !truthy(d.Get("delayFormatted")) {
			d.Set("delayFormatted", ev.Get("delayFormatted"))
		}
		if !truthy(d.Get("comparisonText")) {
			d.Set("comparisonText", ev.Get("comparisonText"))
		}
	}
	if !truthy(d.Get("formattedStatus")) {
		d.Set("formattedStatus", formatCountdownStatus(d.Get("minutesAway")))
	}
	return d
}

func mapHarmonize(list []any) []any {
	out := make([]any, len(list))
	for i, x := range list {
		out[i] = harmonizeDeparture(x)
	}
	return out
}

func (s *Server) harmonizeDeparturesEnvelope(data any, lineID any) any {
	o, ok := data.(*Obj)
	if !ok || o == nil {
		return data
	}
	stopRaw := or(o.Get("stop"), O())
	stopID := or(or(o.Get("stopId"), field(stopRaw, "id")), nil)
	stopName := or(or(o.Get("stopName"), field(stopRaw, "name")), "")
	departures := []any{}
	if arr, ok := o.Get("departures").([]any); ok {
		departures = mapHarmonize(arr)
	}
	stop := O(
		"id", or(field(stopRaw, "id"), stopID),
		"code", or(field(stopRaw, "code"), stopID),
		"name", stopName,
		"zone", or(field(stopRaw, "zone"), "Mataró Urbà"),
	)
	if v := field(stopRaw, "lat"); !isUndef(v) {
		stop.Set("lat", v)
	} else if v := field(stopRaw, "latitude"); isNumberValue(v) {
		stop.Set("lat", v)
	}
	if v := field(stopRaw, "lon"); !isUndef(v) {
		stop.Set("lon", v)
	} else if v := field(stopRaw, "longitude"); isNumberValue(v) {
		stop.Set("lon", v)
	}
	out := o.Clone()
	out.Set("lineId", or(o.Get("lineId"), jsString(or(lineID, ""))))
	out.Set("stopId", stopID)
	out.Set("stopName", stopName)
	out.Set("stop", stop)
	out.Set("departures", departures)
	if isNumberValue(o.Get("totalDepartures")) {
		out.Set("totalDepartures", o.Get("totalDepartures"))
	} else {
		out.Set("totalDepartures", float64(len(departures)))
	}
	if truthy(o.Get("calendarInfo")) {
		out.Set("calendarInfo", o.Get("calendarInfo"))
	} else {
		out.Set("calendarInfo", s.calendarInfo())
	}
	out.Set("lastUpdated", or(o.Get("lastUpdated"), isoString(nowMs())))
	return out
}

func (s *Server) harmonizeTargetEta(data any, direction any) any {
	o, ok := data.(*Obj)
	if !ok || o == nil {
		return data
	}
	tsRaw := or(o.Get("targetStop"), O())
	coords := field(tsRaw, "coords")
	tsLat := field(tsRaw, "lat")
	if isUndef(tsLat) {
		tsLat = Undefined
		if truthy(coords) {
			tsLat = field(coords, "lat")
		}
	}
	tsLon := field(tsRaw, "lon")
	if isUndef(tsLon) {
		tsLon = Undefined
		if truthy(coords) {
			tsLon = field(coords, "lon")
		}
	}
	nested := spreadCopy(or(coords, O()))
	if !isUndef(tsLat) {
		nested.Set("lat", tsLat)
	}
	if !isUndef(tsLon) {
		nested.Set("lon", tsLon)
	}
	targetStop := spreadCopy(tsRaw)
	if !isUndef(tsLat) {
		targetStop.Set("lat", tsLat)
	}
	if !isUndef(tsLon) {
		targetStop.Set("lon", tsLon)
	}
	if !nested.IsUndef("lat") || !nested.IsUndef("lon") {
		targetStop.Set("coords", nested)
	}
	var upcoming []any
	if arr, ok := o.Get("upcomingDepartures").([]any); ok {
		upcoming = arr
	} else if arr, ok := o.Get("allDepartures").([]any); ok {
		upcoming = arr
	} else {
		upcoming = []any{}
	}
	allDepartures := upcoming
	if arr, ok := o.Get("allDepartures").([]any); ok {
		allDepartures = arr
	}
	out := o.Clone()
	out.Set("targetStop", targetStop)
	if !o.IsUndef("direction") {
		out.Set("direction", jsString(o.Get("direction")))
	} else {
		out.Set("direction", jsString(or(direction, "0")))
	}
	out.Set("directionName", or(o.Get("directionName"), nil))
	if truthy(o.Get("nextBus")) {
		out.Set("nextBus", harmonizeDeparture(o.Get("nextBus")))
	} else {
		out.Set("nextBus", nil)
	}
	out.Set("upcomingDepartures", mapHarmonize(upcoming))
	out.Set("allDepartures", mapHarmonize(allDepartures))
	if truthy(o.Get("calendarInfo")) {
		out.Set("calendarInfo", o.Get("calendarInfo"))
	} else {
		out.Set("calendarInfo", s.calendarInfo())
	}
	out.Set("serviceStatus", or(o.Get("serviceStatus"), nil))
	out.Set("lastUpdated", or(o.Get("lastUpdated"), isoString(nowMs())))
	return out
}
