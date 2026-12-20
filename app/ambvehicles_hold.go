package main

import (
	"math"
	"time"
)

const (
	// ambVehTerminalHoldFallback applies when neither the published timetable
	// (gcLoaded) nor live Moventis predictions know the next departure.
	ambVehTerminalHoldFallback = 20 * time.Minute
	// ambVehTerminalHoldMax is a hard sanity ceiling so a parked bus can never
	// linger overnight or across a multi-hour service gap.
	ambVehTerminalHoldMax = 90 * time.Minute
	// ambVehTerminalHoldGrace keeps the marker visible briefly past the next
	// scheduled departure in case the bus leaves late or AMB's wake-up ping lags.
	ambVehTerminalHoldGrace = 5 * time.Minute
)

func ambVehHoldMax(v ambVeh) time.Duration {
	if v.VehID != "" && !v.MoveAt.IsZero() && v.ObservedAt.Sub(v.MoveAt) > 2*time.Minute {
		return ambVehTerminalHoldMax
	}
	return ambVehCarryMax
}

func ambAtTerminus(rt *movRoute, lat, lon float64) bool {
	if rt == nil || len(rt.Stops) < 2 {
		return false
	}
	return haversineKm(lat, lon, rt.Stops[0].Lat, rt.Stops[0].Lon) <= 0.15 ||
		haversineKm(lat, lon, rt.Stops[len(rt.Stops)-1].Lat, rt.Stops[len(rt.Stops)-1].Lon) <= 0.15
}

// ambNextTerminalDeparture finds the earliest upcoming departure at or near the
// parked terminus coordinates (checking both the route's own terminus and any
// opposite-direction origin stop within 150 m). It returns (dep, true) when a
// departure source (gcLoaded timetable or fresh Moventis prediction) is known;
// a zero dep with known=true means no trip departs before the end of service.
func ambNextTerminalDeparture(s *movStatic, lineID int, lat, lon float64, preds map[[3]int]movPrediction, obsAt, now time.Time) (dep time.Time, known bool) {
	if s == nil {
		return time.Time{}, false
	}
	routes := s.Routes[lineID]
	if g := gcLoaded; g != nil {
		seen := map[int]bool{}
		var best time.Time
		anyKnown := false
		for _, rt := range routes {
			if len(rt.Stops) < 2 {
				continue
			}
			for _, st := range []movStop{rt.Stops[0], rt.Stops[len(rt.Stops)-1]} {
				if seen[st.ID] || haversineKm(lat, lon, st.Lat, st.Lon) > 0.15 {
					continue
				}
				seen[st.ID] = true
				d, ok := g.nextDeparture(lineID, st.ID, obsAt)
				if !ok {
					continue
				}
				anyKnown = true
				if !d.IsZero() && (best.IsZero() || d.Before(best)) {
					best = d
				}
			}
		}
		if anyKnown {
			return best, true
		}
	}
	if len(preds) > 0 {
		var best time.Time
		for _, rt := range routes {
			if len(rt.Stops) == 0 || haversineKm(lat, lon, rt.Stops[0].Lat, rt.Stops[0].Lon) > 0.15 {
				continue
			}
			pr, ok := preds[[3]int{rt.LineID, rt.Trayecto, rt.Stops[0].ID}]
			if !ok || now.Sub(pr.At) > movObsMaxAge || pr.At.Sub(now) > 5*time.Second {
				continue
			}
			for _, e := range pr.EtaSec {
				d := pr.At.Add(time.Duration(math.Round(e)) * time.Second)
				if d.Before(obsAt) {
					continue
				}
				if best.IsZero() || d.Before(best) {
					best = d
				}
			}
		}
		if !best.IsZero() {
			return best, true
		}
	}
	return time.Time{}, false
}

// ambShouldHoldTerminalLayover decides whether an identified bus that went
// quiet while parked at a terminus should stay pinned as estimated/regulating.
func ambShouldHoldTerminalLayover(s *movStatic, lineID int, v ambVeh, rt *movRoute, lat, lon float64, preds map[[3]int]movPrediction, obsAt, now time.Time, stationaryBeforeDrop time.Duration) bool {
	if v.VehID == "" || stationaryBeforeDrop <= 2*time.Minute || !ambAtTerminus(rt, lat, lon) {
		return false
	}
	age := now.Sub(obsAt)
	if age > ambVehTerminalHoldMax {
		return false
	}
	if dep, known := ambNextTerminalDeparture(s, lineID, lat, lon, preds, obsAt, now); known {
		if dep.IsZero() || dep.Sub(obsAt) > ambVehTerminalHoldMax {
			return false
		}
		return !now.After(dep.Add(ambVehTerminalHoldGrace))
	}
	return age <= ambVehTerminalHoldFallback
}
