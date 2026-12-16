package main

import (
	"math"
	"testing"
)

func TestGoSharedCoordHelpers(t *testing.T) {
	// Valid finite coordinates including 0.0 and numeric strings.
	validCases := []struct {
		in   any
		want float64
	}{
		{0.0, 0.0},
		{-0.0, 0.0},
		{0, 0.0},
		{int64(0), 0.0},
		{"0", 0.0},
		{" 0.0 ", 0.0},
		{41.2, 41.2},
		{"41.2", 41.2},
		{2.4, 2.4},
		{-0.5, -0.5},
	}
	for _, tc := range validCases {
		got, ok := parseCoord(tc.in)
		if !ok || got != tc.want || math.Signbit(got) && got == 0 {
			t.Errorf("parseCoord(%#v) = (%v, %v), want (%v, true)", tc.in, got, ok, tc.want)
		}
	}

	// Invalid coordinates must be rejected (never coerced to 0).
	invalidCases := []any{
		nil,
		Undefined,
		"",
		"   ",
		"NaN",
		"abc",
		false,
		true,
		math.NaN(),
		math.Inf(1),
		math.Inf(-1),
		O(),
		[]any{},
	}
	for _, in := range invalidCases {
		if got, ok := parseCoord(in); ok {
			t.Errorf("parseCoord(%#v) = (%v, true), want (_, false)", in, got)
		}
	}

	// pickCoord preserves 0.0 even when a later fallback is non-zero.
	if got, ok := pickCoord(0.0, 2.4); !ok || got != 0.0 {
		t.Fatalf("pickCoord(0.0, 2.4) = (%v, %v), want (0, true)", got, ok)
	}
	if got, ok := pickCoord(nil, Undefined, "", 0.0); !ok || got != 0.0 {
		t.Fatalf("pickCoord(nil, Undefined, \"\", 0.0) = (%v, %v), want (0, true)", got, ok)
	}
	if got, ok := pickCoord(nil, "", math.NaN()); ok || !math.IsNaN(got) {
		t.Fatalf("pickCoord(nil, \"\", NaN) = (%v, %v), want (NaN, false)", got, ok)
	}

	// validCoordPair preserves (41.2, 0.0) and (0.0, 2.4) and rejects invalid pairs.
	if la, lo, ok := validCoordPair(41.2, 0.0); !ok || la != 41.2 || lo != 0.0 {
		t.Fatalf("validCoordPair(41.2, 0.0) = (%v, %v, %v)", la, lo, ok)
	}
	if la, lo, ok := validCoordPair(0.0, 2.4); !ok || la != 0.0 || lo != 2.4 {
		t.Fatalf("validCoordPair(0.0, 2.4) = (%v, %v, %v)", la, lo, ok)
	}
	if _, _, ok := validCoordPair(41.2, nil); ok {
		t.Fatalf("validCoordPair(41.2, nil) should be false")
	}
	if _, _, ok := validCoordPair("", 2.4); ok {
		t.Fatalf("validCoordPair(\"\", 2.4) should be false")
	}
	if _, _, ok := validCoordPair(math.NaN(), 0.0); ok {
		t.Fatalf("validCoordPair(NaN, 0.0) should be false")
	}
}

func TestMovParseRoutesPreservesZeroCoordinatesAndRejectsInvalid(t *testing.T) {
	raw := `[
		{
			"ID_TRAYECTO": 1,
			"DESC_TRAYECTO": "(TEST) MERIDIAN - EQUATOR",
			"TrayectosDet": [
				{"ID_TRAYECTO":1,"SECUENCIA":10,"NKM_ORIGEN":0,"Parada":{"ID_PARADA":101,"DESC_PARADA":"Meridian Stop","MUNICIPIO":"FRAGA","LATITUD":41.2,"LONGITUD":0}},
				{"ID_TRAYECTO":1,"SECUENCIA":20,"NKM_ORIGEN":1.0,"Parada":{"ID_PARADA":102,"DESC_PARADA":"Equator Stop","MUNICIPIO":"TEST","LATITUD":"0.0","LONGITUD":2.4}},
				{"ID_TRAYECTO":1,"SECUENCIA":30,"NKM_ORIGEN":2.0,"Parada":{"ID_PARADA":103,"DESC_PARADA":"Null Lon","MUNICIPIO":"TEST","LATITUD":41.2,"LONGITUD":null}},
				{"ID_TRAYECTO":1,"SECUENCIA":40,"NKM_ORIGEN":3.0,"Parada":{"ID_PARADA":104,"DESC_PARADA":"Empty Lat","MUNICIPIO":"TEST","LATITUD":"","LONGITUD":2.4}},
				{"ID_TRAYECTO":1,"SECUENCIA":50,"NKM_ORIGEN":4.0,"Parada":{"ID_PARADA":105,"DESC_PARADA":"NaN Coord","MUNICIPIO":"TEST","LATITUD":"NaN","LONGITUD":2.4}}
			]
		}
	]`
	routes, err := parseMovRoutes(99, []byte(raw))
	if err != nil {
		t.Fatalf("parseMovRoutes failed: %v", err)
	}
	if len(routes) != 1 {
		t.Fatalf("expected 1 route, got %d", len(routes))
	}
	stops := routes[0].Stops
	if len(stops) != 2 {
		t.Fatalf("expected 2 valid stops (zero-coord kept, invalid dropped), got %d: %+v", len(stops), stops)
	}
	if stops[0].ID != 101 || stops[0].Lat != 41.2 || stops[0].Lon != 0.0 {
		t.Errorf("stop 0 mismatch: %+v", stops[0])
	}
	if stops[1].ID != 102 || stops[1].Lat != 0.0 || stops[1].Lon != 2.4 {
		t.Errorf("stop 1 mismatch: %+v", stops[1])
	}
}

func TestTrackerZeroCoordinatesPreserved(t *testing.T) {
	ensureTestSchedules(t)
	w, _ := newTestNearbyWorld(0)
	tr := w.tracker

	// 1. latOf / lonOf preserve 0.0 and prefer lat/lon over latitude/longitude.
	meridianVeh := O("vehicleId", "V1", "lineId", "1", "lat", 41.2, "lon", 0.0, "latitude", 41.9, "longitude", 2.9)
	equatorVeh := O("vehicleId", "V2", "lineId", "1", "latitude", 0.0, "longitude", 2.4)
	if la, lo, ok := validCoordPair(latOf(meridianVeh), lonOf(meridianVeh)); !ok || la != 41.2 || lo != 0.0 {
		t.Fatalf("latOf/lonOf meridian = (%v, %v, %v), want (41.2, 0.0, true)", la, lo, ok)
	}
	if la, lo, ok := validCoordPair(latOf(equatorVeh), lonOf(equatorVeh)); !ok || la != 0.0 || lo != 2.4 {
		t.Fatalf("latOf/lonOf equator = (%v, %v, %v), want (0.0, 2.4, true)", la, lo, ok)
	}
	invalidVeh := O("vehicleId", "V3", "lat", "", "lon", nil)
	if _, _, ok := validCoordPair(latOf(invalidVeh), lonOf(invalidVeh)); ok {
		t.Fatalf("latOf/lonOf invalid vehicle should not validate")
	}

	// 2. recordVehicleState / vehicleHistory preserves 0.0 coordinates.
	tr.recordVehicleState(meridianVeh)
	tr.recordVehicleState(equatorVeh)
	hv1, ok := tr.vehicleHistory.Get("V1")
	if !ok {
		t.Fatalf("expected V1 in vehicleHistory")
	}
	if h := hv1.(*Obj); h.Num("lat") != 41.2 || h.Num("lon") != 0.0 {
		t.Errorf("V1 history coords = (%v, %v), want (41.2, 0.0)", h.Num("lat"), h.Num("lon"))
	}
	hv2, ok := tr.vehicleHistory.Get("V2")
	if !ok {
		t.Fatalf("expected V2 in vehicleHistory")
	}
	if h := hv2.(*Obj); h.Num("lat") != 0.0 || h.Num("lon") != 2.4 {
		t.Errorf("V2 history coords = (%v, %v), want (0.0, 2.4)", h.Num("lat"), h.Num("lon"))
	}

	// 3. getNearbyStops keeps stops at (41.2, 0.0) and (0.0, 2.4) and ignores invalid stops.
	tr.allStopsMap.Set("M1", O("id", "M1", "name", "Meridian Stop", "lat", 41.2, "lon", 0.0, "lineas", []any{}))
	tr.allStopsMap.Set("E1", O("id", "E1", "name", "Equator Stop", "lat", 0.0, "lon", 2.4, "lineas", []any{}))
	tr.allStopsMap.Set("BAD", O("id", "BAD", "name", "Bad Stop", "lat", nil, "lon", "", "lineas", []any{}))

	nearM := tr.getNearbyStops(41.2, 0.0, 500.0, 5.0)
	if len(nearM) != 1 || jsString(asObj(nearM[0]).Get("id")) != "M1" {
		t.Fatalf("getNearbyStops(41.2, 0.0) = %v, want [M1]", nearM)
	}
	nearE := tr.getNearbyStops(0.0, 2.4, 500.0, 5.0)
	if len(nearE) != 1 || jsString(asObj(nearE[0]).Get("id")) != "E1" {
		t.Fatalf("getNearbyStops(0.0, 2.4) = %v, want [E1]", nearE)
	}

	// 4. matchVehicleToRouteIndex uses zero-coordinate vehicles to pick route index 1 over 0.
	routeFar := O("name", "Far", "coords", []any{
		O("Latitude", 42.0, "Longitude", 3.0),
		O("Latitude", 42.1, "Longitude", 3.1),
	})
	routeMeridian := O("name", "Meridian", "coords", []any{
		O("Latitude", 41.19, "Longitude", 0.0),
		O("Latitude", 41.21, "Longitude", 0.0),
	})
	routeEquator := O("name", "Equator", "coords", []any{
		O("Latitude", 0.0, "Longitude", 2.39),
		O("Latitude", 0.0, "Longitude", 2.41),
	})
	if idx := tr.matchVehicleToRouteIndex(O("lat", 41.2, "lon", 0.0), []*Obj{routeFar, routeMeridian}); idx != 1 {
		t.Errorf("matchVehicleToRouteIndex(41.2, 0.0) = %d, want 1", idx)
	}
	if idx := tr.matchVehicleToRouteIndex(O("latitude", 0.0, "longitude", 2.4), []*Obj{routeFar, routeEquator}); idx != 1 {
		t.Errorf("matchVehicleToRouteIndex(0.0, 2.4) = %d, want 1", idx)
	}

	// 5. stitchAnonymousVehicles recovers ID for anonymous vehicles at (41.2, 0.0) and (0.0, 2.4).
	now := float64(nowMs())
	tr.vehicleHistory.Set("2670", O("vehicleId", "2670", "lineId", "1", "direction", "1", "lat", 41.2, "lon", 0.0, "lastSeen", now-10000))
	tr.vehicleHistory.Set("2671", O("vehicleId", "2671", "lineId", "1", "direction", "1", "lat", 0.0, "lon", 2.4, "lastSeen", now-10000))

	anonMeridian := O("vehicleId", "Bus", "vehicleRef", "Bus", "lat", 41.2001, "lon", 0.0)
	tr.stitchAnonymousVehicles([]any{anonMeridian}, "1", []*Obj{routeFar, routeMeridian}, now)
	if jsString(anonMeridian.Get("vehicleId")) != "2670" {
		t.Errorf("stitchAnonymousVehicles meridian got %q, want 2670", jsString(anonMeridian.Get("vehicleId")))
	}

	anonEquator := O("vehicleId", "Bus", "vehicleRef", "Bus", "latitude", 0.0, "longitude", 2.4001)
	tr.stitchAnonymousVehicles([]any{anonEquator}, "1", []*Obj{routeFar, routeEquator}, now)
	if jsString(anonEquator.Get("vehicleId")) != "2671" {
		t.Errorf("stitchAnonymousVehicles equator got %q, want 2671", jsString(anonEquator.Get("vehicleId")))
	}

	// 6. applyOriginRegulation computes distToOrigin at (41.2, 0.0) both directly and via vehicleHistory.
	originStopMeridian := O("id", "ORIG1", "name", "Meridian Origin", "lat", 41.2, "lon", 0.0)
	destStopMeridian := O("id", "DEST1", "name", "Meridian Dest", "lat", 41.21, "lon", 0.0)
	tr.routesByID["1"] = []*Obj{
		O("id", "0", "name", "Meridian Route", "stops", []any{originStopMeridian, destStopMeridian}),
	}
	sched := getDirectionSchedule("1", "0", "weekday", "")
	if sched == nil || len(sched.Departures) == 0 {
		t.Fatalf("expected L1 dir 0 weekday schedule")
	}
	firstDep := sched.Departures[0]
	firstDepSec := timeStringToSeconds(firstDep)
	// Place clock 120s AFTER departure so regulating requires atOrigin (distToOrigin <= 350m).
	depDirect := O(
		"lineId", "1",
		"direction", "0",
		"departureTime", firstDep,
		"busCoords", O("lat", 41.2, "lon", 0.0),
		"speedKmh", 0.0,
	)
	tr.applyOriginRegulation(depDirect, tr.routesByID["1"][0], "ORIG1", "weekday", nowMs(), false, "", func() float64 {
		return firstDepSec + 120
	})
	if !truthy(depDirect.Get("isOriginRegulating")) {
		t.Errorf("applyOriginRegulation direct zero-lon failed to recognize vehicle at origin")
	}

	// History fallback with zero latitude (0.0, 2.4).
	originStopEquator := O("id", "ORIG2", "name", "Equator Origin", "latitude", 0.0, "longitude", 2.4)
	tr.routesByID["1"] = []*Obj{
		O("id", "0", "name", "Equator Route", "stops", []any{originStopEquator, destStopMeridian}),
	}
	targetNow := nowMs()
	tr.vehicleHistory.Set("2680", O("vehicleId", "2680", "lat", 0.0, "lon", 2.4, "timestamp", float64(targetNow-5000), "speedKmh", 0.0))
	depHist := O(
		"lineId", "1",
		"direction", "0",
		"departureTime", firstDep,
	)
	tr.applyOriginRegulation(depHist, tr.routesByID["1"][0], "ORIG2", "weekday", targetNow, true, "2680", func() float64 {
		return firstDepSec + 120
	})
	if !truthy(depHist.Get("isOriginRegulating")) {
		t.Errorf("applyOriginRegulation history zero-lat failed to recognize vehicle at origin")
	}

	// 7. getTargetStopETA preserves 0.0 in targetStop.lat / targetStop.lon.
	tr.routesData = O("lines", []any{O("id", "1", "name", "L1", "color", "#009485")})
	tr.routesByID["1"] = []*Obj{
		O("id", "0", "name", "Meridian Route", "stops", []any{
			O("id", "ZM1", "name", "Meridian Stop", "lat", 41.2, "lon", 0.0),
			O("id", "ZE1", "name", "Equator Stop", "latitude", 0.0, "longitude", 2.4),
		}),
	}
	etaM := tr.getTargetStopETA("1", "ZM1", "0", O("skipSiri", true))
	if etaM == nil {
		t.Fatalf("getTargetStopETA ZM1 returned nil")
	}
	tsM := asObj(etaM.Get("targetStop"))
	if la, lo, ok := validCoordPair(tsM.Get("lat"), tsM.Get("lon")); !ok || la != 41.2 || lo != 0.0 {
		t.Errorf("targetStop ZM1 coords = (%v, %v, %v), want (41.2, 0.0, true)", la, lo, ok)
	}
	etaE := tr.getTargetStopETA("1", "ZE1", "0", O("skipSiri", true))
	if etaE == nil {
		t.Fatalf("getTargetStopETA ZE1 returned nil")
	}
	tsE := asObj(etaE.Get("targetStop"))
	if la, lo, ok := validCoordPair(tsE.Get("lat"), tsE.Get("lon")); !ok || la != 0.0 || lo != 2.4 {
		t.Errorf("targetStop ZE1 coords = (%v, %v, %v), want (0.0, 2.4, true)", la, lo, ok)
	}
}
