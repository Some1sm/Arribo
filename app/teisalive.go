package main

// TEISA live GPS positions from servicesdkr.mybusmanage.com/buses/<ids>/position/120.
// Static timetables and GTFS-RT alerts are in teisa.go. Upgrades TEISA's
// tracked Girona/Salt/AVE buses to measured GPS when active (while falling
// through to girona.go predictions for lines without a GPS fix).
//
// Credentials are supplied exclusively through TEISA_LIVE_AUTH ("user:pass")
// (plus optional TEISA_LIVE_AGENCY_ID, default "48", and TEISA_LIVE_BUS_IDS)
// and never committed. Opt-in with ARRIBO_TEISA_LIVE=1 (requires ARRIBO_TEISA=1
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
	"sync/atomic"
	"time"
)

const (
	teisaLiveHost        = "servicesdkr.mybusmanage.com"
	teisaLiveBaseURL     = "https://" + teisaLiveHost
	teisaLiveAttribution = "TEISA · Posició GPS en temps real"
	teisaLiveSourceName  = "teisa_gps"
	teisaLivePollEvery   = 20 * time.Second
	teisaLiveMaxAge      = 3 * time.Minute
	teisaLiveWindowSec   = "120"
	teisaDefaultAgencyID = "48"
	teisaDefaultBusIDs   = "52,53,54,55,56,57,58,59,60,61,62,63,64,65,66,67,68,69,70,71,72,73,74"
)

type teisaRouteRef struct {
	line string
	dir  int
}

// teisaLiveRoutes maps MyBusManage route_id values to TEISA GTFS line codes
// and directions.
var teisaLiveRoutes = map[string]teisaRouteRef{
	"1661": {"AVE", 0}, "1662": {"AVE", 1},
	"1653": {"L3", 0}, "1654": {"L3", 1}, "1655": {"L3", 0}, "1656": {"L3", 1},
	"1657": {"L4", 0}, "1658": {"L4", 1},
	"1644": {"L6", 0}, "1645": {"L6", 1}, "1646": {"L6", 0}, "1647": {"L6", 1},
	"1648": {"L6", 0}, "1649": {"L6", 1}, "1650": {"L6", 0}, "1651": {"L6", 1},
	"1659": {"L9", 0}, "1660": {"L9", 1},
}

func teisaLiveAuthPair() (user, pass string, ok bool) {
	return splitBasicAuthEnv("TEISA_LIVE_AUTH")
}

func teisaLiveEnabled() bool {
	_, _, ok := teisaLiveAuthPair()
	return os.Getenv("ARRIBO_TEISA_LIVE") == "1" &&
		os.Getenv("ARRIBO_TEISA") == "1" &&
		os.Getenv("ARRIBO_GTFSRT") == "1" && ok
}

func isTeisaLiveLine(agencyID, code string) bool {
	if agencyID != teisaAgencyID || !teisaLiveEnabled() {
		return false
	}
	switch code {
	case "AVE", "L3", "L4", "L6", "L9":
		return true
	}
	return false
}

type teisaPosRow struct {
	BusID   int64   `json:"bus_id"`
	BusCode string  `json:"bus_code"`
	Lat     float64 `json:"latitude"`
	Lon     float64 `json:"longitude"`
	Bearing float64 `json:"bearing"`
	Time    string  `json:"time"`
	Delay   float64 `json:"delay"`
	Lost    bool    `json:"lost"`
	Start   int64   `json:"expedition_start_time"`
	RouteID string  `json:"route_id"`
	Last    *struct {
		LineName string `json:"lineName"`
	} `json:"lastTrip"`
}

type teisaLiveBus struct {
	id, number string
	line       string
	dir        int
	lat, lon   float64
	bearing    float64
	hasBrg     bool
	delayMins  any
	start      int32
	at         time.Time
}

type teisaLiveFleet struct {
	at    time.Time
	buses []teisaLiveBus
}

type teisaLiveClient struct {
	baseURL    string
	user, pass string
	agencyHdr  string
	busIDs     string
	http       *http.Client
	fleet      atomic.Pointer[teisaLiveFleet]
	fails      pollFailures
	said       sameAnswers
}

var (
	teisaLiveLive   atomic.Pointer[teisaLiveClient]
	teisaLiveSource = webSource{"teisa_live:" + teisaLiveHost, upstreamBackoffConfig{Base: 30 * time.Second, Min: 15 * time.Second, Max: 10 * time.Minute}, 2 << 20}
)

func newTeisaLiveClient(baseURL, user, pass, agencyHdr, busIDs string, client *http.Client) *teisaLiveClient {
	if strings.TrimSpace(agencyHdr) == "" {
		agencyHdr = teisaDefaultAgencyID
	}
	if strings.TrimSpace(busIDs) == "" {
		busIDs = teisaDefaultBusIDs
	}
	return &teisaLiveClient{
		baseURL:   strings.TrimRight(baseURL, "/"),
		user:      user,
		pass:      pass,
		agencyHdr: strings.TrimSpace(agencyHdr),
		busIDs:    strings.TrimSpace(busIDs),
		http:      client,
		said:      sameAnswers{need: 2, age: samePlaceAge},
	}
}

func teisaResolveLine(r teisaPosRow, op *rtCatalogOp) (line string, dir int, ok bool) {
	if ref, hit := teisaLiveRoutes[strings.TrimSpace(r.RouteID)]; hit {
		return ref.line, ref.dir, true
	}
	if r.Last != nil && op != nil {
		cand := strings.TrimSpace(r.Last.LineName)
		for i := range op.Lines {
			if strings.EqualFold(op.Lines[i].Code, cand) {
				return op.Lines[i].Code, -1, true
			}
		}
	}
	return "", -1, false
}

func parseTeisaPositions(body []byte, op *rtCatalogOp, now time.Time) ([]teisaLiveBus, error) {
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil, nil
	}
	var rows []teisaPosRow
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, errors.New("unexpected answer")
	}
	var out []teisaLiveBus
	var points []LatLon
	for _, r := range rows {
		if r.Lost || r.BusID <= 0 || noPosition(r.Lat, r.Lon) {
			continue
		}
		if r.Lat < 41.6 || r.Lat > 42.6 || r.Lon < 2.0 || r.Lon > 3.4 {
			continue
		}
		at, err := time.ParseInLocation("2006-01-02 15:04:05", strings.TrimSpace(r.Time), madrid)
		if err != nil || clockAhead(at, now) || now.Sub(at) > teisaLiveMaxAge {
			continue
		}
		line, dir, ok := teisaResolveLine(r, op)
		if !ok {
			continue
		}
		id := strconv.FormatInt(r.BusID, 10)
		num := strings.TrimSpace(r.BusCode)
		if num == "" {
			num = id
		}
		var delay any
		if dm := math.Round(r.Delay / 60); dm >= -15 && dm <= 90 {
			delay = dm
		}
		b := teisaLiveBus{
			id:        "TEI_" + id,
			number:    num,
			line:      line,
			dir:       dir,
			lat:       r.Lat,
			lon:       r.Lon,
			delayMins: delay,
			start:     int32(max(0, r.Start)),
			at:        at,
		}
		if r.Bearing >= 0 && r.Bearing <= 360 {
			b.bearing, b.hasBrg = r.Bearing, true
		}
		out = append(out, b)
		points = append(points, LatLon{r.Lat, r.Lon})
	}
	if allAtOnePoint(points, now) {
		return nil, errOnePlace
	}
	return out, nil
}

func (c *teisaLiveClient) poll(ctx context.Context, now time.Time) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/buses/"+c.busIDs+"/position/"+teisaLiveWindowSec, nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.user, c.pass)
	req.Header.Set("id", c.agencyHdr)
	req.Header.Set("Accept", "application/json")
	body, err := teisaLiveSource.ask(c.http, req)
	if err != nil {
		return err
	}
	buses, err := parseTeisaPositions(body, catalogOp(teisaAgencyID), now)
	if err != nil {
		return err
	}
	said := ""
	if len(buses) > 0 {
		said = fmt.Sprint(buses)
	}
	if c.said.repeats("teisa_live", said, now) {
		return errSameAnswer
	}
	c.fleet.Store(&teisaLiveFleet{at: now, buses: buses})
	return nil
}

func (c *teisaLiveClient) step(ctx context.Context, now time.Time) time.Duration {
	rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	err := c.poll(rctx, now)
	c.fails.note(ctx, "[TEISA-GPS]", err)
	sourcesHealth.note(ctx, srcTeisaLive, err, now)
	if err != nil {
		return min(teisaLivePollEvery<<min(int(c.fails), 5), 10*time.Minute)
	}
	if f := c.fleet.Load(); f != nil && len(f.buses) > 0 {
		fixes := make([]busFix, 0, len(f.buses))
		for _, b := range f.buses {
			fixes = append(fixes, busFix{
				agencyID: teisaAgencyID, line: b.line, vehicle: b.id,
				lat: b.lat, lon: b.lon, at: b.at.Unix(), dir: b.dir, start: b.start,
			})
		}
		followBuses(ctx, fixes)
	}
	return teisaLivePollEvery
}

func (c *teisaLiveClient) live(line, direction string, now time.Time) []feedBus {
	if c == nil {
		return nil
	}
	f := c.fleet.Load()
	if f == nil || now.Sub(f.at) > teisaLiveMaxAge {
		return nil
	}
	op := catalogOp(teisaAgencyID)
	var out []feedBus
	for _, b := range f.buses {
		if (line != "" && !strings.EqualFold(b.line, line)) || now.Sub(b.at) > teisaLiveMaxAge || !onDirection(b.dir, direction) {
			continue
		}
		fb := feedBus{
			agencyID: teisaAgencyID, agencyName: "TEISA",
			id: b.id, number: b.number, line: b.line, dir: b.dir,
			lat: b.lat, lon: b.lon, bearing: b.bearing, hasBrg: b.hasBrg,
			delayMins: b.delayMins, at: b.at, seen: f.at, unofficial: true,
			source: teisaLiveSourceName, attribution: teisaLiveAttribution, color: teisaRed,
		}
		if way := profileDirection(op, b.line, b.dir); way != nil {
			fb.bearing, fb.hasBrg = ambBearingNearProfile(way, b.lat, b.lon, b.bearing, b.hasBrg), true
		}
		out = append(out, fb)
	}
	return out
}

func teisaLiveLineBuses(op *rtCatalogOp, code, direction string, now time.Time) ([]any, bool) {
	c := teisaLiveLive.Load()
	if c == nil || op == nil || op.AgencyID != teisaAgencyID {
		return nil, false
	}
	buses := c.live(code, direction, now)
	if len(buses) == 0 {
		return nil, false // fall through to girona.go predictions for L3/L4/L6/L9/L16
	}
	return feedBusesJSON(buses, op, nil, now), true
}

func teisaLiveAllVehicles(now time.Time, box *trainBox) []any {
	c := teisaLiveLive.Load()
	if c == nil {
		return nil
	}
	return feedBusesJSON(c.live("", "both", now), catalogOp(teisaAgencyID), box, now)
}

func teisaLiveVehicleCounts(now time.Time) feedVehicleCounts {
	c := teisaLiveLive.Load()
	if c == nil {
		return feedVehicleCounts{}
	}
	n := len(c.live("", "both", now))
	return feedVehicleCounts{Total: n, LiveGps: n}
}

func startTeisaLivePoller() (stop func()) {
	if os.Getenv("ARRIBO_TEISA_LIVE") != "1" || os.Getenv("ARRIBO_TEISA") != "1" || os.Getenv("ARRIBO_GTFSRT") != "1" {
		return func() {}
	}
	user, pass, ok := teisaLiveAuthPair()
	if !ok {
		log.Printf("[TEISA-GPS] ARRIBO_TEISA_LIVE=1 but TEISA_LIVE_AUTH is empty or invalid — off")
		return func() {}
	}
	c := newTeisaLiveClient(teisaLiveBaseURL, user, pass, os.Getenv("TEISA_LIVE_AGENCY_ID"), os.Getenv("TEISA_LIVE_BUS_IDS"), nodeRequestClient(teisaLiveHost, srcDataDir(), 15*time.Second))
	teisaLiveLive.Store(c)
	log.Printf("[TEISA-GPS] following live GPS positions (ARRIBO_TEISA_LIVE=1)")
	return runPoller("TEISA-GPS", 20*time.Second, func(ctx context.Context) time.Duration { return c.step(ctx, time.Now()) },
		func() { teisaLiveLive.CompareAndSwap(c, nil) })
}
