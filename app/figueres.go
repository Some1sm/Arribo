package main

// Live arrivals of the Figueres town buses (Fisersa): the page the QR sign at
// each stop opens (apps.fisersa.cat/bot, no login, no robots.txt). Asked when
// someone opens a stop; the timetable is in cataloniaurban.go.
//
//   GET parada/arribades/<stop>   [{"linia":"L1","arribada":"2 min","vehicleId":79}]
//
// "arribada" is "Now" or "N min" for a bus on its way, and "08:05 aprox." for
// later ones, which are not live: those are left to the timetable. It gives no
// positions, no trip and no direction. The page's parada/qr and parada/nfc
// calls count a scan of the sign and are never made.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	figueresHost        = "apps.fisersa.cat"
	figueresCodePrefix  = "FIG-"
	figueresAttribution = "Fisersa · Previsions del seu web (font no oficial)"
	figueresSourceName  = "fisersa_unofficial"
	figueresCacheTTL    = 20 * time.Second
	figueresMaxMinutes  = 90
)

func figueresEnabled() bool { return os.Getenv("ARRIBO_FIGUERES") == "1" }

// figueresBoard says whether a line's stops are asked at Fisersa.
func figueresBoard(agencyID, code string) bool {
	return agencyID == atmUrbanAgencyID && strings.HasPrefix(code, figueresCodePrefix) && figueresEnabled()
}

type figueresArrival struct {
	line string // of our catalogue
	at   time.Time
}

// parseFigueresArrivals keeps the buses that are on their way.
func parseFigueresArrivals(body []byte, now time.Time) ([]figueresArrival, error) {
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil, nil
	}
	var rows []struct {
		Line string `json:"linia"`
		Due  string `json:"arribada"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, errors.New("unexpected answer")
	}
	var out []figueresArrival
	for _, r := range rows {
		line := strings.TrimSpace(r.Line)
		if mins, ok := figueresMinutes(r.Due); ok && line != "" {
			out = append(out, figueresArrival{figueresCodePrefix + line, now.Add(time.Duration(mins) * time.Minute)})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	return out, nil
}

func figueresMinutes(due string) (int, bool) {
	due = strings.ToLower(strings.TrimSpace(due))
	if due == "now" {
		return 0, true
	}
	num, ok := strings.CutSuffix(due, "min")
	if !ok {
		return 0, false
	}
	mins, err := strconv.Atoi(strings.TrimSpace(num))
	return mins, err == nil && mins >= 0 && mins <= figueresMaxMinutes
}

type figueresAnswer struct {
	at   time.Time
	arrs []figueresArrival
}

// figueresClient keeps each stop's last answer: it holds all its lines, so
// opening a stop asks once.
type figueresClient struct {
	http    *http.Client
	baseURL string
	ask1    oneAtATime
	mu      sync.Mutex
	cache   map[int]figueresAnswer
}

var (
	figueresLive    = &figueresClient{ask1: make(oneAtATime, 1), http: rtHTTP, baseURL: "https://" + figueresHost + "/bot/api/", cache: map[int]figueresAnswer{}}
	figueresBackoff = upstreamBackoffConfig{Base: 30 * time.Second, Min: 15 * time.Second, Max: 10 * time.Minute}
)

func (c *figueresClient) kept(num int, now time.Time) (figueresAnswer, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	hit, ok := c.cache[num]
	return hit, ok && now.Sub(hit.at) <= figueresCacheTTL
}

func (c *figueresClient) arrivals(ctx context.Context, num int, now time.Time) (got figueresAnswer, err error) {
	if hit, ok := c.kept(num, now); ok {
		return hit, nil
	}
	defer func() { sourcesHealth.note(ctx, srcFigueres, err, now) }()
	if err := c.ask1.lock(ctx); err != nil {
		return figueresAnswer{}, err
	}
	defer c.ask1.unlock()
	if hit, ok := c.kept(num, now); ok {
		return hit, nil
	}
	if err := ctx.Err(); err != nil {
		return figueresAnswer{}, err
	}
	key := "figueres:" + figueresHost
	if upstreamGuard.inCooldown(key) {
		return figueresAnswer{}, errors.New("waiting after a failure")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"parada/arribades/"+strconv.Itoa(num), nil)
	if err != nil {
		return figueresAnswer{}, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Arribo transit observatory)")
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return figueresAnswer{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		upstreamGuard.recordResponse(key, resp, figueresBackoff)
		return figueresAnswer{}, &httpStatusError{code: resp.StatusCode}
	}
	upstreamGuard.recordSuccess(key)
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return figueresAnswer{}, err
	}
	arrs, err := parseFigueresArrivals(body, now)
	if err != nil {
		return figueresAnswer{}, err
	}
	got = figueresAnswer{at: now, arrs: arrs}
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, e := range c.cache {
		if now.Sub(e.at) > figueresCacheTTL {
			delete(c.cache, id)
		}
	}
	c.cache[num] = got
	return got, nil
}

// figueresLiveDepartures is a stop's board: the buses on their way with the
// trip of the timetable each one runs, and the timetable after them.
func figueresLiveDepartures(ctx context.Context, stop rtLineStop, code, direction string, now time.Time) *Obj {
	num, ok := figueresStops[stop.ID]
	if !ok {
		return nil
	}
	got, err := figueresLive.arrivals(ctx, num, now)
	if err != nil {
		return nil
	}
	var expected []time.Time
	for _, a := range got.arrs {
		if a.line == code && a.at.After(now.Add(-30*time.Second)) {
			expected = append(expected, a.at)
		}
	}
	if len(expected) == 0 {
		return nil
	}
	timetable := boardTimetable(ctx, atmUrbanAgencyID, code, stop.ID, direction, now)
	known := timetable
	if lineHoliday(ctx, atmUrbanAgencyID, code, serviceNoon(now)) != "" {
		known = nil
	}
	trips := matchForecasts(expected, known)
	deps := make([]any, 0, railDepShown)
	last := expected[len(expected)-1].Unix()
	for i, at := range expected {
		var trip *railDeparture
		dest := ""
		if trips[i] >= 0 {
			trip = &timetable[trips[i]]
			dest = trip.Headsign
			last = max(last, trip.DepartUnix)
		}
		deps = append(deps, predictedDeparture(figueresSourceName, at, trip, dest, direction, nil, now))
	}
	for i := range timetable {
		if d := &timetable[i]; d.DepartUnix > last+120 && len(deps) < railDepShown {
			deps = append(deps, predictedDeparture(figueresSourceName, time.Time{}, d, d.Headsign, direction, nil, now))
		}
	}
	return O(
		"stop", O("id", stop.ID, "name", stop.Name, "lat", stop.Lat, "lon", stop.Lon, "agencyId", atmUrbanAgencyID),
		"departures", deps,
		"windowMinutes", float64(railDepWindowSec/60),
		"source", figueresSourceName,
		"unofficial", true,
		"attribution", figueresAttribution,
	)
}
