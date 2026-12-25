package main

// TUS Sabadell (Transports Urbans de Sabadell): live stop predictions and
// estimated vehicle positions from servicesdkr.mybusmanage.com. Static
// timetables are loaded from Spain NAP 2059 (cataloniaurban.go).
//
// Credentials are supplied exclusively through TUS_AUTH ("user:pass") and never
// committed. Opt-in with ARRIBO_TUS=1 (requires ARRIBO_CATALONIA_URBAN=1 and
// TUS_AUTH).

import (
	"context"
	"encoding/json"
	"errors"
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
	tusHost        = "servicesdkr.mybusmanage.com"
	tusBaseURL     = "https://" + tusHost
	tusAttribution = "TUS Sabadell · Previsions en temps real"
	tusSourceName  = "tus_predictions"
	tusMaxStops    = 14
	tusMinGain     = 0.1
	tusRequestGap  = 4 * time.Second
	tusLiveEvery   = time.Minute
	tusQuietEvery  = 8 * time.Minute
	tusLiveFor     = 20 * time.Minute
	tusAnswerAge   = 4 * time.Minute
	tusBoardTTL    = 20 * time.Second
	tusMaxAhead    = 30 * 60
	tusColor       = "#E2001A"
)

func tusAuthPair() (user, pass string, ok bool) {
	return splitBasicAuthEnv("TUS_AUTH")
}

func tusEnabled() bool {
	_, _, ok := tusAuthPair()
	return os.Getenv("ARRIBO_TUS") == "1" &&
		os.Getenv("ARRIBO_CATALONIA_URBAN") == "1" && ok
}

func tusSabadellOperatorInfo() operatorInfo {
	info := operatorInfo{
		ID: tusSabadellAgencyID, Name: "TUS Sabadell", ShortName: "Sabadell",
		Mode: "bus", Tier: "timetable", Method: "timetable",
		Source: "Recorreguts i horaris oficials GTFS de TUS Sabadell via ATM/T-mobilitat (NAP 2059).",
	}
	if tusEnabled() {
		info.Tier, info.Method = "predicted", "operator_prediction"
		info.Source = "Previsions de pas i posicions estimades en temps real de TUS Sabadell; recorreguts i horaris oficials GTFS via ATM/T-mobilitat (NAP 2059)."
	}
	return info
}

func tusLineAttribution() string {
	if tusEnabled() {
		return tusAttribution + " · Dades GTFS ATM/T-mobilitat (NAP 2059)"
	}
	return "TUS Sabadell · Dades GTFS ATM/T-mobilitat (NAP 2059)"
}

func splitBasicAuthEnv(envName string) (user, pass string, ok bool) {
	raw := strings.TrimSpace(os.Getenv(envName))
	if raw == "" {
		return "", "", false
	}
	u, p, has := strings.Cut(raw, ":")
	if !has || u == "" || p == "" {
		return "", "", false
	}
	return u, p, true
}

func tusStopCode(stopID, stopCode string) string {
	for _, s := range []string{stopCode, stopID} {
		s = strings.TrimSpace(s)
		s = strings.TrimPrefix(s, "TUS_")
		if s != "" {
			return s
		}
	}
	return ""
}

type tusDepRow struct {
	Line       string     `json:"lineName"`
	LineCode   string     `json:"lineCode"`
	Asked      string     `json:"timeStamp"`
	InSec      monbusTime `json:"departureTime"`
	Theoric    monbusTime `json:"theoricTime"`
	Start      monbusTime `json:"tripStart"`
	Online     bool       `json:"online"`
	Number     string     `json:"vehicleCode"`
	VehicleID  string     `json:"vehicleId"`
	GTFSTripID string     `json:"GTFSTripId"`
	Dest       string     `json:"routeDest"`
}

type tusSeen struct {
	line, number, gtfsTrip, dest string
	start                        int64
	day                          time.Time
	theoric, at                  int64
}

func parseTusDepartures(body []byte, now time.Time) ([]tusSeen, error) {
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil, nil
	}
	var answer struct {
		Rows []tusDepRow `json:"departureTimes"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, errors.New("unexpected answer")
	}
	var out []tusSeen
	for _, r := range answer.Rows {
		line := strings.TrimSpace(r.Line)
		if !r.Online || line == "" || r.InSec < 0 || r.InSec > 3*3600 {
			continue
		}
		asked, err := time.ParseInLocation("2006-01-02 15:04:05", r.Asked, madrid)
		if err != nil {
			asked = now
		} else if asked.Sub(now).Abs() > 10*time.Minute {
			continue
		}
		var day time.Time
		if r.Theoric > 0 && r.Start >= 0 {
			theoric := time.Unix(int64(r.Theoric), 0).In(madrid)
			day = gtfsServiceDayRefDate(theoric.Year(), theoric.Month(), theoric.Day())
			if day.Unix()+int64(r.Start) > theoric.Unix() {
				prev := theoric.AddDate(0, 0, -1)
				day = gtfsServiceDayRefDate(prev.Year(), prev.Month(), prev.Day())
			}
		}
		num := strings.TrimSpace(r.Number)
		if num == "" {
			num = strings.TrimSpace(r.VehicleID)
		}
		out = append(out, tusSeen{
			line:     line,
			number:   num,
			gtfsTrip: strings.TrimSpace(r.GTFSTripID),
			dest:     strings.TrimSpace(r.Dest),
			start:    int64(r.Start),
			day:      day,
			theoric:  int64(r.Theoric),
			at:       asked.Unix() + int64(r.InSec),
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].at < out[j].at })
	return out, nil
}

type tusHub struct {
	stopID, stopCode, stopName string
	at, liveAt, failed         time.Time
	seen                       []tusSeen
}

type tusBoard struct {
	at   time.Time
	seen []tusSeen
}

func (b tusBoard) when() time.Time { return b.at }

type tusSnapshot struct {
	at   time.Time
	runs []tripRun
}

func (s *tusSnapshot) fresh(now time.Time) bool {
	return s != nil && now.Sub(s.at) <= tusAnswerAge
}

type tusClient struct {
	baseURL    string
	user, pass string
	http       *http.Client
	boards     *answers[tusBoard]
	fails      pollFailures

	mu    sync.Mutex
	hubs  []tusHub
	book  tripBook
	found map[string][]string
	snap  atomic.Pointer[tusSnapshot]
}

var (
	tusLive   atomic.Pointer[tusClient]
	tusSource = webSource{"tus:" + tusHost, upstreamBackoffConfig{Base: 30 * time.Second, Min: 15 * time.Second, Max: 10 * time.Minute}, 2 << 20}
)

func newTusClient(baseURL, user, pass string, client *http.Client) *tusClient {
	return &tusClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		user:    user,
		pass:    pass,
		http:    client,
		boards:  newAnswers[tusBoard](tusBoardTTL, 256),
	}
}

func (c *tusClient) fetchStop(ctx context.Context, stopCode string, now time.Time) ([]tusSeen, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/getdeparturetimes/"+url.PathEscape(stopCode), nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(c.user, c.pass)
	req.Header.Set("Accept", "application/json")
	body, err := tusSource.ask(c.http, req)
	if err != nil {
		return nil, err
	}
	return parseTusDepartures(body, now)
}

func (c *tusClient) ensureHubs(op *rtCatalogOp) bool {
	if len(c.hubs) > 0 {
		return true
	}
	if op == nil {
		return false
	}
	stops := pickCoverStops(op, func(string) bool { return true }, tusMaxStops, tusMinGain)
	if len(stops) == 0 {
		return false
	}
	// Resolve stop_code from catalog when available; fall back to stripped stop_id.
	codes := map[string]string{}
	for _, prof := range op.Profiles {
		for _, d := range prof.Directions {
			for _, st := range d.Stops {
				if st.StopCode != "" {
					codes[st.ID] = st.StopCode
				}
			}
		}
	}
	for _, cs := range stops {
		code := tusStopCode(cs.stopID, codes[cs.stopID])
		if code == "" {
			continue
		}
		c.hubs = append(c.hubs, tusHub{stopID: cs.stopID, stopCode: code, stopName: cs.stopName})
	}
	return len(c.hubs) > 0
}

func (c *tusClient) due(now time.Time) (idx int, wait time.Duration) {
	wait = tusQuietEvery
	for i := range c.hubs {
		h := &c.hubs[i]
		every := tusQuietEvery
		if now.Sub(h.liveAt) <= tusLiveFor {
			every = tusLiveEvery
		}
		tried := h.at
		if h.failed.After(tried) {
			tried = h.failed
		}
		if left := tried.Add(every).Sub(now); left < wait {
			idx, wait = i, left
		}
	}
	return idx, wait
}

func (c *tusClient) tripsAt(ctx context.Context, line string, day time.Time, start int64) ([]string, error) {
	date := day.Add(12 * time.Hour).In(madrid)
	ymd := date.Format("20060102")
	key := line + "|" + ymd + "|" + strconv.FormatInt(start, 10)
	if ids, ok := c.found[key]; ok {
		return ids, nil
	}
	rows, err := c.book.tt.db.QueryContext(ctx, `SELECT t.trip_id FROM routes r JOIN trips t ON t.route_id = r.route_id
		 WHERE UPPER(r.short_name) = UPPER(?1) AND t.service_id IN (
		    SELECT service_id FROM calendar WHERE start_date <= ?2 AND end_date >= ?2 AND `+gtfsWeekdayColumn[date.Weekday()]+` = 1
		    UNION SELECT service_id FROM calendar_dates WHERE date = ?2 AND exception_type = 1
		    EXCEPT SELECT service_id FROM calendar_dates WHERE date = ?2 AND exception_type = 2)
		   AND (SELECT COALESCE(st.departure_sec, st.arrival_sec) FROM stop_times st WHERE st.trip_id = t.trip_id ORDER BY st.stop_sequence LIMIT 1) BETWEEN ?3 - 60 AND ?3 + 60
		 ORDER BY t.trip_id`, line, ymd, start)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if c.found == nil || len(c.found) > 5000 {
		c.found = map[string][]string{}
	}
	c.found[key] = ids
	return ids, nil
}

func (c *tusClient) rebuild(ctx context.Context, tt *rtTimetable, now time.Time) error {
	if c.book.tt != tt {
		clear(c.found)
	}
	c.book.use(tt)
	snap := &tusSnapshot{}
	type sighting struct {
		call  tripCall
		asked time.Time
	}
	calls := map[string][]sighting{}
	runs := map[string]*tripRun{}
	for i := range c.hubs {
		h := &c.hubs[i]
		if now.Sub(h.at) > tusAnswerAge {
			continue
		}
		if h.at.After(snap.at) {
			snap.at = h.at
		}
		site := monbusStop{code: h.stopCode, name: h.stopName}
		for _, s := range h.seen {
			if s.day.IsZero() || s.theoric <= 0 {
				continue
			}
			ms := monbusSeen{line: s.line, number: s.number, start: s.start, day: s.day, theoric: s.theoric, at: s.at}
			var trip *plannedTrip
			var call tripCall
			// Try exact GTFSTripId first (with and without TUS_ prefix), then fall back to start-time lookup.
			for _, cand := range []string{s.gtfsTrip, "TUS_" + s.gtfsTrip} {
				if cand == "" || cand == "TUS_" {
					continue
				}
				t, err := c.book.trip(ctx, cand)
				if err != nil {
					return err
				}
				if t != nil {
					trip = t
					call, _ = t.callAt(site, ms)
					break
				}
			}
			if trip == nil {
				ids, err := c.tripsAt(ctx, s.line, s.day, s.start)
				if err != nil {
					return err
				}
				best := -1.0
				for _, id := range ids {
					t, err := c.book.trip(ctx, id)
					if err != nil {
						return err
					}
					if t == nil {
						continue
					}
					if at, share := t.callAt(site, ms); share > best {
						trip, call, best = t, at, share
					}
				}
				if trip == nil || (len(ids) > 1 && best == 0) {
					continue
				}
			}
			run := runs[trip.id]
			if run == nil {
				run = &tripRun{trip: trip, dayRef: s.day.Unix(), maxAhead: tusMaxAhead, number: s.number}
				runs[trip.id] = run
			}
			if h.at.After(run.at) {
				run.at, run.number = h.at, s.number
			}
			calls[trip.id] = append(calls[trip.id], sighting{call, h.at})
		}
	}
	used := make(map[string]bool, len(runs))
	ids := make([]string, 0, len(runs))
	for id := range runs {
		used[id], ids = true, append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		run, list := runs[id], calls[id]
		sort.SliceStable(list, func(i, j int) bool { return list[i].asked.After(list[j].asked) })
		for _, s := range list {
			fits := true
			for _, had := range run.calls {
				if s.call.stop == had.stop || (s.call.stop < had.stop) != (s.call.at < had.at) {
					fits = false
				}
			}
			if fits {
				run.calls = append(run.calls, s.call)
			}
		}
		sort.Slice(run.calls, func(i, j int) bool { return run.calls[i].stop < run.calls[j].stop })
		if next := run.next(now); next >= 0 {
			run.doubtful = run.delaySec(next) < -runMaxEarly
		}
		snap.runs = append(snap.runs, *run)
	}
	c.book.keep(used)
	c.snap.Store(snap)
	recordRunDelays(tusSabadellAgencyID, snap.runs, now)
	return nil
}

func (c *tusClient) step(ctx context.Context, now time.Time) time.Duration {
	op := catalogOp(tusSabadellAgencyID)
	if !c.ensureHubs(op) {
		return 15 * time.Second
	}
	i, wait := c.due(now)
	if wait > 0 {
		return max(wait, tusRequestGap)
	}
	rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	seen, err := c.fetchStop(rctx, c.hubs[i].stopCode, now)
	c.fails.note(ctx, "[TUS]", err)
	sourcesHealth.note(ctx, srcTus, err, now)
	if err != nil {
		c.hubs[i].failed = now
		return min(tusRequestGap<<min(int(c.fails), 7), tusQuietEvery)
	}
	h := &c.hubs[i]
	h.at, h.seen = now, seen
	for _, s := range seen {
		if !s.day.IsZero() && s.day.Unix()+s.start <= now.Unix() {
			h.liveAt = now
		}
	}
	if tt, err := sharedRailTT.get(tusSabadellAgencyID); err == nil && tt != nil {
		if err := c.rebuild(rctx, tt, now); err != nil && ctx.Err() == nil {
			log.Printf("[TUS] timetable: %v", err)
		}
	}
	return tusRequestGap
}

func tusSnap(now time.Time) *tusSnapshot {
	if c := tusLive.Load(); c != nil {
		if snap := c.snap.Load(); snap.fresh(now) {
			return snap
		}
	}
	return nil
}

func tusBuses(line, direction string, now time.Time) []feedBus {
	snap := tusSnap(now)
	if snap == nil {
		return nil
	}
	out := runBuses(snap.runs, line, direction, now)
	for i := range out {
		b := &out[i]
		b.agencyID, b.agencyName, b.source, b.attribution = tusSabadellAgencyID, "TUS Sabadell", tusSourceName, tusAttribution
		b.color, b.unofficial = tusColor, true
	}
	return out
}

func tusLineBuses(op *rtCatalogOp, code, direction string, now time.Time) ([]any, bool) {
	if tusLive.Load() == nil {
		return nil, false
	}
	return feedBusesJSON(tusBuses(code, direction, now), op, nil, now), true
}

func tusAllVehicles(now time.Time, box *trainBox) []any {
	if tusLive.Load() == nil {
		return nil
	}
	return feedBusesJSON(tusBuses("", "both", now), catalogOp(tusSabadellAgencyID), box, now)
}

func tusVehicleCounts(now time.Time) feedVehicleCounts {
	if tusLive.Load() == nil {
		return feedVehicleCounts{}
	}
	n := len(tusBuses("", "both", now))
	return feedVehicleCounts{Total: n, Estimated: n}
}

func tusLiveDepartures(ctx context.Context, stop rtLineStop, code, direction string, now time.Time) *Obj {
	c := tusLive.Load()
	if c == nil {
		return nil
	}
	sc := tusStopCode(stop.ID, stop.StopCode)
	if sc == "" {
		return nil
	}
	board, ok := c.boards.get(ctx, sc, now, func() (tusBoard, time.Duration, bool) {
		rctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		seen, err := c.fetchStop(rctx, sc, now)
		sourcesHealth.note(ctx, srcTus, err, now)
		return tusBoard{at: now, seen: seen}, tusBoardTTL, err == nil
	})
	if !ok {
		return nil
	}
	var expected []time.Time
	for _, s := range board.seen {
		if !strings.EqualFold(s.line, code) {
			continue
		}
		at := time.Unix(s.at, 0)
		if at.After(now.Add(-30 * time.Second)) {
			expected = append(expected, at)
		}
	}
	return forecastBoard(ctx, tusSabadellAgencyID, code, direction, stop, expected, tusSourceName, tusAttribution, now)
}

func startTusPoller() (stop func()) {
	if os.Getenv("ARRIBO_TUS") != "1" || os.Getenv("ARRIBO_CATALONIA_URBAN") != "1" {
		return func() {}
	}
	user, pass, ok := tusAuthPair()
	if !ok {
		log.Printf("[TUS] ARRIBO_TUS=1 but TUS_AUTH is empty or invalid — off")
		return func() {}
	}
	c := newTusClient(tusBaseURL, user, pass, nodeRequestClient(tusHost, srcDataDir(), 15*time.Second))
	tusLive.Store(c)
	log.Printf("[TUS] following live stop predictions (ARRIBO_TUS=1)")
	return runPoller("TUS", 20*time.Second, func(ctx context.Context) time.Duration { return c.step(ctx, time.Now()) },
		func() { tusLive.CompareAndSwap(c, nil) })
}
