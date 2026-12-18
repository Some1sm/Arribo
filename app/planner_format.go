package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// planOptions are the options server.js passes to planJourney.
type planOptions struct {
	ctx                          context.Context
	originName, destName         any
	preference                   any
	walkingSpeed, maxWalkingDist any
	departureTime, departureDate any
	avisos                       any
}

var errTrim = errors.New("trim is not a function")

// trimStrict is v.trim(), which throws on anything but a string.
func trimStrict(v any) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", errTrim
	}
	return jsTrim(s), nil
}

func latLonOf(o *Obj) []float64       { return []float64{o.Num("lat"), o.Num("lon")} }
func gsLatLon(s *graphStop) []float64 { return []float64{s.lat, s.lon} }

// walkTo builds walkToFirstStop for candidate o boarding at first.
func walkTo(o *stopCand, first *graphStop, opt planOptions, origin any) (any, error) {
	if truthy(o.obj.Get("pointCoord")) && truthy(o.obj.Get("distanceMeters")) {
		rawV := or(or(or(o.obj.Get("pointName"), opt.originName), objectName(origin)), "")
		raw, err := trimStrict(rawV)
		if err != nil {
			return nil, err
		}
		fromName := "l'origen"
		if raw != "" && !reAllDigitsPl.MatchString(raw) {
			fromName = raw
		}
		pc := o.obj.ObjAt("pointCoord")
		dm := o.obj.Num("distanceMeters")
		return O("from", latLonOf(pc), "to", gsLatLon(first), "fromName", fromName, "toName", first.name,
			"distanceMeters", o.obj.Get("distanceMeters"),
			"walkingMinutes", or(o.obj.Get("walkingMinutes"), math.Max(1, jsRound(dm/80)))), nil
	}
	if rq := o.obj.ObjAt("requestedStop"); rq != nil && o.id != rq.Str("id") {
		var dist float64
		if dmv, isNum := o.obj.Get("distanceMeters").(float64); isNum && isFinite(dmv) {
			dist = dmv
		} else {
			dist = jsRound(distM(rq.Num("lat"), rq.Num("lon"), first.lat, first.lon))
		}
		return O("from", latLonOf(rq), "to", gsLatLon(first), "fromStop", rq, "toStop", first.obj,
			"fromName", rq.Get("name"), "toName", first.name, "distanceMeters", dist, "walkingMinutes", walkMinutesFor(dist)), nil
	}
	return nil, nil
}

func walkFrom(d *stopCand, last *graphStop, opt planOptions, destination any) (any, error) {
	if truthy(d.obj.Get("pointCoord")) && truthy(d.obj.Get("distanceMeters")) {
		rawV := or(or(or(d.obj.Get("pointName"), opt.destName), objectName(destination)), "")
		raw, err := trimStrict(rawV)
		if err != nil {
			return nil, err
		}
		toName := "la destinació"
		if raw != "" && !reAllDigitsPl.MatchString(raw) {
			toName = raw
		}
		pc := d.obj.ObjAt("pointCoord")
		dm := d.obj.Num("distanceMeters")
		return O("from", gsLatLon(last), "to", latLonOf(pc), "fromName", last.name, "toName", toName,
			"distanceMeters", d.obj.Get("distanceMeters"),
			"walkingMinutes", or(d.obj.Get("walkingMinutes"), math.Max(1, jsRound(dm/80)))), nil
	}
	if rq := d.obj.ObjAt("requestedStop"); rq != nil && d.id != rq.Str("id") {
		var dist float64
		if dmv, isNum := d.obj.Get("distanceMeters").(float64); isNum && isFinite(dmv) {
			dist = dmv
		} else {
			dist = jsRound(distM(last.lat, last.lon, rq.Num("lat"), rq.Num("lon")))
		}
		return O("from", gsLatLon(last), "to", latLonOf(rq), "fromStop", last.obj, "toStop", rq,
			"fromName", last.name, "toName", rq.Get("name"), "distanceMeters", dist, "walkingMinutes", walkMinutesFor(dist)), nil
	}
	return nil, nil
}

// objectName is (typeof x === 'object' ? x.name : ”).
func objectName(x any) any {
	switch v := x.(type) {
	case *Obj:
		return v.Get("name")
	case []any:
		return Undefined
	case nil:
		return Undefined // typeof null is 'object'; null.name throws, but origin is never null here
	}
	return ""
}

func walkMins(w any) float64 {
	if o, ok := w.(*Obj); ok {
		if v := o.Get("walkingMinutes"); truthy(v) {
			return jsNumber(v)
		}
	}
	return 0
}

func stopObjs(s []*graphStop) []any {
	out := make([]any, len(s))
	for i, x := range s {
		out[i] = x.obj
	}
	return out
}

func (r *TransitRouter) makeLeg(route *graphRoute, stops []*graphStop, ride float64) *Obj {
	first, last := stops[0], stops[len(stops)-1]
	dest := route.destName
	if dest == "" {
		dest = last.name
		if dest == "" {
			dest = "Destinació"
		}
	}
	n := float64(len(stops) - 1)
	return O(
		"lineId", route.lineID, "lineCode", route.lineCode, "lineColor", route.color, "color", route.color,
		"direction", route.direction, "destination", dest,
		"fromStop", first.obj, "toStop", last.obj, "intermediateStops", stopObjs(stops),
		"polyline", nil,
		"stopsCount", n, "stopCount", n,
		"durationMinutes", ride, "durationMins", ride, "travelTimeMins", ride,
	)
}

func objField(o *Obj, k string) *Obj {
	v, _ := o.Get(k).(*Obj)
	return v
}

func durationSecondsOf(o *Obj) float64 {
	if o == nil {
		return 0
	}
	v := o.Get("durationSeconds")
	if truthy(v) {
		return jsNumber(v)
	}
	return 0
}

// finiteOffset is offsets[id] as Number.isFinite sees it.
func finiteOffset(m *Obj, id string) (float64, bool) {
	if m == nil {
		return 0, false
	}
	v, ok := m.Get(id).(float64)
	return v, ok && isFinite(v)
}

func approximateWalk(from, to []float64, speed float64) (*walkResult, error) {
	if !validLatLon(from) || !validLatLon(to) || !isFinite(speed) || speed <= 0 {
		return nil, errInvalidWalk
	}
	distance := distM(from[0], from[1], to[0], to[1])
	return &walkResult{
		distanceMeters:  jsRound(distance),
		durationSeconds: math.Ceil(distance / speed * 60),
		polyline:        []any{latLonArr(from), latLonArr(to)},
		source:          "approximate",
		approximate:     true,
	}, nil
}

func applyWalkResult(wo *Obj, res *walkResult) float64 {
	under := res.distanceMeters < 30
	wm, ds := 0.0, 0.0
	if !under {
		wm = math.Ceil(res.durationSeconds / 60)
		ds = res.durationSeconds
	}
	wo.Spread(res.toObj())
	wo.Set("durationSeconds", ds)
	wo.Set("walkingMinutes", wm)
	return res.distanceMeters
}

func walkLegKey(from, to []float64) string {
	return fmt.Sprintf("%.5f,%.5f->%.5f,%.5f", from[0], from[1], to[0], to[1])
}

func (r *TransitRouter) enrichItineraryMetrics(itin *Obj, opt planOptions) {
	total := 0.0
	for _, l := range itin.Arr("legs") {
		leg := l.(*Obj)
		if leg.Get("polyline") == nil {
			fromObj := leg.ObjAt("fromStop")
			toObj := leg.ObjAt("toStop")
			if fromObj != nil && toObj != nil {
				fromStop := &graphStop{lat: fromObj.Num("lat"), lon: fromObj.Num("lon")}
				toStop := &graphStop{lat: toObj.Num("lat"), lon: toObj.Num("lon")}
				var raw [][]float64
				if route := r.routesByKey[leg.Str("lineId")+":"+leg.Str("direction")]; route != nil {
					raw = route.coords
				}
				leg.Set("polyline", r.sliceRoutePolyline(raw, fromStop, toStop))
			}
		}
		m := 0.0
		switch pl := leg.Get("polyline").(type) {
		case *routeSlice:
			m = polylineMeters(pl.Len(), pl.At)
		case [][]float64:
			m = polylineMeters(len(pl), func(k int) []float64 { return pl[k] })
		}
		if m < 100 && truthy(leg.Get("stopsCount")) {
			m = leg.Num("stopsCount") * 400
		}
		leg.Set("distanceMeters", jsRound(m))
		total += m
	}
	km := parseFloatJS(toFixed(total/1000, 1))
	grams := jsRound(km * 90)
	kg := parseFloatJS(toFixed(grams/1000, 2))
	formatted := "~" + numToString(grams) + " g"
	if grams >= 1000 {
		formatted = "~" + numToString(kg) + " kg"
	}
	itin.Set("transitDistanceKm", km)
	itin.Set("co2SavedGrams", grams)
	itin.Set("co2SavedKg", kg)
	itin.Set("co2Formatted", formatted)
	itin.Set("co2Label", "🌱 "+formatted+" CO₂ estalviats (aprox.)")
	itin.Set("co2BadgeHtml", "🌱 Estalvi aprox. "+formatted+" CO₂ respecte al cotxe")
	itin.Set("plannedDepartureTime", or(opt.departureTime, nil))
	itin.Set("plannedDepartureDate", or(opt.departureDate, nil))
	itin.Set("fare", itineraryFare(itin))
}

func collectItineraryNotices(legs []any, activeAvisos []any, trk *MataroTracker, cancellationsAt func(string, float64) *Obj) []any {
	notices := newJSMap()
	if len(activeAvisos) > 0 && trk != nil {
		for _, lr := range legs {
			leg := lr.(*Obj)
			b, _ := parseDateJS(leg.Str("boardAt"))
			a, _ := parseDateJS(leg.Str("alightAt"))
			canc := cancellationsAt(leg.Str("lineId"), float64(b+a)/2)
			if canc == nil {
				continue
			}
			items := append(append([]any{}, listOf(canc.Get("cancellations"))...), listOf(canc.Get("provisional"))...)
			for _, ir := range items {
				item, _ := ir.(*Obj)
				if item == nil {
					continue
				}
				nid := item.Get("noticeId")
				key := mapKeyOf(nid)
				if notices.Has(key) {
					continue
				}
				var matched *Obj
				for _, ar := range activeAvisos {
					if a, ok := ar.(*Obj); ok && strictEq(a.Get("id"), nid) {
						matched = a
						break
					}
				}
				var mTitle, mURL any = Undefined, Undefined
				if matched != nil {
					mTitle, mURL = matched.Get("title"), matched.Get("url")
				}
				notices.Set(key, O("id", nid, "title", or(or(item.Get("title"), mTitle), ""),
					"url", or(mURL, "https://mataro.avanzagrupo.com/ca/avisos")))
			}
		}
	}
	noticeList := make([]any, 0, notices.Len())
	for _, k := range notices.Keys() {
		v, _ := notices.Get(k)
		noticeList = append(noticeList, v)
	}
	return noticeList
}

func formatEvaluatedItinerary(
	itin *Obj,
	legs []any,
	noticeList []any,
	start, cursor, walkSeconds, walkMeters, rideSeconds, waitSeconds float64,
	live bool,
	opt planOptions,
) {
	ids := make([]string, len(legs))
	anyHeuristic, anyLive := false, false
	for i, lr := range legs {
		leg := lr.(*Obj)
		ids[i] = leg.Str("lineId") + ":" + leg.Str("direction") + ":" + leg.ObjAt("fromStop").Str("id") + ":" + leg.ObjAt("toStop").Str("id")
		if leg.Str("timingSource") == "heuristic" {
			anyHeuristic = true
		}
		if truthy(leg.Get("isRealTime")) {
			anyLive = true
		}
	}
	source := "timetable"
	if anyHeuristic {
		source = "heuristic"
	} else if anyLive {
		source = "live"
	}
	first := legs[0].(*Obj)
	total := math.Ceil((cursor - start) / 60000)
	itin.Set("id", strings.Join(ids, "|"))
	itin.Set("requestedDepartureAt", isoString(int64(start)))
	itin.Set("arrivalAt", isoString(int64(cursor)))
	itin.Set("notices", noticeList)
	itin.Set("timesBasis", "published_trip")
	itin.Set("totalDurationMinutes", total)
	itin.Set("totalDurationMins", total)
	itin.Set("walkingMinutes", math.Ceil(walkSeconds/60))
	itin.Set("walkingDistanceMeters", walkMeters)
	itin.Set("rideMinutes", rideSeconds/60)
	itin.Set("waitMinutes", math.Ceil(waitSeconds/60))
	itin.Set("departureTime", first.Get("departureTime"))
	itin.Set("nextDepartureMinutes", first.Get("nextDepartureMinutes"))
	itin.Set("nextDepartureMins", first.Get("nextDepartureMinutes"))
	itin.Set("isRealTime", first.Get("isRealTime"))
	itin.Set("isFutureSchedule", !live)
	itin.Set("plannedDepartureTime", or(opt.departureTime, nil))
	itin.Set("plannedDepartureDate", or(opt.departureDate, nil))
	itin.Set("timingSource", source)
}

func itineraryLineSignature(it *Obj) string {
	legs := it.Arr("legs")
	parts := make([]string, len(legs))
	for i, lr := range legs {
		parts[i] = lr.(*Obj).Str("lineId")
	}
	return strings.Join(parts, "->")
}

func shortlistCandidates(sorted []*Obj, limit int) []*Obj {
	if len(sorted) == 0 || limit <= 0 {
		return nil
	}
	shortlist := make([]*Obj, 0, limit)
	sigs := map[string]bool{}
	sawDirect := false
	for _, it := range sorted {
		sig := itineraryLineSignature(it)
		if sigs[sig] {
			continue
		}
		sigs[sig] = true
		if it.Num("transfersCount") <= 0 {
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
			if it.Num("transfersCount") > 0 {
				continue
			}
			sig := itineraryLineSignature(it)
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

func selectFinalItineraries(sorted []*Obj) []*Obj {
	var selected []*Obj
	sigs := map[string]bool{}
	sawTransfer, sawDirect := false, false
	for _, it := range sorted {
		sig := itineraryLineSignature(it)
		if sigs[sig] {
			continue
		}
		if it.Num("transfersCount") > 0 {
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

// safeStopDepartures is the live board, or nil when it fails.
func safeStopDepartures(trk *MataroTracker, stopID, lineID, direction string) (b *Obj) {
	defer func() {
		if r := recover(); r != nil {
			b = nil
		}
	}()
	return trk.getStopDepartures(stopID, lineID, direction, nil)
}

func msUTC(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

// stringIndexOf is list.findIndex(x => String(x) === id).
func stringIndexOf(list []any, id string) int {
	for i, x := range list {
		if jsString(x) == id {
			return i
		}
	}
	return -1
}

// includesStrict is list.includes(s) for a string s.
func includesStrict(list []any, s string) bool {
	for _, x := range list {
		if v, ok := x.(string); ok && v == s {
			return true
		}
	}
	return false
}

// mapKeyOf keys a Map by a primitive's identity (1 and "1" differ).
func mapKeyOf(v any) string {
	switch x := v.(type) {
	case string:
		return "s:" + x
	case float64:
		return "n:" + numToString(x)
	case nil:
		return "null"
	case undefinedT:
		return "undefined"
	case bool:
		if x {
			return "b:true"
		}
		return "b:false"
	}
	return "o:" + jsString(v)
}

const minRideSec = 180.0

func fallbackRideSec(leg *Obj) float64 {
	return math.Max(minRideSec, jsNumber(or(leg.Get("durationMinutes"), 3.0))*60)
}

func itinKey(itin *Obj) string {
	var parts []string
	for _, l := range itin.Arr("legs") {
		leg := l.(*Obj)
		parts = append(parts, leg.Str("lineId")+":"+leg.Str("direction")+":"+leg.ObjAt("fromStop").Str("id")+":"+leg.ObjAt("toStop").Str("id"))
	}
	return strings.Join(parts, "|")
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

var plannerWalkFields = []string{"walkToFirstStop", "transferWalk", "walkFromLastStop"}

type walkCandidate struct {
	itin             *Obj
	walkMeters       float64
	origLegFallbacks []float64
}

// applyHeuristicWalks runs Stage 1: straight-line heuristic walking estimates
// and maxWalk filtering.
func applyHeuristicWalks(candidates []*Obj, speed, maxWalk float64) ([]walkCandidate, error) {
	filtered := make([]walkCandidate, 0, len(candidates))
	for _, itin := range candidates {
		walkMeters := 0.0
		for _, field := range plannerWalkFields {
			wo := objField(itin, field)
			if wo == nil {
				continue
			}
			from, _ := wo.Get("from").([]float64)
			to, _ := wo.Get("to").([]float64)
			if len(from) < 2 || len(to) < 2 {
				if dm := jsNumber(wo.Get("distanceMeters")); isFinite(dm) && dm > 0 {
					walkMeters += dm
				}
				continue
			}
			res, werr := approximateWalk(from, to, speed)
			if werr != nil {
				return nil, werr
			}
			walkMeters += applyWalkResult(wo, res)
		}
		if walkMeters > maxWalk {
			continue
		}
		legs := itin.Arr("legs")
		origFallbacks := make([]float64, len(legs))
		for i, lr := range legs {
			origFallbacks[i] = fallbackRideSec(lr.(*Obj))
		}
		filtered = append(filtered, walkCandidate{
			itin:             itin,
			walkMeters:       walkMeters,
			origLegFallbacks: origFallbacks,
		})
	}
	return filtered, nil
}

type walkLegReq struct {
	key      string
	from, to []float64
}

func collectWalkRequests(shortlist []*Obj) []walkLegReq {
	var walkReqs []walkLegReq
	seenWalks := map[string]bool{}
	for _, itin := range shortlist {
		for _, field := range plannerWalkFields {
			wo := objField(itin, field)
			if wo == nil {
				continue
			}
			from, _ := wo.Get("from").([]float64)
			to, _ := wo.Get("to").([]float64)
			if len(from) < 2 || len(to) < 2 {
				continue
			}
			key := walkLegKey(from, to)
			if seenWalks[key] {
				continue
			}
			seenWalks[key] = true
			walkReqs = append(walkReqs, walkLegReq{key: key, from: from, to: to})
		}
	}
	return walkReqs
}
