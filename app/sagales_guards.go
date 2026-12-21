package main

import (
	"strconv"
	"time"
)

const sagalesStaleMs = int64(sagalesStaleSec) * 1000

// sagalesBusFresh reports whether a Sagalés vehicle observation timestamp is
// present and within the sagalesStaleSec freshness window.
func sagalesBusFresh(obsMs, nowMs int64) bool {
	return obsMs > 0 && nowMs-obsMs <= sagalesStaleMs
}

// sagalesStopPredFresh reports whether a cached Sagalés stop prediction is
// fresh enough to retain and serve. Scheduled predictions remain valid until
// their arrival time passes; real-time predictions expire once their fetch age
// (or vehicle observation age, when present) exceeds sagalesStaleSec.
func sagalesStopPredFresh(pr sagalesStopPred, nowMs int64) bool {
	if !pr.RealTime {
		return true
	}
	if pr.FetchedAtMs <= 0 || nowMs-pr.FetchedAtMs > sagalesStaleMs {
		return false
	}
	if pr.ObservedMs > 0 && nowMs-pr.ObservedMs > sagalesStaleMs {
		return false
	}
	return true
}

// sagalesRecordAnalytics forwards fresh, unsuppressed Sagalés vehicle
// observations to liveDelaysLive and busGapsLive.
func sagalesRecordAnalytics(prec *busCatalogPrecedence, bg *busGapStore, dirID int, buses []sagalesBus, now time.Time) {
	nowMs := now.UnixMilli()
	dirStr := strconv.Itoa(dirID)
	for _, b := range buses {
		if b.LineCode != "" && prec != nil && prec.isSuppressed(sagalesAgencyID, b.LineCode) {
			continue
		}
		if !sagalesBusFresh(b.ObservedMs, nowMs) {
			continue
		}
		if b.DelaySec != nil && b.LineCode != "" {
			tk := b.TripID
			if tk == "" {
				tk = b.VehicleID
			}
			liveDelaysLive.record(sagalesAgencyID, b.LineCode, b.StopName, tk, *b.DelaySec, now)
		}
		if bg != nil && b.VehicleID != "" && (b.Lat != 0 || b.Lon != 0) {
			bg.observeGPS(sagalesAgencyID, b.VehicleID, b.LineCode, dirStr, b.StopName, b.Lat, b.Lon, float64(b.ObservedMs))
		}
	}
}
