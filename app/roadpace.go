package main

// How the roads are going now. The time each section usually takes is a mean of
// all hours; at 6 in the morning buses are quicker and at 8 slower. Each section
// a bus finishes is set against its usual time, and what they come to over the
// last hour or so corrects the times ahead.
//
// Counted by operator: by line, and by bus, did no better on 24 December 2026
// (docs/ARRIVAL_ERRORS.md).

import (
	"math"
	"sync"
)

const (
	paceFade    = 40 * 60 // s after which a section counts for a third
	paceTrust   = 3000    // s of driving that weigh as much as what was assumed
	paceAllMore = 2       // times as many for all operators together
	paceNear    = 180     // s: closer than this the stops ahead matter more than the road
	paceAll     = ""      // key of all operators together
)

type paceSum struct{ real, usual, at float64 }

type roadPace struct {
	mu   sync.Mutex
	sums map[string]*paceSum
}

// note takes in a section that took real seconds, and usually takes usual.
func (r *roadPace) note(agencyID string, at, real, usual float64) {
	if usual < 5 || real > 4*usual+120 { // a pause, not the road
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sums == nil {
		r.sums = map[string]*paceSum{}
	}
	for _, key := range [2]string{agencyID, paceAll} {
		p := r.sums[key]
		if p == nil {
			p = &paceSum{at: at}
			r.sums[key] = p
		}
		w := math.Exp(-math.Max(0, at-p.at) / paceFade)
		p.real, p.usual, p.at = p.real*w+real, p.usual*w+usual, math.Max(at, p.at)
	}
}

// of is how long the operator's buses take now, for each second they usually do.
func (r *roadPace) of(agencyID string, now float64) float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	pace := 1.0
	for i, key := range [2]string{paceAll, agencyID} {
		if p := r.sums[key]; p != nil {
			trust := float64(paceTrust)
			if i == 0 {
				trust *= paceAllMore
			}
			w := math.Exp(-math.Max(0, now-p.at) / paceFade)
			pace = (p.real*w + trust*pace) / (p.usual*w + trust)
		}
	}
	return pace
}

// atPace corrects a usual time ahead, in seconds.
func atPace(usual, pace float64) float64 {
	if usual <= 0 {
		return usual
	}
	return usual * (1 + (pace-1)*usual/(usual+paceNear))
}
