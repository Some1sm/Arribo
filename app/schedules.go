package main

// Mataró Bus timetable JSON loading, season day-alias expansion, and active
// season grid selection (ported from the former src/data/mataroSchedules.js).

import (
	"math"
	"os"
	"strconv"
	"sync"
)

// SchedStop is one stop of a direction; Raw keeps the file's own object so
// it serializes exactly as Node returns it.
type SchedStop struct {
	ID   string
	Seq  float64
	Name string
	Lat  float64
	Lon  float64
	Raw  *Obj
}

type tripRow struct {
	S []float64 // NaN = null (stop not served)
}

type dayStats struct {
	Count float64 `json:"count"`
}

type SchedDirection struct {
	DirID               string
	PathID              string
	Direction           string
	DirectionName       string
	OriginStop          *Obj
	TerminalStop        *Obj
	StopsCount          any
	TotalDistanceMeters float64
	TotalDistanceKm     float64
	TotalTravelSec      float64
	TotalTravelMinutes  float64
	AfternoonOnly       map[string]bool
	Schedules           map[string][]string
	ScheduleStats       map[string]dayStats
	StopTravelSecMap    *Obj // integer-like keys -> seconds
	HasStopTravelMap    bool
	Stops               []*SchedStop
	StopsRaw            []any
	DayStopTravelSec    map[string]*Obj
	DayTravelSec        map[string]float64
	EstimatedStops      []any
	HasEstimated        bool
	DayTrips            map[string][]tripRow
	HasDayTrips         bool
	Invalid             string
}

type SchedLine struct {
	LineID              string
	Code                string
	LineName            string
	Color               string
	Agency              string
	Operator            string
	Directions          map[string]*SchedDirection
	DirKeys             []string // Object.keys(directions)
	DirectionIndexOrder []string
	HasIndexOrder       bool
}

type schedGrid struct {
	lines map[string]*SchedLine
	keys  []string // grid keys in Object.keys order (excluding _meta)
	meta  *Obj
}

var (
	seasonGrids map[string]*schedGrid
	seasonKeys  []string
	seasonsMeta *Obj
	legacyGrid  *schedGrid
	scheduleMu  sync.Mutex
)

// loadSchedules reads the seasons file (and the legacy file, which is only
// served when the seasons file has no grid for the season in force).
func loadSchedules(seasonsPath, legacyPath string) error {
	b, err := os.ReadFile(legacyPath)
	if err != nil {
		return err
	}
	v, err := parseJSON(b)
	if err != nil {
		return err
	}
	loadedLegacy := buildGrid(v.(*Obj))

	var loadedMeta *Obj
	var loadedGrids map[string]*schedGrid
	var loadedKeys []string
	if sb, err := os.ReadFile(seasonsPath); err == nil {
		if sv, err := parseJSON(sb); err == nil {
			if root, _ := sv.(*Obj); root != nil {
				loadedMeta = root.ObjAt("_meta")
				if seasons := root.ObjAt("seasons"); seasons != nil {
					loadedGrids = map[string]*schedGrid{}
					loadedKeys = seasons.Keys()
					for _, k := range loadedKeys {
						if g, ok := seasons.Get(k).(*Obj); ok {
							restoreSeasonDayAliases(g)
							loadedGrids[k] = buildGrid(g)
						}
					}
				}
			}
		}
	}

	scheduleMu.Lock()
	legacyGrid = loadedLegacy
	if loadedMeta != nil {
		seasonsMeta = loadedMeta
	}
	if loadedGrids != nil {
		seasonGrids = loadedGrids
		seasonKeys = loadedKeys
	}
	activeCache = nil
	scheduleMu.Unlock()
	return nil
}

// dayAliasOrder is the key order the seasons file used to hold in dayTrips
// and schedules. The alias keys were exact copies of their day type, so the
// file now stores only weekday / saturday / sunday (scripts/lib/dataJson.js)
// and the loader puts the copies back, in this order, before anything reads
// the grid.
var dayAliasOrder = [...]struct{ key, day string }{
	{"weekday", ""},
	{"Feiners", "weekday"},
	{"saturday", ""},
	{"Dissabtes", "saturday"},
	{"sunday", ""},
	{"Diumenges i Festius", "sunday"},
	{"festius", "sunday"},
}

func restoreSeasonDayAliases(grid *Obj) {
	for _, lk := range grid.Keys() {
		line, _ := grid.Get(lk).(*Obj)
		if lk == "_meta" || line == nil {
			continue
		}
		dirs := line.ObjAt("directions")
		if dirs == nil {
			continue
		}
		for _, dk := range dirs.Keys() {
			d, _ := dirs.Get(dk).(*Obj)
			if d == nil {
				continue
			}
			for _, field := range [...]string{"dayTrips", "schedules"} {
				if m := d.ObjAt(field); m != nil {
					d.Set(field, withDayAliases(m))
				}
			}
		}
	}
}

// withDayAliases returns m with each missing alias key set to a copy of its
// day type, in dayAliasOrder, followed by any other keys m holds. A map that
// already has every alias (a file written before the aliases were dropped)
// comes back unchanged.
func withDayAliases(m *Obj) *Obj {
	complete := true
	for _, a := range dayAliasOrder {
		if a.day != "" && !m.Has(a.key) && m.Has(a.day) {
			complete = false
			break
		}
	}
	if complete {
		return m
	}
	out := O()
	for _, a := range dayAliasOrder {
		switch {
		case m.Has(a.key):
			out.Set(a.key, m.Get(a.key))
		case a.day != "" && m.Has(a.day):
			out.Set(a.key, deepClone(m.Get(a.day)))
		}
	}
	for _, k := range m.Keys() {
		if !out.Has(k) {
			out.Set(k, m.Get(k))
		}
	}
	return out
}

func buildGrid(g *Obj) *schedGrid {
	grid := &schedGrid{lines: map[string]*SchedLine{}, meta: g.ObjAt("_meta")}
	for _, k := range g.Keys() {
		if k == "_meta" {
			continue
		}
		lo, ok := g.Get(k).(*Obj)
		if !ok {
			continue
		}
		grid.keys = append(grid.keys, k)
		grid.lines[k] = buildLine(lo)
	}
	return grid
}

func buildLine(lo *Obj) *SchedLine {
	l := &SchedLine{
		LineID: lo.Str("lineId"), Code: lo.Str("code"), LineName: lo.Str("lineName"),
		Color: lo.Str("color"), Agency: lo.Str("agency"), Operator: lo.Str("operator"),
		Directions: map[string]*SchedDirection{},
	}
	if dirs := lo.ObjAt("directions"); dirs != nil {
		l.DirKeys = dirs.Keys()
		for _, dk := range l.DirKeys {
			if d, ok := dirs.Get(dk).(*Obj); ok {
				l.Directions[dk] = buildDirection(d)
			}
		}
	}
	if arr := lo.Arr("directionIndexOrder"); arr != nil {
		l.HasIndexOrder = true
		for _, x := range arr {
			l.DirectionIndexOrder = append(l.DirectionIndexOrder, jsString(x))
		}
	}
	return l
}

func buildDirection(d *Obj) *SchedDirection {
	sd := &SchedDirection{
		DirID: d.Str("dirId"), PathID: d.Str("pathId"), Direction: d.Str("direction"),
		DirectionName: d.Str("directionName"),
		OriginStop:    d.ObjAt("originStop"), TerminalStop: d.ObjAt("terminalStop"),
		StopsCount:          d.Get("stopsCount"),
		TotalDistanceMeters: numOrZero(d.Get("totalDistanceMeters")),
		TotalDistanceKm:     numOrZero(d.Get("totalDistanceKm")),
		TotalTravelSec:      numOrZero(d.Get("totalTravelSec")),
		TotalTravelMinutes:  numOrZero(d.Get("totalTravelMinutes")),
		AfternoonOnly:       map[string]bool{},
		Schedules:           map[string][]string{},
		ScheduleStats:       map[string]dayStats{},
		DayStopTravelSec:    map[string]*Obj{},
		DayTravelSec:        map[string]float64{},
		DayTrips:            map[string][]tripRow{},
	}
	if v, ok := d.Get("_invalid").(string); ok {
		sd.Invalid = v
	} else if truthy(d.Get("_invalid")) {
		sd.Invalid = jsString(d.Get("_invalid"))
	}
	if ao := d.ObjAt("afternoonOnly"); ao != nil {
		for _, k := range ao.Keys() {
			sd.AfternoonOnly[k] = truthy(ao.Get(k))
		}
	}
	if sc := d.ObjAt("schedules"); sc != nil {
		for _, k := range sc.Keys() {
			arr, ok := sc.Get(k).([]any)
			if !ok {
				continue // `schedules[day] || ...` falls through on null
			}
			list := make([]string, 0, len(arr))
			for _, x := range arr {
				list = append(list, jsString(x))
			}
			sd.Schedules[k] = list
		}
	}
	if st := d.ObjAt("scheduleStats"); st != nil {
		for _, k := range st.Keys() {
			if o := st.ObjAt(k); o != nil {
				sd.ScheduleStats[k] = dayStats{Count: numOrZero(o.Get("count"))}
			}
		}
	}
	if m := d.ObjAt("stopTravelSecMap"); m != nil {
		sd.StopTravelSecMap = m
		sd.HasStopTravelMap = true
	}
	sd.StopsRaw = d.Arr("stops")
	for _, x := range sd.StopsRaw {
		so, _ := x.(*Obj)
		if so == nil {
			so = O()
		}
		sd.Stops = append(sd.Stops, &SchedStop{
			ID: so.Str("id"), Seq: so.Num("seq"), Name: so.Str("name"),
			Lat: so.Num("lat"), Lon: so.Num("lon"), Raw: so,
		})
	}
	if m := d.ObjAt("dayStopTravelSec"); m != nil {
		for _, k := range m.Keys() {
			if o := m.ObjAt(k); o != nil {
				sd.DayStopTravelSec[k] = o
			}
		}
	}
	if m := d.ObjAt("dayTravelSec"); m != nil {
		for _, k := range m.Keys() {
			sd.DayTravelSec[k] = numOrZero(m.Get(k))
		}
	}
	if arr, ok := d.Get("_estimatedStops").([]any); ok {
		sd.HasEstimated = true
		sd.EstimatedStops = arr
	}
	if dt := d.ObjAt("dayTrips"); dt != nil {
		sd.HasDayTrips = true
		for _, k := range dt.Keys() {
			arr, ok := dt.Get(k).([]any)
			if !ok {
				continue
			}
			rows := []tripRow{}
			for _, t := range arr {
				to, _ := t.(*Obj)
				var s []float64
				if to != nil {
					for _, x := range to.Arr("s") {
						if f, ok := x.(float64); ok {
							s = append(s, f)
						} else {
							s = append(s, math.NaN())
						}
					}
				}
				rows = append(rows, tripRow{S: s})
			}
			sd.DayTrips[k] = rows
		}
	}
	return sd
}

// numOrZero is `x || 0` for a number field (anything non-numeric is 0).
func numOrZero(v any) float64 {
	f, ok := toF(v)
	if !ok || math.IsNaN(f) {
		return 0
	}
	return f
}

// activeGrid is cached per (season, known, source).
type activeGridT struct {
	key          string
	res          SeasonResolution
	grid         *schedGrid
	usingSeasons bool
	meta         *Obj
}

var activeCache *activeGridT

func activeGrid() *activeGridT {
	res := resolveSeason(nowMs())
	key := res.Season + "|" + strconv.FormatBool(res.Known) + "|" + res.Source
	scheduleMu.Lock()
	defer scheduleMu.Unlock()
	if activeCache != nil && activeCache.key == key {
		return activeCache
	}
	var chosen *schedGrid
	if seasonGrids != nil {
		chosen = seasonGrids[res.Season]
	}
	a := &activeGridT{key: key, res: res}
	if chosen != nil {
		a.grid = chosen
		a.usingSeasons = true
		a.meta = seasonsMeta
	} else {
		a.grid = legacyGrid
		if legacyGrid != nil {
			a.meta = legacyGrid.meta
		}
	}
	if a.meta == nil {
		a.meta = O()
	}
	activeCache = a
	return a
}

// normalizeSeason: "" -> active season; unrecognised -> "".
func normalizeSeason(season string) string {
	if season == "" {
		return activeGrid().res.Season
	}
	s := jsLower(jsTrim(season))
	switch s {
	case "hivern", "invierno", "winter":
		return "winter"
	case "estiu", "verano", "summer":
		return "summer"
	}
	return ""
}

func gridFor(season string) *schedGrid {
	norm := normalizeSeason(season)
	if norm == "" {
		return nil
	}
	a := activeGrid()
	if norm == a.res.Season {
		return a.grid
	}
	if seasonGrids != nil {
		return seasonGrids[norm]
	}
	return nil
}
