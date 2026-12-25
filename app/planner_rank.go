package main

// Which of the timed journeys are shown.

import (
	"math"
	"slices"
	"sort"
)

// planWeights are the minutes a transfer and a walked minute count for, the
// most that walking may count, and the minutes per walked metre.
var planWeights = map[string][4]float64{
	"fastest":       {7, 2, 25, 0},
	"direct_only":   {7, 2, 25, 0},
	"least_walking": {5, 4, 60, 0.004},
}

// rankJourneys sorts by score, arrival and, after routing, walks that were
// routed before estimated ones.
func rankJourneys(js []*journey, preference any, routed bool) {
	name, _ := preference.(string)
	wt, ok := planWeights[name]
	if !ok {
		wt = planWeights["fastest"]
	}
	type ranked struct {
		j              *journey
		score, arrives float64
		approx         bool
	}
	list := make([]ranked, len(js))
	for i, j := range js {
		arrives := float64(int64(j.arriveAt))
		r := ranked{j: j, arrives: arrives}
		r.score = arrives/60000 + j.transfers*wt[0] +
			math.Min(wt[2], math.Ceil(j.walkSeconds/60)*wt[1]) + j.walkMeters*wt[3]
		for k := range j.walks {
			r.approx = r.approx || (routed && j.walks[k].present && j.walks[k].approx)
		}
		list[i] = r
	}
	sort.SliceStable(list, func(i, k int) bool {
		a, b := &list[i], &list[k]
		if d := a.score - b.score; d != 0 && !math.IsNaN(d) {
			return d < 0
		}
		if a.arrives != b.arrives {
			return a.arrives < b.arrives
		}
		if a.approx != b.approx {
			return b.approx
		}
		return a.j.walkMeters < b.j.walkMeters
	})
	for i := range list {
		js[i] = list[i].j
	}
}

func shortlistCandidates(sorted []*journey, limit int) []*journey {
	if len(sorted) == 0 || limit <= 0 {
		return nil
	}
	shortlist := make([]*journey, 0, limit)
	sigs := map[string]bool{}
	sawDirect := false
	for _, it := range sorted {
		sig := it.signature()
		if sigs[sig] {
			continue
		}
		sigs[sig] = true
		if it.transfers <= 0 {
			sawDirect = true
		}
		shortlist = append(shortlist, it)
		if len(shortlist) == limit {
			break
		}
	}
	// Preserve at least one direct candidate for final selection's !sawDirect rule
	// if all top-K distinct signatures happened to be transfers.
	if !sawDirect {
		addedDirect := 0
		for _, it := range sorted {
			if it.transfers > 0 {
				continue
			}
			sig := it.signature()
			if sigs[sig] {
				continue
			}
			sigs[sig] = true
			shortlist = append(shortlist, it)
			addedDirect++
			if addedDirect >= 2 {
				break
			}
		}
	}
	return shortlist
}

// asGood is whether j arrives no later than o and walks no more.
func (j *journey) asGood(o *journey) bool {
	return j.arriveAt <= o.arriveAt && j.walkMeters <= o.walkMeters+beatenSameWalkM
}

func selectFinalItineraries(sorted []*journey) []*journey {
	var selected []*journey
	sigs := map[string]bool{}
	sawTransfer, sawDirect := false, false
	for _, it := range sorted {
		sig := it.signature()
		if sigs[sig] {
			continue
		}
		if round := len(it.legs) > 1 && it.transfers == 0; round && sawDirect {
			// Round the end of the line, when one can go straight there: it takes the
			// place of the journey with a change, if it is good for anything.
			if sawTransfer || slices.ContainsFunc(selected, func(o *journey) bool { return o.transfers == 0 && o.asGood(it) }) {
				continue
			}
			sawTransfer = true
		} else if it.transfers > 0 {
			if !sawDirect && len(selected) >= 2 {
				continue
			}
			if sawTransfer && len(selected) >= 3 {
				continue
			}
			sawTransfer = true
		} else {
			sawDirect = true
		}
		sigs[sig] = true
		selected = append(selected, it)
		if len(selected) == 4 {
			break
		}
	}
	return selected
}
