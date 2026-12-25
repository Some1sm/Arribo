package main

// One bus of a followed source, measured or estimated, as the website reads it.

import (
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

type feedBus struct {
	agencyID, agencyName  string
	id, number            string // our id; the number painted on it, when known
	line, tripID, dest    string
	dir                   int // -1 unknown
	lat, lon, bearing     float64
	hasBrg                bool
	next                  *rtLineStop
	etaSec                float64
	delayMins             any
	at                    time.Time // when the position was received or the prediction made
	seen                  time.Time // when the bus was last in an answer, for a source without times (HIFE)
	estimated, unofficial bool
	source, attribution   string
	color                 string // of a line without one
}

const feedBusStaleSec = 180

func (b *feedBus) toJSON(op *rtCatalogOp, now time.Time) *Obj {
	route := rtRoute{Code: b.line}
	var dir, dest any
	if b.dir >= 0 {
		dir = strconv.Itoa(b.dir)
	}
	if op != nil {
		for i := range op.Lines {
			if op.Lines[i].Code == b.line {
				route = op.Lines[i]
				break
			}
		}
		if prof := op.Profiles[b.line]; prof != nil && b.dest == "" {
			for i := range prof.Directions {
				if prof.Directions[i].DirectionID == b.dir {
					dest = strOrNil(prof.Directions[i].Headsign)
				}
			}
		}
	}
	if b.dest != "" {
		dest = b.dest
	}
	color, ink := route.Color, route.TextColor
	if color == "" {
		color = b.color
	}
	if ink == "" {
		ink = "#FFFFFF"
	}
	brg, eta := any(nil), any(nil)
	if b.hasBrg {
		brg = jsRound(b.bearing)
	}
	var stopID, stopName any
	if b.next != nil {
		stopID, stopName, eta = strOrNil(b.next.ID), strOrNil(b.next.Name), jsRound(b.etaSec)
	}
	ref := b.agencyID + ":" + b.line
	lat, lon := jsRound(b.lat*1e6)/1e6, jsRound(b.lon*1e6)/1e6
	age := math.Round(math.Max(0, now.Sub(b.at).Seconds()))
	status, badge := "unknown", any(nil)
	if b.delayMins != nil {
		status, badge = busDelayLabel(jsNumber(b.delayMins))
	}
	o := O(
		"id", b.agencyID+":"+b.id,
		"agencyId", b.agencyID,
		"agency", b.agencyName,
		"mode", "bus",
		"vehicleId", b.id,
		"vehicleRef", strOrNil(b.number),
		"tripId", strOrNil(b.tripID),
		"label", route.displayCode(),
		"lineId", ref,
		"lineCode", route.displayCode(),
		"lineRef", ref,
		"lineName", strOrNil(route.Name),
		"color", color,
		"textColor", ink,
		"direction", dir,
		"directionId", dir,
		"destination", dest,
		"lat", lat, "lon", lon,
		"latitude", lat, "longitude", lon,
		"bearing", brg,
		"stopId", stopID,
		"stopName", stopName,
		"toStop", stopName,
		"nextStopEtaSec", eta,
		"currentStatus", "IN_TRANSIT_TO",
		"isEstimated", b.estimated,
		"isRealTime", !b.estimated,
		"isTheoretical", false,
		"isGhostVehicle", false,
		"unofficial", b.unofficial,
		"positionSource", b.source,
	)
	if !b.estimated && b.next == nil {
		busSpeedsLive.Load().aheadOf(b.agencyID, b.line, b.id, now).tell(o)
	}
	if !b.estimated {
		o.Set("observedAt", float64(b.at.UnixMilli()))
		o.Set("ageSec", age)
	}
	o.Set("predictionAgeSec", age)
	o.Set("delayMins", b.delayMins)
	o.Set("delayMinutes", b.delayMins)
	o.Set("delayStatus", status)
	o.Set("delayBadgeText", badge)
	if !b.estimated && b.delayMins == nil {
		gpsTripsLive.Load().bus(b.agencyID, b.line, b.id, now).tell(o)
	}
	o.Set("stale", !b.estimated && age > feedBusStaleSec)
	o.Set("attribution", b.attribution)
	return o
}

// feedBusesJSON writes those inside box (nil: all).
func feedBusesJSON(buses []feedBus, op *rtCatalogOp, box *trainBox, now time.Time) []any {
	out := make([]any, 0, len(buses))
	for i := range buses {
		if box.has(buses[i].lat, buses[i].lon) {
			out = append(out, buses[i].toJSON(op, now))
		}
	}
	return out
}

func onDirection(dir int, asked string) bool {
	return asked == "both" || asked == "" || asked == strconv.Itoa(dir)
}

// inferBusDirection resolves a GPS bus's direction when the upstream feed does
// not send one: first from tracked movement (nextstop.go), then from a single
// profile direction or heading against the line's drawn path, else -1.
func inferBusDirection(op *rtCatalogOp, agencyID, line, vehicleID string, lat, lon, bearing float64, hasBrg bool, now time.Time) int {
	if a := busSpeedsLive.Load().aheadOf(agencyID, line, vehicleID, now); a != nil && a.dir >= 0 {
		return a.dir
	}
	if op == nil || op.Profiles[line] == nil {
		return -1
	}
	ways := op.Profiles[line].Directions
	if len(ways) == 1 {
		return ways[0].DirectionID
	}
	if !hasBrg {
		return -1
	}
	best, bestOff := -1, 90.0
	for i := range ways {
		if off := movAngleDiff(bearing, ambBearingNearProfile(&ways[i], lat, lon, bearing, true)); off < bestOff {
			best, bestOff = ways[i].DirectionID, off
		}
	}
	return best
}

func catalogOp(agencyID string) *rtCatalogOp {
	if v, ok := rtCatalog.Load(agencyID); ok {
		return v.(*rtCatalogOp)
	}
	return nil
}

func profileDirection(op *rtCatalogOp, line string, dir int) *rtLineDirection {
	if op == nil || op.Profiles[line] == nil {
		return nil
	}
	ways := op.Profiles[line].Directions
	for i := range ways {
		if ways[i].DirectionID == dir {
			return &ways[i]
		}
	}
	return nil
}

// someLinesLive names the live sources that reach only some lines of an
// operator whose timetable covers the rest ("" when there are none).
func someLinesLive(agencyID string) string {
	var from []string
	switch agencyID {
	case gencatBusAgencyID:
		if os.Getenv("ARRIBO_AMB_VEHICLES") == "1" && os.Getenv("AMB_API_KEY") != "" {
			from = append(from, ambGpsAttribution)
		}
		if monbusGPSEnabled() {
			from = append(from, monbusGPSAttribution)
		}
		if monbusEnabled() {
			from = append(from, monbusAttribution)
		}
		if tgoEnabled() {
			from = append(from, tgoConfig.attribution)
		}
		if masatsEnabled() {
			from = append(from, masatsConfig.attribution)
		}
		if autocorbEnabled() {
			from = append(from, autocorbConfig.attribution)
		}
		if montferriEnabled() {
			from = append(from, montferriConfig.attribution)
		}
		if solerEnabled() {
			from = append(from, solerAttribution)
		}
		if alsaEnabled() {
			from = append(from, alsaAttribution)
		}
		if gironaEnabled() {
			from = append(from, gironaAttribution)
		}
	case teisaAgencyID:
		if teisaLiveEnabled() {
			from = append(from, teisaLiveAttribution)
		}
		if gironaEnabled() {
			from = append(from, gironaAttribution)
		}
	case atmUrbanAgencyID:
		if hifeEnabled() {
			from = append(from, hifeAttribution)
		}
		if lioEnabled() {
			from = append(from, lioAttribution)
		}
		if figueresEnabled() {
			from = append(from, figueresAttribution)
		}
		if monbusGPSEnabled() {
			from = append(from, monbusGPSAttribution)
		}
		if monbusEnabled() {
			from = append(from, monbusAttribution)
		}
		if montferriEnabled() {
			from = append(from, montferriConfig.attribution)
		}
		if valdaranEnabled() {
			from = append(from, valdaranAttribution)
		}
		if solerEnabled() {
			from = append(from, solerAttribution)
		}
		if alsaEnabled() {
			from = append(from, alsaAttribution)
		}
		if os.Getenv("ARRIBO_AMB_VEHICLES") == "1" && os.Getenv("AMB_API_KEY") != "" {
			from = append(from, ambGpsAttribution)
		}
	}
	return strings.Join(from, " · ")
}
