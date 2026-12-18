package main

// Moventis Lleida bus position interpolation, hub poller, and fleet queries.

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

// lleidaHubObs stores one stop's most recent Moventis GetTiemposParada snapshot.
type lleidaHubObs struct {
	stopID   string
	at       time.Time
	arrivals []lleidaArrival
}

type lleidaFleetSnap struct {
	at       time.Time
	vehicles []*Obj
}

var (
	lleidaFleetLive atomic.Pointer[lleidaFleetSnap]
	lleidaObsState  = struct {
		mu    sync.Mutex
		byStp map[string]lleidaHubObs
	}{byStp: map[string]lleidaHubObs{}}
)

// lleidaEstimateLineBuses back-projects live ("real":"S") Moventis Lleida stop
// ETAs onto each direction's GTFS stops (advancing by elapsed observation age)
// and deduplicates nearby estimates within lleidaDedupKm.
func lleidaEstimateLineBuses(route rtRoute, prof *rtLineProfile, direction string, obs map[string]lleidaHubObs, now time.Time) []*Obj {
	if prof == nil || len(prof.Directions) == 0 || len(obs) == 0 {
		return nil
	}
	ref := movLleidaAgencyID + ":" + route.Code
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
			if ageSec < 0 || ageSec > lleidaObsMaxAge.Seconds() {
				continue
			}
			for _, a := range o.arrivals {
				if !a.RealTime || !strings.EqualFold(a.LineCode, route.Code) {
					continue
				}
				remSec := a.EtaSec - ageSec
				if remSec < -30 || remSec > 30*60 {
					continue
				}
				if remSec < 0 {
					remSec = 0
				}
				backKm := (remSec / 3600.0) * lleidaCommercialKmh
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
				if math.Abs(c.busKm-k.busKm) <= lleidaDedupKm {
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
				"id", "LLEIDA_BUS_"+route.Code+"_"+vid,
				"agencyId", movLleidaAgencyID,
				"agency", "Moventis Lleida",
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
				"positionSource", "moventis_lleida_predictions",
				"predictionAgeSec", jsRound(c.ageSec),
				"delayMins", nil,
				"stale", false,
				"attribution", lleidaAttribution,
			))
		}
	}
	return out
}

type lleidaHubStop struct {
	stopID    string
	stopName  string
	movLineID int
}

// lleidaPickHubStops chooses a minimal greedy set-cover of central Lleida
// stops that together serve every known Lleida line (typically 5-7 stops).
func lleidaPickHubStops(op *rtCatalogOp) []lleidaHubStop {
	if op == nil || op.Profiles == nil {
		return nil
	}
	stopLines := map[string]map[string]bool{}
	stopNames := map[string]string{}
	stopAnyMovID := map[string]int{}
	uncovered := map[string]bool{}
	for _, r := range op.Lines {
		code := strings.ToUpper(strings.TrimSpace(r.Code))
		if isLleidaInterurbanCode(code) {
			continue
		}
		movID, ok := lleidaMovLineID[code]
		if !ok {
			continue
		}
		prof := op.Profiles[r.Code]
		if prof == nil {
			continue
		}
		uncovered[code] = true
		for _, d := range prof.Directions {
			// Prefer middle-of-route stops (not terminals) so approaching buses have positive ETAs.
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
	var hubs []lleidaHubStop
	for len(uncovered) > 0 && len(hubs) < 10 {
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
		hubs = append(hubs, lleidaHubStop{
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

func startLleidaPoller() (stop func()) {
	if os.Getenv("ARRIBO_MOVENTIS_ALL") != "1" {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
			return
		case <-time.After(15 * time.Second):
		}
		var hubs []lleidaHubStop
		idx := 0
		errStreak := 0
		var lastErrLog time.Time
		for {
			if recoverRun("Lleida", func() {
				v, ok := rtCatalog.Load(movLleidaAgencyID)
				if ok {
					op := v.(*rtCatalogOp)
					if len(hubs) == 0 {
						hubs = lleidaPickHubStops(op)
					}
					if len(hubs) > 0 {
						hub := hubs[idx%len(hubs)]
						idx++
						pctx, pcancel := context.WithTimeout(ctx, 20*time.Second)
						defer pcancel()
						arrs, at, fetched := fetchLleidaStopTimes(pctx, hub.stopID, hub.movLineID, false, time.Now())
						if fetched {
							now := time.Now()
							var obsCopy map[string]lleidaHubObs
							func() {
								lleidaObsState.mu.Lock()
								defer lleidaObsState.mu.Unlock()
								lleidaObsState.byStp[hub.stopID] = lleidaHubObs{stopID: hub.stopID, at: at, arrivals: arrs}
								for k, o := range lleidaObsState.byStp {
									if now.Sub(o.at) > lleidaObsMaxAge {
										delete(lleidaObsState.byStp, k)
									}
								}
								obsCopy = make(map[string]lleidaHubObs, len(lleidaObsState.byStp))
								for k, o := range lleidaObsState.byStp {
									obsCopy[k] = o
								}
							}()

							// Record live vs GTFS timetable delays into /dades (in-memory only).
							scoredLine := map[string]bool{}
							for _, a := range arrs {
								if !a.RealTime || scoredLine[a.LineCode] {
									continue
								}
								scoredLine[a.LineCode] = true
								recordScheduleLiveDelay(pctx, movLleidaAgencyID, a.LineCode, hub.stopID, hub.stopName, -1, at.Add(time.Duration(a.EtaSec)*time.Second), now)
							}

							// Rebuild estimated fleet across all Lleida lines.
							var vehicles []*Obj
							for _, r := range op.Lines {
								if prof := op.Profiles[r.Code]; prof != nil {
									vehicles = append(vehicles, lleidaEstimateLineBuses(r, prof, "both", obsCopy, now)...)
								}
							}
							lleidaFleetLive.Store(&lleidaFleetSnap{at: now, vehicles: vehicles})
							errStreak = 0
						} else {
							errStreak++
							now := time.Now()
							if errStreak >= 3 && now.Sub(lastErrLog) >= 2*time.Minute {
								lastErrLog = now
								log.Printf("[Lleida] %d consecutive failed hub polls (latest: stop %s)", errStreak, hub.stopID)
							}
						}
					}
				}
			}) {
				errStreak++
			}
			wait := lleidaHubPollStep
			if errStreak > 0 {
				shift := errStreak
				if shift > 3 {
					shift = 3
				}
				wait = lleidaHubPollStep * time.Duration(1<<shift)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}()
	log.Printf("[Lleida] background hub poller started (ARRIBO_MOVENTIS_ALL=1)")
	return func() {
		cancel()
		<-done
		lleidaFleetLive.Store(nil)
	}
}

// lleidaAllVehicles returns the latest estimated Autobusos de Lleida vehicles
// for /api/moventis?bbox=... on the homepage network map.
func lleidaAllVehicles(now time.Time, box *trainBox) []any {
	snap := lleidaFleetLive.Load()
	if snap == nil || len(snap.vehicles) == 0 || now.Sub(snap.at) > lleidaObsMaxAge {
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

// lleidaVehicleCounts counts active Autobusos de Lleida vehicles directly from
// the atomic snapshot without allocating an intermediate []any slice.
func lleidaVehicleCounts(now time.Time, box *trainBox) feedVehicleCounts {
	snap := lleidaFleetLive.Load()
	if snap == nil || len(snap.vehicles) == 0 || now.Sub(snap.at) > lleidaObsMaxAge {
		return feedVehicleCounts{}
	}
	return countSnapshotVehicles(snap.vehicles, box)
}

// lleidaIngestExternalHubObs records a Lleida interurban hub observation
// polled by startMovNapLivePoller into lleidaObsState and refreshes
// lleidaFleetLive so interurban buses appear on the map without duplication.
func lleidaIngestExternalHubObs(stopID string, at time.Time, arrs []movNapArrival, now time.Time) {
	if stopID == "" {
		return
	}
	converted := make([]lleidaArrival, 0, len(arrs))
	for _, a := range arrs {
		if code, ok := lleidaCodeByMovID[a.MovLineID]; ok {
			converted = append(converted, lleidaArrival{
				LineCode: code,
				Headsign: a.Headsign,
				EtaSec:   a.EtaSec,
				RealTime: a.RealTime,
			})
		}
	}
	var obsCopy map[string]lleidaHubObs
	func() {
		lleidaObsState.mu.Lock()
		defer lleidaObsState.mu.Unlock()
		lleidaObsState.byStp[stopID] = lleidaHubObs{stopID: stopID, at: at, arrivals: converted}
		for k, o := range lleidaObsState.byStp {
			if now.Sub(o.at) > lleidaObsMaxAge {
				delete(lleidaObsState.byStp, k)
			}
		}
		obsCopy = make(map[string]lleidaHubObs, len(lleidaObsState.byStp))
		for k, o := range lleidaObsState.byStp {
			obsCopy[k] = o
		}
	}()

	if v, ok := rtCatalog.Load(movLleidaAgencyID); ok {
		op := v.(*rtCatalogOp)
		var vehicles []*Obj
		for _, r := range op.Lines {
			if prof := op.Profiles[r.Code]; prof != nil {
				vehicles = append(vehicles, lleidaEstimateLineBuses(r, prof, "both", obsCopy, now)...)
			}
		}
		lleidaFleetLive.Store(&lleidaFleetSnap{at: now, vehicles: vehicles})
	}
}

// lleidaBusLineBuses returns estimated bus positions for a single opened Lleida
// line, reusing hub observations and fetching 1-2 mid-route stops interactively
// if the line has no recent observation yet.
func lleidaBusLineBuses(ctx context.Context, op *rtCatalogOp, code, direction string, now time.Time) []any {
	interurban := isLleidaInterurbanCode(code)
	if interurban {
		if os.Getenv("ARRIBO_MOVENTIS_VALLES") != "1" && os.Getenv("ARRIBO_MOVENTIS_ALL") != "1" {
			return []any{}
		}
	} else if os.Getenv("ARRIBO_MOVENTIS_ALL") != "1" {
		return []any{}
	}
	if op == nil || op.Profiles == nil {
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

	var obsCopy map[string]lleidaHubObs
	func() {
		lleidaObsState.mu.Lock()
		defer lleidaObsState.mu.Unlock()
		obsCopy = make(map[string]lleidaHubObs, len(lleidaObsState.byStp))
		for k, o := range lleidaObsState.byStp {
			if now.Sub(o.at) <= lleidaObsMaxAge {
				obsCopy[k] = o
			}
		}
	}()

	objs := lleidaEstimateLineBuses(route, prof, direction, obsCopy, now)
	if len(objs) == 0 {
		if movID, ok := lleidaMovLineID[strings.ToUpper(strings.TrimSpace(code))]; ok {
			var stopIDs []string
			seenStop := map[string]bool{}
			for di := range prof.Directions {
				d := &prof.Directions[di]
				dirStr := strconv.Itoa(d.DirectionID)
				if direction != "both" && direction != "" && dirStr != direction {
					continue
				}
				if len(d.Stops) == 0 {
					continue
				}
				mid := d.Stops[len(d.Stops)/2]
				if mid.ID == "" || seenStop[mid.ID] {
					continue
				}
				seenStop[mid.ID] = true
				stopIDs = append(stopIDs, mid.ID)
			}
			if len(stopIDs) > 0 {
				var (
					fmu     sync.Mutex
					wg      sync.WaitGroup
					fetched []lleidaHubObs
				)
				sem := make(chan struct{}, 4)
				for _, sid := range stopIDs {
					wg.Add(1)
					go func(stopID string) {
						defer wg.Done()
						recoverRun("Lleida:busLineBuses", func() {
							select {
							case sem <- struct{}{}:
								defer func() { <-sem }()
							case <-ctx.Done():
								return
							}
							arrs, at, ok := fetchLleidaStopTimes(ctx, stopID, movID, true, now)
							if !ok {
								return
							}
							fmu.Lock()
							fetched = append(fetched, lleidaHubObs{stopID: stopID, at: at, arrivals: arrs})
							fmu.Unlock()
						})
					}(sid)
				}
				wg.Wait()
				if len(fetched) > 0 {
					lleidaObsState.mu.Lock()
					for _, o := range fetched {
						obsCopy[o.stopID] = o
						lleidaObsState.byStp[o.stopID] = o
					}
					lleidaObsState.mu.Unlock()
					objs = lleidaEstimateLineBuses(route, prof, direction, obsCopy, now)
				}
			}
		}
	}
	out := make([]any, len(objs))
	for i, o := range objs {
		out[i] = o
	}
	return out
}
