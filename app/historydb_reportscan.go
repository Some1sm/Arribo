package main

// One pass over the arrivals for the daily report.

import (
	"database/sql"
	"math"
)

type journalismLineAgg struct {
	lineCode       any
	agency         any
	cnt            float64
	rawSampleCount float64
	delaySum       float64
	maxDelay       float64
	hasMax         bool
	onTime         float64
	early          float64
	late           float64
}

type journalismAgencyAgg struct {
	agency         any
	cnt            float64
	rawSampleCount float64
	lines          map[string]struct{}
	delaySum       float64
	onTime         float64
	early          float64
	late           float64
}

type journalismStopKey struct {
	agency    sql.NullString
	recLineID sql.NullString
	stopID    sql.NullString
}

type journalismStopHourKey struct {
	hour uint8
	stop journalismStopKey
}

type journalismStopAgg struct {
	stopId         any
	recordedLineId any
	stopName       any
	stopNameNS     sql.NullString
	lineCode       any
	lineCodeNS     sql.NullString
	agency         any
	cnt            float64
	rawSampleCount float64
	delaySum       float64
	maxDelay       float64
	hasMax         bool
	severe         float64
}

type journalismStopHourAgg struct {
	hourOfDay      string
	stopId         any
	recordedLineId any
	stopName       any
	stopNameNS     sql.NullString
	lineCode       any
	lineCodeNS     sql.NullString
	agency         any
	cnt            float64
	delaySum       float64
	maxDelay       float64
	hasMax         bool
	severe         float64
}

type journalismHourAgg struct {
	hourOfDay      string
	cnt            float64
	rawSampleCount float64
	delaySum       float64
	maxDelay       float64
	hasMax         bool
	onTime         float64
	early          float64
	late           float64
	severe         float64
}

type journalismScan struct {
	totalArrivals      float64
	monitoredLines     map[string]struct{}
	delaySum           float64
	maxDelay           float64
	hasMax             bool
	totalOnTime        float64
	totalEarly         float64
	totalLate          float64
	totalSevere        float64
	nonRealtimeSamples float64
	rawSampleCount     float64
	lines              map[sql.NullString]*journalismLineAgg
	agencies           map[sql.NullString]*journalismAgencyAgg
	stopHours          map[journalismStopHourKey]*journalismStopHourAgg
	allStops           map[journalismStopKey]*journalismStopAgg
	hours              [24]*journalismHourAgg
	comp               *compAccumulator
}

func (r *dbReader) scanJournalismReport(cutoff, until float64, useVisits bool, idx *anomalyIndex) (*journalismScan, error) {
	sc := &journalismScan{
		monitoredLines: map[string]struct{}{},
		lines:          map[sql.NullString]*journalismLineAgg{},
		agencies:       map[sql.NullString]*journalismAgencyAgg{},
		stopHours:      map[journalismStopHourKey]*journalismStopHourAgg{},
		allStops:       map[journalismStopKey]*journalismStopAgg{},
		comp:           newCompAccumulator(),
	}

	var lastLineKey sql.NullString
	var lastLineAgg *journalismLineAgg
	var lastAgencyKey sql.NullString
	var lastAgencyAgg *journalismAgencyAgg

	ingestRow := func(agency, lineCode, recLineID, stopID, stopName sql.NullString, hourOfDay string, hourIdx int,
		delay, onTime, early, late, severe, rawSampleCount, nonRt float64,
		hasMax bool) {
		sc.totalArrivals++
		sc.delaySum += delay
		if hasMax && (!sc.hasMax || delay > sc.maxDelay) {
			sc.maxDelay = delay
			sc.hasMax = true
		}
		sc.totalOnTime += onTime
		sc.totalEarly += early
		sc.totalLate += late
		sc.totalSevere += severe
		sc.nonRealtimeSamples += nonRt
		sc.rawSampleCount += rawSampleCount

		// Per-line rollup (all hours)
		la := lastLineAgg
		if la == nil || lineCode != lastLineKey {
			if lineCode.Valid {
				sc.monitoredLines[lineCode.String] = struct{}{}
			}
			la = sc.lines[lineCode]
			if la == nil {
				la = &journalismLineAgg{lineCode: nullStrToAny(lineCode), agency: nullStrToAny(agency)}
				sc.lines[lineCode] = la
			}
			lastLineKey = lineCode
			lastLineAgg = la
		}
		la.cnt++
		la.rawSampleCount += rawSampleCount
		la.delaySum += delay
		if hasMax && (!la.hasMax || delay > la.maxDelay) {
			la.maxDelay = delay
			la.hasMax = true
		}
		la.onTime += onTime
		la.early += early
		la.late += late

		// Per-agency rollup (all hours)
		aa := lastAgencyAgg
		if aa == nil || agency != lastAgencyKey {
			aa = sc.agencies[agency]
			if aa == nil {
				aa = &journalismAgencyAgg{agency: nullStrToAny(agency), lines: map[string]struct{}{}}
				sc.agencies[agency] = aa
			}
			lastAgencyKey = agency
			lastAgencyAgg = aa
		}
		aa.cnt++
		aa.rawSampleCount += rawSampleCount
		aa.delaySum += delay
		aa.onTime += onTime
		aa.early += early
		aa.late += late
		if lineCode.Valid {
			aa.lines[lineCode.String] = struct{}{}
		}

		if hourIdx < 5 {
			return
		}

		// Per-stop-hour rollup (non-night)
		sk := journalismStopKey{agency: agency, recLineID: recLineID, stopID: stopID}
		shk := journalismStopHourKey{hour: uint8(hourIdx), stop: sk}
		sha := sc.stopHours[shk]
		if sha == nil {
			sha = &journalismStopHourAgg{
				hourOfDay:      hourOfDay,
				stopId:         nullStrToAny(stopID),
				recordedLineId: nullStrToAny(recLineID),
				stopName:       nullStrToAny(stopName),
				stopNameNS:     stopName,
				lineCode:       nullStrToAny(lineCode),
				lineCodeNS:     lineCode,
				agency:         nullStrToAny(agency),
			}
			sc.stopHours[shk] = sha
		} else {
			if next := nullStrMax(sha.stopNameNS, stopName); next != sha.stopNameNS {
				sha.stopNameNS = next
				sha.stopName = nullStrToAny(next)
			}
			if next := nullStrMax(sha.lineCodeNS, lineCode); next != sha.lineCodeNS {
				sha.lineCodeNS = next
				sha.lineCode = nullStrToAny(next)
			}
		}
		sha.cnt++
		sha.delaySum += delay
		if hasMax && (!sha.hasMax || delay > sha.maxDelay) {
			sha.maxDelay = delay
			sha.hasMax = true
		}
		sha.severe += severe

		// Per-stop rollup (non-night)
		sa := sc.allStops[sk]
		if sa == nil {
			sa = &journalismStopAgg{
				stopId:         nullStrToAny(stopID),
				recordedLineId: nullStrToAny(recLineID),
				stopName:       nullStrToAny(stopName),
				stopNameNS:     stopName,
				lineCode:       nullStrToAny(lineCode),
				lineCodeNS:     lineCode,
				agency:         nullStrToAny(agency),
			}
			sc.allStops[sk] = sa
		} else {
			if next := nullStrMax(sa.stopNameNS, stopName); next != sa.stopNameNS {
				sa.stopNameNS = next
				sa.stopName = nullStrToAny(next)
			}
			if next := nullStrMax(sa.lineCodeNS, lineCode); next != sa.lineCodeNS {
				sa.lineCodeNS = next
				sa.lineCode = nullStrToAny(next)
			}
		}
		sa.cnt++
		sa.rawSampleCount += rawSampleCount
		sa.delaySum += delay
		if hasMax && (!sa.hasMax || delay > sa.maxDelay) {
			sa.maxDelay = delay
			sa.hasMax = true
		}
		sa.severe += severe

		// Per-hour rollup (non-night)
		ha := sc.hours[hourIdx]
		if ha == nil {
			ha = &journalismHourAgg{hourOfDay: hourOfDay}
			sc.hours[hourIdx] = ha
		}
		ha.cnt++
		ha.rawSampleCount += rawSampleCount
		ha.delaySum += delay
		if hasMax && (!ha.hasMax || delay > ha.maxDelay) {
			ha.maxDelay = delay
			ha.hasMax = true
		}
		ha.onTime += onTime
		ha.early += early
		ha.late += late
		ha.severe += severe
	}

	var hourCache madridHourCache
	x, err := r.newRowExcluder(idx)
	if err != nil {
		return nil, err
	}

	if useVisits {
		mataroVisitAgency := sql.NullString{String: "Mataró Bus (Avanza)", Valid: true}
		var (
			lastCompLine                   sql.NullString
			lastCompUpper                  any
			lastRecLineKey, lastRecLineVal sql.NullString
		)
		err := r.eachVisit(visitScan{rowScope: rowScope{since: cutoff, until: until, where: mataroVisitsScopeSQL}}, func(v *visitRow) error {
			if x.visit(v) {
				return nil
			}
			_, hourOfDay, hourIdx, lookupErr := hourCache.lookupFloat(v.lastTs, true)
			if lookupErr != nil {
				return lookupErr
			}
			lineCode, stopName, delay := v.kind.lineCode, v.kind.stopName, v.delay
			onTime, early, late, severe := classifyPunctuality(delay)
			var nonRt float64
			if v.kind.isRealtime.valid && v.kind.isRealtime.f == 0 {
				nonRt = v.samples
			}
			recLineID := lastRecLineVal
			if lineCode != lastRecLineKey || !lastRecLineKey.Valid {
				recLineID = lineCode
				if lineCode.Valid && len(lineCode.String) > 0 && (lineCode.String[0] == 'L' || lineCode.String[0] == 'l') {
					recLineID = sql.NullString{String: lineCode.String[1:], Valid: true}
				}
				lastRecLineKey = lineCode
				lastRecLineVal = recLineID
			}
			ingestRow(mataroVisitAgency, lineCode, recLineID, stopName, stopName, hourOfDay, hourIdx,
				delay, onTime, early, late, severe, v.samples, nonRt, true)

			if v.kind.measuredMethod.String == "operator_trip" && v.measured.valid {
				var agreed, checked, confirmed float64
				if math.Abs(delay-v.measured.f) <= 1 {
					agreed = 1
				}
				if v.kind.tripAgrees.valid {
					checked = 1
					if v.kind.tripAgrees.f == 1 {
						confirmed = 1
					}
				}
				if lineCode != lastCompLine || !lastCompLine.Valid {
					lastCompLine = lineCode
					if lineCode.Valid {
						lastCompUpper = jsUpper(lineCode.String)
					} else {
						lastCompUpper = nil
					}
				}
				sc.comp.add(lastCompUpper, float64(hourIdx), 1,
					delay, v.measured.f, v.measured.f-delay,
					agreed, checked, confirmed)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		return sc, nil
	}

	err = r.eachDelay(delayScan{rowScope: rowScope{since: cutoff, until: until, where: mataroScopeSQL}}, func(d *delayRow) error {
		if x.delay(d) {
			return nil
		}
		_, hourOfDay, hourIdx, lookupErr := hourCache.lookupFloat(d.ts, true)
		if lookupErr != nil {
			return lookupErr
		}
		k := d.kind
		onTime, early, late, severe := classifyPunctuality(d.delay)
		var nonRt float64
		if k.isRealtime.valid && k.isRealtime.f == 0 {
			nonRt = 1
		}
		ingestRow(k.agency, k.lineCode, k.lineID, k.stopID, k.stopName, hourOfDay, hourIdx,
			d.delay, onTime, early, late, severe, 1, nonRt, true)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return sc, nil
}
