package main

// Urban buses run by HIFE: real GPS from the operator's own public website,
// which draws them on a map for its passengers (hife.es, no login, robots.txt
// allows it). Today that is Calafell; the timetable is in cataloniaurban.go.
//
//   GET /get-buses-location/<line>   [{"latitude":"…","longitude":"…","active":true}]
//
// The answer gives neither a vehicle, a time nor a direction. A bus is followed
// from one answer to the next by distance, under a "GPS_" id of ours that the
// website never shows, and its age counts from when we last received it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	hifeHost        = "www.hife.es"
	hifeAttribution = "HIFE · Posició GPS del seu web (font no oficial)"
	hifeSourceName  = "hife_gps_unofficial"
	hifeRequestGap  = 8 * time.Second // the website asks every 10 s for one line
	hifeIdleGap     = 5 * time.Minute // after a whole round without buses
	hifeBusMaxAge   = 2 * time.Minute
	hifeStillMax    = 45 * time.Minute // unmoved for longer: parked, or a receiver left on
)

// hifeLine is a line of the website and what it is in our catalogue.
type hifeLine struct{ code, agencyID, line string }

var hifeLines = []hifeLine{
	{"0201", atmUrbanAgencyID, "CAL-L1"},
	{"0202", atmUrbanAgencyID, "CAL-L2"},
	{"0204", atmUrbanAgencyID, "CAL-L3"},
}

func hifeEnabled() bool { return os.Getenv("ARRIBO_HIFE") == "1" }

type hifePoint struct{ lat, lon float64 }

func parseHifeBuses(body []byte) ([]hifePoint, error) {
	var rows []struct {
		Lat    string `json:"latitude"`
		Lon    string `json:"longitude"`
		Active bool   `json:"active"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, errors.New("unexpected answer")
	}
	var out []hifePoint
	for _, r := range rows {
		lat, e1 := strconv.ParseFloat(strings.TrimSpace(r.Lat), 64)
		lon, e2 := strconv.ParseFloat(strings.TrimSpace(r.Lon), 64)
		// Southern Catalonia, where HIFE runs: anything else has no fix.
		if r.Active && e1 == nil && e2 == nil && lat > 40.4 && lat < 41.6 && lon > 0 && lon < 2 {
			out = append(out, hifePoint{lat, lon})
		}
	}
	return out, nil
}

type hifeBus struct {
	id              string
	of              hifeLine
	lat, lon        float64
	seenAt, movedAt time.Time
	bearing         float64
	hasBrg          bool
}

type hifeClient struct {
	baseURL string
	http    *http.Client
	fails   pollFailures
	said    sameAnswers

	mu     sync.Mutex
	buses  []*hifeBus
	serial int
}

var (
	hifeLive    atomic.Pointer[hifeClient]
	hifeBackoff = upstreamBackoffConfig{Base: 30 * time.Second, Min: 15 * time.Second, Max: 10 * time.Minute}
)

func (c *hifeClient) ask(ctx context.Context, l hifeLine, now time.Time) error {
	key := "hife:" + hifeHost
	if upstreamGuard.inCooldown(key) {
		return errors.New("waiting after a failure")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/get-buses-location/"+l.code, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Arribo transit observatory)")
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		upstreamGuard.recordResponse(key, resp, hifeBackoff)
		return &httpStatusError{code: resp.StatusCode}
	}
	upstreamGuard.recordSuccess(key)
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	points, err := parseHifeBuses(body)
	if err != nil {
		return err
	}
	said := ""
	if len(points) > 0 {
		said = fmt.Sprint(points)
	}
	if c.said.repeats(l.code, said, now) {
		return errSameAnswer
	}
	c.observe(l, points, now)
	return nil
}

// observe takes a line's answer: each position is the nearest bus of the line
// that could have got there, or a new one.
func (c *hifeClient) observe(l hifeLine, points []hifePoint, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	kept := c.buses[:0]
	for _, b := range c.buses {
		if now.Sub(b.seenAt) <= hifeBusMaxAge {
			kept = append(kept, b)
		}
	}
	clear(c.buses[len(kept):])
	c.buses = kept
	taken := map[*hifeBus]bool{}
	for _, p := range points {
		var bus *hifeBus
		best := 0.0
		for _, b := range c.buses {
			km := haversineKm(b.lat, b.lon, p.lat, p.lon)
			if b.of != l || taken[b] || km > 0.3+now.Sub(b.seenAt).Seconds()*0.0167 { // 60 km/h
				continue
			}
			if bus == nil || km < best {
				bus, best = b, km
			}
		}
		if bus == nil {
			c.serial++
			bus = &hifeBus{id: fmt.Sprintf("GPS_%s_%d", l.line, c.serial), of: l, lat: p.lat, lon: p.lon, movedAt: now}
			c.buses = append(c.buses, bus)
		}
		taken[bus] = true
		if haversineKm(bus.lat, bus.lon, p.lat, p.lon) > 0.015 {
			bus.bearing, bus.hasBrg = bearing(bus.lat, bus.lon, p.lat, p.lon), true
			bus.lat, bus.lon, bus.movedAt = p.lat, p.lon, now
		}
		bus.seenAt = now
	}
}

// direction is the way of the line that runs where the bus is, towards where it
// drives; a line with one way only needs neither.
func (b *hifeBus) direction(op *rtCatalogOp) int {
	if op == nil || op.Profiles[b.of.line] == nil {
		return -1
	}
	ways := op.Profiles[b.of.line].Directions
	if len(ways) == 1 {
		return ways[0].DirectionID
	}
	best, bestOff := -1, 90.0
	for i := range ways {
		if off := movAngleDiff(b.bearing, ambBearingNearProfile(&ways[i], b.lat, b.lon, b.bearing, true)); b.hasBrg && off < bestOff {
			best, bestOff = ways[i].DirectionID, off
		}
	}
	return best
}

func (c *hifeClient) live(agencyID, line, direction string, now time.Time) []feedBus {
	c.mu.Lock()
	defer c.mu.Unlock()
	at := make([]LatLon, 0, len(c.buses))
	for _, b := range c.buses {
		if now.Sub(b.seenAt) <= hifeBusMaxAge && now.Sub(b.movedAt) <= hifeStillMax {
			at = append(at, LatLon{b.lat, b.lon})
		}
	}
	if allAtOnePoint(at, now) {
		return nil
	}
	var out []feedBus
	for _, b := range c.buses {
		if (agencyID != "" && b.of.agencyID != agencyID) || (line != "" && b.of.line != line) ||
			now.Sub(b.seenAt) > hifeBusMaxAge || now.Sub(b.movedAt) > hifeStillMax {
			continue
		}
		op := catalogOp(b.of.agencyID)
		dir := b.direction(op)
		if !onDirection(dir, direction) {
			continue
		}
		f := feedBus{
			agencyID: b.of.agencyID, agencyName: "HIFE", id: b.id, line: b.of.line, dir: dir,
			lat: b.lat, lon: b.lon, bearing: b.bearing, hasBrg: b.hasBrg, at: positionTime(b.seenAt, b.movedAt), seen: b.seenAt, unofficial: true,
			source: hifeSourceName, attribution: hifeAttribution, color: "#007a5a",
		}
		if way := profileDirection(op, b.of.line, dir); way != nil {
			f.bearing, f.hasBrg = ambBearingNearProfile(way, b.lat, b.lon, b.bearing, b.hasBrg), true
		}
		out = append(out, f)
	}
	return out
}

// hifeLineBuses is a line's buses; ok is false for a line HIFE does not follow.
func hifeLineBuses(op *rtCatalogOp, agencyID, code, direction string, now time.Time) (buses []any, ok bool) {
	c := hifeLive.Load()
	if c == nil {
		return nil, false
	}
	for _, l := range hifeLines {
		if l.agencyID == agencyID && l.line == code {
			return feedBusesJSON(c.live(agencyID, code, direction, now), op, nil, now), true
		}
	}
	return nil, false
}

func hifeAllVehicles(now time.Time, box *trainBox) []any {
	c := hifeLive.Load()
	if c == nil {
		return nil
	}
	return feedBusesJSON(c.live("", "", "both", now), catalogOp(atmUrbanAgencyID), box, now)
}

func hifeVehicleCounts(now time.Time) feedVehicleCounts {
	c := hifeLive.Load()
	if c == nil {
		return feedVehicleCounts{}
	}
	n := len(c.live("", "", "both", now))
	return feedVehicleCounts{Total: n, LiveGps: n}
}

func startHifePoller() (stop func()) {
	if !hifeEnabled() || os.Getenv("ARRIBO_CATALONIA_URBAN") != "1" {
		return func() {}
	}
	c := &hifeClient{baseURL: "https://" + hifeHost, http: nodeRequestClient(hifeHost, srcDataDir(), 12*time.Second),
		said: sameAnswers{need: 2, age: samePlaceAge}}
	hifeLive.Store(c)
	log.Printf("[HIFE] following the buses of Calafell (ARRIBO_HIFE=1, font no oficial)")
	i := 0
	return runPoller("HIFE", 15*time.Second, func(ctx context.Context) time.Duration {
		now := time.Now()
		rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		err := c.ask(rctx, hifeLines[i%len(hifeLines)], now)
		c.fails.note(ctx, "[HIFE]", err)
		sourcesHealth.note(ctx, srcHife, err, now)
		i++
		if err != nil {
			return min(hifeRequestGap<<min(int(c.fails), 6), hifeIdleGap)
		}
		if i%len(hifeLines) == 0 {
			live := c.live("", "", "both", now)
			if len(live) == 0 {
				return hifeIdleGap
			}
			fixes := make([]busFix, 0, len(live))
			for _, b := range live {
				fixes = append(fixes, busFix{b.agencyID, b.line, b.id, b.lat, b.lon, b.seen.Unix(), b.dir, 0})
			}
			followBuses(ctx, fixes)
		}
		return hifeRequestGap
	}, func() { hifeLive.CompareAndSwap(c, nil) })
}
