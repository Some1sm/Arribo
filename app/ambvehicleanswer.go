package main

// The answer for one of AMB's live buses: what stays of it between two
// snapshots, and how it is written.

import (
	"strconv"
	"strings"
	"time"
)

const (
	ambKVDirection        = 13
	ambKVDirectionID      = 14
	ambKVDestination      = 15
	ambKVBearing          = 20
	ambKVPredictionAgeSec = 29
	ambKVAgeSec           = 30
	ambKVDelayMins        = 31
	ambKVDelayMinutes     = 32
	ambKVDelayStatus      = 33
	ambKVDelayBadgeText   = 34
)

// The values kept for each bus, in ambPrecomputedVeh.vals.
const (
	ambValID = iota
	ambValAgencyID
	ambValAgency
	ambValVehicle
	ambValLabel
	ambValLineID
	ambValLineCode
	ambValLineRef
	ambValLineName
	ambValColor
	ambValTextColor
	ambValDirection
	ambValDestination
	ambValLat
	ambValLon
	ambValBearing
	ambValAttribution
	ambValCount
)

// ambPrecomputedVeh holds snapshot-invariant catalog metadata and bearing for
// one non-skipped live AMB vehicle so repeated /api/moventis calls on the same
// snapshot only apply bbox filtering, freshness cutoff, ageSec, and live GTFS-RT
// delay/stop enrichment.
type ambPrecomputedVeh struct {
	lat        float64
	lon        float64
	obsAt      time.Time
	rawVehID   string
	agencyID   string
	code       string
	dest       string
	bearingVal float64
	dir        int // GTFS direction, -1 unknown
	inCatalog  bool
	attr       string
	op         *rtCatalogOp
	vals       [ambValCount]any // the values of its answer that are not the same for every bus
}

func precomputeAmbCatalogVeh(v ambVeh, snapAt time.Time, info operatorInfo, op *rtCatalogOp, route rtRoute, inCatalog bool) ambPrecomputedVeh {
	obsAt := v.ObservedAt
	if obsAt.IsZero() {
		obsAt = snapAt
	}

	agencyID := info.ID
	agencyName := lineCompany(info, route)
	if agencyID == "" {
		agencyID = ambAgencyID
		agencyName = ambOperator.Name
	}
	routeKey := strings.TrimSpace(v.Line)
	dispCode := routeKey
	lineName := ""
	color := "#007a5a"
	textColor := "#ffffff"
	if inCatalog {
		if route.Code != "" {
			routeKey = route.Code
			dispCode = route.displayCode()
		}
		lineName = route.Name
		if route.Color != "" {
			color = route.Color
		}
		if route.TextColor != "" {
			textColor = route.TextColor
		}
	}

	dirStr := ambDirToGTFS(v.Dir)
	dest := ""
	var dirVal any
	bearingVal := 0.0
	if op != nil && op.Profiles != nil {
		if prof := op.Profiles[routeKey]; prof != nil {
			var sel *rtLineDirection
			for i := range prof.Directions {
				d := &prof.Directions[i]
				if dirStr != "" && strconv.Itoa(d.DirectionID) == dirStr {
					sel = d
					break
				}
			}
			if sel == nil && len(prof.Directions) > 0 {
				sel = &prof.Directions[0]
			}
			// Which way it goes is seen from its movement (nextstop.go), not from
			// the feed: until then only a line with one way has a destination.
			if len(prof.Directions) == 1 {
				dest, dirVal = sel.Headsign, strconv.Itoa(sel.DirectionID)
			}
			if sel != nil {
				bearingVal = ambBearingNearProfile(sel, v.Lat, v.Lon, v.Bearing, v.HasBearing)
			}
		}
	}

	vehID := v.VehID
	if vehID == "" {
		vehID = fmtCoordKey(v.Lat, v.Lon)
	}
	var lineRef any
	if inCatalog {
		lineRef = agencyID + ":" + routeKey
	}
	attr := trainAttribution[agencyID]
	if attr == "" {
		attr = ambAttribution
	}

	roundLat := jsRound(v.Lat*1e6) / 1e6
	roundLon := jsRound(v.Lon*1e6) / 1e6
	rec := ambPrecomputedVeh{
		lat:        v.Lat,
		lon:        v.Lon,
		obsAt:      obsAt,
		rawVehID:   v.VehID,
		agencyID:   agencyID,
		code:       routeKey,
		dest:       dest,
		bearingVal: bearingVal,
		dir:        v.Dir - 1, // 1 and 2, as ambDirToGTFS reads them
		inCatalog:  inCatalog,
		attr:       attr + " · " + ambGpsAttribution,
		op:         op,
		vals: [ambValCount]any{
			ambValID:          "AMB_BUS_" + agencyID + "_" + routeKey + "_" + vehID,
			ambValAgencyID:    agencyID,
			ambValAgency:      agencyName,
			ambValVehicle:     vehID,
			ambValLabel:       dispCode + "-" + vehID,
			ambValLineID:      agencyID + ":" + routeKey,
			ambValLineCode:    dispCode,
			ambValLineRef:     lineRef,
			ambValLineName:    strOrNil(lineName),
			ambValColor:       color,
			ambValTextColor:   textColor,
			ambValDirection:   dirVal,
			ambValDestination: strOrNil(dest),
			ambValLat:         roundLat,
			ambValLon:         roundLon,
			ambValBearing:     jsRound(bearingVal),
			ambValAttribution: attr,
		},
	}
	return rec
}

// answer is the bus's JSON as it was when the snapshot came, its keys in the
// order of the answer (the ambKV positions), with room for no more.
func (rec *ambPrecomputedVeh) answer() []objKV {
	v := &rec.vals
	return []objKV{
		{k: "id", v: v[ambValID]},
		{k: "agencyId", v: v[ambValAgencyID]},
		{k: "agency", v: v[ambValAgency]},
		{k: "mode", v: "bus"},
		{k: "vehicleId", v: v[ambValVehicle]},
		{k: "vehicleRef", v: v[ambValVehicle]},
		{k: "label", v: v[ambValLabel]},
		{k: "lineId", v: v[ambValLineID]},
		{k: "lineCode", v: v[ambValLineCode]},
		{k: "lineRef", v: v[ambValLineRef]},
		{k: "lineName", v: v[ambValLineName]},
		{k: "color", v: v[ambValColor]},
		{k: "textColor", v: v[ambValTextColor]},
		{k: "direction", v: v[ambValDirection]},
		{k: "directionId", v: v[ambValDirection]},
		{k: "destination", v: v[ambValDestination]},
		{k: "lat", v: v[ambValLat]},
		{k: "lon", v: v[ambValLon]},
		{k: "latitude", v: v[ambValLat]},
		{k: "longitude", v: v[ambValLon]},
		{k: "bearing", v: v[ambValBearing]},
		{k: "stopName", v: nil},
		{k: "toStop", v: nil},
		{k: "currentStatus", v: "IN_TRANSIT_TO"},
		{k: "isEstimated", v: false},
		{k: "isRealTime", v: true},
		{k: "isTheoretical", v: false},
		{k: "isGhostVehicle", v: false},
		{k: "positionSource", v: "operator_gps"},
		{k: "predictionAgeSec", v: 0.0},
		{k: "ageSec", v: 0.0},
		{k: "delayMins", v: nil},
		{k: "delayMinutes", v: nil},
		{k: "delayStatus", v: "unknown"},
		{k: "delayBadgeText", v: nil},
		{k: "stale", v: false},
		{k: "attribution", v: v[ambValAttribution]},
	}
}

func (rec *ambPrecomputedVeh) toJSON(now time.Time, liveTrips map[string]ambVehTripLive) *Obj {
	age := now.Sub(rec.obsAt)
	if age < 0 {
		age = 0
	}
	if age > ambVehMaxAge {
		return nil
	}
	ageSec := jsRound(age.Seconds())
	kvs := rec.answer()
	kvs[ambKVPredictionAgeSec].v = ageSec
	kvs[ambKVAgeSec].v = ageSec
	if rec.agencyID == ambAgencyID && rec.rawVehID != "" && len(liveTrips) > 0 {
		if live, ok := liveTrips[rec.rawVehID]; ok {
			if live.hasDelay {
				kvs[ambKVDelayMins].v = live.delayMins
				kvs[ambKVDelayMinutes].v = live.delayMins
				st, bd := busDelayLabel(live.delayMins)
				kvs[ambKVDelayStatus].v = st
				kvs[ambKVDelayBadgeText].v = bd
			}
		}
	}
	ahead := busSpeedsLive.Load().aheadOf(rec.agencyID, rec.code, rec.rawVehID, now)
	if ahead != nil && ahead.dir >= 0 {
		dir := strconv.Itoa(ahead.dir)
		kvs[ambKVBearing].v = jsRound(ahead.bearing)
		kvs[ambKVDirection].v, kvs[ambKVDirectionID].v = dir, dir
		kvs[ambKVDestination].v = strOrNil(ahead.headsign)
	}
	o := &Obj{kvs: kvs}
	ahead.tell(o)
	gpsTripsLive.Load().bus(rec.agencyID, rec.code, rec.rawVehID, now).tell(o)
	return o
}
