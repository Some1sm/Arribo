package main

// SIRI SOAP vehicle and stop arrival XML parsers and query helpers.

import (
	"errors"
	"math"
	"sort"
	"strings"
	"unicode/utf8"
)

// getLiveVehicles is the line's vehicle list (lineRef "" = all lines).
func (c *SiriClient) getLiveVehicles(lineRef string) (*[]any, error) {
	if err := assertSafeRef(lineRef, "lineRef"); err != nil {
		return nil, err
	}
	key := "veh_" + lineRef
	cached := c.cache[key]
	now := float64(nowMs())
	if cached != nil && now-cached.ts < c.cacheTtlMs {
		return cached.data, nil
	}
	if f := c.inflight[key]; f != nil {
		c.w.await(func() { <-f.done })
		return f.val, nil
	}
	if c.isCircuitOpen() {
		if cached != nil && now-cached.ts < c.staleFallbackTtlMs {
			return c.staleVehicles(cached), nil
		}
		return emptyArr(), nil
	}
	if c.rpc != nil {
		return c.coalesce(key, func() *[]any {
			var res any
			var err error
			rpc := c.rpc
			c.w.await(func() { res, err = rpc("getMataroLiveVehicles", O("lineRef", lineRef)) })
			if err != nil {
				c.recordFailure(err.Error())
			} else if arr, ok := res.([]any); ok {
				c.recordSuccess("vehicles")
				p := &arr
				c.setCache(key, &siriCacheEntry{ts: float64(nowMs()), data: p})
				return p
			}
			if cached != nil && now-cached.ts < c.staleFallbackTtlMs {
				return c.staleVehicles(cached)
			}
			return emptyArr()
		}), nil
	}
	return c.coalesce(key, func() *[]any {
		ts := isoString(nowMs())
		envelope := `<?xml version="1.0" encoding="utf-8"?>
<soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/" xmlns:tem="http://tempuri.org/" xmlns:siri="http://www.siri.org.uk/siri">
  <soapenv:Header/>
  <soapenv:Body>
    <tem:GetVehicleMonitoring>
      <tem:request>
        <ServiceRequestInfo>
          <siri:RequestTimestamp>` + ts + `</siri:RequestTimestamp>
          <siri:AccountId>` + xmlEscape(c.accountID) + `</siri:AccountId>
          <siri:AccountKey>` + xmlEscape(c.accountKey) + `</siri:AccountKey>
        </ServiceRequestInfo>
        <Request version="2.0">
          <siri:RequestTimestamp>` + ts + `</siri:RequestTimestamp>
          <siri:VehicleMonitoringRef></siri:VehicleMonitoringRef>
          <siri:LineRef>` + xmlEscape(lineRef) + `</siri:LineRef>
        </Request>
      </tem:request>
    </tem:GetVehicleMonitoring>
  </soapenv:Body>
</soapenv:Envelope>`
		vehicles, err := c.parseVehicles(lineRef, ts, envelope)
		if err != nil {
			c.noteError(err)
			c.recordFailure(err.Error())
			c.logTransport("GetVehicleMonitoring", lineRef, err.Error())
			if cached != nil && float64(nowMs())-cached.ts < c.staleFallbackTtlMs {
				return c.staleVehicles(cached)
			}
			return emptyArr()
		}
		c.recordSuccess("vehicles")
		p := &vehicles
		c.setCache(key, &siriCacheEntry{ts: float64(nowMs()), data: p})
		return p
	}), nil
}

func (c *SiriClient) parseVehicles(lineRef, ts, envelope string) ([]any, error) {
	status, body, err := c.soapRoundTrip("GetVehicleMonitoring", envelope)
	if err != nil {
		return nil, err
	}
	cls := c.classifyDelivery(status, body, "VehicleMonitoringDelivery")
	if !cls.ok {
		c.lastError = cls.err
		return nil, errors.New("SIRI " + cls.err)
	}
	c.vehicleDeliveryStatus = cls.statusFlag
	c.lastError = nil

	vehicles := []any{}
	for _, am := range reFindAll(reSiriActivity, body, true) {
		item := am.g(1)
		latRaw, hasLat := c.extractTag(item, "Latitude")
		lonRaw, hasLon := c.extractTag(item, "Longitude")
		lat, lon := math.NaN(), math.NaN()
		if hasLat {
			lat = parseFloatJS(latRaw)
		}
		if hasLon {
			lon = parseFloatJS(lonRaw)
		}
		valid := c.isValidMataroCoord(lat, lon)
		if !valid && (hasLat || hasLon) {
			c.rejectedFixes++
		}
		line := tagS(c.extractTag(item, "LineRef"))
		if line == "" {
			line = lineRef
		}
		lineName := tagS(c.extractTag(item, "PublishedLineName"))
		dirName := tagS(c.extractTag(item, "DirectionName"))
		origin := tagS(c.extractTag(item, "OriginName"))
		dest := tagS(c.extractTag(item, "DestinationName"))
		vehRef := tagS(c.extractTag(item, "VehicleRef"))
		if vehRef == "" {
			vehRef = "Bus"
		}
		bearingS := tagS(c.extractTag(item, "Bearing"))
		if bearingS == "" {
			bearingS = "0"
		}
		bearing := parseIntJS(bearingS)
		velRaw, hasVel := c.extractTag(item, "Velocity")
		velocity := math.NaN()
		if hasVel {
			velocity = parseFloatJS(velRaw)
		}
		hasSpeed := isFinite(velocity) && velocity >= 0
		var speedKmh any
		if hasSpeed {
			speedKmh = jsRound(velocity * 3.6)
		}
		delayRaw, hasDelayTag := c.extractTag(item, "Delay")
		delayMins := math.NaN()
		if hasDelayTag {
			delayMins = c.parseDurationMinutes(delayRaw)
		}
		hasDelay := isFinite(delayMins)
		recRaw, hasRec := c.extractTag(item, "RecordedAtTime")
		recordedAt := ts
		if hasRec && recRaw != "" {
			recordedAt = recRaw
		}
		var recArg any
		if hasRec {
			recArg = recRaw
		}
		observedAt := c.observationTimestamp(recArg)
		if !valid {
			continue
		}
		var delayV any
		var delayFmt string
		if hasDelay {
			delayV = delayMins
			switch {
			case delayMins > 0:
				delayFmt = "+" + numToString(delayMins) + " min retard"
			case delayMins < 0:
				delayFmt = numToString(delayMins) + " min avançat"
			default:
				delayFmt = "Puntual"
			}
		} else {
			delayFmt = "Sense dades de retard"
		}
		vehicles = append(vehicles, O(
			"vehicleId", vehRef,
			"lineId", line,
			"lineName", lineName,
			"directionName", dirName,
			"origin", origin,
			"destination", dest,
			"lat", jsRound(lat*1000000)/1000000,
			"lon", jsRound(lon*1000000)/1000000,
			"bearing", math.Mod(bearing+360, 360),
			"speedKmh", speedKmh,
			"hasSpeed", hasSpeed,
			"delayMins", delayV,
			"hasDelay", hasDelay,
			"delayFormatted", delayFmt,
			"recordedAt", recordedAt,
			"isEstimated", false,
			"freshness", O("source", "live", "fetchedAt", float64(nowMs()), "observedAt", observedAt),
			"timestamp", float64(nowMs()),
		))
	}
	return vehicles, nil
}

func (c *SiriClient) normalizeStopId(stopID string) string {
	if stopID == "" {
		return ""
	}
	s := jsTrim(stopID)
	n := parseIntJS(s)
	if !math.IsNaN(n) && n > 0 && n < 1000 {
		return numToString(1000 + n)
	}
	return s
}

// getStopArrivals is the stop's countdown list. bypassCache and direct are
// the source's options.
func (c *SiriClient) getStopArrivals(stopID, lineRef string) ([]any, error) {
	p, err := c.getStopArrivalsOpt(stopID, lineRef, false, false)
	if err != nil {
		return nil, err
	}
	return *p, nil
}

func (c *SiriClient) getStopArrivalsOpt(stopID, lineRef string, bypassCache, direct bool) (*[]any, error) {
	norm := c.normalizeStopId(stopID)
	if err := assertSafeRef(norm, "stopId"); err != nil {
		return nil, err
	}
	if err := assertSafeRef(lineRef, "lineRef"); err != nil {
		return nil, err
	}
	key := "stop_" + norm + "_" + lineRef
	cached := c.cache[key]
	now := float64(nowMs())
	if !bypassCache && cached != nil && now-cached.ts < c.cacheTtlMs {
		return cached.data, nil
	}
	if !bypassCache {
		if f := c.inflight[key]; f != nil {
			c.w.await(func() { <-f.done })
			return f.val, nil
		}
	}
	if c.isCircuitOpen() {
		if cached != nil && now-cached.ts < c.staleFallbackTtlMs {
			return c.staleArrivals(cached), nil
		}
		return emptyArr(), nil
	}
	runOrCoalesce := func(fn func() *[]any) *[]any {
		if bypassCache {
			return fn()
		}
		return c.coalesce(key, fn)
	}
	if !direct && c.rpc != nil {
		return runOrCoalesce(func() *[]any {
			var res any
			var err error
			rpc := c.rpc
			c.w.await(func() {
				res, err = rpc("getMataroStopArrivals", O("stopId", norm, "lineRef", lineRef, "bypassCache", bypassCache))
			})
			if err != nil {
				c.noteError(err)
				c.recordFailure(err.Error())
			} else if arr, ok := res.([]any); ok {
				c.recordSuccess("arrivals")
				p := &arr
				c.setCache(key, &siriCacheEntry{ts: float64(nowMs()), data: p})
				return p
			}
			if cached != nil && now-cached.ts < c.staleFallbackTtlMs {
				return c.staleArrivals(cached)
			}
			return emptyArr()
		}), nil
	}
	return runOrCoalesce(func() *[]any {
		ts := isoString(nowMs())
		envelope := `<?xml version="1.0" encoding="utf-8"?>
<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xsd="http://www.w3.org/2001/XMLSchema">
  <soap:Body>
    <GetStopMonitoring xmlns="http://tempuri.org/">
      <request>
        <ServiceRequestInfo xmlns="">
          <RequestTimestamp xmlns="http://www.siri.org.uk/siri">` + ts + `</RequestTimestamp>
          <AccountId xmlns="http://www.siri.org.uk/siri">` + xmlEscape(c.accountID) + `</AccountId>
          <AccountKey xmlns="http://www.siri.org.uk/siri">` + xmlEscape(c.accountKey) + `</AccountKey>
        </ServiceRequestInfo>
        <Request xmlns="">
          <RequestTimestamp xmlns="http://www.siri.org.uk/siri">` + ts + `</RequestTimestamp>
          <MonitoringRef xmlns="http://www.siri.org.uk/siri">` + xmlEscape(norm) + `</MonitoringRef>
          <LineRef xmlns="http://www.siri.org.uk/siri">` + xmlEscape(lineRef) + `</LineRef>
        </Request>
      </request>
    </GetStopMonitoring>
  </soap:Body>
</soap:Envelope>`
		arrivals, err := c.parseArrivals(envelope)
		if err != nil {
			c.noteError(err)
			c.recordFailure(err.Error())
			c.logTransport("GetStopMonitoring", stopID, err.Error())
			if cached != nil && float64(nowMs())-cached.ts < c.staleFallbackTtlMs {
				return c.staleArrivals(cached)
			}
			return emptyArr()
		}
		c.recordSuccess("arrivals")
		p := &arrivals
		c.setCache(key, &siriCacheEntry{ts: float64(nowMs()), data: p})
		return p
	}), nil
}

func (c *SiriClient) parseArrivals(envelope string) ([]any, error) {
	status, body, err := c.soapRoundTrip("GetStopMonitoring", envelope)
	if err != nil {
		return nil, err
	}
	cls := c.classifyDelivery(status, body, "StopMonitoringDelivery")
	if !cls.ok {
		c.lastError = cls.err
		return nil, errors.New("SIRI " + cls.err)
	}
	c.lastError = nil

	type arrivalItem struct {
		obj     *Obj
		rawDiff float64
	}
	var arrivals []arrivalItem
	for _, vm := range reFindAll(reSiriVisit, body, true) {
		item := vm.g(1)
		line := tagS(c.extractTag(item, "LineRef"))
		lineName := tagS(c.extractTag(item, "PublishedLineName"))
		dirName := tagS(c.extractTag(item, "DirectionName"))
		dest := tagS(c.extractTag(item, "DestinationName"))
		vehRef := tagS(c.extractTag(item, "VehicleRef"))
		dist := tagS(c.extractTag(item, "DistanceFromStop"))
		expectedArr := tagS(c.extractTag(item, "ExpectedArrivalTime"))
		hasExpected := expectedArr != ""
		aimedArr := tagS(c.extractTag(item, "AimedArrivalTime"))
		if aimedArr == "" {
			aimedArr = expectedArr
		}

		var delayMins any
		if hasExpected && aimedArr != "" && expectedArr != "" {
			exp, ok1 := parseDateJS(expectedArr)
			aim, ok2 := parseDateJS(aimedArr)
			if ok1 && ok2 {
				delayMins = jsRound(float64(exp-aim) / 60000)
			}
		} else if raw, ok := c.extractTag(item, "Delay"); ok {
			if p := c.parseDurationMinutes(raw); isFinite(p) {
				delayMins = p
			}
		}
		var badge, dstatus string
		switch d, _ := delayMins.(float64); {
		case delayMins == nil:
			badge, dstatus = "Horari previst", "scheduled"
		case d >= 2:
			badge, dstatus = "+"+numToString(d)+" min retard", "delayed"
		case d <= -1:
			badge, dstatus = numToString(math.Abs(d))+" min avançat", "early"
		default:
			badge, dstatus = "Puntual", "on-time"
		}

		latRaw, hasLat := c.extractTag(item, "Latitude")
		lonRaw, hasLon := c.extractTag(item, "Longitude")
		lat, lon := math.NaN(), math.NaN()
		if hasLat {
			lat = parseFloatJS(latRaw)
		}
		if hasLon {
			lon = parseFloatJS(lonRaw)
		}
		var busCoords any
		if c.isValidMataroCoord(lat, lon) {
			busCoords = O("lat", jsRound(lat*1000000)/1000000, "lon", jsRound(lon*1000000)/1000000)
		} else if hasLat || hasLon {
			c.rejectedFixes++
		}

		minutesAway := 0.0
		rawDiff := 0.0
		formatted := "--:--"
		valid := false
		ref := expectedArr
		if ref == "" {
			ref = aimedArr
		}
		if ref != "" {
			arrMs, ok := parseDateJS(ref)
			if ok && float64(arrMs) >= float64(nowMs())-3600000 {
				diffMin := jsRound(float64(arrMs-nowMs()) / 60000)
				if diffMin >= -2 {
					rawDiff = diffMin
					minutesAway = math.Max(0, diffMin)
					formatted = formatTimeToTimezone(arrMs, true)
					if formatted != "--:--" {
						valid = true
					}
				}
			}
		}
		if !valid {
			continue
		}
		recRaw, hasRec := c.extractTag(item, "RecordedAtTime")
		var recArg any
		if hasRec {
			recArg = recRaw
		}
		source := "timetable"
		if hasExpected {
			source = "live"
		}
		arrivals = append(arrivals, arrivalItem{obj: O(
			"lineId", line,
			"lineName", lineName,
			"directionName", dirName,
			"destination", dest,
			"vehicleId", vehRef,
			"distanceFromStop", dist,
			"departureTime", formatted,
			"freshness", O("source", source, "fetchedAt", float64(nowMs()), "observedAt", c.observationTimestamp(recArg)),
			"expectedIso", expectedArr,
			"aimedIso", aimedArr,
			"minutesAway", minutesAway,
			"formattedStatus", formattedMinutes(minutesAway),
			"delayMins", delayMins,
			"delayBadgeText", badge,
			"delayStatus", dstatus,
			"isRealTime", hasExpected,
			"busCoords", busCoords,
		), rawDiff: rawDiff})
	}
	sort.SliceStable(arrivals, func(i, j int) bool { return arrivals[i].rawDiff < arrivals[j].rawDiff })
	out := make([]any, len(arrivals))
	for i, a := range arrivals {
		out[i] = a.obj
	}
	return out, nil
}

// nodeUTF8 decodes bytes like Buffer#toString('utf8') (WHATWG: one U+FFFD
// per maximal invalid subsequence).
func nodeUTF8(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var sb strings.Builder
	sb.Grow(len(b) + 8)
	needed, seen := 0, 0
	cp := rune(0)
	lower, upper := byte(0x80), byte(0xBF)
	for i := 0; i < len(b); {
		c := b[i]
		if needed == 0 {
			switch {
			case c <= 0x7F:
				sb.WriteByte(c)
			case c >= 0xC2 && c <= 0xDF:
				needed, cp = 1, rune(c&0x1F)
			case c >= 0xE0 && c <= 0xEF:
				if c == 0xE0 {
					lower = 0xA0
				} else if c == 0xED {
					upper = 0x9F
				}
				needed, cp = 2, rune(c&0xF)
			case c >= 0xF0 && c <= 0xF4:
				if c == 0xF0 {
					lower = 0x90
				} else if c == 0xF4 {
					upper = 0x8F
				}
				needed, cp = 3, rune(c&0x7)
			default:
				sb.WriteRune(utf8.RuneError)
			}
			i++
			continue
		}
		if c < lower || c > upper {
			needed, seen, cp = 0, 0, 0
			lower, upper = 0x80, 0xBF
			sb.WriteRune(utf8.RuneError)
			continue // reprocess this byte
		}
		lower, upper = 0x80, 0xBF
		cp = cp<<6 | rune(c&0x3F)
		seen++
		i++
		if seen == needed {
			sb.WriteRune(cp)
			needed, seen, cp = 0, 0, 0
		}
	}
	if needed != 0 {
		sb.WriteRune(utf8.RuneError)
	}
	return sb.String()
}
