package main

// /api/analytics/operators/line?agency=<id>&line=<code>&hours=24|168: one
// Rodalies or FGC line's punctuality per station and per hour, for the
// Dades drill-down (GUI scalability phase 4). The figures come from the
// worker (op getOperatorLineReport); the stations are put in line order
// here from the line's timetable profile, which the server already holds.

import (
	"regexp"
	"sort"
	"strings"
	"time"
)

var reRailLineCode = regexp.MustCompile(`^[\p{L}0-9][\p{L}0-9 _.-]{0,15}$`)

// ownLineCodes gives the lines of an operator back the way it writes them: the
// delays keep "E9" and "ABR-URBÀ" for its e9 and ABR-Urbà.
func ownLineCodes(agencyID string) func(string) string {
	own := map[string]string{}
	if v, ok := rtCatalog.Load(agencyID); ok {
		for _, l := range v.(*rtCatalogOp).Lines {
			own[l.Code] = l.Code
			if up := strings.ToUpper(l.Code); own[up] == "" {
				own[up] = l.Code
			}
		}
	}
	return func(code string) string {
		for _, c := range [2]string{own[code], own[strings.ToUpper(code)]} {
			if c != "" {
				return c
			}
		}
		return code
	}
}

// orderStationsAlongLine sorts the report's stations by their position on
// the line's first direction (then the second); stations the profile does
// not list (short workings, renamed stations) follow, worst first.
func orderStationsAlongLine(stations []any, prof *rtLineProfile) {
	pos := map[string]int{}
	if prof != nil {
		n := 0
		for _, d := range prof.Directions {
			for _, s := range d.Stops {
				key := strings.ToLower(tidyName(s.Name))
				if _, seen := pos[key]; !seen {
					pos[key] = n
					n++
				}
			}
		}
	}
	rank := func(o *Obj) (int, float64) {
		if p, ok := pos[strings.ToLower(tidyName(jsString(o.Get("station"))))]; ok {
			return p, 0
		}
		return len(pos), -jsNumber(o.Get("avgDelay"))
	}
	sort.SliceStable(stations, func(i, j int) bool {
		oi, oj := stations[i].(*Obj), stations[j].(*Obj)
		pi, di := rank(oi)
		pj, dj := rank(oj)
		if pi != pj {
			return pi < pj
		}
		if di != dj {
			return di < dj
		}
		return jsString(oi.Get("station")) < jsString(oj.Get("station"))
	})
	for _, s := range stations {
		o := s.(*Obj)
		_, onLine := pos[strings.ToLower(tidyName(jsString(o.Get("station"))))]
		o.Set("onProfile", onLine)
	}
}

type resolvedOperatorQuery struct {
	agency   string
	line     string
	info     *operatorInfo
	liveOnly bool
}

func resolveOperatorQuery(q *xreq, res *xres, requireLine bool) (resolvedOperatorQuery, bool) {
	agency := jsTrim(jsString(or(qv(q, "agency"), "")))
	line := jsTrim(jsString(or(qv(q, "line"), "")))
	var info *operatorInfo
	liveOnly := false
	for i := range reportOperators {
		if reportOperators[i].ID == agency {
			info = &reportOperators[i]
		}
	}
	if info == nil {
		if op, ok := isLiveDelayOperator(agency); ok {
			info = &op
			liveOnly = true
		}
	}
	invalidLine := (requireLine && !reRailLineCode.MatchString(line)) || (!requireLine && line != "" && !reRailLineCode.MatchString(line))
	if info == nil || invalidLine {
		res.status = 400
		res.json(O("success", false, "error", "Unknown operator or line"))
		return resolvedOperatorQuery{}, false
	}
	return resolvedOperatorQuery{
		agency:   agency,
		line:     ownLineCodes(agency)(line),
		info:     info,
		liveOnly: liveOnly,
	}, true
}

func validateOperatorCatalogLine(res *xres, agency, line string) (known bool, prof *rtLineProfile, ok bool) {
	if line == "" {
		return true, nil, true
	}
	v, loaded := rtCatalog.Load(agency)
	if !loaded {
		return false, nil, true
	}
	c := v.(*rtCatalogOp)
	for _, r := range c.Lines {
		if r.Code == line {
			known = true
			break
		}
	}
	if !known {
		res.status = 404
		res.json(O("success", false, "error", "Unknown line"))
		return false, nil, false
	}
	if c.Profiles != nil {
		prof = c.Profiles[line]
	}
	return true, prof, true
}

func (s *Server) hOperatorLine(q *xreq, res *xres) error {
	op, ok := resolveOperatorQuery(q, res, true)
	if !ok {
		return nil
	}
	// With the operator's catalog loaded, only its lines are answered (and
	// cached): the cache must not grow with whatever codes a client sends.
	// Without it (polling off) the stored history can still be read, uncached.
	known, prof, ok := validateOperatorCatalogLine(res, op.agency, op.line)
	if !ok {
		return nil
	}
	hours := clampHours(qv(q, "hours"), 24, 168)
	key := "line:" + op.agency + ":" + op.line + ":" + numToString(hours)
	now := float64(nowMs())
	if data, ok := cacheGetFresh(s.operatorCache, key, now); known && ok {
		res.h.Set("X-Cache", "HIT")
		res.json(spreadAny(O("success", true), data))
		return nil
	}
	var data any
	var err error
	if op.liveOnly {
		data = liveDelaysLive.lineReport(op.agency, op.line, hours, time.UnixMilli(nowMs()))
	} else {
		data, err = s.singleflightQuery(reqContext(q), "opline:"+key, "getOperatorLineReport", O("agencyId", op.agency, "line", op.line, "hours", hours), 15000)
	}
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false))
		return nil
	}
	if stations, ok := field(data, "stations").([]any); ok {
		orderStationsAlongLine(stations, prof)
	}
	if o, ok := data.(*Obj); ok {
		o.Set("name", op.info.Name)
		o.Set("shortName", op.info.ShortName)
		order := "worst_first"
		if prof != nil {
			order = "line"
		}
		o.Set("stationOrder", order)
	}
	if known {
		s.storeOperatorCache(key, data, now)
	}
	res.h.Set("X-Cache", "MISS")
	res.json(spreadAny(O("success", true), data))
	return nil
}

// hOperatorHistory serves /api/analytics/operators/history?agency=<id>
// [&line=<code>][&days=30]: punctuality per day from the train history kept
// beyond the raw retention (railhistory.go). days is 7, 30, 90 or 365 (anything else is 30).
// Cached 60 s per operator, line and days, for known lines only.
func (s *Server) hOperatorHistory(q *xreq, res *xres) error {
	op, ok := resolveOperatorQuery(q, res, false)
	if !ok {
		return nil
	}
	if op.liveOnly {
		res.json(O(
			"success", true, "agencyId", op.agency, "line", strOrNil(op.line),
			"name", op.info.Name, "shortName", op.info.ShortName,
			"onTimeMaxMins", op.info.OnTimeMaxMins, "days", []any{},
		))
		return nil
	}
	known, _, ok := validateOperatorCatalogLine(res, op.agency, op.line)
	if !ok {
		return nil
	}
	days := 30.0
	switch v := parseIntOr(qv(q, "days"), 30); v {
	case 7, 30, 90, 365:
		days = v
	}
	key := "history:" + op.agency + ":" + op.line + ":" + numToString(days)
	now := float64(nowMs())
	if data, ok := cacheGetFresh(s.operatorCache, key, now); known && ok {
		res.h.Set("X-Cache", "HIT")
		res.json(spreadAny(O("success", true), data))
		return nil
	}
	data, err := s.singleflightQuery(reqContext(q), "ophist:"+key, "getRailHistory", O("agencyId", op.agency, "line", op.line, "days", days), 15000)
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false))
		return nil
	}
	if o, ok := data.(*Obj); ok {
		o.Set("name", op.info.Name)
		o.Set("shortName", op.info.ShortName)
	}
	if known {
		s.storeOperatorCache(key, data, now)
	}
	res.h.Set("X-Cache", "MISS")
	res.json(spreadAny(O("success", true), data))
	return nil
}
