package main

// Analytics report builders for liveDelaysStore (/api/analytics/operators,
// /api/analytics/operators/line, /api/analytics/network, and /api/line/:id/stats).

import (
	"math"
	"sort"
	"strings"
	"time"
)

type liveDelayAgg struct {
	n      int
	early  int
	onTime int
	late   int
	severe int
	sum    float64
	max    float64
}

type liveDelayAggItem[K comparable] struct {
	key K
	a   *liveDelayAgg
}

func addLiveDelayAggValue(a *liveDelayAgg, delayMins, onTimeMax float64) {
	a.n++
	a.sum += delayMins
	if a.n == 1 || delayMins > a.max {
		a.max = delayMins
	}
	switch {
	case delayMins < -1:
		a.early++
	case delayMins <= onTimeMax:
		a.onTime++
	default:
		a.late++
	}
	if delayMins >= liveDelaySevereMins {
		a.severe++
	}
}

func addLiveDelayAgg[K comparable](m map[K]*liveDelayAgg, key K, delayMins, onTimeMax float64) {
	a := m[key]
	if a == nil {
		a = &liveDelayAgg{}
		m[key] = a
	}
	addLiveDelayAggValue(a, delayMins, onTimeMax)
}

func liveDelayPct(part, total float64) any {
	if total <= 0 {
		return nil
	}
	return math.Round(part*1000/total) / 10
}

func sortedLiveDelayAggs[K comparable](m map[K]*liveDelayAgg, minCount int, keyLess func(a, b K) bool) []liveDelayAggItem[K] {
	items := make([]liveDelayAggItem[K], 0, len(m))
	for k, a := range m {
		if a.n >= minCount {
			items = append(items, liveDelayAggItem[K]{key: k, a: a})
		}
	}
	sort.Slice(items, func(i, j int) bool {
		ai := items[i].a.sum / float64(items[i].a.n)
		aj := items[j].a.sum / float64(items[j].a.n)
		if ai != aj {
			return ai > aj
		}
		return keyLess(items[i].key, items[j].key)
	})
	return items
}

// operatorReports builds /api/analytics/operators entries for every active
// in-memory live-delay operator (AMB, TRAM Trambaix/Trambesòs, Sagalés).
func (s *liveDelaysStore) operatorReports(hours float64, feeds map[string]*Obj, now time.Time) []any {
	if s == nil {
		return nil
	}
	cutoff := now.UnixMilli() - int64(hours*3600000)
	strLess := func(a, b string) bool { return a < b }
	type tripDayKey struct {
		day  int32
		trip uint32
	}
	var scratch []liveDelaySample
	var tripsSet map[tripDayKey]struct{}
	var out []any

	for _, op := range liveDelayOperators() {
		if !s.operatorActive(op.ID, feeds) {
			continue
		}
		if scratch == nil {
			scratch = make([]liveDelaySample, liveDelaySaveChunkSize)
		}
		if tripsSet == nil {
			tripsSet = map[tripDayKey]struct{}{}
		} else {
			clear(tripsSet)
		}

		on := op.OnTimeMaxMins
		var visitCount int
		var sumDelay, maxDelay float64
		var early, onTime, late15, late30, late60, lateOver60 float64
		var firstTs, lastTs int64

		byLine := map[string]*liveDelayAgg{}
		byStop := map[string]*liveDelayAgg{}

		dropped := s.forEachSampleSince(op.ID, cutoff, "", scratch, func(sm *liveDelaySample) {
			day := sm.madridDay
			if day == 0 {
				day, _ = madridDayHour(sm.TsMs)
			}
			tripsSet[tripDayKey{day: day, trip: sm.tripID()}] = struct{}{}
			sumDelay += sm.DelayMins
			if visitCount == 0 || sm.DelayMins > maxDelay {
				maxDelay = sm.DelayMins
			}
			if firstTs == 0 || sm.TsMs < firstTs {
				firstTs = sm.TsMs
			}
			if sm.TsMs > lastTs {
				lastTs = sm.TsMs
			}
			visitCount++
			switch {
			case sm.DelayMins < -1:
				early++
			case sm.DelayMins <= on:
				onTime++
			case sm.DelayMins <= 15:
				late15++
			case sm.DelayMins <= 30:
				late30++
			case sm.DelayMins <= 60:
				late60++
			default:
				lateOver60++
			}
			addLiveDelayAgg(byLine, sm.Line, sm.DelayMins, on)
			if sm.Stop != "" {
				addLiveDelayAgg(byStop, sm.Stop, sm.DelayMins, on)
			}
		})
		visits := float64(visitCount)

		var avgDelayVal, maxDelayVal, firstTsVal, lastTsVal any
		if visits > 0 {
			avgDelayVal = round1(sumDelay / visits)
			maxDelayVal = round1(maxDelay)
			firstTsVal = float64(firstTs)
			lastTsVal = float64(lastTs)
		}

		own := ownLineCodes(op.ID)
		lItems := sortedLiveDelayAggs(byLine, 1, strLess)
		lineRows := make([]any, 0, len(lItems))
		for _, it := range lItems {
			n := float64(it.a.n)
			lineRows = append(lineRows, O(
				"line", own(it.key), "visits", n,
				"avgDelay", round1(it.a.sum/n), "maxDelay", round1(it.a.max),
				"onTimePct", liveDelayPct(float64(it.a.onTime), n),
				"cancelled", nil, // nobody counts them for these operators
			))
		}

		sItems := sortedLiveDelayAggs(byStop, 2, strLess)
		// A stop with few observations does not lead the list.
		sort.SliceStable(sItems, func(i, j int) bool { return sItems[i].a.n >= minRateSamples && sItems[j].a.n < minRateSamples })
		if len(sItems) > 10 {
			sItems = sItems[:10]
		}
		stationRows := make([]any, 0, len(sItems))
		for _, it := range sItems {
			n := float64(it.a.n)
			stationRows = append(stationRows, O(
				"station", it.key, "visits", n,
				"avgDelay", round1(it.a.sum/n), "maxDelay", round1(it.a.max),
			))
		}

		var feed any
		if feeds != nil && feeds[op.ID] != nil {
			feed = feeds[op.ID]
		} else if op.ID == sagalesAgencyID {
			if sp := sagalesLive.Load(); sp != nil {
				sp.mu.RLock()
				nVeh := 0
				for _, list := range sp.buses {
					nVeh += len(list)
				}
				age := 0.0
				if !sp.lastPoll.IsZero() {
					age = math.Round(now.Sub(sp.lastPoll).Seconds())
				}
				lerr := sp.lastErr
				sp.mu.RUnlock()
				feed = O(
					"live", true,
					"implausibleDropped", float64(dropped),
					"visitsClosed", visits,
					"vehiclesNow", float64(nVeh),
					"fetchAgeSec", age,
					"vehiclesError", strOrNil(lerr),
					"tripUpdatesError", nil,
				)
			}
		}

		out = append(out, O(
			"id", op.ID, "name", op.Name, "shortName", op.ShortName, "mode", op.Mode,
			"onTimeMaxMins", on,
			"source", op.Source,
			"tier", op.Tier, "method", op.Method,
			"hasHistory", false,
			"visits", visits, "trips", float64(len(tripsSet)),
			"cancelled", nil, // nobody counts them for these operators
			"avgDelay", avgDelayVal, "maxDelay", maxDelayVal,
			"onTimePct", liveDelayPct(onTime, visits), "earlyPct", liveDelayPct(early, visits),
			"buckets", O(
				"early", early, "onTime", onTime,
				"late15", late15, "late30", late30,
				"late60", late60, "lateOver60", lateOver60,
			),
			"firstTs", firstTsVal, "lastTs", lastTsVal,
			"lines", lineRows, "worstStations", stationRows,
			"feed", feed, "unknownLines", unknownDelayLines(op.ID),
		))
	}
	return out
}

// lineReport builds /api/analytics/operators/line for an in-memory live-delay
// operator (AMB, TRAM Trambaix/Trambesòs, Sagalés).
func (s *liveDelaysStore) lineReport(agencyID, line string, hours float64, now time.Time) *Obj {
	op, ok := isLiveDelayOperator(agencyID)
	on := liveDelayOnTimeMax
	if ok {
		on = op.OnTimeMaxMins
	}
	cutoff := now.UnixMilli() - int64(hours*3600000)
	var visitCount int
	byStop := map[string]*liveDelayAgg{}
	var byHour [24]liveDelayAgg
	if s != nil && strings.TrimSpace(line) != "" {
		scratch := make([]liveDelaySample, liveDelaySaveChunkSize)
		s.forEachSampleSince(agencyID, cutoff, line, scratch, func(sm *liveDelaySample) {
			visitCount++
			if sm.Stop != "" {
				addLiveDelayAgg(byStop, sm.Stop, sm.DelayMins, on)
			}
			h := sm.madridHour
			if sm.madridDay == 0 {
				_, h = madridDayHour(sm.TsMs)
			}
			addLiveDelayAggValue(&byHour[h], sm.DelayMins, on)
		})
	}

	stationRows := make([]any, 0, len(byStop))
	for nm, a := range byStop {
		n := float64(a.n)
		stationRows = append(stationRows, O(
			"station", nm, "visits", n,
			"avgDelay", round1(a.sum/n), "maxDelay", round1(a.max),
			"onTimePct", liveDelayPct(float64(a.onTime), n),
		))
	}
	sort.Slice(stationRows, func(i, j int) bool {
		return stationRows[i].(*Obj).Str("station") < stationRows[j].(*Obj).Str("station")
	})
	hourRows := make([]any, 0, 24)
	for h := 0; h < 24; h++ {
		a := &byHour[h]
		if a.n == 0 {
			continue
		}
		n := float64(a.n)
		hourRows = append(hourRows, O(
			"hour", pad2(h), "visits", n,
			"avgDelay", round1(a.sum/n),
			"onTimePct", liveDelayPct(float64(a.onTime), n),
		))
	}

	return O(
		"agencyId", agencyID,
		"line", line,
		"hours", hours,
		"visits", float64(visitCount),
		"onTimeMaxMins", on,
		"stations", stationRows,
		"byHour", hourRows,
	)
}

// networkReports builds /api/analytics/network operator blocks for AMB, TRAM
// (Trambaix + Trambesòs), and Sagalés so they appear in the /dades Comparison
// by Operator table, combined tables, and individual operator views.
func (s *liveDelaysStore) networkReports(hours float64, feeds map[string]*Obj, now time.Time) []any {
	if s == nil {
		return nil
	}
	cutoff := now.UnixMilli() - int64(hours*3600000)

	var scratch []liveDelaySample
	var out []any
	for _, op := range liveDelayOperators() {
		if !s.operatorActive(op.ID, feeds) {
			continue
		}
		if scratch == nil {
			scratch = make([]liveDelaySample, liveDelaySaveChunkSize)
		}

		on := op.OnTimeMaxMins
		var visitCount int
		var sumDelay, maxDelay, early, onTime, late, severe float64

		byLine := map[string]*liveDelayAgg{}
		type stopKey struct{ line, stop string }
		byStop := map[stopKey]*liveDelayAgg{}
		var byHour [24]liveDelayAgg

		s.forEachSampleSince(op.ID, cutoff, "", scratch, func(sm *liveDelaySample) {
			sumDelay += sm.DelayMins
			if visitCount == 0 || sm.DelayMins > maxDelay {
				maxDelay = sm.DelayMins
			}
			visitCount++
			switch {
			case sm.DelayMins < -1:
				early++
			case sm.DelayMins <= on:
				onTime++
			default:
				late++
			}
			if sm.DelayMins >= liveDelaySevereMins {
				severe++
			}
			addLiveDelayAgg(byLine, sm.Line, sm.DelayMins, on)
			if sm.Stop != "" {
				addLiveDelayAgg(byStop, stopKey{sm.Line, sm.Stop}, sm.DelayMins, on)
			}
			hr := sm.madridHour
			if sm.madridDay == 0 {
				_, hr = madridDayHour(sm.TsMs)
			}
			addLiveDelayAggValue(&byHour[hr], sm.DelayMins, on)
		})
		visits := float64(visitCount)

		var avgVal, maxVal any
		if visits > 0 {
			avgVal = round1(sumDelay / visits)
			maxVal = round1(maxDelay)
		}
		stats := O(
			"agency", op.Name, "agencyId", op.ID, "mode", op.Mode,
			"tier", op.Tier, "onTimeMaxMins", on,
			"totalVisits", visits, "totalSamples", visits,
			"linesCount", float64(len(byLine)),
			"avgDelay", avgVal, "maxDelay", maxVal,
			"onTimePct", liveDelayPct(onTime, visits),
			"earlyPct", liveDelayPct(early, visits),
			"latePct", liveDelayPct(late, visits),
			"severeLatePct", liveDelayPct(severe, visits),
			"cancelled", nil, // nobody counts them for these operators
		)

		own := ownLineCodes(op.ID)
		lItems := sortedLiveDelayAggs(byLine, 1, func(a, b string) bool { return a < b })
		lines := make([]any, 0, len(lItems))
		for _, it := range lItems {
			n := float64(it.a.n)
			lines = append(lines, O(
				"cancelled", nil, // nobody counts them for these operators
				"lineCode", own(it.key), "agency", lineCompanyByCode(op, own(it.key), op.ShortName), "agencyId", op.ID,
				"visitCount", n, "sampleCount", n,
				"avgDelay", round1(it.a.sum/n), "maxDelay", round1(it.a.max),
				"onTimePercentage", liveDelayPct(float64(it.a.onTime), n),
				"earlyPercentage", liveDelayPct(float64(it.a.early), n),
				"latePercentage", liveDelayPct(float64(it.a.late), n),
			))
		}

		sItems := sortedLiveDelayAggs(byStop, 2, func(a, b stopKey) bool {
			return a.stop < b.stop || a.stop == b.stop && a.line < b.line
		})
		isBottleneck := func(avg float64, severePct any) bool {
			return avg >= liveDelayBottleneckAvg || jsNumber(severePct) >= railBottleneckSevere
		}
		stopsTotal, bottlenecks := float64(len(sItems)), 0.0
		for _, it := range sItems {
			if n := float64(it.a.n); isBottleneck(round1(it.a.sum/n), liveDelayPct(float64(it.a.severe), n)) {
				bottlenecks++
			}
		}
		if len(sItems) > railNetworkStops {
			sItems = sItems[:railNetworkStops]
		}
		stops := make([]any, 0, len(sItems))
		for _, it := range sItems {
			n := float64(it.a.n)
			avg := round1(it.a.sum / n)
			sev := liveDelayPct(float64(it.a.severe), n)
			stops = append(stops, O(
				"stopId", it.key.stop, "stopName", it.key.stop, "lineCode", own(it.key.line),
				"agency", lineCompanyByCode(op, own(it.key.line), op.ShortName), "agencyId", op.ID,
				"arrivalCount", n, "visitCount", n, "sampleCount", n,
				"avgDelay", avg, "maxDelay", round1(it.a.max), "severeLatePct", sev,
				"isBottleneck", isBottleneck(avg, sev),
			))
		}

		hours24 := make([]any, 0, 24)
		for hr := 0; hr < 24; hr++ {
			hh := padStart(numToString(float64(hr)), 2, "0")
			next := padStart(numToString(float64((hr+1)%24)), 2, "0")
			o := O("hour", hh, "timeWindow", hh+":00 - "+next+":00", "visitCount", 0.0, "sampleCount", 0.0,
				"avgDelay", nil, "maxDelay", nil, "onTimePercentage", nil, "earlyPercentage", nil,
				"latePercentage", nil, "severeLatePercentage", nil)
			if a := &byHour[hr]; a.n > 0 {
				n := float64(a.n)
				o.Set("visitCount", n)
				o.Set("sampleCount", n)
				o.Set("avgDelay", round1(a.sum/n))
				o.Set("maxDelay", round1(a.max))
				o.Set("onTimePercentage", liveDelayPct(float64(a.onTime), n))
				o.Set("earlyPercentage", liveDelayPct(float64(a.early), n))
				o.Set("latePercentage", liveDelayPct(float64(a.late), n))
				o.Set("severeLatePercentage", liveDelayPct(float64(a.severe), n))
			}
			hours24 = append(hours24, o)
		}

		out = append(out, O(
			"agencyId", op.ID, "agency", op.Name, "shortName", op.ShortName, "mode", op.Mode,
			"tier", op.Tier, "method", op.Method,
			"onTimeMaxMins", on, "severeLateMins", float64(liveDelaySevereMins),
			"bottleneckRule", O("avgDelayMins", float64(liveDelayBottleneckAvg), "severeLatePct", float64(railBottleneckSevere)),
			"agencyStats", stats,
			"rankingMostDelayed", lines,
			"allStopDelays", stops,
			"stopsTotal", stopsTotal, "bottleneckStopsTotal", bottlenecks,
			"hourlyDelays", hours24,
			"delayMeasurementComparison", nil,
			"gpsGaps", nil,
			"feed", feedOrNil(feeds, op.ID),
			"staleAfterSec", trainStaleAfter(op.ID),
			"scheduledHours", nil,
		))
	}
	return out
}

// lineStats24h returns the 24h reliability header summary for a single line
// tracked in liveDelaysStore (matching /api/line/:id/stats schema).
func (s *liveDelaysStore) lineStats24h(agencyID, lineCode string, now time.Time) *Obj {
	if s == nil || agencyID == "" || lineCode == "" {
		return nil
	}
	normLine := strings.ToUpper(strings.TrimSpace(lineCode))
	if normLine == "" {
		return nil
	}
	cutoff := now.Add(-24 * time.Hour).UnixMilli()
	onMax := liveDelayOnTimeMax
	if opInfo, ok := isLiveDelayOperator(agencyID); ok && opInfo.OnTimeMaxMins > 0 {
		onMax = opInfo.OnTimeMaxMins
	}
	var n, late, onTime, early float64
	var sum float64
	s.forEachSampleSince(agencyID, cutoff, normLine, nil, func(sm *liveDelaySample) {
		n++
		sum += sm.DelayMins
		switch {
		case sm.DelayMins > onMax:
			late++
		case sm.DelayMins < -1:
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
		"avgDelayMins", round1(sum/n),
		"latePct", math.Round(late/n*1000)/10,
		"onTimePct", math.Round(onTime/n*1000)/10,
		"earlyPct", math.Round(early/n*1000)/10,
	)
}
