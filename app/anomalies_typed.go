package main

import (
	"math"
	"sort"
)

// Typed anomaly detectors operating directly on []vehicleSample slices without
// materializing *Obj maps or calling Obj.Clone, plus the memoized stop index.

type vehicleSampleGroup struct {
	id   string
	list []vehicleSample
}

// forEachVehicleSampleGroup groups valid samples by vehicleId (sorted by
// localeCompareJS) and timestamp ASC without mutating the caller's slice.
// When all samples belong to a single vehicle, pass validation, and are
// already sorted by timestamp, it invokes fn directly with zero allocations.
func forEachVehicleSampleGroup(samples []vehicleSample, requireDir bool, fn func(vehicleID string, list []vehicleSample)) {
	if len(samples) == 0 {
		return
	}
	firstVeh := samples[0].vehicleID
	if firstVeh != "" {
		fastOK := true
		prevTs := math.Inf(-1)
		for i := range samples {
			s := &samples[i]
			if s.vehicleID != firstVeh ||
				(requireDir && s.direction == "") ||
				!isFinite(s.timestamp) || !isFinite(s.delayMins) || s.delayMins <= validDelayMin ||
				s.timestamp < prevTs {
				fastOK = false
				break
			}
			prevTs = s.timestamp
		}
		if fastOK {
			fn(firstVeh, samples)
			return
		}
	}

	idx := map[string]int{}
	var groups []vehicleSampleGroup
	for i := range samples {
		s := samples[i]
		if s.vehicleID == "" || (requireDir && s.direction == "") {
			continue
		}
		if !isFinite(s.timestamp) || !isFinite(s.delayMins) || s.delayMins <= validDelayMin {
			continue
		}
		gi, ok := idx[s.vehicleID]
		if !ok {
			gi = len(groups)
			idx[s.vehicleID] = gi
			groups = append(groups, vehicleSampleGroup{id: s.vehicleID})
		}
		groups[gi].list = append(groups[gi].list, s)
	}
	sort.SliceStable(groups, func(i, j int) bool {
		return localeCompareJS(groups[i].id, groups[j].id, false) < 0
	})
	for i := range groups {
		list := groups[i].list
		sort.SliceStable(list, func(a, b int) bool {
			return list[a].timestamp-list[b].timestamp < 0
		})
		fn(groups[i].id, list)
	}
}

func staleSampleStopNames(stale []vehicleSample) []any {
	out := make([]any, 0, len(stale))
	for i := range stale {
		name := stale[i].stopName
		if name != "" && (len(out) == 0 || out[len(out)-1] != name) {
			out = append(out, name)
		}
	}
	return out
}

func sameSampleRun(a, b vehicleSample) bool {
	return upperStringFast(a.lineCode) == upperStringFast(b.lineCode) &&
		a.direction != "" && a.direction == b.direction
}

func findDelayJumpsSamples(samples []vehicleSample) []*Obj {
	jumps := []*Obj{}
	forEachVehicleSampleGroup(samples, false, func(vehID string, list []vehicleSample) {
		i := 1
		for i < len(list) {
			before, after := list[i-1], list[i]
			elapsed := after.timestamp - before.timestamp
			rise := after.delayMins - before.delayMins
			bl := upperStringFast(before.lineCode)
			al := upperStringFast(after.lineCode)
			isJump := bl != "" && bl == al &&
				before.delayMins >= jumpFromMinMins &&
				elapsed <= jumpMaxGapMs &&
				rise >= jumpMinMins &&
				rise*60000 > elapsed+jumpSlackMins*60000
			if !isJump {
				i++
				continue
			}
			end := i
			for end+1 < len(list) &&
				upperStringFast(list[end+1].lineCode) == al &&
				list[end+1].timestamp-list[end].timestamp <= jumpStaleGapMs &&
				list[end+1].delayMins >= before.delayMins+jumpMinMins {
				end++
			}
			stale := list[i : end+1]
			jumps = append(jumps, O(
				"vehicleId", vehID,
				"lineCode", al,
				"direction", after.direction,
				"beforeTs", before.timestamp,
				"beforeStop", before.stopName,
				"delayBefore", before.delayMins,
				"jumpTs", after.timestamp,
				"jumpStop", after.stopName,
				"delayAfter", after.delayMins,
				"elapsedMins", jsRound(elapsed/60000),
				"staleFromTs", after.timestamp,
				"staleToTs", stale[len(stale)-1].timestamp,
				"staleStops", staleSampleStopNames(stale),
				"staleSampleCount", len(stale),
			))
			i = end + 1
		}
	})
	return jumps
}

func findTripRelinksSamples(samples []vehicleSample, stopIndex StopIndexFn) []*Obj {
	relinks := []*Obj{}
	forEachVehicleSampleGroup(samples, false, func(vehID string, list []vehicleSample) {
		position := func(s *vehicleSample) *StopPos {
			if stopIndex == nil {
				return nil
			}
			return stopIndex(s.lineCode, s.direction, s.stopName)
		}
		posMovesForward := func(e, l *StopPos) bool {
			return e != nil && l != nil && minIdx(e.Indexes) <= maxIdx(l.Indexes)
		}

		for i := 1; i < len(list); i++ {
			before, after := list[i-1], list[i]
			if !sameSampleRun(before, after) {
				continue
			}
			if after.timestamp-before.timestamp > relinkWindowMs {
				continue
			}
			if before.delayMins-after.delayMins < relinkDropMins {
				continue
			}
			var curPos *StopPos
			if stopIndex != nil {
				b := position(&list[i-1])
				if b == nil {
					continue
				}
				all := true
				for _, idx := range b.Indexes {
					if !(idx == 0 || idx == b.LastIndex) {
						all = false
						break
					}
				}
				if all {
					continue
				}
				a := position(&list[i])
				if !posMovesForward(b, a) {
					continue
				}
				curPos = b
			}
			start := i - 1
			for start-1 >= 0 &&
				sameSampleRun(list[start-1], after) &&
				list[start].timestamp-list[start-1].timestamp <= relinkStaleGapMs &&
				list[start-1].delayMins >= after.delayMins+relinkDropMins {
				if stopIndex != nil {
					prevPos := position(&list[start-1])
					if !posMovesForward(prevPos, curPos) {
						break
					}
					curPos = prevPos
				}
				start--
			}
			stale := list[start:i]
			relinks = append(relinks, O(
				"vehicleId", vehID,
				"lineCode", upperStringFast(after.lineCode),
				"direction", after.direction,
				"staleFromTs", stale[0].timestamp,
				"staleToTs", before.timestamp,
				"relinkTs", after.timestamp,
				"delayBefore", before.delayMins,
				"delayAfter", after.delayMins,
				"relinkStop", after.stopName,
				"staleStops", staleSampleStopNames(stale),
				"staleSampleCount", len(stale),
			))
		}
	})
	return relinks
}

type dhSampleRun struct {
	lineCode, direction string
	samples             []int32 // positions in the vehicle's list
	stops               map[string]struct{}
	firstIndex          float64
	maxIndex            float64
	lastIndex           int
	lastPos             *StopPos
	firstTs, lastTs     float64
}

func findDeadheadReturnsSamples(samples []vehicleSample, stopIndex StopIndexFn, tripMinutes func(lineCode, direction string) any) []*Obj {
	if stopIndex == nil || tripMinutes == nil {
		return []*Obj{}
	}
	found := []*Obj{}
	forEachVehicleSampleGroup(samples, true, func(vehID string, list []vehicleSample) {
		var runs []dhSampleRun
		for i := range list {
			s := list[i]
			lc := upperStringFast(s.lineCode)
			dir, stop, ts := s.direction, s.stopName, s.timestamp
			pos := stopIndex(lc, dir, stop)
			if pos == nil {
				continue
			}
			var run *dhSampleRun
			if len(runs) > 0 {
				run = &runs[len(runs)-1]
			}
			steppedBack := run != nil && minIdx(run.lastPos.Indexes) > maxIdx(pos.Indexes)
			if run == nil || run.lineCode != lc || run.direction != dir || steppedBack || ts-run.lastTs > dhRunGapMs {
				runs = append(runs, dhSampleRun{
					lineCode: lc, direction: dir, samples: []int32{int32(i)}, stops: map[string]struct{}{stop: {}},
					firstIndex: minIdx(pos.Indexes), maxIndex: maxIdx(pos.Indexes), lastIndex: pos.LastIndex,
					lastPos: pos, firstTs: ts, lastTs: ts,
				})
				continue
			}
			run.samples = append(run.samples, int32(i))
			run.stops[stop] = struct{}{}
			run.maxIndex = math.Max(run.maxIndex, maxIdx(pos.Indexes))
			run.lastPos = pos
			run.lastTs = ts
		}

		prevServed := -1
		for k := 0; k < len(runs); k++ {
			if len(runs[k].stops) < dhMinRunStops {
				continue
			}
			served := prevServed
			prevServed = k
			if served < 0 {
				continue
			}
			before, after := &runs[served], &runs[k]
			if before.lineCode != after.lineCode || before.direction != after.direction {
				continue
			}
			if after.firstIndex > dhRestartMaxIndex {
				continue
			}
			if before.maxIndex-after.firstIndex < math.Max(dhMinJumpStops, float64(after.lastIndex)/2) {
				continue
			}
			var between []int32
			for j := served + 1; j < k; j++ {
				if runs[j].lineCode == after.lineCode {
					between = append(between, runs[j].samples...)
				}
			}
			var closed *vehicleSample // the first one the other way
			oppStops := map[string]struct{}{}
			for _, at := range between {
				if s := &list[at]; s.direction != after.direction {
					if closed == nil {
						closed = s
					}
					oppStops[s.stopName] = struct{}{}
				}
			}
			if len(oppStops) != 1 {
				continue
			}
			oppDir := closed.direction
			oppMinutes := jsNumber(tripMinutes(after.lineCode, oppDir))
			if !isFinite(oppMinutes) || oppMinutes <= 0 {
				continue
			}
			returnMs := after.firstTs - before.lastTs
			if returnMs <= 0 || returnMs >= dhSpeedFactor*oppMinutes*60000 {
				continue
			}
			lastServed := &list[before.samples[len(before.samples)-1]]
			lsPos := stopIndex(before.lineCode, lastServed.direction, lastServed.stopName)
			var phantoms []*Obj
			for _, at := range between {
				s := &list[at]
				if n := len(phantoms); n > 0 {
					last := phantoms[n-1]
					if last.Str("stopName") == s.stopName && last.Str("direction") == s.direction {
						last.Set("lastTs", s.timestamp)
						last.Set("delayMins", math.Max(last.Num("delayMins"), s.delayMins))
						continue
					}
				}
				phantoms = append(phantoms, O(
					"stopName", s.stopName,
					"direction", s.direction,
					"delayMins", s.delayMins,
					"firstTs", s.timestamp,
					"lastTs", s.timestamp,
					"scheduledTime", s.scheduledTime,
				))
			}
			lastServedIndex := before.maxIndex
			if lsPos != nil {
				lastServedIndex = maxIdx(lsPos.Indexes)
			}
			ph := make([]any, len(phantoms))
			for i, p := range phantoms {
				ph[i] = p
			}
			found = append(found, O(
				"vehicleId", vehID,
				"lineCode", after.lineCode,
				"direction", after.direction,
				"oppositeDirection", oppDir,
				"lastServedStop", lastServed.stopName,
				"lastServedTs", before.lastTs,
				"lastServedDelay", lastServed.delayMins,
				"lastServedIndex", lastServedIndex,
				"directionLastIndex", after.lastIndex,
				"resumeStop", list[after.samples[0]].stopName,
				"resumeTs", after.firstTs,
				"resumeIndex", after.firstIndex,
				"returnMinutes", jsRound(returnMs/60000),
				"oppositeTripMinutes", oppMinutes,
				"phantomFromTs", list[between[0]].timestamp,
				"phantomToTs", list[between[len(between)-1]].timestamp,
				"phantoms", ph,
				"closedTrip", O(
					"direction", oppDir,
					"stopName", closed.stopName,
					"scheduledTime", closed.scheduledTime,
					"timestamp", closed.timestamp,
				),
			))
		}
	})
	return found
}

type stopIndexDirKey struct {
	lineCode  string
	direction string
}

type stopIndexCache struct {
	byDir map[stopIndexDirKey]map[string]*StopPos
	norm  map[string]string
}

func newStopIndexCache() *stopIndexCache {
	return &stopIndexCache{
		byDir: map[stopIndexDirKey]map[string]*StopPos{},
		norm:  map[string]string{},
	}
}

func (c *stopIndexCache) normalize(raw string) string {
	if n, ok := c.norm[raw]; ok {
		return n
	}
	n := normalizeStopName(raw)
	c.norm[raw] = n
	return n
}

func (c *stopIndexCache) lookup(lineCode, direction, stopName any) *StopPos {
	lineStr, ok := lineCode.(string)
	if !ok {
		lineStr = jsString(lineCode)
	}
	dirStr, ok := direction.(string)
	if !ok {
		dirStr = jsString(direction)
	}
	key := stopIndexDirKey{lineCode: lineStr, direction: dirStr}
	posByStop, loaded := c.byDir[key]
	if !loaded {
		ds := getDirectionSchedule(lineIDFromCode(lineCode), dirArg(direction), "weekday", "")
		if ds != nil && len(ds.Stops) > 0 {
			lastIdx := len(ds.Stops) - 1
			posByStop = make(map[string]*StopPos, len(ds.Stops))
			for i, s := range ds.Stops {
				n := c.normalize(strOr(s.Raw.Get("name"), ""))
				if pos, exists := posByStop[n]; exists {
					pos.Indexes = append(pos.Indexes, i)
				} else {
					posByStop[n] = &StopPos{Indexes: []int{i}, LastIndex: lastIdx}
				}
			}
		}
		c.byDir[key] = posByStop
	}
	if posByStop == nil {
		return nil
	}
	rawStop, ok := stopName.(string)
	if !ok {
		rawStop = strOr(stopName, "")
	}
	return posByStop[c.normalize(rawStop)]
}

// tripMinutesOnce is scheduleTripMinutes for one report, which asks for the
// same few directions thousands of times.
func tripMinutesOnce() func(lineCode, direction string) any {
	known := map[[2]string]any{}
	return func(lineCode, direction string) any {
		key := [2]string{lineCode, direction}
		m, ok := known[key]
		if !ok {
			m = scheduleTripMinutes(lineCode, direction)
			known[key] = m
		}
		return m
	}
}
