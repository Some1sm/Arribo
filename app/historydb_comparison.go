package main

// The operator's delays next to ours.

import (
	"errors"
	"sort"
)

type compAgg struct {
	comparedVisits      float64
	operatorDelaySum    float64
	measuredDelaySum    float64
	biasSum             float64
	agreedVisits        float64
	tripCheckedVisits   float64
	tripConfirmedVisits float64
}

type compLineKey struct {
	valid bool
	s     string
}

type compHourKey struct {
	valid bool
	n     float64
}

type compAccumulator struct {
	overall   compAgg
	lineAggs  map[compLineKey]*compAgg
	lineOrder []compLineKey
	hourAggs  map[compHourKey]*compAgg
	hourOrder []compHourKey
}

func newCompAccumulator() *compAccumulator {
	return &compAccumulator{
		lineAggs: map[compLineKey]*compAgg{},
		hourAggs: map[compHourKey]*compAgg{},
	}
}

func (ca *compAccumulator) add(lineCode, hour any, visits, opSum, measSum, biasSum, agreed, checked, confirmed float64) {
	addTo := func(a *compAgg) {
		a.comparedVisits += visits
		a.operatorDelaySum += opSum
		a.measuredDelaySum += measSum
		a.biasSum += biasSum
		a.agreedVisits += agreed
		a.tripCheckedVisits += checked
		a.tripConfirmedVisits += confirmed
	}
	addTo(&ca.overall)

	var lk compLineKey
	if s, ok := lineCode.(string); ok {
		lk = compLineKey{valid: true, s: s}
	}
	la := ca.lineAggs[lk]
	if la == nil {
		la = &compAgg{}
		ca.lineAggs[lk] = la
		ca.lineOrder = append(ca.lineOrder, lk)
	}
	addTo(la)

	var hk compHourKey
	if !isNullish(hour) {
		hk = compHourKey{valid: true, n: jsNumber(hour)}
	}
	ha := ca.hourAggs[hk]
	if ha == nil {
		ha = &compAgg{}
		ca.hourAggs[hk] = ha
		ca.hourOrder = append(ca.hourOrder, hk)
	}
	addTo(ha)
}

func (ca *compAccumulator) build() (*Obj, error) {
	if !(ca.overall.comparedVisits > 0) {
		return nil, nil
	}
	round1 := func(x float64) float64 {
		return jsRound(x*10) / 10
	}
	pct := func(part, whole float64) any {
		if whole > 0 {
			return jsRound(part/whole*1000) / 10
		}
		return nil
	}
	shape := func(o *Obj, a *compAgg) *Obj {
		var opAvg, measAvg, bias any
		if a.comparedVisits > 0 {
			opAvg = round1(a.operatorDelaySum / a.comparedVisits)
			measAvg = round1(a.measuredDelaySum / a.comparedVisits)
			bias = round1(a.biasSum / a.comparedVisits)
		}
		o.Set("comparedVisits", a.comparedVisits)
		o.Set("operatorAvgDelay", opAvg)
		o.Set("measuredAvgDelay", measAvg)
		o.Set("biasMins", bias)
		o.Set("agreedVisits", a.agreedVisits)
		o.Set("agreementPct", pct(a.agreedVisits, a.comparedVisits))
		o.Set("tripCheckedVisits", a.tripCheckedVisits)
		o.Set("tripConfirmedVisits", a.tripConfirmedVisits)
		o.Set("tripConfirmedPct", pct(a.tripConfirmedVisits, a.tripCheckedVisits))
		return o
	}

	var byLine []*Obj
	for _, lk := range ca.lineOrder {
		var code any
		if lk.valid {
			code = lk.s
		}
		byLine = append(byLine, shape(O("lineCode", code), ca.lineAggs[lk]))
	}
	if len(byLine) >= 2 {
		for _, r := range byLine {
			if _, ok := r.Get("lineCode").(string); !ok {
				return nil, errors.New("invalid line code")
			}
		}
	}
	lineNum := func(r *Obj) float64 {
		return orF(parseIntJS(reLeadingUpperL.ReplaceAllLiteralString(r.Str("lineCode"), "")), 0)
	}
	sortObjs(byLine, func(a, b *Obj) float64 { return lineNum(a) - lineNum(b) })

	hourOrder := append([]compHourKey(nil), ca.hourOrder...)
	sort.Slice(hourOrder, func(i, j int) bool {
		if hourOrder[i].valid != hourOrder[j].valid {
			return !hourOrder[i].valid
		}
		return hourOrder[i].n < hourOrder[j].n
	})
	byHour := make([]any, 0, len(hourOrder))
	for _, hk := range hourOrder {
		var hr any
		if hk.valid {
			hr = hk.n
		}
		byHour = append(byHour, shape(O("hour", hr), ca.hourAggs[hk]))
	}
	out := O("hasData", true, "method", "operator_trip")
	shape(out, &ca.overall)
	out.Set("byLine", objsToAny(byLine))
	out.Set("byHour", byHour)
	return out, nil
}
