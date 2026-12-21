package main

import (
	"math"
	"time"
)

// ambDelayMaxApproachSec limits AMB GPS delay observations to buses close to
// the next stop so GPS-based arrival estimates stay accurate without needing
// moventis.es GetTiemposParada predictions to be online.
const ambDelayMaxApproachSec = 180.0

// recordAmbDelays logs timetable-matched delay observations from fresh,
// identified AMB GPS pings into movDelayTracker so C-10/C-20/C-30 punctuality
// keeps accumulating even when moventis.es stop predictions stall or time out.
func recordAmbDelays(byLine map[string][]ambVeh, now time.Time) {
	if len(byLine) == 0 {
		return
	}
	mp := movLive.Load()
	if mp == nil || mp.delays == nil {
		return
	}
	snap := mp.snap.Load()
	if snap == nil || snap.Static == nil || len(snap.Lines) == 0 {
		return
	}
	s := snap.Static
	gc := gencatData()
	for _, lineID := range snap.Lines {
		line, ok := s.Lines[lineID]
		if !ok || line.Code == "" {
			continue
		}
		vs := byLine[ambNormLine(line.Code)]
		if len(vs) == 0 {
			continue
		}
		routes := s.Routes[lineID]
		for _, v := range vs {
			recordAmbVehDelay(mp, s, lineID, line.Code, routes, v, now, gc)
		}
	}
}

func recordAmbVehDelay(mp *movPoller, s *movStatic, lineID int, lineCode string, routes []movRoute, v ambVeh, now time.Time, gc *gcData) {
	if v.VehID == "" || !v.ObservedAt.Equal(now) {
		return // live identified fixes only
	}
	rt := movSelectRouteForAmb(routes, v)
	if rt == nil || len(rt.Stops) < 2 {
		return
	}
	busKm, _, _, ok := movKmNearDir(*rt, v.Lat, v.Lon, v.Bearing, v.HasBearing)
	if !ok || busKm <= rt.Stops[0].Km+0.15 {
		return // off-route or still at origin departure bay
	}
	if !v.MoveAt.IsZero() && now.Sub(v.MoveAt) > 2*time.Minute {
		return // stationary (regulating at terminus or parked/frozen mid-route)
	}
	nextIdx := -1
	for i := 1; i < len(rt.Stops); i++ {
		if rt.Stops[i].Km >= busKm {
			nextIdx = i
			break
		}
	}
	if nextIdx < 0 {
		return
	}
	st := rt.Stops[nextIdx]
	speedKmh := v.SpeedKmh
	if speedKmh < 12 || speedKmh > 65 {
		speedKmh = movDefaultSpeedKmh
	}
	speedKmh = math.Max(18, math.Min(50, speedKmh))
	etaSec := (math.Max(0, st.Km-busKm) / speedKmh) * 3600
	if etaSec < 0 || etaSec > ambDelayMaxApproachSec {
		return
	}
	expected := now.Add(time.Duration(etaSec * float64(time.Second)))
	var matched time.Time
	src := ""
	if gc != nil {
		gcDir := gc.dirIDForRoute(lineID, *rt)
		if m, ok := gc.nearestDepartureForDir(lineID, st.ID, gcDir, expected, movDelayMaxEarly, movDelayMaxLate); ok {
			matched = m
			src = "amb_gps_gtfs"
		}
	}
	if matched.IsZero() && mp.sched != nil {
		dirStr := numToString(float64(movDirectionOf(routes, rt.Trayecto)))
		if cached := mp.sched.lookup(lineID, st.ID, now); len(cached) > 0 {
			var list []string
			for dest, times := range cached {
				if d, _ := movMatchRoute(routes, dest); d == dirStr {
					list = append(list, times...)
				}
			}
			if m, ok := matchMovSched(list, expected, movDelayMaxEarly, movDelayMaxLate); ok {
				matched = m
				src = "amb_gps_sched"
			}
		}
	}
	if matched.IsZero() {
		return
	}
	mp.delays.recordObs(lineID, lineCode, st.ID, matched, etaSec, now, src)
}
