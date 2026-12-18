package main

// Mataró Bus line/day normalization and stop/trip schedule lookup queries.

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	reMataroPrefix = regexp.MustCompile(`^mataro_?`)
	reLinePrefix   = regexp.MustCompile(`^line-?`)
	reLiniaPrefix  = regexp.MustCompile(`^linia-?`)
	reLDigit       = regexp.MustCompile(`^l([1-8])$`)
)

// normalizeLineId: '1', 'mataro_1', 'L1', 'Line 1' -> '1'..'8'.
func normalizeLineId(lineID string) string {
	clean := jsLower(jsTrim(lineID))
	clean = reMataroPrefix.ReplaceAllString(clean, "")
	clean = reLinePrefix.ReplaceAllString(clean, "")
	clean = reLiniaPrefix.ReplaceAllString(clean, "")
	clean = reLDigit.ReplaceAllString(clean, "$1")
	clean = jsTrim(clean)
	if clean == "" {
		return "1"
	}
	return clean
}

func normalizeDayType(dayType string) string {
	if dayType == "" {
		return "weekday"
	}
	s := jsLower(jsTrim(dayType))
	if strings.Contains(s, "dissabte") || strings.Contains(s, "sat") || s == "6" {
		return "saturday"
	}
	if strings.Contains(s, "diumenge") || strings.Contains(s, "festiu") || strings.Contains(s, "sun") || strings.Contains(s, "hol") || s == "0" || s == "7" {
		return "sunday"
	}
	return "weekday"
}

func toCatalanDayType(dayType string) string {
	switch normalizeDayType(dayType) {
	case "saturday":
		return "Dissabtes"
	case "sunday":
		return "Diumenges i Festius"
	}
	return "Feiners"
}

func getLineSchedule(lineID, season string) *SchedLine {
	grid := gridFor(season)
	if grid == nil {
		return nil
	}
	clean := normalizeLineId(lineID)
	if !mataroAgency.hasLine(clean) {
		return nil
	}
	return grid.lines[clean]
}

var reAllDigits = regexp.MustCompile(`^\d+$`)

// resolveDirectionKey maps '0'/'1' (index) or '11'/'12'/'21' (path id) onto a key.
func resolveDirectionKey(l *SchedLine, direction string) string {
	if l == nil || l.Directions == nil {
		return ""
	}
	key := jsTrim(direction)
	if key == "" {
		return ""
	}
	order := l.DirKeys
	if l.HasIndexOrder {
		order = l.DirectionIndexOrder
	}
	if reAllDigits.MatchString(key) {
		if n, err := strconv.Atoi(key); err == nil && n >= 0 && n < len(order) {
			return order[n]
		}
	}
	if _, ok := l.Directions[key]; ok {
		return key
	}
	for _, dk := range l.DirKeys {
		if l.Directions[dk].PathID == key {
			return dk
		}
	}
	return ""
}

func isDirectionUsable(lineID, direction, season string) bool {
	l := getLineSchedule(lineID, season)
	key := resolveDirectionKey(l, direction)
	if key == "" {
		return false
	}
	return l.Directions[key].Invalid == ""
}

// DirSchedule is the object getDirectionSchedule returns.
type DirSchedule struct {
	LineID              string
	Code                string
	LineName            string
	Color               string
	DirID               string
	PathID              string
	Direction           string
	DirectionName       string
	OriginStop          *Obj
	TerminalStop        *Obj
	Departures          []string
	Trips               []tripRow // index = position
	Stops               []*SchedStop
	StopsRaw            []any
	StopTravelSecMap    *Obj
	EstimatedStopIDs    []any
	TotalTravelSec      float64
	TotalTravelMinutes  float64
	TotalDistanceMeters float64
	TotalDistanceKm     float64
	AfternoonOnly       bool
	FirstTrip           any
	LastTrip            any
	TripsCount          int
}

func getDirectionSchedule(lineID, direction, dayType, season string) *DirSchedule {
	l := getLineSchedule(lineID, season)
	if l == nil {
		return nil
	}
	dk := resolveDirectionKey(l, direction)
	if dk == "" {
		return nil
	}
	d := l.Directions[dk]
	if d == nil || d.Invalid != "" {
		return nil
	}
	normDay := normalizeDayType(dayType)
	catDay := toCatalanDayType(dayType)
	deps, ok := d.Schedules[normDay]
	if !ok {
		deps = d.Schedules[catDay]
	}
	if deps == nil {
		deps = []string{}
	}
	var trips []tripRow
	if d.HasDayTrips {
		if t, ok := d.DayTrips[normDay]; ok {
			trips = t
		} else {
			trips = d.DayTrips[catDay]
		}
	}
	totalTravelSec := d.DayTravelSec[normDay]
	if totalTravelSec == 0 {
		totalTravelSec = d.TotalTravelSec
	}
	totalTravelMinutes := jsRound(totalTravelSec / 60)
	if totalTravelMinutes == 0 {
		totalTravelMinutes = d.TotalTravelMinutes
	}
	stm := d.DayStopTravelSec[normDay]
	if stm == nil {
		if d.HasStopTravelMap {
			stm = d.StopTravelSecMap
		} else {
			stm = O()
		}
	}
	est := []any{}
	if d.HasEstimated {
		est = append(est, d.EstimatedStops...)
	}
	ds := &DirSchedule{
		LineID: l.LineID, Code: l.Code, LineName: l.LineName, Color: l.Color,
		DirID: d.DirID, PathID: d.PathID, Direction: d.Direction, DirectionName: d.DirectionName,
		OriginStop: d.OriginStop, TerminalStop: d.TerminalStop,
		Departures: deps, Trips: trips, Stops: d.Stops, StopsRaw: d.StopsRaw,
		StopTravelSecMap: stm, EstimatedStopIDs: est,
		TotalTravelSec: totalTravelSec, TotalTravelMinutes: totalTravelMinutes,
		TotalDistanceMeters: d.TotalDistanceMeters, TotalDistanceKm: d.TotalDistanceKm,
		AfternoonOnly: d.AfternoonOnly[normDay],
		FirstTrip:     nil, LastTrip: nil, TripsCount: len(deps),
	}
	if ds.StopsRaw == nil {
		ds.StopsRaw = []any{}
	}
	if len(deps) > 0 {
		ds.FirstTrip = deps[0]
		ds.LastTrip = deps[len(deps)-1]
		if deps[0] == "" {
			ds.FirstTrip = nil
		}
		if deps[len(deps)-1] == "" {
			ds.LastTrip = nil
		}
	}
	return ds
}

// stopTravel returns stopTravelSecMap[id] (ok=false when absent).
func (ds *DirSchedule) stopTravel(id string) (float64, bool) {
	v := ds.StopTravelSecMap.Get(id)
	if isUndef(v) {
		return 0, false
	}
	return jsNumber(v), !isNullish(v)
}

func (ds *DirSchedule) stopIndex(id string) int {
	for i, s := range ds.Stops {
		if s.ID == id {
			return i
		}
	}
	return -1
}

type TripAtStop struct {
	TripIndex      int
	OriginSec      float64 // NaN = null
	StopSec        float64
	FirstStopIndex int
	LastStopIndex  int
}

func getTripsServingStop(lineID, direction, stopID, dayType, season string) []TripAtStop {
	ds := getDirectionSchedule(lineID, direction, dayType, season)
	if ds == nil {
		return nil
	}
	idx := ds.stopIndex(stopID)
	if idx < 0 {
		return nil
	}
	if len(ds.Trips) > 0 {
		var out []TripAtStop
		for ti, t := range ds.Trips {
			if idx >= len(t.S) {
				continue
			}
			stopSec := t.S[idx]
			if math.IsNaN(stopSec) || math.IsInf(stopSec, 0) {
				continue
			}
			first, last := -1, -1
			for i, v := range t.S {
				if !math.IsNaN(v) {
					if first == -1 {
						first = i
					}
					last = i
				}
			}
			origin := math.NaN()
			if len(t.S) > 0 && !math.IsNaN(t.S[0]) {
				origin = t.S[0]
			}
			out = append(out, TripAtStop{TripIndex: ti, OriginSec: origin, StopSec: stopSec, FirstStopIndex: first, LastStopIndex: last})
		}
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].StopSec != out[j].StopSec {
				return out[i].StopSec < out[j].StopSec
			}
			return out[i].TripIndex < out[j].TripIndex
		})
		return out
	}
	travel, _ := ds.stopTravel(stopID)
	if v := ds.StopTravelSecMap.Get(stopID); isNullish(v) {
		travel = 0
	}
	out := make([]TripAtStop, 0, len(ds.Departures))
	for i, dep := range ds.Departures {
		o := timeStringToSec(dep)
		out = append(out, TripAtStop{TripIndex: i, OriginSec: o, StopSec: o + travel, FirstStopIndex: 0, LastStopIndex: len(ds.Stops) - 1})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StopSec < out[j].StopSec })
	return out
}

func posMod(a, m float64) float64 { return math.Mod(math.Mod(a, m)+m, m) }

// getTripStopTime: published seconds-of-day of the trip leaving its origin at
// originDep ('HH:MM') at stopID; ok=false when none.
func getTripStopTime(lineID, direction, originDep, stopID, dayType, season string) (float64, bool) {
	ds := getDirectionSchedule(lineID, direction, dayType, season)
	if ds == nil {
		return 0, false
	}
	idx := ds.stopIndex(stopID)
	if idx < 0 {
		return 0, false
	}
	target := timeStringToSec(originDep)
	if len(ds.Trips) > 0 {
		for _, t := range ds.Trips {
			if len(t.S) == 0 || math.IsNaN(t.S[0]) {
				continue
			}
			if posMod(t.S[0], 86400) == target {
				if idx < len(t.S) && isFinite(t.S[idx]) {
					return t.S[idx], true
				}
				return 0, false
			}
		}
		return 0, false
	}
	found := false
	for _, d := range ds.Departures {
		if d == originDep {
			found = true
			break
		}
	}
	if !found {
		return 0, false
	}
	v := ds.StopTravelSecMap.Get(stopID)
	if isNullish(v) {
		return 0, false
	}
	return target + jsNumber(v), true
}

// getStopTravelTime is the median-profile offset (interpolation only).
func getStopTravelTime(lineID, direction, stopID, dayType, season string) float64 {
	ds := getDirectionSchedule(lineID, direction, dayType, season)
	if ds == nil || ds.StopTravelSecMap == nil {
		return 0
	}
	v := ds.StopTravelSecMap.Get(stopID)
	if !truthy(v) {
		return 0
	}
	return jsNumber(v)
}

func hasStopInSchedule(lineID, direction, stopID, dayType, season string) bool {
	ds := getDirectionSchedule(lineID, direction, dayType, season)
	return ds != nil && ds.stopIndex(stopID) >= 0
}

func getDeparturesForStop(lineID, direction, stopID, dayType, season string) []string {
	trips := getTripsServingStop(lineID, direction, stopID, dayType, season)
	out := make([]string, 0, len(trips))
	for _, t := range trips {
		p := posMod(t.StopSec, 86400)
		out = append(out, pad2(int(math.Floor(p/3600)))+":"+pad2(int(math.Floor(math.Mod(p, 3600)/60))))
	}
	return out
}

// timeStringToSec (mataroSchedules) uses parseInt per part.
func timeStringToSec(s string) float64 {
	if s == "" {
		return 0
	}
	p := strings.Split(s, ":")
	get := func(i int) float64 {
		if i >= len(p) {
			return 0
		}
		n := parseIntJS(p[i])
		if math.IsNaN(n) {
			return 0
		}
		return n
	}
	return get(0)*3600 + get(1)*60 + get(2)
}

func getAllScheduleLines(season string) []any {
	grid := gridFor(season)
	if grid == nil {
		return []any{}
	}
	out := []any{}
	for _, k := range grid.keys {
		l := grid.lines[k]
		order := l.DirKeys
		if l.HasIndexOrder {
			order = l.DirectionIndexOrder
		}
		dirs := []any{}
		for _, dk := range order {
			d := l.Directions[dk]
			if d == nil || d.Invalid != "" {
				continue
			}
			dirs = append(dirs, O(
				"dirId", d.DirID, "pathId", d.PathID, "name", d.DirectionName,
				"stopsCount", d.StopsCount, "distanceKm", d.TotalDistanceKm, "travelMinutes", d.TotalTravelMinutes,
				"weekdayTrips", d.ScheduleStats["weekday"].Count,
				"saturdayTrips", d.ScheduleStats["saturday"].Count,
				"sundayTrips", d.ScheduleStats["sunday"].Count,
			))
		}
		out = append(out, O("id", l.LineID, "code", l.Code, "name", l.LineName, "color", l.Color,
			"agency", l.Agency, "operator", l.Operator, "directions", dirs))
	}
	return out
}

// getScheduleValidity mirrors mataroSchedules.getScheduleValidity.
func getScheduleValidity() *Obj {
	a := activeGrid()
	meta := a.meta
	seasonsAvail := []any{}
	for _, k := range seasonKeys {
		seasonsAvail = append(seasonsAvail, k)
	}
	add := func(o *Obj) *Obj {
		return o.Set("season", a.res.Season).Set("seasonSource", a.res.Source).
			Set("seasonKnown", a.res.Known).Set("seasonsAvailable", seasonsAvail).
			Set("usingSeasonsFile", a.usingSeasons)
	}
	source := ""
	if truthy(meta.Get("source")) {
		source = meta.Str("source")
	}
	vu := meta.Get("validUntil")
	if !truthy(vu) {
		return add(O("validUntil", nil, "expired", false, "known", false, "source", source))
	}
	validUntil := jsString(vu)
	expiry, ok := parseDateJS(validUntil + "T23:59:59Z")
	o := O("validUntil", validUntil, "known", ok, "expired", ok && nowMs() > expiry, "source", source)
	return add(o)
}

// activeSeasonObj is getActiveSeason() with no argument.
func activeSeasonObj() *Obj {
	a := activeGrid()
	return O("season", a.res.Season, "source", a.res.Source, "known", a.res.Known, "window", a.res.Window.toObj(), "usingSeasonsFile", a.usingSeasons)
}
