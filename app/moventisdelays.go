package main

// Moventis delay observations for Dades (estimated from live moventis.es
// countdowns vs the Generalitat GTFS timetable or moventis.es scheduled times).
//
// Telemetry honesty:
//   - Delays come primarily from live predicted arrivals ("real":"S",
//     "gencat_gtfs" / "moventis_sched") matched against a published scheduled
//     departure, with filtered AMB GPS approach estimates ("amb_gps_gtfs" /
//     "amb_gps_sched") as a lower-precedence fallback when stop predictions are
//     absent.
//   - Operator predictions always outrank AMB GPS estimates for the same trip.
//   - Reports label each window honestly: tier="predicted" /
//     source="prediction_vs_timetable" when no GPS observations are present,
//     tier="estimated" / source="amb_gps_vs_timetable" for GPS-only windows,
//     and tier="mixed" / source="prediction_and_amb_gps_vs_timetable" when both
//     sources appear in the window.
//   - Kept in memory (7-day rolling window, max 10 000 entries) and persisted
//     atomically to DATA_DIR/moventis/delays.json so restarts keep Dades stats
//     without the server world ever touching SQLite.

import (
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	movDelayMaxApproach = 15 * time.Minute // only score buses approaching within 15 min
	movDelayMaxEarly    = 5 * time.Minute  // reject >5 min early as wrong trip match
	movDelayMaxLate     = 35 * time.Minute // reject >35 min late as wrong trip match
	movDelayOnTimeSec   = 180              // <= 3 min counts as on time (same as rail)
	movDelayRetention   = 7 * 24 * time.Hour
	movDelayMaxObs      = 10000
	movDelaySaveEvery   = 3 * time.Minute
)

// movDelayObs is one deduplicated arrival-delay observation for a scheduled
// departure of a Moventis line at a sampled stop.
type movDelayObs struct {
	LineID     int     `json:"lineId"`
	LineCode   string  `json:"lineCode"`
	StopID     int     `json:"stopId"`
	SchedUnix  int64   `json:"schedUnix"`  // matched scheduled departure (unix s)
	ObservedAt int64   `json:"observedAt"` // when the prediction was fetched (unix s)
	EtaSec     float64 `json:"etaSec"`     // remaining countdown at ObservedAt
	DelaySec   int     `json:"delaySec"`   // expected - scheduled (seconds)
	Source     string  `json:"source"`     // "gencat_gtfs", "moventis_sched", "amb_gps_gtfs", or "amb_gps_sched"
}

type movDelayTracker struct {
	dir string

	mu       sync.Mutex
	saveMu   sync.Mutex
	byKey    map[[3]int64]movDelayObs // (lineID, stopID, schedUnix) -> closest observation
	dirty    bool
	lastSave time.Time

	// The settled ones are in files (moventisdelayarchive.go), all up to
	// archivedTo; firstMs is the oldest.
	archiving           bool
	archivedTo, firstMs int64
	moveMu              sync.RWMutex // held while they leave byKey for the files
}

func newMovDelayTracker(dir string) *movDelayTracker {
	t := &movDelayTracker{
		dir:   dir,
		byKey: map[[3]int64]movDelayObs{},
	}
	t.load()
	return t
}

func (t *movDelayTracker) path() string {
	return filepath.Join(t.dir, "delays.json")
}

func (t *movDelayTracker) load() {
	if t.dir == "" {
		return
	}
	b, err := os.ReadFile(t.path())
	if err != nil {
		return
	}
	var list []movDelayObs
	if json.Unmarshal(b, &list) != nil {
		return
	}
	cutoff := time.Now().Add(-movDelayRetention).Unix()
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, o := range list {
		if o.ObservedAt >= cutoff && o.LineID > 0 && o.SchedUnix > 0 {
			t.byKey[[3]int64{int64(o.LineID), int64(o.StopID), o.SchedUnix}] = o
		}
	}
}

func (t *movDelayTracker) save(force bool) {
	if t.dir == "" {
		return
	}
	t.mu.Lock()
	if !t.dirty || (!force && time.Since(t.lastSave) < movDelaySaveEvery) {
		t.mu.Unlock()
		return
	}
	t.dirty = false
	t.lastSave = time.Now()
	t.mu.Unlock()
	if err := t.archive(time.Now()); err != nil {
		log.Printf("[MovDelays] archive: %s", nodeErrMessage(err))
	}

	t.saveMu.Lock()
	defer t.saveMu.Unlock()
	t.mu.Lock()
	t.dirty = false // the list has what came since too
	list := make([]movDelayObs, 0, len(t.byKey))
	for _, o := range t.byKey {
		list = append(list, o)
	}
	t.mu.Unlock()

	sort.Slice(list, func(i, j int) bool { return list[i].ObservedAt < list[j].ObservedAt })
	writeJSONAtomicWithRetry(t.path(), list, "[MovDelays]", &t.mu, func() {
		t.dirty = true
		t.lastSave = time.Time{}
	})
}

// matchMovSchedByDay finds the nearest scheduled time to expected across
// Madrid-local calendar offsets [-1, +1], fetching each day's HH:MM schedule
// via schedForDay and testing both CEST and CET instants during autumn DST
// fall-back hours.
func matchMovSchedByDay(schedForDay func(day time.Time) []string, expected time.Time, maxEarly, maxLate time.Duration) (time.Time, bool) {
	if schedForDay == nil {
		return time.Time{}, false
	}
	day := expected.In(madrid)
	var best time.Time
	var bestAbs time.Duration
	consider := func(cand time.Time) {
		delay := expected.Sub(cand)
		if delay < -maxEarly || delay > maxLate {
			return
		}
		abs := delay
		if abs < 0 {
			abs = -abs
		}
		if best.IsZero() || abs < bestAbs {
			best = cand
			bestAbs = abs
		}
	}
	for off := -1; off <= 1; off++ {
		d := day.AddDate(0, 0, off)
		sched := schedForDay(d)
		if len(sched) == 0 {
			continue
		}
		y, mo, dd := d.Date()
		for _, s := range sched {
			hh, mm, ok := parseMovHora(s)
			if !ok {
				continue
			}
			cand := time.UnixMilli(localTimeToUtcDate(y, int(mo)-1, dd, hh, mm, 0))
			consider(cand)
			for _, delta := range [2]time.Duration{-time.Hour, time.Hour} {
				alt := cand.Add(delta)
				loc := alt.In(madrid)
				if ay, amo, add := loc.Date(); ay == y && amo == mo && add == dd && loc.Hour() == hh && loc.Minute() == mm {
					consider(alt)
				}
			}
		}
	}
	return best, !best.IsZero()
}

// matchMovSched finds the nearest scheduled time to expected from a stop's
// moventis.es "real":"N" HH:MM list within [-maxEarly, +maxLate].
func matchMovSched(sched []string, expected time.Time, maxEarly, maxLate time.Duration) (time.Time, bool) {
	if len(sched) == 0 {
		return time.Time{}, false
	}
	return matchMovSchedByDay(func(time.Time) []string { return sched }, expected, maxEarly, maxLate)
}

// observeDir inspects a stop's live predictions for one line and records a delay
// observation when an approaching bus (eta <= movDelayMaxApproach) matches a
// scheduled departure from the Generalitat GTFS or moventis.es timetable.
func (t *movDelayTracker) observeDir(lineID int, lineCode string, stopID, dirID int, etas []float64, sched []string, at time.Time, g *gcData) {
	var schedForDay func(time.Time) []string
	if len(sched) > 0 {
		schedForDay = func(time.Time) []string { return sched }
	}
	t.observeDirByDay(lineID, lineCode, stopID, dirID, etas, schedForDay, at, g)
}

// observeDirByDay is like observeDir but resolves fallback moventis.es
// schedules per candidate calendar day so midnight rollovers use each day's
// actual dayType.
func (t *movDelayTracker) observeDirByDay(lineID int, lineCode string, stopID, dirID int, etas []float64, schedForDay func(day time.Time) []string, at time.Time, g *gcData) {
	if t == nil || len(etas) == 0 || lineID <= 0 {
		return
	}
	if lineCode == "" {
		lineCode = strconv.Itoa(lineID)
	}
	// Take the nearest approaching live bus within movDelayMaxApproach.
	etaSec := math.Inf(1)
	for _, e := range etas {
		if e >= 0 && e < etaSec {
			etaSec = e
		}
	}
	if math.IsInf(etaSec, 1) || etaSec > movDelayMaxApproach.Seconds() {
		return
	}
	expected := at.Add(time.Duration(etaSec * float64(time.Second)))
	var matched time.Time
	src := ""
	if g != nil {
		if m, ok := g.nearestDepartureForDir(lineID, stopID, dirID, expected, movDelayMaxEarly, movDelayMaxLate); ok {
			matched = m
			src = "gencat_gtfs"
		}
	}
	if matched.IsZero() && schedForDay != nil {
		if m, ok := matchMovSchedByDay(schedForDay, expected, movDelayMaxEarly, movDelayMaxLate); ok {
			matched = m
			src = "moventis_sched"
		}
	}
	if matched.IsZero() {
		return
	}
	t.recordObs(lineID, lineCode, stopID, matched, etaSec, at, src)
}

func isAmbGpsDelaySource(src string) bool {
	return src == "amb_gps_gtfs" || src == "amb_gps_sched"
}

func (t *movDelayTracker) recordObs(lineID int, lineCode string, stopID int, matched time.Time, etaSec float64, at time.Time, src string) {
	if t == nil || matched.IsZero() || lineID <= 0 || stopID <= 0 {
		return
	}
	if lineCode == "" {
		lineCode = strconv.Itoa(lineID)
	}
	expected := at.Add(time.Duration(etaSec * float64(time.Second)))
	delaySec := int(math.Round(expected.Sub(matched).Seconds()))
	if delaySec < railMinDelaySec || delaySec > railMaxDelaySec {
		return
	}
	key := [3]int64{int64(lineID), int64(stopID), matched.Unix()}
	obs := movDelayObs{
		LineID:     lineID,
		LineCode:   lineCode,
		StopID:     stopID,
		SchedUnix:  matched.Unix(),
		ObservedAt: at.Unix(),
		EtaSec:     etaSec,
		DelaySec:   delaySec,
		Source:     src,
	}

	t.mu.Lock()
	prev, exists := t.byKey[key]
	newIsGps := isAmbGpsDelaySource(src)
	prevIsGps := exists && isAmbGpsDelaySource(prev.Source)
	shouldUpdate := false
	switch {
	case !exists:
		shouldUpdate = true
	case newIsGps && !prevIsGps:
		// Never let AMB GPS estimates overwrite operator predictions.
		shouldUpdate = false
	case !newIsGps && prevIsGps:
		// Operator predictions always replace AMB GPS estimates.
		shouldUpdate = true
	case newIsGps && prevIsGps:
		// Require strictly closer approach so identical stationary GPS ETAs
		// cannot refresh ObservedAt.
		shouldUpdate = etaSec < prev.EtaSec
	default:
		// Update when this prediction is closer to (or equal to) arrival.
		shouldUpdate = etaSec <= prev.EtaSec
	}
	if shouldUpdate {
		if near := 300.0; etaSec <= near && (!exists || prev.EtaSec > near) { // once per bus and stop
			usualDelays.note(movAgencyID, lineCode, float64(delaySec)/60, at)
		}
		t.byKey[key] = obs
		t.dirty = true
	}
	// Prune old observations and enforce cap.
	cutoff := at.Add(-movDelayRetention).Unix()
	if len(t.byKey) > movDelayMaxObs {
		for k, v := range t.byKey {
			if v.ObservedAt < cutoff {
				delete(t.byKey, k)
			}
		}
		if len(t.byKey) > movDelayMaxObs {
			all := make([]movDelayObs, 0, len(t.byKey))
			for _, v := range t.byKey {
				all = append(all, v)
			}
			sort.Slice(all, func(i, j int) bool { return all[i].ObservedAt > all[j].ObservedAt })
			t.byKey = make(map[[3]int64]movDelayObs, movDelayMaxObs)
			for _, v := range all[:movDelayMaxObs] {
				t.byKey[[3]int64{int64(v.LineID), int64(v.StopID), v.SchedUnix}] = v
			}
		}
	}
	t.mu.Unlock()
	t.save(false)
}

func round1(x float64) float64 { return math.Round(x*10) / 10 }

const (
	movDelayEarlySec     = -60 // < -1 min counts as early (same as Mataró/rail)
	movDelaySevereSec    = 300 // >= 5 min counts as severely late (bus standard)
	movBottleneckAvgMins = 3.0 // a stop is a bottleneck from this avg delay...
	movBottleneckSevere  = 20  // ...or this share (%) of severely late visits
	movMaxReportStops    = 100
)

// reportWithStatic builds the full `delays` analytics payload for Dades,
// resolving stop names and line names from static when available.
func (t *movDelayTracker) reportWithStatic(hours float64, now time.Time, static *movStatic) *Obj {
	if hours <= 0 {
		hours = 24
	}
	if hours > 168 {
		hours = 168
	}
	cutoff := now.Add(-time.Duration(hours * float64(time.Hour))).Unix()
	dailyCutoff := now.Add(-movDelayRetention).Unix()

	stopNames := map[int]string{}
	lineNames := map[string]string{}
	if static != nil {
		for _, l := range static.Lines {
			if l.Code != "" && l.Name != "" {
				lineNames[l.Code] = tidyName(l.Name)
			}
		}
		for _, rs := range static.Routes {
			for _, rt := range rs {
				for _, st := range rt.Stops {
					if st.ID > 0 && st.Name != "" {
						stopNames[st.ID] = st.Name
					}
				}
			}
		}
	}

	type statCounts struct {
		delays []int
		early  int
		onTime int
		late   int
		severe int
		maxSec int
		hasMax bool
	}
	addCount := func(sc *statCounts, d int) {
		sc.delays = append(sc.delays, d)
		if !sc.hasMax || d > sc.maxSec {
			sc.maxSec = d
			sc.hasMax = true
		}
		if d < movDelayEarlySec {
			sc.early++
		} else if d <= movDelayOnTimeSec {
			sc.onTime++
		} else {
			sc.late++
		}
		if d >= movDelaySevereSec {
			sc.severe++
		}
	}
	calcCounts := func(sc *statCounts) (avgMin, medMin, maxMin, earlyPct, onTimePct, latePct, severePct float64) {
		n := len(sc.delays)
		if n == 0 {
			return 0, 0, 0, 0, 0, 0, 0
		}
		sorted := append([]int(nil), sc.delays...)
		sort.Ints(sorted)
		sum := 0
		for _, d := range sorted {
			sum += d
		}
		avgMin = round1(float64(sum) / float64(n) / 60.0)
		med := float64(sorted[n/2])
		if n%2 == 0 {
			med = float64(sorted[n/2-1]+sorted[n/2]) / 2.0
		}
		medMin = round1(med / 60.0)
		maxMin = round1(float64(sorted[n-1]) / 60.0)
		earlyPct = round1(float64(sc.early) * 100.0 / float64(n))
		onTimePct = round1(float64(sc.onTime) * 100.0 / float64(n))
		latePct = round1(float64(sc.late) * 100.0 / float64(n))
		severePct = round1(float64(sc.severe) * 100.0 / float64(n))
		return
	}

	type stopKey struct {
		lineCode string
		stopID   int
	}
	type stopAgg struct {
		key    stopKey
		counts statCounts
		hourly [24]statCounts
	}

	var allCounts statCounts
	var bEarly, bOnTime, bLate15, bLate30, bLate60, bLateOver60 int
	var predObs, gpsObs int
	byLine := map[string]*statCounts{}
	var byHourCounts [24]statCounts
	byStop := map[stopKey]*stopAgg{}
	byDay := map[int32]*statCounts{}

	t.each(dailyCutoff, func(o *movDelayObs) {
		day, h := madridDayHour(o.SchedUnix * 1000)
		dc := byDay[day]
		if dc == nil {
			dc = &statCounts{}
			byDay[day] = dc
		}
		addCount(dc, o.DelaySec)
		if o.ObservedAt < cutoff {
			return
		}
		if isAmbGpsDelaySource(o.Source) {
			gpsObs++
		} else {
			predObs++
		}
		addCount(&allCounts, o.DelaySec)
		switch {
		case o.DelaySec < movDelayEarlySec:
			bEarly++
		case o.DelaySec <= movDelayOnTimeSec:
			bOnTime++
		case o.DelaySec <= 15*60:
			bLate15++
		case o.DelaySec <= 30*60:
			bLate30++
		case o.DelaySec <= 60*60:
			bLate60++
		default:
			bLateOver60++
		}

		la := byLine[o.LineCode]
		if la == nil {
			la = &statCounts{}
			byLine[o.LineCode] = la
		}
		addCount(la, o.DelaySec)

		addCount(&byHourCounts[h], o.DelaySec)

		sk := stopKey{lineCode: o.LineCode, stopID: o.StopID}
		sa := byStop[sk]
		if sa == nil {
			sa = &stopAgg{key: sk}
			byStop[sk] = sa
		}
		addCount(&sa.counts, o.DelaySec)
		addCount(&sa.hourly[h], o.DelaySec)
	})

	tier := "predicted"
	source := "prediction_vs_timetable"
	switch {
	case gpsObs > 0 && predObs > 0:
		tier = "mixed"
		source = "prediction_and_amb_gps_vs_timetable"
	case gpsObs > 0:
		tier = "estimated"
		source = "amb_gps_vs_timetable"
	}

	avg, med, maxM, earlyPct, onPct, latePct, severePct := calcCounts(&allCounts)
	summary := O(
		"hours", hours,
		"observations", float64(len(allCounts.delays)),
		"linesCount", float64(len(byLine)),
		"earlyPct", earlyPct,
		"onTimePct", onPct,
		"latePct", latePct,
		"severeLatePct", severePct,
		"avgDelayMins", avg,
		"medianDelayMins", med,
		"maxDelayMins", maxM,
		"onTimeThresholdSec", float64(movDelayOnTimeSec),
		"onTimeMaxMins", float64(movDelayOnTimeSec/60),
		"tier", tier,
		"source", source,
		"buckets", O(
			"early", float64(bEarly),
			"onTime", float64(bOnTime),
			"late15", float64(bLate15),
			"late30", float64(bLate30),
			"late60", float64(bLate60),
			"lateOver60", float64(bLateOver60),
		),
	)
	if len(allCounts.delays) == 0 {
		summary.Set("earlyPct", nil)
		summary.Set("onTimePct", nil)
		summary.Set("latePct", nil)
		summary.Set("severeLatePct", nil)
		summary.Set("avgDelayMins", nil)
		summary.Set("medianDelayMins", nil)
		summary.Set("maxDelayMins", nil)
	}

	type lineRowTmp struct {
		code string
		avg  float64
		obj  *Obj
	}
	lineTmp := make([]lineRowTmp, 0, len(byLine))
	for code, la := range byLine {
		laAvg, laMed, laMax, laEarly, laOn, laLate, laSev := calcCounts(la)
		o := O(
			"lineCode", code,
			"lineName", strOrNil(lineNames[code]),
			"observations", float64(len(la.delays)),
			"earlyPct", laEarly,
			"onTimePct", laOn,
			"latePct", laLate,
			"severeLatePct", laSev,
			"avgDelayMins", laAvg,
			"medianDelayMins", laMed,
			"maxDelayMins", laMax,
		)
		lineTmp = append(lineTmp, lineRowTmp{code: code, avg: laAvg, obj: o})
	}
	sort.Slice(lineTmp, func(i, j int) bool {
		if lineTmp[i].avg != lineTmp[j].avg {
			return lineTmp[i].avg > lineTmp[j].avg
		}
		return lineTmp[i].code < lineTmp[j].code
	})
	lineRows := make([]any, 0, len(lineTmp))
	for _, lr := range lineTmp {
		lineRows = append(lineRows, lr.obj)
	}

	byHour := make([]any, 0, 24)
	for h := 0; h < 24; h++ {
		n := len(byHourCounts[h].delays)
		if n == 0 {
			continue
		}
		hAvg, _, hMax, hEarly, hOn, hLate, hSev := calcCounts(&byHourCounts[h])
		hh := padStart(numToString(float64(h)), 2, "0")
		next := padStart(numToString(float64((h+1)%24)), 2, "0")
		byHour = append(byHour, O(
			"hour", float64(h),
			"timeWindow", hh+":00 - "+next+":00",
			"observations", float64(n),
			"avgDelayMins", hAvg,
			"maxDelayMins", hMax,
			"earlyPct", hEarly,
			"onTimePct", hOn,
			"latePct", hLate,
			"severeLatePct", hSev,
		))
	}

	// Build per-stop delay breakdown & 24h heatmap cells.
	minStopObs := 2
	multiObsStops := 0
	for _, sa := range byStop {
		if len(sa.counts.delays) >= 2 {
			multiObsStops++
		}
	}
	if multiObsStops < 3 {
		minStopObs = 1
	}
	type stopRowTmp struct {
		avg  float64
		max  float64
		code string
		id   int
		obj  *Obj
	}
	stopTmp := make([]stopRowTmp, 0, len(byStop))
	for _, sa := range byStop {
		n := len(sa.counts.delays)
		if n < minStopObs {
			continue
		}
		sAvg, _, sMax, _, sOn, _, sSev := calcCounts(&sa.counts)
		name := stopNames[sa.key.stopID]
		if name == "" {
			name = "Parada " + strconv.Itoa(sa.key.stopID)
		}
		hourly := make([]any, 0, 24)
		critHour := "--"
		critAvg := 0.0
		for hr := 0; hr < 24; hr++ {
			hh := padStart(numToString(float64(hr)), 2, "0")
			cell := O("hour", hh, "sampleCount", 0.0, "avgDelay", nil, "maxDelay", nil, "severeLatePct", nil)
			hn := len(sa.hourly[hr].delays)
			if hn > 0 {
				cAvg, _, cMax, _, _, _, cSev := calcCounts(&sa.hourly[hr])
				cell.Set("sampleCount", float64(hn))
				cell.Set("avgDelay", cAvg)
				cell.Set("maxDelay", cMax)
				cell.Set("severeLatePct", cSev)
				if cAvg > critAvg {
					critAvg = cAvg
					next := padStart(numToString(float64((hr+1)%24)), 2, "0")
					critHour = hh + ":00 - " + next + ":00"
				}
			}
			hourly = append(hourly, cell)
		}
		o := O(
			"stopId", strconv.Itoa(sa.key.stopID),
			"stopName", name,
			"lineCode", sa.key.lineCode,
			"observations", float64(n),
			"avgDelayMins", sAvg,
			"maxDelayMins", sMax,
			"onTimePct", sOn,
			"severeLatePct", sSev,
			"isBottleneck", sAvg >= movBottleneckAvgMins || sSev >= movBottleneckSevere,
			"criticalHour", critHour,
			"criticalHourAvgDelay", critAvg,
			"hourly", hourly,
		)
		stopTmp = append(stopTmp, stopRowTmp{avg: sAvg, max: sMax, code: sa.key.lineCode, id: sa.key.stopID, obj: o})
	}
	sort.Slice(stopTmp, func(i, j int) bool {
		if stopTmp[i].avg != stopTmp[j].avg {
			return stopTmp[i].avg > stopTmp[j].avg
		}
		if stopTmp[i].max != stopTmp[j].max {
			return stopTmp[i].max > stopTmp[j].max
		}
		if stopTmp[i].code != stopTmp[j].code {
			return stopTmp[i].code < stopTmp[j].code
		}
		return stopTmp[i].id < stopTmp[j].id
	})
	stopsTotal, bottlenecks := float64(len(stopTmp)), 0.0
	for _, sr := range stopTmp {
		if truthy(sr.obj.Get("isBottleneck")) {
			bottlenecks++
		}
	}
	if len(stopTmp) > movMaxReportStops {
		stopTmp = stopTmp[:movMaxReportStops]
	}
	stopRows := make([]any, 0, len(stopTmp))
	for _, sr := range stopTmp {
		stopRows = append(stopRows, sr.obj)
	}

	// Build 7-day rolling daily punctuality trend from all retained observations.
	dayKeys := slices.Sorted(maps.Keys(byDay))
	dailyRows := make([]any, 0, len(dayKeys))
	for _, d := range dayKeys {
		dc := byDay[d]
		dAvg, _, dMax, _, dOn, _, _ := calcCounts(dc)
		dailyRows = append(dailyRows, O(
			"date", fmt.Sprintf("%04d-%02d-%02d", d/10000, d/100%100, d%100),
			"observations", float64(len(dc.delays)),
			"onTimePct", dOn,
			"avgDelayMins", dAvg,
			"maxDelayMins", dMax,
		))
	}

	return O(
		"summary", summary,
		"byLine", lineRows,
		"byHour", byHour,
		"byStop", stopRows,
		// byStop holds the worst ones only: how many there are, and the rule.
		"stopsTotal", stopsTotal, "bottleneckStopsTotal", bottlenecks,
		"bottleneckRule", O("avgDelayMins", float64(movBottleneckAvgMins), "severeLatePct", float64(movBottleneckSevere)),
		"daily", dailyRows,
	)
}

// lineStats24h returns the 24h reliability header summary for one Moventis line
// (matching /api/line/:id/stats schema).
func (t *movDelayTracker) lineStats24h(lineCode string, now time.Time) *Obj {
	if t == nil || lineCode == "" {
		return nil
	}
	var n, late, onTime, early float64
	var sum float64
	t.each(now.Add(-24*time.Hour).Unix(), func(o *movDelayObs) {
		if !strings.EqualFold(o.LineCode, lineCode) {
			return
		}
		dMin := float64(o.DelaySec) / 60.0
		n++
		sum += dMin
		switch {
		case dMin > 3.0:
			late++
		case dMin < -1.0:
			early++
		default:
			onTime++
		}
	})
	if n == 0 {
		return nil
	}
	return O(
		"totalVisits", n,
		"totalSamples", n,
		"avgDelayMins", math.Round(sum/n*10)/10,
		"latePct", math.Round(late/n*1000)/10,
		"onTimePct", math.Round(onTime/n*1000)/10,
		"earlyPct", math.Round(early/n*1000)/10,
	)
}
