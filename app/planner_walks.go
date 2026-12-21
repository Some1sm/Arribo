package main

import "math"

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
		var fromCoord, toCoord any = nil, nil
		if validNonZeroLatLon(pc.Num("lat"), pc.Num("lon")) && first.coordsValid() {
			fromCoord, toCoord = latLonOf(pc), gsLatLon(first)
		}
		return O("from", fromCoord, "to", toCoord, "fromName", fromName, "toName", first.name,
			"distanceMeters", o.obj.Get("distanceMeters"),
			"walkingMinutes", or(o.obj.Get("walkingMinutes"), math.Max(1, jsRound(dm/80)))), nil
	}
	if rq := o.obj.ObjAt("requestedStop"); rq != nil && o.id != rq.Str("id") {
		rqLat, rqLon := rq.Num("lat"), rq.Num("lon")
		hasCoords := validNonZeroLatLon(rqLat, rqLon) && first.coordsValid()
		var dist float64
		if dmv, isNum := o.obj.Get("distanceMeters").(float64); isNum && isFinite(dmv) {
			dist = dmv
		} else if hasCoords {
			dist = jsRound(distM(rqLat, rqLon, first.lat, first.lon))
		}
		var fromCoord, toCoord any = nil, nil
		if hasCoords {
			fromCoord, toCoord = latLonOf(rq), gsLatLon(first)
		}
		return O("from", fromCoord, "to", toCoord, "fromStop", rq, "toStop", first.obj,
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
		var fromCoord, toCoord any = nil, nil
		if last.coordsValid() && validNonZeroLatLon(pc.Num("lat"), pc.Num("lon")) {
			fromCoord, toCoord = gsLatLon(last), latLonOf(pc)
		}
		return O("from", fromCoord, "to", toCoord, "fromName", last.name, "toName", toName,
			"distanceMeters", d.obj.Get("distanceMeters"),
			"walkingMinutes", or(d.obj.Get("walkingMinutes"), math.Max(1, jsRound(dm/80)))), nil
	}
	if rq := d.obj.ObjAt("requestedStop"); rq != nil && d.id != rq.Str("id") {
		rqLat, rqLon := rq.Num("lat"), rq.Num("lon")
		hasCoords := last.coordsValid() && validNonZeroLatLon(rqLat, rqLon)
		var dist float64
		if dmv, isNum := d.obj.Get("distanceMeters").(float64); isNum && isFinite(dmv) {
			dist = dmv
		} else if hasCoords {
			dist = jsRound(distM(last.lat, last.lon, rqLat, rqLon))
		}
		var fromCoord, toCoord any = nil, nil
		if hasCoords {
			fromCoord, toCoord = gsLatLon(last), latLonOf(rq)
		}
		return O("from", fromCoord, "to", toCoord, "fromStop", last.obj, "toStop", rq,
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
