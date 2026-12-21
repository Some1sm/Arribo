package main

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"
)

// stopPredictionObs is a normalized live arrival prediction for a single stop
// along a bus route direction.
type stopPredictionObs struct {
	stopIdx    int
	obsAt      time.Time
	obsEtaSec  float64 // ETA in seconds as of obsAt
	dedupKey   string  // optional per-vehicle dedup key (e.g. TMB); empty uses spatial dedupKm
	vehicleID  string  // optional explicit vehicleId; empty synthesizes EST_<dir>_<idx>
	dest       string  // optional destination override; empty falls back to direction Headsign
	wheelchair *bool   // optional ramp accessibility flag (TMB)
}

// stopPredictionEstimateCfg configures the shared stop-prediction bus position
// estimator for a specific operator.
type stopPredictionEstimateCfg struct {
	agencyID            string
	agencyName          string
	idPrefix            string
	defaultColor        string
	positionSource      string
	attribution         string
	unofficial          bool
	commercialKmh       float64
	dedupKm             float64
	maxEtaSec           float64
	obsMaxAge           time.Duration
	stoppedThresholdSec float64
	approachKm          float64 // defaults to movMaxApproachKm (0.3 km) when <= 0
}

// estimateStopPredictionBusRecords back-projects live stop arrival predictions
// onto each visible direction's GTFS stop polyline, rejects undeparted trips
// beyond -approachKm before stops[0], aligns nextStopEtaSec with the immediate
// upcoming stop d.Stops[nextIdx], and returns read-time ageable records.
func estimateStopPredictionBusRecords(
	cfg stopPredictionEstimateCfg,
	route rtRoute,
	prof *rtLineProfile,
	direction string,
	now time.Time,
	collect func(d *rtLineDirection, dirStr string) []stopPredictionObs,
) []estimatedBusRecord {
	if prof == nil || len(prof.Directions) == 0 || collect == nil {
		return nil
	}
	approachKm := cfg.approachKm
	if approachKm <= 0 {
		approachKm = movMaxApproachKm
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
		stopIdx    int
		obsAt      time.Time
		rawRemSec  float64
		remSec     float64
		ageSec     float64
		rawBusKm   float64
		busKm      float64
		dedupKey   string
		vehicleID  string
		dest       string
		wheelchair *bool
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
		rawObs := collect(d, dirStr)
		if len(rawObs) == 0 {
			continue
		}
		cum := tmbCumKm(d.Stops)
		var cands []cand
		hasKeyed := false
		for _, o := range rawObs {
			if o.stopIdx < 0 || o.stopIdx >= len(d.Stops) {
				continue
			}
			obsAt := o.obsAt
			if obsAt.IsZero() {
				obsAt = now
			}
			ageSec := now.Sub(obsAt).Seconds()
			if ageSec < 0 {
				ageSec = 0
			}
			if cfg.obsMaxAge > 0 && ageSec > cfg.obsMaxAge.Seconds() {
				continue
			}
			rawRemSec := o.obsEtaSec - ageSec
			if rawRemSec < estimatedBusElapsedGraceSec || (cfg.maxEtaSec > 0 && rawRemSec > cfg.maxEtaSec) {
				continue
			}
			remSec := rawRemSec
			if remSec < 0 {
				remSec = 0
			}
			backKm := (remSec / 3600.0) * cfg.commercialKmh
			rawBusKm := cum[o.stopIdx] - backKm
			if rawBusKm < -approachKm {
				continue
			}
			busKm := rawBusKm
			if busKm < 0 {
				busKm = 0
			}
			if o.dedupKey != "" {
				hasKeyed = true
			}
			cands = append(cands, cand{
				stopIdx:    o.stopIdx,
				obsAt:      obsAt,
				rawRemSec:  rawRemSec,
				remSec:     remSec,
				ageSec:     ageSec,
				rawBusKm:   rawBusKm,
				busKm:      busKm,
				dedupKey:   o.dedupKey,
				vehicleID:  o.vehicleID,
				dest:       o.dest,
				wheelchair: o.wheelchair,
			})
		}
		if len(cands) == 0 {
			continue
		}

		var kept []cand
		if hasKeyed {
			bestByKey := make(map[string]cand, len(cands))
			for _, c := range cands {
				if prev, exists := bestByKey[c.dedupKey]; !exists || c.rawRemSec < prev.rawRemSec {
					bestByKey[c.dedupKey] = c
				}
			}
			keys := make([]string, 0, len(bestByKey))
			for k := range bestByKey {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			kept = make([]cand, 0, len(keys))
			for _, k := range keys {
				kept = append(kept, bestByKey[k])
			}
		} else {
			sort.SliceStable(cands, func(i, j int) bool { return cands[i].remSec < cands[j].remSec })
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
		}

		for idx, c := range kept {
			lat, lon, brg, nextIdx := tmbInterpolateStops(d.Stops, cum, c.busKm)
			status := "IN_TRANSIT_TO"
			var nextStopEtaSec float64
			if c.remSec <= cfg.stoppedThresholdSec {
				status = "STOPPED_AT"
				nextIdx = c.stopIdx
				lat = d.Stops[c.stopIdx].Lat
				lon = d.Stops[c.stopIdx].Lon
				nextStopEtaSec = 0
			} else if cfg.commercialKmh > 0 {
				nextStopEtaSec = ((cum[nextIdx] - c.rawBusKm) / cfg.commercialKmh) * 3600.0
				if nextStopEtaSec < 0 {
					nextStopEtaSec = 0
				}
				if nextStopEtaSec > c.remSec {
					nextStopEtaSec = c.remSec
				}
			}
			nextStop := d.Stops[nextIdx]
			vid := c.vehicleID
			if vid == "" {
				if c.dedupKey != "" {
					vid = "EST_" + strconv.Itoa(c.stopIdx)
				} else {
					vid = fmt.Sprintf("EST_%s_%d", dirStr, idx+1)
				}
			}
			dest := c.dest
			if dest == "" {
				dest = d.Headsign
			}
			obj := O(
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
				"destination", strOrNil(dest),
				"lat", jsRound(lat*1e6)/1e6, "lon", jsRound(lon*1e6)/1e6,
				"latitude", jsRound(lat*1e6)/1e6, "longitude", jsRound(lon*1e6)/1e6,
				"bearing", jsRound(brg),
				"stopId", strOrNil(nextStop.ID),
				"stopName", strOrNil(nextStop.Name),
				"toStop", strOrNil(nextStop.Name),
				"nextStopEtaSec", jsRound(nextStopEtaSec),
				"currentStatus", status,
				"isEstimated", true,
				"isRealTime", false,
				"isTheoretical", false,
				"isGhostVehicle", false,
			)
			if cfg.unofficial {
				obj.Set("unofficial", true)
			}
			obj.Set("positionSource", cfg.positionSource)
			obj.Set("predictionAgeSec", jsRound(c.ageSec))
			obj.Set("delayMins", nil)
			obj.Set("stale", false)
			obj.Set("attribution", cfg.attribution)
			if c.wheelchair != nil {
				obj.Set("wheelchairAccessible", *c.wheelchair)
			}
			baseEtaSec := nextStopEtaSec + c.ageSec
			out = append(out, newEstimatedBusRecord(obj, c.obsAt, baseEtaSec, true, cfg.obsMaxAge))
		}
	}
	return out
}
