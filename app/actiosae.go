package main

// ActioSAE live GPS feeds for Direxis Catalonia operators:
//   - TGO (Transports Generals d'Olesa): tgo.actiosae.com (feedId=tgo)
//   - Masats (Masats Transports Generals): masats.actiosae.com (feedId=masats)
//
// Static timetables are loaded from the Generalitat interurban GTFS
// (gencat_bus). Credentials are supplied exclusively through environment
// variables (TGO_API_KEY + TGO_ANDROID_CERT; MASATS_API_KEY +
// MASATS_ANDROID_CERT) and never committed.
//
// Opt-in with ARRIBO_TGO=1 / ARRIBO_MASATS=1 (requires ARRIBO_GENCAT_BUS=1 and
// ARRIBO_GTFSRT=1).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	tgoHost        = "tgo.actiosae.com"
	masatsHost     = "masats.actiosae.com"
	actioReqGap    = 2 * time.Second
	actioLiveEvery = 25 * time.Second
	actioIdleEvery = 3 * time.Minute
	actioLiveFor   = 15 * time.Minute
	actioBusMaxAge = 3 * time.Minute
	actioRoutesAge = 6 * time.Hour
	actioBoardTTL  = 20 * time.Second
	actioMaxSnapKm = 0.12
)

type actioSaeConfig struct {
	id             string
	logTag         string
	host           string
	feedID         string
	androidPkg     string
	envFlag        string
	envKey         string
	envCert        string
	health         string
	sourceName     string
	agencyName     string
	attribution    string
	color          string
	matchSubAgency func(string) bool
}

var (
	tgoConfig = actioSaeConfig{
		id: "tgo", logTag: "[TGO]", host: tgoHost, feedID: "tgo", androidPkg: "com.geoactio.tgo",
		envFlag: "ARRIBO_TGO", envKey: "TGO_API_KEY", envCert: "TGO_ANDROID_CERT",
		health: srcTgo, sourceName: "tgo_gps", agencyName: "TGO (Direxis)",
		attribution: "TGO (Direxis) · Posició GPS en temps real", color: "#0037FF",
		matchSubAgency: isTgoSubAgency,
	}
	masatsConfig = actioSaeConfig{
		id: "masats", logTag: "[Masats]", host: masatsHost, feedID: "masats", androidPkg: "com.geoactio.masats",
		envFlag: "ARRIBO_MASATS", envKey: "MASATS_API_KEY", envCert: "MASATS_ANDROID_CERT",
		health: srcMasats, sourceName: "masats_gps", agencyName: "Masats (Direxis)",
		attribution: "Masats (Direxis) · Posició GPS en temps real", color: "#CB6260",
		matchSubAgency: isMasatsSubAgency,
	}
)

func isTgoSubAgency(subAgency string) bool {
	low := strings.ToLower(strings.TrimSpace(subAgency))
	return strings.Contains(low, "generales de olesa") ||
		strings.Contains(low, "generals d'olesa") ||
		strings.Contains(low, "tgo")
}

func isMasatsSubAgency(subAgency string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(subAgency)), "masats")
}

func (cfg actioSaeConfig) credentials() (key, cert string) {
	return strings.TrimSpace(os.Getenv(cfg.envKey)), strings.TrimSpace(os.Getenv(cfg.envCert))
}

func (cfg actioSaeConfig) enabled() bool {
	key, cert := cfg.credentials()
	return os.Getenv(cfg.envFlag) == "1" &&
		os.Getenv("ARRIBO_GENCAT_BUS") == "1" &&
		os.Getenv("ARRIBO_GTFSRT") == "1" &&
		key != "" && cert != ""
}

func tgoEnabled() bool    { return tgoConfig.enabled() }
func masatsEnabled() bool { return masatsConfig.enabled() }

type actioPosRow struct {
	Lat         float64 `json:"latitude"`
	Lon         float64 `json:"longitude"`
	Timestamp   string  `json:"timestamp"`
	ReceivedAt  string  `json:"receivedAt"`
	RouteID     string  `json:"routeId"`
	Orientation float64 `json:"orientation"`
	VehicleID   string  `json:"vehicleId"`
	VehicleName string  `json:"vehicleName"`
}

type actioBus struct {
	id, number string
	line       string
	lat, lon   float64
	bearing    float64
	hasBrg     bool
	at         time.Time
}

type actioRouteSlot struct {
	routeID            string
	at, liveAt, failed time.Time
	buses              []actioBus
}

type actioStop struct {
	id, name string
	lat, lon float64
}

type actioArrival struct {
	routeID   string
	dir       int
	at        time.Time
	estimated bool
}

type actioBoard struct {
	at   time.Time
	arrs []actioArrival
}

func (b actioBoard) when() time.Time { return b.at }

type actioClient struct {
	cfg     actioSaeConfig
	baseURL string
	key     string
	cert    string
	http    *http.Client
	src     *webSource
	boards  *answers[actioBoard]
	fails   pollFailures
	said    sameAnswers

	mu       sync.Mutex
	routesAt time.Time
	slots    []actioRouteSlot
	stopsAt  time.Time
	stops    []actioStop
}

var (
	tgoLive      atomic.Pointer[actioClient]
	masatsLive   atomic.Pointer[actioClient]
	tgoSource    = webSource{"tgo:" + tgoHost, upstreamBackoffConfig{Base: 30 * time.Second, Min: 15 * time.Second, Max: 10 * time.Minute}, 2 << 20}
	masatsSource = webSource{"masats:" + masatsHost, upstreamBackoffConfig{Base: 30 * time.Second, Min: 15 * time.Second, Max: 10 * time.Minute}, 2 << 20}
)

func newActioClient(cfg actioSaeConfig, baseURL, key, cert string, client *http.Client, src *webSource) *actioClient {
	return &actioClient{
		cfg:     cfg,
		baseURL: strings.TrimRight(baseURL, "/"),
		key:     key,
		cert:    cert,
		http:    client,
		src:     src,
		boards:  newAnswers[actioBoard](actioBoardTTL, 256),
		said:    sameAnswers{need: 2, age: samePlaceAge},
	}
}

func (c *actioClient) getJSON(ctx context.Context, path string, q url.Values) ([]byte, error) {
	if q == nil {
		q = url.Values{}
	}
	q.Set("key", c.key)
	q.Set("feedId", c.cfg.feedID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Android-Package", c.cfg.androidPkg)
	req.Header.Set("X-Android-Cert", c.cert)
	return c.src.ask(c.http, req)
}

func (c *actioClient) resolveLine(op *rtCatalogOp, routeID string) string {
	if op == nil {
		return ""
	}
	want := strings.ToUpper(strings.TrimSpace(routeID))
	if want == "" {
		return ""
	}
	for i := range op.Lines {
		r := &op.Lines[i]
		if !c.cfg.matchSubAgency(r.SubAgency) {
			continue
		}
		if strings.EqualFold(r.Code, want) || strings.EqualFold(r.displayCode(), want) || strings.EqualFold(r.sourceCode(), want) {
			return r.Code
		}
		if parsed, _ := parseGencatBusRouteCode(r.Code, r.Name); strings.EqualFold(parsed, want) {
			return r.Code
		}
	}
	return ""
}

func (c *actioClient) refreshRoutes(ctx context.Context, now time.Time) error {
	c.mu.Lock()
	fresh := len(c.slots) > 0 && now.Sub(c.routesAt) < actioRoutesAge
	c.mu.Unlock()
	if fresh {
		return nil
	}
	body, err := c.getJSON(ctx, "/bff/mobile/route/list", nil)
	if err != nil {
		return err
	}
	var resp struct {
		Routes []struct {
			RouteID string `json:"routeId"`
		} `json:"routes"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return errors.New("unexpected route list")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	prev := map[string]actioRouteSlot{}
	for _, s := range c.slots {
		prev[s.routeID] = s
	}
	next := make([]actioRouteSlot, 0, len(resp.Routes))
	seen := map[string]bool{}
	for _, r := range resp.Routes {
		rid := strings.TrimSpace(r.RouteID)
		if rid == "" || seen[rid] {
			continue
		}
		seen[rid] = true
		if old, ok := prev[rid]; ok {
			next = append(next, old)
		} else {
			next = append(next, actioRouteSlot{routeID: rid})
		}
	}
	c.slots = next
	c.routesAt = now
	return nil
}

func parseActioPositions(body []byte, line string, now time.Time) ([]actioBus, error) {
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil, nil
	}
	var resp struct {
		Positions []actioPosRow `json:"gpsPositions"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, errors.New("unexpected positions answer")
	}
	var out []actioBus
	var points []LatLon
	for _, p := range resp.Positions {
		if noPosition(p.Lat, p.Lon) || p.Lat < 40.4 || p.Lat > 42.9 || p.Lon < 0.1 || p.Lon > 3.4 {
			continue
		}
		var at time.Time
		var ok bool
		for _, raw := range []string{p.Timestamp, p.ReceivedAt} {
			if t, good := parseTmesaTime(raw); good {
				at, ok = t, true
				break
			}
		}
		if !ok || clockAhead(at, now) || now.Sub(at) > actioBusMaxAge {
			continue
		}
		vid := strings.TrimSpace(p.VehicleID)
		if vid == "" {
			vid = strings.TrimSpace(p.VehicleName)
		}
		if vid == "" {
			continue
		}
		num := strings.TrimSpace(p.VehicleName)
		if num == "" {
			num = vid
		}
		b := actioBus{
			id:     vid,
			number: num,
			line:   line,
			lat:    p.Lat,
			lon:    p.Lon,
			at:     at,
		}
		if p.Orientation >= 0 && p.Orientation <= 360 {
			b.bearing, b.hasBrg = p.Orientation, true
		}
		out = append(out, b)
		points = append(points, LatLon{p.Lat, p.Lon})
	}
	if allAtOnePoint(points, now) {
		return nil, errOnePlace
	}
	return out, nil
}

func (c *actioClient) dueLocked(now time.Time) (idx int, wait time.Duration) {
	wait = actioIdleEvery
	for i := range c.slots {
		s := &c.slots[i]
		every := actioIdleEvery
		if now.Sub(s.liveAt) <= actioLiveFor {
			every = actioLiveEvery
		}
		tried := s.at
		if s.failed.After(tried) {
			tried = s.failed
		}
		if left := tried.Add(every).Sub(now); left < wait {
			idx, wait = i, left
		}
	}
	return idx, wait
}

func (c *actioClient) step(ctx context.Context, now time.Time) time.Duration {
	rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := c.refreshRoutes(rctx, now); err != nil {
		c.fails.note(ctx, c.cfg.logTag, err)
		sourcesHealth.note(ctx, c.cfg.health, err, now)
		return min(15*time.Second<<min(int(c.fails), 5), 10*time.Minute)
	}
	c.mu.Lock()
	if len(c.slots) == 0 {
		c.mu.Unlock()
		return actioIdleEvery
	}
	idx, wait := c.dueLocked(now)
	routeID := c.slots[idx].routeID
	c.mu.Unlock()
	if wait > 0 {
		return max(wait, actioReqGap)
	}
	q := url.Values{"routeId": {routeID}}
	body, err := c.getJSON(rctx, "/bff/mobile/vehiclePosition", q)
	if err == nil {
		line := c.resolveLine(catalogOp(gencatBusAgencyID), routeID)
		if line == "" {
			line = routeID
		}
		var buses []actioBus
		buses, err = parseActioPositions(body, line, now)
		if err == nil {
			said := ""
			if len(buses) > 0 {
				said = fmt.Sprint(buses)
			}
			if c.said.repeats(routeID, said, now) {
				err = errSameAnswer
			} else {
				c.mu.Lock()
				if idx < len(c.slots) && c.slots[idx].routeID == routeID {
					c.slots[idx].at = now
					c.slots[idx].buses = buses
					if len(buses) > 0 {
						c.slots[idx].liveAt = now
					}
				}
				c.mu.Unlock()
				if len(buses) > 0 {
					fixes := make([]busFix, 0, len(buses))
					for _, b := range buses {
						fixes = append(fixes, busFix{
							agencyID: gencatBusAgencyID, line: b.line,
							vehicle: strings.ToUpper(c.cfg.id) + "_" + b.id,
							lat:     b.lat, lon: b.lon, at: b.at.Unix(), dir: -1,
						})
					}
					followBuses(ctx, fixes)
				}
			}
		}
	}
	c.fails.note(ctx, c.cfg.logTag, err)
	sourcesHealth.note(ctx, c.cfg.health, err, now)
	if err != nil {
		c.mu.Lock()
		if idx < len(c.slots) && c.slots[idx].routeID == routeID {
			c.slots[idx].failed = now
		}
		c.mu.Unlock()
		return min(actioReqGap<<min(int(c.fails), 7), actioIdleEvery)
	}
	return actioReqGap
}

func (c *actioClient) live(line, direction string, now time.Time) []feedBus {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	op := catalogOp(gencatBusAgencyID)
	var out []feedBus
	prefix := strings.ToUpper(c.cfg.id) + "_"
	for _, s := range c.slots {
		if now.Sub(s.at) > actioBusMaxAge {
			continue
		}
		for _, b := range s.buses {
			if (line != "" && !strings.EqualFold(b.line, line)) || now.Sub(b.at) > actioBusMaxAge {
				continue
			}
			vid := prefix + b.id
			dir := inferBusDirection(op, gencatBusAgencyID, b.line, vid, b.lat, b.lon, b.bearing, b.hasBrg, now)
			if dir >= 0 && !onDirection(dir, direction) {
				continue
			}
			fb := feedBus{
				agencyID: gencatBusAgencyID, agencyName: c.cfg.agencyName,
				id: vid, number: b.number, line: b.line, dir: dir,
				lat: b.lat, lon: b.lon, bearing: b.bearing, hasBrg: b.hasBrg,
				at: b.at, seen: s.at, unofficial: true,
				source: c.cfg.sourceName, attribution: c.cfg.attribution, color: c.cfg.color,
			}
			if way := profileDirection(op, b.line, dir); way != nil {
				fb.bearing, fb.hasBrg = ambBearingNearProfile(way, b.lat, b.lon, b.bearing, b.hasBrg), true
			}
			out = append(out, fb)
		}
	}
	return out
}

func (c *actioClient) lineBuses(op *rtCatalogOp, route rtRoute, direction string, now time.Time) ([]any, bool) {
	if c == nil || op == nil || op.AgencyID != gencatBusAgencyID || !c.cfg.matchSubAgency(route.SubAgency) {
		return nil, false
	}
	return feedBusesJSON(c.live(route.Code, direction, now), op, nil, now), true
}

func (c *actioClient) allVehicles(now time.Time, box *trainBox) []any {
	if c == nil {
		return nil
	}
	return feedBusesJSON(c.live("", "both", now), catalogOp(gencatBusAgencyID), box, now)
}

func (c *actioClient) vehicleCounts(now time.Time) feedVehicleCounts {
	if c == nil {
		return feedVehicleCounts{}
	}
	n := len(c.live("", "both", now))
	return feedVehicleCounts{Total: n, LiveGps: n}
}

func (c *actioClient) ensureStops(ctx context.Context, now time.Time) ([]actioStop, error) {
	c.mu.Lock()
	if len(c.stops) > 0 && now.Sub(c.stopsAt) < actioRoutesAge {
		out := c.stops
		c.mu.Unlock()
		return out, nil
	}
	c.mu.Unlock()

	body, err := c.getJSON(ctx, "/bff/mobile/stop/list", nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Stops []struct {
			StopID   string          `json:"stopId"`
			StopName string          `json:"stopName"`
			StopLat  json.RawMessage `json:"stopLat"`
			StopLon  json.RawMessage `json:"stopLon"`
		} `json:"stops"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, errors.New("unexpected stop list")
	}
	out := make([]actioStop, 0, len(resp.Stops))
	for _, s := range resp.Stops {
		id := strings.TrimSpace(s.StopID)
		if id == "" {
			continue
		}
		lat, _ := strconv.ParseFloat(parseLocactioStr(s.StopLat), 64)
		lon, _ := strconv.ParseFloat(parseLocactioStr(s.StopLon), 64)
		out = append(out, actioStop{id: id, name: strings.TrimSpace(s.StopName), lat: lat, lon: lon})
	}
	c.mu.Lock()
	c.stops = out
	c.stopsAt = now
	c.mu.Unlock()
	return out, nil
}

func (c *actioClient) resolveStopID(ctx context.Context, stop rtLineStop, now time.Time) string {
	stops, err := c.ensureStops(ctx, now)
	if err == nil && len(stops) > 0 {
		for _, want := range []string{strings.TrimSpace(stop.StopCode), strings.TrimSpace(stop.ID)} {
			if want == "" {
				continue
			}
			for _, s := range stops {
				if s.id == want {
					return s.id
				}
			}
		}
		bestID, bestScore := "", actioMaxSnapKm
		for _, s := range stops {
			if noPosition(s.lat, s.lon) {
				continue
			}
			km := haversineKm(stop.Lat, stop.Lon, s.lat, s.lon)
			if km > actioMaxSnapKm {
				continue
			}
			score := km
			if monbusNameShare(stop.Name, s.name) >= 0.5 {
				score *= 0.5
			}
			if score < bestScore {
				bestScore, bestID = score, s.id
			}
		}
		if bestID != "" {
			return bestID
		}
	}
	if sc := strings.TrimSpace(stop.StopCode); sc != "" {
		return sc
	}
	return strings.TrimSpace(stop.ID)
}

func parseActioArrivals(body []byte, now time.Time) ([]actioArrival, error) {
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil, nil
	}
	var rows []struct {
		DirectionID   string `json:"directionId"`
		ArrivalTime   string `json:"arrivalTime"`
		Minutes       *int   `json:"arrivalTimeMinutes"`
		IsEstimated   bool   `json:"isEstimated"`
		HasAssignment bool   `json:"hasAssignment"`
		VehicleID     string `json:"vehicleId"`
		Route         struct {
			RouteID        string `json:"routeId"`
			RouteShortName string `json:"routeShortName"`
		} `json:"route"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, errors.New("unexpected arrivals answer")
	}
	out := make([]actioArrival, 0, len(rows))
	for _, r := range rows {
		live := r.IsEstimated || r.HasAssignment || strings.TrimSpace(r.VehicleID) != ""
		if !live {
			continue
		}
		rid := strings.TrimSpace(r.Route.RouteID)
		if rid == "" {
			rid = strings.TrimSpace(r.Route.RouteShortName)
		}
		if rid == "" {
			continue
		}
		at, ok := parseTmesaTime(r.ArrivalTime)
		if !ok && r.Minutes != nil && *r.Minutes >= 0 && *r.Minutes <= 180 {
			at, ok = now.Add(time.Duration(*r.Minutes)*time.Minute), true
		}
		if !ok || at.Before(now.Add(-time.Minute)) || at.After(now.Add(3*time.Hour)) {
			continue
		}
		dir := -1
		if d := strings.TrimSpace(r.DirectionID); d == "0" || d == "1" {
			dir = int(d[0] - '0')
		}
		out = append(out, actioArrival{routeID: rid, dir: dir, at: at, estimated: true})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	return out, nil
}

func (c *actioClient) liveDepartures(ctx context.Context, op *rtCatalogOp, stop rtLineStop, code, direction string, now time.Time) *Obj {
	if c == nil {
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	stopID := c.resolveStopID(rctx, stop, now)
	if stopID == "" {
		return nil
	}
	board, ok := c.boards.get(ctx, stopID, now, func() (actioBoard, time.Duration, bool) {
		body, err := c.getJSON(rctx, "/bff/mobile/arrivals/"+url.PathEscape(stopID), nil)
		if err != nil {
			sourcesHealth.note(ctx, c.cfg.health, err, now)
			return actioBoard{}, actioBoardTTL, false
		}
		arrs, err := parseActioArrivals(body, now)
		sourcesHealth.note(ctx, c.cfg.health, err, now)
		return actioBoard{at: now, arrs: arrs}, actioBoardTTL, err == nil
	})
	if !ok {
		return nil
	}
	var expected []time.Time
	for _, a := range board.arrs {
		line := c.resolveLine(op, a.routeID)
		if line == "" {
			line = a.routeID
		}
		if !strings.EqualFold(line, code) {
			continue
		}
		if a.dir >= 0 && !onDirection(a.dir, direction) {
			continue
		}
		if a.at.After(now.Add(-30 * time.Second)) {
			expected = append(expected, a.at)
		}
	}
	return forecastBoard(ctx, gencatBusAgencyID, code, direction, stop, expected, c.cfg.sourceName, c.cfg.attribution, now)
}

func (cfg actioSaeConfig) followsLine(agencyID, code string) bool {
	if agencyID != gencatBusAgencyID || !cfg.enabled() {
		return false
	}
	op := catalogOp(gencatBusAgencyID)
	if op == nil {
		return false
	}
	for i := range op.Lines {
		if op.Lines[i].Code == code {
			return cfg.matchSubAgency(op.Lines[i].SubAgency)
		}
	}
	return false
}

func startActioPoller(cfg actioSaeConfig, dst *atomic.Pointer[actioClient], src *webSource) (stop func()) {
	if os.Getenv(cfg.envFlag) != "1" || os.Getenv("ARRIBO_GENCAT_BUS") != "1" || os.Getenv("ARRIBO_GTFSRT") != "1" {
		return func() {}
	}
	key, cert := cfg.credentials()
	if key == "" || cert == "" {
		log.Printf("%s %s=1 but %s/%s empty — off", cfg.logTag, cfg.envFlag, cfg.envKey, cfg.envCert)
		return func() {}
	}
	c := newActioClient(cfg, "https://"+cfg.host, key, cert, nodeRequestClient(cfg.host, srcDataDir(), 15*time.Second), src)
	dst.Store(c)
	log.Printf("%s following live GPS positions (%s=1)", cfg.logTag, cfg.envFlag)
	return runPoller(cfg.id, 20*time.Second, func(ctx context.Context) time.Duration { return c.step(ctx, time.Now()) },
		func() { dst.CompareAndSwap(c, nil) })
}

func startTgoPoller() func()    { return startActioPoller(tgoConfig, &tgoLive, &tgoSource) }
func startMasatsPoller() func() { return startActioPoller(masatsConfig, &masatsLive, &masatsSource) }
