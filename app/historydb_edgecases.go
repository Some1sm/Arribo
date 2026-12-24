package main

// Delays that are probably none: the first stop, the last one, the depot.

import (
	"math"
	"sort"
)

func edgeBase(kind string, o *Obj) *Obj {
	dir := ""
	if !isNullish(o.Get("direction")) {
		dir = jsString(o.Get("direction"))
	}
	finiteOrNull := func(v any) any {
		if n := jsNumber(v); isFinite(n) {
			return n
		}
		return nil
	}
	sigFrom := o.Get("sigFromTs")
	if isUndef(sigFrom) {
		sigFrom = o.Get("fromTs")
	}
	sigTo := o.Get("sigToTs")
	if isUndef(sigTo) {
		sigTo = o.Get("toTs")
	}
	return O(
		"kind", kind,
		"lineCode", jsUpper(jsString(or(o.Get("lineCode"), ""))),
		"vehicleId", jsString(or(o.Get("vehicleId"), "")),
		"direction", dir,
		"fromTs", o.Get("fromTs"),
		"toTs", o.Get("toTs"),
		"fromStop", jsString(or(o.Get("fromStop"), "")),
		"toStop", jsString(or(o.Get("toStop"), "")),
		"delayBefore", finiteOrNull(o.Get("delayBefore")),
		"delayAfter", finiteOrNull(o.Get("delayAfter")),
		"stop", jsString(or(o.Get("stop"), or(o.Get("fromStop"), ""))),
		"at", o.Get("at"),
		"sigFromTs", sigFrom,
		"sigToTs", sigTo,
		"detail", or(o.Get("detail"), O()),
	)
}

// with is `{ ...src, k1: v1, ... }`.
func with(src *Obj, kv ...any) *Obj {
	o := src.Clone()
	for i := 0; i+1 < len(kv); i += 2 {
		o.Set(kv[i].(string), kv[i+1])
	}
	return o
}

func (r *dbReader) buildEdgeCases(relinks, deadheads, jumps, backs, clusters []*Obj) []*Obj {
	var cases []*Obj
	for _, r := range relinks {
		first := or(andFirst(r.Get("staleStops")), r.Get("relinkStop"))
		cases = append(cases, edgeBase("relink", with(r,
			"fromTs", r.Get("staleFromTs"), "toTs", r.Get("relinkTs"), "fromStop", first, "toStop", r.Get("relinkStop"),
			"stop", first, "at", r.Get("staleFromTs"), "sigFromTs", r.Get("staleToTs"), "sigToTs", r.Get("relinkTs"),
			"detail", O("samples", r.Get("staleSampleCount"), "stops", lenOr0(r.Get("staleStops"))))))
	}
	for _, d := range deadheads {
		cases = append(cases, edgeBase("deadhead_return", with(d,
			"fromTs", d.Get("lastServedTs"), "toTs", d.Get("resumeTs"), "fromStop", d.Get("lastServedStop"), "toStop", d.Get("resumeStop"),
			"delayBefore", d.Get("lastServedDelay"), "stop", d.Get("lastServedStop"), "at", d.Get("lastServedTs"),
			"detail", O("returnMinutes", d.Get("returnMinutes"), "oppositeTripMinutes", d.Get("oppositeTripMinutes"), "records", lenOr0(d.Get("phantoms"))))))
	}
	for _, j := range jumps {
		cases = append(cases, edgeBase("delay_jump", with(j,
			"fromTs", j.Get("beforeTs"), "toTs", j.Get("staleToTs"), "fromStop", j.Get("beforeStop"), "toStop", j.Get("jumpStop"),
			"stop", j.Get("jumpStop"), "at", j.Get("jumpTs"), "sigFromTs", j.Get("beforeTs"), "sigToTs", j.Get("jumpTs"),
			"detail", O("elapsedMins", j.Get("elapsedMins"), "samples", j.Get("staleSampleCount")))))
	}
	for _, b := range backs {
		cases = append(cases, edgeBase("backward_leg", with(b,
			"fromTs", b.Get("lastServedTs"), "toTs", b.Get("staleToTs"), "fromStop", b.Get("lastServedStop"), "toStop", b.Get("lowestStop"),
			"delayBefore", b.Get("lastServedDelay"), "delayAfter", b.Get("lastServedDelay"),
			"stop", or(andFirst(b.Get("staleStops")), b.Get("lowestStop")), "at", b.Get("staleFromTs"),
			"detail", O("stepsBack", b.Get("stepsBack"), "visits", b.Get("visitCount")))))
	}
	for _, c := range clusters {
		nt, _ := c.Get("nextTrip").(*Obj)
		if c.Get("endReason") != "trip_change" || nt == nil {
			continue
		}
		cases = append(cases, edgeBase("trip_change", with(c,
			"fromTs", c.Get("endMomentTs"), "toTs", nt.Get("ts"), "fromStop", c.Get("endStop"), "toStop", nt.Get("stopName"),
			"delayBefore", c.Get("endDelayMins"), "delayAfter", nt.Get("delayMins"), "stop", c.Get("endStop"), "at", c.Get("endMomentTs"),
			"detail", O("silentMinutes", jsRound((jsNumber(nt.Get("ts"))-jsNumber(c.Get("endMomentTs")))/60000)))))
	}
	sortObjs(cases, func(a, b *Obj) float64 { return b.Num("fromTs") - a.Num("fromTs") })
	shown := cases
	if len(shown) > edgeCaseLimit {
		shown = shown[:edgeCaseLimit]
	}
	if len(shown) == 0 {
		return []*Obj{}
	}
	now := float64(nowMs())
	keptMs := r.h.snapshotRetentionHours * 3600 * 1000

	type snapPoint struct {
		ts         float64
		isRealtime bool
	}
	type gpsGapRow struct {
		lostTs     float64
		regainedTs float64
		gapSec     float64
		atTerminal bool
		feedWide   bool
	}

	var hasAnySnapshots bool
	var minRetainedTs float64
	if minRow, err := r.get("SELECT MIN(timestamp) AS minTs FROM vehicle_snapshots"); err == nil && minRow != nil && !isNullish(minRow.Get("minTs")) {
		minRetainedTs = jsNumber(minRow.Get("minTs"))
		hasAnySnapshots = isFinite(minRetainedTs)
	}

	var snapsByVeh map[string][]snapPoint
	if hasAnySnapshots {
		seenVeh := make(map[string]bool, len(shown))
		var vehIDs []string
		minSnapTs := math.Inf(1)
		maxSnapTs := math.Inf(-1)
		for _, c := range shown {
			vidVal := c.Get("vehicleId")
			if !truthy(vidVal) {
				continue
			}
			vid := jsString(vidVal)
			trailFrom := c.Num("fromTs") - snapshotContextMs
			trailTo := c.Num("toTs") + snapshotContextMs
			sigFrom := jsNumber(c.Get("sigFromTs"))
			sigTo := jsNumber(c.Get("sigToTs"))
			need := false
			if isFinite(trailFrom) && isFinite(trailTo) && trailTo >= trailFrom && trailTo >= minRetainedTs {
				need = true
				if trailFrom < minSnapTs {
					minSnapTs = trailFrom
				}
				if trailTo > maxSnapTs {
					maxSnapTs = trailTo
				}
			}
			if isFinite(sigFrom) && isFinite(sigTo) && sigTo >= sigFrom && sigTo >= minRetainedTs {
				need = true
				if sigFrom < minSnapTs {
					minSnapTs = sigFrom
				}
				if sigTo > maxSnapTs {
					maxSnapTs = sigTo
				}
			}
			if need && !seenVeh[vid] {
				seenVeh[vid] = true
				vehIDs = append(vehIDs, vid)
			}
		}
		if len(vehIDs) > 0 && isFinite(minSnapTs) && isFinite(maxSnapTs) {
			if minSnapTs < minRetainedTs {
				minSnapTs = minRetainedTs
			}
			snapsByVeh = make(map[string][]snapPoint, len(vehIDs))
			if err := r.eachChunkedIn(
				vehIDs,
				func(placeholders string) string {
					return `SELECT vehicle_id, timestamp, is_realtime FROM vehicle_snapshots WHERE vehicle_id IN (` + placeholders + `) AND timestamp >= ? AND timestamp <= ? ORDER BY vehicle_id ASC, timestamp ASC`
				},
				[]any{minSnapTs, maxSnapTs},
				func(_ []string, vals []any) bool {
					vid := jsString(vals[0])
					snapsByVeh[vid] = append(snapsByVeh[vid], snapPoint{
						ts:         jsNumber(vals[1]),
						isRealtime: truthy(vals[2]),
					})
					return true
				},
			); err != nil {
				snapsByVeh = nil
			}
		}
	}

	var gapsByVeh map[string][]gpsGapRow
	{
		seenVeh := make(map[string]bool, len(shown))
		var vehIDs []string
		minGapFrom := math.Inf(1)
		maxGapTo := math.Inf(-1)
		for _, c := range shown {
			vidVal := c.Get("vehicleId")
			sigFrom := jsNumber(c.Get("sigFromTs"))
			sigTo := jsNumber(c.Get("sigToTs"))
			if !truthy(vidVal) || !isFinite(sigFrom) || !isFinite(sigTo) || sigTo < sigFrom {
				continue
			}
			vid := jsString(vidVal)
			if !seenVeh[vid] {
				seenVeh[vid] = true
				vehIDs = append(vehIDs, vid)
			}
			if f := sigFrom - signalMarginMs; f < minGapFrom {
				minGapFrom = f
			}
			if t := sigTo + signalMarginMs; t > maxGapTo {
				maxGapTo = t
			}
		}
		if len(vehIDs) > 0 && isFinite(minGapFrom) && isFinite(maxGapTo) {
			gapsByVeh = make(map[string][]gpsGapRow, len(vehIDs))
			if err := r.eachChunkedIn(
				vehIDs,
				func(placeholders string) string {
					return `SELECT vehicle_id, lost_ts, regained_ts, gap_sec, at_terminal, feed_wide FROM gps_gaps WHERE agency_id = '` + mataroAgency.ID + `' AND vehicle_id IN (` + placeholders + `) AND lost_ts >= ? AND lost_ts <= ? AND regained_ts >= ? ORDER BY vehicle_id ASC, lost_ts ASC`
				},
				[]any{minGapFrom - gapMaxMs, maxGapTo, minGapFrom},
				func(_ []string, vals []any) bool {
					vid := jsString(vals[0])
					gapsByVeh[vid] = append(gapsByVeh[vid], gpsGapRow{
						lostTs:     jsNumber(vals[1]),
						regainedTs: jsNumber(vals[2]),
						gapSec:     jsNumber(vals[3]),
						atTerminal: truthy(vals[4]),
						feedWide:   truthy(vals[5]),
					})
					return true
				},
			); err != nil {
				gapsByVeh = nil
			}
		}
	}

	for _, c := range shown {
		vidVal := c.Get("vehicleId")
		vid := jsString(vidVal)
		var n int
		if truthy(vidVal) {
			trailFrom := c.Num("fromTs") - snapshotContextMs
			trailTo := c.Num("toTs") + snapshotContextMs
			if snaps := snapsByVeh[vid]; len(snaps) > 0 && isFinite(trailFrom) && isFinite(trailTo) && trailTo >= trailFrom {
				lo := sort.Search(len(snaps), func(i int) bool { return snaps[i].ts >= trailFrom })
				for i := lo; i < len(snaps) && snaps[i].ts <= trailTo; i++ {
					n++
					if n >= 50 {
						break
					}
				}
			}
		}
		c.Set("gpsPoints", float64(n))
		c.Set("gpsExpired", n == 0 && c.Num("toTs")+snapshotContextMs < now-keptMs)

		sigFrom := jsNumber(c.Get("sigFromTs"))
		sigTo := jsNumber(c.Get("sigToTs"))
		signal := "unknown"
		maxGapSec := 0.0
		if truthy(vidVal) && isFinite(sigFrom) && isFinite(sigTo) && sigTo >= sigFrom {
			lost, stalled, terminal := false, false, false
			gapCount := 0
			gapMaxLost := sigTo + signalMarginMs
			gapMinRegained := sigFrom - signalMarginMs
			for _, g := range gapsByVeh[vid] {
				if g.lostTs > gapMaxLost {
					break
				}
				if g.regainedTs < gapMinRegained {
					continue
				}
				if !g.feedWide && !g.atTerminal {
					lost = true
				}
				if g.feedWide {
					stalled = true
				}
				if g.atTerminal {
					terminal = true
				}
				maxGapSec = jsMathMax(maxGapSec, g.gapSec)
				gapCount++
				if gapCount >= 5 {
					break
				}
			}
			rtSnaps := 0
			if snaps := snapsByVeh[vid]; len(snaps) > 0 {
				lo := sort.Search(len(snaps), func(i int) bool { return snaps[i].ts >= sigFrom })
				for i := lo; i < len(snaps) && snaps[i].ts <= sigTo; i++ {
					if snaps[i].isRealtime {
						rtSnaps++
					}
				}
			}
			switch {
			case lost:
				signal = "lost"
			case stalled:
				signal = "feed_stalled"
			case terminal:
				signal = "terminal"
			case rtSnaps >= 2:
				signal = "kept"
			}
		}
		c.Set("signal", signal)
		c.Set("signalGapSec", maxGapSec)
	}
	return shown
}
