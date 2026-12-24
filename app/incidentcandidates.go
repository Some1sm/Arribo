package main

// The worst delays kept while the rows go by.

import (
	"container/heap"
)

type incTrack struct {
	vehicleID       any
	lineCode        any
	agency          any
	direction       any
	closeReason     any
	firstTs, lastTs float64
	hourOfDay       any
	maxDelay        float64
	delaySum        float64
	lastDelay       any
	sampleCount     float64
	stops           []any
	stopProgression []*Obj
	firstStop       any
	lastStop        any
	isDepot         bool

	endReason    any
	endStop      any
	endMomentTs  any
	endDelayMins any
	nextTrip     any
}

type incidentCand struct {
	id         any
	vehicleID  any
	lineID     any
	lineCode   any
	agency     any
	stopID     any
	stopName   any
	direction  any
	delayMins  any
	isRealTime any
	timestamp  any
	delay      float64
	ts         float64
	seq        int
}

// incidentCandBetter defines the top-K ranking order:
// delay_mins DESC, timestamp DESC, scan order ASC (deterministic tie-breaker).
func incidentCandBetter(a, b incidentCand) bool {
	if a.delay != b.delay {
		return a.delay > b.delay
	}
	if a.ts != b.ts {
		return a.ts > b.ts
	}
	return a.seq < b.seq
}

// incidentTopKHeap is a bounded min-heap keeping the best maxCap candidates
// (the worst retained candidate sits at index 0 for O(1) rejection).
type incidentTopKHeap struct {
	items  []incidentCand
	maxCap int
}

// offer considers a sample. Equal delays at the same moment rank in the
// order they were recorded.
func (h *incidentTopKHeap) offer(d *delayRow) {
	if !h.wouldAccept(d.delay, d.ts, int(d.id)) {
		return
	}
	k := d.kind
	h.consider(incidentCand{
		id: float64(d.id), vehicleID: d.vehicleID, lineID: k.lineIDAny,
		lineCode: k.lineAny, agency: k.agencyAny, stopID: k.stopIDAny,
		stopName: k.stopNameAny, direction: k.directionAny,
		delayMins: boxNumber(d.delay), isRealTime: numScanToAny(k.isRealtime),
		timestamp: d.ts, delay: d.delay, ts: d.ts, seq: int(d.id),
	})
}

func newIncidentTopKHeap(maxCap int) *incidentTopKHeap {
	return &incidentTopKHeap{maxCap: maxCap}
}

func (h *incidentTopKHeap) Len() int { return len(h.items) }

func (h *incidentTopKHeap) Less(i, j int) bool {
	return incidentCandBetter(h.items[j], h.items[i])
}

func (h *incidentTopKHeap) Swap(i, j int) { h.items[i], h.items[j] = h.items[j], h.items[i] }

func (h *incidentTopKHeap) Push(x any) { h.items = append(h.items, x.(incidentCand)) }

func (h *incidentTopKHeap) Pop() any {
	n := len(h.items)
	v := h.items[n-1]
	h.items = h.items[:n-1]
	return v
}

func (h *incidentTopKHeap) consider(c incidentCand) {
	if h.maxCap <= 0 {
		return
	}
	if len(h.items) < h.maxCap {
		h.items = append(h.items, c)
		heap.Fix(h, len(h.items)-1)
		return
	}
	if incidentCandBetter(c, h.items[0]) {
		h.items[0] = c
		heap.Fix(h, 0)
	}
}

func (h *incidentTopKHeap) materialize(isAnomaly float64) ([]*Obj, error) {
	if len(h.items) == 0 {
		return []*Obj{}, nil
	}
	items := h.take()
	out := make([]*Obj, len(items))
	for i, c := range items {
		formattedDate, err := madridDatetimeAny(c.timestamp)
		if err != nil {
			return nil, err
		}
		hourOfDay, err := madridHourAny(c.timestamp)
		if err != nil {
			return nil, err
		}
		out[i] = O(
			"id", c.id,
			"vehicleId", c.vehicleID,
			"lineId", c.lineID,
			"lineCode", c.lineCode,
			"agency", c.agency,
			"stopId", c.stopID,
			"stopName", c.stopName,
			"direction", c.direction,
			"delayMins", c.delayMins,
			"isRealTime", c.isRealTime,
			"timestamp", c.timestamp,
			"formattedDate", formattedDate,
			"hourOfDay", hourOfDay,
			"isAnomaly", isAnomaly,
		)
	}
	return out, nil
}
