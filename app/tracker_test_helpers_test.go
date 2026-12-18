package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// freezeTrackerClock freezes the package-level clock globals at fixedNowMs and
// restores the prior clock state via tb.Cleanup.
func freezeTrackerClock(tb testing.TB, fixedNowMs int64) {
	tb.Helper()
	_ = nowMs()
	origFaked, origBase, origStart, origRate := clockFaked, clockBase, clockStart, clockRate
	clockFaked = true
	clockBase = fixedNowMs
	clockStart = time.Now()
	clockRate = 0
	tb.Cleanup(func() {
		clockFaked = origFaked
		clockBase = origBase
		clockStart = origStart
		clockRate = origRate
	})
}

// setTrackerClockMs advances or moves an already-frozen test clock without sleep.
func setTrackerClockMs(ms int64) {
	clockBase = ms
	clockStart = time.Now()
}

// newSyntheticLine1World builds an offline Mataró tracker world with a
// deterministic line "1" schedule and straight-line routes/stops registered
// on the tracker, reusing newTestNearbyWorld, installSyntheticLine1Schedule,
// and buildStraightLineRoutes.
func newSyntheticLine1World(
	t *testing.T,
	fixedNowMs int64,
	dir0Deps, dir1Deps []string,
	dir0TravelSec, dir1TravelSec float64,
	latOffsetDeg float64,
) (*World, []*Obj, []any) {
	t.Helper()
	freezeTrackerClock(t, fixedNowMs)
	installSyntheticLine1Schedule(t, dir0Deps, dir1Deps, dir0TravelSec, dir1TravelSec)

	w, _ := newTestNearbyWorld(0)
	routes, allDirs := buildStraightLineRoutes(latOffsetDeg)
	for _, r := range routes {
		r.Set("id_linea", "1")
		r.Set("lineName", "Línia 1 Test")
		for _, s := range objList(r.Get("stops")) {
			id := s.Str("id")
			w.tracker.allStopsMap.Set(id, O(
				"id", id,
				"name", s.Str("name"),
				"lat", s.Num("latitude"),
				"lon", s.Num("longitude"),
				"lineas", []any{"1"},
			))
		}
	}
	w.tracker.linesData = []*Obj{
		O("id", "1", "code", "L1", "name", "Línia 1 Test", "color", "#009485"),
	}
	w.tracker.routesData.Set("1", allDirs)
	w.tracker.routesByID["1"] = routes
	return w, routes, allDirs
}

// newBenchWorldWithSoap creates a full 8-line Mataró bench world via
// setupMataroBenchWorld, clears any pre-populated SIRI vehicle cache entries
// when clearVehCache is true, and installs the provided offline SOAP stub.
func newBenchWorldWithSoap(
	tb testing.TB,
	fixedNowMs int64,
	clearVehCache bool,
	soapFn func(action, body string) (int, string, error),
) *World {
	tb.Helper()
	w := setupMataroBenchWorld(tb, fixedNowMs)
	if clearVehCache {
		for _, lID := range mataroAgency.LineIDs {
			delete(w.siri.cache, "veh_"+lID)
		}
	}
	if soapFn != nil {
		w.siri.setRpcBackend(nil)
		w.siri.soap = soapFn
	}
	return w
}

// makeSyntheticVehicle constructs a Mataró live vehicle *Obj with standard
// telemetry fields plus optional key/value overrides.
func makeSyntheticVehicle(
	vehicleID, lineID, dir string,
	lat, lon, speedKmh, delayMins, observedAt, timestamp float64,
	extra ...any,
) *Obj {
	v := O(
		"vehicleId", vehicleID,
		"lineId", lineID,
		"direction", dir,
		"lat", lat,
		"lon", lon,
		"bearing", 90.0,
		"speedKmh", speedKmh,
		"delayMins", delayMins,
		"observedAt", observedAt,
		"timestamp", timestamp,
		"origin", "Origin "+dir,
		"destination", "Terminal "+dir,
	)
	for i := 0; i+1 < len(extra); i += 2 {
		if k, ok := extra[i].(string); ok {
			v.Set(k, extra[i+1])
		}
	}
	return v
}

// makeSyntheticStop constructs a synthetic Mataró stop *Obj.
func makeSyntheticStop(id, name string, lat, lon float64, lines ...any) *Obj {
	if lines == nil {
		lines = []any{}
	}
	return O(
		"id", id,
		"name", name,
		"lat", lat,
		"lon", lon,
		"latitude", lat,
		"longitude", lon,
		"lineas", lines,
	)
}

// makeStopVisitXML builds a single SIRI MonitoredStopVisit XML fragment.
func makeStopVisitXML(lineRef, publishedName, dirName, destName, vehicleRef, expectedISO, aimedISO string) string {
	return fmt.Sprintf(`<MonitoredStopVisit>
		<LineRef>%s</LineRef>
		<PublishedLineName>%s</PublishedLineName>
		<DirectionName>%s</DirectionName>
		<DestinationName>%s</DestinationName>
		<VehicleRef>%s</VehicleRef>
		<ExpectedArrivalTime>%s</ExpectedArrivalTime>
		<AimedArrivalTime>%s</AimedArrivalTime>
	</MonitoredStopVisit>`, lineRef, publishedName, dirName, destName, vehicleRef, expectedISO, aimedISO)
}

// makeStopMonitoringXML wraps SIRI MonitoredStopVisit fragments in a delivery.
func makeStopMonitoringXML(visits ...string) string {
	return `<StopMonitoringDelivery><Status>true</Status>` + strings.Join(visits, "") + `</StopMonitoringDelivery>`
}

// makeVehicleActivityXML builds a single SIRI VehicleActivity XML fragment.
func makeVehicleActivityXML(lineRef, dirName, vehicleRef string, lat, lon float64, recordedISO, delayISO string) string {
	delayTag := ""
	if delayISO != "" {
		delayTag = "<Delay>" + delayISO + "</Delay>"
	}
	return fmt.Sprintf(`<VehicleActivity>
		<RecordedAtTime>%s</RecordedAtTime>
		<MonitoredVehicleJourney>
			<LineRef>%s</LineRef>
			<DirectionName>%s</DirectionName>
			<VehicleRef>%s</VehicleRef>
			<VehicleLocation><Longitude>%.6f</Longitude><Latitude>%.6f</Latitude></VehicleLocation>
			%s
		</MonitoredVehicleJourney>
	</VehicleActivity>`, recordedISO, lineRef, dirName, vehicleRef, lon, lat, delayTag)
}

// makeVehicleMonitoringXML wraps SIRI VehicleActivity fragments in a delivery.
func makeVehicleMonitoringXML(activities ...string) string {
	return `<VehicleMonitoringDelivery><Status>true</Status>` + strings.Join(activities, "") + `</VehicleMonitoringDelivery>`
}

// seedSiriStopCache pre-populates w.siri's stop arrivals cache for offline tests.
func seedSiriStopCache(w *World, stopID, lineID string, ts float64, arrivals []any) {
	key := "stop_" + stopID + "_" + lineID
	cp := append([]any{}, arrivals...)
	w.siri.setCache(key, &siriCacheEntry{ts: ts, data: &cp})
}
