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
	if !allAtOnePoint(at, time.UnixMilli(nowMs)) {
		return false
	}
	for key := range p.buses {
		p.buses[key] = nil
	}
	return true
}

// sagalesNews is what tells a source that repeats old answers from lines whose
// buses have gone home: Sagalés goes on listing the last ones of a line for hours.
type sagalesNews struct {
	old   map[string]bool // lines whose buses were all too old, since the last new one
	fresh time.Time       // when any line last had a new one
	round int             // and in which round of questions
}

const (
	sagalesOldLines = 3
	sagalesNoNews   = 10 * time.Minute // each line with buses is asked every two
)

// noteAge remembers when no line has any news: a whole round without any, in
// which every line with buses was asked, or a long while. The map drops an old
// bus at once, so an empty board must not wait long to say why. In the morning
// the buses of yesterday are still listed until the first ones leave.
func (p *sagalesPoller) noteAge(ctx context.Context, code string, buses []sagalesBus, now time.Time) {
	newest := int64(0)
	for _, b := range buses {
		newest = max(newest, b.ObservedMs)
	}
	day := now.In(madrid)
	first := time.Date(day.Year(), day.Month(), day.Day(), 6, 0, 0, 0, madrid)
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case len(buses) == 0:
		delete(p.news.old, code)
	case now.UnixMilli()-newest <= sagalesStaleSec*1000:
		p.news = sagalesNews{fresh: now, round: p.cycles}
		sourcesHealth.note(ctx, srcSagales+oldAnswers, nil, now)
	case day.Hour() >= 10 || newest >= first.UnixMilli():
		if p.news.old == nil {
			p.news.old = map[string]bool{}
		}
		p.news.old[code] = true
		aRound := p.cycles-p.news.round >= 2 // the one of the last news had begun before it
		if len(p.news.old) >= min(sagalesOldLines, len(p.lines)) && (aRound || now.Sub(p.news.fresh) >= sagalesNoNews) {
			sourcesHealth.note(ctx, srcSagales+oldAnswers, errOldAnswer, now)
		}
	}
}
