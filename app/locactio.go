package main

// Locactio / GeoActio live GPS feeds for Catalonia bus operators:
//   - Autocorb: http://autocorb.rtpi.locactio.com/index.php/api/
//   - Montferri Hermanos: http://montferri-hermanos.rtpi.locactio.com/index.php/api/
//
// Static timetables are loaded from the Generalitat interurban GTFS
// (gencat_bus) and ATM/T-mobilitat urban GTFS (atm_urban for Montferri Piera
// PIE-* routes). Credentials are supplied exclusively through environment
// variables (AUTOCORB_AUTH and MONTFERRI_AUTH as "user:pass") and never
// committed.
//
// Opt-in with ARRIBO_AUTOCORB=1 / ARRIBO_MONTFERRI=1 (requires
// ARRIBO_GENCAT_BUS=1 and ARRIBO_GTFSRT=1).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	autocorbHost     = "autocorb.rtpi.locactio.com"
	montferriHost    = "montferri-hermanos.rtpi.locactio.com"
	locactioReqGap   = 2 * time.Second
	locactioLiveStep = 30 * time.Second
	locactioIdleStep = 4 * time.Minute
	locactioLiveFor  = 15 * time.Minute
	locactioMaxAge   = 3 * time.Minute
	locactioLinesAge = 6 * time.Hour
)

type locactioConfig struct {
	id             string
	logTag         string
	host           string
	baseURL        string
	envFlag        string
	envAuth        string
	health         string
	sourceName     string
	agencyName     string
	attribution    string
	color          string
	urbanPrefix    string // e.g. "PIE-" for Montferri Piera lines in atm_urban
	matchSubAgency func(string) bool
}

var (
	autocorbConfig = locactioConfig{
		id: "autocorb", logTag: "[Autocorb]", host: autocorbHost,
		baseURL: "http://" + autocorbHost + "/index.php/api/",
		envFlag: "ARRIBO_AUTOCORB", envAuth: "AUTOCORB_AUTH",
		health: srcAutocorb, sourceName: "autocorb_gps", agencyName: "Autocorb",
		attribution: "Autocorb · Posició GPS en temps real", color: "#15958B",
		matchSubAgency: isAutocorbSubAgency,
	}
	montferriConfig = locactioConfig{
		id: "montferri", logTag: "[Montferri]", host: montferriHost,
		baseURL: "http://" + montferriHost + "/index.php/api/",
		envFlag: "ARRIBO_MONTFERRI", envAuth: "MONTFERRI_AUTH",
		health: srcMontferri, sourceName: "montferri_gps", agencyName: "Montferri Hermanos",
		attribution: "Montferri Hermanos · Posició GPS en temps real", color: "#CC0000",
		urbanPrefix:    "PIE-",
		matchSubAgency: isMontferriSubAgency,
	}
)

func isAutocorbSubAgency(subAgency string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(subAgency)), "autocorb")
}

func isMontferriSubAgency(subAgency string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(subAgency)), "montferri")
}

func (cfg locactioConfig) enabled() bool {
	_, _, ok := splitBasicAuthEnv(cfg.envAuth)
	return os.Getenv(cfg.envFlag) == "1" &&
		os.Getenv("ARRIBO_GENCAT_BUS") == "1" &&
		os.Getenv("ARRIBO_GTFSRT") == "1" && ok
}

func autocorbEnabled() bool  { return autocorbConfig.enabled() }
func montferriEnabled() bool { return montferriConfig.enabled() }

type locactioBus struct {
	id, number string
	agencyID   string
	line, dest string
	dir        int
	lat, lon   float64
	bearing    float64
	hasBrg     bool
	at         time.Time
}

type locactioSlot struct {
	routeID            string
	dir                int
	at, liveAt, failed time.Time
	buses              []locactioBus
}

type locactioClient struct {
	cfg        locactioConfig
	baseURL    string
	user, pass string
	http       *http.Client
	src        *webSource
	fails      pollFailures
	said       sameAnswers

	mu       sync.Mutex
	routesAt time.Time
	slots    []locactioSlot
}

var (
	autocorbLive    atomic.Pointer[locactioClient]
	montferriLive   atomic.Pointer[locactioClient]
	autocorbSource  = webSource{"autocorb:" + autocorbHost, upstreamBackoffConfig{Base: 30 * time.Second, Min: 15 * time.Second, Max: 10 * time.Minute}, 2 << 20}
	montferriSource = webSource{"montferri:" + montferriHost, upstreamBackoffConfig{Base: 30 * time.Second, Min: 15 * time.Second, Max: 10 * time.Minute}, 2 << 20}
)

func newLocactioClient(cfg locactioConfig, baseURL, user, pass string, client *http.Client, src *webSource) *locactioClient {
	if !strings.HasSuffix(baseURL, "/") {
		baseURL += "/"
	}
	return &locactioClient{
		cfg:     cfg,
		baseURL: baseURL,
		user:    user,
		pass:    pass,
		http:    client,
		src:     src,
		said:    sameAnswers{need: 2, age: samePlaceAge},
	}
}

func (c *locactioClient) get(ctx context.Context, rel string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+rel, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(c.user, c.pass)
	req.Header.Set("Accept", "application/json")
	return c.src.ask(c.http, req)
}

func (c *locactioClient) resolveLine(routeID string) (agencyID, code string) {
	raw := strings.TrimSpace(routeID)
	if raw == "" {
		return "", ""
	}
	// Check atm_urban prefix first (e.g. Montferri Piera P1..P21 -> PIE-P1..PIE-P21).
	if c.cfg.urbanPrefix != "" {
		if op := catalogOp(atmUrbanAgencyID); op != nil {
			want := c.cfg.urbanPrefix + raw
			for i := range op.Lines {
				if strings.EqualFold(op.Lines[i].Code, want) {
					return atmUrbanAgencyID, op.Lines[i].Code
				}
			}
		}
	}
	// Match against gencat_bus sub-agency lines (normalize Autocorb "urbaL1" -> "L1").
	want := raw
	if strings.HasPrefix(strings.ToLower(want), "urba") && len(want) > 4 {
		want = want[4:]
	}
	if op := catalogOp(gencatBusAgencyID); op != nil {
		for i := range op.Lines {
			r := &op.Lines[i]
			if !c.cfg.matchSubAgency(r.SubAgency) {
				continue
			}
			if strings.EqualFold(r.Code, want) || strings.EqualFold(r.displayCode(), want) || strings.EqualFold(r.sourceCode(), want) {
				return gencatBusAgencyID, r.Code
			}
			if parsed, _ := parseGencatBusRouteCode(r.Code, r.Name); strings.EqualFold(parsed, want) {
				return gencatBusAgencyID, r.Code
			}
		}
	}
	return "", ""
}

func (c *locactioClient) refreshRoutes(ctx context.Context, now time.Time) error {
	c.mu.Lock()
	fresh := len(c.slots) > 0 && now.Sub(c.routesAt) < locactioLinesAge
	c.mu.Unlock()
	if fresh {
		return nil
	}
	body, err := c.get(ctx, "lineas")
	if err != nil {
		return err
	}
	var resp struct {
		Success bool `json:"success"`
		Message []struct {
			RouteID string `json:"route_id"`
		} `json:"message"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return errors.New("unexpected lineas answer")
	}
	if !resp.Success {
		return errors.New("locactio auth or api error")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	type key struct {
		rid string
		dir int
	}
	prev := map[key]locactioSlot{}
	for _, s := range c.slots {
		prev[key{s.routeID, s.dir}] = s
	}
	next := make([]locactioSlot, 0, len(resp.Message)*2)
	seen := map[string]bool{}
	for _, r := range resp.Message {
		rid := strings.TrimSpace(r.RouteID)
		if rid == "" || seen[rid] {
			continue
		}
		seen[rid] = true
		for dir := 0; dir <= 1; dir++ {
			if old, ok := prev[key{rid, dir}]; ok {
				next = append(next, old)
			} else {
				next = append(next, locactioSlot{routeID: rid, dir: dir})
			}
		}
	}
	c.slots = next
	c.routesAt = now
	return nil
}

func parseLocactioCoord(raw json.RawMessage) (float64, bool) {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	if s == "" || s == "null" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	if math.Abs(v) > 180 {
		if math.Abs(v) > 1e5 {
			v /= 1e6
		} else {
			v /= 1e3
		}
	}
	return v, true
}

func parseLocactioStr(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	var out string
	if err := json.Unmarshal(raw, &out); err == nil {
		return strings.TrimSpace(out)
	}
	return strings.Trim(s, `"`)
}

func parseLocactioTime(raw string, now time.Time) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return now, true
	}
	for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339, "15:04:05"} {
		if t, err := time.ParseInLocation(layout, s, madrid); err == nil {
			if layout == "15:04:05" {
				d := now.In(madrid)
				t = time.Date(d.Year(), d.Month(), d.Day(), t.Hour(), t.Minute(), t.Second(), 0, madrid)
			}
			return t, true
		}
	}
	return time.Time{}, false
}

func parseLocactioBuses(body []byte, agencyID, line string, dir int, now time.Time) ([]locactioBus, error) {
	var resp struct {
		Success bool `json:"success"`
		Message []struct {
			VehicleID json.RawMessage `json:"id_vehicle"`
			Lat       json.RawMessage `json:"latitude_mdeg"`
			Lon       json.RawMessage `json:"longitude_mdeg"`
			PosTime   json.RawMessage `json:"pos_time"`
			Matricula json.RawMessage `json:"matricula"`
			Headsign  json.RawMessage `json:"trip_headsign"`
			Angle     json.RawMessage `json:"ang"`
		} `json:"message"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, errors.New("unexpected buses answer")
	}
	if !resp.Success {
		return nil, errors.New("locactio api error")
	}
	var out []locactioBus
	var points []LatLon
	for _, r := range resp.Message {
		vid := parseLocactioStr(r.VehicleID)
		lat, ok1 := parseLocactioCoord(r.Lat)
		lon, ok2 := parseLocactioCoord(r.Lon)
		if vid == "" || !ok1 || !ok2 || noPosition(lat, lon) || lat < 40.4 || lat > 42.9 || lon < 0.1 || lon > 3.4 {
			continue
		}
		at, ok := parseLocactioTime(parseLocactioStr(r.PosTime), now)
		if !ok || clockAhead(at, now) || now.Sub(at) > locactioMaxAge {
			continue
		}
		num := parseLocactioStr(r.Matricula)
		if num == "" {
			num = vid
		}
		b := locactioBus{
			id:       vid,
			number:   num,
			agencyID: agencyID,
			line:     line,
			dest:     parseLocactioStr(r.Headsign),
			dir:      dir,
			lat:      lat,
			lon:      lon,
			at:       at,
		}
		if angStr := parseLocactioStr(r.Angle); angStr != "" {
			if ang, err := strconv.ParseFloat(angStr, 64); err == nil && ang >= 0 && ang <= 360 {
				b.bearing, b.hasBrg = ang, true
			}
		}
		out = append(out, b)
		points = append(points, LatLon{lat, lon})
	}
	if allAtOnePoint(points, now) {
		return nil, errOnePlace
	}
	return out, nil
}

func (c *locactioClient) dueLocked(now time.Time) (idx int, wait time.Duration) {
	wait = locactioIdleStep
	for i := range c.slots {
		s := &c.slots[i]
		every := locactioIdleStep
		if now.Sub(s.liveAt) <= locactioLiveFor {
			every = locactioLiveStep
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

func (c *locactioClient) step(ctx context.Context, now time.Time) time.Duration {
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
		return locactioIdleStep
	}
	idx, wait := c.dueLocked(now)
	routeID, dir := c.slots[idx].routeID, c.slots[idx].dir
	c.mu.Unlock()
	if wait > 0 {
		return max(wait, locactioReqGap)
	}
	rel := fmt.Sprintf("buses?route_id=%s&direction_id=%d&vehicle_id=", url.QueryEscape(routeID), dir)
	body, err := c.get(rctx, rel)
	if err == nil {
		ag, line := c.resolveLine(routeID)
		if ag == "" {
			ag, line = gencatBusAgencyID, routeID
		}
		var buses []locactioBus
		buses, err = parseLocactioBuses(body, ag, line, dir, now)
		if err == nil {
			said := ""
			if len(buses) > 0 {
				said = fmt.Sprint(buses)
			}
			key := fmt.Sprintf("%s:%d", routeID, dir)
			if c.said.repeats(key, said, now) {
				err = errSameAnswer
			} else {
				c.mu.Lock()
				if idx < len(c.slots) && c.slots[idx].routeID == routeID && c.slots[idx].dir == dir {
					c.slots[idx].at = now
					c.slots[idx].buses = buses
					if len(buses) > 0 {
						c.slots[idx].liveAt = now
					}
				}
				c.mu.Unlock()
				if len(buses) > 0 {
					prefix := strings.ToUpper(c.cfg.id) + "_"
					fixes := make([]busFix, 0, len(buses))
					for _, b := range buses {
						fixes = append(fixes, busFix{
							agencyID: b.agencyID, line: b.line, vehicle: prefix + b.id,
							lat: b.lat, lon: b.lon, at: b.at.Unix(), dir: b.dir,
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
		if idx < len(c.slots) && c.slots[idx].routeID == routeID && c.slots[idx].dir == dir {
			c.slots[idx].failed = now
		}
		c.mu.Unlock()
		return min(locactioReqGap<<min(int(c.fails), 7), locactioIdleStep)
	}
	return locactioReqGap
}

func (c *locactioClient) live(agencyID, line, direction string, now time.Time) []feedBus {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []feedBus
	prefix := strings.ToUpper(c.cfg.id) + "_"
	for _, s := range c.slots {
		if now.Sub(s.at) > locactioMaxAge {
			continue
		}
		for _, b := range s.buses {
			if (agencyID != "" && b.agencyID != agencyID) ||
				(line != "" && !strings.EqualFold(b.line, line)) ||
				now.Sub(b.at) > locactioMaxAge || !onDirection(b.dir, direction) {
				continue
			}
			out = append(out, feedBus{
				agencyID: b.agencyID, agencyName: c.cfg.agencyName,
				id: prefix + b.id, number: b.number, line: b.line, dest: b.dest, dir: b.dir,
				lat: b.lat, lon: b.lon, bearing: b.bearing, hasBrg: b.hasBrg,
				at: b.at, seen: s.at, unofficial: true,
				source: c.cfg.sourceName, attribution: c.cfg.attribution, color: c.cfg.color,
			})
		}
	}
	return out
}

func (c *locactioClient) follows(agencyID, code string) bool {
	if c.cfg.urbanPrefix != "" && agencyID == atmUrbanAgencyID && strings.HasPrefix(code, c.cfg.urbanPrefix) {
		return true
	}
	return false
}

func (c *locactioClient) lineBuses(op *rtCatalogOp, route rtRoute, direction string, now time.Time) ([]any, bool) {
	if c == nil || op == nil {
		return nil, false
	}
	matched := (op.AgencyID == gencatBusAgencyID && c.cfg.matchSubAgency(route.SubAgency)) ||
		(c.cfg.urbanPrefix != "" && op.AgencyID == atmUrbanAgencyID && strings.HasPrefix(route.Code, c.cfg.urbanPrefix))
	if !matched {
		return nil, false
	}
	return feedBusesJSON(c.live(op.AgencyID, route.Code, direction, now), op, nil, now), true
}

func (c *locactioClient) allVehicles(now time.Time, box *trainBox) []any {
	if c == nil {
		return nil
	}
	var out []any
	if g := c.live(gencatBusAgencyID, "", "both", now); len(g) > 0 {
		out = append(out, feedBusesJSON(g, catalogOp(gencatBusAgencyID), box, now)...)
	}
	if c.cfg.urbanPrefix != "" {
		if u := c.live(atmUrbanAgencyID, "", "both", now); len(u) > 0 {
			out = append(out, feedBusesJSON(u, catalogOp(atmUrbanAgencyID), box, now)...)
		}
	}
	return out
}

func (c *locactioClient) vehicleCounts(now time.Time) feedVehicleCounts {
	if c == nil {
		return feedVehicleCounts{}
	}
	n := len(c.live("", "", "both", now))
	return feedVehicleCounts{Total: n, LiveGps: n}
}

func startLocactioPoller(cfg locactioConfig, dst *atomic.Pointer[locactioClient], src *webSource) (stop func()) {
	if os.Getenv(cfg.envFlag) != "1" || os.Getenv("ARRIBO_GENCAT_BUS") != "1" || os.Getenv("ARRIBO_GTFSRT") != "1" {
		return func() {}
	}
	user, pass, ok := splitBasicAuthEnv(cfg.envAuth)
	if !ok {
		log.Printf("%s %s=1 but %s is empty or invalid — off", cfg.logTag, cfg.envFlag, cfg.envAuth)
		return func() {}
	}
	c := newLocactioClient(cfg, cfg.baseURL, user, pass, nodeRequestClient(cfg.host, srcDataDir(), 15*time.Second), src)
	dst.Store(c)
	log.Printf("%s following live GPS positions (%s=1)", cfg.logTag, cfg.envFlag)
	return runPoller(cfg.id, 20*time.Second, func(ctx context.Context) time.Duration { return c.step(ctx, time.Now()) },
		func() { dst.CompareAndSwap(c, nil) })
}

func startAutocorbPoller() func() {
	return startLocactioPoller(autocorbConfig, &autocorbLive, &autocorbSource)
}
func startMontferriPoller() func() {
	return startLocactioPoller(montferriConfig, &montferriLive, &montferriSource)
}
