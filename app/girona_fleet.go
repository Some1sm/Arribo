package main

// TMG Girona bus position interpolation, line cache, and background fleet poller.

import (
	"context"
	"fmt"
	"log"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Per-line TTL cache for estimated TMG Girona city bus positions.
type gironaLineCacheEntry struct {
	at    time.Time
	buses []any
}

var gironaLineCache = struct {
	mu      sync.Mutex
	entries map[string]gironaLineCacheEntry
}{entries: map[string]gironaLineCacheEntry{}}

// gironaEstimateLineBusesFromSamples back-projects live appbus stop
// predictions ("N min" / "Imminent") onto the GTFS stop polyline for each
// direction and deduplicates nearby predictions within gironaDedupKm (keeping
// the closer/smaller-ETA observation).
func gironaEstimateLineBusesFromSamples(agencyID string, route rtRoute, prof *rtLineProfile, direction string, samples map[string][]gironaArrival, now time.Time) []any {
	buses := []any{}
	if prof == nil || len(prof.Directions) == 0 || len(samples) == 0 {
		return buses
	}
	if agencyID == "" {
		agencyID = gironaAgencyID
	}
	ref := agencyID + ":" + route.Code
	agencyName := gironaAgencyName(agencyID)
	color := route.Color
	if color == "" {
		color = "#007a5a"
	}
	textColor := route.TextColor
	if textColor == "" {
		textColor = "#FFFFFF"
	}

	type cand struct {
		dir     *rtLineDirection
		stopIdx int
		etaMin  int
		busKm   float64
	}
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
			arrs, ok := samples[dirStr+"\x00"+st.ID]
			if !ok || len(arrs) == 0 {
				continue
			}
			for _, a := range arrs {
				if !a.RealTime || a.MinutesAway < 0 || a.MinutesAway > 25 {
					continue
				}
				backKm := (float64(a.MinutesAway) / 60.0) * gironaCommercialKmh
				busKm := cum[si] - backKm
				if busKm < 0 {
					busKm = 0
				}
				cands = append(cands, cand{dir: d, stopIdx: si, etaMin: a.MinutesAway, busKm: busKm})
			}
		}
		// Keep closest/smallest-ETA observations first, deduplicating within gironaDedupKm.
		sort.Slice(cands, func(i, j int) bool {
			return cands[i].etaMin < cands[j].etaMin
		})
		var kept []cand
		for _, c := range cands {
			dup := false
			for _, k := range kept {
				if math.Abs(c.busKm-k.busKm) <= gironaDedupKm {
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
			if c.etaMin == 0 {
				status = "STOPPED_AT"
				nextIdx = c.stopIdx
				lat = d.Stops[c.stopIdx].Lat
				lon = d.Stops[c.stopIdx].Lon
			}
			nextStop := d.Stops[nextIdx]
			vid := fmt.Sprintf("EST_%s_%d", dirStr, idx+1)
			buses = append(buses, O(
				"id", "GIRONA_BUS_"+route.Code+"_"+vid,
				"agencyId", agencyID,
				"agency", agencyName,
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
				"nextStopEtaSec", float64(c.etaMin*60),
				"currentStatus", status,
				"isEstimated", true,
				"isRealTime", false,
				"isTheoretical", false,
				"isGhostVehicle", false,
				"unofficial", true,
				"positionSource", "girona_stop_predictions",
				"predictionAgeSec", 0.0,
				"delayMins", nil,
				"stale", false,
				"attribution", gironaAttribution,
			))
		}
	}
	return buses
}

// gironaBusLineBuses samples up to gironaSamplePerDir stops per visible
// direction via Girona's appbus endpoint (sharing the 20 s per-stop cache
// plus a 20 s per-line cache) to estimate bus positions on the single-line view.
func gironaBusLineBuses(ctx context.Context, agencyID string, op *rtCatalogOp, code, direction string, now time.Time) []any {
	if !gironaEnabled() || op == nil || op.Profiles == nil {
		return []any{}
	}
	if agencyID == "" {
		agencyID = gironaAgencyID
	}
	lineNum := gironaAppBusLineNumber(agencyID, code)
	if lineNum == "" {
		return []any{}
	}
	prof := op.Profiles[code]
	if prof == nil || len(prof.Directions) == 0 {
		return []any{}
	}
	cacheKey := agencyID + "\x00" + strings.ToUpper(strings.TrimSpace(code)) + "\x00" + direction
	if out, hit := func() ([]any, bool) {
		gironaLineCache.mu.Lock()
		defer gironaLineCache.mu.Unlock()
		if e, ok := gironaLineCache.entries[cacheKey]; ok && now.Sub(e.at) <= gironaCacheTTL {
			return append([]any(nil), e.buses...), true
		}
		return nil, false
	}(); hit {
		return out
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

	type reqItem struct {
		dirStr  string
		dirWord string
		stopID  string
		codi    string
	}
	var reqs []reqItem
	seen := map[string]bool{}
	for i := range prof.Directions {
		d := &prof.Directions[i]
		dirStr := strconv.Itoa(d.DirectionID)
		if direction != "both" && direction != "" && dirStr != direction {
			continue
		}
		dirWord := "anada"
		if d.DirectionID == 1 {
			dirWord = "tornada"
		}
		for _, idx := range tmbSampleStopIndices(len(d.Stops), gironaSamplePerDir) {
			st := d.Stops[idx]
			codi := gironaStopCodi(agencyID, st)
			k := dirStr + "\x00" + st.ID
			if st.ID != "" && codi != "" && !seen[k] {
				seen[k] = true
				reqs = append(reqs, reqItem{dirStr: dirStr, dirWord: dirWord, stopID: st.ID, codi: codi})
			}
		}
	}
	if len(reqs) == 0 {
		return []any{}
	}

	samples := make(map[string][]gironaArrival, len(reqs))
	var smu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, r := range reqs {
		wg.Add(1)
		go func(item reqItem) {
			defer wg.Done()
			recoverRun("Girona:busLineBuses", func() {
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				arr, _, ok := fetchGironaAppBus(ctx, lineNum, item.dirWord, item.codi, now)
				if !ok || len(arr) == 0 {
					return
				}
				smu.Lock()
				defer smu.Unlock()
				samples[item.dirStr+"\x00"+item.stopID] = arr
			})
		}(r)
	}
	wg.Wait()

	buses := gironaEstimateLineBusesFromSamples(agencyID, route, prof, direction, samples, now)

	// Record live prediction vs GTFS timetable delays into /dades (in-memory only).
	for di := range prof.Directions {
		d := &prof.Directions[di]
		dirStr := strconv.Itoa(d.DirectionID)
		for _, st := range d.Stops {
			arrs, ok := samples[dirStr+"\x00"+st.ID]
			if !ok || len(arrs) == 0 {
				continue
			}
			for _, a := range arrs {
				if a.RealTime && a.MinutesAway >= 0 && a.MinutesAway <= 25 {
					recordScheduleLiveDelay(ctx, agencyID, route.Code, st.ID, st.Name, d.DirectionID, now.Add(time.Duration(a.MinutesAway)*time.Minute), now)
					break // score soonest live bus per sampled stop
				}
			}
		}
	}

	func() {
		gironaLineCache.mu.Lock()
		defer gironaLineCache.mu.Unlock()
		if len(gironaLineCache.entries) >= gironaLineCacheMax {
			for k, v := range gironaLineCache.entries {
				if now.Sub(v.at) > gironaCacheTTL {
					delete(gironaLineCache.entries, k)
				}
			}
			if len(gironaLineCache.entries) >= gironaLineCacheMax {
				gironaLineCache.entries = map[string]gironaLineCacheEntry{}
			}
		}
		gironaLineCache.entries[cacheKey] = gironaLineCacheEntry{at: now, buses: append([]any(nil), buses...)}
	}()

	return buses
}

// Background poller for TMG Girona city buses so estimated live pins appear
// on the homepage network map (1 line every 12 s across ~8 lines = ~96 s cycle).
const (
	gironaPollStep   = 12 * time.Second
	gironaLineMaxAge = 4 * time.Minute
)

type gironaFleetSnap struct {
	at       time.Time
	vehicles []*Obj
}

var gironaFleetLive atomic.Pointer[gironaFleetSnap]

func startGironaPoller() (stop func()) {
	if os.Getenv("ARRIBO_GIRONA") != "1" {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		byLine := map[string]struct {
			at    time.Time
			buses []*Obj
		}{}
		idx := 0
		errStreak := 0
		var lastErrLog time.Time
		publish := func(now time.Time) {
			var out []*Obj
			for k, v := range byLine {
				if now.Sub(v.at) > gironaLineMaxAge {
					delete(byLine, k)
					continue
				}
				out = append(out, v.buses...)
			}
			gironaFleetLive.Store(&gironaFleetSnap{at: now, vehicles: out})
		}
		// Short initial delay so GTFS catalog finishes loading first.
		select {
		case <-ctx.Done():
			return
		case <-time.After(8 * time.Second):
		}
		for {
			if recoverRun("Girona", func() {
				type pollTarget struct {
					agencyID string
					op       *rtCatalogOp
					code     string
				}
				var targets []pollTarget
				if v, ok := rtCatalog.Load(gironaAgencyID); ok {
					op := v.(*rtCatalogOp)
					for _, line := range op.Lines {
						if isGironaAppBusLine(gironaAgencyID, line.Code) {
							targets = append(targets, pollTarget{agencyID: gironaAgencyID, op: op, code: line.Code})
						}
					}
				}
				if v, ok := rtCatalog.Load(gencatBusAgencyID); ok {
					op := v.(*rtCatalogOp)
					for _, line := range op.Lines {
						if isGironaAppBusLine(gencatBusAgencyID, line.Code) {
							targets = append(targets, pollTarget{agencyID: gencatBusAgencyID, op: op, code: line.Code})
						}
					}
				}
				if len(targets) > 0 {
					t := targets[idx%len(targets)]
					idx++
					pctx, pcancel := context.WithTimeout(ctx, 15*time.Second)
					defer pcancel()
					raw := gironaBusLineBuses(pctx, t.agencyID, t.op, t.code, "both", time.Now())
					now := time.Now()
					objs := make([]*Obj, 0, len(raw))
					for _, item := range raw {
						if o, _ := item.(*Obj); o != nil {
							objs = append(objs, o)
						}
					}
					key := t.agencyID + ":" + t.code
					byLine[key] = struct {
						at    time.Time
						buses []*Obj
					}{at: now, buses: objs}
					publish(now)
					if len(objs) == 0 {
						errStreak++
						if errStreak >= 5 && now.Sub(lastErrLog) >= 2*time.Minute {
							lastErrLog = now
							log.Printf("[Girona] %d consecutive empty line polls (latest: %s)", errStreak, key)
						}
					} else {
						errStreak = 0
					}
				}
			}) {
				errStreak++
			}
			wait := gironaPollStep
			if errStreak >= 5 {
				shift := errStreak - 4
				if shift > 3 {
					shift = 3
				}
				wait = gironaPollStep * time.Duration(1<<shift)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}()
	log.Printf("[Girona] background bus estimator started (ARRIBO_GIRONA=1)")
	return func() {
		cancel()
		<-done
		gironaFleetLive.Store(nil)
	}
}

// gironaAllVehicles returns the latest estimated TMG Girona city buses for
// /api/moventis?bbox=... on the homepage network map.
func gironaAllVehicles(now time.Time, box *trainBox) []any {
	snap := gironaFleetLive.Load()
	if snap == nil || len(snap.vehicles) == 0 || now.Sub(snap.at) > gironaLineMaxAge {
		return nil
	}
	out := make([]any, 0, len(snap.vehicles))
	for _, o := range snap.vehicles {
		if box != nil && !box.has(o.Num("lat"), o.Num("lon")) {
			continue
		}
		out = append(out, o)
	}
	return out
}

// gironaVehicleCounts counts active TMG Girona buses directly from the atomic
// snapshot without allocating an intermediate []any slice.
func gironaVehicleCounts(now time.Time, box *trainBox) feedVehicleCounts {
	snap := gironaFleetLive.Load()
	if snap == nil || len(snap.vehicles) == 0 || now.Sub(snap.at) > gironaLineMaxAge {
		return feedVehicleCounts{}
	}
	return countSnapshotVehicles(snap.vehicles, box)
}
