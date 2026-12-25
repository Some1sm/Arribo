package main

// Monbus / La Hispano Igualadina live GPS positions from
// servicesdkr.mybusmanage.com/busPosition. Upgrades Monbus lines from estimated
// stop-prediction positions (monbus.go) to measured GPS whenever available.
//
// Credentials are supplied exclusively through MONBUS_GPS_AUTH ("user:pass")
// (plus optional MONBUS_LINES_URL for exact routeId -> lineCode resolution) and
// never committed. Opt-in with ARRIBO_MONBUS_GPS=1 (requires ARRIBO_GENCAT_BUS=1
// and ARRIBO_GTFSRT=1).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	monbusGPSHost        = "servicesdkr.mybusmanage.com"
	monbusGPSBaseURL     = "https://" + monbusGPSHost
	monbusGPSAttribution = "Monbus · Posició GPS en temps real"
	monbusGPSSourceName  = "monbus_gps"
	monbusGPSPollEvery   = 20 * time.Second
	monbusGPSMaxAge      = 3 * time.Minute
	monbusGPSRoutesAge   = 12 * time.Hour
	monbusGPSMaxSnapKm   = 0.35
	monbusGPSColor       = "#D50055"
)

func monbusGPSAuthPair() (user, pass string, ok bool) {
	return splitBasicAuthEnv("MONBUS_GPS_AUTH")
}

func monbusGPSEnabled() bool {
	_, _, ok := monbusGPSAuthPair()
	return os.Getenv("ARRIBO_MONBUS_GPS") == "1" &&
		os.Getenv("ARRIBO_GENCAT_BUS") == "1" &&
		os.Getenv("ARRIBO_GTFSRT") == "1" && ok
}

type monbusGPSRow struct {
	BusID   int64   `json:"bus_id"`
	Lat     float64 `json:"latitude"`
	Lon     float64 `json:"longitude"`
	Speed   float64 `json:"speed"`
	Time    string  `json:"time"`
	Delay   float64 `json:"delay"`
	Lost    bool    `json:"lost"`
	Start   int64   `json:"expedition_start_time"`
	Station string  `json:"station"`
	RouteID string  `json:"route_id"`
}

type monbusGPSBus struct {
	id, number string
	agencyID   string
	line       string
	dir        int
	lat, lon   float64
	delayMins  any
	start      int32
	at         time.Time
}

type monbusGPSFleet struct {
	at    time.Time
	buses []monbusGPSBus
}

type monbusRouteTarget struct {
	agencyID string
	line     string
}

type monbusGPSClient struct {
	baseURL    string
	linesURL   string
	user, pass string
	http       *http.Client
	fleet      atomic.Pointer[monbusGPSFleet]
	fails      pollFailures
	said       sameAnswers

	mu         sync.Mutex
	routeCodes map[string]string // route_id -> operator line code (e.g. "0530", "e6")
	routesAt   time.Time
	snapped    map[string]monbusRouteTarget
}

var (
	monbusGPSLive   atomic.Pointer[monbusGPSClient]
	monbusGPSSource = webSource{"monbus_gps:" + monbusGPSHost, upstreamBackoffConfig{Base: 30 * time.Second, Min: 15 * time.Second, Max: 10 * time.Minute}, 2 << 20}
)

func newMonbusGPSClient(baseURL, linesURL, user, pass string, client *http.Client) *monbusGPSClient {
	return &monbusGPSClient{
		baseURL:    strings.TrimRight(baseURL, "/"),
		linesURL:   strings.TrimSpace(linesURL),
		user:       user,
		pass:       pass,
		http:       client,
		said:       sameAnswers{need: 2, age: samePlaceAge},
		routeCodes: map[string]string{},
		snapped:    map[string]monbusRouteTarget{},
	}
}

func (c *monbusGPSClient) refreshRouteCodes(ctx context.Context, now time.Time) {
	if c.linesURL == "" {
		return
	}
	c.mu.Lock()
	fresh := len(c.routeCodes) > 0 && now.Sub(c.routesAt) < monbusGPSRoutesAge
	c.mu.Unlock()
	if fresh {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.linesURL, nil)
	if err != nil {
		return
	}
	req.SetBasicAuth(c.user, c.pass)
	req.Header.Set("Accept", "application/json")
	body, err := monbusGPSSource.ask(c.http, req)
	if err != nil {
		return
	}
	var lines []struct {
		Code   string `json:"code"`
		Routes []struct {
			RouteID json.Number `json:"routeId"`
			ID      json.Number `json:"id"`
		} `json:"routes"`
	}
	if err := json.Unmarshal(body, &lines); err != nil {
		return
	}
	m := map[string]string{}
	for _, l := range lines {
		code := strings.TrimSpace(l.Code)
		if code == "" {
			continue
		}
		for _, r := range l.Routes {
			if id := strings.TrimSpace(r.RouteID.String()); id != "" {
				m[id] = code
			}
			if id := strings.TrimSpace(r.ID.String()); id != "" {
				m[id] = code
			}
		}
	}
	if len(m) > 0 {
		c.mu.Lock()
		c.routeCodes = m
		c.routesAt = now
		c.mu.Unlock()
	}
}

func (c *monbusGPSClient) resolveRoute(routeID string, lat, lon float64, station string) (monbusRouteTarget, bool) {
	c.mu.Lock()
	rawCode := c.routeCodes[routeID]
	cached, hasCached := c.snapped[routeID]
	c.mu.Unlock()

	if rawCode != "" {
		for _, ag := range monbusAgencies {
			if op := catalogOp(ag); op != nil {
				if code := monbusLineCode(op, rawCode); code != "" {
					return monbusRouteTarget{agencyID: ag, line: code}, true
				}
			}
		}
	}
	if hasCached {
		return cached, true
	}
	// Spatial fallback: match against Monbus profiles in gencat_bus and atm_urban.
	bestDist := monbusGPSMaxSnapKm
	var best monbusRouteTarget
	for _, ag := range monbusAgencies {
		op := catalogOp(ag)
		if op == nil {
			continue
		}
		for i := range op.Lines {
			r := &op.Lines[i]
			if ag == gencatBusAgencyID && !isMonbusSubAgency(r.SubAgency) {
				continue
			}
			if ag == atmUrbanAgencyID && r.Code != monbusTownLines["Urbà Abrera"] {
				continue
			}
			prof := op.Profiles[r.Code]
			if prof == nil {
				continue
			}
			for _, d := range prof.Directions {
				if len(d.Stops) == 0 {
					continue
				}
				minStop := 999.0
				nameMatch := false
				for _, st := range d.Stops {
					km := haversineKm(lat, lon, st.Lat, st.Lon)
					if km < minStop {
						minStop = km
					}
					if station != "" && monbusNameShare(station, st.Name) >= 0.5 {
						nameMatch = true
					}
				}
				score := minStop
				if nameMatch {
					score *= 0.5
				}
				if score < bestDist {
					bestDist = score
					best = monbusRouteTarget{agencyID: ag, line: r.Code}
				}
			}
		}
	}
	if best.line == "" {
		return monbusRouteTarget{}, false
	}
	c.mu.Lock()
	if len(c.snapped) < 2048 {
		c.snapped[routeID] = best
	}
	c.mu.Unlock()
	return best, true
}

func parseMonbusGPSRows(body []byte, now time.Time) ([]monbusGPSRow, error) {
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil, nil
	}
	var rows []monbusGPSRow
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, errors.New("unexpected answer")
	}
	return rows, nil
}

func (c *monbusGPSClient) poll(ctx context.Context, now time.Time) error {
	c.refreshRouteCodes(ctx, now)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/busPosition", nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.user, c.pass)
	req.Header.Set("Accept", "application/json")
	body, err := monbusGPSSource.ask(c.http, req)
	if err != nil {
		return err
	}
	rows, err := parseMonbusGPSRows(body, now)
	if err != nil {
		return err
	}
	var buses []monbusGPSBus
	var points []LatLon
	for _, r := range rows {
		if r.Lost || r.BusID <= 0 || noPosition(r.Lat, r.Lon) {
			continue
		}
		if r.Lat < 40.4 || r.Lat > 42.9 || r.Lon < 0.1 || r.Lon > 3.4 {
			continue
		}
		at, err := time.ParseInLocation("2006-01-02 15:04:05", strings.TrimSpace(r.Time), madrid)
		if err != nil || clockAhead(at, now) || now.Sub(at) > monbusGPSMaxAge {
			continue
		}
		target, ok := c.resolveRoute(strings.TrimSpace(r.RouteID), r.Lat, r.Lon, r.Station)
		if !ok {
			continue
		}
		id := strconv.FormatInt(r.BusID, 10)
		var delay any
		if dm := math.Round(r.Delay / 60); dm >= -15 && dm <= 90 {
			delay = dm
		}
		buses = append(buses, monbusGPSBus{
			id:        "MB_" + id,
			number:    id,
			agencyID:  target.agencyID,
			line:      target.line,
			dir:       -1,
			lat:       r.Lat,
			lon:       r.Lon,
			delayMins: delay,
			start:     int32(max(0, r.Start)),
			at:        at,
		})
		points = append(points, LatLon{r.Lat, r.Lon})
	}
	if allAtOnePoint(points, now) {
		return errOnePlace
	}
	said := ""
	if len(buses) > 0 {
		said = fmt.Sprint(buses)
	}
	if c.said.repeats("monbus_gps", said, now) {
		return errSameAnswer
	}
	c.fleet.Store(&monbusGPSFleet{at: now, buses: buses})
	return nil
}

func (c *monbusGPSClient) step(ctx context.Context, now time.Time) time.Duration {
	rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	err := c.poll(rctx, now)
	c.fails.note(ctx, "[Monbus-GPS]", err)
	sourcesHealth.note(ctx, srcMonbusGPS, err, now)
	if err != nil {
		return min(monbusGPSPollEvery<<min(int(c.fails), 5), 10*time.Minute)
	}
	if f := c.fleet.Load(); f != nil && len(f.buses) > 0 {
		fixes := make([]busFix, 0, len(f.buses))
		for _, b := range f.buses {
			fixes = append(fixes, busFix{
				agencyID: b.agencyID, line: b.line, vehicle: b.id,
				lat: b.lat, lon: b.lon, at: b.at.Unix(), dir: b.dir, start: b.start,
			})
		}
		followBuses(ctx, fixes)
	}
	return monbusGPSPollEvery
}

func (c *monbusGPSClient) live(agencyID, line, direction string, now time.Time) []feedBus {
	if c == nil {
		return nil
	}
	f := c.fleet.Load()
	if f == nil || now.Sub(f.at) > monbusGPSMaxAge {
		return nil
	}
	var out []feedBus
	for _, b := range f.buses {
		if (agencyID != "" && b.agencyID != agencyID) || (line != "" && b.line != line) ||
			now.Sub(b.at) > monbusGPSMaxAge {
			continue
		}
		op := catalogOp(b.agencyID)
		dir := b.dir
		if dir < 0 {
			dir = inferBusDirection(op, b.agencyID, b.line, b.id, b.lat, b.lon, 0, false, now)
		}
		if dir >= 0 && !onDirection(dir, direction) {
			continue
		}
		fb := feedBus{
			agencyID: b.agencyID, agencyName: "Monbus",
			id: b.id, number: b.number, line: b.line, dir: dir,
			lat: b.lat, lon: b.lon, delayMins: b.delayMins,
			at: b.at, seen: f.at, unofficial: true,
			source: monbusGPSSourceName, attribution: monbusGPSAttribution, color: monbusGPSColor,
		}
		if way := profileDirection(op, b.line, dir); way != nil {
			fb.bearing, fb.hasBrg = ambBearingNearProfile(way, b.lat, b.lon, 0, false), true
		}
		out = append(out, fb)
	}
	return out
}

func monbusGPSLineBuses(op *rtCatalogOp, code, direction string, now time.Time) ([]any, bool) {
	c := monbusGPSLive.Load()
	if c == nil || op == nil {
		return nil, false
	}
	buses := c.live(op.AgencyID, code, direction, now)
	if len(buses) == 0 {
		return nil, false // fall through to estimated predictions in monbus.go
	}
	return feedBusesJSON(buses, op, nil, now), true
}

func monbusGPSAllVehicles(now time.Time, box *trainBox) []any {
	c := monbusGPSLive.Load()
	if c == nil {
		return nil
	}
	var out []any
	for _, ag := range monbusAgencies {
		if buses := c.live(ag, "", "both", now); len(buses) > 0 {
			out = append(out, feedBusesJSON(buses, catalogOp(ag), box, now)...)
		}
	}
	return out
}

func monbusGPSVehicleCounts(now time.Time) feedVehicleCounts {
	c := monbusGPSLive.Load()
	if c == nil {
		return feedVehicleCounts{}
	}
	n := len(c.live("", "", "both", now))
	return feedVehicleCounts{Total: n, LiveGps: n}
}

func startMonbusGPSPoller() (stop func()) {
	if os.Getenv("ARRIBO_MONBUS_GPS") != "1" || os.Getenv("ARRIBO_GENCAT_BUS") != "1" || os.Getenv("ARRIBO_GTFSRT") != "1" {
		return func() {}
	}
	user, pass, ok := monbusGPSAuthPair()
	if !ok {
		log.Printf("[Monbus-GPS] ARRIBO_MONBUS_GPS=1 but MONBUS_GPS_AUTH is empty or invalid — off")
		return func() {}
	}
	c := newMonbusGPSClient(monbusGPSBaseURL, os.Getenv("MONBUS_LINES_URL"), user, pass, nodeRequestClient(monbusGPSHost, srcDataDir(), 15*time.Second))
	monbusGPSLive.Store(c)
	log.Printf("[Monbus-GPS] following live GPS positions (ARRIBO_MONBUS_GPS=1)")
	return runPoller("Monbus-GPS", 20*time.Second, func(ctx context.Context) time.Duration { return c.step(ctx, time.Now()) },
		func() { monbusGPSLive.CompareAndSwap(c, nil) })
}
