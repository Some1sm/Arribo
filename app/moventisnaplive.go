package main

// Live Moventis stop-prediction polling and position estimation for the
// Moventis Catalonia NAP networks (ARRIBO_MOVENTIS_ALL=1):
//   - moventis_lleida (NAP 1579): 14 Lleida urban routes (static line-ID map)
//   - moventis_sarfa  (NAP 1576): 27 Girona / Costa Brava routes
//   - moventis_costa  (NAP 1577): 10 Blanes, Lloret, Tossa, Malgrat, Palafolls routes
//   - moventis_tcc    (NAP 1580):  7 Sitges, Sant Sadurní d'Anoia, Garraf routes
//
// In all four NAP GTFS feeds, stop_id equals Moventis ID_PARADA. For Sarfa,
// Costa, and TCC, GTFS route_id equals Moventis ID_LINEA; for Lleida, line IDs
// come from staticLineIDs (lleidaMovLineID). All four poll
// /api/json/GetTiemposParada/ca/{stopID}/{movLineID}/0 through the shared
// movLive polite rate-limiter (respecting Crawl-delay: 10 and adaptive
// backoff). Bus positions are estimated from live ("real":"S") predictions
// (noHistory: true) and surfaced on both the Catalonia map (/api/moventis) and
// single-line / stop-departure views, plus in-memory /dades punctuality.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type movNapLiveCfg struct {
	agencyID           string
	agencyName         string
	idPrefix           string
	attribution        string
	sourceTag          string
	departureSourceTag string
	commercialKmh      float64
	dedupKm            float64
	obsMaxAge          time.Duration
	maxEtaSec          float64
	maxHubs            int
	defaultColor       string
	staticLineIDs      map[string]int
}

const (
	lleidaAttribution   = "Moventis Autobusos de Lleida · Previsions en temps real (font no oficial)"
	movSarfaAttribution = "Moventis Sarfa · Previsions en temps real (font no oficial)"
	movCostaAttribution = "Moventis Costa · Previsions en temps real (font no oficial)"
	movTccAttribution   = "Moventis TCC · Previsions en temps real (font no oficial)"

	movNapCacheTTL    = 60 * time.Second
	movNapCacheMax    = 512
	movNapHubPollStep = 40 * time.Second
	lleidaHubPollStep = 45 * time.Second
)

// lleidaMovLineID maps Lleida GTFS route_short_name -> Moventis ID_LINEA
// (from moventis.es/es/moventis/ca/lines, ID_ZONA=2, ID_SUBZONA=1).
var lleidaMovLineID = map[string]int{
	"1":  129,
	"2":  130,
	"3":  131,
	"4":  132,
	"5":  133,
	"6":  134,
	"7":  135,
	"8":  136,
	"9":  137,
	"10": 138,
	"16": 713,
	"20": 332,
	"70": 628,
	"N1": 717,
}

var movNapLiveCfgs = map[string]movNapLiveCfg{
	movLleidaAgencyID: {
		agencyID:           movLleidaAgencyID,
		agencyName:         "Moventis Lleida",
		idPrefix:           "LLEIDA_BUS_",
		attribution:        lleidaAttribution,
		sourceTag:          "moventis_lleida_predictions",
		departureSourceTag: "moventis_lleida_unofficial",
		commercialKmh:      15.0,
		dedupKm:            0.45,
		obsMaxAge:          7 * time.Minute,
		maxEtaSec:          30 * 60,
		maxHubs:            10,
		defaultColor:       "#007a5a",
		staticLineIDs:      lleidaMovLineID,
	},
	movSarfaAgencyID: {
		agencyID:      movSarfaAgencyID,
		agencyName:    "Moventis Sarfa",
		idPrefix:      "SARFA_BUS_",
		attribution:   movSarfaAttribution,
		sourceTag:     "moventis_sarfa_predictions",
		commercialKmh: 42.0,
		dedupKm:       1.2,
		obsMaxAge:     18 * time.Minute,
		maxEtaSec:     45 * 60,
		maxHubs:       12,
		defaultColor:  "#FF6B00",
	},
	movCostaAgencyID: {
		agencyID:      movCostaAgencyID,
		agencyName:    "Moventis Costa",
		idPrefix:      "COSTA_BUS_",
		attribution:   movCostaAttribution,
		sourceTag:     "moventis_costa_predictions",
		commercialKmh: 24.0,
		dedupKm:       0.7,
		obsMaxAge:     14 * time.Minute,
		maxEtaSec:     35 * 60,
		maxHubs:       6,
		defaultColor:  "#FF6B00",
	},
	movTccAgencyID: {
		agencyID:      movTccAgencyID,
		agencyName:    "Moventis TCC",
		idPrefix:      "TCC_BUS_",
		attribution:   movTccAttribution,
		sourceTag:     "moventis_tcc_predictions",
		commercialKmh: 18.0,
		dedupKm:       0.5,
		obsMaxAge:     14 * time.Minute,
		maxEtaSec:     30 * 60,
		maxHubs:       5,
		defaultColor:  "#FF6B00",
	},
}

var movNapLiveOrder = []string{movSarfaAgencyID, movCostaAgencyID, movTccAgencyID}

func isMovNapLiveAgency(id string) bool {
	_, ok := movNapLiveCfgs[id]
	return ok
}

type movNapArrival struct {
	MovLineID int
	LineCode  string
	Headsign  string
	EtaSec    float64
	RealTime  bool
}

type movNapStopCacheEntry struct {
	at       time.Time
	arrivals []movNapArrival
}

var movNapStopCache = struct {
	mu      sync.Mutex
	entries map[string]movNapStopCacheEntry
	until   time.Time
}{entries: map[string]movNapStopCacheEntry{}}

// movNapLineMaps builds movID->code and UPPER(code)->movID from a Moventis NAP
// rtCatalogOp, where GTFS route_id is the numeric Moventis ID_LINEA.
func movNapLineMaps(op *rtCatalogOp) (map[int]string, map[string]int) {
	byID := map[int]string{}
	byCode := map[string]int{}
	if op == nil {
		return byID, byCode
	}
	for _, r := range op.Lines {
		if r.Code == "" {
			continue
		}
		codeKey := strings.ToUpper(strings.TrimSpace(r.Code))
		for _, rid := range r.RouteIDs {
			id, err := strconv.Atoi(strings.TrimSpace(rid))
			if err != nil || id <= 0 {
				continue
			}
			byID[id] = r.Code
			if byCode[codeKey] == 0 {
				byCode[codeKey] = id
			}
		}
	}
	return byID, byCode
}

// movNapCfgLineMaps returns movID->code and UPPER(code)->movID from
// cfg.staticLineIDs when configured, falling back to movNapLineMaps(op).
func movNapCfgLineMaps(cfg movNapLiveCfg, op *rtCatalogOp) (map[int]string, map[string]int) {
	if len(cfg.staticLineIDs) > 0 {
		byID := make(map[int]string, len(cfg.staticLineIDs))
		byCode := make(map[string]int, len(cfg.staticLineIDs))
		for code, id := range cfg.staticLineIDs {
			if id <= 0 {
				continue
			}
			byID[id] = code
			byCode[strings.ToUpper(strings.TrimSpace(code))] = id
		}
		return byID, byCode
	}
	return movNapLineMaps(op)
}

// parseMovDuration parses Moventis Spanish/Catalan ETA strings like
// "19 min 54 s", "01 h 00 min 54 s", "54 s", "Imminent" -> seconds.
func parseMovDuration(s string) (float64, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return 0, false
	}
	if strings.Contains(s, "imminent") || strings.Contains(s, "inminent") || s == "ara" || s == "< 1 min" {
		return 0, true
	}
	fields := strings.Fields(s)
	var total float64
	matched := false
	for i := 0; i < len(fields); i++ {
		n, err := strconv.Atoi(fields[i])
		if err != nil {
			continue
		}
		if i+1 < len(fields) {
			unit := fields[i+1]
			switch {
			case strings.HasPrefix(unit, "h"):
				total += float64(n * 3600)
				matched = true
				i++
			case strings.HasPrefix(unit, "min"):
				total += float64(n * 60)
				matched = true
				i++
			case unit == "s" || strings.HasPrefix(unit, "seg"):
				total += float64(n)
				matched = true
				i++
			}
		}
	}
	return total, matched
}

func recordScheduleLiveDelay(ctx context.Context, agencyID, lineCode, stopID, stopName string, dir int, expected, now time.Time) {
	if agencyID == "" || lineCode == "" || stopID == "" {
		return
	}
	tt, err := sharedRailTT.get(agencyID)
	if err != nil || tt == nil {
		return
	}
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	deps, err := tt.departures(qctx, lineCode, stopID, dir, now)
	if err != nil || len(deps) == 0 {
		return
	}
	expUnix := expected.Unix()
	bestIdx := -1
	bestAbs := int64(1 << 60)
	for i, d := range deps {
		diff := expUnix - d.DepartUnix
		if diff < 0 {
			diff = -diff
		}
		if diff < bestAbs {
			bestAbs = diff
			bestIdx = i
		}
	}
	if bestIdx < 0 || bestAbs > 20*60 {
		return
	}
	// Cap match tolerance at half the local headway so frequent lines never
	// attribute a bus to the previous or next scheduled trip.
	if len(deps) >= 2 {
		headway := int64(20 * 60)
		if bestIdx > 0 {
			if h := deps[bestIdx].DepartUnix - deps[bestIdx-1].DepartUnix; h > 0 && h < headway {
				headway = h
			}
		}
		if bestIdx+1 < len(deps) {
			if h := deps[bestIdx+1].DepartUnix - deps[bestIdx].DepartUnix; h > 0 && h < headway {
				headway = h
			}
		}
		if bestAbs > headway/2+90 {
			return
		}
	}
	delaySec := int32(expUnix - deps[bestIdx].DepartUnix)
	tripKey := fmt.Sprintf("%s\x00%d\x00%s", lineCode, deps[bestIdx].DepartUnix, stopID)
	liveDelaysLive.record(agencyID, lineCode, stopName, tripKey, delaySec, now)
}

// parseMovNapStopTimes decodes Moventis GetTiemposParada JSON into raw arrivals
// keyed by numeric idLinea, returning errMovThrottled on placeholder "A".
func parseMovNapStopTimes(body []byte) ([]movNapArrival, error) {
	var rows []struct {
		IDLinea   any `json:"idLinea"`
		Trayectos any `json:"trayectos"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, err
	}
	var out []movNapArrival
	throttled := false
	for _, r := range rows {
		if s, ok := r.IDLinea.(string); ok {
			if strings.EqualFold(strings.TrimSpace(s), "A") {
				throttled = true
				continue
			}
		}
		var movID int
		switch v := r.IDLinea.(type) {
		case float64:
			movID = int(v)
		case string:
			movID, _ = strconv.Atoi(strings.TrimSpace(v))
		}
		if movID <= 0 {
			continue
		}
		trMap, ok := r.Trayectos.(map[string]any)
		if !ok {
			continue
		}
		for headsign, rawList := range trMap {
			list, ok := rawList.([]any)
			if !ok {
				continue
			}
			for _, item := range list {
				obj, ok := item.(map[string]any)
				if !ok {
					continue
				}
				minStr, _ := obj["minutos"].(string)
				realStr, _ := obj["real"].(string)
				if strings.EqualFold(strings.TrimSpace(minStr), "A") || strings.EqualFold(strings.TrimSpace(realStr), "A") {
					throttled = true
					continue
				}
				etaSec, ok := parseMovDuration(minStr)
				if !ok || etaSec < 0 || etaSec > 7200 {
					continue
				}
				out = append(out, movNapArrival{
					MovLineID: movID,
					Headsign:  strings.TrimSpace(headsign),
					EtaSec:    etaSec,
					RealTime:  strings.EqualFold(strings.TrimSpace(realStr), "S"),
				})
			}
		}
	}
	if throttled && len(out) == 0 {
		return nil, errMovThrottled
	}
	return out, nil
}

func fetchMovNapStopTimes(ctx context.Context, stopID string, movLineID int, interactive bool, now time.Time) ([]movNapArrival, time.Time, bool) {
	if stopID == "" || movLineID <= 0 {
		return nil, time.Time{}, false
	}
	movNapStopCache.mu.Lock()
	if e, hit := movNapStopCache.entries[stopID]; hit && now.Sub(e.at) <= movNapCacheTTL {
		arr, at := e.arrivals, e.at
		movNapStopCache.mu.Unlock()
		return arr, at, true
	}
	movNapStopCache.mu.Unlock()

	path := fmt.Sprintf("/api/json/GetTiemposParada/ca/%s/%d/0", stopID, movLineID)
	var body []byte
	var err error
	if p := movLive.Load(); p != nil {
		if interactive {
			body, err = p.getInteractive(ctx, path)
		} else {
			body, err = p.get(ctx, path)
		}
		if err != nil {
			return nil, time.Time{}, false
		}
	} else {
		movNapStopCache.mu.Lock()
		slot := movNapStopCache.until
		nowWall := time.Now()
		if nowWall.After(slot) {
			slot = nowWall
		}
		movNapStopCache.until = slot.Add(movMinGap)
		wait := slot.Sub(nowWall)
		movNapStopCache.mu.Unlock()
		if wait > 0 {
			select {
			case <-ctx.Done():
				return nil, time.Time{}, false
			case <-time.After(wait):
			}
		}
		req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, movBase+path, nil)
		if rerr != nil {
			return nil, time.Time{}, false
		}
		req.Header.Set("User-Agent", movUserAgent)
		req.Header.Set("Accept", "application/json")
		resp, derr := movHTTP.Do(req)
		if derr != nil {
			return nil, time.Time{}, false
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusTooManyRequests {
			// The site asked us to wait: honour Retry-After (seconds form)
			// clamped between movBackoffMin and movBackoffMax on both the raw
			// limiter and the live poller's pacing.
			wait := movBackoffMin
			if ra := strings.TrimSpace(resp.Header.Get("Retry-After")); ra != "" {
				if sec, serr := strconv.Atoi(ra); serr == nil && sec > 0 {
					if d := time.Duration(sec) * time.Second; d > wait {
						wait = d
					}
					if wait > movBackoffMax {
						wait = movBackoffMax
					}
				}
			}
			movNapStopCache.mu.Lock()
			if until := time.Now().Add(wait); until.After(movNapStopCache.until) {
				movNapStopCache.until = until
			}
			movNapStopCache.mu.Unlock()
			movLiveBackoff(wait)
			return nil, time.Time{}, false
		}
		if resp.StatusCode != http.StatusOK {
			return nil, time.Time{}, false
		}
		body, err = io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if err != nil {
			return nil, time.Time{}, false
		}
	}

	arr, err := parseMovNapStopTimes(body)
	if err != nil {
		if err == errMovThrottled {
			if p := movLive.Load(); p != nil {
				p.throttled()
			}
		}
		return nil, time.Time{}, false
	}
	movNapStopCache.mu.Lock()
	if len(movNapStopCache.entries) >= movNapCacheMax {
		for k, v := range movNapStopCache.entries {
			if now.Sub(v.at) > movNapCacheTTL {
				delete(movNapStopCache.entries, k)
			}
		}
		for len(movNapStopCache.entries) >= movNapCacheMax {
			var oldestKey string
			var oldestAt time.Time
			first := true
			for k, v := range movNapStopCache.entries {
				if first || v.at.Before(oldestAt) {
					oldestKey, oldestAt, first = k, v.at, false
				}
			}
			if first {
				break
			}
			delete(movNapStopCache.entries, oldestKey)
		}
	}
	movNapStopCache.entries[stopID] = movNapStopCacheEntry{at: now, arrivals: arr}
	movNapStopCache.mu.Unlock()
	return arr, now, true
}

// movNapLiveDepartures returns live Moventis predictions for a Lleida/Sarfa/Costa/TCC
// stop, or nil so the caller falls back to the GTFS timetable when unavailable.
func movNapLiveDepartures(ctx context.Context, agencyID string, stop rtLineStop, lineCode, direction string, now time.Time) *Obj {
	if os.Getenv("ARRIBO_MOVENTIS_ALL") != "1" {
		return nil
	}
	cfg, ok := movNapLiveCfgs[agencyID]
	if !ok || stop.ID == "" {
		return nil
	}
	var op *rtCatalogOp
	if len(cfg.staticLineIDs) == 0 {
		v, ok := rtCatalog.Load(agencyID)
		if !ok {
			return nil
		}
		op = v.(*rtCatalogOp)
	}
	_, byCode := movNapCfgLineMaps(cfg, op)
	movID, ok := byCode[strings.ToUpper(strings.TrimSpace(lineCode))]
	if !ok || movID <= 0 {
		return nil
	}
	arrs, _, ok := fetchMovNapStopTimes(ctx, stop.ID, movID, true, now)
	if !ok || len(arrs) == 0 {
		return nil
	}
	var matching []movNapArrival
	hasLive := false
	for _, a := range arrs {
		if a.MovLineID != movID {
			continue
		}
		matching = append(matching, a)
		if a.RealTime {
			hasLive = true
		}
	}
	if !hasLive {
		return nil
	}
	sort.Slice(matching, func(i, j int) bool { return matching[i].EtaSec < matching[j].EtaSec })
	var gtfsDeps []railDeparture
	if tt, err := sharedRailTT.get(agencyID); err == nil && tt != nil {
		dirInt := -1
		if direction == "0" {
			dirInt = 0
		} else if direction == "1" {
			dirInt = 1
		}
		if list, derr := tt.departures(ctx, lineCode, stop.ID, dirInt, now); derr == nil {
			gtfsDeps = list
		}
	}
	depSrc := cfg.departureSourceTag
	if depSrc == "" {
		depSrc = cfg.sourceTag
	}
	deps := make([]any, 0, len(matching))
	for _, a := range matching {
		exp := now.Add(time.Duration(a.EtaSec) * time.Second)
		hhmm := exp.In(madrid).Format("15:04")
		minsAway := math.Floor(a.EtaSec / 60.0)
		var schedTime any = hhmm
		var aimedIso any = isoString(exp.UnixMilli())
		var delayMins any
		status, badge := "scheduled", "Horari"
		var src any = nil
		if a.RealTime {
			status, badge, src = "live", "Temps real", depSrc
			bestIdx := -1
			bestDiff := int64(25 * 60)
			for i, d := range gtfsDeps {
				diff := exp.Unix() - d.DepartUnix
				absDiff := diff
				if absDiff < 0 {
					absDiff = -absDiff
				}
				if diff >= -5*60 && diff <= 25*60 && absDiff < bestDiff {
					bestDiff = absDiff
					bestIdx = i
				}
			}
			if bestIdx >= 0 {
				schedAt := time.Unix(gtfsDeps[bestIdx].DepartUnix, 0)
				dMin := math.Round(exp.Sub(schedAt).Minutes())
				schedTime = schedAt.In(madrid).Format("15:04")
				aimedIso = isoString(schedAt.UnixMilli())
				delayMins = dMin
				status, badge = busDelayLabel(dMin)
				src = "timetable"
			}
		}
		deps = append(deps, O(
			"tripId", nil,
			"vehicleId", nil,
			"destination", strOrNil(a.Headsign),
			"direction", strOrNil(direction),
			"departureTime", hhmm,
			"scheduledTime", schedTime,
			"aimedIso", aimedIso,
			"expectedIso", isoString(exp.UnixMilli()),
			"minutesAway", minsAway,
			"delayMins", delayMins,
			"delayMinutes", delayMins,
			"delayStatus", status,
			"delayBadgeText", badge,
			"delaySource", src,
			"delayDiscarded", false,
			"isRealTime", a.RealTime,
			"isEstimated", false,
			"isTheoretical", !a.RealTime,
			"isCancelled", false,
			"unofficial", true,
			"platform", nil,
			"platformSource", nil,
			"platformChanged", false,
			"scheduledPlatform", nil,
		))
	}
	return O(
		"stop", O("id", stop.ID, "name", stop.Name, "lat", stop.Lat, "lon", stop.Lon, "agencyId", agencyID),
		"departures", deps,
		"windowMinutes", float64(railDepWindowSec/60),
		"source", depSrc,
		"unofficial", true,
		"attribution", cfg.attribution,
	)
}

type movNapHubObs struct {
	stopID   string
	at       time.Time
	maxAge   time.Duration
	arrivals []movNapArrival
}

type movNapAgencySnap struct {
	at       time.Time
	vehicles []*Obj
}

type movNapFleetSnap struct {
	at       time.Time
	byAgency map[string]movNapAgencySnap
}

var (
	movNapFleetMu   sync.Mutex
	movNapFleetLive atomic.Pointer[movNapFleetSnap]
	movNapObsState  = struct {
		mu    sync.Mutex
		byStp map[string]movNapHubObs
	}{byStp: map[string]movNapHubObs{}}
)

func updateMovNapFleetSnap(updates map[string][]*Obj, now time.Time) {
	movNapFleetMu.Lock()
	defer movNapFleetMu.Unlock()
	next := make(map[string]movNapAgencySnap, len(movNapLiveCfgs))
	if cur := movNapFleetLive.Load(); cur != nil {
		for k, v := range cur.byAgency {
			next[k] = v
		}
	}
	for agID, veh := range updates {
		next[agID] = movNapAgencySnap{at: now, vehicles: veh}
	}
	movNapFleetLive.Store(&movNapFleetSnap{at: now, byAgency: next})
}

// movNapEstimateLineBuses back-projects live ("real":"S") Moventis stop ETAs
// onto each direction's GTFS stops and deduplicates nearby estimates.
func movNapEstimateLineBuses(cfg movNapLiveCfg, route rtRoute, movID int, prof *rtLineProfile, direction string, obs map[string]movNapHubObs, now time.Time) []*Obj {
	if prof == nil || len(prof.Directions) == 0 || len(obs) == 0 || movID <= 0 {
		return nil
	}
	ref := cfg.agencyID + ":" + route.Code
	color := route.Color
	if color == "" {
		color = cfg.defaultColor
	}
	textColor := route.TextColor
	if textColor == "" {
		textColor = "#FFFFFF"
	}

	type cand struct {
		dir     *rtLineDirection
		stopIdx int
		etaSec  float64
		ageSec  float64
		busKm   float64
	}
	var out []*Obj
	for di := range prof.Directions {
		d := &prof.Directions[di]
		dirStr := strconv.Itoa(d.DirectionID)
		if direction != "both" && direction != "" && dirStr != direction {
			continue
		}
		if len(d.Stops) == 0 {
			continue
		}
		cum := tmbCumKm(d.Stops)
		var cands []cand
		for si, st := range d.Stops {
			o, ok := obs[st.ID]
			if !ok {
				continue
			}
			ageSec := now.Sub(o.at).Seconds()
			if ageSec < 0 || ageSec > cfg.obsMaxAge.Seconds() {
				continue
			}
			for _, a := range o.arrivals {
				if !a.RealTime || a.MovLineID != movID {
					continue
				}
				remSec := a.EtaSec - ageSec
				if remSec < -30 || remSec > cfg.maxEtaSec {
					continue
				}
				if remSec < 0 {
					remSec = 0
				}
				backKm := (remSec / 3600.0) * cfg.commercialKmh
				busKm := cum[si] - backKm
				if busKm < 0 {
					busKm = 0
				}
				cands = append(cands, cand{dir: d, stopIdx: si, etaSec: remSec, ageSec: ageSec, busKm: busKm})
			}
		}
		sort.Slice(cands, func(i, j int) bool { return cands[i].etaSec < cands[j].etaSec })
		var kept []cand
		for _, c := range cands {
			dup := false
			for _, k := range kept {
				if math.Abs(c.busKm-k.busKm) <= cfg.dedupKm {
					dup = true
					break
				}
			}
			if !dup {
				kept = append(kept, c)
			}
		}
		for idx, c := range kept {
			lat, lon, brg, nextIdx := tmbInterpolateStops(d.Stops, cum, c.busKm)
			status := "IN_TRANSIT_TO"
			if c.etaSec <= 25 {
				status = "STOPPED_AT"
				nextIdx = c.stopIdx
				lat = d.Stops[c.stopIdx].Lat
				lon = d.Stops[c.stopIdx].Lon
			}
			nextStop := d.Stops[nextIdx]
			vid := fmt.Sprintf("EST_%s_%d", dirStr, idx+1)
			out = append(out, O(
				"id", cfg.idPrefix+route.Code+"_"+vid,
				"agencyId", cfg.agencyID,
				"agency", cfg.agencyName,
				"mode", "bus",
				"vehicleId", vid,
				"vehicleRef", vid,
				"label", route.Code+"-"+vid,
				"lineId", ref,
				"lineCode", route.Code,
				"lineRef", ref,
				"lineName", strOrNil(route.Name),
				"color", color,
				"textColor", textColor,
				"direction", dirStr,
				"directionId", dirStr,
				"destination", strOrNil(d.Headsign),
				"lat", jsRound(lat*1e6)/1e6, "lon", jsRound(lon*1e6)/1e6,
				"latitude", jsRound(lat*1e6)/1e6, "longitude", jsRound(lon*1e6)/1e6,
				"bearing", jsRound(brg),
				"stopId", strOrNil(nextStop.ID),
				"stopName", strOrNil(nextStop.Name),
				"toStop", strOrNil(nextStop.Name),
				"nextStopEtaSec", jsRound(c.etaSec),
				"currentStatus", status,
				"isEstimated", true,
				"isRealTime", false,
				"isTheoretical", false,
				"isGhostVehicle", false,
				"unofficial", true,
				"positionSource", cfg.sourceTag,
				"predictionAgeSec", jsRound(c.ageSec),
				"delayMins", nil,
				"stale", false,
				"attribution", cfg.attribution,
			))
		}
	}
	return out
}

type movNapHubStop struct {
	agencyID  string
	stopID    string
	stopName  string
	movLineID int
}

// movNapPickHubStops chooses a minimal greedy set-cover of mid-route hub stops
// covering as many routes of a Moventis NAP operator as possible.
func movNapPickHubStops(agencyID string, op *rtCatalogOp, maxHubs int) []movNapHubStop {
	if op == nil || op.Profiles == nil || maxHubs <= 0 {
		return nil
	}
	_, byCode := movNapCfgLineMaps(movNapLiveCfgs[agencyID], op)
	stopLines := map[string]map[string]bool{}
	stopNames := map[string]string{}
	stopAnyMovID := map[string]int{}
	uncovered := map[string]bool{}
	for _, r := range op.Lines {
		code := strings.ToUpper(strings.TrimSpace(r.Code))
		movID, ok := byCode[code]
		if !ok || movID <= 0 {
			continue
		}
		prof := op.Profiles[r.Code]
		if prof == nil {
			continue
		}
		uncovered[code] = true
		for _, d := range prof.Directions {
			start, end := 1, len(d.Stops)-1
			if end <= start {
				start, end = 0, len(d.Stops)
			}
			for i := start; i < end; i++ {
				st := d.Stops[i]
				if st.ID == "" {
					continue
				}
				if stopLines[st.ID] == nil {
					stopLines[st.ID] = map[string]bool{}
				}
				stopLines[st.ID][code] = true
				if stopNames[st.ID] == "" {
					stopNames[st.ID] = st.Name
				}
				if stopAnyMovID[st.ID] == 0 {
					stopAnyMovID[st.ID] = movID
				}
			}
		}
	}
	var hubs []movNapHubStop
	for len(uncovered) > 0 && len(hubs) < maxHubs {
		bestStop := ""
		bestGain := 0
		for sid, lines := range stopLines {
			gain := 0
			for code := range lines {
				if uncovered[code] {
					gain++
				}
			}
			if gain > bestGain || (gain == bestGain && gain > 0 && sid < bestStop) {
				bestGain = gain
				bestStop = sid
			}
		}
		if bestStop == "" || bestGain == 0 {
			break
		}
		hubs = append(hubs, movNapHubStop{
			agencyID:  agencyID,
			stopID:    bestStop,
			stopName:  stopNames[bestStop],
			movLineID: stopAnyMovID[bestStop],
		})
		for code := range stopLines[bestStop] {
			delete(uncovered, code)
		}
	}
	return hubs
}

type movNapPollerGroup struct {
	name         string
	agencies     []string
	initialDelay time.Duration
	pollStep     time.Duration
	obsRetention time.Duration
}

func startMovNapPollerGroup(ctx context.Context, g movNapPollerGroup) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
			return
		case <-time.After(g.initialDelay):
		}
		hubsByAgency := map[string][]movNapHubStop{}
		var flatHubs []movNapHubStop
		idx := 0
		errStreak := 0
		var lastErrLog time.Time
		for {
			rebuilt := false
			for _, agID := range g.agencies {
				if len(hubsByAgency[agID]) > 0 {
					continue
				}
				if v, ok := rtCatalog.Load(agID); ok {
					op := v.(*rtCatalogOp)
					cfg := movNapLiveCfgs[agID]
					if picked := movNapPickHubStops(agID, op, cfg.maxHubs); len(picked) > 0 {
						hubsByAgency[agID] = picked
						rebuilt = true
					}
				}
			}
			if rebuilt {
				flatHubs = nil
				maxLen := 0
				for _, agID := range g.agencies {
					if n := len(hubsByAgency[agID]); n > maxLen {
						maxLen = n
					}
				}
				// Interleave agencies so every agency in the group gets early coverage.
				for i := 0; i < maxLen; i++ {
					for _, agID := range g.agencies {
						if i < len(hubsByAgency[agID]) {
							flatHubs = append(flatHubs, hubsByAgency[agID][i])
						}
					}
				}
			}
			if len(flatHubs) > 0 {
				hub := flatHubs[idx%len(flatHubs)]
				idx++
				pctx, pcancel := context.WithTimeout(ctx, 20*time.Second)
				arrs, at, fetched := fetchMovNapStopTimes(pctx, hub.stopID, hub.movLineID, false, time.Now())
				if fetched {
					now := time.Now()
					movNapObsState.mu.Lock()
					movNapObsState.byStp[hub.stopID] = movNapHubObs{
						stopID:   hub.stopID,
						at:       at,
						maxAge:   g.obsRetention,
						arrivals: arrs,
					}
					for k, o := range movNapObsState.byStp {
						retention := o.maxAge
						if retention <= 0 {
							retention = g.obsRetention
						}
						if now.Sub(o.at) > retention {
							delete(movNapObsState.byStp, k)
						}
					}
					obsCopy := make(map[string]movNapHubObs, len(movNapObsState.byStp))
					for k, o := range movNapObsState.byStp {
						obsCopy[k] = o
					}
					movNapObsState.mu.Unlock()

					// Record live vs GTFS timetable delays into /dades (in-memory only).
					if v, ok := rtCatalog.Load(hub.agencyID); ok {
						op := v.(*rtCatalogOp)
						byID, _ := movNapCfgLineMaps(movNapLiveCfgs[hub.agencyID], op)
						scoredLine := map[string]bool{}
						for _, a := range arrs {
							if !a.RealTime {
								continue
							}
							code, ok := byID[a.MovLineID]
							if !ok || scoredLine[code] {
								continue
							}
							scoredLine[code] = true
							recordScheduleLiveDelay(pctx, hub.agencyID, code, hub.stopID, hub.stopName, -1, at.Add(time.Duration(a.EtaSec)*time.Second), now)
						}
					}

					// Rebuild estimated fleet across this poller group's agencies.
					byAgency := make(map[string][]*Obj, len(g.agencies))
					for _, agID := range g.agencies {
						v, ok := rtCatalog.Load(agID)
						if !ok {
							continue
						}
						op := v.(*rtCatalogOp)
						cfg := movNapLiveCfgs[agID]
						_, byCode := movNapCfgLineMaps(cfg, op)
						var agVeh []*Obj
						for _, r := range op.Lines {
							movID := byCode[strings.ToUpper(strings.TrimSpace(r.Code))]
							if prof := op.Profiles[r.Code]; prof != nil && movID > 0 {
								agVeh = append(agVeh, movNapEstimateLineBuses(cfg, r, movID, prof, "both", obsCopy, now)...)
							}
						}
						byAgency[agID] = agVeh
					}
					updateMovNapFleetSnap(byAgency, now)
					errStreak = 0
				} else {
					errStreak++
					now := time.Now()
					if errStreak >= 3 && now.Sub(lastErrLog) >= 2*time.Minute {
						lastErrLog = now
						log.Printf("[%s] %d consecutive failed hub polls (latest: %s stop %s)", g.name, errStreak, hub.agencyID, hub.stopID)
					}
				}
				pcancel()
			}
			wait := g.pollStep
			if errStreak > 0 {
				shift := errStreak
				if shift > 3 {
					shift = 3
				}
				wait = g.pollStep * time.Duration(1<<shift)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}()
	return done
}

func startMovNapLivePoller() (stop func()) {
	if os.Getenv("ARRIBO_MOVENTIS_ALL") != "1" {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	doneLleida := startMovNapPollerGroup(ctx, movNapPollerGroup{
		name:         "Lleida",
		agencies:     []string{movLleidaAgencyID},
		initialDelay: 15 * time.Second,
		pollStep:     lleidaHubPollStep,
		obsRetention: movNapLiveCfgs[movLleidaAgencyID].obsMaxAge,
	})
	doneRegional := startMovNapPollerGroup(ctx, movNapPollerGroup{
		name:         "MoventisNAP",
		agencies:     movNapLiveOrder,
		initialDelay: 25 * time.Second,
		pollStep:     movNapHubPollStep,
		obsRetention: 20 * time.Minute,
	})
	log.Printf("[MoventisNAP] background hub pollers started for Lleida and Sarfa/Costa/TCC (ARRIBO_MOVENTIS_ALL=1)")
	return func() {
		cancel()
		<-doneLleida
		<-doneRegional
		movNapFleetLive.Store(nil)
	}
}

// movNapAllVehicles returns the latest estimated Moventis Lleida/Sarfa/Costa/TCC
// vehicles for /api/moventis?bbox=... on the homepage network map.
func movNapAllVehicles(now time.Time, box *trainBox) []any {
	snap := movNapFleetLive.Load()
	if snap == nil || len(snap.byAgency) == 0 {
		return nil
	}
	order := []string{movLleidaAgencyID, movSarfaAgencyID, movCostaAgencyID, movTccAgencyID}
	var out []any
	for _, agID := range order {
		agSnap, ok := snap.byAgency[agID]
		if !ok || len(agSnap.vehicles) == 0 {
			continue
		}
		maxAge := 20 * time.Minute
		if cfg, ok := movNapLiveCfgs[agID]; ok && cfg.obsMaxAge > 0 {
			maxAge = cfg.obsMaxAge
		}
		if now.Sub(agSnap.at) > maxAge {
			continue
		}
		for _, o := range agSnap.vehicles {
			if box != nil && !box.has(o.Num("lat"), o.Num("lon")) {
				continue
			}
			out = append(out, o)
		}
	}
	return out
}

// movNapBusLineBuses returns estimated bus positions for a single opened
// Moventis Lleida/Sarfa/Costa/TCC line, reusing hub observations and fetching
// 1-2 mid-route stops interactively if the line has no recent observation yet.
func movNapBusLineBuses(ctx context.Context, agencyID string, op *rtCatalogOp, code, direction string, now time.Time) []any {
	if os.Getenv("ARRIBO_MOVENTIS_ALL") != "1" || op == nil || op.Profiles == nil {
		return []any{}
	}
	cfg, ok := movNapLiveCfgs[agencyID]
	if !ok {
		return []any{}
	}
	prof := op.Profiles[code]
	if prof == nil || len(prof.Directions) == 0 {
		return []any{}
	}
	var route rtRoute
	for _, r := range op.Lines {
		if strings.EqualFold(r.Code, code) {
			route = r
			break
		}
	}
	if route.Code == "" {
		route.Code = code
	}
	_, byCode := movNapCfgLineMaps(cfg, op)
	movID := byCode[strings.ToUpper(strings.TrimSpace(code))]
	if movID <= 0 {
		return []any{}
	}

	movNapObsState.mu.Lock()
	obsCopy := make(map[string]movNapHubObs, len(movNapObsState.byStp))
	for k, o := range movNapObsState.byStp {
		if now.Sub(o.at) <= cfg.obsMaxAge {
			obsCopy[k] = o
		}
	}
	movNapObsState.mu.Unlock()

	objs := movNapEstimateLineBuses(cfg, route, movID, prof, direction, obsCopy, now)
	if len(objs) == 0 {
		for di := range prof.Directions {
			d := &prof.Directions[di]
			if len(d.Stops) == 0 {
				continue
			}
			mid := d.Stops[len(d.Stops)/2]
			if mid.ID == "" {
				continue
			}
			if arrs, at, fetched := fetchMovNapStopTimes(ctx, mid.ID, movID, true, now); fetched {
				obs := movNapHubObs{stopID: mid.ID, at: at, maxAge: cfg.obsMaxAge, arrivals: arrs}
				obsCopy[mid.ID] = obs
				movNapObsState.mu.Lock()
				movNapObsState.byStp[mid.ID] = obs
				movNapObsState.mu.Unlock()
			}
		}
		objs = movNapEstimateLineBuses(cfg, route, movID, prof, direction, obsCopy, now)
	}
	out := make([]any, len(objs))
	for i, o := range objs {
		out[i] = o
	}
	return out
}
