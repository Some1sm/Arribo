package main

// The figures of arrivalcheck.go: their file, and what /api/analytics/arrivals and
// the sources page say of them.

import (
	"encoding/json"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (e *arrivalErrs) halve() {
	for i := range e {
		e[i] /= 2
	}
}

// ageLocked halves the counts once a week, so that a figure follows how things
// are now.
func (c *arrivalCheck) ageLocked(now int64) {
	if c.aged == 0 {
		c.aged = now
	}
	for now-c.aged >= int64(arrivalWeeks/time.Second) {
		c.aged += int64(arrivalWeeks / time.Second)
		for _, a := range c.by {
			for _, h := range a.hours {
				if h != nil {
					h.each(func(_, _ int, e *arrivalErrs) { e.halve() })
				}
			}
		}
		c.dirty = true
	}
}

type arrivalFile struct {
	Since    int64                        `json:"since"`
	Aged     int64                        `json:"aged"`
	Agencies map[string]arrivalFileAgency `json:"agencies"`
}

type arrivalFileAgency struct {
	// hour -> kind -> minutes ahead -> [bin, count, bin, count, ...]
	Hours map[string]map[string]map[string][]int `json:"hours"`
}

func (c *arrivalCheck) load() {
	if c.path == "" {
		return
	}
	b, err := os.ReadFile(c.path)
	if err != nil {
		return
	}
	var f arrivalFile
	if err := json.Unmarshal(b, &f); err != nil {
		keepUnreadable(c.path, err)
		return
	}
	c.since, c.aged = f.Since, f.Aged
	for id, fa := range f.Agencies {
		a := &arrivalAgency{}
		for hour, kinds := range fa.Hours {
			n, err := strconv.Atoi(hour)
			if err != nil || n < 0 || n > 23 {
				continue
			}
			h := &arrivalTally{}
			h.each(func(k, i int, e *arrivalErrs) {
				list := kinds[arrivalKindNames[k]][strconv.Itoa(arrivalAhead[i])]
				for j := 0; j+1 < len(list); j += 2 {
					if bin, count := list[j], list[j+1]; bin >= 0 && bin < arrivalBins && count > 0 && count <= math.MaxUint16 {
						e[bin] = uint16(count)
					}
				}
			})
			a.hours[n] = h
		}
		c.by[id] = a
	}
}

func (c *arrivalCheck) save(force bool) {
	if c == nil || c.path == "" {
		return
	}
	c.saveMu.Lock()
	defer c.saveMu.Unlock()
	c.mu.Lock()
	if !c.dirty || (!force && time.Since(c.lastSave) < arrivalSaveEvery) {
		c.mu.Unlock()
		return
	}
	f := arrivalFile{c.since, c.aged, map[string]arrivalFileAgency{}}
	for id, a := range c.by {
		fa := arrivalFileAgency{map[string]map[string]map[string][]int{}}
		for hour, h := range a.hours {
			if h == nil {
				continue
			}
			kinds := map[string]map[string][]int{}
			h.each(func(k, i int, e *arrivalErrs) {
				var list []int
				for bin, count := range e {
					if count > 0 {
						list = append(list, bin, int(count))
					}
				}
				if list == nil {
					return
				}
				name := arrivalKindNames[k]
				if kinds[name] == nil {
					kinds[name] = map[string][]int{}
				}
				kinds[name][strconv.Itoa(arrivalAhead[i])] = list
			})
			fa.Hours[strconv.Itoa(hour)] = kinds
		}
		f.Agencies[id] = fa
	}
	c.dirty, c.lastSave = false, time.Now()
	c.mu.Unlock()
	writeJSONAtomicWithRetry(c.path, f, "[Arrivals]", &c.mu, func() { c.dirty = true })
}

// arrivalFigures sums errors up.
type arrivalFigures struct {
	n                         int
	typical, bias, worstTenth float64 // minutes; bias above 0: later than said
}

func figuresOf(errs *[arrivalBins]uint32) (f arrivalFigures, ok bool) {
	type step struct {
		size float64
		n    int
	}
	var all []step
	for bin, n := range errs {
		if n > 0 {
			f.n += int(n)
			all = append(all, step{math.Abs(arrivalBinMid(bin)), int(n)})
		}
	}
	if f.n < arrivalMinShown {
		return f, false
	}
	at := 0
	for bin, n := range errs { // the middle one of the signed errors
		if at += int(n); at*2 >= f.n {
			f.bias = arrivalBinMid(bin)
			break
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].size < all[j].size })
	at = 0
	for _, s := range all {
		was := at
		at += s.n
		if was*2 < f.n && at*2 >= f.n {
			f.typical = s.size
		}
		if was*10 < f.n*9 && at*10 >= f.n*9 {
			f.worstTenth = s.size
		}
	}
	return f, true
}

func (f arrivalFigures) obj() *Obj {
	r := func(v float64) float64 { return math.Round(v*10) / 10 }
	return O("samples", float64(f.n), "typicalMins", r(f.typical), "biasMins", r(f.bias), "worstTenthMins", r(f.worstTenth))
}

// report lists the operators that have been compared, by name.
func (c *arrivalCheck) report(agencyID string) *Obj {
	list := []any{}
	since := any(nil)
	if c != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.since > 0 {
			since = isoString(c.since * 1000)
		}
		var ids []string
		for id := range c.by {
			if agencyID == "" || strings.TrimSuffix(id, arrivalHint) == agencyID {
				ids = append(ids, id)
			}
		}
		sort.Strings(ids)
		for _, id := range ids {
			if o := c.by[id].report(id); o != nil {
				list = append(list, o)
			}
		}
	}
	ahead := make([]any, len(arrivalAhead))
	for i, m := range arrivalAhead {
		ahead[i] = float64(m)
	}
	return O("since", since, "minutesAhead", ahead, "operators", list)
}

func (a *arrivalAgency) report(id string) *Obj {
	var sums [arrivalKinds][len(arrivalAhead)][arrivalBins]uint32
	const ten = 2 // of arrivalAhead: the one given by hour
	hours, anyHour := make([]any, 24), false
	for hour, h := range a.hours {
		if h == nil {
			continue
		}
		var own [arrivalBins]uint32
		h.each(func(k, i int, e *arrivalErrs) {
			for bin, n := range e {
				sums[k][i][bin] += uint32(n)
				if k == arrivalShown && i == ten {
					own[bin] = uint32(n)
				}
			}
		})
		if f, ok := figuresOf(&own); ok {
			hours[hour], anyHour = math.Round(f.typical*10)/10, true
		}
	}
	rows, any1 := []any{}, false
	for i, m := range arrivalAhead {
		row := O("minutes", float64(m))
		for k, name := range arrivalKindNames {
			if f, ok := figuresOf(&sums[k][i]); ok {
				row.Set(name, f.obj())
				any1 = true
			} else {
				row.Set(name, nil)
			}
		}
		rows = append(rows, row)
	}
	if !any1 {
		return nil
	}
	id, hinted := strings.CutSuffix(id, arrivalHint)
	name := id
	if info := operatorInfoOf(id); info != nil {
		name = info.Name
	}
	if only := arrivalNames[id][hinted]; only != "" {
		name = only
	}
	o := O("agencyId", id, "name", name, "measuredWith", "gps", "ahead", rows)
	if hinted {
		o.Set("measuredWith", "last_prediction")
	}
	if anyHour {
		o.Set("typicalByHour", hours)
	}
	return o
}

// arrivalNames say whose times are compared where they are only some of the lines:
// those with GPS, and those with only predictions (true).
var arrivalNames = map[string]map[bool]string{
	gencatBusAgencyID: {true: "Monbus"},
	atmUrbanAgencyID:  {false: "Calafell, L57A i L61A", true: "Abrera (Monbus)"},
}

// hArrivals serves /api/analytics/arrivals[?agency=]: how right the times are.
func (s *Server) hArrivals(q *xreq, res *xres) error {
	agency := jsTrim(jsString(or(qv(q, "agency"), "")))
	if agency != "" && operatorInfoOf(agency) == nil {
		res.status = http.StatusBadRequest
		res.json(O("success", false, "error", "Unknown operator."))
		return nil
	}
	res.h.Set("Cache-Control", "public, max-age=300")
	res.json(spreadAny(O("success", true), arrivalsLive.Load().report(agency)))
	return nil
}

func operatorInfoOf(id string) *operatorInfo {
	for _, info := range lineOperators() {
		if info.ID == id {
			return &info
		}
	}
	return nil
}
