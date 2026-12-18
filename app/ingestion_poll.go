package main

// IngestionDaemon polling tasks: Mataró bus polling, canary checks, drift checks, and rail visits.

import (
	"log"
	"math"
	"os"
	"strings"
	"sync"
)

// resolveObservedAt is the real observation time of a bus, or nil.
func resolveObservedAt(bus *Obj, isDerived bool) any {
	if c := jsNumber(bus.Get("observedAt")); isFinite(c) && c > 0 {
		return c
	}
	if fr := bus.Get("freshness"); truthy(fr) {
		var fresh float64 = nan
		if fo, ok := fr.(*Obj); ok {
			fresh = jsNumber(fo.Get("observedAt"))
		} else {
			fresh = jsNumber(Undefined)
		}
		if isFinite(fresh) && fresh > 0 {
			return fresh
		}
	}
	if isDerived {
		return nil
	}
	if ts := jsNumber(bus.Get("timestamp")); isFinite(ts) && ts > 0 {
		return ts
	}
	if rec := bus.Get("recordedAt"); truthy(rec) {
		if ms, ok := parseDateJS(jsString(rec)); ok && ms > 0 {
			return float64(ms)
		}
	}
	return nil
}

func (d *IngestionDaemon) pollMataroVehicles() {
	if !d.stopping.Load() {
		d.flushExpiredVisits(d.nowMsF())
	}
	lines := mataroAgency.LineIDs
	var wg sync.WaitGroup
	for _, lID := range lines {
		lID := lID
		wg.Add(1)
		d.w.spawn(func() {
			defer wg.Done()
			d.pollLine(lID)
		})
	}
	wg.Add(1)
	d.w.spawn(func() {
		defer wg.Done()
		d.pollSpecialServiceVehicles()
	})
	d.w.await(wg.Wait)
	if !d.stopping.Load() {
		now := d.nowMsF()
		d.flushExpiredVisits(now)
		d.checkFleetAnomaly(now)
		d.emitFleetUpdate()
	}
}

func (d *IngestionDaemon) pollLine(lID string) {
	defer func() {
		// A failing line is skipped, as the source's per-line catch does.
		if r := recover(); r != nil {
			log.Printf("[IngestionDaemon] line %s poll error: %v", lID, r)
		}
	}()
	summary := d.w.tracker.getFleetSummary(lID, "both", nil)
	if d.stopping.Load() {
		return
	}
	if summary == nil || summary.activeBuses == nil {
		return
	}
	for _, raw := range summary.activeBuses {
		b, _ := raw.(*Obj)
		if b == nil {
			continue
		}
		d.ingestBus(lID, b)
	}
}

func (d *IngestionDaemon) ingestBus(lID string, b *Obj) {
	vehicleIDRaw := b.Get("vehicleId")
	if truthy(b.Get("isGhostVehicle")) || (truthy(vehicleIDRaw) && strings.HasPrefix(jsString(vehicleIDRaw), "EST_")) {
		return
	}
	isDerived := truthy(b.Get("isEstimated")) || strictEq(b.Get("isRealTime"), false)
	observedAt := resolveObservedAt(b, isDerived)
	lineCode := "L" + lID

	gap := d.gpsGaps.observe(O(
		"vehicleId", vehicleIDRaw,
		"lineCode", lineCode,
		"direction", b.Get("direction"),
		"lat", b.Get("lat"),
		"lon", b.Get("lon"),
		"observedAt", observedAt,
		"isTerminalLayover", b.Get("isTerminalLayover"),
		"toStop", b.Get("toStop"),
	))
	if gap != nil && !isOutsideRevenueService(lID, gap.Num("lostTs")) {
		d.w.await(func() {
			d.db.recordGpsGap(gap)
		})
		if d.stopping.Load() {
			return
		}
	}

	var hasSpeed bool
	if !b.IsUndef("hasSpeed") {
		hasSpeed = truthy(b.Get("hasSpeed"))
	} else {
		_, isNum := b.Get("speedKmh").(float64)
		hasSpeed = isNum && isFinite(b.Num("speedKmh"))
	}
	var speedKmh any = nil
	if hasSpeed {
		speedKmh = b.Num("speedKmh")
	}
	var hasDelay bool
	if !b.IsUndef("hasDelay") {
		hasDelay = truthy(b.Get("hasDelay"))
	} else {
		_, isNum := b.Get("delayMins").(float64)
		hasDelay = isNum && isFinite(b.Num("delayMins"))
	}
	var delayMins any = nil
	if hasDelay {
		delayMins = b.Num("delayMins")
	}
	var direction any = Undefined
	if !b.IsUndef("direction") {
		direction = jsString(b.Get("direction"))
	}
	var offRouteM any = nil
	if truthy(b.Get("offRoute")) {
		offRouteM = b.Get("offRouteM")
	}
	d.w.fr.ingestVehicle(O(
		"vehicleId", or(vehicleIDRaw, "mataro_"+lID+"_"+jsString(or(b.Get("plateNumber"), "bus"))),
		"lineId", lID,
		"lineCode", lineCode,
		"agency", "Mataró Bus (Avanza)",
		"direction", direction,
		"plateNumber", or(b.Get("plateNumber"), ""),
		"lat", b.Get("lat"),
		"lon", b.Get("lon"),
		"latitude", b.Get("lat"),
		"longitude", b.Get("lon"),
		"speedKmh", speedKmh,
		"hasSpeed", hasSpeed,
		"bearing", or(b.Get("bearing"), 0.0),
		"delayMins", delayMins,
		"hasDelay", hasDelay,
		"destination", or(b.Get("destination"), ""),
		"isRealTime", !truthy(b.Get("isEstimated")),
		"isEstimated", truthy(b.Get("isEstimated")),
		"observedAt", observedAt,
		"serviceableMs", 90.0*1000,
		"isTerminalLayover", truthy(b.Get("isTerminalLayover")),
		"offRoute", truthy(b.Get("offRoute")),
		"offRouteM", offRouteM,
		"fromStop", b.Get("fromStop"),
		"toStop", b.Get("toStop"),
		"fromSeq", b.Get("fromSeq"),
		"toSeq", b.Get("toSeq"),
		"totalProgress", b.Get("totalProgress"),
		"distanceToNextMeters", b.Get("distanceToNextMeters"),
	))

	nowF := d.nowMsF()
	obsOrNow := nowF
	var obsVal float64
	hasObs := false
	if truthy(observedAt) {
		obsVal = observedAt.(float64)
		obsOrNow = obsVal
		hasObs = true
	}
	outsideRevenue := isOutsideRevenueService(lID, obsOrNow)
	isLayover := truthy(b.Get("isTerminalLayover")) || outsideRevenue
	if !isLayover && hasSpeed {
		sp := speedKmh.(float64)
		if sp <= 3 && delayMins != nil {
			dm := delayMins.(float64)
			isLayover = dm > 10 || dm < -5
		}
	}
	var vehID any
	if truthy(vehicleIDRaw) {
		vehID = vehicleIDRaw
	} else if truthy(b.Get("plateNumber")) {
		vehID = "mataro_" + lID + "_" + jsString(b.Get("plateNumber"))
	} else {
		vehID = "mataro_" + lID + "_bus"
	}
	mapKey := jsString(vehID)

	plausible := false
	if hasDelay {
		dm := delayMins.(float64)
		plausible = dm > -15 && dm <= 300
	}
	if isLayover {
		if raw, ok := d.openVisits.Get(mapKey); ok {
			if open, ok := raw.(*openVisit); ok && open != nil {
				d.flushVisit(open)
			}
			d.openVisits.Delete(mapKey)
		}
		return
	}
	if !plausible {
		return
	}
	if hasObs {
		// Skip stale fixes older than the visit expiration window so frozen
		// GPS observations cannot recreate and immediately flush stop visits.
		if nowF-obsVal > visitExpiryMs {
			return
		}
		// Skip already-processed observations even after a visit was flushed
		// (expiry, layover, or map eviction).
		if d.lastObservedAt != nil {
			if prev, ok := d.lastObservedAt.Get(mapKey); ok {
				if prevTs, ok := prev.(float64); ok && prevTs == obsVal {
					return
				}
			}
		}
	}
	dm := delayMins.(float64)

	stopName := or(b.Get("toStop"), "Parada")
	dirStr := ""
	if !b.IsUndef("direction") {
		dirStr = jsString(b.Get("direction"))
	}
	sampleTs := obsOrNow
	visitKey := lineCode + "|" + dirStr + "|" + jsString(stopName)

	trip := matchTrip(MatchArgs{
		LineID:    lID,
		Direction: b.Get("direction"),
		ToSeq:     b.Get("toSeq"),
		StopName:  b.Get("toStop"),
		DelayMins: dm,
		At:        sampleTs,
	})

	var open *openVisit
	if raw, ok := d.openVisits.Get(mapKey); ok {
		open = raw.(*openVisit)
	}
	if open != nil && open.key == visitKey && truthy(observedAt) && truthy(open.lastObservedAt) && observedAt.(float64) == open.lastObservedAt.(float64) {
		return
	}
	dist := jsNumber(b.Get("distanceToNextMeters"))
	within30 := isFinite(dist) && dist <= 30
	var obsOrNil any = nil
	if truthy(observedAt) {
		obsOrNil = observedAt
	}
	matched := trip.Bool("matched")

	var toFlush []*Obj
	if open != nil && open.key == visitKey && sampleTs-open.lastTs <= visitExpiryMs && sampleTs >= open.firstTs-60000 {
		open.lastTs = sampleTs
		open.lastDelay = dm
		open.count++
		if toSeq := b.Get("toSeq"); !isNullish(toSeq) && toSeq != "" {
			open.toSeq = toSeq
		}
		if within30 {
			open.passingAt = sampleTs
		}
		if matched {
			open.scheduledTime = trip.Str("scheduledTime")
			open.actualTime = trip.Str("actualTime")
			open.timesSource = "derived_timetable"
		}
		open.isRealTime = !truthy(b.Get("isEstimated"))
		open.lastObservedAt = obsOrNil
	} else {
		if open != nil {
			adjacentTransition := open.key != visitKey &&
				sampleTs-open.lastTs <= visitExpiryMs &&
				sampleTs >= open.firstTs-60000
			if !truthy(open.passingAt) && adjacentTransition {
				open.passingAt = sampleTs
			}
			if rec := d.buildStopVisitRecord(open); rec != nil {
				toFlush = append(toFlush, rec)
			}
		}
		nv := &openVisit{
			key:            visitKey,
			vehicleID:      vehID,
			lineCode:       lineCode,
			direction:      dirStr,
			stopName:       stopName,
			toSeq:          b.Get("toSeq"),
			firstTs:        sampleTs,
			lastTs:         sampleTs,
			lastDelay:      dm,
			count:          1,
			isRealTime:     !truthy(b.Get("isEstimated")),
			lastObservedAt: obsOrNil,
		}
		if matched {
			nv.scheduledTime = trip.Str("scheduledTime")
			nv.actualTime = trip.Str("actualTime")
			nv.timesSource = "derived_timetable"
		}
		if within30 {
			nv.passingAt = sampleTs
		}
		d.openVisits.Set(mapKey, nv)
		if d.openVisits.Len() > 500 {
			oldestKey := ""
			found := false
			oldestTs := inf
			for _, k := range d.openVisits.Keys() {
				raw, _ := d.openVisits.Get(k)
				v, ok := raw.(*openVisit)
				if !ok || v == nil {
					continue
				}
				if v.lastTs < oldestTs {
					oldestTs = v.lastTs
					oldestKey = k
					found = true
				}
			}
			if found {
				raw, _ := d.openVisits.Get(oldestKey)
				d.openVisits.Delete(oldestKey)
				if v, ok := raw.(*openVisit); ok && v != nil {
					if rec := d.buildStopVisitRecord(v); rec != nil {
						toFlush = append(toFlush, rec)
					}
				}
			}
		}
	}

	sched, actual, src := "", "", ""
	if matched {
		sched, actual, src = trip.Str("scheduledTime"), trip.Str("actualTime"), "derived_timetable"
	}
	delayEntry := O(
		"vehicleId", vehID,
		"lineId", lID,
		"lineCode", lineCode,
		"agency", "Mataró Bus (Avanza)",
		"stopId", stopName,
		"stopName", stopName,
		"delayMins", dm,
		"scheduledTime", sched,
		"actualTime", actual,
		"direction", dirStr,
		"timesSource", src,
		"isRealTime", !truthy(b.Get("isEstimated")),
		"observedAt", obsOrNil,
	)
	if hasObs {
		d.recordProcessedObservedAt(mapKey, obsVal)
	}
	d.w.await(func() {
		for _, rec := range toFlush {
			d.db.recordStopVisit(rec)
		}
		d.db.recordDelayLog(delayEntry)
	})
}

func canaryStopID() string {
	if id := os.Getenv("MATARO_CANARY_STOP_ID"); id != "" {
		return id
	}
	return "1016"
}

func (d *IngestionDaemon) pollCanary() {
	checkedAt := float64(nowMs())
	s := d.w.siri
	_, err := s.getStopArrivalsOpt(canaryStopID(), "", true, true)
	if err == nil {
		if truthy(s.lastError) {
			d.upstreamCanary = O("ok", false, "error", s.lastError, "checkedAt", checkedAt)
		} else {
			d.upstreamCanary = O("ok", true, "error", nil, "checkedAt", checkedAt)
		}
	} else {
		var name any = s.lastError
		if !truthy(name) {
			msg := err.Error()
			if strings.HasPrefix(msg, "SIRI ") {
				name = msg[5:]
			} else {
				name = "upstream_error"
			}
			if !truthy(name) {
				name = "upstream_error"
			}
		}
		d.upstreamCanary = O("ok", false, "error", name, "checkedAt", checkedAt)
	}
	if !d.stopping.Load() {
		d.emitFleetUpdate()
	}
}

// regularFleetCount is the live buses of L1-L8. A special service has no
// timetable, so it says nothing about whether the regular fleet is missing.
func (d *IngestionDaemon) regularFleetCount() int {
	n := 0
	for _, v := range d.w.fr.getAllVehicles() {
		if !isSpecialServiceVehicle(v) {
			n++
		}
	}
	return n
}

func (d *IngestionDaemon) checkFleetAnomaly(now float64) *Obj {
	liveCount := d.regularFleetCount()
	net := getNetworkTime(int64(now))
	nowSec := float64(net.Hour*3600 + net.Minute*60 + net.Second)
	dayType := resolveDayType(int64(now)).DayType
	scheduled := 0.0
	for _, l := range mataroAgency.LineIDs {
		scheduled += getScheduledFleetRequirement(l, dayType, nowSec, true, "")
	}
	if liveCount > 0 {
		d.zeroFleetSince = 0
		d.fleetAnomaly = nil
	} else {
		if d.zeroFleetSince == 0 {
			d.zeroFleetSince = now
		}
		if scheduled >= 3 && now-d.zeroFleetSince >= 5*60*1000 {
			d.fleetAnomaly = "no_vehicles_during_service"
		} else {
			d.fleetAnomaly = nil
		}
	}
	return O("scheduled", scheduled, "liveCount", float64(liveCount), "anomaly", d.fleetAnomaly)
}

func (d *IngestionDaemon) pollDisruptions() {
	disruptions := d.w.tracker.getDisruptions(Undefined)
	if d.stopping.Load() {
		return
	}
	d.noticesUpdatedAt = float64(nowMs())
	if disruptions == nil {
		disruptions = []any{}
	}
	d.emitIpc("DISRUPTIONS_UPDATE", O(
		"timestamp", float64(nowMs()),
		"disruptions", disruptions,
	))
}

func (d *IngestionDaemon) generateJournalismReport() {
	all := d.w.tracker.getLines()
	d.reports.generateAllReports(all)
}

func (d *IngestionDaemon) checkScheduleDriftSchedule(now float64) {
	net := getNetworkTime(int64(now))
	if net.Hour == 4 && net.Minute >= 10 && net.Minute <= 20 {
		key := itoa(net.Year) + "-" + itoa(net.Month) + "-" + itoa(net.Day)
		if d.lastDriftDate != key && !d.driftInFlight {
			d.driftInFlight = true
			d.w.spawn(func() {
				defer func() { d.driftInFlight = false }()
				if d.checkScheduleDrift() != nil {
					d.lastDriftDate = key
				}
			})
		}
	}
}

// checkScheduleDrift compares the published grids on maresme.net with the
// shipped seasons file. Returns nil when the check could not run.
func (d *IngestionDaemon) checkScheduleDrift() any {
	shippedPath := scraperOutputPath()
	shippedRaw, err := readFileIfExists(shippedPath)
	if err != nil || shippedRaw == nil {
		if err != nil {
			log.Printf("[IngestionDaemon] Schedule drift check failed: %v", err)
		}
		return nil
	}
	shipped, err := parseJSON(shippedRaw)
	if err != nil {
		log.Printf("[IngestionDaemon] Schedule drift check failed: %v", err)
		return nil
	}
	curRaw, err := readFileIfExists(scraperCurrentPath())
	if err != nil || curRaw == nil {
		log.Printf("[IngestionDaemon] Schedule drift check failed: ENOENT")
		return nil
	}
	current, err := parseJSON(curRaw)
	if err != nil {
		log.Printf("[IngestionDaemon] Schedule drift check failed: %v", err)
		return nil
	}
	var fresh *Obj
	fetch := d.fetchPage
	if fetch == nil {
		fetch = fetchTimetablePage
	}
	// The download is real I/O: the event loop keeps running meanwhile.
	d.w.await(func() { fresh, err = scrapeSeasons(current, fetch) })
	if err != nil {
		log.Printf("[IngestionDaemon] Schedule drift check failed: %v", err)
		return nil
	}
	var differences []any
	layoutErr := fresh.Get("error")
	if !truthy(layoutErr) {
		so, _ := shipped.(*Obj)
		var shippedSeasons any = Undefined
		if so != nil {
			shippedSeasons = so.Get("seasons")
		}
		differences, err = diffAgainstShipped(shippedSeasons, fresh.Get("seasons"))
		if err != nil {
			log.Printf("[IngestionDaemon] Schedule drift check failed: %v", err)
			return nil
		}
	}
	res := O(
		"drift", truthy(layoutErr) || len(differences) > 0,
		"checkedAt", isoString(nowMs()),
		"differencesCount", float64(len(differences)),
	)
	if truthy(layoutErr) {
		res.Set("layoutError", layoutErr)
	}
	d.scheduleDrift = res
	d.emitIpc("SCHEDULE_DRIFT_UPDATE", res)
	return res
}

// writeRailVisits stores the station visits the GTFS-RT pollers closed
// (phase 2 of docs/catalonia-review/REPORT.md) as stop_visits rows under
// their own agency_id and mode. A rail visit has no fleet vehicle id, so
// vehicle_id holds the trip id. Visits without a line or stop name (no
// timetable yet) are not stored. Runs as a daemon task, under the worker
// lock, so only the worker writes the history database.
func (d *IngestionDaemon) writeRailVisits() {
	batch := d.retryRailVisits
	d.retryRailVisits = nil
	for _, p := range gtfsRtPollers {
		for _, v := range p.takeRailVisits() {
			if v.LineCode == "" || v.StopName == "" {
				continue
			}
			batch = append(batch, v)
		}
	}
	if len(batch) == 0 {
		return
	}
	var err error
	d.w.await(func() {
		err = d.db.withTx(func() error {
			for _, v := range batch {
				ms := float64(v.ActualUnix * 1000)
				delay := math.Round(float64(v.DelaySec) / 60)
				if err := d.db.recordStopVisitLocked(O(
					"vehicleId", v.TripID,
					"lineCode", v.LineCode,
					"stopName", v.StopName,
					"firstTs", ms,
					"lastTs", ms,
					"delayMins", delay,
					"sampleCount", 1.0,
					"scheduledTime", madridTime(v.ScheduledUnix*1000).Format("15:04"),
					"actualTime", madridTime(v.ActualUnix*1000).Format("15:04"),
					"timesSource", "gtfsrt",
					"isRealTime", true,
					"measuredDelayMins", delay,
					"source", "live",
					"measuredMethod", "gtfsrt_trip_update",
					"agencyId", v.AgencyID,
					"mode", v.Mode,
				)); err != nil {
					return err
				}
			}
			return nil
		})
	})
	if err != nil {
		log.Printf("[Ingestion] writeRailVisits failed (%d visits): %v", len(batch), err)
		batch = append(batch, d.retryRailVisits...)
		if len(batch) > 2000 {
			dropped := len(batch) - 2000
			log.Printf("[Ingestion] writeRailVisits retry cap exceeded: dropping %d oldest rail visits", dropped)
			batch = batch[dropped:]
		}
		d.retryRailVisits = batch
	}
}
