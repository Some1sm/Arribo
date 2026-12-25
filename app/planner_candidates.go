package main

import (
	"math"
	"strings"
)

type cachedCandidate struct {
	isTransfer   bool
	origID       string
	destID       string
	r1           *graphRoute
	s1Start      int
	s1End        int
	ride1        float64
	r2           *graphRoute
	s2Start      int
	s2End        int
	ride2        float64
	transferStop *graphStop
	transferDist float64
	baseMins     float64
}

func (c cachedCandidate) firstStop() *graphStop {
	return c.r1.stops[c.s1Start]
}

func (c cachedCandidate) lastStop() *graphStop {
	if c.isTransfer {
		return c.r2.stops[c.s2End]
	}
	return c.r1.stops[c.s1End]
}

type candidateKey struct {
	isTransfer bool
	line1      string
	dir1       string
	from1      string
	to1        string
	line2      string
	dir2       string
	from2      string
	to2        string
}

func (c cachedCandidate) dedupKey() candidateKey {
	k := candidateKey{
		isTransfer: c.isTransfer,
		line1:      c.r1.lineID,
		dir1:       c.r1.direction,
		from1:      c.r1.stops[c.s1Start].id,
		to1:        c.r1.stops[c.s1End].id,
	}
	if c.isTransfer {
		k.line2 = c.r2.lineID
		k.dir2 = c.r2.direction
		k.from2 = c.r2.stops[c.s2Start].id
		k.to2 = c.r2.stops[c.s2End].id
	}
	return k
}

func (r *TransitRouter) materializeCandidate(cand cachedCandidate, o, d *stopCand, w1, w2 any) *Obj {
	total := walkMins(w1) + cand.baseMins + walkMins(w2)
	if !cand.isTransfer {
		stops := cand.r1.stops[cand.s1Start : cand.s1End+1]
		n := float64(cand.s1End - cand.s1Start)
		return O(
			"type", "direct", "transfersCount", 0.0, "stopsCount", n, "stopCount", n,
			"rideMinutes", cand.ride1, "totalDurationMinutes", total, "totalDurationMins", total,
			"originStop", o.obj, "destStop", d.obj, "walkToFirstStop", w1, "walkFromLastStop", w2,
			"legs", []any{r.makeLeg(cand.r1, stops, cand.ride1)},
		)
	}
	leg1 := cand.r1.stops[cand.s1Start : cand.s1End+1]
	leg2 := cand.r2.stops[cand.s2Start : cand.s2End+1]
	n1 := float64(cand.s1End - cand.s1Start)
	n2 := float64(cand.s2End - cand.s2Start)
	l1last, l2first := leg1[len(leg1)-1], leg2[0]
	tw := O(
		"from", gsLatLon(l1last), "to", gsLatLon(l2first), "fromStop", l1last.obj, "toStop", l2first.obj,
		"distanceMeters", jsRound(cand.transferDist), "walkingMinutes", math.Max(0, jsRound(cand.transferDist/80)),
	)
	return O(
		"type", "transfer", "transfersCount", 1.0, "transferStop", cand.transferStop.obj, "transferWalk", tw,
		"walkToFirstStop", w1, "walkFromLastStop", w2,
		"stopsCount", n1+n2, "stopCount", n1+n2, "rideMinutes", cand.ride1+cand.ride2,
		"transferWaitMinutes", 5.0, "totalDurationMinutes", total, "totalDurationMins", total,
		"originStop", o.obj, "destStop", d.obj,
		"legs", []any{r.makeLeg(cand.r1, leg1, cand.ride1), r.makeLeg(cand.r2, leg2, cand.ride2)},
	)
}

// walkPoint is where the walk to or from stop candidate c starts or ends when
// it is not the stop itself, with walkTo's and walkFrom's error for a name
// that is not a text.
func walkPoint(c *stopCand, optName, query any) ([]float64, error) {
	if truthy(c.obj.Get("pointCoord")) && truthy(c.obj.Get("distanceMeters")) {
		if _, err := trimStrict(or(or(or(c.obj.Get("pointName"), optName), objectName(query)), "")); err != nil {
			return nil, err
		}
		return latLonOf(c.obj.ObjAt("pointCoord")), nil
	}
	if rq := c.obj.ObjAt("requestedStop"); rq != nil && c.id != rq.Str("id") {
		return latLonOf(rq), nil
	}
	return nil, nil
}

// candidateJourneys are the candidates to time, whose JSON objects are built
// only when they are shown.
func (r *TransitRouter) candidateJourneys(candidates []cachedCandidate, origByID, destByID map[string]*stopCand, opt planOptions, origin, destination any) ([]*journey, error) {
	directOnly := strictEq(opt.preference, "direct_only")
	points := map[*stopCand][]float64{}
	pointOf := func(c *stopCand, optName, query any) ([]float64, error) {
		if p, ok := points[c]; ok {
			return p, nil
		}
		p, err := walkPoint(c, optName, query)
		points[c] = p
		return p, err
	}
	js := make([]*journey, 0, len(candidates))
	for i := range candidates {
		cand := &candidates[i]
		turns := cand.turnsRound()
		if directOnly && cand.isTransfer && !turns {
			continue
		}
		o, d := origByID[cand.origID], destByID[cand.destID]
		from, err := pointOf(o, opt.originName, origin)
		if err != nil {
			return nil, err
		}
		to, err := pointOf(d, opt.destName, destination)
		if err != nil {
			return nil, err
		}
		j := &journey{}
		if from != nil {
			j.walks[walkToStop] = journeyWalk{present: true, from: from, to: cand.firstStop().latLon()}
		}
		if to != nil {
			j.walks[walkFromStop] = journeyWalk{present: true, from: cand.lastStop().latLon(), to: to}
		}
		s1, e1 := cand.r1.stops[cand.s1Start], cand.r1.stops[cand.s1End]
		j.legsBuf[0] = journeyLeg{lineID: cand.r1.lineID, direction: cand.r1.direction, fromID: s1.id, toID: e1.id, fallbackSec: math.Max(minRideSec, cand.ride1*60)}
		j.legs = j.legsBuf[:1]
		if cand.isTransfer {
			s2, e2 := cand.r2.stops[cand.s2Start], cand.r2.stops[cand.s2End]
			j.legsBuf[1] = journeyLeg{lineID: cand.r2.lineID, direction: cand.r2.direction, fromID: s2.id, toID: e2.id, fallbackSec: math.Max(minRideSec, cand.ride2*60), turns: turns}
			j.legs = j.legsBuf[:2]
			j.transfers = 1
			j.walks[walkTransfer] = journeyWalk{present: true, from: e1.latLon(), to: s2.latLon()}
		}
		j.object = func() *Obj {
			// Neither can fail: walkPoint went through the same checks.
			w1, _ := walkTo(o, cand.firstStop(), opt, origin)
			w2, _ := walkFrom(d, cand.lastStop(), opt, destination)
			return r.materializeCandidate(*cand, o, d, w1, w2)
		}
		js = append(js, j)
	}
	return js, nil
}

// vagueSearchSize: a search with more candidates than this is vague, such as
// the text "a", which matches most stops. Its candidates take megabytes, so
// only the last one is kept, for vagueSearchKeep: the same visitor may ask
// again.
const (
	vagueSearchSize = 2000
	vagueSearchKeep = 60 * 1000 // ms
)

type vagueSearch struct {
	key        string
	candidates []cachedCandidate
	at         float64 // nowMs
}

func (r *TransitRouter) cachedCandidates(key string, orig, dest []*stopCand) []cachedCandidate {
	if v, ok := r.candidateCache.Get(key); ok {
		return v.([]cachedCandidate)
	}
	if r.vague.key == key {
		return r.vague.candidates
	}
	candidates := r.buildCandidates(orig, dest)
	if len(candidates) > vagueSearchSize {
		r.vague = vagueSearch{key, candidates, float64(nowMs())}
		return candidates
	}
	r.candidateCache.Set(key, candidates)
	if r.candidateCache.Len() > 32 {
		r.candidateCache.DeleteOldest()
	}
	return candidates
}

func (r *TransitRouter) dropVagueSearch(now float64) {
	if now-r.vague.at >= vagueSearchKeep {
		r.vague = vagueSearch{}
	}
}

func candidateCacheKey(orig, dest []*stopCand) string {
	var b strings.Builder
	for i, o := range orig {
		if i > 0 {
			b.WriteByte('\x1f')
		}
		b.WriteString(o.id)
	}
	b.WriteByte('\x1e')
	for i, d := range dest {
		if i > 0 {
			b.WriteByte('\x1f')
		}
		b.WriteString(d.id)
	}
	return b.String()
}

func (r *TransitRouter) buildCandidates(orig, dest []*stopCand) []cachedCandidate {
	numRoutes := len(r.routesGraph)
	origIdx := make([][]int, len(orig))
	for i, o := range orig {
		row := make([]int, numRoutes)
		for rIdx, route := range r.routesGraph {
			row[rIdx] = route.indexOf(o.id)
		}
		origIdx[i] = row
	}
	destIdx := make([][]int, len(dest))
	for i, d := range dest {
		row := make([]int, numRoutes)
		for rIdx, route := range r.routesGraph {
			row[rIdx] = route.indexOf(d.id)
		}
		destIdx[i] = row
	}

	type directSeenKey struct {
		lineID, direction, origID, destID string
	}
	type transferSeenKey struct {
		line1, line2, tsID, s2ID, origID, destID string
	}
	var direct, transfer []cachedCandidate
	seenDirect := map[directSeenKey]struct{}{}
	seenTransfer := map[transferSeenKey]struct{}{}
	for oIdx, o := range orig {
		oRow := origIdx[oIdx]
		for dIdx, d := range dest {
			if o.id == d.id {
				continue
			}
			dRow := destIdx[dIdx]
			for rIdx, route := range r.routesGraph {
				oi := oRow[rIdx]
				if oi == -1 {
					continue
				}
				di := dRow[rIdx]
				if di == -1 || di <= oi {
					continue
				}
				key := directSeenKey{route.lineID, route.direction, o.id, d.id}
				if _, ok := seenDirect[key]; ok {
					continue
				}
				seenDirect[key] = struct{}{}
				n := float64(di - oi)
				ride := math.Max(3, jsRound(n*1.8))
				direct = append(direct, cachedCandidate{
					origID:   o.id,
					destID:   d.id,
					r1:       route,
					s1Start:  oi,
					s1End:    di,
					ride1:    ride,
					baseMins: ride,
				})
			}
		}
	}
	for oIdx, o := range orig {
		oRow := origIdx[oIdx]
		for dIdx, d := range dest {
			if o.id == d.id {
				continue
			}
			dRow := destIdx[dIdx]
			for r1Idx, r1 := range r.routesGraph {
				oi := oRow[r1Idx]
				if oi == -1 {
					continue
				}
				edgesByStop := r.transfers[r1Idx]
				for t1 := oi + 1; t1 < len(r1.stops); t1++ {
					ts := r1.stops[t1]
					for _, edge := range edgesByStop[t1] {
						di := dRow[edge.r2Idx]
						if di == -1 || di <= edge.s2Idx {
							continue
						}
						r2 := r.routesGraph[edge.r2Idx]
						s2 := r2.stops[edge.s2Idx]
						key := transferSeenKey{r1.lineID, r2.lineID, ts.id, s2.id, o.id, d.id}
						if _, ok := seenTransfer[key]; ok {
							continue
						}
						seenTransfer[key] = struct{}{}
						n1, n2 := float64(t1-oi), float64(di-edge.s2Idx)
						ride1 := math.Max(2, jsRound(n1*1.8))
						ride2 := math.Max(2, jsRound(n2*1.8))
						twMins := math.Max(0, jsRound(edge.dist/80))
						base := ride1 + 5 + ride2 + twMins
						transfer = append(transfer, cachedCandidate{
							isTransfer:   true,
							origID:       o.id,
							destID:       d.id,
							r1:           r1,
							s1Start:      oi,
							s1End:        t1,
							ride1:        ride1,
							r2:           r2,
							s2Start:      edge.s2Idx,
							s2End:        di,
							ride2:        ride2,
							transferStop: ts,
							transferDist: edge.dist,
							baseMins:     base,
						})
					}
				}
			}
		}
	}
	return dedupCandidates(direct, transfer)
}

func dedupCandidates(direct, transfer []cachedCandidate) []cachedCandidate {
	total := len(direct) + len(transfer)
	idxByKey := make(map[candidateKey]int, total)
	out := make([]cachedCandidate, 0, total)
	add := func(cand cachedCandidate) {
		k := cand.dedupKey()
		if idx, exists := idxByKey[k]; exists {
			out[idx] = cand
			return
		}
		idxByKey[k] = len(out)
		out = append(out, cand)
	}
	for _, cand := range direct {
		add(cand)
	}
	for _, cand := range transfer {
		add(cand)
	}
	return out
}
