package main

// Live train positions for the GTFS-RT operators (Rodalies, FGC): GUI
// scalability phase 2, bit 2 of docs/catalonia-review/REPORT.md.
//
// GET /api/trains[?agency=<id>][&line=<code>] answers from the pollers'
// latest snapshots, which the server reads through rtLivePollers: no World
// lock is needed for the data, no SQLite and no upstream request is made.
// Every position is one the operator's feed reported; nothing is
// extrapolated or synthesised, and each train says how old its position
// is, where its delay comes from, and when the delay was dropped as
// impossible.

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// trainStaleSec is how old a reported position may be before the train is
// marked stale (not real time). Renfe's feed is polled every 30 s and its
// header runs about 30-40 s behind, so three minutes means the operator has
// stopped updating the train.
const trainStaleSec = 180

// trainStaleSecByAgency overrides it per operator, since freshness depends
// on how each one publishes. FGC writes a new positions file only about
// every 2 minutes, and each file is already 1.5-2 minutes old when it
// appears (measured 2026-11-21: ages 122-222 s at the source, about 209 s
// as served): with 180 s every FGC train was hidden for much of each
// cycle. Its trains carry their age (ageSec), so a 5-minute bound shows
// them without passing them off as fresher than they are.
var trainStaleSecByAgency = map[string]float64{"fgc": 300}

// trainStaleAfter is the stale bound for an operator's trains.
func trainStaleAfter(agencyID string) float64 {
	if v, ok := trainStaleSecByAgency[agencyID]; ok {
		return v
	}
	return trainStaleSec
}

// rtTimestampFresh reports whether an upstream unix-second timestamp is
// positive and within trainStaleAfter(agencyID) of now.
func rtTimestampFresh(agencyID string, tsUnix int64, now time.Time) bool {
	if tsUnix <= 0 {
		return false
	}
	age := math.Max(0, float64(now.Unix()-tsUnix))
	return age <= trainStaleAfter(agencyID)
}

// tmbServerTimestampFresh reports whether a TMB iTransit millisecond server
// timestamp is positive and within maxAge of now.
func tmbServerTimestampFresh(serverMs int64, maxAge time.Duration, now time.Time) bool {
	if serverMs <= 0 || maxAge <= 0 {
		return false
	}
	age := now.Sub(time.UnixMilli(serverMs))
	if age < 0 {
		age = 0
	}
	return age <= maxAge
}

// rtVehicleObservedAt returns a vehicle's observation timestamp (unix seconds)
// and its source ("vehicle" or "feed"), or (0, nil) when neither is available.
// Long-distance vehicles ("ld") never inherit the commuter feed's FeedTimestamp.
func rtVehicleObservedAt(s *rtSnapshot, v *rtVehicle) (int64, any) {
	if v == nil {
		return 0, nil
	}
	switch {
	case v.ObservedAt > 0:
		return v.ObservedAt, "vehicle"
	case v.Feed == "ld":
		if v.FeedTS > 0 {
			return int64(v.FeedTS), "feed" // the LD feed's own header time
		}
		return 0, nil
	case s != nil && s.FeedTimestamp > 0:
		return int64(s.FeedTimestamp), "feed"
	}
	return 0, nil
}

// rtVehicleAgeAndStale evaluates a vehicle's observation age against
// trainStaleAfter(agencyID). Missing timestamps are always treated as stale.
func rtVehicleAgeAndStale(agencyID string, s *rtSnapshot, v *rtVehicle, now time.Time) (observed int64, timeSource any, ageSec float64, stale bool) {
	observed, timeSource = rtVehicleObservedAt(s, v)
	if observed <= 0 {
		return 0, nil, 0, true
	}
	age := math.Max(0, float64(now.Unix()-observed))
	return observed, timeSource, age, age > trainStaleAfter(agencyID)
}

// rtVehicleFresh reports whether v has a known observation timestamp within
// trainStaleAfter(agencyID) of now.
func rtVehicleFresh(agencyID string, s *rtSnapshot, v *rtVehicle, now time.Time) bool {
	_, _, _, stale := rtVehicleAgeAndStale(agencyID, s, v, now)
	return !stale
}

// rtTripFeedFresh reports whether a GTFS-RT trip_updates feed carries a
// positive upstream header timestamp within trainStaleAfter(agencyID) of now,
// and (when present) was also fetched within that bound. Missing header
// timestamps fail closed as stale.
func rtTripFeedFresh(agencyID string, fetchedAt time.Time, feedTS uint64, now time.Time) bool {
	if !rtTimestampFresh(agencyID, int64(feedTS), now) {
		return false
	}
	if !fetchedAt.IsZero() && now.Sub(fetchedAt).Seconds() > trainStaleAfter(agencyID) {
		return false
	}
	return true
}

// rtTripsFresh reports whether snap's trip_updates feed is fresh at now.
func rtTripsFresh(agencyID string, s *rtSnapshot, now time.Time) bool {
	if s == nil {
		return false
	}
	return rtTripFeedFresh(agencyID, s.TripsFetchedAt, s.TripFeedTimestamp, now)
}

// rtLDTripsFresh reports whether snap's LD trip_updates feed is fresh at now.
func rtLDTripsFresh(agencyID string, s *rtSnapshot, now time.Time) bool {
	if s == nil {
		return false
	}
	return rtTripFeedFresh(agencyID, s.LDTripsFetchedAt, s.LDTripFeedTimestamp, now)
}

// rtVehicleTripsFresh checks the appropriate trip_updates feed freshness for v.
func rtVehicleTripsFresh(agencyID string, s *rtSnapshot, v *rtVehicle, now time.Time) bool {
	if s == nil || v == nil {
		return false
	}
	if v.Feed == "ld" {
		return rtLDTripsFresh(agencyID, s, now)
	}
	return rtTripsFresh(agencyID, s, now)
}

func (p *rtPoller) clearTripsLocked() {
	p.trip, p.trips, p.computed, p.computedTrips, p.canceled = nil, 0, 0, nil, nil
	p.tripVehicles, p.tripStops, p.synthVehicles = nil, nil, nil
}

// trainAttribution is the credit each operator's licence (CC BY 4.0)
// requires wherever its data is shown.
var trainAttribution = map[string]string{
	"renfe_rodalies":      "Origen de los datos: Renfe Operadora",
	"fgc":                 "Ferrocarrils de la Generalitat de Catalunya",
	ambAgencyID:           ambAttribution,
	tramTbxAgencyID:       tramAttribution,
	tramTbsAgencyID:       tramAttribution,
	tmbAgencyID:           tmbAttributionBase,
	sagalesAgencyID:       sagalesAttribution,
	gironaAgencyID:        gironaAttribution,
	movSarfaAgencyID:      movSarfaAttribution,
	movCostaAgencyID:      movCostaAttribution,
	movLleidaAgencyID:     lleidaAttribution,
	movTccAgencyID:        movTccAttribution,
	movSarbusAgencyID:     movSarbusAttribution,
	movVallesAgencyID:     movVallesAttribution,
	emtTarragonaAgencyID:  emtTarragonaAttribution,
	reusAgencyID:          reusAttribution,
	tusSabadellAgencyID:   "TUS Sabadell · Dades GTFS ATM/T-mobilitat (NAP 2059)",
	tmesaTerrassaAgencyID: "TMESA Terrassa · Dades GTFS (NAP 1175)",
	rubibusAgencyID:       "Rubíbus · Dades GTFS ATM/T-mobilitat (NAP 2059)",
	atmUrbanAgencyID:      "Urbans de Catalunya · Dades GTFS ATM/T-mobilitat (NAP 2059)",
	gencatBusAgencyID:     gencatBusAttribution,
}

// trainFeed is one operator's snapshot as the response builder sees it.
type trainFeed struct {
	info operatorInfo
	snap *rtSnapshot // nil before the first poll
}

// liveTrainFeeds is the running pollers' snapshots, in reportOperators
// order (nil when the pollers are off).
func liveTrainFeeds() []trainFeed {
	pp := rtLivePollers.Load()
	if pp == nil {
		return nil
	}
	var feeds []trainFeed
	for _, info := range append(append([]operatorInfo(nil), reportOperators...), tramTbxOperator, tramTbsOperator) {
		for _, p := range *pp {
			if p.src.AgencyID == info.ID {
				feeds = append(feeds, trainFeed{info: info, snap: p.snap.Load()})
			}
		}
	}
	if mf, ok := tmbMetroTrainFeed(time.Now()); ok {
		feeds = append(feeds, mf)
	}
	return feeds
}

// trainsResponse builds the /api/trains body. agency and line filter the
// trains (line matches the code case-insensitively); operators are always
// listed with their feed state so the client can say why a list is empty.
// trainBox is the optional ?bbox= filter: only trains inside it are listed.
type trainBox struct{ minLat, minLon, maxLat, maxLon float64 }

func (b *trainBox) has(lat, lon float64) bool {
	return b == nil || (lat >= b.minLat && lat <= b.maxLat && lon >= b.minLon && lon <= b.maxLon)
}

// parseTrainBox reads "minLat,minLon,maxLat,maxLon"; anything else (wrong
// count, not finite, min above max, outside the globe) means no filter.
func parseTrainBox(s string) *trainBox {
	parts := strings.Split(s, ",")
	if len(parts) != 4 {
		return nil
	}
	var v [4]float64
	for i, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil
		}
		v[i] = f
	}
	b := &trainBox{v[0], v[1], v[2], v[3]}
	if b.minLat > b.maxLat || b.minLon > b.maxLon || b.minLat < -90 || b.maxLat > 90 || b.minLon < -180 || b.maxLon > 180 {
		return nil
	}
	return b
}

func trainOperatorMeta(f trainFeed, now time.Time) *Obj {
	prov := operatorProvenanceFor(f.info)
	op := O(
		"id", f.info.ID, "name", f.info.Name, "mode", f.info.Mode,
		"attribution", trainAttribution[f.info.ID],
		"positionMode", prov.Positions,
		"vehicles", 0.0, "livePositions", 0.0, "estimatedPositions", 0.0,
		"fetchedAt", nil, "fetchAgeSec", nil, "feedTimestamp", nil,
		"vehiclesError", nil, "tripUpdatesError", nil, "staleAfterSec", trainStaleAfter(f.info.ID),
	)
	if s := f.snap; s != nil {
		total := float64(len(s.Vehicles))
		fresh := 0
		for i := range s.Vehicles {
			if rtVehicleFresh(f.info.ID, s, &s.Vehicles[i], now) {
				fresh++
			}
		}
		op.Set("vehicles", total)
		if prov.RailPositionsEstimated {
			op.Set("estimatedPositions", float64(fresh))
		} else {
			op.Set("livePositions", float64(fresh))
		}
		op.Set("fetchedAt", float64(s.FetchedAt.UnixMilli()))
		op.Set("fetchAgeSec", math.Max(0, math.Round(now.Sub(s.FetchedAt).Seconds())))
		if s.FeedTimestamp > 0 {
			op.Set("feedTimestamp", float64(s.FeedTimestamp)*1000)
		}
		op.Set("vehiclesError", strOrNil(s.VehiclesErr))
		op.Set("tripUpdatesError", strOrNil(s.TripsErr))
	}
	return op
}

// trainOperatorsSummary returns rail operator metadata without materializing
// per-vehicle trainJSON objects.
func trainOperatorsSummary(feeds []trainFeed, now time.Time, agency string) []any {
	ops := make([]any, 0, len(feeds))
	for _, f := range feeds {
		if agency != "" && f.info.ID != agency {
			continue
		}
		ops = append(ops, trainOperatorMeta(f, now))
	}
	return ops
}

func trainsResponse(feeds []trainFeed, now time.Time, agency, line string, box *trainBox) *Obj {
	nowMs := float64(now.UnixMilli())
	ops := make([]any, 0, len(feeds))
	trains := []any{}
	for _, f := range feeds {
		if agency != "" && f.info.ID != agency {
			continue
		}
		ops = append(ops, trainOperatorMeta(f, now))
		if s := f.snap; s != nil {
			for i := range s.Vehicles {
				v := &s.Vehicles[i]
				if line != "" && !strings.EqualFold(v.LineCode, line) {
					continue
				}
				if !box.has(v.Lat, v.Lon) {
					continue
				}
				trains = append(trains, trainJSON(f.info, s, v, now))
			}
		}
	}
	return O(
		"success", true,
		"enabled", feeds != nil,
		"timestamp", nowMs,
		"staleAfterSec", float64(trainStaleSec),
		"count", float64(len(trains)),
		"bbox", boxJSON(box),
		"operators", ops,
		"trains", trains,
	)
}

// trainJSON is one train. The position time is the vehicle's own timestamp,
// else the feed header's (positionTimeSource says which); with neither the
// age is unknown and the train is not called real time.
func trainJSON(info operatorInfo, s *rtSnapshot, v *rtVehicle, now time.Time) *Obj {
	observed, timeSource, age, stale := rtVehicleAgeAndStale(info.ID, s, v, now)
	observedAt, ageSec := any(nil), any(nil)
	if observed > 0 {
		observedAt, ageSec = float64(observed)*1000, age
	}

	delaySec, delayMins, delaySource := any(nil), any(nil), any(nil)
	discarded := false
	if v.HasDelayFromTripUpdate && v.DelaySec != nil && rtVehicleTripsFresh(info.ID, s, v, now) {
		d := int(*v.DelaySec)
		if d < railMinDelaySec || d > railMaxDelaySec {
			discarded = true
		} else {
			delaySec, delayMins = float64(d), math.Round(float64(d)/60)
			if v.DelayComputed {
				delaySource = "timetable"
			} else {
				delaySource = "feed"
			}
		}
	}

	label, platform := labelPlatform(v.Label)
	platformSource := ""
	if platform == "" && s != nil && s.RenfeMap != nil {
		if p := renfeMapPlatformFor(s.RenfeMap, v.TripID, v.Label, v.StopID, v.CurrentStatus, now); p != "" {
			platform = p
			platformSource = renfeMapSourceTag
		}
	}
	id := v.VehicleID
	if id == "" {
		id = v.TripID
	}
	if id == "" {
		id = label
	}
	prov := operatorProvenanceFor(info)
	o := O(
		"id", info.ID+":"+id,
		"agencyId", info.ID,
		"mode", info.Mode,
		"vehicleId", strOrNil(v.VehicleID),
		"label", strOrNil(label),
		// Renfe announces the platform at the next station in the label of a
		// train approaching it ("R2S-25547-PLATF.(11)"): it is the platform
		// at stopId, nothing further ahead.
		"platform", strOrNil(platform),
		"tripId", strOrNil(v.TripID),
		"routeId", strOrNil(v.RouteID),
		"lineCode", strOrNil(v.LineCode),
		"lat", v.Lat,
		"lon", v.Lon,
		"latitude", v.Lat,
		"longitude", v.Lon,
		"stopId", strOrNil(v.StopID),
		"stopName", strOrNil(v.StopName),
		"currentStatus", strOrNil(v.CurrentStatus),
		"observedAt", observedAt,
		"positionTimeSource", timeSource,
		"ageSec", ageSec,
		"stale", stale,
		"isRealTime", !stale && !prov.RailPositionsEstimated,
		"isEstimated", prov.RailPositionsEstimated,
		"isTheoretical", false,
		"positionSource", prov.RailPositionSource,
		"delaySec", delaySec,
		"delayMins", delayMins,
		"delaySource", delaySource,
		"delayDiscarded", discarded,
	)
	if platformSource != "" {
		o.Set("platformSource", platformSource)
	}
	if v.Feed == "ld" {
		// Additive, only on trains read from Renfe's long-distance feed: the
		// line comes from matching the train number to the Rodalies timetable.
		o.Set("feedVariant", "ld")
	}
	if s != nil && s.Units != nil {
		// Additive, FGC only: series and occupancy from Geotren (fgcgeotren.go).
		if u := fgcUnitJSON(s.Units, v.VehicleID, now); u != nil {
			o.Set("unit", u)
		}
	}
	if info.ID == "renfe_rodalies" && s != nil && s.RenfeMap != nil {
		// Additive: concrete regional unit(s) from Renfe's unofficial flotaLD.json
		// (plan step 3.2) and wheelchair accessibility from flota.json/flotaLD.json
		// (plan step 3.4).
		if u := renfeMapUnitJSON(s.RenfeMap, v.TripID, v.Label, now); u != nil {
			o.Set("unit", u)
		}
		if acc := renfeMapAccessible(s.RenfeMap, v.TripID, v.Label, now); acc != nil {
			o.Set("wheelchairAccessible", *acc)
			o.Set("wheelchairSource", renfeMapSourceTag)
		}
	}
	if info.ID == "renfe_rodalies" && v.LineCode != "" {
		// Additive: the series usually seen on the line (renfefleet.go), never
		// this train's own unit, which no public source gives for R1-R8.
		if series := renfeUsualSeries(v.LineCode); len(series) > 0 {
			list := make([]any, len(series))
			for i, s := range series {
				list[i] = s
			}
			o.Set("usualSeries", list)
		}
	}
	return o
}

// hTrains serves /api/trains. Not cached server-side (the snapshot is
// already in memory and changes every poll); /api/* responses carry
// Cache-Control: no-store and the service worker never caches them.
func (s *Server) hTrains(q *xreq, res *xres) error {
	param := func(k string) string {
		v := qv(q, k)
		if isUndef(v) {
			return ""
		}
		str := jsTrim(jsString(v))
		if len(str) > 32 {
			return "\x00" // matches nothing
		}
		return str
	}
	bbox := ""
	if v := qv(q, "bbox"); !isUndef(v) {
		if s := jsString(v); len(s) <= 120 {
			bbox = s
		}
	}
	res.json(trainsResponse(liveTrainFeeds(), time.Now(), param("agency"), param("line"), parseTrainBox(bbox)))
	return nil
}

// boxJSON echoes the applied ?bbox= (nil when none or invalid).
func boxJSON(b *trainBox) any {
	if b == nil {
		return nil
	}
	return []any{b.minLat, b.minLon, b.maxLat, b.maxLon}
}

var rePlatformLabel = regexp.MustCompile(`^(.*?)-PLATF\.\(([^)]+)\)$`)

// labelPlatform splits Renfe's "R2S-25547-PLATF.(11)" into the label
// ("R2S-25547") and the platform ("11"); other labels are returned as they
// are, with no platform.
func labelPlatform(label string) (string, string) {
	if m := rePlatformLabel.FindStringSubmatch(strings.TrimSpace(label)); m != nil {
		return m[1], strings.TrimSpace(m[2])
	}
	return label, ""
}

// rtStopPlacement is a vehicle's resolved direction, next stop, status, and
// coordinates on a line profile.
type rtStopPlacement struct {
	DirectionID int
	Stop        rtLineStop
	Lat, Lon    float64
	Status      string
}

// placeVehicleOnProfile locates a vehicle's next stop in prof and computes its
// coordinates and status ("STOPPED_AT" or "IN_TRANSIT_TO"). When wantDir >= 0,
// directions matching wantDir are searched first before falling back to other
// directions; when wantDir < 0, all directions are scanned in a single pass.
// When etaSec <= 15 or the matched stop is the first stop in its direction,
// the vehicle is placed at the stop with status "STOPPED_AT"; otherwise its
// coordinates are linearly interpolated from the previous stop using
// 1.0 - etaSec/nominalRunSec clamped to [0.05, 0.95].
func placeVehicleOnProfile(prof *rtLineProfile, wantDir int, match func(rtLineStop) bool, etaSec, nominalRunSec float64) (rtStopPlacement, bool) {
	if prof == nil || match == nil {
		return rtStopPlacement{}, false
	}
	var dirObj *rtLineDirection
	stopIdx := -1
	findStop := func(matchDir func(int) bool) {
		for i := range prof.Directions {
			d := &prof.Directions[i]
			if !matchDir(d.DirectionID) {
				continue
			}
			for j, st := range d.Stops {
				if match(st) {
					dirObj = d
					stopIdx = j
					return
				}
			}
		}
	}
	if wantDir >= 0 {
		findStop(func(id int) bool { return id == wantDir })
		if stopIdx < 0 {
			findStop(func(id int) bool { return id != wantDir })
		}
	} else {
		findStop(func(int) bool { return true })
	}
	if dirObj == nil || stopIdx < 0 {
		return rtStopPlacement{}, false
	}
	nextSt := dirObj.Stops[stopIdx]
	lat, lon := nextSt.Lat, nextSt.Lon
	status := "STOPPED_AT"
	if etaSec > 15 && stopIdx > 0 && nominalRunSec > 0 {
		prevSt := dirObj.Stops[stopIdx-1]
		frac := 1.0 - etaSec/nominalRunSec
		if frac < 0.05 {
			frac = 0.05
		}
		if frac > 0.95 {
			frac = 0.95
		}
		lat = prevSt.Lat + (nextSt.Lat-prevSt.Lat)*frac
		lon = prevSt.Lon + (nextSt.Lon-prevSt.Lon)*frac
		status = "IN_TRANSIT_TO"
	}
	return rtStopPlacement{
		DirectionID: dirObj.DirectionID,
		Stop:        nextSt,
		Lat:         lat,
		Lon:         lon,
		Status:      status,
	}, true
}
