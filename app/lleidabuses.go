package main

// Where Lleida's buses are, from what is predicted at the stops.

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

type lleidaFleetSnap = estimatedFleet

var (
	lleidaFleetLive atomic.Pointer[lleidaFleetSnap]
	lleidaObsState  = struct {
		mu    sync.Mutex
		byStp map[string]lleidaHubObs
	}{byStp: map[string]lleidaHubObs{}}
)

// lleidaEstimateLineBusRecords back-projects live ("real":"S") Moventis Lleida
// stop ETAs onto each direction's GTFS stops and returns read-time ageable
// records anchored to each stop's observation timestamp.
func lleidaEstimateLineBusRecords(route rtRoute, prof *rtLineProfile, direction string, obs map[string]lleidaHubObs, now time.Time) []estimatedBusRecord {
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
		dir        *rtLineDirection
		stopIdx    int
		obsAt      time.Time
		baseEtaSec float64
		etaSec     float64
		ageSec     float64
		busKm      float64
	}
	var out []estimatedBusRecord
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
				if !a.RealTime || !strings.EqualFold(a.LineCode, route.Code) || arrivalDirection(prof, st.ID, a.Headsign) != dirStr {
					continue
				}
				remSec := a.EtaSec - ageSec
				if remSec < estimatedBusElapsedGraceSec || remSec > 30*60 {
					continue
				}
				if remSec < 0 {
					remSec = 0
				}
				backKm := (remSec / 3600.0) * lleidaCommercialKmh
				busKm, onRoute := estimatedKmFromOrigin(cum[si], backKm)
				if !onRoute {
					continue
				}
				cands = append(cands, cand{
					dir:        d,
					stopIdx:    si,
					obsAt:      o.at,
					baseEtaSec: a.EtaSec,
					etaSec:     remSec,
					ageSec:     ageSec,
					busKm:      busKm,
				})
			}
		}
		sort.Slice(cands, func(i, j int) bool { return cands[i].etaSec < cands[j].etaSec })
		var kept []cand
		for _, c := range cands {
			dup := false
			for _, k := range kept {
				// The same bus from a stop further on: the guess drifts with the distance.
				if math.Abs(c.busKm-k.busKm) <= lleidaDedupKm+0.2*math.Abs(cum[c.stopIdx]-cum[k.stopIdx]) {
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
			obj := O(
				"id", "LLEIDA_BUS_"+route.Code+"_"+vid,
				"agencyId", movLleidaAgencyID,
				"agency", "Moventis Lleida",
				"mode", "bus",
				"vehicleId", vid,
				"vehicleRef", vid,
				"label", route.Code+"-"+vid,
				"lineId", ref,
				"lineCode", route.displayCode(),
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
			)
			out = append(out, newEstimatedBusRecord(obj, c.obsAt, c.baseEtaSec, true, lleidaObsMaxAge))
		}
	}
	return out
}

// lleidaEstimateLineBuses back-projects live ("real":"S") Moventis Lleida stop
// ETAs onto each direction's GTFS stops (advancing by elapsed observation age)
// and deduplicates nearby estimates within lleidaDedupKm.
func lleidaEstimateLineBuses(route rtRoute, prof *rtLineProfile, direction string, obs map[string]lleidaHubObs, now time.Time) []*Obj {
	records := lleidaEstimateLineBusRecords(route, prof, direction, obs, now)
	if len(records) == 0 {
		return nil
	}
	out := make([]*Obj, 0, len(records))
	for i := range records {
		if o := records[i].toJSON(now); o != nil {
			out = append(out, o)
		}
	}
	return out
}

type lleidaHubStop struct {
	stopID    string
	stopName  string
	movLineID int
}

// lleidaPickHubStops chooses the stops that together show the most of every
// urban line, each way (coverstops.go).
func lleidaPickHubStops(op *rtCatalogOp) []lleidaHubStop {
	movID := func(code string) int { return lleidaMovLineID[strings.ToUpper(strings.TrimSpace(code))] }
	var hubs []lleidaHubStop
	for _, s := range pickCoverStops(op, func(code string) bool {
		return movID(code) > 0 && !isLleidaInterurbanCode(strings.ToUpper(strings.TrimSpace(code)))
	}, lleidaMaxHubs, lleidaHubMinGain) {
		hubs = append(hubs, lleidaHubStop{stopID: s.stopID, stopName: s.stopName, movLineID: movID(s.code)})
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
						pctx, pcancel := context.WithTimeout(ctx, movHubWait)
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
							recordLleidaPollerLiveDelays(pctx, op, hub.stopID, hub.stopName, arrs, at, now)

							// Rebuild estimated fleet across all Lleida lines.
							var vehicles []estimatedBusRecord
							for _, r := range op.Lines {
								if prof := op.Profiles[r.Code]; prof != nil {
									vehicles = append(vehicles, lleidaEstimateLineBusRecords(r, prof, "both", obsCopy, now)...)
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
	return materializeEstimatedBusRecords(lleidaFleetLive.Load().since(now.Add(-lleidaObsMaxAge)), now, box)
}

// lleidaVehicleCounts counts active Autobusos de Lleida vehicles directly from
// the atomic snapshot without allocating an intermediate []any slice.
func lleidaVehicleCounts(now time.Time, box *trainBox) feedVehicleCounts {
	return countEstimatedBusRecords(lleidaFleetLive.Load().since(now.Add(-lleidaObsMaxAge)), now, box)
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
		var vehicles []estimatedBusRecord
		for _, r := range op.Lines {
			if prof := op.Profiles[r.Code]; prof != nil {
				vehicles = append(vehicles, lleidaEstimateLineBusRecords(r, prof, "both", obsCopy, now)...)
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
