package main

// A bus at a stop, from its first position there to the row in the history.

func (d *IngestionDaemon) buildStopVisitRecord(v *openVisit) *Obj {
	if v == nil {
		return nil
	}
	noteMataroPass(v)
	var measured any = nil
	var tripAgrees any = nil
	passingAt := or(or(v.passingAt, v.lastObservedAt), v.lastTs)
	publishedSec := nan
	if v.scheduledTime != "" {
		publishedSec = timeStringToSeconds(v.scheduledTime)
	}
	if truthy(passingAt) && isFinite(publishedSec) {
		if dt := newDate(passingAt); dt.Valid() {
			net := getNetworkTime(dt.ms())
			passingSec := float64(net.Hour*3600 + net.Minute*60 + net.Second)
			m := jsRound(circularDiffSec(passingSec, publishedSec) / 60)
			measured = m
			nearest := matchTrip(MatchArgs{
				LineID:    reLeadingLi.ReplaceAllString(v.lineCode, ""),
				Direction: v.direction,
				ToSeq:     v.toSeq,
				StopName:  v.stopName,
				DelayMins: Undefined,
				At:        passingAt,
			})
			nearestSec := nan
			if nearest.Bool("matched") {
				nearestSec = timeStringToSeconds(nearest.Str("scheduledTime"))
			}
			if isFinite(nearestSec) {
				if circularDiffSec(nearestSec, publishedSec) == 0 {
					tripAgrees = 1.0
				} else {
					tripAgrees = 0.0
				}
			}
		}
	}
	method := ""
	if m, ok := measured.(float64); ok && isFinite(m) {
		method = "operator_trip"
	} else {
		measured = nil
	}
	return O(
		"vehicleId", v.vehicleID,
		"lineCode", v.lineCode,
		"direction", v.direction,
		"stopName", v.stopName,
		"firstTs", v.firstTs,
		"lastTs", v.lastTs,
		"delayMins", v.lastDelay,
		"sampleCount", v.count,
		"scheduledTime", v.scheduledTime,
		"actualTime", v.actualTime,
		"timesSource", v.timesSource,
		"isRealTime", v.isRealTime,
		"measuredDelayMins", measured,
		"measuredMethod", method,
		"tripAgrees", tripAgrees,
		"source", "live",
	)
}

func (d *IngestionDaemon) flushVisit(v *openVisit) {
	rec := d.buildStopVisitRecord(v)
	if rec == nil {
		return
	}
	d.w.await(func() {
		d.db.recordStopVisit(rec)
	})
}

func (d *IngestionDaemon) flushExpiredVisits(now float64) {
	var records []*Obj
	for _, k := range d.openVisits.Keys() {
		raw, ok := d.openVisits.Get(k)
		if !ok {
			continue
		}
		v, ok := raw.(*openVisit)
		if !ok || v == nil {
			d.openVisits.Delete(k)
			continue
		}
		if now-v.lastTs > visitExpiryMs {
			d.openVisits.Delete(k)
			if rec := d.buildStopVisitRecord(v); rec != nil {
				records = append(records, rec)
			}
		}
	}
	if len(records) == 0 {
		return
	}
	d.w.await(func() {
		for _, rec := range records {
			d.db.recordStopVisit(rec)
		}
	})
}

func (d *IngestionDaemon) flushAllVisits() {
	var records []*Obj
	for _, k := range d.openVisits.Keys() {
		raw, _ := d.openVisits.Get(k)
		if v, ok := raw.(*openVisit); ok && v != nil {
			if rec := d.buildStopVisitRecord(v); rec != nil {
				records = append(records, rec)
			}
		}
	}
	d.openVisits.Clear()
	if len(records) == 0 {
		return
	}
	d.w.await(func() {
		for _, rec := range records {
			d.db.recordStopVisit(rec)
		}
	})
}
