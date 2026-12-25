package main

// liO Occitanie cross-border buses (LIO-395, LIO-566, LIO-569): real GPS from
// Région Occitanie's open GTFS-RT vehicle_positions feed published on
// data.gouv.fr (ODbL 1.0, no authentication). Static timetables are in
// cataloniaurban.go (atm_urban).
//
// Opt-in with ARRIBO_LIO=1 (requires ARRIBO_CATALONIA_URBAN=1 and
// ARRIBO_GTFSRT=1).

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	lioHost        = "lio.2cloud.app"
	lioVehiclesURL = "https://" + lioHost + "/api/gtfsrt/2.0/vehiclepositions/LIO65-6765-2617-7480/bin"
	lioAttribution = "liO Occitanie · GTFS-RT (ODbL 1.0)"
	lioSourceName  = "lio_gtfsrt"
	lioPollEvery   = 30 * time.Second
	lioBusMaxAge   = 3 * time.Minute
	lioColor       = "#d4002a"
)

// lioRouteCodes maps GTFS-RT route_id values to our atm_urban line codes.
var lioRouteCodes = map[string]string{
	"395": "LIO-395",
	"566": "LIO-566",
	"569": "LIO-569",
}

func lioEnabled() bool {
	return os.Getenv("ARRIBO_LIO") == "1" &&
		os.Getenv("ARRIBO_CATALONIA_URBAN") == "1" &&
		os.Getenv("ARRIBO_GTFSRT") == "1"
}

type lioBus struct {
	id, number string
	line, trip string
	dir        int
	lat, lon   float64
	bearing    float64
	hasBrg     bool
	at         time.Time
}

type lioFleet struct {
	at    time.Time
	buses []lioBus
}

type lioClient struct {
	url   string
	http  *http.Client
	fleet atomic.Pointer[lioFleet]
	fails pollFailures
	said  sameAnswers
}

var (
	lioLive   atomic.Pointer[lioClient]
	lioSource = webSource{"lio:" + lioHost, upstreamBackoffConfig{Base: 30 * time.Second, Min: 15 * time.Second, Max: 10 * time.Minute}, 8 << 20}
)

func newLioClient(feedURL string, client *http.Client) *lioClient {
	return &lioClient{
		url:  feedURL,
		http: client,
		said: sameAnswers{need: 2, age: samePlaceAge},
	}
}

func parseLioVehicles(body []byte, now time.Time) ([]lioBus, error) {
	msg, err := decodeGtfsRealtime(body)
	if err != nil {
		return nil, err
	}
	feedAt := now
	if msg.Header.Timestamp > 0 {
		t := time.Unix(int64(msg.Header.Timestamp), 0)
		if clockAhead(t, now) {
			return nil, errClockAhead
		}
		feedAt = t
	}
	var out []lioBus
	var points []LatLon
	for i := range msg.Entities {
		vp := msg.Entities[i].Vehicle
		if vp == nil || vp.Trip == nil || vp.Position == nil {
			continue
		}
		line := lioRouteCodes[strings.TrimSpace(vp.Trip.RouteID)]
		if line == "" {
			continue
		}
		lat, lon := float64(vp.Position.Latitude), float64(vp.Position.Longitude)
		if noPosition(lat, lon) || lat < 41.5 || lat > 44.5 || lon < -0.5 || lon > 3.5 {
			continue
		}
		at := feedAt
		if vp.hasTimestamp && vp.Timestamp > 0 {
			at = time.Unix(int64(vp.Timestamp), 0)
			if clockAhead(at, now) {
				continue
			}
		}
		if now.Sub(at) > lioBusMaxAge {
			continue
		}
		id, num := "", ""
		if vp.Vehicle != nil {
			id = strings.TrimSpace(vp.Vehicle.ID)
			num = strings.TrimSpace(vp.Vehicle.Label)
			if num == "" {
				num = strings.TrimSpace(vp.Vehicle.LicensePlate)
			}
		}
		if id == "" {
			id = strings.TrimSpace(msg.Entities[i].ID)
		}
		if id == "" {
			id = strings.TrimSpace(vp.Trip.TripID)
		}
		if id == "" {
			continue
		}
		dir := -1
		if vp.Trip.hasDirectionID {
			dir = int(vp.Trip.DirectionID)
		}
		b := lioBus{
			id:     "LIO_" + id,
			number: num,
			line:   line,
			trip:   strings.TrimSpace(vp.Trip.TripID),
			dir:    dir,
			lat:    lat,
			lon:    lon,
			at:     at,
		}
		if vp.Position.hasBearing {
			b.bearing, b.hasBrg = float64(vp.Position.Bearing), true
		}
		out = append(out, b)
		points = append(points, LatLon{lat, lon})
	}
	if allAtOnePoint(points, now) {
		return nil, errOnePlace
	}
	return out, nil
}

func (c *lioClient) poll(ctx context.Context, now time.Time) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/x-protobuf, application/octet-stream")
	body, err := lioSource.ask(c.http, req)
	if err != nil {
		return err
	}
	buses, err := parseLioVehicles(body, now)
	if err != nil {
		return err
	}
	said := ""
	if len(buses) > 0 {
		said = fmt.Sprint(buses)
	}
	if c.said.repeats("lio", said, now) {
		return errSameAnswer
	}
	c.fleet.Store(&lioFleet{at: now, buses: buses})
	return nil
}

func (c *lioClient) step(ctx context.Context, now time.Time) time.Duration {
	rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	err := c.poll(rctx, now)
	c.fails.note(ctx, "[liO]", err)
	sourcesHealth.note(ctx, srcLio, err, now)
	if err != nil {
		return min(lioPollEvery<<min(int(c.fails), 5), 10*time.Minute)
	}
	if f := c.fleet.Load(); f != nil && len(f.buses) > 0 {
		fixes := make([]busFix, 0, len(f.buses))
		for _, b := range f.buses {
			fixes = append(fixes, busFix{
				agencyID: atmUrbanAgencyID, line: b.line, vehicle: b.id,
				lat: b.lat, lon: b.lon, at: b.at.Unix(), dir: b.dir,
			})
		}
		followBuses(ctx, fixes)
	}
	return lioPollEvery
}

func (c *lioClient) live(line, direction string, now time.Time) []feedBus {
	if c == nil {
		return nil
	}
	f := c.fleet.Load()
	if f == nil || now.Sub(f.at) > lioBusMaxAge {
		return nil
	}
	op := catalogOp(atmUrbanAgencyID)
	var out []feedBus
	for _, b := range f.buses {
		if (line != "" && b.line != line) || now.Sub(b.at) > lioBusMaxAge || !onDirection(b.dir, direction) {
			continue
		}
		fb := feedBus{
			agencyID: atmUrbanAgencyID, agencyName: "liO Occitanie",
			id: b.id, number: b.number, line: b.line, tripID: b.trip, dir: b.dir,
			lat: b.lat, lon: b.lon, bearing: b.bearing, hasBrg: b.hasBrg,
			at: b.at, seen: f.at, unofficial: false,
			source: lioSourceName, attribution: lioAttribution, color: lioColor,
		}
		if way := profileDirection(op, b.line, b.dir); way != nil {
			fb.bearing, fb.hasBrg = ambBearingNearProfile(way, b.lat, b.lon, b.bearing, b.hasBrg), true
		}
		out = append(out, fb)
	}
	return out
}

func lioLineBuses(op *rtCatalogOp, agencyID, code, direction string, now time.Time) ([]any, bool) {
	c := lioLive.Load()
	if c == nil || agencyID != atmUrbanAgencyID || !strings.HasPrefix(code, "LIO-") {
		return nil, false
	}
	return feedBusesJSON(c.live(code, direction, now), op, nil, now), true
}

func lioAllVehicles(now time.Time, box *trainBox) []any {
	c := lioLive.Load()
	if c == nil {
		return nil
	}
	return feedBusesJSON(c.live("", "both", now), catalogOp(atmUrbanAgencyID), box, now)
}

func lioVehicleCounts(now time.Time) feedVehicleCounts {
	c := lioLive.Load()
	if c == nil {
		return feedVehicleCounts{}
	}
	n := len(c.live("", "both", now))
	return feedVehicleCounts{Total: n, LiveGps: n}
}

func startLioPoller() (stop func()) {
	if !lioEnabled() {
		return func() {}
	}
	c := newLioClient(lioVehiclesURL, nodeRequestClient(lioHost, srcDataDir(), 15*time.Second))
	lioLive.Store(c)
	log.Printf("[liO] following cross-border GTFS-RT GPS (%s lines, ARRIBO_LIO=1)", strconv.Itoa(len(lioRouteCodes)))
	return runPoller("liO", 20*time.Second, func(ctx context.Context) time.Duration { return c.step(ctx, time.Now()) },
		func() { lioLive.CompareAndSwap(c, nil) })
}
