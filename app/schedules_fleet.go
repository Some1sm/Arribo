package main

// Mataró Bus scheduled fleet requirement sizing, service windows, and
// vehicle fleet registry helpers (ported from src/data/mataroFleet.js).

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// --- fleet requirement --------------------------------------------------

type fleetIvKey struct {
	line, day, season string
	t0, t1            float64
}

var (
	fleetIvCache   = map[fleetIvKey][2][]float64{}
	fleetIvCacheMu sync.Mutex
)

func countAtOrBelow(sorted []float64, x float64) int {
	return sort.Search(len(sorted), func(i int) bool { return sorted[i] > x })
}

// getScheduledFleetRequirement: whole-line peak concurrent trips over the next
// hour (hasNow) or the whole day.
func getScheduledFleetRequirement(lineID, dayType string, nowSec float64, hasNow bool, season string) float64 {
	normLine := normalizeLineId(lineID)
	normDay := normalizeDayType(dayType)
	s0 := getDirectionSchedule(normLine, "0", normDay, season)
	s1 := getDirectionSchedule(normLine, "1", normDay, season)
	if s0 == nil || s1 == nil {
		return 1
	}
	if len(s0.Departures) == 0 && len(s1.Departures) == 0 {
		return 0
	}
	t0 := s0.TotalTravelSec
	if t0 == 0 {
		t0 = s0.TotalTravelMinutes * 60
	}
	if t0 == 0 {
		t0 = 1800
	}
	t1 := s1.TotalTravelSec
	if t1 == 0 {
		t1 = s1.TotalTravelMinutes * 60
	}
	if t1 == 0 {
		t1 = 1800
	}
	key := fleetIvKey{normLine, normDay, normalizeSeason(season), t0, t1}
	fleetIvCacheMu.Lock()
	iv, ok := fleetIvCache[key]
	if !ok {
		var starts, ends []float64
		for _, d := range s0.Departures {
			s := timeStringToSec(d)
			starts = append(starts, s)
			ends = append(ends, s+t0+60)
		}
		for _, d := range s1.Departures {
			s := timeStringToSec(d)
			starts = append(starts, s)
			ends = append(ends, s+t1+60)
		}
		sort.Float64s(starts)
		sort.Float64s(ends)
		iv = [2][]float64{starts, ends}
		fleetIvCache[key] = iv
	}
	fleetIvCacheMu.Unlock()
	starts, ends := iv[0], iv[1]
	if hasNow {
		if len(starts) == 0 {
			return 0
		}
		first := math.Max(0, starts[0]-1200)
		last := starts[len(starts)-1] + math.Max(t0, t1)
		if nowSec < first || nowSec > last {
			return 0
		}
	}
	if len(starts) == 0 {
		return 0
	}
	winStart, winEnd := 0.0, 86400.0
	if hasNow {
		winStart = nowSec
		winEnd = math.Min(86400, nowSec+3600)
	}
	maxC := 0
	for s := winStart; s <= winEnd; s += 30 {
		c := countAtOrBelow(starts, s) - countAtOrBelow(ends, s)
		if c > maxC {
			maxC = c
		}
	}
	if hasNow {
		return float64(maxC)
	}
	return math.Max(1, float64(maxC))
}

// ServiceWindow is getServiceWindow's result.
type ServiceWindow struct {
	StartSec, EndSec, FirstDepartureSec, LastStopSec float64
}

var reLeadingL = regexp.MustCompile(`(?i)^l`)

func getServiceWindow(lineID, dayType, season string) *ServiceWindow {
	lID := reLeadingL.ReplaceAllString(lineID, "")
	sched := getLineSchedule(lID, season)
	if sched == nil || sched.Directions == nil {
		return nil
	}
	day := normalizeDayType(dayType)
	minO := math.Inf(1)
	maxE := math.Inf(-1)
	for _, dk := range sched.DirKeys {
		dir := sched.Directions[dk]
		if dir.Invalid != "" {
			continue
		}
		trips := dir.DayTrips[day]
		if len(trips) > 0 {
			for _, t := range trips {
				first, last := math.NaN(), math.NaN()
				for _, v := range t.S {
					if isFinite(v) {
						if math.IsNaN(first) {
							first = v
						}
						last = v
					}
				}
				if !math.IsNaN(first) && first < minO {
					minO = first
				}
				if !math.IsNaN(last) && last > maxE {
					maxE = last
				}
			}
		} else {
			travel := dir.DayTravelSec[day]
			if travel == 0 {
				travel = dir.TotalTravelSec
			}
			if travel == 0 {
				travel = 1800
			}
			for _, clock := range dir.Schedules[day] {
				s := timeStringToSec(clock)
				if s < minO {
					minO = s
				}
				if s+travel > maxE {
					maxE = s + travel
				}
			}
		}
	}
	if !isFinite(minO) || !isFinite(maxE) {
		return nil
	}
	return &ServiceWindow{StartSec: minO - 15*60, EndSec: maxE + 20*60, FirstDepartureSec: minO, LastStopSec: maxE}
}

// --- mataroFleet -------------------------------------------------------

var reNonDigit = regexp.MustCompile(`[^0-9]`)

func normalizeVehicleId(raw any) string {
	if isNullish(raw) {
		return ""
	}
	return strings.TrimSpace(reNonDigit.ReplaceAllString(jsString(raw), ""))
}

func isHybridId(norm string) bool {
	n, err := strconv.Atoi(norm)
	return err == nil && n >= 2668 && n <= 2687 && strconv.Itoa(n) == norm
}

func getVehicleFleetInfo(raw any) *Obj {
	norm := normalizeVehicleId(raw)
	h := isHybridId(norm)
	pick := func(s string) any {
		if h {
			return s
		}
		return nil
	}
	var vid string
	if truthy(raw) {
		vid = jsString(raw)
	} else {
		vid = norm
	}
	var propulsion any = nil
	if h {
		propulsion = "hybrid"
	}
	return O(
		"vehicleId", vid,
		"propulsion", propulsion,
		"isElectric", false,
		"isHybrid", h,
		"badgeText", pick("Híbrid Eco"),
		"badgeIcon", pick("🌱"),
		"badgeClass", pick("fleet-hybrid"),
		"propulsionBadge", pick("🌱 Híbrid Eco"),
		"modelName", pick("Volvo 7900 Hybrid"),
		"isAccessible", true,
		"hasAirConditioning", nil,
		"emissionStandard", pick("Euro VI"),
	)
}
