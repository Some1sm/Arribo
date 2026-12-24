package main

// What a visitor asks of a trip besides its ends: to leave or to arrive by a time, how
// they walk, and what they would rather not take.

import (
	"errors"
	"math"
	"regexp"
	"slices"
	"strings"
)

type planWish struct {
	at                           float64 // to leave, or to arrive by; milliseconds
	arrive                       bool
	date, clock                  any // as asked, for the answer
	speed, maxWalk, preference   any
	without                      []string // kinds of transport, operators and companies
	stepFree                     bool
	trip                         string // the one of the link opened, and its minute of the day
	tripClock                    float64
	explicitFrom, explicitTo     bool
	typedFrom, typedTo, from, to any
}

// planKinds are the kinds of transport one can leave out, by GTFS route_type.
var planKinds = map[string]func(kind int16) bool{
	"tram":  func(k int16) bool { return k == 0 || k >= 900 && k < 1000 },
	"metro": func(k int16) bool { return k == 1 || k >= 400 && k < 500 },
	"train": func(k int16) bool { return k == 2 || k >= 100 && k < 200 },
	"bus":   func(k int16) bool { return k == 3 || k >= 200 && k < 300 || k >= 700 && k < 800 },
}

var reWithout = regexp.MustCompile(`^[a-z0-9_]{1,80}(,[a-z0-9_]{1,80})*$`)

var reClock = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// planWishOf reads it from the query. departureDate/departureTime (or date/time) say when
// to leave, arrivalDate/arrivalTime by when to be there.
func planWishOf(q *xreq) (planWish, error) {
	w := planWish{speed: qv(q, "walkingSpeed"), maxWalk: qv(q, "maxWalkingDistance"), preference: or(qv(q, "preference"), "fastest")}
	w.date, w.clock = or(qv(q, "departureDate"), qv(q, "date")), or(qv(q, "departureTime"), qv(q, "time"))
	if date, clock := qv(q, "arrivalDate"), qv(q, "arrivalTime"); truthy(date) || truthy(clock) {
		if truthy(w.date) || truthy(w.clock) || !truthy(clock) {
			return w, errors.New("Paràmetres del trajecte no vàlids.")
		}
		w.date, w.clock, w.arrive = date, clock, true
	}
	var err error
	if w.at, err = requestedInstant(w.date, w.clock, float64(nowMs())); err != nil {
		return w, err
	}
	if raw := qv(q, "without"); truthy(raw) {
		text, ok := raw.(string)
		if !ok || len(text) > 1000 || !reWithout.MatchString(text) {
			return w, errors.New("Paràmetres del trajecte no vàlids.")
		}
		w.without = strings.Split(text, ",")
	}
	if id, _ := qv(q, "trip").(string); id != "" {
		at, _ := qv(q, "tripAt").(string)
		if len(id) > 1000 || !reClock.MatchString(at) {
			return w, errors.New("Paràmetres del trajecte no vàlids.")
		}
		w.trip, w.tripClock = id, jsNumber(at[:2])*60+jsNumber(at[3:])
	}
	switch v := qv(q, "stepFree"); {
	case v == "1":
		w.stepFree = true
	case truthy(v) && v != "0":
		return w, errors.New("Paràmetres del trajecte no vàlids.")
	}
	return w, nil
}

// cityBuses is whether Mataró's own planner has a say: it only knows its buses, and
// when to leave, and nothing of steps.
func (w *planWish) cityBuses() bool {
	return !w.arrive && !w.stepFree && !slices.Contains(w.without, "bus") && !slices.Contains(w.without, mataroAgency.ID)
}

// say writes in the answer by when one wants to arrive, and whether nobody does.
func (w *planWish) say(plan *Obj, tooLate bool) {
	if w.arrive {
		plan.Set("arriveBy", isoString(int64(w.at)))
	}
	if tooLate {
		plan.Set("tooLate", true)
	}
}

// args are what the worker's search needs.
func (w *planWish) args() *Obj {
	end := func(typed, v any, explicit bool) *Obj {
		e := O("typed", jsString(or(typed, "")), "explicitPoint", explicit)
		if o, ok := v.(*Obj); ok {
			e.Set("name", jsString(or(o.Get("name"), "")))
			if lat, lon := jsNumber(o.Get("lat")), jsNumber(o.Get("lon")); isFinite(lat) && isFinite(lon) {
				e.Set("lat", lat)
				e.Set("lon", lon)
				e.Set("hasPoint", true)
			}
		} else {
			e.Set("name", jsString(or(v, "")))
		}
		return e
	}
	args := O("from", end(w.typedFrom, w.from, w.explicitFrom), "to", end(w.typedTo, w.to, w.explicitTo),
		"departUnix", math.Floor(w.at/1000),
		"walkingSpeed", parseFloatJS(or(w.speed, "80")), "maxWalkingDistance", parseFloatJS(or(w.maxWalk, "2000")),
		"preference", jsString(or(w.preference, "fastest")))
	if w.arrive {
		args.Set("arriveBy", true)
	}
	if len(w.without) > 0 {
		args.Set("without", strings.Join(w.without, ","))
	}
	if w.trip != "" {
		args.Set("trip", w.trip)
		args.Set("tripClock", w.tripClock)
	}
	if w.stepFree {
		args.Set("stepFree", true)
	}
	if !w.cityBuses() {
		args.Set("wholeSearch", true) // for trips inside Mataró too
		for _, k := range []struct {
			key        string
			typed, end any
		}{{"from", w.typedFrom, w.from}, {"to", w.typedTo, w.to}} {
			_, asPoint := k.typed.(*Obj)
			if _, found := k.end.(*Obj); found && !asPoint {
				args.ObjAt(k.key).Set("orHere", true)
			}
		}
	}
	return args
}

// without is what a search leaves out: whole operators, and lines by the kind of
// transport they are.
type without struct {
	ops   []bool
	lines [][]bool // of each operator; nil when all can be taken
}

func withoutOf(net *journeyNet, list string) *without {
	if list == "" {
		return nil
	}
	names := strings.Split(list, ",")
	w := &without{ops: make([]bool, len(net.ops)), lines: make([][]bool, len(net.ops))}
	for i, n := range net.ops {
		w.ops[i] = slices.Contains(names, n.agency)
		companies := linesOfCompanies(n.agency, names)
		for k := range n.routes {
			if companies[n.routes[k].line] {
				if w.lines[i] == nil {
					w.lines[i] = make([]bool, len(n.routes))
				}
				w.lines[i][k] = true
			}
			for _, name := range names {
				if is := planKinds[name]; is != nil && is(n.routes[k].kind) {
					if w.lines[i] == nil {
						w.lines[i] = make([]bool, len(n.routes))
					}
					w.lines[i][k] = true
				}
			}
		}
	}
	return w
}

var reNotSlug = regexp.MustCompile(`[^a-z0-9]+`)

// companySlug is how a company is named in a query: "Empresa Plana" is empresa_plana.
func companySlug(name string) string {
	return strings.Trim(reNotSlug.ReplaceAllString(foldAccents(name), "_"), "_")
}

// linesOfCompanies are the lines that these companies run of a file many share.
func linesOfCompanies(agency string, names []string) map[string]bool {
	if agency != gencatBusAgencyID && agency != atmUrbanAgencyID {
		return nil
	}
	v, ok := rtCatalog.Load(agency)
	if !ok {
		return nil
	}
	info, out := operatorInfo{ID: agency}, map[string]bool{}
	for _, r := range v.(*rtCatalogOp).Lines {
		if _, seen := out[r.Code]; !seen { // the first one is the line's, as in lineCompanyByCode
			out[r.Code] = slices.Contains(names, companySlug(lineCompanyOr(info, r, "")))
		}
	}
	return out
}

// line is whether it leaves out a line.
func (w *without) line(op uint8, route int32) bool {
	return w != nil && w.lines[op] != nil && w.lines[op][route]
}
