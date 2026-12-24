package main

// Where Girona's buses are, from what is predicted at the stops.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var errGironaBadInput = errors.New("invalid girona request")

// Per-line TTL cache for estimated TMG Girona city bus positions.
type gironaLineCacheEntry struct {
	at    time.Time
	buses []estimatedBusRecord
}

func (e gironaLineCacheEntry) when() time.Time { return e.at }

var gironaLineCache = newAnswers[gironaLineCacheEntry](gironaCacheTTL, gironaLineCacheMax)

// gironaEstimateLineBusRecords back-projects live appbus stop predictions onto
// the GTFS stop polyline for each direction and returns read-time ageable
// records anchored to each stop's upstream fetch timestamp.
func gironaEstimateLineBusRecords(agencyID string, route rtRoute, prof *rtLineProfile, direction string, samples map[string][]gironaArrival, now time.Time) []estimatedBusRecord {
	var records []estimatedBusRecord
	if prof == nil || len(prof.Directions) == 0 || len(samples) == 0 {
		return records
	}
	if agencyID == "" {
		agencyID = gironaAgencyID
	}
	ref := agencyID + ":" + route.Code
	agencyName := gironaAgencyName(agencyID, route)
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
				obsAt := a.FetchedAt
				if obsAt.IsZero() {
					obsAt = now
				}
				ageSec := now.Sub(obsAt).Seconds()
				if ageSec < 0 {
					ageSec = 0
				}
				if ageSec > gironaLineMaxAge.Seconds() {
					continue
				}
				baseEtaSec := float64(a.MinutesAway * 60)
				remSec := baseEtaSec - ageSec
				if remSec < estimatedBusElapsedGraceSec || remSec > 25*60 {
					continue
				}
				if remSec < 0 {
					remSec = 0
				}
				backKm := (remSec / 3600.0) * gironaCommercialKmh
				busKm, onRoute := estimatedKmFromOrigin(cum[si], backKm)
				if !onRoute {
					continue
				}
				cands = append(cands, cand{
					dir:        d,
					stopIdx:    si,
					obsAt:      obsAt,
					baseEtaSec: baseEtaSec,
					etaSec:     remSec,
					ageSec:     ageSec,
					busKm:      busKm,
				})
			}
		}
		// Keep closest/smallest-ETA observations first, deduplicating within gironaDedupKm.
		sort.Slice(cands, func(i, j int) bool {
			return cands[i].etaSec < cands[j].etaSec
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
			if c.etaSec == 0 {
				status = "STOPPED_AT"
				nextIdx = c.stopIdx
				lat = d.Stops[c.stopIdx].Lat
				lon = d.Stops[c.stopIdx].Lon
			}
			nextStop := d.Stops[nextIdx]
			vid := fmt.Sprintf("EST_%s_%d", dirStr, idx+1)
			obj := O(
				"id", "GIRONA_BUS_"+route.Code+"_"+vid,
				"agencyId", agencyID,
				"agency", agencyName,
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
				"positionSource", "girona_stop_predictions",
				"predictionAgeSec", jsRound(c.ageSec),
				"delayMins", nil,
				"stale", false,
				"attribution", gironaAttribution,
			)
			records = append(records, newEstimatedBusRecord(obj, c.obsAt, c.baseEtaSec, true, gironaLineMaxAge))
		}
	}
	return records
}

// gironaEstimateLineBusesFromSamples back-projects live appbus stop
// predictions ("N min" / "Imminent") onto the GTFS stop polyline for each
// direction and deduplicates nearby predictions within gironaDedupKm (keeping
// the closer/smaller-ETA observation).
func gironaEstimateLineBusesFromSamples(agencyID string, route rtRoute, prof *rtLineProfile, direction string, samples map[string][]gironaArrival, now time.Time) []any {
	records := gironaEstimateLineBusRecords(agencyID, route, prof, direction, samples, now)
	out := materializeEstimatedBusRecords(records, now, nil)
	if out == nil {
		return []any{}
	}
	return out
}

// gironaBusLineBusRecords samples up to gironaSamplePerDir stops per visible
// direction via Girona's appbus endpoint (sharing the 20 s per-stop cache
// plus a 20 s per-line cache) and returns ageable bus records.
func gironaBusLineBusRecords(ctx context.Context, agencyID string, op *rtCatalogOp, code, direction string, now time.Time) []estimatedBusRecord {
	if !gironaEnabled() || op == nil || op.Profiles == nil {
		return nil
	}
	if agencyID == "" {
		agencyID = gironaAgencyID
	}
	lineNum := gironaAppBusLineNumber(agencyID, code)
	if lineNum == "" {
		return nil
	}
	prof := op.Profiles[code]
	if prof == nil || len(prof.Directions) == 0 {
		return nil
	}
	cacheKey := agencyID + "\x00" + strings.ToUpper(strings.TrimSpace(code)) + "\x00" + direction
	if e, hit := gironaLineCache.kept(cacheKey, now); hit {
		return slices.Clone(e.buses)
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

	cat := gironaCatalogGetLine(lineNum)
	dirMap := gironaResolveDirectionMap(agencyID, prof, cat)

	type reqItem struct {
		dirStr  string
		dirWord string
		stopID  string
		codi    string
	}
	type eligibleStop struct {
		stop rtLineStop
		codi string
	}
	var reqs []reqItem
	seen := map[string]bool{}
	for i := range prof.Directions {
		d := &prof.Directions[i]
		dirStr := strconv.Itoa(d.DirectionID)
		if direction != "both" && direction != "" && dirStr != direction {
			continue
		}
		dirWord := dirMap[dirStr]
		if dirWord == "" {
			dirWord = "anada"
			if d.DirectionID == 1 {
				dirWord = "tornada"
			}
		}
		// Pre-filter to stops with a valid resolved appbus codi (and exclude
		// weekend-only notices on weekdays) before sampling indices.
		eligible := make([]eligibleStop, 0, len(d.Stops))
		for si, st := range d.Stops {
			if st.ID == "" {
				continue
			}
			codi := gironaStopCodiForLine(agencyID, lineNum, dirWord, *st, si, len(d.Stops))
			if codi == "" {
				continue
			}
			if gironaIsWeekendOnlyStop(st.Name, cat.stopNameByCodi(dirWord, codi), now) {
				continue
			}
			eligible = append(eligible, eligibleStop{stop: *st, codi: codi})
		}
		for _, idx := range tmbSampleStopIndices(len(eligible), gironaSamplePerDir) {
			es := eligible[idx]
			k := dirStr + "\x00" + es.stop.ID
			if !seen[k] {
				seen[k] = true
				reqs = append(reqs, reqItem{dirStr: dirStr, dirWord: dirWord, stopID: es.stop.ID, codi: es.codi})
			}
		}
	}
	if len(reqs) == 0 {
		return nil
	}

	samples := make(map[string][]gironaArrival, len(reqs))
	var smu sync.Mutex
	fetchReqs := func(batch []reqItem, normalizeDir bool) {
		var wg sync.WaitGroup
		sem := make(chan struct{}, 4)
		for _, r := range batch {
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
					arr, fetchedAt, ok := fetchGironaAppBusWithDir(ctx, lineNum, item.dirWord, item.dirStr, item.codi, now)
					if !ok || len(arr) == 0 {
						return
					}
					if fetchedAt.IsZero() {
						fetchedAt = now
					}
					if normalizeDir {
						arr = cloneGironaArrivalsWithDir(arr, item.dirStr)
					} else {
						stamped := make([]gironaArrival, len(arr))
						copy(stamped, arr)
						arr = stamped
					}
					for i := range arr {
						if arr[i].FetchedAt.IsZero() {
							arr[i].FetchedAt = fetchedAt
						}
					}
					smu.Lock()
					defer smu.Unlock()
					samples[item.dirStr+"\x00"+item.stopID] = arr
				})
			}(r)
		}
		wg.Wait()
	}
	fetchReqs(reqs, false)

	// TMG Girona omits direction_id in GTFS, so inferred 0/1 may be inverted
	// relative to appbus anada/tornada. If a sampled direction produced zero
	// live predictions, retry its sampled stops with the opposite dirWord.
	if agencyID == gironaAgencyID {
		dirHasLive := map[string]bool{}
		for _, r := range reqs {
			if hasLiveGironaArrival(samples[r.dirStr+"\x00"+r.stopID]) {
				dirHasLive[r.dirStr] = true
			}
		}
		var fallbackReqs []reqItem
		for _, r := range reqs {
			if !dirHasLive[r.dirStr] {
				r.dirWord = oppositeGironaDirWord(r.dirWord)
				fallbackReqs = append(fallbackReqs, r)
			}
		}
		if len(fallbackReqs) > 0 {
			fetchReqs(fallbackReqs, true)
		}
	}

	records := gironaEstimateLineBusRecords(agencyID, route, prof, direction, samples, now)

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
					obsAt := a.FetchedAt
					if obsAt.IsZero() {
						obsAt = now
					}
					recordScheduleLiveDelay(ctx, agencyID, route.Code, st.ID, st.Name, d.DirectionID, obsAt.Add(time.Duration(a.MinutesAway)*time.Minute), now)
					break // score soonest live bus per sampled stop
				}
			}
		}
	}

	gironaLineCache.put(cacheKey, now, gironaLineCacheEntry{at: now, buses: slices.Clone(records)})

	return records
}

// gironaBusLineBuses samples up to gironaSamplePerDir stops per visible
// direction via Girona's appbus endpoint (sharing the 20 s per-stop cache
// plus a 20 s per-line cache) to estimate bus positions on the single-line view.
func gironaBusLineBuses(ctx context.Context, agencyID string, op *rtCatalogOp, code, direction string, now time.Time) []any {
	records := gironaBusLineBusRecords(ctx, agencyID, op, code, direction, now)
	out := materializeEstimatedBusRecords(records, now, nil)
	if out == nil {
		return []any{}
	}
	return out
}
