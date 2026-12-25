package main

// EMT Tarragona live stop arrival predictions and estimated vehicle positions
// from https://ws.emtanemambtu.cat/emtappjsonws.php (unauthenticated JSON):
//
//   GET /emtappjsonws.php?function=getStopLines&stopcode=<stop_id>
//
// Stop codes match GTFS stop_id values directly (e.g. "25915") and line numbers
// match GTFS route_short_name values ("3", "5", "6", ..., "20", ..., "85").
// Background poller samples up to 16 shared hub stops on a polite 4 s gap,
// matches predictions against the timetable (tripruns.go) when a trip fits and
// falls back to along-route back-projection on holiday/unmatched trips. All
// vehicle positions are explicitly marked estimated (never GPS).
//
// Opt-in with ARRIBO_TARRAGONA_LIVE=1 (requires ARRIBO_TARRAGONA=1 and
// ARRIBO_GTFSRT=1).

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
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	tarragonaLiveHost        = "ws.emtanemambtu.cat"
	tarragonaLiveBaseURL     = "https://" + tarragonaLiveHost + "/emtappjsonws.php"
	tarragonaLiveAttribution = "EMT Tarragona · Previsions en temps real"
	tarragonaLiveSourceName  = "emt_tarragona_predictions"
	tarragonaMaxHubs         = 16
	tarragonaMinGain         = 0.1
	tarragonaReqGap          = 4 * time.Second
	tarragonaLiveEvery       = time.Minute
	tarragonaQuietEvery      = 6 * time.Minute
	tarragonaLiveFor         = 20 * time.Minute
	tarragonaAnswerAge       = 4 * time.Minute
	tarragonaBoardTTL        = 20 * time.Second
	tarragonaMaxAheadSec     = 30 * 60
	tarragonaCommercialKmh   = 15.0
	tarragonaDedupKm         = 0.45
	tarragonaColor           = "#E30613"
)

func tarragonaLiveEnabled() bool {
	return os.Getenv("ARRIBO_TARRAGONA_LIVE") == "1" &&
		os.Getenv("ARRIBO_TARRAGONA") == "1" &&
		os.Getenv("ARRIBO_GTFSRT") == "1"
}

func emtTarragonaOperatorInfo() operatorInfo {
	info := operatorInfo{
		ID: emtTarragonaAgencyID, Name: "EMT Tarragona", ShortName: "Tarragona",
		Mode: "bus", Tier: "timetable", Method: "timetable",
		Source: "Xarxa del 22 de desembre de 2026: horaris i mapes que EMT Tarragona publica al seu web, fins que el fitxer oficial (GTFS, NAP 1694) la tingui.",
	}
	if tarragonaLiveEnabled() {
		info.Tier, info.Method = "predicted", "operator_prediction"
		info.Source = "Previsions de pas i posicions estimades en temps real d'EMT Tarragona; recorreguts i horaris de la xarxa del 22 de desembre de 2026 i GTFS (NAP 1694)."
	}
	return info
}

func emtTarragonaLineAttribution() string {
	if tarragonaLiveEnabled() {
		return tarragonaLiveAttribution + " · " + emtTarragonaAttribution
	}
	return emtTarragonaAttribution
}

type tarragonaSeen struct {
	line       string
	originDest string
	etaSec     int
	at         time.Time
}

func parseTarragonaStopLines(body []byte, now time.Time) ([]tarragonaSeen, error) {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" || trimmed == "{}" || trimmed == "[]" {
		return nil, nil
	}
	var resp struct {
		Lineas []struct {
			Linea struct {
				Numero        string `json:"numero"`
				Codigo        string `json:"codigo"`
				OrigenDestino string `json:"origendestino"`
			} `json:"linea"`
			Tiempo json.RawMessage `json:"tiempo"`
		} `json:"lineas"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, errors.New("unexpected EMT Tarragona answer")
	}
	var out []tarragonaSeen
	for _, item := range resp.Lineas {
		line := strings.TrimSpace(item.Linea.Numero)
		if line == "" {
			line = strings.TrimLeft(strings.TrimSpace(item.Linea.Codigo), "0")
		}
		if line == "" {
			continue
		}
		rawSec := parseLocactioStr(item.Tiempo)
		sec, err := strconv.Atoi(rawSec)
		if err != nil || sec < 0 || sec > 3*3600 {
			continue
		}
		out = append(out, tarragonaSeen{
			line:       line,
			originDest: strings.TrimSpace(item.Linea.OrigenDestino),
			etaSec:     sec,
			at:         now.Add(time.Duration(sec) * time.Second),
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].etaSec < out[j].etaSec })
	return out, nil
}

type tarragonaHub struct {
	stopID, stopName   string
	at, liveAt, failed time.Time
	seen               []tarragonaSeen
}

type tarragonaBoard struct {
	at   time.Time
	seen []tarragonaSeen
}

func (b tarragonaBoard) when() time.Time { return b.at }

type tarragonaSnapshot struct {
	at       time.Time
	runs     []tripRun
	fallback []feedBus // estimated positions when no timetable trip matches
}

func (s *tarragonaSnapshot) fresh(now time.Time) bool {
	return s != nil && now.Sub(s.at) <= tarragonaAnswerAge
}

type tarragonaClient struct {
	baseURL string
	http    *http.Client
	boards  *answers[tarragonaBoard]
	fails   pollFailures

	mu   sync.Mutex
	hubs []tarragonaHub
	book tripBook
	snap atomic.Pointer[tarragonaSnapshot]
}

var (
	tarragonaLive   atomic.Pointer[tarragonaClient]
	tarragonaSource = webSource{"tarragona:" + tarragonaLiveHost, upstreamBackoffConfig{Base: 30 * time.Second, Min: 15 * time.Second, Max: 10 * time.Minute}, 1 << 20}
)

func newTarragonaClient(baseURL string, client *http.Client) *tarragonaClient {
	return &tarragonaClient{
		baseURL: baseURL,
		http:    client,
		boards:  newAnswers[tarragonaBoard](tarragonaBoardTTL, 256),
	}
}

func (c *tarragonaClient) fetchStop(ctx context.Context, stopID string, now time.Time) ([]tarragonaSeen, error) {
	u := c.baseURL + "?function=getStopLines&stopcode=" + url.QueryEscape(stopID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	body, err := tarragonaSource.ask(c.http, req)
	if err != nil {
		return nil, err
	}
	return parseTarragonaStopLines(body, now)
}

func (c *tarragonaClient) ensureHubs(op *rtCatalogOp) bool {
	if len(c.hubs) > 0 {
		return true
	}
	if op == nil {
		return false
	}
	stops := pickCoverStops(op, func(string) bool { return true }, tarragonaMaxHubs, tarragonaMinGain)
	if len(stops) == 0 {
		return false
	}
	for _, cs := range stops {
		c.hubs = append(c.hubs, tarragonaHub{stopID: cs.stopID, stopName: cs.stopName})
	}
	return len(c.hubs) > 0
}

func (c *tarragonaClient) due(now time.Time) (idx int, wait time.Duration) {
	wait = tarragonaQuietEvery
	for i := range c.hubs {
		h := &c.hubs[i]
		every := tarragonaQuietEvery
		if now.Sub(h.liveAt) <= tarragonaLiveFor {
			every = tarragonaLiveEvery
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

func tarragonaMatchDir(op *rtCatalogOp, line, stopID, originDest string) (*rtLineDirection, int) {
	if op == nil || op.Profiles[line] == nil {
		return nil, -1
	}
	var dest string
	if _, rhs, ok := strings.Cut(originDest, ">>"); ok {
		dest = strings.TrimSpace(rhs)
	}
	bestIdx := -1
	bestScore := -1.0
	var bestDir *rtLineDirection
	for di := range op.Profiles[line].Directions {
		d := &op.Profiles[line].Directions[di]
		for si, st := range d.Stops {
			if st.ID != stopID {
				continue
			}
			score := 0.1
			if dest != "" {
				if share := monbusNameShare(dest, d.Headsign); share > 0 {
					score += share
				}
			}
			if score > bestScore {
				bestScore = score
				bestDir = d
				bestIdx = si
			}
		}
	}
	return bestDir, bestIdx
}

func tarragonaBackProject(op *rtCatalogOp, line, stopID, originDest string, etaSec int, askedAt time.Time) (feedBus, bool) {
	if etaSec < 0 || etaSec > tarragonaMaxAheadSec {
		return feedBus{}, false
	}
	d, si := tarragonaMatchDir(op, line, stopID, originDest)
	if d == nil || si < 0 || len(d.Stops) < 2 {
		return feedBus{}, false
	}
	cum := tmbCumKm(d.Stops)
	backKm := (float64(etaSec) / 3600.0) * tarragonaCommercialKmh
	busKm, onRoute := estimatedKmFromOrigin(cum[si], backKm)
	if !onRoute {
		return feedBus{}, false
	}
	lat, lon, brg, _ := tmbInterpolateStops(d.Stops, cum, busKm)
	if noPosition(lat, lon) {
		return feedBus{}, false
	}
	return feedBus{
		agencyID: emtTarragonaAgencyID, agencyName: "EMT Tarragona",
		id:   fmt.Sprintf("EMT_%s_%d_%s", line, d.DirectionID, stopID),
		line: line, dest: d.Headsign, dir: d.DirectionID,
		lat: lat, lon: lon, bearing: brg, hasBrg: true,
		next: d.Stops[si], etaSec: float64(etaSec),
		at: askedAt, seen: askedAt, estimated: true, unofficial: true,
		source: tarragonaLiveSourceName, attribution: tarragonaLiveAttribution, color: tarragonaColor,
	}, true
}

func (c *tarragonaClient) rebuild(ctx context.Context, tt *rtTimetable, op *rtCatalogOp, now time.Time) error {
	if tt != nil {
		c.book.use(tt)
	}
	snap := &tarragonaSnapshot{}
	type sighting struct {
		call  tripCall
		asked time.Time
	}
	calls := map[string][]sighting{}
	runs := map[string]*tripRun{}
	var fallback []feedBus

	for i := range c.hubs {
		h := &c.hubs[i]
		if now.Sub(h.at) > tarragonaAnswerAge {
			continue
		}
		if h.at.After(snap.at) {
			snap.at = h.at
		}
		for _, s := range h.seen {
			if s.etaSec > tarragonaMaxAheadSec {
				continue
			}
			matchedTrip := false
			if tt != nil {
				deps := boardTimetable(ctx, emtTarragonaAgencyID, s.line, h.stopID, "both", h.at)
				if idx := matchForecasts([]time.Time{s.at}, deps); len(idx) == 1 && idx[0] >= 0 {
					dep := deps[idx[0]]
					trip, err := c.book.trip(ctx, dep.TripID)
					if err != nil {
						return err
					}
					if trip != nil {
						stopIdx := -1
						for k, st := range trip.pat.stops {
							if st.ID == h.stopID {
								stopIdx = k
								break
							}
						}
						if stopIdx >= 0 {
							matchedTrip = true
							run := runs[trip.id]
							if run == nil {
								d := h.at.In(madrid)
								day := gtfsServiceDayRefDate(d.Year(), d.Month(), d.Day())
								run = &tripRun{trip: trip, dayRef: day.Unix(), maxAhead: tarragonaMaxAheadSec}
								runs[trip.id] = run
							}
							if h.at.After(run.at) {
								run.at = h.at
							}
							calls[trip.id] = append(calls[trip.id], sighting{tripCall{stop: stopIdx, at: s.at.Unix()}, h.at})
						}
					}
				}
			}
			if !matchedTrip {
				if fb, ok := tarragonaBackProject(op, s.line, h.stopID, s.originDest, s.etaSec, h.at); ok {
					dup := false
					for _, prev := range fallback {
						if prev.line == fb.line && prev.dir == fb.dir && haversineKm(prev.lat, prev.lon, fb.lat, fb.lon) < tarragonaDedupKm {
							dup = true
							break
						}
					}
					if !dup {
						fallback = append(fallback, fb)
					}
				}
			}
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
	if tt != nil {
		c.book.keep(used)
	}
	snap.fallback = fallback
	c.snap.Store(snap)
	if len(snap.runs) > 0 {
		recordRunDelays(emtTarragonaAgencyID, snap.runs, now)
	}
	return nil
}

func (c *tarragonaClient) step(ctx context.Context, now time.Time) time.Duration {
	op := catalogOp(emtTarragonaAgencyID)
	if !c.ensureHubs(op) {
		return 15 * time.Second
	}
	i, wait := c.due(now)
	if wait > 0 {
		return max(wait, tarragonaReqGap)
	}
	rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	seen, err := c.fetchStop(rctx, c.hubs[i].stopID, now)
	c.fails.note(ctx, "[Tarragona]", err)
	sourcesHealth.note(ctx, srcTarragona, err, now)
	if err != nil {
		c.hubs[i].failed = now
		return min(tarragonaReqGap<<min(int(c.fails), 7), tarragonaQuietEvery)
	}
	h := &c.hubs[i]
	h.at, h.seen = now, seen
	for _, s := range seen {
		if s.etaSec <= tarragonaMaxAheadSec {
			h.liveAt = now
			break
		}
	}
	tt, _ := sharedRailTT.get(emtTarragonaAgencyID)
	if err := c.rebuild(rctx, tt, op, now); err != nil && ctx.Err() == nil {
		log.Printf("[Tarragona] timetable: %v", err)
	}
	return tarragonaReqGap
}

func tarragonaSnap(now time.Time) *tarragonaSnapshot {
	if c := tarragonaLive.Load(); c != nil {
		if snap := c.snap.Load(); snap.fresh(now) {
			return snap
		}
	}
	return nil
}

func tarragonaBuses(line, direction string, now time.Time) []feedBus {
	snap := tarragonaSnap(now)
	if snap == nil {
		return nil
	}
	out := runBuses(snap.runs, line, direction, now)
	for i := range out {
		b := &out[i]
		b.agencyID, b.agencyName, b.source, b.attribution = emtTarragonaAgencyID, "EMT Tarragona", tarragonaLiveSourceName, tarragonaLiveAttribution
		b.color, b.unofficial = tarragonaColor, true
	}
	for _, fb := range snap.fallback {
		if (line != "" && !strings.EqualFold(fb.line, line)) || !onDirection(fb.dir, direction) {
			continue
		}
		if now.Sub(fb.at) > tarragonaAnswerAge {
			continue
		}
		rem := math.Max(0, fb.etaSec-now.Sub(fb.at).Seconds())
		fb.etaSec = rem
		out = append(out, fb)
	}
	return out
}

func tarragonaLineBuses(op *rtCatalogOp, code, direction string, now time.Time) ([]any, bool) {
	if tarragonaLive.Load() == nil {
		return nil, false
	}
	return feedBusesJSON(tarragonaBuses(code, direction, now), op, nil, now), true
}

func tarragonaAllVehicles(now time.Time, box *trainBox) []any {
	if tarragonaLive.Load() == nil {
		return nil
	}
	return feedBusesJSON(tarragonaBuses("", "both", now), catalogOp(emtTarragonaAgencyID), box, now)
}

func tarragonaVehicleCounts(now time.Time) feedVehicleCounts {
	if tarragonaLive.Load() == nil {
		return feedVehicleCounts{}
	}
	n := len(tarragonaBuses("", "both", now))
	return feedVehicleCounts{Total: n, Estimated: n}
}

func tarragonaLiveDepartures(ctx context.Context, stop rtLineStop, code, direction string, now time.Time) *Obj {
	c := tarragonaLive.Load()
	if c == nil || strings.TrimSpace(stop.ID) == "" {
		return nil
	}
	board, ok := c.boards.get(ctx, stop.ID, now, func() (tarragonaBoard, time.Duration, bool) {
		rctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		seen, err := c.fetchStop(rctx, stop.ID, now)
		sourcesHealth.note(ctx, srcTarragona, err, now)
		return tarragonaBoard{at: now, seen: seen}, tarragonaBoardTTL, err == nil
	})
	if !ok {
		return nil
	}
	var expected []time.Time
	for _, s := range board.seen {
		if !strings.EqualFold(s.line, code) {
			continue
		}
		if s.at.After(now.Add(-30 * time.Second)) {
			expected = append(expected, s.at)
		}
	}
	return forecastBoard(ctx, emtTarragonaAgencyID, code, direction, stop, expected, tarragonaLiveSourceName, tarragonaLiveAttribution, now)
}

func startTarragonaLivePoller() (stop func()) {
	if !tarragonaLiveEnabled() {
		return func() {}
	}
	c := newTarragonaClient(tarragonaLiveBaseURL, nodeRequestClient(tarragonaLiveHost, srcDataDir(), 15*time.Second))
	tarragonaLive.Store(c)
	log.Printf("[Tarragona] following live stop predictions (ARRIBO_TARRAGONA_LIVE=1)")
	return runPoller("Tarragona", 20*time.Second, func(ctx context.Context) time.Duration { return c.step(ctx, time.Now()) },
		func() { tarragonaLive.CompareAndSwap(c, nil) })
}
