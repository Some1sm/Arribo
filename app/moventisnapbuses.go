package main

// Where the buses of Moventis' other companies are, from what is
// predicted at the stops.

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

type movNapHubObs struct {
	stopID   string
	at       time.Time
	arrivals []movNapArrival
}

type movNapFleetSnap struct {
	at       time.Time
	byAgency map[string][]estimatedBusRecord
	vehicles []estimatedBusRecord
}

var (
	movNapFleetLive atomic.Pointer[movNapFleetSnap]
	movNapObsState  = struct {
		mu    sync.Mutex
		byStp map[string]movNapHubObs
	}{byStp: map[string]movNapHubObs{}}
)

// movNapEstimateLineBusRecords back-projects live ("real":"S") Moventis stop
// ETAs onto each direction's GTFS stops and returns read-time ageable records
// tagged with each agency's obsMaxAge.
func movNapEstimateLineBusRecords(cfg movNapLiveCfg, route rtRoute, movID int, prof *rtLineProfile, direction string, obs map[string]movNapHubObs, now time.Time) []estimatedBusRecord {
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
			if ageSec < 0 || ageSec > cfg.obsMaxAge.Seconds() {
				continue
			}
			for _, a := range o.arrivals {
				if !a.RealTime || a.MovLineID != movID || arrivalDirection(prof, st.ID, a.Headsign) != dirStr {
					continue
				}
				remSec := a.EtaSec - ageSec
				if remSec < estimatedBusElapsedGraceSec || remSec > cfg.maxEtaSec {
					continue
				}
				if remSec < 0 {
					remSec = 0
				}
				backKm := (remSec / 3600.0) * cfg.commercialKmh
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
				if math.Abs(c.busKm-k.busKm) <= cfg.dedupKm+0.3*math.Abs(cum[c.stopIdx]-cum[k.stopIdx]) {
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
				"id", cfg.idPrefix+route.Code+"_"+vid,
				"agencyId", cfg.agencyID,
				"agency", cfg.agencyName,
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
				"positionSource", cfg.sourceTag,
				"predictionAgeSec", jsRound(c.ageSec),
				"delayMins", nil,
				"stale", false,
				"attribution", cfg.attribution,
			)
			out = append(out, newEstimatedBusRecord(obj, c.obsAt, c.baseEtaSec, true, cfg.obsMaxAge))
		}
	}
	return out
}

// movNapEstimateLineBuses back-projects live ("real":"S") Moventis stop ETAs
// onto each direction's GTFS stops and deduplicates nearby estimates.
func movNapEstimateLineBuses(cfg movNapLiveCfg, route rtRoute, movID int, prof *rtLineProfile, direction string, obs map[string]movNapHubObs, now time.Time) []*Obj {
	records := movNapEstimateLineBusRecords(cfg, route, movID, prof, direction, obs, now)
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
	prec := cachedBusCatalogPrecedence()
	_, byCode := movNapLineMaps(op)
	stopLines := map[string]map[string]bool{}
	stopNames := map[string]string{}
	stopAnyMovID := map[string]int{}
	uncovered := map[string]bool{}
	for _, r := range op.Lines {
		if prec.isSuppressed(agencyID, r.Code) {
			continue
		}
		code := strings.ToUpper(strings.TrimSpace(r.Code))
		movID, ok := byCode[code]
		if !ok || movID <= 0 {
			continue
		}
		prof := op.Profiles[r.Code]
		if prof == nil || prof.IsOnDemandService {
			continue
		}
		if agencyID == movSarbusAgencyID && isMovSarbusNonLiveRoute(r.Code, prof) {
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

func startMovNapLivePoller() (stop func()) {
	napOn := os.Getenv("ARRIBO_MOVENTIS_ALL") == "1"
	vallesOn := os.Getenv("ARRIBO_MOVENTIS_VALLES") == "1"
	if !napOn && !vallesOn {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	var staticWG sync.WaitGroup
	if vallesOn {
		staticWG.Add(1)
		go func() {
			defer staticWG.Done()
			runMovVallesStaticSync(ctx)
		}()
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
			return
		case <-time.After(movNapStartupDelay):
		}
		hubsByAgency := map[string][]movNapHubStop{}
		var vallesLleidaHubs []movNapHubStop
		var vallesLineCount, lleidaLineCount int
		var lastPrec *busCatalogPrecedence
		var flatHubs []movNapHubStop
		idx := 0
		errStreak := 0
		var lastErrLog time.Time
		for {
			if recoverRun("MoventisNAP", func() {
				rebuilt := false
				if curPrec := cachedBusCatalogPrecedence(); curPrec != lastPrec {
					lastPrec = curPrec
					clear(hubsByAgency)
					vallesLineCount, lleidaLineCount = -1, -1
					rebuilt = true
				}
				if napOn {
					for _, agID := range movNapLiveOrder {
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
				}
				if vallesOn {
					// moventis_valles holds every Vallès seed while the Sarbus
					// timetable is off, and only the lines it does not have
					// while it is on; either way its hubs share the budget
					// with the Lleida interurban lines.
					var vallesOp, lleidaOp *rtCatalogOp
					if v, ok := rtCatalog.Load(movVallesAgencyID); ok {
						vallesOp = filterMovVallesOpForNap(v.(*rtCatalogOp))
					}
					if v, ok := rtCatalog.Load(movLleidaAgencyID); ok {
						lleidaOp = v.(*rtCatalogOp)
					}
					vc, lc := 0, 0
					if vallesOp != nil {
						vc = len(vallesOp.Lines)
					}
					if lleidaOp != nil {
						lc = len(lleidaOp.Lines)
					}
					if vc != vallesLineCount || lc != lleidaLineCount {
						vallesLineCount, lleidaLineCount = vc, lc
						vallesLleidaHubs = movPickVallesLleidaHubs(vallesOp, lleidaOp, movVallesMaxHubs)
						rebuilt = true
					}
				}
				if rebuilt {
					flatHubs = nil
					var groups [][]movNapHubStop
					if napOn {
						for _, agID := range movNapLiveOrder {
							if len(hubsByAgency[agID]) > 0 {
								groups = append(groups, hubsByAgency[agID])
							}
						}
					}
					if vallesOn && len(vallesLleidaHubs) > 0 {
						groups = append(groups, vallesLleidaHubs)
					}
					maxLen := 0
					for _, g := range groups {
						if len(g) > maxLen {
							maxLen = len(g)
						}
					}
					// Interleave agencies so Sarfa, Costa, TCC, Sarbus, and Vallès/Lleida interurban all get early coverage.
					for i := 0; i < maxLen; i++ {
						for _, g := range groups {
							if i < len(g) {
								flatHubs = append(flatHubs, g[i])
							}
						}
					}
				}
				if len(flatHubs) > 0 {
					hub := flatHubs[idx%len(flatHubs)]
					idx++
					pctx, pcancel := context.WithTimeout(ctx, movHubWait)
					defer pcancel()
					arrs, at, fetched := fetchMovNapStopTimes(pctx, hub.stopID, hub.movLineID, false, movNapNow())
					if fetched {
						now := movNapNow()
						var obsCopy map[string]movNapHubObs
						func() {
							movNapObsState.mu.Lock()
							defer movNapObsState.mu.Unlock()
							movNapObsState.byStp[hub.stopID] = movNapHubObs{stopID: hub.stopID, at: at, arrivals: arrs}
							for k, o := range movNapObsState.byStp {
								if now.Sub(o.at) > 20*time.Minute {
									delete(movNapObsState.byStp, k)
								}
							}
							obsCopy = make(map[string]movNapHubObs, len(movNapObsState.byStp))
							for k, o := range movNapObsState.byStp {
								obsCopy[k] = o
							}
						}()

						// Feed Lleida interurban hub observations into lleidaObsState / lleidaFleetLive
						// so vehicles are surfaced cleanly without duplicating between pollers.
						if hub.agencyID == movLleidaAgencyID {
							lleidaIngestExternalHubObs(hub.stopID, at, arrs, now)
						}

						// Record live vs GTFS timetable delays into /dades (in-memory only).
						if hub.agencyID != movVallesAgencyID {
							if v, ok := rtCatalog.Load(hub.agencyID); ok {
								recordMovNapPollerLiveDelays(pctx, v.(*rtCatalogOp), hub.agencyID, hub.stopID, hub.stopName, arrs, at, now)
							}
						}

						// Rebuild estimated fleet across active Moventis NAP + Vallès agencies.
						prec := cachedBusCatalogPrecedence()
						ambEntry := ambFreshCatalogEntry(now)
						var fleetAgencies []string
						if napOn {
							fleetAgencies = append(fleetAgencies, movNapLiveOrder...)
						}
						if vallesOn {
							fleetAgencies = append(fleetAgencies, movVallesAgencyID)
						}
						byAgency := map[string][]estimatedBusRecord{}
						var all []estimatedBusRecord
						for _, agID := range fleetAgencies {
							v, ok := rtCatalog.Load(agID)
							if !ok {
								continue
							}
							op := v.(*rtCatalogOp)
							if agID == movVallesAgencyID {
								op = filterMovVallesOpForNap(op)
								if op == nil {
									continue
								}
							}
							cfg := movNapLiveCfgs[agID]
							_, byCode := movNapLineMaps(op)
							var agVeh []estimatedBusRecord
							for _, r := range op.Lines {
								if prec.isSuppressed(agID, r.Code) {
									continue
								}
								if ambEntry.hasFreshRoute(agID, r.Code, now) {
									continue
								}
								movID := byCode[strings.ToUpper(strings.TrimSpace(r.Code))]
								prof := op.Profiles[r.Code]
								if prof == nil || movID <= 0 || prof.IsOnDemandService {
									continue
								}
								if agID == movSarbusAgencyID && isMovSarbusNonLiveRoute(r.Code, prof) {
									continue
								}
								agVeh = append(agVeh, movNapEstimateLineBusRecords(cfg, r, movID, prof, "both", obsCopy, now)...)
							}
							byAgency[agID] = agVeh
							all = append(all, agVeh...)
						}
						movNapFleetLive.Store(&movNapFleetSnap{at: now, byAgency: byAgency, vehicles: all})
						errStreak = 0
					} else {
						errStreak++
						now := movNapNow()
						if errStreak >= 3 && now.Sub(lastErrLog) >= 2*time.Minute {
							lastErrLog = now
							log.Printf("[MoventisNAP] %d consecutive failed hub polls (latest: %s stop %s)", errStreak, hub.agencyID, hub.stopID)
						}
					}
				}
			}) {
				errStreak++
			}
			wait := movNapHubPollStep
			if errStreak > 0 {
				shift := errStreak
				if shift > 3 {
					shift = 3
				}
				wait = movNapHubPollStep * time.Duration(1<<shift)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}()
	log.Printf("[MoventisNAP] background hub poller started (all=%v valles=%v)", napOn, vallesOn)
	return func() {
		cancel()
		<-done
		staticWG.Wait()
		movNapFleetLive.Store(nil)
		if vallesOn {
			rtCatalog.Delete(movVallesAgencyID)
			movLleidaInterurbanStatic.Store(nil)
		}
	}
}

func movNapVehicleSuppressed(o *Obj, prec *busCatalogPrecedence, ambEntry *ambCatalogCacheEntry, now time.Time) bool {
	if o == nil {
		return false
	}
	agID := o.Str("agencyId")
	code := o.Str("lineCode")
	if agID == "" || code == "" {
		return false
	}
	if prec.isSuppressed(agID, code) {
		return true
	}
	return ambEntry.hasFreshRoute(agID, code, now)
}

// movNapAllVehicles returns the latest estimated Moventis Sarfa/Costa/TCC
// vehicles for /api/moventis?bbox=... on the homepage network map.
func movNapAllVehicles(now time.Time, box *trainBox) []any {
	snap := movNapFleetLive.Load()
	if snap == nil || len(snap.vehicles) == 0 {
		return nil
	}
	prec := cachedBusCatalogPrecedence()
	ambEntry := ambFreshCatalogEntry(now)
	active := make([]estimatedBusRecord, 0, len(snap.vehicles))
	for _, rec := range snap.vehicles {
		if movNapVehicleSuppressed(rec.base, prec, ambEntry, now) {
			continue
		}
		active = append(active, rec)
	}
	return materializeEstimatedBusRecords(active, now, box)
}

// movNapVehicleCounts counts active Moventis Sarfa/Costa/TCC/Sarbus vehicles
// directly from the atomic snapshot without allocating an intermediate []any slice.
func movNapVehicleCounts(now time.Time, box *trainBox) feedVehicleCounts {
	snap := movNapFleetLive.Load()
	if snap == nil || len(snap.vehicles) == 0 {
		return feedVehicleCounts{}
	}
	prec := cachedBusCatalogPrecedence()
	ambEntry := ambFreshCatalogEntry(now)
	active := make([]estimatedBusRecord, 0, len(snap.vehicles))
	for _, rec := range snap.vehicles {
		if movNapVehicleSuppressed(rec.base, prec, ambEntry, now) {
			continue
		}
		active = append(active, rec)
	}
	return countEstimatedBusRecords(active, now, box)
}

// movNapBusLineBuses returns estimated bus positions for a single opened
// Moventis Sarfa/Costa/TCC/Vallès line, reusing hub observations and fetching
// 1-2 mid-route stops interactively if the line has no recent observation yet.
func movNapBusLineBuses(ctx context.Context, agencyID string, op *rtCatalogOp, code, direction string, now time.Time) []any {
	if !movNapAgencyEnabled(agencyID) || op == nil || op.Profiles == nil {
		return []any{}
	}
	cfg, ok := movNapLiveCfgs[agencyID]
	if !ok {
		return []any{}
	}
	prof := op.Profiles[code]
	if prof == nil || len(prof.Directions) == 0 || prof.IsOnDemandService {
		return []any{}
	}
	if agencyID == movSarbusAgencyID && isMovSarbusNonLiveRoute(code, prof) {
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
	_, byCode := movNapLineMaps(op)
	movID := byCode[strings.ToUpper(strings.TrimSpace(code))]
	if movID <= 0 {
		return []any{}
	}

	var obsCopy map[string]movNapHubObs
	func() {
		movNapObsState.mu.Lock()
		defer movNapObsState.mu.Unlock()
		obsCopy = make(map[string]movNapHubObs, len(movNapObsState.byStp))
		for k, o := range movNapObsState.byStp {
			if now.Sub(o.at) <= cfg.obsMaxAge {
				obsCopy[k] = o
			}
		}
	}()

	objs := movNapEstimateLineBuses(cfg, route, movID, prof, direction, obsCopy, now)
	if len(objs) == 0 {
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
				fetched []movNapHubObs
			)
			sem := make(chan struct{}, 4)
			for _, sid := range stopIDs {
				wg.Add(1)
				go func(stopID string) {
					defer wg.Done()
					recoverRun("MovNap:busLineBuses", func() {
						select {
						case sem <- struct{}{}:
							defer func() { <-sem }()
						case <-ctx.Done():
							return
						}
						arrs, at, ok := fetchMovNapStopTimes(ctx, stopID, movID, true, now)
						if !ok {
							return
						}
						fmu.Lock()
						fetched = append(fetched, movNapHubObs{stopID: stopID, at: at, arrivals: arrs})
						fmu.Unlock()
					})
				}(sid)
			}
			wg.Wait()
			if len(fetched) > 0 {
				movNapObsState.mu.Lock()
				for _, o := range fetched {
					obsCopy[o.stopID] = o
					movNapObsState.byStp[o.stopID] = o
				}
				movNapObsState.mu.Unlock()
				objs = movNapEstimateLineBuses(cfg, route, movID, prof, direction, obsCopy, now)
			}
		}
	}
	out := make([]any, len(objs))
	for i, o := range objs {
		out[i] = o
	}
	return out
}
