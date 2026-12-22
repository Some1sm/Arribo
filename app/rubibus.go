package main

// Rubíbus: real GPS and arrival predictions from the operator's own public
// website (rubi.avanzagrupo.com, the "Temps real" list of its stop page; no
// login, robots.txt allows it). The timetable is in cataloniaurban.go.
//
//   POST /detalleparada?p_p_id=<portlet>&…_cmd=getETAS   busStopID=<stop>
//
// The answer lists the buses still to reach a stop, each with the position the
// bus has now, over the next hour and a half: the same bus comes back once per
// lap. Stop numbers are those of the GTFS without its "RUB_". A few stops
// together show the whole network (coverstops.go).
//
// The site gives neither a vehicle number nor the time of a position. A bus is
// followed from one answer to the next by line and distance, under a "GPS_" id
// of ours that the website never shows, and its age counts from when we last
// received it.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	rubibusHost        = "rubi.avanzagrupo.com"
	rubibusStopPrefix  = "RUB_"
	rubibusAttribution = "Rubíbus (Avanza) · Posició GPS i previsions del seu web (font no oficial)"
	rubibusSourceName  = "rubibus_gps_unofficial"
	rubibusMaxStops    = 12
	rubibusMinGain     = 0.1
	rubibusPollGap     = 4 * time.Second
	rubibusIdleGap     = 5 * time.Minute // after a whole round without buses
	rubibusCacheTTL    = 20 * time.Second
	rubibusBusMaxAge   = 3 * time.Minute
	rubibusStillMax    = 45 * time.Minute // unmoved for longer: a position nobody updates
	rubibusDelayAhead  = 15 * time.Minute // delays are read off buses about to arrive
	rubibusPortletAge  = time.Hour
)

var rubibusOperator = rubibusOperatorInfo()

func rubibusEnabled() bool { return os.Getenv("ARRIBO_RUBIBUS") == "1" }

func rubibusOperatorInfo() operatorInfo {
	info := operatorInfo{
		ID: rubibusAgencyID, Name: "Rubíbus", ShortName: "Rubí",
		Mode: "bus", Tier: "timetable", Method: "timetable",
		Source: "Recorreguts i horaris oficials GTFS de Rubíbus via ATM/T-mobilitat (NAP 2059).",
	}
	if rubibusEnabled() {
		info.Tier, info.Method = "measured", "operator_gps"
		info.Source = "Posició GPS i previsions de pas publicades pel web de Rubíbus, rubi.avanzagrupo.com (font no oficial); recorreguts i horaris oficials GTFS via ATM/T-mobilitat (NAP 2059)."
	}
	return info
}

func rubibusLineAttribution() string {
	if rubibusEnabled() {
		return rubibusAttribution + " · Dades GTFS ATM/T-mobilitat (NAP 2059)"
	}
	return "Rubíbus · Dades GTFS ATM/T-mobilitat (NAP 2059)"
}

// rubibusArrival is one bus due at the stop asked for. HasPos is false when the
// site has no position for it: then it is a timetable entry, not a live bus.
type rubibusArrival struct {
	Line, Dest string
	Lat, Lon   float64
	HasPos     bool
	At         time.Time
}

// parseRubibusETAs reads an answer. The site sends an empty one for a stop
// without buses.
func parseRubibusETAs(body []byte, now time.Time) ([]rubibusArrival, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, nil
	}
	var outer struct {
		Rows *string `json:"jsontraffics2"`
	}
	if err := json.Unmarshal(body, &outer); err != nil {
		return nil, err
	}
	if outer.Rows == nil {
		return nil, errors.New("no arrivals field")
	}
	if strings.TrimSpace(*outer.Rows) == "" {
		return nil, nil
	}
	var rows []struct {
		Line    string   `json:"idBusSAE"`
		Dest    string   `json:"desArrivalBusStop"`
		Lat     string   `json:"latitude"`
		Lon     string   `json:"longitude"`
		At      string   `json:"arrivalTime"`
		Minutes *float64 `json:"minutesArrive"`
	}
	if err := json.Unmarshal([]byte(*outer.Rows), &rows); err != nil {
		return nil, err
	}
	out := make([]rubibusArrival, 0, len(rows))
	for _, r := range rows {
		a := rubibusArrival{Line: strings.TrimSpace(r.Line), Dest: strings.TrimSpace(r.Dest)}
		if a.Line == "" || r.Minutes == nil || *r.Minutes < -1 || *r.Minutes > 180 {
			continue
		}
		a.At = rubibusClock(r.At, now.Add(time.Duration(*r.Minutes)*time.Minute))
		lat, e1 := strconv.ParseFloat(strings.TrimSpace(r.Lat), 64)
		lon, e2 := strconv.ParseFloat(strings.TrimSpace(r.Lon), 64)
		// Rubí and around: anything else is a receiver without a fix.
		if e1 == nil && e2 == nil && haversineKm(lat, lon, 41.4925, 2.0326) < 15 {
			a.Lat, a.Lon, a.HasPos = lat, lon, true
		}
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out, nil
}

// rubibusClock places a "HH:MM:SS" on the day that brings it closest to the
// time the minutes say, which also settles midnight; without one, the minutes.
func rubibusClock(hms string, about time.Time) time.Time {
	t, err := time.Parse("15:04:05", strings.TrimSpace(hms))
	if err != nil {
		return about
	}
	day := about.In(madrid)
	best := about
	bestOff := 10 * time.Minute
	for d := -1; d <= 1; d++ {
		c := time.Date(day.Year(), day.Month(), day.Day()+d, t.Hour(), t.Minute(), t.Second(), 0, madrid)
		if off := c.Sub(about).Abs(); off < bestOff {
			best, bestOff = c, off
		}
	}
	return best
}

// ---- the buses ----

type rubibusBus struct {
	id       string
	line     string
	dir      int // -1 unknown
	lat, lon float64
	seenAt   time.Time
	movedAt  time.Time
	bearing  float64
	hasBrg   bool
	due      map[string]time.Time // stop asked -> when the bus reaches it
	dueDir   map[string]int
}

type rubibusTracker struct {
	mu     sync.Mutex
	buses  []*rubibusBus
	serial int
}

// observe takes one stop's answer and returns, per arrival, the bus it is.
func (t *rubibusTracker) observe(op *rtCatalogOp, stopID string, arrs []rubibusArrival, now time.Time) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	kept := t.buses[:0]
	for _, b := range t.buses {
		if now.Sub(b.seenAt) <= rubibusBusMaxAge {
			kept = append(kept, b)
		}
	}
	clear(t.buses[len(kept):])
	t.buses = kept

	// One position is one bus, however many laps are listed.
	type sighting struct {
		first rubibusArrival
		rows  []int
		bus   *rubibusBus
	}
	var seen []*sighting
	byPos := map[string]*sighting{}
	for i, a := range arrs {
		if !a.HasPos {
			continue
		}
		key := a.Line + "|" + fmtCoordKey(a.Lat, a.Lon)
		s := byPos[key]
		if s == nil {
			s = &sighting{first: a}
			byPos[key] = s
			seen = append(seen, s)
		}
		s.rows = append(s.rows, i)
	}

	type pair struct {
		s    *sighting
		b    *rubibusBus
		cost float64
	}
	var pairs []pair
	for _, s := range seen {
		for _, b := range t.buses {
			if b.line != s.first.Line {
				continue
			}
			km := haversineKm(b.lat, b.lon, s.first.Lat, s.first.Lon)
			if km > 0.3+now.Sub(b.seenAt).Seconds()*0.0167 { // 60 km/h
				continue
			}
			// Two buses that cross are told apart by when they were due here.
			if was, ok := b.due[stopID]; ok && was.Sub(s.first.At).Abs() > 6*time.Minute {
				km++
			}
			pairs = append(pairs, pair{s, b, km})
		}
	}
	sort.SliceStable(pairs, func(i, j int) bool { return pairs[i].cost < pairs[j].cost })
	taken := map[*rubibusBus]bool{}
	for _, p := range pairs {
		if p.s.bus == nil && !taken[p.b] {
			p.s.bus, taken[p.b] = p.b, true
		}
	}

	ids := make([]string, len(arrs))
	for _, s := range seen {
		a, b := s.first, s.bus
		if b == nil {
			t.serial++
			b = &rubibusBus{
				id: fmt.Sprintf("GPS_%s_%d", a.Line, t.serial), line: a.Line, dir: -1,
				lat: a.Lat, lon: a.Lon, movedAt: now,
				due: map[string]time.Time{}, dueDir: map[string]int{},
			}
			t.buses = append(t.buses, b)
		}
		if haversineKm(b.lat, b.lon, a.Lat, a.Lon) > 0.015 {
			b.bearing, b.hasBrg = bearing(b.lat, b.lon, a.Lat, a.Lon), true
			b.lat, b.lon, b.movedAt = a.Lat, a.Lon, now
		}
		b.seenAt = now
		b.due[stopID] = a.At
		b.dueDir[stopID] = rubibusDirection(op, a.Line, stopID, a.Dest)
		b.dir = rubibusHeading(op, b, b.direction(now))
		for _, i := range s.rows {
			ids[i] = b.id
		}
	}
	return ids
}

// direction is that of the first of the stops asked the bus will reach: they
// are near the end of each way, so the other way's comes after the turn.
func (b *rubibusBus) direction(now time.Time) int {
	dir, first := b.dir, time.Time{}
	for stop, at := range b.due {
		if at.Before(now.Add(-time.Minute)) {
			delete(b.due, stop)
			delete(b.dueDir, stop)
			continue
		}
		if d := b.dueDir[stop]; d >= 0 && (first.IsZero() || at.Before(first)) {
			dir, first = d, at
		}
	}
	return dir
}

// rubibusHeading corrects the direction of a bus past the last stop asked, which
// is listed for the way back already: it still drives along this one.
func rubibusHeading(op *rtCatalogOp, b *rubibusBus, dir int) int {
	if op == nil || !b.hasBrg || dir < 0 || op.Profiles[b.line] == nil {
		return dir
	}
	ways := op.Profiles[b.line].Directions
	against, along := false, -1
	for i := range ways {
		off := movAngleDiff(b.bearing, ambBearingNearProfile(&ways[i], b.lat, b.lon, b.bearing, true))
		if ways[i].DirectionID == dir {
			against = off > 120
		} else if off < 45 {
			along = ways[i].DirectionID
		}
	}
	if against && along >= 0 {
		return along
	}
	return dir
}

func rubibusDirection(op *rtCatalogOp, line, stopID, dest string) int {
	if op == nil {
		return -1
	}
	return resolveProfileLiveDelayDirection(op.Profiles[line], stopID, dest)
}

// list returns the buses with a position worth showing.
func (t *rubibusTracker) list(now time.Time) []rubibusBus {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]rubibusBus, 0, len(t.buses))
	for _, b := range t.buses {
		if now.Sub(b.seenAt) <= rubibusBusMaxAge && now.Sub(b.movedAt) <= rubibusStillMax {
			c := *b
			c.due, c.dueDir = nil, nil
			out = append(out, c)
		}
	}
	return out
}

// ---- the website ----

type rubibusCached struct {
	at   time.Time
	arrs []rubibusArrival
	bus  []string
}

type rubibusClient struct {
	baseURL string
	http    *http.Client
	tracker rubibusTracker

	mu        sync.Mutex
	cache     map[string]rubibusCached
	portlet   string // the id the site gave the stop page's block
	portletAt time.Time
}

var (
	rubibusLive    atomic.Pointer[rubibusClient]
	rubibusBackoff = upstreamBackoffConfig{Base: 30 * time.Second, Min: 15 * time.Second, Max: 10 * time.Minute}
	// The site refuses a block it does not know: the page may have a new one.
	errRubibusBlock  = errors.New("HTTP 403")
	rubibusPortletRe = regexp.MustCompile(`com_ado_portlet_parada_AdoParadaPortlet_INSTANCE_[A-Za-z0-9]+`)
)

func newRubibusClient(baseURL string, client *http.Client) *rubibusClient {
	return &rubibusClient{
		baseURL: baseURL, http: client, cache: map[string]rubibusCached{},
		portlet: "com_ado_portlet_parada_AdoParadaPortlet_INSTANCE_xnK9SGISOVAB",
	}
}

func rubibusCatalog() *rtCatalogOp {
	if v, ok := rtCatalog.Load(rubibusAgencyID); ok {
		return v.(*rtCatalogOp)
	}
	return nil
}

func (c *rubibusClient) do(req *http.Request) ([]byte, error) {
	key := "rubibus:" + rubibusHost
	if upstreamGuard.inCooldown(key) {
		return nil, errors.New("waiting after a failure")
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Arribo transit observatory)")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden {
		return nil, errRubibusBlock
	}
	if resp.StatusCode != http.StatusOK {
		upstreamGuard.recordResponse(key, resp, rubibusBackoff)
		return nil, &httpStatusError{code: resp.StatusCode}
	}
	upstreamGuard.recordSuccess(key)
	return io.ReadAll(io.LimitReader(resp.Body, 2<<20))
}

// stopArrivals asks for one stop, or returns the answer of the last seconds.
func (c *rubibusClient) stopArrivals(ctx context.Context, stopID string, now time.Time) (rubibusCached, error) {
	num := strings.TrimPrefix(stopID, rubibusStopPrefix)
	if n, err := strconv.Atoi(num); err != nil || n <= 0 {
		return rubibusCached{}, errors.New("not a stop number")
	}
	c.mu.Lock()
	hit, ok := c.cache[stopID]
	portlet := c.portlet
	c.mu.Unlock()
	if ok && now.Sub(hit.at) <= rubibusCacheTTL {
		return hit, nil
	}
	body, err := c.askETAs(ctx, portlet, num)
	if errors.Is(err, errRubibusBlock) {
		if !c.refreshPortlet(ctx, num, portlet, now) {
			upstreamGuard.recordFailure("rubibus:"+rubibusHost, http.StatusForbidden, "", rubibusBackoff)
			return rubibusCached{}, err
		}
		c.mu.Lock()
		portlet = c.portlet
		c.mu.Unlock()
		body, err = c.askETAs(ctx, portlet, num)
	}
	if err != nil {
		return rubibusCached{}, err
	}
	arrs, err := parseRubibusETAs(body, now)
	if err != nil {
		return rubibusCached{}, errors.New("unexpected answer")
	}
	got := rubibusCached{at: now, arrs: arrs, bus: c.tracker.observe(rubibusCatalog(), stopID, arrs, now)}
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, e := range c.cache {
		if now.Sub(e.at) > rubibusCacheTTL {
			delete(c.cache, id)
		}
	}
	c.cache[stopID] = got
	return got, nil
}

func (c *rubibusClient) askETAs(ctx context.Context, portlet, num string) ([]byte, error) {
	q := url.Values{
		"p_p_id": {portlet}, "p_p_lifecycle": {"2"}, "p_p_state": {"normal"}, "p_p_mode": {"view"},
		"p_p_cacheability": {"cacheLevelPage"}, "_" + portlet + "_cmd": {"getETAS"},
	}
	form := url.Values{"_" + portlet + "_busStopID": {num}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/detalleparada?"+q.Encode(), strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	req.Header.Set("Accept", "application/json")
	return c.do(req)
}

// refreshPortlet reads the block's id off the stop page, at most once an hour.
func (c *rubibusClient) refreshPortlet(ctx context.Context, num, had string, now time.Time) bool {
	c.mu.Lock()
	if c.portlet != had {
		c.mu.Unlock()
		return true
	}
	if !c.portletAt.IsZero() && now.Sub(c.portletAt) < rubibusPortletAge {
		c.mu.Unlock()
		return false
	}
	c.portletAt = now
	c.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/detalleparada?busStop="+num, nil)
	if err != nil {
		return false
	}
	page, err := c.do(req)
	if err != nil {
		return false
	}
	id := rubibusPortletRe.FindString(string(page))
	if id == "" || id == had {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.portlet = id
	return true
}

// ---- the poller ----

func startRubibusPoller() (stop func()) {
	if !rubibusEnabled() || os.Getenv("ARRIBO_CATALONIA_URBAN") != "1" {
		return func() {}
	}
	c := newRubibusClient("https://"+rubibusHost, nodeRequestClient(rubibusHost, srcDataDir(), 12*time.Second))
	rubibusLive.Store(c)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if sleepWithContext(ctx, 10*time.Second) {
			c.run(ctx)
		}
	}()
	log.Printf("[Rubíbus] following the buses (ARRIBO_RUBIBUS=1, font no oficial)")
	return func() {
		rubibusLive.CompareAndSwap(c, nil)
		cancel()
		<-done
	}
}

func (c *rubibusClient) run(ctx context.Context) {
	var stops []coverStop
	var from *rtCatalogOp
	fails := 0
	for {
		op := rubibusCatalog()
		if op != from {
			from = op
			stops = pickCoverStops(op, func(string) bool { return true }, rubibusMaxStops, rubibusMinGain)
			log.Printf("[Rubíbus] asking about %d stops", len(stops))
		}
		for _, st := range stops {
			ok := false
			recoverRun("Rubíbus", func() {
				rctx, rcancel := context.WithTimeout(ctx, 20*time.Second)
				defer rcancel()
				now := time.Now()
				got, err := c.stopArrivals(rctx, st.stopID, now)
				if err != nil {
					if fails++; fails == 5 || fails%200 == 0 {
						log.Printf("[Rubíbus] %d requests failed in a row: %s", fails, movErrText(err))
					}
					return
				}
				ok, fails = true, 0
				c.recordDelays(rctx, op, st, got.arrs, now)
			})
			gap := rubibusPollGap
			if !ok {
				gap = min(rubibusPollGap<<min(fails, 6), rubibusIdleGap)
			}
			if !sleepWithContext(ctx, gap) {
				return
			}
		}
		live := c.tracker.list(time.Now())
		c.noteSpeeds(ctx, live)
		if len(live) == 0 && !sleepWithContext(ctx, rubibusIdleGap) {
			return
		}
	}
}

// recordDelays compares the next bus of each line with the timetable.
func (c *rubibusClient) recordDelays(ctx context.Context, op *rtCatalogOp, st coverStop, arrs []rubibusArrival, now time.Time) {
	done := map[string]bool{}
	for _, a := range arrs {
		if !a.HasPos || a.At.Sub(now) > rubibusDelayAhead {
			continue
		}
		dir := rubibusDirection(op, a.Line, st.stopID, a.Dest)
		if key := liveDelayDedupKey(a.Line, dir, a.Dest); !done[key] {
			done[key] = true
			recordScheduleLiveDelayWithHeadsign(ctx, rubibusAgencyID, a.Line, st.stopID, st.stopName, dir, a.Dest, a.At, now)
		}
	}
}

func (c *rubibusClient) noteSpeeds(ctx context.Context, buses []rubibusBus) {
	fixes := make([]busFix, 0, len(buses))
	for _, b := range buses {
		fixes = append(fixes, busFix{rubibusAgencyID, b.line, b.id, b.lat, b.lon, b.seenAt.Unix()})
	}
	busSpeedsLive.Load().observe(ctx, fixes)
}

// ---- what the website shows ----

func (b *rubibusBus) toJSON(op *rtCatalogOp, now time.Time) *Obj {
	route := rtRoute{Code: b.line}
	var way *rtLineDirection
	if op != nil {
		for _, r := range op.Lines {
			if r.Code == b.line {
				route = r
			}
		}
		if prof := op.Profiles[b.line]; prof != nil {
			for i := range prof.Directions {
				if prof.Directions[i].DirectionID == b.dir {
					way = &prof.Directions[i]
				}
			}
		}
	}
	color, ink := route.Color, route.TextColor
	if color == "" {
		color = "#007a5a"
	}
	if ink == "" {
		ink = "#FFFFFF"
	}
	var dir, dest any
	brg := any(nil)
	if b.hasBrg {
		brg = jsRound(b.bearing)
	}
	if way != nil {
		dir, dest = strconv.Itoa(b.dir), strOrNil(way.Headsign)
		brg = jsRound(ambBearingNearProfile(way, b.lat, b.lon, b.bearing, b.hasBrg))
	}
	ref := rubibusAgencyID + ":" + b.line
	lat, lon := jsRound(b.lat*1e6)/1e6, jsRound(b.lon*1e6)/1e6
	age := math.Round(math.Max(0, now.Sub(b.seenAt).Seconds()))
	return O(
		"id", rubibusAgencyID+":"+b.id,
		"agencyId", rubibusAgencyID,
		"agency", rubibusOperator.Name,
		"mode", "bus",
		"vehicleId", b.id,
		"vehicleRef", nil,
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
		"stopName", nil,
		"toStop", nil,
		"currentStatus", "IN_TRANSIT_TO",
		"isEstimated", false,
		"isRealTime", true,
		"isTheoretical", false,
		"isGhostVehicle", false,
		"unofficial", true,
		"positionSource", rubibusSourceName,
		"observedAt", float64(b.seenAt.UnixMilli()),
		"predictionAgeSec", age,
		"ageSec", age,
		"delayMins", nil,
		"delayMinutes", nil,
		"delayStatus", "unknown",
		"delayBadgeText", nil,
		"stale", false,
		"attribution", rubibusAttribution,
	)
}

func rubibusLineBuses(op *rtCatalogOp, code, direction string, now time.Time) []any {
	out := []any{}
	c := rubibusLive.Load()
	if c == nil {
		return out
	}
	for _, b := range c.tracker.list(now) {
		if b.line == code && (direction == "both" || direction == "" || direction == strconv.Itoa(b.dir)) {
			out = append(out, b.toJSON(op, now))
		}
	}
	return out
}

func rubibusAllVehicles(now time.Time, box *trainBox) []any {
	c := rubibusLive.Load()
	if c == nil {
		return nil
	}
	op := rubibusCatalog()
	var out []any
	for _, b := range c.tracker.list(now) {
		if box.has(b.lat, b.lon) {
			out = append(out, b.toJSON(op, now))
		}
	}
	return out
}

func rubibusVehicleCounts(now time.Time) feedVehicleCounts {
	c := rubibusLive.Load()
	if c == nil {
		return feedVehicleCounts{}
	}
	n := len(c.tracker.list(now))
	return feedVehicleCounts{Total: n, LiveGps: n}
}

// rubibusLiveDepartures is a stop's board: the predicted buses against the
// timetable, then the timetable from where the predictions end. nil leaves the
// caller with the timetable alone.
func rubibusLiveDepartures(ctx context.Context, stop rtLineStop, code, direction string, now time.Time) *Obj {
	c := rubibusLive.Load()
	if c == nil {
		return nil
	}
	got, err := c.stopArrivals(ctx, stop.ID, now)
	if err != nil {
		return nil
	}
	op := rubibusCatalog()
	var arrs []rubibusArrival
	var expected []time.Time
	var buses []string
	for i, a := range got.arrs {
		dir := rubibusDirection(op, a.Line, stop.ID, a.Dest)
		if a.Line != code || !a.HasPos || a.At.Before(now.Add(-30*time.Second)) ||
			(dir >= 0 && (direction == "0" || direction == "1") && strconv.Itoa(dir) != direction) {
			continue
		}
		arrs, expected, buses = append(arrs, a), append(expected, a.At), append(buses, got.bus[i])
	}
	if len(arrs) == 0 {
		return nil
	}
	var timetable []railDeparture
	if tt, err := sharedRailTT.get(rubibusAgencyID); err == nil && tt != nil {
		dir := -1
		if direction == "0" || direction == "1" {
			dir = int(direction[0] - '0')
		}
		if list, expired, err := tt.departuresWithStatus(ctx, code, stop.ID, dir, now); err == nil && !expired {
			timetable = list
		}
	}
	trips := matchForecasts(expected, timetable)
	deps := make([]any, 0, len(arrs))
	last := expected[len(expected)-1].Unix()
	for i, a := range arrs {
		var trip *railDeparture
		if trips[i] >= 0 {
			trip = &timetable[trips[i]]
			last = max(last, trip.DepartUnix)
		}
		deps = append(deps, rubibusDeparture(a.At, trip, a.Dest, direction, strOrNil(buses[i]), now))
	}
	for i := range timetable {
		if d := &timetable[i]; d.DepartUnix > last+120 && len(deps) < railDepShown {
			deps = append(deps, rubibusDeparture(time.Time{}, d, d.Headsign, direction, nil, now))
		}
	}
	return O(
		"stop", O("id", stop.ID, "name", stop.Name, "lat", stop.Lat, "lon", stop.Lon, "agencyId", rubibusAgencyID),
		"departures", deps,
		"windowMinutes", float64(railDepWindowSec/60),
		"source", rubibusSourceName,
		"unofficial", true,
		"attribution", rubibusAttribution,
	)
}

// rubibusDeparture is one row of the board; a zero expected time is a trip of
// the timetable nothing is predicted for.
func rubibusDeparture(expected time.Time, trip *railDeparture, dest, direction string, bus any, now time.Time) *Obj {
	live := !expected.IsZero()
	aimed := expected
	var tripID, delay any
	status, badge, source := "live", "Previsió", rubibusSourceName
	if trip != nil {
		aimed, tripID, source = time.Unix(trip.DepartUnix, 0), strOrNil(trip.TripID), "timetable"
		if live {
			mins := math.Round(expected.Sub(aimed).Minutes())
			delay = mins
			status, badge = busDelayLabel(mins)
		} else {
			expected, status, badge = aimed, "unknown", "Horari teòric"
		}
	}
	return O(
		"tripId", tripID,
		"vehicleId", bus,
		"destination", strOrNil(dest),
		"direction", strOrNil(direction),
		"departureTime", expected.In(madrid).Format("15:04"),
		"scheduledTime", aimed.In(madrid).Format("15:04"),
		"aimedIso", isoString(aimed.UnixMilli()),
		"expectedIso", isoString(expected.UnixMilli()),
		"minutesAway", math.Floor(math.Max(0, expected.Sub(now).Seconds())/60),
		"delayMins", delay,
		"delayMinutes", delay,
		"delayStatus", status,
		"delayBadgeText", badge,
		"delaySource", source,
		"delayDiscarded", false,
		"isRealTime", live,
		"isEstimated", false,
		"isTheoretical", !live,
		"isCancelled", false,
		"unofficial", live,
		"platform", nil,
		"platformSource", nil,
		"platformChanged", false,
		"scheduledPlatform", nil,
	)
}
