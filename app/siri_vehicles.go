package main

// Mataró's buses from SIRI.

import (
	"context"
	"errors"
	"math"
)

// getLiveVehicles is the line's vehicle list (lineRef "" = all lines).
func (c *SiriClient) getLiveVehicles(lineRef string) (*[]any, error) {
	return c.getLiveVehiclesCtx(c.worldContext(), lineRef)
}

func (c *SiriClient) getLiveVehiclesCtx(ctx context.Context, lineRef string) (*[]any, error) {
	if ctx == nil {
		ctx = c.worldContext()
	}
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
		c.w.await(func() {
			select {
			case <-f.done:
			case <-ctx.Done():
			}
		})
		if ctx.Err() != nil {
			if cached != nil && float64(nowMs())-cached.ts < c.staleFallbackTtlMs {
				return c.staleVehicles(cached), nil
			}
			return emptyArr(), nil
		}
		return f.val, nil
	}
	if c.isCircuitOpen() {
		if cached != nil && now-cached.ts < c.staleFallbackTtlMs {
			return c.staleVehicles(cached), nil
		}
		return emptyArr(), nil
	}
	if c.rpc != nil {
		return c.coalesceCtx(ctx, key, func() *[]any {
			if errors.Is(ctx.Err(), context.Canceled) {
				if cached != nil && float64(nowMs())-cached.ts < c.staleFallbackTtlMs {
					return c.staleVehicles(cached)
				}
				return emptyArr()
			}
			var res any
			var err error
			rpc := c.rpc
			c.w.await(func() { res, err = rpc("getMataroLiveVehicles", O("lineRef", lineRef)) })
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					c.recordFailure(err.Error())
				}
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
	return c.coalesceCtx(ctx, key, func() *[]any {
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
		vehicles, err := c.parseVehiclesCtx(ctx, lineRef, ts, envelope)
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				c.noteError(err)
				c.recordFailure(err.Error())
				c.logTransport("GetVehicleMonitoring", lineRef, err.Error())
			}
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
	return c.parseVehiclesCtx(c.worldContext(), lineRef, ts, envelope)
}

func (c *SiriClient) parseVehiclesCtx(ctx context.Context, lineRef, ts, envelope string) ([]any, error) {
	status, body, err := c.soapRoundTripCtx(ctx, "GetVehicleMonitoring", envelope)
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
		if hasRec && recRaw != "" && observedAt == nil {
			if ms, ok := parseDateJS(recRaw); ok && ms > 0 && float64(ms) < float64(nowMs())-c.staleFallbackTtlMs {
				c.rejectedFixes++
				continue
			}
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
