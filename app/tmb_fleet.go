package main

// TMB Barcelona Metro train feed synthesis and TMB Bus position interpolation.

import (
	"context"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// tmbMetroTrainFeed synthesises live Barcelona Metro train positions from the
// latest iTransit station arrival snapshot (tmbMetroLive) and the GTFS line
// profiles in rtCatalog. Each unique codi_servei is placed at or interpolated
// just before its immediate next upcoming station.
func tmbMetroTrainFeed(now time.Time) (trainFeed, bool) {
	snap := tmbMetroLive.Load()
	if !snap.fresh(now) {
		return trainFeed{}, false
	}
	v, ok := rtCatalog.Load(tmbAgencyID)
	if !ok {
		return trainFeed{}, false
	}
	op := v.(*rtCatalogOp)

	nowMs := now.UnixMilli()
	if snap.ServerMs > 0 && abs64(nowMs-snap.ServerMs) < 300_000 {
		nowMs = snap.ServerMs + now.Sub(snap.At).Milliseconds()
	}

	type nextCand struct {
		line     string
		dir      string
		stCode   string
		vehID    string
		etaSec   float64
		arriveMs int64
	}
	bestByTrain := map[string]nextCand{}
	for key, arrs := range snap.ByLineStation {
		sep := strings.IndexByte(key, '\x00')
		if sep <= 0 {
			continue
		}
		lineUpper := key[:sep]
		stCode := key[sep+1:]
		for _, a := range arrs {
			if a.VehicleID == "" {
				continue
			}
			etaSec := float64(a.ArriveMs-nowMs) / 1000.0
			if etaSec < -15 || etaSec > 240 {
				continue
			}
			tk := lineUpper + "\x00" + a.Direction + "\x00" + a.VehicleID
			prev, exists := bestByTrain[tk]
			if !exists || etaSec < prev.etaSec {
				bestByTrain[tk] = nextCand{
					line:     lineUpper,
					dir:      a.Direction,
					stCode:   stCode,
					vehID:    a.VehicleID,
					etaSec:   etaSec,
					arriveMs: a.ArriveMs,
				}
			}
		}
	}

	var vehicles []rtVehicle
	for _, c := range bestByTrain {
		prof := op.Profiles[c.line]
		if prof == nil {
			continue
		}
		wantDir := 0
		if c.dir == "1" {
			wantDir = 1
		}
		// Typical Barcelona Metro inter-station run time is ~90s.
		p, ok := placeVehicleOnProfile(prof, wantDir, func(st rtLineStop) bool {
			return tmbMetroStationCode(st.ID) == c.stCode
		}, c.etaSec, 90.0)
		if !ok {
			continue
		}
		vehicles = append(vehicles, rtVehicle{
			AgencyID:      tmbAgencyID,
			Mode:          "metro",
			VehicleID:     "TMB_M_" + c.line + "_" + c.vehID,
			Label:         c.line + " · " + c.vehID,
			LineCode:      c.line,
			DirectionID:   p.DirectionID,
			StopID:        p.Stop.ID,
			StopName:      p.Stop.Name,
			CurrentStatus: p.Status,
			Lat:           p.Lat,
			Lon:           p.Lon,
			ObservedAt:    snap.At.Unix(),
		})
	}
	if len(vehicles) == 0 {
		return trainFeed{}, false
	}
	return trainFeed{
		info: tmbOperator,
		snap: &rtSnapshot{
			AgencyID:  tmbAgencyID,
			FetchedAt: snap.At,
			Vehicles:  vehicles,
		},
	}, true
}

func abs64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

// Per-line TTL cache for estimated TMB city bus positions on single-line view.
type tmbBusLineCacheEntry struct {
	at    time.Time
	buses []any
}

var tmbBusLineCache = struct {
	mu      sync.Mutex
	entries map[string]tmbBusLineCacheEntry
}{entries: map[string]tmbBusLineCacheEntry{}}

// tmbSampleStopIndices picks up to maxSamples evenly spaced stop indices along
// a direction (skipping origin terminus index 0 when there are multiple stops).
func tmbSampleStopIndices(n, maxSamples int) []int {
	if n <= 0 || maxSamples <= 0 {
		return nil
	}
	if n == 1 {
		return []int{0}
	}
	if n-1 <= maxSamples {
		out := make([]int, 0, n-1)
		for i := 1; i < n; i++ {
			out = append(out, i)
		}
		return out
	}
	out := make([]int, 0, maxSamples)
	seen := map[int]bool{}
	for s := 1; s <= maxSamples; s++ {
		idx := int(math.Round(float64(s) * float64(n-1) / float64(maxSamples)))
		if idx < 1 {
			idx = 1
		}
		if idx >= n {
			idx = n - 1
		}
		if !seen[idx] {
			seen[idx] = true
			out = append(out, idx)
		}
	}
	return out
}

func tmbCumKm(stops []rtLineStop) []float64 {
	cum := make([]float64, len(stops))
	for i := 1; i < len(stops); i++ {
		cum[i] = cum[i-1] + haversineKm(stops[i-1].Lat, stops[i-1].Lon, stops[i].Lat, stops[i].Lon)
	}
	return cum
}

func tmbInterpolateStops(stops []rtLineStop, cum []float64, targetKm float64) (lat, lon, brg float64, nextIdx int) {
	if len(stops) == 0 {
		return 0, 0, 0, 0
	}
	if len(stops) == 1 || targetKm <= 0 {
		brg = 0
		if len(stops) > 1 {
			brg = bearing(stops[0].Lat, stops[0].Lon, stops[1].Lat, stops[1].Lon)
		}
		return stops[0].Lat, stops[0].Lon, brg, 0
	}
	last := len(stops) - 1
	if targetKm >= cum[last] {
		return stops[last].Lat, stops[last].Lon, bearing(stops[last-1].Lat, stops[last-1].Lon, stops[last].Lat, stops[last].Lon), last
	}
	for i := 1; i < len(stops); i++ {
		if cum[i] >= targetKm {
			seg := cum[i] - cum[i-1]
			frac := 0.0
			if seg > 1e-6 {
				frac = (targetKm - cum[i-1]) / seg
			}
			lat = stops[i-1].Lat + (stops[i].Lat-stops[i-1].Lat)*frac
			lon = stops[i-1].Lon + (stops[i].Lon-stops[i-1].Lon)*frac
			brg = bearing(stops[i-1].Lat, stops[i-1].Lon, stops[i].Lat, stops[i].Lon)
			return lat, lon, brg, i
		}
	}
	return stops[last].Lat, stops[last].Lon, 0, last
}

// tmbEstimateLineBusesFromSamples synthesizes estimated TMB city bus positions
// from sampled per-stop iTransit arrivals (each carrying a unique id_bus).
// Every bus is marked honestly as estimated (isEstimated: true, isRealTime: false,
// positionSource: "tmb_stop_predictions").
func tmbEstimateLineBusesFromSamples(route rtRoute, prof *rtLineProfile, direction string, samples map[string][]tmbArrival, now time.Time) []any {
	buses := []any{}
	if prof == nil || len(prof.Directions) == 0 || len(samples) == 0 {
		return buses
	}
	wantCode := strings.ToUpper(strings.TrimSpace(route.Code))
	nowMs := now.UnixMilli()
	ref := tmbAgencyID + ":" + route.Code
	color := route.Color
	if color == "" {
		color = "#E2001A"
	}
	textColor := route.TextColor
	if textColor == "" {
		textColor = "#FFFFFF"
	}
	attr := tmbAttributionWithDate(now)

	type bestObs struct {
		dir      *rtLineDirection
		stopIdx  int
		etaSec   float64
		arriveMs int64
		arr      tmbArrival
	}
	bestByBus := map[string]bestObs{}

	for di := range prof.Directions {
		d := &prof.Directions[di]
		dirStr := strconv.Itoa(d.DirectionID)
		if direction != "both" && direction != "" && dirStr != direction {
			continue
		}
		for si, st := range d.Stops {
			sc := tmbBusStopCode(st.ID)
			if sc == "" {
				continue
			}
			arrs, ok := samples[sc]
			if !ok || len(arrs) == 0 {
				continue
			}
			for _, a := range arrs {
				if strings.ToUpper(strings.TrimSpace(a.Line)) != wantCode {
					continue
				}
				if a.Direction != "" && a.Direction != dirStr {
					continue
				}
				etaSec := float64(a.ArriveMs-nowMs) / 1000.0
				if etaSec < -30 || etaSec > tmbBusMaxEtaSec {
					continue
				}
				vid := a.VehicleID
				if vid == "" {
					vid = fmtCoordKey(st.Lat, st.Lon) + "_" + strconv.FormatInt(a.ArriveMs/60000, 10)
				}
				key := dirStr + "\x00" + vid
				if prev, exists := bestByBus[key]; !exists || etaSec < prev.etaSec {
					bestByBus[key] = bestObs{
						dir:      d,
						stopIdx:  si,
						etaSec:   etaSec,
						arriveMs: a.ArriveMs,
						arr:      a,
					}
				}
			}
		}
	}

	if len(bestByBus) == 0 {
		return buses
	}

	cumByDir := map[int][]float64{}
	keys := make([]string, 0, len(bestByBus))
	for k := range bestByBus {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		obs := bestByBus[k]
		d := obs.dir
		cum, ok := cumByDir[d.DirectionID]
		if !ok {
			cum = tmbCumKm(d.Stops)
			cumByDir[d.DirectionID] = cum
		}
		clampedEta := math.Max(0, obs.etaSec)
		backKm := (clampedEta / 3600.0) * tmbBusCommercialKmh
		targetKm := cum[obs.stopIdx] - backKm
		if targetKm < 0 {
			targetKm = 0
		}
		lat, lon, brg, nextIdx := tmbInterpolateStops(d.Stops, cum, targetKm)
		status := "IN_TRANSIT_TO"
		if obs.etaSec <= 15 {
			status = "STOPPED_AT"
			nextIdx = obs.stopIdx
			lat = d.Stops[obs.stopIdx].Lat
			lon = d.Stops[obs.stopIdx].Lon
		}
		nextStop := d.Stops[nextIdx]
		dest := obs.arr.Dest
		if dest == "" {
			dest = d.Headsign
		}
		dirStr := strconv.Itoa(d.DirectionID)
		vid := obs.arr.VehicleID
		if vid == "" {
			vid = "EST_" + strconv.Itoa(obs.stopIdx)
		}
		obj := O(
			"id", "TMB_BUS_"+route.Code+"_"+vid,
			"agencyId", tmbAgencyID,
			"agency", tmbOperator.Name,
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
			"destination", strOrNil(dest),
			"lat", jsRound(lat*1e6)/1e6, "lon", jsRound(lon*1e6)/1e6,
			"latitude", jsRound(lat*1e6)/1e6, "longitude", jsRound(lon*1e6)/1e6,
			"bearing", jsRound(brg),
			"stopId", strOrNil(nextStop.ID),
			"stopName", strOrNil(nextStop.Name),
			"toStop", strOrNil(nextStop.Name),
			"nextStopEtaSec", jsRound(clampedEta),
			"currentStatus", status,
			"isEstimated", true,
			"isRealTime", false,
			"isTheoretical", false,
			"isGhostVehicle", false,
			"positionSource", "tmb_stop_predictions",
			"predictionAgeSec", 0.0,
			"delayMins", nil,
			"stale", false,
			"attribution", attr,
		)
		if obs.arr.Wheelchair != nil {
			obj.Set("wheelchairAccessible", *obs.arr.Wheelchair)
		}
		buses = append(buses, obj)
	}
	return buses
}

// tmbBusLineBuses samples up to tmbBusSamplePerDir stops per visible direction
// via TMB iTransit (using the shared 20 s per-stop cache and a 20 s per-line
// cache) to produce estimated bus positions for the single-line view.
func tmbBusLineBuses(ctx context.Context, op *rtCatalogOp, code, direction string, now time.Time) []any {
	if _, _, ok := tmbCredentials(); !ok || op == nil || op.Profiles == nil {
		return []any{}
	}
	prof := op.Profiles[code]
	if prof == nil || len(prof.Directions) == 0 {
		return []any{}
	}
	cacheKey := strings.ToUpper(strings.TrimSpace(code)) + "\x00" + direction
	if out, hit := func() ([]any, bool) {
		tmbBusLineCache.mu.Lock()
		defer tmbBusLineCache.mu.Unlock()
		if e, ok := tmbBusLineCache.entries[cacheKey]; ok && now.Sub(e.at) <= tmbBusCacheTTL {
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

	stopCodes := []string{}
	seenCode := map[string]bool{}
	for i := range prof.Directions {
		d := &prof.Directions[i]
		dirStr := strconv.Itoa(d.DirectionID)
		if direction != "both" && direction != "" && dirStr != direction {
			continue
		}
		for _, idx := range tmbSampleStopIndices(len(d.Stops), tmbBusSamplePerDir) {
			sc := tmbBusStopCode(d.Stops[idx].ID)
			if sc != "" && !seenCode[sc] {
				seenCode[sc] = true
				stopCodes = append(stopCodes, sc)
			}
		}
	}
	if len(stopCodes) == 0 {
		return []any{}
	}

	samples := make(map[string][]tmbArrival, len(stopCodes))
	var smu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, sc := range stopCodes {
		wg.Add(1)
		go func(stopCode string) {
			defer wg.Done()
			recoverRun("TMB:busLineBuses", func() {
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				arr, _, ok := fetchTmbBusStop(ctx, stopCode, now)
				if !ok || len(arr) == 0 {
					return
				}
				smu.Lock()
				defer smu.Unlock()
				samples[stopCode] = arr
			})
		}(sc)
	}
	wg.Wait()

	buses := tmbEstimateLineBusesFromSamples(route, prof, direction, samples, now)

	func() {
		tmbBusLineCache.mu.Lock()
		defer tmbBusLineCache.mu.Unlock()
		if len(tmbBusLineCache.entries) >= tmbBusLineCacheMax {
			for k, v := range tmbBusLineCache.entries {
				if now.Sub(v.at) > tmbBusCacheTTL {
					delete(tmbBusLineCache.entries, k)
				}
			}
			if len(tmbBusLineCache.entries) >= tmbBusLineCacheMax {
				tmbBusLineCache.entries = map[string]tmbBusLineCacheEntry{}
			}
		}
		tmbBusLineCache.entries[cacheKey] = tmbBusLineCacheEntry{at: now, buses: append([]any(nil), buses...)}
	}()

	return buses
}
