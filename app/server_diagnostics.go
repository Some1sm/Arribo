package main

// Routes: how the server, its data and its sources are.

import (
	"fmt"
	"math"
	"time"
)

// ---------------------------------------------------------------- handlers

func (s *Server) hReady(q *xreq, res *xres) error {
	s.serveProbe("ready", res)
	return nil
}

func heartbeatAge(now float64, hb any) any {
	if f, ok := hb.(float64); ok && isFinite(f) {
		return math.Max(0, now-f)
	}
	return nil
}

func (s *Server) hHealth(q *xreq, res *xres) error {
	s.serveProbe("health", res)
	return nil
}

func (s *Server) hDataHealth(q *xreq, res *xres) error {
	res.h.Set("Cache-Control", "no-store")
	nowI := nowMs()
	now := float64(nowI)
	worker := s.bridge.getStatus()
	metrics := worker.Get("metrics")
	circuit := or(field(metrics, "upstream"), nil)
	canary := or(field(metrics, "upstreamCanary"), nil)
	anomaly := or(field(metrics, "fleetAnomaly"), nil)
	drift := or(field(metrics, "scheduleDrift"), nil)
	reports := s.reports.getFreshnessStatus()
	validity := getScheduleValidity()
	outlook := getSeasonOutlook(nowI)
	holidaysKnown := isHolidayKnown(nowI)
	holidayCoverage := getHolidayCoverage(nowI)

	ids := mataroAgency.LineIDs
	chans := make([]chan *fleetSummaryResult, len(ids))
	deadline := time.Now().Add(3 * time.Second)
	for i, id := range ids {
		ch := make(chan *fleetSummaryResult, 1)
		chans[i] = ch
		id := id
		s.w.spawn(func() {
			var sum *fleetSummaryResult
			_ = tryJS(func() { sum = s.w.tracker.getFleetSummary(id, "both", nil) })
			ch <- sum
		})
	}
	summaries := make([]*fleetSummaryResult, len(ids))
	s.w.await(func() {
		for i, ch := range chans {
			t := time.NewTimer(time.Until(deadline))
			select {
			case sum := <-ch:
				summaries[i] = sum
			case <-t.C:
			}
			t.Stop()
		}
	})

	linesFleet := []any{}
	var totalLive, totalEst, totalDead, totalSched, totalSchedBuses float64
	complete := true
	for i, id := range ids {
		var fs any = Undefined
		if summaries[i] != nil && summaries[i].fleetStatus != nil {
			fs = summaries[i].fleetStatus
		}
		if !truthy(fs) {
			complete = false
			linesFleet = append(linesFleet, O("lineId", id, "lineCode", "L"+id, "available", false))
			continue
		}
		live := numberOr0(field(fs, "liveGpsVehicles"))
		est := numberOr0(field(fs, "estimatedVehicles"))
		dead := numberOr0(field(fs, "deadReckonedVehicles"))
		sched := numberOr0(field(fs, "scheduledVehicles"))
		schedBuses := sched
		if n := jsNumber(field(fs, "scheduledBuses")); isFinite(n) {
			schedBuses = n
		}
		notDrawn := or(field(fs, "notDrawn"), O())
		totalLive += live
		totalEst += est
		totalDead += dead
		totalSched += sched
		totalSchedBuses += schedBuses
		linesFleet = append(linesFleet, O("lineId", id, "lineCode", "L"+id, "available", true,
			"liveGpsVehicles", live, "estimatedVehicles", est, "deadReckonedVehicles", dead,
			"scheduledVehicles", sched, "scheduledBuses", schedBuses, "notDrawn", notDrawn))
	}

	var canaryOut any = nil
	if truthy(canary) {
		canaryOut = O("ok", truthy(field(canary, "ok")), "error", or(field(canary, "error"), nil),
			"checkedAt", or(field(canary, "checkedAt"), nil))
	}
	var lastErrorAt any = nil
	if truthy(field(circuit, "lastError")) {
		lastErrorAt = or(field(circuit, "lastFailureAt"), nil)
	}
	var fleetAnomaly any = nil
	if truthy(metrics) {
		if truthy(anomaly) {
			msg := jsString(anomaly)
			if strictEq(anomaly, "no_vehicles_during_service") {
				msg = "Cap autobús amb GPS mentre l'horari en preveu en servei."
			}
			fleetAnomaly = O("detected", true, "code", jsString(anomaly), "message", msg)
		} else {
			fleetAnomaly = O("detected", false, "code", nil, "message", nil)
		}
	}
	var season any = nil
	if truthy(validity.Get("season")) {
		season = O("season", validity.Get("season"), "seasonKnown", validity.Get("seasonKnown"),
			"seasonSource", validity.Get("seasonSource"))
	}
	gtfsFeeds := s.getGtfsFeedHealth(reqContext(q), time.UnixMilli(nowI))
	res.json(O(
		"success", true,
		"timestamp", now,
		"upstreamCanary", canaryOut,
		"lastError", or(field(circuit, "lastError"), nil),
		"upstreamKnown", truthy(circuit),
		"lastErrorAt", lastErrorAt,
		"circuitOpen", truthy(field(circuit, "circuitOpen")),
		"fleetAnomaly", fleetAnomaly,
		"fleet", O("totalLiveGps", totalLive, "totalEstimated", totalEst, "totalDeadReckoned", totalDead,
			"totalScheduled", totalSched, "totalScheduledBuses", totalSchedBuses, "complete", complete,
			"source", "tracker-line-details", "lines", linesFleet),
		"scheduleDrift", drift,
		"season", season,
		"seasonOutlook", outlook,
		"holidaysKnownForYear", holidaysKnown,
		"holidayCoverage", holidayCoverage,
		"reportFreshness", reports,
		"gtfsFeeds", gtfsFeeds,
	))
	return nil
}

func (s *Server) hDiagUpstream(q *xreq, res *xres) error {
	res.h.Set("Cache-Control", "no-store")
	now := float64(nowMs())
	status := s.bridge.getStatus()
	metrics := status.Get("metrics")
	circuit := or(field(metrics, "upstream"), nil)
	canary := or(field(metrics, "upstreamCanary"), nil)
	snapshotAt := or(field(circuit, "timestamp"), nil)
	var snapshotAge any = nil
	if f, ok := snapshotAt.(float64); ok && isFinite(f) {
		snapshotAge = math.Max(0, now-f)
	}
	var canaryAge any = nil
	if truthy(field(canary, "checkedAt")) {
		canaryAge = math.Max(0, now-jsNumber(field(canary, "checkedAt")))
	}
	var canaryOut any = nil
	if truthy(canary) {
		canaryOut = O("ok", truthy(field(canary, "ok")), "error", or(field(canary, "error"), nil),
			"checkedAt", or(field(canary, "checkedAt"), nil), "ageMs", canaryAge)
	}
	var upstream *Obj
	if truthy(circuit) {
		vds := field(circuit, "vehicleDeliveryStatus")
		if isUndef(vds) {
			vds = nil
		}
		upstream = O(
			"circuitOpen", truthy(field(circuit, "circuitOpen")),
			"circuitOpenUntil", or(field(circuit, "circuitOpenUntil"), nil),
			"consecutiveFailures", coalesce(field(circuit, "consecutiveFailures"), nil),
			"cooldownMs", coalesce(field(circuit, "cooldownMs"), nil),
			"lastError", or(field(circuit, "lastError"), nil),
			"vehicleDeliveryStatus", vds,
			"lastSuccess", O("vehicles", or(field(circuit, "lastVehicleSuccessAt"), nil), "arrivals", or(field(circuit, "lastArrivalsSuccessAt"), nil)),
			"lastFailureAt", or(field(circuit, "lastFailureAt"), nil),
			"snapshotAgeMs", snapshotAge,
			"canary", canaryOut,
		)
	} else {
		upstream = O("available", false, "snapshotAgeMs", snapshotAge, "canary", canaryOut)
	}
	res.json(O(
		"success", true,
		"timestamp", now,
		"worker", O(
			"running", status.Get("isRunning"),
			"healthy", status.Get("isHealthy"),
			"lastHeartbeatAgeMs", heartbeatAge(now, status.Get("lastHeartbeat")),
		),
		"upstream", upstream,
	))
	return nil
}

func (s *Server) hDiagTest(q *xreq, res *xres) error {
	res.h.Set("Cache-Control", "no-store")
	rawLineID := jsTrim(jsString(or(qv(q, "lineId"), "1")))
	cleanLineID := reRegLinePrefix.ReplaceAllLiteralString(jsLower(rawLineID), "")
	lineID, ok := mataroAgency.matchLine(cleanLineID)
	if !ok {
		res.status = 400
		res.json(O("success", false, "error", "Unknown line"))
		return nil
	}
	start := nowMs()
	var result *Obj
	err := tryJS(func() { result = s.w.tracker.getLineDetails(lineID, "0", nil) })
	if err != nil {
		consoleError(toJSON(O("event", "diagnostics_test_failed", "requestId", q.requestID, "errorType", errName(err))))
		res.status = 502
		res.json(O("success", false, "lineId", lineID, "provider", "Mataró Bus Urbà", "host", "sirimataro.avanzagrupo.com",
			"status", "offline", "statusCode", 502.0, "error", "Upstream check failed"))
		return nil
	}
	latency := float64(nowMs() - start)
	active := 0.0
	if arr, ok := field(result, "activeBuses").([]any); ok {
		active = float64(len(arr))
	}
	status := "online"
	if latency > 3000 {
		status = "slow"
	}
	t := madridTime(nowMs())
	res.json(O(
		"success", true,
		"lineId", lineID,
		"provider", "Mataró Bus Urbà (Avanza SIRI Gateway)",
		"host", "sirimataro.avanzagrupo.com",
		"auth", "SIRI-Lite Protocol",
		"type", "SOAP / XML VehicleMonitoring",
		"latencyMs", latency,
		"status", status,
		"statusCode", 200.0,
		"activeVehicles", active,
		"message", "Connexió correcta amb sirimataro.avanzagrupo.com ("+numToString(latency)+"ms). "+numToString(active)+" vehicles actius.",
		"testedAt", fmt.Sprintf("%d:%02d:%02d", t.Hour(), t.Minute(), t.Second()),
	))
	return nil
}
