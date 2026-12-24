package main

import (
	"context"
	"strconv"
	"time"
)

// Sagalés answers a request for either direction with the buses of both, and
// says in each trip which one it is on. Filing them under the direction asked
// for showed every bus twice, sometimes in an older position, and mixed the
// arrivals of both directions.

// sagalesTripDir is the direction a trip declares, or asked when it does not.
func sagalesTripDir(declared string, asked int) int {
	switch declared {
	case "0":
		return 0
	case "1":
		return 1
	}
	return asked
}

func sagalesDirKey(routeID, dirID int) string {
	return strconv.Itoa(routeID) + ":" + strconv.Itoa(dirID)
}

// keepOwnDirectionLocked drops the buses and predictions that belong to the
// other direction, which has its own request. On a circular line, with a single
// direction, there is no such request and everything stays. Caller must hold p.mu.
func (p *sagalesPoller) keepOwnDirectionLocked(routeID, dirID int, buses []sagalesBus, preds []sagalesStopPred) ([]sagalesBus, []sagalesStopPred) {
	other := 1 - dirID
	if p.staticTried[sagalesDirKey(routeID, other)] {
		if lm := p.lines[routeID]; lm == nil || lm.Dirs[other] == nil || len(lm.Dirs[other].Stops) == 0 {
			for i := range buses {
				buses[i].DirID = dirID
			}
			for i := range preds {
				preds[i].DirID = dirID
			}
			return buses, preds
		}
	}
	ownBuses := make([]sagalesBus, 0, len(buses))
	for _, b := range buses {
		if b.DirID == dirID {
			ownBuses = append(ownBuses, b)
		}
	}
	ownPreds := make([]sagalesStopPred, 0, len(preds))
	for _, pr := range preds {
		if pr.DirID == dirID {
			ownPreds = append(ownPreds, pr)
		}
	}
	return ownBuses, ownPreds
}

// dirBusesLocked is the buses of one direction. A bus that has just turned
// around can still be listed in the direction polled earlier: only its newest
// report counts. Caller must hold p.mu.
func (p *sagalesPoller) dirBusesLocked(routeID, dirID int) []sagalesBus {
	list := p.buses[sagalesDirKey(routeID, dirID)]
	others := p.buses[sagalesDirKey(routeID, 1-dirID)]
	superseded := func(b sagalesBus) bool {
		for _, o := range others {
			if b.VehicleID != "" && o.VehicleID == b.VehicleID &&
				(o.ObservedMs > b.ObservedMs || (o.ObservedMs == b.ObservedMs && dirID == 1)) {
				return true
			}
		}
		return false
	}
	for i, b := range list {
		if !superseded(b) {
			continue
		}
		kept := append([]sagalesBus(nil), list[:i]...)
		for _, r := range list[i+1:] {
			if !superseded(r) {
				kept = append(kept, r)
			}
		}
		return kept
	}
	return list
}

// onePlace is whether the buses of all lines, asked for one line at a time, are
// said to be at one point. None of them is shown then.
func (p *sagalesPoller) onePlace(buses []sagalesBus, nowMs int64) bool {
	if len(buses) == 0 {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.said == nil {
		p.said = map[string]sagalesBus{}
	}
	for _, b := range buses {
		p.said[b.VehicleID] = b
	}
	at := make([]LatLon, 0, len(p.said))
	for id, b := range p.said {
		if nowMs-b.ObservedMs > sagalesStaleSec*1000 {
			delete(p.said, id)
			continue
		}
		at = append(at, LatLon{b.Lat, b.Lon})
	}
	if !allAtOnePoint(at) {
		return false
	}
	for key := range p.buses {
		p.buses[key] = nil
	}
	return true
}

// noteSagalesAge remembers whether all the buses in an answer about a line are
// too old to show: Sagalés repeats its last ones when it has no news.
func noteSagalesAge(ctx context.Context, code string, buses []sagalesBus, now time.Time) {
	if len(buses) == 0 {
		return
	}
	err := errOldAnswer
	for _, b := range buses {
		if now.UnixMilli()-b.ObservedMs <= sagalesStaleSec*1000 {
			err = nil
		}
	}
	sourcesHealth.note(ctx, srcSagales+"/"+code, err, now)
}
