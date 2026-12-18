package main

// Interval indexing helpers for anomaly stretches and schedule stop indices.

import (
	"math"
	"sort"
	"strings"
)

// ---------------------------------------------------------------- anomalyIndex

type anomalyKey struct {
	vehicleID string
	lineCode  string
}

type anomalyEntry struct {
	obj        *Obj
	from       float64
	to         float64
	maxTo      float64
	lastServed float64
	minStart   float64
	maxEnd     float64
	origIdx    int
}

// anomalyIndex indexes an anomaly slice by (vehicleId, lineCode) with
// timestamp-sorted buckets and prefix maximums for O(log n) lookups.
type anomalyIndex struct {
	byKey         map[anomalyKey][]anomalyEntry
	touchingByKey map[anomalyKey][]anomalyEntry
}

func newAnomalyIndex(list []*Obj, fromKey, toKey string) *anomalyIndex {
	if len(list) == 0 {
		return &anomalyIndex{}
	}
	byKey := make(map[anomalyKey][]anomalyEntry, len(list))
	for i, j := range list {
		k := anomalyKey{vehicleID: j.Str("vehicleId"), lineCode: j.Str("lineCode")}
		from, to := j.Num(fromKey), j.Num(toKey)
		if math.IsNaN(from) || math.IsNaN(to) {
			continue
		}
		byKey[k] = append(byKey[k], anomalyEntry{
			obj:     j,
			from:    from,
			to:      to,
			origIdx: i,
		})
	}
	for k, bucket := range byKey {
		sort.Slice(bucket, func(i, j int) bool {
			if bucket[i].from != bucket[j].from {
				return bucket[i].from < bucket[j].from
			}
			return bucket[i].origIdx < bucket[j].origIdx
		})
		maxTo := bucket[0].to
		for i := range bucket {
			if bucket[i].to > maxTo {
				maxTo = bucket[i].to
			}
			bucket[i].maxTo = maxTo
		}
		byKey[k] = bucket
	}
	return &anomalyIndex{byKey: byKey}
}

func newDeadheadIndex(list []*Obj) *anomalyIndex {
	idx := newAnomalyIndex(list, "phantomFromTs", "phantomToTs")
	if len(list) == 0 {
		return idx
	}
	touchingByKey := make(map[anomalyKey][]anomalyEntry, len(list))
	for i, d := range list {
		k := anomalyKey{vehicleID: d.Str("vehicleId"), lineCode: d.Str("lineCode")}
		from, to, ls := d.Num("phantomFromTs"), d.Num("phantomToTs"), d.Num("lastServedTs")
		hasSpan := !math.IsNaN(from) && !math.IsNaN(to)
		hasLS := !math.IsNaN(ls)
		if !hasSpan && !hasLS {
			continue
		}
		var minStart, maxEnd float64
		switch {
		case hasSpan && hasLS:
			minStart = math.Min(ls, from)
			maxEnd = math.Max(ls, to)
		case hasSpan:
			minStart, maxEnd = from, to
		default:
			minStart, maxEnd = ls, ls
		}
		touchingByKey[k] = append(touchingByKey[k], anomalyEntry{
			obj:        d,
			from:       from,
			to:         to,
			lastServed: ls,
			minStart:   minStart,
			maxEnd:     maxEnd,
			origIdx:    i,
		})
	}
	for k, bucket := range touchingByKey {
		sort.Slice(bucket, func(i, j int) bool {
			if bucket[i].minStart != bucket[j].minStart {
				return bucket[i].minStart < bucket[j].minStart
			}
			return bucket[i].origIdx < bucket[j].origIdx
		})
		maxEnd := bucket[0].maxEnd
		for i := range bucket {
			if bucket[i].maxEnd > maxEnd {
				maxEnd = bucket[i].maxEnd
			}
			bucket[i].maxEnd = maxEnd
		}
		touchingByKey[k] = bucket
	}
	idx.touchingByKey = touchingByKey
	return idx
}

func upperStringFast(s string) string {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 0x80 {
			return strings.ToUpper(s)
		}
	}
	return s
}

func newRelinkWindowIndex(n int, get func(i int) (vehicleID, lineCode string, from, to float64)) *anomalyIndex {
	if n == 0 {
		return &anomalyIndex{}
	}
	byKey := make(map[anomalyKey][]anomalyEntry, n)
	for i := range n {
		vid, lc, from, to := get(i)
		if math.IsNaN(from) || math.IsNaN(to) {
			continue
		}
		k := anomalyKey{vehicleID: vid, lineCode: lc}
		byKey[k] = append(byKey[k], anomalyEntry{
			from:    from,
			to:      to,
			origIdx: i,
		})
	}
	for k, bucket := range byKey {
		sort.Slice(bucket, func(i, j int) bool {
			if bucket[i].from != bucket[j].from {
				return bucket[i].from < bucket[j].from
			}
			return bucket[i].origIdx < bucket[j].origIdx
		})
		maxTo := bucket[0].to
		for i := range bucket {
			if bucket[i].to > maxTo {
				maxTo = bucket[i].to
			}
			bucket[i].maxTo = maxTo
		}
		byKey[k] = bucket
	}
	return &anomalyIndex{byKey: byKey}
}

func (idx *anomalyIndex) hasCovering(vehicleID, lineCode string, ts float64) bool {
	if idx == nil || len(idx.byKey) == 0 || math.IsNaN(ts) {
		return false
	}
	bucket := idx.byKey[anomalyKey{vehicleID: vehicleID, lineCode: upperStringFast(lineCode)}]
	if len(bucket) == 0 {
		return false
	}
	hi := sort.Search(len(bucket), func(i int) bool { return bucket[i].from > ts })
	if hi == 0 || bucket[hi-1].maxTo < ts {
		return false
	}
	lo := sort.Search(hi, func(i int) bool { return bucket[i].maxTo >= ts })
	for i := lo; i < hi; i++ {
		if ts >= bucket[i].from && ts <= bucket[i].to {
			return true
		}
	}
	return false
}

func (idx *anomalyIndex) hasOverlapping(vehicleID, lineCode string, fromTs, toTs float64) bool {
	if idx == nil || len(idx.byKey) == 0 || math.IsNaN(fromTs) || math.IsNaN(toTs) {
		return false
	}
	bucket := idx.byKey[anomalyKey{vehicleID: vehicleID, lineCode: upperStringFast(lineCode)}]
	if len(bucket) == 0 {
		return false
	}
	hi := sort.Search(len(bucket), func(i int) bool { return bucket[i].from > toTs })
	if hi == 0 || bucket[hi-1].maxTo < fromTs {
		return false
	}
	lo := sort.Search(hi, func(i int) bool { return bucket[i].maxTo >= fromTs })
	for i := lo; i < hi; i++ {
		if bucket[i].from <= toTs && bucket[i].to >= fromTs {
			return true
		}
	}
	return false
}

func (idx *anomalyIndex) covering(vehicleID, lineCode, ts any) *Obj {
	if idx == nil || len(idx.byKey) == 0 || !truthy(vehicleID) {
		return nil
	}
	t := jsNumber(ts)
	if math.IsNaN(t) {
		return nil
	}
	bucket := idx.byKey[anomalyKey{vehicleID: jsString(vehicleID), lineCode: upperLine(lineCode)}]
	if len(bucket) == 0 {
		return nil
	}
	hi := sort.Search(len(bucket), func(i int) bool { return bucket[i].from > t })
	if hi == 0 || bucket[hi-1].maxTo < t {
		return nil
	}
	lo := sort.Search(hi, func(i int) bool { return bucket[i].maxTo >= t })
	var best *Obj
	bestIdx := 0
	for i := lo; i < hi; i++ {
		e := bucket[i]
		if t >= e.from && t <= e.to {
			if best == nil || e.origIdx < bestIdx {
				best = e.obj
				bestIdx = e.origIdx
			}
		}
	}
	return best
}

func (idx *anomalyIndex) overlapping(vehicleID, lineCode, fromTs, toTs any) *Obj {
	if idx == nil || len(idx.byKey) == 0 || !truthy(vehicleID) {
		return nil
	}
	from, to := jsNumber(fromTs), jsNumber(toTs)
	if math.IsNaN(from) || math.IsNaN(to) {
		return nil
	}
	bucket := idx.byKey[anomalyKey{vehicleID: jsString(vehicleID), lineCode: upperLine(lineCode)}]
	if len(bucket) == 0 {
		return nil
	}
	hi := sort.Search(len(bucket), func(i int) bool { return bucket[i].from > to })
	if hi == 0 || bucket[hi-1].maxTo < from {
		return nil
	}
	lo := sort.Search(hi, func(i int) bool { return bucket[i].maxTo >= from })
	var best *Obj
	bestIdx := 0
	for i := lo; i < hi; i++ {
		e := bucket[i]
		if e.from <= to && e.to >= from {
			if best == nil || e.origIdx < bestIdx {
				best = e.obj
				bestIdx = e.origIdx
			}
		}
	}
	return best
}

func (idx *anomalyIndex) touching(vehicleID, lineCode, fromTs, toTs any) *Obj {
	if idx == nil || len(idx.touchingByKey) == 0 || !truthy(vehicleID) {
		return nil
	}
	from, to := jsNumber(fromTs), jsNumber(toTs)
	if math.IsNaN(from) || math.IsNaN(to) {
		return nil
	}
	bucket := idx.touchingByKey[anomalyKey{vehicleID: jsString(vehicleID), lineCode: upperLine(lineCode)}]
	if len(bucket) == 0 {
		return nil
	}
	hi := sort.Search(len(bucket), func(i int) bool { return bucket[i].minStart > to })
	if hi == 0 || bucket[hi-1].maxEnd < from {
		return nil
	}
	lo := sort.Search(hi, func(i int) bool { return bucket[i].maxEnd >= from })
	var best *Obj
	bestIdx := 0
	for i := lo; i < hi; i++ {
		e := bucket[i]
		if (e.lastServed >= from && e.lastServed <= to) || (e.from <= to && e.to >= from) {
			if best == nil || e.origIdx < bestIdx {
				best = e.obj
				bestIdx = e.origIdx
			}
		}
	}
	return best
}

// ---------------------------------------------------------------- schedule lookups (historyDb helpers)

func lineIDFromCode(lineCode any) string {
	return reLeadingL.ReplaceAllString(strOr(lineCode, ""), "")
}

// scheduleStopIndex returns a cached stop-position lookup on the weekday grid.
func scheduleStopIndex() StopIndexFn {
	cache := map[string][]string{}
	known := map[string]bool{}
	return func(lineCode, direction, stopName any) *StopPos {
		key := jsString(lineCode) + "|" + jsString(direction)
		if !known[key] {
			ds := getDirectionSchedule(lineIDFromCode(lineCode), dirArg(direction), "weekday", "")
			if ds != nil && len(ds.Stops) > 0 {
				names := make([]string, len(ds.Stops))
				for i, s := range ds.Stops {
					names[i] = normalizeStopName(strOr(s.Raw.Get("name"), ""))
				}
				cache[key] = names
				known[key] = true
			}
		}
		names := cache[key]
		if names == nil {
			return nil
		}
		wanted := normalizeStopName(strOr(stopName, ""))
		var idx []int
		for i, n := range names {
			if n == wanted {
				idx = append(idx, i)
			}
		}
		if len(idx) == 0 {
			return nil
		}
		return &StopPos{Indexes: idx, LastIndex: len(names) - 1}
	}
}

func directionTerminus(lineCode, direction any) string {
	ds := getDirectionSchedule(lineIDFromCode(lineCode), dirArg(direction), "weekday", "")
	if ds == nil || len(ds.Stops) == 0 {
		return ""
	}
	return strOr(ds.Stops[len(ds.Stops)-1].Raw.Get("name"), "")
}

func directionStopNames(lineCode, direction any) []any {
	ds := getDirectionSchedule(lineIDFromCode(lineCode), dirArg(direction), "weekday", "")
	out := []any{}
	if ds == nil {
		return out
	}
	for _, s := range ds.Stops {
		out = append(out, strOr(s.Raw.Get("name"), ""))
	}
	return out
}

// scheduleTripMinutes returns the trip time in minutes, or nil.
func scheduleTripMinutes(lineCode, direction string) any {
	ds := getDirectionSchedule(lineIDFromCode(lineCode), dirArg(direction), "weekday", "")
	if ds == nil {
		return nil
	}
	m := ds.TotalTravelMinutes
	if isFinite(m) && m > 0 {
		return m
	}
	return nil
}
